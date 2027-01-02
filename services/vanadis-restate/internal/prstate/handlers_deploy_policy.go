package prstate

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	restate "github.com/restatedev/sdk-go"

	"github.com/azylman/aerial/pkg/discordutil"
	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/pkg/strutil"
)

const (
	deployEventStarted  = "deploy_started"
	deployEventSuccess  = "deploy_success"
	deployEventFailed   = "deploy_failed"
	deployEventRollback = "deploy_rollback"
	deployEventSyncOK   = "sync_success"
	deployEventSyncFail = "sync_failed"

	deploySourceKustomization = "Kustomization"
	deploySourceHelmRelease   = "HelmRelease"

	jobGitSync  = "git-sync"
	jobGitMerge = "git-merge"

	shaKindDeployAlert     = "deploy_alert"
	shaKindMainWorkflowRun = "main_workflow_run"

	maxWorkflowResolveRetries = 5
	workflowResolveBaseDelay  = 5 * time.Second
	workflowResolveMaxDelay   = 60 * time.Second
)

var (
	errDeployAlertInvalid    = errors.New("prstate: deploy alert requires repo, pr_number, and event")
	errMainWorkflowInvalid   = errors.New("prstate: main workflow run requires repo, pr_number, and head_sha")
	errBuildRefreshInvalid   = errors.New("prstate: build metadata refresh requires repo, pr_number, head_sha, and run_id")
	errDeployAlertSHAInvalid = errors.New("prstate: deploy alert by SHA requires repo, commit_sha, and event")
	errMainWorkflowSHAInv    = errors.New("prstate: main workflow run by SHA requires repo and head_sha")
)

// HandleDeployAlert owns per-PR deploy-alert policy: waiting-for-image-build
// checks, Kustomization discovery & deferral (reconcile patching + arming
// HandleCheckRollout), expected-jobs tracking, sync_success vs deploy_success
// vs deploy_failed transitions, and untracked PR reconcile forwarding.
func (s *PRObjectService) HandleDeployAlert(ctx restate.ObjectContext, ev DeployAlertEvent) error {
	ev.Repo = strings.TrimSpace(ev.Repo)
	ev.Event = strings.TrimSpace(ev.Event)
	ev.CommitSHA = strings.TrimSpace(ev.CommitSHA)
	ev.JobName = strings.TrimSpace(ev.JobName)
	ev.SourceKind = strings.TrimSpace(ev.SourceKind)
	if ev.Repo == "" || ev.PRNumber <= 0 || ev.Event == "" {
		return restate.ToTerminalError(errDeployAlertInvalid, restate.WithErrorCode(http.StatusBadRequest))
	}

	st, stored, err := s.loadPRState(ctx, PREvent{Repo: ev.Repo, PRNumber: ev.PRNumber})
	if err != nil {
		return err
	}

	targetID := strutil.FirstNonEmpty(ev.TargetID, st.TargetID)
	if targetID == "" && (ev.Event == deployEventFailed || ev.Event == deployEventRollback || ev.Event == deployEventSyncFail) {
		targetID = strings.TrimSpace(ev.SystemChannelID)
	}
	ev.TargetID = targetID

	waiting := ev.SourceKind == deploySourceKustomization && st.isWaitingForImageBuild()
	if handled := s.deferDeployAlertToRollout(ctx, st, ev, waiting); handled {
		return nil
	}
	if ev.Event == deployEventStarted && ev.JobName != "" && waiting {
		slog.InfoContext(ctx, "[prstate] skipping deploy_started (waiting for image build)",
			"job", ev.JobName, "repo", ev.Repo, "pr", ev.PRNumber)
		return nil
	}
	if s.dropUntrackedRollout(ctx, st, stored, prwire.PRHandlerDeployAlert) {
		return nil
	}

	expected := dedupeTrimmedStrings(ev.ExpectedJobs)
	syncHasExpected := false
	if ev.Event == deployEventSyncOK {
		switch {
		case len(expected) > 0:
			st.RecordExpectedJobs(expected)
			restate.Set(ctx, s.stateKey, st)
			s.afterCommit(ctx, st)
			syncHasExpected = true
		case st.hasExpectedDeployJobs() || st.isWaitingForImageBuild():
			syncHasExpected = true
		case s.discoverAndDeferPRToRollout(ctx, st, ev.Repo, ev.PRNumber, ev.CommitSHA):
			return nil
		}
	}

	now := journalNow(ctx)
	s.applyDeployAlertOutcome(ctx, st, ev, expected, syncHasExpected, waiting, now)
	return nil
}

func (s *PRObjectService) filterRepoKustomizationsForPR(ctx restate.ObjectContext, repo string, prNum int, refs []FluxKustomizationRef) ([]FluxKustomizationRef, bool) {
	if len(refs) == 0 || s.github == nil || prNum <= 0 {
		return refs, false
	}
	files, gerr := journaled(ctx, s.github).ListPRChangedFiles(ctx, repo, prNum)
	if gerr != nil {
		slog.WarnContext(ctx, "[prstate] pr changed-files lookup failed; failing open to all repo kustomizations",
			"repo", repo, "pr", prNum, "error", gerr.Error())
		return refs, false
	}
	return FilterKustomizationsByFiles(refs, files), true
}

func (s *PRObjectService) deferDeployAlertToRollout(ctx restate.ObjectContext, st *PRState, ev DeployAlertEvent, waiting bool) bool {
	tracked := len(st.KustomizationRequests) > 0
	isFluxKind := ev.SourceKind == deploySourceKustomization || ev.SourceKind == deploySourceHelmRelease
	if !isFluxKind && ev.Event != deployEventSuccess {
		return false
	}
	if tracked {
		return ev.SourceKind == deploySourceKustomization || ev.Event == deployEventSuccess || (isFluxKind && ev.Event == deployEventStarted)
	}
	if !isFluxKind || (ev.Event != deployEventStarted && ev.Event != deployEventSuccess) || s.kube == nil {
		return false
	}
	allRefs, kerr := journaledKubeFor(ctx, s.kube).DiscoverRepoKustomizations(ctx, ev.Repo)
	if kerr != nil {
		slog.ErrorContext(ctx, "[prstate] kustomization discovery failed; suppressing alert",
			"event", ev.Event, "repo", ev.Repo, "pr", ev.PRNumber, "error", kerr.Error())
		return true
	}
	if len(allRefs) == 0 {
		return false
	}
	refs, filtered := s.filterRepoKustomizationsForPR(ctx, ev.Repo, ev.PRNumber, allRefs)
	if len(refs) == 0 {
		if filtered && ev.SourceKind == deploySourceKustomization {
			return true
		}
		return false
	}
	if waiting {
		return false
	}
	s.startPRRollout(ctx, st, ev.Repo, ev.PRNumber, ev.CommitSHA, refs)
	return true
}

func (s *PRObjectService) discoverAndDeferPRToRollout(ctx restate.ObjectContext, st *PRState, repo string, prNum int, sha string) bool {
	if s.kube == nil || prNum <= 0 {
		return false
	}
	allRefs, kerr := journaledKubeFor(ctx, s.kube).DiscoverRepoKustomizations(ctx, repo)
	if kerr != nil || len(allRefs) == 0 {
		return false
	}
	refs, _ := s.filterRepoKustomizationsForPR(ctx, repo, prNum, allRefs)
	if len(refs) == 0 {
		return false
	}
	s.startPRRollout(ctx, st, repo, prNum, sha, refs)
	return true
}

func (s *PRObjectService) startPRRollout(ctx restate.ObjectContext, st *PRState, repo string, prNum int, sha string, refs []FluxKustomizationRef) {
	now := journalNow(ctx)
	requests := NewKustomizationRequests(refs, now)
	if st.Untracked() {
		sha = strings.TrimSpace(sha)
		if sha == "" || prwire.IsZeroSHA(sha) {
			return
		}
		restate.ObjectSend(ctx, prwire.RepoObjectServiceName, prwire.RepoObjectKey(repo), prwire.RepoHandlerUntrackedReconcile).
			Send(RepoEvent{Repo: repo, PRNumber: prNum, HeadSHA: sha, KustomizationRequests: requests})
		return
	}
	names := make([]string, 0, len(refs))
	for _, ref := range refs {
		names = append(names, ref.Name)
	}
	st.DisarmDeployFailure()
	transitioned := st.TransitionDeploying(names)
	recorded := st.RecordKustomizationRequestSet(requests)
	st.RecordKustomizationRequests()
	restate.Set(ctx, s.stateKey, st)
	sendPRIndex(ctx, st, PREvent{Repo: repo, PRNumber: prNum, MergeSHA: sha, Branch: st.Branch}, IndexDeploying)
	s.afterCommit(ctx, st)
	if transitioned {
		s.runFacts(ctx, st, []prwire.PRLifecycleEvent{{
			Event:      deployEventStarted,
			Repo:       repo,
			PRNumber:   prNum,
			Branch:     st.Branch,
			HeadSHA:    st.HeadSHA,
			MergeSHA:   strutil.FirstNonEmpty(sha, st.MergeSHA),
			TargetID:   st.TargetID,
			Status:     RegistryStatusDeploying,
			Quiet:      isDependabotBranch(st.Branch),
			OccurredAt: now,
		}})
	}
	if recorded {
		key := RolloutReconcileKey(st, sha)
		s.runReconcile(ctx, st, reconcileRun{key: key, match: key.MatchKey()})
		s.armRolloutPoll(ctx, st)
	}
}

func (s *PRObjectService) applyDeployAlertOutcome(
	ctx restate.ObjectContext,
	st *PRState,
	ev DeployAlertEvent,
	expected []string,
	syncHasExpected, waiting bool,
	now time.Time,
) {
	validTarget := discordutil.IsSnowflake(ev.TargetID)
	if ev.Event == deployEventStarted && ev.JobName != "" {
		st.RecordExpectedJobs(expected)
		transitioned := st.TransitionDeploying([]string{ev.JobName})
		restate.Set(ctx, s.stateKey, st)
		s.afterCommit(ctx, st)
		if transitioned && validTarget {
			s.runFacts(ctx, st, []prwire.PRLifecycleEvent{renderDeployAlertFact(st, ev, deployEventStarted, RegistryStatusDeploying, now)})
		}
		return
	}
	if !validTarget {
		return
	}
	switch ev.Event {
	case deployEventSuccess:
		if waiting {
			s.runFacts(ctx, st, []prwire.PRLifecycleEvent{renderDeployAlertFact(st, ev, deployEventSyncOK, "synced", now)})
			return
		}
		s.completeDirectDeploySuccess(ctx, st, ev.CommitSHA, ev.JobName, renderDeployAlertFact(st, ev, deployEventSuccess, RegistryStatusDeployed, now))
	case deployEventRollback, deployEventFailed:
		st.DisarmDeployFailure()
		st.ApplyRegistryDeployFailed(ev.Details)
		st.RolloutPollActive = false
		restate.Set(ctx, s.stateKey, st)
		s.afterCommit(ctx, st)
		s.runFacts(ctx, st, []prwire.PRLifecycleEvent{renderDeployAlertFact(st, ev, deployEventFailed, deployEventFailed, now)})
	case deployEventSyncOK:
		if syncHasExpected {
			s.runFacts(ctx, st, []prwire.PRLifecycleEvent{renderDeployAlertFact(st, ev, deployEventSyncOK, "synced", now)})
			return
		}
		s.completeDirectDeploySuccess(ctx, st, ev.CommitSHA, ev.JobName, renderDeployAlertFact(st, ev, deployEventSuccess, RegistryStatusDeployed, now))
	case deployEventSyncFail:
		s.runFacts(ctx, st, []prwire.PRLifecycleEvent{renderDeployAlertFact(st, ev, deployEventSyncFail, deployEventFailed, now)})
	}
}

func (s *PRObjectService) completeDirectDeploySuccess(ctx restate.ObjectContext, st *PRState, sha, jobName string, fact prwire.PRLifecycleEvent) {
	prEv := PREvent{
		Repo:     st.Repo,
		PRNumber: st.PRNumber,
		HeadSHA:  st.HeadSHA,
		MergeSHA: strutil.FirstNonEmpty(sha, st.MergeSHA),
		JobName:  jobName,
	}
	dec, decErr := ResolveDeployDispatchDecision(st, prEv)
	if decErr != nil || !dec.ShouldPublish {
		return
	}
	if err := s.commitDeploySuccess(ctx, st, prEv); err != nil {
		return
	}
	s.afterCommit(ctx, st)
	s.runFacts(ctx, st, []prwire.PRLifecycleEvent{fact})
}

func renderDeployAlertFact(st *PRState, ev DeployAlertEvent, eventName, status string, now time.Time) prwire.PRLifecycleEvent {
	jobName := ev.JobName
	if (eventName == deployEventSuccess || eventName == deployEventSyncOK) && jobName == "" {
		jobName = jobGitSync
	}
	return prwire.PRLifecycleEvent{
		Event:      eventName,
		Repo:       ev.Repo,
		PRNumber:   ev.PRNumber,
		Branch:     st.Branch,
		HeadSHA:    st.HeadSHA,
		MergeSHA:   strutil.FirstNonEmpty(ev.CommitSHA, st.MergeSHA),
		JobName:    jobName,
		Details:    ev.Details,
		TargetID:   ev.TargetID,
		Status:     status,
		Quiet:      isDependabotBranch(st.Branch),
		OccurredAt: now,
	}
}

func isDynamicWorkflowRun(event, workflowPath string) bool {
	return strings.EqualFold(strings.TrimSpace(event), "dynamic") ||
		strings.HasPrefix(strings.ToLower(strings.TrimSpace(workflowPath)), "dynamic/")
}

// HandleMainWorkflowRun owns main-branch workflow_run policy: release workflow
// tracking, attempt-1 failed-job rerun via RepoObject.HandleWorkflowRerun,
// later failure deploy_failed, build-metadata validation & image resolution,
// image promotion via RepoObject.HandleImagePromotion, and no-deploy fallback.
func (s *PRObjectService) HandleMainWorkflowRun(ctx restate.ObjectContext, ev MainWorkflowRunEvent) error {
	ev.Repo = strings.TrimSpace(ev.Repo)
	ev.HeadSHA = strings.TrimSpace(ev.HeadSHA)
	ev.WorkflowName = strings.TrimSpace(ev.WorkflowName)
	ev.WorkflowPath = strings.TrimSpace(ev.WorkflowPath)
	ev.Event = strings.TrimSpace(ev.Event)
	ev.Status = strings.TrimSpace(ev.Status)
	ev.Conclusion = strings.TrimSpace(ev.Conclusion)
	if ev.Repo == "" || ev.PRNumber <= 0 || ev.HeadSHA == "" || prwire.IsZeroSHA(ev.HeadSHA) {
		return restate.ToTerminalError(errMainWorkflowInvalid, restate.WithErrorCode(http.StatusBadRequest))
	}
	if !ev.DefaultOwner || isDynamicWorkflowRun(ev.Event, ev.WorkflowPath) {
		return nil
	}

	st, stored, err := s.loadPRState(ctx, PREvent{Repo: ev.Repo, PRNumber: ev.PRNumber, Branch: ev.Branch})
	if err != nil {
		return err
	}
	if s.dropUntrackedRollout(ctx, st, stored, prwire.PRHandlerMainWorkflowRun) {
		return nil
	}

	now := journalNow(ctx)
	if ev.Status == "queued" || ev.Status == "requested" || ev.Status == "in_progress" {
		if jobName, ok := releaseWorkflowJobName(ev.Repo, ev.WorkflowPath); ok {
			st.RecordExpectedJobs([]string{jobName})
			st.ReleaseWorkflows = unionStrings(st.ReleaseWorkflows, jobName)
			transitioned := st.TransitionDeploying([]string{jobName})
			restate.Set(ctx, s.stateKey, st)
			s.afterCommit(ctx, st)
			if transitioned {
				s.runFacts(ctx, st, []prwire.PRLifecycleEvent{{
					Event: deployEventStarted, Repo: ev.Repo, PRNumber: ev.PRNumber, Branch: st.Branch,
					HeadSHA: ev.HeadSHA, MergeSHA: ev.HeadSHA, JobName: jobName, Status: RegistryStatusDeploying,
					TargetID: st.TargetID, Quiet: isDependabotBranch(st.Branch), OccurredAt: now,
				}})
			}
		}
		return nil
	}
	if ev.Status != "completed" {
		return nil
	}

	switch ev.Conclusion {
	case "failure", "timed_out":
		s.handleMainWorkflowFailure(ctx, st, ev, now)
		return nil
	case "cancelled", "success":
		if jobName, ok := releaseWorkflowJobName(ev.Repo, ev.WorkflowPath); ok {
			s.completeReleaseWorkflow(ctx, st, ev.HeadSHA, jobName, now)
			return nil
		}
		if ev.Conclusion == "success" {
			s.resolveAndPromoteWorkflowImages(ctx, st, ev, now)
		}
	}
	return nil
}

func (s *PRObjectService) handleMainWorkflowFailure(ctx restate.ObjectContext, st *PRState, ev MainWorkflowRunEvent, now time.Time) {
	if prwire.IsGateAggregatorCheck(ev.WorkflowName) {
		return
	}
	if ev.RunAttempt == 1 && ev.RunID > 0 {
		restate.ObjectSend(ctx, prwire.RepoObjectServiceName, prwire.RepoObjectKey(ev.Repo), prwire.RepoHandlerWorkflowRerun).
			Send(RepoEvent{Repo: ev.Repo, PRNumber: ev.PRNumber, HeadSHA: ev.HeadSHA, CheckName: ev.WorkflowName, RunID: ev.RunID})
		return
	}
	details := fmt.Sprintf("Workflow %q concluded with %s", ev.WorkflowName, ev.Conclusion)
	st.DisarmDeployFailure()
	st.ApplyRegistryDeployFailed(details)
	st.RolloutPollActive = false
	restate.Set(ctx, s.stateKey, st)
	s.afterCommit(ctx, st)
	s.runFacts(ctx, st, []prwire.PRLifecycleEvent{{
		Event: deployEventFailed, Repo: ev.Repo, PRNumber: ev.PRNumber, Branch: st.Branch,
		HeadSHA: ev.HeadSHA, MergeSHA: ev.HeadSHA, Status: deployEventFailed, Details: details,
		TargetID: st.TargetID, Quiet: isDependabotBranch(st.Branch), OccurredAt: now,
	}})
}

func (s *PRObjectService) completeReleaseWorkflow(ctx restate.ObjectContext, st *PRState, headSHA, jobName string, now time.Time) {
	jobsAdded := st.MarkJobsDeployed([]string{jobName})
	relAdded := st.MarkReleaseWorkflowsCompleted([]string{jobName})
	if jobsAdded || relAdded {
		restate.Set(ctx, s.stateKey, st)
		s.afterCommit(ctx, st)
		s.runFacts(ctx, st, []prwire.PRLifecycleEvent{{
			Event: "rollout_updated", Repo: st.Repo, PRNumber: st.PRNumber, Branch: st.Branch,
			HeadSHA: headSHA, MergeSHA: headSHA, JobName: jobName, Status: RegistryStatusDeploying,
			TargetID: st.TargetID, Quiet: isDependabotBranch(st.Branch), OccurredAt: now,
		}})
	}
	s.completeDirectDeploySuccess(ctx, st, headSHA, jobName, prwire.PRLifecycleEvent{
		Event: deployEventSuccess, Repo: st.Repo, PRNumber: st.PRNumber, Branch: st.Branch,
		HeadSHA: headSHA, MergeSHA: headSHA, JobName: jobName, Status: RegistryStatusDeployed,
		TargetID: st.TargetID, Quiet: isDependabotBranch(st.Branch), OccurredAt: now,
	})
}

func isRetryableWorkflowResolveError(gerr *GitHubError, err error) bool {
	if gerr != nil {
		return gerr.Retryable()
	}
	return errors.Is(err, ErrWorkflowRunPending)
}

func workflowResolveRetryDelay(attempt int) time.Duration {
	if attempt <= 1 {
		return workflowResolveBaseDelay
	}
	delay := workflowResolveBaseDelay
	for range attempt - 1 {
		delay *= 2
		if delay >= workflowResolveMaxDelay {
			return workflowResolveMaxDelay
		}
	}
	return delay
}

func workflowResolveErrMsg(gerr *GitHubError, err error) string {
	if gerr != nil {
		return gerr.Error()
	}
	return err.Error()
}

func (s *PRObjectService) resolveAndPromoteWorkflowImages(ctx restate.ObjectContext, st *PRState, ev MainWorkflowRunEvent, now time.Time) {
	if s.github == nil {
		return
	}
	gh := journaled(ctx, s.github)
	images, meta, gerr, err := ResolveWorkflowRunImages(ctx, gh, ev.Repo, WorkflowRunEvent{
		ID:           ev.RunID,
		Attempt:      ev.RunAttempt,
		HeadSHA:      ev.HeadSHA,
		WorkflowPath: ev.WorkflowPath,
		Event:        ev.Event,
	})
	if errors.Is(err, ErrStaleWorkflowEvent) || errors.Is(err, ErrNotImageWorkflow) {
		return
	}
	if gerr != nil || err != nil {
		if gerr != nil && gerr.RateLimited {
			slog.WarnContext(ctx, "[prstate] rate limited resolving workflow run images", "repo", ev.Repo, "pr", ev.PRNumber, "run_id", ev.RunID)
			return
		}
		errMsg := workflowResolveErrMsg(gerr, err)
		if isRetryableWorkflowResolveError(gerr, err) && ev.ResolveAttempt < maxWorkflowResolveRetries {
			next := ev
			next.ResolveAttempt++
			delay := workflowResolveRetryDelay(next.ResolveAttempt)
			slog.WarnContext(ctx, "[prstate] retrying workflow run image resolution",
				"repo", ev.Repo, "pr", ev.PRNumber, "run_id", ev.RunID,
				"attempt", next.ResolveAttempt, "max_attempts", maxWorkflowResolveRetries, "delay", delay,
				"error", errMsg)
			restate.ObjectSend(ctx, prwire.PRObjectServiceName, prwire.PRObjectKey(st.Repo, st.PRNumber), prwire.PRHandlerMainWorkflowRun).
				Send(next, restate.WithDelay(delay))
			return
		}
		fact := prwire.PRLifecycleEvent{
			Event: deployEventFailed, Repo: ev.Repo, PRNumber: ev.PRNumber, Branch: st.Branch,
			HeadSHA: ev.HeadSHA, MergeSHA: ev.HeadSHA, Status: deployEventFailed, Details: errMsg,
			TargetID: st.TargetID, Quiet: isDependabotBranch(st.Branch), OccurredAt: now,
		}
		seq, armed := st.ArmDeployFailure(PREvent{
			Repo: ev.Repo, PRNumber: ev.PRNumber, HeadSHA: ev.HeadSHA, MergeSHA: ev.HeadSHA,
			Banner: errMsg, Facts: []prwire.PRLifecycleEvent{fact},
		})
		restate.Set(ctx, s.stateKey, st)
		if armed {
			restate.ObjectSend(ctx, prwire.PRObjectServiceName, prwire.PRObjectKey(st.Repo, st.PRNumber), prwire.PRHandlerDeployFailureDeadline).
				Send(DeployFailureDeadlineRequest{Seq: seq}, restate.WithDelay(s.deployFailureDeadline))
		}
		return
	}

	if meta.Kind != "" {
		st.RecordBuildMetadata(&meta)
		restate.Set(ctx, s.stateKey, st)
	}

	imageNames, workloads := resolveImagesWorkloadsAndNames(images)
	if len(workloads) == 0 {
		s.completeNoDeploy(ctx, st, ev.HeadSHA, now)
		return
	}

	var refs []FluxKustomizationRef
	if s.kube != nil {
		var kerr *KubeError
		refs, kerr = journaledKubeFor(ctx, s.kube).DiscoverImageKustomizations(ctx, imageNames)
		if kerr != nil {
			slog.ErrorContext(ctx, "[prstate] error discovering image kustomizations", "repo", ev.Repo, "pr", ev.PRNumber, "error", kerr.Error())
			return
		}
	}

	promoEv := RepoEvent{
		Repo:     ev.Repo,
		HeadSHA:  ev.HeadSHA,
		PRNumber: ev.PRNumber,
		Branch:   st.Branch,
		Images:   images,
		Jobs:     workloads,
		DeployFailedFacts: []prwire.PRLifecycleEvent{{
			Event: deployEventFailed, Repo: ev.Repo, PRNumber: ev.PRNumber, Branch: st.Branch,
			HeadSHA: ev.HeadSHA, MergeSHA: ev.HeadSHA, Status: deployEventFailed,
			TargetID: st.TargetID, Quiet: isDependabotBranch(st.Branch), OccurredAt: now,
		}},
	}
	if len(refs) > 0 {
		promoEv.KustomizationRequests = NewKustomizationRequests(refs, now)
		promoEv.Facts = []prwire.PRLifecycleEvent{{
			Event: deployEventStarted, Repo: ev.Repo, PRNumber: ev.PRNumber, Branch: st.Branch,
			HeadSHA: ev.HeadSHA, MergeSHA: ev.HeadSHA, Status: RegistryStatusDeploying,
			TargetID: st.TargetID, Quiet: isDependabotBranch(st.Branch), OccurredAt: now,
		}}
	}
	restate.ObjectSend(ctx, prwire.RepoObjectServiceName, prwire.RepoObjectKey(ev.Repo), prwire.RepoHandlerImagePromotion).Send(promoEv)
	if len(refs) == 0 {
		s.completeNoDeploy(ctx, st, ev.HeadSHA, now)
	}
}

func (s *PRObjectService) completeNoDeploy(ctx restate.ObjectContext, st *PRState, headSHA string, now time.Time) {
	if st.hasExpectedDeployJobs() {
		return
	}
	if s.discoverAndDeferPRToRollout(ctx, st, st.Repo, st.PRNumber, headSHA) {
		return
	}
	s.completeDirectDeploySuccess(ctx, st, headSHA, jobGitMerge, prwire.PRLifecycleEvent{
		Event: deployEventSuccess, Repo: st.Repo, PRNumber: st.PRNumber, Branch: st.Branch,
		HeadSHA: headSHA, MergeSHA: headSHA, JobName: jobGitMerge, Status: RegistryStatusDeployed,
		TargetID: st.TargetID, Quiet: isDependabotBranch(st.Branch), OccurredAt: now,
	})
}

// HandleBuildMetadataRefresh supersedes stale build attempts and
// refreshes/records validated build-metadata snapshots from GitHub.
func (s *PRObjectService) HandleBuildMetadataRefresh(ctx restate.ObjectContext, ev BuildMetadataRefreshEvent) error {
	ev.Repo = strings.TrimSpace(ev.Repo)
	ev.HeadSHA = strings.TrimSpace(ev.HeadSHA)
	ev.WorkflowPath = strings.TrimSpace(ev.WorkflowPath)
	if ev.Repo == "" || ev.PRNumber <= 0 || ev.HeadSHA == "" || prwire.IsZeroSHA(ev.HeadSHA) || ev.RunID <= 0 {
		return restate.ToTerminalError(errBuildRefreshInvalid, restate.WithErrorCode(http.StatusBadRequest))
	}
	if !IsMetadataWorkflowPath(ev.Repo, ev.WorkflowPath, ev.Event) {
		return nil
	}

	st, err := s.loadOrCreatePRState(ctx, PREvent{Repo: ev.Repo, PRNumber: ev.PRNumber})
	if err != nil {
		return err
	}
	if s.github == nil {
		return nil
	}

	gh := journaled(ctx, s.github)
	run, gerr := gh.FetchWorkflowRun(ctx, ev.Repo, ev.RunID)
	if gerr != nil {
		slog.WarnContext(ctx, "[prstate] build metadata refresh failed fetching workflow run",
			"repo", ev.Repo, "pr", ev.PRNumber, "run_id", ev.RunID, "error", gerr.Error())
		return nil
	}
	if ev.RunAttempt > 0 && run.RunAttempt > ev.RunAttempt {
		return nil
	}
	meta, _, gerr, mErr := ResolveRunBuildMetadata(ctx, gh, ev.Repo, run)
	if gerr != nil {
		slog.WarnContext(ctx, "[prstate] build metadata refresh github error", "repo", ev.Repo, "pr", ev.PRNumber, "error", gerr.Error())
		return nil
	}
	if mErr != nil {
		slog.WarnContext(ctx, "[prstate] build metadata refresh validation failed", "repo", ev.Repo, "pr", ev.PRNumber, "error", mErr)
		return nil
	}
	if meta.Kind == "" {
		return nil
	}
	st.RecordBuildMetadata(&meta)
	restate.Set(ctx, s.stateKey, st)
	s.afterCommit(ctx, st)
	if ev.CheckUpdatedFact != nil {
		s.runFacts(ctx, st, []prwire.PRLifecycleEvent{*ev.CheckUpdatedFact})
	}
	return nil
}

func (s *RepoObjectService) resolveOrHoldSHA(ctx restate.ObjectContext, repo, sha, kind, handler string, attach func(*HeldSHAEvent)) (SHAIndexEntry, bool, error) {
	st, err := s.handlers(ctx).loadOrNew(repo)
	if err != nil {
		return SHAIndexEntry{}, false, err
	}
	if entry, ok := st.ResolveSHA(sha); ok {
		return entry, true, nil
	}
	held, _ := st.HoldSHAEvent(kind, SHAEvent{Repo: repo, SHA: sha, Handler: handler})
	if len(st.Held) > 0 && attach != nil {
		attach(&st.Held[len(st.Held)-1])
	}
	restate.ObjectSend(ctx, prwire.RepoObjectServiceName, prwire.RepoObjectKey(repo), prwire.RepoHandlerHeldExpiry).
		Send(HeldExpiryRequest{ID: held.ID}, restate.WithDelay(HeldSHAEventMaxAge))
	restate.Set(ctx, s.stateKey, st)
	return SHAIndexEntry{}, false, nil
}

// HandleDeployAlertBySHA resolves a deploy alert's commit SHA to a PR via
// RepoState's durable index (holding on miss) and forwards to
// PRObject.HandleDeployAlert.
func (s *RepoObjectService) HandleDeployAlertBySHA(ctx restate.ObjectContext, ev DeployAlertEvent) error {
	ev.Repo = strings.TrimSpace(ev.Repo)
	ev.CommitSHA = strings.TrimSpace(ev.CommitSHA)
	ev.Event = strings.TrimSpace(ev.Event)
	if ev.Repo == "" || ev.CommitSHA == "" || prwire.IsZeroSHA(ev.CommitSHA) || ev.Event == "" {
		return restate.ToTerminalError(errDeployAlertSHAInvalid, restate.WithErrorCode(http.StatusBadRequest))
	}
	entry, ok, err := s.resolveOrHoldSHA(ctx, ev.Repo, ev.CommitSHA, shaKindDeployAlert, prwire.PRHandlerDeployAlert, func(h *HeldSHAEvent) {
		h.DeployAlert = &ev
	})
	if err != nil || !ok {
		return err
	}
	ev.PRNumber = entry.PRNumber
	restate.ObjectSend(ctx, prwire.PRObjectServiceName, prwire.PRObjectKey(ev.Repo, entry.PRNumber), prwire.PRHandlerDeployAlert).Send(ev)
	return nil
}

// HandleMainWorkflowRunBySHA resolves a main-branch workflow run's head SHA to
// a PR via RepoState's durable index (holding on miss) and forwards to
// PRObject.HandleMainWorkflowRun.
func (s *RepoObjectService) HandleMainWorkflowRunBySHA(ctx restate.ObjectContext, ev MainWorkflowRunEvent) error {
	ev.Repo = strings.TrimSpace(ev.Repo)
	ev.HeadSHA = strings.TrimSpace(ev.HeadSHA)
	if ev.Repo == "" || ev.HeadSHA == "" || prwire.IsZeroSHA(ev.HeadSHA) {
		return restate.ToTerminalError(errMainWorkflowSHAInv, restate.WithErrorCode(http.StatusBadRequest))
	}
	entry, ok, err := s.resolveOrHoldSHA(ctx, ev.Repo, ev.HeadSHA, shaKindMainWorkflowRun, prwire.PRHandlerMainWorkflowRun, func(h *HeldSHAEvent) {
		h.MainWorkflowRun = &ev
	})
	if err != nil || !ok {
		return err
	}
	ev.PRNumber = entry.PRNumber
	if ev.Branch == "" {
		ev.Branch = entry.Branch
	}
	restate.ObjectSend(ctx, prwire.PRObjectServiceName, prwire.PRObjectKey(ev.Repo, entry.PRNumber), prwire.PRHandlerMainWorkflowRun).Send(ev)
	return nil
}

func (s *PRState) isWaitingForImageBuild() bool {
	if s == nil || strings.TrimSpace(s.Repo) == "" || s.PRNumber <= 0 || MetadataWorkflowPath(s.Repo) == "" {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(s.RegistryStatus())) {
	case RegistryStatusOpen, RegistryStatusCIFailed, RegistryStatusConflict, RegistryStatusMerged, "synced":
	default:
		return false
	}
	if len(s.StartedJobs) > 0 || len(s.KustomizationRequests) > 0 {
		return false
	}
	m := s.renderableBuildMetadata()
	return m == nil || !IsMainBuildEvent(m.Event) || strings.TrimSpace(m.WorkflowPath) != MetadataWorkflowPath(s.Repo) ||
		m.Kind != prwire.BuildMetadataFinal || len(m.Selected) > 0
}

func (s *PRState) hasExpectedDeployJobs() bool {
	return s != nil && (len(s.Jobs) > 0 || len(s.DeployedJobs) > 0 || len(s.ReleaseWorkflows) > 0 ||
		statusIn(s.RegistryStatus(), RegistryStatusDeploying, RegistryStatusDeployed))
}

func resolveImagesWorkloadsAndNames(images []string) (imageNames, workloads []string) {
	for _, img := range images {
		name := prwire.ExtractImageWorkloadName(img)
		if name == "" {
			continue
		}
		if !slices.Contains(imageNames, name) {
			imageNames = append(imageNames, name)
		}
		cands := ImageServiceCandidates(img)
		workload := name
		if len(cands) > 1 {
			workload = cands[len(cands)-1]
		}
		if !slices.Contains(workloads, workload) {
			workloads = append(workloads, workload)
		}
	}
	return imageNames, workloads
}

func dedupeTrimmedStrings(in []string) []string {
	var out []string
	for _, v := range in {
		clean := strings.TrimSpace(v)
		if clean != "" && !slices.Contains(out, clean) {
			out = append(out, clean)
		}
	}
	return out
}
