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
	noMatch, err := s.MatchEntitiesInTextWithEmbedding(ctx, "No known entity here", func(_ context.Context) []float32 {
		calls++
		return angleEmbedding(0)
	})
	require.NoError(t, err)
	assert.Empty(t, noMatch)
	assert.Equal(t, 0, calls)

	// Table-driven ranking vs graceful fallback behavior.
	tests := []struct {
		name      string
		embedMode string // "valid", "nil", "short"
		wantCalls int
		wantOrder []string
	}{
		{
			name:      "ValidEmbeddingRanksCosineAndNullsLast",
			embedMode: "valid",
			wantCalls: 1,
			wantOrder: []string{"Old exact match", "Fresh distant match", "Newest unembedded"},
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
			matched, matchErr := s.MatchEntitiesInTextWithEmbedding(ctx, "Ask Alice about tea", func(_ context.Context) []float32 {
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
			gotTexts := make([]string, len(matched[0].Facts))
			for i, f := range matched[0].Facts {
				gotTexts[i] = f.FactText
			}
			assert.Equal(t, tc.wantOrder, gotTexts)
		})
	}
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
