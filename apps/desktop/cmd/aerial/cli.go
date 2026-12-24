package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/apps/desktop/internal/installer"
	"github.com/azylman/aerial/apps/desktop/internal/vm"
)

const (
	defaultWizardBind             = "0.0.0.0"
	defaultProfile                = "standard"
	defaultLogLines               = 100
	configFileName                = "config.json"
	defaultWizardURLRetryInterval = 1 * time.Second
	defaultWizardURLTimeout       = 30 * time.Second
	defaultCorePinHTTPTimeout     = 30 * time.Second
)

var errCorePinUnsupported = errors.New("setup-wizard does not support /api/updates/core-pin")

// PersistedConfig stores user CLI preferences across `up`, `restart`, and systemd invocations.
type PersistedConfig struct {
	WizardBind             string `json:"wizard_bind"`
	Profile                string `json:"profile"`
	CPUs                   int    `json:"cpus,omitempty"`
	MemoryGiB              int    `json:"memory_gib,omitempty"`
	DiskGiB                int    `json:"disk_gib,omitempty"`
	VMReleaseVersion       string `json:"vm_release_version,omitempty"`
	PendingUpdateVMVersion string `json:"pending_update_vm_version,omitempty"`
	Applied                bool   `json:"applied"`
}

// ImageFetcher downloads and verifies the Aerial VM disk image.
type ImageFetcher interface {
	Fetch(ctx context.Context, version, arch, destDir string, progress installer.ProgressFunc) (string, error)
}

// DriverFactory constructs a VMDriver with an optional log callback.
type DriverFactory func(onLog func(line string)) (vm.VMDriver, error)

// PreflightChecker verifies Linux KVM/QEMU prerequisites before downloading or booting.
type PreflightChecker func(opts vm.LinuxPreflightOptions) error

// LANIPDetector returns the host's primary non-loopback IPv4 address.
type LANIPDetector func() string

// TTYDetector reports whether r is attached to an interactive terminal.
type TTYDetector func(r io.Reader) bool

// CLIConfig holds injectable dependencies and paths for CLI.
type CLIConfig struct {
	ReleaseVersion         string
	VMReleaseVersion       string
	ExecPath               string
	DataDir                string
	ConfigDir              string
	ImageDir               string
	LimaHome               string
	Arch                   string
	Username               string
	Hostname               string
	HomeDir                string
	Getenv                 func(string) string
	WizardURLRetryInterval time.Duration
	WizardURLTimeout       time.Duration
	DriverFactory          DriverFactory
	ImageFetcher           ImageFetcher
	PreflightChecker       PreflightChecker
	LANIPDetector          LANIPDetector
	TTYDetector            TTYDetector
	HostResourceDetector   func() vm.HostResources
	SystemdRunner          vm.ExecRunner
	HTTPClient             *http.Client
	Stdin                  io.Reader
	Stdout                 io.Writer
	Stderr                 io.Writer
}

// CLI executes headless Linux Aerial VM commands.
type CLI struct {
	releaseVersion         string
	vmReleaseVersion       string
	execPath               string
	dataDir                string
	configDir              string
	imageDir               string
	limaHome               string
	arch                   string
	username               string
	hostname               string
	homeDir                string
	getenv                 func(string) string
	wizardURLRetryInterval time.Duration
	wizardURLTimeout       time.Duration
	driverFactory          DriverFactory
	imageFetcher           ImageFetcher
	preflight              PreflightChecker
	detectLANIP            LANIPDetector
	isTTY                  TTYDetector
	detectHostResources    func() vm.HostResources
	systemdRunner          vm.ExecRunner
	httpClient             *http.Client
	stdin                  io.Reader
	stdout                 io.Writer
	stderr                 io.Writer
}

// NewCLI creates a CLI with sensible production defaults for omitted dependencies.
func NewCLI(cfg CLIConfig) *CLI {
	relVer := strings.TrimSpace(cfg.ReleaseVersion)
	if relVer == "" {
		relVer = releaseVersion
	}
	vmVer := strings.TrimSpace(cfg.VMReleaseVersion)
	if vmVer == "" {
		vmVer = vmReleaseVersion
	}
	arch := strings.TrimSpace(cfg.Arch)
	if arch == "" {
		arch = runtime.GOARCH
	}
	username := strings.TrimSpace(cfg.Username)
	if username == "" {
		username = "user"
	}
	hostname := strings.TrimSpace(cfg.Hostname)
	if hostname == "" {
		hostname = "localhost"
	}
	stdin := cfg.Stdin
	if stdin == nil {
		stdin = strings.NewReader("")
	}
	stdout := cfg.Stdout
	if stdout == nil {
		stdout = io.Discard
	}
	stderr := cfg.Stderr
	if stderr == nil {
		stderr = io.Discard
	}
	preflight := cfg.PreflightChecker
	if preflight == nil {
		preflight = vm.CheckLinuxKVMPrereqs
	}
	lanIP := cfg.LANIPDetector
	if lanIP == nil {
		lanIP = DetectPrimaryLANIP
	}
	tty := cfg.TTYDetector
	if tty == nil {
		tty = isTerminalReader
	}
	hostResources := cfg.HostResourceDetector
	if hostResources == nil {
		hostResources = vm.DetectHostResources
	}
	systemdRunner := cfg.SystemdRunner
	if systemdRunner == nil {
		systemdRunner = vm.OSExecRunner{}
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultCorePinHTTPTimeout}
	}
	fetcher := cfg.ImageFetcher
	if fetcher == nil {
		fetcher = installer.NewReleaseFetcher(installer.ReleaseFetcherConfig{})
	}
	resolvedExec := resolveExecutablePath(cfg.ExecPath)
	limaHome := cfg.LimaHome
	getenv := cfg.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	wizardRetryInterval := cfg.WizardURLRetryInterval
	if wizardRetryInterval <= 0 {
		wizardRetryInterval = defaultWizardURLRetryInterval
	}
	wizardTimeout := cfg.WizardURLTimeout
	if wizardTimeout <= 0 {
		wizardTimeout = defaultWizardURLTimeout
	}
	driverFactory := cfg.DriverFactory
	if driverFactory == nil {
		driverFactory = func(onLog func(line string)) (vm.VMDriver, error) {
			limaCtlPath, err := vm.ResolveLimaCtlPathWithOptions(vm.LimaCtlResolveOptions{
				ExecPath: resolvedExec,
				Getenv:   getenv,
				LookPath: exec.LookPath,
			})
			if err != nil {
				return nil, err
			}
			return vm.NewLimaDriver(vm.LimaDriverConfig{
				LimaCtlPath: limaCtlPath,
				LimaHome:    limaHome,
				Arch:        arch,
				OnLog:       onLog,
			})
		}
	}

	return &CLI{
		releaseVersion:         relVer,
		vmReleaseVersion:       vmVer,
		execPath:               resolvedExec,
		dataDir:                cfg.DataDir,
		configDir:              cfg.ConfigDir,
		imageDir:               cfg.ImageDir,
		limaHome:               limaHome,
		arch:                   arch,
		username:               username,
		hostname:               hostname,
		homeDir:                cfg.HomeDir,
		getenv:                 getenv,
		wizardURLRetryInterval: wizardRetryInterval,
		wizardURLTimeout:       wizardTimeout,
		driverFactory:          driverFactory,
		imageFetcher:           fetcher,
		preflight:              preflight,
		detectLANIP:            lanIP,
		isTTY:                  tty,
		detectHostResources:    hostResources,
		systemdRunner:          systemdRunner,
		httpClient:             httpClient,
		stdin:                  stdin,
		stdout:                 stdout,
		stderr:                 stderr,
	}
}

func isTerminalReader(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}

// DetectPrimaryLANIP returns the primary outbound IPv4 address using a UDP route probe,
// falling back to scanning local network interfaces for a private IPv4 address.
func DetectPrimaryLANIP() string {
	if conn, err := net.Dial("udp", "1.1.1.1:80"); err == nil {
		defer func() { _ = conn.Close() }()
		if udpAddr, ok := conn.LocalAddr().(*net.UDPAddr); ok && udpAddr.IP != nil {
			if ip4 := udpAddr.IP.To4(); ip4 != nil && !ip4.IsLoopback() {
				return ip4.String()
			}
		}
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return ""
	}
	return selectPrimaryIPv4(addrs)
}

func selectPrimaryIPv4(addrs []net.Addr) string {
	var fallback string
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok || ipNet.IP == nil {
			continue
		}
		ip4 := ipNet.IP.To4()
		if ip4 == nil || ip4.IsLoopback() {
			continue
		}
		if ip4.IsPrivate() {
			return ip4.String()
		}
		if fallback == "" {
			fallback = ip4.String()
		}
	}
	return fallback
}

// Run parses the top-level subcommand and executes it.
func (c *CLI) Run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		c.printUsage()
		return nil
	}
	cmd := args[0]
	rest := args[1:]
	var err error
	switch cmd {
	case "up", "start":
		err = c.runUp(ctx, rest)
	case "stop":
		err = c.runStop(ctx)
	case "restart":
		err = c.runRestart(ctx)
	case "status":
		err = c.runStatus(ctx, rest)
	case "logs":
		err = c.runLogs(ctx, rest)
	case "update":
		err = c.runUpdate(ctx, rest)
	case "reset":
		err = c.runReset(ctx, rest)
	case "service":
		err = c.runService(ctx, rest)
	case "version", "--version", "-v":
		_, _ = fmt.Fprintf(c.stdout, "aerial %s (vm: %s)\n", c.releaseVersion, c.vmReleaseVersion)
		return nil
	case "help", "-h", "--help":
		c.printUsage()
		return nil
	default:
		return oops.In(errDomain).With("command", cmd).Errorf("unknown command %q (run 'aerial help' for usage)", cmd)
	}
	if err != nil {
		return redactError(err)
	}
	return nil
}

func redactError(err error) error {
	if err == nil {
		return nil
	}
	orig := err.Error()
	redacted := vm.RedactWizardURL(orig)
	if redacted == orig {
		return err
	}
	return oops.In(errDomain).New(redacted)
}

func (c *CLI) printUsage() {
	_, _ = fmt.Fprint(c.stdout, `Usage: aerial <command> [flags]

Commands:
  up, start    Boot the Aerial Linux VM and print Setup Wizard / Console URLs
  stop         Stop the running Aerial VM
  restart      Restart the Aerial VM using saved configuration
  status       Show VM state, resources, and access URLs (--json for JSON output)
  logs         Tail redacted VM logs (-n 100)
  update       Check for or apply VM runtime and Aerial Core updates
  reset        Delete the Aerial VM and local state (--yes for non-interactive)
  service      Manage systemd --user auto-start service (install|uninstall|status)
  version      Print CLI and VM release versions
`)
}

func (c *CLI) configPath() string {
	return filepath.Join(c.configDir, configFileName)
}

func (c *CLI) defaultPersistedConfig() PersistedConfig {
	return PersistedConfig{
		WizardBind:       defaultWizardBind,
		Profile:          defaultProfile,
		VMReleaseVersion: c.vmReleaseVersion,
		Applied:          true,
	}
}

func (c *CLI) loadConfig() (PersistedConfig, error) {
	cfg := c.defaultPersistedConfig()
	if strings.TrimSpace(c.configDir) == "" {
		return cfg, nil
	}
	data, err := os.ReadFile(c.configPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return PersistedConfig{}, oops.In(errDomain).With("path", c.configPath()).Wrapf(err, "read CLI config")
	}
	var parsed PersistedConfig
	if err := json.Unmarshal(data, &parsed); err != nil {
		return PersistedConfig{}, oops.In(errDomain).With("path", c.configPath()).Wrapf(err, "parse CLI config")
	}
	cfg = parsed
	if strings.TrimSpace(cfg.WizardBind) == "" {
		cfg.WizardBind = defaultWizardBind
	}
	if strings.TrimSpace(cfg.Profile) == "" {
		cfg.Profile = defaultProfile
	}
	if strings.TrimSpace(cfg.VMReleaseVersion) == "" {
		cfg.VMReleaseVersion = c.vmReleaseVersion
	}
	return cfg, nil
}

func (c *CLI) saveConfig(cfg PersistedConfig) error {
	if strings.TrimSpace(c.configDir) == "" {
		return nil
	}
	if err := os.MkdirAll(c.configDir, 0o755); err != nil {
		return oops.In(errDomain).With("dir", c.configDir).Wrapf(err, "create config directory")
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "encode CLI config")
	}
	data = append(data, '\n')
	if err := os.WriteFile(c.configPath(), data, 0o644); err != nil {
		return oops.In(errDomain).With("path", c.configPath()).Wrapf(err, "write CLI config")
	}
	return nil
}

func (c *CLI) buildVMConfig(cfg PersistedConfig, imagePath string) (vm.VMConfig, error) {
	var vmCfg vm.VMConfig
	switch strings.ToLower(strings.TrimSpace(cfg.Profile)) {
	case "", "standard":
		vmCfg = vm.DefaultVMConfig()
	case "compact":
		vmCfg = vm.CompactVMConfig()
	default:
		return vm.VMConfig{}, oops.In(errDomain).With("profile", cfg.Profile).Errorf("invalid profile %q (expected standard or compact)", cfg.Profile)
	}
	limits := vm.ComputeResourceLimits(c.detectHostResources())
	clamped, _ := vm.ClampVMResources(
		vm.VMResources{CPUs: vmCfg.CPUs, MemoryGiB: vmCfg.MemoryGiB},
		limits,
	)
	vmCfg.CPUs = clamped.CPUs
	vmCfg.MemoryGiB = clamped.MemoryGiB
	if cfg.CPUs > 0 {
		vmCfg.CPUs = cfg.CPUs
	}
	if cfg.MemoryGiB > 0 {
		vmCfg.MemoryGiB = cfg.MemoryGiB
	}
	if cfg.DiskGiB > 0 {
		vmCfg.DiskGiB = cfg.DiskGiB
	}
	vmCfg.Arch = c.arch
	vmCfg.VMType = "qemu"
	vmCfg.WizardHostIP = cfg.WizardBind
	vmCfg.ImagePath = imagePath
	return vmCfg, nil
}

func (c *CLI) runUp(ctx context.Context, args []string) error {
	prevCfg, err := c.loadConfig()
	if err != nil {
		return err
	}
	cfg := prevCfg

	fs := flag.NewFlagSet("up", flag.ContinueOnError)
	fs.SetOutput(c.stderr)
	wizardBind := fs.String("wizard-bind", cfg.WizardBind, "Host IP to bind Setup Wizard port (0.0.0.0 or 127.0.0.1)")
	profile := fs.String("profile", cfg.Profile, "VM resource profile: standard or compact")
	cpus := fs.Int("cpus", cfg.CPUs, "Override vCPU count")
	memory := fs.Int("memory", cfg.MemoryGiB, "Override memory in GiB")
	disk := fs.Int("disk", cfg.DiskGiB, "Override disk size in GiB")
	noProgress := fs.Bool("no-progress", false, "Suppress download and boot progress output")
	if err := fs.Parse(args); err != nil {
		return oops.In(errDomain).Wrapf(err, "parse up flags")
	}

	visited := make(map[string]bool)
	fs.Visit(func(f *flag.Flag) {
		visited[f.Name] = true
	})
	if visited["wizard-bind"] {
		cfg.WizardBind = strings.TrimSpace(*wizardBind)
	}
	if visited["profile"] {
		cfg.Profile = strings.ToLower(strings.TrimSpace(*profile))
	}
	if visited["cpus"] {
		cfg.CPUs = *cpus
	}
	if visited["memory"] {
		cfg.MemoryGiB = *memory
	}
	if visited["disk"] {
		cfg.DiskGiB = *disk
	}

	if cfg.WizardBind != "0.0.0.0" && cfg.WizardBind != "127.0.0.1" {
		return oops.In(errDomain).With("wizard_bind", cfg.WizardBind).Errorf("invalid --wizard-bind %q (expected 0.0.0.0 or 127.0.0.1)", cfg.WizardBind)
	}

	// Validate profile before running preflight or saving config.
	if _, err := c.buildVMConfig(cfg, ""); err != nil {
		return err
	}

	// Run Linux KVM/QEMU preflight BEFORE downloading the .qcow2 image.
	if err := c.preflight(vm.LinuxPreflightOptions{Arch: c.arch}); err != nil {
		return err
	}

	var onLog func(line string)
	if !*noProgress {
		onLog = func(line string) {
			_, _ = fmt.Fprintln(c.stderr, vm.RedactWizardURL(line))
		}
	}

	driver, err := c.driverFactory(onLog)
	if err != nil {
		return err
	}

	st, err := driver.Status(ctx)
	if err != nil {
		return err
	}

	installed := st.State != "" && st.State != vm.VMStateNotInstalled
	if installed && visited["disk"] && cfg.DiskGiB > 0 {
		installedDisk := st.DiskGiB
		if installedDisk <= 0 {
			installedDisk = prevCfg.DiskGiB
		}
		if installedDisk <= 0 {
			installedDisk = vm.DefaultDiskGiB
		}
		if cfg.DiskGiB != installedDisk {
			return oops.In(errDomain).With("disk_gib", cfg.DiskGiB).With("installed_disk_gib", installedDisk).New("--disk cannot be changed on an already-installed VM; run 'aerial reset' first to recreate with a new disk size")
		}
	}

	// Persist the user's requested intent before downloading/starting/restarting (marked
	// unapplied until Start/Restart succeeds) so a failed download or boot never loses flags.
	cfg.Applied = false
	if err := c.saveConfig(cfg); err != nil {
		return err
	}

	var imagePath string
	if !installed {
		if strings.TrimSpace(cfg.PendingUpdateVMVersion) != "" {
			cfg.VMReleaseVersion = strings.TrimSpace(cfg.PendingUpdateVMVersion)
		}
		progressFn := c.downloadProgressFunc(*noProgress)
		imagePath, err = c.imageFetcher.Fetch(ctx, cfg.VMReleaseVersion, c.arch, c.imageDir, progressFn)
		if err != nil {
			return oops.In(errDomain).Wrapf(err, "fetch VM image")
		}
	}

	vmCfg, err := c.buildVMConfig(cfg, imagePath)
	if err != nil {
		return err
	}

	configChanged := cfg.WizardBind != prevCfg.WizardBind ||
		cfg.Profile != prevCfg.Profile ||
		cfg.CPUs != prevCfg.CPUs ||
		cfg.MemoryGiB != prevCfg.MemoryGiB

	if st.State == vm.VMStateRunning && (!prevCfg.Applied || configChanged) {
		if err := driver.Restart(ctx, vmCfg); err != nil {
			return err
		}
	} else {
		if err := driver.Start(ctx, vmCfg); err != nil {
			return err
		}
	}

	if !installed {
		cfg.PendingUpdateVMVersion = ""
	}
	cfg.Applied = true
	if err := c.saveConfig(cfg); err != nil {
		return err
	}

	rawWizardURL, err := readWizardURLWithRetry(ctx, driver, c.wizardURLRetryInterval, c.wizardURLTimeout)
	if err != nil {
		return err
	}

	lanIP := ""
	if cfg.WizardBind == "0.0.0.0" {
		lanIP = c.detectLANIP()
	}
	displayWizardURL := rewriteWizardURL(rawWizardURL, cfg.WizardBind, lanIP)
	displayConsoleURL := buildConsoleURL(cfg.WizardBind, lanIP, vmCfg.GatewayPort)
	sshHost := lanIP
	if sshHost == "" {
		sshHost = c.hostname
	}

	_, _ = fmt.Fprintf(c.stdout, "Aerial VM is running.\n")
	_, _ = fmt.Fprintf(c.stdout, "Setup Wizard: %s\n", displayWizardURL)
	_, _ = fmt.Fprintf(c.stdout, "Console:      %s\n", displayConsoleURL)
	_, _ = fmt.Fprintf(c.stdout, "SSH Tunnel:   ssh -L %d:127.0.0.1:%d %s@%s\n", vmCfg.WizardPort, vmCfg.WizardPort, c.username, sshHost)

	if cfg.WizardBind == "0.0.0.0" {
		_, _ = fmt.Fprintf(c.stderr, "WARNING: Setup Wizard is bound to 0.0.0.0:%d and is reachable on your LAN without an auth token. On untrusted networks, re-run with --wizard-bind 127.0.0.1 and use the SSH tunnel command above.\n", vmCfg.WizardPort)
	}
	return nil
}

func readWizardURLWithRetry(ctx context.Context, driver vm.VMDriver, interval, timeout time.Duration) (string, error) {
	if interval <= 0 {
		interval = defaultWizardURLRetryInterval
	}
	if timeout <= 0 {
		timeout = defaultWizardURLTimeout
	}
	deadlineCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	for {
		rawURL, err := driver.ReadWizardURL(deadlineCtx)
		if err == nil {
			return rawURL, nil
		}
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		if deadlineCtx.Err() != nil {
			return "", err
		}
		retry := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			retry.Stop()
			return "", ctx.Err()
		case <-deadlineCtx.Done():
			retry.Stop()
			return "", err
		case <-retry.C:
		}
	}
}

func rewriteWizardURL(rawURL, wizardBind, lanIP string) string {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || wizardBind != "0.0.0.0" || strings.TrimSpace(lanIP) == "" {
		return trimmed
	}
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return trimmed
	}
	host := parsed.Hostname()
	if host != "127.0.0.1" && host != "localhost" {
		return trimmed
	}
	if port := parsed.Port(); port != "" {
		parsed.Host = net.JoinHostPort(lanIP, port)
	} else {
		parsed.Host = lanIP
	}
	return parsed.String()
}

func buildConsoleURL(wizardBind, lanIP string, gatewayPort int) string {
	if gatewayPort <= 0 {
		gatewayPort = vm.DefaultGatewayHostPort
	}
	host := "127.0.0.1"
	if wizardBind == "0.0.0.0" && strings.TrimSpace(lanIP) != "" {
		host = lanIP
	} else if wizardBind != "" && wizardBind != "0.0.0.0" {
		host = wizardBind
	}
	return fmt.Sprintf("http://%s:%d/console/", host, gatewayPort)
}

func (c *CLI) downloadProgressFunc(noProgress bool) installer.ProgressFunc {
	if noProgress {
		return nil
	}
	lastPct := -1
	return func(downloaded, total int64) {
		if total > 0 {
			pct := int((downloaded * 100) / total)
			if pct != lastPct && (pct%10 == 0 || pct == 100) {
				lastPct = pct
				_, _ = fmt.Fprintf(c.stderr, "Downloading VM image: %d%%\n", pct)
			}
		}
	}
}

type vmUpdateChecker interface {
	CheckVMUpdate(ctx context.Context, currentVersion string) (installer.VMUpdateInfo, error)
}

type corePinUpdateInfo struct {
	Available          bool   `json:"available"`
	CurrentCommit      string `json:"current_commit,omitempty"`
	LatestCommit       string `json:"latest_commit,omitempty"`
	NextCommit         string `json:"next_commit,omitempty"`
	PendingCheckpoints int    `json:"pending_checkpoints,omitempty"`
	UpdateAvailable    bool   `json:"update_available"`
}

type corePinPRResult struct {
	HTMLURL string `json:"html_url"`
}

type corePinUpdateResult struct {
	CurrentCommit      string           `json:"current_commit"`
	LatestCommit       string           `json:"latest_commit"`
	NextCommit         string           `json:"next_commit,omitempty"`
	PendingCheckpoints int              `json:"pending_checkpoints,omitempty"`
	PR                 *corePinPRResult `json:"pr,omitempty"`
}

func shortCommitSHA(sha string) string {
	s := strings.TrimSpace(sha)
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

func formatCheckpointStep(pendingCheckpoints int, nextCommit string) string {
	return fmt.Sprintf("Aerial Core · Step 1 of %d (migration checkpoint %s)", pendingCheckpoints+1, shortCommitSHA(nextCommit))
}

func wizardOriginFromURL(rawURL string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "", oops.In(errDomain).Errorf("invalid Setup Wizard URL %q", rawURL)
	}
	return parsed.Scheme + "://" + parsed.Host, nil
}

func (c *CLI) doCorePinRequest(ctx context.Context, method, origin, op string, body []byte, out any) error {
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, origin+"/api/updates/core-pin", bodyReader)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "build %s request", op)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("X-Aerial-Setup", "1")
	req.Header.Set("Origin", origin)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "%s", op)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		rawBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		if resp.StatusCode == http.StatusNotFound {
			return oops.In(errDomain).With("status", resp.StatusCode).Wrapf(errCorePinUnsupported, "%s: HTTP %d: %s", op, resp.StatusCode, strings.TrimSpace(string(rawBody)))
		}
		return oops.In(errDomain).With("status", resp.StatusCode).Errorf("%s: HTTP %d: %s", op, resp.StatusCode, strings.TrimSpace(string(rawBody)))
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return oops.In(errDomain).Wrapf(err, "decode %s response", op)
	}
	return nil
}

func isTransientCorePinError(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "eof") || strings.Contains(msg, "connection reset")
}

func (c *CLI) fetchCorePinStatusWithRetry(ctx context.Context, origin string) (corePinUpdateInfo, error) {
	const maxAttempts = 5
	backoff := 100 * time.Millisecond
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		info, err := c.fetchCorePinStatus(ctx, origin)
		if err == nil {
			return info, nil
		}
		lastErr = err
		if !isTransientCorePinError(err) || attempt == maxAttempts {
			return corePinUpdateInfo{}, err
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return corePinUpdateInfo{}, ctx.Err()
		case <-timer.C:
		}
		backoff *= 2
	}
	return corePinUpdateInfo{}, lastErr
}

func (c *CLI) fetchCorePinStatus(ctx context.Context, origin string) (corePinUpdateInfo, error) {
	var info corePinUpdateInfo
	err := c.doCorePinRequest(ctx, http.MethodGet, origin, "check Aerial Core updates", nil, &info)
	return info, err
}

func (c *CLI) applyCorePinUpdate(ctx context.Context, origin string) (corePinUpdateResult, error) {
	var res corePinUpdateResult
	err := c.doCorePinRequest(ctx, http.MethodPost, origin, "apply Aerial Core update", []byte("{}"), &res)
	return res, err
}

func (c *CLI) checkVMRuntimeUpdate(ctx context.Context, cfg PersistedConfig, targetVMVersion string, vmVersionExplicit bool) (bool, string, error) {
	if strings.TrimSpace(cfg.PendingUpdateVMVersion) != "" {
		return true, targetVMVersion, nil
	}
	if !vmVersionExplicit {
		if checker, ok := c.imageFetcher.(vmUpdateChecker); ok {
			info, err := checker.CheckVMUpdate(ctx, cfg.VMReleaseVersion)
			if err != nil {
				return false, "", oops.In(errDomain).Wrapf(err, "check VM runtime updates")
			}
			resolved := strings.TrimSpace(info.LatestVersion)
			if resolved == "" {
				resolved = targetVMVersion
			}
			return info.UpdateAvailable, resolved, nil
		}
	}
	return strings.TrimSpace(cfg.VMReleaseVersion) != targetVMVersion, targetVMVersion, nil
}

func (c *CLI) runUpdate(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	fs.SetOutput(c.stderr)
	checkOnly := fs.Bool("check", false, "Check for available updates without applying them")
	coreOnly := fs.Bool("core", false, "Update Aerial Core only")
	runtimeOnly := fs.Bool("runtime", false, "Update VM Runtime only")
	force := fs.Bool("force", false, "Force VM Runtime image re-download and refresh even if version matches")
	vmVersion := fs.String("vm-version", c.vmReleaseVersion, "Target VM release version override")
	noProgress := fs.Bool("no-progress", false, "Suppress download and refresh progress output")
	if err := fs.Parse(args); err != nil {
		return oops.In(errDomain).Wrapf(err, "parse update flags")
	}

	vmVersionExplicit := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "vm-version" {
			vmVersionExplicit = true
		}
	})

	wantCore := *coreOnly
	wantRuntime := *runtimeOnly
	if !wantCore && !wantRuntime {
		wantCore = true
		wantRuntime = true
	}

	cfg, err := c.loadConfig()
	if err != nil {
		return err
	}

	targetVMVersion := strings.TrimSpace(*vmVersion)
	if !vmVersionExplicit && strings.TrimSpace(cfg.PendingUpdateVMVersion) != "" {
		targetVMVersion = strings.TrimSpace(cfg.PendingUpdateVMVersion)
	}
	if wantRuntime && targetVMVersion == "" {
		return oops.In(errDomain).New("vm-version cannot be empty")
	}

	if *checkOnly {
		return c.runUpdateCheck(ctx, cfg, wantRuntime, wantCore, targetVMVersion, vmVersionExplicit)
	}

	var driver vm.VMDriver
	if wantRuntime {
		var runtimeErr error
		driver, runtimeErr = c.applyRuntimeUpdate(ctx, &cfg, targetVMVersion, vmVersionExplicit, *force, *noProgress)
		if runtimeErr != nil {
			return runtimeErr
		}
	}

	if wantCore {
		if err := c.applyCoreUpdate(ctx, driver); err != nil {
			return err
		}
	}

	return nil
}

func (c *CLI) runUpdateCheck(ctx context.Context, cfg PersistedConfig, wantRuntime, wantCore bool, targetVMVersion string, vmVersionExplicit bool) error {
	if wantRuntime {
		hasUpdate, resolvedVersion, err := c.checkVMRuntimeUpdate(ctx, cfg, targetVMVersion, vmVersionExplicit)
		if err != nil {
			return err
		}
		if hasUpdate {
			_, _ = fmt.Fprintf(c.stdout, "VM Runtime: update available (%s -> %s)\n", cfg.VMReleaseVersion, resolvedVersion)
		} else {
			_, _ = fmt.Fprintf(c.stdout, "VM Runtime: up to date (%s)\n", cfg.VMReleaseVersion)
		}
	}

	if wantCore {
		driver, err := c.driverFactory(nil)
		if err != nil {
			return err
		}
		rawWizardURL, err := driver.ReadWizardURL(ctx)
		if err != nil {
			return err
		}
		origin, err := wizardOriginFromURL(rawWizardURL)
		if err != nil {
			return err
		}
		info, err := c.fetchCorePinStatus(ctx, origin)
		if err != nil {
			if errors.Is(err, errCorePinUnsupported) {
				_, _ = fmt.Fprintln(c.stdout, "Aerial Core: legacy setup-wizard (will bootstrap automatically on 'aerial update')")
				return nil
			}
			return err
		}
		if !info.Available {
			_, _ = fmt.Fprintln(c.stdout, "Aerial Core: unavailable")
		} else if info.UpdateAvailable {
			if info.PendingCheckpoints > 0 {
				_, _ = fmt.Fprintln(c.stdout, formatCheckpointStep(info.PendingCheckpoints, info.NextCommit))
				_, _ = fmt.Fprintln(c.stdout, "Run 'aerial update' again once this rollout finishes.")
			} else {
				_, _ = fmt.Fprintf(c.stdout, "Aerial Core: update available (%s -> %s)\n", shortCommitSHA(info.CurrentCommit), shortCommitSHA(info.LatestCommit))
			}
		} else {
			_, _ = fmt.Fprintf(c.stdout, "Aerial Core: up to date (%s)\n", shortCommitSHA(info.CurrentCommit))
		}
	}

	return nil
}

func (c *CLI) applyRuntimeUpdate(ctx context.Context, cfg *PersistedConfig, targetVMVersion string, vmVersionExplicit, force, noProgress bool) (vm.VMDriver, error) {
	pendingResume := strings.TrimSpace(cfg.PendingUpdateVMVersion) != ""
	needsUpdate := force || vmVersionExplicit || pendingResume
	if !needsUpdate {
		hasUpdate, resolvedVersion, err := c.checkVMRuntimeUpdate(ctx, *cfg, targetVMVersion, false)
		if err != nil {
			return nil, err
		}
		needsUpdate = hasUpdate
		if resolvedVersion != "" {
			targetVMVersion = resolvedVersion
		}
	}
	if !needsUpdate {
		_, _ = fmt.Fprintf(c.stdout, "VM Runtime is already up to date (vm: %s).\n", cfg.VMReleaseVersion)
		return nil, nil
	}

	if err := c.preflight(vm.LinuxPreflightOptions{Arch: c.arch}); err != nil {
		return nil, err
	}

	var onLog func(line string)
	if !noProgress {
		onLog = func(line string) {
			_, _ = fmt.Fprintln(c.stderr, vm.RedactWizardURL(line))
		}
	}

	driver, err := c.driverFactory(onLog)
	if err != nil {
		return nil, err
	}

	refresher, ok := driver.(vm.RuntimeRefresher)
	if !ok {
		return nil, oops.In(errDomain).New("VM driver does not support runtime refresh")
	}

	st, err := driver.Status(ctx)
	if err != nil {
		return nil, err
	}
	installed := st.State != "" && st.State != vm.VMStateNotInstalled
	if !installed && !pendingResume {
		return nil, oops.In(errDomain).New("Aerial VM is not installed; run 'aerial up' first")
	}

	imagePath, err := c.imageFetcher.Fetch(ctx, targetVMVersion, c.arch, c.imageDir, c.downloadProgressFunc(noProgress))
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "fetch VM image")
	}

	vmCfg, err := c.buildVMConfig(*cfg, imagePath)
	if err != nil {
		return nil, err
	}

	// Persist pending update target before RefreshRuntime deletes the instance so an
	// interrupted or failed update can resume via `aerial update` or `aerial up`.
	cfg.PendingUpdateVMVersion = targetVMVersion
	if err := c.saveConfig(*cfg); err != nil {
		return nil, err
	}

	if installed {
		if err := refresher.RefreshRuntime(ctx, vmCfg); err != nil {
			return nil, err
		}
	} else {
		if err := driver.Start(ctx, vmCfg); err != nil {
			return nil, err
		}
	}

	cfg.VMReleaseVersion = targetVMVersion
	cfg.PendingUpdateVMVersion = ""
	cfg.Applied = true
	if err := c.saveConfig(*cfg); err != nil {
		return nil, err
	}

	_, _ = fmt.Fprintf(c.stdout, "VM Runtime updated (vm: %s).\n", targetVMVersion)
	return driver, nil
}

func (c *CLI) resumeCoreReconciliation(ctx context.Context, driver vm.VMDriver) {
	resumer, ok := driver.(vm.CoreReconcileResumer)
	if !ok {
		return
	}
	resumeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), vm.CoreReconcileResumeTimeout)
	defer cancel()
	const maxAttempts = 3
	backoff := 100 * time.Millisecond
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := resumer.ResumeCoreReconciliation(resumeCtx); err == nil {
			return
		} else {
			lastErr = err
		}
		if attempt == maxAttempts {
			break
		}
		timer := time.NewTimer(backoff)
		select {
		case <-resumeCtx.Done():
			timer.Stop()
			lastErr = resumeCtx.Err()
		case <-timer.C:
		}
		if resumeCtx.Err() != nil {
			break
		}
		backoff *= 2
	}
	if errors.Is(lastErr, vm.ErrCoreSuspendStateRead) {
		_, _ = fmt.Fprintf(
			c.stderr,
			"Warning: could not check Flux aerial-core/aerial-config suspension state: %v\n",
			lastErr,
		)
		return
	}
	_, _ = fmt.Fprintf(
		c.stderr,
		"Warning: failed to resume Flux aerial-core/aerial-config reconciliation: %v\nTo recover manually, run inside the VM: %s\n",
		lastErr,
		vm.ManualResumeCoreCmd,
	)
}

func (c *CLI) applyCoreUpdate(ctx context.Context, driver vm.VMDriver) error {
	if driver == nil {
		var err error
		driver, err = c.driverFactory(nil)
		if err != nil {
			return err
		}
	}

	rawWizardURL, err := driver.ReadWizardURL(ctx)
	if err != nil {
		return err
	}
	// Always attempt recovery of any aerial-core suspension left behind by an earlier
	// interrupted or failed legacy bootstrap once the VM is reachable, even when this
	// run does not enter the legacy-bootstrap branch.
	defer c.resumeCoreReconciliation(ctx, driver)
	origin, err := wizardOriginFromURL(rawWizardURL)
	if err != nil {
		return err
	}
	info, err := c.fetchCorePinStatus(ctx, origin)
	if err != nil {
		if !errors.Is(err, errCorePinUnsupported) {
			return err
		}
		bootstrapper, ok := driver.(vm.LegacyWizardBootstrapper)
		if !ok {
			return err
		}
		_, _ = fmt.Fprintln(c.stdout, "Detected legacy setup-wizard; bootstrapping latest setup-wizard image...")
		if bootErr := bootstrapper.BootstrapLegacySetupWizard(ctx); bootErr != nil {
			return oops.In(errDomain).Wrapf(bootErr, "bootstrap legacy setup-wizard")
		}
		info, err = c.fetchCorePinStatusWithRetry(ctx, origin)
		if err != nil {
			return err
		}
	}
	if !info.Available {
		_, _ = fmt.Fprintln(c.stdout, "Aerial Core: unavailable")
		return nil
	}
	if !info.UpdateAvailable {
		_, _ = fmt.Fprintf(c.stdout, "Aerial Core is already up to date (%s).\n", shortCommitSHA(info.CurrentCommit))
		return nil
	}

	res, err := c.applyCorePinUpdate(ctx, origin)
	if err != nil {
		return err
	}
	if res.PendingCheckpoints > 0 {
		_, _ = fmt.Fprintln(c.stdout, formatCheckpointStep(res.PendingCheckpoints, res.NextCommit))
		_, _ = fmt.Fprintln(c.stdout, "Run 'aerial update' again once this rollout finishes.")
		return nil
	}
	_, _ = fmt.Fprintf(c.stdout, "Aerial Core updated (%s -> %s).\n", shortCommitSHA(res.CurrentCommit), shortCommitSHA(res.LatestCommit))
	if res.PR != nil && strings.TrimSpace(res.PR.HTMLURL) != "" {
		_, _ = fmt.Fprintf(c.stdout, "PR: %s\n", res.PR.HTMLURL)
	}
	return nil
}

func (c *CLI) runStop(ctx context.Context) error {
	driver, err := c.driverFactory(nil)
	if err != nil {
		return err
	}
	if err := driver.Stop(ctx); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(c.stdout, "Aerial VM stopped.")
	return nil
}

func (c *CLI) runRestart(ctx context.Context) error {
	cfg, err := c.loadConfig()
	if err != nil {
		return err
	}
	vmCfg, err := c.buildVMConfig(cfg, "")
	if err != nil {
		return err
	}
	driver, err := c.driverFactory(nil)
	if err != nil {
		return err
	}
	if err := driver.Restart(ctx, vmCfg); err != nil {
		return err
	}
	cfg.Applied = true
	if err := c.saveConfig(cfg); err != nil {
		return err
	}
	_, _ = fmt.Fprintln(c.stdout, "Aerial VM restarted.")
	return nil
}

type statusOutput struct {
	State      vm.VMState `json:"state"`
	Message    string     `json:"message,omitempty"`
	CPUs       int        `json:"cpus,omitempty"`
	MemoryGiB  int        `json:"memory_gib,omitempty"`
	DiskGiB    int        `json:"disk_gib,omitempty"`
	Arch       string     `json:"arch,omitempty"`
	WizardBind string     `json:"wizard_bind,omitempty"`
	WizardURL  string     `json:"wizard_url,omitempty"`
	ConsoleURL string     `json:"console_url,omitempty"`
}

func (c *CLI) runStatus(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(c.stderr)
	asJSON := fs.Bool("json", false, "Output status as JSON")
	if err := fs.Parse(args); err != nil {
		return oops.In(errDomain).Wrapf(err, "parse status flags")
	}

	cfg, err := c.loadConfig()
	if err != nil {
		return err
	}
	driver, err := c.driverFactory(nil)
	if err != nil {
		return err
	}
	st, err := driver.Status(ctx)
	if err != nil {
		return err
	}

	msg := vm.RedactWizardURL(st.Message)
	wizardBind := cfg.WizardBind
	wizardURL := ""
	consoleURL := ""
	if !cfg.Applied {
		wizardBind = "pending"
		pendingNote := "configuration changes are pending; run 'aerial up' to apply"
		if msg == "" {
			msg = pendingNote
		} else {
			msg = msg + "; " + pendingNote
		}
	} else {
		lanIP := ""
		if cfg.WizardBind == "0.0.0.0" {
			lanIP = c.detectLANIP()
		}
		wizardURL = st.WizardURL
		if wizardURL == "" && st.State == vm.VMStateRunning {
			if readURL, readErr := driver.ReadWizardURL(ctx); readErr == nil {
				wizardURL = readURL
			}
		}
		if wizardURL != "" {
			wizardURL = rewriteWizardURL(wizardURL, cfg.WizardBind, lanIP)
		}
		if st.State == vm.VMStateRunning {
			consoleURL = buildConsoleURL(cfg.WizardBind, lanIP, vm.DefaultGatewayHostPort)
		}
	}

	out := statusOutput{
		State:      st.State,
		Message:    msg,
		CPUs:       st.CPUs,
		MemoryGiB:  st.MemoryGiB,
		DiskGiB:    st.DiskGiB,
		Arch:       st.Arch,
		WizardBind: wizardBind,
		WizardURL:  wizardURL,
		ConsoleURL: consoleURL,
	}

	if *asJSON {
		enc := json.NewEncoder(c.stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(out); err != nil {
			return oops.In(errDomain).Wrapf(err, "encode status JSON")
		}
		return nil
	}

	_, _ = fmt.Fprintf(c.stdout, "State:        %s\n", out.State)
	if out.Arch != "" {
		_, _ = fmt.Fprintf(c.stdout, "Arch:         %s\n", out.Arch)
	}
	if out.CPUs > 0 || out.MemoryGiB > 0 || out.DiskGiB > 0 {
		_, _ = fmt.Fprintf(c.stdout, "Resources:    %d CPUs, %d GiB RAM, %d GiB Disk\n", out.CPUs, out.MemoryGiB, out.DiskGiB)
	}
	if out.WizardURL != "" {
		_, _ = fmt.Fprintf(c.stdout, "Setup Wizard: %s\n", out.WizardURL)
	}
	if out.ConsoleURL != "" {
		_, _ = fmt.Fprintf(c.stdout, "Console:      %s\n", out.ConsoleURL)
	}
	if out.Message != "" {
		_, _ = fmt.Fprintf(c.stdout, "Message:      %s\n", out.Message)
	}
	return nil
}

func (c *CLI) runLogs(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	fs.SetOutput(c.stderr)
	lines := fs.Int("n", defaultLogLines, "Number of log lines to tail")
	if err := fs.Parse(args); err != nil {
		return oops.In(errDomain).Wrapf(err, "parse logs flags")
	}

	driver, err := c.driverFactory(nil)
	if err != nil {
		return err
	}
	logLines, err := driver.TailLogs(ctx, *lines)
	if err != nil {
		return err
	}
	for _, line := range logLines {
		_, _ = fmt.Fprintln(c.stdout, vm.RedactWizardURL(line))
	}
	return nil
}

func (c *CLI) runReset(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("reset", flag.ContinueOnError)
	fs.SetOutput(c.stderr)
	yes := fs.Bool("yes", false, "Confirm VM reset without interactive prompt")
	if err := fs.Parse(args); err != nil {
		return oops.In(errDomain).Wrapf(err, "parse reset flags")
	}

	if !*yes {
		if !c.isTTY(c.stdin) {
			return oops.In(errDomain).New("refusing to reset VM in non-interactive mode; re-run with --yes to confirm")
		}
		_, _ = fmt.Fprint(c.stderr, "This will permanently delete the Aerial VM and all local data. Type 'yes' to confirm: ")
		reader := bufio.NewReader(c.stdin)
		resp, err := reader.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return oops.In(errDomain).Wrapf(err, "read reset confirmation")
		}
		answer := strings.ToLower(strings.TrimSpace(resp))
		if answer != "yes" && answer != "y" {
			_, _ = fmt.Fprintln(c.stdout, "Reset cancelled.")
			return nil
		}
	}

	driver, err := c.driverFactory(nil)
	if err != nil {
		return err
	}
	if err := driver.Reset(ctx); err != nil {
		return err
	}
	cfg, err := c.loadConfig()
	if err != nil {
		return err
	}
	if cfg.PendingUpdateVMVersion != "" {
		cfg.PendingUpdateVMVersion = ""
		if err := c.saveConfig(cfg); err != nil {
			return err
		}
	}
	_, _ = fmt.Fprintln(c.stdout, "Aerial VM reset complete.")
	return nil
}

func (c *CLI) runService(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return oops.In(errDomain).New("usage: aerial service <install|uninstall|status>")
	}
	switch args[0] {
	case "install":
		aerialLimaCtl := ""
		if c.getenv != nil {
			aerialLimaCtl = c.getenv("AERIAL_LIMACTL")
		}
		return InstallSystemdServiceWithEnv(ctx, c.systemdRunner, c.homeDir, c.execPath, c.username, aerialLimaCtl, c.stdout, c.stderr)
	case "uninstall":
		return UninstallSystemdService(ctx, c.systemdRunner, c.homeDir, c.stdout)
	case "status":
		return SystemdServiceStatus(ctx, c.systemdRunner, c.homeDir, c.stdout)
	default:
		return oops.In(errDomain).With("subcommand", args[0]).Errorf("unknown service subcommand %q (expected install, uninstall, or status)", args[0])
	}
}
