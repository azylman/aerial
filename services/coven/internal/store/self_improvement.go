package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/samber/oops"
)

const (
	defaultCuratedIdeasLimit = 5
	maxCuratedIdeasLimit     = 20
	defaultCuratedIdeaTTL    = 14 * 24 * time.Hour
)

// ErrAlignmentRepairNotFound indicates that the requested alignment repair was not found or already resolved.
var ErrAlignmentRepairNotFound = errors.New("alignment repair not found")

// ErrIdeaNotFound indicates that the requested curated idea does not exist for the target agent.
var ErrIdeaNotFound = errors.New("curated idea not found")

// ErrSkillCalibrationNotFound indicates that the requested skill calibration record does not exist for the target agent.
var ErrSkillCalibrationNotFound = errors.New("skill calibration record not found")

// AlignmentRepair represents an open or resolved behavioral alignment repair item for an agent.
type AlignmentRepair struct {
	ID             int64      `json:"id"`
	Agent          string     `json:"agent"`
	Summary        string     `json:"summary"`
	SourceThreadID string     `json:"source_thread_id,omitempty"`
	Status         string     `json:"status"`
	CreatedAt      time.Time  `json:"created_at"`
	ResolvedAt     *time.Time `json:"resolved_at,omitempty"`
}

// AlignmentSynthesis represents the latest synthesized alignment guidance for an agent.
type AlignmentSynthesis struct {
	Agent         string    `json:"agent"`
	SynthesisText string    `json:"synthesis_text"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// SkillCalibrationRecord tracks a newly published or updated skill for post-deploy calibration.
type SkillCalibrationRecord struct {
	ID              int64      `json:"id"`
	Agent           string     `json:"agent"`
	SkillName       string     `json:"skill_name"`
	PRNumber        int        `json:"pr_number"`
	Action          string     `json:"action"`
	Status          string     `json:"status"`
	ActivationCount int        `json:"activation_count"`
	FrictionCount   int        `json:"friction_count"`
	AuditPRNumber   int        `json:"audit_pr_number,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	AuditedAt       *time.Time `json:"audited_at,omitempty"`
}

// SkillCalibrationStats summarizes observed activations and friction sessions for a skill.
type SkillCalibrationStats struct {
	ActivationCount int `json:"activation_count"`
	FrictionCount   int `json:"friction_count"`
}

// CuratedIdea represents a proactive idea stored for on-demand browsing via /ideas.
type CuratedIdea struct {
	ID               int64     `json:"id"`
	Agent            string    `json:"agent"`
	Title            string    `json:"title"`
	Summary          string    `json:"summary"`
	Rationale        string    `json:"rationale,omitempty"`
	FeasibilityScore float64   `json:"feasibility_score"`
	FitScore         float64   `json:"fit_score"`
	NoveltyScore     float64   `json:"novelty_score"`
	Status           string    `json:"status"`
	DedupHash        string    `json:"dedup_hash"`
	ExpiresAt        time.Time `json:"expires_at"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
}

func (s *SQLStore) resolveAgent(agent string) string {
	trimmed := strings.TrimSpace(agent)
	if trimmed == "" {
		return s.effectiveAgent()
	}
	return trimmed
}

func (s *SQLStore) execExpectRow(ctx context.Context, op, query string, notFoundErr error, args ...any) error {
	if err := s.checkDB(); err != nil {
		return err
	}
	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	res, err := s.db.ExecContext(queryCtx, query, args...)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to %s", op)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to check %s rows", op)
	}
	if rows == 0 {
		return notFoundErr
	}
	return nil
}

// ListOpenAlignmentRepairs returns all open alignment repairs for an agent ordered newest-first.
func (s *SQLStore) ListOpenAlignmentRepairs(ctx context.Context, agent string) ([]AlignmentRepair, error) {
	targetAgent := s.resolveAgent(agent)
	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	const query = `SELECT id, agent, summary, source_thread_id, status, created_at
		FROM alignment_repairs
		WHERE agent = $1 AND status = 'open'
		ORDER BY created_at DESC, id DESC`

	repairs := make([]AlignmentRepair, 0)
	err := s.queryEachRow(queryCtx, "open alignment repairs", query, func(rows *sql.Rows) error {
		var r AlignmentRepair
		var createdAt FactTime
		if err := rows.Scan(&r.ID, &r.Agent, &r.Summary, &r.SourceThreadID, &r.Status, &createdAt); err != nil {
			return err
		}
		r.CreatedAt = createdAt.Time
		repairs = append(repairs, r)
		return nil
	}, targetAgent)
	if err != nil {
		return nil, err
	}
	return repairs, nil
}

// UpsertAlignmentRepair inserts a new open alignment repair or updates an existing open repair with the same summary.
func (s *SQLStore) UpsertAlignmentRepair(ctx context.Context, agent, summary, threadID string) (int64, error) {
	if err := s.checkDB(); err != nil {
		return 0, err
	}
	trimmedSummary := strings.TrimSpace(summary)
	if trimmedSummary == "" {
		return 0, oops.In(errDomain).New("alignment repair summary must be non-empty")
	}
	targetAgent := s.resolveAgent(agent)
	trimmedThread := strings.TrimSpace(threadID)

	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	var existingID int64
	findErr := s.db.QueryRowContext(
		queryCtx,
		`SELECT id FROM alignment_repairs WHERE agent = $1 AND status = 'open' AND LOWER(summary) = LOWER($2) LIMIT 1`,
		targetAgent, trimmedSummary,
	).Scan(&existingID)
	if findErr == nil {
		if _, err := s.db.ExecContext(
			queryCtx,
			`UPDATE alignment_repairs SET source_thread_id = COALESCE(NULLIF($1, ''), source_thread_id) WHERE id = $2`,
			trimmedThread, existingID,
		); err != nil {
			return 0, oops.In(errDomain).With("repair_id", existingID).Wrapf(err, "failed to update alignment repair")
		}
		return existingID, nil
	}
	if !errors.Is(findErr, sql.ErrNoRows) {
		return 0, oops.In(errDomain).With("agent", targetAgent).Wrapf(findErr, "failed to query existing alignment repair")
	}

	var id int64
	if err := s.db.QueryRowContext(
		queryCtx,
		`INSERT INTO alignment_repairs (agent, summary, source_thread_id, status) VALUES ($1, $2, $3, 'open') RETURNING id`,
		targetAgent, trimmedSummary, trimmedThread,
	).Scan(&id); err != nil {
		return 0, oops.In(errDomain).With("agent", targetAgent).Wrapf(err, "failed to insert alignment repair")
	}
	return id, nil
}

// ResolveAlignmentRepair marks an open alignment repair as resolved for the given agent.
func (s *SQLStore) ResolveAlignmentRepair(ctx context.Context, agent string, id int64) error {
	if id <= 0 {
		return oops.In(errDomain).New("alignment repair id must be positive")
	}
	return s.execExpectRow(
		ctx,
		"resolve alignment repair",
		`UPDATE alignment_repairs SET status = 'resolved', resolved_at = NOW() WHERE id = $1 AND agent = $2 AND status = 'open'`,
		ErrAlignmentRepairNotFound,
		id, s.resolveAgent(agent),
	)
}

// GetAlignmentSynthesis returns the current alignment synthesis for an agent, or an empty AlignmentSynthesis when none exists.
func (s *SQLStore) GetAlignmentSynthesis(ctx context.Context, agent string) (*AlignmentSynthesis, error) {
	if err := s.checkDB(); err != nil {
		return nil, err
	}
	targetAgent := s.resolveAgent(agent)
	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	var syn AlignmentSynthesis
	var updatedAt FactTime
	err := s.db.QueryRowContext(
		queryCtx,
		`SELECT agent, synthesis_text, updated_at FROM alignment_synthesis WHERE agent = $1`,
		targetAgent,
	).Scan(&syn.Agent, &syn.SynthesisText, &updatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return &AlignmentSynthesis{Agent: targetAgent}, nil
	}
	if err != nil {
		return nil, oops.In(errDomain).With("agent", targetAgent).Wrapf(err, "failed to load alignment synthesis")
	}
	syn.UpdatedAt = updatedAt.Time
	return &syn, nil
}

// UpsertAlignmentSynthesis creates or updates the alignment synthesis text for an agent.
func (s *SQLStore) UpsertAlignmentSynthesis(ctx context.Context, agent, text string) error {
	if err := s.checkDB(); err != nil {
		return err
	}
	targetAgent := s.resolveAgent(agent)
	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	if _, err := s.db.ExecContext(
		queryCtx,
		`INSERT INTO alignment_synthesis (agent, synthesis_text, updated_at)
		 VALUES ($1, $2, NOW())
		 ON CONFLICT (agent) DO UPDATE SET
		     synthesis_text = EXCLUDED.synthesis_text,
		     updated_at = NOW()`,
		targetAgent, strings.TrimSpace(text),
	); err != nil {
		return oops.In(errDomain).With("agent", targetAgent).Wrapf(err, "failed to upsert alignment synthesis")
	}
	return nil
}

// RecordSkillCalibration inserts a new monitoring record for a published or updated skill.
func (s *SQLStore) RecordSkillCalibration(ctx context.Context, rec SkillCalibrationRecord) (int64, error) {
	if err := s.checkDB(); err != nil {
		return 0, err
	}
	skillName := strings.TrimSpace(rec.SkillName)
	action := strings.TrimSpace(rec.Action)
	if skillName == "" || action == "" {
		return 0, oops.In(errDomain).New("skill_name and action must be non-empty")
	}
	targetAgent := s.resolveAgent(rec.Agent)
	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	var id int64
	if err := s.db.QueryRowContext(
		queryCtx,
		`INSERT INTO skill_calibration_records (agent, skill_name, pr_number, action, status)
		 VALUES ($1, $2, $3, $4, 'monitoring')
		 RETURNING id`,
		targetAgent, skillName, rec.PRNumber, action,
	).Scan(&id); err != nil {
		return 0, oops.In(errDomain).With("agent", targetAgent).With("skill_name", skillName).Wrapf(err, "failed to record skill calibration")
	}
	return id, nil
}

func scanSkillCalibrationRow(rows *sql.Rows) (SkillCalibrationRecord, error) {
	var r SkillCalibrationRecord
	var createdAt FactTime
	err := rows.Scan(
		&r.ID, &r.Agent, &r.SkillName, &r.PRNumber, &r.Action, &r.Status,
		&r.ActivationCount, &r.FrictionCount, &r.AuditPRNumber, &createdAt,
	)
	r.CreatedAt = createdAt.Time
	return r, err
}

// ListPendingSkillCalibrations returns monitoring skill calibration records created at or before olderThan.
func (s *SQLStore) ListPendingSkillCalibrations(ctx context.Context, agent string, olderThan time.Time) ([]SkillCalibrationRecord, error) {
	cutoff := olderThan
	if cutoff.IsZero() {
		cutoff = time.Now().UTC()
	}
	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	const query = `SELECT id, agent, skill_name, pr_number, action, status, activation_count, friction_count, audit_pr_number, created_at
		FROM skill_calibration_records
		WHERE agent = $1 AND status = 'monitoring' AND created_at <= $2
		ORDER BY created_at ASC, id ASC`

	records := make([]SkillCalibrationRecord, 0)
	err := s.queryEachRow(queryCtx, "pending skill calibrations", query, func(rows *sql.Rows) error {
		rec, scanErr := scanSkillCalibrationRow(rows)
		if scanErr != nil {
			return scanErr
		}
		records = append(records, rec)
		return nil
	}, s.resolveAgent(agent), cutoff)
	return records, err
}

// ComputeSkillCalibrationStats counts distinct activated sessions and friction sessions for skillName since a timestamp.
func (s *SQLStore) ComputeSkillCalibrationStats(ctx context.Context, agent, skillName string, since time.Time) (SkillCalibrationStats, error) {
	var stats SkillCalibrationStats
	trimmedSkill := strings.TrimSpace(skillName)
	if trimmedSkill == "" {
		return stats, oops.In(errDomain).New("skill_name must be non-empty")
	}
	targetAgent := s.resolveAgent(agent)
	queryCtx, cancel := withTimeout(ctx, 10*time.Second)
	defer cancel()

	const query = `WITH activated AS (
		SELECT DISTINCT session_id
		FROM transcript_steps
		WHERE agent = $1 AND created_at >= $2 AND STRPOS(LOWER(content), LOWER($3)) > 0
	),
	friction AS (
		SELECT DISTINCT ts.session_id
		FROM transcript_steps ts
		JOIN activated a ON a.session_id = ts.session_id
		WHERE ts.agent = $1 AND ts.created_at >= $2
		  AND (LOWER(ts.step_type) = 'error' OR LOWER(ts.tool_kind) = 'error')
	)
	SELECT (SELECT COUNT(*) FROM activated), (SELECT COUNT(*) FROM friction)`

	err := s.queryEachRow(queryCtx, "skill calibration stats", query, func(rows *sql.Rows) error {
		return rows.Scan(&stats.ActivationCount, &stats.FrictionCount)
	}, targetAgent, since, trimmedSkill)
	return stats, err
}

// MarkSkillCalibrationAudited updates a skill calibration record with its audit outcome and counts.
func (s *SQLStore) MarkSkillCalibrationAudited(ctx context.Context, agent string, id int64, status string, activationCount, frictionCount, auditPRNumber int) error {
	if id <= 0 {
		return oops.In(errDomain).New("skill calibration id must be positive")
	}
	if status != "healthy" && status != "retired" {
		return oops.In(errDomain).With("status", status).New("skill calibration audit status must be healthy or retired")
	}
	return s.execExpectRow(
		ctx,
		"mark skill calibration audited",
		`UPDATE skill_calibration_records
		 SET status = $1, activation_count = $2, friction_count = $3, audit_pr_number = $4, audited_at = NOW()
		 WHERE id = $5 AND agent = $6`,
		ErrSkillCalibrationNotFound,
		status, activationCount, frictionCount, auditPRNumber, id, s.resolveAgent(agent),
	)
}

// UpsertCuratedIdea inserts or updates a curated idea deduplicated by (agent, dedup_hash).
func (s *SQLStore) UpsertCuratedIdea(ctx context.Context, idea CuratedIdea) (int64, error) {
	if err := s.checkDB(); err != nil {
		return 0, err
	}
	title := strings.TrimSpace(idea.Title)
	summary := strings.TrimSpace(idea.Summary)
	dedupHash := strings.TrimSpace(idea.DedupHash)
	if title == "" || summary == "" || dedupHash == "" {
		return 0, oops.In(errDomain).New("curated idea title, summary, and dedup_hash must be non-empty")
	}
	targetAgent := s.resolveAgent(idea.Agent)
	expiresAt := idea.ExpiresAt
	if expiresAt.IsZero() {
		expiresAt = time.Now().UTC().Add(defaultCuratedIdeaTTL)
	}
	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	var id int64
	if err := s.db.QueryRowContext(
		queryCtx,
		`INSERT INTO curated_ideas (agent, title, summary, rationale, feasibility_score, fit_score, novelty_score, status, dedup_hash, expires_at)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, 'active', $8, $9)
		 ON CONFLICT (agent, dedup_hash) DO UPDATE SET
		     title = EXCLUDED.title,
		     summary = EXCLUDED.summary,
		     rationale = EXCLUDED.rationale,
		     feasibility_score = EXCLUDED.feasibility_score,
		     fit_score = EXCLUDED.fit_score,
		     novelty_score = EXCLUDED.novelty_score,
		     status = CASE WHEN curated_ideas.status = 'expired' THEN 'active' ELSE curated_ideas.status END,
		     expires_at = EXCLUDED.expires_at,
		     updated_at = NOW()
		 RETURNING id`,
		targetAgent, title, summary, strings.TrimSpace(idea.Rationale),
		idea.FeasibilityScore, idea.FitScore, idea.NoveltyScore, dedupHash, expiresAt,
	).Scan(&id); err != nil {
		return 0, oops.In(errDomain).With("agent", targetAgent).Wrapf(err, "failed to upsert curated idea")
	}
	return id, nil
}

// ListActiveCuratedIdeas returns active non-expired ideas for an agent ordered by total score DESC.
func (s *SQLStore) ListActiveCuratedIdeas(ctx context.Context, agent string, limit int) ([]CuratedIdea, error) {
	targetAgent := s.resolveAgent(agent)
	if limit <= 0 {
		limit = defaultCuratedIdeasLimit
	}
	if limit > maxCuratedIdeasLimit {
		limit = maxCuratedIdeasLimit
	}
	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	const query = `SELECT id, agent, title, summary, rationale, feasibility_score, fit_score, novelty_score, status, dedup_hash, expires_at, created_at, updated_at
		FROM curated_ideas
		WHERE agent = $1 AND status = 'active' AND expires_at > NOW()
		ORDER BY (feasibility_score + fit_score + novelty_score) DESC, created_at DESC, id DESC
		LIMIT $2`

	ideas := make([]CuratedIdea, 0)
	err := s.queryEachRow(queryCtx, "active curated ideas", query, func(rows *sql.Rows) error {
		var idea CuratedIdea
		var expiresAt, createdAt, updatedAt FactTime
		if err := rows.Scan(
			&idea.ID, &idea.Agent, &idea.Title, &idea.Summary, &idea.Rationale,
			&idea.FeasibilityScore, &idea.FitScore, &idea.NoveltyScore,
			&idea.Status, &idea.DedupHash, &expiresAt, &createdAt, &updatedAt,
		); err != nil {
			return err
		}
		idea.ExpiresAt = expiresAt.Time
		idea.CreatedAt = createdAt.Time
		idea.UpdatedAt = updatedAt.Time
		ideas = append(ideas, idea)
		return nil
	}, targetAgent, limit)
	if err != nil {
		return nil, err
	}
	return ideas, nil
}

// UpdateCuratedIdeaStatus transitions an idea's status to accepted or dismissed strictly scoped by agent.
func (s *SQLStore) UpdateCuratedIdeaStatus(ctx context.Context, agent string, id int64, status string) error {
	if id <= 0 {
		return oops.In(errDomain).New("curated idea id must be positive")
	}
	if status != "accepted" && status != "dismissed" {
		return oops.In(errDomain).With("status", status).New("curated idea status must be accepted or dismissed")
	}
	return s.execExpectRow(
		ctx,
		"update curated idea status",
		`UPDATE curated_ideas SET status = $1, updated_at = NOW() WHERE id = $2 AND agent = $3`,
		ErrIdeaNotFound,
		status, id, s.resolveAgent(agent),
	)
}

// ExpireStaleCuratedIdeas marks all active curated ideas with expires_at <= now as expired.
func (s *SQLStore) ExpireStaleCuratedIdeas(ctx context.Context, now time.Time) (int64, error) {
	if err := s.checkDB(); err != nil {
		return 0, err
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	res, err := s.db.ExecContext(
		queryCtx,
		`UPDATE curated_ideas SET status = 'expired', updated_at = NOW() WHERE status = 'active' AND expires_at <= $1`,
		now,
	)
	if err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "failed to expire stale curated ideas")
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "failed to read expired curated ideas count")
	}
	return rows, nil
}

// ListRecentAdminTurns returns completed admin turns for an agent created at or after since, newest first.
func (s *SQLStore) ListRecentAdminTurns(ctx context.Context, agent string, since time.Time, limit int) ([]Message, error) {
	if err := s.checkDB(); err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	targetAgent := s.resolveAgent(agent)
	queryCtx, cancel := withTimeout(ctx, 5*time.Second)
	defer cancel()

	const query = `SELECT id, COALESCE(row_id, 0), thread_id, content, COALESCE(response_text, ''), status, is_admin, created_at, updated_at
		FROM messages
		WHERE agent = $1 AND status = 'COMPLETED' AND is_admin = true AND created_at >= $2
		  AND COALESCE(response_text, '') ~ '^\s*[^\s\[]'
		ORDER BY created_at DESC, row_id DESC
		LIMIT $3`

	turns := make([]Message, 0)
	err := s.queryEachRow(queryCtx, "recent admin turns", query, func(rows *sql.Rows) error {
		var (
			m         Message
			createdAt FactTime
			updatedAt FactTime
		)
		if err := rows.Scan(&m.ID, &m.RowID, &m.ThreadID, &m.Content, &m.ResponseText, &m.Status, &m.IsAdmin, &createdAt, &updatedAt); err != nil {
			return err
		}
		m.CreatedAt = createdAt.Time
		m.UpdatedAt = updatedAt.Time
		if IsExtractableAdminTurn(m) {
			turns = append(turns, m)
		}
		return nil
	}, targetAgent, since, limit)
	if err != nil {
		return nil, err
	}
	return turns, nil
}
