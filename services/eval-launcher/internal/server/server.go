package server

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"

	"github.com/azylman/aerial/services/eval-launcher/internal/kube"
	"github.com/azylman/aerial/services/eval-launcher/internal/model"
)

const maxRequestBodyBytes = 64 * 1024

// Server exposes the fixed-template eval-launcher HTTP API.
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

// Handler returns the HTTP mux for eval-launcher.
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
	defer r.Body.Close()

	dec := json.NewDecoder(io.LimitReader(r.Body, maxRequestBodyBytes))
	dec.DisallowUnknownFields()

	var req model.RunRequest
	if err := dec.Decode(&req); err != nil {
		s.writeError(w, http.StatusBadRequest, "invalid JSON request body: "+err.Error())
		return
	}
	// Reject trailing JSON tokens.
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		s.writeError(w, http.StatusBadRequest, "request body must contain a single JSON object")
		return
	}

	if err := req.Validate(); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	status, err := s.client.CreateRun(r.Context(), req)
	if err != nil {
		if errors.Is(err, kube.ErrAlreadyExists) {
			s.writeError(w, http.StatusConflict, err.Error())
			return
		}
		s.logger.ErrorContext(r.Context(), "create eval run failed", "run_id", req.RunID, "error", err)
		s.writeError(w, http.StatusInternalServerError, "failed to create eval run")
		return
	}

	s.writeJSON(w, http.StatusCreated, status)
}

func (s *Server) handleGetRun(w http.ResponseWriter, r *http.Request) {
	runID := r.PathValue("id")
	if err := model.ValidateRunID(runID); err != nil {
		s.writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	var tailLines int
	if rawTail := r.URL.Query().Get("tail"); rawTail != "" {
		n, err := strconv.Atoi(rawTail)
		if err != nil || n < 0 {
			s.writeError(w, http.StatusBadRequest, "tail must be a non-negative integer")
			return
		}
		if n > model.MaxLogTailLines {
			n = model.MaxLogTailLines
		}
		tailLines = n
	}

	status, err := s.client.GetRun(r.Context(), runID, tailLines)
	if err != nil {
		if errors.Is(err, kube.ErrNotFound) {
			s.writeError(w, http.StatusNotFound, err.Error())
			return
		}
		s.logger.ErrorContext(r.Context(), "get eval run failed", "run_id", runID, "error", err)
		s.writeError(w, http.StatusInternalServerError, "failed to get eval run")
		return
	}

	s.writeJSON(w, http.StatusOK, status)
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
		s.logger.ErrorContext(r.Context(), "delete eval run failed", "run_id", runID, "error", err)
		s.writeError(w, http.StatusInternalServerError, "failed to delete eval run")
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
