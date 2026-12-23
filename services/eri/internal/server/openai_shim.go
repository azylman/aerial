package server

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/restatedev/sdk-go/ingress"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/services/eri/internal/restateclient"
	"github.com/azylman/aerial/services/eri/pkg/llmcall"
)

const (
	openAIMaxRequestBytes   = 1 << 20
	openAIDefaultModelID    = "default"
	openAIErrInvalidRequest = "invalid_request_error"
	openAIErrRateLimit      = "rate_limit_error"
	openAIErrServer         = "server_error"
	openAIJSONNull          = "null"
)

type openAIErrorBody struct {
	Message string `json:"message"`
	Type    string `json:"type"`
}

type openAIErrorResponse struct {
	Error openAIErrorBody `json:"error"`
}

type openAIContentPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type openAIMessageContent string

func (c *openAIMessageContent) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == openAIJSONNull {
		*c = ""
		return nil
	}
	if strings.HasPrefix(trimmed, `"`) {
		var s string
		err := json.Unmarshal(data, &s)
		*c = openAIMessageContent(s)
		return oops.In(errDomain).Wrapf(err, "invalid message content string")
	}
	if strings.HasPrefix(trimmed, "[") {
		var parts []openAIContentPart
		if err := json.Unmarshal(data, &parts); err != nil {
			return oops.In(errDomain).Wrapf(err, "invalid message content parts")
		}
		var texts []string
		for _, p := range parts {
			if p.Type != "text" {
				return oops.In(errDomain).Errorf("unsupported message content part type %q", p.Type)
			}
			if p.Text != "" {
				texts = append(texts, p.Text)
			}
		}
		*c = openAIMessageContent(strings.Join(texts, "\n"))
		return nil
	}
	return oops.In(errDomain).New("message content must be a string or array of text parts")
}

type openAIChatMessage struct {
	Role    string               `json:"role"`
	Content openAIMessageContent `json:"content"`
}

type openAIResponseFormat struct {
	Type       string          `json:"type"`
	JSONSchema json.RawMessage `json:"json_schema,omitempty"`
}

type openAIChatCompletionRequest struct {
	Model          string                `json:"model"`
	Messages       []openAIChatMessage   `json:"messages"`
	ResponseFormat *openAIResponseFormat `json:"response_format,omitempty"`
	Stream         bool                  `json:"stream,omitempty"`
	Tools          json.RawMessage       `json:"tools,omitempty"`
	ToolChoice     json.RawMessage       `json:"tool_choice,omitempty"`
}

type openAIChatCompletionChoice struct {
	Index        int               `json:"index"`
	Message      openAIChatRespMsg `json:"message"`
	FinishReason string            `json:"finish_reason"`
}

type openAIChatRespMsg struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type openAIChatCompletionUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type openAIChatCompletionResponse struct {
	ID      string                       `json:"id"`
	Object  string                       `json:"object"`
	Created int64                        `json:"created"`
	Model   string                       `json:"model"`
	Choices []openAIChatCompletionChoice `json:"choices"`
	Usage   openAIChatCompletionUsage    `json:"usage"`
}

type openAIModelObject struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	OwnedBy string `json:"owned_by"`
}

type openAIModelListResponse struct {
	Object string              `json:"object"`
	Data   []openAIModelObject `json:"data"`
}

func writeOpenAIError(w http.ResponseWriter, status int, errType, msg string) {
	httpkit.WriteJSON(w, status, openAIErrorResponse{
		Error: openAIErrorBody{
			Message: msg,
			Type:    errType,
		},
	})
}

func openAIErrorTypeForStatus(status int) string {
	switch status {
	case http.StatusTooManyRequests:
		return openAIErrRateLimit
	case http.StatusBadRequest, http.StatusMethodNotAllowed:
		return openAIErrInvalidRequest
	default:
		return openAIErrServer
	}
}

func llmIngressStatus(err error) int {
	if ie, ok := errors.AsType[ingress.Error](err); ok {
		switch int(ie.Code()) {
		case http.StatusBadRequest:
			return http.StatusBadRequest
		case http.StatusTooManyRequests:
			return http.StatusTooManyRequests
		}
	}
	return http.StatusBadGateway
}

func hasNonEmptyTools(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	return trimmed != "" && trimmed != openAIJSONNull && trimmed != "[]"
}

func hasActiveToolChoice(raw json.RawMessage) bool {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == openAIJSONNull || trimmed == `""` {
		return false
	}
	var s string
	if json.Unmarshal(raw, &s) == nil && strings.EqualFold(strings.TrimSpace(s), "none") {
		return false
	}
	return true
}

func requestsJSONFormat(rf *openAIResponseFormat) bool {
	if rf == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(rf.Type)) {
	case "json_object", "json_schema":
		return true
	default:
		return false
	}
}

func renderOpenAIMessages(messages []openAIChatMessage) string {
	blocks := make([]string, 0, len(messages))
	for _, msg := range messages {
		content := strings.TrimSpace(string(msg.Content))
		if content == "" {
			continue
		}
		role := strings.ToUpper(strings.TrimSpace(msg.Role))
		if role == "" {
			role = "MESSAGE"
		}
		blocks = append(blocks, role+":\n"+content)
	}
	return strings.Join(blocks, "\n\n")
}

func renderOpenAIPrompt(messages []openAIChatMessage, rf *openAIResponseFormat) string {
	prompt := renderOpenAIMessages(messages)
	if prompt == "" || !requestsJSONFormat(rf) {
		return prompt
	}
	if strings.EqualFold(strings.TrimSpace(rf.Type), "json_schema") {
		if schema := strings.TrimSpace(string(rf.JSONSchema)); schema != "" && schema != openAIJSONNull {
			return prompt + "\n\nRespond with valid JSON only (no markdown code fences) matching this JSON schema:\n" + schema
		}
	}
	return prompt + "\n\nRespond with valid JSON only (no markdown code fences)."
}

func stripMarkdownCodeFences(s string) string {
	trimmed := strings.TrimSpace(s)
	if !strings.HasPrefix(trimmed, "```") {
		return trimmed
	}
	rest := trimmed[3:]
	if idx := strings.IndexByte(rest, '\n'); idx >= 0 {
		lang := strings.TrimSpace(rest[:idx])
		if lang != "" && !strings.EqualFold(lang, "json") {
			return trimmed
		}
		rest = rest[idx+1:]
	}
	if end := strings.LastIndex(rest, "```"); end >= 0 && strings.TrimSpace(rest[end+3:]) == "" {
		return strings.TrimSpace(rest[:end])
	}
	return trimmed
}

func readOpenAIChatRequest(w http.ResponseWriter, r *http.Request) (openAIChatCompletionRequest, bool) {
	var req openAIChatCompletionRequest
	r.Body = http.MaxBytesReader(w, r.Body, openAIMaxRequestBytes)
	body, err := io.ReadAll(r.Body)
	if closeErr := r.Body.Close(); closeErr != nil {
		log.Printf("[HTTP] Warning closing OpenAI shim request body: %v", closeErr)
	}
	if err != nil {
		writeOpenAIError(w, http.StatusBadRequest, openAIErrInvalidRequest, "Failed to read request body")
		return req, false
	}
	if err := json.Unmarshal(body, &req); err != nil {
		writeOpenAIError(w, http.StatusBadRequest, openAIErrInvalidRequest, "Invalid JSON payload: "+err.Error())
		return req, false
	}
	return req, true
}

func validateOpenAIChatRequest(req openAIChatCompletionRequest) string {
	if len(req.Messages) == 0 {
		return "messages cannot be empty"
	}
	if req.Stream {
		return "stream: true is not supported"
	}
	if hasNonEmptyTools(req.Tools) {
		return "tools are not supported"
	}
	if hasActiveToolChoice(req.ToolChoice) {
		return "tool_choice is not supported"
	}
	return ""
}

func normalizeOpenAIModel(raw string) (reqModel, respModel string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.EqualFold(trimmed, openAIDefaultModelID) {
		return "", openAIDefaultModelID
	}
	return trimmed, trimmed
}

// handleOpenAIChatCompletions serves POST /internal/v1/chat/completions by
// translating OpenAI-compatible chat completion requests onto eri's durable
// Restate LLM service.
func handleOpenAIChatCompletions(client *restateclient.RestateIngressClient) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.Header().Set("Allow", "POST")
			writeOpenAIError(w, http.StatusMethodNotAllowed, openAIErrInvalidRequest, "Method not allowed")
			return
		}
		if client == nil {
			writeOpenAIError(w, http.StatusServiceUnavailable, openAIErrServer, "LLM runner not available")
			return
		}
		body, ok := readOpenAIChatRequest(w, r)
		if !ok {
			return
		}
		if msg := validateOpenAIChatRequest(body); msg != "" {
			writeOpenAIError(w, http.StatusBadRequest, openAIErrInvalidRequest, msg)
			return
		}
		reqModel, respModel := normalizeOpenAIModel(body.Model)
		llmReq := llmcall.Request{
			Prompt:    renderOpenAIPrompt(body.Messages, body.ResponseFormat),
			Model:     reqModel,
			CallerKey: strings.TrimSpace(r.Header.Get("Idempotency-Key")),
		}
		if err := llmcall.Validate(llmReq); err != nil {
			writeOpenAIError(w, http.StatusBadRequest, openAIErrInvalidRequest, "Invalid payload: "+err.Error())
			return
		}
		out, err := client.CompleteLLM(r.Context(), llmReq)
		if err != nil {
			status := llmIngressStatus(err)
			writeOpenAIError(w, status, openAIErrorTypeForStatus(status), err.Error())
			return
		}
		if requestsJSONFormat(body.ResponseFormat) {
			out = stripMarkdownCodeFences(out)
		}
		httpkit.WriteJSON(w, http.StatusOK, openAIChatCompletionResponse{
			ID:      "chatcmpl-" + uuid.NewString(),
			Object:  "chat.completion",
			Created: time.Now().UTC().Unix(),
			Model:   respModel,
			Choices: []openAIChatCompletionChoice{
				{
					Index:        0,
					Message:      openAIChatRespMsg{Role: "assistant", Content: out},
					FinishReason: "stop",
				},
			},
			Usage: openAIChatCompletionUsage{},
		})
	}
}

// handleOpenAIModels serves GET /internal/v1/models with eri's default alias.
func handleOpenAIModels() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeOpenAIError(w, http.StatusMethodNotAllowed, openAIErrInvalidRequest, "Method not allowed")
			return
		}
		httpkit.WriteJSON(w, http.StatusOK, openAIModelListResponse{
			Object: "list",
			Data: []openAIModelObject{
				{
					ID:      openAIDefaultModelID,
					Object:  "model",
					Created: 0,
					OwnedBy: "aerial",
				},
			},
		})
	}
}
