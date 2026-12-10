package router

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/services/synapse/internal/flux"
	"github.com/azylman/aerial/services/synapse/internal/model"
	"github.com/azylman/aerial/services/synapse/internal/restateclient"
)

// Deploy path: the deploy-side twin of restate_owned_github.go. For a
// JetStream deploy or workflow_run job, or one watcher call, synapse stays a
// Postgres-free edge: it observes the cluster and GitHub statelessly
// (Kustomization status,
// workload rollout state, image tags a workflow built, commit history),
// reads PR state only from Restate (PRObject.GetDeployView,
// GetBuildLifecycle, RepoObject.ListRollouts and ResolvePRBySHA), and sends
// one-way observations. PRObject/RepoObject apply the transitions, publish
// the facts, run the Flux/image/GitHub effects and write the registry
// projection.
//
//   - Kustomization watcher: the deploying set comes from the Restate
//     rollout index, each rollout's recorded requests from its deploy view.
//     Gate outcomes go to HandleRolloutProgress (ready jobs, completed
//     Kustomization, rollout_updated fact) and, on completion, to
//     HandleDeploySuccess, which PRObject publishes once per PR when the
//     last recorded Kustomization completes. Failures go to
//     HandleDeployFailed with the deploy_failed fact, and lost reconcile
//     requests to HandleReconcileLost, which re-patches in prstate.
//   - Deploy alerts: watcher deferral records the rollout through
//     HandleKustomizationRequested (PRObject patches the reconciles);
//     started/expected jobs go to HandleDeployObserved; success, sync and
//     failure outcomes go to HandleDeploySuccess / HandleDeployObserved /
//     HandleDeployFailed with their facts. PR-less alerts keep the
//     stateless system-alert path, which never touches Restate.
//   - Main-branch workflow runs: attempt-1 failures rerun failed jobs via
//     RepoObject.HandleWorkflowRerun; later failures report deploy_failed
//     to the PR (by number or through the RepoObject SHA route); successful
//     image builds go to RepoObject.HandleImagePromotion, which promotes,
//     starts the PR rollout and resolves a SHA-only commit to its PR from
//     the durable index.

// ownedDeployView reads PRObject's deploy read model for one PR.
func (s *RouterServer) ownedDeployView(ctx context.Context, repo string, prNumber int) (prwire.DeployView, error) {
	c, err := s.restateClient()
	if err != nil {
		return prwire.DeployView{}, restateFailure(ctx, prwire.PRHandlerGetDeployView, err)
	}
	view, err := c.GetDeployView(ctx, repo, prNumber)
	if err != nil {
		return prwire.DeployView{}, restateFailure(ctx, prwire.PRHandlerGetDeployView, oops.In(errDomain).With("repo", strings.TrimSpace(repo), "pr", prNumber).Wrapf(err, "restate deploy view %s#%d", strings.TrimSpace(repo), prNumber))
	}
	return view, nil
}

// ownedTrackedRollouts lists every rollout the watcher gates from the
// Restate rollout index, with its recorded requests from the PR's deploy
// view. A view that no longer shows a deploying rollout is skipped.
func (s *RouterServer) ownedTrackedRollouts(ctx context.Context) ([]trackedRollout, error) {
	c, err := s.restateClient()
	if err != nil {
		return nil, err
	}
	refs, err := c.ListRollouts(ctx)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "list restate rollouts")
	}
	var rollouts []trackedRollout
	for _, ref := range refs {
		view, err := s.ownedDeployView(ctx, ref.Repo, ref.PRNumber)
		if err != nil {
			return nil, err
		}
		if t, ok := rolloutFromView(view); ok {
			rollouts = append(rollouts, t)
		}
	}
	return rollouts, nil
}

// rolloutFromView maps a deploying view with recorded requests to the
// watcher's tracked rollout.
func rolloutFromView(v prwire.DeployView) (trackedRollout, bool) {
	if !v.Found || v.PRNumber <= 0 || v.Status != statusDeploying || len(v.KustomizationRequests) == 0 {
		return trackedRollout{}, false
	}
	return trackedRollout{
		PR:       DeployingPR{Repo: v.Repo, PRNumber: v.PRNumber, Branch: v.Branch, HeadSHA: v.HeadSHA, MergeSHA: v.MergeSHA, TargetID: v.TargetID, Jobs: flux.ServiceJobs(v.Jobs, v.KustomizationRequests)},
		Requests: v.KustomizationRequests,
		Deployed: v.DeployedKustomizations,
	}, true
}

// ownedRolloutFact renders one watcher lifecycle fact for a tracked PR.
// It carries no rollout state: PRObject renders it from the state the
// handler just committed (ready jobs, deployed jobs) when it publishes.
func ownedRolloutFact(pr DeployingPR, name, event, status string) prwire.PRLifecycleEvent {
	return prwire.PRLifecycleEvent{
		Event: event, Repo: pr.Repo, PRNumber: pr.PRNumber, HeadSHA: pr.HeadSHA, MergeSHA: pr.MergeSHA,
		TargetID: pr.TargetID, JobName: name, Status: status, Quiet: isDependabotBranch(pr.Branch), OccurredAt: time.Now().UTC(),
	}
}

// sendOwnedRolloutProgress reports one gate outcome in the order the parity
// goldens pin (testdata/prlifecycle/parity/README.md): HandleRolloutProgress
// with the ready jobs, the completed Kustomization and the rollout_updated
// fact, then, for a completed Kustomization, HandleDeploySuccess with the
// deploy_success fact. PRObject drops rollout_updated once the rollout is
// deployed and publishes deploy_success once per PR (DeploySuccessDue), so
// completion fires on whichever Kustomization finishes last.
func (s *RouterServer) sendOwnedRolloutProgress(ctx context.Context, pr DeployingPR, name string, readyJobs []string, done bool) error {
	if len(readyJobs) == 0 && !done {
		return nil
	}
	ev := prwire.PREvent{
		Repo: pr.Repo, PRNumber: pr.PRNumber, HeadSHA: pr.HeadSHA, MergeSHA: pr.MergeSHA, Branch: pr.Branch, JobName: name,
		DeployedJobs: readyJobs, Facts: facts(ownedRolloutFact(pr, name, "rollout_updated", statusDeploying)),
	}
	if done {
		ev.DeployedKustomizations = []string{name}
	}
	if err := s.sendOwnedPR(ctx, prwire.PRHandlerRolloutProgress, ev); err != nil || !done {
		return err
	}
	return s.sendOwnedPR(ctx, prwire.PRHandlerDeploySuccess, prwire.PREvent{
		Repo: pr.Repo, PRNumber: pr.PRNumber, HeadSHA: pr.HeadSHA, MergeSHA: strutil.FirstNonEmpty(pr.MergeSHA, pr.HeadSHA), JobName: name,
		Facts: facts(ownedRolloutFact(pr, name, eventDeploySuccess, statusDeployed)),
	})
}

// sendOwnedReconcileLost asks each PR whose recorded request Flux lost to
// re-patch it; prstate keys the re-patch on the observed reconcile value.
func (s *RouterServer) sendOwnedReconcileLost(ctx context.Context, prs []DeployingPR, obs kustomizationObservation) error {
	errs := make([]error, 0, len(prs))
	for _, pr := range prs {
		slog.InfoContext(ctx, "[synapse] [flux-watch] re-requesting lost reconcile through PRObject", "namespace", obs.Ref.Namespace, "name", obs.Ref.Name, "repo", pr.Repo, "pr", pr.PRNumber)
		errs = append(errs, s.sendOwnedPR(ctx, prwire.PRHandlerReconcileLost, prwire.PREvent{
			Repo: pr.Repo, PRNumber: pr.PRNumber, JobName: obs.Ref.Name, ObservedReconcileAt: obs.LastHandledReconcileAt,
		}))
	}
	return errors.Join(errs...)
}

// ownedDeployFact renders the lifecycle fact for one deploy alert outcome:
// success events without a job name default to
// git-sync, Quiet comes from the branch PRObject recorded, and PRObject
// renders the rollout state from its committed state when it publishes.
func ownedDeployFact(evt DeployEvent, eventName, status, branch string) prwire.PRLifecycleEvent {
	jobName := evt.JobName
	if (eventName == eventDeploySuccess || eventName == eventSyncSuccess) && jobName == "" {
		jobName = jobGitSync
	}
	return prwire.PRLifecycleEvent{
		Event: eventName, Repo: evt.Repo, PRNumber: evt.PRNumber, MergeSHA: evt.CommitSHA, JobName: jobName,
		Details: evt.Details, TargetID: evt.TargetID, Status: status, Quiet: isDependabotBranch(branch), OccurredAt: time.Now().UTC(),
	}
}

// sendOwnedDeployFailed reports one PR deploy failure (or rollback) to
// PRObject with the rendered deploy_failed fact.
func (s *RouterServer) sendOwnedDeployFailed(ctx context.Context, evt DeployEvent, branch string) error {
	return s.sendOwnedPR(ctx, prwire.PRHandlerDeployFailed, prwire.PREvent{
		Repo: evt.Repo, PRNumber: evt.PRNumber, MergeSHA: evt.CommitSHA,
		Facts: facts(ownedDeployFact(evt, eventDeployFailed, eventDeployFailed, branch)),
	})
}

// resolveOwnedSHAPR resolves a commit to its PR: the RepoObject durable SHA
// index first, then the stateless GitHub commits-API lookup. A GitHub
// answer that proves a merge PRObject missed (lost closed and main-push
// webhooks) is sent to PRObject before the caller forwards its event.
func (s *RouterServer) resolveOwnedSHAPR(ctx context.Context, repo, sha string) (int, string) {
	sha = strings.TrimSpace(sha)
	if strings.TrimSpace(repo) == "" || sha == "" || prwire.IsZeroSHA(sha) {
		return 0, ""
	}
	if c, err := s.restateClient(); err == nil {
		resp, rErr := c.ResolvePRBySHA(ctx, repo, sha)
		if rErr == nil && resp.Found && resp.PRNumber > 0 {
			return resp.PRNumber, resp.Branch
		}
		if rErr != nil {
			slog.WarnContext(ctx, "[synapse] [restate] RepoObject SHA lookup failed; trying GitHub", "repo", repo, "sha", sha, "error", rErr)
		}
	}
	pr, err := s.resolveCommitPR(ctx, repo, sha)
	if err != nil {
		slog.WarnContext(ctx, "[synapse] [github] failed resolving PR for commit", "repo", repo, "sha", sha, "error", err)
		return 0, ""
	}
	s.recoverLostMerge(ctx, mergeRecoveryPathOwnedDeploy, repo, sha, pr)
	return pr.Number, pr.Branch
}

// processOwnedDeployEvent normalizes one deploy alert and forwards it raw to
// PRDeployRouter.HandleDeployAlert. Flux sync triggers (aerial.events.flux.*)
// are published by PRDeployRouter in Restate after resolving InvolvedObject -> repo.
func (s *RouterServer) processOwnedDeployEvent(ctx context.Context, evt DeployEvent) (*DeployEvent, error) {
	if evt.PRNumber == 0 && evt.CommitSHA != "" && strings.TrimSpace(evt.Repo) != "" {
		evt.PRNumber, _ = s.resolveOwnedSHAPR(ctx, evt.Repo, evt.CommitSHA)
	}
	slog.InfoContext(ctx, "[synapse] [restate] deploy event", "event", evt.Event, "job", evt.JobName, "repo", evt.Repo, "pr", evt.PRNumber, "commit", evt.CommitSHA, "status", evt.Status)

	alertEv := prwire.DeployAlertEvent{
		Event:           evt.Event,
		Status:          evt.Status,
		SourceKind:      evt.SourceKind,
		Repo:            evt.Repo,
		CommitSHA:       evt.CommitSHA,
		JobName:         evt.JobName,
		Details:         evt.Details,
		TargetID:        evt.TargetID,
		PRNumber:        evt.PRNumber,
		ExpectedJobs:    model.DedupeTrimmedStrings(evt.ExpectedJobs),
		SystemChannelID: strings.TrimSpace(s.currentConfig().SystemChannelID),
	}
	if evt.InvolvedObject != nil {
		alertEv.InvolvedObject = &prwire.FluxInvolvedObject{
			Kind:      evt.InvolvedObject.Kind,
			Name:      evt.InvolvedObject.Name,
			Namespace: evt.InvolvedObject.Namespace,
		}
	}
	return &evt, s.restateSend(ctx, prwire.DeployRouterHandlerAlert, func(c *restateclient.Client) error {
		return c.SendDeployAlertToRouter(ctx, alertEv)
	})
}

// resolveOwnedMainPR fills the PR a main-branch workflow run built from its
// commit (the PR's merge commit) without touching res.Branch, which stays
// the run's branch; the PR branch is returned for fact rendering.
func (s *RouterServer) resolveOwnedMainPR(ctx context.Context, res *ResolvedGitHubEvent) string {
	if res.PRNumber > 0 {
		return ""
	}
	prNum, branch := s.resolveOwnedSHAPR(ctx, res.Repo, res.HeadSHA)
	if prNum > 0 {
		res.PRNumber = prNum
		res.ResolutionSource = "restate_or_commit_sha_lookup"
	}
	return branch
}

// processOwnedMainWorkflowRun forwards one main-branch workflow run (start or
// completion) raw to PRObject.HandleMainWorkflowRun or
// RepoObject.HandleMainWorkflowRunBySHA.
func (s *RouterServer) processOwnedMainWorkflowRun(ctx context.Context, p GitHubWorkflowRunPayload, res *ResolvedGitHubEvent, prBranch string) error {
	if !s.ownsDefault() {
		return nil
	}
	if p.Action != "requested" && p.Action != "in_progress" && p.Action != ghStatusCompleted {
		return nil
	}
	if res.HeadSHA == "" || prwire.IsZeroSHA(res.HeadSHA) {
		return nil
	}
	status := strutil.FirstNonEmpty(strings.TrimSpace(p.WorkflowRun.Status), strings.TrimSpace(p.Action))
	ev := prwire.MainWorkflowRunEvent{
		Repo:         res.Repo,
		HeadSHA:      res.HeadSHA,
		Branch:       prBranch,
		WorkflowName: p.WorkflowRun.Name,
		WorkflowPath: p.WorkflowRun.Path,
		Event:        p.WorkflowRun.Event,
		Status:       status,
		Conclusion:   res.Conclusion,
		PRNumber:     res.PRNumber,
		RunID:        p.WorkflowRun.ID,
		RunAttempt:   p.WorkflowRun.RunAttempt,
		DefaultOwner: true,
	}
	if ev.PRNumber > 0 {
		return s.restateSend(ctx, prwire.PRHandlerMainWorkflowRun, func(c *restateclient.Client) error {
			return c.SendPRMainWorkflowRun(ctx, ev)
		})
	}
	return s.restateSend(ctx, prwire.RepoHandlerMainWorkflowRunBySHA, func(c *restateclient.Client) error {
		return c.SendRepoMainWorkflowRunBySHA(ctx, ev)
	})
}
