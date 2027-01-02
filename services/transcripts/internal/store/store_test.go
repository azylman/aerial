package store

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgvector/pgvector-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pgtest"
	"github.com/azylman/aerial/pkg/pgutil"
	"github.com/azylman/aerial/pkg/transcriptwire"
)

func TestMain(m *testing.M) {
	os.Exit(pgtest.Main(m))
}

// newTestStore opens a private clone of the production schema through the
// production constructor (pgutil.OpenSQL, as RunApp does).
func newTestStore(t *testing.T, stack string) *Store {
	t.Helper()
	db, err := pgutil.OpenSQL(context.Background(), pgtest.NewDSN(t), pgutil.SQLOptions{})
	require.NoError(t, err, "open test database")
	t.Cleanup(func() { _ = db.Close() })
	return NewStore(db, stack)
}

func testBatch(session string, mtime time.Time, first, last int, final, reset bool) transcriptwire.TranscriptStepBatch {
	steps := make([]transcriptwire.TranscriptStep, 0, last-first+1)
	for i := first; i <= last; i++ {
		steps = append(steps, transcriptwire.TranscriptStep{StepIndex: i, Type: "model_response", Content: "content"})
	}
	return transcriptwire.TranscriptStepBatch{
		Stack: "aerial", SessionID: session, ThreadID: "thread-1", Engine: "agy",
		FileMtime: mtime, BaseStep: first, FirstStep: first, LastStep: last,
		Final: final, Reset: reset, Steps: steps,
	}
}

func TestDecideBatch(t *testing.T) {
	t.Parallel()
	epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		cur   sessionCursor
		batch transcriptwire.TranscriptStepBatch
		want  BatchDecision
	}{
		{"no row inserts", sessionCursor{}, testBatch("s", epoch, 0, 4, false, false), DecisionInsert},
		{"older epoch is stale", sessionCursor{found: true, lastMtime: epoch, lastStep: 4}, testBatch("s", epoch.Add(-time.Hour), 5, 6, false, false), DecisionStale},
		{"redelivered reset at epoch re-publishes", sessionCursor{found: true, lastMtime: epoch, lastStep: 4}, testBatch("s", epoch, 0, 2, false, true), DecisionDuplicateFinal},
		{"reset on newer epoch deletes then inserts", sessionCursor{found: true, lastMtime: epoch, lastStep: 4}, testBatch("s", epoch.Add(time.Hour), 0, 2, false, true), DecisionReset},
		{"equal epoch reset past cursor deletes then inserts", sessionCursor{found: true, lastMtime: epoch, lastStep: 1}, testBatch("s", epoch, 0, 4, false, true), DecisionReset},
		{"reset on older epoch is stale", sessionCursor{found: true, lastMtime: epoch, lastStep: 4}, testBatch("s", epoch.Add(-time.Hour), 0, 2, false, true), DecisionStale},
		{"indexed final re-publishes", sessionCursor{found: true, lastMtime: epoch, lastStep: 4, indexedFinal: true}, testBatch("s", epoch, 0, 4, true, false), DecisionDuplicateFinal},
		{"final past cursor appends", sessionCursor{found: true, lastMtime: epoch, lastStep: 4, indexedFinal: true}, testBatch("s", epoch, 5, 6, true, false), DecisionAppend},
		{"non-final at cursor appends", sessionCursor{found: true, lastMtime: epoch, lastStep: 4}, testBatch("s", epoch, 0, 4, false, false), DecisionAppend},
		{"equal epoch appends", sessionCursor{found: true, lastMtime: epoch, lastStep: 4}, testBatch("s", epoch, 5, 9, false, false), DecisionAppend},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, decideBatch(tc.cur, tc.batch), "decideBatch()")
		})
	}
}

type applyBatchCase struct {
	name            string
	seed            []transcriptwire.TranscriptStepBatch
	batch           transcriptwire.TranscriptStepBatch
	wantDecision    BatchDecision
	wantSteps       int
	wantLastStep    int
	wantStepContent map[int]string
}

func finalSeedBatch(session string, mtime time.Time) transcriptwire.TranscriptStepBatch {
	b := testBatch(session, mtime, 0, 4, false, false)
	b.Final = true
	return b
}

func rewrittenResetBatch(session string, mtime time.Time) transcriptwire.TranscriptStepBatch {
	b := testBatch(session, mtime, 0, 2, false, true)
	for i := range b.Steps {
		b.Steps[i].Content = "rewritten"
	}
	return b
}

func runApplyBatchCase(t *testing.T, tc applyBatchCase) {
	t.Helper()
	store := newTestStore(t, "aerial")
	ctx := context.Background()
	for _, s := range tc.seed {
		_, err := store.ApplyBatch(ctx, s)
		require.NoError(t, err, "seed ApplyBatch")
	}
	outcome, err := store.ApplyBatch(ctx, tc.batch)
	require.NoError(t, err, "ApplyBatch()")
	assert.Equal(t, tc.wantDecision, outcome.Decision, "Decision")
	assert.Equal(t, tc.wantSteps, outcome.StepsIndexed, "StepsIndexed")
	assert.Equal(t, tc.wantDecision == DecisionStale, outcome.Stale, "Stale")
	marks, err := store.GetWatermarks(ctx, "aerial")
	require.NoError(t, err, "GetWatermarks()")
	require.Len(t, marks, 1, "watermarks = %+v", marks)
	require.Equal(t, tc.wantLastStep, marks[0].LastIndexedStep, "watermark last step")
	assertStepContents(ctx, t, store, tc.wantStepContent)
}

func assertStepContents(ctx context.Context, t *testing.T, store *Store, want map[int]string) {
	t.Helper()
	if want == nil {
		return
	}
	steps, err := store.GetSteps(ctx, "aerial", "sess-1", 0, 10)
	require.NoError(t, err, "GetSteps()")
	got := map[int]string{}
	for _, st := range steps {
		got[st.StepIndex] = st.Content
	}
	for idx, want := range want {
		assert.Equal(t, want, got[idx], "step %d content", idx)
	}
	assert.Len(t, steps, len(want), "reset left %d steps", len(steps))
}

func TestApplyBatch(t *testing.T) {
	t.Parallel()
	epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	plainSeed := testBatch("sess-1", epoch, 0, 4, false, false)
	finalSeed := finalSeedBatch("sess-1", epoch)
	resetSeed := testBatch("sess-1", epoch, 0, 1, false, false)
	resetBatch := rewrittenResetBatch("sess-1", epoch)
	tests := []applyBatchCase{
		{"first batch inserts", nil, testBatch("sess-1", epoch, 0, 4, false, false), DecisionInsert, 5, 4, nil},
		{"next batch appends", []transcriptwire.TranscriptStepBatch{plainSeed}, testBatch("sess-1", epoch.Add(time.Hour), 5, 6, true, false), DecisionAppend, 2, 6, nil},
		{"older epoch batch is stale", []transcriptwire.TranscriptStepBatch{plainSeed}, testBatch("sess-1", epoch.Add(-time.Hour), 5, 6, false, false), DecisionStale, 0, 4, nil},
		{"reset rewrites steps", []transcriptwire.TranscriptStepBatch{resetSeed}, resetBatch, DecisionReset, 3, 2, map[int]string{0: "rewritten", 1: "rewritten", 2: "rewritten"}},
		{"duplicate final re-publishes without steps", []transcriptwire.TranscriptStepBatch{finalSeed}, finalSeed, DecisionDuplicateFinal, 0, 4, nil},
		{"redelivered reset after append re-publishes", []transcriptwire.TranscriptStepBatch{resetBatch}, resetBatch, DecisionDuplicateFinal, 0, 2, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runApplyBatchCase(t, tc)
		})
	}
}

func TestApplyBatchValidation(t *testing.T) {
	t.Parallel()
	epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	badAgentBatch := testBatch("s", epoch, 0, 1, false, false)
	badAgentBatch.Agent = "invalid_slug!"
	tests := []struct {
		name      string
		storeKind string
		batch     transcriptwire.TranscriptStepBatch
		wantErr   string
	}{
		{"nil database", "nildb", testBatch("s", epoch, 0, 1, false, false), "database is nil"},
		{"empty stack is read-only", "nostack", testBatch("s", epoch, 0, 1, false, false), "cannot be empty for stack-scoped writes"},
		{"empty session id", "ok", testBatch("", epoch, 0, 1, false, false), "session id cannot be empty"},
		{"invalid agent slug", "ok", badAgentBatch, "invalid transcript batch agent slug"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var store *Store
			switch tc.storeKind {
			case "nildb":
				store = NewStore(nil, "aerial")
			case "nostack":
				store = newTestStore(t, "")
			default:
				store = newTestStore(t, "aerial")
			}
			_, err := store.ApplyBatch(context.Background(), tc.batch)
			assert.ErrorContains(t, err, tc.wantErr, "ApplyBatch()")
		})
	}
}

func TestApplyBatchConcurrentDuplicateFirstBatch(t *testing.T) {
	t.Parallel()
	store := newTestStore(t, "aerial")
	ctx := context.Background()
	epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	batch := testBatch("sess-dup", epoch, 0, 3, false, false)

	first, err := store.ApplyBatch(ctx, batch)
	require.NoError(t, err, "first ApplyBatch()")
	second, err := store.ApplyBatch(ctx, batch)
	require.NoError(t, err, "redelivered ApplyBatch()")
	require.Equal(t, DecisionInsert, first.Decision, "first decision")
	require.Equal(t, DecisionAppend, second.Decision, "second decision")
	require.Equal(t, 0, second.StepsIndexed, "redelivery indexed %d steps", second.StepsIndexed)
	steps, err := store.GetSteps(ctx, "aerial", "sess-dup", 0, 10)
	require.NoError(t, err, "GetSteps")
	require.Len(t, steps, 4, "steps")
}

func TestApplyBatchRacingFirstBatches(t *testing.T) {
	t.Parallel()
	store := newTestStore(t, "aerial")
	ctx := context.Background()
	epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	batch := testBatch("sess-race", epoch, 0, 3, false, false)

	// Two deliveries of the same first batch race on separate connections:
	// the summary insert and step inserts collide on primary keys, so
	// exactly four steps land and are counted once in total.
	var wg sync.WaitGroup
	outcomes := make([]BatchOutcome, 2)
	errs := make([]error, 2)
	for i := range outcomes {
		wg.Go(func() { outcomes[i], errs[i] = store.ApplyBatch(ctx, batch) })
	}
	wg.Wait()
	for i, err := range errs {
		require.NoError(t, err, "delivery %d ApplyBatch()", i)
	}
	assert.Equal(t, 4, outcomes[0].StepsIndexed+outcomes[1].StepsIndexed, "deliveries indexed %d + %d steps", outcomes[0].StepsIndexed, outcomes[1].StepsIndexed)
	steps, err := store.GetSteps(ctx, "aerial", "sess-race", 0, 10)
	require.NoError(t, err, "GetSteps")
	require.Len(t, steps, 4, "steps")
}

func TestApplyBatchRedeliveredResetPreservesAppends(t *testing.T) {
	t.Parallel()
	store := newTestStore(t, "aerial")
	ctx := context.Background()
	epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	reset := testBatch("sess-replay", epoch, 0, 2, false, true)
	appended := testBatch("sess-replay", epoch, 3, 4, false, false)

	_, err := store.ApplyBatch(ctx, reset)
	require.NoError(t, err, "reset ApplyBatch()")
	_, err = store.ApplyBatch(ctx, appended)
	require.NoError(t, err, "append ApplyBatch()")
	replay, err := store.ApplyBatch(ctx, reset)
	require.NoError(t, err, "replay ApplyBatch()")
	require.Equal(t, DecisionDuplicateFinal, replay.Decision, "replay decision")
	require.Equal(t, 0, replay.StepsIndexed, "replay steps indexed")
	steps, err := store.GetSteps(ctx, "aerial", "sess-replay", 0, 10)
	require.NoError(t, err, "GetSteps")
	require.Len(t, steps, 5, "steps, want all 5 preserved")
	marks, err := store.GetWatermarks(ctx, "aerial")
	require.NoError(t, err, "GetWatermarks")
	require.Len(t, marks, 1, "watermarks = %+v", marks)
	require.Equal(t, 4, marks[0].LastIndexedStep, "watermark cursor")
}

func TestAcquireThreadSummaryLock(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		threadID string
		wantErr  bool
	}{
		{"valid thread locks", "thread-1", false},
		{"empty thread rejected", "  ", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := newTestStore(t, "aerial")
			release, err := store.AcquireThreadSummaryLock(context.Background(), tc.threadID)
			require.Equal(t, tc.wantErr, err != nil, "AcquireThreadSummaryLock()")
			if tc.wantErr {
				return
			}
			release()
			release()
		})
	}
}

func TestAcquireThreadSummaryLockNilStore(t *testing.T) {
	t.Parallel()
	var store *Store
	_, err := store.AcquireThreadSummaryLock(context.Background(), "thread-1")
	assert.Error(t, err, "expected error from nil store")
}

// advisoryLocks counts advisory locks currently granted in the test database.
func advisoryLocks(t *testing.T, store *Store) int {
	t.Helper()
	var n int
	err := store.db.QueryRowContext(context.Background(),
		`SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND granted AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`).Scan(&n)
	require.NoError(t, err, "count advisory locks")
	return n
}

func TestAcquireThreadSummaryLockExclusion(t *testing.T) {
	t.Parallel()
	store := newTestStore(t, "aerial")
	ctx := context.Background()
	release, err := store.AcquireThreadSummaryLock(ctx, "thread-1")
	require.NoError(t, err, "AcquireThreadSummaryLock()")
	require.Equal(t, 1, advisoryLocks(t, store), "advisory locks held")
	// A second summarizer for the same thread blocks until its deadline.
	waitCtx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
	defer cancel()
	_, waitErr := store.AcquireThreadSummaryLock(waitCtx, "thread-1")
	require.ErrorContains(t, waitErr, "acquire summary lock", "contended AcquireThreadSummaryLock()")
	// The client gave up at its deadline, but the server backend may still be
	// queued on the lock until the async cancel lands; it would grab thread-1
	// on release and make the count below race. Terminate it and wait (up to
	// 5 s) for it to exit before releasing.
	_, killErr := store.db.ExecContext(ctx,
		`SELECT pg_terminate_backend(pid, 5000) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`)
	require.NoError(t, killErr, "terminate abandoned lock waiter")
	other, err := store.AcquireThreadSummaryLock(ctx, "thread-2")
	require.NoError(t, err, "other thread AcquireThreadSummaryLock()")
	other()
	release()
	require.Equal(t, 0, advisoryLocks(t, store), "advisory locks held after release")
	again, err := store.AcquireThreadSummaryLock(ctx, "thread-1")
	require.NoError(t, err, "re-acquire after release")
	again()
}

func TestAcquireThreadSummaryLockTerminatedSession(t *testing.T) {
	t.Parallel()
	store := newTestStore(t, "aerial")
	ctx := context.Background()
	release, err := store.AcquireThreadSummaryLock(ctx, "thread-term")
	require.NoError(t, err, "AcquireThreadSummaryLock()")
	// Kill the lock holder's backend so the release's unlock fails and the
	// connection is destroyed instead of returned to the pool.
	_, killErr := store.db.ExecContext(ctx,
		`SELECT pg_terminate_backend(pid, 5000) FROM pg_locks WHERE locktype = 'advisory' AND pid <> pg_backend_pid() AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`)
	require.NoError(t, killErr, "terminate lock holder")
	release()
	release()
	reacquireCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	again, err := store.AcquireThreadSummaryLock(reacquireCtx, "thread-term")
	require.NoError(t, err, "re-acquire after terminated holder")
	again()
	require.Equal(t, 0, advisoryLocks(t, store), "advisory locks held")
}

func TestSummaryLockKey(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "transcripts-summary:thread-1", summaryLockKey("  thread-1 "), "summaryLockKey")
}

func TestExtractPgxConn(t *testing.T) {
	t.Parallel()
	fakePgx := &pgx.Conn{}
	wrapper := &fakeConnWrapper{conn: fakePgx}
	tests := []struct {
		name    string
		input   any
		wantNil bool
	}{
		{"nil input", nil, true},
		{"unrelated type", "not-a-conn", true},
		{"direct pgx conn", fakePgx, false},
		{"wrapper conn", wrapper, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := extractPgxConn(tc.input)
			if tc.wantNil {
				require.Nil(t, got, "extractPgxConn()")
			} else {
				require.Same(t, fakePgx, got, "extractPgxConn()")
			}
		})
	}
}

type fakeConnWrapper struct {
	conn *pgx.Conn
}

func (w *fakeConnWrapper) Conn() *pgx.Conn {
	return w.conn
}

func runDestroyConnCase(ctx context.Context, t *testing.T, store *Store, name string, holdLock, closeBefore bool) {
	t.Helper()
	conn, err := store.db.Conn(ctx)
	require.NoError(t, err, "conn")
	lockKey := "test-destroy-conn-" + name
	if holdLock {
		_, lockErr := conn.ExecContext(ctx, `SELECT pg_advisory_lock(hashtext($1))`, lockKey)
		require.NoError(t, lockErr, "acquire lock")
	}
	if closeBefore {
		require.NoError(t, conn.Close(), "close")
	}
	destroyConn(conn)
	assert.Error(t, conn.Close(), "expected error closing destroyed conn")
	if !holdLock {
		return
	}
	probeConn, err := store.db.Conn(ctx)
	require.NoError(t, err, "probe conn")
	defer probeConn.Close()

	deadline := time.Now().Add(5 * time.Second)
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		var acquired bool
		if queryErr := probeConn.QueryRowContext(ctx, `SELECT pg_try_advisory_lock(hashtext($1))`, lockKey).Scan(&acquired); queryErr == nil && acquired {
			_, unlockErr := probeConn.ExecContext(ctx, `SELECT pg_advisory_unlock(hashtext($1))`, lockKey)
			require.NoError(t, unlockErr, "unlock advisory lock")
			return
		}
		if time.Now().After(deadline) {
			require.FailNow(t, "timed out waiting for advisory lock release after destroyConn")
		}
		select {
		case <-ctx.Done():
			require.FailNow(t, "context cancelled", "%v", ctx.Err())
		case <-ticker.C:
		}
	}
}

func TestDestroyConn(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		holdLock    bool
		closeBefore bool
	}{
		{name: "already closed", holdLock: false, closeBefore: true},
		{name: "live without advisory lock", holdLock: false, closeBefore: false},
		{name: "live holding advisory lock", holdLock: true, closeBefore: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := newTestStore(t, "aerial")
			runDestroyConnCase(context.Background(), t, store, tc.name, tc.holdLock, tc.closeBefore)
		})
	}
}

func TestParseStepCreatedAt(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	tests := []struct {
		name    string
		raw     string
		want    time.Time
		useNear bool
	}{
		{"empty string", "", now, true},
		{"rfc3339nano", "2026-11-18T12:00:00.123456789Z", time.Date(2026, 11, 18, 12, 0, 0, 123456789, time.UTC), false},
		{"rfc3339", "2026-11-18T12:00:00Z", time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC), false},
		{"garbage string", "not-a-timestamp", now, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := parseStepCreatedAt(tc.raw)
			if tc.useNear {
				assert.WithinRange(t, got, now.Add(-time.Minute), time.Now().UTC().Add(time.Minute), "parseStepCreatedAt(%q) want near now", tc.raw)
			} else {
				assert.WithinDuration(t, tc.want, got, 0, "parseStepCreatedAt(%q)", tc.raw)
			}
		})
	}
}

// abortFn is a trigger function each sabotage row installs in its own
// cloned database to make one production statement fail.
const abortFn = `CREATE FUNCTION abort_write() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'sabotaged write'; END $$;`

func TestApplyBatchExecFailures(t *testing.T) {
	t.Parallel()
	epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	plainSeed := testBatch("sess-x", epoch, 0, 1, false, false)
	newInsert := testBatch("sess-new", epoch, 0, 1, false, false)
	appendBatch := testBatch("sess-x", epoch.Add(time.Hour), 2, 3, false, false)
	resetBatch := rewrittenResetBatch("sess-x", epoch)
	tests := []struct {
		name        string
		seed        bool
		batch       transcriptwire.TranscriptStepBatch
		sabotageSQL string
		wantSub     string
	}{
		{"lock row fails", false, newInsert, `DROP TABLE session_summaries CASCADE`, "lock session summary row"},
		{"reset delete fails", true, resetBatch, abortFn + `CREATE TRIGGER abort_delete BEFORE DELETE ON transcript_steps FOR EACH ROW WHEN (OLD.session_id = 'sess-x') EXECUTE FUNCTION abort_write();`, "reset transcript steps"},
		{"reset upsert fails", true, resetBatch, abortFn + `CREATE TRIGGER abort_summary_insert BEFORE INSERT ON session_summaries FOR EACH ROW WHEN (NEW.session_id = 'sess-x') EXECUTE FUNCTION abort_write();`, "upsert reset session summary"},
		{"insert summary fails", false, newInsert, abortFn + `CREATE TRIGGER abort_summary_insert BEFORE INSERT ON session_summaries FOR EACH ROW WHEN (NEW.session_id = 'sess-new') EXECUTE FUNCTION abort_write();`, "insert session summary"},
		{"insert path step fails", false, newInsert, abortFn + `CREATE TRIGGER abort_step_insert BEFORE INSERT ON transcript_steps FOR EACH ROW WHEN (NEW.session_id = 'sess-new') EXECUTE FUNCTION abort_write();`, "insert transcript step"},
		{"append path step fails", true, appendBatch, abortFn + `CREATE TRIGGER abort_step_insert BEFORE INSERT ON transcript_steps FOR EACH ROW WHEN (NEW.session_id = 'sess-x') EXECUTE FUNCTION abort_write();`, "insert transcript step"},
		{"insert advance fails", false, newInsert, abortFn + `CREATE TRIGGER abort_summary_update BEFORE UPDATE ON session_summaries FOR EACH ROW WHEN (NEW.session_id = 'sess-new') EXECUTE FUNCTION abort_write();`, "advance session summary"},
		{"append advance fails", true, appendBatch, abortFn + `CREATE TRIGGER abort_summary_update BEFORE UPDATE ON session_summaries FOR EACH ROW WHEN (NEW.session_id = 'sess-x') EXECUTE FUNCTION abort_write();`, "advance session summary"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := newTestStore(t, "aerial")
			ctx := context.Background()
			if tc.seed {
				_, err := store.ApplyBatch(ctx, plainSeed)
				require.NoError(t, err, "seed")
			}
			_, err := store.db.ExecContext(ctx, tc.sabotageSQL)
			require.NoError(t, err, "sabotage")
			_, err = store.ApplyBatch(ctx, tc.batch)
			assert.ErrorContains(t, err, tc.wantSub, "ApplyBatch()")
		})
	}
}

func TestApplyBatchEmptyStackDefaults(t *testing.T) {
	t.Parallel()
	store := newTestStore(t, "aerial")
	epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	batch := testBatch("sess-d", epoch, 0, 1, false, false)
	batch.Stack = "  "
	outcome, err := store.ApplyBatch(context.Background(), batch)
	require.NoError(t, err, "ApplyBatch()")
	assert.Equal(t, DecisionInsert, outcome.Decision, "outcome decision")
	assert.Equal(t, 2, outcome.StepsIndexed, "outcome steps indexed")
}

func TestApplyBatchEmptySteps(t *testing.T) {
	t.Parallel()
	store := newTestStore(t, "aerial")
	epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	batch := testBatch("sess-empty", epoch, 0, 0, false, false)
	batch.Steps = nil
	batch.FirstStep, batch.LastStep = 0, 0
	outcome, err := store.ApplyBatch(context.Background(), batch)
	require.NoError(t, err, "ApplyBatch()")
	assert.Equal(t, DecisionInsert, outcome.Decision, "outcome decision")
	assert.Equal(t, 0, outcome.StepsIndexed, "outcome steps indexed")
}

func TestApplyBatchAppendEqualEpoch(t *testing.T) {
	t.Parallel()
	store := newTestStore(t, "aerial")
	ctx := context.Background()
	epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	_, err := store.ApplyBatch(ctx, testBatch("sess-eq", epoch, 0, 2, false, false))
	require.NoError(t, err, "seed")
	outcome, err := store.ApplyBatch(ctx, testBatch("sess-eq", epoch, 3, 4, false, false))
	require.NoError(t, err, "ApplyBatch()")
	assert.Equal(t, DecisionAppend, outcome.Decision, "outcome decision")
	assert.Equal(t, 2, outcome.StepsIndexed, "outcome steps indexed")
}

func TestApplyBatchMultiAgent(t *testing.T) {
	t.Parallel()
	store := newTestStore(t, "aerial")
	ctx := context.Background()
	epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)

	batchAlpha := testBatch("sess-alpha", epoch, 0, 2, false, false)
	batchAlpha.Agent = "agent-alpha"
	batchAlpha.Stack = "agent-alpha"

	outcome, err := store.ApplyBatch(ctx, batchAlpha)
	require.NoError(t, err, "ApplyBatch(agent-alpha)")
	require.Equal(t, DecisionInsert, outcome.Decision, "outcome decision")
	require.Equal(t, 3, outcome.StepsIndexed, "outcome steps indexed")

	steps, err := store.GetSteps(ctx, "agent-alpha", "sess-alpha", 0, 5)
	require.NoError(t, err, "GetSteps(agent-alpha)")
	require.Len(t, steps, 3)
}

func TestStoreSummaryOperations(t *testing.T) {
	t.Parallel()
	store := newTestStore(t, "aerial")
	ctx := context.Background()
	now := time.Date(2026, 11, 22, 10, 0, 0, 0, time.UTC)
	epoch := now.Add(-time.Hour)

	batch := testBatch("sess-due", epoch, 0, 5, true, false)
	_, err := store.ApplyBatch(ctx, batch)
	require.NoError(t, err, "seed batch")

	candidates, err := store.ListDueSessions(ctx, 10*time.Minute, 1, 10, now)
	require.NoError(t, err, "ListDueSessions()")
	require.Len(t, candidates, 1, "ListDueSessions() returned %d candidates", len(candidates))
	cand := candidates[0]
	assert.Equal(t, "sess-due", cand.SessionID, "candidate session")
	assert.Equal(t, 5, cand.LastIndexed, "candidate last indexed")

	wantVec := make([]float32, 384)
	wantVec[0] = 0.25
	wantVec[1] = 0.5
	require.NoError(t, store.SaveSummary(ctx, "aerial", "sess-due", "persisted summary", wantVec, cand.LastIndexed), "SaveSummary()")

	var gotVec pgvector.Vector
	require.NoError(t, store.db.QueryRowContext(ctx,
		`SELECT embedding FROM session_summaries WHERE agent = 'aerial' AND session_id = 'sess-due'`).Scan(&gotVec), "read embedding")
	assert.Equal(t, wantVec, gotVec.Slice(), "persisted embedding")

	after, afterErr := store.ListDueSessions(ctx, 10*time.Minute, 1, 10, now)
	require.NoError(t, afterErr, "ListDueSessions() after save")
	assert.Empty(t, after, "ListDueSessions() after save returned %d candidates", len(after))

	require.NoError(t, store.SaveSummary(ctx, "aerial", "sess-due", "persisted summary no vec", nil, cand.LastIndexed), "SaveSummary(nil)")
	var isNull bool
	require.NoError(t, store.db.QueryRowContext(ctx,
		`SELECT embedding IS NULL FROM session_summaries WHERE agent = 'aerial' AND session_id = 'sess-due'`).Scan(&isNull), "read null embedding")
	assert.True(t, isNull, "expected NULL embedding when empty vector saved")

	require.NoError(t, store.SaveSummary(ctx, "aerial", "sess-due", "persisted summary bad dim", []float32{0.1, 0.2}, cand.LastIndexed), "SaveSummary(bad dim)")
	var badDimNull bool
	var gotSummary string
	require.NoError(t, store.db.QueryRowContext(ctx,
		`SELECT summary, embedding IS NULL FROM session_summaries WHERE agent = 'aerial' AND session_id = 'sess-due'`).Scan(&gotSummary, &badDimNull), "read bad-dim summary")
	assert.Equal(t, "persisted summary bad dim", gotSummary, "summary persisted on wrong embedding dimension")
	assert.True(t, badDimNull, "expected NULL embedding when wrong-dimension vector saved")
}

func TestStoreSummaryValidationErrors(t *testing.T) {
	t.Parallel()
	st := newTestStore(t, "aerial")
	emptyStackStore := NewStore(st.db, "")
	_, err := emptyStackStore.ListDueSessions(context.Background(), time.Hour, 1, 10, time.Now())
	assert.Error(t, err, "expected ListDueSessions error on empty stack")
	assert.Error(t, emptyStackStore.SaveSummary(context.Background(), "aerial", "s", "sum", nil, 1), "expected SaveSummary error on empty stack")
}

func TestStoreClosedDBErrors(t *testing.T) {
	t.Parallel()
	store := newTestStore(t, "aerial")
	_ = store.db.Close()
	epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	batch := testBatch("sess-closed", epoch, 0, 1, false, false)

	_, err := store.ApplyBatch(context.Background(), batch)
	assert.Error(t, err, "expected ApplyBatch error on closed db")
	_, err = store.AcquireThreadSummaryLock(context.Background(), "thread-closed")
	assert.Error(t, err, "expected AcquireThreadSummaryLock error on closed db")
	_, err = store.ListDueSessions(context.Background(), time.Hour, 1, 10, time.Now())
	assert.Error(t, err, "expected ListDueSessions error on closed db")
	assert.Error(t, store.SaveSummary(context.Background(), "aerial", "s", "sum", nil, 1), "expected SaveSummary error on closed db")
}

type recordSummaryRejectionCase struct {
	name           string
	stack          string
	presetAttempts int
	session        string
	lastIndexed    int
	closeDB        bool
	wantAttempts   int
	wantStored     int
	wantDue        bool
	wantErr        bool
}

// seedRejectionStore seeds sess-1 with steps 0..4 and presetAttempts rejected
// answers, returning the writer store and a store bound to stack.
func seedRejectionStore(t *testing.T, stack string, presetAttempts int) (*Store, *Store) {
	t.Helper()
	seeded := newTestStore(t, "aerial")
	_, err := seeded.ApplyBatch(context.Background(), testBatch("sess-1", rejectionEpoch, 0, 4, true, false))
	require.NoError(t, err, "seed batch")
	_, err = seeded.db.ExecContext(context.Background(), `UPDATE session_summaries SET summary_attempts = $1 WHERE session_id = 'sess-1'`, presetAttempts)
	require.NoError(t, err, "preset attempts")
	return seeded, NewStore(seeded.db, stack)
}

var rejectionEpoch = time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC)

func runRecordSummaryRejectionCase(t *testing.T, tc recordSummaryRejectionCase) {
	t.Helper()
	ctx := context.Background()
	seeded, st := seedRejectionStore(t, tc.stack, tc.presetAttempts)
	if tc.closeDB {
		_ = seeded.db.Close()
	}
	got, recErr := st.RecordSummaryRejection(ctx, "aerial", tc.session, tc.lastIndexed)
	require.Equal(t, tc.wantErr, recErr != nil, "RecordSummaryRejection()")
	if tc.closeDB {
		return
	}
	assert.Equal(t, tc.wantAttempts, got, "RecordSummaryRejection()")
	var stored int
	require.NoError(t, seeded.db.QueryRowContext(ctx, `SELECT summary_attempts FROM session_summaries WHERE session_id = 'sess-1'`).Scan(&stored), "read attempts")
	assert.Equal(t, tc.wantStored, stored, "stored attempts")
	due, dueErr := seeded.ListDueSessions(ctx, 10*time.Minute, 1, 10, rejectionEpoch.Add(time.Hour))
	require.NoError(t, dueErr, "ListDueSessions()")
	assert.Equal(t, tc.wantDue, len(due) == 1, "ListDueSessions() returned %d candidates", len(due))
}

func TestRecordSummaryRejection(t *testing.T) {
	t.Parallel()
	tests := []recordSummaryRejectionCase{
		{name: "first rejection counts one", stack: "aerial", session: "sess-1", lastIndexed: 4, wantAttempts: 1, wantStored: 1, wantDue: true},
		{name: "third rejection hides session", stack: "aerial", presetAttempts: 2, session: "sess-1", lastIndexed: 4, wantAttempts: 3, wantStored: 3},
		{name: "newer steps indexed records nothing", stack: "aerial", presetAttempts: 1, session: "sess-1", lastIndexed: 3, wantAttempts: 0, wantStored: 1, wantDue: true},
		{name: "unknown session records nothing", stack: "aerial", session: "sess-missing", lastIndexed: 4, wantAttempts: 0, wantStored: 0, wantDue: true},
		{name: "read-only store rejects write", stack: "", session: "sess-1", lastIndexed: 4, wantErr: true, wantStored: 0, wantDue: true},
		{name: "closed db fails", stack: "aerial", session: "sess-1", lastIndexed: 4, closeDB: true, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runRecordSummaryRejectionCase(t, tc)
		})
	}
}
