package chaos

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMain(m *testing.M) {
	switch os.Getenv("FORGE_CHAOS_HELPER") {
	case "healthy":
		runHelperServer(false)
		os.Exit(0)
	case "ignore-term":
		runHelperServer(true)
		os.Exit(0)
	case "exit":
		fmt.Fprintln(os.Stderr, "helper exiting immediately")
		os.Exit(1)
	case "multi":
		runMultiHelper(filepath.Base(os.Args[0]))
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func runMultiHelper(name string) {
	switch name {
	case "forge-bin-api":
		runHelperServer(false)
	case "forge-bin-worker":
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
		fmt.Fprintf(os.Stdout, "worker-started HTTP_PORT=%s RESTATE_PORT=%s\n", os.Getenv("HTTP_PORT"), os.Getenv("RESTATE_PORT"))
		signalReadyFile()
		<-sigCh
		fmt.Fprintln(os.Stdout, "worker-stopping")
	case "forge-bin-stubborn":
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGTERM)
		fmt.Fprintln(os.Stdout, "stubborn-started")
		signalReadyFile()
		for range sigCh {
		}
	case "forge-bin-crasher":
		fmt.Fprintln(os.Stderr, "crasher-boom")
		os.Exit(1)
	case "forge-bin-sleeper":
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
		fmt.Fprintln(os.Stdout, "sleeper-alive")
		<-sigCh
	case "forge-bin-pid-sleeper":
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
		if p := os.Getenv("FORGE_CHAOS_PID_FILE"); p != "" {
			tmp := p + ".tmp"
			if err := os.WriteFile(tmp, []byte(fmt.Sprintf("%d\n", os.Getpid())), 0o600); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(4)
			}
			if err := os.Rename(tmp, p); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(4)
			}
		}
		<-sigCh
	case "forge-bin-marker":
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
		if p := os.Getenv("FORGE_CHAOS_MARKER_FILE"); p != "" {
			if err := os.WriteFile(p, []byte("started\n"), 0o600); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(4)
			}
		}
		<-sigCh
	case "forge-bin-flaky":
		sentinel := os.Getenv("FORGE_CHAOS_SENTINEL_FILE")
		if _, err := os.Stat(sentinel); errors.Is(err, os.ErrNotExist) {
			if writeErr := os.WriteFile(sentinel, []byte("boot1\n"), 0o600); writeErr != nil {
				fmt.Fprintln(os.Stderr, writeErr)
				os.Exit(4)
			}
			fmt.Fprintln(os.Stderr, "transient-ddl-race")
			os.Exit(1)
		}
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
		fmt.Fprintln(os.Stdout, "sibling-recovered")
		<-sigCh
	}
}

func signalReadyFile() {
	if p := os.Getenv("FORGE_CHAOS_READY_FILE"); p != "" {
		if err := os.WriteFile(p, []byte("ready\n"), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(4)
		}
	}
}

func runHelperServer(ignoreTerm bool) {
	sigCh := make(chan os.Signal, 1)
	if ignoreTerm {
		signal.Ignore(syscall.SIGTERM)
	} else {
		signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	}
	port := os.Getenv("HTTP_PORT")
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:"+port)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 2 * time.Second}
	go func() {
		if serveErr := srv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			fmt.Fprintln(os.Stderr, serveErr)
		}
	}()
	wd, wdErr := os.Getwd()
	if wdErr != nil {
		fmt.Fprintln(os.Stderr, wdErr)
		os.Exit(3)
	}
	fmt.Fprintf(os.Stdout, "WD=%s\nHTTP_PORT=%s\nRESTATE_ADVERTISE_URL=%s\nDATABASE_URL=%s\nNATS_URL=%s\nRESTATE_INGRESS_URL=%s\nRESTATE_ADMIN_URL=%s\nhelper ready\n",
		wd,
		os.Getenv("HTTP_PORT"),
		os.Getenv("RESTATE_ADVERTISE_URL"),
		os.Getenv("DATABASE_URL"),
		os.Getenv("NATS_URL"),
		os.Getenv("RESTATE_INGRESS_URL"),
		os.Getenv("RESTATE_ADMIN_URL"),
	)
	if ignoreTerm {
		select {}
	}
	<-sigCh
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if shutErr := srv.Shutdown(ctx); shutErr != nil {
		fmt.Fprintln(os.Stderr, shutErr)
	}
}

func newLoopbackTestClient(t *testing.T, timeout time.Duration) *http.Client {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	c := srv.Client()
	c.Timeout = timeout
	return c
}

func TestCallbackServerFaultSequences(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name           string
		path           string
		rule           FaultRule
		requests       int
		wantStatuses   []int
		wantRetryAfter string
	}{
		{
			name:         "503_twice_then_200",
			path:         "/cb/503",
			rule:         FaultRule{StatusSequence: []int{503, 503, 200}},
			requests:     4,
			wantStatuses: []int{503, 503, 200, 200},
		},
		{
			name:           "429_with_retry_after_then_200",
			path:           "/cb/429",
			rule:           FaultRule{StatusSequence: []int{429}, RetryAfter: "2"},
			requests:       2,
			wantStatuses:   []int{429, 200},
			wantRetryAfter: "2",
		},
		{
			name:         "400_terminal_always_fails",
			path:         "/cb/400",
			rule:         FaultRule{TerminalStatus: http.StatusBadRequest},
			requests:     2,
			wantStatuses: []int{400, 400},
		},
		{
			name:         "delay_and_custom_response_status",
			path:         "/cb/delay",
			rule:         FaultRule{Delay: 5 * time.Millisecond, ResponseStatus: http.StatusAccepted},
			requests:     1,
			wantStatuses: []int{202},
		},
		{
			name:         "per_attempt_delays_and_zero_seq_entry",
			path:         "/cb/per-attempt",
			rule:         FaultRule{StatusSequence: []int{0}, Delays: []time.Duration{5 * time.Millisecond}},
			requests:     1,
			wantStatuses: []int{200},
		},
		{
			name:           "default_error_response_status_with_retry_after",
			path:           "/cb/err-default",
			rule:           FaultRule{ResponseStatus: http.StatusServiceUnavailable, RetryAfter: "3"},
			requests:       1,
			wantStatuses:   []int{503},
			wantRetryAfter: "3",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			cs, err := NewCallbackServer(ctx)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, cs.Close()) })

			cs.SetRule(tc.path, tc.rule)
			client := newLoopbackTestClient(t, 2*time.Second)

			body := `{"dispatch_id":"disp-1","build_id":"bld-1","node_id":"node-a","kind":"code","attempt_context":{"attempt":1},"payload":{"repo":"aerial"}}`
			gotStatuses := make([]int, 0, tc.requests)
			for i := range tc.requests {
				req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, cs.URL()+tc.path, bytes.NewBufferString(body))
				require.NoError(t, reqErr)
				req.Header.Set("Idempotency-Key", "idem-1")
				req.Header.Set("X-Trace", "trace-1")
				resp, doErr := client.Do(req)
				require.NoError(t, doErr)
				require.NoError(t, resp.Body.Close())
				gotStatuses = append(gotStatuses, resp.StatusCode)
				if i == 0 && tc.wantRetryAfter != "" {
					require.Equal(t, tc.wantRetryAfter, resp.Header.Get("Retry-After"))
				}
			}
			require.Equal(t, tc.wantStatuses, gotStatuses)

			recs, err := cs.WaitForDispatches(ctx, tc.path, tc.requests)
			require.NoError(t, err)
			require.Len(t, recs, tc.requests)
			require.Equal(t, "idem-1", recs[0].IdempotencyKey)
			require.Equal(t, "disp-1", recs[0].Payload.DispatchID)
			require.Equal(t, "bld-1", recs[0].Payload.BuildID)
			require.Equal(t, "node-a", recs[0].Payload.NodeID)
			require.Equal(t, "code", recs[0].Payload.Kind)
			require.Equal(t, "trace-1", recs[0].Headers.Get("X-Trace"))
			require.Equal(t, tc.wantStatuses[0], recs[0].ResponseStatus)
			require.Len(t, cs.Attempts(tc.path), tc.requests)
		})
	}
}

func TestCallbackServerBarriersHangAndWaiters(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	cs, err := NewCallbackServer(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, cs.Close()) })

	onEntered := make(chan struct{}, 1)
	onResponded := make(chan struct{}, 1)
	release := make(chan struct{})
	cs.SetRule("/cb/barrier", FaultRule{
		OnEntered:   onEntered,
		Release:     release,
		OnResponded: onResponded,
	})

	client := newLoopbackTestClient(t, 2*time.Second)
	errCh := make(chan error, 1)
	go func() {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, cs.URL()+"/cb/barrier", bytes.NewBufferString(`{"node_id":"n1"}`))
		if reqErr != nil {
			errCh <- reqErr
			return
		}
		resp, doErr := client.Do(req)
		if doErr != nil {
			errCh <- doErr
			return
		}
		errCh <- resp.Body.Close()
	}()

	<-onEntered
	close(release)
	<-onResponded
	require.NoError(t, <-errCh)

	// ClearRule falls back to default 200 OK.
	cs.ClearRule("/cb/barrier")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cs.URL()+"/cb/barrier", bytes.NewBufferString(`not-json`))
	require.NoError(t, err)
	resp, err := client.Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusOK, resp.StatusCode)

	// Hang rule holds only the first HangCount attempts until client context expires.
	cs.SetRule("/cb/hang", FaultRule{HangCount: 1})
	hangCtx, hangCancel := context.WithTimeout(ctx, 25*time.Millisecond)
	defer hangCancel()
	hangReq, err := http.NewRequestWithContext(hangCtx, http.MethodPost, cs.URL()+"/cb/hang", bytes.NewBufferString(`{}`))
	require.NoError(t, err)
	hangResp, err := client.Do(hangReq)
	if hangResp != nil {
		require.NoError(t, hangResp.Body.Close())
	}
	require.Error(t, err)
	require.Len(t, cs.Attempts("/cb/hang"), 1)
	require.Empty(t, cs.Dispatches("/cb/hang"))

	// Second request to /cb/hang succeeds because HangCount is 1.
	hangReq2, err := http.NewRequestWithContext(ctx, http.MethodPost, cs.URL()+"/cb/hang", bytes.NewBufferString(`{}`))
	require.NoError(t, err)
	hangResp2, err := client.Do(hangReq2)
	require.NoError(t, err)
	require.NoError(t, hangResp2.Body.Close())
	require.Equal(t, http.StatusOK, hangResp2.StatusCode)
	require.Len(t, cs.Attempts("/cb/hang"), 2)
	require.Len(t, cs.Dispatches("/cb/hang"), 1)

	// Per-attempt Delays override: first attempt delays 150ms (times out on 25ms client), second succeeds immediately.
	cs.SetRule("/cb/per-delay", FaultRule{Delays: []time.Duration{150 * time.Millisecond}})
	shortClient := newLoopbackTestClient(t, 25*time.Millisecond)
	pdReq1, err := http.NewRequestWithContext(ctx, http.MethodPost, cs.URL()+"/cb/per-delay", bytes.NewBufferString(`{}`))
	require.NoError(t, err)
	pdResp1, err := shortClient.Do(pdReq1)
	if pdResp1 != nil {
		require.NoError(t, pdResp1.Body.Close())
	}
	require.Error(t, err)
	pdReq2, err := http.NewRequestWithContext(ctx, http.MethodPost, cs.URL()+"/cb/per-delay", bytes.NewBufferString(`{}`))
	require.NoError(t, err)
	pdResp2, err := client.Do(pdReq2)
	require.NoError(t, err)
	require.NoError(t, pdResp2.Body.Close())
	require.Equal(t, http.StatusOK, pdResp2.StatusCode)

	// Release and Delay context cancellation branches record attempts but no completed dispatches.
	cs.SetRule("/cb/rel-cancel", FaultRule{Release: make(chan struct{})})
	cs.SetRule("/cb/delay-cancel", FaultRule{Delay: 80 * time.Millisecond})
	for _, p := range []string{"/cb/rel-cancel", "/cb/delay-cancel"} {
		r, rErr := http.NewRequestWithContext(ctx, http.MethodPost, cs.URL()+p, bytes.NewBufferString(`{}`))
		require.NoError(t, rErr)
		res, dErr := shortClient.Do(r)
		if res != nil {
			require.NoError(t, res.Body.Close())
		}
		require.Error(t, dErr)
		require.Len(t, cs.Attempts(p), 1)
	}
	// Wait past the 80ms delay window to prove the cancelled handler exited without recording a dispatch.
	waitDelayCtx, waitDelayCancel := context.WithTimeout(ctx, 110*time.Millisecond)
	defer waitDelayCancel()
	_, err = cs.WaitForDispatches(waitDelayCtx, "/cb/delay-cancel", 1)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Empty(t, cs.Dispatches("/cb/rel-cancel"))
	require.Empty(t, cs.Dispatches("/cb/delay-cancel"))
	getReq, err := http.NewRequestWithContext(ctx, http.MethodGet, cs.URL()+"/cb/any", http.NoBody)
	require.NoError(t, err)
	getResp, err := client.Do(getReq)
	require.NoError(t, err)
	require.NoError(t, getResp.Body.Close())
	require.Equal(t, http.StatusMethodNotAllowed, getResp.StatusCode)

	// WaitForUniqueDispatches and WaitForDispatchesQuiet.
	for _, key := range []string{"k1", "k1", "k2"} {
		uReq, uErr := http.NewRequestWithContext(ctx, http.MethodPost, cs.URL()+"/cb/uniq", bytes.NewBufferString(`{}`))
		require.NoError(t, uErr)
		uReq.Header.Set("Idempotency-Key", key)
		uResp, dErr := client.Do(uReq)
		require.NoError(t, dErr)
		require.NoError(t, uResp.Body.Close())
	}

	uniqRecs, err := cs.WaitForUniqueDispatches(ctx, "/cb/uniq", 2, 10*time.Millisecond)
	require.NoError(t, err)
	require.Len(t, uniqRecs, 3)

	quietRecs, err := cs.WaitForDispatchesQuiet(ctx, "/cb/uniq", 3, 10*time.Millisecond)
	require.NoError(t, err)
	require.Len(t, quietRecs, 3)

	// Timeout branches for waiters.
	tCtx, tCancel := context.WithTimeout(ctx, 15*time.Millisecond)
	defer tCancel()
	_, err = cs.WaitForDispatches(tCtx, "/cb/uniq", 99)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	tCtx2, tCancel2 := context.WithTimeout(ctx, 15*time.Millisecond)
	defer tCancel2()
	_, err = cs.WaitForDispatchesQuiet(tCtx2, "/cb/uniq", 3, 100*time.Millisecond)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	tCtx2b, tCancel2b := context.WithTimeout(ctx, 15*time.Millisecond)
	defer tCancel2b()
	_, err = cs.WaitForDispatchesQuiet(tCtx2b, "/cb/uniq", 99, 10*time.Millisecond)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	tCtx3, tCancel3 := context.WithTimeout(ctx, 15*time.Millisecond)
	defer tCancel3()
	_, err = cs.WaitForUniqueDispatches(tCtx3, "/cb/uniq", 3, 10*time.Millisecond)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	tCtx4, tCancel4 := context.WithTimeout(ctx, 15*time.Millisecond)
	defer tCancel4()
	_, err = cs.WaitForUniqueDispatches(tCtx4, "/cb/uniq", 2, 100*time.Millisecond)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestStartProcessAndLifecycle(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	exe, err := os.Executable()
	require.NoError(t, err)

	// Missing binary path fails.
	_, err = StartProcess(ctx, ProcessConfig{})
	require.ErrorContains(t, err, "binary path is required")

	// Non-existent binary fails.
	_, err = StartProcess(ctx, ProcessConfig{BinaryPath: "/nonexistent/forge-bin"})
	require.Error(t, err)

	// Process exiting before becoming healthy fails fast with logs.
	_, err = StartProcess(ctx, ProcessConfig{
		BinaryPath:    exe,
		ExtraEnv:      []string{"FORGE_CHAOS_HELPER=exit"},
		HealthTimeout: 2 * time.Second,
	})
	require.ErrorContains(t, err, "exited before becoming healthy")

	// Healthy process starts, exposes BaseURL/RestateURL/PID/Logs, and stops cleanly.
	workDir := t.TempDir()
	h, err := StartProcess(ctx, ProcessConfig{
		BinaryPath:        exe,
		WorkDir:           workDir,
		DatabaseURL:       "postgres://localhost/forge",
		NATSURL:           "nats://127.0.0.1:4222",
		RestateIngressURL: "http://127.0.0.1:8080",
		RestateAdminURL:   "http://127.0.0.1:9070",
		ExtraEnv:          []string{"FORGE_CHAOS_HELPER=healthy"},
		HealthTimeout:     3 * time.Second,
	})
	require.NoError(t, err)
	require.Positive(t, h.PID())
	require.NoError(t, h.Stop(ctx))
	require.NoError(t, h.Wait())
	logs := h.Logs()
	require.Contains(t, logs, "helper ready")
	require.Contains(t, logs, "WD="+workDir)
	require.Contains(t, logs, "DATABASE_URL=postgres://localhost/forge")
	require.Contains(t, logs, "NATS_URL=nats://127.0.0.1:4222")
	require.Contains(t, logs, "RESTATE_INGRESS_URL=http://127.0.0.1:8080")
	require.Contains(t, logs, "RESTATE_ADMIN_URL=http://127.0.0.1:9070")
	require.Contains(t, logs, "RESTATE_ADVERTISE_URL="+h.RestateURL())
	_, httpPort, err := net.SplitHostPort(h.BaseURL()[len("http://"):])
	require.NoError(t, err)
	require.Contains(t, logs, "HTTP_PORT="+httpPort)

	// Stop escalates to SIGKILL when context is cancelled on a replica that ignores SIGTERM.
	h2, err := StartProcess(ctx, ProcessConfig{
		BinaryPath:    exe,
		ExtraEnv:      []string{"FORGE_CHAOS_HELPER=ignore-term"},
		HealthTimeout: 3 * time.Second,
	})
	require.NoError(t, err)
	canceledCtx, cancelNow := context.WithCancel(ctx)
	cancelNow()
	stopStart := time.Now()
	require.NoError(t, h2.Stop(canceledCtx))
	require.Less(t, time.Since(stopStart), 2*time.Second)
	require.NoError(t, ctx.Err())
	require.ErrorContains(t, h2.Wait(), "killed")
	require.NoError(t, h2.Kill())
}

type recordedCmd struct {
	dir  string
	name string
	args []string
}

type mockCmdRunner struct {
	listOut  string
	listErr  error
	buildErr error
	calls    []recordedCmd
}

func (m *mockCmdRunner) Run(_ context.Context, dir, name string, args ...string) (string, error) {
	m.calls = append(m.calls, recordedCmd{dir: dir, name: name, args: append([]string(nil), args...)})
	if len(args) > 0 && args[0] == "list" {
		return m.listOut, m.listErr
	}
	return "", m.buildErr
}

func TestResolveMainPackageAndBuild(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	cases := []struct {
		name    string
		listOut string
		listErr error
		wantPkg string
		wantErr string
	}{
		{
			name:    "single_main",
			listOut: "store example.com/forge/store\nmain example.com/forge/cmd/forge\n",
			wantPkg: "example.com/forge/cmd/forge",
		},
		{
			name:    "prefers_cmd_main",
			listOut: "main example.com/forge\nmain example.com/forge/cmd/forge\n",
			wantPkg: "example.com/forge/cmd/forge",
		},
		{
			name:    "no_main",
			listOut: "store example.com/forge/store\n",
			wantErr: "no main package",
		},
		{
			name:    "multiple_non_cmd_mains",
			listOut: "main example.com/a\nmain example.com/b\n",
			wantErr: "multiple main packages",
		},
		{
			name:    "multiple_cmd_mains",
			listOut: "main example.com/forge/cmd/a\nmain example.com/forge/cmd/b\n",
			wantErr: "multiple main packages",
		},
		{
			name:    "list_error",
			listErr: errors.New("go list failed"),
			wantErr: "list packages",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pkg, err := resolveMainPackage(ctx, &mockCmdRunner{listOut: tc.listOut, listErr: tc.listErr}, "/ws")
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantPkg, pkg)
		})
	}

	// ResolveAndBuildBinary paths and OSCommandRunner.
	out, err := (OSCommandRunner{}).Run(ctx, t.TempDir(), "echo", "ok")
	require.NoError(t, err)
	require.Contains(t, out, "ok")

	badURLCtx, badURLCancel := context.WithTimeout(ctx, 20*time.Millisecond)
	t.Cleanup(badURLCancel)
	require.Error(t, waitHealthy(badURLCtx, nil, "http://\x7f", make(chan struct{})))

	bin, err := ResolveAndBuildBinary(ctx, nil, "", "", "/prebuilt/forge")
	require.NoError(t, err)
	require.Equal(t, "/prebuilt/forge", bin)

	_, err = ResolveAndBuildBinary(ctx, nil, "", "", "")
	require.ErrorContains(t, err, "either binaryPath or workspaceDir is required")

	ws := t.TempDir()
	_, err = ResolveAndBuildBinary(ctx, nil, ws, "", "")
	require.ErrorContains(t, err, "command runner is required")
	recRunner := &mockCmdRunner{listOut: "main example.com/forge/cmd/forge\n"}
	bin, err = ResolveAndBuildBinary(ctx, recRunner, ws, "", "")
	require.NoError(t, err)
	wantBin := filepath.Join(ws, "forge-bin")
	require.Equal(t, wantBin, bin)
	require.Len(t, recRunner.calls, 2)
	require.Equal(t, ws, recRunner.calls[1].dir)
	require.Equal(t, "go", recRunner.calls[1].name)
	require.Equal(t, []string{"build", "-o", wantBin, "example.com/forge/cmd/forge"}, recRunner.calls[1].args)

	_, err = ResolveAndBuildBinary(ctx, &mockCmdRunner{listErr: errors.New("list failed")}, ws, "", "")
	require.ErrorContains(t, err, "list packages")

	_, err = ResolveAndBuildBinary(ctx, &mockCmdRunner{buildErr: errors.New("compile failed")}, ws, "./cmd/forge", "")
	require.ErrorContains(t, err, "build forge binary")

	relRunner := &mockCmdRunner{listOut: "main example.com/forge/cmd/forge\n"}
	relBin, err := ResolveAndBuildBinary(ctx, relRunner, ".", "", "")
	require.NoError(t, err)
	require.True(t, filepath.IsAbs(relBin))
	require.Equal(t, filepath.Dir(relBin), relRunner.calls[1].dir)
}

func TestCallbackServerCloseForceClosesHungRequest(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	cs, err := NewCallbackServer(ctx)
	require.NoError(t, err)

	entered := make(chan struct{}, 1)
	cs.SetRule("/cb/hung-close", FaultRule{Hang: true, OnEntered: entered})

	client := newLoopbackTestClient(t, 10*time.Second)
	reqErrCh := make(chan error, 1)
	go func() {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, cs.URL()+"/cb/hung-close", bytes.NewBufferString(`{}`))
		if reqErr != nil {
			reqErrCh <- reqErr
			return
		}
		resp, doErr := client.Do(req)
		if resp != nil {
			if closeErr := resp.Body.Close(); closeErr != nil && doErr == nil {
				doErr = closeErr
			}
		}
		reqErrCh <- doErr
	}()

	<-entered
	require.NoError(t, cs.Close())
	require.Error(t, <-reqErrCh)
}
