package build

import (
	"time"

	"github.com/azylman/aerial/pkg/buildplan"
	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/services/vanadis-restate/internal/store"
)

const (
	statusPending      = "pending"
	statusRunning      = "running"
	statusCoding       = "coding"
	statusOpen         = "open"
	statusPROpened     = "pr_opened"
	statusMerged       = "merged"
	statusSynced       = "synced"
	statusDeploying    = "deploying"
	statusDeployed     = "deployed"
	statusConflict     = "conflict"
	statusDeployFailed = "deploy_failed"
	statusCIFailed     = "ci_failed"
	chunkModeAction    = "action"
	effortLow          = "low"
	effortMedium       = "medium"
	effortHigh         = "high"
)

// ErrChunkNotFound aliases the store package sentinel so errors.Is identity
// holds for chunk lookups wherever the lookup executes.
var ErrChunkNotFound = store.ErrChunkNotFound

type CreateBuildRequest struct {
	ID              string                   `json:"id"`
	Agent           string                   `json:"agent,omitempty"`
	ThreadID        string                   `json:"thread_id"`
	Tier            int                      `json:"tier"`
	Title           string                   `json:"title"`
	Objective       string                   `json:"objective"`
	SharedContext   string                   `json:"shared_context,omitempty"`
	StatusMessageID string                   `json:"status_message_id,omitempty"`
	CardKey         string                   `json:"card_key,omitempty"`
	StartedAt       time.Time                `json:"started_at,omitempty"`
	PrepSteps       []progresscard.Step      `json:"prep_steps,omitempty"`
	Quiet           bool                     `json:"quiet"`
	Chunks          []store.CreateChunkInput `json:"chunks"`
}

type AppendChunksRequest struct {
	Chunks []store.CreateChunkInput `json:"chunks"`
}

// CompleteChunkRequest is an action chunk's explicit completion verdict.
type CompleteChunkRequest = buildplan.CompleteChunkRequest

// CompleteChunkResponse reports whether the verdict completed the chunk.
type CompleteChunkResponse = buildplan.CompleteChunkResponse

// SinkWidgetResponse reports the newly posted Discord status card message ID.
type SinkWidgetResponse struct {
	BuildID   string `json:"build_id"`
	MessageID string `json:"message_id"`
	Sunk      bool   `json:"sunk"`
}
