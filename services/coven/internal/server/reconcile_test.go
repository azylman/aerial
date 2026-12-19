package server

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/coven/internal/store"
)

func seedDoctorEntityWithFact(t *testing.T, db store.DBTX, s *store.SQLStore, factText string, emb []float32) int64 {
	t.Helper()
	ctx := t.Context()
	require.NoError(t, s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{
			{CanonicalName: "Dr. Patel", Kind: "doctor", Summary: "Family pediatrician"},
		},
		Facts: []store.EntityFactUpsertInput{
			{EntityName: "Dr. Patel", FactText: factText, Embedding: emb, SourceThreadID: "seed-thread"},
		},
	}))
	var id int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT id FROM entity_facts ORDER BY id DESC LIMIT 1`).Scan(&id))
	_, err := db.ExecContext(ctx, `UPDATE entity_facts SET updated_at = NOW() - INTERVAL '2 hours' WHERE id = $1`, id)
	require.NoError(t, err)
	return id
}

type entityFactRow struct {
	text      string
	updatedAt time.Time
}

func readEntityFactRows(t *testing.T, db store.DBTX) []entityFactRow {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT fact_text, updated_at FROM entity_facts ORDER BY id ASC`)
	require.NoError(t, err)
	defer rows.Close()
	var out []entityFactRow
	for rows.Next() {
		var r entityFactRow
		require.NoError(t, rows.Scan(&r.text, &r.updatedAt))
		out = append(out, r)
	}
	require.NoError(t, rows.Err())
	return out
}

func entityFactTexts(rows []entityFactRow) []string {
	if len(rows) == 0 {
		return nil
	}
	texts := make([]string, len(rows))
	for i, r := range rows {
		texts[i] = r.text
	}
	return texts
}

func TestReconcileEntityFact_TiersAndUntrustedDeleteGuard(t *testing.T) {
	t.Parallel()
	const (
		seedText = "Accepts Friday morning appointments"
		candText = "Accepts Tuesday afternoon appointments"
	)

	tests := []struct {
		name           string
		candDeg        float64
		llmResp        string
		untrusted      bool
		wantTexts      []string
		wantLLMCalls   int
		wantRefreshed  bool
		wantEntityKind string
	}{
		{
			name:           "Tier1LowSimilarityInsertsWithoutLLM",
			candDeg:        70, // cos ~ 0.34 < 0.60
			wantTexts:      []string{seedText, candText},
			wantLLMCalls:   0,
			wantEntityKind: "doctor",
		},
		{
			name:           "Tier2HighSimilarityReinforcesWithoutLLM",
			candDeg:        10, // cos ~ 0.985 > 0.88
			wantTexts:      []string{seedText},
			wantLLMCalls:   0,
			wantRefreshed:  true,
			wantEntityKind: "doctor",
		},
		{
			name:           "Tier3AddInsertsSecondFact",
			candDeg:        40, // cos ~ 0.766 in [0.60, 0.88]
			llmResp:        `{"facts":[{"action":"ADD","fact_text":"Accepts Tuesday afternoon appointments"}]}`,
			wantTexts:      []string{seedText, candText},
			wantLLMCalls:   1,
			wantEntityKind: "doctor",
		},
		{
			name:           "Tier3UpdateReplacesExistingFact",
			candDeg:        40,
			llmResp:        `{"facts":[{"action":"UPDATE","supersedes_id":1,"fact_text":"Accepts Tuesday and Friday appointments"}]}`,
			wantTexts:      []string{"Accepts Tuesday and Friday appointments"},
			wantLLMCalls:   1,
			wantRefreshed:  true,
			wantEntityKind: "doctor",
		},
		{
			name:           "Tier3NoopReinforcesExistingFact",
			candDeg:        40,
			llmResp:        `{"facts":[{"action":"NOOP","supersedes_id":1}]}`,
			wantTexts:      []string{seedText},
			wantLLMCalls:   1,
			wantRefreshed:  true,
			wantEntityKind: "doctor",
		},
		{
			name:           "Tier3DeleteRemovesFactWhenTrusted",
			candDeg:        40,
			llmResp:        `{"facts":[{"action":"DELETE","delete_id":1}]}`,
			untrusted:      false,
			wantTexts:      nil,
			wantLLMCalls:   1,
			wantEntityKind: "doctor",
		},
		{
			name:           "Tier3DeleteBlockedWhenUntrusted",
			candDeg:        40,
			llmResp:        `{"facts":[{"action":"DELETE","delete_id":1}]}`,
			untrusted:      true,
			wantTexts:      []string{seedText},
			wantLLMCalls:   1,
			wantEntityKind: "doctor",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := newTestDB(t)
			s := store.NewSQLStore(db)
			seedDoctorEntityWithFact(t, db, s, seedText, angleEmbedding(0))
			before := readEntityFactRows(t, db)
			require.Len(t, before, 1)

			llmCalls := 0
			llm := func(_ context.Context, _ string) (string, error) {
				llmCalls++
				return tc.llmResp, nil
			}
			ollama := &MockOllamaClient{embedding: angleEmbedding(tc.candDeg)}
			ef := store.EntityFactUpsertInput{
				EntityName:     "Dr. Patel",
				FactText:       candText,
				SourceThreadID: "thread-reconcile",
			}

			err := reconcileEntityFact(t.Context(), s, ollama, llm, ef, "aerial", tc.untrusted)
			require.NoError(t, err)
			assert.Equal(t, tc.wantLLMCalls, llmCalls)

			after := readEntityFactRows(t, db)
			assert.Equal(t, tc.wantTexts, entityFactTexts(after))
			if tc.wantRefreshed {
				require.NotEmpty(t, after)
				assert.True(t, after[0].updatedAt.After(before[0].updatedAt))
			}

			matched, err := s.MatchEntitiesInText(t.Context(), "Dr. Patel")
			require.NoError(t, err)
			require.Len(t, matched, 1)
			assert.Equal(t, tc.wantEntityKind, matched[0].Kind)
		})
	}
}

func TestReconcileEntityFact_FailOpenAndGuards(t *testing.T) {
	t.Parallel()

	t.Run("nil store returns error", func(t *testing.T) {
		t.Parallel()
		err := reconcileEntityFact(t.Context(), nil, nil, nil, store.EntityFactUpsertInput{EntityName: "Dr. Patel", FactText: "Valid durable fact text"}, "aerial", false)
		require.Error(t, err)
		assert.ErrorContains(t, err, "nil s")
	})

	t.Run("blank and rejected facts skipped without calling ollama", func(t *testing.T) {
		t.Parallel()
		s := store.NewSQLStore(newTestDB(t))
		ctx := t.Context()
		ollama := &MockOllamaClient{embedding: angleEmbedding(0)}

		for _, ef := range []store.EntityFactUpsertInput{
			{EntityName: "   ", FactText: "Valid durable fact text"},
			{EntityName: "Dr. Patel", FactText: "   "},
			{EntityName: "Dr. Patel", FactText: "short"},
			{EntityName: "Dr. Patel", FactText: "PR #123 auto-merge armed"},
		} {
			require.NoError(t, reconcileEntityFact(ctx, s, ollama, nil, ef, "aerial", false))
		}
		assert.Equal(t, 0, ollama.calls)
		unemb, err := s.ListUnembeddedEntityFacts(ctx, 10)
		require.NoError(t, err)
		assert.Empty(t, unemb)
	})

	t.Run("ollama error fails open with nil embedding", func(t *testing.T) {
		t.Parallel()
		s := store.NewSQLStore(newTestDB(t))
		ctx := t.Context()
		ollama := &MockOllamaClient{err: errors.New("ollama down")}
		ef := store.EntityFactUpsertInput{EntityName: "Dr. Patel", FactText: "Office is closed on Mondays", SourceThreadID: "th-fail-open"}
		require.NoError(t, reconcileEntityFact(ctx, s, ollama, nil, ef, "aerial", false))
		assert.Equal(t, 1, ollama.calls)

		unemb, err := s.ListUnembeddedEntityFacts(ctx, 10)
		require.NoError(t, err)
		require.Len(t, unemb, 1)
		assert.Equal(t, "Office is closed on Mondays", unemb[0].FactText)
	})

	t.Run("nil ollama and wrong dim fail open", func(t *testing.T) {
		t.Parallel()
		s := store.NewSQLStore(newTestDB(t))
		ctx := t.Context()
		require.NoError(t, reconcileEntityFact(ctx, s, nil, nil, store.EntityFactUpsertInput{EntityName: "Dr. Patel", FactText: "Has free parking in back"}, "aerial", false))
		wrongDim := &MockOllamaClient{embedding: []float32{1.0, 2.0}}
		require.NoError(t, reconcileEntityFact(ctx, s, wrongDim, nil, store.EntityFactUpsertInput{EntityName: "Dr. Patel", FactText: "Located near the library"}, "aerial", false))

		unemb, err := s.ListUnembeddedEntityFacts(ctx, 10)
		require.NoError(t, err)
		assert.Len(t, unemb, 2)
	})

	t.Run("lookup error surfaced", func(t *testing.T) {
		t.Parallel()
		db := newTestDB(t)
		s := store.NewSQLStore(db)
		require.NoError(t, db.Close())
		ollama := &MockOllamaClient{embedding: angleEmbedding(0)}
		err := reconcileEntityFact(t.Context(), s, ollama, nil, store.EntityFactUpsertInput{EntityName: "Dr. Patel", FactText: "Office is closed on Mondays"}, "aerial", false)
		require.Error(t, err)
		assert.ErrorContains(t, err, "FindNearestScoredFacts error")
	})

	t.Run("insert error surfaced when failing open", func(t *testing.T) {
		t.Parallel()
		db := newTestDB(t)
		s := store.NewSQLStore(db)
		require.NoError(t, db.Close())
		err := reconcileEntityFact(t.Context(), s, nil, nil, store.EntityFactUpsertInput{EntityName: "Dr. Patel", FactText: "Office is closed on Mondays"}, "aerial", false)
		require.Error(t, err)
		assert.ErrorContains(t, err, "error inserting entity fact")
	})
}

type vanishingEntityFactStore struct {
	*store.SQLStore
}

func (v vanishingEntityFactStore) ReinforceEntityFact(ctx context.Context, id int64) error {
	if err := v.SQLStore.DeleteEntityFact(ctx, id); err != nil {
		return err
	}
	return v.SQLStore.ReinforceEntityFact(ctx, id)
}

func (v vanishingEntityFactStore) UpdateEntityFact(ctx context.Context, id int64, factText string, emb []float32) error {
	if err := v.SQLStore.DeleteEntityFact(ctx, id); err != nil {
		return err
	}
	return v.SQLStore.UpdateEntityFact(ctx, id, factText, emb)
}

func (v vanishingEntityFactStore) DeleteEntityFact(ctx context.Context, id int64) error {
	if err := v.SQLStore.DeleteEntityFact(ctx, id); err != nil {
		return err
	}
	return v.SQLStore.DeleteEntityFact(ctx, id)
}

func TestReconcileEntityFact_TargetVanished(t *testing.T) {
	t.Parallel()
	const (
		seedText = "Accepts Friday morning appointments"
		candText = "Accepts Thursday morning appointments"
	)

	tests := []struct {
		name      string
		candDeg   float64
		llmResp   string
		wantTexts []string
	}{
		{name: "Tier2ReinforceInsertsCandidate", candDeg: 0, wantTexts: []string{candText}},
		{name: "Tier3UpdateInsertsCandidate", candDeg: 40, llmResp: `{"facts":[{"action":"UPDATE","supersedes_id":1,"fact_text":"Accepts Thursday morning appointments"}]}`, wantTexts: []string{candText}},
		{name: "Tier3NoopInsertsCandidate", candDeg: 40, llmResp: `{"facts":[{"action":"NOOP","supersedes_id":1}]}`, wantTexts: []string{candText}},
		{name: "Tier3DeleteIsAlreadyDone", candDeg: 40, llmResp: `{"facts":[{"action":"DELETE","delete_id":1}]}`, wantTexts: nil},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := newTestDB(t)
			s := store.NewSQLStore(db)
			seedDoctorEntityWithFact(t, db, s, seedText, angleEmbedding(0))

			llm := func(_ context.Context, _ string) (string, error) {
				return tc.llmResp, nil
			}
			ollama := &MockOllamaClient{embedding: angleEmbedding(tc.candDeg)}
			ef := store.EntityFactUpsertInput{EntityName: "Dr. Patel", FactText: candText}
			require.NoError(t, reconcileEntityFact(t.Context(), vanishingEntityFactStore{SQLStore: s}, ollama, llm, ef, "aerial", false))

			rows := readEntityFactRows(t, db)
			assert.Equal(t, tc.wantTexts, entityFactTexts(rows))
		})
	}
}

func TestBuildEntityGraphUpdate_AdmissionGateFiltering(t *testing.T) {
	t.Parallel()
	got := buildEntityGraphUpdate("th-gate", "aerial", []ExtractedEntityUpdate{
		{
			CanonicalName: "Dr. Patel",
			Kind:          "doctor",
			Facts: []string{
				"short",
				"PR #123 auto-merge armed",
				"api_key=" + "sk-" + "1234567890abcdefghij",
				"Accepts Friday morning appointments",
				"   ",
			},
		},
	})
	require.Len(t, got.Entities, 1)
	require.Len(t, got.Facts, 1)
	assert.Equal(t, "Accepts Friday morning appointments", got.Facts[0].FactText)
	assert.Equal(t, "th-gate", got.Facts[0].SourceThreadID)
}

func TestUpsertAndReconcileEntityGraph_NilStoreAndUntrustedFlow(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	require.NoError(t, upsertAndReconcileEntityGraph(ctx, nil, nil, nil, store.EntityGraphUpdate{}, "aerial"))

	db := newTestDB(t)
	s := store.NewSQLStore(db)
	seedDoctorEntityWithFact(t, db, s, "Accepts Friday morning appointments", angleEmbedding(0))

	update := store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{
			{CanonicalName: "Dr. Patel", Kind: "person", Summary: "Untrusted overwrite"},
		},
		Facts: []store.EntityFactUpsertInput{
			{EntityName: "Dr. Patel", FactText: "Accepts Tuesday afternoon appointments", SourceThreadID: "th-untrusted"},
		},
		UntrustedSource: true,
	}
	llm := func(_ context.Context, _ string) (string, error) {
		return `{"facts":[{"action":"DELETE","delete_id":1}]}`, nil
	}
	ollama := &MockOllamaClient{embedding: angleEmbedding(40)}

	require.NoError(t, upsertAndReconcileEntityGraph(ctx, s, ollama, llm, update, "aerial"))

	matched, err := s.MatchEntitiesInText(ctx, "Dr. Patel")
	require.NoError(t, err)
	require.Len(t, matched, 1)
	assert.Equal(t, "doctor", matched[0].Kind)
	assert.Equal(t, "Family pediatrician", matched[0].Summary)
	require.Len(t, matched[0].Facts, 1)
	assert.Equal(t, "Accepts Friday morning appointments", matched[0].Facts[0].FactText)
}

func TestUpsertAndReconcileEntityGraph_FactError(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	require.NoError(t, db.Close())

	err := upsertAndReconcileEntityGraph(t.Context(), s, nil, nil, store.EntityGraphUpdate{
		Facts: []store.EntityFactUpsertInput{
			{EntityName: "Dr. Patel", FactText: "Office is closed on Mondays"},
		},
	}, "aerial")
	require.Error(t, err)
	assert.ErrorContains(t, err, "error inserting entity fact")
}

func TestCandidateReconcileWrappers_Guards(t *testing.T) {
	t.Parallel()
	ctx := t.Context()

	_, err := planCandidateReconcile(ctx, nil, nil, nil, ExtractedFactItem{FactText: "Valid durable fact text"}, "aerial")
	require.Error(t, err)
	assert.ErrorContains(t, err, "nil s or client")

	s := store.NewSQLStore(newTestDB(t))
	plan, err := planCandidateReconcile(ctx, s, &MockOllamaClient{}, nil, ExtractedFactItem{Action: actionDelete, FactText: "Valid durable fact text"}, "aerial")
	require.NoError(t, err)
	assert.False(t, plan.Admit)

	require.NoError(t, writeCandidateReconcile(ctx, nil, ExtractedFactItem{}, reconcilePlan{Admit: false}, "aerial"))
	err = writeCandidateReconcile(ctx, nil, ExtractedFactItem{FactText: "Valid durable fact text"}, reconcilePlan{Admit: true}, "aerial")
	require.Error(t, err)
	assert.ErrorContains(t, err, "nil s")
}
