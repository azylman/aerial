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

	pkg, err := resolveMainPackage(ctx, mockCmdRunner{listOut: "store example.com/pulse/store\nmain example.com/pulse/cmd/pulse\n"}, "/ws")
	require.NoError(t, err)
	require.Equal(t, "example.com/pulse/cmd/pulse", pkg)

	_, err = resolveMainPackage(ctx, mockCmdRunner{listOut: "store example.com/pulse/store\n"}, "/ws")
	require.ErrorContains(t, err, "no main package")

	_, err = resolveMainPackage(ctx, mockCmdRunner{listOut: "main example.com/a\nmain example.com/b\n"}, "/ws")
	require.ErrorContains(t, err, "multiple main packages")

	pkg, err = resolveMainPackage(ctx, mockCmdRunner{listOut: "main example.com/pulse\nmain example.com/pulse/cmd/pulse\n"}, "/ws")
	require.NoError(t, err)
	require.Equal(t, "example.com/pulse/cmd/pulse", pkg)

	_, err = resolveMainPackage(ctx, mockCmdRunner{listOut: "main example.com/pulse/cmd/a\nmain example.com/pulse/cmd/b\n"}, "/ws")
	require.ErrorContains(t, err, "multiple main packages")

	_, err = resolveMainPackage(ctx, mockCmdRunner{listErr: errors.New("go list failed")}, "/ws")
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
	require.True(t, filepath.IsAbs(relSR.binPath))
	require.True(t, filepath.IsAbs(relSR.cfg.WorkspaceDir))
	require.Len(t, recordedCalls, 1)
	require.Equal(t, []string{"go", "build", "-o", relSR.binPath, "./cmd/pulse"}, recordedCalls[0])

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
