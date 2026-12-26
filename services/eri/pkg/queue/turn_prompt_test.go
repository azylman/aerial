package queue

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/runner"
	"github.com/azylman/aerial/services/eri/pkg/session"
)

type recentThreadMessagesCase struct {
	name, firstID, firstAuthor string
	wantLastContent            string
	dg                         *discordgo.Session
	burst                      []db.Message
	limit, wantCount           int
	wantErr                    bool
}

func marshalMockDiscordMessages(msgs []*discordgo.Message) []byte {
	payload := make([]any, len(msgs))
	for i, m := range msgs {
		if m == nil {
			payload[i] = nil
			continue
		}
		payload[i] = struct {
			*discordgo.Message

			Components []discordgo.MessageComponent `json:"components,omitempty"`
		}{
			Message:    m,
			Components: m.Components,
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		panic(err)
	}
	return body
}

func runRecentThreadMessagesCase(t *testing.T, tc recentThreadMessagesCase) {
	t.Helper()
	pool := &WorkerPool{cfg: WorkerPoolConfig{DiscordSession: tc.dg}}
	te := &turnExecution{pool: pool, burst: tc.burst}
	msgs, err := te.getRecentThreadMessages("1552732003076669460", tc.limit)
	if tc.wantErr {
		require.Error(t, err, "expected error, got nil")
		return
	}
	require.NoError(t, err)
	require.Len(t, msgs, tc.wantCount)
	if tc.wantCount > 0 {
		assert.Equal(t, tc.firstID, msgs[0].ID, "first message %+v", msgs[0])
		assert.Equal(t, tc.firstAuthor, msgs[0].AuthorName, "first message %+v", msgs[0])
	}
	if tc.wantLastContent != "" {
		assert.Equal(t, tc.wantLastContent, msgs[len(msgs)-1].Content, "last message content")
	}
}

func TestTurnExecution_GetRecentThreadMessages(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	mockDiscordMsgs := []*discordgo.Message{
		nil,
		{
			ID:        "1552732003076669003",
			ChannelID: "1552732003076669460",
			Content:   "",
			Timestamp: now.Add(-2 * time.Minute),
			Author:    &discordgo.User{ID: "bot-123", Username: "Aerial"},
			Components: []discordgo.MessageComponent{
				&discordgo.Container{
					Components: []discordgo.MessageComponent{
						&discordgo.TextDisplay{Content: "### 🛠️ Vanadis Build: Widget Support"},
						&discordgo.Section{
							Components: []discordgo.MessageComponent{
								&discordgo.TextDisplay{Content: "✅ `aerial`: Build completed"},
							},
							Accessory: &discordgo.Button{
								Label: "PR #888 ↗",
								URL:   "https://github.com/azylman/aerial/pull/888",
							},
						},
					},
				},
			},
		},
		{ID: "1552732003076669002", ChannelID: "1552732003076669460", Content: "Can we add SVG?", Timestamp: now.Add(-5 * time.Minute), Author: &discordgo.User{ID: "100000000000000001", Username: "test-user"}, Mentions: []*discordgo.User{{ID: "bot-123", Username: "Aerial"}}, ReferencedMessage: &discordgo.Message{Author: &discordgo.User{Username: "Aerial"}}},
		{ID: "1552732003076669001", ChannelID: "1552732003076669460", Content: "Weather widget", Timestamp: now.Add(-10 * time.Minute), Author: &discordgo.User{ID: "100000000000000001", Username: "test-user"}},
		{ID: "1552732003076669000", ChannelID: "1552732003076669460", Content: "Webhook notification", WebhookID: "hook-123"},
		{ID: "1552732003076669099", ChannelID: "1552732003076669460", Content: "Current burst msg", Timestamp: now},
	}
	mockBody := marshalMockDiscordMessages(mockDiscordMsgs)
	dgSuccess, err := discordgo.New("Bot test-token")
	require.NoError(t, err, "discordgo.New")
	dgSuccess.Client.Transport = roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(bytes.NewReader(mockBody))}, nil
	})
	var flakyCalls atomic.Int32
	dgFlaky, err := discordgo.New("Bot test-flaky")
	require.NoError(t, err, "discordgo.New")
	dgFlaky.Client.Transport = roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if flakyCalls.Add(1) == 1 {
			return nil, errors.New("transient 502")
		}
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(bytes.NewReader(mockBody))}, nil
	})
	dgFail, err := discordgo.New("Bot test")
	require.NoError(t, err, "discordgo.New")
	dgFail.Client.Transport = roundTripperFunc(func(req *http.Request) (*http.Response, error) { return nil, errors.New("simulated error") })

	tests := []recentThreadMessagesCase{
		{
			name:            "DiscordAPI_Success",
			dg:              dgSuccess,
			burst:           []db.Message{{ID: "1552732003076669099"}},
			limit:           10,
			wantCount:       4,
			firstID:         "1552732003076669000",
			firstAuthor:     "Webhook",
			wantLastContent: "### 🛠️ Vanadis Build: Widget Support\n✅ `aerial`: Build completed [PR #888 ↗](https://github.com/azylman/aerial/pull/888)",
		},
		{
			name:            "TransientError_RetriesAndSucceeds",
			dg:              dgFlaky,
			burst:           []db.Message{{ID: "1552732003076669099"}},
			limit:           0,
			wantCount:       4,
			firstID:         "1552732003076669000",
			firstAuthor:     "Webhook",
			wantLastContent: "### 🛠️ Vanadis Build: Widget Support\n✅ `aerial`: Build completed [PR #888 ↗](https://github.com/azylman/aerial/pull/888)",
		},
		{name: "PersistentError_ClampedLimit", dg: dgFail, limit: 200, wantErr: true},
		{name: "NilSession", limit: 10, wantCount: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runRecentThreadMessagesCase(t, tc)
		})
	}
}

func TestWorker_RotateSessionID_EvictsDaemons(t *testing.T) {
	t.Parallel()
	fakeStore := testStore(t)
	procPool := runner.NewUnifiedProcessPool(runner.PoolConfig{DefaultModel: "gemini-2.5-flash"}, newMockDaemonSpawner())
	defer procPool.Close()

	ctx := context.Background()
	_, err := procPool.GetOrCreate(ctx, "thread-evict-1", "")
	require.NoError(t, err, "procPool.GetOrCreate")
	te := &turnExecution{pool: &WorkerPool{cfg: WorkerPoolConfig{Store: fakeStore}, pools: map[PoolKey]runner.AgentPool{{Ephemeral: false, Effort: "high"}: procPool}}, threadID: "thread-evict-1"}

	te.rotateSessionID("thread-evict-1", "new-sess-1")
	_, ok := procPool.Get("thread-evict-1")
	assert.True(t, ok, "expected daemon to remain when newSessionID is non-empty")

	te.rotateSessionID("thread-evict-1", "")
	storedSess, err := fakeStore.GetSessionID(ctx, "thread-evict-1")
	require.NoError(t, err, "GetSessionID")
	assert.Equal(t, "", storedSess, "expected empty session in store after rotation")

	teNil := &turnExecution{threadID: "thread-evict-2"}
	teNil.rotateSessionID("thread-evict-2", "")
	var teNull *turnExecution
	teNull.rotateSessionID("thread-evict-3", "")
}

func TestBuildTurnPrompt_HindsightThoughtsDeclaration(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		hs              config.HindsightConfig
		wantDeclaration bool
	}{
		{
			name: "enabled with url and bank",
			hs: config.HindsightConfig{
				URL:             "http://127.0.0.1:8888",
				ThoughtsEnabled: true,
				BankID:          "aerial-default",
			},
			wantDeclaration: true,
		},
		{
			name: "disabled",
			hs: config.HindsightConfig{
				URL:             "http://127.0.0.1:8888",
				ThoughtsEnabled: false,
				BankID:          "aerial-default",
			},
			wantDeclaration: false,
		},
		{
			name: "enabled missing url",
			hs: config.HindsightConfig{
				ThoughtsEnabled: true,
				BankID:          "aerial-default",
			},
			wantDeclaration: false,
		},
		{
			name: "enabled missing bank",
			hs: config.HindsightConfig{
				URL:             "http://127.0.0.1:8888",
				ThoughtsEnabled: true,
			},
			wantDeclaration: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			appCfg := config.NewFromData(&config.ConfigData{Hindsight: tc.hs})
			pool := New(appCfg, WorkerPoolConfig{Store: testStore(t)})
			te := &turnExecution{
				pool:             pool,
				effectiveName:    "general",
				threadID:         "t-hs-decl",
				currentSessionID: "sess-hs-1",
				burst:            []db.Message{{ID: "m1", ThreadID: "t-hs-decl", Content: "ping", CreatedAt: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}},
			}
			require.NoError(t, te.buildTurnPrompt(context.Background()))
			if tc.wantDeclaration {
				assert.Contains(t, te.turnPrompt, "<HINDSIGHT_THOUGHTS_POLICY>")
				assert.True(t, strings.HasPrefix(te.turnPrompt, "<HINDSIGHT_THOUGHTS_POLICY>"))
			} else {
				assert.NotContains(t, te.turnPrompt, "<HINDSIGHT_THOUGHTS_POLICY>")
			}
		})
	}
}

func TestBuildTurnPrompt_MentalModelsColdWarmAndFailClosed(t *testing.T) {
	t.Parallel()

	t.Run("cold start injects mental models in order", func(t *testing.T) {
		t.Parallel()
		var hsCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/entities/match":
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"entities":[{"id":"1"}],"context":"Sam (friend)","memory_context":"- fact","memory_count":1}`))
			case "/alignment/active":
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"agent":"aerial","synthesis":"Stay sharp","open_repairs":[]}`))
			case "/v1/default/banks/bank-1/mental-models/m1":
				hsCalls.Add(1)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(`{"id":"m1","name":"Core","content":"durable state"}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		t.Cleanup(srv.Close)

		models := []string{"m1"}
		appCfg := config.NewFromData(&config.ConfigData{
			CovenURL: srv.URL,
			Hindsight: config.HindsightConfig{
				URL:                 srv.URL,
				BankID:              "bank-1",
				MentalModelsEnabled: true,
			},
		})
		pool := New(appCfg, WorkerPoolConfig{
			Store:         testStore(t),
			EriHTTPClient: srv.Client(),
			AmbientResolver: func(ctx context.Context, cfg *config.AmbientContextConfig) (string, error) {
				return "ambient line", nil
			},
		})
		te := &turnExecution{
			pool:             pool,
			effectiveName:    "general",
			threadID:         "t-mm-order",
			currentSessionID: "sess-mm-1",
			isCold:           true,
			policy: config.ChannelPolicy{
				MentalModels:   &models,
				AmbientContext: &config.AmbientContextConfig{},
			},
			burst: []db.Message{{ID: "m1", ThreadID: "t-mm-order", Content: "ping", CreatedAt: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}},
		}
		require.NoError(t, te.buildTurnPrompt(context.Background()))
		assert.Equal(t, int32(1), hsCalls.Load())
		ordered := []string{"<ambient_context>", "<ALIGNMENT_CONTEXT>", "<MENTAL_MODELS>", "### Core (`m1`)\ndurable state", "</MENTAL_MODELS>", "<retrieved_memory>", "<RELATIONSHIP_CONTEXT>"}
		last := -1
		for _, sub := range ordered {
			idx := strings.Index(te.turnPrompt, sub)
			require.NotEqual(t, -1, idx, "missing %q in prompt:\n%s", sub, te.turnPrompt)
			assert.Greater(t, idx, last, "%q out of order in prompt:\n%s", sub, te.turnPrompt)
			last = idx
		}
	})

	t.Run("warm turn skips mental model fetch", func(t *testing.T) {
		t.Parallel()
		var hsCalls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hsCalls.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)

		models := []string{"m1"}
		appCfg := config.NewFromData(&config.ConfigData{
			Hindsight: config.HindsightConfig{
				URL:                 srv.URL,
				BankID:              "bank-1",
				MentalModelsEnabled: true,
			},
		})
		pool := New(appCfg, WorkerPoolConfig{
			Store:         testStore(t),
			EriHTTPClient: srv.Client(),
		})
		te := &turnExecution{
			pool:             pool,
			effectiveName:    "general",
			threadID:         "t-mm-warm",
			currentSessionID: "sess-mm-2",
			isCold:           false,
			policy:           config.ChannelPolicy{MentalModels: &models},
			burst:            []db.Message{{ID: "m1", ThreadID: "t-mm-warm", Content: "ping", CreatedAt: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}},
		}
		require.NoError(t, te.buildTurnPrompt(context.Background()))
		assert.Zero(t, hsCalls.Load())
		assert.NotContains(t, te.turnPrompt, "<MENTAL_MODELS>")
	})

	t.Run("cold start fails closed when mental model fetch errors", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("boom"))
		}))
		t.Cleanup(srv.Close)

		models := []string{"m1"}
		appCfg := config.NewFromData(&config.ConfigData{
			Hindsight: config.HindsightConfig{
				URL:                 srv.URL,
				BankID:              "bank-1",
				MentalModelsEnabled: true,
			},
		})
		pool := New(appCfg, WorkerPoolConfig{
			Store:         testStore(t),
			EriHTTPClient: srv.Client(),
		})
		te := &turnExecution{
			pool:             pool,
			effectiveName:    "general",
			threadID:         "t-mm-fail",
			currentSessionID: "sess-mm-3",
			isCold:           true,
			policy:           config.ChannelPolicy{MentalModels: &models},
			burst:            []db.Message{{ID: "m1", ThreadID: "t-mm-fail", Content: "ping", CreatedAt: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}},
		}
		err := te.buildTurnPrompt(context.Background())
		require.Error(t, err)
		assert.ErrorContains(t, err, "status 500")
		assert.Empty(t, te.turnPrompt)
	})
}

func TestPrepareDispatchTurn_HindsightThoughtsDeclaration(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		enabled bool
		source  string
	}{
		{name: "enabled prepends declaration", enabled: true},
		{name: "disabled omits declaration", enabled: false},
		{name: "excluded source omits declaration", enabled: false, source: "heartbeat"},
		{name: "non-excluded source keeps declaration", enabled: true, source: "vanadis"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := openStepDB(t, stepFixture{
				disps: []db.Dispatch{{ID: "d-hs-1", Source: cmp.Or(tc.source, "test"), Prompt: "check status", Status: db.StatusProcessing}},
			}).store
			appCfg := config.NewFromData(&config.ConfigData{
				Hindsight: config.HindsightConfig{
					URL:             "http://127.0.0.1:8888",
					ThoughtsEnabled: tc.enabled || tc.source == "heartbeat",
					BankID:          "aerial-default",

					ThoughtsExcludeDispatchSources: []string{"heartbeat"},
				},
			})
			pool := New(appCfg, WorkerPoolConfig{Store: store})
			prep, err := pool.PrepareDispatchTurn(context.Background(), "dispatch-d-hs-1", "turn-hs-d1", "d-hs-1")
			require.NoError(t, err)
			assert.Equal(t, TurnDecisionRun, prep.Decision)
			if tc.enabled {
				assert.Contains(t, prep.Prompt, "<HINDSIGHT_THOUGHTS_POLICY>")
				assert.True(t, strings.HasPrefix(prep.Prompt, "<HINDSIGHT_THOUGHTS_POLICY>"))
			} else {
				assert.NotContains(t, prep.Prompt, "<HINDSIGHT_THOUGHTS_POLICY>")
			}
		})
	}
}

type sessionDBRotationCase struct {
	name, channelMode                 string
	preWriteDBBytes, preWriteWALBytes int64
	maxAttempts, wantAttempts         int
	quotaPauseErr                     bool
	postHeavyDB                       bool
	retryTransient                    bool
}

func execSessionDBRotationStep(tc sessionDBRotationCase, sessionID, oldSess, convDir string, cur int) (string, string, int, error) {
	if tc.quotaPauseErr {
		return "", "RESOURCE_EXHAUSTED (code 429): You have exhausted your capacity on this model. Resets in 30s.", 1, errors.New("exit code 1")
	}
	if tc.postHeavyDB {
		if err := os.WriteFile(filepath.Join(convDir, oldSess+".db"), make([]byte, session.DefaultMaxSessionDBBytes+500), 0o644); err != nil {
			return "", "", 1, err
		}
		return mockJSONResponse(oldSess, "heavy output"), "", 0, nil
	}
	if tc.retryTransient {
		if cur == 1 {
			if err := os.WriteFile(filepath.Join(convDir, oldSess+".db"), make([]byte, session.DefaultMaxSessionDBBytes+1024), 0o644); err != nil {
				return "", "", 1, err
			}
			return `{"status": "ERROR", "error": "temporary network timeout"}`, "", 0, nil
		}
		return mockJSONResponse(sessionID, "Recovered"), "", 0, nil
	}
	return mockJSONResponse(sessionID, "OK"), "", 0, nil
}

func runSessionDBRotationCase(t *testing.T, tc sessionDBRotationCase) {
	t.Helper()
	store := testStore(t)
	tmpDir := t.TempDir()
	sessMgr := session.New(tmpDir, tmpDir)
	oldSess, convDir := "sess-"+tc.name, filepath.Join(tmpDir, "conversations")
	require.NoError(t, os.MkdirAll(convDir, 0o755), "MkdirAll")
	if tc.preWriteDBBytes > 0 {
		require.NoError(t, os.WriteFile(filepath.Join(convDir, oldSess+".db"), make([]byte, tc.preWriteDBBytes), 0o644), "WriteFile")
	}
	if tc.preWriteWALBytes > 0 {
		require.NoError(t, os.WriteFile(filepath.Join(convDir, oldSess+".db-wal"), make([]byte, tc.preWriteWALBytes), 0o644), "WriteFile")
	}

	threadID := "thread-" + tc.name
	require.NoError(t, saveSessionID(store, threadID, oldSess), "saveSessionID")
	_, err := incrementSessionTurnCount(store, threadID)
	require.NoError(t, err, "incrementSessionTurnCount")

	var mu sync.Mutex
	var attempts []string
	appCfg := config.NewFromData(&config.ConfigData{BotID: "aerial", Channels: map[string]config.ChannelPolicy{"default": {Mode: tc.channelMode}}})
	pool := New(appCfg, WorkerPoolConfig{
		SessionManager: sessMgr, Store: store, BackoffBase: 5 * time.Millisecond, MaxAttempts: tc.maxAttempts,
		DeliveryFunc: func(s *discordgo.Session, channelID, text string) error { return nil },
		TypingFunc:   func(s *discordgo.Session, channelID string) func() { return func() {} },
		RunnerWithOptionsFunc: func(ctx context.Context, agyBin, prompt, sessionID, apiKey, model string, opts runner.WatchdogOptions) (string, string, int, error) {
			mu.Lock()
			attempts = append(attempts, sessionID)
			cur := len(attempts)
			mu.Unlock()
			return execSessionDBRotationStep(tc, sessionID, oldSess, convDir, cur)
		},
	})
	pool.Start()
	defer pool.Stop()

	msg := db.Message{ID: "msg-" + tc.name, ThreadID: threadID, Content: "<@aerial> test message", Status: db.StatusPending}
	require.NoError(t, insertMessage(store, msg), "insertMessage")
	lt := runLiveBurst(context.Background(), pool, threadID, "turn-1", msg.ID)
	require.NoError(t, lt.err, "turn = (%s", lt.outcome)
	mu.Lock()
	gotAttempts := len(attempts)
	mu.Unlock()
	require.Equal(t, tc.wantAttempts, gotAttempts, "attempts")
	curSess, err := getSessionID(store, threadID)
	require.NoError(t, err, "getSessionID")
	assert.Equal(t, oldSess, curSess, "session")
}

func TestWorker_SessionDBRotation(t *testing.T) {
	t.Parallel()
	tests := []sessionDBRotationCase{
		{name: "PreTurn_Channel_DBLimit", channelMode: "channel", preWriteDBBytes: session.DefaultMaxSessionDBBytes + 1024, preWriteWALBytes: 600 * 1024, maxAttempts: 1, wantAttempts: 1},
		{name: "PreTurn_Channel_WALIgnored", channelMode: "channel", preWriteDBBytes: 1000 * 1024, preWriteWALBytes: 600 * 1024, maxAttempts: 1, wantAttempts: 1},
		{name: "PreTurn_Thread_DBLimit", channelMode: "thread", preWriteDBBytes: session.DefaultMaxSessionDBBytes + 1024, maxAttempts: 1, wantAttempts: 1},
		{name: "QuotaPause_AboveThreshold", channelMode: "thread", preWriteDBBytes: session.DefaultMaxQuotaPauseDBBytes + 1024, quotaPauseErr: true, maxAttempts: 1, wantAttempts: 1},
		{name: "QuotaPause_BelowThreshold", channelMode: "thread", preWriteDBBytes: 200 * 1024, quotaPauseErr: true, maxAttempts: 1, wantAttempts: 1},
		{name: "PostExecutionPreserved", channelMode: "thread", postHeavyDB: true, maxAttempts: 1, wantAttempts: 1},
		{name: "TransientRetryPreserved", channelMode: "thread", retryTransient: true, maxAttempts: 2, wantAttempts: 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runSessionDBRotationCase(t, tc)
		})
	}
}

type sessionRotationInjectCase struct {
	name              string
	maxAttempts       int
	triggerErr        string
	transientErr      bool
	wantAttempts      int
	wantRetainSession bool
}

func runSessionRotationInjectCase(t *testing.T, tt sessionRotationInjectCase) {
	t.Helper()
	store := testStore(t)
	tmpHome, tempData := t.TempDir(), t.TempDir()
	validUUID := uuid.New().String()
	sessDir := filepath.Join(tempData, "brain", validUUID, ".system_generated", "logs")
	require.NoError(t, os.MkdirAll(sessDir, 0o755), "MkdirAll")
	require.NoError(t, os.WriteFile(filepath.Join(sessDir, "transcript.jsonl"), []byte(`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"investigate"}`+"\n"), 0o644), "WriteFile")

	cfg := newTestConfig(func(d *config.ConfigData) { d.DataDir = tempData })
	threadID := "thread-rot-" + strings.ToLower(tt.name)
	require.NoError(t, store.SaveSessionID(context.Background(), threadID, validUUID), "SaveSessionID")

	var mu sync.Mutex
	var recordedPrompts, recordedSessions []string

	pool := New(cfg, WorkerPoolConfig{
		SessionManager: session.New(tmpHome, tempData), Store: store, MaxAttempts: tt.maxAttempts,
		RetryDelayOverride: 10 * time.Millisecond, BackoffBase: 5 * time.Millisecond,
		RunnerWithOptionsFunc: func(ctx context.Context, agyBin, prompt, sessionID, apiKey, model string, opts runner.WatchdogOptions) (string, string, int, error) {
			mu.Lock()
			recordedPrompts = append(recordedPrompts, prompt)
			recordedSessions = append(recordedSessions, sessionID)
			attemptNum := len(recordedPrompts)
			mu.Unlock()
			if attemptNum < tt.wantAttempts {
				transcriptContent := fmt.Sprintf(`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","content":"investigate"}
{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","tool_calls":[{"name":"run_command","args":{"command_line":"docker stats"}}]}
{"step_index":2,"source":"TOOL","type":"GENERIC","status":"DONE","content":"CONTAINER ID aerial-brain MEM USAGE 120MiB"}
{"step_index":%d,"source":"MODEL","type":"ERROR_MESSAGE","status":"ERROR","content":%q,"created_at":%q}
`, session.DefaultMaxSessionSteps, tt.triggerErr, time.Now().UTC().Format(time.RFC3339))
				if err := os.WriteFile(filepath.Join(sessDir, "transcript.jsonl"), []byte(transcriptContent), 0o644); err != nil {
					return "", "", 1, err
				}
				return "", tt.triggerErr, 1, errors.New("simulated error")
			}
			return mockJSONResponse(uuid.New().String(), "Completed"), "", 0, nil
		},
		DeliveryFunc: func(s *discordgo.Session, channelID, text string) error { return nil },
		TypingFunc:   func(s *discordgo.Session, channelID string) func() { return func() {} },
	})
	pool.Start()
	defer pool.Stop()

	msg := db.Message{ID: "msg-rot-" + strings.ToLower(tt.name), ThreadID: threadID, Content: "run investigation", Status: db.StatusPending, CreatedAt: time.Now()}
	require.NoError(t, store.InsertMessage(context.Background(), msg), "InsertMessage")
	lt := runLiveBurst(context.Background(), pool, threadID, "turn-1", msg.ID)
	require.NoError(t, lt.err, "turn")
	require.Equal(t, OutcomeCompleted, lt.outcome, "turn")
	mu.Lock()
	defer mu.Unlock()
	require.Len(t, recordedPrompts, tt.wantAttempts)
	assert.Equal(t, validUUID, recordedSessions[0], "expected attempt 1 session")
	assert.NotContains(t, recordedPrompts[0], "<PREVIOUS_TURN_ACTIONS>", "unexpected PREVIOUS_TURN_ACTIONS in attempt 1")
	for i := 1; i < tt.wantAttempts; i++ {
		if tt.wantRetainSession {
			assert.Equal(t, validUUID, recordedSessions[i], "attempt %d session", i+1)
		}
	}
}

func TestWorkerPool_SessionRotationInjectsToolActions(t *testing.T) {
	t.Parallel()
	rotationTests := []sessionRotationInjectCase{
		{name: "EndToEnd_SessionRotationInjectsAndRetainsActions", maxAttempts: 3, triggerErr: "RESOURCE_EXHAUSTED: Google Gemini API quota reached. resets in 2s.", wantAttempts: 3, wantRetainSession: true},
		{name: "EndToEnd_TransientRotationInjectsToolActions", maxAttempts: 2, triggerErr: "transient connection reset", transientErr: true, wantAttempts: 2, wantRetainSession: true},
	}
	for _, tt := range rotationTests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			runSessionRotationInjectCase(t, tt)
		})
	}
}

// buildTurnPromptAmbientCase is one scenario testing ambient context injection.
type buildTurnPromptAmbientCase struct {
	name               string
	ambCfg             *config.AmbientContextConfig
	resolverErr        error
	resolverText       string
	wantResolverCalled bool
	wantPromptContains []string
	wantPromptExcludes []string
	wantSpans          []wantPromptSpan
	wantAbsent         []string
}

func newAmbientTurnPromptFixture(t *testing.T, tc buildTurnPromptAmbientCase, threadID string, tp trace.TracerProvider, resolverCalled *atomic.Bool) *turnExecution {
	t.Helper()
	store := testStore(t)
	pool := &WorkerPool{
		ctx: context.Background(),
		cfg: WorkerPoolConfig{
			Store:          store,
			TracerProvider: tp,
			AmbientResolver: func(ctx context.Context, cfg *config.AmbientContextConfig) (string, error) {
				resolverCalled.Store(true)
				return tc.resolverText, tc.resolverErr
			},
			LLMFunc: func(ctx context.Context, model, prompt string) (string, error) {
				assert.Fail(t, "summarizer called while building the prompt")
				return "", nil
			},
		},
	}
	return &turnExecution{
		pool: pool, effectiveName: "kitchen", threadID: threadID, currentSessionID: "sess-amb-1",
		policy: config.ChannelPolicy{AmbientContext: tc.ambCfg},
		burst:  []db.Message{{ID: "m1", ThreadID: threadID, Content: "turn off kitchen lights", CreatedAt: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}},
	}
}

func TestBuildTurnPrompt_AmbientContext(t *testing.T) {
	t.Parallel()
	ambCfg := &config.AmbientContextConfig{Template: "Kitchen Temp: {{.temp}}"}
	tests := []buildTurnPromptAmbientCase{
		{
			name: "ConfiguredChannel", ambCfg: ambCfg, resolverText: "<ambient_context>\nKitchen Temp: 71F\n</ambient_context>", wantResolverCalled: true,
			wantPromptContains: []string{"<ambient_context>", "Kitchen Temp: 71F", "turn off kitchen lights"},
			wantSpans: []wantPromptSpan{
				{name: spanPrompt, attrs: []attribute.KeyValue{attrPromptColdStart.Bool(false)}},
				{name: spanPromptChannelSnapshot, parent: spanPrompt, attrs: []attribute.KeyValue{attrPromptSnapshotOK.Bool(false)}},
				{name: spanPromptScopeInstr, parent: spanPrompt},
				{name: spanPromptAmbientContext, parent: spanPrompt},
			},
			wantAbsent: []string{spanPromptThreadSummary, spanPromptPrevSessionID},
		},
		{
			name: "UnconfiguredChannel_Bypass", resolverText: "<ambient_context>should not appear</ambient_context>",
			wantPromptContains: []string{"turn off kitchen lights"}, wantPromptExcludes: []string{"<ambient_context>"},
			wantSpans:  []wantPromptSpan{{name: spanPromptScopeInstr, parent: spanPrompt}},
			wantAbsent: []string{spanPromptAmbientContext},
		},
		{
			name: "ResolverErrorTolerance", ambCfg: ambCfg, resolverErr: errors.New("mcp tool timed out"), wantResolverCalled: true,
			wantPromptContains: []string{"turn off kitchen lights"}, wantPromptExcludes: []string{"<ambient_context>"},
			wantSpans: []wantPromptSpan{{name: spanPromptAmbientContext, parent: spanPrompt, errored: true}},
		},
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			threadID := fmt.Sprintf("t-btp-amb-%d", i)

			var resolverCalled, untracedResolverCalled atomic.Bool
			rec, tp, ctx, root := newPromptBuildRecorder()
			te := newAmbientTurnPromptFixture(t, tc, threadID, tp, &resolverCalled)
			require.NoError(t, te.buildTurnPrompt(ctx))
			root.End()

			// Same inputs without a recording tracer must yield byte-identical prompt text.
			untraced := newAmbientTurnPromptFixture(t, tc, threadID, nil, &untracedResolverCalled)
			require.NoError(t, untraced.buildTurnPrompt(context.Background()))
			assert.Equal(t, untraced.turnPrompt, te.turnPrompt, "traced prompt differs from untraced prompt:\n")

			assert.Equal(t, tc.wantResolverCalled, resolverCalled.Load(), "resolverCalled")
			for _, sub := range tc.wantPromptContains {
				assert.Contains(t, te.turnPrompt, sub, "expected prompt containing")
			}
			for _, sub := range tc.wantPromptExcludes {
				assert.NotContains(t, te.turnPrompt, sub, "expected prompt NOT containing")
			}
			assertPromptSpans(t, rec.Ended(), tc.wantSpans, tc.wantAbsent)
		})
	}
}

type promptSummaryCache struct {
	summary string
	msgID   string
}

type buildTurnPromptColdStartCase struct {
	name                string
	isCold              bool
	threadSnapshot      bool
	mode                string
	histMsgs            []HistoryMessage
	fetchErr            error
	cached              promptSummaryCache
	wantSummarizeThread bool
	wantPromptContains  []string
	wantPromptExcludes  []string
	wantSpans           []wantPromptSpan
	wantAbsent          []string
}

func newColdStartTurnPromptFixture(t *testing.T, tc buildTurnPromptColdStartCase, threadID string, tp trace.TracerProvider) *turnExecution {
	t.Helper()
	store := testStore(t)
	if tc.cached.summary != "" {
		require.NoError(t, store.SaveThreadSummary(context.Background(), threadID, tc.cached.summary, tc.cached.msgID), "seed thread summary")
	}
	pool := &WorkerPool{
		ctx: context.Background(),
		cfg: WorkerPoolConfig{
			Store:          store,
			TracerProvider: tp,
			HistoryFetcher: func(ctx context.Context, channelID, beforeID string, limit int) ([]HistoryMessage, error) {
				return tc.histMsgs, tc.fetchErr
			},
			LLMFunc: func(ctx context.Context, model, prompt string) (string, error) {
				assert.Fail(t, "summarizer called while building the prompt")
				return "", nil
			},
		},
	}
	return &turnExecution{
		pool: pool, effectiveName: "kitchen", threadID: threadID, currentSessionID: "sess-amb-1", isCold: tc.isCold,
		policy: config.ChannelPolicy{Mode: tc.mode},
		burst:  []db.Message{{ID: "m1", ThreadID: threadID, Content: "turn off kitchen lights", CreatedAt: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}},
	}
}

func TestBuildTurnPrompt_ColdStartHistory(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	twoMsgs := []HistoryMessage{
		{ID: "h-1", AuthorName: "Alice", Content: "plan the build", CreatedAt: now.Add(-time.Hour)},
		{ID: "h-2", AuthorName: "Alice", Content: "ship it", CreatedAt: now.Add(-time.Minute)},
	}
	summaryOut := "<THREAD_SUMMARY>Shipping the build</THREAD_SUMMARY>"
	tests := []buildTurnPromptColdStartCase{
		{
			name: "ColdNewThreadRunsOnRawLookback", isCold: true, threadSnapshot: true, histMsgs: twoMsgs, wantSummarizeThread: true,
			wantPromptContains: []string{"ship it", "turn off kitchen lights"}, wantPromptExcludes: []string{"<THREAD_SUMMARY>"},
			wantSpans: []wantPromptSpan{
				{name: spanPrompt, attrs: []attribute.KeyValue{attrPromptColdStart.Bool(true)}},
				{name: spanPromptChannelSnapshot, parent: spanPrompt, attrs: []attribute.KeyValue{attrPromptSnapshotOK.Bool(true)}},
				{name: spanPromptThreadSummary, parent: spanPrompt, attrs: []attribute.KeyValue{attrPromptSummaryOutcome.String("no_history")}},
				{name: spanPromptSummaryLoad, parent: spanPromptThreadSummary},
				{name: spanPromptHistoryFetch, parent: spanPrompt, attrs: []attribute.KeyValue{attrPromptHistoryLimit.Int(10), attrPromptHistoryCount.Int(2)}},
				{name: spanPromptPrevSessionID, parent: spanPrompt},
				{name: spanPromptScopeInstr, parent: spanPrompt},
			},
			wantAbsent: []string{spanPromptAmbientContext, spanPromptPreviousSession, spanPromptSummaryLLM, spanPromptSummarySave},
		},
		{
			name: "ColdThreadCacheHit", isCold: true, threadSnapshot: true, histMsgs: twoMsgs, cached: promptSummaryCache{summary: summaryOut, msgID: "h-2"}, wantSummarizeThread: true,
			wantPromptContains: []string{"Shipping the build", "ship it"},
			wantSpans: []wantPromptSpan{
				{name: spanPromptThreadSummary, parent: spanPrompt, attrs: []attribute.KeyValue{attrPromptSummaryOutcome.String("cache_hit")}},
				{name: spanPromptHistoryFetch, parent: spanPromptThreadSummary, attrs: []attribute.KeyValue{attrPromptHistoryLimit.Int(10), attrPromptHistoryCount.Int(2)}},
			},
			wantAbsent: []string{spanPromptSummaryLLM, spanPromptSummarySave},
		},
		{
			name: "ColdThreadStaleSummaryStillInjected", isCold: true, threadSnapshot: true, histMsgs: twoMsgs, cached: promptSummaryCache{summary: summaryOut, msgID: "h-0"}, wantSummarizeThread: true,
			wantPromptContains: []string{"Shipping the build", "ship it"},
			wantSpans: []wantPromptSpan{
				{name: spanPromptThreadSummary, parent: spanPrompt, attrs: []attribute.KeyValue{attrPromptSummaryOutcome.String("stale")}},
			},
			wantAbsent: []string{spanPromptSummaryLLM, spanPromptSummarySave},
		},
		{
			name: "ColdThreadHistoryFetchFails", isCold: true, threadSnapshot: true, fetchErr: errors.New("discord 503"), cached: promptSummaryCache{summary: summaryOut, msgID: "h-2"}, wantSummarizeThread: true,
			wantPromptContains: []string{"Shipping the build"},
			wantSpans: []wantPromptSpan{
				{name: spanPromptThreadSummary, parent: spanPrompt, attrs: []attribute.KeyValue{attrPromptSummaryOutcome.String("stale")}},
				{name: spanPromptHistoryFetch, parent: spanPromptThreadSummary, errored: true, attrs: []attribute.KeyValue{attrPromptHistoryLimit.Int(10), attrPromptHistoryCount.Int(0)}},
			},
			wantAbsent: []string{spanPromptSummaryLLM},
		},
		{
			name: "WarmThreadMarksSummarizeThread", threadSnapshot: true, histMsgs: twoMsgs, cached: promptSummaryCache{summary: summaryOut, msgID: "h-2"}, wantSummarizeThread: true,
			wantPromptContains: []string{"turn off kitchen lights"}, wantPromptExcludes: []string{"<THREAD_SUMMARY>", "ship it"},
			wantAbsent: []string{spanPromptThreadSummary},
		},
		{
			name: "WarmThreadInjectsWidgetLookback", threadSnapshot: true,
			histMsgs: []HistoryMessage{
				{ID: "h-user", AuthorName: "Alice", Content: "regular thread message", CreatedAt: now.Add(-time.Hour)},
				{ID: "h-widget", AuthorName: "Aerial", Role: "Assistant", IsWidget: true, Content: "Build #42 passed", CreatedAt: now.Add(-time.Minute)},
			},
			cached: promptSummaryCache{summary: summaryOut, msgID: "h-2"}, wantSummarizeThread: true,
			wantPromptContains: []string{"Build #42 passed", "<CHANNEL_HISTORY>"},
			wantPromptExcludes: []string{"regular thread message", "<THREAD_SUMMARY>"},
			wantSpans: []wantPromptSpan{
				{name: spanPromptHistoryFetch, parent: spanPrompt, attrs: []attribute.KeyValue{attrPromptHistoryLimit.Int(10), attrPromptHistoryCount.Int(2)}},
			},
			wantAbsent: []string{spanPromptThreadSummary},
		},
		{
			name: "ChannelModeThreadDoesNotSummarize", isCold: true, threadSnapshot: true, mode: "channel", histMsgs: twoMsgs, cached: promptSummaryCache{summary: summaryOut, msgID: "h-2"},
			wantPromptContains: []string{"ship it"}, wantPromptExcludes: []string{"<THREAD_SUMMARY>"},
			wantAbsent: []string{spanPromptThreadSummary},
		},
		{
			name: "WarmChannelModeLookback", mode: "channel", histMsgs: twoMsgs[1:],
			wantPromptContains: []string{"ship it"},
			wantSpans: []wantPromptSpan{
				{name: spanPromptHistoryFetch, parent: spanPrompt, attrs: []attribute.KeyValue{attrPromptHistoryLimit.Int(10), attrPromptHistoryCount.Int(1)}},
			},
			wantAbsent: []string{spanPromptThreadSummary, spanPromptPrevSessionID},
		},
	}
	for i, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			threadID := fmt.Sprintf("t-btp-cs-%d", i)
			if tc.threadSnapshot {
				CacheDiscordChannel(&discordgo.Channel{ID: threadID, ParentID: "p-" + threadID, Type: discordgo.ChannelTypeGuildPublicThread})
			}

			rec, tp, ctx, root := newPromptBuildRecorder()
			te := newColdStartTurnPromptFixture(t, tc, threadID, tp)
			require.NoError(t, te.buildTurnPrompt(ctx))
			root.End()

			// Same inputs without a recording tracer must yield byte-identical prompt text.
			untraced := newColdStartTurnPromptFixture(t, tc, threadID, nil)
			require.NoError(t, untraced.buildTurnPrompt(context.Background()))
			assert.Equal(t, untraced.turnPrompt, te.turnPrompt, "traced prompt differs from untraced prompt:\n")

			assert.Equal(t, tc.wantSummarizeThread, te.summarizeThread, "summarizeThread")
			for _, sub := range tc.wantPromptContains {
				assert.Contains(t, te.turnPrompt, sub, "expected prompt containing")
			}
			for _, sub := range tc.wantPromptExcludes {
				assert.NotContains(t, te.turnPrompt, sub, "expected prompt NOT containing")
			}
			assertPromptSpans(t, rec.Ended(), tc.wantSpans, tc.wantAbsent)
		})
	}
}

func TestBuildTurnPrompt_WarmThreadSkipsChecklistCardInWidgetLookback(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	threadID := "t-btp-cs-checklist-skip"
	CacheDiscordChannel(&discordgo.Channel{ID: threadID, ParentID: "p-" + threadID, Type: discordgo.ChannelTypeGuildPublicThread})

	dg := &discordgo.Session{State: &discordgo.State{User: &discordgo.User{ID: "bot-id", Username: "aerial"}}}
	histMsgs := convertDiscordMessagesToHistory(dg, []*discordgo.Message{
		{
			ID:        "h-checklist",
			Timestamp: now.Add(-2 * time.Minute),
			Flags:     discordgo.MessageFlagsIsComponentsV2 | discordgo.MessageFlagsSuppressNotifications,
			Author:    &discordgo.User{ID: "bot-id", Username: "aerial", Bot: true},
			Components: []discordgo.MessageComponent{
				&discordgo.Container{
					ID: ChecklistContainerComponentID,
					Components: []discordgo.MessageComponent{
						&discordgo.TextDisplay{Content: "### Interrupted"},
						&discordgo.TextDisplay{Content: "▸ Stale checklist step"},
					},
				},
			},
		},
		{
			ID:        "h-build-widget",
			Timestamp: now.Add(-time.Minute),
			Flags:     discordgo.MessageFlagsIsComponentsV2 | discordgo.MessageFlagsSuppressNotifications,
			Author:    &discordgo.User{ID: "bot-id", Username: "aerial", Bot: true},
			Components: []discordgo.MessageComponent{
				&discordgo.Container{
					Components: []discordgo.MessageComponent{
						&discordgo.TextDisplay{Content: "Build #99 passed"},
					},
				},
			},
		},
	})

	tc := buildTurnPromptColdStartCase{
		name:                "WarmThreadSkipsChecklistCardInWidgetLookback",
		threadSnapshot:      true,
		histMsgs:            histMsgs,
		cached:              promptSummaryCache{summary: "<THREAD_SUMMARY>Shipping the build</THREAD_SUMMARY>", msgID: "h-2"},
		wantSummarizeThread: true,
	}
	te := newColdStartTurnPromptFixture(t, tc, threadID, nil)
	require.NoError(t, te.buildTurnPrompt(context.Background()))

	assert.Contains(t, te.turnPrompt, "Build #99 passed", "expected build widget in warm lookback prompt")
	assert.Contains(t, te.turnPrompt, "<CHANNEL_HISTORY>", "expected build widget in warm lookback prompt")
	for _, excluded := range []string{"Stale checklist step", "### Interrupted"} {
		assert.NotContains(t, te.turnPrompt, excluded, "expected checklist card content")
	}
}

func TestWorker_RotatedSession_TreatsTurnOneAsColdStart(t *testing.T) {
	t.Parallel()
	store := testStore(t)
	tmpDir := t.TempDir()
	sessMgr := session.New(tmpDir, tmpDir)
	threadID, oldSessionID, newSessionID := "thread-rotated-cold-test", "11111111-1111-1111-1111-111111111111", "22222222-2222-2222-2222-222222222222"

	require.NoError(t, store.SaveSessionID(context.Background(), threadID, oldSessionID), "SaveSessionID")
	require.NoError(t, store.RotateSessionID(context.Background(), threadID, newSessionID), "RotateSessionID")
	require.NoError(t, store.SaveThreadSummary(context.Background(), threadID, "<THREAD_SUMMARY>Discussed earlier deployment</THREAD_SUMMARY>", "msg-pre-rot"), "SaveThreadSummary")

	CacheDiscordChannel(&discordgo.Channel{ID: threadID, GuildID: "g1", ParentID: "parent-chan", Type: discordgo.ChannelTypeGuildPublicThread})

	var mu sync.Mutex
	var capturedPrompts []string
	appCfg := config.NewFromData(&config.ConfigData{Channels: map[string]config.ChannelPolicy{"default": {Mode: "threads"}}})

	pool := New(appCfg, WorkerPoolConfig{
		SessionManager: sessMgr, Store: store, BackoffBase: 10 * time.Millisecond, MaxAttempts: 1,
		HistoryFetcher: func(ctx context.Context, tid, beforeID string, limit int) ([]HistoryMessage, error) {
			return []HistoryMessage{{ID: "msg-hist-1", AuthorName: "test-user", Content: "pre-rotation message", CreatedAt: time.Now().Add(-10 * time.Minute)}}, nil
		},
		LLMFunc: func(ctx context.Context, model, prompt string) (string, error) {
			return "<THREAD_SUMMARY>Discussed earlier deployment</THREAD_SUMMARY>", nil
		},
		RunnerFunc: func(ctx context.Context, agyBin, prompt, sessionID, apiKey, model string, timeoutMinutes int) (string, string, int, error) {
			mu.Lock()
			capturedPrompts = append(capturedPrompts, prompt)
			mu.Unlock()
			return mockJSONResponse(sessionID, "Turn response"), "", 0, nil
		},
		DeliveryFunc: func(s *discordgo.Session, channelID, text string) error { return nil },
		TypingFunc:   func(s *discordgo.Session, channelID string) func() { return func() {} },
	})
	pool.Start()
	defer pool.Stop()

	for _, m := range []db.Message{
		{ID: "msg-post-rot-1", ThreadID: threadID, Content: "what was discussed earlier?", Status: db.StatusPending},
		{ID: "msg-post-rot-2", ThreadID: threadID, Content: "follow-up question", Status: db.StatusPending},
	} {
		require.NoError(t, insertMessage(store, m), "insertMessage")
		lt := runLiveBurst(context.Background(), pool, threadID, "turn-"+m.ID, m.ID)
		require.NoError(t, lt.err, "turn %s", m.ID)
		require.Equal(t, OutcomeCompleted, lt.outcome, "turn %s", m.ID)
	}

	mu.Lock()
	defer mu.Unlock()
	require.Len(t, capturedPrompts, 2, "Expected 2 captured prompts")
	for _, sub := range []string{"<THREAD_SUMMARY>Discussed earlier deployment</THREAD_SUMMARY>", "<PREVIOUS_SESSION>", "<CHANNEL_HISTORY>"} {
		assert.Contains(t, capturedPrompts[0], sub, "Turn 1 prompt missing expected cold-start context")
	}
	for _, sub := range []string{"<THREAD_SUMMARY>", "<PREVIOUS_SESSION>", "<CHANNEL_HISTORY>"} {
		assert.NotContains(t, capturedPrompts[1], sub, "Turn 2 prompt unexpectedly contained cold-start context")
	}
}

func TestResolveThreadColdStartSummary_LoadOnly(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	lookback := []HistoryMessage{
		{ID: "msg-9", Content: "older", CreatedAt: now.Add(-time.Hour)},
		{ID: "msg-10", Content: "newest pre-burst", CreatedAt: now},
	}
	saved := "<THREAD_SUMMARY>Saved</THREAD_SUMMARY>"

	tests := []struct {
		name             string
		cachedSum        string
		cachedMsgID      string
		histMsgs         []HistoryMessage
		wantSummary      string
		wantFetchLimits  []int
		wantOutcome      string
		wantSavedSummary string
		wantSavedMsgID   string
	}{
		{name: "watermark is latest pre-burst message", cachedSum: saved, cachedMsgID: "msg-10", histMsgs: lookback, wantSummary: saved, wantFetchLimits: []int{10}, wantOutcome: "cache_hit", wantSavedSummary: saved, wantSavedMsgID: "msg-10"},
		{name: "watermark inside lookback", cachedSum: saved, cachedMsgID: "msg-9", histMsgs: lookback, wantSummary: saved, wantFetchLimits: []int{10}, wantOutcome: "cache_hit", wantSavedSummary: saved, wantSavedMsgID: "msg-9"},
		{name: "watermark older than lookback is stale but injected", cachedSum: saved, cachedMsgID: "msg-1", histMsgs: lookback, wantSummary: saved, wantFetchLimits: []int{10}, wantOutcome: "stale", wantSavedSummary: saved, wantSavedMsgID: "msg-1"},
		{name: "empty lookback is stale but injected", cachedSum: saved, cachedMsgID: "msg-10", wantSummary: saved, wantFetchLimits: []int{10}, wantOutcome: "stale", wantSavedSummary: saved, wantSavedMsgID: "msg-10"},
		{name: "no saved summary skips the fetch", histMsgs: lookback, wantOutcome: "no_history"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var llmPrompts []string
			var fetchLimits []int

			store := testStore(t)
			if tc.cachedSum != "" {
				require.NoError(t, store.SaveThreadSummary(context.Background(), "th-test", tc.cachedSum, tc.cachedMsgID), "SaveThreadSummary")
			}
			rec, tp, ctx, root := newPromptBuildRecorder()
			pool := &WorkerPool{ctx: context.Background(), cfg: WorkerPoolConfig{
				Store: store, TracerProvider: tp,
				LLMFunc: func(ctx context.Context, model, prompt string) (string, error) {
					mu.Lock()
					llmPrompts = append(llmPrompts, prompt)
					mu.Unlock()
					return "<THREAD_SUMMARY>unexpected</THREAD_SUMMARY>", nil
				},
			}}
			te := &turnExecution{pool: pool, threadID: "th-test"}

			got := te.resolveThreadColdStartSummary(ctx, func(_ context.Context, limit int) []HistoryMessage {
				fetchLimits = append(fetchLimits, limit)
				return tc.histMsgs
			})
			root.End()

			assertPromptSpans(t, rec.Ended(), []wantPromptSpan{
				{name: spanPromptThreadSummary, parent: spanPrompt, attrs: []attribute.KeyValue{attrPromptSummaryOutcome.String(tc.wantOutcome)}},
				{name: spanPromptSummaryLoad, parent: spanPromptThreadSummary},
			}, []string{spanPromptSummaryLLM, spanPromptSummarySave})
			assert.Equal(t, tc.wantSummary, got, "resolveThreadColdStartSummary()")
			assert.True(t, slices.Equal(fetchLimits, tc.wantFetchLimits), "history fetch limits = %v, want %v", fetchLimits, tc.wantFetchLimits)
			assert.Empty(t, llmPrompts, "cold start sent")
			sum, msgID, err := store.GetThreadSummary(context.Background(), "th-test")
			require.NoError(t, err, "GetThreadSummary")
			assert.Equal(t, tc.wantSavedSummary, sum, "stored summary")
			assert.Equal(t, tc.wantSavedMsgID, msgID, "stored summary msgID")
		})
	}
}

func TestWorker_BurstHelpers_LowEffort(t *testing.T) {
	t.Parallel()
	burstTests := []struct {
		name       string
		burst      []db.Message
		wantModel  string
		wantEffort string
	}{
		{name: "NilBurst", burst: nil, wantModel: "", wantEffort: "high"},
		{name: "NormalBurst", burst: []db.Message{{ID: "m1", Effort: "high", Model: "gemini-3.1-pro"}, {ID: "m2"}}, wantModel: "gemini-3.1-pro", wantEffort: "high"},
		{name: "FlashBurst", burst: []db.Message{{ID: "m1"}, {ID: "m2", Model: "  gemini-4-flash  "}}, wantModel: "gemini-4-flash", wantEffort: "low"},
		{name: "LowEffortFieldBurst", burst: []db.Message{{ID: "m1", Effort: " LOW "}}, wantModel: "", wantEffort: "low"},
		{name: "MediumEffortFieldBurst", burst: []db.Message{{ID: "m1", Effort: " MEDIUM "}}, wantModel: "", wantEffort: "medium"},
		{name: "FlashMediumModelBurstNotLow", burst: []db.Message{{ID: "m1", Model: "gemini-3.8-flash-medium"}}, wantModel: "gemini-3.8-flash-medium", wantEffort: "medium"},
	}
	for _, tt := range burstTests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.wantModel, extractBurstModel(tt.burst), "extractBurstModel")
			assert.Equal(t, tt.wantEffort, resolveBurstEffort(tt.burst), "resolveBurstEffort")
		})
	}
}

// turnEndHistory returns thread messages with IDs first..last, one minute apart; even IDs are Assistant replies.
func turnEndHistory(base time.Time, first, last int) []HistoryMessage {
	msgs := make([]HistoryMessage, 0, last-first+1)
	for id := first; id <= last; id++ {
		role := "User"
		if id%2 == 0 {
			role = "Assistant"
		}
		msgs = append(msgs, HistoryMessage{ID: strconv.Itoa(id), Role: role, AuthorName: role, Content: fmt.Sprintf("content-%d", id), CreatedAt: base.Add(time.Duration(id-first) * time.Minute)})
	}
	return msgs
}

func TestRefreshThreadSummaryAtTurnEnd_Skips(t *testing.T) {
	t.Parallel()
	base := time.Now().UTC().Add(-time.Hour)
	prior := "<THREAD_SUMMARY>Prior</THREAD_SUMMARY>"
	window := turnEndHistory(base, 1000, 1008)

	tests := []turnEndRefreshSkipCase{
		{name: "no history fetched", turnStatus: "success", wantOutcome: "no_history", wantSum: prior, wantMsgID: "1001"},
		{name: "non-thread turn skipped", histMsgs: window, turnStatus: "success", notThread: true, wantSum: prior, wantMsgID: "1001"},
		{name: "dispatch turn skipped", histMsgs: window, turnStatus: "success", dispatch: true, wantSum: prior, wantMsgID: "1001"},
		{name: "ephemeral turn skipped", histMsgs: window, turnStatus: "success", ephem: true, wantSum: prior, wantMsgID: "1001"},
		{name: "failed turn skipped", histMsgs: window, turnStatus: "failed", wantSum: prior, wantMsgID: "1001"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runTurnEndRefreshSkipCase(t, tc, prior, "1001", "1007")
		})
	}
}

// turnEndRefreshSkipCase tests bypass conditions that prevent summary generation at turn end.
type turnEndRefreshSkipCase struct {
	name        string
	turnStatus  string
	notThread   bool
	dispatch    bool
	ephem       bool
	histMsgs    []HistoryMessage
	wantOutcome string
	wantSum     string
	wantMsgID   string
}

func runTurnEndRefreshSkipCase(t *testing.T, tc turnEndRefreshSkipCase, cachedSum, cachedMsgID, burstID string) {
	t.Helper()
	var fetchBeforeIDs []string
	store := testStore(t)
	if cachedSum != "" {
		require.NoError(t, store.SaveThreadSummary(context.Background(), "th-end", cachedSum, cachedMsgID), "SaveThreadSummary")
	}
	rec, tp, ctx, root := newPromptBuildRecorder()
	pool := &WorkerPool{ctx: context.Background(), cfg: WorkerPoolConfig{
		Store: store, TracerProvider: tp,
		HistoryFetcher: func(_ context.Context, _, beforeID string, _ int) ([]HistoryMessage, error) {
			fetchBeforeIDs = append(fetchBeforeIDs, beforeID)
			return tc.histMsgs, nil
		},
		LLMFunc: func(_ context.Context, _, prompt string) (string, error) {
			assert.Fail(t, "summarizer unexpectedly called on skipped turn")
			return "", nil
		},
	}}
	te := &turnExecution{
		pool: pool, threadID: "th-end", burst: []db.Message{{ID: burstID, ThreadID: "th-end"}},
		turnStatus: tc.turnStatus, summarizeThread: !tc.notThread, isEphemeral: tc.ephem,
		lease: &testTurnEndSessionLease{},
	}
	if tc.dispatch {
		te.dispatch = &db.Dispatch{ID: "d-1"}
	}
	te.refreshThreadSummaryAtTurnEnd(ctx)
	root.End()

	var wantSpans []wantPromptSpan
	var wantFetches []string
	absent := []string{spanTurnSummaryRefresh, spanPromptHistoryFetch}
	if tc.wantOutcome != "" {
		wantSpans = []wantPromptSpan{{name: spanTurnSummaryRefresh, parent: spanPrompt, attrs: []attribute.KeyValue{attrPromptSummaryOutcome.String(tc.wantOutcome)}}}
		wantFetches, absent = []string{""}, nil
	}
	assertPromptSpans(t, rec.Ended(), wantSpans, absent)
	assert.Equal(t, wantFetches, fetchBeforeIDs, "history fetch beforeIDs")
	sum, msgID, err := store.GetThreadSummary(context.Background(), "th-end")
	require.NoError(t, err, "GetThreadSummary")
	assert.Equal(t, tc.wantSum, sum, "stored summary")
	assert.Equal(t, tc.wantMsgID, msgID, "stored summary msgID")
}

func TestRefreshThreadSummaryAtTurnEnd(t *testing.T) {
	t.Parallel()
	base := time.Now().UTC().Add(-time.Hour)
	prior, fresh := "<THREAD_SUMMARY>Prior</THREAD_SUMMARY>", "Fresh"
	window := turnEndHistory(base, 1000, 1008)

	tests := []turnEndRefreshCase{
		{name: "stale watermark refreshes with prior summary", cachedSum: prior, cachedMsgID: "1001", histMsgs: window, wantOutcome: "refreshed", wantLLMPrompts: 1, wantPromptContains: []string{"<prior_thread_summary>", "Prior", "<thread_origin_anchor>", "content-1008"}, wantSum: fresh, wantMsgID: "1008"},
		{name: "first summary sends whole window", histMsgs: window, wantOutcome: "refreshed", wantLLMPrompts: 1, wantPromptContains: []string{"content-1000", "content-1008"}, wantPromptExcludes: []string{"<prior_thread_summary>"}, wantSum: fresh, wantMsgID: "1008"},
		{name: "watermark at delivered reply is cache hit", cachedSum: prior, cachedMsgID: "1008", histMsgs: window, wantOutcome: "cache_hit", wantSum: prior, wantMsgID: "1008"},
		{name: "watermark among newest five is fresh enough", cachedSum: prior, cachedMsgID: "1004", histMsgs: window, wantOutcome: "fresh_enough", wantSum: prior, wantMsgID: "1004"},
		{name: "watermark among newest five refreshes when lease will rotate", cachedSum: prior, cachedMsgID: "1004", histMsgs: window, rotatingLease: true, wantOutcome: "refreshed", wantLLMPrompts: 1, wantSum: fresh, wantMsgID: "1008"},
		{name: "llm error leaves stored summary untouched", cachedSum: prior, cachedMsgID: "1001", histMsgs: window, llmErr: errors.New("ephemeral pool busy"), wantOutcome: "failed", wantLLMPrompts: 1, wantSum: prior, wantMsgID: "1001"},
		{name: "next burst user message excluded from watermark", cachedSum: prior, cachedMsgID: "1001", histMsgs: turnEndHistory(base, 1000, 1009), wantOutcome: "refreshed", wantLLMPrompts: 1, wantPromptContains: []string{"content-1008"}, wantPromptExcludes: []string{"content-1009"}, wantSum: fresh, wantMsgID: "1008"},
		{name: "mid-turn follow-up keeps watermark before it", cachedSum: prior, cachedMsgID: "1001", histMsgs: append(turnEndHistory(base, 1000, 1007), HistoryMessage{ID: "1009", Role: "User", AuthorName: "User", Content: "content-1009", CreatedAt: base.Add(9 * time.Minute)}, HistoryMessage{ID: "1010", Role: "Assistant", AuthorName: "Assistant", Content: "content-1010", CreatedAt: base.Add(10 * time.Minute)}), wantOutcome: "refreshed", wantLLMPrompts: 1, wantPromptContains: []string{"content-1007"}, wantPromptExcludes: []string{"content-1009", "content-1010"}, wantSum: fresh, wantMsgID: "1007"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runTurnEndRefreshCase(t, tc, fresh)
		})
	}
}

// turnEndRefreshCase is one refreshThreadSummaryAtTurnEnd scenario.
type turnEndRefreshCase struct {
	name               string
	cachedSum          string
	cachedMsgID        string
	histMsgs           []HistoryMessage
	rotatingLease      bool
	llmErr             error
	wantOutcome        string // "" when the refresh is skipped and records no span
	wantLLMPrompts     int
	wantPromptContains []string
	wantPromptExcludes []string
	wantSum            string
	wantMsgID          string
}

type testTurnEndSessionLease struct {
	rotating bool
}

func (*testTurnEndSessionLease) SessionID() string         { return "" }
func (*testTurnEndSessionLease) PreviousSessionID() string { return "" }
func (*testTurnEndSessionLease) IsCold() bool              { return false }
func (*testTurnEndSessionLease) IsEphemeral() bool         { return false }
func (*testTurnEndSessionLease) TurnCount() int            { return 0 }
func (*testTurnEndSessionLease) MarkDirty()                {}
func (*testTurnEndSessionLease) Execute(context.Context, *runner.TurnContext) (*runner.TurnResult, error) {
	return nil, nil
}
func (*testTurnEndSessionLease) Release() error       { return nil }
func (l *testTurnEndSessionLease) ShouldRotate() bool { return l.rotating }

var _ runner.SessionLease = (*testTurnEndSessionLease)(nil)

// runTurnEndRefreshCase runs refreshThreadSummaryAtTurnEnd against a fake store, history fetcher and
// LLM that answers llmOut, then checks the span outcome, recorded summarizer prompts and stored summary.
func runTurnEndRefreshCase(t *testing.T, tc turnEndRefreshCase, llmOut string) {
	t.Helper()
	var mu sync.Mutex
	var llmPrompts, fetchBeforeIDs []string
	store := testStore(t)
	if tc.cachedSum != "" {
		require.NoError(t, store.SaveThreadSummary(context.Background(), "th-end", tc.cachedSum, tc.cachedMsgID), "SaveThreadSummary")
	}
	rec, tp, ctx, root := newPromptBuildRecorder()
	pool := &WorkerPool{ctx: context.Background(), cfg: WorkerPoolConfig{
		Store: store, TracerProvider: tp,
		HistoryFetcher: func(_ context.Context, _, beforeID string, _ int) ([]HistoryMessage, error) {
			mu.Lock()
			fetchBeforeIDs = append(fetchBeforeIDs, beforeID)
			mu.Unlock()
			return tc.histMsgs, nil
		},
		LLMFunc: func(_ context.Context, _, prompt string) (string, error) {
			mu.Lock()
			llmPrompts = append(llmPrompts, prompt)
			mu.Unlock()
			return llmOut, tc.llmErr
		},
	}}
	te := &turnExecution{
		pool: pool, threadID: "th-end", burst: []db.Message{{ID: "1007", ThreadID: "th-end"}},
		turnStatus: "success", summarizeThread: true, isEphemeral: false,
		lease: &testTurnEndSessionLease{rotating: tc.rotatingLease},
	}
	te.refreshThreadSummaryAtTurnEnd(ctx)
	root.End()

	var wantSpans []wantPromptSpan
	var wantFetches []string
	absent := []string{spanTurnSummaryRefresh, spanPromptHistoryFetch}
	if tc.wantOutcome != "" {
		wantSpans = []wantPromptSpan{{name: spanTurnSummaryRefresh, parent: spanPrompt, errored: tc.llmErr != nil, attrs: []attribute.KeyValue{attrPromptSummaryOutcome.String(tc.wantOutcome)}}}
		wantFetches, absent = []string{""}, nil
	}
	assertPromptSpans(t, rec.Ended(), wantSpans, absent)
	assert.Equal(t, wantFetches, fetchBeforeIDs, "history fetch beforeIDs")
	require.Len(t, llmPrompts, tc.wantLLMPrompts, "summarizer prompts")
	for _, p := range llmPrompts {
		assertSubstrings(t, "summarizer prompt", p, tc.wantPromptContains, tc.wantPromptExcludes)
	}
	sum, msgID, err := store.GetThreadSummary(context.Background(), "th-end")
	require.NoError(t, err, "GetThreadSummary")
	assert.Equal(t, tc.wantSum, sum, "stored summary")
	assert.Equal(t, tc.wantMsgID, msgID, "stored summary msgID")
}

func assertSubstrings(t *testing.T, label, got string, contains, excludes []string) {
	t.Helper()
	for _, sub := range contains {
		assert.Contains(t, got, sub, "%s missing", label)
	}
	for _, sub := range excludes {
		assert.NotContains(t, got, sub, "%s unexpectedly contains", label)
	}
}

func TestBuildTurnPrompt_ProgressCardsGuard(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		policyDisabled bool
		burst          []db.Message
		wantDisabled   bool
	}{
		{
			name:         "regular discord user burst allows progress cards",
			burst:        []db.Message{{ID: "m1", AuthorID: "123456789", Content: "check status"}},
			wantDisabled: false,
		},
		{
			name:           "channel policy disables progress cards",
			policyDisabled: true,
			burst:          []db.Message{{ID: "m2", AuthorID: "123456789", Content: "check status"}},
			wantDisabled:   true,
		},
		{
			name:         "http-client burst disables progress cards",
			burst:        []db.Message{{ID: "m3", AuthorID: "http-client", Content: "[VANADIS BUILD COMPLETED]"}},
			wantDisabled: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			te := &turnExecution{
				pool:     &WorkerPool{ctx: context.Background()},
				threadID: "th-pc-guard",
				policy:   config.ChannelPolicy{NoProgressCards: tc.policyDisabled},
				burst:    tc.burst,
			}
			require.NoError(t, te.buildTurnPrompt(context.Background()))
			got := strings.Contains(te.turnPrompt, "- progress_cards: disabled")
			assert.Equal(t, tc.wantDisabled, got, "prompt contains disabled note")
		})
	}
}

func TestBuildDispatchPrompt_RelationshipAndMemoryContext(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		statusCode   int
		responseBody string
		wantContains []string
		wantExcludes []string
	}{
		{
			name:         "injects both relationship context and retrieved memory",
			statusCode:   http.StatusOK,
			responseBody: `{"entities":[{"id":1,"canonical_name":"Sam"}],"context":"Sam (person): Release lead","memory_context":"- [id:11] Check staging first","memory_count":1}`,
			wantContains: []string{"<retrieved_memory>", "- [id:11] Check staging first", "</retrieved_memory>", "<RELATIONSHIP_CONTEXT>", "Sam (person): Release lead", "</RELATIONSHIP_CONTEXT>"},
		},
		{
			name:         "injects retrieved memory when no entities match",
			statusCode:   http.StatusOK,
			responseBody: `{"entities":[],"context":"","memory_context":"- [id:12] Prefer concise alerts","memory_count":1}`,
			wantContains: []string{"<retrieved_memory>", "- [id:12] Prefer concise alerts", "</retrieved_memory>"},
			wantExcludes: []string{"<RELATIONSHIP_CONTEXT>"},
		},
		{
			name:         "fails open on coven error",
			statusCode:   http.StatusInternalServerError,
			responseBody: `{"error":"boom"}`,
			wantExcludes: []string{"<retrieved_memory>", "<RELATIONSHIP_CONTEXT>"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.statusCode)
				_, writeErr := io.WriteString(w, tc.responseBody)
				assert.NoError(t, writeErr)
			}))
			t.Cleanup(srv.Close)

			pool := &WorkerPool{
				ctx:    context.Background(),
				appCfg: newTestAppConfigWithCovenURL(srv.URL),
				cfg:    WorkerPoolConfig{EriHTTPClient: srv.Client()},
			}
			te := &turnExecution{
				pool:     pool,
				dispatch: &db.Dispatch{ID: "dispatch-mem-1", Prompt: "ping Sam about the release"},
			}
			got := te.buildDispatchPrompt(context.Background())
			for _, sub := range tc.wantContains {
				assert.Contains(t, got, sub)
			}
			for _, sub := range tc.wantExcludes {
				assert.NotContains(t, got, sub)
			}
		})
	}
}
