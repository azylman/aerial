package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/strutil"
)

type Dispatch struct {
	ID              string `json:"id"`
	RowID           int64  `json:"row_id,omitempty"`
	Agent           string `json:"agent,omitempty"`
	Source          string `json:"source"`
	SessionID       string `json:"session_id,omitempty"`
	ConversationID  string `json:"conversation_id,omitempty"`
	TargetID        string `json:"target_id,omitempty"`
	VanadisChunkID  string `json:"vanadis_chunk_id,omitempty"`
	CardKey         string `json:"card_key,omitempty"`
	ToolProfile     string `json:"tool_profile,omitempty"`
	Prompt          string `json:"prompt"`
	PromptContext   string `json:"prompt_context,omitempty"`
	Summary         string `json:"summary"`
	Effort          string `json:"effort,omitempty"`
	Model           string `json:"model,omitempty"`
	Status          string `json:"status"`
	RetryCount      int    `json:"retry_count"`
	RestartCount    int    `json:"restart_count"`
	ErrorMessage    string `json:"error_message,omitempty"`
	ResponseText    string `json:"response_text,omitempty"`
	DurationMs      int64  `json:"duration_ms,omitempty"`
	InputTokens     int    `json:"input_tokens,omitempty"`
	OutputTokens    int    `json:"output_tokens,omitempty"`
	ThinkingTokens  int    `json:"thinking_tokens,omitempty"`
	CacheReadTokens int    `json:"cache_read_tokens,omitempty"`
	TotalTokens     int    `json:"total_tokens,omitempty"`
	TurnID          string `json:"turn_id,omitempty"`
	// Traceparent is the W3C trace context of the ingress request that queued this dispatch.
	Traceparent string    `json:"traceparent,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

const dispatchSelectCols = "agent, id, COALESCE(row_id, 0) AS row_id, source, session_id, conversation_id, COALESCE(target_id, '') AS target_id, COALESCE(vanadis_chunk_id, '') AS vanadis_chunk_id, COALESCE(card_key, '') AS card_key, COALESCE(tool_profile, '') AS tool_profile, prompt, COALESCE(prompt_context, '') AS prompt_context, COALESCE(summary, '') AS summary, COALESCE(effort, '') AS effort, COALESCE(model, '') AS model, status, retry_count, restart_count, COALESCE(error_message, '') AS error_message, COALESCE(response_text, '') AS response_text, COALESCE(duration_ms, 0) AS duration_ms, COALESCE(input_tokens, 0) AS input_tokens, COALESCE(output_tokens, 0) AS output_tokens, COALESCE(thinking_tokens, 0) AS thinking_tokens, COALESCE(cache_read_tokens, 0) AS cache_read_tokens, COALESCE(total_tokens, 0) AS total_tokens, COALESCE(turn_id, '') AS turn_id, COALESCE(traceparent, '') AS traceparent, created_at, updated_at"

func scanDispatch(scanner interface{ Scan(dest ...any) error }) (Dispatch, error) {
	var d Dispatch
	var errMsg, respText sql.NullString
	if err := scanner.Scan(
		&d.Agent, &d.ID, &d.RowID, &d.Source, &d.SessionID, &d.ConversationID,
		&d.TargetID, &d.VanadisChunkID, &d.CardKey, &d.ToolProfile,
		&d.Prompt, &d.PromptContext, &d.Summary, &d.Effort, &d.Model, &d.Status,
		&d.RetryCount, &d.RestartCount, &errMsg, &respText,
		&d.DurationMs, &d.InputTokens, &d.OutputTokens, &d.ThinkingTokens, &d.CacheReadTokens, &d.TotalTokens,
		&d.TurnID,
		&d.Traceparent,
		&d.CreatedAt, &d.UpdatedAt,
	); err != nil {
		return Dispatch{}, err
	}
	d.ErrorMessage, d.ResponseText = errMsg.String, respText.String
	return d, nil
}

func scanDispatches(rows *sql.Rows) ([]Dispatch, error) {
	if rows == nil {
		return nil, nil
	}
	defer rows.Close()
	results := make([]Dispatch, 0)
	for rows.Next() {
		d, err := scanDispatch(rows)
		if err != nil {
			return nil, err
		}
		results = append(results, d)
	}
	return results, rows.Err()
}

func (s *SQLStore) execDispatchUpdate(ctx context.Context, id, query string, args ...any) error {
	if err := s.checkDB(); err != nil {
		return err
	}
	if strings.TrimSpace(id) == "" {
		return oops.In(errDomain).New("dispatch id cannot be empty")
	}
	return s.execWithTimeout(ctx, query, args...)
}

func (s *SQLStore) InsertDispatch(ctx context.Context, d Dispatch) (bool, error) {
	if err := s.checkDB(); err != nil {
		return false, err
	}
	if strings.TrimSpace(d.ID) == "" {
		return false, oops.In(errDomain).New("dispatch id cannot be empty")
	}
	agent := strings.TrimSpace(d.Agent)
	if agent == "" {
		agent = s.effectiveAgent()
	}
	d.Agent = agent
	if d.Status == "" {
		d.Status = StatusPending
	}
	if strings.TrimSpace(d.Summary) == "" {
		d.Summary = CleanTaskSummary(d.Prompt)
	}
	now := time.Now().UTC()
	if d.CreatedAt.IsZero() {
		d.CreatedAt = now
	}
	if d.UpdatedAt.IsZero() {
		d.UpdatedAt = now
	}

	query := `INSERT INTO dispatches (
		id, agent, source, session_id, conversation_id,
		target_id, vanadis_chunk_id, card_key, tool_profile,
		prompt, prompt_context, summary, effort, model, status,
		retry_count, restart_count, error_message, response_text,
		duration_ms, input_tokens, output_tokens,
		thinking_tokens, cache_read_tokens, total_tokens, turn_id, traceparent,
		created_at, updated_at
	) VALUES (
		$1, $2, $3, $4, $5,
		$6, $7, $8, $9,
		$10, $11, $12, $13, $14, $15,
		$16, $17, $18, $19,
		$20, $21, $22,
		$23, $24, $25, $26, $27,
		$28, $29
	) ON CONFLICT (id) DO NOTHING;`

	res, err := s.execResultWithTimeout(ctx, query,
		d.ID, d.Agent, d.Source, d.SessionID, d.ConversationID,
		d.TargetID, d.VanadisChunkID, d.CardKey, d.ToolProfile,
		d.Prompt, d.PromptContext, d.Summary, d.Effort, d.Model, d.Status,
		d.RetryCount, d.RestartCount, d.ErrorMessage, d.ResponseText,
		d.DurationMs, d.InputTokens, d.OutputTokens,
		d.ThinkingTokens, d.CacheReadTokens, d.TotalTokens, d.TurnID, d.Traceparent,
		d.CreatedAt, d.UpdatedAt,
	)
	if err != nil {
		return false, err
	}
	ra, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return ra > 0, nil
}

func (s *SQLStore) GetDispatch(ctx context.Context, id string) (*Dispatch, error) {
	if err := s.checkDB(); err != nil || strings.TrimSpace(id) == "" {
		return nil, err
	}
	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	query := fmt.Sprintf("SELECT %s FROM dispatches WHERE agent = $1 AND id = $2", dispatchSelectCols)
	row := s.db.QueryRowContext(queryCtx, query, s.effectiveAgent(), strings.TrimSpace(id))
	d, err := scanDispatch(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, oops.In(errDomain).With("dispatch_id", id).Wrapf(err, "failed to get dispatch %s", id)
	}
	return &d, nil
}

func (s *SQLStore) ClaimPendingDispatch(ctx context.Context, id string, turnID ...string) (bool, error) {
	if err := s.checkDB(); err != nil || strings.TrimSpace(id) == "" {
		return false, err
	}
	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	tid := strutil.FirstNonEmpty(turnID...)
	query := `UPDATE dispatches SET status = 'PROCESSING', turn_id = CASE WHEN $3 <> '' THEN $3 ELSE turn_id END, updated_at = CURRENT_TIMESTAMP WHERE agent = $1 AND id = $2 AND status = 'PENDING' RETURNING id`
	var claimedID string
	err := s.db.QueryRowContext(queryCtx, query, s.effectiveAgent(), strings.TrimSpace(id), tid).Scan(&claimedID)
	if err == nil {
		return claimedID != "", nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, oops.In(errDomain).With("dispatch_id", id).Wrapf(err, "failed to claim dispatch %s", id)
	}
	if tid != "" {
		_, backfillErr := s.db.ExecContext(queryCtx, `UPDATE dispatches SET turn_id = $3, updated_at = CURRENT_TIMESTAMP WHERE agent = $1 AND id = $2 AND status = 'PROCESSING' AND (turn_id = '' OR turn_id IS NULL);`, s.effectiveAgent(), strings.TrimSpace(id), tid)
		if backfillErr != nil {
			return false, oops.In(errDomain).With("dispatch_id", id).Wrapf(backfillErr, "failed backfilling turn_id for processing dispatch %s", id)
		}
	}
	return false, nil
}

func (s *SQLStore) UpdateDispatchStatus(ctx context.Context, id, status, errorMsg string, telemetry ...TurnTelemetry) error {
	if len(telemetry) == 0 {
		return s.execDispatchUpdate(ctx, id, `UPDATE dispatches SET status = $1, error_message = $2, updated_at = $3 WHERE agent = $4 AND id = $5`, status, errorMsg, time.Now().UTC(), s.effectiveAgent(), id)
	}
	t := telemetry[0]
	const q = `UPDATE dispatches SET status = $1, error_message = $2, duration_ms = $3, input_tokens = $4, output_tokens = $5, thinking_tokens = $6, cache_read_tokens = $7, total_tokens = $8, turn_id = CASE WHEN $9 <> '' THEN $9 ELSE turn_id END, updated_at = $10 WHERE agent = $11 AND id = $12`
	return s.execDispatchUpdate(ctx, id, q, status, errorMsg, t.DurationMs, t.InputTokens, t.OutputTokens, t.ThinkingTokens, t.CacheReadTokens, t.TotalTokens, t.TurnID, time.Now().UTC(), s.effectiveAgent(), id)
}

func (s *SQLStore) UpdateDispatchCompleted(ctx context.Context, id, responseText, conversationID string, telemetry ...TurnTelemetry) error {
	agent := s.effectiveAgent()
	now := time.Now().UTC()
	var t TurnTelemetry
	if len(telemetry) > 0 {
		t = telemetry[0]
	}
	if strings.TrimSpace(conversationID) != "" {
		return s.execDispatchUpdate(ctx, id, `UPDATE dispatches SET status = 'COMPLETED', response_text = $1, conversation_id = $2, error_message = '', duration_ms = $3, input_tokens = $4, output_tokens = $5, thinking_tokens = $6, cache_read_tokens = $7, total_tokens = $8, turn_id = CASE WHEN $9 <> '' THEN $9 ELSE turn_id END, updated_at = $10 WHERE agent = $11 AND id = $12`,
			responseText, strings.TrimSpace(conversationID), t.DurationMs, t.InputTokens, t.OutputTokens, t.ThinkingTokens, t.CacheReadTokens, t.TotalTokens, t.TurnID, now, agent, id)
	}
	return s.execDispatchUpdate(ctx, id, `UPDATE dispatches SET status = 'COMPLETED', response_text = $1, error_message = '', duration_ms = $2, input_tokens = $3, output_tokens = $4, thinking_tokens = $5, cache_read_tokens = $6, total_tokens = $7, turn_id = CASE WHEN $8 <> '' THEN $8 ELSE turn_id END, updated_at = $9 WHERE agent = $10 AND id = $11`,
		responseText, t.DurationMs, t.InputTokens, t.OutputTokens, t.ThinkingTokens, t.CacheReadTokens, t.TotalTokens, t.TurnID, now, agent, id)
}

func (s *SQLStore) GetRecentSessionDispatches(ctx context.Context, sessionID string, limit int) ([]Dispatch, error) {
	if err := s.checkDB(); err != nil || strings.TrimSpace(sessionID) == "" {
		return nil, err
	}
	if limit <= 0 {
		limit = 10
	}
	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	query := fmt.Sprintf("SELECT %s FROM (SELECT %s FROM dispatches WHERE agent = $1 AND session_id = $2 AND status = 'COMPLETED' ORDER BY created_at DESC LIMIT $3) recent ORDER BY created_at ASC", dispatchSelectCols, dispatchSelectCols)
	rows, err := s.db.QueryContext(queryCtx, query, s.effectiveAgent(), strings.TrimSpace(sessionID), limit)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to query recent session dispatches")
	}
	return scanDispatches(rows)
}
