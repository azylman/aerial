package prstate

import (
	"context"
	"fmt"
	"maps"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
)

// updateResult is one canned update-branch answer.
type updateResult struct {
	outcome UpdateBranchOutcome
	err     *GitHubError
}

// fetchResult is one canned PR read.
type fetchResult struct {
	pr  GitHubPR
	err *GitHubError
}

// mergeResult is one canned merge-pull-request answer.
type mergeResult struct {
	outcome MergePROutcome
	err     *GitHubError
}

// fakeGitHub is the hermetic GitHubEffector: canned answers per PR or SHA
// and an ordered call log.
type fakeGitHub struct {
	mu           sync.Mutex
	prs          []GitHubPR
	listErr      *GitHubError
	blocked      map[string]bool
	emptyChecks  map[string]bool
	updates      map[int]updateResult
	fetches      map[int]fetchResult
	mergeability fetchResult
	merge        mergeResult
	rerunErr     *GitHubError
	autoMergeErr *GitHubError
	calls        []string
}

func (f *fakeGitHub) record(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakeGitHub) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *fakeGitHub) ListOpenPRs(_ context.Context, repo string) ([]GitHubPR, *GitHubError) {
	f.record("list " + repo)
	return f.prs, f.listErr
}

func (f *fakeGitHub) HeadCheckStatus(_ context.Context, _ string, sha string) HeadCheckStatus {
	f.record("checks " + sha)
	if f.emptyChecks[sha] {
		return HeadCheckEmpty
	}
	if f.blocked[sha] {
		return HeadCheckBlocked
	}
	return HeadCheckClear
}

func (f *fakeGitHub) UpdateBranch(_ context.Context, _ string, prNumber int) (UpdateBranchOutcome, *GitHubError) {
	f.record(fmt.Sprintf("update %d", prNumber))
	r := f.updates[prNumber]
	return r.outcome, r.err
}

func (f *fakeGitHub) FetchPR(_ context.Context, _ string, prNumber int) (GitHubPR, *GitHubError) {
	f.record(fmt.Sprintf("fetch %d", prNumber))
	r := f.fetches[prNumber]
	return r.pr, r.err
}

func (f *fakeGitHub) FetchPRMergeability(_ context.Context, _ string, prNumber int) (GitHubPR, *GitHubError) {
	f.record(fmt.Sprintf("mergeability %d", prNumber))
	return f.mergeability.pr, f.mergeability.err
}

func (f *fakeGitHub) RerunFailedJobs(_ context.Context, _ string, runID int64) *GitHubError {
	f.record(fmt.Sprintf("rerun %d", runID))
	return f.rerunErr
}

func (f *fakeGitHub) EnableAutoMerge(_ context.Context, nodeID string) *GitHubError {
	f.record("automerge " + nodeID)
	return f.autoMergeErr
}

func (f *fakeGitHub) MergePullRequest(_ context.Context, _ string, prNumber int, headSHA, mergeMethod string) (MergePROutcome, *GitHubError) {
	f.record(fmt.Sprintf("merge %d %s %s", prNumber, headSHA, mergeMethod))
	return f.merge.outcome, f.merge.err
}

// openGitHubPR is one open auto-merge PR by author on head sha.
func openGitHubPR(n int, author, sha string) GitHubPR {
	return GitHubPR{
		Number:    n,
		State:     "open",
		Title:     fmt.Sprintf("PR %d", n),
		AutoMerge: &GitHubAutoMerge{MergeMethod: "squash"},
		User:      GitHubUser{Login: author},
		Head:      GitHubPRRef{Ref: fmt.Sprintf("b%d", n), SHA: sha},
	}
}

// openGitHubManualPR is one open manual PR (without auto-merge) by author on head sha.
func openGitHubManualPR(n int, author, sha string) GitHubPR {
	pr := openGitHubPR(n, author, sha)
	pr.AutoMerge = nil
	return pr
}

func queueCheckStatusSent(repo string, pr int, branch, sha, pos string, seq uint64) sentPR {
	return sentPR{
		handler: prwire.PRHandlerCheckStatus,
		ev: PREvent{
			Event:      "check_updated",
			Repo:       repo,
			PRNumber:   pr,
			HeadSHA:    sha,
			Branch:     branch,
			CheckName:  MergeQueueCheckName,
			CheckState: pos,
			Facts: []prwire.PRLifecycleEvent{{
				Event:      "check_updated",
				Repo:       repo,
				PRNumber:   pr,
				Branch:     branch,
				HeadSHA:    sha,
				JobName:    fmt.Sprintf("%s#%d", pos, seq),
				CheckName:  MergeQueueCheckName,
				CheckState: pos,
				Status:     RegistryStatusOpen,
			}},
		},
	}
}

var (
	errGHRateLimited = &GitHubError{Status: 403, RateLimited: true, Message: "rate limited"}
	errGHServer      = &GitHubError{Status: 502, Message: "bad gateway"}
	errGHNotFound    = &GitHubError{Status: 404, Message: "not found"}
	errGHInvalid     = &GitHubError{Status: 422, Message: "invalid"}
)

const autoUpdateKeyMain = "azylman/aerial#0@m1:gen0:github_auto_update"

type autoUpdateTestCase struct {
	name        string
	ev          RepoEvent
	seed        *RepoState
	gh          *fakeGitHub
	noGitHub    bool
	wantErr     error
	wantOutcome RepoEffectOutcome
	wantCalls   []string
	wantSent    []sentPR
	wantEffects []string
}

func mainAutoUpdateOutcome(o RepoEffectOutcome) RepoEffectOutcome {
	o.Key = EffectKey{Repo: "azylman/aerial", HeadSHA: "m1", Kind: prwire.EffectGitHubAutoUpdate}
	return o
}

func TestRepoHandlersHandleAutoUpdate(t *testing.T) {
	t.Parallel()
	defaultPolicy := &AutoUpdatePolicy{Authors: []string{"bot"}, DefaultOwner: true, Collaborators: []CollaboratorAlert{{Author: "bot", ChannelID: testChannel, Mention: "<@1>"}}}
	indexedOnly := &AutoUpdatePolicy{Authors: []string{"bot"}}
	mainPush := func(policy *AutoUpdatePolicy) RepoEvent {
		return RepoEvent{Repo: "azylman/aerial", MainSHA: "m1", AutoUpdate: policy}
	}
	draft := openGitHubPR(3, "bot", "h3")
	draft.Draft = true
	conflictDM := EriEffect{
		Kind: prwire.EffectEriDirectMessage, ChannelID: testChannel,
		Content: "<@1> Merge conflict with `main` detected on [azylman/aerial#4](https://github.com/azylman/aerial/pull/4) (\"PR 4\", branch: b4, commit: h4) — automatic branch update could not resolve conflicts. Please rebase or merge `origin/main` and push.",
	}
	tests := []autoUpdateTestCase{
		{
			name: "fired trigger dedupes", ev: mainPush(defaultPolicy), gh: &fakeGitHub{},
			seed:        &RepoState{Repo: "azylman/aerial", RepoEffects: []string{autoUpdateKeyMain}},
			wantOutcome: mainAutoUpdateOutcome(RepoEffectOutcome{Deduped: true}), wantEffects: []string{autoUpdateKeyMain},
		},
		{
			name: "missing policy reports unconfigured", ev: mainPush(nil), gh: &fakeGitHub{},
			wantOutcome: mainAutoUpdateOutcome(RepoEffectOutcome{Unconfigured: true}), wantEffects: []string{autoUpdateKeyMain},
		},
		{
			name: "no allowlisted authors reports skipped", ev: mainPush(&AutoUpdatePolicy{DefaultOwner: true}), gh: &fakeGitHub{},
			wantOutcome: mainAutoUpdateOutcome(RepoEffectOutcome{Skipped: true}), wantEffects: []string{autoUpdateKeyMain},
		},
		{
			name: "missing github client retries", ev: mainPush(defaultPolicy), noGitHub: true,
			wantOutcome: mainAutoUpdateOutcome(RepoEffectOutcome{Retry: true, Err: errGitHubUnconfigured}),
		},
		{
			name: "retryable list failure retries", ev: mainPush(defaultPolicy), gh: &fakeGitHub{listErr: errGHServer},
			wantOutcome: mainAutoUpdateOutcome(RepoEffectOutcome{Retry: true, Err: errGHServer}), wantCalls: []string{"list azylman/aerial"},
		},
		{
			name: "terminal list failure commits", ev: mainPush(defaultPolicy), gh: &fakeGitHub{listErr: errGHNotFound},
			wantOutcome: mainAutoUpdateOutcome(RepoEffectOutcome{Executed: true, Err: errGHNotFound}), wantCalls: []string{"list azylman/aerial"}, wantEffects: []string{autoUpdateKeyMain},
		},
		{
			name: "cascade skips ineligible and blocked prs, forwards conflicts and stale closes, stops at the first update",
			ev:   RepoEvent{Repo: "azylman/aerial", PRNumber: 9, HeadSHA: "h9", CheckName: "CI Gate", AutoUpdate: defaultPolicy},
			gh: &fakeGitHub{
				prs:     []GitHubPR{openGitHubPR(1, "human", "h1"), openGitHubPR(2, "bot", "h2"), draft, openGitHubPR(4, "bot", "h4"), openGitHubPR(5, "bot", "h5"), openGitHubPR(6, "bot", "h6"), openGitHubPR(7, "bot", "h7"), openGitHubPR(8, "bot", "h8"), openGitHubPR(10, "bot", "h10")},
				blocked: map[string]bool{"h2": true},
				updates: map[int]updateResult{
					4: {outcome: UpdateBranchConflict},
					5: {outcome: UpdateBranchHeadMissing},
					6: {err: errGHInvalid},
					7: {outcome: UpdateBranchHeadMissing},
					8: {outcome: UpdateBranchUpToDate},
				},
				fetches: map[int]fetchResult{5: {pr: GitHubPR{Number: 5, State: "closed", Head: GitHubPRRef{Ref: "b5", SHA: "h5"}}}, 7: {pr: GitHubPR{Number: 7, State: "open"}}},
			},
			wantOutcome: RepoEffectOutcome{
				Key: EffectKey{Repo: "azylman/aerial", PRNumber: 9, HeadSHA: "h9", Kind: prwire.EffectGitHubAutoUpdate, CheckName: "CI Gate"}, Executed: true, Err: errGHInvalid, Forwards: 5,
				Updates: []BranchUpdate{{PRNumber: 4, HeadSHA: "h4", Outcome: UpdateBranchConflict}, {PRNumber: 5, HeadSHA: "h5", Outcome: UpdateBranchHeadMissing}, {PRNumber: 7, HeadSHA: "h7", Outcome: UpdateBranchHeadMissing}, {PRNumber: 8, HeadSHA: "h8", Outcome: UpdateBranchUpToDate}},
			},
			wantCalls: []string{"list azylman/aerial", "checks h2", "checks h4", "update 4", "checks h5", "update 5", "fetch 5", "checks h6", "update 6", "checks h7", "update 7", "fetch 7", "checks h8", "update 8"},
			wantSent: []sentPR{
				{handler: prwire.PRHandlerBranchConflict, ev: PREvent{Event: "branch_conflict", Repo: "azylman/aerial", PRNumber: 4, HeadSHA: "h4", Branch: "b4", Title: "PR 4", EriEffects: []EriEffect{conflictDM}}},
				{handler: prwire.PRHandlerHeadRefMissing, ev: PREvent{Event: "head_ref_missing", Repo: "azylman/aerial", PRNumber: 5, HeadSHA: "h5", Branch: "b5"}},
				queueCheckStatusSent("azylman/aerial", 8, "b8", "h8", "1/3", 1),
				queueCheckStatusSent("azylman/aerial", 6, "b6", "h6", "2/3", 2),
				queueCheckStatusSent("azylman/aerial", 10, "b10", "h10", "3/3", 3),
			},
			wantEffects: []string{"azylman/aerial#9@h9:gen0:github_auto_update:check=ci gate"},
		},
		{
			name: "multi-pr queue position broadcasts", ev: mainPush(defaultPolicy),
			gh:          &fakeGitHub{prs: []GitHubPR{openGitHubPR(10, "bot", "h10"), openGitHubPR(20, "bot", "h20")}, updates: map[int]updateResult{10: {outcome: UpdateBranchUpdated}}},
			wantOutcome: mainAutoUpdateOutcome(RepoEffectOutcome{Executed: true, Forwards: 2, Updates: []BranchUpdate{{PRNumber: 10, HeadSHA: "h10", Outcome: UpdateBranchUpdated}}}),
			wantCalls:   []string{"list azylman/aerial", "checks h10", "update 10"},
			wantSent:    []sentPR{queueCheckStatusSent("azylman/aerial", 10, "b10", "h10", "1/2", 1), queueCheckStatusSent("azylman/aerial", 20, "b20", "h20", "2/2", 2)},
			wantEffects: []string{autoUpdateKeyMain},
		},
		{
			name: "queue positions deduplicate when unchanged", ev: mainPush(defaultPolicy),
			seed: &RepoState{
				Repo: "azylman/aerial", LatestMainSHA: "m1", MainPushIndex: []string{"m1"},
				QueuePositions: map[int]string{10: "h10@1/2", 20: "h20@2/2"}, UpdatedForMain: map[int]bool{10: true},
			},
			gh:          &fakeGitHub{prs: []GitHubPR{openGitHubPR(10, "bot", "h10"), openGitHubPR(20, "bot", "h20")}},
			wantOutcome: mainAutoUpdateOutcome(RepoEffectOutcome{Executed: true}), wantCalls: []string{"list azylman/aerial"}, wantEffects: []string{autoUpdateKeyMain},
		},
		{
			name: "queue drain cleans up and broadcasts 1/1 when queue shrinks from two to one pr", ev: mainPush(defaultPolicy),
			seed:        &RepoState{Repo: "azylman/aerial", QueuePositions: map[int]string{20: "h20@2/2"}},
			gh:          &fakeGitHub{prs: []GitHubPR{openGitHubPR(20, "bot", "h20")}, updates: map[int]updateResult{20: {outcome: UpdateBranchUpToDate}}},
			wantOutcome: mainAutoUpdateOutcome(RepoEffectOutcome{Executed: true, Forwards: 1, Updates: []BranchUpdate{{PRNumber: 20, HeadSHA: "h20", Outcome: UpdateBranchUpToDate}}}),
			wantCalls:   []string{"list azylman/aerial", "checks h20", "update 20"},
			wantSent:    []sentPR{queueCheckStatusSent("azylman/aerial", 20, "b20", "h20", "1/1", 1)}, wantEffects: []string{autoUpdateKeyMain},
		},
		{
			name: "non-default owner only updates indexed prs", ev: mainPush(indexedOnly),
			seed:        &RepoState{Repo: "azylman/aerial", PRs: map[int]*RepoPRStatus{2: {}}},
			gh:          &fakeGitHub{prs: []GitHubPR{openGitHubPR(1, "bot", "h1"), openGitHubPR(2, "bot", "h2")}, updates: map[int]updateResult{2: {outcome: UpdateBranchUpdated}}},
			wantOutcome: mainAutoUpdateOutcome(RepoEffectOutcome{Executed: true, Updates: []BranchUpdate{{PRNumber: 2, HeadSHA: "h2", Outcome: UpdateBranchUpdated}}}),
			wantCalls:   []string{"list azylman/aerial", "checks h2", "update 2"}, wantEffects: []string{autoUpdateKeyMain},
		},
		{
			name: "rate limit stops the cascade and retries", ev: mainPush(defaultPolicy),
			gh:          &fakeGitHub{prs: []GitHubPR{openGitHubPR(1, "bot", "h1"), openGitHubPR(2, "bot", "h2")}, updates: map[int]updateResult{1: {err: errGHRateLimited}}},
			wantOutcome: mainAutoUpdateOutcome(RepoEffectOutcome{Retry: true, Err: errGHRateLimited}), wantCalls: []string{"list azylman/aerial", "checks h1", "update 1"},
		},
		{
			name: "stale read failure closes nothing", ev: mainPush(defaultPolicy),
			gh:          &fakeGitHub{prs: []GitHubPR{openGitHubPR(1, "bot", "h1")}, updates: map[int]updateResult{1: {outcome: UpdateBranchHeadMissing}}, fetches: map[int]fetchResult{1: {err: errGHServer}}},
			wantOutcome: mainAutoUpdateOutcome(RepoEffectOutcome{Executed: true, Updates: []BranchUpdate{{PRNumber: 1, HeadSHA: "h1", Outcome: UpdateBranchHeadMissing}}}),
			wantCalls:   []string{"list azylman/aerial", "checks h1", "update 1", "fetch 1"}, wantEffects: []string{autoUpdateKeyMain},
		},
		{
			name: "deleted pr closes as stale", ev: mainPush(defaultPolicy),
			gh:          &fakeGitHub{prs: []GitHubPR{openGitHubPR(1, "bot", "h1")}, updates: map[int]updateResult{1: {outcome: UpdateBranchHeadMissing}}, fetches: map[int]fetchResult{1: {err: errGHNotFound}}},
			wantOutcome: mainAutoUpdateOutcome(RepoEffectOutcome{Executed: true, Forwards: 1, Updates: []BranchUpdate{{PRNumber: 1, HeadSHA: "h1", Outcome: UpdateBranchHeadMissing}}}),
			wantCalls:   []string{"list azylman/aerial", "checks h1", "update 1", "fetch 1"},
			wantSent:    []sentPR{{handler: prwire.PRHandlerHeadRefMissing, ev: PREvent{Event: "head_ref_missing", Repo: "azylman/aerial", PRNumber: 1}}},
			wantEffects: []string{autoUpdateKeyMain},
		},
		{name: "missing trigger sha is invalid", ev: RepoEvent{Repo: "azylman/aerial"}, gh: &fakeGitHub{}, wantErr: ErrInvalidRepoEvent},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := NewMemRepoStore()
			if tc.seed != nil {
				store.SaveRepo(tc.seed)
			}
			prs := &fakePRSender{}
			h := testRepoHandlers(t, store, prs, nil)
			if !tc.noGitHub {
				h = h.WithGitHub(tc.gh)
			}
			out, err := h.HandleAutoUpdate(context.Background(), tc.ev)
			require.ErrorIs(t, err, tc.wantErr)
			require.Equal(t, tc.wantOutcome, out)
			if tc.gh != nil {
				require.Equal(t, tc.wantCalls, tc.gh.Calls())
			}
			require.Equal(t, tc.wantSent, prs.calls)
			effects := storedRepoEffects(t, store)
			require.Equal(t, tc.wantEffects, effects)
		})
	}
}

// storedRepoEffects loads the committed repo-effect keys.
func storedRepoEffects(t *testing.T, store *MemRepoStore) []string {
	t.Helper()
	st, err := store.LoadRepo("azylman/aerial")
	require.NoError(t, err)
	if st == nil {
		return nil
	}
	return st.RepoEffects
}

func TestRepoHandlersHandleAutoUpdateEmptyCheckRuns(t *testing.T) {
	t.Parallel()
	policy := &AutoUpdatePolicy{Authors: []string{"bot"}, DefaultOwner: true}
	ev := RepoEvent{Repo: "azylman/aerial", HeadSHA: "m1", AutoUpdate: policy}
	tests := []struct {
		name         string
		mergeability fetchResult
		wantOutcome  RepoEffectOutcome
		wantSent     []sentPR
		wantBlocked  bool
	}{
		{
			name:         "conflicting pr forwards conflict without updating branch",
			mergeability: fetchResult{pr: GitHubPR{Number: 1, State: "open", MergeableState: "dirty", Head: GitHubPRRef{SHA: "h1"}}},
			wantOutcome:  mainAutoUpdateOutcome(RepoEffectOutcome{Executed: true, Forwards: 1}),
			wantSent:     []sentPR{{handler: prwire.PRHandlerBranchConflict, ev: PREvent{Event: "branch_conflict", Repo: "azylman/aerial", PRNumber: 1, HeadSHA: "h1", Branch: "b1", Title: "PR 1"}}},
			wantBlocked:  true,
		},
		{
			name:         "clean behind pr stays blocked without updating branch",
			mergeability: fetchResult{pr: GitHubPR{Number: 1, State: "open", MergeableState: "behind", Head: GitHubPRRef{SHA: "h1"}}},
			wantOutcome:  mainAutoUpdateOutcome(RepoEffectOutcome{Executed: true}),
			wantBlocked:  true,
		},
		{
			name:         "rate limited mergeability stops cascade and retries without committing",
			mergeability: fetchResult{err: errGHRateLimited},
			wantOutcome:  mainAutoUpdateOutcome(RepoEffectOutcome{Retry: true, Err: errGHRateLimited}),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := NewMemRepoStore()
			prs := &fakePRSender{}
			gh := &fakeGitHub{
				prs:          []GitHubPR{openGitHubPR(1, "bot", "h1")},
				emptyChecks:  map[string]bool{"h1": true},
				mergeability: tc.mergeability,
			}
			out, err := testRepoHandlers(t, store, prs, nil).WithGitHub(gh).HandleAutoUpdate(context.Background(), ev)
			require.NoError(t, err)
			require.Equal(t, tc.wantOutcome, out)
			require.Equal(t, []string{"list azylman/aerial", "checks h1", "mergeability 1"}, gh.Calls())
			require.Equal(t, tc.wantSent, prs.calls)
			st, loadErr := store.LoadRepo("azylman/aerial")
			require.NoError(t, loadErr)
			if tc.wantBlocked {
				require.NotNil(t, st)
				require.True(t, st.IsPRHeadBlocked(1, "h1"))
			} else {
				require.Empty(t, storedRepoEffects(t, store))
			}
		})
	}
}

func TestRepoHandlersHandleAutoUpdateOnlyIfBlocked(t *testing.T) {
	t.Parallel()
	defaultPolicy := &AutoUpdatePolicy{Authors: []string{"bot"}, DefaultOwner: true}
	blockedUpdateCase := func(name string, evPR int, shaIndex map[string]SHAIndexEntry) autoUpdateTestCase {
		return autoUpdateTestCase{
			name: name,
			ev:   RepoEvent{Repo: "azylman/aerial", PRNumber: evPR, HeadSHA: "h9", CheckName: "Analyze (go)", AutoUpdate: defaultPolicy, OnlyIfBlocked: true},
			seed: &RepoState{Repo: "azylman/aerial", SHAIndex: shaIndex, BlockedHeads: map[int]string{9: "h9"}},
			gh:   &fakeGitHub{prs: []GitHubPR{openGitHubPR(9, "bot", "h9")}, updates: map[int]updateResult{9: {outcome: UpdateBranchUpdated}}},
			wantOutcome: RepoEffectOutcome{
				Key:      EffectKey{Repo: "azylman/aerial", PRNumber: evPR, HeadSHA: "h9", Kind: prwire.EffectGitHubAutoUpdate, CheckName: "Analyze (go)"},
				Executed: true,
				Updates:  []BranchUpdate{{PRNumber: 9, HeadSHA: "h9", Outcome: UpdateBranchUpdated}},
			},
			wantCalls:   []string{"list azylman/aerial", "checks h9", "update 9"},
			wantEffects: []string{fmt.Sprintf("azylman/aerial#%d@h9:gen0:github_auto_update:check=analyze (go)", evPR)},
		}
	}
	tests := []autoUpdateTestCase{
		{
			name: "skips non-blocked pr without github calls or committing effect",
			ev:   RepoEvent{Repo: "azylman/aerial", PRNumber: 9, HeadSHA: "h9", CheckName: "Analyze (go)", AutoUpdate: defaultPolicy, OnlyIfBlocked: true},
			gh:   &fakeGitHub{},
			wantOutcome: RepoEffectOutcome{
				Key:     EffectKey{Repo: "azylman/aerial", PRNumber: 9, HeadSHA: "h9", Kind: prwire.EffectGitHubAutoUpdate, CheckName: "Analyze (go)"},
				Skipped: true,
			},
		},
		blockedUpdateCase("runs cascade, clears blocked flag, and updates branch for blocked pr", 9, nil),
		{
			name: "skips sha-only event for non-blocked head without github calls or committing effect",
			ev:   RepoEvent{Repo: "azylman/aerial", PRNumber: 0, HeadSHA: "h9", CheckName: "Analyze (go)", AutoUpdate: defaultPolicy, OnlyIfBlocked: true},
			gh:   &fakeGitHub{},
			wantOutcome: RepoEffectOutcome{
				Key:     EffectKey{Repo: "azylman/aerial", PRNumber: 0, HeadSHA: "h9", Kind: prwire.EffectGitHubAutoUpdate, CheckName: "Analyze (go)"},
				Skipped: true,
			},
		},
		blockedUpdateCase("resolves sha-only event via blocked heads, clears blocked flag, and updates branch", 0, nil),
		blockedUpdateCase("resolves sha-only event via sha index, clears blocked flag, and updates branch", 0, map[string]SHAIndexEntry{"h9": {PRNumber: 9}}),
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := NewMemRepoStore()
			if tc.seed != nil {
				store.SaveRepo(tc.seed)
			}
			prs := &fakePRSender{}
			h := testRepoHandlers(t, store, prs, nil).WithGitHub(tc.gh)
			out, err := h.HandleAutoUpdate(context.Background(), tc.ev)
			require.NoError(t, err)
			require.Equal(t, tc.wantOutcome, out)
			require.Equal(t, tc.wantCalls, tc.gh.Calls())
			require.Equal(t, tc.wantEffects, storedRepoEffects(t, store))
			st, err := store.LoadRepo("azylman/aerial")
			require.NoError(t, err)
			require.False(t, st.IsPRHeadBlocked(9, "h9"))
		})
	}
}

func TestRepoHandlersHandleAutoUpdateForwardFailure(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		failPR      int
		wantErr     error
		wantForward int
		wantEffects []string
	}{
		{name: "failed forward surfaces after committing the key", failPR: 1, wantErr: errFakeSend, wantEffects: []string{autoUpdateKeyMain}},
		{name: "successful forward counts", failPR: 0, wantForward: 1, wantEffects: []string{autoUpdateKeyMain}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := NewMemRepoStore()
			gh := &fakeGitHub{prs: []GitHubPR{openGitHubPR(1, "bot", "h1")}, updates: map[int]updateResult{1: {outcome: UpdateBranchConflict}}}
			h := testRepoHandlers(t, store, &fakePRSender{failPR: tc.failPR}, nil).WithGitHub(gh)
			out, err := h.HandleAutoUpdate(context.Background(), RepoEvent{Repo: "azylman/aerial", MainSHA: "m1", AutoUpdate: &AutoUpdatePolicy{Authors: []string{"bot"}, DefaultOwner: true}})
			require.ErrorIs(t, err, tc.wantErr)
			require.Equal(t, tc.wantForward, out.Forwards)
			st, lerr := store.LoadRepo("azylman/aerial")
			require.NoError(t, lerr)
			require.Equal(t, tc.wantEffects, st.RepoEffects)
		})
	}
}

func TestRepoHandlersHandleWorkflowRerun(t *testing.T) {
	t.Parallel()
	rerunKey := "azylman/aerial#12@s1:gen0:github_rerun:check=ci"
	key := EffectKey{Repo: "azylman/aerial", PRNumber: 12, HeadSHA: "s1", Kind: prwire.EffectGitHubRerun, CheckName: "CI"}
	ev := func() RepoEvent {
		return RepoEvent{Repo: "azylman/aerial", PRNumber: 12, HeadSHA: "s1", CheckName: "CI", RunID: 55}
	}
	tests := []struct {
		name        string
		ev          RepoEvent
		gh          *fakeGitHub
		noGitHub    bool
		storeErr    error
		wantErr     error
		wantOutcome RepoEffectOutcome
		wantCalls   []string
		wantEffects []string
	}{
		{name: "restate rerun executes", ev: ev(), gh: &fakeGitHub{}, wantOutcome: RepoEffectOutcome{Key: key, Executed: true}, wantCalls: []string{"rerun 55"}, wantEffects: []string{rerunKey}},
		{name: "retryable failure leaves the key open", ev: ev(), gh: &fakeGitHub{rerunErr: errGHServer}, wantOutcome: RepoEffectOutcome{Key: key, Retry: true, Err: errGHServer}, wantCalls: []string{"rerun 55"}},
		{name: "terminal failure commits the key", ev: ev(), gh: &fakeGitHub{rerunErr: errGHNotFound}, wantOutcome: RepoEffectOutcome{Key: key, Err: errGHNotFound}, wantCalls: []string{"rerun 55"}, wantEffects: []string{rerunKey}},
		{name: "missing client retries", ev: ev(), noGitHub: true, wantOutcome: RepoEffectOutcome{Key: key, Retry: true, Err: errGitHubUnconfigured}},
		{name: "missing run id is invalid", ev: RepoEvent{Repo: "azylman/aerial", HeadSHA: "s1"}, gh: &fakeGitHub{}, wantErr: ErrInvalidRepoEvent},
		{name: "store failure surfaces", ev: ev(), gh: &fakeGitHub{}, storeErr: errKVUnavailable, wantErr: errKVUnavailable},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := NewMemRepoStore()
			h := testRepoHandlers(t, store, &fakePRSender{}, nil)
			if !tc.noGitHub {
				h = h.WithGitHub(tc.gh)
			}
			if tc.storeErr != nil {
				store.FailLoads(tc.storeErr)
			}
			out, err := h.HandleWorkflowRerun(context.Background(), tc.ev)
			require.ErrorIs(t, err, tc.wantErr)
			require.Equal(t, tc.wantOutcome, out)
			if tc.gh != nil {
				require.Equal(t, tc.wantCalls, tc.gh.Calls())
			}
			if tc.storeErr != nil {
				return
			}
			st, lerr := store.LoadRepo("azylman/aerial")
			require.NoError(t, lerr)
			var effects []string
			if st != nil {
				effects = st.RepoEffects
			}
			require.Equal(t, tc.wantEffects, effects)
		})
	}
}

func TestRepoStateRepoEffectRing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		marks       int
		wantEffects int
		wantFirst   string
	}{
		{name: "under the bound keeps everything", marks: 2, wantEffects: 2, wantFirst: "azylman/aerial#0@s0:gen0:github_rerun"},
		{name: "over the bound keeps the newest", marks: MaxRepoEffects + 3, wantEffects: MaxRepoEffects, wantFirst: "azylman/aerial#0@s3:gen0:github_rerun"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := NewRepoState("azylman/aerial")
			for i := range tc.marks {
				k := EffectKey{Repo: "azylman/aerial", HeadSHA: fmt.Sprintf("s%d", i), Kind: prwire.EffectGitHubRerun}
				st.MarkRepoEffect(k)
				st.MarkRepoEffect(k)
			}
			require.Len(t, st.RepoEffects, tc.wantEffects)
			require.Equal(t, tc.wantFirst, st.RepoEffects[0])
			var nilState *RepoState
			nilState.MarkRepoEffect(EffectKey{})
			require.False(t, nilState.WasRepoEffect(EffectKey{}))
		})
	}
}

func openGitHubDirtyPR(n int, author, sha string) GitHubPR {
	pr := openGitHubPR(n, author, sha)
	pr.MergeableState = "dirty"
	return pr
}

type fencingSeed struct {
	mainSHA        string
	updatedPRs     []int
	indexPRs       []PRIndexEvent
	fannedOutMain  string
	queuePositions map[int]string
	blockedHeads   map[int]string
}

func seedFencingRepoState(seed fencingSeed) *RepoState {
	st := NewRepoState("azylman/aerial")
	if seed.mainSHA != "" {
		st.RecordMainPushSHA(seed.mainSHA)
	}
	for _, pr := range seed.updatedPRs {
		st.MarkPRUpdatedForMain(pr)
	}
	for _, ev := range seed.indexPRs {
		st.ApplyPRIndex(ev)
	}
	st.QueuePositions = maps.Clone(seed.queuePositions)
	st.BlockedHeads = maps.Clone(seed.blockedHeads)
	st.FannedOutMainSHA = seed.fannedOutMain
	return st
}

type fencingCase struct {
	name          string
	seed          fencingSeed
	routeFailure  string
	autoUpdateEV  RepoEvent
	mainPushAfter bool
	gh            *fakeGitHub
	wantUpdates   []BranchUpdate
	wantFencedPR1 bool
	wantFencedPR2 bool
	wantSent      []sentPR
}

func runFencingTests(t *testing.T, tests []fencingCase) {
	t.Helper()
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := NewMemRepoStore()
			store.SaveRepo(seedFencingRepoState(tc.seed))

			prs := &fakePRSender{}
			h := testRepoHandlers(t, store, prs, nil).WithGitHub(tc.gh)

			if tc.routeFailure != "" {
				routeEv := SHAEvent{Repo: "azylman/aerial", SHA: tc.routeFailure, Handler: prwire.PRHandlerCheckFailed, Event: PREvent{Event: "check_failed"}}
				_, rerr := h.RouteBySHA(context.Background(), SHAKindCheckRun, routeEv)
				require.NoError(t, rerr)
			}

			out, err := h.HandleAutoUpdate(context.Background(), tc.autoUpdateEV)
			require.NoError(t, err)
			require.Equal(t, tc.wantUpdates, out.Updates)

			if tc.mainPushAfter {
				perr := h.HandleMainPush(context.Background(), RepoEvent{Repo: "azylman/aerial", MainSHA: tc.autoUpdateEV.MainSHA})
				require.NoError(t, perr)
			}

			require.Equal(t, tc.wantSent, prs.calls)

			finalST, lerr := store.LoadRepo("azylman/aerial")
			require.NoError(t, lerr)
			require.Equal(t, tc.wantFencedPR1, finalST.WasPRUpdatedForMain(1), "PR 1 fence")
			require.Equal(t, tc.wantFencedPR2, finalST.WasPRUpdatedForMain(2), "PR 2 fence")
		})
	}
}

func TestRepoHandlersHandleAutoUpdate_Fencing(t *testing.T) {
	t.Parallel()
	defaultPolicy := &AutoUpdatePolicy{Authors: []string{"bot"}, DefaultOwner: true}
	pr1 := openGitHubPR(1, "bot", "h1")
	pr1Manual := openGitHubManualPR(1, "bot", "h1")
	pr2 := openGitHubPR(2, "bot", "h2")
	pr3 := openGitHubPR(3, "bot", "h3")
	prsTwo := []GitHubPR{pr1, pr2}

	tests := []fencingCase{
		{
			name:          "fenced pr1 prevents pr2 auto update while checks pending",
			seed:          fencingSeed{mainSHA: "m1", updatedPRs: []int{1}},
			autoUpdateEV:  RepoEvent{Repo: "azylman/aerial", PRNumber: 2, HeadSHA: "h2", CheckName: "ci-gate", AutoUpdate: defaultPolicy},
			gh:            &fakeGitHub{prs: prsTwo, blocked: map[string]bool{"h1": true}, updates: map[int]updateResult{2: {outcome: UpdateBranchUpdated}}},
			wantFencedPR1: true,
			wantSent: []sentPR{
				queueCheckStatusSent("azylman/aerial", 1, "b1", "h1", "1/2", 1),
				queueCheckStatusSent("azylman/aerial", 2, "b2", "h2", "2/2", 2),
			},
		},
		{
			name:          "main push advances sha and clears fence so pr2 is updated",
			seed:          fencingSeed{mainSHA: "m1", updatedPRs: []int{1}},
			autoUpdateEV:  RepoEvent{Repo: "azylman/aerial", MainSHA: "m2", AutoUpdate: defaultPolicy},
			gh:            &fakeGitHub{prs: prsTwo, blocked: map[string]bool{"h1": true}, updates: map[int]updateResult{2: {outcome: UpdateBranchUpdated}}},
			wantUpdates:   []BranchUpdate{{PRNumber: 2, HeadSHA: "h2", Outcome: UpdateBranchUpdated}},
			wantFencedPR2: true,
		},
		{
			name:          "check failure by pr number clears fence and updates pr2",
			seed:          fencingSeed{mainSHA: "m1", updatedPRs: []int{1}},
			autoUpdateEV:  RepoEvent{Repo: "azylman/aerial", PRNumber: 1, HeadSHA: "h1", CheckName: "", AutoUpdate: defaultPolicy},
			gh:            &fakeGitHub{prs: prsTwo, blocked: map[string]bool{"h1": true}, updates: map[int]updateResult{2: {outcome: UpdateBranchUpdated}}},
			wantUpdates:   []BranchUpdate{{PRNumber: 2, HeadSHA: "h2", Outcome: UpdateBranchUpdated}},
			wantFencedPR2: true,
		},
		{
			name:          "check failure by head sha clears fence and updates pr2",
			seed:          fencingSeed{mainSHA: "m1", updatedPRs: []int{1}, indexPRs: []PRIndexEvent{idxActive(1, "h1", "feat-1", 0)}},
			autoUpdateEV:  RepoEvent{Repo: "azylman/aerial", PRNumber: 0, HeadSHA: "h1", CheckName: "", AutoUpdate: defaultPolicy},
			gh:            &fakeGitHub{prs: prsTwo, blocked: map[string]bool{"h1": true}, updates: map[int]updateResult{2: {outcome: UpdateBranchUpdated}}},
			wantUpdates:   []BranchUpdate{{PRNumber: 2, HeadSHA: "h2", Outcome: UpdateBranchUpdated}},
			wantFencedPR2: true,
		},
		{
			name:          "route by sha check failure clears fence before auto update",
			seed:          fencingSeed{mainSHA: "m1", updatedPRs: []int{1}, indexPRs: []PRIndexEvent{idxActive(1, "h1", "feat-1", 0)}},
			routeFailure:  "h1",
			autoUpdateEV:  RepoEvent{Repo: "azylman/aerial", PRNumber: 2, HeadSHA: "h2", CheckName: "ci-gate", AutoUpdate: defaultPolicy},
			gh:            &fakeGitHub{prs: prsTwo, blocked: map[string]bool{"h1": true}, updates: map[int]updateResult{2: {outcome: UpdateBranchUpdated}}},
			wantUpdates:   []BranchUpdate{{PRNumber: 2, HeadSHA: "h2", Outcome: UpdateBranchUpdated}},
			wantFencedPR2: true,
			wantSent: []sentPR{
				{handler: prwire.PRHandlerCheckFailed, ev: PREvent{Event: "check_failed", Repo: "azylman/aerial", PRNumber: 1, Branch: "feat-1", HeadSHA: "h1"}},
			},
		},
		{
			name:          "dirty mergeable state clears fence and updates pr2",
			seed:          fencingSeed{mainSHA: "m1", updatedPRs: []int{1}},
			autoUpdateEV:  RepoEvent{Repo: "azylman/aerial", PRNumber: 2, HeadSHA: "h2", CheckName: "ci-gate", AutoUpdate: defaultPolicy},
			gh:            &fakeGitHub{prs: []GitHubPR{openGitHubDirtyPR(1, "bot", "h1"), pr2}, blocked: map[string]bool{"h1": true}, updates: map[int]updateResult{2: {outcome: UpdateBranchUpdated}}},
			wantUpdates:   []BranchUpdate{{PRNumber: 2, HeadSHA: "h2", Outcome: UpdateBranchUpdated}},
			wantFencedPR2: true,
		},
		{
			name:          "auto update records main sha first and push still fans out",
			seed:          fencingSeed{mainSHA: "m1", fannedOutMain: "m1", indexPRs: []PRIndexEvent{idxActive(1, "h1", "", 0), idxActive(2, "h2", "", 0)}},
			autoUpdateEV:  RepoEvent{Repo: "azylman/aerial", MainSHA: "m2", AutoUpdate: defaultPolicy},
			mainPushAfter: true,
			gh:            &fakeGitHub{prs: prsTwo, blocked: map[string]bool{"h1": true}, updates: map[int]updateResult{2: {outcome: UpdateBranchUpdated}}},
			wantUpdates:   []BranchUpdate{{PRNumber: 2, HeadSHA: "h2", Outcome: UpdateBranchUpdated}},
			wantFencedPR2: true,
			wantSent: []sentPR{
				mainAdvanced(1),
				mainAdvanced(2),
			},
		},
		{
			name:          "queued pr1 ci failure excludes it and drains pr2 to 1/1",
			seed:          fencingSeed{mainSHA: "m1", updatedPRs: []int{1}, queuePositions: map[int]string{1: "h1@1/2", 2: "h2@2/2"}},
			autoUpdateEV:  RepoEvent{Repo: "azylman/aerial", PRNumber: 1, HeadSHA: "h1", CheckName: "", AutoUpdate: defaultPolicy},
			gh:            &fakeGitHub{prs: prsTwo, blocked: map[string]bool{"h1": true}, updates: map[int]updateResult{2: {outcome: UpdateBranchUpdated}}},
			wantUpdates:   []BranchUpdate{{PRNumber: 2, HeadSHA: "h2", Outcome: UpdateBranchUpdated}},
			wantFencedPR2: true,
			wantSent: []sentPR{
				queueCheckStatusSent("azylman/aerial", 2, "b2", "h2", "1/1", 1),
			},
		},
		{
			name:          "in-place rerun recovery unblocks pr1 while pr2 is fenced",
			seed:          fencingSeed{mainSHA: "m1", updatedPRs: []int{2}, blockedHeads: map[int]string{1: "h1"}},
			autoUpdateEV:  RepoEvent{Repo: "azylman/aerial", PRNumber: 1, HeadSHA: "h1", CheckName: "ci-gate", AutoUpdate: defaultPolicy},
			gh:            &fakeGitHub{prs: prsTwo},
			wantFencedPR2: true,
			wantSent: []sentPR{
				queueCheckStatusSent("azylman/aerial", 2, "b2", "h2", "1/2", 1),
				queueCheckStatusSent("azylman/aerial", 1, "b1", "h1", "2/2", 2),
			},
		},
		{
			name:          "fenced manual pr1 clears fence and allows pr2 to update and take fence",
			seed:          fencingSeed{mainSHA: "m1", updatedPRs: []int{1}},
			autoUpdateEV:  RepoEvent{Repo: "azylman/aerial", PRNumber: 2, HeadSHA: "h2", CheckName: "ci-gate", AutoUpdate: defaultPolicy},
			gh:            &fakeGitHub{prs: []GitHubPR{pr1Manual, pr2}, blocked: map[string]bool{"h1": true}, updates: map[int]updateResult{2: {outcome: UpdateBranchUpdated}}},
			wantUpdates:   []BranchUpdate{{PRNumber: 2, HeadSHA: "h2", Outcome: UpdateBranchUpdated}},
			wantFencedPR2: true,
		},
		{
			name:          "unfenced manual pr1 updates without acquiring fence or merge queue slot",
			seed:          fencingSeed{mainSHA: "m1"},
			autoUpdateEV:  RepoEvent{Repo: "azylman/aerial", MainSHA: "m2", AutoUpdate: defaultPolicy},
			gh:            &fakeGitHub{prs: []GitHubPR{pr1Manual, pr2, pr3}, updates: map[int]updateResult{1: {outcome: UpdateBranchUpdated}, 2: {outcome: UpdateBranchUpdated}}},
			wantUpdates:   []BranchUpdate{{PRNumber: 1, HeadSHA: "h1", Outcome: UpdateBranchUpdated}, {PRNumber: 2, HeadSHA: "h2", Outcome: UpdateBranchUpdated}},
			wantFencedPR2: true,
			wantSent: []sentPR{
				queueCheckStatusSent("azylman/aerial", 2, "b2", "h2", "1/2", 1),
				queueCheckStatusSent("azylman/aerial", 3, "b3", "h3", "2/2", 2),
			},
		},
		{
			name:          "conflicting manual pr1 forwards branch conflict without blocking pr2",
			seed:          fencingSeed{mainSHA: "m1"},
			autoUpdateEV:  RepoEvent{Repo: "azylman/aerial", MainSHA: "m2", AutoUpdate: defaultPolicy},
			gh:            &fakeGitHub{prs: []GitHubPR{pr1Manual, pr2}, updates: map[int]updateResult{1: {outcome: UpdateBranchConflict}, 2: {outcome: UpdateBranchUpdated}}},
			wantUpdates:   []BranchUpdate{{PRNumber: 1, HeadSHA: "h1", Outcome: UpdateBranchConflict}, {PRNumber: 2, HeadSHA: "h2", Outcome: UpdateBranchUpdated}},
			wantFencedPR2: true,
			wantSent: []sentPR{
				{handler: prwire.PRHandlerBranchConflict, ev: PREvent{Event: "branch_conflict", Repo: "azylman/aerial", PRNumber: 1, HeadSHA: "h1", Branch: "b1", Title: "PR 1"}},
			},
		},
	}
	runFencingTests(t, tests)
}

func TestRepoHandlersAutoMergeFallbackScheduling(t *testing.T) {
	t.Parallel()
	policy := &AutoUpdatePolicy{Authors: []string{"bot"}, DefaultOwner: true}
	tests := []struct {
		name           string
		updatedPRs     []int
		markedFallback bool
		ev             RepoEvent
		gh             *fakeGitHub
		wantCalls      []selfCall
	}{
		{
			name:       "gate aggregator pass on active updated pr schedules fallback",
			updatedPRs: []int{1},
			ev:         RepoEvent{Repo: "azylman/aerial", PRNumber: 1, HeadSHA: "h1", CheckName: "CI Gate", AutoUpdate: policy},
			gh:         &fakeGitHub{prs: []GitHubPR{openGitHubPR(1, "bot", "h1")}},
			wantCalls:  []selfCall{{kind: "auto_merge_fallback", repo: "azylman/aerial", prNumber: 1, sha: "h1", delay: DefaultAutoMergeFallbackDelay}},
		},
		{
			name:       "roborev check pass on active updated pr schedules fallback",
			updatedPRs: []int{1},
			ev:         RepoEvent{Repo: "azylman/aerial", PRNumber: 1, HeadSHA: "h1", CheckName: "RoboRev Code Review", AutoUpdate: policy},
			gh:         &fakeGitHub{prs: []GitHubPR{openGitHubPR(1, "bot", "h1")}},
			wantCalls:  []selfCall{{kind: "auto_merge_fallback", repo: "azylman/aerial", prNumber: 1, sha: "h1", delay: DefaultAutoMergeFallbackDelay}},
		},
		{
			name:       "non-gate check on active updated pr does not schedule fallback",
			updatedPRs: []int{1},
			ev:         RepoEvent{Repo: "azylman/aerial", PRNumber: 1, HeadSHA: "h1", CheckName: "go-test", AutoUpdate: policy},
			gh:         &fakeGitHub{prs: []GitHubPR{openGitHubPR(1, "bot", "h1")}},
		},
		{
			name:           "already marked fallback effect does not reschedule",
			updatedPRs:     []int{1},
			markedFallback: true,
			ev:             RepoEvent{Repo: "azylman/aerial", PRNumber: 1, HeadSHA: "h1", CheckName: "CI Gate", AutoUpdate: policy},
			gh:             &fakeGitHub{prs: []GitHubPR{openGitHubPR(1, "bot", "h1")}},
		},
		{
			name:      "up to date branch update on auto-merge pr schedules fallback",
			ev:        RepoEvent{Repo: "azylman/aerial", MainSHA: "m2", AutoUpdate: policy},
			gh:        &fakeGitHub{prs: []GitHubPR{openGitHubPR(1, "bot", "h1")}, updates: map[int]updateResult{1: {outcome: UpdateBranchUpToDate}}},
			wantCalls: []selfCall{{kind: "auto_merge_fallback", repo: "azylman/aerial", prNumber: 1, sha: "h1", delay: DefaultAutoMergeFallbackDelay}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := NewMemRepoStore()
			st := NewRepoState("azylman/aerial")
			for _, pr := range tc.updatedPRs {
				st.MarkPRUpdatedForMain(pr)
			}
			if tc.markedFallback {
				st.MarkRepoEffect(EffectKey{Repo: "azylman/aerial", PRNumber: 1, HeadSHA: "h1", Kind: prwire.EffectGitHubAutoMergeFallback})
			}
			store.SaveRepo(st)
			self := &fakeSelfScheduler{}
			h := testRepoHandlers(t, store, nil, self).WithGitHub(tc.gh)
			_, err := h.HandleAutoUpdate(context.Background(), tc.ev)
			require.NoError(t, err)
			require.Equal(t, tc.wantCalls, self.calls)
		})
	}
}

func TestRepoHandlersHandleAutoMergeFallback(t *testing.T) {
	t.Parallel()
	yes, no := true, false
	cleanPR := func() GitHubPR {
		pr := openGitHubPR(7, "bot", "h7")
		pr.Mergeable = &yes
		pr.MergeableState = "clean"
		return pr
	}
	tests := []struct {
		name         string
		repo         string
		req          AutoMergeFallbackRequest
		updated      bool
		deduped      bool
		gh           GitHubEffector
		wantErr      bool
		wantExecuted bool
		wantSkipped  bool
		wantDeduped  bool
		wantRetry    bool
		wantMarked   bool
		wantMerge    bool
	}{
		{
			name: "merges clean active auto-merge pr", repo: "azylman/aerial", req: AutoMergeFallbackRequest{PRNumber: 7, HeadSHA: "h7"},
			updated: true, gh: &fakeGitHub{mergeability: fetchResult{pr: cleanPR()}, merge: mergeResult{outcome: MergePRMerged}},
			wantExecuted: true, wantMarked: true, wantMerge: true,
		},
		{
			name: "rejected merge marks executed", repo: "azylman/aerial", req: AutoMergeFallbackRequest{PRNumber: 7, HeadSHA: "h7"},
			updated: true, gh: &fakeGitHub{mergeability: fetchResult{pr: cleanPR()}, merge: mergeResult{outcome: MergePRRejected}},
			wantExecuted: true, wantMarked: true, wantMerge: true,
		},
		{
			name: "skips when not active updated pr", repo: "azylman/aerial", req: AutoMergeFallbackRequest{PRNumber: 7, HeadSHA: "h7"},
			updated: false, gh: &fakeGitHub{mergeability: fetchResult{pr: cleanPR()}},
			wantSkipped: true, wantMarked: true,
		},
		{
			name: "skips merged pr", repo: "azylman/aerial", req: AutoMergeFallbackRequest{PRNumber: 7, HeadSHA: "h7"},
			updated: true, gh: &fakeGitHub{mergeability: fetchResult{pr: func() GitHubPR { p := cleanPR(); p.Merged = true; return p }()}},
			wantSkipped: true, wantMarked: true,
		},
		{
			name: "skips closed pr", repo: "azylman/aerial", req: AutoMergeFallbackRequest{PRNumber: 7, HeadSHA: "h7"},
			updated: true, gh: &fakeGitHub{mergeability: fetchResult{pr: func() GitHubPR { p := cleanPR(); p.State = "closed"; return p }()}},
			wantSkipped: true, wantMarked: true,
		},
		{
			name: "skips draft pr", repo: "azylman/aerial", req: AutoMergeFallbackRequest{PRNumber: 7, HeadSHA: "h7"},
			updated: true, gh: &fakeGitHub{mergeability: fetchResult{pr: func() GitHubPR { p := cleanPR(); p.Draft = true; return p }()}},
			wantSkipped: true, wantMarked: true,
		},
		{
			name: "skips auto-merge nil pr", repo: "azylman/aerial", req: AutoMergeFallbackRequest{PRNumber: 7, HeadSHA: "h7"},
			updated: true, gh: &fakeGitHub{mergeability: fetchResult{pr: func() GitHubPR { p := cleanPR(); p.AutoMerge = nil; return p }()}},
			wantSkipped: true, wantMarked: true,
		},
		{
			name: "skips moved head sha", repo: "azylman/aerial", req: AutoMergeFallbackRequest{PRNumber: 7, HeadSHA: "h7"},
			updated: true, gh: &fakeGitHub{mergeability: fetchResult{pr: func() GitHubPR { p := cleanPR(); p.Head.SHA = "h8"; return p }()}},
			wantSkipped: true, wantMarked: true,
		},
		{
			name: "skips unmergeable pr", repo: "azylman/aerial", req: AutoMergeFallbackRequest{PRNumber: 7, HeadSHA: "h7"},
			updated: true, gh: &fakeGitHub{mergeability: fetchResult{pr: func() GitHubPR { p := cleanPR(); p.Mergeable = &no; return p }()}},
			wantSkipped: true, wantMarked: true,
		},
		{
			name: "skips dirty mergeable state", repo: "azylman/aerial", req: AutoMergeFallbackRequest{PRNumber: 7, HeadSHA: "h7"},
			updated: true, gh: &fakeGitHub{mergeability: fetchResult{pr: func() GitHubPR { p := cleanPR(); p.MergeableState = "dirty"; return p }()}},
			wantSkipped: true, wantMarked: true,
		},
		{
			name: "retries without marking when mergeable state is unknown", repo: "azylman/aerial", req: AutoMergeFallbackRequest{PRNumber: 7, HeadSHA: "h7"},
			updated: true, gh: &fakeGitHub{mergeability: fetchResult{pr: func() GitHubPR { p := cleanPR(); p.MergeableState = "unknown"; return p }()}},
			wantRetry: true,
		},
		{
			name: "retries without marking when mergeable state is blocked", repo: "azylman/aerial", req: AutoMergeFallbackRequest{PRNumber: 7, HeadSHA: "h7"},
			updated: true, gh: &fakeGitHub{mergeability: fetchResult{pr: func() GitHubPR { p := cleanPR(); p.MergeableState = "blocked"; return p }()}},
			wantRetry: true,
		},
		{
			name: "retries without marking when head checks are blocked", repo: "azylman/aerial", req: AutoMergeFallbackRequest{PRNumber: 7, HeadSHA: "h7"},
			updated: true, gh: &fakeGitHub{mergeability: fetchResult{pr: cleanPR()}, blocked: map[string]bool{"h7": true}},
			wantRetry: true,
		},
		{
			name: "retries on transient fetch error without marking", repo: "azylman/aerial", req: AutoMergeFallbackRequest{PRNumber: 7, HeadSHA: "h7"},
			updated: true, gh: &fakeGitHub{mergeability: fetchResult{err: errGHServer}},
			wantRetry: true,
		},
		{
			name: "retries on transient merge error without marking", repo: "azylman/aerial", req: AutoMergeFallbackRequest{PRNumber: 7, HeadSHA: "h7"},
			updated: true, gh: &fakeGitHub{mergeability: fetchResult{pr: cleanPR()}, merge: mergeResult{err: errGHServer}},
			wantRetry: true, wantMerge: true,
		},
		{
			name: "dedupes already marked effect", repo: "azylman/aerial", req: AutoMergeFallbackRequest{PRNumber: 7, HeadSHA: "h7"},
			updated: true, deduped: true, gh: &fakeGitHub{},
			wantDeduped: true, wantMarked: true,
		},
		{
			name: "invalid request returns error", repo: "azylman/aerial", req: AutoMergeFallbackRequest{PRNumber: 0, HeadSHA: "h7"},
			gh: &fakeGitHub{}, wantErr: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := NewMemRepoStore()
			st := NewRepoState("azylman/aerial")
			if tc.updated {
				st.MarkPRUpdatedForMain(7)
			}
			key := EffectKey{Repo: "azylman/aerial", PRNumber: 7, HeadSHA: "h7", Kind: prwire.EffectGitHubAutoMergeFallback}
			if tc.deduped {
				st.MarkRepoEffect(key)
			}
			store.SaveRepo(st)
			h := testRepoHandlers(t, store, nil, nil).WithGitHub(tc.gh)
			out, err := h.HandleAutoMergeFallback(context.Background(), tc.repo, tc.req)
			if tc.wantErr {
				require.ErrorIs(t, err, ErrInvalidRepoEvent)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantExecuted, out.Executed)
			require.Equal(t, tc.wantSkipped, out.Skipped)
			require.Equal(t, tc.wantDeduped, out.Deduped)
			require.Equal(t, tc.wantRetry, out.Retry)
			loaded := loadRepoForTest(t, store)
			require.Equal(t, tc.wantMarked, loaded.WasRepoEffect(key))
			if fg, ok := tc.gh.(*fakeGitHub); ok {
				merged := false
				for _, c := range fg.Calls() {
					if c == "merge 7 h7 squash" {
						merged = true
					}
				}
				require.Equal(t, tc.wantMerge, merged)
			}
		})
	}
}
