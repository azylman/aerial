package store

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSQLStore_EntityFactEmbeddingPersistenceAndBackfill(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := NewSQLStore(db)

	emb0 := angleEmbedding(0)
	emb60 := angleEmbedding(60)
	shortEmb := []float32{1, 2, 3}

	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{{CanonicalName: "Alice", Kind: "person"}},
		Facts: []EntityFactUpsertInput{
			{EntityName: "Alice", FactText: "Unembedded fact", Embedding: nil},
			{EntityName: "Alice", FactText: "Wrong dim fact", Embedding: shortEmb},
			{EntityName: "Alice", FactText: "Embedded fact", Embedding: emb0},
		},
	}))

	// Conflict update backfills NULL embedding and preserves existing non-NULL embedding.
	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Facts: []EntityFactUpsertInput{
			{EntityName: "Alice", FactText: "wrong dim fact", Embedding: emb60},
			{EntityName: "Alice", FactText: "embedded fact", Embedding: emb60},
		},
	}))

	unembedded, err := s.ListUnembeddedEntityFacts(ctx, 0)
	require.NoError(t, err)
	require.Len(t, unembedded, 1)
	assert.Equal(t, "Unembedded fact", unembedded[0].FactText)
	assert.Equal(t, "Alice", unembedded[0].EntityName)

	embedded, err := s.ListEntityFactsWithEmbeddings(ctx)
	require.NoError(t, err)
	require.Len(t, embedded, 2)
	for _, item := range embedded {
		assert.Equal(t, "Alice", item.Fact.EntityName)
		assert.Len(t, item.Embedding, ExpectedEmbeddingDim)
		assert.Len(t, item.Fact.Embedding, ExpectedEmbeddingDim)
		if item.Fact.FactText == "Embedded fact" {
			assert.InDelta(t, emb0[0], item.Embedding[0], 1e-5)
		}
		if item.Fact.FactText == "Wrong dim fact" {
			assert.InDelta(t, emb60[0], item.Embedding[0], 1e-5)
		}
	}

	// Age the unembedded row and confirm UpdateEntityFactEmbedding preserves updated_at.
	oldTime := time.Date(2025, 1, 15, 12, 0, 0, 0, time.UTC)
	_, err = db.ExecContext(ctx, `UPDATE entity_facts SET updated_at = $1 WHERE id = $2`, oldTime, unembedded[0].ID)
	require.NoError(t, err)

	require.NoError(t, s.UpdateEntityFactEmbedding(ctx, unembedded[0].ID, angleEmbedding(30)))
	var gotUpdated time.Time
	require.NoError(t, db.QueryRowContext(ctx, `SELECT updated_at FROM entity_facts WHERE id = $1`, unembedded[0].ID).Scan(&gotUpdated))
	assert.True(t, gotUpdated.UTC().Equal(oldTime))

	// Limit respected when listing multiple unembedded rows.
	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Facts: []EntityFactUpsertInput{
			{EntityName: "Alice", FactText: "Extra unembedded 1"},
			{EntityName: "Alice", FactText: "Extra unembedded 2"},
		},
	}))
	limited, err := s.ListUnembeddedEntityFacts(ctx, 1)
	require.NoError(t, err)
	assert.Len(t, limited, 1)

	// Validation and error paths.
	assert.Error(t, s.UpdateEntityFactEmbedding(ctx, 0, emb0))
	assert.Error(t, s.UpdateEntityFactEmbedding(ctx, unembedded[0].ID, shortEmb))
	assert.ErrorIs(t, s.UpdateEntityFactEmbedding(ctx, 999999, emb0), ErrFactNotFound)

	var nilStore *SQLStore
	_, err = nilStore.ListUnembeddedEntityFacts(ctx, 5)
	assert.Error(t, err)
	_, err = nilStore.ListEntityFactsWithEmbeddings(ctx)
	assert.Error(t, err)
	assert.Error(t, nilStore.UpdateEntityFactEmbedding(ctx, 1, emb0))

	closedDB := newTestDB(t)
	require.NoError(t, closedDB.Close())
	closedStore := NewSQLStore(closedDB)
	_, err = closedStore.ListUnembeddedEntityFacts(ctx, 5)
	assert.Error(t, err)
	_, err = closedStore.ListEntityFactsWithEmbeddings(ctx)
	assert.Error(t, err)
	assert.Error(t, closedStore.UpdateEntityFactEmbedding(ctx, 1, emb0))

	// Missing table triggers query errors.
	brokenDB := newTestDB(t)
	_, err = brokenDB.ExecContext(ctx, `DROP TABLE entity_facts`)
	require.NoError(t, err)
	brokenStore := NewSQLStore(brokenDB)
	_, err = brokenStore.ListUnembeddedEntityFacts(ctx, 5)
	assert.Error(t, err)
	_, err = brokenStore.ListEntityFactsWithEmbeddings(ctx)
	assert.Error(t, err)
}

func TestSQLStore_MatchEntitiesInTextWithEmbedding(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := NewSQLStore(db)

	ref := time.Now().UTC().Truncate(time.Second)
	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{{CanonicalName: "Alice", Kind: "person"}},
		Facts: []EntityFactUpsertInput{
			{EntityName: "Alice", FactText: "Old exact match", Embedding: angleEmbedding(0)},
			{EntityName: "Alice", FactText: "Fresh distant match", Embedding: angleEmbedding(85)},
			{EntityName: "Alice", FactText: "Newest unembedded", Embedding: nil},
		},
	}))

	// Give the embedded match an older timestamp and the unembedded fact the newest timestamp.
	_, err := db.ExecContext(ctx, `UPDATE entity_facts SET updated_at = $1 WHERE fact_text = 'Old exact match'`, ref.AddDate(0, 0, -60))
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE entity_facts SET updated_at = $1 WHERE fact_text = 'Fresh distant match'`, ref.Add(-time.Hour))
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE entity_facts SET updated_at = $1 WHERE fact_text = 'Newest unembedded'`, ref)
	require.NoError(t, err)

	// Zero entity matches must NOT invoke embedFn.
	calls := 0
	noMatch, err := s.MatchEntitiesInTextWithEmbedding(ctx, "No known entity here", nil, func(_ context.Context) []float32 {
		calls++
		return angleEmbedding(0)
	})
	require.NoError(t, err)
	assert.Empty(t, noMatch)
	assert.Equal(t, 0, calls)

	// Table-driven ranking vs graceful fallback behavior.
	tests := []struct {
		name           string
		embedMode      string // "valid", "nil", "short"
		wantCalls      int
		wantOrder      []string
		wantHasEmbed   bool
		wantScoreAbove float64
	}{
		{
			name:           "ValidEmbeddingRanksCosineAndNullsLast",
			embedMode:      "valid",
			wantCalls:      1,
			wantOrder:      []string{"Old exact match", "Fresh distant match", "Newest unembedded"},
			wantHasEmbed:   true,
			wantScoreAbove: 0.4,
		},
		{
			name:      "NilEmbeddingFallsBackToRecency",
			embedMode: "nil",
			wantCalls: 1,
			wantOrder: []string{"Newest unembedded", "Fresh distant match", "Old exact match"},
		},
		{
			name:      "WrongDimEmbeddingFallsBackToRecency",
			embedMode: "short",
			wantCalls: 1,
			wantOrder: []string{"Newest unembedded", "Fresh distant match", "Old exact match"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			invocations := 0
			matched, matchErr := s.MatchEntitiesInTextWithEmbedding(ctx, "Ask Alice about tea", nil, func(_ context.Context) []float32 {
				invocations++
				switch tc.embedMode {
				case "valid":
					return angleEmbedding(0)
				case "short":
					return []float32{1, 2}
				default:
					return nil
				}
			})
			require.NoError(t, matchErr)
			require.Len(t, matched, 1)
			assert.Equal(t, tc.wantCalls, invocations)
			assert.Equal(t, tc.wantHasEmbed, matched[0].HasEmbeddedFacts)
			if tc.wantHasEmbed {
				assert.Greater(t, matched[0].FactRelevanceScore, tc.wantScoreAbove)
			} else {
				assert.Zero(t, matched[0].FactRelevanceScore)
			}
			gotTexts := make([]string, len(matched[0].Facts))
			for i, f := range matched[0].Facts {
				gotTexts[i] = f.FactText
			}
			assert.Equal(t, tc.wantOrder, gotTexts)
		})
	}
}

func TestSQLStore_MatchEntitiesInTextWithEmbedding_Exclusions(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := NewSQLStore(db)

	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{
			{CanonicalName: "Alice", Kind: "person", Aliases: []string{"Ally"}},
			{CanonicalName: "Bob", Kind: "person", Aliases: []string{"Bobby"}},
		},
	}))

	tests := []struct {
		name      string
		text      string
		excludes  []string
		wantNames []string
		wantCalls int
	}{
		{
			name:      "ExcludesCanonicalNameEvenWhenMatchedByAlias",
			text:      "Ask Ally and Bob",
			excludes:  []string{"  ALICE  "},
			wantNames: []string{"Bob"},
			wantCalls: 1,
		},
		{
			name:      "ExcludesMatchedAlias",
			text:      "Ask Alice and Bobby",
			excludes:  []string{"bobby"},
			wantNames: []string{"Alice"},
			wantCalls: 1,
		},
		{
			name:      "ExcludesWhenBothCanonicalAndAliasAppear",
			text:      "Ask Alice and Ally",
			excludes:  []string{"ally"},
			wantNames: []string{},
			wantCalls: 0,
		},
		{
			name:      "UnmatchedExcludedAliasDoesNotDropCanonicalMatch",
			text:      "Ask Alice about builds",
			excludes:  []string{"ally"},
			wantNames: []string{"Alice"},
			wantCalls: 1,
		},
		{
			name:      "BlankExcludeEntriesIgnored",
			text:      "Ask Alice",
			excludes:  []string{"", "   "},
			wantNames: []string{"Alice"},
			wantCalls: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			calls := 0
			matched, err := s.MatchEntitiesInTextWithEmbedding(ctx, tc.text, tc.excludes, func(_ context.Context) []float32 {
				calls++
				return angleEmbedding(0)
			})
			require.NoError(t, err)
			assert.Equal(t, tc.wantCalls, calls)
			gotNames := make([]string, len(matched))
			for i, m := range matched {
				gotNames[i] = m.CanonicalName
			}
			assert.Equal(t, tc.wantNames, gotNames)
		})
	}
}

func TestSQLStore_MatchEntitiesInTextWithEmbedding_HybridRankingAndCap(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := NewSQLStore(db)

	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{
			{CanonicalName: "Hub", Kind: "person", Summary: "High closeness irrelevant hub"},
			{CanonicalName: "Specialist", Kind: "person", Summary: "Low closeness strong semantic match"},
			{CanonicalName: "Sparse", Kind: "person", Summary: "New entity with no embedded facts"},
			{CanonicalName: "Irrelevant", Kind: "person", Summary: "Low closeness irrelevant facts"},
		},
		Facts: []EntityFactUpsertInput{
			{EntityName: "Hub", FactText: "Hub unrelated one", Embedding: angleEmbedding(90)},
			{EntityName: "Specialist", FactText: "Specialist exact one", Embedding: angleEmbedding(0)},
			{EntityName: "Specialist", FactText: "Specialist strong two", Embedding: angleEmbedding(35)},
			{EntityName: "Specialist", FactText: "Specialist unrelated diluted", Embedding: angleEmbedding(90)},
			{EntityName: "Irrelevant", FactText: "Irrelevant single fact", Embedding: angleEmbedding(90)},
			{EntityName: "Sparse", FactText: "Unembedded note only", Embedding: nil},
		},
	}))

	_, err := db.ExecContext(ctx, `UPDATE entities SET closeness_score = 100 WHERE canonical_name = 'Hub'`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE entities SET closeness_score = 1 WHERE canonical_name IN ('Specialist', 'Sparse', 'Irrelevant')`)
	require.NoError(t, err)

	// With query embedding: Specialist (semantic ~1.0) outranks Hub (closeness 100, semantic ~0.15),
	// and Sparse (neutral 0.50 floor) outranks Irrelevant (semantic ~0.15).
	matched, err := s.MatchEntitiesInTextWithEmbedding(ctx, "Hub Specialist Sparse Irrelevant", nil, func(_ context.Context) []float32 {
		return angleEmbedding(0)
	})
	require.NoError(t, err)
	require.Len(t, matched, 4)

	assert.Equal(t, "Specialist", matched[0].CanonicalName)
	assert.True(t, matched[0].HasEmbeddedFacts)
	// Top-2 mean uses 0° (~1.00) and 35° (~0.846) => ~0.923, ignoring the 3rd orthogonal 90° fact (~0.15).
	assert.Greater(t, matched[0].FactRelevanceScore, 0.85)

	// With query embedding and maxLogCloseness = log1p(100):
	//   Specialist (closeness 1, semantic ~0.923) => 0.70*0.923 + 0.30*0.150 = 0.691
	//   Hub        (closeness 100, semantic ~0.15) => 0.70*0.15 + 0.30*1.000 = 0.405
	//   Sparse     (closeness 1, floor 0.50)       => 0.70*0.50 + 0.30*0.150 = 0.395
	//   Irrelevant (closeness 1, semantic ~0.15)   => 0.70*0.15 + 0.30*0.150 = 0.150
	// Specialist outranks Hub, and Sparse (neutral 0.50 floor) outranks Irrelevant.
	gotNames := []string{matched[0].CanonicalName, matched[1].CanonicalName, matched[2].CanonicalName, matched[3].CanonicalName}
	assert.Equal(t, []string{"Specialist", "Hub", "Sparse", "Irrelevant"}, gotNames)
	assert.False(t, matched[2].HasEmbeddedFacts)
	assert.Zero(t, matched[2].FactRelevanceScore)

	// Without query embedding: falls back to log-closeness DESC, putting Hub first.
	noEmb, err := s.MatchEntitiesInTextWithEmbedding(ctx, "Hub Specialist Sparse Irrelevant", nil, nil)
	require.NoError(t, err)
	require.Len(t, noEmb, 4)
	assert.Equal(t, "Hub", noEmb[0].CanonicalName)

	// Cap at 5 returned entities even when >5 match.
	extra := make([]EntityUpsertInput, 6)
	for i := range extra {
		extra[i] = EntityUpsertInput{CanonicalName: fmt.Sprintf("Extra-%d", i+1), Kind: "project"}
	}
	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{Entities: extra}))
	capped, err := s.MatchEntitiesInTextWithEmbedding(ctx, "Hub Specialist Sparse Irrelevant Extra-1 Extra-2 Extra-3 Extra-4 Extra-5 Extra-6", nil, nil)
	require.NoError(t, err)
	assert.Len(t, capped, 5)
	assert.Equal(t, "Hub", capped[0].CanonicalName)
}

func TestSortMatchedEntitiesByRelevance(t *testing.T) {
	t.Parallel()
	older := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
	newer := older.Add(time.Hour)

	entities := []MatchedEntity{
		{ID: 3, CanonicalName: "TieOld", ClosenessScore: 5, LastMentionedAt: older},
		{ID: 2, CanonicalName: "TieNewHighID", ClosenessScore: 5, LastMentionedAt: newer},
		{ID: 1, CanonicalName: "TieNewLowID", ClosenessScore: 5, LastMentionedAt: newer},
		{ID: 4, CanonicalName: "NegativeCloseness", ClosenessScore: -2, LastMentionedAt: newer},
	}
	sortMatchedEntitiesByRelevance(entities, false)
	assert.Equal(t, []string{"TieNewLowID", "TieNewHighID", "TieOld", "NegativeCloseness"}, []string{
		entities[0].CanonicalName,
		entities[1].CanonicalName,
		entities[2].CanonicalName,
		entities[3].CanonicalName,
	})

	// Zero closeness across all entities avoids division by zero when hasQueryEmbedding is true,
	// and equal blended scores break ties by LastMentionedAt DESC then ID ASC.
	zeroEntities := []MatchedEntity{
		{ID: 1, CanonicalName: "LowFact", ClosenessScore: 0, HasEmbeddedFacts: true, FactRelevanceScore: 0.2, LastMentionedAt: newer},
		{ID: 4, CanonicalName: "SparseOld", ClosenessScore: 0, HasEmbeddedFacts: false, LastMentionedAt: older},
		{ID: 3, CanonicalName: "SparseNewHighID", ClosenessScore: 0, HasEmbeddedFacts: false, LastMentionedAt: newer},
		{ID: 2, CanonicalName: "SparseNewLowID", ClosenessScore: 0, HasEmbeddedFacts: false, LastMentionedAt: newer},
		{ID: 5, CanonicalName: "HighFact", ClosenessScore: 0, HasEmbeddedFacts: true, FactRelevanceScore: 0.9, LastMentionedAt: older},
	}
	sortMatchedEntitiesByRelevance(zeroEntities, true)
	assert.Equal(t, []string{"HighFact", "SparseNewLowID", "SparseNewHighID", "SparseOld", "LowFact"}, []string{
		zeroEntities[0].CanonicalName,
		zeroEntities[1].CanonicalName,
		zeroEntities[2].CanonicalName,
		zeroEntities[3].CanonicalName,
		zeroEntities[4].CanonicalName,
	})
}

func TestSQLStore_QueryEntities_FactsLimitAndSnapshotCap(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := NewSQLStore(db)

	facts := make([]EntityFactUpsertInput, 105)
	for i := range facts {
		facts[i] = EntityFactUpsertInput{
			EntityName: "Encyclopedia",
			FactText:   fmt.Sprintf("Entry %03d", i+1),
		}
	}
	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{{CanonicalName: "Encyclopedia", Kind: "system"}},
		Facts:    facts,
	}))

	tests := []struct {
		name       string
		factsLimit int
		wantFacts  int
	}{
		{name: "DefaultIs50", factsLimit: 0, wantFacts: 50},
		{name: "NegativeDefaultsTo50", factsLimit: -3, wantFacts: 50},
		{name: "ExplicitLimitApplied", factsLimit: 7, wantFacts: 7},
		{name: "ClampedAt100", factsLimit: 250, wantFacts: 100},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := s.QueryEntities(ctx, EntityQueryFilter{Query: "Encyclopedia", FactsLimit: tc.factsLimit})
			require.NoError(t, err)
			require.Len(t, got, 1)
			assert.Len(t, got[0].Facts, tc.wantFacts)
		})
	}

	snap, err := s.GetEntityGraphSnapshot(ctx)
	require.NoError(t, err)
	require.Len(t, snap.Entities, 1)
	assert.Len(t, snap.Entities[0].Facts, 5)
}

func TestSQLStore_MergeDuplicateEntityFacts(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := NewSQLStore(db)

	fAlice, err := s.InsertFact(ctx, "Alice drinks matcha", angleEmbedding(0))
	require.NoError(t, err)
	fBob, err := s.InsertFact(ctx, "Bob drinks coffee", angleEmbedding(45))
	require.NoError(t, err)

	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{
			{CanonicalName: "Alice", Kind: "person"},
			{CanonicalName: "Bob", Kind: "person"},
		},
		Facts: []EntityFactUpsertInput{
			{EntityName: "Alice", FactText: "Keep without fact_id", Embedding: angleEmbedding(0)},
			{EntityName: "Alice", FactID: &fAlice, FactText: "Drop with fact_id"},
			{EntityName: "Alice", FactText: "Drop plain"},
			{EntityName: "Bob", FactID: &fBob, FactText: "Bob unrelated fact"},
		},
	}))

	idByText := func(text string) int64 {
		var id int64
		require.NoError(t, db.QueryRowContext(ctx, `SELECT id FROM entity_facts WHERE fact_text = $1`, text).Scan(&id))
		return id
	}
	keepID := idByText("Keep without fact_id")
	dropWithFID := idByText("Drop with fact_id")
	dropPlain := idByText("Drop plain")
	bobFactID := idByText("Bob unrelated fact")

	// Validation errors and no-op.
	assert.Error(t, s.MergeDuplicateEntityFacts(ctx, 0, []int64{dropPlain}, "merged", nil))
	assert.Error(t, s.MergeDuplicateEntityFacts(ctx, keepID, []int64{dropPlain}, "   ", nil))
	require.NoError(t, s.MergeDuplicateEntityFacts(ctx, keepID, []int64{keepID, 0, -1}, "ignored", nil))
	assert.ErrorIs(t, s.MergeDuplicateEntityFacts(ctx, 999999, []int64{dropPlain}, "merged", nil), ErrFactNotFound)

	// Merge Alice duplicates while also passing Bob's fact ID (must NOT delete Bob's fact).
	mergedEmb := angleEmbedding(15)
	require.NoError(t, s.MergeDuplicateEntityFacts(ctx, keepID, []int64{keepID, dropWithFID, dropWithFID, dropPlain, bobFactID}, "Alice drinks ceremonial matcha", mergedEmb))

	var gotText string
	var gotFID sql.NullInt64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT fact_text, fact_id FROM entity_facts WHERE id = $1`, keepID).Scan(&gotText, &gotFID))
	assert.Equal(t, "Alice drinks ceremonial matcha", gotText)
	require.True(t, gotFID.Valid)
	assert.Equal(t, fAlice, gotFID.Int64)

	// Confirm dropped same-entity rows are gone.
	var remainingAlice int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_facts WHERE id = ANY($1)`, []int64{dropWithFID, dropPlain}).Scan(&remainingAlice))
	assert.Equal(t, 0, remainingAlice)

	// Confirm cross-entity fact (Bob) is untouched.
	var bobText string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT fact_text FROM entity_facts WHERE id = $1`, bobFactID).Scan(&bobText))
	assert.Equal(t, "Bob unrelated fact", bobText)

	// When keepID already has fact_id and mergedEmbedding is nil, keepID's fact_id stays and embedding becomes NULL.
	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Facts: []EntityFactUpsertInput{{EntityName: "Alice", FactText: "Alice extra note"}},
	}))
	extraID := idByText("Alice extra note")
	require.NoError(t, s.MergeDuplicateEntityFacts(ctx, keepID, []int64{extraID}, "Alice merged again", nil))
	var embIsNull bool
	require.NoError(t, db.QueryRowContext(ctx, `SELECT fact_id, embedding IS NULL FROM entity_facts WHERE id = $1`, keepID).Scan(&gotFID, &embIsNull))
	require.True(t, gotFID.Valid)
	assert.Equal(t, fAlice, gotFID.Int64)
	assert.True(t, embIsNull)

	// Cross-entity-only drop must NOT copy Bob's fact_id onto a NULL keepID.
	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Facts: []EntityFactUpsertInput{{EntityName: "Alice", FactText: "Alice null fid"}},
	}))
	nullKeepID := idByText("Alice null fid")
	require.NoError(t, s.MergeDuplicateEntityFacts(ctx, nullKeepID, []int64{bobFactID}, "Alice still null fid", nil))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT fact_id FROM entity_facts WHERE id = $1`, nullKeepID).Scan(&gotFID))
	assert.False(t, gotFID.Valid)

	// Nil store, closed DB, and missing table error paths.
	var nilStore *SQLStore
	assert.Error(t, nilStore.MergeDuplicateEntityFacts(ctx, keepID, []int64{dropPlain}, "x", nil))
	closedDB := newTestDB(t)
	require.NoError(t, closedDB.Close())
	assert.Error(t, NewSQLStore(closedDB).MergeDuplicateEntityFacts(ctx, keepID, []int64{dropPlain}, "x", nil))
	brokenDB := newTestDB(t)
	_, err = brokenDB.ExecContext(ctx, `DROP TABLE entity_facts`)
	require.NoError(t, err)
	assert.Error(t, NewSQLStore(brokenDB).MergeDuplicateEntityFacts(ctx, keepID, []int64{dropPlain}, "x", nil))
}

func TestSQLStore_FindNearestScoredEntityFacts(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := NewSQLStore(db)

	ref := time.Date(2026, 2, 10, 12, 0, 0, 0, time.UTC)
	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{
			{CanonicalName: "Alice", Kind: "person", Aliases: []string{"Ali", "A-Dog"}},
			{CanonicalName: "Bob", Kind: "person"},
		},
	}))

	var aliceID, bobID int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT id FROM entities WHERE canonical_name = 'Alice'`).Scan(&aliceID))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT id FROM entities WHERE canonical_name = 'Bob'`).Scan(&bobID))

	// Insert fixture rows directly so UpsertEntityGraph's 0.88 semantic dedup does not collapse
	// identical/near-identical vectors used to verify ordering, tie-breaking, and limit defaults.
	seedRows := []struct {
		entityID int64
		text     string
		emb      []float32
		threadID string
		updated  time.Time
	}{
		{aliceID, "Exact match old", angleEmbedding(0), "t-old", ref.Add(-time.Hour)},
		{aliceID, "Exact match new", angleEmbedding(0), "t-new", ref},
		{aliceID, "Close match", angleEmbedding(25.84), "t-close", ref.Add(-2 * time.Hour)},
		{aliceID, "Medium match", angleEmbedding(50), "t-med", ref.Add(-2 * time.Hour)},
		{aliceID, "Low match", angleEmbedding(60), "t-low", ref.Add(-2 * time.Hour)},
		{aliceID, "Distant match", angleEmbedding(90), "t-far", ref.Add(-2 * time.Hour)},
		{aliceID, "Unembedded match", nil, "t-nil", ref},
		{bobID, "Bob identical vector", angleEmbedding(0), "t-bob", ref},
	}
	for _, r := range seedRows {
		_, err := db.ExecContext(
			ctx,
			`INSERT INTO entity_facts (entity_id, fact_text, embedding, source_thread_id, updated_at) VALUES ($1, $2, $3::vector(384), $4, $5)`,
			r.entityID, r.text, nullableVector(r.emb), r.threadID, r.updated,
		)
		require.NoError(t, err)
	}
	var err error

	// Canonical name and alias lookups are case-insensitive and isolate Bob's identical embedding.
	tests := []struct {
		name       string
		entityName string
		limit      int
		minSim     float64
		wantTexts  []string
		wantTopMin float64
	}{
		{
			name:       "CanonicalNameDefaultLimit5AndTieBreak",
			entityName: "  aLiCe  ",
			limit:      0,
			minSim:     0.40,
			wantTexts:  []string{"Exact match new", "Exact match old", "Close match", "Medium match", "Low match"},
			wantTopMin: 0.999,
		},
		{
			name:       "AliasLookupAppliesMinSimCutoff",
			entityName: "a-dog",
			limit:      5,
			minSim:     0.60,
			wantTexts:  []string{"Exact match new", "Exact match old", "Close match", "Medium match"},
			wantTopMin: 0.999,
		},
		{
			name:       "ExplicitLimitCapsResults",
			entityName: "ali",
			limit:      2,
			minSim:     0.10,
			wantTexts:  []string{"Exact match new", "Exact match old"},
			wantTopMin: 0.999,
		},
		{
			name:       "OtherEntityIsIsolated",
			entityName: "Bob",
			limit:      5,
			minSim:     0.0,
			wantTexts:  []string{"Bob identical vector"},
			wantTopMin: 0.999,
		},
		{
			name:       "UnknownEntityReturnsEmpty",
			entityName: "Charlie",
			limit:      5,
			minSim:     0.60,
			wantTexts:  []string{},
			wantTopMin: 0.0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, findErr := s.FindNearestScoredEntityFacts(ctx, tc.entityName, angleEmbedding(0), tc.limit, tc.minSim)
			require.NoError(t, findErr)
			require.NotNil(t, got)
			gotTexts := make([]string, len(got))
			for i, item := range got {
				gotTexts[i] = item.Fact.FactText
			}
			assert.Equal(t, tc.wantTexts, gotTexts)
			if len(got) > 0 {
				assert.GreaterOrEqual(t, got[0].Score, tc.wantTopMin)
				if tc.entityName == "  aLiCe  " {
					assert.Equal(t, "t-new", got[0].Fact.SourceThreadID)
					assert.True(t, got[0].Fact.LastReinforcedAt.UTC().Equal(ref))
					assert.False(t, got[0].Fact.CreatedAt.IsZero())
					assert.Positive(t, got[0].Fact.ID)
				}
			}
		})
	}

	// Unknown entity lookup must NOT create any row in entities.
	var entityCount int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entities`).Scan(&entityCount))
	assert.Equal(t, 2, entityCount)

	// Validation errors.
	_, err = s.FindNearestScoredEntityFacts(ctx, "   ", angleEmbedding(0), 5, 0.60)
	assert.Error(t, err)
	_, err = s.FindNearestScoredEntityFacts(ctx, "Alice", []float32{1, 2}, 5, 0.60)
	assert.Error(t, err)

	// Nil store, closed pool, and missing table errors.
	var nilStore *SQLStore
	_, err = nilStore.FindNearestScoredEntityFacts(ctx, "Alice", angleEmbedding(0), 5, 0.60)
	assert.Error(t, err)

	closedDB := newTestDB(t)
	require.NoError(t, closedDB.Close())
	_, err = NewSQLStore(closedDB).FindNearestScoredEntityFacts(ctx, "Alice", angleEmbedding(0), 5, 0.60)
	assert.Error(t, err)

	noAliasDB := newTestDB(t)
	_, err = noAliasDB.ExecContext(ctx, `DROP TABLE entity_aliases`)
	require.NoError(t, err)
	_, err = NewSQLStore(noAliasDB).FindNearestScoredEntityFacts(ctx, "Alice", angleEmbedding(0), 5, 0.60)
	assert.Error(t, err)

	noFactsDB := newTestDB(t)
	noFactsStore := NewSQLStore(noFactsDB)
	require.NoError(t, noFactsStore.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{{CanonicalName: "Alice", Kind: "person"}},
	}))
	_, err = noFactsDB.ExecContext(ctx, `DROP TABLE entity_facts`)
	require.NoError(t, err)
	_, err = noFactsStore.FindNearestScoredEntityFacts(ctx, "Alice", angleEmbedding(0), 5, 0.60)
	assert.Error(t, err)
}

func TestSQLStore_UpdateEntityFact(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := NewSQLStore(db)

	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{{CanonicalName: "Alice", Kind: "person"}},
		Facts:    []EntityFactUpsertInput{{EntityName: "Alice", FactText: "Old text", Embedding: angleEmbedding(0)}},
	}))
	var id int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT id FROM entity_facts WHERE fact_text = 'Old text'`).Scan(&id))

	oldTime := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	_, err := db.ExecContext(ctx, `UPDATE entity_facts SET updated_at = $1 WHERE id = $2`, oldTime, id)
	require.NoError(t, err)

	require.NoError(t, s.UpdateEntityFact(ctx, id, "  New text  ", angleEmbedding(45)))
	var gotText string
	var gotUpdated time.Time
	var embIsNull bool
	require.NoError(t, db.QueryRowContext(ctx, `SELECT fact_text, updated_at, embedding IS NULL FROM entity_facts WHERE id = $1`, id).Scan(&gotText, &gotUpdated, &embIsNull))
	assert.Equal(t, "New text", gotText)
	assert.True(t, gotUpdated.After(oldTime))
	assert.False(t, embIsNull)

	// Nil embedding clears embedding to NULL.
	require.NoError(t, s.UpdateEntityFact(ctx, id, "No embedding text", nil))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT fact_text, embedding IS NULL FROM entity_facts WHERE id = $1`, id).Scan(&gotText, &embIsNull))
	assert.Equal(t, "No embedding text", gotText)
	assert.True(t, embIsNull)

	// Validation, not-found, nil store, and closed pool errors.
	assert.Error(t, s.UpdateEntityFact(ctx, 0, "valid", angleEmbedding(0)))
	assert.Error(t, s.UpdateEntityFact(ctx, id, "   ", angleEmbedding(0)))
	assert.ErrorIs(t, s.UpdateEntityFact(ctx, 999999, "valid", angleEmbedding(0)), ErrFactNotFound)

	var nilStore *SQLStore
	assert.Error(t, nilStore.UpdateEntityFact(ctx, id, "valid", angleEmbedding(0)))
	closedDB := newTestDB(t)
	require.NoError(t, closedDB.Close())
	assert.Error(t, NewSQLStore(closedDB).UpdateEntityFact(ctx, id, "valid", angleEmbedding(0)))
}

func TestSQLStore_ReinforceEntityFact(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := NewSQLStore(db)

	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{{CanonicalName: "Alice", Kind: "person"}},
		Facts:    []EntityFactUpsertInput{{EntityName: "Alice", FactText: "Loves oolong", Embedding: angleEmbedding(0)}},
	}))
	var id int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT id FROM entity_facts WHERE fact_text = 'Loves oolong'`).Scan(&id))

	oldTime := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	_, err := db.ExecContext(ctx, `UPDATE entity_facts SET updated_at = $1 WHERE id = $2`, oldTime, id)
	require.NoError(t, err)

	require.NoError(t, s.ReinforceEntityFact(ctx, id))
	var gotText string
	var gotUpdated time.Time
	require.NoError(t, db.QueryRowContext(ctx, `SELECT fact_text, updated_at FROM entity_facts WHERE id = $1`, id).Scan(&gotText, &gotUpdated))
	assert.Equal(t, "Loves oolong", gotText)
	assert.True(t, gotUpdated.After(oldTime))

	// Validation, not-found, nil store, and closed pool errors.
	assert.Error(t, s.ReinforceEntityFact(ctx, 0))
	assert.ErrorIs(t, s.ReinforceEntityFact(ctx, 999999), ErrFactNotFound)

	var nilStore *SQLStore
	assert.Error(t, nilStore.ReinforceEntityFact(ctx, id))
	closedDB := newTestDB(t)
	require.NoError(t, closedDB.Close())
	assert.Error(t, NewSQLStore(closedDB).ReinforceEntityFact(ctx, id))
}

func TestSQLStore_DeleteEntityFact(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := NewSQLStore(db)

	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{{CanonicalName: "Alice", Kind: "person"}},
		Facts: []EntityFactUpsertInput{
			{EntityName: "Alice", FactText: "Delete me", Embedding: angleEmbedding(0)},
			{EntityName: "Alice", FactText: "Keep me", Embedding: angleEmbedding(30)},
		},
	}))
	var deleteID int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT id FROM entity_facts WHERE fact_text = 'Delete me'`).Scan(&deleteID))

	require.NoError(t, s.DeleteEntityFact(ctx, deleteID))
	assert.ErrorIs(t, s.DeleteEntityFact(ctx, deleteID), ErrFactNotFound)

	var remaining int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_facts WHERE fact_text = 'Keep me'`).Scan(&remaining))
	assert.Equal(t, 1, remaining)

	// Validation, not-found, nil store, and closed pool errors.
	assert.Error(t, s.DeleteEntityFact(ctx, 0))
	assert.ErrorIs(t, s.DeleteEntityFact(ctx, 999999), ErrFactNotFound)

	var nilStore *SQLStore
	assert.Error(t, nilStore.DeleteEntityFact(ctx, 1))
	closedDB := newTestDB(t)
	require.NoError(t, closedDB.Close())
	assert.Error(t, NewSQLStore(closedDB).DeleteEntityFact(ctx, 1))
}
