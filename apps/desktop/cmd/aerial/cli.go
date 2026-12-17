package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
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
)

// PersistedConfig stores user CLI preferences across `up`, `restart`, and systemd invocations.
type PersistedConfig struct {
	WizardBind              string `json:"wizard_bind"`
	Profile                 string `json:"profile"`
	CPUs                    int    `json:"cpus,omitempty"`
	MemoryGiB               int    `json:"memory_gib,omitempty"`
	DiskGiB                 int    `json:"disk_gib,omitempty"`
	VMReleaseVersion        string `json:"vm_release_version,omitempty"`
	PendingRefreshVMVersion string `json:"pending_refresh_vm_version,omitempty"`
	Applied                 bool   `json:"applied"`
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
	case "refresh":
		err = c.runRefresh(ctx, rest)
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
  refresh      Upgrade the VM OS/runtime in-place while preserving persistent data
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
		if strings.TrimSpace(cfg.PendingRefreshVMVersion) != "" {
			cfg.VMReleaseVersion = strings.TrimSpace(cfg.PendingRefreshVMVersion)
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
		cfg.PendingRefreshVMVersion = ""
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

func (c *CLI) runRefresh(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("refresh", flag.ContinueOnError)
	fs.SetOutput(c.stderr)
	vmVersion := fs.String("vm-version", c.vmReleaseVersion, "Target VM release version to refresh to")
	noProgress := fs.Bool("no-progress", false, "Suppress download and refresh progress output")
	if err := fs.Parse(args); err != nil {
		return oops.In(errDomain).Wrapf(err, "parse refresh flags")
	}

	vmVersionExplicit := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "vm-version" {
			vmVersionExplicit = true
		}
	})

	cfg, err := c.loadConfig()
	if err != nil {
		return err
	}

	targetVMVersion := strings.TrimSpace(*vmVersion)
	if !vmVersionExplicit && strings.TrimSpace(cfg.PendingRefreshVMVersion) != "" {
		targetVMVersion = strings.TrimSpace(cfg.PendingRefreshVMVersion)
	}
	if targetVMVersion == "" {
		return oops.In(errDomain).New("vm-version cannot be empty")
	}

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

	refresher, ok := driver.(vm.RuntimeRefresher)
	if !ok {
		return oops.In(errDomain).New("VM driver does not support runtime refresh")
	}

	st, err := driver.Status(ctx)
	if err != nil {
		return err
	}
	installed := st.State != "" && st.State != vm.VMStateNotInstalled
	if !installed && strings.TrimSpace(cfg.PendingRefreshVMVersion) == "" {
		return oops.In(errDomain).New("Aerial VM is not installed; run 'aerial up' first")
	}

	imagePath, err := c.imageFetcher.Fetch(ctx, targetVMVersion, c.arch, c.imageDir, c.downloadProgressFunc(*noProgress))
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "fetch VM image")
	}

	vmCfg, err := c.buildVMConfig(cfg, imagePath)
	if err != nil {
		return err
	}

	// Persist pending refresh target before RefreshRuntime deletes the instance so an
	// interrupted or failed refresh can resume via `aerial refresh` or `aerial up`.
	cfg.PendingRefreshVMVersion = targetVMVersion
	if err := c.saveConfig(cfg); err != nil {
		return err
	}

	if installed {
		if err := refresher.RefreshRuntime(ctx, vmCfg); err != nil {
			return err
		}
	} else {
		if err := driver.Start(ctx, vmCfg); err != nil {
			return err
		}
	}

	cfg.VMReleaseVersion = targetVMVersion
	cfg.PendingRefreshVMVersion = ""
	cfg.Applied = true
	if err := c.saveConfig(cfg); err != nil {
		return err
	}

	_, _ = fmt.Fprintf(c.stdout, "Aerial VM runtime refreshed (vm: %s).\n", targetVMVersion)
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
	if cfg.PendingRefreshVMVersion != "" {
		cfg.PendingRefreshVMVersion = ""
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
