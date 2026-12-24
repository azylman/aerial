package vm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/samber/oops"
	"gopkg.in/yaml.v3"
)

const (
	defaultHealthURL          = "http://127.0.0.1:30090/healthz"
	defaultHealthPollInterval = 2 * time.Second
	// Cold root-disk refreshes re-pull containerd layers before setup-wizard /healthz responds.
	defaultHealthTimeout    = 15 * time.Minute
	defaultCoreImagesURL    = "https://raw.githubusercontent.com/azylman/aerial/image-tags/core-images.json"
	setupWizardImagePrefix  = "ghcr.io/azylman/aerial-setup-wizard:"
	maxCoreImagesBodyBytes  = 1 << 20
	defaultBootstrapTimeout = 30 * time.Second
	setupWizardURLPath      = "/var/lib/aerial/setup-wizard-url.txt"
	defaultTailLines        = 100
)

var (
	tokenParamPattern = regexp.MustCompile(`(?i)([?&]token=)[^&\s"']+`)
	limaMsgPattern    = regexp.MustCompile(`\bmsg="((?:[^"\\]|\\.)*)"`)
	corePinSHAPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// ImageEnsurer resolves or downloads the VM disk image for the given config.
type ImageEnsurer func(ctx context.Context, cfg VMConfig) (string, error)

// ProgressReporter receives structured VM boot and cluster-readiness milestones.
type ProgressReporter func(stage, message, detail string)

// LimaDriverConfig configures a LimaDriver instance.
type LimaDriverConfig struct {
	LimaCtlPath        string
	LimaHome           string
	InstanceName       string
	Arch               string
	HealthURL          string
	HealthPollInterval time.Duration
	HealthTimeout      time.Duration
	CoreImagesURL      string
	Runner             ExecRunner
	HTTPClient         *http.Client
	ImageEnsurer       ImageEnsurer
	PortChecker        PortChecker
	OnProgress         func(stage, message, detail string)
	OnLog              func(line string)
}

// LimaDriver manages the local Aerial VM using a bundled limactl binary and isolated LIMA_HOME.
type LimaDriver struct {
	limaCtlPath        string
	limaHome           string
	instanceName       string
	arch               string
	healthURL          string
	healthPollInterval time.Duration
	healthTimeout      time.Duration
	coreImagesURL      string
	runner             ExecRunner
	httpClient         *http.Client
	imageEnsurer       ImageEnsurer
	portChecker        PortChecker
	progressMu         sync.RWMutex
	onProgress         func(stage, message, detail string)
	logMu              sync.RWMutex
	onLog              func(line string)
}

// DefaultLimaHomeForOS returns the isolated LIMA_HOME directory for the target operating system.
func DefaultLimaHomeForOS(goos, homeDir, xdgDataHome string) string {
	switch strings.ToLower(strings.TrimSpace(goos)) {
	case "darwin":
		return filepath.Join(homeDir, "Library", "Application Support", "Aerial", "lima")
	default:
		if trimmedXDG := strings.TrimSpace(xdgDataHome); trimmedXDG != "" {
			return filepath.Join(trimmedXDG, "aerial", "lima")
		}
		return filepath.Join(homeDir, ".local", "share", "aerial", "lima")
	}
}

// DefaultLimaHome returns the isolated LIMA_HOME directory under macOS Application Support.
func DefaultLimaHome(homeDir string) string {
	return DefaultLimaHomeForOS("darwin", homeDir, "")
}

// LimaCtlResolveOptions configures how ResolveLimaCtlPathWithOptions locates a runnable limactl binary.
type LimaCtlResolveOptions struct {
	ExecPath string
	Getenv   func(string) string
	LookPath func(string) (string, error)
	CanExec  func(path string) bool
}

func defaultCanExecLimaCtl(path string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").CombinedOutput()
	if err != nil {
		if msg := strings.TrimSpace(string(out)); msg != "" {
			return oops.In(errDomain).With("path", path).With("output", msg).Wrapf(err, "limactl --version failed")
		}
		return oops.In(errDomain).With("path", path).Wrapf(err, "limactl --version failed")
	}
	return nil
}

// ResolveLimaCtlPathWithOptions locates a runnable limactl binary using the following precedence:
//  1. AERIAL_LIMACTL environment override (must exist and be runnable; errors rather than falling through)
//  2. Bundled candidates relative to opts.ExecPath (must exist and be runnable; unrunnable binaries fall back to PATH)
//  3. PATH fallback via opts.LookPath("limactl")
func ResolveLimaCtlPathWithOptions(opts LimaCtlResolveOptions) (string, error) {
	getenv := opts.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	checkExec := defaultCanExecLimaCtl
	if opts.CanExec != nil {
		checkExec = func(path string) error {
			if !opts.CanExec(path) {
				return oops.In(errDomain).With("path", path).New("binary failed runnability check")
			}
			return nil
		}
	}

	if override := strings.TrimSpace(getenv("AERIAL_LIMACTL")); override != "" {
		info, err := os.Stat(override)
		if err != nil || info.IsDir() {
			return "", oops.In(errDomain).
				With("aerial_limactl", override).
				Errorf("AERIAL_LIMACTL path %q does not exist or is a directory", override)
		}
		if probeErr := checkExec(override); probeErr != nil {
			return "", oops.In(errDomain).
				With("aerial_limactl", override).
				Wrapf(probeErr, "AERIAL_LIMACTL binary %q is not runnable on this host", override)
		}
		return override, nil
	}

	trimmed := strings.TrimSpace(opts.ExecPath)
	var bundled string
	var unrunnableBundled string
	var unrunnableErr error
	if trimmed != "" {
		execDir := filepath.Dir(trimmed)
		candidates := []string{
			filepath.Clean(filepath.Join(execDir, "..", "Resources", "lima", "bin", "limactl")),
			filepath.Clean(filepath.Join(execDir, "..", "lima", "bin", "limactl")),
			filepath.Clean(filepath.Join(execDir, "lima", "bin", "limactl")),
		}
		bundled = candidates[0]
		for _, candidate := range candidates {
			if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
				probeErr := checkExec(candidate)
				if probeErr == nil {
					return candidate, nil
				}
				if unrunnableBundled == "" {
					unrunnableBundled = candidate
					unrunnableErr = probeErr
				}
			}
		}
	}

	if opts.LookPath != nil {
		if found, err := opts.LookPath("limactl"); err == nil && strings.TrimSpace(found) != "" {
			return found, nil
		}
	}

	if unrunnableBundled != "" {
		return "", oops.In(errDomain).
			With("exec_path", trimmed).
			With("bundled_path", unrunnableBundled).
			Wrapf(unrunnableErr, "bundled limactl at %q is not runnable on this host and limactl is not in PATH; install limactl on PATH or set AERIAL_LIMACTL", unrunnableBundled)
	}
	return "", oops.In(errDomain).
		With("exec_path", trimmed).
		With("bundled_path", bundled).
		New("bundled limactl not found and limactl is not in PATH")
}

// ResolveLimaCtlPath locates the limactl binary bundled relative to execPath (macOS .app bundle
// or Linux archive layout), falling back to lookPath("limactl") when running outside a bundle.
func ResolveLimaCtlPath(execPath string, lookPath func(string) (string, error)) (string, error) {
	return ResolveLimaCtlPathWithOptions(LimaCtlResolveOptions{
		ExecPath: execPath,
		LookPath: lookPath,
	})
}

// DefaultLimaDriverConfig resolves the bundled limactl path and isolated LIMA_HOME for Aerial.app.
func DefaultLimaDriverConfig(homeDir, execPath string, lookPath func(string) (string, error)) (LimaDriverConfig, error) {
	if strings.TrimSpace(homeDir) == "" {
		return LimaDriverConfig{}, oops.In(errDomain).New("home directory is required")
	}
	limaCtlPath, err := ResolveLimaCtlPath(execPath, lookPath)
	if err != nil {
		return LimaDriverConfig{}, err
	}
	return LimaDriverConfig{
		LimaCtlPath: limaCtlPath,
		LimaHome:    DefaultLimaHome(homeDir),
	}, nil
}

// NewLimaDriver constructs a validated LimaDriver.
func NewLimaDriver(cfg LimaDriverConfig) (*LimaDriver, error) {
	if strings.TrimSpace(cfg.LimaCtlPath) == "" {
		return nil, oops.In(errDomain).New("limactl path is required")
	}
	if strings.TrimSpace(cfg.LimaHome) == "" {
		return nil, oops.In(errDomain).New("LIMA_HOME path is required")
	}
	name := cfg.InstanceName
	if name == "" {
		name = DefaultInstanceName
	}
	arch := cfg.Arch
	if arch == "" {
		arch = runtime.GOARCH
	}
	healthURL := cfg.HealthURL
	if healthURL == "" {
		healthURL = defaultHealthURL
	}
	pollInterval := cfg.HealthPollInterval
	if pollInterval <= 0 {
		pollInterval = defaultHealthPollInterval
	}
	healthTimeout := cfg.HealthTimeout
	if healthTimeout <= 0 {
		healthTimeout = defaultHealthTimeout
	}
	coreImagesURL := strings.TrimSpace(cfg.CoreImagesURL)
	if coreImagesURL == "" {
		coreImagesURL = defaultCoreImagesURL
	}
	runner := cfg.Runner
	if runner == nil {
		runner = OSExecRunner{}
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{
			Transport: &http.Transport{},
			Timeout:   5 * time.Second,
		}
	}
	return &LimaDriver{
		limaCtlPath:        cfg.LimaCtlPath,
		limaHome:           cfg.LimaHome,
		instanceName:       name,
		arch:               arch,
		healthURL:          healthURL,
		healthPollInterval: pollInterval,
		healthTimeout:      healthTimeout,
		coreImagesURL:      coreImagesURL,
		runner:             runner,
		httpClient:         client,
		imageEnsurer:       cfg.ImageEnsurer,
		portChecker:        cfg.PortChecker,
		onProgress:         cfg.OnProgress,
		onLog:              cfg.OnLog,
	}, nil
}

// SetProgressReporter attaches or replaces the progress callback used during VM startup.
func (d *LimaDriver) SetProgressReporter(fn func(stage, message, detail string)) {
	d.progressMu.Lock()
	d.onProgress = fn
	d.progressMu.Unlock()
}

func (d *LimaDriver) emitProgress(stage, message, detail string) {
	d.progressMu.RLock()
	fn := d.onProgress
	d.progressMu.RUnlock()
	if fn != nil {
		fn(stage, message, detail)
	}
}

// SetLogReporter attaches or replaces the log callback used during VM operations.
func (d *LimaDriver) SetLogReporter(fn func(line string)) {
	d.logMu.Lock()
	d.onLog = fn
	d.logMu.Unlock()
}

func (d *LimaDriver) emitLog(line string) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return
	}
	d.logMu.RLock()
	fn := d.onLog
	d.logMu.RUnlock()
	if fn != nil {
		fn(RedactWizardURL(trimmed))
	}
}

type limaTemplate struct {
	VMType          string               `yaml:"vmType"`
	Arch            string               `yaml:"arch"`
	Rosetta         *limaRosetta         `yaml:"rosetta,omitempty"`
	Containerd      *limaContainerd      `yaml:"containerd,omitempty"`
	CPUs            int                  `yaml:"cpus"`
	Memory          string               `yaml:"memory"`
	Disk            string               `yaml:"disk"`
	AdditionalDisks []limaAdditionalDisk `yaml:"additionalDisks,omitempty"`
	Mounts          *[]any               `yaml:"mounts,omitempty"`
	Images          []limaImage          `yaml:"images"`
	PortForwards    []limaPortForward    `yaml:"portForwards"`
}

type limaAdditionalDisk struct {
	Name       string `yaml:"name"`
	Format     bool   `yaml:"format"`
	FSType     string `yaml:"fsType,omitempty"`
	MountPoint string `yaml:"mountPoint,omitempty"`
}

type limaRosetta struct {
	Enabled bool `yaml:"enabled"`
	Binfmt  bool `yaml:"binfmt"`
}

type limaContainerd struct {
	System bool `yaml:"system"`
	User   bool `yaml:"user"`
}

type limaImage struct {
	Location string `yaml:"location"`
	Arch     string `yaml:"arch"`
}

type limaPortForward struct {
	GuestPort int    `yaml:"guestPort"`
	HostPort  int    `yaml:"hostPort"`
	HostIP    string `yaml:"hostIP"`
}

// RenderLimaYAML renders the aerial.yaml Lima instance template for the given VMConfig.
func RenderLimaYAML(cfg VMConfig) ([]byte, error) {
	cfg = cfg.WithDefaults()
	if strings.TrimSpace(cfg.ImagePath) == "" {
		return nil, oops.In(errDomain).New("VM image path is required to render aerial.yaml")
	}

	vmType := strings.ToLower(strings.TrimSpace(cfg.VMType))
	if vmType == "" {
		vmType = "vz"
	}
	if vmType != "vz" && vmType != "qemu" {
		return nil, oops.In(errDomain).With("vm_type", cfg.VMType).Errorf("unsupported VM type %q (expected vz or qemu)", cfg.VMType)
	}

	wizardHostIP := strings.TrimSpace(cfg.WizardHostIP)
	if wizardHostIP == "" {
		wizardHostIP = "127.0.0.1"
	}
	if net.ParseIP(wizardHostIP) == nil {
		return nil, oops.In(errDomain).With("wizard_host_ip", cfg.WizardHostIP).Errorf("invalid wizard host IP %q", cfg.WizardHostIP)
	}

	var limaArch string
	switch strings.ToLower(cfg.Arch) {
	case "arm64", "aarch64":
		limaArch = "aarch64"
	case "amd64", "x86_64":
		limaArch = "x86_64"
	default:
		return nil, oops.In(errDomain).With("arch", cfg.Arch).Errorf("unsupported VM architecture %q", cfg.Arch)
	}

	var rosetta *limaRosetta
	if vmType == "vz" && limaArch == "aarch64" {
		rosetta = &limaRosetta{Enabled: true, Binfmt: true}
	}

	var mounts *[]any
	if vmType == "qemu" {
		emptyMounts := []any{}
		mounts = &emptyMounts
	}

	tpl := limaTemplate{
		VMType:     vmType,
		Arch:       limaArch,
		Rosetta:    rosetta,
		Containerd: &limaContainerd{System: false, User: false},
		CPUs:       cfg.CPUs,
		Memory:     fmt.Sprintf("%dGiB", cfg.MemoryGiB),
		Disk:       fmt.Sprintf("%dGiB", cfg.DiskGiB),
		AdditionalDisks: []limaAdditionalDisk{
			{
				Name:       DefaultDataDiskName,
				Format:     true,
				FSType:     "ext4",
				MountPoint: DefaultDataDiskMountPoint,
			},
		},
		Mounts: mounts,
		Images: []limaImage{
			{Location: cfg.ImagePath, Arch: limaArch},
		},
		PortForwards: []limaPortForward{
			{
				GuestPort: cfg.WizardPort,
				HostPort:  cfg.WizardPort,
				HostIP:    wizardHostIP,
			},
			{
				GuestPort: DefaultGatewayGuestPort,
				HostPort:  cfg.GatewayPort,
				HostIP:    "0.0.0.0",
			},
		},
	}

	out, err := yaml.Marshal(&tpl)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "marshal aerial.yaml")
	}
	return out, nil
}

// RedactWizardURL redacts any setup token query parameter from a URL or log line.
func RedactWizardURL(raw string) string {
	if raw == "" {
		return ""
	}
	if parsed, err := url.Parse(strings.TrimSpace(raw)); err == nil && parsed.Scheme != "" && parsed.Host != "" {
		q := parsed.Query()
		if q.Has("token") {
			q.Set("token", "[REDACTED]")
			parsed.RawQuery = strings.ReplaceAll(q.Encode(), "%5BREDACTED%5D", "[REDACTED]")
			return parsed.String()
		}
	}
	return tokenParamPattern.ReplaceAllString(raw, "${1}[REDACTED]")
}

type limaListEntry struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Arch   string `json:"arch"`
	CPUs   int    `json:"cpus"`
	Memory int64  `json:"memory"`
	Disk   int64  `json:"disk"`
}

type limaDiskListEntry struct {
	Name string `json:"name"`
}

func (d *LimaDriver) limaEnv() []string {
	return []string{"LIMA_HOME=" + d.limaHome}
}

func (d *LimaDriver) runLima(ctx context.Context, args ...string) ([]byte, []byte, error) {
	stdout, stderr, err := d.runner.Run(ctx, d.limaCtlPath, args, d.limaEnv())
	if err != nil {
		safeStderr := RedactWizardURL(strings.TrimSpace(string(stderr)))
		return stdout, stderr, oops.In(errDomain).
			With("args", args).
			With("stderr", safeStderr).
			Wrapf(err, "limactl %s failed", strings.Join(args, " "))
	}
	return stdout, stderr, nil
}

func (d *LimaDriver) runLimaStreaming(ctx context.Context, onLine func(string), args ...string) ([]byte, []byte, error) {
	var (
		stdout, stderr []byte
		err            error
	)
	if sr, ok := d.runner.(StreamingExecRunner); ok {
		stdout, stderr, err = sr.RunStreaming(ctx, d.limaCtlPath, args, d.limaEnv(), onLine)
	} else {
		stdout, stderr, err = d.runner.Run(ctx, d.limaCtlPath, args, d.limaEnv())
	}
	if err != nil {
		safeStderr := RedactWizardURL(strings.TrimSpace(string(stderr)))
		return stdout, stderr, oops.In(errDomain).
			With("args", args).
			With("stderr", safeStderr).
			Wrapf(err, "limactl %s failed", strings.Join(args, " "))
	}
	return stdout, stderr, nil
}

func parseLimaLogLine(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	detail := trimmed
	if m := limaMsgPattern.FindStringSubmatch(trimmed); len(m) == 2 {
		unquoted, err := strconv.Unquote(`"` + m[1] + `"`)
		if err == nil {
			detail = strings.TrimSpace(unquoted)
		} else {
			detail = strings.TrimSpace(m[1])
		}
	}
	if detail == "" {
		return ""
	}
	switch {
	case strings.Contains(detail, "Starting VZ"),
		strings.Contains(detail, "[VZ] - vm state change: running"),
		strings.Contains(detail, "Starting QEMU"),
		strings.Contains(detail, "qemu-system"):
		return "Starting Aerial environment..."
	case strings.Contains(detail, "Waiting for port to become available"),
		strings.Contains(detail, "Waiting for the guest agent"):
		return "Finishing startup..."
	case strings.Contains(detail, "SSH Local Port"),
		strings.Contains(detail, "READY"):
		return "Starting Aerial services..."
	default:
		return ""
	}
}

func findLimaJSONEntry[T any](stdout []byte, label string, match func(T) bool) (T, bool, error) {
	var zero T
	scanner := bufio.NewScanner(bytes.NewReader(stdout))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var entry T
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			return zero, false, oops.In(errDomain).Wrapf(err, "parse limactl %s json", label)
		}
		if match(entry) {
			return entry, true, nil
		}
	}
	if err := scanner.Err(); err != nil {
		return zero, false, oops.In(errDomain).Wrapf(err, "scan limactl %s output", label)
	}
	return zero, false, nil
}

// Status queries limactl list --json and returns the current VMStatus for the Aerial instance.
func (d *LimaDriver) Status(ctx context.Context) (VMStatus, error) {
	stdout, _, err := d.runLima(ctx, "list", "--json")
	if err != nil {
		return VMStatus{State: VMStateError, Message: RedactWizardURL(err.Error())}, err
	}

	entry, found, err := findLimaJSONEntry(stdout, "list", func(e limaListEntry) bool {
		return e.Name == d.instanceName
	})
	if err != nil {
		return VMStatus{State: VMStateError}, err
	}
	if !found {
		return VMStatus{State: VMStateNotInstalled, Arch: d.arch}, nil
	}
	return VMStatus{
		State:     mapLimaStatus(entry.Status),
		Message:   entry.Status,
		CPUs:      entry.CPUs,
		MemoryGiB: int(entry.Memory / (1024 * 1024 * 1024)),
		DiskGiB:   int(entry.Disk / (1024 * 1024 * 1024)),
		Arch:      entry.Arch,
	}, nil
}

func mapLimaStatus(status string) VMState {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running":
		return VMStateRunning
	case "stopped":
		return VMStateStopped
	case "starting":
		return VMStateStarting
	default:
		return VMStateError
	}
}

// EnsureImage delegates to the configured ImageEnsurer or verifies that cfg.ImagePath exists.
func (d *LimaDriver) EnsureImage(ctx context.Context, cfg VMConfig) (string, error) {
	if d.imageEnsurer != nil {
		path, err := d.imageEnsurer(ctx, cfg)
		if err != nil {
			return "", oops.In(errDomain).Wrapf(err, "ensure VM image")
		}
		return path, nil
	}
	if strings.TrimSpace(cfg.ImagePath) == "" {
		return "", oops.In(errDomain).New("image path is empty and no image ensurer is configured")
	}
	if _, err := os.Stat(cfg.ImagePath); err != nil {
		return "", oops.In(errDomain).With("image_path", cfg.ImagePath).Wrapf(err, "stat VM image")
	}
	return cfg.ImagePath, nil
}

// Start starts the Lima VM (provisioning from the disk image if not yet installed) and waits for healthz.
func (d *LimaDriver) Start(ctx context.Context, cfg VMConfig) error {
	cfg = cfg.WithDefaults()
	if cfg.Name == DefaultInstanceName && d.instanceName != "" {
		cfg.Name = d.instanceName
	}

	status, err := d.Status(ctx)
	if err != nil {
		return err
	}

	if status.State != VMStateRunning {
		wizardHostIP := strings.TrimSpace(cfg.WizardHostIP)
		if wizardHostIP == "" {
			wizardHostIP = "127.0.0.1"
		}
		if err := checkHostPortBindings(
			d.portChecker,
			hostPortBinding{hostIP: wizardHostIP, port: cfg.WizardPort},
			hostPortBinding{hostIP: "0.0.0.0", port: cfg.GatewayPort},
		); err != nil {
			return err
		}
	}

	var lastDetail string
	onLimaLine := func(line string) {
		d.emitLog(line)
		detail := parseLimaLogLine(line)
		if detail == "" || detail == lastDetail {
			return
		}
		lastDetail = detail
		d.emitProgress("booting", "Starting Aerial...", detail)
	}

	switch status.State {
	case VMStateRunning:
		d.emitLog(fmt.Sprintf("Instance %q is already running; verifying cluster health", d.instanceName))
	case VMStateNotInstalled:
		imagePath, err := d.EnsureImage(ctx, cfg)
		if err != nil {
			return err
		}
		cfg.ImagePath = imagePath

		if err := d.ensureDataDisk(ctx); err != nil {
			return err
		}

		d.emitLog(fmt.Sprintf("Rendering aerial.yaml (%d CPUs, %d GiB RAM, %d GiB disk, arch %s)", cfg.CPUs, cfg.MemoryGiB, cfg.DiskGiB, cfg.Arch))
		yamlBytes, err := RenderLimaYAML(cfg)
		if err != nil {
			return err
		}

		if err := os.MkdirAll(d.limaHome, 0o700); err != nil {
			return oops.In(errDomain).With("lima_home", d.limaHome).Wrapf(err, "create LIMA_HOME directory")
		}
		yamlPath := filepath.Join(d.limaHome, "aerial.yaml")
		if err := os.WriteFile(yamlPath, yamlBytes, 0o600); err != nil {
			return oops.In(errDomain).With("yaml_path", yamlPath).Wrapf(err, "write aerial.yaml")
		}

		d.emitProgress("booting", "Starting Aerial...", "Preparing local environment...")
		d.emitLog(fmt.Sprintf("Running limactl start for new instance %q", d.instanceName))
		if _, _, err := d.runLimaStreaming(ctx, onLimaLine, "start", "--name="+d.instanceName, "--tty=false", yamlPath); err != nil {
			return err
		}
		d.emitLog(fmt.Sprintf("limactl start completed for instance %q", d.instanceName))
	default:
		if (status.CPUs > 0 && status.CPUs != cfg.CPUs) || (status.MemoryGiB > 0 && status.MemoryGiB != cfg.MemoryGiB) {
			d.emitLog(fmt.Sprintf("Updating VM resources via limactl edit (%d CPUs, %d GiB RAM)", cfg.CPUs, cfg.MemoryGiB))
			if _, _, err := d.runLima(
				ctx,
				"edit",
				"--cpus", strconv.Itoa(cfg.CPUs),
				"--memory", strconv.Itoa(cfg.MemoryGiB),
				d.instanceName,
			); err != nil {
				return err
			}
		}
		desiredHostIP := strings.TrimSpace(cfg.WizardHostIP)
		if desiredHostIP == "" {
			desiredHostIP = "127.0.0.1"
		}
		instanceYAML := filepath.Join(d.limaHome, d.instanceName, "lima.yaml")
		updated, err := reconcileWizardHostIP(instanceYAML, cfg.WizardPort, desiredHostIP)
		if err != nil {
			return err
		}
		if updated {
			d.emitLog(fmt.Sprintf("Updated wizard port forward bind address to %s in %s", desiredHostIP, instanceYAML))
		}
		d.emitProgress("booting", "Starting Aerial...", "Preparing local environment...")
		d.emitLog(fmt.Sprintf("Running limactl start for instance %q", d.instanceName))
		if _, _, err := d.runLimaStreaming(ctx, onLimaLine, "start", "--tty=false", d.instanceName); err != nil {
			return err
		}
		d.emitLog(fmt.Sprintf("limactl start completed for instance %q", d.instanceName))
	}

	d.emitProgress("waiting_cluster", "Starting Aerial services...", "Waiting for Aerial to become ready...")
	return waitForHealth(ctx, d.httpClient, d.healthURL, d.healthPollInterval, d.healthTimeout, d.emitProgress, d.emitLog)
}

func (d *LimaDriver) checkHealthOnce(ctx context.Context) bool {
	return checkHealthOnce(ctx, d.httpClient, d.healthURL)
}

func reconcileWizardHostIP(limaYAMLPath string, wizardPort int, desiredHostIP string) (bool, error) {
	if net.ParseIP(desiredHostIP) == nil {
		return false, oops.In(errDomain).With("wizard_host_ip", desiredHostIP).Errorf("invalid wizard host IP %q", desiredHostIP)
	}
	raw, err := os.ReadFile(limaYAMLPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, oops.In(errDomain).With("yaml_path", limaYAMLPath).Wrapf(err, "read instance lima.yaml")
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return false, oops.In(errDomain).With("yaml_path", limaYAMLPath).Wrapf(err, "parse instance lima.yaml")
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return false, nil
	}
	root := doc.Content[0]
	var pfSeq *yaml.Node
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "portForwards" && root.Content[i+1].Kind == yaml.SequenceNode {
			pfSeq = root.Content[i+1]
			break
		}
	}
	if pfSeq == nil {
		return false, nil
	}

	portStr := strconv.Itoa(wizardPort)
	changed := false
	for _, entry := range pfSeq.Content {
		if entry.Kind != yaml.MappingNode {
			continue
		}
		matchesWizard := false
		var hostIPVal *yaml.Node
		for i := 0; i+1 < len(entry.Content); i += 2 {
			k := entry.Content[i].Value
			v := entry.Content[i+1]
			if (k == "guestPort" || k == "hostPort") && v.Value == portStr {
				matchesWizard = true
			}
			if k == "hostIP" {
				hostIPVal = v
			}
		}
		if !matchesWizard {
			continue
		}
		if hostIPVal != nil {
			if hostIPVal.Value != desiredHostIP {
				hostIPVal.Value = desiredHostIP
				changed = true
			}
		} else {
			entry.Content = append(entry.Content,
				&yaml.Node{Kind: yaml.ScalarNode, Value: "hostIP"},
				&yaml.Node{Kind: yaml.ScalarNode, Value: desiredHostIP},
			)
			changed = true
		}
	}
	if !changed {
		return false, nil
	}
	out, err := yaml.Marshal(&doc)
	if err != nil {
		return false, oops.In(errDomain).With("yaml_path", limaYAMLPath).Wrapf(err, "marshal updated lima.yaml")
	}
	if err := os.WriteFile(limaYAMLPath, out, 0o600); err != nil {
		return false, oops.In(errDomain).With("yaml_path", limaYAMLPath).Wrapf(err, "write updated lima.yaml")
	}
	return true, nil
}

// Stop stops the running Lima VM instance.
func (d *LimaDriver) Stop(ctx context.Context) error {
	_, _, err := d.runLima(ctx, "stop", d.instanceName)
	return err
}

// Restart stops and starts the Lima VM instance.
func (d *LimaDriver) Restart(ctx context.Context, cfg VMConfig) error {
	if err := d.Stop(ctx); err != nil {
		return err
	}
	return d.Start(ctx, cfg)
}

// Reset forcefully deletes the Lima VM instance and its standalone persistent data disk.
func (d *LimaDriver) Reset(ctx context.Context) error {
	if _, _, err := d.runLima(ctx, "delete", "--force", d.instanceName); err != nil {
		return err
	}
	if _, stderr, err := d.runLima(ctx, "disk", "delete", "--force", DefaultDataDiskName); err != nil {
		if !isLimaNotFoundError(err, stderr) {
			return err
		}
	}
	_ = os.Remove(d.rootReplacedMarkerPath())
	return nil
}

func (d *LimaDriver) rootReplacedMarkerPath() string {
	return filepath.Join(d.limaHome, ".data-disk-root-replaced")
}

func (d *LimaDriver) hasRootReplacedMarker() bool {
	_, err := os.Stat(d.rootReplacedMarkerPath())
	return err == nil
}

func isLimaNotFoundError(err error, stderr []byte) bool {
	if err == nil {
		return false
	}
	combined := strings.ToLower(string(stderr) + " " + err.Error())
	return strings.Contains(combined, "not found") ||
		strings.Contains(combined, "does not exist") ||
		strings.Contains(combined, "no such")
}

func (d *LimaDriver) dataDiskExists(ctx context.Context) (bool, error) {
	stdout, _, err := d.runLima(ctx, "disk", "list", "--json")
	if err != nil {
		return false, err
	}
	_, found, err := findLimaJSONEntry(stdout, "disk list", func(e limaDiskListEntry) bool {
		return e.Name == DefaultDataDiskName
	})
	return found, err
}

func (d *LimaDriver) ensureDataDisk(ctx context.Context) error {
	exists, err := d.dataDiskExists(ctx)
	if err != nil {
		return err
	}
	if exists {
		return nil
	}
	d.emitLog(fmt.Sprintf("Creating persistent Lima data disk %q (%d GiB raw)", DefaultDataDiskName, DefaultDataDiskSizeGiB))
	_, _, err = d.runLima(
		ctx,
		"disk", "create", DefaultDataDiskName,
		"--size", fmt.Sprintf("%dGiB", DefaultDataDiskSizeGiB),
		"--format", "raw",
	)
	return err
}

func hasDataDiskInLimaYAML(limaYAMLPath string) (bool, error) {
	raw, err := os.ReadFile(limaYAMLPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, oops.In(errDomain).With("yaml_path", limaYAMLPath).Wrapf(err, "read instance lima.yaml")
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return false, oops.In(errDomain).With("yaml_path", limaYAMLPath).Wrapf(err, "parse instance lima.yaml")
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return false, nil
	}
	root := doc.Content[0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != "additionalDisks" || root.Content[i+1].Kind != yaml.SequenceNode {
			continue
		}
		for _, entry := range root.Content[i+1].Content {
			if entry.Kind != yaml.MappingNode {
				continue
			}
			for j := 0; j+1 < len(entry.Content); j += 2 {
				if entry.Content[j].Value == "name" && entry.Content[j+1].Value == DefaultDataDiskName {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

func ensureDataDiskInLimaYAML(limaYAMLPath string) (bool, error) {
	raw, err := os.ReadFile(limaYAMLPath)
	if err != nil {
		return false, oops.In(errDomain).With("yaml_path", limaYAMLPath).Wrapf(err, "read instance lima.yaml")
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return false, oops.In(errDomain).With("yaml_path", limaYAMLPath).Wrapf(err, "parse instance lima.yaml")
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return false, oops.In(errDomain).With("yaml_path", limaYAMLPath).New("instance lima.yaml is not a YAML mapping")
	}
	root := doc.Content[0]
	var disksSeq *yaml.Node
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "additionalDisks" {
			if root.Content[i+1].Kind == yaml.SequenceNode {
				disksSeq = root.Content[i+1]
			} else {
				disksSeq = &yaml.Node{Kind: yaml.SequenceNode}
				root.Content[i+1] = disksSeq
			}
			break
		}
	}
	if disksSeq != nil {
		for _, entry := range disksSeq.Content {
			if entry.Kind != yaml.MappingNode {
				continue
			}
			for j := 0; j+1 < len(entry.Content); j += 2 {
				if entry.Content[j].Value == "name" && entry.Content[j+1].Value == DefaultDataDiskName {
					return false, nil
				}
			}
		}
	} else {
		disksSeq = &yaml.Node{Kind: yaml.SequenceNode}
		root.Content = append(root.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Value: "additionalDisks"},
			disksSeq,
		)
	}

	diskEntry := &yaml.Node{
		Kind: yaml.MappingNode,
		Content: []*yaml.Node{
			{Kind: yaml.ScalarNode, Value: "name"},
			{Kind: yaml.ScalarNode, Value: DefaultDataDiskName},
			{Kind: yaml.ScalarNode, Value: "format"},
			{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"},
			{Kind: yaml.ScalarNode, Value: "fsType"},
			{Kind: yaml.ScalarNode, Value: "ext4"},
			{Kind: yaml.ScalarNode, Value: "mountPoint"},
			{Kind: yaml.ScalarNode, Value: DefaultDataDiskMountPoint},
		},
	}
	disksSeq.Content = append(disksSeq.Content, diskEntry)

	out, err := yaml.Marshal(&doc)
	if err != nil {
		return false, oops.In(errDomain).With("yaml_path", limaYAMLPath).Wrapf(err, "marshal updated lima.yaml")
	}
	if err := os.WriteFile(limaYAMLPath, out, 0o600); err != nil {
		return false, oops.In(errDomain).With("yaml_path", limaYAMLPath).Wrapf(err, "write updated lima.yaml")
	}
	return true, nil
}

func (d *LimaDriver) quiesceGuest(ctx context.Context) error {
	script := "set -e; if pkill -TERM -x eri-restate 2>/dev/null; then i=0; while [ \"$i\" -lt 15 ] && pgrep -x eri-restate >/dev/null 2>&1; do sleep 1; i=$((i + 1)); done; fi; systemctl stop aerial-first-boot.service k3s.service || true; /usr/local/bin/k3s-killall.sh; if systemctl is-active --quiet k3s.service; then exit 1; fi; sync"
	_, _, err := d.runLima(ctx, "shell", d.instanceName, "--", "sudo", "sh", "-c", script)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "quiesce guest workloads")
	}
	return nil
}

func (d *LimaDriver) isUsingPersistentDataDisk(ctx context.Context) (bool, error) {
	script := fmt.Sprintf(
		"if mountpoint -q /var/lib/rancher/k3s/server && (test -f %s/.migrated-v1 || test -f %s/.initialized-v1); then echo mounted; else echo unmounted; fi",
		DefaultDataDiskMountPoint,
		DefaultDataDiskMountPoint,
	)
	stdout, _, err := d.runLima(ctx, "shell", d.instanceName, "--", "sudo", "sh", "-c", script)
	if err != nil {
		return false, oops.In(errDomain).Wrapf(err, "check persistent data disk mount state")
	}
	return strings.TrimSpace(string(stdout)) == "mounted", nil
}

func (d *LimaDriver) migrateLegacyStateToDataDisk(ctx context.Context) error {
	script := fmt.Sprintf(
		"set -euo pipefail; "+
			"if mountpoint -q /var/lib/rancher/k3s/server; then exit 1; fi; "+
			"mountpoint -q %[1]s; "+
			"for pair in "+
			"'/var/lib/aerial:%[1]s/aerial' "+
			"'/var/lib/rancher/k3s/server:%[1]s/k3s-server' "+
			"'/var/lib/rancher/k3s/storage:%[1]s/k3s-storage' "+
			"'/etc/rancher/node:%[1]s/k3s-node'; do "+
			"src=\"${pair%%%%:*}\"; dst=\"${pair#*:}\"; "+
			"rm -rf \"$dst\" && mkdir -p \"$dst\"; "+
			"if [ -d \"$src\" ]; then "+
			"tar --acls --xattrs --numeric-owner -cpf - -C \"$src\" . | tar --acls --xattrs --numeric-owner -xpf - -C \"$dst\"; "+
			"fi; "+
			"done; "+
			"sync; "+
			"touch %[1]s/.migrated-v1; "+
			"sync",
		DefaultDataDiskMountPoint,
	)
	_, _, err := d.runLima(ctx, "shell", d.instanceName, "--", "sudo", "bash", "-c", script)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "migrate stateful data to persistent data disk")
	}
	return nil
}

// RefreshRuntime performs a non-destructive OS/VM root-disk upgrade while preserving Aerial and
// k3s state on the standalone Lima data disk. Existing VMs without a migrated data disk undergo
// a crash-consistent one-time migration before the root disk is replaced.
func (d *LimaDriver) RefreshRuntime(ctx context.Context, cfg VMConfig) error {
	cfg = cfg.WithDefaults()
	if cfg.Name == DefaultInstanceName && d.instanceName != "" {
		cfg.Name = d.instanceName
	}

	status, err := d.Status(ctx)
	if err != nil {
		return err
	}
	if status.State == VMStateNotInstalled {
		return nil
	}

	imagePath, err := d.EnsureImage(ctx, cfg)
	if err != nil {
		return err
	}
	cfg.ImagePath = imagePath

	var lastDetail string
	onLimaLine := func(line string) {
		d.emitLog(line)
		detail := parseLimaLogLine(line)
		if detail == "" || detail == lastDetail {
			return
		}
		lastDetail = detail
		d.emitProgress("booting", "Refreshing Aerial runtime...", detail)
	}

	running := status.State == VMStateRunning
	diskExists, err := d.dataDiskExists(ctx)
	if err != nil {
		return err
	}
	instanceYAML := filepath.Join(d.limaHome, d.instanceName, "lima.yaml")
	attached, err := hasDataDiskInLimaYAML(instanceYAML)
	if err != nil {
		return err
	}

	migrated := diskExists && d.hasRootReplacedMarker()
	if !migrated && diskExists && attached {
		if !running {
			d.emitProgress("booting", "Refreshing Aerial runtime...", "Starting VM to verify persistent data disk...")
			if _, _, err := d.runLimaStreaming(ctx, onLimaLine, "start", "--tty=false", d.instanceName); err != nil {
				return err
			}
			running = true
		}
		var checkErr error
		migrated, checkErr = d.isUsingPersistentDataDisk(ctx)
		if checkErr != nil {
			return checkErr
		}
	}

	if !migrated {
		d.emitProgress("migrating", "Migrating Aerial data...", "Preparing persistent data disk...")
		if !diskExists || !attached {
			if running {
				if err := d.quiesceGuest(ctx); err != nil {
					return err
				}
				if err := d.Stop(ctx); err != nil {
					return err
				}
				running = false
			}
			if err := d.ensureDataDisk(ctx); err != nil {
				return err
			}
			if _, err := ensureDataDiskInLimaYAML(instanceYAML); err != nil {
				return err
			}
		}
		if !running {
			d.emitProgress("migrating", "Migrating Aerial data...", "Starting VM to copy persistent state...")
			if _, _, err := d.runLimaStreaming(ctx, onLimaLine, "start", "--tty=false", d.instanceName); err != nil {
				return err
			}
			running = true
		}
		if err := d.quiesceGuest(ctx); err != nil {
			return err
		}
		d.emitProgress("migrating", "Migrating Aerial data...", "Copying Aerial and cluster state to persistent disk...")
		if err := d.migrateLegacyStateToDataDisk(ctx); err != nil {
			return err
		}
	}

	if running {
		if err := d.quiesceGuest(ctx); err != nil {
			return err
		}
		if err := d.Stop(ctx); err != nil {
			return err
		}
	}

	d.emitProgress("refreshing", "Refreshing Aerial runtime...", "Replacing VM OS disk...")
	if _, _, err := d.runLima(ctx, "delete", "--force", d.instanceName); err != nil {
		return err
	}

	if err := os.MkdirAll(d.limaHome, 0o700); err != nil {
		return oops.In(errDomain).With("lima_home", d.limaHome).Wrapf(err, "create LIMA_HOME directory")
	}
	if err := os.WriteFile(d.rootReplacedMarkerPath(), []byte("v1\n"), 0o600); err != nil {
		return oops.In(errDomain).With("marker_path", d.rootReplacedMarkerPath()).Wrapf(err, "write root-replaced marker")
	}

	yamlBytes, err := RenderLimaYAML(cfg)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(d.limaHome, 0o700); err != nil {
		return oops.In(errDomain).With("lima_home", d.limaHome).Wrapf(err, "create LIMA_HOME directory")
	}
	yamlPath := filepath.Join(d.limaHome, "aerial.yaml")
	if err := os.WriteFile(yamlPath, yamlBytes, 0o600); err != nil {
		return oops.In(errDomain).With("yaml_path", yamlPath).Wrapf(err, "write aerial.yaml")
	}

	d.emitProgress("booting", "Refreshing Aerial runtime...", "Starting refreshed VM...")
	if _, _, err := d.runLimaStreaming(ctx, onLimaLine, "start", "--name="+d.instanceName, "--tty=false", yamlPath); err != nil {
		return err
	}

	d.emitProgress("waiting_cluster", "Starting Aerial services...", "Waiting for Aerial to become ready...")
	if err := waitForHealth(ctx, d.httpClient, d.healthURL, d.healthPollInterval, d.healthTimeout, d.emitProgress, d.emitLog); err != nil {
		return err
	}

	if _, _, err := d.runLima(ctx, "shell", d.instanceName, "--", "sudo", "mountpoint", "-q", "/var/lib/rancher/k3s/server"); err != nil {
		return oops.In(errDomain).Wrapf(err, "post-refresh verification failed: /var/lib/rancher/k3s/server is not bind-mounted from persistent data disk")
	}
	return nil
}

var (
	_ RuntimeRefresher         = (*LimaDriver)(nil)
	_ LegacyWizardBootstrapper = (*LimaDriver)(nil)
)

type coreImagesLockfile struct {
	Tags map[string]string `json:"tags"`
}

func (d *LimaDriver) fetchSetupWizardImageSHA(ctx context.Context) (string, error) {
	lockfileURL := strings.TrimSpace(d.coreImagesURL)
	if lockfileURL == "" {
		lockfileURL = defaultCoreImagesURL
	}
	parsed, err := url.Parse(lockfileURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return "", oops.In(errDomain).With("url", lockfileURL).New("core-images.json URL must be a valid https URL")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, lockfileURL, http.NoBody)
	if err != nil {
		return "", oops.In(errDomain).With("url", lockfileURL).Wrapf(err, "build core-images.json request")
	}
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return "", oops.In(errDomain).With("url", lockfileURL).Wrapf(err, "fetch core-images.json")
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
		return "", oops.In(errDomain).With("url", lockfileURL).With("status_code", resp.StatusCode).Errorf("core-images.json returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxCoreImagesBodyBytes+1))
	if err != nil {
		return "", oops.In(errDomain).With("url", lockfileURL).Wrapf(err, "read core-images.json")
	}
	if len(body) > maxCoreImagesBodyBytes {
		return "", oops.In(errDomain).With("url", lockfileURL).New("core-images.json exceeds 1 MiB limit")
	}
	var lockfile coreImagesLockfile
	if err := json.Unmarshal(body, &lockfile); err != nil {
		return "", oops.In(errDomain).With("url", lockfileURL).Wrapf(err, "decode core-images.json")
	}
	sha := lockfile.Tags["TAG_AERIAL_SETUP_WIZARD"]
	if sha == "" {
		return "", oops.In(errDomain).With("url", lockfileURL).New("missing TAG_AERIAL_SETUP_WIZARD in core-images.json")
	}
	if !corePinSHAPattern.MatchString(sha) {
		return "", oops.In(errDomain).With("url", lockfileURL).With("tag_value", sha).New("invalid TAG_AERIAL_SETUP_WIZARD SHA in core-images.json")
	}
	return sha, nil
}

func (d *LimaDriver) probeCorePinReady(ctx context.Context, origin, corePinURL string) (bool, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, corePinURL, http.NoBody)
	if err != nil {
		return false, 0, err
	}
	req.Header.Set("X-Aerial-Setup", "1")
	req.Header.Set("Origin", origin)
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return false, 0, err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable {
		return false, resp.StatusCode, nil
	}
	return true, resp.StatusCode, nil
}

func (d *LimaDriver) waitForCorePinReady(ctx context.Context, origin, corePinURL string) error {
	timeout := d.healthTimeout
	if timeout <= 0 || timeout > defaultBootstrapTimeout {
		timeout = defaultBootstrapTimeout
	}
	pollInterval := d.healthPollInterval
	if pollInterval <= 0 {
		pollInterval = defaultHealthPollInterval
	}
	pollCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	ready, lastStatus, lastErr := d.probeCorePinReady(pollCtx, origin, corePinURL)
	if ready {
		d.emitLog("setup-wizard /api/updates/core-pin is ready")
		return nil
	}

	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-pollCtx.Done():
			if lastErr != nil {
				return oops.In(errDomain).
					With("core_pin_url", corePinURL).
					With("last_status", lastStatus).
					Wrapf(pollCtx.Err(), "timed out waiting for setup-wizard /api/updates/core-pin after legacy bootstrap: %v", lastErr)
			}
			return oops.In(errDomain).
				With("core_pin_url", corePinURL).
				With("last_status", lastStatus).
				Wrapf(pollCtx.Err(), "timed out waiting for setup-wizard /api/updates/core-pin after legacy bootstrap")
		case <-ticker.C:
			ready, lastStatus, lastErr = d.probeCorePinReady(pollCtx, origin, corePinURL)
			if ready {
				d.emitLog("setup-wizard /api/updates/core-pin is ready")
				return nil
			}
		}
	}
}

const (
	legacyBootstrapSuspendAnnotation = "aerial.dev/legacy-bootstrap-suspend"
	legacyBootstrapSuspendPatch      = `{"spec":{"suspend":true},"metadata":{"annotations":{"aerial.dev/legacy-bootstrap-suspend":"true"}}}`
	legacyBootstrapResumePatch       = `{"spec":{"suspend":false},"metadata":{"annotations":{"aerial.dev/legacy-bootstrap-suspend":null}}}`
)

func isK8sNotFound(stderr []byte, err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(string(stderr) + " " + err.Error())
	return strings.Contains(msg, "notfound") || strings.Contains(msg, "not found")
}

func (d *LimaDriver) readCoreKustomizationSuspendState(ctx context.Context) (exists, suspended, marked bool, err error) {
	stdout, stderr, runErr := d.runLima(
		ctx,
		"shell", d.instanceName, "--",
		"sudo", "k3s", "kubectl", "-n", "flux-system",
		"get", "kustomization", "aerial-core",
		"-o", `jsonpath={.spec.suspend}|{.metadata.annotations.aerial\.dev/legacy-bootstrap-suspend}`,
	)
	if runErr != nil {
		if isK8sNotFound(stderr, runErr) {
			return false, false, false, nil
		}
		return false, false, false, runErr
	}
	parts := strings.SplitN(strings.TrimSpace(string(stdout)), "|", 2)
	suspended = len(parts) > 0 && strings.EqualFold(strings.TrimSpace(parts[0]), "true")
	marked = len(parts) > 1 && strings.EqualFold(strings.TrimSpace(parts[1]), "true")
	return true, suspended, marked, nil
}

func (d *LimaDriver) patchCoreKustomization(ctx context.Context, patch string) (bool, error) {
	_, stderr, err := d.runLima(
		ctx,
		"shell", d.instanceName, "--",
		"sudo", "k3s", "kubectl", "-n", "flux-system",
		"patch", "kustomization", "aerial-core",
		"--type=merge", "-p", patch,
	)
	if err != nil {
		if isK8sNotFound(stderr, err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// ResumeCoreReconciliation resumes Flux reconciliation of kustomization/aerial-core only if a
// legacy bootstrap run marked it via aerial.dev/legacy-bootstrap-suspend=true, preserving any
// operator-initiated suspension and ignoring missing Flux resources.
func (d *LimaDriver) ResumeCoreReconciliation(ctx context.Context) error {
	exists, _, marked, err := d.readCoreKustomizationSuspendState(ctx)
	if err != nil {
		return oops.In(errDomain).Wrapf(errors.Join(ErrCoreSuspendStateRead, err), "read Flux aerial-core suspension state")
	}
	if !exists || !marked {
		return nil
	}
	if _, err := d.patchCoreKustomization(ctx, legacyBootstrapResumePatch); err != nil {
		return oops.In(errDomain).Wrapf(err, "resume Flux aerial-core reconciliation")
	}
	return nil
}

// BootstrapLegacySetupWizard upgrades a pre-core-pin setup-wizard deployment in place by fetching
// the pinned TAG_AERIAL_SETUP_WIZARD SHA from core-images.json, temporarily suspending Flux
// kustomization/aerial-core when it is not already suspended (marking it with
// aerial.dev/legacy-bootstrap-suspend=true so later runs can recover even after crashes),
// updating the deployment image via kubectl, waiting for rollout completion, and polling
// /api/updates/core-pin until it stops returning HTTP 404. Callers implementing
// CoreReconcileResumer should invoke ResumeCoreReconciliation once the core-pin update finishes.
func (d *LimaDriver) BootstrapLegacySetupWizard(ctx context.Context) (retErr error) {
	sha, err := d.fetchSetupWizardImageSHA(ctx)
	if err != nil {
		return err
	}
	imageRef := setupWizardImagePrefix + sha
	d.emitProgress("updating_wizard", "Updating setup wizard...", "Upgrading legacy setup-wizard deployment...")
	d.emitLog("Bootstrapping legacy setup-wizard deployment to " + imageRef)

	var suspended bool
	exists, alreadySuspended, marked, stateErr := d.readCoreKustomizationSuspendState(ctx)
	switch {
	case stateErr != nil:
		d.emitLog("Warning: failed to read Flux aerial-core suspension state before legacy setup-wizard bootstrap: " + stateErr.Error())
	case exists && !alreadySuspended:
		var suspendErr error
		suspended, suspendErr = d.patchCoreKustomization(ctx, legacyBootstrapSuspendPatch)
		if suspendErr != nil {
			d.emitLog("Warning: failed to suspend Flux aerial-core before legacy setup-wizard bootstrap: " + suspendErr.Error())
		}
	case exists && alreadySuspended && !marked:
		d.emitLog("Flux aerial-core is already suspended by operator; leaving suspension state untouched")
	}
	if suspended {
		defer func() {
			if retErr != nil {
				resumeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), CoreReconcileResumeTimeout)
				defer cancel()
				if resumeErr := d.ResumeCoreReconciliation(resumeCtx); resumeErr != nil {
					d.emitLog("Warning: failed to resume Flux aerial-core after bootstrap error: " + resumeErr.Error())
				}
			}
		}()
	}

	if _, _, err := d.runLima(
		ctx,
		"shell", d.instanceName, "--",
		"sudo", "k3s", "kubectl", "-n", "default",
		"set", "image", "deployment/setup-wizard", "setup-wizard="+imageRef,
	); err != nil {
		return oops.In(errDomain).Wrapf(err, "bootstrap legacy setup-wizard image")
	}
	if _, _, err := d.runLima(
		ctx,
		"shell", d.instanceName, "--",
		"sudo", "k3s", "kubectl", "-n", "default",
		"rollout", "status", "deployment/setup-wizard", "--timeout=180s",
	); err != nil {
		return oops.In(errDomain).Wrapf(err, "wait for legacy setup-wizard rollout")
	}

	rawWizardURL, err := d.ReadWizardURL(ctx)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "read setup-wizard URL after legacy bootstrap")
	}
	parsed, err := url.Parse(strings.TrimSpace(rawWizardURL))
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return oops.In(errDomain).
			With("wizard_url", RedactWizardURL(rawWizardURL)).
			New("invalid setup-wizard URL after legacy bootstrap")
	}
	origin := parsed.Scheme + "://" + parsed.Host
	corePinURL := (&url.URL{
		Scheme: parsed.Scheme,
		Host:   parsed.Host,
		Path:   "/api/updates/core-pin",
	}).String()
	return d.waitForCorePinReady(ctx, origin, corePinURL)
}

// ReadWizardURL reads the setup-wizard URL from inside the VM, redacting any token in error paths.
func (d *LimaDriver) ReadWizardURL(ctx context.Context) (string, error) {
	stdout, _, err := d.runLima(ctx, "shell", d.instanceName, "--", "sudo", "cat", setupWizardURLPath)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "read setup-wizard URL from VM")
	}
	raw := strings.TrimSpace(string(stdout))
	if raw == "" {
		return "", oops.In(errDomain).New("setup-wizard URL file is empty")
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", oops.In(errDomain).
			With("wizard_url", RedactWizardURL(raw)).
			New("invalid setup-wizard URL returned by VM")
	}
	return raw, nil
}

// TailLogs returns the most recent log lines from the VM, redacting any setup tokens.
func (d *LimaDriver) TailLogs(ctx context.Context, lines int) ([]string, error) {
	if lines <= 0 {
		lines = defaultTailLines
	}
	stdout, _, err := d.runLima(ctx, "shell", d.instanceName, "--", "sudo", "journalctl", "-n", strconv.Itoa(lines), "--no-pager")
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "tail VM logs")
	}
	raw := strings.TrimRight(string(stdout), "\n")
	if raw == "" {
		return []string{}, nil
	}
	parts := strings.Split(raw, "\n")
	out := make([]string, len(parts))
	for i, line := range parts {
		out[i] = RedactWizardURL(line)
	}
	return out, nil
}
