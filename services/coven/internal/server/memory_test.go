package server

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
)

// --- Test Fixtures & Mocks ---

type MockOllamaClient struct {
	embedding []float32
	err       error
	lastText  string
}

func (m *MockOllamaClient) GenerateEmbedding(ctx context.Context, text string, isQuery bool, maxRetries int) ([]float32, error) {
	m.lastText = text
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
			if diff := got - tc.wantNear; diff > 1e-4 || diff < -1e-4 {
				t.Errorf("CosineSimilarity() = %f, want ~%f", got, tc.wantNear)
			}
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
			candidates: []store.ScoredFactWithEmbedding{cand1, cand2},
			lambda:     -1.0,
			limit:      2,
			wantCount:  2,
			wantFirst:  1,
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
			if len(got) != tc.wantCount {
				t.Fatalf("MMRSelect() returned %d facts, want %d", len(got), tc.wantCount)
			}
			if tc.wantCount > 0 && tc.wantFirst > 0 && got[0].Fact.ID != tc.wantFirst {
				t.Errorf("MMRSelect()[0].Fact.ID = %d, want %d", got[0].Fact.ID, tc.wantFirst)
			}
			if tc.wantCount > 1 && tc.wantSecond > 0 && got[1].Fact.ID != tc.wantSecond {
				t.Errorf("MMRSelect()[1].Fact.ID = %d, want %d", got[1].Fact.ID, tc.wantSecond)
			}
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
	if err != nil {
		t.Fatalf("query facts: %v", err)
	}
	defer rows.Close()
	var got []toolFactRow
	for rows.Next() {
		var r toolFactRow
		if err := rows.Scan(&r.id, &r.text, &r.reinforceCount, &r.sourceAgent); err != nil {
			t.Fatalf("scan facts: %v", err)
		}
		got = append(got, r)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("read facts: %v", err)
	}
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
	// Seeded facts: "User lives in Metropolis" (dim 0) and "User works in tech"
	// (dim 1); the query embedding is dim 0. Real hybrid RRF (k=10, 0.70 dense /
	// 0.30 sparse, x10) at reinforce_count 1 and age ~0:
	//   query "Metropolis": Metropolis = (0.70/11 + 0.30/11)*10*1.035 ≈ 0.94, tech = 0.70/12*10*1.035 ≈ 0.60.
	//   query "tech":       tech = (0.70/12 + 0.30/11)*10*1.035 ≈ 0.89, Metropolis = 0.70/11*10*1.035 ≈ 0.66.
	// Both clear the 0.20 floor, so the FTS hit decides the order.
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
			if _, err := s.InsertFact(context.Background(), "User lives in Metropolis", testEmbedding(1.0)); err != nil {
				t.Fatalf("seed: %v", err)
			}
			if _, err := s.InsertFact(context.Background(), "User works in tech", testEmbeddingAt(1, 1.0)); err != nil {
				t.Fatalf("seed: %v", err)
			}
			execSQL(t, db, tc.sabotage)
			ollama := &MockOllamaClient{embedding: testEmbedding(1.0), err: tc.ollamaErr}
			handler := NewToolHandler(&config.Config{}, s, ollama)
			out, err := handler.MemorySearch(context.Background(), tc.args)
			if (err != nil) != tc.wantErr {
				t.Fatalf("MemorySearch() err = %v, wantErr = %v", err, tc.wantErr)
			}
			if tc.wantErr {
				return
			}
			if got := toolFactTexts(out.Facts); !slices.Equal(got, tc.wantFacts) {
				t.Errorf("facts = %q, want %q", got, tc.wantFacts)
			}
			if out.Count != len(tc.wantFacts) {
				t.Errorf("out.Count = %d, want %d", out.Count, len(tc.wantFacts))
			}
			if out.Context != "" {
				t.Errorf("expected empty out.Context on MemorySearchOutput, got %q", out.Context)
			}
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
	if _, err := s.InsertFact(context.Background(), "User lives in Metropolis", testEmbedding(1.0)); err != nil {
		t.Fatalf("seed 1: %v", err)
	}
	if _, err := s.InsertFact(context.Background(), "User owns a home", emb2); err != nil {
		t.Fatalf("seed 2: %v", err)
	}
	if _, err := s.InsertFact(context.Background(), "User likes hiking", testEmbeddingAt(2, 1.0)); err != nil {
		t.Fatalf("seed 3: %v", err)
	}
	if _, err := s.InsertFact(context.Background(), "User plays chess", testEmbedding(-1.0)); err != nil {
		t.Fatalf("seed 4: %v", err)
	}
	handler := NewToolHandler(&config.Config{}, s, &MockOllamaClient{embedding: testEmbedding(1.0)})
	out, err := handler.MemorySearch(context.Background(), MemorySearchArgs{Query: "Metropolis", Limit: 2})
	if err != nil {
		t.Fatalf("MemorySearch() err = %v", err)
	}
	want := []string{"User lives in Metropolis", "User owns a home"}
	if got := toolFactTexts(out.Facts); !slices.Equal(got, want) {
		t.Errorf("facts = %q, want %q", got, want)
	}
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
			if _, err := s.InsertFact(context.Background(), "Existing Fact", testEmbedding(1.0)); err != nil {
				t.Fatalf("seed: %v", err)
			}
			execSQL(t, db, tc.sabotage)
			ollama := &MockOllamaClient{embedding: tc.emb, err: tc.ollamaErr}
			handler := NewToolHandler(&config.Config{Stack: tc.handlerStack}, s, ollama)
			out, err := handler.MemoryStore(context.Background(), tc.args)
			if (err != nil) != tc.wantErr {
				t.Fatalf("MemoryStore() err = %v, wantErr = %v", err, tc.wantErr)
			}
			if out.Action != tc.wantAction {
				t.Errorf("out.Action = %q, want %q", out.Action, tc.wantAction)
			}
			if out.FactID != tc.wantID {
				t.Errorf("out.FactID = %d, want %d", out.FactID, tc.wantID)
			}
			if got := toolFactRows(t, db); !slices.Equal(got, tc.wantRows) {
				t.Errorf("facts = %+v, want %+v", got, tc.wantRows)
			}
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
			if (err != nil) != tc.wantErr {
				t.Fatalf("MemoryStoreWithInput() err = %v, wantErr = %v", err, tc.wantErr)
			}
			if out.Action != tc.wantAction {
				t.Errorf("out.Action = %q, want %q", out.Action, tc.wantAction)
			}
			if got := toolFactRows(t, db); !slices.Equal(got, tc.wantRows) {
				t.Errorf("facts = %+v, want %+v", got, tc.wantRows)
			}
		})
	}
}
