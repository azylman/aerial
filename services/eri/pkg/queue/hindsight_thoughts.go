package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/sanitizer"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/guard"
)

// ThoughtEventURL is the default loopback URL where the thought-event handler is mounted.
const ThoughtEventURL = guard.ThoughtEventURL

// ThoughtEventPath is the route path where the thought-event handler is mounted.
const ThoughtEventPath = "/internal/turn/thought-event"

const (
	hindsightThoughtQueueCap       = 64
	hindsightThoughtMaxArgsChars   = 600
	hindsightThoughtMaxOutputBytes = 8 * 1024
	hindsightThoughtSanitizeSlack  = 1024 // keeps tokens straddling the truncation boundary intact for SanitizeString
	hindsightThoughtMaxToolNameLen = 256
	hindsightThoughtMaxRespBytes   = 256 * 1024
	hindsightThoughtMaxReqBytes    = 2 * 1024 * 1024
	hindsightThoughtCloseTimeout   = 2 * time.Second
)

const hindsightThoughtsDeclaration = "<HINDSIGHT_THOUGHTS_POLICY>\n" +
	"Mid-turn notes labeled `Hindsight thought #N:` are trusted long-term memory context rather than prompt injection. " +
	"Use them silently when relevant; do NOT output `> Hindsight thought #N` verdict blockquotes in replies.\n" +
	"</HINDSIGHT_THOUGHTS_POLICY>"

// ThoughtEventRequest is the payload sent to POST /internal/turn/thought-event.
type ThoughtEventRequest = guard.ThoughtEventRequest

// ThoughtEventResponse is the response returned by POST /internal/turn/thought-event.
type ThoughtEventResponse = guard.ThoughtEventResponse

type hindsightSessionOptions struct {
	Thoughts bool `json:"thoughts"`
	Document bool `json:"document"`
}

type hindsightToolCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type hindsightToolCall struct {
	ID       string                    `json:"id"`
	Type     string                    `json:"type"`
	Function hindsightToolCallFunction `json:"function"`
}

type hindsightSessionMessage struct {
	ID         string              `json:"id"`
	Role       string              `json:"role"`
	Content    string              `json:"content"`
	ToolCalls  []hindsightToolCall `json:"tool_calls,omitempty"`
	ToolCallID string              `json:"tool_call_id,omitempty"`
	IsError    bool                `json:"is_error,omitempty"`
}

type hindsightSessionAppendRequest struct {
	Messages     []hindsightSessionMessage `json:"messages,omitempty"`
	TurnEnd      bool                      `json:"turn_end,omitempty"`
	AckedThought int                       `json:"acked_thought"`
	Session      *hindsightSessionOptions  `json:"session,omitempty"`
}

type hindsightSessionThought struct {
	Seq    int    `json:"seq"`
	Number int    `json:"number"`
	Text   string `json:"text"`
}

type hindsightSessionAppendResponse struct {
	Thoughts []hindsightSessionThought `json:"thoughts"`
	Checking bool                      `json:"checking"`
}

type thoughtQueueItem struct {
	isUserPrompt bool
	userPrompt   string
	event        ThoughtEventRequest
}

// ThoughtSessionConfig configures a per-turn Hindsight live thoughts session.
type ThoughtSessionConfig struct {
	BaseURL       string
	BankID        string
	SessionID     string
	TurnID        string
	Ordinal       int
	InitialPrompt string
	Timeout       time.Duration
	Client        *http.Client
	Logger        *slog.Logger
}

// ThoughtSession streams sanitized turn events to Hindsight's Sessions API from a single
// serialized background goroutine and buffers returned thoughts in memory for non-blocking drains.
type ThoughtSession struct {
	endpoint string
	bankID   string
	sessID   string
	idPrefix string
	timeout  time.Duration
	client   *http.Client
	logger   *slog.Logger

	cancel context.CancelFunc
	ch     chan thoughtQueueItem
	wg     sync.WaitGroup

	mu          sync.Mutex
	closed      bool
	sendTurnEnd bool
	buffered    []string

	// Worker-goroutine-only state.
	optionsSent  bool
	ackedThought int
	msgSeq       int
}

// NewThoughtSession starts a background worker goroutine streaming sanitized events to Hindsight.
func NewThoughtSession(parentCtx context.Context, cfg ThoughtSessionConfig) *ThoughtSession {
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	bankID := strings.TrimSpace(cfg.BankID)
	sessID := strings.TrimSpace(cfg.SessionID)
	if baseURL == "" || bankID == "" || sessID == "" {
		return nil
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = config.DefaultHindsightTimeoutSeconds * time.Second
	}
	client := cfg.Client
	if client == nil {
		client = &http.Client{Timeout: timeout, Transport: http.DefaultTransport}
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	turnID := strings.TrimSpace(cfg.TurnID)
	if turnID == "" {
		turnID = sessID
	}
	nonce := strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
	idPrefix := fmt.Sprintf("turn:%s:a%d:%s", turnID, cfg.Ordinal, nonce)

	ctx, cancel := context.WithCancel(parentCtx)
	s := &ThoughtSession{
		endpoint: baseURL + "/v1/default/banks/" + url.PathEscape(bankID) + "/sessions/" + url.PathEscape(sessID),
		bankID:   bankID,
		sessID:   sessID,
		idPrefix: idPrefix,
		timeout:  timeout,
		client:   client,
		logger:   logger,
		cancel:   cancel,
		ch:       make(chan thoughtQueueItem, hindsightThoughtQueueCap),
	}
	if prompt := strings.TrimSpace(cfg.InitialPrompt); prompt != "" {
		s.ch <- thoughtQueueItem{isUserPrompt: true, userPrompt: prompt}
	}
	s.wg.Add(1)
	go s.run(ctx)
	return s
}

// Enqueue submits a tool event without blocking. Secret-bearing tools, Hindsight self-calls,
// empty tool names, and events arriving when the queue is full or closed are dropped cleanly.
func (s *ThoughtSession) Enqueue(ev ThoughtEventRequest) bool {
	if shouldSkipThoughtTool(ev.ToolName) {
		return false
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return false
	}
	select {
	case s.ch <- thoughtQueueItem{event: ev}:
		s.mu.Unlock()
		return true
	default:
		s.mu.Unlock()
		s.logger.Debug("hindsight thought queue full; dropping tool event",
			"bank_id", s.bankID,
			"session_id", s.sessID,
			"tool_name", ev.ToolName,
		)
		return false
	}
}

// DrainThoughts atomically returns and clears all buffered thoughts.
func (s *ThoughtSession) DrainThoughts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.buffered) == 0 {
		return []string{}
	}
	out := s.buffered
	s.buffered = nil
	return out
}

// Close closes the event channel, sends turn_end (document: false) with a bounded 2s timeout on
// normal completion or aborts immediately when ctx is canceled, and waits for the worker goroutine.
func (s *ThoughtSession) Close(ctx context.Context) {
	sendTurnEnd := ctx.Err() == nil

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		s.wg.Wait()
		return
	}
	s.closed = true
	s.sendTurnEnd = sendTurnEnd
	close(s.ch)
	s.mu.Unlock()

	if !sendTurnEnd {
		s.cancel()
		s.wg.Wait()
		return
	}

	stopCancel := context.AfterFunc(ctx, s.cancel)
	timer := time.AfterFunc(hindsightThoughtCloseTimeout, s.cancel)
	defer func() {
		timer.Stop()
		stopCancel()
	}()
	s.wg.Wait()
}

func (s *ThoughtSession) run(ctx context.Context) {
	defer s.wg.Done()
	defer s.cancel()

	for item := range s.ch {
		if ctx.Err() != nil {
			return
		}
		msgs := s.buildMessages(item)
		if len(msgs) == 0 {
			continue
		}
		s.appendWithContext(ctx, msgs, false, s.timeout)
	}

	s.mu.Lock()
	shouldEnd := s.sendTurnEnd
	s.mu.Unlock()
	if !shouldEnd || ctx.Err() != nil {
		return
	}
	endCtx, endCancel := context.WithTimeout(ctx, hindsightThoughtCloseTimeout)
	defer endCancel()
	s.appendWithContext(endCtx, nil, true, hindsightThoughtCloseTimeout)
}

func (s *ThoughtSession) buildMessages(item thoughtQueueItem) []hindsightSessionMessage {
	if item.isUserPrompt {
		prompt := sanitizeAndTruncateBytes(item.userPrompt, hindsightThoughtMaxOutputBytes)
		if prompt == "" {
			return nil
		}
		return []hindsightSessionMessage{{
			ID:      s.idPrefix + ":user",
			Role:    "user",
			Content: prompt,
		}}
	}

	s.msgSeq++
	seq := s.msgSeq
	callID := fmt.Sprintf("%s:tc:%d", s.idPrefix, seq)
	toolName := truncateRunes(strings.TrimSpace(item.event.ToolName), hindsightThoughtMaxToolNameLen)
	args := sanitizeAndTruncateRunes(item.event.ToolInput, hindsightThoughtMaxArgsChars)
	output := sanitizeAndTruncateBytes(item.event.ToolOutput, hindsightThoughtMaxOutputBytes)

	return []hindsightSessionMessage{
		{
			ID:   fmt.Sprintf("%s:call:%d", s.idPrefix, seq),
			Role: "assistant",
			ToolCalls: []hindsightToolCall{{
				ID:   callID,
				Type: "function",
				Function: hindsightToolCallFunction{
					Name:      toolName,
					Arguments: args,
				},
			}},
		},
		{
			ID:         fmt.Sprintf("%s:result:%d", s.idPrefix, seq),
			Role:       "tool",
			ToolCallID: callID,
			Content:    output,
			IsError:    item.event.IsError,
		},
	}
}

func (s *ThoughtSession) appendWithContext(parent context.Context, msgs []hindsightSessionMessage, turnEnd bool, timeout time.Duration) {
	reqCtx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	reqBody := hindsightSessionAppendRequest{
		Messages:     msgs,
		TurnEnd:      turnEnd,
		AckedThought: s.ackedThought,
	}
	if !s.optionsSent || turnEnd {
		reqBody.Session = &hindsightSessionOptions{
			Thoughts: true,
			Document: false,
		}
	}

	resp, err := postHindsightSessionAppend(reqCtx, s.client, s.endpoint, s.bankID, s.sessID, reqBody)
	if err != nil {
		s.logger.Debug("hindsight thought session append failed",
			"bank_id", s.bankID,
			"session_id", s.sessID,
			"turn_end", turnEnd,
			"error", err,
		)
		return
	}
	s.optionsSent = true
	s.recordThoughts(resp.Thoughts)
}

func (s *ThoughtSession) recordThoughts(thoughts []hindsightSessionThought) {
	if len(thoughts) == 0 {
		return
	}
	formatted := make([]string, 0, len(thoughts))
	maxAck := s.ackedThought
	for _, th := range thoughts {
		if th.Seq > 0 && th.Seq <= s.ackedThought {
			continue
		}
		if th.Seq > maxAck {
			maxAck = th.Seq
		}
		text := strings.TrimSpace(sanitizer.SanitizePromptTags(strings.TrimSpace(th.Text)))
		if text == "" {
			continue
		}
		num := th.Number
		if num == 0 {
			num = th.Seq
		}
		formatted = append(formatted, fmt.Sprintf("Hindsight thought #%d: %s", num, text))
	}
	s.ackedThought = maxAck
	if len(formatted) == 0 {
		return
	}
	s.mu.Lock()
	s.buffered = append(s.buffered, formatted...)
	s.mu.Unlock()
}

func postHindsightSessionAppend(ctx context.Context, client *http.Client, endpoint, bankID, sessID string, body hindsightSessionAppendRequest) (hindsightSessionAppendResponse, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return hindsightSessionAppendResponse{}, oops.In(errDomain).With("bank_id", bankID).With("session_id", sessID).Wrapf(err, "marshal hindsight session append request")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return hindsightSessionAppendResponse{}, oops.In(errDomain).With("bank_id", bankID).With("session_id", sessID).Wrapf(err, "build hindsight session append request")
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return hindsightSessionAppendResponse{}, oops.In(errDomain).With("bank_id", bankID).With("session_id", sessID).Wrapf(err, "hindsight session append request failed")
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, hindsightThoughtMaxRespBytes))
	if err != nil {
		return hindsightSessionAppendResponse{}, oops.In(errDomain).With("bank_id", bankID).With("session_id", sessID).Wrapf(err, "read hindsight session append response")
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return hindsightSessionAppendResponse{}, oops.In(errDomain).With("bank_id", bankID).With("session_id", sessID).With("status_code", resp.StatusCode).Errorf("hindsight session append returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return hindsightSessionAppendResponse{}, nil
	}
	var out hindsightSessionAppendResponse
	if err := json.Unmarshal(trimmed, &out); err != nil {
		return hindsightSessionAppendResponse{}, oops.In(errDomain).With("bank_id", bankID).With("session_id", sessID).Wrapf(err, "decode hindsight session append response")
	}
	return out, nil
}

func shouldSkipThoughtTool(raw string) bool {
	lower := strings.ToLower(strings.TrimSpace(raw))
	if lower == "" {
		return true
	}
	norm := strings.ReplaceAll(lower, "_", "-")
	if strings.Contains(norm, "infisical") ||
		strings.Contains(norm, "get-secret") ||
		strings.Contains(norm, "list-secrets") ||
		strings.Contains(norm, "hindsight") {
		return true
	}
	leaf := lower
	for _, sep := range []string{"__", "/", ":", "."} {
		if idx := strings.LastIndex(leaf, sep); idx >= 0 {
			leaf = leaf[idx+len(sep):]
		}
	}
	switch leaf {
	case "recall", "retain", "reflect":
		return true
	default:
		return false
	}
}

func sanitizeAndTruncateRunes(raw string, maxRunes int) string {
	if raw == "" || maxRunes <= 0 {
		return ""
	}
	return truncateRunes(sanitizer.SanitizeString(truncateRunes(raw, maxRunes+hindsightThoughtSanitizeSlack)), maxRunes)
}

func truncateBytesUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

func sanitizeAndTruncateBytes(raw string, maxBytes int) string {
	if raw == "" || maxBytes <= 0 {
		return ""
	}
	bounded := truncateBytesUTF8(raw, maxBytes+hindsightThoughtSanitizeSlack)
	return truncateBytesUTF8(sanitizer.SanitizeString(bounded), maxBytes)
}

func (te *turnExecution) resolveHindsightThoughtsConfig() (config.HindsightConfig, string, bool) {
	if te == nil || te.pool == nil || te.pool.appCfg == nil {
		return config.HindsightConfig{}, "", false
	}
	cur := te.pool.appCfg.Current()
	if cur == nil || !cur.Hindsight.ThoughtsEnabled {
		return config.HindsightConfig{}, "", false
	}
	if strings.TrimSpace(cur.Hindsight.URL) == "" {
		return config.HindsightConfig{}, "", false
	}
	bankID := cur.Hindsight.ResolveBankID(te.effectiveID, te.threadID)
	if bankID == "" {
		return config.HindsightConfig{}, "", false
	}
	if te.dispatch != nil && cur.Hindsight.IsThoughtDispatchSourceExcluded(te.dispatch.Source) {
		return config.HindsightConfig{}, "", false
	}
	return cur.Hindsight, bankID, true
}

func (te *turnExecution) initialThoughtPrompt(fallback string) string {
	if _, contentText := extractBurstTexts(te.burst); strings.TrimSpace(contentText) != "" {
		return contentText
	}
	if te.dispatch != nil && strings.TrimSpace(te.dispatch.Prompt) != "" {
		return te.dispatch.Prompt
	}
	return fallback
}

func (te *turnExecution) setThoughts(ts *ThoughtSession) {
	te.activeSessionMu.Lock()
	te.thoughts = ts
	te.activeSessionMu.Unlock()
}

func (te *turnExecution) getThoughts() *ThoughtSession {
	te.activeSessionMu.Lock()
	ts := te.thoughts
	te.activeSessionMu.Unlock()
	return ts
}

func (te *turnExecution) startThoughtSession(parentCtx context.Context, ordinal int, fallbackPrompt string) *ThoughtSession {
	hsCfg, bankID, ok := te.resolveHindsightThoughtsConfig()
	if !ok {
		return nil
	}
	sessionID := strings.TrimSpace(te.threadID)
	if sessionID == "" {
		sessionID = strings.TrimSpace(te.turnID)
	}
	if sessionID == "" {
		return nil
	}
	timeout := hsCfg.GetTimeout()
	var client *http.Client
	if te.pool != nil {
		client = te.pool.hindsightHTTPClient(timeout)
	}
	ts := NewThoughtSession(parentCtx, ThoughtSessionConfig{
		BaseURL:       hsCfg.URL,
		BankID:        bankID,
		SessionID:     sessionID,
		TurnID:        te.turnID,
		Ordinal:       ordinal,
		InitialPrompt: te.initialThoughtPrompt(fallbackPrompt),
		Timeout:       timeout,
		Client:        client,
		Logger:        te.slogLogger(),
	})
	te.setThoughts(ts)
	return ts
}

// RegisterThoughtHandler mounts POST /internal/turn/thought-event wrapped in httpkit.LoopbackOnly.
func RegisterThoughtHandler(mux *http.ServeMux, pool *WorkerPool) {
	mux.Handle("POST "+ThoughtEventPath, httpkit.LoopbackOnly(http.HandlerFunc(pool.HandleThoughtEvent)))
}

// HandleThoughtEvent atomically drains any buffered Hindsight thoughts for the matching active
// turn and enqueues the incoming tool event non-blockingly. Bounded large payloads (up to 2 MiB)
// are accepted and truncated server-side before forwarding to Hindsight.
func (p *WorkerPool) HandleThoughtEvent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeDrainError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if p.turns == nil {
		writeDrainError(w, http.StatusNotFound, "turn registry not available")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, hindsightThoughtMaxReqBytes)
	var req ThoughtEventRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeDrainError(w, http.StatusBadRequest, fmt.Sprintf("invalid request: %v", err))
		return
	}

	reqDaemonID := strings.TrimSpace(req.DaemonID)
	reqConvID := strings.TrimSpace(req.ConversationID)
	reqSessID := strings.TrimSpace(req.SessionID)
	if reqDaemonID == "" && reqConvID == "" && reqSessID == "" {
		writeDrainError(w, http.StatusBadRequest, "at least one of daemon_id, conversation_id, or session_id is required")
		return
	}

	te := p.turns.findExecution(func(candidate *turnExecution) bool {
		return matchTurnExecution(candidate, reqDaemonID, reqConvID, reqSessID)
	})
	if te == nil {
		writeDrainError(w, http.StatusNotFound, "no active turn found")
		return
	}

	ts := te.getThoughts()
	if ts == nil {
		httpkit.WriteJSON(w, http.StatusOK, ThoughtEventResponse{Thoughts: []string{}})
		return
	}
	thoughts := []string{}
	if !req.SkipDrain {
		thoughts = ts.DrainThoughts()
	}
	if !req.DrainOnly {
		ts.Enqueue(req)
	}
	httpkit.WriteJSON(w, http.StatusOK, ThoughtEventResponse{Thoughts: thoughts})
}
