package server

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/services/coven/internal/store"
)

func vec384AtAngle(deg float64) []float32 {
	v := make([]float32, store.ExpectedEmbeddingDim)
	rad := deg * math.Pi / 180.0
	v[0] = float32(math.Cos(rad))
	v[1] = float32(math.Sin(rad))
	return v
}

type entityFactMergeCall struct {
	keepID          int64
	dropIDs         []int64
	mergedText      string
	mergedEmbedding []float32
}

type mockEntityFactStore struct {
	store.Store

	unembedded       []store.EntityFact
	unembeddedErr    error
	updateEmbErr     error
	updateEmbLog     []int64
	embedded         []store.ScoredEntityFactWithEmbedding
	embeddedErr      error
	mergeErr         error
	mergeLog         []entityFactMergeCall
	watermarkAt      *time.Time
	watermarkRead    int
	watermarkErr     error
	watermarkWrites  int
	watermarkMaxID   int64
	watermarkWriteEr error
}

func (m *mockEntityFactStore) ListUnembeddedEntityFacts(_ context.Context, _ int) ([]store.EntityFact, error) {
	if m.unembeddedErr != nil {
		return nil, m.unembeddedErr
	}
	return m.unembedded, nil
}

func (m *mockEntityFactStore) UpdateEntityFactEmbedding(_ context.Context, id int64, _ []float32) error {
	m.updateEmbLog = append(m.updateEmbLog, id)
	if m.updateEmbErr != nil {
		return m.updateEmbErr
	}
	return nil
}

func (m *mockEntityFactStore) ListEntityFactsWithEmbeddings(_ context.Context) ([]store.ScoredEntityFactWithEmbedding, error) {
	if m.embeddedErr != nil {
		return nil, m.embeddedErr
	}
	return m.embedded, nil
}

func (m *mockEntityFactStore) MergeDuplicateEntityFacts(_ context.Context, keepID int64, dropIDs []int64, mergedText string, mergedEmbedding []float32) error {
	if m.mergeErr != nil {
		return m.mergeErr
	}
	cp := make([]int64, len(dropIDs))
	copy(cp, dropIDs)
	m.mergeLog = append(m.mergeLog, entityFactMergeCall{
		keepID:          keepID,
		dropIDs:         cp,
		mergedText:      mergedText,
		mergedEmbedding: mergedEmbedding,
	})
	return nil
}

func (m *mockEntityFactStore) GetConversationFactWatermark(_ context.Context, _ string, _ ...string) (int64, *time.Time, error) {
	m.watermarkRead++
	if m.watermarkErr != nil {
		return 0, nil, m.watermarkErr
	}
	return m.watermarkMaxID, m.watermarkAt, nil
}

func (m *mockEntityFactStore) UpdateConversationFactWatermark(_ context.Context, _ string, maxRowID int64, _ ...string) error {
	m.watermarkWrites++
	m.watermarkMaxID = maxRowID
	if m.watermarkWriteEr != nil {
		return m.watermarkWriteEr
	}
	now := time.Now().UTC()
	m.watermarkAt = &now
	return nil
}

func TestConsolidateEntityFacts_NilGuards(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	st := &mockEntityFactStore{}
	ollama := &mockEdgeOllama{vectors: map[string][]float32{}}
	llm := func(_ context.Context, _ string) (string, error) { return `{"facts":[]}`, nil }

	n, err := ConsolidateEntityFacts(ctx, nil, ollama, llm)
	require.NoError(t, err)
	assert.Zero(t, n)

	n, err = ConsolidateEntityFacts(ctx, st, nil, llm)
	require.NoError(t, err)
	assert.Zero(t, n)

	// Nil LLM still runs embedding backfill, skips merges, and does not advance watermark.
	st.unembedded = []store.EntityFact{{ID: 7, EntityID: 1, FactText: "fact seven"}}
	ollama.vectors["fact seven"] = vec384AtAngle(0)
	n, err = ConsolidateEntityFacts(ctx, st, ollama, nil)
	require.NoError(t, err)
	assert.Zero(t, n)
	assert.Equal(t, []int64{7}, st.updateEmbLog)
	assert.Zero(t, st.watermarkWrites)
}

func TestConsolidateEntityFacts_BackfillAndMergeRealDB(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	sqlStore := store.NewSQLStore(db)

	require.NoError(t, sqlStore.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{
			{CanonicalName: "Jordan", Kind: "person"},
			{CanonicalName: "Taylor", Kind: "person"},
		},
		Facts: []store.EntityFactUpsertInput{
			{EntityName: "Jordan", FactText: "Jordan prefers pour-over coffee in the morning."},
			{EntityName: "Jordan", FactText: "Jordan likes pour-over coffee every morning."},
			{EntityName: "Jordan", FactText: "Jordan runs five miles on Saturdays."},
			{EntityName: "Taylor", FactText: "Taylor plays classical guitar."},
			{EntityName: "Taylor", FactText: "Taylor lives near the botanical garden."},
		},
	}))

	vectors := map[string][]float32{
		"Jordan prefers pour-over coffee in the morning.":     vec384AtAngle(0),
		"Jordan likes pour-over coffee every morning.":        vec384AtAngle(5),
		"Jordan runs five miles on Saturdays.":                vec384AtAngle(90),
		"Taylor plays classical guitar.":                      vec384AtAngle(180),
		"Taylor lives near the botanical garden.":             vec384AtAngle(185),
		"Jordan drinks pour-over coffee every morning.":       vec384AtAngle(2),
		"Jordan prefers espresso over drip coffee.":           vec384AtAngle(3),
		"Jordan always drinks pour-over coffee each morning.": vec384AtAngle(1),
	}
	ollama := &mockEdgeOllama{vectors: vectors}

	var llmCalls atomic.Int32
	var seenKeys []string
	llm := func(callCtx context.Context, prompt string) (string, error) {
		llmCalls.Add(1)
		seenKeys = append(seenKeys, eriwire.LLMKeyFrom(callCtx))
		if strings.Contains(prompt, "Jordan") {
			return `{"facts":[{"fact_text":"Jordan drinks pour-over coffee every morning."}]}`, nil
		}
		// Distinct sub-topics for Taylor stay separate.
		return `{"facts":[]}`, nil
	}

	merged, err := ConsolidateEntityFacts(ctx, sqlStore, ollama, llm)
	require.NoError(t, err)
	assert.Equal(t, 1, merged)
	assert.Equal(t, int32(2), llmCalls.Load())
	for _, k := range seenKeys {
		assert.True(t, strings.HasPrefix(k, "coven:entity-facts:"), "unexpected key: %s", k)
		assert.Len(t, strings.TrimPrefix(k, "coven:entity-facts:"), 16)
	}

	unembedded, err := sqlStore.ListUnembeddedEntityFacts(ctx, 50)
	require.NoError(t, err)
	assert.Empty(t, unembedded)

	embedded, err := sqlStore.ListEntityFactsWithEmbeddings(ctx)
	require.NoError(t, err)
	assert.Len(t, embedded, 4)

	var jordanTexts []string
	for _, ef := range embedded {
		if ef.Fact.EntityName == "Jordan" {
			jordanTexts = append(jordanTexts, ef.Fact.FactText)
		}
	}
	assert.ElementsMatch(t, []string{
		"Jordan drinks pour-over coffee every morning.",
		"Jordan runs five miles on Saturdays.",
	}, jordanTexts)

	// Clean second run skips LLM calls thanks to watermark.
	llmCalls.Store(0)
	merged, err = ConsolidateEntityFacts(ctx, sqlStore, ollama, llm)
	require.NoError(t, err)
	assert.Zero(t, merged)
	assert.Zero(t, llmCalls.Load())

	// Adding one older-timestamped unembedded fact on Jordan backfills it and marks Jordan dirty
	// even though updated_at <= watermark.
	var jordanID int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT id FROM entities WHERE canonical_name = 'Jordan'`).Scan(&jordanID))
	_, err = db.ExecContext(ctx, `INSERT INTO entity_facts (entity_id, fact_text, source_thread_id, updated_at) VALUES ($1, $2, 'th-backfill', NOW() - INTERVAL '1 hour')`,
		jordanID, "Jordan always drinks pour-over coffee each morning.")
	require.NoError(t, err)

	llmCalls.Store(0)
	merged, err = ConsolidateEntityFacts(ctx, sqlStore, ollama, llm)
	require.NoError(t, err)
	assert.Equal(t, 1, merged)
	assert.Equal(t, int32(1), llmCalls.Load())

	// Force bypasses watermark even with no dirty entities.
	llmCalls.Store(0)
	merged, err = ConsolidateEntityFactsWithOptions(ctx, sqlStore, ollama, llm, true)
	require.NoError(t, err)
	assert.Zero(t, merged)
	assert.Equal(t, int32(1), llmCalls.Load()) // Only Taylor has a clique left.

	// Bumping updated_at on an already-embedded fact marks Taylor dirty without force.
	_, err = db.ExecContext(ctx, `UPDATE entity_facts SET updated_at = NOW() + INTERVAL '1 minute' WHERE entity_id = (SELECT id FROM entities WHERE canonical_name = 'Taylor')`)
	require.NoError(t, err)
	llmCalls.Store(0)
	merged, err = ConsolidateEntityFacts(ctx, sqlStore, ollama, llm)
	require.NoError(t, err)
	assert.Zero(t, merged)
	assert.Equal(t, int32(1), llmCalls.Load())
}

func TestConsolidateEntityFacts_CompleteLinkageAndMultiFactNoop(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	// Complete linkage boundary at 0.82:
	// (10,20): cos(10 deg) ~= 0.985 >= 0.82
	// (20,30): cos(25 deg) ~= 0.906 >= 0.82
	// (10,30): cos(35 deg) ~= 0.819 < 0.82
	// So {10, 20} clusters first, and 30 must NOT join the clique.
	st := &mockEntityFactStore{
		embedded: []store.ScoredEntityFactWithEmbedding{
			{Fact: store.EntityFact{ID: 10, EntityID: 1, EntityName: "Alex", FactText: "fact A"}, Embedding: vec384AtAngle(0)},
			{Fact: store.EntityFact{ID: 20, EntityID: 1, EntityName: "Alex", FactText: "fact B"}, Embedding: vec384AtAngle(10)},
			{Fact: store.EntityFact{ID: 30, EntityID: 1, EntityName: "Alex", FactText: "fact C"}, Embedding: vec384AtAngle(35)},
		},
	}
	ollama := &mockEdgeOllama{vectors: map[string][]float32{"merged": vec384AtAngle(10)}}

	var gotPrompt string
	llm := func(_ context.Context, prompt string) (string, error) {
		gotPrompt = prompt
		return `{"facts":[{"fact_text":"merged"}]}`, nil
	}

	merged, err := ConsolidateEntityFacts(ctx, st, ollama, llm)
	require.NoError(t, err)
	assert.Equal(t, 1, merged)
	assert.Contains(t, gotPrompt, "(ID: 10)")
	assert.Contains(t, gotPrompt, "(ID: 20)")
	assert.NotContains(t, gotPrompt, "(ID: 30)")
	require.Len(t, st.mergeLog, 1)
	assert.Equal(t, int64(20), st.mergeLog[0].keepID)
	assert.Equal(t, []int64{10}, st.mergeLog[0].dropIDs)
	assert.Equal(t, 1, st.watermarkWrites)

	// Returning 2 facts leaves the clique unmerged without error.
	stMulti := &mockEntityFactStore{
		embedded: st.embedded[:2],
	}
	merged, err = ConsolidateEntityFacts(ctx, stMulti, ollama, func(_ context.Context, _ string) (string, error) {
		return `{"facts":[{"fact_text":"one"},{"fact_text":"two"}]}`, nil
	})
	require.NoError(t, err)
	assert.Zero(t, merged)
	assert.Empty(t, stMulti.mergeLog)
	assert.Equal(t, 1, stMulti.watermarkWrites)
}

func TestConsolidateEntityFacts_BatchCapsPreventWatermarkAdvance(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	// 1. Full embed batch (200) prevents watermark advance.
	unembedded := make([]store.EntityFact, maxEntityFactEmbedBatch)
	vecs := make(map[string][]float32, maxEntityFactEmbedBatch)
	for i := range maxEntityFactEmbedBatch {
		text := fmt.Sprintf("unembedded fact %d", i)
		unembedded[i] = store.EntityFact{ID: int64(i + 1), EntityID: 1, FactText: text}
		vecs[text] = vec384AtAngle(0)
	}
	stEmbedCap := &mockEntityFactStore{unembedded: unembedded}
	_, err := ConsolidateEntityFacts(ctx, stEmbedCap, &mockEdgeOllama{vectors: vecs}, func(_ context.Context, _ string) (string, error) {
		return `{"facts":[]}`, nil
	})
	require.NoError(t, err)
	assert.Len(t, stEmbedCap.updateEmbLog, maxEntityFactEmbedBatch)
	assert.Zero(t, stEmbedCap.watermarkWrites)

	// 2. More than maxEntityFactMergeCliques (25) caps LLM calls and prevents watermark advance.
	embedded := make([]store.ScoredEntityFactWithEmbedding, 0, (maxEntityFactMergeCliques+2)*2)
	for e := range maxEntityFactMergeCliques + 2 {
		entityID := int64(e + 1)
		embedded = append(embedded,
			store.ScoredEntityFactWithEmbedding{Fact: store.EntityFact{ID: entityID*10 + 1, EntityID: entityID, EntityName: "E", FactText: "dup 1"}, Embedding: vec384AtAngle(0)},
			store.ScoredEntityFactWithEmbedding{Fact: store.EntityFact{ID: entityID*10 + 2, EntityID: entityID, EntityName: "E", FactText: "dup 2"}, Embedding: vec384AtAngle(1)},
		)
	}
	stCliqueCap := &mockEntityFactStore{embedded: embedded}
	var calls int
	_, err = ConsolidateEntityFacts(ctx, stCliqueCap, &mockEdgeOllama{vectors: map[string][]float32{}}, func(_ context.Context, _ string) (string, error) {
		calls++
		return `{"facts":[]}`, nil
	})
	require.NoError(t, err)
	assert.Equal(t, maxEntityFactMergeCliques, calls)
	assert.Zero(t, stCliqueCap.watermarkWrites)
}

func TestConsolidateEntityFacts_BackfillAndReadErrors(t *testing.T) {
	t.Parallel()

	pair := []store.ScoredEntityFactWithEmbedding{
		{Fact: store.EntityFact{ID: 1, EntityID: 1, EntityName: "A", FactText: "t1"}, Embedding: vec384AtAngle(0)},
		{Fact: store.EntityFact{ID: 2, EntityID: 1, EntityName: "A", FactText: "t2"}, Embedding: vec384AtAngle(1)},
	}

	t.Run("ListUnembeddedError", func(t *testing.T) {
		t.Parallel()
		st := &mockEntityFactStore{unembeddedErr: errors.New("db down")}
		_, err := ConsolidateEntityFacts(t.Context(), st, &mockEdgeOllama{}, func(_ context.Context, _ string) (string, error) { return `{"facts":[]}`, nil })
		require.ErrorContains(t, err, "failed to list unembedded entity facts")
	})

	t.Run("UpdateEmbeddingDBErrorFailsFast", func(t *testing.T) {
		t.Parallel()
		st := &mockEntityFactStore{
			unembedded:   []store.EntityFact{{ID: 1, EntityID: 1, FactText: "t1"}},
			updateEmbErr: errors.New("disk full"),
		}
		_, err := ConsolidateEntityFacts(t.Context(), st, &mockEdgeOllama{vectors: map[string][]float32{"t1": vec384AtAngle(0)}}, func(_ context.Context, _ string) (string, error) { return `{"facts":[]}`, nil })
		require.ErrorContains(t, err, "failed to update entity fact embedding")
	})

	t.Run("UpdateEmbeddingNotFoundSkipsWatermark", func(t *testing.T) {
		t.Parallel()
		st := &mockEntityFactStore{
			unembedded:   []store.EntityFact{{ID: 1, EntityID: 1, FactText: "t1"}},
			updateEmbErr: store.ErrFactNotFound,
		}
		_, err := ConsolidateEntityFacts(t.Context(), st, &mockEdgeOllama{vectors: map[string][]float32{"t1": vec384AtAngle(0)}}, func(_ context.Context, _ string) (string, error) { return `{"facts":[]}`, nil })
		require.NoError(t, err)
		assert.Zero(t, st.watermarkWrites)
	})

	t.Run("BackfillEmbedErrorAndWrongDimSkipWatermark", func(t *testing.T) {
		t.Parallel()
		st := &mockEntityFactStore{
			unembedded: []store.EntityFact{
				{ID: 1, EntityID: 1, FactText: "bad"},
				{ID: 2, EntityID: 1, FactText: "short"},
			},
		}
		ollama := &mockEdgeOllama{
			errOn:   "bad",
			vectors: map[string][]float32{"short": {1, 0, 0}},
		}
		_, err := ConsolidateEntityFacts(t.Context(), st, ollama, func(_ context.Context, _ string) (string, error) { return `{"facts":[]}`, nil })
		require.NoError(t, err)
		assert.Empty(t, st.updateEmbLog)
		assert.Zero(t, st.watermarkWrites)
	})

	t.Run("ListEmbeddedError", func(t *testing.T) {
		t.Parallel()
		st := &mockEntityFactStore{embeddedErr: errors.New("query failed")}
		_, err := ConsolidateEntityFacts(t.Context(), st, &mockEdgeOllama{}, func(_ context.Context, _ string) (string, error) { return `{"facts":[]}`, nil })
		require.ErrorContains(t, err, "failed to list entity facts with embeddings")
	})

	t.Run("WatermarkReadErrorEvaluatesAll", func(t *testing.T) {
		t.Parallel()
		st := &mockEntityFactStore{
			watermarkErr: errors.New("wm read error"),
			embedded:     pair,
		}
		var called bool
		_, err := ConsolidateEntityFacts(t.Context(), st, &mockEdgeOllama{}, func(_ context.Context, _ string) (string, error) {
			called = true
			return `{"facts":[]}`, nil
		})
		require.NoError(t, err)
		assert.True(t, called)
		assert.Equal(t, 1, st.watermarkWrites)
	})
}

func TestConsolidateEntityFacts_MergeErrorsAndCancellation(t *testing.T) {
	t.Parallel()

	pair := []store.ScoredEntityFactWithEmbedding{
		{Fact: store.EntityFact{ID: 1, EntityID: 1, EntityName: "A", FactText: "t1"}, Embedding: vec384AtAngle(0)},
		{Fact: store.EntityFact{ID: 2, EntityID: 1, EntityName: "A", FactText: "t2"}, Embedding: vec384AtAngle(1)},
	}

	t.Run("RateLimitReturnsImmediately", func(t *testing.T) {
		t.Parallel()
		st := &mockEntityFactStore{embedded: pair}
		_, err := ConsolidateEntityFacts(withDreamKeyAttempt(t.Context(), 2), st, &mockEdgeOllama{}, func(ctx context.Context, _ string) (string, error) {
			assert.True(t, strings.HasSuffix(eriwire.LLMKeyFrom(ctx), ":a3"))
			return "", fmt.Errorf("quota: %w", eriwire.ErrRateLimited)
		})
		require.ErrorIs(t, err, eriwire.ErrRateLimited)
		assert.Zero(t, st.watermarkWrites)
	})

	t.Run("LLMErrorAndBadJSONSkipWatermark", func(t *testing.T) {
		t.Parallel()
		st1 := &mockEntityFactStore{embedded: pair}
		_, err := ConsolidateEntityFacts(t.Context(), st1, &mockEdgeOllama{}, func(_ context.Context, _ string) (string, error) {
			return "", errors.New("upstream 500")
		})
		require.NoError(t, err)
		assert.Zero(t, st1.watermarkWrites)

		st2 := &mockEntityFactStore{embedded: pair}
		_, err = ConsolidateEntityFacts(t.Context(), st2, &mockEdgeOllama{}, func(_ context.Context, _ string) (string, error) {
			return "not json", nil
		})
		require.NoError(t, err)
		assert.Zero(t, st2.watermarkWrites)
	})

	t.Run("MergedEmbedFailureAndWrongDimSkipWatermark", func(t *testing.T) {
		t.Parallel()
		st1 := &mockEntityFactStore{embedded: pair}
		_, err := ConsolidateEntityFacts(t.Context(), st1, &mockEdgeOllama{errOn: "merged"}, func(_ context.Context, _ string) (string, error) {
			return `{"facts":[{"fact_text":"merged"}]}`, nil
		})
		require.NoError(t, err)
		assert.Empty(t, st1.mergeLog)
		assert.Zero(t, st1.watermarkWrites)

		st2 := &mockEntityFactStore{embedded: pair}
		_, err = ConsolidateEntityFacts(t.Context(), st2, &mockEdgeOllama{vectors: map[string][]float32{"merged": {1, 0}}}, func(_ context.Context, _ string) (string, error) {
			return `{"facts":[{"fact_text":"merged"}]}`, nil
		})
		require.NoError(t, err)
		assert.Empty(t, st2.mergeLog)
		assert.Zero(t, st2.watermarkWrites)
	})

	t.Run("MergeStoreErrorReturnsError", func(t *testing.T) {
		t.Parallel()
		st := &mockEntityFactStore{
			embedded: pair,
			mergeErr: errors.New("tx failed"),
		}
		_, err := ConsolidateEntityFacts(t.Context(), st, &mockEdgeOllama{vectors: map[string][]float32{"merged": vec384AtAngle(0)}}, func(_ context.Context, _ string) (string, error) {
			return `{"facts":[{"fact_text":"merged"}]}`, nil
		})
		require.ErrorContains(t, err, "failed to merge duplicate entity facts")
		assert.Zero(t, st.watermarkWrites)
	})

	t.Run("WatermarkWriteErrorIsNonFatal", func(t *testing.T) {
		t.Parallel()
		st := &mockEntityFactStore{
			embedded:         pair,
			watermarkWriteEr: errors.New("wm write failed"),
		}
		merged, err := ConsolidateEntityFacts(t.Context(), st, &mockEdgeOllama{vectors: map[string][]float32{"merged": vec384AtAngle(0)}}, func(_ context.Context, _ string) (string, error) {
			return `{"facts":[{"fact_text":"merged"}]}`, nil
		})
		require.NoError(t, err)
		assert.Equal(t, 1, merged)
		assert.Equal(t, 1, st.watermarkWrites)
	})

	t.Run("CancelledContextStopsBackfillAndMerge", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		st1 := &mockEntityFactStore{unembedded: []store.EntityFact{{ID: 1, EntityID: 1, FactText: "t1"}}}
		_, err := ConsolidateEntityFacts(ctx, st1, &mockEdgeOllama{}, func(_ context.Context, _ string) (string, error) { return `{"facts":[]}`, nil })
		require.ErrorIs(t, err, context.Canceled)

		st2 := &mockEntityFactStore{embedded: pair}
		_, err = ConsolidateEntityFacts(ctx, st2, &mockEdgeOllama{}, func(_ context.Context, _ string) (string, error) { return `{"facts":[]}`, nil })
		require.ErrorIs(t, err, context.Canceled)
	})
}

func TestParseEntityFactConsolidationResponse(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		raw     string
		want    []string
		wantErr bool
	}{
		{name: "Empty", raw: "", wantErr: true},
		{name: "NoJSON", raw: "plain text", wantErr: true},
		{name: "MalformedJSON", raw: `{"facts":[`, wantErr: true},
		{name: "EmptyFactsArray", raw: `{"facts":[]}`, want: []string{}},
		{name: "FencedAndTrimmed", raw: "```json\n{\"facts\":[{\"fact_text\":\"  kept fact  \"},{\"fact_text\":\"   \"}]}\n```", want: []string{"kept fact"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseEntityFactConsolidationResponse(tc.raw)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}
