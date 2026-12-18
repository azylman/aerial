package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/azylman/aerial/apps/desktop/internal/installer"
	"github.com/samber/oops"
)

// CorePinUpdateInfo describes the Aerial Core pin update status from setup-wizard.
type CorePinUpdateInfo struct {
	Available          bool     `json:"available"`
	Pinned             bool     `json:"pinned"`
	CurrentCommit      string   `json:"current_commit,omitempty"`
	LatestCommit       string   `json:"latest_commit,omitempty"`
	NextCommit         string   `json:"next_commit,omitempty"`
	PendingCheckpoints int      `json:"pending_checkpoints,omitempty"`
	HasUpdate          bool     `json:"update_available"`
	ChangedServices    []string `json:"changed_services,omitempty"`
}

// CorePinPRResult describes the Pull Request created or updated by a Core pin bump.
type CorePinPRResult struct {
	Number       int    `json:"number"`
	HTMLURL      string `json:"html_url"`
	Branch       string `json:"branch"`
	DirectCommit bool   `json:"direct_commit,omitempty"`
}

// CorePinUpdateResult describes the outcome of POST /api/updates/core-pin.
type CorePinUpdateResult struct {
	Updated            bool             `json:"updated"`
	CurrentCommit      string           `json:"current_commit"`
	LatestCommit       string           `json:"latest_commit"`
	NextCommit         string           `json:"next_commit,omitempty"`
	PendingCheckpoints int              `json:"pending_checkpoints,omitempty"`
	ChangedServices    []string         `json:"changed_services,omitempty"`
	PR                 *CorePinPRResult `json:"pr,omitempty"`
}

// AllUpdatesStatus aggregates update status across Desktop App, VM Runtime, and Aerial Core.
type AllUpdatesStatus struct {
	Desktop    installer.DesktopUpdateInfo `json:"desktop"`
	Runtime    installer.VMUpdateInfo      `json:"runtime"`
	Core       CorePinUpdateInfo           `json:"core"`
	AnyCluster bool                        `json:"any_cluster"`
	AnyUpdate  bool                        `json:"any_update"`
}

// ClusterUpdateResult reports the outcome of applying VM Runtime and Aerial Core updates.
type ClusterUpdateResult struct {
	RuntimeUpdated bool                `json:"runtime_updated"`
	CoreUpdated    bool                `json:"core_updated"`
	Core           CorePinUpdateResult `json:"core"`
}

type desktopUpdateChecker interface {
	CheckDesktopUpdate(ctx context.Context, currentVersion string) (installer.DesktopUpdateInfo, error)
}

type vmUpdateChecker interface {
	CheckVMUpdate(ctx context.Context, currentVersion string) (installer.VMUpdateInfo, error)
}

// CheckForUpdate checks for a newer Aerial Desktop release via the configured fetcher.
func (s *DesktopService) CheckForUpdate(ctx context.Context) (installer.DesktopUpdateInfo, error) {
	checker, ok := s.fetcher.(desktopUpdateChecker)
	if !ok {
		return installer.DesktopUpdateInfo{
			CurrentVersion: s.desktopVersion,
		}, nil
	}
	return checker.CheckDesktopUpdate(ctx, s.desktopVersion)
}

type vmVersionResolver interface {
	ResolveLatestVMVersion(ctx context.Context) (string, error)
}

func (s *DesktopService) installedVMVersion() string {
	s.mu.RLock()
	installed := strings.TrimSpace(s.prefs.InstalledVMVersion)
	s.mu.RUnlock()
	if installed != "" {
		return installed
	}
	return s.releaseVersion
}

func (s *DesktopService) persistInstalledVMVersion(ctx context.Context) {
	resolved := strings.TrimSpace(s.releaseVersion)
	if strings.EqualFold(resolved, "latest") {
		if resolver, ok := s.fetcher.(vmVersionResolver); ok {
			tag, err := resolver.ResolveLatestVMVersion(ctx)
			if err != nil {
				slog.Warn("failed to resolve concrete installed VM version", "error", err)
				return
			}
			resolved = strings.TrimSpace(tag)
		} else {
			return
		}
	}
	if resolved == "" || strings.EqualFold(resolved, "latest") {
		return
	}

	s.mu.Lock()
	changed := s.prefs.InstalledVMVersion != resolved
	s.prefs.InstalledVMVersion = resolved
	prefsToSave := s.prefs
	s.mu.Unlock()

	if changed && s.prefsStore != nil {
		if err := s.prefsStore.Save(prefsToSave); err != nil {
			slog.Warn("failed to save installed VM version", "version", resolved, "error", err)
		}
	}
}

func (s *DesktopService) checkVMUpdate(ctx context.Context) (installer.VMUpdateInfo, error) {
	currentVersion := s.installedVMVersion()
	checker, ok := s.fetcher.(vmUpdateChecker)
	if !ok {
		return installer.VMUpdateInfo{
			CurrentVersion: currentVersion,
		}, nil
	}
	return checker.CheckVMUpdate(ctx, currentVersion)
}

func (s *DesktopService) getCorePinUpdateStatus(ctx context.Context) CorePinUpdateInfo {
	var payload CorePinUpdateInfo
	if !s.getWizardJSON(ctx, "/api/updates/core-pin", &payload) {
		return CorePinUpdateInfo{Available: false}
	}
	return payload
}

func (s *DesktopService) applyCorePinUpdate(ctx context.Context) (CorePinUpdateResult, error) {
	reqCtx, cancel := context.WithTimeout(ctx, buildConcurrencyTimeout)
	defer cancel()

	origin, err := s.resolveWizardOrigin(reqCtx)
	if err != nil {
		return CorePinUpdateResult{}, oops.In(errDomain).Wrapf(err, "resolve setup wizard URL for core pin update")
	}
	endpoint := (&url.URL{
		Scheme: origin.Scheme,
		Host:   origin.Host,
		Path:   "/api/updates/core-pin",
	}).String()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader([]byte(`{}`)))
	if err != nil {
		return CorePinUpdateResult{}, oops.In(errDomain).Wrapf(err, "create core pin update request")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Aerial-Setup", "1")
	req.Header.Set("Origin", origin.String())

	resp, err := s.buildConcurrencyHTTPClient().Do(req)
	if err != nil {
		return CorePinUpdateResult{}, oops.In(errDomain).Wrapf(err, "apply core pin update")
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return CorePinUpdateResult{}, oops.In(errDomain).
			With("status_code", resp.StatusCode).
			Errorf("apply core pin update failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}
	var payload CorePinUpdateResult
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return CorePinUpdateResult{}, oops.In(errDomain).Wrapf(err, "decode core pin update response")
	}
	return payload, nil
}

// CheckAllUpdates concurrently checks Desktop App, VM Runtime, and Aerial Core update status.
// Individual source failures degrade gracefully to empty/unavailable info rather than aborting
// the other sources.
func (s *DesktopService) CheckAllUpdates(ctx context.Context) (AllUpdatesStatus, error) {
	var (
		desktopInfo installer.DesktopUpdateInfo
		desktopErr  error
		runtimeInfo installer.VMUpdateInfo
		runtimeErr  error
		coreInfo    CorePinUpdateInfo
		wg          sync.WaitGroup
	)

	wg.Add(3)
	go func() {
		defer wg.Done()
		desktopInfo, desktopErr = s.CheckForUpdate(ctx)
	}()
	go func() {
		defer wg.Done()
		runtimeInfo, runtimeErr = s.checkVMUpdate(ctx)
	}()
	go func() {
		defer wg.Done()
		coreInfo = s.getCorePinUpdateStatus(ctx)
	}()
	wg.Wait()

	if desktopErr != nil {
		slog.Warn("desktop update check failed; degrading gracefully", "error", desktopErr)
		desktopInfo = installer.DesktopUpdateInfo{CurrentVersion: s.desktopVersion}
	}
	if runtimeErr != nil {
		slog.Warn("VM runtime update check failed; degrading gracefully", "error", runtimeErr)
		runtimeInfo = installer.VMUpdateInfo{CurrentVersion: s.installedVMVersion()}
	}

	anyCluster := runtimeInfo.UpdateAvailable || coreInfo.HasUpdate
	anyUpdate := desktopInfo.UpdateAvailable || anyCluster

	return AllUpdatesStatus{
		Desktop:    desktopInfo,
		Runtime:    runtimeInfo,
		Core:       coreInfo,
		AnyCluster: anyCluster,
		AnyUpdate:  anyUpdate,
	}, nil
}

// ApplyClusterUpdates sequentially applies available VM Runtime and Aerial Core updates.
// It checks only VM Runtime and Aerial Core status so a transient desktop release feed error
// never blocks cluster updates.
func (s *DesktopService) ApplyClusterUpdates(ctx context.Context) (ClusterUpdateResult, error) {
	var (
		runtimeInfo installer.VMUpdateInfo
		runtimeErr  error
		coreInfo    CorePinUpdateInfo
		wg          sync.WaitGroup
	)

	wg.Add(2)
	go func() {
		defer wg.Done()
		runtimeInfo, runtimeErr = s.checkVMUpdate(ctx)
	}()
	go func() {
		defer wg.Done()
		coreInfo = s.getCorePinUpdateStatus(ctx)
	}()
	wg.Wait()

	if runtimeErr != nil {
		slog.Warn("VM runtime update check failed before apply; skipping runtime step", "error", runtimeErr)
	}

	var result ClusterUpdateResult
	if runtimeInfo.UpdateAvailable {
		s.appendActivityLog("updates", "Updating Aerial VM runtime...")
		if err := s.RepullVMImage(ctx); err != nil {
			s.appendActivityLog("updates", fmt.Sprintf("VM runtime update failed: %v", err))
			return result, oops.In(errDomain).Wrapf(err, "apply VM runtime update")
		}
		result.RuntimeUpdated = true
		s.appendActivityLog("updates", "Aerial VM runtime updated")
	}

	if coreInfo.HasUpdate {
		s.appendActivityLog("updates", "Updating Aerial Core pin...")
		coreRes, err := s.applyCorePinUpdate(ctx)
		if err != nil {
			s.appendActivityLog("updates", fmt.Sprintf("Aerial Core update failed: %v", err))
			return result, oops.In(errDomain).Wrapf(err, "apply Aerial Core update")
		}
		result.Core = coreRes
		result.CoreUpdated = coreRes.Updated
		if coreRes.Updated && coreRes.PendingCheckpoints > 0 {
			shortNext := shortCommitSHA(coreRes.NextCommit)
			stepWord := "steps"
			if coreRes.PendingCheckpoints == 1 {
				stepWord = "step"
			}
			if shortNext != "" {
				s.appendActivityLog("updates", fmt.Sprintf("Applied Aerial Core migration checkpoint %s (%d %s remaining; run Update again after rollout finishes)", shortNext, coreRes.PendingCheckpoints, stepWord))
			} else {
				s.appendActivityLog("updates", fmt.Sprintf("Applied Aerial Core migration checkpoint (%d %s remaining; run Update again after rollout finishes)", coreRes.PendingCheckpoints, stepWord))
			}
		} else {
			s.appendActivityLog("updates", "Aerial Core pin updated")
		}
	}

	return result, nil
}

func shortCommitSHA(sha string) string {
	trimmed := strings.TrimSpace(sha)
	if len(trimmed) > 7 {
		return trimmed[:7]
	}
	return trimmed
}
