package evolve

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
)

func TestLauncherClient_CreateGetDelete(t *testing.T) {
	t.Parallel()

	var (
		mu      sync.Mutex
		created LauncherRunRequest
		deleted string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/runs":
			var req LauncherRunRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			created = req
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(LauncherRunStatus{
				ID:           req.ID,
				Phase:        "Running",
				ArtifactsDir: "/data/eval-artifacts/" + req.ID,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/runs/run-1":
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(LauncherRunStatus{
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

	client := NewLauncherClient(srv.URL+"/", srv.Client())
	ctx := context.Background()

	st, err := client.CreateRun(ctx, LauncherRunRequest{
		ID:         "run-1",
		Engine:     "agy",
		Mode:       "treatment",
		Spec:       "evals/specs/demo.md",
		Skill:      "demo",
		GitRef:     "eval/cand-1",
		Grader:     "pulse-chaos",
		TimeoutSec: 600,
	})
	if err != nil {
		t.Fatalf("CreateRun: %v", err)
	}
	if st.ID != "run-1" || st.Phase != "Running" {
		t.Fatalf("unexpected CreateRun status: %+v", st)
	}
	mu.Lock()
	gotReq := created
	mu.Unlock()
	if gotReq.GitRef != "eval/cand-1" || gotReq.Engine != "agy" {
		t.Fatalf("unexpected posted request: %+v", gotReq)
	}

	got, err := client.GetRun(ctx, "run-1")
	if err != nil {
		t.Fatalf("GetRun: %v", err)
	}
	if !got.IsTerminal() || got.Phase != "Succeeded" {
		t.Fatalf("expected Succeeded terminal status, got %+v", got)
	}

	if err := client.DeleteRun(ctx, "run-1"); err != nil {
		t.Fatalf("DeleteRun: %v", err)
	}
	mu.Lock()
	gotDeleted := deleted
	mu.Unlock()
	if gotDeleted != "run-1" {
		t.Fatalf("expected delete for run-1, got %q", gotDeleted)
	}
}

func TestLauncherClient_ValidationGuards(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	emptyClient := NewLauncherClient("", nil)
	if _, err := emptyClient.CreateRun(ctx, LauncherRunRequest{}); err == nil || !strings.Contains(err.Error(), "base URL is required") {
		t.Fatalf("expected base URL required error on CreateRun, got %v", err)
	}
	if _, err := emptyClient.GetRun(ctx, "run-1"); err == nil || !strings.Contains(err.Error(), "base URL is required") {
		t.Fatalf("expected base URL required error on GetRun, got %v", err)
	}
	if err := emptyClient.DeleteRun(ctx, "run-1"); err == nil || !strings.Contains(err.Error(), "base URL is required") {
		t.Fatalf("expected base URL required error on DeleteRun, got %v", err)
	}

	client := NewLauncherClient("http://127.0.0.1:1", nil)
	if _, err := client.GetRun(ctx, ""); err == nil || !strings.Contains(err.Error(), "run_id is required") {
		t.Fatalf("expected run_id required error on GetRun, got %v", err)
	}
	if err := client.DeleteRun(ctx, ""); err == nil || !strings.Contains(err.Error(), "run_id is required") {
		t.Fatalf("expected run_id required error on DeleteRun, got %v", err)
	}
}

func TestLauncherClient_Errors(t *testing.T) {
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
	client := NewLauncherClient(srv.URL, srv.Client())
	if _, err := client.CreateRun(ctx, LauncherRunRequest{ID: "x"}); err == nil || !strings.Contains(err.Error(), "400") {
		t.Fatalf("expected 400 error on CreateRun, got %v", err)
	}
	if _, err := client.GetRun(ctx, "missing"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("expected 404 error on GetRun, got %v", err)
	}
	if _, err := client.GetRun(ctx, "bad-json"); err == nil {
		t.Fatal("expected decode error on bad JSON response")
	}
	if err := client.DeleteRun(ctx, "missing"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("expected 404 error on DeleteRun, got %v", err)
	}
	if _, err := client.WaitRun(ctx, "missing"); err == nil {
		t.Fatal("expected WaitRun error on 404")
	}
}

func TestLauncherClient_TransportAndDecodeErrors(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	closedSrv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	closedSrv.Close()
	closedClient := NewLauncherClient(closedSrv.URL, closedSrv.Client())
	if _, err := closedClient.CreateRun(ctx, LauncherRunRequest{ID: "x"}); err == nil {
		t.Fatal("expected transport error on CreateRun")
	}
	if err := closedClient.DeleteRun(ctx, "x"); err == nil {
		t.Fatal("expected transport error on DeleteRun")
	}
}

func TestLauncherClient_WaitRunBackoffAndCancel(t *testing.T) {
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
		_ = json.NewEncoder(w).Encode(LauncherRunStatus{
			ID:    strings.TrimPrefix(r.URL.Path, "/runs/"),
			Phase: phase,
		})
	}))
	defer srv.Close()

	client := NewLauncherClient(srv.URL, srv.Client())
	client.pollMin = time.Microsecond
	client.pollMax = 2 * time.Microsecond

	st, err := client.WaitRun(context.Background(), "run-ok")
	if err != nil {
		t.Fatalf("WaitRun: %v", err)
	}
	if st.Phase != "Succeeded" {
		t.Fatalf("expected Succeeded, got %q", st.Phase)
	}

	ctx, cancel := context.WithCancel(context.Background())
	waitClient := NewLauncherClient(srv.URL, srv.Client())
	waitClient.pollMin = time.Hour
	waitClient.pollMax = time.Hour
	go func() {
		<-polled
		cancel()
	}()
	if _, err := waitClient.WaitRun(ctx, "run-never"); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled on cancelled context, got %v", err)
	}
}

func TestLauncherClient_WaitRunRetriesClientTimeout(t *testing.T) {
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
		_ = json.NewEncoder(w).Encode(LauncherRunStatus{
			ID:    strings.TrimPrefix(r.URL.Path, "/runs/"),
			Phase: "Succeeded",
		})
	}))
	defer srv.Close()

	httpClient := srv.Client()
	httpClient.Timeout = 20 * time.Millisecond
	client := NewLauncherClient(srv.URL, httpClient)
	client.pollMin = time.Millisecond
	client.pollMax = 2 * time.Millisecond

	st, err := client.WaitRun(context.Background(), "run-timeout")
	if err != nil {
		t.Fatalf("expected WaitRun to retry per-request client timeout, got %v", err)
	}
	if st.Phase != "Succeeded" {
		t.Fatalf("expected Succeeded, got %+v", st)
	}
	mu.Lock()
	gotAttempts := attempts
	mu.Unlock()
	if gotAttempts < 2 {
		t.Fatalf("expected at least 2 poll attempts, got %d", gotAttempts)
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
			_ = json.NewEncoder(w).Encode(LauncherRunStatus{ID: "r1", Phase: "Succeeded"})
		case http.MethodGet:
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(LauncherRunStatus{ID: "r1", Phase: "Succeeded"})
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

	client := NewLauncherClient(srv.URL, srv.Client())
	client.pollMin = time.Microsecond
	client.pollMax = 2 * time.Microsecond

	if _, err := RunMatrix(context.Background(), client, MatrixConfig{
		Spec:    "evals/specs/demo.md",
		Engines: []string{"agy"},
		Model:   "gemini-3-pro",
	}); err != nil {
		t.Fatalf("RunMatrix with model: %v", err)
	}

	got := getBodies()
	if len(got) != 1 {
		t.Fatalf("expected 1 POST body, got %d", len(got))
	}
	if !strings.Contains(got[0], `"model":"gemini-3-pro"`) {
		t.Fatalf("expected model in POST body, got %s", got[0])
	}
}

func TestRunMatrix_BrownfieldFieldsSerialization(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		seedDir        string
		promptFile     string
		wantSeedDir    bool
		wantPromptFile bool
	}{
		{
			name:           "set_included",
			seedDir:        "06-ledgerline/seed",
			promptFile:     "06-ledgerline/prompt.md",
			wantSeedDir:    true,
			wantPromptFile: true,
		},
		{
			name:           "empty_omitted",
			seedDir:        "",
			promptFile:     "",
			wantSeedDir:    false,
			wantPromptFile: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv, getBodies := newBodyCaptureLauncherServer(t)

			client := NewLauncherClient(srv.URL, srv.Client())
			client.pollMin = time.Microsecond
			client.pollMax = 2 * time.Microsecond

			if _, err := RunMatrix(context.Background(), client, MatrixConfig{
				Spec:       "06-ledgerline/spec.md",
				Engines:    []string{"agy"},
				SeedDir:    tc.seedDir,
				PromptFile: tc.promptFile,
			}); err != nil {
				t.Fatalf("RunMatrix: %v", err)
			}

			got := getBodies()
			if len(got) != 1 {
				t.Fatalf("expected 1 POST body, got %d", len(got))
			}

			var decoded map[string]any
			if err := json.Unmarshal([]byte(got[0]), &decoded); err != nil {
				t.Fatalf("unmarshal POST body: %v", err)
			}
			gotSeed, hasSeed := decoded["seed_dir"]
			if hasSeed != tc.wantSeedDir || (tc.wantSeedDir && gotSeed != tc.seedDir) {
				t.Fatalf("seed_dir = (%v, %v), want (%v, %q); body=%s", gotSeed, hasSeed, tc.wantSeedDir, tc.seedDir, got[0])
			}
			gotPrompt, hasPrompt := decoded["prompt_file"]
			if hasPrompt != tc.wantPromptFile || (tc.wantPromptFile && gotPrompt != tc.promptFile) {
				t.Fatalf("prompt_file = (%v, %v), want (%v, %q); body=%s", gotPrompt, hasPrompt, tc.wantPromptFile, tc.promptFile, got[0])
			}
		})
	}
}

func TestRunMatrix_FullFourEngineNoFastFail(t *testing.T) {
	t.Parallel()

	var (
		mu        sync.Mutex
		created   = make(map[string]LauncherRunRequest)
		deleted   = make(map[string]bool)
		pollCount = make(map[string]int)
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/runs":
			var req LauncherRunRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			created[req.Engine] = req
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(LauncherRunStatus{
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
			_ = json.NewEncoder(w).Encode(LauncherRunStatus{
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

	client := NewLauncherClient(srv.URL, srv.Client())
	client.pollMin = time.Microsecond
	client.pollMax = 2 * time.Microsecond

	res, err := RunMatrix(context.Background(), client, MatrixConfig{
		RunPrefix:      "cand_1",
		Spec:           "evals/specs/demo.md",
		Skill:          "demo",
		GitRef:         "eval/cand-1",
		Grader:         "pulse-chaos",
		MaxConcurrency: 2,
		Cleanup:        true,
	})
	if err != nil {
		t.Fatalf("RunMatrix: %v", err)
	}
	if len(res.Statuses) != 4 {
		t.Fatalf("expected 4 engine statuses, got %d", len(res.Statuses))
	}
	if res.Statuses["codex"].Phase != "Failed" {
		t.Fatalf("expected codex Failed status recorded without fast-fail, got %+v", res.Statuses["codex"])
	}
	for _, eng := range []string{"agy", "claude", "muse"} {
		if res.Statuses[eng].Phase != "Succeeded" {
			t.Fatalf("expected %s Succeeded, got %+v", eng, res.Statuses[eng])
		}
	}
	mu.Lock()
	delCount := len(deleted)
	assertMatrixRequests(t, created, res)
	mu.Unlock()
	if delCount != 4 {
		t.Fatalf("expected 4 cleanup DELETE calls, got %d", delCount)
	}
}

func assertMatrixRequests(t *testing.T, created map[string]LauncherRunRequest, res MatrixResult) {
	t.Helper()
	for _, eng := range DefaultEngines {
		req, ok := created[eng]
		if !ok {
			t.Fatalf("missing POST /runs request for engine %s", eng)
		}
		if req.GitRef != "eval/cand-1" || req.Skill != "demo" || req.Grader != "pulse-chaos" ||
			req.Spec != "evals/specs/demo.md" || req.Mode != "treatment" || req.TimeoutSec != 1800 {
			t.Fatalf("unexpected POST /runs request for %s: %+v", eng, req)
		}
		wantDir := "/data/eval-artifacts/group/cand-1-" + eng
		if res.ArtifactDirs[eng] != wantDir {
			t.Fatalf("ArtifactDirs[%s] = %q, want %q", eng, res.ArtifactDirs[eng], wantDir)
		}
	}
}

func TestRunMatrix_JoinsCleanupErrorsOnFailure(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(LauncherRunStatus{ID: "evolve-agy", Phase: "Running"})
		case http.MethodGet:
			http.Error(w, "not found", http.StatusNotFound)
		case http.MethodDelete:
			http.Error(w, "delete failed", http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	client := NewLauncherClient(srv.URL, srv.Client())
	client.pollMin = time.Microsecond
	client.pollMax = 2 * time.Microsecond

	_, err := RunMatrix(context.Background(), client, MatrixConfig{
		Spec:    "evals/specs/demo.md",
		Engines: []string{"agy"},
		Cleanup: true,
	})
	if err == nil {
		t.Fatal("expected joined error on poll + cleanup failure")
	}
	if !strings.Contains(err.Error(), "404") || !strings.Contains(err.Error(), "delete evolve-agy") {
		t.Fatalf("expected both poll 404 and cleanup error in joined error, got %v", err)
	}
}

func TestRunMatrix_ValidationAndBuildRunID(t *testing.T) {
	t.Parallel()

	client := NewLauncherClient("http://127.0.0.1:1", nil)
	if _, err := RunMatrix(context.Background(), nil, MatrixConfig{Spec: "evals/specs/demo.md"}); err == nil || !strings.Contains(err.Error(), "launcher client is required") {
		t.Fatalf("expected launcher client required error, got %v", err)
	}
	if _, err := RunMatrix(context.Background(), client, MatrixConfig{}); err == nil || !strings.Contains(err.Error(), "spec is required") {
		t.Fatalf("expected spec required error, got %v", err)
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
		{name: "empty_symbols", prefix: "___", engine: "___", want: "evolve"},
		{name: "long_prefix_empty_engine", prefix: strings.Repeat("b", 50), engine: "", want: strings.Repeat("b", 41)},
		{name: "long_engine_only", prefix: "cand", engine: strings.Repeat("c", 50), want: strings.Repeat("c", 41)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := buildMatrixRunID(tc.prefix, tc.engine); got != tc.want {
				t.Fatalf("buildMatrixRunID(%q, %q) = %q, want %q", tc.prefix, tc.engine, got, tc.want)
			}
		})
	}

	// Matrix error propagation on CreateRun failure.
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(errSrv.Close)
	if _, err := RunMatrix(context.Background(), NewLauncherClient(errSrv.URL, errSrv.Client()), MatrixConfig{
		Spec:    "evals/specs/demo.md",
		Engines: []string{"agy"},
	}); err == nil || !strings.Contains(err.Error(), "create run for engine agy") {
		t.Fatalf("expected CreateRun error for engine agy, got %v", err)
	}
}
