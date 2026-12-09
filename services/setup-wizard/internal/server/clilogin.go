package server

import (
	"context"
	"errors"
	"net/http"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/setup-wizard/internal/clilogin"
	"github.com/azylman/aerial/services/setup-wizard/internal/guard"
	"github.com/azylman/aerial/services/setup-wizard/internal/harness"
)

func (s *Server) handleCLILoginStart(w http.ResponseWriter, r *http.Request) {
	if s.deps.CLILogin == nil {
		writeError(w, http.StatusServiceUnavailable, oops.In(errDomain).New("cli login manager not configured"))
		return
	}
	var req struct {
		configPRParams

		Engine      string `json:"engine"`
		Model       string `json:"model,omitempty"`
		Environment string `json:"environment,omitempty"`
		SetDefault  bool   `json:"set_default,omitempty"`
		ProjectID   string `json:"project_id,omitempty"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	view, err := s.deps.CLILogin.Start(r.Context(), clilogin.StartRequest{
		Engine: req.Engine,
		OnComplete: func(ctx context.Context, engine, secretKey, secretValue string) (clilogin.CompletionResult, error) {
			credReq := harness.SaveCredentialsRequest{
				Engine:      engine,
				Model:       req.Model,
				Environment: req.Environment,
				SetDefault:  req.SetDefault,
				Secrets:     map[string]string{secretKey: secretValue},
			}
			outcome, _, saveErr := s.saveEngineAuth(ctx, credReq, req.configPRParams, req.ProjectID)
			if saveErr != nil {
				return clilogin.CompletionResult{}, saveErr
			}
			var pr any
			if outcome.PR != nil {
				pr = *outcome.PR
			}
			return clilogin.CompletionResult{
				Storage: outcome.Storage,
				PR:      pr,
			}, nil
		},
	})
	if err != nil {
		writeError(w, cliLoginErrorStatus(err), err)
		return
	}
	writeJSON(w, http.StatusOK, guard.SanitizeResponse(sessionViewMap(view)))
}

func (s *Server) handleCLILoginGet(w http.ResponseWriter, r *http.Request) {
	if s.deps.CLILogin == nil {
		writeError(w, http.StatusServiceUnavailable, oops.In(errDomain).New("cli login manager not configured"))
		return
	}
	view, err := s.deps.CLILogin.Get(r.PathValue("id"))
	if err != nil {
		writeError(w, cliLoginErrorStatus(err), err)
		return
	}
	writeJSON(w, http.StatusOK, guard.SanitizeResponse(sessionViewMap(view)))
}

func (s *Server) handleCLILoginCode(w http.ResponseWriter, r *http.Request) {
	if s.deps.CLILogin == nil {
		writeError(w, http.StatusServiceUnavailable, oops.In(errDomain).New("cli login manager not configured"))
		return
	}
	var req struct {
		Code string `json:"code"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	view, err := s.deps.CLILogin.SubmitCode(r.PathValue("id"), req.Code)
	if err != nil {
		writeError(w, cliLoginErrorStatus(err), err)
		return
	}
	writeJSON(w, http.StatusOK, guard.SanitizeResponse(sessionViewMap(view)))
}

func (s *Server) handleCLILoginCancel(w http.ResponseWriter, r *http.Request) {
	if s.deps.CLILogin == nil {
		writeError(w, http.StatusServiceUnavailable, oops.In(errDomain).New("cli login manager not configured"))
		return
	}
	view, err := s.deps.CLILogin.Cancel(r.PathValue("id"))
	if err != nil {
		writeError(w, cliLoginErrorStatus(err), err)
		return
	}
	writeJSON(w, http.StatusOK, guard.SanitizeResponse(sessionViewMap(view)))
}

func sessionViewMap(v clilogin.SessionView) map[string]any {
	m := map[string]any{
		"id":         v.ID,
		"engine":     v.Engine,
		"status":     v.Status,
		"needs_code": v.NeedsCode,
		"saved":      v.Saved,
		"updated_at": v.UpdatedAt,
	}
	if v.AuthURL != "" {
		m["auth_url"] = v.AuthURL
	}
	if v.UserCode != "" {
		m["user_code"] = v.UserCode
	}
	if v.Error != "" {
		m["error"] = v.Error
	}
	if v.SecretKey != "" {
		m["secret_key"] = v.SecretKey
	}
	if v.Storage != "" {
		m["storage"] = v.Storage
	}
	if v.PR != nil {
		m["pr"] = v.PR
	}
	if v.DirectCommit != nil {
		m["direct_commit"] = v.DirectCommit
	}
	return m
}

func cliLoginErrorStatus(err error) int {
	switch {
	case errors.Is(err, clilogin.ErrSessionNotFound):
		return http.StatusNotFound
	case errors.Is(err, clilogin.ErrTooManySessions):
		return http.StatusTooManyRequests
	case errors.Is(err, clilogin.ErrManagerClosed):
		return http.StatusServiceUnavailable
	case errors.Is(err, clilogin.ErrSessionNotActive):
		return http.StatusConflict
	case errors.Is(err, clilogin.ErrEmptyCode), errors.Is(err, clilogin.ErrCodeNotNeeded):
		return http.StatusBadRequest
	default:
		return http.StatusBadRequest
	}
}
