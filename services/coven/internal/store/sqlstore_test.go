package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pgvector/pgvector-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pgtest"
	"github.com/azylman/aerial/services/coven/internal/config"
)

// sqlstoreFact is one facts row seeded through the production InsertFact.
// deg places the embedding with angleEmbedding; count and ageDays then set
// reinforce_count and last_reinforced_at (ageDays before a shared reference
// instant, so equal ages tie exactly).
type sqlstoreFact struct {
	text    string
	deg     float64
	count   int
	ageDays int
}

// sqlstoreScored is an expected (fact text, score) result.
type sqlstoreScored struct {
	text  string
	score float64
}

// sqlstoreWatermark is one extraction_watermarks row.
type sqlstoreWatermark struct {
	agent     string
	thread    string
	rowID     int64
	extracted bool
}

const sqlstoreScoreTolerance = 1e-4

// sqlstoreSabotagePaginateSelect fails only the GetFactsPaginated row select
// (COUNT(*) does not read reinforce_count).
const sqlstoreSabotagePaginateSelect = `ALTER TABLE facts DROP COLUMN reinforce_count`

// seedSQLStoreFacts inserts facts through InsertFact and returns their ids.
func seedSQLStoreFacts(t *testing.T, store *SQLStore, facts ...sqlstoreFact) []int64 {
	t.Helper()
	ref := time.Now().UTC().Truncate(time.Second)
	ids := make([]int64, 0, len(facts))
	for _, f := range facts {
		id, err := store.InsertFact(context.Background(), f.text, angleEmbedding(f.deg))
		require.NoError(t, err, "seed fact %q", f.text)
		execSQL(t, store.DB(), `UPDATE facts SET reinforce_count = $1, last_reinforced_at = $2 WHERE id = $3`, max(f.count, 1), ref.AddDate(0, 0, -f.ageDays), id)
		ids = append(ids, id)
	}
	return ids
}

// sqlstoreTestStore returns a real store with sabotage applied after facts are
// seeded, or a nil-db store when nilDB is set.
func sqlstoreTestStore(t *testing.T, nilDB bool, sabotage string, facts ...sqlstoreFact) *SQLStore {
	t.Helper()
	if nilDB {
		return &SQLStore{}
	}
	store := newTestStore(t)
	seedSQLStoreFacts(t, store, facts...)
	execSQL(t, store.DB(), sabotage)
	return store
}

func assertSQLStoreErr(t *testing.T, err error, wantErr bool, wantIs error) {
	t.Helper()
	switch {
	case wantIs != nil:
		require.ErrorIs(t, err, wantIs)
	case wantErr:
		require.Error(t, err)
	default:
		require.NoError(t, err)
	}
}

func assertScoredTexts(t *testing.T, gotTexts []string, gotScores []float64, want []sqlstoreScored) {
	t.Helper()
	require.Len(t, gotTexts, len(want), "results = %q (scores %v), want %v", gotTexts, gotScores, want)
	for i, w := range want {
		assert.Equal(t, w.text, gotTexts[i], "result[%d] text", i)
		assert.InDelta(t, w.score, gotScores[i], sqlstoreScoreTolerance, "result[%d] score (%q)", i, gotTexts[i])
	}
}

func TestSQLStore_ConstructorsAndSetters(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		nilStore  bool
		setStack  string
		wantStack string
	}{
		{name: "config.DefaultStack", wantStack: config.DefaultStack},
		{name: "CustomStack", setStack: "agent-alpha", wantStack: "agent-alpha"},
		{name: "StackWithWhitespace", setStack: "  agent-beta  ", wantStack: "agent-beta"},
		{name: "WhitespaceStackResetsToDefault", setStack: "   ", wantStack: config.DefaultStack},
		{name: "NilStoreFallback", nilStore: true, setStack: "agent-alpha", wantStack: config.DefaultStack},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := newTestDB(t)
			store := NewSQLStore(db)
			if tc.nilStore {
				store = nil
			}
			store.SetStack(tc.setStack)
			ic := NewIndexerClient("http://transcripts", "test", "", nil)
			store.SetIndexerClient(ic)
			assert.Equal(t, tc.wantStack, store.effectiveStack(), "effectiveStack()")
			if tc.nilStore {
				assert.Nil(t, store.DB(), "DB()")
				return
			}
			assert.Same(t, db, store.DB(), "DB()")
			assert.Same(t, ic, store.indexerClient, "indexerClient")
		})
	}
}

func TestSQLStore_WithPinnedConn(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	s := NewSQLStore(db)

	// nil receiver
	var nilStore *SQLStore
	assert.Nil(t, nilStore.WithPinnedConn(nil), "nilStore.WithPinnedConn(nil)")

	// with nil conn
	assert.Same(t, s, s.WithPinnedConn(nil), "s.WithPinnedConn(nil)")

	// with real pinned conn
	conn, err := db.Conn(context.Background())
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })

	withConn := s.WithPinnedConn(conn)
	require.NotNil(t, withConn, "expected non-nil cloned store")
	require.NotSame(t, s, withConn, "expected cloned store")
	sqlStore, ok := withConn.(*SQLStore)
	require.True(t, ok, "expected *SQLStore, got %T", withConn)
	assert.Same(t, conn, sqlStore.DB(), "DB()")
}

// sqlstoreHandle builds the DBTX fixture for TestSQLStore_Conn.
func sqlstoreHandle(t *testing.T, kind string) (DBTX, *sql.Conn) {
	t.Helper()
	db := newTestDB(t)
	switch kind {
	case "db":
		return db, nil
	case "conn":
		conn, err := db.Conn(context.Background())
		require.NoError(t, err, "pin conn")
		t.Cleanup(func() { _ = conn.Close() })
		return conn, conn
	case "tx":
		tx, err := db.BeginTx(context.Background(), nil)
		require.NoError(t, err, "begin")
		t.Cleanup(func() { _ = tx.Rollback() })
		return tx, nil
	}
	return nil, nil
}

func TestSQLStore_Conn(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		nilStore bool
		handle   string
		wantSame bool
		wantErr  bool
		wantIs   error
	}{
		{name: "PoolPinsUsableConn", handle: "db"},
		{name: "PinnedConnReturnsItself", handle: "conn", wantSame: true},
		{name: "TxIsNotPinnable", handle: "tx", wantIs: ErrNoPinnedConn},
		{name: "NilDB", handle: "", wantErr: true},
		{name: "NilStore", nilStore: true, handle: "db", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			handle, pinned := sqlstoreHandle(t, tc.handle)
			store := &SQLStore{db: handle}
			if tc.nilStore {
				store = nil
			}
			conn, err := store.Conn(ctx)
			assertSQLStoreErr(t, err, tc.wantErr, tc.wantIs)
			if err != nil {
				assert.Nil(t, conn, "Conn() on error")
				return
			}
			assert.Equal(t, tc.wantSame, conn == pinned, "Conn() same as pinned")
			var one int
			err = conn.QueryRowContext(ctx, `SELECT 1`).Scan(&one)
			assert.NoError(t, err, "pinned conn SELECT 1")
			assert.Equal(t, 1, one, "pinned conn SELECT 1")
			if !tc.wantSame {
				_ = conn.Close()
			}
		})
	}
}

func TestSQLStore_InsertFact(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		nilDB       bool
		stack       string
		factText    string
		emb         []float32
		sourceAgent []string
		sabotage    string
		wantErr     bool
		wantText    string
		wantAgent   string
	}{
		{name: "NilDBError", nilDB: true, factText: "valid", emb: angleEmbedding(0), wantErr: true},
		{name: "EmptyFactText", factText: "   ", emb: angleEmbedding(0), wantErr: true},
		{name: "InvalidEmbeddingDim", factText: "valid", emb: make([]float32, 10), wantErr: true},
		{name: "InsertError", factText: "valid fact", emb: angleEmbedding(0), sabotage: sabotageInsertFact, wantErr: true},
		{name: "config.DefaultStackTrimmed", factText: "  User drinks matcha  ", emb: angleEmbedding(0), wantText: "User drinks matcha", wantAgent: "aerial"},
		{name: "StoreStack", stack: "agent-beta", factText: "User owns a kayak", emb: angleEmbedding(30), wantText: "User owns a kayak", wantAgent: "agent-beta"},
		{name: "ExplicitSourceAgent", stack: "agent-beta", factText: "User likes sushi", emb: angleEmbedding(60), sourceAgent: []string{"  agent-x  "}, wantText: "User likes sushi", wantAgent: "agent-x"},
		{name: "BlankSourceAgentFallsBack", factText: "User likes tea", emb: angleEmbedding(60), sourceAgent: []string{"  "}, wantText: "User likes tea", wantAgent: "aerial"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			store := sqlstoreTestStore(t, tc.nilDB, tc.sabotage)
			if tc.stack != "" {
				store.SetStack(tc.stack)
			}
			id, err := store.InsertFact(ctx, tc.factText, tc.emb, tc.sourceAgent...)
			assertSQLStoreErr(t, err, tc.wantErr, nil)
			if tc.wantErr {
				return
			}
			var text, agent string
			var count int
			var sameTimes bool
			err = store.DB().QueryRowContext(ctx, `SELECT fact_text, reinforce_count, source_agent, created_at = last_reinforced_at FROM facts WHERE id = $1`, id).Scan(&text, &count, &agent, &sameTimes)
			require.NoError(t, err, "read back fact %d", id)
			assert.Equal(t, tc.wantText, text, "fact_text")
			assert.Equal(t, 1, count, "reinforce_count")
			assert.Equal(t, tc.wantAgent, agent, "source_agent")
			assert.True(t, sameTimes, "created_at = last_reinforced_at")
		})
	}
}

// sqlstoreMissingFactID never exists in a test database.
const sqlstoreMissingFactID int64 = 987654321

func TestSQLStore_UpdateFact(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		nilDB     bool
		id        int64 // 0 = the seeded fact
		factText  string
		emb       []float32
		sabotage  string
		wantErr   bool
		wantIs    error
		wantText  string
		wantCount int
	}{
		{name: "NilDBError", nilDB: true, factText: "valid", emb: testEmbeddingAt(5, 1), wantErr: true},
		{name: "EmptyFactText", factText: " ", emb: testEmbeddingAt(5, 1), wantErr: true, wantText: "User drinks coffee", wantCount: 1},
		{name: "InvalidEmbeddingDim", factText: "valid", emb: make([]float32, 10), wantErr: true, wantText: "User drinks coffee", wantCount: 1},
		{name: "ExecError", factText: "User drinks matcha", emb: testEmbeddingAt(5, 1), sabotage: sabotageUpdateFact, wantErr: true, wantText: "User drinks coffee", wantCount: 1},
		{name: "NotFound", id: sqlstoreMissingFactID, factText: "User drinks matcha", emb: testEmbeddingAt(5, 1), wantIs: ErrFactNotFound, wantText: "User drinks coffee", wantCount: 1},
		{name: "SuccessRewritesAndReinforces", factText: "  User drinks matcha ", emb: testEmbeddingAt(5, 1), wantText: "User drinks matcha", wantCount: 2},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			if tc.nilDB {
				assertSQLStoreErr(t, (&SQLStore{}).UpdateFact(ctx, 1, tc.factText, tc.emb), true, nil)
				return
			}
			store := newTestStore(t)
			seeded, err := store.InsertFact(ctx, "User drinks coffee", testEmbeddingAt(0, 1))
			require.NoError(t, err, "seed")
			execSQL(t, store.DB(), tc.sabotage)
			id := tc.id
			if id == 0 {
				id = seeded
			}
			assertSQLStoreErr(t, store.UpdateFact(ctx, id, tc.factText, tc.emb), tc.wantErr, tc.wantIs)
			var text string
			var count int
			var simToNew float64
			err = store.DB().QueryRowContext(ctx, `SELECT fact_text, reinforce_count, 1 - (embedding <=> $2) FROM facts WHERE id = $1`, seeded, pgvector.NewVector(testEmbeddingAt(5, 1))).Scan(&text, &count, &simToNew)
			require.NoError(t, err, "read back")
			wantSim := 0.0
			if tc.wantCount == 2 {
				wantSim = 1
			}
			assert.Equal(t, tc.wantText, text, "fact_text")
			assert.Equal(t, tc.wantCount, count, "reinforce_count")
			assert.InDelta(t, wantSim, simToNew, sqlstoreScoreTolerance, "similarity to new embedding")
		})
	}
}

func TestSQLStore_ReinforceFact(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		nilDB          bool
		id             int64 // 0 = the seeded fact
		sabotage       string
		wantErr        bool
		wantIs         error
		wantCount      int
		wantReinforced bool
	}{
		{name: "NilDBError", nilDB: true, wantErr: true},
		{name: "ExecError", sabotage: sabotageReinforceFact, wantErr: true, wantCount: 1},
		{name: "NotFound", id: sqlstoreMissingFactID, wantIs: ErrFactNotFound, wantCount: 1},
		{name: "SuccessBumpsCountAndTime", wantCount: 2, wantReinforced: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			if tc.nilDB {
				assertSQLStoreErr(t, (&SQLStore{}).ReinforceFact(ctx, 1), true, nil)
				return
			}
			store := newTestStore(t)
			seeded := seedSQLStoreFacts(t, store, sqlstoreFact{text: "User drinks coffee", ageDays: 400})[0]
			execSQL(t, store.DB(), tc.sabotage)
			id := tc.id
			if id == 0 {
				id = seeded
			}
			assertSQLStoreErr(t, store.ReinforceFact(ctx, id), tc.wantErr, tc.wantIs)
			var count int
			var fresh bool
			err := store.DB().QueryRowContext(ctx, `SELECT reinforce_count, last_reinforced_at > now() - interval '1 day' FROM facts WHERE id = $1`, seeded).Scan(&count, &fresh)
			require.NoError(t, err, "read back")
			assert.Equal(t, tc.wantCount, count, "reinforce_count")
			assert.Equal(t, tc.wantReinforced, fresh, "reinforced today")
		})
	}
}

func TestSQLStore_DeleteFact(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		nilDB    bool
		id       int64 // 0 = the seeded fact
		sabotage string
		wantErr  bool
		wantIs   error
		wantLeft int
	}{
		{name: "NilDBError", nilDB: true, wantErr: true},
		{name: "ExecError", sabotage: sabotageDeleteFact, wantErr: true, wantLeft: 1},
		{name: "NotFound", id: sqlstoreMissingFactID, wantIs: ErrFactNotFound, wantLeft: 1},
		{name: "SuccessRemovesRow", wantLeft: 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			if tc.nilDB {
				assertSQLStoreErr(t, (&SQLStore{}).DeleteFact(ctx, 1), true, nil)
				return
			}
			store := newTestStore(t)
			seeded := seedSQLStoreFacts(t, store, sqlstoreFact{text: "User drinks coffee"})[0]
			execSQL(t, store.DB(), tc.sabotage)
			id := tc.id
			if id == 0 {
				id = seeded
			}
			assertSQLStoreErr(t, store.DeleteFact(ctx, id), tc.wantErr, tc.wantIs)
			var left int
			err := store.DB().QueryRowContext(ctx, `SELECT count(*) FROM facts`).Scan(&left)
			require.NoError(t, err, "count")
			assert.Equal(t, tc.wantLeft, left, "facts left")
		})
	}
}

// sqlstoreDupFacts sit at 25.84° (cos = 0.9 to 0°) and 60° (cos = 0.5).
var sqlstoreDupFacts = []sqlstoreFact{
	{text: "User drinks matcha daily", deg: 25.84, count: 3},
	{text: "User owns a kayak", deg: 60},
}

func TestSQLStore_FindDuplicateFact(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		nilDB     bool
		facts     []sqlstoreFact
		emb       []float32
		minSim    float64
		sabotage  string
		wantErr   bool
		wantText  string // "" = no duplicate returned
		wantCount int
		wantSim   float64
	}{
		{name: "NilDBError", nilDB: true, emb: angleEmbedding(0), wantErr: true},
		{name: "ShortEmbeddingReturnsNil", facts: sqlstoreDupFacts, emb: make([]float32, 10)},
		{name: "EmptyTableReturnsNil", emb: angleEmbedding(0), minSim: 0.1},
		{name: "QueryError", facts: sqlstoreDupFacts, emb: angleEmbedding(0), sabotage: sabotageFacts, wantErr: true},
		{name: "NearestAboveMin", facts: sqlstoreDupFacts, emb: angleEmbedding(0), minSim: 0.85, wantText: "User drinks matcha daily", wantCount: 3, wantSim: 0.9},
		{name: "DefaultMinSimIs085", facts: sqlstoreDupFacts, emb: angleEmbedding(0), wantText: "User drinks matcha daily", wantCount: 3, wantSim: 0.9},
		{name: "NearestBelowMinReportsSim", facts: sqlstoreDupFacts, emb: angleEmbedding(0), minSim: 0.95, wantSim: 0.9},
		{name: "OtherNeighbour", facts: sqlstoreDupFacts, emb: angleEmbedding(60), minSim: 0.99, wantText: "User owns a kayak", wantCount: 1, wantSim: 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := sqlstoreTestStore(t, tc.nilDB, tc.sabotage, tc.facts...)
			dup, sim, err := store.FindDuplicateFact(context.Background(), tc.emb, tc.minSim)
			assertSQLStoreErr(t, err, tc.wantErr, nil)
			assert.InDelta(t, tc.wantSim, sim, sqlstoreScoreTolerance, "sim")
			gotText := ""
			if dup != nil {
				gotText = dup.FactText
				assert.Equal(t, tc.wantCount, dup.ReinforceCount, "dup reinforce count")
				assert.False(t, dup.CreatedAt.IsZero(), "dup CreatedAt should be non-zero")
				assert.False(t, dup.LastReinforcedAt.IsZero(), "dup LastReinforcedAt should be non-zero")
			}
			assert.Equal(t, tc.wantText, gotText, "dup text")
		})
	}
}

// sqlstoreRankingFacts against query angleEmbedding(0) + text "kayak".
// Expected score = (GREATEST(0, cos(deg)) + 0.05 * bm25/(bm25+6)) * (1+0.05*ln(1+count)) * (0.90+0.10*(1+days/30)^-0.35).
// Tea at 90° has cos=0 and bm25=0 so it is filtered out by DefaultMinScore=0.08.
var sqlstoreRankingFacts = []sqlstoreFact{
	{text: "User drinks matcha", deg: 0},
	{text: "User owns a kayak and a spare kayak", deg: 10},
	{text: "User likes sushi", deg: 20, count: 10},
	{text: "User sails a kayak", deg: 30, ageDays: 14},
	{text: "User brews tea", deg: 90},
}

func TestExtractQueryLexemes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		input string
		want  []string
	}{
		{name: "Empty", input: "", want: []string{}},
		{name: "WhitespaceOnly", input: "   \t\n ", want: []string{}},
		{name: "PunctuationAndStopwordsOnly", input: "the, and! of? a / to", want: []string{}},
		{name: "DropsSingleCharAndStopwords", input: "I need a coffee and an espresso", want: []string{"coffee", "espresso"}},
		{name: "LowercasesSanitizesAndDeduplicates", input: "Owner's Espresso, ESPRESSO-grinder & Grinder!", want: []string{"'owner''s'", "owner", "espresso", "'espresso-grinder'", "grinder"}},
		{name: "PreservesFilenamesPathsAndVersions", input: "Check config.yaml internal/llm for Go 1.27!", want: []string{"check", "'config.yaml'", "config", "yaml", "'internal/llm'", "internal", "llm", "go", "'1.27'", "27"}},
		{name: "PreservesCombiningMarks", input: "cafe\u0301 latte", want: []string{"cafe\u0301", "latte"}},
		{name: "PreservesAlphanumericTokens", input: "k3s node24 upgrade", want: []string{"k3s", "node24", "upgrade"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ExtractQueryLexemes(tc.input)
			require.NotNil(t, got, "ExtractQueryLexemes(%q) returned nil slice", tc.input)
			assert.Equal(t, tc.want, got, "ExtractQueryLexemes(%q)", tc.input)
		})
	}
}

func TestSQLStore_SearchCandidateFacts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		nilDB    bool
		facts    []sqlstoreFact
		emb      []float32
		query    string
		limit    int
		minScore float64
		sabotage string
		wantErr  bool
		want     []sqlstoreScored
	}{
		{name: "NilDBError", nilDB: true, emb: angleEmbedding(0), query: "q", wantErr: true},
		{name: "ShortEmbeddingReturnsNil", facts: sqlstoreRankingFacts, emb: make([]float32, 10), query: "kayak"},
		{name: "EmptyQueryReturnsNil", facts: sqlstoreRankingFacts, emb: angleEmbedding(0), query: "   "},
		{name: "QueryError", facts: sqlstoreRankingFacts, emb: angleEmbedding(0), query: "kayak", sabotage: sabotageFactSearch, wantErr: true},
		{name: "HybridRankingWithBoostAndDecayDefaults", facts: sqlstoreRankingFacts, emb: angleEmbedding(0), query: "kayak", limit: -1, minScore: -1, want: []sqlstoreScored{
			{"User likes sushi", 1.052357},
			{"User drinks matcha", 1.034657},
			{"User owns a kayak and a spare kayak", 1.022795},
			{"User sails a kayak", 0.889905},
		}},
		{name: "MinScoreCutoff", facts: sqlstoreRankingFacts, emb: angleEmbedding(0), query: "kayak", minScore: 1.0, want: []sqlstoreScored{
			{"User likes sushi", 1.052357},
			{"User drinks matcha", 1.034657},
			{"User owns a kayak and a spare kayak", 1.022795},
		}},
		{name: "CandidateLimitTruncates", facts: sqlstoreRankingFacts, emb: angleEmbedding(0), query: "kayak", limit: 2, want: []sqlstoreScored{
			{"User drinks matcha", 1.034657},
			{"User owns a kayak and a spare kayak", 1.022795},
		}},
		{
			name: "OldHighRelevanceOutranksFreshLowRelevance",
			facts: []sqlstoreFact{
				{text: "User owns a blue kayak", deg: 0, ageDays: 36, count: 1},
				{text: "User ate lunch today", deg: 80, ageDays: 0, count: 1},
			},
			emb:   angleEmbedding(0),
			query: "kayak",
			want: []sqlstoreScored{
				{"User owns a blue kayak", 1.012670},
				{"User ate lunch today", 0.179667},
			},
		},
		{
			name: "PunctuationAndStopwordsOnlySkipsFTS",
			facts: []sqlstoreFact{
				{text: "User drinks matcha", deg: 0},
			},
			emb:   angleEmbedding(0),
			query: "the, and! of? a",
			want: []sqlstoreScored{
				{"User drinks matcha", 1.034657},
			},
		},
		{
			name: "PunctuationPathsAndEmailsExecuteCleanly",
			facts: []sqlstoreFact{
				{text: "Cluster uses config.yaml in internal/llm with bot@example.com on Go 1.27", deg: 0},
				{text: "User prefers tea", deg: 0},
			},
			emb:   angleEmbedding(0),
			query: "config.yaml internal/llm bot@example.com 1.27",
			want: []sqlstoreScored{
				{"Cluster uses config.yaml in internal/llm with bot@example.com on Go 1.27", 1.043010},
				{"User prefers tea", 1.034657},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := sqlstoreTestStore(t, tc.nilDB, tc.sabotage, tc.facts...)
			results, err := store.SearchCandidateFacts(context.Background(), tc.emb, tc.query, tc.limit, tc.minScore)
			assertSQLStoreErr(t, err, tc.wantErr, nil)
			texts := make([]string, 0, len(results))
			scores := make([]float64, 0, len(results))
			for _, r := range results {
				texts = append(texts, r.Fact.FactText)
				scores = append(scores, r.Score)
				assert.Len(t, r.Embedding, ExpectedEmbeddingDim, "result %q embedding dim", r.Fact.FactText)
				assert.False(t, r.Fact.CreatedAt.IsZero(), "result %q CreatedAt should be non-zero", r.Fact.FactText)
			}
			assertScoredTexts(t, texts, scores, tc.want)
		})
	}
}

func TestSQLStore_SearchCandidateFacts_IDFPreventsCommonTokenHijack(t *testing.T) {
	t.Parallel()
	// Query has two corpus-wide tokens ("owner", "daily") and one rare token ("espresso").
	// Common-note facts match both common tokens and sit at a slightly closer cosine (19deg),
	// while the target matches only the rare token at 20deg with the same token length.
	// Only IDF weighting puts the rare-topic fact first; equal term weights or cosine-only
	// would rank the common-note facts higher.
	facts := make([]sqlstoreFact, 0, 21)
	for i := range 20 {
		facts = append(facts, sqlstoreFact{
			text: fmt.Sprintf("Owner daily routine note %d", i),
			deg:  19,
		})
	}
	facts = append(facts, sqlstoreFact{
		text: "Espresso grinder uses flat burrs",
		deg:  20,
	})

	store := sqlstoreTestStore(t, false, "", facts...)
	results, err := store.SearchCandidateFacts(context.Background(), angleEmbedding(0), "owner daily espresso", 10, 0)
	require.NoError(t, err, "SearchCandidateFacts()")
	require.NotEmpty(t, results, "want rare topic fact first")
	require.Equal(t, "Espresso grinder uses flat burrs", results[0].Fact.FactText, "top result, want rare topic fact first")
}

type sqlstoreEntityFact struct {
	entity   string
	text     string
	deg      float64
	embedded bool
	ageDays  int
}

func seedSQLStoreEntityFacts(t *testing.T, s *SQLStore, facts ...sqlstoreEntityFact) {
	t.Helper()
	ctx := t.Context()
	ref := time.Now().UTC().Truncate(time.Second)
	for _, f := range facts {
		var emb []float32
		if f.embedded {
			emb = angleEmbedding(f.deg)
		}
		require.NoError(t, s.UpsertEntityGraph(ctx, EntityGraphUpdate{
			Entities: []EntityUpsertInput{{CanonicalName: f.entity, Kind: "person"}},
			Facts: []EntityFactUpsertInput{
				{EntityName: f.entity, FactText: f.text, Embedding: emb},
			},
		}))
		execSQL(t, s.DB(), `UPDATE entity_facts SET updated_at = $1 WHERE fact_text = $2`, ref.AddDate(0, 0, -f.ageDays), f.text)
	}
}

func TestSQLStore_SearchCandidateEntityFacts(t *testing.T) {
	t.Parallel()
	corpus := []sqlstoreEntityFact{
		{entity: "Alice", text: "Drinks ceremonial matcha", deg: 0, embedded: true},
		{entity: "Bob", text: "Owns a blue kayak", deg: 20, embedded: true},
		{entity: "Carol", text: "Unrelated sushi note", deg: 90, embedded: true},
		{entity: "Dave", text: "Fixes the kayak rack", embedded: false},
		{entity: "Eve", text: "Reads mystery novels", embedded: false},
	}

	tests := []struct {
		name      string
		nilDB     bool
		facts     []sqlstoreEntityFact
		emb       []float32
		query     string
		limit     int
		minScore  float64
		sabotage  string
		wantErr   bool
		wantTexts []string
		wantEnts  []string
	}{
		{name: "NilDBError", nilDB: true, emb: angleEmbedding(0), query: "kayak", wantErr: true},
		{name: "EmptyQueryReturnsNil", facts: corpus, emb: angleEmbedding(0), query: "   ", wantTexts: []string{}, wantEnts: []string{}},
		{name: "NoDenseAndStopwordsOnlyReturnsNil", facts: corpus, emb: nil, query: "the and of", wantTexts: []string{}, wantEnts: []string{}},
		{name: "QueryError", facts: corpus, emb: angleEmbedding(0), query: "kayak", sabotage: `DROP TABLE entity_facts`, wantErr: true},
		{
			name:      "HybridIncludesUnembeddedKeywordHitLast",
			facts:     corpus,
			emb:       angleEmbedding(0),
			query:     "kayak",
			limit:     -1,
			minScore:  -1,
			wantTexts: []string{"Drinks ceremonial matcha", "Owns a blue kayak", "Fixes the kayak rack"},
			wantEnts:  []string{"Alice", "Bob", "Dave"},
		},
		{
			name:      "MinScoreFiltersEmbeddedButKeepsUnembeddedBM25Hit",
			facts:     corpus,
			emb:       angleEmbedding(0),
			query:     "kayak",
			limit:     10,
			minScore:  0.99,
			wantTexts: []string{"Drinks ceremonial matcha", "Fixes the kayak rack"},
			wantEnts:  []string{"Alice", "Dave"},
		},
		{
			name:      "SparseOnlyFallbackWhenEmbeddingMissing",
			facts:     corpus,
			emb:       nil,
			query:     "kayak",
			limit:     10,
			minScore:  DefaultMinScore,
			wantTexts: []string{"Owns a blue kayak", "Fixes the kayak rack"},
			wantEnts:  []string{"Bob", "Dave"},
		},
		{
			name:      "SparseOnlyFallbackWhenEmbeddingWrongDim",
			facts:     corpus,
			emb:       []float32{1, 2},
			query:     "kayak",
			limit:     10,
			minScore:  DefaultMinScore,
			wantTexts: []string{"Owns a blue kayak", "Fixes the kayak rack"},
			wantEnts:  []string{"Bob", "Dave"},
		},
		{
			name:      "CandidateLimitCapsResults",
			facts:     corpus,
			emb:       angleEmbedding(0),
			query:     "kayak",
			limit:     1,
			minScore:  DefaultMinScore,
			wantTexts: []string{"Drinks ceremonial matcha"},
			wantEnts:  []string{"Alice"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var s *SQLStore
			if tc.nilDB {
				s = &SQLStore{}
			} else {
				s = newTestStore(t)
				seedSQLStoreEntityFacts(t, s, tc.facts...)
				if tc.sabotage != "" {
					execSQL(t, s.DB(), tc.sabotage)
				}
			}

			got, err := s.SearchCandidateEntityFacts(t.Context(), tc.emb, tc.query, tc.limit, tc.minScore)
			assertSQLStoreErr(t, err, tc.wantErr, nil)
			if tc.wantErr {
				return
			}
			gotTexts := make([]string, len(got))
			gotEnts := make([]string, len(got))
			for i, r := range got {
				gotTexts[i] = r.Fact.FactText
				gotEnts[i] = r.Fact.EntityName
				assert.False(t, r.Fact.CreatedAt.IsZero())
				assert.False(t, r.Fact.UpdatedAt.IsZero())
				if r.Fact.FactText == "Fixes the kayak rack" {
					assert.Nil(t, r.Embedding)
					assert.Nil(t, r.Fact.Embedding)
				} else {
					assert.Len(t, r.Embedding, ExpectedEmbeddingDim)
				}
			}
			assert.Equal(t, tc.wantTexts, gotTexts)
			assert.Equal(t, tc.wantEnts, gotEnts)
		})
	}
}

// sqlstorePageFacts ordered by reinforce_count desc, last_reinforced_at desc,
// id desc: kernel (3, today), vim (3, 1 day ago), then the count-1 ties of
// equal time by id desc: progress, linuxXuser, pasta, runs.
var sqlstorePageFacts = []sqlstoreFact{
	{text: "Linux kernel 100%", count: 3},
	{text: "linux_user prefers vim", count: 3, ageDays: 1},
	{text: "User runs Linux"},
	{text: "Cooking pasta"},
	{text: "linuxXuser"},
	{text: "progress 100x"},
}

func TestSQLStore_GetFactsPaginated(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		nilDB      bool
		filter     FactsFilter
		sabotage   string
		wantErr    bool
		wantTotal  int
		wantLimit  int
		wantOffset int
		wantTexts  []string
	}{
		{name: "NilDBError", nilDB: true, wantErr: true},
		{name: "CountQueryError", filter: FactsFilter{Limit: 10}, sabotage: sabotageFacts, wantErr: true},
		{name: "SelectQueryError", filter: FactsFilter{Limit: 5}, sabotage: sqlstoreSabotagePaginateSelect, wantErr: true},
		{name: "AllOrdered", wantTotal: 6, wantTexts: []string{"Linux kernel 100%", "linux_user prefers vim", "progress 100x", "linuxXuser", "Cooking pasta", "User runs Linux"}},
		{name: "CaseInsensitiveFilterNegativeOffset", filter: FactsFilter{Query: " LINUX ", Limit: 2, Offset: -1}, wantTotal: 4, wantLimit: 2, wantTexts: []string{"Linux kernel 100%", "linux_user prefers vim"}},
		{name: "UnderscoreEscaped", filter: FactsFilter{Query: "linux_user"}, wantTotal: 1, wantTexts: []string{"linux_user prefers vim"}},
		{name: "PercentEscaped", filter: FactsFilter{Query: "100%"}, wantTotal: 1, wantTexts: []string{"Linux kernel 100%"}},
		{name: "LimitOffset", filter: FactsFilter{Limit: 2, Offset: 2}, wantTotal: 6, wantLimit: 2, wantOffset: 2, wantTexts: []string{"progress 100x", "linuxXuser"}},
		{name: "OffsetOnly", filter: FactsFilter{Offset: 4}, wantTotal: 6, wantOffset: 4, wantTexts: []string{"Cooking pasta", "User runs Linux"}},
		{name: "NoMatchesEmptySlice", filter: FactsFilter{Query: "kayak"}, wantTexts: []string{}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := sqlstoreTestStore(t, tc.nilDB, tc.sabotage, sqlstorePageFacts...)
			res, err := store.GetFactsPaginated(context.Background(), tc.filter)
			assertSQLStoreErr(t, err, tc.wantErr, nil)
			if tc.wantErr {
				return
			}
			texts := make([]string, 0, len(res.Facts))
			for _, f := range res.Facts {
				texts = append(texts, f.FactText)
			}
			assert.Equal(t, tc.wantTotal, res.Total, "total")
			assert.Equal(t, tc.wantLimit, res.Limit, "limit")
			assert.Equal(t, tc.wantOffset, res.Offset, "offset")
			assert.Equal(t, "ok", res.Status, "status")
			assert.Equal(t, tc.wantTexts, texts, "facts")
			assert.NotNil(t, res.Facts, "facts slice")
		})
	}
}

func TestIsExtractableAdminTurn(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		msg  Message
		want bool
	}{
		{name: "CompletedAdminNormalText", msg: Message{Status: "COMPLETED", ResponseText: "Here is your answer.", IsAdmin: true}, want: true},
		{name: "NotCompleted", msg: Message{Status: "PENDING", ResponseText: "Here is your answer.", IsAdmin: true}},
		{name: "NotAdmin", msg: Message{Status: "COMPLETED", ResponseText: "Here is your answer."}},
		{name: "BracketPrefix", msg: Message{Status: "COMPLETED", ResponseText: "  [SILENT_TURN]", IsAdmin: true}},
		{name: "EmptyResponseText", msg: Message{Status: "COMPLETED", ResponseText: "   ", IsAdmin: true}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, IsExtractableAdminTurn(tc.msg), "IsExtractableAdminTurn()")
		})
	}
}

// sqlstoreAlphaTurns exercise every GetUnextractedAdminTurns filter for
// agent-alpha/th-1 with a watermark at row 10: only rows 12 and 19 qualify.
var sqlstoreAlphaTurns = []testTurn{
	{agent: "agent-alpha", thread: "th-1", rowID: 5, content: "old", response: "below watermark", status: "COMPLETED", admin: true},
	{agent: "agent-alpha", thread: "th-1", rowID: 12, content: "hello", response: "world", status: "COMPLETED", admin: true},
	{agent: "agent-alpha", thread: "th-1", rowID: 13, content: "guest", response: "not admin", status: "COMPLETED"},
	{agent: "agent-alpha", thread: "th-1", rowID: 14, content: "pending", response: "not completed", status: "PENDING", admin: true},
	{agent: "agent-alpha", thread: "th-1", rowID: 15, content: "silent", response: "[SILENT_TURN]", status: "COMPLETED", admin: true},
	{agent: "agent-alpha", thread: "th-1", rowID: 16, content: "no response", status: "COMPLETED", admin: true},
	{agent: "agent-alpha", thread: "th-1", rowID: 19, content: "after silent rows", response: "reply", status: "COMPLETED", admin: true},
	{agent: "agent-alpha", thread: "th-9", rowID: 17, content: "other thread", response: "x", status: "COMPLETED", admin: true},
	adminTurn("th-1", 18, "other agent", "x"),
	adminTurn("th-2", 25, "turn 2", "answer 2"),
	adminTurn("th-2", 11, "turn 1", "answer 1"),
}

var sqlstoreAlphaWatermarks = []sqlstoreWatermark{{agent: "agent-alpha", thread: "th-1", rowID: 10}}

func seedSQLStoreWatermarks(t *testing.T, db DBTX, marks []sqlstoreWatermark) {
	t.Helper()
	for _, m := range marks {
		seedWatermark(t, db, m.agent, m.thread, m.rowID, nil)
	}
}

func TestSQLStore_GetUnextractedAdminTurns(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		nilDB      bool
		turns      []testTurn
		watermarks []sqlstoreWatermark
		threadID   string
		limit      int
		agent      []string
		sabotage   string
		wantErr    bool
		want       []string // id|row|thread|content|response|created
	}{
		{name: "NilDBError", nilDB: true, threadID: "th-1", wantErr: true},
		{name: "EmptyThreadID", turns: sqlstoreAlphaTurns, threadID: "   "},
		{name: "WatermarkError", turns: sqlstoreAlphaTurns, threadID: "th-1", sabotage: sabotageWatermarks, wantErr: true},
		{name: "TurnQueryError", turns: sqlstoreAlphaTurns, threadID: "th-1", sabotage: sabotageTurnReads, wantErr: true},
		{name: "AgentScopedAboveWatermarkExtractableOnly", turns: sqlstoreAlphaTurns, watermarks: sqlstoreAlphaWatermarks, threadID: " th-1 ", limit: 50, agent: []string{" agent-alpha "}, want: []string{"m12|12|th-1|hello|world|2026-01-02T03:04:17Z", "m19|19|th-1|after silent rows|reply|2026-01-02T03:04:24Z"}},
		{name: "LimitSkipsNonExtractableRows", turns: sqlstoreAlphaTurns, watermarks: []sqlstoreWatermark{{agent: "agent-alpha", thread: "th-1", rowID: 12}}, threadID: "th-1", limit: 1, agent: []string{"agent-alpha"}, want: []string{"m19|19|th-1|after silent rows|reply|2026-01-02T03:04:24Z"}},
		{name: "DefaultAgentSortedAscending", turns: sqlstoreAlphaTurns, watermarks: sqlstoreAlphaWatermarks, threadID: "th-2", want: []string{"m11|11|th-2|turn 1|answer 1|2026-01-02T03:04:16Z", "m25|25|th-2|turn 2|answer 2|2026-01-02T03:04:30Z"}},
		{name: "LimitBoundsBatch", turns: sqlstoreAlphaTurns, threadID: "th-2", limit: 1, want: []string{"m11|11|th-2|turn 1|answer 1|2026-01-02T03:04:16Z"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := sqlstoreTestStore(t, tc.nilDB, "")
			if !tc.nilDB {
				seedTurns(t, store.DB(), tc.turns...)
				seedSQLStoreWatermarks(t, store.DB(), tc.watermarks)
				execSQL(t, store.DB(), tc.sabotage)
			}
			turns, err := store.GetUnextractedAdminTurns(context.Background(), tc.threadID, tc.limit, tc.agent...)
			assertSQLStoreErr(t, err, tc.wantErr, nil)
			got := make([]string, 0, len(turns))
			for _, m := range turns {
				got = append(got, strings.Join([]string{m.ID, strconv.FormatInt(m.RowID, 10), m.ThreadID, m.Content, m.ResponseText, m.CreatedAt.Format(time.RFC3339)}, "|"))
				assert.Equal(t, "COMPLETED", m.Status, "turn %s status", m.ID)
				assert.True(t, m.IsAdmin, "turn %s admin", m.ID)
				assert.True(t, m.UpdatedAt.Equal(m.CreatedAt), "turn %s updated %v, want updated=created", m.ID, m.UpdatedAt)
			}
			assert.Equal(t, strings.Join(tc.want, "\n"), strings.Join(got, "\n"), "turns")
		})
	}
}

func TestSQLStore_GetMaxMessageRowID(t *testing.T) {
	t.Parallel()
	maxTurns := []testTurn{
		{agent: "agent-alpha", thread: "th-1", rowID: 42, content: "a", status: "COMPLETED"},
		{agent: "agent-alpha", thread: "th-1", rowID: 50, content: "b", status: "PENDING"},
		{agent: "agent-alpha", thread: "th-1", rowID: 41, content: "c", status: "COMPLETED", admin: true},
		adminTurn("th-1", 7, "d", "e"),
	}
	tests := []struct {
		name     string
		nilDB    bool
		threadID string
		agent    []string
		sabotage string
		wantErr  bool
		wantID   int64
	}{
		{name: "NilDBError", nilDB: true, threadID: "th-1", wantErr: true},
		{name: "EmptyThreadID", threadID: " "},
		{name: "QueryError", threadID: "th-1", sabotage: sabotageMessages, wantErr: true},
		{name: "AgentScopedCompletedOnly", threadID: "th-1", agent: []string{"agent-alpha"}, wantID: 42},
		{name: "DefaultAgent", threadID: " th-1 ", wantID: 7},
		{name: "UnknownThreadZero", threadID: "th-404", agent: []string{"agent-alpha"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := sqlstoreTestStore(t, tc.nilDB, "")
			if !tc.nilDB {
				seedTurns(t, store.DB(), maxTurns...)
				execSQL(t, store.DB(), tc.sabotage)
			}
			id, err := store.GetMaxMessageRowID(context.Background(), tc.threadID, tc.agent...)
			assertSQLStoreErr(t, err, tc.wantErr, nil)
			assert.Equal(t, tc.wantID, id, "GetMaxMessageRowID()")
		})
	}
}

func TestSQLStore_UpdateConversationFactWatermark(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		nilDB    bool
		seed     []sqlstoreWatermark
		threadID string
		maxRowID int64
		agent    []string
		sabotage string
		wantErr  bool
		want     []sqlstoreWatermark // all rows ordered by agent, thread
	}{
		{name: "NilDBError", nilDB: true, threadID: "th-1", wantErr: true},
		{name: "EmptyThreadIDNoop", threadID: "  ", maxRowID: 9, want: []sqlstoreWatermark{}},
		{name: "ExecError", seed: []sqlstoreWatermark{{agent: "aerial", thread: "th-1", rowID: 5}}, threadID: "th-1", maxRowID: 99, sabotage: sabotageWatermarkWrite, wantErr: true, want: []sqlstoreWatermark{{agent: "aerial", thread: "th-1", rowID: 5}}},
		{name: "InsertsNewRow", threadID: " th-1 ", maxRowID: 99, want: []sqlstoreWatermark{{agent: "aerial", thread: "th-1", rowID: 99, extracted: true}}},
		{name: "AdvancesLowerRow", seed: []sqlstoreWatermark{{agent: "aerial", thread: "th-1", rowID: 50}}, threadID: "th-1", maxRowID: 99, want: []sqlstoreWatermark{{agent: "aerial", thread: "th-1", rowID: 99, extracted: true}}},
		{name: "GreatestKeepsHigherRow", seed: []sqlstoreWatermark{{agent: "aerial", thread: "th-1", rowID: 120}}, threadID: "th-1", maxRowID: 99, want: []sqlstoreWatermark{{agent: "aerial", thread: "th-1", rowID: 120, extracted: true}}},
		{name: "PerAgentScoping", seed: []sqlstoreWatermark{{agent: "agent-beta", thread: "th-1", rowID: 500}, {agent: "aerial", thread: "th-1", rowID: 3}}, threadID: "th-1", maxRowID: 99, agent: []string{" agent-beta "}, want: []sqlstoreWatermark{{agent: "aerial", thread: "th-1", rowID: 3}, {agent: "agent-beta", thread: "th-1", rowID: 500, extracted: true}}},
		{name: "DefaultAgentLeavesOtherAgent", seed: []sqlstoreWatermark{{agent: "agent-beta", thread: "th-1", rowID: 500}}, threadID: "th-1", maxRowID: 99, want: []sqlstoreWatermark{{agent: "aerial", thread: "th-1", rowID: 99, extracted: true}, {agent: "agent-beta", thread: "th-1", rowID: 500}}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			store := sqlstoreTestStore(t, tc.nilDB, "")
			if !tc.nilDB {
				seedSQLStoreWatermarks(t, store.DB(), tc.seed)
				execSQL(t, store.DB(), tc.sabotage)
			}
			assertSQLStoreErr(t, store.UpdateConversationFactWatermark(ctx, tc.threadID, tc.maxRowID, tc.agent...), tc.wantErr, nil)
			if tc.nilDB {
				return
			}
			rows, err := store.DB().QueryContext(ctx, `SELECT agent, thread_id, last_extracted_rowid, fact_extracted_at IS NOT NULL FROM extraction_watermarks ORDER BY agent, thread_id`)
			require.NoError(t, err, "read watermarks")
			defer rows.Close()
			got := []sqlstoreWatermark{}
			for rows.Next() {
				var w sqlstoreWatermark
				require.NoError(t, rows.Scan(&w.agent, &w.thread, &w.rowID, &w.extracted), "scan")
				got = append(got, w)
			}
			require.NoError(t, rows.Err(), "read watermarks")
			require.Len(t, got, len(tc.want), "watermarks = %+v, want %+v", got, tc.want)
			for i := range got {
				assert.Equal(t, tc.want[i], got[i], "watermark[%d]", i)
			}
		})
	}
}

// sqlstoreNearestFacts sit at 0°, 25.84°, 60° and 90°; cosine similarity
// to angle q is cos(deg - q).
var sqlstoreNearestFacts = []sqlstoreFact{
	{text: "a", deg: 0},
	{text: "b", deg: 25.84},
	{text: "c", deg: 60},
	{text: "d", deg: 90},
}

func TestSQLStore_FindNearestScoredFacts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		nilDB    bool
		emb      []float32
		limit    int
		minSim   float64
		sabotage string
		wantErr  bool
		want     []sqlstoreScored
	}{
		{name: "NilDBError", nilDB: true, emb: angleEmbedding(0), wantErr: true},
		{name: "InvalidEmbeddingDim", emb: []float32{1, 2}},
		{name: "QueryError", emb: angleEmbedding(0), sabotage: sabotageFacts, wantErr: true},
		{name: "DefaultsMinSim060", emb: angleEmbedding(0), limit: -1, minSim: -1, want: []sqlstoreScored{{"a", 1}, {"b", 0.9}}},
		{name: "LowerMinSim", emb: angleEmbedding(0), limit: 5, minSim: 0.4, want: []sqlstoreScored{{"a", 1}, {"b", 0.9}, {"c", 0.5}}},
		{name: "LimitOne", emb: angleEmbedding(0), limit: 1, minSim: 0.1, want: []sqlstoreScored{{"a", 1}}},
		{name: "OtherQueryAngle", emb: angleEmbedding(90), minSim: 0.4, want: []sqlstoreScored{{"d", 1}, {"c", 0.866025}, {"b", 0.435860}}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := sqlstoreTestStore(t, tc.nilDB, tc.sabotage, sqlstoreNearestFacts...)
			scored, err := store.FindNearestScoredFacts(context.Background(), tc.emb, tc.limit, tc.minSim)
			assertSQLStoreErr(t, err, tc.wantErr, nil)
			texts := make([]string, 0, len(scored))
			scores := make([]float64, 0, len(scored))
			for _, s := range scored {
				texts = append(texts, s.Fact.FactText)
				scores = append(scores, s.Score)
			}
			assertScoredTexts(t, texts, scores, tc.want)
		})
	}
}

func TestFactTime_Scan(t *testing.T) {
	t.Parallel()
	pdt := time.FixedZone("PDT", -7*3600)

	tests := []struct {
		name      string
		input     any
		wantTime  time.Time
		wantValid bool
		wantErr   bool
	}{
		{name: "NullColumn", input: nil},
		{name: "TimestamptzNormalizedToUTC", input: time.Date(2026, 10, 21, 2, 43, 1, 0, pdt), wantTime: time.Date(2026, 10, 21, 9, 43, 1, 0, time.UTC), wantValid: true},
		{name: "NonTimeValueRejected", input: "2026-10-21T09:43:01Z", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ft := FactTime{Time: time.Unix(1, 0), Valid: true}
			err := ft.Scan(tc.input)
			if tc.wantErr {
				require.Error(t, err, "FactTime.Scan()")
			} else {
				require.NoError(t, err, "FactTime.Scan()")
			}
			assert.Equal(t, tc.wantValid, ft.Valid, "FactTime.Scan() Valid")
			assert.True(t, ft.Time.Equal(tc.wantTime), "FactTime.Scan() = %+v, want Time %v", ft, tc.wantTime)
			if tc.wantValid {
				assert.Same(t, time.UTC, ft.Time.Location(), "FactTime.Scan() location")
			}
		})
	}
}

func TestEscapeSQLLikeAndHelpers(t *testing.T) {
	ctx, cancel := withTimeout(nil, 1*time.Second)
	defer cancel()
	require.NotNil(t, ctx, "expected non-nil context from withTimeout(nil)")

	assert.Equal(t, "a\\%b\\_c\\\\d", EscapeSQLLike("a%b_c\\d"), "EscapeSQLLike()")
}

func TestOpenDB(t *testing.T) {
	t.Parallel()
	validDSN := pgtest.NewDSN(t)

	tests := []struct {
		name    string
		cfg     *config.Config
		wantErr bool
	}{
		{"NilConfig", nil, true},
		{"UnsupportedScheme", &config.Config{DatabaseURL: "mysql://mock_user@127.0.0.1:1/mock_db"}, true},
		{"ValidPostgres", &config.Config{DatabaseURL: validDSN}, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db, err := OpenDB(t.Context(), tc.cfg)
			if tc.wantErr {
				require.Error(t, err, "OpenDB()")
			} else {
				require.NoError(t, err, "OpenDB()")
			}
			if db != nil {
				_ = db.Close()
			}
		})
	}
}

func TestNewOllamaClient(t *testing.T) {
	tests := []struct {
		name      string
		cfg       *config.OllamaConfig
		wantURL   string
		wantModel string
		wantCtx   int
	}{
		{
			name:      "NilConfigEmptyURL",
			cfg:       nil,
			wantURL:   "",
			wantModel: config.DefaultOllamaModel,
			wantCtx:   config.DefaultOllamaNumCtx,
		},
		{
			name:      "EmptyFieldsEmptyURL",
			cfg:       &config.OllamaConfig{BaseURL: "  ", Model: "", NumCtx: 0},
			wantURL:   "",
			wantModel: config.DefaultOllamaModel,
			wantCtx:   config.DefaultOllamaNumCtx,
		},
		{
			name:      "CustomFieldsTrimSlash",
			cfg:       &config.OllamaConfig{BaseURL: "http://senses.aerial:8080/", Model: "bge", NumCtx: 256},
			wantURL:   "http://senses.aerial:8080",
			wantModel: "bge",
			wantCtx:   256,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := NewOllamaClient(tc.cfg)
			assert.Equal(t, tc.wantURL, c.baseURL, "NewOllamaClient() url")
			assert.Equal(t, tc.wantModel, c.model, "NewOllamaClient() model")
			assert.Equal(t, tc.wantCtx, c.numCtx, "NewOllamaClient() ctx")
		})
	}
}

func TestOllamaClient_GenerateEmbedding(t *testing.T) {
	var mu sync.Mutex
	var gotPrompt string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Prompt string `json:"prompt"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		gotPrompt = req.Prompt
		mu.Unlock()
		_, _ = w.Write([]byte(`{"embedding": [0.1, 0.2, 0.3]}`))
	}))
	defer server.Close()

	tests := []struct {
		name       string
		baseURL    string
		input      string
		isQuery    bool
		prefix     string
		wantPrompt string
		wantVecLen int
		wantErr    string
	}{
		{name: "SuccessDocument", baseURL: server.URL, input: "test fact text", prefix: "search: ", wantPrompt: "test fact text", wantVecLen: 3},
		{name: "SuccessQueryWithPrefix", baseURL: server.URL, input: "search query", isQuery: true, prefix: "search: ", wantPrompt: "search: search query", wantVecLen: 3},
		{name: "UnconfiguredBaseURLError", baseURL: "", input: "test text", wantErr: "ollama base URL is not configured"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mu.Lock()
			gotPrompt = ""
			mu.Unlock()
			client := NewOllamaClient(&config.OllamaConfig{BaseURL: tc.baseURL, QueryPrefix: tc.prefix})
			vec, err := client.GenerateEmbedding(context.Background(), tc.input, tc.isQuery, 0)
			if tc.wantErr != "" {
				require.EqualError(t, err, tc.wantErr, "GenerateEmbedding()")
			} else {
				require.NoError(t, err, "GenerateEmbedding()")
			}
			mu.Lock()
			prompt := gotPrompt
			mu.Unlock()
			assert.Len(t, vec, tc.wantVecLen, "GenerateEmbedding() len")
			assert.Equal(t, tc.wantPrompt, prompt, "GenerateEmbedding() prompt")
		})
	}
}
