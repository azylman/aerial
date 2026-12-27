package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/azylman/aerial/apps/desktop/internal/installer"
	"github.com/azylman/aerial/apps/desktop/internal/vm"
	"github.com/samber/oops"
)

// CorePinUpdateInfo describes the Aerial Core pin update status from setup-wizard.
type CorePinUpdateInfo struct {
	Available          bool     `json:"available"`
	LegacyWizard       bool     `json:"legacy_wizard,omitempty"`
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

func (s *DesktopService) supportsLegacyVMVersionUpdate(ctx context.Context) bool {
	if _, ok := s.driver.(vm.RuntimeRefresher); !ok {
		return false
	}
	statusCtx, cancel := context.WithTimeout(ctx, buildConcurrencyTimeout)
	defer cancel()
	st, err := s.driver.Status(statusCtx)
	return err == nil && st.State != vm.VMStateNotInstalled && st.State != vm.VMStateError
}

func (s *DesktopService) checkVMUpdate(ctx context.Context) (installer.VMUpdateInfo, error) {
	currentVersion := s.installedVMVersion()
	checker, ok := s.fetcher.(vmUpdateChecker)
	if !ok {
		return installer.VMUpdateInfo{
			CurrentVersion: currentVersion,
		}, nil
	}
	info, err := checker.CheckVMUpdate(ctx, currentVersion)
	if err != nil {
		return installer.VMUpdateInfo{}, err
	}
	if !info.UpdateAvailable &&
		strings.TrimSpace(info.LatestVersion) != "" &&
		strings.EqualFold(strings.TrimSpace(currentVersion), "latest") &&
		strings.EqualFold(strings.TrimSpace(info.CurrentVersion), "latest") &&
		s.supportsLegacyVMVersionUpdate(ctx) {
		info.UpdateAvailable = true
	}
	return info, nil
}

func (s *DesktopService) getCorePinUpdateStatus(ctx context.Context) CorePinUpdateInfo {
	reqCtx, cancel := context.WithTimeout(ctx, buildConcurrencyTimeout)
	defer cancel()

	st, err := s.driver.Status(reqCtx)
	if err != nil || st.State != vm.VMStateRunning {
		return CorePinUpdateInfo{Available: false}
	}

	origin, err := s.resolveWizardOrigin(reqCtx)
	if err != nil {
		return CorePinUpdateInfo{Available: false}
	}

	originStr := origin.Scheme + "://" + origin.Host
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, originStr+"/api/updates/core-pin", http.NoBody)
	if err != nil {
		return CorePinUpdateInfo{Available: false}
	}
	req.Header.Set("X-Aerial-Setup", "1")
	req.Header.Set("Origin", originStr)

	resp, err := s.buildConcurrencyHTTPClient().Do(req)
	if err != nil {
		return CorePinUpdateInfo{Available: false}
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	switch resp.StatusCode {
	case http.StatusNotFound:
		return CorePinUpdateInfo{Available: false, LegacyWizard: true}
	case http.StatusOK:
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if readErr != nil {
			return CorePinUpdateInfo{Available: false}
		}
		var payload CorePinUpdateInfo
		if unmarshalErr := json.Unmarshal(body, &payload); unmarshalErr != nil {
			return CorePinUpdateInfo{Available: false}
		}
		return payload
	default:
		return CorePinUpdateInfo{Available: false}
	}
}

func (s *DesktopService) applyCorePinUpdate(ctx context.Context) (CorePinUpdateResult, error) {
	reqCtx, cancel := context.WithTimeout(ctx, corePinUpdateTimeout)
	defer cancel()

	origin, err := s.resolveWizardOrigin(reqCtx)
	if err != nil {
		return CorePinUpdateResult{}, oops.In(errDomain).Wrapf(err, "resolve setup wizard URL for core pin update")
	}
	statusCode, respBody, err := s.postWizardJSON(reqCtx, origin, "/api/updates/core-pin", []byte(`{}`), corePinUpdateTimeout, "apply core pin update")
	if err != nil {
		return CorePinUpdateResult{}, err
	}
	if statusCode != http.StatusOK {
		return CorePinUpdateResult{}, oops.In(errDomain).
			With("status_code", statusCode).
			Errorf("apply core pin update failed (%d): %s", statusCode, strings.TrimSpace(string(respBody)))
	}
	var payload CorePinUpdateResult
	if err := json.Unmarshal(respBody, &payload); err != nil {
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

func (s *DesktopService) resumeCoreReconciliation(ctx context.Context) {
	resumer, ok := s.driver.(vm.CoreReconcileResumer)
	if !ok {
		return
	}
	resumeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), vm.CoreReconcileResumeTimeout)
	defer cancel()
	const maxAttempts = 3
	backoff := 100 * time.Millisecond
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := resumer.ResumeCoreReconciliation(resumeCtx); err == nil {
			return
		} else {
			lastErr = err
		}
		if attempt == maxAttempts {
			break
		}
		timer := time.NewTimer(backoff)
		select {
		case <-resumeCtx.Done():
			timer.Stop()
			lastErr = resumeCtx.Err()
		case <-timer.C:
		}
		if resumeCtx.Err() != nil {
			break
		}
		backoff *= 2
	}
	if errors.Is(lastErr, vm.ErrCoreSuspendStateRead) {
		slog.Warn("could not check Flux aerial-core/aerial-config suspension state", "error", lastErr)
		s.appendActivityLog("updates", fmt.Sprintf("Warning: could not check Flux aerial-core/aerial-config suspension state: %v", lastErr))
		return
	}
	slog.Warn("failed to resume Flux aerial-core/aerial-config reconciliation", "error", lastErr, "recovery_command", vm.ManualResumeCoreCmd)
	s.appendActivityLog("updates", fmt.Sprintf("Warning: failed to resume Flux aerial-core/aerial-config reconciliation: %v (run inside VM: %s)", lastErr, vm.ManualResumeCoreCmd))
}

func (s *DesktopService) pruneDiskBeforeUpdate(ctx context.Context) {
	pruner, ok := s.driver.(vm.DiskPruner)
	if !ok {
		return
	}
	s.appendActivityLog("updates", "Clearing stale VM caches before update...")
	pruneCtx, cancel := context.WithTimeout(ctx, preRolloutPruneTimeout)
	defer cancel()
	if err := pruner.PruneDisk(pruneCtx); err != nil {
		slog.Warn("pre-rollout VM disk cleanup failed; continuing update", "error", err)
		s.appendActivityLog("updates", fmt.Sprintf("Warning: VM cache cleanup failed (continuing update): %v", err))
	}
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

	pruned := false
	var result ClusterUpdateResult
	if runtimeInfo.UpdateAvailable {
		s.pruneDiskBeforeUpdate(ctx)
		pruned = true
		s.appendActivityLog("updates", "Updating Aerial VM runtime...")
		if err := s.RepullVMImage(ctx); err != nil {
			s.appendActivityLog("updates", fmt.Sprintf("VM runtime update failed: %v", err))
			return result, oops.In(errDomain).Wrapf(err, "apply VM runtime update")
		}
		result.RuntimeUpdated = true
		s.appendActivityLog("updates", "Aerial VM runtime updated")
	}

	if result.RuntimeUpdated && !coreInfo.Available && !coreInfo.LegacyWizard {
		coreInfo = s.getCorePinUpdateStatus(ctx)
	}
	// Always attempt recovery of any aerial-core suspension left behind by an earlier
	// interrupted or failed legacy bootstrap once the VM is reachable, including on runs
	// that skip the legacy-bootstrap branch or fail during the core-pin POST.
	if coreInfo.Available || coreInfo.LegacyWizard {
		defer s.resumeCoreReconciliation(ctx)
	}

	if coreInfo.LegacyWizard {
		if bootstrapper, ok := s.driver.(vm.LegacyWizardBootstrapper); ok {
			if !pruned {
				s.pruneDiskBeforeUpdate(ctx)
				pruned = true
			}
			s.appendActivityLog("updates", "Upgrading legacy setup-wizard...")
			if err := bootstrapper.BootstrapLegacySetupWizard(ctx); err != nil {
				s.appendActivityLog("updates", fmt.Sprintf("Legacy setup-wizard bootstrap failed: %v", err))
				return result, oops.In(errDomain).Wrapf(err, "bootstrap legacy setup-wizard")
			}
			s.appendActivityLog("updates", "Legacy setup-wizard upgraded")
			coreInfo = s.getCorePinUpdateStatus(ctx)
		}
	}

	if coreInfo.HasUpdate {
		if !pruned {
			s.pruneDiskBeforeUpdate(ctx)
		}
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

const (
	maxSelfUpdateErrorBytes = 1024
	progressEmitInterval    = 200 * time.Millisecond
)

func (s *DesktopService) downloadProgressCallback(startedAt int64) installer.ProgressFunc {
	return s.downloadProgressCallbackForStage(startedAt, "downloading", "Downloading Aerial...")
}

func (s *DesktopService) downloadProgressCallbackForStage(startedAt int64, stage, defaultMsg string) installer.ProgressFunc {
	var (
		lastEmit         time.Time
		lastBytes        int64
		smoothedRate     float64
		lastLoggedBucket int
		lastLoggedPart   int
	)
	return func(downloaded, total int64) {
		now := time.Now()
		done := total > 0 && downloaded >= total
		if !done && !lastEmit.IsZero() && now.Sub(lastEmit) < progressEmitInterval {
			return
		}

		if !lastEmit.IsZero() {
			elapsed := now.Sub(lastEmit).Seconds()
			deltaBytes := downloaded - lastBytes
			if elapsed > 0 && deltaBytes > 0 {
				instantRate := float64(deltaBytes) / elapsed
				if smoothedRate == 0 {
					smoothedRate = instantRate
				} else {
					smoothedRate = 0.3*instantRate + 0.7*smoothedRate
				}
			}
		}
		lastEmit = now
		lastBytes = downloaded

		indeterminate := total <= 0
		pct := 0.0
		if !indeterminate {
			pct = float64(downloaded) / float64(total) * 100
			if pct > 100 {
				pct = 100
			}
		}

		s.mu.RLock()
		partIndex := s.partIndex
		partCount := s.partCount
		s.mu.RUnlock()

		if partIndex != lastLoggedPart {
			lastLoggedPart = partIndex
			lastLoggedBucket = 0
		}
		if !indeterminate {
			bucket := int(pct) / 10 * 10
			if bucket >= 10 && bucket > lastLoggedBucket {
				lastLoggedBucket = bucket
				dlMB := float64(downloaded) / (1024 * 1024)
				totMB := float64(total) / (1024 * 1024)
				rateMB := smoothedRate / (1024 * 1024)
				if partIndex > 0 && partCount > 0 {
					s.appendActivityLog("install", fmt.Sprintf("Downloading part %d/%d: %d%% (%.1f / %.1f MB, %.1f MB/s)", partIndex, partCount, bucket, dlMB, totMB, rateMB))
				} else {
					label := "image"
					if stage == "app_downloading" {
						label = "update"
					}
					s.appendActivityLog("install", fmt.Sprintf("Downloading %s: %d%% (%.1f / %.1f MB, %.1f MB/s)", label, bucket, dlMB, totMB, rateMB))
				}
			}
		}

		msg := defaultMsg
		if partIndex > 0 && partCount > 0 {
			msg = fmt.Sprintf("Downloading Aerial (part %d of %d)...", partIndex, partCount)
		}

		s.emitProgress(ProgressEvent{
			Stage:         stage,
			Percent:       pct,
			Indeterminate: indeterminate,
			Downloaded:    downloaded,
			Total:         total,
			BytesPerSec:   int64(smoothedRate),
			PartIndex:     partIndex,
			PartCount:     partCount,
			Message:       msg,
			StartedAt:     startedAt,
		})
	}
}

// SelfUpdater downloads, stages, signs, and applies a macOS desktop app update in place.
type SelfUpdater interface {
	FetchArchive(ctx context.Context, tag, goarch, destDir string, progress installer.ProgressFunc) (string, error)
	StageBundle(ctx context.Context, archivePath, parentDir string) (stageDir, stagedApp string, err error)
	SignBundle(ctx context.Context, stagedApp string) error
	SpawnUpdater(args installer.MacUpdaterArgs) error
}

// SetForceQuitter attaches or replaces the dialog-bypassing quit callback used by self-update.
func (s *DesktopService) SetForceQuitter(quitter func()) {
	s.mu.Lock()
	s.forceQuitter = quitter
	s.mu.Unlock()
}

func readSelfUpdateError(path string) string {
	if path == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxSelfUpdateErrorBytes))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func (s *DesktopService) clearSelfUpdateErrorFile() error {
	if s.selfUpdateErrorPath == "" {
		return nil
	}
	if err := os.Remove(s.selfUpdateErrorPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return oops.In(errDomain).With("path", s.selfUpdateErrorPath).Wrapf(err, "clear self-update error file")
	}
	return nil
}

// ClearSelfUpdateError removes the persisted post-rollback self-update error file, if present.
func (s *DesktopService) ClearSelfUpdateError() error {
	return s.clearSelfUpdateErrorFile()
}

func (s *DesktopService) supportsSelfUpdate() bool {
	return s.selfUpdater != nil &&
		s.appBundlePath != "" &&
		s.desktopVersion != "" &&
		!strings.EqualFold(s.desktopVersion, "dev")
}

// UpdateDesktopApp downloads, stages, signs, and applies a macOS desktop update in place,
// spawning a detached swap/relaunch updater and calling the dialog-bypassing force quitter.
// It returns true when a relaunch was initiated and false when no update was available.
func (s *DesktopService) UpdateDesktopApp(ctx context.Context) (bool, error) {
	if !s.supportsSelfUpdate() {
		return false, oops.In(errDomain).New("in-app self-update is not supported on this installation")
	}
	s.mu.RLock()
	forceQuitter := s.forceQuitter
	s.mu.RUnlock()
	if forceQuitter == nil {
		return false, oops.In(errDomain).New("force quitter is not configured")
	}

	startedAt, err := s.tryBeginOperation("self_update", false)
	if err != nil {
		return false, err
	}
	ended := false
	defer func() {
		if !ended {
			s.endOperation()
		}
	}()

	info, err := s.CheckForUpdate(ctx)
	if err != nil {
		return false, oops.In(errDomain).Wrapf(err, "check desktop update before installing")
	}
	if !info.UpdateAvailable {
		if rmErr := s.clearSelfUpdateErrorFile(); rmErr != nil {
			slog.Warn("failed to clear stale self-update error file", "path", s.selfUpdateErrorPath, "error", rmErr)
		}
		return false, nil
	}
	tag := strings.TrimSpace(info.LatestVersion)
	if err := installer.ValidateDesktopReleaseTag(tag); err != nil {
		return false, oops.In(errDomain).Wrapf(err, "validate desktop release tag")
	}

	if rmErr := s.clearSelfUpdateErrorFile(); rmErr != nil {
		slog.Warn("failed to clear previous self-update error file", "path", s.selfUpdateErrorPath, "error", rmErr)
	}

	parentDir := filepath.Dir(s.appBundlePath)
	downloadDir, err := os.MkdirTemp(parentDir, ".aerial-download-*")
	if err != nil {
		return false, oops.In(errDomain).With("parent_dir", parentDir).Wrapf(err, "create desktop update download directory")
	}
	defer func() { _ = os.RemoveAll(downloadDir) }()

	s.appendActivityLog("updates", fmt.Sprintf("Downloading Aerial Desktop %s...", tag))
	s.emitProgress(ProgressEvent{
		Stage:          "app_downloading",
		Indeterminate:  true,
		NonCancellable: true,
		Message:        "Downloading Aerial update...",
		StartedAt:      startedAt,
	})

	archivePath, err := s.selfUpdater.FetchArchive(
		ctx,
		tag,
		runtime.GOARCH,
		downloadDir,
		s.downloadProgressCallbackForStage(startedAt, "app_downloading", "Downloading Aerial update..."),
	)
	if err != nil {
		s.clearProgress()
		s.appendActivityLog("updates", fmt.Sprintf("Failed to download desktop update: %v", err))
		return false, oops.In(errDomain).Wrapf(err, "download desktop update")
	}

	s.emitProgress(ProgressEvent{
		Stage:          "app_staging",
		Indeterminate:  true,
		NonCancellable: true,
		Message:        "Preparing Aerial update...",
		StartedAt:      startedAt,
	})
	stageDir, stagedApp, err := s.selfUpdater.StageBundle(ctx, archivePath, parentDir)
	if err != nil {
		s.clearProgress()
		s.appendActivityLog("updates", fmt.Sprintf("Failed to stage desktop update: %v", err))
		return false, oops.In(errDomain).Wrapf(err, "stage desktop update")
	}
	_ = os.RemoveAll(downloadDir)
	spawned := false
	defer func() {
		if !spawned {
			_ = os.RemoveAll(stageDir)
		}
	}()

	s.emitProgress(ProgressEvent{
		Stage:          "app_staging",
		Indeterminate:  true,
		NonCancellable: true,
		Message:        "Verifying app signature...",
		StartedAt:      startedAt,
	})
	if err := s.selfUpdater.SignBundle(ctx, stagedApp); err != nil {
		s.clearProgress()
		s.appendActivityLog("updates", fmt.Sprintf("Failed to sign desktop update: %v", err))
		return false, oops.In(errDomain).Wrapf(err, "sign desktop update")
	}

	backupDir, err := os.MkdirTemp(parentDir, ".aerial-backup-*")
	if err != nil {
		s.clearProgress()
		return false, oops.In(errDomain).With("parent_dir", parentDir).Wrapf(err, "create desktop update backup directory")
	}
	if err := os.Chmod(backupDir, 0o700); err != nil {
		_ = os.RemoveAll(backupDir)
		s.clearProgress()
		return false, oops.In(errDomain).With("backup_dir", backupDir).Wrapf(err, "set backup directory permissions")
	}
	defer func() {
		if !spawned {
			_ = os.RemoveAll(backupDir)
		}
	}()

	s.emitProgress(ProgressEvent{
		Stage:          "app_staging",
		Indeterminate:  true,
		NonCancellable: true,
		Message:        "Relaunching Aerial...",
		StartedAt:      startedAt,
	})
	if err := s.selfUpdater.SpawnUpdater(installer.MacUpdaterArgs{
		OldPID:    os.Getpid(),
		AppDir:    s.appBundlePath,
		StagedApp: stagedApp,
		StageDir:  stageDir,
		BackupDir: backupDir,
		ErrFile:   s.selfUpdateErrorPath,
		LogDir:    s.logDir,
	}); err != nil {
		s.clearProgress()
		s.appendActivityLog("updates", fmt.Sprintf("Failed to launch desktop updater: %v", err))
		return false, oops.In(errDomain).Wrapf(err, "spawn detached macOS updater")
	}

	spawned = true
	ended = true
	s.appendActivityLog("updates", fmt.Sprintf("Staged Aerial Desktop %s; relaunching...", tag))
	forceQuitter()
	return true, nil
}

func shortCommitSHA(sha string) string {
	trimmed := strings.TrimSpace(sha)
	if len(trimmed) > 7 {
		return trimmed[:7]
	}
	return trimmed
}
