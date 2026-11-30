package chaos

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func newLoopbackTestClient(t *testing.T, timeout time.Duration) *http.Client {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	c := srv.Client()
	c.Timeout = timeout
	return c
}

func TestCallbackServerFaultScripts(t *testing.T) {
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
			name:         "503_three_times_then_200",
			path:         "/cb/503",
			rule:         FaultRule{FailCount: 3, FailStatus: http.StatusServiceUnavailable},
			requests:     4,
			wantStatuses: []int{503, 503, 503, 200},
		},
		{
			name:           "429_with_retry_after_then_200",
			path:           "/cb/429",
			rule:           FaultRule{FailCount: 1, FailStatus: http.StatusTooManyRequests, RetryAfter: "2"},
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
			name:         "default_200_and_delay",
			path:         "/cb/delay",
			rule:         FaultRule{Delay: 5 * time.Millisecond, ResponseStatus: http.StatusAccepted},
			requests:     1,
			wantStatuses: []int{202},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			cs, err := NewCallbackServer(ctx)
			require.NoError(t, err)
			t.Cleanup(func() { _ = cs.Close() })

			cs.SetRule(tc.path, tc.rule)
			client := newLoopbackTestClient(t, 2*time.Second)

			gotStatuses := make([]int, 0, tc.requests)
			for i := range tc.requests {
				req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, cs.URL()+tc.path, bytes.NewBufferString(`{"delivery_id":"d1","trigger_kind":"schedule","trigger_id":"s1","occurrence_id":"occ1"}`))
				require.NoError(t, reqErr)
				req.Header.Set("Idempotency-Key", "idem-1")
				resp, doErr := client.Do(req)
				require.NoError(t, doErr)
				_ = resp.Body.Close()
				gotStatuses = append(gotStatuses, resp.StatusCode)
				if i == 0 && tc.wantRetryAfter != "" {
					require.Equal(t, tc.wantRetryAfter, resp.Header.Get("Retry-After"))
				}
			}
			require.Equal(t, tc.wantStatuses, gotStatuses)

			dels, err := cs.WaitForDeliveries(ctx, tc.path, tc.requests)
			require.NoError(t, err)
			require.Len(t, dels, tc.requests)
			require.Equal(t, "idem-1", dels[0].IdempotencyKey)
			require.Equal(t, "s1", dels[0].TriggerID)
		})
	}
}

func TestCallbackServerBarriersAndHang(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	cs, err := NewCallbackServer(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = cs.Close() })

	barrier := NewRouteBarrier()
	barrier.Release = make(chan struct{})
	cs.SetRule("/cb/barrier", FaultRule{Barrier: barrier})

	client := newLoopbackTestClient(t, 2*time.Second)
	errCh := make(chan error, 1)
	go func() {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, cs.URL()+"/cb/barrier", bytes.NewBufferString(`{"trigger_id":"b1"}`))
		if reqErr != nil {
			errCh <- reqErr
			return
		}
		resp, doErr := client.Do(req)
		if doErr != nil {
			errCh <- doErr
			return
		}
		_ = resp.Body.Close()
		errCh <- nil
	}()

	<-barrier.OnEntered
	close(barrier.Release)
	<-barrier.OnResponded
	require.NoError(t, <-errCh)

	cs.ClearRule("/cb/barrier")
	cs.SetRule("/cb/hang", FaultRule{Hang: true})

	hangCtx, hangCancel := context.WithTimeout(ctx, 30*time.Millisecond)
	defer hangCancel()
	req, err := http.NewRequestWithContext(hangCtx, http.MethodPost, cs.URL()+"/cb/hang", bytes.NewBufferString(`{}`))
	require.NoError(t, err)
	resp, err := client.Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	require.Error(t, err)
	require.True(t, errors.Is(err, context.DeadlineExceeded) || hangCtx.Err() != nil)

	// Method not allowed branch.
	getReq, err := http.NewRequestWithContext(ctx, http.MethodGet, cs.URL()+"/cb/any", http.NoBody)
	require.NoError(t, err)
	getResp, err := client.Do(getReq)
	require.NoError(t, err)
	_ = getResp.Body.Close()
	require.Equal(t, http.StatusMethodNotAllowed, getResp.StatusCode)
}

func TestDoJSONAndScenarioTimeouts(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	c9TimeoutSR := newTestSuiteRunner(t, newMockPulseState(t), nil, fastScale())

	badJSONSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, wErr := io.WriteString(w, `{bad-json`); wErr != nil {
			return
		}
	}))
	t.Cleanup(badJSONSrv.Close)
	var dst scheduleResp
	require.Error(t, c9TimeoutSR.doJSON(ctx, http.MethodGet, "http://\x7f", nil, &dst))
	require.Error(t, c9TimeoutSR.doJSON(ctx, http.MethodGet, "http://127.0.0.1:1", nil, &dst))
	require.Error(t, c9TimeoutSR.doJSON(ctx, http.MethodGet, badJSONSrv.URL, nil, &dst))
	require.Error(t, c9TimeoutSR.doJSON(ctx, http.MethodPost, badJSONSrv.URL, make(chan int), &dst))

	c8St := newMockPulseState(t)
	c8SchedHangSR := newTestSuiteRunner(t, c8St, c8St, fastScale())
	c8SchedHangSR.cb.SetRule("/c8/sched", FaultRule{Hang: true})
	c8Ctx, c8Cancel := context.WithTimeout(ctx, 45*time.Millisecond)
	_, _, err := c8SchedHangSR.runC8(c8Ctx)
	c8Cancel()
	require.Error(t, err)

	for _, tc := range []struct {
		skip    string
		wantErr string
	}{
		{"/c5/503", "wait 503 retries"},
		{"/c5/429", "wait 429 retry"},
	} {
		st := newMockPulseState(t)
		st.skipPath = tc.skip
		sr := newTestSuiteRunner(t, st, nil, fastScale())
		rCtx, rCancel := context.WithTimeout(ctx, 250*time.Millisecond)
		_, _, rErr := sr.runC5(rCtx)
		rCancel()
		require.ErrorContains(t, rErr, tc.wantErr)
	}

	c2PastSR := newTestSuiteRunner(t, newMockPulseState(t), nil, fastScale())
	c2Ctx, c2Cancel := context.WithTimeout(ctx, 40*time.Millisecond)
	_, _, err = c2PastSR.runC2(c2Ctx)
	c2Cancel()
	require.Error(t, err)

	c2HangSR := newTestSuiteRunner(t, newMockPulseState(t), nil, fastScale())
	c2HangSR.cb.SetRule("/c2/update", FaultRule{Hang: true})
	c2HCtx, c2HCancel := context.WithTimeout(ctx, 600*time.Millisecond)
	_, _, err = c2HangSR.runC2(c2HCtx)
	c2HCancel()
	require.ErrorContains(t, err, "wait updated schedule U")

	c2SkewScale := fastScale()
	c2SkewScale.DueSkewTolerance = 5 * time.Millisecond
	c2SkewSt := newMockPulseState(t)
	c2SkewSt.deliveryDelay = 30 * time.Millisecond
	c2SkewSR := newTestSuiteRunner(t, c2SkewSt, nil, c2SkewScale)
	_, _, err = c2SkewSR.runC2(ctx)
	require.ErrorContains(t, err, "due skew")

	c1SkewSt := newMockPulseState(t)
	c1SkewSt.deliveryDelay = 200 * time.Millisecond
	c1SkewSt.deliveryDelayPath = "/c1/recurring"
	c1SkewSR := newTestSuiteRunner(t, c1SkewSt, nil, fastScale())
	_, _, err = c1SkewSR.runC1(ctx)
	require.ErrorContains(t, err, "recurring due skew")

	c1HangSR := newTestSuiteRunner(t, newMockPulseState(t), nil, fastScale())
	c1HangSR.cb.SetRule("/c1/recurring", FaultRule{Hang: true})
	c1HCtx, c1HCancel := context.WithTimeout(ctx, 80*time.Millisecond)
	_, _, err = c1HangSR.runC1(c1HCtx)
	c1HCancel()
	require.ErrorContains(t, err, "wait recurring callback")

	c1DoneSt := newMockPulseState(t)
	c1DoneSt.forceStatus = statusCompleted
	_, _, err = newTestSuiteRunner(t, c1DoneSt, nil, fastScale()).runC1(ctx)
	require.ErrorContains(t, err, "recurring schedule did not stay active")

	c4BackoffSt := newMockPulseState(t)
	c4BackoffSt.skipPath = "/c4/backoff"
	c4BackoffHangSR := newTestSuiteRunner(t, c4BackoffSt, nil, fastScale())
	c4BCtx, c4BCancel := context.WithTimeout(ctx, 250*time.Millisecond)
	_, _, err = c4BackoffHangSR.runC4(c4BCtx)
	c4BCancel()
	require.ErrorContains(t, err, "503 backoff response")

	c4Fast2St := newMockPulseState(t)
	c4Fast2St.skipPath = "/c4/fast-backoff"
	c4Fast2SR := newTestSuiteRunner(t, c4Fast2St, nil, fastScale())
	c4F2Ctx, c4F2Cancel := context.WithTimeout(ctx, 350*time.Millisecond)
	_, _, err = c4Fast2SR.runC4(c4F2Ctx)
	c4F2Cancel()
	require.ErrorContains(t, err, "wait schedule B")

	_, err = NewH2CRoundRobinProxyOnAddr(ctx, "127.0.0.1:999999", []string{"http://127.0.0.1:8080"})
	require.Error(t, err)

	for _, failAt := range []int{6, 8} {
		sr := newTestSuiteRunner(t, newMockPulseState(t), &nthFailPublisher{failAt: failAt}, fastScale())
		_, _, c6Err := sr.runC6(ctx)
		require.Error(t, c6Err)
	}
}

func TestC8RemoteAdvertiseHost(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	c8RemoteSt := newMockPulseState(t)
	c8RemoteCtrl := &mockProcessController{
		state: c8RemoteSt,
		onStart: func(cfg ReplicaConfig) error {
			u, parseErr := url.Parse(cfg.RestateAdvertiseURL)
			if parseErr != nil {
				return parseErr
			}
			conn, dialErr := net.DialTimeout("tcp", u.Host, time.Second)
			if dialErr != nil {
				return dialErr
			}
			return conn.Close()
		},
	}
	c8RemoteSR, err := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath:    "/mock/pulse",
		AdvertiseHost: "127.0.0.2",
		Controller:    c8RemoteCtrl,
		Publisher:     c8RemoteSt,
		Scale:         fastScale(),
	})
	require.NoError(t, err)
	t.Cleanup(func() { closeQuietly(c8RemoteSR.cb) })
	_, _, err = c8RemoteSR.runC8(ctx)
	require.NoError(t, err)
	require.Len(t, c8RemoteCtrl.startedCfgs, 2)
	u0, err := url.Parse(c8RemoteCtrl.startedCfgs[0].RestateAdvertiseURL)
	require.NoError(t, err)
	u1, err := url.Parse(c8RemoteCtrl.startedCfgs[1].RestateAdvertiseURL)
	require.NoError(t, err)
	h0, p0, err := net.SplitHostPort(u0.Host)
	require.NoError(t, err)
	h1, p1, err := net.SplitHostPort(u1.Host)
	require.NoError(t, err)
	require.Equal(t, "127.0.0.2", h0)
	require.Equal(t, "127.0.0.2", h1)
	require.NotEmpty(t, p0)
	require.NotEqual(t, "0", p0)
	require.Equal(t, p0, p1)
}

func TestC3MidAndC5HangGuards(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	// C3 mid-kill must fail when pre-kill and post-kill attempts use different Idempotency-Keys.
	c3DupMid := newMockPulseState(t)
	c3DupMid.forceDupIdemPath = "/c3/mid"
	_, _, err := newTestSuiteRunner(t, c3DupMid, nil, fastScale()).runC3(ctx)
	require.ErrorContains(t, err, "mid-kill idempotency key")

	// C5(d) hang retry must fail when hung attempt and retry use different Idempotency-Keys.
	c5DupHang := newMockPulseState(t)
	c5DupHang.forceDupIdemPath = "/c5/hang"
	_, _, err = newTestSuiteRunner(t, c5DupHang, nil, fastScale()).runC5(ctx)
	require.ErrorContains(t, err, "hang retry idempotency key")

	// C5(d) hang retry must fail when retry arrives later than HangTimeoutMaxWait.
	slowHangScale := fastScale()
	slowHangScale.HangTimeoutMaxWait = 10 * time.Millisecond
	_, _, err = newTestSuiteRunner(t, newMockPulseState(t), nil, slowHangScale).runC5(ctx)
	require.ErrorContains(t, err, "hang retry gap")
}

func TestScenarioMismatches(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	c2Bad := newMockPulseState(t)
	c2Bad.forceBadJSON = true
	_, _, err := newTestSuiteRunner(t, c2Bad, nil, fastScale()).runC2(ctx)
	require.Error(t, err)

	c3Skip := newMockPulseState(t)
	c3Skip.skipPath = "/c3/post"
	c3Ctx, c3Cancel := context.WithTimeout(ctx, 180*time.Millisecond)
	_, _, err = newTestSuiteRunner(t, c3Skip, nil, fastScale()).runC3(c3Ctx)
	c3Cancel()
	require.Error(t, err)

	c3GetFail := newMockPulseState(t)
	c3GetFail.failEndpoint = "GET /v1/schedules/*"
	c3GFScale := fastScale()
	c3GFScale.ScenarioTimeout = 150 * time.Millisecond
	c3GFCtx, c3GFCancel := context.WithTimeout(ctx, 250*time.Millisecond)
	_, _, err = newTestSuiteRunner(t, c3GetFail, nil, c3GFScale).runC3(c3GFCtx)
	c3GFCancel()
	require.Error(t, err)

	sameEvt := newMockPulseState(t)
	sameEvt.forceSameEvtID = true
	sameEvtSR := newTestSuiteRunner(t, sameEvt, sameEvt, fastScale())
	_, _, err = sameEvtSR.runC6(ctx)
	require.Error(t, err)
	_, _, err = sameEvtSR.runC7(ctx)
	require.Error(t, err)

	c7SlowScale := fastScale()
	c7SlowScale.BurstDelay = 200 * time.Millisecond
	c7St := newMockPulseState(t)
	c7Ctx, c7Cancel := context.WithTimeout(ctx, 40*time.Millisecond)
	_, _, err = newTestSuiteRunner(t, c7St, c7St, c7SlowScale).runC7(c7Ctx)
	c7Cancel()
	require.Error(t, err)

	c8WatchSkip := newMockPulseState(t)
	c8WatchSkip.skipPath = "/c8/watch"
	c8Ctx, c8Cancel := context.WithTimeout(ctx, 80*time.Millisecond)
	_, _, err = newTestSuiteRunner(t, c8WatchSkip, c8WatchSkip, fastScale()).runC8(c8Ctx)
	c8Cancel()
	require.Error(t, err)

	// CallbackServer Release & Delay context cancellation.
	cs, csErr := NewCallbackServer(ctx)
	require.NoError(t, csErr)
	t.Cleanup(func() { closeQuietly(cs) })
	cs.SetRule("/rel-cancel", FaultRule{Barrier: &RouteBarrier{Release: make(chan struct{})}})
	cs.SetRule("/delay-cancel", FaultRule{Delay: 200 * time.Millisecond})
	c := newLoopbackTestClient(t, 20*time.Millisecond)
	for _, p := range []string{"/rel-cancel", "/delay-cancel"} {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, cs.URL()+p, bytes.NewBufferString(`{}`))
		require.NoError(t, reqErr)
		resp, doErr := c.Do(req)
		if resp != nil {
			_ = resp.Body.Close()
		}
		require.Error(t, doErr)
	}

	// OSProcessController Start error, WorkDir, and Stop on already-exited process.
	ctrl := &OSProcessController{}
	_, err = ctrl.Start(ctx, ReplicaConfig{BinaryPath: "/nonexistent/pulse-bin", WorkDir: t.TempDir()})
	require.Error(t, err)
	echoH, err := ctrl.Start(ctx, ReplicaConfig{BinaryPath: "/bin/echo", WorkDir: t.TempDir()})
	require.NoError(t, err)
	require.NoError(t, echoH.Wait())
	require.NoError(t, echoH.Stop(ctx))

	// newSuiteRunner auto-build path with CmdRunner + C6 /c6/persistent hang.
	builtWS := t.TempDir()
	builtSR, err := newSuiteRunner(ctx, SuiteConfig{
		WorkspaceDir: builtWS,
		CmdRunner:    mockCmdRunner{},
		Controller:   &mockProcessController{state: newMockPulseState(t)},
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	t.Cleanup(func() { closeQuietly(builtSR.cb) })
	require.Equal(t, filepath.Join(builtWS, "pulse-bin"), builtSR.binPath)

	c6PersSt := newMockPulseState(t)
	c6PersSR := newTestSuiteRunner(t, c6PersSt, c6PersSt, fastScale())
	c6PersSR.cb.SetRule("/c6/persistent", FaultRule{Hang: true})
	c6Ctx, c6Cancel := context.WithTimeout(ctx, 40*time.Millisecond)
	_, _, err = c6PersSR.runC6(c6Ctx)
	c6Cancel()
	require.Error(t, err)

	// C6 failAt=1 publish error, C2/C3/C8 2nd-schedule POST failure, C2 PatchEditDelay timeout, C3 mid-recovery & PostKillWait timeouts, C4 entry timeout.
	c6F1 := newMockPulseState(t)
	_, _, err = newTestSuiteRunner(t, c6F1, &nthFailPublisher{failAt: 1}, fastScale()).runC6(ctx)
	require.Error(t, err)

	for _, call := range []string{"c2", "c3", "c8"} {
		st := newMockPulseState(t)
		st.failEndpoint = "POST /v1/schedules"
		st.failAfterN = 1
		sr := newTestSuiteRunner(t, st, st, fastScale())
		switch call {
		case "c2":
			_, _, err = sr.runC2(ctx)
		case "c3":
			_, _, err = sr.runC3(ctx)
		case "c8":
			_, _, err = sr.runC8(ctx)
		}
		require.Error(t, err)
	}

	c2EditScale := fastScale()
	c2EditScale.PatchEditDelay = 200 * time.Millisecond
	c2ECtx, c2ECancel := context.WithTimeout(ctx, 30*time.Millisecond)
	_, _, err = newTestSuiteRunner(t, newMockPulseState(t), nil, c2EditScale).runC2(c2ECtx)
	c2ECancel()
	require.Error(t, err)

	c3MidSkip := newMockPulseState(t)
	c3MidSkip.skipPath = "/c3/mid"
	c3MCtx, c3MCancel := context.WithTimeout(ctx, 120*time.Millisecond)
	_, _, err = newTestSuiteRunner(t, c3MidSkip, nil, fastScale()).runC3(c3MCtx)
	c3MCancel()
	require.Error(t, err)

	c3PKScale := fastScale()
	c3PKScale.PostKillWait = 500 * time.Millisecond
	c3PKCtx, c3PKCancel := context.WithTimeout(ctx, 260*time.Millisecond)
	_, _, err = newTestSuiteRunner(t, newMockPulseState(t), nil, c3PKScale).runC3(c3PKCtx)
	c3PKCancel()
	require.Error(t, err)

	c4Skip := newMockPulseState(t)
	c4Skip.skipPath = "/c4/slow"
	c4Ctx, c4Cancel := context.WithTimeout(ctx, 40*time.Millisecond)
	_, _, err = newTestSuiteRunner(t, c4Skip, nil, fastScale()).runC4(c4Ctx)
	c4Cancel()
	require.Error(t, err)

	// newSuiteRunner defaults (Controller == nil, Publisher == nil with NATSURL).
}

func TestSuiteRunnerDefaultsAndHandles(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	defSR, err := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/mock/pulse",
		NATSURL:    "nats://127.0.0.1:1",
	})
	require.NoError(t, err)
	t.Cleanup(func() { closeQuietly(defSR.cb) })
	_, _, c6Err := defSR.runC6(ctx)
	require.ErrorContains(t, c6Err, "nats connect")

	// C4 fast hang timeout & C5 dup idem key on 503.
	c4FastHang := newTestSuiteRunner(t, newMockPulseState(t), nil, fastScale())
	c4FastHang.cb.SetRule("/c4/fast", FaultRule{Hang: true})
	c4FCtx, c4FCancel := context.WithTimeout(ctx, 80*time.Millisecond)
	_, _, err = c4FastHang.runC4(c4FCtx)
	c4FCancel()
	require.Error(t, err)

	c5Dup := newMockPulseState(t)
	c5Dup.forceDupIdem = true
	_, _, err = newTestSuiteRunner(t, c5Dup, nil, fastScale()).runC5(ctx)
	require.Error(t, err)

	// C5 429 dup idem key, C2 U fires at orig, C1 recurring error & callback timeout, C9 schedule create error.
	c5Dup429 := newMockPulseState(t)
	c5Dup429.forceDupIdemPath = "/c5/429"
	_, _, err = newTestSuiteRunner(t, c5Dup429, nil, fastScale()).runC5(ctx)
	require.Error(t, err)

	c2UFireScale := fastScale()
	c2UFireScale.PatchOrigDelay = 1 * time.Millisecond
	c2UFireScale.PatchEditDelay = 40 * time.Millisecond
	_, _, err = newTestSuiteRunner(t, newMockPulseState(t), nil, c2UFireScale).runC2(ctx)
	require.Error(t, err)

	c1RecurFail := newMockPulseState(t)
	c1RecurFail.failEndpoint = "POST /v1/schedules"
	c1RecurFail.failAfterN = 1
	_, _, err = newTestSuiteRunner(t, c1RecurFail, nil, fastScale()).runC1(ctx)
	require.Error(t, err)

	c1Skip := newMockPulseState(t)
	c1Skip.skipPath = "/c1/oneshot"
	c1Ctx, c1Cancel := context.WithTimeout(ctx, 40*time.Millisecond)
	_, _, err = newTestSuiteRunner(t, c1Skip, nil, fastScale()).runC1(c1Ctx)
	c1Cancel()
	require.Error(t, err)

	okAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, wErr := io.WriteString(w, `{"deployments":[{"id":"d1"}]}`); wErr != nil {
			return
		}
	}))
	t.Cleanup(okAdmin.Close)
	c9SchedFail := newMockPulseState(t)
	c9SchedFail.failEndpoint = "POST /v1/schedules"
	c9SF, c9Err := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath:              "/mock/pulse",
		RestateReplayAdminURL:   okAdmin.URL,
		RestateReplayIngressURL: okAdmin.URL,
		Controller:              &mockProcessController{state: c9SchedFail},
		CmdRunner:               mockCmdRunner{},
		Scale:                   fastScale(),
	})
	require.NoError(t, c9Err)
	t.Cleanup(func() { closeQuietly(c9SF.cb) })
	_, _, err = c9SF.runC9(ctx)
	require.Error(t, err)

	c9StartFail, c9SErr := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath:              "/mock/pulse",
		RestateReplayAdminURL:   okAdmin.URL,
		RestateReplayIngressURL: okAdmin.URL,
		Controller:              &mockProcessController{startErr: errors.New("start err")},
		CmdRunner:               mockCmdRunner{},
		Scale:                   fastScale(),
	})
	require.NoError(t, c9SErr)
	t.Cleanup(func() { closeQuietly(c9StartFail.cb) })
	_, _, err = c9StartFail.runC9(ctx)
	require.Error(t, err)

	for _, tc := range []struct {
		skip    string
		wantErr string
	}{
		{"/c5/hang", "wait hang recovery"},
		{"/c5/400", "wait 400 terminal"},
	} {
		st := newMockPulseState(t)
		st.skipPath = tc.skip
		sCtx, sCancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		_, _, sErr := newTestSuiteRunner(t, st, nil, fastScale()).runC5(sCtx)
		sCancel()
		require.ErrorContains(t, sErr, tc.wantErr)
	}

	c3MidHang := newMockPulseState(t)
	c3MidHang.skipPath = "/c3/mid"
	c3MidHang.skipOnRestart = true
	c3MHCtx, c3MHCancel := context.WithTimeout(t.Context(), 400*time.Millisecond)
	_, _, err = newTestSuiteRunner(t, c3MidHang, nil, fastScale()).runC3(c3MHCtx)
	c3MHCancel()
	require.ErrorContains(t, err, "wait mid-kill recovery")
}

type nthFailPublisher struct {
	failAt int
	calls  int
}

func (*nthFailPublisher) EnsureStream(_ context.Context) error { return nil }
func (p *nthFailPublisher) Publish(_ context.Context, _ string, _ []byte) error {
	p.calls++
	if p.calls >= p.failAt {
		return errors.New("nth publish failed")
	}
	return nil
}

type failingHealthController struct {
	state *mockPulseState
}

func (f failingHealthController) Start(ctx context.Context, cfg ReplicaConfig) (ProcessHandle, error) {
	return (&mockProcessController{state: f.state}).Start(ctx, cfg)
}

func (failingHealthController) WaitHealthy(_ context.Context, _ string) error {
	return errors.New("unhealthy")
}

type failingPublisher struct {
	ensureErr  error
	publishErr error
}

func (f failingPublisher) EnsureStream(_ context.Context) error { return f.ensureErr }
func (f failingPublisher) Publish(_ context.Context, _ string, _ []byte) error {
	return f.publishErr
}

func TestWaitForUniqueDeliveries(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	uniqCB, err := NewCallbackServer(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { closeQuietly(uniqCB) })
	client := newLoopbackTestClient(t, time.Second)
	for _, key := range []string{"k1", "k1", "k2"} {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, uniqCB.URL()+"/u", bytes.NewBufferString(`{}`))
		require.NoError(t, reqErr)
		req.Header.Set("Idempotency-Key", key)
		resp, doErr := client.Do(req)
		require.NoError(t, doErr)
		require.NoError(t, resp.Body.Close())
	}
	uDels, err := uniqCB.WaitForUniqueDeliveries(ctx, "/u", 2, 10*time.Millisecond)
	require.NoError(t, err)
	require.Len(t, uDels, 3)

	shortSettleCtx, shortSettleCancel := context.WithTimeout(ctx, 5*time.Millisecond)
	defer shortSettleCancel()
	_, err = uniqCB.WaitForUniqueDeliveries(shortSettleCtx, "/u", 2, 100*time.Millisecond)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	shortQuietCtx, shortQuietCancel := context.WithTimeout(ctx, 5*time.Millisecond)
	defer shortQuietCancel()
	_, err = uniqCB.WaitForDeliveriesQuiet(shortQuietCtx, "/u", 2, 100*time.Millisecond)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	// WaitForUniqueDeliveries times out when fewer than uniqueCount keys arrive.
	shortUniqCtx, shortUniqCancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer shortUniqCancel()
	partial, err := uniqCB.WaitForUniqueDeliveries(shortUniqCtx, "/u", 5, 10*time.Millisecond)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Len(t, partial, 3)

	c7FailSR := newTestSuiteRunner(t, newMockPulseState(t), &nthFailPublisher{failAt: 1}, fastScale())
	_, _, err = c7FailSR.runC7(ctx)
	require.ErrorContains(t, err, "nth publish failed")

	// C8 extra logical delivery (different key for same schedule) is rejected.
	c8ExtraSt := newMockPulseState(t)
	c8ExtraSt.forceDupIdem = true
	c8ExtraSR := newTestSuiteRunner(t, c8ExtraSt, c8ExtraSt, fastScale())
	c8ExtraSR.cb.SetRule("/c8/sched", FaultRule{FailCount: 1, FailStatus: http.StatusServiceUnavailable})
	_, _, err = c8ExtraSR.runC8(ctx)
	require.ErrorContains(t, err, "unique schedule keys")

	// C8 publish failure and C9 unreachable replay admin URL.
	c8PubFailSR := newTestSuiteRunner(t, newMockPulseState(t), &nthFailPublisher{failAt: 1}, fastScale())
	_, _, err = c8PubFailSR.runC8(ctx)
	require.ErrorContains(t, err, "nth publish failed")

	c9UnreachSR, err := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath:              "/mock/pulse",
		RestateReplayAdminURL:   "http://127.0.0.1:1",
		RestateReplayIngressURL: "http://127.0.0.1:1",
		Controller:              &mockProcessController{state: newMockPulseState(t)},
		CmdRunner:               mockCmdRunner{},
		Scale:                   fastScale(),
	})
	require.NoError(t, err)
	t.Cleanup(func() { closeQuietly(c9UnreachSR.cb) })
	_, _, err = c9UnreachSR.runC9(ctx)
	require.Error(t, err)

	_, err = c9UnreachSR.hasRestateDeployment(ctx, "http://\x7f")
	require.Error(t, err)
}

func TestChaosDeliveryValidators(t *testing.T) {
	t.Parallel()

	t.Run("assertNoOccurrenceRetries", func(t *testing.T) {
		t.Parallel()
		require.NoError(t, assertNoOccurrenceRetries([]Delivery{
			{OccurrenceID: "occ-1", IdempotencyKey: "k1"},
			{OccurrenceID: "occ-2", IdempotencyKey: "k2"},
		}))
		require.ErrorContains(t, assertNoOccurrenceRetries([]Delivery{
			{OccurrenceID: "occ-1", IdempotencyKey: "k1"},
			{OccurrenceID: "occ-1", IdempotencyKey: "k1"},
		}), "retried 2 times")
		require.ErrorContains(t, assertNoOccurrenceRetries([]Delivery{
			{IdempotencyKey: "k1"},
			{IdempotencyKey: "k1"},
		}), "retried 2 times")
	})

	t.Run("verifyC8Schedules", func(t *testing.T) {
		t.Parallel()
		expected := map[string]struct{}{"s1": {}, "s2": {}}
		require.NoError(t, verifyC8Schedules(expected, []Delivery{
			{TriggerID: "s1", IdempotencyKey: "k1"},
			{TriggerID: "s1", IdempotencyKey: "k1"},
			{TriggerID: "s2", IdempotencyKey: "k2"},
		}))
		require.ErrorContains(t, verifyC8Schedules(expected, []Delivery{
			{TriggerID: "s3", IdempotencyKey: "k3"},
		}), "unexpected schedule delivery")
		require.ErrorContains(t, verifyC8Schedules(expected, []Delivery{
			{TriggerID: "s1", IdempotencyKey: ""},
		}), "empty Idempotency-Key")
		require.ErrorContains(t, verifyC8Schedules(expected, []Delivery{
			{TriggerID: "s1", IdempotencyKey: "k1"},
			{TriggerID: "s1", IdempotencyKey: "k1-dup"},
			{TriggerID: "s2", IdempotencyKey: "k2"},
		}), "unique schedule keys")
		require.ErrorContains(t, verifyC8Schedules(expected, []Delivery{
			{TriggerID: "s1", IdempotencyKey: "k1"},
		}), "expected 2 created schedules delivered, got 1")
	})

	t.Run("assertSingleExpectedOccurrence", func(t *testing.T) {
		t.Parallel()
		expected := map[string]struct{}{"e1": {}, "e2": {}}
		require.Error(t, assertSingleExpectedOccurrence(expected, nil))
		require.NoError(t, assertSingleExpectedOccurrence(expected, []Delivery{
			{OccurrenceID: "e1", IdempotencyKey: "k1"},
			{OccurrenceID: "e1", IdempotencyKey: "k1"},
		}))
		require.ErrorContains(t, assertSingleExpectedOccurrence(expected, []Delivery{
			{OccurrenceID: "e9", IdempotencyKey: "k1"},
		}), "unexpected occurrence_id")
		require.ErrorContains(t, assertSingleExpectedOccurrence(expected, []Delivery{
			{OccurrenceID: "e1", IdempotencyKey: "k1"},
			{OccurrenceID: "e2", IdempotencyKey: "k1"},
		}), "occurrence_id mismatch")
	})
}

func TestScenarioDirectFailures(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	// Process Stop fallback to Kill on canceled context & invalid health URL.
	exe, err := os.Executable()
	require.NoError(t, err)
	ctrl := &OSProcessController{}
	badURLCtx, badURLCancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer badURLCancel()
	require.Error(t, ctrl.WaitHealthy(badURLCtx, "http://\x7f"))
	canceledCtx, cancelNow := context.WithCancel(ctx)
	cancelNow()

	h, err := ctrl.Start(ctx, ReplicaConfig{
		BinaryPath: exe,
		ExtraEnv:   []string{"PULSE_CHAOS_HELPER=1"},
	})
	require.NoError(t, err)
	require.NoError(t, h.Stop(canceledCtx))

	// C5 wrong status.
	c5WrongStatus := newMockPulseState(t)
	c5WrongStatus.forceStatus = statusCompleted
	c5WrongSR, err := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/mock/pulse",
		Controller: &mockProcessController{state: c5WrongStatus},
		Scale:      fastScale(),
	})
	require.NoError(t, err)
	_, _, err = c5WrongSR.runC5(ctx)
	require.ErrorContains(t, err, "recurring 400 schedule should stay active")
	closeQuietly(c5WrongSR.cb)

	// C3 timeout on OnEntered.
	c3TimeoutCtx, c3Cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer c3Cancel()
	c3NoDel := newMockPulseState(t)
	c3NoDel.noDeliveries = true
	c3SR, err := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/mock/pulse",
		Controller: &mockProcessController{state: c3NoDel},
		Scale:      fastScale(),
	})
	require.NoError(t, err)
	_, _, err = c3SR.runC3(c3TimeoutCtx)
	require.ErrorContains(t, err, "mid-callback entry")
	closeQuietly(c3SR.cb)

	// Direct C4, C5, C6, C8 error branches.
	for _, tc := range []struct {
		name    string
		ep      string
		after   int
		call    string
		wantErr string
	}{
		{"c4_schedB_err", "POST /v1/schedules", 1, "c4", "returned 500"},
		{"c4_getA_err", "GET /v1/schedules/*", 0, "c4", "GET A"},
		{"c4_delA_err", "DELETE /v1/schedules/*", 0, "c4", "DELETE A"},
		{"c5_sched400_err", "POST /v1/schedules", 3, "c5", "returned 500"},
		{"c5_get400_err", "GET /v1/schedules/*", 0, "c5", "get recurring 400 schedule"},
		{"c5_runs400_err", "GET /v1/schedules/*/runs", 0, "c5", "get runs"},
		{"c6_watch2_err", "POST /v1/watches", 1, "c6", "returned 500"},
		{"c8_watch_err", "POST /v1/watches", 0, "c8", "returned 500"},
	} {
		st := newMockPulseState(t)
		st.failEndpoint = tc.ep
		st.failAfterN = tc.after
		sr, srErr := newSuiteRunner(ctx, SuiteConfig{
			BinaryPath: "/mock/pulse",
			Controller: &mockProcessController{state: st},
			Publisher:  st,
			Scale:      fastScale(),
		})
		require.NoError(t, srErr)
		caseCtx, caseCancel := context.WithTimeout(ctx, 2*time.Second)
		switch tc.call {
		case "c4":
			_, _, err = sr.runC4(caseCtx)
		case "c5":
			_, _, err = sr.runC5(caseCtx)
		case "c6":
			_, _, err = sr.runC6(caseCtx)
		case "c8":
			_, _, err = sr.runC8(caseCtx)
		}
		caseCancel()
		require.ErrorContains(t, err, tc.wantErr, tc.name)
		closeQuietly(sr.cb)
	}
}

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

func TestHardenedProductionScarFailures(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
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
	require.Error(t, err)

	for _, after := range []int{1, 2} {
		st := newMockPulseState(t)
		st.failEndpoint = "PATCH /v1/schedules/*"
		st.failAfterN = after
		_, _, pErr := newTestSuiteRunner(t, st, nil, fastScale()).runC2(ctx)
		require.Error(t, pErr)
	}

	// C2: resumed schedule P timeout and bad payload.
	c2PauseHangSR := newTestSuiteRunner(t, newMockPulseState(t), nil, fastScale())
	c2PauseHangSR.cb.SetRule("/c2/pause", FaultRule{Hang: true})
	c2HCtx, c2HCancel := context.WithTimeout(ctx, 500*time.Millisecond)
	_, _, err = c2PauseHangSR.runC2(c2HCtx)
	c2HCancel()
	require.ErrorContains(t, err, "wait resumed schedule P")

	c2PauseBad := newMockPulseState(t)
	c2PauseBad.forceBadPayload = true
	_, _, err = newTestSuiteRunner(t, c2PauseBad, nil, fastScale()).runC2(ctx)
	require.ErrorContains(t, err, "expected resumed schedule P payload v=2")

	// C3: downtime schedule create failure, recovery timeout, run history failure, and 4th replica restart failure.
	c3CreateDown := newMockPulseState(t)
	c3CreateDown.failEndpoint = "POST /v1/schedules"
	c3CreateDown.failAfterN = 2
	_, _, err = newTestSuiteRunner(t, c3CreateDown, nil, fastScale()).runC3(ctx)
	require.ErrorContains(t, err, "create downtime schedule")

	c3DownSkip := newMockPulseState(t)
	c3DownSkip.skipPath = "/c3/downtime"
	c3DCtx, c3DCancel := context.WithTimeout(ctx, 450*time.Millisecond)
	_, _, err = newTestSuiteRunner(t, c3DownSkip, nil, fastScale()).runC3(c3DCtx)
	c3DCancel()
	require.ErrorContains(t, err, "wait downtime recovery")

	c3DownNoComp := newMockPulseState(t)
	c3DownNoComp.failEndpoint = "GET /v1/schedules/*"
	c3DownNoComp.failAfterN = 2
	c3CCtx, c3CCancel := context.WithTimeout(ctx, 450*time.Millisecond)
	_, _, err = newTestSuiteRunner(t, c3DownNoComp, nil, fastScale()).runC3(c3CCtx)
	c3CCancel()
	require.ErrorContains(t, err, "downtime schedule completion")

	c3DownNoRuns := newMockPulseState(t)
	c3DownNoRuns.failEndpoint = "GET /v1/schedules/*/runs"
	c3DownNoRuns.failAfterN = 1
	c3RCtx, c3RCancel := context.WithTimeout(ctx, 450*time.Millisecond)
	_, _, err = newTestSuiteRunner(t, c3DownNoRuns, nil, fastScale()).runC3(c3RCtx)
	c3RCancel()
	require.ErrorContains(t, err, "downtime run history")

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

	// C5: restart after 503 mid-backoff kill fails and post-restart schedule create failures.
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
	c5PKScale.PostKillWait = 500 * time.Millisecond
	c5PKCtx, c5PKCancel := context.WithTimeout(ctx, 250*time.Millisecond)
	_, _, err = newTestSuiteRunner(t, newMockPulseState(t), nil, c5PKScale).runC5(c5PKCtx)
	c5PKCancel()
	require.Error(t, err)

	for _, after := range []int{1, 3} {
		st := newMockPulseState(t)
		st.failEndpoint = "POST /v1/schedules"
		st.failAfterN = after
		_, _, c5Err := newTestSuiteRunner(t, st, nil, fastScale()).runC5(ctx)
		require.Error(t, c5Err)
	}

	// C6: expired watch delivers, cancelled watch delivers post-delete, DELETE /v1/watches/* fails, POST /v1/watches fails on 3rd/4th watch.
	c6ExpSt := newMockPulseState(t)
	c6ExpSt.ignoreWatchExpiry = true
	_, _, err = newTestSuiteRunner(t, c6ExpSt, c6ExpSt, fastScale()).runC6(ctx)
	require.ErrorContains(t, err, "expired watch delivered")

	c6DelIgnSt := newMockPulseState(t)
	c6DelIgnSt.ignoreWatchDelete = true
	_, _, err = newTestSuiteRunner(t, c6DelIgnSt, c6DelIgnSt, fastScale()).runC6(ctx)
	require.ErrorContains(t, err, "cancelled watch delivered post-delete event")

	c6DelFailSt := newMockPulseState(t)
	c6DelFailSt.failEndpoint = "DELETE /v1/watches/*"
	_, _, err = newTestSuiteRunner(t, c6DelFailSt, c6DelFailSt, fastScale()).runC6(ctx)
	require.ErrorContains(t, err, "delete watch")

	for _, after := range []int{2, 3} {
		st := newMockPulseState(t)
		st.failEndpoint = "POST /v1/watches"
		st.failAfterN = after
		_, _, wErr := newTestSuiteRunner(t, st, st, fastScale()).runC6(ctx)
		require.Error(t, wErr)
	}

	c6CancelSkip := newMockPulseState(t)
	c6CancelSkip.skipPath = "/c6/cancelled"
	c6CCtx, c6CCancel := context.WithTimeout(ctx, 400*time.Millisecond)
	_, _, err = newTestSuiteRunner(t, c6CancelSkip, c6CancelSkip, fastScale()).runC6(c6CCtx)
	c6CCancel()
	require.ErrorContains(t, err, "cancelled watch entry")
}
