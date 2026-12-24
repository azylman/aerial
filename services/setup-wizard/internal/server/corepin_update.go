package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/setup-wizard/internal/addons"
	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
)

const (
	legacyImagePullSecretNamespace = "default"
	legacyImagePullSecretName      = "ghcr-creds"
	legacyImagePullSecretTimeout   = 5 * time.Second
)

// CorePinUpdateStatus describes whether an Aerial Core pin update is available
// for the cluster's aerial-config repository.
type CorePinUpdateStatus struct {
	Available          bool     `json:"available"`
	Pinned             bool     `json:"pinned"`
	CurrentCommit      string   `json:"current_commit,omitempty"`
	LatestCommit       string   `json:"latest_commit,omitempty"`
	NextCommit         string   `json:"next_commit,omitempty"`
	PendingCheckpoints int      `json:"pending_checkpoints,omitempty"`
	UpdateAvailable    bool     `json:"update_available"`
	ChangedServices    []string `json:"changed_services,omitempty"`
}

// CorePinUpdateResult describes the outcome of applying an Aerial Core pin update.
type CorePinUpdateResult struct {
	Updated            bool                `json:"updated"`
	CurrentCommit      string              `json:"current_commit"`
	LatestCommit       string              `json:"latest_commit"`
	NextCommit         string              `json:"next_commit,omitempty"`
	PendingCheckpoints int                 `json:"pending_checkpoints,omitempty"`
	ChangedServices    []string            `json:"changed_services,omitempty"`
	PR                 *githubapp.PRResult `json:"pr,omitempty"`
}

func decodeOptionalJSON(r *http.Request, dst any) error {
	if r.Body == nil {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxJSONBodyBytes))
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "read request body")
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return nil
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return oops.In(errDomain).Wrapf(err, "decode json request")
	}
	return nil
}

func shortCommitSHA(sha string) string {
	trimmed := strings.TrimSpace(sha)
	if len(trimmed) > 12 {
		return trimmed[:12]
	}
	return trimmed
}

func (s *Server) getCorePinUpdateStatus(ctx context.Context) (CorePinUpdateStatus, int, error) {
	prParams := s.resolvePRParams(ctx, configPRParams{})
	if !prParams.isConfigured() || s.deps.CorePin == nil {
		return CorePinUpdateStatus{Available: false}, http.StatusOK, nil
	}

	readOpts := githubapp.ConfigPROptions{
		AppID:          prParams.AppID,
		InstallationID: prParams.InstallationID,
		PrivateKeyPEM:  prParams.PrivateKeyPEM,
		Owner:          prParams.Owner,
		Repo:           prParams.Repo,
		BaseBranch:     prParams.BaseBranch,
	}

	var (
		snap          CorePinSnapshot
		snapErr       error
		overridesYAML string
		overridesErr  error
		corePinYAML   string
		corePinErr    error
		wg            sync.WaitGroup
	)

	wg.Add(3)
	go func() {
		defer wg.Done()
		snap, snapErr = s.deps.CorePin.FetchCorePin(ctx)
	}()
	go func() {
		defer wg.Done()
		overridesYAML, _, overridesErr = s.ghApp.ReadFile(ctx, readOpts, clusterOverridesPath)
	}()
	go func() {
		defer wg.Done()
		corePinYAML, _, corePinErr = s.ghApp.ReadFile(ctx, readOpts, corePinPath)
	}()
	wg.Wait()

	if snapErr != nil {
		return CorePinUpdateStatus{}, http.StatusBadGateway, oops.In(errDomain).Wrapf(snapErr, "fetch latest core pin")
	}
	if overridesErr != nil {
		return CorePinUpdateStatus{}, http.StatusBadGateway, oops.In(errDomain).Wrapf(overridesErr, "read %s", clusterOverridesPath)
	}
	if corePinErr != nil {
		return CorePinUpdateStatus{}, http.StatusBadGateway, oops.In(errDomain).Wrapf(corePinErr, "read %s", corePinPath)
	}

	currentCommit := ExtractCurrentCorePinCommit(overridesYAML)
	pinned := currentCommit != ""
	var (
		changedServices    []string
		nextCommit         string
		pendingCheckpoints int
	)
	if pinned {
		target, pending := ResolveNextCorePinTarget(currentCommit, snap)
		pendingCheckpoints = pending
		if pendingCheckpoints > 0 {
			nextCommit = target.Commit
		}
		currentTags := ExtractCurrentCorePinTags(corePinYAML)
		changedServices = DiffCorePinTags(currentTags, target.Tags)
	}
	updateAvailable := pinned && currentCommit != snap.Commit

	return CorePinUpdateStatus{
		Available:          true,
		Pinned:             pinned,
		CurrentCommit:      currentCommit,
		LatestCommit:       snap.Commit,
		NextCommit:         nextCommit,
		PendingCheckpoints: pendingCheckpoints,
		UpdateAvailable:    updateAvailable,
		ChangedServices:    changedServices,
	}, http.StatusOK, nil
}

func (s *Server) handleGetCorePinUpdate(w http.ResponseWriter, r *http.Request) {
	status, code, err := s.getCorePinUpdateStatus(r.Context())
	if err != nil {
		writeError(w, code, err)
		return
	}
	writeJSON(w, code, status)
}

func (s *Server) applyCorePinUpdate(ctx context.Context, req configPRParams) (CorePinUpdateResult, int, error) {
	prParams := s.resolvePRParams(ctx, req)
	if !prParams.isConfigured() {
		missing := prParams.missingFields()
		return CorePinUpdateResult{}, http.StatusPreconditionFailed, oops.In(errDomain).
			With("missing_fields", missing).
			Errorf("cannot update core pin because GitHub repository configuration is missing (%s)", strings.Join(missing, ", "))
	}
	if s.deps.CorePin == nil {
		return CorePinUpdateResult{}, http.StatusServiceUnavailable, oops.In(errDomain).New("core pin fetcher is not configured")
	}

	readOpts := githubapp.ConfigPROptions{
		AppID:          prParams.AppID,
		InstallationID: prParams.InstallationID,
		PrivateKeyPEM:  prParams.PrivateKeyPEM,
		Owner:          prParams.Owner,
		Repo:           prParams.Repo,
		BaseBranch:     prParams.BaseBranch,
	}

	var (
		snap            CorePinSnapshot
		snapErr         error
		overridesYAML   string
		overridesExists bool
		overridesErr    error
		corePinYAML     string
		corePinExists   bool
		corePinErr      error
		kustYAML        string
		kustExists      bool
		kustErr         error
		wg              sync.WaitGroup
	)

	wg.Add(4)
	go func() {
		defer wg.Done()
		snap, snapErr = s.deps.CorePin.FetchCorePin(ctx)
	}()
	go func() {
		defer wg.Done()
		overridesYAML, overridesExists, overridesErr = s.ghApp.ReadFile(ctx, readOpts, clusterOverridesPath)
	}()
	go func() {
		defer wg.Done()
		corePinYAML, corePinExists, corePinErr = s.ghApp.ReadFile(ctx, readOpts, corePinPath)
	}()
	go func() {
		defer wg.Done()
		kustYAML, kustExists, kustErr = s.ghApp.ReadFile(ctx, readOpts, kustomizationYAMLPath)
	}()
	wg.Wait()

	if snapErr != nil {
		return CorePinUpdateResult{}, http.StatusBadGateway, oops.In(errDomain).Wrapf(snapErr, "fetch latest core pin")
	}
	if overridesErr != nil {
		return CorePinUpdateResult{}, http.StatusBadGateway, oops.In(errDomain).Wrapf(overridesErr, "read %s", clusterOverridesPath)
	}
	if corePinErr != nil {
		return CorePinUpdateResult{}, http.StatusBadGateway, oops.In(errDomain).Wrapf(corePinErr, "read %s", corePinPath)
	}
	if kustErr != nil {
		return CorePinUpdateResult{}, http.StatusBadGateway, oops.In(errDomain).Wrapf(kustErr, "read %s", kustomizationYAMLPath)
	}

	currentCommit := ExtractCurrentCorePinCommit(overridesYAML)
	if currentCommit == "" {
		return CorePinUpdateResult{}, http.StatusPreconditionFailed, oops.In(errDomain).New("cannot update core pin because cluster is not pinned to a specific commit")
	}
	target, pendingCheckpoints := ResolveNextCorePinTarget(currentCommit, snap)
	currentTags := ExtractCurrentCorePinTags(corePinYAML)
	changedServices := DiffCorePinTags(currentTags, target.Tags)

	files, err := buildCorePinUpdateFiles(target, overridesYAML, overridesExists, corePinYAML, corePinExists, kustYAML, kustExists)
	if err != nil {
		return CorePinUpdateResult{}, http.StatusInternalServerError, err
	}

	// Run before the no-op early return so already-current or externally
	// updated clusters still silence draining legacy pods referencing ghcr-creds.
	s.EnsureLegacyImagePullSecret(ctx)

	if len(files) == 0 {
		return CorePinUpdateResult{
			Updated:       false,
			CurrentCommit: target.Commit,
			LatestCommit:  snap.Commit,
		}, http.StatusOK, nil
	}

	shortSHA := shortCommitSHA(target.Commit)

	pr, err := s.ghApp.CreateConfigPR(ctx, githubapp.ConfigPROptions{
		AppID:          prParams.AppID,
		InstallationID: prParams.InstallationID,
		PrivateKeyPEM:  prParams.PrivateKeyPEM,
		Owner:          prParams.Owner,
		Repo:           prParams.Repo,
		BaseBranch:     prParams.BaseBranch,
		Branch:         "setup/core-pin-update",
		Title:          "Update Aerial core pin to " + shortSHA,
		Body:           "Update Aerial core pin to " + shortSHA + " via Setup Wizard.",
		Files:          files,
		DirectCommit:   true,
	})
	if err != nil {
		return CorePinUpdateResult{}, http.StatusBadGateway, err
	}
	s.maybeReconcileFluxConfig(ctx, pr)

	var nextCommit string
	if pendingCheckpoints > 0 {
		nextCommit = target.Commit
	}
	return CorePinUpdateResult{
		Updated:            true,
		CurrentCommit:      currentCommit,
		LatestCommit:       snap.Commit,
		NextCommit:         nextCommit,
		PendingCheckpoints: pendingCheckpoints,
		ChangedServices:    changedServices,
		PR:                 &pr,
	}, http.StatusOK, nil
}

// EnsureLegacyImagePullSecret best-effort ensures Secret/ghcr-creds exists in
// namespace default when any pod still references it (e.g. legacy eri-restate
// pods kept alive to drain invocations after a core upgrade).
func (s *Server) EnsureLegacyImagePullSecret(ctx context.Context) {
	if s.deps.K8s == nil || ctx.Err() != nil {
		return
	}
	reqCtx, cancel := context.WithTimeout(ctx, legacyImagePullSecretTimeout)
	defer cancel()
	created, err := s.deps.K8s.EnsureLegacyImagePullSecretIfReferenced(reqCtx, legacyImagePullSecretNamespace, legacyImagePullSecretName)
	if err != nil {
		slog.WarnContext(ctx, "best-effort legacy image pull secret check failed",
			"namespace", legacyImagePullSecretNamespace,
			"secret_name", legacyImagePullSecretName,
			"error", err,
		)
		return
	}
	if created {
		slog.InfoContext(ctx, "ensured legacy image pull secret for draining pods",
			"namespace", legacyImagePullSecretNamespace,
			"secret_name", legacyImagePullSecretName,
		)
	}
}

func (s *Server) handleApplyCorePinUpdate(w http.ResponseWriter, r *http.Request) {
	var req configPRParams
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	result, code, err := s.applyCorePinUpdate(r.Context(), req)
	if err != nil {
		writeError(w, code, err)
		return
	}
	writeJSON(w, code, result)
}

func buildCorePinUpdateFiles(
	snap CorePinSnapshot,
	overridesYAML string,
	overridesExists bool,
	corePinYAML string,
	corePinExists bool,
	kustYAML string,
	kustExists bool,
) (map[string]string, error) {
	files := make(map[string]string)
	if overridesExists {
		if patched, changed := PatchClusterOverridesCorePin(overridesYAML, snap.Commit); changed {
			files[clusterOverridesPath] = patched
		}
	}

	renderedCorePin := RenderCorePinConfigMap(snap.Tags)
	if !corePinExists || corePinYAML != renderedCorePin {
		files[corePinPath] = renderedCorePin
	}

	if kustExists {
		mergedKust, kustChanged, err := addons.MergeKustomizationResources(kustYAML, []string{"core-pin.yaml"})
		if err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "merge %s", kustomizationYAMLPath)
		}
		if kustChanged {
			files[kustomizationYAMLPath] = mergedKust
		}
	}
	return files, nil
}
