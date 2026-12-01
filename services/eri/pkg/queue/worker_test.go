package queue

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/google/uuid"

	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/services/eri/pkg/classifier"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/metrics"
	"github.com/azylman/aerial/services/eri/pkg/runner"
	"github.com/azylman/aerial/services/eri/pkg/session"
)

func TestWorker_PoolDaemonAccessors(t *testing.T) {
	mockSpawner := newMockDaemonSpawner()
	procPool := runner.NewUnifiedProcessPool(runner.PoolConfig{DefaultModel: "gemini-2.5-flash"}, mockSpawner)
	defer procPool.Close()

	pool := NewWorkerPool(WorkerPoolConfig{ProcessPool: procPool})
	defer pool.Stop()

	if pool.ProcessPool() == nil {
		t.Errorf("expected non-nil ProcessPool")
	}
	var nilPool *WorkerPool
	if nilPool.ProcessPool() != nil {
		t.Errorf("expected nil ProcessPool for nil WorkerPool")
	}
}

func TestWorker_PassesSessionIDToAgentPool(t *testing.T) {
	t.Parallel()
	store := testStore(t)
	tmpHome, tempData := t.TempDir(), t.TempDir()
	var mu sync.Mutex
	capturedConfigs := make([]runner.DaemonConfig, 0)

	mockSpawner := &mockDaemonSpawner{
		SpawnFn: func(ctx context.Context, cfg runner.DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, runner.ProcessHandle, error) {
			mu.Lock()
			capturedConfigs = append(capturedConfigs, cfg)
			mu.Unlock()
			inR, inW := io.Pipe()
			outR, outW := io.Pipe()
			errR, errW := io.Pipe()
			defer errW.Close()
			go func() {
				sessID := cfg.SessionID
				if sessID == "" {
					sessID = "c1111111-2222-3333-4444-555555555555"
				}
				_, _ = outW.Write(fmt.Appendf(nil, `{"event":"init","conversation_id":%q}`+"\n", sessID))
				scanner := bufio.NewScanner(inR)
				for scanner.Scan() {
					_, _ = outW.Write([]byte(`{"event":"result","result":{"status":"SUCCESS","response":"ok","usage":{"total_tokens":5}}}` + "\n"))
				}
			}()
			return inW, outR, errR, newMockProcessHandle(12346), nil
		},
	}
	procPool := runner.NewUnifiedProcessPool(runner.PoolConfig{DefaultModel: "gemini-2.5-flash"}, mockSpawner)
	defer procPool.Close()

	cfg := newTestConfig(func(d *config.ConfigData) { d.DataDir = tempData })
	pool := New(cfg, WorkerPoolConfig{
		ProcessPool:    procPool,
		SessionManager: session.New(tmpHome, tempData),
		Store:          store,
	})
	defer pool.Stop()

	ctx := context.Background()
	expectedSessID := "a1111111-2222-3333-4444-555555555555"
	if err := store.SaveSessionID(ctx, "thread-with-sess", expectedSessID); err != nil {
		t.Fatalf("SaveSessionID: %v", err)
	}
	for _, m := range []db.Message{
		{ID: "msg-with-sess", ThreadID: "thread-with-sess", Content: "Resume turn", Status: db.StatusPending, CreatedAt: time.Now()},
		{ID: "msg-fresh", ThreadID: "thread-fresh", Content: "First turn", Status: db.StatusPending, CreatedAt: time.Now()},
	} {
		if err := store.InsertMessage(ctx, m); err != nil {
			t.Fatalf("InsertMessage: %v", err)
		}
		if lt := runLiveBurst(ctx, pool, m.ThreadID, "turn-"+m.ID, m.ID); lt.err != nil || lt.outcome != OutcomeCompleted {
			t.Fatalf("turn %s = (%s, %v), want completed", m.ID, lt.outcome, lt.err)
		}
	}

	mu.Lock()
	defer mu.Unlock()
	if len(capturedConfigs) != 2 {
		t.Fatalf("expected 2 daemon spawns, got %d", len(capturedConfigs))
	}
	if capturedConfigs[0].SessionID != expectedSessID {
		t.Errorf("expected DaemonConfig.SessionID %q, got %q", expectedSessID, capturedConfigs[0].SessionID)
	}
	if capturedConfigs[1].SessionID != "" {
		t.Errorf("expected DaemonConfig.SessionID empty, got %q", capturedConfigs[1].SessionID)
	}
}

func TestWorker_PersistentDaemonExecutionErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, agyBin, threadID, sessID, script string
	}{
		{name: "InvalidBinary", agyBin: "/invalid/nonexistent/bin/path", threadID: "thread-bad-daemon", sessID: "c1111111-2222-3333-4444-555555555555"},
		{name: "ScriptExitError", threadID: "thread-err-daemon", sessID: "d1111111-2222-3333-4444-555555555555", script: "#!/bin/sh\nexit 1\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := testStore(t)
			tmpHome, tempData := t.TempDir(), t.TempDir()
			binPath := tc.agyBin
			if tc.script != "" {
				binPath = filepath.Join(t.TempDir(), "mock_err.sh")
				if err := os.WriteFile(binPath, []byte(tc.script), 0o755); err != nil {
					t.Fatalf("WriteFile: %v", err)
				}
			}
			cfg := newTestConfig(func(d *config.ConfigData) { d.AgyBin, d.DataDir = binPath, tempData })
			pool := New(cfg, WorkerPoolConfig{
				SessionManager: session.New(tmpHome, tempData), Store: store,
				MaxAttempts: 1,
			})
			defer pool.Stop()

			ctx := context.Background()
			if err := store.SaveSessionID(ctx, tc.threadID, tc.sessID); err != nil {
				t.Fatalf("SaveSessionID: %v", err)
			}
			msg := db.Message{ID: "msg-" + tc.threadID, ThreadID: tc.threadID, Content: "fail", Status: db.StatusPending, CreatedAt: time.Now()}
			if err := store.InsertMessage(ctx, msg); err != nil {
				t.Fatalf("InsertMessage: %v", err)
			}
			lt := runLiveBurst(ctx, pool, tc.threadID, "turn-1", msg.ID)
			row, getErr := store.GetMessage(ctx, msg.ID)
			if lt.err != nil || getErr != nil || row == nil || row.Status != db.StatusFailed {
				t.Fatalf("turn = (%s, %v), row = %+v, getErr = %v; want the row FAILED", lt.outcome, lt.err, row, getErr)
			}
		})
	}
}

// transcriptWrittenAtToken in a transcript fixture is replaced with the wall-clock time the
// fixture file is written.
const transcriptWrittenAtToken = "{{transcript_written_at}}"

type persistentDaemonTurnCase struct {
	name, threadID, daemonUUID, presetSessionInDB string
	turnResponses                                 []string
	transcriptContent, foreignDiskUUID            string
	expectedFinalStatus, wantDeliveredSubstr      string
	wantSavedSession, expectSessionReject         string
	checkQuotaSchedule, checkQuotaDbError         bool
	checkMetrics                                  bool
}

func assertPersistentQuotaChecks(t *testing.T, tc persistentDaemonTurnCase, store db.Store, msgID string, getOneShots func(string) []oneShotScheduleRequest) {
	t.Helper()
	if tc.checkQuotaDbError {
		dbMsg, err := store.GetMessage(context.Background(), msgID)
		if err != nil || dbMsg == nil || !strings.Contains(dbMsg.ErrorMessage, "[QUOTA_PAUSED") {
			t.Errorf("expected [QUOTA_PAUSED], got msg=%v, err=%v", dbMsg, err)
		}
	}
	if tc.checkQuotaSchedule {
		schedules := getOneShots(tc.threadID)
		found := false
		for _, s := range schedules {
			if s.ThreadID == tc.threadID && strings.Contains(s.Prompt, "[QUOTA_RETRY]") {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("expected one-shot retry with [QUOTA_RETRY]")
		}
	}
}

func assertPersistentMetrics(t *testing.T, tc persistentDaemonTurnCase, pool *WorkerPool) {
	t.Helper()
	if !tc.checkMetrics {
		return
	}
	if pool.ProcessPool() == nil {
		t.Errorf("expected daemon for %s", tc.threadID)
	} else if _, ok := pool.ProcessPool().Get(tc.threadID); !ok {
		t.Errorf("expected daemon for %s", tc.threadID)
	}
	rec := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/metrics", nil))
	b := rec.Body.String()
	if !strings.Contains(b, `source="discord"`) || !strings.Contains(b, `aerial_brain_runner_executions_total{`) || !strings.Contains(b, `aerial_brain_runner_duration_seconds_bucket{`) {
		t.Errorf("metrics missing expected discord labels")
	}
}

func assertPersistentDaemonTurnChecks(t *testing.T, tc persistentDaemonTurnCase, pool *WorkerPool, store db.Store, deliveredText, msgID string, getOneShots func(string) []oneShotScheduleRequest) {
	t.Helper()
	assertPersistentMetrics(t, tc, pool)
	if tc.wantDeliveredSubstr != "" && !strings.Contains(deliveredText, tc.wantDeliveredSubstr) {
		t.Errorf("delivered text = %q, want substr %q", deliveredText, tc.wantDeliveredSubstr)
	}
	if tc.wantSavedSession != "" {
		s, err := store.GetSessionID(context.Background(), tc.threadID)
		if err != nil || s != tc.wantSavedSession {
			t.Errorf("saved session = %q (err=%v), want %q", s, err, tc.wantSavedSession)
		}
	}
	if tc.expectSessionReject != "" {
		s, err := store.GetSessionID(context.Background(), tc.threadID)
		if err == nil && s == tc.expectSessionReject {
			t.Fatalf("security violation: latched foreign session %q", tc.expectSessionReject)
		}
	}
	assertPersistentQuotaChecks(t, tc, store, msgID, getOneShots)
}

func runPersistentDaemonTurnCase(t *testing.T, tc persistentDaemonTurnCase) {
	t.Helper()
	store := testStore(t)
	tmpHome, tempData := t.TempDir(), t.TempDir()
	procPool := runner.NewUnifiedProcessPool(runner.PoolConfig{DefaultModel: "gemini-2.5-flash"}, newScriptedDaemonSpawner(tc.daemonUUID, tc.turnResponses...))
	defer procPool.Close()

	cfg := newTestConfig(func(d *config.ConfigData) { d.DataDir = tempData })
	if tc.presetSessionInDB != "" {
		if err := store.SaveSessionID(context.Background(), tc.threadID, tc.presetSessionInDB); err != nil {
			t.Fatalf("SaveSessionID: %v", err)
		}
	}
	if tc.transcriptContent != "" {
		sessDir := filepath.Join(tempData, "brain", tc.daemonUUID, ".system_generated", "logs")
		if err := os.MkdirAll(sessDir, 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		// Stamp transcript steps when the file is written, not when the table literal is built:
		// parallel subtests can wait well past the worker's 10s transcript cutoff for a slot.
		content := strings.ReplaceAll(tc.transcriptContent, transcriptWrittenAtToken, time.Now().UTC().Format(time.RFC3339Nano))
		if err := os.WriteFile(filepath.Join(sessDir, "transcript.jsonl"), []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile: %v", err)
		}
	}
	if tc.foreignDiskUUID != "" {
		brainDir := filepath.Join(tempData, "brain", tc.foreignDiskUUID)
		if err := os.MkdirAll(brainDir, 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		ft := time.Now().Add(5 * time.Second)
		if err := os.Chtimes(brainDir, ft, ft); err != nil {
			t.Fatalf("Chtimes: %v", err)
		}
	}

	var deliveryMu sync.Mutex
	var deliveredText string
	haroBus, getOneShots := newMockHaroOneShotBus(t)
	pool := New(cfg, WorkerPoolConfig{
		ProcessPool: procPool, SessionManager: session.New(tmpHome, tempData),
		Store: store, EventBus: haroBus,
		DeliveryFunc: func(sess *discordgo.Session, channelID, content string) error {
			deliveryMu.Lock()
			deliveredText = content
			deliveryMu.Unlock()
			return nil
		},
	})
	defer pool.Stop()

	ctx := context.Background()
	msgID := "msg-" + tc.threadID
	msg := db.Message{ID: msgID, ThreadID: tc.threadID, Content: "run turn", Status: db.StatusPending, CreatedAt: time.Now()}
	if err := store.InsertMessage(ctx, msg); err != nil {
		t.Fatalf("InsertMessage: %v", err)
	}
	lt := runLiveBurst(ctx, pool, tc.threadID, "turn-1", msgID)
	row, getErr := store.GetMessage(ctx, msgID)
	if lt.err != nil || getErr != nil || row == nil || row.Status != tc.expectedFinalStatus {
		t.Fatalf("turn = (%s, %v), row = %+v, getErr = %v; want status %s", lt.outcome, lt.err, row, getErr, tc.expectedFinalStatus)
	}

	deliveryMu.Lock()
	delivered := deliveredText
	deliveryMu.Unlock()
	assertPersistentDaemonTurnChecks(t, tc, pool, store, delivered, msgID, getOneShots)
}

func TestWorkerPool_PersistentDaemonTurns(t *testing.T) {
	t.Parallel()
	tests := []persistentDaemonTurnCase{
		{
			name: "ColdStart_Success", threadID: "thread-cold-persist-success", daemonUUID: "c1111111-2222-3333-4444-555555555555",
			turnResponses:       []string{`{"event":"result","result":{"status":"SUCCESS","response":"Cold start completed successfully!","usage":{"total_tokens":25}}}` + "\n"},
			expectedFinalStatus: db.StatusCompleted, wantDeliveredSubstr: "Cold start completed successfully!", wantSavedSession: "c1111111-2222-3333-4444-555555555555", checkMetrics: true,
		},
		{
			name: "ColdStart_RejectsForeignSessionOnDisk", threadID: "thread-cold-persist-no-foreign", daemonUUID: "d1111111-2222-3333-4444-555555555555",
			turnResponses:   []string{`{"event":"result","result":{"status":"SUCCESS","response":"Turn completed","usage":{"total_tokens":15}}}` + "\n"},
			foreignDiskUUID: "f1111111-2222-3333-4444-555555555555", expectedFinalStatus: db.StatusCompleted, wantDeliveredSubstr: "Turn completed",
			wantSavedSession: "d1111111-2222-3333-4444-555555555555", expectSessionReject: "f1111111-2222-3333-4444-555555555555",
		},
		{
			name: "EmptyResponse_TranscriptFallback", threadID: "thread-empty-resp-fallback", daemonUUID: "e1111111-2222-3333-4444-555555555555",
			turnResponses:       []string{`{"event":"result","result":{"status":"SUCCESS","response":"","usage":{"total_tokens":10}}}` + "\n"},
			transcriptContent:   `{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","content":"Recovered from transcript!"}` + "\n",
			expectedFinalStatus: db.StatusCompleted, wantDeliveredSubstr: "Recovered from transcript!",
		},
		{
			name: "DaemonEmptyResponse_TranscriptFallback", threadID: "thread-daemon-empty-fallback", daemonUUID: "e3333333-4444-5555-6666-777777777777",
			turnResponses:       []string{`{"event":"step_update","step_update":{"step_index":1,"step_type":"tool","tool_name":"run_command"}}` + "\n" + `{"event":"result","result":{"status":"SUCCESS","response":""}}` + "\n"},
			transcriptContent:   `{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","content":"Recovered after daemon empty response!"}` + "\n",
			expectedFinalStatus: db.StatusCompleted, wantDeliveredSubstr: "Recovered after daemon empty response!",
		},
		{
			name: "QuotaExhaustion_FromTranscript", threadID: "thread-quota-exhaustion-test", daemonUUID: "f2222222-3333-4444-5555-666666666666", presetSessionInDB: "f2222222-3333-4444-5555-666666666666",
			turnResponses:       []string{`{"event":"result","result":{"status":"SUCCESS","response":"","usage":{"total_tokens":0}}}` + "\n"},
			transcriptContent:   `{"step_index":1,"source":"MODEL","type":"ERROR_MESSAGE","status":"ERROR","content":"RESOURCE_EXHAUSTED: Google Gemini API quota reached. resets in 4h51m59s.","created_at":"` + transcriptWrittenAtToken + `"}` + "\n",
			expectedFinalStatus: db.StatusFailed, wantDeliveredSubstr: "resets in", checkQuotaSchedule: true, checkQuotaDbError: true,
		},
		{
			name: "ClaudeSyntheticRateLimit_WallClockReset_QuotaPause", threadID: "thread-claude-quota-wallclock", daemonUUID: "f5555555-6666-7777-8888-999999999999", presetSessionInDB: "f5555555-6666-7777-8888-999999999999",
			turnResponses:       []string{`{"event":"result","result":{"status":"ERROR","exit_code":1,"error":"claude synthetic reply (error=rate_limit): You've hit your usage limit. Resets ` + wallClockResetIn(t, 3*time.Hour) + ` (America/Los_Angeles)"}}` + "\n"},
			expectedFinalStatus: db.StatusFailed, wantDeliveredSubstr: "resets in", checkQuotaSchedule: true, checkQuotaDbError: true,
		},
		{
			name: "QuotaPause_RotatesBloatedSession", threadID: "thread-quota-bloat-rotation", daemonUUID: "b3333333-4444-5555-6666-777777777777", presetSessionInDB: "b3333333-4444-5555-6666-777777777777",
			turnResponses: []string{`{"event":"result","result":{"status":"SUCCESS","response":"","usage":{"total_tokens":0}}}` + "\n"},
			transcriptContent: fmt.Sprintf(`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"hello"}
{"step_index":%d,"source":"MODEL","type":"ERROR_MESSAGE","status":"ERROR","content":"RESOURCE_EXHAUSTED: Google Gemini API quota reached. resets in 2h30m.","created_at":"%s"}
`, session.DefaultMaxSessionSteps, transcriptWrittenAtToken),
			expectedFinalStatus: db.StatusFailed, wantSavedSession: "b3333333-4444-5555-6666-777777777777",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runPersistentDaemonTurnCase(t, tc)
		})
	}
}

func TestWorkerPool_TransientRetry_RotatesBloatedSession(t *testing.T) {
	t.Parallel()
	store := testStore(t)
	tmpHome, tempData := t.TempDir(), t.TempDir()
	validUUID := "c4444444-5555-6666-7777-888888888888"
	sessDir := filepath.Join(tempData, "brain", validUUID, ".system_generated", "logs")
	if err := os.MkdirAll(sessDir, 0o755); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	transcriptFile := filepath.Join(sessDir, "transcript.jsonl")
	if err := os.WriteFile(transcriptFile, []byte(fmt.Sprintf(`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"hello"}
{"step_index":100,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","content":"working...","created_at":%q}
`, time.Now().UTC().Format(time.RFC3339))), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	cfg := newTestConfig(func(d *config.ConfigData) { d.DataDir = tempData })
	threadID := "thread-transient-bloat-rotation"
	if err := store.SaveSessionID(context.Background(), threadID, validUUID); err != nil {
		t.Fatalf("SaveSessionID: %v", err)
	}

	var sessionsSeen []string
	var mu sync.Mutex

	pool := New(cfg, WorkerPoolConfig{
		SessionManager: session.New(tmpHome, tempData), Store: store, MaxAttempts: 2, BackoffBase: 10 * time.Millisecond,
		RunnerFunc: func(ctx context.Context, agyBin, prompt, sessionID, apiKey, model string, timeoutMinutes int) (string, string, int, error) {
			mu.Lock()
			sessionsSeen = append(sessionsSeen, sessionID)
			att := len(sessionsSeen)
			mu.Unlock()
			if att == 1 {
				bloatedContent := fmt.Sprintf(`{"step_index":%d,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","content":"tool runaway","created_at":%q}`+"\n", session.DefaultMaxSessionSteps+5, time.Now().UTC().Format(time.RFC3339))
				f, openErr := os.OpenFile(transcriptFile, os.O_APPEND|os.O_WRONLY, 0o644)
				if openErr != nil {
					return "", "", 1, openErr
				}
				_, _ = f.WriteString(bloatedContent)
				_ = f.Close()
				return "", fmt.Sprintf("Starting conversation update stream for %s\nError 503: high demand service unavailable", validUUID), 1, fmt.Errorf("exit status 1")
			}
			return mockJSONResponse(uuid.New().String(), "Recovered successfully"), "", 0, nil
		},
		DeliveryFunc: func(sess *discordgo.Session, channelID, content string) error { return nil },
	})
	defer pool.Stop()

	msg := db.Message{ID: "msg-transient-bloated", ThreadID: threadID, Content: "run transient test", Status: db.StatusPending, CreatedAt: time.Now()}
	if err := store.InsertMessage(context.Background(), msg); err != nil {
		t.Fatalf("InsertMessage: %v", err)
	}
	if lt := runLiveBurst(context.Background(), pool, threadID, "turn-1", msg.ID); lt.err != nil || lt.outcome != OutcomeCompleted {
		t.Fatalf("turn = (%s, %v), want completed", lt.outcome, lt.err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(sessionsSeen) != 2 || sessionsSeen[0] != validUUID || sessionsSeen[1] != validUUID {
		t.Errorf("expected attempts to preserve session ID %q across retry, got: %v", validUUID, sessionsSeen)
	}
	if prevSess, err := store.GetPreviousSessionID(context.Background(), threadID); err != nil || prevSess != "" {
		t.Errorf("expected previous session ID empty, got %q (err=%v)", prevSess, err)
	}
}

func TestWorker_DualPoolRouting(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                                         string
		effort                                       string
		useFallbackNilLowPool, useFallbackNilMedPool bool
		wantPrimaryCount, wantLowCount, wantMedCount int
	}{
		{name: "LowEffortRoutesToLowPool", effort: "low", wantLowCount: 1},
		{name: "MediumEffortRoutesToMediumPool", effort: "medium", wantMedCount: 1},
		{name: "NormalRoutesToPrimaryPool", effort: "", wantPrimaryCount: 1},
		{name: "FallbackNilLowPoolRoutesToPrimary", effort: "low", useFallbackNilLowPool: true, wantPrimaryCount: 1},
		{name: "FallbackNilMediumPoolRoutesToPrimary", effort: "medium", useFallbackNilMedPool: true, wantPrimaryCount: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			store := testStore(t)
			tmpHome, tempData := t.TempDir(), t.TempDir()
			var primarySpawnCount, lowSpawnCount, medSpawnCount atomic.Int32
			newCountedPool := func(sessID, resp, model string, counter *atomic.Int32) (*runner.UnifiedProcessPool, func()) {
				sp := newScriptedDaemonSpawner(sessID, fmt.Sprintf(`{"event":"result","result":{"status":"SUCCESS","response":%q,"usage":{"total_tokens":5}}}`+"\n", resp))
				oldSpawn := sp.SpawnFn
				sp.SpawnFn = func(ctx context.Context, cfg runner.DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, runner.ProcessHandle, error) {
					counter.Add(1)
					return oldSpawn(ctx, cfg)
				}
				p := runner.NewUnifiedProcessPool(runner.PoolConfig{Model: model}, sp)
				return p, func() { _ = p.Close() }
			}

			primaryPool, closeP := newCountedPool("c1111111-2222-3333-4444-555555555555", "primary", "gemini-3.7-pro", &primarySpawnCount)
			defer closeP()
			var lowPool, medPool runner.AgentPool
			if !tt.useFallbackNilLowPool {
				lp, closeL := newCountedPool("d1111111-2222-3333-4444-555555555555", "low", "gemini-3.8-flash-low", &lowSpawnCount)
				defer closeL()
				lowPool = lp
			}
			if !tt.useFallbackNilMedPool {
				mp, closeM := newCountedPool("f1111111-2222-3333-4444-555555555555", "med", "gemini-3.8-flash-medium", &medSpawnCount)
				defer closeM()
				medPool = mp
			}

			cfg := newTestConfig(func(d *config.ConfigData) {
				d.DataDir, d.LowEffortModel, d.MediumEffortModel = tempData, "gemini-3.8-flash-low", "gemini-3.8-flash-medium"
			})
			pool := New(cfg, WorkerPoolConfig{
				ProcessPool: primaryPool, LowEffortProcessPool: lowPool, MediumEffortProcessPool: medPool,
				SessionManager: session.New(tmpHome, tempData), Store: store,
			})
			pool.Start()
			defer pool.Stop()

			ctx := context.Background()
			threadID := "thread-" + strings.ToLower(tt.name)
			msg := db.Message{ID: "msg-" + strings.ToLower(tt.name), ThreadID: threadID, Content: "run task", Effort: tt.effort, Status: db.StatusPending, CreatedAt: time.Now()}
			if err := store.InsertMessage(ctx, msg); err != nil {
				t.Fatalf("InsertMessage: %v", err)
			}
			if lt := runLiveBurst(ctx, pool, threadID, "turn-1", msg.ID); lt.err != nil || lt.outcome != OutcomeCompleted {
				t.Fatalf("turn = (%s, %v), want completed", lt.outcome, lt.err)
			}
			if p := int(primarySpawnCount.Load()); p != tt.wantPrimaryCount {
				t.Errorf("primarySpawnCount = %d, want %d", p, tt.wantPrimaryCount)
			}
			if l := int(lowSpawnCount.Load()); l != tt.wantLowCount {
				t.Errorf("lowSpawnCount = %d, want %d", l, tt.wantLowCount)
			}
			if m := int(medSpawnCount.Load()); m != tt.wantMedCount {
				t.Errorf("medSpawnCount = %d, want %d", m, tt.wantMedCount)
			}
		})
	}
}

func TestWorker_EphemeralLowEffortPool_SkipsColdStartContextAndRotates(t *testing.T) {
	t.Parallel()
	store := testStore(t)
	tmpHome, tempData := t.TempDir(), t.TempDir()
	primarySessUUID, prevSessUUID := "11111111-1111-1111-1111-111111111111", "99999999-9999-9999-9999-999999999999"

	var spawnSeq int
	var mu sync.Mutex
	var capturedPrompts []string

	lowSpawner := &mockDaemonSpawner{
		SpawnFn: func(ctx context.Context, cfg runner.DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, runner.ProcessHandle, error) {
			mu.Lock()
			spawnSeq++
			seq := spawnSeq
			mu.Unlock()
			sessUUID := fmt.Sprintf("22222222-2222-2222-2222-%012d", seq)
			inR, inW := io.Pipe()
			outR, outW := io.Pipe()
			errR, errW := io.Pipe()
			defer errW.Close()
			go func() {
				defer outW.Close()
				_, _ = outW.Write(fmt.Appendf(nil, "{\"event\":\"init\",\"conversation_id\":%q}\n", sessUUID))
				buf := make([]byte, 16384)
				for {
					n, rErr := inR.Read(buf)
					if rErr != nil {
						return
					}
					if n > 0 {
						mu.Lock()
						capturedPrompts = append(capturedPrompts, string(buf[:n]))
						mu.Unlock()
						_, _ = outW.Write(fmt.Appendf(nil, "{\"event\":\"result\",\"result\":{\"status\":\"SUCCESS\",\"response\":\"ephemeral ok\",\"conversation_id\":%q,\"usage\":{\"total_tokens\":5}}}\n", sessUUID))
					}
				}
			}()
			return inW, outR, errR, newMockProcessHandle(12345 + seq), nil
		},
	}
	primaryPool := runner.NewUnifiedProcessPool(runner.PoolConfig{Model: "gemini-3.7-pro"}, newMockSpawner())
	defer primaryPool.Close()

	lowUnderlying := runner.NewUnifiedProcessPool(runner.PoolConfig{Model: "gemini-3.8-flash-low"}, lowSpawner)
	defer lowUnderlying.Close()

	lowPool := runner.NewInterchangeablePool(lowUnderlying, runner.InterchangeablePoolConfig{WorkerCount: 1, KeyPrefix: "discord:worker"})
	defer lowPool.Close()

	cfg := newTestConfig(func(d *config.ConfigData) { d.DataDir, d.LowEffortModel = tempData, "gemini-3.8-flash-low" })
	pool := New(cfg, WorkerPoolConfig{
		ProcessPool: primaryPool, LowEffortProcessPool: lowPool,
		SessionManager: session.New(tmpHome, tempData), Store: store,
		HistoryFetcher: func(ctx context.Context, channelID string, beforeID string, limit int) ([]HistoryMessage, error) {
			return []HistoryMessage{{ID: "hist-1", AuthorName: "test-user", Content: "prior chat history should not be injected", CreatedAt: time.Now().Add(-5 * time.Minute)}}, nil
		},
	})
	defer pool.Stop()

	threadID := "1560318118792790111"
	ctx := context.Background()
	if err := store.SaveSessionID(ctx, threadID, prevSessUUID); err != nil {
		t.Fatalf("SaveSessionID: %v", err)
	}
	if err := store.RotateSessionID(ctx, threadID, primarySessUUID); err != nil {
		t.Fatalf("RotateSessionID: %v", err)
	}
	if err := store.SaveThreadSummary(ctx, threadID, "Cached summary that must not be injected", "hist-1"); err != nil {
		t.Fatalf("SaveThreadSummary: %v", err)
	}

	for _, d := range []db.Dispatch{
		{ID: "msg-ephem-1", Source: "vanadis", Prompt: "execute vanadis chunk 1", Effort: "low", Status: db.StatusPending, CreatedAt: time.Now(), UpdatedAt: time.Now()},
		{ID: "msg-ephem-2", Source: "vanadis", Prompt: "execute vanadis chunk 2", Effort: "low", Status: db.StatusPending, CreatedAt: time.Now(), UpdatedAt: time.Now()},
	} {
		if _, err := store.InsertDispatch(ctx, d); err != nil {
			t.Fatalf("InsertDispatch: %v", err)
		}
		if lt := runLiveDispatch(ctx, pool, "dispatch-"+d.ID, "turn-"+d.ID, d.ID); lt.err != nil || lt.outcome != OutcomeCompleted {
			t.Fatalf("dispatch %s = (%s, %v), want completed", d.ID, lt.outcome, lt.err)
		}
	}

	// Snapshot under mu: releasing turn 2's lease rotates the worker daemon asynchronously,
	// so the spawner can still be writing spawnSeq and capturedPrompts here.
	mu.Lock()
	prompts, spawns := append([]string(nil), capturedPrompts...), spawnSeq
	mu.Unlock()
	assertEphemeralTurnPrompts(ctx, t, prompts, spawns, store, threadID, primarySessUUID, prevSessUUID)
}

func assertEphemeralTurnPrompts(ctx context.Context, t *testing.T, prompts []string, spawns int, store db.Store, threadID, primarySessUUID, prevSessUUID string) {
	t.Helper()
	if len(prompts) != 2 {
		t.Fatalf("expected 2 captured prompts, got %d", len(prompts))
	}
	for i, p := range prompts {
		if strings.Contains(p, "<THREAD_SUMMARY>") || strings.Contains(p, "Cached summary that must not be injected") {
			t.Errorf("turn %d prompt unexpectedly contained <THREAD_SUMMARY>", i+1)
		}
		if strings.Contains(p, "<CHANNEL_HISTORY>") || strings.Contains(p, "prior chat history should not be injected") {
			t.Errorf("turn %d prompt unexpectedly contained <CHANNEL_HISTORY>", i+1)
		}
		if strings.Contains(p, "<PREVIOUS_SESSION>") || strings.Contains(p, prevSessUUID) {
			t.Errorf("turn %d prompt unexpectedly contained <PREVIOUS_SESSION>", i+1)
		}
	}
	if spawns < 2 {
		t.Errorf("expected worker daemon rotation (spawns >= 2), got %d", spawns)
	}
	currentSess, err := store.GetSessionID(ctx, threadID)
	if err != nil || currentSess != primarySessUUID {
		t.Errorf("expected primary session %s untouched, got %s", primarySessUUID, currentSess)
	}
	turnCount, err := store.GetSessionTurnCount(ctx, threadID)
	if err != nil || turnCount != 0 {
		t.Errorf("expected primary session turn count 0, got %d", turnCount)
	}
}

type mockAcquireLeaseFailPool struct {
	runner.AgentPool
}

func (*mockAcquireLeaseFailPool) AcquireLease(ctx context.Context, targetKey string) (runner.SessionLease, error) {
	return nil, errors.New("lease acquisition failed")
}

func TestWorker_EphemeralHighEffort_FailsBurst(t *testing.T) {
	t.Parallel()
	store := testStore(t)
	tmpHome, tempData := t.TempDir(), t.TempDir()
	primarySessUUID := "11111111-1111-1111-1111-111111111111"

	var spawned atomic.Int32
	spawner := &mockDaemonSpawner{
		SpawnFn: func(ctx context.Context, cfg runner.DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, runner.ProcessHandle, error) {
			spawned.Add(1)
			return nil, nil, nil, nil, errors.New("should not spawn")
		},
	}
	primaryPool := runner.NewUnifiedProcessPool(runner.PoolConfig{Model: "gemini-3.7-pro"}, spawner)
	defer primaryPool.Close()

	cfg := newTestConfig(func(d *config.ConfigData) { d.DataDir = tempData })
	pool := New(cfg, WorkerPoolConfig{
		ProcessPool:    &mockAcquireLeaseFailPool{AgentPool: primaryPool},
		SessionManager: session.New(tmpHome, tempData), Store: store,
	})
	defer pool.Stop()

	threadID := "1560318118792790999"
	ctx := context.Background()
	if err := store.SaveSessionID(ctx, threadID, primarySessUUID); err != nil {
		t.Fatalf("SaveSessionID: %v", err)
	}

	msg := db.Message{
		ID: "msg-ephem-high-fail", ThreadID: threadID, Content: "execute turn with failing lease",
		Effort: "high", Status: db.StatusPending, CreatedAt: time.Now(),
	}
	if err := store.InsertMessage(ctx, msg); err != nil {
		t.Fatalf("InsertMessage: %v", err)
	}
	lt := runLiveBurst(ctx, pool, threadID, "turn-1", msg.ID)
	row, getErr := store.GetMessage(ctx, msg.ID)
	if lt.err != nil || getErr != nil || row == nil || row.Status != db.StatusFailed {
		t.Fatalf("turn = (%s, %v), row = %+v, getErr = %v; want status %s", lt.outcome, lt.err, row, getErr, db.StatusFailed)
	}

	if got := spawned.Load(); got != 0 {
		t.Errorf("expected 0 spawns on primaryPool, got %d", got)
	}
	currentSess, err := store.GetSessionID(ctx, threadID)
	if err != nil || currentSess != primarySessUUID {
		t.Errorf("expected primary session %s untouched, got %s", primarySessUUID, currentSess)
	}
}

type statefulResumeCase struct {
	name   string
	effort string
}

func runStatefulResumeCase(t *testing.T, tc statefulResumeCase) {
	t.Helper()
	store := testStore(t)
	tmpHome, tempData := t.TempDir(), t.TempDir()
	existingSessUUID := "11111111-1111-1111-1111-111111111111"
	rotatedSessUUID := "22222222-2222-2222-2222-222222222222"

	var mu sync.Mutex
	var spawnedSessionID string
	var ephemSpawns atomic.Int32

	statefulSpawner := &mockDaemonSpawner{
		SpawnFn: func(ctx context.Context, cfg runner.DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, runner.ProcessHandle, error) {
			mu.Lock()
			spawnedSessionID = cfg.SessionID
			mu.Unlock()

			inR, inW := io.Pipe()
			outR, outW := io.Pipe()
			errR, errW := io.Pipe()
			defer errW.Close()
			go func() {
				defer outW.Close()
				_, _ = outW.Write(fmt.Appendf(nil, "{\"event\":\"init\",\"conversation_id\":%q}\n", rotatedSessUUID))
				buf := make([]byte, 16384)
				for {
					n, rErr := inR.Read(buf)
					if rErr != nil {
						return
					}
					if n > 0 {
						_, _ = outW.Write(fmt.Appendf(nil, "{\"event\":\"result\",\"result\":{\"status\":\"SUCCESS\",\"response\":\"ok\",\"conversation_id\":%q,\"usage\":{\"total_tokens\":5}}}\n", rotatedSessUUID))
					}
				}
			}()
			return inW, outR, errR, newMockProcessHandle(23456), nil
		},
	}
	ephemSpawner := &mockDaemonSpawner{
		SpawnFn: func(ctx context.Context, cfg runner.DaemonConfig) (io.WriteCloser, io.ReadCloser, io.ReadCloser, runner.ProcessHandle, error) {
			ephemSpawns.Add(1)
			return nil, nil, nil, nil, errors.New("ephemeral pool should not be used")
		},
	}

	primaryPool := runner.NewUnifiedProcessPool(runner.PoolConfig{Model: "gemini-3.7-pro"}, newMockSpawner())
	defer primaryPool.Close()
	statefulLow := runner.NewUnifiedProcessPool(runner.PoolConfig{Model: "gemini-3.8-flash-low"}, statefulSpawner)
	defer statefulLow.Close()
	statefulMed := runner.NewUnifiedProcessPool(runner.PoolConfig{Model: "gemini-3.8-flash-medium"}, statefulSpawner)
	defer statefulMed.Close()
	ephemLowU := runner.NewUnifiedProcessPool(runner.PoolConfig{Model: "gemini-3.8-flash-low"}, ephemSpawner)
	defer ephemLowU.Close()
	ephemLow := runner.NewInterchangeablePool(ephemLowU, runner.InterchangeablePoolConfig{WorkerCount: 1, KeyPrefix: "discord:worker"})
	defer ephemLow.Close()
	ephemMedU := runner.NewUnifiedProcessPool(runner.PoolConfig{Model: "gemini-3.8-flash-medium"}, ephemSpawner)
	defer ephemMedU.Close()
	ephemMed := runner.NewInterchangeablePool(ephemMedU, runner.InterchangeablePoolConfig{WorkerCount: 1, KeyPrefix: "discord:medium-worker"})
	defer ephemMed.Close()

	cfg := newTestConfig(func(d *config.ConfigData) {
		d.DataDir = tempData
		d.LowEffortModel = "gemini-3.8-flash-low"
		d.MediumEffortModel = "gemini-3.8-flash-medium"
	})
	pool := New(cfg, WorkerPoolConfig{
		Pools: map[PoolKey]runner.AgentPool{
			{Ephemeral: false, Effort: "high"}:   primaryPool,
			{Ephemeral: false, Effort: "medium"}: statefulMed,
			{Ephemeral: false, Effort: "low"}:    statefulLow,
			{Ephemeral: true, Effort: "medium"}:  ephemMed,
			{Ephemeral: true, Effort: "low"}:     ephemLow,
		},
		SessionManager: session.New(tmpHome, tempData), Store: store,
	})
	defer pool.Stop()

	threadID := "1560318118792790888-" + tc.effort
	ctx := context.Background()
	if err := store.SaveSessionID(ctx, threadID, existingSessUUID); err != nil {
		t.Fatalf("SaveSessionID: %v", err)
	}

	msg := db.Message{
		ID: "msg-stateful-" + tc.effort, ThreadID: threadID, Content: "execute persistent " + tc.effort,
		Effort: tc.effort, Status: db.StatusPending, CreatedAt: time.Now(),
	}
	if err := store.InsertMessage(ctx, msg); err != nil {
		t.Fatalf("InsertMessage: %v", err)
	}
	if lt := runLiveBurst(ctx, pool, threadID, "turn-1", msg.ID); lt.err != nil || lt.outcome != OutcomeCompleted {
		t.Fatalf("stateful %s turn = (%s, %v), want completed", tc.effort, lt.outcome, lt.err)
	}
	pool.Stop()

	if got := ephemSpawns.Load(); got != 0 {
		t.Errorf("expected 0 spawns on ephemeral pools, got %d", got)
	}
	mu.Lock()
	gotSpawned := spawnedSessionID
	mu.Unlock()
	if gotSpawned != existingSessUUID {
		t.Errorf("expected spawner to receive existing session %s, got %s", existingSessUUID, gotSpawned)
	}
	currentSess, err := store.GetSessionID(ctx, threadID)
	if err != nil || currentSess != rotatedSessUUID {
		t.Errorf("expected rotated session %s persisted in DB, got %s (err=%v)", rotatedSessUUID, currentSess, err)
	}
	turnCount, err := store.GetSessionTurnCount(ctx, threadID)
	if err != nil || turnCount != 1 {
		t.Errorf("expected session turn count 1 in DB, got %d (err=%v)", turnCount, err)
	}
}

func TestWorker_StatefulLowAndMediumPools_ResumeAndPersistSessions(t *testing.T) {
	t.Parallel()
	tests := []statefulResumeCase{
		{"stateful_low", "low"},
		{"stateful_medium", "medium"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runStatefulResumeCase(t, tc)
		})
	}
}

func TestWorker_ResolveExecutionPool_EphemeralRouting_TableDriven(t *testing.T) {
	t.Parallel()
	primaryPool := &runner.UnifiedProcessPool{}
	lowStateful := &runner.UnifiedProcessPool{}
	medStateful := &runner.UnifiedProcessPool{}
	lowEphem := &runner.UnifiedProcessPool{}
	medEphem := &runner.UnifiedProcessPool{}

	tests := []struct {
		name        string
		dispatch    *db.Dispatch
		burst       []db.Message
		wantPool    runner.AgentPool
		wantPoolKey PoolKey
	}{
		{
			name:        "dispatch with low effort routes to ephemeral low pool",
			dispatch:    &db.Dispatch{Effort: "low"},
			wantPool:    lowEphem,
			wantPoolKey: PoolKey{Ephemeral: true, Effort: "low"},
		},
		{
			name:        "dispatch with medium effort routes to ephemeral medium pool",
			dispatch:    &db.Dispatch{Effort: "medium"},
			wantPool:    medEphem,
			wantPoolKey: PoolKey{Ephemeral: true, Effort: "medium"},
		},
		{
			name:        "stateful dispatch with low effort routes to stateful low pool",
			dispatch:    &db.Dispatch{SessionID: "hb-sess-1", Effort: "low"},
			wantPool:    lowStateful,
			wantPoolKey: PoolKey{Ephemeral: false, Effort: "low"},
		},
		{
			name:        "stateful dispatch with medium effort routes to stateful medium pool",
			dispatch:    &db.Dispatch{SessionID: "hb-sess-2", Effort: "medium"},
			wantPool:    medStateful,
			wantPoolKey: PoolKey{Ephemeral: false, Effort: "medium"},
		},
		{
			name:        "message burst with low effort routes to stateful low pool",
			burst:       []db.Message{{ID: "m1", Effort: "low"}},
			wantPool:    lowStateful,
			wantPoolKey: PoolKey{Ephemeral: false, Effort: "low"},
		},
		{
			name:        "message burst with medium effort routes to stateful medium pool",
			burst:       []db.Message{{ID: "m1", Effort: "medium"}},
			wantPool:    medStateful,
			wantPoolKey: PoolKey{Ephemeral: false, Effort: "medium"},
		},
		{
			name:        "message burst with high effort routes to stateful high pool",
			burst:       []db.Message{{ID: "m1", Effort: "high"}},
			wantPool:    primaryPool,
			wantPoolKey: PoolKey{Ephemeral: false, Effort: "high"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			wp := &WorkerPool{
				pools: map[PoolKey]runner.AgentPool{
					{Ephemeral: false, Effort: "high"}:   primaryPool,
					{Ephemeral: false, Effort: "medium"}: medStateful,
					{Ephemeral: false, Effort: "low"}:    lowStateful,
					{Ephemeral: true, Effort: "medium"}:  medEphem,
					{Ephemeral: true, Effort: "low"}:     lowEphem,
				},
			}
			te := &turnExecution{
				pool:     wp,
				threadID: "thread-ephem-test",
				dispatch: tc.dispatch,
				burst:    tc.burst,
			}

			activePool, poolKey, err := te.resolveExecutionPool()
			if err != nil {
				t.Fatalf("resolveExecutionPool() unexpected error: %v", err)
			}
			if activePool != tc.wantPool {
				t.Errorf("activePool = %v, want %v", activePool, tc.wantPool)
			}
			if poolKey != tc.wantPoolKey {
				t.Errorf("poolKey = %+v, want %+v", poolKey, tc.wantPoolKey)
			}
		})
	}
}

func TestWorker_ResolveTurnPolicy_ParentChannelFallback_TableDriven(t *testing.T) {
	t.Parallel()
	CacheDiscordChannel(&discordgo.Channel{
		ID:   "5566778899",
		Name: "aerial-dev",
		Type: discordgo.ChannelTypeGuildText,
	})

	tests := []struct {
		name              string
		threadID          string
		parentChannelID   string
		wantEffectiveName string
	}{
		{
			name:              "custom session key with parent channel metadata resolves parent name",
			threadID:          "heartbeat-session-123",
			parentChannelID:   "5566778899",
			wantEffectiveName: "aerial-dev",
		},
		{
			name:              "custom session key without parent channel metadata has empty effective name",
			threadID:          "custom-key-no-parent",
			parentChannelID:   "",
			wantEffectiveName: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pool := &WorkerPool{
				cfg: WorkerPoolConfig{
					ResolveChannelPolicy: func(channelID, channelName string) config.ChannelPolicy {
						return config.ChannelPolicy{Mode: "channel"}
					},
				},
			}
			te := &turnExecution{
				pool:     pool,
				threadID: tc.threadID,
				burst: []db.Message{
					{
						ID:        "msg-fallback",
						ThreadID:  tc.threadID,
						ChannelID: tc.parentChannelID,
					},
				},
			}
			if !te.resolveTurnPolicy() {
				t.Fatal("expected resolveTurnPolicy to return true")
			}
			if te.effectiveName != tc.wantEffectiveName {
				t.Errorf("te.effectiveName = %q, want %q", te.effectiveName, tc.wantEffectiveName)
			}
		})
	}
}

func TestWorker_EvaluateAmbientWake_HTTPAndSilent_TableDriven(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		authorID      string
		isThread      bool
		mode          string
		burst         []db.Message
		wantSkipClass bool
	}{
		{
			name:          "standard user message in channel mode is evaluated for ambient",
			authorID:      "user-1",
			isThread:      false,
			mode:          "channel",
			wantSkipClass: false,
		},
		{
			name:     "multi-message ambient burst in channel mode is evaluated for ambient",
			isThread: false,
			mode:     "channel",
			burst: []db.Message{
				{ID: "msg-ambient-1", AuthorID: "user-1", Content: "first ambient message"},
				{ID: "msg-ambient-2", AuthorID: "user-2", Content: "second ambient message"},
			},
			wantSkipClass: false,
		},
		{
			name:          "http-client author message skips ambient classifier",
			authorID:      "http-client",
			isThread:      false,
			mode:          "channel",
			wantSkipClass: true,
		},
		{
			name:          "thread message skips channel ambient classifier",
			authorID:      "user-1",
			isThread:      true,
			mode:          "channel",
			wantSkipClass: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pool := &WorkerPool{
				cfg: WorkerPoolConfig{
					Classifier: classifier.New(nil),
				},
			}
			burst := tc.burst
			if len(burst) == 0 {
				burst = []db.Message{
					{
						ID:       "msg-ambient",
						AuthorID: tc.authorID,
						Content:  "ambient message text",
					},
				}
			}
			te := &turnExecution{
				pool:     pool,
				threadID: "chan-ambient-test",
				isThread: tc.isThread,
				policy:   config.ChannelPolicy{Mode: tc.mode},
				burst:    burst,
			}

			if gotExit := te.evaluateAmbientWake(); gotExit != !tc.wantSkipClass {
				t.Errorf("evaluateAmbientWake() = %v, want %v", gotExit, !tc.wantSkipClass)
			}
			defer te.stopIndicators()
			if tc.wantSkipClass {
				if te.wakeInfos != nil {
					t.Errorf("expected ambient wake to be skipped, but wakeInfos was populated: %v", te.wakeInfos)
				}
			} else if te.wakeInfos == nil {
				t.Errorf("expected ambient wake to be evaluated, but wakeInfos was nil")
			}
		})
	}
}

type publishTurnCompletedCase struct {
	name           string
	sessionID      string
	conversationID string
	source         string
	status         string
	durationMs     int64
	usage          *runner.TokenUsage
	wantErr        bool
	errContains    string
	wantSubject    string
	wantSource     string
	wantStatus     string
	wantDurationMs int64
	wantInputTok   int
	wantOutputTok  int
	wantTotalTok   int
}

type turnCompletedDelivery struct {
	subject string
	event   pubsub.TurnCompletedEvent
}

type turnCompletedTracker struct {
	eventsChan chan turnCompletedDelivery
}

func newTurnCompletedTracker(t *testing.T, bus pubsub.Bus, topic, subID string) *turnCompletedTracker {
	t.Helper()
	tracker := &turnCompletedTracker{
		eventsChan: make(chan turnCompletedDelivery, 10),
	}
	_, err := bus.Subscribe(context.Background(), topic, subID, func(_ context.Context, msg pubsub.Message) error {
		var ev pubsub.TurnCompletedEvent
		if uErr := json.Unmarshal(msg.Data(), &ev); uErr == nil {
			tracker.eventsChan <- turnCompletedDelivery{
				subject: msg.Subject(),
				event:   ev,
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("failed to subscribe to memory bus: %v", err)
	}
	return tracker
}

func (tr *turnCompletedTracker) waitForFirst(t *testing.T) turnCompletedDelivery {
	t.Helper()
	select {
	case d := <-tr.eventsChan:
		return d
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for turn completed event")
		return turnCompletedDelivery{}
	}
}

func assertPublishTurnCompletedScenario(t *testing.T, tc publishTurnCompletedCase) {
	t.Helper()
	pool := &WorkerPool{}
	memBus := pubsub.NewMemoryBus()
	defer memBus.Close()
	pool.SetEventBus(memBus)
	tracker := newTurnCompletedTracker(t, memBus, "aerial.turn.*", "test-sub")

	err := pool.publishTurnCompleted(context.Background(), tc.sessionID, tc.conversationID, tc.source, tc.status, tc.durationMs, tc.usage)
	if tc.wantErr {
		if err == nil {
			t.Fatalf("expected error containing %q, got nil", tc.errContains)
		}
		if !strings.Contains(err.Error(), tc.errContains) {
			t.Fatalf("expected error containing %q, got: %v", tc.errContains, err)
		}
		return
	}
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	gotMsg := tracker.waitForFirst(t)
	if gotMsg.subject != tc.wantSubject {
		t.Errorf("subject = %q, want %q", gotMsg.subject, tc.wantSubject)
	}
	if gotMsg.event.SessionID != strings.TrimSpace(tc.sessionID) {
		t.Errorf("event.SessionID = %q, want %q", gotMsg.event.SessionID, tc.sessionID)
	}
	if gotMsg.event.ConversationID != strings.TrimSpace(tc.conversationID) {
		t.Errorf("event.ConversationID = %q, want %q", gotMsg.event.ConversationID, tc.conversationID)
	}
	if gotMsg.event.Source != tc.wantSource {
		t.Errorf("event.Source = %q, want %q", gotMsg.event.Source, tc.wantSource)
	}
	if gotMsg.event.Status != tc.wantStatus {
		t.Errorf("event.Status = %q, want %q", gotMsg.event.Status, tc.wantStatus)
	}
	if gotMsg.event.DurationMs != tc.wantDurationMs {
		t.Errorf("event.DurationMs = %d, want %d", gotMsg.event.DurationMs, tc.wantDurationMs)
	}
	if gotMsg.event.InputTokens != tc.wantInputTok {
		t.Errorf("event.InputTokens = %d, want %d", gotMsg.event.InputTokens, tc.wantInputTok)
	}
	if gotMsg.event.OutputTokens != tc.wantOutputTok {
		t.Errorf("event.OutputTokens = %d, want %d", gotMsg.event.OutputTokens, tc.wantOutputTok)
	}
	if gotMsg.event.TotalTokens != tc.wantTotalTok {
		t.Errorf("event.TotalTokens = %d, want %d", gotMsg.event.TotalTokens, tc.wantTotalTok)
	}
	if gotMsg.event.CompletedAt.IsZero() {
		t.Errorf("expected non-zero CompletedAt")
	}
}

func TestWorkerPool_PublishTurnCompleted_Scenarios(t *testing.T) {
	t.Parallel()
	tests := []publishTurnCompletedCase{
		{
			name:        "empty session id returns error",
			sessionID:   "",
			wantErr:     true,
			errContains: "empty session id",
		},
		{
			name:        "whitespace session id returns error",
			sessionID:   "   ",
			wantErr:     true,
			errContains: "empty session id",
		},
		{
			name:           "successful publish with explicit source",
			sessionID:      "sess-voice-1",
			conversationID: "conv-voice-1",
			source:         "voice",
			status:         "success",
			durationMs:     1250,
			usage:          &runner.TokenUsage{InputTokens: 100, OutputTokens: 50, TotalTokens: 150},
			wantErr:        false,
			wantSubject:    "aerial.turn.completed",
			wantSource:     "voice",
			wantStatus:     "success",
			wantDurationMs: 1250,
			wantInputTok:   100,
			wantOutputTok:  50,
			wantTotalTok:   150,
		},
		{
			name:           "successful publish defaults empty source to discord",
			sessionID:      "sess-discord-1",
			conversationID: "conv-discord-1",
			source:         "",
			status:         "failed",
			durationMs:     500,
			usage:          nil,
			wantErr:        false,
			wantSubject:    "aerial.turn.completed",
			wantSource:     "discord",
			wantStatus:     "failed",
			wantDurationMs: 500,
			wantInputTok:   0,
			wantOutputTok:  0,
			wantTotalTok:   0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertPublishTurnCompletedScenario(t, tc)
		})
	}
}

func TestWorkerPool_ProcessInteractiveTurn_PublishesTurnCompleted(t *testing.T) {
	t.Parallel()
	store := testStore(t)
	memBus := pubsub.NewMemoryBus()
	defer memBus.Close()
	tracker := newTurnCompletedTracker(t, memBus, "aerial.turn.*", "interactive-sub")

	threadID := "thread-turn-completed-test"
	expectedSessID := "sess-interactive-completed-123"

	pool := NewWorkerPool(WorkerPoolConfig{
		Store:        store,
		EventBus:     memBus,
		DeliveryFunc: noopDelivery,
		TypingFunc:   noopTyping,
		RunnerFunc: func(ctx context.Context, agyBin, prompt, sessionID, apiKey, model string, timeoutMinutes int) (string, string, int, error) {
			return mockJSONResponse(expectedSessID, "Task finished cleanly!"), "", 0, nil
		},
	})
	defer pool.Stop()

	msg := db.Message{
		ID:        "msg-interactive-1",
		ThreadID:  threadID,
		AuthorID:  "user-1",
		Content:   "Hello from interactive turn",
		Status:    db.StatusPending,
		CreatedAt: time.Now().UTC(),
	}
	if err := insertMessage(store, msg); err != nil {
		t.Fatalf("insertMessage: %v", err)
	}

	if lt := runLiveBurst(context.Background(), pool, threadID, "turn-1", msg.ID); lt.err != nil || lt.outcome != OutcomeCompleted {
		t.Fatalf("turn = (%s, %v), want completed", lt.outcome, lt.err)
	}

	gotMsg := tracker.waitForFirst(t)
	if gotMsg.subject != "aerial.turn.completed" {
		t.Errorf("subject = %q, want %q", gotMsg.subject, "aerial.turn.completed")
	}
	if gotMsg.event.SessionID != expectedSessID {
		t.Errorf("event.SessionID = %q, want %q", gotMsg.event.SessionID, expectedSessID)
	}
	if gotMsg.event.ConversationID != threadID {
		t.Errorf("event.ConversationID = %q, want %q", gotMsg.event.ConversationID, threadID)
	}
	if gotMsg.event.Source != "discord" {
		t.Errorf("event.Source = %q, want %q", gotMsg.event.Source, "discord")
	}
	if gotMsg.event.Status != "success" {
		t.Errorf("event.Status = %q, want %q", gotMsg.event.Status, "success")
	}
	if gotMsg.event.CompletedAt.IsZero() {
		t.Errorf("expected non-zero CompletedAt")
	}
}

func TestTurnExecution_CreateOneShotSchedule_JetStream(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	memBus := pubsub.NewMemoryBus()
	defer memBus.Close()
	if err := pubsub.EnsureCoreStreams(ctx, memBus); err != nil {
		t.Fatalf("EnsureCoreStreams: %v", err)
	}

	done := make(chan struct{}, 1)
	var gotArgs pubsub.HaroOneShotJobArgs
	var gotSubject string
	_, err := memBus.Subscribe(ctx, "aerial.jobs.>", "test-oneshot-sub", func(_ context.Context, msg pubsub.Message) error {
		gotSubject = msg.Subject()
		if err := json.Unmarshal(msg.Data(), &gotArgs); err != nil {
			return err
		}
		select {
		case done <- struct{}{}:
		default:
		}
		return nil
	})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}

	pool := &WorkerPool{
		eventBus: memBus,
	}
	te := &turnExecution{
		pool: pool,
	}

	runAt := time.Date(2026, 11, 14, 18, 0, 0, 0, time.UTC)
	schedReq := oneShotScheduleRequest{
		ID:       "retry-task-123",
		ThreadID: "thread-456",
		Prompt:   "retry prompt",
		Effort:   "high",
		RunAt:    runAt,
	}
	if err := te.createOneShotSchedule(schedReq); err != nil {
		t.Fatalf("createOneShotSchedule: %v", err)
	}

	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("timeout waiting for haro one shot job message")
	}

	if gotSubject != pubsub.SubjectHaroOneShotJob {
		t.Errorf("subject = %q, want %q", gotSubject, pubsub.SubjectHaroOneShotJob)
	}
	if gotArgs.ID != "retry-task-123" {
		t.Errorf("args.ID = %q, want %q", gotArgs.ID, "retry-task-123")
	}
	if gotArgs.ThreadID != "thread-456" {
		t.Errorf("args.ThreadID = %q, want %q", gotArgs.ThreadID, "thread-456")
	}
	if gotArgs.Prompt != "retry prompt" {
		t.Errorf("args.Prompt = %q, want %q", gotArgs.Prompt, "retry prompt")
	}
	if gotArgs.Effort != "high" {
		t.Errorf("args.Effort = %q, want %q", gotArgs.Effort, "high")
	}
	if !gotArgs.RunAt.Equal(runAt) {
		t.Errorf("args.RunAt = %v, want %v", gotArgs.RunAt, runAt)
	}
}

// wallClockResetIn renders a Claude-style "3:04 PM" reset clock d from now in
// America/Los_Angeles, so wall-clock reset rows never land inside the <=90s
// capacity window regardless of when the suite runs.
func wallClockResetIn(t *testing.T, d time.Duration) string {
	t.Helper()
	loc, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatalf("load location: %v", err)
	}
	return time.Now().Add(d).In(loc).Format("3:04 PM")
}

func TestWorkerPool_EvaluateIngressWake(t *testing.T) {
	t.Parallel()

	// 1. Nil pool returns true, ""
	var nilPool *WorkerPool
	should, reason := nilPool.EvaluateIngressWake(context.Background(), "th-1", db.Message{})
	if !should {
		t.Errorf("nilPool: should = false, want true")
	}
	if reason != "" {
		t.Errorf("nilPool: reason = %q, want empty", reason)
	}

	// 2. Ignored channel returns false, "[IGNORE]" and invokes OnMessageCompleted
	var completedMsgID string
	var completedStatus string
	poolIgnored := NewWorkerPool(WorkerPoolConfig{
		ResolveChannelPolicy: func(channelID, channelName string) config.ChannelPolicy {
			return config.ChannelPolicy{Mode: "ignore"}
		},
		OnMessageCompleted: func(msg db.Message, finalStatus string) {
			completedMsgID = msg.ID
			completedStatus = finalStatus
		},
	})
	msgIgnored := db.Message{ID: "msg-ign-1", ThreadID: "th-ignored", Content: "ignore this"}
	should, reason = poolIgnored.EvaluateIngressWake(context.Background(), "th-ignored", msgIgnored)
	if should {
		t.Errorf("poolIgnored: should = true, want false")
	}
	if reason != "[IGNORE]" {
		t.Errorf("poolIgnored: reason = %q, want [IGNORE]", reason)
	}
	if completedMsgID != "msg-ign-1" || completedStatus != db.StatusCompleted {
		t.Errorf("poolIgnored: completed = (%s, %s), want (msg-ign-1, completed)", completedMsgID, completedStatus)
	}

	// 3. HTTP client burst skips ambient check and returns true, ""
	msgHTTP := db.Message{ID: "msg-http-1", AuthorID: httpClientAuthorID, Content: "prompt"}
	should, reason = poolIgnored.EvaluateIngressWake(context.Background(), "th-ignored", msgHTTP)
	if !should {
		t.Errorf("msgHTTP: should = false, want true")
	}
	if reason != "" {
		t.Errorf("msgHTTP: reason = %q, want empty", reason)
	}

	// 4. Channel-mode ambient message (score < threshold) returns false, "[AMBIENT ...]"
	clsAmbient := classifier.New(nil)
	clsAmbient.LLMFunc = func(ctx context.Context, model, prompt string) (string, error) {
		return `{"confidence": 0.15, "reason": "ambient conversation"}`, nil
	}
	th := 0.75
	var completedAmbientID string
	poolAmbient := NewWorkerPool(WorkerPoolConfig{
		ResolveChannelPolicy: func(channelID, channelName string) config.ChannelPolicy {
			return config.ChannelPolicy{
				Mode:                 "channel",
				WakeMode:             "classifier",
				AmbientWakeThreshold: &th,
			}
		},
		Classifier: clsAmbient,
		OnMessageCompleted: func(msg db.Message, finalStatus string) {
			completedAmbientID = msg.ID
		},
	})
	msgAmbient := db.Message{ID: "msg-amb-1", ThreadID: "th-channel", Content: "how is everyone doing"}
	should, reason = poolAmbient.EvaluateIngressWake(context.Background(), "th-channel", msgAmbient)
	if should {
		t.Errorf("poolAmbient: should = true, want false")
	}
	if !strings.Contains(reason, "[AMBIENT score=0.15/0.75") {
		t.Errorf("poolAmbient: reason = %q, want to contain [AMBIENT score=0.15/0.75", reason)
	}
	if completedAmbientID != "msg-amb-1" {
		t.Errorf("poolAmbient: completedMsgID = %q, want msg-amb-1", completedAmbientID)
	}

	// 5. Channel-mode wake message (score >= threshold) returns true, ""
	clsWake := classifier.New(nil)
	clsWake.LLMFunc = func(ctx context.Context, model, prompt string) (string, error) {
		return `{"confidence": 0.90, "reason": "assistant query"}`, nil
	}
	poolWake := NewWorkerPool(WorkerPoolConfig{
		ResolveChannelPolicy: func(channelID, channelName string) config.ChannelPolicy {
			return config.ChannelPolicy{
				Mode:                 "channel",
				WakeMode:             "classifier",
				AmbientWakeThreshold: &th,
			}
		},
		Classifier: clsWake,
	})
	msgWake := db.Message{ID: "msg-wake-1", ThreadID: "th-channel", Content: "can you fix this error"}
	should, reason = poolWake.EvaluateIngressWake(context.Background(), "th-channel", msgWake)
	if !should {
		t.Errorf("poolWake: should = false, want true")
	}
	if reason != "" {
		t.Errorf("poolWake: reason = %q, want empty", reason)
	}
}

func TestTurnExecution_NilReceiverAndCancelledAmbientPlan(t *testing.T) {
	t.Parallel()

	var nilTE *turnExecution
	nilTE.touchSessionIDLocked("sess-1")
	if got := nilTE.touchedSessionIDs(); got != nil {
		t.Errorf("nil touchedSessionIDs() = %v, want nil", got)
	}
	nilTE.enqueueTranscriptPublish()
	nilTE.setInterruptReason("cancelled")
	if got := nilTE.getInterruptReason(); got != "" {
		t.Errorf("nil getInterruptReason() = %q, want empty", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	te := &turnExecution{
		pool:        &WorkerPool{ctx: ctx},
		threadID:    "th-cancelled-ambient",
		triggerType: "discord",
		execStart:   time.Now(),
	}
	if !te.handleAllAmbientPlan() {
		t.Error("handleAllAmbientPlan() = false on cancelled pool context, want true")
	}
}
