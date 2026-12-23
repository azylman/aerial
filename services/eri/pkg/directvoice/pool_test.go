package directvoice

import (
	"context"
	"errors"
	"iter"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genai"

	"github.com/azylman/aerial/services/eri/pkg/runner"
)

type streamChunk struct {
	resp *genai.GenerateContentResponse
	err  error
}

type recordedRequest struct {
	model    string
	contents []*genai.Content
	cfg      *genai.GenerateContentConfig
}

type fakeStreamClient struct {
	mu       sync.Mutex
	rounds   [][]streamChunk
	requests []recordedRequest
}

func (f *fakeStreamClient) GenerateContentStream(_ context.Context, model string, contents []*genai.Content, cfg *genai.GenerateContentConfig) iter.Seq2[*genai.GenerateContentResponse, error] {
	f.mu.Lock()
	clonedContents := append([]*genai.Content(nil), contents...)
	f.requests = append(f.requests, recordedRequest{
		model:    model,
		contents: clonedContents,
		cfg:      cfg,
	})
	idx := len(f.requests) - 1
	var chunks []streamChunk
	if idx < len(f.rounds) {
		chunks = f.rounds[idx]
	}
	f.mu.Unlock()

	return func(yield func(*genai.GenerateContentResponse, error) bool) {
		for _, ch := range chunks {
			if !yield(ch.resp, ch.err) {
				return
			}
		}
	}
}

func (f *fakeStreamClient) recorded() []recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]recordedRequest, len(f.requests))
	copy(out, f.requests)
	return out
}

type fakeToolDispatcher struct {
	mu        sync.Mutex
	tools     []*sdkmcp.Tool
	listErr   error
	listCalls int
	results   map[string]string
	errs      map[string]error
	execCalls []toolExecCall
	onExec    func()
}

type toolExecCall struct {
	name string
	args map[string]any
}

func (d *fakeToolDispatcher) ListTools(_ context.Context) ([]*sdkmcp.Tool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.listCalls++
	if d.listErr != nil {
		return nil, d.listErr
	}
	return d.tools, nil
}

func (d *fakeToolDispatcher) Execute(_ context.Context, name string, args map[string]any) (string, error) {
	d.mu.Lock()
	d.execCalls = append(d.execCalls, toolExecCall{name: name, args: args})
	err := d.errs[name]
	res := d.results[name]
	hook := d.onExec
	d.mu.Unlock()
	if hook != nil {
		hook()
	}
	if err != nil {
		return "", err
	}
	return res, nil
}

type fakeSink struct {
	mu            sync.Mutex
	started       int
	thinking      int
	deltas        []string
	toolCalls     []runner.ToolCall
	toolCompleted []toolCompletedEvent
	result        *runner.TurnResult
	err           error
}

type toolCompletedEvent struct {
	call      runner.ToolCall
	mcpServer string
	status    string
}

func (s *fakeSink) OnTurnStarted() {
	s.mu.Lock()
	s.started++
	s.mu.Unlock()
}

func (s *fakeSink) OnThinking() {
	s.mu.Lock()
	s.thinking++
	s.mu.Unlock()
}

func (s *fakeSink) OnToolCall(call runner.ToolCall) {
	s.mu.Lock()
	s.toolCalls = append(s.toolCalls, call)
	s.mu.Unlock()
}

func (s *fakeSink) OnToolCompleted(call runner.ToolCall, mcpServer string, _ time.Duration, status string) {
	s.mu.Lock()
	s.toolCompleted = append(s.toolCompleted, toolCompletedEvent{call: call, mcpServer: mcpServer, status: status})
	s.mu.Unlock()
}

func (*fakeSink) OnSkillActivated(_, _ string) {}

func (s *fakeSink) OnTextDelta(delta string) {
	s.mu.Lock()
	s.deltas = append(s.deltas, delta)
	s.mu.Unlock()
}

func (s *fakeSink) OnResult(res *runner.TurnResult) {
	s.mu.Lock()
	s.result = res
	s.mu.Unlock()
}

func (s *fakeSink) OnError(err error) {
	s.mu.Lock()
	s.err = err
	s.mu.Unlock()
}

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

type noopRoundTripper struct{}

func (noopRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("unexpected network call")
}

func textChunk(role, text string, meta *genai.GenerateContentResponseUsageMetadata) streamChunk {
	return streamChunk{
		resp: &genai.GenerateContentResponse{
			Candidates: []*genai.Candidate{{
				Content: &genai.Content{
					Role:  role,
					Parts: []*genai.Part{genai.NewPartFromText(text)},
				},
			}},
			UsageMetadata: meta,
		},
	}
}

func TestNewPool_ValidationAndDefaults(t *testing.T) {
	t.Parallel()

	_, err := NewPool(PoolConfig{})
	require.ErrorContains(t, err, "API key is required")

	httpClient := &http.Client{Transport: noopRoundTripper{}, Timeout: time.Second}
	t.Cleanup(httpClient.CloseIdleConnections)
	realPool, err := NewPool(PoolConfig{
		APIKey:     "test-key",
		Model:      " gemini-3.5-flash-lite ",
		HTTPClient: httpClient,
	})
	require.NoError(t, err)
	assert.Equal(t, "gemini-3.5-flash-lite", realPool.Model())
	assert.Equal(t, defaultThinkingLevel, realPool.thinkingLevel)
	assert.Equal(t, defaultMaxHistoryTurns, realPool.maxHistoryTurns)
	assert.Equal(t, defaultHistoryTTL, realPool.historyTTL)
	assert.Equal(t, defaultMaxToolRounds, realPool.maxToolRounds)
	assert.NotNil(t, realPool.now)
	require.NoError(t, realPool.Close())
	require.NoError(t, realPool.Close())
}

func TestPool_InitializeAndAcquireLease(t *testing.T) {
	t.Parallel()

	disp := &fakeToolDispatcher{tools: []*sdkmcp.Tool{{Name: "weather"}}}
	pool, err := NewPool(PoolConfig{
		Model:        "gemini-3.5-flash-lite",
		Dispatcher:   disp,
		StreamClient: &fakeStreamClient{},
	})
	require.NoError(t, err)

	require.NoError(t, pool.Initialize(t.Context()))
	assert.Equal(t, 1, disp.listCalls)

	_, err = pool.AcquireLease(t.Context(), "   ")
	require.ErrorContains(t, err, "targetKey is required")

	ctxCanceled, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, pool.Initialize(ctxCanceled), context.Canceled)
	_, err = pool.AcquireLease(ctxCanceled, "kitchen")
	require.ErrorIs(t, err, context.Canceled)

	l, err := pool.AcquireLease(t.Context(), " kitchen ")
	require.NoError(t, err)
	assert.Equal(t, "direct-kitchen", l.SessionID())
	assert.Equal(t, 0, l.TurnCount())
	l.MarkDirty()
	require.NoError(t, l.Release())

	disp.listErr = errors.New("mcp down")
	require.ErrorContains(t, pool.Initialize(t.Context()), "prime MCP tools")

	require.NoError(t, pool.Close())
	require.ErrorContains(t, pool.Initialize(t.Context()), "pool is closed")
	_, err = pool.AcquireLease(t.Context(), "kitchen")
	require.ErrorContains(t, err, "pool is closed")
}

func TestPool_ExecuteStreamsDeltasAndSystemPrompt(t *testing.T) {
	t.Parallel()

	baseDir := t.TempDir()
	userDir := t.TempDir()
	commonDir := filepath.Join(baseDir, "rules", "common")
	discordDir := filepath.Join(baseDir, "rules", "discord")
	voiceDir := filepath.Join(baseDir, "rules", "voice")
	userCommonDir := filepath.Join(userDir, "rules", "common")
	userPersonaDir := filepath.Join(userDir, "rules", "persona")
	userVoiceDir := filepath.Join(userDir, "rules", "voice")
	for _, d := range []string{commonDir, discordDir, voiceDir, userCommonDir, userPersonaDir, userVoiceDir} {
		require.NoError(t, os.MkdirAll(d, 0o755))
	}
	require.NoError(t, os.WriteFile(filepath.Join(commonDir, "01-base.md"), []byte("Common rule A"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(commonDir, "02-empty.md"), []byte("   "), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(commonDir, "notes.txt"), []byte("ignored"), 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(commonDir, "subdir.md"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(discordDir, "01-discord.md"), []byte("Discord only"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(voiceDir, "01-tone.md"), []byte("Voice rule B"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(userCommonDir, "01-user.md"), []byte("User common"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(userPersonaDir, "01-persona.md"), []byte("User persona"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(userVoiceDir, "01-style.md"), []byte("User voice"), 0o600))

	client := &fakeStreamClient{
		rounds: [][]streamChunk{{
			{
				resp: &genai.GenerateContentResponse{
					Candidates: []*genai.Candidate{{
						Content: &genai.Content{
							Role: genai.RoleModel,
							Parts: []*genai.Part{
								nil,
								{Text: "hidden thought", Thought: true, ThoughtSignature: []byte("sig-0")},
								genai.NewPartFromText("Hello "),
							},
						},
					}},
					UsageMetadata: &genai.GenerateContentResponseUsageMetadata{
						PromptTokenCount:     100,
						CandidatesTokenCount: 2,
					},
				},
			},
			textChunk(genai.RoleModel, "world!", &genai.GenerateContentResponseUsageMetadata{
				PromptTokenCount:        100,
				CandidatesTokenCount:    5,
				ThoughtsTokenCount:      0,
				CachedContentTokenCount: 20,
			}),
			{},
			{resp: &genai.GenerateContentResponse{Candidates: []*genai.Candidate{{}}}},
		}},
	}
	disp := &fakeToolDispatcher{
		tools: []*sdkmcp.Tool{
			nil,
			{Name: "  "},
			{
				Name:        "get_weather",
				Description: "Returns local weather",
				InputSchema: map[string]any{"type": "object"},
			},
		},
	}
	clock := &fakeClock{now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	pool, err := NewPool(PoolConfig{
		Model:         "gemini-3.5-flash-lite",
		ThinkingLevel: "minimal",
		RuleDirs:      []string{"", filepath.Join(t.TempDir(), "missing"), baseDir, userDir},
		Dispatcher:    disp,
		AmbientContextRetriever: func(context.Context) (string, error) {
			return "Ambient: sunny", nil
		},
		StreamClient: client,
		Now:          clock.Now,
	})
	require.NoError(t, err)

	l, err := pool.AcquireLease(t.Context(), "living-room")
	require.NoError(t, err)
	sink := &fakeSink{}
	res, err := l.Execute(t.Context(), &runner.TurnContext{
		Prompt:            "Hey there",
		ScopeInstructions: "Scope rule C",
		Sink:              sink,
	})
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.Equal(t, "direct-living-room", res.ConversationID)
	assert.Equal(t, "Hello world!", res.Response)
	assert.Equal(t, runner.AgyUsage{
		InputTokens:     100,
		OutputTokens:    5,
		ThinkingTokens:  0,
		CacheReadTokens: 20,
		TotalTokens:     105,
	}, res.Usage)
	assert.Equal(t, 1, sink.started)
	assert.Equal(t, 1, sink.thinking)
	assert.Equal(t, []string{"Hello ", "world!"}, sink.deltas)
	assert.Equal(t, res, sink.result)
	assert.Equal(t, 1, l.TurnCount())

	reqs := client.recorded()
	require.Len(t, reqs, 1)
	assert.Equal(t, "gemini-3.5-flash-lite", reqs[0].model)
	require.NotNil(t, reqs[0].cfg.ThinkingConfig)
	assert.Equal(t, genai.ThinkingLevelMinimal, reqs[0].cfg.ThinkingConfig.ThinkingLevel)
	require.NotNil(t, reqs[0].cfg.SystemInstruction)
	assert.Equal(t, "Common rule A\n\nUser common\n\nUser persona\n\nVoice rule B\n\nUser voice\n\nScope rule C\n\nAmbient: sunny", reqs[0].cfg.SystemInstruction.Parts[0].Text)
	require.Len(t, reqs[0].cfg.Tools, 1)
	require.Len(t, reqs[0].cfg.Tools[0].FunctionDeclarations, 1)
	assert.Equal(t, "get_weather", reqs[0].cfg.Tools[0].FunctionDeclarations[0].Name)
	assert.Equal(t, map[string]any{"type": "object"}, reqs[0].cfg.Tools[0].FunctionDeclarations[0].ParametersJsonSchema)
}

func TestPool_ExecuteMultiRoundToolCallsPreservesThoughtSignature(t *testing.T) {
	t.Parallel()

	sig := []byte{0x01, 0x02, 0xde, 0xad, 0xbe, 0xef}
	thoughtPart := &genai.Part{
		Text:             "planning tool call",
		Thought:          true,
		ThoughtSignature: []byte("thought-sig"),
	}
	fcPart := &genai.Part{
		FunctionCall: &genai.FunctionCall{
			ID:   "call-1",
			Name: "lookup_temp",
			Args: map[string]any{"room": "kitchen"},
		},
		ThoughtSignature: sig,
	}
	failCallPart := &genai.Part{
		FunctionCall: &genai.FunctionCall{
			ID:   "call-2",
			Name: "broken_tool",
		},
	}

	client := &fakeStreamClient{
		rounds: [][]streamChunk{
			{
				{
					resp: &genai.GenerateContentResponse{
						Candidates: []*genai.Candidate{{
							Content: &genai.Content{
								Role:  genai.RoleModel,
								Parts: []*genai.Part{thoughtPart, fcPart, failCallPart},
							},
						}},
						UsageMetadata: &genai.GenerateContentResponseUsageMetadata{
							PromptTokenCount:     50,
							CandidatesTokenCount: 10,
							TotalTokenCount:      60,
						},
					},
				},
			},
			{
				textChunk(genai.RoleModel, "It is 72 degrees.", &genai.GenerateContentResponseUsageMetadata{
					PromptTokenCount:     80,
					CandidatesTokenCount: 6,
					TotalTokenCount:      86,
				}),
			},
		},
	}
	disp := &fakeToolDispatcher{
		tools: []*sdkmcp.Tool{
			{Name: "lookup_temp"},
			{Name: "broken_tool"},
		},
		results: map[string]string{"lookup_temp": "72F"},
		errs:    map[string]error{"broken_tool": errors.New("sensor offline")},
	}
	pool, err := NewPool(PoolConfig{
		Model:        "gemini-3.5-flash-lite",
		Dispatcher:   disp,
		StreamClient: client,
		AmbientContextRetriever: func(context.Context) (string, error) {
			return "", errors.New("ambient timeout")
		},
	})
	require.NoError(t, err)

	l, err := pool.AcquireLease(t.Context(), "kitchen")
	require.NoError(t, err)
	sink := &fakeSink{}
	res, err := l.Execute(t.Context(), &runner.TurnContext{Prompt: "What's the temperature?", Sink: sink})
	require.NoError(t, err)
	assert.Equal(t, "It is 72 degrees.", res.Response)
	assert.Equal(t, runner.AgyUsage{
		InputTokens:  130,
		OutputTokens: 16,
		TotalTokens:  146,
	}, res.Usage)
	require.Len(t, sink.toolCalls, 2)
	require.Len(t, sink.toolCompleted, 2)
	assert.Equal(t, "ok", sink.toolCompleted[0].status)
	assert.Equal(t, "error", sink.toolCompleted[1].status)
	assert.Equal(t, "mcp", sink.toolCompleted[0].mcpServer)

	reqs := client.recorded()
	require.Len(t, reqs, 2)
	round2Contents := reqs[1].contents
	require.Len(t, round2Contents, 3)

	// Exact model content and ThoughtSignature bytes must be preserved verbatim.
	echoedModel := round2Contents[1]
	assert.Equal(t, genai.RoleModel, echoedModel.Role)
	require.Len(t, echoedModel.Parts, 3)
	assert.Same(t, thoughtPart, echoedModel.Parts[0])
	assert.Same(t, fcPart, echoedModel.Parts[1])
	assert.Equal(t, sig, echoedModel.Parts[1].ThoughtSignature)
	assert.Equal(t, []byte("thought-sig"), echoedModel.Parts[0].ThoughtSignature)

	// FunctionResponse turn must carry both tool outputs/errors with matching IDs.
	respTurn := round2Contents[2]
	assert.Equal(t, genai.RoleUser, respTurn.Role)
	require.Len(t, respTurn.Parts, 2)
	assert.Equal(t, "call-1", respTurn.Parts[0].FunctionResponse.ID)
	assert.Equal(t, "lookup_temp", respTurn.Parts[0].FunctionResponse.Name)
	assert.Equal(t, map[string]any{"output": "72F"}, respTurn.Parts[0].FunctionResponse.Response)
	assert.Equal(t, "call-2", respTurn.Parts[1].FunctionResponse.ID)
	assert.Equal(t, map[string]any{"error": "sensor offline"}, respTurn.Parts[1].FunctionResponse.Response)
}

func TestPool_ExecuteNilDispatcherToolCall(t *testing.T) {
	t.Parallel()

	client := &fakeStreamClient{
		rounds: [][]streamChunk{
			{{
				resp: &genai.GenerateContentResponse{
					Candidates: []*genai.Candidate{{
						Content: &genai.Content{
							Role:  genai.RoleModel,
							Parts: []*genai.Part{{FunctionCall: &genai.FunctionCall{ID: "c1", Name: "missing_disp"}}},
						},
					}},
				},
			}},
			{textChunk(genai.RoleModel, "Unavailable.", nil)},
		},
	}
	pool, err := NewPool(PoolConfig{
		Model:        "gemini-3.5-flash-lite",
		StreamClient: client,
	})
	require.NoError(t, err)

	l, err := pool.AcquireLease(t.Context(), "den")
	require.NoError(t, err)
	res, err := l.Execute(t.Context(), &runner.TurnContext{Prompt: "Use tool"})
	require.NoError(t, err)
	assert.Equal(t, "Unavailable.", res.Response)
	reqs := client.recorded()
	require.Len(t, reqs, 2)
	assert.Equal(t, map[string]any{"error": "no tool dispatcher configured"}, reqs[1].contents[2].Parts[0].FunctionResponse.Response)
}

func TestPool_ExecuteMaxToolRoundsGuard(t *testing.T) {
	t.Parallel()

	fcChunk := streamChunk{
		resp: &genai.GenerateContentResponse{
			Candidates: []*genai.Candidate{{
				Content: &genai.Content{
					Role:  genai.RoleModel,
					Parts: []*genai.Part{{FunctionCall: &genai.FunctionCall{ID: "c", Name: "loop_tool"}}},
				},
			}},
			UsageMetadata: &genai.GenerateContentResponseUsageMetadata{
				PromptTokenCount:     10,
				CandidatesTokenCount: 2,
				TotalTokenCount:      12,
			},
		},
	}
	client := &fakeStreamClient{rounds: [][]streamChunk{{fcChunk}, {fcChunk}}}
	disp := &fakeToolDispatcher{
		tools:   []*sdkmcp.Tool{{Name: "loop_tool"}},
		results: map[string]string{"loop_tool": "again"},
	}
	pool, err := NewPool(PoolConfig{
		Model:         "gemini-3.5-flash-lite",
		Dispatcher:    disp,
		StreamClient:  client,
		MaxToolRounds: 1,
	})
	require.NoError(t, err)

	l, err := pool.AcquireLease(t.Context(), "office")
	require.NoError(t, err)
	sink := &fakeSink{}
	_, err = l.Execute(t.Context(), &runner.TurnContext{Prompt: "loop", Sink: sink})
	require.ErrorContains(t, err, "exceeded max tool rounds (1)")
	usage, ok := runner.UsageFromError(err)
	require.True(t, ok)
	assert.Equal(t, 24, usage.TotalTokens)
	assert.Equal(t, err, sink.err)
}

func TestPool_HistoryWindowAndTTLExpiry(t *testing.T) {
	t.Parallel()

	clock := &fakeClock{now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	client := &fakeStreamClient{
		rounds: [][]streamChunk{
			{textChunk(genai.RoleModel, "reply-1", nil)},
			{textChunk(genai.RoleModel, "reply-2", nil)},
			{textChunk(genai.RoleModel, "reply-3", nil)},
			{textChunk(genai.RoleModel, "reply-4", nil)},
		},
	}
	pool, err := NewPool(PoolConfig{
		Model:           "gemini-3.5-flash-lite",
		StreamClient:    client,
		MaxHistoryTurns: 2,
		HistoryTTL:      5 * time.Minute,
		Now:             clock.Now,
	})
	require.NoError(t, err)

	l, err := pool.AcquireLease(t.Context(), "bedroom")
	require.NoError(t, err)

	_, err = l.Execute(t.Context(), &runner.TurnContext{Prompt: "msg-1"})
	require.NoError(t, err)
	clock.Advance(time.Minute)
	_, err = l.Execute(t.Context(), &runner.TurnContext{Prompt: "msg-2"})
	require.NoError(t, err)
	clock.Advance(time.Minute)
	_, err = l.Execute(t.Context(), &runner.TurnContext{Prompt: "msg-3"})
	require.NoError(t, err)
	assert.Equal(t, 2, l.TurnCount())

	// Third request must contain only the latest 2 history turns + current prompt.
	reqs := client.recorded()
	require.Len(t, reqs[2].contents, 5)
	assert.Equal(t, "msg-1", reqs[2].contents[0].Parts[0].Text)
	assert.Equal(t, "msg-2", reqs[2].contents[2].Parts[0].Text)
	assert.Equal(t, "msg-3", reqs[2].contents[4].Parts[0].Text)

	// Advance past TTL so all stored history expires.
	clock.Advance(10 * time.Minute)
	_, err = l.Execute(t.Context(), &runner.TurnContext{Prompt: "msg-4"})
	require.NoError(t, err)
	reqs = client.recorded()
	require.Len(t, reqs[3].contents, 1)
	assert.Equal(t, "msg-4", reqs[3].contents[0].Parts[0].Text)
}

func TestPool_UpdateModelAndThinkingLevel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		level     string
		wantLevel genai.ThinkingLevel
	}{
		{name: "empty defaults to minimal", level: "", wantLevel: genai.ThinkingLevelMinimal},
		{name: "low", level: " LOW ", wantLevel: genai.ThinkingLevelLow},
		{name: "medium", level: "medium", wantLevel: genai.ThinkingLevelMedium},
		{name: "high", level: "HIGH", wantLevel: genai.ThinkingLevelHigh},
		{name: "unknown defaults to minimal", level: "turbo", wantLevel: genai.ThinkingLevelMinimal},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client := &fakeStreamClient{
				rounds: [][]streamChunk{{textChunk(genai.RoleModel, "ok", nil)}},
			}
			pool, err := NewPool(PoolConfig{
				Model:        "model-a",
				StreamClient: client,
			})
			require.NoError(t, err)
			pool.UpdateModel(" model-b ")
			pool.UpdateThinkingLevel(tc.level)
			assert.Equal(t, "model-b", pool.Model())

			l, err := pool.AcquireLease(t.Context(), "hall")
			require.NoError(t, err)
			_, err = l.Execute(t.Context(), &runner.TurnContext{Prompt: "hi", Model: "stale-model"})
			require.NoError(t, err)

			reqs := client.recorded()
			require.Len(t, reqs, 1)
			assert.Equal(t, "model-b", reqs[0].model)
			assert.Equal(t, tc.wantLevel, reqs[0].cfg.ThinkingConfig.ThinkingLevel)
		})
	}
}

func TestPool_ExecuteErrorGuards(t *testing.T) {
	t.Parallel()

	var nilLease *lease
	_, err := nilLease.Execute(t.Context(), &runner.TurnContext{})
	require.ErrorContains(t, err, "uninitialized")

	pool, err := NewPool(PoolConfig{StreamClient: &fakeStreamClient{}})
	require.NoError(t, err)
	l, err := pool.AcquireLease(t.Context(), "patio")
	require.NoError(t, err)

	_, err = l.Execute(t.Context(), nil)
	require.ErrorContains(t, err, "turn context is required")

	_, err = l.Execute(t.Context(), &runner.TurnContext{Prompt: "hi"})
	require.ErrorContains(t, err, "model is required")

	ctxCanceled, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = l.Execute(ctxCanceled, &runner.TurnContext{Prompt: "hi", Model: "m1"})
	require.ErrorIs(t, err, context.Canceled)

	require.NoError(t, pool.Close())
	_, err = l.Execute(t.Context(), &runner.TurnContext{Prompt: "hi", Model: "m1"})
	require.ErrorContains(t, err, "pool is closed")
	assert.Equal(t, 0, l.TurnCount())
}

func TestPool_ExecuteStreamAndListToolsErrors(t *testing.T) {
	t.Parallel()

	// ListTools error path.
	disp := &fakeToolDispatcher{listErr: errors.New("discovery boom")}
	pool, err := NewPool(PoolConfig{
		Model:        "gemini-3.5-flash-lite",
		Dispatcher:   disp,
		StreamClient: &fakeStreamClient{},
	})
	require.NoError(t, err)
	l, err := pool.AcquireLease(t.Context(), "garage")
	require.NoError(t, err)
	sink := &fakeSink{}
	_, err = l.Execute(t.Context(), &runner.TurnContext{Prompt: "hi", Sink: sink})
	require.ErrorContains(t, err, "list MCP tools")
	assert.Equal(t, err, sink.err)

	// Stream failure carrying partial usage.
	streamClient := &fakeStreamClient{
		rounds: [][]streamChunk{{
			textChunk(genai.RoleModel, "partial", &genai.GenerateContentResponseUsageMetadata{
				PromptTokenCount:     15,
				CandidatesTokenCount: 3,
			}),
			{err: errors.New("upstream 503")},
		}},
	}
	pool2, err := NewPool(PoolConfig{Model: "m1", StreamClient: streamClient})
	require.NoError(t, err)
	l2, err := pool2.AcquireLease(t.Context(), "garage")
	require.NoError(t, err)
	sink2 := &fakeSink{}
	_, err = l2.Execute(t.Context(), &runner.TurnContext{Prompt: "hi", Sink: sink2})
	require.ErrorContains(t, err, "upstream 503")
	usage, ok := runner.UsageFromError(err)
	require.True(t, ok)
	assert.Equal(t, 18, usage.TotalTokens)
	assert.Equal(t, err, sink2.err)

	// Context cancellation returned directly from stream.
	cancelClient := &fakeStreamClient{rounds: [][]streamChunk{{{err: context.Canceled}}}}
	pool3, err := NewPool(PoolConfig{Model: "m1", StreamClient: cancelClient})
	require.NoError(t, err)
	l3, err := pool3.AcquireLease(t.Context(), "garage")
	require.NoError(t, err)
	_, err = l3.Execute(t.Context(), &runner.TurnContext{Prompt: "hi"})
	require.ErrorIs(t, err, context.Canceled)

	// Context cancellation triggered during tool execution aborts before next stream round.
	ctx, cancel := context.WithCancel(t.Context())
	toolDisp := &fakeToolDispatcher{
		tools:   []*sdkmcp.Tool{{Name: "slow"}},
		results: map[string]string{"slow": "done"},
		onExec:  cancel,
	}
	toolClient := &fakeStreamClient{
		rounds: [][]streamChunk{{
			{
				resp: &genai.GenerateContentResponse{
					Candidates: []*genai.Candidate{{
						Content: &genai.Content{
							Role:  genai.RoleModel,
							Parts: []*genai.Part{{FunctionCall: &genai.FunctionCall{ID: "c1", Name: "slow"}}},
						},
					}},
				},
			},
		}},
	}
	pool4, err := NewPool(PoolConfig{Model: "m1", Dispatcher: toolDisp, StreamClient: toolClient})
	require.NoError(t, err)
	l4, err := pool4.AcquireLease(ctx, "garage")
	require.NoError(t, err)
	_, err = l4.Execute(ctx, &runner.TurnContext{Prompt: "hi"})
	require.ErrorIs(t, err, context.Canceled)
	assert.Len(t, toolClient.recorded(), 1)
}
