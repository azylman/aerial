package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/internal/restateclient"
	"github.com/azylman/aerial/services/eri/pkg/llmcall"
)

type failingBodyReader struct{}

func (failingBodyReader) Read([]byte) (int, error) {
	return 0, errors.New("simulated body read error")
}

func (failingBodyReader) Close() error {
	return errors.New("simulated body close error")
}

func TestHandleOpenAIChatCompletions_Rejections(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		method    string
		nilClient bool
		callerKey string
		body      string
		wantCode  int
		wantType  string
		wantMsg   string
	}{
		{
			name: "method not allowed", method: http.MethodGet,
			wantCode: http.StatusMethodNotAllowed, wantType: "invalid_request_error", wantMsg: "Method not allowed",
		},
		{
			name: "nil client", method: http.MethodPost, nilClient: true,
			body:     `{"messages":[{"role":"user","content":"hi"}]}`,
			wantCode: http.StatusServiceUnavailable, wantType: "server_error", wantMsg: "LLM runner not available",
		},
		{
			name: "invalid json", method: http.MethodPost, body: `{bad`,
			wantCode: http.StatusBadRequest, wantType: "invalid_request_error", wantMsg: "Invalid JSON payload",
		},
		{
			name: "empty messages", method: http.MethodPost, body: `{"messages":[]}`,
			wantCode: http.StatusBadRequest, wantType: "invalid_request_error", wantMsg: "messages cannot be empty",
		},
		{
			name: "stream true", method: http.MethodPost,
			body:     `{"stream":true,"messages":[{"role":"user","content":"hi"}]}`,
			wantCode: http.StatusBadRequest, wantType: "invalid_request_error", wantMsg: "stream: true is not supported",
		},
		{
			name: "non-empty tools", method: http.MethodPost,
			body:     `{"tools":[{"type":"function","function":{"name":"f"}}],"messages":[{"role":"user","content":"hi"}]}`,
			wantCode: http.StatusBadRequest, wantType: "invalid_request_error", wantMsg: "tools are not supported",
		},
		{
			name: "tool_choice auto", method: http.MethodPost,
			body:     `{"tool_choice":"auto","messages":[{"role":"user","content":"hi"}]}`,
			wantCode: http.StatusBadRequest, wantType: "invalid_request_error", wantMsg: "tool_choice is not supported",
		},
		{
			name: "tool_choice object", method: http.MethodPost,
			body:     `{"tool_choice":{"type":"function","function":{"name":"f"}},"messages":[{"role":"user","content":"hi"}]}`,
			wantCode: http.StatusBadRequest, wantType: "invalid_request_error", wantMsg: "tool_choice is not supported",
		},
		{
			name: "unsupported content part type", method: http.MethodPost,
			body:     `{"messages":[{"role":"user","content":[{"type":"image_url","text":"nope"}]}]}`,
			wantCode: http.StatusBadRequest, wantType: "invalid_request_error", wantMsg: "unsupported message content part type",
		},
		{
			name: "invalid content json type", method: http.MethodPost,
			body:     `{"messages":[{"role":"user","content":123}]}`,
			wantCode: http.StatusBadRequest, wantType: "invalid_request_error", wantMsg: "message content must be a string or array",
		},
		{
			name: "invalid content parts array json", method: http.MethodPost,
			body:     `{"messages":[{"role":"user","content":[123]}]}`,
			wantCode: http.StatusBadRequest, wantType: "invalid_request_error", wantMsg: "invalid message content parts",
		},
		{
			name: "whitespace only messages", method: http.MethodPost,
			body:     `{"messages":[{"role":"user","content":"   "},{"role":"system","content":null}]}`,
			wantCode: http.StatusBadRequest, wantType: "invalid_request_error", wantMsg: "prompt cannot be empty",
		},
		{
			name: "whitespace only messages with json_object still rejected", method: http.MethodPost,
			body:     `{"response_format":{"type":"json_object"},"messages":[{"role":"user","content":"   "}]}`,
			wantCode: http.StatusBadRequest, wantType: "invalid_request_error", wantMsg: "prompt cannot be empty",
		},
		{
			name: "invalid caller key", method: http.MethodPost, callerKey: "bad key",
			body:     `{"messages":[{"role":"user","content":"hi"}]}`,
			wantCode: http.StatusBadRequest, wantType: "invalid_request_error", wantMsg: "caller key contains invalid byte",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ts, seen := newLLMIngressStub(t, http.StatusOK, `{"response":"should not happen"}`)
			var client *restateclient.RestateIngressClient
			if !tc.nilClient {
				client = restateclient.NewRestateIngressClient(ts.URL, "aerial", ts.Client())
			}
			w := runHTTP(
				handleOpenAIChatCompletions(client),
				tc.method,
				"/internal/v1/chat/completions",
				strings.NewReader(tc.body),
				"Idempotency-Key", tc.callerKey,
			)
			require.Equal(t, tc.wantCode, w.Code, "body: %s", w.Body.String())
			if tc.method != http.MethodPost {
				assert.Equal(t, "POST", w.Header().Get("Allow"))
			}
			var errResp openAIErrorResponse
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &errResp))
			assert.Equal(t, tc.wantType, errResp.Error.Type)
			assert.Contains(t, errResp.Error.Message, tc.wantMsg)
			assert.Empty(t, seen)
		})
	}
}

func TestHandleOpenAIChatCompletions_BodyReadError(t *testing.T) {
	t.Parallel()
	ts, seen := newLLMIngressStub(t, http.StatusOK, `{"response":"unused"}`)
	client := restateclient.NewRestateIngressClient(ts.URL, "aerial", ts.Client())
	req := httptest.NewRequest(http.MethodPost, "/internal/v1/chat/completions", failingBodyReader{})
	w := httptest.NewRecorder()
	handleOpenAIChatCompletions(client)(w, req)

	require.Equal(t, http.StatusBadRequest, w.Code)
	var errResp openAIErrorResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &errResp))
	assert.Equal(t, "invalid_request_error", errResp.Error.Type)
	assert.Contains(t, errResp.Error.Message, "Failed to read request body")
	assert.Empty(t, seen)
}

func TestHandleOpenAIChatCompletions_Success(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		callerKey   string
		body        string
		stubResp    string
		wantReq     llmcall.Request
		wantModel   string
		wantContent string
	}{
		{
			name:     "default model normalizes to empty",
			body:     `{"model":"default","messages":[{"role":"user","content":"hello"}]}`,
			stubResp: `{"response":"world"}`,
			wantReq: llmcall.Request{
				Prompt: "USER:\nhello",
				Model:  "",
			},
			wantModel:   "default",
			wantContent: "world",
		},
		{
			name:      "blank model normalizes to empty and forwards idempotency key",
			callerKey: "hindsight:extract:1",
			body:      `{"messages":[{"role":"system","content":"be brief"},{"role":"","content":"fact"}]}`,
			stubResp:  `{"response":"noted"}`,
			wantReq: llmcall.Request{
				Prompt:    "SYSTEM:\nbe brief\n\nMESSAGE:\nfact",
				Model:     "",
				CallerKey: "hindsight:extract:1",
			},
			wantModel:   "default",
			wantContent: "noted",
		},
		{
			name:     "explicit model and empty tools/tool_choice none allowed",
			body:     `{"model":"custom-model","tools":[],"tool_choice":"none","messages":[{"role":"user","content":[{"type":"text","text":"line 1"},{"type":"text","text":""},{"type":"text","text":"line 2"}]}]}`,
			stubResp: `{"response":"ok"}`,
			wantReq: llmcall.Request{
				Prompt: "USER:\nline 1\nline 2",
				Model:  "custom-model",
			},
			wantModel:   "custom-model",
			wantContent: "ok",
		},
		{
			name:     "json_object adds JSON instruction and strips markdown code fences",
			body:     `{"model":"default","response_format":{"type":"json_object"},"messages":[{"role":"user","content":"json please"}]}`,
			stubResp: "{\"response\":\"```json\\n{\\\"ok\\\":true}\\n```\"}",
			wantReq: llmcall.Request{
				Prompt: "USER:\njson please\n\nRespond with valid JSON only (no markdown code fences).",
			},
			wantModel:   "default",
			wantContent: `{"ok":true}`,
		},
		{
			name:     "json_schema without schema adds JSON instruction and strips bare fences",
			body:     `{"model":"default","response_format":{"type":"JSON_SCHEMA"},"messages":[{"role":"user","content":"schema please"}]}`,
			stubResp: "{\"response\":\"```\\n[1,2]\\n```\"}",
			wantReq: llmcall.Request{
				Prompt: "USER:\nschema please\n\nRespond with valid JSON only (no markdown code fences).",
			},
			wantModel:   "default",
			wantContent: `[1,2]`,
		},
		{
			name:     "json_schema includes schema in prompt and strips markdown fences",
			body:     `{"model":"default","response_format":{"type":"json_schema","json_schema":{"name":"fact","schema":{"type":"object","properties":{"ok":{"type":"boolean"}}}}},"messages":[{"role":"user","content":"extract"}]}`,
			stubResp: "{\"response\":\"```json\\n{\\\"ok\\\":true}\\n```\"}",
			wantReq: llmcall.Request{
				Prompt: "USER:\nextract\n\nRespond with valid JSON only (no markdown code fences) matching this JSON schema:\n{\"name\":\"fact\",\"schema\":{\"type\":\"object\",\"properties\":{\"ok\":{\"type\":\"boolean\"}}}}",
			},
			wantModel:   "default",
			wantContent: `{"ok":true}`,
		},
		{
			name:     "non-json response_format preserves markdown fences",
			body:     `{"model":"default","response_format":{"type":"text"},"messages":[{"role":"user","content":"text please"}]}`,
			stubResp: "{\"response\":\"```json\\n{\\\"ok\\\":true}\\n```\"}",
			wantReq: llmcall.Request{
				Prompt: "USER:\ntext please",
			},
			wantModel:   "default",
			wantContent: "```json\n{\"ok\":true}\n```",
		},
		{
			name:     "empty message skipped during rendering",
			body:     `{"model":"default","messages":[{"role":"system","content":""},{"role":"user","content":"keep"}]}`,
			stubResp: `{"response":"kept"}`,
			wantReq: llmcall.Request{
				Prompt: "USER:\nkeep",
			},
			wantModel:   "default",
			wantContent: "kept",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ts, seen := newLLMIngressStub(t, http.StatusOK, tc.stubResp)
			client := restateclient.NewRestateIngressClient(ts.URL, "aerial", ts.Client())
			w := runHTTP(
				handleOpenAIChatCompletions(client),
				http.MethodPost,
				"/internal/v1/chat/completions",
				strings.NewReader(tc.body),
				"Idempotency-Key", tc.callerKey,
			)
			require.Equal(t, http.StatusOK, w.Code, "body: %s", w.Body.String())

			var resp openAIChatCompletionResponse
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
			assert.True(t, strings.HasPrefix(resp.ID, "chatcmpl-"))
			assert.Equal(t, "chat.completion", resp.Object)
			assert.Positive(t, resp.Created)
			assert.Equal(t, tc.wantModel, resp.Model)
			require.Len(t, resp.Choices, 1)
			assert.Equal(t, 0, resp.Choices[0].Index)
			assert.Equal(t, "assistant", resp.Choices[0].Message.Role)
			assert.Equal(t, tc.wantContent, resp.Choices[0].Message.Content)
			assert.Equal(t, "stop", resp.Choices[0].FinishReason)

			got := <-seen
			assert.Equal(t, "/LLM/Complete", got.path)
			assert.Equal(t, tc.wantReq, got.req)
			wantKey := llmcall.IdempotencyKey(tc.wantReq)
			assert.Equal(t, wantKey != "", got.hasKey)
			assert.Equal(t, wantKey, got.idemKey)
		})
	}
}

func TestHandleOpenAIChatCompletions_IngressErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		stubStatus int
		stubBody   string
		wantCode   int
		wantType   string
		wantMsg    string
	}{
		{
			name: "restate 400 stays 400", stubStatus: http.StatusBadRequest, stubBody: `{"message":"bad input"}`,
			wantCode: http.StatusBadRequest, wantType: "invalid_request_error", wantMsg: "bad input",
		},
		{
			name: "restate 429 stays 429", stubStatus: http.StatusTooManyRequests, stubBody: `{"message":"quota hit"}`,
			wantCode: http.StatusTooManyRequests, wantType: "rate_limit_error", wantMsg: "quota hit",
		},
		{
			name: "restate 500 maps to 502", stubStatus: http.StatusInternalServerError, stubBody: `{"message":"backend down"}`,
			wantCode: http.StatusBadGateway, wantType: "server_error", wantMsg: "backend down",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ts, seen := newLLMIngressStub(t, tc.stubStatus, tc.stubBody)
			client := restateclient.NewRestateIngressClient(ts.URL, "aerial", ts.Client())
			w := runHTTP(
				handleOpenAIChatCompletions(client),
				http.MethodPost,
				"/internal/v1/chat/completions",
				strings.NewReader(`{"messages":[{"role":"user","content":"extract"}]}`),
			)
			require.Equal(t, tc.wantCode, w.Code, "body: %s", w.Body.String())
			var errResp openAIErrorResponse
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &errResp))
			assert.Equal(t, tc.wantType, errResp.Error.Type)
			assert.Contains(t, errResp.Error.Message, tc.wantMsg)
			<-seen
		})
	}
}

func TestStripMarkdownCodeFences(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "plain json", in: `  {"a":1}  `, want: `{"a":1}`},
		{name: "json fence", in: "```json\n{\"a\":1}\n```", want: `{"a":1}`},
		{name: "uppercase JSON fence", in: "```JSON\n{\"a\":1}\n```", want: `{"a":1}`},
		{name: "bare fence", in: "```\n{\"a\":1}\n```", want: `{"a":1}`},
		{name: "single-line fence", in: "```{\"a\":1}```", want: `{"a":1}`},
		{name: "other language fence untouched", in: "```yaml\na: 1\n```", want: "```yaml\na: 1\n```"},
		{name: "unclosed fence untouched", in: "```json\n{\"a\":1}", want: "```json\n{\"a\":1}"},
		{name: "trailing prose untouched", in: "```json\n{\"a\":1}\n```\nextra", want: "```json\n{\"a\":1}\n```\nextra"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, stripMarkdownCodeFences(tc.in))
		})
	}
}

func TestHandleOpenAIModels(t *testing.T) {
	t.Parallel()

	w := runHTTP(handleOpenAIModels(), http.MethodGet, "/internal/v1/models", nil)
	require.Equal(t, http.StatusOK, w.Code)
	var list openAIModelListResponse
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &list))
	assert.Equal(t, "list", list.Object)
	require.Len(t, list.Data, 1)
	assert.Equal(t, "default", list.Data[0].ID)
	assert.Equal(t, "model", list.Data[0].Object)
	assert.Equal(t, "aerial", list.Data[0].OwnedBy)

	wPost := runHTTP(handleOpenAIModels(), http.MethodPost, "/internal/v1/models", nil)
	require.Equal(t, http.StatusMethodNotAllowed, wPost.Code)
	assert.Equal(t, "GET", wPost.Header().Get("Allow"))
	var errResp openAIErrorResponse
	require.NoError(t, json.Unmarshal(wPost.Body.Bytes(), &errResp))
	assert.Equal(t, "invalid_request_error", errResp.Error.Type)
	assert.Equal(t, "Method not allowed", errResp.Error.Message)
}
