package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/services/eri/pkg/approvals"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/env"
)

const (
	toolStageApproval  = "stage_approval"
	toolGetApproval    = "get_approval"
	toolListApprovals  = "list_approvals"
	toolCancelApproval = "cancel_approval"
	mcpKeyTools        = "tools"
	schemaKeyType      = "type"
	schemaKeyDesc      = "description"
	schemaKeyProps     = "properties"
	schemaKeyReq       = "required"
	schemaTypeObject   = "object"
	schemaTypeString   = "string"
	fieldTitle         = "title"
)

// ApprovalClient invokes ApprovalObject mutations via Restate ingress.
type ApprovalClient interface {
	StageApproval(ctx context.Context, approvalID string, req approvals.StageRequest, idempotencyKey ...string) (approvals.Approval, error)
	CancelApproval(ctx context.Context, approvalID string, req approvals.CancelRequest, idempotencyKey ...string) (approvals.Approval, error)
}

// ApprovalsMCPConfig configures ApprovalsMCPHandler.
type ApprovalsMCPConfig struct {
	AgentName      string
	Store          approvals.Store
	Client         ApprovalClient
	ClientProvider func() ApprovalClient
	ConfigProvider func() *config.Config
}

// ApprovalsMCPHandler serves the Streamable HTTP MCP endpoint for the deterministic Action Approval Queue.
type ApprovalsMCPHandler struct {
	agentName      string
	store          approvals.Store
	client         ApprovalClient
	clientProvider func() ApprovalClient
	configProvider func() *config.Config
}

// NewApprovalsMCPHandler returns an ApprovalsMCPHandler configured by cfg.
func NewApprovalsMCPHandler(cfg ApprovalsMCPConfig) *ApprovalsMCPHandler {
	return &ApprovalsMCPHandler{
		agentName:      approvals.NormalizeAgent(cfg.AgentName),
		store:          cfg.Store,
		client:         cfg.Client,
		clientProvider: cfg.ClientProvider,
		configProvider: cfg.ConfigProvider,
	}
}

// Register mounts POST /internal/approvals/mcp on mux.
func (h *ApprovalsMCPHandler) Register(mux *http.ServeMux) {
	mux.Handle("POST "+env.ApprovalsMCPPath, h)
}

// ServeHTTP handles JSON-RPC 2.0 Streamable HTTP MCP requests for the approvals queue.
func (h *ApprovalsMCPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	serveStreamableJSONRPC(w, r, "aerial-approvals",
		func() any { return approvalsToolDefinitions() },
		h.handleToolCall,
	)
}

func (h *ApprovalsMCPHandler) resolveClient() ApprovalClient {
	if h.clientProvider != nil {
		if c := h.clientProvider(); c != nil {
			return c
		}
	}
	return h.client
}

func (h *ApprovalsMCPHandler) resolveConfig() *config.Config {
	if h.configProvider != nil {
		return h.configProvider()
	}
	return config.ActiveConfig()
}

func (h *ApprovalsMCPHandler) resolveAgent(r *http.Request) string {
	if hdr := strings.TrimSpace(r.Header.Get(HeaderAerialAgent)); hdr != "" {
		return approvals.NormalizeAgent(hdr)
	}
	return h.agentName
}

func (h *ApprovalsMCPHandler) handleToolCall(r *http.Request, rawParams json.RawMessage) (string, bool) {
	var params checklistCallParams
	if err := json.Unmarshal(rawParams, &params); err != nil {
		return "invalid tool call params: " + err.Error(), true
	}

	argsBytes := bytes.TrimSpace(params.Arguments)
	if len(argsBytes) == 0 || bytes.Equal(argsBytes, []byte("null")) {
		argsBytes = []byte("{}")
	}

	switch params.Name {
	case toolStageApproval:
		return h.callStageApproval(r, argsBytes)
	case toolGetApproval:
		return h.callGetApproval(r, argsBytes)
	case toolListApprovals:
		return h.callListApprovals(r, argsBytes)
	case toolCancelApproval:
		return h.callCancelApproval(r, argsBytes)
	default:
		return "unknown tool: " + params.Name, true
	}
}

type stageApprovalArgs struct {
	Title          string                     `json:"title"`
	Summary        string                     `json:"summary,omitempty"`
	ChannelID      string                     `json:"channel_id"`
	Options        []approvals.ApprovalOption `json:"options"`
	OutputMode     string                     `json:"output_mode,omitempty"`
	TTLSeconds     int                        `json:"ttl_seconds,omitempty"`
	IdempotencyKey string                     `json:"idempotency_key,omitempty"`
}

func (h *ApprovalsMCPHandler) callStageApproval(r *http.Request, argsBytes []byte) (string, bool) {
	var args stageApprovalArgs
	if err := json.Unmarshal(argsBytes, &args); err != nil {
		return "invalid arguments: " + err.Error(), true
	}

	agentName := h.resolveAgent(r)
	turnID := strings.TrimSpace(r.Header.Get(HeaderAerialTurnID))

	approvalID := uuid.NewString()
	if key := strings.TrimSpace(args.IdempotencyKey); key != "" {
		approvalID = approvals.ApprovalIDFromKey(agentName, key)
	}

	req := approvals.StageRequest{
		ID:             approvalID,
		IdempotencyKey: strings.TrimSpace(args.IdempotencyKey),
		Agent:          agentName,
		ChannelID:      strings.TrimSpace(args.ChannelID),
		Title:          args.Title,
		Summary:        args.Summary,
		Options:        args.Options,
		OutputMode:     args.OutputMode,
		TTLSeconds:     approvals.NormalizeTTLSeconds(args.TTLSeconds),
		TurnID:         turnID,
	}
	if err := req.Validate(); err != nil {
		return "validation failed: " + err.Error(), true
	}

	if err := h.validateOptionActions(req.Options); err != nil {
		return err.Error(), true
	}

	client := h.resolveClient()
	if client == nil {
		return "approval service unavailable", true
	}

	idempotencyKey := "approval:" + approvalID + ":stage"
	out, err := client.StageApproval(r.Context(), approvalID, req, idempotencyKey)
	if err != nil {
		return "failed to stage approval: " + err.Error(), true
	}
	return marshalApprovalJSON(out)
}

func (h *ApprovalsMCPHandler) validateOptionActions(options []approvals.ApprovalOption) error {
	cfg := h.resolveConfig()
	resolved := env.ResolveDiscordMCPServers(cfg)

	for i, opt := range options {
		for j, act := range opt.Actions {
			server := strings.TrimSpace(act.Server)
			tool := strings.TrimSpace(act.Tool)
			if strings.EqualFold(server, "approvals") || strings.EqualFold(server, "checklist") {
				return oops.In(errDomain).Errorf("option[%d].action[%d]: server %q is disallowed for action approvals", i, j, server)
			}
			srv, ok := resolved[server]
			if !ok {
				return oops.In(errDomain).Errorf("option[%d].action[%d]: unknown or non-HTTP MCP server %q", i, j, server)
			}
			if !srv.Policy.AllowsTool(tool) {
				return oops.In(errDomain).Errorf("option[%d].action[%d]: tool %q is not permitted on server %q", i, j, tool, server)
			}
		}
	}
	return nil
}

type getApprovalArgs struct {
	ApprovalID string `json:"approval_id"`
}

func (h *ApprovalsMCPHandler) callGetApproval(r *http.Request, argsBytes []byte) (string, bool) {
	var args getApprovalArgs
	if err := json.Unmarshal(argsBytes, &args); err != nil {
		return "invalid arguments: " + err.Error(), true
	}
	approvalID := strings.TrimSpace(args.ApprovalID)
	if err := approvals.ValidateApprovalID(approvalID); err != nil {
		return "validation failed: " + err.Error(), true
	}
	if h.store == nil {
		return "approval store unavailable", true
	}
	out, err := h.store.Get(r.Context(), approvalID)
	if err != nil {
		if errors.Is(err, approvals.ErrNotFound) {
			return fmt.Sprintf("approval %q not found", approvalID), true
		}
		return "failed to get approval: " + err.Error(), true
	}
	return marshalApprovalJSON(out)
}

type listApprovalsArgs struct {
	Status    string `json:"status,omitempty"`
	ChannelID string `json:"channel_id,omitempty"`
	Limit     int    `json:"limit,omitempty"`
}

func (h *ApprovalsMCPHandler) callListApprovals(r *http.Request, argsBytes []byte) (string, bool) {
	var args listApprovalsArgs
	if err := json.Unmarshal(argsBytes, &args); err != nil {
		return "invalid arguments: " + err.Error(), true
	}
	if h.store == nil {
		return "approval store unavailable", true
	}
	items, err := h.store.List(r.Context(), approvals.ListFilter{
		Agent:     h.resolveAgent(r),
		Status:    strings.TrimSpace(args.Status),
		ChannelID: strings.TrimSpace(args.ChannelID),
		Limit:     args.Limit,
	})
	if err != nil {
		return "failed to list approvals: " + err.Error(), true
	}
	if items == nil {
		items = []approvals.Approval{}
	}
	return marshalApprovalJSON(map[string]any{"approvals": items})
}

type cancelApprovalArgs struct {
	ApprovalID string `json:"approval_id"`
	Reason     string `json:"reason,omitempty"`
}

func (h *ApprovalsMCPHandler) callCancelApproval(r *http.Request, argsBytes []byte) (string, bool) {
	var args cancelApprovalArgs
	if err := json.Unmarshal(argsBytes, &args); err != nil {
		return "invalid arguments: " + err.Error(), true
	}
	approvalID := strings.TrimSpace(args.ApprovalID)
	if err := approvals.ValidateApprovalID(approvalID); err != nil {
		return "validation failed: " + err.Error(), true
	}
	client := h.resolveClient()
	if client == nil {
		return "approval service unavailable", true
	}
	decidedBy := strutil.FirstNonEmpty(strings.TrimSpace(r.Header.Get(HeaderAerialAgent)), h.agentName)
	req := approvals.CancelRequest{
		ApprovalID: approvalID,
		DecidedBy:  decidedBy,
		Reason:     strings.TrimSpace(args.Reason),
	}
	idempotencyKey := "approval:" + approvalID + ":cancel"
	out, err := client.CancelApproval(r.Context(), approvalID, req, idempotencyKey)
	if err != nil {
		return "failed to cancel approval: " + err.Error(), true
	}
	return marshalApprovalJSON(out)
}

func marshalApprovalJSON(v any) (string, bool) {
	b, err := json.Marshal(v)
	if err != nil {
		return "failed to marshal response: " + err.Error(), true
	}
	return string(b), false
}

type approvalToolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func approvalsToolDefinitions() []approvalToolDef {
	const (
		schemaKeyItems    = "items"
		schemaTypeArray   = "array"
		schemaTypeInteger = "integer"
		fieldChannelID    = "channel_id"
		fieldApprovalID   = "approval_id"
		fieldTool         = "tool"
	)
	return []approvalToolDef{
		{
			Name:        toolStageApproval,
			Description: "Stage a deterministic multi-choice action approval card in Discord. Each button is an entry in options; options with empty actions and no wake_prompt complete quietly (e.g. Reject/Dismiss), while options with wake_prompt wake the thread with an agent turn.",
			InputSchema: map[string]any{
				schemaKeyType: schemaTypeObject,
				schemaKeyReq:  []string{fieldTitle, fieldChannelID, "options"},
				schemaKeyProps: map[string]any{
					fieldTitle:        map[string]any{schemaKeyType: schemaTypeString, schemaKeyDesc: "Short title for the approval card (1-200 chars)."},
					"summary":         map[string]any{schemaKeyType: schemaTypeString, schemaKeyDesc: "Optional context explaining what is being requested (up to 2000 chars)."},
					fieldChannelID:    map[string]any{schemaKeyType: schemaTypeString, schemaKeyDesc: "Discord channel or thread ID where the approval card will be posted."},
					"ttl_seconds":     map[string]any{schemaKeyType: schemaTypeInteger, schemaKeyDesc: "Optional expiration TTL in seconds (omitted or 0 defaults to 86400s / 24 hours, max 604800)."},
					"idempotency_key": map[string]any{schemaKeyType: schemaTypeString, schemaKeyDesc: "Optional idempotency key to derive a deterministic approval_id and deduplicate retries."},
					"output_mode":     map[string]any{schemaKeyType: schemaTypeString, "enum": []string{"none", "raw", "summarize"}, schemaKeyDesc: "Optional. Controls how non-empty tool output is delivered on success: 'none' (default, quiet for side effects), 'raw' (post redacted output as a reply to the card), or 'summarize' (concise human summary replied to the card)."},
					"options": map[string]any{
						schemaKeyType: schemaTypeArray,
						schemaKeyDesc: "1 to 10 clickable button options.",
						schemaKeyItems: map[string]any{
							schemaKeyType: schemaTypeObject,
							schemaKeyReq:  []string{"id", "label"},
							schemaKeyProps: map[string]any{
								"id":            map[string]any{schemaKeyType: schemaTypeString, schemaKeyDesc: "Option ID matching ^[a-z0-9][a-z0-9_-]{0,23}$."},
								"label":         map[string]any{schemaKeyType: schemaTypeString, schemaKeyDesc: "Button label (1-80 chars)."},
								"style":         map[string]any{schemaKeyType: schemaTypeString, "enum": []string{"primary", "secondary", "success", "danger"}},
								"summary":       map[string]any{schemaKeyType: schemaTypeString, schemaKeyDesc: "Optional description of what this choice does."},
								"wake_prompt":   map[string]any{schemaKeyType: schemaTypeString, schemaKeyDesc: "Optional prompt that wakes the Discord thread with an agent turn when this option is selected (either standalone when actions is empty, or after actions succeed; max 4000 chars)."},
								"delay_seconds": map[string]any{schemaKeyType: schemaTypeInteger, schemaKeyDesc: "Optional execution delay in seconds (0-604800 / 7 days; omitted or 0 executes immediately). When positive, clicking schedules durable execution after the delay and remains cancellable via cancel_approval until it fires. Cannot be set on pure dismiss options with empty actions and no wake_prompt."},
								"actions": map[string]any{
									schemaKeyType: schemaTypeArray,
									schemaKeyDesc: "Zero or more MCP tool calls to execute deterministically when chosen.",
									schemaKeyItems: map[string]any{
										schemaKeyType: schemaTypeObject,
										schemaKeyReq:  []string{"server", fieldTool},
										schemaKeyProps: map[string]any{
											"server":    map[string]any{schemaKeyType: schemaTypeString},
											fieldTool:   map[string]any{schemaKeyType: schemaTypeString},
											"arguments": map[string]any{schemaKeyType: schemaTypeObject},
										},
									},
								},
							},
						},
					},
				},
			},
		},
		{
			Name:        toolGetApproval,
			Description: "Fetch the current state and audit results of an approval by ID.",
			InputSchema: map[string]any{
				schemaKeyType: schemaTypeObject,
				schemaKeyReq:  []string{fieldApprovalID},
				schemaKeyProps: map[string]any{
					fieldApprovalID: map[string]any{schemaKeyType: schemaTypeString, schemaKeyDesc: "Approval ID to look up."},
				},
			},
		},
		{
			Name:        toolListApprovals,
			Description: "List recent approvals filtered optionally by status and channel_id.",
			InputSchema: map[string]any{
				schemaKeyType: schemaTypeObject,
				schemaKeyProps: map[string]any{
					"status":       map[string]any{schemaKeyType: schemaTypeString, schemaKeyDesc: "Optional status filter (pending, scheduled, executing, completed, failed, cancelled, expired)."},
					fieldChannelID: map[string]any{schemaKeyType: schemaTypeString, schemaKeyDesc: "Optional Discord channel ID filter."},
					"limit":        map[string]any{schemaKeyType: schemaTypeInteger, schemaKeyDesc: "Maximum number of rows to return (default 50, max 200)."},
				},
			},
		},
		{
			Name:        toolCancelApproval,
			Description: "Cancel a pending or scheduled approval before it executes or fires.",
			InputSchema: map[string]any{
				schemaKeyType: schemaTypeObject,
				schemaKeyReq:  []string{fieldApprovalID},
				schemaKeyProps: map[string]any{
					fieldApprovalID: map[string]any{schemaKeyType: schemaTypeString, schemaKeyDesc: "Approval ID to cancel."},
					"reason":        map[string]any{schemaKeyType: schemaTypeString, schemaKeyDesc: "Optional cancellation reason."},
				},
			},
		},
	}
}
