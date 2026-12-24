package prflow

import (
	"context"

	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/services/vanadis-restate/internal/executor"
	"github.com/azylman/aerial/services/vanadis-restate/internal/model"
)

// HandleDeployFailureEvent marks the chunk deploy-failed and wakes the thread.
// For PR-attached action chunks it advances stall_nudges (unless an action turn
// is still active or the chunk was already in deploy_failed) and dispatches a
// counted action generation so verdictless turn handling cannot strand it.
func (f *Flow) HandleDeployFailureEvent(ctx context.Context, buildID, chunkID string, ev prwire.PRLifecycleEvent) error {
	banner := executor.FormatDeployFailureBanner(ev)
	if f.Store != nil {
		bld, chunk, err := f.LookupBuildChunk(ctx, buildID, chunkID)
		if err != nil {
			return err
		}
		if chunk.Mode == chunkModeAction && chunk.PRNumber > 0 {
			return f.handleActionDeployFailure(ctx, buildID, chunkID, banner, bld, chunk, ev)
		}
		if err := f.Store.UpdateChunkBannerAndStatus(ctx, chunkID, statusDeployFailed, banner); err != nil {
			return err
		}
	}
	if f.Exec != nil {
		if err := f.dispatchSilentThreadWakePrompt(ctx, buildID, chunkID, executor.FormatDeployFailurePrompt(ev), ""); err != nil {
			return err
		}
		f.syncBuildWidget(ctx, buildID, banner+" — remediation in progress")
	}
	return nil
}

func (f *Flow) handleActionDeployFailure(ctx context.Context, buildID, chunkID, banner string, bld *model.VanadisBuild, chunk model.VanadisChunk, ev prwire.PRLifecycleEvent) error {
	active, err := f.Exec.HasActiveActionTurn(ctx, chunk)
	if err != nil {
		return err
	}
	bump := !active && chunk.Status != statusDeployFailed
	if err := f.Store.MarkActionDeployFailed(ctx, chunkID, banner, bump); err != nil {
		return err
	}
	if f.Exec == nil {
		return nil
	}
	if active {
		// MarkActionDeployFailed persisted the failure banner; keep generation
		// unchanged so the active turn finishes and FormatActionResumePrompt
		// delivers the banner and evidence on the next automatic resume.
		f.syncBuildWidget(ctx, buildID, banner+" — remediation in progress")
		return nil
	}
	if bump {
		_, refreshed, rErr := f.LookupBuildChunk(ctx, buildID, chunkID)
		if rErr != nil {
			return rErr
		}
		chunk = refreshed
	}
	dispatchID := model.ActionDispatchID(chunk)
	if err := f.DispatchChunkRemediationForChunk(ctx, bld, chunk, dispatchID, executor.FormatActionDeployFailurePrompt(chunk, ev), false); err != nil {
		return err
	}
	f.syncBuildWidget(ctx, buildID, banner+" — remediation in progress")
	return nil
}
