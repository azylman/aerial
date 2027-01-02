package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/haro/internal/config"
	"github.com/azylman/aerial/services/haro/internal/model"
	"github.com/azylman/aerial/services/haro/internal/store"
	"github.com/azylman/aerial/services/haro/internal/testutil"
	"github.com/azylman/aerial/services/haro/internal/tools"
)

func TestServer_PreferencesHTTP(t *testing.T) {
	t.Parallel()
	db := testutil.NewDB(t)
	h := tools.NewToolHandler(&config.Config{Timezone: "UTC"}, db)
	srv := NewServer(h)
	routes := srv.Routes()

	// POST valid user_explicit preference.
	body := `{"agent":"aerial","scope":"global","rule_text":"No pings after 10pm","source":"user_explicit","active":true}`
	req := httptest.NewRequest(http.MethodPost, "/preferences", bytes.NewBufferString(body))
	rec := httptest.NewRecorder()
	routes.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var postResp struct {
		Status     string                    `json:"status"`
		Preference model.ProactivePreference `json:"preference"`
	}
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&postResp))
	assert.Equal(t, "created", postResp.Status)
	assert.Positive(t, postResp.Preference.ID)

	// POST dream_inferred with same scope/rule must be skipped (200 OK).
	dreamBody := `{"agent":"aerial","scope":"global","rule_text":"No pings after 10pm","source":"dream_inferred","active":false}`
	req = httptest.NewRequest(http.MethodPost, "/preferences", bytes.NewBufferString(dreamBody))
	rec = httptest.NewRecorder()
	routes.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&postResp))
	assert.Equal(t, "skipped", postResp.Status)
	assert.True(t, postResp.Preference.Active)

	// GET /preferences returns the preserved preference.
	req = httptest.NewRequest(http.MethodGet, "/preferences?agent=aerial&scope=global", http.NoBody)
	rec = httptest.NewRecorder()
	routes.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var listResp struct {
		Status      string                      `json:"status"`
		Preferences []model.ProactivePreference `json:"preferences"`
	}
	require.NoError(t, json.NewDecoder(rec.Body).Decode(&listResp))
	assert.Equal(t, "ok", listResp.Status)
	require.Len(t, listResp.Preferences, 1)
	assert.Equal(t, "No pings after 10pm", listResp.Preferences[0].RuleText)
}

func TestServer_PreferencesHTTP_Errors(t *testing.T) {
	t.Parallel()
	db := testutil.NewDB(t)
	h := tools.NewToolHandler(&config.Config{Timezone: "UTC"}, db)
	srv := NewServer(h)
	routes := srv.Routes()

	tests := []struct {
		name       string
		method     string
		target     string
		body       string
		wantStatus int
	}{
		{name: "invalid json", method: http.MethodPost, target: "/preferences", body: "{bad", wantStatus: http.StatusBadRequest},
		{name: "empty rule_text", method: http.MethodPost, target: "/preferences", body: `{"rule_text":"   "}`, wantStatus: http.StatusBadRequest},
		{name: "invalid source", method: http.MethodPost, target: "/preferences", body: `{"rule_text":"ok","source":"bogus"}`, wantStatus: http.StatusBadRequest},
		{name: "invalid agent on post", method: http.MethodPost, target: "/preferences", body: `{"agent":"my.agent","rule_text":"ok"}`, wantStatus: http.StatusBadRequest},
		{name: "invalid agent on get", method: http.MethodGet, target: "/preferences?agent=my.agent", body: "", wantStatus: http.StatusBadRequest},
		{name: "method not allowed", method: http.MethodDelete, target: "/preferences", body: "", wantStatus: http.StatusMethodNotAllowed},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(tc.method, tc.target, bytes.NewBufferString(tc.body))
			rec := httptest.NewRecorder()
			routes.ServeHTTP(rec, req)
			assert.Equal(t, tc.wantStatus, rec.Code)
		})
	}

	// Closed DB returns 500 on GET and POST /preferences.
	closedDB := testutil.NewClosedDB(t)
	closedSrv := NewServer(tools.NewToolHandler(&config.Config{Timezone: "UTC"}, closedDB))
	closedRoutes := closedSrv.Routes()

	req := httptest.NewRequest(http.MethodGet, "/preferences", http.NoBody)
	rec := httptest.NewRecorder()
	closedRoutes.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)

	req = httptest.NewRequest(http.MethodPost, "/preferences", bytes.NewBufferString(`{"rule_text":"ok"}`))
	rec = httptest.NewRecorder()
	closedRoutes.ServeHTTP(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)

	// Nil DB returns 500 on /preferences and handleMCP fallback routes /preferences.
	nilDBSrv := NewServer(tools.NewToolHandler(&config.Config{Timezone: "UTC"}, nil))
	req = httptest.NewRequest(http.MethodGet, "/preferences", http.NoBody)
	rec = httptest.NewRecorder()
	nilDBSrv.handleMCP(rec, req)
	assert.Equal(t, http.StatusInternalServerError, rec.Code)

	// Auth-enabled server rejects unauthorized /preferences and MCP preference calls.
	authCfg := &config.Config{Timezone: "UTC"}
	authCfg.Auth.Enabled = true
	authSrv := NewServer(tools.NewToolHandler(authCfg, db))
	req = httptest.NewRequest(http.MethodGet, "/preferences", http.NoBody)
	rec = httptest.NewRecorder()
	authSrv.handlePreferences(rec, req)
	assert.NotEqual(t, http.StatusOK, rec.Code)

	req = httptest.NewRequest(http.MethodPost, "/preferences", bytes.NewBufferString(`{"rule_text":"ok"}`))
	rec = httptest.NewRecorder()
	authSrv.handlePreferences(rec, req)
	assert.NotEqual(t, http.StatusOK, rec.Code)

	// MCP auth failures for preference tools and set_watch_state.
	for _, toolName := range []string{"list_proactive_preferences", "upsert_proactive_preference", "delete_proactive_preference", "set_watch_state"} {
		rec = callPreferenceMCPTool(t, http.HandlerFunc(authSrv.handleMCP), toolName, map[string]any{
			"id":          1,
			"rule_text":   "ok",
			"schedule_id": "missing",
		})
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), "isError")
	}
}

func callPreferenceMCPTool(t *testing.T, routes http.Handler, name string, args map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      name,
			"arguments": args,
		},
	})
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	rec := httptest.NewRecorder()
	routes.ServeHTTP(rec, req)
	return rec
}

func TestServer_PreferenceAndWatchStateMCPTools(t *testing.T) {
	t.Parallel()
	db := testutil.NewDB(t)
	h := tools.NewToolHandler(&config.Config{Timezone: "UTC"}, db)
	srv := NewServer(h)
	routes := srv.Routes()

	// Upsert via MCP.
	rec := callPreferenceMCPTool(t, routes, "upsert_proactive_preference", map[string]any{
		"agent":     "aerial",
		"scope":     "global",
		"rule_text": "Keep summaries short",
		"source":    model.SourceUserExplicit,
	})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "Keep summaries short")

	// List via MCP.
	rec = callPreferenceMCPTool(t, routes, "list_proactive_preferences", map[string]any{
		"agent": "aerial",
		"scope": "global",
	})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "Keep summaries short")

	// Delete via MCP.
	prefs, err := store.ListProactivePreferences(t.Context(), db, "aerial", "global")
	require.NoError(t, err)
	require.Len(t, prefs, 1)

	// Invalid agent names must be rejected on list, upsert, and delete without touching aerial.
	invalidAgentCalls := []struct {
		name string
		tool string
		args map[string]any
	}{
		{name: "list", tool: "list_proactive_preferences", args: map[string]any{"agent": "my.agent"}},
		{name: "upsert", tool: "upsert_proactive_preference", args: map[string]any{"agent": "my.agent", "rule_text": "Should not land in aerial"}},
		{name: "delete", tool: "delete_proactive_preference", args: map[string]any{"agent": "my.agent", "id": prefs[0].ID}},
	}
	for _, tc := range invalidAgentCalls {
		rec = callPreferenceMCPTool(t, routes, tc.tool, tc.args)
		require.Equal(t, http.StatusOK, rec.Code, tc.name)
		assert.Contains(t, rec.Body.String(), `"isError":true`, tc.name)
		assert.Contains(t, rec.Body.String(), "invalid agent", tc.name)
	}
	stillThere, err := store.ListProactivePreferences(t.Context(), db, "aerial", "global")
	require.NoError(t, err)
	require.Len(t, stillThere, 1)
	assert.Equal(t, "Keep summaries short", stillThere[0].RuleText)

	rec = callPreferenceMCPTool(t, routes, "delete_proactive_preference", map[string]any{
		"agent": "aerial",
		"id":    prefs[0].ID,
	})
	require.Equal(t, http.StatusOK, rec.Code)

	// Set watch_state via MCP.
	_, _, err = store.InsertOrGetCronSchedule(t.Context(), db, model.CronSchedule{
		ID:        "cron-mcp-ws",
		Agent:     "aerial",
		TargetID:  "123456789012345678",
		CronExpr:  "0 * * * *",
		Prompt:    "Check",
		Timezone:  "UTC",
		NextRunAt: time.Now().UTC().Add(time.Hour),
		Enabled:   true,
	})
	require.NoError(t, err)

	rec = callPreferenceMCPTool(t, routes, "set_watch_state", map[string]any{
		"schedule_id": "cron-mcp-ws",
		"watch_state": map[string]any{"cursor": 99},
	})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), "cron-mcp-ws")

	// Seed an event watch with watch_state and a cron schedule with a >2^53 integer.
	_, err = db.ExecContext(t.Context(), `UPDATE cron_schedules SET watch_state = '{"cursor":99,"big_id":9007199254740993}'::jsonb WHERE id = 'cron-mcp-ws'`)
	require.NoError(t, err)
	require.NoError(t, store.InsertEventTrigger(t.Context(), db, model.EventTrigger{
		ID:         "watch-mcp-ws",
		Agent:      "aerial",
		ChannelID:  "123456789012345678",
		Source:     "github",
		Target:     "azylman/aerial",
		EventType:  "pr_merged",
		Prompt:     "Notify",
		Effort:     "low",
		Persistent: true,
		WatchState: map[string]any{"last_pr": 42},
	}))

	// list_schedules and get_schedule must pass MCP output schema validation with object watch_state.
	rec = callPreferenceMCPTool(t, routes, "list_schedules", map[string]any{})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), `"isError":true`)
	assert.Contains(t, rec.Body.String(), `"big_id":9007199254740993`)
	assert.Contains(t, rec.Body.String(), `"last_pr":42`)

	rec = callPreferenceMCPTool(t, routes, "get_schedule", map[string]any{"schedule_id": "cron-mcp-ws"})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), `"isError":true`)
	assert.Contains(t, rec.Body.String(), `"big_id":9007199254740993`)

	rec = callPreferenceMCPTool(t, routes, "get_schedule", map[string]any{"schedule_id": "watch-mcp-ws"})
	require.Equal(t, http.StatusOK, rec.Code)
	assert.NotContains(t, rec.Body.String(), `"isError":true`)
	assert.Contains(t, rec.Body.String(), `"last_pr":42`)
}
