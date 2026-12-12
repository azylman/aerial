package vm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordedExecCall struct {
	name string
	args []string
	env  []string
}

type fakeBGProc struct {
	cancelled atomic.Bool
	waited    atomic.Bool
	waitErr   error
}

func (p *fakeBGProc) Cancel() {
	p.cancelled.Store(true)
}

func (p *fakeBGProc) Wait() error {
	p.waited.Store(true)
	return p.waitErr
}

type fakeWSLRunner struct {
	mu      sync.Mutex
	calls   []recordedExecCall
	bgCalls []recordedExecCall
	bgProcs []*fakeBGProc

	runFn     func(ctx context.Context, name string, args []string, env []string) ([]byte, []byte, error)
	startBGFn func(ctx context.Context, name string, args []string, env []string) (BackgroundProcess, error)
}

func (r *fakeWSLRunner) Run(ctx context.Context, name string, args []string, env []string) ([]byte, []byte, error) {
	r.mu.Lock()
	r.calls = append(r.calls, recordedExecCall{
		name: name,
		args: append([]string(nil), args...),
		env:  append([]string(nil), env...),
	})
	fn := r.runFn
	r.mu.Unlock()
	if fn != nil {
		return fn(ctx, name, args, env)
	}
	return nil, nil, nil
}

func (r *fakeWSLRunner) StartBackground(ctx context.Context, name string, args []string, env []string) (BackgroundProcess, error) {
	r.mu.Lock()
	r.bgCalls = append(r.bgCalls, recordedExecCall{
		name: name,
		args: append([]string(nil), args...),
		env:  append([]string(nil), env...),
	})
	fn := r.startBGFn
	r.mu.Unlock()
	if fn != nil {
		return fn(ctx, name, args, env)
	}
	proc := &fakeBGProc{}
	r.mu.Lock()
	r.bgProcs = append(r.bgProcs, proc)
	r.mu.Unlock()
	return proc, nil
}

type runOnlyWSLRunner struct{}

func (runOnlyWSLRunner) Run(_ context.Context, _ string, _ []string, _ []string) ([]byte, []byte, error) {
	return []byte("  NAME      STATE           VERSION\n  aerial    Stopped         2\n"), nil, nil
}

func encodeUTF16LEWithBOM(s string) []byte {
	out := []byte{0xff, 0xfe}
	for i := 0; i < len(s); i++ {
		out = append(out, s[i], 0x00)
	}
	return out
}

func TestNewWSL2Driver_ValidationAndDefaults(t *testing.T) {
	t.Parallel()

	_, err := NewWSL2Driver(WSL2DriverConfig{})
	require.ErrorContains(t, err, "distro directory is required")

	drv, err := NewWSL2Driver(WSL2DriverConfig{
		DistroDir: t.TempDir(),
	})
	require.NoError(t, err)
	assert.Equal(t, "wsl.exe", drv.wslPath)
	assert.Equal(t, DefaultInstanceName, drv.instanceName)
	assert.Equal(t, defaultHealthURL, drv.healthURL)
	assert.Equal(t, defaultHealthPollInterval, drv.healthPollInterval)
	assert.Equal(t, defaultHealthTimeout, drv.healthTimeout)
}

func TestWSL2Driver_StatusParsing(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		stdout    []byte
		stderr    []byte
		runErr    error
		wantState VMState
		wantErr   bool
	}{
		{
			name:      "running with default star marker",
			stdout:    []byte("  NAME      STATE           VERSION\r\n* aerial    Running         2\r\n"),
			wantState: VMStateRunning,
		},
		{
			name:      "stopped with utf16le nul bytes and bom",
			stdout:    encodeUTF16LEWithBOM("  NAME      STATE           VERSION\r\n  aerial    Stopped         2\r\n"),
			wantState: VMStateStopped,
		},
		{
			name:      "starting with utf8 bom",
			stdout:    append([]byte{0xef, 0xbb, 0xbf}, []byte("NAME STATE VERSION\n*aerial Installing 2\n")...),
			wantState: VMStateStarting,
		},
		{
			name:      "empty output maps to not installed",
			stdout:    []byte("   \r\n"),
			wantState: VMStateNotInstalled,
		},
		{
			name:      "no installed distributions on non-zero exit maps to not installed",
			stdout:    []byte("Windows Subsystem for Linux has no installed distributions.\r\n"),
			runErr:    errors.New("exit status 1"),
			wantState: VMStateNotInstalled,
		},
		{
			name:      "no installed distributions on stderr maps to not installed",
			stderr:    encodeUTF16LEWithBOM("Windows Subsystem for Linux has no installed distributions.\r\n"),
			runErr:    errors.New("exit status 1"),
			wantState: VMStateNotInstalled,
		},
		{
			name:      "other distro only maps to not installed",
			stdout:    []byte("  NAME      STATE           VERSION\n* Ubuntu    Running         2\n"),
			wantState: VMStateNotInstalled,
		},
		{
			name:      "real wsl error returns error state",
			stderr:    []byte("WSL2 is not enabled\r\n"),
			runErr:    errors.New("exit status 1"),
			wantState: VMStateError,
			wantErr:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			runner := &fakeWSLRunner{
				runFn: func(_ context.Context, _ string, _ []string, env []string) ([]byte, []byte, error) {
					assert.Contains(t, env, "WSL_UTF8=1")
					return tc.stdout, tc.stderr, tc.runErr
				},
			}
			drv, err := NewWSL2Driver(WSL2DriverConfig{
				DistroDir: t.TempDir(),
				Runner:    runner,
			})
			require.NoError(t, err)

			status, err := drv.Status(t.Context())
			if tc.wantErr {
				require.Error(t, err)
				assert.Equal(t, tc.wantState, status.State)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantState, status.State)
		})
	}
}

func TestWSL2Driver_StartImportsStartsKeepAliveAndPollsHealth(t *testing.T) {
	t.Parallel()

	var healthCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if healthCalls.Add(1) < 2 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	distroDir := filepath.Join(t.TempDir(), "distro")
	rootfsPath := filepath.Join(t.TempDir(), "aerial-k3s-amd64-rootfs.tar.gz")
	require.NoError(t, os.WriteFile(rootfsPath, []byte("tarball"), 0o600))

	runner := &fakeWSLRunner{
		runFn: func(_ context.Context, _ string, args []string, env []string) ([]byte, []byte, error) {
			assert.Contains(t, env, "WSL_UTF8=1")
			if len(args) >= 2 && args[0] == "--list" {
				return []byte("Windows Subsystem for Linux has no installed distributions.\r\n"), nil, errors.New("exit status 1")
			}
			return nil, nil, nil
		},
	}

	var stages []string
	drv, err := NewWSL2Driver(WSL2DriverConfig{
		DistroDir:          distroDir,
		HealthURL:          srv.URL,
		HealthPollInterval: 5 * time.Millisecond,
		HealthTimeout:      time.Second,
		Runner:             runner,
		HTTPClient:         srv.Client(),
		PortChecker:        func(int) error { return nil },
	})
	require.NoError(t, err)
	drv.SetProgressReporter(func(stage, _, _ string) {
		stages = append(stages, stage)
	})

	err = drv.Start(t.Context(), VMConfig{ImagePath: rootfsPath})
	require.NoError(t, err)

	require.Len(t, runner.calls, 3)
	assert.Equal(t, []string{"--status"}, runner.calls[0].args)
	assert.Equal(t, []string{"--list", "--verbose"}, runner.calls[1].args)
	assert.Equal(t, []string{"--import", "aerial", distroDir, rootfsPath, "--version", "2"}, runner.calls[2].args)

	require.Len(t, runner.bgCalls, 1)
	assert.Equal(t, []string{"-d", "aerial", "-u", "root", "--", "sleep", "infinity"}, runner.bgCalls[0].args)
	assert.Contains(t, runner.bgCalls[0].env, "WSL_UTF8=1")
	assert.Contains(t, stages, "booting")
	assert.Contains(t, stages, "waiting_cluster")

	// Starting again cancels and waits on the prior keep-alive before spawning a new one.
	runner.runFn = func(_ context.Context, _ string, args []string, _ []string) ([]byte, []byte, error) {
		if len(args) >= 2 && args[0] == "--list" {
			return []byte("NAME STATE VERSION\naerial Running 2\n"), nil, nil
		}
		return nil, nil, nil
	}
	err = drv.Start(t.Context(), VMConfig{ImagePath: rootfsPath})
	require.NoError(t, err)
	require.Len(t, runner.bgProcs, 2)
	assert.True(t, runner.bgProcs[0].cancelled.Load())
	assert.True(t, runner.bgProcs[0].waited.Load())
	assert.False(t, runner.bgProcs[1].cancelled.Load())

	require.NoError(t, drv.Close())
	assert.True(t, runner.bgProcs[1].cancelled.Load())
	assert.True(t, runner.bgProcs[1].waited.Load())
}

func TestWSL2Driver_StartRequiresBackgroundRunner(t *testing.T) {
	t.Parallel()

	drv, err := NewWSL2Driver(WSL2DriverConfig{
		DistroDir:   t.TempDir(),
		Runner:      runOnlyWSLRunner{},
		PortChecker: func(int) error { return nil },
	})
	require.NoError(t, err)

	err = drv.Start(t.Context(), VMConfig{})
	require.ErrorContains(t, err, "does not support background processes")
}

func TestWSL2Driver_StopRestartAndReset(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	distroDir := filepath.Join(t.TempDir(), "distro")
	require.NoError(t, os.MkdirAll(distroDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(distroDir, "ext4.vhdx"), []byte("disk"), 0o600))

	runner := &fakeWSLRunner{
		runFn: func(_ context.Context, _ string, args []string, _ []string) ([]byte, []byte, error) {
			if len(args) >= 2 && args[0] == "--list" {
				return []byte("NAME STATE VERSION\naerial Stopped 2\n"), nil, nil
			}
			return nil, nil, nil
		},
	}

	drv, err := NewWSL2Driver(WSL2DriverConfig{
		DistroDir:          distroDir,
		HealthURL:          srv.URL,
		HealthPollInterval: 5 * time.Millisecond,
		HealthTimeout:      time.Second,
		Runner:             runner,
		HTTPClient:         srv.Client(),
		PortChecker:        func(int) error { return nil },
	})
	require.NoError(t, err)

	require.NoError(t, drv.Start(t.Context(), VMConfig{}))
	require.Len(t, runner.bgProcs, 1)

	require.NoError(t, drv.Stop(t.Context()))
	assert.True(t, runner.bgProcs[0].cancelled.Load())
	assert.True(t, runner.bgProcs[0].waited.Load())
	assert.Equal(t, []string{"--terminate", "aerial"}, runner.calls[len(runner.calls)-1].args)

	require.NoError(t, drv.Restart(t.Context(), VMConfig{}))
	require.Len(t, runner.bgProcs, 2)

	require.NoError(t, drv.Reset(t.Context()))
	assert.True(t, runner.bgProcs[1].cancelled.Load())
	assert.True(t, runner.bgProcs[1].waited.Load())
	assert.Equal(t, []string{"--unregister", "aerial"}, runner.calls[len(runner.calls)-1].args)
	_, statErr := os.Stat(distroDir)
	assert.True(t, os.IsNotExist(statErr))
}

func TestWSL2Driver_ReadWizardURLAndTailLogsRedactTokens(t *testing.T) {
	t.Parallel()

	runner := &fakeWSLRunner{
		runFn: func(_ context.Context, _ string, args []string, env []string) ([]byte, []byte, error) {
			assert.Contains(t, env, "WSL_UTF8=1")
			if len(args) >= 6 && args[5] == "cat" {
				return []byte("http://127.0.0.1:30090/?token=secret123\r\n"), nil, nil
			}
			if len(args) >= 6 && args[5] == "journalctl" {
				return []byte("boot ok\r\nwizard http://127.0.0.1:30090/?token=secret123\r\n"), nil, nil
			}
			return nil, nil, nil
		},
	}

	drv, err := NewWSL2Driver(WSL2DriverConfig{
		DistroDir: t.TempDir(),
		Runner:    runner,
	})
	require.NoError(t, err)

	gotURL, err := drv.ReadWizardURL(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "http://127.0.0.1:30090/?token=secret123", gotURL)

	lines, err := drv.TailLogs(t.Context(), 50)
	require.NoError(t, err)
	assert.Equal(t, []string{"boot ok", "wizard http://127.0.0.1:30090/?token=[REDACTED]"}, lines)

	// Invalid wizard URL redacts token in error.
	runner.runFn = func(_ context.Context, _ string, _ []string, _ []string) ([]byte, []byte, error) {
		return []byte("not-a-url?token=secret123"), nil, nil
	}
	_, err = drv.ReadWizardURL(t.Context())
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "secret123")
}

func TestWSL2Driver_StartPreflightFailure(t *testing.T) {
	t.Parallel()

	runner := &fakeWSLRunner{
		runFn: func(_ context.Context, _ string, args []string, _ []string) ([]byte, []byte, error) {
			if len(args) == 1 && args[0] == "--status" {
				return nil, []byte("WSL is not installed"), errors.New("exit status 1")
			}
			return nil, nil, nil
		},
	}

	var portChecks int
	drv, err := NewWSL2Driver(WSL2DriverConfig{
		DistroDir: t.TempDir(),
		Runner:    runner,
		PortChecker: func(int) error {
			portChecks++
			return nil
		},
	})
	require.NoError(t, err)

	err = drv.Start(t.Context(), DefaultVMConfig())
	require.ErrorContains(t, err, "wsl --install")
	require.Len(t, runner.calls, 1)
	assert.Equal(t, []string{"--status"}, runner.calls[0].args)
	assert.Empty(t, runner.bgCalls)
	assert.Zero(t, portChecks)
}

func TestWSL2Driver_StartPortPreflight(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	tests := []struct {
		name             string
		listOut          string
		listErr          bool
		conflictPort     int
		wantErrText      string
		wantCheckedPorts []int
		wantBGCalls      int
	}{
		{
			name:             "not installed fails fast when wizard port in use",
			listOut:          "Windows Subsystem for Linux has no installed distributions.\r\n",
			listErr:          true,
			conflictPort:     DefaultWizardPort,
			wantErrText:      "host port 30090 is already in use",
			wantCheckedPorts: []int{DefaultWizardPort},
			wantBGCalls:      0,
		},
		{
			name:             "stopped fails fast when gateway port in use",
			listOut:          "NAME STATE VERSION\naerial Stopped 2\n",
			conflictPort:     DefaultGatewayHostPort,
			wantErrText:      "host port 30080 is already in use",
			wantCheckedPorts: []int{DefaultWizardPort, DefaultGatewayHostPort},
			wantBGCalls:      0,
		},
		{
			name:             "running skips port preflight",
			listOut:          "NAME STATE VERSION\naerial Running 2\n",
			conflictPort:     DefaultWizardPort,
			wantCheckedPorts: nil,
			wantBGCalls:      1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var checked []int
			runner := &fakeWSLRunner{
				runFn: func(_ context.Context, _ string, args []string, _ []string) ([]byte, []byte, error) {
					if len(args) >= 2 && args[0] == "--list" {
						if tc.listErr {
							return []byte(tc.listOut), nil, errors.New("exit status 1")
						}
						return []byte(tc.listOut), nil, nil
					}
					return nil, nil, nil
				},
			}

			drv, err := NewWSL2Driver(WSL2DriverConfig{
				DistroDir:          filepath.Join(t.TempDir(), "distro"),
				HealthURL:          srv.URL,
				HealthPollInterval: 5 * time.Millisecond,
				HealthTimeout:      time.Second,
				Runner:             runner,
				HTTPClient:         srv.Client(),
				PortChecker: func(port int) error {
					checked = append(checked, port)
					if port == tc.conflictPort {
						return errors.New("host port " + strconv.Itoa(port) + " is already in use by another application; free the port and retry")
					}
					return nil
				},
			})
			require.NoError(t, err)
			t.Cleanup(func() { _ = drv.Close() })

			err = drv.Start(t.Context(), DefaultVMConfig())
			if tc.wantErrText != "" {
				require.ErrorContains(t, err, tc.wantErrText)
			} else {
				require.NoError(t, err)
			}

			assert.Equal(t, tc.wantCheckedPorts, checked)
			assert.Len(t, runner.bgCalls, tc.wantBGCalls)
		})
	}
}

func TestWSL2Driver_LogReporterAndRedaction(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	distroDir := filepath.Join(t.TempDir(), "distro")
	rootfsPath := filepath.Join(t.TempDir(), "aerial-k3s-amd64-rootfs.tar.gz")
	require.NoError(t, os.WriteFile(rootfsPath, []byte("tarball"), 0o600))

	runner := &fakeWSLRunner{
		runFn: func(_ context.Context, _ string, args []string, _ []string) ([]byte, []byte, error) {
			if len(args) >= 2 && args[0] == "--list" {
				return []byte("Windows Subsystem for Linux has no installed distributions.\r\n"), nil, errors.New("exit status 1")
			}
			if len(args) >= 1 && args[0] == "--import" {
				return []byte("Import in progress...\r\nWizard http://127.0.0.1:30090/?token=wslsecret\r\n"), []byte("stderr warning\r\n"), nil
			}
			return nil, nil, nil
		},
	}

	var (
		mu   sync.Mutex
		logs []string
	)
	drv, err := NewWSL2Driver(WSL2DriverConfig{
		DistroDir:          distroDir,
		HealthURL:          srv.URL + "/healthz",
		HealthPollInterval: 5 * time.Millisecond,
		HealthTimeout:      time.Second,
		Runner:             runner,
		HTTPClient:         srv.Client(),
		PortChecker:        func(int) error { return nil },
	})
	require.NoError(t, err)
	t.Cleanup(func() { _ = drv.Close() })

	drv.SetLogReporter(func(line string) {
		mu.Lock()
		logs = append(logs, line)
		mu.Unlock()
	})

	require.NoError(t, drv.Start(t.Context(), VMConfig{ImagePath: rootfsPath}))

	mu.Lock()
	joined := strings.Join(logs, "\n")
	mu.Unlock()

	assert.Contains(t, joined, "Checking WSL2 availability")
	assert.Contains(t, joined, `Importing WSL2 distribution "aerial"`)
	assert.Contains(t, joined, "Import in progress...")
	assert.Contains(t, joined, "http://127.0.0.1:30090/?token=[REDACTED]")
	assert.NotContains(t, joined, "wslsecret")
	assert.Contains(t, joined, "stderr warning")
	assert.Contains(t, joined, `Starting WSL2 keep-alive process for "aerial"`)
	assert.Contains(t, joined, "Aerial cluster is ready")
}
