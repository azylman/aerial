package vm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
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
	defaultHealthTimeout      = 5 * time.Minute
	setupWizardURLPath        = "/var/lib/aerial/setup-wizard-url.txt"
	defaultTailLines          = 100
)

var (
	tokenParamPattern = regexp.MustCompile(`(?i)([?&]token=)[^&\s"']+`)
	limaMsgPattern    = regexp.MustCompile(`\bmsg="((?:[^"\\]|\\.)*)"`)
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
	runner             ExecRunner
	httpClient         *http.Client
	imageEnsurer       ImageEnsurer
	portChecker        PortChecker
	progressMu         sync.RWMutex
	onProgress         func(stage, message, detail string)
	logMu              sync.RWMutex
	onLog              func(line string)
}

// DefaultLimaHome returns the isolated LIMA_HOME directory under macOS Application Support.
func DefaultLimaHome(homeDir string) string {
	return filepath.Join(homeDir, "Library", "Application Support", "Aerial", "lima")
}

// ResolveLimaCtlPath locates the limactl binary bundled inside Aerial.app relative to execPath,
// falling back to lookPath("limactl") when running outside an app bundle (e.g. local development).
func ResolveLimaCtlPath(execPath string, lookPath func(string) (string, error)) (string, error) {
	trimmed := strings.TrimSpace(execPath)
	var bundled string
	if trimmed != "" {
		bundled = filepath.Clean(filepath.Join(filepath.Dir(trimmed), "..", "Resources", "lima", "bin", "limactl"))
		if info, err := os.Stat(bundled); err == nil && !info.IsDir() {
			return bundled, nil
		}
	}
	if lookPath != nil {
		if found, err := lookPath("limactl"); err == nil && strings.TrimSpace(found) != "" {
			return found, nil
		}
	}
	return "", oops.In(errDomain).
		With("exec_path", trimmed).
		With("bundled_path", bundled).
		New("bundled limactl not found and limactl is not in PATH")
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
	portChecker := cfg.PortChecker
	if portChecker == nil {
		portChecker = defaultCheckHostPort
	}
	return &LimaDriver{
		limaCtlPath:        cfg.LimaCtlPath,
		limaHome:           cfg.LimaHome,
		instanceName:       name,
		arch:               arch,
		healthURL:          healthURL,
		healthPollInterval: pollInterval,
		healthTimeout:      healthTimeout,
		runner:             runner,
		httpClient:         client,
		imageEnsurer:       cfg.ImageEnsurer,
		portChecker:        portChecker,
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
	VMType       string            `yaml:"vmType"`
	Arch         string            `yaml:"arch"`
	Rosetta      *limaRosetta      `yaml:"rosetta,omitempty"`
	Containerd   *limaContainerd   `yaml:"containerd,omitempty"`
	CPUs         int               `yaml:"cpus"`
	Memory       string            `yaml:"memory"`
	Disk         string            `yaml:"disk"`
	Images       []limaImage       `yaml:"images"`
	PortForwards []limaPortForward `yaml:"portForwards"`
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

	var limaArch string
	var rosetta *limaRosetta
	switch strings.ToLower(cfg.Arch) {
	case "arm64", "aarch64":
		limaArch = "aarch64"
		rosetta = &limaRosetta{Enabled: true, Binfmt: true}
	case "amd64", "x86_64":
		limaArch = "x86_64"
	default:
		return nil, oops.In(errDomain).With("arch", cfg.Arch).Errorf("unsupported VM architecture %q", cfg.Arch)
	}

	tpl := limaTemplate{
		VMType:     "vz",
		Arch:       limaArch,
		Rosetta:    rosetta,
		Containerd: &limaContainerd{System: false, User: false},
		CPUs:       cfg.CPUs,
		Memory:     fmt.Sprintf("%dGiB", cfg.MemoryGiB),
		Disk:       fmt.Sprintf("%dGiB", cfg.DiskGiB),
		Images: []limaImage{
			{Location: cfg.ImagePath, Arch: limaArch},
		},
		PortForwards: []limaPortForward{
			{
				GuestPort: cfg.WizardPort,
				HostPort:  cfg.WizardPort,
				HostIP:    "127.0.0.1",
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
		strings.Contains(detail, "[VZ] - vm state change: running"):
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

// Status queries limactl list --json and returns the current VMStatus for the Aerial instance.
func (d *LimaDriver) Status(ctx context.Context) (VMStatus, error) {
	stdout, _, err := d.runLima(ctx, "list", "--json")
	if err != nil {
		return VMStatus{State: VMStateError, Message: RedactWizardURL(err.Error())}, err
	}

	scanner := bufio.NewScanner(bytes.NewReader(stdout))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var entry limaListEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			return VMStatus{State: VMStateError}, oops.In(errDomain).Wrapf(err, "parse limactl list json")
		}
		if entry.Name != d.instanceName {
			continue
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
	if err := scanner.Err(); err != nil {
		return VMStatus{State: VMStateError}, oops.In(errDomain).Wrapf(err, "scan limactl list output")
	}

	return VMStatus{State: VMStateNotInstalled, Arch: d.arch}, nil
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
		if err := checkHostPorts(d.portChecker, cfg.WizardPort, cfg.GatewayPort); err != nil {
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

// Reset forcefully deletes the Lima VM instance.
func (d *LimaDriver) Reset(ctx context.Context) error {
	_, _, err := d.runLima(ctx, "delete", "--force", d.instanceName)
	return err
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
