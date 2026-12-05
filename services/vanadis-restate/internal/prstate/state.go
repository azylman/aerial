package prstate

// Pure state transitions. Every function below is a deterministic transition
// over PRState/RepoState with no I/O, no clocks, and no Restate calls, so
// PRObject and RepoObject handlers journal them directly: per-SHA check
// failures (RecordFailedCheckRunDetailed returns emit/was-active/ever-failed
// and resets on a head change), the generation-scoped effect keys that dedupe every effect, and
// the RepoObject durable SHA index whose newest claim wins an ambiguous SHA.

import (
	"slices"
	"sort"
	"strings"

	"github.com/azylman/aerial/pkg/prwire"
)

// FailedCheckState is the frozen nested per-SHA check failure shape:
// headSHA, everFailed, activeFailed, roboRevActiveFailed.
type FailedCheckState struct {
	HeadSHA             string
	EverFailed          map[string]bool
	ActiveFailed        map[string]bool
	RoboRevActiveFailed bool
}

// PRState is the Restate-owned per-PR state. It replaces the in-memory
// StateTracker maps for one PR with a single serializable struct.
type PRState struct {
	Repo     string
	PRNumber int
	Agent    string
	HeadSHA  string
	// PriorHeads is the bounded ring (oldest first, at most MaxPriorHeads)
	// of heads this PR moved past. A synchronize whose head is in it is a
	// late redelivery; any other mismatched synchronize recovers the head.
	// State serialized before the field existed decodes it empty.
	PriorHeads        []string
	GateGeneration    uint64
	ReopenEpoch       uint64
	Terminal          TerminalState
	Checks            FailedCheckState
	FailedCISHA       string
	ConflictPublished string
	DispatchedEffects map[string]bool

	// Registry row: the per-PR registry fields PRObject owns. See
	// registry_state.go for the transitions.
	Registered             bool
	Branch                 string
	MergeSHA               string
	TargetID               string
	Title                  string
	Status                 string
	Jobs                   []string
	StartedJobs            []string
	DeployedJobs           []string
	JobStates              map[string]string
	KustomizationRequests  map[string]KustomizationRequest
	DeployedKustomizations []string
	DeploySuccessPending   bool
	BuildMetadata          *BuildMetadata
	Banner                 string

	// PendingDeployFailure is the armed deploy-failure deadline for a
	// restate-owned deploy attempt that failed; DeployFailureSeq numbers
	// the deadlines so a stale timer never fires a newer attempt.
	PendingDeployFailure *PendingDeployFailure
	DeployFailureSeq     uint64

	// ReadinessRetries numbers the accepted readiness retries, so each
	// operator retry re-requests its reconcile under its own effect key
	// without minting a generation.
	ReadinessRetries uint64

	// RolloutIndexed is the rollout-index membership last sent for this PR
	// (InRollout); RolloutIndexSeq numbers those sends so the index drops a
	// reordered older one.
	RolloutIndexed  bool
	RolloutIndexSeq uint64

	// AutoMergeArmed records that auto-merge has already been enabled (or
	// observed enabled) on this PR so a deliberate disable or draft hold is
	// not re-armed on later synchronize or ready_for_review events.
	AutoMergeArmed bool

	// AutoMergeStallCheckSeq debounces delayed auto-merge stall checks so
	// only the latest qualifying check/approval/arming timer hits GitHub.
	AutoMergeStallCheckSeq uint64
}

// NewPRState returns an empty PR state for repo#prNumber.
func NewPRState(repo string, prNumber int) *PRState {
	return &PRState{
		Repo:     strings.TrimSpace(repo),
		PRNumber: prNumber,
		Checks: FailedCheckState{
			EverFailed:   make(map[string]bool),
			ActiveFailed: make(map[string]bool),
		},
		DispatchedEffects: make(map[string]bool),
	}
}

// ClaimOwner sets the owning agent from an authoritative source: register
// or PR-body bot metadata on opened. A blank
// agent never clears a stored owner. Returns true when the owner changed.
func (s *PRState) ClaimOwner(agent string) bool {
	agent = strings.TrimSpace(agent)
	if s == nil || agent == "" || s.Agent == agent {
		return false
	}
	s.Agent = agent
	return true
}

// ApplyAgentHint fills the owner from a lifecycle event's agent hint only
// when no owner is stored; a hint never overwrites an existing owner.
// Returns true when the hint was adopted.
func (s *PRState) ApplyAgentHint(agent string) bool {
	if s == nil || strings.TrimSpace(s.Agent) != "" {
		return false
	}
	return s.ClaimOwner(agent)
}

// OwnerAgent returns the stored owner, falling back to DefaultAgent when no
// owner has been claimed or hinted yet.
func (s *PRState) OwnerAgent() string {
	if s == nil || strings.TrimSpace(s.Agent) == "" {
		return DefaultAgent
	}
	return s.Agent
}

// RecordFailedCISHA records the failed CI head SHA. Returns true when the SHA
// is newly recorded or changed.
func (s *PRState) RecordFailedCISHA(headSHA string) bool {
	headSHA = strings.TrimSpace(headSHA)
	if s == nil || s.Repo == "" || s.PRNumber <= 0 || headSHA == "" || prwire.IsZeroSHA(headSHA) {
		return false
	}
	if strings.EqualFold(s.FailedCISHA, headSHA) {
		return false
	}
	s.FailedCISHA = headSHA
	s.SetHead(headSHA)
	return true
}

// MaxPriorHeads bounds PRState.PriorHeads.
const MaxPriorHeads = 20

// SetHead moves HeadSHA to head. A different non-empty head it leaves
// behind joins the PriorHeads ring (oldest dropped past MaxPriorHeads), and
// the new head leaves the ring, so a force-push back to an earlier head is
// current again rather than stale.
func (s *PRState) SetHead(head string) {
	head = strings.TrimSpace(head)
	prev := strings.TrimSpace(s.HeadSHA)
	s.HeadSHA = head
	if head != "" {
		s.PriorHeads = slices.DeleteFunc(s.PriorHeads, func(h string) bool { return strings.EqualFold(h, head) })
	}
	if prev == "" || strings.EqualFold(prev, head) {
		return
	}
	s.PriorHeads = append(s.PriorHeads, prev)
	if n := len(s.PriorHeads); n > MaxPriorHeads {
		s.PriorHeads = slices.Clone(s.PriorHeads[n-MaxPriorHeads:])
	}
}

// HasPriorHead reports whether head is one this PR already moved past.
func (s *PRState) HasPriorHead(head string) bool {
	head = strings.TrimSpace(head)
	return s != nil && head != "" && slices.ContainsFunc(s.PriorHeads, func(h string) bool { return strings.EqualFold(h, head) })
}

// HasFailedCISHA reports whether a failed CI SHA is recorded; a non-empty
// query must match the recorded SHA.
func (s *PRState) HasFailedCISHA(headSHA string) bool {
	if s == nil || s.PRNumber <= 0 || s.FailedCISHA == "" {
		return false
	}
	if clean := strings.TrimSpace(headSHA); clean != "" {
		return strings.EqualFold(s.FailedCISHA, clean)
	}
	return true
}

// IsCIFailedForSHA reports whether the PR is CI-failed for the given head
// SHA from the Restate-owned failure slots. It mirrors the registry
// ci_failed status: a recorded failed-CI SHA or any active failed check run
// on the queried head. An empty query matches any recorded failure; a zero
// SHA never matches.
func (s *PRState) IsCIFailedForSHA(headSHA string) bool {
	if s == nil || s.PRNumber <= 0 {
		return false
	}
	if clean := strings.TrimSpace(headSHA); clean != "" {
		if prwire.IsZeroSHA(clean) {
			return false
		}
		if s.HasFailedCISHA(clean) {
			return true
		}
		return s.HasActiveFailedCheckRuns(clean)
	}
	return s.HasFailedCISHA("") || s.HasActiveFailedCheckRuns(s.Checks.HeadSHA)
}

// ClearFailedCISHA clears the PR's CI failure and conflict tracking: the
// failed CI SHA, every per-check failure, and the conflict-published SHA.
func (s *PRState) ClearFailedCISHA() {
	if s == nil {
		return
	}
	s.FailedCISHA = ""
	s.Checks = FailedCheckState{
		EverFailed:   make(map[string]bool),
		ActiveFailed: make(map[string]bool),
	}
	s.ConflictPublished = ""
}

// RecordFailedCheckRunDetailed records a check failure into the granular
// tracker and returns (emitAdditional, wasActive, hadPriorEverFailed). A head
// SHA change resets the nested shape before recording.
func (s *PRState) RecordFailedCheckRunDetailed(headSHA, checkName string) (emitAdditional, wasActive, hadPriorEverFailed bool) {
	normHeadSHA := strings.TrimSpace(headSHA)
	normCheck := prwire.CanonicalFailedCheckKey(checkName)
	if s == nil || s.PRNumber <= 0 || normHeadSHA == "" || prwire.IsZeroSHA(normHeadSHA) || normCheck == "" {
		return false, false, false
	}
	if s.Checks.EverFailed == nil {
		s.Checks.EverFailed = make(map[string]bool)
	}
	if s.Checks.ActiveFailed == nil {
		s.Checks.ActiveFailed = make(map[string]bool)
	}
	if !strings.EqualFold(s.Checks.HeadSHA, normHeadSHA) {
		s.Checks.HeadSHA = normHeadSHA
		s.Checks.EverFailed = make(map[string]bool)
		s.Checks.ActiveFailed = make(map[string]bool)
		s.Checks.RoboRevActiveFailed = false
	}
	hadPriorFailure := len(s.Checks.EverFailed) > 0 || s.Checks.RoboRevActiveFailed
	if prwire.IsRoboRevCheck(checkName) {
		wasActive = s.Checks.RoboRevActiveFailed
		hadPriorEverFailed = s.Checks.EverFailed["roborev"]
		s.Checks.EverFailed["roborev"] = true
		s.Checks.RoboRevActiveFailed = true
		return hadPriorFailure && !wasActive, wasActive, hadPriorEverFailed
	}
	wasActive = s.Checks.ActiveFailed[normCheck]
	hadPriorEverFailed = s.Checks.EverFailed[normCheck]
	s.Checks.EverFailed[normCheck] = true
	s.Checks.ActiveFailed[normCheck] = true
	return hadPriorFailure && !wasActive, wasActive, hadPriorEverFailed
}

// ClearFailedCheckRun clears one active failure and reports whether an active
// entry was cleared.
func (s *PRState) ClearFailedCheckRun(headSHA, checkName string) bool {
	if prwire.CanonicalFailedCheckKey(checkName) == "" {
		return false
	}
	if s == nil || !strings.EqualFold(s.Checks.HeadSHA, strings.TrimSpace(headSHA)) {
		return false
	}
	if prwire.IsRoboRevCheck(checkName) {
		was := s.Checks.RoboRevActiveFailed
		s.Checks.RoboRevActiveFailed = false
		return was
	}
	normCheck := prwire.CanonicalFailedCheckKey(checkName)
	was := s.Checks.ActiveFailed[normCheck]
	delete(s.Checks.ActiveFailed, normCheck)
	return was
}

// HasActiveFailedCheckRuns reports whether any check failure is active for headSHA.
func (s *PRState) HasActiveFailedCheckRuns(headSHA string) bool {
	normHeadSHA := strings.TrimSpace(headSHA)
	if s == nil || s.PRNumber <= 0 || normHeadSHA == "" || prwire.IsZeroSHA(normHeadSHA) {
		return false
	}
	if !strings.EqualFold(s.Checks.HeadSHA, normHeadSHA) {
		return false
	}
	return s.Checks.RoboRevActiveFailed || len(s.Checks.ActiveFailed) > 0
}

// HasActiveRoboRevFailure reports whether a roborev failure is active.
func (s *PRState) HasActiveRoboRevFailure(headSHA string) bool {
	normHeadSHA := strings.TrimSpace(headSHA)
	if s == nil || s.PRNumber <= 0 || normHeadSHA == "" || prwire.IsZeroSHA(normHeadSHA) {
		return false
	}
	if !strings.EqualFold(s.Checks.HeadSHA, normHeadSHA) {
		return false
	}
	return s.Checks.RoboRevActiveFailed
}

// HasActiveCheckRun reports whether checkName is an active failure for headSHA.
func (s *PRState) HasActiveCheckRun(headSHA, checkName string) bool {
	if prwire.CanonicalFailedCheckKey(checkName) == "" {
		return false
	}
	if s == nil || !strings.EqualFold(s.Checks.HeadSHA, strings.TrimSpace(headSHA)) {
		return false
	}
	if prwire.IsRoboRevCheck(checkName) {
		return s.Checks.RoboRevActiveFailed
	}
	return s.Checks.ActiveFailed[prwire.CanonicalFailedCheckKey(checkName)]
}

// WouldRecoverCIFromCheck reports whether passing checkName on headSHA clears
// all remaining active failures for headSHA so the PR transitions from
// CI-failed to recovered. It is a pure read and mutates nothing.
func (s *PRState) WouldRecoverCIFromCheck(headSHA, checkName string) bool {
	if !s.IsCIFailedForSHA(headSHA) {
		return false
	}
	normHead := strings.TrimSpace(headSHA)
	if !s.HasActiveFailedCheckRuns(normHead) {
		return true
	}
	normCheck := prwire.CanonicalFailedCheckKey(checkName)
	if normCheck == "" {
		return false
	}
	if prwire.IsRoboRevCheck(checkName) {
		return s.Checks.RoboRevActiveFailed && len(s.Checks.ActiveFailed) == 0
	}
	if s.Checks.RoboRevActiveFailed {
		return false
	}
	return len(s.Checks.ActiveFailed) == 1 && s.Checks.ActiveFailed[normCheck]
}

// HasEverFailedCheckRun reports whether checkName ever failed on headSHA.
func (s *PRState) HasEverFailedCheckRun(headSHA, checkName string) bool {
	normHeadSHA := strings.TrimSpace(headSHA)
	normCheck := prwire.CanonicalFailedCheckKey(checkName)
	if s == nil || s.PRNumber <= 0 || normHeadSHA == "" || prwire.IsZeroSHA(normHeadSHA) || normCheck == "" {
		return false
	}
	if !strings.EqualFold(s.Checks.HeadSHA, normHeadSHA) {
		return false
	}
	return s.Checks.EverFailed[normCheck]
}

// MarkConflictPublished records a conflict lifecycle publication for the SHA.
func (s *PRState) MarkConflictPublished(headSHA string) {
	normHeadSHA := strings.TrimSpace(headSHA)
	if s == nil || s.PRNumber <= 0 || normHeadSHA == "" {
		return
	}
	s.ConflictPublished = normHeadSHA
}

// WasConflictPublished reports whether a conflict event was published for the
// PR and head SHA.
func (s *PRState) WasConflictPublished(headSHA string) bool {
	if s == nil || s.PRNumber <= 0 || s.ConflictPublished == "" {
		return false
	}
	clean := strings.TrimSpace(headSHA)
	if clean == "" {
		return false
	}
	return strings.EqualFold(s.ConflictPublished, clean)
}

// ClearConflictPublished removes the conflict publication record.
func (s *PRState) ClearConflictPublished() {
	if s == nil {
		return
	}
	s.ConflictPublished = ""
}

// RecordKustomizationRequests starts a new gate generation: it bumps
// GateGeneration and clears every journaled effect key so effects re-fire
// exactly once per generation. This is the ONLY transition that mints a
// generation or clears effect keys.
func (s *PRState) RecordKustomizationRequests() uint64 {
	if s == nil {
		return 0
	}
	s.GateGeneration++
	s.DispatchedEffects = make(map[string]bool)
	return s.GateGeneration
}

// EffectKeyFor builds the generation-scoped journaled key for one effect.
func (s *PRState) EffectKeyFor(kind, headSHA, jobName, checkName string) EffectKey {
	if s == nil {
		return EffectKey{}
	}
	return EffectKey{
		Repo:           s.Repo,
		PRNumber:       s.PRNumber,
		HeadSHA:        strings.TrimSpace(headSHA),
		GateGeneration: s.GateGeneration,
		Kind:           strings.TrimSpace(kind),
		JobName:        strings.TrimSpace(jobName),
		CheckName:      checkName,
	}
}

// MarkEffectDispatched records a journaled effect as fired.
func (s *PRState) MarkEffectDispatched(k EffectKey) {
	if s == nil {
		return
	}
	if s.DispatchedEffects == nil {
		s.DispatchedEffects = make(map[string]bool)
	}
	s.DispatchedEffects[k.String()] = true
}

// WasEffectDispatched reports whether the journaled effect already fired.
func (s *PRState) WasEffectDispatched(k EffectKey) bool {
	if s == nil || s.DispatchedEffects == nil {
		return false
	}
	return s.DispatchedEffects[k.String()]
}

// MarkTerminal absorbs the PR into a terminal state for the current epoch.
func (s *PRState) MarkTerminal(t TerminalState) {
	if s == nil {
		return
	}
	s.Terminal = t
}

// Reopen starts a new reopen epoch: it clears the terminal state so
// terminal-absorbing never bricks a reopen.
func (s *PRState) Reopen() {
	if s == nil {
		return
	}
	s.Terminal = TerminalNone
	s.ReopenEpoch++
}

// ApplyDeployEvent computes the disposition for one deploy-phase event
// (kustomization requested/status, rollout progress, deploy dispatched,
// success, or failure, build metadata). Deploys happen after merge, so a
// same-epoch merged PR still applies them. Once its merge SHA is known the
// merge commit is the PR's post-merge identity, because the stored head can
// be stale (a missed synchronize before merge): an event carrying the stored
// merge SHA applies whatever head it carries, an event naming a different
// merge commit drops stale, and an event with no merge SHA drops only when
// its head is one the PR already moved past (PriorHeads). While the merge
// SHA is unknown every merged deploy event applies. Closed-unmerged PRs
// stay fully absorbing, and every other state falls through to ApplyEvent.
func (s *PRState) ApplyDeployEvent(ev PREvent) EventDisposition {
	if s == nil {
		return DispositionDropStale
	}
	if s.Terminal != TerminalMerged || ev.ReopenEpoch > s.ReopenEpoch {
		return s.ApplyEvent(ev)
	}
	stored := strings.TrimSpace(s.MergeSHA)
	if stored == "" {
		return DispositionApply
	}
	if merge := liveSHA(ev.MergeSHA); merge != "" {
		if strings.EqualFold(merge, stored) {
			return DispositionApply
		}
		return DispositionDropStale
	}
	head := liveSHA(ev.HeadSHA)
	if head == "" || strings.EqualFold(head, s.HeadSHA) || strings.EqualFold(head, stored) || !s.HasPriorHead(head) {
		return DispositionApply
	}
	return DispositionDropStale
}

// liveSHA trims sha and blanks the all-zero SHA.
func liveSHA(sha string) string {
	clean := strings.TrimSpace(sha)
	if prwire.IsZeroSHA(clean) {
		return ""
	}
	return clean
}

// RecoverMergedHead repairs the stale head of a same-epoch merged PR from
// an event that belongs to its merge: it adopts the event head when the PR
// merge SHA is known, the event names that merge SHA or none, and the head
// is a real PR head (not a merge-only ref, not the merge commit, not the
// stored head, and not one the PR already moved past). It returns the
// replaced head and true when it moved HeadSHA (through SetHead, so the
// stale head joins PriorHeads).
func (s *PRState) RecoverMergedHead(ev PREvent) (string, bool) {
	if s == nil || s.Terminal != TerminalMerged || ev.ReopenEpoch > s.ReopenEpoch {
		return "", false
	}
	stored := strings.TrimSpace(s.MergeSHA)
	head, merge := liveSHA(ev.HeadSHA), liveSHA(ev.MergeSHA)
	if stored == "" || head == "" || (merge != "" && !strings.EqualFold(merge, stored)) ||
		IsMergeOnlyRef(head, merge) || strings.EqualFold(head, stored) ||
		strings.EqualFold(head, s.HeadSHA) || s.HasPriorHead(head) {
		return "", false
	}
	prev := s.HeadSHA
	s.SetHead(head)
	return prev, true
}

// ApplyEvent computes the pure disposition for one inbound PR-lifecycle
// event: stale SHAs drop, same-epoch terminal states absorb, and a newer
// reopen epoch applies. Deploy-phase events use ApplyDeployEvent instead.
func (s *PRState) ApplyEvent(ev PREvent) EventDisposition {
	if s == nil {
		return DispositionDropStale
	}
	if s.Terminal.Absorbing() && ev.ReopenEpoch <= s.ReopenEpoch {
		return DispositionAbsorbTerminal
	}
	head := strings.TrimSpace(ev.HeadSHA)
	if head == "" || IsMergeOnlyRef(head, ev.MergeSHA) {
		// A merge-only reference (direct deploy alert, sync success, or a
		// squash-merge push) names the merge commit, which is never the PR
		// head: judge it against the stored merge SHA, and apply while no
		// merge SHA is known yet.
		merge := strings.TrimSpace(ev.MergeSHA)
		if merge != "" && !prwire.IsZeroSHA(merge) && s.MergeSHA != "" && !strings.EqualFold(s.MergeSHA, merge) && !strings.EqualFold(s.HeadSHA, merge) {
			return DispositionDropStale
		}
		return DispositionApply
	}
	if s.HeadSHA != "" && IsStaleEvent(s.HeadSHA, head) {
		return DispositionDropStale
	}
	return DispositionApply
}

// MergeDisposition is the guard for a merge event (pull_request closed
// merged, a squash-merge push, or a merge synapse recovered from a deploy
// commit lookup). A live merge SHA on a PR that is not terminal is a GitHub
// fact, so a head mismatch never drops it: PRObject may have missed the
// synchronize that moved the head before the merge. Same-epoch terminal
// states and merge events without a merge SHA keep ApplyEvent.
func (s *PRState) MergeDisposition(ev PREvent) EventDisposition {
	if s == nil {
		return DispositionDropStale
	}
	if liveSHA(ev.MergeSHA) == "" || (s.Terminal.Absorbing() && ev.ReopenEpoch <= s.ReopenEpoch) {
		return s.ApplyEvent(ev)
	}
	return DispositionApply
}

// ReopenDisposition is the guard for a pull_request reopened event: a closed
// (not merged) PR may reopen even when the webhook carries ReopenEpoch 0 or a
// new head pushed while closed, while merged PRs stay absorbed and late
// deliveries of prior heads still drop.
func (s *PRState) ReopenDisposition(ev PREvent) EventDisposition {
	if s == nil {
		return DispositionDropStale
	}
	if s.Terminal == TerminalClosed {
		head := strings.TrimSpace(ev.HeadSHA)
		if head != "" && !IsMergeOnlyRef(head, ev.MergeSHA) && s.HasPriorHead(head) {
			return DispositionDropStale
		}
		return DispositionApply
	}
	return s.ApplyEvent(ev)
}

// MergeEventHead prepares a merge event's head for a first merge. A real
// PR head (not a merge-only ref) that differs from the stored head is
// adopted when it is new, reported by stale=true, or blanked when the PR
// already moved past it (PriorHeads), so a late merge event never moves
// the head backwards.
func (s *PRState) MergeEventHead(ev PREvent) (PREvent, bool) {
	if s == nil {
		return ev, false
	}
	head := liveSHA(ev.HeadSHA)
	stored := strings.TrimSpace(s.HeadSHA)
	if head == "" || stored == "" || IsMergeOnlyRef(head, ev.MergeSHA) || strings.EqualFold(head, stored) {
		return ev, false
	}
	if s.HasPriorHead(head) {
		ev.HeadSHA = ""
		return ev, false
	}
	return ev, true
}

// IsMergeOnlyRef reports whether an event's head SHA is only its merge SHA
// (synapse resolves a squash-merge push or deploy alert to the PR and sends
// the pushed commit as both).
func IsMergeOnlyRef(headSHA, mergeSHA string) bool {
	head, merge := strings.TrimSpace(headSHA), strings.TrimSpace(mergeSHA)
	return head != "" && !prwire.IsZeroSHA(head) && strings.EqualFold(head, merge)
}

// RepoState is the Restate-owned per-repo state: the bounded main-push
// index, dispatched-SHA tombstones scoped by generation, the journaled index
// of PR keys touched (rebuild enumerates it; snapshot restore is the
// fallback), and the routing index RepoObject keeps for itself: the
// SHA->PR map, per-PR open/closed/deploying status, and SHA-only events held
// until their SHA is indexed. PRObject feeds the routing index with one-way
// sends; RepoObject never reads or writes PR state. All heavy per-PR work
// stays in PRState.
type RepoState struct {
	Repo          string
	MainPushIndex []string
	LatestMainSHA string
	// FannedOutMainSHA is the main SHA whose main-advanced fan-out already
	// went out; the fan-out effect fires once per main SHA.
	FannedOutMainSHA string
	TouchedPRKeys    []string
	touchedSet       map[string]bool
	Tombstones       map[string]uint64
	// SHAIndex maps a lower-cased head or merge SHA to the PR that most
	// recently claimed it.
	SHAIndex map[string]SHAIndexEntry
	// PRs is the per-PR routing status keyed by PR number.
	PRs map[int]*RepoPRStatus
	// Held are SHA-only events whose SHA was not indexed yet, oldest first.
	Held []HeldSHAEvent
	// Seq is the monotonic write counter ordering index entries, closes,
	// and held event IDs. It replaces wall-clock updated_at ordering.
	Seq uint64
	// RepoEffects are the keys of repo-level GitHub effects (auto-update
	// cascades, workflow reruns) already executed, oldest
	// first, bounded by MaxRepoEffects.
	RepoEffects    []string
	UpdatedForMain map[int]bool `json:"updated_for_main,omitempty"`
	// BlockedHeads maps an open PR number to the normalized head SHA that
	// failed CI checks or was skipped as blocked by updateFirstEligibleBranch.
	// A blocked PR is excluded from broadcastMergeQueue candidates until its
	// head SHA advances, its checks pass, or it merges/closes.
	BlockedHeads   map[int]string `json:"blocked_heads,omitempty"`
	QueuePositions map[int]string `json:"queue_positions,omitempty"`
}

// MaxRepoEffects bounds the RepoObject repo-effect key history.
const MaxRepoEffects = 64

// WasRepoEffect reports whether the repo effect key already fired.
func (s *RepoState) WasRepoEffect(k EffectKey) bool {
	return s != nil && slices.Contains(s.RepoEffects, k.String())
}

// MarkRepoEffect records one repo effect key, keeping the newest
// MaxRepoEffects keys.
func (s *RepoState) MarkRepoEffect(k EffectKey) {
	if s == nil || s.WasRepoEffect(k) {
		return
	}
	s.RepoEffects = append(s.RepoEffects, k.String())
	if over := len(s.RepoEffects) - MaxRepoEffects; over > 0 {
		s.RepoEffects = append([]string(nil), s.RepoEffects[over:]...)
	}
}

// NewRepoState returns an empty repo state.
func NewRepoState(repo string) *RepoState {
	return &RepoState{
		Repo:       strings.TrimSpace(repo),
		Tombstones: make(map[string]uint64),
		touchedSet: make(map[string]bool),
	}
}

// MarkPRUpdatedForMain records that prNumber was updated for the current main commit.
func (s *RepoState) MarkPRUpdatedForMain(prNumber int) {
	if s == nil || prNumber <= 0 {
		return
	}
	if s.UpdatedForMain == nil {
		s.UpdatedForMain = make(map[int]bool)
	}
	s.UpdatedForMain[prNumber] = true
}

// WasPRUpdatedForMain reports whether prNumber was updated for the current main commit.
func (s *RepoState) WasPRUpdatedForMain(prNumber int) bool {
	return s != nil && prNumber > 0 && s.UpdatedForMain[prNumber]
}

// ClearPRUpdatedForMain removes prNumber from the updated-for-main set.
func (s *RepoState) ClearPRUpdatedForMain(prNumber int) {
	if s == nil || prNumber <= 0 || len(s.UpdatedForMain) == 0 {
		return
	}
	delete(s.UpdatedForMain, prNumber)
	if len(s.UpdatedForMain) == 0 {
		s.UpdatedForMain = nil
	}
}

// MarkPRHeadBlocked records that prNumber is blocked at headSHA and clears
// any cached QueuePositions entry so re-entry broadcasts fresh.
func (s *RepoState) MarkPRHeadBlocked(prNumber int, headSHA string) {
	head := normalizeIndexSHA(headSHA)
	if s == nil || prNumber <= 0 || head == "" {
		return
	}
	if s.BlockedHeads == nil {
		s.BlockedHeads = make(map[int]string)
	}
	s.BlockedHeads[prNumber] = head
	s.ClearPRQueuePosition(prNumber)
}

// ClearPRHeadBlocked removes prNumber from the blocked-heads set.
func (s *RepoState) ClearPRHeadBlocked(prNumber int) {
	if s == nil || len(s.BlockedHeads) == 0 {
		return
	}
	delete(s.BlockedHeads, prNumber)
}

// IsPRHeadBlocked reports whether prNumber is currently recorded as blocked
// at headSHA.
func (s *RepoState) IsPRHeadBlocked(prNumber int, headSHA string) bool {
	head := normalizeIndexSHA(headSHA)
	if s == nil || prNumber <= 0 || head == "" || len(s.BlockedHeads) == 0 {
		return false
	}
	return s.BlockedHeads[prNumber] == head
}

// FindBlockedPRByHead returns the lowest PR number whose recorded blocked
// head matches headSHA, or 0 if none match.
func (s *RepoState) FindBlockedPRByHead(headSHA string) int {
	head := normalizeIndexSHA(headSHA)
	if s == nil || head == "" || len(s.BlockedHeads) == 0 {
		return 0
	}
	best := 0
	for pr, blockedHead := range s.BlockedHeads {
		if pr > 0 && blockedHead == head && (best == 0 || pr < best) {
			best = pr
		}
	}
	return best
}

// RecordPRQueuePosition records the last broadcast merge queue position for prNumber.
// Returns true only when the stored headSHA@pos value for prNumber changed.
func (s *RepoState) RecordPRQueuePosition(prNumber int, headSHA, pos string) bool {
	if s == nil || prNumber <= 0 {
		return false
	}
	val := strings.TrimSpace(headSHA) + "@" + strings.TrimSpace(pos)
	if s.QueuePositions != nil && s.QueuePositions[prNumber] == val {
		return false
	}
	if s.QueuePositions == nil {
		s.QueuePositions = make(map[int]string)
	}
	s.QueuePositions[prNumber] = val
	return true
}

// HasPRQueuePosition reports whether a merge queue position is recorded for prNumber.
func (s *RepoState) HasPRQueuePosition(prNumber int) bool {
	return s != nil && prNumber > 0 && len(s.QueuePositions) > 0 && s.QueuePositions[prNumber] != ""
}

// ClearPRQueuePosition removes the merge queue position for prNumber.
func (s *RepoState) ClearPRQueuePosition(prNumber int) {
	if s == nil || prNumber <= 0 || len(s.QueuePositions) == 0 {
		return
	}
	delete(s.QueuePositions, prNumber)
	if len(s.QueuePositions) == 0 {
		s.QueuePositions = nil
	}
}

// RecordMainPushSHA records a main push SHA into the bounded index.
// Returns true when newly recorded. The index keeps at most the latest
// MaxMainPushIndex entries; LatestMainSHA tracks the newest push.
func (s *RepoState) RecordMainPushSHA(sha string) bool {
	cleanSHA := strings.ToLower(strings.TrimSpace(sha))
	if s == nil || s.Repo == "" || cleanSHA == "" || prwire.IsZeroSHA(cleanSHA) {
		return false
	}
	if slices.Contains(s.MainPushIndex, cleanSHA) {
		return false
	}
	s.MainPushIndex = append(s.MainPushIndex, cleanSHA)
	if len(s.MainPushIndex) > MaxMainPushIndex {
		s.MainPushIndex = s.MainPushIndex[len(s.MainPushIndex)-MaxMainPushIndex:]
	}
	s.LatestMainSHA = cleanSHA
	s.UpdatedForMain = nil
	return true
}

// TouchPRKey records a PR key in the journaled rebuild index (idempotent).
// Returns true when the key is newly recorded.
func (s *RepoState) TouchPRKey(prKey string) bool {
	if s == nil || strings.TrimSpace(prKey) == "" {
		return false
	}
	if s.touchedSet == nil {
		// Rebuild after a JSON/Restate restore, which preserves
		// TouchedPRKeys but drops the unexported index.
		s.touchedSet = make(map[string]bool, len(s.TouchedPRKeys))
		for _, k := range s.TouchedPRKeys {
			s.touchedSet[k] = true
		}
	}
	if s.touchedSet[prKey] {
		return false
	}
	s.touchedSet[prKey] = true
	s.TouchedPRKeys = append(s.TouchedPRKeys, prKey)
	return true
}

// RecordTombstone scopes a dispatched SHA to its gate generation.
func (s *RepoState) RecordTombstone(sha string, generation uint64) {
	if s == nil {
		return
	}
	if s.Tombstones == nil {
		s.Tombstones = make(map[string]uint64)
	}
	s.Tombstones[strings.ToLower(strings.TrimSpace(sha))] = generation
}

// EvictTombstonesBelowGeneration drops tombstones below minGen. Eviction is
// by generation, never by count alone.
func (s *RepoState) EvictTombstonesBelowGeneration(minGen uint64) {
	if s == nil || s.Tombstones == nil {
		return
	}
	for sha, gen := range s.Tombstones {
		if gen < minGen {
			delete(s.Tombstones, sha)
		}
	}
}

// Routing index bounds. Open PRs keep their most recent SHAs; closed PRs
// keep their SHAs only until MaxClosedPRsIndexed newer closes evict them, so
// a squash-merge push or late check run still resolves shortly after close
// without the index growing forever.
const (
	MaxSHAsPerPR        = 20
	MaxClosedPRsIndexed = 100
	MaxHeldSHAEvents    = 64
)

// SHAIndexEntry is one durable SHA lookup row. Seq orders ambiguous claims:
// the newest claim wins, mirroring ORDER BY updated_at DESC LIMIT 1.
type SHAIndexEntry struct {
	PRNumber int
	Branch   string
	Seq      uint64
}

// RepoPRStatus is the routing status RepoObject keeps per PR. Epoch mirrors
// the PRObject reopen epoch: a close absorbs same-epoch updates and only a
// newer epoch reopens. Deploying replaces the registry ListDeployingPRs
// scan for kustomization status fan-out.
type RepoPRStatus struct {
	Branch           string
	Epoch            uint64
	Closed           bool
	ClosedSeq        uint64
	Merged           bool
	MergedSeq        uint64
	MergeSHA         string
	Deployed         bool
	Deploying        bool
	DeploySHA        string
	DeployGeneration uint64
}

// HeldSHAEvent is one SHA-only event waiting for its SHA to be indexed.
type HeldSHAEvent struct {
	ID    uint64
	Kind  string
	Event SHAEvent
}

func normalizeIndexSHA(sha string) string {
	clean := strings.ToLower(strings.TrimSpace(sha))
	if clean == "" || prwire.IsZeroSHA(clean) {
		return ""
	}
	return clean
}

func (s *RepoState) nextSeq() uint64 {
	s.Seq++
	return s.Seq
}

func (s *RepoState) ensureIndex() {
	if s.SHAIndex == nil {
		s.SHAIndex = make(map[string]SHAIndexEntry)
	}
	if s.PRs == nil {
		s.PRs = make(map[int]*RepoPRStatus)
	}
}

// ApplyPRIndex applies one PRObject index update: it records the PR status
// transition and maps the carried head and merge SHAs to the PR. Updates
// from an older reopen epoch are ignored entirely. It returns whether state
// changed and the newly indexed SHAs that have held events to replay.
func (s *RepoState) ApplyPRIndex(ev PRIndexEvent) (bool, []string) {
	if s == nil || s.Repo == "" || ev.PRNumber <= 0 {
		return false, nil
	}
	s.ensureIndex()
	changed := s.TouchPRKey(prwire.PRObjectKey(s.Repo, ev.PRNumber))
	status := s.PRs[ev.PRNumber]
	if status == nil {
		status = &RepoPRStatus{Epoch: ev.ReopenEpoch}
		s.PRs[ev.PRNumber] = status
		changed = true
	}
	if ev.ReopenEpoch < status.Epoch {
		return changed, nil
	}
	if ev.ReopenEpoch > status.Epoch {
		status.Epoch = ev.ReopenEpoch
		status.Closed = false
		status.ClosedSeq = 0
		status.Merged = false
		status.MergedSeq = 0
		status.MergeSHA = ""
		status.Deployed = false
		changed = true
	}
	if branch := strings.TrimSpace(ev.Branch); branch != "" && branch != status.Branch {
		status.Branch = branch
		changed = true
	}
	if head := normalizeIndexSHA(ev.HeadSHA); head != "" && len(s.BlockedHeads) > 0 && s.BlockedHeads[ev.PRNumber] != "" && s.BlockedHeads[ev.PRNumber] != head {
		s.ClearPRHeadBlocked(ev.PRNumber)
	}
	if ev.Lifecycle == IndexMerged || ev.Lifecycle == IndexClosed {
		s.ClearPRUpdatedForMain(ev.PRNumber)
		s.ClearPRQueuePosition(ev.PRNumber)
		s.ClearPRHeadBlocked(ev.PRNumber)
	}
	if s.applyIndexLifecycle(status, ev) {
		changed = true
	}
	shasChanged, replay := s.indexSHAs(ev, status.Branch)
	if shasChanged {
		changed = true
	}
	s.evictPRSHAs(ev.PRNumber)
	s.evictClosedPRs()
	return changed, replay
}

// indexSHAs updates the SHA lookup entries for ev and returns any newly indexed SHAs with held events.
func (s *RepoState) indexSHAs(ev PRIndexEvent, branch string) (bool, []string) {
	var changed bool
	var replay []string
	for _, sha := range []string{ev.HeadSHA, ev.MergeSHA} {
		clean := normalizeIndexSHA(sha)
		if clean == "" {
			continue
		}
		if cur, ok := s.SHAIndex[clean]; ok && cur.PRNumber == ev.PRNumber && cur.Branch == branch {
			continue
		}
		s.SHAIndex[clean] = SHAIndexEntry{PRNumber: ev.PRNumber, Branch: branch, Seq: s.nextSeq()}
		changed = true
		if s.hasHeld(clean) && !slices.Contains(replay, clean) {
			replay = append(replay, clean)
		}
	}
	return changed, replay
}

// applyIndexLifecycle applies the lifecycle op of one index update to the
// PR status. Merged PRs leave the open set but stay deploy candidates;
// closed (unmerged) PRs also leave the deploying set.
func (s *RepoState) applyIndexLifecycle(status *RepoPRStatus, ev PRIndexEvent) bool {
	switch ev.Lifecycle {
	case IndexMerged:
		return s.applyIndexMerged(status, ev)
	case IndexClosed:
		return s.applyIndexClosed(status)
	case IndexDeploying:
		return applyIndexDeploying(status, ev)
	case IndexDeployed:
		return applyIndexDeployed(status, ev)
	default:
		return false
	}
}

func (s *RepoState) applyIndexMerged(status *RepoPRStatus, ev PRIndexEvent) bool {
	changed := false
	if !status.Closed {
		status.Closed = true
		status.ClosedSeq = s.nextSeq()
		changed = true
	}
	if !status.Merged {
		status.Merged = true
		status.Deployed = false
		changed = true
	}
	if status.MergedSeq == 0 {
		status.MergedSeq = s.nextSeq()
		changed = true
	}
	if merge := normalizeIndexSHA(ev.MergeSHA); merge != "" && status.MergeSHA != merge {
		status.MergeSHA = merge
		changed = true
	}
	return changed
}

func (s *RepoState) applyIndexClosed(status *RepoPRStatus) bool {
	changed := false
	if !status.Closed {
		status.Closed = true
		status.ClosedSeq = s.nextSeq()
		changed = true
	}
	if status.Deploying {
		status.Deploying = false
		status.DeploySHA = ""
		changed = true
	}
	return changed
}

func applyIndexDeploying(status *RepoPRStatus, ev PRIndexEvent) bool {
	merge := normalizeIndexSHA(ev.MergeSHA)
	sha := merge
	if sha == "" {
		sha = normalizeIndexSHA(ev.HeadSHA)
	}
	changed := false
	if merge != "" && status.MergeSHA != merge {
		status.MergeSHA = merge
		changed = true
	}
	if status.Deployed {
		status.Deployed = false
		changed = true
	}
	if !status.Deploying || status.DeploySHA != sha || status.DeployGeneration != ev.Generation {
		status.Deploying = true
		status.DeploySHA = sha
		status.DeployGeneration = ev.Generation
		changed = true
	}
	return changed
}

func applyIndexDeployed(status *RepoPRStatus, ev PRIndexEvent) bool {
	if ev.Generation < status.DeployGeneration {
		return false
	}
	changed := false
	if !status.Deployed {
		status.Deployed = true
		changed = true
	}
	if status.Deploying || status.DeploySHA != "" {
		status.Deploying = false
		status.DeploySHA = ""
		changed = true
	}
	if merge := normalizeIndexSHA(ev.MergeSHA); merge != "" && status.MergeSHA != merge {
		status.MergeSHA = merge
		changed = true
	}
	return changed
}

// evictPRSHAs keeps at most MaxSHAsPerPR index entries for one PR, dropping
// the oldest claims first.
func (s *RepoState) evictPRSHAs(prNumber int) {
	type claim struct {
		sha string
		seq uint64
	}
	var claims []claim
	for sha, e := range s.SHAIndex {
		if e.PRNumber == prNumber {
			claims = append(claims, claim{sha: sha, seq: e.Seq})
		}
	}
	if len(claims) <= MaxSHAsPerPR {
		return
	}
	sort.Slice(claims, func(i, j int) bool { return claims[i].seq < claims[j].seq })
	for _, c := range claims[:len(claims)-MaxSHAsPerPR] {
		delete(s.SHAIndex, c.sha)
	}
}

// evictClosedPRs bounds retention for closed PRs: beyond MaxClosedPRsIndexed
// the oldest closes lose their status and SHA entries. PRs still deploying
// are never evicted, so kustomization fan-out cannot lose a rollout.
func (s *RepoState) evictClosedPRs() {
	type closed struct {
		pr  int
		seq uint64
	}
	var all []closed
	for pr, st := range s.PRs {
		if st != nil && st.Closed && !st.Deploying && (!st.Merged || st.Deployed) {
			all = append(all, closed{pr: pr, seq: st.ClosedSeq})
		}
	}
	if len(all) <= MaxClosedPRsIndexed {
		return
	}
	sort.Slice(all, func(i, j int) bool { return all[i].seq < all[j].seq })
	for _, c := range all[:len(all)-MaxClosedPRsIndexed] {
		delete(s.PRs, c.pr)
		for sha, e := range s.SHAIndex {
			if e.PRNumber == c.pr {
				delete(s.SHAIndex, sha)
			}
		}
	}
}

// ResolveSHA resolves a commit SHA to the PR that most recently claimed it.
func (s *RepoState) ResolveSHA(sha string) (SHAIndexEntry, bool) {
	clean := normalizeIndexSHA(sha)
	if s == nil || clean == "" || s.SHAIndex == nil {
		return SHAIndexEntry{}, false
	}
	e, ok := s.SHAIndex[clean]
	if !ok || e.PRNumber <= 0 {
		return SHAIndexEntry{}, false
	}
	return e, true
}

// OpenPRNumbers returns the PRs whose current epoch is not closed, ascending.
func (s *RepoState) OpenPRNumbers() []int {
	if s == nil {
		return nil
	}
	var out []int
	for pr, st := range s.PRs {
		if st != nil && !st.Closed {
			out = append(out, pr)
		}
	}
	slices.Sort(out)
	return out
}

// PriorUndeployedMergedPRNumbers returns ascending PR numbers (excluding
// anchorPR) that are merged-to-main and not yet deployed, ordered before the
// anchor commit or merge sequence.
func (s *RepoState) PriorUndeployedMergedPRNumbers(anchorPR int, anchorSHA string) []int {
	if s == nil || len(s.PRs) == 0 {
		return nil
	}
	cleanAnchorSHA := normalizeIndexSHA(anchorSHA)
	anchorPushIdx := -1
	if cleanAnchorSHA != "" {
		anchorPushIdx = slices.Index(s.MainPushIndex, cleanAnchorSHA)
	}
	var anchorStatus *RepoPRStatus
	if anchorPR > 0 {
		anchorStatus = s.PRs[anchorPR]
	}
	var out []int
	for pr, st := range s.PRs {
		if st == nil || pr == anchorPR || !st.Merged || st.Deployed {
			continue
		}
		if s.isPriorMergedPR(st, anchorStatus, anchorPR, cleanAnchorSHA, anchorPushIdx) {
			out = append(out, pr)
		}
	}
	slices.Sort(out)
	return out
}

func (s *RepoState) isPriorMergedPR(st, anchorStatus *RepoPRStatus, anchorPR int, cleanAnchorSHA string, anchorPushIdx int) bool {
	if anchorPushIdx >= 0 && st.MergeSHA != "" {
		if stPushIdx := slices.Index(s.MainPushIndex, st.MergeSHA); stPushIdx >= 0 {
			return stPushIdx < anchorPushIdx
		}
	}
	if anchorPR > 0 && anchorStatus != nil && anchorStatus.MergedSeq > 0 {
		return st.MergedSeq > 0 && st.MergedSeq < anchorStatus.MergedSeq
	}
	return anchorPR == 0 && cleanAnchorSHA != "" && strings.EqualFold(cleanAnchorSHA, s.LatestMainSHA)
}

// DeployingPRNumbers returns the PRs awaiting rollout completion, ascending.
func (s *RepoState) DeployingPRNumbers() []int {
	if s == nil {
		return nil
	}
	var out []int
	for pr, st := range s.PRs {
		if st != nil && st.Deploying {
			out = append(out, pr)
		}
	}
	slices.Sort(out)
	return out
}

// PRStatus returns the routing status for one PR.
func (s *RepoState) PRStatus(prNumber int) (RepoPRStatus, bool) {
	if s == nil || s.PRs == nil || s.PRs[prNumber] == nil {
		return RepoPRStatus{}, false
	}
	return *s.PRs[prNumber], true
}

// HoldSHAEvent holds one SHA-only event until its SHA is indexed. Beyond
// MaxHeldSHAEvents the oldest held event is evicted and returned so the
// caller can log the drop.
func (s *RepoState) HoldSHAEvent(kind string, ev SHAEvent) (HeldSHAEvent, []HeldSHAEvent) {
	if s == nil {
		return HeldSHAEvent{}, nil
	}
	ev.SHA = normalizeIndexSHA(ev.SHA)
	held := HeldSHAEvent{ID: s.nextSeq(), Kind: kind, Event: ev}
	s.Held = append(s.Held, held)
	var evicted []HeldSHAEvent
	if over := len(s.Held) - MaxHeldSHAEvents; over > 0 {
		evicted = append(evicted, s.Held[:over]...)
		s.Held = append([]HeldSHAEvent(nil), s.Held[over:]...)
	}
	return held, evicted
}

func (s *RepoState) hasHeld(sha string) bool {
	return slices.ContainsFunc(s.Held, func(h HeldSHAEvent) bool { return h.Event.SHA == sha })
}

// TakeHeld removes and returns the held events for one SHA, oldest first.
func (s *RepoState) TakeHeld(sha string) []HeldSHAEvent {
	clean := normalizeIndexSHA(sha)
	if s == nil || clean == "" {
		return nil
	}
	var taken, kept []HeldSHAEvent
	for _, h := range s.Held {
		if h.Event.SHA == clean {
			taken = append(taken, h)
		} else {
			kept = append(kept, h)
		}
	}
	if len(taken) == 0 {
		return nil
	}
	s.Held = kept
	return taken
}

// ExpireHeld drops one held event by ID. Returns the dropped event and
// true when it was still held; a replayed or evicted ID reports false.
func (s *RepoState) ExpireHeld(id uint64) (HeldSHAEvent, bool) {
	if s == nil {
		return HeldSHAEvent{}, false
	}
	for i, h := range s.Held {
		if h.ID == id {
			s.Held = append(s.Held[:i:i], s.Held[i+1:]...)
			return h, true
		}
	}
	return HeldSHAEvent{}, false
}
