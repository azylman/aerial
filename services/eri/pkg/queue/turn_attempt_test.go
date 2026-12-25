package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	restate "github.com/restatedev/sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/runner"
)

const (
	attemptConvID       = "11111111-1111-4111-8111-111111111111"
	attemptTransientErr = "connection reset by peer"
	attemptWatchdogErr  = "[watchdog] inactivity timeout exceeded after 5m"
	attemptQuotaErr     = "RESOURCE_EXHAUSTED: quota reached. resets in 30m."
	attemptCapacityErr  = "RESOURCE_EXHAUSTED (code 429): You have exhausted your capacity on this model. Your quota will reset after 0s."
	attemptYieldReply   = "Still waiting on the build. Terminating 1 background task(s)"
)

func TestClassifyAttempt(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		in   attemptClassInput
		want attemptClass
		// wantReason is the timeout reason a classTimeout row records.
		wantReason string
	}{
		{name: "Success", in: attemptClassInput{Ordinal: 1, MaxAttempts: 3}, want: classSuccess},
		{name: "SuccessErrTerminal", in: attemptClassInput{SuccessErr: "agent produced empty response", Ordinal: 1, MaxAttempts: 3}, want: classTerminal},
		{name: "YieldTrapResumes", in: attemptClassInput{YieldTrap: true, AutoResumes: 1, MaxAutoResumes: 2, Ordinal: 1, MaxAttempts: 3}, want: classResume},
		{name: "YieldTrapCircuitBreakerDelivers", in: attemptClassInput{YieldTrap: true, AutoResumes: 2, MaxAutoResumes: 2, Ordinal: 1, MaxAttempts: 3}, want: classSuccess},
		{name: "ParentCancelledAborted", in: attemptClassInput{Failed: true, ErrDetail: attemptTransientErr, Transient: true, ParentCancelled: true, Ordinal: 1, MaxAttempts: 3}, want: classAborted},
		{name: "InterruptedAbortedEvenOnSuccess", in: attemptClassInput{Interrupted: true, Ordinal: 1, MaxAttempts: 3}, want: classAborted},
		{name: "InterruptedBeatsDeadline", in: attemptClassInput{Failed: true, Interrupted: true, RunDeadline: true, Ordinal: 1, MaxAttempts: 3}, want: classAborted},
		{name: "RunDeadlineTimeout", in: attemptClassInput{Failed: true, ErrDetail: "context deadline exceeded", Transient: true, RunDeadline: true, Ordinal: 1, MaxAttempts: 3}, want: classTimeout, wantReason: "turn_cap"},
		{name: "RunDeadlineBeatsWatchdog", in: attemptClassInput{Failed: true, ErrDetail: attemptWatchdogErr, Transient: true, RunDeadline: true, Ordinal: 1, MaxAttempts: 3}, want: classTimeout, wantReason: "turn_cap"},
		{name: "WatchdogTimeoutNeverRetried", in: attemptClassInput{Failed: true, ErrDetail: attemptWatchdogErr, Transient: true, Ordinal: 1, MaxAttempts: 3}, want: classTimeout, wantReason: "watchdog"},
		{name: "QuotaPause", in: attemptClassInput{Failed: true, ErrDetail: attemptQuotaErr, Transient: true, Ordinal: 1, MaxAttempts: 3}, want: classQuotaPause},
		{name: "CapacityBlipRetry", in: attemptClassInput{Failed: true, ErrDetail: attemptCapacityErr, Transient: true, Ordinal: 1, MaxAttempts: 3}, want: classCapacityRetry},
		{name: "CapacityBlipLastAttemptExhausted", in: attemptClassInput{Failed: true, ErrDetail: attemptCapacityErr, Transient: true, Ordinal: 3, MaxAttempts: 3}, want: classCapacityExhausted},
		{name: "SessionCorruptionRetry", in: attemptClassInput{Failed: true, ErrDetail: "session corrupt", SessionCorruption: true, Ordinal: 1, MaxAttempts: 3}, want: classSessionCorrupt},
		{name: "SessionCorruptionLastAttemptExhausted", in: attemptClassInput{Failed: true, ErrDetail: "session corrupt", SessionCorruption: true, Ordinal: 3, MaxAttempts: 3}, want: classExhausted},
		{name: "TransientRetry", in: attemptClassInput{Failed: true, ErrDetail: attemptTransientErr, Transient: true, Ordinal: 2, MaxAttempts: 3}, want: classRetry},
		{name: "TransientLastAttemptExhausted", in: attemptClassInput{Failed: true, ErrDetail: attemptTransientErr, Transient: true, Ordinal: 3, MaxAttempts: 3}, want: classExhausted},
		{name: "NonTransientTerminal", in: attemptClassInput{Failed: true, ErrDetail: "invalid api key", Ordinal: 1, MaxAttempts: 3}, want: classTerminal},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := classifyAttempt(tc.in)
			assert.Equal(t, tc.want, got, "classifyAttempt(%+v) = %d, want %d", tc.in, got, tc.want)
			if got == classTimeout {
				assert.Equal(t, tc.wantReason, timeoutReason(tc.in), "timeoutReason(%+v)", tc.in)
			}
		})
	}
}

func TestRecordedOutcome(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		statuses   []string
		failedErrs []string
		want       TurnOutcome
	}{
		{name: "NoRowsEmpty", want: OutcomeEmpty},
		{name: "AnyCompleted", statuses: []string{db.StatusFailed, db.StatusCompleted}, failedErrs: []string{"boom"}, want: OutcomeCompleted},
		{name: "RequeuedReschedule", statuses: []string{db.StatusPending}, want: OutcomeReschedule},
		{name: "CancelledByOperator", statuses: []string{db.StatusFailed}, failedErrs: []string{CancelledByOperatorReason}, want: OutcomeCancelled},
		{name: "TimedOut", statuses: []string{db.StatusFailed}, failedErrs: []string{"timeout"}, want: OutcomeTimeout},
		{name: "OtherFailure", statuses: []string{db.StatusFailed}, failedErrs: []string{"timeout", "boom"}, want: OutcomeFailed},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, recordedOutcome(tc.statuses, tc.failedErrs), "recordedOutcome(%v, %v)", tc.statuses, tc.failedErrs)
		})
	}
}

// attemptScript is one scripted agent run: a reply, an error, or an action taken mid-run.
type attemptScript struct {
	reply  string
	err    string
	action string // "deadline" (run deadline fired), "cancelParent", "stop"
}

func replyScript(text string) attemptScript { return attemptScript{reply: text} }
func errScript(msg string) attemptScript    { return attemptScript{err: msg} }

// scriptedAttemptRunner runs the scripts in order, one per agent call.
type scriptedAttemptRunner struct {
	mu      sync.Mutex
	scripts []attemptScript
	calls   int
	prompts []string
	onStop  func()
	cancel  context.CancelFunc
}

func (r *scriptedAttemptRunner) run(ctx context.Context, _, prompt, _, _, _ string, _ int) (string, string, int, error) {
	r.mu.Lock()
	idx := r.calls
	r.calls++
	r.prompts = append(r.prompts, prompt)
	r.mu.Unlock()
	if idx >= len(r.scripts) {
		return "", "", 1, errors.New("unscripted agent run")
	}
	sc := r.scripts[idx]
	switch sc.action {
	case "deadline":
		return "", "", 1, fmt.Errorf("agent run: %w", context.DeadlineExceeded)
	case "cancelParent":
		r.cancel()
		<-ctx.Done()
		if sc.err != "" {
			return "", "", 1, errors.New(sc.err)
		}
		return "", "", 1, errors.New("signal: killed")
	case "stop":
		r.onStop()
		<-ctx.Done()
		return "", "", 1, errors.New("signal: killed")
	}
	if sc.err != "" {
		return "", "", 1, errors.New(sc.err)
	}
	return mockJSONResponseWithUsage(attemptConvID, sc.reply, runner.TokenUsage{InputTokens: 3, OutputTokens: 2, TotalTokens: 5}), "", 0, nil
}

func (r *scriptedAttemptRunner) callCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

func newAttemptPool(t *testing.T, store db.Store, sr *scriptedAttemptRunner, notices *noticeRecorder, noAgent bool) *WorkerPool {
	t.Helper()
	cfg := WorkerPoolConfig{
		Store: store, MaxAttempts: 3, BackoffBase: 10e6, RetryDelayOverride: 250e6,
		ResolveChannelPolicy: func(string, string) config.ChannelPolicy { return config.ChannelPolicy{Mode: "thread"} },
		RunnerFunc:           sr.run,
		DeliveryFunc:         notices.deliver,
		NotifierFunc:         func(_, _, desc string) string { return "NOTICE: " + desc },
	}
	if noAgent {
		cfg.RunnerFunc = nil
	}
	pool := New(nil, cfg)
	pool.Start()
	t.Cleanup(pool.Stop)
	return pool
}

const codeCanceled = -2

// assertAttemptErr checks an attempt's error: none, a terminal with code, context.Canceled, or
// (wantCode -1) any retryable error.
func assertAttemptErr(t *testing.T, err error, wantCode int) {
	t.Helper()
	switch {
	case wantCode == -1:
		assert.Error(t, err)
		assert.False(t, restate.IsTerminalError(err), "err = %v, want a retryable error", err)
	case wantCode == codeCanceled:
		assert.ErrorIs(t, err, context.Canceled, "err = %v, want retryable context.Canceled", err)
		assert.False(t, restate.IsTerminalError(err), "err = %v, want retryable context.Canceled", err)
	case wantCode != 0:
		if te := restate.AsTerminalError(err); assert.NotNil(t, te, "err = %v, want terminal code %d", err, wantCode) {
			assert.Equal(t, wantCode, int(te.Code()), "err = %v, want terminal code %d", err, wantCode)
		}
	default:
		assert.NoError(t, err)
	}
}

func assertNotices(t *testing.T, got []string, want []string, wantAbsent string) {
	t.Helper()
	require.Len(t, got, len(want), "deliveries = %q, want %d matching %q", got, len(want), want)
	for i, sub := range want {
		assert.Contains(t, got[i], sub, "delivery %d = %q, want it to contain %q", i, got[i], sub)
	}
	for _, n := range got {
		if wantAbsent != "" {
			assert.NotContains(t, n, wantAbsent)
		}
	}
}

func TestRunBurstAttempt_GuardsAndStoreFaults(t *testing.T) {
	t.Parallel()
	fresh := []db.Message{stepMsg("a", db.StatusProcessing, 0, 0)}
	tests := []burstGuardCase{
		{
			name: "RecordedShortCircuit", rows: []db.Message{doneMsg("a", db.StatusCompleted, "", "done")},
			wantKind: AttemptKindRecorded, wantReason: string(OutcomeCompleted), wantRows: rowA(db.StatusCompleted, "", 0, 0),
		},
		{
			name: "OrphanRecordedWhileBeginWaited", rows: fresh, orphan: true, scripts: []attemptScript{replyScript("must not run")},
			wantKind: AttemptKindRecorded, wantReason: string(OutcomeCompleted), wantRows: rowA(db.StatusCompleted, "", 0, 0),
		},
		{
			name: "TombstonedRefused", rows: fresh, preStop: true,
			wantKind: AttemptKindAborted, wantCode: CodeQueueConflict, wantReason: CancelledByOperatorReason, wantRows: rowA(db.StatusProcessing, "", 0, 0),
		},
		{
			name: "CrashLoopCapFails", rows: []db.Message{stepMsg("a", db.StatusProcessing, 1, 2)}, scripts: []attemptScript{replyScript("must not run")},
			wantKind: AttemptKindTerminal, wantReason: crashLoopReason, wantRows: rowA(db.StatusFailed, crashLoopReason, 1, 3), wantNotices: []string{"NOTICE: execution failed: crash loop"},
		},
		{
			name: "ReadErrorRetryable", rows: fresh, closeDB: true,
			wantCode: -1,
		},
		{
			name: "BeginAttemptIntegrityTerminal", rows: fresh, sabotageSQL: failTriggerSQL("messages", "UPDATE", "23505"),
			wantCode: 500, wantRows: rowA(db.StatusProcessing, "", 0, 0),
		},
		{
			name: "BeginAttemptRowVanishedSkipped", rows: fresh, sabotageSQL: skipRowTriggerSQL("messages", "UPDATE", 1), scripts: []attemptScript{replyScript("still here")},
			wantKind: AttemptKindSuccess, wantRows: rowA(db.StatusProcessing, "", 0, 0),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runBurstGuardCase(t, tc)
		})
	}
}

type burstGuardCase struct {
	name        string
	rows        []db.Message
	scripts     []attemptScript
	orphan      bool
	preStop     bool
	sabotageSQL string
	closeDB     bool
	wantKind    string
	wantReason  string
	wantCode    int
	wantRows    map[string]rowWant
	wantNotices []string
}

func runBurstGuardCase(t *testing.T, tc burstGuardCase) {
	t.Helper()
	store := openStepDB(t, stepFixture{msgs: tc.rows, sabotageSQL: tc.sabotageSQL, closeDB: tc.closeDB}).store
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	notices := &noticeRecorder{}
	sr := &scriptedAttemptRunner{scripts: tc.scripts, cancel: cancel}
	pool := newAttemptPool(t, store, sr, notices, false)
	sr.onStop = func() { pool.turns.Stop("turn-1", "operator stop") }
	if tc.preStop {
		pool.turns.Stop("turn-1", "operator stop")
	}
	ids := make([]string, len(tc.rows))
	for i, m := range tc.rows {
		ids[i] = m.ID
	}
	in := AttemptInput{ThreadID: "thread-steps", TurnID: "turn-1", IDs: ids, Prep: TurnPrep{Decision: TurnDecisionRun, Prompt: "answer the user"}, Ordinal: 1}
	seq := runAttemptSequence(ctx, t, pool, store, in, 1, tc.orphan)
	kinds, last, err := seq.kinds, seq.last, seq.err
	assertAttemptErr(t, err, tc.wantCode)
	wantKinds := []string{tc.wantKind}
	assert.Equal(t, strings.Join(wantKinds, ","), strings.Join(kinds, ","), "kinds = %v (last reason %q), want %v (reason %q)", kinds, last.Reason, wantKinds, tc.wantReason)
	if tc.wantReason != "" {
		assert.Equal(t, tc.wantReason, last.Reason, "kinds = %v (last reason %q), want %v (reason %q)", kinds, last.Reason, wantKinds, tc.wantReason)
	}
	wantCalls := 0
	if len(tc.scripts) > 0 && tc.wantKind == AttemptKindSuccess {
		wantCalls = len(tc.scripts)
	}
	assert.Equal(t, wantCalls, sr.callCount())
	assertRows(t, store, tc.wantRows)
	assertNotices(t, notices.all(), tc.wantNotices, "")
}

func TestRunBurstAttempt(t *testing.T) {
	t.Parallel()
	quotaReason := "[QUOTA_PAUSED reset_in=30m0s scheduled=false] " + attemptQuotaErr
	fresh := []db.Message{stepMsg("a", db.StatusProcessing, 0, 0)}
	tests := []burstAttemptCase{
		{
			name: "SuccessReturnsPayloadWithoutDeliveryOrCompletion", rows: []db.Message{stepMsg("a", db.StatusProcessing, 0, 0), stepMsg("b", db.StatusProcessing, 0, 0)},
			scripts: []attemptScript{replyScript("hi there")}, wantKinds: []string{AttemptKindSuccess}, wantCalls: 1,
			wantRows: map[string]rowWant{"a": {status: db.StatusProcessing, retry: 1}, "b": {status: db.StatusProcessing, retry: 1}},
		},
		{
			name: "CrashReentryCountsRestart", ordinal: 2, rows: []db.Message{stepMsg("a", db.StatusProcessing, 2, 1)}, scripts: []attemptScript{replyScript("back again")},
			wantKinds: []string{AttemptKindSuccess}, wantCalls: 1, wantRows: rowA(db.StatusProcessing, "", 2, 2),
		},
		{
			name: "TransientTransientSuccessOverOrdinals", rows: fresh, runs: 3, scripts: []attemptScript{errScript(attemptTransientErr), errScript(attemptTransientErr), replyScript("third time")},
			wantKinds: []string{AttemptKindRetry, AttemptKindRetry, AttemptKindSuccess}, wantBackoff: []int64{10, 20, 0}, wantCalls: 3,
			wantRows: rowA(db.StatusProcessing, "", 3, 0),
		},
		{
			name: "TransientLastOrdinalExhausted", ordinal: 3, rows: []db.Message{stepMsg("a", db.StatusProcessing, 2, 0)}, scripts: []attemptScript{errScript(attemptTransientErr)},
			wantKinds: []string{AttemptKindTerminal}, wantReason: attemptTransientErr, wantCalls: 1,
			wantRows: rowA(db.StatusFailed, attemptTransientErr, 3, 0), wantNotices: []string{"exhausting 3 attempts"},
		},
		{
			name: "CapacityBlipRetryBackoff", rows: fresh, scripts: []attemptScript{errScript(attemptCapacityErr)},
			wantKinds: []string{AttemptKindRetry}, wantBackoff: []int64{250}, wantCalls: 1, wantRows: rowA(db.StatusProcessing, "", 1, 0),
		},
		{
			name: "CapacityBlipLastOrdinalExhausted", ordinal: 3, rows: []db.Message{stepMsg("a", db.StatusProcessing, 2, 0)}, scripts: []attemptScript{errScript(attemptCapacityErr)},
			wantKinds: []string{AttemptKindTerminal}, wantReason: attemptCapacityErr, wantCalls: 1,
			wantRows: rowA(db.StatusFailed, "[CAPACITY_EXHAUSTED reset_in=0s] "+attemptCapacityErr, 3, 0), wantNotices: []string{"capacity"},
		},
		{
			name: "YieldTrapResumesThenSucceeds", rows: fresh, runs: 2, scripts: []attemptScript{replyScript(attemptYieldReply), replyScript("all done")},
			wantKinds: []string{AttemptKindResume, AttemptKindSuccess}, wantBackoff: []int64{0, 0}, wantCalls: 2,
			wantRows: rowA(db.StatusProcessing, "", 1, 1),
		},
		{
			name: "WatchdogTimeout", rows: fresh, scripts: []attemptScript{errScript(attemptWatchdogErr)},
			wantKinds: []string{AttemptKindTimeout}, wantReason: attemptTimeoutReason, wantCalls: 1,
			wantRows: rowA(db.StatusFailed, attemptTimeoutReason, 1, 0), wantNotices: []string{"execution timed out"},
		},
		{
			name: "OwnRunDeadlineTimeout", rows: fresh, scripts: []attemptScript{{action: "deadline"}},
			wantKinds: []string{AttemptKindTimeout}, wantReason: attemptTimeoutReason, wantCalls: 1,
			wantRows: rowA(db.StatusFailed, attemptTimeoutReason, 1, 0), wantNotices: []string{"execution timed out"},
		},
		{
			name: "ParentCancelledAborted", rows: fresh, scripts: []attemptScript{{action: "cancelParent"}},
			wantKinds: []string{AttemptKindAborted}, wantCode: codeCanceled, wantCalls: 1, wantRows: rowA(db.StatusProcessing, "", 1, 0),
		},
		{
			name: "StopMidAttemptAborted", rows: fresh, scripts: []attemptScript{{action: "stop"}},
			wantKinds: []string{AttemptKindAborted}, wantCode: CodeQueueConflict, wantReason: "operator stop", wantCalls: 1, wantRows: rowA(db.StatusProcessing, "", 1, 0),
		},
		{
			name: "QuotaPauseTerminal", rows: fresh, scripts: []attemptScript{errScript(attemptQuotaErr)},
			wantKinds: []string{AttemptKindTerminal}, wantReason: attemptQuotaErr, wantCalls: 1,
			wantRows: rowA(db.StatusFailed, quotaReason, 1, 0), wantNotices: []string{"quota"},
		},
		{
			name: "YieldTrapCircuitBreakerReturnsSuccess", rows: fresh, autoResumes: 2, scripts: []attemptScript{replyScript(attemptYieldReply)},
			wantKinds: []string{AttemptKindSuccess}, wantCalls: 1, wantRows: rowA(db.StatusProcessing, "", 1, 0),
		},
		{
			name: "SessionCorruptionRotatesAndRetries", rows: fresh, scripts: []attemptScript{errScript("corrupted session")},
			wantKinds: []string{AttemptKindRetry}, wantBackoff: []int64{10}, wantCalls: 1,
			wantRows: rowA(db.StatusProcessing, "", 1, 0), wantNotices: []string{"session reset"},
		},
		{
			name: "NonTransientTerminal", rows: fresh, scripts: []attemptScript{errScript("invalid api key")},
			wantKinds: []string{AttemptKindTerminal}, wantReason: "invalid api key", wantCalls: 1,
			wantRows: rowA(db.StatusFailed, "invalid api key", 1, 0), wantNotices: []string{"non-transient error"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runBurstAttemptCase(t, tc)
		})
	}
}

// burstAttemptCase is one TestRunBurstAttempt row.
type burstAttemptCase struct {
	name        string
	rows        []db.Message
	ordinal     int
	runs        int
	scripts     []attemptScript
	autoResumes int
	wantKinds   []string
	wantBackoff []int64
	wantReason  string
	wantCode    int
	wantCalls   int
	wantRows    map[string]rowWant
	wantNotices []string
}

func runBurstAttemptCase(t *testing.T, tc burstAttemptCase) {
	t.Helper()
	store := openStepDB(t, stepFixture{msgs: tc.rows}).store
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	notices := &noticeRecorder{}
	sr := &scriptedAttemptRunner{scripts: tc.scripts, cancel: cancel}
	pool := newAttemptPool(t, store, sr, notices, false)
	sr.onStop = func() { pool.turns.Stop("turn-1", "operator stop") }
	ids := make([]string, len(tc.rows))
	for i, m := range tc.rows {
		ids[i] = m.ID
	}
	in := AttemptInput{ThreadID: "thread-steps", TurnID: "turn-1", IDs: ids, Prep: TurnPrep{Decision: TurnDecisionRun, Prompt: "answer the user"}, Ordinal: max(tc.ordinal, 1), AutoResumes: tc.autoResumes}
	seq := runAttemptSequence(ctx, t, pool, store, in, max(tc.runs, 1), false)
	kinds, backoffs, last, err := seq.kinds, seq.backoffs, seq.last, seq.err
	assertAttemptErr(t, err, tc.wantCode)
	assert.Equal(t, strings.Join(tc.wantKinds, ","), strings.Join(kinds, ","), "kinds = %v (last reason %q), want %v (reason %q)", kinds, last.Reason, tc.wantKinds, tc.wantReason)
	if tc.wantReason != "" {
		assert.Equal(t, tc.wantReason, last.Reason, "kinds = %v (last reason %q), want %v (reason %q)", kinds, last.Reason, tc.wantKinds, tc.wantReason)
	}
	if tc.wantBackoff != nil {
		assert.Equal(t, fmt.Sprint(tc.wantBackoff), fmt.Sprint(backoffs), "backoffs = %v, want %v", backoffs, tc.wantBackoff)
	}
	assert.Equal(t, tc.wantCalls, sr.callCount())
	assertRows(t, store, tc.wantRows)
	assertNotices(t, notices.all(), tc.wantNotices, "")
}

func TestRunBurstAttempt_CrashReentryRehydratesChecklist(t *testing.T) {
	t.Parallel()
	startedAt := time.Unix(1700000100, 0).UTC()
	tests := []struct {
		name            string
		rows            []db.Message
		inChecklist     *ChecklistSnapshot
		ingressStatus   int
		ingressResp     *cardwire.GetChecklistHandoffResponse
		wantIngressCall bool
		wantCardKey     string
		wantHeader      string
	}{
		{
			name:          "CrashReentryFetchesAndPreservesOriginalCardKey",
			rows:          []db.Message{stepMsg("a", db.StatusProcessing, 1, 1)},
			ingressStatus: http.StatusOK,
			ingressResp: &cardwire.GetChecklistHandoffResponse{
				Found:     true,
				TurnID:    "turn-reentry",
				CardKey:   "turn:turn-original",
				ChannelID: "thread-steps",
				Title:     "Rehydrated Plan",
				MessageID: "msg-orig-card",
				Items:     []string{"Inspect", "Deploy"},
				Steps: []progresscard.Step{
					{Stage: progresscard.StageDone, Label: "Inspect"},
					{Stage: progresscard.StageInProgress, Label: "Deploy"},
				},
				StartedAt: startedAt,
			},
			wantIngressCall: true,
			wantCardKey:     "turn:turn-original",
			wantHeader:      "## Rehydrated Plan",
		},
		{
			name:            "CrashReentryIngressErrorFallsBackGracefully",
			rows:            []db.Message{stepMsg("a", db.StatusProcessing, 1, 1)},
			ingressStatus:   http.StatusInternalServerError,
			wantIngressCall: true,
		},
		{
			name: "ExplicitSnapshotPrefersSnapshotCardKey",
			rows: []db.Message{stepMsg("a", db.StatusProcessing, 1, 1)},
			inChecklist: &ChecklistSnapshot{
				CardKey:   "turn:turn-carried",
				ChannelID: "thread-steps",
				Title:     "Carried Plan",
				MessageID: "msg-carried",
				Items:     []ChecklistItem{{Subject: "Step 1", Status: ChecklistStatusCompleted}},
				StartedAt: startedAt,
			},
			wantIngressCall: false,
			wantCardKey:     "turn:turn-carried",
			wantHeader:      "## Carried Plan",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var gotCalls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, "/"+cardwire.HandlerGetChecklistHandoff) {
					gotCalls.Add(1)
					w.WriteHeader(tc.ingressStatus)
					if tc.ingressResp != nil {
						_ = json.NewEncoder(w).Encode(tc.ingressResp)
					}
					return
				}
				w.WriteHeader(http.StatusAccepted)
				_, _ = w.Write([]byte(`{"invocationId":"test-inv","status":"Accepted"}`))
			}))
			defer srv.Close()

			store := openStepDB(t, stepFixture{msgs: tc.rows}).store
			notices := &noticeRecorder{}
			sr := &scriptedAttemptRunner{scripts: []attemptScript{replyScript("done")}}
			cardClient := newFakeCardClient()
			pool := newAttemptPool(t, store, sr, notices, false)
			pool.cfg.RestateIngressURL = srv.URL
			pool.cfg.CardClient = cardClient

			res, err := pool.RunBurstAttempt(context.Background(), AttemptInput{
				ThreadID:  "thread-steps",
				TurnID:    "turn-reentry",
				IDs:       []string{"a"},
				Prep:      TurnPrep{Decision: TurnDecisionRun, Prompt: "continue"},
				Ordinal:   1,
				Checklist: tc.inChecklist,
			})
			require.NoError(t, err)
			assert.Equal(t, AttemptKindSuccess, res.Kind)
			if tc.wantIngressCall {
				assert.Equal(t, int32(1), gotCalls.Load())
			} else {
				assert.Equal(t, int32(0), gotCalls.Load())
			}
			if tc.wantCardKey == "" {
				assert.Empty(t, cardClient.upserts)
				return
			}
			require.NotNil(t, res.Checklist, "expected paused checklist in AttemptResult")
			assert.Equal(t, tc.wantCardKey, res.Checklist.CardKey)
			require.NoError(t, pool.DeliverBurstResponse(context.Background(), DeliverRequest{
				ThreadID:     "thread-steps",
				TurnID:       "turn-reentry",
				IDs:          []string{"a"},
				SessionID:    res.SessionID,
				ResponseText: res.ResponseText,
				RawResponse:  res.RawResponse,
				Checklist:    res.Checklist,
			}))
			require.NotEmpty(t, cardClient.upserts)
			last := cardClient.upserts[len(cardClient.upserts)-1]
			assert.Equal(t, tc.wantCardKey, last.cardKey)
			assert.Equal(t, tc.wantHeader, last.req.Header)
		})
	}
}

// skipRowTriggerSQL makes the first count firings of event on table silently skip their row (a
// BEFORE trigger returning NULL), as if the row vanished under the statement.
func skipRowTriggerSQL(table, event string, count int) string {
	name := sabotageName("skip", table, event)
	return fmt.Sprintf(`CREATE SEQUENCE %[1]s_seq;
CREATE FUNCTION %[1]s() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	IF nextval('%[1]s_seq') <= %[4]d THEN
		RETURN NULL;
	END IF;
	RETURN NEW;
END $$;
CREATE TRIGGER %[1]s BEFORE %[3]s ON %[2]s FOR EACH ROW EXECUTE FUNCTION %[1]s();`, name, table, event, count)
}

// rowA expects the single row "a" in the given state.
func rowA(status, errText string, retry, restart int) map[string]rowWant {
	return map[string]rowWant{"a": {status: status, errText: errText, retry: retry, restart: restart}}
}

// attemptSequence is what a run of consecutive attempts returned.
type attemptSequence struct {
	kinds    []string
	backoffs []int64
	last     AttemptResult
	err      error
}

// runAttemptSequence runs up to runs attempts the way the TurnRunner chains them: a resume repeats
// the ordinal with the resume prompt, anything else moves to the next ordinal; an error stops.
func runAttemptSequence(ctx context.Context, t *testing.T, pool *WorkerPool, store db.Store, in AttemptInput, runs int, orphan bool) attemptSequence {
	t.Helper()
	var seq attemptSequence
	for i := range runs {
		in.RunIndex = i + 1
		if orphan {
			seq.last, seq.err = runBehindOrphan(ctx, t, pool, store, in)
		} else {
			seq.last, seq.err = pool.RunBurstAttempt(ctx, in)
		}
		seq.kinds, seq.backoffs = append(seq.kinds, seq.last.Kind), append(seq.backoffs, seq.last.BackoffMs)
		if seq.err != nil {
			return seq
		}
		in.Resume = seq.last.Kind == AttemptKindResume
		in.AutoResumes, in.LastError = seq.last.AutoResumes, seq.last.Reason
		if !in.Resume {
			in.Ordinal++
		}
	}
	return seq
}

// runBehindOrphan runs the attempt while an orphaned closure of the same turn holds the
// registration; the orphan records the rows COMPLETED before it releases.
func runBehindOrphan(ctx context.Context, t *testing.T, pool *WorkerPool, store db.Store, in AttemptInput) (AttemptResult, error) {
	t.Helper()
	release, ok := pool.turns.Begin(ctx, in.TurnID, &turnExecution{})
	require.True(t, ok, "orphan Begin refused")
	type out struct {
		res AttemptResult
		err error
	}
	done := make(chan out, 1)
	go func() {
		res, err := pool.RunBurstAttempt(ctx, in)
		done <- out{res, err}
	}()
	for _, id := range in.IDs {
		require.NoError(t, store.UpdateMessageCompleted(ctx, id, "orphan reply", ""))
	}
	release()
	o := <-done
	return o.res, o.err
}

func TestRunBurstAttempt_HindsightThoughtsLifecycle(t *testing.T) {
	t.Parallel()
	hs := newFakeHindsightServer(t)
	hs.setResponseQueue(
		`{"thoughts":[{"seq":1,"number":11,"text":"Remember dark mode preference"}],"checking":false}`,
		`{"thoughts":[],"checking":false}`,
	)

	store := openStepDB(t, stepFixture{msgs: []db.Message{{ID: "a", ThreadID: "t-hs-life", Content: "hi there", Status: db.StatusProcessing}}}).store
	notices := &noticeRecorder{}
	sr := &scriptedAttemptRunner{scripts: []attemptScript{replyScript("hello back")}}
	pool := newAttemptPool(t, store, sr, notices, false)
	pool.appCfg = config.NewFromData(&config.ConfigData{
		Hindsight: config.HindsightConfig{
			URL:             hs.srv.URL,
			ThoughtsEnabled: true,
			BankID:          "aerial-default",
		},
	})
	pool.cfg.EriHTTPClient = hs.srv.Client()

	got, err := pool.RunBurstAttempt(context.Background(), AttemptInput{
		ThreadID: "t-hs-life",
		TurnID:   "turn-hs-life",
		IDs:      []string{"a"},
		Prep:     TurnPrep{Decision: TurnDecisionRun, Prompt: "hi there"},
		Ordinal:  1,
	})
	require.NoError(t, err)
	assert.Equal(t, AttemptKindSuccess, got.Kind)

	reqs := hs.requests()
	require.Len(t, reqs, 2)
	assert.Equal(t, "/v1/default/banks/aerial-default/sessions/t-hs-life", reqs[0].Path)
	require.NotNil(t, reqs[0].Body.Session)
	assert.True(t, reqs[0].Body.Session.Thoughts)
	assert.False(t, reqs[0].Body.Session.Document)
	require.Len(t, reqs[0].Body.Messages, 1)
	assert.Equal(t, "hi there", reqs[0].Body.Messages[0].Content)

	assert.True(t, reqs[1].Body.TurnEnd)
	require.NotNil(t, reqs[1].Body.Session)
	assert.False(t, reqs[1].Body.Session.Document)
}

func TestRunDispatchAttempt_GuardsAndFaults(t *testing.T) {
	t.Parallel()
	tests := []dispatchGuardCase{
		{name: "RecordedShortCircuit", status: db.StatusFailed, wantKind: AttemptKindRecorded, wantStatus: db.StatusFailed},
		{name: "NoAgentPoolTerminal", status: db.StatusProcessing, noAgent: true, wantKind: AttemptKindTerminal, wantStatus: db.StatusFailed, wantRetry: 1},
		{name: "ReadErrorRetryable", status: db.StatusProcessing, closeDB: true, wantCode: -1},
		{name: "NoStoreTerminal", status: db.StatusProcessing, noStore: true, wantCode: 500},
		{name: "MissingRowRecordedEmpty", wantKind: AttemptKindRecorded},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runDispatchGuardCase(t, tc)
		})
	}
}

type dispatchGuardCase struct {
	name        string
	status      string
	scripts     []attemptScript
	wantKind    string
	wantCode    int
	wantStatus  string
	wantRetry   int
	sabotageSQL string
	closeDB     bool
	noStore     bool
	noAgent     bool
}

func runDispatchGuardCase(t *testing.T, tc dispatchGuardCase) {
	t.Helper()
	fx := stepFixture{noStore: tc.noStore, sabotageSQL: tc.sabotageSQL, closeDB: tc.closeDB}
	if tc.status != "" {
		fx.disps = []db.Dispatch{{ID: "d1", Source: "test", Prompt: "do the thing", Status: tc.status}}
	}
	store := openStepDB(t, fx).store
	notices := &noticeRecorder{}
	sr := &scriptedAttemptRunner{scripts: tc.scripts}
	pool := newAttemptPool(t, store, sr, notices, tc.noAgent)
	got, err := pool.RunDispatchAttempt(context.Background(), AttemptInput{SessionKey: "dispatch-d1", TurnID: "turn-d", IDs: []string{"d1"}, Prep: TurnPrep{Decision: TurnDecisionRun, Prompt: "do the thing"}, Ordinal: 1})
	assertAttemptErr(t, err, tc.wantCode)
	var d *db.Dispatch
	if !tc.noStore && !tc.closeDB {
		var err error
		d, err = store.GetDispatch(context.Background(), "d1")
		require.NoError(t, err, "GetDispatch failed")
	}
	var status string
	var retry int
	if d != nil {
		status, retry = d.Status, d.RetryCount
	}
	assert.Equal(t, tc.wantKind, got.Kind, "kind = %s, dispatch = %+v; want kind %s status %s retry %d", got.Kind, d, tc.wantKind, tc.wantStatus, tc.wantRetry)
	assert.Equal(t, tc.wantStatus, status, "kind = %s, dispatch = %+v; want kind %s status %s retry %d", got.Kind, d, tc.wantKind, tc.wantStatus, tc.wantRetry)
	assert.Equal(t, tc.wantRetry, retry, "kind = %s, dispatch = %+v; want kind %s status %s retry %d", got.Kind, d, tc.wantKind, tc.wantStatus, tc.wantRetry)
	wantCalls := 0
	if len(tc.scripts) > 0 && tc.wantKind == AttemptKindSuccess {
		wantCalls = len(tc.scripts)
	}
	assert.Equal(t, wantCalls, sr.callCount())
	assert.Empty(t, notices.all())
}

func TestRunDispatchAttempt(t *testing.T) {
	t.Parallel()
	tests := []dispatchAttemptCase{
		{name: "SuccessReturnsPayloadSilently", status: db.StatusProcessing, scripts: []attemptScript{replyScript("chunk done")}, wantKind: AttemptKindSuccess, wantStatus: db.StatusProcessing, wantRetry: 1, wantCalls: 1},
		{name: "SteeredPendingDispatchStaysActiveUntilRecordOutcome", status: db.StatusProcessing, steeredID: "d2", scripts: []attemptScript{replyScript("chunk done")}, wantKind: AttemptKindSuccess, wantStatus: db.StatusProcessing, wantSteeredStatus: db.StatusPending, wantRetry: 1, wantCalls: 1},
		{name: "CrashLoopCapFails", status: db.StatusProcessing, retry: 1, restart: 2, wantKind: AttemptKindTerminal, wantStatus: db.StatusFailed, wantRetry: 1},
		{name: "WatchdogTimeoutFails", status: db.StatusProcessing, scripts: []attemptScript{errScript(attemptWatchdogErr)}, wantKind: AttemptKindTimeout, wantStatus: db.StatusFailed, wantRetry: 1, wantCalls: 1},
		{name: "StopMidAttemptAborted", status: db.StatusProcessing, scripts: []attemptScript{{action: "stop"}}, wantKind: AttemptKindAborted, wantCode: CodeQueueConflict, wantStatus: db.StatusProcessing, wantRetry: 1, wantCalls: 1},
		{name: "VanadisChunkSuccess", status: db.StatusProcessing, chunkID: "build-1-c1", scripts: []attemptScript{replyScript("chunk done")}, wantKind: AttemptKindSuccess, wantStatus: db.StatusProcessing, wantRetry: 1, wantCalls: 1},
		{name: "HeldTurnContextDoneAborted", status: db.StatusProcessing, heldTurn: true, wantCode: codeCanceled, wantKind: AttemptKindAborted, wantStatus: db.StatusProcessing},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runDispatchAttemptCase(t, tc)
		})
	}
}

type dispatchAttemptCase struct {
	name              string
	status            string
	steeredID         string
	retry             int
	restart           int
	scripts           []attemptScript
	wantKind          string
	wantCode          int
	wantStatus        string
	wantSteeredStatus string
	wantRetry         int
	wantCalls         int
	chunkID           string
	heldTurn          bool
}

func runDispatchAttemptCase(t *testing.T, tc dispatchAttemptCase) {
	t.Helper()
	fx := stepFixture{}
	ids := []string{"d1"}
	if tc.status != "" {
		fx.disps = []db.Dispatch{{ID: "d1", Source: "test", Prompt: "do the thing", Status: tc.status, RetryCount: tc.retry, RestartCount: tc.restart, VanadisChunkID: tc.chunkID}}
	}
	if tc.steeredID != "" {
		fx.disps = append(fx.disps, db.Dispatch{ID: tc.steeredID, Source: "test", Prompt: "steer prompt", Status: db.StatusPending})
		ids = append(ids, tc.steeredID)
	}
	store := openStepDB(t, fx).store
	notices := &noticeRecorder{}
	sr := &scriptedAttemptRunner{scripts: tc.scripts}
	pool := newAttemptPool(t, store, sr, notices, false)
	sr.onStop = func() { pool.turns.Stop("turn-d", "operator stop") }
	ctx := context.Background()
	if tc.heldTurn {
		release, ok := pool.turns.Begin(ctx, "turn-d", &turnExecution{})
		require.True(t, ok, "expected turn begin to succeed")
		defer release()
		cctx, cancel := context.WithCancel(ctx)
		cancel()
		ctx = cctx
	}
	got, err := pool.RunDispatchAttempt(ctx, AttemptInput{SessionKey: "dispatch-d1", TurnID: "turn-d", IDs: ids, Prep: TurnPrep{Decision: TurnDecisionRun, Prompt: "do the thing"}, Ordinal: 1})
	assertAttemptErr(t, err, tc.wantCode)
	for _, id := range ids {
		d, err := store.GetDispatch(context.Background(), id)
		require.NoError(t, err, "GetDispatch(%s) failed", id)
		var status string
		var retry int
		if d != nil {
			status, retry = d.Status, d.RetryCount
		}
		wantSt := tc.wantStatus
		if id == tc.steeredID && tc.wantSteeredStatus != "" {
			wantSt = tc.wantSteeredStatus
		}
		assert.Equal(t, tc.wantKind, got.Kind, "kind = %s, dispatch(%s) = %+v; want kind %s status %s retry %d", got.Kind, id, d, tc.wantKind, wantSt, tc.wantRetry)
		assert.Equal(t, wantSt, status, "kind = %s, dispatch(%s) = %+v; want kind %s status %s retry %d", got.Kind, id, d, tc.wantKind, wantSt, tc.wantRetry)
		assert.Equal(t, tc.wantRetry, retry, "kind = %s, dispatch(%s) = %+v; want kind %s status %s retry %d", got.Kind, id, d, tc.wantKind, wantSt, tc.wantRetry)
	}
	assert.Equal(t, tc.wantCalls, sr.callCount())
	assert.Empty(t, notices.all())
}

func TestRunDispatchAttempt_ReplayReconcilesPendingExtraDispatch(t *testing.T) {
	t.Parallel()
	fx := stepFixture{
		disps: []db.Dispatch{
			{ID: "d1", Source: "test", Prompt: "initial", Status: db.StatusCompleted, ResponseText: "done d1", ConversationID: "conv-1"},
			{ID: "d2", Source: "test", Prompt: "steered", Status: db.StatusPending},
		},
	}
	store := openStepDB(t, fx).store
	pool := newAttemptPool(t, store, &scriptedAttemptRunner{}, &noticeRecorder{}, false)
	ids := []string{"d1", "d2"}
	got, err := pool.RunDispatchAttempt(context.Background(), AttemptInput{SessionKey: "dispatch-d1", TurnID: "turn-d", IDs: ids, Prep: TurnPrep{Decision: TurnDecisionRun, Prompt: "p"}, Ordinal: 1})
	require.NoError(t, err)
	assert.Equal(t, AttemptKindRecorded, got.Kind)
	assert.Equal(t, string(OutcomeCompleted), got.Reason)

	// After RunDispatchAttempt, d2 should now be terminal (COMPLETED with d1's response/convID)
	d2, err := store.GetDispatch(context.Background(), "d2")
	require.NoError(t, err)
	assert.Equal(t, db.StatusCompleted, d2.Status)
	assert.Equal(t, "done d1", d2.ResponseText)
	assert.Equal(t, "conv-1", d2.ConversationID)

	// And RecordDispatchOutcome should succeed without unfinishedDispatchError
	err = pool.RecordDispatchOutcome(context.Background(), ids, AttemptSummary{Outcome: OutcomeCompleted})
	require.NoError(t, err)
}

func TestInspectSuccess(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		session   string
		convID    string
		reply     string
		wantErr   string
		wantYield bool
	}{
		{name: "ColdStartUnlatchedFails", convID: "not-a-uuid", reply: "hi", wantErr: "failed to latch active session UUID on cold start"},
		{name: "ColdStartLatched", convID: attemptConvID, reply: "hi"},
		{name: "WarmSessionYieldTrap", session: attemptConvID, reply: attemptYieldReply, wantYield: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			te := &turnExecution{pool: NewWorkerPool(WorkerPoolConfig{}), threadID: "thread-steps", currentSessionID: tc.session, isEphemeral: true}
			st := attemptOutcomeState{stdout: tc.reply, resp: &runner.AgyResponse{ConversationID: tc.convID, Response: tc.reply}}
			gotErr, gotYield := te.inspectSuccess(st)
			assert.Equal(t, tc.wantErr, gotErr, "inspectSuccess = (%q, %v), want (%q, %v)", gotErr, gotYield, tc.wantErr, tc.wantYield)
			assert.Equal(t, tc.wantYield, gotYield, "inspectSuccess = (%q, %v), want (%q, %v)", gotErr, gotYield, tc.wantErr, tc.wantYield)
		})
	}
}

func TestRunBurstAttempt_RecordedOutcomeChecklistHandling(t *testing.T) {
	t.Parallel()
	snap := &ChecklistSnapshot{
		MessageID: "msg-carried-1",
		Items: []ChecklistItem{
			{Subject: "Step 1", Status: ChecklistStatusInProgress},
			{Subject: "Step 2", Status: ChecklistStatusPending},
		},
	}
	tests := []struct {
		name        string
		msg         db.Message
		wantReason  TurnOutcome
		wantEditCnt int
	}{
		{
			name:        "CompletedDoesNotOverwriteCard",
			msg:         db.Message{ID: "m1", ThreadID: "thread-1", Status: db.StatusCompleted},
			wantReason:  OutcomeCompleted,
			wantEditCnt: 0,
		},
		{
			name:        "CancelledFinalizesCardAsInterrupted",
			msg:         db.Message{ID: "m1", ThreadID: "thread-1", Status: db.StatusFailed, ErrorMessage: CancelledByOperatorReason},
			wantReason:  OutcomeCancelled,
			wantEditCnt: 1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := openStepDB(t, stepFixture{msgs: []db.Message{tc.msg}}).store
			cardClient := newFakeCardClient()
			pool := NewWorkerPool(WorkerPoolConfig{Store: store, CardClient: cardClient})
			got, err := pool.RunBurstAttempt(context.Background(), AttemptInput{
				ThreadID:  "thread-1",
				TurnID:    "turn-1",
				IDs:       []string{"m1"},
				Prep:      TurnPrep{Decision: TurnDecisionRun, Prompt: "p"},
				Ordinal:   1,
				Checklist: snap,
			})
			require.NoError(t, err)
			assert.Equal(t, AttemptKindRecorded, got.Kind)
			assert.Equal(t, string(tc.wantReason), got.Reason)
			if tc.wantEditCnt == 0 {
				assert.Empty(t, cardClient.upserts)
			} else {
				require.Len(t, cardClient.upserts, 1)
				assert.Equal(t, "turn:turn-1", cardClient.upserts[0].cardKey)
				assert.Equal(t, "## Interrupted", cardClient.upserts[0].req.Header)
				assert.Equal(t, "msg-carried-1", cardClient.upserts[0].req.LegacyMessageID)
			}
		})
	}
}

func TestReconcileTerminalDispatches(t *testing.T) {
	t.Parallel()
	f := openStepDB(t, stepFixture{})
	for _, d := range []db.Dispatch{
		{ID: "d-ok", Source: "vanadis", Status: db.StatusPending, Prompt: "p"},
		{ID: "d-fail", Source: "vanadis", Status: db.StatusPending, Prompt: "p"},
		{ID: "d-done", Source: "vanadis", Status: db.StatusCompleted, Prompt: "p"},
	} {
		_, err := f.store.InsertDispatch(context.Background(), d)
		require.NoError(t, err)
	}
	row := &db.Dispatch{ID: "d-main", ResponseText: "ok", ConversationID: "conv-1"}
	require.NoError(t, reconcileTerminalDispatches(context.Background(), f.store, row, []string{"d-ok", "d-done", "d-missing"}, OutcomeCompleted, nil))
	gotOK, err := f.store.GetDispatch(context.Background(), "d-ok")
	require.NoError(t, err)
	assert.Equal(t, db.StatusCompleted, gotOK.Status)
	gotDone, err := f.store.GetDispatch(context.Background(), "d-done")
	require.NoError(t, err)
	assert.Equal(t, db.StatusCompleted, gotDone.Status)
	assert.Empty(t, gotDone.ResponseText)

	require.NoError(t, reconcileTerminalDispatches(context.Background(), f.store, row, []string{"d-fail"}, OutcomeFailed, []string{"boom"}))
	gotFail, err := f.store.GetDispatch(context.Background(), "d-fail")
	require.NoError(t, err)
	assert.Equal(t, db.StatusFailed, gotFail.Status)
	assert.Equal(t, "boom", gotFail.ErrorMessage)

	_, err = f.store.InsertDispatch(context.Background(), db.Dispatch{ID: "d-fail-default", Source: "vanadis", Status: db.StatusPending, Prompt: "p"})
	require.NoError(t, err)
	require.NoError(t, reconcileTerminalDispatches(context.Background(), f.store, row, []string{"d-fail-default"}, OutcomeFailed, nil))
	gotFailDefault, err := f.store.GetDispatch(context.Background(), "d-fail-default")
	require.NoError(t, err)
	assert.Equal(t, db.StatusFailed, gotFailDefault.Status)
	assert.Equal(t, "failed", gotFailDefault.ErrorMessage)

	_, err = f.store.InsertDispatch(context.Background(), db.Dispatch{ID: "d-resched", Source: "vanadis", Status: db.StatusPending, Prompt: "p"})
	require.NoError(t, err)
	require.NoError(t, reconcileTerminalDispatches(context.Background(), f.store, row, []string{"d-resched"}, OutcomeReschedule, nil))
	gotResched, err := f.store.GetDispatch(context.Background(), "d-resched")
	require.NoError(t, err)
	assert.Equal(t, db.StatusPending, gotResched.Status)
}

type drainingLeasePool struct {
	runner.AgentPool

	draining bool
}

func (p *drainingLeasePool) Draining() bool {
	return p.draining
}

func (*drainingLeasePool) AcquireLease(context.Context, string) (runner.SessionLease, error) {
	return nil, runner.ErrPoolDraining
}

func TestRunDispatchAttempt_PoolDrainingReturnsPoolDrainingResult(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name             string
		preDraining      bool
		calls            int
		wantRestartCount int
	}{
		{
			name:             "PreCheckSkipsBeginAttemptAcrossRetries",
			preDraining:      true,
			calls:            CrashLoopCap + 2,
			wantRestartCount: 0,
		},
		{
			name:             "MidAttemptLeaseDrainReturnsPoolDraining",
			preDraining:      false,
			calls:            1,
			wantRestartCount: 0,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := openStepDB(t, stepFixture{
				disps: []db.Dispatch{{
					ID:        "d-drain",
					Source:    "vanadis",
					SessionID: "sess-drain",
					Prompt:    "fix it",
					Status:    db.StatusProcessing,
				}},
			})
			pool := NewWorkerPool(WorkerPoolConfig{
				Store:       f.store,
				MaxAttempts: 3,
				ProcessPool: &drainingLeasePool{draining: tc.preDraining},
			})
			in := AttemptInput{
				SessionKey: "sess-drain",
				TurnID:     "turn-drain",
				IDs:        []string{"d-drain"},
				Prep:       TurnPrep{Decision: TurnDecisionRun, Prompt: "fix it", SessionID: "sess-drain"},
				Ordinal:    3, // last attempt: must still defer, never exhaust
			}
			for range tc.calls {
				res, err := pool.RunDispatchAttempt(context.Background(), in)
				require.NoError(t, err)
				assert.Equal(t, AttemptKindPoolDraining, res.Kind)
				assert.Contains(t, res.Reason, runner.ErrPoolDraining.Error())
				assert.Equal(t, "sess-drain", res.SessionID)
				assert.Equal(t, !tc.preDraining, res.LeaseDrained)
			}
			disp, err := f.store.GetDispatch(context.Background(), "d-drain")
			require.NoError(t, err)
			assert.Equal(t, db.StatusProcessing, disp.Status)
			assert.Equal(t, tc.wantRestartCount, disp.RestartCount)

			// Verify chaining a lease drain -> pre-check drain preserves LeaseDrained=true,
			// and a subsequent non-draining pool call with SkipBeginAttempt=true passes the
			// early check without incrementing restart_count on the same store row.
			if !tc.preDraining {
				preDrainingPool := NewWorkerPool(WorkerPoolConfig{
					Store:       f.store,
					MaxAttempts: 3,
					ProcessPool: &drainingLeasePool{draining: true},
				})
				in.SkipBeginAttempt = true
				res2, err := preDrainingPool.RunDispatchAttempt(context.Background(), in)
				require.NoError(t, err)
				assert.Equal(t, AttemptKindPoolDraining, res2.Kind)
				assert.True(t, res2.LeaseDrained, "pre-check drain after lease drain must preserve LeaseDrained=true")

				res3, err := pool.RunDispatchAttempt(context.Background(), in)
				require.NoError(t, err)
				assert.Equal(t, AttemptKindPoolDraining, res3.Kind)
				assert.True(t, res3.LeaseDrained)
				disp2, err := f.store.GetDispatch(context.Background(), "d-drain")
				require.NoError(t, err)
				assert.Equal(t, 0, disp2.RestartCount)
				assert.Equal(t, in.Ordinal, disp2.RetryCount)
			}
		})
	}
}

type evictTrackingLease struct {
	runner.SessionLease

	pool *evictTrackingPool
}

func (l *evictTrackingLease) Release() error {
	l.pool.recordEvent("release")
	return l.SessionLease.Release()
}

type evictTrackingPool struct {
	*testRunnerAgentPool

	trackMu     sync.Mutex
	events      []string
	evictedKeys []string
}

func (p *evictTrackingPool) recordEvent(ev string) {
	p.trackMu.Lock()
	p.events = append(p.events, ev)
	p.trackMu.Unlock()
}

func (p *evictTrackingPool) AcquireLease(ctx context.Context, targetKey string) (runner.SessionLease, error) {
	lease, err := p.testRunnerAgentPool.AcquireLease(ctx, targetKey)
	if err != nil {
		return nil, err
	}
	return &evictTrackingLease{SessionLease: lease, pool: p}, nil
}

func (p *evictTrackingPool) EvictSession(targetKey string) error {
	p.trackMu.Lock()
	p.events = append(p.events, "evict:"+targetKey)
	p.evictedKeys = append(p.evictedKeys, targetKey)
	p.trackMu.Unlock()
	return p.testRunnerAgentPool.EvictSession(targetKey)
}

func TestRunDispatchAttempt_EvictsVanadisChunkDaemonAfterRelease(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		sessionKey      string
		script          attemptScript
		wantKind        string
		wantEvictedKeys []string
		wantEvents      []string
		wantSessionID   string
	}{
		{
			name:            "VanadisChunkSuccessEvictsAfterReleaseAndPreservesSession",
			sessionKey:      "vanadis-chunk-1",
			script:          replyScript("chunk complete"),
			wantKind:        AttemptKindSuccess,
			wantEvictedKeys: []string{"vanadis-chunk-1"},
			wantEvents:      []string{"release", "evict:vanadis-chunk-1"},
			wantSessionID:   attemptConvID,
		},
		{
			name:            "VanadisChunkTerminalEvictsAfterReleaseAndPreservesSession",
			sessionKey:      "vanadis-chunk-2",
			script:          errScript("fatal build error"),
			wantKind:        AttemptKindTerminal,
			wantEvictedKeys: []string{"vanadis-chunk-2"},
			wantEvents:      []string{"release", "evict:vanadis-chunk-2"},
			wantSessionID:   "conv-vanadis-existing",
		},
		{
			name:            "VanadisChunkResumeSkipsEviction",
			sessionKey:      "vanadis-chunk-3",
			script:          replyScript(attemptYieldReply),
			wantKind:        AttemptKindResume,
			wantEvictedKeys: nil,
			wantEvents:      []string{"release"},
			wantSessionID:   attemptConvID,
		},
		{
			name:            "NonVanadisDispatchSkipsEviction",
			sessionKey:      "dispatch-regular-1",
			script:          replyScript("done"),
			wantKind:        AttemptKindSuccess,
			wantEvictedKeys: nil,
			wantEvents:      []string{"release"},
			wantSessionID:   attemptConvID,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			f := openStepDB(t, stepFixture{
				disps: []db.Dispatch{{
					ID:        "d1",
					Source:    "vanadis",
					SessionID: tc.sessionKey,
					Prompt:    "execute chunk",
					Status:    db.StatusProcessing,
				}},
			})
			require.NoError(t, f.store.SaveSessionID(ctx, tc.sessionKey, "conv-vanadis-existing"))

			sr := &scriptedAttemptRunner{scripts: []attemptScript{tc.script}}
			basePool := newTestRunnerAgentPool(WorkerPoolConfig{Store: f.store, RunnerFunc: sr.run}, nil)
			trackingPool := &evictTrackingPool{testRunnerAgentPool: basePool}
			pool := NewWorkerPool(WorkerPoolConfig{
				Store:       f.store,
				MaxAttempts: 1,
				ProcessPool: trackingPool,
			})

			res, err := pool.RunDispatchAttempt(ctx, AttemptInput{
				SessionKey: tc.sessionKey,
				TurnID:     "turn-" + tc.name,
				IDs:        []string{"d1"},
				Prep:       TurnPrep{Decision: TurnDecisionRun, Prompt: "execute chunk", SessionID: "conv-vanadis-existing"},
				Ordinal:    1,
			})
			require.NoError(t, err)
			assert.Equal(t, tc.wantKind, res.Kind)
			assert.Equal(t, tc.wantEvictedKeys, trackingPool.evictedKeys)
			assert.Equal(t, tc.wantEvents, trackingPool.events)

			gotSessionID, err := f.store.GetSessionID(ctx, tc.sessionKey)
			require.NoError(t, err)
			assert.Equal(t, tc.wantSessionID, gotSessionID)
		})
	}
}

func TestRunBurstAttempt_DiscordThreadSkipsVanadisEviction(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := openStepDB(t, stepFixture{
		msgs: []db.Message{stepMsg("a", db.StatusProcessing, 0, 0)},
	})

	sr := &scriptedAttemptRunner{scripts: []attemptScript{replyScript("hi there")}}
	basePool := newTestRunnerAgentPool(WorkerPoolConfig{Store: f.store, RunnerFunc: sr.run}, nil)
	trackingPool := &evictTrackingPool{testRunnerAgentPool: basePool}
	pool := NewWorkerPool(WorkerPoolConfig{
		Store:       f.store,
		MaxAttempts: 1,
		ProcessPool: trackingPool,
	})

	res, err := pool.RunBurstAttempt(ctx, AttemptInput{
		ThreadID: "thread-steps",
		TurnID:   "turn-discord-1",
		IDs:      []string{"a"},
		Prep:     TurnPrep{Decision: TurnDecisionRun, Prompt: "hello"},
		Ordinal:  1,
	})
	require.NoError(t, err)
	assert.Equal(t, AttemptKindSuccess, res.Kind)
	assert.Empty(t, trackingPool.evictedKeys)
	assert.Equal(t, []string{"release"}, trackingPool.events)
}

func TestRunBurstAttempt_PoolShutdownMidAttemptOnFinalOrdinalAborts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		errMsg string
	}{
		{name: "ChildKilled", errMsg: "signal: killed"},
		{name: "TransientError", errMsg: attemptTransientErr},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := openStepDB(t, stepFixture{msgs: []db.Message{stepMsg("a", db.StatusProcessing, 2, 0)}}).store
			parentCtx, parentCancel := context.WithCancel(context.Background())
			defer parentCancel()
			notices := &noticeRecorder{}
			sr := &scriptedAttemptRunner{
				scripts: []attemptScript{{action: "cancelParent", err: tc.errMsg}},
				cancel:  parentCancel,
			}
			pool := New(nil, WorkerPoolConfig{
				ParentContext:        parentCtx,
				Store:                store,
				MaxAttempts:          3,
				BackoffBase:          10e6,
				RetryDelayOverride:   250e6,
				ResolveChannelPolicy: func(string, string) config.ChannelPolicy { return config.ChannelPolicy{Mode: "thread"} },
				RunnerFunc:           sr.run,
				DeliveryFunc:         notices.deliver,
				NotifierFunc:         func(_, _, desc string) string { return "NOTICE: " + desc },
			})
			pool.Start()
			t.Cleanup(pool.Stop)

			reqCtx := context.Background()
			res, err := pool.RunBurstAttempt(reqCtx, AttemptInput{
				ThreadID: "thread-steps",
				TurnID:   "turn-shutdown-" + tc.name,
				IDs:      []string{"a"},
				Prep:     TurnPrep{Decision: TurnDecisionRun, Prompt: "answer the user"},
				Ordinal:  3,
			})

			assertAttemptErr(t, err, codeCanceled)
			assert.NoError(t, reqCtx.Err(), "request context must remain active")
			assert.Equal(t, AttemptKindAborted, res.Kind)
			assert.Equal(t, context.Canceled.Error(), res.Reason)
			assert.Equal(t, 1, sr.callCount())
			assertRows(t, store, rowA(db.StatusProcessing, "", 3, 0))
			assert.Empty(t, notices.all())
		})
	}
}

func TestRunBurstAttempt_PoolAlreadyShuttingDownAbortsWithoutRestartBump(t *testing.T) {
	t.Parallel()
	store := openStepDB(t, stepFixture{msgs: []db.Message{stepMsg("a", db.StatusProcessing, 1, 1)}}).store
	parentCtx, parentCancel := context.WithCancel(context.Background())
	parentCancel()
	notices := &noticeRecorder{}
	sr := &scriptedAttemptRunner{scripts: []attemptScript{replyScript("must not run")}}
	pool := New(nil, WorkerPoolConfig{
		ParentContext:        parentCtx,
		Store:                store,
		MaxAttempts:          3,
		BackoffBase:          10e6,
		RetryDelayOverride:   250e6,
		ResolveChannelPolicy: func(string, string) config.ChannelPolicy { return config.ChannelPolicy{Mode: "thread"} },
		RunnerFunc:           sr.run,
		DeliveryFunc:         notices.deliver,
		NotifierFunc:         func(_, _, desc string) string { return "NOTICE: " + desc },
	})
	pool.Start()
	t.Cleanup(pool.Stop)

	res, err := pool.RunBurstAttempt(context.Background(), AttemptInput{
		ThreadID:    "thread-steps",
		TurnID:      "turn-pre-shutdown",
		IDs:         []string{"a"},
		Prep:        TurnPrep{Decision: TurnDecisionRun, Prompt: "answer the user"},
		Ordinal:     1,
		AutoResumes: 1,
	})

	assertAttemptErr(t, err, codeCanceled)
	assert.Equal(t, AttemptKindAborted, res.Kind)
	assert.Equal(t, context.Canceled.Error(), res.Reason)
	assert.Equal(t, 1, res.AutoResumes)
	assert.Equal(t, 0, sr.callCount())
	assertRows(t, store, rowA(db.StatusProcessing, "", 1, 1))
	assert.Empty(t, notices.all())
}

type cancelParentSuccessLease struct {
	runner.SessionLease

	cancel context.CancelFunc
	reply  string
}

func (l *cancelParentSuccessLease) Execute(context.Context, *runner.TurnContext) (*runner.TurnResult, error) {
	l.cancel()
	return &runner.TurnResult{
		ConversationID: attemptConvID,
		Response:       l.reply,
	}, nil
}

type cancelParentSuccessPool struct {
	*testRunnerAgentPool

	cancel context.CancelFunc
	reply  string
}

func (p *cancelParentSuccessPool) AcquireLease(ctx context.Context, targetKey string) (runner.SessionLease, error) {
	lease, err := p.testRunnerAgentPool.AcquireLease(ctx, targetKey)
	if err != nil {
		return nil, err
	}
	return &cancelParentSuccessLease{SessionLease: lease, cancel: p.cancel, reply: p.reply}, nil
}

func TestRunBurstAttempt_PoolShutdownAfterSuccessPreservesReply(t *testing.T) {
	t.Parallel()
	store := openStepDB(t, stepFixture{msgs: []db.Message{stepMsg("a", db.StatusProcessing, 2, 0)}}).store
	parentCtx, parentCancel := context.WithCancel(context.Background())
	defer parentCancel()
	notices := &noticeRecorder{}
	basePool := newTestRunnerAgentPool(WorkerPoolConfig{Store: store}, nil)
	pool := New(nil, WorkerPoolConfig{
		ParentContext:        parentCtx,
		Store:                store,
		MaxAttempts:          3,
		BackoffBase:          10e6,
		RetryDelayOverride:   250e6,
		ProcessPool:          &cancelParentSuccessPool{testRunnerAgentPool: basePool, cancel: parentCancel, reply: "finished cleanly"},
		ResolveChannelPolicy: func(string, string) config.ChannelPolicy { return config.ChannelPolicy{Mode: "thread"} },
		DeliveryFunc:         notices.deliver,
		NotifierFunc:         func(_, _, desc string) string { return "NOTICE: " + desc },
	})
	pool.Start()
	t.Cleanup(pool.Stop)

	reqCtx := context.Background()
	res, err := pool.RunBurstAttempt(reqCtx, AttemptInput{
		ThreadID: "thread-steps",
		TurnID:   "turn-shutdown-after-success",
		IDs:      []string{"a"},
		Prep:     TurnPrep{Decision: TurnDecisionRun, Prompt: "answer the user"},
		Ordinal:  3,
	})

	require.NoError(t, err)
	assert.NoError(t, reqCtx.Err(), "request context must remain active")
	assert.ErrorIs(t, parentCtx.Err(), context.Canceled)
	assert.Equal(t, AttemptKindSuccess, res.Kind)
	assert.Equal(t, "finished cleanly", res.ResponseText)
	assertRows(t, store, rowA(db.StatusProcessing, "", 3, 0))
	assert.Empty(t, notices.all())
}
