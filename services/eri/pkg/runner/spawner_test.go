package runner

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// MockProcessHandle simulates a running process in tests.
type MockProcessHandle struct {
	pid     int
	killErr error
	waitErr error
	mu      sync.Mutex
	killed  bool
	waited  bool
}

func (m *MockProcessHandle) Pid() int { return m.pid }

func (m *MockProcessHandle) Kill() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.killed = true
	return m.killErr
}

func (m *MockProcessHandle) Wait() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.waited = true
	return m.waitErr
}

func NewMockProcessHandle(pid int) *MockProcessHandle { return &MockProcessHandle{pid: pid} }

// MockDaemonSpawner enables hermetic testing of streaming daemons.
type MockDaemonSpawner struct {
	SpawnFn func(ctx context.Context, cfg DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error)
}

func spawnDefaultMockPipes(cfg DaemonConfig, closeOutW bool, logPrefix string) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()

	discardIn := func() {
		if _, err := io.Copy(io.Discard, inR); err != nil && !errors.Is(err, io.ErrClosedPipe) && !errors.Is(err, io.EOF) {
			log.Printf("%s Warning: failed to discard stdin: %v", logPrefix, err)
		}
	}
	go func() {
		sessID := cfg.SessionID
		if sessID == "" || !IsValidUUID(sessID) {
			sessID = "550e8400-e29b-41d4-a716-446655440000"
		}
		if _, err := fmt.Fprintf(outW, "{\"event\":\"init\",\"conversation_id\":%q}\n", sessID); err != nil {
			log.Printf("%s Warning: failed to write init event: %v", logPrefix, err)
		}
		closeQuietly(errW)
		if closeOutW {
			var buf [4096]byte
			if _, err := inR.Read(buf[:]); err == nil {
				go discardIn()
			}
			closeQuietly(outW)
			return
		}
		discardIn()
	}()
	return inW, outR, errR, &MockProcessHandle{pid: 12345}, nil
}

func (m *MockDaemonSpawner) Spawn(ctx context.Context, cfg DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
	if m != nil && m.SpawnFn != nil {
		return m.SpawnFn(ctx, cfg)
	}
	return spawnDefaultMockPipes(cfg, false, "[DaemonSpawner]")
}

// MockSpawner records spawned configs and simulates running daemons for testing.
type MockSpawner struct {
	mu           sync.Mutex
	lastSpawnCfg DaemonConfig
	spawnCount   int
	SpawnFn      func(ctx context.Context, cfg DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error)
}

func NewMockSpawner() *MockSpawner { return &MockSpawner{} }

func (m *MockSpawner) Spawn(ctx context.Context, cfg DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
	m.mu.Lock()
	m.lastSpawnCfg, m.spawnCount = cfg, m.spawnCount+1
	fn := m.SpawnFn
	m.mu.Unlock()
	if fn != nil {
		return fn(ctx, cfg)
	}
	return spawnDefaultMockPipes(cfg, true, "[MockSpawner]")
}

func (m *MockSpawner) LastSpawnCfg() DaemonConfig {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastSpawnCfg
}

type errCloser struct{ err error }

func (e errCloser) Close() error { return e.err }

func assertDefaultDaemonSpawnerEngine(t *testing.T, engine, customBin, defaultBin string) {
	t.Helper()
	var spawnedBin string
	customSpawner := &DefaultDaemonSpawner{
		spawnOnceFn: func(ctx context.Context, bin string, args []string, cfg DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
			spawnedBin = bin
			inR, inW := io.Pipe()
			outR, outW := io.Pipe()
			errR, errW := io.Pipe()
			closeQuietlyAll(inR, outW, errW)
			return inW, outR, errR, NewMockProcessHandle(111), nil
		},
	}

	cfgCustom := DaemonConfig{Engine: engine}
	switch engine {
	case engineCodex:
		cfgCustom.CodexBin = customBin
	case engineMuse:
		cfgCustom.MuseBin = customBin
	}

	inC, outC, errC, hC, errCSpawn := customSpawner.Spawn(context.Background(), cfgCustom)
	assert.NoError(t, errCSpawn, "custom spawn")
	assert.Equal(t, customBin, spawnedBin, "custom spawned bin")
	closeQuietlyAll(inC, outC, errC)
	if hC != nil {
		assert.NoError(t, hC.Kill(), "hC.Kill")
	}

	inCDef, outCDef, errCDef, hCDef, errCDefSpawn := customSpawner.Spawn(context.Background(), DaemonConfig{
		Engine: engine,
	})
	assert.NoError(t, errCDefSpawn, "default spawn")
	assert.Contains(t, []string{defaultBin, filepath.Join(defaultHarnessDir, "harness-"+engine, "bin", defaultBin)}, spawnedBin, "default spawned bin")
	closeQuietlyAll(inCDef, outCDef, errCDef)
	if hCDef != nil {
		assert.NoError(t, hCDef.Kill(), "hCDef.Kill")
	}
}

func TestOSProcessHandle_And_DefaultDaemonSpawner(t *testing.T) {
	closeQuietly(nil)
	closeQuietly(errCloser{err: errors.New("simulated close error")})

	for _, h := range []*OSProcessHandle{nil, {}} {
		assert.NoError(t, h.Kill(), "handle Kill failed for %v", h)
		assert.NoError(t, h.Wait(), "handle Wait failed for %v", h)
	}

	handleNotStarted := &OSProcessHandle{cmd: exec.Command("dummy")}
	assert.Error(t, handleNotStarted.Wait(), "expected wait error for unstarted cmd")

	origKill := killProcessGroupFunc
	defer func() { killProcessGroupFunc = origKill }()

	var killedCmd *exec.Cmd
	killProcessGroupFunc = func(c *exec.Cmd) { killedCmd = c }

	cmdWithProc := &exec.Cmd{Process: &os.Process{Pid: 9876}}
	handleWithProc := &OSProcessHandle{cmd: cmdWithProc}
	assert.NoError(t, handleWithProc.Kill(), "handleWithProc Kill")
	assert.Same(t, cmdWithProc, killedCmd, "handleWithProc killed cmd")

	ConfigureProcessGroup(nil)
	ConfigureProcessGroup(&exec.Cmd{})

	for _, c := range []*exec.Cmd{nil, {}} {
		assert.NoError(t, KillProcessGroup(c), "unexpected error")
	}

	var killedCalled bool
	killProcessGroupFunc = func(c *exec.Cmd) { killedCalled = true }
	assert.NoError(t, KillProcessGroup(&exec.Cmd{Process: &os.Process{Pid: 111}}), "KillProcessGroup with process")
	assert.True(t, killedCalled, "KillProcessGroup with process did not kill")

	stdin, stdout, stderr, dHandle, err := (&DefaultDaemonSpawner{}).Spawn(context.Background(), DaemonConfig{
		AgyBin: "/nonexistent/binary/that/cannot/be/started/agy",
	})
	assert.Error(t, err, "expected spawn error")
	assert.Nil(t, stdin, "expected nil stdin on spawn error")
	assert.Nil(t, stdout, "expected nil stdout on spawn error")
	assert.Nil(t, stderr, "expected nil stderr on spawn error")
	assert.Nil(t, dHandle, "expected nil handle on spawn error")

	assertDefaultDaemonSpawnerEngine(t, engineCodex, "/custom/bin/codex", "codex")
	assertDefaultDaemonSpawnerEngine(t, engineMuse, "/custom/bin/muse", "muse")
}

func TestResolveHarnessBin(t *testing.T) {
	t.Parallel()
	harnessRoot := t.TempDir()
	claudeBin := filepath.Join(harnessRoot, "harness-claude", "bin", "claude")
	require.NoError(t, os.MkdirAll(filepath.Dir(claudeBin), 0o755))
	require.NoError(t, os.WriteFile(claudeBin, []byte("stub"), 0o755))
	codexBin := filepath.Join(harnessRoot, "harness-codex", "bin", "codex")
	require.NoError(t, os.MkdirAll(filepath.Dir(codexBin), 0o755))
	require.NoError(t, os.WriteFile(codexBin, []byte("stub"), 0o644))

	foundInPath := func(string) (string, error) { return "/usr/local/bin/found", nil }
	missingInPath := func(string) (string, error) { return "", exec.ErrNotFound }

	tests := []struct {
		name     string
		bin      string
		inPath   bool
		wantPath string
	}{
		{name: "empty binary unchanged", bin: "", inPath: false, wantPath: ""},
		{name: "absolute path unchanged", bin: "/custom/claude", inPath: false, wantPath: "/custom/claude"},
		{name: "relative path unchanged", bin: "bin/claude", inPath: false, wantPath: "bin/claude"},
		{name: "binary in PATH preferred", bin: "claude", inPath: true, wantPath: "claude"},
		{name: "missing claude falls back to harness volume", bin: "claude", inPath: false, wantPath: claudeBin},
		{name: "non-executable harness binary skipped", bin: "codex", inPath: false, wantPath: "codex"},
		{name: "missing muse without volume unchanged", bin: "muse", inPath: false, wantPath: "muse"},
		{name: "unknown bare binary unchanged", bin: "other-cli", inPath: false, wantPath: "other-cli"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			lookPath := missingInPath
			if tc.inPath {
				lookPath = foundInPath
			}
			got := resolveHarnessBin(tc.bin, harnessRoot, lookPath, os.Stat)
			assert.Equal(t, tc.wantPath, got)
		})
	}
}

func TestResolveHarnessBin_UsesDefaultHarnessDir(t *testing.T) {
	harnessRoot := t.TempDir()
	museBin := filepath.Join(harnessRoot, "harness-muse", "bin", "muse")
	require.NoError(t, os.MkdirAll(filepath.Dir(museBin), 0o755))
	require.NoError(t, os.WriteFile(museBin, []byte("#!/bin/sh\n"), 0o755))

	origDir := defaultHarnessDir
	defaultHarnessDir = harnessRoot
	t.Cleanup(func() { defaultHarnessDir = origDir })
	t.Setenv("PATH", t.TempDir())

	assert.Equal(t, museBin, ResolveHarnessBin("muse"))
}

// retrySpawnStep scripts one spawnOnceFn attempt: delegate to the real spawnOnce, fail with err
// (optionally cancelling the startup context first), or (zero value) succeed with pipes.
type retrySpawnStep struct {
	real   bool
	err    error
	cancel bool
}

// retrySpawnScript replays steps in order (repeating the last one) and counts attempts.
type retrySpawnScript struct {
	steps    []retrySpawnStep
	cancel   context.CancelFunc
	attempts int
}

func (s *retrySpawnScript) spawn(ctx context.Context, bin string, args []string, cfg DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, ProcessHandle, error) {
	step := s.steps[min(s.attempts, len(s.steps)-1)]
	s.attempts++
	if step.cancel {
		s.cancel()
	}
	if step.real {
		return spawnOnce(ctx, bin, args, cfg)
	}
	if step.err != nil {
		return nil, nil, nil, nil, step.err
	}
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	closeQuietlyAll(inR, outW, errW)
	return inW, outR, errR, NewMockProcessHandle(12345), nil
}

func TestDefaultDaemonSpawner_RetryAndTransientError(t *testing.T) {
	tempDir := t.TempDir()
	// A missing binary with a sibling .old backup and a non-executable binary both look like an
	// in-progress binary replacement, so their spawn errors are transient.
	require.NoError(t, os.WriteFile(filepath.Join(tempDir, "missing-with-old.12345.old"), []byte("#!/bin/sh\nexit 0\n"), 0o755), "failed creating old backup")
	require.NoError(t, os.WriteFile(filepath.Join(tempDir, "non-exec-bin"), []byte("#!/bin/sh\nexit 0\n"), 0o644), "failed creating non-executable bin")
	ms := time.Millisecond

	tests := []struct {
		name         string
		bin          string
		retryDelays  []time.Duration
		steps        []retrySpawnStep
		wantAttempts int
		wantOK       bool
		wantErrSub   string
		wantCanceled bool
	}{
		{name: "missing binary with old sibling exhausts retries", bin: "missing-with-old", retryDelays: []time.Duration{ms, ms}, steps: []retrySpawnStep{{real: true}}, wantAttempts: 3},
		{name: "non-executable binary during replacement exhausts retries", bin: "non-exec-bin", retryDelays: []time.Duration{ms, ms}, steps: []retrySpawnStep{{real: true}}, wantAttempts: 3},
		{name: "recovering binary succeeds on retry", bin: "dummy-binary", retryDelays: []time.Duration{ms, 2 * ms}, steps: []retrySpawnStep{{err: syscall.ETXTBSY}, {}}, wantAttempts: 2, wantOK: true},
		{
			name: "cancellation during retry wait returns context error", bin: "missing-with-old", retryDelays: []time.Duration{500 * ms},
			steps: []retrySpawnStep{{err: syscall.ETXTBSY, cancel: true}}, wantAttempts: 1, wantErrSub: "failed spawning daemon", wantCanceled: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			script := &retrySpawnScript{steps: tc.steps, cancel: cancel}
			spawner := &DefaultDaemonSpawner{RetryDelays: tc.retryDelays, spawnOnceFn: script.spawn}
			stdin, stdout, stderr, handle, err := spawner.Spawn(ctx, DaemonConfig{AgyBin: filepath.Join(tempDir, tc.bin)})
			assert.Equal(t, tc.wantAttempts, script.attempts, "attempts = %d, want %d", script.attempts, tc.wantAttempts)
			if !tc.wantOK {
				assertSpawnFailure(t, err, tc.wantErrSub, tc.wantCanceled)
				return
			}
			require.NoError(t, err, "expected success")
			require.NotNil(t, stdin, "expected valid stdin")
			require.NotNil(t, stdout, "expected valid stdout")
			require.NotNil(t, stderr, "expected valid stderr")
			require.NotNil(t, handle, "expected valid handle")
			closeQuietlyAll(stdin, stdout, stderr)
			require.NoError(t, handle.Kill(), "handle.Kill")
			require.NoError(t, handle.Wait(), "handle.Wait")
		})
	}
}

func assertSpawnFailure(t *testing.T, err error, expectSub string, assertCtx bool) {
	t.Helper()
	require.Error(t, err)
	if expectSub != "" {
		require.ErrorContains(t, err, expectSub)
	}
	if assertCtx {
		require.ErrorIs(t, err, context.Canceled)
	}
}

func TestTransientBinarySpawnHelperFunctions(t *testing.T) {
	tempDir := t.TempDir()

	// Relative path with Cwd check
	cwdSubdir := filepath.Join(tempDir, "subproject")
	require.NoError(t, os.MkdirAll(cwdSubdir, 0o755), "failed creating subdir")
	relBin := "./bin/custom-agy"
	absRelTarget := filepath.Join(cwdSubdir, relBin)
	require.NoError(t, os.MkdirAll(filepath.Dir(absRelTarget), 0o755), "failed creating target dir")
	assert.False(t, hasActiveBinaryReplacement(relBin, cwdSubdir), "expected false before file creation")
	require.NoError(t, os.WriteFile(absRelTarget+".123.old", []byte("#!/bin/sh\n"), 0o755), "failed creating old backup in cwd")
	assert.True(t, hasActiveBinaryReplacement(relBin, cwdSubdir), "expected true for relative bin with .old in Cwd")

	// PATH lookup test for non-slash binary
	binName := "test-custom-bin-unique"
	origPath := os.Getenv("PATH")
	t.Setenv("PATH", tempDir+":"+origPath)

	assert.False(t, hasActiveBinaryReplacement(binName, ""), "expected false when no file exists")

	// Create non-executable in tempDir (which is in PATH)
	targetInPath := filepath.Join(tempDir, binName)
	require.NoError(t, os.WriteFile(targetInPath, []byte("#!/bin/sh\n"), 0o644), "failed creating target")

	assert.True(t, hasActiveBinaryReplacement(binName, ""), "expected true for non-executable binary found in PATH")

	// Make executable
	require.NoError(t, os.Chmod(targetInPath, 0o755), "failed chmod")
	assert.False(t, hasActiveBinaryReplacement(binName, ""), "expected false for executable binary with no .old sibling")

	// Add .old sibling
	oldPath := targetInPath + ".999.old"
	require.NoError(t, os.WriteFile(oldPath, []byte("#!/bin/sh\n"), 0o755), "failed creating oldPath")
	assert.True(t, hasActiveBinaryReplacement(binName, ""), "expected true for binary with .old sibling in PATH")

	// Default delays fallback in Spawn
	spawnerDefault := &DefaultDaemonSpawner{}
	in, out, errR, ph, err := spawnerDefault.Spawn(t.Context(), DaemonConfig{
		AgyBin: "/nonexistent/binary/that/never/exists",
	})
	if !assert.Error(t, err, "expected spawn error with default spawner delays") {
		closeQuietlyAll(in, out, errR)
		if ph != nil {
			assert.NoError(t, ph.Kill(), "ph.Kill")
		}
	}
}
