package vm

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/samber/oops"
)

const (
	defaultWSLBinary = "wsl.exe"
)

// WSL2DriverConfig configures a WSL2Driver instance.
type WSL2DriverConfig struct {
	WSLPath            string
	DistroDir          string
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

// WSL2Driver manages the local Aerial VM using native Windows Subsystem for Linux 2 (wsl.exe).
type WSL2Driver struct {
	wslPath            string
	distroDir          string
	instanceName       string
	arch               string
	healthURL          string
	healthPollInterval time.Duration
	healthTimeout      time.Duration
	runner             ExecRunner
	httpClient         *http.Client
	imageEnsurer       ImageEnsurer
	portChecker        PortChecker

	progressMu sync.RWMutex
	onProgress func(stage, message, detail string)

	logMu sync.RWMutex
	onLog func(line string)

	keepAliveMu   sync.Mutex
	keepAliveProc BackgroundProcess
}

// NewWSL2Driver constructs a validated WSL2Driver.
func NewWSL2Driver(cfg WSL2DriverConfig) (*WSL2Driver, error) {
	if strings.TrimSpace(cfg.DistroDir) == "" {
		return nil, oops.In(errDomain).New("WSL2 distro directory is required")
	}
	wslPath := strings.TrimSpace(cfg.WSLPath)
	if wslPath == "" {
		wslPath = defaultWSLBinary
	}
	name := strings.TrimSpace(cfg.InstanceName)
	if name == "" {
		name = DefaultInstanceName
	}
	arch := strings.TrimSpace(cfg.Arch)
	if arch == "" {
		arch = runtime.GOARCH
	}
	healthURL := strings.TrimSpace(cfg.HealthURL)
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
	return &WSL2Driver{
		wslPath:            wslPath,
		distroDir:          cfg.DistroDir,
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
func (d *WSL2Driver) SetProgressReporter(fn func(stage, message, detail string)) {
	d.progressMu.Lock()
	d.onProgress = fn
	d.progressMu.Unlock()
}

func (d *WSL2Driver) emitProgress(stage, message, detail string) {
	d.progressMu.RLock()
	fn := d.onProgress
	d.progressMu.RUnlock()
	if fn != nil {
		fn(stage, message, detail)
	}
}

// SetLogReporter attaches or replaces the log callback used during VM operations.
func (d *WSL2Driver) SetLogReporter(fn func(line string)) {
	d.logMu.Lock()
	d.onLog = fn
	d.logMu.Unlock()
}

func (d *WSL2Driver) emitLog(line string) {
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

func (d *WSL2Driver) wslEnv() []string {
	return []string{"WSL_UTF8=1"}
}

func (d *WSL2Driver) runWSL(ctx context.Context, args ...string) ([]byte, []byte, error) {
	stdout, stderr, err := d.runner.Run(ctx, d.wslPath, args, d.wslEnv())
	if err != nil {
		safeStderr := RedactWizardURL(strings.TrimSpace(normalizeWSLOutput(stderr)))
		return stdout, stderr, oops.In(errDomain).
			With("args", args).
			With("stderr", safeStderr).
			Wrapf(err, "wsl.exe %s failed", strings.Join(args, " "))
	}
	return stdout, stderr, nil
}

func (d *WSL2Driver) runWSLStreaming(ctx context.Context, onLine func(string), args ...string) ([]byte, []byte, error) {
	var (
		stdout, stderr []byte
		err            error
	)
	if sr, ok := d.runner.(StreamingExecRunner); ok {
		stdout, stderr, err = sr.RunStreaming(ctx, d.wslPath, args, d.wslEnv(), func(line string) {
			if onLine != nil {
				onLine(normalizeWSLOutput([]byte(line)))
			}
		})
	} else {
		stdout, stderr, err = d.runner.Run(ctx, d.wslPath, args, d.wslEnv())
		if onLine != nil {
			for _, raw := range []string{normalizeWSLOutput(stdout), normalizeWSLOutput(stderr)} {
				for _, line := range strings.Split(raw, "\n") {
					if strings.TrimSpace(line) != "" {
						onLine(line)
					}
				}
			}
		}
	}
	if err != nil {
		safeStderr := RedactWizardURL(strings.TrimSpace(normalizeWSLOutput(stderr)))
		return stdout, stderr, oops.In(errDomain).
			With("args", args).
			With("stderr", safeStderr).
			Wrapf(err, "wsl.exe %s failed", strings.Join(args, " "))
	}
	return stdout, stderr, nil
}

func normalizeWSLOutput(raw []byte) string {
	// Strip UTF-16LE, UTF-16BE, or UTF-8 BOM prefixes if present.
	raw = bytes.TrimPrefix(raw, []byte{0xff, 0xfe})
	raw = bytes.TrimPrefix(raw, []byte{0xfe, 0xff})
	raw = bytes.TrimPrefix(raw, []byte{0xef, 0xbb, 0xbf})

	cleaned := make([]byte, 0, len(raw))
	for _, b := range raw {
		if b == 0x00 || b == '\r' {
			continue
		}
		cleaned = append(cleaned, b)
	}
	return strings.TrimPrefix(string(cleaned), "\ufeff")
}

func isNoInstalledDistributions(text string) bool {
	return strings.Contains(strings.ToLower(text), "no installed distributions")
}

// Status queries wsl.exe --list --verbose and returns the current VMStatus for the Aerial distro.
func (d *WSL2Driver) Status(ctx context.Context) (VMStatus, error) {
	stdout, stderr, err := d.runner.Run(ctx, d.wslPath, []string{"--list", "--verbose"}, d.wslEnv())
	normOut := normalizeWSLOutput(stdout)
	normErr := normalizeWSLOutput(stderr)

	if isNoInstalledDistributions(normOut) || isNoInstalledDistributions(normErr) {
		return VMStatus{State: VMStateNotInstalled, Arch: d.arch}, nil
	}
	if err != nil {
		if strings.TrimSpace(normOut) == "" && strings.TrimSpace(normErr) == "" {
			return VMStatus{State: VMStateNotInstalled, Arch: d.arch}, nil
		}
		safeStderr := RedactWizardURL(strings.TrimSpace(normErr))
		wrapped := oops.In(errDomain).
			With("stderr", safeStderr).
			Wrapf(err, "wsl.exe --list --verbose failed")
		return VMStatus{State: VMStateError, Message: RedactWizardURL(wrapped.Error())}, wrapped
	}

	if strings.TrimSpace(normOut) == "" {
		return VMStatus{State: VMStateNotInstalled, Arch: d.arch}, nil
	}

	for _, rawLine := range strings.Split(normOut, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		// Handle default-distro marker: "* aerial   Running   2" or "*aerial   Running   2".
		line = strings.TrimSpace(strings.TrimPrefix(line, "*"))
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		if strings.EqualFold(fields[0], "NAME") {
			continue
		}
		if fields[0] != d.instanceName {
			continue
		}
		return VMStatus{
			State:   mapWSLStatus(fields[1]),
			Message: fields[1],
			Arch:    d.arch,
		}, nil
	}

	return VMStatus{State: VMStateNotInstalled, Arch: d.arch}, nil
}

func mapWSLStatus(status string) VMState {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "running":
		return VMStateRunning
	case "stopped":
		return VMStateStopped
	case "installing", "starting":
		return VMStateStarting
	default:
		return VMStateError
	}
}

// EnsureImage delegates to the configured ImageEnsurer or verifies that cfg.ImagePath exists.
func (d *WSL2Driver) EnsureImage(ctx context.Context, cfg VMConfig) (string, error) {
	if d.imageEnsurer != nil {
		path, err := d.imageEnsurer(ctx, cfg)
		if err != nil {
			return "", oops.In(errDomain).Wrapf(err, "ensure WSL2 rootfs image")
		}
		return path, nil
	}
	if strings.TrimSpace(cfg.ImagePath) == "" {
		return "", oops.In(errDomain).New("image path is empty and no image ensurer is configured")
	}
	if _, err := os.Stat(cfg.ImagePath); err != nil {
		return "", oops.In(errDomain).With("image_path", cfg.ImagePath).Wrapf(err, "stat WSL2 rootfs image")
	}
	return cfg.ImagePath, nil
}

func (d *WSL2Driver) stopKeepAliveLocked() {
	if d.keepAliveProc != nil {
		d.keepAliveProc.Cancel()
		_ = d.keepAliveProc.Wait()
		d.keepAliveProc = nil
	}
}

func (d *WSL2Driver) startKeepAlive() error {
	bgRunner, ok := d.runner.(BackgroundExecRunner)
	if !ok {
		return oops.In(errDomain).New("exec runner does not support background processes")
	}

	d.keepAliveMu.Lock()
	defer d.keepAliveMu.Unlock()

	d.stopKeepAliveLocked()

	proc, err := bgRunner.StartBackground(
		context.Background(),
		d.wslPath,
		[]string{"-d", d.instanceName, "-u", "root", "--", "sleep", "infinity"},
		d.wslEnv(),
	)
	if err != nil {
		return oops.In(errDomain).With("instance", d.instanceName).Wrapf(err, "start WSL2 keep-alive process")
	}
	d.keepAliveProc = proc
	return nil
}

func (d *WSL2Driver) preflightWSL2(ctx context.Context) error {
	if _, _, err := d.runWSL(ctx, "--status"); err != nil {
		return oops.In(errDomain).Wrapf(err, "WSL2 is not available; run 'wsl --install' in PowerShell as Administrator, reboot, and retry")
	}
	return nil
}

// Start imports the WSL2 distro if not installed, starts a single keep-alive process, and waits for healthz.
func (d *WSL2Driver) Start(ctx context.Context, cfg VMConfig) error {
	cfg = cfg.WithDefaults()

	d.emitLog("Checking WSL2 availability (wsl --status)")
	if err := d.preflightWSL2(ctx); err != nil {
		return err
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

	if status.State == VMStateNotInstalled {
		rootfsPath, err := d.EnsureImage(ctx, cfg)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(d.distroDir, 0o700); err != nil {
			return oops.In(errDomain).With("distro_dir", d.distroDir).Wrapf(err, "create WSL2 distro directory")
		}
		d.emitProgress("booting", "Importing Aerial WSL2 distribution...", "")
		d.emitLog(fmt.Sprintf("Importing WSL2 distribution %q into %s", d.instanceName, d.distroDir))
		if _, _, err := d.runWSLStreaming(ctx, d.emitLog, "--import", d.instanceName, d.distroDir, rootfsPath, "--version", "2"); err != nil {
			return err
		}
		d.emitLog(fmt.Sprintf("WSL2 distribution %q imported", d.instanceName))
	}

	d.emitProgress("booting", "Starting Aerial WSL2 distribution...", "")
	d.emitLog(fmt.Sprintf("Starting WSL2 keep-alive process for %q", d.instanceName))
	if err := d.startKeepAlive(); err != nil {
		return err
	}

	d.emitProgress("waiting_cluster", "Starting k3s and Setup Wizard...", "Waiting for Setup Wizard health check...")
	return waitForHealth(ctx, d.httpClient, d.healthURL, d.healthPollInterval, d.healthTimeout, d.emitProgress, d.emitLog)
}

// Stop cancels the keep-alive process and terminates the WSL2 distro.
func (d *WSL2Driver) Stop(ctx context.Context) error {
	d.keepAliveMu.Lock()
	d.stopKeepAliveLocked()
	d.keepAliveMu.Unlock()

	_, _, err := d.runWSL(ctx, "--terminate", d.instanceName)
	return err
}

// Restart stops and starts the WSL2 distro.
func (d *WSL2Driver) Restart(ctx context.Context, cfg VMConfig) error {
	if err := d.Stop(ctx); err != nil {
		return err
	}
	return d.Start(ctx, cfg)
}

// Reset cancels the keep-alive process, unregisters the WSL2 distro, and removes distroDir.
func (d *WSL2Driver) Reset(ctx context.Context) error {
	d.keepAliveMu.Lock()
	d.stopKeepAliveLocked()
	d.keepAliveMu.Unlock()

	if _, _, err := d.runWSL(ctx, "--unregister", d.instanceName); err != nil {
		return err
	}
	if err := os.RemoveAll(d.distroDir); err != nil {
		return oops.In(errDomain).With("distro_dir", d.distroDir).Wrapf(err, "remove WSL2 distro directory")
	}
	return nil
}

// ReadWizardURL reads the setup-wizard URL from inside the WSL2 distro, redacting any token in error paths.
func (d *WSL2Driver) ReadWizardURL(ctx context.Context) (string, error) {
	stdout, _, err := d.runWSL(ctx, "-d", d.instanceName, "-u", "root", "--", "cat", setupWizardURLPath)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "read setup-wizard URL from WSL2")
	}
	raw := strings.TrimSpace(normalizeWSLOutput(stdout))
	if raw == "" {
		return "", oops.In(errDomain).New("setup-wizard URL file is empty")
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", oops.In(errDomain).
			With("wizard_url", RedactWizardURL(raw)).
			New("invalid setup-wizard URL returned by WSL2")
	}
	return raw, nil
}

// TailLogs returns the most recent log lines from the WSL2 distro, redacting any setup tokens.
func (d *WSL2Driver) TailLogs(ctx context.Context, lines int) ([]string, error) {
	if lines <= 0 {
		lines = defaultTailLines
	}
	stdout, _, err := d.runWSL(ctx, "-d", d.instanceName, "-u", "root", "--", "journalctl", "-n", strconv.Itoa(lines), "--no-pager")
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "tail WSL2 logs")
	}
	raw := strings.TrimRight(normalizeWSLOutput(stdout), "\n")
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

// Close cancels and waits for the keep-alive process cleanly on app exit.
func (d *WSL2Driver) Close() error {
	d.keepAliveMu.Lock()
	d.stopKeepAliveLocked()
	d.keepAliveMu.Unlock()
	return nil
}
