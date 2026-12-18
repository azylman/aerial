package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/setup-wizard/internal/addons"
	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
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

func (s *Server) handleGetCorePinUpdate(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	prParams := s.resolvePRParams(ctx, configPRParams{})
	if !prParams.isConfigured() || s.deps.CorePin == nil {
		writeJSON(w, http.StatusOK, CorePinUpdateStatus{Available: false})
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
		writeError(w, http.StatusBadGateway, oops.In(errDomain).Wrapf(snapErr, "fetch latest core pin"))
		return
	}
	if overridesErr != nil {
		writeError(w, http.StatusBadGateway, oops.In(errDomain).Wrapf(overridesErr, "read %s", clusterOverridesPath))
		return
	}
	if corePinErr != nil {
		writeError(w, http.StatusBadGateway, oops.In(errDomain).Wrapf(corePinErr, "read %s", corePinPath))
		return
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

	writeJSON(w, http.StatusOK, CorePinUpdateStatus{
		Available:          true,
		Pinned:             pinned,
		CurrentCommit:      currentCommit,
		LatestCommit:       snap.Commit,
		NextCommit:         nextCommit,
		PendingCheckpoints: pendingCheckpoints,
		UpdateAvailable:    updateAvailable,
		ChangedServices:    changedServices,
	})
}

func (s *Server) handleApplyCorePinUpdate(w http.ResponseWriter, r *http.Request) {
	var req configPRParams
	if err := decodeOptionalJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	ctx := r.Context()
	prParams := s.resolvePRParams(ctx, req)
	if !prParams.isConfigured() {
		missing := prParams.missingFields()
		writeError(w, http.StatusPreconditionFailed, oops.In(errDomain).
			With("missing_fields", missing).
			Errorf("cannot update core pin because GitHub repository configuration is missing (%s)", strings.Join(missing, ", ")))
		return
	}
	if s.deps.CorePin == nil {
		writeError(w, http.StatusServiceUnavailable, oops.In(errDomain).New("core pin fetcher is not configured"))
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
		writeError(w, http.StatusBadGateway, oops.In(errDomain).Wrapf(snapErr, "fetch latest core pin"))
		return
	}
	if overridesErr != nil {
		writeError(w, http.StatusBadGateway, oops.In(errDomain).Wrapf(overridesErr, "read %s", clusterOverridesPath))
		return
	}
	if corePinErr != nil {
		writeError(w, http.StatusBadGateway, oops.In(errDomain).Wrapf(corePinErr, "read %s", corePinPath))
		return
	}
	if kustErr != nil {
		writeError(w, http.StatusBadGateway, oops.In(errDomain).Wrapf(kustErr, "read %s", kustomizationYAMLPath))
		return
	}

	currentCommit := ExtractCurrentCorePinCommit(overridesYAML)
	if currentCommit == "" {
		writeError(w, http.StatusPreconditionFailed, oops.In(errDomain).New("cannot update core pin because cluster is not pinned to a specific commit"))
		return
	}
	target, pendingCheckpoints := ResolveNextCorePinTarget(currentCommit, snap)
	currentTags := ExtractCurrentCorePinTags(corePinYAML)
	changedServices := DiffCorePinTags(currentTags, target.Tags)

	files, err := buildCorePinUpdateFiles(target, overridesYAML, overridesExists, corePinYAML, corePinExists, kustYAML, kustExists)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	if len(files) == 0 {
		writeJSON(w, http.StatusOK, CorePinUpdateResult{
			Updated:       false,
			CurrentCommit: target.Commit,
			LatestCommit:  snap.Commit,
		})
		return
	}

	shortSHA := target.Commit
	if len(shortSHA) > 12 {
		shortSHA = shortSHA[:12]
	}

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
		writeError(w, http.StatusBadGateway, err)
		return
	}
	s.maybeReconcileFluxConfig(ctx, pr)

	var nextCommit string
	if pendingCheckpoints > 0 {
		nextCommit = target.Commit
	}
	writeJSON(w, http.StatusOK, CorePinUpdateResult{
		Updated:            true,
		CurrentCommit:      currentCommit,
		LatestCommit:       snap.Commit,
		NextCommit:         nextCommit,
		PendingCheckpoints: pendingCheckpoints,
		ChangedServices:    changedServices,
		PR:                 &pr,
	})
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
