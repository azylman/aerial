package main

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/pgtest"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/pubsubtest"
	"github.com/azylman/aerial/services/haro/internal/config"
	"github.com/azylman/aerial/services/haro/internal/dispatch"
	"github.com/azylman/aerial/services/haro/internal/model"
	"github.com/azylman/aerial/services/haro/internal/server"
	"github.com/azylman/aerial/services/haro/internal/store"
	"github.com/azylman/aerial/services/haro/internal/testutil"
	"github.com/azylman/aerial/services/haro/internal/tools"
)

// TestMain_Execution checks main wires config.LoadConfig and its package vars
// into httpkit.RunService; the bootstrap branches are covered by httpkit.
func TestMain_Execution(t *testing.T) {
	oldRun, oldExit, oldPath := runAppFn, exitFn, configPath
	t.Cleanup(installTestTracing)
	t.Cleanup(func() { runAppFn, exitFn, configPath = oldRun, oldExit, oldPath })

	testCfg := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(testCfg, []byte("port: \"4005\"\ntimezone: \"America/Los_Angeles\"\neri_url: \"http://127.0.0.1:59484\"\nvanadis_url: \"http://127.0.0.1:59485\"\n"), 0o644))
	configPath = testCfg
	t.Setenv("CONFIG_PATH", testCfg)
	t.Setenv("DATABASE_URL", "postgres://user:pass@localhost:5432/db")

	gotPort := ""
	exitCalled := false
	exitFn = func(string, ...any) { exitCalled = true }
	runAppFn = func(_ context.Context, cfg *config.Config) error {
		gotPort = cfg.Port
		return nil
	}
	main()
	assert.Equal(t, "4005", gotPort)
	assert.False(t, exitCalled, "exitFn called on clean run")
}

func TestRunApp_Lifecycle(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	dsn := pgtest.NewDSN(t)
	port := freeLoopbackPort(t)

	restatePort := freeLoopbackPort(t)
	errCh := make(chan error, 1)
	go func() {
		errCh <- RunApp(ctx, &config.Config{
			Port:        port,
			RestatePort: restatePort,
			DatabaseURL: dsn,
			EriURL:      "http://127.0.0.1:59484",
			VanadisURL:  "http://127.0.0.1:59485",
		})
	}()

	var resp *http.Response
	for start := time.Now(); time.Since(start) < 3*time.Second; {
		var err error
		if resp, err = http.Get("http://127.0.0.1:" + port + "/health"); err == nil && resp.StatusCode == http.StatusOK {
			break
		}
		if resp != nil {
			_ = resp.Body.Close()
		}
		<-time.After(20 * time.Millisecond)
	}
	require.NotNil(t, resp, "health check failed")
	require.Equal(t, http.StatusOK, resp.StatusCode, "health check failed, status: %v", resp)
	_ = resp.Body.Close()

	cancel()
	select {
	case err := <-errCh:
		assert.NoError(t, err, "unexpected error from RunApp shutdown")
	case <-time.After(3 * time.Second):
		require.FailNow(t, "timed out waiting for RunApp shutdown")
	}

	// A cancelled context makes store.OpenDB give up after its first
	// failed attempt instead of retrying an unreachable server.
	cancelledCtx, cancelOpen := context.WithCancel(context.Background())
	cancelOpen()
	failures := []struct {
		name      string
		cancelled bool
		cfg       *config.Config
	}{
		{"unreachable postgres", true, &config.Config{Port: "9999", DatabaseURL: "postgres://invalid:pass@127.0.0.1:59996/db?sslmode=disable", EriURL: "http://127.0.0.1:59484"}},
		{"nil config", false, nil},
		{"empty port", false, &config.Config{Port: "", DatabaseURL: dsn, EriURL: "http://127.0.0.1:59484"}},
		{"listen failure on invalid port", false, &config.Config{Port: "-1", DatabaseURL: pgtest.NewDSN(t), EriURL: "http://127.0.0.1:59484"}},
		{"empty eri url", false, &config.Config{Port: "8080", DatabaseURL: dsn, EriURL: ""}},
	}
	for _, tc := range failures {
		runCtx := context.Background()
		if tc.cancelled {
			runCtx = cancelledCtx
		}
		assert.Error(t, RunApp(runCtx, tc.cfg), "%s: expected error running app with %v", tc.name, tc.cfg)
	}
}

// TestRunApp_TickerFailurePropagated also routes NATS through a bus whose
// Close fails, so the shutdown path logs the close error and still returns
// the ticker failure.
func TestRunApp_TickerFailurePropagated(t *testing.T) {
	ctx := t.Context()
	dsn := pgtest.NewDSN(t)
	port := freeLoopbackPort(t)
	oldBus := newBusFn
	t.Cleanup(func() { newBusFn = oldBus })
	newBusFn = func(context.Context, string) (pubsub.Bus, error) {
		return &pubsubtest.FaultBus{Bus: pubsubtest.NewMemoryBus(), CloseErr: errors.New("close boom")}, nil
	}

	err := RunApp(ctx, &config.Config{
		Port:        port,
		DatabaseURL: dsn,
		EriURL:      "http://127.0.0.1:59484",
		NATSURL:     "nats://fault-bus",
		RestatePort: "invalid-port-name",
	})
	require.Error(t, err, "expected RunApp to return error when Restate server cannot start, got nil")
}

// freeLoopbackPort returns a port the kernel just handed out on 127.0.0.1:0;
// RunApp binds ":"+Port itself, so the test cannot pass a listener in.
func freeLoopbackPort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err, "listen 127.0.0.1:0")
	_, port, err := net.SplitHostPort(ln.Addr().String())
	require.NoError(t, err, "split host port")
	_ = ln.Close()
	return port
}

func TestNewBusFn_FastFailure(t *testing.T) {
	_, err := newBusFn(context.Background(), "://bad-url")
	assert.Error(t, err, "expected error connecting bus to malformed url")
}

func TestHaro_EventsConsumerIntegration_RestateIngress(t *testing.T) {
	db := testutil.NewDB(t)
	ctx := context.Background()

	require.NoError(t, store.InsertEventTrigger(ctx, db, model.EventTrigger{
		ID:        "trig-restate-1",
		ChannelID: "100000000000000001",
		Source:    "flux",
		Target:    "aerial",
		EventType: "sync_success",
		Prompt:    "Deploy succeeded",
		Effort:    "low",
	}), "InsertEventTrigger failed")

	var capturedPath string
	var capturedKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		capturedKey = r.Header.Get("Idempotency-Key")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"invocationId":"test-inv","status":"Accepted"}`))
	}))
	defer srv.Close()

	mockDisp := &mockDispatcher{response: dispatch.PromptDispatchResponse{Status: "ok", MessageID: "msg-ext-int"}}
	s := server.NewServer(tools.NewToolHandler(&config.Config{DatabaseURL: ":memory:"}, db), mockDisp)

	memBus := pubsubtest.NewMemoryBus()
	defer memBus.Close()

	require.NoError(t, pubsub.EnsureCoreStreams(ctx, memBus), "EnsureCoreStreams")

	wrapped := &pubsubtest.FaultBus{Bus: memBus, Handled: make(chan error, 1)}
	bus := initHaroJetStreamWithFactory(ctx, s, db, "nats://mock", func(_ context.Context, _ string) (pubsub.Bus, error) {
		return wrapped, nil
	}, srv.URL)
	require.NotNil(t, bus, "expected non-nil bus")

	ev := pubsub.ExternalEvent{
		EventID:       "ev-restate-1",
		Source:        "flux",
		EventType:     "sync_success",
		Targets:       []string{"aerial"},
		ContextHeader: "Deployment update",
	}
	require.NoError(t, memBus.Publish(ctx, "aerial.events.flux.sync_success", "ev-1", ev), "Publish")

	awaitBusHandled(t, wrapped.Handled, "event delivery")

	wantPath := "/HaroEventWatch/trig-restate-1/Fire/send"
	assert.Equal(t, wantPath, capturedPath)
	wantKey := "haro:event:trig-restate-1:ev-restate-1"
	assert.Equal(t, wantKey, capturedKey)
}

// awaitBusHandled waits for one handler result reported by a pubsubtest.FaultBus
// and fails the test when the handler errored or never ran.
func awaitBusHandled(t *testing.T, handled <-chan error, what string) {
	t.Helper()
	select {
	case err := <-handled:
		require.NoError(t, err, "%s handler error", what)
	case <-time.After(2 * time.Second):
		require.FailNow(t, "timed out waiting for "+what)
	}
}

func TestHaro_MemoryBusIntegration(t *testing.T) {
	t.Parallel()
	db := testutil.NewDB(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 14, 1, 0, 0, 0, time.UTC)

	hb := model.CronSchedule{
		ID:          "hb-bus-1",
		TargetID:    "1234567890",
		TitlePrefix: "Bus HB",
		CronExpr:    "*/5 * * * *",
		Prompt:      "Bus prompt",
		Timezone:    "UTC",
		NextRunAt:   now,
		Enabled:     true,
		Silent:      true,
	}
	_, _, err := store.InsertOrGetCronSchedule(ctx, db, hb)
	require.NoError(t, err, "InsertOrGetCronSchedule failed")

	run := model.ScheduleRun{
		ID:           "run-bus-1",
		MessageID:    "heartbeat:hb-bus-1:2026-11-22T10:00:00Z",
		ScheduleID:   "hb-bus-1",
		ScheduleType: "heartbeat",
		TargetID:     "1234567890",
		ThreadID:     "thread-hb-bus-1",
		Title:        "Bus Title",
		Prompt:       "Bus Prompt",
		Status:       "running",
		StartedAt:    now,
	}
	_, _, err = store.RecordScheduleRunAndOutcome(ctx, db, run, false)
	require.NoError(t, err, "RecordScheduleRunAndOutcome failed")

	memBus := pubsubtest.NewMemoryBus()
	defer memBus.Close()

	require.NoError(t, pubsub.EnsureCoreStreams(ctx, memBus), "EnsureCoreStreams")

	wrapped := &pubsubtest.FaultBus{Bus: memBus, Handled: make(chan error, 1)}
	bus := initHaroJetStreamWithFactory(ctx, nil, db, "nats://mock", func(_ context.Context, _ string) (pubsub.Bus, error) {
		return wrapped, nil
	})
	require.NotNil(t, bus, "expected non-nil bus from initHaroJetStreamWithFactory")

	ev := pubsub.DispatchOutcomeEvent{
		DispatchID:  "heartbeat:hb-bus-1:2026-11-22T10:00:00Z",
		Status:      "completed",
		StartedAt:   now,
		CompletedAt: now.Add(3 * time.Second),
		DurationMs:  3000,
	}
	require.NoError(t, memBus.Publish(ctx, "aerial.dispatch.completed", "run-bus-1", ev), "Publish")

	awaitBusHandled(t, wrapped.Handled, "message delivery")

	updatedRun, err := store.GetScheduleRunByDispatchID(ctx, db, "heartbeat:hb-bus-1:2026-11-22T10:00:00Z")
	require.NoError(t, err, "GetScheduleRunByDispatchID failed")
	assert.Equal(t, "completed", updatedRun.Status)

	updatedHB, err := store.GetCronSchedule(ctx, db, "hb-bus-1")
	require.NoError(t, err, "GetCronSchedule failed")
	if assert.NotNil(t, updatedHB.LastCompletedAt, "updatedHB.LastCompletedAt") {
		assert.True(t, updatedHB.LastCompletedAt.Equal(now), "updatedHB.LastCompletedAt = %v, want %v", updatedHB.LastCompletedAt, now)
	}

	// Verify haro-oneshot consumer consumes from SubjectHaroOneShotJob
	oneShotJob := pubsub.HaroOneShotJobArgs{
		ID:       "os-bus-integration",
		ThreadID: "th-bus-oneshot",
		Prompt:   "bus oneshot prompt",
		Effort:   "high",
		RunAt:    now.Add(10 * time.Minute),
	}
	require.NoError(t, memBus.Publish(ctx, pubsub.SubjectHaroOneShotJob, "os-bus-integration", oneShotJob), "Publish one-shot")
	awaitBusHandled(t, wrapped.Handled, "one-shot delivery")
	osSched, err := store.GetOneShotSchedule(ctx, db, "os-bus-integration")
	require.NoError(t, err, "GetOneShotSchedule failed")
	assert.Equal(t, "bus oneshot prompt", osSched.Prompt, "unexpected oneshot schedule: %+v", osSched)
	assert.Equal(t, "high", osSched.Effort, "unexpected oneshot schedule: %+v", osSched)
}

func TestInitHaroJetStreamWithFactory(t *testing.T) {
	t.Parallel()
	errBoom := errors.New("boom")
	tests := []struct {
		name                                    string
		natsURL                                 string
		factoryErr, ensureErr, queueErr, subErr error
		withServer                              bool
		wantNilBus                              bool
	}{
		{name: "empty nats url", natsURL: "  ", wantNilBus: true},
		{name: "factory error", natsURL: "nats://mock", factoryErr: errBoom, wantNilBus: true},
		{name: "ensure streams error", natsURL: "nats://mock", ensureErr: errBoom},
		{name: "queue subscribe error", natsURL: "nats://mock", queueErr: errBoom},
		{name: "events subscribe error", natsURL: "nats://mock", subErr: errBoom, withServer: true},
		{name: "success with server", natsURL: "nats://mock", withServer: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := testutil.NewDB(t)
			memBus := pubsubtest.NewMemoryBus()
			t.Cleanup(func() { _ = memBus.Close() })
			fb := &pubsubtest.FaultBus{Bus: memBus, EnsureErr: tc.ensureErr, ConsumeErr: tc.queueErr, SubscribeErr: tc.subErr}
			var srv *server.Server
			if tc.withServer {
				srv = server.NewServer(tools.NewToolHandler(&config.Config{DatabaseURL: ":memory:"}, db))
			}
			factory := func(context.Context, string) (pubsub.Bus, error) {
				if tc.factoryErr != nil {
					return nil, tc.factoryErr
				}
				return fb, nil
			}
			bus := initHaroJetStreamWithFactory(t.Context(), srv, db, tc.natsURL, factory)
			assert.Equal(t, tc.wantNilBus, bus == nil)
		})
	}
}

func TestInitHaroJetStream_DeliveryGuards(t *testing.T) {
	memBus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = memBus.Close() })
	closedDB := testutil.NewClosedDB(t)
	serverClosed := server.NewServer(tools.NewToolHandler(&config.Config{DatabaseURL: ":memory:"}, closedDB))
	captureBus := &handlerCaptureBus{Bus: memBus}
	bus := initHaroJetStreamWithFactory(t.Context(), serverClosed, closedDB, "nats://mock", func(context.Context, string) (pubsub.Bus, error) {
		return captureBus, nil
	})
	require.NotNil(t, bus, "expected captured subscribe handler")
	require.NotNil(t, captureBus.captured, "expected captured subscribe handler")

	evBytes, err := json.Marshal(pubsub.ExternalEvent{EventID: "ev-retry-test", Source: "camera", EventType: "motion", Targets: []string{"driveway"}})
	require.NoError(t, err, "marshal event")

	tests := []struct {
		name         string
		data         []byte
		numDelivered uint64
		wantErr      string
	}{
		{"db failure below delivery cap naks", evBytes, 1, "sql: database is closed"},
		{"db failure at delivery cap drops", evBytes, 5, ""},
		{"bad json drops", []byte("invalid-json"), 1, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := captureBus.captured(t.Context(), &pubsubtest.Message{Payload: tc.data, Delivered: tc.numDelivered})
			gotErr := ""
			if err != nil {
				gotErr = err.Error()
			}
			assert.Equal(t, tc.wantErr, gotErr)
		})
	}
}

type handlerCaptureBus struct {
	pubsub.Bus

	captured pubsub.Handler
}

func (c *handlerCaptureBus) Subscribe(ctx context.Context, subject, durable string, handler pubsub.Handler) (pubsub.Subscription, error) {
	c.captured = handler
	return c.Bus.Subscribe(ctx, subject, durable, handler)
}

type mockDispatcher struct {
	response dispatch.PromptDispatchResponse
}

func (m *mockDispatcher) DispatchPrompt(context.Context, dispatch.PromptDispatchRequest) (dispatch.PromptDispatchResponse, error) {
	return m.response, nil
}

func (*mockDispatcher) Dispatch(context.Context, eriwire.BrainDispatchRequest) (eriwire.DispatchEnqueueResponse, error) {
	return eriwire.DispatchEnqueueResponse{}, nil
}
