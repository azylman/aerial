package router

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/githubapi"
	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/services/synapse/internal/config"
	"github.com/azylman/aerial/services/synapse/internal/github"
	"github.com/azylman/aerial/services/synapse/internal/metrics"
	"github.com/azylman/aerial/services/synapse/internal/model"
	"github.com/azylman/aerial/services/synapse/internal/restateclient"
)

// GitHub path: for every webhook job synapse is a Postgres-free edge. It
// verifies (upstream), parses and
// normalizes the payload, renders the stateless facts and collaborator DMs
// each event carries, and sends one-way events to Restate: events with a PR
// number go to PRObject (key repo#pr), SHA-only events go to the RepoObject
// SHA handlers, which resolve the PR from their own durable index. It asks
// Restate for no verdicts and performs no lifecycle effect: PRObject/RepoObject decide, commit, publish facts, wake
// agents, run GitHub/Flux effects and write the registry projection.
//
// Stateless reads stay here: the "(#N)" commit-message parse, the GitHub
// commits-API PR lookup, the mergeability fetch for auto_merge_disabled, the
// RoboRev comment fetch for an empty failure body, and the build-metadata
// GitHub reads (state comes from PRObject.GetBuildLifecycle).
//
// Owner hints: only PR-body bot metadata on opened claims the owner
// (HandleOpened). Every other event carries the body agent or nothing as a
// hint that never overwrites a stored owner, and the target ID only fills a
// missing one.
//
// Main-branch workflow_run handling (image dispatch and promotion, failed
// job reruns, deploy failures) is deploy-path work: processOwnedWorkflowRun
// hands it to processOwnedMainWorkflowRun in restate_owned_deploy.go.

// processRestateOwnedGitHubEvent dispatches one webhook job by event type.
func (s *RouterServer) processRestateOwnedGitHubEvent(ctx context.Context, event, delivery string, body []byte, res *ResolvedGitHubEvent) (*ResolvedGitHubEvent, error) {
	switch event {
	case "ping":
		return s.processGitHubPingEvent(delivery, body, res)
	case ghEventPullRequest:
		return s.processOwnedPullRequest(ctx, delivery, body, res)
	case ghEventPullRequestReview:
		return s.processOwnedPullRequestReview(ctx, delivery, body, res)
	case ghEventCheckRun:
		return s.processOwnedCheckRun(ctx, delivery, body, res)
	case ghEventWorkflowRun:
		return s.processOwnedWorkflowRun(ctx, delivery, body, res)
	case "push":
		return s.processOwnedPush(ctx, body, res)
	default:
		slog.InfoContext(ctx, "[synapse] [github] [unhandled] event", "event", event, "delivery", delivery, "payload_size_bytes", len(body))
		res.ResolutionSource = "unhandled_event"
		return res, nil
	}
}

// ownedFact renders one stateless aerial.pr.> fact for an event. It carries no rollout state: synapse holds no PR state, and
// PRObject pins the PR identity, fills a missing target and renders the
// rollout state from its committed state when it publishes the fact.
func ownedFact(res *ResolvedGitHubEvent, event, status string) prwire.PRLifecycleEvent {
	return prwire.PRLifecycleEvent{
		Event:      event,
		Repo:       res.Repo,
		PRNumber:   res.PRNumber,
		Branch:     res.Branch,
		HeadSHA:    res.HeadSHA,
		MergeSHA:   res.MergeSHA,
		TargetID:   res.TargetID,
		Status:     status,
		Quiet:      isDependabotBranch(res.Branch),
		OccurredAt: time.Now().UTC(),
	}
}

// processOwnedPullRequest normalizes one pull_request webhook into its
// PRObject event and the fact PRObject publishes for it.
func (s *RouterServer) processOwnedPullRequest(ctx context.Context, delivery string, body []byte, res *ResolvedGitHubEvent) (*ResolvedGitHubEvent, error) {
	var p GitHubPullRequestPayload
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "unmarshal pull_request payload")
	}
	populatePullRequestEvent(&p, res)
	slog.InfoContext(ctx, "[synapse] [restate] pull_request", "repo", res.Repo, "pr", res.PRNumber, "action", res.Action, "head_sha", res.HeadSHA, "merge_sha", res.MergeSHA, "delivery", delivery)
	meta := ResolveAerialPRMetadata(res.Repo, res.Branch, p.PullRequest.Body)
	if meta.TargetID == "" && ExtractChunkIDFromBranch(res.Repo, res.Branch) != "" && s.ownsDefault() {
		meta.TargetID = s.systemChannelTarget()
	}
	if s.isForeignBotEvent(meta) || res.PRNumber <= 0 || !s.isPRMetadataTargetAllowed(ctx, res, meta) {
		if err := s.syncPullRequestApproval(ctx, res, p.PullRequest); err != nil {
			return nil, err
		}
		return res, nil
	}
	// Self-registration first (the stored target wins in PRObject): it
	// alone fills the target and the opened/merged title, and an unmerged
	// close registers nothing.
	res.TargetID = ""
	if reg, ok := s.pullRequestSelfRegistration(ctx, res, p); ok {
		if err := s.routeSelfRegistration(ctx, res, reg); err != nil {
			return nil, err
		}
		res.TargetID = reg.TargetID
	}
	ev := prwire.PREvent{
		Repo: res.Repo, PRNumber: res.PRNumber, HeadSHA: res.HeadSHA, Branch: res.Branch,
		Agent: meta.OwningAgent(),
	}
	handler, ok := ownedPullRequestAction(res, p.PullRequest, &ev)
	if !ok {
		if res.Action == "auto_merge_disabled" {
			return res, s.processOwnedAutoMergeDisabled(ctx, res, p.PullRequest, isGitHubBotSender(p.Sender.Type, p.Sender.Login))
		}
		if res.Action == ghActionReopened {
			return res, nil
		}
		return res, s.syncPullRequestApproval(ctx, res, p.PullRequest)
	}
	if err := s.sendOwnedPR(ctx, handler, ev); err != nil {
		return nil, err
	}
	if res.Action == ghActionReadyForReview {
		if err := s.sendOwnedReadyForReviewAutoUpdate(ctx, delivery, res); err != nil {
			return nil, err
		}
	}
	if err := s.syncPullRequestApproval(ctx, res, p.PullRequest); err != nil {
		return nil, err
	}
	return res, nil
}

func ownedPullRequestAction(res *ResolvedGitHubEvent, pr GitHubPullRequest, ev *prwire.PREvent) (string, bool) {
	title := pr.Title
	switch res.Action {
	case ghActionOpened:
		fact := ownedFact(res, ghActionOpened, prOpen)
		fact.Title = title
		ev.Facts = facts(fact)
		return prwire.PRHandlerOpened, true
	case ghActionReopened:
		if strings.TrimSpace(res.HeadSHA) == "" {
			return "", false
		}
		ev.Title = title
		return prwire.PRHandlerReopened, true
	case ghActionReadyForReview:
		ev.Title = title
		return prwire.PRHandlerReadyForReview, true
	case ghActionSynchronize:
		ev.Title = title
		ev.BeforeSHA = res.BeforeSHA
		fact := ownedFact(res, ghActionSynchronize, prOpen)
		fact.Title = title
		fact.Quiet = false
		ev.Facts = facts(fact)
		return prwire.PRHandlerSynchronized, true
	case ghActionClosed:
		if pr.Merged {
			ev.MergeSHA = res.MergeSHA
			ev.Facts = facts(ownedFact(res, prMerged, prMerged))
			return prwire.PRHandlerMerged, true
		}
		ev.Facts = facts(ownedFact(res, prClosedUnmerged, prClosedUnmerged))
		return prwire.PRHandlerClosed, true
	default:
		return "", false
	}
}

func (s *RouterServer) processOwnedPullRequestReview(ctx context.Context, delivery string, body []byte, res *ResolvedGitHubEvent) (*ResolvedGitHubEvent, error) {
	var p GitHubPullRequestReviewPayload
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "unmarshal pull_request_review payload")
	}
	res.Repo = p.Repository.FullName
	res.Action = p.Action
	res.PRNumber = p.PullRequest.Number
	res.Branch = p.PullRequest.Head.Ref
	res.HeadSHA = p.PullRequest.Head.SHA
	res.ResolutionSource = "pull_request_review_payload"
	slog.InfoContext(ctx, "[synapse] [restate] pull_request_review", "repo", res.Repo, "pr", res.PRNumber, "action", res.Action, "head_sha", res.HeadSHA, "delivery", delivery)
	switch strings.ToLower(strings.TrimSpace(res.Action)) {
	case "submitted", "dismissed":
		if err := s.syncMaintainerApprovalStatus(ctx, res.Repo, res.Action, p.PullRequest); err != nil {
			return nil, err
		}
	}
	return res, nil
}

func isGitHubBotSender(senderType, login string) bool {
	return strings.EqualFold(senderType, "Bot") || strings.HasSuffix(strings.ToLower(strings.TrimSpace(login)), "[bot]")
}

// processOwnedAutoMergeDisabled confirms an actionable merge conflict with
// a GitHub mergeability read, then routes it: collaborator PRs (no Aerial
// metadata, a configured collaborator author) get the rendered DM on
// HandleCollaboratorAlert, every other conflict gets HandleConflict with the
// conflict fact, and bot-attributed or repository_rule_violation non-conflict
// disables forward HandleAutoMergeDisarmed so PRObject can re-arm auto-merge
// while deliberate human disables remain ignored.
func (s *RouterServer) processOwnedAutoMergeDisabled(ctx context.Context, res *ResolvedGitHubEvent, pr GitHubPullRequest, botSender bool) error {
	pr = syncPRFallbackFields(res, pr)
	resolved, ok, err := s.resolveAutoMergeDisabledPR(ctx, res, pr)
	if err != nil || !ok {
		return err
	}
	if !isPRMergeConflict(resolved) {
		if botSender || s.isAutoMergeDisabledByRuleViolation(ctx, res.Repo, res.PRNumber) {
			return s.sendOwnedPR(ctx, prwire.PRHandlerAutoMergeDisarmed, prwire.PREvent{
				Repo: res.Repo, PRNumber: res.PRNumber, HeadSHA: res.HeadSHA, Branch: res.Branch,
				TargetID: res.TargetID,
			})
		}
		slog.InfoContext(ctx, "[synapse] [github] ignoring auto_merge_disabled", "repo", res.Repo, "pr", res.PRNumber, "mergeable_state", resolved.MergeableState)
		return nil
	}
	if s.hasCollaboratorCIAlertsForRepo(res.Repo) {
		if _, _, _, collaborator, cErr := s.resolveCollaboratorAlertTarget(ctx, res.Repo, res.PRNumber, res.HeadSHA, resolved); cErr != nil {
			return cErr
		} else if collaborator {
			return s.notifyCollaboratorConflict(ctx, res.Repo, resolved)
		}
	}
	return s.sendOwnedPR(ctx, prwire.PRHandlerConflict, prwire.PREvent{
		Repo: res.Repo, PRNumber: res.PRNumber, HeadSHA: res.HeadSHA, Branch: res.Branch,
		TargetID: res.TargetID, Facts: facts(ownedFact(res, prConflict, prConflict)),
	})
}

func (s *RouterServer) sendOwnedReadyForReviewAutoUpdate(ctx context.Context, delivery string, res *ResolvedGitHubEvent) error {
	if strings.TrimSpace(res.HeadSHA) == "" || prwire.IsZeroSHA(res.HeadSHA) {
		return nil
	}
	checkName := ghActionReadyForReview
	if id := strings.TrimSpace(delivery); id != "" {
		checkName = ghActionReadyForReview + ":" + id
	}
	return s.sendOwnedAutoUpdateRequest(ctx, res.Repo, res.PRNumber, res.HeadSHA, "", checkName, false)
}

// resolveOwnedPayloadPR takes the PR from the webhook payload only; a
// SHA-only event leaves PRNumber zero so RepoObject resolves it.
func resolveOwnedPayloadPR(res *ResolvedGitHubEvent, prs []GitHubCheckRunPR, source string) {
	if len(prs) == 0 {
		return
	}
	res.PRNumber = prs[0].Number
	if res.Branch == "" {
		res.Branch = prs[0].Head.Ref
	}
	res.ResolutionSource = source
}

// resolveOwnedCommitPR fills a missing PR from the GitHub commits API, the
// stateless lookup that stays in synapse.
func (s *RouterServer) resolveOwnedCommitPR(ctx context.Context, res *ResolvedGitHubEvent) {
	if res.PRNumber > 0 || res.HeadSHA == "" || prwire.IsZeroSHA(res.HeadSHA) {
		return
	}
	prNum, branch, err := s.resolvePRFromCommitSHA(ctx, res.Repo, res.HeadSHA)
	if err != nil {
		slog.WarnContext(ctx, "[synapse] [github] failed resolving PR for commit", "event", res.Event, "head_sha", res.HeadSHA, "error", err)
		return
	}
	if prNum <= 0 {
		return
	}
	res.PRNumber = prNum
	res.Branch = strutil.FirstNonEmpty(branch, res.Branch)
	res.ResolutionSource = "commit_sha_lookup"
}

// processOwnedCheckRun normalizes one check_run webhook.
func (s *RouterServer) processOwnedCheckRun(ctx context.Context, delivery string, body []byte, res *ResolvedGitHubEvent) (*ResolvedGitHubEvent, error) {
	var p GitHubCheckRunPayload
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "unmarshal check_run payload")
	}
	res.Repo = p.Repository.FullName
	res.Action = p.Action
	res.CheckName = p.CheckRun.Name
	res.HeadSHA = p.CheckRun.HeadSHA
	res.Status = p.CheckRun.Status
	res.Conclusion = p.CheckRun.Conclusion
	if model.IsBuildMetadataCheck(res.CheckName) {
		return res, s.processOwnedBuildMetadataCheck(ctx, p, res)
	}
	resolveOwnedPayloadPR(res, p.CheckRun.PullRequests, "check_run_payload")
	slog.InfoContext(ctx, "[synapse] [restate] check_run", "repo", res.Repo, "check", res.CheckName, "head_sha", res.HeadSHA, "pr", res.PRNumber, "status", res.Status, "conclusion", res.Conclusion, "delivery", delivery)
	details := strutil.FirstNonEmpty(strings.TrimSpace(p.CheckRun.Output.Text), strings.TrimSpace(p.CheckRun.Output.Summary), strings.TrimSpace(p.CheckRun.Output.Title))
	if lines := github.ExtractLogErrorLines(details, 10); len(lines) > 0 {
		details = strings.Join(lines, "\n")
	}
	details = github.SanitizeDetailsForPrompt(details, 2000)
	checkURL := strutil.FirstNonEmpty(strings.TrimSpace(p.CheckRun.HTMLURL), strings.TrimSpace(p.CheckRun.DetailsURL))
	if err := s.sendOwnedCheckOutcome(ctx, res, p.Action, details, checkURL, prwire.RepoHandlerCheckRunBySHA, p.CheckRun.PullRequests); err != nil {
		return nil, err
	}
	return res, nil
}

// processOwnedWorkflowRun normalizes one workflow_run webhook. PR runs
// carry their check outcome; main-branch runs belong to the deploy path.
func (s *RouterServer) processOwnedWorkflowRun(ctx context.Context, delivery string, body []byte, res *ResolvedGitHubEvent) (*ResolvedGitHubEvent, error) {
	var p GitHubWorkflowRunPayload
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "unmarshal workflow_run payload")
	}
	res.Repo = p.Repository.FullName
	res.Action = p.Action
	res.CheckName = p.WorkflowRun.Name
	res.HeadSHA = p.WorkflowRun.HeadSHA
	res.Branch = p.WorkflowRun.HeadBranch
	res.Status = p.WorkflowRun.Status
	res.Conclusion = p.WorkflowRun.Conclusion
	resolveOwnedPayloadPR(res, p.WorkflowRun.PullRequests, "workflow_run_payload")
	mainBranch := isMainBranch(res.Branch)
	prBranch := ""
	if mainBranch {
		prBranch = s.resolveOwnedMainPR(ctx, res)
	}
	slog.InfoContext(ctx, "[synapse] [restate] workflow_run", "repo", res.Repo, "workflow", res.CheckName, "head_sha", res.HeadSHA, "pr", res.PRNumber, "branch", res.Branch, "status", res.Status, "conclusion", res.Conclusion, "delivery", delivery)
	if err := s.refreshOwnedWorkflowRunBuildMetadata(ctx, p, res); err != nil {
		logBuildMetadataWarning(ctx, "refreshing build metadata on workflow run", res.Repo, res.PRNumber, err)
	}
	if mainBranch {
		if err := s.processOwnedMainWorkflowRun(ctx, p, res, prBranch); err != nil {
			return nil, err
		}
		return res, nil
	}
	if p.Action == ghStatusCompleted && strings.EqualFold(res.Conclusion, conclusionFailure) && res.PRNumber > 0 && p.WorkflowRun.ID > 0 && p.WorkflowRun.RunAttempt == 1 {
		if strings.Contains(s.fetchLatestRoboRevComment(ctx, res.Repo, res.PRNumber, res.HeadSHA), "## roborev-override") {
			if err := s.sendOwnedRepo(ctx, prwire.RepoHandlerWorkflowRerun, prwire.RepoEvent{
				Repo:      res.Repo,
				PRNumber:  res.PRNumber,
				HeadSHA:   res.HeadSHA,
				CheckName: res.CheckName,
				RunID:     p.WorkflowRun.ID,
			}); err != nil {
				return nil, err
			}
			metrics.RoboRevOverridesTotal.WithLabelValues(res.Repo).Inc()
			return res, nil
		}
	}
	details := fmt.Sprintf("Workflow %q concluded with %s", p.WorkflowRun.Name, p.WorkflowRun.Conclusion)
	if err := s.sendOwnedCheckOutcome(ctx, res, p.Action, details, strings.TrimSpace(p.WorkflowRun.HTMLURL), prwire.RepoHandlerWorkflowRunBySHA, p.WorkflowRun.PullRequests); err != nil {
		return nil, err
	}
	return res, nil
}

// sendOwnedCheckOutcome sends one check or workflow observation: the
// pending/passed ci_checks status with its check_updated fact, the CI
// recovery verdict with the recovery synchronize fact on success, the pass
// itself, or the failure with the rendered ci_failed fact (plus the
// collaborator DM for an untargeted collaborator PR). PRObject applies the
// failure slots, stale-head guards and dedup. Gate aggregators never fail a
// PR.
func (s *RouterServer) sendOwnedCheckOutcome(ctx context.Context, res *ResolvedGitHubEvent, action, details, checkURL, shaHandler string, prs []GitHubCheckRunPR) error {
	if res.HeadSHA == "" || prwire.IsZeroSHA(res.HeadSHA) {
		return nil
	}
	if err := s.sendOwnedCheckStatus(ctx, res); err != nil {
		return err
	}
	base := prwire.PREvent{
		Repo: res.Repo, PRNumber: res.PRNumber, HeadSHA: res.HeadSHA, MergeSHA: res.MergeSHA,
		CheckName: res.CheckName, Branch: res.Branch,
	}
	switch checkOutcomeHandler(res) {
	case prwire.PRHandlerCheckPassed:
		return s.sendOwnedCheckPassed(ctx, res, action, shaHandler, base)
	case prwire.PRHandlerCheckFailed:
		if prwire.IsGateAggregatorCheck(res.CheckName) {
			return nil
		}
		// Dependabot self-registration goes ahead of the failure.
		reg, ok, err := s.dependabotCIHealRegistration(ctx, res, prs)
		if err != nil {
			if !isFinalGitHubDelivery(ctx) {
				return err
			}
			slog.WarnContext(ctx, "[synapse] [github] skipping dependabot ci heal self-registration on final delivery", "repo", res.Repo, "pr", res.PRNumber, "error", err)
		} else if ok {
			if err := s.routeSelfRegistration(ctx, res, reg); err != nil {
				return err
			}
		}
		failed := base
		failed.Facts = facts(s.ownedCIFailedFact(ctx, res, details, checkURL))
		if err := s.sendOwnedPROrSHA(ctx, shaHandler, prwire.PRHandlerCheckFailed, res.HeadSHA, failed); err != nil {
			return err
		}
		// Legacy's ci_failure auto-update trigger: RepoObject dedupes it
		// per PR head, so every delivery may send it.
		if res.PRNumber > 0 {
			if err := s.sendOwnedAutoUpdate(ctx, res.Repo, res.PRNumber, res.HeadSHA, "", ""); err != nil {
				return err
			}
		}
		return s.notifyCollaboratorCIFailure(ctx, res, checkURL)
	default:
		return nil
	}
}

// sendOwnedCheckPassed sends one passing check: the CI recovery verdict
// with the recovery synchronize fact on a completed PR check, then the pass.
// Legacy re-runs the open-PR auto-update cascade on a gate or RoboRev
// success and on a recovered check_run or workflow_run success. Gate and
// RoboRev triggers are stateless and go straight to RepoObject; only PRObject
// knows a check or workflow recovered, so the recovery carries the policy and
// PRObject forwards the trigger when it applies.
func (s *RouterServer) sendOwnedCheckPassed(ctx context.Context, res *ResolvedGitHubEvent, action, shaHandler string, base prwire.PREvent) error {
	gateTrigger := ownedGateSuccessTrigger(res, action)
	if action == ghStatusCompleted && res.PRNumber > 0 {
		recovered := base
		recovered.Facts = facts(ownedFact(res, ghActionSynchronize, prOpen))
		if (res.Event == ghEventCheckRun || res.Event == ghEventWorkflowRun) && !gateTrigger {
			recovered.AutoUpdate = s.autoUpdatePolicy(strings.TrimSpace(res.Repo))
		}
		if err := s.sendOwnedPR(ctx, prwire.PRHandlerCIRecovered, recovered); err != nil {
			return err
		}
	}
	if err := s.sendOwnedPROrSHA(ctx, shaHandler, prwire.PRHandlerCheckPassed, res.HeadSHA, base); err != nil {
		return err
	}
	if gateTrigger {
		return s.sendOwnedAutoUpdateRequest(ctx, res.Repo, res.PRNumber, res.HeadSHA, "", res.CheckName, false)
	}
	if res.Event == ghEventCheckRun && action == ghStatusCompleted && res.Conclusion == conclusionSuccess && !model.IsBuildMetadataCheck(res.CheckName) {
		return s.sendOwnedAutoUpdateRequest(ctx, res.Repo, res.PRNumber, res.HeadSHA, "", res.CheckName, true)
	}
	return nil
}

// ownedGateSuccessTrigger reports whether a check outcome is the stateless
// gate_success auto-update trigger: a completed, successful gate
// aggregator or RoboRev check_run on a known PR.
func ownedGateSuccessTrigger(res *ResolvedGitHubEvent, action string) bool {
	return res.Event == ghEventCheckRun && action == ghStatusCompleted && res.Conclusion == conclusionSuccess &&
		res.PRNumber > 0 && (prwire.IsGateAggregatorCheck(res.CheckName) || prwire.IsRoboRevCheck(res.CheckName))
}

// sendOwnedAutoUpdate sends one open-PR auto-update cascade trigger (a main
// push, a CI failure or a gate success) to RepoObject with the rendered
// policy; RepoObject runs the cascade and its update-branch calls.
func (s *RouterServer) sendOwnedAutoUpdate(ctx context.Context, repo string, prNumber int, headSHA, mainSHA, checkName string) error {
	return s.sendOwnedAutoUpdateRequest(ctx, repo, prNumber, headSHA, mainSHA, checkName, false)
}

func (s *RouterServer) sendOwnedAutoUpdateRequest(ctx context.Context, repo string, prNumber int, headSHA, mainSHA, checkName string, onlyIfBlocked bool) error {
	normRepo := strings.TrimSpace(repo)
	return s.sendOwnedRepo(ctx, prwire.RepoHandlerAutoUpdate, prwire.RepoEvent{
		Repo: normRepo, PRNumber: prNumber, HeadSHA: headSHA, MainSHA: mainSHA, CheckName: checkName, AutoUpdate: s.autoUpdatePolicy(normRepo), OnlyIfBlocked: onlyIfBlocked,
	})
}

// sendOwnedCheckStatus records one pending or passed non-gate check_run on
// a known, non-dependabot PR (workflow runs record no ci_checks).
func (s *RouterServer) sendOwnedCheckStatus(ctx context.Context, res *ResolvedGitHubEvent) error {
	if res.Event != ghEventCheckRun || res.PRNumber <= 0 || prwire.IsGateAggregatorCheck(res.CheckName) || model.IsBuildMetadataCheck(res.CheckName) || isDependabotBranch(res.Branch) {
		return nil
	}
	checkState := prwire.ClassifyCheckState(res.Status, res.Conclusion)
	if checkState == "" || checkState == statusFailed {
		return nil
	}
	fact := ownedFact(res, "check_updated", prOpen)
	fact.MergeSHA = ""
	fact.CheckName = res.CheckName
	fact.CheckState = checkState
	return s.sendOwnedPR(ctx, prwire.PRHandlerCheckStatus, prwire.PREvent{
		Repo: res.Repo, PRNumber: res.PRNumber, HeadSHA: res.HeadSHA, Branch: res.Branch,
		CheckName: res.CheckName, CheckState: checkState, Facts: facts(fact),
	})
}

// ownedCIFailedFact renders the ci_failed fact; PRObject renders the
// rollout state when it publishes.
func (s *RouterServer) ownedCIFailedFact(ctx context.Context, res *ResolvedGitHubEvent, details, checkURL string) prwire.PRLifecycleEvent {
	if strings.TrimSpace(details) == "" {
		if prwire.IsRoboRevCheck(res.CheckName) {
			details = github.FormatRoboRevPrompt(res.Repo, res.PRNumber, res.HeadSHA, s.fetchLatestRoboRevComment(ctx, res.Repo, res.PRNumber, res.HeadSHA))
		} else {
			details = github.FormatCheckFailurePrompt(res.Repo, res.PRNumber, res.HeadSHA, res.CheckName, details, checkURL)
		}
	}
	fact := ownedFact(res, prCIFailed, prCIFailed)
	fact.CheckName = res.CheckName
	fact.CheckState = statusFailed
	fact.CheckURL = checkURL
	fact.Details = details
	return fact
}

// processOwnedPush normalizes one push webhook: every main push records the
// main SHA in RepoObject (which owns conflict re-checks and git-push
// dispatch), and a push that resolves to a PR sends the merge to PRObject;
// otherwise the merge rides the RepoObject SHA route.
func (s *RouterServer) processOwnedPush(ctx context.Context, body []byte, res *ResolvedGitHubEvent) (*ResolvedGitHubEvent, error) {
	var p GitHubPushPayload
	if err := json.Unmarshal(body, &p); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "unmarshal push payload")
	}
	res.Repo = p.Repository.FullName
	res.Branch = p.Ref
	if p.Deleted || prwire.IsZeroSHA(p.After) {
		res.ResolutionSource = "branch_deleted"
		return res, nil
	}
	if !strings.HasPrefix(p.Ref, "refs/heads/") {
		res.ResolutionSource = "non_branch_ref"
		return res, nil
	}
	res.HeadSHA = p.After
	if p.HeadCommit != nil && p.HeadCommit.ID != "" {
		res.HeadSHA = p.HeadCommit.ID
	}
	if p.Ref != "refs/heads/main" {
		res.ResolutionSource = "non_main_branch"
		return res, nil
	}
	s.publishGitSyncRefresh(ctx, res.Repo, res.HeadSHA)
	if err := s.sendOwnedRepo(ctx, prwire.RepoHandlerMainPush, prwire.RepoEvent{Repo: res.Repo, MainSHA: res.HeadSHA}); err != nil {
		return nil, err
	}
	res.Branch = ""
	if p.HeadCommit != nil {
		if prNum := extractPRNumberFromCommitMessage(p.HeadCommit.Message); prNum > 0 {
			res.PRNumber = prNum
			res.ResolutionSource = "commit_message"
		}
	}
	s.resolveOwnedCommitPR(ctx, res)
	res.MergeSHA = res.HeadSHA
	slog.InfoContext(ctx, "[synapse] [restate] push", "repo", res.Repo, "ref", p.Ref, "head_sha", res.HeadSHA, "resolved_pr", res.PRNumber, "source", res.ResolutionSource, "delivery", res.Delivery)
	if err := s.sendOwnedPROrSHA(ctx, prwire.RepoHandlerPushBySHA, prwire.PRHandlerMerged, res.HeadSHA, prwire.PREvent{
		Repo: res.Repo, PRNumber: res.PRNumber, HeadSHA: res.HeadSHA, MergeSHA: res.MergeSHA, Branch: res.Branch,
		Facts: facts(ownedFact(res, prMerged, prMerged)),
	}); err != nil {
		return nil, err
	}
	// Legacy's main_push auto-update trigger.
	if err := s.sendOwnedAutoUpdate(ctx, res.Repo, 0, "", res.HeadSHA, ""); err != nil {
		return nil, err
	}
	// Git-push dispatch is repo-level: RepoObject forwards the push to the
	// Flux receiver whether or not a PR resolved, so a direct commit to main
	// still deploys. Only the default owner dispatches it; synapse reads no
	// PR targets.
	if s.ownsDefault() {
		if err := s.sendOwnedRepo(ctx, prwire.RepoHandlerGitPush, prwire.RepoEvent{
			Repo: res.Repo, MainSHA: res.HeadSHA, PRNumber: res.PRNumber, Ref: p.Ref,
		}); err != nil {
			return nil, err
		}
	}
	return res, nil
}

// publishGitSyncRefresh emits a best-effort core NATS notification so node
// git-sync-trigger DaemonSet pods refresh the pushed repo immediately.
func (s *RouterServer) publishGitSyncRefresh(ctx context.Context, repo, headSHA string) {
	if s == nil || s.bus == nil {
		return
	}
	base := strings.TrimSpace(repo[strings.LastIndex(repo, "/")+1:])
	if base == "" {
		return
	}
	subject := pubsub.SubjectGitSyncRefreshPrefix + pubsub.SanitizeSubjectToken(base)
	payload := map[string]string{"repo": repo, "sha": headSHA}
	if err := s.bus.Publish(ctx, subject, "", payload); err != nil {
		slog.WarnContext(ctx, "[synapse] [gitsync] failed to publish refresh", "repo", repo, "subject", subject, "error", err)
	}
}

func metadataWorkflowPath(repo string) string {
	base := repo[strings.LastIndex(repo, "/")+1:]
	switch base {
	case "aerial", "aerial-sidecars", "mirrormere":
		return ".github/workflows/docker-publish.yml"
	default:
		return ""
	}
}

func isMetadataWorkflowPath(repo, path, event string) bool {
	primary := metadataWorkflowPath(repo)
	if primary == "" || path == "" {
		return false
	}
	if event == ghEventPullRequest {
		return path == ".github/workflows/ci.yml"
	}
	return path == primary
}

// processOwnedBuildMetadataCheck forwards one build-metadata transport check
// to PRObject.HandleBuildMetadataRefresh.
func (s *RouterServer) processOwnedBuildMetadataCheck(ctx context.Context, p GitHubCheckRunPayload, res *ResolvedGitHubEvent) error {
	if metadataWorkflowPath(strings.TrimSpace(res.Repo)) == "" {
		return nil
	}
	resolveOwnedPayloadPR(res, p.CheckRun.PullRequests, "build_metadata")
	s.resolveOwnedCommitPR(ctx, res)
	if res.PRNumber <= 0 || strings.TrimSpace(res.HeadSHA) == "" || prwire.IsZeroSHA(res.HeadSHA) || p.CheckRun.ID <= 0 {
		return nil
	}
	fact := ownedFact(res, "check_updated", "")
	ev := prwire.BuildMetadataRefreshEvent{
		Repo:             res.Repo,
		HeadSHA:          res.HeadSHA,
		PRNumber:         res.PRNumber,
		RunID:            p.CheckRun.ID,
		CheckUpdatedFact: &fact,
	}
	return s.restateSend(ctx, prwire.PRHandlerBuildMetadataRefresh, func(c *restateclient.Client) error {
		return c.SendPRBuildMetadataRefresh(ctx, ev)
	})
}

// refreshOwnedWorkflowRunBuildMetadata forwards one producer workflow run
// refresh to PRObject.HandleBuildMetadataRefresh.
func (s *RouterServer) refreshOwnedWorkflowRunBuildMetadata(ctx context.Context, p GitHubWorkflowRunPayload, res *ResolvedGitHubEvent) error {
	repo := strings.TrimSpace(res.Repo)
	headSHA := strings.TrimSpace(p.WorkflowRun.HeadSHA)
	if res.PRNumber <= 0 || headSHA == "" || prwire.IsZeroSHA(headSHA) || p.WorkflowRun.ID <= 0 {
		return nil
	}
	if metadataWorkflowPath(repo) == "" || (p.WorkflowRun.Path != "" && !isMetadataWorkflowPath(repo, p.WorkflowRun.Path, p.WorkflowRun.Event)) {
		return nil
	}
	ev := prwire.BuildMetadataRefreshEvent{
		Repo:         repo,
		HeadSHA:      headSHA,
		WorkflowPath: strings.TrimSpace(p.WorkflowRun.Path),
		Event:        strings.TrimSpace(p.WorkflowRun.Event),
		PRNumber:     res.PRNumber,
		RunID:        p.WorkflowRun.ID,
		RunAttempt:   p.WorkflowRun.RunAttempt,
	}
	return s.restateSend(ctx, prwire.PRHandlerBuildMetadataRefresh, func(c *restateclient.Client) error {
		return c.SendPRBuildMetadataRefresh(ctx, ev)
	})
}

// checkOutcomeHandler maps a check/workflow conclusion to its PRObject
// handler. Empty means no send: pending, cancelled, and neutral outcomes
// carry no PRObject transition.
func checkOutcomeHandler(res *ResolvedGitHubEvent) string {
	if res == nil {
		return ""
	}
	switch strings.ToLower(strings.TrimSpace(res.Conclusion)) {
	case conclusionSuccess:
		return prwire.PRHandlerCheckPassed
	case conclusionFailure, conclusionTimedOut:
		return prwire.PRHandlerCheckFailed
	default:
		return ""
	}
}

// Self-registration: synapse tells PRObject about PRs nobody registered
// through aerial-pr.sh (default-owner dependabot PRs and PRs whose body
// carries bot metadata) with a HandleSelfRegistered event. PRObject fills
// the target and title only when none is stored and seeds the owner only on
// a PR it has not seen, so the stored target always wins.

// prSelfRegistration is one self-registration: the resolved target (always
// a valid snowflake), the title (may be empty) and the owner seed
// (lowercased; empty when unknown).
type prSelfRegistration struct {
	TargetID string
	Title    string
	Agent    string
}

// newSelfRegistration normalizes one registration; ok is false when the
// target is not a valid snowflake.
func newSelfRegistration(targetID, title, agent string) (prSelfRegistration, bool) {
	targetID = model.NormalizeDiscordTargetID(targetID)
	if !model.IsValidDiscordSnowflake(targetID) {
		return prSelfRegistration{}, false
	}
	return prSelfRegistration{
		TargetID: targetID,
		Title:    strings.TrimSpace(title),
		Agent:    strings.ToLower(strings.TrimSpace(agent)),
	}, true
}

// systemChannelTarget is the configured system channel as a target, or ""
// when it is not a valid snowflake.
func (s *RouterServer) systemChannelTarget() string {
	if sys := model.NormalizeDiscordTargetID(s.currentConfig().SystemChannelID); model.IsValidDiscordSnowflake(sys) {
		return sys
	}
	return ""
}

// dependabotSelfRegistration: a default-owner dependabot PR on opened,
// reopened or synchronize registers under the system channel with its title
// and no owner.
func (s *RouterServer) dependabotSelfRegistration(ctx context.Context, res *ResolvedGitHubEvent, p GitHubPullRequestPayload) (prSelfRegistration, bool) {
	if !s.ownsDefault() || !s.isDependabotPR(ctx, p) || res.PRNumber <= 0 {
		return prSelfRegistration{}, false
	}
	switch res.Action {
	case ghActionOpened, ghActionReopened, ghActionSynchronize:
	default:
		return prSelfRegistration{}, false
	}
	return newSelfRegistration(s.systemChannelTarget(), p.PullRequest.Title, "")
}

func (s *RouterServer) isPRMetadataTargetAllowed(ctx context.Context, res *ResolvedGitHubEvent, meta AerialPRMetadata) bool {
	targetID := meta.TargetID
	if model.IsHeadlessSessionKey(targetID) {
		targetID = s.systemChannelTarget()
	}
	targetID = model.NormalizeDiscordTargetID(targetID)
	if !model.IsValidDiscordSnowflake(targetID) {
		return true
	}
	if !s.isTargetChannelAllowed(ctx, targetID, meta.OwningAgent()) {
		slog.InfoContext(ctx, "[synapse] [restate] skipping pull_request event for disallowed or inaccessible target channel", "repo", res.Repo, "pr", res.PRNumber, "target_id", targetID, "agent", meta.OwningAgent())
		return false
	}
	return true
}

func (s *RouterServer) isTargetChannelAllowed(ctx context.Context, targetID, agent string) bool {
	cleanTarget := model.NormalizeDiscordTargetID(targetID)
	if cleanTarget == "" {
		return false
	}
	if sys := s.systemChannelTarget(); sys != "" && cleanTarget == sys {
		return true
	}
	cfg := s.currentConfig()
	if len(cfg.ChannelModes) == 0 || s.channelResolver == nil {
		return true
	}
	effID, effName, ok := s.channelResolver(ctx, agent, cleanTarget)
	if !ok {
		return false
	}
	return config.IsChannelAllowed(cfg.ChannelModes, s.systemChannelTarget(), effID, effName)
}

// metadataSelfRegistration: a PR
// with bot metadata (or any PR on a default-owner synapse) whose body names
// a target registers on every action except an unmerged close, under the
// body snowflake or, for a headless session key, the system channel, with
// its title and the PR-body owner.
func (s *RouterServer) metadataSelfRegistration(ctx context.Context, res *ResolvedGitHubEvent, pr GitHubPullRequest) (prSelfRegistration, bool) {
	if !isSameRepoHead(res.Repo, pr.Head) || !s.isTrustedSelfRegistrationAuthor(ctx, pr.User.Login) {
		return prSelfRegistration{}, false
	}
	meta := ResolveAerialPRMetadata(res.Repo, res.Branch, pr.Body)
	if meta.TargetID == "" && ExtractChunkIDFromBranch(res.Repo, res.Branch) != "" && s.ownsDefault() {
		meta.TargetID = s.systemChannelTarget()
	}
	if res.PRNumber <= 0 || s.isForeignBotEvent(meta) || (meta.BotID == "" && !s.ownsDefault()) ||
		(res.Action == ghActionClosed && !pr.Merged) {
		return prSelfRegistration{}, false
	}
	targetID := meta.TargetID
	if model.IsHeadlessSessionKey(targetID) {
		targetID = s.systemChannelTarget()
	}
	reg, ok := newSelfRegistration(targetID, pr.Title, meta.OwningAgent())
	if !ok {
		return prSelfRegistration{}, false
	}
	if !s.isTargetChannelAllowed(ctx, reg.TargetID, reg.Agent) {
		slog.InfoContext(ctx, "[synapse] [restate] skipping PR self-registration for disallowed or inaccessible target channel", "repo", res.Repo, "pr", res.PRNumber, "target_id", reg.TargetID, "agent", reg.Agent)
		return prSelfRegistration{}, false
	}
	return reg, true
}

type finalGitHubDeliveryKey struct{}

func withFinalGitHubDelivery(ctx context.Context) context.Context {
	return context.WithValue(ctx, finalGitHubDeliveryKey{}, true)
}

func isFinalGitHubDelivery(ctx context.Context) bool {
	final, ok := ctx.Value(finalGitHubDeliveryKey{}).(bool)
	return ok && final
}

func isPermanentPRLookupStatus(err *githubapi.StatusError) bool {
	if err == nil {
		return false
	}
	switch err.StatusCode {
	case http.StatusNotFound, http.StatusGone, http.StatusUnauthorized:
		return true
	case http.StatusForbidden:
		return !err.RateLimited
	default:
		return false
	}
}

func hasPayloadRepoMismatch(prNumber int, prs []GitHubCheckRunPR) bool {
	for _, pr := range prs {
		if pr.Number != 0 && pr.Number != prNumber {
			continue
		}
		if pr.Head.Repo != nil && pr.Base.Repo != nil && pr.Head.Repo.ID != 0 && pr.Base.Repo.ID != 0 && pr.Head.Repo.ID != pr.Base.Repo.ID {
			return true
		}
	}
	return false
}

// dependabotCIHealRegistration: a CI failure on a default-owner dependabot
// branch registers under the system channel with
// no title and no owner, after verifying the PR is a same-repo dependabot[bot] PR.
func (s *RouterServer) dependabotCIHealRegistration(ctx context.Context, res *ResolvedGitHubEvent, prs []GitHubCheckRunPR) (prSelfRegistration, bool, error) {
	if s == nil || !s.ownsDefault() || !isDependabotBranch(res.Branch) || res.PRNumber <= 0 {
		return prSelfRegistration{}, false, nil
	}
	if hasPayloadRepoMismatch(res.PRNumber, prs) {
		return prSelfRegistration{}, false, nil
	}
	qualifiedRepo := githubapi.QualifyRepo(s.currentConfig().GitHubOwner, res.Repo)
	if qualifiedRepo == "" {
		return prSelfRegistration{}, false, nil
	}
	var fetched GitHubPullRequest
	path := fmt.Sprintf("/repos/%s/pulls/%d", qualifiedRepo, res.PRNumber)
	if err := s.getGitHubJSON(ctx, path, 2<<20, &fetched); err != nil {
		if statusErr, ok := errors.AsType[*githubapi.StatusError](err); ok && isPermanentPRLookupStatus(statusErr) {
			return prSelfRegistration{}, false, nil
		}
		return prSelfRegistration{}, false, oops.In(errDomain).With("repo", qualifiedRepo, "pr", res.PRNumber).Wrapf(err, "verify dependabot PR %s#%d", qualifiedRepo, res.PRNumber)
	}
	if !isSameRepoHead(qualifiedRepo, fetched.Head) ||
		!isDependabotBranch(fetched.Head.Ref) ||
		!s.isAutomatedDepAuthorForBranch(ctx, fetched.Head.Ref, fetched.User.Login) {
		return prSelfRegistration{}, false, nil
	}
	reg, ok := newSelfRegistration(s.systemChannelTarget(), "", "")
	return reg, ok, nil
}

// pullRequestSelfRegistration picks the registration for a pull_request
// event: the dependabot rule runs before the metadata rule.
func (s *RouterServer) pullRequestSelfRegistration(ctx context.Context, res *ResolvedGitHubEvent, p GitHubPullRequestPayload) (prSelfRegistration, bool) {
	if reg, ok := s.dependabotSelfRegistration(ctx, res, p); ok {
		return reg, true
	}
	return s.metadataSelfRegistration(ctx, res, p.PullRequest)
}

// selfRegistrationEvent renders the HandleSelfRegistered payload.
func selfRegistrationEvent(res *ResolvedGitHubEvent, reg prSelfRegistration) prwire.PREvent {
	return prwire.PREvent{
		Repo: res.Repo, PRNumber: res.PRNumber, HeadSHA: res.HeadSHA, Branch: res.Branch,
		Title: reg.Title, TargetID: reg.TargetID, Agent: reg.Agent,
	}
}

// routeSelfRegistration sends one registration to PRObject. The agent is
// the owner seed for a PR PRObject has not seen; it never overwrites a
// stored owner.
func (s *RouterServer) routeSelfRegistration(ctx context.Context, res *ResolvedGitHubEvent, reg prSelfRegistration) error {
	return s.sendOwnedPR(ctx, prwire.PRHandlerSelfRegistered, selfRegistrationEvent(res, reg))
}
