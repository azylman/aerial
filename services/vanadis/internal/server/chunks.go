package server

import (
	"context"
	"net/http"
	"strings"

	"github.com/azylman/aerial/pkg/agent"
	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/k8sauth"
	"github.com/azylman/aerial/pkg/strutil"
)

const (
	chunkModeAction          = "action"
	errMissingCallerIdentity = "unauthorized: missing caller identity"
	fieldBuild               = "build"
	fieldStatus              = "status"
	fieldBuildID             = "build_id"
	fieldChunks              = "chunks"
	fieldChunk               = "chunk"
	statusRunning            = "running"
	statusCompleted          = "completed"
	statusCancelled          = "cancelled"
	statusQueued             = "queued"
)

func (s *VanadisServer) authorizeBuildUpdate(ctx context.Context, buildAgent string) error {
	if !s.authEnabled() {
		return nil
	}
	caller, ok := k8sauth.CallerFromContext(ctx)
	if !ok {
		return &k8sauth.UnauthorizedError{Message: errMissingCallerIdentity}
	}
	return s.auth.Authorize(ctx, caller, "builds", "update", strutil.FirstNonEmpty(buildAgent, agent.Default))
}

// authorizeBuildMutation loads the build and authorizes the caller to update
// it, returning the build so the mutation can route to its runner.
func (s *VanadisServer) authorizeBuildMutation(w http.ResponseWriter, r *http.Request, buildID string) (*VanadisBuild, bool) {
	if s.store == nil {
		writeErr(w, http.StatusInternalServerError, "vanadis store not configured")
		return nil, false
	}
	build, _, err := s.store.GetBuild(r.Context(), buildID)
	if err == nil && build == nil {
		err = ErrBuildNotFound
	}
	if err != nil {
		writeStoreErr(r.Context(), w, err)
		return nil, false
	}
	if err := s.authorizeBuildUpdate(r.Context(), build.Agent); err != nil {
		k8sauth.WriteError(w, err)
		return nil, false
	}
	return build, true
}

func (s *VanadisServer) handleChunkByID(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		writeErr(w, http.StatusInternalServerError, "vanadis store not configured")
		return
	}
	if r.Method != http.MethodGet {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if err := s.authorizeBuildRead(r.Context(), "get"); err != nil {
		k8sauth.WriteError(w, err)
		return
	}
	trimmed := strings.Trim(strings.TrimPrefix(r.URL.Path, "/chunks/"), "/")
	if trimmed == "" {
		writeErr(w, http.StatusBadRequest, "chunk id is required")
		return
	}
	chunk, build, err := s.store.GetChunk(r.Context(), trimmed)
	if err != nil {
		writeStoreErr(r.Context(), w, err)
		return
	}
	httpkit.WriteJSON(w, http.StatusOK, map[string]any{fieldChunk: chunk, fieldBuild: build})
}
