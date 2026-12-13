package prstate

// Restate Virtual Object assembly for synapse PR lifecycle state.
//
// PRObject (key repo#prNumber) is the single ordered authority for per-PR
// state; RepoObject (key repo) holds only repo-level state: the bounded
// main-push index, dispatched-SHA tombstones, the SHA->PR routing index with
// open and deploying sets, and SHA-only events held until indexed. Restate
// K/V is the only copy of this state.
//
// The services bind beside BuildRouter so the Restate deployment discovers
// PRObject and RepoObject; synapse sends every lifecycle event here and
// keeps no registry. Each PRObject handler loads Restate K/V
// state, applies the pure disposition guard (stale-drop, terminal-absorbing),
// and persists on apply. After the commit it runs the effects the event
// carries through journaled, generation-scoped EffectKeys: eri wakes and DMs
// (effects_eri.go) and aerial.pr.> lifecycle facts, whose publish also
// carries the BuildRouter route via vanadis-nats (effects_facts.go). Verdict
// handlers (HandleConflict, HandleDeploySuccess, HandleCIRecovered) decide,
// commit, then execute in one exclusive invocation. GitHub effects
// (auto-update cascade, update-branch, conflict checks, workflow reruns)
// run in service_github.go; Flux and image effects (git-push dispatch,
// image promotion, reconcile requests, readiness retry) in service_flux.go.
//
// The only cross-object traffic is one-way sends: PRObject sends RepoObject
// a HandlePRIndex update after each commit that changes a routed field, and
// RepoObject forwards resolved SHA-only events, main-advanced clears, and
// kustomization statuses to PRObject. No exclusive handler ever waits on
// another object, so the two can never deadlock.
//
// Handler signatures use restate.ObjectContext (exclusive mode), so these
// services intentionally do not satisfy the context.Context-based PRObject
// and RepoObject interfaces: those freeze the logic surface, this file binds
// the Restate surface. ResolvePRBySHA takes a single request struct because
// Restate handlers accept at most one input parameter.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/server"

	"github.com/azylman/aerial/pkg/githubapi"
	"github.com/azylman/aerial/pkg/prwire"
)

// errDomain is the oops domain for errors raised by the prstate package.
const errDomain = "vanadis-restate.prstate"

// Restate K/V state keys. One slot per object key; the object key itself
// (repo#prNumber, repo) is the slot the ingress invocation addresses.
const (
	prObjectStateKey   = "state"
	repoObjectStateKey = "state"
)

// PRObjectService is the dark PRObject Virtual Object. Handlers persist
// first-touch and applied state to Restate K/V and fire nothing.
type PRObjectService struct {
	stateKey string

	eri           EriEffector
	eriRetryDelay time.Duration

	facts                 FactPublisher
	factRetryDelay        time.Duration
	deployFailureDeadline time.Duration

	github GitHubEffector

	kube                KubeEffector
	reconcileRetryDelay time.Duration
	rolloutPollInterval time.Duration

	trustedBotLogins  []string
	trustedBotLoginFn func(context.Context) string
}

// WithTrustedBotLogins configures additional static GitHub logins trusted as
// PR authors for auto-merge enablement.
func (s *PRObjectService) WithTrustedBotLogins(logins ...string) *PRObjectService {
	s.trustedBotLogins = append([]string(nil), logins...)
	return s
}

// WithTrustedBotLoginResolver configures a lazy resolver for the configured
// GitHub App's bot login, invoked inside restate.Run only when static trust
// checks return false.
func (s *PRObjectService) WithTrustedBotLoginResolver(fn func(context.Context) string) *PRObjectService {
	s.trustedBotLoginFn = fn
	return s
}

// NewPRObjectService builds the single PRObject service.
func NewPRObjectService() *PRObjectService {
	return &PRObjectService{
		stateKey:      prObjectStateKey,
		eriRetryDelay: DefaultEriEffectRetryDelay, factRetryDelay: DefaultFactRetryDelay, deployFailureDeadline: DefaultDeployFailureDeadline,
		reconcileRetryDelay: DefaultRepoEffectRetryDelay,
		rolloutPollInterval: DefaultRolloutPollInterval,
	}
}

// ServiceName returns the single PRObject service name for every agent.
// Nil-safe so the registrar never panics on a zero service.
func (*PRObjectService) ServiceName() string {
	return prwire.PRObjectServiceName
}

func (s *PRObjectService) loadOrCreatePRState(ctx restate.ObjectSharedContext, ev PREvent) (*PRState, error) {
	st, _, err := s.loadPRState(ctx, ev)
	return st, err
}

// loadPRState is loadOrCreatePRState that also reports whether the state
// was stored (false when it was just created for this event).
func (s *PRObjectService) loadPRState(ctx restate.ObjectSharedContext, ev PREvent) (*PRState, bool, error) {
	st, err := restate.Get[*PRState](ctx, s.stateKey)
	if err != nil {
		return nil, false, err
	}
	stored := st != nil
	if st == nil {
		st = NewPRState(ev.Repo, ev.PRNumber)
	}
	// Lifecycle events carry the agent only as a hint: it fills an empty
	// owner slot but never overwrites a stored owner. Register and PR-body
	// metadata on opened claim ownership via ClaimOwner instead.
	st.ApplyAgentHint(ev.Agent)
	return st, stored, nil
}

// untrackedEventsTotal counts rollout events dropped because the PR is
// untracked (PRState.Untracked), by handler.
var untrackedEventsTotal = prometheus.NewCounterVec(prometheus.CounterOpts{
	Name: "prstate_untracked_events_total",
	Help: "Rollout events PRObject dropped because the PR never saw register, opened or merge (legacy keeps no row for it), by handler.",
}, []string{"handler"})

func init() {
	registerCollector(untrackedEventsTotal)
}

// registerCollector registers c on the default registry, tolerating a
// duplicate registration and panicking on any other conflict.
func registerCollector(c prometheus.Collector) {
	if err := prometheus.Register(c); err != nil {
		if _, ok := errors.AsType[prometheus.AlreadyRegisteredError](err); !ok {
			panic(fmt.Sprintf("prstate: register metric: %v", err))
		}
	}
}

// afterCommit runs after a PRObject handler persisted st.
func (*PRObjectService) afterCommit(_ restate.ObjectContext, _ *PRState) {}

// dropUntrackedRollout drops one rollout event for an untracked PR: it
// counts and logs the drop, persists nothing
// for a state this event created, and sends no index update, fact or
// reconcile. A stored untracked state with rollout residue (created before
// this guard) is cleaned instead (cleanUntrackedResidue). Returns true when
// the event must be dropped.
func (*PRObjectService) dropUntrackedRollout(ctx restate.ObjectContext, st *PRState, stored bool, handler string) bool {
	if !st.Untracked() {
		return false
	}
	pr := prwire.PRObjectKey(st.Repo, st.PRNumber)
	_, _ = restate.Run(ctx, func(rc restate.RunContext) (restate.Void, error) {
		untrackedEventsTotal.WithLabelValues(handler).Inc()
		slog.InfoContext(rc, "[prstate] dropping rollout event for untracked PR (no register, opened or merge seen)",
			"pr", pr, "handler", handler, "stored", stored)
		return restate.Void{}, nil
	}, restate.WithName("untracked-"+handler))
	return true
}

// dropUntrackedEvent loads the PR state for a handler that loads it itself
// later and applies dropUntrackedRollout. A malformed event is not dropped
// here; the handler's own validation decides.
func (s *PRObjectService) dropUntrackedEvent(ctx restate.ObjectContext, ev PREvent, handler string) (bool, error) {
	if strings.TrimSpace(ev.Repo) == "" || ev.PRNumber <= 0 {
		return false, nil
	}
	st, stored, err := s.loadPRState(ctx, ev)
	if err != nil {
		return false, err
	}
	return s.dropUntrackedRollout(ctx, st, stored, handler), nil
}

// eventPhase selects the disposition guard for one handler: PR-lifecycle
// events are absorbed by any same-epoch terminal state, while deploy-phase
// events still apply to merged PRs (deploys happen after merge).
type eventPhase int

const (
	phaseLifecycle eventPhase = iota
	phaseDeploy
	// phaseRollout is a deploy-phase event that can start or advance a
	// rollout (TransitionDeploying, reconcile requests, rollout progress,
	// deploy failure). It is dropped for an untracked PR.
	phaseRollout
	// phaseMerge is a merge event (MergeDisposition): a live merge SHA on
	// a non-terminal PR applies whatever head it carries.
	phaseMerge
)

func (s *PRObjectService) mutatePREvent(ctx restate.ObjectContext, ev PREvent, mutate func(*PRState)) error {
	return s.mutatePhase(ctx, ev, phaseLifecycle, mutate)
}

func (s *PRObjectService) mutateDeployEvent(ctx restate.ObjectContext, ev PREvent, mutate func(*PRState)) error {
	return s.mutatePhase(ctx, ev, phaseDeploy, mutate)
}

func (s *PRObjectService) mutateRolloutEvent(ctx restate.ObjectContext, ev PREvent, handler string, mutate func(*PRState)) error {
	return s.mutateRolloutPhaseEvent(ctx, ev, handler, func(st *PRState, _ *PREvent) {
		if mutate != nil {
			mutate(st)
		}
	})
}

func (s *PRObjectService) mutatePhase(ctx restate.ObjectContext, ev PREvent, phase eventPhase, mutate func(*PRState)) error {
	return s.mutatePhaseEvent(ctx, ev, phase, func(st *PRState, _ *PREvent) {
		if mutate != nil {
			mutate(st)
		}
	})
}

// mutatePhaseEvent is mutatePhase for handlers whose transition decides
// which of the carried facts still apply: mutate may trim ev.Facts before
// they run.
func (s *PRObjectService) mutatePhaseEvent(ctx restate.ObjectContext, ev PREvent, phase eventPhase, mutate func(*PRState, *PREvent)) error {
	return s.mutateEvent(ctx, ev, phase, "", mutate)
}

// mutateRolloutPhaseEvent is mutatePhaseEvent for rollout events: an
// untracked PR drops the event (dropUntrackedRollout) before any mutation.
func (s *PRObjectService) mutateRolloutPhaseEvent(ctx restate.ObjectContext, ev PREvent, handler string, mutate func(*PRState, *PREvent)) error {
	return s.mutateEvent(ctx, ev, phaseRollout, handler, mutate)
}

func (s *PRObjectService) mutateEvent(ctx restate.ObjectContext, ev PREvent, phase eventPhase, handler string, mutate func(*PRState, *PREvent)) error {
	if strings.TrimSpace(ev.Repo) == "" || ev.PRNumber <= 0 {
		return nil
	}
	st, stored, err := s.loadPRState(ctx, ev)
	if err != nil {
		return err
	}
	if phase == phaseRollout && s.dropUntrackedRollout(ctx, st, stored, handler) {
		return nil
	}
	if dispositionFor(st, ev, phase) != DispositionApply {
		return nil
	}
	before := snapshotIndexView(st)
	applyEventRow(st, ev)
	if phase != phaseLifecycle && phase != phaseMerge {
		recoverMergedHead(ctx, st, ev)
	}
	mutate(st, &ev)
	restate.Set(ctx, s.stateKey, st)
	if lifecycle := indexLifecycle(before, snapshotIndexView(st)); lifecycle != "" {
		sendPRIndex(ctx, st, ev, lifecycle)
	}
	s.runEriEffects(ctx, st, ev)
	s.runFacts(ctx, st, ev.Facts)
	s.afterCommit(ctx, st)
	return nil
}

func dispositionFor(st *PRState, ev PREvent, phase eventPhase) EventDisposition {
	switch phase {
	case phaseDeploy, phaseRollout:
		return st.ApplyDeployEvent(ev)
	case phaseMerge:
		return st.MergeDisposition(ev)
	case phaseLifecycle:
	}
	return st.ApplyEvent(ev)
}

// mutateCheckEvent is mutatePREvent for the lifecycle check handlers
// (HandleCheckFailed, HandleCheckPassed): when ApplyEvent drops the event
// stale, the head may still be a missed synchronize the ingress never
// delivered (SHA-only events held by RepoObject for an unindexed head stay
// unrecoverable here; only payload-carried check events take this path). A
// stale event with a real, new, never-seen head on a PR with a stored head
// is verified against GitHub: a confirmed live open head is adopted with
// the HandleSynchronized sequence before the check mutation applies, and
// anything GitHub does not confirm still drops stale, counted and logged
// inside a journaled step. A nil GitHub client drops silently, exactly like
// the stale drop before this recovery existed.
func (s *PRObjectService) mutateCheckEvent(ctx restate.ObjectContext, ev PREvent, mutate func(*PRState)) error {
	if strings.TrimSpace(ev.Repo) == "" || ev.PRNumber <= 0 {
		return nil
	}
	st, _, err := s.loadPRState(ctx, ev)
	if err != nil {
		return err
	}
	disp := st.ApplyEvent(ev)
	if disp == DispositionApply {
		return s.commitCheckEvent(ctx, st, ev, snapshotIndexView(st), mutate)
	}
	if disp != DispositionDropStale {
		return nil
	}
	if !eligibleForCheckHeadRecovery(st, ev) || s.github == nil {
		return nil
	}
	confirmed, reason := verifyCheckHead(ctx, s.github, ev)
	if !confirmed {
		noteCheckHeadStaleDropped(ctx, st, ev, reason)
		return nil
	}
	before := adoptCheckHead(st, ev)
	noteCheckHeadRecovered(ctx, st, before.head, strings.TrimSpace(ev.HeadSHA))
	return s.commitCheckEvent(ctx, st, ev, before, mutate)
}

// commitCheckEvent commits one lifecycle check event: the registry-row
// fields, the check mutation, one single restate.Set, then the index
// update, effects, facts, and rollout sync the mutation may have armed.
// before is the index snapshot taken before the head adoption (or before
// the mutation when no adoption ran), so a recovered head still indexes
// active for RepoObject SHA routing.
func (s *PRObjectService) commitCheckEvent(ctx restate.ObjectContext, st *PRState, ev PREvent, before prIndexView, mutate func(*PRState)) error {
	applyEventRow(st, ev)
	if mutate != nil {
		mutate(st)
	}
	restate.Set(ctx, s.stateKey, st)
	if lifecycle := indexLifecycle(before, snapshotIndexView(st)); lifecycle != "" {
		sendPRIndex(ctx, st, ev, lifecycle)
	}
	s.runEriEffects(ctx, st, ev)
	s.runFacts(ctx, st, ev.Facts)
	s.afterCommit(ctx, st)
	return nil
}

// eligibleForCheckHeadRecovery reports whether a stale-dropped lifecycle
// check event may still carry a missed synchronize: a real, new, never-seen
// head on a PR with a stored head. Late redeliveries of a prior head,
// merge-only refs, and empty or zero heads stay ineligible and drop as
// before.
func eligibleForCheckHeadRecovery(st *PRState, ev PREvent) bool {
	if st == nil {
		return false
	}
	if st.Terminal.Absorbing() && ev.ReopenEpoch <= st.ReopenEpoch {
		return false
	}
	head := strings.TrimSpace(ev.HeadSHA)
	if head == "" || prwire.IsZeroSHA(head) || IsMergeOnlyRef(head, ev.MergeSHA) {
		return false
	}
	stored := strings.TrimSpace(st.HeadSHA)
	if stored == "" || strings.EqualFold(stored, head) {
		return false
	}
	return !st.HasPriorHead(head)
}

// verifyCheckHead fetches the PR from GitHub through the journaled
// boundary and reports whether its live head confirms the event head: the
// fetched number matches, the state is exactly open, and the fetched head
// equals the event head. Any fetch failure or doubt returns false with a
// bounded reason; the caller drops the event. It never returns an error to
// Restate.
func verifyCheckHead(ctx restate.ObjectContext, gh GitHubEffector, ev PREvent) (bool, string) {
	head := strings.TrimSpace(ev.HeadSHA)
	fetched, gerr := journaled(ctx, gh).FetchPR(ctx, strings.TrimSpace(ev.Repo), ev.PRNumber)
	if gerr != nil {
		return false, checkStaleReasonFetchError
	}
	if fetched.Number != ev.PRNumber || strings.TrimSpace(fetched.State) != stateOpenGitHub {
		return false, checkStaleReasonIdentityMismatch
	}
	live := strings.TrimSpace(fetched.Head.SHA)
	if live == "" || prwire.IsZeroSHA(live) || !strings.EqualFold(live, head) {
		return false, checkStaleReasonIdentityMismatch
	}
	return true, ""
}

// stateOpenGitHub is the exact GitHub pull-request state a recovered head
// must carry: only an open PR may move the stored head.
const stateOpenGitHub = "open"

// adoptCheckHead moves the stored head to a GitHub-verified event head with
// the HandleSynchronized sequence: snapshot the index view, SetHead,
// ApplyRegistrySync, resolve the stored conflict, DisarmDeployFailure, and
// fill the identity. The caller commits once; the returned snapshot orders
// the index update that follows.
func adoptCheckHead(st *PRState, ev PREvent) prIndexView {
	before := snapshotIndexView(st)
	prevHead := st.HeadSHA
	wasConflict := st.Status == RegistryStatusConflict
	st.SetHead(ev.HeadSHA)
	st.ApplyRegistrySync(prevHead, st.HeadSHA)
	if wasConflict {
		resolveConflict(st)
	}
	st.DisarmDeployFailure()
	st.ApplyIdentity(ev.Branch, ev.Title)
	return before
}

// noteCheckHeadRecovered counts and logs one adopted head inside a
// journaled step so replays never duplicate them.
func noteCheckHeadRecovered(ctx restate.Context, st *PRState, prev, head string) {
	_, _ = restate.Run(ctx, func(rc restate.RunContext) (restate.Void, error) {
		checkHeadRecoveredTotal.Inc()
		slog.WarnContext(rc, "[prstate] check event recovered stale head", "pr", prwire.PRObjectKey(st.Repo, st.PRNumber),
			"stored", prev, "head", head)
		return restate.Void{}, nil
	}, restate.WithName("check-recover-head"))
}

// noteCheckHeadStaleDropped counts and logs one stale drop GitHub did not
// confirm inside a journaled step so replays never duplicate them. reason
// is one of the bounded checkStaleReason values.
func noteCheckHeadStaleDropped(ctx restate.Context, st *PRState, ev PREvent, reason string) {
	_, _ = restate.Run(ctx, func(rc restate.RunContext) (restate.Void, error) {
		checkHeadStaleDroppedTotal.Inc()
		slog.InfoContext(rc, "[prstate] check event dropped stale", "pr", prwire.PRObjectKey(st.Repo, st.PRNumber),
			"stored", strings.TrimSpace(st.HeadSHA), "head", strings.TrimSpace(ev.HeadSHA), "reason", reason)
		return restate.Void{}, nil
	}, restate.WithName("check-stale-drop"))
}

// applyEventRow applies the registry-row fields every applied event may
// carry: the first-seen head SHA (never moved once merged, so a deploy
// event carrying the merge commit cannot rewrite the PR head; later head
// changes arrive through HandleSynchronized or Register), branch/title
// identity, and a missing target ID.
func applyEventRow(st *PRState, ev PREvent) {
	if head := strings.TrimSpace(ev.HeadSHA); head != "" && !prwire.IsZeroSHA(head) && st.Terminal != TerminalMerged &&
		(st.HeadSHA == "" || !IsMergeOnlyRef(head, ev.MergeSHA)) {
		st.SetHead(head)
	}
	st.ApplyIdentity(prBranch(ev.Branch), ev.Title)
	if tid := strings.TrimSpace(ev.TargetID); st.TargetID == "" && IsValidDiscordSnowflake(tid) {
		st.TargetID = tid
	}
}

// prBranch drops a main-branch ref: deploy-phase events and squash-merge
// pushes carry the branch the workflow or push ran on, which is never the
// PR head branch the registry row keeps.
func prBranch(branch string) string {
	switch strings.TrimSpace(branch) {
	case "main", "refs/heads/main":
		return ""
	default:
		return branch
	}
}

// prIndexView is the slice of PRState RepoObject routes on.
type prIndexView struct {
	head     string
	terminal TerminalState
	epoch    uint64
	gen      uint64
}

func snapshotIndexView(st *PRState) prIndexView {
	return prIndexView{head: st.HeadSHA, terminal: st.Terminal, epoch: st.ReopenEpoch, gen: st.GateGeneration}
}

// indexLifecycle derives the index op for one committed transition, or ""
// when nothing RepoObject routes on changed.
func indexLifecycle(before, after prIndexView) string {
	switch {
	case after.terminal != before.terminal && after.terminal == TerminalClosed:
		return IndexClosed
	case after.terminal != before.terminal && after.terminal == TerminalMerged:
		return IndexMerged
	case after.gen > before.gen:
		return IndexDeploying
	case after.head != before.head || after.epoch != before.epoch:
		return IndexActive
	default:
		return ""
	}
}

// sendPRIndex sends RepoObject one one-way index update after the state
// commit. Only merge and deploy ops carry the event merge SHA, so a merged
// PR's squash commit resolves to it.
func sendPRIndex(ctx restate.ObjectContext, st *PRState, ev PREvent, lifecycle string) {
	idx := PRIndexEvent{
		Repo:        st.Repo,
		PRNumber:    st.PRNumber,
		Branch:      strings.TrimSpace(ev.Branch),
		HeadSHA:     st.HeadSHA,
		ReopenEpoch: st.ReopenEpoch,
		Generation:  st.GateGeneration,
		Lifecycle:   lifecycle,
	}
	if lifecycle == IndexMerged || lifecycle == IndexDeploying || lifecycle == IndexDeployed {
		merge := strings.TrimSpace(ev.MergeSHA)
		if merge == "" || prwire.IsZeroSHA(merge) {
			merge = strings.TrimSpace(st.MergeSHA)
		}
		if merge != "" && !prwire.IsZeroSHA(merge) {
			idx.MergeSHA = merge
		}
	}
	if lifecycle == IndexDeployed {
		idx.JobName = strings.TrimSpace(ev.JobName)
		idx.FromSweep = ev.Sweep
	}
	if idx.Branch == "" {
		idx.Branch = st.Branch
	}
	restate.ObjectSend(ctx, prwire.RepoObjectServiceName, prwire.RepoObjectKey(st.Repo), prwire.RepoHandlerPRIndex).Send(idx)
}

// applyPREvent loads the PR state, drops stale and same-epoch terminal
// events, and persists applied state. Effect and routing sends land in a
// later chunk; this assembly step only proves the K/V round-trip.
func (s *PRObjectService) applyPREvent(ctx restate.ObjectContext, ev PREvent) error {
	return s.mutatePREvent(ctx, ev, nil)
}

// HandleCheckFailed applies one check-failure event. Eri wakes the event
// carries (EriEffects) fire to the stored owner after the commit. A stale
// event whose head GitHub confirms as the live open head adopts it first
// (mutateCheckEvent), so a lost synchronize never wedges ci_failed.
func (s *PRObjectService) HandleCheckFailed(ctx restate.ObjectContext, ev PREvent) error {
	return s.mutateCheckEvent(ctx, ev, func(st *PRState) {
		if strings.TrimSpace(ev.CheckName) != "" {
			st.RecordFailedCheckRunDetailed(ev.HeadSHA, ev.CheckName)
		}
		st.RecordFailedCISHA(ev.HeadSHA)
		st.ApplyRegistryCIFailed()
	})
}

// HandleCheckPassed applies one check-pass event dark. A stale event whose
// head GitHub confirms as the live open head adopts it first
// (mutateCheckEvent), so a lost synchronize never wedges ci_failed.
func (s *PRObjectService) HandleCheckPassed(ctx restate.ObjectContext, ev PREvent) error {
	var committed *PRState
	if err := s.mutateCheckEvent(ctx, ev, func(st *PRState) {
		if strings.TrimSpace(ev.CheckName) != "" {
			st.ClearFailedCheckRun(ev.HeadSHA, ev.CheckName)
		}
		if !st.HasActiveFailedCheckRuns(ev.HeadSHA) {
			st.ClearFailedCISHA()
		}
		if !st.IsCIFailedForSHA(st.HeadSHA) {
			st.ApplyRegistryRecovered(RegistryStatusCIFailed)
		}
		committed = st
	}); err != nil {
		return err
	}
	s.scheduleAutoMergeStallCheck(ctx, committed)
	return nil
}

// HandleCheckRerunRequested applies one check-rerun request dark.
func (s *PRObjectService) HandleCheckRerunRequested(ctx restate.ObjectContext, ev PREvent) error {
	return s.applyPREvent(ctx, ev)
}

// HandleCollaboratorAlert applies one collaborator alert. The collaborator
// DM synapse rendered (an eri_direct_message EriEffect) fires once per
// generation-scoped EffectKey through the owner's Discord sender when
// prstate owns the event's effects.
func (s *PRObjectService) HandleCollaboratorAlert(ctx restate.ObjectContext, ev PREvent) error {
	return s.mutatePREvent(ctx, ev, nil)
}

// HandleConflict is the merged conflict verdict: one exclusive invocation
// resolves the republish decision, commits the published conflict SHA and
// the conflict row status, then publishes the conflict facts the event
// carries.
func (s *PRObjectService) HandleConflict(ctx restate.ObjectContext, ev PREvent) (ConflictDispatchDecision, error) {
	return runVerdict(s, ctx, ev, ResolveConflictDispatchDecision,
		func(d ConflictDispatchDecision) bool { return d.ShouldPublish },
		func(st *PRState) error {
			return s.commitConflictPublished(ctx, st, ev)
		})
}

// runVerdict is the decide-commit-execute core of the merged verdict
// handlers: it loads the PR, resolves the verdict, and when fires reports
// the verdict applies, commits it, then runs the carried facts and syncs the
// rollout index. Malformed events resolve the zero verdict.
func runVerdict[D any](s *PRObjectService, ctx restate.ObjectContext, ev PREvent, resolve func(*PRState, PREvent) (D, error), fires func(D) bool, commit func(*PRState) error) (D, error) {
	var zero D
	if strings.TrimSpace(ev.Repo) == "" || ev.PRNumber <= 0 {
		return zero, nil
	}
	st, err := s.loadOrCreatePRState(ctx, ev)
	if err != nil {
		return zero, err
	}
	dec, err := resolve(st, ev)
	if err != nil || !fires(dec) {
		return dec, err
	}
	if err := commit(st); err != nil {
		return dec, err
	}
	s.runFacts(ctx, st, ev.Facts)
	s.afterCommit(ctx, st)
	return dec, nil
}

// commitConflictPublished records the published conflict SHA and the
// conflict row status, clears AutoMergeArmed so a subsequent synchronize can
// re-arm auto-merge, and persists them on apply.
func (s *PRObjectService) commitConflictPublished(ctx restate.ObjectContext, st *PRState, ev PREvent) error {
	out, err := RecordConflictPublished(st, ev)
	if err != nil || out.Disposition != DispositionApply {
		return err
	}
	st.ApplyRegistryConflict()
	st.AutoMergeArmed = false
	restate.Set(ctx, s.stateKey, st)
	return nil
}

// HandleCIRecovered is the merged CI-recovery verdict: when the Restate
// failure slots say the PR is CI-failed for the event head, it clears the
// recovered check (and the failed-CI SHA once no failed check remains),
// reopens the ci_failed row, commits, then publishes the recovery facts the event carries. A PR that is not CI-failed
// commits and publishes nothing.
func (s *PRObjectService) HandleCIRecovered(ctx restate.ObjectContext, ev PREvent) (CIRecoveryDecision, error) {
	return runVerdict(s, ctx, ev, ResolveCIRecovery,
		func(d CIRecoveryDecision) bool { return d.CIFailed },
		func(st *PRState) error {
			applyCIRecovered(st, ev)
			restate.Set(ctx, s.stateKey, st)
			forwardRecoveredAutoUpdate(ctx, st, ev)
			s.scheduleAutoMergeStallCheck(ctx, st)
			return nil
		})
}

// forwardRecoveredAutoUpdate re-triggers the open-PR auto-update cascade for
// an applied CI recovery that carries an auto-update policy (restate-owned
// check_run or workflow_run recoveries). Only PRObject knows the PR was
// CI-failed, so it owns the recovered-check trigger; RepoObject keys the
// effect on the PR head and check.
func forwardRecoveredAutoUpdate(ctx restate.ObjectContext, st *PRState, ev PREvent) {
	if ev.AutoUpdate == nil {
		return
	}
	restate.ObjectSend(ctx, prwire.RepoObjectServiceName, prwire.RepoObjectKey(st.Repo), prwire.RepoHandlerAutoUpdate).Send(RepoEvent{
		Repo: st.Repo, PRNumber: st.PRNumber, HeadSHA: ev.HeadSHA, CheckName: ev.CheckName,
		AutoUpdate: ev.AutoUpdate,
	})
}

// applyCIRecovered clears the recovered check and, once no failed check
// remains on the head, the failed-CI SHA, and reopens the ci_failed row.
func applyCIRecovered(st *PRState, ev PREvent) {
	if strings.TrimSpace(ev.CheckName) != "" {
		st.ClearFailedCheckRun(ev.HeadSHA, ev.CheckName)
	}
	if !st.HasActiveFailedCheckRuns(ev.HeadSHA) {
		st.ClearFailedCISHA()
	}
	st.ApplyRegistryRecovered(RegistryStatusCIFailed)
}

// resolveConflict clears the published conflict and reopens a conflict row.
func resolveConflict(st *PRState) {
	st.ClearConflictPublished()
	st.ApplyRegistryRecovered(RegistryStatusConflict)
}

// HandleMerged applies one merge event. A squash-merge push that arrives
// before pull_request.closed merges the PR on its merge SHA; the later
// closed event for the same merge SHA no longer changes state but still runs
// its carried facts: each merge event publishes its own merged fact (keyed
// on its own head SHA, so true redeliveries still dedupe). That
// closed event carries the real PR head, so it also repairs a head PRObject
// left stale by a missed synchronize (RecoverMergedHead). The first merge
// of an open PR applies on its merge SHA even when PRObject's head is stale
// (MergeDisposition) and adopts the carried head unless the PR already
// moved past it (MergeEventHead); synapse also sends it when a deploy
// commit lookup proves a merge whose webhooks were lost.
func (s *PRObjectService) HandleMerged(ctx restate.ObjectContext, ev PREvent) error {
	if strings.TrimSpace(ev.Repo) == "" || ev.PRNumber <= 0 {
		return nil
	}
	st, err := s.loadOrCreatePRState(ctx, ev)
	if err != nil {
		return err
	}
	if st.Terminal == TerminalMerged && ev.ReopenEpoch <= st.ReopenEpoch &&
		st.MergeSHA != "" && strings.EqualFold(st.MergeSHA, strings.TrimSpace(ev.MergeSHA)) {
		s.handleSameMerge(ctx, st, ev)
		return nil
	}
	ev, stale := st.MergeEventHead(ev)
	prev := st.HeadSHA
	return s.mutateEvent(ctx, ev, phaseMerge, "", func(st *PRState, _ *PREvent) {
		st.ClearFailedCISHA()
		st.MarkTerminal(TerminalMerged)
		st.ApplyRegistryMerged(ev.MergeSHA)
		if stale {
			noteMergedHeadRecovered(ctx, st, prev)
		}
	})
}

// handleSameMerge handles a merge event for the merge SHA the PR already
// merged on: it repairs a stale head the event corrects (persisted and
// indexed for RepoObject SHA routing) and runs the facts it carries unless the
// PR is already deployed.
func (s *PRObjectService) handleSameMerge(ctx restate.ObjectContext, st *PRState, ev PREvent) {
	before := snapshotIndexView(st)
	recovered := recoverMergedHead(ctx, st, ev)
	if recovered {
		restate.Set(ctx, s.stateKey, st)
		sendPRIndex(ctx, st, ev, indexLifecycle(before, snapshotIndexView(st)))
	}
	runFacts := len(ev.Facts) > 0 && st.Status != RegistryStatusDeployed
	if runFacts {
		s.runFacts(ctx, st, ev.Facts)
	}
	if recovered || runFacts {
		s.afterCommit(ctx, st)
	}
}

// mergeHeadRecoveredTotal counts stale heads of merged PRs repaired from a
// merge or deploy-phase event (RecoverMergedHead).
var mergeHeadRecoveredTotal = prometheus.NewCounter(prometheus.CounterOpts{
	Name: "prstate_merge_head_recovered_total",
	Help: "Merged PRs whose stale stored head PRObject replaced with the real head carried by a merge event or an applied deploy-phase event.",
})

func init() {
	registerCollector(mergeHeadRecoveredTotal)
}

// recoverMergedHead applies RecoverMergedHead to st and, when it moved the
// head, counts and logs the repair (noteMergedHeadRecovered). The caller persists st and sends the
// head change to RepoObject.
func recoverMergedHead(ctx context.Context, st *PRState, ev PREvent) bool {
	prev, ok := st.RecoverMergedHead(ev)
	if ok {
		noteMergedHeadRecovered(ctx, st, prev)
	}
	return ok
}

// noteMergedHeadRecovered counts and logs one merged stale head repair.
func noteMergedHeadRecovered(ctx context.Context, st *PRState, prev string) {
	mergeHeadRecoveredTotal.Inc()
	slog.WarnContext(ctx, "[prstate] merged stale head recovered", "pr", prwire.PRObjectKey(st.Repo, st.PRNumber),
		"stored", prev, "head", st.HeadSHA, "merge", st.MergeSHA)
}

// HandleClosed applies one close event dark.
func (s *PRObjectService) HandleClosed(ctx restate.ObjectContext, ev PREvent) error {
	return s.mutatePREvent(ctx, ev, func(st *PRState) {
		st.ClearFailedCISHA()
		st.DisarmDeployFailure()
		st.MarkTerminal(TerminalClosed)
		st.ApplyRegistryClosed()
	})
}

// HandleReopened applies one reopen event, reopens the registry row (clearing
// head-scoped state if the head moved while closed), and enables squash
// auto-merge on trusted non-draft PRs.
func (s *PRObjectService) HandleReopened(ctx restate.ObjectContext, ev PREvent) error {
	if strings.TrimSpace(ev.Repo) == "" || ev.PRNumber <= 0 {
		return nil
	}
	st, _, err := s.loadPRState(ctx, ev)
	if err != nil {
		return err
	}
	if st.ReopenDisposition(ev) != DispositionApply {
		return nil
	}
	before := snapshotIndexView(st)
	wasClosed := st.Terminal == TerminalClosed
	applyEventRow(st, ev)
	st.Reopen()
	st.ApplyRegistryReopened(before.head)
	if wasClosed {
		st.AutoMergeArmed = false
	}
	restate.Set(ctx, s.stateKey, st)
	if lifecycle := indexLifecycle(before, snapshotIndexView(st)); lifecycle != "" {
		sendPRIndex(ctx, st, ev, lifecycle)
	}
	s.runEriEffects(ctx, st, ev)
	s.runFacts(ctx, st, ev.Facts)
	s.afterCommit(ctx, st)
	if s.github != nil && !st.Terminal.Absorbing() {
		s.ensurePRAutoMerge(ctx, st)
	}
	return nil
}

// HandleReadyForReview enables squash auto-merge on a trusted non-draft PR
// when a draft PR is marked ready for review.
func (s *PRObjectService) HandleReadyForReview(ctx restate.ObjectContext, ev PREvent) error {
	if strings.TrimSpace(ev.Repo) == "" || ev.PRNumber <= 0 {
		return nil
	}
	st, _, err := s.loadPRState(ctx, ev)
	if err != nil {
		return err
	}
	if st.ApplyEvent(ev) != DispositionApply {
		return nil
	}
	if s.github != nil && !st.Terminal.Absorbing() {
		s.ensurePRAutoMerge(ctx, st)
	}
	return nil
}

// HandleAutoMergeDisarmed clears AutoMergeArmed when GitHub reports a
// bot-attributed or rule-violation auto-merge disable and schedules a delayed
// re-arm check so solo non-draft PRs do not stay stranded until a future
// synchronize event.
func (s *PRObjectService) HandleAutoMergeDisarmed(ctx restate.ObjectContext, ev PREvent) error {
	if strings.TrimSpace(ev.Repo) == "" || ev.PRNumber <= 0 {
		return nil
	}
	st, err := restate.Get[*PRState](ctx, s.stateKey)
	if err != nil {
		return err
	}
	if st == nil || st.Terminal.Absorbing() {
		return nil
	}
	if st.ApplyEvent(ev) != DispositionApply {
		return nil
	}
	st.AutoMergeArmed = false
	restate.Set(ctx, s.stateKey, st)
	s.scheduleAutoMergeRearm(ctx, st)
	return nil
}

// HandleOpened applies one pull_request opened event. The agent it carries
// comes only from the PR-body bot metadata, one of the three authoritative
// ownership sources, so it claims the owner instead of acting as a hint.
// The opened fact it carries publishes after the commit, followed by
// best-effort squash auto-merge enablement.
func (s *PRObjectService) HandleOpened(ctx restate.ObjectContext, ev PREvent) error {
	var committed *PRState
	if err := s.mutatePREvent(ctx, ev, func(st *PRState) {
		if agent := strings.TrimSpace(ev.Agent); agent != "" {
			st.ClaimOwner(agent)
		}
		committed = st
	}); err != nil {
		return err
	}
	if s.github != nil && committed != nil && !committed.Terminal.Absorbing() {
		s.ensurePRAutoMerge(ctx, committed)
	}
	return nil
}

// ensurePRAutoMerge enables squash auto-merge on GitHub for a trusted,
// non-draft, same-repo open PR that has not previously been armed. Once
// auto-merge is enabled (or observed already enabled), AutoMergeArmed is
// persisted so a deliberate disable or draft hold is never re-armed on
// subsequent synchronize or ready_for_review events. Failures are logged and
// never fail the webhook handler.
func (s *PRObjectService) ensurePRAutoMerge(ctx restate.ObjectContext, st *PRState) {
	if s.github == nil || st == nil || st.Terminal.Absorbing() || st.AutoMergeArmed {
		return
	}
	gh := journaledGitHub{ctx: ctx, gh: s.github}
	pr, gerr := gh.FetchPR(ctx, st.Repo, st.PRNumber)
	if gerr != nil {
		slog.WarnContext(ctx, "[prstate] fetch pr for auto-merge failed", "pr", prwire.PRObjectKey(st.Repo, st.PRNumber), "error", gerr)
		return
	}
	if pr.AutoMerge != nil {
		st.AutoMergeArmed = true
		restate.Set(ctx, s.stateKey, st)
		s.scheduleAutoMergeStallCheck(ctx, st)
		return
	}
	if !isAutoMergeEligiblePR(pr, st.Repo) {
		return
	}
	trusted := shouldEnablePRAutoMerge(pr, st.Repo, s.trustedBotLogins...)
	if !trusted && s.trustedBotLoginFn != nil {
		resolved, rErr := restate.Run(ctx, func(rc restate.RunContext) (string, error) {
			return strings.TrimSpace(s.trustedBotLoginFn(rc)), nil
		}, restate.WithName("resolve-trusted-bot-login"))
		if rErr != nil {
			slog.WarnContext(ctx, "[prstate] resolve trusted bot login failed", "pr", prwire.PRObjectKey(st.Repo, st.PRNumber), "error", rErr)
			return
		}
		if resolved != "" {
			trusted = shouldEnablePRAutoMerge(pr, st.Repo, resolved)
		}
	}
	if !trusted {
		return
	}
	if gerr := gh.EnableAutoMerge(ctx, pr.NodeID); gerr != nil {
		slog.WarnContext(ctx, "[prstate] enable pr auto-merge failed", "pr", prwire.PRObjectKey(st.Repo, st.PRNumber), "error", gerr)
		s.scheduleAutoMergeStallCheck(ctx, st)
		return
	}
	st.AutoMergeArmed = true
	restate.Set(ctx, s.stateKey, st)
	s.scheduleAutoMergeStallCheck(ctx, st)
}

func isAutoMergeEligiblePR(pr GitHubPR, repo string) bool {
	if !strings.EqualFold(strings.TrimSpace(pr.State), stateOpenGitHub) || pr.Merged || pr.Draft {
		return false
	}
	if strings.TrimSpace(pr.NodeID) == "" {
		return false
	}
	return pr.Head.Repo != nil && pr.Base.Repo != nil && githubapi.IsSameRepoPR(pr.Head.Repo.FullName, pr.Base.Repo.FullName, repo)
}

func shouldEnablePRAutoMerge(pr GitHubPR, repo string, extraTrustedLogins ...string) bool {
	if !isAutoMergeEligiblePR(pr, repo) {
		return false
	}
	owner, _, _ := strings.Cut(repo, "/")
	return githubapi.IsTrustedPRAuthor(pr.User.Login, pr.AuthorAssociation, owner, extraTrustedLogins...)
}

// HandleSelfRegistered applies synapse's pull_request self-registration
// (see PRState.ApplySelfRegistration). Synapse sends it carrying the
// resolved target, the title and the PR-body owner. It is neither opened (no owner claim on a tracked PR, no
// fact) nor a synchronize (the head only fills when empty, so a later
// HandleSynchronized still sees the head change and clears head-scoped
// state). The agent is the insert's owner seed, not a lifecycle hint, so it
// skips loadPRState's hint.
func (s *PRObjectService) HandleSelfRegistered(ctx restate.ObjectContext, ev PREvent) error {
	if strings.TrimSpace(ev.Repo) == "" || ev.PRNumber <= 0 {
		return nil
	}
	st, err := restate.Get[*PRState](ctx, s.stateKey)
	if err != nil {
		return err
	}
	if st == nil {
		st = NewPRState(ev.Repo, ev.PRNumber)
	}
	before := snapshotIndexView(st)
	if !st.ApplySelfRegistration(ev.Branch, ev.HeadSHA, ev.TargetID, ev.Title, ev.Agent) {
		return nil
	}
	restate.Set(ctx, s.stateKey, st)
	if lifecycle := indexLifecycle(before, snapshotIndexView(st)); lifecycle != "" {
		sendPRIndex(ctx, st, ev, lifecycle)
	}
	s.afterCommit(ctx, st)
	return nil
}

// synchronizeRecoveredTotal counts synchronizes that recovered a stale
// stored head (DispositionRecoverStale).
var synchronizeRecoveredTotal = prometheus.NewCounter(prometheus.CounterOpts{
	Name: "prstate_synchronize_recovered_total",
	Help: "Synchronizes PRObject applied although its stored head matched neither the event head nor its before SHA (a missed synchronize), moving the head last-write-wins.",
})

func init() {
	registerCollector(synchronizeRecoveredTotal)
}

// checkHeadRecoveredTotal counts lifecycle check events that adopted a
// GitHub-verified new head after a missed synchronize.
var checkHeadRecoveredTotal = prometheus.NewCounter(prometheus.CounterOpts{
	Name: "prstate_check_head_recovered_total",
	Help: "Lifecycle check events PRObject applied after GitHub confirmed their head as the PR live open head (a missed synchronize), adopting the head before the check mutation.",
})

// checkHeadStaleDroppedTotal counts lifecycle check events that stayed
// dropped after GitHub did not confirm their head.
var checkHeadStaleDroppedTotal = prometheus.NewCounter(prometheus.CounterOpts{
	Name: "prstate_check_head_stale_dropped_total",
	Help: "Lifecycle check events PRObject dropped stale after GitHub did not confirm their head.",
})

func init() {
	registerCollector(checkHeadRecoveredTotal)
	registerCollector(checkHeadStaleDroppedTotal)
}

// Check-driven head-recovery drop reasons. Bounded values only: they ride
// the journaled stale-drop log line.
const (
	checkStaleReasonFetchError       = "fetch_error"
	checkStaleReasonIdentityMismatch = "identity_mismatch"
)

// HandleSynchronized advances the PR head on a synchronize under the
// BeforeSHA compare-and-set guard (recovering a stale stored head, see
// SynchronizeDisposition) and applies the UpdatePRSync row transition. The
// new head is indexed for RepoObject SHA routing.
func (s *PRObjectService) HandleSynchronized(ctx restate.ObjectContext, ev PREvent) error {
	if strings.TrimSpace(ev.Repo) == "" || ev.PRNumber <= 0 {
		return nil
	}
	st, err := s.loadOrCreatePRState(ctx, ev)
	if err != nil {
		return err
	}
	disp := st.SynchronizeDisposition(ev)
	if disp != DispositionApply && disp != DispositionRecoverStale {
		return nil
	}
	before := snapshotIndexView(st)
	prevHead := st.HeadSHA
	wasConflict := st.Status == RegistryStatusConflict
	if disp == DispositionRecoverStale {
		synchronizeRecoveredTotal.Inc()
		slog.WarnContext(ctx, "[prstate] synchronize recovered stale head", "pr", prwire.PRObjectKey(st.Repo, st.PRNumber),
			"stored", prevHead, "before", strings.TrimSpace(ev.BeforeSHA), "head", strings.TrimSpace(ev.HeadSHA))
	}
	st.SetHead(ev.HeadSHA)
	st.ApplyRegistrySync(prevHead, st.HeadSHA)
	if wasConflict {
		// A synchronize resolves a stored conflict itself: only PRObject
		// knows the row was in conflict, so the synapse edge never sends a
		// follow-up HandleConflictResolved.
		resolveConflict(st)
		st.AutoMergeArmed = false
	}
	st.DisarmDeployFailure()
	st.ApplyIdentity(ev.Branch, ev.Title)
	restate.Set(ctx, s.stateKey, st)
	if lifecycle := indexLifecycle(before, snapshotIndexView(st)); lifecycle != "" {
		sendPRIndex(ctx, st, ev, lifecycle)
	}
	s.runFacts(ctx, st, ev.Facts)
	s.afterCommit(ctx, st)
	if s.github != nil && !st.Terminal.Absorbing() {
		s.ensurePRAutoMerge(ctx, st)
	}
	return nil
}

// HandleDeployFailed applies one deploy failure: the PR (re-)enters
// deploy_failed with the newest banner. Merged PRs apply it.
func (s *PRObjectService) HandleDeployFailed(ctx restate.ObjectContext, ev PREvent) error {
	return s.mutateRolloutEvent(ctx, ev, prwire.PRHandlerDeployFailed, func(st *PRState) {
		st.DisarmDeployFailure()
		st.ApplyRegistryDeployFailed(ev.Banner)
	})
}

// HandleCheckStatus applies a check-run event row and publishes the
// check_updated fact it carries; Vanadis records the check state from that
// fact. Synapse sends it for pending and passed check runs, never for gate
// aggregators. Merged PRs apply it; closed PRs absorb it.
func (s *PRObjectService) HandleCheckStatus(ctx restate.ObjectContext, ev PREvent) error {
	return s.mutateDeployEvent(ctx, ev, nil)
}

// HandleDeploySuccess is the merged deploy_success verdict: one exclusive
// invocation resolves the publish decision from the deploy_dispatch key,
// commits it plus the deployed row status, then
// publishes the deploy_success facts the event carries.
func (s *PRObjectService) HandleDeploySuccess(ctx restate.ObjectContext, ev PREvent) (DeployDispatchDecision, error) {
	if dropped, err := s.dropUntrackedEvent(ctx, ev, prwire.PRHandlerDeploySuccess); dropped || err != nil {
		return DeployDispatchDecision{}, err
	}
	dec, err := runVerdict(s, ctx, ev, ResolveDeployDispatchDecision,
		func(d DeployDispatchDecision) bool { return d.ShouldPublish },
		func(st *PRState) error {
			return s.commitDeploySuccess(ctx, st, ev)
		})
	if err != nil || dec.ShouldPublish || !ev.Sweep || dec.Disposition != DispositionApply {
		return dec, err
	}
	st, err := s.loadOrCreatePRState(ctx, ev)
	if err != nil {
		return dec, err
	}
	if len(st.ReleaseWorkflows) > 0 && !st.allReleaseWorkflowsComplete(ev.JobName) {
		if len(st.KustomizationRequests) > 0 {
			st.MarkKustomizationsDeployed(sortedRequestNames(st.KustomizationRequests))
		}
		st.RolloutPollActive = false
		restate.Set(ctx, s.stateKey, st)
		s.afterCommit(ctx, st)
	}
	return dec, nil
}

// commitDeploySuccess records the deploy_dispatch key and the deployed row
// status, disarms any pending deploy-failure deadline, and
// persists them on apply. A first record indexes the PR as deployed.
func (s *PRObjectService) commitDeploySuccess(ctx restate.ObjectContext, st *PRState, ev PREvent) error {
	before := snapshotIndexView(st)
	out, err := RecordDeployPublished(st, ev)
	if err != nil || out.Disposition != DispositionApply {
		return err
	}
	if st.Terminal == TerminalMerged && st.HeadSHA != before.head {
		noteMergedHeadRecovered(ctx, st, before.head)
	}
	// Only a watcher-tracked rollout flips the row: it records the completed
	// Kustomization and clears deploy_success_pending, while direct alert and
	// sync deploys never touch the registry status.
	if ev.Sweep {
		if len(st.KustomizationRequests) > 0 {
			st.MarkKustomizationsDeployed(sortedRequestNames(st.KustomizationRequests))
		}
		st.Status = RegistryStatusDeployed
		st.Banner = ""
		st.DeploySuccessPending = false
		st.RolloutPollActive = false
	} else if len(st.KustomizationRequests) > 0 {
		st.MarkKustomizationsDeployed([]string{ev.JobName})
		if st.Status == RegistryStatusDeployed {
			st.AckDeploySuccess()
		}
	}
	st.DisarmDeployFailure()
	restate.Set(ctx, s.stateKey, st)
	sendPRIndex(ctx, st, ev, IndexDeployed)
	return nil
}

// Register is the request-response PR register: it fences the existing
// owner (authorizeExistingPROwner), resolves the headless target (request
// snowflake, stored target, system-channel fallback), applies the
// RegisterPR upsert to state, and returns the resolved target ID. Invalid
// requests and bad targets fail terminally with 400, an owner mismatch
// with 409, so no retry repeats them.
func (s *PRObjectService) Register(ctx restate.ObjectContext, req RegisterRequest) (RegisterResponse, error) {
	repo := strings.TrimSpace(req.Repo)
	st, err := restate.Get[*PRState](ctx, s.stateKey)
	if err != nil {
		return RegisterResponse{}, err
	}
	if st == nil {
		st = NewPRState(repo, req.PRNumber)
	}
	verdict, targetID := st.ResolveRegister(req)
	switch verdict {
	case RegisterOK:
	case RegisterOwnerMismatch:
		return RegisterResponse{}, restate.ToTerminalError(errRegisterOwnerMismatch, restate.WithErrorCode(409))
	case RegisterBadTarget:
		return RegisterResponse{}, restate.ToTerminalError(errRegisterBadTarget, restate.WithErrorCode(400))
	default:
		return RegisterResponse{}, restate.ToTerminalError(errRegisterInvalid, restate.WithErrorCode(400))
	}
	before := snapshotIndexView(st)
	st.ApplyRegister(req, targetID)
	restate.Set(ctx, s.stateKey, st)
	if lifecycle := indexLifecycle(before, snapshotIndexView(st)); lifecycle != "" {
		sendPRIndex(ctx, st, PREvent{Repo: repo, PRNumber: req.PRNumber, Branch: st.Branch}, lifecycle)
	}
	s.afterCommit(ctx, st)
	return RegisterResponse{TargetID: targetID, Agent: st.OwnerAgent(), Status: st.RegistryStatus()}, nil
}

// Register error causes, wrapped as terminal errors.
var (
	errRegisterInvalid       = errors.New("prstate: register requires repo, pr_number, branch and head_sha")
	errRegisterOwnerMismatch = errors.New("prstate: register caller is not authorized for the existing owner")
	errRegisterBadTarget     = errors.New("prstate: target_id must be a valid Discord snowflake (17-20 digits)")
)

// DeployViewRequest is the empty GetDeployView input; the object key names
// the PR.
type DeployViewRequest struct{}

// DeployViewOf renders the deploy read model of st. HasExpectedDeployJobs
// mirrors the registry HasExpectedDeployJobs query: recorded jobs, deployed
// jobs, or a deploying/deployed status.
func DeployViewOf(st *PRState) DeployView {
	if st == nil || st.Untracked() {
		return DeployView{}
	}
	return DeployView{
		Found: true, Repo: st.Repo, PRNumber: st.PRNumber, Status: st.RegistryStatus(), Branch: st.Branch,
		HeadSHA: st.HeadSHA, MergeSHA: st.MergeSHA, TargetID: st.TargetID, Agent: st.OwnerAgent(),
		Jobs: slices.Clone(st.Jobs), DeployedJobs: slices.Clone(st.DeployedJobs),
		KustomizationRequests: cloneRequests(st.KustomizationRequests), DeployedKustomizations: slices.Clone(st.DeployedKustomizations),
		DeploySuccessPending: st.DeploySuccessPending,
		HasExpectedDeployJobs: len(st.Jobs) > 0 || len(st.DeployedJobs) > 0 || len(st.ReleaseWorkflows) > 0 ||
			statusIn(st.RegistryStatus(), RegistryStatusDeploying, RegistryStatusDeployed),
	}
}

func cloneRequests(in map[string]KustomizationRequest) map[string]KustomizationRequest {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]KustomizationRequest, len(in))
	maps.Copy(out, in)
	return out
}

// GetDeployView returns the PR's deploy read model. It never takes the
// exclusive lock and never writes.
func (s *PRObjectService) GetDeployView(ctx restate.ObjectSharedContext, _ DeployViewRequest) (DeployView, error) {
	st, err := restate.Get[*PRState](ctx, s.stateKey)
	if err != nil {
		return DeployView{}, err
	}
	return DeployViewOf(st), nil
}

// HandleMainAdvanced is the one-way target of RepoObject main-push fan-out.
// It applies the event to the PR row; the per-PR updated-for-main flag lives
// in RepoState and RepoObject clears it itself on a new main push.
func (s *PRObjectService) HandleMainAdvanced(ctx restate.ObjectContext, ev PREvent) error {
	return s.applyPREvent(ctx, ev)
}

// RepoObjectService is the RepoObject Virtual Object. Each handler builds
// RepoHandlers over this invocation's Restate K/V and Restate one-way sends,
// so the logic in handlers_repo.go is the single implementation. RepoObject
// touches only its own repo-keyed state and reaches PRObject only through
// one-way sends. Malformed input fails terminally instead of retrying.
type RepoObjectService struct {
	stateKey   string
	github     GitHubEffector
	kube       KubeEffector
	retryDelay time.Duration
}

// NewRepoObjectService builds the single RepoObject service.
func NewRepoObjectService() *RepoObjectService {
	return &RepoObjectService{stateKey: repoObjectStateKey, retryDelay: DefaultRepoEffectRetryDelay}
}

// ServiceName returns the single RepoObject service name for every agent.
// Nil-safe so the registrar never panics on a zero service.
func (*RepoObjectService) ServiceName() string {
	return prwire.RepoObjectServiceName
}

// handlers wires RepoHandlers to this object's K/V, one-way sends and
// delayed self-sends. Every argument is a non-nil value, so
// NewRepoHandlers cannot fail here; a failure is a wiring bug and panics.
func (s *RepoObjectService) handlers(ctx restate.ObjectContext) *RepoHandlers {
	h, err := NewRepoHandlers(restateRepoStore{ctx: ctx, key: s.stateKey}, restatePRSender{ctx: ctx}, restateSelfScheduler{ctx: ctx})
	if err != nil {
		panic(err)
	}
	return h.WithGitHub(journaled(ctx, s.github)).WithKube(journaledKubeFor(ctx, s.kube))
}

// terminalOnInvalid converts malformed-input errors to terminal errors so
// Restate does not retry what no retry can fix.
func terminalOnInvalid(err error) error {
	if errors.Is(err, ErrInvalidRepoEvent) {
		return restate.ToTerminalError(err, restate.WithErrorCode(400))
	}
	return err
}

// HandleMainPush records one main push SHA and fans a main-advanced send out
// to every open PR. Duplicate pushes persist nothing.
func (s *RepoObjectService) HandleMainPush(ctx restate.ObjectContext, ev RepoEvent) error {
	return terminalOnInvalid(s.handlers(ctx).HandleMainPush(ctx, ev))
}

// HandlePRIndex applies one PRObject index update.
func (s *RepoObjectService) HandlePRIndex(ctx restate.ObjectContext, ev PRIndexEvent) error {
	return terminalOnInvalid(s.handlers(ctx).HandlePRIndex(ctx, ev))
}

// HandleCheckRunBySHA routes one check_run event by head SHA.
func (s *RepoObjectService) HandleCheckRunBySHA(ctx restate.ObjectContext, ev SHAEvent) error {
	return s.routeBySHA(ctx, SHAKindCheckRun, ev)
}

// HandleWorkflowRunBySHA routes one workflow_run event by head SHA.
func (s *RepoObjectService) HandleWorkflowRunBySHA(ctx restate.ObjectContext, ev SHAEvent) error {
	return s.routeBySHA(ctx, SHAKindWorkflowRun, ev)
}

// HandlePushBySHA routes one push event by commit SHA (for example a
// squash-merge push that carries no PR number).
func (s *RepoObjectService) HandlePushBySHA(ctx restate.ObjectContext, ev SHAEvent) error {
	return s.routeBySHA(ctx, SHAKindPush, ev)
}

func (s *RepoObjectService) routeBySHA(ctx restate.ObjectContext, kind string, ev SHAEvent) error {
	out, err := s.handlers(ctx).RouteBySHA(ctx, kind, ev)
	if err != nil {
		return terminalOnInvalid(err)
	}
	if out.Held {
		slog.InfoContext(ctx, "[prstate] RepoObject held SHA event until indexed", "repo", strings.TrimSpace(ev.Repo), "sha", ev.SHA, "kind", kind, "handler", ev.Handler, "held_id", out.HeldID)
	}
	for _, dropped := range out.Evicted {
		slog.WarnContext(ctx, "[prstate] RepoObject evicted held SHA event at capacity", "repo", strings.TrimSpace(ev.Repo), "sha", dropped.Event.SHA, "kind", dropped.Kind, "handler", dropped.Event.Handler, "held_id", dropped.ID)
	}
	return nil
}

// HandleHeldReplay is the delayed self-send that replays held events once
// their SHA is indexed.
func (s *RepoObjectService) HandleHeldReplay(ctx restate.ObjectContext, req HeldReplayRequest) error {
	return terminalOnInvalid(s.handlers(ctx).ReplayHeld(ctx, restate.Key(ctx), req.SHA))
}

// HandleHeldExpiry is the delayed self-send that drops one held event that
// never resolved.
func (s *RepoObjectService) HandleHeldExpiry(ctx restate.ObjectContext, req HeldExpiryRequest) error {
	repo := restate.Key(ctx)
	dropped, err := s.handlers(ctx).ExpireHeld(ctx, repo, req.ID)
	if err != nil {
		return terminalOnInvalid(err)
	}
	if dropped {
		slog.WarnContext(ctx, "[prstate] RepoObject expired unresolved held SHA event", "repo", repo, "held_id", req.ID)
	}
	return nil
}

// ResolveSHARequest is the single-input SHA lookup request. Restate handlers
// accept at most one input parameter, so repo and SHA ride one struct.
type ResolveSHARequest struct {
	Repo string `json:"repo"`
	SHA  string `json:"sha"`
}

// ResolvePRBySHA resolves a commit SHA through the durable RepoObject index
// (newest claim wins). It is a shared, read-only handler: it never takes the
// exclusive lock and never writes.
func (s *RepoObjectService) ResolvePRBySHA(ctx restate.ObjectSharedContext, req ResolveSHARequest) (ResolveSHAResponse, error) {
	st, err := restate.Get[*RepoState](ctx, s.stateKey)
	if err != nil {
		return ResolveSHAResponse{}, err
	}
	entry, ok := st.ResolveSHA(req.SHA)
	if !ok {
		return ResolveSHAResponse{}, nil
	}
	return ResolveSHAResponse{PRNumber: entry.PRNumber, Branch: entry.Branch, Found: true}, nil
}

// restateRepoStore binds RepoStateStore to this invocation's Restate K/V.
// The object key already scopes the slot, so the repo argument is unused.
type restateRepoStore struct {
	ctx restate.ObjectContext
	key string
}

func (s restateRepoStore) LoadRepo(string) (*RepoState, error) {
	st, err := restate.Get[*RepoState](s.ctx, s.key)
	if err != nil {
		return nil, err
	}
	return st, nil
}

func (s restateRepoStore) SaveRepo(st *RepoState) {
	restate.Set(s.ctx, s.key, st)
}

// restatePRSender binds PRSender to a journaled one-way ObjectSend.
type restatePRSender struct {
	ctx restate.ObjectContext
}

func (s restatePRSender) SendPR(_ context.Context, handler string, ev PREvent) error {
	restate.ObjectSend(s.ctx, prwire.PRObjectServiceName, prwire.PRObjectKey(ev.Repo, ev.PRNumber), handler).Send(ev)
	return nil
}

func (s restatePRSender) SendRawPR(_ context.Context, repo string, prNumber int, handler string, payload any) error {
	restate.ObjectSend(s.ctx, prwire.PRObjectServiceName, prwire.PRObjectKey(repo, prNumber), handler).Send(payload)
	return nil
}

// restateSelfScheduler binds RepoSelfScheduler to delayed one-way
// ObjectSends back to this RepoObject.
type restateSelfScheduler struct {
	ctx restate.ObjectContext
}

func (s restateSelfScheduler) ScheduleHeldReplay(_ context.Context, repo, sha string, delay time.Duration) error {
	restate.ObjectSend(s.ctx, prwire.RepoObjectServiceName, prwire.RepoObjectKey(repo), prwire.RepoHandlerHeldReplay).Send(HeldReplayRequest{SHA: sha}, restate.WithDelay(delay))
	return nil
}

func (s restateSelfScheduler) ScheduleHeldExpiry(_ context.Context, repo string, id uint64, delay time.Duration) error {
	restate.ObjectSend(s.ctx, prwire.RepoObjectServiceName, prwire.RepoObjectKey(repo), prwire.RepoHandlerHeldExpiry).Send(HeldExpiryRequest{ID: id}, restate.WithDelay(delay))
	return nil
}

// RegisterPRStateServices binds the dark PRObject and RepoObject services
// beside Build and BuildRouter on srv. Nil services get dark defaults; a nil
// server skips binding and returns the effective services for hermetic use.
// It panics on duplicate service names exactly like every other Bind, so a
// name collision with Build or BuildRouter fails fast at startup.
func RegisterPRStateServices(srv *server.Restate, pr *PRObjectService, repo *RepoObjectService) (*PRObjectService, *RepoObjectService) {
	if pr == nil {
		pr = NewPRObjectService()
	}
	if repo == nil {
		repo = NewRepoObjectService()
	}
	if srv != nil {
		router := NewPRDeployRouterService().WithKube(pr.kube)
		if pub, ok := pr.facts.(FluxTriggerPublisher); ok {
			router.WithFluxTriggerPublisher(pub)
		}
		srv.Bind(restate.Reflect(pr)).Bind(restate.Reflect(repo)).Bind(restate.Reflect(router))
	}
	return pr, repo
}
