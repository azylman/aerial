package prstate

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/x/mocks"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
)

func TestJournalGitHub(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		gh         *fakeGitHub
		want       UpdateBranchOutcome
		wantStatus int
		wantRetry  bool
		wantNilErr bool
	}{
		{name: "success replays the value", gh: &fakeGitHub{updates: map[int]updateResult{7: {outcome: UpdateBranchUpdated}}}, want: UpdateBranchUpdated, wantNilErr: true},
		{name: "rate limit returns as data", gh: &fakeGitHub{updates: map[int]updateResult{7: {err: errGHRateLimited}}}, wantStatus: 403, wantRetry: true},
		{name: "server error exhausts step retries", gh: &fakeGitHub{updates: map[int]updateResult{7: {err: errGHServer}}}, wantRetry: true},
		{name: "terminal 4xx keeps its status", gh: &fakeGitHub{updates: map[int]updateResult{7: {err: errGHInvalid}}}, wantStatus: 422},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc := mocks.NewMockContext(t)
			stubRun(mc, true)
			j := journaled(restate.WithMockContext(mc), tc.gh)
			got, gerr := j.UpdateBranch(context.Background(), "azylman/aerial", 7)
			require.Equal(t, tc.want, got)
			if tc.wantNilErr {
				require.Nil(t, gerr)
				return
			}
			require.Equal(t, tc.wantStatus, gerr.Status)
			require.Equal(t, tc.wantRetry, gerr.Retryable())
		})
	}
}

func TestJournaledNilClient(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
	}{
		{name: "no client wires no journaled boundary"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Nil(t, journaled(restate.WithMockContext(mocks.NewMockContext(t)), nil))
		})
	}
}

func TestGitHubStepError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		err        error
		wantStatus int
	}{
		{name: "terminal 404 stays terminal", err: restate.ToTerminalError(errors.New("nf"), restate.WithErrorCode(404)), wantStatus: 404},
		{name: "terminal 500 is retryable", err: restate.TerminalErrorf("exhausted")},
		{name: "plain error is retryable", err: errors.New("boom")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.wantStatus, githubStepError(tc.err).Status)
		})
	}
}

// TestRepoObjectService_HandleAutoUpdate runs sequentially because subtests assert on the global effectsTotal counter.
func TestRepoObjectService_HandleAutoUpdate(t *testing.T) {
	policy := &AutoUpdatePolicy{Authors: []string{"bot"}, DefaultOwner: true}
	retrySend := func(handler string, ev RepoEvent) []sentCall {
		return []sentCall{{service: "RepoObject", key: "azylman/aerial", method: handler, input: ev, delayed: true}}
	}
	conflictGH := func() *fakeGitHub {
		return &fakeGitHub{prs: []GitHubPR{openGitHubPR(4, "bot", "h4")}, updates: map[int]updateResult{4: {outcome: UpdateBranchConflict}}}
	}
	tests := []struct {
		name            string
		ev              RepoEvent
		seed            *RepoState
		failGet         bool
		gh              *fakeGitHub
		wantErr         bool
		wantSet         bool
		wantRun         bool
		wantResultLabel string
		wantSends       []sentCall
	}{
		{
			name: "repo state load failure surfaces for the invocation retry", gh: &fakeGitHub{}, failGet: true,
			ev: RepoEvent{Repo: "azylman/aerial", MainSHA: "m1", AutoUpdate: policy}, wantErr: true,
		},
		{
			name: "cascade executes", gh: &fakeGitHub{},
			ev: RepoEvent{Repo: "azylman/aerial", MainSHA: "m1", AutoUpdate: policy}, wantSet: true, wantRun: true,
		},
		{
			name: "restate cascade executes and forwards conflicts", gh: conflictGH(),
			ev: RepoEvent{Repo: "azylman/aerial", MainSHA: "m1", AutoUpdate: policy}, wantSet: true, wantRun: true,
			wantSends: []sentCall{{
				service: "PRObject", key: "azylman/aerial#4", method: prwire.PRHandlerBranchConflict,
				input: PREvent{Event: "branch_conflict", Repo: "azylman/aerial", PRNumber: 4, HeadSHA: "h4", Branch: "b4", Title: "PR 4"},
			}},
		},
		{
			name: "retryable failure schedules a delayed retry", gh: &fakeGitHub{listErr: errGHServer},
			ev: RepoEvent{Repo: "azylman/aerial", MainSHA: "m1", AutoUpdate: policy, Attempt: 2}, wantRun: true,
			wantSends: retrySend(prwire.RepoHandlerAutoUpdate, RepoEvent{Repo: "azylman/aerial", MainSHA: "m1", AutoUpdate: policy, Attempt: 3}),
		},
		{
			name: "rate limit failure schedules a delayed retry with rate limit reset delay",
			gh:   &fakeGitHub{listErr: &GitHubError{Status: 403, RateLimited: true, RetryAfter: 5 * time.Minute, Message: "rate limit"}},
			ev:   RepoEvent{Repo: "azylman/aerial", MainSHA: "m1", AutoUpdate: policy, Attempt: 2}, wantRun: true,
			wantSends: []sentCall{{
				service: "RepoObject", key: "azylman/aerial", method: prwire.RepoHandlerAutoUpdate,
				input: RepoEvent{Repo: "azylman/aerial", MainSHA: "m1", AutoUpdate: policy, Attempt: 3}, delayed: true,
			}},
		},
		{
			name: "spent retry budget drops", gh: &fakeGitHub{listErr: errGHServer},
			ev: RepoEvent{Repo: "azylman/aerial", MainSHA: "m1", AutoUpdate: policy, Attempt: maxRepoEffectRetries}, wantRun: true,
		},
		{
			name: "deduped trigger reports nothing", gh: &fakeGitHub{},
			seed: &RepoState{Repo: "azylman/aerial", RepoEffects: []string{autoUpdateKeyMain}},
			ev:   RepoEvent{Repo: "azylman/aerial", MainSHA: "m1", AutoUpdate: policy},
		},
		{name: "invalid trigger fails terminally", gh: &fakeGitHub{}, ev: RepoEvent{Repo: "azylman/aerial"}, wantErr: true},
		{
			name: "missing policy reports unconfigured", gh: &fakeGitHub{},
			ev: RepoEvent{Repo: "azylman/aerial", MainSHA: "m1"}, wantSet: true, wantRun: true, wantResultLabel: "unconfigured",
		},
		{
			name: "empty authors policy reports skipped", gh: &fakeGitHub{},
			ev: RepoEvent{Repo: "azylman/aerial", MainSHA: "m1", AutoUpdate: &AutoUpdatePolicy{DefaultOwner: true}}, wantSet: true, wantRun: true, wantResultLabel: "skipped",
		},
		{
			name: "non-blocked only_if_blocked cascade reports skipped", gh: &fakeGitHub{},
			ev: RepoEvent{Repo: "azylman/aerial", PRNumber: 9, HeadSHA: "h9", CheckName: "Analyze (go)", AutoUpdate: policy, OnlyIfBlocked: true}, wantRun: true, wantResultLabel: "skipped",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Run sequentially within TestRepoObjectService_HandleAutoUpdate because subtests assert on the global effectsTotal counter.
			var beforeCount float64
			if tc.wantResultLabel != "" {
				beforeCount = testutil.ToFloat64(effectsTotal.WithLabelValues(prwire.EffectGitHubAutoUpdate, tc.wantResultLabel))
			}
			mc, rec := repoKV(t, tc.seed, tc.failGet)
			run := stubRun(mc, true)
			svc := NewRepoObjectService().WithGitHub(tc.gh)
			err := svc.HandleAutoUpdate(restate.WithMockContext(mc), tc.ev)
			require.Equal(t, tc.wantErr, err != nil)
			require.Equal(t, tc.wantSet, rec.setCalled)
			require.Equal(t, tc.wantRun, run.ran)
			require.Equal(t, tc.wantSends, rec.sends.snapshot())
			if tc.wantResultLabel != "" {
				afterCount := testutil.ToFloat64(effectsTotal.WithLabelValues(prwire.EffectGitHubAutoUpdate, tc.wantResultLabel))
				require.Equal(t, float64(1), afterCount-beforeCount)
			}
		})
	}
}

// TestRepoObjectService_HandleWorkflowRerun pins the rerun binding: the
// journaled GitHub call runs, applied and terminal-failure outcomes persist
// the effect key, and malformed input fails terminally before K/V.
func TestRepoObjectService_HandleWorkflowRerun(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		ev      RepoEvent
		gh      *fakeGitHub
		wantErr bool
		wantSet bool
		wantRun bool
	}{
		{name: "rerun applies and persists", ev: RepoEvent{Repo: "azylman/aerial", HeadSHA: "s1", RunID: 55}, gh: &fakeGitHub{}, wantSet: true, wantRun: true},
		{name: "terminal rerun failure reports an error", ev: RepoEvent{Repo: "azylman/aerial", HeadSHA: "s1", RunID: 55}, gh: &fakeGitHub{rerunErr: errGHNotFound}, wantSet: true, wantRun: true},
		{name: "missing run id fails terminally", ev: RepoEvent{Repo: "azylman/aerial", HeadSHA: "s1"}, gh: &fakeGitHub{}, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc, rec := repoKV(t, nil, false)
			run := stubRun(mc, true)
			err := NewRepoObjectService().WithGitHub(tc.gh).HandleWorkflowRerun(restate.WithMockContext(mc), tc.ev)
			require.Equal(t, tc.wantErr, err != nil, "err = %v", err)
			require.Equal(t, tc.wantSet, rec.setCalled)
			require.Equal(t, tc.wantRun, run.ran)
			require.Empty(t, rec.sends.snapshot())
		})
	}
}

// registeredPR seeds an open, registered PR on head h1 (it has a target).
func registeredPR() *PRState {
	st := effectPR()
	st.Branch = "feat"
	return st
}

// collaboratorPR seeds an open, unregistered PR on head h1.
func collaboratorPR() *PRState {
	return svcRow("h1", "", RegistryStatusOpen, TerminalNone)
}

func TestPRObjectServiceHandleConflictCheck(t *testing.T) {
	t.Parallel()
	conflicted := false
	dirty := fetchResult{pr: GitHubPR{Number: 101, State: "open", Mergeable: &conflicted, Head: GitHubPRRef{SHA: "h1"}}}
	clean := fetchResult{pr: GitHubPR{Number: 101, State: "open", MergeableState: "clean", Head: GitHubPRRef{SHA: "h1"}}}
	ev := func(head string) PREvent {
		return PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: head, Branch: "feat", EriEffects: []EriEffect{dmEffect()}}
	}
	recheck := sentCall{service: "PRObject", key: "azylman/aerial#101", method: prwire.PRHandlerConflictCheck, input: ev("h1"), delayed: true}
	tests := []struct {
		name          string
		state         *PRState
		failGet       bool
		ev            PREvent
		gh            *fakeGitHub
		wantErr       bool
		wantSet       bool
		wantGHCalls   []string
		wantFacts     []string
		wantDMs       int
		wantSendCount int
		wantFirstSend *sentCall
	}{
		{
			name: "restate conflict on a registered pr publishes the conflict fact", state: registeredPR(), ev: ev("h1"), gh: &fakeGitHub{mergeability: dirty},
			wantSet: true, wantGHCalls: []string{"mergeability 101"}, wantFacts: []string{"conflict"}, wantSendCount: 1, wantFirstSend: &recheck,
		},
		{
			name: "restate conflict on a collaborator pr fires the carried dm", state: collaboratorPR(), ev: ev("h1"), gh: &fakeGitHub{mergeability: dirty},
			wantSet: true, wantGHCalls: []string{"mergeability 101"}, wantDMs: 1, wantSendCount: 1, wantFirstSend: &recheck,
		},
		{name: "restate clean head records nothing more", state: registeredPR(), ev: ev("h1"), gh: &fakeGitHub{mergeability: clean}, wantSet: true, wantGHCalls: []string{"mergeability 101"}},
		{
			name: "restate retryable read schedules a recheck", state: registeredPR(), ev: ev("h1"), gh: &fakeGitHub{mergeability: fetchResult{err: errGHServer}},
			wantGHCalls: []string{"mergeability 101"}, wantSendCount: 1, wantFirstSend: &recheck,
		},
		{name: "restate kv failure surfaces", failGet: true, ev: ev("h1"), gh: &fakeGitHub{}, wantErr: true},
		{name: "missing head is ignored", state: registeredPR(), ev: ev(""), gh: &fakeGitHub{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc, rec := prKV(t, tc.state, tc.failGet, false)
			stubRun(mc, true)
			facts := &fakeFactPublisher{}
			eri := &fakeEriEffector{}
			svc := NewPRObjectService().WithFactPublisher(facts).WithEriEffector(eri)
			if tc.gh != nil {
				svc = svc.WithGitHub(tc.gh)
			}
			err := svc.HandleConflictCheck(restate.WithMockContext(mc), tc.ev)
			require.Equal(t, tc.wantErr, err != nil)
			require.Equal(t, tc.wantSet, rec.setCalled)
			if tc.failGet {
				return
			}
			require.Equal(t, tc.wantGHCalls, tc.gh.Calls())
			var gotFacts []string
			for _, c := range facts.Calls() {
				gotFacts = append(gotFacts, c.fact.Event)
			}
			require.Equal(t, tc.wantFacts, gotFacts)
			require.Len(t, eri.Calls(), tc.wantDMs)
			sends := rec.sends.snapshot()
			require.Len(t, sends, tc.wantSendCount)
			if tc.wantFirstSend != nil {
				require.Equal(t, *tc.wantFirstSend, sends[0])
			}
		})
	}
}

func TestPRObjectServiceHandleBranchConflict(t *testing.T) {
	t.Parallel()
	published := func() *PRState {
		st := registeredPR()
		st.MarkConflictPublished("h1")
		return st
	}
	ev := func(head string) PREvent {
		return PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: head, Branch: "feat", EriEffects: []EriEffect{dmEffect()}}
	}
	at := time.Time{}
	tests := []struct {
		name       string
		state      *PRState
		failGet    bool
		ev         PREvent
		wantErr    bool
		wantSet    bool
		wantFacts  []prwire.PRLifecycleEvent
		wantDMs    int
		wantStatus string
	}{
		{
			name: "registered pr publishes once", state: registeredPR(), ev: ev("h1"), wantSet: true, wantStatus: RegistryStatusConflict,
			wantFacts: []prwire.PRLifecycleEvent{{Event: "conflict", Repo: "azylman/aerial", PRNumber: 101, Branch: "feat", HeadSHA: "h1", TargetID: testTarget, Status: "conflict", OccurredAt: at}},
		},
		{name: "published head dedupes", state: published(), ev: ev("h1"), wantSet: true, wantStatus: RegistryStatusOpen},
		{name: "collaborator pr fires the dm", state: collaboratorPR(), ev: ev(""), wantSet: true, wantDMs: 1, wantStatus: RegistryStatusOpen},
		{name: "stale head drops", state: registeredPR(), ev: ev("h0"), wantStatus: RegistryStatusOpen},
		{name: "kv failure surfaces", failGet: true, ev: ev("h1"), wantErr: true},
		{name: "invalid event ignored", state: registeredPR(), ev: PREvent{Repo: "azylman/aerial"}, wantStatus: RegistryStatusOpen},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc, rec := prKV(t, tc.state, tc.failGet, false)
			stubRun(mc, true)
			facts := &fakeFactPublisher{}
			eri := &fakeEriEffector{}
			err := NewPRObjectService().WithFactPublisher(facts).WithEriEffector(eri).HandleBranchConflict(restate.WithMockContext(mc), tc.ev)
			require.Equal(t, tc.wantErr, err != nil)
			require.Equal(t, tc.wantSet, rec.setCalled)
			if tc.failGet {
				return
			}
			var gotFacts []prwire.PRLifecycleEvent
			for _, c := range facts.Calls() {
				c.fact.OccurredAt = at
				gotFacts = append(gotFacts, c.fact)
			}
			require.Equal(t, tc.wantFacts, gotFacts)
			require.Len(t, eri.Calls(), tc.wantDMs)
			require.Equal(t, tc.wantStatus, tc.state.Status)
		})
	}
}

func TestPRObjectServiceHandleHeadRefMissing(t *testing.T) {
	t.Parallel()
	ev := func(head string) PREvent {
		return PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: head, Branch: "dependabot/x"}
	}
	tests := []struct {
		name         string
		state        *PRState
		failGet      bool
		ev           PREvent
		wantErr      bool
		wantSet      bool
		wantFacts    []prwire.PRLifecycleEvent
		wantTerminal TerminalState
		wantIndex    bool
	}{
		{
			name: "stale head ref closes the pr", state: registeredPR(), ev: ev("h1"), wantSet: true, wantTerminal: TerminalClosed, wantIndex: true,
			wantFacts: []prwire.PRLifecycleEvent{{Event: "closed_unmerged", Repo: "azylman/aerial", PRNumber: 101, Branch: "dependabot/x", HeadSHA: "h1", TargetID: testTarget, Status: "closed_unmerged"}},
		},
		{name: "moved head drops", state: registeredPR(), ev: ev("h0")},
		{name: "kv failure surfaces", failGet: true, ev: ev("h1"), wantErr: true},
		{name: "invalid event ignored", state: registeredPR(), ev: PREvent{Repo: "azylman/aerial"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc, rec := prKV(t, tc.state, tc.failGet, false)
			stubRun(mc, true)
			facts := &fakeFactPublisher{}
			err := NewPRObjectService().WithFactPublisher(facts).HandleHeadRefMissing(restate.WithMockContext(mc), tc.ev)
			require.Equal(t, tc.wantErr, err != nil)
			require.Equal(t, tc.wantSet, rec.setCalled)
			if tc.failGet {
				return
			}
			var gotFacts []prwire.PRLifecycleEvent
			for _, c := range facts.Calls() {
				c.fact.OccurredAt = time.Time{}
				gotFacts = append(gotFacts, c.fact)
			}
			require.Equal(t, tc.wantFacts, gotFacts)
			require.Equal(t, tc.wantTerminal, tc.state.Terminal)
			indexed := false
			for _, s := range rec.sends.snapshot() {
				indexed = indexed || s.method == prwire.RepoHandlerPRIndex
			}
			require.Equal(t, tc.wantIndex, indexed)
		})
	}
}

func TestRestateConflictCheckerCheckConflict(t *testing.T) {
	t.Parallel()
	no := false
	tests := []struct {
		name     string
		gh       GitHubEffector
		want     bool
		wantErr  bool
		wantCall bool
	}{
		{name: "dirty open head conflicts", gh: &fakeGitHub{mergeability: fetchResult{pr: GitHubPR{State: "open", Mergeable: &no, Head: GitHubPRRef{SHA: "H1"}}}}, want: true},
		{name: "merged is not a conflict", gh: &fakeGitHub{mergeability: fetchResult{pr: GitHubPR{Merged: true, Mergeable: &no}}}},
		{name: "closed is not a conflict", gh: &fakeGitHub{mergeability: fetchResult{pr: GitHubPR{State: "closed", Mergeable: &no}}}},
		{name: "moved head is not a conflict", gh: &fakeGitHub{mergeability: fetchResult{pr: GitHubPR{State: "open", Mergeable: &no, Head: GitHubPRRef{SHA: "h2"}}}}},
		{name: "terminal read is not a conflict", gh: &fakeGitHub{mergeability: fetchResult{err: errGHNotFound}}},
		{name: "retryable read fails", gh: &fakeGitHub{mergeability: fetchResult{err: errGHServer}}, wantErr: true},
		{name: "missing client fails", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := restateConflictChecker{gh: tc.gh}.CheckConflict(context.Background(), "azylman/aerial", 101, "h1")
			require.Equal(t, tc.want, got)
			require.Equal(t, tc.wantErr, err != nil)
		})
	}
}

func TestRepoObjectService_HandleAutoMergeFallback(t *testing.T) {
	t.Parallel()
	yes := true
	cleanPR := openGitHubPR(7, "bot", "h7")
	cleanPR.Mergeable = &yes
	cleanPR.MergeableState = "clean"
	activeState := func() *RepoState {
		st := NewRepoState("azylman/aerial")
		st.MarkPRUpdatedForMain(7)
		return st
	}
	tests := []struct {
		name         string
		req          AutoMergeFallbackRequest
		seed         *RepoState
		gh           *fakeGitHub
		wantErr      bool
		wantTerminal bool
		wantSet      bool
		wantCalls    []string
		wantSends    []sentCall
	}{
		{
			name:      "executes clean fallback merge",
			req:       AutoMergeFallbackRequest{PRNumber: 7, HeadSHA: "h7"},
			seed:      activeState(),
			gh:        &fakeGitHub{mergeability: fetchResult{pr: cleanPR}, merge: mergeResult{outcome: MergePRMerged}},
			wantSet:   true,
			wantCalls: []string{"mergeability 7", "checks h7", "merge 7 h7 squash"},
		},
		{
			name: "retryable error schedules delayed retry",
			req:  AutoMergeFallbackRequest{PRNumber: 7, HeadSHA: "h7", Attempt: 1},
			seed: activeState(),
			gh:   &fakeGitHub{mergeability: fetchResult{err: errGHServer}},
			wantSends: []sentCall{{
				service: "RepoObject", key: "azylman/aerial", method: prwire.RepoHandlerAutoMergeFallback,
				input: AutoMergeFallbackRequest{PRNumber: 7, HeadSHA: "h7", Attempt: 2}, delayed: true,
			}},
		},
		{
			name: "exhausted retry budget drops",
			req:  AutoMergeFallbackRequest{PRNumber: 7, HeadSHA: "h7", Attempt: maxRepoEffectRetries},
			seed: activeState(),
			gh:   &fakeGitHub{mergeability: fetchResult{err: errGHServer}},
		},
		{
			name:         "invalid request fails terminally",
			req:          AutoMergeFallbackRequest{PRNumber: 0, HeadSHA: "h7"},
			seed:         activeState(),
			gh:           &fakeGitHub{},
			wantErr:      true,
			wantTerminal: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc, rec := repoKV(t, tc.seed, false)
			mc.On("Key").Return("azylman/aerial").Maybe()
			stubRun(mc, true)
			svc := NewRepoObjectService().WithGitHub(tc.gh)
			err := svc.HandleAutoMergeFallback(restate.WithMockContext(mc), tc.req)
			require.Equal(t, tc.wantErr, err != nil)
			if tc.wantTerminal {
				require.True(t, restate.IsTerminalError(err))
			}
			require.Equal(t, tc.wantSet, rec.setCalled)
			require.Equal(t, tc.wantSends, rec.sends.snapshot())
			if tc.wantCalls != nil {
				require.Equal(t, tc.wantCalls, tc.gh.Calls())
			}
		})
	}
}
