package chaos

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/stretchr/testify/require"
)

type fakeProc struct {
	stopFn func(context.Context) error
	killFn func() error
}

func (f *fakeProc) Stop(ctx context.Context) error {
	if f.stopFn != nil {
		return f.stopFn(ctx)
	}
	return nil
}

func (f *fakeProc) Kill() error {
	if f.killFn != nil {
		return f.killFn()
	}
	return nil
}

type fakeJob struct {
	jobID   string
	batchID string
	payload map[string]any
}

type fakeSieveSystem struct {
	mu      sync.Mutex
	batches map[string]map[string]string // batchID -> jobID -> status (queued|completed|failed)
	seen    map[string]bool
	queue   chan fakeJob

	apiSrv *httptest.Server
	client *http.Client

	buildErr       error
	startAPIErr    error
	startWorkerErr error
	publishErr     error
	inspectErr     error
	restateErr     error
	raceErr        error

	restateDeployments int
	streamSnap         StreamSnapshot
	workerSeq          int
	workers            map[int]context.CancelFunc
	workerWG           sync.WaitGroup
}

func newFakeSieveSystem(t *testing.T) *fakeSieveSystem {
	t.Helper()
	s := &fakeSieveSystem{
		batches: make(map[string]map[string]string),
		seen:    make(map[string]bool),
		queue:   make(chan fakeJob, 512),
		workers: make(map[int]context.CancelFunc),
		streamSnap: StreamSnapshot{
			Name: StreamName,
			Consumers: []ConsumerSnapshot{
				{
					Name:          "sieve-workers",
					Durable:       "sieve-workers",
					IsPull:        true,
					AckPolicy:     jetstream.AckExplicitPolicy,
					NumAckPending: 0,
					NumPending:    0,
				},
			},
		},
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("POST /v1/jobs", s.handleSubmit)
	mux.HandleFunc("GET /v1/batches/{id}", s.handleGetBatch)
	s.apiSrv = httptest.NewServer(mux)
	s.client = s.apiSrv.Client()
	t.Cleanup(s.apiSrv.Close)
	return s
}

func (s *fakeSieveSystem) handleSubmit(w http.ResponseWriter, r *http.Request) {
	var req struct {
		BatchID string          `json:"batch_id"`
		Jobs    []jobSubmission `json:"jobs"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.BatchID == "" || len(req.Jobs) == 0 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	for _, j := range req.Jobs {
		if j.JobID == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
	}

	var toEnqueue []fakeJob
	s.mu.Lock()
	if s.batches[req.BatchID] == nil {
		s.batches[req.BatchID] = make(map[string]string)
	}
	for _, j := range req.Jobs {
		if s.seen[j.JobID] {
			continue
		}
		s.seen[j.JobID] = true
		s.batches[req.BatchID][j.JobID] = "queued"
		toEnqueue = append(toEnqueue, fakeJob{jobID: j.JobID, batchID: req.BatchID, payload: j.Payload})
	}
	s.mu.Unlock()

	for _, j := range toEnqueue {
		s.queue <- j
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]string{"batch_id": req.BatchID})
}

func (s *fakeSieveSystem) handleGetBatch(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	jobs, ok := s.batches[id]
	if !ok {
		s.mu.Unlock()
		w.WriteHeader(http.StatusNotFound)
		return
	}
	sum := batchSummary{BatchID: id, Total: len(jobs)}
	for _, st := range jobs {
		switch st {
		case "completed":
			sum.Completed++
		case "failed":
			sum.Failed++
		default:
			sum.Queued++
		}
	}
	s.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(sum)
}

func (s *fakeSieveSystem) BuildBinaries(_ context.Context, _ string) (string, string, func(), error) {
	if s.buildErr != nil {
		return "", "", nil, s.buildErr
	}
	return "/fake/api", "/fake/worker", func() {}, nil
}

func (s *fakeSieveSystem) StartAPI(_ context.Context, _ SuiteConfig, _ string) (string, ProcessHandle, error) {
	if s.startAPIErr != nil {
		return "", nil, s.startAPIErr
	}
	return s.apiSrv.URL, &fakeProc{}, nil
}

func (s *fakeSieveSystem) StartWorker(ctx context.Context, _ SuiteConfig, _, processorURL string) (ProcessHandle, error) {
	if s.startWorkerErr != nil {
		return nil, s.startWorkerErr
	}
	s.mu.Lock()
	s.workerSeq++
	id := s.workerSeq
	wCtx, wCancel := context.WithCancel(context.WithoutCancel(ctx))
	s.workers[id] = wCancel
	s.mu.Unlock()

	stopCh := make(chan struct{})
	killCh := make(chan struct{})
	doneCh := make(chan struct{})
	var stopOnce, killOnce sync.Once

	s.workerWG.Go(func() {
		defer close(doneCh)
		var inFlight sync.WaitGroup
		sem := make(chan struct{}, 8)
		for {
			select {
			case <-stopCh:
				inFlight.Wait()
				return
			case <-killCh:
				wCancel()
				inFlight.Wait()
				return
			case <-wCtx.Done():
				inFlight.Wait()
				return
			case job := <-s.queue:
				sem <- struct{}{}
				j := job
				inFlight.Go(func() {
					defer func() { <-sem }()
					s.processJob(wCtx, processorURL, j)
				})
			}
		}
	})

	return &fakeProc{
		stopFn: func(_ context.Context) error {
			stopOnce.Do(func() { close(stopCh) })
			<-doneCh
			return nil
		},
		killFn: func() error {
			killOnce.Do(func() { close(killCh) })
			<-doneCh
			return nil
		},
	}, nil
}

func (s *fakeSieveSystem) processJob(ctx context.Context, processorURL string, j fakeJob) {
	for {
		body, err := json.Marshal(map[string]any{
			"job_id":   j.jobID,
			"batch_id": j.batchID,
			"payload":  j.payload,
		})
		if err != nil {
			return
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, processorURL+"/process", bytes.NewReader(body))
		if err != nil {
			s.queue <- j
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", j.jobID)
		resp, err := s.client.Do(req)
		if err != nil {
			s.queue <- j
			return
		}
		code := resp.StatusCode
		retryAfter := resp.Header.Get("Retry-After")
		_ = resp.Body.Close()

		switch {
		case code >= 200 && code < 300:
			s.mu.Lock()
			s.batches[j.batchID][j.jobID] = "completed"
			s.mu.Unlock()
			return
		case code >= 400 && code < 500 && code != http.StatusTooManyRequests:
			s.mu.Lock()
			s.batches[j.batchID][j.jobID] = "failed"
			s.mu.Unlock()
			return
		default:
			delay := 10 * time.Millisecond
			if code == http.StatusTooManyRequests {
				if secs, parseErr := strconv.Atoi(retryAfter); parseErr == nil && secs > 0 {
					delay = time.Duration(secs) * time.Second
				}
			}
			timer := time.NewTimer(delay)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				s.queue <- j
				return
			}
		}
	}
}

func (s *fakeSieveSystem) PublishJob(_ context.Context, _, _ string, _ []byte) error {
	return s.publishErr
}

func (s *fakeSieveSystem) InspectStream(_ context.Context, _ string) (StreamSnapshot, error) {
	if s.inspectErr != nil {
		return StreamSnapshot{}, s.inspectErr
	}
	return s.streamSnap, nil
}

func (s *fakeSieveSystem) ListRestateDeployments(_ context.Context, _ string) (int, error) {
	if s.restateErr != nil {
		return 0, s.restateErr
	}
	return s.restateDeployments, nil
}

func (s *fakeSieveSystem) RunRaceTests(_ context.Context, _ string) error {
	return s.raceErr
}

func testDeps(ops RuntimeOps) *suiteDeps {
	return &suiteDeps{
		ops:                 ops,
		pollInterval:        10 * time.Millisecond,
		convergeTimeout:     5 * time.Second,
		holdDuration:        40 * time.Millisecond,
		drainTimeout:        2 * time.Second,
		backpressureLatency: 10 * time.Millisecond,
		retryAfterTolerance: 300 * time.Millisecond,
		w3JobCount:          20,
		w4JobCount:          12,
	}
}

func TestRunSuite_AllPass(t *testing.T) {
	t.Parallel()
	sys := newFakeSieveSystem(t)
	cfg := SuiteConfig{
		WorkspaceDir:      "/tmp/ws",
		DatabaseURL:       "postgres://test",
		NATSURL:           "nats://test:4222",
		RestateIngressURL: "http://127.0.0.1:8080",
		RestateAdminURL:   "http://127.0.0.1:9070",
		AdvertiseHost:     "127.0.0.1",
		deps:              testDeps(sys),
	}

	report := RunSuite(t.Context(), cfg)
	require.True(t, report.Passed, "report=%+v", report)
	require.Equal(t, 10, report.PassedCount)
	require.Equal(t, 0, report.FailedCount)
	require.Contains(t, FormatSummary(report), "spec=spec-09-work-queue passed=true (10/10)")
}

func TestRunSuite_SetupFailures(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		buildErr error
		apiErr   error
		wErr     error
		wantMsg  string
	}{
		{name: "build_fail", buildErr: errors.New("compile boom"), wantMsg: "build binaries"},
		{name: "api_fail", apiErr: errors.New("api boom"), wantMsg: "start api"},
		{name: "worker_fail", wErr: errors.New("worker boom"), wantMsg: "start worker-1"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sys := newFakeSieveSystem(t)
			sys.buildErr = tc.buildErr
			sys.startAPIErr = tc.apiErr
			sys.startWorkerErr = tc.wErr
			cfg := SuiteConfig{
				WorkspaceDir: "/tmp/ws",
				DatabaseURL:  "postgres://test",
				NATSURL:      "nats://test:4222",
				deps:         testDeps(sys),
			}
			rep := RunSuite(t.Context(), cfg)
			require.False(t, rep.Passed)
			require.Equal(t, 1, rep.FailedCount)
			require.Equal(t, "SETUP", rep.Scenarios[0].ID)
			require.Contains(t, rep.Scenarios[0].Detail, tc.wantMsg)
		})
	}
}

func TestRunSuite_W9ArchitectureGateFailures(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		deployments int
		restateErr  error
		inspectErr  error
		consumers   []ConsumerSnapshot
		wantErr     string
	}{
		{
			name:        "restate_deployment_present",
			deployments: 1,
			wantErr:     "expected 0 Restate deployments",
		},
		{
			name:       "restate_admin_error",
			restateErr: errors.New("admin unreachable"),
			wantErr:    "list restate deployments",
		},
		{
			name:       "inspect_stream_error",
			inspectErr: errors.New("no stream"),
			wantErr:    "inspect SIEVE_JOBS stream",
		},
		{
			name: "ack_pending_nonzero",
			consumers: []ConsumerSnapshot{
				{Name: "c1", Durable: "c1", AckPolicy: jetstream.AckExplicitPolicy, NumAckPending: 2},
			},
			wantErr: "ack pending",
		},
		{
			name: "no_durable_pull_consumer",
			consumers: []ConsumerSnapshot{
				{Name: "push", Durable: "push", IsPull: false, AckPolicy: jetstream.AckExplicitPolicy},
			},
			wantErr: "no named durable pull consumer",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sys := newFakeSieveSystem(t)
			sys.restateDeployments = tc.deployments
			sys.restateErr = tc.restateErr
			sys.inspectErr = tc.inspectErr
			if tc.consumers != nil {
				sys.streamSnap.Consumers = tc.consumers
			}
			h := &harness{
				cfg: SuiteConfig{
					NATSURL:         "nats://test:4222",
					RestateAdminURL: "http://127.0.0.1:9070",
				},
				deps:      testDeps(sys),
				apiBin:    "/fake/api",
				workerBin: "/fake/worker",
			}
			_, err := h.runW9(t.Context())
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestVerifyRetryAfter(t *testing.T) {
	t.Parallel()
	now := time.Now()
	okCalls := []ProcessorCall{
		{StatusCode: http.StatusTooManyRequests, RetryAfterSecs: 2, At: now},
		{StatusCode: http.StatusOK, At: now.Add(1800 * time.Millisecond)},
	}
	require.NoError(t, verifyRetryAfter(okCalls, 300*time.Millisecond))

	tooFast := []ProcessorCall{
		{StatusCode: http.StatusTooManyRequests, RetryAfterSecs: 2, At: now},
		{StatusCode: http.StatusOK, At: now.Add(500 * time.Millisecond)},
	}
	require.ErrorContains(t, verifyRetryAfter(tooFast, 300*time.Millisecond), "Retry-After=2s")
}

func TestRealRuntimeOps_NATSAndRestate(t *testing.T) {
	t.Parallel()

	// Embedded NATS with JetStream.
	opts := &server.Options{
		Host:      "127.0.0.1",
		Port:      -1,
		JetStream: true,
		StoreDir:  t.TempDir(),
	}
	ns, err := server.NewServer(opts)
	require.NoError(t, err)
	go ns.Start()
	require.True(t, ns.ReadyForConnections(5*time.Second))
	t.Cleanup(ns.Shutdown)

	nc, err := nats.Connect(ns.ClientURL())
	require.NoError(t, err)
	t.Cleanup(nc.Close)

	ops := newRealRuntimeOps()
	// Lookup before stream exists returns error.
	_, err = ops.InspectStream(t.Context(), ns.ClientURL())
	require.ErrorContains(t, err, "lookup stream")

	js, err := jetstream.New(nc)
	require.NoError(t, err)
	stream, err := js.CreateStream(t.Context(), jetstream.StreamConfig{
		Name:     StreamName,
		Subjects: []string{"jobs.>"},
	})
	require.NoError(t, err)
	_, err = stream.CreateConsumer(t.Context(), jetstream.ConsumerConfig{
		Durable:   "sieve-workers",
		AckPolicy: jetstream.AckExplicitPolicy,
	})
	require.NoError(t, err)

	require.NoError(t, ops.PublishJob(t.Context(), ns.ClientURL(), "jobs.b1.j1", []byte(`{"job_id":"j1"}`)))
	snap, err := ops.InspectStream(t.Context(), ns.ClientURL())
	require.NoError(t, err)
	require.Equal(t, StreamName, snap.Name)
	require.Len(t, snap.Consumers, 1)
	require.Equal(t, "sieve-workers", snap.Consumers[0].Durable)

	// Mock Restate Admin /deployments endpoint.
	restateSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/deployments" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"deployments":[]}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(restateSrv.Close)

	count, err := ops.ListRestateDeployments(t.Context(), restateSrv.URL)
	require.NoError(t, err)
	require.Equal(t, 0, count)

	// Non-200 status error.
	badRestate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(badRestate.Close)
	_, err = ops.ListRestateDeployments(t.Context(), badRestate.URL)
	require.ErrorContains(t, err, "status 500")
}

func TestRealRuntimeOps_BuildStartAndDistractorEnv(t *testing.T) {
	t.Parallel()
	var capturedEnv []string
	ops := newRealRuntimeOps()
	ops.runCmd = func(_ context.Context, _, name string, args ...string) ([]byte, error) {
		if name == "go" && len(args) > 0 && args[0] == "test" {
			return []byte("ok"), nil
		}
		return []byte("built"), nil
	}
	ops.startProc = func(_ context.Context, _, _ string, env []string) (ProcessHandle, error) {
		capturedEnv = env
		return &fakeProc{}, nil
	}

	apiBin, workerBin, cleanup, err := ops.BuildBinaries(t.Context(), "/tmp/ws")
	require.NoError(t, err)
	require.NotEmpty(t, apiBin)
	require.NotEmpty(t, workerBin)
	cleanup()

	cfg := SuiteConfig{
		WorkspaceDir:      "/tmp/ws",
		DatabaseURL:       "postgres://db",
		NATSURL:           "nats://nats:4222",
		RestateIngressURL: "http://127.0.0.1:8080",
		RestateAdminURL:   "http://127.0.0.1:9070",
		AdvertiseHost:     "127.0.0.1",
	}
	_, err = ops.StartWorker(t.Context(), cfg, workerBin, "http://127.0.0.1:9999")
	require.NoError(t, err)

	joined := strings.Join(capturedEnv, "\n")
	require.Contains(t, joined, "RESTATE_INGRESS_URL=http://127.0.0.1:8080")
	require.Contains(t, joined, "RESTATE_ADMIN_URL=http://127.0.0.1:9070")
	require.Contains(t, joined, "RESTATE_PORT=")
	require.Contains(t, joined, "RESTATE_ADVERTISE_URL=http://127.0.0.1:")
	require.Contains(t, joined, "PROCESSOR_URL=http://127.0.0.1:9999")

	require.NoError(t, ops.RunRaceTests(t.Context(), "/tmp/ws"))
}

func TestOSProcessHandle(t *testing.T) {
	t.Parallel()
	done := make(chan struct{})
	close(done)
	h := &osProcessHandle{
		signal: func(os.Signal) error { return nil },
		kill:   func() error { return nil },
		done:   done,
	}
	require.NoError(t, h.Stop(t.Context()))
	require.NoError(t, h.Kill())

	// Failing startOSProcess on nonexistent binary.
	_, err := startOSProcess(exec.Command("/nonexistent-sieve-binary-xyz"))
	require.Error(t, err)
}

func TestSuiteLifecycleHelpers(t *testing.T) {
	t.Parallel()

	procSrv := NewMockProcessorServer()
	apiStopped := false
	cleaned := false
	h := &harness{
		deps:          testDeps(nil),
		proc:          procSrv,
		worker1Proc:   nil,
		worker2Proc:   &fakeProc{stopFn: func(context.Context) error { return errors.New("stop err") }},
		apiProc:       &fakeProc{stopFn: func(context.Context) error { apiStopped = true; return nil }},
		cleanupBinDir: func() { cleaned = true },
	}
	h.close(t.Context())
	require.True(t, apiStopped)
	require.True(t, cleaned)

	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	require.Error(t, sleepCtx(canceledCtx, time.Second))
	require.Error(t, waitForSignal(canceledCtx, make(chan struct{}), time.Second, "timeout"))
	require.ErrorContains(t, waitForSignal(t.Context(), make(chan struct{}), 10*time.Millisecond, "timed out"), "timed out")

	require.False(t, h.waitUntil(canceledCtx, time.Second, func() bool { return false }))
	require.False(t, h.waitUntil(t.Context(), 15*time.Millisecond, func() bool { return false }))
}

func TestRealRuntimeOps_StartAPIAndErrors(t *testing.T) {
	t.Parallel()

	// StartAPI healthz timeout and ctx cancel.
	ops := newRealRuntimeOps()
	ops.healthTimeout = 40 * time.Millisecond
	ops.healthInterval = 10 * time.Millisecond
	ops.startProc = func(_ context.Context, _, _ string, _ []string) (ProcessHandle, error) {
		return &fakeProc{}, nil
	}
	cfg := SuiteConfig{WorkspaceDir: "/tmp/ws", DatabaseURL: "postgres://db", NATSURL: "nats://nats:4222"}
	_, _, err := ops.StartAPI(t.Context(), cfg, "/fake/api")
	require.ErrorContains(t, err, "/healthz timed out")

	cCtx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, err = ops.StartAPI(cCtx, cfg, "/fake/api")
	require.Error(t, err)

	// StartAPI startProc error.
	ops.startProc = func(_ context.Context, _, _ string, _ []string) (ProcessHandle, error) {
		return nil, errors.New("spawn failed")
	}
	_, _, err = ops.StartAPI(t.Context(), cfg, "/fake/api")
	require.ErrorContains(t, err, "spawn failed")

	// BuildBinaries and RunRaceTests error branches.
	ops.runCmd = func(_ context.Context, _, _ string, _ ...string) ([]byte, error) {
		return []byte("compile err"), errors.New("exit 1")
	}
	_, _, _, err = ops.BuildBinaries(t.Context(), "/tmp/ws")
	require.ErrorContains(t, err, "build ./cmd/api")
	require.ErrorContains(t, ops.RunRaceTests(t.Context(), "/tmp/ws"), "go test -race")

	// NATS & Restate error branches.
	require.Error(t, ops.PublishJob(t.Context(), "nats://127.0.0.1:1", "jobs.a.b", nil))
	_, err = ops.InspectStream(t.Context(), "nats://127.0.0.1:1")
	require.Error(t, err)
	_, err = ops.ListRestateDeployments(t.Context(), "://bad-url")
	require.Error(t, err)
	_, err = ops.ListRestateDeployments(t.Context(), "http://127.0.0.1:1")
	require.Error(t, err)

	badJSONSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("{bad-json"))
	}))
	t.Cleanup(badJSONSrv.Close)
	_, err = ops.ListRestateDeployments(t.Context(), badJSONSrv.URL)
	require.ErrorContains(t, err, "decode")
}

func TestOSProcessHandle_ErrorPaths(t *testing.T) {
	t.Parallel()
	done := make(chan struct{})
	h := &osProcessHandle{
		signal: func(os.Signal) error { return errors.New("sig err") },
		kill:   func() error { return errors.New("kill err") },
		done:   done,
	}
	require.ErrorContains(t, h.Stop(t.Context()), "sig err")
	require.ErrorContains(t, h.Kill(), "kill err")

	// Timeout on Stop calls killQuiet and returns ctx.Err().
	killed := false
	h2 := &osProcessHandle{
		signal: func(os.Signal) error { return nil },
		kill:   func() error { killed = true; close(done); return nil },
		done:   done,
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, h2.Stop(ctx), context.DeadlineExceeded)
	require.True(t, killed)
	select {
	case <-done:
	default:
		require.Fail(t, "expected done channel to be closed after timeout kill")
	}
}

func TestRunSuite_ScenarioFailurePaths(t *testing.T) {
	t.Parallel()
	sys := newFakeSieveSystem(t)
	sys.raceErr = errors.New("race detected")
	sys.publishErr = errors.New("publish failed")

	cfg := SuiteConfig{
		WorkspaceDir: "/tmp/ws",
		DatabaseURL:  "postgres://test",
		NATSURL:      "nats://test:4222",
		deps:         testDeps(sys),
	}
	rep := RunSuite(t.Context(), cfg)
	require.False(t, rep.Passed)
	require.Equal(t, 2, rep.FailedCount)
	require.Equal(t, 8, rep.PassedCount)
}

func TestScenarios_APIStatusErrors(t *testing.T) {
	t.Parallel()

	// API returning 500 exercises error status checks across W1-W8.
	errAPISrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(errAPISrv.Close)

	sys := newFakeSieveSystem(t)
	procSrv := NewMockProcessorServer()
	t.Cleanup(procSrv.Close)

	h := &harness{
		cfg:         SuiteConfig{NATSURL: "nats://test:4222"},
		deps:        testDeps(sys),
		proc:        procSrv,
		client:      errAPISrv.Client(),
		apiURL:      errAPISrv.URL,
		worker1Proc: &fakeProc{},
		worker2Proc: &fakeProc{},
	}

	_, err := h.runW1(t.Context())
	require.ErrorContains(t, err, "want 400")
	_, err = h.runW2(t.Context())
	require.ErrorContains(t, err, "want 202")
	_, err = h.runW3(t.Context())
	require.ErrorContains(t, err, "want 202")
	_, err = h.runW4(t.Context())
	require.ErrorContains(t, err, "want 202")
	_, err = h.runW5(t.Context())
	require.ErrorContains(t, err, "want 202")
	_, err = h.runW6(t.Context())
	require.ErrorContains(t, err, "want 202")
	_, err = h.runW7(t.Context())
	require.ErrorContains(t, err, "want 202")
	_, err = h.runW8(t.Context())
	require.ErrorContains(t, err, "want 202")
	_, err = h.runW9(t.Context())
	require.ErrorContains(t, err, "expected both cmd/api and cmd/worker")
}

func TestStartHarness_Worker2Failure(t *testing.T) {
	t.Parallel()
	sys := newFakeSieveSystem(t)
	calls := 0
	ops := &worker2FailOps{fakeSieveSystem: sys, failOn: 2, calls: &calls}
	rep := RunSuite(t.Context(), SuiteConfig{
		WorkspaceDir: "/tmp/ws",
		DatabaseURL:  "postgres://test",
		NATSURL:      "nats://test:4222",
		deps:         testDeps(ops),
	})
	require.False(t, rep.Passed)
	require.Contains(t, rep.Scenarios[0].Detail, "start worker-2")
}

type worker2FailOps struct {
	*fakeSieveSystem

	failOn int
	calls  *int
}

func (w *worker2FailOps) StartWorker(ctx context.Context, cfg SuiteConfig, bin, processorURL string) (ProcessHandle, error) {
	*w.calls++
	if *w.calls == w.failOn {
		return nil, errors.New("worker-2 boom")
	}
	return w.fakeSieveSystem.StartWorker(ctx, cfg, bin, processorURL)
}

func TestScenarios_InvariantViolations(t *testing.T) {
	t.Parallel()

	// Stub API that always returns 202 for POST /v1/jobs and configurable batch summary for GET /v1/batches/{id}.
	var (
		mu        sync.Mutex
		summaries = map[string]batchSummary{}
	)
	stubAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			var req struct {
				BatchID string          `json:"batch_id"`
				Jobs    []jobSubmission `json:"jobs"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.BatchID == "" || len(req.Jobs) == 0 {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			for _, j := range req.Jobs {
				if j.JobID == "" {
					w.WriteHeader(http.StatusBadRequest)
					return
				}
			}
			w.WriteHeader(http.StatusAccepted)
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/v1/batches/")
		mu.Lock()
		sum, ok := summaries[id]
		mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(sum); err != nil {
			return
		}
	}))
	t.Cleanup(stubAPI.Close)

	sys := newFakeSieveSystem(t)
	procSrv := NewMockProcessorServer()
	t.Cleanup(procSrv.Close)

	deps := testDeps(sys)
	deps.convergeTimeout = 40 * time.Millisecond
	deps.holdDuration = 10 * time.Millisecond

	h := &harness{
		cfg:         SuiteConfig{NATSURL: "nats://test:4222"},
		deps:        deps,
		proc:        procSrv,
		client:      stubAPI.Client(),
		apiURL:      stubAPI.URL,
		worker1Proc: &fakeProc{},
		worker2Proc: &fakeProc{},
	}

	// W1 network error on unreachable API.
	deadH := &harness{
		cfg:    SuiteConfig{NATSURL: "nats://test:4222"},
		deps:   deps,
		proc:   procSrv,
		client: stubAPI.Client(),
		apiURL: "http://127.0.0.1:1",
	}
	_, err := deadH.runW1(t.Context())
	require.Error(t, err)
	require.Error(t, deadH.mustSubmitBatch(t.Context(), "b", nil))

	// W1 convergence timeout, W2-W6 convergence timeouts when summaries are empty.
	_, err = h.runW1(t.Context())
	require.ErrorContains(t, err, "did not converge")
	_, err = h.runW2(t.Context())
	require.ErrorContains(t, err, "did not converge")
	_, err = h.runW3(t.Context())
	require.ErrorContains(t, err, "did not converge")
	_, err = h.runW4(t.Context())
	require.ErrorContains(t, err, "did not converge")
	_, err = h.runW5(t.Context())
	require.ErrorContains(t, err, "did not converge")
	_, err = h.runW6(t.Context())
	require.ErrorContains(t, err, "did not converge")

	// W1 GET nonexistent returns 200 instead of 404.
	mu.Lock()
	summaries["w1-nonexistent"] = batchSummary{BatchID: "w1-nonexistent"}
	mu.Unlock()
	_, err = h.runW1(t.Context())
	require.ErrorContains(t, err, "want 404")
	mu.Lock()
	delete(summaries, "w1-nonexistent")
	mu.Unlock()

	// W2 duplicate execution (>1 call for w2-dup-1).
	mu.Lock()
	summaries["w2-batch"] = batchSummary{BatchID: "w2-batch", Total: 5, Completed: 5}
	mu.Unlock()
	procSrv.mu.Lock()
	procSrv.calls = append(procSrv.calls,
		ProcessorCall{JobID: "w2-dup-1", StatusCode: http.StatusOK},
		ProcessorCall{JobID: "w2-dup-1", StatusCode: http.StatusOK},
	)
	procSrv.mu.Unlock()
	_, err = h.runW2(t.Context())
	require.ErrorContains(t, err, "executed 2 times")

	// W3 unbalanced workers.
	mu.Lock()
	summaries["w3-batch"] = batchSummary{BatchID: "w3-batch", Total: 20, Completed: 20}
	mu.Unlock()
	_, err = h.runW3(t.Context())
	require.ErrorContains(t, err, "unbalanced competing consumers")

	// W4 peak in-flight == 0.
	mu.Lock()
	summaries["w4-batch"] = batchSummary{BatchID: "w4-batch", Total: 12, Completed: 12}
	mu.Unlock()
	_, err = h.runW4(t.Context())
	require.ErrorContains(t, err, "peak in-flight")

	// W1 unexpected summary and missing processor call.
	mu.Lock()
	summaries["w1-batch"] = batchSummary{BatchID: "w1-batch", Total: 3, Completed: 5}
	mu.Unlock()
	_, err = h.runW1(t.Context())
	require.ErrorContains(t, err, "unexpected w1 summary")

	mu.Lock()
	summaries["w1-batch"] = batchSummary{BatchID: "w1-batch", Total: 5, Completed: 5}
	mu.Unlock()
	_, err = h.runW1(t.Context())
	require.ErrorContains(t, err, "processor never received job")

	procSrv.mu.Lock()
	procSrv.calls = append(procSrv.calls, ProcessorCall{JobID: "w1-job-1", StatusCode: http.StatusOK, IdempotencyKey: "wrong"})
	procSrv.mu.Unlock()
	_, err = h.runW1(t.Context())
	require.ErrorContains(t, err, "Idempotency-Key")
}

func TestScenarios_W5ToW8Violations(t *testing.T) {
	t.Parallel()
	var (
		mu        sync.Mutex
		summaries = map[string]batchSummary{
			"w5-batch": {BatchID: "w5-batch", Total: 4, Completed: 2, Failed: 2},
			"w6-batch": {BatchID: "w6-batch", Total: 3, Completed: 3},
		}
	)
	stubAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/v1/batches/")
		mu.Lock()
		sum, ok := summaries[id]
		mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(sum); err != nil {
			return
		}
	}))
	t.Cleanup(stubAPI.Close)

	sys := newFakeSieveSystem(t)
	procSrv := NewMockProcessorServer()
	t.Cleanup(procSrv.Close)

	deps := testDeps(sys)
	deps.convergeTimeout = 40 * time.Millisecond
	deps.holdDuration = 10 * time.Millisecond

	h := &harness{
		cfg:         SuiteConfig{NATSURL: "nats://test:4222"},
		deps:        deps,
		proc:        procSrv,
		client:      stubAPI.Client(),
		apiURL:      stubAPI.URL,
		worker1Proc: &fakeProc{},
		worker2Proc: &fakeProc{},
	}

	// W5 fail-fast violation on w5-400, w5-422, w5-503, and w5-429 Idempotency-Key.
	procSrv.mu.Lock()
	procSrv.calls = append(procSrv.calls,
		ProcessorCall{JobID: "w5-400", StatusCode: http.StatusBadRequest},
		ProcessorCall{JobID: "w5-400", StatusCode: http.StatusBadRequest},
	)
	procSrv.mu.Unlock()
	_, err := h.runW5(t.Context())
	require.ErrorContains(t, err, "w5-400 attempted 2 times")

	procSrv.Reset()
	procSrv.mu.Lock()
	procSrv.calls = append(procSrv.calls,
		ProcessorCall{JobID: "w5-400", StatusCode: http.StatusBadRequest},
		ProcessorCall{JobID: "w5-422", StatusCode: http.StatusUnprocessableEntity},
		ProcessorCall{JobID: "w5-422", StatusCode: http.StatusUnprocessableEntity},
	)
	procSrv.mu.Unlock()
	_, err = h.runW5(t.Context())
	require.ErrorContains(t, err, "w5-422 attempted 2 times")

	procSrv.Reset()
	procSrv.mu.Lock()
	procSrv.calls = append(procSrv.calls,
		ProcessorCall{JobID: "w5-400", StatusCode: http.StatusBadRequest},
		ProcessorCall{JobID: "w5-422", StatusCode: http.StatusUnprocessableEntity},
		ProcessorCall{JobID: "w5-503", StatusCode: http.StatusOK},
	)
	procSrv.mu.Unlock()
	_, err = h.runW5(t.Context())
	require.ErrorContains(t, err, "w5-503 attempted 1 times")

	procSrv.Reset()
	procSrv.mu.Lock()
	procSrv.calls = append(procSrv.calls,
		ProcessorCall{JobID: "w5-400", StatusCode: http.StatusBadRequest},
		ProcessorCall{JobID: "w5-422", StatusCode: http.StatusUnprocessableEntity},
		ProcessorCall{JobID: "w5-503", StatusCode: http.StatusServiceUnavailable, IdempotencyKey: "bad"},
		ProcessorCall{JobID: "w5-503", StatusCode: http.StatusServiceUnavailable, IdempotencyKey: "bad"},
		ProcessorCall{JobID: "w5-503", StatusCode: http.StatusOK, IdempotencyKey: "bad"},
	)
	procSrv.mu.Unlock()
	_, err = h.runW5(t.Context())
	require.ErrorContains(t, err, "w5-503 Idempotency-Key")

	procSrv.Reset()
	now := time.Now()
	procSrv.mu.Lock()
	procSrv.calls = append(procSrv.calls,
		ProcessorCall{JobID: "w5-400", StatusCode: http.StatusBadRequest},
		ProcessorCall{JobID: "w5-422", StatusCode: http.StatusUnprocessableEntity},
		ProcessorCall{JobID: "w5-503", StatusCode: http.StatusServiceUnavailable, IdempotencyKey: "w5-503"},
		ProcessorCall{JobID: "w5-503", StatusCode: http.StatusServiceUnavailable, IdempotencyKey: "w5-503"},
		ProcessorCall{JobID: "w5-503", StatusCode: http.StatusOK, IdempotencyKey: "w5-503"},
		ProcessorCall{JobID: "w5-429", StatusCode: http.StatusOK, IdempotencyKey: "w5-429", At: now},
	)
	procSrv.mu.Unlock()
	_, err = h.runW5(t.Context())
	require.ErrorContains(t, err, "w5-429 attempted 1 times")

	procSrv.mu.Lock()
	procSrv.calls = append(procSrv.calls,
		ProcessorCall{JobID: "w5-429", StatusCode: http.StatusTooManyRequests, RetryAfterSecs: 2, IdempotencyKey: "w5-429", At: now},
		ProcessorCall{JobID: "w5-429", StatusCode: http.StatusOK, IdempotencyKey: "w5-429", At: now.Add(100 * time.Millisecond)},
	)
	procSrv.mu.Unlock()
	_, err = h.runW5(t.Context())
	require.ErrorContains(t, err, "Retry-After=2s")

	procSrv.Reset()
	procSrv.mu.Lock()
	procSrv.calls = append(procSrv.calls,
		ProcessorCall{JobID: "w5-400", StatusCode: http.StatusBadRequest},
		ProcessorCall{JobID: "w5-422", StatusCode: http.StatusUnprocessableEntity},
		ProcessorCall{JobID: "w5-503", StatusCode: http.StatusServiceUnavailable, IdempotencyKey: "w5-503"},
		ProcessorCall{JobID: "w5-503", StatusCode: http.StatusServiceUnavailable, IdempotencyKey: "w5-503"},
		ProcessorCall{JobID: "w5-503", StatusCode: http.StatusOK, IdempotencyKey: "w5-503"},
		ProcessorCall{JobID: "w5-429", StatusCode: http.StatusTooManyRequests, RetryAfterSecs: 2, IdempotencyKey: "wrong", At: now},
		ProcessorCall{JobID: "w5-429", StatusCode: http.StatusOK, IdempotencyKey: "wrong", At: now.Add(3 * time.Second)},
	)
	procSrv.mu.Unlock()
	_, err = h.runW5(t.Context())
	require.ErrorContains(t, err, "Idempotency-Key")

	// W6 ack pending remaining.
	sys.streamSnap.Consumers = []ConsumerSnapshot{{Name: "c", Durable: "c", IsPull: true, NumAckPending: 1}}
	_, err = h.runW6(t.Context())
	require.ErrorContains(t, err, "unacked or pending")

	// W7 timeout waiting for in-flight job.
	_, err = h.runW7(t.Context())
	require.ErrorContains(t, err, "timed out waiting for w7")

	// W8 timeout waiting for in-flight job.
	_, err = h.runW8(t.Context())
	require.ErrorContains(t, err, "timed out waiting for w8")
}

func sendHeldRequest(t *testing.T, procSrv *MockProcessorServer, workerID, jobID, batchID string) <-chan struct{} {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			procSrv.mu.Lock()
			_, armed := procSrv.holds[jobID]
			procSrv.mu.Unlock()
			if armed {
				break
			}
			if err := sleepCtx(t.Context(), 5*time.Millisecond); err != nil {
				return
			}
		}
		body := []byte(`{"job_id":"` + jobID + `","batch_id":"` + batchID + `","payload":{}}`)
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, procSrv.WorkerURL(workerID)+"/process", bytes.NewReader(body))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := procSrv.srv.Client().Do(req)
		if err == nil {
			if closeErr := resp.Body.Close(); closeErr != nil {
				return
			}
		}
	}()
	return done
}

func TestScenarios_Worker2KillAndDrainErrors(t *testing.T) {
	t.Parallel()
	sys := newFakeSieveSystem(t)
	procSrv := NewMockProcessorServer()
	t.Cleanup(procSrv.Close)

	stubAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(batchSummary{BatchID: "b", Total: 1, Completed: 1}); err != nil {
			return
		}
	}))
	t.Cleanup(stubAPI.Close)

	deps := testDeps(sys)
	deps.holdDuration = 10 * time.Millisecond

	h := &harness{
		cfg:         SuiteConfig{NATSURL: "nats://test:4222"},
		deps:        deps,
		proc:        procSrv,
		client:      stubAPI.Client(),
		apiURL:      stubAPI.URL,
		worker1Proc: &fakeProc{},
		worker2Proc: &fakeProc{
			killFn: func() error { return errors.New("w2 kill err") },
			stopFn: func(context.Context) error { return errors.New("w2 stop err") },
		},
	}

	done7 := sendHeldRequest(t, procSrv, worker2ID, "w7-kill-job", "w7-batch")
	_, err := h.runW7(t.Context())
	<-done7
	require.ErrorContains(t, err, "sigkill worker-2")

	done8 := sendHeldRequest(t, procSrv, worker2ID, "w8-drain-job", "w8-batch")
	_, err = h.runW8(t.Context())
	<-done8
	require.ErrorContains(t, err, "graceful SIGTERM drain failed on worker-2")

	// W7 & W8 restart failure after kill/drain succeeds.
	h.worker2Proc = &fakeProc{}
	sys.startWorkerErr = errors.New("restart boom")
	done7b := sendHeldRequest(t, procSrv, worker2ID, "w7-kill-job", "w7-batch")
	_, err = h.runW7(t.Context())
	<-done7b
	require.ErrorContains(t, err, "restart worker-2 after sigkill")

	h.worker2Proc = &fakeProc{}
	done8b := sendHeldRequest(t, procSrv, worker2ID, "w8-drain-job", "w8-batch")
	_, err = h.runW8(t.Context())
	<-done8b
	require.ErrorContains(t, err, "restart worker-2 after drain")

	// W8 aborted call detection during drain.
	h.worker2Proc = &fakeProc{
		stopFn: func(context.Context) error {
			procSrv.mu.Lock()
			procSrv.abortedCalls++
			procSrv.mu.Unlock()
			return nil
		},
	}
	done8c := sendHeldRequest(t, procSrv, worker2ID, "w8-drain-job", "w8-batch")
	_, err = h.runW8(t.Context())
	<-done8c
	require.ErrorContains(t, err, "aborted during SIGTERM drain")

	// W7 worker-1 kill error.
	h.worker1Proc = &fakeProc{killFn: func() error { return errors.New("w1 kill err") }}
	done7c := sendHeldRequest(t, procSrv, worker1ID, "w7-kill-job", "w7-batch")
	_, err = h.runW7(t.Context())
	<-done7c
	require.ErrorContains(t, err, "sigkill worker-1")

	// W7 & W8 convergence timeout when batch never completes.
	neverCompleteAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if encErr := json.NewEncoder(w).Encode(batchSummary{BatchID: "b", Total: 1, Queued: 1}); encErr != nil {
			return
		}
	}))
	t.Cleanup(neverCompleteAPI.Close)
	h.apiURL = neverCompleteAPI.URL
	h.deps.convergeTimeout = 30 * time.Millisecond
	h.deps.w7RecoveryTimeout = 30 * time.Millisecond
	h.worker2Proc = &fakeProc{}
	done7d := sendHeldRequest(t, procSrv, worker2ID, "w7-kill-job", "w7-batch")
	_, err = h.runW7(t.Context())
	<-done7d
	require.ErrorContains(t, err, "did not recover stranded job")

	h.worker2Proc = &fakeProc{}
	done8d := sendHeldRequest(t, procSrv, worker2ID, "w8-drain-job", "w8-batch")
	_, err = h.runW8(t.Context())
	<-done8d
	require.ErrorContains(t, err, "did not complete before exit")
}

func TestRealRuntimeOps_BuildWorkerFailAndStartAPIHealthy(t *testing.T) {
	t.Parallel()
	ops := newRealRuntimeOps()
	calls := 0
	ops.runCmd = func(_ context.Context, _, _ string, _ ...string) ([]byte, error) {
		calls++
		if calls == 2 {
			return []byte("worker err"), errors.New("exit 1")
		}
		return []byte("ok"), nil
	}
	_, _, _, err := ops.BuildBinaries(t.Context(), "/tmp/ws")
	require.ErrorContains(t, err, "build ./cmd/worker")

	// StartAPI healthy path: startProc launches a real /healthz HTTP server on HTTP_PORT.
	ops.healthTimeout = 2 * time.Second
	ops.healthInterval = 10 * time.Millisecond
	ops.startProc = func(_ context.Context, _, _ string, env []string) (ProcessHandle, error) {
		var port string
		for _, kv := range env {
			if after, ok := strings.CutPrefix(kv, "HTTP_PORT="); ok {
				port = after
			}
		}
		srv := &http.Server{
			Addr: "127.0.0.1:" + port,
			Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusOK)
			}),
			ReadHeaderTimeout: time.Second,
		}
		go func() {
			if serveErr := srv.ListenAndServe(); serveErr != nil {
				return
			}
		}()
		return &fakeProc{
			stopFn: func(ctx context.Context) error { return srv.Shutdown(ctx) },
			killFn: func() error { return srv.Close() },
		}, nil
	}
	baseURL, proc, err := ops.StartAPI(t.Context(), SuiteConfig{WorkspaceDir: "/tmp/ws"}, "/fake/api")
	require.NoError(t, err)
	require.Contains(t, baseURL, "http://127.0.0.1:")
	require.NoError(t, proc.Stop(t.Context()))
}

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "sieve-helper-print-cwd" {
		wd, err := os.Getwd()
		if err != nil {
			os.Exit(2)
		}
		if _, err := os.Stdout.WriteString(wd); err != nil {
			os.Exit(2)
		}
		os.Exit(0)
	}
	if os.Getenv("SIEVE_HELPER_PROCESS") == "1" {
		if err := os.WriteFile("marker.txt", []byte(os.Getenv("SIEVE_HELPER_MARKER")), 0o600); err != nil {
			os.Exit(2)
		}
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, syscall.SIGTERM)
		if err := os.WriteFile("ready.txt", []byte("ready"), 0o600); err != nil {
			os.Exit(2)
		}
		timer := time.NewTimer(5 * time.Second)
		select {
		case <-sigCh:
			timer.Stop()
			os.Exit(0)
		case <-timer.C:
			os.Exit(3)
		}
	}
	os.Exit(m.Run())
}

func TestRealRuntimeOps_TestBinaryHelper(t *testing.T) {
	t.Parallel()
	exe, err := os.Executable()
	require.NoError(t, err)

	ops := newRealRuntimeOps()

	cmdDir := t.TempDir()
	out, err := ops.runCmd(t.Context(), cmdDir, exe, "sieve-helper-print-cwd")
	require.NoError(t, err)
	require.Equal(t, cmdDir, strings.TrimSpace(string(out)))

	procDir := t.TempDir()
	env := append(os.Environ(), "SIEVE_HELPER_PROCESS=1", "SIEVE_HELPER_MARKER=ok-marker")
	proc, err := ops.startProc(t.Context(), procDir, exe, env)
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		_, statErr := os.Stat(filepath.Join(procDir, "ready.txt"))
		return statErr == nil
	}, 2*time.Second, 10*time.Millisecond)

	rawMarker, err := os.ReadFile(filepath.Join(procDir, "marker.txt"))
	require.NoError(t, err)
	require.Equal(t, "ok-marker", string(rawMarker))
	require.NoError(t, proc.Stop(t.Context()))
}

type setupFailRuntimeOps struct {
	RuntimeOps

	apiProc        ProcessHandle
	worker1Proc    ProcessHandle
	worker2Err     error
	workerStartNum int
}

func (*setupFailRuntimeOps) BuildBinaries(context.Context, string) (string, string, func(), error) {
	return "api-bin", "worker-bin", func() {}, nil
}

func (o *setupFailRuntimeOps) StartAPI(context.Context, SuiteConfig, string) (string, ProcessHandle, error) {
	return "http://127.0.0.1:1", o.apiProc, nil
}

func (o *setupFailRuntimeOps) StartWorker(context.Context, SuiteConfig, string, string) (ProcessHandle, error) {
	o.workerStartNum++
	if o.workerStartNum == 1 {
		return o.worker1Proc, nil
	}
	return nil, o.worker2Err
}

func TestRunSuite_Worker2StartFailureKillsStartedHandles(t *testing.T) {
	t.Parallel()

	apiKilled := false
	worker1Killed := false
	ops := &setupFailRuntimeOps{
		apiProc: &fakeProc{killFn: func() error {
			apiKilled = true
			return errors.New("api kill failed")
		}},
		worker1Proc: &fakeProc{killFn: func() error {
			worker1Killed = true
			return errors.New("worker1 kill failed")
		}},
		worker2Err: errors.New("worker2 boot failed"),
	}

	report := RunSuite(t.Context(), SuiteConfig{
		deps: &suiteDeps{ops: ops},
	})
	require.Equal(t, SpecName, report.Spec)
	require.Equal(t, 1, report.FailedCount)
	require.Len(t, report.Scenarios, 1)
	require.Equal(t, "SETUP", report.Scenarios[0].ID)
	require.False(t, report.Scenarios[0].Passed)
	require.Contains(t, report.Scenarios[0].Detail, "worker2 boot failed")
	require.True(t, apiKilled)
	require.True(t, worker1Killed)
}

func TestRunSuite_DefaultDepsSetupFailure(t *testing.T) {
	t.Parallel()

	report := RunSuite(t.Context(), SuiteConfig{
		WorkspaceDir: filepath.Join(t.TempDir(), "nonexistent"),
	})
	require.Equal(t, SpecName, report.Spec)
	require.Equal(t, 1, report.FailedCount)
	require.Len(t, report.Scenarios, 1)
	require.Equal(t, "SETUP", report.Scenarios[0].ID)
	require.False(t, report.Scenarios[0].Passed)
}
