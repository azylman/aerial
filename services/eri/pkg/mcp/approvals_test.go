package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/approvals"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/env"
)

type stubApprovalClient struct {
	stageFn  func(ctx context.Context, approvalID string, req approvals.StageRequest, idempotencyKey ...string) (approvals.Approval, error)
	cancelFn func(ctx context.Context, approvalID string, req approvals.CancelRequest, idempotencyKey ...string) (approvals.Approval, error)
}

func (s *stubApprovalClient) StageApproval(ctx context.Context, approvalID string, req approvals.StageRequest, idempotencyKey ...string) (approvals.Approval, error) {
	if s.stageFn != nil {
		return s.stageFn(ctx, approvalID, req, idempotencyKey...)
	}
	return approvals.Approval{ID: approvalID, Status: approvals.StatusPending, Title: req.Title, ChannelID: req.ChannelID, Agent: req.Agent, TurnID: req.TurnID}, nil
}

func (s *stubApprovalClient) CancelApproval(ctx context.Context, approvalID string, req approvals.CancelRequest, idempotencyKey ...string) (approvals.Approval, error) {
	if s.cancelFn != nil {
		return s.cancelFn(ctx, approvalID, req, idempotencyKey...)
	}
	return approvals.Approval{ID: approvalID, Status: approvals.StatusCancelled}, nil
}

type stubApprovalStore struct {
	approvals.Store

	getFn  func(ctx context.Context, id string) (approvals.Approval, error)
	listFn func(ctx context.Context, filter approvals.ListFilter) ([]approvals.Approval, error)
}

func (s *stubApprovalStore) Get(ctx context.Context, id string) (approvals.Approval, error) {
	if s.getFn != nil {
		return s.getFn(ctx, id)
	}
	return approvals.Approval{}, approvals.ErrNotFound
}

func (s *stubApprovalStore) List(ctx context.Context, filter approvals.ListFilter) ([]approvals.Approval, error) {
	if s.listFn != nil {
		return s.listFn(ctx, filter)
	}
	return nil, nil
}

func testApprovalsConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg := config.NewFromData(&config.ConfigData{
		DataDir: t.TempDir(),
		McpServers: config.TargetMcpConfig{
			Discord: map[string]json.RawMessage{
				"homeassistant": json.RawMessage(`{"type":"http","url":"http://ha.aerial/mcp","enabledTools":["turn_on","turn_off"],"disabledTools":["delete_all"]}`),
				"stdio_tool":    json.RawMessage(`{"command":"/bin/true"}`),
			},
		},
	})
	return cfg
}

func postApprovalsRPC(t *testing.T, h http.Handler, body any, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, env.ApprovalsMCPPath, bytes.NewReader(raw))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestApprovalsMCPHandler_ProtocolMethods(t *testing.T) {
	t.Parallel()
	h := NewApprovalsMCPHandler(ApprovalsMCPConfig{AgentName: "aerial"})
	mux := http.NewServeMux()
	h.Register(mux)

	t.Run("initialize", func(t *testing.T) {
		t.Parallel()
		rec := postApprovalsRPC(t, mux, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "initialize"}, nil)
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Contains(t, rec.Body.String(), "aerial-approvals")
	})

	t.Run("tools_list", func(t *testing.T) {
		t.Parallel()
		rec := postApprovalsRPC(t, mux, map[string]any{"jsonrpc": "2.0", "id": 3, "method": "tools/list"}, nil)
		assert.Equal(t, http.StatusOK, rec.Code)
		body := rec.Body.String()
		assert.Contains(t, body, toolStageApproval)
		assert.Contains(t, body, toolGetApproval)
		assert.Contains(t, body, toolListApprovals)
		assert.Contains(t, body, toolCancelApproval)
		assert.Contains(t, body, `"output_mode"`)
		assert.Contains(t, body, `"wake_prompt"`)
		assert.Contains(t, body, `"delay_seconds"`)
		assert.Contains(t, body, "pending, scheduled, executing")
		assert.Contains(t, body, "Cancel a pending or scheduled approval")
		assert.Contains(t, body, "defaults to 86400s / 24 hours")
	})
}

func TestApprovalsMCPHandler_StageApproval(t *testing.T) {
	t.Parallel()
	cfg := testApprovalsConfig(t)

	var gotID, gotIdemKey string
	var gotReq approvals.StageRequest
	client := &stubApprovalClient{
		stageFn: func(_ context.Context, approvalID string, req approvals.StageRequest, idempotencyKey ...string) (approvals.Approval, error) {
			gotID = approvalID
			gotReq = req
			if len(idempotencyKey) > 0 {
				gotIdemKey = idempotencyKey[0]
			}
			return approvals.Approval{ID: approvalID, Status: approvals.StatusPending, Title: req.Title}, nil
		},
	}

	h := NewApprovalsMCPHandler(ApprovalsMCPConfig{
		AgentName:      "aerial",
		Client:         client,
		ConfigProvider: func() *config.Config { return cfg },
	})

	rec := postApprovalsRPC(t, h, map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name": toolStageApproval,
			"arguments": map[string]any{
				"title":           "Turn on porch lights",
				"channel_id":      "1234567890",
				"idempotency_key": "porch-lights-1",
				"output_mode":     "summarize",
				"ttl_seconds":     300,
				"options": []map[string]any{
					{
						"id":    "approve",
						"label": "Approve",
						"style": "success",
						"actions": []map[string]any{
							{"server": "homeassistant", "tool": "turn_on", "arguments": map[string]any{"entity_id": "light.porch"}},
						},
					},
					{
						"id":    "dismiss",
						"label": "Dismiss",
						"style": "secondary",
					},
				},
			},
		},
	}, map[string]string{
		HeaderAerialAgent:  "alpha",
		HeaderAerialTurnID: "turn-42",
	})

	assert.Equal(t, http.StatusOK, rec.Code)
	wantID := approvals.ApprovalIDFromKey("alpha", "porch-lights-1")
	assert.Equal(t, wantID, gotID)
	assert.Equal(t, "approval:"+wantID+":stage", gotIdemKey)
	assert.Equal(t, "alpha", gotReq.Agent)
	assert.Equal(t, "turn-42", gotReq.TurnID)
	assert.Equal(t, approvals.OutputModeSummarize, gotReq.OutputMode)
	assert.Equal(t, 300, gotReq.TTLSeconds)
	require.Len(t, gotReq.Options, 2)
	assert.NotContains(t, rec.Body.String(), `"isError":true`)
}

func TestApprovalsMCPHandler_StageApprovalTTLNormalization(t *testing.T) {
	t.Parallel()
	cfg := testApprovalsConfig(t)

	tests := []struct {
		name    string
		args    map[string]any
		wantTTL int
		wantErr string
	}{
		{
			name: "omitted_defaults_to_24h",
			args: map[string]any{
				"title":      "Default TTL",
				"channel_id": "1234567890",
				"options":    []map[string]any{{"id": "dismiss", "label": "Dismiss"}},
			},
			wantTTL: 86400,
		},
		{
			name: "zero_defaults_to_24h",
			args: map[string]any{
				"title":       "Zero TTL",
				"channel_id":  "1234567890",
				"ttl_seconds": 0,
				"options":     []map[string]any{{"id": "dismiss", "label": "Dismiss"}},
			},
			wantTTL: 86400,
		},
		{
			name: "explicit_bounded_preserved",
			args: map[string]any{
				"title":       "Bounded TTL",
				"channel_id":  "1234567890",
				"ttl_seconds": 1800,
				"options":     []map[string]any{{"id": "dismiss", "label": "Dismiss"}},
			},
			wantTTL: 1800,
		},
		{
			name: "negative_rejected",
			args: map[string]any{
				"title":       "Negative TTL",
				"channel_id":  "1234567890",
				"ttl_seconds": -1,
				"options":     []map[string]any{{"id": "dismiss", "label": "Dismiss"}},
			},
			wantErr: "ttl_seconds must be between",
		},
		{
			name: "above_max_rejected",
			args: map[string]any{
				"title":       "Too Large TTL",
				"channel_id":  "1234567890",
				"ttl_seconds": approvals.MaxTTLSeconds + 1,
				"options":     []map[string]any{{"id": "dismiss", "label": "Dismiss"}},
			},
			wantErr: "ttl_seconds must be between",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var gotReq approvals.StageRequest
			client := &stubApprovalClient{
				stageFn: func(_ context.Context, approvalID string, req approvals.StageRequest, _ ...string) (approvals.Approval, error) {
					gotReq = req
					return approvals.Approval{ID: approvalID, Status: approvals.StatusPending, TTLSeconds: req.TTLSeconds}, nil
				},
			}
			h := NewApprovalsMCPHandler(ApprovalsMCPConfig{
				AgentName:      "aerial",
				Client:         client,
				ConfigProvider: func() *config.Config { return cfg },
			})
			rec := postApprovalsRPC(t, h, map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"method":  "tools/call",
				"params": map[string]any{
					"name":      toolStageApproval,
					"arguments": tc.args,
				},
			}, nil)
			assert.Equal(t, http.StatusOK, rec.Code)
			if tc.wantErr != "" {
				assert.Contains(t, rec.Body.String(), `"isError":true`)
				assert.Contains(t, rec.Body.String(), tc.wantErr)
				return
			}
			assert.NotContains(t, rec.Body.String(), `"isError":true`)
			assert.Equal(t, tc.wantTTL, gotReq.TTLSeconds)
		})
	}
}

func TestApprovalsMCPHandler_StageApprovalDelaySeconds(t *testing.T) {
	t.Parallel()
	cfg := testApprovalsConfig(t)

	tests := []struct {
		name      string
		option    map[string]any
		wantDelay int
		wantErr   string
	}{
		{
			name: "omitted_executes_immediately",
			option: map[string]any{
				"id":    "go",
				"label": "Go",
				"actions": []map[string]any{
					{"server": "homeassistant", "tool": "turn_on"},
				},
			},
			wantDelay: 0,
		},
		{
			name: "zero_executes_immediately",
			option: map[string]any{
				"id":            "go",
				"label":         "Go",
				"delay_seconds": 0,
				"actions": []map[string]any{
					{"server": "homeassistant", "tool": "turn_on"},
				},
			},
			wantDelay: 0,
		},
		{
			name: "positive_delay_on_action_forwarded",
			option: map[string]any{
				"id":            "go",
				"label":         "Go Later",
				"delay_seconds": 300,
				"actions": []map[string]any{
					{"server": "homeassistant", "tool": "turn_on"},
				},
			},
			wantDelay: 300,
		},
		{
			name: "max_delay_on_wake_prompt_forwarded",
			option: map[string]any{
				"id":            "remind",
				"label":         "Remind Later",
				"delay_seconds": 604800,
				"wake_prompt":   "Follow up on this.",
			},
			wantDelay: 604800,
		},
		{
			name: "negative_delay_rejected",
			option: map[string]any{
				"id":            "go",
				"label":         "Go",
				"delay_seconds": -1,
				"wake_prompt":   "Run later.",
			},
			wantErr: "delay_seconds must be between",
		},
		{
			name: "above_max_delay_rejected",
			option: map[string]any{
				"id":            "go",
				"label":         "Go",
				"delay_seconds": 604801,
				"wake_prompt":   "Run later.",
			},
			wantErr: "delay_seconds must be between",
		},
		{
			name: "dismiss_option_delay_rejected",
			option: map[string]any{
				"id":            "dismiss",
				"label":         "Dismiss",
				"delay_seconds": 60,
			},
			wantErr: "delay_seconds cannot be set",
		},
		{
			name: "whitespace_wake_prompt_delay_rejected",
			option: map[string]any{
				"id":            "dismiss",
				"label":         "Dismiss",
				"delay_seconds": 60,
				"wake_prompt":   "   ",
			},
			wantErr: "delay_seconds cannot be set",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var gotReq approvals.StageRequest
			client := &stubApprovalClient{
				stageFn: func(_ context.Context, approvalID string, req approvals.StageRequest, _ ...string) (approvals.Approval, error) {
					gotReq = req
					return approvals.Approval{ID: approvalID, Status: approvals.StatusPending, Options: req.Options}, nil
				},
			}
			h := NewApprovalsMCPHandler(ApprovalsMCPConfig{
				AgentName:      "aerial",
				Client:         client,
				ConfigProvider: func() *config.Config { return cfg },
			})
			rec := postApprovalsRPC(t, h, map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"method":  "tools/call",
				"params": map[string]any{
					"name": toolStageApproval,
					"arguments": map[string]any{
						"title":      "Delayed approval test",
						"channel_id": "1234567890",
						"options":    []map[string]any{tc.option},
					},
				},
			}, nil)
			assert.Equal(t, http.StatusOK, rec.Code)
			if tc.wantErr != "" {
				assert.Contains(t, rec.Body.String(), `"isError":true`)
				assert.Contains(t, rec.Body.String(), tc.wantErr)
				return
			}
			assert.NotContains(t, rec.Body.String(), `"isError":true`)
			require.Len(t, gotReq.Options, 1)
			assert.Equal(t, tc.wantDelay, gotReq.Options[0].DelaySeconds)
		})
	}
}

func TestApprovalsMCPHandler_StageApprovalPolicyRejection(t *testing.T) {
	t.Parallel()
	cfg := testApprovalsConfig(t)
	h := NewApprovalsMCPHandler(ApprovalsMCPConfig{
		AgentName:      "aerial",
		Client:         &stubApprovalClient{},
		ConfigProvider: func() *config.Config { return cfg },
	})

	tests := []struct {
		name    string
		server  string
		tool    string
		wantErr string
	}{
		{name: "disallow_approvals_recursion", server: "approvals", tool: "stage_approval", wantErr: "disallowed"},
		{name: "disallow_checklist_recursion", server: "checklist", tool: "progress_checklist", wantErr: "disallowed"},
		{name: "unknown_server", server: "nonexistent", tool: "do_thing", wantErr: "unknown or non-HTTP"},
		{name: "stdio_server_rejected", server: "stdio_tool", tool: "run", wantErr: "unknown or non-HTTP"},
		{name: "disabled_tool", server: "homeassistant", tool: "delete_all", wantErr: "not permitted"},
		{name: "not_in_enabled_tools", server: "homeassistant", tool: "reboot", wantErr: "not permitted"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := postApprovalsRPC(t, h, map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"method":  "tools/call",
				"params": map[string]any{
					"name": toolStageApproval,
					"arguments": map[string]any{
						"title":      "Test",
						"channel_id": "12345",
						"options": []map[string]any{
							{
								"id":    "go",
								"label": "Go",
								"actions": []map[string]any{
									{"server": tc.server, "tool": tc.tool},
								},
							},
						},
					},
				},
			}, nil)
			assert.Equal(t, http.StatusOK, rec.Code)
			assert.Contains(t, rec.Body.String(), `"isError":true`)
			assert.Contains(t, rec.Body.String(), tc.wantErr)
		})
	}
}

func TestApprovalsMCPHandler_GetListCancel(t *testing.T) {
	t.Parallel()
	store := &stubApprovalStore{
		getFn: func(_ context.Context, id string) (approvals.Approval, error) {
			if id == "missing-1" {
				return approvals.Approval{}, approvals.ErrNotFound
			}
			return approvals.Approval{ID: id, Status: approvals.StatusPending, Title: "Found"}, nil
		},
		listFn: func(_ context.Context, filter approvals.ListFilter) ([]approvals.Approval, error) {
			return []approvals.Approval{{ID: "a1", Agent: filter.Agent, Status: filter.Status}}, nil
		},
	}
	client := &stubApprovalClient{
		cancelFn: func(_ context.Context, id string, req approvals.CancelRequest, idempotencyKey ...string) (approvals.Approval, error) {
			if id == "err-1" {
				return approvals.Approval{}, errors.New("conflict")
			}
			return approvals.Approval{ID: id, Status: approvals.StatusCancelled, ErrorMessage: req.Reason}, nil
		},
	}
	h := NewApprovalsMCPHandler(ApprovalsMCPConfig{
		AgentName: "aerial",
		Store:     store,
		Client:    client,
	})

	tests := []struct {
		name        string
		tool        string
		args        map[string]any
		wantErr     bool
		wantContain []string
	}{
		{name: "get_found", tool: toolGetApproval, args: map[string]any{"approval_id": "a1"}, wantContain: []string{"Found"}},
		{name: "get_not_found", tool: toolGetApproval, args: map[string]any{"approval_id": "missing-1"}, wantErr: true, wantContain: []string{"not found"}},
		{name: "list", tool: toolListApprovals, args: map[string]any{"status": "pending", "limit": 10}, wantContain: []string{"approvals", "aerial", "pending"}},
		{name: "cancel_ok", tool: toolCancelApproval, args: map[string]any{"approval_id": "a1", "reason": "no longer needed"}, wantContain: []string{"cancelled"}},
		{name: "cancel_error", tool: toolCancelApproval, args: map[string]any{"approval_id": "err-1"}, wantErr: true, wantContain: []string{"conflict"}},
		{name: "unknown_tool", tool: "no_such_tool", args: map[string]any{}, wantErr: true, wantContain: []string{"unknown tool"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := postApprovalsRPC(t, h, map[string]any{
				"jsonrpc": "2.0", "id": 1, "method": "tools/call",
				"params": map[string]any{"name": tc.tool, "arguments": tc.args},
			}, nil)
			assert.Equal(t, http.StatusOK, rec.Code)
			for _, sub := range tc.wantContain {
				assert.Contains(t, rec.Body.String(), sub)
			}
			if tc.wantErr {
				assert.Contains(t, rec.Body.String(), `"isError":true`)
			} else {
				assert.NotContains(t, rec.Body.String(), `"isError":true`)
			}
		})
	}
}
