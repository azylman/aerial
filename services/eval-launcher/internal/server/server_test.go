package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/azylman/aerial/services/eval-launcher/internal/kube"
	"github.com/azylman/aerial/services/eval-launcher/internal/model"
	"github.com/azylman/aerial/services/eval-launcher/internal/server"
)

type stubJobClient struct {
	createFn func(ctx context.Context, req model.RunRequest) (model.RunStatus, error)
	getFn    func(ctx context.Context, runID string, tailLines int) (model.RunStatus, error)
	deleteFn func(ctx context.Context, runID string) error
}

func (s *stubJobClient) CreateRun(ctx context.Context, req model.RunRequest) (model.RunStatus, error) {
	return s.createFn(ctx, req)
}

func (s *stubJobClient) GetRun(ctx context.Context, runID string, tailLines int) (model.RunStatus, error) {
	return s.getFn(ctx, runID, tailLines)
}

func (s *stubJobClient) DeleteRun(ctx context.Context, runID string) error {
	return s.deleteFn(ctx, runID)
}

func newTestServer(client kube.JobClient) http.Handler {
	logger := slog.New(slog.DiscardHandler)
	return server.New(client, logger).Handler()
}

func TestServer_Healthz(t *testing.T) {
	t.Parallel()

	h := newTestServer(&stubJobClient{})
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/healthz", http.NoBody)
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

func TestServer_CreateRun(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		body       string
		createErr  error
		wantStatus int
	}{
		{
			name:       "valid create returns 201",
			body:       `{"run_id":"run-01","engine":"claude","mode":"treatment","spec":"evals/specs/pulse/requirements.md","timeout_seconds":600}`,
			wantStatus: http.StatusCreated,
		},
		{
			name:       "unknown field returns 400",
			body:       `{"run_id":"run-01","engine":"claude","mode":"treatment","spec":"evals/specs/pulse/requirements.md","timeout_seconds":600,"image":"evil:latest"}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "invalid spec traversal returns 400",
			body:       `{"run_id":"run-01","engine":"claude","mode":"treatment","spec":"evals/specs/../../etc/passwd","timeout_seconds":600}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "trailing json tokens returns 400",
			body:       `{"run_id":"run-01","engine":"claude","mode":"treatment","spec":"evals/specs/pulse/requirements.md","timeout_seconds":600}{"extra":1}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "duplicate run returns 409",
			body:       `{"run_id":"run-01","engine":"claude","mode":"treatment","spec":"evals/specs/pulse/requirements.md","timeout_seconds":600}`,
			createErr:  kube.ErrAlreadyExists,
			wantStatus: http.StatusConflict,
		},
		{
			name:       "backend error returns 500",
			body:       `{"run_id":"run-01","engine":"claude","mode":"treatment","spec":"evals/specs/pulse/requirements.md","timeout_seconds":600}`,
			createErr:  errors.New("apiserver unavailable"),
			wantStatus: http.StatusInternalServerError,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client := &stubJobClient{
				createFn: func(_ context.Context, req model.RunRequest) (model.RunStatus, error) {
					if tc.createErr != nil {
						return model.RunStatus{}, tc.createErr
					}
					return model.RunStatus{
						RunID:        req.RunID,
						JobName:      "eval-" + req.RunID,
						Phase:        "Pending",
						ArtifactsDir: "/artifacts/" + req.RunID + "/" + req.Engine + "-" + req.Mode,
					}, nil
				},
			}
			h := newTestServer(client)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/runs", bytes.NewBufferString(tc.body))
			h.ServeHTTP(rec, req)

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body=%s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}
}

func TestServer_GetRun(t *testing.T) {
	t.Parallel()

	var capturedTail int
	client := &stubJobClient{
		getFn: func(_ context.Context, runID string, tailLines int) (model.RunStatus, error) {
			capturedTail = tailLines
			if runID == "missing-01" {
				return model.RunStatus{}, kube.ErrNotFound
			}
			return model.RunStatus{
				RunID:        runID,
				JobName:      "eval-" + runID,
				Phase:        "Running",
				PodName:      "eval-" + runID + "-xyz",
				ArtifactsDir: "/artifacts/" + runID + "/claude-treatment",
				LogTail:      "line1\n",
			}, nil
		},
	}
	h := newTestServer(client)

	// Valid request with tail > 500 is capped at 500.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs/run-01?tail=9999", http.NoBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if capturedTail != model.MaxLogTailLines {
		t.Fatalf("tailLines = %d, want %d", capturedTail, model.MaxLogTailLines)
	}
	var got model.RunStatus
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if got.LogTail != "line1\n" {
		t.Fatalf("LogTail = %q, want %q", got.LogTail, "line1\n")
	}

	// Missing run returns 404.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs/missing-01", http.NoBody))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}

	// Invalid tail returns 400.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs/run-01?tail=-5", http.NoBody))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", rec.Code)
	}
}

func TestServer_DeleteRun(t *testing.T) {
	t.Parallel()

	client := &stubJobClient{
		deleteFn: func(_ context.Context, runID string) error {
			if runID == "missing-01" {
				return kube.ErrNotFound
			}
			return nil
		},
	}
	h := newTestServer(client)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/runs/run-01", http.NoBody))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/runs/missing-01", http.NoBody))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func TestServer_InvalidRunIDAndBackendErrors(t *testing.T) {
	t.Parallel()

	client := &stubJobClient{
		getFn: func(_ context.Context, _ string, _ int) (model.RunStatus, error) {
			return model.RunStatus{}, errors.New("boom")
		},
		deleteFn: func(_ context.Context, _ string) error {
			return errors.New("boom")
		},
	}
	// Passing nil logger exercises default logger fallback.
	h := server.New(client, nil).Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs/INVALID", http.NoBody))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("GET invalid id status = %d, want 400", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs/run-01", http.NoBody))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("GET backend error status = %d, want 500", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/runs/INVALID", http.NoBody))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("DELETE invalid id status = %d, want 400", rec.Code)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/runs/run-01", http.NoBody))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("DELETE backend error status = %d, want 500", rec.Code)
	}
}
