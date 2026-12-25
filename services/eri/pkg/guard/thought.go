package guard

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// ThoughtEventURL is the loopback URL on eri (:4028) that receives post-tool events for Hindsight Thoughts.
	ThoughtEventURL        = "http://127.0.0.1:4028/internal/turn/thought-event"
	defaultThoughtTimeout  = 300 * time.Millisecond
	maxThoughtToolInputLen = 600
	maxThoughtToolOutBytes = 8 * 1024
	maxThoughtRespBytes    = 256 * 1024
)

// ThoughtEventRequest is the JSON payload sent to eri's loopback thought-event endpoint.
type ThoughtEventRequest struct {
	DaemonID       string `json:"daemon_id"`
	ConversationID string `json:"conversation_id"`
	SessionID      string `json:"session_id"`
	ToolName       string `json:"tool_name"`
	ToolInput      string `json:"tool_input"`
	ToolOutput     string `json:"tool_output"`
	IsError        bool   `json:"is_error"`
}

// ThoughtEventResponse is the JSON response returned by eri's loopback thought-event endpoint.
type ThoughtEventResponse struct {
	Thoughts []string `json:"thoughts"`
}

// ThoughtReporter forwards completed tool calls for mid-turn Hindsight Thoughts and returns any ready notes.
type ThoughtReporter interface {
	ReportToolEvent(ctx context.Context, payload Payload) []string
}

// HTTPThoughtReporter reports post-tool events to eri's loopback HTTP endpoint.
type HTTPThoughtReporter struct {
	Endpoint string
	DaemonID string
	Client   *http.Client
}

// NewThoughtEventRequest extracts a bounded ThoughtEventRequest from payload.
func NewThoughtEventRequest(payload Payload, daemonID string) ThoughtEventRequest {
	payload.Normalize()
	return ThoughtEventRequest{
		DaemonID:       strings.TrimSpace(daemonID),
		ConversationID: strings.TrimSpace(payload.ConversationID),
		SessionID:      strings.TrimSpace(payload.SessionID),
		ToolName:       strings.TrimSpace(payload.ToolCall.Name),
		ToolInput:      extractBoundedToolInput(payload),
		ToolOutput:     extractBoundedToolOutput(payload),
		IsError:        strings.TrimSpace(payload.Error) != "",
	}
}

// ReportToolEvent posts the tool event to the thought-event endpoint and returns any non-empty thoughts.
// It fails open silently (returns nil) on invalid URLs, transport errors, timeouts, non-200 responses, or malformed JSON.
func (r *HTTPThoughtReporter) ReportToolEvent(ctx context.Context, payload Payload) []string {
	if r == nil || strings.TrimSpace(r.Endpoint) == "" {
		return nil
	}
	body, err := json.Marshal(NewThoughtEventRequest(payload, r.DaemonID))
	if err != nil {
		return nil
	}

	reqCtx, cancel := context.WithTimeout(ctx, defaultThoughtTimeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, r.Endpoint, bytes.NewReader(body))
	if err != nil {
		return nil
	}
	httpReq.Header.Set("Content-Type", "application/json")

	client := r.Client
	if client == nil {
		client = &http.Client{
			Transport: http.DefaultTransport,
			Timeout:   defaultThoughtTimeout,
		}
	}

	resp, err := client.Do(httpReq)
	if err != nil {
		return nil
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return nil
	}

	var parsed ThoughtEventResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxThoughtRespBytes)).Decode(&parsed); err != nil {
		return nil
	}
	return filterNonEmptyThoughts(parsed.Thoughts)
}

func filterNonEmptyThoughts(raw []string) []string {
	var out []string
	for _, t := range raw {
		if trimmed := strings.TrimSpace(t); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func extractBoundedToolInput(payload Payload) string {
	raw := bytes.TrimSpace(payload.ToolCall.Args)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	return truncateMaxRunes(decodeRawText(raw), maxThoughtToolInputLen)
}

func extractBoundedToolOutput(payload Payload) string {
	candidates := []json.RawMessage{
		payload.ToolResponseSnake,
		payload.ToolResponseCamel,
		payload.ToolResultSnake,
		payload.ToolResultCamel,
		payload.Result,
		payload.Output,
	}
	for _, cand := range candidates {
		trimmed := bytes.TrimSpace(cand)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			continue
		}
		if text := decodeRawText(trimmed); strings.TrimSpace(text) != "" {
			return truncateMaxBytesUTF8(text, maxThoughtToolOutBytes)
		}
	}
	if errText := strings.TrimSpace(payload.Error); errText != "" {
		return truncateMaxBytesUTF8(errText, maxThoughtToolOutBytes)
	}
	return ""
}

func decodeRawText(raw []byte) string {
	if len(raw) > 0 && raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err == nil {
			return s
		}
	}
	return string(raw)
}

func truncateMaxRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}

func truncateMaxBytesUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
