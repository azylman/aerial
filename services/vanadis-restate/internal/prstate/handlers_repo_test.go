package prstate

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
)

// Hermetic fakes for RepoHandlers: no I/O, clocks, or sleeps. The Restate
// bindings for these seams are proven in service_test.go.

type sentPR struct {
	handler string
	ev      PREvent
}

// fakePRSender records every send; sends to failPR return errFakeSend.
type fakePRSender struct {
	failPR int
	calls  []sentPR
}

func (f *fakePRSender) SendPR(ctx context.Context, handler string, ev PREvent) error {
	_ = ctx
	f.calls = append(f.calls, sentPR{handler: handler, ev: ev})
	if f.failPR != 0 && ev.PRNumber == f.failPR {
		return errFakeSend
	}
	return nil
}

type selfCall struct {
	kind  string
	repo  string
	sha   string
	id    uint64
	delay time.Duration
}

// fakeSelfScheduler records every delayed self-send; fail makes each fail.
type fakeSelfScheduler struct {
	fail  bool
	calls []selfCall
}

func (f *fakeSelfScheduler) ScheduleHeldReplay(ctx context.Context, repo, sha string, delay time.Duration) error {
	_ = ctx
	f.calls = append(f.calls, selfCall{kind: "replay", repo: repo, sha: sha, delay: delay})
	if f.fail {
		return errFakeSchedule
	}
	return nil
}

func (f *fakeSelfScheduler) ScheduleHeldExpiry(ctx context.Context, repo string, id uint64, delay time.Duration) error {
	_ = ctx
	f.calls = append(f.calls, selfCall{kind: "expiry", repo: repo, id: id, delay: delay})
	if f.fail {
		return errFakeSchedule
	}
	return nil
}

var (
	errFakeSend     = errors.New("fake pr send failed")
	errFakeLoad     = errors.New("fake repo load failed")
	errFakeSchedule = errors.New("fake self schedule failed")
)

// repoSeed describes the RepoState a row starts from; the zero value means
// no state was ever saved.
type repoSeed struct {
	index     []PRIndexEvent
	mains     []string
	held      []SHAEvent
	fannedOut string
}

func (s repoSeed) empty() bool {
	return len(s.index) == 0 && len(s.mains) == 0 && len(s.held) == 0
}

func seedRepoStore(seed repoSeed, loadErr bool) *MemRepoStore {
	store := NewMemRepoStore()
	if !seed.empty() {
		st := NewRepoState("azylman/aerial")
		for _, sha := range seed.mains {
			st.RecordMainPushSHA(sha)
		}
		for _, ev := range seed.held {
			st.HoldSHAEvent(SHAKindCheckRun, ev)
		}
		for _, ev := range seed.index {
			st.ApplyPRIndex(ev)
		}
		st.FannedOutMainSHA = seed.fannedOut
		store.SaveRepo(st)
	}
	if loadErr {
		store.FailLoads(errFakeLoad)
	}
	return store
}

func loadRepoForTest(t *testing.T, store *MemRepoStore) *RepoState {
	t.Helper()
	st, err := store.LoadRepo("azylman/aerial")
	require.NoError(t, err, "LoadRepo err")
	return st
}

func mainAdvanced(pr int) sentPR {
	return sentPR{handler: prwire.PRHandlerMainAdvanced, ev: PREvent{Event: "main_advanced", Repo: "azylman/aerial", PRNumber: pr}}
}

func heldCheck(sha string) SHAEvent {
	return SHAEvent{Repo: "azylman/aerial", SHA: sha, Handler: prwire.PRHandlerCheckFailed, Event: PREvent{Event: "check_failed", CheckName: "ci"}}
}

func checkErr(t *testing.T, err error, wantErr bool, wantInvalid bool) {
	t.Helper()
	if wantErr {
		require.Error(t, err)
	} else {
		require.NoError(t, err)
	}
	if wantInvalid {
		require.ErrorIs(t, err, ErrInvalidRepoEvent)
	} else {
		require.NotErrorIs(t, err, ErrInvalidRepoEvent)
	}
}

func assertSent(t *testing.T, got []sentPR, want []sentPR) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	require.Equal(t, want, got, "sent")
}

func assertSelf(t *testing.T, got []selfCall, want []selfCall) {
	t.Helper()
	if len(got) == 0 && len(want) == 0 {
		return
	}
	require.Equal(t, want, got, "self sends")
}

func seedMainIndex50() []string {
	out := make([]string, 0, 50)
	for i := range 50 {
		out = append(out, fmt.Sprintf("base%02d", i))
	}
	return out
}

func TestRepoHandlers_HandleMainPush(t *testing.T) {
	t.Parallel()
	openTwoClosedOne := []PRIndexEvent{idxActive(101, "h1", "", 0), idxActive(102, "h2", "", 0), idxActive(103, "h3", "", 0), idxClosed(103, "h3")}
	tests := []struct {
		name           string
		seed           repoSeed
		loadErr        bool
		failPR         int
		ev             RepoEvent
		wantErr        bool
		wantInvalid    bool
		wantLatest     string
		wantIndexLen   int
		wantIndexFirst string
		wantTouched    []string
		wantSent       []sentPR
	}{
		{name: "fresh push records sha", ev: RepoEvent{Repo: "azylman/aerial", MainSHA: "MainSHA1"}, wantLatest: "mainsha1", wantIndexLen: 1, wantIndexFirst: "mainsha1"},
		{name: "new sha fans out to open prs only", seed: repoSeed{mains: []string{"mainsha1"}, index: openTwoClosedOne}, ev: RepoEvent{Repo: "azylman/aerial", MainSHA: "mainsha2"}, wantLatest: "mainsha2", wantIndexLen: 2, wantIndexFirst: "mainsha1", wantTouched: []string{"azylman/aerial#101", "azylman/aerial#102", "azylman/aerial#103"}, wantSent: []sentPR{mainAdvanced(101), mainAdvanced(102)}},
		{name: "duplicate sha sends nothing", seed: repoSeed{mains: []string{"mainsha1"}, index: openTwoClosedOne, fannedOut: "mainsha1"}, ev: RepoEvent{Repo: "azylman/aerial", MainSHA: "mainsha1"}, wantLatest: "mainsha1", wantIndexLen: 1, wantIndexFirst: "mainsha1", wantTouched: []string{"azylman/aerial#101", "azylman/aerial#102", "azylman/aerial#103"}},
		{name: "duplicate sha still records a new pr key", seed: repoSeed{mains: []string{"mainsha1"}, fannedOut: "mainsha1"}, ev: RepoEvent{Repo: "azylman/aerial", MainSHA: "mainsha1", PRNumber: 104}, wantLatest: "mainsha1", wantIndexLen: 1, wantIndexFirst: "mainsha1", wantTouched: []string{"azylman/aerial#104"}},
		{name: "index bounds at fifty", seed: repoSeed{mains: seedMainIndex50()}, ev: RepoEvent{Repo: "azylman/aerial", MainSHA: "newsha99"}, wantLatest: "newsha99", wantIndexLen: 50, wantIndexFirst: "base01"},
		{name: "failing send never starves later prs", seed: repoSeed{mains: []string{"mainsha1"}, index: openTwoClosedOne}, failPR: 101, ev: RepoEvent{Repo: "azylman/aerial", MainSHA: "mainsha2"}, wantErr: true, wantLatest: "mainsha2", wantIndexLen: 2, wantIndexFirst: "mainsha1", wantTouched: []string{"azylman/aerial#101", "azylman/aerial#102", "azylman/aerial#103"}, wantSent: []sentPR{mainAdvanced(101), mainAdvanced(102)}},
		{name: "load error surfaces", loadErr: true, ev: RepoEvent{Repo: "azylman/aerial", MainSHA: "mainsha1"}, wantErr: true},
		{name: "empty sha is invalid", ev: RepoEvent{Repo: "azylman/aerial"}, wantErr: true, wantInvalid: true},
		{name: "zero sha is invalid", ev: RepoEvent{Repo: "azylman/aerial", MainSHA: "0000000"}, wantErr: true, wantInvalid: true},
		{name: "empty repo is invalid", ev: RepoEvent{MainSHA: "mainsha1"}, wantErr: true, wantInvalid: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := seedRepoStore(tc.seed, tc.loadErr)
			sender := &fakePRSender{failPR: tc.failPR}
			err := testRepoHandlers(t, store, sender, nil).HandleMainPush(context.Background(), tc.ev)
			checkErr(t, err, tc.wantErr, tc.wantInvalid)
			assertSent(t, sender.calls, tc.wantSent)
			if tc.wantLatest == "" {
				return
			}
			st := loadRepoForTest(t, store)
			require.Equal(t, tc.wantLatest, st.LatestMainSHA, "latest main SHA")
			require.Len(t, st.MainPushIndex, tc.wantIndexLen, "main push index")
			require.Equal(t, tc.wantIndexFirst, st.MainPushIndex[0], "main push index first")
			require.Equal(t, tc.wantTouched, st.TouchedPRKeys, "touched")
		})
	}
}

func TestRepoHandlers_HandlePRIndex(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		seed        repoSeed
		loadErr     bool
		failSched   bool
		ev          PRIndexEvent
		probeSHA    string
		wantErr     bool
		wantInvalid bool
		wantPR      int
		wantSelf    []selfCall
	}{
		{name: "indexes head of a new pr", ev: idxActive(101, "h1", "feat", 0), probeSHA: "h1", wantPR: 101},
		{name: "held merge sha schedules a delayed replay", seed: repoSeed{held: []SHAEvent{heldCheck("m9")}}, ev: idxMerged(101, "h1", "M9"), probeSHA: "m9", wantPR: 101, wantSelf: []selfCall{{kind: "replay", repo: "azylman/aerial", sha: "m9", delay: time.Second}}},
		{name: "unchanged update keeps the index", seed: repoSeed{index: []PRIndexEvent{idxActive(101, "h1", "feat", 0)}}, ev: idxActive(101, "h1", "feat", 0), probeSHA: "h1", wantPR: 101},
		{name: "replay schedule failure persists nothing", seed: repoSeed{held: []SHAEvent{heldCheck("m9")}}, failSched: true, ev: idxMerged(101, "h1", "m9"), probeSHA: "m9", wantErr: true, wantSelf: []selfCall{{kind: "replay", repo: "azylman/aerial", sha: "m9", delay: time.Second}}},
		{name: "load error surfaces", loadErr: true, ev: idxActive(101, "h1", "feat", 0), wantErr: true},
		{name: "missing pr number is invalid", ev: idxActive(0, "h1", "feat", 0), wantErr: true, wantInvalid: true},
		{name: "empty repo is invalid", ev: PRIndexEvent{PRNumber: 101, HeadSHA: "h1"}, wantErr: true, wantInvalid: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := seedRepoStore(tc.seed, tc.loadErr)
			self := &fakeSelfScheduler{fail: tc.failSched}
			err := testRepoHandlers(t, store, nil, self).HandlePRIndex(context.Background(), tc.ev)
			checkErr(t, err, tc.wantErr, tc.wantInvalid)
			assertSelf(t, self.calls, tc.wantSelf)
			if tc.loadErr {
				return
			}
			st, err := store.LoadRepo("azylman/aerial")
			require.NoError(t, err, "LoadRepo")
			var pr int
			if entry, ok := st.ResolveSHA(tc.probeSHA); ok {
				pr = entry.PRNumber
			}
			require.Equal(t, tc.wantPR, pr, "ResolveSHA(%q)", tc.probeSHA)
		})
	}
}

func heldFill(n int) []SHAEvent {
	out := make([]SHAEvent, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, heldCheck(fmt.Sprintf("q%02d", i)))
	}
	return out
}

func TestRepoHandlers_RouteBySHA(t *testing.T) {
	t.Parallel()
	indexed := []PRIndexEvent{idxActive(101, "abc123", "feat-a", 0)}
	tests := []struct {
		name           string
		seed           repoSeed
		loadErr        bool
		failPR         int
		failSched      bool
		kind           string
		ev             SHAEvent
		wantErr        bool
		wantInvalid    bool
		wantForwarded  bool
		wantPR         int
		wantHeldID     uint64
		wantEvictedIDs []uint64
		wantSent       []sentPR
		wantSelf       []selfCall
		wantHeld       []string
	}{
		{name: "check run hit forwards with pr branch and head", seed: repoSeed{index: indexed}, kind: SHAKindCheckRun, ev: SHAEvent{Repo: "azylman/aerial", SHA: "ABC123", Handler: prwire.PRHandlerCheckFailed, Event: PREvent{Event: "check_failed", CheckName: "ci"}}, wantForwarded: true, wantPR: 101, wantSent: []sentPR{{handler: prwire.PRHandlerCheckFailed, ev: PREvent{Event: "check_failed", Repo: "azylman/aerial", PRNumber: 101, Branch: "feat-a", HeadSHA: "abc123", CheckName: "ci"}}}},
		{name: "workflow run hit keeps event branch and head", seed: repoSeed{index: indexed}, kind: SHAKindWorkflowRun, ev: SHAEvent{Repo: "azylman/aerial", SHA: "abc123", Handler: prwire.PRHandlerCheckPassed, Event: PREvent{Event: "check_passed", Branch: "own", HeadSHA: "abc123"}}, wantForwarded: true, wantPR: 101, wantSent: []sentPR{{handler: prwire.PRHandlerCheckPassed, ev: PREvent{Event: "check_passed", Repo: "azylman/aerial", PRNumber: 101, Branch: "own", HeadSHA: "abc123"}}}},
		{name: "push hit fills merge sha", seed: repoSeed{index: []PRIndexEvent{idxActive(101, "h1", "feat-a", 0), idxMerged(101, "h1", "m1")}}, kind: SHAKindPush, ev: SHAEvent{Repo: "azylman/aerial", SHA: "m1", Handler: prwire.PRHandlerMerged, Event: PREvent{Event: "merged"}}, wantForwarded: true, wantPR: 101, wantSent: []sentPR{{handler: prwire.PRHandlerMerged, ev: PREvent{Event: "merged", Repo: "azylman/aerial", PRNumber: 101, Branch: "feat-a", MergeSHA: "m1"}}}},
		{name: "miss holds and schedules expiry", kind: SHAKindPush, ev: SHAEvent{Repo: "azylman/aerial", SHA: "m2", Handler: prwire.PRHandlerMerged}, wantHeldID: 1, wantSelf: []selfCall{{kind: "expiry", repo: "azylman/aerial", id: 1, delay: 30 * time.Minute}}, wantHeld: []string{"m2"}},
		{name: "miss at capacity evicts oldest held", seed: repoSeed{held: heldFill(64)}, kind: SHAKindPush, ev: SHAEvent{Repo: "azylman/aerial", SHA: "m2", Handler: prwire.PRHandlerMerged}, wantHeldID: 65, wantEvictedIDs: []uint64{1}, wantSelf: []selfCall{{kind: "expiry", repo: "azylman/aerial", id: 65, delay: 30 * time.Minute}}, wantHeld: append(numberedSHAs(64)[1:], "m2")},
		{name: "expiry schedule failure persists nothing", failSched: true, kind: SHAKindCheckRun, ev: heldCheck("m2"), wantErr: true, wantSelf: []selfCall{{kind: "expiry", repo: "azylman/aerial", id: 1, delay: 30 * time.Minute}}},
		{name: "forward failure surfaces", seed: repoSeed{index: indexed}, failPR: 101, kind: SHAKindCheckRun, ev: heldCheck("abc123"), wantErr: true, wantSent: []sentPR{{handler: prwire.PRHandlerCheckFailed, ev: PREvent{Event: "check_failed", Repo: "azylman/aerial", PRNumber: 101, Branch: "feat-a", HeadSHA: "abc123", CheckName: "ci"}}}},
		{name: "load error surfaces", loadErr: true, kind: SHAKindCheckRun, ev: heldCheck("abc123"), wantErr: true},
		{name: "verdict handler is not routable", kind: SHAKindCheckRun, ev: SHAEvent{Repo: "azylman/aerial", SHA: "abc123", Handler: prwire.PRHandlerCIRecovered}, wantErr: true, wantInvalid: true},
		{name: "handler outside the kind allowlist is invalid", kind: SHAKindPush, ev: SHAEvent{Repo: "azylman/aerial", SHA: "abc123", Handler: prwire.PRHandlerCheckFailed}, wantErr: true, wantInvalid: true},
		{name: "zero sha is invalid", kind: SHAKindCheckRun, ev: heldCheck("0000000"), wantErr: true, wantInvalid: true},
		{name: "empty repo is invalid", kind: SHAKindCheckRun, ev: SHAEvent{SHA: "abc123", Handler: prwire.PRHandlerCheckFailed}, wantErr: true, wantInvalid: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := seedRepoStore(tc.seed, tc.loadErr)
			sender := &fakePRSender{failPR: tc.failPR}
			self := &fakeSelfScheduler{fail: tc.failSched}
			out, err := testRepoHandlers(t, store, sender, self).RouteBySHA(context.Background(), tc.kind, tc.ev)
			checkErr(t, err, tc.wantErr, tc.wantInvalid)
			var evictedIDs []uint64
			for _, e := range out.Evicted {
				evictedIDs = append(evictedIDs, e.ID)
			}
			require.Equal(t, tc.wantForwarded, out.Forwarded, "outcome forwarded")
			require.Equal(t, tc.wantPR, out.PRNumber, "outcome pr")
			require.Equal(t, tc.wantHeldID != 0, out.Held, "outcome held")
			require.Equal(t, tc.wantHeldID, out.HeldID, "outcome held ID")
			require.Equal(t, tc.wantEvictedIDs, evictedIDs, "outcome evicted")
			assertSent(t, sender.calls, tc.wantSent)
			assertSelf(t, self.calls, tc.wantSelf)
			if tc.loadErr {
				return
			}
			if st := loadRepoForTest(t, store); st != nil || len(tc.wantHeld) > 0 {
				require.Equal(t, tc.wantHeld, heldSHAs(st), "held")
			}
		})
	}
}

func TestRepoHandlers_ReplayHeld(t *testing.T) {
	t.Parallel()
	pushHeld := SHAEvent{Repo: "azylman/aerial", SHA: "m1", Handler: prwire.PRHandlerMerged, Event: PREvent{Event: "merged"}}
	mergedIndex := []PRIndexEvent{idxActive(101, "h1", "feat-a", 0), idxMerged(101, "h1", "m1")}
	tests := []struct {
		name        string
		seed        repoSeed
		loadErr     bool
		failPR      int
		sha         string
		wantErr     bool
		wantInvalid bool
		wantSent    []sentPR
		wantHeld    []string
	}{
		{name: "resolved sha forwards its held events and keeps others", seed: repoSeed{held: []SHAEvent{pushHeld, heldCheck("zz")}, index: mergedIndex}, sha: "M1", wantSent: []sentPR{{handler: prwire.PRHandlerMerged, ev: PREvent{Event: "merged", Repo: "azylman/aerial", PRNumber: 101, Branch: "feat-a", HeadSHA: "m1"}}}, wantHeld: []string{"zz"}},
		{name: "unresolved sha stays held", seed: repoSeed{held: []SHAEvent{heldCheck("zz")}}, sha: "zz", wantHeld: []string{"zz"}},
		{name: "resolved sha without held events is a no-op", seed: repoSeed{index: mergedIndex}, sha: "m1"},
		{name: "missing state is a no-op", sha: "m1"},
		{name: "forward failure keeps events held", seed: repoSeed{held: []SHAEvent{pushHeld}, index: mergedIndex}, failPR: 101, sha: "m1", wantErr: true, wantSent: []sentPR{{handler: prwire.PRHandlerMerged, ev: PREvent{Event: "merged", Repo: "azylman/aerial", PRNumber: 101, Branch: "feat-a", HeadSHA: "m1"}}}, wantHeld: []string{"m1"}},
		{name: "load error surfaces", loadErr: true, sha: "m1", wantErr: true},
		{name: "zero sha is invalid", sha: "0000000", wantErr: true, wantInvalid: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := seedRepoStore(tc.seed, tc.loadErr)
			sender := &fakePRSender{failPR: tc.failPR}
			err := testRepoHandlers(t, store, sender, nil).ReplayHeld(context.Background(), "azylman/aerial", tc.sha)
			checkErr(t, err, tc.wantErr, tc.wantInvalid)
			assertSent(t, sender.calls, tc.wantSent)
			if tc.loadErr || tc.wantInvalid {
				return
			}
			require.Equal(t, tc.wantHeld, heldSHAs(loadRepoForTest(t, store)), "held")
		})
	}
}

func TestRepoHandlers_ExpireHeld(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		seed        repoSeed
		loadErr     bool
		repo        string
		id          uint64
		want        bool
		wantErr     bool
		wantInvalid bool
		wantHeld    []string
	}{
		{name: "still held event expires", seed: repoSeed{held: []SHAEvent{heldCheck("a1"), heldCheck("b2")}}, repo: "azylman/aerial", id: 1, want: true, wantHeld: []string{"b2"}},
		{name: "replayed id reports false", seed: repoSeed{held: []SHAEvent{heldCheck("a1")}}, repo: "azylman/aerial", id: 7, wantHeld: []string{"a1"}},
		{name: "missing state reports false", repo: "azylman/aerial", id: 1},
		{name: "load error surfaces", loadErr: true, repo: "azylman/aerial", id: 1, wantErr: true},
		{name: "empty repo is invalid", repo: "", id: 1, wantErr: true, wantInvalid: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := seedRepoStore(tc.seed, tc.loadErr)
			got, err := testRepoHandlers(t, store, nil, nil).ExpireHeld(context.Background(), tc.repo, tc.id)
			checkErr(t, err, tc.wantErr, tc.wantInvalid)
			require.Equal(t, tc.want, got, "ExpireHeld")
			if tc.wantErr {
				return
			}
			require.Equal(t, tc.wantHeld, heldSHAs(loadRepoForTest(t, store)), "held")
		})
	}
}

// TestNewRepoHandlers pins that every RepoHandlers dependency is required.
func TestNewRepoHandlers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		store   RepoStateStore
		prs     PRSender
		self    RepoSelfScheduler
		wantErr bool
	}{
		{name: "every dependency builds", store: NewMemRepoStore(), prs: &fakePRSender{}, self: &fakeSelfScheduler{}},
		{name: "nil store fails", prs: &fakePRSender{}, self: &fakeSelfScheduler{}, wantErr: true},
		{name: "nil pr sender fails", store: NewMemRepoStore(), self: &fakeSelfScheduler{}, wantErr: true},
		{name: "nil self scheduler fails", store: NewMemRepoStore(), prs: &fakePRSender{}, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h, err := NewRepoHandlers(tc.store, tc.prs, tc.self)
			if tc.wantErr {
				require.ErrorIs(t, err, errNilDependency)
				require.Nil(t, h)
			} else {
				require.NotErrorIs(t, err, errNilDependency)
				require.NotNil(t, h)
			}
		})
	}
}

func TestResolvePromotionPR(t *testing.T) {
	t.Parallel()
	st := loadRepoForTest(t, seedRepoStore(repoSeed{index: []PRIndexEvent{idxActive(101, "h1", "feat-a", 0), idxMerged(101, "h1", "m1")}}, false))
	tests := []struct {
		name       string
		ev         RepoEvent
		wantPR     int
		wantBranch string
		wantFactPR int
	}{
		{name: "already has pr number", ev: RepoEvent{PRNumber: 9, HeadSHA: "m1", Branch: "own"}, wantPR: 9, wantBranch: "own"},
		{name: "unresolved sha stays untracked", ev: RepoEvent{HeadSHA: "unknown"}, wantPR: 0},
		{
			name: "resolved sha fills pr branch and facts",
			ev: RepoEvent{
				HeadSHA:           "m1",
				Facts:             []prwire.PRLifecycleEvent{{Event: "deploy_started"}},
				DeployFailedFacts: []prwire.PRLifecycleEvent{{Event: "deploy_failed", PRNumber: 7}},
			},
			wantPR: 101, wantBranch: "feat-a", wantFactPR: 101,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := resolvePromotionPR(st, tc.ev)
			require.Equal(t, tc.wantPR, got.PRNumber)
			require.Equal(t, tc.wantBranch, got.Branch)
			if len(got.Facts) > 0 {
				require.Equal(t, tc.wantFactPR, got.Facts[0].PRNumber)
			}
			if len(got.DeployFailedFacts) > 0 {
				require.Equal(t, 7, got.DeployFailedFacts[0].PRNumber)
			}
		})
	}
}
