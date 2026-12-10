package router

import (
	"context"
	"log/slog"
	"strings"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/services/synapse/internal/model"
	"github.com/azylman/aerial/services/synapse/internal/restateclient"
)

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
