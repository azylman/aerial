package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/restatetest"
	"github.com/azylman/aerial/services/coven/internal/store"
)

func TestConsolidateEntities_MergesAndPrunesAliases(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	ctx := t.Context()

	err := s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{
			{CanonicalName: "Jordan", Kind: "person", Summary: "Friend", Aliases: []string{"Jordy", "bro"}},
			{CanonicalName: "Jordan Smith", Kind: "person", Summary: "Friend full name"},
		},
	})
	require.NoError(t, err)

	items, err := s.ListEntitiesForConsolidation(ctx)
	require.NoError(t, err)
	require.Len(t, items, 2)

	var keepID, dropID int64
	for _, it := range items {
		if it.CanonicalName == "Jordan" {
			keepID = it.ID
		} else {
			dropID = it.ID
		}
	}
	require.NotZero(t, keepID)
	require.NotZero(t, dropID)

	llm := func(_ context.Context, _ string) (string, error) {
		return fmt.Sprintf(`{"merges":[{"keep_id":%d,"drop_id":%d,"reason":"duplicate person"},{"keep_id":%d,"drop_id":%d,"reason":"self-merge ignored"}],"prune_aliases":[{"entity_id":%d,"alias":"bro","reason":"generic slang"}]}`, keepID, dropID, keepID, keepID, keepID), nil
	}

	applied, err := ConsolidateEntities(ctx, s, llm)
	require.NoError(t, err)
	require.Equal(t, 2, applied)

	after, err := s.ListEntitiesForConsolidation(ctx)
	require.NoError(t, err)
	require.Len(t, after, 1)
	require.Equal(t, keepID, after[0].ID)
	require.NotContains(t, after[0].Aliases, "bro")
}

func TestConsolidateEntities_WatermarkGating(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	ctx := t.Context()

	require.NoError(t, s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{
			{CanonicalName: "Jordan", Kind: "person", Summary: "Friend"},
			{CanonicalName: "Taylor", Kind: "person", Summary: "Colleague"},
		},
	}))

	// First run with no watermark calls LLM with all entities and advances watermark.
	var calls atomic.Int32
	var lastPrompt string
	llm := func(_ context.Context, prompt string) (string, error) {
		calls.Add(1)
		lastPrompt = prompt
		return `{"merges":[],"prune_aliases":[]}`, nil
	}

	applied, err := ConsolidateEntities(ctx, s, llm)
	require.NoError(t, err)
	assert.Equal(t, 0, applied)
	assert.Equal(t, int32(1), calls.Load())
	assert.Contains(t, lastPrompt, `"Jordan"`)
	assert.Contains(t, lastPrompt, `"Taylor"`)

	// Second run with unchanged entities skips LLM completely.
	applied, err = ConsolidateEntities(ctx, s, llm)
	require.NoError(t, err)
	assert.Equal(t, 0, applied)
	assert.Equal(t, int32(1), calls.Load())

	// Adding a single alias on Jordan marks the graph dirty and passes ALL entities to the LLM.
	_, err = db.ExecContext(ctx,
		`INSERT INTO entity_aliases (entity_id, alias, created_at)
		 SELECT id, 'Jordy', NOW() + INTERVAL '5 seconds' FROM entities WHERE canonical_name = 'Jordan'`)
	require.NoError(t, err)

	lastPrompt = ""
	applied, err = ConsolidateEntities(ctx, s, llm)
	require.NoError(t, err)
	assert.Equal(t, 0, applied)
	assert.Equal(t, int32(2), calls.Load())
	assert.Contains(t, lastPrompt, `"Jordan"`)
	assert.Contains(t, lastPrompt, `"Taylor"`)
}

func TestConsolidateEntitiesWithOptions_ForceBypassesWatermark(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	ctx := t.Context()

	require.NoError(t, s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{
			{CanonicalName: "Jordan", Kind: "person", Summary: "Friend"},
			{CanonicalName: "Jordan Rivera", Kind: "person", Summary: "Friend full name"},
		},
	}))

	var calls atomic.Int32
	noopLLM := func(_ context.Context, _ string) (string, error) {
		calls.Add(1)
		return `{"merges":[],"prune_aliases":[]}`, nil
	}

	// Initial run sets the watermark.
	applied, err := ConsolidateEntitiesWithOptions(ctx, s, noopLLM, false)
	require.NoError(t, err)
	assert.Equal(t, 0, applied)
	assert.Equal(t, int32(1), calls.Load())

	_, beforeWM, err := s.GetConversationFactWatermark(ctx, EntityConsolidationWatermarkThreadID)
	require.NoError(t, err)
	require.NotNil(t, beforeWM)

	// Non-forced rerun skips LLM.
	applied, err = ConsolidateEntitiesWithOptions(ctx, s, noopLLM, false)
	require.NoError(t, err)
	assert.Equal(t, 0, applied)
	assert.Equal(t, int32(1), calls.Load())

	items, err := s.ListEntitiesForConsolidation(ctx)
	require.NoError(t, err)
	require.Len(t, items, 2)
	keepID, dropID := items[0].ID, items[1].ID

	// Forced rerun bypasses watermark, applies merge, and updates watermark.
	mergeLLM := func(_ context.Context, _ string) (string, error) {
		calls.Add(1)
		return fmt.Sprintf(`{"merges":[{"keep_id":%d,"drop_id":%d,"reason":"duplicate"}],"prune_aliases":[]}`, keepID, dropID), nil
	}

	applied, err = ConsolidateEntitiesWithOptions(ctx, s, mergeLLM, true)
	require.NoError(t, err)
	assert.Equal(t, 1, applied)
	assert.Equal(t, int32(2), calls.Load())

	afterItems, err := s.ListEntitiesForConsolidation(ctx)
	require.NoError(t, err)
	require.Len(t, afterItems, 1)
	assert.Equal(t, keepID, afterItems[0].ID)

	_, afterWM, err := s.GetConversationFactWatermark(ctx, EntityConsolidationWatermarkThreadID)
	require.NoError(t, err)
	require.NotNil(t, afterWM)
	assert.False(t, afterWM.Before(*beforeWM))
}

func TestConsolidateEntities_DoesNotAdvanceWatermarkOnFailure(t *testing.T) {
	t.Parallel()

	t.Run("llm error", func(t *testing.T) {
		t.Parallel()
		db := newTestDB(t)
		s := store.NewSQLStore(db)
		ctx := t.Context()

		require.NoError(t, s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
			Entities: []store.EntityUpsertInput{{CanonicalName: "Jordan", Kind: "person"}},
		}))

		_, err := ConsolidateEntities(ctx, s, func(_ context.Context, _ string) (string, error) {
			return "", fmt.Errorf("upstream failure")
		})
		require.Error(t, err)

		_, lastRunAt, wmErr := s.GetConversationFactWatermark(ctx, EntityConsolidationWatermarkThreadID)
		require.NoError(t, wmErr)
		assert.Nil(t, lastRunAt)
	})

	t.Run("malformed json", func(t *testing.T) {
		t.Parallel()
		db := newTestDB(t)
		s := store.NewSQLStore(db)
		ctx := t.Context()

		require.NoError(t, s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
			Entities: []store.EntityUpsertInput{{CanonicalName: "Jordan", Kind: "person"}},
		}))

		applied, err := ConsolidateEntities(ctx, s, func(_ context.Context, _ string) (string, error) {
			return "not json", nil
		})
		require.NoError(t, err)
		assert.Equal(t, 0, applied)

		_, lastRunAt, wmErr := s.GetConversationFactWatermark(ctx, EntityConsolidationWatermarkThreadID)
		require.NoError(t, wmErr)
		assert.Nil(t, lastRunAt)
	})
}

func TestRunAlignmentReflection_OpensResolvesAndSynthesizes(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	ctx := t.Context()

	oldRepairID, err := s.UpsertAlignmentRepair(ctx, "aerial", "Avoid verbose preambles", "th-old")
	require.NoError(t, err)

	_, err = db.ExecContext(ctx,
		`INSERT INTO messages (id, thread_id, agent, content, response_text, status, is_admin, created_at, updated_at)
		 VALUES ('m-align-1', 'th-align-1', 'aerial', 'Stop guessing config keys without reading the file first', 'Understood, I will read the file first.', 'COMPLETED', true, NOW(), NOW())`)
	require.NoError(t, err)

	llm := func(_ context.Context, _ string) (string, error) {
		return fmt.Sprintf(`{"open_repairs":[{"summary":"Always inspect config files before citing keys","source_thread_id":"th-align-1"}],"resolve_repair_ids":[%d],"synthesis":"- Always read config files before citing keys."}`, oldRepairID), nil
	}

	updates, err := RunAlignmentReflection(ctx, s, llm, "aerial", time.Now().UTC())
	require.NoError(t, err)
	require.Equal(t, 3, updates)

	openRepairs, err := s.ListOpenAlignmentRepairs(ctx, "aerial")
	require.NoError(t, err)
	require.Len(t, openRepairs, 1)
	require.Equal(t, "Always inspect config files before citing keys", openRepairs[0].Summary)

	syn, err := s.GetAlignmentSynthesis(ctx, "aerial")
	require.NoError(t, err)
	require.Equal(t, "- Always read config files before citing keys.", syn.SynthesisText)
}

func TestAuditSkillCalibrations_HealthyAndRetirePR(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	ctx := t.Context()

	skillsDir := t.TempDir()
	unusedDir := filepath.Join(skillsDir, "discord", "stale-helper")
	require.NoError(t, os.MkdirAll(unusedDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(unusedDir, "SKILL.md"), []byte("---\nname: stale-helper\ndescription: Unused helper skill.\n---\n\n# Stale Helper\n"), 0o644))

	healthyID, err := s.RecordSkillCalibration(ctx, store.SkillCalibrationRecord{
		Agent:     "aerial",
		SkillName: "active-helper",
		PRNumber:  10,
		Action:    "CREATE",
	})
	require.NoError(t, err)
	staleID, err := s.RecordSkillCalibration(ctx, store.SkillCalibrationRecord{
		Agent:     "aerial",
		SkillName: "stale-helper",
		PRNumber:  11,
		Action:    "CREATE",
	})
	require.NoError(t, err)

	// Age both records past the 14-day window.
	_, err = db.ExecContext(ctx, `UPDATE skill_calibration_records SET created_at = NOW() - INTERVAL '20 days' WHERE id IN ($1, $2)`, healthyID, staleID)
	require.NoError(t, err)

	// Seed an activation for active-helper with zero friction.
	_, err = db.ExecContext(ctx, `INSERT INTO session_summaries (agent, session_id) VALUES ('aerial', 'sess-cal-1')`)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx,
		`INSERT INTO transcript_steps (agent, session_id, step_index, step_type, tool_kind, content, created_at)
		 VALUES ('aerial', 'sess-cal-1', 1, 'tool_call', 'read_file', 'loaded active-helper SKILL.md', NOW() - INTERVAL '2 days')`)
	require.NoError(t, err)

	pub := &mockSkillPublisher{prNum: 77}
	audited, err := AuditSkillCalibrations(ctx, s, pub, skillsDir, "aerial", time.Now().UTC())
	require.NoError(t, err)
	require.Equal(t, 2, audited)

	require.Len(t, pub.changes, 1)
	require.Equal(t, actionDelete, pub.changes[0].Action)
	require.Equal(t, "stale-helper", pub.changes[0].SkillName)
	require.True(t, pub.changes[0].RequireReview)
	require.Equal(t, "custom-skills/discord/stale-helper/SKILL.md", pub.changes[0].RelPath)

	var healthyStatus, staleStatus string
	var staleAuditPR int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT status FROM skill_calibration_records WHERE id = $1`, healthyID).Scan(&healthyStatus))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT status, audit_pr_number FROM skill_calibration_records WHERE id = $1`, staleID).Scan(&staleStatus, &staleAuditPR))
	require.Equal(t, "healthy", healthyStatus)
	require.Equal(t, "retired", staleStatus)
	require.Equal(t, 77, staleAuditPR)
}

func TestCurateDailyIdeas_ExpiresDedupesAndCapsAtThree(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	ctx := t.Context()

	now := time.Now().UTC()
	// Insert an already-expired idea.
	_, err := s.UpsertCuratedIdea(ctx, store.CuratedIdea{
		Agent:     "aerial",
		Title:     "Old Expired Idea",
		Summary:   "Should expire",
		DedupHash: ideaDedupHash("Old Expired Idea"),
		ExpiresAt: now.Add(-1 * time.Hour),
	})
	require.NoError(t, err)

	// Seed an entity so context is non-empty without legacy facts.
	require.NoError(t, s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{{CanonicalName: "Homelab", Kind: "device", Summary: "User tracks homelab power usage"}},
	}))

	llm := func(_ context.Context, _ string) (string, error) {
		return `{"ideas":[
			{"title":"Power Dashboard","summary":"Add daily kWh chart","rationale":"Matches homelab interest","feasibility_score":0.9,"fit_score":0.95,"novelty_score":0.75},
			{"title":"Backup Drill","summary":"Schedule quarterly restore test","rationale":"Improves resilience","feasibility_score":0.8,"fit_score":0.85,"novelty_score":0.8},
			{"title":"Alert Digest","summary":"Group non-critical alerts","rationale":"Reduces noise","feasibility_score":1.5,"fit_score":0.7,"novelty_score":0.9},
			{"title":"Fourth Idea Ignored","summary":"Should be capped","rationale":"Over cap","feasibility_score":0.8,"fit_score":0.8,"novelty_score":0.85}
		]}`, nil
	}

	stored, err := CurateDailyIdeas(ctx, s, llm, "aerial", now)
	require.NoError(t, err)
	require.Equal(t, 3, stored)

	active, err := s.ListActiveCuratedIdeas(ctx, "aerial", 10)
	require.NoError(t, err)
	require.Len(t, active, 3)
	for _, idea := range active {
		require.NotEqual(t, "Old Expired Idea", idea.Title)
		require.NotEqual(t, "Fourth Idea Ignored", idea.Title)
		require.GreaterOrEqual(t, idea.FeasibilityScore, 0.0)
		require.LessOrEqual(t, idea.FeasibilityScore, 1.0)
		require.GreaterOrEqual(t, idea.FitScore, 0.0)
		require.LessOrEqual(t, idea.FitScore, 1.0)
		require.GreaterOrEqual(t, idea.NoveltyScore, 0.0)
		require.LessOrEqual(t, idea.NoveltyScore, 1.0)
	}
}

func TestBuildCurateIdeasPrompt_IncludesRubricsAndActiveIdeas(t *testing.T) {
	t.Parallel()
	turns := []store.Message{{RowID: 11, Content: "Check UPS battery", ResponseText: "Battery at 92%"}}
	entities := []store.EntityConsolidationItem{{ID: 33, CanonicalName: "UPS", Kind: "device", Summary: "Rack battery backup"}}
	active := []store.CuratedIdea{{ID: 44, Title: "UPS Runtime Chart", Summary: "Plot weekly battery load and runtime."}}

	promptWithoutActive, sigWithoutActive := buildCurateIdeasPrompt("aerial", turns, entities, nil)
	assert.NotContains(t, promptWithoutActive, "Already Active Ideas (do not repeat or lightly paraphrase):")

	prompt, sig := buildCurateIdeasPrompt("aerial", turns, entities, active)
	assert.Contains(t, prompt, "0 to 3 ambitious, high-leverage projects, tools, workflows, or deep syntheses")
	assert.Contains(t, prompt, "genuinely delight or surprise the user")
	assert.Contains(t, prompt, "Target Ambition Level")
	assert.Contains(t, prompt, "Ban one-off status checks")
	assert.Contains(t, prompt, "Ban simple reminders")
	assert.Contains(t, prompt, `{"ideas":[]}`)
	assert.Contains(t, prompt, "feasibility_score:")
	assert.Contains(t, prompt, "fit_score:")
	assert.Contains(t, prompt, "novelty_score:")
	assert.Contains(t, prompt, "Already Active Ideas (do not repeat or lightly paraphrase):")
	assert.Contains(t, prompt, "UPS Runtime Chart: Plot weekly battery load and runtime.")
	assert.Contains(t, sig, "i:44")
	assert.NotEqual(t, sigWithoutActive, sig)
}

func TestPersistCuratedIdeas_QualityFloor(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	ctx := t.Context()
	now := time.Now().UTC()

	candidates := []curatedIdeaCandidate{
		{Title: "Low Feasibility", Summary: "Should be dropped", FeasibilityScore: 0.49, FitScore: 0.9, NoveltyScore: 0.8},
		{Title: "Low Fit", Summary: "Should be dropped", FeasibilityScore: 0.9, FitScore: 0.64, NoveltyScore: 0.8},
		{Title: "Low Novelty", Summary: "Should be dropped", FeasibilityScore: 0.9, FitScore: 0.8, NoveltyScore: 0.64},
		{Title: "Negative Fit", Summary: "Should be dropped after clamp", FeasibilityScore: 0.8, FitScore: -0.2, NoveltyScore: 0.8},
		{Title: "Negative Novelty", Summary: "Should be dropped after clamp", FeasibilityScore: 0.8, FitScore: 0.8, NoveltyScore: -0.1},
		{Title: "Boundary Pass", Summary: "Exact threshold passes", FeasibilityScore: 0.5, FitScore: 0.65, NoveltyScore: 0.65},
		{Title: "High Signal", Summary: "Strong candidate", FeasibilityScore: 0.9, FitScore: 0.85, NoveltyScore: 0.8},
	}

	stored := persistCuratedIdeas(ctx, s, "aerial", now, candidates)
	require.Equal(t, 2, stored)

	active, err := s.ListActiveCuratedIdeas(ctx, "aerial", 10)
	require.NoError(t, err)
	require.Len(t, active, 2)
	titles := []string{active[0].Title, active[1].Title}
	assert.ElementsMatch(t, []string{"Boundary Pass", "High Signal"}, titles)
}

func TestCovenDreamer_Version0VsVersion2ReplayAndRateLimits(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	ctx := t.Context()

	// Seed entity, recent turn, and fact so all v2 passes invoke the LLM.
	require.NoError(t, s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{{CanonicalName: "Router", Kind: "device", Summary: "Home router"}},
	}))
	_, err := db.ExecContext(ctx,
		`INSERT INTO messages (id, thread_id, agent, content, response_text, status, is_admin, created_at, updated_at)
		 VALUES ('m-v2-1', 'th-v2-1', 'aerial', 'Check router status', 'Router is online.', 'COMPLETED', true, NOW(), NOW())`)
	require.NoError(t, err)

	var failRL atomic.Bool
	var keys []string
	worker := NewWorker(WorkerConfig{
		Store:           s,
		Ollama:          &MockOllamaClient{embedding: testEmbeddingAt(1, 1)},
		Publisher:       &mockSkillPublisher{prNum: 1},
		CustomSkillsDir: t.TempDir(),
		LLMClient: func(ctx context.Context, _ string) (string, error) {
			key := eriwire.LLMKeyFrom(ctx)
			keys = append(keys, key)
			if failRL.Load() {
				return "", fmt.Errorf("quota: %w", eriwire.ErrRateLimited)
			}
			return `{}`, nil
		},
	})
	dreamer := NewCovenDreamer(worker)

	// Version 0: must NOT invoke any of the 4 new passes (replay-safe for in-flight v0 invocations).
	h0 := restatetest.NewObjectHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	require.NoError(t, dreamer.Dream(h0.ObjCtx, DreamRequest{Version: 0}))
	for _, k := range keys {
		require.False(t, strings.HasPrefix(k, "coven:entities:"), "v0 must not run consolidate-entities")
		require.False(t, strings.HasPrefix(k, "coven:alignment:"), "v0 must not run alignment-reflection")
		require.False(t, strings.HasPrefix(k, "coven:ideas:"), "v0 must not run curate-ideas")
	}

	// Version 2 with 429: advances EntitiesRLAttempt, AlignmentRLAttempt, IdeasRLAttempt independently.
	keys = nil
	failRL.Store(true)
	h2 := restatetest.NewObjectHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	require.NoError(t, dreamer.Dream(h2.ObjCtx, DreamRequest{Version: 2}))
	gotState, ok := h2.State(dreamAttemptStateKey)
	require.True(t, ok)
	require.Equal(t, dreamAttemptState{
		EntitiesRLAttempt:  1,
		AlignmentRLAttempt: 1,
		IdeasRLAttempt:     1,
	}, gotState)

	// Next Version 2 cycle without 429: uses :a2 suffix on all 3 new LLM passes.
	keys = nil
	failRL.Store(false)
	h2Next := restatetest.NewObjectHarness(t, "aerial",
		restatetest.WithKeepTerminalOnly(),
		restatetest.WithInitialState(dreamAttemptStateKey, gotState),
	)
	require.NoError(t, dreamer.Dream(h2Next.ObjCtx, DreamRequest{Version: 2}))
	var sawEntities, sawAlignment, sawIdeas bool
	for _, k := range keys {
		switch {
		case strings.HasPrefix(k, "coven:entities:") && strings.HasSuffix(k, ":a2"):
			sawEntities = true
		case strings.HasPrefix(k, "coven:alignment:") && strings.HasSuffix(k, ":a2"):
			sawAlignment = true
		case strings.HasPrefix(k, "coven:ideas:") && strings.HasSuffix(k, ":a2"):
			sawIdeas = true
		}
	}
	assert.True(t, sawEntities, "expected entities :a2 key")
	assert.True(t, sawAlignment, "expected alignment :a2 key")
	assert.True(t, sawIdeas, "expected ideas :a2 key")
}

func TestGitHubSkillPublisher_DeleteSkillUsesNullSHAAndAuditBranch(t *testing.T) {
	t.Parallel()

	var treePayload map[string]any
	var createdRef string
	var prHead string
	var brainRegistered bool

	mux := http.NewServeMux()
	mux.HandleFunc("/repos/azylman/aerial-config/pulls", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			// An open update/coven-skills-* PR must NOT block chore/coven-skill-audit-* retirement PRs.
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[{"number":50,"head":{"ref":"update/coven-skills-123"}}]`))
			return
		}
		var req ghCreatePRRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		prHead = req.Head
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"number":99,"node_id":"PR_99"}`))
	})
	mux.HandleFunc("/repos/azylman/aerial-config/git/ref/heads/main", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ref":"refs/heads/main","object":{"sha":"mainsha","type":"commit"}}`))
	})
	mux.HandleFunc("/repos/azylman/aerial-config/git/commits/mainsha", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sha":"mainsha","tree":{"sha":"basetreesha"}}`))
	})
	mux.HandleFunc("/repos/azylman/aerial-config/git/trees", func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, json.NewDecoder(r.Body).Decode(&treePayload))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sha":"newtreesha"}`))
	})
	mux.HandleFunc("/repos/azylman/aerial-config/git/commits", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sha":"newcommitsha"}`))
	})
	mux.HandleFunc("/repos/azylman/aerial-config/git/refs", func(w http.ResponseWriter, r *http.Request) {
		var req ghCreateRefRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		createdRef = req.Ref
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ref":"` + req.Ref + `"}`))
	})
	mux.HandleFunc("/brain/register", func(w http.ResponseWriter, _ *http.Request) {
		brainRegistered = true
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/discord/message", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	ts := httptest.NewServer(mux)
	defer ts.Close()

	pub := NewGitHubSkillPublisher(GitHubSkillPublisherConfig{
		Token:           "test-token",
		Owner:           "azylman",
		Repo:            "aerial-config",
		BaseURL:         ts.URL,
		PRRegisterURL:   ts.URL + "/brain/register",
		EriURL:          ts.URL,
		SystemChannelID: "sys-chan",
		HTTPClient:      ts.Client(),
		Now:             func() time.Time { return time.Unix(1700000000, 0) },
	})

	prNum, err := pub.PublishSkillChanges(t.Context(), []SkillFileChange{
		{
			RelPath:       "custom-skills/discord/stale-helper/SKILL.md",
			Action:        actionDelete,
			SkillName:     "stale-helper",
			CommitSummary: "retire unused skill stale-helper",
			RequireReview: false, // Even if false, DELETE must force RequireReview: true
		},
	})
	require.NoError(t, err)
	require.Equal(t, 99, prNum)
	require.Equal(t, "refs/heads/chore/coven-skill-audit-1700000000", createdRef)
	require.Equal(t, "chore/coven-skill-audit-1700000000", prHead)
	require.False(t, brainRegistered, "retirement PR must never register for auto-merge")

	treeList, ok := treePayload["tree"].([]any)
	require.True(t, ok)
	require.Len(t, treeList, 1)
	entry, ok := treeList[0].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "custom-skills/discord/stale-helper/SKILL.md", entry["path"])
	_, hasSHA := entry["sha"]
	require.True(t, hasSHA, "DELETE tree entry must explicitly include sha key")
	require.Nil(t, entry["sha"], "DELETE tree entry sha must be null")
	_, hasContent := entry["content"]
	require.False(t, hasContent, "DELETE tree entry must omit content")
}

func TestDreamPasses_InvalidInputsAndClosedStore(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	okLLM := func(_ context.Context, _ string) (string, error) { return `{}`, nil }
	badJSONLLM := func(_ context.Context, _ string) (string, error) { return `not json`, nil }
	brokenJSONLLM := func(_ context.Context, _ string) (string, error) { return `{invalid`, nil }
	errLLM := func(_ context.Context, _ string) (string, error) { return "", fmt.Errorf("upstream boom") }

	// Nil dependency guards.
	_, err := ConsolidateEntities(ctx, nil, okLLM)
	require.Error(t, err)
	_, err = RunAlignmentReflection(ctx, nil, okLLM, "aerial", time.Time{})
	require.Error(t, err)
	_, err = AuditSkillCalibrations(ctx, nil, nil, "", "aerial", time.Time{})
	require.Error(t, err)
	_, err = CurateDailyIdeas(ctx, nil, okLLM, "aerial", time.Time{})
	require.Error(t, err)

	// Empty DB returns 0, nil for all 4 passes.
	n, err := ConsolidateEntities(ctx, s, okLLM)
	require.NoError(t, err)
	require.Zero(t, n)
	n, err = RunAlignmentReflection(ctx, s, okLLM, "aerial", time.Time{})
	require.NoError(t, err)
	require.Zero(t, n)
	n, err = AuditSkillCalibrations(ctx, s, nil, "", "aerial", time.Time{})
	require.NoError(t, err)
	require.Zero(t, n)
	n, err = CurateDailyIdeas(ctx, s, okLLM, "aerial", time.Time{})
	require.NoError(t, err)
	require.Zero(t, n)

	// Seed minimal data to exercise LLM error and malformed JSON branches.
	require.NoError(t, s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{{CanonicalName: "HostA", Kind: "host", Summary: strings.Repeat("x", 200)}},
	}))
	_, err = s.UpsertAlignmentRepair(ctx, "aerial", "Keep answers crisp", "th-1")
	require.NoError(t, err)

	for _, llm := range []LLMClientFunc{badJSONLLM, brokenJSONLLM} {
		n, err = ConsolidateEntities(ctx, s, llm)
		require.NoError(t, err)
		require.Zero(t, n)
		n, err = RunAlignmentReflection(ctx, s, llm, "aerial", time.Now().UTC())
		require.NoError(t, err)
		require.Zero(t, n)
		n, err = CurateDailyIdeas(ctx, s, llm, "aerial", time.Now().UTC())
		require.NoError(t, err)
		require.Zero(t, n)
	}

	_, err = ConsolidateEntities(ctx, s, errLLM)
	require.Error(t, err)
	_, err = RunAlignmentReflection(ctx, s, errLLM, "aerial", time.Now().UTC())
	require.Error(t, err)
	_, err = CurateDailyIdeas(ctx, s, errLLM, "aerial", time.Now().UTC())
	require.Error(t, err)

	// Helper edge cases.
	assert.True(t, shouldRetireSkill(store.SkillCalibrationStats{ActivationCount: 2, FrictionCount: 2}))
	assert.False(t, shouldRetireSkill(store.SkillCalibrationStats{ActivationCount: 4, FrictionCount: 1}))

	// Exercise skipped items in entity consolidation, alignment reflection, and ideas persistence.
	noopEntityLLM := func(_ context.Context, _ string) (string, error) {
		return `{"merges":[{"keep_id":0,"drop_id":1},{"keep_id":9999,"drop_id":8888}],"prune_aliases":[{"entity_id":0,"alias":""},{"entity_id":9999,"alias":"bro"}]}`, nil
	}
	n, err = ConsolidateEntities(ctx, s, noopEntityLLM)
	require.NoError(t, err)
	require.Zero(t, n)

	skipAlignLLM := func(_ context.Context, _ string) (string, error) {
		return `{"open_repairs":[{"summary":"   "}],"resolve_repair_ids":[0,999999],"synthesis":""}`, nil
	}
	n, err = RunAlignmentReflection(ctx, s, skipAlignLLM, "aerial", time.Now().UTC())
	require.NoError(t, err)
	require.Equal(t, 1, n)

	skipIdeasLLM := func(_ context.Context, _ string) (string, error) {
		return `{"ideas":[{"title":"   ","summary":"empty title"},{"title":"Valid","summary":"   "}]}`, nil
	}
	n, err = CurateDailyIdeas(ctx, s, skipIdeasLLM, "aerial", time.Now().UTC())
	require.NoError(t, err)
	require.Zero(t, n)

	// Exercise publisher error in AuditSkillCalibrations.
	skillsDir := t.TempDir()
	errDir := filepath.Join(skillsDir, "discord", "err-skill")
	require.NoError(t, os.MkdirAll(errDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(errDir, "SKILL.md"), []byte("---\nname: err-skill\ndescription: Failing publish skill.\n---\n\n# Err Skill\n"), 0o644))
	errRecID, err := s.RecordSkillCalibration(ctx, store.SkillCalibrationRecord{Agent: "aerial", SkillName: "err-skill", PRNumber: 12, Action: "CREATE"})
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `UPDATE skill_calibration_records SET created_at = NOW() - INTERVAL '20 days' WHERE id = $1`, errRecID)
	require.NoError(t, err)
	_, err = AuditSkillCalibrations(ctx, s, &mockSkillPublisher{err: fmt.Errorf("gh down")}, skillsDir, "aerial", time.Now().UTC())
	require.Error(t, err)

	// Exercise nil worker guard in CovenDreamer v2 passes.
	hNil := restatetest.NewObjectHarness(t, "aerial", restatetest.WithKeepTerminalOnly())
	require.NoError(t, NewCovenDreamer(nil).Dream(hNil.ObjCtx, DreamRequest{Version: 2}))

	// Exercise missing customSkillsDir, nil publisher, and skipped-PR (prNum==0) paths in AuditSkillCalibrations:
	// none of them may mark a pending retirement record as retired.
	audited, err := AuditSkillCalibrations(ctx, s, &mockSkillPublisher{prNum: 88}, filepath.Join(t.TempDir(), "does-not-exist"), "aerial", time.Now().UTC())
	require.NoError(t, err)
	require.Zero(t, audited)
	audited, err = AuditSkillCalibrations(ctx, s, nil, skillsDir, "aerial", time.Now().UTC())
	require.NoError(t, err)
	require.Zero(t, audited)
	audited, err = AuditSkillCalibrations(ctx, s, &mockSkillPublisher{prNum: 0}, skillsDir, "aerial", time.Now().UTC())
	require.NoError(t, err)
	require.Zero(t, audited)
	var errRecStatus string
	var errRecAuditPR int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT status, audit_pr_number FROM skill_calibration_records WHERE id = $1`, errRecID).Scan(&errRecStatus, &errRecAuditPR))
	assert.Equal(t, "monitoring", errRecStatus)
	assert.Zero(t, errRecAuditPR)
	for i := range 26 {
		require.NoError(t, s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
			Entities: []store.EntityUpsertInput{{CanonicalName: fmt.Sprintf("Node-%02d", i), Kind: "device", Summary: "cap test"}},
		}))
	}
	_, err = CurateDailyIdeas(ctx, s, okLLM, "aerial", time.Now().UTC())
	require.NoError(t, err)

	// Closed DB errors.
	require.NoError(t, db.Close())
	_, err = ConsolidateEntities(ctx, s, okLLM)
	require.Error(t, err)
	_, err = RunAlignmentReflection(ctx, s, okLLM, "aerial", time.Now().UTC())
	require.Error(t, err)
	_, err = AuditSkillCalibrations(ctx, s, nil, "", "aerial", time.Now().UTC())
	require.Error(t, err)
	_, err = CurateDailyIdeas(ctx, s, okLLM, "aerial", time.Now().UTC())
	require.Error(t, err)
	assert.Zero(t, applyEntityConsolidationPlan(ctx, s,
		[]store.EntityConsolidationItem{{ID: 1}, {ID: 2}},
		&entityConsolidationResponse{
			Merges:       []entityMergeAction{{KeepID: 1, DropID: 2}},
			PruneAliases: []entityAliasPruneAction{{EntityID: 1, Alias: "bro"}},
		},
	))
	assert.Zero(t, persistCuratedIdeas(ctx, s, "aerial", time.Now().UTC(), []curatedIdeaCandidate{{Title: "T", Summary: "S", FeasibilityScore: 0.8, FitScore: 0.8, NoveltyScore: 0.8}}))
}
