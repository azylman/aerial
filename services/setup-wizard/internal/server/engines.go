package server

import (
	"context"
	"net/http"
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

func (s *Server) handleEnginesAuth(w http.ResponseWriter, r *http.Request) {
	var (
		upserter harness.SecretUpserter
		storage  string
	)
	if s.deps.Infisical != nil {
		upserter = s.deps.Infisical
		storage = "infisical"
	} else if s.deps.K8s != nil {
		modeInfo, err := s.deps.K8s.DetectMode(r.Context())
		if err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
		// First-Boot staging fallback: merge-patch credentials into Secret/aerial-bootstrap-secrets
		// before Infisical boots. Once Infisical and Flux are ready, DetectMode returns ModeDay2
		// and all credential writes require an active Infisical client.
		if modeInfo.Mode != k8sboot.ModeDay2 {
			upserter = k8sBootstrapUpserter{k8s: s.deps.K8s}
			storage = "bootstrap_secret"
		}
	}
	if upserter == nil {
		writeError(w, http.StatusServiceUnavailable, oops.In(errDomain).New("infisical client not configured"))
		return
	}
	var req struct {
		harness.SaveCredentialsRequest
		configPRParams

		ProjectID string `json:"project_id,omitempty"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	projectID := "bootstrap"
	if storage == "infisical" {
		projectID = strings.TrimSpace(req.ProjectID)
		if projectID == "" {
			projectID = s.resolveProjectID(r.Context(), "")
		}
		if strings.TrimSpace(req.Environment) == "" {
			req.Environment = s.deps.InfisicalEnv
		}
	}
	result, err := harness.SaveEngineCredentials(r.Context(), upserter, projectID, req.SaveCredentialsRequest)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	resp := map[string]any{
		"engine":       result.Engine,
		"model":        result.Model,
		"stored_keys":  result.StoredKeys,
		"patch_needed": result.PatchNeeded,
		"storage":      storage,
	}
	prParams := s.resolvePRParams(req.configPRParams)
	if result.PatchNeeded && prParams.isConfigured() {
		prOpts := githubapp.ConfigPROptions{
			AppID:          prParams.AppID,
			InstallationID: prParams.InstallationID,
			PrivateKeyPEM:  prParams.PrivateKeyPEM,
			Owner:          prParams.Owner,
			Repo:           prParams.Repo,
			BaseBranch:     prParams.BaseBranch,
			Branch:         "setup/engine-" + result.Engine,
			Title:          "Set default LLM engine to " + result.Engine,
			Body:           "Update default engine/model in config.yaml via Setup Wizard.",
			DirectCommit:   s.isFirstBoot(r.Context()),
		}
		existingCfg, _, err := s.ghApp.ReadFile(r.Context(), prOpts, configYAMLPath)
		if err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
		mergedCfg, err := harness.MergeConfigYAML(existingCfg, result.Engine, result.Model)
		if err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
		prOpts.Files = map[string]string{configYAMLPath: mergedCfg}
		pr, err := s.ghApp.CreateConfigPR(r.Context(), prOpts)
		if err != nil {
			writeError(w, http.StatusBadGateway, err)
			return
		}
		resp["pr"] = pr
	} else if result.PatchNeeded {
		resp["pr_skipped"] = true
	}
	writeJSON(w, http.StatusOK, guard.SanitizeResponse(resp))
}
