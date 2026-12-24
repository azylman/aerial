package prstate

import (
	"log/slog"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	restate "github.com/restatedev/sdk-go"

	"github.com/azylman/aerial/pkg/prwire"
)

const (
	// AutoMergeStallCheckDelay is the debounce window before PRObject
	// inspects GitHub for a check-gated merge after a qualifying PR, check,
	// or approval event.
	AutoMergeStallCheckDelay = 20 * time.Second

	autoMergeEmptyCheckGraceDelay      = 60 * time.Second
	autoMergeIncompleteRunRecheckDelay = 60 * time.Second
	autoMergeStallUnknownRetryDelay    = 60 * time.Second
	maxAutoMergeIncompleteRunRechecks  = 15
	maxAutoMergeStallUnknownRetries    = 2
	maxAutoMergeStallMergeRetries      = 3
)

var autoMergeStallRemediatedTotal = prometheus.NewCounter(prometheus.CounterOpts{
	Name: "prstate_automerge_stall_remediated_total",
	Help: "Stalled GitHub auto-merge pull requests remediated by PRObject via atomic SHA-fenced merge.",
})

func init() {
	registerCollector(autoMergeStallRemediatedTotal)
}

// AutoMergeStallCheckRequest is the delayed self-send payload for
// HandleAutoMergeStallCheck. Seq debounces bursts of passing checks so only
// the final timer queries GitHub.
type AutoMergeStallCheckRequest struct {
	Repo                string `json:"repo"`
	PRNumber            int    `json:"pr_number"`
	HeadSHA             string `json:"head_sha"`
	ReopenEpoch         uint64 `json:"reopen_epoch"`
	Seq                 uint64 `json:"seq"`
	Attempt             int    `json:"attempt"`
	IncompleteRunChecks int    `json:"incomplete_run_checks,omitempty"`
	EmptyCheckGraceDone bool   `json:"empty_check_grace_done,omitempty"`
}

// scheduleAutoMergeStallCheck increments the debounce sequence, persists st,
// and schedules a delayed HandleAutoMergeStallCheck self-send on an open PR
// with a usable head SHA.
func (s *PRObjectService) scheduleAutoMergeStallCheck(ctx restate.ObjectContext, st *PRState) {
	if s.github == nil || st == nil || st.Terminal.Absorbing() || usableHeadSHA(st.HeadSHA) == "" {
		return
	}
	st.AutoMergeStallCheckSeq++
	restate.Set(ctx, s.stateKey, st)
	restate.ObjectSend(ctx, prwire.PRObjectServiceName, prwire.PRObjectKey(st.Repo, st.PRNumber), prwire.PRHandlerAutoMergeStallCheck).Send(
		AutoMergeStallCheckRequest{
			Repo:        st.Repo,
			PRNumber:    st.PRNumber,
			HeadSHA:     st.HeadSHA,
			ReopenEpoch: st.ReopenEpoch,
			Seq:         st.AutoMergeStallCheckSeq,
		},
		restate.WithDelay(AutoMergeStallCheckDelay),
	)
}

// HandleApprovalPassed schedules a debounced auto-merge stall check when a
// maintainer approval succeeds on an open PR.
func (s *PRObjectService) HandleApprovalPassed(ctx restate.ObjectContext, ev PREvent) error {
	if strings.TrimSpace(ev.Repo) == "" || ev.PRNumber <= 0 {
		return nil
	}
	st, err := s.loadOrCreatePRState(ctx, ev)
	if err != nil {
		return err
	}
	if st.ApplyEvent(ev) != DispositionApply {
		return nil
	}
	s.scheduleAutoMergeStallCheck(ctx, st)
	return nil
}

// HandleAutoMergeStallCheck evaluates whether an open, non-draft, same-repo
// PR at the checked head is eligible for a SHA-fenced squash merge: trusted
// author, clean mergeable state, and clear head checks (or empty head checks
// after the grace period when no workflow runs exist for the head). Tracked,
// dirty, open PRs at the checked head publish an idempotent conflict fact.
// Superseded sequence numbers, terminal PRs, and moved heads drop cleanly
// without mutating GitHub.
func (s *PRObjectService) HandleAutoMergeStallCheck(ctx restate.ObjectContext, req AutoMergeStallCheckRequest) error {
	if s.github == nil || strings.TrimSpace(req.Repo) == "" || req.PRNumber <= 0 || usableHeadSHA(req.HeadSHA) == "" {
		return nil
	}
	st, err := restate.Get[*PRState](ctx, s.stateKey)
	if err != nil {
		return err
	}
	if !autoMergeStallCheckActive(st, req) {
		return nil
	}
	gh := journaled(ctx, s.github)
	pr, gerr := gh.FetchPRMergeability(ctx, req.Repo, req.PRNumber)
	if gerr != nil {
		if gerr.Retryable() && req.Attempt < maxAutoMergeStallMergeRetries {
			rescheduleAutoMergeStallCheck(ctx, req, autoMergeStallRetryDelay(gerr))
			return nil
		}
		slog.WarnContext(ctx, "[prstate] auto-merge stall fetch failed",
			"pr", prwire.PRObjectKey(req.Repo, req.PRNumber), "head_sha", req.HeadSHA, "attempt", req.Attempt, "error", gerr)
		return nil
	}
	return s.handleStallCheckPR(ctx, st, gh, pr, req)
}

func (s *PRObjectService) handleStallCheckPR(ctx restate.ObjectContext, st *PRState, gh GitHubEffector, pr GitHubPR, req AutoMergeStallCheckRequest) error {
	if !isPROpenAtHead(pr, req.HeadSHA) {
		return nil
	}
	if IsMergeabilityUnknown(pr) {
		if req.Attempt < maxAutoMergeStallUnknownRetries {
			rescheduleAutoMergeStallCheck(ctx, req, autoMergeStallUnknownRetryDelay)
		}
		return nil
	}
	if isPRDirty(pr) {
		return s.publishObservedConflict(ctx, st, pr, req)
	}
	if !isAutoMergeEligiblePR(pr, req.Repo) {
		return nil
	}
	if !s.isTrustedAutoMergeAuthor(ctx, pr, req.Repo, req.PRNumber) {
		return nil
	}
	if !isPRCleanForMerge(pr) {
		return nil
	}
	allowEmptyChecks := strings.EqualFold(strings.TrimSpace(pr.MergeableState), "clean")
	handleStallCheckHeadStatus(ctx, gh, req, allowEmptyChecks)
	return nil
}

func handleStallCheckHeadStatus(ctx restate.ObjectContext, gh GitHubEffector, req AutoMergeStallCheckRequest, allowEmptyChecks bool) {
	var status HeadCheckStatus
	if allowEmptyChecks {
		status = gh.HeadCheckStatus(ctx, req.Repo, req.HeadSHA)
	} else {
		status = gh.UnstableHeadCheckStatus(ctx, req.Repo, req.HeadSHA)
	}
	switch status {
	case HeadCheckClear:
		if workflowRunsAllowMerge(ctx, gh, req, false) {
			executeAutoMergeStallMerge(ctx, gh, req, "squash")
		}
	case HeadCheckEmpty:
		if !allowEmptyChecks {
			return
		}
		if !req.EmptyCheckGraceDone {
			next := req
			next.EmptyCheckGraceDone = true
			restate.ObjectSend(ctx, prwire.PRObjectServiceName, prwire.PRObjectKey(req.Repo, req.PRNumber), prwire.PRHandlerAutoMergeStallCheck).Send(
				next,
				restate.WithDelay(autoMergeEmptyCheckGraceDelay),
			)
			return
		}
		if workflowRunsAllowMerge(ctx, gh, req, true) {
			executeAutoMergeStallMerge(ctx, gh, req, "squash")
		}
	case HeadCheckError:
		if req.Attempt < maxAutoMergeStallMergeRetries {
			rescheduleAutoMergeStallCheck(ctx, req, AutoMergeStallCheckDelay)
		}
	case HeadCheckBlocked:
	}
}

func workflowRunsAllowMerge(ctx restate.ObjectContext, gh GitHubEffector, req AutoMergeStallCheckRequest, requireZeroRuns bool) bool {
	runs, gerr := gh.ListWorkflowRunsBySHA(ctx, req.Repo, req.HeadSHA)
	if gerr != nil {
		if gerr.Retryable() && req.Attempt < maxAutoMergeStallMergeRetries {
			rescheduleAutoMergeStallCheck(ctx, req, autoMergeStallRetryDelay(gerr))
		}
		return false
	}
	if requireZeroRuns {
		return len(runs) == 0
	}
	if hasIncompleteWorkflowRuns(runs) {
		if req.IncompleteRunChecks < maxAutoMergeIncompleteRunRechecks {
			rescheduleIncompleteWorkflowRunCheck(ctx, req)
		}
		return false
	}
	return true
}

func rescheduleIncompleteWorkflowRunCheck(ctx restate.ObjectContext, req AutoMergeStallCheckRequest) {
	next := req
	next.IncompleteRunChecks++
	restate.ObjectSend(ctx, prwire.PRObjectServiceName, prwire.PRObjectKey(req.Repo, req.PRNumber), prwire.PRHandlerAutoMergeStallCheck).Send(
		next,
		restate.WithDelay(autoMergeIncompleteRunRecheckDelay),
	)
}

func hasIncompleteWorkflowRuns(runs []MetadataWorkflowRun) bool {
	for _, run := range runs {
		if !strings.EqualFold(strings.TrimSpace(run.Status), "completed") {
			return true
		}
	}
	return false
}

func (s *PRObjectService) isTrustedAutoMergeAuthor(ctx restate.ObjectContext, pr GitHubPR, repo string, prNumber int) bool {
	if shouldEnablePRAutoMerge(pr, repo, s.trustedBotLogins...) {
		return true
	}
	if s.trustedBotLoginFn == nil {
		return false
	}
	resolved, err := restate.Run(ctx, func(rc restate.RunContext) (string, error) {
		return strings.TrimSpace(s.trustedBotLoginFn(rc)), nil
	}, restate.WithName("resolve-trusted-bot-login"))
	if err != nil {
		slog.WarnContext(ctx, "[prstate] resolve trusted bot login failed", "pr", prwire.PRObjectKey(repo, prNumber), "error", err)
		return false
	}
	if resolved == "" {
		return false
	}
	return shouldEnablePRAutoMerge(pr, repo, resolved)
}

func executeAutoMergeStallMerge(ctx restate.ObjectContext, gh GitHubEffector, req AutoMergeStallCheckRequest, method string) {
	outcome, gerr := gh.MergePR(ctx, req.Repo, req.PRNumber, req.HeadSHA, method)
	if gerr != nil {
		if gerr.Retryable() && req.Attempt < maxAutoMergeStallMergeRetries {
			rescheduleAutoMergeStallCheck(ctx, req, autoMergeStallRetryDelay(gerr))
			return
		}
		slog.WarnContext(ctx, "[prstate] auto-merge stall merge failed",
			"pr", prwire.PRObjectKey(req.Repo, req.PRNumber), "head_sha", req.HeadSHA, "attempt", req.Attempt, "error", gerr)
		return
	}
	switch outcome {
	case MergePRMerged:
		reportAutoMergeStallRemediated(ctx, req, method)
	case MergePRBlocked:
		slog.InfoContext(ctx, "[prstate] auto-merge stall merge blocked",
			"pr", prwire.PRObjectKey(req.Repo, req.PRNumber), "head_sha", req.HeadSHA, "merge_method", method)
	}
}

func autoMergeStallCheckActive(st *PRState, req AutoMergeStallCheckRequest) bool {
	if st == nil || st.Terminal.Absorbing() {
		return false
	}
	return req.ReopenEpoch == st.ReopenEpoch &&
		strings.EqualFold(strings.TrimSpace(req.HeadSHA), strings.TrimSpace(st.HeadSHA)) &&
		req.Seq == st.AutoMergeStallCheckSeq
}

func isPROpenAtHead(pr GitHubPR, headSHA string) bool {
	return strings.EqualFold(strings.TrimSpace(pr.State), stateOpenGitHub) &&
		!pr.Merged &&
		!pr.Draft &&
		strings.EqualFold(strings.TrimSpace(pr.Head.SHA), strings.TrimSpace(headSHA))
}

func isPRCleanForMerge(pr GitHubPR) bool {
	if pr.Mergeable == nil || !*pr.Mergeable {
		return false
	}
	state := strings.TrimSpace(pr.MergeableState)
	return strings.EqualFold(state, "clean") || strings.EqualFold(state, "unstable")
}

func isPRDirty(pr GitHubPR) bool {
	return pr.Mergeable != nil && !*pr.Mergeable && strings.EqualFold(strings.TrimSpace(pr.MergeableState), "dirty")
}

func (s *PRObjectService) publishObservedConflict(ctx restate.ObjectContext, st *PRState, pr GitHubPR, req AutoMergeStallCheckRequest) error {
	if strings.TrimSpace(st.TargetID) == "" {
		return nil
	}
	ev := PREvent{
		Event:       "branch_conflict",
		Repo:        req.Repo,
		PRNumber:    req.PRNumber,
		HeadSHA:     req.HeadSHA,
		Branch:      pr.Head.Ref,
		Title:       pr.Title,
		ReopenEpoch: req.ReopenEpoch,
	}
	dec, err := ResolveConflictDispatchDecision(st, ev)
	if err != nil || !dec.ShouldPublish {
		return err
	}
	if err := s.commitConflictPublished(ctx, st, ev); err != nil {
		return err
	}
	s.runFacts(ctx, st, []prwire.PRLifecycleEvent{prFact(st, FactEventConflict, ev.Branch, ev.HeadSHA, journaledNow(ctx))})
	s.afterCommit(ctx, st)
	return nil
}

func reportAutoMergeStallRemediated(ctx restate.ObjectContext, req AutoMergeStallCheckRequest, method string) {
	_, _ = restate.Run(ctx, func(rc restate.RunContext) (restate.Void, error) {
		autoMergeStallRemediatedTotal.Inc()
		slog.InfoContext(rc, "[prstate] auto-merge stall remediated",
			"pr", prwire.PRObjectKey(req.Repo, req.PRNumber),
			"head_sha", req.HeadSHA,
			"merge_method", method,
		)
		return restate.Void{}, nil
	}, restate.WithName("report-automerge-stall-remediated"))
}

func rescheduleAutoMergeStallCheck(ctx restate.ObjectContext, req AutoMergeStallCheckRequest, delay time.Duration) {
	next := req
	next.Attempt++
	restate.ObjectSend(ctx, prwire.PRObjectServiceName, prwire.PRObjectKey(req.Repo, req.PRNumber), prwire.PRHandlerAutoMergeStallCheck).Send(next, restate.WithDelay(delay))
}

func autoMergeStallRetryDelay(gerr *GitHubError) time.Duration {
	if gerr != nil && gerr.RateLimited && gerr.RetryAfter > 0 {
		return gerr.RetryAfter
	}
	return AutoMergeStallCheckDelay
}
