package store

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/coven/internal/config"
)

// sabotageSessionJoin fails only the conversation_id join fallback of the
// session summary lookup; the direct sessions query keeps working.
const sabotageSessionJoin = `ALTER TABLE messages DROP COLUMN conversation_id`

// extractSession is one sessions row seeded for thread context lookups.
type extractSession struct {
	agent, id, summary string
}

type threadContextBeforeWatermarkTestCase struct {
	name        string
	nilDB       bool
	threadID    string
	priorLimit  int
	agent       string
	watermark   int64
	sessions    []extractSession
	turns       []testTurn
	sabotage    string
	errSubstr   string
	wantSummary string
	wantRowIDs  []int64
}

func TestSQLStore_GetThreadContextBeforeWatermark(t *testing.T) {
	t.Parallel()
	const beta = "agent-beta"
	betaTurn := func(rowID int64, content, response string) testTurn {
		return testTurn{agent: beta, thread: "t-1", rowID: rowID, content: content, response: response, status: "COMPLETED", admin: true}
	}

	tests := []threadContextBeforeWatermarkTestCase{
		{name: "NilDBError", nilDB: true, threadID: "t-1", errSubstr: "database connection is not initialized"},
		{name: "EmptyThreadID", threadID: "   "},
		{name: "WatermarkQueryError", threadID: "t-1", sabotage: sabotageWatermarks, errSubstr: "extraction_watermarks"},
		{name: "SessionQueryError", threadID: "t-1", sabotage: sabotageSessions, errSubstr: "failed to query session summary"},
		{name: "JoinedSessionQueryError", threadID: "t-1", sabotage: sabotageSessionJoin, errSubstr: "failed to query joined session summary"},
		{
			name: "TurnsQueryError", threadID: "t-1", watermark: 15,
			sessions: []extractSession{{config.DefaultStack, "t-1", "summary text"}},
			sabotage: sabotageTurnReads, errSubstr: "response_text",
		},
		{
			// No watermark yet: the summary is returned but no prior turns.
			name: "NoWatermarkReturnsSummaryOnly", threadID: "t-1", agent: "agent-alpha",
			sessions:    []extractSession{{"agent-alpha", "t-1", "summary text"}},
			turns:       []testTurn{{agent: "agent-alpha", thread: "t-1", rowID: 8, content: "p", response: "r", admin: true}},
			wantSummary: "summary text",
		},
		{
			// Direct session match; prior turns are this agent's completed
			// admin turns before the watermark, newest two, oldest first.
			name: "DirectSessionChronologicalPriorTurns", threadID: "t-1", agent: "  " + beta + "  ", priorLimit: -1, watermark: 20,
			sessions: []extractSession{{beta, "t-1", "Session summary here"}, {config.DefaultStack, "t-1", "other agent summary"}},
			turns: []testTurn{
				betaTurn(4, "oldest prompt", "oldest response"),
				betaTurn(8, "first prompt", "first response"),
				{agent: beta, thread: "t-1", rowID: 10, content: "not admin", response: "r", status: "COMPLETED"},
				betaTurn(12, "second prompt", "second response"),
				{agent: beta, thread: "t-1", rowID: 14, content: "failed", response: "r", status: "FAILED", admin: true},
				{agent: config.DefaultStack, thread: "t-1", rowID: 15, content: "other agent", response: "r", status: "COMPLETED", admin: true},
				betaTurn(25, "after watermark", "r"),
			},
			wantSummary: "Session summary here",
			wantRowIDs:  []int64{8, 12},
		},
		{
			// 'discord-' prefixed session; non-extractable turns (tool-only
			// "[" response, empty response) are skipped, not counted.
			name: "DiscordPrefixSessionSkipsNonExtractable", threadID: "t-3", priorLimit: 2, watermark: 20,
			sessions: []extractSession{{config.DefaultStack, "discord-t-3", "Discord summary"}},
			turns: []testTurn{
				adminTurn("t-3", 3, "p3", "r3"),
				adminTurn("t-3", 5, "p5", "r5"),
				adminTurn("t-3", 7, "p7", "r7"),
				adminTurn("t-3", 9, "p9", "[tool output]"),
				adminTurn("t-3", 11, "p11", ""),
			},
			wantSummary: "Discord summary",
			wantRowIDs:  []int64{5, 7},
		},
		{
			name: "JoinFallbackSummaryViaConversationID", threadID: "t-2", agent: "agent-alpha", priorLimit: -1, watermark: 20,
			sessions:    []extractSession{{"agent-alpha", "conv-9", "Fallback summary"}},
			turns:       []testTurn{{agent: "agent-alpha", thread: "t-2", rowID: 8, content: "first prompt", response: "first response", status: "COMPLETED", admin: true, convID: "conv-9"}},
			wantSummary: "Fallback summary",
			wantRowIDs:  []int64{8},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runGetThreadContextBeforeWatermarkCase(t, tc)
		})
	}
}

func runGetThreadContextBeforeWatermarkCase(t *testing.T, tc threadContextBeforeWatermarkTestCase) {
	t.Helper()
	ctx := context.Background()
	store := &SQLStore{}
	if !tc.nilDB {
		db := newTestDB(t)
		agent := strings.TrimSpace(tc.agent)
		if agent == "" {
			agent = config.DefaultStack
		}
		if tc.watermark > 0 {
			seedWatermark(t, db, agent, tc.threadID, tc.watermark, nil)
		}
		for _, s := range tc.sessions {
			seedSession(t, db, s.agent, s.id, s.summary)
		}
		seedTurns(t, db, tc.turns...)
		execSQL(t, db, tc.sabotage)
		store = NewSQLStore(db)
	}

	summary, turns, err := store.GetThreadContextBeforeWatermark(ctx, tc.threadID, tc.priorLimit, tc.agent)
	if tc.errSubstr != "" {
		require.ErrorContains(t, err, tc.errSubstr, "GetThreadContextBeforeWatermark()")
		return
	}
	require.NoError(t, err, "GetThreadContextBeforeWatermark()")
	assert.Equal(t, tc.wantSummary, summary, "summary")
	var rowIDs []int64
	for _, m := range turns {
		rowIDs = append(rowIDs, m.RowID)
	}
	assertEqualSlice(t, tc.wantRowIDs, rowIDs, "prior turn row ids")
}

func TestSQLStore_GetThreadTrajectoryContext(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		nilDB      bool
		noIndexer  bool
		threadID   string
		agent      string
		statusCode int
		body       string
		wantErr    bool
		wantFacts  []string
		wantTools  []string
		wantAgent  string
	}{
		{name: "NilDBError", nilDB: true, threadID: "t-1", wantErr: true},
		{name: "EmptyThreadIDReturnsNil", threadID: "   "},
		{name: "NoIndexerClientReturnsNil", noIndexer: true, threadID: "t-1"},
		{
			name:       "Successconfig.DefaultStack",
			threadID:   "th-traj-1",
			statusCode: http.StatusOK,
			body:       `{"retrieved_facts": ["- [id:1] Matcha"], "tool_calls": ["search(tea)"]}`,
			wantFacts:  []string{"- [id:1] Matcha"},
			wantTools:  []string{"search(tea)"},
			wantAgent:  "aerial",
		},
		{
			name:       "SuccessAgentOverride",
			threadID:   "th-traj-1",
			agent:      "  agent-beta  ",
			statusCode: http.StatusOK,
			body:       `{"retrieved_facts": ["- [id:2] Dark mode"], "tool_calls": []}`,
			wantFacts:  []string{"- [id:2] Dark mode"},
			wantTools:  []string{},
			wantAgent:  "agent-beta",
		},
		{name: "IndexerServerError", threadID: "th-traj-2", statusCode: http.StatusInternalServerError, wantErr: true, wantAgent: "aerial"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var gotAgent string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotAgent = r.URL.Query().Get("agent")
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			store := &SQLStore{}
			if !tc.nilDB {
				store = newTestStore(t)
			}
			if !tc.noIndexer {
				store.SetIndexerClient(NewIndexerClient(srv.URL, "aerial", "", srv.Client()))
			}

			facts, tools, err := store.GetThreadTrajectoryContext(context.Background(), tc.threadID, tc.agent)
			assertSQLStoreErr(t, err, tc.wantErr, nil)
			assert.Equal(t, tc.wantAgent, gotAgent, "indexer agent")
			assert.Equal(t, tc.wantFacts, facts, "facts")
			assert.Equal(t, tc.wantTools, tools, "tools")
		})
	}
}

// sabotageNullFactText lets a fact row carry a NULL fact_text so scanning it
// into a Go string fails (GetAllFactsWithEmbeddings scan error).
const sabotageNullFactText = `ALTER TABLE facts ALTER COLUMN fact_text DROP NOT NULL; UPDATE facts SET fact_text = NULL`

func queryStrings(t testing.TB, db DBTX, query string, args ...any) []string {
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

// seedFacts inserts facts through the production InsertFact, fact i using embs[i].
func seedFacts(t testing.TB, store *SQLStore, texts []string, embs [][]float32) {
	t.Helper()
	for i, text := range texts {
		_, err := store.InsertFact(context.Background(), text, embs[i])
		require.NoError(t, err, "seed fact %q", text)
	}
}

// assertEqualSlice compares slices element-wise, treating nil and empty as equal.
func assertEqualSlice[T any](t testing.TB, want, got []T, msgAndArgs ...any) {
	t.Helper()
	if len(want) == 0 {
		assert.Empty(t, got, msgAndArgs...)
		return
	}
	assert.Equal(t, want, got, msgAndArgs...)
}

func TestSQLStore_GetAllFactsWithEmbeddings(t *testing.T) {
	t.Parallel()
	const fixTimes = `UPDATE facts SET created_at = '2026-01-01T00:00:00Z', last_reinforced_at = '2026-01-02T00:00:00Z' WHERE id = 1;
UPDATE facts SET created_at = '2026-01-03T00:00:00Z', last_reinforced_at = '2026-01-04T00:00:00Z', reinforce_count = 3 WHERE id = 2`

	tests := []struct {
		name    string
		nilDB   bool
		facts   []string
		sql     string
		wantErr bool
		want    []string
	}{
		{name: "NilDBError", nilDB: true, wantErr: true},
		{name: "QueryError", sql: sabotageFacts, wantErr: true},
		{name: "RowScanError", facts: []string{"Morning run"}, sql: sabotageNullFactText, wantErr: true},
		{name: "SuccessEmpty"},
		{
			name:  "RowsInIDOrderWithEmbeddings",
			facts: []string{"Morning run", "Evening swim"},
			sql:   fixTimes,
			want: []string{
				"1|Morning run|2026-01-01T00:00:00Z|2026-01-02T00:00:00Z|1|0.5,0|384",
				"2|Evening swim|2026-01-03T00:00:00Z|2026-01-04T00:00:00Z|3|0,0.5|384",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := &SQLStore{}
			if !tc.nilDB {
				store = newTestStore(t)
				seedFacts(t, store, tc.facts, [][]float32{testEmbeddingAt(0, 0.5), testEmbeddingAt(1, 0.5)})
				execSQL(t, store.DB(), tc.sql)
			}
			facts, err := store.GetAllFactsWithEmbeddings(context.Background())
			assertSQLStoreErr(t, err, tc.wantErr, nil)
			got := make([]string, 0, len(facts))
			for _, f := range facts {
				got = append(got, fmt.Sprintf("%d|%s|%s|%s|%d|%g,%g|%d", f.Fact.ID, f.Fact.FactText,
					f.Fact.CreatedAt.UTC().Format(time.RFC3339), f.Fact.LastReinforcedAt.UTC().Format(time.RFC3339),
					f.Fact.ReinforceCount, f.Embedding[0], f.Embedding[1], len(f.Embedding)))
			}
			assertEqualSlice(t, tc.want, got, "GetAllFactsWithEmbeddings()")
		})
	}
}

func TestExtractLoadedSkillsFromCalls(t *testing.T) {
	tests := []struct {
		name      string
		toolCalls []string
		want      []string
	}{
		{
			name:      "Empty",
			toolCalls: nil,
			want:      nil,
		},
		{
			name: "SingleSkill",
			toolCalls: []string{
				"read_file(...) [SKILL_LOADED: ha-operations]",
			},
			want: []string{"ha-operations"},
		},
		{
			name: "DeduplicatedMultipleCalls",
			toolCalls: []string{
				"read_file(...) [SKILL_LOADED: ha-operations]",
				"[SKILL_LOADED: ha-operations]",
				"-> OUTPUT(read_file): done",
			},
			want: []string{"ha-operations"},
		},
		{
			name: "MultipleDifferentSkills",
			toolCalls: []string{
				"read_file(...) [SKILL_LOADED: ha-operations]",
				"[SKILL_LOADED: culinary-recipes]",
			},
			want: []string{"ha-operations", "culinary-recipes"},
		},
		{
			name: "NoLoadedSkills",
			toolCalls: []string{
				"run_command(echo hi)",
				"-> OUTPUT(run_command): hi",
			},
			want: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ExtractLoadedSkillsFromCalls(tc.toolCalls)
			require.Len(t, got, len(tc.want), "ExtractLoadedSkillsFromCalls() = %v", got)
			for i := range got {
				assert.Equal(t, tc.want[i], got[i], "ExtractLoadedSkillsFromCalls()[%d]", i)
			}
		})
	}
}

// proceduralRows renders every procedural_candidates row in id order.
func proceduralRows(t testing.TB, db DBTX) []string {
	t.Helper()
	return queryStrings(t, db, `SELECT id || '|' || agent || '|' || thread_id || '|' || domain || '|' || loaded_skill || '|' || trigger_pattern || '|' ||
	steps_json::text || '|' || avoid_json::text || '|' || status || '|' || COALESCE(pr_number::text, '') FROM procedural_candidates ORDER BY id`)
}

// seedProceduralCandidates inserts candidates through the production
// InsertProceduralCandidate, replacing a missing embedding with a one-hot
// vector at dimension 100+i (orthogonal to every fixture embedding; the real
// column rejects empty vectors and zero vectors break cosine distance).
func seedProceduralCandidates(t testing.TB, store *SQLStore, cands []ProceduralCandidate) []int64 {
	t.Helper()
	ids := make([]int64, 0, len(cands))
	for i, cand := range cands {
		if len(cand.Embedding) == 0 {
			cand.Embedding = testEmbeddingAt(100+i, 1.0)
		}
		id, err := store.InsertProceduralCandidate(context.Background(), cand)
		require.NoError(t, err, "seed procedural candidate %q", cand.Trigger)
		ids = append(ids, id)
	}
	return ids
}

func TestSQLStore_InsertProceduralCandidate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		nilDB    bool
		sabotage string
		cand     ProceduralCandidate
		wantErr  bool
		wantID   int64
		wantRows []string
	}{
		{name: "NilDB", nilDB: true, cand: ProceduralCandidate{Trigger: "valid trigger"}, wantErr: true},
		{name: "EmptyTrigger", cand: ProceduralCandidate{Trigger: "   ", Embedding: testEmbedding(0.5)}, wantErr: true},
		{name: "InsertError", sabotage: sabotageProceduralInsert, cand: ProceduralCandidate{Trigger: "valid trigger", Embedding: testEmbedding(0.5)}, wantErr: true},
		{
			name: "SuccessWithPR",
			cand: ProceduralCandidate{
				ThreadID:    "t-100",
				Domain:      "common",
				LoadedSkill: "ha-operations",
				Trigger:     "  turn on porch light when motion detected  ",
				Steps:       []string{"call ha_search", "call ha_call_write_tool"},
				Avoid:       []string{"avoid loop"},
				Embedding:   testEmbedding(0.5),
				Status:      "consolidated",
				PRNumber:    42,
				Agent:       "agent-beta",
			},
			wantID:   1,
			wantRows: []string{`1|agent-beta|t-100|common|ha-operations|turn on porch light when motion detected|["call ha_search", "call ha_call_write_tool"]|["avoid loop"]|consolidated|42`},
		},
		{
			name:     "SuccessDefaults",
			cand:     ProceduralCandidate{Trigger: "valid trigger pattern", Embedding: testEmbedding(0.1)},
			wantID:   1,
			wantRows: []string{`1|aerial||discord||valid trigger pattern|[]|[]|pending|`},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.nilDB {
				_, err := (&SQLStore{}).InsertProceduralCandidate(context.Background(), tc.cand)
				require.Error(t, err, "InsertProceduralCandidate() on nil DB")
				return
			}
			store := newTestStore(t)
			execSQL(t, store.DB(), tc.sabotage)
			id, err := store.InsertProceduralCandidate(context.Background(), tc.cand)
			assertSQLStoreErr(t, err, tc.wantErr, nil)
			assert.Equal(t, tc.wantID, id, "InsertProceduralCandidate() id")
			assertEqualSlice(t, tc.wantRows, proceduralRows(t, store.DB()), "rows")
		})
	}
}

func TestSQLStore_GetPendingProceduralCandidates(t *testing.T) {
	t.Parallel()
	fixture := []ProceduralCandidate{
		{ThreadID: "t-1", LoadedSkill: "ha-operations", Trigger: "motion detected", Steps: []string{"step 1"}, Avoid: []string{"avoid 1"}, Embedding: testEmbeddingAt(0, 0.5)},
		{ThreadID: "t-2", Trigger: "already skipped", Status: "skipped", Embedding: testEmbeddingAt(1, 0.5)},
		{ThreadID: "t-3", Trigger: "unloaded skill trigger", Embedding: testEmbeddingAt(2, 0.5), Agent: "agent-beta", PRNumber: 5},
		{ThreadID: "t-4", Domain: "common", Trigger: "malformed json", Embedding: testEmbeddingAt(3, 0.5)},
	}
	// Row 1 is newest, so created_at ASC, id ASC yields 3, 4, 1; row 4 carries
	// JSON objects (not arrays) and row 3 NULL avoid, both decoded as [].
	const ordering = `UPDATE procedural_candidates SET created_at = CASE id WHEN 1 THEN '2026-10-01T13:00:00Z'::timestamptz ELSE '2026-10-01T12:00:00Z'::timestamptz END;
UPDATE procedural_candidates SET steps_json = '{"a": 1}', avoid_json = '{"b": 2}' WHERE id = 4;
ALTER TABLE procedural_candidates ALTER COLUMN avoid_json DROP NOT NULL; UPDATE procedural_candidates SET avoid_json = NULL WHERE id = 3`
	const bulk = `INSERT INTO procedural_candidates (trigger_pattern, embedding) SELECT 'bulk ' || g, array_fill(1::real, ARRAY[384])::vector FROM generate_series(1, 101) g`
	const nullThread = `ALTER TABLE procedural_candidates ALTER COLUMN thread_id DROP NOT NULL; UPDATE procedural_candidates SET thread_id = NULL`

	tests := []struct {
		name      string
		nilDB     bool
		cands     []ProceduralCandidate
		sql       string
		wantErr   bool
		wantCount int
		want      []string
	}{
		{name: "NilDB", nilDB: true, wantErr: true},
		{name: "QueryError", sql: sabotageProcedural, wantErr: true},
		{name: "ScanError", cands: fixture[:1], sql: nullThread, wantErr: true},
		{name: "Empty"},
		{
			name:      "OnlyPendingOrderedWithParsedJSON",
			cands:     fixture,
			sql:       ordering,
			wantCount: 3,
			want: []string{
				`3|agent-beta|t-3|discord||unloaded skill trigger|[]|[]|0.5@2|pending|5|2026-10-01T12:00:00Z`,
				`4|aerial|t-4|common||malformed json|[]|[]|0.5@3|pending|0|2026-10-01T12:00:00Z`,
				`1|aerial|t-1|discord|ha-operations|motion detected|["step 1"]|["avoid 1"]|0.5@0|pending|0|2026-10-01T13:00:00Z`,
			},
		},
		{name: "LimitedTo100", sql: bulk, wantCount: 100},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := &SQLStore{}
			if !tc.nilDB {
				store = newTestStore(t)
				seedProceduralCandidates(t, store, tc.cands)
				execSQL(t, store.DB(), tc.sql)
			}
			cands, err := store.GetPendingProceduralCandidates(context.Background())
			assertSQLStoreErr(t, err, tc.wantErr, nil)
			require.Len(t, cands, tc.wantCount, "GetPendingProceduralCandidates() count")
			if tc.want == nil {
				return
			}
			var got []string
			for _, c := range cands {
				dim := slices.IndexFunc(c.Embedding, func(v float32) bool { return v != 0 })
				got = append(got, fmt.Sprintf("%d|%s|%s|%s|%s|%s|%q|%q|%g@%d|%s|%d|%s", c.ID, c.Agent, c.ThreadID, c.Domain, c.LoadedSkill, c.Trigger,
					c.Steps, c.Avoid, c.Embedding[dim], dim, c.Status, c.PRNumber, c.CreatedAt.UTC().Format(time.RFC3339)))
			}
			assertEqualSlice(t, tc.want, got, "GetPendingProceduralCandidates()")
		})
	}
}

// statusFixture is three pending candidates (ids 1, 2, 3).
var statusFixture = []ProceduralCandidate{
	{Trigger: "first trigger pattern"},
	{Trigger: "second trigger pattern"},
	{Trigger: "third trigger pattern"},
}

func procStatusRows(t testing.TB, db DBTX) []string {
	t.Helper()
	return queryStrings(t, db, `SELECT id || ':' || status || ':' || COALESCE(pr_number::text, '-') FROM procedural_candidates ORDER BY id`)
}

func TestSQLStore_MarkProceduralCandidatesConsolidated(t *testing.T) {
	t.Parallel()
	pending := []string{"1:pending:-", "2:pending:-", "3:pending:-"}
	tests := []struct {
		name     string
		nilDB    bool
		sabotage string
		ids      []int64
		prNum    int
		wantErr  bool
		want     []string
	}{
		{name: "NilDB", nilDB: true, ids: []int64{1}, prNum: 10, wantErr: true},
		{name: "EmptyIDsNoOp", prNum: 10, want: pending},
		{name: "ExecError", sabotage: sabotageProceduralUpdate, ids: []int64{1, 2}, prNum: 10, wantErr: true, want: pending},
		{name: "Success", ids: []int64{1, 2}, prNum: 10, want: []string{"1:consolidated:10", "2:consolidated:10", "3:pending:-"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.nilDB {
				err := (&SQLStore{}).MarkProceduralCandidatesConsolidated(context.Background(), tc.ids, tc.prNum)
				require.Error(t, err, "MarkProceduralCandidatesConsolidated() on nil DB")
				return
			}
			store := newTestStore(t)
			seedProceduralCandidates(t, store, statusFixture)
			execSQL(t, store.DB(), tc.sabotage)
			err := store.MarkProceduralCandidatesConsolidated(context.Background(), tc.ids, tc.prNum)
			assertSQLStoreErr(t, err, tc.wantErr, nil)
			assertEqualSlice(t, tc.want, procStatusRows(t, store.DB()), "rows")
		})
	}
}

func TestSQLStore_MarkProceduralCandidatesSkipped(t *testing.T) {
	t.Parallel()
	pending := []string{"1:pending:-", "2:pending:-", "3:pending:-"}
	tests := []struct {
		name     string
		nilDB    bool
		sabotage string
		ids      []int64
		wantErr  bool
		want     []string
	}{
		{name: "NilDB", nilDB: true, ids: []int64{1}, wantErr: true},
		{name: "EmptyIDsNoOp", want: pending},
		{name: "ExecError", sabotage: sabotageProceduralUpdate, ids: []int64{3}, wantErr: true, want: pending},
		{name: "Success", ids: []int64{2, 3}, want: []string{"1:pending:-", "2:skipped:-", "3:skipped:-"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if tc.nilDB {
				err := (&SQLStore{}).MarkProceduralCandidatesSkipped(context.Background(), tc.ids)
				require.Error(t, err, "MarkProceduralCandidatesSkipped() on nil DB")
				return
			}
			store := newTestStore(t)
			seedProceduralCandidates(t, store, statusFixture)
			execSQL(t, store.DB(), tc.sabotage)
			err := store.MarkProceduralCandidatesSkipped(context.Background(), tc.ids)
			assertSQLStoreErr(t, err, tc.wantErr, nil)
			assertEqualSlice(t, tc.want, procStatusRows(t, store.DB()), "rows")
		})
	}
}

type convSeedRow struct {
	msg          ConversationMessage
	agent        string
	responseText string
	status       string
	age          time.Duration
}

func seedConversationRows(t testing.TB, db DBTX, rows ...convSeedRow) {
	t.Helper()
	now := time.Now().UTC()
	for _, r := range rows {
		agent := r.agent
		if agent == "" {
			agent = config.DefaultStack
		}
		status := r.status
		if status == "" {
			status = "COMPLETED"
		}
		createdAt := now.Add(-r.age)
		execSQL(t, db, `INSERT INTO messages (
			id, row_id, agent, thread_id, channel_id, channel_name, thread_name,
			author_id, author_name, author_global_name, author_bot, is_admin,
			replying_to_author, replying_to_content, content, response_text, status, created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$18)`,
			r.msg.ID, r.msg.RowID, agent, r.msg.ThreadID, r.msg.ChannelID, r.msg.ChannelName, r.msg.ThreadName,
			r.msg.AuthorID, r.msg.AuthorName, r.msg.AuthorGlobalName, r.msg.AuthorBot, r.msg.IsAdmin,
			r.msg.ReplyingToAuthor, r.msg.ReplyingToContent, r.msg.Content, r.responseText, status, createdAt)
	}
}

func TestSQLStore_GetUnextractedConversationMessages(t *testing.T) {
	t.Parallel()
	fixture := []convSeedRow{
		{msg: ConversationMessage{ID: "m1", RowID: 1, ThreadID: "th-1", ChannelID: "ch-1", AuthorID: "u-1", AuthorName: "alice", Content: "below watermark"}, age: 30 * time.Minute},
		{msg: ConversationMessage{ID: "m2", RowID: 2, ThreadID: "th-1", ChannelID: "ch-1", ChannelName: "general", ThreadName: "chat", AuthorID: "u-2", AuthorName: "bob", AuthorGlobalName: "Bob B", IsAdmin: false, ReplyingToAuthor: "alice", ReplyingToContent: "hi", Content: "non-admin msg"}, responseText: "aerial echo", age: 25 * time.Minute},
		{msg: ConversationMessage{ID: "m3", RowID: 3, ThreadID: "th-2", ChannelID: "ch-2", AuthorID: "bot-1", AuthorName: "helperbot", AuthorBot: true, Content: "bot msg"}, age: 20 * time.Minute},
		{msg: ConversationMessage{ID: "m4", RowID: 4, ThreadID: "th-2", ChannelID: "ch-excl", AuthorID: "u-3", AuthorName: "carol", Content: "excluded channel"}, age: 15 * time.Minute},
		{msg: ConversationMessage{ID: "m5", RowID: 5, ThreadID: "th-3", ChannelID: "ch-1", AuthorID: "u-excl", AuthorName: "dave", Content: "excluded author"}, age: 10 * time.Minute},
		{msg: ConversationMessage{ID: "m6", RowID: 6, ThreadID: "th-3", ChannelID: "ch-1", AuthorID: "u-4", AuthorName: "eve", Content: "failed msg"}, status: "FAILED", age: 8 * time.Minute},
		{msg: ConversationMessage{ID: "m7", RowID: 7, ThreadID: "th-3", ChannelID: "ch-1", AuthorID: "u-4", AuthorName: "eve", Content: "other agent"}, agent: "other-agent", age: 6 * time.Minute},
		{msg: ConversationMessage{ID: "m8", RowID: 8, ThreadID: "th-4", ChannelID: "ch-3", AuthorID: "u-5", AuthorName: "frank", IsAdmin: true, Content: "admin msg"}, age: 5 * time.Minute},
		{msg: ConversationMessage{ID: "m9", RowID: 9, ThreadID: "th-4", ChannelID: "ch-3", AuthorID: "u-5", AuthorName: "frank", IsAdmin: true, Content: "admin silent"}, responseText: "[SILENT_TURN]", age: 4 * time.Minute},
		{msg: ConversationMessage{ID: "m10", RowID: 10, ThreadID: "th-4", ChannelID: "ch-3", AuthorID: "u-5", AuthorName: "frank", IsAdmin: true, Content: "admin answered"}, responseText: "  hello back  ", age: 3 * time.Minute},
		{msg: ConversationMessage{ID: "m11", RowID: 11, ThreadID: "th-4", ChannelID: "ch-3", AuthorID: "u-5", AuthorName: "frank", IsAdmin: true, Content: "admin whitespace"}, responseText: "   \n  ", age: 2 * time.Minute},
	}

	tests := []struct {
		name               string
		nilDB              bool
		sabotage           string
		afterRowID         int64
		limit              int
		agent              string
		includeBots        bool
		excludedChannelIDs []string
		excludedAuthorIDs  []string
		wantErr            bool
		wantIDs            []string
	}{
		{name: "NilDBError", nilDB: true, wantErr: true},
		{name: "QueryError", sabotage: sabotageMessages, wantErr: true},
		{
			name:               "ExcludesBotsChannelsAuthorsAndBelowWatermark",
			afterRowID:         1,
			limit:              20,
			agent:              config.DefaultStack,
			includeBots:        false,
			excludedChannelIDs: []string{"  ch-excl  ", ""},
			excludedAuthorIDs:  []string{"u-excl", "   "},
			wantIDs:            []string{"m2", "m8", "m9", "m10", "m11"},
		},
		{
			name:               "IncludesBotsWhenEnabled",
			afterRowID:         1,
			limit:              20,
			agent:              "",
			includeBots:        true,
			excludedChannelIDs: []string{"ch-excl"},
			excludedAuthorIDs:  []string{"u-excl"},
			wantIDs:            []string{"m2", "m3", "m8", "m9", "m10", "m11"},
		},
		{
			name:        "RespectsLimitAndAscendingOrder",
			afterRowID:  0,
			limit:       2,
			agent:       config.DefaultStack,
			includeBots: true,
			wantIDs:     []string{"m1", "m2"},
		},
		{
			name:        "FiltersByAgent",
			afterRowID:  0,
			limit:       10,
			agent:       "other-agent",
			includeBots: true,
			wantIDs:     []string{"m7"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := &SQLStore{}
			if !tc.nilDB {
				db := newTestDB(t)
				seedConversationRows(t, db, fixture...)
				execSQL(t, db, tc.sabotage)
				store = NewSQLStore(db)
			}
			got, err := store.GetUnextractedConversationMessages(
				context.Background(), tc.afterRowID, tc.limit, tc.agent,
				tc.includeBots, tc.excludedChannelIDs, tc.excludedAuthorIDs,
			)
			assertSQLStoreErr(t, err, tc.wantErr, nil)
			if tc.wantErr {
				return
			}
			ids := make([]string, 0, len(got))
			for _, m := range got {
				ids = append(ids, m.ID)
				switch m.ID {
				case "m2":
					assert.Equal(t, int64(2), m.RowID)
					assert.Equal(t, "th-1", m.ThreadID)
					assert.Equal(t, "ch-1", m.ChannelID)
					assert.Equal(t, "general", m.ChannelName)
					assert.Equal(t, "chat", m.ThreadName)
					assert.Equal(t, "u-2", m.AuthorID)
					assert.Equal(t, "bob", m.AuthorName)
					assert.Equal(t, "Bob B", m.AuthorGlobalName)
					assert.False(t, m.AuthorBot)
					assert.False(t, m.IsAdmin)
					assert.True(t, m.HasResponse)
					assert.Equal(t, "aerial echo", m.ResponseText)
					assert.Equal(t, "alice", m.ReplyingToAuthor)
					assert.Equal(t, "hi", m.ReplyingToContent)
					assert.Equal(t, "non-admin msg", m.Content)
					assert.False(t, m.CreatedAt.IsZero())
				case "m8":
					assert.False(t, m.HasResponse, "id=%s", m.ID)
					assert.Empty(t, m.ResponseText, "id=%s", m.ID)
				case "m9":
					assert.False(t, m.HasResponse, "id=%s", m.ID)
					assert.Equal(t, "[SILENT_TURN]", m.ResponseText, "id=%s", m.ID)
				case "m11":
					assert.False(t, m.HasResponse, "id=%s", m.ID)
					assert.Equal(t, "   \n  ", m.ResponseText, "id=%s", m.ID)
				case "m10":
					assert.True(t, m.HasResponse, "id=%s", m.ID)
					assert.Equal(t, "  hello back  ", m.ResponseText, "id=%s", m.ID)
				}
			}
			assertEqualSlice(t, tc.wantIDs, ids, "conversation message IDs")
		})
	}
}

func TestSQLStore_GetConversationMessagesInRange(t *testing.T) {
	t.Parallel()
	fixture := []convSeedRow{
		{msg: ConversationMessage{ID: "m1", RowID: 1, ThreadID: "th-1", ChannelID: "ch-1", AuthorID: "u-1", AuthorName: "alice", Content: "first"}, age: 30 * time.Minute},
		{msg: ConversationMessage{ID: "m2", RowID: 2, ThreadID: "th-1", ChannelID: "ch-1", ChannelName: "general", ThreadName: "chat", AuthorID: "u-2", AuthorName: "bob", AuthorGlobalName: "Bob B", IsAdmin: false, ReplyingToAuthor: "alice", ReplyingToContent: "hi", Content: "second"}, responseText: "aerial echo", age: 25 * time.Minute},
		{msg: ConversationMessage{ID: "m3", RowID: 3, ThreadID: "th-2", ChannelID: "ch-2", AuthorID: "bot-1", AuthorName: "helperbot", AuthorBot: true, Content: "bot msg"}, age: 20 * time.Minute},
		{msg: ConversationMessage{ID: "m4", RowID: 4, ThreadID: "th-2", ChannelID: "ch-excl", AuthorID: "u-3", AuthorName: "carol", Content: "excluded channel"}, age: 15 * time.Minute},
		{msg: ConversationMessage{ID: "m5", RowID: 5, ThreadID: "th-3", ChannelID: "ch-1", AuthorID: "u-excl", AuthorName: "dave", Content: "excluded author"}, age: 10 * time.Minute},
		{msg: ConversationMessage{ID: "m6", RowID: 6, ThreadID: "th-3", ChannelID: "ch-1", AuthorID: "u-4", AuthorName: "eve", Content: "failed msg"}, status: "FAILED", age: 8 * time.Minute},
		{msg: ConversationMessage{ID: "m7", RowID: 7, ThreadID: "th-3", ChannelID: "ch-1", AuthorID: "u-4", AuthorName: "eve", Content: "other agent"}, agent: "other-agent", age: 6 * time.Minute},
		{msg: ConversationMessage{ID: "m8", RowID: 8, ThreadID: "th-4", ChannelID: "ch-3", AuthorID: "u-5", AuthorName: "frank", IsAdmin: true, Content: "upper bound"}, responseText: "[NO_REPLY]", age: 5 * time.Minute},
		{msg: ConversationMessage{ID: "m9", RowID: 9, ThreadID: "th-4", ChannelID: "ch-3", AuthorID: "u-5", AuthorName: "frank", IsAdmin: true, Content: "beyond upper bound"}, age: 4 * time.Minute},
	}

	tests := []struct {
		name               string
		nilDB              bool
		sabotage           string
		afterRowID         int64
		maxRowID           int64
		limit              int
		agent              string
		includeBots        bool
		excludedChannelIDs []string
		excludedAuthorIDs  []string
		wantErr            bool
		wantIDs            []string
	}{
		{name: "NilDBError", nilDB: true, wantErr: true},
		{name: "QueryError", sabotage: sabotageMessages, afterRowID: 0, maxRowID: 8, wantErr: true},
		{
			name:        "BoundedRangeIncludesExactMaxRowID",
			afterRowID:  1,
			maxRowID:    8,
			limit:       10,
			agent:       config.DefaultStack,
			includeBots: true,
			wantIDs:     []string{"m2", "m3", "m4", "m5", "m8"},
		},
		{
			name:        "BoundedRangeSingleExactRow",
			afterRowID:  7,
			maxRowID:    8,
			limit:       10,
			agent:       config.DefaultStack,
			includeBots: true,
			wantIDs:     []string{"m8"},
		},
		{
			name:        "EmptyWhenAfterEqualsMax",
			afterRowID:  8,
			maxRowID:    8,
			limit:       10,
			agent:       config.DefaultStack,
			includeBots: true,
			wantIDs:     []string{},
		},
		{
			name:        "EmptyWhenAfterExceedsMax",
			afterRowID:  9,
			maxRowID:    5,
			limit:       10,
			agent:       config.DefaultStack,
			includeBots: true,
			wantIDs:     []string{},
		},
		{
			name:               "BoundedRangeAppliesExclusionsAndBotFilter",
			afterRowID:         0,
			maxRowID:           8,
			limit:              10,
			agent:              config.DefaultStack,
			includeBots:        false,
			excludedChannelIDs: []string{"  ch-excl  ", ""},
			excludedAuthorIDs:  []string{"u-excl", "   "},
			wantIDs:            []string{"m1", "m2", "m8"},
		},
		{
			name:        "UnboundedWhenMaxRowIDZero",
			afterRowID:  7,
			maxRowID:    0,
			limit:       10,
			agent:       config.DefaultStack,
			includeBots: true,
			wantIDs:     []string{"m8", "m9"},
		},
		{
			name:        "BoundedRangeRespectsLimit",
			afterRowID:  0,
			maxRowID:    8,
			limit:       2,
			agent:       config.DefaultStack,
			includeBots: true,
			wantIDs:     []string{"m1", "m2"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := &SQLStore{}
			if !tc.nilDB {
				db := newTestDB(t)
				seedConversationRows(t, db, fixture...)
				execSQL(t, db, tc.sabotage)
				store = NewSQLStore(db)
			}
			got, err := store.GetConversationMessagesInRange(
				context.Background(), tc.afterRowID, tc.maxRowID, tc.limit, tc.agent,
				tc.includeBots, tc.excludedChannelIDs, tc.excludedAuthorIDs,
			)
			assertSQLStoreErr(t, err, tc.wantErr, nil)
			if tc.wantErr {
				return
			}
			ids := make([]string, 0, len(got))
			for _, m := range got {
				ids = append(ids, m.ID)
				switch m.ID {
				case "m2":
					assert.True(t, m.HasResponse, "id=%s", m.ID)
					assert.Equal(t, "aerial echo", m.ResponseText, "id=%s", m.ID)
				case "m8":
					assert.False(t, m.HasResponse, "id=%s", m.ID)
					assert.Equal(t, "[NO_REPLY]", m.ResponseText, "id=%s", m.ID)
				}
			}
			assertEqualSlice(t, tc.wantIDs, ids, "range conversation message IDs")
		})
	}
}

func TestSQLStore_GetConversationSeedRowID(t *testing.T) {
	t.Parallel()
	fixture := []convSeedRow{
		{msg: ConversationMessage{ID: "s1", RowID: 10, ThreadID: "th-1", Content: "old completed"}, age: 48 * time.Hour},
		{msg: ConversationMessage{ID: "s2", RowID: 20, ThreadID: "th-1", Content: "old completed 2"}, age: 25 * time.Hour},
		{msg: ConversationMessage{ID: "s3", RowID: 30, ThreadID: "th-1", Content: "old failed"}, status: "FAILED", age: 30 * time.Hour},
		{msg: ConversationMessage{ID: "s4", RowID: 40, ThreadID: "th-1", Content: "old other agent"}, agent: "other-agent", age: 30 * time.Hour},
		{msg: ConversationMessage{ID: "s5", RowID: 50, ThreadID: "th-1", Content: "recent completed"}, age: 2 * time.Hour},
	}

	tests := []struct {
		name     string
		nilDB    bool
		empty    bool
		sabotage string
		agent    string
		lookback time.Duration
		wantErr  bool
		wantID   int64
	}{
		{name: "NilDBError", nilDB: true, wantErr: true},
		{name: "QueryError", sabotage: sabotageMessages, wantErr: true},
		{name: "EmptyReturnsZero", empty: true, lookback: 24 * time.Hour, wantID: 0},
		{name: "ReturnsMaxOlderThanLookback", agent: config.DefaultStack, lookback: 24 * time.Hour, wantID: 20},
		{name: "DefaultAgentUsedWhenBlank", agent: "  ", lookback: 24 * time.Hour, wantID: 20},
		{name: "OtherAgentScoped", agent: "other-agent", lookback: 24 * time.Hour, wantID: 40},
		{name: "NegativeLookbackClampedToZero", agent: config.DefaultStack, lookback: -time.Hour, wantID: 50},
		{name: "VeryLongLookbackReturnsZero", agent: config.DefaultStack, lookback: 72 * time.Hour, wantID: 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := &SQLStore{}
			if !tc.nilDB {
				db := newTestDB(t)
				if !tc.empty {
					seedConversationRows(t, db, fixture...)
				}
				execSQL(t, db, tc.sabotage)
				store = NewSQLStore(db)
			}
			got, err := store.GetConversationSeedRowID(context.Background(), tc.agent, tc.lookback)
			assertSQLStoreErr(t, err, tc.wantErr, nil)
			if tc.wantErr {
				return
			}
			assert.Equal(t, tc.wantID, got)
		})
	}
}

func TestSQLStore_GetOldestInFlightMessageRowID(t *testing.T) {
	t.Parallel()
	fixture := []convSeedRow{
		{msg: ConversationMessage{ID: "i1", RowID: 5, ThreadID: "th-1", Content: "below cursor pending"}, status: "PENDING", age: 5 * time.Minute},
		{msg: ConversationMessage{ID: "i2", RowID: 10, ThreadID: "th-1", Content: "stale pending"}, status: "PENDING", age: 3 * time.Hour},
		{msg: ConversationMessage{ID: "i3", RowID: 12, ThreadID: "th-1", Content: "failed recent"}, status: "FAILED", age: 5 * time.Minute},
		{msg: ConversationMessage{ID: "i4", RowID: 14, ThreadID: "th-1", Content: "other agent pending"}, agent: "other-agent", status: "PENDING", age: 5 * time.Minute},
		{msg: ConversationMessage{ID: "i5", RowID: 15, ThreadID: "th-1", Content: "completed recent"}, status: "COMPLETED", age: 5 * time.Minute},
		{msg: ConversationMessage{ID: "i6", RowID: 20, ThreadID: "th-1", Content: "recent pending"}, status: "PENDING", age: 10 * time.Minute},
		{msg: ConversationMessage{ID: "i7", RowID: 25, ThreadID: "th-1", Content: "recent processing"}, status: "PROCESSING", age: 5 * time.Minute},
	}

	tests := []struct {
		name       string
		afterRowID int64
		agent      string
		maxAge     time.Duration
		wantID     int64
	}{
		{name: "RespectsCursorStatusAgentAndMaxAge", afterRowID: 5, agent: config.DefaultStack, maxAge: 2 * time.Hour, wantID: 20},
		{name: "DefaultAgentWhenBlank", afterRowID: 20, agent: "  ", maxAge: 2 * time.Hour, wantID: 25},
		{name: "UnboundedMaxAgeIncludesStalePending", afterRowID: 5, agent: config.DefaultStack, maxAge: 0, wantID: 10},
		{name: "OtherAgentScoped", afterRowID: 5, agent: "other-agent", maxAge: 2 * time.Hour, wantID: 14},
		{name: "NoMatchingInFlightReturnsZero", afterRowID: 25, agent: config.DefaultStack, maxAge: 2 * time.Hour, wantID: 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := newTestDB(t)
			seedConversationRows(t, db, fixture...)
			store := NewSQLStore(db)
			got, err := store.GetOldestInFlightMessageRowID(context.Background(), tc.afterRowID, tc.agent, tc.maxAge)
			require.NoError(t, err)
			assert.Equal(t, tc.wantID, got)
		})
	}
}

func TestSQLStore_GetAdminTurnsAfterRowID(t *testing.T) {
	t.Parallel()
	seedAdminTurnWithChannel := func(t *testing.T, db DBTX, id string, rowID int64, agent, threadID, channelID, content, response, status string, isAdmin bool) {
		t.Helper()
		at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC).Add(time.Duration(rowID) * time.Second)
		var resp any
		if response != "" {
			resp = response
		}
		execSQL(t, db, `INSERT INTO messages (id, row_id, agent, thread_id, channel_id, content, response_text, status, is_admin, created_at, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $10)`,
			id, rowID, agent, threadID, channelID, content, resp, status, isAdmin, at)
	}

	seedFixture := func(t *testing.T, db DBTX) {
		t.Helper()
		seedAdminTurnWithChannel(t, db, "t5", 5, "agent-alpha", "th-1", "ch-eng", "old", "below cursor", "COMPLETED", true)
		seedAdminTurnWithChannel(t, db, "t12", 12, "agent-alpha", "th-1", "ch-eng", "hello", "world", "COMPLETED", true)
		seedAdminTurnWithChannel(t, db, "t13", 13, "agent-alpha", "th-1", "ch-eng", "guest", "not admin", "COMPLETED", false)
		seedAdminTurnWithChannel(t, db, "t14", 14, "agent-alpha", "th-1", "ch-eng", "pending", "not completed", "PENDING", true)
		seedAdminTurnWithChannel(t, db, "t15", 15, "agent-alpha", "th-1", "ch-eng", "silent", "[SILENT_TURN]", "COMPLETED", true)
		seedAdminTurnWithChannel(t, db, "t16", 16, "agent-alpha", "th-1", "ch-eng", "blank", "", "COMPLETED", true)
		seedAdminTurnWithChannel(t, db, "t19", 19, "agent-alpha", "th-1", "ch-eng", "follow up", "reply", "COMPLETED", true)
		seedAdminTurnWithChannel(t, db, "t20", 20, "aerial", "th-1", "ch-general", "default agent", "ok", "COMPLETED", true)
		seedAdminTurnWithChannel(t, db, "t21", 21, "agent-alpha", "th-2", "ch-other", "other thread", "ok", "COMPLETED", true)
	}

	tests := []struct {
		name       string
		nilDB      bool
		threadID   string
		afterRowID int64
		limit      int
		agent      string
		sabotage   string
		wantErr    bool
		want       []string // id|row|channel|content|response
	}{
		{name: "NilDBError", nilDB: true, threadID: "th-1", wantErr: true},
		{name: "EmptyThreadID", threadID: "   ", want: []string{}},
		{name: "QueryError", threadID: "th-1", sabotage: sabotageTurnReads, wantErr: true},
		{
			name:       "IgnoresExtractionWatermarksTableAndReturnsChannelID",
			threadID:   " th-1 ",
			afterRowID: 10,
			limit:      50,
			agent:      " agent-alpha ",
			sabotage:   sabotageWatermarks,
			want:       []string{"t12|12|ch-eng|hello|world", "t19|19|ch-eng|follow up|reply"},
		},
		{
			name:       "NegativeAfterRowIDClampedToZero",
			threadID:   "th-1",
			afterRowID: -5,
			limit:      1,
			agent:      "agent-alpha",
			want:       []string{"t5|5|ch-eng|old|below cursor"},
		},
		{
			name:       "BlankAgentDefaultsToStoreStack",
			threadID:   "th-1",
			afterRowID: 0,
			limit:      0,
			agent:      "  ",
			want:       []string{"t20|20|ch-general|default agent|ok"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := &SQLStore{}
			if !tc.nilDB {
				db := newTestDB(t)
				seedFixture(t, db)
				execSQL(t, db, tc.sabotage)
				store = NewSQLStore(db)
			}
			turns, err := store.GetAdminTurnsAfterRowID(context.Background(), tc.threadID, tc.afterRowID, tc.limit, tc.agent)
			assertSQLStoreErr(t, err, tc.wantErr, nil)
			if tc.wantErr {
				return
			}
			got := make([]string, 0, len(turns))
			for _, m := range turns {
				got = append(got, strings.Join([]string{m.ID, strconv.FormatInt(m.RowID, 10), m.ChannelID, m.Content, m.ResponseText}, "|"))
			}
			assert.Equal(t, tc.want, got)
		})
	}
}
