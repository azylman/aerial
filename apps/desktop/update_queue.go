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
	"time"

	"github.com/azylman/aerial/apps/desktop/internal/vm"
	"github.com/samber/oops"
)

const (
	systemUpdateActionCore    = "update_core"
	systemUpdateActionVM      = "update_vm"
	systemUpdateActionDesktop = "update_desktop"
	systemUpdateActionAll     = "update_all"

	systemUpdateStatusRunning   = "running"
	systemUpdateStatusCompleted = "completed"
	systemUpdateStatusFailed    = "failed"

	defaultUpdateQueuePollInterval      = 15 * time.Second
	defaultUpdateQueueHeartbeatInterval = 30 * time.Second
	updateQueueHTTPTimeout              = 15 * time.Second
	updateQueueReportTimeout            = 15 * time.Second
	corePinUpdateTimeout                = 60 * time.Second
	preRolloutPruneTimeout              = 60 * time.Second

	updateQueuePendingPath = "/api/updates/requests/pending"
	updateQueueClaimPath   = "/api/updates/requests/claim"
	updateQueueReportPath  = "/api/updates/requests/report"

	setupGuardHeader      = "X-Aerial-Setup"
	setupGuardHeaderValue = "1"
)

// SystemUpdateRequest mirrors the queue entry returned by setup-wizard's update queue API.
type SystemUpdateRequest struct {
	ID                 string               `json:"id"`
	Action             string               `json:"action"`
	Status             string               `json:"status"`
	RequestedBy        string               `json:"requested_by"`
	CreatedAt          time.Time            `json:"created_at"`
	UpdatedAt          time.Time            `json:"updated_at"`
	ExpiresAt          time.Time            `json:"expires_at"`
	LeaseExpiresAt     *time.Time           `json:"lease_expires_at,omitempty"`
	StartedAt          *time.Time           `json:"started_at,omitempty"`
	FinishedAt         *time.Time           `json:"finished_at,omitempty"`
	Summary            string               `json:"summary,omitempty"`
	Error              string               `json:"error,omitempty"`
	CorePinResult      *CorePinUpdateResult `json:"core_pin_result,omitempty"`
	PendingCheckpoints int                  `json:"pending_checkpoints,omitempty"`
}

// SystemUpdateReportRequest mirrors the report payload accepted by POST /api/updates/requests/report.
type SystemUpdateReportRequest struct {
	ID                 string               `json:"id"`
	Status             string               `json:"status"`
	Summary            string               `json:"summary,omitempty"`
	Error              string               `json:"error,omitempty"`
	CorePinResult      *CorePinUpdateResult `json:"core_pin_result,omitempty"`
	PendingCheckpoints int                  `json:"pending_checkpoints,omitempty"`
}

type pendingSystemUpdateResponse struct {
	Request *SystemUpdateRequest `json:"request"`
}

func isValidSystemUpdateAction(action string) bool {
	switch action {
	case systemUpdateActionCore, systemUpdateActionVM, systemUpdateActionDesktop, systemUpdateActionAll:
		return true
	default:
		return false
	}
}

func formatVMUpdateSummary(updated bool, latestVersion string) string {
	if !updated {
		return "VM runtime is already up to date"
	}
	if ver := strings.TrimSpace(latestVersion); ver != "" {
		return "Updated VM runtime to " + ver
	}
	return "Updated VM runtime"
}

func formatCoreUpToDateSummary(currentCommit string) string {
	if short := shortCommitSHA(currentCommit); short != "" {
		return "Aerial Core is already up to date at " + short
	}
	return "Aerial Core is already up to date"
}

func formatCorePinResultSummary(result CorePinUpdateResult) string {
	if !result.Updated {
		return formatCoreUpToDateSummary(result.CurrentCommit)
	}
	target := strings.TrimSpace(result.NextCommit)
	if target == "" {
		target = strings.TrimSpace(result.LatestCommit)
	}
	var summary string
	if shortCur, shortTarget := shortCommitSHA(result.CurrentCommit), shortCommitSHA(target); shortCur != "" && shortTarget != "" {
		summary = fmt.Sprintf("Updated Aerial Core pin from %s to %s", shortCur, shortTarget)
	} else {
		summary = "Updated Aerial Core pin"
	}
	if result.PendingCheckpoints > 0 {
		summary += fmt.Sprintf(" (%d checkpoint(s) remaining)", result.PendingCheckpoints)
	}
	return summary
}

func formatUpdateAllSummary(vmSummary, coreSummary, desktopSummary string) string {
	return strings.Join([]string{vmSummary, coreSummary, desktopSummary}, "; ")
}

func normalizeDesktopVersion(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "desktop/")
	s = strings.TrimPrefix(s, "v")
	return strings.ToLower(strings.TrimSpace(s))
}

func desktopVersionsMatch(running, target string) bool {
	normRun := normalizeDesktopVersion(running)
	normTarget := normalizeDesktopVersion(target)
	return normRun != "" && normTarget != "" && normRun == normTarget
}

func cloneSystemUpdateReport(in *SystemUpdateReportRequest) *SystemUpdateReportRequest {
	if in == nil {
		return nil
	}
	cp := *in
	if in.CorePinResult != nil {
		coreCopy := *in.CorePinResult
		if len(in.CorePinResult.ChangedServices) > 0 {
			coreCopy.ChangedServices = append([]string(nil), in.CorePinResult.ChangedServices...)
		}
		if in.CorePinResult.PR != nil {
			prCopy := *in.CorePinResult.PR
			coreCopy.PR = &prCopy
		}
		cp.CorePinResult = &coreCopy
	}
	return &cp
}

func buildPendingDesktopUpdateReport(pending PendingDesktopUpdate, errMsg, currentDesktopVersion string) SystemUpdateReportRequest {
	trimmedErr := strings.TrimSpace(errMsg)
	if trimmedErr != "" {
		return SystemUpdateReportRequest{
			ID:      pending.RequestID,
			Status:  systemUpdateStatusFailed,
			Summary: "Desktop app update failed",
			Error:   trimmedErr,
		}
	}
	target := strings.TrimSpace(pending.Version)
	running := strings.TrimSpace(currentDesktopVersion)
	if target == "" {
		return SystemUpdateReportRequest{
			ID:      pending.RequestID,
			Status:  systemUpdateStatusFailed,
			Summary: "Desktop app update failed",
			Error:   "Desktop app update did not record a target version; could not verify installation",
		}
	}
	if !desktopVersionsMatch(running, target) {
		actual := running
		if actual == "" {
			actual = "unknown"
		}
		return SystemUpdateReportRequest{
			ID:      pending.RequestID,
			Status:  systemUpdateStatusFailed,
			Summary: "Desktop app update failed",
			Error:   fmt.Sprintf("Desktop app update to %s did not take effect (running %s)", target, actual),
		}
	}
	return SystemUpdateReportRequest{
		ID:      pending.RequestID,
		Status:  systemUpdateStatusCompleted,
		Summary: "Updated Desktop app to " + running,
	}
}

func (s *DesktopService) wizardHTTPTransport() http.RoundTripper {
	if s.httpClient != nil && s.httpClient.Transport != nil {
		return s.httpClient.Transport
	}
	return &http.Transport{}
}

func (s *DesktopService) updateQueueHTTPClient() *http.Client {
	return &http.Client{
		Transport: s.wizardHTTPTransport(),
		Timeout:   updateQueueHTTPTimeout,
	}
}

func (s *DesktopService) postWizardJSON(ctx context.Context, origin *url.URL, path string, payload []byte, timeout time.Duration, opName string) (int, []byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	endpoint := (&url.URL{
		Scheme: origin.Scheme,
		Host:   origin.Host,
		Path:   path,
	}).String()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return 0, nil, oops.In(errDomain).Wrapf(err, "create %s request", opName)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(setupGuardHeader, setupGuardHeaderValue)
	req.Header.Set("Origin", origin.String())

	client := &http.Client{
		Transport: s.wizardHTTPTransport(),
		Timeout:   timeout,
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, oops.In(errDomain).Wrapf(err, "%s", opName)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, nil, oops.In(errDomain).Wrapf(err, "read %s response", opName)
	}
	return resp.StatusCode, respBody, nil
}

func (s *DesktopService) isOperationActive() bool {
	s.mu.RLock()
	active := s.activeOp != ""
	s.mu.RUnlock()
	return active
}

func (s *DesktopService) isSelfUpdateLaunched() bool {
	s.mu.RLock()
	launched := s.selfUpdateLaunched
	s.mu.RUnlock()
	return launched
}

func (s *DesktopService) setSelfUpdateLaunched(launched bool) {
	s.mu.Lock()
	s.selfUpdateLaunched = launched
	s.mu.Unlock()
}

func (s *DesktopService) getPendingReport() *SystemUpdateReportRequest {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneSystemUpdateReport(s.pendingReport)
}

func (s *DesktopService) setPendingReport(report *SystemUpdateReportRequest) {
	s.mu.Lock()
	s.pendingReport = cloneSystemUpdateReport(report)
	s.mu.Unlock()
}

func (s *DesktopService) clearPendingReportIfID(requestID string) {
	s.mu.Lock()
	if s.pendingReport != nil && s.pendingReport.ID == requestID {
		s.pendingReport = nil
	}
	s.mu.Unlock()
}

func (s *DesktopService) getPendingDesktopUpdate() *PendingDesktopUpdate {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return clonePendingDesktopUpdate(s.prefs.PendingDesktopUpdate)
}

func (s *DesktopService) setPendingDesktopUpdate(pending *PendingDesktopUpdate) error {
	s.mu.Lock()
	next := s.prefs
	next.PendingDesktopUpdate = clonePendingDesktopUpdate(pending)
	s.prefs = next
	s.mu.Unlock()

	if s.prefsStore == nil {
		return nil
	}
	if err := s.prefsStore.Save(next); err != nil {
		return oops.In(errDomain).Wrapf(err, "save pending desktop update preference")
	}
	return nil
}

func (s *DesktopService) runUpdateQueuePoller(ctx context.Context, interval time.Duration) {
	s.pollUpdateQueueOnce(ctx)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.pollUpdateQueueOnce(ctx)
		}
	}
}

func (s *DesktopService) pollUpdateQueueOnce(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	if !s.updateQueueRunning.CompareAndSwap(false, true) {
		return
	}
	defer s.updateQueueRunning.Store(false)

	if s.isSelfUpdateLaunched() {
		return
	}

	reqCtx, cancel := context.WithTimeout(ctx, updateQueueHTTPTimeout)
	st, err := s.driver.Status(reqCtx)
	if err != nil || st.State != vm.VMStateRunning {
		cancel()
		return
	}
	origin, err := s.resolveWizardOrigin(reqCtx)
	cancel()
	if err != nil {
		return
	}

	if pendingReport := s.getPendingReport(); pendingReport != nil {
		if !s.flushPendingReport(ctx, origin, *pendingReport) {
			return
		}
		if ctx.Err() != nil {
			return
		}
	}

	if pending := s.getPendingDesktopUpdate(); pending != nil {
		if !s.reconcilePendingDesktopUpdate(ctx, origin, *pending) {
			return
		}
		if ctx.Err() != nil {
			return
		}
	}

	pendingReq, err := s.fetchPendingSystemUpdate(ctx, origin)
	if err != nil {
		slog.Debug("update queue poll failed", "error", err)
		return
	}
	if pendingReq == nil || strings.TrimSpace(pendingReq.ID) == "" {
		return
	}
	if !isValidSystemUpdateAction(pendingReq.Action) {
		slog.Warn("ignoring update request with disallowed action", "request_id", pendingReq.ID, "action", pendingReq.Action)
		return
	}
	if s.isOperationActive() {
		return
	}

	claimed, ok, err := s.claimSystemUpdateRequest(ctx, origin, pendingReq.ID)
	if err != nil {
		slog.Warn("failed to claim system update request", "request_id", pendingReq.ID, "error", err)
		return
	}
	if !ok || claimed == nil {
		return
	}
	if !isValidSystemUpdateAction(claimed.Action) {
		s.reportSystemUpdateTerminal(ctx, origin, SystemUpdateReportRequest{
			ID:      claimed.ID,
			Status:  systemUpdateStatusFailed,
			Summary: "Unsupported update action",
			Error:   fmt.Sprintf("disallowed update action %q", claimed.Action),
		})
		return
	}
	if s.isOperationActive() {
		s.reportSystemUpdateTerminal(ctx, origin, SystemUpdateReportRequest{
			ID:      claimed.ID,
			Status:  systemUpdateStatusFailed,
			Summary: "Another VM operation is already in progress",
			Error:   "desktop service became busy before starting update",
		})
		return
	}

	s.executeSystemUpdateRequest(ctx, origin, claimed)
}

func (s *DesktopService) flushPendingReport(ctx context.Context, origin *url.URL, report SystemUpdateReportRequest) bool {
	statusCode, err := s.reportSystemUpdate(ctx, origin, report)
	switch {
	case err == nil && statusCode == http.StatusOK:
		s.appendActivityLog("updates", fmt.Sprintf("Retried terminal update report (%s)", report.Status))
	case statusCode == http.StatusConflict || statusCode == http.StatusPreconditionFailed:
		slog.Warn("clearing stale retried terminal update report after fenced response", "request_id", report.ID, "status", report.Status, "status_code", statusCode)
	default:
		slog.Warn("failed to retry terminal update report; will retry again", "request_id", report.ID, "status", report.Status, "status_code", statusCode, "error", err)
		return false
	}
	s.clearPendingReportIfID(report.ID)
	return true
}

func (s *DesktopService) startUpdateExecutionHeartbeat(ctx context.Context, origin *url.URL, requestID string) func() {
	interval := s.updateQueueHeartbeatInterval
	if interval <= 0 {
		interval = defaultUpdateQueueHeartbeatInterval
	}
	hbCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-hbCtx.Done():
				return
			case <-ticker.C:
				if hbCtx.Err() != nil {
					return
				}
				if _, err := s.reportSystemUpdate(hbCtx, origin, SystemUpdateReportRequest{
					ID:     requestID,
					Status: systemUpdateStatusRunning,
				}); err != nil && hbCtx.Err() == nil {
					slog.Debug("update execution lease heartbeat failed", "request_id", requestID, "error", err)
				}
				if _, err := s.fetchPendingSystemUpdate(hbCtx, origin); err != nil && hbCtx.Err() == nil {
					slog.Debug("update execution host heartbeat failed", "request_id", requestID, "error", err)
				}
			}
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			cancel()
			<-done
		})
	}
}

func (s *DesktopService) reconcilePendingDesktopUpdate(ctx context.Context, origin *url.URL, pending PendingDesktopUpdate) bool {
	if strings.TrimSpace(pending.RequestID) == "" {
		if err := s.setPendingDesktopUpdate(nil); err != nil {
			slog.Warn("failed to clear malformed pending desktop update", "error", err)
			return false
		}
		return true
	}

	report := buildPendingDesktopUpdateReport(pending, readSelfUpdateError(s.selfUpdateErrorPath), s.desktopVersion)
	statusCode, err := s.reportSystemUpdate(ctx, origin, report)
	switch {
	case err == nil && statusCode == http.StatusOK:
		s.appendActivityLog("updates", fmt.Sprintf("Reported post-relaunch desktop update outcome (%s)", report.Status))
	case statusCode == http.StatusPreconditionFailed || statusCode == http.StatusConflict:
		slog.Warn("clearing stale pending desktop update after fenced report response", "request_id", pending.RequestID, "status_code", statusCode)
	default:
		slog.Warn("failed to report pending desktop update outcome; will retry", "request_id", pending.RequestID, "status_code", statusCode, "error", err)
		return false
	}

	if clearErr := s.setPendingDesktopUpdate(nil); clearErr != nil {
		slog.Warn("failed to clear pending desktop update after reporting", "request_id", pending.RequestID, "error", clearErr)
		return false
	}
	return true
}

func (s *DesktopService) executeSystemUpdateRequest(ctx context.Context, origin *url.URL, req *SystemUpdateRequest) {
	stopHeartbeat := s.startUpdateExecutionHeartbeat(ctx, origin, req.ID)
	defer stopHeartbeat()

	switch req.Action {
	case systemUpdateActionVM:
		_, summary, err := s.runVMRuntimeUpdateStep(ctx, func() { s.pruneDiskBeforeUpdate(ctx) })
		stopHeartbeat()
		if err != nil {
			s.reportSystemUpdateTerminal(ctx, origin, SystemUpdateReportRequest{
				ID:      req.ID,
				Status:  systemUpdateStatusFailed,
				Summary: "VM runtime update failed",
				Error:   err.Error(),
			})
			return
		}
		s.reportSystemUpdateTerminal(ctx, origin, SystemUpdateReportRequest{
			ID:      req.ID,
			Status:  systemUpdateStatusCompleted,
			Summary: summary,
		})

	case systemUpdateActionCore:
		coreRes, _, summary, err := s.runCorePinUpdateStep(ctx, func() { s.pruneDiskBeforeUpdate(ctx) })
		stopHeartbeat()
		if err != nil {
			s.reportSystemUpdateTerminal(ctx, origin, SystemUpdateReportRequest{
				ID:      req.ID,
				Status:  systemUpdateStatusFailed,
				Summary: "Aerial Core update failed",
				Error:   err.Error(),
			})
			return
		}
		s.reportSystemUpdateTerminal(ctx, origin, SystemUpdateReportRequest{
			ID:                 req.ID,
			Status:             systemUpdateStatusCompleted,
			Summary:            summary,
			CorePinResult:      &coreRes,
			PendingCheckpoints: coreRes.PendingCheckpoints,
		})

	case systemUpdateActionDesktop:
		launched, summary, err := s.runDesktopUpdateStep(ctx, req.ID)
		stopHeartbeat()
		if err != nil {
			s.reportSystemUpdateTerminal(ctx, origin, SystemUpdateReportRequest{
				ID:      req.ID,
				Status:  systemUpdateStatusFailed,
				Summary: "Desktop app update failed",
				Error:   err.Error(),
			})
			return
		}
		if launched {
			s.reportSystemUpdateBestEffort(ctx, origin, SystemUpdateReportRequest{
				ID:      req.ID,
				Status:  systemUpdateStatusRunning,
				Summary: summary,
			})
			return
		}
		s.reportSystemUpdateTerminal(ctx, origin, SystemUpdateReportRequest{
			ID:      req.ID,
			Status:  systemUpdateStatusCompleted,
			Summary: summary,
		})

	case systemUpdateActionAll:
		s.executeUpdateAll(ctx, origin, req, stopHeartbeat)
	}
}

func (s *DesktopService) executeUpdateAll(ctx context.Context, origin *url.URL, req *SystemUpdateRequest, stopHeartbeat func()) {
	pruned := false
	pruneOnce := func() {
		if !pruned {
			pruned = true
			s.pruneDiskBeforeUpdate(ctx)
		}
	}

	// Step 1/3: VM Runtime.
	_, vmSummary, err := s.runVMRuntimeUpdateStep(ctx, pruneOnce)
	if err != nil {
		stopHeartbeat()
		s.reportSystemUpdateTerminal(ctx, origin, SystemUpdateReportRequest{
			ID:      req.ID,
			Status:  systemUpdateStatusFailed,
			Summary: "VM runtime update failed",
			Error:   err.Error(),
		})
		return
	}
	s.reportSystemUpdateBestEffort(ctx, origin, SystemUpdateReportRequest{
		ID:      req.ID,
		Status:  systemUpdateStatusRunning,
		Summary: "Step 1/3 complete: " + vmSummary + "; updating Aerial Core...",
	})

	// Step 2/3: Aerial Core (strictly 1 checkpoint).
	coreRes, _, coreSummary, err := s.runCorePinUpdateStep(ctx, pruneOnce)
	if err != nil {
		stopHeartbeat()
		s.reportSystemUpdateTerminal(ctx, origin, SystemUpdateReportRequest{
			ID:      req.ID,
			Status:  systemUpdateStatusFailed,
			Summary: "Aerial Core update failed after VM step",
			Error:   err.Error(),
		})
		return
	}
	s.reportSystemUpdateBestEffort(ctx, origin, SystemUpdateReportRequest{
		ID:                 req.ID,
		Status:             systemUpdateStatusRunning,
		Summary:            "Step 2/3 complete: " + coreSummary + "; checking Desktop app...",
		CorePinResult:      &coreRes,
		PendingCheckpoints: coreRes.PendingCheckpoints,
	})

	// Step 3/3: Desktop App (skip cleanly when self-update is unsupported on this install).
	if !s.supportsSelfUpdate() {
		stopHeartbeat()
		desktopSummary := "Desktop app self-update skipped (not supported on this installation)"
		s.reportSystemUpdateTerminal(ctx, origin, SystemUpdateReportRequest{
			ID:                 req.ID,
			Status:             systemUpdateStatusCompleted,
			Summary:            formatUpdateAllSummary(vmSummary, coreSummary, desktopSummary),
			CorePinResult:      &coreRes,
			PendingCheckpoints: coreRes.PendingCheckpoints,
		})
		return
	}
	launched, desktopSummary, err := s.runDesktopUpdateStep(ctx, req.ID)
	stopHeartbeat()
	if err != nil {
		s.reportSystemUpdateTerminal(ctx, origin, SystemUpdateReportRequest{
			ID:                 req.ID,
			Status:             systemUpdateStatusFailed,
			Summary:            "Desktop app update failed after VM and Core steps",
			Error:              err.Error(),
			CorePinResult:      &coreRes,
			PendingCheckpoints: coreRes.PendingCheckpoints,
		})
		return
	}
	if launched {
		s.reportSystemUpdateBestEffort(ctx, origin, SystemUpdateReportRequest{
			ID:                 req.ID,
			Status:             systemUpdateStatusRunning,
			Summary:            "Step 3/3 launched: " + desktopSummary,
			CorePinResult:      &coreRes,
			PendingCheckpoints: coreRes.PendingCheckpoints,
		})
		return
	}
	s.reportSystemUpdateTerminal(ctx, origin, SystemUpdateReportRequest{
		ID:                 req.ID,
		Status:             systemUpdateStatusCompleted,
		Summary:            formatUpdateAllSummary(vmSummary, coreSummary, desktopSummary),
		CorePinResult:      &coreRes,
		PendingCheckpoints: coreRes.PendingCheckpoints,
	})
}

func (s *DesktopService) runVMRuntimeUpdateStep(ctx context.Context, pruneBeforeUpdate func()) (bool, string, error) {
	info, err := s.checkVMUpdate(ctx)
	if err != nil {
		return false, "", oops.In(errDomain).Wrapf(err, "check VM runtime update")
	}
	if !info.UpdateAvailable {
		return false, formatVMUpdateSummary(false, info.LatestVersion), nil
	}
	if pruneBeforeUpdate != nil {
		pruneBeforeUpdate()
	}
	s.appendActivityLog("updates", "Updating Aerial VM runtime...")
	if err := s.RepullVMImage(ctx); err != nil {
		return false, "", oops.In(errDomain).Wrapf(err, "apply VM runtime update")
	}
	return true, formatVMUpdateSummary(true, info.LatestVersion), nil
}

func (s *DesktopService) runCorePinUpdateStep(ctx context.Context, pruneBeforeUpdate func()) (CorePinUpdateResult, bool, string, error) {
	coreInfo := s.getCorePinUpdateStatus(ctx)
	if !coreInfo.Available {
		return CorePinUpdateResult{}, false, "", oops.In(errDomain).New("Aerial Core update status is unavailable")
	}
	if !coreInfo.HasUpdate {
		res := CorePinUpdateResult{
			Updated:            false,
			CurrentCommit:      coreInfo.CurrentCommit,
			LatestCommit:       coreInfo.LatestCommit,
			PendingCheckpoints: coreInfo.PendingCheckpoints,
		}
		return res, false, formatCoreUpToDateSummary(coreInfo.CurrentCommit), nil
	}
	if pruneBeforeUpdate != nil {
		pruneBeforeUpdate()
	}
	s.appendActivityLog("updates", "Updating Aerial Core pin...")
	res, err := s.applyCorePinUpdate(ctx)
	if err != nil {
		return CorePinUpdateResult{}, false, "", oops.In(errDomain).Wrapf(err, "apply Aerial Core update")
	}
	return res, res.Updated, formatCorePinResultSummary(res), nil
}

func (s *DesktopService) runDesktopUpdateStep(ctx context.Context, requestID string) (bool, string, error) {
	var targetVersion string
	if s.supportsSelfUpdate() {
		if info, err := s.CheckForUpdate(ctx); err == nil {
			targetVersion = strings.TrimSpace(info.LatestVersion)
		}
	}

	pending := &PendingDesktopUpdate{
		RequestID: requestID,
		Version:   targetVersion,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if err := s.setPendingDesktopUpdate(pending); err != nil {
		return false, "", oops.In(errDomain).Wrapf(err, "persist pending desktop update")
	}

	launched, err := s.UpdateDesktopApp(ctx)
	if err != nil {
		if clearErr := s.setPendingDesktopUpdate(nil); clearErr != nil {
			slog.Warn("failed to clear pending desktop update after error", "request_id", requestID, "error", clearErr)
		}
		return false, "", err
	}
	if !launched {
		if clearErr := s.setPendingDesktopUpdate(nil); clearErr != nil {
			slog.Warn("failed to clear pending desktop update when no update launched", "request_id", requestID, "error", clearErr)
		}
		return false, "Desktop app is already up to date", nil
	}

	s.setSelfUpdateLaunched(true)
	if targetVersion != "" {
		return true, "Launched Desktop app update to " + targetVersion + "; awaiting relaunch", nil
	}
	return true, "Launched Desktop app update; awaiting relaunch", nil
}

func (s *DesktopService) fetchPendingSystemUpdate(ctx context.Context, origin *url.URL) (*SystemUpdateRequest, error) {
	reqCtx, cancel := context.WithTimeout(ctx, updateQueueHTTPTimeout)
	defer cancel()

	endpoint := (&url.URL{
		Scheme: origin.Scheme,
		Host:   origin.Host,
		Path:   updateQueuePendingPath,
	}).String()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "create pending system update request")
	}
	req.Header.Set(setupGuardHeader, setupGuardHeaderValue)

	resp, err := s.updateQueueHTTPClient().Do(req)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "fetch pending system update")
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, oops.In(errDomain).
			With("status_code", resp.StatusCode).
			Errorf("fetch pending system update failed (%d): %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}

	var payload pendingSystemUpdateResponse
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "decode pending system update response")
	}
	return payload.Request, nil
}

func (s *DesktopService) claimSystemUpdateRequest(ctx context.Context, origin *url.URL, id string) (*SystemUpdateRequest, bool, error) {
	body, err := json.Marshal(struct {
		ID string `json:"id"`
	}{ID: id})
	if err != nil {
		return nil, false, oops.In(errDomain).Wrapf(err, "marshal claim system update payload")
	}

	statusCode, respBody, err := s.postWizardJSON(ctx, origin, updateQueueClaimPath, body, updateQueueHTTPTimeout, "claim system update")
	if err != nil {
		return nil, false, err
	}
	if statusCode == http.StatusConflict || statusCode == http.StatusPreconditionFailed {
		return nil, false, nil
	}
	if statusCode != http.StatusOK {
		return nil, false, oops.In(errDomain).
			With("status_code", statusCode).
			Errorf("claim system update failed (%d): %s", statusCode, strings.TrimSpace(string(respBody)))
	}

	var claimed SystemUpdateRequest
	if err := json.Unmarshal(respBody, &claimed); err != nil {
		return nil, false, oops.In(errDomain).Wrapf(err, "decode claimed system update response")
	}
	return &claimed, true, nil
}

func (s *DesktopService) reportSystemUpdate(ctx context.Context, origin *url.URL, report SystemUpdateReportRequest) (int, error) {
	body, err := json.Marshal(report)
	if err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "marshal system update report payload")
	}

	statusCode, respBody, err := s.postWizardJSON(ctx, origin, updateQueueReportPath, body, updateQueueReportTimeout, "report system update")
	if err != nil {
		return 0, err
	}
	if statusCode != http.StatusOK {
		return statusCode, oops.In(errDomain).
			With("status_code", statusCode).
			Errorf("report system update failed (%d): %s", statusCode, strings.TrimSpace(string(respBody)))
	}
	return statusCode, nil
}

func (s *DesktopService) reportSystemUpdateBestEffort(ctx context.Context, origin *url.URL, report SystemUpdateReportRequest) {
	reportCtx := context.WithoutCancel(ctx)
	statusCode, err := s.reportSystemUpdate(reportCtx, origin, report)
	if err != nil {
		slog.Warn("failed to report system update progress", "request_id", report.ID, "status", report.Status, "status_code", statusCode, "error", err)
	}
}

func (s *DesktopService) reportSystemUpdateTerminal(ctx context.Context, origin *url.URL, report SystemUpdateReportRequest) {
	reportCtx := context.WithoutCancel(ctx)
	statusCode, err := s.reportSystemUpdate(reportCtx, origin, report)
	switch {
	case err == nil && statusCode == http.StatusOK:
		s.clearPendingReportIfID(report.ID)
	case statusCode == http.StatusConflict || statusCode == http.StatusPreconditionFailed:
		slog.Warn("dropping stale terminal update report after fenced response", "request_id", report.ID, "status", report.Status, "status_code", statusCode)
		s.clearPendingReportIfID(report.ID)
	default:
		slog.Warn("failed to send terminal update report; will retry on next poll", "request_id", report.ID, "status", report.Status, "status_code", statusCode, "error", err)
		s.setPendingReport(&report)
	}
}
