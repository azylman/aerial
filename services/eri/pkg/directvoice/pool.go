package directvoice

import (
	"context"
	"errors"
	"iter"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/oops"
	"google.golang.org/genai"

	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/eri/pkg/runner"
)

// errDomain is the samber/oops domain attached to every error built in this package.
const errDomain = "eri.directvoice"

const (
	defaultThinkingLevel   = "minimal"
	thinkingLevelLow       = "low"
	thinkingLevelMedium    = "medium"
	thinkingLevelHigh      = "high"
	toolStatusOK           = "ok"
	toolStatusError        = "error"
	defaultMaxHistoryTurns = 10
	defaultHistoryTTL      = 30 * time.Minute
	defaultMaxToolRounds   = 5
)

// ToolDispatcher discovers MCP tool schemas and executes tool calls.
type ToolDispatcher interface {
	ListTools(ctx context.Context) ([]*sdkmcp.Tool, error)
	Execute(ctx context.Context, name string, args map[string]any) (string, error)
}

// StreamClient generates streaming content responses from a model.
type StreamClient interface {
	GenerateContentStream(ctx context.Context, model string, contents []*genai.Content, cfg *genai.GenerateContentConfig) iter.Seq2[*genai.GenerateContentResponse, error]
}

// PoolConfig configures a direct Gemini API voice Pool.
type PoolConfig struct {
	APIKey        string
	Model         string
	ThinkingLevel string
	// RuleDirs are repository root directories containing rules/{common,persona,voice} markdown files.
	RuleDirs                []string
	Dispatcher              ToolDispatcher
	AmbientContextRetriever runner.AmbientContextRetriever
	HTTPClient              *http.Client
	StreamClient            StreamClient
	MaxHistoryTurns         int
	HistoryTTL              time.Duration
	MaxToolRounds           int
	Now                     func() time.Time
}

type historyEntry struct {
	user  *genai.Content
	model *genai.Content
	at    time.Time
}

// Pool implements runner.AgentPool by streaming voice turns directly from the
// Gemini API with minimal thinking and native MCP tool calling.
type Pool struct {
	mu               sync.RWMutex
	model            string
	thinkingLevel    string
	ruleDirs         []string
	dispatcher       ToolDispatcher
	ambientRetriever runner.AmbientContextRetriever
	client           StreamClient
	maxHistoryTurns  int
	historyTTL       time.Duration
	maxToolRounds    int
	now              func() time.Time
	histories        map[string][]historyEntry
	closed           bool
}

var (
	_ runner.AgentPool    = (*Pool)(nil)
	_ runner.SessionLease = (*lease)(nil)
)

// NewPool constructs a Pool backed by cfg.StreamClient or a newly initialized
// *genai.Client configured for genai.BackendGeminiAPI.
func NewPool(cfg PoolConfig) (*Pool, error) {
	client := cfg.StreamClient
	if client == nil {
		apiKey := strings.TrimSpace(cfg.APIKey)
		if apiKey == "" {
			return nil, oops.In(errDomain).New("directvoice: API key is required when StreamClient is nil")
		}
		genaiClient, err := genai.NewClient(context.Background(), &genai.ClientConfig{
			APIKey:     apiKey,
			Backend:    genai.BackendGeminiAPI,
			HTTPClient: tracing.ExternalClient(cfg.HTTPClient),
		})
		if err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "directvoice: initialize genai client")
		}
		client = genaiClient.Models
	}

	maxHistoryTurns := cfg.MaxHistoryTurns
	if maxHistoryTurns <= 0 {
		maxHistoryTurns = defaultMaxHistoryTurns
	}
	historyTTL := cfg.HistoryTTL
	if historyTTL <= 0 {
		historyTTL = defaultHistoryTTL
	}
	maxToolRounds := cfg.MaxToolRounds
	if maxToolRounds <= 0 {
		maxToolRounds = defaultMaxToolRounds
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}

	return &Pool{
		model:            strings.TrimSpace(cfg.Model),
		thinkingLevel:    normalizeThinkingLevel(cfg.ThinkingLevel),
		ruleDirs:         append([]string(nil), cfg.RuleDirs...),
		dispatcher:       cfg.Dispatcher,
		ambientRetriever: cfg.AmbientContextRetriever,
		client:           client,
		maxHistoryTurns:  maxHistoryTurns,
		historyTTL:       historyTTL,
		maxToolRounds:    maxToolRounds,
		now:              nowFn,
		histories:        make(map[string][]historyEntry),
	}, nil
}

// Initialize primes MCP tool discovery when a dispatcher is configured.
func (p *Pool) Initialize(ctx context.Context) error {
	p.mu.RLock()
	closed := p.closed
	dispatcher := p.dispatcher
	p.mu.RUnlock()

	if closed {
		return oops.In(errDomain).New("directvoice: pool is closed")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if dispatcher != nil {
		if _, err := dispatcher.ListTools(ctx); err != nil {
			return oops.In(errDomain).Wrapf(err, "directvoice: prime MCP tools")
		}
	}
	return nil
}

// AcquireLease returns a SessionLease bound to a stable session ID for targetKey.
func (p *Pool) AcquireLease(ctx context.Context, targetKey string) (runner.SessionLease, error) {
	p.mu.RLock()
	closed := p.closed
	p.mu.RUnlock()

	if closed {
		return nil, oops.In(errDomain).New("directvoice: pool is closed")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cleanTarget := strings.TrimSpace(targetKey)
	if cleanTarget == "" {
		return nil, oops.In(errDomain).New("directvoice: targetKey is required")
	}
	return &lease{
		pool:      p,
		targetKey: cleanTarget,
		sessionID: "direct-" + cleanTarget,
	}, nil
}

// Close marks the pool closed and clears cached conversation histories.
func (p *Pool) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	p.histories = nil
	return nil
}

// Model returns the currently configured model name.
func (p *Pool) Model() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.model
}

// UpdateModel updates the model name used on subsequent turns.
func (p *Pool) UpdateModel(model string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.model = strings.TrimSpace(model)
}

// UpdateThinkingLevel updates the thinking level used on subsequent turns.
func (p *Pool) UpdateThinkingLevel(level string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.thinkingLevel = normalizeThinkingLevel(level)
}

type poolSnapshot struct {
	model            string
	thinkingLevel    string
	ruleDirs         []string
	dispatcher       ToolDispatcher
	ambientRetriever runner.AmbientContextRetriever
	client           StreamClient
	maxHistoryTurns  int
	historyTTL       time.Duration
	maxToolRounds    int
	now              func() time.Time
	closed           bool
}

func (p *Pool) snapshot() poolSnapshot {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return poolSnapshot{
		model:            p.model,
		thinkingLevel:    p.thinkingLevel,
		ruleDirs:         append([]string(nil), p.ruleDirs...),
		dispatcher:       p.dispatcher,
		ambientRetriever: p.ambientRetriever,
		client:           p.client,
		maxHistoryTurns:  p.maxHistoryTurns,
		historyTTL:       p.historyTTL,
		maxToolRounds:    p.maxToolRounds,
		now:              p.now,
		closed:           p.closed,
	}
}

func pruneHistoryEntries(entries []historyEntry, now time.Time, ttl time.Duration, maxTurns int) []historyEntry {
	if len(entries) == 0 {
		return nil
	}
	kept := make([]historyEntry, 0, len(entries))
	for _, entry := range entries {
		if now.Sub(entry.at) <= ttl {
			kept = append(kept, entry)
		}
	}
	if len(kept) > maxTurns {
		kept = kept[len(kept)-maxTurns:]
	}
	if len(kept) == 0 {
		return nil
	}
	out := make([]historyEntry, len(kept))
	copy(out, kept)
	return out
}

func (p *Pool) loadHistory(targetKey string, now time.Time, ttl time.Duration, maxTurns int) []*genai.Content {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.histories == nil {
		return nil
	}
	kept := pruneHistoryEntries(p.histories[targetKey], now, ttl, maxTurns)
	if len(kept) == 0 {
		delete(p.histories, targetKey)
		return nil
	}
	p.histories[targetKey] = kept
	contents := make([]*genai.Content, 0, len(kept)*2)
	for _, entry := range kept {
		contents = append(contents, entry.user, entry.model)
	}
	return contents
}

func (p *Pool) appendHistory(targetKey string, user, model *genai.Content, now time.Time, ttl time.Duration, maxTurns int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.histories == nil {
		return
	}
	prev := p.histories[targetKey]
	entries := make([]historyEntry, len(prev)+1)
	copy(entries, prev)
	entries[len(prev)] = historyEntry{
		user:  user,
		model: model,
		at:    now,
	}
	p.histories[targetKey] = pruneHistoryEntries(entries, now, ttl, maxTurns)
}

func (p *Pool) historyTurnCount(targetKey string) int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.histories == nil {
		return 0
	}
	return len(p.histories[targetKey])
}

type lease struct {
	pool      *Pool
	targetKey string
	sessionID string
}

func (l *lease) SessionID() string       { return l.sessionID }
func (*lease) PreviousSessionID() string { return "" }
func (*lease) IsCold() bool              { return false }
func (*lease) IsEphemeral() bool         { return false }
func (l *lease) TurnCount() int          { return l.pool.historyTurnCount(l.targetKey) }
func (*lease) MarkDirty()                {}
func (*lease) Release() error            { return nil }

func (l *lease) Execute(ctx context.Context, turn *runner.TurnContext) (*runner.TurnResult, error) {
	if l == nil || l.pool == nil {
		return nil, oops.In(errDomain).New("directvoice: lease is uninitialized")
	}
	if turn == nil {
		return nil, oops.In(errDomain).New("directvoice: turn context is required")
	}
	snap := l.pool.snapshot()
	if snap.closed {
		return nil, oops.In(errDomain).New("directvoice: pool is closed")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	model := snap.model
	if model == "" {
		model = strings.TrimSpace(turn.Model)
	}
	if model == "" {
		return nil, oops.In(errDomain).New("directvoice: model is required")
	}

	turnStart := snap.now()
	sink := turn.Sink
	if sink != nil {
		sink.OnTurnStarted()
		sink.OnThinking()
	}

	genCfg, err := buildGenerateConfig(ctx, snap, turn)
	if err != nil {
		if sink != nil {
			sink.OnError(err)
		}
		return nil, err
	}

	userContent := genai.NewContentFromText(turn.Prompt, genai.RoleUser)
	contents := append(l.pool.loadHistory(l.targetKey, turnStart, snap.historyTTL, snap.maxHistoryTurns), userContent)

	finalText, totalUsage, err := runTurnLoop(ctx, snap, model, contents, genCfg, sink)
	if err != nil {
		wrapped := wrapTurnError(err, totalUsage)
		if sink != nil {
			sink.OnError(wrapped)
		}
		return nil, wrapped
	}

	l.pool.appendHistory(l.targetKey, userContent, genai.NewContentFromText(finalText, genai.RoleModel), snap.now(), snap.historyTTL, snap.maxHistoryTurns)

	res := &runner.TurnResult{
		ConversationID: l.sessionID,
		Response:       finalText,
		Usage:          totalUsage,
		Duration:       snap.now().Sub(turnStart),
	}
	if sink != nil {
		sink.OnResult(res)
	}
	return res, nil
}

type roundOutcome struct {
	text      string
	role      string
	parts     []*genai.Part
	funcCalls []*genai.FunctionCall
	usage     runner.AgyUsage
}

func runTurnLoop(ctx context.Context, snap poolSnapshot, model string, contents []*genai.Content, genCfg *genai.GenerateContentConfig, sink runner.TurnSink) (string, runner.AgyUsage, error) {
	var totalUsage runner.AgyUsage
	for round := 0; ; round++ {
		out, err := runStreamRound(ctx, snap.client, model, contents, genCfg, sink)
		addUsage(&totalUsage, out.usage)
		if err != nil {
			return "", totalUsage, err
		}
		if len(out.funcCalls) == 0 {
			return out.text, totalUsage, nil
		}
		if round >= snap.maxToolRounds {
			return "", totalUsage, oops.In(errDomain).Errorf("directvoice: exceeded max tool rounds (%d)", snap.maxToolRounds)
		}

		// Preserve raw model *genai.Part values verbatim so Gemini 3+ ThoughtSignature
		// bytes survive across tool-calling rounds.
		contents = append(contents, &genai.Content{
			Role:  out.role,
			Parts: out.parts,
		})

		respParts, err := executeToolCalls(ctx, snap.dispatcher, snap.now, out.funcCalls, sink)
		if err != nil {
			return "", totalUsage, err
		}
		contents = append(contents, &genai.Content{
			Role:  genai.RoleUser,
			Parts: respParts,
		})
	}
}

func runStreamRound(ctx context.Context, client StreamClient, model string, contents []*genai.Content, genCfg *genai.GenerateContentConfig, sink runner.TurnSink) (roundOutcome, error) {
	out := roundOutcome{role: genai.RoleModel}
	var textBuf strings.Builder
	var lastUsage *genai.GenerateContentResponseUsageMetadata

	for resp, err := range client.GenerateContentStream(ctx, model, contents, genCfg) {
		if err != nil {
			if lastUsage != nil {
				out.usage = usageFromMetadata(lastUsage)
			}
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return out, err
			}
			return out, oops.In(errDomain).Wrapf(err, "directvoice: generate content stream")
		}
		if resp == nil {
			continue
		}
		if resp.UsageMetadata != nil {
			lastUsage = resp.UsageMetadata
		}
		appendResponseCandidates(&out, &textBuf, resp, sink)
	}

	if lastUsage != nil {
		out.usage = usageFromMetadata(lastUsage)
	}
	out.text = textBuf.String()
	return out, nil
}

func appendResponseCandidates(out *roundOutcome, textBuf *strings.Builder, resp *genai.GenerateContentResponse, sink runner.TurnSink) {
	for _, cand := range resp.Candidates {
		if cand == nil || cand.Content == nil {
			continue
		}
		if cand.Content.Role != "" {
			out.role = cand.Content.Role
		}
		for _, part := range cand.Content.Parts {
			if part == nil {
				continue
			}
			out.parts = append(out.parts, part)
			if part.Text != "" && !part.Thought {
				textBuf.WriteString(part.Text)
				if sink != nil {
					sink.OnTextDelta(part.Text)
				}
			}
			if part.FunctionCall != nil {
				out.funcCalls = append(out.funcCalls, part.FunctionCall)
			}
		}
	}
}

func executeToolCalls(ctx context.Context, dispatcher ToolDispatcher, nowFn func() time.Time, calls []*genai.FunctionCall, sink runner.TurnSink) ([]*genai.Part, error) {
	respParts := make([]*genai.Part, 0, len(calls))
	for _, fc := range calls {
		callStart := nowFn()
		tc := runner.ToolCall{
			ID:      fc.ID,
			Name:    fc.Name,
			MCPTool: fc.Name,
		}
		if sink != nil {
			sink.OnToolCall(tc)
		}

		status := toolStatusOK
		var payload map[string]any
		if dispatcher == nil {
			status = toolStatusError
			payload = map[string]any{toolStatusError: "no tool dispatcher configured"}
		} else {
			output, err := dispatcher.Execute(ctx, fc.Name, fc.Args)
			if err != nil {
				status = toolStatusError
				payload = map[string]any{toolStatusError: err.Error()}
			} else {
				payload = map[string]any{"output": output}
			}
		}
		if sink != nil {
			sink.OnToolCompleted(tc, "mcp", nowFn().Sub(callStart), status)
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		respParts = append(respParts, &genai.Part{
			FunctionResponse: &genai.FunctionResponse{
				ID:       fc.ID,
				Name:     fc.Name,
				Response: payload,
			},
		})
	}
	return respParts, nil
}

func buildGenerateConfig(ctx context.Context, snap poolSnapshot, turn *runner.TurnContext) (*genai.GenerateContentConfig, error) {
	genCfg := &genai.GenerateContentConfig{
		ThinkingConfig: &genai.ThinkingConfig{
			ThinkingLevel: mapThinkingLevel(snap.thinkingLevel),
		},
	}

	if systemPrompt := buildSystemPrompt(ctx, snap.ruleDirs, turn.ScopeInstructions, snap.ambientRetriever); systemPrompt != "" {
		genCfg.SystemInstruction = &genai.Content{
			Parts: []*genai.Part{genai.NewPartFromText(systemPrompt)},
		}
	}

	if snap.dispatcher != nil {
		mcpTools, err := snap.dispatcher.ListTools(ctx)
		if err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "directvoice: list MCP tools")
		}
		if decls := convertTools(mcpTools); len(decls) > 0 {
			genCfg.Tools = []*genai.Tool{{FunctionDeclarations: decls}}
		}
	}
	return genCfg, nil
}

func buildSystemPrompt(ctx context.Context, ruleDirs []string, scopeInstructions string, retriever runner.AmbientContextRetriever) string {
	var sections []string
	if rules := loadRuleFiles(ruleDirs); rules != "" {
		sections = append(sections, rules)
	}
	if scope := strings.TrimSpace(scopeInstructions); scope != "" {
		sections = append(sections, scope)
	}
	if retriever != nil {
		ambient, err := retriever(ctx)
		if err != nil {
			log.Printf("[directvoice] Warning: ambient context retrieval failed: %v", err)
		} else if trimmed := strings.TrimSpace(ambient); trimmed != "" {
			sections = append(sections, trimmed)
		}
	}
	return strings.Join(sections, "\n\n")
}

func loadRuleFiles(ruleDirs []string) string {
	var sections []string
	subdirs := []string{
		filepath.Join("rules", "common"),
		filepath.Join("rules", "persona"),
		filepath.Join("rules", "voice"),
	}
	for _, subdir := range subdirs {
		for _, dir := range ruleDirs {
			if strings.TrimSpace(dir) == "" {
				continue
			}
			dirPath := filepath.Join(dir, subdir)
			entries, err := os.ReadDir(dirPath)
			if err != nil {
				continue
			}
			for _, entry := range entries {
				if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".md") {
					continue
				}
				data, err := os.ReadFile(filepath.Join(dirPath, entry.Name()))
				if err != nil {
					continue
				}
				if trimmed := strings.TrimSpace(string(data)); trimmed != "" {
					sections = append(sections, trimmed)
				}
			}
		}
	}
	return strings.Join(sections, "\n\n")
}

func convertTools(tools []*sdkmcp.Tool) []*genai.FunctionDeclaration {
	decls := make([]*genai.FunctionDeclaration, 0, len(tools))
	for _, tool := range tools {
		if tool == nil || strings.TrimSpace(tool.Name) == "" {
			continue
		}
		decls = append(decls, &genai.FunctionDeclaration{
			Name:                 tool.Name,
			Description:          tool.Description,
			ParametersJsonSchema: tool.InputSchema,
		})
	}
	return decls
}

func normalizeThinkingLevel(level string) string {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case thinkingLevelLow:
		return thinkingLevelLow
	case thinkingLevelMedium:
		return thinkingLevelMedium
	case thinkingLevelHigh:
		return thinkingLevelHigh
	default:
		return defaultThinkingLevel
	}
}

func mapThinkingLevel(level string) genai.ThinkingLevel {
	switch normalizeThinkingLevel(level) {
	case thinkingLevelLow:
		return genai.ThinkingLevelLow
	case thinkingLevelMedium:
		return genai.ThinkingLevelMedium
	case thinkingLevelHigh:
		return genai.ThinkingLevelHigh
	default:
		return genai.ThinkingLevelMinimal
	}
}

func usageFromMetadata(meta *genai.GenerateContentResponseUsageMetadata) runner.AgyUsage {
	u := runner.AgyUsage{
		InputTokens:     int(meta.PromptTokenCount),
		OutputTokens:    int(meta.CandidatesTokenCount),
		ThinkingTokens:  int(meta.ThoughtsTokenCount),
		CacheReadTokens: int(meta.CachedContentTokenCount),
		TotalTokens:     int(meta.TotalTokenCount),
	}
	if u.TotalTokens == 0 {
		u.TotalTokens = int(meta.PromptTokenCount + meta.CandidatesTokenCount + meta.ThoughtsTokenCount + meta.ToolUsePromptTokenCount)
	}
	return u
}

func addUsage(dst *runner.AgyUsage, delta runner.AgyUsage) {
	dst.InputTokens += delta.InputTokens
	dst.OutputTokens += delta.OutputTokens
	dst.ThinkingTokens += delta.ThinkingTokens
	dst.CacheReadTokens += delta.CacheReadTokens
	dst.CacheCreationTokens += delta.CacheCreationTokens
	dst.TotalTokens += delta.TotalTokens
}

func wrapTurnError(err error, usage runner.AgyUsage) error {
	if usage == (runner.AgyUsage{}) {
		return err
	}
	return &runner.TurnError{Err: err, Usage: usage}
}
