package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/x/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

var (
	errRunnerCancel    = restate.ToTerminalError(errors.New("cancelled"), restate.WithErrorCode(CodeRestateCancelled))
	errRunnerConflict  = restate.ToTerminalError(errors.New("stale turn"), restate.WithErrorCode(CodeQueueConflict))
	errRunnerTerminal  = restate.ToTerminalError(errors.New("integrity violation"), restate.WithErrorCode(500))
	errRunnerRecovered = restate.ToTerminalError(errors.New("panic: nil map"), restate.WithErrorCode(500))
	errRunnerRetryable = errors.New("connection reset")
)

// fakeAttempt is one scripted run-<n> result; panics makes the attempt panic (a panicking classifier).
type fakeAttempt struct {
	res    AttemptResult
	err    error
	panics bool
}

type recordedChecklistFinalize struct {
	threadID string
	snap     *ChecklistSnapshot
}

// fakeTurnSteps is a declarative turnSteps: errs pops one error per call of a method, panics
// makes a method panic, attempts scripts the run steps in order.
type fakeTurnSteps struct {
	mu       sync.Mutex
	started  StartedTurn
	prep     TurnPrep
	attempts []fakeAttempt
	errs     map[string][]error
	panics   map[string]bool
	max      int

	calls               []string
	inputs              []AttemptInput
	prompts             []string
	attemptN            int
	lastStartedTurnID   string
	finalizedChecklists []recordedChecklistFinalize
	deliverReqs         []DeliverRequest
}

func (f *fakeTurnSteps) call(method, detail string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, strings.TrimSpace(method+" "+detail))
	if f.panics[method] {
		panic("boom in " + method)
	}
	if q := f.errs[method]; len(q) > 0 {
		f.errs[method] = q[1:]
		return q[0]
	}
	return nil
}

func (f *fakeTurnSteps) attempt(in AttemptInput) (AttemptResult, error) {
	resume := ""
	if in.Resume {
		resume = " resume"
	}
	if err := f.call("attempt", fmt.Sprintf("ord=%d run=%d%s", in.Ordinal, in.RunIndex, resume)); err != nil {
		return AttemptResult{}, err
	}
	f.mu.Lock()
	f.inputs = append(f.inputs, in)
	f.prompts = append(f.prompts, in.Prep.Prompt)
	if f.attemptN >= len(f.attempts) {
		f.mu.Unlock()
		return AttemptResult{}, errors.New("unscripted attempt")
	}
	a := f.attempts[f.attemptN]
	f.attemptN++
	f.mu.Unlock()
	if a.panics {
		panic("classifier exploded")
	}
	return a.res, a.err
}

func (f *fakeTurnSteps) RecordBurstStarted(_ context.Context, _ string, _ []string, turnID ...string) (StartedTurn, error) {
	f.mu.Lock()
	if len(turnID) > 0 {
		f.lastStartedTurnID = turnID[0]
	}
	f.mu.Unlock()
	return f.started, f.call("started", "")
}

func (f *fakeTurnSteps) PrepareBurstTurn(context.Context, string, string, []string) (TurnPrep, error) {
	return f.prep, f.call("prep", "")
}

func (f *fakeTurnSteps) RunBurstAttempt(_ context.Context, in AttemptInput) (AttemptResult, error) {
	return f.attempt(in)
}

func (f *fakeTurnSteps) DeliverBurstResponse(_ context.Context, req DeliverRequest) error {
	f.mu.Lock()
	f.deliverReqs = append(f.deliverReqs, req)
	f.mu.Unlock()
	return f.call("deliver", req.ResponseText)
}

func (f *fakeTurnSteps) RecordBurstOutcome(_ context.Context, _ []string, s AttemptSummary) error {
	return f.call("outcome", string(s.Outcome)+" "+s.Reason)
}

func (f *fakeTurnSteps) RunBurstPostTurnHook(_ context.Context, _ string, _ []string, _ bool, o TurnOutcome, _ map[string]string) error {
	return f.call("hook", string(o))
}

func (f *fakeTurnSteps) RefreshBurstThreadSummary(context.Context, string, []string, TurnOutcome) error {
	return f.call("summary", "")
}

func (f *fakeTurnSteps) StopBurstTurn(_ context.Context, _ string, ids []string) error {
	return f.call("stop", strings.Join(ids, ","))
}

func (f *fakeTurnSteps) FailBurstTurn(_ context.Context, _ string, ids []string, reason string, _ ...map[string]string) error {
	return f.call("fail", strings.Join(ids, ",")+" "+reason)
}

func (f *fakeTurnSteps) RecordDispatchStarted(_ context.Context, _, _ string, turnID ...string) (StartedTurn, error) {
	f.mu.Lock()
	if len(turnID) > 0 {
		f.lastStartedTurnID = turnID[0]
	}
	f.mu.Unlock()
	return f.started, f.call("started", "")
}

func (f *fakeTurnSteps) PrepareDispatchTurn(context.Context, string, string, string) (TurnPrep, error) {
	return f.prep, f.call("prep", "")
}

func (f *fakeTurnSteps) RunDispatchAttempt(_ context.Context, in AttemptInput) (AttemptResult, error) {
	return f.attempt(in)
}

func (f *fakeTurnSteps) RecordDispatchOutcome(_ context.Context, _ []string, s AttemptSummary) error {
	return f.call("outcome", string(s.Outcome)+" "+s.Reason)
}

func (f *fakeTurnSteps) PublishDispatchOutcome(_ context.Context, id string, o TurnOutcome) error {
	return f.call("publish", id+" "+string(o))
}

func (f *fakeTurnSteps) StopDispatchTurn(_ context.Context, _ string, ids []string) error {
	return f.call("stop", strings.Join(ids, ","))
}

func (f *fakeTurnSteps) FailDispatchTurn(_ context.Context, _ string, ids []string, reason string) error {
	return f.call("fail", strings.Join(ids, ",")+" "+reason)
}

func (f *fakeTurnSteps) FinalizeChecklistError(threadID, _ string, snap *ChecklistSnapshot) {
	if snap == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.finalizedChecklists = append(f.finalizedChecklists, recordedChecklistFinalize{
		threadID: threadID,
		snap:     snap,
	})
}

func (f *fakeTurnSteps) maxAttempts() int {
	if f.max > 0 {
		return f.max
	}
	return 3
}

func (f *fakeTurnSteps) callLog() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// runnerJournal is the mock Restate context of one TurnRunner invocation. It records every
// Restate command; a step named in cancelSteps (or the run future of an index in cancelRuns, or
// a Sleep when cancelSleep) observes a Restate cancel (409). Retryable step errors re-run the
// step, as Restate's default retry policy would. A cancelled run future's closure is finished
// after stop-turn (the agent killed by TurnRegistry.Stop returns its 412 late) and its result
// is dropped.
type runnerJournal struct {
	t           *testing.T
	mu          sync.Mutex
	commands    []string
	cancelSteps map[string]bool
	cancelRuns  map[int]bool
	cancelSleep bool
	runAsyncN   int
	orphans     []func(restate.RunContext) (any, error)
}

func (j *runnerJournal) record(cmd string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.commands = append(j.commands, cmd)
}

func (j *runnerJournal) log() []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return append([]string(nil), j.commands...)
}

// execute runs a step closure to its final result, retrying retryable errors.
func (j *runnerJournal) execute(name string, fn func(restate.RunContext) (any, error), output any) restate.TerminalError {
	for range 5 {
		res, err := fn(mockRunContext{Context: context.Background()})
		if err == nil {
			if output != nil && res != nil {
				setJournalValue(output, res)
			}
			return nil
		}
		if restate.IsTerminalError(err) {
			return restate.AsTerminalError(err)
		}
		j.record("retry " + name)
	}
	require.FailNow(j.t, fmt.Sprintf("step %s kept failing retryably", name))
	return nil
}

func setJournalValue(output, res any) {
	b, err := json.Marshal(res)
	if err != nil {
		panic(err)
	}
	if err := json.Unmarshal(b, output); err != nil {
		panic(err)
	}
}

func (j *runnerJournal) context(t *testing.T) restate.Context {
	t.Helper()
	mc := mocks.NewMockContext(t)
	mc.EXPECT().Value(mock.Anything).Return(nil).Maybe()
	mc.EXPECT().Request().Return(&restate.Request{ID: "inv-turn-1"}).Maybe()
	mc.EXPECT().Run(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(fn func(restate.RunContext) (any, error), output any, opts ...restate.RunOption) restate.TerminalError {
		name := runStepName(opts)
		j.record("run " + name)
		if j.cancelSteps[name] {
			return errRunnerCancel
		}
		err := j.execute(name, fn, output)
		if name == StepStopTurn {
			j.finishOrphans()
		}
		return err
	}).Maybe()
	// The handler awaits every run future right after creating it, so one shared future serves
	// the latest RunAsync call.
	var current func(restate.RunContext) (any, error)
	var currentName string
	var currentCancelled bool
	fut := mocks.NewMockRunAsyncFuture(t)
	fut.EXPECT().Result(mock.Anything).RunAndReturn(func(output any) restate.TerminalError {
		j.mu.Lock()
		fn, name, cancelled := current, currentName, currentCancelled
		if cancelled {
			j.orphans = append(j.orphans, fn)
		}
		j.mu.Unlock()
		if cancelled {
			return errRunnerCancel
		}
		return j.execute(name, fn, output)
	}).Maybe()
	mc.EXPECT().RunAsync(mock.Anything, mock.Anything).Run(func(fn func(restate.RunContext) (any, error), opts ...restate.RunOption) {
		name := runStepName(opts)
		j.record("run " + name)
		j.mu.Lock()
		j.runAsyncN++
		current, currentName, currentCancelled = fn, name, j.cancelRuns[j.runAsyncN]
		j.mu.Unlock()
	}).Return(fut).Maybe()
	mc.EXPECT().Sleep(mock.Anything).RunAndReturn(func(d time.Duration, _ ...restate.SleepOption) restate.TerminalError {
		j.record("sleep " + d.String())
		if j.cancelSleep {
			return errRunnerCancel
		}
		return nil
	}).Maybe()
	var target string
	client := mocks.NewMockClient(t)
	client.EXPECT().Send(mock.Anything).RunAndReturn(func(input any, _ ...restate.SendOption) restate.Invocation {
		payload, err := json.Marshal(input)
		require.NoError(t, err)
		j.mu.Lock()
		to := target
		j.mu.Unlock()
		j.record(fmt.Sprintf("send %s %s", to, payload))
		return mocks.NewMockInvocation(t)
	}).Maybe()
	mc.EXPECT().Object(mock.Anything, mock.Anything, mock.Anything).Run(func(service, key, method string, _ ...restate.ClientOption) {
		j.mu.Lock()
		target = service + "/" + key + "/" + method
		j.mu.Unlock()
	}).Return(client).Maybe()
	return restate.WithMockContext(mc)
}

func (j *runnerJournal) finishOrphans() {
	j.mu.Lock()
	orphans := j.orphans
	j.orphans = nil
	j.mu.Unlock()
	for _, fn := range orphans {
		_, err := fn(mockRunContext{Context: context.Background()})
		j.record(fmt.Sprintf("late run result dropped (terminal=%v)", restate.IsTerminalError(err)))
	}
}

func doneSend(service, key string, outcome TurnOutcome, delayMs int64, handledIDs ...string) string {
	if len(handledIDs) == 0 {
		if strings.HasPrefix(service, "DispatchSession") {
			handledIDs = []string{"d1"}
		} else {
			handledIDs = []string{"m1", "m2"}
		}
	}
	return fmt.Sprintf(`send %s/%s/OnTurnDone {"turn_id":"turn-1","outcome":"%s","reschedule_delay_ms":%d,"handled_ids":["%s"]}`, service, key, outcome, delayMs, strings.Join(handledIDs, `","`))
}

func runPrep() TurnPrep { return TurnPrep{Decision: TurnDecisionRun, Prompt: "p"} }

func claimed(baseRetry int, ids ...string) StartedTurn {
	return StartedTurn{IDs: ids, BaseRetry: baseRetry}
}

func attemptOf(kind string) fakeAttempt { return fakeAttempt{res: AttemptResult{Kind: kind}} }

func retryAfter(ms int64) fakeAttempt {
	return fakeAttempt{res: AttemptResult{Kind: AttemptKindRetry, BackoffMs: ms, Reason: "transient"}}
}

// turnRunnerBurstCase is one RunBurst row: the scripted steps and journal, and the expected
// Restate commands and step calls.
type turnRunnerBurstCase struct {
	name        string
	agent       string
	started     StartedTurn
	prep        TurnPrep
	attempts    []fakeAttempt
	errs        map[string][]error
	panics      map[string]bool
	cancelSteps map[string]bool
	cancelRuns  map[int]bool
	cancelSleep bool
	wantOutcome TurnOutcome
	wantErr     bool
	wantCmds    []string
	wantCalls   []string
}

const runnerTS = "ThreadSession"

var turnRunnerBurstCases = []turnRunnerBurstCase{
	{
		name: "HappyPathStepOrder", started: claimed(0, "m1", "m2"), prep: runPrep(), attempts: []fakeAttempt{attemptOf(AttemptKindSuccess)},
		wantOutcome: OutcomeCompleted,
		wantCmds:    []string{"run record-started", "run prep", "run run-1", "run record-outcome", "run post-turn-hook", "run refresh-thread-summary", doneSend(runnerTS, "thread-1", OutcomeCompleted, 0)},
		wantCalls:   []string{"started", "prep", "attempt ord=1 run=1", "outcome completed", "hook completed", "summary"},
	},
	{
		name: "EmptyClaimReportsEmpty", started: StartedTurn{},
		wantOutcome: OutcomeEmpty,
		wantCmds:    []string{"run record-started", doneSend(runnerTS, "thread-1", OutcomeEmpty, 0)},
		wantCalls:   []string{"started"},
	},
	{
		name: "PrepRescheduleCarriesDelay", started: claimed(0, "m1"), prep: TurnPrep{Decision: TurnDecisionReschedule, DelayMs: 5000},
		wantOutcome: OutcomeReschedule,
		wantCmds:    []string{"run record-started", "run prep", doneSend(runnerTS, "thread-1", OutcomeReschedule, 5000)},
		wantCalls:   []string{"started", "prep"},
	},
	{
		name: "PrepFinishedRunsNoAgent", started: claimed(0, "m1"), prep: TurnPrep{Decision: TurnDecisionFinished, Reason: "ignored"},
		wantOutcome: OutcomeCompleted,
		wantCmds:    []string{"run record-started", "run prep", doneSend(runnerTS, "thread-1", OutcomeCompleted, 0)},
		wantCalls:   []string{"started", "prep"},
	},
	{
		name: "RetrySleepsBackoffThenNextOrdinal", started: claimed(0, "m1"), prep: runPrep(), attempts: []fakeAttempt{retryAfter(2000), attemptOf(AttemptKindSuccess)},
		wantOutcome: OutcomeCompleted,
		wantCmds:    []string{"run record-started", "run prep", "run run-1", "sleep 2s", "run run-2", "run record-outcome", "run post-turn-hook", "run refresh-thread-summary", doneSend(runnerTS, "thread-1", OutcomeCompleted, 0)},
		wantCalls:   []string{"started", "prep", "attempt ord=1 run=1", "attempt ord=2 run=2", "outcome completed", "hook completed", "summary"},
	},
	{
		name: "OrdinalsStartAfterPersistedRetries", started: claimed(1, "m1"), prep: runPrep(), attempts: []fakeAttempt{attemptOf(AttemptKindSuccess)},
		wantOutcome: OutcomeCompleted,
		wantCmds:    []string{"run record-started", "run prep", "run run-1", "run record-outcome", "run post-turn-hook", "run refresh-thread-summary", doneSend(runnerTS, "thread-1", OutcomeCompleted, 0)},
		wantCalls:   []string{"started", "prep", "attempt ord=2 run=1", "outcome completed", "hook completed", "summary"},
	},
	{
		name: "ResumeKeepsOrdinal", started: claimed(0, "m1"), prep: runPrep(),
		attempts:    []fakeAttempt{{res: AttemptResult{Kind: AttemptKindResume, AutoResumes: 1}}, attemptOf(AttemptKindSuccess)},
		wantOutcome: OutcomeCompleted,
		wantCmds:    []string{"run record-started", "run prep", "run run-1", "run run-2", "run record-outcome", "run post-turn-hook", "run refresh-thread-summary", doneSend(runnerTS, "thread-1", OutcomeCompleted, 0)},
		wantCalls:   []string{"started", "prep", "attempt ord=1 run=1", "attempt ord=1 run=2 resume", "outcome completed", "hook completed", "summary"},
	},
	{
		name: "TimeoutEndsAfterOneOrdinal", started: claimed(0, "m1"), prep: runPrep(),
		attempts:    []fakeAttempt{{res: AttemptResult{Kind: AttemptKindTimeout, Reason: "timeout"}}},
		wantOutcome: OutcomeTimeout,
		wantCmds:    []string{"run record-started", "run prep", "run run-1", "run record-outcome", "run post-turn-hook", doneSend(runnerTS, "thread-1", OutcomeTimeout, 0)},
		wantCalls:   []string{"started", "prep", "attempt ord=1 run=1", "outcome timeout timeout", "hook timeout"},
	},
	{
		name: "CrashLoopIsRecordedFailure", started: claimed(0, "m1"), prep: runPrep(),
		attempts:    []fakeAttempt{{res: AttemptResult{Kind: AttemptKindTerminal, Reason: "crash loop"}}},
		wantOutcome: OutcomeFailed,
		wantCmds:    []string{"run record-started", "run prep", "run run-1", "run record-outcome", "run post-turn-hook", doneSend(runnerTS, "thread-1", OutcomeFailed, 0)},
		wantCalls:   []string{"started", "prep", "attempt ord=1 run=1", "outcome failed crash loop", "hook failed"},
	},
	{
		name: "RecordedRowsReportRecordedOutcome", started: claimed(0, "m1"), prep: runPrep(),
		attempts:    []fakeAttempt{{res: AttemptResult{Kind: AttemptKindRecorded, Reason: string(OutcomeCancelled)}}},
		wantOutcome: OutcomeCancelled,
		wantCmds:    []string{"run record-started", "run prep", "run run-1", "run record-outcome", "run post-turn-hook", doneSend(runnerTS, "thread-1", OutcomeCancelled, 0)},
		wantCalls:   []string{"started", "prep", "attempt ord=1 run=1", "outcome cancelled", "hook cancelled"},
	},
	{
		name: "RetryAtLastOrdinalNeverRunsPastMax", started: claimed(2, "m1"), prep: runPrep(), attempts: []fakeAttempt{retryAfter(1000)},
		wantOutcome: OutcomeFailed,
		wantCmds:    []string{"run record-started", "run prep", "run run-1", "run record-outcome", "run post-turn-hook", doneSend(runnerTS, "thread-1", OutcomeFailed, 0)},
		wantCalls:   []string{"started", "prep", "attempt ord=3 run=1", "outcome failed transient", "hook failed"},
	},
	{
		name: "RetryableStartRetriesUnderDefaultPolicy", started: claimed(0, "m1"), prep: TurnPrep{Decision: TurnDecisionFinished},
		errs:        map[string][]error{"started": {errRunnerRetryable}},
		wantOutcome: OutcomeCompleted,
		wantCmds:    []string{"run record-started", "retry record-started", "run prep", doneSend(runnerTS, "thread-1", OutcomeCompleted, 0)},
		wantCalls:   []string{"started", "started", "prep"},
	},
	{
		name: "M2CheckRetriesUntilRowsTerminal", started: claimed(0, "m1"), prep: runPrep(), attempts: []fakeAttempt{attemptOf(AttemptKindSuccess)},
		errs:        map[string][]error{"outcome": {errRunnerRetryable}},
		wantOutcome: OutcomeCompleted,
		wantCmds:    []string{"run record-started", "run prep", "run run-1", "run record-outcome", "retry record-outcome", "run post-turn-hook", "run refresh-thread-summary", doneSend(runnerTS, "thread-1", OutcomeCompleted, 0)},
		wantCalls:   []string{"started", "prep", "attempt ord=1 run=1", "outcome completed", "outcome completed", "hook completed", "summary"},
	},
	{
		name: "CancelAtPrepStopsTurn", started: claimed(0, "m1", "m2"), cancelSteps: map[string]bool{StepPrep: true},
		wantOutcome: OutcomeCancelled,
		wantCmds:    []string{"run record-started", "run prep", "run stop-turn", doneSend(runnerTS, "thread-1", OutcomeCancelled, 0)},
		wantCalls:   []string{"started", "stop m1,m2"},
	},
	{
		name: "CancelAtRunFutureIgnoresLate412", started: claimed(0, "m1"), prep: runPrep(), cancelRuns: map[int]bool{1: true},
		attempts:    []fakeAttempt{{err: attemptInterruptedError("turn-1")}},
		wantOutcome: OutcomeCancelled,
		wantCmds:    []string{"run record-started", "run prep", "run run-1", "run stop-turn", "late run result dropped (terminal=true)", doneSend(runnerTS, "thread-1", OutcomeCancelled, 0)},
		wantCalls:   []string{"started", "prep", "stop m1,m2", "attempt ord=1 run=1"},
	},
	{
		name: "CancelAtSleepStopsTurn", started: claimed(0, "m1"), prep: runPrep(), attempts: []fakeAttempt{retryAfter(1000)}, cancelSleep: true,
		wantOutcome: OutcomeCancelled,
		wantCmds:    []string{"run record-started", "run prep", "run run-1", "sleep 1s", "run stop-turn", doneSend(runnerTS, "thread-1", OutcomeCancelled, 0)},
		wantCalls:   []string{"started", "prep", "attempt ord=1 run=1", "stop m1,m2"},
	},
	{
		name: "CancelAtOutcomeStopsTurn", started: claimed(0, "m1"), prep: runPrep(), attempts: []fakeAttempt{attemptOf(AttemptKindSuccess)}, cancelSteps: map[string]bool{StepRecordOutcome: true},
		wantOutcome: OutcomeCancelled,
		wantCmds:    []string{"run record-started", "run prep", "run run-1", "run record-outcome", "run stop-turn", doneSend(runnerTS, "thread-1", OutcomeCancelled, 0)},
		wantCalls:   []string{"started", "prep", "attempt ord=1 run=1", "stop m1,m2"},
	},
	{
		name: "StopStepFailureStillReportsCancelled", started: claimed(0, "m1"), cancelSteps: map[string]bool{StepPrep: true},
		errs:        map[string][]error{"stop": {errRunnerTerminal}},
		wantOutcome: OutcomeCancelled, wantErr: true,
		wantCmds:  []string{"run record-started", "run prep", "run stop-turn", doneSend(runnerTS, "thread-1", OutcomeCancelled, 0)},
		wantCalls: []string{"started", "stop m1,m2"},
	},
	{
		name: "TerminalStoreErrorInStartFailsTurn", started: claimed(0, "m1"), errs: map[string][]error{"started": {errRunnerTerminal}},
		wantOutcome: OutcomeFailed,
		wantCmds:    []string{"run record-started", "run fail-turn", doneSend(runnerTS, "thread-1", OutcomeFailed, 0)},
		wantCalls:   []string{"started", "fail m1,m2 integrity violation"},
	},
	{
		name: "TerminalStoreErrorInRunFailsTurn", started: claimed(0, "m1"), prep: runPrep(), attempts: []fakeAttempt{{err: errRunnerTerminal}},
		wantOutcome: OutcomeFailed,
		wantCmds:    []string{"run record-started", "run prep", "run run-1", "run fail-turn", doneSend(runnerTS, "thread-1", OutcomeFailed, 0)},
		wantCalls:   []string{"started", "prep", "attempt ord=1 run=1", "fail m1,m2 integrity violation"},
	},
	{
		name: "TerminalStoreErrorInM2CheckFailsTurn", started: claimed(0, "m1"), prep: runPrep(), attempts: []fakeAttempt{attemptOf(AttemptKindSuccess)},
		errs:        map[string][]error{"outcome": {errRunnerTerminal}},
		wantOutcome: OutcomeFailed,
		wantCmds:    []string{"run record-started", "run prep", "run run-1", "run record-outcome", "run fail-turn", doneSend(runnerTS, "thread-1", OutcomeFailed, 0)},
		wantCalls:   []string{"started", "prep", "attempt ord=1 run=1", "outcome completed", "fail m1,m2 integrity violation"},
	},
	{
		name: "ConflictFromStepFailsNotCancels", started: claimed(0, "m1"), errs: map[string][]error{"prep": {errRunnerConflict}},
		wantOutcome: OutcomeFailed,
		wantCmds:    []string{"run record-started", "run prep", "run fail-turn", doneSend(runnerTS, "thread-1", OutcomeFailed, 0)},
		wantCalls:   []string{"started", "prep", "fail m1,m2 stale turn"},
	},
	{
		name: "RecoveredPanicFailsTurn", started: claimed(0, "m1"), prep: runPrep(), attempts: []fakeAttempt{{err: errRunnerRecovered}},
		wantOutcome: OutcomeFailed,
		wantCmds:    []string{"run record-started", "run prep", "run run-1", "run fail-turn", doneSend(runnerTS, "thread-1", OutcomeFailed, 0)},
		wantCalls:   []string{"started", "prep", "attempt ord=1 run=1", "fail m1,m2 panic: nil map"},
	},
	{
		name: "PanickingClassifierFailsOnce", started: claimed(0, "m1"), prep: runPrep(), attempts: []fakeAttempt{{panics: true}},
		wantOutcome: OutcomeFailed,
		wantCmds:    []string{"run record-started", "run prep", "run run-1", "run fail-turn", doneSend(runnerTS, "thread-1", OutcomeFailed, 0)},
		wantCalls:   []string{"started", "prep", "attempt ord=1 run=1", "fail m1,m2 turn runner panic: classifier exploded"},
	},
	{
		name: "PanickingBurstAssemblerFailsOnce", started: claimed(0, "m1"), panics: map[string]bool{"prep": true},
		wantOutcome: OutcomeFailed,
		wantCmds:    []string{"run record-started", "run prep", "run fail-turn", doneSend(runnerTS, "thread-1", OutcomeFailed, 0)},
		wantCalls:   []string{"started", "prep", "fail m1,m2 turn runner panic: boom in prep"},
	},
	{
		name: "UnknownAttemptKindFailsTurn", started: claimed(0, "m1"), prep: runPrep(), attempts: []fakeAttempt{attemptOf("bogus")},
		wantOutcome: OutcomeFailed,
		wantCmds:    []string{"run record-started", "run prep", "run run-1", "run fail-turn", doneSend(runnerTS, "thread-1", OutcomeFailed, 0)},
		wantCalls:   []string{"started", "prep", "attempt ord=1 run=1", `fail m1,m2 queue: unexpected attempt kind "bogus"`},
	},
	{
		name: "UnknownPrepDecisionFailsTurn", started: claimed(0, "m1"), prep: TurnPrep{Decision: "maybe"},
		wantOutcome: OutcomeFailed,
		wantCmds:    []string{"run record-started", "run prep", "run fail-turn", doneSend(runnerTS, "thread-1", OutcomeFailed, 0)},
		wantCalls:   []string{"started", "prep", `fail m1,m2 queue: unknown prep decision "maybe"`},
	},
	{
		name: "OnTurnDoneTargetsAgentCoordinator", agent: "agent-alpha", started: StartedTurn{},
		wantOutcome: OutcomeEmpty,
		wantCmds:    []string{"run record-started", doneSend("ThreadSession-agent-alpha", "thread-1", OutcomeEmpty, 0)},
		wantCalls:   []string{"started"},
	},
	{
		name: "DrainedIDsCarriedAcrossRetryAndReportedInOnTurnDone", started: claimed(0, "m1", "m2"), prep: runPrep(),
		attempts: []fakeAttempt{
			{res: AttemptResult{Kind: AttemptKindRetry, BackoffMs: 1000, Reason: "transient", DrainedIDs: []string{"m3"}, DrainedPrompts: []string{"steer m3"}}},
			attemptOf(AttemptKindSuccess),
		},
		wantOutcome: OutcomeCompleted,
		wantCmds:    []string{"run record-started", "run prep", "run run-1", "sleep 1s", "run run-2", "run record-outcome", "run post-turn-hook", "run refresh-thread-summary", doneSend(runnerTS, "thread-1", OutcomeCompleted, 0, "m1", "m2", "m3")},
		wantCalls:   []string{"started", "prep", "attempt ord=1 run=1", "attempt ord=2 run=2", "outcome completed", "hook completed", "summary"},
	},
}

func TestTurnRunnerRunBurst(t *testing.T) {
	t.Parallel()
	for _, tc := range turnRunnerBurstCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			steps := &fakeTurnSteps{started: tc.started, prep: tc.prep, attempts: tc.attempts, errs: maps.Clone(tc.errs), panics: tc.panics}
			j := &runnerJournal{t: t, cancelSteps: tc.cancelSteps, cancelRuns: tc.cancelRuns, cancelSleep: tc.cancelSleep}
			svc := NewTurnRunnerService(steps, tc.agent)
			res, err := svc.RunBurst(j.context(t), BurstTurnRequest{ThreadID: "thread-1", TurnID: "turn-1", MessageIDs: []string{"m1", "m2"}})
			assert.Equal(t, tc.wantErr, err != nil, "err = %v", err)
			assert.Equal(t, TurnRunResult{TurnID: "turn-1", Outcome: tc.wantOutcome}, res)
			assert.Equal(t, tc.wantCmds, j.log())
			assert.Equal(t, tc.wantCalls, steps.callLog())
			assert.Equal(t, "turn-1", steps.lastStartedTurnID)
			if tc.name == "DrainedIDsCarriedAcrossRetryAndReportedInOnTurnDone" {
				require.Len(t, steps.inputs, 2)
				assert.Equal(t, []string{"m1", "m2"}, steps.inputs[0].IDs)
				assert.Equal(t, []string{"m1", "m2", "m3"}, steps.inputs[1].IDs)
				require.Len(t, steps.prompts, 2)
				assert.Equal(t, "p", steps.prompts[0])
				assert.Equal(t, "p\n\nsteer m3", steps.prompts[1])
			}
		})
	}
}

func TestTurnRunnerRunDispatch(t *testing.T) {
	t.Parallel()
	const ds = "DispatchSession"
	tests := []struct {
		name        string
		agent       string
		started     StartedTurn
		prep        TurnPrep
		attempts    []fakeAttempt
		errs        map[string][]error
		cancelSteps map[string]bool
		wantOutcome TurnOutcome
		wantCmds    []string
		wantCalls   []string
	}{
		{
			name: "HappyPathPublishesCompleted", started: claimed(0, "d1"), prep: runPrep(), attempts: []fakeAttempt{attemptOf(AttemptKindSuccess)},
			wantOutcome: OutcomeCompleted,
			wantCmds:    []string{"run record-started", "run prep", "run run-1", "run record-outcome", "run publish-dispatch-outcome", doneSend(ds, "session-1", OutcomeCompleted, 0)},
			wantCalls:   []string{"started", "prep", "attempt ord=1 run=1", "outcome completed", "publish d1 completed"},
		},
		{
			name: "TimeoutPublishesTimeout", started: claimed(0, "d1"), prep: runPrep(), attempts: []fakeAttempt{{res: AttemptResult{Kind: AttemptKindTimeout, Reason: "timeout"}}},
			wantOutcome: OutcomeTimeout,
			wantCmds:    []string{"run record-started", "run prep", "run run-1", "run record-outcome", "run publish-dispatch-outcome", doneSend(ds, "session-1", OutcomeTimeout, 0)},
			wantCalls:   []string{"started", "prep", "attempt ord=1 run=1", "outcome timeout timeout", "publish d1 timeout"},
		},
		{
			name: "RecordedCancelPublishesNothing", started: claimed(0, "d1"), prep: runPrep(), attempts: []fakeAttempt{{res: AttemptResult{Kind: AttemptKindRecorded, Reason: string(OutcomeCancelled)}}},
			wantOutcome: OutcomeCancelled,
			wantCmds:    []string{"run record-started", "run prep", "run run-1", "run record-outcome", doneSend(ds, "session-1", OutcomeCancelled, 0)},
			wantCalls:   []string{"started", "prep", "attempt ord=1 run=1", "outcome cancelled"},
		},
		{
			name: "PrepFinishedPublishesNothing", started: claimed(0, "d1"), prep: TurnPrep{Decision: TurnDecisionFinished},
			wantOutcome: OutcomeCompleted,
			wantCmds:    []string{"run record-started", "run prep", doneSend(ds, "session-1", OutcomeCompleted, 0)},
			wantCalls:   []string{"started", "prep"},
		},
		{
			name: "CancelStopsWithoutPublishing", started: claimed(0, "d1"), cancelSteps: map[string]bool{StepPrep: true},
			wantOutcome: OutcomeCancelled,
			wantCmds:    []string{"run record-started", "run prep", "run stop-turn", doneSend(ds, "session-1", OutcomeCancelled, 0)},
			wantCalls:   []string{"started", "stop d1"},
		},
		{
			name: "TerminalErrorFailsTurn", started: claimed(0, "d1"), prep: runPrep(), attempts: []fakeAttempt{{err: errRunnerTerminal}},
			wantOutcome: OutcomeFailed,
			wantCmds:    []string{"run record-started", "run prep", "run run-1", "run fail-turn", doneSend(ds, "session-1", OutcomeFailed, 0)},
			wantCalls:   []string{"started", "prep", "attempt ord=1 run=1", "fail d1 integrity violation"},
		},
		{
			name: "AgentScopedCoordinator", agent: "agent-beta", started: StartedTurn{},
			wantOutcome: OutcomeEmpty,
			wantCmds:    []string{"run record-started", doneSend("DispatchSession-agent-beta", "session-1", OutcomeEmpty, 0)},
			wantCalls:   []string{"started"},
		},
		{
			name: "DrainedDispatchesPublishAllOutcomes", started: claimed(0, "d1"), prep: runPrep(),
			attempts:    []fakeAttempt{{res: AttemptResult{Kind: AttemptKindSuccess, DrainedIDs: []string{"d2"}}}},
			wantOutcome: OutcomeCompleted,
			wantCmds:    []string{"run record-started", "run prep", "run run-1", "run record-outcome", "run publish-dispatch-outcome", doneSend(ds, "session-1", OutcomeCompleted, 0, "d1", "d2")},
			wantCalls:   []string{"started", "prep", "attempt ord=1 run=1", "outcome completed", "publish d1 completed", "publish d2 completed"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			steps := &fakeTurnSteps{started: tc.started, prep: tc.prep, attempts: tc.attempts, errs: maps.Clone(tc.errs)}
			j := &runnerJournal{t: t, cancelSteps: tc.cancelSteps}
			svc := NewTurnRunnerService(steps, tc.agent)
			res, err := svc.RunDispatch(j.context(t), DispatchTurnRequest{SessionKey: "session-1", TurnID: "turn-1", DispatchID: "d1"})
			require.NoError(t, err)
			assert.Equal(t, TurnRunResult{TurnID: "turn-1", Outcome: tc.wantOutcome}, res)
			assert.Equal(t, tc.wantCmds, j.log())
			assert.Equal(t, tc.wantCalls, steps.callLog())
			assert.Equal(t, "turn-1", steps.lastStartedTurnID)
		})
	}
}

func TestReflectTurnRunner(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		agent    string
		wantName string
	}{
		{name: "PrimaryAgent", agent: "", wantName: "TurnRunner"},
		{name: "SiblingAgent", agent: "agent-alpha", wantName: "TurnRunner-agent-alpha"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			def := ReflectTurnRunner(NewTurnRunnerService(&fakeTurnSteps{}, tc.agent))
			assert.Equal(t, tc.wantName, def.Name())
			handlers := make([]string, 0, len(def.Handlers()))
			for name := range def.Handlers() {
				handlers = append(handlers, name)
			}
			sort.Strings(handlers)
			assert.Equal(t, []string{HandlerRunBurst, HandlerRunDispatch}, handlers)
			opts := def.GetOptions()
			require.NotNil(t, opts.InactivityTimeout)
			require.NotNil(t, opts.AbortTimeout)
			assert.Equal(t, 255*time.Minute, *opts.InactivityTimeout)
			assert.Equal(t, 255*time.Minute, *opts.AbortTimeout)
			require.NotNil(t, opts.InvocationRetryPolicy)
			assert.Nil(t, opts.InvocationRetryPolicy.InitialInterval)
			assert.Nil(t, opts.InvocationRetryPolicy.ExponentiationFactor)
			assert.Nil(t, opts.InvocationRetryPolicy.MaxInterval)
			assert.Nil(t, opts.InvocationRetryPolicy.MaxAttempts)
			require.NotNil(t, opts.InvocationRetryPolicy.OnMaxAttempts)
			assert.Equal(t, "KILL", string(*opts.InvocationRetryPolicy.OnMaxAttempts))
		})
	}
}

// runStepName reads the restate.WithName option of a Run call.
func runStepName(opts []restate.RunOption) string {
	for _, opt := range opts {
		m := reflect.ValueOf(opt).MethodByName("BeforeRun")
		arg := reflect.New(m.Type().In(0).Elem())
		m.Call([]reflect.Value{arg})
		if name := arg.Elem().FieldByName("Name").String(); name != "" {
			return name
		}
	}
	return ""
}

func TestTurnRunner_RunAttempts_PropagatesDrainedPrompts(t *testing.T) {
	t.Parallel()
	steps := &fakeTurnSteps{
		started: claimed(0, "m1"),
		prep:    TurnPrep{Decision: TurnDecisionRun, Prompt: "initial prompt"},
		attempts: []fakeAttempt{
			{res: AttemptResult{Kind: AttemptKindRetry, BackoffMs: 0, Reason: "transient", DrainedIDs: []string{"m2"}, DrainedPrompts: []string{"steered extra prompt"}}},
			{res: AttemptResult{Kind: AttemptKindSuccess}},
		},
	}
	j := &runnerJournal{t: t}
	svc := NewTurnRunnerService(steps, "")
	res, err := svc.RunBurst(j.context(t), BurstTurnRequest{ThreadID: "thread-1", TurnID: "turn-1", MessageIDs: []string{"m1"}})
	require.NoError(t, err)
	assert.Equal(t, OutcomeCompleted, res.Outcome)
	require.Len(t, steps.prompts, 2)
	assert.Equal(t, "initial prompt", steps.prompts[0])
	assert.Equal(t, "initial prompt\n\nsteered extra prompt", steps.prompts[1])
	require.Len(t, steps.inputs, 2)
	assert.Equal(t, []string{"m1", "m2"}, steps.inputs[1].IDs)
}

func TestTurnRunner_RunAttempts_TwoDrainsFollowedByRetry(t *testing.T) {
	t.Parallel()
	steps := &fakeTurnSteps{
		started: claimed(0, "m1"),
		prep:    TurnPrep{Decision: TurnDecisionRun, Prompt: "initial prompt"},
		attempts: []fakeAttempt{
			{res: AttemptResult{Kind: AttemptKindRetry, BackoffMs: 0, Reason: "transient", DrainedIDs: []string{"m2"}, DrainedPrompts: []string{"steered msg A"}}},
			{res: AttemptResult{Kind: AttemptKindRetry, BackoffMs: 0, Reason: "transient", DrainedIDs: []string{"m2", "m3"}, DrainedPrompts: []string{"steered msg A", "steered msg B"}}},
			{res: AttemptResult{Kind: AttemptKindSuccess}},
		},
	}
	j := &runnerJournal{t: t}
	svc := NewTurnRunnerService(steps, "")
	res, err := svc.RunBurst(j.context(t), BurstTurnRequest{ThreadID: "thread-1", TurnID: "turn-1", MessageIDs: []string{"m1"}})
	require.NoError(t, err)
	assert.Equal(t, OutcomeCompleted, res.Outcome)

	require.Len(t, steps.prompts, 3)
	assert.Equal(t, "initial prompt", steps.prompts[0])
	assert.Equal(t, "initial prompt\n\nsteered msg A", steps.prompts[1])
	assert.Equal(t, "initial prompt\n\nsteered msg A\n\nsteered msg B", steps.prompts[2])

	require.Len(t, steps.inputs, 3)
	assert.Equal(t, []string{"m1"}, steps.inputs[0].IDs)
	assert.Equal(t, []string{"m1", "m2"}, steps.inputs[1].IDs)
	assert.Equal(t, []string{"m1", "m2", "m3"}, steps.inputs[2].IDs)
}

func TestTurnRunner_CarriedChecklist_CancelDuringBackoffFinalizesCard(t *testing.T) {
	t.Parallel()
	snap := &ChecklistSnapshot{
		MessageID: "msg-carried-backoff",
		Items: []ChecklistItem{
			{Subject: "Step 1", Status: ChecklistStatusInProgress},
			{Subject: "Step 2", Status: ChecklistStatusPending},
		},
	}
	steps := &fakeTurnSteps{
		started: claimed(0, "m1"),
		prep:    runPrep(),
		attempts: []fakeAttempt{
			{res: AttemptResult{Kind: AttemptKindRetry, BackoffMs: 1000, Reason: "transient", Checklist: snap}},
		},
	}
	j := &runnerJournal{t: t, cancelSleep: true}
	svc := NewTurnRunnerService(steps, "")
	res, err := svc.RunBurst(j.context(t), BurstTurnRequest{ThreadID: "thread-1", TurnID: "turn-1", MessageIDs: []string{"m1"}})
	require.NoError(t, err)
	assert.Equal(t, OutcomeCancelled, res.Outcome)
	require.Len(t, steps.finalizedChecklists, 1)
	assert.Equal(t, "thread-1", steps.finalizedChecklists[0].threadID)
	assert.Equal(t, snap, steps.finalizedChecklists[0].snap)
}

func TestTurnRunner_CarriedChecklist_LaterAttemptTerminalDoesNotOverwrite(t *testing.T) {
	t.Parallel()
	snap := &ChecklistSnapshot{
		MessageID: "msg-carried-later",
		Items: []ChecklistItem{
			{Subject: "Step 1", Status: ChecklistStatusInProgress},
			{Subject: "Step 2", Status: ChecklistStatusPending},
		},
	}
	tests := []struct {
		name        string
		attempts    []fakeAttempt
		cancelRuns  map[int]bool
		wantOutcome TurnOutcome
	}{
		{
			name: "LaterAttemptFailTurn",
			attempts: []fakeAttempt{
				{res: AttemptResult{Kind: AttemptKindRetry, BackoffMs: 1000, Reason: "transient", Checklist: snap}},
				{err: errRunnerTerminal},
			},
			wantOutcome: OutcomeFailed,
		},
		{
			name: "LaterAttemptStopTurn",
			attempts: []fakeAttempt{
				{res: AttemptResult{Kind: AttemptKindRetry, BackoffMs: 1000, Reason: "transient", Checklist: snap}},
			},
			cancelRuns:  map[int]bool{2: true},
			wantOutcome: OutcomeCancelled,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			steps := &fakeTurnSteps{
				started:  claimed(0, "m1"),
				prep:     runPrep(),
				attempts: tc.attempts,
			}
			j := &runnerJournal{t: t, cancelRuns: tc.cancelRuns}
			svc := NewTurnRunnerService(steps, "")
			res, err := svc.RunBurst(j.context(t), BurstTurnRequest{ThreadID: "thread-1", TurnID: "turn-1", MessageIDs: []string{"m1"}})
			require.NoError(t, err)
			assert.Equal(t, tc.wantOutcome, res.Outcome)
			assert.Empty(t, steps.finalizedChecklists)
		})
	}
}

func TestTurnRunner_PoolDrainingHandsOffViaReschedule(t *testing.T) {
	t.Parallel()

	t.Run("DispatchEmitsRescheduleWithContinuation", func(t *testing.T) {
		t.Parallel()
		drainingSteps := &fakeTurnSteps{
			started: claimed(0, "d1"),
			prep:    runPrep(),
			attempts: []fakeAttempt{
				{res: AttemptResult{Kind: AttemptKindPoolDraining, Reason: "runner: process pool is draining", LeaseDrained: true}},
			},
		}
		j := &runnerJournal{t: t}
		res, err := NewTurnRunnerService(drainingSteps, "").RunDispatch(j.context(t), DispatchTurnRequest{
			SessionKey: "sess-1", TurnID: "turn-1", DispatchID: "d1",
		})
		require.NoError(t, err)
		assert.Equal(t, OutcomeReschedule, res.Outcome)
		assert.Contains(t, j.log(), `send DispatchSession/sess-1/OnTurnDone {"turn_id":"turn-1","outcome":"reschedule","reschedule_delay_ms":1000,"handled_ids":["d1"],"continuation":{"ordinal":1,"usage":{"input_tokens":0,"output_tokens":0,"thinking_tokens":0,"cache_read_tokens":0,"total_tokens":0},"lease_drained":true}}`)
		assert.NotContains(t, drainingSteps.calls, "publish d1 reschedule")
	})

	t.Run("BurstPreservesResumeChecklistAndSkipsPostTurnHook", func(t *testing.T) {
		t.Parallel()
		snap := &ChecklistSnapshot{
			MessageID: "msg-drain-checklist",
			Items:     []ChecklistItem{{Subject: "Step 1", Status: ChecklistStatusInProgress}},
		}
		steps := &fakeTurnSteps{
			started: claimed(0, "m1"),
			prep:    runPrep(),
			attempts: []fakeAttempt{
				{res: AttemptResult{Kind: AttemptKindResume, AutoResumes: 1, Checklist: snap}},
				{res: AttemptResult{Kind: AttemptKindPoolDraining, Reason: "runner: process pool is draining", AutoResumes: 1, Checklist: snap, LeaseDrained: true}},
			},
		}
		j := &runnerJournal{t: t}
		res, err := NewTurnRunnerService(steps, "").RunBurst(j.context(t), BurstTurnRequest{
			ThreadID: "thread-1", TurnID: "turn-1", MessageIDs: []string{"m1"},
		})
		require.NoError(t, err)
		assert.Equal(t, OutcomeReschedule, res.Outcome)
		assert.NotContains(t, steps.calls, "hook reschedule")
		assert.NotContains(t, j.log(), "run "+StepPostTurnHook)

		// Decode the actual continuation emitted in OnTurnDone by the first run.
		const donePrefix = "send ThreadSession/thread-1/OnTurnDone "
		var doneReq TurnDoneRequest
		foundDone := false
		for _, entry := range j.log() {
			if payload, ok := strings.CutPrefix(entry, donePrefix); ok {
				require.NoError(t, json.Unmarshal([]byte(payload), &doneReq))
				foundDone = true
				break
			}
		}
		require.True(t, foundDone, "expected OnTurnDone send in journal: %v", j.log())
		require.NotNil(t, doneReq.Continuation)
		assert.Equal(t, 1, doneReq.Continuation.Ordinal)
		assert.Equal(t, 1, doneReq.Continuation.AutoResumes)
		assert.True(t, doneReq.Continuation.Resume)
		assert.True(t, doneReq.Continuation.LeaseDrained)
		assert.Equal(t, snap, doneReq.Continuation.Checklist)

		// A fresh invocation receiving that continuation resumes at ordinal 1 in resume mode
		// with the carried auto-resume allowance, checklist snapshot, and SkipBeginAttempt.
		resumedSteps := &fakeTurnSteps{
			started:  claimed(1, "m1"),
			prep:     runPrep(),
			attempts: []fakeAttempt{{res: AttemptResult{Kind: AttemptKindSuccess}}},
		}
		j2 := &runnerJournal{t: t}
		res2, err := NewTurnRunnerService(resumedSteps, "").RunBurst(j2.context(t), BurstTurnRequest{
			ThreadID: "thread-1", TurnID: "turn-2", MessageIDs: []string{"m1"},
			Continuation: doneReq.Continuation,
		})
		require.NoError(t, err)
		assert.Equal(t, OutcomeCompleted, res2.Outcome)
		require.Len(t, resumedSteps.inputs, 1)
		assert.Equal(t, 1, resumedSteps.inputs[0].Ordinal)
		assert.Equal(t, 1, resumedSteps.inputs[0].AutoResumes)
		assert.True(t, resumedSteps.inputs[0].Resume)
		assert.True(t, resumedSteps.inputs[0].SkipBeginAttempt)
		assert.Equal(t, snap, resumedSteps.inputs[0].Checklist)
	})

	t.Run("PrepReschedulePreservesContinuationAndPrepFinishedFinalizesChecklist", func(t *testing.T) {
		t.Parallel()
		snap := &ChecklistSnapshot{
			MessageID: "msg-prep-checklist",
			Items:     []ChecklistItem{{Subject: "Step 1", Status: ChecklistStatusInProgress}},
		}
		cont := &TurnContinuation{
			ItemIDs:      []string{"m1"},
			Ordinal:      2,
			AutoResumes:  1,
			Resume:       true,
			Checklist:    snap,
			LeaseDrained: true,
		}

		reschedSteps := &fakeTurnSteps{
			started: claimed(2, "m1"),
			prep:    TurnPrep{Decision: TurnDecisionReschedule, DelayMs: 2000},
		}
		j1 := &runnerJournal{t: t}
		res1, err := NewTurnRunnerService(reschedSteps, "").RunBurst(j1.context(t), BurstTurnRequest{
			ThreadID: "thread-1", TurnID: "turn-1", MessageIDs: []string{"m1"}, Continuation: cont,
		})
		require.NoError(t, err)
		assert.Equal(t, OutcomeReschedule, res1.Outcome)
		assert.Empty(t, reschedSteps.finalizedChecklists)
		assert.NotContains(t, j1.log(), "run "+StepFinalizeChecklist)
		assert.Contains(t, strings.Join(j1.log(), "\n"), `"continuation":{"item_ids":["m1"],"ordinal":2,"auto_resumes":1,"resume":true`)

		finishedSteps := &fakeTurnSteps{
			started: claimed(2, "m1"),
			prep:    TurnPrep{Decision: TurnDecisionFinished, Reason: "ignored"},
		}
		j2 := &runnerJournal{t: t}
		res2, err := NewTurnRunnerService(finishedSteps, "").RunBurst(j2.context(t), BurstTurnRequest{
			ThreadID: "thread-1", TurnID: "turn-2", MessageIDs: []string{"m1"}, Continuation: cont,
		})
		require.NoError(t, err)
		assert.Equal(t, OutcomeCompleted, res2.Outcome)
		require.Len(t, finishedSteps.finalizedChecklists, 1)
		assert.Equal(t, snap, finishedSteps.finalizedChecklists[0].snap)
		assert.Contains(t, j2.log(), "run "+StepFinalizeChecklist)
		assert.NotContains(t, strings.Join(j2.log(), "\n"), `"continuation":`)

		emptySteps := &fakeTurnSteps{started: StartedTurn{}}
		j3 := &runnerJournal{t: t}
		res3, err := NewTurnRunnerService(emptySteps, "").RunBurst(j3.context(t), BurstTurnRequest{
			ThreadID: "thread-1", TurnID: "turn-3", MessageIDs: []string{"m1"}, Continuation: cont,
		})
		require.NoError(t, err)
		assert.Equal(t, OutcomeEmpty, res3.Outcome)
		require.Len(t, emptySteps.finalizedChecklists, 1)
		assert.Equal(t, snap, emptySteps.finalizedChecklists[0].snap)
		assert.Contains(t, j3.log(), "run "+StepFinalizeChecklist)
	})

	t.Run("SplitContinuationBatchIsolatesOriginalIDsFromNewPending", func(t *testing.T) {
		t.Parallel()
		batch, rest := splitContinuationBatch([]string{"m1", "m2", "m3"}, []string{"m1", "m2"})
		assert.Equal(t, []string{"m1", "m2"}, batch)
		assert.Equal(t, []string{"m3"}, rest)

		emptyBatch, allRest := splitContinuationBatch([]string{"m3", "m4"}, []string{"m1", "m2"})
		assert.Empty(t, emptyBatch)
		assert.Equal(t, []string{"m3", "m4"}, allRest)
	})
}

func TestTurnRunner_DeliverStep(t *testing.T) {
	t.Parallel()

	t.Run("NeedsDeliveryRunsDeliverAndClearsChecklistBeforeRecordOutcome", func(t *testing.T) {
		t.Parallel()
		snap := &ChecklistSnapshot{
			CardKey: "turn:turn-1",
			Items:   []ChecklistItem{{Subject: "Step 1", Status: ChecklistStatusCompleted}},
		}
		steps := &fakeTurnSteps{
			started: claimed(0, "m1"),
			prep:    runPrep(),
			attempts: []fakeAttempt{{res: AttemptResult{
				Kind:          AttemptKindSuccess,
				SessionID:     "sess-1",
				ResponseText:  "hello world",
				NeedsDelivery: true,
				Checklist:     snap,
			}}},
			errs: map[string][]error{
				"outcome": {restate.ToTerminalError(errors.New("record-outcome terminal"), restate.WithErrorCode(500))},
			},
		}
		j := &runnerJournal{t: t}
		res, err := NewTurnRunnerService(steps, "").RunBurst(j.context(t), BurstTurnRequest{
			ThreadID: "thread-1", TurnID: "turn-1", MessageIDs: []string{"m1"},
		})
		require.NoError(t, err)
		assert.Equal(t, OutcomeFailed, res.Outcome)
		require.Len(t, steps.deliverReqs, 1)
		assert.Equal(t, "thread-1", steps.deliverReqs[0].ThreadID)
		assert.Equal(t, "turn-1", steps.deliverReqs[0].TurnID)
		assert.Equal(t, "hello world", steps.deliverReqs[0].ResponseText)
		assert.Equal(t, snap, steps.deliverReqs[0].Checklist)
		assert.Contains(t, j.log(), "run "+StepDeliver)
		assert.Empty(t, steps.finalizedChecklists, "checklist must be cleared after StepDeliver succeeds")
	})

	t.Run("NeedsDeliveryFalseSkipsDeliver", func(t *testing.T) {
		t.Parallel()
		steps := &fakeTurnSteps{
			started: claimed(0, "m1"),
			prep:    runPrep(),
			attempts: []fakeAttempt{{res: AttemptResult{
				Kind:          AttemptKindSuccess,
				ResponseText:  "legacy reply",
				NeedsDelivery: false,
			}}},
		}
		j := &runnerJournal{t: t}
		res, err := NewTurnRunnerService(steps, "").RunBurst(j.context(t), BurstTurnRequest{
			ThreadID: "thread-1", TurnID: "turn-1", MessageIDs: []string{"m1"},
		})
		require.NoError(t, err)
		assert.Equal(t, OutcomeCompleted, res.Outcome)
		assert.Empty(t, steps.deliverReqs)
		assert.NotContains(t, j.log(), "run "+StepDeliver)
	})

	t.Run("DeliverTransientErrorRetriesWithoutRerunningAttempt", func(t *testing.T) {
		t.Parallel()
		transientErr := errors.New("discord 502 bad gateway")
		steps := &fakeTurnSteps{
			started: claimed(0, "m1"),
			prep:    runPrep(),
			attempts: []fakeAttempt{{res: AttemptResult{
				Kind:          AttemptKindSuccess,
				ResponseText:  "hello",
				NeedsDelivery: true,
			}}},
			errs: map[string][]error{"deliver": {transientErr}},
		}
		j := &runnerJournal{t: t}
		res, err := NewTurnRunnerService(steps, "").RunBurst(j.context(t), BurstTurnRequest{
			ThreadID: "thread-1", TurnID: "turn-1", MessageIDs: []string{"m1"},
		})
		require.NoError(t, err)
		assert.Equal(t, OutcomeCompleted, res.Outcome)
		assert.Len(t, steps.inputs, 1, "attempt must not re-run when deliver retries")
		assert.Len(t, steps.deliverReqs, 2, "deliver should be retried once after transient error")
		assert.Contains(t, j.log(), "run "+StepRecordOutcome)
	})
}
