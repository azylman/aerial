package prstate

import (
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	restate "github.com/restatedev/sdk-go"

	"github.com/azylman/aerial/pkg/prwire"
)

// DefaultRolloutPollInterval spaces delayed HandleCheckRollout self-sends
// while a PR is deploying with recorded Kustomization requests.
const DefaultRolloutPollInterval = 15 * time.Second

var errCheckRolloutInvalid = errors.New("prstate: check rollout requires non-zero generation and poll_seq")

func (s *PRObjectService) pollInterval() time.Duration {
	if s != nil && s.rolloutPollInterval > 0 {
		return s.rolloutPollInterval
	}
	return DefaultRolloutPollInterval
}

// journalNow reads the wall clock inside a named restate.Run step so replay
// always observes the exact timestamp recorded on the original execution.
func journalNow(ctx restate.Context) time.Time {
	now, err := restate.Run(ctx, func(_ restate.RunContext) (time.Time, error) {
		return time.Now().UTC(), nil
	}, restate.WithName("clock-now"))
	if err != nil {
		return time.Time{}
	}
	return now
}

// armRolloutPoll advances RolloutPollSeq, marks RolloutPollActive, persists st,
// and schedules a delayed HandleCheckRollout self-send fenced by
// (GateGeneration, RolloutPollSeq).
func (s *PRObjectService) armRolloutPoll(ctx restate.ObjectContext, st *PRState) {
	if st == nil || !st.InRollout() {
		return
	}
	st.RolloutPollSeq++
	st.RolloutPollActive = true
	restate.Set(ctx, s.stateKey, st)
	restate.ObjectSend(ctx, prwire.PRObjectServiceName, prwire.PRObjectKey(st.Repo, st.PRNumber), prwire.PRHandlerCheckRollout).
		Send(CheckRolloutRequest{Generation: st.GateGeneration, PollSeq: st.RolloutPollSeq}, restate.WithDelay(s.pollInterval()))
}

// HandleCheckRollout evaluates every recorded Kustomization for a deploying PR
// using bounded K8s/GitHub reads and schedules the next delayed self-send
// until the rollout completes or fails.
func (s *PRObjectService) HandleCheckRollout(ctx restate.ObjectContext, req CheckRolloutRequest) error {
	if req.Generation == 0 || req.PollSeq == 0 {
		return restate.ToTerminalError(errCheckRolloutInvalid, restate.WithErrorCode(http.StatusBadRequest))
	}
	st, err := restate.Get[*PRState](ctx, s.stateKey)
	if err != nil || st == nil {
		return err
	}
	if !st.InRollout() || !st.RolloutPollActive || st.GateGeneration != req.Generation || st.RolloutPollSeq != req.PollSeq {
		return nil
	}

	now := journalNow(ctx)
	delay := s.pollInterval()
	kube := journaledKubeFor(ctx, s.kube)
	names := sortedRequestNames(st.KustomizationRequests)

	for _, name := range names {
		if slices.Contains(st.DeployedKustomizations, name) || kube == nil {
			continue
		}
		terminal, nextDelay := s.checkOneKustomization(ctx, st, kube, name, st.KustomizationRequests[name], now)
		if nextDelay > delay {
			delay = nextDelay
		}
		if terminal {
			return nil
		}
	}

	if st.InRollout() && st.RolloutPollActive {
		restate.ObjectSend(ctx, prwire.PRObjectServiceName, prwire.PRObjectKey(st.Repo, st.PRNumber), prwire.PRHandlerCheckRollout).
			Send(CheckRolloutRequest{Generation: st.GateGeneration, PollSeq: st.RolloutPollSeq}, restate.WithDelay(delay))
	}
	return nil
}

func (s *PRObjectService) checkOneKustomization(
	ctx restate.ObjectContext,
	st *PRState,
	kube KubeEffector,
	name string,
	rec KustomizationRequest,
	now time.Time,
) (bool, time.Duration) {
	ref := FluxKustomizationRef{Namespace: rec.Namespace, Name: name}
	obs, kerr := kube.GetKustomizationObservation(ctx, ref)
	if kerr != nil {
		slog.WarnContext(ctx, "[prstate] rollout poll kustomization read failed",
			"pr", prwire.PRObjectKey(st.Repo, st.PRNumber), "kustomization", name, "error", kerr.Error())
		return false, 0
	}

	action := EvaluateKustomizationRequestAction(rec, obs)
	switch action.Kind {
	case KustomizationWait:
		return false, 0
	case KustomizationRepatch:
		key := ReconcileLostKey(st, name, obs.LastHandledReconcileAt)
		if !st.WasEffectDispatched(key) {
			s.runReconcile(ctx, st, reconcileRun{
				key:      key,
				match:    key.MatchKey(),
				requests: map[string]KustomizationRequest{name: rec},
			})
		}
		return false, 0
	case KustomizationFail:
		s.failRolloutPoll(ctx, st, name, action.Reason, now)
		return true, 0
	case KustomizationMarkDeployed:
		return s.evaluateKustomizationWorkloads(ctx, st, kube, ref, rec, now)
	}
	return false, 0
}

func (s *PRObjectService) failRolloutPoll(ctx restate.ObjectContext, st *PRState, jobName, reason string, now time.Time) {
	wasFailed := st.RegistryStatus() == RegistryStatusDeployFailed
	st.DisarmDeployFailure()
	st.ApplyRegistryDeployFailed(reason)
	st.RolloutPollActive = false
	restate.Set(ctx, s.stateKey, st)
	s.afterCommit(ctx, st)
	if !wasFailed {
		s.runFacts(ctx, st, []prwire.PRLifecycleEvent{{
			Event:      "deploy_failed",
			Repo:       st.Repo,
			PRNumber:   st.PRNumber,
			Branch:     st.Branch,
			HeadSHA:    st.HeadSHA,
			MergeSHA:   st.MergeSHA,
			TargetID:   st.TargetID,
			JobName:    jobName,
			Status:     RegistryStatusDeployFailed,
			Details:    reason,
			Quiet:      isDependabotBranch(st.Branch),
			OccurredAt: now,
		}})
	}
}

func (s *PRObjectService) evaluateKustomizationWorkloads(
	ctx restate.ObjectContext,
	st *PRState,
	kube KubeEffector,
	ref FluxKustomizationRef,
	rec KustomizationRequest,
	now time.Time,
) (terminal bool, retryDelay time.Duration) {
	workloads, kerr := kube.ListKustomizationWorkloads(ctx, ref)
	if kerr != nil {
		slog.WarnContext(ctx, "[prstate] rollout poll workloads read failed",
			"pr", prwire.PRObjectKey(st.Repo, st.PRNumber), "kustomization", ref.Name, "error", kerr.Error())
		return false, 0
	}
	configMaps, kerr := kube.ListKustomizationConfigMaps(ctx, ref)
	if kerr != nil {
		slog.WarnContext(ctx, "[prstate] rollout poll configmaps read failed",
			"pr", prwire.PRObjectKey(st.Repo, st.PRNumber), "kustomization", ref.Name, "error", kerr.Error())
		return false, 0
	}
	LinkManagedWorkloads(workloads)

	commitSHA := firstNonEmptyString(st.MergeSHA, st.HeadSHA)
	expectedJobs := serviceJobsForRollout(st.Jobs, st.KustomizationRequests)
	includedCommits, retryDelay := s.resolveIncludedCommits(ctx, st.Repo, workloads, commitSHA, expectedJobs)

	var since time.Time
	if parsed, parseErr := time.Parse(time.RFC3339Nano, rec.RequestedAt); parseErr == nil {
		since = parsed
	}
	in := PRRolloutInput{
		Workloads:       workloads,
		ConfigMaps:      configMaps,
		CommitSHA:       commitSHA,
		IncludedCommits: includedCommits,
		ExpectedJobs:    expectedJobs,
		Since:           since,
		Now:             now,
	}
	done, failed, reason := EvaluatePRRolloutStatus(in)
	readyJobs := ReadyForCommitServices(in)

	if failed {
		s.failRolloutPoll(ctx, st, ref.Name, reason, now)
		return true, 0
	}

	deployedJobs := readyJobs
	if done {
		deployedJobs = append(slices.Clone(readyJobs), ref.Name)
	}
	jobsAdded := st.MarkJobsDeployed(deployedJobs)
	kustAdded := false
	if done {
		kustAdded = st.MarkKustomizationsDeployed([]string{ref.Name})
	}
	if jobsAdded || kustAdded {
		restate.Set(ctx, s.stateKey, st)
		s.afterCommit(ctx, st)
		s.runFacts(ctx, st, []prwire.PRLifecycleEvent{{
			Event:      "rollout_updated",
			Repo:       st.Repo,
			PRNumber:   st.PRNumber,
			Branch:     st.Branch,
			HeadSHA:    st.HeadSHA,
			MergeSHA:   st.MergeSHA,
			TargetID:   st.TargetID,
			JobName:    ref.Name,
			Status:     RegistryStatusDeploying,
			Quiet:      isDependabotBranch(st.Branch),
			OccurredAt: now,
		}})
	}

	if done {
		ev := PREvent{
			Repo:     st.Repo,
			PRNumber: st.PRNumber,
			HeadSHA:  st.HeadSHA,
			MergeSHA: commitSHA,
			JobName:  ref.Name,
		}
		dec, decErr := ResolveDeployDispatchDecision(st, ev)
		if decErr == nil && dec.ShouldPublish {
			if err := s.commitDeploySuccess(ctx, st, ev); err == nil {
				st.RolloutPollActive = false
				restate.Set(ctx, s.stateKey, st)
				s.afterCommit(ctx, st)
				s.runFacts(ctx, st, []prwire.PRLifecycleEvent{{
					Event:      "deploy_success",
					Repo:       st.Repo,
					PRNumber:   st.PRNumber,
					Branch:     st.Branch,
					HeadSHA:    st.HeadSHA,
					MergeSHA:   commitSHA,
					TargetID:   st.TargetID,
					JobName:    ref.Name,
					Status:     RegistryStatusDeployed,
					Quiet:      isDependabotBranch(st.Branch),
					OccurredAt: now,
				}})
			}
			return true, 0
		}
		if st.RegistryStatus() == RegistryStatusDeployed {
			st.RolloutPollActive = false
			restate.Set(ctx, s.stateKey, st)
			s.afterCommit(ctx, st)
			return true, 0
		}
	}

	return false, retryDelay
}

func (s *PRObjectService) resolveIncludedCommits(
	ctx restate.ObjectContext,
	repo string,
	workloads []WorkloadRollout,
	commitSHA string,
	expectedJobs []string,
) (includedCommits []string, retryDelay time.Duration) {
	if s.github == nil || commitSHA == "" {
		return nil, 0
	}
	gh := journaled(ctx, s.github)
	tags := CandidateDescendantTags(workloads, commitSHA, expectedJobs)
	slices.Sort(tags)
	for _, tag := range tags {
		ok, gerr := gh.RevisionIncludes(ctx, repo, tag, commitSHA)
		if gerr != nil {
			if gerr.RetryAfter > retryDelay {
				retryDelay = gerr.RetryAfter
			}
			continue
		}
		if ok {
			includedCommits = append(includedCommits, tag)
		}
	}
	return includedCommits, retryDelay
}

func serviceJobsForRollout(jobs []string, requests map[string]KustomizationRequest) []string {
	var out []string
	for _, j := range jobs {
		clean := strings.TrimSpace(j)
		if clean == "" {
			continue
		}
		if _, isKust := requests[clean]; isKust {
			continue
		}
		out = append(out, clean)
	}
	return out
}

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if clean := strings.TrimSpace(v); clean != "" {
			return clean
		}
	}
	return ""
}

// InRollout reports whether st is a rollout gated on recorded Kustomization
// reconcile requests: deploying with at least one recorded reconcile request.
func (s *PRState) InRollout() bool {
	return s != nil && s.RegistryStatus() == RegistryStatusDeploying && len(s.KustomizationRequests) > 0
}

// ReconcileLostKey keys one lost-reconcile re-patch: the Kustomization and
// the observed lastHandledReconcileAt, in the current generation, so each
// distinct lost observation re-patches once.
func ReconcileLostKey(s *PRState, name, observedAt string) EffectKey {
	return s.EffectKeyFor(prwire.EffectFluxReconcile, "", "repatch:"+strings.TrimSpace(name)+"@"+strings.TrimSpace(observedAt), "")
}
