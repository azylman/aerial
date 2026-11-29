package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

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

type recordingHandoffHandler struct {
	recordingChecklistHandler

	snap     runner.ChecklistHandoffSnapshot
	active   bool
	paused   bool
	detached bool
}

func (r *recordingHandoffHandler) HandoffChecklist(_ context.Context) (runner.ChecklistHandoffSnapshot, bool) {
	if !r.active || r.detached {
		return runner.ChecklistHandoffSnapshot{}, false
	}
	r.paused = true
	return r.snap, true
}

func (r *recordingHandoffHandler) DetachChecklist() bool {
	if !r.active || r.detached {
		return false
	}
	r.paused = false
	r.detached = true
	return true
}

func (r *recordingHandoffHandler) AbortChecklistHandoff() bool {
	if !r.active || r.detached || !r.paused {
		return false
	}
	r.paused = false
	return true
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

			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d; body=%s", rec.Code, tc.wantStatus, rec.Body.String())
			}
			for _, sub := range tc.wantSubstrings {
				if !strings.Contains(rec.Body.String(), sub) {
					t.Errorf("body %q missing %q", rec.Body.String(), sub)
				}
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

			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body=%s", rec.Code, rec.Body.String())
			}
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
			if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
				t.Fatalf("unmarshal response: %v; body=%s", err, rec.Body.String())
			}
			if resp.Error != nil {
				t.Fatalf("unexpected RPC error: %+v", resp.Error)
			}
			if len(resp.Result.Content) != 1 || resp.Result.Content[0].Type != "text" {
				t.Fatalf("unexpected content: %+v", resp.Result.Content)
			}
			if !strings.Contains(resp.Result.Content[0].Text, tc.wantTextSub) {
				t.Errorf("text = %q, want substring %q", resp.Result.Content[0].Text, tc.wantTextSub)
			}
			if !reflect.DeepEqual(recHandler.calls, tc.wantCalls) {
				t.Errorf("handler calls = %+v, want %+v", recHandler.calls, tc.wantCalls)
			}
		})
	}
}

func TestChecklistMCPHandler_HandoffEndpoints(t *testing.T) {
	t.Parallel()

	startedAt := time.Date(2026, 11, 29, 19, 30, 0, 0, time.UTC)

	t.Run("active handoff returns snapshot then commit detaches and second handoff returns inactive", func(t *testing.T) {
		t.Parallel()
		reg := runner.NewActiveTurnRegistry()
		reg.Set(runner.ActiveTurn{DaemonID: "d-1", Target: "discord", TurnID: "turn-1"}, trace.SpanContext{})
		reg.SetChecklistHandler("d-1", &recordingHandoffHandler{
			active: true,
			snap: runner.ChecklistHandoffSnapshot{
				ChannelID: "chan-1",
				MessageID: "msg-123",
				Items:     []string{"Read code", "Write plan"},
				StartedAt: startedAt,
			},
		})

		mux := http.NewServeMux()
		NewChecklistMCPHandler(reg).Register(mux)

		req1 := httptest.NewRequest(http.MethodGet, checklistHandoffPath, http.NoBody)
		req1.RemoteAddr = "127.0.0.1:54321"
		req1.Header.Set(env.DaemonHeader, "d-1")
		rec1 := httptest.NewRecorder()
		mux.ServeHTTP(rec1, req1)
		if rec1.Code != http.StatusOK {
			t.Fatalf("GET handoff status = %d, want 200", rec1.Code)
		}
		var got1 struct {
			Active    bool     `json:"active"`
			ChannelID string   `json:"channel_id"`
			MessageID string   `json:"message_id"`
			Items     []string `json:"items"`
			StartedAt string   `json:"started_at"`
		}
		if err := json.Unmarshal(rec1.Body.Bytes(), &got1); err != nil {
			t.Fatalf("unmarshal handoff: %v", err)
		}
		if !got1.Active || got1.ChannelID != "chan-1" || got1.MessageID != "msg-123" || !reflect.DeepEqual(got1.Items, []string{"Read code", "Write plan"}) || got1.StartedAt != "2026-11-29T19:30:00Z" {
			t.Fatalf("unexpected handoff payload: %+v", got1)
		}

		// Abort resumes paused handoff.
		reqAbort := httptest.NewRequest(http.MethodPost, checklistHandoffAbortPath, http.NoBody)
		reqAbort.RemoteAddr = "127.0.0.1:54321"
		reqAbort.Header.Set(env.DaemonHeader, "d-1")
		recAbort := httptest.NewRecorder()
		mux.ServeHTTP(recAbort, reqAbort)
		if recAbort.Code != http.StatusOK || !strings.Contains(recAbort.Body.String(), `"aborted":true`) {
			t.Fatalf("abort response = (%d, %s), want (200, aborted:true)", recAbort.Code, recAbort.Body.String())
		}

		// Commit detaches.
		reqCommit := httptest.NewRequest(http.MethodPost, checklistHandoffCommitPath, http.NoBody)
		reqCommit.RemoteAddr = "127.0.0.1:54321"
		reqCommit.Header.Set(env.DaemonHeader, "d-1")
		recCommit := httptest.NewRecorder()
		mux.ServeHTTP(recCommit, reqCommit)
		if recCommit.Code != http.StatusOK {
			t.Fatalf("POST commit status = %d, want 200", recCommit.Code)
		}
		if !strings.Contains(recCommit.Body.String(), `"detached":true`) {
			t.Fatalf("commit body = %s, want detached:true", recCommit.Body.String())
		}

		// Second handoff sees active:false; second commit sees detached:false.
		req2 := httptest.NewRequest(http.MethodGet, checklistHandoffPath, http.NoBody)
		req2.RemoteAddr = "127.0.0.1:54321"
		req2.Header.Set(env.DaemonHeader, "d-1")
		rec2 := httptest.NewRecorder()
		mux.ServeHTTP(rec2, req2)
		if !strings.Contains(rec2.Body.String(), `"active":false`) {
			t.Fatalf("second handoff body = %s, want active:false", rec2.Body.String())
		}

		reqCommit2 := httptest.NewRequest(http.MethodPost, checklistHandoffCommitPath, http.NoBody)
		reqCommit2.RemoteAddr = "127.0.0.1:54321"
		reqCommit2.Header.Set(env.DaemonHeader, "d-1")
		recCommit2 := httptest.NewRecorder()
		mux.ServeHTTP(recCommit2, reqCommit2)
		if !strings.Contains(recCommit2.Body.String(), `"detached":false`) {
			t.Fatalf("second commit body = %s, want detached:false", recCommit2.Body.String())
		}
	})

	t.Run("unknown daemon, non-handoffer handler, and non-loopback requests", func(t *testing.T) {
		t.Parallel()
		reg := runner.NewActiveTurnRegistry()
		reg.Set(runner.ActiveTurn{DaemonID: "d-plain", Target: "discord", TurnID: "turn-plain"}, trace.SpanContext{})
		reg.SetChecklistHandler("d-plain", &recordingChecklistHandler{})

		mux := http.NewServeMux()
		NewChecklistMCPHandler(reg).Register(mux)

		for _, tc := range []struct {
			method     string
			path       string
			remoteAddr string
			daemonID   string
			wantStatus int
			wantSubstr string
		}{
			{method: http.MethodGet, path: checklistHandoffPath, remoteAddr: "127.0.0.1:1234", daemonID: "d-plain", wantStatus: http.StatusOK, wantSubstr: `"active":false`},
			{method: http.MethodGet, path: checklistHandoffPath, remoteAddr: "127.0.0.1:1234", daemonID: "d-missing", wantStatus: http.StatusOK, wantSubstr: `"active":false`},
			{method: http.MethodPost, path: checklistHandoffCommitPath, remoteAddr: "127.0.0.1:1234", daemonID: "d-plain", wantStatus: http.StatusOK, wantSubstr: `"detached":false`},
			{method: http.MethodPost, path: checklistHandoffAbortPath, remoteAddr: "127.0.0.1:1234", daemonID: "d-plain", wantStatus: http.StatusOK, wantSubstr: `"aborted":false`},
			{method: http.MethodGet, path: checklistHandoffPath, remoteAddr: "192.0.2.10:1234", daemonID: "d-plain", wantStatus: http.StatusForbidden},
			{method: http.MethodPost, path: checklistHandoffCommitPath, remoteAddr: "192.0.2.10:1234", daemonID: "d-plain", wantStatus: http.StatusForbidden},
			{method: http.MethodPost, path: checklistHandoffAbortPath, remoteAddr: "192.0.2.10:1234", daemonID: "d-plain", wantStatus: http.StatusForbidden},
		} {
			req := httptest.NewRequest(tc.method, tc.path, http.NoBody)
			req.RemoteAddr = tc.remoteAddr
			if tc.daemonID != "" {
				req.Header.Set(env.DaemonHeader, tc.daemonID)
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != tc.wantStatus {
				t.Errorf("%s %s status = %d, want %d", tc.method, tc.path, rec.Code, tc.wantStatus)
			}
			if tc.wantSubstr != "" && !strings.Contains(rec.Body.String(), tc.wantSubstr) {
				t.Errorf("%s %s body = %s, want %s", tc.method, tc.path, rec.Body.String(), tc.wantSubstr)
			}
		}
	})
}
