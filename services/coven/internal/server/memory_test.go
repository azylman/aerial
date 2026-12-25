package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
)

// --- Test Fixtures & Mocks ---

type MockOllamaClient struct {
	embedding      []float32
	err            error
	lastText       string
	lastIsQuery    bool
	lastMaxRetries int
	calls          int
}

func (m *MockOllamaClient) GenerateEmbedding(ctx context.Context, text string, isQuery bool, maxRetries int) ([]float32, error) {
	m.calls++
	m.lastText = text
	m.lastIsQuery = isQuery
	m.lastMaxRetries = maxRetries
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if m.err != nil {
		return nil, m.err
	}
	return m.embedding, nil
}

type mockErrReadCloser struct{}

func (*mockErrReadCloser) Read(p []byte) (n int, err error) {
	return 0, errors.New("simulated read error")
}

func (*mockErrReadCloser) Close() error {
	return nil
}

// --- Unit Tests ---

func TestCosineSimilarity(t *testing.T) {
	tests := []struct {
		name     string
		a        []float32
		b        []float32
		wantNear float64
	}{
		{"Identical", []float32{1, 0, 0}, []float32{1, 0, 0}, 1.0},
		{"Orthogonal", []float32{1, 0, 0}, []float32{0, 1, 0}, 0.0},
		{"Opposite", []float32{1, 0, 0}, []float32{-1, 0, 0}, -1.0},
		{"DifferentLength", []float32{1, 0}, []float32{1, 0, 0}, 0.0},
		{"EmptyA", []float32{}, []float32{1, 0}, 0.0},
		{"ZeroVectors", []float32{0, 0}, []float32{0, 0}, 0.0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := CosineSimilarity(tc.a, tc.b)
			assert.InDelta(t, tc.wantNear, got, 1e-4, "CosineSimilarity()")
		})
	}
}

func TestMMRSelect(t *testing.T) {
	cand1 := store.ScoredFactWithEmbedding{
		Fact:      store.Fact{ID: 1, FactText: "Fact 1"},
		Embedding: []float32{1.0, 0.0, 0.0},
		Score:     0.90,
	}
	cand2 := store.ScoredFactWithEmbedding{
		Fact:      store.Fact{ID: 2, FactText: "Fact 2 Duplicate of 1"},
		Embedding: []float32{0.99, 0.01, 0.0},
		Score:     0.88,
	}
	cand3 := store.ScoredFactWithEmbedding{
		Fact:      store.Fact{ID: 3, FactText: "Fact 3 Diverse"},
		Embedding: []float32{0.0, 1.0, 0.0},
		Score:     0.85,
	}

	tests := []struct {
		name       string
		candidates []store.ScoredFactWithEmbedding
		lambda     float64
		limit      int
		wantCount  int
		wantFirst  int64
		wantSecond int64
	}{
		{
			name:       "EmptyCandidates",
			candidates: nil,
			limit:      5,
			wantCount:  0,
		},
		{
			name:       "LimitZero",
			candidates: []store.ScoredFactWithEmbedding{cand1},
			limit:      0,
			wantCount:  0,
		},
		{
			name:       "DiversitySelectsDiverseOverDuplicate",
			candidates: []store.ScoredFactWithEmbedding{cand1, cand2, cand3},
			lambda:     0.5,
			limit:      2,
			wantCount:  2,
			wantFirst:  1,
			wantSecond: 3,
		},
		{
			name:       "DefaultLambdaWhenInvalid",
			candidates: []store.ScoredFactWithEmbedding{cand1, cand2, cand3},
			lambda:     -1.0,
			limit:      2,
			wantCount:  2,
			wantFirst:  1,
			wantSecond: 2,
		},
		{
			name: "AllEqualScores",
			candidates: []store.ScoredFactWithEmbedding{
				{Fact: store.Fact{ID: 10}, Embedding: []float32{1, 0}, Score: 0.5},
				{Fact: store.Fact{ID: 20}, Embedding: []float32{0, 1}, Score: 0.5},
			},
			lambda:    0.7,
			limit:     2,
			wantCount: 2,
			wantFirst: 10,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := MMRSelect(tc.candidates, tc.lambda, tc.limit)
			require.Len(t, got, tc.wantCount, "MMRSelect()")
			if tc.wantCount > 0 && tc.wantFirst > 0 {
				assert.Equal(t, tc.wantFirst, got[0].Fact.ID, "MMRSelect()[0].Fact.ID")
			}
			if tc.wantCount > 1 && tc.wantSecond > 0 {
				assert.Equal(t, tc.wantSecond, got[1].Fact.ID, "MMRSelect()[1].Fact.ID")
			}
		})
	}
}

func TestMMRSelectEntityFacts(t *testing.T) {
	t.Parallel()
	cand1 := store.ScoredEntityFactWithEmbedding{
		Fact:      store.EntityFact{ID: 1, FactText: "EF 1"},
		Embedding: []float32{1.0, 0.0, 0.0},
		Score:     0.90,
	}
	cand2 := store.ScoredEntityFactWithEmbedding{
		Fact:      store.EntityFact{ID: 2, FactText: "EF 2 Duplicate of 1"},
		Embedding: []float32{0.99, 0.01, 0.0},
		Score:     0.88,
	}
	cand3 := store.ScoredEntityFactWithEmbedding{
		Fact:      store.EntityFact{ID: 3, FactText: "EF 3 Diverse"},
		Embedding: []float32{0.0, 1.0, 0.0},
		Score:     0.85,
	}
	nilHigh := store.ScoredEntityFactWithEmbedding{
		Fact:  store.EntityFact{ID: 10, FactText: "Nil High"},
		Score: 0.90,
	}
	nilMid := store.ScoredEntityFactWithEmbedding{
		Fact:  store.EntityFact{ID: 20, FactText: "Nil Mid"},
		Score: 0.60,
	}
	nilLow := store.ScoredEntityFactWithEmbedding{
		Fact:  store.EntityFact{ID: 30, FactText: "Nil Low"},
		Score: 0.30,
	}

	tests := []struct {
		name       string
		candidates []store.ScoredEntityFactWithEmbedding
		lambda     float64
		limit      int
		wantIDs    []int64
	}{
		{name: "EmptyCandidates", candidates: nil, lambda: 0.85, limit: 5, wantIDs: nil},
		{name: "LimitZero", candidates: []store.ScoredEntityFactWithEmbedding{cand1}, lambda: 0.85, limit: 0, wantIDs: nil},
		{name: "DiversitySelectsDiverseOverDuplicate", candidates: []store.ScoredEntityFactWithEmbedding{cand1, cand2, cand3}, lambda: 0.5, limit: 2, wantIDs: []int64{1, 3}},
		{name: "NilEmbeddingsFallbackToScoreOrder", candidates: []store.ScoredEntityFactWithEmbedding{nilLow, nilHigh, nilMid}, lambda: 0.5, limit: 3, wantIDs: []int64{10, 20, 30}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := MMRSelectEntityFacts(tc.candidates, tc.lambda, tc.limit)
			if tc.wantIDs == nil {
				assert.Empty(t, got)
				return
			}
			gotIDs := make([]int64, len(got))
			for i, item := range got {
				gotIDs[i] = item.Fact.ID
			}
			assert.Equal(t, tc.wantIDs, gotIDs)
		})
	}
}

func TestEmbedEntityFactBestEffort(t *testing.T) {
	t.Parallel()
	existingVec := testEmbeddingAt(3, 1.0)
	generatedVec := testEmbeddingAt(1, 1.0)

	tests := []struct {
		name      string
		nilOllama bool
		ollamaVec []float32
		ollamaErr error
		input     store.EntityFactUpsertInput
		wantCalls int
		wantDim   int
	}{
		{
			name:      "NilOllamaReturnsNil",
			nilOllama: true,
			input:     store.EntityFactUpsertInput{EntityName: "Alice", FactText: "Likes green matcha tea"},
			wantCalls: 0,
			wantDim:   0,
		},
		{
			name:      "ExistingEmbeddingSkipsOllama",
			ollamaVec: generatedVec,
			input:     store.EntityFactUpsertInput{EntityName: "Alice", FactText: "Already embedded fact", Embedding: existingVec},
			wantCalls: 0,
			wantDim:   store.ExpectedEmbeddingDim,
		},
		{
			name:      "GeneratesEmbeddingWhenMissing",
			ollamaVec: generatedVec,
			input:     store.EntityFactUpsertInput{EntityName: "Alice", FactText: "Needs an embedding vector"},
			wantCalls: 1,
			wantDim:   store.ExpectedEmbeddingDim,
		},
		{
			name:      "OllamaErrorReturnsNil",
			ollamaErr: errors.New("ollama unavailable"),
			input:     store.EntityFactUpsertInput{EntityName: "Alice", FactText: "Needs an embedding vector"},
			wantCalls: 1,
			wantDim:   0,
		},
		{
			name:      "UnexpectedDimensionReturnsNil",
			ollamaVec: []float32{1.0, 2.0},
			input:     store.EntityFactUpsertInput{EntityName: "Alice", FactText: "Wrong dimension vector"},
			wantCalls: 1,
			wantDim:   0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mock := &MockOllamaClient{embedding: tc.ollamaVec, err: tc.ollamaErr}
			var client store.OllamaClient = mock
			if tc.nilOllama {
				client = nil
			}
			got := embedEntityFactBestEffort(t.Context(), client, tc.input)
			assert.Equal(t, tc.wantCalls, mock.calls)
			assert.Len(t, got, tc.wantDim)
		})
	}
}

// toolFactRow is one facts row as read back by toolFactRows.
type toolFactRow struct {
	id             int64
	text           string
	reinforceCount int
	sourceAgent    string
}

// toolFactRows reads every facts row ordered by id.
func toolFactRows(t *testing.T, db store.DBTX) []toolFactRow {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), `SELECT id, fact_text, reinforce_count, source_agent FROM facts ORDER BY id`)
	require.NoError(t, err, "query facts")
	defer rows.Close()
	var got []toolFactRow
	for rows.Next() {
		var r toolFactRow
		require.NoError(t, rows.Scan(&r.id, &r.text, &r.reinforceCount, &r.sourceAgent), "scan facts")
		got = append(got, r)
	}
	require.NoError(t, rows.Err(), "read facts")
	return got
}

// toolFactTexts returns the fact texts in order.
func toolFactTexts(facts []store.Fact) []string {
	texts := make([]string, 0, len(facts))
	for _, f := range facts {
		texts = append(texts, f.FactText)
	}
	return texts
}

func TestToolHandler_MemorySearch(t *testing.T) {
	t.Parallel()
	// Seeded facts: "User lives in Metropolis" (dim 0, cos=1.0) and "User works in tech"
	// (near-collinear, cos=0.999); the query embedding is dim 0. Both clear DefaultMinScore=0.08,
	// and the gentle IDF-BM25 boost (+0.05*bm25/(bm25+6)) breaks the close cosine tie.
	techEmb := testEmbedding(0.999)
	techEmb[1] = 0.04471
	tests := []struct {
		name      string
		args      MemorySearchArgs
		ollamaErr error
		sabotage  string
		wantErr   bool
		wantFacts []string
	}{
		{name: "SuccessfulSearch", args: MemorySearchArgs{Query: "Metropolis", Limit: 5}, wantFacts: []string{"User lives in Metropolis", "User works in tech"}},
		{name: "TextMatchOutranksVector", args: MemorySearchArgs{Query: "tech", Limit: 5}, wantFacts: []string{"User works in tech", "User lives in Metropolis"}},
		{name: "LimitOneKeepsTopHit", args: MemorySearchArgs{Query: "Metropolis", Limit: 1}, wantFacts: []string{"User lives in Metropolis"}},
		{name: "NegativeLimitAndOllamaWarningFallback", args: MemorySearchArgs{Query: "Metropolis", Limit: -1}, ollamaErr: errors.New("ollama offline"), wantFacts: []string{}},
		{name: "HighLimitClamped", args: MemorySearchArgs{Query: "Metropolis", Limit: 100}, wantFacts: []string{"User lives in Metropolis", "User works in tech"}},
		{name: "EmptyQueryError", args: MemorySearchArgs{Query: ""}, wantErr: true},
		{name: "StoreSearchFails", args: MemorySearchArgs{Query: "Metropolis"}, sabotage: sabotageFactSearch, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := newTestDB(t)
			s := store.NewSQLStore(db)
			_, err := s.InsertFact(context.Background(), "User lives in Metropolis", testEmbedding(1.0))
			require.NoError(t, err, "seed")
			_, err = s.InsertFact(context.Background(), "User works in tech", techEmb)
			require.NoError(t, err, "seed")
			execSQL(t, db, tc.sabotage)
			ollama := &MockOllamaClient{embedding: testEmbedding(1.0), err: tc.ollamaErr}
			handler := NewToolHandler(&config.Config{}, s, ollama)
			out, err := handler.MemorySearch(context.Background(), tc.args)
			if tc.wantErr {
				require.Error(t, err, "MemorySearch()")
			} else {
				require.NoError(t, err, "MemorySearch()")
			}
			if tc.wantErr {
				return
			}
			assert.Equal(t, tc.wantFacts, toolFactTexts(out.Facts), "facts")
			assert.Equal(t, len(tc.wantFacts), out.Count, "out.Count")
			assert.Empty(t, out.Context, "expected empty out.Context on MemorySearchOutput")
		})
	}
}

func TestToolHandler_MemorySearch_MMRLambdaPreservesSecondRelevantFact(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	// Four facts so Fact 3 does not normalize to 0 under MMRSelect min-max normalization:
	//   Fact 1 (vr1+tr1): ~0.9406 -> norm 1.000
	//   Fact 2 (vr2, sim 0.50 with Fact 1): ~0.6036 -> norm 0.204
	//   Fact 3 (vr3, sim 0.00 with Fact 1): ~0.5571 -> norm 0.094
	//   Fact 4 (vr4, opposite): ~0.5173 -> norm 0.000
	// At lambda=0.85: Fact 2 MMR = 0.85*0.204 - 0.15*0.50 = 0.098 > Fact 3 MMR = 0.85*0.094 = 0.080.
	// At lambda=0.70: Fact 2 MMR = 0.70*0.204 - 0.30*0.50 = -0.007 < Fact 3 MMR = 0.70*0.094 = 0.066.
	emb2 := make([]float32, store.ExpectedEmbeddingDim)
	emb2[0] = 0.50
	emb2[1] = 0.8660254
	_, err := s.InsertFact(context.Background(), "User lives in Metropolis", testEmbedding(1.0))
	require.NoError(t, err, "seed 1")
	_, err = s.InsertFact(context.Background(), "User owns a home", emb2)
	require.NoError(t, err, "seed 2")
	_, err = s.InsertFact(context.Background(), "User likes hiking", testEmbeddingAt(2, 1.0))
	require.NoError(t, err, "seed 3")
	_, err = s.InsertFact(context.Background(), "User plays chess", testEmbedding(-1.0))
	require.NoError(t, err, "seed 4")
	handler := NewToolHandler(&config.Config{}, s, &MockOllamaClient{embedding: testEmbedding(1.0)})
	out, err := handler.MemorySearch(context.Background(), MemorySearchArgs{Query: "Metropolis", Limit: 2})
	require.NoError(t, err, "MemorySearch()")
	want := []string{"User lives in Metropolis", "User owns a home"}
	assert.Equal(t, want, toolFactTexts(out.Facts), "facts")
}

func TestToolHandler_MemorySearch_EntityFactsAndSingleEmbed(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	queryEmb := testEmbedding(1.0)

	factID, err := s.InsertFact(ctx, "Metropolis has great coffee", queryEmb)
	require.NoError(t, err)
	require.NoError(t, s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{{CanonicalName: "Alice", Kind: "person"}},
		Facts: []store.EntityFactUpsertInput{
			{EntityName: "Alice", FactText: "Alice loves Metropolis espresso", Embedding: queryEmb},
			{EntityName: "Alice", FactText: "Alice commutes by bicycle", Embedding: testEmbeddingAt(5, 1.0)},
		},
	}))

	tests := []struct {
		name           string
		nilOllama      bool
		ollamaErr      error
		cancelCtx      bool
		query          string
		wantCalls      int
		wantFactCount  int
		wantEntityText string
		wantExplainID  int64
	}{
		{
			name:           "SingleEmbedSharedAcrossFactsAndEntityFacts",
			query:          "Metropolis",
			wantCalls:      1,
			wantFactCount:  1,
			wantEntityText: "Alice loves Metropolis espresso",
			wantExplainID:  factID,
		},
		{
			name:           "OllamaErrorFallsBackToSparse",
			ollamaErr:      errors.New("ollama down"),
			query:          "Metropolis",
			wantCalls:      1,
			wantFactCount:  0,
			wantEntityText: "Alice loves Metropolis espresso",
		},
		{
			name:           "NilOllamaFallsBackToSparse",
			nilOllama:      true,
			query:          "Metropolis",
			wantCalls:      0,
			wantFactCount:  0,
			wantEntityText: "Alice loves Metropolis espresso",
		},
		{
			name:          "CanceledContextFailsOpenOnEmbed",
			cancelCtx:     true,
			query:         "Metropolis",
			wantCalls:     1,
			wantFactCount: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mock := &MockOllamaClient{embedding: queryEmb, err: tc.ollamaErr}
			var client store.OllamaClient = mock
			if tc.nilOllama {
				client = nil
			}
			handler := NewToolHandler(&config.Config{}, s, client)
			callCtx := ctx
			if tc.cancelCtx {
				var cancel context.CancelFunc
				callCtx, cancel = context.WithCancel(ctx)
				cancel()
			}
			out, searchErr := handler.MemorySearch(callCtx, MemorySearchArgs{Query: tc.query, Limit: 5})
			require.NoError(t, searchErr)
			assert.Equal(t, tc.wantCalls, mock.calls)
			if tc.wantCalls > 0 {
				assert.True(t, mock.lastIsQuery)
				assert.Equal(t, 2, mock.lastMaxRetries)
			}
			assert.Len(t, out.Facts, tc.wantFactCount)
			assert.Equal(t, len(out.Facts), out.Count)
			if tc.wantEntityText != "" {
				require.NotEmpty(t, out.EntityFacts)
				assert.Equal(t, tc.wantEntityText, out.EntityFacts[0].FactText)
			} else {
				assert.Empty(t, out.EntityFacts)
			}
			if tc.wantExplainID > 0 {
				exp, expErr := handler.MemoryExplain(ctx, MemoryExplainArgs{Query: tc.query})
				require.NoError(t, expErr)
				assert.Equal(t, tc.wantExplainID, exp.Fact.ID)
			}
		})
	}
}

func TestToolHandler_MemorySearch_EntityFactSearchErrorDegradesGracefully(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	queryEmb := testEmbedding(1.0)
	_, err := s.InsertFact(ctx, "Metropolis has great coffee", queryEmb)
	require.NoError(t, err)
	execSQL(t, db, `ALTER TABLE entity_facts DROP COLUMN fts_tokens`)

	mock := &MockOllamaClient{embedding: queryEmb}
	handler := NewToolHandler(&config.Config{}, s, mock)
	out, err := handler.MemorySearch(ctx, MemorySearchArgs{Query: "Metropolis", Limit: 5})
	require.NoError(t, err)
	assert.Len(t, out.Facts, 1)
	assert.Equal(t, 1, out.Count)
	assert.Empty(t, out.EntityFacts)
	assert.Equal(t, 1, mock.calls)
}

func TestToolHandler_MemoryStore(t *testing.T) {
	t.Parallel()
	// Every row starts from one seeded fact: id 1 "Existing Fact" (dim 0, aerial).
	seeded := toolFactRow{id: 1, text: "Existing Fact", reinforceCount: 1, sourceAgent: "aerial"}

	tests := []struct {
		name         string
		args         MemoryStoreArgs
		emb          []float32
		ollamaErr    error
		sabotage     string
		handlerStack string
		wantErr      bool
		wantAction   string
		wantID       int64
		wantRows     []toolFactRow
	}{
		{
			name:       "ReinforceDuplicateFact",
			args:       MemoryStoreArgs{FactText: "Brand new fact"},
			emb:        testEmbedding(1.0),
			wantAction: "reinforced",
			wantID:     1,
			wantRows:   []toolFactRow{{id: 1, text: "Existing Fact", reinforceCount: 2, sourceAgent: "aerial"}},
		},
		{
			name:     "ReinforceDuplicateError",
			args:     MemoryStoreArgs{FactText: "Brand new fact"},
			emb:      testEmbedding(1.0),
			sabotage: sabotageReinforceFact,
			wantErr:  true,
			wantRows: []toolFactRow{seeded},
		},
		{
			name:       "InsertUniqueFact",
			args:       MemoryStoreArgs{FactText: "Unique fact"},
			emb:        testEmbeddingAt(2, 1.0),
			wantAction: "inserted",
			wantID:     2,
			wantRows:   []toolFactRow{seeded, {id: 2, text: "Unique fact", reinforceCount: 1, sourceAgent: "aerial"}},
		},
		{
			name:         "InsertWithTargetAgentAndStack",
			args:         MemoryStoreArgs{FactText: "Target agent fact", TargetAgent: "agent-alpha"},
			emb:          testEmbeddingAt(4, 1.0),
			handlerStack: "agent-beta",
			wantAction:   "inserted",
			wantID:       2,
			wantRows:     []toolFactRow{seeded, {id: 2, text: "Target agent fact", reinforceCount: 1, sourceAgent: "agent-alpha"}},
		},
		{
			name:         "InsertWithStackFallback",
			args:         MemoryStoreArgs{FactText: "Stack fallback fact"},
			emb:          testEmbeddingAt(5, 1.0),
			handlerStack: "agent-beta",
			wantAction:   "inserted",
			wantID:       2,
			wantRows:     []toolFactRow{seeded, {id: 2, text: "Stack fallback fact", reinforceCount: 1, sourceAgent: "agent-beta"}},
		},
		{
			name:      "InsertWithOllamaErrorFails",
			args:      MemoryStoreArgs{FactText: "Fact with error"},
			ollamaErr: errors.New("embed error"),
			wantErr:   true,
			wantRows:  []toolFactRow{seeded},
		},
		{
			name:       "SupersedeExistingFact",
			args:       MemoryStoreArgs{FactText: "Updated Fact", SupersedesID: 1},
			emb:        testEmbedding(1.0),
			wantAction: "updated",
			wantID:     1,
			wantRows:   []toolFactRow{{id: 1, text: "Updated Fact", reinforceCount: 2, sourceAgent: "aerial"}},
		},
		{
			name:     "SupersedeNonexistentFails",
			args:     MemoryStoreArgs{FactText: "Updated Fact", SupersedesID: 999999},
			emb:      testEmbedding(1.0),
			wantErr:  true,
			wantRows: []toolFactRow{seeded},
		},
		{
			name:     "SupersedeStoreError",
			args:     MemoryStoreArgs{FactText: "Updated Fact", SupersedesID: 1},
			emb:      testEmbedding(1.0),
			sabotage: sabotageUpdateFact,
			wantErr:  true,
			wantRows: []toolFactRow{seeded},
		},
		{
			name:     "EmptyFactTextFails",
			args:     MemoryStoreArgs{FactText: ""},
			wantErr:  true,
			wantRows: []toolFactRow{seeded},
		},
		{
			name:     "InsertStoreFails",
			args:     MemoryStoreArgs{FactText: "Failing fact"},
			emb:      testEmbeddingAt(3, 1.0),
			sabotage: sabotageInsertFact,
			wantErr:  true,
			wantRows: []toolFactRow{seeded},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := newTestDB(t)
			s := store.NewSQLStore(db)
			_, err := s.InsertFact(context.Background(), "Existing Fact", testEmbedding(1.0))
			require.NoError(t, err, "seed")
			execSQL(t, db, tc.sabotage)
			ollama := &MockOllamaClient{embedding: tc.emb, err: tc.ollamaErr}
			handler := NewToolHandler(&config.Config{Stack: tc.handlerStack}, s, ollama)
			out, err := handler.MemoryStore(context.Background(), tc.args)
			if tc.wantErr {
				require.Error(t, err, "MemoryStore()")
			} else {
				require.NoError(t, err, "MemoryStore()")
			}
			assert.Equal(t, tc.wantAction, out.Action, "out.Action")
			assert.Equal(t, tc.wantID, out.FactID, "out.FactID")
			assert.Equal(t, tc.wantRows, toolFactRows(t, db), "facts")
		})
	}
}

func TestToolHandler_MemoryStoreWithInput(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		input      FactInput
		wantAction string
		wantErr    bool
		wantRows   []toolFactRow
	}{
		{
			name:       "stamps custom source agent",
			input:      FactInput{FactText: "Durable fact preference for tea", SourceAgent: "agent-alpha"},
			wantAction: "inserted",
			wantRows:   []toolFactRow{{id: 1, text: "Durable fact preference for tea", reinforceCount: 1, sourceAgent: "agent-alpha"}},
		},
		{
			name:       "empty source agent defaults to aerial",
			input:      FactInput{FactText: "Durable fact preference for coffee", SourceAgent: ""},
			wantAction: "inserted",
			wantRows:   []toolFactRow{{id: 1, text: "Durable fact preference for coffee", reinforceCount: 1, sourceAgent: "aerial"}},
		},
		{
			name:    "empty fact text returns error",
			input:   FactInput{FactText: "   ", SourceAgent: "agent-beta"},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := newTestDB(t)
			ollama := &MockOllamaClient{embedding: testEmbedding(1.0)}
			handler := NewToolHandler(&config.Config{Stack: "agent-beta"}, store.NewSQLStore(db), ollama)
			out, err := handler.MemoryStoreWithInput(context.Background(), tc.input)
			if tc.wantErr {
				require.Error(t, err, "MemoryStoreWithInput()")
			} else {
				require.NoError(t, err, "MemoryStoreWithInput()")
			}
			assert.Equal(t, tc.wantAction, out.Action, "out.Action")
			assert.Equal(t, tc.wantRows, toolFactRows(t, db), "facts")
		})
	}
}

func TestToolHandler_MemoryStoreWithInput_HindsightHook(t *testing.T) {
	t.Parallel()
	type hookCall struct {
		factID         int64
		action         string
		factText       string
		sourceAgent    string
		sourceThreadID string
	}

	tests := []struct {
		name       string
		seedText   string
		seedEmbVal float32
		input      FactInput
		wantAction string
		wantErr    bool
		wantCalls  []hookCall
	}{
		{
			name:       "inserted invokes hook",
			input:      FactInput{FactText: "Prefers black tea in the morning", SourceAgent: "bot-b", SourceThreadID: "th-1"},
			wantAction: "inserted",
			wantCalls: []hookCall{
				{factID: 1, action: "inserted", factText: "Prefers black tea in the morning", sourceAgent: "bot-b", sourceThreadID: "th-1"},
			},
		},
		{
			name:       "updated via supersedes invokes hook",
			seedText:   "Original fact text for update test",
			seedEmbVal: 1.0,
			input:      FactInput{FactText: "Updated fact text for update test", SupersedesID: 1, SourceAgent: "bot-c", SourceThreadID: "th-2"},
			wantAction: "updated",
			wantCalls: []hookCall{
				{factID: 1, action: "updated", factText: "Updated fact text for update test", sourceAgent: "bot-c", sourceThreadID: "th-2"},
			},
		},
		{
			name:       "reinforced duplicate skips hook",
			seedText:   "Prefers black tea in the morning",
			seedEmbVal: 1.0,
			input:      FactInput{FactText: "Prefers black tea in the morning", SourceAgent: "bot-b", SourceThreadID: "th-3"},
			wantAction: "reinforced",
			wantCalls:  nil,
		},
		{
			name:      "missing supersedes target skips hook",
			input:     FactInput{FactText: "Replacement for missing fact id", SupersedesID: 99, SourceAgent: "bot-b"},
			wantErr:   true,
			wantCalls: nil,
		},
		{
			name:      "rejected admission skips hook",
			input:     FactInput{FactText: "too short", SourceAgent: "bot-b"},
			wantErr:   true,
			wantCalls: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := newTestDB(t)
			s := store.NewSQLStore(db)
			if tc.seedText != "" {
				_, err := s.InsertFact(t.Context(), tc.seedText, testEmbedding(tc.seedEmbVal), "aerial")
				require.NoError(t, err)
			}
			ollama := &MockOllamaClient{embedding: testEmbedding(1.0)}
			handler := NewToolHandler(&config.Config{Stack: "aerial"}, s, ollama)
			var calls []hookCall
			handler.SetHindsightStoreHook(func(_ context.Context, factID int64, action, factText, sourceAgent, sourceThreadID string) {
				calls = append(calls, hookCall{
					factID:         factID,
					action:         action,
					factText:       factText,
					sourceAgent:    sourceAgent,
					sourceThreadID: sourceThreadID,
				})
			})
			out, err := handler.MemoryStoreWithInput(t.Context(), tc.input)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tc.wantAction, out.Action)
			}
			assert.Equal(t, tc.wantCalls, calls)
		})
	}
}

func TestToolHandler_MemorySearch_HindsightCutover(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	queryEmb := testEmbedding(1.0)
	require.NoError(t, s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{{CanonicalName: "Alice", Kind: "person"}},
		Facts: []store.EntityFactUpsertInput{
			{EntityName: "Alice", FactText: "Alice loves Metropolis espresso", Embedding: queryEmb},
		},
	}))
	// Legacy fact should NOT be returned when hindsight.enabled is true.
	_, err := s.InsertFact(ctx, "Legacy postgres fact should not appear", queryEmb, "aerial")
	require.NoError(t, err)

	stub := &stubHindsightClient{
		recallResp: HindsightRecallResponse{
			Results: []HindsightRecallItem{
				{ID: "obs-1", Text: "Observation one about Metropolis", Type: "observation", DocumentID: "discord:aerial:th-1", OccurredAt: "2026-06-01T10:00:00Z", Tags: []string{"agent:aerial"}},
				{ID: "obs-blank", Text: "   ", Type: "observation"},
				{ID: "obs-2", Text: "Observation two about espresso", Type: "observation", DocumentID: "discord:aerial:th-2"},
				{ID: "obs-3", Text: "Observation three beyond limit", Type: "observation"},
			},
		},
	}
	handler := NewToolHandler(&config.Config{
		Stack: "aerial",
		Hindsight: config.HindsightConfig{
			Enabled: true,
			URL:     "http://hindsight.test:8888",
			BankID:  "aerial",
		},
	}, s, &MockOllamaClient{embedding: queryEmb})
	handler.SetHindsightClient(stub)

	out, err := handler.MemorySearch(ctx, MemorySearchArgs{Query: "Metropolis", Limit: 2})
	require.NoError(t, err)
	assert.Equal(t, "aerial", stub.lastBankID)
	require.Len(t, stub.recallCalls, 1)
	assert.Equal(t, []string{"observation"}, stub.recallCalls[0].Types)
	assert.Equal(t, 512, stub.recallCalls[0].MaxTokens)
	assert.Equal(t, []string{"Observation one about Metropolis", "Observation two about espresso"}, toolFactTexts(out.Facts))
	assert.Equal(t, 2, out.Count)
	assert.Equal(t, out.Facts[0].ID, stableHindsightFactID("obs-1", "Observation one about Metropolis"))
	assert.Equal(t, "aerial", out.Facts[0].SourceAgent)
	require.NotEmpty(t, out.EntityFacts)
	assert.Equal(t, "Alice loves Metropolis espresso", out.EntityFacts[0].FactText)
	assert.Empty(t, out.Context)

	stub.recallErr = errors.New("hindsight unavailable")
	_, err = handler.MemorySearch(ctx, MemorySearchArgs{Query: "Metropolis", Limit: 2})
	require.ErrorContains(t, err, "failed to recall hindsight observations")
}

func TestToolHandler_MemoryStoreWithInput_HindsightDirect(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	stub := &stubHindsightClient{
		results: []HindsightRetainResult{{Kind: HindsightRetainOK, StatusCode: 200}},
	}
	handler := NewToolHandler(&config.Config{
		Stack: "aerial",
		Hindsight: config.HindsightConfig{
			Enabled: true,
			URL:     "http://hindsight.test:8888",
			BankID:  "aerial",
		},
	}, s, nil)
	handler.SetHindsightClient(stub)

	// Admission gate still rejects invalid text before hitting Hindsight.
	_, err := handler.MemoryStoreWithInput(ctx, FactInput{FactText: "short", SourceAgent: "aerial"})
	require.ErrorContains(t, err, "admission gate")
	assert.Empty(t, stub.calls)

	out, err := handler.MemoryStoreWithInput(ctx, FactInput{
		FactText:       "Alex prefers pour-over coffee on weekends",
		SourceAgent:    "aerial",
		SourceThreadID: "th-coffee",
	})
	require.NoError(t, err)
	assert.Equal(t, statusSuccess, out.Status)
	assert.Equal(t, "retained", out.Action)
	assert.Zero(t, out.FactID)
	require.Len(t, stub.calls, 1)
	req := stub.calls[0]
	assert.Equal(t, "aerial", req.BankID)
	assert.Equal(t, hindsightSourceMemoryStore, req.Source)
	assert.True(t, len(req.DocumentID) > len(hindsightDirectDocPrefix) && req.DocumentID[:len(hindsightDirectDocPrefix)] == hindsightDirectDocPrefix, "docID=%q", req.DocumentID)
	assert.Equal(t, req.DocumentID, req.Items[0].DocumentID)
	assert.NotContains(t, req.DocumentID, hindsightMemoryStoreDocPrefix)

	// Verify HindsightRetainService staleness guard never drops direct retains.
	drop, guardErr := shouldDropStaleMemoryStoreRetain(ctx, s, req.Source, req.BankID, req)
	require.NoError(t, guardErr)
	assert.False(t, drop)

	// Verify zero legacy Postgres facts rows were written.
	assert.Empty(t, toolFactRows(t, db))

	// Rate-limited retain returns an explicit error instead of claiming success.
	stubRate := &stubHindsightClient{
		results: []HindsightRetainResult{{Kind: HindsightRetainRateLimited, StatusCode: 429, Message: "slow down"}},
	}
	handler.SetHindsightClient(stubRate)
	_, err = handler.MemoryStoreWithInput(ctx, FactInput{FactText: "Alex likes cold brew in summer", SourceAgent: "aerial"})
	require.ErrorContains(t, err, "rate_limited")

	// SupersedesID is forwarded as a direct retain with explanatory message.
	stubUpd := &stubHindsightClient{
		results: []HindsightRetainResult{{Kind: HindsightRetainOK, StatusCode: 200}},
	}
	handler.SetHindsightClient(stubUpd)
	updOut, err := handler.MemoryStoreWithInput(ctx, FactInput{FactText: "Alex switched to espresso", SupersedesID: 42, SourceAgent: "aerial"})
	require.NoError(t, err)
	assert.Contains(t, updOut.Message, "supersedes_id is ignored")
}

func TestToolHandler_MemoryExplain_HindsightCutover(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	stub := &stubHindsightClient{
		recallResp: HindsightRecallResponse{
			Results: []HindsightRecallItem{
				{
					ID:         "obs-9",
					Text:       "User prefers dark mode",
					Type:       "observation",
					Context:    "Discord thread th-ui",
					DocumentID: "discord:aerial:th-ui",
					OccurredAt: "2026-06-03T15:00:00Z",
					Tags:       []string{"source:discord", "agent:aerial"},
					Entities:   []string{"User"},
				},
			},
		},
	}
	handler := NewToolHandler(&config.Config{
		Stack: "aerial",
		Hindsight: config.HindsightConfig{
			Enabled: true,
			URL:     "http://hindsight.test:8888",
			BankID:  "aerial",
		},
	}, nil, nil)
	handler.SetHindsightClient(stub)

	// Legacy integer fact_id returns clear unsupported notice.
	_, err := handler.MemoryExplain(ctx, MemoryExplainArgs{FactID: 42})
	require.ErrorContains(t, err, "not supported when Hindsight memory is enabled")

	// Query-based explain returns observation provenance.
	out, err := handler.MemoryExplain(ctx, MemoryExplainArgs{Query: "dark mode"})
	require.NoError(t, err)
	assert.Equal(t, "User prefers dark mode", out.Fact.FactText)
	assert.Equal(t, "obs-9", out.HindsightID)
	assert.Equal(t, "observation", out.ObservationType)
	assert.Equal(t, "Discord thread th-ui", out.Context)
	assert.Equal(t, "discord:aerial:th-ui", out.DocumentID)
	assert.Equal(t, []string{"source:discord", "agent:aerial"}, out.Tags)
	assert.Equal(t, []string{"User"}, out.Entities)

	// Empty recall returns ErrFactNotFound.
	stub.recallResp = HindsightRecallResponse{}
	_, err = handler.MemoryExplain(ctx, MemoryExplainArgs{Query: "missing"})
	require.ErrorIs(t, err, store.ErrFactNotFound)
}

func TestToolHandler_GetFacts_HindsightCutover(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	stub := &stubHindsightClient{
		listResp: HindsightListMemoriesResponse{
			Items: []HindsightMemoryItem{
				{
					ID:         "obs-10",
					Text:       "Runs k3s cluster",
					Type:       "observation",
					CreatedAt:  "2026-06-04T12:00:00Z",
					DocumentID: "discord:aerial:th-10",
					Tags:       []string{"agent:aerial"},
				},
			},
			Total: 17,
		},
	}
	handler := NewToolHandler(&config.Config{
		Stack: "aerial",
		Hindsight: config.HindsightConfig{
			Enabled: true,
			URL:     "http://hindsight.test:8888",
			BankID:  "aerial",
		},
	}, nil, nil)
	handler.SetHindsightClient(stub)

	res, err := handler.GetFacts(ctx, store.FactsFilter{Query: "k3s", Limit: 5, Offset: 10})
	require.NoError(t, err)
	assert.Equal(t, "aerial", stub.lastListBank)
	require.Len(t, stub.listCalls, 1)
	assert.Equal(t, HindsightListMemoriesRequest{Type: "observation", Query: "k3s", Limit: 5, Offset: 10}, stub.listCalls[0])
	assert.Equal(t, 17, res.Total)
	assert.Equal(t, 5, res.Limit)
	assert.Equal(t, 10, res.Offset)
	assert.Equal(t, "ok", res.Status)
	require.Len(t, res.Facts, 1)
	assert.Equal(t, stableHindsightFactID("obs-10", "Runs k3s cluster"), res.Facts[0].ID)
	assert.Equal(t, "Runs k3s cluster", res.Facts[0].FactText)
	assert.Equal(t, "aerial", res.Facts[0].SourceAgent)

	// Default and max limit clamping + negative offset.
	_, err = handler.GetFacts(ctx, store.FactsFilter{Limit: 0, Offset: -5})
	require.NoError(t, err)
	assert.Equal(t, HindsightListMemoriesRequest{Type: "observation", Limit: hindsightDefaultListLimit, Offset: 0}, stub.listCalls[1])
	_, err = handler.GetFacts(ctx, store.FactsFilter{Limit: 5000})
	require.NoError(t, err)
	assert.Equal(t, HindsightListMemoriesRequest{Type: "observation", Limit: hindsightMaxListLimit, Offset: 0}, stub.listCalls[2])
}

func TestToolHandler_HindsightHelpersAndGuards(t *testing.T) {
	t.Parallel()
	// Hot-reloaded hindsight.url redirects an injected HTTPHindsightClient to the new upstream.
	var hitsA, hitsB atomic.Int64
	srvA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hitsA.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"items":[],"total":0}`))
	}))
	defer srvA.Close()
	srvB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hitsB.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"items":[{"id":"obs-b","text":"From B","type":"observation","created_at":"2026-06-05T00:00:00Z"}],"total":1}`))
	}))
	defer srvB.Close()

	cfgPath := filepath.Join(t.TempDir(), "coven.yaml")
	require.NoError(t, os.WriteFile(cfgPath, []byte("hindsight:\n  enabled: true\n  url: '"+srvB.URL+"'\n  bank_id: 'aerial'\n"), 0o600))
	reloading := NewToolHandler(&config.Config{
		Stack:      "aerial",
		ConfigPath: cfgPath,
		Hindsight: config.HindsightConfig{
			Enabled: true,
			URL:     srvA.URL,
			BankID:  "aerial",
		},
	}, nil, nil)
	reloading.SetHindsightClient(NewHindsightClient(srvA.URL, srvB.Client()))
	res, err := reloading.GetFacts(t.Context(), store.FactsFilter{Limit: 10})
	require.NoError(t, err)
	assert.Zero(t, hitsA.Load())
	assert.Equal(t, int64(1), hitsB.Load())
	require.Len(t, res.Facts, 1)
	assert.Equal(t, "aerial", res.Facts[0].SourceAgent)

	// Direct retain transport error and explain recall error.
	stubErr := &stubHindsightClient{
		errs:      []error{errors.New("network error")},
		recallErr: errors.New("recall boom"),
	}
	errHandler := NewToolHandler(&config.Config{Hindsight: config.HindsightConfig{Enabled: true, URL: "http://hindsight.test:8888", BankID: "aerial"}}, nil, nil)
	errHandler.SetHindsightClient(stubErr)
	_, err = errHandler.MemoryStoreWithInput(t.Context(), FactInput{FactText: "Valid durable fact for error test"})
	require.ErrorContains(t, err, "failed to retain memory directly")
	_, err = errHandler.MemoryExplain(t.Context(), MemoryExplainArgs{Query: "test"})
	require.ErrorContains(t, err, "failed to recall hindsight observations")

	// Pure helper edge cases.
	assert.Zero(t, stableHindsightFactID("", "   "))
	assert.Equal(t, stableHindsightFactID("fallback-text", ""), stableHindsightFactID("", "fallback-text"))
	assert.True(t, parseHindsightTime("", "not-a-time").IsZero())
	assert.Equal(t, "2026-06-01T12:00:00Z", parseHindsightTime("2026-06-01T12:00:00Z").UTC().Format("2006-01-02T15:04:05Z"))
	assert.Equal(t, "aerial", extractAgentFromHindsightTags([]string{"source:discord"}, "aerial"))
	assert.Equal(t, "miorine", extractAgentFromHindsightTags([]string{"agent:miorine"}, "aerial"))
}

type multiBankHindsightStub struct {
	recallByBank map[string]HindsightRecallResponse
	listByBank   map[string]HindsightListMemoriesResponse
	recallBanks  []string
	listBanks    []string
}

func (*multiBankHindsightStub) Retain(context.Context, string, HindsightRetainRequest) (HindsightRetainResult, error) {
	return HindsightRetainResult{Kind: HindsightRetainOK}, nil
}

func (m *multiBankHindsightStub) Recall(_ context.Context, bankID string, _ HindsightRecallRequest) (HindsightRecallResponse, error) {
	m.recallBanks = append(m.recallBanks, bankID)
	return m.recallByBank[bankID], nil
}

func (m *multiBankHindsightStub) ListMemories(_ context.Context, bankID string, _ HindsightListMemoriesRequest) (HindsightListMemoriesResponse, error) {
	m.listBanks = append(m.listBanks, bankID)
	return m.listByBank[bankID], nil
}

func (*multiBankHindsightStub) Stats(context.Context, string) (HindsightBankStats, error) {
	return HindsightBankStats{}, nil
}

func TestToolHandler_HindsightMultiBankReadAndMatchEntities(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	emb := testEmbedding(1.0)
	// Legacy fact must NEVER leak into MatchEntities when Hindsight is enabled.
	_, err := s.InsertFact(ctx, "Stale legacy fact about deployments", emb, "aerial")
	require.NoError(t, err)

	stub := &multiBankHindsightStub{
		recallByBank: map[string]HindsightRecallResponse{
			"aerial": {Results: []HindsightRecallItem{
				{ID: "obs-shared", Text: "Shared observation", Type: "observation", Scores: &HindsightRecallScores{Final: 0.70}},
				{ID: "obs-p", Text: "Personal observation", Type: "observation", Scores: &HindsightRecallScores{Final: 0.80}},
			}},
			"aerial-eng": {Results: []HindsightRecallItem{
				{ID: "obs-shared", Text: "Shared observation", Type: "observation", Scores: &HindsightRecallScores{Final: 0.92}},
				{ID: "obs-e", Text: "Engineering deploy rule", Type: "observation", Scores: &HindsightRecallScores{Final: 0.95}},
			}},
		},
		listByBank: map[string]HindsightListMemoriesResponse{
			"aerial": {Total: 2, Items: []HindsightMemoryItem{
				{ID: "obs-shared", Text: "Shared observation", CreatedAt: "2026-06-01T00:00:00Z"},
				{ID: "obs-p", Text: "Personal observation", CreatedAt: "2026-06-03T00:00:00Z"},
			}},
			"aerial-eng": {Total: 2, Items: []HindsightMemoryItem{
				{ID: "obs-shared", Text: "Shared observation", CreatedAt: "2026-06-01T00:00:00Z"},
				{ID: "obs-e", Text: "Engineering deploy rule", CreatedAt: "2026-06-04T00:00:00Z"},
			}},
		},
	}
	handler := NewToolHandler(&config.Config{
		Stack: "aerial",
		Hindsight: config.HindsightConfig{
			Enabled:           true,
			URL:               "http://hindsight.test:8888",
			BankID:            "aerial",
			EngineeringBankID: "aerial-eng",
			MinScore:          0.85,
		},
	}, s, &MockOllamaClient{embedding: emb})
	handler.SetHindsightClient(stub)

	searchOut, err := handler.MemorySearch(ctx, MemorySearchArgs{Query: "deploy rule", Limit: 5})
	require.NoError(t, err)
	assert.Equal(t, []string{"aerial", "aerial-eng"}, stub.recallBanks)
	assert.Equal(t, []string{"Engineering deploy rule", "Shared observation", "Personal observation"}, toolFactTexts(searchOut.Facts))
	assert.Equal(t, "aerial", searchOut.Facts[0].SourceAgent)

	listOut, err := handler.GetFacts(ctx, store.FactsFilter{Limit: 2, Offset: 0})
	require.NoError(t, err)
	assert.Equal(t, []string{"aerial", "aerial-eng"}, stub.listBanks)
	assert.Equal(t, 3, listOut.Total)
	assert.Equal(t, []string{"Engineering deploy rule", "Personal observation"}, toolFactTexts(listOut.Facts))

	explainOut, err := handler.MemoryExplain(ctx, MemoryExplainArgs{Query: "deploy rule"})
	require.NoError(t, err)
	assert.Equal(t, "Engineering deploy rule", explainOut.Fact.FactText)

	matchOut, err := handler.MatchEntities(ctx, "what are our deployment rules for services today", true, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, 2, matchOut.MemoryCount)
	assert.Contains(t, matchOut.MemoryContext, "Engineering deploy rule")
	assert.Contains(t, matchOut.MemoryContext, "Shared observation")
	assert.NotContains(t, matchOut.MemoryContext, "Personal observation")
	assert.NotContains(t, matchOut.MemoryContext, "Stale legacy fact")
}

func TestToolHandler_MatchEntities_HindsightMinScoreReload(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	cfgPath := filepath.Join(t.TempDir(), "coven.yaml")
	writeCfg := func(minScore string) {
		body := "hindsight:\n  enabled: true\n  url: http://hindsight.test:8888\n  bank_id: aerial\n"
		if minScore != "" {
			body += "  min_score: " + minScore + "\n"
		}
		require.NoError(t, os.WriteFile(cfgPath, []byte(body), 0o644))
	}
	stub := &stubHindsightClient{
		recallResp: HindsightRecallResponse{
			Results: []HindsightRecallItem{
				{ID: "obs-high", Text: "High score observation", Type: "observation", Scores: &HindsightRecallScores{Final: 0.90}},
				{ID: "obs-mid", Text: "Mid score observation", Type: "observation", Scores: &HindsightRecallScores{Final: 0.70}},
				{ID: "obs-low", Text: "Low score observation", Type: "observation", Scores: &HindsightRecallScores{Final: 0.60}},
				{ID: "obs-nil", Text: "Unscored observation", Type: "observation"},
			},
		},
	}
	writeCfg("0.85")
	handler := NewToolHandler(&config.Config{
		Stack:      "aerial",
		ConfigPath: cfgPath,
		Hindsight: config.HindsightConfig{
			Enabled:  true,
			URL:      "http://hindsight.test:8888",
			BankID:   "aerial",
			MinScore: 0.85,
		},
	}, s, nil)
	handler.SetHindsightClient(stub)

	query := "what are our deployment rules for services today"

	// At 0.85 only the 0.90 item passes pre-turn recall, while explicit memory_search stays unfiltered.
	matchHigh, err := handler.MatchEntities(ctx, query, true, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, matchHigh.MemoryCount)
	assert.Contains(t, matchHigh.MemoryContext, "High score observation")
	assert.NotContains(t, matchHigh.MemoryContext, "Mid score observation")
	assert.NotContains(t, matchHigh.MemoryContext, "Unscored observation")

	searchOut, err := handler.MemorySearch(ctx, MemorySearchArgs{Query: "deploy rule", Limit: 10})
	require.NoError(t, err)
	assert.Equal(t, []string{"High score observation", "Mid score observation", "Low score observation", "Unscored observation"}, toolFactTexts(searchOut.Facts))

	// Lowering min_score to 0.65 via hot reload admits 0.70 while excluding 0.60 and nil scores.
	writeCfg("0.65")
	matchMid, err := handler.MatchEntities(ctx, query, true, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, 2, matchMid.MemoryCount)
	assert.Contains(t, matchMid.MemoryContext, "High score observation")
	assert.Contains(t, matchMid.MemoryContext, "Mid score observation")
	assert.NotContains(t, matchMid.MemoryContext, "Low score observation")
	assert.NotContains(t, matchMid.MemoryContext, "Unscored observation")

	// Omitting min_score resets to 0 (unfiltered, matching eri's default).
	writeCfg("")
	matchAll, err := handler.MatchEntities(ctx, query, true, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, 4, matchAll.MemoryCount)
	assert.Contains(t, matchAll.MemoryContext, "Unscored observation")
}

func TestToolHandler_MatchEntities_HindsightTimeoutFailsOpen(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	require.NoError(t, s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{{CanonicalName: "Alice", Kind: "person", Summary: "Lead engineer"}},
	}))
	release := make(chan struct{})
	hanging := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer hanging.Close()
	defer close(release)

	handler := NewToolHandler(&config.Config{
		Stack: "aerial",
		Hindsight: config.HindsightConfig{
			Enabled: true,
			URL:     hanging.URL,
			BankID:  "aerial",
		},
	}, s, nil)
	handler.SetHindsightClient(NewHindsightClient(hanging.URL, hanging.Client()))

	start := time.Now()
	out, err := handler.MatchEntities(ctx, "Alice asked about our deployment schedule next week", true, nil, nil)
	elapsed := time.Since(start)
	require.NoError(t, err)
	assert.Less(t, elapsed, 5*time.Second, "pre-turn recall must time out well below eri's 10s deadline")
	assert.Contains(t, out.Context, "Alice")
	assert.Empty(t, out.MemoryContext)
	assert.Zero(t, out.MemoryCount)
}

type pagedBankStub struct {
	banks map[string][]HindsightMemoryItem
}

func (*pagedBankStub) Retain(context.Context, string, HindsightRetainRequest) (HindsightRetainResult, error) {
	return HindsightRetainResult{Kind: HindsightRetainOK}, nil
}

func (*pagedBankStub) Recall(context.Context, string, HindsightRecallRequest) (HindsightRecallResponse, error) {
	return HindsightRecallResponse{}, nil
}

func (p *pagedBankStub) ListMemories(_ context.Context, bankID string, req HindsightListMemoriesRequest) (HindsightListMemoriesResponse, error) {
	all := p.banks[bankID]
	if req.Offset >= len(all) {
		return HindsightListMemoriesResponse{Total: len(all)}, nil
	}
	end := min(req.Offset+req.Limit, len(all))
	return HindsightListMemoriesResponse{Items: all[req.Offset:end], Total: len(all)}, nil
}

func (*pagedBankStub) Stats(context.Context, string) (HindsightBankStats, error) {
	return HindsightBankStats{}, nil
}

func TestToolHandler_MultiBankListMemories_DeepPagination(t *testing.T) {
	t.Parallel()
	const perBank = 1050
	base := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	personal := make([]HindsightMemoryItem, perBank)
	eng := make([]HindsightMemoryItem, perBank)
	for i := range perBank {
		personal[i] = HindsightMemoryItem{
			ID:        fmt.Sprintf("p-%04d", i),
			Text:      fmt.Sprintf("Personal %04d", i),
			CreatedAt: base.Add(time.Duration(perBank*2-i*2) * time.Minute).Format(time.RFC3339),
		}
		eng[i] = HindsightMemoryItem{
			ID:        fmt.Sprintf("e-%04d", i),
			Text:      fmt.Sprintf("Eng %04d", i),
			CreatedAt: base.Add(time.Duration(perBank*2-i*2-1) * time.Minute).Format(time.RFC3339),
		}
	}
	handler := NewToolHandler(&config.Config{
		Stack: "aerial",
		Hindsight: config.HindsightConfig{
			Enabled:           true,
			URL:               "http://hindsight.test:8888",
			BankID:            "aerial",
			EngineeringBankID: "aerial-eng",
		},
	}, nil, nil)
	handler.SetHindsightClient(&pagedBankStub{banks: map[string][]HindsightMemoryItem{
		"aerial":     personal,
		"aerial-eng": eng,
	}})

	// Deep page crossing 2000 items must still return exact merged items without dropping past 1000.
	page, err := handler.GetFacts(t.Context(), store.FactsFilter{Offset: 2096, Limit: 4})
	require.NoError(t, err)
	assert.Equal(t, perBank*2, page.Total)
	assert.Equal(t, []string{"Personal 1048", "Eng 1048", "Personal 1049", "Eng 1049"}, toolFactTexts(page.Facts))
}
