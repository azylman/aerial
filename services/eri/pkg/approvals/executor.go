package approvals

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	restate "github.com/restatedev/sdk-go"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/k8sauth"
	mcpclient "github.com/azylman/aerial/pkg/mcpkit/client"
	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/delivery"
	"github.com/azylman/aerial/services/eri/pkg/env"
	"github.com/azylman/aerial/services/eri/pkg/llmcall"
)

const (
	defaultHTTPTimeout      = 2 * time.Minute
	defaultTokenCacheTTL    = 60 * time.Second
	defaultRetryAfter       = time.Second
	minRetryAfter           = 100 * time.Millisecond
	maxRetryAfter           = 5 * time.Minute
	maxErrorBodyBytes       = 2048
	maxOutputChunks         = 5
	maxSummarizeOutputRunes = 32 * 1024
	outputTruncatedSuffix   = "\n… (output truncated)"
)

// RateLimitError is returned by the approval HTTP RoundTripper when an upstream
// MCP server or Discord API responds with HTTP 429 Too Many Requests.
type RateLimitError struct {
	RetryAfter time.Duration
}

func (e *RateLimitError) Error() string {
	return fmt.Sprintf("rate limited (retry after %s)", e.RetryAfter)
}

// UpstreamStatusError represents a non-retryable HTTP 4xx response from an upstream server.
type UpstreamStatusError struct {
	StatusCode int
	Body       string
}

func (e *UpstreamStatusError) Error() string {
	if e.Body != "" {
		return fmt.Sprintf("upstream returned HTTP %d: %s", e.StatusCode, e.Body)
	}
	return fmt.Sprintf("upstream returned HTTP %d", e.StatusCode)
}

// CardPoster posts and edits Discord approval cards.
type CardPoster interface {
	PostCard(ctx context.Context, a Approval) (string, error)
	EditCard(ctx context.Context, a Approval) error
}

// ExecutorConfig configures an ApprovalExecutor stateless Restate Service.
type ExecutorConfig struct {
	AgentName        string
	AppConfig        *config.Config
	ServerResolver   func() map[string]env.ResolvedMCPServer
	DiscordSession   func() *discordgo.Session
	CardPoster       CardPoster
	EmojiCache       *progresscard.EmojiCache
	OutputPoster     func(ctx context.Context, channelID, content, nonce, replyToMessageID string) error
	HTTPClient       *http.Client
	TokenPath        string
	AllowedAuthHosts []string
	Clock            func() time.Time
}

// ApprovalExecutor is the stateless Restate Service that performs all outbound MCP and Discord I/O
// offloaded from ApprovalObject.
type ApprovalExecutor struct {
	agentName        string
	serviceName      string
	objectName       string
	appConfig        *config.Config
	serverResolver   func() map[string]env.ResolvedMCPServer
	discordSession   func() *discordgo.Session
	cardPoster       CardPoster
	emojiCache       *progresscard.EmojiCache
	outputPoster     func(ctx context.Context, channelID, content, nonce, replyToMessageID string) error
	baseHTTPClient   *http.Client
	tokenPath        string
	allowedAuthHosts []string
	now              func() time.Time

	tokenMu     sync.Mutex
	cachedToken string
	tokenReadAt time.Time
}

// NewApprovalExecutor constructs an ApprovalExecutor stateless Restate Service.
func NewApprovalExecutor(cfg ExecutorConfig) *ApprovalExecutor {
	norm := NormalizeAgent(cfg.AgentName)
	tokenPath := strings.TrimSpace(cfg.TokenPath)
	if tokenPath == "" {
		tokenPath = k8sauth.DefaultTokenPath
	}
	nowFn := cfg.Clock
	if nowFn == nil {
		nowFn = time.Now
	}
	baseHTTP := cfg.HTTPClient
	if baseHTTP == nil {
		baseHTTP = &http.Client{Timeout: defaultHTTPTimeout}
	}
	emojiCache := cfg.EmojiCache
	if emojiCache == nil {
		emojiCache = progresscard.NewEmojiCache()
	}
	return &ApprovalExecutor{
		agentName:        norm,
		serviceName:      ApprovalExecutorName(norm),
		objectName:       ApprovalObjectName(norm),
		appConfig:        cfg.AppConfig,
		serverResolver:   cfg.ServerResolver,
		discordSession:   cfg.DiscordSession,
		cardPoster:       cfg.CardPoster,
		emojiCache:       emojiCache,
		outputPoster:     cfg.OutputPoster,
		baseHTTPClient:   baseHTTP,
		tokenPath:        tokenPath,
		allowedAuthHosts: cfg.AllowedAuthHosts,
		now:              nowFn,
	}
}

// ServiceName returns the Restate service name for reflection.
func (e *ApprovalExecutor) ServiceName() string {
	return e.serviceName
}

func (e *ApprovalExecutor) resolveServers() map[string]env.ResolvedMCPServer {
	if e.serverResolver != nil {
		return e.serverResolver()
	}
	return env.ResolveDiscordMCPServers(e.appConfig)
}

func (e *ApprovalExecutor) bearerToken() string {
	e.tokenMu.Lock()
	defer e.tokenMu.Unlock()
	now := e.now()
	if !e.tokenReadAt.IsZero() && now.Sub(e.tokenReadAt) < defaultTokenCacheTTL {
		return e.cachedToken
	}
	e.tokenReadAt = now
	data, err := os.ReadFile(e.tokenPath)
	if err != nil {
		e.cachedToken = ""
		return ""
	}
	e.cachedToken = strings.TrimSpace(string(data))
	return e.cachedToken
}

func (e *ApprovalExecutor) shouldInjectBearer(u *url.URL) bool {
	if u == nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return false
	}
	if len(e.allowedAuthHosts) > 0 {
		for _, pat := range e.allowedAuthHosts {
			if matchHostPattern(host, pat) {
				return true
			}
		}
		return false
	}
	return isClusterInternalHost(host)
}

func isClusterInternalHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "localhost" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	for _, suffix := range []string{".aerial", ".lan", ".cluster.local", ".svc"} {
		if strings.HasSuffix(h, suffix) {
			return true
		}
	}
	return false
}

func matchHostPattern(host, pattern string) bool {
	pat := strings.ToLower(strings.TrimSpace(pattern))
	if pat == "" {
		return false
	}
	if strings.HasPrefix(pat, "*.") {
		domain := pat[2:]
		return host == domain || strings.HasSuffix(host, pat[1:])
	}
	return host == pat
}

type approvalRoundTripper struct {
	base             http.RoundTripper
	shouldInjectAuth func(*url.URL) bool
	bearerToken      func() string
	now              func() time.Time
	onToolCallSent   func()
	onToolCallStatus func(int)
}

func isToolsCallRequest(req *http.Request) bool {
	if req.Method != http.MethodPost || req.Body == nil || req.Body == http.NoBody {
		return false
	}
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return false
	}
	req.Body = io.NopCloser(bytes.NewReader(body))
	var rpc struct {
		Method string `json:"method"`
	}
	return json.Unmarshal(body, &rpc) == nil && rpc.Method == "tools/call"
}

func (rt *approvalRoundTripper) prepareRequest(req *http.Request) (*http.Request, bool) {
	outReq := req
	if rt.shouldInjectAuth != nil && rt.shouldInjectAuth(req.URL) {
		clone := req.Clone(req.Context())
		clone.Header.Set(env.HeaderAerialApproved, "true")
		if rt.bearerToken != nil && clone.Header.Get("Authorization") == "" {
			if tok := rt.bearerToken(); tok != "" {
				clone.Header.Set("Authorization", "Bearer "+tok)
			}
		}
		outReq = clone
	}
	isToolsCall := (rt.onToolCallSent != nil || rt.onToolCallStatus != nil) && isToolsCallRequest(outReq)
	if isToolsCall && rt.onToolCallSent != nil {
		trace := &httptrace.ClientTrace{
			WroteRequest: func(info httptrace.WroteRequestInfo) {
				if info.Err == nil {
					rt.onToolCallSent()
				}
			},
		}
		outReq = outReq.WithContext(httptrace.WithClientTrace(outReq.Context(), trace))
	}
	return outReq, isToolsCall
}

func (rt *approvalRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	outReq, isToolsCall := rt.prepareRequest(req)
	base := rt.base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(outReq)
	if err != nil {
		return nil, err
	}
	if isToolsCall && rt.onToolCallStatus != nil {
		rt.onToolCallStatus(resp.StatusCode)
	}
	if resp.StatusCode == http.StatusTooManyRequests {
		retryAfter := parseRetryAfter(resp.Header.Get("Retry-After"), rt.now())
		if _, copyErr := io.Copy(io.Discard, io.LimitReader(resp.Body, maxErrorBodyBytes)); copyErr != nil {
			_ = resp.Body.Close()
			return nil, &RateLimitError{RetryAfter: retryAfter}
		}
		_ = resp.Body.Close()
		return nil, &RateLimitError{RetryAfter: retryAfter}
	}
	if resp.StatusCode >= 400 && resp.StatusCode < 500 {
		// Let mcpkit/client handle 404 for expired MCP sessions.
		if resp.StatusCode == http.StatusNotFound && outReq.Header.Get("Mcp-Session-Id") != "" {
			return resp, nil
		}
		bodyBytes, readErr := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		_ = resp.Body.Close()
		body := ""
		if readErr == nil {
			body = strings.TrimSpace(string(bodyBytes))
		}
		return nil, &UpstreamStatusError{
			StatusCode: resp.StatusCode,
			Body:       body,
		}
	}
	return resp, nil
}

func parseRetryAfter(val string, now time.Time) time.Duration {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return defaultRetryAfter
	}
	if secs, err := strconv.ParseFloat(trimmed, 64); err == nil && !math.IsNaN(secs) && !math.IsInf(secs, 0) {
		d := time.Duration(secs * float64(time.Second))
		return clampRetryAfter(d)
	}
	if t, err := http.ParseTime(trimmed); err == nil {
		return clampRetryAfter(t.Sub(now))
	}
	return defaultRetryAfter
}

func clampRetryAfter(d time.Duration) time.Duration {
	if d < minRetryAfter {
		return minRetryAfter
	}
	if d > maxRetryAfter {
		return maxRetryAfter
	}
	return d
}

func (e *ApprovalExecutor) newMCPHTTPClient() *http.Client {
	return e.newMCPHTTPClientWithHooks(nil, nil)
}

func (e *ApprovalExecutor) newMCPHTTPClientWithHooks(onToolCallSent func(), onToolCallStatus func(int)) *http.Client {
	cloned := *e.baseHTTPClient
	base := cloned.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	cloned.Transport = &approvalRoundTripper{
		base:             base,
		shouldInjectAuth: e.shouldInjectBearer,
		bearerToken:      e.bearerToken,
		now:              e.now,
		onToolCallSent:   onToolCallSent,
		onToolCallStatus: onToolCallStatus,
	}
	return &cloned
}

type execStepResult struct {
	OK           bool   `json:"ok,omitempty"`
	Output       string `json:"output,omitempty"`
	TerminalErr  string `json:"terminal_err,omitempty"`
	RateLimited  bool   `json:"rate_limited,omitempty"`
	RetryAfterMS int64  `json:"retry_after_ms,omitempty"`
	DurationMS   int64  `json:"duration_ms,omitempty"`
}

const jsonrpcCodeRejected int64 = -32005

func hasNonRejectedJSONRPCError(err error) bool {
	if err == nil {
		return false
	}
	if rpcErr, ok := err.(*jsonrpc.Error); ok && rpcErr.Code != jsonrpcCodeRejected { //nolint:errorlint // intentional single-node check during manual unwrap walk
		return true
	}
	if multi, ok := err.(interface{ Unwrap() []error }); ok {
		return slices.ContainsFunc(multi.Unwrap(), hasNonRejectedJSONRPCError)
	}
	return hasNonRejectedJSONRPCError(errors.Unwrap(err))
}

func isTerminalMCPError(err error) bool {
	if err == nil {
		return false
	}
	if statusErr, ok := errors.AsType[*UpstreamStatusError](err); ok && statusErr.StatusCode >= 400 && statusErr.StatusCode < 500 {
		return true
	}
	if hasNonRejectedJSONRPCError(err) {
		return true
	}
	// mcpkit/client returns "tool returned error: ..." when res.IsError is true.
	if strings.Contains(err.Error(), "tool returned error:") {
		return true
	}
	return false
}

func (e *ApprovalExecutor) executeStep(ctx context.Context, act ApprovalAction) (execStepResult, error) {
	start := e.now()
	servers := e.resolveServers()
	srv, ok := servers[act.Server]
	if !ok {
		return execStepResult{
			TerminalErr: fmt.Sprintf("MCP server %q is not configured or not allowed", act.Server),
			DurationMS:  e.now().Sub(start).Milliseconds(),
		}, nil
	}
	if !srv.Policy.AllowsTool(act.Tool) {
		return execStepResult{
			TerminalErr: fmt.Sprintf("tool %q on server %q is blocked by policy", act.Tool, act.Server),
			DurationMS:  e.now().Sub(start).Milliseconds(),
		}, nil
	}

	var toolCallSent atomic.Bool
	var toolCallStatus atomic.Int32
	cli := mcpclient.NewClient(srv.ServerURL, "aerial-approvals", e.newMCPHTTPClientWithHooks(
		func() { toolCallSent.Store(true) },
		func(code int) { toolCallStatus.Store(int32(code)) },
	), mcpclient.WithHeaders(srv.Headers))
	defer func() {
		if closeErr := cli.Close(); closeErr != nil {
			_ = closeErr
		}
	}()

	out, callErr := cli.CallTool(ctx, act.Tool, act.Arguments)
	durMS := e.now().Sub(start).Milliseconds()
	if callErr != nil {
		if rl, ok := errors.AsType[*RateLimitError](callErr); ok {
			return execStepResult{
				RateLimited:  true,
				RetryAfterMS: rl.RetryAfter.Milliseconds(),
				DurationMS:   durMS,
			}, nil
		}
		if isTerminalMCPError(callErr) {
			return execStepResult{
				TerminalErr: callErr.Error(),
				DurationMS:  durMS,
			}, nil
		}
		// Once tools/call was written to the wire, a lost response (timeout, reset,
		// EOF, or terminated SSE stream) leaves the remote tool outcome unknown;
		// fail terminally rather than re-executing a potentially non-idempotent tool.
		// An explicit HTTP 503 response stays retryable.
		if toolCallSent.Load() && toolCallStatus.Load() != http.StatusServiceUnavailable {
			return execStepResult{
				TerminalErr: fmt.Sprintf("tool call outcome unknown after send: %v", callErr),
				DurationMS:  durMS,
			}, nil
		}
		// Transient pre-send / 503 error: let Restate retry this step.
		return execStepResult{}, callErr
	}

	return execStepResult{
		OK:         true,
		Output:     delivery.RedactOutbound(out),
		DurationMS: durMS,
	}, nil
}

// Execute runs the approved MCP actions sequentially starting at req.StartIndex.
// Each step executes inside its own named restate.Run. HTTP 429 is returned as a successful
// restate.Run result and rescheduled via delayed ServiceSend. Terminal failures report back
// to ApprovalObject.OnExecutionOutcome so the Virtual Object never strands in executing.
func (e *ApprovalExecutor) Execute(ctx restate.Context, req ExecuteRequest) (restate.Void, error) {
	results := append([]ActionResult(nil), req.PriorResults...)

	for i := req.StartIndex; i < len(req.Actions); i++ {
		act := req.Actions[i]
		stepName := fmt.Sprintf("exec-step-%d", i)

		stepRes, err := restate.Run(ctx, func(runCtx restate.RunContext) (execStepResult, error) {
			return e.executeStep(runCtx, act)
		}, restate.WithName(stepName))
		if err != nil {
			return restate.Void{}, err
		}

		if stepRes.RateLimited {
			delay := clampRetryAfter(time.Duration(stepRes.RetryAfterMS) * time.Millisecond)
			restate.ServiceSend(ctx, e.serviceName, "Execute").Send(
				ExecuteRequest{
					ApprovalID:     req.ApprovalID,
					Agent:          req.Agent,
					ChannelID:      req.ChannelID,
					MessageID:      req.MessageID,
					Title:          req.Title,
					ChosenLabel:    req.ChosenLabel,
					DecidedBy:      req.DecidedBy,
					WakePrompt:     req.WakePrompt,
					OutputMode:     req.OutputMode,
					Generation:     req.Generation,
					Actions:        req.Actions,
					StartIndex:     i,
					PriorResults:   results,
					AttemptOrdinal: req.AttemptOrdinal + 1,
				},
				restate.WithDelay(delay),
			)
			return restate.Void{}, nil
		}

		if stepRes.TerminalErr != "" {
			errMsg := delivery.RedactOutbound(stepRes.TerminalErr)
			results = append(results, ActionResult{
				Server:     act.Server,
				Tool:       act.Tool,
				OK:         false,
				Error:      errMsg,
				DurationMS: stepRes.DurationMS,
			})
			restate.ObjectSend(ctx, e.objectName, req.ApprovalID, "OnExecutionOutcome").Send(ExecutionOutcomeRequest{
				Generation:   req.Generation,
				Status:       StatusFailed,
				Results:      results,
				ErrorMessage: errMsg,
			})
			return restate.Void{}, nil
		}

		results = append(results, ActionResult{
			Server:     act.Server,
			Tool:       act.Tool,
			OK:         true,
			Output:     stepRes.Output,
			DurationMS: stepRes.DurationMS,
		})
	}

	restate.ObjectSend(ctx, e.objectName, req.ApprovalID, "OnExecutionOutcome").Send(ExecutionOutcomeRequest{
		Generation: req.Generation,
		Status:     StatusCompleted,
		Results:    results,
	})

	if err := e.deliverOutput(ctx, req, results); err != nil {
		return restate.Void{}, err
	}

	if wakePrompt := strings.TrimSpace(req.WakePrompt); wakePrompt != "" && strings.TrimSpace(req.ChannelID) != "" {
		prompt, promptCtx := buildApprovalWakePrompt(req.Title, req.ChosenLabel, req.DecidedBy, wakePrompt, results)
		restate.ObjectSend(ctx, eriwire.ThreadSessionServiceName(req.Agent), req.ChannelID, "Enqueue").Send(threadWakeEnqueueRequest{
			Prompt:        prompt,
			PromptContext: promptCtx,
			ChannelID:     req.ChannelID,
			MessageID:     approvalWakeMessageID(req.ApprovalID),
		})
	}

	return restate.Void{}, nil
}

func (e *ApprovalExecutor) deliverOutput(ctx restate.Context, req ExecuteRequest, results []ActionResult) error {
	mode := NormalizeOutputMode(req.OutputMode)
	if mode == OutputModeNone || req.ChannelID == "" {
		return nil
	}
	rawContent := assembleOutputMessage(results)
	if rawContent == "" {
		return nil
	}
	content := rawContent
	if mode == OutputModeSummarize {
		summarized, err := e.summarizeOutput(ctx, req, results, rawContent)
		if err != nil {
			return err
		}
		content = summarized
	}
	chunks := capOutputChunks(delivery.SplitMessage(content, delivery.MaxDiscordMessageLength), maxOutputChunks, delivery.MaxDiscordMessageLength)
	_, err := e.postOutputChunks(ctx, PostOutputRequest{
		ApprovalID: req.ApprovalID,
		ChannelID:  req.ChannelID,
		MessageID:  req.MessageID,
		Generation: req.Generation,
		Chunks:     chunks,
	})
	return err
}

func (e *ApprovalExecutor) summarizeOutput(ctx restate.Context, req ExecuteRequest, results []ActionResult, rawFallback string) (string, error) {
	tz := "UTC"
	if e.appConfig != nil {
		if cur := e.appConfig.Current(); cur != nil && strings.TrimSpace(cur.Timezone) != "" {
			tz = strings.TrimSpace(cur.Timezone)
		}
	}
	prompt := buildSummarizePrompt(req.Title, req.ChosenLabel, tz, results)
	resp, err := restate.Service[llmcall.Response](ctx, llmcall.ServiceName(req.Agent), "Complete").Request(llmcall.Request{
		Prompt:    prompt,
		Effort:    config.EffortLow,
		CallerKey: "approval:" + req.ApprovalID + ":summarize",
	})
	if err != nil {
		if restate.IsTerminalError(err) {
			slog.Warn("approvals: terminal LLM error summarizing output, falling back to raw output",
				"approval_id", req.ApprovalID,
				"error", err,
			)
			return rawFallback, nil
		}
		return "", err
	}
	trimmed := strings.TrimSpace(resp.Response)
	if trimmed == "" {
		slog.Warn("approvals: empty LLM summary response, falling back to raw output",
			"approval_id", req.ApprovalID,
		)
		return rawFallback, nil
	}
	return delivery.RedactOutbound(trimmed), nil
}

func buildSummarizePrompt(title, chosenLabel, timezone string, results []ActionResult) string {
	var b strings.Builder
	b.WriteString("Summarize the following approved action output concisely in Discord markdown.\n")
	b.WriteString("Rules:\n")
	b.WriteString("- Do not use markdown tables.\n")
	fmt.Fprintf(&b, "- Localize any timestamps to %s.\n", timezone)
	b.WriteString("- Omit internal UUIDs, snowflakes, or raw IDs unless directly relevant.\n")
	b.WriteString("- Keep the response under 1,800 characters.\n\n")
	if t := strings.TrimSpace(delivery.RedactOutbound(title)); t != "" {
		fmt.Fprintf(&b, "Approval Title: %s\n", t)
	}
	if l := strings.TrimSpace(delivery.RedactOutbound(chosenLabel)); l != "" {
		fmt.Fprintf(&b, "Chosen Option: %s\n", l)
	}
	b.WriteString("\nAction Outputs:\n")
	remaining := maxSummarizeOutputRunes
	for _, r := range results {
		out := strings.TrimSpace(delivery.RedactOutbound(r.Output))
		if out == "" {
			continue
		}
		if runes := []rune(out); len(runes) > remaining {
			out = strings.TrimRight(string(runes[:remaining]), "\n") + outputTruncatedSuffix
			fmt.Fprintf(&b, "\n### %s/%s\n%s\n", r.Server, r.Tool, out)
			break
		}
		remaining -= utf8.RuneCountInString(out)
		fmt.Fprintf(&b, "\n### %s/%s\n%s\n", r.Server, r.Tool, out)
	}
	return b.String()
}

func capOutputChunks(chunks []string, maxChunks, maxRunes int) []string {
	if maxChunks <= 0 || len(chunks) <= maxChunks {
		return chunks
	}
	capped := append([]string(nil), chunks[:maxChunks]...)
	last := capped[maxChunks-1]
	suffixRunes := utf8.RuneCountInString(outputTruncatedSuffix)
	const fenceClose = "\n```"
	fenceCloseRunes := utf8.RuneCountInString(fenceClose)

	budget := max(maxRunes-suffixRunes, 0)
	runes := []rune(last)
	if len(runes) > budget {
		runes = runes[:budget]
	}
	trimmed := strings.TrimRight(string(runes), "\n")
	if strings.Count(trimmed, "```")%2 == 1 {
		if fenceBudget := maxRunes - suffixRunes - fenceCloseRunes; fenceBudget >= 0 && utf8.RuneCountInString(trimmed) > fenceBudget {
			trimmed = strings.TrimRight(string([]rune(trimmed)[:fenceBudget]), "\n")
		}
		trimmed += fenceClose
	}
	capped[maxChunks-1] = trimmed + outputTruncatedSuffix
	return capped
}

// PostOutputRequest is sent on delayed 429 continuations to deliver remaining opt-in output chunks
// without re-executing completed MCP actions or already-delivered chunks.
type PostOutputRequest struct {
	ApprovalID     string   `json:"approval_id"`
	ChannelID      string   `json:"channel_id"`
	MessageID      string   `json:"message_id,omitempty"`
	Generation     int      `json:"generation"`
	Chunks         []string `json:"chunks"`
	StartIndex     int      `json:"start_index,omitempty"`
	AttemptOrdinal int      `json:"attempt_ordinal,omitempty"`
}

type outputPostResult struct {
	RateLimited  bool  `json:"rate_limited,omitempty"`
	RetryAfterMS int64 `json:"retry_after_ms,omitempty"`
	Terminal     bool  `json:"terminal,omitempty"`
}

// PostOutput resumes opt-in Discord output delivery from req.StartIndex after a rate-limit delay.
func (e *ApprovalExecutor) PostOutput(ctx restate.Context, req PostOutputRequest) (restate.Void, error) {
	return e.postOutputChunks(ctx, req)
}

func (e *ApprovalExecutor) postOutputChunks(ctx restate.Context, req PostOutputRequest) (restate.Void, error) {
	for i := req.StartIndex; i < len(req.Chunks); i++ {
		chunk := req.Chunks[i]
		nonce := OutputNonce(req.ApprovalID, req.Generation, i)
		stepName := fmt.Sprintf("discord-post-output-%d", i)
		replyTo := ""
		if i == 0 && req.MessageID != "" {
			replyTo = req.MessageID
		}

		res, err := restate.Run(ctx, func(runCtx restate.RunContext) (outputPostResult, error) {
			postErr := e.postOutput(runCtx, req.ChannelID, chunk, nonce, replyTo)
			if postErr == nil {
				return outputPostResult{}, nil
			}
			if rl, ok := errors.AsType[*RateLimitError](postErr); ok {
				return outputPostResult{
					RateLimited:  true,
					RetryAfterMS: rl.RetryAfter.Milliseconds(),
				}, nil
			}
			if statusErr, ok := errors.AsType[*UpstreamStatusError](postErr); ok && statusErr.StatusCode >= 400 && statusErr.StatusCode < 500 {
				slog.Warn("approvals: terminal discord error posting action output",
					"approval_id", req.ApprovalID,
					"channel_id", req.ChannelID,
					"status_code", statusErr.StatusCode,
					"error", postErr,
				)
				return outputPostResult{Terminal: true}, nil
			}
			return outputPostResult{}, postErr
		}, restate.WithName(stepName))
		if err != nil {
			return restate.Void{}, err
		}
		if res.Terminal {
			return restate.Void{}, nil
		}
		if res.RateLimited {
			delay := clampRetryAfter(time.Duration(res.RetryAfterMS) * time.Millisecond)
			restate.ServiceSend(ctx, e.serviceName, "PostOutput").Send(
				PostOutputRequest{
					ApprovalID:     req.ApprovalID,
					ChannelID:      req.ChannelID,
					MessageID:      req.MessageID,
					Generation:     req.Generation,
					Chunks:         req.Chunks,
					StartIndex:     i,
					AttemptOrdinal: req.AttemptOrdinal + 1,
				},
				restate.WithDelay(delay),
			)
			return restate.Void{}, nil
		}
	}
	return restate.Void{}, nil
}

type syncCardResult struct {
	MessageID    string `json:"message_id,omitempty"`
	RateLimited  bool   `json:"rate_limited,omitempty"`
	RetryAfterMS int64  `json:"retry_after_ms,omitempty"`
}

// SyncCard posts a new Discord approval card (with deterministic nonce + enforce_nonce)
// or edits an existing card after verifying generation freshness via ApprovalObject.Get.
func (e *ApprovalExecutor) SyncCard(ctx restate.Context, req SyncCardRequest) (restate.Void, error) {
	if req.Approval.MessageID == "" {
		return e.syncCardPost(ctx, req)
	}
	return e.syncCardEdit(ctx, req)
}

func (e *ApprovalExecutor) syncCardPost(ctx restate.Context, req SyncCardRequest) (restate.Void, error) {
	res, err := restate.Run(ctx, func(runCtx restate.RunContext) (syncCardResult, error) {
		msgID, postErr := e.postCard(runCtx, req.Approval)
		if postErr != nil {
			if rl, ok := errors.AsType[*RateLimitError](postErr); ok {
				return syncCardResult{
					RateLimited:  true,
					RetryAfterMS: rl.RetryAfter.Milliseconds(),
				}, nil
			}
			if statusErr, ok := errors.AsType[*UpstreamStatusError](postErr); ok && statusErr.StatusCode >= 400 && statusErr.StatusCode < 500 {
				return syncCardResult{}, restate.ToTerminalError(postErr, restate.WithErrorCode(restate.Code(statusErr.StatusCode)))
			}
			return syncCardResult{}, postErr
		}
		return syncCardResult{MessageID: msgID}, nil
	}, restate.WithName("discord-post-card"))
	if err != nil {
		return restate.Void{}, err
	}

	if res.RateLimited {
		e.rescheduleSyncCard(ctx, req, res.RetryAfterMS)
		return restate.Void{}, nil
	}

	if res.MessageID != "" {
		restate.ObjectSend(ctx, e.objectName, req.Approval.ID, "OnCardPosted").Send(CardPostedRequest{
			MessageID:  res.MessageID,
			Generation: req.Generation,
		})
	}
	return restate.Void{}, nil
}

func (e *ApprovalExecutor) syncCardEdit(ctx restate.Context, req SyncCardRequest) (restate.Void, error) {
	// Edit path: verify generation freshness via shared ApprovalObject.Get before editing.
	current, err := restate.Object[Approval](ctx, e.objectName, req.Approval.ID, "Get").Request(restate.Void{})
	if err == nil && req.Generation < current.Generation {
		return restate.Void{}, nil
	}

	res, err := restate.Run(ctx, func(runCtx restate.RunContext) (syncCardResult, error) {
		editErr := e.editCard(runCtx, req.Approval)
		if editErr != nil {
			if rl, ok := errors.AsType[*RateLimitError](editErr); ok {
				return syncCardResult{
					RateLimited:  true,
					RetryAfterMS: rl.RetryAfter.Milliseconds(),
				}, nil
			}
			if statusErr, ok := errors.AsType[*UpstreamStatusError](editErr); ok && statusErr.StatusCode >= 400 && statusErr.StatusCode < 500 {
				if statusErr.StatusCode == http.StatusNotFound {
					return syncCardResult{}, nil
				}
				return syncCardResult{}, restate.ToTerminalError(editErr, restate.WithErrorCode(restate.Code(statusErr.StatusCode)))
			}
			return syncCardResult{}, editErr
		}
		return syncCardResult{}, nil
	}, restate.WithName("discord-edit-card"))
	if err != nil {
		return restate.Void{}, err
	}

	if res.RateLimited {
		e.rescheduleSyncCard(ctx, req, res.RetryAfterMS)
		return restate.Void{}, nil
	}

	// Re-read generation after PATCH: if a newer state landed while this edit was in flight,
	// enqueue a catch-up SyncCard so the final Discord card reflects the latest generation.
	after, getErr := restate.Object[Approval](ctx, e.objectName, req.Approval.ID, "Get").Request(restate.Void{})
	if getErr == nil && after.Generation > req.Generation && after.MessageID != "" {
		restate.ServiceSend(ctx, e.serviceName, "SyncCard").Send(SyncCardRequest{
			Approval:   after,
			Generation: after.Generation,
		})
	}
	return restate.Void{}, nil
}

func (e *ApprovalExecutor) rescheduleSyncCard(ctx restate.Context, req SyncCardRequest, retryAfterMS int64) {
	delay := clampRetryAfter(time.Duration(retryAfterMS) * time.Millisecond)
	restate.ServiceSend(ctx, e.serviceName, "SyncCard").Send(
		SyncCardRequest{
			Approval:       req.Approval,
			Generation:     req.Generation,
			AttemptOrdinal: req.AttemptOrdinal + 1,
		},
		restate.WithDelay(delay),
	)
}

func (e *ApprovalExecutor) postCard(ctx context.Context, a Approval) (string, error) {
	if e.cardPoster != nil {
		return e.cardPoster.PostCard(ctx, a)
	}
	s := e.getDiscordSession()
	if s == nil {
		return "", oops.In(errDomain).New("discord session not initialized")
	}
	return e.postCardDiscordHTTP(ctx, s, a)
}

func (e *ApprovalExecutor) editCard(ctx context.Context, a Approval) error {
	if e.cardPoster != nil {
		return e.cardPoster.EditCard(ctx, a)
	}
	s := e.getDiscordSession()
	if s == nil {
		return oops.In(errDomain).New("discord session not initialized")
	}
	return e.editCardDiscordHTTP(ctx, s, a)
}

func (e *ApprovalExecutor) getDiscordSession() *discordgo.Session {
	if e.discordSession == nil {
		return nil
	}
	return e.discordSession()
}

type discordCardPostPayload struct {
	Components      []discordgo.MessageComponent      `json:"components,omitempty"`
	Flags           discordgo.MessageFlags            `json:"flags,omitempty"`
	AllowedMentions *discordgo.MessageAllowedMentions `json:"allowed_mentions,omitempty"`
	Nonce           string                            `json:"nonce"`
	EnforceNonce    bool                              `json:"enforce_nonce"`
}

type discordMessageReference struct {
	MessageID       string `json:"message_id"`
	FailIfNotExists bool   `json:"fail_if_not_exists"`
}

type discordOutputPostPayload struct {
	Content          string                            `json:"content"`
	Flags            discordgo.MessageFlags            `json:"flags,omitempty"`
	AllowedMentions  *discordgo.MessageAllowedMentions `json:"allowed_mentions,omitempty"`
	MessageReference *discordMessageReference          `json:"message_reference,omitempty"`
	Nonce            string                            `json:"nonce"`
	EnforceNonce     bool                              `json:"enforce_nonce"`
}

// OutputNonce returns a deterministic 24-char lowercase hex nonce for an opt-in output message chunk.
func OutputNonce(approvalID string, generation, chunkIndex int) string {
	return CardNonce(fmt.Sprintf("%s:out:%d:%d", approvalID, generation, chunkIndex))
}

func assembleOutputMessage(results []ActionResult) string {
	var parts []string
	for _, r := range results {
		if out := strings.TrimSpace(delivery.RedactOutbound(r.Output)); out != "" {
			parts = append(parts, out)
		}
	}
	return strings.Join(parts, "\n\n")
}

func (e *ApprovalExecutor) postOutput(ctx context.Context, channelID, content, nonce, replyToMessageID string) error {
	if e.outputPoster != nil {
		return e.outputPoster(ctx, channelID, content, nonce, replyToMessageID)
	}
	s := e.getDiscordSession()
	if s == nil {
		return oops.In(errDomain).New("discord session not initialized")
	}
	return e.postOutputDiscordHTTP(ctx, s, channelID, content, nonce, replyToMessageID)
}

func (e *ApprovalExecutor) postOutputDiscordHTTP(ctx context.Context, s *discordgo.Session, channelID, content, nonce, replyToMessageID string) error {
	payload := discordOutputPostPayload{
		Content:         content,
		Flags:           discordgo.MessageFlagsSuppressEmbeds,
		AllowedMentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}},
		Nonce:           nonce,
		EnforceNonce:    true,
	}
	if replyToMessageID != "" {
		payload.MessageReference = &discordMessageReference{
			MessageID:       replyToMessageID,
			FailIfNotExists: false,
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	endpoint := discordgo.EndpointChannelMessages(channelID)
	_, err = e.doDiscordRequest(ctx, s, http.MethodPost, endpoint, body)
	return err
}

func (e *ApprovalExecutor) resolveEmojis(ctx context.Context, s *discordgo.Session) *progresscard.EmojiSet {
	if e.emojiCache == nil || s == nil || s.Ratelimiter == nil {
		return nil
	}
	return e.emojiCache.Resolve(ctx, e.agentName, s)
}

func (e *ApprovalExecutor) postCardDiscordHTTP(ctx context.Context, s *discordgo.Session, a Approval) (string, error) {
	emojis := e.resolveEmojis(ctx, s)
	card := RenderCardWithEmojis(a, emojis)
	payload := discordCardPostPayload{
		Components:      card.Components,
		Flags:           card.Flags,
		AllowedMentions: card.AllowedMentions,
		Nonce:           CardNonce(a.ID),
		EnforceNonce:    true,
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	endpoint := discordgo.EndpointChannelMessages(a.ChannelID)
	respBody, err := e.doDiscordRequest(ctx, s, http.MethodPost, endpoint, body)
	if err != nil {
		return "", err
	}
	var msg struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(respBody, &msg); err != nil {
		return "", err
	}
	return msg.ID, nil
}

func (e *ApprovalExecutor) editCardDiscordHTTP(ctx context.Context, s *discordgo.Session, a Approval) error {
	emojis := e.resolveEmojis(ctx, s)
	edit := RenderCardEditWithEmojis(a, emojis)
	body, err := json.Marshal(edit)
	if err != nil {
		return err
	}
	endpoint := discordgo.EndpointChannelMessage(a.ChannelID, a.MessageID)
	_, err = e.doDiscordRequest(ctx, s, http.MethodPatch, endpoint, body)
	return err
}

func (e *ApprovalExecutor) doDiscordRequest(ctx context.Context, s *discordgo.Session, method, endpoint string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if s.Token != "" {
		req.Header.Set("Authorization", s.Token)
	}
	httpClient := s.Client
	if httpClient == nil {
		httpClient = e.baseHTTPClient
	}
	cloned := *httpClient
	base := cloned.Transport
	if base == nil {
		base = http.DefaultTransport
	}
	cloned.Transport = &approvalRoundTripper{
		base: base,
		now:  e.now,
	}
	resp, err := cloned.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 500 {
		return nil, oops.In(errDomain).Errorf("discord returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBytes)))
	}
	return respBytes, nil
}
