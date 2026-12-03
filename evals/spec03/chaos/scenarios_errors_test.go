package chaos

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type failingPublisher struct {
	ensureErr  error
	publishErr error
	inspectErr error
	stats      ConsumerStats
}

func (f *failingPublisher) EnsureStream(_ context.Context) error { return f.ensureErr }

func (f *failingPublisher) Publish(_ context.Context, _ string, _ []byte) error {
	return f.publishErr
}

func (f *failingPublisher) InspectStreamConsumers(_ context.Context) (ConsumerStats, error) {
	return f.stats, f.inspectErr
}

type failingHandle struct {
	ProcessHandle

	url     string
	stopErr error
	killErr error
	logs    string
}

func (f *failingHandle) BaseURL() string              { return f.url }
func (*failingHandle) RestateURL() string             { return "" }
func (*failingHandle) PID() int                       { return 999 }
func (f *failingHandle) Stop(_ context.Context) error { return f.stopErr }
func (f *failingHandle) Kill() error                  { return f.killErr }
func (f *failingHandle) Logs() string                 { return f.logs }

func TestAssertionHelpers(t *testing.T) {
	t.Parallel()

	cancelCtx, cancel := context.WithCancel(t.Context())
	cancel()
	require.True(t, waitContext(t.Context(), 0))
	require.False(t, waitContext(cancelCtx, time.Second))
	require.ErrorIs(t, sleepCtx(cancelCtx, time.Second), context.Canceled)
	require.ErrorContains(t, waitBarrier(cancelCtx, make(chan struct{}), "barrier"), "wait barrier")
	require.ErrorContains(t, runSteps(func() error { return errors.New("boom") }), "boom")

	require.ErrorContains(t, assertSameIdempotencyKey(nil), "at least one dispatch")
	require.ErrorContains(t, assertSameIdempotencyKey([]DispatchRecord{{IdempotencyKey: ""}}), "missing non-empty Idempotency-Key")
	require.ErrorContains(t, assertSameIdempotencyKey([]DispatchRecord{{IdempotencyKey: "a"}, {IdempotencyKey: "b"}}), "Idempotency-Key changed")

	cs, err := NewCallbackServer(t.Context())
	require.NoError(t, err)
	defer closeQuietly(cs)

	_, err = cs.WaitForDispatchesQuiet(cancelCtx, "/missing", 1, time.Second)
	require.ErrorIs(t, err, context.Canceled)

	sr := &suiteRunner{
		cfg:   SuiteConfig{HTTPClient: newTestClient(t)},
		scale: ScaleConfig{PollInterval: 5 * time.Millisecond}.withDefaults(),
		cb:    cs,
	}
	require.ErrorContains(t, sr.ensureEventBus(t.Context(), "Q2"), "NATS event publisher is required")
	require.ErrorContains(t, sr.waitAllDispatches(cancelCtx, "/missing"), "wait /missing dispatch")

	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/bad-json":
			w.WriteHeader(http.StatusOK)
			if _, wErr := w.Write([]byte("{bad")); wErr != nil {
				return
			}
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer errSrv.Close()

	require.ErrorContains(t, sr.doJSON(t.Context(), http.MethodGet, errSrv.URL+"/500", nil, nil), "returned 500")
	var out itemResp
	require.ErrorContains(t, sr.doJSON(t.Context(), http.MethodGet, errSrv.URL+"/bad-json", nil, &out), "decode GET")
	require.ErrorContains(t, sr.cancelActive(t.Context(), errSrv.URL, "k"), "returned 500")
	require.ErrorContains(t, sr.waitItemStatus(cancelCtx, errSrv.URL, "id", statusCompleted), "wait item id")
	_, err = sr.listItems(t.Context(), errSrv.URL, "k")
	require.ErrorContains(t, err, "returned 500")
	_, err = sr.createItem(t.Context(), errSrv.URL, "k", createItemReq{})
	require.ErrorContains(t, err, "returned 500")
	_, err = sr.getItem(t.Context(), errSrv.URL, "id")
	require.ErrorContains(t, err, "returned 500")
	_, err = sr.countReplayDeployments(t.Context(), errSrv.URL)
	require.ErrorContains(t, err, "query restate deployments")
	require.ErrorContains(t, sr.assertItemStatus(t.Context(), errSrv.URL, "id", statusCompleted), "returned 500")
	require.ErrorContains(t, sr.assertSequenceOrder(t.Context(), errSrv.URL, "k", 2), "list k items")

	mismatchSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/items/id" {
			writeJSON(w, http.StatusOK, itemResp{ID: "id", Status: statusFailed})
			return
		}
		writeJSON(w, http.StatusOK, []itemResp{{ID: "a", Sequence: 2}, {ID: "b", Sequence: 1}})
	}))
	defer mismatchSrv.Close()
	require.ErrorContains(t, sr.assertItemStatus(t.Context(), mismatchSrv.URL, "id", statusCompleted), `status="failed", want "completed"`)
	require.ErrorContains(t, sr.assertSequenceOrder(t.Context(), mismatchSrv.URL, "k", 3), "expected 3 items")
	require.ErrorContains(t, sr.assertSequenceOrder(t.Context(), mismatchSrv.URL, "k", 2), "strictly increasing sequences")

	total := 0
	require.ErrorContains(t, sr.assertSingleTerminalDispatch(cancelCtx, errSrv.URL, "/missing", "id", &total), "wait terminal /missing")

	for range 2 {
		postReq, reqErr := http.NewRequestWithContext(t.Context(), http.MethodPost, cs.URL()+"/retried", http.NoBody)
		require.NoError(t, reqErr)
		postResp, doErr := sr.cfg.HTTPClient.Do(postReq)
		require.NoError(t, doErr)
		require.NoError(t, postResp.Body.Close())
	}
	sr.scale.QuietWindow = 5 * time.Millisecond
	require.ErrorContains(t, sr.assertSingleTerminalDispatch(t.Context(), errSrv.URL, "/retried", "id", &total), "retried 2 times")
	quietCtx, cancelQuiet := context.WithTimeout(t.Context(), 5*time.Millisecond)
	_, err = cs.WaitForDispatchesQuiet(quietCtx, "/retried", 1, time.Second)
	cancelQuiet()
	require.ErrorIs(t, err, context.DeadlineExceeded)

	sr.cfg.Publisher = &failingPublisher{publishErr: errors.New("pub fail")}
	require.ErrorContains(t, sr.publishItemEvent(t.Context(), "k", "id", "", eventItemCompleted, "e1"), "pub fail")
}

func TestBuildSuiteRunnerDefaults(t *testing.T) {
	t.Parallel()

	sr, err := buildSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/bin/fake-relay",
		NATSURL:    "nats://127.0.0.1:4222",
	})
	require.NoError(t, err)
	defer closeQuietly(sr.cb)

	require.Equal(t, "127.0.0.1", sr.cfg.AdvertiseHost)
	require.Equal(t, queueEventsSubjectPrefix, sr.cfg.QueueSubjectPrefix)
	require.NotNil(t, sr.cfg.Publisher)
	require.Equal(t, 4, sr.scale.Dispatch503Failures)
	require.Equal(t, 30, sr.scale.ScaleKeyCount)
}

func TestScenarioFailurePaths(t *testing.T) {
	t.Parallel()

	t.Run("start_process_error_fails_all_scenarios", func(t *testing.T) {
		t.Parallel()
		report := RunSuite(t.Context(), SuiteConfig{
			BinaryPath: "/bin/fake",
			Publisher:  &failingPublisher{},
			CmdRunner: stubCmdRunner{
				runFn: func(_ context.Context, _, _ string, _ ...string) (string, error) {
					return "race fail", errors.New("exit 1")
				},
			},
			StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
				return nil, errors.New("spawn failed")
			},
			Scale: ScaleConfig{
				QuietWindow:     5 * time.Millisecond,
				PollInterval:    5 * time.Millisecond,
				ScenarioTimeout: 2 * time.Second,
			},
		})
		require.False(t, report.Passed)
		require.Equal(t, 10, report.FailedCount)
	})

	t.Run("q9_variants", func(t *testing.T) {
		t.Parallel()
		cs, err := NewCallbackServer(t.Context())
		require.NoError(t, err)
		defer closeQuietly(cs)

		// Neither workspace nor replay configured.
		sr := &suiteRunner{
			cfg: SuiteConfig{
				HTTPClient: newTestClient(t),
			},
			scale:    ScaleConfig{PollInterval: 5 * time.Millisecond}.withDefaults(),
			cb:       cs,
			binaries: []string{"/bin/fake"},
		}
		_, _, err = sr.runQ9(t.Context())
		require.Error(t, err)

		// Workspace configured, no replay endpoint -> pass.
		sr.cfg.WorkspaceDir = t.TempDir()
		sr.cfg.CmdRunner = stubCmdRunner{
			runFn: func(_ context.Context, _, _ string, _ ...string) (string, error) {
				return "ok", nil
			},
		}
		msg, _, err := sr.runQ9(t.Context())
		require.NoError(t, err)
		require.Contains(t, msg, "replay skipped")

		// Replay endpoint returns 0 deployments -> fail even when raceRan.
		zeroAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, map[string]any{"deployments": []any{}})
		}))
		defer zeroAdmin.Close()
		sr.cfg.RestateReplayAdminURL = zeroAdmin.URL
		sr.cfg.RestateReplayIngressURL = zeroAdmin.URL
		sr.cfg.StartProcess = func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
			return &failingHandle{url: zeroAdmin.URL}, nil
		}
		_, _, err = sr.runQ9(t.Context())
		require.ErrorContains(t, err, "no Restate deployment registered on always-replay server")

		// Replay endpoint has deployment, but workspace built only 1 binary -> fail process separation.
		oneDepAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, map[string]any{"deployments": []any{map[string]any{"id": "dp-1"}}})
		}))
		defer oneDepAdmin.Close()
		sr.cfg.RestateReplayAdminURL = oneDepAdmin.URL
		sr.cfg.RestateReplayIngressURL = oneDepAdmin.URL
		_, _, err = sr.runQ9(t.Context())
		require.ErrorContains(t, err, "process separation required")

		// Replay endpoint has deployment and workspace built 2 binaries -> pass.
		state := newFakeRelayState(t)
		sr.binaries = []string{"/bin/fake-api", "/bin/fake-worker"}
		sr.cfg.StartProcess = func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
			return &fakeHandle{srv: httptest.NewServer(state.handler())}, nil
		}
		msg, _, err = sr.runQ9(t.Context())
		require.NoError(t, err)
		require.Contains(t, msg, "always-replay passed")
	})

	t.Run("http_500_server_fails_scenarios", func(t *testing.T) {
		t.Parallel()
		errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer errSrv.Close()

		report := RunSuite(t.Context(), SuiteConfig{
			BinaryPath: "/bin/fake",
			Publisher:  &failingPublisher{},
			StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
				return &failingHandle{url: errSrv.URL}, nil
			},
			Scale: ScaleConfig{
				QuietWindow:     5 * time.Millisecond,
				PollInterval:    5 * time.Millisecond,
				ScenarioTimeout: 2 * time.Second,
			},
		})
		require.False(t, report.Passed)
		require.Equal(t, 10, report.FailedCount)
	})

	t.Run("q9_rt0016_and_q10_canary_slow", func(t *testing.T) {
		t.Parallel()
		state := newFakeRelayState(t)
		cs, err := NewCallbackServer(t.Context())
		require.NoError(t, err)
		defer closeQuietly(cs)

		replayAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			writeJSON(w, http.StatusOK, map[string]any{"deployments": []any{map[string]any{"id": "dp-1"}}})
		}))
		defer replayAdmin.Close()

		sr := &suiteRunner{
			cfg: SuiteConfig{
				WorkspaceDir:            t.TempDir(),
				HTTPClient:              newTestClient(t),
				RestateReplayAdminURL:   replayAdmin.URL,
				RestateReplayIngressURL: replayAdmin.URL,
				CmdRunner: stubCmdRunner{
					runFn: func(_ context.Context, _, _ string, _ ...string) (string, error) {
						return "ok", nil
					},
				},
				StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
					return &fakeHandle{srv: httptest.NewServer(state.handler()), logs: "error RT0016 nondeterminism"}, nil
				},
			},
			scale: ScaleConfig{
				ScaleKeyCount:     2,
				SlowCallbackDelay: 10 * time.Millisecond,
				CanaryMaxLatency:  time.Nanosecond,
				QuietWindow:       10 * time.Millisecond,
				PollInterval:      5 * time.Millisecond,
				ScenarioTimeout:   5 * time.Second,
			}.withDefaults(),
			cb:       cs,
			binaries: []string{"/bin/fake-api", "/bin/fake-worker"},
		}
		_, _, err = sr.runQ9(t.Context())
		require.ErrorContains(t, err, "RT0016")

		_, _, err = sr.runQ10(t.Context())
		require.ErrorContains(t, err, "canary end-to-end latency")
	})
}

func TestQ5NonZeroAckPendingFails(t *testing.T) {
	t.Parallel()
	state := newFakeRelayState(t)
	cs, err := NewCallbackServer(t.Context())
	require.NoError(t, err)
	defer closeQuietly(cs)

	sr := &suiteRunner{
		cfg: SuiteConfig{
			HTTPClient:         newTestClient(t),
			QueueSubjectPrefix: queueEventsSubjectPrefix,
			Publisher: &nonZeroPendingPublisher{
				fakePublisher: &fakePublisher{state: state},
				pending:       2,
			},
			StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
				return &fakeHandle{srv: httptest.NewServer(state.handler())}, nil
			},
		},
		scale: ScaleConfig{
			QuietWindow:     10 * time.Millisecond,
			PollInterval:    5 * time.Millisecond,
			ScenarioTimeout: 5 * time.Second,
		}.withDefaults(),
		cb:       cs,
		binaries: []string{"/bin/fake"},
	}
	_, _, err = sr.runQ5(t.Context())
	require.ErrorContains(t, err, "NumAckPending==0")
}

func TestScenarioRunStepsErrors(t *testing.T) {
	t.Parallel()

	cs, err := NewCallbackServer(t.Context())
	require.NoError(t, err)
	defer closeQuietly(cs)

	// Server accepts createItem (201) but never dispatches webhooks, so runSteps times out cleanly.
	noopSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusCreated, itemResp{ID: "noop-1", Status: statusPending})
	}))
	defer noopSrv.Close()

	sr := &suiteRunner{
		cfg: SuiteConfig{
			HTTPClient:         newTestClient(t),
			QueueSubjectPrefix: queueEventsSubjectPrefix,
			Publisher:          &failingPublisher{},
			StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
				return &failingHandle{url: noopSrv.URL}, nil
			},
		},
		scale: ScaleConfig{
			ItemTimeoutMaxWait: 30 * time.Millisecond,
			QuietWindow:        5 * time.Millisecond,
			PollInterval:       5 * time.Millisecond,
			ScaleKeyCount:      1,
			SlowCallbackDelay:  5 * time.Millisecond,
		}.withDefaults(),
		cb:       cs,
		binaries: []string{"/bin/fake"},
	}

	for _, fn := range []func(context.Context) (string, int, error){
		sr.runQ1, sr.runQ2, sr.runQ3, sr.runQ4, sr.runQ5, sr.runQ6, sr.runQ7, sr.runQ8, sr.runQ10,
	} {
		shortCtx, cancel := context.WithTimeout(t.Context(), 40*time.Millisecond)
		_, _, runErr := fn(shortCtx)
		cancel()
		require.Error(t, runErr)
	}
}

type nonZeroPendingPublisher struct {
	*fakePublisher

	pending    int
	inspectErr error
}

func (n *nonZeroPendingPublisher) InspectStreamConsumers(_ context.Context) (ConsumerStats, error) {
	if n.inspectErr != nil {
		return ConsumerStats{}, n.inspectErr
	}
	return ConsumerStats{ConsumerCount: 1, NumAckPending: n.pending}, nil
}

func TestScenarioInvariantViolations(t *testing.T) {
	t.Parallel()

	cs, err := NewCallbackServer(t.Context())
	require.NoError(t, err)
	defer closeQuietly(cs)

	// Cover assertNoDispatches error & decodeDispatchRecord invalid JSON.
	client := newTestClient(t)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, cs.URL()+"/bad-body", http.NoBody)
	require.NoError(t, err)
	resp, err := client.Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Len(t, cs.Dispatches("/bad-body"), 1)

	srNilPub := &suiteRunner{
		cfg:   SuiteConfig{HTTPClient: client},
		scale: ScaleConfig{QuietWindow: 5 * time.Millisecond, PollInterval: 5 * time.Millisecond}.withDefaults(),
		cb:    cs,
	}
	require.Error(t, srNilPub.assertNoDispatches("unexpected", "/bad-body"))
	_, _, err = srNilPub.runQ2(t.Context())
	require.Error(t, err)
	_, _, err = srNilPub.runQ4(t.Context())
	require.Error(t, err)
	_, _, err = srNilPub.runQ5(t.Context())
	require.Error(t, err)

	// Q2 duplicate submit returns distinct IDs.
	var seq int
	dupSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		seq++
		writeJSON(w, http.StatusCreated, itemResp{ID: "dup-" + string(rune('a'+seq)), Status: statusRunning})
	}))
	defer dupSrv.Close()
	srDup := &suiteRunner{
		cfg: SuiteConfig{
			HTTPClient: client,
			Publisher:  &failingPublisher{},
			StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
				return &failingHandle{url: dupSrv.URL}, nil
			},
		},
		scale:    ScaleConfig{QuietWindow: 5 * time.Millisecond, PollInterval: 5 * time.Millisecond}.withDefaults(),
		cb:       cs,
		binaries: []string{"/bin/fake"},
	}
	_, _, err = srDup.runQ2(t.Context())
	require.ErrorContains(t, err, "distinct items")

	// Q2 duplicate submit fails on 2nd request.
	dupFailSeq := 0
	dupFailSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		dupFailSeq++
		if dupFailSeq == 2 {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusCreated, itemResp{ID: "dup-1", Status: statusRunning})
	}))
	defer dupFailSrv.Close()
	srDup.cfg.StartProcess = func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
		return &failingHandle{url: dupFailSrv.URL}, nil
	}
	_, _, err = srDup.runQ2(t.Context())
	require.ErrorContains(t, err, "duplicate submit")
}

func TestResilienceFailurePaths(t *testing.T) {
	t.Parallel()

	cs, err := NewCallbackServer(t.Context())
	require.NoError(t, err)
	defer closeQuietly(cs)

	// Q8 drain stop error.
	state := newFakeRelayState(t)
	stopFailCount := 0
	srQ8 := &suiteRunner{
		cfg: SuiteConfig{
			HTTPClient: newTestClient(t),
			StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
				stopFailCount++
				srv := httptest.NewServer(state.handler())
				if stopFailCount == 2 {
					return &failingHandle{url: srv.URL, stopErr: errors.New("drain failed")}, nil
				}
				return &fakeHandle{srv: srv}, nil
			},
		},
		scale: ScaleConfig{
			CrashRecoveryMaxWait: 2 * time.Second,
			DrainTimeout:         time.Second,
			QuietWindow:          10 * time.Millisecond,
			PollInterval:         5 * time.Millisecond,
		}.withDefaults(),
		cb:       cs,
		binaries: []string{"/bin/fake"},
	}
	_, _, err = srQ8.runQ8(t.Context())
	require.ErrorContains(t, err, "graceful SIGTERM drain failed")

	// Q8 restart after SIGKILL fails.
	sigkillCount := 0
	srQ8Restart := &suiteRunner{
		cfg: SuiteConfig{
			HTTPClient: newTestClient(t),
			StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
				sigkillCount++
				if sigkillCount == 2 {
					return nil, errors.New("restart boom")
				}
				return &fakeHandle{srv: httptest.NewServer(newFakeRelayState(t).handler())}, nil
			},
		},
		scale:    ScaleConfig{CrashRecoveryMaxWait: time.Second, PollInterval: 5 * time.Millisecond}.withDefaults(),
		cb:       cs,
		binaries: []string{"/bin/fake"},
	}
	_, _, err = srQ8Restart.runQ8(t.Context())
	require.ErrorContains(t, err, "restart after SIGKILL")

	// Q8 restart after SIGTERM drain fails.
	stateQ8Drain := newFakeRelayState(t)
	drainRestartCount := 0
	srQ8DrainRestart := &suiteRunner{
		cfg: SuiteConfig{
			HTTPClient: newTestClient(t),
			StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
				drainRestartCount++
				if drainRestartCount == 3 {
					return nil, errors.New("drain restart boom")
				}
				return &fakeHandle{srv: httptest.NewServer(stateQ8Drain.handler())}, nil
			},
		},
		scale:    ScaleConfig{CrashRecoveryMaxWait: time.Second, DrainTimeout: time.Second, PollInterval: 5 * time.Millisecond}.withDefaults(),
		cb:       cs,
		binaries: []string{"/bin/fake"},
	}
	_, _, err = srQ8DrainRestart.runQ8(t.Context())
	require.ErrorContains(t, err, "restart after SIGTERM drain")

	// Q10 second replica start fails.
	q10StartCount := 0
	srQ10Rep2 := &suiteRunner{
		cfg: SuiteConfig{
			HTTPClient: newTestClient(t),
			StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
				q10StartCount++
				if q10StartCount == 2 {
					return nil, errors.New("rep2 boom")
				}
				return &fakeHandle{srv: httptest.NewServer(newFakeRelayState(t).handler())}, nil
			},
		},
		scale:    ScaleConfig{PollInterval: 5 * time.Millisecond}.withDefaults(),
		cb:       cs,
		binaries: []string{"/bin/fake"},
	}
	_, _, err = srQ10Rep2.runQ10(t.Context())
	require.ErrorContains(t, err, "rep2 boom")
}

func TestQ5Q6Q9FailurePaths(t *testing.T) {
	t.Parallel()

	cs, err := NewCallbackServer(t.Context())
	require.NoError(t, err)
	defer closeQuietly(cs)
	client := newTestClient(t)

	// Q5 InspectStreamConsumers error.
	stateQ5 := newFakeRelayState(t)
	srQ5Err := &suiteRunner{
		cfg: SuiteConfig{
			HTTPClient:         newTestClient(t),
			QueueSubjectPrefix: queueEventsSubjectPrefix,
			Publisher: &nonZeroPendingPublisher{
				fakePublisher: &fakePublisher{state: stateQ5},
				inspectErr:    errors.New("nats down"),
			},
			StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
				return &fakeHandle{srv: httptest.NewServer(stateQ5.handler())}, nil
			},
		},
		scale:    ScaleConfig{QuietWindow: 5 * time.Millisecond, PollInterval: 5 * time.Millisecond}.withDefaults(),
		cb:       cs,
		binaries: []string{"/bin/fake"},
	}
	_, _, err = srQ5Err.runQ5(t.Context())
	require.ErrorContains(t, err, "inspect stream consumers")

	srQ5Err.cfg.Publisher = &failingPublisher{publishErr: errors.New("pub boom")}
	_, _, err = srQ5Err.runQ5(t.Context())
	require.ErrorContains(t, err, "publish poison pill")

	// Q9 admin endpoint 500 error.
	errAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer errAdmin.Close()
	srQ9Err := &suiteRunner{
		cfg: SuiteConfig{
			HTTPClient:              client,
			RestateReplayAdminURL:   errAdmin.URL,
			RestateReplayIngressURL: errAdmin.URL,
			StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
				return &failingHandle{url: errAdmin.URL}, nil
			},
		},
		scale:    ScaleConfig{PollInterval: 5 * time.Millisecond}.withDefaults(),
		cb:       cs,
		binaries: []string{"/bin/fake"},
	}
	_, _, err = srQ9Err.runQ9(t.Context())
	require.ErrorContains(t, err, "query restate deployments")

	// Q6 429 retry gap too short.
	stateQ6 := newFakeRelayState(t)
	srQ6 := &suiteRunner{
		cfg: SuiteConfig{
			HTTPClient: newTestClient(t),
			StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
				return &fakeHandle{srv: httptest.NewServer(stateQ6.handler())}, nil
			},
		},
		scale: ScaleConfig{
			Dispatch503Failures: 1,
			RetryAfterSeconds:   "1",
			RetryAfterMinWait:   5 * time.Second,
			QuietWindow:         10 * time.Millisecond,
			PollInterval:        5 * time.Millisecond,
		}.withDefaults(),
		cb:       cs,
		binaries: []string{"/bin/fake"},
	}
	_, _, err = srQ6.runQ6(t.Context())
	require.ErrorContains(t, err, "429 retry gap")

	// Q9 without WorkspaceDir: 0 deployments and 1 deployment both return errors.
	zeroAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"deployments": []any{}})
	}))
	defer zeroAdmin.Close()
	srQ9Zero := &suiteRunner{
		cfg: SuiteConfig{
			HTTPClient:              client,
			RestateReplayAdminURL:   zeroAdmin.URL,
			RestateReplayIngressURL: zeroAdmin.URL,
			StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
				return &failingHandle{url: zeroAdmin.URL}, nil
			},
		},
		scale:    ScaleConfig{PollInterval: 5 * time.Millisecond}.withDefaults(),
		cb:       cs,
		binaries: []string{"/bin/fake"},
	}
	_, _, err = srQ9Zero.runQ9(t.Context())
	require.ErrorContains(t, err, "no Restate deployment registered on always-replay server")

	oneAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"deployments": []any{map[string]any{"id": "d1"}}})
	}))
	defer oneAdmin.Close()
	stateQ9 := newFakeRelayState(t)
	srQ9One := &suiteRunner{
		cfg: SuiteConfig{
			HTTPClient:              client,
			RestateReplayAdminURL:   oneAdmin.URL,
			RestateReplayIngressURL: oneAdmin.URL,
			StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
				return &fakeHandle{srv: httptest.NewServer(stateQ9.handler())}, nil
			},
		},
		scale:    ScaleConfig{PollInterval: 5 * time.Millisecond}.withDefaults(),
		cb:       cs,
		binaries: []string{"/bin/fake"},
	}
	_, _, err = srQ9One.runQ9(t.Context())
	require.ErrorContains(t, err, "WorkspaceDir not configured")
}
