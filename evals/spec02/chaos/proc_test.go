package chaos

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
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
		name      string
		runner    *recordingCmdRunner
		singleAPI bool
	}{
		{
			name:      "single API rejects multiple cmd mains",
			runner:    &recordingCmdRunner{listOut: "main example.com/forge/cmd/api\nmain example.com/forge/cmd/worker\n"},
			singleAPI: true,
		},
		{
			name:   "multiple non-cmd mains rejected",
			runner: &recordingCmdRunner{listOut: "main example.com/forge/a\nmain example.com/forge/b\n"},
		},
		{
			name:   "no main packages rejected",
			runner: &recordingCmdRunner{listOut: "dag example.com/forge/internal/dag\n"},
		},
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
			if tc.singleAPI {
				if _, err := ResolveAndBuildBinary(ctx, tc.runner, ws, "", ""); err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if _, err := ResolveAndBuildBinaries(ctx, tc.runner, ws, "", ""); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func writeTestScript(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatalf("write script %s: %v", name, err)
	}
	return p
}

func buildTestAPIBinary(t *testing.T, dir string) string {
	t.Helper()
	apiBin := filepath.Join(dir, "forge-bin-api")
	apiSrc := filepath.Join(dir, "api.go")
	if err := os.WriteFile(apiSrc, []byte(`package main

import (
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	fmt.Printf("api-started HTTP_PORT=%s RESTATE_PORT=%s\n", os.Getenv("HTTP_PORT"), os.Getenv("RESTATE_PORT"))
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	srv := &http.Server{Addr: "127.0.0.1:" + os.Getenv("HTTP_PORT"), Handler: mux}
	go func() { _ = srv.ListenAndServe() }()
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGINT)
	<-sig
	fmt.Println("api-stopping")
}
`), 0o600); err != nil {
		t.Fatalf("write api.go: %v", err)
	}
	if out, err := (OSCommandRunner{}).Run(context.Background(), dir, "go", "build", "-o", apiBin, apiSrc); err != nil {
		t.Fatalf("build api helper: %v\n%s", err, out)
	}
	return apiBin
}

func TestMultiProcessStartAndGracefulStop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()
	apiBin := buildTestAPIBinary(t, tmp)
	workerScript := writeTestScript(t, tmp, "forge-bin-worker", `
echo "worker-started HTTP_PORT=$HTTP_PORT RESTATE_PORT=$RESTATE_PORT"
trap 'echo "worker-stopping"; exit 0' TERM
while true; do sleep 1; done
`)

	h, err := StartProcess(ctx, ProcessConfig{
		BinaryPaths:   []string{apiBin, workerScript},
		HealthTimeout: 5 * time.Second,
		ExtraEnv:      []string{"TEST_MARKER=1"},
	})
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	if h.PID() <= 0 {
		t.Fatalf("expected positive PID, got %d", h.PID())
	}
	resp, err := http.Get(h.BaseURL() + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatalf("close healthz body: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}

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
	if !strings.Contains(logs, "api-started") || !strings.Contains(logs, "worker-started") {
		t.Fatalf("expected startup logs from both binaries, got:\n%s", logs)
	}
}

func TestMultiProcessKillAndStopTimeout(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()
	apiBin := buildTestAPIBinary(t, tmp)
	stubbornWorker := writeTestScript(t, tmp, "forge-bin-stubborn", `
trap '' TERM
echo "stubborn-started"
while true; do sleep 1; done
`)

	h, err := StartProcess(ctx, ProcessConfig{
		BinaryPaths:   []string{apiBin, stubbornWorker},
		HealthTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("StartProcess: %v", err)
	}
	if killErr := h.Kill(); killErr != nil {
		t.Fatalf("Kill: %v", killErr)
	}
	if waitErr := h.Wait(); waitErr == nil {
		t.Fatal("expected non-nil Wait error after SIGKILL")
	}

	h2, err := StartProcess(ctx, ProcessConfig{
		BinaryPaths:   []string{apiBin, stubbornWorker},
		HealthTimeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("StartProcess 2: %v", err)
	}
	stopCtx, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
	defer cancel()
	if err := h2.Stop(stopCtx); err != nil {
		t.Fatalf("Stop with timeout fallback: %v", err)
	}
	if err := h2.Wait(); err == nil {
		t.Fatal("expected non-nil Wait error after forced kill")
	}
}

func TestMultiProcessEarlyExitAndStartFailure(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tmp := t.TempDir()
	crashScript := writeTestScript(t, tmp, "forge-bin-crasher", "echo crasher-boom\nexit 1\n")
	slowWorker := writeTestScript(t, tmp, "forge-bin-sleeper", "echo sleeper-alive\nwhile true; do sleep 1; done\n")

	_, err := StartProcess(ctx, ProcessConfig{
		BinaryPaths:   []string{slowWorker, crashScript},
		HealthTimeout: 5 * time.Second,
	})
	if err == nil || !strings.Contains(err.Error(), "crasher-boom") {
		t.Fatalf("expected early-exit error with combined logs, got: %v", err)
	}

	_, err = StartProcess(ctx, ProcessConfig{
		BinaryPaths:   []string{slowWorker, "/nonexistent/forge-bin-missing"},
		HealthTimeout: 2 * time.Second,
	})
	if err == nil || !strings.Contains(err.Error(), "forge-bin-missing") {
		t.Fatalf("expected missing binary error, got: %v", err)
	}
}

func TestOSProcessHandleEmptyPID(t *testing.T) {
	t.Parallel()
	h := &osProcessHandle{}
	if got := h.PID(); got != 0 {
		t.Fatalf("PID() = %d, want 0", got)
	}
	if err := h.Kill(); err != nil {
		t.Fatalf("Kill() on empty handle: %v", err)
	}
	if err := h.Wait(); err != nil {
		t.Fatalf("Wait() on empty handle: %v", err)
	}
	if logs := h.Logs(); logs != "" {
		t.Fatalf("Logs() = %q, want empty", logs)
	}
	if h.BaseURL() != "" || h.RestateURL() != "" {
		t.Fatalf("expected empty URLs, got %q / %q", h.BaseURL(), h.RestateURL())
	}
}
