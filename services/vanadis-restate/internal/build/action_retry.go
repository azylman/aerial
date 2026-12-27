package build

import (
	"context"
	"strings"

	restate "github.com/restatedev/sdk-go"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/githubapi"
	"github.com/azylman/aerial/services/vanadis-restate/internal/store"
)

// RetryActionChunk journals the accepted generation separately from launching.
// A crash before the reset acknowledgement replays the idempotent transaction;
// a crash after it replays only reconciliation, never another generation reset.
func (b *BuildObject) RetryActionChunk(ctx restate.ObjectContext, req store.RetryActionChunkRequest) (store.RetryActionChunkResult, error) {
	if b == nil || b.store == nil {
		return store.RetryActionChunkResult{}, restate.TerminalErrorf("retry authority not configured")
	}
	rt := b.getRuntime(ctx)
	if !retryActionRequestMatches(req, rt.Key()) {
		return store.RetryActionChunkResult{}, ToTerminalErr(oops.In(errDomain).Errorf("%w: build key, chunk, expected dispatch and reason are required", store.ErrInvalidBuildInput))
	}
	reset, err := rt.RunReconcileStep("retry-action-reset", func(runCtx context.Context) (reconcileStepOutput, error) {
		priorRepo, priorPRNumber := b.priorRetryPRTarget(runCtx, req.BuildID, req.ChunkID)
		result, err := b.store.RetryActionChunk(runCtx, req)
		if err != nil {
			return reconcileStepOutput{}, ToTerminalErr(err)
		}
		if result == nil || !result.Accepted || result.BuildID != req.BuildID || result.ChunkID != req.ChunkID || result.DispatchID == "" {
			return reconcileStepOutput{}, oops.In(errDomain).New("invalid retry reset acknowledgement")
		}
		return reconcileStepOutput{
			RetryResult:   result,
			RetryPRRepo:   priorRepo,
			RetryPRNumber: priorPRNumber,
		}, nil
	})
	if err != nil {
		return store.RetryActionChunkResult{}, err
	}
	if reset.RetryResult == nil {
		return store.RetryActionChunkResult{}, oops.In(errDomain).New("retry journal missing accepted generation")
	}
	b.notifyRetryPRCheckRerun(rt, reset)
	// The reopened build may notify its next terminal outcome independently of
	// the failed generation. Preserve every sibling launch acknowledgement.
	state, err := rt.GetState()
	if err != nil {
		return store.RetryActionChunkResult{}, err
	}
	if state != nil && state.TerminalNotified {
		state.TerminalNotified = false
		rt.SetState(*state)
	}
	if _, err := b.executeObjectTransition(retryReconcileRuntime{rt}, "retry-action-reconcile", nil); err != nil {
		// Reset is committed; durable recovery owns the accepted generation.
		return store.RetryActionChunkResult{}, oops.In(errDomain).New("retry reconciliation pending: " + err.Error())
	}
	return *reset.RetryResult, nil
}

// After reset, continuation errors must remain retriable before journaling.
type retryReconcileRuntime struct{ objectRuntime }

func (r retryReconcileRuntime) RunReconcileStep(name string, fn func(context.Context) (reconcileStepOutput, error)) (reconcileStepOutput, error) {
	return r.objectRuntime.RunReconcileStep(name, func(ctx context.Context) (reconcileStepOutput, error) {
		out, err := fn(ctx)
		if err != nil {
			return out, oops.In(errDomain).New("retry continuation pending: " + err.Error())
		}
		return out, nil
	})
}

func retryActionRequestMatches(req store.RetryActionChunkRequest, key string) bool {
	return store.ValidRetryInstructionPair(req) && strings.TrimSpace(req.BuildID) != "" && req.BuildID == key && strings.TrimSpace(req.ChunkID) != "" && strings.TrimSpace(req.ExpectedDispatchID) != "" && strings.TrimSpace(req.Reason) != ""
}

func (b *BuildObject) priorRetryPRTarget(ctx context.Context, buildID, chunkID string) (string, int) {
	_, chunks, err := b.store.GetBuild(ctx, buildID)
	if err != nil {
		return "", 0
	}
	for _, c := range chunks {
		if c.ID == chunkID && strings.EqualFold(strings.TrimSpace(c.Mode), "pr") && c.PRNumber > 0 {
			return strings.TrimSpace(c.Repo), c.PRNumber
		}
	}
	return "", 0
}

func (b *BuildObject) notifyRetryPRCheckRerun(rt objectRuntime, reset reconcileStepOutput) {
	if reset.RetryPRNumber <= 0 {
		return
	}
	if qualified := githubapi.QualifyRepo(b.executor.GitHubOwner(), reset.RetryPRRepo); strings.Contains(qualified, "/") {
		rt.SendPRCheckRerun(qualified, reset.RetryPRNumber)
	}
}
