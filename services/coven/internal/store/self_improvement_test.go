package store

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSQLStore_AlignmentRepairsAndSynthesis(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newTestDB(t)
	s := NewSQLStore(db)

	// Empty synthesis returns empty synthesis text.
	syn, err := s.GetAlignmentSynthesis(ctx, "aerial")
	require.NoError(t, err)
	require.NotNil(t, syn)
	assert.Empty(t, syn.SynthesisText)

	// Upsert and update synthesis with agent isolation.
	require.NoError(t, s.UpsertAlignmentSynthesis(ctx, "aerial", "Keep replies concise and direct."))
	require.NoError(t, s.UpsertAlignmentSynthesis(ctx, "miorine", "Focus on executive summaries."))

	synAerial, err := s.GetAlignmentSynthesis(ctx, "aerial")
	require.NoError(t, err)
	require.NotNil(t, synAerial)
	assert.Equal(t, "Keep replies concise and direct.", synAerial.SynthesisText)

	synMiorine, err := s.GetAlignmentSynthesis(ctx, "miorine")
	require.NoError(t, err)
	require.NotNil(t, synMiorine)
	assert.Equal(t, "Focus on executive summaries.", synMiorine.SynthesisText)

	// Upsert repairs and deduplicate by summary (case-insensitive).
	id1, err := s.UpsertAlignmentRepair(ctx, "aerial", "Avoid repeating tool output", "th-1")
	require.NoError(t, err)
	id1Dup, err := s.UpsertAlignmentRepair(ctx, "aerial", "avoid repeating tool output", "th-2")
	require.NoError(t, err)
	assert.Equal(t, id1, id1Dup)

	id2, err := s.UpsertAlignmentRepair(ctx, "miorine", "Avoid repeating tool output", "th-9")
	require.NoError(t, err)
	assert.NotEqual(t, id1, id2)

	repairsAerial, err := s.ListOpenAlignmentRepairs(ctx, "aerial")
	require.NoError(t, err)
	require.Len(t, repairsAerial, 1)
	assert.Equal(t, "th-2", repairsAerial[0].SourceThreadID)

	// Cross-agent resolve must fail with ErrAlignmentRepairNotFound.
	assert.ErrorIs(t, s.ResolveAlignmentRepair(ctx, "miorine", id1), ErrAlignmentRepairNotFound)

	// Valid resolve removes it from open list.
	require.NoError(t, s.ResolveAlignmentRepair(ctx, "aerial", id1))
	repairsAfter, err := s.ListOpenAlignmentRepairs(ctx, "aerial")
	require.NoError(t, err)
	assert.Empty(t, repairsAfter)

	// Resolving again returns ErrAlignmentRepairNotFound.
	assert.ErrorIs(t, s.ResolveAlignmentRepair(ctx, "aerial", id1), ErrAlignmentRepairNotFound)

	// Validation errors.
	_, err = s.UpsertAlignmentRepair(ctx, "aerial", "   ", "th-1")
	assert.Error(t, err)
	assert.Error(t, s.ResolveAlignmentRepair(ctx, "aerial", 0))
}

func TestSQLStore_SkillCalibration(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newTestDB(t)
	s := NewSQLStore(db)

	id, err := s.RecordSkillCalibration(ctx, SkillCalibrationRecord{
		Agent:     "aerial",
		SkillName: "deploy-checks",
		PRNumber:  42,
		Action:    "create",
	})
	require.NoError(t, err)
	assert.Positive(t, id)

	// Record for another agent to verify isolation.
	_, err = s.RecordSkillCalibration(ctx, SkillCalibrationRecord{
		Agent:     "miorine",
		SkillName: "deploy-checks",
		PRNumber:  43,
		Action:    "create",
	})
	require.NoError(t, err)

	// Pending with future cutoff returns the record; past cutoff returns empty; zero cutoff defaults to now.
	pendingFuture, err := s.ListPendingSkillCalibrations(ctx, "aerial", time.Now().UTC().Add(time.Minute))
	require.NoError(t, err)
	require.Len(t, pendingFuture, 1)
	assert.Equal(t, "deploy-checks", pendingFuture[0].SkillName)

	pendingZero, err := s.ListPendingSkillCalibrations(ctx, "aerial", time.Time{})
	require.NoError(t, err)
	require.Len(t, pendingZero, 1)

	pendingPast, err := s.ListPendingSkillCalibrations(ctx, "aerial", time.Now().UTC().Add(-time.Hour))
	require.NoError(t, err)
	assert.Empty(t, pendingPast)

	// Seed session_summaries + transcript_steps to test ComputeSkillCalibrationStats.
	_, err = db.ExecContext(ctx, `INSERT INTO session_summaries (agent, session_id) VALUES ('aerial', 'sess-1'), ('aerial', 'sess-2'), ('miorine', 'sess-3')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `INSERT INTO transcript_steps (agent, session_id, step_index, step_type, tool_kind, content) VALUES
		('aerial', 'sess-1', 0, 'tool', 'read', 'Loaded deploy-checks SKILL.md'),
		('aerial', 'sess-1', 1, 'error', 'error', 'command failed'),
		('aerial', 'sess-2', 0, 'tool', 'read', 'Loaded deploy-checks SKILL.md'),
		('miorine', 'sess-3', 0, 'tool', 'read', 'Loaded deploy-checks SKILL.md')`)
	require.NoError(t, err)

	stats, err := s.ComputeSkillCalibrationStats(ctx, "aerial", "deploy-checks", time.Now().UTC().Add(-time.Hour))
	require.NoError(t, err)
	assert.Equal(t, 2, stats.ActivationCount)
	assert.Equal(t, 1, stats.FrictionCount)

	// Cross-agent or missing calibration audit must return ErrSkillCalibrationNotFound.
	assert.ErrorIs(t, s.MarkSkillCalibrationAudited(ctx, "miorine", id, "healthy", 1, 0, 0), ErrSkillCalibrationNotFound)

	// Mark audited as healthy.
	require.NoError(t, s.MarkSkillCalibrationAudited(ctx, "aerial", id, "healthy", stats.ActivationCount, stats.FrictionCount, 0))
	pendingAfter, err := s.ListPendingSkillCalibrations(ctx, "aerial", time.Now().UTC().Add(time.Minute))
	require.NoError(t, err)
	assert.Empty(t, pendingAfter)

	// Validation errors.
	_, err = s.RecordSkillCalibration(ctx, SkillCalibrationRecord{Agent: "aerial", SkillName: "", Action: "create"})
	assert.Error(t, err)
	_, err = s.ComputeSkillCalibrationStats(ctx, "aerial", "", time.Now().UTC())
	assert.Error(t, err)
	assert.Error(t, s.MarkSkillCalibrationAudited(ctx, "aerial", 0, "healthy", 0, 0, 0))
	assert.Error(t, s.MarkSkillCalibrationAudited(ctx, "aerial", id, "invalid", 0, 0, 0))
}

func TestSQLStore_CuratedIdeas(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newTestDB(t)
	s := NewSQLStore(db)

	future := time.Now().UTC().Add(48 * time.Hour)
	past := time.Now().UTC().Add(-time.Hour)

	idLow, err := s.UpsertCuratedIdea(ctx, CuratedIdea{
		Agent:            "aerial",
		Title:            "Low score idea",
		Summary:          "Minor tweak",
		FeasibilityScore: 0.3,
		FitScore:         0.3,
		NoveltyScore:     0.3,
		DedupHash:        "hash-low",
		ExpiresAt:        future,
	})
	require.NoError(t, err)

	idHigh, err := s.UpsertCuratedIdea(ctx, CuratedIdea{
		Agent:            "aerial",
		Title:            "High score idea",
		Summary:          "Big win",
		Rationale:        "High leverage",
		FeasibilityScore: 0.9,
		FitScore:         0.9,
		NoveltyScore:     0.8,
		DedupHash:        "hash-high",
		ExpiresAt:        future,
	})
	require.NoError(t, err)

	// Upsert with same dedup_hash updates in place.
	idHighDup, err := s.UpsertCuratedIdea(ctx, CuratedIdea{
		Agent:            "aerial",
		Title:            "High score idea v2",
		Summary:          "Bigger win",
		FeasibilityScore: 0.95,
		FitScore:         0.9,
		NoveltyScore:     0.8,
		DedupHash:        "hash-high",
		ExpiresAt:        future,
	})
	require.NoError(t, err)
	assert.Equal(t, idHigh, idHighDup)

	// Expired idea should not be returned by ListActiveCuratedIdeas.
	_, err = s.UpsertCuratedIdea(ctx, CuratedIdea{
		Agent:     "aerial",
		Title:     "Stale idea",
		Summary:   "Already expired",
		DedupHash: "hash-stale",
		ExpiresAt: past,
	})
	require.NoError(t, err)

	// Idea for another agent.
	_, err = s.UpsertCuratedIdea(ctx, CuratedIdea{
		Agent:     "miorine",
		Title:     "Other agent idea",
		Summary:   "Isolated",
		DedupHash: "hash-high",
		ExpiresAt: future,
	})
	require.NoError(t, err)

	active, err := s.ListActiveCuratedIdeas(ctx, "aerial", 5)
	require.NoError(t, err)
	require.Len(t, active, 2)
	assert.Equal(t, "High score idea v2", active[0].Title)
	assert.Equal(t, "Low score idea", active[1].Title)

	// Cross-agent status update must return ErrIdeaNotFound.
	assert.ErrorIs(t, s.UpdateCuratedIdeaStatus(ctx, "miorine", idLow, "dismissed"), ErrIdeaNotFound)

	// Dismiss low idea and verify it disappears from active list.
	require.NoError(t, s.UpdateCuratedIdeaStatus(ctx, "aerial", idLow, "dismissed"))
	activeAfter, err := s.ListActiveCuratedIdeas(ctx, "aerial", 5)
	require.NoError(t, err)
	require.Len(t, activeAfter, 1)
	assert.Equal(t, idHigh, activeAfter[0].ID)

	// Expire stale ideas (including zero now default).
	expiredCount, err := s.ExpireStaleCuratedIdeas(ctx, time.Time{})
	require.NoError(t, err)
	assert.Equal(t, int64(1), expiredCount)

	// Re-upserting an expired idea with a fresh expiry reactivates it, while a dismissed idea stays dismissed.
	_, err = s.UpsertCuratedIdea(ctx, CuratedIdea{
		Agent:            "aerial",
		Title:            "Reactivated idea",
		Summary:          "Fresh expiry",
		FeasibilityScore: 0.7,
		FitScore:         0.7,
		NoveltyScore:     0.7,
		DedupHash:        "hash-stale",
		ExpiresAt:        future,
	})
	require.NoError(t, err)
	_, err = s.UpsertCuratedIdea(ctx, CuratedIdea{
		Agent:     "aerial",
		Title:     "Still dismissed",
		Summary:   "Should remain dismissed",
		DedupHash: "hash-low",
		ExpiresAt: future,
	})
	require.NoError(t, err)

	reactivated, err := s.ListActiveCuratedIdeas(ctx, "", 10)
	require.NoError(t, err)
	require.Len(t, reactivated, 2)
	assert.Equal(t, "aerial", reactivated[0].Agent)
	assert.Equal(t, "Reactivated idea", reactivated[1].Title)

	// Seed 25 ideas (with zero ExpiresAt to exercise default 14-day TTL) to verify default (5) and max (20) limit clamping.
	for i := range 25 {
		_, err = s.UpsertCuratedIdea(ctx, CuratedIdea{
			Agent:     "aerial",
			Title:     fmt.Sprintf("Batch idea %d", i),
			Summary:   "Clamp test",
			DedupHash: fmt.Sprintf("hash-batch-%d", i),
		})
		require.NoError(t, err)
	}
	activeDefault, err := s.ListActiveCuratedIdeas(ctx, "aerial", 0)
	require.NoError(t, err)
	assert.Len(t, activeDefault, 5)
	activeMax, err := s.ListActiveCuratedIdeas(ctx, "aerial", 100)
	require.NoError(t, err)
	assert.Len(t, activeMax, 20)

	// Validation errors.
	_, err = s.UpsertCuratedIdea(ctx, CuratedIdea{Agent: "aerial", Title: "", Summary: "x", DedupHash: "h"})
	assert.Error(t, err)
	assert.Error(t, s.UpdateCuratedIdeaStatus(ctx, "aerial", 0, "accepted"))
	assert.Error(t, s.UpdateCuratedIdeaStatus(ctx, "aerial", idHigh, "invalid"))
}

func TestSQLStore_SelfImprovement_ClosedPool(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newTestDB(t)
	s := NewSQLStore(db)
	require.NoError(t, db.Close())

	_, err := s.ListEntitiesForConsolidation(ctx)
	assert.Error(t, err)
	assert.Error(t, s.MergeDuplicateEntities(ctx, 1, 2))
	assert.Error(t, s.DeleteEntityAlias(ctx, 1, "alias"))
	_, err = s.ListOpenAlignmentRepairs(ctx, "aerial")
	assert.Error(t, err)
	_, err = s.UpsertAlignmentRepair(ctx, "aerial", "summary", "th-1")
	assert.Error(t, err)
	assert.Error(t, s.ResolveAlignmentRepair(ctx, "aerial", 1))
	_, err = s.GetAlignmentSynthesis(ctx, "aerial")
	assert.Error(t, err)
	assert.Error(t, s.UpsertAlignmentSynthesis(ctx, "aerial", "text"))
	_, err = s.RecordSkillCalibration(ctx, SkillCalibrationRecord{Agent: "aerial", SkillName: "s", Action: "create"})
	assert.Error(t, err)
	_, err = s.ListPendingSkillCalibrations(ctx, "aerial", time.Now().UTC())
	assert.Error(t, err)
	_, err = s.ComputeSkillCalibrationStats(ctx, "aerial", "s", time.Now().UTC())
	assert.Error(t, err)
	assert.Error(t, s.MarkSkillCalibrationAudited(ctx, "aerial", 1, "healthy", 1, 0, 0))
	_, err = s.UpsertCuratedIdea(ctx, CuratedIdea{Agent: "aerial", Title: "t", Summary: "s", DedupHash: "h"})
	assert.Error(t, err)
	_, err = s.ListActiveCuratedIdeas(ctx, "aerial", 5)
	assert.Error(t, err)
	assert.Error(t, s.UpdateCuratedIdeaStatus(ctx, "aerial", 1, "accepted"))
	_, err = s.ExpireStaleCuratedIdeas(ctx, time.Now().UTC())
	assert.Error(t, err)
	_, err = s.ListRecentAdminTurns(ctx, "aerial", time.Now().UTC().Add(-time.Hour), 10)
	assert.Error(t, err)
}

func TestSQLStore_ListRecentAdminTurns(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newTestDB(t)
	s := NewSQLStore(db)

	_, err := db.ExecContext(ctx,
		`INSERT INTO messages (id, thread_id, agent, content, response_text, status, is_admin, created_at, updated_at) VALUES
		 ('m-rec-1', 'th-1', 'aerial', 'hello', 'world', 'COMPLETED', true, NOW(), NOW()),
		 ('m-rec-2', 'th-1', 'miorine', 'other', 'agent', 'COMPLETED', true, NOW(), NOW())`)
	require.NoError(t, err)

	turns, err := s.ListRecentAdminTurns(ctx, "aerial", time.Now().UTC().Add(-time.Hour), 0)
	require.NoError(t, err)
	require.Len(t, turns, 1)
	assert.Equal(t, "m-rec-1", turns[0].ID)

	_, err = db.ExecContext(ctx,
		`INSERT INTO messages (id, thread_id, agent, content, response_text, status, is_admin, created_at, updated_at)
		 SELECT 'm-cap-' || g, 'th-cap', 'aerial', 'prompt', 'reply', 'COMPLETED', true, NOW(), NOW()
		 FROM generate_series(1, 205) AS g`)
	require.NoError(t, err)

	turnsCapped, err := s.ListRecentAdminTurns(ctx, "aerial", time.Now().UTC().Add(-time.Hour), 500)
	require.NoError(t, err)
	require.Len(t, turnsCapped, 200)
}

func TestSQLStore_SelfImprovement_NilStore(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	var s *SQLStore
	_, err := s.ListOpenAlignmentRepairs(ctx, "aerial")
	assert.ErrorContains(t, err, "not initialized")
	_, err = s.GetAlignmentSynthesis(ctx, "aerial")
	assert.ErrorContains(t, err, "not initialized")
	assert.ErrorContains(t, s.UpsertAlignmentSynthesis(ctx, "aerial", "text"), "not initialized")
	_, err = s.UpsertAlignmentRepair(ctx, "aerial", "summary", "th-1")
	assert.ErrorContains(t, err, "not initialized")
	_, err = s.RecordSkillCalibration(ctx, SkillCalibrationRecord{Agent: "aerial", SkillName: "s", Action: "create"})
	assert.ErrorContains(t, err, "not initialized")
	_, err = s.UpsertCuratedIdea(ctx, CuratedIdea{Agent: "aerial", Title: "t", Summary: "s", DedupHash: "h"})
	assert.ErrorContains(t, err, "not initialized")
	_, err = s.ExpireStaleCuratedIdeas(ctx, time.Now().UTC())
	assert.ErrorContains(t, err, "not initialized")
}
