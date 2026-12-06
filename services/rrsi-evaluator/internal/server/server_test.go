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

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/rrsi-evaluator/internal/kube"
	"github.com/azylman/aerial/services/rrsi-evaluator/internal/model"
	"github.com/azylman/aerial/services/rrsi-evaluator/internal/server"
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

	require.Equal(t, http.StatusOK, rec.Code, "status")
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
			body:       `{"run_id":"run-01","engine":"claude","mode":"treatment","domain":"system-design-resilience/pulse","timeout_seconds":600}`,
			wantStatus: http.StatusCreated,
		},
		{
			name:       "valid create with arbitrary runner_image returns 201",
			body:       `{"run_id":"run-02","engine":"claude","mode":"treatment","domain":"writing-go/anvil","runner_image":"localhost:5000/custom/trial:v1","timeout_seconds":600}`,
			wantStatus: http.StatusCreated,
		},
		{
			name:       "unknown field returns 400",
			body:       `{"run_id":"run-01","engine":"claude","mode":"treatment","domain":"system-design-resilience/pulse","timeout_seconds":600,"image":"evil:latest"}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "invalid domain traversal returns 400",
			body:       `{"run_id":"run-01","engine":"claude","mode":"treatment","domain":"../etc/passwd","timeout_seconds":600}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "trailing json tokens returns 400",
			body:       `{"run_id":"run-01","engine":"claude","mode":"treatment","domain":"system-design-resilience/pulse","timeout_seconds":600}{"extra":1}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "unauthorized runner_image returns 400",
			body:       `{"run_id":"run-01","engine":"claude","mode":"treatment","domain":"system-design-resilience/pulse","runner_image":"evil.example.com/attacker/root:latest","timeout_seconds":600}`,
			createErr:  kube.ErrRunnerImageNotAllowed,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "unauthorized domain_image returns 400",
			body:       `{"run_id":"run-01","engine":"claude","mode":"treatment","domain":"system-design-resilience/pulse","domain_image":"evil.example.com/attacker/domain:latest","timeout_seconds":600}`,
			createErr:  kube.ErrDomainImageNotAllowed,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "duplicate run returns 409",
			body:       `{"run_id":"run-01","engine":"claude","mode":"treatment","domain":"system-design-resilience/pulse","timeout_seconds":600}`,
			createErr:  kube.ErrAlreadyExists,
			wantStatus: http.StatusConflict,
		},
		{
			name:       "backend error returns 500",
			body:       `{"run_id":"run-01","engine":"claude","mode":"treatment","domain":"system-design-resilience/pulse","timeout_seconds":600}`,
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
						JobName:      "rrsi-" + req.RunID,
						Phase:        "Pending",
						ArtifactsDir: "/artifacts/" + req.RunID + "/" + req.Engine + "-" + req.Mode,
					}, nil
				},
			}
			h := newTestServer(client)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/runs", bytes.NewBufferString(tc.body))
			h.ServeHTTP(rec, req)

			require.Equal(t, tc.wantStatus, rec.Code, "status (body=%s)", rec.Body.String())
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
				JobName:      "rrsi-" + runID,
				Phase:        "Running",
				PodName:      "rrsi-" + runID + "-xyz",
				ArtifactsDir: "/artifacts/" + runID + "/claude-treatment",
				LogTail:      "line1\n",
			}, nil
		},
	}
	h := newTestServer(client)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs/run-01?tail=9999", http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code, "status")
	require.Equal(t, model.MaxLogTailLines, capturedTail, "tailLines")
	var got model.RunStatus
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&got), "decode response")
	require.Equal(t, "line1\n", got.LogTail, "LogTail")

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs/missing-01", http.NoBody))
	require.Equal(t, http.StatusNotFound, rec.Code, "status")

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs/run-01?tail=-5", http.NoBody))
	require.Equal(t, http.StatusBadRequest, rec.Code, "status")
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
	require.Equal(t, http.StatusNoContent, rec.Code, "status")

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/runs/missing-01", http.NoBody))
	require.Equal(t, http.StatusNotFound, rec.Code, "status")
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
	h := server.New(client, nil).Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs/INVALID", http.NoBody))
	require.Equal(t, http.StatusBadRequest, rec.Code, "GET invalid id status")

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/runs/run-01", http.NoBody))
	require.Equal(t, http.StatusInternalServerError, rec.Code, "GET backend error status")

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/runs/INVALID", http.NoBody))
	require.Equal(t, http.StatusBadRequest, rec.Code, "DELETE invalid id status")

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/runs/run-01", http.NoBody))
	require.Equal(t, http.StatusInternalServerError, rec.Code, "DELETE backend error status")
}
