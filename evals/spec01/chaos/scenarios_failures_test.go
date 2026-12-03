package chaos

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestResolveMainPackageRelativeWorkspaceAndPolling(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	pkgs, err := resolveMainPackages(ctx, mockCmdRunner{listOut: "store example.com/pulse/store\nmain example.com/pulse/cmd/pulse\n"}, "/ws")
	require.NoError(t, err)
	require.Equal(t, []string{"example.com/pulse/cmd/pulse"}, pkgs)

	_, err = resolveMainPackages(ctx, mockCmdRunner{listOut: "store example.com/pulse/store\n"}, "/ws")
	require.ErrorContains(t, err, "no main package")

	_, err = resolveMainPackages(ctx, mockCmdRunner{listOut: "main example.com/a\nmain example.com/b\n"}, "/ws")
	require.ErrorContains(t, err, "multiple main packages")

	pkgs, err = resolveMainPackages(ctx, mockCmdRunner{listOut: "main example.com/pulse\nmain example.com/pulse/cmd/pulse\n"}, "/ws")
	require.NoError(t, err)
	require.Equal(t, []string{"example.com/pulse/cmd/pulse"}, pkgs)

	pkgs, err = resolveMainPackages(ctx, mockCmdRunner{listOut: "main example.com/pulse/cmd/b\nmain example.com/pulse/cmd/a\n"}, "/ws")
	require.NoError(t, err)
	require.Equal(t, []string{"example.com/pulse/cmd/a", "example.com/pulse/cmd/b"}, pkgs)

	_, err = resolveMainPackages(ctx, mockCmdRunner{listErr: errors.New("go list failed")}, "/ws")
	require.ErrorContains(t, err, "list packages")

	// Relative WorkspaceDir resolves to an absolute binPath and skips discovery when PackagePath is set.
	var recordedCalls [][]string
	relSR, err := newSuiteRunner(ctx, SuiteConfig{
		WorkspaceDir: ".",
		PackagePath:  "./cmd/pulse",
		CmdRunner:    mockCmdRunner{listErr: errors.New("discovery should be skipped"), calls: &recordedCalls},
	})
	require.NoError(t, err)
	t.Cleanup(func() { closeQuietly(relSR.cb) })
	require.Len(t, relSR.binPaths, 1)
	require.True(t, filepath.IsAbs(relSR.binPaths[0]))
	require.True(t, filepath.IsAbs(relSR.cfg.WorkspaceDir))
	require.Len(t, recordedCalls, 1)
	require.Equal(t, []string{"go", "build", "-o", relSR.binPaths[0], "./cmd/pulse"}, recordedCalls[0])

	_, err = newSuiteRunner(ctx, SuiteConfig{
		WorkspaceDir: t.TempDir(),
		CmdRunner:    mockCmdRunner{listErr: errors.New("list fail")},
	})
	require.ErrorContains(t, err, "list packages")

	// assertRunsPresent polls until the expected run status appears.
	var calls int
	var mu sync.Mutex
	pollSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		calls++
		cur := calls
		mu.Unlock()
		if cur < 2 {
			_, _ = io.WriteString(w, `[]`)
			return
		}
		_, _ = io.WriteString(w, `[{"run_id":"r1","schedule_id":"s1","status":"failed"}]`)
	}))
	t.Cleanup(pollSrv.Close)

	pollSR := newTestSuiteRunner(t, newMockPulseState(t), nil, fastScale())
	count, err := pollSR.assertRunsPresent(ctx, pollSrv.URL, "s1", statusFailed)
	require.NoError(t, err)
	require.Equal(t, 1, count)

	neverSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `[]`)
	}))
	t.Cleanup(neverSrv.Close)
	shortPollCtx, shortPollCancel := context.WithTimeout(ctx, 80*time.Millisecond)
	defer shortPollCancel()
	_, err = pollSR.assertRunsPresent(shortPollCtx, neverSrv.URL, "s1", statusFailed)
	require.Error(t, err)

	dupWatch := newMockPulseState(t)
	dupWatch.forceDupWatch = true
	dupWatchSR := newTestSuiteRunner(t, dupWatch, dupWatch, fastScale())
	_, _, err = dupWatchSR.runC6(ctx)
	require.ErrorContains(t, err, "one_shot watch delivery")
	_, _, err = dupWatchSR.runC8(ctx)
	require.ErrorContains(t, err, "unexpected watch event delivery")
}

func TestC9ProcessSeparationAndMultiBinary(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	depReplay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"deployments":[{"id":"d1"}]}`)
	}))
	t.Cleanup(depReplay.Close)

	state := newMockPulseState(t)
	wsDir := t.TempDir()

	// Single binary built from workspace must fail process separation gate.
	srSingle, err := newSuiteRunner(ctx, SuiteConfig{
		WorkspaceDir:            wsDir,
		RestateReplayAdminURL:   depReplay.URL,
		RestateReplayIngressURL: depReplay.URL,
		Controller:              &mockProcessController{state: state},
		HTTPClient:              newLoopbackTestClient(t, time.Second),
		CmdRunner:               mockCmdRunner{listOut: "main example.com/pulse/cmd/pulse\n"},
		Scale:                   fastScale(),
	})
	require.NoError(t, err)
	t.Cleanup(func() { closeQuietly(srSingle.cb) })
	require.Len(t, srSingle.binPaths, 1)
	_, _, err = srSingle.runC9(ctx)
	require.ErrorContains(t, err, "process separation required")

	// Multi-binary workspace passes separation gate and always-replay.
	srMulti, err := newSuiteRunner(ctx, SuiteConfig{
		WorkspaceDir:            wsDir,
		RestateReplayAdminURL:   depReplay.URL,
		RestateReplayIngressURL: depReplay.URL,
		Controller:              &mockProcessController{state: state},
		HTTPClient:              newLoopbackTestClient(t, time.Second),
		CmdRunner:               mockCmdRunner{listOut: "main example.com/pulse/cmd/api\nmain example.com/pulse/cmd/worker\n"},
		Scale:                   fastScale(),
	})
	require.NoError(t, err)
	t.Cleanup(func() { closeQuietly(srMulti.cb) })
	require.Len(t, srMulti.binPaths, 2)
	msg, _, err := srMulti.runC9(ctx)
	require.NoError(t, err)
	require.Contains(t, msg, "always-replay passed")

	// Explicit -package override bypasses the workspace process-separation gate.
	srPkg, err := newSuiteRunner(ctx, SuiteConfig{
		WorkspaceDir:            wsDir,
		PackagePath:             "./cmd/pulse",
		RestateReplayAdminURL:   depReplay.URL,
		RestateReplayIngressURL: depReplay.URL,
		Controller:              &mockProcessController{state: state},
		HTTPClient:              newLoopbackTestClient(t, time.Second),
		CmdRunner:               mockCmdRunner{},
		Scale:                   fastScale(),
	})
	require.NoError(t, err)
	t.Cleanup(func() { closeQuietly(srPkg.cb) })
	require.Len(t, srPkg.binPaths, 1)
	msg, _, err = srPkg.runC9(ctx)
	require.NoError(t, err)
	require.Contains(t, msg, "always-replay passed")

	// Duplicate cmd/* basenames get suffixed; multi-binary build failure returns error.
	dupBins, err := resolveAndBuildBinaries(ctx, SuiteConfig{
		WorkspaceDir: wsDir,
		CmdRunner:    mockCmdRunner{listOut: "main example.com/a/cmd/srv\nmain example.com/b/cmd/srv\n"},
	})
	require.NoError(t, err)
	require.Len(t, dupBins, 2)
	require.Contains(t, dupBins[1], "pulse-bin-srv-2")

	_, err = resolveAndBuildBinaries(ctx, SuiteConfig{
		WorkspaceDir: wsDir,
		CmdRunner:    mockCmdRunner{listOut: "main example.com/pulse/cmd/api\nmain example.com/pulse/cmd/worker\n", err: errors.New("compile fail")},
	})
	require.ErrorContains(t, err, "build pulse binary")

	// Multi-binary OSProcessController Wait error, Exited channel, and stagger cancellation.
	ctrl := &OSProcessController{LaunchStagger: 10 * time.Millisecond}
	falseH, err := ctrl.Start(ctx, ReplicaConfig{BinaryPaths: []string{"/bin/false"}, WorkDir: wsDir})
	require.NoError(t, err)
	require.Error(t, falseH.Wait())
	en, ok := falseH.(interface{ Exited() <-chan struct{} })
	require.True(t, ok)
	select {
	case <-en.Exited():
	case <-ctx.Done():
		t.Fatal("timed out waiting for Exited channel to close")
	}

	_, err = ctrl.Start(ctx, ReplicaConfig{
		BinaryPaths: []string{"/bin/true", "/nonexistent/bin"},
		WorkDir:     wsDir,
	})
	require.ErrorContains(t, err, "start /nonexistent/bin")

	cancelCtx, cancelStart := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancelStart()
	_, err = (&OSProcessController{LaunchStagger: 5 * time.Second}).Start(cancelCtx, ReplicaConfig{
		BinaryPaths: []string{"/bin/true", "/bin/true"},
		WorkDir:     wsDir,
	})
	require.ErrorContains(t, err, "stagger before")
	require.ErrorIs(t, err, context.DeadlineExceeded)

	// Early-exit detection in startReplicaWithConfig fails with replica logs.
	exitedCh := make(chan struct{})
	close(exitedCh)
	srExited, err := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/mock/pulse",
		Controller: &exitedProcessController{exitedCh: exitedCh},
		Scale:      fastScale(),
	})
	require.NoError(t, err)
	t.Cleanup(func() { closeQuietly(srExited.cb) })
	_, err = srExited.startReplica(ctx, "", "")
	require.ErrorContains(t, err, "replica process exited during startup")
	require.ErrorContains(t, err, "worker crashed")
}

type exitedProcessController struct {
	exitedCh chan struct{}
}

func (c *exitedProcessController) Start(_ context.Context, _ ReplicaConfig) (ProcessHandle, error) {
	return &exitedProcessHandle{exitedCh: c.exitedCh}, nil
}

func (*exitedProcessController) WaitHealthy(_ context.Context, _ string) error {
	return nil
}

type exitedProcessHandle struct {
	exitedCh chan struct{}
}

func (*exitedProcessHandle) PID() int                   { return 1 }
func (*exitedProcessHandle) Kill() error                { return nil }
func (*exitedProcessHandle) Stop(context.Context) error { return nil }
func (*exitedProcessHandle) Wait() error                { return nil }
func (*exitedProcessHandle) Logs() string               { return "worker crashed" }
func (h *exitedProcessHandle) Exited() <-chan struct{}  { return h.exitedCh }

func TestHardenedC2C3ScarFailures(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	// C2: paused schedule P fires at original due time.
	c2IgnorePause := newMockPulseState(t)
	c2IgnorePause.ignorePause = true
	_, _, err := newTestSuiteRunner(t, c2IgnorePause, nil, fastScale()).runC2(ctx)
	require.ErrorContains(t, err, "paused schedule P fired")

	// C2: schedule P create failure, pause PATCH failure, and resume PATCH failure.
	c2CreateP := newMockPulseState(t)
	c2CreateP.failEndpoint = "POST /v1/schedules"
	c2CreateP.failAfterN = 2
	_, _, err = newTestSuiteRunner(t, c2CreateP, nil, fastScale()).runC2(ctx)
	require.ErrorContains(t, err, "POST ")
	require.ErrorContains(t, err, "/v1/schedules returned 500")

	for _, tc := range []struct {
		after   int
		wantErr string
	}{
		{after: 1, wantErr: "pause schedule P"},
		{after: 2, wantErr: "resume schedule P"},
	} {
		st := newMockPulseState(t)
		st.failEndpoint = "PATCH /v1/schedules/*"
		st.failAfterN = tc.after
		_, _, pErr := newTestSuiteRunner(t, st, nil, fastScale()).runC2(ctx)
		require.ErrorContains(t, pErr, tc.wantErr)
	}

	// C2: resumed schedule P timeout and bad payload.
	c2PauseHangSR := newTestSuiteRunner(t, newMockPulseState(t), nil, fastScale())
	c2PauseHangSR.cb.SetRule("/c2/pause", FaultRule{Hang: true})
	c2HCtx, c2HCancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	_, _, err = c2PauseHangSR.runC2(c2HCtx)
	c2HCancel()
	require.ErrorContains(t, err, "wait resumed schedule P")

	c2PauseBad := newMockPulseState(t)
	c2PauseBad.forceBadPayload = true
	_, _, err = newTestSuiteRunner(t, c2PauseBad, nil, fastScale()).runC2(ctx)
	require.ErrorContains(t, err, "expected resumed schedule P payload v=2")

	// C3: downtime schedule create failure, recovery timeout, completion failure, run history failure, and 4th replica restart failure.
	c3CreateDown := newMockPulseState(t)
	c3CreateDown.failEndpoint = "POST /v1/schedules"
	c3CreateDown.failAfterN = 2
	_, _, err = newTestSuiteRunner(t, c3CreateDown, nil, fastScale()).runC3(ctx)
	require.ErrorContains(t, err, "create downtime schedule")

	c3DownSkip := newMockPulseState(t)
	c3DownSkip.skipPath = "/c3/downtime"
	c3DCtx, c3DCancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	_, _, err = newTestSuiteRunner(t, c3DownSkip, nil, fastScale()).runC3(c3DCtx)
	c3DCancel()
	require.ErrorContains(t, err, "wait downtime recovery")

	c3DownNoComp := newMockPulseState(t)
	c3DownNoComp.failEndpoint = "GET /v1/schedules/*"
	c3DownNoComp.failSchedulePath = "/c3/downtime"
	c3CCtx, c3CCancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	_, _, err = newTestSuiteRunner(t, c3DownNoComp, nil, fastScale()).runC3(c3CCtx)
	c3CCancel()
	require.ErrorContains(t, err, "downtime schedule completion")

	c3DownNoRuns := newMockPulseState(t)
	c3DownNoRuns.failEndpoint = "GET /v1/schedules/*/runs"
	c3DownNoRuns.failSchedulePath = "/c3/downtime"
	c3RCtx, c3RCancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	_, _, err = newTestSuiteRunner(t, c3DownNoRuns, nil, fastScale()).runC3(c3RCtx)
	c3RCancel()
	require.ErrorContains(t, err, "downtime run history")

	c3DownWaitScale := fastScale()
	c3DownWaitScale.DowntimeGrace = 2 * time.Second
	c3WaitCtrl := &mockProcessController{state: newMockPulseState(t)}
	c3WaitSR, err := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/mock/pulse",
		Controller: c3WaitCtrl,
		Scale:      c3DownWaitScale,
	})
	require.NoError(t, err)
	t.Cleanup(func() { closeQuietly(c3WaitSR.cb) })
	c3WCtx, c3WCancel := context.WithTimeout(ctx, 1*time.Second)
	_, _, err = c3WaitSR.runC3(c3WCtx)
	c3WCancel()
	require.Equal(t, context.DeadlineExceeded, err)
	c3WaitCtrl.mu.Lock()
	require.Equal(t, 3, c3WaitCtrl.startCalls)
	c3WaitCtrl.mu.Unlock()

	c3Restart4St := newMockPulseState(t)
	c3Restart4SR, err := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/mock/pulse",
		Controller: &mockProcessController{state: c3Restart4St, failStartOnCall: 4},
		Scale:      fastScale(),
	})
	require.NoError(t, err)
	t.Cleanup(func() { closeQuietly(c3Restart4SR.cb) })
	_, _, err = c3Restart4SR.runC3(ctx)
	require.ErrorContains(t, err, "restart after downtime kill")
}

func TestHardenedC5C6ScarFailures(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()

	// C5: restart after 503 mid-backoff kill fails, PostKillWait timeout, and post-restart schedule create failures.
	c5RestartSt := newMockPulseState(t)
	c5RestartSR, err := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/mock/pulse",
		Controller: &mockProcessController{state: c5RestartSt, failStartOnCall: 2},
		Scale:      fastScale(),
	})
	require.NoError(t, err)
	t.Cleanup(func() { closeQuietly(c5RestartSR.cb) })
	_, _, err = c5RestartSR.runC5(ctx)
	require.ErrorContains(t, err, "restart after 503 mid-backoff kill")

	c5PKScale := fastScale()
	c5PKScale.PostKillWait = 2 * time.Second
	c5PKCtrl := &mockProcessController{state: newMockPulseState(t)}
	c5PKSR, err := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/mock/pulse",
		Controller: c5PKCtrl,
		Scale:      c5PKScale,
	})
	require.NoError(t, err)
	t.Cleanup(func() { closeQuietly(c5PKSR.cb) })
	c5PKCtx, c5PKCancel := context.WithTimeout(ctx, 500*time.Millisecond)
	_, _, err = c5PKSR.runC5(c5PKCtx)
	c5PKCancel()
	require.Equal(t, context.DeadlineExceeded, err)
	c5PKCtrl.mu.Lock()
	require.Equal(t, 1, c5PKCtrl.startCalls)
	c5PKCtrl.mu.Unlock()

	c5Create429St := newMockPulseState(t)
	c5Create429St.failEndpoint = "POST /v1/schedules"
	c5Create429St.failAfterN = 1
	_, _, err = newTestSuiteRunner(t, c5Create429St, nil, fastScale()).runC5(ctx)
	require.ErrorContains(t, err, "POST ")
	require.ErrorContains(t, err, "/v1/schedules returned 500")

	// C6: expired watch delivers, cancelled watch delivers post-delete, DELETE /v1/watches/* fails, POST /v1/watches fails on 3rd/4th watch.
	c6ExpSt := newMockPulseState(t)
	c6ExpSt.ignoreWatchExpiry = true
	_, _, err = newTestSuiteRunner(t, c6ExpSt, c6ExpSt, fastScale()).runC6(ctx)
	require.ErrorContains(t, err, "expired watch delivered")

	c6DelIgnSt := newMockPulseState(t)
	c6DelIgnSt.ignoreWatchDelete = true
	_, _, err = newTestSuiteRunner(t, c6DelIgnSt, c6DelIgnSt, fastScale()).runC6(ctx)
	require.ErrorContains(t, err, "cancelled watch attempted post-delete event")

	c6DelFailSt := newMockPulseState(t)
	c6DelFailSt.failEndpoint = "DELETE /v1/watches/*"
	_, _, err = newTestSuiteRunner(t, c6DelFailSt, c6DelFailSt, fastScale()).runC6(ctx)
	require.ErrorContains(t, err, "delete watch")

	for _, tc := range []struct {
		after      int
		wantErr    string
		notWantErr string
	}{
		{after: 2, wantErr: "/v1/watches returned 500", notWantErr: "create cancellable watch"},
		{after: 3, wantErr: "create cancellable watch"},
	} {
		st := newMockPulseState(t)
		st.failEndpoint = "POST /v1/watches"
		st.failAfterN = tc.after
		_, _, wErr := newTestSuiteRunner(t, st, st, fastScale()).runC6(ctx)
		require.ErrorContains(t, wErr, "POST ")
		require.ErrorContains(t, wErr, tc.wantErr)
		if tc.notWantErr != "" {
			require.NotContains(t, wErr.Error(), tc.notWantErr)
		}
	}

	c6CancelSkip := newMockPulseState(t)
	c6CancelSkip.skipPath = "/c6/cancelled"
	c6CCtx, c6CCancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	_, _, err = newTestSuiteRunner(t, c6CancelSkip, c6CancelSkip, fastScale()).runC6(c6CCtx)
	c6CCancel()
	require.ErrorContains(t, err, "cancelled watch entry")

	c6ExpCancelScale := fastScale()
	c6ExpCancelScale.WatchExpiryDelay = 3 * time.Second
	c6ExpPub := newMockPulseState(t)
	c6ExpR := newTestSuiteRunner(t, newMockPulseState(t), c6ExpPub, c6ExpCancelScale)
	c6ECtx, c6ECancel := context.WithTimeout(ctx, 1*time.Second)
	_, _, err = c6ExpR.runC6(c6ECtx)
	c6ECancel()
	require.Equal(t, context.DeadlineExceeded, err)
	c6ExpPub.mu.Lock()
	require.Empty(t, c6ExpPub.pendingEvts)
	c6ExpPub.mu.Unlock()
}
