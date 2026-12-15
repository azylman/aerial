package queue

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/delivery"
	"github.com/azylman/aerial/services/eri/pkg/metrics"
	"github.com/azylman/aerial/services/eri/pkg/runner"
	"github.com/azylman/aerial/services/eri/pkg/session"
)

type capacityBlipCase struct {
	name, runnerErr, wantFinalStatus, wantErrContains, wantDeliveryContains string
	maxAttempts, wantAttempts                                               int
	presetGlobalLockSec                                                     int64
	deliveryErr                                                             error
	checkGlobalLockZero, checkNoSchedules                                   bool
}

func runCapacityBlipCase(t *testing.T, tt capacityBlipCase) {
	t.Helper()
	store := testStore(t)
	tmpDir := t.TempDir()
	var mu sync.Mutex
	var attemptCount int
	var deliveredText string
	appCfg := config.NewFromData(&config.ConfigData{Channels: map[string]config.ChannelPolicy{"default": {Mode: "thread"}}})
	haroBus, getOneShots := newMockHaroOneShotBus(t)
	pool := New(appCfg, WorkerPoolConfig{
		SessionManager: session.New(tmpDir, tmpDir), Store: store, BackoffBase: 5 * time.Millisecond,
		RetryDelayOverride: 10 * time.Millisecond, MaxAttempts: tt.maxAttempts, EventBus: haroBus,
		RunnerFunc: func(ctx context.Context, agyBin, prompt, sessionID, apiKey, model string, timeoutMinutes int) (string, string, int, error) {
			mu.Lock()
			attemptCount++
			cur := attemptCount
			mu.Unlock()
			if cur == 1 {
				return "", tt.runnerErr, 1, errors.New("exit code 1")
			}
			return mockJSONResponse(uuid.New().String(), "Recovered on attempt 2!"), "", 0, nil
		},
		DeliveryFunc: func(s *discordgo.Session, channelID, text string) error {
			mu.Lock()
			deliveredText = text
			mu.Unlock()
			return tt.deliveryErr
		},
		TypingFunc: func(s *discordgo.Session, channelID string) func() { return func() {} },
	})
	pool.Start()
	defer pool.Stop()

	if tt.presetGlobalLockSec > 0 {
		pool.quotaLockedUntil.Store(time.Now().Add(time.Duration(tt.presetGlobalLockSec) * time.Second).Unix())
	}

	threadID, msgID := "thread-"+strings.ToLower(tt.name), "msg-"+strings.ToLower(tt.name)
	CacheDiscordChannel(&discordgo.Channel{ID: threadID, Type: discordgo.ChannelTypeGuildPublicThread, Name: threadID})
	msg := db.Message{ID: msgID, ThreadID: threadID, Content: "hello " + tt.name, Status: db.StatusPending}
	require.NoError(t, insertMessage(store, msg), "insertMessage failed")
	lt := runLiveBurst(context.Background(), pool, threadID, "turn-1", msgID)
	require.NoError(t, lt.err, "turn = %s, want no step error", lt.outcome)
	pool.Stop()

	mu.Lock()
	attempts, delivered := attemptCount, deliveredText
	mu.Unlock()
	require.Equal(t, tt.wantAttempts, attempts, "attempts")
	dbMsg, err := store.GetMessage(context.Background(), msgID)
	require.NoError(t, err, "GetMessage failed")
	assert.Equal(t, tt.wantFinalStatus, dbMsg.Status, "status")
	if tt.wantErrContains != "" {
		assert.Contains(t, dbMsg.ErrorMessage, tt.wantErrContains, "expected error")
	}
	if tt.wantDeliveryContains != "" {
		assert.Contains(t, delivered, tt.wantDeliveryContains, "expected delivery")
	}
	if tt.checkGlobalLockZero {
		assert.LessOrEqual(t, pool.quotaLockedUntil.Load(), int64(0), "expected quotaLockedUntil == 0")
	}
	if tt.checkNoSchedules {
		s := getOneShots(threadID)
		assert.Empty(t, s, "expected 0 schedules")
	}
}

func TestWorkerPool_CapacityBlipMatrix(t *testing.T) {
	t.Parallel()
	tests := []capacityBlipCase{
		{name: "LocalRetry_Success", maxAttempts: 2, runnerErr: "RESOURCE_EXHAUSTED (code 429): You have exhausted your capacity on this model. Your quota will reset after 0s.", wantAttempts: 2, wantFinalStatus: db.StatusCompleted, wantDeliveryContains: "Recovered on attempt 2!", checkGlobalLockZero: true},
		{name: "RateLimit503_RetryBackoff_Success", maxAttempts: 2, runnerErr: "503 Service Unavailable: high demand on model", wantAttempts: 2, wantFinalStatus: db.StatusCompleted, wantDeliveryContains: "Recovered on attempt 2!", checkGlobalLockZero: true},
		{name: "GenericTransient_RetryBackoff_Success", maxAttempts: 2, runnerErr: "transient connection reset", wantAttempts: 2, wantFinalStatus: db.StatusCompleted, wantDeliveryContains: "Recovered on attempt 2!", checkGlobalLockZero: true},
		{name: "Exhaustion_LocalFailure", maxAttempts: 1, runnerErr: "RESOURCE_EXHAUSTED (code 429): You have exhausted your capacity on this model. Your quota will reset after 0s.", wantAttempts: 1, wantFinalStatus: db.StatusFailed, wantErrContains: "[CAPACITY_EXHAUSTED", wantDeliveryContains: "capacity", checkGlobalLockZero: true, checkNoSchedules: true},
		{name: "WithoutCountdown_Fallback70s", maxAttempts: 1, runnerErr: "API error: RESOURCE_EXHAUSTED (code 429): You have exhausted your capacity on this model.", wantAttempts: 1, wantFinalStatus: db.StatusFailed, wantErrContains: "[CAPACITY_EXHAUSTED", wantDeliveryContains: "capacity", checkGlobalLockZero: true, checkNoSchedules: true},
		{name: "GlobalQuotaLockout_PreCheckFailFast", maxAttempts: 2, presetGlobalLockSec: 300, wantAttempts: 0, wantFinalStatus: db.StatusFailed, wantErrContains: "global quota pause active", wantDeliveryContains: "quota", deliveryErr: errors.New("discord delivery error"), checkNoSchedules: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runCapacityBlipCase(t, tt)
		})
	}
}

func TestWorkerPool_ProgressiveCapacityBackoff(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                 string
		attempt              int
		resetDur             time.Duration
		minFloor, maxCeiling time.Duration
	}{
		{name: "Attempt1_Floor30s", attempt: 1, resetDur: 0, minFloor: 30 * time.Second, maxCeiling: 33 * time.Second},
		{name: "Attempt2_Floor60s", attempt: 2, resetDur: 0, minFloor: 60 * time.Second, maxCeiling: 63 * time.Second},
		{name: "ResetDurOverride_75s", attempt: 1, resetDur: 75 * time.Second, minFloor: 75 * time.Second, maxCeiling: 78 * time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			for range 20 {
				d := calculateCapacityBackoff(tt.attempt, tt.resetDur)
				require.GreaterOrEqual(t, d, tt.minFloor, "backoff floor")
				require.LessOrEqual(t, d, tt.maxCeiling, "backoff ceiling")
			}
		})
	}
}

func TestDiscordTurnSink_Callbacks(t *testing.T) {
	t.Parallel()
	sink := newDiscordTurnSink(nil, nil)
	sink.OnTurnStarted()
	sink.OnThinking()
	sink.OnTextDelta("some text")
	sink.OnError(errors.New("test error"))
	res, err := sink.Wait(context.Background())
	require.NoError(t, err, "unexpected error")
	require.Equal(t, "some text", res.Response, "unexpected response")

	sinkNoDeltas := newDiscordTurnSink(nil, nil)
	expectedErr := errors.New("hard failure")
	sinkNoDeltas.OnError(expectedErr)
	_, err = sinkNoDeltas.Wait(context.Background())
	assert.ErrorIs(t, err, expectedErr)
}

func TestDiscordTurnSink_StatusUpdaterLifecycle(t *testing.T) {
	t.Parallel()
	updater := NewStatusUpdater(nil, "thread-123", true)
	updater.sendFunc = func(c, text string) (string, error) { return "msg-1", nil }
	updater.editFunc = func(c, m, text string) error { return nil }
	updater.deleteFunc = func(c, m string) error { return nil }
	defer updater.Stop()

	sink := newDiscordTurnSink(updater, nil)
	assertUpdater := func(step, wantPhase, wantTool, wantCmd string) {
		t.Helper()
		updater.mu.Lock()
		defer updater.mu.Unlock()
		assert.Equal(t, wantPhase, updater.phase, "[%s] phase", step)
		if wantTool != "" {
			assert.Equal(t, wantTool, updater.activeTool, "[%s] activeTool", step)
		}
		if wantCmd != "" {
			assert.Equal(t, wantCmd, updater.activeCommand, "[%s] activeCommand", step)
		}
	}

	sink.OnThinking()
	assertUpdater("thinking", "thinking", "", "")
	sink.OnToolCall(runner.ToolCall{Name: "run_command", Command: "echo"})
	assertUpdater("tool_call", "tool", "run_command", "echo")
	sink.OnToolCompleted(runner.ToolCall{Name: "run_command"}, "native", 100*time.Millisecond, "ok")
	assertUpdater("tool_completed", "thinking", "", "")
	sink.OnToolCall(runner.ToolCall{Name: "run_command", Command: "Build Go Binary"})
	assertUpdater("tool_summary", "tool", "run_command", "Build Go Binary")
	sink.OnToolCompleted(runner.ToolCall{Name: "run_command"}, "native", 100*time.Millisecond, "ok")
	assertUpdater("tool_summary_completed", "thinking", "", "")
	sink.OnToolCall(runner.ToolCall{Name: "invoke_subagent", Command: "Codebase Researcher"})
	assertUpdater("subagent_role", "tool", "invoke_subagent", "Codebase Researcher")
	sink.OnToolCompleted(runner.ToolCall{Name: "invoke_subagent"}, "native", 100*time.Millisecond, "ok")
	assertUpdater("subagent_completed", "thinking", "", "")
	sink.OnTextDelta("Streaming response token")
	assertUpdater("text_delta", "responding", "", "")
	sink.OnThinking()
	assertUpdater("thinking", "thinking", "", "")
	updater.mu.Lock()
	assert.Empty(t, updater.statusLine, "[step_text before tool call] statusLine")
	updater.mu.Unlock()
	sink.OnTextDelta("   \n\t  ")
	assertUpdater("whitespace_delta", "thinking", "", "")
	sink.OnToolCall(runner.ToolCall{Name: "get_me", Command: ""})
	assertUpdater("tool_call", "tool", "get_me", "")
	updater.mu.Lock()
	assert.Equal(t, "Streaming response token", updater.statusLine, "[step_text committed on tool call] statusLine")
	updater.mu.Unlock()
	sink.OnToolCompleted(runner.ToolCall{Name: "get_me"}, "github", 50*time.Millisecond, "error")
	assertUpdater("tool_error", "thinking", "", "")

	nilSink := newDiscordTurnSink(nil, nil)
	nilSink.OnThinking()
	nilSink.OnToolCall(runner.ToolCall{Name: "run_command", Command: "ls"})
	nilSink.OnToolCompleted(runner.ToolCall{Name: "run_command"}, "native", time.Millisecond, "ok")
	nilSink.OnTextDelta("delta")
	nilSink.OnSkillActivated("skill", "source")
}

func TestDiscordTurnSink_ChecklistUpdater(t *testing.T) {
	t.Parallel()

	client := newFakeCardClient()
	cu := NewChecklistUpdater("chan-1", nil, WithChecklistCardClient(client), WithChecklistCardKey("turn:t-sink"))
	defer cu.FlushAndStop(ChecklistOutcomeCompleted)

	sink := newDiscordTurnSink(nil, cu)
	assertState := func(label, wantStatus, wantFallback string, wantLatched bool) {
		t.Helper()
		cu.mu.Lock()
		gotStatus, gotFallback, gotLatched := cu.statusLine, cu.fallbackStatusLine, !cu.toolLatchUntil.IsZero()
		cu.mu.Unlock()
		assert.Equal(t, wantStatus, gotStatus, "%s: statusLine", label)
		assert.Equal(t, wantFallback, gotFallback, "%s: fallback", label)
		assert.Equal(t, wantLatched, gotLatched, "%s: latched", label)
	}

	// Pre-activation prose is buffered; pre-activation tool calls remain ignored.
	sink.OnTextDelta("Opening step prose")
	sink.OnToolCall(runner.ToolCall{ID: "pre-1", Name: "edit_file", Command: "app.go"})
	assertState("pre-activation", "Opening step prose", "", false)

	_, err := cu.Apply(ChecklistInput{Title: "Run checks", Steps: []string{"Step 1", "Step 2"}, Start: 1})
	require.NoError(t, err, "Apply error")
	initialUpsert, ok := client.lastUpsert()
	require.True(t, ok, "expected initial Apply() upsert")
	require.NotEmpty(t, initialUpsert.Steps, "expected initial Apply() upsert steps")
	require.Equal(t, "Opening step prose", initialUpsert.Steps[0].ProseLine, "expected initial Apply() upsert to include buffered prose")

	// Step text is buffered until the next parent tool call commits it.
	sink.OnTextDelta("Checking logs")
	assertState("before tool call", "Opening step prose", "", false)

	// Checklist self-calls commit buffered prose without setting fallbackStatusLine.
	sink.OnToolCall(runner.ToolCall{Name: "mcp_checklist_progress_checklist", Command: ""})
	sink.OnToolCall(runner.ToolCall{Name: "call_mcp_tool", Command: "progress_checklist"})
	assertState("self-call", "Checking logs", "", false)
	sink.OnThinking()
	assertState("idle thinking", "Checking logs", thinkingStatusLine, false)

	// Normal tool call sets fallbackStatusLine while preserving existing prose statusLine.
	sink.OnToolCall(runner.ToolCall{Name: "edit_file", Command: "/repo/app.go"})
	assertState("after OnToolCall", "Checking logs", "Editing `app.go`...", false)

	// Tool completion latches fallbackStatusLine with a non-zero latch deadline while preserving prose statusLine.
	sink.OnToolCompleted(runner.ToolCall{Name: "edit_file"}, "native", 10*time.Millisecond, "ok")
	assertState("after OnToolCompleted", "Checking logs", "Editing `app.go`...", true)

	// Parallel same-name calls match by call ID so completing the first keeps the second active.
	sink.OnToolCall(runner.ToolCall{ID: "r1", Name: "read_file", Command: "/repo/a.go"})
	sink.OnToolCall(runner.ToolCall{ID: "r2", Name: "read_file", Command: "/repo/b.go"})
	sink.OnToolCompleted(runner.ToolCall{Name: "mcp_checklist_progress_checklist"}, "checklist", 5*time.Millisecond, "ok")
	sink.OnToolCompleted(runner.ToolCall{ID: "r1", Name: "read_file"}, "native", 10*time.Millisecond, "ok")
	assertState("after first same-name parallel tool", "Checking logs", "Reading `b.go`...", false)
	sink.OnToolCompleted(runner.ToolCall{ID: "r2", Name: "read_file"}, "native", 10*time.Millisecond, "ok")
	assertState("after final same-name parallel tool", "Checking logs", "Reading `b.go`...", true)

	// MCP call completing under its canonical name does not evict a later native tool,
	// and a completion for a pre-activation tool does not evict unrelated active tools.
	sink.OnToolCall(runner.ToolCall{Name: "call_mcp_tool", Command: "get_me"})
	sink.OnToolCall(runner.ToolCall{Name: "run_command", Command: "go test"})
	sink.OnToolCompleted(runner.ToolCall{Name: "get_me"}, "github", 10*time.Millisecond, "ok")
	sink.OnToolCompleted(runner.ToolCall{ID: "pre-1", Name: "edit_file"}, "native", 10*time.Millisecond, "ok")
	assertState("after MCP + pre-activation completion", "Checking logs", "Executing `go test`...", false)
	sink.OnToolCompleted(runner.ToolCall{Name: "run_command"}, "native", 10*time.Millisecond, "ok")
	assertState("after run_command completed", "Checking logs", "Executing `go test`...", true)

	// Newer prose replaces the previous statusLine once committed by a tool call.
	sink.OnTextDelta("Running unit tests")
	sink.OnToolCall(runner.ToolCall{Name: "run_command", Command: "go test ./..."})
	assertState("after newer prose + tool call", "Running unit tests", "Executing `go test ./...`...", false)
}

func TestDeliverBurstResponse_FlushesChecklistBeforeDelivery(t *testing.T) {
	t.Parallel()

	var events []string
	var mu sync.Mutex
	client := &fakeCardClient{
		onUpsert: func(_ string, req cardwire.UpsertCardRequest) {
			mu.Lock()
			events = append(events, "checklist_upsert:"+strings.TrimPrefix(req.Header, "## "))
			mu.Unlock()
		},
	}
	cu := NewChecklistUpdater("thread-1", nil, WithChecklistCardClient(client), WithChecklistCardKey("turn:t-fin"))
	_, err := cu.Apply(ChecklistInput{Title: "Run checks", Steps: []string{"Step 1", "Step 2"}, Start: 1})
	require.NoError(t, err, "Apply error")

	pool := NewWorkerPool(WorkerPoolConfig{
		CardClient: client,
		DeliveryFunc: func(_ *discordgo.Session, _, msg string) error {
			mu.Lock()
			events = append(events, "reply:"+msg)
			mu.Unlock()
			return nil
		},
	})
	te := &turnExecution{
		pool:             pool,
		threadID:         "thread-1",
		checklistUpdater: cu,
		execStart:        time.Now(),
	}
	snap := te.pauseChecklist()
	// Subsequent stopIndicators must not overwrite the paused checklist with Interrupted.
	te.stopIndicators()

	require.NoError(t, pool.DeliverBurstResponse(context.Background(), DeliverRequest{
		ThreadID:     "thread-1",
		TurnID:       "t-fin",
		ResponseText: "All done!",
		Checklist:    snap,
	}))

	mu.Lock()
	defer mu.Unlock()
	require.GreaterOrEqual(t, len(events), 2, "expected checklist flush and reply events, got %v", events)
	last := events[len(events)-1]
	prev := events[len(events)-2]
	assert.Equal(t, "checklist_upsert:Run checks", prev, "expected checklist finalized as Run checks before reply, got %v", events)
	assert.Equal(t, "reply:All done!", last, "expected final reply last, got %v", events)
}

func TestSucceedAttempt_EmptyResponseFinalizesChecklistAsError(t *testing.T) {
	t.Parallel()

	client := newFakeCardClient()
	cu := NewChecklistUpdater("thread-1", nil, WithChecklistCardClient(client), WithChecklistCardKey("turn:t-empty"))
	_, err := cu.Apply(ChecklistInput{Title: "Run checks", Steps: []string{"Step 1", "Step 2"}, Start: 1})
	require.NoError(t, err, "Apply error")

	store := testStore(t)
	require.NoError(t, store.InsertMessage(context.Background(), db.Message{ID: "m-empty", ThreadID: "thread-1", Status: db.StatusProcessing}))
	pool := NewWorkerPool(WorkerPoolConfig{Store: store, CardClient: client})
	te := &turnExecution{
		pool:             pool,
		threadID:         "thread-1",
		checklistUpdater: cu,
		execStart:        time.Now(),
		burst:            []db.Message{{ID: "m-empty", ThreadID: "thread-1", Status: db.StatusProcessing}},
	}

	res, err := pool.succeedAttempt(context.Background(), store, te, burstSubject{pool: pool, ids: []string{"m-empty"}}, AttemptInput{ThreadID: "thread-1", TurnID: "t-empty", IDs: []string{"m-empty"}, Ordinal: 1}, []string{"m-empty"}, attemptOutcomeState{resp: &runner.AgyResponse{Response: "   "}}, AttemptResult{}, "test-model", 1)
	require.NoError(t, err)
	assert.Equal(t, AttemptKindTerminal, res.Kind)
	assert.Equal(t, "agent produced empty response", res.Reason)
	last, ok := client.lastUpsert()
	require.True(t, ok, "expected an empty-response checklist upsert")
	require.Equal(t, "## Run checks", last.Header, "empty-response checklist header")
}

func TestWorker_DualPool_YieldTrapFallback(t *testing.T) {
	t.Parallel()
	store := testStore(t)
	tmpHome, tempData := t.TempDir(), t.TempDir()
	sessID := "f1111111-2222-3333-4444-555555555555"
	sessDir := filepath.Join(tempData, "brain", sessID, ".system_generated", "logs")
	require.NoError(t, os.MkdirAll(sessDir, 0o755), "MkdirAll failed")
	require.NoError(t, os.WriteFile(filepath.Join(sessDir, "transcript.jsonl"), []byte(`{"step_index":0}`+"\n"), 0o644), "WriteFile failed")

	var turnCount atomic.Int32
	primarySpawner := newScriptedDaemonSpawner(sessID,
		"{\"event\":\"result\",\"result\":{\"status\":\"SUCCESS\",\"response\":\"waiting for bg task\",\"usage\":{\"total_tokens\":5}}}\n",
		"{\"event\":\"result\",\"result\":{\"status\":\"SUCCESS\",\"response\":\"all tasks done\",\"usage\":{\"total_tokens\":5}}}\n",
	)
	oldSpawn := primarySpawner.SpawnFn
	primarySpawner.SpawnFn = func(ctx context.Context, cfg runner.DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, runner.ProcessHandle, error) {
		inW, outR, errR, handle, err := oldSpawn(ctx, cfg)
		return inW, outR, errR, handle, err
	}
	primaryPool := runner.NewUnifiedProcessPool(runner.PoolConfig{Model: "gemini-3.7-pro"}, primarySpawner)
	defer primaryPool.Close()

	lowPool := runner.NewUnifiedProcessPool(runner.PoolConfig{Model: "gemini-3.8-flash-low"}, newScriptedDaemonSpawner("d1111111-2222-3333-4444-555555555555"))
	defer lowPool.Close()

	cfg := newTestConfig(func(d *config.ConfigData) { d.DataDir = tempData })
	threadID := "thread-yield-fallback"
	require.NoError(t, store.SaveSessionID(context.Background(), threadID, sessID), "SaveSessionID failed")

	taskDir := filepath.Join(tempData, "brain", "d1111111-2222-3333-4444-555555555555", ".system_generated", "tasks")
	require.NoError(t, os.MkdirAll(taskDir, 0o755), "MkdirAll failed")
	require.NoError(t, os.WriteFile(filepath.Join(taskDir, "bg-task-in-low-pool.log"), []byte("done"), 0o644), "WriteFile failed")

	pool := New(cfg, WorkerPoolConfig{
		ProcessPool: primaryPool, LowEffortProcessPool: lowPool,
		SessionManager: session.New(tmpHome, tempData), Store: store,
		OnMessageCompleted: func(msg db.Message, status string) {
			if status == db.StatusCompleted {
				turnCount.Add(1)
			}
		},
	})
	defer pool.Stop()

	ctx := context.Background()
	_, err := lowPool.GetOrCreate(ctx, threadID, "")
	require.NoError(t, err, "failed to create low daemon")

	msg := db.Message{ID: "msg-yield-fb-1", ThreadID: threadID, Content: "run command and wait", Status: db.StatusPending, CreatedAt: time.Now()}
	require.NoError(t, store.InsertMessage(ctx, msg), "InsertMessage failed")
	lt := runLiveBurst(ctx, pool, threadID, "turn-1", msg.ID)
	require.NoError(t, lt.err, "turn")
	require.Equal(t, OutcomeCompleted, lt.outcome, "turn outcome")
	assert.GreaterOrEqual(t, int(turnCount.Load()), 1, "expected auto-resumption from yield-trap detection")
}

type yieldTrapCase struct {
	name, threadID, sessionID, msgID, metricOutcome, metricSignature, expectDeliveredText, expectedSecondPrompt string
	maxYields                                                                                                   int
	expectInvocations                                                                                           int32
	verifyPromptsSeen                                                                                           bool
}

func runYieldTrapCase(t *testing.T, tc yieldTrapCase) {
	t.Helper()
	store := testStore(t)
	tmpHome := t.TempDir()
	var runnerInvocations atomic.Int32
	var promptsSeenMu, deliveredMu sync.Mutex
	var promptsSeen []string
	var deliveredText string

	sessMgr := session.New(tmpHome, "")
	sessDir, err := ensureTestSessionDir(sessMgr, tc.sessionID)
	require.NoError(t, err, "ensureTestSessionDir failed")
	require.NoError(t, os.MkdirAll(filepath.Join(sessDir, ".system_generated", "logs"), 0o755), "MkdirAll failed")
	require.NoError(t, os.WriteFile(filepath.Join(sessDir, ".system_generated", "logs", "transcript.jsonl"), []byte(`{"step_index":0}`+"\n"), 0o644), "WriteFile failed")
	now := time.Now()
	require.NoError(t, os.Chtimes(sessDir, now, now), "Chtimes failed")

	pool := NewWorkerPool(WorkerPoolConfig{
		SessionManager: sessMgr, Store: store, BackoffBase: 10 * time.Millisecond, MaxAttempts: 3,
		RunnerFunc: func(ctx context.Context, agyBin, prompt, sessionID, apiKey, model string, timeoutMinutes int) (string, string, int, error) {
			inv := runnerInvocations.Add(1)
			promptsSeenMu.Lock()
			promptsSeen = append(promptsSeen, prompt)
			promptsSeenMu.Unlock()
			if err := os.Chtimes(sessDir, time.Now(), time.Now()); err != nil {
				return "", "", 1, err
			}
			if int(inv) <= tc.maxYields {
				msg := fmt.Sprintf("Still waiting turn %d", inv)
				if tc.maxYields == 1 {
					msg = "Waiting on background task task-444"
				}
				return fmt.Sprintf(`{"conversation_id":%q,"status":"SUCCESS","response":%q,"usage":{"input_tokens":100,"output_tokens":25,"total_tokens":125}}`, tc.sessionID, msg), "terminating 1 background task(s) on exit\n", 0, nil
			}
			return fmt.Sprintf(`{"conversation_id":%q,"status":"SUCCESS","response":%q,"usage":{"input_tokens":150,"output_tokens":35,"total_tokens":185}}`, tc.sessionID, tc.expectDeliveredText), "", 0, nil
		},
		DeliveryFunc: func(s *discordgo.Session, channelID, text string) error {
			deliveredMu.Lock()
			deliveredText = text
			deliveredMu.Unlock()
			return nil
		},
		TypingFunc: func(s *discordgo.Session, channelID string) func() { return func() {} },
	})
	pool.Start()
	defer pool.Stop()

	msg := db.Message{ID: tc.msgID, ThreadID: tc.threadID, GuildID: "guild-1", AuthorID: "user-1", AuthorName: "test-user", Content: "Run task", Status: db.StatusPending, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}
	require.NoError(t, insertMessage(store, msg), "insertMessage failed")
	model := pool.GetRuntimeConfig()
	initialMetric := testutil.ToFloat64(metrics.YieldTrapEventsTotal.WithLabelValues(tc.metricOutcome, tc.metricSignature, model))
	lt := runLiveBurst(context.Background(), pool, tc.threadID, "turn-1", tc.msgID)
	require.NoError(t, lt.err, "turn")
	require.Equal(t, OutcomeCompleted, lt.outcome, "turn outcome")

	require.Equal(t, tc.expectInvocations, runnerInvocations.Load(), "invocations")
	if tc.verifyPromptsSeen {
		promptsSeenMu.Lock()
		seenCount := len(promptsSeen)
		secondPrompt := ""
		if seenCount > 1 {
			secondPrompt = promptsSeen[1]
		}
		promptsSeenMu.Unlock()
		assert.Equal(t, int(tc.expectInvocations), seenCount, "prompts count")
		assert.Equal(t, tc.expectedSecondPrompt, secondPrompt, "second prompt")
	}
	deliveredMu.Lock()
	finalText := deliveredText
	deliveredMu.Unlock()
	assert.Equal(t, tc.expectDeliveredText, finalText, "delivered")
	newMetric := testutil.ToFloat64(metrics.YieldTrapEventsTotal.WithLabelValues(tc.metricOutcome, tc.metricSignature, model))
	assert.Equal(t, initialMetric+1, newMetric, "metric delta = %.0f, want 1", newMetric-initialMetric)
}

func TestYieldTrap_Scenarios(t *testing.T) {
	tests := []yieldTrapCase{
		{
			name: "auto-resumption on stderr signature success", threadID: "thread-yield-auto", sessionID: "f2222222-3333-4444-5555-666666666666", msgID: "msg-yield-1",
			maxYields: 1, expectInvocations: 2, expectDeliveredText: "Job completed after resumption!", metricOutcome: "resumed", metricSignature: "stderr_signature", verifyPromptsSeen: true, expectedSecondPrompt: YieldTrapResumePrompt,
		},
		{
			name: "circuit breaker trips after max resumes", threadID: "thread-yield-cb", sessionID: "f3333333-4444-5555-6666-777777777777", msgID: "msg-circuit-1",
			maxYields: 99, expectInvocations: 3, expectDeliveredText: "Still waiting turn 3", metricOutcome: "circuit_breaker", metricSignature: "stderr_signature",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runYieldTrapCase(t, tc)
		})
	}
}

func TestWorker_DeliverFailureNotice_And_QuotaPause_Silent_TableDriven(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		silent       bool
		wantDelivery bool
	}{
		{"standard burst triggers delivery", false, true},
		{"silent burst suppresses delivery", true, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var deliveryCount int
			pool := &WorkerPool{
				cfg: WorkerPoolConfig{
					DeliveryFunc: func(s *discordgo.Session, channelID, text string) error {
						deliveryCount++
						return nil
					},
					NotifierFunc: func(agyBin, apiKey, desc string) string { return "notice: " + desc },
				},
			}
			var d *db.Dispatch
			if tc.silent {
				d = &db.Dispatch{ID: "d-silent", Source: "webhook"}
			}
			te := &turnExecution{
				pool:     pool,
				threadID: "1542423172400291873",
				dispatch: d,
				burst: []db.Message{
					{
						ID: "msg-1",
					},
				},
			}

			te.deliverFailureNotice("agy", "key", "fatal error", "stderr", "prefix", "test")
			if tc.wantDelivery {
				assert.NotZero(t, deliveryCount, "expected delivery for non-silent turn")
			}
			if !tc.wantDelivery {
				assert.Zero(t, deliveryCount, "expected zero delivery for silent turn")
			}
		})
	}
}

func TestWorker_GlobalQuotaLockout_SilentAndDeliveryTarget_TableDriven(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		threadID       string
		channelID      string
		silent         bool
		wantDelivered  bool
		wantTargetChan string
	}{
		{
			name:           "silent turn hitting global quota lockout suppresses quota message",
			threadID:       "1542423172400291873",
			channelID:      "1542423172400291873",
			silent:         true,
			wantDelivered:  false,
			wantTargetChan: "",
		},
		{
			name:           "non-silent turn hitting global quota lockout delivers to deliveryTargetID snowflake",
			threadID:       "1542423172400291873",
			channelID:      "1542423172400291873",
			silent:         false,
			wantDelivered:  true,
			wantTargetChan: "1542423172400291873",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var deliveredMu sync.Mutex
			var deliveredTo string
			var deliveredText string

			store := testStore(t)
			pool := New(config.NewFromData(&config.ConfigData{}), WorkerPoolConfig{
				Store: store,
				DeliveryFunc: func(s *discordgo.Session, channelID, text string) error {
					deliveredMu.Lock()
					deliveredTo = channelID
					deliveredText = text
					deliveredMu.Unlock()
					return nil
				},
			})
			pool.quotaLockedUntil.Store(time.Now().Add(10 * time.Minute).Unix())

			msg := db.Message{
				ID:        "msg-quota-lockout",
				ThreadID:  tc.threadID,
				Content:   "execute prompt",
				Status:    db.StatusProcessing,
				ChannelID: tc.channelID,
			}
			require.NoError(t, store.InsertMessage(context.Background(), msg), "InsertMessage failed")

			var d *db.Dispatch
			if tc.silent {
				d = &db.Dispatch{ID: "d-silent", Source: "webhook"}
			}

			te := &turnExecution{
				pool:        pool,
				threadID:    tc.threadID,
				triggerType: "http",
				dispatch:    d,
				burst:       []db.Message{msg},
				execStart:   time.Now().UTC(),
				turnPrompt:  "execute prompt",
				stopTyping:  func() {},
			}

			require.True(t, te.checkGlobalQuotaLockout("", pool.GetRuntimeConfig()), "checkGlobalQuotaLockout = false, want true while the global lockout is active")

			deliveredMu.Lock()
			wasDelivered := deliveredTo != ""
			gotTarget, gotText := deliveredTo, deliveredText
			deliveredMu.Unlock()

			require.Equal(t, tc.wantDelivered, wasDelivered, "wasDelivered (text=%q)", gotText)
			if tc.wantDelivered {
				require.Equal(t, tc.wantTargetChan, gotTarget, "deliveredTo")
			}
		})
	}
}

type customSessionTargetCase struct {
	name           string
	threadID       string
	channelID      string
	silent         bool
	wantDelivered  bool
	wantTargetChan string
}

func assertCustomSessionDeliveryTelemetry(t *testing.T, tc customSessionTargetCase, store db.Store) {
	t.Helper()
	if tc.silent {
		disp, err := store.GetDispatch(context.Background(), "d-silent")
		require.NoError(t, err, "failed to get dispatch")
		require.NotNil(t, disp, "failed to get dispatch")
		assert.GreaterOrEqual(t, disp.DurationMs, int64(0), "duration_ms on dispatch")
		assert.Equal(t, 60, disp.InputTokens, "input_tokens on dispatch")
		assert.Equal(t, 30, disp.OutputTokens, "output_tokens on dispatch")
		assert.Equal(t, 6, disp.ThinkingTokens, "thinking_tokens on dispatch")
		assert.Equal(t, 3, disp.CacheReadTokens, "cache_read_tokens on dispatch")
		assert.Equal(t, 99, disp.TotalTokens, "total_tokens on dispatch")
		return
	}
	m, err := store.GetMessage(context.Background(), "msg-succ")
	require.NoError(t, err, "failed to get message")
	require.NotNil(t, m, "failed to get message")
	assert.GreaterOrEqual(t, m.DurationMs, int64(0), "duration_ms on message")
	assert.Equal(t, 60, m.InputTokens, "input_tokens on message")
	assert.Equal(t, 30, m.OutputTokens, "output_tokens on message")
	assert.Equal(t, 6, m.ThinkingTokens, "thinking_tokens on message")
	assert.Equal(t, 3, m.CacheReadTokens, "cache_read_tokens on message")
	assert.Equal(t, 99, m.TotalTokens, "total_tokens on message")
}

func runCustomSessionTargetCase(t *testing.T, tc customSessionTargetCase) {
	t.Helper()
	var deliveredTo string
	store := testStore(t)
	pool := New(config.NewFromData(&config.ConfigData{}), WorkerPoolConfig{
		Store: store,
		DeliveryFunc: func(s *discordgo.Session, channelID, text string) error {
			deliveredTo = channelID
			return nil
		},
	})

	msg := db.Message{
		ID:        "msg-succ",
		ThreadID:  tc.threadID,
		Status:    db.StatusProcessing,
		ChannelID: tc.channelID,
	}
	require.NoError(t, store.InsertMessage(context.Background(), msg), "InsertMessage failed")

	var d *db.Dispatch
	if tc.silent {
		d = &db.Dispatch{ID: "d-silent", Source: "webhook", Status: db.StatusProcessing}
		_, err := store.InsertDispatch(context.Background(), *d)
		require.NoError(t, err, "InsertDispatch failed")
	}

	te := &turnExecution{
		pool:        pool,
		threadID:    tc.threadID,
		triggerType: "http",
		dispatch:    d,
		burst:       []db.Message{msg},
		execStart:   time.Now().UTC(),
		stopTyping:  func() {},
	}

	resp := &runner.AgyResponse{
		Response: "Task completed successfully",
		Usage: runner.TokenUsage{
			InputTokens:     50,
			OutputTokens:    25,
			ThinkingTokens:  5,
			CacheReadTokens: 2,
			TotalTokens:     82,
		},
	}
	accumulated := runner.TokenUsage{
		InputTokens:     10,
		OutputTokens:    5,
		ThinkingTokens:  1,
		CacheReadTokens: 1,
		TotalTokens:     17,
	}
	var subj attemptSubject = burstSubject{pool: pool, ids: []string{msg.ID}}
	ids := []string{msg.ID}
	if tc.silent {
		subj = dispatchSubject{pool: pool, ids: []string{d.ID}}
		ids = []string{d.ID}
	}
	res, err := pool.succeedAttempt(context.Background(), store, te, subj, AttemptInput{ThreadID: tc.threadID, TurnID: "turn-custom", IDs: ids, Ordinal: 1, Usage: accumulated}, ids, attemptOutcomeState{resp: resp}, AttemptResult{}, "test-model", 1)
	require.NoError(t, err)
	assert.Equal(t, AttemptKindSuccess, res.Kind)
	assert.Equal(t, tc.wantDelivered, res.NeedsDelivery)
	if res.NeedsDelivery {
		require.NoError(t, pool.DeliverBurstResponse(context.Background(), DeliverRequest{
			ThreadID:     tc.threadID,
			TurnID:       "turn-custom",
			IDs:          ids,
			SessionID:    res.SessionID,
			ResponseText: res.ResponseText,
			RawResponse:  res.RawResponse,
		}))
	}
	summary := AttemptSummary{
		TurnID:       "turn-custom",
		Outcome:      OutcomeCompleted,
		ResponseText: res.ResponseText,
		SessionID:    res.SessionID,
		DurationMs:   res.Telemetry.DurationMs,
		Usage:        res.Telemetry.Usage,
	}
	if tc.silent {
		require.NoError(t, pool.RecordDispatchOutcome(context.Background(), ids, summary))
	} else {
		require.NoError(t, pool.RecordBurstOutcome(context.Background(), ids, summary))
	}
	if tc.wantDelivered {
		require.Equal(t, tc.wantTargetChan, deliveredTo, "deliveredTo")
	}
	if !tc.wantDelivered {
		require.Empty(t, deliveredTo, "deliveredTo")
	}

	assertCustomSessionDeliveryTelemetry(t, tc, store)
}

func TestWorker_DeliverSuccessAndFinalize_CustomSessionTarget_TableDriven(t *testing.T) {
	t.Parallel()
	tests := []customSessionTargetCase{
		{
			name:           "custom session non-silent delivers to snowflake channelID",
			threadID:       "1542423172400291873",
			channelID:      "1542423172400291873",
			silent:         false,
			wantDelivered:  true,
			wantTargetChan: "1542423172400291873",
		},
		{
			name:           "custom session silent suppresses delivery",
			threadID:       "1542423172400291873",
			channelID:      "1542423172400291873",
			silent:         true,
			wantDelivered:  false,
			wantTargetChan: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runCustomSessionTargetCase(t, tc)
		})
	}
}

func TestTurnExecution_InlineReplyOnNewerMessages(t *testing.T) {
	t.Parallel()
	const chanID = "1542423172400291873"
	tests := []struct {
		name      string
		threadID  string
		burst     []db.Message
		stored    []db.Message
		wantReply string
	}{
		{
			name:      "no newer messages sends plain message without reply reference",
			threadID:  chanID,
			burst:     []db.Message{{ID: "100000000000000001", ThreadID: chanID, AuthorID: "u1"}},
			stored:    []db.Message{{ID: "100000000000000001", ThreadID: chanID, AuthorID: "u1"}},
			wantReply: "",
		},
		{
			name:      "newer discord message in store attaches reply reference to trigger message",
			threadID:  chanID,
			burst:     []db.Message{{ID: "100000000000000001", ThreadID: chanID, AuthorID: "u1"}},
			stored:    []db.Message{{ID: "100000000000000001", ThreadID: chanID, AuthorID: "u1"}, {ID: "100000000000000002", ThreadID: chanID, AuthorID: "u2"}},
			wantReply: "100000000000000001",
		},
		{
			name:      "longer numeric snowflake in store compares greater",
			threadID:  chanID,
			burst:     []db.Message{{ID: "999999999999999999", ThreadID: chanID, AuthorID: "u1"}},
			stored:    []db.Message{{ID: "1000000000000000002", ThreadID: chanID, AuthorID: "u2"}},
			wantReply: "999999999999999999",
		},
		{
			name:      "shorter numeric snowflake in store compares smaller",
			threadID:  chanID,
			burst:     []db.Message{{ID: "100000000000000001", ThreadID: chanID, AuthorID: "u1"}},
			stored:    []db.Message{{ID: "99999999999999999", ThreadID: chanID, AuthorID: "u2"}},
			wantReply: "",
		},
		{
			name:      "thread starter message matching deliveryTarget is guarded against cross-channel reference",
			threadID:  chanID,
			burst:     []db.Message{{ID: chanID, ThreadID: chanID, AuthorID: "u1"}},
			stored:    []db.Message{{ID: "9999999999999999999", ThreadID: chanID, AuthorID: "u2"}},
			wantReply: "",
		},
		{
			name:      "cross-channel trigger message is guarded against invalid reference",
			threadID:  chanID,
			burst:     []db.Message{{ID: "100000000000000001", ThreadID: chanID, ChannelID: "999999999999999999", AuthorID: "u1"}},
			stored:    []db.Message{{ID: "100000000000000002", ThreadID: chanID, AuthorID: "u2"}},
			wantReply: "",
		},
		{
			name:      "http-client trigger or non-discord newer message does not attach reply reference",
			threadID:  chanID,
			burst:     []db.Message{{ID: "100000000000000001", ThreadID: chanID, AuthorID: "u1"}},
			stored:    []db.Message{{ID: "100000000000000002", ThreadID: chanID, AuthorID: "http-client"}, {ID: "non-snowflake", ThreadID: chanID, AuthorID: "u2"}},
			wantReply: "",
		},
		{
			name:      "http-client burst without discord trigger returns empty reply reference",
			threadID:  chanID,
			burst:     []db.Message{{ID: "uuid-msg-1", ThreadID: chanID, AuthorID: "http-client"}},
			stored:    []db.Message{{ID: "100000000000000002", ThreadID: chanID, AuthorID: "u2"}},
			wantReply: "",
		},
		{
			name:      "coalesced multi-message burst replies to last discord message in burst",
			threadID:  chanID,
			burst:     []db.Message{{ID: "100000000000000001", ThreadID: chanID, AuthorID: "u1"}, {ID: "100000000000000002", ThreadID: chanID, AuthorID: "u1"}},
			stored:    []db.Message{{ID: "100000000000000003", ThreadID: chanID, AuthorID: "u2"}},
			wantReply: "100000000000000002",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := testStore(t)
			inserted := make(map[string]bool)
			var burstIDs []string
			for i, m := range tc.burst {
				burstIDs = append(burstIDs, m.ID)
				if !inserted[m.ID] {
					m.CreatedAt = time.Now().UTC().Add(time.Duration(i) * time.Second)
					require.NoError(t, store.InsertMessage(context.Background(), m), "InsertMessage burst failed")
					inserted[m.ID] = true
				}
			}
			for i, m := range tc.stored {
				if !inserted[m.ID] {
					m.CreatedAt = time.Now().UTC().Add(time.Duration(len(tc.burst)+i) * time.Second)
					require.NoError(t, store.InsertMessage(context.Background(), m), "InsertMessage failed")
					inserted[m.ID] = true
				}
			}
			var gotReplyTo string
			pool := New(config.NewFromData(&config.ConfigData{}), WorkerPoolConfig{
				Store: store,
				ReplyDeliveryWithAttachmentsFunc: func(s *discordgo.Session, channelID, text string, attachments []*delivery.Attachment, replyToMessageID string) error {
					gotReplyTo = replyToMessageID
					return nil
				},
			})
			defer pool.Stop()

			require.NoError(t, pool.DeliverBurstResponse(context.Background(), DeliverRequest{
				ThreadID:     tc.threadID,
				TurnID:       "turn-reply",
				IDs:          burstIDs,
				ResponseText: "completed output",
			}))
			assert.Equal(t, tc.wantReply, gotReplyTo, "gotReplyTo")
		})
	}
}

func TestTurnExecution_IsQuotaRetry(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		te   *turnExecution
		want bool
	}{
		{
			name: "burst message has quota retry prefix",
			te: &turnExecution{
				burst: []db.Message{{Content: "[QUOTA_RETRY] please continue"}},
			},
			want: true,
		},
		{
			name: "burst message without quota retry",
			te: &turnExecution{
				burst: []db.Message{{Content: "normal message"}},
			},
			want: false,
		},
		{
			name: "dispatch prompt has quota retry",
			te: &turnExecution{
				dispatch: &db.Dispatch{Prompt: "[QUOTA_RETRY] background retry"},
			},
			want: true,
		},
		{
			name: "dispatch prompt without quota retry",
			te: &turnExecution{
				dispatch: &db.Dispatch{Prompt: "normal background task"},
			},
			want: false,
		},
		{
			name: "turnPrompt has quota retry with no burst or dispatch",
			te: &turnExecution{
				turnPrompt: "[QUOTA_RETRY] fallback prompt",
			},
			want: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, tc.te.isQuotaRetry(), "isQuotaRetry()")
		})
	}
}

func TestIsRateLimitError_ExtendedClaudeKeywords(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		errDetail string
		extraStrs []string
		want      bool
	}{
		{name: "ClaudeRateLimit", errDetail: "rate_limit: request throttled", want: true},
		{name: "ClaudeUsageLimit", errDetail: "You have reached your usage limit", want: true},
		{name: "ClaudeYouveHitYourLimit", errDetail: "you've hit your limit for today", want: true},
		{name: "ClaudeYouveHitYourLimitCurly", errDetail: "you’ve hit your limit for today", want: true},
		{name: "ExtraStrsContainsRateLimit", errDetail: "upstream error", extraStrs: []string{"rate_limit"}, want: true},
		{name: "ExtraStrsContainsUsageLimit", errDetail: "request failed", extraStrs: []string{"server error", "usage limit reached"}, want: true},
		{name: "ExtraStrsContainsYouveHitYour", errDetail: "failed", extraStrs: []string{"you've hit your limit"}, want: true},
		{name: "ExtraStrsContainsYouveHitYourCurly", errDetail: "failed", extraStrs: []string{"you’ve hit your limit"}, want: true},
		{name: "ResourceExhausted", errDetail: "RESOURCE_EXHAUSTED", want: true},
		{name: "Code429", errDetail: "HTTP 429 Too Many Requests", want: true},
		{name: "DiskQuotaExceeded", errDetail: "write error: disk quota exceeded", want: false},
		{name: "GenericError", errDetail: "syntax error in file.go", want: false},
		{name: "EmptyString", errDetail: "", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, isRateLimitError(tc.errDetail, tc.extraStrs...), "isRateLimitError(%q, %v)", tc.errDetail, tc.extraStrs)
		})
	}
}

func TestShouldReplaceWithTranscriptError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		currentErr    string
		currentStderr string
		transcriptErr string
		want          bool
	}{
		{
			name:          "EmptyTranscriptError",
			currentErr:    "exit status 1",
			currentStderr: "unknown error",
			transcriptErr: "",
			want:          false,
		},
		{
			name:          "NonQuotaCurrent_ToolErrorTranscript",
			currentErr:    "exit status 1",
			currentStderr: "command failed",
			transcriptErr: "tool execution failed: command not found",
			want:          true,
		},
		{
			name:          "NonQuotaCurrent_QuotaTranscript",
			currentErr:    "exit status 1",
			currentStderr: "command failed",
			transcriptErr: "RESOURCE_EXHAUSTED: Google Gemini API quota reached. resets in 30m.",
			want:          true,
		},
		{
			name:          "QuotaCurrent_ToolErrorTranscript_ProtectsActiveQuotaPause",
			currentErr:    "claude synthetic reply (error=rate_limit): You've hit your usage limit. Resets 3:00 PM (America/Los_Angeles)",
			currentStderr: "",
			transcriptErr: "tool execution failed: command not found",
			want:          false,
		},
		{
			name:          "QuotaCurrentInStderr_GenericTranscript_ProtectsActiveQuotaPause",
			currentErr:    "exit status 1",
			currentStderr: "RESOURCE_EXHAUSTED: Google Gemini API quota reached. resets in 30m.",
			transcriptErr: "exit status 127",
			want:          false,
		},
		{
			name:          "BareQuotaCurrent_ExactQuotaTranscript_UpgradesResetDuration",
			currentErr:    "rate_limit: You've hit your usage limit",
			currentStderr: "",
			transcriptErr: "claude synthetic reply (error=rate_limit): You've hit your usage limit. Resets 3:00 PM (America/Los_Angeles)",
			want:          true,
		},
		{
			name:          "BareQuotaCurrent_ExactResetInTranscript_UpgradesResetDuration",
			currentErr:    "rate_limit: You've hit your usage limit",
			currentStderr: "",
			transcriptErr: "RESOURCE_EXHAUSTED: quota reached. resets in 45m.",
			want:          true,
		},
		{
			name:          "ExactQuotaCurrent_BareQuotaTranscript_PreservesExactDuration",
			currentErr:    "claude synthetic reply (error=rate_limit): You've hit your usage limit. Resets 3:00 PM (America/Los_Angeles)",
			currentStderr: "",
			transcriptErr: "rate_limit: You've hit your usage limit",
			want:          false,
		},
		{
			name:          "ExactQuotaCurrent_ExactQuotaTranscript_PermitsReplacement",
			currentErr:    "RESOURCE_EXHAUSTED: quota reached. resets in 10m.",
			currentStderr: "",
			transcriptErr: "RESOURCE_EXHAUSTED: quota reached. resets in 5m.",
			want:          true,
		},
		{
			name:          "BareQuotaCurrent_BareQuotaTranscript_PermitsReplacement",
			currentErr:    "rate_limit: You've hit your usage limit",
			currentStderr: "",
			transcriptErr: "rate_limit: You've hit your usage limit",
			want:          true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, shouldReplaceWithTranscriptError(tc.currentErr, tc.currentStderr, tc.transcriptErr), "shouldReplaceWithTranscriptError(%q, %q, %q)", tc.currentErr, tc.currentStderr, tc.transcriptErr)
		})
	}
}

func TestTurnExecution_ResolveTurnOutcome_TranscriptGuard(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                 string
		execErr              error
		turnStderr           string
		transcriptErr        string
		wantOutcomeErrDetail string
		wantStderr           string
	}{
		{
			name:                 "NonQuota_ReplacedByTranscriptError",
			execErr:              errors.New("exit status 1"),
			turnStderr:           "command failed",
			transcriptErr:        "tool execution error: file not found",
			wantOutcomeErrDetail: "tool execution error: file not found",
			wantStderr:           "tool execution error: file not found",
		},
		{
			name:                 "QuotaWithExactDuration_NotDowngradedByToolError",
			execErr:              errors.New("claude synthetic reply (error=rate_limit): You've hit your usage limit. Resets 3:00 PM (America/Los_Angeles)"),
			turnStderr:           "",
			transcriptErr:        "tool execution error: file not found",
			wantOutcomeErrDetail: "claude synthetic reply (error=rate_limit): You've hit your usage limit. Resets 3:00 PM (America/Los_Angeles)",
			wantStderr:           "",
		},
		{
			name:                 "BareQuota_UpgradedByExactTranscriptError",
			execErr:              errors.New("rate_limit: You've hit your usage limit"),
			turnStderr:           "",
			transcriptErr:        "claude synthetic reply (error=rate_limit): You've hit your usage limit. Resets 3:00 PM (America/Los_Angeles)",
			wantOutcomeErrDetail: "claude synthetic reply (error=rate_limit): You've hit your usage limit. Resets 3:00 PM (America/Los_Angeles)",
			wantStderr:           "claude synthetic reply (error=rate_limit): You've hit your usage limit. Resets 3:00 PM (America/Los_Angeles)",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sessID := uuid.New().String()
			tempHome, tempData := t.TempDir(), t.TempDir()
			sessMgr := session.New(tempHome, tempData)
			sessDir := filepath.Join(tempData, "brain", sessID, ".system_generated", "logs")
			require.NoError(t, os.MkdirAll(sessDir, 0o755), "MkdirAll failed")
			if tc.transcriptErr != "" {
				require.NoError(t, os.WriteFile(filepath.Join(sessDir, "transcript.jsonl"), []byte(fmt.Sprintf(`{"step_index":1,"source":"MODEL","type":"ERROR_MESSAGE","status":"ERROR","content":%q,"created_at":%q}`+"\n", tc.transcriptErr, time.Now().UTC().Format(time.RFC3339))), 0o644), "WriteFile failed")
			}
			pool := New(config.NewFromData(&config.ConfigData{}), WorkerPoolConfig{
				SessionManager: sessMgr,
			})
			defer pool.Stop()

			te := &turnExecution{
				pool:             pool,
				currentSessionID: sessID,
				execStart:        time.Now().Add(-time.Minute),
			}
			turnRes := &runner.TurnResult{Stderr: tc.turnStderr}
			outcome, stderr := te.resolveTurnOutcome(context.Background(), turnRes, tc.execErr)
			assert.Equal(t, tc.wantOutcomeErrDetail, outcome.ErrorDetail, "outcome.ErrorDetail")
			assert.Equal(t, tc.wantStderr, stderr, "stderr")
		})
	}
}

func TestTurnExecution_EnrichFailureFromTranscript_TranscriptGuard(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		initialErr    string
		initialStderr string
		transcriptErr string
		wantErrDetail string
		wantStderr    string
	}{
		{
			name:          "NonQuota_EnrichedFromTranscript",
			initialErr:    "exit status 1",
			initialStderr: "command failed",
			transcriptErr: "tool execution failed: command not found",
			wantErrDetail: "tool execution failed: command not found",
			wantStderr:    "tool execution failed: command not found",
		},
		{
			name:          "QuotaExact_ProtectedFromDowngrade",
			initialErr:    "claude synthetic reply (error=rate_limit): You've hit your usage limit. Resets 3:00 PM (America/Los_Angeles)",
			initialStderr: "original stderr",
			transcriptErr: "tool execution failed: command not found",
			wantErrDetail: "claude synthetic reply (error=rate_limit): You've hit your usage limit. Resets 3:00 PM (America/Los_Angeles)",
			wantStderr:    "original stderr",
		},
		{
			name:          "BareQuota_UpgradedFromTranscript",
			initialErr:    "rate_limit: You've hit your usage limit",
			initialStderr: "bare quota",
			transcriptErr: "claude synthetic reply (error=rate_limit): You've hit your usage limit. Resets 3:00 PM (America/Los_Angeles)",
			wantErrDetail: "claude synthetic reply (error=rate_limit): You've hit your usage limit. Resets 3:00 PM (America/Los_Angeles)",
			wantStderr:    "claude synthetic reply (error=rate_limit): You've hit your usage limit. Resets 3:00 PM (America/Los_Angeles)",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sessID := uuid.New().String()
			tempHome, tempData := t.TempDir(), t.TempDir()
			sessMgr := session.New(tempHome, tempData)
			sessDir := filepath.Join(tempData, "brain", sessID, ".system_generated", "logs")
			require.NoError(t, os.MkdirAll(sessDir, 0o755), "MkdirAll failed")
			if tc.transcriptErr != "" {
				require.NoError(t, os.WriteFile(filepath.Join(sessDir, "transcript.jsonl"), []byte(fmt.Sprintf(`{"step_index":1,"source":"MODEL","type":"ERROR_MESSAGE","status":"ERROR","content":%q,"created_at":%q}`+"\n", tc.transcriptErr, time.Now().UTC().Format(time.RFC3339))), 0o644), "WriteFile failed")
			}
			pool := New(config.NewFromData(&config.ConfigData{}), WorkerPoolConfig{
				SessionManager: sessMgr,
			})
			defer pool.Stop()

			te := &turnExecution{
				pool:             pool,
				currentSessionID: sessID,
				execStart:        time.Now().Add(-time.Minute),
			}
			outcome := runner.TurnOutcome{
				SessionID:   sessID,
				ErrorDetail: tc.initialErr,
			}
			gotErrDetail, gotStderr := te.enrichFailureFromTranscript(outcome, "", tc.initialStderr, false)
			assert.Equal(t, tc.wantErrDetail, gotErrDetail, "gotErrDetail")
			assert.Equal(t, tc.wantStderr, gotStderr, "gotStderr")
		})
	}
}

func TestIsRetryableDeliveryError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil error is not retryable", err: nil, want: false},
		{name: "generic network error is retryable", err: errors.New("simulated discord delivery error"), want: true},
		{name: "partial chunk send error retries with nonce deduplication", err: errors.New("failed to send message chunk 1: network timeout"), want: true},
		{name: "permanent client 403 error does not retry", err: &discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusForbidden}}, want: false},
		{name: "nil discord session does not retry", err: errors.New("discord session is nil"), want: false},
		{name: "transient 429 rate limit retries", err: &discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusTooManyRequests}}, want: true},
		{name: "transient 502 gateway error retries", err: &discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusBadGateway}}, want: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, isRetryableDeliveryError(tc.err))
		})
	}
}

func TestAttemptSummary_TelemetryWithTurnID(t *testing.T) {
	t.Parallel()
	s := AttemptSummary{TurnID: "turn-abc"}
	telem := s.telemetry()
	require.Len(t, telem, 1, "expected 1 telemetry entry")
	assert.Equal(t, "turn-abc", telem[0].TurnID, "telemetry turn_id")

	sZero := AttemptSummary{}
	assert.Nil(t, sZero.telemetry(), "expected nil telemetry for empty summary")
}

func TestTurnExecution_TurnTelemetryWithTurnID(t *testing.T) {
	t.Parallel()
	te := &turnExecution{turnID: "turn-xyz"}
	telem := te.turnTelemetry()
	require.Len(t, telem, 1, "expected 1 telemetry entry")
	assert.Equal(t, "turn-xyz", telem[0].TurnID, "telemetry turn_id")

	teEmpty := &turnExecution{}
	assert.Nil(t, teEmpty.turnTelemetry(), "expected nil telemetry for empty turnExecution")
}

func TestBrainSessionDir(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		dataDir   string
		sessionID string
		want      string
	}{
		{name: "session under data dir", dataDir: "/data", sessionID: "sess-1", want: "/data/brain/sess-1"},
		{name: "no session uses brain root", dataDir: "/data", sessionID: "", want: "/data/brain"},
		{name: "empty data dir", dataDir: "", sessionID: "sess-1", want: ""},
		{name: "relative data dir", dataDir: "data", sessionID: "sess-1", want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, brainSessionDir(tc.dataDir, tc.sessionID), "brainSessionDir")
		})
	}
}
