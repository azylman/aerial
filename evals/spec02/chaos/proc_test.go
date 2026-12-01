package chaos

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

type recordingCmdRunner struct {
	listOut  string
	listErr  error
	buildErr error
	failPkg  string
	calls    [][]string
}

func (r *recordingCmdRunner) Run(_ context.Context, _ string, name string, args ...string) (string, error) {
	call := append([]string{name}, args...)
	r.calls = append(r.calls, call)
	if len(args) > 0 && args[0] == "list" {
		return r.listOut, r.listErr
	}
	if len(args) > 0 && args[0] == "build" {
		if r.failPkg != "" && len(args) >= 4 && args[3] == r.failPkg {
			return "compile error", r.buildErr
		}
		if r.buildErr != nil && r.failPkg == "" {
			return "compile error", r.buildErr
		}
		return "", nil
	}
	return "", nil
}

func TestResolveAndBuildBinariesOverridesAndSingle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	bins, err := ResolveAndBuildBinaries(ctx, nil, "", "", "/prebuilt/forge")
	if err != nil || !slices.Equal(bins, []string{"/prebuilt/forge"}) {
		t.Fatalf("prebuilt override: got (%v, %v)", bins, err)
	}
	if _, emptyErr := ResolveAndBuildBinaries(ctx, nil, "", "", ""); emptyErr == nil {
		t.Fatal("expected error when both workspaceDir and binaryPath are empty")
	}
	if _, nilRunnerErr := ResolveAndBuildBinaries(ctx, nil, t.TempDir(), "", ""); nilRunnerErr == nil {
		t.Fatal("expected error when runner is nil")
	}

	ws := t.TempDir()
	runner := &recordingCmdRunner{}
	bins, err = ResolveAndBuildBinaries(ctx, runner, ws, "./cmd/api", "")
	if err != nil || !slices.Equal(bins, []string{filepath.Join(ws, "forge-bin")}) {
		t.Fatalf("explicit package override: got (%v, %v)", bins, err)
	}

	singleRunner := &recordingCmdRunner{
		listOut: "main example.com/forge/cmd/forge\nforge example.com/forge/internal/dag\n",
	}
	bins, err = ResolveAndBuildBinaries(ctx, singleRunner, ws, "", "")
	if err != nil || !slices.Equal(bins, []string{filepath.Join(ws, "forge-bin")}) {
		t.Fatalf("single main: got (%v, %v)", bins, err)
	}
}

func TestResolveAndBuildBinariesMultiCmd(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ws := t.TempDir()

	runner := &recordingCmdRunner{
		listOut: strings.Join([]string{
			"main example.com/forge/cmd/worker",
			"main example.com/forge/cmd/api",
			"main example.com/forge/cmd/bridge",
			"dag example.com/forge/internal/dag",
		}, "\n"),
	}
	bins, err := ResolveAndBuildBinaries(ctx, runner, ws, "", "")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []string{
		filepath.Join(ws, "forge-bin-api"),
		filepath.Join(ws, "forge-bin-bridge"),
		filepath.Join(ws, "forge-bin-worker"),
	}
	if !slices.Equal(bins, want) {
		t.Fatalf("got %v, want %v", bins, want)
	}
	wantTargets := []string{
		"example.com/forge/cmd/api",
		"example.com/forge/cmd/bridge",
		"example.com/forge/cmd/worker",
	}
	for i, target := range wantTargets {
		if got := runner.calls[i+1][4]; got != target {
			t.Fatalf("build[%d] target = %q, want %q", i, got, target)
		}
	}

	dupRunner := &recordingCmdRunner{
		listOut: "main example.com/forge/cmd/a/svc\nmain example.com/forge/cmd/b/svc\n",
	}
	dupBins, err := ResolveAndBuildBinaries(ctx, dupRunner, ws, "", "")
	if err != nil {
		t.Fatalf("duplicate basename error: %v", err)
	}
	wantDup := []string{
		filepath.Join(ws, "forge-bin-svc"),
		filepath.Join(ws, "forge-bin-svc-2"),
	}
	if !slices.Equal(dupBins, wantDup) {
		t.Fatalf("got %v, want %v", dupBins, wantDup)
	}
}

func TestResolveAndBuildBinariesErrors(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	ws := t.TempDir()

	cases := []struct {
		name   string
		runner *recordingCmdRunner
	}{
		{
			name:   "list error propagates",
			runner: &recordingCmdRunner{listErr: errors.New("boom")},
		},
		{
			name: "multi build error propagates",
			runner: &recordingCmdRunner{
				listOut:  "main example.com/forge/cmd/api\nmain example.com/forge/cmd/worker\n",
				buildErr: errors.New("compile boom"),
				failPkg:  "example.com/forge/cmd/worker",
			},
		},
		{
			name: "single build error propagates",
			runner: &recordingCmdRunner{
				listOut:  "main example.com/forge/cmd/api\n",
				buildErr: errors.New("compile boom"),
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := ResolveAndBuildBinaries(ctx, tc.runner, ws, "", ""); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func linkTestHelper(t *testing.T, dir, name string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	dst := filepath.Join(dir, name)
	if err := os.Symlink(exe, dst); err != nil {
		t.Fatalf("symlink %s: %v", name, err)
	}
	return dst
}

func waitForReadyFile(t *testing.T, path string) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		select {
		case <-timer.C:
			t.Fatalf("timed out waiting for ready file %s", path)
		case <-ticker.C:
		}
	}
}

func mustURLPort(t *testing.T, raw string) string {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil || u.Port() == "" {
		t.Fatalf("parse port from %q: %v", raw, err)
	}
	return u.Port()
}

func TestMultiProcessStartAndGracefulStop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()
	apiBin := linkTestHelper(t, tmp, "forge-bin-api")
	workerBin := linkTestHelper(t, tmp, "forge-bin-worker")
	readyFile := filepath.Join(tmp, "worker.ready")

	h, err := StartProcess(ctx, ProcessConfig{
		BinaryPaths:   []string{apiBin, workerBin},
		HealthTimeout: 5 * time.Second,
		ExtraEnv:      []string{"FORGE_CHAOS_HELPER=multi", "FORGE_CHAOS_READY_FILE=" + readyFile},
	})
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	if h.PID() <= 0 {
		t.Fatalf("expected positive PID, got %d", h.PID())
	}
	waitForReadyFile(t, readyFile)

	stopCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := h.Stop(stopCtx); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if err := h.Wait(); err != nil {
		t.Fatalf("Wait after clean stop: %v", err)
	}
	logs := h.Logs()
	if !strings.Contains(logs, "=== forge-bin-api ===") || !strings.Contains(logs, "=== forge-bin-worker ===") {
		t.Fatalf("expected labeled logs for both binaries, got:\n%s", logs)
	}
	wantWorkerLine := fmt.Sprintf("worker-started HTTP_PORT=%s RESTATE_PORT=%s", mustURLPort(t, h.BaseURL()), mustURLPort(t, h.RestateURL()))
	if !strings.Contains(logs, "helper ready") || !strings.Contains(logs, wantWorkerLine) {
		t.Fatalf("expected startup logs with shared ports (%q), got:\n%s", wantWorkerLine, logs)
	}
}

func TestMultiProcessKillAndStopTimeout(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()
	apiBin := linkTestHelper(t, tmp, "forge-bin-api")
	stubbornBin := linkTestHelper(t, tmp, "forge-bin-stubborn")
	readyFile1 := filepath.Join(tmp, "stubborn1.ready")

	h, err := StartProcess(ctx, ProcessConfig{
		BinaryPaths:   []string{apiBin, stubbornBin},
		HealthTimeout: 5 * time.Second,
		ExtraEnv:      []string{"FORGE_CHAOS_HELPER=multi", "FORGE_CHAOS_READY_FILE=" + readyFile1},
	})
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	waitForReadyFile(t, readyFile1)
	if killErr := h.Kill(); killErr != nil {
		t.Fatalf("Kill: %v", killErr)
	}
	if waitErr := h.Wait(); waitErr == nil || !strings.Contains(waitErr.Error(), "killed") {
		t.Fatalf("expected killed Wait error after SIGKILL, got: %v", waitErr)
	}

	readyFile2 := filepath.Join(tmp, "stubborn2.ready")
	h2, err := StartProcess(ctx, ProcessConfig{
		BinaryPaths:   []string{apiBin, stubbornBin},
		HealthTimeout: 5 * time.Second,
		ExtraEnv:      []string{"FORGE_CHAOS_HELPER=multi", "FORGE_CHAOS_READY_FILE=" + readyFile2},
	})
	if err != nil {
		t.Fatalf("StartProcess 2: %v", err)
	}
	waitForReadyFile(t, readyFile2)
	stopCtx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	if err := h2.Stop(stopCtx); err != nil {
		t.Fatalf("Stop with timeout fallback: %v", err)
	}
	if err := h2.Wait(); err == nil || !strings.Contains(err.Error(), "killed") {
		t.Fatalf("expected killed Wait error after Stop timeout fallback, got: %v", err)
	}
}

func TestMultiProcessEarlyExitAndStartFailure(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()
	crashBin := linkTestHelper(t, tmp, "forge-bin-crasher")
	sleeperBin := linkTestHelper(t, tmp, "forge-bin-sleeper")

	_, err := StartProcess(ctx, ProcessConfig{
		BinaryPaths:   []string{sleeperBin, crashBin},
		HealthTimeout: 5 * time.Second,
		ExtraEnv:      []string{"FORGE_CHAOS_HELPER=multi"},
	})
	if err == nil || !strings.Contains(err.Error(), "process exited before becoming healthy") || !strings.Contains(err.Error(), "crasher-boom") {
		t.Fatalf("expected early-exit error with combined logs, got: %v", err)
	}

	_, err = StartProcess(ctx, ProcessConfig{
		BinaryPaths:   []string{sleeperBin, "/nonexistent/forge-bin-missing"},
		HealthTimeout: 2 * time.Second,
		StartStagger:  -1,
		ExtraEnv:      []string{"FORGE_CHAOS_HELPER=multi"},
	})
	if err == nil || !strings.Contains(err.Error(), "forge-bin-missing") {
		t.Fatalf("expected missing binary error, got: %v", err)
	}
}

func writeTestScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatalf("write script %s: %v", name, err)
	}
	return p
}

func TestMultiProcessStartStaggerAndCancelCleanup(t *testing.T) {
	t.Parallel()

	t.Run("stagger delays consecutive siblings", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		tmp := t.TempDir()
		apiBin := linkTestHelper(t, tmp, "forge-bin-api")
		workerBin := linkTestHelper(t, tmp, "forge-bin-worker")
		readyFile := filepath.Join(tmp, "worker.ready")

		start := time.Now()
		h, err := StartProcess(ctx, ProcessConfig{
			BinaryPaths:   []string{apiBin, workerBin},
			HealthTimeout: 5 * time.Second,
			StartStagger:  150 * time.Millisecond,
			ExtraEnv:      []string{"FORGE_CHAOS_HELPER=multi", "FORGE_CHAOS_READY_FILE=" + readyFile},
		})
		if err != nil {
			t.Fatalf("StartProcess: %v", err)
		}
		defer func() { _ = h.Kill() }()

		if elapsed := time.Since(start); elapsed < 120*time.Millisecond {
			t.Fatalf("expected staggered startup to take >= 120ms, got %v", elapsed)
		}
		waitForReadyFile(t, readyFile)
	})

	t.Run("cancel during stagger kills started children", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		pidFile := filepath.Join(tmp, "first.pid")
		firstScript := writeTestScript(t, tmp, "forge-bin-first", fmt.Sprintf("#!/bin/sh\necho $$ > %q\nexec sleep 30\n", pidFile))
		secondScript := writeTestScript(t, tmp, "forge-bin-second", "#!/bin/sh\nexec sleep 30\n")

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		go func() {
			waitForReadyFile(t, pidFile)
			cancel()
		}()

		_, err := StartProcess(ctx, ProcessConfig{
			BinaryPaths:   []string{firstScript, secondScript},
			HealthTimeout: 5 * time.Second,
			StartStagger:  5 * time.Second,
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled during stagger, got: %v", err)
		}

		rawPID, readErr := os.ReadFile(pidFile)
		if readErr != nil {
			t.Fatalf("read pid file: %v", readErr)
		}
		pid, parseErr := strconv.Atoi(strings.TrimSpace(string(rawPID)))
		if parseErr != nil {
			t.Fatalf("parse pid %q: %v", string(rawPID), parseErr)
		}
		if _, statErr := os.Stat(fmt.Sprintf("/proc/%d", pid)); !errors.Is(statErr, os.ErrNotExist) {
			t.Fatalf("expected first child pid %d to be dead, got stat err: %v", pid, statErr)
		}
	})
}

func TestMultiProcessRetryOnFirstBootEarlyExit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()
	apiBin := linkTestHelper(t, tmp, "forge-bin-api")
	sentinel := filepath.Join(tmp, "first-boot.done")
	flakyScript := writeTestScript(t, tmp, "forge-bin-flaky", fmt.Sprintf(
		"#!/bin/sh\nif [ ! -f %q ]; then\n  touch %q\n  echo \"transient-ddl-race\"\n  exit 1\nfi\necho \"sibling-recovered\"\nexec sleep 30\n",
		sentinel, sentinel,
	))

	h, err := StartProcess(ctx, ProcessConfig{
		BinaryPaths:   []string{apiBin, flakyScript},
		HealthTimeout: 5 * time.Second,
		StartStagger:  -1,
		ExtraEnv:      []string{"FORGE_CHAOS_HELPER=multi"},
	})
	if err != nil {
		t.Fatalf("expected single-retry recovery, got error: %v", err)
	}
	defer func() { _ = h.Kill() }()

	if logs := h.Logs(); !strings.Contains(logs, "sibling-recovered") {
		t.Fatalf("expected recovered sibling log, got:\n%s", logs)
	}
}

func TestMultiProcessPersistentFailureReturnsLogs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()
	apiBin := linkTestHelper(t, tmp, "forge-bin-api")
	alwaysCrash := writeTestScript(t, tmp, "forge-bin-always-crash", "#!/bin/sh\necho \"persistent-crash-log\"\nexit 1\n")

	_, err := StartProcess(ctx, ProcessConfig{
		BinaryPaths:   []string{apiBin, alwaysCrash},
		HealthTimeout: 5 * time.Second,
		StartStagger:  -1,
		ExtraEnv:      []string{"FORGE_CHAOS_HELPER=multi"},
	})
	if err == nil || !strings.Contains(err.Error(), "process exited before becoming healthy") || !strings.Contains(err.Error(), "persistent-crash-log") {
		t.Fatalf("expected persistent failure with combined logs, got: %v", err)
	}
}
