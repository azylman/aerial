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

	"github.com/azylman/aerial/pkg/eriwire"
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
	if err := insertMessage(store, msg); err != nil {
		t.Fatalf("insertMessage failed: %v", err)
	}
	if lt := runLiveBurst(context.Background(), pool, threadID, "turn-1", msgID); lt.err != nil {
		t.Fatalf("turn = (%s, %v), want no step error", lt.outcome, lt.err)
	}
	pool.Stop()

	mu.Lock()
	attempts, delivered := attemptCount, deliveredText
	mu.Unlock()
	if attempts != tt.wantAttempts {
		t.Fatalf("attempts = %d, want %d", attempts, tt.wantAttempts)
	}
	dbMsg, err := store.GetMessage(context.Background(), msgID)
	if err != nil {
		t.Fatalf("GetMessage failed: %v", err)
	}
	if dbMsg.Status != tt.wantFinalStatus {
		t.Errorf("status = %s, want %s", dbMsg.Status, tt.wantFinalStatus)
	}
	if tt.wantErrContains != "" && !strings.Contains(dbMsg.ErrorMessage, tt.wantErrContains) {
		t.Errorf("expected error %q in %q", tt.wantErrContains, dbMsg.ErrorMessage)
	}
	if tt.wantDeliveryContains != "" && !strings.Contains(delivered, tt.wantDeliveryContains) {
		t.Errorf("expected delivery %q in %q", tt.wantDeliveryContains, delivered)
	}
	if tt.checkGlobalLockZero && pool.quotaLockedUntil.Load() > 0 {
		t.Errorf("expected quotaLockedUntil == 0")
	}
	if tt.checkNoSchedules {
		s := getOneShots(threadID)
		if len(s) > 0 {
			t.Errorf("expected 0 schedules, got %d", len(s))
		}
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
				if d < tt.minFloor || d > tt.maxCeiling {
					t.Fatalf("backoff expected between %v and %v, got %v", tt.minFloor, tt.maxCeiling, d)
				}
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
	if err != nil || res.Response != "some text" {
		t.Fatalf("unexpected error/response: %v, %q", err, res.Response)
	}

	sinkNoDeltas := newDiscordTurnSink(nil, nil)
	expectedErr := errors.New("hard failure")
	sinkNoDeltas.OnError(expectedErr)
	if _, err := sinkNoDeltas.Wait(context.Background()); err == nil || !errors.Is(err, expectedErr) {
		t.Errorf("unexpected error: %v", err)
	}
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
		if updater.phase != wantPhase {
			t.Errorf("[%s] phase = %q, want %q", step, updater.phase, wantPhase)
		}
		if wantTool != "" && updater.activeTool != wantTool {
			t.Errorf("[%s] activeTool = %q, want %q", step, updater.activeTool, wantTool)
		}
		if wantCmd != "" && updater.activeCommand != wantCmd {
			t.Errorf("[%s] activeCommand = %q, want %q", step, updater.activeCommand, wantCmd)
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
	if got := updater.statusLine; got != "Streaming response token" {
		t.Errorf("[step_text] statusLine = %q, want %q", got, "Streaming response token")
	}
	updater.mu.Unlock()
	sink.OnTextDelta("   \n\t  ")
	assertUpdater("whitespace_delta", "thinking", "", "")
	sink.OnToolCall(runner.ToolCall{Name: "get_me", Command: ""})
	assertUpdater("tool_call", "tool", "get_me", "")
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

	// Pre-activation prose is buffered; pre-activation tool calls remain ignored.
	sink.OnTextDelta("Opening step prose")
	sink.OnToolCall(runner.ToolCall{ID: "pre-1", Name: "edit_file", Command: "app.go"})
	cu.mu.Lock()
	if cu.statusLine != "Opening step prose" || cu.fallbackStatusLine != "" {
		t.Fatalf("expected pre-activation prose buffered and tool ignored, got %q / %q", cu.statusLine, cu.fallbackStatusLine)
	}
	cu.mu.Unlock()

	if _, err := cu.Apply(ChecklistInput{Title: "Run checks", Steps: []string{"Step 1", "Step 2"}, Start: 1}); err != nil {
		t.Fatalf("Apply error: %v", err)
	}
	initialUpsert, ok := client.lastUpsert()
	if !ok || len(initialUpsert.Steps) == 0 || initialUpsert.Steps[0].ProseLine != "Opening step prose" {
		t.Fatalf("expected initial Apply() upsert to include buffered prose, got %+v", initialUpsert.Steps)
	}

	// Step text populates statusLine.
	sink.OnTextDelta("Checking logs")
	cu.mu.Lock()
	if cu.statusLine != "Checking logs" {
		t.Errorf("statusLine = %q, want %q", cu.statusLine, "Checking logs")
	}
	cu.mu.Unlock()

	// Checklist self-calls (both prefixed and agy call_mcp_tool form) do not clobber statusLine or set fallbackStatusLine.
	sink.OnToolCall(runner.ToolCall{Name: "mcp_checklist_progress_checklist", Command: ""})
	sink.OnToolCall(runner.ToolCall{Name: "call_mcp_tool", Command: "progress_checklist"})
	cu.mu.Lock()
	if cu.statusLine != "Checking logs" || cu.fallbackStatusLine != "" {
		t.Errorf("self-call mutated status: %q / %q", cu.statusLine, cu.fallbackStatusLine)
	}
	cu.mu.Unlock()

	// Normal tool call sets fallbackStatusLine while preserving existing prose statusLine.
	sink.OnToolCall(runner.ToolCall{Name: "edit_file", Command: "/repo/app.go"})
	cu.mu.Lock()
	if cu.statusLine != "Checking logs" || cu.fallbackStatusLine != "⚡ Editing `app.go`..." {
		t.Errorf("after OnToolCall: statusLine=%q fallback=%q", cu.statusLine, cu.fallbackStatusLine)
	}
	cu.mu.Unlock()

	// Tool completion clears fallbackStatusLine so it never looks stale while preserving prose statusLine.
	sink.OnToolCompleted(runner.ToolCall{Name: "edit_file"}, "native", 10*time.Millisecond, "ok")
	cu.mu.Lock()
	if cu.statusLine != "Checking logs" || cu.fallbackStatusLine != "" {
		t.Errorf("after OnToolCompleted: statusLine=%q fallback=%q", cu.statusLine, cu.fallbackStatusLine)
	}
	cu.mu.Unlock()

	// Parallel same-name calls match by call ID so completing the first keeps the second active.
	sink.OnToolCall(runner.ToolCall{ID: "r1", Name: "read_file", Command: "/repo/a.go"})
	sink.OnToolCall(runner.ToolCall{ID: "r2", Name: "read_file", Command: "/repo/b.go"})
	sink.OnToolCompleted(runner.ToolCall{Name: "mcp_checklist_progress_checklist"}, "checklist", 5*time.Millisecond, "ok")
	sink.OnToolCompleted(runner.ToolCall{ID: "r1", Name: "read_file"}, "native", 10*time.Millisecond, "ok")
	cu.mu.Lock()
	if cu.fallbackStatusLine != "⚡ Reading `b.go`..." {
		t.Errorf("after first same-name parallel tool completed: fallback=%q, want %q", cu.fallbackStatusLine, "⚡ Reading `b.go`...")
	}
	cu.mu.Unlock()
	sink.OnToolCompleted(runner.ToolCall{ID: "r2", Name: "read_file"}, "native", 10*time.Millisecond, "ok")
	cu.mu.Lock()
	if cu.fallbackStatusLine != "" {
		t.Errorf("after final same-name parallel tool completed: fallback=%q, want empty", cu.fallbackStatusLine)
	}
	cu.mu.Unlock()

	// MCP call completing under its canonical name does not evict a later native tool,
	// and a completion for a pre-activation tool does not evict unrelated active tools.
	sink.OnToolCall(runner.ToolCall{Name: "call_mcp_tool", Command: "get_me"})
	sink.OnToolCall(runner.ToolCall{Name: "run_command", Command: "go test"})
	sink.OnToolCompleted(runner.ToolCall{Name: "get_me"}, "github", 10*time.Millisecond, "ok")
	sink.OnToolCompleted(runner.ToolCall{ID: "pre-1", Name: "edit_file"}, "native", 10*time.Millisecond, "ok")
	cu.mu.Lock()
	if cu.fallbackStatusLine != "⚡ Executing `go test`..." {
		t.Errorf("after MCP + pre-activation completion: fallback=%q, want %q", cu.fallbackStatusLine, "⚡ Executing `go test`...")
	}
	cu.mu.Unlock()
	sink.OnToolCompleted(runner.ToolCall{Name: "run_command"}, "native", 10*time.Millisecond, "ok")
	cu.mu.Lock()
	if cu.fallbackStatusLine != "" {
		t.Errorf("after run_command completed: fallback=%q, want empty", cu.fallbackStatusLine)
	}
	cu.mu.Unlock()

	// Newer prose replaces the previous statusLine.
	sink.OnTextDelta("Running unit tests")
	cu.mu.Lock()
	if cu.statusLine != "Running unit tests" {
		t.Errorf("after newer OnTextDelta: statusLine=%q, want %q", cu.statusLine, "Running unit tests")
	}
	cu.mu.Unlock()
}

func TestDeliverSuccessAndFinalize_FlushesChecklistBeforeDelivery(t *testing.T) {
	t.Parallel()

	var events []string
	var mu sync.Mutex
	client := &fakeCardClient{
		onUpsert: func(_ string, req eriwire.UpsertCardRequest) {
			mu.Lock()
			events = append(events, "checklist_upsert:"+strings.TrimPrefix(req.Header, "### "))
			mu.Unlock()
		},
	}
	cu := NewChecklistUpdater("thread-1", nil, WithChecklistCardClient(client), WithChecklistCardKey("turn:t-fin"))
	if _, err := cu.Apply(ChecklistInput{Title: "Run checks", Steps: []string{"Step 1", "Step 2"}, Start: 1}); err != nil {
		t.Fatalf("Apply error: %v", err)
	}

	pool := NewWorkerPool(WorkerPoolConfig{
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

	ok, failReason := te.deliverSuccessAndFinalize(&runner.AgyResponse{Response: "All done!"}, runner.TokenUsage{}, "test-model", 1, 1)
	if !ok || failReason != "" {
		t.Fatalf("deliverSuccessAndFinalize = (%v, %q), want (true, empty)", ok, failReason)
	}
	// Subsequent stopIndicators must not overwrite Finished with Interrupted.
	te.stopIndicators()

	mu.Lock()
	defer mu.Unlock()
	if len(events) < 2 {
		t.Fatalf("expected checklist flush and reply events, got %v", events)
	}
	last := events[len(events)-1]
	prev := events[len(events)-2]
	if prev != "checklist_upsert:🏁 Run checks" {
		t.Errorf("expected checklist finalized as 🏁 Run checks before reply, got %v", events)
	}
	if last != "reply:All done!" {
		t.Errorf("expected final reply last, got %v", events)
	}
}

func TestDeliverSuccessAndFinalize_EmptyResponseFinalizesChecklistAsError(t *testing.T) {
	t.Parallel()

	client := newFakeCardClient()
	cu := NewChecklistUpdater("thread-1", nil, WithChecklistCardClient(client), WithChecklistCardKey("turn:t-empty"))
	if _, err := cu.Apply(ChecklistInput{Title: "Run checks", Steps: []string{"Step 1", "Step 2"}, Start: 1}); err != nil {
		t.Fatalf("Apply error: %v", err)
	}

	te := &turnExecution{
		pool:             NewWorkerPool(WorkerPoolConfig{}),
		threadID:         "thread-1",
		checklistUpdater: cu,
		execStart:        time.Now(),
	}

	ok, failReason := te.deliverSuccessAndFinalize(&runner.AgyResponse{Response: "   "}, runner.TokenUsage{}, "test-model", 1, 1)
	if ok || failReason == "" {
		t.Fatalf("deliverSuccessAndFinalize = (%v, %q), want (false, non-empty)", ok, failReason)
	}
	last, ok := client.lastUpsert()
	if !ok || last.Header != "### ❌ Run checks" {
		t.Fatalf("expected empty-response checklist header ### ❌ Run checks, got %+v", last)
	}
}

func TestWorker_DualPool_YieldTrapFallback(t *testing.T) {
	t.Parallel()
	store := testStore(t)
	tmpHome, tempData := t.TempDir(), t.TempDir()
	sessID := "f1111111-2222-3333-4444-555555555555"
	sessDir := filepath.Join(tempData, "brain", sessID, ".system_generated", "logs")
	if err := os.MkdirAll(sessDir, 0o755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sessDir, "transcript.jsonl"), []byte(`{"step_index":0}`+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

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
	if err := store.SaveSessionID(context.Background(), threadID, sessID); err != nil {
		t.Fatalf("SaveSessionID failed: %v", err)
	}

	taskDir := filepath.Join(tempData, "brain", "d1111111-2222-3333-4444-555555555555", ".system_generated", "tasks")
	if err := os.MkdirAll(taskDir, 0o755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(taskDir, "bg-task-in-low-pool.log"), []byte("done"), 0o644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}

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
	if _, err := lowPool.GetOrCreate(ctx, threadID, ""); err != nil {
		t.Fatalf("failed to create low daemon: %v", err)
	}

	msg := db.Message{ID: "msg-yield-fb-1", ThreadID: threadID, Content: "run command and wait", Status: db.StatusPending, CreatedAt: time.Now()}
	if err := store.InsertMessage(ctx, msg); err != nil {
		t.Fatalf("InsertMessage failed: %v", err)
	}
	if lt := runLiveBurst(ctx, pool, threadID, "turn-1", msg.ID); lt.err != nil || lt.outcome != OutcomeCompleted {
		t.Fatalf("turn = (%s, %v), want completed", lt.outcome, lt.err)
	}
	if tc := int(turnCount.Load()); tc < 1 {
		t.Errorf("expected auto-resumption from yield-trap detection, turnCount=%d", tc)
	}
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
	if err != nil {
		t.Fatalf("ensureTestSessionDir failed: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(sessDir, ".system_generated", "logs"), 0o755); err != nil {
		t.Fatalf("MkdirAll failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(sessDir, ".system_generated", "logs", "transcript.jsonl"), []byte(`{"step_index":0}`+"\n"), 0o644); err != nil {
		t.Fatalf("WriteFile failed: %v", err)
	}
	now := time.Now()
	if err := os.Chtimes(sessDir, now, now); err != nil {
		t.Fatalf("Chtimes failed: %v", err)
	}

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
	if err := insertMessage(store, msg); err != nil {
		t.Fatalf("insertMessage failed: %v", err)
	}
	model := pool.GetRuntimeConfig()
	initialMetric := testutil.ToFloat64(metrics.YieldTrapEventsTotal.WithLabelValues(tc.metricOutcome, tc.metricSignature, model))
	if lt := runLiveBurst(context.Background(), pool, tc.threadID, "turn-1", tc.msgID); lt.err != nil || lt.outcome != OutcomeCompleted {
		t.Fatalf("turn = (%s, %v), want completed", lt.outcome, lt.err)
	}

	if runnerInvocations.Load() != tc.expectInvocations {
		t.Fatalf("invocations = %d, want %d", runnerInvocations.Load(), tc.expectInvocations)
	}
	if tc.verifyPromptsSeen {
		promptsSeenMu.Lock()
		seenCount := len(promptsSeen)
		secondPrompt := ""
		if seenCount > 1 {
			secondPrompt = promptsSeen[1]
		}
		promptsSeenMu.Unlock()
		if seenCount != int(tc.expectInvocations) || secondPrompt != tc.expectedSecondPrompt {
			t.Errorf("prompts mismatch: count=%d second=%q", seenCount, secondPrompt)
		}
	}
	deliveredMu.Lock()
	finalText := deliveredText
	deliveredMu.Unlock()
	if finalText != tc.expectDeliveredText {
		t.Errorf("delivered = %q, want %q", finalText, tc.expectDeliveredText)
	}
	newMetric := testutil.ToFloat64(metrics.YieldTrapEventsTotal.WithLabelValues(tc.metricOutcome, tc.metricSignature, model))
	if newMetric != initialMetric+1 {
		t.Errorf("metric delta = %.0f, want 1", newMetric-initialMetric)
	}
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
			if tc.wantDelivery && deliveryCount == 0 {
				t.Errorf("expected delivery for non-silent turn, got none")
			}
			if !tc.wantDelivery && deliveryCount > 0 {
				t.Errorf("expected zero delivery for silent turn, got %d", deliveryCount)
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
			if err := store.InsertMessage(context.Background(), msg); err != nil {
				t.Fatalf("InsertMessage failed: %v", err)
			}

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

			if !te.checkGlobalQuotaLockout("", pool.GetRuntimeConfig()) {
				t.Fatal("checkGlobalQuotaLockout = false, want true while the global lockout is active")
			}

			deliveredMu.Lock()
			wasDelivered := deliveredTo != ""
			gotTarget := deliveredTo
			deliveredMu.Unlock()

			if wasDelivered != tc.wantDelivered {
				t.Fatalf("wasDelivered = %v, want %v (text=%q)", wasDelivered, tc.wantDelivered, deliveredText)
			}
			if tc.wantDelivered && gotTarget != tc.wantTargetChan {
				t.Fatalf("deliveredTo = %q, want %q", gotTarget, tc.wantTargetChan)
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
		if err != nil || disp == nil {
			t.Fatalf("failed to get dispatch: %v", err)
		}
		if disp.DurationMs < 0 || disp.InputTokens != 60 || disp.OutputTokens != 30 || disp.ThinkingTokens != 6 || disp.CacheReadTokens != 3 || disp.TotalTokens != 99 {
			t.Errorf("unexpected telemetry on dispatch: %+v", disp)
		}
		return
	}
	m, err := store.GetMessage(context.Background(), "msg-succ")
	if err != nil || m == nil {
		t.Fatalf("failed to get message: %v", err)
	}
	if m.DurationMs < 0 || m.InputTokens != 60 || m.OutputTokens != 30 || m.ThinkingTokens != 6 || m.CacheReadTokens != 3 || m.TotalTokens != 99 {
		t.Errorf("unexpected telemetry on message: %+v", m)
	}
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
	if err := store.InsertMessage(context.Background(), msg); err != nil {
		t.Fatalf("InsertMessage failed: %v", err)
	}

	var d *db.Dispatch
	if tc.silent {
		d = &db.Dispatch{ID: "d-silent", Source: "webhook", Status: db.StatusProcessing}
		if _, err := store.InsertDispatch(context.Background(), *d); err != nil {
			t.Fatalf("InsertDispatch failed: %v", err)
		}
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
	ok, failReason := te.deliverSuccessAndFinalize(resp, accumulated, "test-model", 1, 1)
	if !ok || failReason != "" {
		t.Fatalf("deliverSuccessAndFinalize = (%v, %q), want (true, empty)", ok, failReason)
	}
	if tc.wantDelivered && deliveredTo != tc.wantTargetChan {
		t.Fatalf("deliveredTo = %q, want %q", deliveredTo, tc.wantTargetChan)
	}
	if !tc.wantDelivered && deliveredTo != "" {
		t.Fatalf("deliveredTo = %q, want empty", deliveredTo)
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
			for i, m := range tc.stored {
				m.CreatedAt = time.Now().UTC().Add(time.Duration(i) * time.Second)
				if err := store.InsertMessage(context.Background(), m); err != nil {
					t.Fatalf("InsertMessage failed: %v", err)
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

			te := &turnExecution{
				pool:        pool,
				threadID:    tc.threadID,
				triggerType: "discord",
				burst:       tc.burst,
				execStart:   time.Now().UTC(),
				stopTyping:  func() {},
			}
			te.deliverDiscordSuccess("completed output", nil)
			if gotReplyTo != tc.wantReply {
				t.Errorf("gotReplyTo = %q, want %q", gotReplyTo, tc.wantReply)
			}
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
			if got := tc.te.isQuotaRetry(); got != tc.want {
				t.Errorf("isQuotaRetry() = %t, want %t", got, tc.want)
			}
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
			if got := isRateLimitError(tc.errDetail, tc.extraStrs...); got != tc.want {
				t.Errorf("isRateLimitError(%q, %v) = %t, want %t", tc.errDetail, tc.extraStrs, got, tc.want)
			}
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
			if got := shouldReplaceWithTranscriptError(tc.currentErr, tc.currentStderr, tc.transcriptErr); got != tc.want {
				t.Errorf("shouldReplaceWithTranscriptError(%q, %q, %q) = %t, want %t", tc.currentErr, tc.currentStderr, tc.transcriptErr, got, tc.want)
			}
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
			if err := os.MkdirAll(sessDir, 0o755); err != nil {
				t.Fatalf("MkdirAll failed: %v", err)
			}
			if tc.transcriptErr != "" {
				if err := os.WriteFile(filepath.Join(sessDir, "transcript.jsonl"), []byte(fmt.Sprintf(`{"step_index":1,"source":"MODEL","type":"ERROR_MESSAGE","status":"ERROR","content":%q,"created_at":%q}`+"\n", tc.transcriptErr, time.Now().UTC().Format(time.RFC3339))), 0o644); err != nil {
					t.Fatalf("WriteFile failed: %v", err)
				}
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
			if outcome.ErrorDetail != tc.wantOutcomeErrDetail {
				t.Errorf("outcome.ErrorDetail = %q, want %q", outcome.ErrorDetail, tc.wantOutcomeErrDetail)
			}
			if stderr != tc.wantStderr {
				t.Errorf("stderr = %q, want %q", stderr, tc.wantStderr)
			}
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
			if err := os.MkdirAll(sessDir, 0o755); err != nil {
				t.Fatalf("MkdirAll failed: %v", err)
			}
			if tc.transcriptErr != "" {
				if err := os.WriteFile(filepath.Join(sessDir, "transcript.jsonl"), []byte(fmt.Sprintf(`{"step_index":1,"source":"MODEL","type":"ERROR_MESSAGE","status":"ERROR","content":%q,"created_at":%q}`+"\n", tc.transcriptErr, time.Now().UTC().Format(time.RFC3339))), 0o644); err != nil {
					t.Fatalf("WriteFile failed: %v", err)
				}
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
			if gotErrDetail != tc.wantErrDetail {
				t.Errorf("gotErrDetail = %q, want %q", gotErrDetail, tc.wantErrDetail)
			}
			if gotStderr != tc.wantStderr {
				t.Errorf("gotStderr = %q, want %q", gotStderr, tc.wantStderr)
			}
		})
	}
}

func TestTurnExecution_DeliverDiscordSuccess_Retries(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		failAttempts int
		cancelCtx    bool
		failErr      error
		wantAttempts int
	}{
		{
			name:         "delivery succeeds on first attempt",
			failAttempts: 0,
			wantAttempts: 1,
		},
		{
			name:         "delivery succeeds after transient failure",
			failAttempts: 2,
			wantAttempts: 3,
		},
		{
			name:         "delivery exhausts all three attempts on persistent error",
			failAttempts: 5,
			wantAttempts: 3,
		},
		{
			name:         "cancelled pool context aborts retries immediately",
			failAttempts: 2,
			cancelCtx:    true,
			wantAttempts: 1,
		},
		{
			name:         "partial send error does not retry to avoid duplicates",
			failAttempts: 3,
			failErr:      errors.New("failed to send message chunk 1: network timeout"),
			wantAttempts: 1,
		},
		{
			name:         "permanent client 403 error does not retry",
			failAttempts: 3,
			failErr:      &discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusForbidden}},
			wantAttempts: 1,
		},
		{
			name:         "nil discord session does not retry",
			failAttempts: 2,
			failErr:      errors.New("discord session is nil"),
			wantAttempts: 1,
		},
		{
			name:         "transient 429 rate limit retries and succeeds",
			failAttempts: 1,
			failErr:      &discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusTooManyRequests}},
			wantAttempts: 2,
		},
		{
			name:         "transient 502 gateway error retries and succeeds",
			failAttempts: 1,
			failErr:      &discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusBadGateway}},
			wantAttempts: 2,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var attempts atomic.Int32
			poolCtx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.cancelCtx {
				cancel()
			}

			pool := New(nil, WorkerPoolConfig{
				RetryDelayOverride: 1 * time.Millisecond,
				DeliveryFunc: func(s *discordgo.Session, channelID, text string) error {
					att := int(attempts.Add(1))
					if att <= tc.failAttempts {
						if tc.failErr != nil {
							return tc.failErr
						}
						return errors.New("simulated discord delivery error")
					}
					return nil
				},
			})
			pool.ctx = poolCtx
			defer pool.Stop()

			te := &turnExecution{
				pool:     pool,
				threadID: "chan-deliver-retry",
			}

			te.deliverDiscordSuccess("final message", nil)

			if got := int(attempts.Load()); got != tc.wantAttempts {
				t.Fatalf("delivery attempts = %d, want %d", got, tc.wantAttempts)
			}
		})
	}
}

func TestAttemptSummary_TelemetryWithTurnID(t *testing.T) {
	t.Parallel()
	s := AttemptSummary{TurnID: "turn-abc"}
	telem := s.telemetry()
	if len(telem) != 1 {
		t.Fatalf("expected 1 telemetry entry, got %d", len(telem))
	}
	if telem[0].TurnID != "turn-abc" {
		t.Errorf("telemetry turn_id = %q, want turn-abc", telem[0].TurnID)
	}

	sZero := AttemptSummary{}
	if got := sZero.telemetry(); got != nil {
		t.Errorf("expected nil telemetry for empty summary, got %v", got)
	}
}

func TestTurnExecution_TurnTelemetryWithTurnID(t *testing.T) {
	t.Parallel()
	te := &turnExecution{turnID: "turn-xyz"}
	telem := te.turnTelemetry()
	if len(telem) != 1 {
		t.Fatalf("expected 1 telemetry entry, got %d", len(telem))
	}
	if telem[0].TurnID != "turn-xyz" {
		t.Errorf("telemetry turn_id = %q, want turn-xyz", telem[0].TurnID)
	}

	teEmpty := &turnExecution{}
	if got := teEmpty.turnTelemetry(); got != nil {
		t.Errorf("expected nil telemetry for empty turnExecution, got %v", got)
	}
}
