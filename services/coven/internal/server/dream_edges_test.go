package server

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/coven/internal/store"
)

type edgeMergeCall struct {
	keepID      int64
	dropIDs     []int64
	mergedNotes string
}

type mockEdgeStore struct {
	store.Store

	snap     *store.EntityGraphSnapshot
	snapErr  error
	mergeErr error
	mergeLog []edgeMergeCall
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
				// Directed pair (1 -> 2): two distinct clusters + complete-linkage boundary.
				// "friend" (0 deg) and "close friend" (15 deg): cos(15) ~ 0.966 >= 0.80 -> cluster 1.
				// "acquaintance" (45 deg): cos(30 from 15deg) ~ 0.866 >= 0.80, BUT cos(45 from 0deg) ~ 0.707 < 0.80!
				// Complete-linkage must NOT merge "acquaintance" into {"friend", "close friend"}.
				{ID: 10, SourceEntityID: 1, TargetEntityID: 2, Relation: "friend", Notes: "from #lounge", UpdatedAt: now},
				{ID: 11, SourceEntityID: 1, TargetEntityID: 2, Relation: "close_friend", Notes: "co-worker", UpdatedAt: now.Add(-time.Hour)},
				{ID: 12, SourceEntityID: 1, TargetEntityID: 2, Relation: "acquaintance", Notes: "met once", UpdatedAt: now.Add(-2 * time.Hour)},
				// Second cluster on same pair (1 -> 2): "collaborator" (120 deg) and "collaborates with" (125 deg) -> cluster 2.
				{ID: 13, SourceEntityID: 1, TargetEntityID: 2, Relation: "collaborator", Notes: "repo A", UpdatedAt: now},
				{ID: 14, SourceEntityID: 1, TargetEntityID: 2, Relation: "collaborates_with", Notes: "repo B", UpdatedAt: now.Add(-time.Hour)},
				// Reverse direction (2 -> 1): single edge, must never merge with (1 -> 2).
				{ID: 15, SourceEntityID: 2, TargetEntityID: 1, Relation: "friend", Notes: "reverse", UpdatedAt: now},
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

	dropped, err := ConsolidateEntityEdges(t.Context(), st, ollama)
	require.NoError(t, err)
	assert.Equal(t, 2, dropped)
	require.Len(t, st.mergeLog, 2)

	assert.Equal(t, int64(10), st.mergeLog[0].keepID)
	assert.Equal(t, []int64{11}, st.mergeLog[0].dropIDs)
	assert.Equal(t, "from #lounge; co-worker", st.mergeLog[0].mergedNotes)

	assert.Equal(t, int64(13), st.mergeLog[1].keepID)
	assert.Equal(t, []int64{14}, st.mergeLog[1].dropIDs)
	assert.Equal(t, "repo A; repo B", st.mergeLog[1].mergedNotes)

	// Each unique relation in multi-edge pairs is embedded once (5 unique relations).
	assert.Len(t, ollama.calls, 5)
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
			dropped, err := ConsolidateEntityEdges(t.Context(), st, ollama)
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

	dropped, err := ConsolidateEntityEdges(t.Context(), st, ollama)
	require.NoError(t, err)
	assert.Equal(t, 4, dropped)
	require.Len(t, st.mergeLog, 1)
	assert.Equal(t, "Close peer in #lounge; Also in #banana-stand", st.mergeLog[0].mergedNotes)
}

func TestConsolidateEntityEdges_EmptyAndErrorPaths(t *testing.T) {
	t.Parallel()

	t.Run("nil store or client", func(t *testing.T) {
		t.Parallel()
		n, err := ConsolidateEntityEdges(t.Context(), nil, &mockEdgeOllama{})
		require.NoError(t, err)
		assert.Equal(t, 0, n)

		n, err = ConsolidateEntityEdges(t.Context(), &mockEdgeStore{}, nil)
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
		n, err := ConsolidateEntityEdges(t.Context(), st, ollama)
		require.NoError(t, err)
		assert.Equal(t, 0, n)
		assert.Empty(t, ollama.calls)
	})

	t.Run("snapshot error", func(t *testing.T) {
		t.Parallel()
		st := &mockEdgeStore{snapErr: errors.New("db down")}
		_, err := ConsolidateEntityEdges(t.Context(), st, &mockEdgeOllama{})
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
		_, err := ConsolidateEntityEdges(t.Context(), st, ollama)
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
		_, err := ConsolidateEntityEdges(t.Context(), st, ollama)
		require.Error(t, err)
		assert.ErrorContains(t, err, "merge failed")
	})
}
