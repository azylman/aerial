package mcp

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"

	"github.com/azylman/aerial/services/eri/pkg/env"
	"github.com/azylman/aerial/services/eri/pkg/runner"
)

type recordingChecklistHandler struct {
	calls []runner.ChecklistInput
	reply string
	err   error
}

func (r *recordingChecklistHandler) HandleChecklist(input runner.ChecklistInput) (string, error) {
	r.calls = append(r.calls, input)
	return r.reply, r.err
}

func TestChecklistMCPHandler_Protocol(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		body           string
		remoteAddr     string
		wantStatus     int
		wantSubstrings []string
	}{
		{
			name:           "initialize returns protocolVersion and serverInfo",
			body:           `{"jsonrpc":"2.0","id":1,"method":"initialize"}`,
			wantStatus:     http.StatusOK,
			wantSubstrings: []string{`"protocolVersion":"2024-11-05"`, `"aerial-checklist"`},
		},
		{
			name:       "notifications/initialized returns 202 accepted",
			body:       `{"jsonrpc":"2.0","method":"notifications/initialized"}`,
			wantStatus: http.StatusAccepted,
		},
		{
			name:       "other notification returns 202 accepted",
			body:       `{"jsonrpc":"2.0","method":"notifications/cancelled"}`,
			wantStatus: http.StatusAccepted,
		},
		{
			name:           "ping returns empty result",
			body:           `{"jsonrpc":"2.0","id":4,"method":"ping"}`,
			wantStatus:     http.StatusOK,
			wantSubstrings: []string{`"result":{}`},
		},
		{
			name:           "tools/list returns progress_checklist schema",
			body:           `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
			wantStatus:     http.StatusOK,
			wantSubstrings: []string{`"name":"progress_checklist"`, `"title"`, `"steps"`, `"add"`, `"start"`, `"done"`},
		},
		{
			name:           "unknown method returns -32601",
			body:           `{"jsonrpc":"2.0","id":3,"method":"resources/list"}`,
			wantStatus:     http.StatusOK,
			wantSubstrings: []string{`"code":-32601`, `method not found: resources/list`},
		},
		{
			name:           "invalid json returns 400 parse error",
			body:           `{bad-json`,
			wantStatus:     http.StatusBadRequest,
			wantSubstrings: []string{`"code":-32700`, `parse error`},
		},
		{
			name:       "oversized body returns 413",
			body:       strings.Repeat("a", maxChecklistRequestBytes+10),
			wantStatus: http.StatusRequestEntityTooLarge,
		},
		{
			name:       "non-loopback remote addr is rejected",
			body:       `{"jsonrpc":"2.0","id":1,"method":"initialize"}`,
			remoteAddr: "192.0.2.5:12345",
			wantStatus: http.StatusForbidden,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mux := http.NewServeMux()
			NewChecklistMCPHandler(nil).Register(mux)

			req := httptest.NewRequest(http.MethodPost, env.ChecklistMCPPath, strings.NewReader(tc.body))
			if tc.remoteAddr != "" {
				req.RemoteAddr = tc.remoteAddr
			} else {
				req.RemoteAddr = "127.0.0.1:54321"
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			require.Equal(t, tc.wantStatus, rec.Code, "body=%s", rec.Body.String())
			for _, sub := range tc.wantSubstrings {
				assert.Contains(t, rec.Body.String(), sub)
			}
		})
	}
}

func TestChecklistMCPHandler_ToolCall(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		nilRegistry  bool
		turnIDHeader string
		daemonHeader string
		handlerReply string
		handlerErr   error
		body         string
		wantTextSub  string
		wantCalls    []runner.ChecklistInput
	}{
		{
			name:         "correlates by X-Aerial-Turn-Id",
			turnIDHeader: "turn-1",
			handlerReply: "ok",
			body:         `{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"progress_checklist","arguments":{"title":"Deploy API fix","steps":["Check logs","Deploy fix"],"start":1}}}`,
			wantTextSub:  "ok",
			wantCalls:    []runner.ChecklistInput{{Title: "Deploy API fix", Steps: []string{"Check logs", "Deploy fix"}, Start: 1}},
		},
		{
			name:         "falls back to X-Eri-Daemon when X-Aerial-Turn-Id is absent",
			daemonHeader: "d-1",
			handlerReply: "ok; ignored positions: done 7",
			body:         `{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"progress_checklist","arguments":{"add":["Verify"],"done":[1,7]}}}`,
			wantTextSub:  "ok; ignored positions: done 7",
			wantCalls:    []runner.ChecklistInput{{Add: []string{"Verify"}, Done: []int{1, 7}}},
		},
		{
			name:         "unknown X-Aerial-Turn-Id does not fall back to X-Eri-Daemon",
			turnIDHeader: "turn-unknown",
			daemonHeader: "d-1",
			handlerReply: "should-not-run",
			body:         `{"jsonrpc":"2.0","id":12,"method":"tools/call","params":{"name":"progress_checklist","arguments":{"start":1}}}`,
			wantTextSub:  "ok",
		},
		{
			name:         "nil registry returns ok no-op",
			nilRegistry:  true,
			turnIDHeader: "turn-1",
			body:         `{"jsonrpc":"2.0","id":13,"method":"tools/call","params":{"name":"progress_checklist","arguments":{"start":1}}}`,
			wantTextSub:  "ok",
		},
		{
			name:         "empty handler reply defaults to ok",
			turnIDHeader: "turn-1",
			body:         `{"jsonrpc":"2.0","id":14,"method":"tools/call","params":{"name":"progress_checklist","arguments":{"start":1}}}`,
			wantTextSub:  "ok",
			wantCalls:    []runner.ChecklistInput{{Start: 1}},
		},
		{
			name:         "handler error returns error message as tool text",
			turnIDHeader: "turn-1",
			handlerErr:   errors.New("steps must have 2-12 items"),
			body:         `{"jsonrpc":"2.0","id":15,"method":"tools/call","params":{"name":"progress_checklist","arguments":{"steps":["Only one"]}}}`,
			wantTextSub:  "steps must have 2-12 items",
			wantCalls:    []runner.ChecklistInput{{Steps: []string{"Only one"}}},
		},
		{
			name:         "handler error with custom message prefers message",
			turnIDHeader: "turn-1",
			handlerReply: "validation failed: empty step",
			handlerErr:   errors.New("err"),
			body:         `{"jsonrpc":"2.0","id":16,"method":"tools/call","params":{"name":"progress_checklist","arguments":{"steps":["a","b"]}}}`,
			wantTextSub:  "validation failed: empty step",
			wantCalls:    []runner.ChecklistInput{{Steps: []string{"a", "b"}}},
		},
		{
			name:        "invalid tool params returns non-throwing text error",
			body:        `{"jsonrpc":"2.0","id":17,"method":"tools/call","params":"not-an-object"}`,
			wantTextSub: "invalid tool call params",
		},
		{
			name:        "unknown tool returns non-throwing text error",
			body:        `{"jsonrpc":"2.0","id":18,"method":"tools/call","params":{"name":"other_tool","arguments":{"start":1}}}`,
			wantTextSub: "unknown tool: other_tool",
		},
		{
			name:        "null arguments returns non-throwing text error",
			body:        `{"jsonrpc":"2.0","id":19,"method":"tools/call","params":{"name":"progress_checklist","arguments":null}}`,
			wantTextSub: "missing checklist fields",
		},
		{
			name:        "invalid arguments json returns non-throwing text error",
			body:        `{"jsonrpc":"2.0","id":20,"method":"tools/call","params":{"name":"progress_checklist","arguments":{"steps":"bad"}}}`,
			wantTextSub: "invalid arguments",
		},
		{
			name:        "empty arguments object returns non-throwing text error",
			body:        `{"jsonrpc":"2.0","id":21,"method":"tools/call","params":{"name":"progress_checklist","arguments":{}}}`,
			wantTextSub: "missing checklist fields",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var turns ChecklistTurns
			recHandler := &recordingChecklistHandler{reply: tc.handlerReply, err: tc.handlerErr}
			if !tc.nilRegistry {
				reg := runner.NewActiveTurnRegistry()
				reg.Set(runner.ActiveTurn{DaemonID: "d-1", Target: "discord", TurnID: "turn-1"}, trace.SpanContext{})
				reg.SetChecklistHandler("d-1", recHandler)
				turns = reg
			}

			mux := http.NewServeMux()
			NewChecklistMCPHandler(turns).Register(mux)

			req := httptest.NewRequest(http.MethodPost, env.ChecklistMCPPath, strings.NewReader(tc.body))
			req.RemoteAddr = "127.0.0.1:54321"
			if tc.turnIDHeader != "" {
				req.Header.Set(HeaderAerialTurnID, tc.turnIDHeader)
			}
			if tc.daemonHeader != "" {
				req.Header.Set(env.DaemonHeader, tc.daemonHeader)
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			require.Equal(t, http.StatusOK, rec.Code, "body=%s", rec.Body.String())
			var resp struct {
				JSONRPC string `json:"jsonrpc"`
				Result  struct {
					Content []struct {
						Type string `json:"type"`
						Text string `json:"text"`
					} `json:"content"`
				} `json:"result"`
				Error any `json:"error"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp), "unmarshal response; body=%s", rec.Body.String())
			require.Nil(t, resp.Error, "unexpected RPC error")
			require.Len(t, resp.Result.Content, 1)
			require.Equal(t, "text", resp.Result.Content[0].Type)
			assert.Contains(t, resp.Result.Content[0].Text, tc.wantTextSub)
			assert.Equal(t, tc.wantCalls, recHandler.calls)
		})
	}
}
