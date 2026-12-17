package cards

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/agent"
	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/strutil"
)

const defaultAgent = "aerial"

var (
	// ErrCardNotFound is returned when a card_key does not exist in discord_cards.
	ErrCardNotFound = errors.New("cards: card not found")
	// ErrStepNotFound is returned when a (card_key, step_key) row does not exist in discord_card_steps.
	ErrStepNotFound = errors.New("cards: step not found")
)

// CardRecord represents one row in discord_cards.
type CardRecord struct {
	CardKey            string
	Agent              string
	ChannelID          string
	MessageID          string
	Header             string
	Banner             string
	AccentColor        int
	SinkRequestedSeq   int64
	SinkAppliedSeq     int64
	RenderRequestedSeq int64
	RenderAppliedSeq   int64
	OwnerSource        string
	StartedAt          *time.Time
	CompletedAt        *time.Time
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// StepRecord represents one row in discord_card_steps.
type StepRecord struct {
	CardKey     string
	StepKey     string
	Position    int
	Stage       string
	Badge       string
	Tag         string
	Label       string
	ProseLine   string
	ToolLine    string
	LinkLabel   string
	LinkURL     string
	StartedAt   *time.Time
	CompletedAt *time.Time
	UpdatedAt   time.Time
}

// CardWithSteps bundles a card record with its ordered normalized steps.
type CardWithSteps struct {
	Card  CardRecord
	Steps []StepRecord
}

// Store defines the persistence contract for normalized Discord cards.
type Store interface {
	UpsertCard(ctx context.Context, cardKey string, req cardwire.UpsertCardRequest) (CardRecord, error)
	PatchStep(ctx context.Context, cardKey, stepKey string, req cardwire.PatchCardStepRequest) (CardRecord, error)
	RequestSink(ctx context.Context, cardKey string) (CardRecord, error)
	RequestSinkIfSeq(ctx context.Context, cardKey string, expectedSeq int64) (CardRecord, bool, error)
	GetCardWithSteps(ctx context.Context, cardKey string) (*CardWithSteps, error)
	RecordDelivery(ctx context.Context, cardKey, messageID string, appliedSinkSeq, appliedRenderSeq int64) error
	RecordRenderApplied(ctx context.Context, cardKey string, appliedRenderSeq int64) error
	ListPendingRenderCards(ctx context.Context, agentName string, limit int) ([]CardRecord, error)
	ClearMessageID(ctx context.Context, cardKey, expectedMessageID string) (CardRecord, bool, error)
}

// SQLStore implements Store backed by PostgreSQL.
type SQLStore struct {
	db *sql.DB
}

// NewSQLStore constructs a PostgreSQL-backed card Store.
func NewSQLStore(db *sql.DB) *SQLStore {
	return &SQLStore{db: db}
}

const cardColumns = `card_key, agent, channel_id, message_id, header, banner, accent_color,
	sink_requested_seq, sink_applied_seq, render_requested_seq, render_applied_seq, owner_source, started_at, completed_at, created_at, updated_at`

func scanCardRow(scanner interface{ Scan(dest ...any) error }) (CardRecord, error) {
	var rec CardRecord
	var startedAt, completedAt sql.NullTime
	err := scanner.Scan(
		&rec.CardKey,
		&rec.Agent,
		&rec.ChannelID,
		&rec.MessageID,
		&rec.Header,
		&rec.Banner,
		&rec.AccentColor,
		&rec.SinkRequestedSeq,
		&rec.SinkAppliedSeq,
		&rec.RenderRequestedSeq,
		&rec.RenderAppliedSeq,
		&rec.OwnerSource,
		&startedAt,
		&completedAt,
		&rec.CreatedAt,
		&rec.UpdatedAt,
	)
	if err != nil {
		return CardRecord{}, err
	}
	if startedAt.Valid {
		t := startedAt.Time
		rec.StartedAt = &t
	}
	if completedAt.Valid {
		t := completedAt.Time
		rec.CompletedAt = &t
	}
	return rec, nil
}

type queryExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func normalizedStageOrPending(raw string) string {
	stage := strings.ToLower(strings.TrimSpace(raw))
	if stage == "" {
		return cardwire.CardStagePending
	}
	return stage
}

func upsertStepRow(ctx context.Context, qe queryExecer, cardKey string, step cardwire.UpsertCardStep) error {
	stage := normalizedStageOrPending(step.Stage)
	proseLine := step.ProseLine
	toolLine := step.ToolLine
	if stage == cardwire.CardStageDone || step.ClearLines {
		proseLine = ""
		toolLine = ""
	} else if stage == cardwire.CardStageFailed {
		toolLine = ""
	}
	_, err := qe.ExecContext(ctx, `
		INSERT INTO discord_card_steps (
			card_key, step_key, position, stage, badge, tag, label,
			prose_line, tool_line, link_label, link_url, started_at, completed_at, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, CURRENT_TIMESTAMP)
		ON CONFLICT (card_key, step_key) DO UPDATE SET
			position = EXCLUDED.position,
			stage = EXCLUDED.stage,
			badge = EXCLUDED.badge,
			tag = EXCLUDED.tag,
			label = EXCLUDED.label,
			prose_line = CASE
				WHEN EXCLUDED.stage = 'done' OR $14 THEN ''
				WHEN EXCLUDED.stage = 'in_progress' AND EXCLUDED.prose_line = '' THEN discord_card_steps.prose_line
				ELSE EXCLUDED.prose_line
			END,
			tool_line = CASE
				WHEN EXCLUDED.stage IN ('done', 'failed') OR $14 THEN ''
				WHEN EXCLUDED.stage = 'in_progress' AND EXCLUDED.tool_line = '' THEN discord_card_steps.tool_line
				ELSE EXCLUDED.tool_line
			END,
			link_label = EXCLUDED.link_label,
			link_url = EXCLUDED.link_url,
			started_at = COALESCE(EXCLUDED.started_at, discord_card_steps.started_at),
			completed_at = COALESCE(EXCLUDED.completed_at, discord_card_steps.completed_at),
			updated_at = CURRENT_TIMESTAMP`,
		cardKey,
		strings.TrimSpace(step.StepKey),
		step.Position,
		stage,
		step.Badge,
		step.Tag,
		step.Label,
		proseLine,
		toolLine,
		step.LinkLabel,
		step.LinkURL,
		nullableTime(step.StartedAt),
		nullableTime(step.CompletedAt),
		step.ClearLines,
	)
	return err
}

func (s *SQLStore) withTx(ctx context.Context, fn func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "cards: begin tx")
	}
	if err := fn(tx); err != nil {
		if rbErr := tx.Rollback(); rbErr != nil && !errors.Is(rbErr, sql.ErrTxDone) {
			return errors.Join(err, rbErr)
		}
		return err
	}
	return tx.Commit()
}

func nullableTime(t *time.Time) sql.NullTime {
	if t == nil || t.IsZero() {
		return sql.NullTime{}
	}
	return sql.NullTime{Time: t.UTC(), Valid: true}
}

func reconcileCardSteps(ctx context.Context, qe queryExecer, cardKey string, req cardwire.UpsertCardRequest) error {
	if req.ReplaceSteps {
		if _, err := qe.ExecContext(ctx, `DELETE FROM discord_card_steps WHERE card_key = $1`, cardKey); err != nil {
			return oops.In(errDomain).With("card_key", cardKey).Wrapf(err, "cards: clear steps for %s", cardKey)
		}
		return nil
	}
	if !req.PruneMissingSteps {
		return nil
	}
	if len(req.Steps) == 0 {
		if _, err := qe.ExecContext(ctx, `DELETE FROM discord_card_steps WHERE card_key = $1`, cardKey); err != nil {
			return oops.In(errDomain).With("card_key", cardKey).Wrapf(err, "cards: prune all steps for %s", cardKey)
		}
		return nil
	}
	keepKeys := make([]string, 0, len(req.Steps))
	for _, step := range req.Steps {
		keepKeys = append(keepKeys, strings.TrimSpace(step.StepKey))
	}
	if _, err := qe.ExecContext(ctx, `DELETE FROM discord_card_steps WHERE card_key = $1 AND NOT (step_key = ANY($2))`, cardKey, keepKeys); err != nil {
		return oops.In(errDomain).With("card_key", cardKey).Wrapf(err, "cards: prune missing steps for %s", cardKey)
	}
	return nil
}

func normalizeCardSource(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

func isStaleChecklistWrite(ownerSource, incomingSource string) bool {
	return normalizeCardSource(ownerSource) == cardwire.CardSourceVanadisRestate &&
		normalizeCardSource(incomingSource) == cardwire.CardSourceChecklist
}

// UpsertCard inserts or updates a discord_cards row and optionally replaces or upserts steps.
func (s *SQLStore) UpsertCard(ctx context.Context, cardKey string, req cardwire.UpsertCardRequest) (CardRecord, error) {
	cardKey = strings.TrimSpace(cardKey)
	if cardKey == "" {
		return CardRecord{}, oops.In(errDomain).New("cards: card_key is required")
	}
	if err := req.Validate(); err != nil {
		return CardRecord{}, err
	}

	agentName := strutil.FirstNonEmpty(agent.Normalize(req.Agent), defaultAgent)
	incomingSource := normalizeCardSource(req.Source)
	var rec CardRecord
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var txErr error
		rec, txErr = scanCardRow(tx.QueryRowContext(ctx, `
		INSERT INTO discord_cards (
			card_key, agent, channel_id, message_id, header, banner,
			accent_color, render_requested_seq, started_at, completed_at, owner_source, updated_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, 1, $8, $9, $10, CURRENT_TIMESTAMP)
		ON CONFLICT (card_key) DO UPDATE SET
			agent = EXCLUDED.agent,
			channel_id = EXCLUDED.channel_id,
			message_id = CASE
				WHEN discord_cards.message_id = '' AND EXCLUDED.message_id <> '' THEN EXCLUDED.message_id
				ELSE discord_cards.message_id
			END,
			header = EXCLUDED.header,
			banner = EXCLUDED.banner,
			accent_color = EXCLUDED.accent_color,
			render_requested_seq = discord_cards.render_requested_seq + 1,
			started_at = COALESCE(EXCLUDED.started_at, discord_cards.started_at),
			completed_at = EXCLUDED.completed_at,
			owner_source = CASE
				WHEN EXCLUDED.owner_source <> '' THEN EXCLUDED.owner_source
				ELSE discord_cards.owner_source
			END,
			updated_at = CURRENT_TIMESTAMP
		WHERE NOT (discord_cards.owner_source = $11 AND EXCLUDED.owner_source = $12)
		RETURNING `+cardColumns,
			cardKey,
			agentName,
			strings.TrimSpace(req.ChannelID),
			strings.TrimSpace(req.LegacyMessageID),
			req.Header,
			req.Banner,
			req.AccentColor,
			nullableTime(req.StartedAt),
			nullableTime(req.CompletedAt),
			incomingSource,
			cardwire.CardSourceVanadisRestate,
			cardwire.CardSourceChecklist,
		))
		if errors.Is(txErr, sql.ErrNoRows) {
			rec, txErr = scanCardRow(tx.QueryRowContext(ctx, `SELECT `+cardColumns+` FROM discord_cards WHERE card_key = $1`, cardKey))
			if txErr != nil {
				return oops.In(errDomain).With("card_key", cardKey).Wrapf(txErr, "cards: lookup card %s after ownership guard", cardKey)
			}
			return nil
		}
		if txErr != nil {
			return oops.In(errDomain).With("card_key", cardKey).Wrapf(txErr, "cards: upsert card %s", cardKey)
		}
		if txErr = reconcileCardSteps(ctx, tx, cardKey, req); txErr != nil {
			return txErr
		}
		for _, step := range req.Steps {
			if txErr = upsertStepRow(ctx, tx, cardKey, step); txErr != nil {
				return oops.In(errDomain).With("card_key", cardKey).Wrapf(txErr, "cards: upsert step %s/%s", cardKey, step.StepKey)
			}
		}
		return nil
	})
	return rec, err
}

func buildStepPatch(cardKey, stepKey string, req cardwire.PatchCardStepRequest) (string, []any) {
	setClauses := make([]string, 0, 12)
	args := []any{cardKey, stepKey}
	addSet := func(col string, val any) {
		args = append(args, val)
		setClauses = append(setClauses, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	if req.Position != nil {
		addSet("position", *req.Position)
	}
	if req.Stage != nil {
		addSet("stage", normalizedStageOrPending(*req.Stage))
	}
	for _, field := range []struct {
		col           string
		val           *string
		guardTerminal bool
	}{
		{"badge", req.Badge, false},
		{"tag", req.Tag, false},
		{"label", req.Label, false},
		{"prose_line", req.ProseLine, true},
		{"tool_line", req.ToolLine, true},
		{"link_label", req.LinkLabel, false},
		{"link_url", req.LinkURL, false},
	} {
		if field.val != nil {
			if field.guardTerminal {
				args = append(args, *field.val)
				setClauses = append(setClauses, fmt.Sprintf("%s = CASE WHEN stage IN ('done', 'failed') THEN %s ELSE $%d END", field.col, field.col, len(args)))
			} else {
				addSet(field.col, *field.val)
			}
		}
	}
	if req.StartedAt != nil {
		addSet("started_at", nullableTime(req.StartedAt))
	}
	if req.CompletedAt != nil {
		addSet("completed_at", nullableTime(req.CompletedAt))
	}
	setClauses = append(setClauses, "updated_at = CURRENT_TIMESTAMP")
	query := fmt.Sprintf(`UPDATE discord_card_steps SET %s WHERE card_key = $1 AND step_key = $2`, strings.Join(setClauses, ", "))
	return query, args
}

// PatchStep partially updates only non-nil pointer fields on a single step row.
func (s *SQLStore) PatchStep(ctx context.Context, cardKey, stepKey string, req cardwire.PatchCardStepRequest) (CardRecord, error) {
	cardKey = strings.TrimSpace(cardKey)
	stepKey = strings.TrimSpace(stepKey)
	if cardKey == "" || stepKey == "" {
		return CardRecord{}, oops.In(errDomain).New("cards: card_key and step_key are required")
	}
	if err := req.Validate(); err != nil {
		return CardRecord{}, err
	}
	query, args := buildStepPatch(cardKey, stepKey, req)
	var rec CardRecord
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var txErr error
		rec, txErr = scanCardRow(tx.QueryRowContext(ctx, `SELECT `+cardColumns+` FROM discord_cards WHERE card_key = $1 FOR NO KEY UPDATE`, cardKey))
		if errors.Is(txErr, sql.ErrNoRows) {
			return ErrCardNotFound
		}
		if txErr != nil {
			return oops.In(errDomain).With("card_key", cardKey).Wrapf(txErr, "cards: lookup card %s", cardKey)
		}
		if isStaleChecklistWrite(rec.OwnerSource, req.Source) {
			return nil
		}
		res, txErr := tx.ExecContext(ctx, query, args...)
		if txErr != nil {
			return oops.In(errDomain).With("card_key", cardKey).Wrapf(txErr, "cards: patch step %s/%s", cardKey, stepKey)
		}
		rows, txErr := res.RowsAffected()
		if txErr != nil {
			return oops.In(errDomain).With("card_key", cardKey).Wrapf(txErr, "cards: patch step rows affected %s/%s", cardKey, stepKey)
		}
		if rows == 0 {
			return ErrStepNotFound
		}
		rec, txErr = scanCardRow(tx.QueryRowContext(ctx, `
			UPDATE discord_cards
			SET render_requested_seq = render_requested_seq + 1,
				updated_at = CURRENT_TIMESTAMP
			WHERE card_key = $1
			RETURNING `+cardColumns, cardKey))
		if txErr != nil {
			return oops.In(errDomain).With("card_key", cardKey).Wrapf(txErr, "cards: bump render seq %s", cardKey)
		}
		return nil
	})
	return rec, err
}

func (s *SQLStore) requestSink(ctx context.Context, cardKey string, expectedSeq *int64) (CardRecord, error) {
	cardKey = strings.TrimSpace(cardKey)
	if cardKey == "" {
		return CardRecord{}, oops.In(errDomain).New("cards: card_key is required")
	}
	query := `
		UPDATE discord_cards
		SET sink_requested_seq = sink_requested_seq + 1,
			render_requested_seq = render_requested_seq + 1,
			updated_at = CURRENT_TIMESTAMP
		WHERE card_key = $1`
	args := []any{cardKey}
	if expectedSeq != nil {
		query += ` AND sink_requested_seq = $2`
		args = append(args, *expectedSeq)
	}
	query += ` RETURNING ` + cardColumns
	return scanCardRow(s.db.QueryRowContext(ctx, query, args...))
}

// RequestSink atomically increments sink_requested_seq for cardKey.
func (s *SQLStore) RequestSink(ctx context.Context, cardKey string) (CardRecord, error) {
	rec, err := s.requestSink(ctx, cardKey, nil)
	if errors.Is(err, sql.ErrNoRows) {
		return CardRecord{}, ErrCardNotFound
	}
	if err != nil {
		return CardRecord{}, oops.In(errDomain).With("card_key", cardKey).Wrapf(err, "cards: request sink %s", cardKey)
	}
	return rec, nil
}

// RequestSinkIfSeq atomically increments sink_requested_seq for cardKey only when
// sink_requested_seq still equals expectedSeq.
func (s *SQLStore) RequestSinkIfSeq(ctx context.Context, cardKey string, expectedSeq int64) (CardRecord, bool, error) {
	rec, err := s.requestSink(ctx, cardKey, &expectedSeq)
	if errors.Is(err, sql.ErrNoRows) {
		return CardRecord{}, false, nil
	}
	if err != nil {
		return CardRecord{}, false, oops.In(errDomain).With("card_key", cardKey).Wrapf(err, "cards: request sink if seq %s", cardKey)
	}
	return rec, true, nil
}

// GetCardWithSteps loads a card and all its steps ordered by (position ASC, step_key ASC).
func (s *SQLStore) GetCardWithSteps(ctx context.Context, cardKey string) (*CardWithSteps, error) {
	cardKey = strings.TrimSpace(cardKey)
	if cardKey == "" {
		return nil, ErrCardNotFound
	}

	rec, err := scanCardRow(s.db.QueryRowContext(ctx, `SELECT `+cardColumns+` FROM discord_cards WHERE card_key = $1`, cardKey))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrCardNotFound
	}
	if err != nil {
		return nil, oops.In(errDomain).With("card_key", cardKey).Wrapf(err, "cards: get card %s", cardKey)
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT card_key, step_key, position, stage, badge, tag, label,
			prose_line, tool_line, link_label, link_url, started_at, completed_at, updated_at
		FROM discord_card_steps
		WHERE card_key = $1
		ORDER BY position ASC, step_key ASC`,
		cardKey,
	)
	if err != nil {
		return nil, oops.In(errDomain).With("card_key", cardKey).Wrapf(err, "cards: list steps %s", cardKey)
	}
	defer rows.Close()

	var steps []StepRecord
	for rows.Next() {
		var st StepRecord
		var startedAt, completedAt sql.NullTime
		if err := rows.Scan(
			&st.CardKey,
			&st.StepKey,
			&st.Position,
			&st.Stage,
			&st.Badge,
			&st.Tag,
			&st.Label,
			&st.ProseLine,
			&st.ToolLine,
			&st.LinkLabel,
			&st.LinkURL,
			&startedAt,
			&completedAt,
			&st.UpdatedAt,
		); err != nil {
			return nil, oops.In(errDomain).With("card_key", cardKey).Wrapf(err, "cards: scan step %s", cardKey)
		}
		if startedAt.Valid {
			t := startedAt.Time
			st.StartedAt = &t
		}
		if completedAt.Valid {
			t := completedAt.Time
			st.CompletedAt = &t
		}
		steps = append(steps, st)
	}
	if err := rows.Err(); err != nil {
		return nil, oops.In(errDomain).With("card_key", cardKey).Wrapf(err, "cards: iterate steps %s", cardKey)
	}

	return &CardWithSteps{Card: rec, Steps: steps}, nil
}

// RecordDelivery persists the delivered Discord message_id and advances sink_applied_seq and render_applied_seq.
func (s *SQLStore) RecordDelivery(ctx context.Context, cardKey, messageID string, appliedSinkSeq, appliedRenderSeq int64) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE discord_cards
		SET message_id = $2,
			sink_applied_seq = GREATEST(sink_applied_seq, $3),
			render_applied_seq = GREATEST(render_applied_seq, $4),
			updated_at = CURRENT_TIMESTAMP
		WHERE card_key = $1`,
		strings.TrimSpace(cardKey),
		strings.TrimSpace(messageID),
		appliedSinkSeq,
		appliedRenderSeq,
	)
	if err != nil {
		return oops.In(errDomain).With("card_key", cardKey).Wrapf(err, "cards: record delivery %s", cardKey)
	}
	return nil
}

// RecordRenderApplied advances render_applied_seq monotonically to appliedRenderSeq.
func (s *SQLStore) RecordRenderApplied(ctx context.Context, cardKey string, appliedRenderSeq int64) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE discord_cards
		SET render_applied_seq = GREATEST(render_applied_seq, $2)
		WHERE card_key = $1`,
		strings.TrimSpace(cardKey),
		appliedRenderSeq,
	)
	if err != nil {
		return oops.In(errDomain).With("card_key", cardKey).Wrapf(err, "cards: record render applied %s", cardKey)
	}
	return nil
}

// ListPendingRenderCards returns cards for agentName whose render_requested_seq exceeds render_applied_seq.
func (s *SQLStore) ListPendingRenderCards(ctx context.Context, agentName string, limit int) ([]CardRecord, error) {
	if limit <= 0 {
		limit = reconcileBatchLimit
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+cardColumns+`
		FROM discord_cards
		WHERE agent = $1 AND render_requested_seq > render_applied_seq
		ORDER BY updated_at ASC
		LIMIT $2`,
		normalizeAgent(agentName),
		limit,
	)
	if err != nil {
		return nil, oops.In(errDomain).With("agent", agentName).Wrapf(err, "cards: list pending render cards")
	}
	defer rows.Close()

	var cards []CardRecord
	for rows.Next() {
		rec, scanErr := scanCardRow(rows)
		if scanErr != nil {
			return nil, oops.In(errDomain).With("agent", agentName).Wrapf(scanErr, "cards: scan pending render card")
		}
		cards = append(cards, rec)
	}
	if err := rows.Err(); err != nil {
		return nil, oops.In(errDomain).With("agent", agentName).Wrapf(err, "cards: iterate pending render cards")
	}
	return cards, nil
}

// ClearMessageID clears a stale Discord message_id (e.g. after Discord 404 Unknown Message)
// and advances sink_requested_seq only when message_id still matches expectedMessageID, so
// the replacement send uses a fresh deterministic nonce shared across retries and pods.
func (s *SQLStore) ClearMessageID(ctx context.Context, cardKey, expectedMessageID string) (CardRecord, bool, error) {
	rec, err := scanCardRow(s.db.QueryRowContext(ctx, `
		UPDATE discord_cards
		SET message_id = '',
			sink_requested_seq = sink_requested_seq + 1,
			render_requested_seq = render_requested_seq + 1,
			updated_at = CURRENT_TIMESTAMP
		WHERE card_key = $1 AND message_id = $2
		RETURNING `+cardColumns,
		strings.TrimSpace(cardKey),
		strings.TrimSpace(expectedMessageID),
	))
	if errors.Is(err, sql.ErrNoRows) {
		return CardRecord{}, false, nil
	}
	if err != nil {
		return CardRecord{}, false, oops.In(errDomain).With("card_key", cardKey).Wrapf(err, "cards: clear message_id %s", cardKey)
	}
	return rec, true, nil
}
