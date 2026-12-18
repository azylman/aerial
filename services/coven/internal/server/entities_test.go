package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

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
	}{
		{
			name:       "MatchesEntity",
			method:     http.MethodPost,
			body:       `{"text":"Ask Al about the Go service"}`,
			wantStatus: http.StatusOK,
			wantCount:  1,
			wantSubstr: "Alice (person)",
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
