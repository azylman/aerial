package rrsi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestEvaluatorClient_CreateGetDelete(t *testing.T) {
	t.Parallel()

	var (
		mu      sync.Mutex
		created RunRequest
		deleted string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/runs":
			var req RunRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			created = req
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(RunStatus{
				ID:           req.ID,
				Phase:        "Running",
				ArtifactsDir: "/data/eval-artifacts/" + req.ID,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/runs/run-1":
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(RunStatus{
				ID:           "run-1",
				Phase:        "Succeeded",
				ArtifactsDir: "/data/eval-artifacts/run-1",
			})
		case r.Method == http.MethodDelete && r.URL.Path == "/runs/run-1":
			mu.Lock()
			deleted = "run-1"
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewEvaluatorClient(srv.URL+"/", srv.Client())
	ctx := context.Background()

	st, err := client.CreateRun(ctx, RunRequest{
		ID:         "run-1",
		Engine:     "agy",
		Mode:       "treatment",
		Domain:     "demo/pulse",
		GitRef:     "eval/cand-1",
		TimeoutSec: 600,
	})
	if err != nil {
		require.FailNowf(t, "test failed", "CreateRun: %v", err)
	}
	if st.ID != "run-1" || st.Phase != "Running" {
		require.FailNowf(t, "test failed", "unexpected CreateRun status: %+v", st)
	}
	mu.Lock()
	gotReq := created
	mu.Unlock()
	if gotReq.GitRef != "eval/cand-1" || gotReq.Engine != "agy" {
		require.FailNowf(t, "test failed", "unexpected posted request: %+v", gotReq)
	}

	got, err := client.GetRun(ctx, "run-1")
	if err != nil {
		require.FailNowf(t, "test failed", "GetRun: %v", err)
	}
	if !got.IsTerminal() || got.Phase != "Succeeded" {
		require.FailNowf(t, "test failed", "expected Succeeded terminal status, got %+v", got)
	}

	if err := client.DeleteRun(ctx, "run-1"); err != nil {
		require.FailNowf(t, "test failed", "DeleteRun: %v", err)
	}
	mu.Lock()
	gotDeleted := deleted
	mu.Unlock()
	if gotDeleted != "run-1" {
		require.FailNowf(t, "test failed", "expected delete for run-1, got %q", gotDeleted)
	}
}

func TestEvaluatorClient_ValidationGuards(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	emptyClient := NewEvaluatorClient("", nil)
	if _, err := emptyClient.CreateRun(ctx, RunRequest{}); err == nil || !strings.Contains(err.Error(), "base URL is required") {
		require.FailNowf(t, "test failed", "expected base URL required error on CreateRun, got %v", err)
	}
	if _, err := emptyClient.GetRun(ctx, "run-1"); err == nil || !strings.Contains(err.Error(), "base URL is required") {
		require.FailNowf(t, "test failed", "expected base URL required error on GetRun, got %v", err)
	}
	if err := emptyClient.DeleteRun(ctx, "run-1"); err == nil || !strings.Contains(err.Error(), "base URL is required") {
		require.FailNowf(t, "test failed", "expected base URL required error on DeleteRun, got %v", err)
	}

	client := NewEvaluatorClient("http://127.0.0.1:1", nil)
	if _, err := client.GetRun(ctx, ""); err == nil || !strings.Contains(err.Error(), "run_id is required") {
		require.FailNowf(t, "test failed", "expected run_id required error on GetRun, got %v", err)
	}
	if err := client.DeleteRun(ctx, ""); err == nil || !strings.Contains(err.Error(), "run_id is required") {
		require.FailNowf(t, "test failed", "expected run_id required error on DeleteRun, got %v", err)
	}
}

func TestEvaluatorClient_Errors(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/runs":
			w.WriteHeader(http.StatusBadRequest)
		case "/runs/bad-json":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("{invalid"))
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	ctx := context.Background()
	client := NewEvaluatorClient(srv.URL, srv.Client())
	if _, err := client.CreateRun(ctx, RunRequest{ID: "x"}); err == nil || !strings.Contains(err.Error(), "400") {
		require.FailNowf(t, "test failed", "expected 400 error on CreateRun, got %v", err)
	}
	if _, err := client.GetRun(ctx, "missing"); err == nil || !strings.Contains(err.Error(), "404") {
		require.FailNowf(t, "test failed", "expected 404 error on GetRun, got %v", err)
	}
	if _, err := client.GetRun(ctx, "bad-json"); err == nil {
		require.FailNow(t, "expected decode error on bad JSON response")
	}
	if err := client.DeleteRun(ctx, "missing"); err == nil || !strings.Contains(err.Error(), "404") {
		require.FailNowf(t, "test failed", "expected 404 error on DeleteRun, got %v", err)
	}
	if _, err := client.WaitRun(ctx, "missing"); err == nil {
		require.FailNow(t, "expected WaitRun error on 404")
	}
}

func TestEvaluatorClient_TransportAndDecodeErrors(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	closedSrv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedSrv.Close()
	closedClient := NewEvaluatorClient(closedSrv.URL, closedSrv.Client())
	if _, err := closedClient.CreateRun(ctx, RunRequest{ID: "x"}); err == nil {
		require.FailNow(t, "expected transport error on CreateRun")
	}
	if err := closedClient.DeleteRun(ctx, "x"); err == nil {
		require.FailNow(t, "expected transport error on DeleteRun")
	}
}

func TestEvaluatorClient_WaitRunBackoffAndCancel(t *testing.T) {
	t.Parallel()

	var (
		mu     sync.Mutex
		polls  int
		polled = make(chan struct{}, 1)
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		polls++
		n := polls
		mu.Unlock()
		if r.URL.Path == "/runs/run-never" {
			select {
			case polled <- struct{}{}:
			default:
			}
		}
		phase := "Running"
		if r.URL.Path == "/runs/run-ok" && n >= 3 {
			phase = "Succeeded"
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(RunStatus{
			ID:    strings.TrimPrefix(r.URL.Path, "/runs/"),
			Phase: phase,
		})
	}))
	defer srv.Close()

	client := NewEvaluatorClient(srv.URL, srv.Client())
	client.pollMin = time.Microsecond
	client.pollMax = 2 * time.Microsecond

	st, err := client.WaitRun(context.Background(), "run-ok")
	if err != nil {
		require.FailNowf(t, "test failed", "WaitRun: %v", err)
	}
	if st.Phase != "Succeeded" {
		require.FailNowf(t, "test failed", "expected Succeeded, got %q", st.Phase)
	}

	ctx, cancel := context.WithCancel(context.Background())
	waitClient := NewEvaluatorClient(srv.URL, srv.Client())
	waitClient.pollMin = time.Hour
	waitClient.pollMax = time.Hour
	go func() {
		<-polled
		cancel()
	}()
	if _, err := waitClient.WaitRun(ctx, "run-never"); !errors.Is(err, context.Canceled) {
		require.FailNowf(t, "test failed", "expected context.Canceled on cancelled context, got %v", err)
	}
}

func TestEvaluatorClient_WaitRunRetriesClientTimeout(t *testing.T) {
	t.Parallel()

	var (
		mu       sync.Mutex
		attempts int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		attempts++
		n := attempts
		mu.Unlock()
		if n == 1 {
			<-r.Context().Done()
			return
		}
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(RunStatus{
			ID:    strings.TrimPrefix(r.URL.Path, "/runs/"),
			Phase: "Succeeded",
		})
	}))
	defer srv.Close()

	httpClient := srv.Client()
	httpClient.Timeout = 20 * time.Millisecond
	client := NewEvaluatorClient(srv.URL, httpClient)
	client.pollMin = time.Millisecond
	client.pollMax = 2 * time.Millisecond

	st, err := client.WaitRun(context.Background(), "run-timeout")
	if err != nil {
		require.FailNowf(t, "test failed", "expected WaitRun to retry per-request client timeout, got %v", err)
	}
	if st.Phase != "Succeeded" {
		require.FailNowf(t, "test failed", "expected Succeeded, got %+v", st)
	}
	mu.Lock()
	gotAttempts := attempts
	mu.Unlock()
	if gotAttempts < 2 {
		require.FailNowf(t, "test failed", "expected at least 2 poll attempts, got %d", gotAttempts)
	}
}

func newBodyCaptureLauncherServer(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var (
		mu     sync.Mutex
		bodies []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			raw, err := io.ReadAll(r.Body)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			bodies = append(bodies, string(raw))
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(RunStatus{ID: "r1", Phase: "Succeeded"})
		case http.MethodGet:
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(RunStatus{ID: "r1", Phase: "Succeeded"})
		}
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), bodies...)
	}
}

func TestRunMatrix_ModelSerialization(t *testing.T) {
	t.Parallel()

	srv, getBodies := newBodyCaptureLauncherServer(t)

	client := NewEvaluatorClient(srv.URL, srv.Client())
	client.pollMin = time.Microsecond
	client.pollMax = 2 * time.Microsecond

	if _, err := RunMatrix(context.Background(), client, MatrixConfig{
		Domain:  "demo/pulse",
		Engines: []string{"agy"},
		Model:   "gemini-3-pro",
	}); err != nil {
		require.FailNowf(t, "test failed", "RunMatrix with model: %v", err)
	}

	got := getBodies()
	if len(got) != 1 {
		require.FailNowf(t, "test failed", "expected 1 POST body, got %d", len(got))
	}
	if !strings.Contains(got[0], `"model":"gemini-3-pro"`) {
		require.FailNowf(t, "test failed", "expected model in POST body, got %s", got[0])
	}
}

func TestRunMatrix_FullFourEngineNoFastFail(t *testing.T) {
	t.Parallel()

	var (
		mu        sync.Mutex
		created   = make(map[string]RunRequest)
		deleted   = make(map[string]bool)
		pollCount = make(map[string]int)
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/runs":
			var req RunRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			created[req.Engine] = req
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(RunStatus{
				ID:           req.ID,
				Phase:        "Pending",
				ArtifactsDir: "/data/eval-artifacts/group/" + req.Engine + "-" + req.Mode,
			})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/runs/"):
			runID := strings.TrimPrefix(r.URL.Path, "/runs/")
			mu.Lock()
			pollCount[runID]++
			n := pollCount[runID]
			mu.Unlock()
			if n == 1 && strings.HasSuffix(runID, "-agy") {
				// Transient 500 on first poll for agy must be retried.
				http.Error(w, "temporary error", http.StatusInternalServerError)
				return
			}
			phase := "Running"
			if n >= 2 {
				if strings.HasSuffix(runID, "-codex") {
					phase = "Failed"
				} else {
					phase = "Succeeded"
				}
			}
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(RunStatus{
				ID:           runID,
				Phase:        phase,
				ArtifactsDir: "/data/eval-artifacts/group/" + runID,
			})
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/runs/"):
			runID := strings.TrimPrefix(r.URL.Path, "/runs/")
			mu.Lock()
			deleted[runID] = true
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Error(w, "not found", http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewEvaluatorClient(srv.URL, srv.Client())
	client.pollMin = time.Microsecond
	client.pollMax = 2 * time.Microsecond

	res, err := RunMatrix(context.Background(), client, MatrixConfig{
		RunPrefix:      "cand_1",
		Domain:         "demo/pulse",
		GitRef:         "eval/cand-1",
		MaxConcurrency: 2,
		Cleanup:        true,
	})
	if err != nil {
		require.FailNowf(t, "test failed", "RunMatrix: %v", err)
	}
	if len(res.Statuses) != 4 {
		require.FailNowf(t, "test failed", "expected 4 engine statuses, got %d", len(res.Statuses))
	}
	if res.Statuses["codex"].Phase != "Failed" {
		require.FailNowf(t, "test failed", "expected codex Failed status recorded without fast-fail, got %+v", res.Statuses["codex"])
	}
	for _, eng := range []string{"agy", "claude", "muse"} {
		if res.Statuses[eng].Phase != "Succeeded" {
			require.FailNowf(t, "test failed", "expected %s Succeeded, got %+v", eng, res.Statuses[eng])
		}
	}
	mu.Lock()
	delCount := len(deleted)
	assertMatrixRequests(t, created, res)
	mu.Unlock()
	if delCount != 4 {
		require.FailNowf(t, "test failed", "expected 4 cleanup DELETE calls, got %d", delCount)
	}
}

func assertMatrixRequests(t *testing.T, created map[string]RunRequest, res MatrixResult) {
	t.Helper()
	for _, eng := range DefaultEngines {
		req, ok := created[eng]
		if !ok {
			require.FailNowf(t, "test failed", "missing POST /runs request for engine %s", eng)
		}
		if req.GitRef != "eval/cand-1" || req.Domain != "demo/pulse" || req.Mode != "treatment" || req.TimeoutSec != 1800 {
			require.FailNowf(t, "test failed", "unexpected POST /runs request for %s: %+v", eng, req)
		}
		wantDir := "/data/eval-artifacts/group/cand-1-" + eng
		if res.ArtifactDirs[eng] != wantDir {
			require.FailNowf(t, "test failed", "ArtifactDirs[%s] = %q, want %q", eng, res.ArtifactDirs[eng], wantDir)
		}
	}
}

func TestRunMatrix_JoinsCleanupErrorsOnFailure(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(RunStatus{ID: "rrsi-agy", Phase: "Running"})
		case http.MethodGet:
			http.Error(w, "not found", http.StatusNotFound)
		case http.MethodDelete:
			http.Error(w, "delete failed", http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	client := NewEvaluatorClient(srv.URL, srv.Client())
	client.pollMin = time.Microsecond
	client.pollMax = 2 * time.Microsecond

	_, err := RunMatrix(context.Background(), client, MatrixConfig{
		Domain:  "demo/pulse",
		Engines: []string{"agy"},
		Cleanup: true,
	})
	if err == nil {
		require.FailNow(t, "expected joined error on poll + cleanup failure")
	}
	if !strings.Contains(err.Error(), "404") || !strings.Contains(err.Error(), "delete rrsi-agy") {
		require.FailNowf(t, "test failed", "expected both poll 404 and cleanup error in joined error, got %v", err)
	}
}

func TestRunMatrix_ValidationAndBuildRunID(t *testing.T) {
	t.Parallel()

	client := NewEvaluatorClient("http://127.0.0.1:1", nil)
	if _, err := RunMatrix(context.Background(), nil, MatrixConfig{Domain: "demo/pulse"}); err == nil || !strings.Contains(err.Error(), "evaluator client is required") {
		require.FailNowf(t, "test failed", "expected launcher client required error, got %v", err)
	}
	if _, err := RunMatrix(context.Background(), client, MatrixConfig{}); err == nil || !strings.Contains(err.Error(), "domain is required") {
		require.FailNowf(t, "test failed", "expected spec required error, got %v", err)
	}

	tests := []struct {
		name   string
		prefix string
		engine string
		want   string
	}{
		{name: "normal", prefix: "cand-1", engine: "agy", want: "cand-1-agy"},
		{name: "sanitize", prefix: "Cand_1/foo", engine: "claude", want: "cand-1-foo-claude"},
		{name: "truncate_preserves_engine", prefix: strings.Repeat("a", 50), engine: "muse", want: strings.Repeat("a", 36) + "-muse"},
		{name: "empty_symbols", prefix: "___", engine: "___", want: "rrsi"},
		{name: "long_prefix_empty_engine", prefix: strings.Repeat("b", 50), engine: "", want: strings.Repeat("b", 41)},
		{name: "long_engine_only", prefix: "cand", engine: strings.Repeat("c", 50), want: strings.Repeat("c", 41)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := buildMatrixRunID(tc.prefix, tc.engine); got != tc.want {
				require.FailNowf(t, "test failed", "buildMatrixRunID(%q, %q) = %q, want %q", tc.prefix, tc.engine, got, tc.want)
			}
		})
	}

	// Matrix error propagation on CreateRun failure.
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(errSrv.Close)
	if _, err := RunMatrix(context.Background(), NewEvaluatorClient(errSrv.URL, errSrv.Client()), MatrixConfig{
		Domain:  "demo/pulse",
		Engines: []string{"agy"},
	}); err == nil || !strings.Contains(err.Error(), "create run for engine agy") {
		require.FailNowf(t, "test failed", "expected CreateRun error for engine agy, got %v", err)
	}
}
