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
	"strconv"
	"sync"
	"syscall"
	"time"
)

// ReplicaConfig configures a single Pulse process replica.
type ReplicaConfig struct {
	BinaryPath          string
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
	Client *http.Client
}

type osProcessHandle struct {
	cmd    *exec.Cmd
	doneCh chan struct{}
	mu     sync.Mutex
	err    error
	buf    *syncBuffer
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

// Start spawns a Pulse binary with explicit environment variables.
func (*OSProcessController) Start(ctx context.Context, cfg ReplicaConfig) (ProcessHandle, error) {
	if cfg.BinaryPath == "" {
		return nil, errors.New("binary path is required")
	}
	cmd := exec.CommandContext(ctx, cfg.BinaryPath)
	if cfg.WorkDir != "" {
		cmd.Dir = cfg.WorkDir
	}
	cmd.Env = buildReplicaEnv(cfg)
	buf := &syncBuffer{}
	cmd.Stdout = buf
	cmd.Stderr = buf

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s: %w", cfg.BinaryPath, err)
	}

	h := &osProcessHandle{
		cmd:    cmd,
		doneCh: make(chan struct{}),
		buf:    buf,
	}
	go func() {
		err := cmd.Wait()
		h.mu.Lock()
		h.err = err
		h.mu.Unlock()
		close(h.doneCh)
	}()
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
	if h.cmd.Process == nil {
		return 0
	}
	return h.cmd.Process.Pid
}

func (h *osProcessHandle) Kill() error {
	if h.cmd.Process == nil {
		return nil
	}
	if err := h.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	<-h.doneCh
	return nil
}

func (h *osProcessHandle) Stop(ctx context.Context) error {
	if h.cmd.Process == nil {
		return nil
	}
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
