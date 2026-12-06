package prstate

import (
	"fmt"
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
)

// Positional fixture constructors for RepoObject routing index rows.

func idxActive(pr int, head, branch string, epoch uint64) PRIndexEvent {
	return PRIndexEvent{Repo: "azylman/aerial", PRNumber: pr, Branch: branch, HeadSHA: head, ReopenEpoch: epoch, Lifecycle: IndexActive}
}

func idxMerged(pr int, head, merge string) PRIndexEvent {
	return PRIndexEvent{Repo: "azylman/aerial", PRNumber: pr, HeadSHA: head, MergeSHA: merge, Lifecycle: IndexMerged}
}

func idxClosed(pr int, head string) PRIndexEvent {
	return PRIndexEvent{Repo: "azylman/aerial", PRNumber: pr, HeadSHA: head, Lifecycle: IndexClosed}
}

func idxDeploying(pr int, merge string, gen uint64) PRIndexEvent {
	return PRIndexEvent{Repo: "azylman/aerial", PRNumber: pr, MergeSHA: merge, Generation: gen, Lifecycle: IndexDeploying}
}

func idxDeployed(pr int, gen uint64) PRIndexEvent {
	return PRIndexEvent{Repo: "azylman/aerial", PRNumber: pr, Generation: gen, Lifecycle: IndexDeployed}
}

// headUpdates returns n active updates for one PR with heads h01..hNN.
func headUpdates(pr, n int) []PRIndexEvent {
	out := make([]PRIndexEvent, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, idxActive(pr, fmt.Sprintf("h%02d", i), "feat", 0))
	}
	return out
}

// closedPRs opens and closes PRs from..to with heads cNNN.
func closedPRs(from, to int) []PRIndexEvent {
	var out []PRIndexEvent
	for pr := from; pr <= to; pr++ {
		head := fmt.Sprintf("c%03d", pr)
		out = append(out, idxActive(pr, head, "", 0), idxClosed(pr, head))
	}
	return out
}

func seededRepoState(index []PRIndexEvent, heldSHAs []string) *RepoState {
	st := NewRepoState("azylman/aerial")
	for _, sha := range heldSHAs {
		st.HoldSHAEvent(SHAKindCheckRun, SHAEvent{Repo: "azylman/aerial", SHA: sha, Handler: prwire.PRHandlerCheckFailed})
	}
	for _, ev := range index {
		st.ApplyPRIndex(ev)
	}
	return st
}

func TestRepoState_ApplyPRIndex(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		seed          []PRIndexEvent
		heldSHAs      []string
		ev            PRIndexEvent
		probeSHA      string
		wantChanged   bool
		wantReplay    []string
		wantOpen      []int
		wantDeploying []int
		wantPR        int
		wantBranch    string
	}{
		{name: "first update indexes head and opens pr", ev: idxActive(101, "h1", "feat-a", 0), probeSHA: "h1", wantChanged: true, wantOpen: []int{101}, wantPR: 101, wantBranch: "feat-a"},
		{name: "identical update changes nothing", seed: []PRIndexEvent{idxActive(101, "h1", "feat-a", 0)}, ev: idxActive(101, "h1", "feat-a", 0), probeSHA: "h1", wantOpen: []int{101}, wantPR: 101, wantBranch: "feat-a"},
		{name: "branch change re-labels head", seed: []PRIndexEvent{idxActive(101, "h1", "feat-a", 0)}, ev: idxActive(101, "h1", "feat-b", 0), probeSHA: "h1", wantChanged: true, wantOpen: []int{101}, wantPR: 101, wantBranch: "feat-b"},
		{name: "merge indexes merge sha and leaves open set", seed: []PRIndexEvent{idxActive(101, "h1", "feat-a", 0)}, ev: idxMerged(101, "h1", "m1"), probeSHA: "M1", wantChanged: true, wantPR: 101, wantBranch: "feat-a"},
		{name: "closed absorbs same epoch update but still indexes", seed: []PRIndexEvent{idxActive(101, "h1", "", 0), idxClosed(101, "h1")}, ev: idxActive(101, "h2", "", 0), probeSHA: "h2", wantChanged: true, wantPR: 101},
		{name: "newer epoch reopens", seed: []PRIndexEvent{idxActive(101, "h1", "", 0), idxClosed(101, "h1")}, ev: idxActive(101, "h1", "", 1), probeSHA: "h1", wantChanged: true, wantOpen: []int{101}, wantPR: 101},
		{name: "older epoch ignored", seed: []PRIndexEvent{idxActive(101, "h1", "", 2)}, ev: idxActive(101, "h9", "", 1), probeSHA: "h9", wantOpen: []int{101}},
		{name: "deploying adds merged pr", seed: []PRIndexEvent{idxActive(101, "h1", "", 0), idxMerged(101, "h1", "m1")}, ev: idxDeploying(101, "m1", 1), probeSHA: "m1", wantChanged: true, wantDeploying: []int{101}, wantPR: 101},
		{name: "deploying falls back to head sha", ev: PRIndexEvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Generation: 1, Lifecycle: IndexDeploying}, probeSHA: "h1", wantChanged: true, wantOpen: []int{101}, wantDeploying: []int{101}, wantPR: 101},
		{name: "duplicate deploying changes nothing", seed: []PRIndexEvent{idxDeploying(101, "m1", 1)}, ev: idxDeploying(101, "m1", 1), probeSHA: "m1", wantOpen: []int{101}, wantDeploying: []int{101}, wantPR: 101},
		{name: "deployed clears deploying", seed: []PRIndexEvent{idxDeploying(101, "m1", 1)}, ev: idxDeployed(101, 1), probeSHA: "m1", wantChanged: true, wantOpen: []int{101}, wantPR: 101},
		{name: "older generation deployed ignored", seed: []PRIndexEvent{idxDeploying(101, "m1", 2)}, ev: idxDeployed(101, 1), probeSHA: "m1", wantOpen: []int{101}, wantDeploying: []int{101}, wantPR: 101},
		{name: "deployed without deploying marks deployed", seed: []PRIndexEvent{idxActive(101, "h1", "", 0)}, ev: idxDeployed(101, 1), probeSHA: "h1", wantChanged: true, wantOpen: []int{101}, wantPR: 101},
		{name: "duplicate deployed changes nothing", seed: []PRIndexEvent{idxActive(101, "h1", "", 0), idxDeployed(101, 1)}, ev: idxDeployed(101, 1), probeSHA: "h1", wantOpen: []int{101}, wantPR: 101},
		{name: "close drops deploying", seed: []PRIndexEvent{idxDeploying(101, "m1", 1)}, ev: idxClosed(101, ""), probeSHA: "m1", wantChanged: true, wantPR: 101},
		{name: "repeat close keeps first close", seed: []PRIndexEvent{idxActive(101, "h1", "", 0), idxClosed(101, "h1")}, ev: idxClosed(101, "h1"), probeSHA: "h1", wantPR: 101},
		{name: "newest claim wins shared sha", seed: []PRIndexEvent{idxActive(101, "s1", "old", 0)}, ev: idxActive(102, "s1", "new", 0), probeSHA: "s1", wantChanged: true, wantOpen: []int{101, 102}, wantPR: 102, wantBranch: "new"},
		{name: "held sha is returned for replay once", heldSHAs: []string{"m1", "zz"}, seed: []PRIndexEvent{idxActive(101, "h1", "", 0)}, ev: PRIndexEvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "m1", MergeSHA: "M1", Lifecycle: IndexMerged}, probeSHA: "m1", wantChanged: true, wantReplay: []string{"m1"}, wantPR: 101},
		{name: "zero sha never indexes", ev: idxActive(101, "0000000", "", 0), probeSHA: "0000000", wantChanged: true, wantOpen: []int{101}},
		{name: "missing pr number ignored", ev: idxActive(0, "h1", "", 0), probeSHA: "h1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := seededRepoState(tc.seed, tc.heldSHAs)
			changed, replay := st.ApplyPRIndex(tc.ev)
			require.Equal(t, tc.wantChanged, changed, "changed")
			require.Equal(t, tc.wantReplay, replay, "replay")
			require.Equal(t, tc.wantOpen, st.OpenPRNumbers(), "open")
			require.Equal(t, tc.wantDeploying, deployingPRs(st), "deploying")
			entry, ok := st.ResolveSHA(tc.probeSHA)
			require.Equal(t, ok, entry.PRNumber != 0, "ResolveSHA(%q) ok = %v, entry = %+v", tc.probeSHA, ok, entry)
			require.Equal(t, tc.wantPR, entry.PRNumber, "ResolveSHA(%q) PR", tc.probeSHA)
			require.Equal(t, tc.wantBranch, entry.Branch, "ResolveSHA(%q) branch", tc.probeSHA)
		})
	}
}

func TestRepoState_IndexRetention(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		seed     []PRIndexEvent
		probeSHA string
		wantPR   int
	}{
		{name: "open pr keeps its newest twenty shas", seed: headUpdates(101, 21), probeSHA: "h02", wantPR: 101},
		{name: "open pr drops its oldest sha past twenty", seed: headUpdates(101, 21), probeSHA: "h01", wantPR: 0},
		{name: "oldest close evicted past one hundred closed prs", seed: closedPRs(1, 101), probeSHA: "c001", wantPR: 0},
		{name: "second oldest close retained", seed: closedPRs(1, 101), probeSHA: "c002", wantPR: 2},
		{name: "newest close retained", seed: closedPRs(1, 101), probeSHA: "c101", wantPR: 101},
		{name: "deploying close never evicted", seed: append([]PRIndexEvent{idxActive(1, "c001", "", 0), idxMerged(1, "c001", "m001"), idxDeploying(1, "m001", 1)}, closedPRs(2, 102)...), probeSHA: "m001", wantPR: 1},
		{name: "oldest non deploying close evicted instead", seed: append([]PRIndexEvent{idxActive(1, "c001", "", 0), idxMerged(1, "c001", "m001"), idxDeploying(1, "m001", 1)}, closedPRs(2, 102)...), probeSHA: "c002", wantPR: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := seededRepoState(tc.seed, nil)
			entry, ok := st.ResolveSHA(tc.probeSHA)
			require.Equal(t, ok, entry.PRNumber != 0, "ResolveSHA(%q) ok = %v, entry = %+v", tc.probeSHA, ok, entry)
			require.Equal(t, tc.wantPR, entry.PRNumber, "ResolveSHA(%q)", tc.probeSHA)
		})
	}
}

func TestRepoState_ResolveSHA(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		nilState   bool
		seed       []PRIndexEvent
		sha        string
		wantPR     int
		wantBranch string
		wantOK     bool
	}{
		{name: "exact sha resolves", seed: []PRIndexEvent{idxActive(101, "abc123", "feat/x", 0)}, sha: "abc123", wantPR: 101, wantBranch: "feat/x", wantOK: true},
		{name: "case and padding insensitive", seed: []PRIndexEvent{idxActive(101, "abc123", "feat/x", 0)}, sha: " ABC123 ", wantPR: 101, wantBranch: "feat/x", wantOK: true},
		{name: "unknown sha misses", seed: []PRIndexEvent{idxActive(101, "abc123", "feat/x", 0)}, sha: "zzz999"},
		{name: "zero sha misses", seed: []PRIndexEvent{idxActive(101, "abc123", "feat/x", 0)}, sha: "0000000"},
		{name: "empty index misses", sha: "abc123"},
		{name: "nil state misses", nilState: true, sha: "abc123"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := seededRepoState(tc.seed, nil)
			if tc.nilState {
				st = nil
			}
			entry, ok := st.ResolveSHA(tc.sha)
			require.Equal(t, tc.wantPR, entry.PRNumber, "ResolveSHA(%q) PR", tc.sha)
			require.Equal(t, tc.wantBranch, entry.Branch, "ResolveSHA(%q) branch", tc.sha)
			require.Equal(t, tc.wantOK, ok, "ResolveSHA(%q) ok", tc.sha)
		})
	}
}

func TestRepoState_PRStatus(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		nilState bool
		seed     []PRIndexEvent
		pr       int
		want     RepoPRStatus
		wantOK   bool
	}{
		{name: "deploying status reported", seed: []PRIndexEvent{idxActive(101, "h1", "feat", 0), idxMerged(101, "h1", "m1"), idxDeploying(101, "M1", 3)}, pr: 101, want: RepoPRStatus{Branch: "feat", Closed: true, ClosedSeq: 2, Merged: true, MergedSeq: 3, MergeSHA: "m1", Deploying: true, DeploySHA: "m1", DeployGeneration: 3}, wantOK: true},
		{name: "unknown pr misses", seed: []PRIndexEvent{idxActive(101, "h1", "feat", 0)}, pr: 102},
		{name: "nil state misses", nilState: true, pr: 101},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := seededRepoState(tc.seed, nil)
			if tc.nilState {
				st = nil
			}
			got, ok := st.PRStatus(tc.pr)
			require.Equal(t, tc.want, got, "PRStatus(%d)", tc.pr)
			require.Equal(t, tc.wantOK, ok, "PRStatus(%d) ok", tc.pr)
		})
	}
}

func TestRepoState_RoutingSetsNilSafe(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		nilState bool
		wantOpen []int
	}{
		{name: "nil state reports empty sets", nilState: true},
		{name: "fresh state reports empty sets"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := NewRepoState("azylman/aerial")
			if tc.nilState {
				st = nil
			}
			require.Equal(t, tc.wantOpen, st.OpenPRNumbers(), "open")
			changed, replay := st.ApplyPRIndex(idxActive(101, "h1", "", 0))
			require.Equal(t, !tc.nilState, changed, "ApplyPRIndex changed")
			require.Empty(t, replay, "ApplyPRIndex replay")
		})
	}
}

// heldSHAs lists the held event SHAs in order.
func heldSHAs(st *RepoState) []string {
	if st == nil {
		return nil
	}
	var out []string
	for _, h := range st.Held {
		out = append(out, h.Event.SHA)
	}
	return out
}

func numberedSHAs(n int) []string {
	out := make([]string, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, fmt.Sprintf("q%02d", i))
	}
	return out
}

func TestRepoState_HoldSHAEvent(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		nilState       bool
		seedHeld       []string
		sha            string
		wantID         uint64
		wantEvictedIDs []uint64
		wantHeldLen    int
		wantLast       string
	}{
		{name: "first hold gets id one and normalized sha", sha: " ABC123 ", wantID: 1, wantHeldLen: 1, wantLast: "abc123"},
		{name: "hold below capacity evicts nothing", seedHeld: numberedSHAs(63), sha: "abc123", wantID: 64, wantHeldLen: 64, wantLast: "abc123"},
		{name: "hold at capacity evicts oldest", seedHeld: numberedSHAs(64), sha: "abc123", wantID: 65, wantEvictedIDs: []uint64{1}, wantHeldLen: 64, wantLast: "abc123"},
		{name: "nil state holds nothing", nilState: true, sha: "abc123"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := seededRepoState(nil, tc.seedHeld)
			if tc.nilState {
				st = nil
			}
			held, evicted := st.HoldSHAEvent(SHAKindPush, SHAEvent{Repo: "azylman/aerial", SHA: tc.sha, Handler: prwire.PRHandlerMerged})
			require.Equal(t, tc.wantID, held.ID, "held id")
			var gotEvicted []uint64
			for _, e := range evicted {
				gotEvicted = append(gotEvicted, e.ID)
			}
			require.Equal(t, tc.wantEvictedIDs, gotEvicted, "evicted")
			if tc.nilState {
				return
			}
			got := heldSHAs(st)
			require.Len(t, got, tc.wantHeldLen, "held")
			require.Equal(t, tc.wantLast, got[len(got)-1], "held last")
		})
	}
}

func TestRepoState_TakeHeld(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		nilState bool
		seedHeld []string
		sha      string
		wantIDs  []uint64
		wantLeft []string
	}{
		{name: "takes every event for the sha oldest first", seedHeld: []string{"a1", "b2", "a1"}, sha: "A1", wantIDs: []uint64{1, 3}, wantLeft: []string{"b2"}},
		{name: "unknown sha takes nothing", seedHeld: []string{"a1"}, sha: "zz", wantLeft: []string{"a1"}},
		{name: "zero sha takes nothing", seedHeld: []string{"a1"}, sha: "0000000", wantLeft: []string{"a1"}},
		{name: "nil state takes nothing", nilState: true, sha: "a1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := seededRepoState(nil, tc.seedHeld)
			if tc.nilState {
				st = nil
			}
			var gotIDs []uint64
			for _, h := range st.TakeHeld(tc.sha) {
				gotIDs = append(gotIDs, h.ID)
			}
			require.Equal(t, tc.wantIDs, gotIDs, "taken ids")
			if tc.nilState {
				return
			}
			require.Equal(t, tc.wantLeft, heldSHAs(st), "left")
		})
	}
}

func TestRepoState_ExpireHeld(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		nilState bool
		seedHeld []string
		id       uint64
		wantSHA  string
		wantOK   bool
		wantLeft []string
	}{
		{name: "expires the middle event", seedHeld: []string{"a1", "b2", "c3"}, id: 2, wantSHA: "b2", wantOK: true, wantLeft: []string{"a1", "c3"}},
		{name: "unknown id is a no-op", seedHeld: []string{"a1"}, id: 9, wantLeft: []string{"a1"}},
		{name: "nil state reports false", nilState: true, id: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := seededRepoState(nil, tc.seedHeld)
			if tc.nilState {
				st = nil
			}
			got, ok := st.ExpireHeld(tc.id)
			require.Equal(t, tc.wantSHA, got.Event.SHA, "ExpireHeld(%d) SHA", tc.id)
			require.Equal(t, tc.wantOK, ok, "ExpireHeld(%d) ok", tc.id)
			if tc.nilState {
				return
			}
			require.Equal(t, tc.wantLeft, heldSHAs(st), "left")
		})
	}
}

type updatedForMainCase struct {
	name         string
	nilState     bool
	seedPRs      []int
	markPR       int
	clearPR      int
	newMainSHA   string
	reMainSHA    string
	idxEvent     *PRIndexEvent
	checkPR      int
	wantUpdated  bool
	wantMapIsNil bool
}

func seedUpdatedForMainRepo(nilState bool, reMainSHA string, seedPRs []int) *RepoState {
	if nilState {
		return nil
	}
	st := NewRepoState("azylman/aerial")
	if reMainSHA != "" {
		st.RecordMainPushSHA(reMainSHA)
	}
	for _, pr := range seedPRs {
		st.MarkPRUpdatedForMain(pr)
	}
	return st
}

func applyUpdatedForMainStep(st *RepoState, tc updatedForMainCase) {
	if tc.markPR != 0 {
		st.MarkPRUpdatedForMain(tc.markPR)
	}
	if tc.clearPR != 0 {
		st.ClearPRUpdatedForMain(tc.clearPR)
	}
	if tc.newMainSHA != "" {
		st.RecordMainPushSHA(tc.newMainSHA)
	}
	if tc.reMainSHA != "" {
		st.RecordMainPushSHA(tc.reMainSHA)
	}
	if tc.idxEvent != nil {
		st.ApplyPRIndex(*tc.idxEvent)
	}
}

func TestRepoState_UpdatedForMain(t *testing.T) {
	t.Parallel()
	tests := []updatedForMainCase{
		{name: "nil state operations are safe", nilState: true, markPR: 1, checkPR: 1, wantUpdated: false, wantMapIsNil: true},
		{name: "zero or negative pr number is no-op", markPR: 0, checkPR: 0, wantUpdated: false, wantMapIsNil: true},
		{name: "marking pr records updated for main", markPR: 101, checkPR: 101, wantUpdated: true, wantMapIsNil: false},
		{name: "different pr is not marked", markPR: 101, checkPR: 102, wantUpdated: false, wantMapIsNil: false},
		{name: "clearing only pr resets map to nil", seedPRs: []int{101}, clearPR: 101, checkPR: 101, wantUpdated: false, wantMapIsNil: true},
		{name: "clearing one pr retains other prs", seedPRs: []int{101, 102}, clearPR: 101, checkPR: 102, wantUpdated: true, wantMapIsNil: false},
		{name: "new main push sha clears updated for main", seedPRs: []int{101}, newMainSHA: "m2", checkPR: 101, wantUpdated: false, wantMapIsNil: true},
		{name: "duplicate main push sha keeps updated for main", seedPRs: []int{101}, reMainSHA: "m1", checkPR: 101, wantUpdated: true, wantMapIsNil: false},
		{name: "merged index lifecycle clears pr", seedPRs: []int{101}, idxEvent: &PRIndexEvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", MergeSHA: "m1", Lifecycle: IndexMerged}, checkPR: 101, wantUpdated: false, wantMapIsNil: true},
		{name: "closed index lifecycle clears pr", seedPRs: []int{101}, idxEvent: &PRIndexEvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Lifecycle: IndexClosed}, checkPR: 101, wantUpdated: false, wantMapIsNil: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := seedUpdatedForMainRepo(tc.nilState, tc.reMainSHA, tc.seedPRs)
			applyUpdatedForMainStep(st, tc)
			require.Equal(t, tc.wantUpdated, st.WasPRUpdatedForMain(tc.checkPR), "WasPRUpdatedForMain(%d)", tc.checkPR)
			if st != nil {
				require.Equal(t, tc.wantMapIsNil, st.UpdatedForMain == nil, "st.UpdatedForMain == nil")
			}
		})
	}
}

type queuePositionCase struct {
	name         string
	nilState     bool
	seedPR       int
	seedHead     string
	seedPos      string
	recordPR     int
	recordHead   string
	recordPos    string
	clearPR      int
	idxEvent     *PRIndexEvent
	checkPR      int
	wantRecorded bool
	wantHas      bool
	wantMapIsNil bool
}

func seedQueuePositionRepo(nilState bool, seedPR int, seedHead, seedPos string) *RepoState {
	if nilState {
		return nil
	}
	st := NewRepoState("azylman/aerial")
	if seedPR > 0 {
		st.RecordPRQueuePosition(seedPR, seedHead, seedPos)
	}
	return st
}

func applyQueuePositionStep(st *RepoState, tc queuePositionCase) bool {
	var recorded bool
	if tc.recordPR != 0 {
		recorded = st.RecordPRQueuePosition(tc.recordPR, tc.recordHead, tc.recordPos)
	}
	if tc.clearPR != 0 {
		st.ClearPRQueuePosition(tc.clearPR)
	}
	if tc.idxEvent != nil {
		st.ApplyPRIndex(*tc.idxEvent)
	}
	return recorded
}

func TestRepoState_QueuePositions(t *testing.T) {
	t.Parallel()
	tests := []queuePositionCase{
		{name: "nil state operations are safe", nilState: true, recordPR: 1, recordHead: "h1", recordPos: "1/2", checkPR: 1, wantRecorded: false, wantHas: false, wantMapIsNil: true},
		{name: "zero or negative pr number is no-op", recordPR: 0, recordHead: "h1", recordPos: "1/2", checkPR: 0, wantRecorded: false, wantHas: false, wantMapIsNil: true},
		{name: "recording queue position records head and pos", recordPR: 101, recordHead: "h1", recordPos: "1/2", checkPR: 101, wantRecorded: true, wantHas: true, wantMapIsNil: false},
		{name: "recording identical queue position returns false", seedPR: 101, seedHead: "h1", seedPos: "1/2", recordPR: 101, recordHead: "h1", recordPos: "1/2", checkPR: 101, wantRecorded: false, wantHas: true, wantMapIsNil: false},
		{name: "recording changed pos returns true", seedPR: 101, seedHead: "h1", seedPos: "1/2", recordPR: 101, recordHead: "h1", recordPos: "2/3", checkPR: 101, wantRecorded: true, wantHas: true, wantMapIsNil: false},
		{name: "recording changed head returns true", seedPR: 101, seedHead: "h1", seedPos: "1/2", recordPR: 101, recordHead: "h2", recordPos: "1/2", checkPR: 101, wantRecorded: true, wantHas: true, wantMapIsNil: false},
		{name: "different pr is not reported as having position", seedPR: 101, seedHead: "h1", seedPos: "1/2", checkPR: 102, wantHas: false, wantMapIsNil: false},
		{name: "clearing only pr resets map to nil", seedPR: 101, seedHead: "h1", seedPos: "1/2", clearPR: 101, checkPR: 101, wantHas: false, wantMapIsNil: true},
		{name: "merged index lifecycle clears queue position", seedPR: 101, seedHead: "h1", seedPos: "1/2", idxEvent: &PRIndexEvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", MergeSHA: "m1", Lifecycle: IndexMerged}, checkPR: 101, wantHas: false, wantMapIsNil: true},
		{name: "closed index lifecycle clears queue position", seedPR: 101, seedHead: "h1", seedPos: "1/2", idxEvent: &PRIndexEvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Lifecycle: IndexClosed}, checkPR: 101, wantHas: false, wantMapIsNil: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := seedQueuePositionRepo(tc.nilState, tc.seedPR, tc.seedHead, tc.seedPos)
			gotRecorded := applyQueuePositionStep(st, tc)
			if tc.recordPR != 0 {
				require.Equal(t, tc.wantRecorded, gotRecorded, "RecordPRQueuePosition(%d, %q, %q)", tc.recordPR, tc.recordHead, tc.recordPos)
			}
			require.Equal(t, tc.wantHas, st.HasPRQueuePosition(tc.checkPR), "HasPRQueuePosition(%d)", tc.checkPR)
			if st != nil {
				require.Equal(t, tc.wantMapIsNil, st.QueuePositions == nil, "st.QueuePositions == nil")
			}
		})
	}
}

type blockedHeadsCase struct {
	name          string
	nilState      bool
	seedPR        int
	seedHead      string
	seedPos       string
	markPR        int
	markHead      string
	clearPR       int
	idxEvent      *PRIndexEvent
	checkPR       int
	checkHead     string
	wantIsBlocked bool
	wantMapIsNil  bool
}

func seedBlockedHeadsRepo(nilState bool, seedPR int, seedHead, seedPos string) *RepoState {
	if nilState {
		return nil
	}
	st := NewRepoState("azylman/aerial")
	if seedPR > 0 && seedHead != "" {
		st.MarkPRHeadBlocked(seedPR, seedHead)
		if seedPos != "" {
			st.RecordPRQueuePosition(seedPR, seedHead, seedPos)
		}
	}
	return st
}

func applyBlockedHeadsStep(st *RepoState, tc blockedHeadsCase) {
	if tc.markPR != 0 {
		st.MarkPRHeadBlocked(tc.markPR, tc.markHead)
	}
	if tc.clearPR != 0 {
		st.ClearPRHeadBlocked(tc.clearPR)
	}
	if tc.idxEvent != nil {
		st.ApplyPRIndex(*tc.idxEvent)
	}
}

func TestRepoState_BlockedHeads(t *testing.T) {
	t.Parallel()
	tests := []blockedHeadsCase{
		{name: "nil state operations are safe", nilState: true, markPR: 1, markHead: "h1", checkPR: 1, checkHead: "h1", wantIsBlocked: false, wantMapIsNil: true},
		{name: "zero or negative pr number is no-op", markPR: 0, markHead: "h1", checkPR: 0, checkHead: "h1", wantIsBlocked: false, wantMapIsNil: true},
		{name: "empty head sha is no-op", markPR: 101, markHead: "", checkPR: 101, checkHead: "h1", wantIsBlocked: false, wantMapIsNil: true},
		{name: "mark records pr blocked at head sha and clears queue pos", seedPR: 101, seedHead: "h0", seedPos: "1/2", markPR: 101, markHead: "h1", checkPR: 101, checkHead: "h1", wantIsBlocked: true, wantMapIsNil: false},
		{name: "different head sha is not reported as blocked", seedPR: 101, seedHead: "h1", checkPR: 101, checkHead: "h2", wantIsBlocked: false, wantMapIsNil: false},
		{name: "different pr is not reported as blocked", seedPR: 101, seedHead: "h1", checkPR: 102, checkHead: "h1", wantIsBlocked: false, wantMapIsNil: false},
		{name: "clear removes blocked head", seedPR: 101, seedHead: "h1", clearPR: 101, checkPR: 101, checkHead: "h1", wantIsBlocked: false, wantMapIsNil: false},
		{name: "apply index with same head retains block", seedPR: 101, seedHead: "h1", idxEvent: &PRIndexEvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Lifecycle: IndexActive}, checkPR: 101, checkHead: "h1", wantIsBlocked: true, wantMapIsNil: false},
		{name: "apply index with new head clears blocked head", seedPR: 101, seedHead: "h1", idxEvent: &PRIndexEvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h2", Lifecycle: IndexActive}, checkPR: 101, checkHead: "h1", wantIsBlocked: false, wantMapIsNil: false},
		{name: "apply index with merged clears blocked head", seedPR: 101, seedHead: "h1", idxEvent: &PRIndexEvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", MergeSHA: "m1", Lifecycle: IndexMerged}, checkPR: 101, checkHead: "h1", wantIsBlocked: false, wantMapIsNil: false},
		{name: "apply index with closed clears blocked head", seedPR: 101, seedHead: "h1", idxEvent: &PRIndexEvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Lifecycle: IndexClosed}, checkPR: 101, checkHead: "h1", wantIsBlocked: false, wantMapIsNil: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := seedBlockedHeadsRepo(tc.nilState, tc.seedPR, tc.seedHead, tc.seedPos)
			applyBlockedHeadsStep(st, tc)
			require.Equal(t, tc.wantIsBlocked, st.IsPRHeadBlocked(tc.checkPR, tc.checkHead), "IsPRHeadBlocked(%d, %q)", tc.checkPR, tc.checkHead)
			if st != nil {
				require.Equal(t, tc.wantMapIsNil, st.BlockedHeads == nil, "st.BlockedHeads == nil")
			}
			if tc.seedPos != "" && st != nil {
				require.False(t, st.HasPRQueuePosition(tc.seedPR), "st.HasPRQueuePosition(%d) after mark", tc.seedPR)
			}
		})
	}
}

func TestRepoState_PriorUndeployedMergedPRNumbers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		nilState  bool
		mainPush  []string
		seed      []PRIndexEvent
		anchorPR  int
		anchorSHA string
		want      []int
	}{
		{name: "nil state returns nil", nilState: true, anchorPR: 102, anchorSHA: "m2"},
		{
			name:     "main push order selects earlier undeployed merged prs only",
			mainPush: []string{"m1", "m2", "m3"},
			seed: []PRIndexEvent{
				idxActive(101, "h1", "feat-1", 0), idxMerged(101, "h1", "m1"),
				idxActive(102, "h2", "feat-2", 0), idxMerged(102, "h2", "m2"),
				idxActive(103, "h3", "feat-3", 0), idxMerged(103, "h3", "m3"),
				idxActive(104, "h4", "feat-4", 0), idxClosed(104, "h4"),
			},
			anchorPR: 102, anchorSHA: "m2",
			want: []int{101},
		},
		{
			name:     "already deployed pr is excluded",
			mainPush: []string{"m1", "m2", "m3"},
			seed: []PRIndexEvent{
				idxActive(101, "h1", "feat-1", 0), idxMerged(101, "h1", "m1"), idxDeployed(101, 0),
				idxActive(102, "h2", "feat-2", 0), idxMerged(102, "h2", "m2"),
				idxActive(103, "h3", "feat-3", 0), idxMerged(103, "h3", "m3"),
			},
			anchorPR: 103, anchorSHA: "m3",
			want: []int{102},
		},
		{
			name: "merged seq fallback orders when main push index misses shas",
			seed: []PRIndexEvent{
				idxActive(101, "h1", "feat-1", 0), idxMerged(101, "h1", "m1"),
				idxActive(102, "h2", "feat-2", 0), idxMerged(102, "h2", "m2"),
				idxActive(103, "h3", "feat-3", 0), idxMerged(103, "h3", "m3"),
			},
			anchorPR: 102, anchorSHA: "m2",
			want: []int{101},
		},
		{
			name:     "direct main commit matching latest main sha selects all undeployed merged prs",
			mainPush: []string{"m1", "direct"},
			seed: []PRIndexEvent{
				idxActive(101, "h1", "feat-1", 0), idxMerged(101, "h1", "m1"),
				idxActive(102, "h2", "feat-2", 0), idxMerged(102, "h2", "m2"),
				idxActive(103, "h3", "feat-3", 0), idxClosed(103, "h3"),
			},
			anchorPR: 0, anchorSHA: "direct",
			want: []int{101, 102},
		},
		{
			name:     "reopened pr clears merged status and is excluded",
			mainPush: []string{"m1", "m2"},
			seed: []PRIndexEvent{
				idxActive(101, "h1", "feat-1", 0), idxMerged(101, "h1", "m1"), idxActive(101, "h1b", "feat-1", 1),
				idxActive(102, "h2", "feat-2", 0), idxMerged(102, "h2", "m2"),
			},
			anchorPR: 102, anchorSHA: "m2",
		},
		{
			name:     "deployed on active pr before merge still sweeps after merge",
			mainPush: []string{"m1", "m2"},
			seed: []PRIndexEvent{
				idxActive(101, "h1", "feat-1", 0), idxDeployed(101, 0), idxMerged(101, "h1", "m1"),
				idxActive(102, "h2", "feat-2", 0), idxMerged(102, "h2", "m2"),
			},
			anchorPR: 102, anchorSHA: "m2",
			want: []int{101},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var st *RepoState
			if !tc.nilState {
				st = seededRepoState(tc.seed, nil)
				for _, sha := range tc.mainPush {
					st.RecordMainPushSHA(sha)
				}
			}
			got := st.PriorUndeployedMergedPRNumbers(tc.anchorPR, tc.anchorSHA)
			require.Equal(t, tc.want, got, "PriorUndeployedMergedPRNumbers(%d, %q)", tc.anchorPR, tc.anchorSHA)
		})
	}
}

func TestRepoState_EvictClosedPRsProtectsUndeployedMerged(t *testing.T) {
	t.Parallel()
	closed := closedPRs(2, MaxClosedPRsIndexed+5)
	seed := make([]PRIndexEvent, 0, 2+len(closed))
	seed = append(seed,
		idxActive(1, "h1", "feat-1", 0),
		idxMerged(1, "h1", "m1"),
	)
	seed = append(seed, closed...)
	st := seededRepoState(seed, nil)
	got, ok := st.PRStatus(1)
	require.True(t, ok, "PRStatus(1) ok")
	require.True(t, got.Merged, "PRStatus(1) want merged PR preserved: %+v", got)
	require.False(t, got.Deployed, "PRStatus(1) want undeployed PR preserved: %+v", got)
}

// deployingPRs lists the PRs whose routing status is deploying, ascending.
func deployingPRs(st *RepoState) []int {
	var out []int
	for pr, status := range st.PRs {
		if status != nil && status.Deploying {
			out = append(out, pr)
		}
	}
	slices.Sort(out)
	return out
}
