package server

import (
	"context"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
	"github.com/azylman/aerial/services/setup-wizard/internal/guard"
	"github.com/azylman/aerial/services/setup-wizard/internal/harness"
	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
)

type k8sBootstrapUpserter struct {
	k8s K8sClient
}

func (u k8sBootstrapUpserter) UpsertSecret(ctx context.Context, _, _, key, value string) error {
	return u.k8s.ApplyBootstrapSecrets(ctx, map[string][]byte{
		key: []byte(value),
	})
}

func statusSecretKeys() []string {
	keys := []string{
		discordBotTokenKey,
		"GITHUB_APP_PRIVATE_KEY",
		"GOOGLE_OAUTH_CLIENT_SECRET",
		"X_OAUTH_CLIENT_SECRET",
		"HA_TOKEN",
		"CLOUDFLARE_MCP_TOKEN",
		"TAILSCALE_AUTHKEY",
	}
	for _, eng := range harness.SupportedEngines() {
		for _, k := range eng.SecretKeys {
			if !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
	}
	return keys
}

func (s *Server) handleListEngines(w http.ResponseWriter, r *http.Request) {
	engines := harness.SupportedEngines()
	if s.deps.ModelDiscovery != nil {
		if engineID, discovered, err := s.deps.ModelDiscovery.DiscoverModels(r.Context()); err == nil && len(discovered) > 0 {
			engines = harness.MergeDiscoveredModels(engines, engineID, discovered)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"engines": engines,
	})
}

type engineAuthOutcome struct {
	Result    harness.SaveCredentialsResult
	Storage   string
	PR        *githubapp.PRResult
	PRSkipped bool
}

const (
	errInfisicalStarting = "Secret storage (Infisical) is still starting up. Wait a moment and try again."
	storageInfisical     = "infisical"
)

func (s *Server) resolveEngineSecretUpserter(ctx context.Context) (harness.SecretUpserter, string, int, error) {
	if ic := s.resolveInfisicalClient(ctx); ic != nil {
		return ic, storageInfisical, http.StatusOK, nil
	}
	if s.deps.K8s != nil {
		modeInfo, err := s.deps.K8s.DetectMode(ctx)
		if err != nil {
			return nil, "", http.StatusBadGateway, err
		}
		// First-Boot staging fallback: merge-patch credentials into Secret/aerial-bootstrap-secrets
		// before Infisical boots. Also allow staging while ModeDay2 is reported early (SecretStore
		// YAML applied) as long as Secret/aerial-bootstrap-secrets still exists waiting for
		// infisical-bootstrap to import and delete it.
		if modeInfo.Mode != k8sboot.ModeDay2 {
			return k8sBootstrapUpserter{k8s: s.deps.K8s}, "bootstrap_secret", http.StatusOK, nil
		}
		if staged, err := s.deps.K8s.GetBootstrapSecrets(ctx); err == nil && len(staged) > 0 {
			return k8sBootstrapUpserter{k8s: s.deps.K8s}, "bootstrap_secret", http.StatusOK, nil
		}
	}
	return nil, "", http.StatusServiceUnavailable, oops.In(errDomain).New(errInfisicalStarting)
}

func (s *Server) saveEngineAuth(ctx context.Context, credReq harness.SaveCredentialsRequest, prInput configPRParams, projectIDInput string) (engineAuthOutcome, int, error) {
	upserter, storage, status, err := s.resolveEngineSecretUpserter(ctx)
	if err != nil {
		return engineAuthOutcome{}, status, err
	}

	projectID := "bootstrap"
	if storage == storageInfisical {
		projectID = strings.TrimSpace(projectIDInput)
		if projectID == "" {
			projectID = s.resolveProjectID(ctx, "")
		}
		if strings.TrimSpace(credReq.Environment) == "" {
			credReq.Environment = s.deps.InfisicalEnv
		}
	}
	result, err := harness.SaveEngineCredentials(ctx, upserter, projectID, credReq)
	if err != nil {
		return engineAuthOutcome{}, http.StatusBadRequest, err
	}
	if storage == storageInfisical && s.deps.K8s != nil {
		if syncErr := s.deps.K8s.ForceSyncExternalSecret(ctx, "default", "eri-secret"); syncErr != nil {
			slog.WarnContext(ctx, "force-sync eri-secret failed", "error", syncErr)
		}
	}

	outcome := engineAuthOutcome{
		Result:  result,
		Storage: storage,
	}
	prParams := s.resolvePRParams(ctx, prInput)
	if result.PatchNeeded && prParams.isConfigured() {
		title, body := engineConfigPRMeta(result.Engine, credReq.SetDefault)
		prOpts := githubapp.ConfigPROptions{
			AppID:          prParams.AppID,
			InstallationID: prParams.InstallationID,
			PrivateKeyPEM:  prParams.PrivateKeyPEM,
			Owner:          prParams.Owner,
			Repo:           prParams.Repo,
			BaseBranch:     prParams.BaseBranch,
			Branch:         "setup/engine-" + result.Engine,
			Title:          title,
			Body:           body,
			DirectCommit:   true,
		}
		existingCfg, _, err := s.ghApp.ReadFile(ctx, prOpts, configYAMLPath)
		if err != nil {
			return engineAuthOutcome{}, http.StatusBadGateway, err
		}
		mergedCfg, err := harness.MergeEngineConfigYAML(existingCfg, result.Engine, result.Model, credReq.SetDefault)
		if err != nil {
			return engineAuthOutcome{}, http.StatusBadGateway, err
		}
		prOpts.Files = map[string]string{configYAMLPath: mergedCfg}
		pr, err := s.ghApp.CreateConfigPR(ctx, prOpts)
		if err != nil {
			return engineAuthOutcome{}, http.StatusBadGateway, err
		}
		outcome.PR = &pr
	} else if result.PatchNeeded {
		outcome.PRSkipped = true
	}
	return outcome, http.StatusOK, nil
}

func engineConfigPRMeta(engine string, setDefault bool) (string, string) {
	if setDefault {
		return "Set default LLM engine to " + engine, "Update default engine/model in config.yaml via Setup Wizard."
	}
	return "Enable " + engine + " credential source", "Enable credential_sources for " + engine + " in config.yaml via Setup Wizard."
}

const engineResponseKey = "engine"

func (s *Server) handleEnginesAuth(w http.ResponseWriter, r *http.Request) {
	var req struct {
		harness.SaveCredentialsRequest
		configPRParams

		ProjectID string `json:"project_id,omitempty"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	outcome, status, err := s.saveEngineAuth(r.Context(), req.SaveCredentialsRequest, req.configPRParams, req.ProjectID)
	if err != nil {
		writeError(w, status, err)
		return
	}

	resp := map[string]any{
		engineResponseKey: outcome.Result.Engine,
		"model":           outcome.Result.Model,
		"stored_keys":     outcome.Result.StoredKeys,
		"patch_needed":    outcome.Result.PatchNeeded,
		"storage":         outcome.Storage,
	}
	if outcome.PR != nil {
		resp["pr"] = *outcome.PR
	} else if outcome.PRSkipped {
		resp["pr_skipped"] = true
	}
	writeJSON(w, http.StatusOK, guard.SanitizeResponse(resp))
}

var safeModelIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,127}$`)

func validateSafeModelID(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", oops.In(errDomain).New("model is required")
	}
	if !safeModelIDPattern.MatchString(trimmed) {
		return "", oops.In(errDomain).New("model must be a valid model identifier without whitespace or special characters")
	}
	return trimmed, nil
}

func (s *Server) hasEngineCredentials(ctx context.Context, spec harness.EngineSpec) (bool, int, error) {
	var (
		projectSlug string
		mode        = k8sboot.ModeFirstBoot
	)
	if s.deps.K8s != nil {
		modeInfo, err := s.deps.K8s.DetectMode(ctx)
		if err != nil {
			return false, http.StatusBadGateway, err
		}
		projectSlug = modeInfo.InfisicalProjectSlug
		mode = modeInfo.Mode
	}

	hasStore := false
	if ic := s.resolveInfisicalClient(ctx); ic != nil {
		if projectID := s.resolveProjectID(ctx, projectSlug); projectID != "" {
			hasStore = true
			for _, key := range spec.SecretKeys {
				if exists, err := ic.SecretExists(ctx, projectID, s.deps.InfisicalEnv, key); err == nil && exists {
					return true, http.StatusOK, nil
				}
			}
		}
	}
	if s.deps.K8s != nil && (!hasStore || mode != k8sboot.ModeDay2) {
		k8sSecrets, err := s.deps.K8s.GetBootstrapSecrets(ctx)
		if err != nil {
			return false, http.StatusBadGateway, err
		}
		if mode != k8sboot.ModeDay2 || len(k8sSecrets) > 0 {
			hasStore = true
			for _, key := range spec.SecretKeys {
				if strings.TrimSpace(k8sSecrets[key]) != "" {
					return true, http.StatusOK, nil
				}
			}
		}
	}
	if !hasStore {
		return false, http.StatusServiceUnavailable, oops.In(errDomain).New(errInfisicalStarting)
	}
	return false, http.StatusConflict, oops.In(errDomain).With("engine", spec.ID).Errorf("credentials for engine %q are not configured", spec.ID)
}

func (s *Server) handleSaveEngineModel(w http.ResponseWriter, r *http.Request) {
	var req struct {
		configPRParams

		Engine string `json:"engine"`
		Model  string `json:"model"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	spec, ok := harness.LookupEngine(req.Engine)
	if !ok {
		writeError(w, http.StatusBadRequest, oops.In(errDomain).With("engine", req.Engine).Errorf("unsupported engine %q", req.Engine))
		return
	}
	model, err := validateSafeModelID(req.Model)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	ctx := r.Context()
	if _, status, err := s.hasEngineCredentials(ctx, spec); err != nil {
		writeError(w, status, err)
		return
	}

	resp := map[string]any{
		engineResponseKey: spec.ID,
		"model":           model,
	}
	prParams := s.resolvePRParams(ctx, req.configPRParams)
	if prParams.isConfigured() {
		title, body := engineConfigPRMeta(spec.ID, true)
		prOpts := githubapp.ConfigPROptions{
			AppID:          prParams.AppID,
			InstallationID: prParams.InstallationID,
			PrivateKeyPEM:  prParams.PrivateKeyPEM,
			Owner:          prParams.Owner,
			Repo:           prParams.Repo,
			BaseBranch:     prParams.BaseBranch,
			Branch:         "setup/engine-" + spec.ID,
			Title:          title,
			Body:           body,
			DirectCommit:   true,
		}
		existingCfg, _, err := s.ghApp.ReadFile(ctx, prOpts, configYAMLPath)
		if err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
		mergedCfg, err := harness.MergeEngineConfigYAML(existingCfg, spec.ID, model, true)
		if err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
		prOpts.Files = map[string]string{configYAMLPath: mergedCfg}
		pr, err := s.ghApp.CreateConfigPR(ctx, prOpts)
		if err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
		resp["pr"] = pr
	} else {
		resp["pr_skipped"] = true
	}

	writeJSON(w, http.StatusOK, guard.SanitizeResponse(resp))
}
