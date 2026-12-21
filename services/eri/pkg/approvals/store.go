package approvals

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/eri/pkg/delivery"
)

const (
	queryTimeout = 5 * time.Second
	defaultLimit = 50
	maxLimit     = 200
)

// ErrNotFound is returned when an approval ID does not exist in Postgres.
var ErrNotFound = errors.New("approvals: not found")

// ListFilter filters rows returned by Store.List.
type ListFilter struct {
	Agent     string
	Status    string
	ChannelID string
	Limit     int
}

// Store defines the Postgres read-model and audit-log persistence contract for approvals.
type Store interface {
	UpsertStaged(ctx context.Context, a Approval) (Approval, error)
	RecordMessageID(ctx context.Context, id, messageID string, generation int) (bool, error)
	MarkScheduled(ctx context.Context, id, optionID, optionLabel, decidedBy string, decidedAt, scheduledFor time.Time, generation int) (bool, error)
	MarkExecuting(ctx context.Context, id, optionID, optionLabel, decidedBy string, decidedAt time.Time, generation int) (bool, error)
	RecordOutcome(ctx context.Context, id, status, optionID, optionLabel, decidedBy string, decidedAt time.Time, results []ActionResult, errMsg string, generation int) (bool, error)
	MarkCancelled(ctx context.Context, id, decidedBy, reason string, decidedAt time.Time, generation int) (bool, error)
	MarkExpired(ctx context.Context, id string, expiredAt time.Time, generation int) (bool, error)
	Get(ctx context.Context, id string) (Approval, error)
	List(ctx context.Context, filter ListFilter) ([]Approval, error)
}

// SQLStore implements Store backed by PostgreSQL.
type SQLStore struct {
	db *sql.DB
}

// NewSQLStore constructs a PostgreSQL-backed approval Store.
func NewSQLStore(db *sql.DB) *SQLStore {
	return &SQLStore{db: db}
}

const approvalColumns = `id, agent, channel_id, message_id, title, summary, options_json,
	output_mode, status, generation, ttl_seconds, expires_at, chosen_option_id, chosen_label,
	decided_by, decided_at, scheduled_for, results_json, error_message, turn_id, created_at, updated_at`

func withQueryTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= queryTimeout {
		return ctx, func() {}
	}
	return context.WithTimeout(ctx, queryTimeout)
}

func scanApprovalRow(scanner interface{ Scan(dest ...any) error }) (Approval, error) {
	var (
		a            Approval
		optionsRaw   []byte
		resultsRaw   []byte
		expiresAt    sql.NullTime
		decidedAt    sql.NullTime
		scheduledFor sql.NullTime
	)
	err := scanner.Scan(
		&a.ID,
		&a.Agent,
		&a.ChannelID,
		&a.MessageID,
		&a.Title,
		&a.Summary,
		&optionsRaw,
		&a.OutputMode,
		&a.Status,
		&a.Generation,
		&a.TTLSeconds,
		&expiresAt,
		&a.ChosenOptionID,
		&a.ChosenLabel,
		&a.DecidedBy,
		&decidedAt,
		&scheduledFor,
		&resultsRaw,
		&a.ErrorMessage,
		&a.TurnID,
		&a.CreatedAt,
		&a.UpdatedAt,
	)
	if err != nil {
		return Approval{}, err
	}
	if expiresAt.Valid {
		t := expiresAt.Time
		a.ExpiresAt = &t
	}
	if decidedAt.Valid {
		t := decidedAt.Time
		a.DecidedAt = &t
	}
	if scheduledFor.Valid {
		t := scheduledFor.Time
		a.ScheduledFor = &t
	}
	if len(optionsRaw) > 0 {
		if err := json.Unmarshal(optionsRaw, &a.Options); err != nil {
			return Approval{}, oops.In(errDomain).With("approval_id", a.ID).Wrapf(err, "unmarshal options_json")
		}
	}
	if len(resultsRaw) > 0 {
		if err := json.Unmarshal(resultsRaw, &a.Results); err != nil {
			return Approval{}, oops.In(errDomain).With("approval_id", a.ID).Wrapf(err, "unmarshal results_json")
		}
	}
	return a, nil
}

func redactResults(results []ActionResult) []ActionResult {
	if len(results) == 0 {
		return nil
	}
	out := make([]ActionResult, len(results))
	for i, r := range results {
		r.Output = delivery.RedactOutbound(r.Output)
		r.Error = delivery.RedactOutbound(r.Error)
		out[i] = r
	}
	return out
}

// UpsertStaged inserts a newly staged approval with INSERT ... ON CONFLICT DO NOTHING
// and returns the persisted row.
func (s *SQLStore) UpsertStaged(ctx context.Context, a Approval) (Approval, error) {
	qctx, cancel := withQueryTimeout(ctx)
	defer cancel()

	agentName := NormalizeAgent(a.Agent)
	status := a.Status
	if status == "" {
		status = StatusPending
	}
	gen := a.Generation
	if gen <= 0 {
		gen = 1
	}
	options := a.Options
	if options == nil {
		options = []ApprovalOption{}
	}
	optionsJSON, err := json.Marshal(options)
	if err != nil {
		return Approval{}, oops.In(errDomain).With("approval_id", a.ID).Wrapf(err, "marshal options_json")
	}

	_, err = s.db.ExecContext(qctx, `
		INSERT INTO approvals (
			id, agent, channel_id, message_id, title, summary, options_json,
			output_mode, status, generation, ttl_seconds, expires_at, turn_id
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)
		ON CONFLICT (id) DO NOTHING
	`,
		a.ID,
		agentName,
		a.ChannelID,
		a.MessageID,
		delivery.RedactOutbound(a.Title),
		delivery.RedactOutbound(a.Summary),
		optionsJSON,
		NormalizeOutputMode(a.OutputMode),
		status,
		gen,
		a.TTLSeconds,
		a.ExpiresAt,
		a.TurnID,
	)
	if err != nil {
		return Approval{}, oops.In(errDomain).With("approval_id", a.ID).Wrapf(err, "upsert staged approval")
	}
	return s.Get(qctx, a.ID)
}

func (s *SQLStore) execUpdate(ctx context.Context, id, op, query string, args ...any) (bool, error) {
	qctx, cancel := withQueryTimeout(ctx)
	defer cancel()

	res, err := s.db.ExecContext(qctx, query, args...)
	if err != nil {
		return false, oops.In(errDomain).With("approval_id", id).Wrapf(err, "%s", op)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, oops.In(errDomain).With("approval_id", id).Wrapf(err, "rows affected")
	}
	return n > 0, nil
}

// RecordMessageID records the Discord message ID for an approval if generation is current or newer.
func (s *SQLStore) RecordMessageID(ctx context.Context, id, messageID string, generation int) (bool, error) {
	return s.execUpdate(ctx, id, "record message_id", `
		UPDATE approvals
		SET message_id = $2,
		    generation = GREATEST(generation, $3),
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = $1 AND generation <= $3
	`, id, messageID, generation)
}

// MarkScheduled transitions an approval to scheduled when generation strictly advances.
func (s *SQLStore) MarkScheduled(ctx context.Context, id, optionID, optionLabel, decidedBy string, decidedAt, scheduledFor time.Time, generation int) (bool, error) {
	return s.execUpdate(ctx, id, "mark scheduled", `
		UPDATE approvals
		SET status = $2,
		    chosen_option_id = $3,
		    chosen_label = $4,
		    decided_by = $5,
		    decided_at = $6,
		    scheduled_for = $7,
		    generation = $8,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = $1 AND generation < $8
	`, id, StatusScheduled, optionID, delivery.RedactOutbound(optionLabel), decidedBy, decidedAt, scheduledFor, generation)
}

// MarkExecuting transitions an approval to executing when generation strictly advances.
func (s *SQLStore) MarkExecuting(ctx context.Context, id, optionID, optionLabel, decidedBy string, decidedAt time.Time, generation int) (bool, error) {
	return s.execUpdate(ctx, id, "mark executing", `
		UPDATE approvals
		SET status = $2,
		    chosen_option_id = $3,
		    chosen_label = $4,
		    decided_by = $5,
		    decided_at = $6,
		    generation = $7,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = $1 AND generation < $7
	`, id, StatusExecuting, optionID, delivery.RedactOutbound(optionLabel), decidedBy, decidedAt, generation)
}

// RecordOutcome records a terminal execution outcome (completed or failed) when generation strictly advances.
func (s *SQLStore) RecordOutcome(ctx context.Context, id, status, optionID, optionLabel, decidedBy string, decidedAt time.Time, results []ActionResult, errMsg string, generation int) (bool, error) {
	var resultsJSON []byte
	if len(results) > 0 {
		var err error
		resultsJSON, err = json.Marshal(redactResults(results))
		if err != nil {
			return false, oops.In(errDomain).With("approval_id", id).Wrapf(err, "marshal results_json")
		}
	}

	return s.execUpdate(ctx, id, "record outcome", `
		UPDATE approvals
		SET status = $2,
		    chosen_option_id = CASE WHEN $3 <> '' THEN $3 ELSE chosen_option_id END,
		    chosen_label = CASE WHEN $4 <> '' THEN $4 ELSE chosen_label END,
		    decided_by = CASE WHEN $5 <> '' THEN $5 ELSE decided_by END,
		    decided_at = COALESCE(decided_at, $6),
		    results_json = $7,
		    error_message = $8,
		    generation = $9,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = $1 AND generation < $9
	`, id, status, optionID, delivery.RedactOutbound(optionLabel), decidedBy, decidedAt, resultsJSON, delivery.RedactOutbound(errMsg), generation)
}

// MarkCancelled transitions an approval to cancelled when generation strictly advances.
func (s *SQLStore) MarkCancelled(ctx context.Context, id, decidedBy, reason string, decidedAt time.Time, generation int) (bool, error) {
	return s.execUpdate(ctx, id, "mark cancelled", `
		UPDATE approvals
		SET status = $2,
		    decided_by = $3,
		    error_message = $4,
		    decided_at = $5,
		    generation = $6,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = $1 AND generation < $6
	`, id, StatusCancelled, decidedBy, delivery.RedactOutbound(reason), decidedAt, generation)
}

// MarkExpired transitions an approval to expired when generation strictly advances.
func (s *SQLStore) MarkExpired(ctx context.Context, id string, expiredAt time.Time, generation int) (bool, error) {
	return s.execUpdate(ctx, id, "mark expired", `
		UPDATE approvals
		SET status = $2,
		    decided_at = $3,
		    generation = $4,
		    updated_at = CURRENT_TIMESTAMP
		WHERE id = $1 AND generation < $4
	`, id, StatusExpired, expiredAt, generation)
}

// Get fetches a single approval by ID.
func (s *SQLStore) Get(ctx context.Context, id string) (Approval, error) {
	qctx, cancel := withQueryTimeout(ctx)
	defer cancel()

	row := s.db.QueryRowContext(qctx, `SELECT `+approvalColumns+` FROM approvals WHERE id = $1`, id)
	a, err := scanApprovalRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Approval{}, ErrNotFound
	}
	if err != nil {
		return Approval{}, oops.In(errDomain).With("approval_id", id).Wrapf(err, "get approval")
	}
	return a, nil
}

// List returns approvals matching filter ordered by created_at DESC.
func (s *SQLStore) List(ctx context.Context, filter ListFilter) ([]Approval, error) {
	qctx, cancel := withQueryTimeout(ctx)
	defer cancel()

	var (
		clauses []string
		args    []any
	)
	if filter.Agent != "" {
		args = append(args, NormalizeAgent(filter.Agent))
		clauses = append(clauses, "agent = $"+strconv.Itoa(len(args)))
	}
	if filter.Status != "" {
		args = append(args, filter.Status)
		clauses = append(clauses, "status = $"+strconv.Itoa(len(args)))
	}
	if filter.ChannelID != "" {
		args = append(args, filter.ChannelID)
		clauses = append(clauses, "channel_id = $"+strconv.Itoa(len(args)))
	}

	limit := filter.Limit
	if limit <= 0 {
		limit = defaultLimit
	} else if limit > maxLimit {
		limit = maxLimit
	}
	args = append(args, limit)

	query := "SELECT " + approvalColumns + " FROM approvals"
	if len(clauses) > 0 {
		query += " WHERE " + strings.Join(clauses, " AND ")
	}
	query += " ORDER BY created_at DESC LIMIT $" + strconv.Itoa(len(args))

	rows, err := s.db.QueryContext(qctx, query, args...)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "list approvals")
	}
	defer rows.Close()

	var out []Approval
	for rows.Next() {
		a, err := scanApprovalRow(rows)
		if err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "scan approval")
		}
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "iterate approvals")
	}
	return out, nil
}
