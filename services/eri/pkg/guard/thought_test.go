package guard

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewThoughtEventRequest_OutputFallbacks(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		rawPayload string
		wantOutput string
		wantInput  string
		wantError  bool
		wantTool   string
		wantConv   string
		wantSess   string
	}{
		{
			name:       "tool_response snake json object",
			rawPayload: `{"session_id":"s1","tool_name":"Read","tool_input":{"file_path":"/a.go"},"tool_response":{"content":"ok"}}`,
			wantOutput: `{"content":"ok"}`,
			wantInput:  `{"file_path":"/a.go"}`,
			wantTool:   "Read",
			wantConv:   "s1",
			wantSess:   "s1",
		},
		{
			name:       "toolResponse camel json string unquoted",
			rawPayload: `{"conversationId":"c1","toolCall":{"name":"run_command","args":{"CommandLine":"ls"}},"toolResponse":"file1.go\nfile2.go"}`,
			wantOutput: "file1.go\nfile2.go",
			wantInput:  `{"CommandLine":"ls"}`,
			wantTool:   "run_command",
			wantConv:   "c1",
		},
		{
			name:       "tool_result snake wins over result and output",
			rawPayload: `{"conversationId":"c1","toolCall":{"name":"bash"},"tool_result":"from-tool-result","result":"from-result","output":"from-output"}`,
			wantOutput: "from-tool-result",
			wantTool:   "bash",
			wantConv:   "c1",
		},
		{
			name:       "toolResult camel used when earlier fields null",
			rawPayload: `{"conversationId":"c1","toolCall":{"name":"bash"},"tool_response":null,"tool_result":"   ","toolResult":"from-camel-result"}`,
			wantOutput: "from-camel-result",
			wantTool:   "bash",
			wantConv:   "c1",
		},
		{
			name:       "result field captured",
			rawPayload: `{"conversationId":"c1","toolCall":{"name":"bash"},"result":{"exit":0}}`,
			wantOutput: `{"exit":0}`,
			wantTool:   "bash",
			wantConv:   "c1",
		},
		{
			name:       "output field captured",
			rawPayload: `{"conversationId":"c1","toolCall":{"name":"bash"},"output":"done"}`,
			wantOutput: "done",
			wantTool:   "bash",
			wantConv:   "c1",
		},
		{
			name:       "falls back to error when no output fields",
			rawPayload: `{"conversationId":"c1","toolCall":{"name":"bash"},"error":"exit status 1"}`,
			wantOutput: "exit status 1",
			wantError:  true,
			wantTool:   "bash",
			wantConv:   "c1",
		},
		{
			name:       "null args becomes empty tool_input",
			rawPayload: `{"conversationId":"c1","toolCall":{"name":"bash","args":null},"output":"ok"}`,
			wantOutput: "ok",
			wantInput:  "",
			wantTool:   "bash",
			wantConv:   "c1",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var p Payload
			require.NoError(t, json.Unmarshal([]byte(tc.rawPayload), &p))
			got := NewThoughtEventRequest(p, "daemon-1")
			assert.Equal(t, "daemon-1", got.DaemonID)
			assert.Equal(t, tc.wantConv, got.ConversationID)
			assert.Equal(t, tc.wantSess, got.SessionID)
			assert.Equal(t, tc.wantTool, got.ToolName)
			assert.Equal(t, tc.wantInput, got.ToolInput)
			assert.Equal(t, tc.wantOutput, got.ToolOutput)
			assert.Equal(t, tc.wantError, got.IsError)
		})
	}
}

func TestNewThoughtEventRequest_TruncationBounds(t *testing.T) {
	t.Parallel()
	longArgs := strings.Repeat("é", 750)
	longOut := strings.Repeat("界", 4000) // 12,000 bytes (> 8 KB)

	p := Payload{
		ConversationID: "c-bound",
		ToolCall: ToolCall{
			Name: "write_file",
			Args: json.RawMessage(`"` + longArgs + `"`),
		},
		Output: json.RawMessage(`"` + longOut + `"`),
	}

	got := NewThoughtEventRequest(p, "d1")
	assert.True(t, utf8.ValidString(got.ToolInput))
	assert.Equal(t, 600, utf8.RuneCountInString(got.ToolInput))
	assert.True(t, utf8.ValidString(got.ToolOutput))
	assert.Equal(t, 8190, len(got.ToolOutput)) // 2730 * 3 bytes UTF-8 safe cut
}

func TestHTTPThoughtReporter_ReportToolEvent(t *testing.T) {
	t.Parallel()
	t.Run("invalid endpoint fails open", func(t *testing.T) {
		t.Parallel()
		bad := &HTTPThoughtReporter{Endpoint: "http://[::1]:namedport", DaemonID: "d1"}
		assert.Nil(t, bad.ReportToolEvent(context.Background(), Payload{ConversationID: "c1"}))
	})

	t.Run("nil client uses fallback transport and timeout", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"thoughts":["Hindsight thought #1: check flag"]}`))
		}))
		t.Cleanup(srv.Close)

		reporter := &HTTPThoughtReporter{Endpoint: srv.URL, DaemonID: "d1"}
		got := reporter.ReportToolEvent(context.Background(), Payload{ConversationID: "c1"})
		assert.Equal(t, []string{"Hindsight thought #1: check flag"}, got)
	})

	t.Run("closed server fails open silently", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		url := srv.URL
		srv.Close()

		reporter := &HTTPThoughtReporter{Endpoint: url, DaemonID: "d1", Client: srv.Client()}
		assert.Nil(t, reporter.ReportToolEvent(context.Background(), Payload{ConversationID: "c1"}))
	})

	tests := []struct {
		name       string
		statusCode int
		respBody   string
		hang       bool
		want       []string
	}{
		{
			name:       "returns non-empty trimmed thoughts",
			statusCode: http.StatusOK,
			respBody:   `{"thoughts":["  Hindsight thought #1: alpha  ","","   ","Hindsight thought #2: beta"]}`,
			want:       []string{"Hindsight thought #1: alpha", "Hindsight thought #2: beta"},
		},
		{
			name:       "non-200 status ignores thoughts body and fails open",
			statusCode: http.StatusInternalServerError,
			respBody:   `{"thoughts":["must not surface"]}`,
		},
		{
			name:       "malformed json fails open",
			statusCode: http.StatusOK,
			respBody:   `{not-json`,
		},
		{
			name:       "timeout fails open",
			statusCode: http.StatusOK,
			hang:       true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			release := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.hang {
					<-release
					return
				}
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.respBody))
			}))
			t.Cleanup(func() {
				close(release)
				srv.Close()
			})

			reporter := &HTTPThoughtReporter{Endpoint: srv.URL, DaemonID: "d1", Client: srv.Client()}
			got := reporter.ReportToolEvent(context.Background(), Payload{
				ConversationID: "c1",
				ToolCall:       ToolCall{Name: "read_file"},
				Output:         json.RawMessage(`"ok"`),
			})
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestProcessWithOptions_PostThought(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		input         string
		respBody      string
		nilRep        bool
		wantOut       string
		wantCalls     int
		wantSkipDrain bool
	}{
		{
			name:          "agy enqueues without draining or emitting injectSteps",
			input:         `{"conversationId":"c1","toolCall":{"name":"read_file","args":{"Path":"/a.go"}},"output":"hello"}`,
			respBody:      `{"thoughts":["Hindsight thought #1: mind tests"]}`,
			wantOut:       "{}\n",
			wantCalls:     1,
			wantSkipDrain: true,
		},
		{
			name:          "claude emits PostToolUse additionalContext without permissionDecision",
			input:         `{"session_id":"s1","hook_event_name":"PostToolUse","tool_name":"Read","tool_input":{"file_path":"/a.go"},"tool_response":{"content":"hello"}}`,
			respBody:      `{"thoughts":["Hindsight thought #1: note A","Hindsight thought #2: note B"]}`,
			wantOut:       `{"hookSpecificOutput":{"hookEventName":"PostToolUse","additionalContext":"Hindsight thought #1: note A\n\nHindsight thought #2: note B"}}` + "\n",
			wantCalls:     1,
			wantSkipDrain: false,
		},
		{
			name:      "subagent claude payload short-circuits to empty object",
			input:     `{"session_id":"s1","agent_id":"sub-1","hook_event_name":"PostToolUse","tool_name":"Read","tool_input":{"file_path":"/a.go"},"tool_response":"hello"}`,
			respBody:  `{"thoughts":["should not leak"]}`,
			wantOut:   "{}\n",
			wantCalls: 0,
		},
		{
			name:      "subagent agy payload short-circuits to empty object",
			input:     `{"conversationId":"c1","agent_id":"sub-2","toolCall":{"name":"read_file"},"output":"hello"}`,
			respBody:  `{"thoughts":["should not leak"]}`,
			wantOut:   "{}\n",
			wantCalls: 0,
		},
		{
			name:      "empty thoughts emit empty object for claude",
			input:     `{"session_id":"s1","hook_event_name":"PostToolUse","tool_name":"Read","tool_input":{},"tool_response":"hello"}`,
			respBody:  `{"thoughts":[]}`,
			wantOut:   "{}\n",
			wantCalls: 1,
		},
		{
			name:      "nil reporter emits empty object",
			input:     `{"session_id":"s1","hook_event_name":"PostToolUse","tool_name":"Read","tool_input":{}}`,
			nilRep:    true,
			wantOut:   "{}\n",
			wantCalls: 0,
		},
		{
			name:      "malformed json fails open with empty object",
			input:     `{malformed`,
			respBody:  `{"thoughts":["unused"]}`,
			wantOut:   "{}\n",
			wantCalls: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			var gotReq ThoughtEventRequest
			opts := testOptions(t)
			if !tc.nilRep {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					calls.Add(1)
					assert.NoError(t, json.NewDecoder(r.Body).Decode(&gotReq))
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(tc.respBody))
				}))
				t.Cleanup(srv.Close)
				opts.ThoughtReporter = &HTTPThoughtReporter{Endpoint: srv.URL, DaemonID: "d1", Client: srv.Client()}
			}

			var out bytes.Buffer
			require.NoError(t, ProcessWithOptions(strings.NewReader(tc.input), &out, "post-thought", opts))
			assert.Equal(t, tc.wantOut, out.String())
			assert.Equal(t, tc.wantCalls, int(calls.Load()))
			if tc.wantCalls > 0 {
				assert.Equal(t, tc.wantSkipDrain, gotReq.SkipDrain)
				assert.False(t, gotReq.DrainOnly)
			}
		})
	}
}

func TestProcessWithOptions_PreInvocationDrainsAgyThoughts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		input     string
		respBody  string
		wantOut   string
		wantCalls int
	}{
		{
			name:      "agy invocation > 1 drains thoughts into injectSteps",
			input:     `{"conversationId":"c1","invocationNum":2}`,
			respBody:  `{"thoughts":["Hindsight thought #1: mind tests","Hindsight thought #2: check config"]}`,
			wantOut:   `{"injectSteps":[{"userMessage":"Hindsight thought #1: mind tests"},{"userMessage":"Hindsight thought #2: check config"}]}` + "\n",
			wantCalls: 1,
		},
		{
			name:      "agy invocation 1 skips thought drain",
			input:     `{"conversationId":"c1","invocationNum":1}`,
			respBody:  `{"thoughts":["Hindsight thought #1: too early"]}`,
			wantOut:   "{}\n",
			wantCalls: 0,
		},
		{
			name:      "agy subagent skips thought drain",
			input:     `{"conversationId":"c1","invocationNum":2,"agent_id":"sub-1"}`,
			respBody:  `{"thoughts":["should not leak"]}`,
			wantOut:   "{}\n",
			wantCalls: 0,
		},
		{
			name:      "claude UserPromptSubmit skips thought drain",
			input:     `{"session_id":"s1","hook_event_name":"UserPromptSubmit","invocationNum":2}`,
			respBody:  `{"thoughts":["claude drains on PostToolUse"]}`,
			wantOut:   "{}\n",
			wantCalls: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int32
			var gotReq ThoughtEventRequest
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&gotReq))
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(tc.respBody))
			}))
			t.Cleanup(srv.Close)

			opts := testOptions(t)
			opts.ThoughtReporter = &HTTPThoughtReporter{Endpoint: srv.URL, DaemonID: "d1", Client: srv.Client()}

			var out bytes.Buffer
			require.NoError(t, ProcessWithOptions(strings.NewReader(tc.input), &out, "pre-invocation", opts))
			assert.Equal(t, tc.wantOut, out.String())
			assert.Equal(t, tc.wantCalls, int(calls.Load()))
			if tc.wantCalls > 0 {
				assert.True(t, gotReq.DrainOnly)
				assert.False(t, gotReq.SkipDrain)
				assert.Equal(t, "c1", gotReq.ConversationID)
			}
		})
	}
}

func TestOptionsFromEnv_ThoughtReporter(t *testing.T) {
	t.Parallel()
	opts := OptionsFromEnv(mapEnv(map[string]string{"ERI_DAEMON_ID": "daemon-thoughts"}))
	reporter, ok := opts.ThoughtReporter.(*HTTPThoughtReporter)
	require.True(t, ok, "expected *HTTPThoughtReporter, got %T", opts.ThoughtReporter)
	assert.Equal(t, ThoughtEventURL, reporter.Endpoint)
	assert.Equal(t, "daemon-thoughts", reporter.DaemonID)

	emptyOpts := OptionsFromEnv(mapEnv(nil))
	assert.Nil(t, emptyOpts.ThoughtReporter)
}

func TestProcessWithOptions_InvocationFailOpenEmitsEmptyObject(t *testing.T) {
	t.Parallel()
	t.Run("post-thought panic reader emits empty object", func(t *testing.T) {
		t.Parallel()
		var out bytes.Buffer
		require.NoError(t, ProcessWithOptions(panicReader{}, &out, "post-thought", testOptions(t)))
		assert.Equal(t, "{}\n", out.String())
	})

	tests := []struct {
		name  string
		mode  string
		input string
	}{
		{name: "post-thought empty reader emits empty object", mode: "post-thought", input: "   "},
		{name: "pre-invocation invalid json emits empty object", mode: "pre-invocation", input: "{bad"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			require.NoError(t, ProcessWithOptions(strings.NewReader(tc.input), &out, tc.mode, testOptions(t)))
			assert.Equal(t, "{}\n", out.String())
		})
	}
}
