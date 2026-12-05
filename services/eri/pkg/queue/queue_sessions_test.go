package queue

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/pubsubtest"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/delivery"
	"github.com/azylman/aerial/services/eri/pkg/runner"
	"github.com/azylman/aerial/services/eri/pkg/session"
)

func TestWorkerPool_Accessors(t *testing.T) {
	t.Parallel()
	// The accessor never calls the store, so a handle-less SQLStore stands in without a database.
	fake := db.NewSQLStore(nil)
	noopLLM := func(context.Context, string, string) (string, error) { return "", nil }
	appCfg := config.NewFromData(&config.ConfigData{NATSURL: "nats://127.0.0.1:4222"})
	tests := []struct {
		name                                                           string
		pool                                                           *WorkerPool
		wantStoreNil, wantSummaryNil, wantAgentPoolNil, wantLLMFuncNil bool
		wantNATSURL                                                    string
		wantAppCfgNil                                                  bool
	}{
		{"nil", nil, true, true, true, true, "", true},
		{"empty", &WorkerPool{}, true, false, true, true, "", true},
		{"with_fake_and_agentpool", &WorkerPool{cfg: WorkerPoolConfig{Store: fake, LLMFunc: noopLLM}, pools: map[PoolKey]runner.AgentPool{{Ephemeral: false, Effort: "high"}: &testRunnerAgentPool{}}}, false, false, false, false, "", true},
		{"with_appcfg_and_nats", &WorkerPool{appCfg: appCfg, cfg: WorkerPoolConfig{NATSURL: "nats://fallback:4222"}}, true, false, true, true, "nats://127.0.0.1:4222", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.wantStoreNil, tc.pool.Store() == nil, "Store() nil")
			assert.Equal(t, tc.wantSummaryNil, tc.pool.SummaryGroup() == nil, "SummaryGroup() nil")
			assert.Equal(t, tc.wantAgentPoolNil, tc.pool.AgentPool() == nil, "AgentPool() nil")
			assert.Equal(t, tc.wantLLMFuncNil, tc.pool.LLMFunc() == nil, "LLMFunc() nil")
			assert.Equal(t, tc.wantNATSURL, tc.pool.NATSURL(), "NATSURL()")
			assert.Equal(t, tc.wantAppCfgNil, tc.pool.AppConfig() == nil, "AppConfig() nil")
		})
	}
}

func TestWorkerPool_ClassifierAlertDebouncing(t *testing.T) {
	t.Parallel()
	appCfg := config.NewFromData(&config.ConfigData{SystemChannel: "alerts", APIKey: "k", AgyBin: "agy"})
	dg, err := discordgo.New("Bot fake")
	require.NoError(t, err, "discordgo.New failed")

	tests := []struct {
		name, model, rawOutput, endpoint, wantParseSubstr, wantSysSubstr string
	}{
		{"TruncatedAndSanitizedOutput", "gemini-flash", strings.Repeat("x", 700) + "\n```json\n@everyone @here\n```", "http://systemone.test:8000/v1/systemone", "... (truncated)", "http://systemone.test:8000/v1/systemone"},
		{"ShortOutputAndMentions", "gemini-pro", "```json\n@everyone @here\n```", "http://127.0.0.1:8000/v1/systemone", "'''json", "http://127.0.0.1:8000/v1/systemone"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var alerts []string
			alertCh := make(chan struct{}, 4)
			pool := New(appCfg, WorkerPoolConfig{
				DiscordSession: dg,
				SystemAlertFunc: func(s *discordgo.Session, ch, title, text string) error {
					mu.Lock()
					alerts = append(alerts, text)
					mu.Unlock()
					alertCh <- struct{}{}
					return nil
				},
			})

			pool.cfg.Classifier.OnParseError(tc.model, tc.rawOutput, errors.New("parse 1"))
			waitForCompletion(t, alertCh, time.Second, tc.name+"/parse")
			pool.cfg.Classifier.OnParseError(tc.model, "duplicate", errors.New("parse 2"))

			pool.cfg.Classifier.OnSystemAlert(tc.endpoint, errors.New("refused 1"))
			waitForCompletion(t, alertCh, time.Second, tc.name+"/sys")
			pool.cfg.Classifier.OnSystemAlert(tc.endpoint, errors.New("refused 2"))

			mu.Lock()
			defer mu.Unlock()
			require.Len(t, alerts, 2, "expected 2 debounced alerts")
			assert.Contains(t, alerts[0], tc.wantParseSubstr, "parse alert missing")
			assert.Contains(t, alerts[1], tc.wantSysSubstr, "sys alert missing")
		})
	}
}

func TestWorkerPool_ResolveChannelID(t *testing.T) {
	t.Parallel()
	mockSess, err := discordgo.New("Bot fake-token")
	require.NoError(t, err, "discordgo.New failed")
	mockSess.State = discordgo.NewState()
	err = mockSess.State.GuildAdd(&discordgo.Guild{
		ID: "guild-1",
		Channels: []*discordgo.Channel{
			{ID: "1564150557705248879", Name: "prospera"},
		},
	})
	require.NoError(t, err, "GuildAdd failed")
	pool := New(nil, WorkerPoolConfig{DiscordSession: mockSess})
	nilSessPool := New(nil, WorkerPoolConfig{})

	tests := []struct {
		name       string
		pool       *WorkerPool
		input      string
		want       string
		wantErr    bool
		wantErrSub string
	}{
		{name: "nil pool with snowflake", pool: nil, input: "1564150557705248879", want: "1564150557705248879"},
		{name: "nil pool with hash snowflake", pool: nil, input: "#1564150557705248879", want: "1564150557705248879"},
		{name: "nil pool with name", pool: nil, input: "prospera", wantErr: true, wantErrSub: "worker pool is nil"},
		{name: "direct numeric snowflake", pool: pool, input: "1564150557705248879", want: "1564150557705248879"},
		{name: "hash numeric snowflake", pool: pool, input: "#1564150557705248879", want: "1564150557705248879"},
		{name: "whitespace padded snowflake", pool: pool, input: "  1564150557705248879  ", want: "1564150557705248879"},
		{name: "channel name resolved", pool: pool, input: "prospera", want: "1564150557705248879"},
		{name: "hash channel name resolved", pool: pool, input: "#prospera", want: "1564150557705248879"},
		{name: "nil discord session error", pool: nilSessPool, input: "prospera", wantErr: true, wantErrSub: "discord session is nil"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := tc.pool.ResolveChannelID(tc.input)
			require.Equal(t, tc.wantErr, err != nil, "ResolveChannelID(%q) error = %v", tc.input, err)
			if tc.wantErrSub != "" {
				require.ErrorContains(t, err, tc.wantErrSub, "ResolveChannelID(%q)", tc.input)
			}
			require.Equal(t, tc.want, got, "ResolveChannelID(%q)", tc.input)
		})
	}
}

func TestWorkerPool_DeliverDirectWithAttachments(t *testing.T) {
	t.Parallel()
	mockPool := New(nil, WorkerPoolConfig{
		DeliveryWithAttachmentsFunc: func(s *discordgo.Session, channelID, text string, atts []*delivery.Attachment) error {
			if channelID == "error-channel" {
				return errors.New("delivery failed")
			}
			return nil
		},
		DeliveryFunc: func(s *discordgo.Session, channelID, text string) error {
			if channelID == "error-channel" {
				return errors.New("direct delivery failed")
			}
			return nil
		},
	})
	nilHandlerPool := &WorkerPool{}
	nilSessWithHandlerPool := &WorkerPool{
		cfg: WorkerPoolConfig{
			DeliveryWithAttachmentsFunc: nil,
		},
	}

	att := &delivery.Attachment{Filename: "audio.wav", ContentType: "audio/wav", Data: []byte("wavdata")}

	tests := []struct {
		name        string
		pool        *WorkerPool
		channelID   string
		text        string
		attachments []*delivery.Attachment
		wantErr     bool
		wantErrSub  string
	}{
		{name: "nil pool with attachments", pool: nil, channelID: "1564150557705248879", text: "hello", attachments: []*delivery.Attachment{att}, wantErr: true, wantErrSub: "worker pool is nil"},
		{name: "nil pool with zero attachments delegates to DeliverDirect", pool: nil, channelID: "1564150557705248879", text: "hello", attachments: nil, wantErr: true, wantErrSub: "worker pool is nil"},
		{name: "zero attachments delegates to DeliverDirect success", pool: mockPool, channelID: "1564150557705248879", text: "text only", attachments: nil, wantErr: false},
		{name: "zero attachments delegates to DeliverDirect error", pool: mockPool, channelID: "error-channel", text: "text only", attachments: nil, wantErr: true, wantErrSub: "direct delivery failed"},
		{name: "valid delivery with attachments success", pool: mockPool, channelID: "1564150557705248879", text: "with audio", attachments: []*delivery.Attachment{att}, wantErr: false},
		{name: "valid delivery with attachments error", pool: mockPool, channelID: "error-channel", text: "with audio", attachments: []*delivery.Attachment{att}, wantErr: true, wantErrSub: "delivery failed"},
		{name: "nil discord session and nil handler returns error", pool: nilHandlerPool, channelID: "1564150557705248879", text: "hello", attachments: []*delivery.Attachment{att}, wantErr: true, wantErrSub: "discord session is not connected"},
		{name: "nil discord session with nil handler on struct", pool: nilSessWithHandlerPool, channelID: "1564150557705248879", text: "hello", attachments: []*delivery.Attachment{att}, wantErr: true, wantErrSub: "discord session is not connected"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.pool.DeliverDirectWithAttachments(tc.channelID, tc.text, tc.attachments)
			require.Equal(t, tc.wantErr, err != nil, "DeliverDirectWithAttachments error = %v", err)
			if tc.wantErrSub != "" {
				require.ErrorContains(t, err, tc.wantErrSub, "DeliverDirectWithAttachments")
			}
		})
	}
}

type dispatchExecutionHeadlessCase struct {
	name         string
	source       string
	sessionID    string
	prompt       string
	respJSON     string
	wantStatus   string
	wantRespText string
}

func setupHeadlessWorkerPool(t *testing.T, tc dispatchExecutionHeadlessCase, store db.Store, bus pubsub.Bus) *WorkerPool {
	t.Helper()
	return NewWorkerPool(WorkerPoolConfig{
		Store:    store,
		EventBus: bus,
		DeliveryFunc: func(s *discordgo.Session, c, text string) error {
			assert.Fail(t, "unexpected Discord DeliveryFunc call for headless dispatch")
			return nil
		},
		TypingFunc: func(s *discordgo.Session, c string) func() {
			assert.Fail(t, "unexpected Discord TypingFunc call for headless dispatch")
			return func() {}
		},
		RunnerWithOptionsFunc: func(ctx context.Context, agyBin, prompt, sID, apiKey, model string, opts runner.WatchdogOptions) (string, string, int, error) {
			return tc.respJSON, "", 0, nil
		},
	})
}

func assertHeadlessDispatchResult(t *testing.T, store db.Store, dispID string, tc dispatchExecutionHeadlessCase) {
	t.Helper()
	d, err := store.GetDispatch(context.Background(), dispID)
	require.NoError(t, err, "failed to fetch dispatch")
	require.NotNil(t, d, "failed to fetch dispatch")
	require.Equal(t, tc.wantStatus, d.Status, "dispatch %s status mismatch", dispID)
	require.Equal(t, tc.wantRespText, d.ResponseText, "response text mismatch")
}

func runDispatchExecutionHeadlessCase(t *testing.T, tc dispatchExecutionHeadlessCase) {
	t.Helper()
	store := db.NewSQLStore(newTestDB(t))

	memBus := pubsubtest.NewMemoryBus()
	defer memBus.Close()
	require.NoError(t, pubsub.EnsureCoreStreams(context.Background(), memBus), "EnsureCoreStreams")

	pool := setupHeadlessWorkerPool(t, tc, store, memBus)
	defer pool.Stop()

	disp := db.Dispatch{
		ID:        uuid.New().String(),
		Source:    tc.source,
		SessionID: tc.sessionID,
		Prompt:    tc.prompt,
		Status:    db.StatusPending,
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}
	seedDispatchRows(t, store, []db.Dispatch{disp})
	lt := runLiveDispatch(context.Background(), pool, dispatchSessionKey(disp), "turn-1", disp.ID)
	require.NoError(t, lt.err, "turn")
	require.Equal(t, OutcomeCompleted, lt.outcome, "turn outcome")

	assertHeadlessDispatchResult(t, store, disp.ID, tc)
}

func TestDispatchExecution_HeadlessAndNoDiscordCalls(t *testing.T) {
	t.Parallel()
	tests := []dispatchExecutionHeadlessCase{
		{
			name:         "ephemeral vanadis chunk",
			source:       "vanadis",
			sessionID:    "",
			prompt:       "[VANADIS BUILD CHUNK EXECUTION] Chunk 2",
			respJSON:     `{"conversation_id":"99999999-9999-9999-9999-999999999999","status":"SUCCESS","response":"chunk 2 passed"}`,
			wantStatus:   db.StatusCompleted,
			wantRespText: "chunk 2 passed",
		},
		{
			name:         "stateful heartbeat run",
			source:       "heartbeat",
			sessionID:    "heartbeat-health",
			prompt:       "run health heartbeat",
			respJSON:     `{"conversation_id":"88888888-8888-8888-8888-888888888888","status":"SUCCESS","response":"all systems normal"}`,
			wantStatus:   db.StatusCompleted,
			wantRespText: "all systems normal",
		},
		{
			name:         "vanadis chunk execution completes successfully",
			source:       "vanadis",
			sessionID:    "vanadis-chunk-step-err",
			prompt:       "[VANADIS BUILD CHUNK EXECUTION]\nBuild ID: build-err\nChunk ID: chunk-step-err",
			respJSON:     `{"conversation_id":"77777777-7777-7777-7777-777777777777","status":"SUCCESS","response":"done"}`,
			wantStatus:   db.StatusCompleted,
			wantRespText: "done",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runDispatchExecutionHeadlessCase(t, tc)
		})
	}
}

func TestDispatchExecution_ColdStartAndRotation(t *testing.T) {
	t.Parallel()
	store := db.NewSQLStore(newTestDB(t))
	ctx := context.Background()

	seedDispatchRows(t, store, []db.Dispatch{{
		ID:        "prev-run-1",
		Source:    "heartbeat",
		SessionID: "heartbeat-rot",
		Prompt:    "initial check",
		Summary:   "checked cluster status",
		Status:    db.StatusCompleted,
		CreatedAt: time.Now().UTC().Add(-10 * time.Minute),
	}})

	var capturedPrompt string
	var promptMu sync.Mutex

	pool := NewWorkerPool(WorkerPoolConfig{
		Store: store,
		RunnerWithOptionsFunc: func(ctx context.Context, agyBin, prompt, sID, apiKey, model string, opts runner.WatchdogOptions) (string, string, int, error) {
			promptMu.Lock()
			capturedPrompt = prompt
			promptMu.Unlock()
			return `{"conversation_id":"77777777-7777-7777-7777-777777777777","status":"SUCCESS","response":"done"}`, "", 0, nil
		},
	})
	defer pool.Stop()

	seedSessionTurns(t, store, "heartbeat-rot", session.DefaultMaxSessionTurns-1)

	disp := db.Dispatch{
		ID:        "disp-rot-test",
		Source:    "heartbeat",
		SessionID: "heartbeat-rot",
		Prompt:    "hourly maintenance",
		Status:    db.StatusPending,
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}
	seedDispatchRows(t, store, []db.Dispatch{disp})
	lt := runLiveDispatch(ctx, pool, dispatchSessionKey(disp), "turn-1", disp.ID)
	require.NoError(t, lt.err, "turn")
	require.Equal(t, OutcomeCompleted, lt.outcome, "turn outcome")

	promptMu.Lock()
	p := capturedPrompt
	promptMu.Unlock()

	assert.Contains(t, p, "<DISPATCH_HISTORY>", "cold-start dispatch prompt")
	assert.Contains(t, p, "Recent runs for session heartbeat-rot:", "cold-start dispatch prompt")
	assert.Contains(t, p, "<SYSTEM_DIRECTIVE>")
	assert.Contains(t, p, "This is a headless dispatch turn; your response will not be delivered to Discord.")

	count, err := store.GetSessionTurnCount(ctx, "heartbeat-rot")
	require.NoError(t, err, "GetSessionTurnCount")
	require.Equal(t, 0, count, "expected session turn count to be reset after rotation, but still > 0")
}

func TestDispatchExecution_RetriesAndFailure(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		source         string
		sessionID      string
		prompt         string
		wantStatus     string
		wantMinRetries int
	}{
		{
			name:           "heartbeat dispatch exhausts retries to failed status",
			source:         "heartbeat",
			sessionID:      "heartbeat-failing",
			prompt:         "fail this dispatch",
			wantStatus:     db.StatusFailed,
			wantMinRetries: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := db.NewSQLStore(newTestDB(t))
			ctx := context.Background()

			disp := db.Dispatch{
				ID:        uuid.New().String(),
				Source:    tc.source,
				SessionID: tc.sessionID,
				Prompt:    tc.prompt,
				Status:    db.StatusPending,
			}
			seedDispatchRows(t, store, []db.Dispatch{disp})

			pool := New(nil, WorkerPoolConfig{
				Store:       store,
				MaxAttempts: 2,
				BackoffBase: 1 * time.Millisecond,
				RunnerWithOptionsFunc: func(ctx context.Context, agyBin, prompt, sID, apiKey, model string, opts runner.WatchdogOptions) (string, string, int, error) {
					return "", "fatal error", 1, errors.New("simulated dispatch execution error")
				},
			})
			defer pool.Stop()

			lt := runLiveDispatch(ctx, pool, dispatchSessionKey(disp), "turn-1", disp.ID)
			require.NoError(t, lt.err, "turn")
			require.Equal(t, OutcomeFailed, lt.outcome, "turn outcome")

			d, err := store.GetDispatch(ctx, disp.ID)
			require.NoError(t, err, "failed to get dispatch %s", disp.ID)
			require.NotNil(t, d, "failed to get dispatch %s", disp.ID)
			require.Equal(t, tc.wantStatus, d.Status, "dispatch %s did not reach status", disp.ID)
			require.GreaterOrEqual(t, d.RetryCount, tc.wantMinRetries, "retry_count")
		})
	}
}

// dispatchSessionKey is the coordinator session key a dispatch runs under: its session, or its
// own ID when it has none.
func dispatchSessionKey(d db.Dispatch) string {
	if d.SessionID != "" {
		return d.SessionID
	}
	return "dispatch-" + d.ID
}
