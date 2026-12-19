package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/coven/internal/store"
)

type pruneEntityFactStore struct {
	store.Store

	facts      []store.ScoredEntityFactWithEmbedding
	listErr    error
	deleteErrs map[int64]error
	deleteLog  []int64
	cancelOnID int64
	cancelFunc context.CancelFunc
}

func (m *pruneEntityFactStore) ListEntityFactsWithEmbeddings(_ context.Context) ([]store.ScoredEntityFactWithEmbedding, error) {
	if m.listErr != nil {
		return nil, m.listErr
	}
	return slices.Clone(m.facts), nil
}

func (m *pruneEntityFactStore) DeleteEntityFact(_ context.Context, id int64) error {
	m.deleteLog = append(m.deleteLog, id)
	if m.cancelFunc != nil && id == m.cancelOnID {
		m.cancelFunc()
	}
	if err, ok := m.deleteErrs[id]; ok {
		return err
	}
	return nil
}

func makeScoredEntityFact(id, entityID int64, entityName, factText string) store.ScoredEntityFactWithEmbedding {
	return store.ScoredEntityFactWithEmbedding{
		Fact: store.EntityFact{
			ID:         id,
			EntityID:   entityID,
			EntityName: entityName,
			FactText:   factText,
		},
	}
}

func extractPromptFactIDs(prompt string) []int64 {
	var ids []int64
	for line := range strings.SplitSeq(prompt, "\n") {
		rest, ok := strings.CutPrefix(line, "- (ID: ")
		if !ok {
			continue
		}
		rawID, _, found := strings.Cut(rest, ")")
		if !found {
			continue
		}
		if id, err := strconv.ParseInt(rawID, 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	return ids
}

func TestPruneEntityFacts_GuardsAndListError(t *testing.T) {
	t.Parallel()

	nopLLM := func(_ context.Context, _ string) (string, error) { return `{"prune":[]}`, nil }

	_, err := PruneEntityFacts(t.Context(), nil, nopLLM, PruneEntityFactsOptions{DryRun: true})
	require.ErrorContains(t, err, "store cannot be nil")

	_, err = PruneEntityFacts(t.Context(), &pruneEntityFactStore{}, nil, PruneEntityFactsOptions{DryRun: true})
	require.ErrorContains(t, err, "llm client cannot be nil")

	stErr := &pruneEntityFactStore{listErr: errors.New("db down")}
	_, err = PruneEntityFacts(t.Context(), stErr, nopLLM, PruneEntityFactsOptions{DryRun: true})
	require.ErrorContains(t, err, "db down")
}

func TestPruneEntityFacts_EmptyAndOffsetBeyondEnd(t *testing.T) {
	t.Parallel()

	calls := 0
	llm := func(_ context.Context, _ string) (string, error) {
		calls++
		return `{"prune":[]}`, nil
	}

	st := &pruneEntityFactStore{
		facts: []store.ScoredEntityFactWithEmbedding{
			makeScoredEntityFact(1, 10, "Jordan", "Jordan lives in Seattle."),
		},
	}

	res, err := PruneEntityFacts(t.Context(), st, llm, PruneEntityFactsOptions{DryRun: true, Offset: 10})
	require.NoError(t, err)
	assert.True(t, res.DryRun)
	assert.Equal(t, 0, res.Evaluated)
	assert.Equal(t, 0, res.Batches)
	assert.False(t, res.HasMore)
	assert.Equal(t, 0, res.NextOffset)
	assert.Empty(t, res.ByEntity)
	assert.Empty(t, res.SampleFlagged)
	assert.Equal(t, 0, calls)
	raw, err := json.Marshal(res)
	require.NoError(t, err)
	assert.JSONEq(t, `{
		"dry_run": true,
		"evaluated": 0,
		"batches": 0,
		"flagged": 0,
		"deleted": 0,
		"failed_deletes": 0,
		"next_offset": 0,
		"has_more": false,
		"by_entity": [],
		"sample_flagged": []
	}`, string(raw))
}

func TestPruneEntityFacts_BatchingSortAndNoEntityMixing(t *testing.T) {
	t.Parallel()

	st := &pruneEntityFactStore{
		facts: []store.ScoredEntityFactWithEmbedding{
			makeScoredEntityFact(22, 2, "Taylor", "Taylor ran a tool check."),
			makeScoredEntityFact(13, 1, "Jordan", "Jordan checked PR status."),
			makeScoredEntityFact(11, 1, "Jordan", "Jordan prefers green tea."),
			makeScoredEntityFact(21, 2, "Taylor", "Taylor lives in Portland."),
			makeScoredEntityFact(12, 1, "Jordan", "Jordan updated a checklist."),
		},
	}

	var batchIDs [][]int64
	var prompts []string
	llm := func(_ context.Context, prompt string) (string, error) {
		prompts = append(prompts, prompt)
		batchIDs = append(batchIDs, extractPromptFactIDs(prompt))
		return `{"prune":[]}`, nil
	}

	res, err := PruneEntityFacts(t.Context(), st, llm, PruneEntityFactsOptions{
		DryRun:    true,
		BatchSize: 2,
		Offset:    -5,
		MaxFacts:  -3,
	})
	require.NoError(t, err)
	assert.Equal(t, 5, res.Evaluated)
	assert.Equal(t, 3, res.Batches)
	assert.Equal(t, [][]int64{{11, 12}, {13}, {21, 22}}, batchIDs)
	assert.False(t, res.HasMore)
	require.Len(t, prompts, 3)
	assert.Contains(t, prompts[0], `Entity: id=1 name="Jordan"`)
	assert.Contains(t, prompts[2], `Entity: id=2 name="Taylor"`)
}

func TestPruneEntityFacts_ClampLimits(t *testing.T) {
	t.Parallel()

	assert.Equal(t, 40, clampPruneBatchSize(0))
	assert.Equal(t, 40, clampPruneBatchSize(-10))
	assert.Equal(t, 1, clampPruneBatchSize(1))
	assert.Equal(t, 100, clampPruneBatchSize(500))

	assert.Equal(t, 0, clampPruneSampleLimit(-1))
	assert.Equal(t, 50, clampPruneSampleLimit(0))
	assert.Equal(t, 15, clampPruneSampleLimit(15))
	assert.Equal(t, 200, clampPruneSampleLimit(999))
}

func TestPruneEntityFacts_Filtering(t *testing.T) {
	t.Parallel()

	st := &pruneEntityFactStore{
		facts: []store.ScoredEntityFactWithEmbedding{
			makeScoredEntityFact(1, 10, "Jordan", "Jordan likes tea."),
			makeScoredEntityFact(2, 20, "Taylor", "Taylor likes coffee."),
			makeScoredEntityFact(3, 20, "Taylor", "Taylor bikes daily."),
		},
	}

	tests := []struct {
		name       string
		entityID   int64
		entityName string
		wantIDs    []int64
	}{
		{name: "by entity id", entityID: 10, entityName: "Taylor", wantIDs: []int64{1}},
		{name: "by entity name case insensitive", entityID: 0, entityName: "  taylor  ", wantIDs: []int64{2, 3}},
		{name: "unmatched entity name", entityID: 0, entityName: "Sam", wantIDs: nil},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var gotIDs []int64
			llm := func(_ context.Context, prompt string) (string, error) {
				gotIDs = append(gotIDs, extractPromptFactIDs(prompt)...)
				return `{"prune":[]}`, nil
			}
			_, err := PruneEntityFacts(t.Context(), st, llm, PruneEntityFactsOptions{
				DryRun:     true,
				EntityID:   tc.entityID,
				EntityName: tc.entityName,
			})
			require.NoError(t, err)
			assert.Equal(t, tc.wantIDs, gotIDs)
		})
	}
}

func TestPruneEntityFacts_Pagination(t *testing.T) {
	t.Parallel()

	st := &pruneEntityFactStore{
		facts: []store.ScoredEntityFactWithEmbedding{
			makeScoredEntityFact(1, 1, "Jordan", "Fact one."),
			makeScoredEntityFact(2, 1, "Jordan", "Fact two."),
			makeScoredEntityFact(3, 1, "Jordan", "Fact three."),
			makeScoredEntityFact(4, 1, "Jordan", "Fact four."),
		},
	}

	var page1IDs []int64
	res1, err := PruneEntityFacts(t.Context(), st, func(_ context.Context, prompt string) (string, error) {
		page1IDs = append(page1IDs, extractPromptFactIDs(prompt)...)
		return `{"prune":[]}`, nil
	}, PruneEntityFactsOptions{DryRun: true, Offset: 0, MaxFacts: 2})
	require.NoError(t, err)
	assert.Equal(t, []int64{1, 2}, page1IDs)
	assert.Equal(t, 2, res1.Evaluated)
	assert.True(t, res1.HasMore)
	assert.Equal(t, 2, res1.NextOffset)

	var page2IDs []int64
	res2, err := PruneEntityFacts(t.Context(), st, func(_ context.Context, prompt string) (string, error) {
		page2IDs = append(page2IDs, extractPromptFactIDs(prompt)...)
		return `{"prune":[]}`, nil
	}, PruneEntityFactsOptions{DryRun: true, Offset: res1.NextOffset, MaxFacts: 2})
	require.NoError(t, err)
	assert.Equal(t, []int64{3, 4}, page2IDs)
	assert.Equal(t, 2, res2.Evaluated)
	assert.False(t, res2.HasMore)
	assert.Equal(t, 0, res2.NextOffset)
}

func TestPruneEntityFacts_DeletePaginationDoesNotSkipRows(t *testing.T) {
	t.Parallel()

	st := &pruneEntityFactStore{
		facts: []store.ScoredEntityFactWithEmbedding{
			makeScoredEntityFact(1, 1, "Jordan", "Standup noise one."),
			makeScoredEntityFact(2, 1, "Jordan", "Jordan lives in Seattle."),
			makeScoredEntityFact(3, 1, "Jordan", "Standup noise two."),
			makeScoredEntityFact(4, 1, "Jordan", "Jordan speaks Japanese."),
			makeScoredEntityFact(5, 1, "Jordan", "Jordan bikes to work."),
		},
	}

	deleteByID := func(ids []int64) {
		dropped := make(map[int64]bool, len(ids))
		for _, id := range ids {
			dropped[id] = true
		}
		kept := st.facts[:0]
		for _, ef := range st.facts {
			if !dropped[ef.Fact.ID] {
				kept = append(kept, ef)
			}
		}
		st.facts = kept
	}

	var page1IDs []int64
	res1, err := PruneEntityFacts(t.Context(), st, func(_ context.Context, prompt string) (string, error) {
		page1IDs = append(page1IDs, extractPromptFactIDs(prompt)...)
		return `{"prune":[{"id":1,"reason":"standup noise"}]}`, nil
	}, PruneEntityFactsOptions{DryRun: false, Offset: 0, MaxFacts: 2})
	require.NoError(t, err)
	assert.Equal(t, []int64{1, 2}, page1IDs)
	assert.Equal(t, 1, res1.Deleted)
	assert.True(t, res1.HasMore)
	assert.Equal(t, 1, res1.NextOffset)
	deleteByID(st.deleteLog)

	var page2IDs []int64
	res2, err := PruneEntityFacts(t.Context(), st, func(_ context.Context, prompt string) (string, error) {
		page2IDs = append(page2IDs, extractPromptFactIDs(prompt)...)
		return `{"prune":[{"id":3,"reason":"standup noise"}]}`, nil
	}, PruneEntityFactsOptions{DryRun: false, Offset: res1.NextOffset, MaxFacts: 2})
	require.NoError(t, err)
	assert.Equal(t, []int64{3, 4}, page2IDs)
	assert.Equal(t, 1, res2.Deleted)
	assert.True(t, res2.HasMore)
	assert.Equal(t, 2, res2.NextOffset)
	deleteByID([]int64{3})

	var page3IDs []int64
	res3, err := PruneEntityFacts(t.Context(), st, func(_ context.Context, prompt string) (string, error) {
		page3IDs = append(page3IDs, extractPromptFactIDs(prompt)...)
		return `{"prune":[]}`, nil
	}, PruneEntityFactsOptions{DryRun: false, Offset: res2.NextOffset, MaxFacts: 2})
	require.NoError(t, err)
	assert.Equal(t, []int64{5}, page3IDs)
	assert.False(t, res3.HasMore)
	assert.Equal(t, 0, res3.NextOffset)
}

func TestPruneEntityFacts_DryRunIgnoresOutOfBatchAndDuplicates(t *testing.T) {
	t.Parallel()

	st := &pruneEntityFactStore{
		facts: []store.ScoredEntityFactWithEmbedding{
			makeScoredEntityFact(1, 1, "Jordan", "Jordan lives in Seattle."),
			makeScoredEntityFact(2, 1, "Jordan", "Jordan ran a diagnostic check."),
			makeScoredEntityFact(3, 2, "Taylor", "Taylor updated a branch checklist."),
			makeScoredEntityFact(4, 2, "Taylor", "Taylor checked script timeout."),
		},
	}

	llm := func(_ context.Context, prompt string) (string, error) {
		if strings.Contains(prompt, `id=1`) {
			return "```json\n{\"prune\":[{\"id\":2,\"reason\":\"diagnostic\"},{\"id\":2,\"reason\":\"dup\"},{\"id\":3,\"reason\":\"wrong entity\"},{\"id\":999,\"reason\":\"missing\"},{\"id\":0,\"reason\":\"zero\"}]}\n```", nil
		}
		return `{"prune":[{"id":3,"reason":"checklist"},{"id":4,"reason":"implementation detail"}]}`, nil
	}

	res, err := PruneEntityFacts(t.Context(), st, llm, PruneEntityFactsOptions{DryRun: true, SampleLimit: 2})
	require.NoError(t, err)
	assert.True(t, res.DryRun)
	assert.Equal(t, 4, res.Evaluated)
	assert.Equal(t, 2, res.Batches)
	assert.Equal(t, 3, res.Flagged)
	assert.Equal(t, 0, res.Deleted)
	assert.Equal(t, 0, res.FailedDeletes)
	assert.Empty(t, st.deleteLog)

	require.Len(t, res.ByEntity, 2)
	assert.Equal(t, PruneEntityFactSummary{EntityID: 2, EntityName: "Taylor", Evaluated: 2, Flagged: 2, Deleted: 0}, res.ByEntity[0])
	assert.Equal(t, PruneEntityFactSummary{EntityID: 1, EntityName: "Jordan", Evaluated: 2, Flagged: 1, Deleted: 0}, res.ByEntity[1])

	require.Len(t, res.SampleFlagged, 2)
	assert.Equal(t, int64(2), res.SampleFlagged[0].ID)
	assert.Equal(t, "diagnostic", res.SampleFlagged[0].Reason)
	assert.Equal(t, int64(3), res.SampleFlagged[1].ID)
}

func TestPruneEntityFacts_DeletePathAndPartialFailureAccounting(t *testing.T) {
	t.Parallel()

	st := &pruneEntityFactStore{
		facts: []store.ScoredEntityFactWithEmbedding{
			makeScoredEntityFact(10, 1, "", "Routine standup update."),
			makeScoredEntityFact(11, 1, "", "One-off PR chatter."),
			makeScoredEntityFact(12, 1, "", "Jordan is married to Sam."),
		},
		deleteErrs: map[int64]error{
			10: errors.New("row vanished"),
		},
	}

	var sawFallbackName bool
	llm := func(_ context.Context, prompt string) (string, error) {
		sawFallbackName = strings.Contains(prompt, `Entity: id=1 name="1"`)
		return `{"prune":[{"id":10,"reason":"standup"},{"id":11,"reason":"pr chatter"}]}`, nil
	}

	res, err := PruneEntityFacts(t.Context(), st, llm, PruneEntityFactsOptions{DryRun: false})
	require.NoError(t, err)
	assert.True(t, sawFallbackName)
	assert.False(t, res.DryRun)
	assert.Equal(t, 2, res.Flagged)
	assert.Equal(t, 1, res.Deleted)
	assert.Equal(t, 1, res.FailedDeletes)
	assert.Equal(t, []int64{10, 11}, st.deleteLog)
	require.Len(t, res.ByEntity, 1)
	assert.Equal(t, PruneEntityFactSummary{EntityID: 1, EntityName: "", Evaluated: 3, Flagged: 2, Deleted: 1}, res.ByEntity[0])
}

func TestPruneEntityFacts_ErrorsAndCancellation(t *testing.T) {
	t.Parallel()

	baseFacts := []store.ScoredEntityFactWithEmbedding{
		makeScoredEntityFact(1, 1, "Jordan", "One-off status note."),
		makeScoredEntityFact(2, 1, "Jordan", "Another status note."),
	}

	t.Run("llm error", func(t *testing.T) {
		t.Parallel()
		st := &pruneEntityFactStore{facts: baseFacts}
		_, err := PruneEntityFacts(t.Context(), st, func(_ context.Context, _ string) (string, error) {
			return "", errors.New("upstream llm failure")
		}, PruneEntityFactsOptions{DryRun: true})
		require.ErrorContains(t, err, "upstream llm failure")
	})

	t.Run("no json object", func(t *testing.T) {
		t.Parallel()
		st := &pruneEntityFactStore{facts: baseFacts}
		_, err := PruneEntityFacts(t.Context(), st, func(_ context.Context, _ string) (string, error) {
			return "no structured response here", nil
		}, PruneEntityFactsOptions{DryRun: true})
		require.ErrorContains(t, err, "no json object")
	})

	t.Run("malformed json", func(t *testing.T) {
		t.Parallel()
		st := &pruneEntityFactStore{facts: baseFacts}
		_, err := PruneEntityFacts(t.Context(), st, func(_ context.Context, _ string) (string, error) {
			return `{"prune":[{`, nil
		}, PruneEntityFactsOptions{DryRun: true})
		require.ErrorContains(t, err, "failed to decode")
	})

	t.Run("cancelled before llm call", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		st := &pruneEntityFactStore{facts: baseFacts}
		_, err := PruneEntityFacts(ctx, st, func(_ context.Context, _ string) (string, error) {
			return `{"prune":[]}`, nil
		}, PruneEntityFactsOptions{DryRun: true})
		require.ErrorIs(t, err, context.Canceled)
	})

	t.Run("cancelled during delete", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		st := &pruneEntityFactStore{
			facts:      baseFacts,
			cancelOnID: 1,
			cancelFunc: cancel,
			deleteErrs: map[int64]error{
				1: fmt.Errorf("aborted: %w", context.Canceled),
			},
		}
		_, err := PruneEntityFacts(ctx, st, func(_ context.Context, _ string) (string, error) {
			return `{"prune":[{"id":1,"reason":"noise"},{"id":2,"reason":"noise"}]}`, nil
		}, PruneEntityFactsOptions{DryRun: false})
		require.ErrorIs(t, err, context.Canceled)
		assert.Equal(t, []int64{1}, st.deleteLog)
	})
}
