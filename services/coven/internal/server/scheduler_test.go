package server

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	restate "github.com/restatedev/sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/restatetest"
	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
)

func TestWorker_ArmDreamerAndStart(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name               string
		callStart          bool
		role               string
		adminFailures      int
		armFailures        int
		cancelOn           string
		preCancel          bool
		wantErr            error
		wantPaths          []string
		wantArmIdempotency string
	}{
		{
			name:      "ArmDreamer_RegistersAndArms",
			callStart: false,
			cancelOn:  "never",
			wantPaths: []string{"/deployments", "/CovenDreamer/aerial/Arm"},
		},
		{
			name:          "ArmDreamer_RegistrationRetry",
			callStart:     false,
			adminFailures: 1,
			cancelOn:      "never",
			wantPaths:     []string{"/deployments", "/deployments", "/CovenDreamer/aerial/Arm"},
		},
		{
			name:      "ArmDreamer_RegistrationContextCancel",
			callStart: false,
			cancelOn:  "deploy",
			wantErr:   context.Canceled,
			wantPaths: []string{"/deployments"},
		},
		{
			name:        "ArmDreamer_PostContextCancel",
			callStart:   false,
			armFailures: 1,
			cancelOn:    "arm",
			wantErr:     context.Canceled,
			wantPaths:   []string{"/deployments", "/CovenDreamer/aerial/Arm"},
		},
		{
			// HindsightIngest is armed unconditionally even with default disabled config so hot-reloading hindsight.enabled takes effect without a restart.
			name:               "Start_Success",
			callStart:          true,
			wantErr:            context.Canceled,
			wantPaths:          []string{"/deployments", "/CovenDreamer/aerial/Arm", "/deployments", "/CovenRelationships/aerial/Arm", "/deployments", "/HindsightIngest/aerial/Arm"},
			wantArmIdempotency: "coven:hindsight:ingest:arm:aerial",
		},
		{
			name:               "Start_ArmRetry",
			callStart:          true,
			armFailures:        1,
			wantErr:            context.Canceled,
			wantPaths:          []string{"/deployments", "/CovenDreamer/aerial/Arm", "/deployments", "/CovenDreamer/aerial/Arm", "/deployments", "/CovenRelationships/aerial/Arm", "/deployments", "/HindsightIngest/aerial/Arm"},
			wantArmIdempotency: "coven:hindsight:ingest:arm:aerial",
		},
		{
			name:      "Start_ExtractorRole",
			callStart: true,
			role:      "extractor",
			preCancel: true,
			wantErr:   context.Canceled,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			stub := &registrationAdminStub{
				failures:    tc.adminFailures,
				armFailures: tc.armFailures,
				cancelOn:    tc.cancelOn,
				cancel:      cancel,
			}
			server := httptest.NewServer(stub)
			defer server.Close()

			w := NewWorker(WorkerConfig{
				Stack:               "aerial",
				Role:                tc.role,
				RestateIngressURL:   server.URL,
				RestateAdminURL:     server.URL,
				RestateAdvertiseURL: "http://coven.aerial:9080",
				HTTPClient:          server.Client(),
				ArmRetryInterval:    5 * time.Millisecond,
			})

			if tc.preCancel {
				cancel()
			}

			var err error
			if tc.callStart {
				err = w.Start(ctx)
			} else {
				err = w.armDreamer(ctx)
			}

			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
			} else {
				require.NoError(t, err)
			}

			stub.mu.Lock()
			defer stub.mu.Unlock()
			if tc.wantPaths != nil {
				require.Equal(t, tc.wantPaths, stub.paths)
			}
			if tc.wantArmIdempotency != "" {
				require.NotEmpty(t, stub.armHeaders)
				lastArmHeader := stub.armHeaders[len(stub.armHeaders)-1]
				require.Equal(t, tc.wantArmIdempotency, lastArmHeader.Get("Idempotency-Key"))
			}
		})
	}
}

func TestWorker_ArmRelationships_RetryAndCancel(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stub := &registrationAdminStub{
		armFailures: 1,
		cancelOn:    "never",
		cancel:      cancel,
	}
	srv := httptest.NewServer(stub)
	defer srv.Close()

	w := NewWorker(WorkerConfig{
		Stack:               "aerial",
		RestateIngressURL:   srv.URL,
		RestateAdminURL:     srv.URL,
		RestateAdvertiseURL: "http://coven.aerial:9080",
		HTTPClient:          srv.Client(),
		ArmRetryInterval:    5 * time.Millisecond,
	})
	require.NoError(t, w.armRelationships(ctx))
	stub.mu.Lock()
	defer stub.mu.Unlock()
	require.Equal(t, []string{"/deployments", "/CovenRelationships/aerial/Arm", "/deployments", "/CovenRelationships/aerial/Arm"}, stub.paths)
	require.Len(t, stub.armHeaders, 2)
	require.Equal(t, "coven:relationships:arm:aerial", stub.armHeaders[0].Get("Idempotency-Key"))
	require.Equal(t, "coven:relationships:arm:aerial", stub.armHeaders[1].Get("Idempotency-Key"))
}

type extractWorkerConfig struct {
	nilWorker bool
	closeDB   bool
	sabotage  string
	seedTurns []testTurn
	seedFact  bool
	llmResp   string
}

// extractGuardsCase tests guards and fault injection in CovenThread.Extract.
type extractGuardsCase struct {
	name         string
	key          string
	nilWorker    bool
	closeDB      bool
	sabotage     string
	llmResp      string
	initialState extractAttemptState
	wantErrSub   string
	wantTerminal bool
	wantStepErr  bool
}

func extractGuardsCases() []extractGuardsCase {
	const bad = `not json at all`
	const procOnly = `{"proactive_preferences":[],"procedural_candidates":[{"trigger":"When the espresso machine shows a descale warning","steps":["Run the descale cycle"]}]}`
	return []extractGuardsCase{
		{name: "empty thread id returns nil without running step", key: ""},
		{name: "nil worker returns error inside run step", key: "aerial/th-err", nilWorker: true, wantErrSub: "coven worker is nil", wantTerminal: true, wantStepErr: true},
		{name: "closed database is retryable, not terminal", key: "aerial/th-fail", closeDB: true, wantStepErr: true},
		{name: "missing table SQLSTATE 42P01 is retryable", key: "aerial/th-fail", sabotage: sabotageWatermarks, wantTerminal: false, wantStepErr: true},
		{name: "check violation on procedural insert fails the stage step terminally", key: "aerial/th-apply", sabotage: `ALTER TABLE procedural_candidates ADD CONSTRAINT sabotage CHECK (false) NOT VALID`, llmResp: procOnly, wantErrSub: "failed to insert procedural candidate", wantTerminal: true, wantStepErr: true},
		{name: "check violation on watermark write fails the advance step terminally", key: "aerial/th-apply", sabotage: `ALTER TABLE extraction_watermarks ADD CONSTRAINT sabotage CHECK (false) NOT VALID`, wantErrSub: "failed to update conversation fact watermark", wantTerminal: true, wantStepErr: true},
		{name: "check violation on skip write fails the skip step terminally", key: "aerial/th-apply", sabotage: `ALTER TABLE extraction_watermarks ADD CONSTRAINT sabotage CHECK (false) NOT VALID`, llmResp: bad, initialState: extractAttemptState{Watermark: 0, Attempt: 2}, wantErrSub: "failed to skip rejected extraction batch", wantTerminal: true, wantStepErr: true},
	}
}

// extractBatchCase tests batch extraction, ordinals, and slimmed applyBatch in CovenThread.Extract.
type extractBatchCase struct {
	name          string
	key           string
	req           ExtractJobRequest
	seedTurns     []testTurn
	seedFact      bool
	llmResp       string
	initialState  extractAttemptState
	wantLLMKeys   []string
	wantAgent     string
	wantThread    string
	wantWatermark int64
	wantProcRows  int
}

func extractBatchCases() []extractBatchCase {
	const bad = `not json at all`
	const full = `{"facts":[{"fact_text":"Legacy fact must be ignored by slimmed applyBatch"}],` +
		`"reinforced_ids":[1,1,0,99],"procedural_candidates":[{"trigger":"When the espresso machine shows a descale warning","steps":["Run the descale cycle"]}]}`
	turn := []testTurn{adminTurn("th-apply", 1, "hi", "hello")}
	return []extractBatchCase{
		{name: "valid key extracts successfully", key: "aerial/th-ok", seedTurns: []testTurn{adminTurn("th-ok", 1, "hi", "hello")}, wantLLMKeys: []string{"coven:extract:aerial:th-ok:0"}, wantAgent: "aerial", wantThread: "th-ok", wantWatermark: 1},
		{name: "request agent and thread override key", key: "aerial/th-fallback", req: ExtractJobRequest{Agent: "custom-agent", ThreadID: "th-override"}, seedTurns: []testTurn{{agent: "custom-agent", thread: "th-override", rowID: 1, content: "hi", response: "hello", status: "COMPLETED", admin: true}}, wantLLMKeys: []string{"coven:extract:custom-agent:th-override:0"}, wantAgent: "custom-agent", wantThread: "th-override", wantWatermark: 1},
		{name: "three rejected answers mark the batch failed and advance past it", key: "aerial/th-bad", seedTurns: []testTurn{adminTurn("th-bad", 1, "hi", "hello")}, llmResp: bad, wantLLMKeys: []string{"coven:extract:aerial:th-bad:0", "coven:extract:aerial:th-bad:0:a1", "coven:extract:aerial:th-bad:0:a2"}, wantAgent: "aerial", wantThread: "th-bad", wantWatermark: 1},
		{name: "persisted attempt ordinal resumes at the last attempt", key: "aerial/th-bad", seedTurns: []testTurn{adminTurn("th-bad", 1, "hi", "hello")}, llmResp: bad, initialState: extractAttemptState{Watermark: 0, Attempt: 2}, wantLLMKeys: []string{"coven:extract:aerial:th-bad:0:a2"}, wantAgent: "aerial", wantThread: "th-bad", wantWatermark: 1},
		{name: "valid answer on a retry key applies and clears the ordinal", key: "aerial/th-retry", seedTurns: []testTurn{adminTurn("th-retry", 1, "hi", "hello")}, initialState: extractAttemptState{Watermark: 0, Attempt: 1}, wantLLMKeys: []string{"coven:extract:aerial:th-retry:0:a1"}, wantAgent: "aerial", wantThread: "th-retry", wantWatermark: 1},
		{name: "ordinal for an older batch is ignored", key: "aerial/th-stale", seedTurns: []testTurn{adminTurn("th-stale", 1, "hi", "hello")}, initialState: extractAttemptState{Watermark: 99, Attempt: 2}, wantLLMKeys: []string{"coven:extract:aerial:th-stale:0"}, wantAgent: "aerial", wantThread: "th-stale", wantWatermark: 1},
		{name: "valid answer stages procedural candidate and ignores legacy facts and reinforcements", key: "aerial/th-apply", seedTurns: turn, seedFact: true, llmResp: full, wantLLMKeys: []string{"coven:extract:aerial:th-apply:0"}, wantProcRows: 1, wantAgent: "aerial", wantThread: "th-apply", wantWatermark: 1},
	}
}

// newExtractWorker builds a Worker on a fresh test database whose LLM answers resp and
// records every Idempotency-Key it receives.
func newExtractWorker(t *testing.T, cfg extractWorkerConfig, llmKeys *[]string) (*Worker, *sql.DB) {
	t.Helper()
	if cfg.nilWorker {
		return nil, nil
	}
	db := newTestDB(t)
	seedTurns(t, db, cfg.seedTurns...)
	if cfg.seedFact {
		seedFacts(t, store.NewSQLStore(db), []string{"User prefers oat milk in every latte"}, [][]float32{testEmbeddingAt(0, 1)})
	}
	execSQL(t, db, cfg.sabotage)
	resp := cmp.Or(cfg.llmResp, `{"facts":[]}`)
	worker := NewWorker(WorkerConfig{
		Store:  store.NewSQLStore(db),
		Ollama: &MockOllamaClient{embedding: testEmbeddingAt(5, 1)},
		LLMClient: func(ctx context.Context, prompt string) (string, error) {
			*llmKeys = append(*llmKeys, eriwire.LLMKeyFrom(ctx))
			return resp, nil
		},
	})
	if cfg.closeDB {
		require.NoError(t, db.Close())
	}
	return worker, db
}

func TestCovenThread_Extract_GuardsAndFaults(t *testing.T) {
	t.Parallel()
	for _, tc := range extractGuardsCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var llmKeys []string
			var turns []testTurn
			if tc.key == "aerial/th-apply" {
				turns = []testTurn{adminTurn("th-apply", 1, "hi", "hello")}
			}
			worker, db := newExtractWorker(t, extractWorkerConfig{
				nilWorker: tc.nilWorker,
				closeDB:   tc.closeDB,
				sabotage:  tc.sabotage,
				seedTurns: turns,
				llmResp:   tc.llmResp,
			}, &llmKeys)
			require.True(t, db != nil || tc.nilWorker || tc.key == "")

			h := restatetest.NewObjectHarness(t, tc.key,
				restatetest.WithKeepTerminalOnly(),
				restatetest.WithInitialState(extractAttemptStateKey, tc.initialState),
			)

			err := NewCovenThread(worker).Extract(h.ObjCtx, ExtractJobRequest{})
			if tc.wantErrSub != "" {
				require.ErrorContains(t, err, tc.wantErrSub)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tc.key != "", h.Ran())
			require.False(t, h.HasRetryCap(), "CovenThread.Extract must not cap retry attempts")
			require.Equal(t, tc.wantTerminal, h.IsTerminal(), "terminal classification of the last step error")
			require.Equal(t, tc.wantStepErr, h.RunErr() != nil, "last step error = %v", h.RunErr())
			gotStateVal, ok := h.State(extractAttemptStateKey)
			var gotState extractAttemptState
			if ok && gotStateVal != nil {
				parsedState, castOk := gotStateVal.(extractAttemptState)
				require.True(t, castOk)
				gotState = parsedState
			}
			require.Equal(t, tc.initialState, gotState, "attempt state after the invocation")
		})
	}
}

func TestCovenThread_Extract_BatchAndRetryOrdinals(t *testing.T) {
	t.Parallel()
	for _, tc := range extractBatchCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var llmKeys []string
			worker, db := newExtractWorker(t, extractWorkerConfig{
				seedTurns: tc.seedTurns,
				seedFact:  tc.seedFact,
				llmResp:   tc.llmResp,
			}, &llmKeys)

			h := restatetest.NewObjectHarness(t, tc.key,
				restatetest.WithKeepTerminalOnly(),
				restatetest.WithInitialState(extractAttemptStateKey, tc.initialState),
			)

			err := NewCovenThread(worker).Extract(h.ObjCtx, tc.req)
			require.NoError(t, err)
			require.True(t, h.Ran())
			require.False(t, h.HasRetryCap(), "CovenThread.Extract must not cap retry attempts")
			require.False(t, h.IsTerminal())
			require.Nil(t, h.RunErr())
			require.Equal(t, tc.wantLLMKeys, llmKeys)
			gotStateVal, ok := h.State(extractAttemptStateKey)
			var gotState extractAttemptState
			if ok && gotStateVal != nil {
				parsedState, castOk := gotStateVal.(extractAttemptState)
				require.True(t, castOk)
				gotState = parsedState
			}
			require.Equal(t, extractAttemptState{}, gotState, "attempt state after the invocation")
			if tc.wantWatermark > 0 {
				require.Equal(t, tc.wantWatermark, readExtractWatermark(t, db, tc.wantAgent, tc.wantThread))
			}
			if tc.wantProcRows > 0 {
				require.Equal(t, []string{"User prefers oat milk in every latte:1"}, factRows(t, db))
				require.Equal(t, []string{strconv.Itoa(tc.wantProcRows)}, queryStrings(t, db, `SELECT count(*)::text FROM procedural_candidates`))
			}
		})
	}
}

func TestClassifyExtractError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		err          error
		wantNil      bool
		wantTerminal bool
		wantCode     restate.Code
	}{
		{name: "NilStaysNil", wantNil: true},
		{name: "RateLimit429IsTerminal", err: fmt.Errorf("quota: %w", eriwire.ErrRateLimited), wantTerminal: true, wantCode: http.StatusTooManyRequests},
		{name: "TerminalPassesThrough", err: restate.ToTerminalError(errors.New("bad"), restate.WithErrorCode(412)), wantTerminal: true, wantCode: 412},
		{name: "MissingFactIs404", err: fmt.Errorf("reinforce: %w", store.ErrFactNotFound), wantTerminal: true, wantCode: 404},
		{name: "UniqueViolationIs400", err: &pgconn.PgError{Code: "23505"}, wantTerminal: true, wantCode: 400},
		{name: "UndefinedTableRetries", err: fmt.Errorf("query: %w", &pgconn.PgError{Code: "42P01"})},
		{name: "UndefinedColumnRetries", err: fmt.Errorf("query: %w", &pgconn.PgError{Code: "42703"})},
		{name: "SyntaxErrorIs400", err: fmt.Errorf("query: %w", &pgconn.PgError{Code: "42601"}), wantTerminal: true, wantCode: 400},
		{name: "SerializationFailureRetries", err: &pgconn.PgError{Code: "40001"}},
		{name: "DeadlockRetries", err: &pgconn.PgError{Code: "40P01"}},
		{name: "ConnectionFailureRetries", err: &pgconn.PgError{Code: "08006"}},
		{name: "ContextTimeoutRetries", err: context.DeadlineExceeded},
		{name: "GitHub404IsTerminal", err: fmt.Errorf("publish: %w", &gitHubStatusError{StatusCode: http.StatusNotFound, Message: "github returned 404"}), wantTerminal: true, wantCode: http.StatusNotFound},
		{name: "GitHub400IsTerminal", err: fmt.Errorf("publish: %w", &gitHubStatusError{StatusCode: http.StatusBadRequest, Message: "github returned 400"}), wantTerminal: true, wantCode: http.StatusBadRequest},
		{name: "GitHub401Retries", err: fmt.Errorf("publish: %w", &gitHubStatusError{StatusCode: http.StatusUnauthorized, Message: "github returned 401"})},
		{name: "GitHub403Retries", err: fmt.Errorf("publish: %w", &gitHubStatusError{StatusCode: http.StatusForbidden, Message: "github returned 403"})},
		{name: "GitHub429Retries", err: fmt.Errorf("publish: %w", &gitHubStatusError{StatusCode: http.StatusTooManyRequests, Message: "github returned 429"})},
		{name: "GitHub500Retries", err: fmt.Errorf("publish: %w", &gitHubStatusError{StatusCode: http.StatusInternalServerError, Message: "github returned 500"})},
		{name: "GitHub502Retries", err: fmt.Errorf("publish: %w", &gitHubStatusError{StatusCode: http.StatusBadGateway, Message: "github returned 502"})},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := classifyExtractError(tc.err)
			if tc.wantNil {
				require.NoError(t, got)
				return
			}
			require.EqualError(t, got, tc.err.Error())
			require.Equal(t, tc.wantTerminal, restate.IsTerminalError(got))
			if tc.wantTerminal {
				require.Equal(t, tc.wantCode, restate.AsTerminalError(got).Code())
			}
		})
	}
}

func TestWorkerNilReceiversAndShortPgCode(t *testing.T) {
	t.Parallel()

	var nilWorker *Worker
	assert.Equal(t, config.DefaultStack, nilWorker.Stack())
	assert.Empty(t, nilWorker.Role())
	assert.Empty(t, nilWorker.RestateIngressURL())
	assert.NotNil(t, nilWorker.HTTPClient())
	assert.False(t, nilWorker.reloadEmailConfig().Enabled)
	assert.False(t, nilWorker.reloadCalendarConfig().Enabled)
	assert.False(t, nilWorker.reloadHindsightConfig().Enabled)
	assert.NotNil(t, nilWorker.getHindsightClient(config.HindsightConfig{URL: "http://example.invalid"}))
	assert.False(t, isTerminalPgCode("2"))
}

func TestWorkerCallExtractStep(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		nilLLM       bool
		resp         string
		llmErr       error
		turns        int
		want         extractAnswer
		wantErr      bool
		wantTerminal bool
	}{
		{name: "NilLLMClientIsTerminal", nilLLM: true, turns: 1, wantErr: true, wantTerminal: true},
		{name: "TransportErrorRetries", llmErr: errors.New("connection reset"), turns: 2, wantErr: true},
		{name: "TimeoutOnMultiTurnBatchAsksToHalve", llmErr: context.DeadlineExceeded, turns: 2, want: extractAnswer{TimedOut: true}},
		{name: "TimeoutOnSingleTurnRetries", llmErr: context.DeadlineExceeded, turns: 1, wantErr: true},
		{name: "RateLimit429Defers", llmErr: eriwire.ErrRateLimited, turns: 1, want: extractAnswer{RateLimited: true}},
		{name: "InvalidAnswerIsRejected", resp: "nope", turns: 1, want: extractAnswer{Rejected: "no json object found in raw output"}},
		{name: "ValidAnswerParses", resp: `{"facts":[{"fact_text":"User likes tea"}]}`, turns: 1, want: extractAnswer{Payload: ExtractedFactsPayload{Facts: []ExtractedFactItem{{FactText: "User likes tea"}}}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := WorkerConfig{LLMClient: func(context.Context, string) (string, error) { return tc.resp, tc.llmErr }}
			if tc.nilLLM {
				cfg.LLMClient = nil
			}
			got, err := NewWorker(cfg).callExtractStep(context.Background(), "coven:extract:aerial:th:0", "aerial", extractBatch{Ready: true, Prompt: "p", Turns: tc.turns})
			require.Equal(t, tc.wantErr, err != nil, "err = %v", err)
			require.Equal(t, tc.wantTerminal, restate.IsTerminalError(err))
			require.Equal(t, tc.want, got)
		})
	}
}

func TestCovenThread_Extract_RetryPromptRecovery(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	seedTurns(t, db, adminTurn("th-prose-retry", 1, "hi", "hello"))

	var (
		llmKeys []string
		prompts []string
	)
	worker := NewWorker(WorkerConfig{
		Store:  store.NewSQLStore(db),
		Ollama: &MockOllamaClient{embedding: testEmbeddingAt(5, 1)},
		LLMClient: func(ctx context.Context, prompt string) (string, error) {
			llmKeys = append(llmKeys, eriwire.LLMKeyFrom(ctx))
			prompts = append(prompts, prompt)
			if len(prompts) == 1 {
				return "maybe no durable facts here for {model}", nil
			}
			return `{"facts":[]}`, nil
		},
	})

	h := restatetest.NewObjectHarness(t, "aerial/th-prose-retry", restatetest.WithKeepTerminalOnly())
	require.NoError(t, NewCovenThread(worker).Extract(h.ObjCtx, ExtractJobRequest{}))

	require.Equal(t, []string{"coven:extract:aerial:th-prose-retry:0", "coven:extract:aerial:th-prose-retry:0:a1"}, llmKeys)
	require.Len(t, prompts, 2)
	assert.NotContains(t, prompts[0], "Your previous response could not be parsed as valid JSON")
	assert.Contains(t, prompts[1], "Your previous response could not be parsed as valid JSON")
	require.Equal(t, int64(1), readExtractWatermark(t, db, "aerial", "th-prose-retry"))
	gotStateVal, ok := h.State(extractAttemptStateKey)
	if ok && gotStateVal != nil {
		assert.Equal(t, extractAttemptState{}, gotStateVal)
	}
}

func TestTruncateLogPreview(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		raw      string
		maxRunes int
		want     string
	}{
		{name: "short text collapses whitespace", raw: "  hello\n\tworld  ", maxRunes: 160, want: "hello world"},
		{name: "exact bound not truncated", raw: "abcde", maxRunes: 5, want: "abcde"},
		{name: "long ascii truncated to bound", raw: strings.Repeat("a", 200), maxRunes: 160, want: strings.Repeat("a", 157) + "..."},
		{name: "multibyte runes truncated safely", raw: strings.Repeat("é", 10), maxRunes: 7, want: strings.Repeat("é", 4) + "..."},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := truncateLogPreview(tc.raw, tc.maxRunes)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestCovenThread_Extract_RateLimitDefers(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	seedTurns(t, db, adminTurn("th-rl", 1, "hi", "hello"))
	var llmKeys []string
	var failRL atomic.Bool
	failRL.Store(true)
	worker := NewWorker(WorkerConfig{
		Store:          store.NewSQLStore(db),
		Ollama:         &MockOllamaClient{embedding: testEmbeddingAt(5, 1)},
		RateLimitDelay: 5 * time.Minute,
		LLMClient: func(ctx context.Context, prompt string) (string, error) {
			llmKeys = append(llmKeys, eriwire.LLMKeyFrom(ctx))
			if failRL.Load() {
				return "", fmt.Errorf("quota: %w", eriwire.ErrRateLimited)
			}
			return `{"facts":[]}`, nil
		},
	})
	h1 := restatetest.NewObjectHarness(t, "aerial/th-rl", restatetest.WithKeepTerminalOnly())
	require.NoError(t, NewCovenThread(worker).Extract(h1.ObjCtx, ExtractJobRequest{}))
	require.Equal(t, []string{"coven:extract:aerial:th-rl:0"}, llmKeys)
	pendingState := extractAttemptState{Watermark: 0, Attempt: 0, RateLimitAttempt: 1, RateLimitPending: true}
	gotStateVal, ok := h1.State(extractAttemptStateKey)
	require.True(t, ok)
	require.Equal(t, pendingState, gotStateVal)
	sends1 := h1.Sends()
	require.Len(t, sends1, 1)
	require.Equal(t, "CovenThread", sends1[0].Service)
	require.Equal(t, "Extract", sends1[0].Method)
	require.True(t, sends1[0].Delayed)
	require.Equal(t, int64(0), readExtractWatermark(t, db, "aerial", "th-rl"))

	// A second non-retry Extract while RateLimitPending is true must not call the LLM or stack another delayed send.
	h2 := restatetest.NewObjectHarness(t, "aerial/th-rl",
		restatetest.WithKeepTerminalOnly(),
		restatetest.WithInitialState(extractAttemptStateKey, pendingState),
	)
	require.NoError(t, NewCovenThread(worker).Extract(h2.ObjCtx, ExtractJobRequest{}))
	require.Len(t, llmKeys, 1)
	require.Empty(t, h2.Sends())

	// The delayed retry clears RateLimitPending, advances to :a1, and finishes once quota recovers.
	failRL.Store(false)
	h3 := restatetest.NewObjectHarness(t, "aerial/th-rl",
		restatetest.WithKeepTerminalOnly(),
		restatetest.WithInitialState(extractAttemptStateKey, pendingState),
	)
	require.NoError(t, NewCovenThread(worker).Extract(h3.ObjCtx, ExtractJobRequest{IsRateLimitRetry: true}))
	require.Equal(t, []string{"coven:extract:aerial:th-rl:0", "coven:extract:aerial:th-rl:0:a1"}, llmKeys)
	require.Equal(t, int64(1), readExtractWatermark(t, db, "aerial", "th-rl"))
}

func TestCovenDreamer_Dream_RateLimitAdvancesKeys(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	sqlStore := store.NewSQLStore(db)
	emb := testEmbeddingAt(1, 1)
	_, err := sqlStore.InsertFact(t.Context(), "User drinks green tea daily", emb, "aerial")
	require.NoError(t, err)
	_, err = sqlStore.InsertFact(t.Context(), "User prefers green tea every morning", emb, "aerial")
	require.NoError(t, err)
	_, err = sqlStore.InsertProceduralCandidate(t.Context(), store.ProceduralCandidate{
		ThreadID:  "th-d1",
		Domain:    "discord",
		Trigger:   "when summarizing weekly notes",
		Steps:     []string{"collect notes", "group by topic", "summarize concisely"},
		Embedding: emb,
		Status:    "pending",
		Agent:     "aerial",
	})
	require.NoError(t, err)
	_, err = sqlStore.InsertProceduralCandidate(t.Context(), store.ProceduralCandidate{
		ThreadID:  "th-d2",
		Domain:    "discord",
		Trigger:   "when writing weekly note summaries",
		Steps:     []string{"gather notes", "group themes", "write concise summary"},
		Embedding: emb,
		Status:    "pending",
		Agent:     "aerial",
	})
	require.NoError(t, err)

	var llmKeys []string
	var failRL atomic.Bool
	failRL.Store(true)
	worker := NewWorker(WorkerConfig{
		Store:           sqlStore,
		Ollama:          &MockOllamaClient{embedding: emb},
		Publisher:       &mockSkillPublisher{prNum: 101},
		CustomSkillsDir: t.TempDir(),
		LLMClient: func(ctx context.Context, _ string) (string, error) {
			key := eriwire.LLMKeyFrom(ctx)
			llmKeys = append(llmKeys, key)
			if failRL.Load() {
				return "", fmt.Errorf("quota: %w", eriwire.ErrRateLimited)
			}
			if strings.HasPrefix(key, "coven:skill:") {
				return `{"action":"NOOP"}`, nil
			}
			return `{"facts":[]}`, nil
		},
	})
	dreamer := NewCovenDreamer(worker)

	// Cycle 1: 429 on skills phase advances SkillsRLAttempt without failing Dream.
	h1 := restatetest.NewObjectHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	require.NoError(t, dreamer.Dream(h1.ObjCtx, DreamRequest{Version: currentDreamVersion}))
	require.Len(t, llmKeys, 1)
	require.True(t, strings.HasPrefix(llmKeys[0], "coven:skill:all:"))
	require.False(t, strings.HasSuffix(llmKeys[0], ":a2"))

	wantState := dreamAttemptState{SkillsRLAttempt: 1}
	gotStateVal, ok := h1.State(dreamAttemptStateKey)
	require.True(t, ok)
	require.Equal(t, wantState, gotStateVal)

	// Cycle 2 (20h later): skills phase uses :a2 key so Restate's 24h cache never replays the 429.
	failRL.Store(false)
	h2 := restatetest.NewObjectHarness(t, "aerial",
		restatetest.WithKeepTerminalOnly(),
		restatetest.WithInitialState(dreamAttemptStateKey, wantState),
	)
	require.NoError(t, dreamer.Dream(h2.ObjCtx, DreamRequest{Version: currentDreamVersion}))
	require.Len(t, llmKeys, 2)
	require.Equal(t, llmKeys[0]+":a2", llmKeys[1])
}

func TestCovenDreamer_Dream_V5SkipsConsolidateFactsAndStampsWatermark(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	sqlStore := store.NewSQLStore(newTestDB(t))

	dreamer := NewCovenDreamer(NewWorker(WorkerConfig{
		Store:  sqlStore,
		Ollama: &MockOllamaClient{embedding: testEmbeddingAt(1, 1)},
		LLMClient: func(_ context.Context, _ string) (string, error) {
			return `{"facts":[]}`, nil
		},
	}))

	// In-flight v4 replay runs the consolidate-facts no-op step and does NOT stamp DreamingWatermarkThreadID.
	hV4 := restatetest.NewObjectHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	require.NoError(t, dreamer.Dream(hV4.ObjCtx, DreamRequest{Version: 4}))
	assert.Contains(t, hV4.RunNames(), "consolidate-facts")
	assert.NotContains(t, hV4.RunNames(), "stamp-dream-watermark")
	_, lastRunV4, err := sqlStore.GetConversationFactWatermark(ctx, DreamingWatermarkThreadID)
	require.NoError(t, err)
	assert.Nil(t, lastRunV4)

	// v5 skips consolidate-facts and explicitly stamps DreamingWatermarkThreadID so Arm never freezes lastRunAt.
	hV5 := restatetest.NewObjectHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	require.NoError(t, dreamer.Dream(hV5.ObjCtx, DreamRequest{Version: currentDreamVersion}))
	assert.NotContains(t, hV5.RunNames(), "consolidate-facts")
	assert.Contains(t, hV5.RunNames(), "stamp-dream-watermark")
	_, lastRunV5, err := sqlStore.GetConversationFactWatermark(ctx, DreamingWatermarkThreadID)
	require.NoError(t, err)
	require.NotNil(t, lastRunV5)
	assert.False(t, lastRunV5.IsZero())

	// In-flight v0-v4 ingestion replay emits no-op plan-<source>-fact steps with zero fact writes.
	hReplay := restatetest.NewObjectHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	dreamer.replayLegacyFactPlanSteps(hReplay.ObjCtx, "email", []ExtractedFactItem{{FactText: "Legacy email fact"}})
	dreamer.replayLegacyFactPlanSteps(hReplay.ObjCtx, "calendar", []ExtractedFactItem{{FactText: "Legacy calendar fact"}})
	assert.Equal(t, []string{"plan-email-fact", "plan-calendar-fact"}, hReplay.RunNames())
	assert.Empty(t, factRows(t, sqlStore.DB()))
}

func TestCovenDreamer_Dream_V3ConsolidatesEntityEdges(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	sqlStore := store.NewSQLStore(newTestDB(t))

	require.NoError(t, sqlStore.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{
			{CanonicalName: "Alice", Kind: "person"},
			{CanonicalName: "Bob", Kind: "person"},
		},
		Edges: []store.EntityEdgeUpsertInput{
			{SourceName: "Alice", TargetName: "Bob", Relation: "friend", Notes: "lounge"},
			{SourceName: "Alice", TargetName: "Bob", Relation: "close_friend", Notes: "peer"},
		},
	}))

	// No LLMClient configured: deterministic edge consolidation requires only store + ollama.
	worker := NewWorker(WorkerConfig{
		Store: sqlStore,
		Ollama: &mockEdgeOllama{
			vectors: map[string][]float32{
				"friend":       vecAtAngle(0),
				"close friend": vecAtAngle(5),
			},
		},
	})
	dreamer := NewCovenDreamer(worker)

	// Version 2 replay must NOT run consolidate-entity-edges.
	hV2 := restatetest.NewObjectHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	require.NoError(t, dreamer.Dream(hV2.ObjCtx, DreamRequest{Version: 2}))
	snapV2, err := sqlStore.GetEntityGraphSnapshot(ctx)
	require.NoError(t, err)
	assert.Len(t, snapV2.Edges, 2)

	// Version 3 runs consolidate-entity-edges and merges the two synonymous edges.
	hV3 := restatetest.NewObjectHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	require.NoError(t, dreamer.Dream(hV3.ObjCtx, DreamRequest{Version: currentDreamVersion}))
	snapV3, err := sqlStore.GetEntityGraphSnapshot(ctx)
	require.NoError(t, err)
	require.Len(t, snapV3.Edges, 1)
	assert.Equal(t, "friend", snapV3.Edges[0].Relation)
	assert.Equal(t, "lounge; peer", snapV3.Edges[0].Notes)
}

func TestCovenDreamer_Dream_V3HybridEdgeConsolidationWithLLM(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	sqlStore := store.NewSQLStore(newTestDB(t))

	require.NoError(t, sqlStore.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{
			{CanonicalName: "Alice", Kind: "person"},
			{CanonicalName: "Bob", Kind: "person"},
		},
		Edges: []store.EntityEdgeUpsertInput{
			{SourceName: "Alice", TargetName: "Bob", Relation: "peer", Notes: "lounge"},
			{SourceName: "Alice", TargetName: "Bob", Relation: "colleague", Notes: "work"},
			{SourceName: "Alice", TargetName: "Bob", Relation: "bogus_rel", Notes: "noise"},
		},
	}))

	snapBefore, err := sqlStore.GetEntityGraphSnapshot(ctx)
	require.NoError(t, err)
	require.Len(t, snapBefore.Edges, 3)

	var bogusID int64
	for _, e := range snapBefore.Edges {
		if e.Relation == "bogus_rel" {
			bogusID = e.ID
		}
	}
	require.Positive(t, bogusID)

	var edgeLLMKey string
	worker := NewWorker(WorkerConfig{
		Store: sqlStore,
		Ollama: &mockEdgeOllama{
			vectors: map[string][]float32{
				"peer":      vecAtAngle(0),
				"colleague": vecAtAngle(90),
				"bogus rel": vecAtAngle(180),
			},
		},
		LLMClient: func(ctx context.Context, _ string) (string, error) {
			key := eriwire.LLMKeyFrom(ctx)
			if strings.HasPrefix(key, "coven:entity-edges:") {
				edgeLLMKey = key
				return fmt.Sprintf(`{"merges":[],"deletes":[{"edge_id":%d,"reason":"bogus"}]}`, bogusID), nil
			}
			return `{}`, nil
		},
	})
	dreamer := NewCovenDreamer(worker)

	h := restatetest.NewObjectHarness(t, "aerial",
		restatetest.WithKeepTerminalOnly(),
		restatetest.WithInitialState(dreamAttemptStateKey, dreamAttemptState{EntitiesRLAttempt: 1}),
	)
	require.NoError(t, dreamer.Dream(h.ObjCtx, DreamRequest{Version: currentDreamVersion}))
	assert.True(t, strings.HasPrefix(edgeLLMKey, "coven:entity-edges:"))
	assert.True(t, strings.HasSuffix(edgeLLMKey, ":a2"))

	snapAfter, err := sqlStore.GetEntityGraphSnapshot(ctx)
	require.NoError(t, err)
	assert.Len(t, snapAfter.Edges, 2)
}

func TestCovenDreamer_Dream_V4ConsolidatesEntityFactsAndRateLimit(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	sqlStore := store.NewSQLStore(newTestDB(t))

	require.NoError(t, sqlStore.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{
			{CanonicalName: "Jordan", Kind: "person"},
		},
		Facts: []store.EntityFactUpsertInput{
			{EntityName: "Jordan", FactText: "Jordan prefers green tea."},
			{EntityName: "Jordan", FactText: "Jordan likes green tea every day."},
		},
	}))

	ollama := &mockEdgeOllama{
		vectors: map[string][]float32{
			"Jordan prefers green tea.":          vec384AtAngle(0),
			"Jordan likes green tea every day.":  vec384AtAngle(4),
			"Jordan drinks green tea every day.": vec384AtAngle(2),
		},
	}

	var (
		failRL          atomic.Bool
		entityFactKeys  []string
		entityFactCalls atomic.Int32
	)
	worker := NewWorker(WorkerConfig{
		Store:  sqlStore,
		Ollama: ollama,
		LLMClient: func(callCtx context.Context, prompt string) (string, error) {
			key := eriwire.LLMKeyFrom(callCtx)
			if strings.HasPrefix(key, "coven:entity-facts:") {
				entityFactCalls.Add(1)
				entityFactKeys = append(entityFactKeys, key)
				if failRL.Load() {
					return "", fmt.Errorf("quota: %w", eriwire.ErrRateLimited)
				}
				cids := extractCliqueIDsFromPrompt(prompt)
				require.NotEmpty(t, cids)
				return marshalBatchMerges(t, []entityFactBatchMergeResult{
					{CliqueID: cids[0], FactText: "Jordan drinks green tea every day."},
				}), nil
			}
			return `{}`, nil
		},
	})
	dreamer := NewCovenDreamer(worker)

	// Version 3 replay must NOT run consolidate-entity-facts.
	hV3 := restatetest.NewObjectHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	require.NoError(t, dreamer.Dream(hV3.ObjCtx, DreamRequest{Version: 3}))
	assert.Zero(t, entityFactCalls.Load())
	unembeddedV3, err := sqlStore.ListUnembeddedEntityFacts(ctx, 10)
	require.NoError(t, err)
	assert.Len(t, unembeddedV3, 2)

	// Version 4 hitting 429 bumps EntityFactsRLAttempt without failing Dream.
	failRL.Store(true)
	hRL := restatetest.NewObjectHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	require.NoError(t, dreamer.Dream(hRL.ObjCtx, DreamRequest{Version: currentDreamVersion}))
	require.Len(t, entityFactKeys, 1)
	assert.True(t, strings.HasPrefix(entityFactKeys[0], "coven:entity-facts:"))
	assert.False(t, strings.HasSuffix(entityFactKeys[0], ":a2"))
	rawState, ok := hRL.State(dreamAttemptStateKey)
	require.True(t, ok)
	gotState, ok := rawState.(dreamAttemptState)
	require.True(t, ok)
	assert.Equal(t, 1, gotState.EntityFactsRLAttempt)

	// Next Version 4 run uses :a2 key and merges the duplicate entity facts.
	failRL.Store(false)
	hV4 := restatetest.NewObjectHarness(t, "aerial",
		restatetest.WithKeepTerminalOnly(),
		restatetest.WithInitialState(dreamAttemptStateKey, gotState),
	)
	require.NoError(t, dreamer.Dream(hV4.ObjCtx, DreamRequest{Version: currentDreamVersion}))
	require.Len(t, entityFactKeys, 2)
	assert.Equal(t, entityFactKeys[0]+":a2", entityFactKeys[1])

	embeddedAfter, err := sqlStore.ListEntityFactsWithEmbeddings(ctx)
	require.NoError(t, err)
	require.Len(t, embeddedAfter, 1)
	assert.Equal(t, "Jordan drinks green tea every day.", embeddedAfter[0].Fact.FactText)

	// Missing LLMClient skips consolidate-entity-facts cleanly.
	hNilLLM := restatetest.NewObjectHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	require.NoError(t, NewCovenDreamer(NewWorker(WorkerConfig{Store: sqlStore, Ollama: ollama})).Dream(hNilLLM.ObjCtx, DreamRequest{Version: currentDreamVersion}))
}

func TestConsolidateProceduralSkills_PublishesPriorBatchesOnRateLimit(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	sqlStore := store.NewSQLStore(db)
	emb1 := testEmbeddingAt(1, 1)
	emb2 := testEmbeddingAt(5, 1)
	for _, cand := range []store.ProceduralCandidate{
		{ThreadID: "th-s1", Domain: "discord", Trigger: "summarize weekly notes", Steps: []string{"collect", "group", "summarize"}, Embedding: emb1, Status: "pending", Agent: "aerial"},
		{ThreadID: "th-s2", Domain: "discord", Trigger: "summarize weekly notes cleanly", Steps: []string{"gather", "cluster", "summarize"}, Embedding: emb1, Status: "pending", Agent: "aerial"},
		{ThreadID: "th-s3", Domain: "discord", Trigger: "triage cluster alerts", Steps: []string{"inspect", "check", "report"}, Embedding: emb2, Status: "pending", Agent: "aerial"},
		{ThreadID: "th-s4", Domain: "discord", Trigger: "triage cluster alerts fast", Steps: []string{"read", "verify", "report"}, Embedding: emb2, Status: "pending", Agent: "aerial"},
	} {
		_, err := sqlStore.InsertProceduralCandidate(t.Context(), cand)
		require.NoError(t, err)
	}

	var calls int
	pub := &mockSkillPublisher{prNum: 101}
	llm := func(_ context.Context, _ string) (string, error) {
		calls++
		if calls == 1 {
			return `{"action":"CREATE","domain":"discord","name":"alpha-notes","commit_summary":"create alpha-notes","markdown":"---\nname: alpha-notes\ndescription: Summarize weekly notes concisely.\n---\n\n# Alpha Notes\n\n## Steps\n- Collect notes\n- Group by topic\n- Summarize concisely\n"}`, nil
		}
		return "", fmt.Errorf("quota: %w", eriwire.ErrRateLimited)
	}

	prNum, err := ConsolidateProceduralSkills(t.Context(), sqlStore, &MockOllamaClient{embedding: emb1}, llm, pub, t.TempDir())
	require.ErrorIs(t, err, eriwire.ErrRateLimited)
	require.Equal(t, 101, prNum)
	require.Len(t, pub.changes, 1)
	require.Equal(t, "alpha-notes", pub.changes[0].SkillName)

	remaining, err := sqlStore.GetPendingProceduralCandidates(t.Context())
	require.NoError(t, err)
	require.Len(t, remaining, 2)
}

type stubDreamCalendarClient struct {
	events []CalendarEvent
	err    error
	calls  atomic.Int32
	closed atomic.Bool
}

func (s *stubDreamCalendarClient) ListEvents(_ context.Context, _, _ string, singleEvents bool, _, _ string, _ int, _ string) ([]CalendarEvent, string, string, error) {
	s.calls.Add(1)
	if s.err != nil {
		return nil, "", "", s.err
	}
	if singleEvents {
		return nil, "", "", nil
	}
	return s.events, "", "", nil
}

func (s *stubDreamCalendarClient) Close() error {
	s.closed.Store(true)
	return nil
}

func TestCovenDreamer_CalendarIngestion_ToggleHotReloadAndRateLimit(t *testing.T) {
	t.Parallel()

	db := newTestDB(t)
	sqlStore := store.NewSQLStore(db)
	emb := testEmbedding(1.0)

	cfgDir := t.TempDir()
	cfgPath := filepath.Join(cfgDir, "coven.yaml")
	require.NoError(t, os.WriteFile(cfgPath, []byte(`
calendar_ingestion:
  enabled: true
  user_email: "user@example.com"
  calendar_ids: ["primary"]
  lookback_days: 14
  lookahead_days: 14
  max_attendees: 6
`), 0o600))

	calClient := &stubDreamCalendarClient{
		events: []CalendarEvent{
			{
				ID:         "ev-standup",
				CalendarID: "primary",
				Summary:    "Weekly Team Standup",
				Recurrence: "RRULE:FREQ=WEEKLY;BYDAY=MO",
				Status:     "confirmed",
				EventType:  "default",
				Attendees: []CalendarAttendee{
					{Email: "user@example.com", Status: "accepted", Organizer: true},
					{Email: "alex.peer@example.com", Status: "accepted"},
				},
			},
		},
	}

	var rateLimit atomic.Bool
	worker := NewWorker(WorkerConfig{
		Store:          sqlStore,
		Ollama:         &MockOllamaClient{embedding: emb},
		CalendarClient: calClient,
		CalendarIngestion: config.CalendarIngestionConfig{
			Enabled: false,
		},
		ConfigPath: cfgPath,
		LLMClient: func(_ context.Context, prompt string) (string, error) {
			if strings.Contains(prompt, "[BEGIN UNTRUSTED CALENDAR CONTENT]") {
				if rateLimit.Load() {
					return "", fmt.Errorf("quota: %w", eriwire.ErrRateLimited)
				}
				return `{"facts":[{"fact_text":"Weekly team standup occurs every Monday with Alex Peer."}],"entity_updates":[{"canonical_name":"Alex Peer","kind":"person","summary":"Weekly standup collaborator"}]}`, nil
			}
			return `{"facts":[]}`, nil
		},
	})
	dreamer := NewCovenDreamer(worker)

	// 1. IngestCalendar: false skips calendar ingestion completely.
	hDisabled := restatetest.NewObjectHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	require.NoError(t, dreamer.Dream(hDisabled.ObjCtx, DreamRequest{IngestCalendar: false}))
	assert.Equal(t, int32(0), calClient.calls.Load())

	// 2. IngestCalendar: true with 429 increments CalendarRLAttempt and leaves event unseen.
	rateLimit.Store(true)
	hRL := restatetest.NewObjectHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	require.NoError(t, dreamer.Dream(hRL.ObjCtx, DreamRequest{IngestCalendar: true}))
	assert.Greater(t, calClient.calls.Load(), int32(0))
	rawAttempt, ok := hRL.State(dreamAttemptStateKey)
	require.True(t, ok)
	attemptState, ok := rawAttempt.(dreamAttemptState)
	require.True(t, ok)
	assert.Equal(t, 1, attemptState.CalendarRLAttempt)

	// 3. IngestCalendar: true succeeds, prunes >30d watermark, and records ev-standup.
	rateLimit.Store(false)
	oldSeen := map[string]int64{
		"ev-expired": time.Now().Add(-35 * 24 * time.Hour).Unix(),
	}
	hOK := restatetest.NewObjectHarness(t, "aerial",
		restatetest.WithKeepTerminalOnly(),
		restatetest.WithInitialState(calendarIngestedEventsStateKey, oldSeen),
	)
	require.NoError(t, dreamer.Dream(hOK.ObjCtx, DreamRequest{IngestCalendar: true}))
	rawSeen, ok := hOK.State(calendarIngestedEventsStateKey)
	require.True(t, ok)
	seenMap, ok := rawSeen.(map[string]int64)
	require.True(t, ok)
	assert.NotContains(t, seenMap, "ev-expired")
	assert.Contains(t, seenMap, "ev-standup")

	// 4. Worker.Close closes calendarClient.
	require.NoError(t, worker.Close())
	assert.True(t, calClient.closed.Load())

	// 5. Invalid YAML and missing user_email keep LKGC.
	require.NoError(t, os.WriteFile(cfgPath, []byte("calendar_ingestion: [broken"), 0o600))
	assert.Equal(t, "user@example.com", worker.reloadCalendarConfig().UserEmail)
	require.NoError(t, os.WriteFile(cfgPath, []byte("calendar_ingestion:\n  enabled: true\n"), 0o600))
	assert.Equal(t, "user@example.com", worker.reloadCalendarConfig().UserEmail)
}
