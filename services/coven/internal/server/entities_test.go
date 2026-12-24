package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
)

func TestToolHandler_MemoryExplain(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	ollama := &MockOllamaClient{embedding: testEmbedding(1.0)}
	h := NewToolHandler(&config.Config{Stack: "aerial"}, s, ollama)

	f1, err := s.InsertFactWithProvenance(ctx, "User drinks coffee daily", testEmbedding(1.0), "aerial", "thread-1", nil)
	require.NoError(t, err)
	f2, err := s.InsertFactWithProvenance(ctx, "User drinks matcha daily", testEmbedding(1.0), "aerial", "thread-2", &f1)
	require.NoError(t, err)
	require.NoError(t, s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{{CanonicalName: "Alex", Kind: "person"}},
		Facts:    []store.EntityFactUpsertInput{{EntityName: "Alex", FactID: &f2, FactText: "Drinks matcha", SourceThreadID: "thread-2"}},
	}))

	tests := []struct {
		name          string
		args          MemoryExplainArgs
		wantErr       bool
		wantFactID    int64
		wantChainLen  int
		wantLinkedLen int
		wantThreadID  string
	}{
		{
			name:          "ByFactID",
			args:          MemoryExplainArgs{FactID: f2},
			wantFactID:    f2,
			wantChainLen:  1,
			wantLinkedLen: 1,
			wantThreadID:  "thread-2",
		},
		{
			name:       "ByQuery",
			args:       MemoryExplainArgs{Query: "matcha"},
			wantFactID: f2,
		},
		{
			name:    "MissingArgsFails",
			args:    MemoryExplainArgs{},
			wantErr: true,
		},
		{
			name:    "NotFoundFactID",
			args:    MemoryExplainArgs{FactID: 999999},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := h.MemoryExplain(ctx, tc.args)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantFactID, out.Fact.ID)
			if tc.wantChainLen > 0 {
				assert.Len(t, out.SupersessionChain, tc.wantChainLen)
			}
			if tc.wantLinkedLen > 0 {
				assert.Len(t, out.LinkedEntities, tc.wantLinkedLen)
			}
			if tc.wantThreadID != "" {
				assert.Equal(t, tc.wantThreadID, out.Fact.SourceThreadID)
			}
		})
	}
}

func TestServer_HandleEntitiesMatch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	require.NoError(t, s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{
			{CanonicalName: "Alice", Kind: "person", Summary: "Engineering lead", Aliases: []string{"Al"}},
			{CanonicalName: "Bob", Kind: "person", Summary: "Infra architect"},
		},
		Edges: []store.EntityEdgeUpsertInput{
			{SourceName: "Alice", TargetName: "Bob", Relation: "works_with"},
		},
		Facts: []store.EntityFactUpsertInput{
			{EntityName: "Alice", FactText: "Prefers Go"},
		},
	}))

	h := NewToolHandler(&config.Config{Stack: "aerial"}, s, &MockOllamaClient{embedding: testEmbedding(1.0)})
	srv := NewServer(h, nil)
	routes := srv.Routes()

	tests := []struct {
		name       string
		method     string
		body       string
		wantStatus int
		wantCount  int
		wantSubstr string
		wantAlias  map[string]string
	}{
		{
			name:       "MatchesEntity",
			method:     http.MethodPost,
			body:       `{"text":"Ask Al about the Go service"}`,
			wantStatus: http.StatusOK,
			wantCount:  1,
			wantSubstr: "Alice (person)",
			wantAlias:  map[string]string{"al": "Alice"},
		},
		{
			name:       "SelfAliasOmitted",
			method:     http.MethodPost,
			body:       `{"text":"Ask Alice about Go"}`,
			wantStatus: http.StatusOK,
			wantCount:  1,
			wantSubstr: "Alice (person)",
		},
		{
			name:       "ExcludedEntityAliasStillResolves",
			method:     http.MethodPost,
			body:       `{"text":"Ask Al about the Go service","exclude_entities":["alice"]}`,
			wantStatus: http.StatusOK,
			wantCount:  0,
			wantAlias:  map[string]string{"al": "Alice"},
		},
		{
			name:       "ExcludesCanonicalName",
			method:     http.MethodPost,
			body:       `{"text":"Ask Al about the Go service","exclude_entities":["alice"]}`,
			wantStatus: http.StatusOK,
			wantCount:  0,
		},
		{
			name:       "ExcludesMatchedAlias",
			method:     http.MethodPost,
			body:       `{"text":"Ask Al and Bob about Go","exclude_entities":["al"]}`,
			wantStatus: http.StatusOK,
			wantCount:  1,
			wantSubstr: "Bob (person)",
		},
		{
			name:       "NoFalseSubstringMatch",
			method:     http.MethodPost,
			body:       `{"text":"We should always run tests"}`,
			wantStatus: http.StatusOK,
			wantCount:  0,
		},
		{
			name:       "InvalidJSONReturns400",
			method:     http.MethodPost,
			body:       `{bad json`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "MissingTextReturns400",
			method:     http.MethodPost,
			body:       `{}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "WrongMethodReturns405",
			method:     http.MethodGet,
			body:       ``,
			wantStatus: http.StatusMethodNotAllowed,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(tc.method, "/entities/match", bytes.NewBufferString(tc.body))
			rec := httptest.NewRecorder()
			routes.ServeHTTP(rec, req)
			assert.Equal(t, tc.wantStatus, rec.Code)

			if tc.wantStatus == http.StatusOK {
				var out MatchEntitiesOutput
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
				assert.Len(t, out.Entities, tc.wantCount)
				if tc.wantAlias != nil {
					assert.Equal(t, tc.wantAlias, out.MatchedAliases)
				}
				if tc.name == "SelfAliasOmitted" {
					assert.Empty(t, out.MatchedAliases)
				}
				if tc.wantCount == 0 {
					assert.Empty(t, out.Context)
				} else {
					assert.Contains(t, out.Context, tc.wantSubstr)
				}
			}
		})
	}
}

func TestToolHandler_MemoryEntities(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	require.NoError(t, s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{
			{CanonicalName: "Alice", Kind: "person", Summary: "Engineering lead", Aliases: []string{"Ally"}},
			{CanonicalName: "Bob", Kind: "person", Summary: "Infra architect"},
			{CanonicalName: "Oakland Lab", Kind: "place", Summary: "Hardware workshop"},
		},
		Edges: []store.EntityEdgeUpsertInput{
			{SourceName: "Alice", TargetName: "Bob", Relation: "works_with"},
		},
		Facts: []store.EntityFactUpsertInput{
			{EntityName: "Alice", FactText: "Prefers Go"},
		},
	}))

	h := NewToolHandler(&config.Config{Stack: "aerial"}, s, &MockOllamaClient{embedding: testEmbedding(1.0)})

	tests := []struct {
		name       string
		args       MemoryEntitiesArgs
		wantCount  int
		wantSubstr string
	}{
		{
			name:       "MatchesByCanonicalName",
			args:       MemoryEntitiesArgs{Query: "  alice  "},
			wantCount:  1,
			wantSubstr: "Alice (person): Engineering lead",
		},
		{
			name:       "MatchesByAlias",
			args:       MemoryEntitiesArgs{Query: "ally"},
			wantCount:  1,
			wantSubstr: "works_with -> Bob",
		},
		{
			name:       "MatchesBySummary",
			args:       MemoryEntitiesArgs{Query: "workshop"},
			wantCount:  1,
			wantSubstr: "Oakland Lab (place)",
		},
		{
			name:       "FiltersByKind",
			args:       MemoryEntitiesArgs{Kind: "  PLACE  "},
			wantCount:  1,
			wantSubstr: "Oakland Lab (place)",
		},
		{
			name:      "EmptyFilterListsAll",
			args:      MemoryEntitiesArgs{},
			wantCount: 3,
		},
		{
			name:      "RespectsExplicitLimit",
			args:      MemoryEntitiesArgs{Limit: 1},
			wantCount: 1,
		},
		{
			name:      "NoMatchesReturnsEmpty",
			args:      MemoryEntitiesArgs{Query: "nonexistent-entity"},
			wantCount: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := h.MemoryEntities(ctx, tc.args)
			require.NoError(t, err)
			assert.Equal(t, tc.wantCount, out.Count)
			assert.Len(t, out.Entities, tc.wantCount)
			if tc.wantCount == 0 {
				assert.Empty(t, out.Context)
			} else if tc.wantSubstr != "" {
				assert.Contains(t, out.Context, tc.wantSubstr)
			}
		})
	}
}

func TestToolHandler_MemoryEntities_StoreError(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	require.NoError(t, db.Close())

	h := NewToolHandler(&config.Config{Stack: "aerial"}, s, &MockOllamaClient{embedding: testEmbedding(1.0)})
	out, err := h.MemoryEntities(context.Background(), MemoryEntitiesArgs{Query: "Alice"})
	require.Error(t, err)
	assert.Empty(t, out.Entities)
	assert.Zero(t, out.Count)
}

func TestToolHandler_MemoryEntities_LimitClamping(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	db := newTestDB(t)
	s := store.NewSQLStore(db)

	entities := make([]store.EntityUpsertInput, 55)
	for i := range entities {
		entities[i] = store.EntityUpsertInput{
			CanonicalName: fmt.Sprintf("Entity-%02d", i),
			Kind:          "device",
		}
	}
	require.NoError(t, s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{Entities: entities}))

	h := NewToolHandler(&config.Config{Stack: "aerial"}, s, &MockOllamaClient{embedding: testEmbedding(1.0)})

	defaultOut, err := h.MemoryEntities(ctx, MemoryEntitiesArgs{})
	require.NoError(t, err)
	assert.Equal(t, 10, defaultOut.Count)
	assert.Len(t, defaultOut.Entities, 10)

	clampedOut, err := h.MemoryEntities(ctx, MemoryEntitiesArgs{Limit: 100})
	require.NoError(t, err)
	assert.Equal(t, 50, clampedOut.Count)
	assert.Len(t, clampedOut.Entities, 50)
}

func TestToolHandler_MemoryEntities_FactsLimit(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := store.NewSQLStore(db)

	facts := make([]store.EntityFactUpsertInput, 105)
	for i := range facts {
		facts[i] = store.EntityFactUpsertInput{
			EntityName: "Atlas",
			FactText:   fmt.Sprintf("Atlas dossier fact %03d", i),
		}
	}
	require.NoError(t, s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{{CanonicalName: "Atlas", Kind: "project"}},
		Facts:    facts,
	}))

	h := NewToolHandler(&config.Config{Stack: "aerial"}, s, &MockOllamaClient{embedding: testEmbedding(1.0)})

	tests := []struct {
		name       string
		factsLimit int
		wantFacts  int
	}{
		{name: "DefaultFifty", factsLimit: 0, wantFacts: 50},
		{name: "ExplicitThree", factsLimit: 3, wantFacts: 3},
		{name: "ClampedAtHundred", factsLimit: 150, wantFacts: 100},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := h.MemoryEntities(ctx, MemoryEntitiesArgs{Query: "Atlas", FactsLimit: tc.factsLimit})
			require.NoError(t, err)
			require.Len(t, out.Entities, 1)
			assert.Len(t, out.Entities[0].Facts, tc.wantFacts)
		})
	}
}

func TestToolHandler_MatchEntities_SharedEmbeddingAndMemory(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := store.NewSQLStore(db)

	matchEmb := testEmbedding(1.0)
	otherEmb := testEmbeddingAt(5, 1.0)

	factID, err := s.InsertFact(ctx, "Alice prefers matcha lattes", matchEmb)
	require.NoError(t, err)
	require.NoError(t, s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{{CanonicalName: "Alice", Kind: "person", Summary: "Lead engineer"}},
		Facts: []store.EntityFactUpsertInput{
			{EntityName: "Alice", FactText: "Alice drinks matcha", Embedding: matchEmb},
			{EntityName: "Alice", FactText: "Alice rides a road bike", Embedding: otherEmb},
		},
	}))

	tests := []struct {
		name              string
		text              string
		includeMemory     bool
		excludeEntities   []string
		nilOllama         bool
		ollamaErr         error
		wantCalls         int
		wantEntities      int
		wantTopEntityFact string
		wantMemoryCount   int
		wantMemoryLine    string
	}{
		{
			name:              "SharedEmbeddingRanksEntityFactsAndInjectsMemory",
			text:              "Ask Alice about matcha",
			includeMemory:     true,
			wantCalls:         1,
			wantEntities:      1,
			wantTopEntityFact: "Alice drinks matcha",
			wantMemoryCount:   1,
			wantMemoryLine:    fmt.Sprintf("- [id:%d] Alice prefers matcha lattes", factID),
		},
		{
			name:            "ExcludeEntitiesFiltersEntityWhileStillRetrievingMemory",
			text:            "Ask Alice about matcha",
			includeMemory:   true,
			excludeEntities: []string{"Alice"},
			wantCalls:       1,
			wantEntities:    0,
			wantMemoryCount: 1,
			wantMemoryLine:  fmt.Sprintf("- [id:%d] Alice prefers matcha lattes", factID),
		},
		{
			name:            "IncludeMemoryFalseSkipsOllamaAndFactSearch",
			text:            "Ask Alice about matcha",
			includeMemory:   false,
			wantCalls:       0,
			wantEntities:    1,
			wantMemoryCount: 0,
		},
		{
			name:            "NoEntityMatchStillRetrievesMemoryWithSingleEmbed",
			text:            "Tell me about matcha",
			includeMemory:   true,
			wantCalls:       1,
			wantEntities:    0,
			wantMemoryCount: 1,
			wantMemoryLine:  fmt.Sprintf("- [id:%d] Alice prefers matcha lattes", factID),
		},
		{
			name:            "OllamaErrorFailsOpenToRecencyWithoutMemory",
			text:            "Ask Alice about matcha",
			includeMemory:   true,
			ollamaErr:       errors.New("ollama offline"),
			wantCalls:       1,
			wantEntities:    1,
			wantMemoryCount: 0,
		},
		{
			name:            "NilOllamaFailsOpenToRecencyWithoutMemory",
			text:            "Ask Alice about matcha",
			includeMemory:   true,
			nilOllama:       true,
			wantCalls:       0,
			wantEntities:    1,
			wantMemoryCount: 0,
		},
		{
			name:            "WhitespaceSkipsOllamaAndFactSearch",
			text:            "   ",
			includeMemory:   true,
			wantCalls:       0,
			wantEntities:    0,
			wantMemoryCount: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mock := &MockOllamaClient{embedding: matchEmb, err: tc.ollamaErr}
			var client store.OllamaClient = mock
			if tc.nilOllama {
				client = nil
			}
			h := NewToolHandler(&config.Config{Stack: "aerial"}, s, client)
			out, matchErr := h.MatchEntities(ctx, tc.text, tc.includeMemory, tc.excludeEntities, nil)
			require.NoError(t, matchErr)
			assert.Equal(t, tc.wantCalls, mock.calls)
			if tc.wantCalls > 0 {
				assert.True(t, mock.lastIsQuery)
				assert.Equal(t, 2, mock.lastMaxRetries)
			}
			assert.Len(t, out.Entities, tc.wantEntities)
			if tc.wantTopEntityFact != "" {
				require.NotEmpty(t, out.Entities[0].Facts)
				assert.Equal(t, tc.wantTopEntityFact, out.Entities[0].Facts[0].FactText)
			}
			assert.Equal(t, tc.wantMemoryCount, out.MemoryCount)
			if tc.wantMemoryLine != "" {
				assert.Contains(t, out.MemoryContext, tc.wantMemoryLine)
			} else {
				assert.Empty(t, out.MemoryContext)
			}
		})
	}
}

func TestToolHandler_MatchEntities_ShortAndLowSignalGates(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	matchEmb := testEmbedding(1.0)
	otherEmb := testEmbeddingAt(5, 1.0)

	_, err := s.InsertFact(ctx, "Alice prefers matcha lattes", matchEmb)
	require.NoError(t, err)
	require.NoError(t, s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{{CanonicalName: "Alice", Kind: "person", Summary: "Lead engineer"}},
		Facts: []store.EntityFactUpsertInput{
			{EntityName: "Alice", FactText: "Alice drinks matcha", Embedding: matchEmb},
			{EntityName: "Alice", FactText: "Alice rides a road bike", Embedding: otherEmb},
		},
	}))

	tests := []struct {
		name              string
		text              string
		memoryQueryText   *string
		wantCalls         int
		wantEntities      int
		wantTopEntityFact string
		wantLastEmbedText string
	}{
		{name: "ShortMessageWithThreeLexemesSkipsOllamaAndMemory", text: "Buy oat milk now"},
		{name: "LongRepeatedFillerSkipsOllamaAndMemory", text: "thanks a lot for that and this"},
		{
			name:            "AuthorNameDoesNotBypassShortAckMemoryGate",
			text:            "alexander_h\nyeah do it",
			memoryQueryText: new("yeah do it"),
			wantCalls:       0,
			wantEntities:    0,
		},
		{
			name:            "EmptyContentWithAuthorOnlySkipsMemory",
			text:            "Alice",
			memoryQueryText: new(""),
			wantCalls:       0,
			wantEntities:    1,
		},
		{
			name:              "LazyAuthorOnlyMatchEmbedsFullText",
			text:              "Alice\nyeah do it",
			memoryQueryText:   new("yeah do it"),
			wantCalls:         1,
			wantEntities:      1,
			wantTopEntityFact: "Alice drinks matcha",
			wantLastEmbedText: "Alice\nyeah do it",
		},
		{
			name:              "ShortMessageNamingEntityEmbedsLazilyWithoutMemory",
			text:              "Ask Alice",
			wantCalls:         1,
			wantEntities:      1,
			wantTopEntityFact: "Alice drinks matcha",
			wantLastEmbedText: "Ask Alice",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mock := &MockOllamaClient{embedding: matchEmb}
			h := NewToolHandler(&config.Config{Stack: "aerial"}, s, mock)
			out, matchErr := h.MatchEntities(ctx, tc.text, true, nil, tc.memoryQueryText)
			require.NoError(t, matchErr)
			assert.Equal(t, tc.wantCalls, mock.calls)
			if tc.wantLastEmbedText != "" {
				assert.Equal(t, tc.wantLastEmbedText, mock.lastText)
			}
			assert.Len(t, out.Entities, tc.wantEntities)
			if tc.wantTopEntityFact != "" {
				require.NotEmpty(t, out.Entities[0].Facts)
				assert.Equal(t, tc.wantTopEntityFact, out.Entities[0].Facts[0].FactText)
			}
			assert.Zero(t, out.MemoryCount)
			assert.Empty(t, out.MemoryContext)
		})
	}
}

type blockingOllamaClient struct {
	calls atomic.Int64
	done  <-chan struct{}
	vec   []float32
}

func (b *blockingOllamaClient) GenerateEmbedding(ctx context.Context, _ string, _ bool, _ int) ([]float32, error) {
	b.calls.Add(1)
	select {
	case <-b.done:
		return b.vec, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestServer_HandleEntitiesMatch_IncludeMemoryOptIn(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	emb := testEmbedding(1.0)
	factID, err := s.InsertFact(ctx, "Alice prefers matcha lattes", emb)
	require.NoError(t, err)
	require.NoError(t, s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{{CanonicalName: "Alice", Kind: "person", Summary: "Lead engineer"}},
	}))

	release := make(chan struct{})
	t.Cleanup(func() { close(release) })

	tests := []struct {
		name            string
		body            string
		blockOllama     bool
		wantOllamaCalls int64
		wantContextSub  string
		wantMemoryCount int
		wantMemorySub   string
	}{
		{
			name:            "DefaultOmittingFlagReturnsEntityContextDespiteBlockedOllama",
			body:            `{"text":"Ask Alice about matcha"}`,
			blockOllama:     true,
			wantOllamaCalls: 0,
			wantContextSub:  "Alice (person): Lead engineer",
			wantMemoryCount: 0,
		},
		{
			name:            "IncludeMemoryTrueReturnsEntityContextAndMemory",
			body:            `{"text":"Ask Alice about matcha","include_memory":true}`,
			wantOllamaCalls: 1,
			wantContextSub:  "Alice (person): Lead engineer",
			wantMemoryCount: 1,
			wantMemorySub:   fmt.Sprintf("- [id:%d] Alice prefers matcha lattes", factID),
		},
		{
			name:            "IncludeMemoryTrueAuthorNameDoesNotBypassMemoryGate",
			body:            `{"text":"alexander_h asks Alice\nyeah do it","memory_query_text":"yeah do it","include_memory":true}`,
			wantOllamaCalls: 1,
			wantContextSub:  "Alice (person): Lead engineer",
			wantMemoryCount: 0,
		},
	}

	// Insert a weak fact (cosine 0.40 against dim-0 queries) so IncludeMemoryTrueReturnsEntityContextAndMemory
	// detects any regression of matchMemoryMinScore (0.55) toward store.DefaultMinScore (0.08).
	weakEmb := testEmbeddingAt(5, 1.0)
	weakEmb[0] = 0.4
	weakEmb[5] = 0.91651514
	_, err = s.InsertFact(ctx, "Weakly related matcha note", weakEmb)
	require.NoError(t, err)

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var ollama store.OllamaClient
			var callCount func() int64
			if tc.blockOllama {
				b := &blockingOllamaClient{done: release, vec: emb}
				ollama = b
				callCount = b.calls.Load
			} else {
				m := &MockOllamaClient{embedding: emb}
				ollama = m
				callCount = func() int64 { return int64(m.calls) }
			}
			routes := NewServer(NewToolHandler(&config.Config{Stack: "aerial"}, s, ollama), nil).Routes()
			reqCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
			defer cancel()
			req := httptest.NewRequest(http.MethodPost, "/entities/match", bytes.NewBufferString(tc.body)).WithContext(reqCtx)
			rec := httptest.NewRecorder()
			routes.ServeHTTP(rec, req)
			require.Equal(t, http.StatusOK, rec.Code)

			var out MatchEntitiesOutput
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
			assert.Equal(t, tc.wantOllamaCalls, callCount())
			assert.Contains(t, out.Context, tc.wantContextSub)
			assert.Equal(t, tc.wantMemoryCount, out.MemoryCount)
			if tc.wantMemorySub != "" {
				assert.Contains(t, out.MemoryContext, tc.wantMemorySub)
			} else {
				assert.Empty(t, out.MemoryContext)
			}
		})
	}
}

func TestToolHandler_MatchEntities_FactSearchErrorFailsOpen(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	require.NoError(t, s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{{CanonicalName: "Alice", Kind: "person", Summary: "Lead engineer"}},
	}))
	execSQL(t, db, sabotageFactSearch)

	mock := &MockOllamaClient{embedding: testEmbedding(1.0)}
	h := NewToolHandler(&config.Config{Stack: "aerial"}, s, mock)
	out, err := h.MatchEntities(ctx, "Ask Alice about deploys", true, nil, nil)
	require.NoError(t, err)
	assert.Len(t, out.Entities, 1)
	assert.Empty(t, out.MemoryContext)
	assert.Zero(t, out.MemoryCount)
	assert.Equal(t, 1, mock.calls)
}

func TestServer_HandleEntitiesGraph(t *testing.T) {
	t.Parallel()

	t.Run("PopulatedAndMethods", func(t *testing.T) {
		t.Parallel()
		db := newTestDB(t)
		s := store.NewSQLStore(db)
		require.NoError(t, s.UpsertEntityGraph(t.Context(), store.EntityGraphUpdate{
			Entities: []store.EntityUpsertInput{
				{CanonicalName: "Alice", Kind: "person", Summary: "Engineering lead", Aliases: []string{"Al"}},
				{CanonicalName: "Bob", Kind: "person", Summary: "Infra architect"},
			},
			Edges: []store.EntityEdgeUpsertInput{
				{SourceName: "Alice", TargetName: "Bob", Relation: "works_with", Notes: "infra"},
			},
			Facts: []store.EntityFactUpsertInput{
				{EntityName: "Alice", FactText: "Prefers Go"},
			},
		}))

		h := NewToolHandler(&config.Config{Stack: "aerial"}, s, &MockOllamaClient{embedding: testEmbedding(1.0)})
		routes := NewServer(h, nil).Routes()

		tests := []struct {
			name          string
			method        string
			wantStatus    int
			wantAllow     string
			wantEntities  int
			wantEdges     int
			wantGraphBody string
		}{
			{
				name:         "GetPopulatedGraph",
				method:       http.MethodGet,
				wantStatus:   http.StatusOK,
				wantEntities: 2,
				wantEdges:    1,
			},
			{
				name:       "PostMethodRejected",
				method:     http.MethodPost,
				wantStatus: http.StatusMethodNotAllowed,
				wantAllow:  "GET",
			},
			{
				name:       "DeleteMethodRejected",
				method:     http.MethodDelete,
				wantStatus: http.StatusMethodNotAllowed,
				wantAllow:  "GET",
			},
		}

		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				req := httptest.NewRequest(tc.method, "/entities/graph", http.NoBody)
				rec := httptest.NewRecorder()
				routes.ServeHTTP(rec, req)
				assert.Equal(t, tc.wantStatus, rec.Code)

				if tc.wantAllow != "" {
					assert.Equal(t, tc.wantAllow, rec.Header().Get("Allow"))
				}
				if tc.wantStatus == http.StatusOK {
					var snap store.EntityGraphSnapshot
					require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &snap))
					assert.Len(t, snap.Entities, tc.wantEntities)
					assert.Len(t, snap.Edges, tc.wantEdges)
					assert.Equal(t, "ok", snap.Status)
				}
			})
		}
	})

	t.Run("EmptyGraphReturnsEmptyArrays", func(t *testing.T) {
		t.Parallel()
		db := newTestDB(t)
		s := store.NewSQLStore(db)
		h := NewToolHandler(&config.Config{Stack: "aerial"}, s, &MockOllamaClient{embedding: testEmbedding(1.0)})
		routes := NewServer(h, nil).Routes()

		req := httptest.NewRequest(http.MethodGet, "/entities/graph", http.NoBody)
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		assert.JSONEq(t, `{"entities":[],"edges":[],"status":"ok"}`, rec.Body.String())
	})

	t.Run("StoreErrorReturns500", func(t *testing.T) {
		t.Parallel()
		db := newTestDB(t)
		s := store.NewSQLStore(db)
		require.NoError(t, db.Close())

		h := NewToolHandler(&config.Config{Stack: "aerial"}, s, &MockOllamaClient{embedding: testEmbedding(1.0)})
		routes := NewServer(h, nil).Routes()

		req := httptest.NewRequest(http.MethodGet, "/entities/graph", http.NoBody)
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
	})
}
