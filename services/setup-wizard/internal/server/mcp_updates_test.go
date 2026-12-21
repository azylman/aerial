package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/k8sauthtest"
	"github.com/azylman/aerial/services/setup-wizard/internal/guard"
)

type mcpRPCEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

type updatesMCPToolResult struct {
	IsError           bool `json:"isError"`
	StructuredContent any  `json:"structuredContent,omitempty"`
	Content           []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

type mcpToolsListResult struct {
	Tools []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		InputSchema struct {
			Type       string   `json:"type"`
			Required   []string `json:"required"`
			Properties map[string]struct {
				Type string   `json:"type"`
				Enum []string `json:"enum"`
			} `json:"properties"`
		} `json:"inputSchema"`
		OutputSchema map[string]any `json:"outputSchema"`
		Annotations  *struct {
			ReadOnlyHint    bool  `json:"readOnlyHint"`
			DestructiveHint *bool `json:"destructiveHint"`
			IdempotentHint  bool  `json:"idempotentHint"`
			OpenWorldHint   *bool `json:"openWorldHint"`
		} `json:"annotations"`
	} `json:"tools"`
}

func postMCPRequest(t *testing.T, h http.Handler, host, bearer, approved string, payload string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewBufferString(payload))
	if host != "" {
		req.Host = host
	}
	req.Header.Set("Content-Type", "application/json")
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	if approved != "" {
		req.Header.Set(headerAerialApproved, approved)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeMCPToolResult(t *testing.T, rec *httptest.ResponseRecorder) updatesMCPToolResult {
	t.Helper()
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())
	var env mcpRPCEnvelope
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env), "decode envelope: %s", rec.Body.String())
	require.Nil(t, env.Error, "unexpected rpc error: %+v", env.Error)
	var res updatesMCPToolResult
	require.NoError(t, json.Unmarshal(env.Result, &res), "decode tool result: %s", string(env.Result))
	return res
}

func toolCallPayload(t *testing.T, name string, args map[string]any) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name":      name,
			"arguments": args,
		},
	})
	require.NoError(t, err)
	return string(b)
}

func toolResultText(res updatesMCPToolResult) string {
	if len(res.Content) == 0 {
		return ""
	}
	return res.Content[0].Text
}

func TestUpdatesMCP_BypassesGuardMiddleware(t *testing.T) {
	t.Parallel()

	s := NewServer(Deps{
		GuardOptions: guard.Options{AllowedHosts: []string{"setup.example.lan"}},
		K8s:          &fakeK8s{},
	})
	h := s.Handler()

	// POST /mcp succeeds without Origin, X-Aerial-Setup, or allowlisted browser Host.
	mcpRec := postMCPRequest(t, h, "setup-wizard.default.svc.cluster.local:8090", "", "", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
	assert.Equal(t, http.StatusOK, mcpRec.Code)
	assert.Contains(t, mcpRec.Body.String(), "updates_get_status")

	// /api/* remains protected by guard.Middleware.
	apiReq := httptest.NewRequest(http.MethodPost, "/api/updates/requests/claim", bytes.NewBufferString(`{"id":"upd-1"}`))
	apiReq.Host = "setup-wizard.default.svc.cluster.local:8090"
	apiRec := httptest.NewRecorder()
	h.ServeHTTP(apiRec, apiReq)
	assert.Equal(t, http.StatusForbidden, apiRec.Code)
}

func TestUpdatesMCP_ToolsListSchemasAndAnnotations(t *testing.T) {
	t.Parallel()

	s := NewServer(Deps{K8s: &fakeK8s{}})
	rec := postMCPRequest(t, s.Handler(), "setup-wizard.default.svc.cluster.local:8090", "", "", `{"jsonrpc":"2.0","id":42,"method":"tools/list","params":{}}`)
	require.Equal(t, http.StatusOK, rec.Code, "body: %s", rec.Body.String())

	var env mcpRPCEnvelope
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env))
	require.Nil(t, env.Error)

	var list mcpToolsListResult
	require.NoError(t, json.Unmarshal(env.Result, &list))
	require.Len(t, list.Tools, 3)

	byName := make(map[string]int, len(list.Tools))
	for i, tool := range list.Tools {
		byName[tool.Name] = i
		require.NotEmpty(t, tool.Description, "tool %s description", tool.Name)
		require.NotNil(t, tool.Annotations, "tool %s annotations", tool.Name)
		require.NotNil(t, tool.Annotations.DestructiveHint, "tool %s destructiveHint must be explicit", tool.Name)
		require.NotNil(t, tool.Annotations.OpenWorldHint, "tool %s openWorldHint must be explicit", tool.Name)
		require.NotEmpty(t, tool.OutputSchema, "tool %s outputSchema", tool.Name)
	}

	getTool := list.Tools[byName["updates_get_status"]]
	assert.True(t, getTool.Annotations.ReadOnlyHint)
	assert.False(t, *getTool.Annotations.DestructiveHint)
	assert.True(t, getTool.Annotations.IdempotentHint)
	assert.False(t, *getTool.Annotations.OpenWorldHint)

	reqTool := list.Tools[byName["updates_request_update"]]
	assert.False(t, reqTool.Annotations.ReadOnlyHint)
	assert.True(t, *reqTool.Annotations.DestructiveHint)
	assert.False(t, reqTool.Annotations.IdempotentHint)
	assert.True(t, *reqTool.Annotations.OpenWorldHint)
	assert.Equal(t, []string{"action"}, reqTool.InputSchema.Required)
	assert.Equal(t, "string", reqTool.InputSchema.Properties["action"].Type)
	assert.Equal(t, []string{"update_core", "update_vm", "update_desktop", "update_all"}, reqTool.InputSchema.Properties["action"].Enum)

	cancelTool := list.Tools[byName["updates_cancel_request"]]
	assert.False(t, cancelTool.Annotations.ReadOnlyHint)
	assert.False(t, *cancelTool.Annotations.DestructiveHint)
	assert.True(t, cancelTool.Annotations.IdempotentHint)
	assert.False(t, *cancelTool.Annotations.OpenWorldHint)
	assert.Equal(t, []string{"id"}, cancelTool.InputSchema.Required)
	assert.Equal(t, "string", cancelTool.InputSchema.Properties["id"].Type)
}

func TestUpdatesMCP_UnauthenticatedRejectedWhenAuthEnabled(t *testing.T) {
	t.Parallel()

	rt := &k8sauthtest.RoundTripper{
		AuthBody: k8sauthtest.TokenReviewDenied(),
	}
	s := NewServer(Deps{
		K8s:  &fakeK8s{},
		Auth: k8sauthtest.Config(t, rt),
	})
	h := s.Handler()

	// Missing Authorization on POST /mcp -> 401.
	rec := postMCPRequest(t, h, "setup-wizard.default.svc.cluster.local:8090", "", "", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// Invalid bearer token on POST /mcp -> 401.
	rec = postMCPRequest(t, h, "setup-wizard.default.svc.cluster.local:8090", "bad-token", "", `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`)
	assert.Equal(t, http.StatusUnauthorized, rec.Code)

	// Missing Authorization on GET /mcp -> 401.
	getReq := httptest.NewRequest(http.MethodGet, "/mcp", http.NoBody)
	getRec := httptest.NewRecorder()
	h.ServeHTTP(getRec, getReq)
	assert.Equal(t, http.StatusUnauthorized, getRec.Code)
}

func TestUpdatesMCP_ApprovalHeaderRequiredOnMutatingTools(t *testing.T) {
	t.Parallel()

	baseNow := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	k8s := &fakeK8s{}
	rt := &k8sauthtest.RoundTripper{
		AuthBody: k8sauthtest.TokenReview("system:serviceaccount:default:eri-agent-alpha"),
		SARRules: map[string]bool{
			k8sauthtest.SARKey("updates", "get", ""):    true,
			k8sauthtest.SARKey("updates", "create", ""): true,
			k8sauthtest.SARKey("updates", "delete", ""): true,
		},
	}
	s := NewServer(Deps{
		K8s:  k8s,
		Auth: k8sauthtest.Config(t, rt),
		Now:  func() time.Time { return baseNow },
	})
	h := s.Handler()

	// Read-only status tool works without X-Aerial-Approved.
	statusRes := decodeMCPToolResult(t, postMCPRequest(t, h, "setup-wizard.default.svc.cluster.local:8090", "valid", "", toolCallPayload(t, "updates_get_status", map[string]any{})))
	assert.False(t, statusRes.IsError)

	blockedCases := []struct {
		name     string
		tool     string
		args     map[string]any
		approved string
	}{
		{name: "request missing header", tool: "updates_request_update", args: map[string]any{"action": "update_vm"}, approved: ""},
		{name: "request false header", tool: "updates_request_update", args: map[string]any{"action": "update_vm"}, approved: "false"},
		{name: "request non-true header", tool: "updates_request_update", args: map[string]any{"action": "update_vm"}, approved: "yes"},
		{name: "cancel missing header", tool: "updates_cancel_request", args: map[string]any{"id": "upd-missing"}, approved: ""},
		{name: "cancel false header", tool: "updates_cancel_request", args: map[string]any{"id": "upd-missing"}, approved: "false"},
		{name: "cancel non-true header", tool: "updates_cancel_request", args: map[string]any{"id": "upd-missing"}, approved: "1"},
	}

	for _, tc := range blockedCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res := decodeMCPToolResult(t, postMCPRequest(t, h, "setup-wizard.default.svc.cluster.local:8090", "valid", tc.approved, toolCallPayload(t, tc.tool, tc.args)))
			assert.True(t, res.IsError)
			assert.Contains(t, toolResultText(res), "approval required")
		})
	}
	assert.NotContains(t, k8s.wizardState, systemUpdateRequestKey)

	// Approved request creates pending update attributed to the authenticated caller agent.
	createRes := decodeMCPToolResult(t, postMCPRequest(t, h, "setup-wizard.default.svc.cluster.local:8090", "valid", "true", toolCallPayload(t, "updates_request_update", map[string]any{"action": "update_vm"})))
	require.False(t, createRes.IsError, "body: %s", toolResultText(createRes))
	stored := readStoredUpdateRequest(t, k8s)
	assert.Equal(t, SystemUpdateActionVM, stored.Action)
	assert.Equal(t, SystemUpdateStatusPending, stored.Status)
	assert.Equal(t, "agent-alpha", stored.RequestedBy)

	// Approved cancel (case-insensitive header value) cancels the request.
	cancelRes := decodeMCPToolResult(t, postMCPRequest(t, h, "setup-wizard.default.svc.cluster.local:8090", "valid", "TRUE", toolCallPayload(t, "updates_cancel_request", map[string]any{"id": stored.ID})))
	require.False(t, cancelRes.IsError, "body: %s", toolResultText(cancelRes))
	assert.Equal(t, SystemUpdateStatusCancelled, readStoredUpdateRequest(t, k8s).Status)
}

func TestUpdatesMCP_SARPerToolEnforcement(t *testing.T) {
	t.Parallel()

	baseNow := time.Date(2026, 12, 21, 16, 0, 0, 0, time.UTC)
	cases := []struct {
		name      string
		allowVerb string
		tool      string
		args      map[string]any
		wantErr   bool
	}{
		{name: "get allowed with get verb", allowVerb: "get", tool: "updates_get_status", args: map[string]any{}, wantErr: false},
		{name: "get denied with create verb", allowVerb: "create", tool: "updates_get_status", args: map[string]any{}, wantErr: true},
		{name: "create allowed with create verb", allowVerb: "create", tool: "updates_request_update", args: map[string]any{"action": "update_desktop"}, wantErr: false},
		{name: "create denied with get verb", allowVerb: "get", tool: "updates_request_update", args: map[string]any{"action": "update_desktop"}, wantErr: true},
		{name: "delete allowed with delete verb", allowVerb: "delete", tool: "updates_cancel_request", args: map[string]any{"id": "upd-pending"}, wantErr: false},
		{name: "delete denied with create verb", allowVerb: "create", tool: "updates_cancel_request", args: map[string]any{"id": "upd-pending"}, wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			k8s := &fakeK8s{}
			if tc.tool == "updates_cancel_request" {
				seedWizardUpdateRequest(t, k8s, SystemUpdateRequest{
					ID:        "upd-pending",
					Action:    SystemUpdateActionVM,
					Status:    SystemUpdateStatusPending,
					ExpiresAt: baseNow.Add(time.Hour),
				})
			}
			rt := &k8sauthtest.RoundTripper{
				AuthBody: k8sauthtest.TokenReview("system:serviceaccount:default:eri-aerial"),
				SARRules: map[string]bool{
					k8sauthtest.SARKey("updates", tc.allowVerb, ""): true,
				},
			}
			s := NewServer(Deps{
				K8s:  k8s,
				Auth: k8sauthtest.Config(t, rt),
				Now:  func() time.Time { return baseNow },
			})
			res := decodeMCPToolResult(t, postMCPRequest(t, s.Handler(), "setup-wizard.default.svc.cluster.local:8090", "valid", "true", toolCallPayload(t, tc.tool, tc.args)))
			assert.Equal(t, tc.wantErr, res.IsError, "tool text: %s", toolResultText(res))
			if tc.wantErr {
				assert.Contains(t, toolResultText(res), "access denied")
			}
		})
	}
}

func TestUpdatesMCP_DomainErrorsAndLocalMode(t *testing.T) {
	t.Parallel()

	// Unauth local mode defaults callerAgent to mcp:updates and serves GET readiness banner.
	k8s := &fakeK8s{}
	s := NewServer(Deps{K8s: k8s})
	h := s.Handler()

	getReq := httptest.NewRequest(http.MethodGet, "/mcp", http.NoBody)
	getRec := httptest.NewRecorder()
	h.ServeHTTP(getRec, getReq)
	assert.Equal(t, http.StatusOK, getRec.Code)
	assert.Contains(t, getRec.Body.String(), "Aerial System Updates MCP Server")

	createRes := decodeMCPToolResult(t, postMCPRequest(t, h, "", "", "true", toolCallPayload(t, "updates_request_update", map[string]any{"action": "update_all"})))
	require.False(t, createRes.IsError)
	assert.Equal(t, "mcp:updates", readStoredUpdateRequest(t, k8s).RequestedBy)

	// Schema enum validation rejects invalid action in-band with isError: true.
	badActionRes := decodeMCPToolResult(t, postMCPRequest(t, h, "", "", "true", toolCallPayload(t, "updates_request_update", map[string]any{"action": "update_bad"})))
	assert.True(t, badActionRes.IsError)
	assert.Contains(t, toolResultText(badActionRes), "enum")
	assert.Contains(t, toolResultText(badActionRes), "update_bad")

	// Domain error on conflict when an active pending request already exists -> in-band isError: true.
	conflictRes := decodeMCPToolResult(t, postMCPRequest(t, h, "", "", "true", toolCallPayload(t, "updates_request_update", map[string]any{"action": "update_vm"})))
	assert.True(t, conflictRes.IsError)
	assert.Contains(t, toolResultText(conflictRes), "already pending")

	// Domain error on missing cancel ID -> in-band isError: true.
	badCancelRes := decodeMCPToolResult(t, postMCPRequest(t, h, "", "", "true", toolCallPayload(t, "updates_cancel_request", map[string]any{"id": "  "})))
	assert.True(t, badCancelRes.IsError)
	assert.Contains(t, toolResultText(badCancelRes), "request id is required")

	// Domain error on k8s failure in updates_get_status -> in-band isError: true.
	failSrv := NewServer(Deps{K8s: &fakeK8s{getWizardStateErr: errors.New("k8s unreachable")}})
	statusErrRes := decodeMCPToolResult(t, postMCPRequest(t, failSrv.Handler(), "", "", "", toolCallPayload(t, "updates_get_status", map[string]any{})))
	assert.True(t, statusErrRes.IsError)
	assert.Contains(t, toolResultText(statusErrRes), "k8s unreachable")
}
