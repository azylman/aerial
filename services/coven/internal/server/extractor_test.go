package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/restatetest"
	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
)

func testHTTPBrainLLMClientCase(ctx context.Context, t *testing.T, tc brainLLMClientCase) {
	t.Helper()
	var srv *httptest.Server
	var gotTraceparent string
	if tc.statusCode != 0 {
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotTraceparent = r.Header.Get("Traceparent")
			if r.Header.Get("Content-Type") != "application/json" {
				http.Error(w, "bad content type", http.StatusBadRequest)
				return
			}
			var req eriwire.InternalLLMRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if req.Effort != "" {
				http.Error(w, "unexpected effort in coven request body", http.StatusBadRequest)
				return
			}
			w.WriteHeader(tc.statusCode)
			_, _ = w.Write([]byte(tc.body))
		}))
		defer srv.Close()
	}

	targetURL := tc.rawURL
	if srv != nil {
		targetURL = srv.URL
	}
	callCtx := ctx
	const parentTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	if tc.parent {
		traceID, err := trace.TraceIDFromHex(parentTraceID)
		require.NoError(t, err, "TraceIDFromHex")
		spanID, err := trace.SpanIDFromHex("00f067aa0ba902b7")
		require.NoError(t, err, "SpanIDFromHex")
		callCtx = trace.ContextWithSpanContext(ctx, trace.NewSpanContext(trace.SpanContextConfig{
			TraceID: traceID, SpanID: spanID, TraceFlags: trace.FlagsSampled,
		}))
	}
	fn := HTTPBrainLLMClient(targetURL, nil)
	resp, err := fn(callCtx, tc.prompt)
	if tc.parent {
		assert.True(t, strings.HasPrefix(gotTraceparent, "00-"+parentTraceID+"-"), "traceparent = %q, want trace ID %s", gotTraceparent, parentTraceID)
	}
	if tc.wantErr {
		require.Error(t, err, "HTTPBrainLLMClient()")
	} else {
		require.NoError(t, err, "HTTPBrainLLMClient()")
	}
	if tc.wantErr && tc.errSubstr != "" {
		assert.ErrorContains(t, err, tc.errSubstr)
	}
	if !tc.wantErr {
		assert.Equal(t, tc.wantResp, resp, "resp")
	}
}

type brainLLMClientCase struct {
	name       string
	statusCode int
	body       string
	prompt     string
	rawURL     string
	parent     bool
	wantErr    bool
	errSubstr  string
	wantResp   string
}

func TestHTTPBrainLLMClient(t *testing.T) {
	ctx := context.Background()

	tests := []brainLLMClientCase{
		{
			name:       "TraceparentPropagatedFromParentSpan",
			statusCode: http.StatusOK,
			body:       `{"response":"ok"}`,
			prompt:     "hello",
			parent:     true,
			wantResp:   "ok",
		},
		{
			name:       "Success200",
			statusCode: http.StatusOK,
			body:       `{"response":"extracted fact output"}`,
			prompt:     "hello",
			wantResp:   "extracted fact output",
		},
		{
			name:       "Non200Status",
			statusCode: http.StatusBadRequest,
			body:       `error prompt too long`,
			prompt:     "hello",
			wantErr:    true,
		},
		{
			name:       "InvalidJSONResponse",
			statusCode: http.StatusOK,
			body:       `not-json`,
			prompt:     "hello",
			wantErr:    true,
		},
		{
			name:       "UnconfiguredURLError",
			statusCode: 0,
			rawURL:     "",
			prompt:     "hello",
			wantErr:    true,
			errSubstr:  "is not configured",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			testHTTPBrainLLMClientCase(ctx, t, tc)
		})
	}
}

// extractLLM returns an LLM boundary fake that answers every prompt with resp.
func extractLLM(resp string) LLMClientFunc {
	return func(context.Context, string) (string, error) { return resp, nil }
}

// readExtractWatermark returns the stored last_extracted_rowid for
// (agent, thread), or 0 when no watermark row exists.
func readExtractWatermark(t *testing.T, db store.DBTX, agent, thread string) int64 {
	t.Helper()
	var wm int64
	err := db.QueryRowContext(context.Background(), `SELECT last_extracted_rowid FROM extraction_watermarks WHERE agent = $1 AND thread_id = $2`, agent, thread).Scan(&wm)
	if errors.Is(err, sql.ErrNoRows) {
		return 0
	}
	require.NoError(t, err, "read watermark")
	return wm
}

// runThreadExtract drives one CovenThread.Extract invocation for threadID (default agent) over
// the given store, embedding client and LLM. Retryable step errors surface as the returned error.
func runThreadExtract(t *testing.T, s store.Store, client store.OllamaClient, llm LLMClientFunc, threadID string) error {
	t.Helper()
	worker := NewWorker(WorkerConfig{Store: s, Ollama: client, LLMClient: llm})
	h := restatetest.NewObjectHarness(t, threadID)
	return NewCovenThread(worker).Extract(h.ObjCtx, ExtractJobRequest{})
}

// applyCandidate runs one fact candidate through CovenThread's plan-fact then write-fact steps.
func applyCandidate(ctx context.Context, s store.Store, client store.OllamaClient, llm LLMClientFunc, item ExtractedFactItem, agent string) error {
	plan, err := planCandidateReconcile(ctx, s, client, llm, item, agent)
	if err != nil {
		return err
	}
	return writeCandidateReconcile(ctx, s, item, plan, agent)
}

// adminTurnRange builds completed admin turns first..last of thread.
func adminTurnRange(thread string, first, last int64) []testTurn {
	var turns []testTurn
	for i := first; i <= last; i++ {
		turns = append(turns, adminTurn(thread, i, fmt.Sprintf("User message turn %d", i), fmt.Sprintf("Assistant response turn %d", i)))
	}
	return turns
}

type extractBatchingTestCase struct {
	name           string
	totalTurns     int64
	timeoutOnCall  int
	timeoutAlways  bool
	wantBatchSizes []int
	wantWatermark  int64
	wantErr        bool
	errSubstr      string
}

func runBatchingAndHalvingCase(t *testing.T, tc extractBatchingTestCase) {
	t.Helper()
	db := newTestDB(t)
	const threadID = "th-batch-test"
	seedTurns(t, db, adminTurnRange(threadID, 1, tc.totalTurns)...)

	var callIdx int
	var capturedBatchSizes []int
	llm := func(ctx context.Context, prompt string) (string, error) {
		callIdx++
		// Count only the new turns; prior turns are context, not batch members.
		_, newTurns, found := strings.Cut(prompt, "NEW UNEXTRACTED TURNS:\n")
		assert.True(t, found, "prompt missing marker: %s", prompt)
		capturedBatchSizes = append(capturedBatchSizes, strings.Count(newTurns, "User message turn"))

		if tc.timeoutAlways || (tc.timeoutOnCall > 0 && callIdx == tc.timeoutOnCall) {
			return "", context.DeadlineExceeded
		}
		return `{"facts": []}`, nil
	}

	client := &MockOllamaClient{embedding: testEmbedding(1.0)}
	err := runThreadExtract(t, store.NewSQLStore(db), client, llm, threadID)
	if tc.wantErr {
		require.Error(t, err, "Extract()")
	} else {
		require.NoError(t, err, "Extract()")
	}
	if tc.wantErr && tc.errSubstr != "" {
		assert.ErrorContains(t, err, tc.errSubstr)
	}
	assert.Equal(t, tc.wantBatchSizes, capturedBatchSizes, "batch sizes")
	assert.Equal(t, tc.wantWatermark, readExtractWatermark(t, db, config.DefaultStack, threadID), "final watermark")
}

func TestCovenThreadExtract_BatchingAndHalving(t *testing.T) {
	t.Parallel()

	tests := []extractBatchingTestCase{
		{
			name:           "120Turns_ThreeBatchesOldestFirst",
			totalTurns:     120,
			wantBatchSizes: []int{50, 50, 20},
			wantWatermark:  120,
			wantErr:        false,
		},
		{
			name:           "HalvingOnDeadlineExceeded_ThenSuccess",
			totalTurns:     50,
			timeoutOnCall:  1,
			wantBatchSizes: []int{50, 25, 25},
			wantWatermark:  50,
			wantErr:        false,
		},
		{
			name:           "HalvingDownToOneTurnBeforeFailing",
			totalTurns:     50,
			timeoutAlways:  true,
			wantBatchSizes: []int{50, 25, 12, 6, 3, 1},
			wantWatermark:  0,
			wantErr:        true,
			errSubstr:      "context deadline exceeded",
		},
		{
			name:           "SingleTurnFailsImmediatelyWithoutHalving",
			totalTurns:     1,
			timeoutAlways:  true,
			wantBatchSizes: []int{1},
			wantWatermark:  0,
			wantErr:        true,
			errSubstr:      "context deadline exceeded",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runBatchingAndHalvingCase(t, tc)
		})
	}
}

// Real Postgres never returns a turn with row_id 0 (the unextracted query
// filters row_id > watermark >= 0), so the zero-row-id fallback is exercised
// on the step function directly.
func TestResolveThreadTurnWatermark(t *testing.T) {
	t.Parallel()
	const threadID = "th-zero-rowid"

	tests := []struct {
		name      string
		turns     []store.Message
		seed      []testTurn
		sabotage  string
		want      int64
		errSubstr string
	}{
		{name: "MaxRowIDFromTurns", turns: []store.Message{{RowID: 3}, {RowID: 7}}, want: 7},
		{name: "ZeroRowIDFallsBackToMaxMessageRowID", turns: []store.Message{{RowID: 0}}, seed: []testTurn{{thread: threadID, rowID: 9, content: "c"}}, want: 9},
		{name: "ZeroRowIDNoMessagesIsZero", turns: []store.Message{{RowID: 0}}, want: 0},
		{name: "ZeroRowIDMaxQueryFails", turns: []store.Message{{RowID: 0}}, sabotage: sabotageMessages, errSubstr: "failed to get max message rowid for thread"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := newTestDB(t)
			seedTurns(t, db, tc.seed...)
			execSQL(t, db, tc.sabotage)

			got, err := resolveThreadTurnWatermark(context.Background(), store.NewSQLStore(db), threadID, tc.turns)
			if tc.errSubstr != "" {
				require.ErrorContains(t, err, tc.errSubstr)
				return
			}
			require.NoError(t, err, "resolveThreadTurnWatermark()")
			assert.Equal(t, tc.want, got, "watermark")
		})
	}
}

// GetMaxMessageRowID cannot fail on its own after GetUnextractedAdminTurns
// succeeded, so its failure branches are exercised on the step functions.
func TestHandleEmptyUnextractedTurns(t *testing.T) {
	t.Parallel()
	const threadID = "th-empty"

	tests := []struct {
		name          string
		lastWatermark int64
		seed          []testTurn
		sabotage      string
		wantWatermark int64
		errSubstr     string
	}{
		{name: "ExistingWatermarkIsNoop", lastWatermark: 5, seed: []testTurn{{thread: threadID, rowID: 9, content: "c"}}},
		{name: "NoMessagesLeavesNoWatermark"},
		{name: "MaxQueryFails", sabotage: sabotageMessages, errSubstr: "failed to get max message rowid for thread"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := newTestDB(t)
			seedTurns(t, db, tc.seed...)
			execSQL(t, db, tc.sabotage)

			err := handleEmptyUnextractedTurns(context.Background(), store.NewSQLStore(db), threadID, tc.lastWatermark)
			if tc.errSubstr != "" {
				require.ErrorContains(t, err, tc.errSubstr)
				return
			}
			require.NoError(t, err, "handleEmptyUnextractedTurns()")
			assert.Equal(t, tc.wantWatermark, readExtractWatermark(t, db, config.DefaultStack, threadID), "watermark")
		})
	}
}

// Every turn the unextracted query returns has a non-empty response
// (IsExtractableAdminTurn), so an empty transcript only reaches
// prepareTurnBatchPrompt when called directly.
func TestPrepareTurnBatchPrompt_EmptyTranscript(t *testing.T) {
	t.Parallel()
	const threadID = "th-silent-turn"

	tests := []struct {
		name          string
		sabotage      string
		wantWatermark int64
		errSubstr     string
	}{
		{name: "AdvancesWatermarkWithoutLLM", wantWatermark: 15},
		{name: "WatermarkWriteFails", sabotage: sabotageWatermarkWrite, errSubstr: "failed to update conversation fact watermark for empty transcript"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := newTestDB(t)
			execSQL(t, db, tc.sabotage)
			turns := []store.Message{{RowID: 15, ThreadID: threadID, Status: "COMPLETED", IsAdmin: true}}

			prompt, skipped, err := prepareTurnBatchPrompt(context.Background(), store.NewSQLStore(db), threadID, turns, 15, config.DefaultStack)
			if tc.errSubstr != "" {
				require.ErrorContains(t, err, tc.errSubstr)
				return
			}
			require.NoError(t, err, "prepareTurnBatchPrompt()")
			assert.True(t, skipped, "prepareTurnBatchPrompt() skipped")
			assert.Empty(t, prompt, "prepareTurnBatchPrompt() prompt")
			assert.Equal(t, tc.wantWatermark, readExtractWatermark(t, db, config.DefaultStack, threadID), "watermark")
		})
	}
}

// extractFactRow is one facts row as asserted by extraction tests.
type extractFactRow struct {
	id    int64
	text  string
	count int
}

// readExtractFacts lists every facts row ordered by id.
func readExtractFacts(t *testing.T, db store.DBTX) []extractFactRow {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), `SELECT id, fact_text, reinforce_count FROM facts ORDER BY id`)
	require.NoError(t, err, "read facts")
	defer rows.Close()
	var got []extractFactRow
	for rows.Next() {
		var r extractFactRow
		require.NoError(t, rows.Scan(&r.id, &r.text, &r.count), "scan fact")
		got = append(got, r)
	}
	require.NoError(t, rows.Err(), "read facts")
	return got
}

func TestApplyCandidate_Postgres(t *testing.T) {
	t.Parallel()
	const factText = "User loves dark mode strictly"

	tests := []struct {
		name      string
		sabotage  string
		wantErr   bool
		errSubstr string
		wantFacts []extractFactRow
	}{
		{name: "CommitsInsert", wantFacts: []extractFactRow{{1, factText, 1}}},
		{name: "FailedWriteRollsBack", sabotage: sabotageInsertFact, wantErr: true, errSubstr: "sabotaged"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			db := newTestDB(t)
			execSQL(t, db, tc.sabotage)

			item := ExtractedFactItem{FactText: factText, Action: "ADD"}
			err := applyCandidate(ctx, store.NewSQLStore(db), &MockOllamaClient{embedding: testEmbedding(1.0)}, nil, item, "")
			if tc.wantErr {
				require.Error(t, err, "applyCandidate()")
				if tc.errSubstr != "" {
					require.ErrorContains(t, err, tc.errSubstr, "applyCandidate()")
				}
				return
			}
			require.NoError(t, err, "applyCandidate()")
			// Read through the pool: only committed rows are visible.
			assert.Equal(t, tc.wantFacts, readExtractFacts(t, db), "facts")
		})
	}
}

func TestCovenThreadExtract_WatermarkErrorPaths(t *testing.T) {
	t.Parallel()
	const threadID = "th-wm-err"
	nonAdmin42 := testTurn{thread: threadID, rowID: 42, content: "hi", response: "hello"}
	silent15 := adminTurn(threadID, 15, "", "")
	admin1 := adminTurn(threadID, 1, "hi", "hello")
	const noFacts = `{"facts": []}`

	tests := []struct {
		name          string
		seed          []testTurn
		sabotage      string
		llmResp       string
		errSubstr     string
		wantWatermark int64
	}{
		{name: "GetUnextractedAdminTurnsErrorFails", seed: []testTurn{admin1}, sabotage: sabotageTurnReads, errSubstr: "failed to get unextracted turns for thread"},
		// Non-admin and silent turns are never extractable: the watermark jumps
		// to the thread's max row id without an LLM call (empty reply would fail).
		{name: "EmptyTurnsAdvanceWatermark", seed: []testTurn{nonAdmin42}, wantWatermark: 42},
		{name: "SilentTurnAdvancesWatermark", seed: []testTurn{silent15}, wantWatermark: 15},
		{name: "EmptyTurnsUpdateWatermarkFails", seed: []testTurn{nonAdmin42}, sabotage: sabotageWatermarkWrite, errSubstr: "failed to update conversation fact watermark for empty turns"},
		{name: "ExtractedTurnAdvancesWatermark", seed: []testTurn{admin1}, llmResp: noFacts, wantWatermark: 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := newTestDB(t)
			seedTurns(t, db, tc.seed...)
			execSQL(t, db, tc.sabotage)

			err := runThreadExtract(t, store.NewSQLStore(db), &MockOllamaClient{embedding: testEmbedding(1.0)}, extractLLM(tc.llmResp), threadID)
			if tc.errSubstr != "" {
				require.ErrorContains(t, err, tc.errSubstr)
				return
			}
			require.NoError(t, err, "Extract()")
			assert.Equal(t, tc.wantWatermark, readExtractWatermark(t, db, config.DefaultStack, threadID), "watermark")
		})
	}
}

// deadlineFetchStore is the injected fetch-timeout boundary: a real SQLStore
// whose unextracted-turn fetch times out for batches larger than maxLimit
// (as a slow query past its deadline would). Every other call is real.
type deadlineFetchStore struct {
	*store.SQLStore

	maxLimit   int
	fetchSizes []int
}

func (s *deadlineFetchStore) GetUnextractedAdminTurns(ctx context.Context, threadID string, limit int, agent ...string) ([]store.Message, error) {
	s.fetchSizes = append(s.fetchSizes, limit)
	if limit > s.maxLimit {
		return nil, context.DeadlineExceeded
	}
	return s.SQLStore.GetUnextractedAdminTurns(ctx, threadID, limit, agent...)
}

func TestCovenThreadExtract_FetchDeadlineHalving(t *testing.T) {
	t.Parallel()
	const threadID = "th-fetch-halve"

	tests := []struct {
		name           string
		maxLimit       int
		wantFetchSizes []int
		wantWatermark  int64
		errSubstr      string
	}{
		{
			// 50 times out, 25 fetches all 10 turns, the reset 50 times out
			// again and the halved 25 finds nothing left.
			name:           "HalveOnceThenSucceed",
			maxLimit:       25,
			wantFetchSizes: []int{50, 25, 50, 25},
			wantWatermark:  10,
		},
		{
			name:           "HalveDownToOneThenFail",
			maxLimit:       0,
			wantFetchSizes: []int{50, 25, 12, 6, 3, 1},
			wantWatermark:  0,
			errSubstr:      "context deadline exceeded",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := newTestDB(t)
			seedTurns(t, db, adminTurnRange(threadID, 1, 10)...)
			fetchStore := &deadlineFetchStore{SQLStore: store.NewSQLStore(db), maxLimit: tc.maxLimit}

			err := runThreadExtract(t, fetchStore, &MockOllamaClient{embedding: testEmbedding(1.0)}, extractLLM(`{"facts": []}`), threadID)
			if tc.errSubstr == "" {
				require.NoError(t, err, "Extract()")
			} else {
				require.ErrorContains(t, err, tc.errSubstr, "Extract()")
			}
			assert.Equal(t, tc.wantFetchSizes, fetchStore.fetchSizes, "fetchSizes")
			assert.Equal(t, tc.wantWatermark, readExtractWatermark(t, db, config.DefaultStack, threadID), "final watermark")
		})
	}
}

func TestHTTPBrainLLMClientIdempotencyKeyHeader(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		key  string
		want string
	}{
		{"key sent", "coven:extract:aerial:t1:42", "coven:extract:aerial:t1:42"},
		{"blank key omits header", "  ", ""},
		{"no key omits header", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var got string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r.Header.Get("Idempotency-Key")
				_, _ = w.Write([]byte(`{"response":"ok"}`))
			}))
			defer srv.Close()
			ctx := context.Background()
			if tc.key != "" {
				ctx = withLLMKey(ctx, tc.key)
			}
			_, err := HTTPBrainLLMClient(srv.URL, nil)(ctx, "p")
			require.NoError(t, err)
			assert.Equal(t, tc.want, got, "Idempotency-Key")
		})
	}
}

func TestHash16(t *testing.T) {
	t.Parallel()
	// sha256("abc") = ba7816bf8f01cfea...
	assert.Equal(t, "ba7816bf8f01cfea", hash16("abc"), "hash16(abc)")
}

// unpinnedFactStore wraps Store but hides factConnProvider so withFactWriteTx runs fn directly.
type unpinnedFactStore struct {
	store.Store
}

func TestWithFactWriteTx(t *testing.T) {
	t.Parallel()
	const factText = "User keeps the espresso grinder on setting twelve"
	testErr := errors.New("write failed")

	tests := []struct {
		name         string
		storeKind    string
		canceledCtx  bool
		fnErr        error
		wantCalled   bool
		wantErr      bool
		wantFacts    int
		wantConnOpen bool
	}{
		{name: "unpinned store runs fn directly", storeKind: "unpinned", wantCalled: true, wantFacts: 1},
		{name: "unpinned store propagates fn error", storeKind: "unpinned", fnErr: testErr, wantCalled: true, wantErr: true, wantFacts: 1},
		{name: "uninitialized sql store returns conn error", storeKind: "nil-db", wantErr: true},
		{name: "sql store commits the transaction", storeKind: "sql", wantCalled: true, wantFacts: 1},
		{name: "pre-pinned sql store keeps connection open", storeKind: "pinned", wantCalled: true, wantFacts: 1, wantConnOpen: true},
		{name: "fn error rolls back the transaction", storeKind: "sql", fnErr: testErr, wantCalled: true, wantErr: true, wantFacts: 0},
		{name: "canceled context fails before fn", storeKind: "sql", canceledCtx: true, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := newTestDB(t)
			sqlStore := store.NewSQLStore(db)
			pinnedConn, err := db.Conn(context.Background())
			require.NoError(t, err)
			t.Cleanup(func() { _ = pinnedConn.Close() })
			stores := map[string]store.Store{
				"unpinned": unpinnedFactStore{Store: sqlStore},
				"nil-db":   &store.SQLStore{},
				"sql":      sqlStore,
				"pinned":   sqlStore.WithPinnedConn(pinnedConn),
			}

			ctx := context.Background()
			if tc.canceledCtx {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			called := false
			err = withFactWriteTx(ctx, stores[tc.storeKind], func(ctx context.Context, txStore store.Store) error {
				called = true
				if _, insErr := txStore.InsertFact(ctx, factText, testEmbedding(1.0)); insErr != nil {
					return insErr
				}
				return tc.fnErr
			})
			require.Equal(t, tc.wantCalled, called, "called (err = %v)", err)
			if tc.wantErr {
				require.Error(t, err, "withFactWriteTx()")
			} else {
				require.NoError(t, err, "withFactWriteTx()")
			}
			// Read through the pool: only committed rows are visible.
			assert.Len(t, readExtractFacts(t, db), tc.wantFacts, "committed facts")
			if tc.wantConnOpen {
				require.NoError(t, pinnedConn.PingContext(context.Background()), "expected pre-pinned connection to remain open")
			}
		})
	}
}

// TestReconcileCandidateFact_ConcurrentWrites runs reconciliations in parallel with no global
// fact lock: tier-2 reinforcements of one row serialize on its row lock and none is lost, and
// unrelated inserts proceed independently.
func TestReconcileCandidateFact_ConcurrentWrites(t *testing.T) {
	t.Parallel()
	const seededText = "User prefers single-origin espresso in the morning"

	tests := []struct {
		name          string
		seed          bool
		workers       int
		distinct      bool
		wantFacts     int
		wantReinforce int
	}{
		{name: "ReinforcementsOfOneNeighborAllLand", seed: true, workers: 6, wantFacts: 1, wantReinforce: 7},
		{name: "UnrelatedInsertsAllLand", workers: 6, distinct: true, wantFacts: 6, wantReinforce: 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := newTestDB(t)
			s := store.NewSQLStore(db)
			if tc.seed {
				seedFacts(t, s, []string{seededText}, [][]float32{testEmbeddingAt(0, 1)})
			}

			errCh := make(chan error, tc.workers)
			var wg sync.WaitGroup
			for i := range tc.workers {
				idx, text := 0, seededText
				if tc.distinct {
					idx, text = i, fmt.Sprintf("User owns household appliance number %d", i)
				}
				client := &MockOllamaClient{embedding: testEmbeddingAt(idx, 1)}
				item := ExtractedFactItem{Action: actionAdd, FactText: text}
				wg.Go(func() {
					errCh <- applyCandidate(context.Background(), s, client, nil, item, "aerial")
				})
			}
			wg.Wait()
			close(errCh)
			for err := range errCh {
				require.NoError(t, err, "applyCandidate error")
			}

			got := readExtractFacts(t, db)
			require.Len(t, got, tc.wantFacts, "facts")
			assert.Equal(t, tc.wantReinforce, got[0].count, "first fact reinforce_count")
		})
	}
}

// vanishingStore deletes the target fact right before each fact mutation, standing in for a
// concurrent writer that removed the neighbor between the read and the write.
type vanishingStore struct {
	*store.SQLStore
}

func (v vanishingStore) ReinforceFact(ctx context.Context, id int64) error {
	if err := v.SQLStore.DeleteFact(ctx, id); err != nil {
		return err
	}
	return v.SQLStore.ReinforceFact(ctx, id)
}

func (v vanishingStore) UpdateFact(ctx context.Context, id int64, text string, emb []float32) error {
	if err := v.SQLStore.DeleteFact(ctx, id); err != nil {
		return err
	}
	return v.SQLStore.UpdateFact(ctx, id, text, emb)
}

func (v vanishingStore) DeleteFact(ctx context.Context, id int64) error {
	if err := v.SQLStore.DeleteFact(ctx, id); err != nil {
		return err
	}
	return v.SQLStore.DeleteFact(ctx, id)
}

func TestWriteCandidateReconcile_TargetVanished(t *testing.T) {
	t.Parallel()
	const (
		seededText = "User prefers oat milk in every latte"
		candText   = "User prefers whole milk in cappuccinos"
	)

	tests := []struct {
		name      string
		candDeg   float64
		decision  *ExtractedFactItem
		wantFacts []extractFactRow
	}{
		{name: "Tier2ReinforceInsertsCandidate", candDeg: 0, wantFacts: []extractFactRow{{2, candText, 1}}},
		{name: "Tier3UpdateInsertsCandidate", candDeg: 40, decision: &ExtractedFactItem{Action: actionUpdate, SupersedesID: 1, FactText: candText}, wantFacts: []extractFactRow{{2, candText, 1}}},
		{name: "Tier3NoopInsertsCandidate", candDeg: 40, decision: &ExtractedFactItem{Action: actionNoop, SupersedesID: 1}, wantFacts: []extractFactRow{{2, candText, 1}}},
		{name: "Tier3DeleteIsAlreadyDone", candDeg: 40, decision: &ExtractedFactItem{Action: actionDelete, DeleteID: 1}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := newTestDB(t)
			s := store.NewSQLStore(db)
			seedFacts(t, s, []string{seededText}, [][]float32{angleEmbedding(0)})

			plan := reconcilePlan{Admit: true, Embedding: angleEmbedding(tc.candDeg), Decision: tc.decision}
			item := ExtractedFactItem{Action: actionAdd, FactText: candText}
			require.NoError(t, writeCandidateReconcile(context.Background(), vanishingStore{SQLStore: s}, item, plan, "aerial"), "writeCandidateReconcile()")
			assert.Equal(t, tc.wantFacts, readExtractFacts(t, db), "facts")
		})
	}
}

func TestExtractLLMKey(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		attempt int
		want    string
	}{
		{name: "FirstAttemptKeepsBareKey", attempt: 0, want: "coven:extract:aerial:th-1:42"},
		{name: "SecondAttemptAppendsOrdinal", attempt: 1, want: "coven:extract:aerial:th-1:42:a1"},
		{name: "ThirdAttemptAppendsOrdinal", attempt: 2, want: "coven:extract:aerial:th-1:42:a2"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, extractLLMKey("aerial", "th-1", 42, tc.attempt), "extractLLMKey()")
		})
	}
}

func TestApplyExtractedEntityUpdates(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		updates      []ExtractedEntityUpdate
		wantEntities int
		wantFacts    int
	}{
		{
			name:         "EmptyUpdatesNoop",
			updates:      nil,
			wantEntities: 0,
		},
		{
			name: "SkipsBlankCanonicalName",
			updates: []ExtractedEntityUpdate{
				{CanonicalName: "   ", Kind: "person"},
			},
			wantEntities: 0,
		},
		{
			name: "UpsertsEntityAliasesEdgesAndFacts",
			updates: []ExtractedEntityUpdate{
				{
					CanonicalName: "Dr. Patel",
					Kind:          "doctor",
					Summary:       "Family pediatrician",
					Aliases:       []string{"Patel"},
					Edges: []ExtractedEntityEdge{
						{TargetName: "Oak Clinic", Relation: "works_at", Notes: "Main office"},
						{TargetName: "", Relation: "ignored"},
					},
					Facts: []string{"Accepts Friday morning appointments", "  "},
				},
			},
			wantEntities: 1,
			wantFacts:    1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := store.NewSQLStore(newTestDB(t))
			err := applyExtractedEntityUpdates(t.Context(), s, nil, nil, "thread-dream-7", "aerial", tc.updates)
			require.NoError(t, err)

			matched, err := s.MatchEntitiesInText(t.Context(), "Tell me about Dr. Patel")
			require.NoError(t, err)
			assert.Len(t, matched, tc.wantEntities)
			if tc.wantEntities > 0 {
				assert.Equal(t, "Dr. Patel", matched[0].CanonicalName)
				assert.Len(t, matched[0].Facts, tc.wantFacts)
				if tc.wantFacts > 0 {
					assert.Equal(t, "thread-dream-7", matched[0].Facts[0].SourceThreadID)
				}
			}
		})
	}
}

func TestPushExtractedProactivePreferences(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		prefs          []ExtractedProactivePref
		statusCode     int
		respBody       string
		wantCalls      int
		wantScopes     []string
		wantActives    []bool
		wantErr        bool
		wantErrContain string
	}{
		{
			name:      "EmptyPrefsNoop",
			prefs:     nil,
			wantCalls: 0,
		},
		{
			name: "UpsertAndDeactivateWithDefaultScope",
			prefs: []ExtractedProactivePref{
				{RuleText: "Skip duplicate delivery alerts", Action: "upsert"},
				{Scope: "heartbeat", RuleText: "No late-night pings", Action: "deactivate"},
				{Scope: "global", RuleText: "   ", Action: "upsert"},
				{Scope: "global", RuleText: "Ignored unknown action", Action: "delete"},
			},
			statusCode:  http.StatusOK,
			respBody:    `{"status":"upserted"}`,
			wantCalls:   2,
			wantScopes:  []string{"global", "heartbeat"},
			wantActives: []bool{true, false},
		},
		{
			name: "UserExplicitPreserved200OK",
			prefs: []ExtractedProactivePref{
				{Scope: "global", RuleText: "Always summarize briefly", Action: "upsert"},
			},
			statusCode:  http.StatusOK,
			respBody:    `{"status":"preserved_user_explicit"}`,
			wantCalls:   1,
			wantScopes:  []string{"global"},
			wantActives: []bool{true},
		},
		{
			name: "NonRetryable4xxSkipped",
			prefs: []ExtractedProactivePref{
				{Scope: "global", RuleText: "Invalid rule rejected by haro", Action: "upsert"},
			},
			statusCode:  http.StatusBadRequest,
			respBody:    `invalid rule_text`,
			wantCalls:   1,
			wantScopes:  []string{"global"},
			wantActives: []bool{true},
		},
		{
			name: "Retryable429Surfaced",
			prefs: []ExtractedProactivePref{
				{Scope: "global", RuleText: "Rate limited preference", Action: "upsert"},
			},
			statusCode:     http.StatusTooManyRequests,
			respBody:       `rate limited`,
			wantCalls:      1,
			wantErr:        true,
			wantErrContain: "returned status 429",
		},
		{
			name: "HaroErrorSurfaced",
			prefs: []ExtractedProactivePref{
				{Scope: "global", RuleText: "Quiet hours after 10pm", Action: "upsert"},
			},
			statusCode:     http.StatusInternalServerError,
			respBody:       `db unavailable`,
			wantCalls:      1,
			wantErr:        true,
			wantErrContain: "returned status 500",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var got []haroPreferenceRequest
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodPost, r.Method)
				assert.Equal(t, "/preferences", r.URL.Path)
				var req haroPreferenceRequest
				require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
				assert.Equal(t, "dream_inferred", req.Source)
				assert.Equal(t, "aerial", req.Agent)
				mu.Lock()
				got = append(got, req)
				mu.Unlock()
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.respBody))
			}))
			defer srv.Close()

			err := pushExtractedProactivePreferences(t.Context(), srv.Client(), srv.URL, "aerial", tc.prefs)
			if tc.wantErr {
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.wantErrContain)
			} else {
				require.NoError(t, err)
			}
			mu.Lock()
			defer mu.Unlock()
			require.Len(t, got, tc.wantCalls)
			for i, wantScope := range tc.wantScopes {
				assert.Equal(t, wantScope, got[i].Scope)
				assert.Equal(t, tc.wantActives[i], got[i].Active)
			}
		})
	}
}

func TestWriteCandidateReconcile_RecordsSourceThreadID(t *testing.T) {
	t.Parallel()
	s := store.NewSQLStore(newTestDB(t))
	emb := testEmbedding(1.0)
	item := ExtractedFactItem{FactText: "User prefers oat milk in matcha lattes"}
	plan := reconcilePlan{Admit: true, Embedding: emb}

	err := writeCandidateReconcile(t.Context(), s, item, plan, "aerial", "thread-provenance-99")
	require.NoError(t, err)

	facts, err := s.FindNearestScoredFacts(t.Context(), emb, 5, 0.50)
	require.NoError(t, err)
	require.Len(t, facts, 1)
	assert.Equal(t, "thread-provenance-99", facts[0].Fact.SourceThreadID)
}

func TestApplyExtractedEntityUpdates_StoreError(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	require.NoError(t, db.Close())

	err := applyExtractedEntityUpdates(t.Context(), s, nil, nil, "thread-err", "aerial", []ExtractedEntityUpdate{
		{CanonicalName: "Dr. Patel", Kind: "doctor"},
	})
	require.Error(t, err)
	assert.ErrorContains(t, err, "failed to upsert extracted entity graph")
}

func TestApplyExtractedEntityUpdates_EmbedsFactsBeforeUpsert(t *testing.T) {
	t.Parallel()
	s := store.NewSQLStore(newTestDB(t))
	emb := angleEmbedding(15)
	mockOllama := &MockOllamaClient{embedding: emb}

	err := applyExtractedEntityUpdates(t.Context(), s, mockOllama, nil, "thread-embed-1", "aerial", []ExtractedEntityUpdate{
		{
			CanonicalName: "Dr. Patel",
			Kind:          "doctor",
			Facts:         []string{"Accepts Friday morning appointments"},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, mockOllama.calls)
	assert.Equal(t, "Accepts Friday morning appointments", mockOllama.lastText)

	embedded, err := s.ListEntityFactsWithEmbeddings(t.Context())
	require.NoError(t, err)
	require.Len(t, embedded, 1)
	assert.Equal(t, "Accepts Friday morning appointments", embedded[0].Fact.FactText)
	assert.Len(t, embedded[0].Embedding, store.ExpectedEmbeddingDim)
	assert.InDelta(t, emb[0], embedded[0].Embedding[0], 1e-5)

	// Fail-open when Ollama returns an error: fact is still stored unembedded.
	errOllama := &MockOllamaClient{err: errors.New("ollama unavailable")}
	err = applyExtractedEntityUpdates(t.Context(), s, errOllama, nil, "thread-embed-2", "aerial", []ExtractedEntityUpdate{
		{
			CanonicalName: "Dr. Patel",
			Kind:          "doctor",
			Facts:         []string{"Office is closed on Mondays"},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, 1, errOllama.calls)

	unembedded, err := s.ListUnembeddedEntityFacts(t.Context(), 10)
	require.NoError(t, err)
	require.Len(t, unembedded, 1)
	assert.Equal(t, "Office is closed on Mondays", unembedded[0].FactText)
}

func TestPushExtractedProactivePreferences_EdgeAndTransportErrors(t *testing.T) {
	t.Parallel()
	prefs := []ExtractedProactivePref{{Scope: "global", RuleText: "Keep alerts concise", Action: "upsert"}}

	// Empty HaroURL is a no-op.
	require.NoError(t, pushExtractedProactivePreferences(t.Context(), nil, "   ", "aerial", prefs))

	// Invalid URL fails request construction.
	err := pushExtractedProactivePreferences(t.Context(), nil, "http://[::1]:badport", "aerial", prefs)
	require.Error(t, err)
	assert.ErrorContains(t, err, "failed to build haro preference request")

	// Closed server surfaces transport error.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srvURL := srv.URL
	client := srv.Client()
	srv.Close()
	err = pushExtractedProactivePreferences(t.Context(), client, srvURL, "aerial", prefs)
	require.Error(t, err)
	assert.ErrorContains(t, err, "failed to post dream_inferred proactive preference to haro")
}

func TestFactExtractionPromptIncludesAgentKind(t *testing.T) {
	t.Parallel()
	assert.Contains(t, FactExtractionPrompt, "person|family|doctor|teacher|pet|place|org|agent")
	assert.Contains(t, FactExtractionPrompt, `kind "agent"`)
	assert.Contains(t, FactExtractionPrompt, "agent_of")
	assert.Contains(t, FactExtractionPrompt, "operates")
}

func TestFactExtractionPromptEnforcesEmptyJSON(t *testing.T) {
	t.Parallel()
	assert.Contains(t, FactExtractionPrompt, "procedural candidates, entity updates, or proactive preferences")
	assert.Contains(t, FactExtractionPrompt, `MUST be {"facts": []}`)
	assert.Contains(t, FactExtractionPrompt, "never prose, apologies, or explanations")
}

func TestParseFactsJSON_Hardened(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		raw        string
		wantErr    bool
		wantErrSub string
		wantFacts  []ExtractedFactItem
	}{
		{
			name:       "empty input returns error",
			raw:        "   \n\t  ",
			wantErr:    true,
			wantErrSub: "empty raw facts payload",
		},
		{
			name:       "pure prose rejected",
			raw:        "Sorry, there are no durable facts in this conversation.",
			wantErr:    true,
			wantErrSub: "no json object found in raw output",
		},
		{
			name:       "prose with only stray brace rejected",
			raw:        "The {model} did not find any facts to store.",
			wantErr:    true,
			wantErrSub: "invalid character 'm'",
		},
		{
			name:      "fenced json block parsed",
			raw:       "Here is the output:\n```json\n{\"facts\":[{\"fact_text\":\"User prefers green tea.\"}]}\n```\nDone.",
			wantFacts: []ExtractedFactItem{{FactText: "User prefers green tea."}},
		},
		{
			name:      "fenced uppercase JSON block parsed",
			raw:       "```JSON\n{\"facts\":[]}\n```",
			wantFacts: []ExtractedFactItem{},
		},
		{
			name:      "fenced block without language tag parsed",
			raw:       "Result:\n```\n{\"facts\":[{\"fact_text\":\"User lives in Oakland.\"}]}\n```",
			wantFacts: []ExtractedFactItem{{FactText: "User lives in Oakland."}},
		},
		{
			name:      "invalid fenced block falls through to valid fenced block",
			raw:       "Bad example:\n```\n{not json}\n```\nReal output:\n```json\n{\"facts\":[{\"fact_text\":\"User drives a hatchback.\"}]}\n```",
			wantFacts: []ExtractedFactItem{{FactText: "User drives a hatchback."}},
		},
		{
			name:      "stray brace before fenced json block ignored",
			raw:       "Note from {model}: here you go.\n```json\n{\"facts\":[]}\n```",
			wantFacts: []ExtractedFactItem{},
		},
		{
			name:      "stray brace before raw json object ignored",
			raw:       "Response from {model} had one fact: {\"facts\":[{\"fact_text\":\"User likes espresso.\"}]}",
			wantFacts: []ExtractedFactItem{{FactText: "User likes espresso."}},
		},
		{
			name:      "unrelated valid json before schema json skipped",
			raw:       "Meta: {\"model\":\"test\"} Payload: {\"facts\":[{\"fact_text\":\"User bikes daily.\"}]}",
			wantFacts: []ExtractedFactItem{{FactText: "User bikes daily."}},
		},
		{
			name:      "unclosed fence falls back to raw scan",
			raw:       "```json\n{\"facts\":[{\"fact_text\":\"User reads sci-fi.\"}]}",
			wantFacts: []ExtractedFactItem{{FactText: "User reads sci-fi."}},
		},
		{
			name:      "literal empty object decodes cleanly",
			raw:       "{}",
			wantFacts: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			payload, err := parseFactsJSON(tc.raw)
			if tc.wantErr {
				require.Error(t, err)
				require.ErrorContains(t, err, tc.wantErrSub)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, payload)
			assert.Equal(t, tc.wantFacts, payload.Facts)
		})
	}
}

func TestExtractedFactItem_UnmarshalJSON(t *testing.T) {
	t.Parallel()

	t.Run("object and plain string elements inside parseFactsJSON", func(t *testing.T) {
		t.Parallel()
		raw := `{
			"facts": [
				{"fact_text": "User commutes by train.", "action": "UPDATE", "supersedes_id": 7, "delete_id": 9},
				"  User prefers dark roast coffee.  "
			],
			"entity_updates": []
		}`
		payload, err := parseFactsJSON(raw)
		require.NoError(t, err)
		require.Len(t, payload.Facts, 2)
		assert.Equal(t, ExtractedFactItem{
			Action:       "UPDATE",
			SupersedesID: 7,
			DeleteID:     9,
			FactText:     "User commutes by train.",
		}, payload.Facts[0])
		assert.Equal(t, ExtractedFactItem{
			FactText: "User prefers dark roast coffee.",
		}, payload.Facts[1])
	})

	t.Run("invalid element type returns error", func(t *testing.T) {
		t.Parallel()
		_, err := parseFactsJSON(`{"facts": [123]}`)
		require.Error(t, err)
	})
}
