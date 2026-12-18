package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/oauthpage"
	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
	"github.com/azylman/aerial/services/setup-wizard/internal/guard"
	"github.com/azylman/aerial/services/setup-wizard/internal/haroclient"
)

func (s *Server) hydrateGitHubAppCreds(ctx context.Context) (appID, installID int64, appPEM, htmlURL string) {
	p := configPRParams{}
	s.hydratePRCredsFromInfisical(ctx, &p)

	s.mu.Lock()
	if p.AppID <= 0 {
		p.AppID = s.storedAppID
	}
	if p.InstallationID <= 0 {
		p.InstallationID = s.storedInstallationID
	}
	if strings.TrimSpace(p.PrivateKeyPEM) == "" {
		p.PrivateKeyPEM = s.storedAppPEM
	}
	htmlURL = s.storedAppHTMLURL
	s.mu.Unlock()

	if p.AppID <= 0 || p.InstallationID <= 0 || strings.TrimSpace(p.PrivateKeyPEM) == "" || strings.TrimSpace(htmlURL) == "" {
		s.hydratePRCredsFromK8s(ctx, &p)
		s.mu.Lock()
		if strings.TrimSpace(htmlURL) == "" {
			htmlURL = s.storedAppHTMLURL
		}
		s.mu.Unlock()
	}
	return p.AppID, p.InstallationID, p.PrivateKeyPEM, htmlURL
}

func (s *Server) handleGitHubSetupCallback(w http.ResponseWriter, r *http.Request) {
	if status, err := s.checkFirstBootMode(r.Context(), "github app setup callback"); err != nil {
		writeGitHubCallbackError(w, r, status, err)
		return
	}
	rawID := strings.TrimSpace(r.URL.Query().Get("installation_id"))
	installID, err := strconv.ParseInt(rawID, 10, 64)
	if err != nil || installID <= 0 {
		writeGitHubCallbackError(w, r, http.StatusBadRequest, oops.In(errDomain).New("installation_id query parameter must be a positive integer"))
		return
	}
	appID, _, appPEM, _ := s.hydrateGitHubAppCreds(r.Context())
	if appID <= 0 || strings.TrimSpace(appPEM) == "" {
		writeGitHubCallbackError(w, r, http.StatusConflict, oops.In(errDomain).New("github app credentials must be configured before installation callback"))
		return
	}
	installations, err := s.ghApp.DiscoverInstallations(r.Context(), githubapp.DiscoveryOptions{
		AppID:         appID,
		PrivateKeyPEM: appPEM,
	})
	if err != nil {
		writeGitHubCallbackError(w, r, http.StatusBadGateway, err)
		return
	}
	var verified bool
	for _, inst := range installations {
		if inst.ID == installID {
			verified = true
			break
		}
	}
	if !verified {
		writeGitHubCallbackError(w, r, http.StatusForbidden, oops.In(errDomain).With("installation_id", installID).New("installation_id does not belong to the configured github app"))
		return
	}

	s.mu.Lock()
	s.storedInstallationID = installID
	s.mu.Unlock()

	if err := s.storeGitHubInstallationID(r.Context(), installID); err != nil {
		writeGitHubCallbackError(w, r, http.StatusBadGateway, err)
		return
	}

	if r.URL.Query().Get("popup") == "1" && oauthpage.WantsHTML(r) {
		oauthpage.WriteSuccess(w, http.StatusOK, oauthpage.SuccessData{
			Provider:    "github",
			Heading:     "GitHub Connected",
			Message:     "GitHub Connected — you can close this window and return to Setup Wizard.",
			ReturnURL:   "../../?step=3&github_installed=1&installation_id=" + strconv.FormatInt(installID, 10),
			ReturnLabel: "Return to Setup Wizard",
		})
		return
	}

	w.Header().Set("Location", "../../?step=3&github_installed=1&installation_id="+strconv.FormatInt(installID, 10))
	w.WriteHeader(http.StatusFound)
}

func (s *Server) storeGitHubInstallationID(ctx context.Context, installID int64) error {
	installIDStr := strconv.FormatInt(installID, 10)
	if s.deps.K8s != nil {
		if err := s.deps.K8s.ApplyWizardState(ctx, map[string][]byte{
			"GITHUB_APP_INSTALLATION_ID": []byte(installIDStr),
		}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Server) handleGitHubInstallations(w http.ResponseWriter, r *http.Request) {
	appID, storedInstallID, appPEM, htmlURL := s.hydrateGitHubAppCreds(r.Context())

	if appID <= 0 || strings.TrimSpace(appPEM) == "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"configured":          false,
			"installations":       []githubapp.Installation{},
			"repos":               []githubapp.RepoSummary{},
			"template_create_url": templateCreateURL,
		})
		return
	}

	installations, err := s.ghApp.DiscoverInstallations(r.Context(), githubapp.DiscoveryOptions{
		AppID:         appID,
		PrivateKeyPEM: appPEM,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	if installations == nil {
		installations = []githubapp.Installation{}
	}

	selectedID := storedInstallID
	if rawQ := strings.TrimSpace(r.URL.Query().Get("installation_id")); rawQ != "" {
		if parsed, parseErr := strconv.ParseInt(rawQ, 10, 64); parseErr == nil && parsed > 0 {
			selectedID = parsed
		}
	}
	if selectedID <= 0 && len(installations) > 0 {
		selectedID = installations[0].ID
	}

	repos := []githubapp.RepoSummary{}
	if selectedID > 0 {
		listed, listErr := s.ghApp.ListInstallationRepos(r.Context(), githubapp.ConfigPROptions{
			AppID:          appID,
			InstallationID: selectedID,
			PrivateKeyPEM:  appPEM,
		})
		if listErr != nil {
			writeError(w, http.StatusBadGateway, listErr)
			return
		}
		if listed != nil {
			repos = listed
		}
	}

	htmlURL = s.resolveAppHTMLURL(r.Context(), appID, appPEM, htmlURL)

	installURL := ""
	if trimmed := strings.TrimRight(strings.TrimSpace(htmlURL), "/"); trimmed != "" {
		installURL = trimmed + "/installations/new"
	}

	writeJSON(w, http.StatusOK, guard.SanitizeResponse(map[string]any{
		"configured":          true,
		"app_id":              appID,
		"install_url":         installURL,
		"installation_id":     selectedID,
		"installations":       installations,
		"repos":               repos,
		"template_create_url": templateCreateURL,
	}))
}

const onboardingKickoffPrompt = "The user just finished setting you up! Introduce yourself, let the user know that you respond whenever you are mentioned in Discord, mention that they can run `/help` anytime in Discord to see all available slash commands — for example `/ideas` to browse daily curated automation and project ideas on demand with no unsolicited pings — briefly explain what you can help with (highlight that you can build an application from scratch, automate daily workflows, and connect external apps/tools — avoid dull phrasing like 'helping out with code or home infrastructure'), suggest 2–3 easy daily routines or extra apps/tools to connect, ask if they want you enabled in any other Discord channels or servers, and ask a few quick questions to personalize your personality and tone — offering both everyday styles (e.g. warm and friendly, crisp and direct, dry and witty) and fun, whimsical options (e.g. talking like a pirate, a medieval knight, or a dramatic noir detective). Note: once the user replies with their personality/tone preferences, persist them into a new persona rule file (rules/persona/01-persona.md) in the user's config repository via PR rather than leaving them only in chat history; if they ask to enable additional channels or servers, add them to config.yaml via PR as well."

func (s *Server) handleTestTurn(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ChannelID string `json:"channel_id"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	channelID := strings.TrimSpace(req.ChannelID)
	if channelID == "" {
		writeError(w, http.StatusBadRequest, oops.In(errDomain).New("channel_id is required"))
		return
	}
	eriBase := strings.TrimRight(strings.TrimSpace(s.deps.EriURL), "/")
	if eriBase == "" {
		writeError(w, http.StatusServiceUnavailable, oops.In(errDomain).New("eri URL is not configured"))
		return
	}

	payload, err := json.Marshal(map[string]any{
		"channel_id": channelID,
		"prompt":     onboardingKickoffPrompt,
		"timestamp":  time.Now().UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, oops.In(errDomain).Wrapf(err, "marshal test turn payload"))
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), testTurnTimeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, eriBase+"/prompt", bytes.NewReader(payload))
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, oops.In(errDomain).Wrapf(err, "build eri prompt request"))
		return
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")

	resp, err := s.httpClient.Do(httpReq)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, oops.In(errDomain).Wrapf(err, "reach eri prompt endpoint"))
		return
	}
	defer func() { _ = resp.Body.Close() }()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxJSONBodyBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		writeEriPromptError(w, resp.StatusCode, body, readErr)
		return
	}

	var eriResp struct {
		Status    string `json:"status"`
		MessageID string `json:"message_id"`
	}
	if readErr == nil && len(body) > 0 {
		if err := json.Unmarshal(body, &eriResp); err != nil {
			eriResp.Status = ""
		}
	}
	statusText := strings.TrimSpace(eriResp.Status)
	if statusText == "" {
		statusText = strings.ToLower(http.StatusText(resp.StatusCode))
	}
	enqueued := statusText != "already_exists" && statusText != "skipped_active"
	writeJSON(w, http.StatusOK, struct {
		Enqueued  bool   `json:"enqueued"`
		Status    string `json:"status"`
		ChannelID string `json:"channel_id"`
		MessageID string `json:"message_id"`
	}{
		Enqueued:  enqueued,
		Status:    statusText,
		ChannelID: channelID,
		MessageID: eriResp.MessageID,
	})
}

type routineScheduleRequest struct {
	ChannelID     string `json:"channel_id"`
	Timezone      string `json:"timezone,omitempty"`
	AssistantName string `json:"assistant_name,omitempty"`
}

func (s *Server) handleRoutineSchedule(
	w http.ResponseWriter,
	r *http.Request,
	action string,
	provision func(context.Context, routineScheduleRequest) error,
) {
	var req routineScheduleRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	req.ChannelID = strings.TrimSpace(req.ChannelID)
	if req.ChannelID == "" {
		writeError(w, http.StatusBadRequest, oops.In(errDomain).New("channel_id is required"))
		return
	}
	req.Timezone = strings.TrimSpace(req.Timezone)
	req.AssistantName = strings.TrimSpace(req.AssistantName)
	s.provisionHaroSchedule(w, r, "status", action, func(ctx context.Context) error {
		return provision(ctx, req)
	})
}

func (s *Server) handleMorningBrief(w http.ResponseWriter, r *http.Request) {
	s.handleRoutineSchedule(w, r, "morning brief provisioning", func(ctx context.Context, req routineScheduleRequest) error {
		return s.deps.Haro.ProvisionMorningBrief(ctx, haroclient.MorningBriefOptions{
			ChannelID:     req.ChannelID,
			Timezone:      req.Timezone,
			AssistantName: req.AssistantName,
		})
	})
}

func (s *Server) handleWeekAhead(w http.ResponseWriter, r *http.Request) {
	s.handleRoutineSchedule(w, r, "week ahead provisioning", func(ctx context.Context, req routineScheduleRequest) error {
		return s.deps.Haro.ProvisionWeekAhead(ctx, haroclient.WeekAheadOptions{
			ChannelID: req.ChannelID,
			Timezone:  req.Timezone,
		})
	})
}

func (s *Server) handleLovedOnesOccasions(w http.ResponseWriter, r *http.Request) {
	s.handleRoutineSchedule(w, r, "loved ones occasions provisioning", func(ctx context.Context, req routineScheduleRequest) error {
		return s.deps.Haro.ProvisionLovedOnesOccasions(ctx, haroclient.RoutineScheduleOptions{
			ChannelID: req.ChannelID,
			Timezone:  req.Timezone,
		})
	})
}

func (s *Server) handleHouseholdProjects(w http.ResponseWriter, r *http.Request) {
	s.handleRoutineSchedule(w, r, "household projects provisioning", func(ctx context.Context, req routineScheduleRequest) error {
		return s.deps.Haro.ProvisionHouseholdProjects(ctx, haroclient.RoutineScheduleOptions{
			ChannelID: req.ChannelID,
			Timezone:  req.Timezone,
		})
	})
}

func (s *Server) handleProactiveRoutines(w http.ResponseWriter, r *http.Request) {
	s.handleRoutineSchedule(w, r, "proactive routines provisioning", func(ctx context.Context, req routineScheduleRequest) error {
		return s.deps.Haro.ProvisionProactiveRoutines(ctx, haroclient.RoutineScheduleOptions{
			ChannelID: req.ChannelID,
			Timezone:  req.Timezone,
		})
	})
}

func (s *Server) provisionHaroSchedule(
	w http.ResponseWriter,
	r *http.Request,
	statusField string,
	action string,
	provision func(context.Context) error,
) {
	writeStatus := func(status string) {
		writeJSON(w, http.StatusOK, map[string]string{statusField: status})
	}
	if s.deps.Haro == nil {
		writeStatus(statusDeferred)
		return
	}
	if err := provision(r.Context()); err != nil {
		slog.WarnContext(r.Context(), action+" failed", "error", err)
		if isTransientHaroError(err) {
			writeStatus(statusDeferred)
			return
		}
		writeError(w, http.StatusBadGateway, oops.In(errDomain).New(action+" failed"))
		return
	}
	writeStatus(statusProvisioned)
}

func writeEriPromptError(w http.ResponseWriter, statusCode int, body []byte, readErr error) {
	outStatus := http.StatusServiceUnavailable
	if statusCode >= http.StatusBadRequest && statusCode < http.StatusInternalServerError {
		outStatus = statusCode
	}
	var eriErr struct {
		Error string `json:"error"`
	}
	if readErr == nil && len(body) > 0 && json.Unmarshal(body, &eriErr) == nil {
		if detail := strings.TrimSpace(eriErr.Error); detail != "" {
			writeError(w, outStatus, oops.In(errDomain).With("status_code", statusCode).Errorf("eri prompt failed (status %d): %s", statusCode, detail))
			return
		}
	}
	writeError(w, outStatus, oops.In(errDomain).With("status_code", statusCode).Errorf("eri prompt returned status %d", statusCode))
}

func (s *Server) resolveAppHTMLURL(ctx context.Context, appID int64, appPEM, current string) string {
	if strings.TrimSpace(current) != "" {
		return current
	}
	info, err := s.ghApp.GetAppInfo(ctx, appID, appPEM)
	if err != nil {
		return ""
	}
	trimmed := strings.TrimSpace(info.HTMLURL)
	if trimmed == "" {
		return ""
	}
	s.mu.Lock()
	if strings.TrimSpace(s.storedAppHTMLURL) == "" {
		s.storedAppHTMLURL = trimmed
	}
	s.mu.Unlock()
	return trimmed
}

func (s *Server) issueManifestState(ctx context.Context) (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", oops.In(errDomain).Wrapf(err, "generate manifest state")
	}
	state := hex.EncodeToString(buf)
	now := time.Now()
	exp := now.Add(manifestStateTTL)

	s.mu.Lock()
	defer s.mu.Unlock()
	for k, e := range s.manifestStates {
		if now.After(e) {
			delete(s.manifestStates, k)
		}
	}
	s.manifestStates[state] = exp
	s.persistManifestStateK8sLocked(ctx, state, now, exp)
	return state, nil
}

func (s *Server) persistManifestStateK8sLocked(ctx context.Context, state string, now, exp time.Time) {
	if s.deps.K8s == nil {
		return
	}
	states := s.loadManifestStatesK8sLocked(ctx, now.Unix())
	states[state] = exp.Unix()
	s.saveManifestStatesK8sLocked(ctx, states)
}

func (s *Server) consumeManifestState(ctx context.Context, state string) bool {
	state = strings.TrimSpace(state)
	if state == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	if handled, valid := s.consumeManifestStateK8sLocked(ctx, state, now); handled {
		return valid
	}

	exp, ok := s.manifestStates[state]
	if !ok {
		return false
	}
	delete(s.manifestStates, state)
	return now.Before(exp)
}

func (s *Server) consumeManifestStateK8sLocked(ctx context.Context, state string, now time.Time) (bool, bool) {
	if s.deps.K8s == nil {
		return false, false
	}
	nowUnix := now.Unix()
	states := s.loadManifestStatesK8sLocked(ctx, nowUnix)
	exp, ok := states[state]
	if !ok {
		return false, false
	}
	delete(states, state)
	delete(s.manifestStates, state)
	s.saveManifestStatesK8sLocked(ctx, states)
	return true, nowUnix < exp
}

func (s *Server) loadManifestStatesK8sLocked(ctx context.Context, nowUnix int64) map[string]int64 {
	states := make(map[string]int64)
	secrets, err := s.deps.K8s.GetWizardState(ctx)
	if err != nil {
		return states
	}
	if raw := strings.TrimSpace(secrets[githubManifestStatesKey]); raw != "" {
		if unmarshalErr := json.Unmarshal([]byte(raw), &states); unmarshalErr != nil {
			slog.Warn("ignore malformed manifest states in k8s", "error", unmarshalErr)
		}
	}
	for k, e := range states {
		if e <= nowUnix {
			delete(states, k)
		}
	}
	return states
}

func (s *Server) saveManifestStatesK8sLocked(ctx context.Context, states map[string]int64) {
	raw, err := json.Marshal(states)
	if err != nil {
		return
	}
	if applyErr := s.deps.K8s.ApplyWizardState(ctx, map[string][]byte{
		githubManifestStatesKey: raw,
	}); applyErr != nil {
		slog.Warn("best-effort persist manifest states in k8s failed", "error", applyErr)
	}
}
