package prstate

// Conflict and CI-recovery verdict tests: the Restate PRObject decides whether synapse publishes a conflict
// republish or recovers from CI failure. The conflict verdict records
// nothing, so a publish failure leaves the next invocation returning
// should_publish again (at-least-once); only the publish-recorded ack marks
// the conflict SHA. CI recovery reads the Restate-owned failure slots.

import (
	"testing"

	restate "github.com/restatedev/sdk-go"
	"github.com/stretchr/testify/require"
)

func conflictState(pr int, terminal TerminalState, published string) *PRState {
	s := NewPRState("azylman/aerial", pr)
	if terminal != TerminalNone {
		s.MarkTerminal(terminal)
	}
	if published != "" {
		s.MarkConflictPublished(published)
	}
	return s
}

func TestResolveConflictDispatchDecision(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name              string
		nilState          bool
		terminal          TerminalState
		stateHead         string
		published         string
		evHead            string
		wantDisposition   EventDisposition
		wantShouldPublish bool
		wantDeduped       bool
		wantErr           bool
		wantPublished     string
	}{
		{name: "fresh state publishes new sha", evHead: "aaa111", wantDisposition: DispositionApply, wantShouldPublish: true},
		{name: "unstaged head publishes without stale drop", stateHead: "old999", evHead: "aaa111", wantDisposition: DispositionApply, wantShouldPublish: true, wantPublished: ""},
		{name: "same sha dedupes after recorded publish", evHead: "aaa111", published: "aaa111", wantDisposition: DispositionApply, wantDeduped: true, wantPublished: "aaa111"},
		{name: "same sha dedupes case-insensitive", evHead: "AAA111", published: "aaa111", wantDisposition: DispositionApply, wantDeduped: true, wantPublished: "aaa111"},
		{name: "new sha publishes after recorded publish", evHead: "bbb222", published: "aaa111", wantDisposition: DispositionApply, wantShouldPublish: true, wantPublished: "aaa111"},
		{name: "merged terminal absorbs conflict", terminal: TerminalMerged, evHead: "aaa111", wantDisposition: DispositionAbsorbTerminal, wantPublished: ""},
		{name: "closed terminal absorbs conflict", terminal: TerminalClosed, evHead: "aaa111", wantDisposition: DispositionAbsorbTerminal, wantPublished: ""},
		{name: "nil state drops with error", nilState: true, evHead: "aaa111", wantDisposition: DispositionDropStale, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var s *PRState
			if !tc.nilState {
				s = conflictState(7, tc.terminal, tc.published)
				s.HeadSHA = tc.stateHead
			}
			ev := PREvent{Event: "conflict_detected", Repo: "azylman/aerial", PRNumber: 7, HeadSHA: tc.evHead}
			got, err := ResolveConflictDispatchDecision(s, ev)
			if tc.wantErr {
				require.Error(t, err, "ResolveConflictDispatchDecision err")
			} else {
				require.NoError(t, err, "ResolveConflictDispatchDecision err")
			}
			if !tc.wantErr {
				assertConflictDispatch(t, got, tc.wantDisposition, tc.wantShouldPublish, tc.wantDeduped)
				assertConflictResolveRecordedNothing(t, s, tc.nilState, tc.wantPublished)
			}
		})
	}
}

// assertConflictDispatch checks the resolve verdict fields.
func assertConflictDispatch(t *testing.T, got ConflictDispatchDecision, wantDisposition EventDisposition, wantShouldPublish, wantDeduped bool) {
	t.Helper()
	require.Equal(t, wantDisposition, got.Disposition, "Disposition")
	require.Equal(t, wantShouldPublish, got.ShouldPublish, "ShouldPublish")
	require.Equal(t, wantDeduped, got.Deduped, "Deduped")
}

// assertConflictResolveRecordedNothing checks the resolve recorded nothing.
func assertConflictResolveRecordedNothing(t *testing.T, s *PRState, nilState bool, wantPublished string) {
	t.Helper()
	if !nilState {
		require.Equal(t, wantPublished, s.ConflictPublished, "ConflictPublished (resolve must record nothing)")
	}
}

func TestRecordConflictPublished(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		nilState        bool
		terminal        TerminalState
		stateHead       string
		published       string
		evHead          string
		wantDisposition EventDisposition
		wantRecorded    bool
		wantDeduped     bool
		wantErr         bool
		wantPublished   string
	}{
		{name: "fresh publish records sha", evHead: "aaa111", wantDisposition: DispositionApply, wantRecorded: true, wantPublished: "aaa111"},
		{name: "recorded publish acks idempotent", published: "aaa111", evHead: "aaa111", wantDisposition: DispositionApply, wantRecorded: true, wantDeduped: true, wantPublished: "aaa111"},
		{name: "new sha overwrites recorded sha", published: "aaa111", evHead: "bbb222", wantDisposition: DispositionApply, wantRecorded: true, wantPublished: "bbb222"},
		{name: "unstaged head still records", stateHead: "old999", evHead: "aaa111", wantDisposition: DispositionApply, wantRecorded: true, wantPublished: "aaa111"},
		{name: "merged terminal absorbs without recording", terminal: TerminalMerged, evHead: "aaa111", wantDisposition: DispositionAbsorbTerminal, wantPublished: ""},
		{name: "closed terminal absorbs without recording", terminal: TerminalClosed, evHead: "aaa111", wantDisposition: DispositionAbsorbTerminal, wantPublished: ""},
		{name: "nil state drops with error", nilState: true, evHead: "aaa111", wantDisposition: DispositionDropStale, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var s *PRState
			if !tc.nilState {
				s = conflictState(7, tc.terminal, tc.published)
				s.HeadSHA = tc.stateHead
			}
			ev := PREvent{Event: "conflict_detected", Repo: "azylman/aerial", PRNumber: 7, HeadSHA: tc.evHead}
			got, err := RecordConflictPublished(s, ev)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err, "RecordConflictPublished err")
				assertConflictPublished(t, got, tc.wantDisposition, tc.wantRecorded, tc.wantDeduped)
				assertConflictPublishedState(t, s, tc.nilState, tc.wantPublished)
			}
		})
	}
}

// assertConflictPublished checks the publish-recorded outcome fields.
func assertConflictPublished(t *testing.T, got ConflictPublishedOutcome, wantDisposition EventDisposition, wantRecorded, wantDeduped bool) {
	t.Helper()
	require.Equal(t, wantDisposition, got.Disposition, "Disposition")
	require.Equal(t, wantRecorded, got.Recorded, "Recorded")
	require.Equal(t, wantDeduped, got.Deduped, "Deduped")
}

// assertConflictPublishedState checks the recorded conflict SHA.
func assertConflictPublishedState(t *testing.T, s *PRState, nilState bool, wantPublished string) {
	t.Helper()
	if !nilState {
		require.Equal(t, wantPublished, s.ConflictPublished, "ConflictPublished")
	}
}

func recoveryState(pr int, failedSHA, checksHead string, activeChecks []string, roborevActive bool) *PRState {
	s := NewPRState("azylman/aerial", pr)
	if failedSHA != "" {
		s.RecordFailedCISHA(failedSHA)
	}
	if checksHead != "" {
		for _, c := range activeChecks {
			s.RecordFailedCheckRunDetailed(checksHead, c)
		}
		if roborevActive {
			s.RecordFailedCheckRunDetailed(checksHead, "roborev")
		}
	}
	return s
}

func TestIsCIFailedForSHA(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		nilState  bool
		failedSHA string
		checks    []string
		roborev   bool
		querySHA  string
		want      bool
	}{
		{name: "recorded failed sha matches query", failedSHA: "aaa111", querySHA: "aaa111", want: true},
		{name: "recorded failed sha mismatches query", failedSHA: "aaa111", querySHA: "bbb222"},
		{name: "empty query matches any recorded failure", failedSHA: "aaa111", want: true},
		{name: "empty query without failure is clean", querySHA: "aaa111"},
		{name: "active check run matches query", checks: []string{"lint"}, querySHA: "aaa111", want: true},
		{name: "active roborev failure matches query", roborev: true, querySHA: "aaa111", want: true},
		{name: "active checks mismatch query", checks: []string{"lint"}, querySHA: "bbb222"},
		{name: "zero sha query never matches", failedSHA: "0000000", querySHA: "0000000"},
		{name: "nil state never failed", nilState: true, querySHA: "aaa111"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var s *PRState
			if !tc.nilState {
				head := tc.failedSHA
				if len(tc.checks) > 0 || tc.roborev {
					head = "aaa111"
				}
				s = recoveryState(7, tc.failedSHA, head, tc.checks, tc.roborev)
			}
			require.Equal(t, tc.want, s.IsCIFailedForSHA(tc.querySHA), "IsCIFailedForSHA(%q)", tc.querySHA)
		})
	}
}

func TestResolveCIRecovery(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		nilState        bool
		terminal        TerminalState
		failedSHA       string
		checks          []string
		roborev         bool
		querySHA        string
		checkName       string
		want            bool
		wantDisposition EventDisposition
		wantErr         bool
	}{
		{name: "failed sha recovers", failedSHA: "aaa111", querySHA: "aaa111", want: true, wantDisposition: DispositionApply},
		{name: "sha mismatch does not recover", failedSHA: "aaa111", querySHA: "bbb222", wantDisposition: DispositionApply},
		{name: "clean state does not recover", querySHA: "aaa111", wantDisposition: DispositionApply},
		{name: "unrelated check pass does not recover roborev failure", failedSHA: "aaa111", roborev: true, querySHA: "aaa111", checkName: "Console UI E2E Suite", wantDisposition: DispositionApply},
		{name: "roborev pass recovers roborev-only failure", failedSHA: "aaa111", roborev: true, querySHA: "aaa111", checkName: "roborev", want: true, wantDisposition: DispositionApply},
		{name: "partial check pass does not recover while another check fails", failedSHA: "aaa111", checks: []string{"lint", "test"}, querySHA: "aaa111", checkName: "lint", wantDisposition: DispositionApply},
		{name: "roborev pass does not recover while non-roborev check fails", failedSHA: "aaa111", checks: []string{"lint"}, roborev: true, querySHA: "aaa111", checkName: "roborev", wantDisposition: DispositionApply},
		{name: "last failing check pass recovers", failedSHA: "aaa111", checks: []string{"lint"}, querySHA: "aaa111", checkName: "lint", want: true, wantDisposition: DispositionApply},
		{name: "merged terminal absorbs recorded failure", terminal: TerminalMerged, failedSHA: "aaa111", querySHA: "aaa111", wantDisposition: DispositionAbsorbTerminal},
		{name: "closed terminal absorbs recorded failure", terminal: TerminalClosed, failedSHA: "aaa111", querySHA: "aaa111", wantDisposition: DispositionAbsorbTerminal},
		{name: "nil state errors", nilState: true, querySHA: "aaa111", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var s *PRState
			if !tc.nilState {
				checksHead := ""
				if len(tc.checks) > 0 || tc.roborev {
					checksHead = tc.failedSHA
				}
				s = recoveryState(7, tc.failedSHA, checksHead, tc.checks, tc.roborev)
				if tc.terminal != TerminalNone {
					s.MarkTerminal(tc.terminal)
				}
			}
			ev := PREvent{Event: "check_success", Repo: "azylman/aerial", PRNumber: 7, HeadSHA: tc.querySHA, CheckName: tc.checkName}
			got, err := ResolveCIRecovery(s, ev)
			if tc.wantErr {
				require.Error(t, err, "ResolveCIRecovery err")
			} else {
				require.NoError(t, err, "ResolveCIRecovery err")
			}
			if !tc.wantErr {
				require.Equal(t, tc.want, got.CIFailed, "CIFailed")
				require.Equal(t, tc.wantDisposition, got.Disposition, "Disposition")
			}
		})
	}
}

// TestHandleCIRecoveredNeedsNoGitHub pins that the CI-recovery verdict
// stays a pure read: it never stale-drops on a head mismatch and never
// consults GitHub, even when a client is wired. Head recovery lives in the
// check_failed and check_passed handlers; the verdict only reads the
// Restate-owned failure slots.
func TestHandleCIRecoveredNeedsNoGitHub(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		failedSHA  string
		evHead     string
		wantFailed bool
		wantSet    bool
	}{
		{name: "fires for the recorded head without fetching", failedSHA: "aaa111", evHead: "aaa111", wantFailed: true, wantSet: true},
		{name: "unknown head records nothing without fetching", failedSHA: "aaa111", evHead: "bbb222"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := recoveryState(7, tc.failedSHA, "", nil, false)
			mc, rec := newStateMock(t, st)
			stubRun(mc, false)
			gh := &fakeGitHub{fetches: map[int]fetchResult{7: {err: &GitHubError{Status: 500, Message: "must not fetch"}}}}
			pub := &fakeFactPublisher{}
			svc := NewPRObjectService().WithGitHub(gh).WithFactPublisher(pub)
			got, err := svc.HandleCIRecovered(restate.WithMockContext(mc), PREvent{Event: "check_success", Repo: "azylman/aerial", PRNumber: 7, HeadSHA: tc.evHead})
			require.NoError(t, err)
			require.Equal(t, tc.wantFailed, got.CIFailed)
			require.Equal(t, tc.wantSet, rec.setCalled)
			require.Empty(t, gh.Calls())
		})
	}
}
