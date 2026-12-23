package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	restate "github.com/restatedev/sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/k8sauth"
	"github.com/azylman/aerial/pkg/k8sauthtest"
	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
)

// serverRequestCase is the shared row shape for the Routes and handleMCP tests:
// one request against one handler, asserting status and an optional body substring.
type serverRequestCase struct {
	name       string
	method     string
	path       string
	headers    map[string]string
	body       io.Reader
	counterErr error
	sabotage   string
	wantStatus int
	wantSubstr string
}

// newServerFixture builds a Server over a real store seeded with one fact
// (id 1 "Server fact test", dim 0), applies sabotage, and restores the httpkit
// coverage-flush hooks when the test ends.
func newServerFixture(t *testing.T, sabotage string) *Server {
	t.Helper()
	oldCounters, oldMeta := httpkit.WriteCountersDirFn, httpkit.WriteMetaDirFn
	t.Cleanup(func() { httpkit.WriteCountersDirFn, httpkit.WriteMetaDirFn = oldCounters, oldMeta })

	db := newTestDB(t)
	s := store.NewSQLStore(db)
	_, err := s.InsertFact(context.Background(), "Server fact test", testEmbedding(1.0))
	require.NoError(t, err, "seed")
	execSQL(t, db, sabotage)
	handler := NewToolHandler(&config.Config{}, s, &MockOllamaClient{embedding: testEmbedding(1.0)})
	server := NewServer(handler, func(_ context.Context, threadID, _ string) error {
		if threadID == "th-err" {
			return errors.New("extract error")
		}
		return nil
	})
	return server
}

func assertServerRequest(t *testing.T, handler http.Handler, tc serverRequestCase) {
	t.Helper()
	httpkit.WriteCountersDirFn = func(string) error { return tc.counterErr }
	httpkit.WriteMetaDirFn = func(string) error { return tc.counterErr }

	req := httptest.NewRequest(tc.method, tc.path, tc.body)
	for k, v := range tc.headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	require.Equal(t, tc.wantStatus, rec.Code, "status; body: %s", rec.Body.String())
	if tc.wantSubstr != "" {
		assert.Contains(t, rec.Body.String(), tc.wantSubstr, "response body")
	}
}

func TestServer_Routes(t *testing.T) {
	tests := []serverRequestCase{
		{name: "Health", method: http.MethodGet, path: "/health", wantStatus: http.StatusOK, wantSubstr: `{"status":"ok"}`},
		{name: "CoverageFlush", method: http.MethodGet, path: "/debug/coverage/flush", wantStatus: http.StatusOK},
		{name: "CoverageFlushError", method: http.MethodGet, path: "/debug/coverage/flush", counterErr: errors.New("flush err"), wantStatus: http.StatusInternalServerError},
		{name: "Metrics", method: http.MethodGet, path: "/metrics", wantStatus: http.StatusOK, wantSubstr: "coven_facts_total"},
		{name: "AdminExtractMethodNotAllowed", method: http.MethodGet, path: "/admin/extract", wantStatus: http.StatusMethodNotAllowed},
		{name: "AdminExtractBlankThreadID", method: http.MethodPost, path: "/admin/extract", wantStatus: http.StatusBadRequest},
		{name: "AdminExtractBlankJSONThreadID", method: http.MethodPost, path: "/admin/extract", body: strings.NewReader(`{"thread_id":"   "}`), wantStatus: http.StatusBadRequest},
		{name: "AdminExtractSuccessQuery", method: http.MethodPost, path: "/admin/extract?thread_id=th-1", wantStatus: http.StatusOK, wantSubstr: `{"status":"ok"}`},
		{name: "AdminExtractSuccessBody", method: http.MethodPost, path: "/admin/extract", body: strings.NewReader(`{"thread_id":"th-1"}`), wantStatus: http.StatusOK, wantSubstr: `{"status":"ok"}`},
		{name: "AdminExtractError", method: http.MethodPost, path: "/admin/extract?thread_id=th-err", wantStatus: http.StatusInternalServerError},
		{name: "FactsJSON", method: http.MethodGet, path: "/facts?limit=10&offset=0", wantStatus: http.StatusOK, wantSubstr: `"facts"`},
		{name: "FactsStoreError", method: http.MethodGet, path: "/facts", sabotage: sabotageFacts, wantStatus: http.StatusInternalServerError},
		{name: "FactsMethodNotAllowed", method: http.MethodPost, path: "/facts", wantStatus: http.StatusMethodNotAllowed},
		{name: "MCPRoute", method: http.MethodGet, path: "/mcp", wantStatus: http.StatusOK, wantSubstr: "Aerial Memory MCP Server"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assertServerRequest(t, newServerFixture(t, tc.sabotage).Routes(), tc)
		})
	}
}

func TestServer_Routes_ExtractorRole(t *testing.T) {
	handler := NewToolHandler(&config.Config{Role: "extractor"}, newTestStore(t), &MockOllamaClient{embedding: testEmbedding(1.0)})
	server := NewServer(handler, func(_ context.Context, _, _ string) error {
		return nil
	})
	routes := server.Routes()

	tests := []serverRequestCase{
		{name: "ExtractorHealth", method: http.MethodGet, path: "/health", wantStatus: http.StatusOK, wantSubstr: `{"status":"ok"}`},
		{name: "ExtractorCoverageFlush", method: http.MethodGet, path: "/debug/coverage/flush", wantStatus: http.StatusOK},
		{name: "ExtractorMetrics", method: http.MethodGet, path: "/metrics", wantStatus: http.StatusOK, wantSubstr: "coven_facts_total"},
		{name: "ExtractorAdminExtract", method: http.MethodPost, path: "/admin/extract?thread_id=th-1", wantStatus: http.StatusOK, wantSubstr: `{"status":"ok"}`},
		{name: "ExtractorAdminEmailBackfillBlocked", method: http.MethodGet, path: "/admin/email-backfill", wantStatus: http.StatusNotFound},
		{name: "ExtractorAdminRelationshipsBackfillBlocked", method: http.MethodGet, path: "/admin/relationships-backfill", wantStatus: http.StatusNotFound},
		{name: "ExtractorAdminConsolidateEntityFactsBlocked", method: http.MethodPost, path: "/admin/consolidate-entity-facts", wantStatus: http.StatusNotFound},
		{name: "ExtractorAdminPruneEntityFactsBlocked", method: http.MethodPost, path: "/admin/prune-entity-facts", wantStatus: http.StatusNotFound},
		{name: "ExtractorFactsBlocked", method: http.MethodGet, path: "/facts", wantStatus: http.StatusNotFound},
		{name: "ExtractorAlignmentBlocked", method: http.MethodGet, path: "/alignment/active", wantStatus: http.StatusNotFound},
		{name: "ExtractorIdeasBlocked", method: http.MethodGet, path: "/ideas", wantStatus: http.StatusNotFound},
		{name: "ExtractorIdeaStatusBlocked", method: http.MethodPost, path: "/ideas/1/status", body: strings.NewReader(`{"status":"dismissed"}`), wantStatus: http.StatusNotFound},
		{name: "ExtractorMCPBlocked", method: http.MethodGet, path: "/mcp", wantStatus: http.StatusNotFound},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assertServerRequest(t, routes, tc)
		})
	}
}

// mcpToolCallBody renders a JSON-RPC tools/call request body.
func mcpToolCallBody(id int, name, args string) io.Reader {
	return strings.NewReader(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, id, name, args))
}

func TestServer_HandleMCP(t *testing.T) {
	tests := []serverRequestCase{
		{name: "MCPGetProbe", method: http.MethodGet, path: "/mcp", wantStatus: http.StatusOK, wantSubstr: "Aerial Memory MCP Server"},
		{name: "MCPMethodNotAllowed", method: http.MethodPut, path: "/mcp", wantStatus: http.StatusMethodNotAllowed},
		{name: "MCPEmptyBody", method: http.MethodPost, path: "/mcp", wantStatus: http.StatusBadRequest},
		{name: "MCPReadError", method: http.MethodPost, path: "/mcp", body: &mockErrReadCloser{}, wantStatus: http.StatusBadRequest},
		{name: "MCPDoublePrefixNormalized", method: http.MethodPost, path: "/mcp", body: mcpToolCallBody(1, "memory_memory_search", `{"query":"test"}`), wantStatus: http.StatusOK},
		{name: "MCPStoreToolCall", method: http.MethodPost, path: "/mcp", body: mcpToolCallBody(2, "memory_store", `{"fact_text":"tool call store"}`), wantStatus: http.StatusOK},
		{name: "MCPEntitiesToolCall", method: http.MethodPost, path: "/mcp", body: mcpToolCallBody(3, "memory_entities", `{}`), wantStatus: http.StatusOK, wantSubstr: `"entities"`},
		{name: "MCPToolsListDocumentsAdmissionGate", method: http.MethodPost, path: "/mcp", body: strings.NewReader(`{"jsonrpc":"2.0","id":4,"method":"tools/list","params":{}}`), wantStatus: http.StatusOK, wantSubstr: "admission gate constraints"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assertServerRequest(t, http.HandlerFunc(newServerFixture(t, tc.sabotage).handleMCP), tc)
		})
	}
}

func TestServer_PanicOnNilHandler(t *testing.T) {
	defer func() {
		assert.NotNil(t, recover(), "expected NewServer(nil) to panic")
	}()
	NewServer(nil, nil)
}

func TestFormatSkillCommitAndPRHelpers(t *testing.T) {
	c1 := SkillFileChange{
		RelPath:       "custom-skills/discord/ha/SKILL.md",
		CommitSummary: "update ha",
		Action:        "EDIT",
	}
	c2 := SkillFileChange{
		RelPath:       "custom-skills/common/deploy/SKILL.md",
		CommitSummary: "add deploy",
		Action:        "CREATE",
	}

	tests := []struct {
		name          string
		changes       []SkillFileChange
		targetID      string
		wantCommitSub string
		wantTitle     string
		wantBodySub   string
	}{
		{
			name:          "SingleChange",
			changes:       []SkillFileChange{c1},
			targetID:      "1562837549255495693",
			wantCommitSub: "feat(skills): update ha",
			wantTitle:     "feat(skills): update ha",
			wantBodySub:   `<!-- aerial-pr: {"target_id":"1562837549255495693","vanadis_chunk_id":""} -->`,
		},
		{
			name:          "MultipleChanges",
			changes:       []SkillFileChange{c1, c2},
			targetID:      "",
			wantCommitSub: "feat(skills): update 2 procedural skills",
			wantTitle:     "feat(skills): evolve 2 procedural skills",
			wantBodySub:   `<!-- aerial-pr: {"target_id":"","vanadis_chunk_id":""} -->`,
		},
		{
			name: "RequireReviewChangeClearsTargetIDAndRendersManualReviewBanner",
			changes: []SkillFileChange{{
				RelPath:       "custom-skills/discord/ha/SKILL.md",
				CommitSummary: "update ha",
				Action:        "EDIT",
				RequireReview: true,
				CandidateIDs:  []int64{101},
				Candidates: []store.ProceduralCandidate{{
					ID:          101,
					LoadedSkill: "self-improvement",
					Trigger:     "when running recursive grep",
					Steps:       []string{"pass --exclude-dir=.git"},
					Avoid:       []string{"do not run bare grep -r"},
				}},
			}},
			targetID:      "1562837549255495693",
			wantCommitSub: "feat(skills): update ha",
			wantTitle:     "feat(skills): update ha",
			wantBodySub:   `<!-- aerial-pr: {"target_id":"","vanadis_chunk_id":""} -->`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			commitMsg := formatSkillCommitMessage(tc.changes)
			assert.Contains(t, commitMsg, tc.wantCommitSub, "commitMsg")
			title := formatSkillPRTitle(tc.changes)
			assert.Equal(t, tc.wantTitle, title, "title")
			body := formatSkillPRBody(tc.changes, tc.targetID)
			assert.Contains(t, body, tc.wantBodySub, "body")
		})
	}

	longTrigger := strings.Repeat("x", 1800)
	alertChanges := []SkillFileChange{{
		RelPath:       "custom-skills/discord/ha/SKILL.md",
		CommitSummary: "update ha",
		Action:        "EDIT",
		RequireReview: true,
		CandidateIDs:  []int64{101},
		Candidates: []store.ProceduralCandidate{{
			ID:          101,
			LoadedSkill: "self-improvement",
			Trigger:     longTrigger,
			Steps:       []string{"step 1", "step 2"},
			Avoid:       []string{"avoid 1"},
		}},
	}}
	alertMsg := formatManualReviewPRAlert(42, "example-owner", "example-config", alertChanges)
	assert.LessOrEqual(t, len(alertMsg), 1800, "formatManualReviewPRAlert len")
	assert.Contains(t, alertMsg, "PR [#42](https://github.com/example-owner/example-config/pull/42)", "formatManualReviewPRAlert missing PR link")

	// Test parseDesignerResponse
	parseTests := []struct {
		name       string
		raw        string
		wantErr    bool
		wantAction string
	}{
		{name: "EmptyRaw", raw: "", wantErr: true},
		{name: "NoJSON", raw: "hello world", wantErr: true},
		{name: "MalformedJSON", raw: "{broken json", wantErr: true},
		{name: "ValidJSON", raw: `{"action":"EDIT","name":"foo"}`, wantErr: false, wantAction: "EDIT"},
		{name: "ValidJSONWithMarkdownPrefix", raw: "```json\n{\"action\":\"CREATE\",\"name\":\"bar\"}\n```", wantErr: false, wantAction: "CREATE"},
	}

	for _, tc := range parseTests {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := parseDesignerResponse(tc.raw)
			if tc.wantErr {
				require.Error(t, err, "parseDesignerResponse(%q)", tc.raw)
			} else {
				require.NoError(t, err, "parseDesignerResponse(%q)", tc.raw)
			}
			if tc.wantErr {
				return
			}
			assert.Equal(t, tc.wantAction, resp.Action, "Action")
		})
	}
}

func TestServer_Metrics_Table(t *testing.T) {
	s := newTestStore(t)
	for _, text := range []string{"Metric fact 1", "Metric fact 2"} {
		_, err := s.InsertFact(context.Background(), text, testEmbedding(1.0))
		require.NoError(t, err, "seed")
	}
	handler := NewToolHandler(&config.Config{}, s, &MockOllamaClient{embedding: testEmbedding(1.0)})
	server := NewServer(handler, nil)
	nilStoreServer := &Server{handler: &ToolHandler{}}

	httpkit.RegisterCollector(FactsTotal)

	RecordOperation("search", "success", 0.01)
	RecordOperation("search", "error", 0.02)
	RecordOperation("store", "success", 0.03)
	RecordOperation("store", "error", 0.04)
	RecordOperation("forget", "success", 0.05)
	RecordOperation("context", "success", 0.06)
	RecordOperation("extract", "success", 0.07)
	RecordOperation("consolidate", "success", 0.08)

	RecordFactStored("inserted")
	RecordFactStored("updated")
	RecordFactStored("reinforced")
	RecordFactStored("deleted")

	tests := []struct {
		name           string
		server         *Server
		method         string
		url            string
		wantStatus     int
		wantSubstrings []string
	}{
		{
			name:       "valid metrics with facts total and operations",
			server:     server,
			method:     http.MethodGet,
			url:        "/metrics",
			wantStatus: http.StatusOK,
			wantSubstrings: []string{
				"coven_facts_total 2",
				"coven_operations_total",
				`coven_operations_total{op="search",status="success"}`,
				`coven_operations_total{op="search",status="error"}`,
				`coven_operations_total{op="store",status="success"}`,
				`coven_operations_total{op="store",status="error"}`,
				`coven_operations_total{op="forget",status="success"}`,
				`coven_operations_total{op="context",status="success"}`,
				`coven_operations_total{op="extract",status="success"}`,
				`coven_operations_total{op="consolidate",status="success"}`,
				"coven_operation_duration_seconds",
				"coven_facts_stored_total",
				`coven_facts_stored_total{action="inserted"}`,
				`coven_facts_stored_total{action="updated"}`,
				`coven_facts_stored_total{action="reinforced"}`,
				`coven_facts_stored_total{action="deleted"}`,
			},
		},
		{
			name:       "nil store server serves metrics ok",
			server:     nilStoreServer,
			method:     http.MethodGet,
			url:        "/metrics",
			wantStatus: http.StatusOK,
			wantSubstrings: []string{
				"coven_facts_total",
				"coven_operations_total",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, tc.url, http.NoBody)
			tc.server.handleMetrics(rec, req)
			require.Equal(t, tc.wantStatus, rec.Code, "handleMetrics() status; body: %s", rec.Body.String())
			body := rec.Body.String()
			for _, sub := range tc.wantSubstrings {
				assert.Contains(t, body, sub, "expected body to contain substring")
			}
		})
	}
}

const serverAuthUser = "system:serviceaccount:default:eri-agent-alpha"

// serverAuthAllowed returns a fake API server that authenticates and authorizes every request.
func serverAuthAllowed() *k8sauthtest.RoundTripper {
	return &k8sauthtest.RoundTripper{AuthBody: k8sauthtest.TokenReview(serverAuthUser), SARBody: k8sauthtest.SAR(true, "")}
}

// serverAuthDenied returns a fake API server that authenticates every request and denies it with reason.
func serverAuthDenied(reason string) *k8sauthtest.RoundTripper {
	return &k8sauthtest.RoundTripper{AuthBody: k8sauthtest.TokenReview(serverAuthUser), SARBody: k8sauthtest.SAR(false, reason)}
}

func newServerFixtureWithAuth(t *testing.T, authCfg k8sauth.Config) *Server {
	t.Helper()
	oldCounters, oldMeta := httpkit.WriteCountersDirFn, httpkit.WriteMetaDirFn
	t.Cleanup(func() { httpkit.WriteCountersDirFn, httpkit.WriteMetaDirFn = oldCounters, oldMeta })

	s := newTestStore(t)
	_, err := s.InsertFact(context.Background(), "Server fact test", testEmbedding(1.0))
	require.NoError(t, err, "seed")
	handler := NewToolHandler(&config.Config{Stack: config.DefaultStack, Auth: authCfg}, s, &MockOllamaClient{embedding: testEmbedding(1.0)})
	server := NewServer(handler, func(_ context.Context, threadID, _ string) error {
		if threadID == "th-err" {
			return errors.New("extract failed")
		}
		return nil
	})
	server.SetLLMClient(func(_ context.Context, _ string) (string, error) {
		return `{"merges":[],"prune_aliases":[]}`, nil
	})
	return server
}

type authEndpointTestCase struct {
	name       string
	method     string
	path       string
	body       io.Reader
	header     map[string]string
	rt         *k8sauthtest.RoundTripper
	wantStatus int
	wantSubstr string
}

func runAuthEndpointTests(t *testing.T, trDefault *k8sauthtest.RoundTripper, tests []authEndpointTestCase) {
	t.Helper()
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rt := trDefault
			if tc.rt != nil {
				rt = tc.rt
			}
			server := newServerFixtureWithAuth(t, k8sauthtest.Config(t, rt))
			req := httptest.NewRequest(tc.method, tc.path, tc.body)
			for k, v := range tc.header {
				req.Header.Set(k, v)
			}
			rec := httptest.NewRecorder()
			server.Routes().ServeHTTP(rec, req)

			require.Equal(t, tc.wantStatus, rec.Code, "status; body: %s", rec.Body.String())
			if tc.wantSubstr != "" {
				assert.Contains(t, rec.Body.String(), tc.wantSubstr, "response body")
			}
		})
	}
}

func TestServer_Auth_Endpoints_ExemptAndUnauthorized(t *testing.T) {
	trSuccess := serverAuthAllowed()
	trUnauth := &k8sauthtest.RoundTripper{AuthBody: `{"apiVersion":"authentication.k8s.io/v1","kind":"TokenReview","status":{"authenticated":false,"error":"token expired"}}`}

	tests := []authEndpointTestCase{
		{
			name:       "health is exempt from auth",
			method:     http.MethodGet,
			path:       "/health",
			wantStatus: http.StatusOK,
		},
		{
			name:       "metrics is exempt from auth",
			method:     http.MethodGet,
			path:       "/metrics",
			wantStatus: http.StatusOK,
		},
		{
			name:       "missing token returns 401",
			method:     http.MethodGet,
			path:       "/facts",
			wantStatus: http.StatusUnauthorized,
			wantSubstr: "missing Authorization header",
		},
		{
			name:       "entities graph missing token returns 401",
			method:     http.MethodGet,
			path:       "/entities/graph",
			wantStatus: http.StatusUnauthorized,
			wantSubstr: "missing Authorization header",
		},
		{
			name:       "invalid token returns 401",
			method:     http.MethodGet,
			path:       "/facts",
			header:     map[string]string{"Authorization": "Bearer bad-token"},
			rt:         trUnauth,
			wantStatus: http.StatusUnauthorized,
			wantSubstr: "token expired",
		},
	}
	runAuthEndpointTests(t, trSuccess, tests)
}

func TestServer_Auth_Endpoints_AuthorizedAndForbidden(t *testing.T) {
	trSuccess := serverAuthAllowed()
	trDenied := serverAuthDenied("access denied by test policy")

	tests := []authEndpointTestCase{
		{
			name:       "facts allowed returns 200",
			method:     http.MethodGet,
			path:       "/facts",
			header:     map[string]string{"Authorization": "Bearer valid-token"},
			rt:         trSuccess,
			wantStatus: http.StatusOK,
			wantSubstr: `"facts"`,
		},
		{
			name:       "facts denied returns 403",
			method:     http.MethodGet,
			path:       "/facts",
			header:     map[string]string{"Authorization": "Bearer valid-token"},
			rt:         trDenied,
			wantStatus: http.StatusForbidden,
			wantSubstr: "access denied by test policy",
		},
		{
			name:       "entities graph allowed returns 200",
			method:     http.MethodGet,
			path:       "/entities/graph",
			header:     map[string]string{"Authorization": "Bearer valid-token"},
			rt:         trSuccess,
			wantStatus: http.StatusOK,
			wantSubstr: `"entities"`,
		},
		{
			name:       "entities graph denied returns 403",
			method:     http.MethodGet,
			path:       "/entities/graph",
			header:     map[string]string{"Authorization": "Bearer valid-token"},
			rt:         trDenied,
			wantStatus: http.StatusForbidden,
			wantSubstr: "access denied by test policy",
		},
		{
			name:       "admin extract allowed returns 200",
			method:     http.MethodPost,
			path:       "/admin/extract?thread_id=th-1",
			header:     map[string]string{"Authorization": "Bearer valid-token"},
			rt:         trSuccess,
			wantStatus: http.StatusOK,
			wantSubstr: `{"status":"ok"}`,
		},
		{
			name:       "admin extract denied returns 403",
			method:     http.MethodPost,
			path:       "/admin/extract?thread_id=th-1",
			header:     map[string]string{"Authorization": "Bearer valid-token"},
			rt:         trDenied,
			wantStatus: http.StatusForbidden,
			wantSubstr: "access denied by test policy",
		},
		{
			name:       "admin consolidate edges allowed returns 200",
			method:     http.MethodPost,
			path:       "/admin/consolidate-edges",
			header:     map[string]string{"Authorization": "Bearer valid-token"},
			rt:         trSuccess,
			wantStatus: http.StatusOK,
			wantSubstr: `"merged_edges":0`,
		},
		{
			name:       "admin consolidate edges denied returns 403",
			method:     http.MethodPost,
			path:       "/admin/consolidate-edges",
			header:     map[string]string{"Authorization": "Bearer valid-token"},
			rt:         trDenied,
			wantStatus: http.StatusForbidden,
			wantSubstr: "access denied by test policy",
		},
		{
			name:       "admin consolidate edges method not allowed returns 405",
			method:     http.MethodGet,
			path:       "/admin/consolidate-edges",
			header:     map[string]string{"Authorization": "Bearer valid-token"},
			rt:         trSuccess,
			wantStatus: http.StatusMethodNotAllowed,
			wantSubstr: "Method not allowed",
		},
		{
			name:       "alignment active allowed returns 200",
			method:     http.MethodGet,
			path:       "/alignment/active",
			header:     map[string]string{"Authorization": "Bearer valid-token"},
			rt:         trSuccess,
			wantStatus: http.StatusOK,
			wantSubstr: `"open_repairs"`,
		},
		{
			name:       "alignment active denied returns 403",
			method:     http.MethodGet,
			path:       "/alignment/active",
			header:     map[string]string{"Authorization": "Bearer valid-token"},
			rt:         trDenied,
			wantStatus: http.StatusForbidden,
			wantSubstr: "access denied by test policy",
		},
		{
			name:       "ideas allowed returns 200",
			method:     http.MethodGet,
			path:       "/ideas",
			header:     map[string]string{"Authorization": "Bearer valid-token"},
			rt:         trSuccess,
			wantStatus: http.StatusOK,
			wantSubstr: `"ideas"`,
		},
		{
			name:       "ideas denied returns 403",
			method:     http.MethodGet,
			path:       "/ideas",
			header:     map[string]string{"Authorization": "Bearer valid-token"},
			rt:         trDenied,
			wantStatus: http.StatusForbidden,
			wantSubstr: "access denied by test policy",
		},
		{
			name:       "idea status denied returns 403",
			method:     http.MethodPost,
			path:       "/ideas/1/status",
			body:       strings.NewReader(`{"status":"dismissed"}`),
			header:     map[string]string{"Authorization": "Bearer valid-token"},
			rt:         trDenied,
			wantStatus: http.StatusForbidden,
			wantSubstr: "access denied by test policy",
		},
	}
	runAuthEndpointTests(t, trSuccess, tests)
}

func TestServer_Auth_MCPTools(t *testing.T) {
	trSuccess := serverAuthAllowed()
	trDenied := serverAuthDenied("operation forbidden")

	tests := []struct {
		name       string
		toolName   string
		toolArgs   string
		rt         *k8sauthtest.RoundTripper
		wantSubstr string
	}{
		{
			name:       "memory search allowed returns results",
			toolName:   "memory_search",
			toolArgs:   `{"query":"test"}`,
			rt:         trSuccess,
			wantSubstr: `"facts"`,
		},
		{
			name:       "memory search denied returns error",
			toolName:   "memory_search",
			toolArgs:   `{"query":"test"}`,
			rt:         trDenied,
			wantSubstr: "operation forbidden",
		},
		{
			name:       "memory store allowed with target agent stamps source",
			toolName:   "memory_store",
			toolArgs:   `{"fact_text":"Durable test fact for agent-alpha","target_agent":"agent-alpha"}`,
			rt:         trSuccess,
			wantSubstr: `"status":"success"`,
		},
		{
			name:       "memory store denied returns error",
			toolName:   "memory_store",
			toolArgs:   `{"fact_text":"Durable test fact for agent-alpha","target_agent":"agent-alpha"}`,
			rt:         trDenied,
			wantSubstr: "operation forbidden",
		},
		{
			name:       "memory entities allowed returns results",
			toolName:   "memory_entities",
			toolArgs:   `{}`,
			rt:         trSuccess,
			wantSubstr: `"entities"`,
		},
		{
			name:       "memory entities denied returns error",
			toolName:   "memory_entities",
			toolArgs:   `{}`,
			rt:         trDenied,
			wantSubstr: "operation forbidden",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server := newServerFixtureWithAuth(t, k8sauthtest.Config(t, tc.rt))
			body := mcpToolCallBody(1, tc.toolName, tc.toolArgs)
			req := httptest.NewRequest(http.MethodPost, "/mcp", body)
			req.Header.Set("Authorization", "Bearer valid-token")
			rec := httptest.NewRecorder()
			server.Routes().ServeHTTP(rec, req)

			require.Equal(t, http.StatusOK, rec.Code, "status; body: %s", rec.Body.String())
			if tc.wantSubstr != "" {
				assert.Contains(t, rec.Body.String(), tc.wantSubstr, "response body")
			}
		})
	}
}

func TestServer_AlignmentAndIdeasEndpoints(t *testing.T) {
	ctx := t.Context()
	db := newTestDB(t)
	s := store.NewSQLStore(db)

	require.NoError(t, s.UpsertAlignmentSynthesis(ctx, "aerial", "Keep replies concise."))
	_, err := s.UpsertAlignmentRepair(ctx, "aerial", "Do not echo raw tool receipts", "th-1")
	require.NoError(t, err)

	ideaID, err := s.UpsertCuratedIdea(ctx, store.CuratedIdea{
		Agent:            "aerial",
		Title:            "Automate weekly digest",
		Summary:          "Summarize open tasks on Sunday",
		FeasibilityScore: 0.9,
		FitScore:         0.8,
		NoveltyScore:     0.7,
		DedupHash:        "hash-1",
	})
	require.NoError(t, err)

	handler := NewToolHandler(&config.Config{}, s, &MockOllamaClient{embedding: testEmbedding(1.0)})
	srv := NewServer(handler, func(_ context.Context, _, _ string) error { return nil })
	routes := srv.Routes()

	tests := []serverRequestCase{
		{name: "AlignmentActiveOK", method: http.MethodGet, path: "/alignment/active", wantStatus: http.StatusOK, wantSubstr: "Keep replies concise."},
		{name: "AlignmentActiveOtherAgentEmpty", method: http.MethodGet, path: "/alignment/active?agent=miorine", wantStatus: http.StatusOK, wantSubstr: `"synthesis":""`},
		{name: "AlignmentActiveMethodNotAllowed", method: http.MethodPost, path: "/alignment/active", wantStatus: http.StatusMethodNotAllowed},
		{name: "IdeasListOK", method: http.MethodGet, path: "/ideas?limit=5", wantStatus: http.StatusOK, wantSubstr: "Automate weekly digest"},
		{name: "IdeasInvalidLimit", method: http.MethodGet, path: "/ideas?limit=0", wantStatus: http.StatusBadRequest},
		{name: "IdeasMethodNotAllowed", method: http.MethodPost, path: "/ideas", wantStatus: http.StatusMethodNotAllowed},
		{name: "IdeaStatusInvalidID", method: http.MethodPost, path: "/ideas/abc/status", body: strings.NewReader(`{"status":"dismissed"}`), wantStatus: http.StatusBadRequest},
		{name: "IdeaStatusZeroID", method: http.MethodPost, path: "/ideas/0/status", body: strings.NewReader(`{"status":"dismissed"}`), wantStatus: http.StatusBadRequest},
		{name: "IdeaStatusInvalidJSON", method: http.MethodPost, path: fmt.Sprintf("/ideas/%d/status", ideaID), body: strings.NewReader(`{`), wantStatus: http.StatusBadRequest},
		{name: "IdeaStatusNilBody", method: http.MethodPost, path: fmt.Sprintf("/ideas/%d/status", ideaID), body: nil, wantStatus: http.StatusBadRequest},
		{name: "IdeaStatusInvalidValue", method: http.MethodPost, path: fmt.Sprintf("/ideas/%d/status", ideaID), body: strings.NewReader(`{"status":"archived"}`), wantStatus: http.StatusBadRequest},
		{name: "IdeaStatusCrossAgentNotFound", method: http.MethodPost, path: fmt.Sprintf("/ideas/%d/status", ideaID), body: strings.NewReader(`{"status":"dismissed","agent":"miorine"}`), wantStatus: http.StatusNotFound},
		{name: "IdeaStatusQueryAgentNotFound", method: http.MethodPost, path: fmt.Sprintf("/ideas/%d/status?agent=miorine", ideaID), body: strings.NewReader(`{"status":"dismissed"}`), wantStatus: http.StatusNotFound},
		{name: "IdeaStatusMethodNotAllowed", method: http.MethodGet, path: fmt.Sprintf("/ideas/%d/status", ideaID), wantStatus: http.StatusMethodNotAllowed},
		{name: "IdeaStatusAcceptOK", method: http.MethodPost, path: fmt.Sprintf("/ideas/%d/status", ideaID), body: strings.NewReader(`{"status":"accepted"}`), wantStatus: http.StatusOK, wantSubstr: `"idea_status":"accepted"`},
		{name: "IdeaStatusDismissOK", method: http.MethodPost, path: fmt.Sprintf("/ideas/%d/status", ideaID), body: strings.NewReader(`{"status":"dismissed"}`), wantStatus: http.StatusOK, wantSubstr: `"idea_status":"dismissed"`},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assertServerRequest(t, routes, tc)
		})
	}

	// Closed DB error paths return 500.
	require.NoError(t, db.Close())
	errTests := []serverRequestCase{
		{name: "AlignmentActiveStoreError", method: http.MethodGet, path: "/alignment/active", wantStatus: http.StatusInternalServerError},
		{name: "IdeasStoreError", method: http.MethodGet, path: "/ideas", wantStatus: http.StatusInternalServerError},
		{name: "IdeaStatusStoreError", method: http.MethodPost, path: fmt.Sprintf("/ideas/%d/status", ideaID), body: strings.NewReader(`{"status":"dismissed"}`), wantStatus: http.StatusInternalServerError},
	}
	for _, tc := range errTests {
		t.Run(tc.name, func(t *testing.T) {
			assertServerRequest(t, routes, tc)
		})
	}
}

func TestServer_AdminEmailBackfill_MethodsAndHooks(t *testing.T) {
	t.Parallel()

	handler := NewToolHandler(&config.Config{}, newTestStore(t), &MockOllamaClient{embedding: testEmbedding(1.0)})
	srv := NewServer(handler, nil)

	// Unconfigured hooks return 503.
	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		req := httptest.NewRequest(method, "/admin/email-backfill", http.NoBody)
		rec := httptest.NewRecorder()
		srv.Routes().ServeHTTP(rec, req)
		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	}

	var gotReq StartBackfillRequest
	var gotStartReqID, gotCancelReqID string
	srv.SetBackfillHooks(BackfillHooks{
		Start: func(_ context.Context, req StartBackfillRequest, requestID string) (EmailBackfillStatus, error) {
			gotReq = req
			gotStartReqID = requestID
			return backfillStatusFromState(EmailBackfillState{RunID: "run-1", Active: true, Phase: backfillPhaseSent}, 0), nil
		},
		Status: func(_ context.Context) (EmailBackfillStatus, error) {
			return backfillStatusFromState(EmailBackfillState{RunID: "run-1", Active: true}, 7), nil
		},
		Cancel: func(_ context.Context, requestID string) (EmailBackfillStatus, error) {
			gotCancelReqID = requestID
			return backfillStatusFromState(EmailBackfillState{RunID: "run-1", Active: false}, 0), nil
		},
	})
	routes := srv.Routes()

	// POST with valid body & X-Request-ID.
	postReq := httptest.NewRequest(http.MethodPost, "/admin/email-backfill", strings.NewReader(`{"days":30,"batch_limit":2}`))
	postReq.Header.Set("X-Request-ID", "req-start-1")
	postRec := httptest.NewRecorder()
	routes.ServeHTTP(postRec, postReq)
	require.Equal(t, http.StatusOK, postRec.Code)
	assert.Equal(t, 30, gotReq.Days)
	assert.Equal(t, 2, gotReq.BatchLimit)
	assert.Equal(t, "req-start-1", gotStartReqID)
	assert.Contains(t, postRec.Body.String(), `"run_id":"run-1"`)

	// POST with invalid JSON returns 400.
	badReq := httptest.NewRequest(http.MethodPost, "/admin/email-backfill", strings.NewReader(`{bad`))
	badRec := httptest.NewRecorder()
	routes.ServeHTTP(badRec, badReq)
	assert.Equal(t, http.StatusBadRequest, badRec.Code)

	// GET returns status.
	getReq := httptest.NewRequest(http.MethodGet, "/admin/email-backfill", http.NoBody)
	getRec := httptest.NewRecorder()
	routes.ServeHTTP(getRec, getReq)
	require.Equal(t, http.StatusOK, getRec.Code)
	assert.Contains(t, getRec.Body.String(), `"seen_thread_count":7`)

	// DELETE cancels backfill with X-Request-ID.
	delReq := httptest.NewRequest(http.MethodDelete, "/admin/email-backfill", http.NoBody)
	delReq.Header.Set("X-Request-ID", "req-cancel-1")
	delRec := httptest.NewRecorder()
	routes.ServeHTTP(delRec, delReq)
	require.Equal(t, http.StatusOK, delRec.Code)
	assert.Equal(t, "req-cancel-1", gotCancelReqID)
	assert.Contains(t, delRec.Body.String(), `"active":false`)

	// Unsupported method returns 405.
	putReq := httptest.NewRequest(http.MethodPut, "/admin/email-backfill", http.NoBody)
	putRec := httptest.NewRecorder()
	routes.ServeHTTP(putRec, putReq)
	assert.Equal(t, http.StatusMethodNotAllowed, putRec.Code)
}

func assertAdminBackfillRBAC(t *testing.T, path string) {
	t.Helper()
	tests := []struct {
		name       string
		method     string
		allow      bool
		wantStatus int
	}{
		{name: "POST allowed", method: http.MethodPost, allow: true, wantStatus: http.StatusOK},
		{name: "POST denied", method: http.MethodPost, allow: false, wantStatus: http.StatusForbidden},
		{name: "GET allowed", method: http.MethodGet, allow: true, wantStatus: http.StatusOK},
		{name: "GET denied", method: http.MethodGet, allow: false, wantStatus: http.StatusForbidden},
		{name: "DELETE allowed", method: http.MethodDelete, allow: true, wantStatus: http.StatusOK},
		{name: "DELETE denied", method: http.MethodDelete, allow: false, wantStatus: http.StatusForbidden},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var rt *k8sauthtest.RoundTripper
			if tc.allow {
				rt = serverAuthAllowed()
			} else {
				rt = serverAuthDenied("denied")
			}
			srv := newServerFixtureWithAuth(t, k8sauthtest.Config(t, rt))
			srv.SetBackfillHooks(BackfillHooks{
				Start: func(_ context.Context, _ StartBackfillRequest, _ string) (EmailBackfillStatus, error) {
					return EmailBackfillStatus{}, nil
				},
				Status: func(_ context.Context) (EmailBackfillStatus, error) { return EmailBackfillStatus{}, nil },
				Cancel: func(_ context.Context, _ string) (EmailBackfillStatus, error) { return EmailBackfillStatus{}, nil },
			})
			srv.SetRelationshipBackfillHooks(RelationshipBackfillHooks{
				Start: func(_ context.Context, _ StartRelationshipBackfillRequest, _ string) (RelationshipBackfillState, error) {
					return RelationshipBackfillState{}, nil
				},
				Status: func(_ context.Context) (RelationshipBackfillState, error) { return RelationshipBackfillState{}, nil },
				Cancel: func(_ context.Context, _ string) (RelationshipBackfillState, error) {
					return RelationshipBackfillState{}, nil
				},
			})
			srv.SetHindsightBackfillHooks(HindsightBackfillHooks{
				Start: func(_ context.Context, _ StartHindsightBackfillRequest, _ string) (HindsightBackfillStatus, error) {
					return HindsightBackfillStatus{}, nil
				},
				Status: func(_ context.Context) (HindsightBackfillStatus, error) { return HindsightBackfillStatus{}, nil },
				Cancel: func(_ context.Context, _ string) (HindsightBackfillStatus, error) {
					return HindsightBackfillStatus{}, nil
				},
			})
			req := httptest.NewRequest(tc.method, path, http.NoBody)
			req.Header.Set("Authorization", "Bearer valid-token")
			rec := httptest.NewRecorder()
			srv.Routes().ServeHTTP(rec, req)
			assert.Equal(t, tc.wantStatus, rec.Code, "body: %s", rec.Body.String())
		})
	}
}

func TestServer_AdminEmailBackfill_RBAC(t *testing.T) {
	assertAdminBackfillRBAC(t, "/admin/email-backfill")
}

func TestServer_AdminRelationshipsBackfill_RBAC(t *testing.T) {
	assertAdminBackfillRBAC(t, "/admin/relationships-backfill")
}

func TestServer_AdminRelationshipsBackfill(t *testing.T) {
	t.Parallel()

	s := newTestStore(t)
	h := NewToolHandler(&config.Config{}, s, &MockOllamaClient{embedding: testEmbedding(1.0)})
	srv := NewServer(h, nil)
	routes := srv.Routes()

	// Unconfigured hooks return 503.
	for _, method := range []string{http.MethodPost, http.MethodGet, http.MethodDelete} {
		req := httptest.NewRequest(method, "/admin/relationships-backfill", http.NoBody)
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusServiceUnavailable, rec.Code, "method=%s body=%s", method, rec.Body.String())
	}

	var gotStartReq StartRelationshipBackfillRequest
	var gotStartReqID string
	var gotCancelReqID string
	startCalled := false
	srv.SetRelationshipBackfillHooks(RelationshipBackfillHooks{
		Start: func(_ context.Context, req StartRelationshipBackfillRequest, requestID string) (RelationshipBackfillState, error) {
			startCalled = true
			gotStartReq = req
			gotStartReqID = requestID
			return RelationshipBackfillState{RunID: "rb-1", Active: true, AfterRowID: req.AfterRowID, EndRowID: req.EndRowID, CursorRowID: req.AfterRowID}, nil
		},
		Status: func(_ context.Context) (RelationshipBackfillState, error) {
			return RelationshipBackfillState{RunID: "rb-1", Active: true, EndRowID: 100, CursorRowID: 42}, nil
		},
		Cancel: func(_ context.Context, requestID string) (RelationshipBackfillState, error) {
			gotCancelReqID = requestID
			return RelationshipBackfillState{RunID: "rb-1", Active: false}, nil
		},
	})
	routes = srv.Routes()

	// Invalid JSON returns 400 without calling hook.
	badReq := httptest.NewRequest(http.MethodPost, "/admin/relationships-backfill", strings.NewReader(`{not-json`))
	badRec := httptest.NewRecorder()
	routes.ServeHTTP(badRec, badReq)
	require.Equal(t, http.StatusBadRequest, badRec.Code)
	assert.False(t, startCalled)

	// Out-of-bounds params fast-fail 400 without calling hook.
	for _, body := range []string{
		`{"after_row_id":-1}`,
		`{"after_row_id":10,"end_row_id":10}`,
		`{"max_threads_per_batch":26}`,
		`{"max_messages_per_batch":5}`,
		`{"pace_seconds":1}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/admin/relationships-backfill", strings.NewReader(body))
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, req)
		require.Equal(t, http.StatusBadRequest, rec.Code, "body=%s resp=%s", body, rec.Body.String())
		assert.False(t, startCalled)
	}

	// POST starts backfill with X-Request-ID.
	postReq := httptest.NewRequest(http.MethodPost, "/admin/relationships-backfill", strings.NewReader(`{"after_row_id":5,"end_row_id":100,"max_threads_per_batch":4,"max_messages_per_batch":50,"pace_seconds":20}`))
	postReq.Header.Set("X-Request-ID", "req-rb-start-1")
	postRec := httptest.NewRecorder()
	routes.ServeHTTP(postRec, postReq)
	require.Equal(t, http.StatusOK, postRec.Code, "body: %s", postRec.Body.String())
	assert.True(t, startCalled)
	assert.Equal(t, int64(5), gotStartReq.AfterRowID)
	assert.Equal(t, int64(100), gotStartReq.EndRowID)
	assert.Equal(t, "req-rb-start-1", gotStartReqID)

	// GET returns status.
	getReq := httptest.NewRequest(http.MethodGet, "/admin/relationships-backfill", http.NoBody)
	getRec := httptest.NewRecorder()
	routes.ServeHTTP(getRec, getReq)
	require.Equal(t, http.StatusOK, getRec.Code)
	assert.Contains(t, getRec.Body.String(), `"cursor_row_id":42`)

	// DELETE cancels backfill with X-Request-ID.
	delReq := httptest.NewRequest(http.MethodDelete, "/admin/relationships-backfill", http.NoBody)
	delReq.Header.Set("X-Request-ID", "req-rb-cancel-1")
	delRec := httptest.NewRecorder()
	routes.ServeHTTP(delRec, delReq)
	require.Equal(t, http.StatusOK, delRec.Code)
	assert.Equal(t, "req-rb-cancel-1", gotCancelReqID)
	assert.Contains(t, delRec.Body.String(), `"active":false`)

	// Unsupported method returns 405.
	putReq := httptest.NewRequest(http.MethodPut, "/admin/relationships-backfill", http.NoBody)
	putRec := httptest.NewRecorder()
	routes.ServeHTTP(putRec, putReq)
	assert.Equal(t, http.StatusMethodNotAllowed, putRec.Code)
}

func TestServer_AdminRelationshipsBackfill_ErrorMapping(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		statusCode int
		wantStatus int
	}{
		{name: "ingress_400", statusCode: http.StatusBadRequest, wantStatus: http.StatusBadRequest},
		{name: "ingress_404", statusCode: http.StatusNotFound, wantStatus: http.StatusNotFound},
		{name: "ingress_412", statusCode: http.StatusPreconditionFailed, wantStatus: http.StatusPreconditionFailed},
		{name: "ingress_503_maps_500", statusCode: http.StatusServiceUnavailable, wantStatus: http.StatusInternalServerError},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mockRestate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.statusCode)
				_, writeErr := fmt.Fprintf(w, `{"message":"boom %d"}`, tc.statusCode)
				assert.NoError(t, writeErr)
			}))
			defer mockRestate.Close()

			cfg := &config.Config{Stack: "aerial", RestateIngressURL: mockRestate.URL}
			worker := NewWorker(WorkerConfig{Stack: "aerial", RestateIngressURL: mockRestate.URL, HTTPClient: mockRestate.Client()})
			srv := NewServer(NewToolHandler(cfg, newTestStore(t), &MockOllamaClient{embedding: testEmbedding(1.0)}), nil)
			srv.SetRelationshipBackfillHooks(newRelationshipBackfillHooks(cfg, worker))

			req := httptest.NewRequest(http.MethodPost, "/admin/relationships-backfill", strings.NewReader(`{"end_row_id":10}`))
			rec := httptest.NewRecorder()
			srv.Routes().ServeHTTP(rec, req)
			require.Equal(t, tc.wantStatus, rec.Code, "body: %s", rec.Body.String())
		})
	}

	// Terminal error codes returned directly by hooks also map to matching HTTP status codes.
	for _, code := range []int{http.StatusBadRequest, http.StatusNotFound, http.StatusPreconditionFailed} {
		assert.Equal(t, code, restateHTTPStatus(restate.ToTerminalError(errors.New("terminal"), restate.WithErrorCode(restate.Code(code)))))
	}
	assert.Equal(t, http.StatusInternalServerError, restateHTTPStatus(errors.New("plain error")))

	// GET status error maps Restate terminal code through serveRelationshipBackfillAction.
	srvErr := NewServer(NewToolHandler(&config.Config{}, newTestStore(t), &MockOllamaClient{embedding: testEmbedding(1.0)}), nil)
	srvErr.SetRelationshipBackfillHooks(RelationshipBackfillHooks{
		Status: func(_ context.Context) (RelationshipBackfillState, error) {
			return RelationshipBackfillState{}, restate.ToTerminalError(errors.New("missing"), restate.WithErrorCode(http.StatusNotFound))
		},
	})
	getReq := httptest.NewRequest(http.MethodGet, "/admin/relationships-backfill", http.NoBody)
	getRec := httptest.NewRecorder()
	srvErr.Routes().ServeHTTP(getRec, getReq)
	assert.Equal(t, http.StatusNotFound, getRec.Code)
}

func TestServer_AdminConsolidateEdges_UsesConfiguredLLMClient(t *testing.T) {
	t.Parallel()

	st := &mockEdgeStore{
		snap: &store.EntityGraphSnapshot{
			Edges: []store.EntityEdge{
				{ID: 1, SourceEntityID: 1, TargetEntityID: 2, Relation: "rel_a"},
				{ID: 2, SourceEntityID: 1, TargetEntityID: 2, Relation: "rel_b"},
				{ID: 3, SourceEntityID: 1, TargetEntityID: 2, Relation: "rel_c"},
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

	h := NewToolHandler(&config.Config{}, st, ollama, nil)
	srv := NewServer(h, nil)
	srv.SetLLMClient(func(_ context.Context, _ string) (string, error) {
		return `{"merges":[],"deletes":[{"edge_id":3,"reason":"bogus"}]}`, nil
	})

	req := httptest.NewRequest(http.MethodPost, "/admin/consolidate-edges", http.NoBody)
	rec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"merged_edges":1}`, rec.Body.String())
	require.Len(t, st.deleteLog, 1)
	assert.Equal(t, []int64{3}, st.deleteLog[0])
}

func TestServer_AdminConsolidateEdges_ForceQueryParam(t *testing.T) {
	t.Parallel()

	t0 := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	wm := t0.Add(time.Hour)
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

	h := NewToolHandler(&config.Config{}, st, ollama, nil)
	srv := NewServer(h, nil)

	// Default respects watermark -> 0 merged edges.
	req := httptest.NewRequest(http.MethodPost, "/admin/consolidate-edges", http.NoBody)
	rec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	assert.JSONEq(t, `{"merged_edges":0}`, rec.Body.String())

	// ?force=true bypasses watermark -> merges 1 edge.
	reqForce := httptest.NewRequest(http.MethodPost, "/admin/consolidate-edges?force=true", http.NoBody)
	recForce := httptest.NewRecorder()
	srv.Routes().ServeHTTP(recForce, reqForce)
	require.Equal(t, http.StatusOK, recForce.Code)
	assert.JSONEq(t, `{"merged_edges":1}`, recForce.Body.String())
}

func assertAdminConsolidationRBAC(t *testing.T, label, path, wantSubstr string) {
	t.Helper()
	trSuccess := serverAuthAllowed()
	trDenied := serverAuthDenied("access denied by test policy")

	tests := []authEndpointTestCase{
		{
			name:       label + " allowed returns 200",
			method:     http.MethodPost,
			path:       path,
			header:     map[string]string{"Authorization": "Bearer valid-token"},
			rt:         trSuccess,
			wantStatus: http.StatusOK,
			wantSubstr: wantSubstr,
		},
		{
			name:       label + " denied returns 403",
			method:     http.MethodPost,
			path:       path,
			header:     map[string]string{"Authorization": "Bearer valid-token"},
			rt:         trDenied,
			wantStatus: http.StatusForbidden,
			wantSubstr: "access denied by test policy",
		},
		{
			name:       label + " method not allowed returns 405",
			method:     http.MethodGet,
			path:       path,
			header:     map[string]string{"Authorization": "Bearer valid-token"},
			rt:         trSuccess,
			wantStatus: http.StatusMethodNotAllowed,
			wantSubstr: "Method not allowed",
		},
	}
	runAuthEndpointTests(t, trSuccess, tests)
}

func TestServer_Auth_AdminConsolidateEntities(t *testing.T) {
	assertAdminConsolidationRBAC(t, "admin consolidate entities", "/admin/consolidate-entities", `"applied":0`)
}

func TestServer_AdminConsolidateEntities_ServiceUnavailableAndForceQueryParam(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	h := NewToolHandler(&config.Config{}, s, &MockOllamaClient{embedding: testEmbedding(1.0)})
	srv := NewServer(h, nil)

	// Without configured llmClient, returns 503.
	reqUnavail := httptest.NewRequest(http.MethodPost, "/admin/consolidate-entities", http.NoBody)
	recUnavail := httptest.NewRecorder()
	srv.Routes().ServeHTTP(recUnavail, reqUnavail)
	require.Equal(t, http.StatusServiceUnavailable, recUnavail.Code)

	require.NoError(t, s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{
			{CanonicalName: "Jordan", Kind: "person"},
			{CanonicalName: "Jordan Rivera", Kind: "person"},
		},
	}))
	items, err := s.ListEntitiesForConsolidation(ctx)
	require.NoError(t, err)
	require.Len(t, items, 2)
	keepID, dropID := items[0].ID, items[1].ID

	// Configure LLM client and run once to set watermark.
	srv.SetLLMClient(func(_ context.Context, _ string) (string, error) {
		return `{"merges":[],"prune_aliases":[]}`, nil
	})
	reqFirst := httptest.NewRequest(http.MethodPost, "/admin/consolidate-entities", http.NoBody)
	recFirst := httptest.NewRecorder()
	srv.Routes().ServeHTTP(recFirst, reqFirst)
	require.Equal(t, http.StatusOK, recFirst.Code)
	assert.JSONEq(t, `{"applied":0}`, recFirst.Body.String())

	// Switch LLM to return a merge. Non-forced respects watermark -> applied: 0.
	srv.SetLLMClient(func(_ context.Context, _ string) (string, error) {
		return fmt.Sprintf(`{"merges":[{"keep_id":%d,"drop_id":%d,"reason":"dup"}],"prune_aliases":[]}`, keepID, dropID), nil
	})
	reqSkip := httptest.NewRequest(http.MethodPost, "/admin/consolidate-entities", http.NoBody)
	recSkip := httptest.NewRecorder()
	srv.Routes().ServeHTTP(recSkip, reqSkip)
	require.Equal(t, http.StatusOK, recSkip.Code)
	assert.JSONEq(t, `{"applied":0}`, recSkip.Body.String())

	// ?force=true bypasses watermark -> applied: 1.
	reqForce := httptest.NewRequest(http.MethodPost, "/admin/consolidate-entities?force=true", http.NoBody)
	recForce := httptest.NewRecorder()
	srv.Routes().ServeHTTP(recForce, reqForce)
	require.Equal(t, http.StatusOK, recForce.Code)
	assert.JSONEq(t, `{"applied":1}`, recForce.Body.String())
}

func TestServer_AdminConsolidateEntities_LLMErrorReturns500(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	s := newTestStore(t)
	require.NoError(t, s.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{{CanonicalName: "Jordan", Kind: "person"}},
	}))
	h := NewToolHandler(&config.Config{}, s, &MockOllamaClient{embedding: testEmbedding(1.0)})
	srv := NewServer(h, nil)
	srv.SetLLMClient(func(_ context.Context, _ string) (string, error) {
		return "", errors.New("upstream llm error")
	})

	req := httptest.NewRequest(http.MethodPost, "/admin/consolidate-entities", http.NoBody)
	rec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec, req)
	require.Equal(t, http.StatusInternalServerError, rec.Code)
}

func TestServer_Auth_AdminConsolidateEntityFacts(t *testing.T) {
	assertAdminConsolidationRBAC(t, "admin consolidate entity facts", "/admin/consolidate-entity-facts", `"merged_entity_facts":0`)
}

func TestServer_Auth_AdminPruneEntityFacts(t *testing.T) {
	assertAdminConsolidationRBAC(t, "admin prune entity facts", "/admin/prune-entity-facts", `"dry_run":true`)
}

func TestServer_AdminPruneEntityFacts_EndpointsAndModes(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	sqlStore := store.NewSQLStore(newTestDB(t))
	h := NewToolHandler(&config.Config{}, sqlStore, &MockOllamaClient{embedding: testEmbedding(1.0)})
	srv := NewServer(h, nil)

	// Method not allowed returns 405.
	getReq := httptest.NewRequest(http.MethodGet, "/admin/prune-entity-facts", http.NoBody)
	getRec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(getRec, getReq)
	require.Equal(t, http.StatusMethodNotAllowed, getRec.Code)

	// Unconfigured llmClient returns 503.
	unavailReq := httptest.NewRequest(http.MethodPost, "/admin/prune-entity-facts", http.NoBody)
	unavailRec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(unavailRec, unavailReq)
	require.Equal(t, http.StatusServiceUnavailable, unavailRec.Code)

	// Seed one entity with one embedded fact.
	require.NoError(t, sqlStore.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{{CanonicalName: "Jordan", Kind: "person"}},
		Facts:    []store.EntityFactUpsertInput{{EntityName: "Jordan", FactText: "Jordan ran a temporary diagnostic check."}},
	}))
	unembedded, err := sqlStore.ListUnembeddedEntityFacts(ctx, 10)
	require.NoError(t, err)
	require.Len(t, unembedded, 1)
	factID := unembedded[0].ID
	require.NoError(t, sqlStore.UpdateEntityFactEmbedding(ctx, factID, vec384AtAngle(0)))

	srv.SetLLMClient(func(_ context.Context, _ string) (string, error) {
		return fmt.Sprintf(`{"prune":[{"id":%d,"reason":"diagnostic noise"}]}`, factID), nil
	})

	// Invalid JSON body returns 400.
	badReq := httptest.NewRequest(http.MethodPost, "/admin/prune-entity-facts", strings.NewReader(`{bad`))
	badRec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(badRec, badReq)
	require.Equal(t, http.StatusBadRequest, badRec.Code)

	// Empty body defaults to dry_run=true and keeps the fact.
	dryReq := httptest.NewRequest(http.MethodPost, "/admin/prune-entity-facts", http.NoBody)
	dryRec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(dryRec, dryReq)
	require.Equal(t, http.StatusOK, dryRec.Code, "body: %s", dryRec.Body.String())
	var dryRes PruneEntityFactsResult
	require.NoError(t, json.Unmarshal(dryRec.Body.Bytes(), &dryRes))
	assert.True(t, dryRes.DryRun)
	assert.Equal(t, 1, dryRes.Evaluated)
	assert.Equal(t, 1, dryRes.Flagged)
	assert.Equal(t, 0, dryRes.Deleted)

	remaining, err := sqlStore.ListEntityFactsWithEmbeddings(ctx)
	require.NoError(t, err)
	require.Len(t, remaining, 1)

	// Explicit dry_run=false deletes the flagged fact.
	delReq := httptest.NewRequest(http.MethodPost, "/admin/prune-entity-facts", strings.NewReader(`{"dry_run":false}`))
	delRec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(delRec, delReq)
	require.Equal(t, http.StatusOK, delRec.Code, "body: %s", delRec.Body.String())
	var delRes PruneEntityFactsResult
	require.NoError(t, json.Unmarshal(delRec.Body.Bytes(), &delRes))
	assert.False(t, delRes.DryRun)
	assert.Equal(t, 1, delRes.Flagged)
	assert.Equal(t, 1, delRes.Deleted)

	remaining, err = sqlStore.ListEntityFactsWithEmbeddings(ctx)
	require.NoError(t, err)
	assert.Empty(t, remaining)

	// LLM error returns 500.
	srv.SetLLMClient(func(_ context.Context, _ string) (string, error) {
		return "", errors.New("upstream llm error")
	})
	require.NoError(t, sqlStore.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{{CanonicalName: "Jordan", Kind: "person"}},
		Facts:    []store.EntityFactUpsertInput{{EntityName: "Jordan", FactText: "Jordan checked another log line."}},
	}))
	unembedded, err = sqlStore.ListUnembeddedEntityFacts(ctx, 10)
	require.NoError(t, err)
	require.Len(t, unembedded, 1)
	require.NoError(t, sqlStore.UpdateEntityFactEmbedding(ctx, unembedded[0].ID, vec384AtAngle(0)))

	errReq := httptest.NewRequest(http.MethodPost, "/admin/prune-entity-facts", strings.NewReader(`{}`))
	errRec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(errRec, errReq)
	require.Equal(t, http.StatusInternalServerError, errRec.Code)
}

func TestServer_AdminPruneEntityFacts_PartialFailureReturnsResumeOffset(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	sqlStore := store.NewSQLStore(newTestDB(t))
	h := NewToolHandler(&config.Config{}, sqlStore, &MockOllamaClient{embedding: testEmbedding(1.0)})
	srv := NewServer(h, nil)

	require.NoError(t, sqlStore.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{
			{CanonicalName: "Jordan", Kind: "person"},
			{CanonicalName: "Taylor", Kind: "person"},
			{CanonicalName: "Sam", Kind: "person"},
		},
		Facts: []store.EntityFactUpsertInput{
			{EntityName: "Jordan", FactText: "Jordan ran a temporary diagnostic check."},
			{EntityName: "Jordan", FactText: "Jordan lives in Seattle."},
			{EntityName: "Taylor", FactText: "Taylor updated a checklist item."},
			{EntityName: "Taylor", FactText: "Taylor bikes to work."},
			{EntityName: "Sam", FactText: "Sam speaks Japanese."},
		},
	}))
	unembedded, err := sqlStore.ListUnembeddedEntityFacts(ctx, 10)
	require.NoError(t, err)
	require.Len(t, unembedded, 5)
	for _, ef := range unembedded {
		require.NoError(t, sqlStore.UpdateEntityFactEmbedding(ctx, ef.ID, vec384AtAngle(0)))
	}
	facts, err := sqlStore.ListEntityFactsWithEmbeddings(ctx)
	require.NoError(t, err)
	require.Len(t, facts, 5)
	deleteTargetID := facts[0].Fact.ID
	wantResumedIDs := []int64{facts[2].Fact.ID, facts[3].Fact.ID, facts[4].Fact.ID}

	callNum := 0
	srv.SetLLMClient(func(_ context.Context, _ string) (string, error) {
		callNum++
		if callNum == 1 {
			return fmt.Sprintf(`{"prune":[{"id":%d,"reason":"diagnostic noise"}]}`, deleteTargetID), nil
		}
		return "", errors.New("batch 2 llm failure")
	})

	req1 := httptest.NewRequest(http.MethodPost, "/admin/prune-entity-facts", strings.NewReader(`{"dry_run":false,"offset":0,"max_facts":4}`))
	rec1 := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec1, req1)
	require.Equal(t, http.StatusInternalServerError, rec1.Code, "body: %s", rec1.Body.String())

	var errResp struct {
		PruneEntityFactsResult

		Error string `json:"error"`
	}
	require.NoError(t, json.Unmarshal(rec1.Body.Bytes(), &errResp))
	assert.Contains(t, errResp.Error, "batch 2 llm failure")
	assert.Equal(t, 2, errResp.Evaluated)
	assert.Equal(t, 1, errResp.Deleted)
	assert.True(t, errResp.HasMore)
	assert.Equal(t, 1, errResp.NextOffset)

	var resumedIDs []int64
	srv.SetLLMClient(func(_ context.Context, prompt string) (string, error) {
		resumedIDs = append(resumedIDs, extractPromptFactIDs(prompt)...)
		return `{"prune":[]}`, nil
	})
	req2 := httptest.NewRequest(http.MethodPost, "/admin/prune-entity-facts", strings.NewReader(fmt.Sprintf(`{"dry_run":false,"offset":%d,"max_facts":4}`, errResp.NextOffset)))
	rec2 := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec2, req2)
	require.Equal(t, http.StatusOK, rec2.Code, "body: %s", rec2.Body.String())

	var res2 PruneEntityFactsResult
	require.NoError(t, json.Unmarshal(rec2.Body.Bytes(), &res2))
	assert.Equal(t, wantResumedIDs, resumedIDs)
	assert.Equal(t, 3, res2.Evaluated)
	assert.False(t, res2.HasMore)
	assert.Equal(t, 0, res2.NextOffset)
}

func TestServer_AdminConsolidateEntityFacts_ServiceUnavailableForceAndError(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	sqlStore := store.NewSQLStore(newTestDB(t))
	ollama := &mockEdgeOllama{
		vectors: map[string][]float32{
			"Jordan prefers pour-over coffee.": vec384AtAngle(0),
			"Jordan likes pour-over coffee.":   vec384AtAngle(3),
			"Jordan drinks pour-over coffee.":  vec384AtAngle(1),
		},
	}
	h := NewToolHandler(&config.Config{}, sqlStore, ollama)
	srv := NewServer(h, nil)

	// Unconfigured llmClient returns 503.
	reqUnavail := httptest.NewRequest(http.MethodPost, "/admin/consolidate-entity-facts", http.NoBody)
	recUnavail := httptest.NewRecorder()
	srv.Routes().ServeHTTP(recUnavail, reqUnavail)
	require.Equal(t, http.StatusServiceUnavailable, recUnavail.Code)

	require.NoError(t, sqlStore.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{{CanonicalName: "Jordan", Kind: "person"}},
		Facts: []store.EntityFactUpsertInput{
			{EntityName: "Jordan", FactText: "Jordan prefers pour-over coffee."},
			{EntityName: "Jordan", FactText: "Jordan likes pour-over coffee."},
		},
	}))

	// First run backfills embeddings and sets watermark while returning no merge.
	srv.SetLLMClient(func(_ context.Context, _ string) (string, error) {
		return `{"merges":[]}`, nil
	})
	reqFirst := httptest.NewRequest(http.MethodPost, "/admin/consolidate-entity-facts", http.NoBody)
	recFirst := httptest.NewRecorder()
	srv.Routes().ServeHTTP(recFirst, reqFirst)
	require.Equal(t, http.StatusOK, recFirst.Code)
	assert.JSONEq(t, `{"merged_entity_facts":0}`, recFirst.Body.String())

	// Non-forced second run respects watermark even when LLM would merge.
	srv.SetLLMClient(func(_ context.Context, prompt string) (string, error) {
		cids := extractCliqueIDsFromPrompt(prompt)
		if len(cids) == 0 {
			return `{"merges":[]}`, nil
		}
		return marshalBatchMerges(t, []entityFactBatchMergeResult{
			{CliqueID: cids[0], FactText: "Jordan drinks pour-over coffee."},
		}), nil
	})
	reqSkip := httptest.NewRequest(http.MethodPost, "/admin/consolidate-entity-facts", http.NoBody)
	recSkip := httptest.NewRecorder()
	srv.Routes().ServeHTTP(recSkip, reqSkip)
	require.Equal(t, http.StatusOK, recSkip.Code)
	assert.JSONEq(t, `{"merged_entity_facts":0}`, recSkip.Body.String())

	// ?force=true bypasses watermark and merges 1 duplicate fact.
	reqForce := httptest.NewRequest(http.MethodPost, "/admin/consolidate-entity-facts?force=true", http.NoBody)
	recForce := httptest.NewRecorder()
	srv.Routes().ServeHTTP(recForce, reqForce)
	require.Equal(t, http.StatusOK, recForce.Code)
	assert.JSONEq(t, `{"merged_entity_facts":1}`, recForce.Body.String())

	// Upstream rate-limit error with ?force=true returns 500.
	require.NoError(t, sqlStore.UpsertEntityGraph(ctx, store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{{CanonicalName: "Jordan", Kind: "person"}},
		Facts: []store.EntityFactUpsertInput{
			{EntityName: "Jordan", FactText: "Jordan prefers pour-over coffee."},
		},
	}))
	srv.SetLLMClient(func(_ context.Context, _ string) (string, error) {
		return "", fmt.Errorf("quota: %w", eriwire.ErrRateLimited)
	})
	reqErr := httptest.NewRequest(http.MethodPost, "/admin/consolidate-entity-facts?force=true", http.NoBody)
	recErr := httptest.NewRecorder()
	srv.Routes().ServeHTTP(recErr, reqErr)
	require.Equal(t, http.StatusInternalServerError, recErr.Code)
}
