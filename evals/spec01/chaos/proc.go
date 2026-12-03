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

// ReplicaConfig configures a single Pulse process replica (one or more co-launched binaries).
type ReplicaConfig struct {
	BinaryPath          string
	BinaryPaths         []string
	WorkDir             string
	HTTPPort            int
	RestatePort         int
	DatabaseURL         string
	NATSURL             string
	RestateIngressURL   string
	RestateAdminURL     string
	RestateAdvertiseURL string
	ExtraEnv            []string
}

func (cfg ReplicaConfig) resolvedBinaryPaths() []string {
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

// ProcessHandle represents a running Pulse process replica.
type ProcessHandle interface {
	PID() int
	Kill() error
	Stop(ctx context.Context) error
	Wait() error
	Logs() string
}

// ProcessController manages Pulse process lifecycles and readiness checks.
type ProcessController interface {
	Start(ctx context.Context, cfg ReplicaConfig) (ProcessHandle, error)
	WaitHealthy(ctx context.Context, healthURL string) error
}

// OSProcessController is the OS-backed implementation of ProcessController.
type OSProcessController struct {
	Client        *http.Client
	LaunchStagger time.Duration
}

type pulseChild struct {
	label   string
	proc    *exec.Cmd
	exited  chan struct{}
	waitMu  sync.Mutex
	waitErr error
	logs    *syncBuffer
}

type osProcessHandle struct {
	children   []*pulseChild
	anyExited  chan struct{}
	exitedOnce sync.Once
}

func (h *osProcessHandle) Exited() <-chan struct{} {
	return h.anyExited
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

// Start spawns one or more Pulse binaries as a single logical replica with explicit environment variables.
func (c *OSProcessController) Start(ctx context.Context, cfg ReplicaConfig) (ProcessHandle, error) {
	paths := cfg.resolvedBinaryPaths()
	if len(paths) == 0 {
		return nil, errors.New("binary path is required")
	}
	env := buildReplicaEnv(cfg)
	h := &osProcessHandle{
		children:  make([]*pulseChild, 0, len(paths)),
		anyExited: make(chan struct{}),
	}
	stagger := c.LaunchStagger
	if len(paths) > 1 && stagger == 0 {
		stagger = 100 * time.Millisecond
	}
	for i, binPath := range paths {
		if i > 0 && stagger > 0 {
			timer := time.NewTimer(stagger)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, fmt.Errorf("stagger before %s: %w", binPath, errors.Join(ctx.Err(), h.Kill()))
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

		child := &pulseChild{
			label:  filepath.Base(binPath),
			proc:   cmd,
			exited: make(chan struct{}),
			logs:   buf,
		}
		h.children = append(h.children, child)

		go func(c *pulseChild) {
			waitErr := c.proc.Wait()
			c.waitMu.Lock()
			c.waitErr = waitErr
			c.waitMu.Unlock()
			close(c.exited)
			h.exitedOnce.Do(func() { close(h.anyExited) })
		}(child)
	}
	return h, nil
}

// WaitHealthy polls healthURL with GET until 200 OK or ctx expires.
func (c *OSProcessController) WaitHealthy(ctx context.Context, healthURL string) error {
	client := c.Client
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
	return h.children[0].proc.Process.Pid
}

func (h *osProcessHandle) Kill() error {
	var errs []error
	for _, c := range h.children {
		if err := c.proc.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			errs = append(errs, err)
		}
	}
	for _, c := range h.children {
		<-c.exited
	}
	return errors.Join(errs...)
}

func (h *osProcessHandle) Stop(ctx context.Context) error {
	var sigErrs []error
	for _, c := range h.children {
		if err := c.proc.Process.Signal(syscall.SIGTERM); err != nil && !errors.Is(err, os.ErrProcessDone) {
			sigErrs = append(sigErrs, err)
		}
	}
	if len(sigErrs) > 0 {
		return errors.Join(append(sigErrs, h.Kill())...)
	}
	for _, c := range h.children {
		select {
		case <-c.exited:
		case <-ctx.Done():
			return h.Kill()
		}
	}
	return nil
}

func (h *osProcessHandle) Wait() error {
	errs := make([]error, 0, len(h.children))
	for _, c := range h.children {
		<-c.exited
		c.waitMu.Lock()
		if c.waitErr != nil {
			errs = append(errs, c.waitErr)
		}
		c.waitMu.Unlock()
	}
	return errors.Join(errs...)
}

func (h *osProcessHandle) Logs() string {
	if len(h.children) == 1 {
		return h.children[0].logs.String()
	}
	var b strings.Builder
	for i, c := range h.children {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "=== %s ===\n%s", c.label, c.logs.String())
	}
	return b.String()
}

func buildReplicaEnv(cfg ReplicaConfig) []string {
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
