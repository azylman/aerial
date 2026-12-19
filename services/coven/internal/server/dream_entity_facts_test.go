package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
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

func extractCliqueIDsFromPrompt(prompt string) []string {
	var ids []string
	for line := range strings.SplitSeq(prompt, "\n") {
		rest, ok := strings.CutPrefix(line, "Clique ")
		if !ok {
			continue
		}
		id, _, found := strings.Cut(rest, " (Entity:")
		if found && id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

func marshalBatchMerges(t *testing.T, merges []entityFactBatchMergeResult) string {
	t.Helper()
	if merges == nil {
		merges = []entityFactBatchMergeResult{}
	}
	raw, err := json.Marshal(entityFactBatchConsolidationLLMResponse{Merges: merges})
	require.NoError(t, err)
	return string(raw)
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
	applyMerge       bool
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
	return slices.Clone(m.embedded), nil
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
	if m.applyMerge {
		dropped := make(map[int64]bool, len(dropIDs))
		for _, id := range dropIDs {
			dropped[id] = true
		}
		next := make([]store.ScoredEntityFactWithEmbedding, 0, len(m.embedded))
		for _, ef := range m.embedded {
			if dropped[ef.Fact.ID] {
				continue
			}
			if ef.Fact.ID == keepID {
				ef.Fact.FactText = mergedText
				ef.Embedding = mergedEmbedding
			}
			next = append(next, ef)
		}
		m.embedded = next
	}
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
	llm := func(_ context.Context, _ string) (string, error) { return `{"merges":[]}`, nil }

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
		"Jordan always drinks pour-over coffee each morning.": vec384AtAngle(1),
		"Taylor also enjoys acoustic fingerstyle guitar.":     vec384AtAngle(214),
	}
	ollama := &mockEdgeOllama{vectors: vectors}

	var jordanID int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT id FROM entities WHERE canonical_name = 'Jordan'`).Scan(&jordanID))
	jordanPrefix := fmt.Sprintf("%d:", jordanID)

	var llmCalls atomic.Int32
	var seenKeys []string
	llm := func(callCtx context.Context, prompt string) (string, error) {
		llmCalls.Add(1)
		seenKeys = append(seenKeys, eriwire.LLMKeyFrom(callCtx))
		var merges []entityFactBatchMergeResult
		for _, cid := range extractCliqueIDsFromPrompt(prompt) {
			if strings.HasPrefix(cid, jordanPrefix) {
				merges = append(merges, entityFactBatchMergeResult{
					CliqueID: cid,
					FactText: "Jordan drinks pour-over coffee every morning.",
				})
			}
		}
		return marshalBatchMerges(t, merges), nil
	}

	merged, err := ConsolidateEntityFacts(ctx, sqlStore, ollama, llm)
	require.NoError(t, err)
	assert.Equal(t, 1, merged)
	assert.Equal(t, int32(1), llmCalls.Load())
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

	// Bumping updated_at on already-evaluated Taylor facts marks Taylor dirty by timestamp,
	// but watermarkFactID prevents re-evaluating the old pair.
	_, err = db.ExecContext(ctx, `UPDATE entity_facts SET updated_at = NOW() + INTERVAL '1 minute' WHERE entity_id = (SELECT id FROM entities WHERE canonical_name = 'Taylor')`)
	require.NoError(t, err)
	llmCalls.Store(0)
	merged, err = ConsolidateEntityFacts(ctx, sqlStore, ollama, llm)
	require.NoError(t, err)
	assert.Zero(t, merged)
	assert.Zero(t, llmCalls.Load())

	// Adding a new embedded fact on Taylor (ID > watermarkFactID, 0.82 <= cos < 0.88 so it
	// bypasses write-time semantic dedup) evaluates the clique containing it.
	require.NoError(t, sqlStore.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{{CanonicalName: "Taylor", Kind: "person"}},
		Facts: []store.EntityFactUpsertInput{
			{
				EntityName: "Taylor",
				FactText:   "Taylor also enjoys acoustic fingerstyle guitar.",
				Embedding:  vec384AtAngle(214),
			},
		},
	}))
	llmCalls.Store(0)
	merged, err = ConsolidateEntityFacts(ctx, sqlStore, ollama, llm)
	require.NoError(t, err)
	assert.Zero(t, merged)
	assert.Equal(t, int32(1), llmCalls.Load())
}

func TestConsolidateEntityFacts_CompleteLinkageAndIgnoredResults(t *testing.T) {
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
		return marshalBatchMerges(t, []entityFactBatchMergeResult{
			{CliqueID: "99:1,2", FactText: "ignored unknown"},
			{CliqueID: "1:10,20", FactText: "   "},
			{CliqueID: "1:10,20", FactText: "merged"},
			{CliqueID: "1:10,20", FactText: "ignored duplicate"},
		}), nil
	}

	merged, err := ConsolidateEntityFacts(ctx, st, ollama, llm)
	require.NoError(t, err)
	assert.Equal(t, 1, merged)
	assert.Contains(t, gotPrompt, "Clique 1:10,20")
	assert.Contains(t, gotPrompt, "(ID: 10)")
	assert.Contains(t, gotPrompt, "(ID: 20)")
	assert.NotContains(t, gotPrompt, "(ID: 30)")
	require.Len(t, st.mergeLog, 1)
	assert.Equal(t, int64(20), st.mergeLog[0].keepID)
	assert.Equal(t, []int64{10}, st.mergeLog[0].dropIDs)
	assert.Equal(t, 1, st.watermarkWrites)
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
		return `{"merges":[]}`, nil
	})
	require.NoError(t, err)
	assert.Len(t, stEmbedCap.updateEmbLog, maxEntityFactEmbedBatch)
	assert.Zero(t, stEmbedCap.watermarkWrites)

	// 2. More than maxEntityFactLLMBatchCliques (15) cliques are processed in multiple LLM batches
	// with zero head-of-line starvation and advance the watermark once all batches finish.
	totalCliques := maxEntityFactLLMBatchCliques*2 + 2 // 32 cliques -> batches of 15, 15, 2
	embedded := make([]store.ScoredEntityFactWithEmbedding, 0, totalCliques*2)
	for e := range totalCliques {
		entityID := int64(e + 1)
		embedded = append(embedded,
			store.ScoredEntityFactWithEmbedding{Fact: store.EntityFact{ID: entityID*10 + 1, EntityID: entityID, EntityName: "E", FactText: "dup 1"}, Embedding: vec384AtAngle(0)},
			store.ScoredEntityFactWithEmbedding{Fact: store.EntityFact{ID: entityID*10 + 2, EntityID: entityID, EntityName: "E", FactText: "dup 2"}, Embedding: vec384AtAngle(1)},
		)
	}
	stBatched := &mockEntityFactStore{embedded: embedded}
	var batchSizes []int
	var seenCliques []string
	_, err = ConsolidateEntityFacts(ctx, stBatched, &mockEdgeOllama{vectors: map[string][]float32{}}, func(_ context.Context, prompt string) (string, error) {
		cids := extractCliqueIDsFromPrompt(prompt)
		batchSizes = append(batchSizes, len(cids))
		seenCliques = append(seenCliques, cids...)
		return `{"merges":[]}`, nil
	})
	require.NoError(t, err)
	assert.Equal(t, []int{maxEntityFactLLMBatchCliques, maxEntityFactLLMBatchCliques, 2}, batchSizes)
	assert.Len(t, seenCliques, totalCliques)
	assert.Equal(t, 1, stBatched.watermarkWrites)
	assert.Equal(t, int64(totalCliques*10+2), stBatched.watermarkMaxID)
}

func TestConsolidateEntityFacts_MultiPassConvergenceAndTriedCliques(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	// Entity 1 has 6 identical facts (exceeds max clique size 5 -> needs 2 passes to collapse).
	// Entity 2 has 2 similar facts whose clique is rejected on pass 1 and must NOT be re-sent on pass 2.
	embedded := make([]store.ScoredEntityFactWithEmbedding, 0, 8)
	for id := int64(1); id <= 6; id++ {
		embedded = append(embedded, store.ScoredEntityFactWithEmbedding{
			Fact:      store.EntityFact{ID: id, EntityID: 1, EntityName: "Jordan", FactText: fmt.Sprintf("dup %d", id)},
			Embedding: vec384AtAngle(0),
		})
	}
	embedded = append(embedded,
		store.ScoredEntityFactWithEmbedding{Fact: store.EntityFact{ID: 101, EntityID: 2, EntityName: "Taylor", FactText: "guitar"}, Embedding: vec384AtAngle(180)},
		store.ScoredEntityFactWithEmbedding{Fact: store.EntityFact{ID: 102, EntityID: 2, EntityName: "Taylor", FactText: "garden"}, Embedding: vec384AtAngle(185)},
	)

	st := &mockEntityFactStore{
		embedded:   embedded,
		applyMerge: true,
	}
	ollama := &mockEdgeOllama{vectors: map[string][]float32{"merged jordan": vec384AtAngle(0)}}

	var passCliques [][]string
	llm := func(_ context.Context, prompt string) (string, error) {
		cids := extractCliqueIDsFromPrompt(prompt)
		passCliques = append(passCliques, cids)
		var merges []entityFactBatchMergeResult
		for _, cid := range cids {
			if strings.HasPrefix(cid, "1:") {
				merges = append(merges, entityFactBatchMergeResult{CliqueID: cid, FactText: "merged jordan"})
			}
		}
		return marshalBatchMerges(t, merges), nil
	}

	merged, err := ConsolidateEntityFacts(ctx, st, ollama, llm)
	require.NoError(t, err)
	assert.Equal(t, 5, merged)
	require.Len(t, passCliques, 2)
	assert.Equal(t, []string{"1:1,2,3,4,5", "2:101,102"}, passCliques[0])
	assert.Equal(t, []string{"1:5,6"}, passCliques[1])
	assert.Equal(t, 1, st.watermarkWrites)
	assert.Equal(t, int64(102), st.watermarkMaxID)
}

func TestConsolidateEntityFacts_PassCapPreventsWatermarkAdvance(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	// Chain of facts separated by 35 deg (cos 35 ~= 0.819 < 0.82), except (1,2).
	// Each pass merges one pair and shifts the surviving vector into range of the
	// next fact, exhausting maxEntityFactConsolidationPasses (3) while a mergeable
	// pair (4 at 90 deg, 5 at 115 deg) still remains.
	st := &mockEntityFactStore{
		applyMerge: true,
		embedded: []store.ScoredEntityFactWithEmbedding{
			{Fact: store.EntityFact{ID: 1, EntityID: 1, EntityName: "Jordan", FactText: "f1"}, Embedding: vec384AtAngle(0)},
			{Fact: store.EntityFact{ID: 2, EntityID: 1, EntityName: "Jordan", FactText: "f2"}, Embedding: vec384AtAngle(10)},
			{Fact: store.EntityFact{ID: 3, EntityID: 1, EntityName: "Jordan", FactText: "f3"}, Embedding: vec384AtAngle(45)},
			{Fact: store.EntityFact{ID: 4, EntityID: 1, EntityName: "Jordan", FactText: "f4"}, Embedding: vec384AtAngle(80)},
			{Fact: store.EntityFact{ID: 5, EntityID: 1, EntityName: "Jordan", FactText: "f5"}, Embedding: vec384AtAngle(115)},
		},
	}
	ollama := &mockEdgeOllama{
		vectors: map[string][]float32{
			"merged pass 1": vec384AtAngle(20),
			"merged pass 2": vec384AtAngle(55),
			"merged pass 3": vec384AtAngle(90),
		},
	}

	var calls int
	llm := func(_ context.Context, prompt string) (string, error) {
		calls++
		cids := extractCliqueIDsFromPrompt(prompt)
		require.Len(t, cids, 1)
		return marshalBatchMerges(t, []entityFactBatchMergeResult{
			{CliqueID: cids[0], FactText: fmt.Sprintf("merged pass %d", calls)},
		}), nil
	}

	merged, err := ConsolidateEntityFacts(ctx, st, ollama, llm)
	require.NoError(t, err)
	assert.Equal(t, 3, merged)
	assert.Equal(t, maxEntityFactConsolidationPasses, calls)
	assert.Len(t, st.embedded, 2)
	assert.Zero(t, st.watermarkWrites)
}

func TestConsolidateEntityFacts_WatermarkFactIDSkipsOldPairs(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	past := time.Now().UTC().Add(-1 * time.Hour)
	recent := time.Now().UTC()
	st := &mockEntityFactStore{
		watermarkMaxID: 10,
		watermarkAt:    &past,
		embedded: []store.ScoredEntityFactWithEmbedding{
			// Entity 1 is dirty by UpdatedAt, but both facts have ID <= 10 -> must be skipped.
			{Fact: store.EntityFact{ID: 1, EntityID: 1, EntityName: "Old", FactText: "old 1", UpdatedAt: recent}, Embedding: vec384AtAngle(0)},
			{Fact: store.EntityFact{ID: 2, EntityID: 1, EntityName: "Old", FactText: "old 2", UpdatedAt: recent}, Embedding: vec384AtAngle(1)},
			// Entity 2 has two old facts (<= 10) and one new fact (11 > 10) -> evaluates clique containing 11.
			{Fact: store.EntityFact{ID: 3, EntityID: 2, EntityName: "Mixed", FactText: "old 3", UpdatedAt: past}, Embedding: vec384AtAngle(90)},
			{Fact: store.EntityFact{ID: 4, EntityID: 2, EntityName: "Mixed", FactText: "old 4", UpdatedAt: past}, Embedding: vec384AtAngle(91)},
			{Fact: store.EntityFact{ID: 11, EntityID: 2, EntityName: "Mixed", FactText: "new 11", UpdatedAt: recent}, Embedding: vec384AtAngle(92)},
		},
	}

	var seen []string
	_, err := ConsolidateEntityFacts(ctx, st, &mockEdgeOllama{}, func(_ context.Context, prompt string) (string, error) {
		seen = append(seen, extractCliqueIDsFromPrompt(prompt)...)
		return `{"merges":[]}`, nil
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"2:3,4,11"}, seen)
	assert.Equal(t, 1, st.watermarkWrites)
	assert.Equal(t, int64(11), st.watermarkMaxID)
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
		_, err := ConsolidateEntityFacts(t.Context(), st, &mockEdgeOllama{}, func(_ context.Context, _ string) (string, error) { return `{"merges":[]}`, nil })
		require.ErrorContains(t, err, "failed to list unembedded entity facts")
	})

	t.Run("UpdateEmbeddingDBErrorFailsFast", func(t *testing.T) {
		t.Parallel()
		st := &mockEntityFactStore{
			unembedded:   []store.EntityFact{{ID: 1, EntityID: 1, FactText: "t1"}},
			updateEmbErr: errors.New("disk full"),
		}
		_, err := ConsolidateEntityFacts(t.Context(), st, &mockEdgeOllama{vectors: map[string][]float32{"t1": vec384AtAngle(0)}}, func(_ context.Context, _ string) (string, error) { return `{"merges":[]}`, nil })
		require.ErrorContains(t, err, "failed to update entity fact embedding")
	})

	t.Run("UpdateEmbeddingNotFoundSkipsWatermark", func(t *testing.T) {
		t.Parallel()
		st := &mockEntityFactStore{
			unembedded:   []store.EntityFact{{ID: 1, EntityID: 1, FactText: "t1"}},
			updateEmbErr: store.ErrFactNotFound,
		}
		_, err := ConsolidateEntityFacts(t.Context(), st, &mockEdgeOllama{vectors: map[string][]float32{"t1": vec384AtAngle(0)}}, func(_ context.Context, _ string) (string, error) { return `{"merges":[]}`, nil })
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
		_, err := ConsolidateEntityFacts(t.Context(), st, ollama, func(_ context.Context, _ string) (string, error) { return `{"merges":[]}`, nil })
		require.NoError(t, err)
		assert.Empty(t, st.updateEmbLog)
		assert.Zero(t, st.watermarkWrites)
	})

	t.Run("ListEmbeddedError", func(t *testing.T) {
		t.Parallel()
		st := &mockEntityFactStore{embeddedErr: errors.New("query failed")}
		_, err := ConsolidateEntityFacts(t.Context(), st, &mockEdgeOllama{}, func(_ context.Context, _ string) (string, error) { return `{"merges":[]}`, nil })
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
			return `{"merges":[]}`, nil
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
			return `{"merges":[{"clique_id":"1:1,2","fact_text":"merged"}]}`, nil
		})
		require.NoError(t, err)
		assert.Empty(t, st1.mergeLog)
		assert.Zero(t, st1.watermarkWrites)

		st2 := &mockEntityFactStore{embedded: pair}
		_, err = ConsolidateEntityFacts(t.Context(), st2, &mockEdgeOllama{vectors: map[string][]float32{"merged": {1, 0}}}, func(_ context.Context, _ string) (string, error) {
			return `{"merges":[{"clique_id":"1:1,2","fact_text":"merged"}]}`, nil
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
			return `{"merges":[{"clique_id":"1:1,2","fact_text":"merged"}]}`, nil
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
			return `{"merges":[{"clique_id":"1:1,2","fact_text":"merged"}]}`, nil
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
		_, err := ConsolidateEntityFacts(ctx, st1, &mockEdgeOllama{}, func(_ context.Context, _ string) (string, error) { return `{"merges":[]}`, nil })
		require.ErrorIs(t, err, context.Canceled)

		st2 := &mockEntityFactStore{embedded: pair}
		_, err = ConsolidateEntityFacts(ctx, st2, &mockEdgeOllama{}, func(_ context.Context, _ string) (string, error) { return `{"merges":[]}`, nil })
		require.ErrorIs(t, err, context.Canceled)
	})

	t.Run("CancelledContextDuringMergedEmbedReturnsError", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(t.Context())
		st := &mockEntityFactStore{embedded: pair}
		_, err := ConsolidateEntityFacts(ctx, st, &mockEdgeOllama{errOn: "merged"}, func(_ context.Context, _ string) (string, error) {
			cancel()
			return `{"merges":[{"clique_id":"1:1,2","fact_text":"merged"}]}`, nil
		})
		require.ErrorIs(t, err, context.Canceled)
		assert.Zero(t, st.watermarkWrites)
	})
}

func TestParseEntityFactBatchConsolidationResponse(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		raw     string
		want    []entityFactBatchMergeResult
		wantErr bool
	}{
		{name: "Empty", raw: "", wantErr: true},
		{name: "NoJSON", raw: "plain text", wantErr: true},
		{name: "MalformedJSON", raw: `{"merges":[`, wantErr: true},
		{name: "EmptyMergesArray", raw: `{"merges":[]}`, want: []entityFactBatchMergeResult{}},
		{
			name: "FencedTrimmedAndFiltered",
			raw:  "```json\n{\"merges\":[{\"clique_id\":\" 1:1,2 \",\"fact_text\":\"  kept fact  \"},{\"clique_id\":\"  \",\"fact_text\":\"no id\"},{\"clique_id\":\"1:3,4\",\"fact_text\":\"   \"}]}\n```",
			want: []entityFactBatchMergeResult{{CliqueID: "1:1,2", FactText: "kept fact"}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseEntityFactBatchConsolidationResponse(tc.raw)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestBuildEntityFactBatchConsolidationPrompt_DeterministicSigAndFallbackName(t *testing.T) {
	t.Parallel()
	batch := []entityFactConsolidationCandidate{
		{
			entityID: 42,
			clique: []store.ScoredEntityFactWithEmbedding{
				{Fact: store.EntityFact{ID: 9, EntityID: 42, EntityName: " ", FactText: "second"}},
				{Fact: store.EntityFact{ID: 3, EntityID: 42, EntityName: " ", FactText: "first"}},
			},
		},
		{
			entityID: 7,
			clique: []store.ScoredEntityFactWithEmbedding{
				{Fact: store.EntityFact{ID: 5, EntityID: 7, EntityName: "Alex", FactText: "b"}},
				{Fact: store.EntityFact{ID: 2, EntityID: 7, EntityName: "Alex", FactText: "a"}},
			},
		},
	}
	prompt, sig := buildEntityFactBatchConsolidationPrompt(batch)
	assert.Equal(t, "42:3,9;7:2,5", sig)
	assert.Contains(t, prompt, `Clique 42:3,9 (Entity: id=42 name="42"):`)
	assert.Contains(t, prompt, `Clique 7:2,5 (Entity: id=7 name="Alex"):`)
	assert.Less(t, strings.Index(prompt, "(ID: 3)"), strings.Index(prompt, "(ID: 9)"))
}
