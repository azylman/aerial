package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/setup-wizard/internal/guard"
	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
)

const (
	systemUpdatePendingTTL       = 24 * time.Hour
	systemUpdateRunningLeaseTTL  = 45 * time.Minute
	systemUpdateHostOnlineWindow = 60 * time.Second
	systemUpdateCorePinTimeout   = 60 * time.Second
	systemUpdatePersistTimeout   = 10 * time.Second
	systemUpdateRequestKey       = k8sboot.WizardStateSystemUpdateRequestKey
	systemUpdateHostSeenAtKey    = k8sboot.WizardStateSystemUpdateHostSeenAtKey
)

// SystemUpdateAction is the allowlisted action enum for system update requests.
type SystemUpdateAction string

const (
	SystemUpdateActionCore    SystemUpdateAction = "update_core"
	SystemUpdateActionVM      SystemUpdateAction = "update_vm"
	SystemUpdateActionDesktop SystemUpdateAction = "update_desktop"
	SystemUpdateActionAll     SystemUpdateAction = "update_all"
)

// SystemUpdateStatus represents the lifecycle state of a system update request.
type SystemUpdateStatus string

const (
	SystemUpdateStatusPending   SystemUpdateStatus = "pending"
	SystemUpdateStatusRunning   SystemUpdateStatus = "running"
	SystemUpdateStatusCompleted SystemUpdateStatus = "completed"
	SystemUpdateStatusFailed    SystemUpdateStatus = "failed"
	SystemUpdateStatusCancelled SystemUpdateStatus = "cancelled"
	SystemUpdateStatusExpired   SystemUpdateStatus = "expired"
)

// SystemUpdateRequest is the persisted queue entry stored in Secret/setup-wizard-state.
type SystemUpdateRequest struct {
	ID                 string               `json:"id"`
	Action             SystemUpdateAction   `json:"action"`
	Status             SystemUpdateStatus   `json:"status"`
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

// SystemUpdateStatusResponse aggregates host heartbeat, Core pin state, and update queue state.
type SystemUpdateStatusResponse struct {
	HostOnline     bool                 `json:"host_online"`
	HostLastSeenAt *time.Time           `json:"host_last_seen_at,omitempty"`
	CorePin        CorePinUpdateStatus  `json:"core_pin"`
	ActiveRequest  *SystemUpdateRequest `json:"active_request,omitempty"`
	LastRequest    *SystemUpdateRequest `json:"last_request,omitempty"`
}

// SystemUpdateReportRequest reports progress or terminal outcome for a claimed update request.
type SystemUpdateReportRequest struct {
	ID                 string               `json:"id"`
	Status             SystemUpdateStatus   `json:"status"`
	Summary            string               `json:"summary,omitempty"`
	Error              string               `json:"error,omitempty"`
	CorePinResult      *CorePinUpdateResult `json:"core_pin_result,omitempty"`
	PendingCheckpoints int                  `json:"pending_checkpoints,omitempty"`
}

func isValidSystemUpdateAction(action SystemUpdateAction) bool {
	switch action {
	case SystemUpdateActionCore, SystemUpdateActionVM, SystemUpdateActionDesktop, SystemUpdateActionAll:
		return true
	default:
		return false
	}
}

func isValidReportStatus(status SystemUpdateStatus) bool {
	switch status {
	case SystemUpdateStatusRunning, SystemUpdateStatusCompleted, SystemUpdateStatusFailed:
		return true
	default:
		return false
	}
}

func isSystemUpdateActive(req *SystemUpdateRequest) bool {
	return req != nil && (req.Status == SystemUpdateStatusPending || req.Status == SystemUpdateStatusRunning)
}

func isRunningLeaseExpired(req *SystemUpdateRequest, now time.Time) bool {
	return req.LeaseExpiresAt != nil && !now.Before(*req.LeaseExpiresAt)
}

func applySystemUpdateExpiry(req *SystemUpdateRequest, now time.Time) bool {
	if req == nil {
		return false
	}
	switch req.Status {
	case SystemUpdateStatusPending:
		if !req.ExpiresAt.IsZero() && !now.Before(req.ExpiresAt) {
			req.Status = SystemUpdateStatusExpired
			req.UpdatedAt = now
			finished := now
			req.FinishedAt = &finished
			if req.Error == "" {
				req.Error = "request expired before host claimed it"
			}
			return true
		}
	case SystemUpdateStatusRunning:
		if isRunningLeaseExpired(req, now) {
			req.Status = SystemUpdateStatusExpired
			req.UpdatedAt = now
			finished := now
			req.FinishedAt = &finished
			if req.Error == "" {
				req.Error = "running lease expired"
			}
			return true
		}
	case SystemUpdateStatusCompleted, SystemUpdateStatusFailed, SystemUpdateStatusCancelled, SystemUpdateStatusExpired:
		return false
	}
	return false
}

func newSystemUpdateID() (string, error) {
	var raw [8]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", oops.In(errDomain).Wrapf(err, "generate system update request id")
	}
	return "upd-" + hex.EncodeToString(raw[:]), nil
}

func formatCorePinUpdateSummary(result CorePinUpdateResult) string {
	if !result.Updated {
		return "Aerial core pin is already up to date at " + shortCommitSHA(result.CurrentCommit)
	}
	target := result.LatestCommit
	if strings.TrimSpace(result.NextCommit) != "" {
		target = result.NextCommit
	}
	summary := "Updated Aerial core pin from " + shortCommitSHA(result.CurrentCommit) + " to " + shortCommitSHA(target)
	if result.PendingCheckpoints > 0 {
		summary += fmt.Sprintf(" (%d checkpoint(s) remaining)", result.PendingCheckpoints)
	}
	return summary
}

func (s *Server) loadSystemUpdateStateLocked(ctx context.Context) (*SystemUpdateRequest, *time.Time, error) {
	state, err := s.deps.K8s.GetWizardState(ctx)
	if err != nil {
		return nil, nil, oops.In(errDomain).Wrapf(err, "read wizard state for system updates")
	}
	var req *SystemUpdateRequest
	if raw := strings.TrimSpace(state[systemUpdateRequestKey]); raw != "" {
		var parsed SystemUpdateRequest
		if unmarshalErr := json.Unmarshal([]byte(raw), &parsed); unmarshalErr != nil {
			slog.WarnContext(ctx, "ignore malformed system_update_request in wizard state", "error", unmarshalErr)
		} else {
			req = &parsed
		}
	}
	var lastSeen *time.Time
	if raw := strings.TrimSpace(state[systemUpdateHostSeenAtKey]); raw != "" {
		parsedTime, parseErr := time.Parse(time.RFC3339Nano, raw)
		if parseErr != nil {
			slog.WarnContext(ctx, "ignore malformed system_update_host_seen_at in wizard state", "error", parseErr)
		} else {
			utc := parsedTime.UTC()
			lastSeen = &utc
		}
	}
	return req, lastSeen, nil
}

func (s *Server) saveSystemUpdateRequestLocked(ctx context.Context, req *SystemUpdateRequest) error {
	encoded, err := json.Marshal(req)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "marshal system update request")
	}
	if err := s.deps.K8s.ApplyWizardState(ctx, map[string][]byte{
		systemUpdateRequestKey: encoded,
	}); err != nil {
		return oops.In(errDomain).Wrapf(err, "persist system update request")
	}
	return nil
}

func (s *Server) readSystemUpdateSnapshot(ctx context.Context) (bool, *time.Time, *SystemUpdateRequest, *SystemUpdateRequest, error) {
	if s.deps.K8s == nil {
		return false, nil, nil, nil, nil
	}

	s.systemUpdateMu.Lock()
	now := s.now().UTC()
	req, lastSeen, err := s.loadSystemUpdateStateLocked(ctx)
	if err != nil {
		s.systemUpdateMu.Unlock()
		return false, nil, nil, nil, err
	}
	if applySystemUpdateExpiry(req, now) {
		if saveErr := s.saveSystemUpdateRequestLocked(ctx, req); saveErr != nil {
			s.systemUpdateMu.Unlock()
			return false, nil, nil, nil, saveErr
		}
	}
	s.systemUpdateMu.Unlock()

	hostOnline := lastSeen != nil && now.Sub(*lastSeen) <= systemUpdateHostOnlineWindow
	if isSystemUpdateActive(req) {
		return hostOnline, lastSeen, req, nil, nil
	}
	return hostOnline, lastSeen, nil, req, nil
}

func (s *Server) getSystemUpdateStatus(ctx context.Context) (SystemUpdateStatusResponse, int, error) {
	hostOnline, hostLastSeen, active, last, err := s.readSystemUpdateSnapshot(ctx)
	if err != nil {
		return SystemUpdateStatusResponse{}, http.StatusBadGateway, err
	}

	corePin, code, err := s.getCorePinUpdateStatus(ctx)
	if err != nil {
		return SystemUpdateStatusResponse{}, code, err
	}

	return SystemUpdateStatusResponse{
		HostOnline:     hostOnline,
		HostLastSeenAt: hostLastSeen,
		CorePin:        corePin,
		ActiveRequest:  active,
		LastRequest:    last,
	}, http.StatusOK, nil
}

func (s *Server) requestSystemUpdate(ctx context.Context, action SystemUpdateAction, requestedBy string) (*SystemUpdateRequest, int, error) {
	if !isValidSystemUpdateAction(action) {
		return nil, http.StatusBadRequest, oops.In(errDomain).
			With("action", action).
			Errorf("invalid system update action %q", action)
	}
	if s.deps.K8s == nil {
		return nil, http.StatusServiceUnavailable, oops.In(errDomain).New("kubernetes client not configured")
	}

	reqID, err := newSystemUpdateID()
	if err != nil {
		return nil, http.StatusInternalServerError, err
	}

	actor := strings.TrimSpace(requestedBy)
	if actor == "" {
		actor = "unknown"
	}

	s.systemUpdateMu.Lock()
	now := s.now().UTC()
	current, _, err := s.loadSystemUpdateStateLocked(ctx)
	if err != nil {
		s.systemUpdateMu.Unlock()
		return nil, http.StatusBadGateway, err
	}
	applySystemUpdateExpiry(current, now)
	if isSystemUpdateActive(current) {
		s.systemUpdateMu.Unlock()
		return nil, http.StatusConflict, oops.In(errDomain).
			With("active_id", current.ID).
			With("active_status", current.Status).
			Errorf("system update request %s is already %s", current.ID, current.Status)
	}

	req := SystemUpdateRequest{
		ID:          reqID,
		Action:      action,
		RequestedBy: actor,
		CreatedAt:   now,
		UpdatedAt:   now,
		ExpiresAt:   now.Add(systemUpdatePendingTTL),
	}

	if action != SystemUpdateActionCore {
		req.Status = SystemUpdateStatusPending
		if err := s.saveSystemUpdateRequestLocked(ctx, &req); err != nil {
			s.systemUpdateMu.Unlock()
			return nil, http.StatusBadGateway, err
		}
		s.systemUpdateMu.Unlock()
		return &req, http.StatusAccepted, nil
	}

	// Execute update_core directly inside setup-wizard with a 60s timeout so Core
	// updates complete even when the Desktop host is offline/asleep.
	req.Status = SystemUpdateStatusRunning
	started := now
	lease := now.Add(systemUpdateRunningLeaseTTL)
	req.StartedAt = &started
	req.LeaseExpiresAt = &lease
	if err := s.saveSystemUpdateRequestLocked(ctx, &req); err != nil {
		s.systemUpdateMu.Unlock()
		return nil, http.StatusBadGateway, err
	}
	s.systemUpdateMu.Unlock()

	applyCtx, cancel := context.WithTimeout(ctx, systemUpdateCorePinTimeout)
	result, code, applyErr := s.applyCorePinUpdate(applyCtx, configPRParams{})
	cancel()

	finished := s.now().UTC()
	req.UpdatedAt = finished
	req.FinishedAt = &finished
	req.LeaseExpiresAt = nil
	if applyErr != nil {
		req.Status = SystemUpdateStatusFailed
		req.Error = applyErr.Error()
		req.Summary = "Core pin update failed"
	} else {
		req.Status = SystemUpdateStatusCompleted
		req.CorePinResult = &result
		req.PendingCheckpoints = result.PendingCheckpoints
		req.Summary = formatCorePinUpdateSummary(result)
	}

	s.systemUpdateMu.Lock()
	persistCtx, persistCancel := context.WithTimeout(context.WithoutCancel(ctx), systemUpdatePersistTimeout)
	latest, _, loadErr := s.loadSystemUpdateStateLocked(persistCtx)
	if loadErr != nil {
		slog.WarnContext(persistCtx, "reload system update state before finalizing update_core failed; attempting write", "request_id", req.ID, "error", loadErr)
	}
	if loadErr != nil || latest == nil || latest.ID == req.ID {
		if saveErr := s.saveSystemUpdateRequestLocked(persistCtx, &req); saveErr != nil {
			persistCancel()
			s.systemUpdateMu.Unlock()
			if applyErr != nil {
				return &req, code, applyErr
			}
			return &req, http.StatusBadGateway, saveErr
		}
	}
	persistCancel()
	s.systemUpdateMu.Unlock()

	if applyErr != nil {
		return &req, code, applyErr
	}
	return &req, http.StatusOK, nil
}

func (s *Server) cancelSystemUpdate(ctx context.Context, id string) (*SystemUpdateRequest, int, error) {
	trimmedID := strings.TrimSpace(id)
	if trimmedID == "" {
		return nil, http.StatusBadRequest, oops.In(errDomain).New("request id is required")
	}
	if s.deps.K8s == nil {
		return nil, http.StatusServiceUnavailable, oops.In(errDomain).New("kubernetes client not configured")
	}

	s.systemUpdateMu.Lock()
	defer s.systemUpdateMu.Unlock()

	now := s.now().UTC()
	current, _, err := s.loadSystemUpdateStateLocked(ctx)
	if err != nil {
		return nil, http.StatusBadGateway, err
	}
	if current == nil {
		return nil, http.StatusNotFound, oops.In(errDomain).With("request_id", trimmedID).New("system update request not found")
	}
	if current.ID != trimmedID {
		return nil, http.StatusPreconditionFailed, oops.In(errDomain).
			With("request_id", trimmedID).
			With("current_id", current.ID).
			Errorf("system update request id mismatch: got %s, current is %s", trimmedID, current.ID)
	}

	switch current.Status {
	case SystemUpdateStatusPending:
		if applySystemUpdateExpiry(current, now) {
			if saveErr := s.saveSystemUpdateRequestLocked(ctx, current); saveErr != nil {
				return nil, http.StatusBadGateway, saveErr
			}
			return nil, http.StatusConflict, oops.In(errDomain).
				With("request_id", current.ID).
				New("system update request has expired")
		}
	case SystemUpdateStatusRunning:
		if !isRunningLeaseExpired(current, now) {
			return nil, http.StatusConflict, oops.In(errDomain).
				With("request_id", current.ID).
				New("cannot cancel active running system update request")
		}
	default:
		return nil, http.StatusConflict, oops.In(errDomain).
			With("request_id", current.ID).
			With("status", current.Status).
			Errorf("cannot cancel system update request in terminal status %s", current.Status)
	}

	current.Status = SystemUpdateStatusCancelled
	current.UpdatedAt = now
	finished := now
	current.FinishedAt = &finished
	current.LeaseExpiresAt = nil
	if current.Summary == "" {
		current.Summary = "Cancelled"
	}
	if err := s.saveSystemUpdateRequestLocked(ctx, current); err != nil {
		return nil, http.StatusBadGateway, err
	}
	return current, http.StatusOK, nil
}

func (s *Server) pollPendingSystemUpdate(ctx context.Context) (*SystemUpdateRequest, int, error) {
	if s.deps.K8s == nil {
		return nil, http.StatusServiceUnavailable, oops.In(errDomain).New("kubernetes client not configured")
	}

	s.systemUpdateMu.Lock()
	defer s.systemUpdateMu.Unlock()

	now := s.now().UTC()
	current, _, err := s.loadSystemUpdateStateLocked(ctx)
	if err != nil {
		return nil, http.StatusBadGateway, err
	}
	expired := applySystemUpdateExpiry(current, now)

	updates := map[string][]byte{
		systemUpdateHostSeenAtKey: []byte(now.Format(time.RFC3339)),
	}
	if expired {
		encoded, marshalErr := json.Marshal(current)
		if marshalErr != nil {
			return nil, http.StatusInternalServerError, oops.In(errDomain).Wrapf(marshalErr, "marshal expired system update request")
		}
		updates[systemUpdateRequestKey] = encoded
	}
	if err := s.deps.K8s.ApplyWizardState(ctx, updates); err != nil {
		return nil, http.StatusBadGateway, oops.In(errDomain).Wrapf(err, "persist system update host heartbeat")
	}

	if current != nil && current.Status == SystemUpdateStatusPending {
		return current, http.StatusOK, nil
	}
	return nil, http.StatusOK, nil
}

func (s *Server) claimSystemUpdate(ctx context.Context, id string) (*SystemUpdateRequest, int, error) {
	trimmedID := strings.TrimSpace(id)
	if trimmedID == "" {
		return nil, http.StatusBadRequest, oops.In(errDomain).New("request id is required")
	}
	if s.deps.K8s == nil {
		return nil, http.StatusServiceUnavailable, oops.In(errDomain).New("kubernetes client not configured")
	}

	s.systemUpdateMu.Lock()
	defer s.systemUpdateMu.Unlock()

	now := s.now().UTC()
	current, _, err := s.loadSystemUpdateStateLocked(ctx)
	if err != nil {
		return nil, http.StatusBadGateway, err
	}
	if current == nil || current.ID != trimmedID {
		return nil, http.StatusPreconditionFailed, oops.In(errDomain).
			With("request_id", trimmedID).
			New("system update request id does not match current request")
	}
	if applySystemUpdateExpiry(current, now) {
		if saveErr := s.saveSystemUpdateRequestLocked(ctx, current); saveErr != nil {
			return nil, http.StatusBadGateway, saveErr
		}
		return nil, http.StatusConflict, oops.In(errDomain).
			With("request_id", current.ID).
			New("system update request has expired")
	}
	if current.Status != SystemUpdateStatusPending {
		return nil, http.StatusConflict, oops.In(errDomain).
			With("request_id", current.ID).
			With("status", current.Status).
			Errorf("cannot claim system update request in status %s", current.Status)
	}

	current.Status = SystemUpdateStatusRunning
	current.UpdatedAt = now
	started := now
	lease := now.Add(systemUpdateRunningLeaseTTL)
	current.StartedAt = &started
	current.LeaseExpiresAt = &lease
	if err := s.saveSystemUpdateRequestLocked(ctx, current); err != nil {
		return nil, http.StatusBadGateway, err
	}
	return current, http.StatusOK, nil
}

func (s *Server) reportSystemUpdate(ctx context.Context, report SystemUpdateReportRequest) (*SystemUpdateRequest, int, error) {
	trimmedID := strings.TrimSpace(report.ID)
	if trimmedID == "" {
		return nil, http.StatusBadRequest, oops.In(errDomain).New("request id is required")
	}
	if !isValidReportStatus(report.Status) {
		return nil, http.StatusBadRequest, oops.In(errDomain).
			With("status", report.Status).
			Errorf("invalid system update report status %q", report.Status)
	}
	if s.deps.K8s == nil {
		return nil, http.StatusServiceUnavailable, oops.In(errDomain).New("kubernetes client not configured")
	}

	s.systemUpdateMu.Lock()
	defer s.systemUpdateMu.Unlock()

	now := s.now().UTC()
	current, _, err := s.loadSystemUpdateStateLocked(ctx)
	if err != nil {
		return nil, http.StatusBadGateway, err
	}
	if current == nil || current.ID != trimmedID {
		return nil, http.StatusPreconditionFailed, oops.In(errDomain).
			With("request_id", trimmedID).
			New("system update request id does not match current request")
	}
	if applySystemUpdateExpiry(current, now) {
		if saveErr := s.saveSystemUpdateRequestLocked(ctx, current); saveErr != nil {
			return nil, http.StatusBadGateway, saveErr
		}
		return nil, http.StatusConflict, oops.In(errDomain).
			With("request_id", current.ID).
			New("system update request has expired")
	}
	if current.Status != SystemUpdateStatusRunning {
		return nil, http.StatusConflict, oops.In(errDomain).
			With("request_id", current.ID).
			With("status", current.Status).
			Errorf("cannot report system update request in status %s", current.Status)
	}

	current.UpdatedAt = now
	if summary := strings.TrimSpace(report.Summary); summary != "" {
		current.Summary = summary
	}
	if errMsg := strings.TrimSpace(report.Error); errMsg != "" {
		current.Error = errMsg
	}
	if report.CorePinResult != nil {
		current.CorePinResult = report.CorePinResult
	}
	if report.PendingCheckpoints > 0 || report.CorePinResult != nil {
		current.PendingCheckpoints = report.PendingCheckpoints
	}

	if report.Status == SystemUpdateStatusRunning {
		lease := now.Add(systemUpdateRunningLeaseTTL)
		current.LeaseExpiresAt = &lease
	} else {
		current.Status = report.Status
		finished := now
		current.FinishedAt = &finished
		current.LeaseExpiresAt = nil
	}

	if err := s.saveSystemUpdateRequestLocked(ctx, current); err != nil {
		return nil, http.StatusBadGateway, err
	}
	return current, http.StatusOK, nil
}

func (s *Server) registerSystemUpdateRoutes(apiMux *http.ServeMux) {
	apiMux.HandleFunc("GET /api/updates/requests/pending", s.handleGetPendingSystemUpdate)
	apiMux.HandleFunc("POST /api/updates/requests/claim", s.handleClaimSystemUpdate)
	apiMux.HandleFunc("POST /api/updates/requests/report", s.handleReportSystemUpdate)
	apiMux.HandleFunc("DELETE /api/updates/requests/{id}", s.handleCancelSystemUpdate)
}

func (s *Server) handleGetPendingSystemUpdate(w http.ResponseWriter, r *http.Request) {
	if strings.TrimSpace(r.Header.Get(guard.SetupHeader)) != guard.SetupHeaderValue {
		writeError(w, http.StatusForbidden, oops.In(errDomain).New("missing or invalid "+guard.SetupHeader+" header"))
		return
	}
	req, code, err := s.pollPendingSystemUpdate(r.Context())
	if err != nil {
		writeError(w, code, err)
		return
	}
	writeJSON(w, code, struct {
		Request *SystemUpdateRequest `json:"request"`
	}{
		Request: req,
	})
}

func (s *Server) handleClaimSystemUpdate(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	req, code, err := s.claimSystemUpdate(r.Context(), body.ID)
	if err != nil {
		writeError(w, code, err)
		return
	}
	writeJSON(w, code, req)
}

func (s *Server) handleReportSystemUpdate(w http.ResponseWriter, r *http.Request) {
	var body SystemUpdateReportRequest
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	req, code, err := s.reportSystemUpdate(r.Context(), body)
	if err != nil {
		writeError(w, code, err)
		return
	}
	writeJSON(w, code, req)
}

func (s *Server) handleCancelSystemUpdate(w http.ResponseWriter, r *http.Request) {
	req, code, err := s.cancelSystemUpdate(r.Context(), r.PathValue("id"))
	if err != nil {
		writeError(w, code, err)
		return
	}
	writeJSON(w, code, req)
}
