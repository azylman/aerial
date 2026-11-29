package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/services/eri/pkg/env"
	"github.com/azylman/aerial/services/eri/pkg/runner"
)

const (
	checklistToolName          = "progress_checklist"
	checklistProtocolVersion   = "2024-11-05"
	checklistJSONRPCVersion    = "2.0"
	checklistTextContentType   = "text"
	checklistHandoffPath       = "/internal/checklist/handoff"
	checklistHandoffCommitPath = "/internal/checklist/handoff/commit"
	checklistHandoffAbortPath  = "/internal/checklist/handoff/abort"
	maxChecklistRequestBytes   = 1 << 20
	jsonRPCParseErrorCode      = -32700
	jsonRPCMethodNotFoundCode  = -32601
)

// ChecklistTurns resolves active turns to their progress checklist handlers.
type ChecklistTurns interface {
	ChecklistHandlerByTurnID(turnID string) runner.ChecklistHandler
	ChecklistHandler(daemonID string) runner.ChecklistHandler
}

// ChecklistMCPHandler serves the loopback-only Streamable HTTP MCP endpoint for
// live per-turn Discord progress checklist updates.
type ChecklistMCPHandler struct {
	turns ChecklistTurns
}

// NewChecklistMCPHandler returns a ChecklistMCPHandler backed by turns.
func NewChecklistMCPHandler(turns ChecklistTurns) *ChecklistMCPHandler {
	return &ChecklistMCPHandler{turns: turns}
}

// Register mounts POST /internal/checklist/mcp and checklist handoff endpoints on mux behind httpkit.LoopbackOnly.
func (h *ChecklistMCPHandler) Register(mux *http.ServeMux) {
	mux.Handle("POST "+env.ChecklistMCPPath, httpkit.LoopbackOnly(h))
	mux.Handle("GET "+checklistHandoffPath, httpkit.LoopbackOnly(http.HandlerFunc(h.handleHandoff)))
	mux.Handle("POST "+checklistHandoffCommitPath, httpkit.LoopbackOnly(http.HandlerFunc(h.handleHandoffCommit)))
	mux.Handle("POST "+checklistHandoffAbortPath, httpkit.LoopbackOnly(http.HandlerFunc(h.handleHandoffAbort)))
}

type checklistRPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type checklistRPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type checklistRPCResponse struct {
	JSONRPC string             `json:"jsonrpc"`
	ID      json.RawMessage    `json:"id"`
	Result  any                `json:"result,omitempty"`
	Error   *checklistRPCError `json:"error,omitempty"`
}

type checklistCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type checklistToolArgs struct {
	Title string   `json:"title"`
	Steps []string `json:"steps"`
	Add   []string `json:"add"`
	Start int      `json:"start"`
	Done  []int    `json:"done"`
}

// ServeHTTP handles JSON-RPC 2.0 Streamable HTTP MCP requests for progress_checklist.
func (h *ChecklistMCPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxChecklistRequestBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeChecklistRPCError(w, http.StatusRequestEntityTooLarge, json.RawMessage("null"), jsonRPCParseErrorCode, "request body too large")
		return
	}

	var req checklistRPCRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeChecklistRPCError(w, http.StatusBadRequest, json.RawMessage("null"), jsonRPCParseErrorCode, "parse error")
		return
	}

	id := req.ID
	if len(bytes.TrimSpace(id)) == 0 {
		id = json.RawMessage("null")
	}

	switch req.Method {
	case "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case "ping":
		writeChecklistRPCResult(w, id, map[string]any{})
	case "initialize":
		writeChecklistRPCResult(w, id, map[string]any{
			"protocolVersion": checklistProtocolVersion,
			"capabilities": map[string]any{
				"tools": map[string]any{},
			},
			"serverInfo": map[string]any{
				"name":    "aerial-checklist",
				"version": "1.0.0",
			},
		})
	case "tools/list":
		writeChecklistRPCResult(w, id, map[string]any{
			"tools": []checklistToolDef{checklistToolDefinition()},
		})
	case mcpMethodToolsCall:
		text := h.handleToolCall(r, req.Params)
		writeChecklistRPCResult(w, id, map[string]any{
			"content": []checklistTextContent{
				{Type: checklistTextContentType, Text: text},
			},
		})
	default:
		if strings.HasPrefix(req.Method, "notifications/") {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		writeChecklistRPCError(w, http.StatusOK, id, jsonRPCMethodNotFoundCode, "method not found: "+req.Method)
	}
}

type checklistTextContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type checklistSchemaItems struct {
	Type string `json:"type"`
}

type checklistSchemaProp struct {
	Type        string                `json:"type"`
	Items       *checklistSchemaItems `json:"items,omitempty"`
	Description string                `json:"description"`
}

type checklistInputSchema struct {
	Type       string                         `json:"type"`
	Properties map[string]checklistSchemaProp `json:"properties"`
}

type checklistToolDef struct {
	Name        string               `json:"name"`
	Description string               `json:"description"`
	InputSchema checklistInputSchema `json:"inputSchema"`
}

func checklistToolDefinition() checklistToolDef {
	const (
		typeArray  = "array"
		typeString = "string"
	)
	return checklistToolDef{
		Name:        checklistToolName,
		Description: "Update a live progress checklist card on Discord for multi-step tasks. No-op when progress cards are disabled.",
		InputSchema: checklistInputSchema{
			Type: "object",
			Properties: map[string]checklistSchemaProp{
				"title": {
					Type:        typeString,
					Description: "Required when starting a checklist (with steps): short plain-language title for the progress card (3-6 words).",
				},
				"steps": {
					Type:        typeArray,
					Items:       &checklistSchemaItems{Type: typeString},
					Description: "Replace the checklist with 2-12 short plain-language steps (all start pending).",
				},
				"add": {
					Type:        typeArray,
					Items:       &checklistSchemaItems{Type: typeString},
					Description: "Append new pending steps without resetting existing statuses.",
				},
				"start": {
					Type:        "integer",
					Description: "1-indexed step position to mark in progress.",
				},
				"done": {
					Type:        typeArray,
					Items:       &checklistSchemaItems{Type: "integer"},
					Description: "1-indexed step positions to mark completed.",
				},
			},
		},
	}
}

func (h *ChecklistMCPHandler) handleToolCall(r *http.Request, rawParams json.RawMessage) string {
	var params checklistCallParams
	if err := json.Unmarshal(rawParams, &params); err != nil {
		return "invalid tool call params: " + err.Error()
	}
	if params.Name != checklistToolName {
		return "unknown tool: " + params.Name
	}

	argsBytes := bytes.TrimSpace(params.Arguments)
	if len(argsBytes) == 0 || bytes.Equal(argsBytes, []byte("null")) {
		return "missing checklist fields: provide steps, add, start, or done"
	}

	var args checklistToolArgs
	if err := json.Unmarshal(argsBytes, &args); err != nil {
		return "invalid arguments: " + err.Error()
	}
	if strings.TrimSpace(args.Title) == "" && len(args.Steps) == 0 && len(args.Add) == 0 && args.Start == 0 && len(args.Done) == 0 {
		return "missing checklist fields: provide title, steps, add, start, or done"
	}

	handler := h.resolveHandler(r)
	if handler == nil {
		return "ok"
	}

	msg, err := handler.HandleChecklist(runner.ChecklistInput{
		Title: args.Title,
		Steps: args.Steps,
		Add:   args.Add,
		Start: args.Start,
		Done:  args.Done,
	})
	if err != nil {
		if msg != "" {
			return msg
		}
		return err.Error()
	}
	if msg == "" {
		return "ok"
	}
	return msg
}

func (h *ChecklistMCPHandler) resolveHandler(r *http.Request) runner.ChecklistHandler {
	if h.turns == nil {
		return nil
	}
	if turnID := strings.TrimSpace(r.Header.Get(HeaderAerialTurnID)); turnID != "" {
		return h.turns.ChecklistHandlerByTurnID(turnID)
	}
	if daemonID := strings.TrimSpace(r.Header.Get(env.DaemonHeader)); daemonID != "" {
		return h.turns.ChecklistHandler(daemonID)
	}
	return nil
}

type checklistHandoffResponse struct {
	Active    bool     `json:"active"`
	ChannelID string   `json:"channel_id,omitempty"`
	MessageID string   `json:"message_id,omitempty"`
	Items     []string `json:"items,omitempty"`
	StartedAt string   `json:"started_at,omitempty"`
}

func (h *ChecklistMCPHandler) handleHandoff(w http.ResponseWriter, r *http.Request) {
	handoffer, ok := h.resolveHandler(r).(runner.ChecklistHandoffer)
	if !ok {
		httpkit.WriteJSON(w, http.StatusOK, checklistHandoffResponse{Active: false})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	snap, active := handoffer.HandoffChecklist(ctx)
	if !active || snap.MessageID == "" {
		httpkit.WriteJSON(w, http.StatusOK, checklistHandoffResponse{Active: false})
		return
	}
	if r.Context().Err() != nil {
		handoffer.AbortChecklistHandoff()
		return
	}
	items := snap.Items
	if items == nil {
		items = []string{}
	}
	var startedAt string
	if !snap.StartedAt.IsZero() {
		startedAt = snap.StartedAt.UTC().Format(time.RFC3339)
	}
	httpkit.WriteJSON(w, http.StatusOK, checklistHandoffResponse{
		Active:    true,
		ChannelID: snap.ChannelID,
		MessageID: snap.MessageID,
		Items:     items,
		StartedAt: startedAt,
	})
}

func (h *ChecklistMCPHandler) handleHandoffCommit(w http.ResponseWriter, r *http.Request) {
	var detached bool
	if handoffer, ok := h.resolveHandler(r).(runner.ChecklistHandoffer); ok {
		detached = handoffer.DetachChecklist()
	}
	httpkit.WriteJSON(w, http.StatusOK, struct {
		Detached bool `json:"detached"`
	}{Detached: detached})
}

func (h *ChecklistMCPHandler) handleHandoffAbort(w http.ResponseWriter, r *http.Request) {
	var aborted bool
	if handoffer, ok := h.resolveHandler(r).(runner.ChecklistHandoffer); ok {
		aborted = handoffer.AbortChecklistHandoff()
	}
	httpkit.WriteJSON(w, http.StatusOK, struct {
		Aborted bool `json:"aborted"`
	}{Aborted: aborted})
}

func writeChecklistRPCResult(w http.ResponseWriter, id json.RawMessage, result any) {
	httpkit.WriteJSON(w, http.StatusOK, checklistRPCResponse{
		JSONRPC: checklistJSONRPCVersion,
		ID:      id,
		Result:  result,
	})
}

func writeChecklistRPCError(w http.ResponseWriter, status int, id json.RawMessage, code int, msg string) {
	httpkit.WriteJSON(w, status, checklistRPCResponse{
		JSONRPC: checklistJSONRPCVersion,
		ID:      id,
		Error:   &checklistRPCError{Code: code, Message: msg},
	})
}
