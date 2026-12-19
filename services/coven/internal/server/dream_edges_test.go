package server

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/services/coven/internal/store"
)

type edgeMergeCall struct {
	keepID      int64
	dropIDs     []int64
	mergedNotes string
}

type mockEdgeStore struct {
	store.Store

	snap            *store.EntityGraphSnapshot
	snapErr         error
	mergeErr        error
	mergeLog        []edgeMergeCall
	deleteErr       error
	deleteLog       [][]int64
	watermarkAt     *time.Time
	watermarkRead   int
	watermarkErr    error
	watermarkWrites int
	watermarkMaxID  int64
}

func (m *mockEdgeStore) GetConversationFactWatermark(_ context.Context, _ string, _ ...string) (int64, *time.Time, error) {
	m.watermarkRead++
	if m.watermarkErr != nil {
		return 0, nil, m.watermarkErr
	}
	return m.watermarkMaxID, m.watermarkAt, nil
}

func (m *mockEdgeStore) UpdateConversationFactWatermark(_ context.Context, _ string, maxRowID int64, _ ...string) error {
	m.watermarkWrites++
	m.watermarkMaxID = maxRowID
	now := time.Now().UTC()
	m.watermarkAt = &now
	return nil
}

func (m *mockEdgeStore) GetEntityGraphSnapshot(_ context.Context) (*store.EntityGraphSnapshot, error) {
	if m.snapErr != nil {
		return nil, m.snapErr
	}
	return m.snap, nil
}

func (m *mockEdgeStore) MergeDuplicateEntityEdges(_ context.Context, keepID int64, dropIDs []int64, mergedNotes string) error {
	if m.mergeErr != nil {
		return m.mergeErr
	}
	cp := make([]int64, len(dropIDs))
	copy(cp, dropIDs)
	m.mergeLog = append(m.mergeLog, edgeMergeCall{
		keepID:      keepID,
		dropIDs:     cp,
		mergedNotes: mergedNotes,
	})
	return nil
}

func (m *mockEdgeStore) DeleteEntityEdges(_ context.Context, edgeIDs []int64) error {
	if m.deleteErr != nil {
		return m.deleteErr
	}
	cp := make([]int64, len(edgeIDs))
	copy(cp, edgeIDs)
	m.deleteLog = append(m.deleteLog, cp)
	return nil
}

type mockEdgeOllama struct {
	store.OllamaClient

	vectors map[string][]float32
	errOn   string
	calls   []string
}

func (m *mockEdgeOllama) GenerateEmbedding(_ context.Context, text string, _ bool, _ int) ([]float32, error) {
	m.calls = append(m.calls, text)
	if m.errOn != "" && text == m.errOn {
		return nil, errors.New("embedding failed")
	}
	if v, ok := m.vectors[text]; ok {
		return v, nil
	}
	return []float32{0, 0, 1}, nil
}

func vecAtAngle(deg float64) []float32 {
	rad := deg * math.Pi / 180.0
	return []float32{float32(math.Cos(rad)), float32(math.Sin(rad)), 0}
}

func TestConsolidateEntityEdges_MultiClusterAndCompleteLinkage(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	st := &mockEdgeStore{
		snap: &store.EntityGraphSnapshot{
			Edges: []store.EntityEdge{
				// Undirected pair (1 <-> 2): two distinct clusters + complete-linkage boundary.
				// "friend" (0 deg) and "close friend" (15 deg): cos(15) ~ 0.966 >= 0.75 -> cluster 1.
				// "acquaintance" (45 deg): cos(30 from 15deg) ~ 0.866 >= 0.75, BUT cos(45 from 0deg) ~ 0.707 < 0.75!
				// Complete-linkage must NOT merge "acquaintance" into {"friend", "close friend"}.
				{ID: 10, SourceEntityID: 1, TargetEntityID: 2, Relation: "friend", Notes: "from #lounge", UpdatedAt: now},
				{ID: 11, SourceEntityID: 1, TargetEntityID: 2, Relation: "close_friend", Notes: "co-worker", UpdatedAt: now.Add(-time.Hour)},
				{ID: 12, SourceEntityID: 1, TargetEntityID: 2, Relation: "acquaintance", Notes: "met once", UpdatedAt: now.Add(-2 * time.Hour)},
				// Second cluster on same pair (1 <-> 2): "collaborator" (120 deg) and "collaborates with" (125 deg) -> cluster 2.
				{ID: 13, SourceEntityID: 1, TargetEntityID: 2, Relation: "collaborator", Notes: "repo A", UpdatedAt: now},
				{ID: 14, SourceEntityID: 1, TargetEntityID: 2, Relation: "collaborates_with", Notes: "repo B", UpdatedAt: now.Add(-time.Hour)},
				// Reverse direction (2 -> 1): exact same relation must merge into (1 -> 2) survivor with merged notes.
				{ID: 15, SourceEntityID: 2, TargetEntityID: 1, Relation: "friend", Notes: "reverse", UpdatedAt: now},
				// Different entity pair (2 -> 3): single edge, must never merge with (1 <-> 2).
				{ID: 16, SourceEntityID: 2, TargetEntityID: 3, Relation: "friend", Notes: "other pair", UpdatedAt: now},
			},
		},
	}
	ollama := &mockEdgeOllama{
		vectors: map[string][]float32{
			"friend":            vecAtAngle(0),
			"close friend":      vecAtAngle(15),
			"acquaintance":      vecAtAngle(45),
			"collaborator":      vecAtAngle(120),
			"collaborates with": vecAtAngle(125),
		},
	}

	dropped, err := ConsolidateEntityEdges(t.Context(), st, ollama, nil)
	require.NoError(t, err)
	assert.Equal(t, 3, dropped)
	require.Len(t, st.mergeLog, 2)

	assert.Equal(t, int64(10), st.mergeLog[0].keepID)
	assert.Equal(t, []int64{15, 11}, st.mergeLog[0].dropIDs)
	assert.Equal(t, "from #lounge; reverse; co-worker", st.mergeLog[0].mergedNotes)

	assert.Equal(t, int64(13), st.mergeLog[1].keepID)
	assert.Equal(t, []int64{14}, st.mergeLog[1].dropIDs)
	assert.Equal(t, "repo A; repo B", st.mergeLog[1].mergedNotes)

	// Each unique relation in multi-edge pairs is embedded once (5 unique relations).
	assert.Len(t, ollama.calls, 5)
}

func TestConsolidateEntityEdges_ReciprocalExactRelationWithoutEmbeddings(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	st := &mockEdgeStore{
		snap: &store.EntityGraphSnapshot{
			Edges: []store.EntityEdge{
				{ID: 1, SourceEntityID: 1, TargetEntityID: 2, Relation: "friend_of", Notes: "A knows B", UpdatedAt: now},
				{ID: 2, SourceEntityID: 2, TargetEntityID: 1, Relation: "FRIEND_OF", Notes: "B knows A", UpdatedAt: now.Add(-time.Minute)},
				{ID: 3, SourceEntityID: 2, TargetEntityID: 3, Relation: "friend_of", Notes: "unrelated", UpdatedAt: now},
			},
		},
	}
	ollama := &mockEdgeOllama{
		vectors: map[string][]float32{
			"friend of": {},
		},
	}

	dropped, err := ConsolidateEntityEdges(t.Context(), st, ollama, nil)
	require.NoError(t, err)
	assert.Equal(t, 1, dropped)
	require.Len(t, st.mergeLog, 1)
	assert.Equal(t, int64(1), st.mergeLog[0].keepID)
	assert.Equal(t, []int64{2}, st.mergeLog[0].dropIDs)
	assert.Equal(t, "A knows B; B knows A", st.mergeLog[0].mergedNotes)
}

func TestConsolidateEntityEdges_SurvivorTieBreaking(t *testing.T) {
	t.Parallel()

	t1 := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name       string
		edges      []store.EntityEdge
		wantKeepID int64
		wantDropID int64
	}{
		{
			name: "highest global frequency wins",
			edges: []store.EntityEdge{
				{ID: 1, SourceEntityID: 1, TargetEntityID: 2, Relation: "pal", UpdatedAt: t2},
				{ID: 2, SourceEntityID: 1, TargetEntityID: 2, Relation: "friend_of", UpdatedAt: t1},
				// Extra global occurrence of "friend_of" on another pair boosts its frequency to 2.
				{ID: 3, SourceEntityID: 3, TargetEntityID: 4, Relation: "FRIEND_OF", UpdatedAt: t1},
			},
			wantKeepID: 2,
			wantDropID: 1,
		},
		{
			name: "shortest trimmed relation wins on frequency tie",
			edges: []store.EntityEdge{
				{ID: 1, SourceEntityID: 1, TargetEntityID: 2, Relation: "close_friend", UpdatedAt: t2},
				{ID: 2, SourceEntityID: 1, TargetEntityID: 2, Relation: "friend", UpdatedAt: t1},
			},
			wantKeepID: 2,
			wantDropID: 1,
		},
		{
			name: "newest updated_at wins on frequency and length tie",
			edges: []store.EntityEdge{
				{ID: 1, SourceEntityID: 1, TargetEntityID: 2, Relation: "peer_a", UpdatedAt: t1},
				{ID: 2, SourceEntityID: 1, TargetEntityID: 2, Relation: "peer_b", UpdatedAt: t2},
			},
			wantKeepID: 2,
			wantDropID: 1,
		},
		{
			name: "lowest ID wins when frequency length and updated_at tie",
			edges: []store.EntityEdge{
				{ID: 20, SourceEntityID: 1, TargetEntityID: 2, Relation: "peer_a", UpdatedAt: t2},
				{ID: 5, SourceEntityID: 1, TargetEntityID: 2, Relation: "peer_b", UpdatedAt: t2},
			},
			wantKeepID: 5,
			wantDropID: 20,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := &mockEdgeStore{snap: &store.EntityGraphSnapshot{Edges: tc.edges}}
			ollama := &mockEdgeOllama{
				vectors: map[string][]float32{
					"pal":          vecAtAngle(0),
					"friend of":    vecAtAngle(5),
					"close friend": vecAtAngle(5),
					"friend":       vecAtAngle(0),
					"peer a":       vecAtAngle(0),
					"peer b":       vecAtAngle(5),
				},
			}
			dropped, err := ConsolidateEntityEdges(t.Context(), st, ollama, nil)
			require.NoError(t, err)
			assert.Equal(t, 1, dropped)
			require.Len(t, st.mergeLog, 1)
			assert.Equal(t, tc.wantKeepID, st.mergeLog[0].keepID)
			assert.Equal(t, []int64{tc.wantDropID}, st.mergeLog[0].dropIDs)
		})
	}
}

func TestConsolidateEntityEdges_NoteDeduplication(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	st := &mockEdgeStore{
		snap: &store.EntityGraphSnapshot{
			Edges: []store.EntityEdge{
				{ID: 1, SourceEntityID: 1, TargetEntityID: 2, Relation: "friend", Notes: "Close peer in #lounge", UpdatedAt: now},
				{ID: 2, SourceEntityID: 1, TargetEntityID: 2, Relation: "friend_of", Notes: "  close peer in #lounge  ", UpdatedAt: now},
				{ID: 3, SourceEntityID: 1, TargetEntityID: 2, Relation: "close_friend", Notes: "#lounge", UpdatedAt: now},
				{ID: 4, SourceEntityID: 1, TargetEntityID: 2, Relation: "best_friend", Notes: "Also in #banana-stand", UpdatedAt: now},
				{ID: 5, SourceEntityID: 1, TargetEntityID: 2, Relation: "good_friend", Notes: "   ", UpdatedAt: now},
			},
		},
	}
	ollama := &mockEdgeOllama{
		vectors: map[string][]float32{
			"friend":       vecAtAngle(0),
			"friend of":    vecAtAngle(1),
			"close friend": vecAtAngle(2),
			"best friend":  vecAtAngle(3),
			"good friend":  vecAtAngle(4),
		},
	}

	dropped, err := ConsolidateEntityEdges(t.Context(), st, ollama, nil)
	require.NoError(t, err)
	assert.Equal(t, 4, dropped)
	require.Len(t, st.mergeLog, 1)
	assert.Equal(t, "Close peer in #lounge; Also in #banana-stand", st.mergeLog[0].mergedNotes)
}

func TestConsolidateEntityEdges_EmptyAndErrorPaths(t *testing.T) {
	t.Parallel()

	t.Run("nil store or client", func(t *testing.T) {
		t.Parallel()
		n, err := ConsolidateEntityEdges(t.Context(), nil, &mockEdgeOllama{}, nil)
		require.NoError(t, err)
		assert.Equal(t, 0, n)

		n, err = ConsolidateEntityEdges(t.Context(), &mockEdgeStore{}, nil, nil)
		require.NoError(t, err)
		assert.Equal(t, 0, n)
	})

	t.Run("single edge per pair skips embeddings", func(t *testing.T) {
		t.Parallel()
		st := &mockEdgeStore{
			snap: &store.EntityGraphSnapshot{
				Edges: []store.EntityEdge{
					{ID: 1, SourceEntityID: 1, TargetEntityID: 2, Relation: "friend"},
					{ID: 2, SourceEntityID: 2, TargetEntityID: 3, Relation: "peer"},
				},
			},
		}
		ollama := &mockEdgeOllama{}
		n, err := ConsolidateEntityEdges(t.Context(), st, ollama, nil)
		require.NoError(t, err)
		assert.Equal(t, 0, n)
		assert.Empty(t, ollama.calls)
	})

	t.Run("snapshot error", func(t *testing.T) {
		t.Parallel()
		st := &mockEdgeStore{snapErr: errors.New("db down")}
		_, err := ConsolidateEntityEdges(t.Context(), st, &mockEdgeOllama{}, nil)
		require.Error(t, err)
		assert.ErrorContains(t, err, "db down")
	})

	t.Run("embedding error", func(t *testing.T) {
		t.Parallel()
		st := &mockEdgeStore{
			snap: &store.EntityGraphSnapshot{
				Edges: []store.EntityEdge{
					{ID: 1, SourceEntityID: 1, TargetEntityID: 2, Relation: "friend"},
					{ID: 2, SourceEntityID: 1, TargetEntityID: 2, Relation: "peer"},
				},
			},
		}
		ollama := &mockEdgeOllama{errOn: "peer"}
		_, err := ConsolidateEntityEdges(t.Context(), st, ollama, nil)
		require.Error(t, err)
		assert.ErrorContains(t, err, "embedding failed")
	})

	t.Run("merge error", func(t *testing.T) {
		t.Parallel()
		st := &mockEdgeStore{
			snap: &store.EntityGraphSnapshot{
				Edges: []store.EntityEdge{
					{ID: 1, SourceEntityID: 1, TargetEntityID: 2, Relation: "friend"},
					{ID: 2, SourceEntityID: 1, TargetEntityID: 2, Relation: "friend_of"},
				},
			},
			mergeErr: errors.New("merge failed"),
		}
		ollama := &mockEdgeOllama{
			vectors: map[string][]float32{
				"friend":    vecAtAngle(0),
				"friend of": vecAtAngle(5),
			},
		}
		_, err := ConsolidateEntityEdges(t.Context(), st, ollama, nil)
		require.Error(t, err)
		assert.ErrorContains(t, err, "merge failed")
	})
}

func TestConsolidateEntityEdges_MultiPassConvergenceAndThreshold(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	st := &mockEdgeStore{
		snap: &store.EntityGraphSnapshot{
			Edges: []store.EntityEdge{
				// Pair (1 -> 2): complete-linkage blocks Edge 3 (-30 deg) from {Edge 1 (0 deg), Edge 2 (+30 deg)}
				// on pass 1 because cos(60) = 0.50 < 0.75. After Edge 2 merges into Edge 1 on pass 1,
				// pass 2 merges Edge 3 into Edge 1 (cos(30) = 0.866 >= 0.75) and carries forward pass 1's notes.
				{ID: 1, SourceEntityID: 1, TargetEntityID: 2, Relation: "friend", Notes: "note A", UpdatedAt: now},
				{ID: 2, SourceEntityID: 1, TargetEntityID: 2, Relation: "close_friend", Notes: "note B", UpdatedAt: now.Add(-time.Hour)},
				{ID: 3, SourceEntityID: 1, TargetEntityID: 2, Relation: "good_friend", Notes: "note C", UpdatedAt: now.Add(-2 * time.Hour)},
				// Pair (3 -> 4): verifies 0.75 threshold (cos(40) ~ 0.766 >= 0.75 merges; cos(45) ~ 0.707 < 0.75 does not).
				{ID: 4, SourceEntityID: 3, TargetEntityID: 4, Relation: "mentor", Notes: "m1", UpdatedAt: now},
				{ID: 5, SourceEntityID: 3, TargetEntityID: 4, Relation: "advisor", Notes: "m2", UpdatedAt: now.Add(-time.Hour)},
				{ID: 6, SourceEntityID: 3, TargetEntityID: 4, Relation: "neighbor", Notes: "m3", UpdatedAt: now.Add(-2 * time.Hour)},
			},
		},
	}
	ollama := &mockEdgeOllama{
		vectors: map[string][]float32{
			"friend":       vecAtAngle(0),
			"close friend": vecAtAngle(30),
			"good friend":  vecAtAngle(-30),
			"mentor":       vecAtAngle(0),
			"advisor":      vecAtAngle(40),
			"neighbor":     vecAtAngle(45),
		},
	}

	dropped, err := ConsolidateEntityEdges(t.Context(), st, ollama, nil)
	require.NoError(t, err)
	assert.Equal(t, 3, dropped)
	require.Len(t, st.mergeLog, 3)

	// Pass 1 on (1 -> 2): good_friend (len 11) sorts before close_friend (len 12), so pass 1 merges 3 into 1.
	assert.Equal(t, int64(1), st.mergeLog[0].keepID)
	assert.Equal(t, []int64{3}, st.mergeLog[0].dropIDs)
	assert.Equal(t, "note A; note C", st.mergeLog[0].mergedNotes)

	// Pass 2 on (1 -> 2): merges 2 into 1 with combined notes from pass 1.
	assert.Equal(t, int64(1), st.mergeLog[1].keepID)
	assert.Equal(t, []int64{2}, st.mergeLog[1].dropIDs)
	assert.Equal(t, "note A; note C; note B", st.mergeLog[1].mergedNotes)

	// Pair (3 -> 4): merges 5 into 4 at 0.766 >= 0.75, leaving 6 untouched.
	assert.Equal(t, int64(4), st.mergeLog[2].keepID)
	assert.Equal(t, []int64{5}, st.mergeLog[2].dropIDs)
	assert.Equal(t, "m1; m2", st.mergeLog[2].mergedNotes)
}

func TestConsolidateEntityEdges_LLMCleanupAndGuardrails(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	st := &mockEdgeStore{
		snap: &store.EntityGraphSnapshot{
			Entities: []store.EntityGraphNode{
				{ID: 1, CanonicalName: "Alpha", Kind: "person", Summary: "Primary user"},
				{ID: 2, CanonicalName: "Beta", Kind: "person", Summary: "Engineering peer"},
				{ID: 3, CanonicalName: "Gamma", Kind: "organization", Summary: "Workplace"},
				{ID: 4, CanonicalName: "Delta", Kind: "place", Summary: "City"},
				{ID: 5, CanonicalName: "Epsilon", Kind: "person", Summary: "Skipped pair src"},
				{ID: 6, CanonicalName: "Zeta", Kind: "person", Summary: "Skipped pair dst"},
			},
			Edges: []store.EntityEdge{
				// Candidate undirected pair (1 <-> 2): 3 distinct embeddings across both directions so deterministic pass leaves all 3.
				{ID: 10, SourceEntityID: 1, TargetEntityID: 2, Relation: "mentor", Notes: "from channel", UpdatedAt: now},
				{ID: 11, SourceEntityID: 2, TargetEntityID: 1, Relation: "mentored_by", Notes: "weekly 1:1", UpdatedAt: now},
				{ID: 12, SourceEntityID: 1, TargetEntityID: 2, Relation: "household_member", Notes: "bogus", UpdatedAt: now},
				// Candidate undirected pair (3 <-> 4): 3 edges; LLM will try to delete ALL 3, last one must be protected.
				{ID: 20, SourceEntityID: 3, TargetEntityID: 4, Relation: "located_in", Notes: "hq", UpdatedAt: now},
				{ID: 21, SourceEntityID: 4, TargetEntityID: 3, Relation: "bogus_a", Notes: "noise", UpdatedAt: now},
				{ID: 22, SourceEntityID: 3, TargetEntityID: 4, Relation: "bogus_b", Notes: "noise", UpdatedAt: now},
				// Non-candidate undirected pair (5 <-> 6): only 2 edges, must not appear in LLM prompt.
				{ID: 30, SourceEntityID: 5, TargetEntityID: 6, Relation: "knows", Notes: "ok", UpdatedAt: now},
				{ID: 31, SourceEntityID: 6, TargetEntityID: 5, Relation: "follows", Notes: "ok", UpdatedAt: now},
			},
		},
	}
	ollama := &mockEdgeOllama{
		vectors: map[string][]float32{
			"mentor":           vecAtAngle(0),
			"mentored by":      vecAtAngle(90),
			"household member": vecAtAngle(180),
			"located in":       vecAtAngle(0),
			"bogus a":          vecAtAngle(90),
			"bogus b":          vecAtAngle(180),
			"knows":            vecAtAngle(0),
			"follows":          vecAtAngle(90),
		},
	}

	var gotKey string
	var gotPrompt string
	llm := func(ctx context.Context, prompt string) (string, error) {
		gotKey = eriwire.LLMKeyFrom(ctx)
		gotPrompt = prompt
		return "```json\n" + `{
			"merges": [
				{"keep_id": 10, "drop_ids": [11, 20], "reason": "11 is inverse on same undirected pair, 20 is cross-pair and must be ignored"},
				{"keep_id": 999, "drop_ids": [12], "reason": "unknown keep_id ignored"}
			],
			"deletes": [
				{"edge_id": 10, "reason": "keep_id must not be deleted"},
				{"edge_id": 12, "reason": "bogus household edge"},
				{"edge_id": 21, "reason": "bogus_a"},
				{"edge_id": 22, "reason": "bogus_b"},
				{"edge_id": 20, "reason": "last remaining edge on pair 3<->4 must be protected"},
				{"edge_id": 30, "reason": "non-candidate pair edge must be ignored"}
			]
		}` + "\n```", nil
	}

	dropped, err := ConsolidateEntityEdges(t.Context(), st, ollama, llm)
	require.NoError(t, err)
	assert.Equal(t, 4, dropped) // 1 merge (id 11) + 3 deletes (ids 12, 21, 22)

	assert.Contains(t, gotKey, "coven:entity-edges:")
	assert.Contains(t, gotPrompt, "Pair 1 <-> 2:")
	assert.Contains(t, gotPrompt, "Pair 3 <-> 4:")
	assert.Contains(t, gotPrompt, "id=10 1 -> 2 relation=\"mentor\"")
	assert.Contains(t, gotPrompt, "id=11 2 -> 1 relation=\"mentored_by\"")
	assert.Contains(t, gotPrompt, "Alpha")
	assert.Contains(t, gotPrompt, "Gamma")
	assert.NotContains(t, gotPrompt, "Pair 5 <-> 6:")
	assert.NotContains(t, gotPrompt, "Epsilon")

	require.Len(t, st.mergeLog, 1)
	assert.Equal(t, int64(10), st.mergeLog[0].keepID)
	assert.Equal(t, []int64{11}, st.mergeLog[0].dropIDs)
	assert.Equal(t, "from channel; weekly 1:1", st.mergeLog[0].mergedNotes)

	require.Len(t, st.deleteLog, 1)
	assert.Equal(t, []int64{12, 21, 22}, st.deleteLog[0])
}

func TestConsolidateEntityEdges_LLMErrorAndFallbackPaths(t *testing.T) {
	t.Parallel()

	makeSnap := func() *store.EntityGraphSnapshot {
		return &store.EntityGraphSnapshot{
			Edges: []store.EntityEdge{
				{ID: 1, SourceEntityID: 1, TargetEntityID: 2, Relation: "rel_a"},
				{ID: 2, SourceEntityID: 1, TargetEntityID: 2, Relation: "rel_b"},
				{ID: 3, SourceEntityID: 1, TargetEntityID: 2, Relation: "rel_c"},
			},
		}
	}
	makeOllama := func() *mockEdgeOllama {
		return &mockEdgeOllama{
			vectors: map[string][]float32{
				"rel a": vecAtAngle(0),
				"rel b": vecAtAngle(90),
				"rel c": vecAtAngle(180),
			},
		}
	}

	t.Run("rate limit error propagates directly", func(t *testing.T) {
		t.Parallel()
		st := &mockEdgeStore{snap: makeSnap()}
		llm := func(_ context.Context, _ string) (string, error) {
			return "", eriwire.ErrRateLimited
		}
		_, err := ConsolidateEntityEdges(t.Context(), st, makeOllama(), llm)
		require.ErrorIs(t, err, eriwire.ErrRateLimited)
	})

	t.Run("malformed json returns deterministic count without error", func(t *testing.T) {
		t.Parallel()
		st := &mockEdgeStore{snap: makeSnap()}
		llm := func(_ context.Context, _ string) (string, error) {
			return "not valid json at all", nil
		}
		dropped, err := ConsolidateEntityEdges(t.Context(), st, makeOllama(), llm)
		require.NoError(t, err)
		assert.Equal(t, 0, dropped)
	})

	t.Run("non-rate-limit llm error is best-effort", func(t *testing.T) {
		t.Parallel()
		st := &mockEdgeStore{snap: makeSnap()}
		llm := func(_ context.Context, _ string) (string, error) {
			return "", errors.New("upstream 500")
		}
		dropped, err := ConsolidateEntityEdges(t.Context(), st, makeOllama(), llm)
		require.NoError(t, err)
		assert.Equal(t, 0, dropped)
	})

	t.Run("batches candidate pairs by descending edge count", func(t *testing.T) {
		t.Parallel()
		edges := make([]store.EntityEdge, 0, (maxEdgeLLMCandidatePairs+2)*4)
		var nextID int64 = 1
		// Create maxEdgeLLMCandidatePairs + 2 directed pairs; the last pair has 4 edges so it must be prioritized in batch 1.
		for p := int64(1); p <= maxEdgeLLMCandidatePairs+2; p++ {
			count := 3
			if p == maxEdgeLLMCandidatePairs+2 {
				count = 4
			}
			rels := []string{"rel_a", "rel_b", "rel_c", "rel_d"}
			for i := range count {
				edges = append(edges, store.EntityEdge{
					ID:             nextID,
					SourceEntityID: p,
					TargetEntityID: 1000 + p,
					Relation:       rels[i],
				})
				nextID++
			}
		}
		st := &mockEdgeStore{snap: &store.EntityGraphSnapshot{Edges: edges}}
		ollama := makeOllama()
		ollama.vectors["rel d"] = vecAtAngle(270)

		var gotPrompts []string
		var gotKeys []string
		llm := func(ctx context.Context, prompt string) (string, error) {
			gotPrompts = append(gotPrompts, prompt)
			gotKeys = append(gotKeys, eriwire.LLMKeyFrom(ctx))
			return `{"merges":[],"deletes":[]}`, nil
		}
		dropped, err := ConsolidateEntityEdges(t.Context(), st, ollama, llm)
		require.NoError(t, err)
		assert.Equal(t, 0, dropped)
		require.Len(t, gotPrompts, 2)
		assert.NotEqual(t, gotKeys[0], gotKeys[1])
		// Batch 1 prioritizes the 4-edge pair and excludes the lowest-priority 3-edge pairs.
		assert.Contains(t, gotPrompts[0], "Pair 27 <-> 1027:")
		assert.NotContains(t, gotPrompts[0], "Pair 26 <-> 1026:")
		assert.NotContains(t, gotPrompts[0], "Pair 25 <-> 1025:")
		// Batch 2 processes the remaining overflow pairs so none are skipped when the watermark advances.
		assert.Contains(t, gotPrompts[1], "Pair 25 <-> 1025:")
		assert.Contains(t, gotPrompts[1], "Pair 26 <-> 1026:")
		assert.NotContains(t, gotPrompts[1], "Pair 27 <-> 1027:")
		assert.Equal(t, 1, st.watermarkWrites)
	})

	t.Run("delete error propagates", func(t *testing.T) {
		t.Parallel()
		st := &mockEdgeStore{snap: makeSnap(), deleteErr: errors.New("delete failed")}
		llm := func(_ context.Context, _ string) (string, error) {
			return `{"merges":[],"deletes":[{"edge_id":3,"reason":"bogus"}]}`, nil
		}
		_, err := ConsolidateEntityEdges(t.Context(), st, makeOllama(), llm)
		require.Error(t, err)
		assert.ErrorContains(t, err, "delete failed")
	})
}

func TestConsolidateEntityEdges_WatermarkGating(t *testing.T) {
	t.Parallel()

	t0 := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	watermark := t0.Add(time.Hour)
	tNew := watermark.Add(time.Minute)

	t.Run("clean pairs skip embeddings and llm", func(t *testing.T) {
		t.Parallel()
		wm := watermark
		st := &mockEdgeStore{
			watermarkAt: &wm,
			snap: &store.EntityGraphSnapshot{
				Edges: []store.EntityEdge{
					{ID: 1, SourceEntityID: 1, TargetEntityID: 2, Relation: "friend", UpdatedAt: t0},
					{ID: 2, SourceEntityID: 1, TargetEntityID: 2, Relation: "close_friend", UpdatedAt: t0},
					{ID: 3, SourceEntityID: 1, TargetEntityID: 2, Relation: "pal", UpdatedAt: t0},
				},
			},
		}
		ollama := &mockEdgeOllama{}
		llmCalled := false
		llm := func(_ context.Context, _ string) (string, error) {
			llmCalled = true
			return `{"merges":[],"deletes":[]}`, nil
		}

		dropped, err := ConsolidateEntityEdges(t.Context(), st, ollama, llm)
		require.NoError(t, err)
		assert.Equal(t, 0, dropped)
		assert.Empty(t, ollama.calls)
		assert.False(t, llmCalled)
		assert.Equal(t, 0, st.watermarkWrites)
	})

	t.Run("dirty pair compares all edges together in cosine and llm", func(t *testing.T) {
		t.Parallel()
		wm := watermark
		st := &mockEdgeStore{
			watermarkAt: &wm,
			snap: &store.EntityGraphSnapshot{
				Entities: []store.EntityGraphNode{
					{ID: 1, CanonicalName: "Alice", Kind: "person"},
					{ID: 2, CanonicalName: "Bob", Kind: "person"},
				},
				Edges: []store.EntityEdge{
					// Pair (1 -> 2): 2 old edges + 1 newly updated edge -> all 3 must be compared together.
					{ID: 1, SourceEntityID: 1, TargetEntityID: 2, Relation: "rel_a", UpdatedAt: t0},
					{ID: 2, SourceEntityID: 1, TargetEntityID: 2, Relation: "rel_b", UpdatedAt: t0},
					{ID: 3, SourceEntityID: 1, TargetEntityID: 2, Relation: "rel_c", UpdatedAt: tNew},
					// Clean pair (3 -> 4): must be skipped completely.
					{ID: 4, SourceEntityID: 3, TargetEntityID: 4, Relation: "clean_a", UpdatedAt: t0},
					{ID: 5, SourceEntityID: 3, TargetEntityID: 4, Relation: "clean_b", UpdatedAt: t0},
				},
			},
		}
		ollama := &mockEdgeOllama{
			vectors: map[string][]float32{
				"rel a": vecAtAngle(0),
				"rel b": vecAtAngle(90),
				"rel c": vecAtAngle(180),
			},
		}
		var gotPrompt string
		llm := func(_ context.Context, prompt string) (string, error) {
			gotPrompt = prompt
			return `{"merges":[],"deletes":[{"edge_id":3,"reason":"bogus"}]}`, nil
		}

		dropped, err := ConsolidateEntityEdges(t.Context(), st, ollama, llm)
		require.NoError(t, err)
		assert.Equal(t, 1, dropped)
		assert.ElementsMatch(t, []string{"rel a", "rel b", "rel c"}, ollama.calls)
		assert.Contains(t, gotPrompt, `relation="rel_a"`)
		assert.Contains(t, gotPrompt, `relation="rel_b"`)
		assert.Contains(t, gotPrompt, `relation="rel_c"`)
		assert.NotContains(t, gotPrompt, `clean_a`)
		assert.Equal(t, 1, st.watermarkWrites)
		assert.Equal(t, int64(5), st.watermarkMaxID)
	})

	t.Run("force bypasses watermark", func(t *testing.T) {
		t.Parallel()
		wm := watermark
		st := &mockEdgeStore{
			watermarkAt: &wm,
			snap: &store.EntityGraphSnapshot{
				Edges: []store.EntityEdge{
					{ID: 1, SourceEntityID: 1, TargetEntityID: 2, Relation: "friend", UpdatedAt: t0},
					{ID: 2, SourceEntityID: 1, TargetEntityID: 2, Relation: "close_friend", UpdatedAt: t0},
				},
			},
		}
		ollama := &mockEdgeOllama{
			vectors: map[string][]float32{
				"friend":       vecAtAngle(0),
				"close friend": vecAtAngle(10),
			},
		}

		dropped, err := ConsolidateEntityEdgesWithOptions(t.Context(), st, ollama, nil, true)
		require.NoError(t, err)
		assert.Equal(t, 1, dropped)
		assert.Equal(t, 0, st.watermarkRead)
		assert.Equal(t, 1, st.watermarkWrites)
	})

	t.Run("llm failure or malformed json does not advance watermark", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name string
			resp string
			err  error
		}{
			{name: "llm error", err: errors.New("upstream 500")},
			{name: "malformed json", resp: "not json"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				st := &mockEdgeStore{
					snap: &store.EntityGraphSnapshot{
						Edges: []store.EntityEdge{
							{ID: 1, SourceEntityID: 1, TargetEntityID: 2, Relation: "rel_a", UpdatedAt: tNew},
							{ID: 2, SourceEntityID: 1, TargetEntityID: 2, Relation: "rel_b", UpdatedAt: tNew},
							{ID: 3, SourceEntityID: 1, TargetEntityID: 2, Relation: "rel_c", UpdatedAt: tNew},
						},
					},
				}
				ollama := &mockEdgeOllama{
					vectors: map[string][]float32{
						"rel a": vecAtAngle(0),
						"rel b": vecAtAngle(90),
						"rel c": vecAtAngle(180),
					},
				}
				dropped, err := ConsolidateEntityEdges(t.Context(), st, ollama, func(_ context.Context, _ string) (string, error) {
					return tc.resp, tc.err
				})
				require.NoError(t, err)
				assert.Equal(t, 0, dropped)
				assert.Equal(t, 0, st.watermarkWrites)
			})
		}
	})
}

func TestConsolidateEntityEdges_OverflowBatchFailureKeepsWatermark(t *testing.T) {
	t.Parallel()

	tNew := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	edges := make([]store.EntityEdge, 0, (maxEdgeLLMCandidatePairs+1)*3)
	var nextID int64 = 1
	for p := int64(1); p <= maxEdgeLLMCandidatePairs+1; p++ {
		for _, rel := range []string{"rel_a", "rel_b", "rel_c"} {
			edges = append(edges, store.EntityEdge{
				ID:             nextID,
				SourceEntityID: p,
				TargetEntityID: 2000 + p,
				Relation:       rel,
				UpdatedAt:      tNew,
			})
			nextID++
		}
	}
	st := &mockEdgeStore{snap: &store.EntityGraphSnapshot{Edges: edges}}
	ollama := &mockEdgeOllama{
		vectors: map[string][]float32{
			"rel a": vecAtAngle(0),
			"rel b": vecAtAngle(90),
			"rel c": vecAtAngle(180),
		},
	}
	callCount := 0
	dropped, err := ConsolidateEntityEdges(t.Context(), st, ollama, func(_ context.Context, _ string) (string, error) {
		callCount++
		if callCount == 1 {
			return `{"merges":[],"deletes":[{"edge_id":3,"reason":"bogus"}]}`, nil
		}
		return "", errors.New("upstream 500")
	})
	require.NoError(t, err)
	assert.Equal(t, 2, callCount)
	assert.Equal(t, 1, dropped)
	assert.Equal(t, 0, st.watermarkWrites)
}
