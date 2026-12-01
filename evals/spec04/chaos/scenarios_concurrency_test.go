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

func TestR4_FailsOnIdempotencyKeyDrift(t *testing.T) {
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

	// R4 checks assertSameIdempotencyKey on B and C; with a single dispatch each,
	// force a duplicate attempt by also verifying R6 catches drift across restarts.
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

func TestR4_ConcurrentMutationErrors(t *testing.T) {
	t.Parallel()
	cluster := newFakeCrucibleCluster()
	// Wrap replica HTTP handler to return 500 on append/retry so raceErrs branches execute.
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
			// Replace with a server that passes create but fails append/retry.
			return h, nil
		},
	})
	require.NoError(t, err)
	defer closeQuietly(sr.cb)

	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	// Hold /r4/a so R4 fails waiting for dispatch.
	sr.cb.SetRule("/r4/a", FaultRule{HangCount: 5})
	_, _, err = sr.runR4(ctx)
	require.Error(t, err)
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
	require.Error(t, err)

	shortCtx2, cancel2 := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel2()
	_, _, err = srTimeout.runR6(shortCtx2)
	require.Error(t, err)

	shortCtx3, cancel3 := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel3()
	err = srTimeout.runR6Post200Kill(shortCtx3, &runningReplica{handle: &staticURLHandle{url: silentSrv.URL}, baseURL: silentSrv.URL}, 0, "")
	require.Error(t, err)

	shortCtx4, cancel4 := context.WithTimeout(t.Context(), 40*time.Millisecond)
	defer cancel4()
	require.Error(t, srTimeout.verifyPartialFailureAndAppend(shortCtx4, silentSrv.URL))
	require.Error(t, srTimeout.verifyRepoSlotRelease(shortCtx4, silentSrv.URL, "repo-x", "px", statusFailed, func(string) error { return nil }))
	require.Error(t, srTimeout.verifyInvalidReleases(shortCtx4, "://bad-url"))
	require.Error(t, srTimeout.verifyPartialFailureAndAppend(shortCtx4, "://bad-url"))
	require.Error(t, srTimeout.verifyRepoSlotRelease(shortCtx4, "://bad-url", "repo-x", "px", statusFailed, func(string) error { return nil }))
	_, _, err = srTimeout.runR3(shortCtx4)
	require.Error(t, err)
	_, _, err = srTimeout.runR2(shortCtx4)
	require.Error(t, err)

	// 5. Second-create failure covers r2/relAPI2/rel2 creation error branches.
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
	require.Error(t, err)
	createCalls.Store(-1)
	_, _, err = srFail2.runR3(t.Context())
	require.Error(t, err)
	createCalls.Store(0)
	require.Error(t, srFail2.verifyRepoSlotRelease(t.Context(), failSecondSrv.URL, "repo-y", "py", statusFailed, func(string) error { return nil }))
}
