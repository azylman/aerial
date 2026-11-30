package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"

	"github.com/azylman/aerial/pkg/agent"
	"github.com/azylman/aerial/pkg/buildplan"
	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/k8sauth"
	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/services/vanadis/internal/model"
)

const (
	chunkModeAction          = "action"
	errMissingCallerIdentity = "unauthorized: missing caller identity"
	fieldBuild               = "build"
	fieldStatus              = "status"
	fieldBuildID             = "build_id"
	fieldChunkID             = "chunk_id"
	fieldChunks              = "chunks"
	fieldChunk               = "chunk"
	statusRunning            = "running"
	statusCompleted          = "completed"
	statusCancelled          = "cancelled"
	statusQueued             = "queued"
)

// AttachChunkPRRequest represents the payload for POST /chunks/attach-pr.
type AttachChunkPRRequest = buildplan.AttachChunkPRRequest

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

// mutateBuildObject calls a handler on the Build object.
func (s *VanadisServer) mutateBuildObject(ctx context.Context, build *VanadisBuild, handler string, req, out any) error {
	return s.callRestateIngress(ctx, s.restateObjectPath("", build.ID, handler), req, out)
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

func decodeChunkPRPost[T any](s *VanadisServer, w http.ResponseWriter, r *http.Request, missingMsg string, valid func(*T) bool) (T, bool) {
	var zero T
	if s.store == nil {
		writeErr(w, http.StatusInternalServerError, "vanadis store not configured")
		return zero, false
	}
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return zero, false
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "failed to read request body")
		return zero, false
	}
	var req T
	if err := json.Unmarshal(body, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json payload")
		return zero, false
	}
	if !valid(&req) {
		writeErr(w, http.StatusBadRequest, missingMsg)
		return zero, false
	}
	return req, true
}

func (s *VanadisServer) handleAttachChunkPR(w http.ResponseWriter, r *http.Request) {
	req, ok := decodeChunkPRPost(s, w, r, "chunk_id or repo, and valid pr_number are required", func(req *AttachChunkPRRequest) bool {
		req.ChunkID = strings.TrimSpace(req.ChunkID)
		req.Repo = strings.TrimSpace(req.Repo)
		return (req.ChunkID != "" || req.Repo != "") && req.PRNumber > 0
	})
	if !ok {
		return
	}
	attachAgent, err := s.resolveAttachCallerAgent(r.Context(), req.Agent)
	if err != nil {
		k8sauth.WriteError(w, err)
		return
	}
	req.Agent = attachAgent
	if req.ChunkID != "" && req.PRNumber > 0 && s.store != nil {
		if err := s.store.PreRecordChunkPR(r.Context(), req.ChunkID, req.Repo, req.PRNumber); err != nil {
			slog.WarnContext(r.Context(), "[vanadis] prerecord chunk pr failed", "chunk_id", req.ChunkID, "repo", req.Repo, "pr_number", req.PRNumber, "error", err)
		}
	}
	var resp AttachChunkPRResponse
	idempotencyKey := fmt.Sprintf("attach-pr:%s:%s:%d", req.ChunkID, req.Repo, req.PRNumber)
	if err := s.callRestateIngressKeyed(r.Context(), s.restateRouterPath("RouteAttachPR"), idempotencyKey, req, &resp); err != nil {
		writeStoreErr(r.Context(), w, err)
		return
	}
	httpkit.WriteJSON(w, http.StatusOK, map[string]string{
		fieldStatus:  "attached",
		fieldBuildID: resp.BuildID,
		fieldChunkID: resp.ChunkID,
		"thread_id":  resp.ThreadID,
	})
}

// resolveAttachCallerAgent returns the agent that owns, and whose runner
// executes, a standalone build created by an attach-PR call. Agent callers
// are pinned to their own ServiceAccount agent; service principals and
// unauthenticated deployments may name one, defaulting to the default agent.
func (s *VanadisServer) resolveAttachCallerAgent(ctx context.Context, requested string) (string, error) {
	requested = agent.Clean(requested)
	if s.authEnabled() {
		caller, ok := k8sauth.CallerFromContext(ctx)
		if !ok {
			return "", &k8sauth.UnauthorizedError{Message: errMissingCallerIdentity}
		}
		if !caller.IsService {
			requested = agent.Clean(caller.CallerAgent)
		}
	}
	if requested != "" && !k8sauth.IsValidAgentSlug(requested) {
		return "", &k8sauth.ValidationError{Message: fmt.Sprintf("invalid agent %q", requested)}
	}
	return strutil.FirstNonEmpty(requested, agent.Default), nil
}

func (s *VanadisServer) decodeJSONBody(w http.ResponseWriter, r *http.Request, target any) bool {
	if s.store == nil {
		writeErr(w, http.StatusInternalServerError, "vanadis store not configured")
		return false
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "failed to read request body")
		return false
	}
	if err = json.Unmarshal(body, target); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json payload")
		return false
	}
	return true
}

type steerRequestBody struct {
	BuildID  string `json:"build_id"`
	ChunkRef string `json:"chunk_ref"`
	ChunkID  string `json:"chunk_id"`
	Prompt   string `json:"prompt"`
}

func (s *VanadisServer) steerChunk(w http.ResponseWriter, r *http.Request, build *VanadisBuild, chunkRef, prompt string) {
	cleanChunkRef := strings.TrimSpace(chunkRef)
	cleanPrompt := strings.TrimSpace(prompt)
	if err := model.ValidateSteerChunkInput(build.ID, cleanChunkRef, cleanPrompt); err != nil {
		writeStoreErr(r.Context(), w, fmt.Errorf("%w: %w", ErrInvalidBuildInput, err))
		return
	}

	steerReq := model.SteerChunkRequest{
		BuildID:  build.ID,
		ChunkRef: cleanChunkRef,
		Prompt:   cleanPrompt,
	}
	var res model.SteerChunkResult
	path := s.restateObjectPath(build.Agent, build.ID, "SteerChunk")
	if err := s.callRestateIngress(r.Context(), path, steerReq, &res); err != nil {
		writeStoreErr(r.Context(), w, err)
		return
	}

	resp := map[string]any{
		fieldStatus:    "steered",
		fieldBuildID:   res.BuildID,
		fieldChunkID:   res.ChunkID,
		"chunk_status": res.ChunkStatus,
		"instructions": res.Instructions,
	}
	if res.DispatchID != "" {
		resp["dispatch_id"] = res.DispatchID
	}
	httpkit.WriteJSON(w, http.StatusOK, resp)
}

func (s *VanadisServer) handleBuildChunkSteer(w http.ResponseWriter, r *http.Request, buildID, chunkRef string) {
	if r.Method != http.MethodPost {
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	build, ok := s.authorizeBuildMutation(w, r, strings.TrimSpace(buildID))
	if !ok {
		return
	}

	var req steerRequestBody
	if !s.decodeJSONBody(w, r, &req) {
		return
	}

	s.steerChunk(w, r, build, chunkRef, req.Prompt)
}

func (s *VanadisServer) handleSteerChunk(w http.ResponseWriter, r *http.Request) {
	if s.store == nil {
		writeErr(w, http.StatusInternalServerError, "vanadis store not configured")
		return
	}

	var req steerRequestBody
	if !s.decodeJSONBody(w, r, &req) {
		return
	}

	targetBuildID := strings.TrimSpace(req.BuildID)
	chunkRef := strutil.FirstNonEmpty(strings.TrimSpace(req.ChunkRef), strings.TrimSpace(req.ChunkID))
	if targetBuildID == "" && chunkRef != "" {
		_, parentBuild, err := s.store.GetChunk(r.Context(), chunkRef)
		if err != nil {
			writeStoreErr(r.Context(), w, err)
			return
		}
		if parentBuild != nil {
			targetBuildID = parentBuild.ID
		}
	}

	if targetBuildID == "" {
		writeStoreErr(r.Context(), w, fmt.Errorf("%w: build id is required", ErrInvalidBuildInput))
		return
	}

	build, ok := s.authorizeBuildMutation(w, r, targetBuildID)
	if !ok {
		return
	}

	s.steerChunk(w, r, build, chunkRef, req.Prompt)
}
