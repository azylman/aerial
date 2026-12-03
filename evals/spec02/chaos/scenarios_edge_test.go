package chaos

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
)

func TestGraderCatchesD5D6D7D9Errors(t *testing.T) {
	t.Parallel()

	t.Run("d5_d6_d7_d9_additional_error_branches", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
		defer cancel()

		// D5: publishD5ChaosEvents fails after A/B/C dispatch.
		cluster := newFakeForgeCluster()
		sr, err := newSuiteRunner(ctx, SuiteConfig{
			BinaryPath: "/tmp/fake-forge",
			Publisher:  errPublisher{publishErr: errors.New("pub boom")},
			Scale:      fastScale(),
			StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
				return &fakeHandle{srv: cluster.start(), cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
			},
		})
		require.NoError(t, err)
		defer closeQuietly(sr.cb)
		_, _, errD5 := sr.runD5(ctx)
		require.ErrorContains(t, errD5, "pub boom")

		// D5: restart fails on 2nd StartProcess call.
		cluster2 := newFakeForgeCluster()
		var d5Starts atomic.Int32
		sr5Restart, err := newSuiteRunner(ctx, SuiteConfig{
			BinaryPath: "/tmp/fake-forge",
			Publisher:  cluster2,
			Scale:      fastScale(),
			StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
				if d5Starts.Add(1) == 2 {
					return nil, errors.New("d5 restart fail")
				}
				return &fakeHandle{srv: cluster2.start(), cluster: cluster2, restate: cfg.RestateAdvertiseURL}, nil
			},
		})
		require.NoError(t, err)
		defer closeQuietly(sr5Restart.cb)
		_, _, errD5 = sr5Restart.runD5(ctx)
		require.ErrorContains(t, errD5, "d5 restart fail")

		// D6: Phase 1 succeeds, Phase 2 fails (3rd POST /v1/builds returns 500).
		var postCount atomic.Int32
		sr6, err := newSuiteRunner(ctx, SuiteConfig{
			BinaryPath: "/tmp/fake-forge",
			Publisher:  cluster,
			Scale:      fastScale(),
			StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
				proxySrv := newFailOnThirdPostProxy(cluster.start(), &postCount)
				return &fakeHandle{srv: proxySrv, cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
			},
		})
		require.NoError(t, err)
		defer closeQuietly(sr6.cb)
		_, _, errD6 := sr6.runD6(ctx)
		require.ErrorContains(t, errD6, "phase2 boom")

		// D9: ensureEventBus fails when replay deployment is registered.
		depAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set(headerContentType, mimeJSON)
			_, _ = w.Write([]byte(`{"deployments":[{"id":"d1"}]}`))
		}))
		defer depAdmin.Close()
		sr9, err := newSuiteRunner(ctx, SuiteConfig{
			BinaryPath:              "/tmp/fake-forge",
			RestateReplayAdminURL:   depAdmin.URL,
			RestateReplayIngressURL: depAdmin.URL,
			Publisher:               errPublisher{ensureErr: errors.New("nats down")},
			Scale:                   fastScale(),
			StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
				return &fakeHandle{srv: cluster.start(), cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
			},
		})
		require.NoError(t, err)
		defer closeQuietly(sr9.cb)
		_, _, errD9 := sr9.runD9(ctx)
		require.ErrorContains(t, errD9, "nats down")
	})
}

func TestGraderCatchesD7D8D9EdgeErrors(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	cluster := newFakeForgeCluster()
	depAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(headerContentType, mimeJSON)
		_, _ = w.Write([]byte(`{"deployments":[{"id":"d1"}]}`))
	}))
	defer depAdmin.Close()

	// D7: mismatched idempotency key on /d7/429 and /d7/hang.
	for _, badPath := range []string{"/d7/429", "/d7/hang"} {
		sr7, err7 := newSuiteRunner(ctx, SuiteConfig{
			BinaryPath: "/tmp/fake-forge", Publisher: cluster, Scale: fastScale(),
			StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
				return &fakeHandle{srv: cluster.start(), cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
			},
		})
		require.NoError(t, err7)
		sendTestDispatch(ctx, sr7.client, sr7.cb.URL()+badPath, "wrong-key")
		_, _, runErr7 := sr7.runD7(ctx)
		require.ErrorContains(t, runErr7, "Idempotency-Key mismatch")
		closeQuietly(sr7.cb)
	}

	// checkBuildIsolation: GET+cancel pass, fast build dispatch exceeds IsolationMaxLatency.
	srIso, errIso := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/tmp/fake-forge",
		Publisher:  cluster,
		Scale:      fastScale(),
	})
	require.NoError(t, errIso)
	defer closeQuietly(srIso.cb)
	srIso.cb.SetRule("/iso/slow-fast", FaultRule{Delay: 25 * time.Millisecond})
	srIso.scale.IsolationMaxLatency = 15 * time.Millisecond
	fastSrv := cluster.start()
	defer fastSrv.Close()
	bIso, createIsoErr := srIso.createBuild(ctx, fastSrv.URL, createBuildReq{
		Title: "iso-b",
		Nodes: []nodeSpec{{ID: "A", Kind: nodeKindCode, CallbackURL: srIso.cb.URL() + "/iso/a"}},
	})
	require.NoError(t, createIsoErr)
	_, isoLatencyErr := srIso.checkBuildIsolation(ctx, fastSrv.URL, bIso.ID, "/iso/slow-fast")
	require.ErrorContains(t, isoLatencyErr, "fast build dispatch took")

	// verifyInvalidBuilds and assertBuildRunning request failures against unreachable URL.
	require.ErrorContains(t, srIso.verifyInvalidBuilds(ctx, "http://127.0.0.1:1"), "request failed")
	require.ErrorContains(t, srIso.assertBuildRunning(ctx, "http://127.0.0.1:1", "b1", "unreachable"), "get build (unreachable)")

	// runD9 createBuild failure when replay deployment is registered.
	sr9Bad, err9Bad := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/tmp/fake-forge", RestateReplayAdminURL: depAdmin.URL, RestateReplayIngressURL: depAdmin.URL,
		Publisher: cluster, Scale: fastScale(),
		StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				http.Error(w, "d9 create fail", http.StatusInternalServerError)
			}))
			return &fakeHandle{srv: errSrv, cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
		},
	})
	require.NoError(t, err9Bad)
	defer closeQuietly(sr9Bad.cb)
	_, _, errD9Create := sr9Bad.runD9(ctx)
	require.ErrorContains(t, errD9Create, "d9 create fail")

	// runD8SingleBuild wait B timeout.
	shortCtx, shortCancel := context.WithTimeout(ctx, 25*time.Millisecond)
	defer shortCancel()
	noBSrv := newStubBuildServer(ctx, srIso.cb.URL(), srIso.client, "b-nob", []string{"/d8/b99/a"}, `{}`)
	defer noBSrv.Close()
	require.ErrorContains(t, srIso.runD8SingleBuild(shortCtx, noBSrv.URL, 99), "build 99 wait B")
	require.ErrorContains(t, srIso.runD8SingleBuild(shortCtx, "http://127.0.0.1:1", 100), "build 100 create")

	// runD7: 4th build (b400) create fails.
	var d7Posts atomic.Int32
	sr7Create, err7Create := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/tmp/fake-forge", Publisher: cluster, Scale: fastScale(),
		StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost && r.URL.Path == "/v1/builds" && d7Posts.Add(1) == 4 {
					http.Error(w, "4th fail", http.StatusInternalServerError)
					return
				}
				w.Header().Set(headerContentType, mimeJSON)
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{"id":"d7-x","status":"running"}`))
			}))
			return &fakeHandle{srv: srv, cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
		},
	})
	require.NoError(t, err7Create)
	defer closeQuietly(sr7Create.cb)
	for range 2 {
		sendTestDispatch(ctx, sr7Create.client, sr7Create.cb.URL()+"/d7/503", "k-503")
	}
	_, _, errD7Create := sr7Create.runD7(ctx)
	require.ErrorContains(t, errD7Create, "4th fail")

	// runD7: hang has only 1 attempt (stub server never dispatches /d7/hang; pre-seeded 200 satisfies WaitForDispatches).
	scHang := fastScale()
	scHang.RetryAfterMinWait = time.Nanosecond
	sr7Hang, err7Hang := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/tmp/fake-forge", Publisher: cluster, Scale: scHang,
		StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set(headerContentType, mimeJSON)
				if r.Method == http.MethodPost && r.URL.Path == "/v1/builds" {
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write([]byte(`{"id":"d7-hang-1","status":"running"}`))
					return
				}
				w.WriteHeader(http.StatusOK)
			}))
			return &fakeHandle{srv: srv, cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
		},
	})
	require.NoError(t, err7Hang)
	defer closeQuietly(sr7Hang.cb)
	for range 7 {
		sendTestDispatch(ctx, sr7Hang.client, sr7Hang.cb.URL()+"/d7/503", "k-503")
	}
	sendTestDispatch(ctx, sr7Hang.client, sr7Hang.cb.URL()+"/d7/429", "k-429")
	sendTestDispatch(ctx, sr7Hang.client, sr7Hang.cb.URL()+"/d7/429", "k-429")
	sendTestDispatch(ctx, sr7Hang.client, sr7Hang.cb.URL()+"/d7/hang", "single-attempt")
	_, _, errD7Hang := sr7Hang.runD7(ctx)
	require.ErrorContains(t, errD7Hang, "expected hung attempt plus retry")

	// runD1: fake Forge that unblocks gate D on merged instead of deployed must fail D1.
	badGateCluster := newFakeForgeCluster()
	badGateCluster.gateOnMerged = true
	srD1Gate, errD1Gate := newSuiteRunner(ctx, SuiteConfig{
		BinaryPath: "/tmp/fake-forge", Publisher: badGateCluster, Scale: fastScale(),
		StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			return &fakeHandle{srv: badGateCluster.start(), cluster: badGateCluster, restate: cfg.RestateAdvertiseURL}, nil
		},
	})
	require.NoError(t, errD1Gate)
	defer closeQuietly(srD1Gate.cb)
	_, _, errGate := srD1Gate.runD1(ctx)
	require.ErrorContains(t, errGate, "gate D dispatched before B and C deployed")
}

func newTestClusterRunner(t *testing.T, cluster *fakeForgeCluster) *suiteRunner {
	t.Helper()
	sr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/tmp/fake-forge",
		Publisher:  cluster,
		Scale:      fastScale(),
		StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			return &fakeHandle{srv: cluster.start(), cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
		},
	})
	require.NoError(t, err)
	t.Cleanup(func() { closeQuietly(sr.cb) })
	return sr
}

func TestGraderCatchesD10D11Bugs(t *testing.T) {
	t.Parallel()

	t.Run("d10_catches_missing_dispatch_id_fencing", func(t *testing.T) {
		t.Parallel()
		cluster := newFakeForgeCluster()
		cluster.skipFencing = true
		sr := newTestClusterRunner(t, cluster)

		_, _, runErr := sr.runD10(t.Context())
		require.ErrorContains(t, runErr, "stale failed event regressed node A")
	})

	t.Run("d11_catches_cancel_resurrection", func(t *testing.T) {
		t.Parallel()
		cluster := newFakeForgeCluster()
		cluster.allowResurrect = true
		sr := newTestClusterRunner(t, cluster)

		_, _, runErr := sr.runD11(t.Context())
		require.ErrorContains(t, runErr, "cancelled build resurrected downstream node B")
	})

	t.Run("wait_node_status_timeout", func(t *testing.T) {
		t.Parallel()
		sr, err := newSuiteRunner(t.Context(), SuiteConfig{
			BinaryPath: "/tmp/fake-forge",
			Scale:      fastScale(),
		})
		require.NoError(t, err)
		defer closeQuietly(sr.cb)

		shortCtx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
		defer cancel()
		err = sr.waitNodeStatus(shortCtx, "http://127.0.0.1:1", "b1", "B", statusDeployed)
		require.ErrorContains(t, err, "wait node b1/B status")

		conflictSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "build terminal", http.StatusConflict)
		}))
		defer conflictSrv.Close()
		err = sr.appendNode(t.Context(), conflictSrv.URL, "b1", nodeSpec{ID: "F", Kind: nodeKindCode})
		require.ErrorContains(t, err, "append node F failed (status=409)")

		err = sr.verifyPartiallyFailedAppend(shortCtx, "http://127.0.0.1:1")
		require.ErrorContains(t, err, "create partially-failed build")
	})
}

func TestD9PackagePathBypassesSeparationGate(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	depAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(headerContentType, mimeJSON)
		_, _ = w.Write([]byte(`{"deployments":[{"id":"d1"}]}`))
	}))
	defer depAdmin.Close()

	cluster := newFakeForgeCluster()
	srPkg, err := newSuiteRunner(ctx, SuiteConfig{
		WorkspaceDir:            t.TempDir(),
		PackagePath:             "./cmd/forge",
		RestateReplayIngressURL: depAdmin.URL,
		RestateReplayAdminURL:   depAdmin.URL,
		CmdRunner:               &fakeCmdRunner{},
		Publisher:               cluster,
		Scale:                   fastScale(),
		StartProcess: func(_ context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			return &fakeHandle{srv: cluster.start(), cluster: cluster, restate: cfg.RestateAdvertiseURL}, nil
		},
	})
	require.NoError(t, err)
	defer closeQuietly(srPkg.cb)
	require.Len(t, srPkg.binPaths, 1)

	msg, _, err := srPkg.runD9(ctx)
	require.NoError(t, err)
	require.Contains(t, msg, "always-replay passed")
}

func TestAssertSameIdempotencyKey(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		recs    []DispatchRecord
		wantErr bool
	}{
		{name: "empty", recs: nil, wantErr: true},
		{name: "empty_key", recs: []DispatchRecord{{IdempotencyKey: ""}}, wantErr: true},
		{name: "mismatch", recs: []DispatchRecord{{IdempotencyKey: "k1"}, {IdempotencyKey: "k2"}}, wantErr: true},
		{name: "matching", recs: []DispatchRecord{{IdempotencyKey: "k1"}, {IdempotencyKey: "k1"}}, wantErr: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := assertSameIdempotencyKey(tc.recs)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

type fakeJSClient struct {
	ensureCalls int
	streamCfg   jetstream.StreamConfig
	pubCalls    int
	pubSubject  string
	pubPayload  []byte
}

func (f *fakeJSClient) CreateOrUpdateStream(_ context.Context, cfg jetstream.StreamConfig) (jetstream.Stream, error) {
	f.ensureCalls++
	f.streamCfg = cfg
	return nil, nil
}

func (f *fakeJSClient) Publish(_ context.Context, subject string, payload []byte, _ ...jetstream.PublishOpt) (*jetstream.PubAck, error) {
	f.pubCalls++
	f.pubSubject = subject
	f.pubPayload = append([]byte(nil), payload...)
	return nil, nil
}

type failAfterNPublisher struct {
	count  atomic.Int32
	failOn int32
}

func (*failAfterNPublisher) EnsureStream(_ context.Context) error { return nil }
func (f *failAfterNPublisher) Publish(_ context.Context, _ string, _ []byte) error {
	if f.count.Add(1) >= f.failOn {
		return errors.New("publish limit reached")
	}
	return nil
}

type errHandle struct{}

func (errHandle) PID() int                     { return 1 }
func (errHandle) Kill() error                  { return errors.New("kill err") }
func (errHandle) Stop(_ context.Context) error { return errors.New("stop err") }
func (errHandle) Wait() error                  { return nil }
func (errHandle) Logs() string                 { return "" }
func (errHandle) BaseURL() string              { return "" }
func (errHandle) RestateURL() string           { return "" }
