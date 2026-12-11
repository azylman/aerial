package prstate

// Deploy-dispatch decision tests: the Restate PRObject decides whether
// synapse publishes deploy_success, and the publish-recorded ack marks the
// dispatch complete. The decision never records state, so a publish failure
// leaves the next invocation returning should_publish again (at-least-once);
// only the ack records the generation-scoped dispatch key.

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
)

func decisionState(pr int, head string, gen uint64, terminal TerminalState, recordDispatch, newGeneration bool, evHead, evJob string) *PRState {
	s := NewPRState("azylman/aerial", pr)
	s.HeadSHA = head
	s.GateGeneration = gen
	if terminal != TerminalNone {
		s.MarkTerminal(terminal)
	}
	if recordDispatch {
		s.MarkEffectDispatched(s.EffectKeyFor(prwire.EffectDeployDispatch, evHead, evJob, ""))
	}
	if newGeneration {
		s.RecordKustomizationRequests()
	}
	return s
}

func TestResolveDeployDispatchDecision(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name              string
		nilState          bool
		stateHead         string
		stateGen          uint64
		terminal          TerminalState
		recordDispatch    bool
		newGeneration     bool
		dispatchJob       string
		evHead            string
		evMerge           string
		evJob             string
		wantDisposition   EventDisposition
		wantShouldPublish bool
		wantDeduped       bool
		wantErr           bool
		wantKeyRecorded   bool
	}{
		{name: "fresh dispatch publishes once", stateHead: "aaa111", stateGen: 2, evHead: "aaa111", evMerge: "mmm999", evJob: "flux-a", wantDisposition: DispositionApply, wantShouldPublish: true, wantKeyRecorded: false},
		{name: "redelivery for the same generation head and job dedupes", stateHead: "aaa111", stateGen: 2, recordDispatch: true, evHead: "aaa111", evMerge: "mmm999", evJob: "flux-a", wantDisposition: DispositionApply, wantDeduped: true, wantKeyRecorded: true},
		{name: "new generation publishes again", stateHead: "aaa111", stateGen: 2, recordDispatch: true, newGeneration: true, evHead: "aaa111", evMerge: "mmm999", evJob: "flux-a", wantDisposition: DispositionApply, wantShouldPublish: true, wantKeyRecorded: false},
		{name: "another job in the same generation publishes", stateHead: "aaa111", stateGen: 2, recordDispatch: true, dispatchJob: "flux-b", evHead: "aaa111", evMerge: "mmm999", evJob: "flux-a", wantDisposition: DispositionApply, wantShouldPublish: true, wantKeyRecorded: false},
		{name: "commit-only dispatch publishes", stateGen: 2, evMerge: "mmm999", evJob: "brain", wantDisposition: DispositionApply, wantShouldPublish: true, wantKeyRecorded: false},
		{name: "stale head drops without publish", stateHead: "aaa111", stateGen: 2, evHead: "zzz999", evMerge: "mmm999", evJob: "flux-a", wantDisposition: DispositionDropStale},
		{name: "merged terminal publishes post-merge deploy", stateHead: "aaa111", stateGen: 2, terminal: TerminalMerged, evHead: "aaa111", evMerge: "mmm999", evJob: "flux-a", wantDisposition: DispositionApply, wantShouldPublish: true, wantKeyRecorded: false},
		{name: "closed terminal absorbs deploy", stateHead: "aaa111", stateGen: 2, terminal: TerminalClosed, evHead: "aaa111", evMerge: "mmm999", evJob: "flux-a", wantDisposition: DispositionAbsorbTerminal},
		{name: "nil state drops with error", nilState: true, evHead: "aaa111", evMerge: "mmm999", evJob: "flux-a", wantDisposition: DispositionDropStale, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var s *PRState
			if !tc.nilState {
				dispatchJob := tc.evJob
				if tc.dispatchJob != "" {
					dispatchJob = tc.dispatchJob
				}
				s = decisionState(7, tc.stateHead, tc.stateGen, tc.terminal, tc.recordDispatch, tc.newGeneration, tc.evHead, dispatchJob)
			}
			ev := PREvent{Event: "deploy_success", Repo: "azylman/aerial", PRNumber: 7, HeadSHA: tc.evHead, MergeSHA: tc.evMerge, JobName: tc.evJob, GateGeneration: tc.stateGen}
			got, err := ResolveDeployDispatchDecision(s, ev)
			if tc.wantErr {
				require.Error(t, err, "ResolveDeployDispatchDecision err")
			} else {
				require.NoError(t, err, "ResolveDeployDispatchDecision err")
			}
			require.Equal(t, tc.wantDisposition, got.Disposition, "Disposition")
			require.Equal(t, tc.wantShouldPublish, got.ShouldPublish, "ShouldPublish")
			require.Equal(t, tc.wantDeduped, got.Deduped, "Deduped")
			if !tc.nilState {
				require.Equal(t, tc.wantKeyRecorded, s.WasEffectDispatched(s.EffectKeyFor(prwire.EffectDeployDispatch, tc.evHead, tc.evJob, "")), "dispatch key recorded")
			}
		})
	}
}

func TestRecordDeployPublished(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		nilState        bool
		stateHead       string
		stateGen        uint64
		terminal        TerminalState
		recordDispatch  bool
		evHead          string
		evMerge         string
		evJob           string
		wantDisposition EventDisposition
		wantRecorded    bool
		wantDeduped     bool
		wantErr         bool
		wantHead        string
	}{
		{name: "fresh publish records the dispatch key", stateHead: "aaa111", stateGen: 2, evHead: "aaa111", evMerge: "mmm999", evJob: "flux-a", wantDisposition: DispositionApply, wantRecorded: true, wantHead: "aaa111"},
		{name: "recorded publish acks idempotent", stateHead: "aaa111", stateGen: 2, recordDispatch: true, evHead: "aaa111", evMerge: "mmm999", evJob: "flux-a", wantDisposition: DispositionApply, wantRecorded: true, wantDeduped: true, wantHead: "aaa111"},
		{name: "empty job records the dispatch key", stateHead: "aaa111", stateGen: 2, evHead: "aaa111", evMerge: "mmm999", wantDisposition: DispositionApply, wantRecorded: true, wantHead: "aaa111"},
		{name: "stale head drops without recording", stateHead: "aaa111", stateGen: 2, evHead: "zzz999", evMerge: "mmm999", evJob: "flux-a", wantDisposition: DispositionDropStale, wantHead: "aaa111"},
		{name: "merged terminal records post-merge publish", stateHead: "aaa111", stateGen: 2, terminal: TerminalMerged, evHead: "aaa111", evMerge: "mmm999", evJob: "flux-a", wantDisposition: DispositionApply, wantRecorded: true, wantHead: "aaa111"},
		{name: "closed terminal absorbs without recording", stateHead: "aaa111", stateGen: 2, terminal: TerminalClosed, evHead: "aaa111", evMerge: "mmm999", evJob: "flux-a", wantDisposition: DispositionAbsorbTerminal, wantHead: "aaa111"},
		{name: "nil state drops with error", nilState: true, evHead: "aaa111", evMerge: "mmm999", evJob: "flux-a", wantDisposition: DispositionDropStale, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var s *PRState
			if !tc.nilState {
				s = decisionState(7, tc.stateHead, tc.stateGen, tc.terminal, tc.recordDispatch, false, tc.evHead, tc.evJob)
			}
			ev := PREvent{Event: "deploy_success", Repo: "azylman/aerial", PRNumber: 7, HeadSHA: tc.evHead, MergeSHA: tc.evMerge, JobName: tc.evJob, GateGeneration: tc.stateGen}
			got, err := RecordDeployPublished(s, ev)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err, "RecordDeployPublished err")
				assertDeployPublished(t, got, tc.wantDisposition, tc.wantRecorded, tc.wantDeduped)
				if !tc.nilState {
					assertDeployPublishedState(t, s, tc.evHead, tc.evJob, tc.wantRecorded, tc.wantHead)
				}
			}
		})
	}
}

// assertDeployPublished checks the publish-recorded outcome fields.
func assertDeployPublished(t *testing.T, got DeployPublishedOutcome, wantDisposition EventDisposition, wantRecorded, wantDeduped bool) {
	t.Helper()
	require.Equal(t, wantDisposition, got.Disposition, "Disposition")
	require.Equal(t, wantRecorded, got.Recorded, "Recorded")
	require.Equal(t, wantDeduped, got.Deduped, "Deduped")
}

// assertDeployPublishedState checks the persisted dispatch key and the
// synced head SHA after a publish-recorded ack.
func assertDeployPublishedState(t *testing.T, s *PRState, evHead, evJob string, wantKeyRecorded bool, wantHead string) {
	t.Helper()
	key := s.EffectKeyFor(prwire.EffectDeployDispatch, evHead, evJob, "")
	require.Equal(t, wantKeyRecorded, s.WasEffectDispatched(key), "dispatch key recorded")
	require.Equal(t, wantHead, s.HeadSHA, "HeadSHA")
}

func TestResolveDeployDispatchDecision_Sweep(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                      string
		terminal                  TerminalState
		status                    string
		recordDispatch            bool
		sweep                     bool
		evMerge                   string
		evJob                     string
		releaseWorkflows          []string
		completedReleaseWorkflows []string
		wantDisposition           EventDisposition
		wantShouldPublish         bool
		wantDeduped               bool
	}{
		{
			name:              "non-sweep waits on remaining kustomizations",
			terminal:          TerminalMerged,
			status:            RegistryStatusDeploying,
			sweep:             false,
			evMerge:           "m1",
			wantDisposition:   DispositionApply,
			wantShouldPublish: false,
		},
		{
			name:              "sweep bypasses partial kustomization wait",
			terminal:          TerminalMerged,
			status:            RegistryStatusDeploying,
			sweep:             true,
			evMerge:           "m1",
			wantDisposition:   DispositionApply,
			wantShouldPublish: true,
		},
		{
			name:              "sweep holds while release workflow is incomplete",
			terminal:          TerminalMerged,
			status:            RegistryStatusDeploying,
			sweep:             true,
			evMerge:           "m1",
			releaseWorkflows:  []string{"local-vm-image"},
			wantDisposition:   DispositionApply,
			wantShouldPublish: false,
		},
		{
			name:                      "sweep publishes once release workflows are complete",
			terminal:                  TerminalMerged,
			status:                    RegistryStatusDeploying,
			sweep:                     true,
			evMerge:                   "m1",
			releaseWorkflows:          []string{"local-vm-image"},
			completedReleaseWorkflows: []string{"local-vm-image"},
			wantDisposition:           DispositionApply,
			wantShouldPublish:         true,
		},
		{
			name:              "sweep publishes when job name completes final release workflow",
			terminal:          TerminalMerged,
			status:            RegistryStatusDeploying,
			sweep:             true,
			evMerge:           "m1",
			evJob:             "local-vm-image",
			releaseWorkflows:  []string{"local-vm-image"},
			wantDisposition:   DispositionApply,
			wantShouldPublish: true,
		},
		{
			name:            "sweep still enforces deploy dispatch dedup",
			terminal:        TerminalMerged,
			status:          RegistryStatusDeploying,
			recordDispatch:  true,
			sweep:           true,
			evMerge:         "m1",
			wantDisposition: DispositionApply,
			wantDeduped:     true,
		},
		{
			name:            "sweep still absorbs closed-unmerged pr",
			terminal:        TerminalClosed,
			status:          RegistryStatusClosed,
			sweep:           true,
			evMerge:         "m1",
			wantDisposition: DispositionAbsorbTerminal,
		},
		{
			name:            "sweep still drops stale merge sha",
			terminal:        TerminalMerged,
			status:          RegistryStatusDeploying,
			sweep:           true,
			evMerge:         "m9",
			wantDisposition: DispositionDropStale,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := NewPRState("azylman/aerial", 7)
			s.HeadSHA = "h1"
			s.MergeSHA = "m1"
			s.Status = tc.status
			s.MarkTerminal(tc.terminal)
			s.KustomizationRequests = map[string]KustomizationRequest{
				"core": {Namespace: "flux-system", RequestedAt: "t1"},
				"apps": {Namespace: "flux-system", RequestedAt: "t1"},
			}
			s.ReleaseWorkflows = tc.releaseWorkflows
			s.CompletedReleaseWorkflows = tc.completedReleaseWorkflows
			jobName := tc.evJob
			if jobName == "" {
				jobName = "core"
			}
			if tc.recordDispatch {
				s.MarkEffectDispatched(s.EffectKeyFor(prwire.EffectDeployDispatch, "", jobName, ""))
			}
			ev := PREvent{Event: "deploy_success", Repo: "azylman/aerial", PRNumber: 7, MergeSHA: tc.evMerge, JobName: jobName, Sweep: tc.sweep}
			got, err := ResolveDeployDispatchDecision(s, ev)
			require.NoError(t, err, "ResolveDeployDispatchDecision err")
			require.Equal(t, tc.wantDisposition, got.Disposition, "Disposition")
			require.Equal(t, tc.wantShouldPublish, got.ShouldPublish, "ShouldPublish")
			require.Equal(t, tc.wantDeduped, got.Deduped, "Deduped")
		})
	}
}
