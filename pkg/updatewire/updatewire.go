// Package updatewire holds the shared system-update queue and Core pin wire
// contracts between setup-wizard and the desktop app.
package updatewire

import "time"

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

// CorePinPRResult describes the Pull Request created or updated by a Core pin bump.
type CorePinPRResult struct {
	Number       int    `json:"number"`
	HTMLURL      string `json:"html_url"`
	Branch       string `json:"branch"`
	DirectCommit bool   `json:"direct_commit,omitempty"`
}

// CorePinUpdateResult describes the outcome of applying an Aerial Core pin update.
type CorePinUpdateResult struct {
	Updated            bool             `json:"updated"`
	CurrentCommit      string           `json:"current_commit"`
	LatestCommit       string           `json:"latest_commit"`
	NextCommit         string           `json:"next_commit,omitempty"`
	PendingCheckpoints int              `json:"pending_checkpoints,omitempty"`
	ChangedServices    []string         `json:"changed_services,omitempty"`
	PR                 *CorePinPRResult `json:"pr,omitempty"`
}

// SystemUpdateRequest is the persisted queue entry exchanged via setup-wizard's update queue API.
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

// SystemUpdateReportRequest reports progress or terminal outcome for a claimed update request.
type SystemUpdateReportRequest struct {
	ID                 string               `json:"id"`
	Status             SystemUpdateStatus   `json:"status"`
	Summary            string               `json:"summary,omitempty"`
	Error              string               `json:"error,omitempty"`
	CorePinResult      *CorePinUpdateResult `json:"core_pin_result,omitempty"`
	PendingCheckpoints int                  `json:"pending_checkpoints,omitempty"`
}

// IsValidSystemUpdateAction reports whether action is an allowlisted system update action.
func IsValidSystemUpdateAction(action SystemUpdateAction) bool {
	switch action {
	case SystemUpdateActionCore, SystemUpdateActionVM, SystemUpdateActionDesktop, SystemUpdateActionAll:
		return true
	default:
		return false
	}
}
