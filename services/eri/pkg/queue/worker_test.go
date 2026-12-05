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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/pubsubtest"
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

	assert.NotNil(t, pool.ProcessPool(), "expected non-nil ProcessPool")
	var nilPool *WorkerPool
	assert.Nil(t, nilPool.ProcessPool(), "expected nil ProcessPool for nil WorkerPool")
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
	require.NoError(t, store.SaveSessionID(ctx, "thread-with-sess", expectedSessID), "SaveSessionID")
	for _, m := range []db.Message{
		{ID: "msg-with-sess", ThreadID: "thread-with-sess", Content: "Resume turn", Status: db.StatusPending, CreatedAt: time.Now()},
		{ID: "msg-fresh", ThreadID: "thread-fresh", Content: "First turn", Status: db.StatusPending, CreatedAt: time.Now()},
	} {
		require.NoError(t, store.InsertMessage(ctx, m), "InsertMessage")
		lt := runLiveBurst(ctx, pool, m.ThreadID, "turn-"+m.ID, m.ID)
		require.NoError(t, lt.err, "turn %s", m.ID)
		require.Equal(t, OutcomeCompleted, lt.outcome, "turn %s", m.ID)
	}

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, capturedConfigs, 2)
	assert.Equal(t, expectedSessID, capturedConfigs[0].SessionID)
	assert.Empty(t, capturedConfigs[1].SessionID)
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
				require.NoError(t, os.WriteFile(binPath, []byte(tc.script), 0o755), "WriteFile")
			}
			cfg := newTestConfig(func(d *config.ConfigData) { d.AgyBin, d.DataDir = binPath, tempData })
			pool := New(cfg, WorkerPoolConfig{
				SessionManager: session.New(tmpHome, tempData), Store: store,
				MaxAttempts: 1,
			})
			defer pool.Stop()

			ctx := context.Background()
			require.NoError(t, store.SaveSessionID(ctx, tc.threadID, tc.sessID), "SaveSessionID")
			msg := db.Message{ID: "msg-" + tc.threadID, ThreadID: tc.threadID, Content: "fail", Status: db.StatusPending, CreatedAt: time.Now()}
			require.NoError(t, store.InsertMessage(ctx, msg), "InsertMessage")
			lt := runLiveBurst(ctx, pool, tc.threadID, "turn-1", msg.ID)
			row, getErr := store.GetMessage(ctx, msg.ID)
			require.NoError(t, lt.err, "turn = (%s, %v), row = %+v, getErr = %v; want the row FAILED", lt.outcome, lt.err, row, getErr)
			require.NoError(t, getErr, "turn = (%s, %v), row = %+v, getErr = %v; want the row FAILED", lt.outcome, lt.err, row, getErr)
			require.NotNil(t, row, "turn = (%s, %v), row = %+v, getErr = %v; want the row FAILED", lt.outcome, lt.err, row, getErr)
			require.Equal(t, db.StatusFailed, row.Status, "turn = (%s, %v), row = %+v, getErr = %v; want the row FAILED", lt.outcome, lt.err, row, getErr)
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
		if assert.NoError(t, err) && assert.NotNil(t, dbMsg) {
			assert.Contains(t, dbMsg.ErrorMessage, "[QUOTA_PAUSED", "expected [QUOTA_PAUSED], got msg=%v", dbMsg)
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
		assert.True(t, found, "expected one-shot retry with [QUOTA_RETRY]")
	}
}

func assertPersistentMetrics(t *testing.T, tc persistentDaemonTurnCase, pool *WorkerPool) {
	t.Helper()
	if !tc.checkMetrics {
		return
	}
	if assert.NotNil(t, pool.ProcessPool(), "expected daemon for %s", tc.threadID) {
		_, ok := pool.ProcessPool().Get(tc.threadID)
		assert.True(t, ok, "expected daemon for %s", tc.threadID)
	}
	rec := httptest.NewRecorder()
	metrics.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/metrics", nil))
	b := rec.Body.String()
	assert.Contains(t, b, `source="discord"`, "metrics missing expected discord labels")
	assert.Contains(t, b, `aerial_brain_runner_executions_total{`, "metrics missing expected discord labels")
	assert.Contains(t, b, `aerial_brain_runner_duration_seconds_bucket{`, "metrics missing expected discord labels")
}

func assertPersistentDaemonTurnChecks(t *testing.T, tc persistentDaemonTurnCase, pool *WorkerPool, store db.Store, deliveredText, msgID string, getOneShots func(string) []oneShotScheduleRequest) {
	t.Helper()
	assertPersistentMetrics(t, tc, pool)
	if tc.wantDeliveredSubstr != "" {
		assert.Contains(t, deliveredText, tc.wantDeliveredSubstr)
	}
	if tc.wantSavedSession != "" {
		s, err := store.GetSessionID(context.Background(), tc.threadID)
		assert.NoError(t, err, "GetSessionID")
		assert.Equal(t, tc.wantSavedSession, s, "saved session")
	}
	if tc.expectSessionReject != "" {
		s, err := store.GetSessionID(context.Background(), tc.threadID)
		if err == nil {
			require.NotEqual(t, tc.expectSessionReject, s)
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
		require.NoError(t, store.SaveSessionID(context.Background(), tc.threadID, tc.presetSessionInDB), "SaveSessionID")
	}
	if tc.transcriptContent != "" {
		sessDir := filepath.Join(tempData, "brain", tc.daemonUUID, ".system_generated", "logs")
		require.NoError(t, os.MkdirAll(sessDir, 0o755), "MkdirAll")
		// Stamp transcript steps when the file is written, not when the table literal is built:
		// parallel subtests can wait well past the worker's 10s transcript cutoff for a slot.
		content := strings.ReplaceAll(tc.transcriptContent, transcriptWrittenAtToken, time.Now().UTC().Format(time.RFC3339Nano))
		require.NoError(t, os.WriteFile(filepath.Join(sessDir, "transcript.jsonl"), []byte(content), 0o644), "WriteFile")
	}
	if tc.foreignDiskUUID != "" {
		brainDir := filepath.Join(tempData, "brain", tc.foreignDiskUUID)
		require.NoError(t, os.MkdirAll(brainDir, 0o755), "MkdirAll")
		ft := time.Now().Add(5 * time.Second)
		require.NoError(t, os.Chtimes(brainDir, ft, ft), "Chtimes")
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
	require.NoError(t, store.InsertMessage(ctx, msg), "InsertMessage")
	lt := runLiveBurst(ctx, pool, tc.threadID, "turn-1", msgID)
	row, getErr := store.GetMessage(ctx, msgID)
	require.NoError(t, lt.err, "turn = (%s, %v), row = %+v, getErr = %v; want status %s", lt.outcome, lt.err, row, getErr, tc.expectedFinalStatus)
	require.NoError(t, getErr, "turn = (%s, %v), row = %+v, getErr = %v; want status %s", lt.outcome, lt.err, row, getErr, tc.expectedFinalStatus)
	require.NotNil(t, row, "turn = (%s, %v), row = %+v, getErr = %v; want status %s", lt.outcome, lt.err, row, getErr, tc.expectedFinalStatus)
	require.Equal(t, tc.expectedFinalStatus, row.Status, "turn = (%s, %v), row = %+v, getErr = %v; want status %s", lt.outcome, lt.err, row, getErr, tc.expectedFinalStatus)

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
	require.NoError(t, os.MkdirAll(sessDir, 0o755), "MkdirAll")
	transcriptFile := filepath.Join(sessDir, "transcript.jsonl")
	require.NoError(t, os.WriteFile(transcriptFile, []byte(fmt.Sprintf(`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"hello"}
{"step_index":100,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","content":"working...","created_at":%q}
`, time.Now().UTC().Format(time.RFC3339))), 0o644), "WriteFile")

	cfg := newTestConfig(func(d *config.ConfigData) { d.DataDir = tempData })
	threadID := "thread-transient-bloat-rotation"
	require.NoError(t, store.SaveSessionID(context.Background(), threadID, validUUID), "SaveSessionID")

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
	require.NoError(t, store.InsertMessage(context.Background(), msg), "InsertMessage")
	lt := runLiveBurst(context.Background(), pool, threadID, "turn-1", msg.ID)
	require.NoError(t, lt.err, "turn")
	require.Equal(t, OutcomeCompleted, lt.outcome, "turn")

	mu.Lock()
	defer mu.Unlock()
	assert.Len(t, sessionsSeen, 2, "expected attempts to preserve session ID %q across retry, got: %v", validUUID, sessionsSeen)
	assert.Equal(t, validUUID, sessionsSeen[0], "expected attempts to preserve session ID %q across retry, got: %v", validUUID, sessionsSeen)
	assert.Equal(t, validUUID, sessionsSeen[1], "expected attempts to preserve session ID %q across retry, got: %v", validUUID, sessionsSeen)
	prevSess, err := store.GetPreviousSessionID(context.Background(), threadID)
	assert.NoError(t, err, "GetPreviousSessionID")
	assert.Empty(t, prevSess, "expected previous session ID empty")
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
			require.NoError(t, store.InsertMessage(ctx, msg), "InsertMessage")
			lt := runLiveBurst(ctx, pool, threadID, "turn-1", msg.ID)
			require.NoError(t, lt.err, "turn")
			require.Equal(t, OutcomeCompleted, lt.outcome, "turn")
			assert.Equal(t, tt.wantPrimaryCount, int(primarySpawnCount.Load()))
			assert.Equal(t, tt.wantLowCount, int(lowSpawnCount.Load()))
			assert.Equal(t, tt.wantMedCount, int(medSpawnCount.Load()))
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
	require.NoError(t, store.SaveSessionID(ctx, threadID, prevSessUUID), "SaveSessionID")
	require.NoError(t, store.RotateSessionID(ctx, threadID, primarySessUUID), "RotateSessionID")
	require.NoError(t, store.SaveThreadSummary(ctx, threadID, "Cached summary that must not be injected", "hist-1"), "SaveThreadSummary")

	for _, d := range []db.Dispatch{
		{ID: "msg-ephem-1", Source: "vanadis", Prompt: "execute vanadis chunk 1", Effort: "low", Status: db.StatusPending, CreatedAt: time.Now(), UpdatedAt: time.Now()},
		{ID: "msg-ephem-2", Source: "vanadis", Prompt: "execute vanadis chunk 2", Effort: "low", Status: db.StatusPending, CreatedAt: time.Now(), UpdatedAt: time.Now()},
	} {
		_, err := store.InsertDispatch(ctx, d)
		require.NoError(t, err, "InsertDispatch")
		lt := runLiveDispatch(ctx, pool, "dispatch-"+d.ID, "turn-"+d.ID, d.ID)
		require.NoError(t, lt.err, "dispatch %s", d.ID)
		require.Equal(t, OutcomeCompleted, lt.outcome, "dispatch %s", d.ID)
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
	require.Len(t, prompts, 2)
	for i, p := range prompts {
		assert.NotContains(t, p, "<THREAD_SUMMARY>", "turn %d prompt unexpectedly contained <THREAD_SUMMARY>", i+1)
		assert.NotContains(t, p, "Cached summary that must not be injected", "turn %d prompt unexpectedly contained <THREAD_SUMMARY>", i+1)
		assert.NotContains(t, p, "<CHANNEL_HISTORY>", "turn %d prompt unexpectedly contained <CHANNEL_HISTORY>", i+1)
		assert.NotContains(t, p, "prior chat history should not be injected", "turn %d prompt unexpectedly contained <CHANNEL_HISTORY>", i+1)
		assert.NotContains(t, p, "<PREVIOUS_SESSION>", "turn %d prompt unexpectedly contained <PREVIOUS_SESSION>", i+1)
		assert.NotContains(t, p, prevSessUUID, "turn %d prompt unexpectedly contained <PREVIOUS_SESSION>", i+1)
	}
	assert.GreaterOrEqual(t, spawns, 2)
	currentSess, err := store.GetSessionID(ctx, threadID)
	assert.NoError(t, err)
	assert.Equal(t, primarySessUUID, currentSess, "expected primary session %s untouched, got %s", primarySessUUID, currentSess)
	turnCount, err := store.GetSessionTurnCount(ctx, threadID)
	assert.NoError(t, err)
	assert.Equal(t, 0, turnCount, "expected primary session turn count 0, got %d", turnCount)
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
	require.NoError(t, store.SaveSessionID(ctx, threadID, primarySessUUID), "SaveSessionID")

	msg := db.Message{
		ID: "msg-ephem-high-fail", ThreadID: threadID, Content: "execute turn with failing lease",
		Effort: "high", Status: db.StatusPending, CreatedAt: time.Now(),
	}
	require.NoError(t, store.InsertMessage(ctx, msg), "InsertMessage")
	lt := runLiveBurst(ctx, pool, threadID, "turn-1", msg.ID)
	row, getErr := store.GetMessage(ctx, msg.ID)
	require.NoError(t, lt.err, "turn = (%s, %v), row = %+v, getErr = %v; want status %s", lt.outcome, lt.err, row, getErr, db.StatusFailed)
	require.NoError(t, getErr, "turn = (%s, %v), row = %+v, getErr = %v; want status %s", lt.outcome, lt.err, row, getErr, db.StatusFailed)
	require.NotNil(t, row, "turn = (%s, %v), row = %+v, getErr = %v; want status %s", lt.outcome, lt.err, row, getErr, db.StatusFailed)
	require.Equal(t, db.StatusFailed, row.Status, "turn = (%s, %v), row = %+v, getErr = %v; want status %s", lt.outcome, lt.err, row, getErr, db.StatusFailed)

	assert.Equal(t, int32(0), spawned.Load())
	currentSess, err := store.GetSessionID(ctx, threadID)
	assert.NoError(t, err)
	assert.Equal(t, primarySessUUID, currentSess, "expected primary session %s untouched, got %s", primarySessUUID, currentSess)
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
	require.NoError(t, store.SaveSessionID(ctx, threadID, existingSessUUID), "SaveSessionID")

	msg := db.Message{
		ID: "msg-stateful-" + tc.effort, ThreadID: threadID, Content: "execute persistent " + tc.effort,
		Effort: tc.effort, Status: db.StatusPending, CreatedAt: time.Now(),
	}
	require.NoError(t, store.InsertMessage(ctx, msg), "InsertMessage")
	lt := runLiveBurst(ctx, pool, threadID, "turn-1", msg.ID)
	require.NoError(t, lt.err, "stateful %s turn", tc.effort)
	require.Equal(t, OutcomeCompleted, lt.outcome, "stateful %s turn", tc.effort)
	pool.Stop()

	assert.Equal(t, int32(0), ephemSpawns.Load())
	mu.Lock()
	gotSpawned := spawnedSessionID
	mu.Unlock()
	assert.Equal(t, existingSessUUID, gotSpawned)
	currentSess, err := store.GetSessionID(ctx, threadID)
	assert.NoError(t, err)
	assert.Equal(t, rotatedSessUUID, currentSess, "expected rotated session %s persisted in DB, got %s (err=%v)", rotatedSessUUID, currentSess, err)
	turnCount, err := store.GetSessionTurnCount(ctx, threadID)
	assert.NoError(t, err)
	assert.Equal(t, 1, turnCount, "expected session turn count 1 in DB, got %d (err=%v)", turnCount, err)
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
			require.NoError(t, err, "resolveExecutionPool()")
			assert.Same(t, tc.wantPool, activePool)
			assert.Equal(t, tc.wantPoolKey, poolKey)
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
			require.True(t, te.resolveTurnPolicy(), "expected resolveTurnPolicy to return true")
			assert.Equal(t, tc.wantEffectiveName, te.effectiveName)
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

			assert.Equal(t, !tc.wantSkipClass, te.evaluateAmbientWake())
			defer te.stopIndicators()
			if tc.wantSkipClass {
				assert.Nil(t, te.wakeInfos)
			} else {
				assert.NotNil(t, te.wakeInfos, "expected ambient wake to be evaluated, but wakeInfos was nil")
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
	require.NoError(t, err, "failed to subscribe to memory bus")
	return tracker
}

func (tr *turnCompletedTracker) waitForFirst(t *testing.T) turnCompletedDelivery {
	t.Helper()
	select {
	case d := <-tr.eventsChan:
		return d
	case <-time.After(5 * time.Second):
		require.FailNow(t, "timed out waiting for turn completed event")
		return turnCompletedDelivery{}
	}
}

func assertPublishTurnCompletedScenario(t *testing.T, tc publishTurnCompletedCase) {
	t.Helper()
	pool := &WorkerPool{}
	memBus := pubsubtest.NewMemoryBus()
	defer memBus.Close()
	pool.SetEventBus(memBus)
	tracker := newTurnCompletedTracker(t, memBus, "aerial.turn.*", "test-sub")

	err := pool.publishTurnCompleted(context.Background(), tc.sessionID, tc.conversationID, tc.source, tc.status, tc.durationMs, tc.usage)
	if tc.wantErr {
		require.Error(t, err, "expected error containing %q, got nil", tc.errContains)
		require.Contains(t, err.Error(), tc.errContains, "expected error containing %q, got: %v", tc.errContains, err)
		return
	}
	require.NoError(t, err)

	gotMsg := tracker.waitForFirst(t)
	assert.Equal(t, tc.wantSubject, gotMsg.subject)
	assert.Equal(t, gotMsg.event.SessionID, strings.TrimSpace(tc.sessionID), "event.SessionID = %q, want %q", gotMsg.event.SessionID, tc.sessionID)
	assert.Equal(t, gotMsg.event.ConversationID, strings.TrimSpace(tc.conversationID), "event.ConversationID = %q, want %q", gotMsg.event.ConversationID, tc.conversationID)
	assert.Equal(t, tc.wantSource, gotMsg.event.Source)
	assert.Equal(t, tc.wantStatus, gotMsg.event.Status)
	assert.Equal(t, tc.wantDurationMs, gotMsg.event.DurationMs)
	assert.Equal(t, tc.wantInputTok, gotMsg.event.InputTokens)
	assert.Equal(t, tc.wantOutputTok, gotMsg.event.OutputTokens)
	assert.Equal(t, tc.wantTotalTok, gotMsg.event.TotalTokens)
	assert.False(t, gotMsg.event.CompletedAt.IsZero(), "expected non-zero CompletedAt")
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
	memBus := pubsubtest.NewMemoryBus()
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
	require.NoError(t, insertMessage(store, msg), "insertMessage")

	lt := runLiveBurst(context.Background(), pool, threadID, "turn-1", msg.ID)

	require.NoError(t, lt.err, "turn")

	require.Equal(t, OutcomeCompleted, lt.outcome, "turn")

	gotMsg := tracker.waitForFirst(t)
	assert.Equal(t, "aerial.turn.completed", gotMsg.subject)
	assert.Equal(t, expectedSessID, gotMsg.event.SessionID)
	assert.Equal(t, gotMsg.event.ConversationID, threadID)
	assert.Equal(t, "discord", gotMsg.event.Source)
	assert.Equal(t, "success", gotMsg.event.Status)
	assert.False(t, gotMsg.event.CompletedAt.IsZero(), "expected non-zero CompletedAt")
}

func TestTurnExecution_CreateOneShotSchedule_JetStream(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	memBus := pubsubtest.NewMemoryBus()
	defer memBus.Close()
	require.NoError(t, pubsub.EnsureCoreStreams(ctx, memBus), "EnsureCoreStreams")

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
	require.NoError(t, err, "Subscribe")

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
	require.NoError(t, te.createOneShotSchedule(schedReq), "createOneShotSchedule")

	select {
	case <-done:
	case <-time.After(time.Second):
		require.FailNow(t, "timeout waiting for haro one shot job message")
	}

	assert.Equal(t, pubsub.SubjectHaroOneShotJob, gotSubject)
	assert.Equal(t, "retry-task-123", gotArgs.ID)
	assert.Equal(t, "thread-456", gotArgs.ThreadID)
	assert.Equal(t, "retry prompt", gotArgs.Prompt)
	assert.Equal(t, "high", gotArgs.Effort)
	assert.True(t, gotArgs.RunAt.Equal(runAt), "args.RunAt = %v, want %v", gotArgs.RunAt, runAt)
}

// wallClockResetIn renders a Claude-style "3:04 PM" reset clock d from now in
// America/Los_Angeles, so wall-clock reset rows never land inside the <=90s
// capacity window regardless of when the suite runs.
func wallClockResetIn(t *testing.T, d time.Duration) string {
	t.Helper()
	loc, err := time.LoadLocation("America/Los_Angeles")
	require.NoError(t, err, "load location")
	return time.Now().Add(d).In(loc).Format("3:04 PM")
}

func TestWorkerPool_EvaluateIngressWake(t *testing.T) {
	t.Parallel()

	// 1. Nil pool returns true, ""
	var nilPool *WorkerPool
	should, reason := nilPool.EvaluateIngressWake(context.Background(), "th-1", db.Message{})
	assert.True(t, should, "nilPool: should = false, want true")
	assert.Empty(t, reason)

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
	assert.False(t, should, "poolIgnored: should = true, want false")
	assert.Equal(t, "[IGNORE]", reason)
	assert.Equal(t, "msg-ign-1", completedMsgID, "poolIgnored: completed = (%s, %s), want (msg-ign-1, completed)", completedMsgID, completedStatus)
	assert.Equal(t, db.StatusCompleted, completedStatus, "poolIgnored: completed = (%s, %s), want (msg-ign-1, completed)", completedMsgID, completedStatus)

	// 3. HTTP client burst skips ambient check and returns true, ""
	msgHTTP := db.Message{ID: "msg-http-1", AuthorID: httpClientAuthorID, Content: "prompt"}
	should, reason = poolIgnored.EvaluateIngressWake(context.Background(), "th-ignored", msgHTTP)
	assert.True(t, should, "msgHTTP: should = false, want true")
	assert.Empty(t, reason)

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
	assert.False(t, should, "poolAmbient: should = true, want false")
	assert.Contains(t, reason, "[AMBIENT score=0.15/0.75")
	assert.Equal(t, "msg-amb-1", completedAmbientID)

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
	assert.True(t, should, "poolWake: should = false, want true")
	assert.Empty(t, reason)
}
