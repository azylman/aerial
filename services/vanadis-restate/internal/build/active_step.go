package build

import (
	"fmt"
	"strings"
	"time"

	restate "github.com/restatedev/sdk-go"

	"github.com/azylman/aerial/pkg/buildplan"
	"github.com/azylman/aerial/services/vanadis-restate/internal/store"
)

// ActiveStepWidgetTimeout bounds the active-step status widget delivery timeout.
const ActiveStepWidgetTimeout = 10 * time.Second

// UpdateActiveStepRequest carries the target chunk and active step description.
type UpdateActiveStepRequest = buildplan.UpdateActiveStepRequest

// AckResponse represents an acknowledgement response from a Restate handler.
type AckResponse struct {
	Status string `json:"status"`
}

// UpdateActiveStep is retained as a no-op compatibility handler for any
// in-flight Restate journal entries; live chunk status ticks now PATCH eri's
// normalized card API directly.
func (*BuildObject) UpdateActiveStep(_ restate.ObjectSharedContext, req UpdateActiveStepRequest) (AckResponse, error) {
	if strings.TrimSpace(req.ChunkID) == "" && req.ActiveSteps == nil && !req.ClearAll {
		err := fmt.Errorf("%w: chunk_id cannot be empty without active_steps", store.ErrInvalidBuildInput)
		RecordReconcileError("UpdateActiveStep", err)
		return AckResponse{}, restate.ToTerminalError(err, restate.WithErrorCode(400))
	}
	return AckResponse{Status: "ok"}, nil
}
