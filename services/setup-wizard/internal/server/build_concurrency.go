package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
)

const (
	defaultVanadisRestateURL        = "http://vanadis-restate.default.svc.cluster.local:4026"
	minBuildConcurrency             = 1
	maxBuildConcurrency             = 6
	defaultBootstrapMaxActiveChunks = 1
)

type vanadisConcurrencyPayload struct {
	MaxActiveChunks int  `json:"max_active_chunks"`
	Configured      bool `json:"configured"`
}

type buildConcurrencySettingsResponse struct {
	MaxActiveChunks  int                 `json:"max_active_chunks"`
	Configured       bool                `json:"configured"`
	Min              int                 `json:"min"`
	Max              int                 `json:"max"`
	BootstrapDefault int                 `json:"bootstrap_default"`
	PR               *githubapp.PRResult `json:"pr,omitempty"`
}

func (s *Server) vanadisRestateBaseURL() string {
	if base := strings.TrimRight(strings.TrimSpace(s.deps.VanadisRestateURL), "/"); base != "" {
		return base
	}
	return defaultVanadisRestateURL
}

func (s *Server) fetchJSON(ctx context.Context, targetURL, label string, dst any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, http.NoBody)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "build %s request", label)
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "fetch %s", label)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return oops.In(errDomain).With("status_code", resp.StatusCode).Errorf("%s returned %d", label, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONBodyBytes))
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "read %s", label)
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return oops.In(errDomain).Wrapf(err, "decode %s", label)
	}
	return nil
}

func (s *Server) fetchLiveBuildConcurrency(ctx context.Context) (vanadisConcurrencyPayload, error) {
	var payload vanadisConcurrencyPayload
	if err := s.fetchJSON(ctx, s.vanadisRestateBaseURL()+"/internal/config/build-concurrency", "vanadis-restate build concurrency", &payload); err != nil {
		return vanadisConcurrencyPayload{}, err
	}
	if payload.MaxActiveChunks < minBuildConcurrency || payload.MaxActiveChunks > maxBuildConcurrency {
		return vanadisConcurrencyPayload{}, oops.In(errDomain).With("max_active_chunks", payload.MaxActiveChunks).Errorf("vanadis-restate returned out-of-range max_active_chunks %d", payload.MaxActiveChunks)
	}
	return payload, nil
}

func (s *Server) handleGetBuildConcurrency(w http.ResponseWriter, r *http.Request) {
	payload, err := s.fetchLiveBuildConcurrency(r.Context())
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, buildConcurrencySettingsResponse{
		MaxActiveChunks:  payload.MaxActiveChunks,
		Configured:       payload.Configured,
		Min:              minBuildConcurrency,
		Max:              maxBuildConcurrency,
		BootstrapDefault: defaultBootstrapMaxActiveChunks,
	})
}

func mergeVanadisMaxActiveChunksYAML(existingYAML string, maxActiveChunks int) (string, bool, error) {
	return mergeBootstrapYAMLDoc(existingYAML, "vanadis.yaml", func(doc map[string]any) bool {
		vr, ok := doc["vanadis_restate"].(map[string]any)
		if !ok || vr == nil {
			vr = map[string]any{}
			doc["vanadis_restate"] = vr
		}
		if cur, ok := vr["max_active_chunks"].(int); ok && cur == maxActiveChunks {
			return false
		}
		vr["max_active_chunks"] = maxActiveChunks
		return true
	})
}

func (s *Server) handlePutBuildConcurrency(w http.ResponseWriter, r *http.Request) {
	var req struct {
		configPRParams

		MaxActiveChunks int `json:"max_active_chunks"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.MaxActiveChunks < minBuildConcurrency || req.MaxActiveChunks > maxBuildConcurrency {
		writeError(w, http.StatusBadRequest, oops.In(errDomain).With("max_active_chunks", req.MaxActiveChunks).Errorf("max_active_chunks must be between %d and %d", minBuildConcurrency, maxBuildConcurrency))
		return
	}

	prParams := s.resolvePRParams(r.Context(), req.configPRParams)
	if !prParams.isConfigured() {
		missing := prParams.missingFields()
		writeError(w, http.StatusPreconditionFailed, oops.In(errDomain).
			With("missing_fields", missing).
			Errorf("cannot update build concurrency because GitHub repository configuration is missing (%s)", strings.Join(missing, ", ")))
		return
	}

	readOpts := githubapp.ConfigPROptions{
		AppID:          prParams.AppID,
		InstallationID: prParams.InstallationID,
		PrivateKeyPEM:  prParams.PrivateKeyPEM,
		Owner:          prParams.Owner,
		Repo:           prParams.Repo,
		BaseBranch:     prParams.BaseBranch,
	}
	existingYAML, _, err := s.ghApp.ReadFile(r.Context(), readOpts, vanadisConfigPath)
	if err != nil {
		writeError(w, http.StatusBadGateway, oops.In(errDomain).Wrapf(err, "read existing %s", vanadisConfigPath))
		return
	}

	mergedYAML, _, err := mergeVanadisMaxActiveChunksYAML(existingYAML, req.MaxActiveChunks)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	pr, err := s.ghApp.CreateConfigPR(r.Context(), githubapp.ConfigPROptions{
		AppID:          prParams.AppID,
		InstallationID: prParams.InstallationID,
		PrivateKeyPEM:  prParams.PrivateKeyPEM,
		Owner:          prParams.Owner,
		Repo:           prParams.Repo,
		BaseBranch:     prParams.BaseBranch,
		Branch:         "setup/build-concurrency",
		Title:          fmt.Sprintf("Set vanadis max_active_chunks to %d", req.MaxActiveChunks),
		Body:           fmt.Sprintf("Update vanadis_restate.max_active_chunks to %d in %s via Setup Wizard.", req.MaxActiveChunks, vanadisConfigPath),
		Files:          map[string]string{vanadisConfigPath: mergedYAML},
		DirectCommit:   true,
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	s.maybeReconcileFluxConfig(r.Context(), pr)

	writeJSON(w, http.StatusOK, buildConcurrencySettingsResponse{
		MaxActiveChunks:  req.MaxActiveChunks,
		Configured:       true,
		Min:              minBuildConcurrency,
		Max:              maxBuildConcurrency,
		BootstrapDefault: defaultBootstrapMaxActiveChunks,
		PR:               &pr,
	})
}
