package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"

	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
)

// queryStrings returns the single text column of every row of query.
func queryStrings(t testing.TB, db store.DBTX, query string, args ...any) []string {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), query, args...)
	require.NoError(t, err, "query %q", query)
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		require.NoError(t, rows.Scan(&s), "scan %q", query)
		out = append(out, s)
	}
	require.NoError(t, rows.Err(), "rows %q", query)
	return out
}

// factRows renders every stored fact as "text:reinforce_count" in id order.
func factRows(t testing.TB, db store.DBTX) []string {
	t.Helper()
	return queryStrings(t, db, `SELECT fact_text || ':' || reinforce_count FROM facts ORDER BY id`)
}

// watermarkRow returns the stored last_extracted_rowid for (default stack, thread), 0 when absent.
func watermarkRow(t testing.TB, db store.DBTX, thread string) string {
	t.Helper()
	got := queryStrings(t, db, `SELECT COALESCE(MAX(last_extracted_rowid), 0)::text FROM extraction_watermarks WHERE agent = $1 AND thread_id = $2`, config.DefaultStack, thread)
	return got[0]
}

// seedFacts inserts facts through the production InsertFact, fact i using embs[i].
func seedFacts(t testing.TB, s *store.SQLStore, texts []string, embs [][]float32) {
	t.Helper()
	for i, text := range texts {
		_, err := s.InsertFact(context.Background(), text, embs[i])
		require.NoError(t, err, "seed fact %q", text)
	}
}

// newIndexerServer starts a fake transcripts indexer answering every
// trajectory read with status and the given retrieved facts and tool calls.
func newIndexerServer(t testing.TB, status int, retrieved, toolCalls []string) *store.IndexerClient {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(store.TrajectoryContext{RetrievedFacts: retrieved, ToolCalls: toolCalls})
	}))
	t.Cleanup(srv.Close)
	return store.NewIndexerClient(srv.URL, config.DefaultStack, "", srv.Client())
}

// sequenceOllamaClient returns a different one-hot embedding (dims 0, 1, 2, ...) per call.
type sequenceOllamaClient struct {
	mu    sync.Mutex
	calls int
	err   error
}

func (s *sequenceOllamaClient) GenerateEmbedding(ctx context.Context, text string, isQuery bool, maxRetries int) ([]float32, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return nil, s.err
	}
	emb := make([]float32, store.ExpectedEmbeddingDim)
	emb[s.calls%store.ExpectedEmbeddingDim] = 1.0
	s.calls++
	return emb, nil
}

type extractGuardErrorCase struct {
	name          string
	sabotage      string
	indexerStatus int
	llmResp       string
	llmErr        string
	ollamaErr     string
	facts         []string
	wantFacts     []string
}

func extractGuardErrorCases() []extractGuardErrorCase {
	const procResp = `{"proactive_preferences":[],"procedural_candidates":[{"trigger":"When brewing matcha","steps":["Whisk briskly"]}]}`
	return []extractGuardErrorCase{
		{name: "ContextQueryErrorFails", sabotage: sabotageSessions},
		{name: "LLMErrorFails", llmErr: "llm error"},
		{name: "TrajectoryQueryErrorFails", indexerStatus: http.StatusInternalServerError},
		{name: "ProceduralCandidateEmbeddingErrorFails", llmResp: procResp, ollamaErr: "embed fail"},
	}
}

func runExtractGuardErrorCase(t *testing.T, tc extractGuardErrorCase) {
	t.Helper()
	const thread = "th-test"
	db := newTestDB(t)
	sqlStore := store.NewSQLStore(db)
	seedTurns(t, db, adminTurn(thread, 10, "He likes matcha tea", "Understood"))
	seedFacts(t, sqlStore, tc.facts, [][]float32{testEmbeddingAt(100, 1)})
	if tc.indexerStatus != 0 {
		sqlStore.SetIndexerClient(newIndexerServer(t, tc.indexerStatus, nil, nil))
	}
	execSQL(t, db, tc.sabotage)

	client := &sequenceOllamaClient{}
	if tc.ollamaErr != "" {
		client.err = errors.New(tc.ollamaErr)
	}
	llm := func(_ context.Context, _ string) (string, error) {
		if tc.llmErr != "" {
			return "", errors.New(tc.llmErr)
		}
		if tc.llmResp != "" {
			return tc.llmResp, nil
		}
		return `{"facts":[{"fact_text":"Bob likes matcha tea in the afternoon"}]}`, nil
	}

	err := runThreadExtract(t, sqlStore, client, llm, thread)
	require.Error(t, err, "Extract()")
	assert.Equal(t, tc.wantFacts, factRows(t, db), "facts")
	assert.Equal(t, "0", watermarkRow(t, db, thread), "watermark")
}

func TestCovenThreadExtract_GuardsAndErrors(t *testing.T) {
	t.Parallel()
	for _, tc := range extractGuardErrorCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runExtractGuardErrorCase(t, tc)
		})
	}
}

type extractContextCase struct {
	name          string
	turns         []testTurn
	watermark     int64
	summary       string
	facts         []string
	indexerStatus int
	retrieved     []string
	toolCalls     []string
	llmResp       string
	wantPrompt    []string
	wantFacts     []string
	wantWatermark string
}

func extractContextCases() []extractContextCase {
	const thread = "th-test"
	newTurn := []testTurn{adminTurn(thread, 10, "He likes matcha tea", "Understood")}
	return []extractContextCase{
		{
			name:          "ExtractsNewTurnUnderRootSpan",
			turns:         newTurn,
			wantPrompt:    []string{"\nNEW UNEXTRACTED TURNS:\nUser: He likes matcha tea\nAssistant: Understood\n"},
			wantWatermark: "10",
		},
		{
			name:          "EmptyTurnsMarksWatermarkAtMaxRow",
			turns:         []testTurn{{thread: thread, rowID: 7, content: "hi", response: "hello", status: "COMPLETED"}},
			wantWatermark: "7",
		},
		{
			name:      "PriorSummaryAndTurnsInjected",
			turns:     []testTurn{adminTurn(thread, 5, "My name is Bob", "Hello Bob"), newTurn[0]},
			watermark: 6,
			summary:   "User name is Bob",
			wantPrompt: []string{
				"PRIOR THREAD SUMMARY:\nUser name is Bob\n",
				"PRIOR TURNS (FOR COREFERENCE RESOLUTION ONLY - DO NOT EXTRACT FACTS FROM PRIOR TURNS):\nUser: My name is Bob\nAssistant: Hello Bob\n\nNEW UNEXTRACTED TURNS:\nUser: He likes matcha tea\nAssistant: Understood\n",
			},
			wantWatermark: "10",
		},
		{
			name:          "TrajectoryToolCallsInjectedWithoutLegacyRetrievedFacts",
			turns:         newTurn,
			indexerStatus: http.StatusOK,
			retrieved:     []string{"- [id:42] User likes matcha"},
			toolCalls:     []string{`memory_search("matcha")`},
			wantPrompt:    []string{"TOOL CALLS IN TURN:\nmemory_search(\"matcha\")\n"},
			wantWatermark: "10",
		},
		{
			name:          "LegacyReinforcedIDsAndFactsIgnored",
			turns:         newTurn,
			facts:         []string{"User likes matcha"},
			llmResp:       `{"facts":[{"fact_text":"Should be ignored"}],"reinforced_ids":[1,1,-1,0]}`,
			wantFacts:     []string{"User likes matcha:1"},
			wantWatermark: "10",
		},
	}
}

func assertExtractPrompt(t *testing.T, tc extractContextCase, capturedPrompt string, llmSpanID trace.SpanID) {
	t.Helper()
	if capturedPrompt == "" {
		return
	}
	name, root, attrs := endedSpanSummary(llmSpanID)
	assert.Equal(t, "coven.extract", name, "LLM call span name")
	assert.True(t, root, "LLM call span root")
	assert.NotEmpty(t, attrs["aerial.coven.batch_size"], "LLM call span attrs=%v", attrs)
	for _, want := range tc.wantPrompt {
		assert.Contains(t, capturedPrompt, want, "captured prompt")
	}
}

func TestLoadExtractBatch_HindsightEnabledUsesSlimPrompt(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	sqlStore := store.NewSQLStore(db)
	seedTurns(t, db, adminTurn("th-slim", 10, "Remember to run tests with race", "Noted"))
	sqlStore.SetIndexerClient(newIndexerServer(t, http.StatusOK, []string{"- [id:42] Legacy fact"}, []string{`memory_search("tests")`}))

	batch, err := loadExtractBatch(t.Context(), sqlStore, "th-slim", config.DefaultStack, 10, true)
	require.NoError(t, err)
	require.True(t, batch.Ready)
	assert.Contains(t, batch.Prompt, `"proactive_preferences"`)
	assert.Contains(t, batch.Prompt, `"procedural_candidates"`)
	assert.Contains(t, batch.Prompt, "TOOL CALLS IN TURN:\nmemory_search(\"tests\")\n")
	assert.NotContains(t, batch.Prompt, "RETRIEVED MEMORY IN TURN:")
	assert.NotContains(t, batch.Prompt, `"facts"`)
	assert.NotContains(t, batch.Prompt, `"reinforced_ids"`)
	assert.NotContains(t, batch.Prompt, `"entity_updates"`)

	defaultBatch, err := loadExtractBatch(t.Context(), sqlStore, "th-slim", config.DefaultStack, 10, false)
	require.NoError(t, err)
	require.True(t, defaultBatch.Ready)
	assert.Contains(t, defaultBatch.Prompt, `"proactive_preferences"`)
	assert.NotContains(t, defaultBatch.Prompt, "RETRIEVED MEMORY IN TURN:")
	assert.NotContains(t, defaultBatch.Prompt, `"facts"`)
}

func runExtractContextCase(t *testing.T, tc extractContextCase) {
	t.Helper()
	const thread = "th-test"
	db := newTestDB(t)
	sqlStore := store.NewSQLStore(db)
	seedTurns(t, db, tc.turns...)
	if tc.watermark > 0 {
		seedWatermark(t, db, config.DefaultStack, thread, tc.watermark, nil)
	}
	if tc.summary != "" {
		seedSession(t, db, config.DefaultStack, thread, tc.summary)
	}
	seedFacts(t, sqlStore, tc.facts, [][]float32{testEmbeddingAt(100, 1)})
	if tc.indexerStatus != 0 {
		sqlStore.SetIndexerClient(newIndexerServer(t, tc.indexerStatus, tc.retrieved, tc.toolCalls))
	}

	client := &sequenceOllamaClient{}
	var capturedPrompt string
	var llmSpanID trace.SpanID
	llm := func(c context.Context, prompt string) (string, error) {
		capturedPrompt = prompt
		llmSpanID = trace.SpanContextFromContext(c).SpanID()
		if tc.llmResp != "" {
			return tc.llmResp, nil
		}
		return `{"facts":[{"fact_text":"Bob likes matcha tea in the afternoon"}]}`, nil
	}

	err := runThreadExtract(t, sqlStore, client, llm, thread)
	require.NoError(t, err, "Extract()")
	assertExtractPrompt(t, tc, capturedPrompt, llmSpanID)
	assert.Equal(t, tc.wantFacts, factRows(t, db), "facts")
	assert.Equal(t, tc.wantWatermark, watermarkRow(t, db, thread), "watermark")
}

func TestCovenThreadExtract_ContextAndTrajectory(t *testing.T) {
	t.Parallel()
	for _, tc := range extractContextCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runExtractContextCase(t, tc)
		})
	}
}

func TestWorker_Start(t *testing.T) {
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	tests := []struct {
		name string
		role string
	}{
		{name: "ExtractorWaitsForCancel", role: "extractor"},
		{name: "DreamerArmStopsOnCancel", role: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := NewWorker(WorkerConfig{Role: tc.role, RestateIngressURL: "http://127.0.0.1:1"})
			err := w.Start(canceledCtx)
			require.ErrorIs(t, err, context.Canceled, "Start()")
		})
	}
}

func TestToolHandler_MemoryStore_AdmissionGate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		args       MemoryStoreArgs
		wantErr    bool
		wantAction string
		wantFacts  []string
	}{
		{name: "TooShortFactRejected", args: MemoryStoreArgs{FactText: "short"}, wantErr: true},
		{name: "EphemeralTelemetryRejected", args: MemoryStoreArgs{FactText: "PR #100 was merged with auto-merge armed"}, wantErr: true},
		{
			name:       "DurableTelemetryAdmitted",
			args:       MemoryStoreArgs{FactText: "Auto-merge armed must always remain active for all PRs"},
			wantAction: "inserted",
			wantFacts:  []string{"Auto-merge armed must always remain active for all PRs:1"},
		},
		// Fails because ID 999 doesn't exist, NOT the admission gate.
		{name: "SupersedesBypassesAdmissionGate", args: MemoryStoreArgs{FactText: "short", SupersedesID: 999}, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := newTestStore(t)
			h := NewToolHandler(&config.Config{}, s, &MockOllamaClient{embedding: testEmbedding(1.0)})
			out, err := h.MemoryStore(context.Background(), tc.args)
			if tc.wantErr {
				require.Error(t, err, "MemoryStore()")
			} else {
				require.NoError(t, err, "MemoryStore()")
			}
			assert.Equal(t, tc.wantAction, out.Action, "out.Action")
			assert.Equal(t, tc.wantFacts, factRows(t, s.DB()), "facts")
		})
	}
}

func TestStartExtractSpan_Links(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		parentTrace string
		parentSpan  string
		agent       string
		wantAgent   string
	}{
		{name: "LinksToTriggerWhenIncomingContextValid", parentTrace: "0af7651916cd43dd8448eb211c80319c", parentSpan: "b7ad6b7169203331", agent: "aerial", wantAgent: "aerial"},
		{name: "NoLinkWithoutIncomingContext"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			if tc.parentTrace != "" {
				tid, err := trace.TraceIDFromHex(tc.parentTrace)
				require.NoError(t, err, "TraceIDFromHex")
				sid, err := trace.SpanIDFromHex(tc.parentSpan)
				require.NoError(t, err, "SpanIDFromHex")
				ctx = trace.ContextWithSpanContext(ctx, trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid, TraceFlags: trace.FlagsSampled}))
			}
			spanCtx, span := startExtractSpan(ctx, tc.agent)
			id := trace.SpanContextFromContext(spanCtx).SpanID()
			span.End()

			name, root, attrs := endedSpanSummary(id)
			assert.Equal(t, "coven.extract", name, "span name")
			assert.True(t, root, "span root")
			assert.Equal(t, tc.wantAgent, attrs["aerial.agent"], "aerial.agent attr")
			ended := endedSpan(id)
			require.NotNil(t, ended, "ended span")
			var gotLinks []string
			for _, l := range ended.Links() {
				gotLinks = append(gotLinks, l.SpanContext.TraceID().String()+"/"+l.SpanContext.SpanID().String())
			}
			var wantLinks []string
			if tc.parentTrace != "" {
				wantLinks = []string{tc.parentTrace + "/" + tc.parentSpan}
			}
			assert.Equal(t, wantLinks, gotLinks, "links")
		})
	}
}
