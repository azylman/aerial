package prstate

import (
	"context"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	restate "github.com/restatedev/sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
)

func stallTestCleanPR() GitHubPR {
	yes := true
	return GitHubPR{
		Number:         101,
		State:          "open",
		User:           GitHubUser{Login: "azylman"},
		Head:           GitHubPRRef{SHA: "h1", Repo: &GitHubPRRepo{FullName: "azylman/aerial"}},
		Base:           GitHubPRRef{Repo: &GitHubPRRepo{FullName: "azylman/aerial"}},
		Mergeable:      &yes,
		MergeableState: "clean",
	}
}

func stallTestBaseState() *PRState {
	st := NewPRState("azylman/aerial", 101)
	st.HeadSHA = "h1"
	st.AutoMergeStallCheckSeq = 3
	return st
}

func TestPRObjectService_HandleAutoMergeStallCheck_Guards(t *testing.T) {
	t.Parallel()
	yes, no := true, false
	baseReq := AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 3}

	prWith := func(mod func(*GitHubPR)) GitHubPR {
		pr := stallTestCleanPR()
		mod(&pr)
		return pr
	}

	tests := []struct {
		name      string
		seed      *PRState
		req       AutoMergeStallCheckRequest
		gh        *fakeGitHub
		wantCalls []string
		wantSends []sentCall
	}{
		{
			name: "superseded seq drops with zero github calls",
			seed: stallTestBaseState(),
			req:  AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 2},
			gh:   &fakeGitHub{mergeability: fetchResult{pr: stallTestCleanPR()}},
		},
		{
			name: "terminal pr drops with zero github calls",
			seed: func() *PRState { st := stallTestBaseState(); st.MarkTerminal(TerminalMerged); return st }(),
			req:  baseReq,
			gh:   &fakeGitHub{mergeability: fetchResult{pr: stallTestCleanPR()}},
		},
		{
			name: "head mismatch drops with zero github calls",
			seed: func() *PRState { st := stallTestBaseState(); st.HeadSHA = "h2"; return st }(),
			req:  baseReq,
			gh:   &fakeGitHub{mergeability: fetchResult{pr: stallTestCleanPR()}},
		},
		{
			name: "reopen epoch mismatch drops with zero github calls",
			seed: func() *PRState { st := stallTestBaseState(); st.ReopenEpoch = 1; return st }(),
			req:  baseReq,
			gh:   &fakeGitHub{mergeability: fetchResult{pr: stallTestCleanPR()}},
		},
		{
			name:      "untrusted author does not merge",
			seed:      stallTestBaseState(),
			req:       baseReq,
			gh:        &fakeGitHub{mergeability: fetchResult{pr: prWith(func(p *GitHubPR) { p.User.Login = "stranger"; p.AuthorAssociation = "NONE" })}},
			wantCalls: []string{"mergeability 101"},
		},
		{
			name:      "draft pr does not merge",
			seed:      stallTestBaseState(),
			req:       baseReq,
			gh:        &fakeGitHub{mergeability: fetchResult{pr: prWith(func(p *GitHubPR) { p.Draft = true })}},
			wantCalls: []string{"mergeability 101"},
		},
		{
			name:      "fork pr does not merge",
			seed:      stallTestBaseState(),
			req:       baseReq,
			gh:        &fakeGitHub{mergeability: fetchResult{pr: prWith(func(p *GitHubPR) { p.Head.Repo = &GitHubPRRepo{FullName: "contributor/aerial"} })}},
			wantCalls: []string{"mergeability 101"},
		},
		{
			name:      "blocked head checks do not merge",
			seed:      stallTestBaseState(),
			req:       baseReq,
			gh:        &fakeGitHub{mergeability: fetchResult{pr: stallTestCleanPR()}, blocked: map[string]bool{"h1": true}},
			wantCalls: []string{"mergeability 101", "checks h1"},
		},
		{
			name:      "non-clean mergeable state does not merge",
			seed:      stallTestBaseState(),
			req:       baseReq,
			gh:        &fakeGitHub{mergeability: fetchResult{pr: prWith(func(p *GitHubPR) { p.Mergeable = &yes; p.MergeableState = "blocked" })}},
			wantCalls: []string{"mergeability 101"},
		},
		{
			name:      "unmergeable pr does not merge",
			seed:      stallTestBaseState(),
			req:       baseReq,
			gh:        &fakeGitHub{mergeability: fetchResult{pr: prWith(func(p *GitHubPR) { p.Mergeable = &no; p.MergeableState = "clean" })}},
			wantCalls: []string{"mergeability 101"},
		},
		{
			name: "mergeability unknown reschedules bounded retry",
			seed: stallTestBaseState(),
			req:  baseReq,
			gh: &fakeGitHub{mergeability: fetchResult{pr: GitHubPR{
				Number: 101, State: "open", Head: GitHubPRRef{SHA: "h1"},
				MergeableState: "unknown", AutoMerge: &GitHubAutoMerge{MergeMethod: "squash"},
			}}},
			wantCalls: []string{"mergeability 101"},
			wantSends: []sentCall{{
				service: "PRObject", key: "azylman/aerial#101", method: prwire.PRHandlerAutoMergeStallCheck,
				input:   AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 3, Attempt: 1},
				delayed: true,
			}},
		},
		{
			name: "unarmed pr with unknown mergeability reschedules bounded retry",
			seed: func() *PRState { st := stallTestBaseState(); st.AutoMergeArmed = false; return st }(),
			req:  baseReq,
			gh: &fakeGitHub{mergeability: fetchResult{pr: GitHubPR{
				Number: 101, State: "open", Head: GitHubPRRef{SHA: "h1"},
				MergeableState: "unknown",
			}}},
			wantCalls: []string{"mergeability 101"},
			wantSends: []sentCall{{
				service: "PRObject", key: "azylman/aerial#101", method: prwire.PRHandlerAutoMergeStallCheck,
				input:   AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 3, Attempt: 1},
				delayed: true,
			}},
		},
		{
			name: "mergeability unknown stops at retry cap",
			seed: stallTestBaseState(),
			req:  AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 3, Attempt: maxAutoMergeStallUnknownRetries},
			gh: &fakeGitHub{mergeability: fetchResult{pr: GitHubPR{
				Number: 101, State: "open", Head: GitHubPRRef{SHA: "h1"},
				MergeableState: "unknown", AutoMerge: &GitHubAutoMerge{MergeMethod: "squash"},
			}}},
			wantCalls: []string{"mergeability 101"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc, rec := newStateMock(t, tc.seed)
			stubRun(mc, true)
			err := NewPRObjectService().WithGitHub(tc.gh).HandleAutoMergeStallCheck(restate.WithMockContext(mc), tc.req)
			require.NoError(t, err)
			require.Equal(t, tc.wantCalls, tc.gh.Calls())
			require.Equal(t, tc.wantSends, rec.sends.snapshot())
		})
	}
}

func TestPRObjectService_HandleAutoMergeStallCheck_UnstableGuards(t *testing.T) {
	t.Parallel()
	unstablePR := stallTestCleanPR()
	unstablePR.MergeableState = "unstable"

	tests := []struct {
		name      string
		req       AutoMergeStallCheckRequest
		gh        *fakeGitHub
		wantCalls []string
	}{
		{
			name:      "unstable pr with blocked head checks does not merge",
			req:       AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 3},
			gh:        &fakeGitHub{mergeability: fetchResult{pr: unstablePR}, blocked: map[string]bool{"h1": true}},
			wantCalls: []string{"mergeability 101", "unstable-checks h1"},
		},
		{
			name:      "unstable pr with empty head checks does not merge even after grace",
			req:       AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 3, EmptyCheckGraceDone: true},
			gh:        &fakeGitHub{mergeability: fetchResult{pr: unstablePR}, emptyChecks: map[string]bool{"h1": true}},
			wantCalls: []string{"mergeability 101", "unstable-checks h1"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc, rec := newStateMock(t, stallTestBaseState())
			stubRun(mc, true)
			err := NewPRObjectService().WithGitHub(tc.gh).HandleAutoMergeStallCheck(restate.WithMockContext(mc), tc.req)
			require.NoError(t, err)
			require.Equal(t, tc.wantCalls, tc.gh.Calls())
			require.Empty(t, rec.sends.snapshot())
		})
	}
}

func TestPRObjectService_HandleAutoMergeStallCheck_Merge(t *testing.T) {
	baseReq := AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 3}

	unstablePR := stallTestCleanPR()
	unstablePR.MergeableState = "unstable"
	tests := []struct {
		name               string
		seed               *PRState
		req                AutoMergeStallCheckRequest
		gh                 *fakeGitHub
		wantCalls          []string
		wantSends          []sentCall
		wantRemediatedIncr float64
	}{
		{
			name: "clean check-clear pr merges without native auto_merge and increments counter",
			seed: stallTestBaseState(),
			req:  baseReq,
			gh: &fakeGitHub{
				mergeability: fetchResult{pr: stallTestCleanPR()},
				workflowRuns: map[string][]MetadataWorkflowRun{"h1": {{ID: 1, Status: "completed", Conclusion: "success"}}},
				mergePR:      mergePRResult{outcome: MergePRMerged},
			},
			wantCalls:          []string{"mergeability 101", "checks h1", "runs h1", "merge 101 h1 squash"},
			wantRemediatedIncr: 1,
		},
		{
			name: "unstable check-clear pr merges when non-required check is ignored",
			seed: stallTestBaseState(),
			req:  baseReq,
			gh: &fakeGitHub{
				mergeability: fetchResult{pr: unstablePR},
				workflowRuns: map[string][]MetadataWorkflowRun{"h1": {{ID: 1, Status: "completed", Conclusion: "success"}}},
				mergePR:      mergePRResult{outcome: MergePRMerged},
			},
			wantCalls:          []string{"mergeability 101", "unstable-checks h1", "runs h1", "merge 101 h1 squash"},
			wantRemediatedIncr: 1,
		},
		{
			name: "empty head checks reschedule once with grace flag preserving attempt",
			seed: stallTestBaseState(),
			req:  AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 3, Attempt: 1},
			gh: &fakeGitHub{
				mergeability: fetchResult{pr: stallTestCleanPR()},
				emptyChecks:  map[string]bool{"h1": true},
			},
			wantCalls: []string{"mergeability 101", "checks h1"},
			wantSends: []sentCall{{
				service: "PRObject", key: "azylman/aerial#101", method: prwire.PRHandlerAutoMergeStallCheck,
				input:   AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 3, Attempt: 1, EmptyCheckGraceDone: true},
				delayed: true,
			}},
		},
		{
			name: "empty head checks after grace recheck with no workflow runs merges via squash",
			seed: stallTestBaseState(),
			req:  AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 3, EmptyCheckGraceDone: true},
			gh: &fakeGitHub{
				mergeability: fetchResult{pr: stallTestCleanPR()},
				emptyChecks:  map[string]bool{"h1": true},
				mergePR:      mergePRResult{outcome: MergePRMerged},
			},
			wantCalls:          []string{"mergeability 101", "checks h1", "runs h1", "merge 101 h1 squash"},
			wantRemediatedIncr: 1,
		},
		{
			name: "blocked 405/409/422 merge is terminal no-op",
			seed: stallTestBaseState(),
			req:  baseReq,
			gh: &fakeGitHub{
				mergeability: fetchResult{pr: stallTestCleanPR()},
				mergePR:      mergePRResult{outcome: MergePRBlocked},
			},
			wantCalls: []string{"mergeability 101", "checks h1", "runs h1", "merge 101 h1 squash"},
		},
		{
			name: "429 rate limited merge reschedules delayed retry",
			seed: stallTestBaseState(),
			req:  baseReq,
			gh: &fakeGitHub{
				mergeability: fetchResult{pr: stallTestCleanPR()},
				mergePR:      mergePRResult{err: &GitHubError{Status: 429, RateLimited: true, RetryAfter: 120 * time.Second, Message: "rate limited"}},
			},
			wantCalls: []string{"mergeability 101", "checks h1", "runs h1", "merge 101 h1 squash"},
			wantSends: []sentCall{{
				service: "PRObject", key: "azylman/aerial#101", method: prwire.PRHandlerAutoMergeStallCheck,
				input:   AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 3, Attempt: 1},
				delayed: true,
			}},
		},
		{
			name:      "retryable fetch error reschedules delayed retry",
			seed:      stallTestBaseState(),
			req:       baseReq,
			gh:        &fakeGitHub{mergeability: fetchResult{err: errGHServer}},
			wantCalls: []string{"mergeability 101"},
			wantSends: []sentCall{{
				service: "PRObject", key: "azylman/aerial#101", method: prwire.PRHandlerAutoMergeStallCheck,
				input:   AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 3, Attempt: 1},
				delayed: true,
			}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mc, rec := newStateMock(t, tc.seed)
			stubRun(mc, true)
			before := testutil.ToFloat64(autoMergeStallRemediatedTotal)
			err := NewPRObjectService().WithGitHub(tc.gh).HandleAutoMergeStallCheck(restate.WithMockContext(mc), tc.req)
			require.NoError(t, err)
			require.Equal(t, tc.wantCalls, tc.gh.Calls())
			require.Equal(t, tc.wantSends, rec.sends.snapshot())
			require.Equal(t, tc.wantRemediatedIncr, testutil.ToFloat64(autoMergeStallRemediatedTotal)-before)
		})
	}
}

func TestPRObjectService_HandleAutoMergeStallCheck_WorkflowRunAndReadErrorGuards(t *testing.T) {
	t.Parallel()
	baseReq := AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 3}
	graceReq := AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 3, EmptyCheckGraceDone: true}

	tests := []struct {
		name      string
		req       AutoMergeStallCheckRequest
		gh        *fakeGitHub
		wantCalls []string
		wantSends []sentCall
	}{
		{
			name: "clear head checks with queued workflow run does not merge and schedules bounded recheck",
			req:  baseReq,
			gh: &fakeGitHub{
				mergeability: fetchResult{pr: stallTestCleanPR()},
				workflowRuns: map[string][]MetadataWorkflowRun{"h1": {{ID: 1, Status: "completed", Conclusion: "success"}, {ID: 2, Status: "queued"}}},
			},
			wantCalls: []string{"mergeability 101", "checks h1", "runs h1"},
			wantSends: []sentCall{{
				service: "PRObject", key: "azylman/aerial#101", method: prwire.PRHandlerAutoMergeStallCheck,
				input:   AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 3, IncompleteRunChecks: 1},
				delayed: true,
			}},
		},
		{
			name: "clear head checks with incomplete workflow run stops at recheck cap",
			req:  AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 3, IncompleteRunChecks: maxAutoMergeIncompleteRunRechecks},
			gh: &fakeGitHub{
				mergeability: fetchResult{pr: stallTestCleanPR()},
				workflowRuns: map[string][]MetadataWorkflowRun{"h1": {{ID: 2, Status: "in_progress"}}},
			},
			wantCalls: []string{"mergeability 101", "checks h1", "runs h1"},
		},
		{
			name: "clear head checks retries on retryable workflow-runs error",
			req:  baseReq,
			gh: &fakeGitHub{
				mergeability:    fetchResult{pr: stallTestCleanPR()},
				workflowRunsErr: errGHServer,
			},
			wantCalls: []string{"mergeability 101", "checks h1", "runs h1"},
			wantSends: []sentCall{{
				service: "PRObject", key: "azylman/aerial#101", method: prwire.PRHandlerAutoMergeStallCheck,
				input:   AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 3, Attempt: 1},
				delayed: true,
			}},
		},
		{
			name: "empty head checks after grace recheck with completed workflow run does not merge",
			req:  graceReq,
			gh: &fakeGitHub{
				mergeability: fetchResult{pr: stallTestCleanPR()},
				emptyChecks:  map[string]bool{"h1": true},
				workflowRuns: map[string][]MetadataWorkflowRun{"h1": {{ID: 42, Status: "completed", Conclusion: "success"}}},
			},
			wantCalls: []string{"mergeability 101", "checks h1", "runs h1"},
		},
		{
			name: "empty head checks after grace recheck retries on retryable workflow-runs error",
			req:  graceReq,
			gh: &fakeGitHub{
				mergeability:    fetchResult{pr: stallTestCleanPR()},
				emptyChecks:     map[string]bool{"h1": true},
				workflowRunsErr: errGHServer,
			},
			wantCalls: []string{"mergeability 101", "checks h1", "runs h1"},
			wantSends: []sentCall{{
				service: "PRObject", key: "azylman/aerial#101", method: prwire.PRHandlerAutoMergeStallCheck,
				input:   AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 3, Attempt: 1, EmptyCheckGraceDone: true},
				delayed: true,
			}},
		},
		{
			name: "retryable check-runs read error reschedules delayed retry",
			req:  baseReq,
			gh: &fakeGitHub{
				mergeability: fetchResult{pr: stallTestCleanPR()},
				checkErrors:  map[string]bool{"h1": true},
			},
			wantCalls: []string{"mergeability 101", "checks h1"},
			wantSends: []sentCall{{
				service: "PRObject", key: "azylman/aerial#101", method: prwire.PRHandlerAutoMergeStallCheck,
				input:   AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 3, Attempt: 1},
				delayed: true,
			}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc, rec := newStateMock(t, stallTestBaseState())
			stubRun(mc, true)
			err := NewPRObjectService().WithGitHub(tc.gh).HandleAutoMergeStallCheck(restate.WithMockContext(mc), tc.req)
			require.NoError(t, err)
			require.Equal(t, tc.wantCalls, tc.gh.Calls())
			require.Equal(t, tc.wantSends, rec.sends.snapshot())
		})
	}
}

func TestPRObjectService_HandleAutoMergeStallCheck_IncompleteRunThenCancelledMerges(t *testing.T) {
	t.Parallel()
	baseReq := AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 3}

	ghFirst := &fakeGitHub{
		mergeability: fetchResult{pr: stallTestCleanPR()},
		workflowRuns: map[string][]MetadataWorkflowRun{"h1": {{ID: 1, Status: "completed", Conclusion: "success"}, {ID: 2, Status: "in_progress"}}},
	}
	mc1, rec1 := newStateMock(t, stallTestBaseState())
	stubRun(mc1, true)
	err := NewPRObjectService().WithGitHub(ghFirst).HandleAutoMergeStallCheck(restate.WithMockContext(mc1), baseReq)
	require.NoError(t, err)
	require.Equal(t, []string{"mergeability 101", "checks h1", "runs h1"}, ghFirst.Calls())
	sends := rec1.sends.snapshot()
	require.Len(t, sends, 1)
	recheckReq, ok := sends[0].input.(AutoMergeStallCheckRequest)
	require.True(t, ok)
	require.Equal(t, 1, recheckReq.IncompleteRunChecks)
	require.Equal(t, baseReq.Seq, recheckReq.Seq)

	ghSecond := &fakeGitHub{
		mergeability: fetchResult{pr: stallTestCleanPR()},
		workflowRuns: map[string][]MetadataWorkflowRun{"h1": {{ID: 1, Status: "completed", Conclusion: "success"}, {ID: 2, Status: "completed", Conclusion: "cancelled"}}},
		mergePR:      mergePRResult{outcome: MergePRMerged},
	}
	mc2, rec2 := newStateMock(t, stallTestBaseState())
	stubRun(mc2, true)
	err = NewPRObjectService().WithGitHub(ghSecond).HandleAutoMergeStallCheck(restate.WithMockContext(mc2), recheckReq)
	require.NoError(t, err)
	require.Equal(t, []string{"mergeability 101", "checks h1", "runs h1", "merge 101 h1 squash"}, ghSecond.Calls())
	require.Empty(t, rec2.sends.snapshot())
}

func TestPRObjectService_HandleApprovalPassed(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		seed      *PRState
		ev        PREvent
		wantSeq   uint64
		wantSends []sentCall
	}{
		{
			name: "armed open pr schedules debounced stall check",
			seed: func() *PRState {
				st := NewPRState("azylman/aerial", 101)
				st.HeadSHA = "h1"
				st.AutoMergeArmed = true
				return st
			}(),
			ev:      PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1"},
			wantSeq: 1,
			wantSends: []sentCall{{
				service: "PRObject", key: "azylman/aerial#101", method: prwire.PRHandlerAutoMergeStallCheck,
				input:   AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 1},
				delayed: true,
			}},
		},
		{
			name: "locally unarmed open pr still schedules debounced stall check",
			seed: func() *PRState {
				st := NewPRState("azylman/aerial", 101)
				st.HeadSHA = "h1"
				return st
			}(),
			ev:      PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1"},
			wantSeq: 1,
			wantSends: []sentCall{{
				service: "PRObject", key: "azylman/aerial#101", method: prwire.PRHandlerAutoMergeStallCheck,
				input:   AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 1},
				delayed: true,
			}},
		},
		{
			name: "terminal pr does not schedule stall check",
			seed: func() *PRState {
				st := NewPRState("azylman/aerial", 101)
				st.HeadSHA = "h1"
				st.MarkTerminal(TerminalMerged)
				return st
			}(),
			ev: PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1"},
		},
		{
			name: "stale head event is dropped",
			seed: func() *PRState {
				st := NewPRState("azylman/aerial", 101)
				st.HeadSHA = "h2"
				st.AutoMergeArmed = true
				return st
			}(),
			ev: PREvent{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc, rec := newStateMock(t, tc.seed)
			err := NewPRObjectService().WithGitHub(&fakeGitHub{}).HandleApprovalPassed(restate.WithMockContext(mc), tc.ev)
			require.NoError(t, err)
			require.Equal(t, tc.wantSends, rec.sends.snapshot())
			if tc.wantSeq > 0 {
				require.NotNil(t, rec.saved)
				require.Equal(t, tc.wantSeq, rec.saved.AutoMergeStallCheckSeq)
			}
		})
	}
}

func TestPRObjectService_HandleCheckPassed_StallCheck(t *testing.T) {
	t.Parallel()
	wantSend := []sentCall{{
		service: "PRObject", key: "azylman/aerial#101", method: prwire.PRHandlerAutoMergeStallCheck,
		input:   AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 1},
		delayed: true,
	}}
	tests := []struct {
		name      string
		seedHead  string
		ghHead    string
		wantSeq   uint64
		wantSends []sentCall
	}{
		{name: "armed pr schedules stall check", seedHead: "h1", ghHead: "h1", wantSeq: 1, wantSends: wantSend},
		{name: "stale head drops without scheduling", seedHead: "h2", ghHead: "h2"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := NewPRState("azylman/aerial", 101)
			st.HeadSHA = tc.seedHead
			st.AutoMergeArmed = true
			mc, rec := newStateMock(t, st)
			stubRun(mc, true)
			gh := &fakeGitHub{fetches: map[int]fetchResult{101: {pr: GitHubPR{State: "open", Head: GitHubPRRef{SHA: tc.ghHead}}}}}
			err := NewPRObjectService().WithGitHub(gh).HandleCheckPassed(restate.WithMockContext(mc), PREvent{
				Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", CheckName: "ci/unit",
			})
			require.NoError(t, err)
			require.Equal(t, tc.wantSends, rec.sends.snapshot())
			if tc.wantSeq > 0 {
				require.NotNil(t, rec.saved)
				require.Equal(t, tc.wantSeq, rec.saved.AutoMergeStallCheckSeq)
			}
		})
	}
}

func TestPRObjectService_HandleCIRecovered_StallCheck(t *testing.T) {
	t.Parallel()
	st := NewPRState("azylman/aerial", 101)
	st.HeadSHA = "h1"
	st.AutoMergeArmed = true
	st.RecordFailedCheckRunDetailed("h1", "ci/unit")
	st.RecordFailedCISHA("h1")
	mc, rec := newStateMock(t, st)
	stubRun(mc, true)
	_, err := NewPRObjectService().WithGitHub(&fakeGitHub{}).HandleCIRecovered(restate.WithMockContext(mc), PREvent{
		Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", CheckName: "ci/unit",
	})
	require.NoError(t, err)
	require.Equal(t, []sentCall{{
		service: "PRObject", key: "azylman/aerial#101", method: prwire.PRHandlerAutoMergeStallCheck,
		input:   AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 1},
		delayed: true,
	}}, rec.sends.snapshot())
	require.NotNil(t, rec.saved)
	require.Equal(t, uint64(1), rec.saved.AutoMergeStallCheckSeq)
}

func TestPRObjectService_HandleAutoMergeStallCheck_DirtyConflict(t *testing.T) {
	t.Parallel()
	no := false
	baseReq := AutoMergeStallCheckRequest{Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 3}
	trackedState := func(armed bool, conflictSHA string) *PRState {
		st := stallTestBaseState()
		st.TargetID = "target-1"
		st.AutoMergeArmed = armed
		st.ConflictPublished = conflictSHA
		return st
	}
	dirtyPR := func(armed bool) GitHubPR {
		pr := GitHubPR{
			Number:         101,
			State:          "open",
			Title:          "Fix born-dirty conflict",
			Head:           GitHubPRRef{Ref: "feat/dirty", SHA: "h1"},
			Mergeable:      &no,
			MergeableState: "dirty",
		}
		if armed {
			pr.AutoMerge = &GitHubAutoMerge{MergeMethod: "squash"}
		}
		return pr
	}

	tests := []struct {
		name               string
		seed               *PRState
		pr                 GitHubPR
		wantPublishedCount int
		wantConflictSHA    string
		wantStatus         string
	}{
		{
			name:               "tracked dirty pr publishes conflict fact",
			seed:               trackedState(true, ""),
			pr:                 dirtyPR(true),
			wantPublishedCount: 1,
			wantConflictSHA:    "h1",
			wantStatus:         RegistryStatusConflict,
		},
		{
			name:               "repeat stall check on same dirty head dedupes cleanly",
			seed:               trackedState(false, "h1"),
			pr:                 dirtyPR(true),
			wantPublishedCount: 0,
		},
		{
			name:               "untracked dirty pr does not publish conflict fact",
			seed:               stallTestBaseState(),
			pr:                 dirtyPR(true),
			wantPublishedCount: 0,
		},
		{
			name: "non-dirty unmergeable clean state does not publish conflict fact",
			seed: trackedState(true, ""),
			pr: GitHubPR{
				Number: 101, State: "open", Head: GitHubPRRef{Ref: "feat/dirty", SHA: "h1"},
				Mergeable: &no, MergeableState: "clean", AutoMerge: &GitHubAutoMerge{MergeMethod: "squash"},
			},
			wantPublishedCount: 0,
		},
		{
			name: "non-dirty unmergeable blocked state does not publish conflict fact",
			seed: trackedState(true, ""),
			pr: GitHubPR{
				Number: 101, State: "open", Head: GitHubPRRef{Ref: "feat/dirty", SHA: "h1"},
				Mergeable: &no, MergeableState: "blocked", AutoMerge: &GitHubAutoMerge{MergeMethod: "squash"},
			},
			wantPublishedCount: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mc, rec := newStateMock(t, tc.seed)
			stubRun(mc, true)
			gh := &fakeGitHub{mergeability: fetchResult{pr: tc.pr}}
			pub := &fakeFactPublisher{}
			err := NewPRObjectService().WithGitHub(gh).WithFactPublisher(pub).HandleAutoMergeStallCheck(restate.WithMockContext(mc), baseReq)
			require.NoError(t, err)
			require.Equal(t, []string{"mergeability 101"}, gh.Calls())
			calls := pub.Calls()
			require.Len(t, calls, tc.wantPublishedCount)
			if tc.wantPublishedCount > 0 {
				require.Equal(t, FactEventConflict, calls[0].fact.Event)
				require.Equal(t, "h1", calls[0].fact.HeadSHA)
				require.Equal(t, "feat/dirty", calls[0].fact.Branch)
				require.NotNil(t, rec.saved)
				require.Equal(t, tc.wantConflictSHA, rec.saved.ConflictPublished)
				require.Equal(t, tc.wantStatus, rec.saved.Status)
			}
		})
	}
}

func TestPRObjectService_HandleAutoMergeStallCheck_TrustedBotLogin(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name              string
		authorLogin       string
		authorAssociation string
		staticLogins      []string
		resolvedLogin     string
		wantResolverCalls int
		wantMerged        bool
	}{
		{
			name:              "static trusted login skips resolver and merges",
			authorLogin:       "custom-static[bot]",
			authorAssociation: "NONE",
			staticLogins:      []string{"custom-static[bot]"},
			resolvedLogin:     "other-app[bot]",
			wantResolverCalls: 0,
			wantMerged:        true,
		},
		{
			name:              "lazy resolver trusts configured app bot and merges",
			authorLogin:       "cluster-app[bot]",
			authorAssociation: "NONE",
			resolvedLogin:     "cluster-app[bot]",
			wantResolverCalls: 1,
			wantMerged:        true,
		},
		{
			name:              "untrusted author with non-matching resolver skips merge",
			authorLogin:       "stranger[bot]",
			authorAssociation: "NONE",
			resolvedLogin:     "cluster-app[bot]",
			wantResolverCalls: 1,
			wantMerged:        false,
		},
		{
			name:              "untrusted author with empty resolver result skips merge",
			authorLogin:       "stranger[bot]",
			authorAssociation: "NONE",
			resolvedLogin:     "",
			wantResolverCalls: 1,
			wantMerged:        false,
		},
		{
			name:              "owner login skips resolver and merges",
			authorLogin:       "azylman",
			authorAssociation: "NONE",
			resolvedLogin:     "cluster-app[bot]",
			wantResolverCalls: 0,
			wantMerged:        true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pr := stallTestCleanPR()
			pr.User.Login = tc.authorLogin
			pr.AuthorAssociation = tc.authorAssociation
			gh := &fakeGitHub{
				mergeability: fetchResult{pr: pr},
				mergePR:      mergePRResult{outcome: MergePRMerged},
			}
			resolverCalls := 0
			svc := NewPRObjectService().
				WithGitHub(gh).
				WithTrustedBotLogins(tc.staticLogins...).
				WithTrustedBotLoginResolver(func(context.Context) string {
					resolverCalls++
					return tc.resolvedLogin
				})
			mc, rec := newStateMock(t, stallTestBaseState())
			stubRun(mc, true)
			err := svc.HandleAutoMergeStallCheck(restate.WithMockContext(mc), AutoMergeStallCheckRequest{
				Repo: "azylman/aerial", PRNumber: 101, HeadSHA: "h1", Seq: 3,
			})
			require.NoError(t, err)
			assert.Equal(t, tc.wantResolverCalls, resolverCalls)
			assert.Empty(t, rec.sends.snapshot())
			if tc.wantMerged {
				assert.Equal(t, []string{"mergeability 101", "checks h1", "runs h1", "merge 101 h1 squash"}, gh.Calls())
			} else {
				assert.Equal(t, []string{"mergeability 101"}, gh.Calls())
			}
		})
	}
}
