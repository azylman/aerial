package chaos

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestR6_FailsOnIdempotencyKeyDrift(t *testing.T) {
	t.Parallel()
	cluster := newFakeCrucibleCluster()
	cluster.driftIdempotencyKey = true

	sr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: cluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    cluster,
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(sr.cb)

	// Verify R6 catches Idempotency-Key drift across replica restarts.
	_, _, err = sr.runR6(t.Context())
	require.Error(t, err)
	require.Contains(t, err.Error(), "Idempotency-Key mismatch")
}

func TestR6_FailsWhenCrashRecoveryExceedsSLA(t *testing.T) {
	t.Parallel()
	cluster := newFakeCrucibleCluster()
	cluster.redispatchDelay = 120 * time.Millisecond

	scale := fastScale()
	scale.CrashRecoveryMaxWait = 60 * time.Millisecond
	sr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: cluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    cluster,
		Scale:        scale,
	})
	require.NoError(t, err)
	defer closeQuietly(sr.cb)

	_, _, err = sr.runR6(t.Context())
	require.Error(t, err)
	require.Contains(t, err.Error(), "wait /r6/mid-a dispatch")
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestStartTwoReplicasBehindProxy_StartErrors(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	cluster := newFakeCrucibleCluster()
	sr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		CmdRunner:  &fakeCmdRunner{},
		Publisher:  cluster,
		Scale:      fastScale(),
		StartProcess: func(ctx context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			if calls.Add(1) == 2 {
				return nil, errors.New("replica 2 boom")
			}
			return cluster.startReplica(ctx, cfg)
		},
	})
	require.NoError(t, err)
	defer closeQuietly(sr.cb)

	_, _, _, err = sr.startTwoReplicasBehindProxy(t.Context())
	require.Error(t, err)
	require.Contains(t, err.Error(), "replica 2 boom")
}

func TestR4_InitialDispatchWaitTimeout(t *testing.T) {
	t.Parallel()
	cluster := newFakeCrucibleCluster()
	sr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: cluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    cluster,
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(sr.cb)

	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	sr.cb.SetRule("/r4/a", FaultRule{HangCount: 5})
	_, _, err = sr.runR4(ctx)
	require.ErrorContains(t, err, "/r4/a")
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestR5_StopErrorFails(t *testing.T) {
	t.Parallel()
	cluster := newFakeCrucibleCluster()
	var calls atomic.Int32
	sr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		CmdRunner:  &fakeCmdRunner{},
		Publisher:  cluster,
		Scale:      fastScale(),
		StartProcess: func(ctx context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			h, startErr := cluster.startReplica(ctx, cfg)
			if startErr != nil {
				return nil, startErr
			}
			if calls.Add(1) == 1 {
				return &stopErrHandle{ProcessHandle: h}, nil
			}
			return h, nil
		},
	})
	require.NoError(t, err)
	defer closeQuietly(sr.cb)

	_, _, err = sr.runR5(t.Context())
	require.Error(t, err)
	require.Contains(t, err.Error(), "graceful SIGTERM drain")

	// Also verify R5 catches a hanging drain where Stop returns nil after stopCtx expires.
	hangCluster := newFakeCrucibleCluster()
	var hangCalls atomic.Int32
	hangScale := fastScale()
	hangScale.DrainTimeout = 30 * time.Millisecond
	srHang, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		CmdRunner:  &fakeCmdRunner{},
		Publisher:  hangCluster,
		Scale:      hangScale,
		StartProcess: func(ctx context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			h, startErr := hangCluster.startReplica(ctx, cfg)
			if startErr != nil {
				return nil, startErr
			}
			if hangCalls.Add(1) == 1 {
				return &stopHangHandle{ProcessHandle: h}, nil
			}
			return h, nil
		},
	})
	require.NoError(t, err)
	defer closeQuietly(srHang.cb)
	_, _, err = srHang.runR5(t.Context())
	require.Error(t, err)
	require.Contains(t, err.Error(), "timed out")

	// Also verify R5 catches an unclean exit status on SIGTERM via Wait().
	waitCluster := newFakeCrucibleCluster()
	var waitCalls atomic.Int32
	srWaitErr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		CmdRunner:  &fakeCmdRunner{},
		Publisher:  waitCluster,
		Scale:      fastScale(),
		StartProcess: func(ctx context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			h, startErr := waitCluster.startReplica(ctx, cfg)
			if startErr != nil {
				return nil, startErr
			}
			if waitCalls.Add(1) == 1 {
				return &waitErrHandle{ProcessHandle: h}, nil
			}
			return h, nil
		},
	})
	require.NoError(t, err)
	defer closeQuietly(srWaitErr.cb)
	_, _, err = srWaitErr.runR5(t.Context())
	require.Error(t, err)
	require.Contains(t, err.Error(), "unclean exit on SIGTERM")
}

type waitErrHandle struct{ ProcessHandle }

func (*waitErrHandle) Wait() error { return errors.New("signal: terminated") }

type stopHangHandle struct{ ProcessHandle }

func (s *stopHangHandle) Stop(ctx context.Context) error {
	<-ctx.Done()
	return s.Kill()
}

type stopErrHandle struct{ ProcessHandle }

func (s *stopErrHandle) Stop(ctx context.Context) error {
	if err := s.ProcessHandle.Stop(ctx); err != nil {
		return err
	}
	return errors.New("drain timeout")
}

func TestR6_RestartErrors(t *testing.T) {
	t.Parallel()
	for _, failAt := range []int32{2, 3, 4} {
		t.Run("fail_at_restart", func(t *testing.T) {
			t.Parallel()
			cluster := newFakeCrucibleCluster()
			var calls atomic.Int32
			sr, err := newSuiteRunner(t.Context(), SuiteConfig{
				BinaryPath: "/fake/crucible",
				CmdRunner:  &fakeCmdRunner{},
				Publisher:  cluster,
				Scale:      fastScale(),
				StartProcess: func(ctx context.Context, cfg ProcessConfig) (ProcessHandle, error) {
					if calls.Add(1) == failAt {
						return nil, errors.New("restart failed")
					}
					return cluster.startReplica(ctx, cfg)
				},
			})
			require.NoError(t, err)
			defer closeQuietly(sr.cb)

			_, _, err = sr.runR6(t.Context())
			require.Error(t, err)
			require.Contains(t, err.Error(), "restart failed")
		})
	}
}

func TestScenarios_LatencyAndBarrierTimeouts(t *testing.T) {
	t.Parallel()

	// 1. R3 web isolation latency exceeded.
	cluster := newFakeCrucibleCluster()
	slowScale := fastScale()
	slowScale.IsolationMaxLatency = time.Nanosecond
	srR3, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: cluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    cluster,
		Scale:        slowScale,
	})
	require.NoError(t, err)
	defer closeQuietly(srR3.cb)
	_, _, err = srR3.runR3(t.Context())
	require.Error(t, err)
	require.Contains(t, err.Error(), "repo=web dispatch took")

	// 2. waitExactlyOneOf when path2 dispatches first.
	req, reqErr := http.NewRequestWithContext(t.Context(), http.MethodPost, srR3.cb.URL()+"/pair-2", http.NoBody)
	require.NoError(t, reqErr)
	resp, doErr := srR3.cfg.HTTPClient.Do(req)
	require.NoError(t, doErr)
	require.NoError(t, resp.Body.Close())
	holder, waiters, pairErr := srR3.waitExactlyOneOf(t.Context(), []repoCandidate{{id: "id1", path: "/pair-1"}, {id: "id2", path: "/pair-2"}})
	require.NoError(t, pairErr)
	require.Equal(t, "id2", holder.id)
	require.Len(t, waiters, 1)
	require.Equal(t, "id1", waiters[0].id)

	// 3. startTwoReplicasBehindProxy with non-loopback AdvertiseHost.
	srNonLoop, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:    "/fake/crucible",
		AdvertiseHost: "0.0.0.0",
		StartProcess:  cluster.startReplica,
		CmdRunner:     &fakeCmdRunner{},
		Publisher:     cluster,
		Scale:         fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srNonLoop.cb)
	proxy, rep1, rep2, err := srNonLoop.startTwoReplicasBehindProxy(t.Context())
	require.NoError(t, err)
	srNonLoop.stopReplica(t.Context(), rep1)
	srNonLoop.stopReplica(t.Context(), rep2)
	closeQuietly(proxy)

	// 4. R5 and R6 barrier timeouts when server accepts create but never dispatches.
	silentSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(headerContentType, mimeJSON)
		w.WriteHeader(http.StatusCreated)
		if _, writeErr := w.Write([]byte(`{"id":"silent-1","status":"running"}`)); writeErr != nil {
			return
		}
	}))
	defer silentSrv.Close()
	srTimeout, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		HTTPClient: silentSrv.Client(),
		CmdRunner:  &fakeCmdRunner{},
		Publisher:  cluster,
		Scale:      fastScale(),
		StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
			return &staticURLHandle{url: silentSrv.URL}, nil
		},
	})
	require.NoError(t, err)
	defer closeQuietly(srTimeout.cb)

	shortCtx, cancel := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel()
	_, _, err = srTimeout.runR5(shortCtx)
	require.ErrorContains(t, err, "rel1-a callback entry")
	require.ErrorIs(t, err, context.DeadlineExceeded)

	shortCtx2, cancel2 := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel2()
	_, _, err = srTimeout.runR6(shortCtx2)
	require.ErrorContains(t, err, "mid-dispatch entry")
	require.ErrorIs(t, err, context.DeadlineExceeded)

	shortCtx3, cancel3 := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel3()
	err = srTimeout.runR6Post200Kill(shortCtx3, &runningReplica{handle: &staticURLHandle{url: silentSrv.URL}, baseURL: silentSrv.URL}, 0, "")
	require.ErrorContains(t, err, "post-200 response")
	require.ErrorIs(t, err, context.DeadlineExceeded)

	shortCtx4a, cancel4a := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel4a()
	require.ErrorContains(t, srTimeout.verifyPartialFailureAndAppend(shortCtx4a, silentSrv.URL), "wait /r2/pf-a dispatch")

	shortCtx4b, cancel4b := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel4b()
	require.ErrorContains(t, srTimeout.verifyRepoSlotRelease(shortCtx4b, silentSrv.URL, "repo-x", "px", statusFailed, func(string) error { return nil }), "wait first repo-x dispatch")

	require.ErrorContains(t, srTimeout.verifyInvalidReleases(t.Context(), "://bad-url"), "invalid case")
	require.ErrorContains(t, srTimeout.verifyPartialFailureAndAppend(t.Context(), "://bad-url"), "create partial-failure release")
	require.ErrorContains(t, srTimeout.verifyRepoSlotRelease(t.Context(), "://bad-url", "repo-x", "px", statusFailed, func(string) error { return nil }), "create px-1")

	shortCtx4c, cancel4c := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel4c()
	_, _, err = srTimeout.runR3(shortCtx4c)
	require.ErrorContains(t, err, "wait web dispatch")

	_, _, err = srTimeout.runR2(t.Context())
	require.ErrorContains(t, err, "expected 400, got 201")

	// 5. Create failures cover r3-api, r3-web, and repo slot-release creation error branches.
	var createCalls atomic.Int32
	failSecondSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if createCalls.Add(1) >= 2 {
			http.Error(w, "second create failed", http.StatusInternalServerError)
			return
		}
		w.Header().Set(headerContentType, mimeJSON)
		w.WriteHeader(http.StatusCreated)
		if _, writeErr := w.Write([]byte(`{"id":"ok-1","status":"running"}`)); writeErr != nil {
			return
		}
	}))
	defer failSecondSrv.Close()
	srFail2, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		HTTPClient: failSecondSrv.Client(),
		CmdRunner:  &fakeCmdRunner{},
		Publisher:  cluster,
		Scale:      fastScale(),
		StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
			return &staticURLHandle{url: failSecondSrv.URL}, nil
		},
	})
	require.NoError(t, err)
	defer closeQuietly(srFail2.cb)
	_, _, err = srFail2.runR3(t.Context())
	require.ErrorContains(t, err, "create r3-api-")
	createCalls.Store(-2)
	_, _, err = srFail2.runR3(t.Context())
	require.ErrorContains(t, err, "create r3-web")
	createCalls.Store(0)
	require.ErrorContains(t, srFail2.verifyRepoSlotRelease(t.Context(), failSecondSrv.URL, "repo-y", "py", statusFailed, func(string) error { return nil }), "create py-2")
}

func TestAssertStepAbsent(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/releases/has-d":
			w.Header().Set(headerContentType, mimeJSON)
			_, _ = w.Write([]byte(`{"id":"has-d","status":"completed","steps":[{"id":"A","status":"deployed"},{"id":"D","status":"pending"}]}`))
		case "/v1/releases/no-d":
			w.Header().Set(headerContentType, mimeJSON)
			_, _ = w.Write([]byte(`{"id":"no-d","status":"completed","steps":[{"id":"A","status":"deployed"}]}`))
		default:
			http.Error(w, "boom", http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	sr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		HTTPClient: srv.Client(),
		CmdRunner:  &fakeCmdRunner{},
		Scale:      fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(sr.cb)

	require.NoError(t, sr.assertStepAbsent(t.Context(), srv.URL, "no-d", "X"))
	require.ErrorContains(t, sr.assertStepAbsent(t.Context(), srv.URL, "has-d", "D"), "deleted step D still present")
	require.ErrorContains(t, sr.assertStepAbsent(t.Context(), srv.URL, "err-id", "D"), "final GET release err-id")
}

type errPublisher struct{ err error }

func (errPublisher) EnsureStream(_ context.Context) error                  { return nil }
func (p errPublisher) Publish(_ context.Context, _ string, _ []byte) error { return p.err }
func (errPublisher) InspectStreamConsumers(_ context.Context) (ConsumerStats, error) {
	return ConsumerStats{}, nil
}

func TestR4MutationRace_RejectsServerAndPublishFailures(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		failPath  string
		failMeth  string
		pubErr    error
		wantError string
	}{
		{name: "delete_500", failMeth: http.MethodDelete, failPath: "/v1/releases/r1/steps/D", wantError: "concurrent delete D"},
		{name: "verdict_500", failMeth: http.MethodPost, failPath: "/v1/releases/r1/steps/G/verdict", wantError: "concurrent verdict G"},
		{name: "get_500", failMeth: http.MethodGet, failPath: "/v1/releases/r1", wantError: "concurrent GET"},
		{name: "publish_err", pubErr: errors.New("nats down"), wantError: "concurrent event publish A merged"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == tc.failMeth && r.URL.Path == tc.failPath {
					http.Error(w, "boom", http.StatusInternalServerError)
					return
				}
				w.Header().Set(headerContentType, mimeJSON)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"id":"r1","status":"running"}`))
			}))
			defer srv.Close()

			var pub EventPublisher = errPublisher{err: tc.pubErr}
			sr, err := newSuiteRunner(t.Context(), SuiteConfig{
				BinaryPath: "/fake/crucible",
				HTTPClient: srv.Client(),
				CmdRunner:  &fakeCmdRunner{},
				Publisher:  pub,
				Scale:      fastScale(),
			})
			require.NoError(t, err)
			defer closeQuietly(sr.cb)

			_, err = sr.runR4MutationRace(t.Context(), srv.URL, srv.URL, "r1")
			require.ErrorContains(t, err, tc.wantError)
		})
	}
}
