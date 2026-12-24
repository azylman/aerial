package prflow

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/buildplan"
	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/services/vanadis-restate/internal/ericlient"
	"github.com/azylman/aerial/services/vanadis-restate/internal/executor"
	"github.com/azylman/aerial/services/vanadis-restate/internal/model"
	"github.com/azylman/aerial/services/vanadis-restate/internal/store"
)

// errDomain is the oops domain for errors raised by the prflow package.
const errDomain = "vanadis-restate.prflow"

// Frozen lifecycle vocabulary mirrored from internal/build/requests.go so wire
// values (statuses, event names) stay byte-identical across the extraction.
const (
	prEventOpened      = "opened"
	statusRunning      = "running"
	statusCoding       = "coding"
	statusMerged       = "merged"
	statusFailed       = "failed"
	statusConflict     = "conflict"
	statusCIFailed     = "ci_failed"
	statusDeployFailed = "deploy_failed"
	statusSynced       = "synced"
	statusDeploying    = "deploying"
	statusDeployed     = "deployed"
	statusCompleted    = "completed"
	statusCancelled    = "cancelled"

	chunkModeAction = "action"
	effortMedium    = "medium"
)

// ErrPRTransitionSkipped aliases the store package sentinel so errors.Is
// identity holds wherever the lifecycle transition executes.
var ErrPRTransitionSkipped = store.ErrPRTransitionSkipped

// Flow executes PR lifecycle transitions against the durable store and the
// executor side-effect surface.
type Flow struct {
	Store store.VanadisStore
	Exec  *executor.Executor
}

// NewFlow binds a Flow to the given store and side-effect executor.
func NewFlow(st store.VanadisStore, exec *executor.Executor) *Flow {
	return &Flow{Store: st, Exec: exec}
}

// RecordPRHeadRevision validates a synchronize/opened head SHA against live
// GitHub state and records the accepted revision.
func (f *Flow) RecordPRHeadRevision(ctx context.Context, chunkID string, ev prwire.PRLifecycleEvent) error {
	headSHA := strings.TrimSpace(ev.HeadSHA)
	if headSHA != "" && f.Exec != nil {
		if err := f.Exec.ValidatePRHead(ctx, ev.Repo, ev.PRNumber, headSHA); err != nil {
			return err
		}
		ctx = context.WithValue(ctx, store.PrHeadVerifiedContextKey{}, true)
	}
	if f.Store == nil {
		return nil
	}
	return f.Store.ResetPRCheckState(ctx, chunkID, headSHA, "")
}

// RecordPRMergeRevision follows an accepted merged lifecycle transition.
func (f *Flow) RecordPRMergeRevision(ctx context.Context, chunkID, rawHeadSHA, rawMergeSHA string) error {
	mergeSHA := strings.TrimSpace(rawMergeSHA)
	if mergeSHA == "" {
		return nil
	}
	if f.Store == nil {
		return nil
	}
	return f.Store.ResetPRCheckState(ctx, chunkID, strings.TrimSpace(rawHeadSHA), mergeSHA)
}

// HandlePRCheckEvent records a CI check state transition for a chunk.
func (f *Flow) HandlePRCheckEvent(ctx context.Context, chunkID, event string, ev prwire.PRLifecycleEvent) error {
	checkName := strings.TrimSpace(ev.CheckName)
	if checkName == "" {
		return nil
	}
	checkState := strings.TrimSpace(ev.CheckState)
	if event == "check_failed" || event == "ci_failed" {
		checkState = statusFailed
	}
	if checkState == "" {
		return nil
	}
	if f.Store == nil {
		return nil
	}
	return f.Store.RecordPRCheckStatus(ctx, chunkID, strings.TrimSpace(ev.HeadSHA), checkName, checkState)
}

// LookupBuildChunk loads the build and the named chunk with capped effort.
func (f *Flow) LookupBuildChunk(ctx context.Context, buildID, chunkID string) (*model.VanadisBuild, model.VanadisChunk, error) {
	bld, chunks, err := f.Store.GetBuild(ctx, buildID)
	if err != nil {
		return nil, model.VanadisChunk{}, err
	}
	chunk := model.VanadisChunk{ID: chunkID, BuildID: buildID, Effort: effortMedium}
	for _, c := range chunks {
		if c.ID == chunkID {
			chunk = c
			if eff, effErr := buildplan.NormalizeChunkEffort(c.Effort); effErr == nil {
				chunk.Effort = eff
			} else {
				chunk.Effort = effortMedium
			}
			break
		}
	}
	return bld, chunk, nil
}

// DispatchChunkRemediationForChunk dispatches a remediation prompt for a chunk.
func (f *Flow) DispatchChunkRemediationForChunk(ctx context.Context, bld *model.VanadisBuild, chunk model.VanadisChunk, dispatchID, prompt string, skipIfActive ...bool) error {
	skip := true
	if len(skipIfActive) > 0 {
		skip = skipIfActive[0]
	}
	agent := ""
	if bld != nil && strings.TrimSpace(bld.Agent) != "" {
		agent = strings.TrimSpace(bld.Agent)
		ctx = ericlient.WithAgent(ctx, agent)
	} else if fromCtx := ericlient.AgentFromContext(ctx); fromCtx != "" {
		agent = fromCtx
	}
	cardKey := ""
	buildID := ""
	if bld != nil {
		buildID = strings.TrimSpace(bld.ID)
		cardKey = executor.ResolveBuildCardKey(*bld)
	}
	effort, err := buildplan.NormalizeChunkEffort(chunk.Effort)
	if err != nil {
		effort = effortMedium
	}
	return f.Exec.DispatchChunkRemediation(ctx, eriwire.BrainDispatchRequest{
		ID:             dispatchID,
		Agent:          agent,
		Source:         "vanadis-restate",
		SessionID:      "vanadis-" + strings.TrimSpace(chunk.ID),
		TargetID:       strings.TrimSpace(bld.ThreadID),
		VanadisChunkID: strings.TrimSpace(chunk.ID),
		VanadisBuildID: buildID,
		CardKey:        cardKey,
		Prompt:         prompt,
		Effort:         effort,
		SkipIfActive:   skip,
	})
}

// NotifyChunkFailure cancels the failed chunk's dispatch and syncs the card.
// Build reconciliation owns the failure wake and the failure events: a failed
// chunk blocks only its dependents while other chunks continue.
func (f *Flow) NotifyChunkFailure(ctx context.Context, bld model.VanadisBuild, chunkID, reason string) error {
	if f == nil || f.Exec == nil {
		return nil
	}
	if strings.TrimSpace(bld.Agent) != "" {
		ctx = ericlient.WithAgent(ctx, bld.Agent)
	}
	if cErr := f.Exec.CancelChunkDispatch(ctx, chunkID); cErr != nil {
		slog.WarnContext(ctx, "[vanadis-restate] cancel chunk dispatch failed", "chunk_id", chunkID, "error", cErr)
	}
	buildObj := bld
	var chunks []model.VanadisChunk
	if f.Store != nil {
		fetched, fetchedChunks, gErr := f.Store.GetBuild(ctx, bld.ID)
		if gErr != nil {
			return oops.In(errDomain).With("build_id", bld.ID).Wrapf(gErr, "get build %s for failure notification", bld.ID)
		}
		if fetched != nil {
			buildObj = *fetched
			chunks = fetchedChunks
			if strings.TrimSpace(buildObj.Agent) != "" {
				ctx = ericlient.WithAgent(ctx, buildObj.Agent)
			}
		}
	}
	if _, sErr := f.Exec.SyncBuildWidget(ctx, f.Store, buildObj, chunks, chunkFailureNotice(chunks, chunkID, reason)); sErr != nil {
		slog.WarnContext(ctx, "[vanadis-restate] sync widget warning", "error", sErr)
	}
	return nil
}

// chunkFailureNotice is the card notice for a failed chunk.
func chunkFailureNotice(chunks []model.VanadisChunk, chunkID, reason string) string {
	for _, c := range chunks {
		if c.ID == chunkID {
			return fmt.Sprintf("Chunk %d failed: %s (other chunks continue)", c.ChunkIndex+1, reason)
		}
	}
	return fmt.Sprintf("Chunk failed: %s (other chunks continue)", reason)
}

// dispatchSilentThreadWakePrompt wakes the build thread as a silent
// background dispatch so the turn's final text is not posted to Discord.
func (f *Flow) dispatchSilentThreadWakePrompt(ctx context.Context, buildID, chunkID, prompt, occurrence string) error {
	if f.Store == nil {
		return nil
	}
	bld, _, gErr := f.Store.GetBuild(ctx, buildID)
	if gErr != nil {
		return gErr
	}
	if bld == nil {
		return store.ErrBuildNotFound
	}
	if strings.TrimSpace(bld.Agent) != "" {
		ctx = ericlient.WithAgent(ctx, bld.Agent)
	}
	if dErr := f.Exec.DispatchSilentWakePrompt(ctx, *bld, chunkID, prompt, occurrence); dErr != nil {
		if errors.Is(dErr, eriwire.ErrDispatchActive) {
			return nil
		}
		slog.WarnContext(ctx, "[vanadis-restate] silent wake dispatch warning", "error", dErr)
		return dErr
	}
	return nil
}

func isFailureNotificationEligible(chk *model.VanadisChunk, failed bool, reason string) bool {
	return failed || (chk != nil && chk.Status == statusFailed && strings.HasSuffix(strings.TrimSpace(chk.Banner), ": "+reason))
}

func (f *Flow) resumeCapReachedNotificationIfEligible(ctx context.Context, buildID, chunkID string, ev prwire.PRLifecycleEvent) (bool, error) {
	if f.Store == nil || f.Exec == nil {
		return false, nil
	}
	_, chunk, err := f.LookupBuildChunk(ctx, buildID, chunkID)
	if err != nil {
		return false, oops.In(errDomain).Errorf("%w: %w", ErrPRTransitionSkipped, err)
	}
	if head := strings.TrimSpace(ev.HeadSHA); head != "" && chunk.HeadSHA != "" && !strings.EqualFold(chunk.HeadSHA, head) {
		return false, nil
	}
	if !isFailureNotificationEligible(&chunk, false, "ci_remediation_cap_reached") {
		return false, nil
	}
	return true, f.HandleCIRemediationCapReached(ctx, chunkID, chunk.CIFailCount, ev)
}

func (f *Flow) handleSkippedCheckTransition(ctx context.Context, buildID, chunkID string, ev prwire.PRLifecycleEvent, err error) error {
	if errors.Is(err, ErrPRTransitionSkipped) {
		if handled, rErr := f.resumeCapReachedNotificationIfEligible(ctx, buildID, chunkID, ev); handled || rErr != nil {
			return rErr
		}
	}
	return err
}

func (f *Flow) handleCIFailureAtCap(ctx context.Context, buildID, chunkID, banner, cleanHead string, chunk model.VanadisChunk, ev prwire.PRLifecycleEvent) error {
	if chunk.CIFailCount == executor.MaxCIRemediationAttempts && cleanHead != "" && strings.EqualFold(strings.TrimSpace(chunk.RemediatedSHA), cleanHead) {
		f.syncBuildWidget(ctx, buildID, banner+" — remediation in progress")
		return nil
	}
	failCount := chunk.CIFailCount
	if f.Store != nil && chunk.CIFailCount == executor.MaxCIRemediationAttempts {
		var err error
		failCount, err = f.Store.IncrementChunkCIFailCount(ctx, chunkID, banner)
		if err != nil {
			return err
		}
	}
	return f.HandleCIRemediationCapReached(ctx, chunkID, failCount, ev)
}

// HandleCIRemediationCapReached fails the chunk once CI remediation attempts
// are exhausted and dispatches an in-line thread remediation prompt to the build's source thread.
func (f *Flow) HandleCIRemediationCapReached(ctx context.Context, chunkID string, failCount int, ev prwire.PRLifecycleEvent) error {
	if f == nil || f.Store == nil {
		return nil
	}
	bld, chk, failed, err := f.Store.FailChunk(ctx, chunkID, "ci_remediation_cap_reached", "")
	if err != nil {
		return err
	}
	if !isFailureNotificationEligible(chk, failed, "ci_remediation_cap_reached") || bld == nil || f.Exec == nil {
		return nil
	}
	if strings.TrimSpace(bld.Agent) != "" {
		ctx = ericlient.WithAgent(ctx, bld.Agent)
	}
	details, err := f.Exec.ResolveCIFailureDetailsChecked(ctx, ev.Repo, ev.PRNumber, ev.CheckName, ev.HeadSHA, ev.CheckURL, ev.Details)
	if err != nil {
		return err
	}
	if cErr := f.Exec.CancelChunkDispatch(ctx, chunkID); cErr != nil {
		slog.WarnContext(ctx, "[vanadis-restate] cancel chunk dispatch failed", "chunk_id", chunkID, "error", cErr)
	}
	summary, promptCtx := executor.FormatInlineCapRemediationPromptParts(ev, details, chunkID, failCount, executor.MaxCIRemediationAttempts)
	headSHA := strings.ToLower(strings.TrimSpace(ev.HeadSHA))
	wakeKey := fmt.Sprintf("vanadis-ci-cap:%s:%s:%d", strings.TrimSpace(chunkID), headSHA, failCount)
	if chk != nil && !chk.CompletedAt.IsZero() {
		wakeKey += ":" + chk.CompletedAt.UTC().Format(time.RFC3339Nano)
	}
	promptErr := f.Exec.DispatchWakePromptKeyedWithContext(ctx, strings.TrimSpace(bld.ThreadID), summary, promptCtx, wakeKey)
	banner := fmt.Sprintf("CI remediation cap (%d/%d) reached — inline thread remediation in progress", executor.MaxCIRemediationAttempts, executor.MaxCIRemediationAttempts)
	f.syncBuildWidget(ctx, bld.ID, banner)
	return promptErr
}

// CIRemediationNoOutcomeReason is the failure reason for a CI fix-up turn that
// ended without pushing, overriding RoboRev, or calling fail_chunk.
const CIRemediationNoOutcomeReason = "ci_remediation_no_outcome"

// HandleCIRemediationTurnEnded resumes once or pauses the chunk when the
// current CI fix-up turn ended verdictless and nothing moved: the chunk is
// still ci_failed on the same attempt, the PR is open on the dispatched head,
// and (for RoboRev failures) no override is recorded on that head. Every other
// case is a no-op because some other path already acted.
func (f *Flow) HandleCIRemediationTurnEnded(ctx context.Context, buildID, chunkID, dispatchID string) error {
	if f == nil || f.Store == nil || f.Exec == nil {
		return nil
	}
	headSHA, attempt, isResume, ok := executor.ParseCIRemediationDispatchID(chunkID, dispatchID)
	if !ok || headSHA == "" {
		return nil
	}
	bld, chunks, err := f.Store.GetBuild(ctx, buildID)
	if err != nil {
		return err
	}
	idx := FindChunkIndex(chunks, chunkID)
	if bld == nil || idx < 0 {
		return nil
	}
	chunk := chunks[idx]
	if !isEligibleCIRemediationChunk(chunk, attempt) || hasActiveChunkCheck(chunk) {
		return nil
	}
	liveHead, liveBranch, open, err := f.Exec.LivePRHeadState(ctx, chunk.Repo, chunk.PRNumber)
	if err != nil {
		return err
	}
	if !open || !strings.EqualFold(liveHead, headSHA) {
		return nil
	}
	overridden, oErr := f.isRoboRevOverridden(ctx, chunk, headSHA)
	if oErr != nil {
		return oErr
	}
	if overridden {
		return nil
	}
	active, aErr := f.hasActiveCIFailureChecks(ctx, chunk, headSHA)
	if aErr != nil {
		return aErr
	}
	if active {
		return nil
	}
	if !isResume {
		return f.dispatchCIRemediationResume(ctx, bld, chunks, chunk, headSHA, liveBranch, attempt)
	}
	content := fmt.Sprintf("🛑 [%s#%d] CI fix-up turn ended without pushing a fix, recording an override, or calling fail_chunk. Chunk paused for a decision.", chunk.Repo, chunk.PRNumber)
	return f.pauseChunk(ctx, chunkID, CIRemediationNoOutcomeReason, content, "CI fix-up turn ended without an outcome — awaiting a decision")
}

func (f *Flow) dispatchCIRemediationResume(ctx context.Context, bld *model.VanadisBuild, chunks []model.VanadisChunk, chunk model.VanadisChunk, headSHA, branch string, attempt int) error {
	resumeDispatchID := executor.CIRemediationResumeDispatchID(chunk.ID, headSHA, attempt)
	resumePrompt := executor.FormatCIRemediationResumePrompt(chunk, headSHA, branch, resumeDispatchID)
	// eri dedupes by dispatch ID, so never skip: a dropped resume would pause prematurely.
	if err := f.DispatchChunkRemediationForChunk(ctx, bld, chunk, resumeDispatchID, resumePrompt, false); err != nil {
		return err
	}
	banner := fmt.Sprintf("Chunk %d CI fix-up turn ended without an outcome — automatic resume dispatched", chunk.ChunkIndex+1)
	if _, sErr := f.Exec.SyncBuildWidget(ctx, f.Store, *bld, chunks, banner); sErr != nil {
		slog.WarnContext(ctx, "[vanadis-restate] sync build widget warning", "error", sErr)
	}
	return nil
}

// ConflictRemediationNoOutcomeReason is the failure reason for a
// conflict-remediation turn that ended without pushing a new commit or calling
// fail_chunk.
const ConflictRemediationNoOutcomeReason = "conflict_remediation_no_outcome"

// HandleConflictRemediationTurnEnded resumes once or pauses the chunk when a
// conflict-remediation turn ended verdictless and nothing moved: the chunk is
// still in conflict status and the PR is still open on the same head SHA.
func (f *Flow) HandleConflictRemediationTurnEnded(ctx context.Context, buildID, chunkID, dispatchID string) error {
	if f == nil || f.Store == nil || f.Exec == nil {
		return nil
	}
	shortSHA, isResume, ok := executor.ParseConflictRemediationDispatchID(chunkID, dispatchID)
	if !ok {
		return nil
	}
	bld, chunks, err := f.Store.GetBuild(ctx, buildID)
	if err != nil {
		return err
	}
	idx := FindChunkIndex(chunks, chunkID)
	if bld == nil || idx < 0 {
		return nil
	}
	chunk := chunks[idx]
	if strings.TrimSpace(chunk.Status) != statusConflict || chunk.PRNumber <= 0 {
		return nil
	}
	liveHead, liveBranch, open, err := f.Exec.LivePRHeadState(ctx, chunk.Repo, chunk.PRNumber)
	if err != nil {
		return err
	}
	if !open {
		return nil
	}
	cleanLiveHead := strings.ToLower(strings.TrimSpace(liveHead))
	if shortSHA != "" && !strings.HasPrefix(cleanLiveHead, strings.ToLower(shortSHA)) {
		return nil
	}
	if shortSHA == "" && strings.TrimSpace(chunk.HeadSHA) != "" && !strings.EqualFold(strings.TrimSpace(liveHead), strings.TrimSpace(chunk.HeadSHA)) {
		return nil
	}
	if !isResume {
		return f.dispatchConflictRemediationResume(ctx, bld, chunks, chunk, liveHead, liveBranch)
	}
	content := fmt.Sprintf("🛑 [%s#%d] Conflict remediation turn ended without pushing a new commit or calling fail_chunk. Chunk paused for a decision.", chunk.Repo, chunk.PRNumber)
	return f.pauseChunk(ctx, chunkID, ConflictRemediationNoOutcomeReason, content, "Conflict remediation turn ended without an outcome — awaiting a decision")
}

func (f *Flow) dispatchConflictRemediationResume(ctx context.Context, bld *model.VanadisBuild, chunks []model.VanadisChunk, chunk model.VanadisChunk, headSHA, branch string) error {
	resumeDispatchID := executor.ConflictRemediationResumeDispatchID(chunk.ID, headSHA)
	resumePrompt := executor.FormatConflictRemediationResumePrompt(chunk, headSHA, branch, resumeDispatchID)
	if err := f.DispatchChunkRemediationForChunk(ctx, bld, chunk, resumeDispatchID, resumePrompt, false); err != nil {
		return err
	}
	banner := fmt.Sprintf("Chunk %d conflict remediation turn ended without an outcome — automatic resume dispatched", chunk.ChunkIndex+1)
	if _, sErr := f.Exec.SyncBuildWidget(ctx, f.Store, *bld, chunks, banner); sErr != nil {
		slog.WarnContext(ctx, "[vanadis-restate] sync build widget warning", "error", sErr)
	}
	return nil
}

func isEligibleCIRemediationChunk(chunk model.VanadisChunk, attempt int) bool {
	return strings.TrimSpace(chunk.Status) == statusCIFailed && chunk.PRNumber > 0 && chunk.CIFailCount == attempt
}

func (f *Flow) isRoboRevOverridden(ctx context.Context, chunk model.VanadisChunk, headSHA string) (bool, error) {
	if !hasFailingRoboRevCheck(chunk) {
		return false, nil
	}
	return f.Exec.HasRoboRevOverride(ctx, chunk.Repo, chunk.PRNumber, headSHA)
}

func (f *Flow) hasActiveCIFailureChecks(ctx context.Context, chunk model.VanadisChunk, headSHA string) (bool, error) {
	if !hasRecordedCIFailure(chunk) {
		return false, nil
	}
	return f.Exec.HasActiveOrRecoveredChecks(ctx, chunk.Repo, headSHA)
}

func hasActiveChunkCheck(chunk model.VanadisChunk) bool {
	hasActive := false
	for name, state := range chunk.CIChecks {
		if strings.HasPrefix(strings.TrimSpace(name), "_") {
			continue
		}
		if state == statusFailed {
			return false
		}
		if state == "pending" || state == "running" {
			hasActive = true
		}
	}
	return hasActive
}

func hasRecordedCIFailure(chunk model.VanadisChunk) bool {
	for name, state := range chunk.CIChecks {
		if strings.HasPrefix(strings.TrimSpace(name), "_") {
			continue
		}
		if state == statusFailed {
			return true
		}
	}
	return strings.HasPrefix(strings.TrimSpace(chunk.Banner), "CI check ")
}

// hasFailingRoboRevCheck reports whether the chunk's recorded checks or its
// failure banner name a failing RoboRev gate.
func hasFailingRoboRevCheck(chunk model.VanadisChunk) bool {
	hasRoboRev := false
	for name, state := range chunk.CIChecks {
		if strings.TrimSpace(name) == "_" {
			continue
		}
		if state == statusFailed {
			if !prwire.IsRoboRevCheck(name) {
				return false
			}
			hasRoboRev = true
		}
	}
	if hasRoboRev {
		return true
	}
	name, ok := strings.CutPrefix(strings.TrimSpace(chunk.Banner), "CI check ")
	if !ok {
		return false
	}
	unquoted, err := strconv.QuotedPrefix(name)
	if err != nil {
		return false
	}
	checkName, err := strconv.Unquote(unquoted)
	return err == nil && prwire.IsRoboRevCheck(checkName)
}

// pauseChunk fails the chunk with reason, cancels its dispatch, posts content to
// the build thread unless the build is quiet, and refreshes the widget banner.
// The chunk failure wake and event come from build reconciliation.
func (f *Flow) pauseChunk(ctx context.Context, chunkID, reason, content, banner string) error {
	bld, chk, failed, err := f.Store.FailChunk(ctx, chunkID, reason, "")
	if err != nil {
		return err
	}
	if !isFailureNotificationEligible(chk, failed, reason) || bld == nil || f.Exec == nil {
		return nil
	}
	if strings.TrimSpace(bld.Agent) != "" {
		ctx = ericlient.WithAgent(ctx, bld.Agent)
	}
	if cErr := f.Exec.CancelChunkDispatch(ctx, chunkID); cErr != nil {
		slog.WarnContext(ctx, "[vanadis-restate] cancel chunk dispatch failed", "chunk_id", chunkID, "error", cErr)
	}
	var msgErr error
	if !bld.Quiet {
		if mErr := f.Exec.DispatchDirectMessage(ctx, strings.TrimSpace(bld.ThreadID), content); mErr != nil {
			slog.WarnContext(ctx, "[vanadis-restate] direct alert message warning", "error", mErr)
			msgErr = mErr
		}
	}
	f.syncBuildWidget(ctx, bld.ID, banner)
	return msgErr
}

// HandleConflictEvent marks the chunk conflicted and dispatches a
// conflict-remediation turn unless the head is superseded.
func (f *Flow) HandleConflictEvent(ctx context.Context, buildID, chunkID string, ev prwire.PRLifecycleEvent) error {
	if f.Store == nil {
		return nil
	}
	bld, chunk, err := f.LookupBuildChunk(ctx, buildID, chunkID)
	if err != nil {
		return err
	}
	if strings.TrimSpace(chunk.MergeSHA) != "" {
		return ErrPRTransitionSkipped
	}
	switch strings.TrimSpace(chunk.Status) {
	case statusMerged, statusSynced, statusDeploying, statusDeployed, statusDeployFailed, statusCompleted, statusCancelled:
		return ErrPRTransitionSkipped
	}
	if head := strings.TrimSpace(ev.HeadSHA); head != "" && chunk.HeadSHA != "" && !strings.EqualFold(chunk.HeadSHA, head) {
		return ErrPRTransitionSkipped
	}
	if err = f.Store.UpdateChunkBannerAndStatus(ctx, chunkID, statusConflict, "Merge conflict detected"); err != nil {
		return err
	}
	if f.Exec == nil {
		return nil
	}
	dispatchID := executor.ConflictRemediationDispatchID(chunkID, ev.HeadSHA)
	// eri dedupes by dispatch ID, so only skip when HeadSHA is empty and the ID is not head-scoped.
	err = f.DispatchChunkRemediationForChunk(ctx, bld, chunk, dispatchID, executor.FormatConflictPrompt(ev), strings.TrimSpace(ev.HeadSHA) == "")
	if errors.Is(err, eriwire.ErrDispatchActive) {
		f.syncBuildWidget(ctx, buildID, "Merge conflict detected — remediation in progress")
		return nil
	}
	if err == nil {
		f.syncBuildWidget(ctx, buildID, "Merge conflict detected — remediation in progress")
	}
	return err
}

// syncBuildWidget refreshes the build card after a recoverable failure so
// it does not go static while remediation runs. Best-effort: failures only log.
func (f *Flow) syncBuildWidget(ctx context.Context, buildID, notice string) {
	if f == nil || f.Exec == nil || f.Store == nil {
		return
	}
	bld, chunks, err := f.Store.GetBuild(ctx, buildID)
	if err != nil || bld == nil {
		slog.WarnContext(ctx, "[vanadis-restate] widget sync build read warning", "error", err)
		return
	}
	if _, sErr := f.Exec.SyncBuildWidget(ctx, f.Store, *bld, chunks, notice); sErr != nil {
		slog.WarnContext(ctx, "[vanadis-restate] sync build widget warning", "error", sErr)
	}
}

func validateChunkRemediationEligibility(chunk model.VanadisChunk, headSHA string) error {
	if strings.TrimSpace(chunk.MergeSHA) != "" {
		return ErrPRTransitionSkipped
	}
	switch strings.TrimSpace(chunk.Status) {
	case statusMerged, statusSynced, statusDeploying, statusDeployed, statusDeployFailed, statusCompleted, statusFailed, statusCancelled:
		return ErrPRTransitionSkipped
	}
	if head := strings.TrimSpace(headSHA); head != "" && chunk.HeadSHA != "" && !strings.EqualFold(chunk.HeadSHA, head) {
		return ErrPRTransitionSkipped
	}
	return nil
}

func (f *Flow) applyCoalescedCIFailureState(ctx context.Context, chunkID, cleanHead string, ev *prwire.PRLifecycleEvent, res *executor.CIFailureResolution, banner *string) error {
	if f.Store != nil {
		for _, chkName := range res.FailedChecks {
			if executor.IsWorkflowRunFailure(ev.CheckURL, ev.Details) || !strings.EqualFold(chkName, ev.CheckName) {
				if rErr := f.Store.RecordPRCheckStatus(ctx, chunkID, cleanHead, chkName, "failed"); rErr != nil {
					return rErr
				}
			}
		}
	}

	if res.CheckName != "" && res.CheckName != ev.CheckName {
		ev.CheckName = res.CheckName
		*banner = fmt.Sprintf("CI check %q failed", ev.CheckName)
		if f.Store != nil {
			if uErr := f.Store.UpdateChunkBannerAndStatus(ctx, chunkID, statusCIFailed, *banner); uErr != nil {
				return uErr
			}
		}
	}

	ev.Details = res.Details
	return nil
}

const steeredCheckKeyPrefix = "_steered:"

func dispatchedCheckKeysForHead(chunk model.VanadisChunk, cleanHead string) map[string]struct{} {
	if cleanHead != "" && chunk.HeadSHA != "" && !strings.EqualFold(strings.TrimSpace(chunk.HeadSHA), cleanHead) {
		return nil
	}
	steered := make(map[string]struct{}, len(chunk.SteeredChecks))
	for _, key := range chunk.SteeredChecks {
		if trimmed := strings.TrimSpace(key); trimmed != "" {
			steered[trimmed] = struct{}{}
		}
	}
	if len(steered) > 0 {
		return steered
	}
	// Fallback for legacy/in-flight chunks that recorded failed checks before
	// post-dispatch _steered:<key> tracking existed.
	failed := make(map[string]struct{})
	for name, state := range chunk.CIChecks {
		trimmed := strings.TrimSpace(name)
		if trimmed == "" || strings.HasPrefix(trimmed, "_") {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(state), "failed") {
			continue
		}
		if key := prwire.CanonicalFailedCheckKey(trimmed); key != "" {
			failed[key] = struct{}{}
		}
	}
	return failed
}

func (f *Flow) recordDispatchedCheckKeys(ctx context.Context, chunkID, cleanHead string, checkNames []string) {
	if f.Store == nil {
		return
	}
	seen := make(map[string]struct{}, len(checkNames))
	for _, chkName := range checkNames {
		key := prwire.CanonicalFailedCheckKey(chkName)
		if key == "" {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		if err := f.Store.RecordPRCheckStatus(ctx, chunkID, cleanHead, steeredCheckKeyPrefix+key, "sent"); err != nil {
			slog.WarnContext(ctx, "[vanadis-restate] record steered check key warning", "chunk_id", chunkID, "check", key, "error", err)
		}
	}
}

func newFailedCheckNames(res executor.CIFailureResolution, ev prwire.PRLifecycleEvent, priorFailed map[string]struct{}) []string {
	candidates := res.FailedChecks
	if len(candidates) == 0 && !executor.IsWorkflowRunFailure(ev.CheckURL, ev.Details) {
		if name := strings.TrimSpace(ev.CheckName); name != "" {
			candidates = []string{name}
		}
	}
	var added []string
	seen := make(map[string]struct{}, len(candidates))
	for _, chkName := range candidates {
		trimmed := strings.TrimSpace(chkName)
		key := prwire.CanonicalFailedCheckKey(trimmed)
		if key == "" {
			continue
		}
		if _, existed := priorFailed[key]; existed {
			continue
		}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		added = append(added, trimmed)
	}
	return added
}

func (f *Flow) handleAdditionalCIFailureAtCap(
	ctx context.Context,
	chunkID, banner string,
	chunk model.VanadisChunk,
	steerEv prwire.PRLifecycleEvent,
) (bool, error) {
	status, sErr := f.Exec.ChunkDispatchStatus(ctx, chunkID)
	if sErr != nil {
		return false, sErr
	}
	if status.Active {
		return false, nil
	}
	failCount := chunk.CIFailCount
	if f.Store != nil && chunk.CIFailCount == executor.MaxCIRemediationAttempts {
		var iErr error
		failCount, iErr = f.Store.IncrementChunkCIFailCount(ctx, chunkID, banner)
		if iErr != nil {
			return true, iErr
		}
	}
	return true, f.HandleCIRemediationCapReached(ctx, chunkID, failCount, steerEv)
}

func (f *Flow) tryDispatchStandaloneCIFailure(
	ctx context.Context,
	buildID, chunkID, cleanHead, banner string,
	bld *model.VanadisBuild,
	chunk model.VanadisChunk,
	steerEv prwire.PRLifecycleEvent,
	details string,
	newChecks []string,
) (bool, error) {
	if chunk.CIFailCount >= executor.MaxCIRemediationAttempts {
		return f.handleAdditionalCIFailureAtCap(ctx, chunkID, banner, chunk, steerEv)
	}
	trackedID := executor.CIRemediationDispatchID(chunkID, steerEv.HeadSHA, chunk.CIFailCount+1)
	trackedPrompt := executor.FormatCIFailurePrompt(steerEv, details, chunkID, trackedID)
	err := f.DispatchChunkRemediationForChunk(ctx, bld, chunk, trackedID, trackedPrompt, true)
	if errors.Is(err, eriwire.ErrDispatchActive) {
		status, sErr := f.Exec.ChunkDispatchStatus(ctx, chunkID)
		if sErr != nil {
			return false, sErr
		}
		if !slices.Contains(status.ItemIDs, trackedID) {
			return false, nil
		}
	} else if err != nil {
		return false, err
	}
	if f.Store != nil {
		if _, iErr := f.Store.IncrementChunkCIFailCount(ctx, chunkID, banner, cleanHead); iErr != nil {
			return true, iErr
		}
	}
	f.recordDispatchedCheckKeys(ctx, chunkID, cleanHead, newChecks)
	f.syncBuildWidget(ctx, buildID, banner+" — remediation in progress")
	return true, nil
}

func (f *Flow) handleAdditionalCIFailureOnRemediatedHead(
	ctx context.Context,
	buildID, chunkID, cleanHead, banner string,
	bld *model.VanadisBuild,
	chunk model.VanadisChunk,
	ev prwire.PRLifecycleEvent,
	res executor.CIFailureResolution,
	priorFailed map[string]struct{},
) error {
	newChecks := newFailedCheckNames(res, ev, priorFailed)
	if len(newChecks) == 0 {
		status, err := f.Exec.ChunkDispatchStatus(ctx, chunkID)
		if err != nil {
			return err
		}
		if status.Active {
			f.syncBuildWidget(ctx, buildID, banner+" — remediation in progress")
			return nil
		}
		if aErr := f.applyCoalescedCIFailureState(ctx, chunkID, cleanHead, &ev, &res, &banner); aErr != nil {
			return aErr
		}
		if handled, dErr := f.tryDispatchStandaloneCIFailure(ctx, buildID, chunkID, cleanHead, banner, bld, chunk, ev, res.Details, res.FailedChecks); dErr != nil || handled {
			return dErr
		}
		f.syncBuildWidget(ctx, buildID, banner+" — remediation in progress")
		return nil
	}
	if aErr := f.applyCoalescedCIFailureState(ctx, chunkID, cleanHead, &ev, &res, &banner); aErr != nil {
		return aErr
	}
	steerCheckName := strings.Join(newChecks, ", ")
	steerEv := ev
	steerEv.CheckName = steerCheckName
	// If no turn is currently active (e.g. the initial turn already ended after a
	// RoboRev override), start a tracked cifail remediation turn so verdictless
	// turn handling stays armed. If a turn is active, eri returns ErrDispatchActive
	// and we steer it without consuming attempt budget.
	if handled, err := f.tryDispatchStandaloneCIFailure(ctx, buildID, chunkID, cleanHead, banner, bld, chunk, steerEv, res.Details, newChecks); err != nil || handled {
		return err
	}
	dispatchID := executor.CIRemediationSteerDispatchID(chunkID, ev.HeadSHA, steerCheckName)
	steerPrompt := executor.FormatAdditionalCIFailurePrompt(steerEv, res.Details, chunkID, dispatchID)
	if err := f.DispatchChunkRemediationForChunk(ctx, bld, chunk, dispatchID, steerPrompt, false); err != nil && !errors.Is(err, eriwire.ErrDispatchActive) {
		return err
	}
	f.recordDispatchedCheckKeys(ctx, chunkID, cleanHead, newChecks)
	f.syncBuildWidget(ctx, buildID, banner+" — remediation in progress")
	return nil
}

func (f *Flow) snapshotPriorFailedChecks(ctx context.Context, buildID, chunkID, cleanHead string) map[string]struct{} {
	if f.Store == nil {
		return nil
	}
	_, preChunk, err := f.LookupBuildChunk(ctx, buildID, chunkID)
	if err != nil {
		return nil
	}
	return dispatchedCheckKeysForHead(preChunk, cleanHead)
}

func (f *Flow) dispatchInitialCIRemediation(
	ctx context.Context,
	buildID, chunkID, cleanHead, banner string,
	bld *model.VanadisBuild,
	chunk model.VanadisChunk,
	ev prwire.PRLifecycleEvent,
	res executor.CIFailureResolution,
) error {
	if aErr := f.applyCoalescedCIFailureState(ctx, chunkID, cleanHead, &ev, &res, &banner); aErr != nil {
		return aErr
	}
	if chunk.CIFailCount >= executor.MaxCIRemediationAttempts {
		return f.handleCIFailureAtCap(ctx, buildID, chunkID, banner, cleanHead, chunk, ev)
	}
	dispatchID := executor.CIRemediationDispatchID(chunkID, ev.HeadSHA, chunk.CIFailCount+1)
	ciPrompt := executor.FormatCIFailurePrompt(ev, res.Details, chunkID, dispatchID)
	if err := f.DispatchChunkRemediationForChunk(ctx, bld, chunk, dispatchID, ciPrompt, cleanHead == ""); err != nil {
		if errors.Is(err, eriwire.ErrDispatchActive) {
			f.syncBuildWidget(ctx, buildID, banner+" — remediation in progress")
			return nil
		}
		return err
	}
	if f.Store != nil {
		if _, err := f.Store.IncrementChunkCIFailCount(ctx, chunkID, banner, cleanHead); err != nil {
			return err
		}
	}
	initialChecks := res.FailedChecks
	if len(initialChecks) == 0 && !executor.IsWorkflowRunFailure(ev.CheckURL, ev.Details) && strings.TrimSpace(ev.CheckName) != "" {
		initialChecks = []string{ev.CheckName}
	}
	f.recordDispatchedCheckKeys(ctx, chunkID, cleanHead, initialChecks)
	f.syncBuildWidget(ctx, buildID, banner+" — remediation in progress")
	return nil
}

// HandleCIFailureEvent records a CI failure and orchestrates remediation,
// starting immediately on the first failing check and steering the active turn
// when another distinct check fails on the same head SHA.
func (f *Flow) HandleCIFailureEvent(ctx context.Context, buildID, chunkID, event string, ev prwire.PRLifecycleEvent) error {
	if executor.IsGateAggregatorCheck(ev.CheckName) {
		return nil
	}
	cleanHead := strings.TrimSpace(ev.HeadSHA)
	priorFailed := f.snapshotPriorFailedChecks(ctx, buildID, chunkID, cleanHead)
	if !executor.IsWorkflowRunFailure(ev.CheckURL, ev.Details) {
		if err := f.HandlePRCheckEvent(ctx, chunkID, event, ev); err != nil {
			return f.handleSkippedCheckTransition(ctx, buildID, chunkID, ev, err)
		}
	}
	banner := fmt.Sprintf("CI check %q failed", ev.CheckName)
	if f.Store != nil {
		if err := f.Store.UpdateChunkBannerAndStatus(ctx, chunkID, statusCIFailed, banner); err != nil {
			return f.handleSkippedCheckTransition(ctx, buildID, chunkID, ev, err)
		}
	}
	if f.Exec == nil {
		return nil
	}
	bld, chunk, err := f.LookupBuildChunk(ctx, buildID, chunkID)
	if err != nil {
		return err
	}
	if vErr := validateChunkRemediationEligibility(chunk, ev.HeadSHA); vErr != nil {
		return vErr
	}
	alreadyRemediatingHead := cleanHead != "" && strings.EqualFold(strings.TrimSpace(chunk.RemediatedSHA), cleanHead)
	if !alreadyRemediatingHead && executor.ExtractActionsRunID(ev.CheckURL) == 0 && chunk.CIFailCount >= executor.MaxCIRemediationAttempts {
		return f.handleCIFailureAtCap(ctx, buildID, chunkID, banner, cleanHead, chunk, ev)
	}

	res, err := f.Exec.ResolveCIFailureChecked(ctx, ev.Repo, ev.PRNumber, ev.CheckName, ev.HeadSHA, ev.CheckURL, ev.Details)
	if err != nil {
		return err
	}
	if alreadyRemediatingHead {
		return f.handleAdditionalCIFailureOnRemediatedHead(ctx, buildID, chunkID, cleanHead, banner, bld, chunk, ev, res, priorFailed)
	}
	return f.dispatchInitialCIRemediation(ctx, buildID, chunkID, cleanHead, banner, bld, chunk, ev, res)
}

// HandleClosedPREvent fails the chunk when its PR closes without merging.
func (f *Flow) HandleClosedPREvent(ctx context.Context, chunkID string, ev prwire.PRLifecycleEvent) error {
	if ev.Status == "merged" || f.Store == nil {
		return nil
	}
	bld, chk, failed, fErr := f.Store.FailChunk(ctx, chunkID, "pr_closed_unmerged", "")
	if fErr != nil {
		return fErr
	}
	if isFailureNotificationEligible(chk, failed, "pr_closed_unmerged") && bld != nil && f.Exec != nil {
		if err := f.NotifyChunkFailure(ctx, *bld, chunkID, "pr_closed_unmerged"); err != nil {
			return err
		}
	}
	return nil
}

// HandleDeployFailureEvent marks the chunk deploy-failed and wakes the thread.
func (f *Flow) HandleDeployFailureEvent(ctx context.Context, buildID, chunkID string, ev prwire.PRLifecycleEvent) error {
	banner := executor.FormatDeployFailureBanner(ev)
	if f.Store != nil {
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

func (f *Flow) ensureOpenedPRBuildContext(ctx context.Context, buildID, chunkID string, prNumber int) {
	bld, chunks, err := f.Store.GetBuild(ctx, buildID)
	if err != nil || bld == nil {
		return
	}
	idx := FindChunkIndex(chunks, chunkID)
	if idx < 0 {
		return
	}
	if aErr := f.Exec.EnsurePRBuildContext(ctx, *bld, chunks, chunks[idx], prNumber); aErr != nil {
		slog.WarnContext(ctx, "[vanadis-restate] ensure pr build context warning", "error", aErr)
	}
}

// HandlePREventType routes one PR lifecycle event to its transition.
func (f *Flow) HandlePREventType(ctx context.Context, buildID, chunkID, event string, ev prwire.PRLifecycleEvent) error {
	if ericlient.AgentFromContext(ctx) == "" && f.Store != nil {
		if bld, _, err := f.Store.GetBuild(ctx, buildID); err == nil && bld != nil && strings.TrimSpace(bld.Agent) != "" {
			ctx = ericlient.WithAgent(ctx, bld.Agent)
		}
	}
	switch event {
	case prEventOpened, "synchronize":
		if err := f.RecordPRHeadRevision(ctx, chunkID, ev); err != nil {
			return err
		}
		if f.Exec != nil && f.Store != nil {
			f.ensureOpenedPRBuildContext(ctx, buildID, chunkID, ev.PRNumber)
		}
		return nil
	case "check_updated":
		return f.HandlePRCheckEvent(ctx, chunkID, event, ev)
	case "check_failed", "ci_failed":
		return f.HandleCIFailureEvent(ctx, buildID, chunkID, event, ev)
	case "conflict":
		return f.HandleConflictEvent(ctx, buildID, chunkID, ev)
	case "merged":
		return f.handleMergedPREvent(ctx, buildID, chunkID, ev)
	case "closed", "closed_unmerged":
		return f.HandleClosedPREvent(ctx, chunkID, ev)
	case "deploy_failed", "sync_failed":
		return f.HandleDeployFailureEvent(ctx, buildID, chunkID, ev)
	}
	return nil
}

func (f *Flow) handleMergedPREvent(ctx context.Context, buildID, chunkID string, ev prwire.PRLifecycleEvent) error {
	if f.Store != nil {
		if err := f.Store.UpdatePRLifecycleStatus(ctx, chunkID, statusMerged); err != nil {
			return err
		}
	}
	if err := f.RecordPRMergeRevision(ctx, chunkID, ev.HeadSHA, ev.MergeSHA); err != nil {
		return err
	}
	if f.Exec == nil {
		return nil
	}
	if !f.isActionChunk(ctx, buildID, chunkID) {
		if cErr := f.Exec.CancelChunkDispatch(ctx, chunkID); cErr != nil {
			slog.WarnContext(ctx, "[vanadis-restate] cancel chunk dispatch failed", "chunk_id", chunkID, "error", cErr)
		}
	}
	if pErr := f.Exec.PublishExternalEvent(ctx, "vanadis_chunk", statusMerged, []string{chunkID}, ""); pErr != nil {
		slog.WarnContext(ctx, "[vanadis-restate] publish event warning", "error", pErr)
	}
	return nil
}

func (f *Flow) isActionChunk(ctx context.Context, buildID, chunkID string) bool {
	if f == nil || f.Store == nil {
		return false
	}
	_, chunk, err := f.LookupBuildChunk(ctx, buildID, chunkID)
	return err == nil && chunk.Mode == chunkModeAction
}

// LocateOrAttachPRChunk resolves the event to its chunk, attaching an
// unattached chunk when the branch or thread match is unambiguous.
func (f *Flow) LocateOrAttachPRChunk(ctx context.Context, buildID string, ev prwire.PRLifecycleEvent) (string, error) {
	if f == nil || f.Store == nil {
		return "", nil
	}
	if chunkID := f.locateBuildOwnedPRChunk(ctx, buildID, ev); chunkID != "" {
		return chunkID, nil
	}
	lookup, err := f.Store.GetChunkByPR(ctx, ev.Repo, ev.PRNumber)
	if err != nil {
		return "", err
	}
	if lookup != nil && lookup.Matched {
		// A PR chunk owned by another build is that build's runner's work:
		// never act on it from this build's object.
		if owner := strings.TrimSpace(lookup.BuildID); owner != "" && owner != strings.TrimSpace(buildID) {
			return "", nil
		}
		return lookup.ChunkID, nil
	}
	return f.ResolveOrAttachPRChunk(ctx, buildID, ev)
}

func (f *Flow) locateBuildOwnedPRChunk(ctx context.Context, buildID string, ev prwire.PRLifecycleEvent) string {
	trimmedBuildID := strings.TrimSpace(buildID)
	if trimmedBuildID == "" || ev.PRNumber <= 0 {
		return ""
	}
	_, chunks, err := f.Store.GetBuild(ctx, trimmedBuildID)
	if err != nil {
		return ""
	}
	owner := ""
	if f.Exec != nil {
		owner = f.Exec.GitHubOwner()
	} else if parts := strings.Split(buildplan.TrimRepo(ev.Repo), "/"); len(parts) == 2 && parts[0] != "" {
		owner = parts[0]
	}
	candidates := store.RepoMatchCandidates(owner, ev.Repo)
	for _, c := range chunks {
		if c.Status != statusCancelled && c.PRNumber == ev.PRNumber && chunkRepoMatches(owner, c.Repo, ev.Repo, candidates) {
			return c.ID
		}
	}
	return ""
}

func chunkRepoMatches(owner, chunkRepo, eventRepo string, candidates []string) bool {
	if chunkRepo == eventRepo {
		return true
	}
	if len(candidates) > 0 {
		trimmed := buildplan.TrimRepo(chunkRepo)
		if slices.Contains(candidates, trimmed) || slices.Contains(candidates, chunkRepo) {
			return true
		}
	}
	return slices.Contains(store.RepoMatchCandidates(owner, chunkRepo), buildplan.TrimRepo(eventRepo))
}

func isEligibleBranchChunk(owner string, build *model.VanadisBuild, c *model.VanadisChunk, ev prwire.PRLifecycleEvent) bool {
	req := store.AttachChunkPRRequest{Repo: strings.TrimSpace(ev.Repo), PRNumber: ev.PRNumber}
	if c.Mode == chunkModeAction {
		return (c.Status == statusRunning || c.Status == statusDeployFailed) && (c.Repo == "" || store.AttachmentMatches(owner, *c, *build, req))
	}
	if (c.Mode != "" && c.Mode != "pr") || c.StartedAt.IsZero() {
		return false
	}
	if c.Status != statusRunning && c.Status != statusCoding && c.Status != statusDeployFailed && (c.Status != statusFailed || c.CIFailCount != 0) {
		return false
	}
	return store.AttachmentMatches(owner, *c, *build, req)
}

func isEligibleThreadChunk(owner string, build *model.VanadisBuild, c *model.VanadisChunk, ev prwire.PRLifecycleEvent) bool {
	if (c.Mode != "" && c.Mode != "pr") || c.StartedAt.IsZero() {
		return false
	}
	if c.Status != statusRunning && c.Status != statusCoding && c.Status != statusDeployFailed {
		return false
	}
	return store.AttachmentMatches(owner, *c, *build, store.AttachChunkPRRequest{Repo: strings.TrimSpace(ev.Repo), PRNumber: ev.PRNumber})
}

// IsEligibleUnattachedChunk reports whether a chunk may adopt an unattached PR.
func IsEligibleUnattachedChunk(owner string, build *model.VanadisBuild, c *model.VanadisChunk, ev prwire.PRLifecycleEvent) bool {
	if build == nil || c == nil {
		return false
	}
	if c.PRNumber != 0 && (c.Status != statusDeployFailed || ev.PRNumber <= 0 || ev.PRNumber == c.PRNumber) {
		return false
	}
	if buildThread := model.NormalizeDiscordThreadID(build.ThreadID); buildThread != "" && strings.TrimSpace(ev.TargetID) != "" && model.NormalizeDiscordThreadID(ev.TargetID) != buildThread {
		return false
	}
	branchChunkID := model.ExtractChunkIDFromBranch(ev.Repo, ev.Branch)
	if branchChunkID != "" && branchChunkID == c.ID {
		return isEligibleBranchChunk(owner, build, c, ev)
	}
	return isEligibleThreadChunk(owner, build, c, ev)
}

// SyncAttachedPRWidget refreshes the build widget after a PR attachment.
func (f *Flow) SyncAttachedPRWidget(ctx context.Context, buildID string) {
	if f.Exec == nil {
		return
	}
	refreshedBuild, refreshedChunks, rErr := f.Store.GetBuild(ctx, buildID)
	if rErr == nil && refreshedBuild != nil {
		if _, sErr := f.Exec.SyncBuildWidget(ctx, f.Store, *refreshedBuild, refreshedChunks, ""); sErr != nil {
			slog.WarnContext(ctx, "[vanadis-restate] sync build widget warning", "error", sErr)
		}
	}
}

// SelectUnattachedTargetChunk picks the single unattached chunk an event may
// attach to: by branch-encoded chunk ID, else by unambiguous thread match.
func SelectUnattachedTargetChunk(owner string, build *model.VanadisBuild, chunks []model.VanadisChunk, ev prwire.PRLifecycleEvent) *model.VanadisChunk {
	if build == nil {
		return nil
	}
	if chunkID := model.ExtractChunkIDFromBranch(ev.Repo, ev.Branch); chunkID != "" {
		for i := range chunks {
			if chunks[i].ID == chunkID && chunks[i].BuildID == build.ID {
				if IsEligibleUnattachedChunk(owner, build, &chunks[i], ev) {
					return &chunks[i]
				}
				return nil
			}
		}
		return nil
	}
	evThread := model.NormalizeDiscordThreadID(ev.TargetID)
	buildThread := model.NormalizeDiscordThreadID(build.ThreadID)
	if !CanFallbackThreadRepoLookup(ev) || evThread == "" || buildThread == "" || evThread != buildThread {
		return nil
	}
	var matched *model.VanadisChunk
	for i := range chunks {
		if chunks[i].BuildID == build.ID && IsEligibleUnattachedChunk(owner, build, &chunks[i], ev) {
			if matched != nil {
				return nil
			}
			matched = &chunks[i]
		}
	}
	return matched
}

// ResolveOrAttachPRChunk attaches an unattached chunk for the event PR.
func (f *Flow) ResolveOrAttachPRChunk(ctx context.Context, buildID string, ev prwire.PRLifecycleEvent) (string, error) {
	if f.Exec == nil || (model.ExtractChunkIDFromBranch(ev.Repo, ev.Branch) == "" && !CanFallbackThreadRepoLookup(ev)) {
		return "", nil
	}

	build, chunks, gErr := f.Store.GetBuild(ctx, buildID)
	if gErr != nil {
		if errors.Is(gErr, store.ErrBuildNotFound) {
			return "", nil
		}
		return "", gErr
	}

	targetChunk := SelectUnattachedTargetChunk(f.Exec.GitHubOwner(), build, chunks, ev)
	if targetChunk == nil {
		return "", nil
	}
	if vErr := f.Exec.ValidateChunkPRAttachment(ctx, *build, *targetChunk, ev); vErr != nil {
		if errors.Is(vErr, ErrPRTransitionSkipped) {
			return "", nil
		}
		return "", vErr
	}

	_, attachedChunkID, _, aErr := f.Store.AttachChunkPR(ctx, store.AttachChunkPRRequest{
		ChunkID:  targetChunk.ID,
		PRNumber: ev.PRNumber,
		Repo:     strings.TrimSpace(ev.Repo),
		Branch:   ev.Branch,
		Title:    ev.Title,
		TargetID: ev.TargetID,
		Quiet:    ev.Quiet,
	})
	if aErr != nil {
		if errors.Is(aErr, store.ErrBuildConflict) || errors.Is(aErr, store.ErrChunkNotFound) {
			return "", nil
		}
		return "", aErr
	}

	if !strings.EqualFold(strings.TrimSpace(ev.Event), prEventOpened) && !strings.EqualFold(strings.TrimSpace(ev.Event), "synchronize") {
		if eErr := f.Exec.EnsurePRBuildContext(ctx, *build, chunks, *targetChunk, ev.PRNumber); eErr != nil {
			slog.WarnContext(ctx, "[vanadis-restate] ensure pr build context warning", "error", eErr)
		}
	}

	f.SyncAttachedPRWidget(ctx, buildID)
	return attachedChunkID, nil
}

// TryAttachOpenPRForChunk searches open PRs for a branch matching chunk.ID, attaches it to the chunk,
// and ensures auto-merge and build context.
func (f *Flow) TryAttachOpenPRForChunk(ctx context.Context, build *model.VanadisBuild, chunks []model.VanadisChunk, chunk model.VanadisChunk) (bool, error) {
	if f == nil || f.Exec == nil || f.Store == nil || build == nil {
		return false, nil
	}
	prs, err := f.Exec.ListOpenPullRequests(ctx, chunk.Repo)
	if err != nil {
		return false, err
	}
	for _, pr := range prs {
		headRef := strings.TrimPrefix(strings.TrimSpace(pr.Head.Ref), "refs/heads/")
		if model.ExtractChunkIDFromBranch(chunk.Repo, headRef) != chunk.ID {
			continue
		}
		ev := prwire.PRLifecycleEvent{
			Event:    prEventOpened,
			Repo:     strings.TrimSpace(chunk.Repo),
			PRNumber: pr.Number,
			Branch:   pr.Head.Ref,
			HeadSHA:  pr.Head.SHA,
			Title:    pr.Title,
			TargetID: build.ThreadID,
			Quiet:    build.Quiet,
		}
		if vErr := f.Exec.ValidateChunkPRAttachment(ctx, *build, chunk, ev); vErr != nil {
			if errors.Is(vErr, store.ErrPRTransitionSkipped) {
				continue
			}
			return false, vErr
		}
		_, _, _, aErr := f.Store.AttachChunkPR(ctx, store.AttachChunkPRRequest{
			ChunkID:  chunk.ID,
			PRNumber: pr.Number,
			Repo:     strings.TrimSpace(chunk.Repo),
			Branch:   pr.Head.Ref,
			Title:    pr.Title,
			TargetID: build.ThreadID,
			Quiet:    build.Quiet,
		})
		if aErr != nil {
			if errors.Is(aErr, store.ErrBuildConflict) || errors.Is(aErr, store.ErrChunkNotFound) {
				return false, nil
			}
			return false, aErr
		}
		if eErr := f.Exec.EnsurePRBuildContext(ctx, *build, chunks, chunk, pr.Number); eErr != nil {
			slog.WarnContext(ctx, "[vanadis-restate] ensure pr build context warning", "error", eErr)
		}
		f.SyncAttachedPRWidget(ctx, build.ID)
		return true, nil
	}
	return false, nil
}

// NoPRAction is the recovery decision for a PR chunk turn that ended dirty.
type NoPRAction string

const (
	// NoPRActionNone takes no recovery action for the completed turn.
	NoPRActionNone NoPRAction = "none"
	// NoPRActionResume dispatches the single automatic resume turn.
	NoPRActionResume NoPRAction = "resume"
	// NoPRActionFail fails the chunk after the resume turn also ended dirty.
	NoPRActionFail NoPRAction = "fail"
	// NoPRActionFailAction fails an action chunk whose last automatic resume
	// also ended without a complete_chunk verdict.
	NoPRActionFailAction NoPRAction = "fail_action"
)

// ActionResumeFailureReason is the failure reason recorded when an action
// chunk exhausts its automatic resumes without a complete_chunk verdict.
var ActionResumeFailureReason = fmt.Sprintf("RESUMABLE: action turn ended without complete_chunk after %d automatic resumes", store.MaxActionResumes)

// actionRepairPRStatuses are the wakeable post-PR and failure stages where an
// action chunk with an attached repair PR should resume if its turn ends
// without complete_chunk. Active pre-deploy waiting states (pr_opened, merged,
// synced, deploying) are excluded so auto-resume is deferred until CI/deploy
// fails or deployment completes.
var actionRepairPRStatuses = map[string]bool{
	statusCIFailed: true, statusConflict: true, statusDeployed: true, statusDeployFailed: true,
}

// NoPRFailureReason is the failure reason recorded when a PR chunk turn ends
// without opening a PR even after the automatic resume.
const NoPRFailureReason = "chunk turn ended without opening a PR (after one automatic resume)"

// NoPRResumeDispatchID identifies the single automatic resume turn for chunk's
// current retry generation. Generation 0 keeps the legacy ID so in-flight
// turns continue to match.
func NoPRResumeDispatchID(chunk model.VanadisChunk) string {
	cleanID := strings.TrimSpace(chunk.ID)
	if chunk.StallNudges > 0 {
		return fmt.Sprintf("vanadis-%s-turn-%d-nopr-resume-1", cleanID, chunk.StallNudges)
	}
	return fmt.Sprintf("vanadis-%s-nopr-resume-1", cleanID)
}

// NoPRTurnAction decides how to react when a PR chunk's turn completes. The
// submit script attaches PRs synchronously, so a completed launch or resume
// turn on a still-running chunk without a PR means the turn ended without one.
//
// Action chunks complete only through a complete_chunk verdict, so a turn of
// the current generation that ends without one resumes the chunk until
// maxActionResumes is spent, then fails it as resumable.
func NoPRTurnAction(chunk model.VanadisChunk, buildStatus, dispatchID string) NoPRAction {
	if chunk.Mode == chunkModeAction {
		return actionTurnAction(chunk, buildStatus, dispatchID)
	}
	if chunk.PRNumber != 0 || (buildStatus != statusRunning && buildStatus != statusFailed) {
		return NoPRActionNone
	}
	if chunk.Status != statusRunning && chunk.Status != statusCoding {
		return NoPRActionNone
	}
	switch dispatchID {
	case model.ActionDispatchID(chunk):
		return NoPRActionResume
	case NoPRResumeDispatchID(chunk):
		return NoPRActionFail
	}
	return NoPRActionNone
}

func actionTurnAction(chunk model.VanadisChunk, buildStatus, dispatchID string) NoPRAction {
	if buildStatus != statusRunning && buildStatus != statusFailed {
		return NoPRActionNone
	}
	if chunk.Status != statusRunning && (chunk.PRNumber == 0 || !actionRepairPRStatuses[chunk.Status]) {
		return NoPRActionNone
	}
	k, ok := store.ActionResumeIndex(chunk, dispatchID)
	switch {
	case !ok:
		return NoPRActionNone
	case k < store.MaxActionResumes:
		return NoPRActionResume
	default:
		return NoPRActionFailAction
	}
}

// NextActionResume returns the resume ordinal that follows a verdictless turn
// of the chunk's current generation, or false for any other dispatch ID.
func NextActionResume(chunk model.VanadisChunk, dispatchID string) (int, bool) {
	k, ok := store.ActionResumeIndex(chunk, dispatchID)
	if !ok || k >= store.MaxActionResumes {
		return 0, false
	}
	return k + 1, true
}

// FindChunkIndex returns the index of a chunk ID, or -1 when absent.
func FindChunkIndex(chunks []model.VanadisChunk, chunkID string) int {
	for i := range chunks {
		if chunks[i].ID == chunkID {
			return i
		}
	}
	return -1
}

// ResumeActionChunk dispatches automatic resume k for an action chunk whose
// previous turn ended without a complete_chunk verdict.
func (f *Flow) ResumeActionChunk(ctx context.Context, bld *model.VanadisBuild, chunks []model.VanadisChunk, idx, k int) error {
	chunk := chunks[idx]
	chunkPrompt, err := f.Exec.FormatChunkPrompt(*bld, chunks, idx)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "format chunk prompt")
	}
	// eri dedupes by dispatch ID, so never skip: a dropped resume would stall the chunk.
	if err := f.DispatchChunkRemediationForChunk(ctx, bld, chunk, store.ActionResumeDispatchID(chunk, k), executor.FormatActionResumePrompt(chunk, chunkPrompt, k, store.MaxActionResumes), false); err != nil {
		return err
	}
	banner := fmt.Sprintf("Chunk %d turn ended without complete_chunk — automatic resume %d/%d dispatched", chunk.ChunkIndex+1, k, store.MaxActionResumes)
	if _, sErr := f.Exec.SyncBuildWidget(ctx, f.Store, *bld, chunks, banner); sErr != nil {
		slog.WarnContext(ctx, "[vanadis-restate] sync build widget warning", "error", sErr)
	}
	return nil
}

// ResumeNoPRChunk dispatches the single automatic resume turn for a chunk
// whose launch turn ended without opening a PR.
func (f *Flow) ResumeNoPRChunk(ctx context.Context, bld *model.VanadisBuild, chunks []model.VanadisChunk, idx int) error {
	chunk := chunks[idx]
	chunkPrompt, err := f.Exec.FormatChunkPrompt(*bld, chunks, idx)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "format chunk prompt")
	}
	// eri dedupes by dispatch ID, so never skip: a dropped resume would stall the chunk.
	if err := f.DispatchChunkRemediationForChunk(ctx, bld, chunk, NoPRResumeDispatchID(chunk), executor.FormatNoPRResumePrompt(chunk, chunkPrompt), false); err != nil {
		return err
	}
	banner := fmt.Sprintf("Chunk %d turn ended without a PR — automatic resume dispatched", chunk.ChunkIndex+1)
	if _, sErr := f.Exec.SyncBuildWidget(ctx, f.Store, *bld, chunks, banner); sErr != nil {
		slog.WarnContext(ctx, "[vanadis-restate] sync build widget warning", "error", sErr)
	}
	return nil
}
