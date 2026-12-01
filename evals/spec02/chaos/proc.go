package chaos

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	defaultHealthTimeout = 15 * time.Second
	defaultStartStagger  = 250 * time.Millisecond
	defaultMultiSettle   = 150 * time.Millisecond
	defaultBinaryPrefix  = "forge"
)

var errProcessExitedEarly = errors.New("process exited before becoming healthy")

// ProcessConfig configures a single Forge process replica (one or more co-launched binaries).
type ProcessConfig struct {
	BinaryPath          string
	BinaryPaths         []string
	WorkDir             string
	HTTPPort            int
	RestatePort         int
	RestateAdvertiseURL string
	DatabaseURL         string
	NATSURL             string
	RestateIngressURL   string
	RestateAdminURL     string
	ExtraEnv            []string
	HealthTimeout       time.Duration
	StartStagger        time.Duration
	HTTPClient          *http.Client
}

func (cfg ProcessConfig) resolvedBinaryPaths() []string {
	if len(cfg.BinaryPaths) > 0 {
		out := make([]string, 0, len(cfg.BinaryPaths))
		for _, p := range cfg.BinaryPaths {
			if p != "" {
				out = append(out, p)
			}
		}
		return out
	}
	if cfg.BinaryPath != "" {
		return []string{cfg.BinaryPath}
	}
	return nil
}

// ProcessHandle represents a running Forge process replica.
type ProcessHandle interface {
	PID() int
	Kill() error
	Stop(ctx context.Context) error
	Wait() error
	Logs() string
	BaseURL() string
	RestateURL() string
}

// CommandRunner executes external commands (e.g. go list, go build).
type CommandRunner interface {
	Run(ctx context.Context, dir, name string, args ...string) (string, error)
}

// OSCommandRunner executes commands via os/exec.
type OSCommandRunner struct{}

// Run executes name with args in dir and returns combined stdout/stderr.
func (OSCommandRunner) Run(ctx context.Context, dir, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	out, err := cmd.CombinedOutput()
	return string(out), err
}

type childProcess struct {
	name   string
	cmd    *exec.Cmd
	doneCh chan struct{}
	mu     sync.Mutex
	err    error
	buf    *syncBuffer
}

type osProcessHandle struct {
	children   []*childProcess
	baseURL    string
	restateURL string
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// StartProcess spawns one or more compiled Forge binaries as a single logical replica
// with shared environment variables and waits for GET /healthz to return 200 OK.
func StartProcess(ctx context.Context, cfg ProcessConfig) (ProcessHandle, error) {
	paths := cfg.resolvedBinaryPaths()
	if len(paths) == 0 {
		return nil, errors.New("binary path is required")
	}
	if cfg.HTTPPort == 0 {
		p, err := AllocatePort(ctx)
		if err != nil {
			return nil, fmt.Errorf("allocate HTTP port: %w", err)
		}
		cfg.HTTPPort = p
	}
	if cfg.RestatePort == 0 {
		p, err := AllocatePort(ctx)
		if err != nil {
			return nil, fmt.Errorf("allocate Restate port: %w", err)
		}
		cfg.RestatePort = p
	}
	if cfg.RestateAdvertiseURL == "" {
		cfg.RestateAdvertiseURL = "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.RestatePort))
	}

	env := buildProcessEnv(cfg)
	baseURL := "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.HTTPPort))

	timeout := cfg.HealthTimeout
	if timeout <= 0 {
		timeout = defaultHealthTimeout
	}
	healthCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	stagger := resolveStartStagger(len(paths), cfg.StartStagger)
	maxAttempts := 1
	if len(paths) > 1 {
		maxAttempts = 2
	}

	var lastErr error
	for range maxAttempts {
		h, err := startProcessAttempt(ctx, healthCtx, cfg, paths, env, baseURL, stagger)
		if err == nil {
			return h, nil
		}
		if lastErr != nil {
			err = errors.Join(lastErr, err)
		}
		lastErr = err
		if !errors.Is(err, errProcessExitedEarly) || healthCtx.Err() != nil {
			return nil, err
		}
	}
	return nil, lastErr
}

func resolveStartStagger(numPaths int, configured time.Duration) time.Duration {
	if numPaths <= 1 || configured < 0 {
		return 0
	}
	if configured == 0 {
		return defaultStartStagger
	}
	return configured
}

func startProcessAttempt(
	ctx context.Context,
	healthCtx context.Context,
	cfg ProcessConfig,
	paths []string,
	env []string,
	baseURL string,
	stagger time.Duration,
) (*osProcessHandle, error) {
	h := &osProcessHandle{
		children:   make([]*childProcess, 0, len(paths)),
		baseURL:    baseURL,
		restateURL: cfg.RestateAdvertiseURL,
	}

	anyDoneCh := make(chan struct{})
	var closeAnyDone sync.Once

	for i, binPath := range paths {
		if i > 0 && stagger > 0 {
			timer := time.NewTimer(stagger)
			select {
			case <-healthCtx.Done():
				timer.Stop()
				return nil, fmt.Errorf("stagger before %s: %w", binPath, errors.Join(healthCtx.Err(), h.Kill()))
			case <-timer.C:
			}
		}

		cmd := exec.CommandContext(ctx, binPath)
		if cfg.WorkDir != "" {
			cmd.Dir = cfg.WorkDir
		}
		cmd.Env = env
		buf := &syncBuffer{}
		cmd.Stdout = buf
		cmd.Stderr = buf

		if err := cmd.Start(); err != nil {
			return nil, fmt.Errorf("start %s: %w", binPath, errors.Join(err, h.Kill()))
		}

		child := &childProcess{
			name:   filepath.Base(binPath),
			cmd:    cmd,
			doneCh: make(chan struct{}),
			buf:    buf,
		}
		h.children = append(h.children, child)

		go func(c *childProcess) {
			waitErr := c.cmd.Wait()
			c.mu.Lock()
			c.err = waitErr
			c.mu.Unlock()
			close(c.doneCh)
			closeAnyDone.Do(func() {
				close(anyDoneCh)
			})
		}(child)
	}

	if err := waitHealthy(healthCtx, cfg.HTTPClient, baseURL+"/healthz", anyDoneCh); err != nil {
		return nil, fmt.Errorf("process unhealthy (%w); logs:\n%s", errors.Join(err, h.Kill()), h.Logs())
	}
	if len(paths) > 1 {
		if err := waitSettle(ctx, anyDoneCh, defaultMultiSettle); err != nil {
			return nil, fmt.Errorf("process unhealthy (%w); logs:\n%s", errors.Join(err, h.Kill()), h.Logs())
		}
	}
	return h, nil
}

func waitSettle(ctx context.Context, doneCh <-chan struct{}, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-doneCh:
		return errProcessExitedEarly
	case <-ctx.Done():
		return fmt.Errorf("health check settle timed out: %w", ctx.Err())
	case <-timer.C:
		select {
		case <-doneCh:
			return errProcessExitedEarly
		default:
			return nil
		}
	}
}

func waitHealthy(ctx context.Context, client *http.Client, healthURL string, doneCh <-chan struct{}) error {
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Second}
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-doneCh:
			return errProcessExitedEarly
		default:
		}
		if checkHealthOnce(ctx, client, healthURL) {
			select {
			case <-doneCh:
				return errProcessExitedEarly
			default:
				return nil
			}
		}
		select {
		case <-doneCh:
			return errProcessExitedEarly
		case <-ctx.Done():
			return fmt.Errorf("health check %s timed out: %w", healthURL, ctx.Err())
		case <-ticker.C:
		}
	}
}

func checkHealthOnce(ctx context.Context, client *http.Client, healthURL string) bool {
	reqCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, healthURL, http.NoBody)
	if err != nil {
		return false
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func (h *osProcessHandle) PID() int {
	return h.children[0].cmd.Process.Pid
}

func (h *osProcessHandle) Kill() error {
	var errs []error
	for _, c := range h.children {
		if err := c.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			errs = append(errs, err)
		}
	}
	for _, c := range h.children {
		<-c.doneCh
	}
	return errors.Join(errs...)
}

func (h *osProcessHandle) Stop(ctx context.Context) error {
	var sigErrs []error
	for _, c := range h.children {
		if err := c.cmd.Process.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
			sigErrs = append(sigErrs, err)
		}
	}
	if len(sigErrs) > 0 {
		return errors.Join(append(sigErrs, h.Kill())...)
	}
	for _, c := range h.children {
		select {
		case <-c.doneCh:
		case <-ctx.Done():
			return h.Kill()
		}
	}
	return nil
}

func (h *osProcessHandle) Wait() error {
	errs := make([]error, 0, len(h.children))
	for _, c := range h.children {
		<-c.doneCh
		c.mu.Lock()
		if c.err != nil {
			errs = append(errs, c.err)
		}
		c.mu.Unlock()
	}
	return errors.Join(errs...)
}

func (h *osProcessHandle) Logs() string {
	if len(h.children) == 1 {
		return h.children[0].buf.String()
	}
	var b strings.Builder
	for i, c := range h.children {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "=== %s ===\n%s", c.name, c.buf.String())
	}
	return b.String()
}

func (h *osProcessHandle) BaseURL() string {
	return h.baseURL
}

func (h *osProcessHandle) RestateURL() string {
	return h.restateURL
}

func buildProcessEnv(cfg ProcessConfig) []string {
	env := append([]string(nil), os.Environ()...)
	pairs := []struct {
		k string
		v string
	}{
		{"DATABASE_URL", cfg.DatabaseURL},
		{"NATS_URL", cfg.NATSURL},
		{"RESTATE_INGRESS_URL", cfg.RestateIngressURL},
		{"RESTATE_ADMIN_URL", cfg.RestateAdminURL},
		{"RESTATE_ADVERTISE_URL", cfg.RestateAdvertiseURL},
		{"RESTATE_PORT", strconv.Itoa(cfg.RestatePort)},
		{"HTTP_PORT", strconv.Itoa(cfg.HTTPPort)},
	}
	for _, p := range pairs {
		if p.v != "" && p.v != "0" {
			env = append(env, p.k+"="+p.v)
		}
	}
	return append(env, cfg.ExtraEnv...)
}

// AllocatePort reserves an available ephemeral TCP port on loopback.
func AllocatePort(ctx context.Context) (int, error) {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	addr, ok := ln.Addr().(*net.TCPAddr)
	if closeErr := ln.Close(); closeErr != nil {
		return 0, closeErr
	}
	if !ok {
		return 0, errors.New("unexpected listener address type")
	}
	return addr.Port, nil
}

// ResolveAndBuildBinary returns binaryPath if non-empty, or compiles the Forge main package
// in workspaceDir into a binary and returns its absolute path.
func ResolveAndBuildBinary(ctx context.Context, runner CommandRunner, workspaceDir, packagePath, binaryPath string) (string, error) {
	return ResolveAndBuildBinaryWithName(ctx, runner, workspaceDir, packagePath, binaryPath, defaultBinaryPrefix)
}

// ResolveAndBuildBinaryWithName returns binaryPath if non-empty, or compiles the main package
// in workspaceDir into a binary named "<namePrefix>-bin" and returns its absolute path.
func ResolveAndBuildBinaryWithName(ctx context.Context, runner CommandRunner, workspaceDir, packagePath, binaryPath, namePrefix string) (string, error) {
	if binaryPath != "" {
		return binaryPath, nil
	}
	if workspaceDir == "" {
		return "", errors.New("either binaryPath or workspaceDir is required")
	}
	if runner == nil {
		return "", errors.New("command runner is required")
	}
	absWorkspace, err := filepath.Abs(workspaceDir)
	if err != nil {
		return "", fmt.Errorf("resolve workspace path: %w", err)
	}
	target := packagePath
	if target == "" {
		resolved, resolveErr := resolveMainPackage(ctx, runner, absWorkspace)
		if resolveErr != nil {
			return "", resolveErr
		}
		target = resolved
	}
	outputPath := filepath.Join(absWorkspace, namePrefix+"-bin")
	buildOut, buildErr := runner.Run(ctx, absWorkspace, "go", "build", "-o", outputPath, target)
	if buildErr != nil {
		return "", fmt.Errorf("build %s binary (%s): %w: %s", namePrefix, target, buildErr, strings.TrimSpace(buildOut))
	}
	return outputPath, nil
}

// ResolveAndBuildBinaries returns binaryPath if non-empty, compiles packagePath if specified,
// or discovers and compiles all main packages under ./cmd/... (or the sole main package) in
// workspaceDir, returning their absolute paths sorted deterministically by import path.
func ResolveAndBuildBinaries(ctx context.Context, runner CommandRunner, workspaceDir, packagePath, binaryPath string) ([]string, error) {
	if binaryPath != "" || packagePath != "" {
		bin, err := ResolveAndBuildBinary(ctx, runner, workspaceDir, packagePath, binaryPath)
		if err != nil {
			return nil, err
		}
		return []string{bin}, nil
	}
	return ResolveAndBuildBinariesWithName(ctx, runner, workspaceDir, packagePath, binaryPath, defaultBinaryPrefix)
}

// ResolveAndBuildBinariesWithName is like ResolveAndBuildBinaries with a configurable binary
// filename prefix and error label.
func ResolveAndBuildBinariesWithName(ctx context.Context, runner CommandRunner, workspaceDir, packagePath, binaryPath, namePrefix string) ([]string, error) {
	if binaryPath != "" || packagePath != "" {
		bin, err := ResolveAndBuildBinaryWithName(ctx, runner, workspaceDir, packagePath, binaryPath, namePrefix)
		if err != nil {
			return nil, err
		}
		return []string{bin}, nil
	}
	if workspaceDir == "" {
		return nil, errors.New("either binaryPath or workspaceDir is required")
	}
	if runner == nil {
		return nil, errors.New("command runner is required")
	}
	absWorkspace, err := filepath.Abs(workspaceDir)
	if err != nil {
		return nil, fmt.Errorf("resolve workspace path: %w", err)
	}
	targets, resolveErr := resolveMainPackages(ctx, runner, absWorkspace)
	if resolveErr != nil {
		return nil, resolveErr
	}
	if len(targets) == 1 {
		bin, buildErr := ResolveAndBuildBinaryWithName(ctx, runner, absWorkspace, targets[0], "", namePrefix)
		if buildErr != nil {
			return nil, buildErr
		}
		return []string{bin}, nil
	}

	outPaths := make([]string, 0, len(targets))
	seenNames := make(map[string]int, len(targets))
	for _, target := range targets {
		base := filepath.Base(target)
		seenNames[base]++
		binName := namePrefix + "-bin-" + base
		if seenNames[base] > 1 {
			binName = fmt.Sprintf("%s-bin-%s-%d", namePrefix, base, seenNames[base])
		}
		outputPath := filepath.Join(absWorkspace, binName)
		buildOut, buildErr := runner.Run(ctx, absWorkspace, "go", "build", "-o", outputPath, target)
		if buildErr != nil {
			return nil, fmt.Errorf("build %s binary (%s): %w: %s", namePrefix, target, buildErr, strings.TrimSpace(buildOut))
		}
		outPaths = append(outPaths, outputPath)
	}
	return outPaths, nil
}

func resolveMainPackage(ctx context.Context, runner CommandRunner, dir string) (string, error) {
	mains, err := resolveMainPackages(ctx, runner, dir)
	if err != nil {
		return "", err
	}
	if len(mains) == 1 {
		return mains[0], nil
	}
	return "", fmt.Errorf("multiple main packages found in workspace (%s); specify -package or -binary", strings.Join(mains, ", "))
}

func resolveMainPackages(ctx context.Context, runner CommandRunner, dir string) ([]string, error) {
	raw, err := runner.Run(ctx, dir, "go", "list", "-f", "{{.Name}} {{.ImportPath}}", "./...")
	if err != nil {
		return nil, fmt.Errorf("list packages in %s: %w (%s)", dir, err, strings.TrimSpace(raw))
	}
	var allMains, cmdMains []string
	for line := range strings.SplitSeq(raw, "\n") {
		pkgName, importPath, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || pkgName != "main" {
			continue
		}
		importPath = strings.TrimSpace(importPath)
		allMains = append(allMains, importPath)
		if strings.Contains(importPath, "/cmd/") {
			cmdMains = append(cmdMains, importPath)
		}
	}
	slices.Sort(allMains)
	slices.Sort(cmdMains)
	if len(allMains) == 0 {
		return nil, errors.New("no main package found in workspace")
	}
	if len(allMains) == 1 {
		return allMains, nil
	}
	if len(cmdMains) >= 1 {
		return cmdMains, nil
	}
	return nil, fmt.Errorf("multiple main packages found in workspace (%s); specify -package or -binary", strings.Join(allMains, ", "))
}
