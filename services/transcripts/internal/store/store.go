package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pgvector/pgvector-go"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/k8sauth"
	"github.com/azylman/aerial/pkg/transcriptwire"
)

const errDomain = "transcripts.store"

// BatchDecision names the ingest path decideBatch selects for one step batch.
type BatchDecision string

const (
	// DecisionInsert handles the first batch seen for a session.
	DecisionInsert BatchDecision = "insert"
	// DecisionAppend adds new steps to an already indexed session.
	DecisionAppend BatchDecision = "append"
	// DecisionReset deletes then re-inserts after a file rewrite (same or newer epoch).
	DecisionReset BatchDecision = "reset"
	// DecisionStale acks without indexing: the batch predates the indexed epoch.
	DecisionStale BatchDecision = "stale"
	// DecisionDuplicateFinal re-publishes the indexed event for an already indexed Final batch.
	DecisionDuplicateFinal BatchDecision = "duplicate_final"
)

// BatchOutcome reports what ApplyBatch did with one step batch.
type BatchOutcome struct {
	Decision     BatchDecision
	StepsIndexed int
	Stale        bool
}

// sessionCursor is the indexed state decideBatch compares a batch against.
type sessionCursor struct {
	found        bool
	lastMtime    time.Time
	lastStep     int
	indexedFinal bool
}

// decideBatch is the pure ingest policy: one tx per batch starts from this
// decision. A batch whose FileMtime predates the indexed epoch is stale
// (gap batches ack without indexing). A Reset batch at or past the epoch
// deletes then re-inserts. An already indexed Final batch re-publishes.
func decideBatch(cur sessionCursor, batch transcriptwire.TranscriptStepBatch) BatchDecision {
	if !cur.found {
		return DecisionInsert
	}
	if batch.FileMtime.Before(cur.lastMtime) {
		return DecisionStale
	}
	if batch.Reset {
		// A redelivered Reset batch shares the indexed epoch. When the cursor
		// already covers its step range the steps are present, so treat it as
		// a duplicate re-publish instead of deleting then re-inserting: an
		// at-least-once replay after newer appends landed must not wipe them.
		// A strictly newer epoch, or a same-epoch rewrite that extends past
		// the cursor, still performs the delete-then-insert.
		// Documented limitation: a genuine rewrite landing in the same mtime
		// tick with no new steps is indistinguishable from a redelivery (the
		// wire carries no content hash) and resolves as a duplicate. The
		// build prefers this idempotent overlap over a gap that deletes
		// already-indexed steps.
		if batch.FileMtime.After(cur.lastMtime) || batch.LastStep > cur.lastStep {
			return DecisionReset
		}
		return DecisionDuplicateFinal
	}
	if batch.Final && batch.LastStep <= cur.lastStep && cur.indexedFinal {
		return DecisionDuplicateFinal
	}
	return DecisionAppend
}

// Store persists multi-agent transcript step batches into the unified index.
// When a batch specifies a valid RFC-1123 agent slug (authenticated upstream
// via NATS per-agent subject publish ACLs in Ingester), rows are written under
// that agent; otherwise writes default to s.stack. Reads take an explicit
// agent/stack filter where empty means all agents.
type Store struct {
	db    *sql.DB
	stack string
}

// NewStore binds a transcript store to a database, writing rows labelled with stack.
// An empty stack yields a read-only store.
func NewStore(database *sql.DB, stack string) *Store {
	return &Store{db: database, stack: strings.TrimSpace(stack)}
}

// Stack returns the configured stack identifier.
func (s *Store) Stack() string {
	return s.stack
}

// CheckDB validates the underlying database connection.
func (s *Store) CheckDB() error {
	return s.checkDB()
}

func (s *Store) checkDB() error {
	if s == nil || s.db == nil {
		return oops.In(errDomain).Errorf("transcripts store database is nil")
	}
	return nil
}

func (s *Store) checkWriter() error {
	if err := s.checkDB(); err != nil {
		return err
	}
	if s.stack == "" {
		return oops.In(errDomain).Errorf("transcript store stack cannot be empty for stack-scoped writes")
	}
	return nil
}

// ApplyBatch ingests one transcript step batch in a single transaction: it
// locks the session summary row, applies decideBatch, and reports the outcome.
// Stale batches commit nothing. Callers publish TranscriptsIndexedEvent after
// a non-stale outcome and must return publish errors so the batch naks.
func (s *Store) ApplyBatch(ctx context.Context, batch transcriptwire.TranscriptStepBatch) (outcome BatchOutcome, err error) {
	sessionID, agent, checkErr := s.validatedBatchSession(batch)
	if checkErr != nil {
		return BatchOutcome{}, checkErr
	}
	queryCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	tx, beginErr := s.db.BeginTx(queryCtx, nil)
	if beginErr != nil {
		return BatchOutcome{}, oops.In(errDomain).Wrapf(beginErr, "begin transcript batch tx")
	}
	committed := false
	defer func() {
		if !committed {
			err = errors.Join(err, tx.Rollback())
		}
	}()

	cur, lockErr := lockSessionCursor(queryCtx, tx, agent, sessionID)
	if lockErr != nil {
		return BatchOutcome{}, lockErr
	}

	decision := decideBatch(cur, batch)
	if decision == DecisionStale {
		return BatchOutcome{Decision: DecisionStale, Stale: true}, nil
	}
	indexed, applyErr := applyBatchDecision(queryCtx, tx, agent, sessionID, cur, batch, decision)
	if applyErr != nil {
		return BatchOutcome{}, applyErr
	}
	if commitErr := tx.Commit(); commitErr != nil {
		return BatchOutcome{}, oops.In(errDomain).Wrapf(commitErr, "commit transcript batch")
	}
	committed = true
	return BatchOutcome{Decision: decision, StepsIndexed: indexed}, nil
}

// validatedBatchSession enforces writer and stack/session scoping for a batch.
func (s *Store) validatedBatchSession(batch transcriptwire.TranscriptStepBatch) (string, string, error) {
	if checkErr := s.checkWriter(); checkErr != nil {
		return "", "", checkErr
	}
	sessionID := strings.TrimSpace(batch.SessionID)
	if sessionID == "" {
		return "", "", oops.In(errDomain).Errorf("transcript batch session id cannot be empty")
	}
	agent := batch.EffectiveAgent()
	if agent == "" {
		agent = s.stack
	}
	if !k8sauth.IsValidAgentSlug(agent) {
		return "", "", oops.In(errDomain).With("agent", agent).Errorf("invalid transcript batch agent slug %q", agent)
	}
	return sessionID, agent, nil
}

// lockSessionCursor reads the indexed cursor for a session under a row lock.
func lockSessionCursor(ctx context.Context, tx *sql.Tx, stack, sessionID string) (sessionCursor, error) {
	var cur sessionCursor
	var lastMtime sql.NullTime
	var lastStep sql.NullInt64
	var isSettled sql.NullBool
	row := tx.QueryRowContext(ctx, `SELECT last_mtime, last_indexed_step, is_settled FROM session_summaries WHERE agent = $1 AND session_id = $2 FOR UPDATE`, stack, sessionID)
	switch scanErr := row.Scan(&lastMtime, &lastStep, &isSettled); {
	case scanErr == nil:
		cur.found = true
		if lastMtime.Valid {
			cur.lastMtime = lastMtime.Time
		}
		if lastStep.Valid {
			cur.lastStep = int(lastStep.Int64)
		}
		cur.indexedFinal = isSettled.Valid && isSettled.Bool
		return cur, nil
	case errors.Is(scanErr, sql.ErrNoRows):
		return sessionCursor{}, nil
	default:
		return sessionCursor{}, oops.In(errDomain).Wrapf(scanErr, "lock session summary row")
	}
}

// applyBatchDecision writes one non-stale decision inside the caller's tx.
func applyBatchDecision(ctx context.Context, tx *sql.Tx, stack, sessionID string, cur sessionCursor, batch transcriptwire.TranscriptStepBatch, decision BatchDecision) (int, error) {
	switch decision {
	case DecisionReset:
		return applyResetBatch(ctx, tx, stack, sessionID, batch)
	case DecisionInsert:
		return applyInsertBatch(ctx, tx, stack, sessionID, batch)
	case DecisionDuplicateFinal:
		return 0, nil
	default:
		return applyAppendBatch(ctx, tx, stack, sessionID, cur, batch)
	}
}

func applyResetBatch(ctx context.Context, tx *sql.Tx, stack, sessionID string, batch transcriptwire.TranscriptStepBatch) (int, error) {
	if _, err := tx.ExecContext(ctx, `DELETE FROM transcript_steps WHERE agent = $1 AND session_id = $2`, stack, sessionID); err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "reset transcript steps")
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO session_summaries (agent, session_id, engine, thread_id, last_indexed_step, last_mtime, is_settled, updated_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, CURRENT_TIMESTAMP)
		 ON CONFLICT (agent, session_id) DO UPDATE SET engine = EXCLUDED.engine, thread_id = EXCLUDED.thread_id,
		 last_indexed_step = EXCLUDED.last_indexed_step, last_mtime = EXCLUDED.last_mtime, is_settled = EXCLUDED.is_settled,
		 summary_attempts = 0, updated_at = CURRENT_TIMESTAMP`,
		stack, sessionID, strings.TrimSpace(batch.Engine), strings.TrimSpace(batch.ThreadID),
		batch.LastStep, batch.FileMtime.UTC(), batch.Final); err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "upsert reset session summary")
	}
	return insertBatchSteps(ctx, tx, stack, sessionID, batch.Steps)
}

func applyInsertBatch(ctx context.Context, tx *sql.Tx, stack, sessionID string, batch transcriptwire.TranscriptStepBatch) (int, error) {
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO session_summaries (agent, session_id, engine, thread_id, last_indexed_step, last_mtime, is_settled, updated_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, CURRENT_TIMESTAMP)
		 ON CONFLICT (agent, session_id) DO NOTHING`,
		stack, sessionID, strings.TrimSpace(batch.Engine), strings.TrimSpace(batch.ThreadID),
		batch.LastStep, batch.FileMtime.UTC(), batch.Final); err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "insert session summary")
	}
	indexed, err := insertBatchSteps(ctx, tx, stack, sessionID, batch.Steps)
	if err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE session_summaries SET last_indexed_step = CASE WHEN last_indexed_step > $3 THEN last_indexed_step ELSE $3 END, summary_attempts = CASE WHEN $3 > last_indexed_step THEN 0 ELSE summary_attempts END, is_settled = is_settled OR $4, updated_at = CURRENT_TIMESTAMP WHERE agent = $1 AND session_id = $2`,
		stack, sessionID, batch.LastStep, batch.Final); err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "advance session summary")
	}
	return indexed, nil
}

func applyAppendBatch(ctx context.Context, tx *sql.Tx, stack, sessionID string, cur sessionCursor, batch transcriptwire.TranscriptStepBatch) (int, error) {
	indexed, err := insertBatchSteps(ctx, tx, stack, sessionID, batch.Steps)
	if err != nil {
		return 0, err
	}
	mtime := batch.FileMtime.UTC()
	if !mtime.After(cur.lastMtime) {
		mtime = cur.lastMtime
	}
	if _, err := tx.ExecContext(ctx,
		`UPDATE session_summaries SET last_indexed_step = CASE WHEN last_indexed_step > $3 THEN last_indexed_step ELSE $3 END, summary_attempts = CASE WHEN $3 > last_indexed_step THEN 0 ELSE summary_attempts END, last_mtime = $4, is_settled = is_settled OR $5, engine = CASE WHEN $6 <> '' THEN $6 ELSE engine END, thread_id = CASE WHEN $7 <> '' THEN $7 ELSE thread_id END, updated_at = CURRENT_TIMESTAMP WHERE agent = $1 AND session_id = $2`,
		stack, sessionID, batch.LastStep, mtime, batch.Final, strings.TrimSpace(batch.Engine), strings.TrimSpace(batch.ThreadID)); err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "advance session summary")
	}
	return indexed, nil
}

func parseStepCreatedAt(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Now().UTC()
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UTC()
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC()
	}
	return time.Now().UTC()
}

// insertBatchSteps writes batch steps idempotently: replays of a concurrent
// duplicate first batch collide on the primary key and are ignored, so at-least-once
// redelivery never double counts.
func insertBatchSteps(ctx context.Context, tx *sql.Tx, stack, sessionID string, steps []transcriptwire.TranscriptStep) (int, error) {
	if len(steps) == 0 {
		return 0, nil
	}
	indexed := 0
	for _, st := range steps {
		createdAt := parseStepCreatedAt(st.CreatedAt)
		res, err := tx.ExecContext(ctx,
			`INSERT INTO transcript_steps (agent, session_id, step_index, step_type, tool_name, tool_kind, content, created_at)
			 VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
			 ON CONFLICT (agent, session_id, step_index) DO NOTHING`,
			stack, sessionID, st.StepIndex, strings.TrimSpace(st.Type), strings.TrimSpace(st.ToolName),
			"", transcriptwire.SanitizeText(st.Content), createdAt)
		if err != nil {
			return indexed, oops.In(errDomain).Wrapf(err, "insert transcript step %d", st.StepIndex)
		}
		affected, rowsErr := res.RowsAffected()
		if rowsErr != nil {
			return indexed, oops.In(errDomain).Wrapf(rowsErr, "count inserted transcript step %d", st.StepIndex)
		}
		if affected > 0 {
			indexed++
		}
	}
	return indexed, nil
}

// summaryLockKey scopes the per-thread summarizer advisory lock.
func summaryLockKey(threadID string) string {
	return "transcripts-summary:" + strings.TrimSpace(threadID)
}

// AcquireThreadSummaryLock takes a session-level PostgreSQL advisory lock for
// one thread's idle summarization and returns an idempotent release closure.
// The release unlocks on a detached context with a short timeout so shutdown
// cancellation cannot strand the lock; when the unlock itself fails the
// connection is destroyed instead of returning a lock-holding session to the pool.
func (s *Store) AcquireThreadSummaryLock(ctx context.Context, threadID string) (func(), error) {
	if err := s.checkDB(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(threadID) == "" {
		return nil, oops.In(errDomain).Errorf("thread id cannot be empty for summary lock")
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "acquire summary lock conn")
	}
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock(hashtext($1))`, summaryLockKey(threadID)); err != nil {
		httpkit.CloseWarn(conn, "summary lock conn after failed lock")
		return nil, oops.In(errDomain).Wrapf(err, "acquire summary lock")
	}
	unlockQuery := `SELECT pg_advisory_unlock(hashtext($1))`
	lockKey := summaryLockKey(threadID)
	var once sync.Once
	return func() {
		once.Do(func() {
			// Release usually runs after the caller ctx is done; the unlock
			// gets its own detached timeout so it is never skipped.
			unlockCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			if _, unlockErr := conn.ExecContext(unlockCtx, unlockQuery, lockKey); unlockErr != nil {
				destroyConn(conn)
				return
			}
			httpkit.CloseWarn(conn, "summary lock conn")
		})
	}, nil
}

// extractPgxConn inspects a database/sql driver connection and returns the
// underlying *pgx.Conn if present, either directly or by unwrapping *stdlib.Conn.
func extractPgxConn(dc any) *pgx.Conn {
	if pc, ok := dc.(*pgx.Conn); ok {
		return pc
	}
	if uc, ok := dc.(interface{ Conn() *pgx.Conn }); ok {
		return uc.Conn()
	}
	return nil
}

// destroyConn permanently destroys a pooled connection (for example one whose
// advisory unlock failed and may still hold the lock) instead of returning it
// for reuse. It hijacks the underlying pgx connection when available so the
// pool cannot hand the tainted session to another borrower.
func destroyConn(conn *sql.Conn) {
	if rawErr := conn.Raw(func(dc any) error {
		if pc := extractPgxConn(dc); pc != nil {
			if closeErr := pc.Close(context.Background()); closeErr != nil {
				log.Printf("[Transcripts] warning: failed to destroy summary lock conn: %v", closeErr)
			}
		}
		return driver.ErrBadConn
	}); rawErr != nil && !errors.Is(rawErr, driver.ErrBadConn) {
		log.Printf("[Transcripts] warning: failed to access summary lock conn for destroy: %v", rawErr)
	}
	httpkit.CloseWarn(conn, "summary lock conn after failed unlock")
}

// MaxSummaryAttempts caps rejected LLM answers per unchanged session: after
// this many, the session is skipped until new steps are indexed.
const MaxSummaryAttempts = 3

// SummaryCandidate is one session whose indexed steps outran its summary watermark.
// Attempts counts LLM answers already rejected for the current indexed steps.
type SummaryCandidate struct {
	Agent       string
	SessionID   string
	ThreadID    string
	Summary     string
	LastIndexed int
	Watermark   int
	Attempts    int
}

// ListDueSessions lists sessions whose indexed steps outran the summary watermark,
// oldest first, bounded by the configured batch limit.
func (s *Store) ListDueSessions(ctx context.Context, idleThreshold time.Duration, minStepDelta, batchLimit int, now time.Time) ([]SummaryCandidate, error) {
	if err := s.checkWriter(); err != nil {
		return nil, err
	}
	queryCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if now.IsZero() {
		now = time.Now()
	}
	cutoff := now.UTC().Add(-idleThreshold)
	scanLimit := batchLimit * 4
	rows, err := s.db.QueryContext(queryCtx,
		`SELECT agent, session_id, thread_id, summary, last_indexed_step, summary_step_watermark, summary_attempts, last_mtime, is_settled FROM session_summaries
		 WHERE summary_step_watermark < last_indexed_step
		   AND summary_attempts < $3
		   AND (summary = '' OR (summary_step_watermark > 0 AND last_indexed_step - summary_step_watermark >= $1))
		 ORDER BY updated_at ASC LIMIT $2`, minStepDelta, scanLimit, MaxSummaryAttempts)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "select summary candidates")
	}
	defer rows.Close()
	var out []SummaryCandidate
	for rows.Next() {
		var cand SummaryCandidate
		var lastMtime sql.NullTime
		var isSettled sql.NullBool
		if err := rows.Scan(&cand.Agent, &cand.SessionID, &cand.ThreadID, &cand.Summary, &cand.LastIndexed, &cand.Watermark, &cand.Attempts, &lastMtime, &isSettled); err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "scan summary candidate")
		}
		cand.Agent = strings.TrimSpace(cand.Agent)
		cand.SessionID = strings.TrimSpace(cand.SessionID)
		cand.ThreadID = strings.TrimSpace(cand.ThreadID)
		cand.Summary = strings.TrimSpace(cand.Summary)
		if cand.SessionID == "" {
			continue
		}
		settled := isSettled.Valid && isSettled.Bool
		if !settled && lastMtime.Valid && !lastMtime.Time.IsZero() && lastMtime.Time.After(cutoff) {
			continue
		}
		out = append(out, cand)
		if len(out) >= batchLimit {
			break
		}
	}
	return out, rows.Err()
}

// SummaryEmbeddingDims is the fixed vector dimension of session_summaries.embedding.
const SummaryEmbeddingDims = 384

// SaveSummary persists the refreshed summary and its embedding, advancing only
// the summary watermark. A nil, empty, or wrong-dimension embedding writes NULL
// so a mismatched model dimension never discards a valid summary. It never
// touches is_settled or last_indexed_step: a failed LLM or embedding call
// returns before this runs, so failures cannot settle.
func (s *Store) SaveSummary(ctx context.Context, agent, sessionID, summary string, embedding []float32, lastIndexed int) error {
	if err := s.checkWriter(); err != nil {
		return err
	}
	queryCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var emb any
	if len(embedding) == SummaryEmbeddingDims {
		emb = pgvector.NewVector(embedding)
	}
	if _, err := s.db.ExecContext(queryCtx,
		`UPDATE session_summaries SET summary = $1, embedding = $2, summary_step_watermark = $3, summary_attempts = 0, updated_at = CURRENT_TIMESTAMP
		 WHERE agent = $4 AND session_id = $5`,
		summary, emb, lastIndexed, agent, sessionID); err != nil {
		return oops.In(errDomain).Wrapf(err, "store session summary")
	}
	return nil
}

// RecordSummaryRejection counts one rejected LLM answer for the session's
// current indexed steps and returns the new attempt count. When new steps were
// indexed since lastIndexed (which resets the count), nothing is recorded and
// 0 is returned.
func (s *Store) RecordSummaryRejection(ctx context.Context, agent, sessionID string, lastIndexed int) (int, error) {
	if err := s.checkWriter(); err != nil {
		return 0, err
	}
	queryCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var attempts int
	err := s.db.QueryRowContext(queryCtx,
		`UPDATE session_summaries SET summary_attempts = summary_attempts + 1, updated_at = CURRENT_TIMESTAMP
		 WHERE agent = $1 AND session_id = $2 AND last_indexed_step = $3
		 RETURNING summary_attempts`,
		agent, sessionID, lastIndexed).Scan(&attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "record summary rejection")
	}
	return attempts, nil
}
