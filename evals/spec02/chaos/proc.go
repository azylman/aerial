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
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const defaultHealthTimeout = 15 * time.Second

// ProcessConfig configures a single Forge process replica.
type ProcessConfig struct {
	BinaryPath          string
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
	HTTPClient          *http.Client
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

type osProcessHandle struct {
	cmd        *exec.Cmd
	doneCh     chan struct{}
	mu         sync.Mutex
	err        error
	buf        *syncBuffer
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

// StartProcess spawns a compiled Forge binary with explicit environment variables
// and waits for GET /healthz to return 200 OK.
func StartProcess(ctx context.Context, cfg ProcessConfig) (ProcessHandle, error) {
	if cfg.BinaryPath == "" {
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

	cmd := exec.CommandContext(ctx, cfg.BinaryPath)
	if cfg.WorkDir != "" {
		cmd.Dir = cfg.WorkDir
	}
	cmd.Env = buildProcessEnv(cfg)
	buf := &syncBuffer{}
	cmd.Stdout = buf
	cmd.Stderr = buf

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", cfg.BinaryPath, err)
	}

	baseURL := "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.HTTPPort))
	h := &osProcessHandle{
		cmd:        cmd,
		doneCh:     make(chan struct{}),
		buf:        buf,
		baseURL:    baseURL,
		restateURL: cfg.RestateAdvertiseURL,
	}
	go func() {
		waitErr := cmd.Wait()
		h.mu.Lock()
		h.err = waitErr
		h.mu.Unlock()
		close(h.doneCh)
	}()

	timeout := cfg.HealthTimeout
	if timeout <= 0 {
		timeout = defaultHealthTimeout
	}
	healthCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	if err := waitHealthy(healthCtx, cfg.HTTPClient, baseURL+"/healthz", h.doneCh); err != nil {
		return nil, fmt.Errorf("process unhealthy (%w); logs:\n%s", errors.Join(err, h.Kill()), h.Logs())
	}
	return h, nil
}

func waitHealthy(ctx context.Context, client *http.Client, healthURL string, doneCh <-chan struct{}) error {
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Second}
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	for {
		if checkHealthOnce(ctx, client, healthURL) {
			return nil
		}
		select {
		case <-doneCh:
			return errors.New("process exited before becoming healthy")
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
	return h.cmd.Process.Pid
}

func (h *osProcessHandle) Kill() error {
	if err := h.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	<-h.doneCh
	return nil
}

func (h *osProcessHandle) Stop(ctx context.Context) error {
	if err := h.cmd.Process.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return h.Kill()
	}
	select {
	case <-h.doneCh:
		return nil
	case <-ctx.Done():
		return h.Kill()
	}
}

func (h *osProcessHandle) Wait() error {
	<-h.doneCh
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.err
}

func (h *osProcessHandle) Logs() string {
	return h.buf.String()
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
	outputPath := filepath.Join(absWorkspace, "forge-bin")
	buildOut, buildErr := runner.Run(ctx, absWorkspace, "go", "build", "-o", outputPath, target)
	if buildErr != nil {
		return "", fmt.Errorf("build forge binary (%s): %w: %s", target, buildErr, strings.TrimSpace(buildOut))
	}
	return outputPath, nil
}

func resolveMainPackage(ctx context.Context, runner CommandRunner, dir string) (string, error) {
	raw, err := runner.Run(ctx, dir, "go", "list", "-f", "{{.Name}} {{.ImportPath}}", "./...")
	if err != nil {
		return "", fmt.Errorf("list packages in %s: %w (%s)", dir, err, strings.TrimSpace(raw))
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
	if len(allMains) == 0 {
		return "", errors.New("no main package found in workspace")
	}
	if len(allMains) == 1 {
		return allMains[0], nil
	}
	if len(cmdMains) == 1 {
		return cmdMains[0], nil
	}
	return "", fmt.Errorf("multiple main packages found in workspace (%s); specify -package or -binary", strings.Join(allMains, ", "))
}
