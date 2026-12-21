package store

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSQLStore_UpsertEntityGraph_BlockedAliasMapsInBatchWithoutCreatingEntity(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := NewSQLStore(db)

	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{
			{CanonicalName: "Golang", Kind: "project", Aliases: []string{"go"}},
			{CanonicalName: "Home", Kind: "place"},
			{CanonicalName: "Remote", Kind: "project", Aliases: []string{"home"}},
		},
		Facts: []EntityFactUpsertInput{{EntityName: "go", FactText: "Compiles to static binaries"}, {EntityName: "home", FactText: "Primary residence"}},
	}))

	var goEntities, goAliases int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entities WHERE LOWER(canonical_name) = 'go'`).Scan(&goEntities))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_aliases WHERE LOWER(alias) = 'go'`).Scan(&goAliases))
	assert.Zero(t, goEntities)
	assert.Zero(t, goAliases)

	for _, tc := range []struct {
		query, want string
	}{{"Golang", "Compiles to static binaries"}, {"Home", "Primary residence"}, {"Remote", ""}} {
		matched, err := s.QueryEntities(ctx, EntityQueryFilter{Query: tc.query})
		require.NoError(t, err)
		require.Len(t, matched, 1)
		if tc.want == "" {
			assert.Empty(t, matched[0].Facts)
			continue
		}
		require.Len(t, matched[0].Facts, 1)
		assert.Equal(t, tc.want, matched[0].Facts[0].FactText)
	}
}

func TestSQLStore_UpsertEntityGraph_BlockedAliasRespectsPersistedOwner(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := NewSQLStore(db)

	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{
			{CanonicalName: "GolangLegacy", Kind: "project"},
			{CanonicalName: "Home", Kind: "place"},
		},
	}))
	var legacyID int64
	require.NoError(t, db.QueryRowContext(ctx, `SELECT id FROM entities WHERE canonical_name = 'GolangLegacy'`).Scan(&legacyID))
	_, err := db.ExecContext(ctx, `INSERT INTO entity_aliases (entity_id, alias) VALUES ($1, 'go')`, legacyID)
	require.NoError(t, err)

	require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
		Entities: []EntityUpsertInput{
			{CanonicalName: "OtherLang", Kind: "project", Aliases: []string{"go"}},
			{CanonicalName: "Remote", Kind: "project", Aliases: []string{"home"}},
		},
		Facts: []EntityFactUpsertInput{
			{EntityName: "go", FactText: "Legacy alias owner fact"},
			{EntityName: "home", FactText: "Persisted canonical home fact"},
		},
	}))

	for _, tc := range []struct {
		query, want string
	}{
		{"GolangLegacy", "Legacy alias owner fact"},
		{"OtherLang", ""},
		{"Home", "Persisted canonical home fact"},
		{"Remote", ""},
	} {
		matched, qErr := s.QueryEntities(ctx, EntityQueryFilter{Query: tc.query})
		require.NoError(t, qErr)
		require.Len(t, matched, 1)
		if tc.want == "" {
			assert.Empty(t, matched[0].Facts)
			continue
		}
		require.Len(t, matched[0].Facts, 1)
		assert.Equal(t, tc.want, matched[0].Facts[0].FactText)
	}

	var goOwner string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT e.canonical_name FROM entity_aliases ea JOIN entities e ON e.id = ea.entity_id WHERE LOWER(ea.alias) = 'go'`).Scan(&goOwner))
	assert.Equal(t, "GolangLegacy", goOwner)

	var homeAliases int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM entity_aliases WHERE LOWER(alias) = 'home'`).Scan(&homeAliases))
	assert.Zero(t, homeAliases)
}

func TestSQLStore_UpsertEntity_AliasLookupErrors(t *testing.T) {
	t.Parallel()

	t.Run("MissingEntityAliasesTable", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		db := newTestDB(t)
		s := NewSQLStore(db)
		_, err := db.ExecContext(ctx, `DROP TABLE entity_aliases`)
		require.NoError(t, err)
		assert.Error(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
			Entities: []EntityUpsertInput{{CanonicalName: "UnknownAlias"}},
		}))
	})

	t.Run("MissingEntitiesTable", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		db := newTestDB(t)
		s := NewSQLStore(db)
		_, err := db.ExecContext(ctx, `DROP TABLE entities CASCADE`)
		require.NoError(t, err)
		assert.Error(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
			Entities: []EntityUpsertInput{{CanonicalName: "UnknownEntity"}},
		}))
	})

	t.Run("BlockedAliasLookupFailure", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		db := newTestDB(t)
		s := NewSQLStore(db)
		_, err := db.ExecContext(ctx, `DROP TABLE entity_aliases`)
		require.NoError(t, err)
		nameToID := map[string]int64{}
		assert.Error(t, s.upsertEntityAliases(ctx, nameToID, 1, []string{"", "go"}, false))
	})
}
