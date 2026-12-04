package server

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/azylman/aerial/services/rrsi-evaluator/internal/kube"
	"github.com/azylman/aerial/services/rrsi-evaluator/internal/model"
)

const maxRequestBodyBytes = 64 * 1024

// Server exposes the stateless rrsi-evaluator HTTP API.
type Server struct {
	client kube.JobClient
	logger *slog.Logger
}

// New constructs a Server with explicit JobClient and logger dependencies.
func New(client kube.JobClient, logger *slog.Logger) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	return &Server{
		client: client,
		logger: logger,
	}
}

// Handler returns the HTTP mux for rrsi-evaluator.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealthz)
	mux.HandleFunc("POST /runs", s.handleCreateRun)
	mux.HandleFunc("GET /runs/{id}", s.handleGetRun)
	mux.HandleFunc("DELETE /runs/{id}", s.handleDeleteRun)
	return mux
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	s.writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleCreateRun(w http.ResponseWriter, r *http.Request) {
	req, errMsg := decodeRunRequest(r)
	if errMsg != "" {
		s.writeError(w, http.StatusBadRequest, errMsg)
		return
	}
	status, err := s.client.CreateRun(r.Context(), req)
	if err != nil {
		if errors.Is(err, kube.ErrRunnerImageNotAllowed) || errors.Is(err, kube.ErrDomainImageNotAllowed) {
			s.writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		if errors.Is(err, kube.ErrAlreadyExists) {
			s.writeError(w, http.StatusConflict, err.Error())
			return
		}
		s.logger.ErrorContext(r.Context(), "create rrsi run failed", "run_id", req.RunID, "error", err)
		s.writeError(w, http.StatusInternalServerError, "failed to create rrsi run")
		return
	}
	s.writeJSON(w, http.StatusCreated, status)
}

func decodeRunRequest(r *http.Request) (model.RunRequest, string) {
	defer r.Body.Close()

	dec := json.NewDecoder(io.LimitReader(r.Body, maxRequestBodyBytes))
	dec.DisallowUnknownFields()

	var req model.RunRequest
	if err := dec.Decode(&req); err != nil {
		return model.RunRequest{}, "invalid JSON request body: " + err.Error()
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return model.RunRequest{}, "request body must contain a single JSON object"
	}
	if err := req.Validate(); err != nil {
		return model.RunRequest{}, err.Error()
	}
	return req, ""
}

func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	runID := r.PathValue("id")
	if err := model.ValidateRunID(runID); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	tailLines, errMsg := parseTailParam(r)
	if errMsg != "" {
		s.writeError(w, http.StatusBadRequest, errMsg)
		return
	}
	status, err := s.client.GetRun(r.Context(), runID, tailLines)
	if err != nil {
		if errors.Is(err, kube.ErrNotFound) {
			s.writeError(w, http.StatusNotFound, err.Error())
			return
		}
		s.logger.ErrorContext(r.Context(), "get rrsi run failed", "run_id", runID, "error", err)
		s.writeError(w, http.StatusInternalServerError, "failed to get rrsi run")
		return
	}
	s.writeJSON(w, http.StatusOK, status)
}

func parseTailParam(r *http.Request) (int, string) {
	rawTail := r.URL.Query().Get("tail")
	if rawTail == "" {
		return 0, ""
	}
	n, err := strconv.Atoi(rawTail)
	if err != nil || n < 0 {
		return 0, "tail must be a non-negative integer"
	}
	return min(n, model.MaxLogTailLines), ""
}

func (s *Server) handleDeleteRun(w http.ResponseWriter, r *http.Request) {
	runID := r.PathValue("id")
	if err := model.ValidateRunID(runID); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if err := s.client.DeleteRun(r.Context(), runID); err != nil {
		if errors.Is(err, kube.ErrNotFound) {
			s.writeError(w, http.StatusNotFound, err.Error())
			return
		}
		s.logger.ErrorContext(r.Context(), "delete rrsi run failed", "run_id", runID, "error", err)
		s.writeError(w, http.StatusInternalServerError, "failed to delete rrsi run")
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		s.logger.Warn("write json response failed", "error", err)
	}
}

func (s *Server) writeError(w http.ResponseWriter, code int, msg string) {
	s.writeJSON(w, code, map[string]string{"error": msg})
}
