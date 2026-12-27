package vm

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/samber/oops"
)

const (
	errDomain = "desktop.vm"

	DefaultInstanceName       = "aerial"
	DefaultCPUs               = 4
	DefaultMemoryGiB          = 16
	DefaultDiskGiB            = 60
	CompactCPUs               = 2
	CompactMemoryGiB          = 8
	DefaultWizardPort         = 30090
	DefaultGatewayGuestPort   = 80
	DefaultGatewayHostPort    = 30080
	DefaultDataDiskName       = "aerial-data"
	DefaultDataDiskSizeGiB    = 40
	DefaultDataDiskMountPoint = "/mnt/lima-aerial-data"
)

// VMState represents the lifecycle state of the local Aerial VM.
type VMState string

const (
	VMStateNotInstalled VMState = "not_installed"
	VMStateStopped      VMState = "stopped"
	VMStateStarting     VMState = "starting"
	VMStateRunning      VMState = "running"
	VMStateError        VMState = "error"
)

// VMStatus describes the current state and metadata of the local VM.
type VMStatus struct {
	State     VMState `json:"state"`
	Message   string  `json:"message,omitempty"`
	WizardURL string  `json:"wizard_url,omitempty"`
	CPUs      int     `json:"cpus,omitempty"`
	MemoryGiB int     `json:"memory_gib,omitempty"`
	DiskGiB   int     `json:"disk_gib,omitempty"`
	Arch      string  `json:"arch,omitempty"`
}

// VMConfig holds resource and image configuration for the local VM.
type VMConfig struct {
	Name         string `json:"name"`
	CPUs         int    `json:"cpus"`
	MemoryGiB    int    `json:"memory_gib"`
	DiskGiB      int    `json:"disk_gib"`
	ImagePath    string `json:"image_path"`
	Arch         string `json:"arch"`
	VMType       string `json:"vm_type,omitempty"`
	WizardPort   int    `json:"wizard_port"`
	WizardHostIP string `json:"wizard_host_ip,omitempty"`
	GatewayPort  int    `json:"gateway_port"`
}

// DefaultVMConfig returns the standard VM resource profile (4 CPUs, 16 GiB RAM, 60 GiB sparse disk).
func DefaultVMConfig() VMConfig {
	return VMConfig{
		Name:        DefaultInstanceName,
		CPUs:        DefaultCPUs,
		MemoryGiB:   DefaultMemoryGiB,
		DiskGiB:     DefaultDiskGiB,
		Arch:        runtime.GOARCH,
		WizardPort:  DefaultWizardPort,
		GatewayPort: DefaultGatewayHostPort,
	}
}

// CompactVMConfig returns the compact VM resource profile (2 CPUs, 8 GiB RAM, 60 GiB sparse disk).
func CompactVMConfig() VMConfig {
	return VMConfig{
		Name:        DefaultInstanceName,
		CPUs:        CompactCPUs,
		MemoryGiB:   CompactMemoryGiB,
		DiskGiB:     DefaultDiskGiB,
		Arch:        runtime.GOARCH,
		WizardPort:  DefaultWizardPort,
		GatewayPort: DefaultGatewayHostPort,
	}
}

// WithDefaults returns a copy of VMConfig with zero-value fields populated from DefaultVMConfig.
func (c VMConfig) WithDefaults() VMConfig {
	def := DefaultVMConfig()
	if c.Name == "" {
		c.Name = def.Name
	}
	if c.CPUs <= 0 {
		c.CPUs = def.CPUs
	}
	if c.MemoryGiB <= 0 {
		c.MemoryGiB = def.MemoryGiB
	}
	if c.DiskGiB <= 0 {
		c.DiskGiB = def.DiskGiB
	}
	if c.Arch == "" {
		c.Arch = def.Arch
	}
	if c.WizardPort <= 0 {
		c.WizardPort = def.WizardPort
	}
	if c.GatewayPort <= 0 {
		c.GatewayPort = def.GatewayPort
	}
	return c
}

// VMDriver defines the OS-agnostic boundary for managing the local Aerial VM.
type VMDriver interface {
	Status(ctx context.Context) (VMStatus, error)
	EnsureImage(ctx context.Context, cfg VMConfig) (string, error)
	Start(ctx context.Context, cfg VMConfig) error
	Stop(ctx context.Context) error
	Restart(ctx context.Context, cfg VMConfig) error
	Reset(ctx context.Context) error
	ReadWizardURL(ctx context.Context) (string, error)
	TailLogs(ctx context.Context, lines int) ([]string, error)
}

// RuntimeRefresher is an optional interface implemented by VMDriver backends that support
// non-destructive OS/VM runtime upgrades while preserving persistent data.
type RuntimeRefresher interface {
	RefreshRuntime(ctx context.Context, cfg VMConfig) error
}

// DiskPruner is an optional interface implemented by VMDriver backends that support
// reclaiming stale VM caches and unused container images prior to rolling out updates.
type DiskPruner interface {
	PruneDisk(ctx context.Context) error
}

// LegacyWizardBootstrapper is an optional interface implemented by VMDriver backends that can
// upgrade a legacy setup-wizard deployment predating /api/updates/core-pin.
type LegacyWizardBootstrapper interface {
	BootstrapLegacySetupWizard(ctx context.Context) error
}

// CoreReconcileResumeTimeout bounds deferred Flux aerial-core/aerial-config resume cleanup
// attempts so a hung VM shell command cannot block CLI shutdown or GUI completion indefinitely.
const CoreReconcileResumeTimeout = 30 * time.Second

// ManualResumeCoreCmd is the manual recovery command for a stuck legacy bootstrap suspension.
// It resumes aerial-core then aerial-config only when carrying the legacy bootstrap annotation,
// preserving operator-initiated suspensions while surfacing read/patch errors and continuing
// across both resources.
const ManualResumeCoreCmd = `(rc=0; for k in aerial-core aerial-config; do ann=$(kubectl -n flux-system get kustomization "$k" --ignore-not-found -o jsonpath='{.metadata.annotations.aerial\.dev/legacy-bootstrap-suspend}') || { rc=1; continue; }; if [ "$ann" = "true" ]; then kubectl -n flux-system patch kustomization "$k" --type=merge -p '{"spec":{"suspend":false},"metadata":{"annotations":{"aerial.dev/legacy-bootstrap-suspend":null}}}' || rc=1; fi; done; exit "$rc")`

// ErrCoreSuspendStateRead reports that Flux aerial-core/aerial-config suspension state could not
// be read, distinguishing a pure read failure from a failed resume patch of a confirmed marked
// suspension.
var ErrCoreSuspendStateRead = errors.New("read Flux reconciliation suspension state")

// CoreReconcileResumer is an optional interface implemented by VMDriver backends that suspend
// Flux reconciliation of aerial-config and aerial-core during BootstrapLegacySetupWizard so Flux
// cannot revert the bootstrapped setup-wizard image before the core-pin update request completes.
type CoreReconcileResumer interface {
	ResumeCoreReconciliation(ctx context.Context) error
}

// ExecRunner abstracts command execution so VMDriver implementations can be tested hermetically.
type ExecRunner interface {
	Run(ctx context.Context, name string, args []string, env []string) (stdout []byte, stderr []byte, err error)
}

// StreamingExecRunner extends ExecRunner with line-by-line output streaming.
type StreamingExecRunner interface {
	ExecRunner
	RunStreaming(ctx context.Context, name string, args []string, env []string, onLine func(line string)) (stdout []byte, stderr []byte, err error)
}

// BackgroundProcess represents a long-running child process started by BackgroundExecRunner.
type BackgroundProcess interface {
	Cancel()
	Wait() error
}

// BackgroundExecRunner extends ExecRunner with long-running background process management.
type BackgroundExecRunner interface {
	ExecRunner
	StartBackground(ctx context.Context, name string, args []string, env []string) (BackgroundProcess, error)
}

// PortChecker verifies that a host TCP port is available for VM port forwarding.
type PortChecker func(port int) error

type hostPortBinding struct {
	hostIP string
	port   int
}

func defaultCheckHostPort(port int) error {
	return defaultCheckHostPortOnHost("127.0.0.1", port)
}

func defaultCheckHostPortOnHost(hostIP string, port int) error {
	host := strings.TrimSpace(hostIP)
	if host == "" {
		host = "127.0.0.1"
	}
	hosts := []string{host}
	if host == "0.0.0.0" || host == "::" {
		hosts = []string{"127.0.0.1", host}
	}
	for _, h := range hosts {
		ln, err := net.Listen("tcp", net.JoinHostPort(h, strconv.Itoa(port)))
		if err != nil {
			return oops.In(errDomain).
				With("host_ip", h).
				With("port", port).
				Wrapf(err, "host port %d is already in use by another application; free the port and retry", port)
		}
		_ = ln.Close()
	}
	return nil
}

func checkHostPorts(checker PortChecker, ports ...int) error {
	bindings := make([]hostPortBinding, 0, len(ports))
	for _, port := range ports {
		bindings = append(bindings, hostPortBinding{hostIP: "127.0.0.1", port: port})
	}
	return checkHostPortBindings(checker, bindings...)
}

func checkHostPortBindings(checker PortChecker, bindings ...hostPortBinding) error {
	seen := make(map[int]struct{}, len(bindings))
	for _, binding := range bindings {
		if binding.port <= 0 {
			continue
		}
		if _, dup := seen[binding.port]; dup {
			continue
		}
		seen[binding.port] = struct{}{}
		var err error
		if checker != nil {
			err = checker(binding.port)
		} else {
			err = defaultCheckHostPortOnHost(binding.hostIP, binding.port)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// OSExecRunner executes commands via os/exec.
type OSExecRunner struct{}

// Run executes the named binary with args and optional extra environment variables.
func (OSExecRunner) Run(ctx context.Context, name string, args []string, env []string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 2 * time.Second
	configureCmdSysProcAttr(cmd)
	if len(env) > 0 {
		cmd.Env = append(cmd.Environ(), env...)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return stdout.Bytes(), stderr.Bytes(), oops.In(errDomain).With("binary", name).Wrapf(err, "exec %s failed", name)
	}
	return stdout.Bytes(), stderr.Bytes(), nil
}

// RunStreaming executes the named binary, streaming stdout and stderr lines to onLine while capturing full buffers.
func (OSExecRunner) RunStreaming(ctx context.Context, name string, args []string, env []string, onLine func(line string)) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	configureCmdSysProcAttr(cmd)
	if len(env) > 0 {
		cmd.Env = append(cmd.Environ(), env...)
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, oops.In(errDomain).With("binary", name).Wrapf(err, "open stdout pipe for %s", name)
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return nil, nil, oops.In(errDomain).With("binary", name).Wrapf(err, "open stderr pipe for %s", name)
	}
	if err := cmd.Start(); err != nil {
		return nil, nil, oops.In(errDomain).With("binary", name).Wrapf(err, "start %s failed", name)
	}

	var (
		stdoutBuf bytes.Buffer
		stderrBuf bytes.Buffer
		lineMu    sync.Mutex
		wg        sync.WaitGroup
	)
	scanStream := func(r io.Reader, buf *bytes.Buffer) {
		defer wg.Done()
		scanner := bufio.NewScanner(r)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			buf.WriteString(line)
			buf.WriteByte('\n')
			if onLine != nil {
				lineMu.Lock()
				onLine(line)
				lineMu.Unlock()
			}
		}
	}

	wg.Add(2)
	go scanStream(stdoutPipe, &stdoutBuf)
	go scanStream(stderrPipe, &stderrBuf)
	wg.Wait()

	if err := cmd.Wait(); err != nil {
		return stdoutBuf.Bytes(), stderrBuf.Bytes(), oops.In(errDomain).With("binary", name).Wrapf(err, "exec %s failed", name)
	}
	return stdoutBuf.Bytes(), stderrBuf.Bytes(), nil
}

type osBackgroundProcess struct {
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

func (p *osBackgroundProcess) Cancel() {
	p.cancel()
}

func (p *osBackgroundProcess) Wait() error {
	<-p.done
	return p.err
}

// StartBackground starts a long-running child process bound to a cancellable child context.
func (OSExecRunner) StartBackground(ctx context.Context, name string, args []string, env []string) (BackgroundProcess, error) {
	procCtx, cancel := context.WithCancel(ctx)
	cmd := exec.CommandContext(procCtx, name, args...)
	configureCmdSysProcAttr(cmd)
	if len(env) > 0 {
		cmd.Env = append(cmd.Environ(), env...)
	}
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, oops.In(errDomain).With("binary", name).Wrapf(err, "start background %s failed", name)
	}
	proc := &osBackgroundProcess{
		cancel: cancel,
		done:   make(chan struct{}),
	}
	go func() {
		proc.err = cmd.Wait()
		close(proc.done)
	}()
	return proc, nil
}

func waitForHealth(
	ctx context.Context,
	client *http.Client,
	healthURL string,
	pollInterval time.Duration,
	timeout time.Duration,
	emitProgress func(stage, message, detail string),
	emitLog func(line string),
) error {
	pollCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	safeURL := RedactWizardURL(healthURL)
	if emitLog != nil {
		emitLog(fmt.Sprintf("Checking Aerial cluster health at %s...", safeURL))
	}

	if checkHealthOnce(pollCtx, client, healthURL) {
		if emitLog != nil {
			emitLog("Aerial cluster is ready")
		}
		return nil
	}

	startedAt := time.Now()
	lastLogAt := startedAt
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-pollCtx.Done():
			if emitLog != nil {
				emitLog(fmt.Sprintf("Timed out waiting for Aerial cluster health at %s", safeURL))
			}
			return oops.In(errDomain).With("health_url", healthURL).Wrapf(pollCtx.Err(), "timed out waiting for Aerial to become ready")
		case <-ticker.C:
			if emitProgress != nil {
				emitProgress(
					"waiting_cluster",
					"Starting Aerial services...",
					"Waiting for Aerial to become ready...",
				)
			}
			if emitLog != nil && time.Since(lastLogAt) >= 15*time.Second {
				emitLog(fmt.Sprintf("Waiting for Aerial cluster health (%s elapsed)...", time.Since(startedAt).Round(time.Second)))
				lastLogAt = time.Now()
			}
			if checkHealthOnce(pollCtx, client, healthURL) {
				if emitLog != nil {
					emitLog("Aerial cluster is ready")
				}
				return nil
			}
		}
	}
}

func checkHealthOnce(ctx context.Context, client *http.Client, healthURL string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}
