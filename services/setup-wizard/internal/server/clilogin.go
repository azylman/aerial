package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/setup-wizard/internal/clilogin"
	"github.com/azylman/aerial/services/setup-wizard/internal/guard"
	"github.com/azylman/aerial/services/setup-wizard/internal/harness"
)

const (
	cliLoginSessionsKey = "CLI_LOGIN_SESSIONS"
	cliLoginSessionTTL  = 30 * time.Minute
)

type persistedCLILoginSession struct {
	Engine    string `json:"engine"`
	SecretKey string `json:"secret_key"`
	UpdatedAt int64  `json:"updated_at"`
}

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
	if s.deps.K8s != nil || s.deps.Infisical != nil {
		if _, _, status, err := s.resolveEngineSecretUpserter(r.Context()); err != nil {
			writeError(w, status, err)
			return
		}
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
	s.persistCLILoginSession(r.Context(), view.ID, view.Engine, view.SecretKey)
	writeJSON(w, http.StatusOK, guard.SanitizeResponse(sessionViewMap(view)))
}

func (s *Server) handleCLILoginGet(w http.ResponseWriter, r *http.Request) {
	if s.deps.CLILogin == nil {
		writeError(w, http.StatusServiceUnavailable, oops.In(errDomain).New("cli login manager not configured"))
		return
	}
	id := r.PathValue("id")
	view, err := s.deps.CLILogin.Get(id)
	if err != nil {
		if errors.Is(err, clilogin.ErrSessionNotFound) && s.recoverPersistedCLILoginSession(w, r, id) {
			return
		}
		writeError(w, cliLoginErrorStatus(err), err)
		return
	}
	if view.Status == clilogin.StatusCompleted || view.Status == clilogin.StatusFailed || view.Status == clilogin.StatusCancelled {
		s.removePersistedCLILoginSession(r.Context(), id)
	}
	writeJSON(w, http.StatusOK, guard.SanitizeResponse(sessionViewMap(view)))
}

func (s *Server) recoverPersistedCLILoginSession(w http.ResponseWriter, r *http.Request, id string) bool {
	meta, ok := s.lookupPersistedCLILoginSession(r.Context(), id)
	if !ok {
		return false
	}
	s.removePersistedCLILoginSession(r.Context(), id)
	view := clilogin.SessionView{
		ID:        id,
		Engine:    meta.Engine,
		SecretKey: meta.SecretKey,
		UpdatedAt: time.Unix(meta.UpdatedAt, 0).UTC(),
	}
	if s.engineSecretExists(r.Context(), meta.SecretKey) {
		view.Status = clilogin.StatusCompleted
		view.Saved = true
	} else {
		view.Status = clilogin.StatusFailed
		view.Error = "Setup Wizard restarted during sign-in. Click Sign in to start a fresh session."
	}
	writeJSON(w, http.StatusOK, guard.SanitizeResponse(sessionViewMap(view)))
	return true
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
	id := r.PathValue("id")
	view, err := s.deps.CLILogin.Cancel(id)
	if err != nil {
		writeError(w, cliLoginErrorStatus(err), err)
		return
	}
	s.removePersistedCLILoginSession(r.Context(), id)
	writeJSON(w, http.StatusOK, guard.SanitizeResponse(sessionViewMap(view)))
}

func (s *Server) persistCLILoginSession(ctx context.Context, id, engine, secretKey string) {
	if s.deps.K8s == nil || strings.TrimSpace(id) == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sessions := s.loadPersistedCLILoginSessionsLocked(ctx)
	now := time.Now().Unix()
	pruneCLILoginSessions(sessions, now)
	sessions[id] = persistedCLILoginSession{
		Engine:    engine,
		SecretKey: secretKey,
		UpdatedAt: now,
	}
	s.savePersistedCLILoginSessionsLocked(ctx, sessions)
}

func (s *Server) removePersistedCLILoginSession(ctx context.Context, id string) {
	if s.deps.K8s == nil || strings.TrimSpace(id) == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sessions := s.loadPersistedCLILoginSessionsLocked(ctx)
	pruneCLILoginSessions(sessions, time.Now().Unix())
	delete(sessions, id)
	s.savePersistedCLILoginSessionsLocked(ctx, sessions)
}

func (s *Server) lookupPersistedCLILoginSession(ctx context.Context, id string) (persistedCLILoginSession, bool) {
	if s.deps.K8s == nil || strings.TrimSpace(id) == "" {
		return persistedCLILoginSession{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sessions := s.loadPersistedCLILoginSessionsLocked(ctx)
	meta, ok := sessions[id]
	if !ok {
		return persistedCLILoginSession{}, false
	}
	if time.Now().Unix()-meta.UpdatedAt > int64(cliLoginSessionTTL.Seconds()) {
		return persistedCLILoginSession{}, false
	}
	return meta, true
}

func (s *Server) loadPersistedCLILoginSessionsLocked(ctx context.Context) map[string]persistedCLILoginSession {
	sessions := make(map[string]persistedCLILoginSession)
	secrets, err := s.deps.K8s.GetWizardState(ctx)
	if err != nil {
		return sessions
	}
	if raw := strings.TrimSpace(secrets[cliLoginSessionsKey]); raw != "" {
		if unmarshalErr := json.Unmarshal([]byte(raw), &sessions); unmarshalErr != nil {
			slog.Warn("ignore malformed cli login sessions in k8s", "error", unmarshalErr)
		}
	}
	return sessions
}

func (s *Server) savePersistedCLILoginSessionsLocked(ctx context.Context, sessions map[string]persistedCLILoginSession) {
	raw, err := json.Marshal(sessions)
	if err != nil {
		return
	}
	if err := s.deps.K8s.ApplyWizardState(ctx, map[string][]byte{
		cliLoginSessionsKey: raw,
	}); err != nil {
		slog.Warn("best-effort persist cli login sessions in k8s failed", "error", err)
	}
}

func pruneCLILoginSessions(sessions map[string]persistedCLILoginSession, nowUnix int64) {
	cutoff := nowUnix - int64(cliLoginSessionTTL.Seconds())
	for k, v := range sessions {
		if v.UpdatedAt < cutoff {
			delete(sessions, k)
		}
	}
}

func (s *Server) engineSecretExists(ctx context.Context, secretKey string) bool {
	key := strings.TrimSpace(secretKey)
	if key == "" {
		return false
	}
	if ic := s.resolveInfisicalClient(ctx); ic != nil {
		if pid := s.resolveProjectID(ctx, ""); pid != "" {
			if exists, err := ic.SecretExists(ctx, pid, s.deps.InfisicalEnv, key); err == nil && exists {
				return true
			}
		}
	}
	if s.deps.K8s != nil {
		if secrets, err := s.deps.K8s.GetBootstrapSecrets(ctx); err == nil {
			if strings.TrimSpace(secrets[key]) != "" {
				return true
			}
		}
	}
	return false
}

func (s *Server) savedCredentialEngines(ctx context.Context) []string {
	candidates := []struct {
		engine    string
		secretKey string
	}{
		{engine: "agy", secretKey: "ANTIGRAVITY_OAUTH_TOKEN"},
		{engine: "codex", secretKey: "CODEX_AUTH_JSON"},
		{engine: "muse", secretKey: "MUSE_AUTH_JSON"},
	}
	var enabled []string
	for _, c := range candidates {
		if s.engineSecretExists(ctx, c.secretKey) {
			enabled = append(enabled, c.engine)
		}
	}
	return enabled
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
