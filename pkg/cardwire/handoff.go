package cardwire

import (
	"time"

	"github.com/azylman/aerial/pkg/progresscard"
)

// ThreadSession checklist handoff Restate handler names.
const (
	HandlerRecordChecklist       = "RecordChecklist"
	HandlerClaimChecklistHandoff = "ClaimChecklistHandoff"
)

// ChecklistHandoffRecordRequest snapshots a turn's active or finalized Discord checklist card
// onto its ThreadSession Virtual Object for durable handoff to Vanadis builds.
type ChecklistHandoffRecordRequest struct {
	TurnID    string              `json:"turn_id"`
	CardKey   string              `json:"card_key,omitempty"`
	ChannelID string              `json:"channel_id,omitempty"`
	MessageID string              `json:"message_id,omitempty"`
	Items     []string            `json:"items,omitempty"`
	Steps     []progresscard.Step `json:"steps,omitempty"`
	StartedAt time.Time           `json:"started_at,omitempty"`
	Finished  bool                `json:"finished,omitempty"`
}

// ClaimChecklistHandoffRequest claims a thread's recorded checklist card for a Vanadis build.
type ClaimChecklistHandoffRequest struct {
	BuildID string `json:"build_id"`
}

// ClaimChecklistHandoffResponse returns the claimed Discord checklist card details when available.
type ClaimChecklistHandoffResponse struct {
	Claimed   bool                `json:"claimed"`
	CardKey   string              `json:"card_key,omitempty"`
	ChannelID string              `json:"channel_id,omitempty"`
	MessageID string              `json:"message_id,omitempty"`
	Items     []string            `json:"items,omitempty"`
	Steps     []progresscard.Step `json:"steps,omitempty"`
	StartedAt time.Time           `json:"started_at,omitempty"`
}
