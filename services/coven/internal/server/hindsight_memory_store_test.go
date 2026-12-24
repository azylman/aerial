package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
)

func TestResolveHindsightAssistantName(t *testing.T) {
	t.Parallel()
	cfg := config.HindsightConfig{
		AssistantName: "Atlas",
		SpeakerAliases: map[string]string{
			"bot-b": "Bravo",
			"bot-c": "Charlie",
		},
	}
	tests := []struct {
		name  string
		cfg   config.HindsightConfig
		agent string
		want  string
	}{
		{name: "empty agent uses AssistantName", cfg: cfg, agent: "", want: "Atlas"},
		{name: "whitespace agent uses AssistantName", cfg: cfg, agent: "   ", want: "Atlas"},
		{name: "default stack uses AssistantName when unaliased", cfg: cfg, agent: "aerial", want: "Atlas"},
		{name: "default stack uses alias when configured", cfg: config.HindsightConfig{AssistantName: "Atlas", SpeakerAliases: map[string]string{"aerial": "PrimaryBot"}}, agent: "AERIAL", want: "PrimaryBot"},
		{name: "aliased sibling resolves canonical name", cfg: cfg, agent: "  BOT-B  ", want: "Bravo"},
		{name: "unaliased sibling returns trimmed agent instead of AssistantName", cfg: cfg, agent: "  bot-d  ", want: "bot-d"},
		{name: "empty agent and AssistantName falls back to Assistant", cfg: config.HindsightConfig{}, agent: "", want: "Assistant"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, resolveHindsightAssistantName(tc.cfg, tc.agent))
		})
	}
}

func TestWithHindsightSpeakerContextForAgent(t *testing.T) {
	t.Parallel()
	cfg := config.HindsightConfig{
		DefaultUserName: "Jordan Taylor",
		AssistantName:   "Atlas",
		SpeakerAliases: map[string]string{
			"bot-b": "Bravo",
		},
	}
	tests := []struct {
		name  string
		cfg   config.HindsightConfig
		agent string
		base  string
		want  string
	}{
		{name: "default stack anchors AssistantName", cfg: cfg, agent: "aerial", base: "Discord thread th-1", want: "Discord thread th-1 — identities: Jordan Taylor (the user), Atlas (the assistant)"},
		{name: "aliased sibling anchors canonical name", cfg: cfg, agent: "bot-b", base: "Discord thread th-2", want: "Discord thread th-2 — identities: Jordan Taylor (the user), Bravo (the assistant)"},
		{name: "unaliased sibling anchors agent name", cfg: cfg, agent: "bot-c", base: "Discord thread th-3", want: "Discord thread th-3 — identities: Jordan Taylor (the user), bot-c (the assistant)"},
		{name: "unaliased sibling without user or AssistantName still anchors agent", cfg: config.HindsightConfig{}, agent: "bot-c", base: "Discord thread th-4", want: "Discord thread th-4 — identities: bot-c (the assistant)"},
		{name: "default stack with empty user and AssistantName preserves base", cfg: config.HindsightConfig{}, agent: "aerial", base: "Discord thread th-5", want: "Discord thread th-5"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, withHindsightSpeakerContextForAgent(tc.cfg, tc.agent, tc.base))
		})
	}
}

func TestBuildHindsightDiscordBatch_SiblingAttribution(t *testing.T) {
	t.Parallel()
	cfg := config.HindsightConfig{
		URL:             "http://hindsight.test:8888",
		BankID:          "shared-personal",
		DefaultUserName: "Owner",
		AssistantName:   "Atlas",
		SpeakerAliases: map[string]string{
			"bot-b": "Bravo",
		},
	}
	turns := []store.Message{
		{RowID: 10, ChannelID: "ch-1", Content: "status?", ResponseText: "all green"},
	}
	tests := []struct {
		name        string
		agent       string
		wantDocID   string
		wantContent string
		wantContext string
	}{
		{
			name:        "aliased sibling uses canonical alias",
			agent:       "bot-b",
			wantDocID:   "discord:bot-b:th-1:10-10",
			wantContent: "Owner: status?\nBravo: all green",
			wantContext: "Discord thread th-1 in channel ch-1 — identities: Owner (the user), Bravo (the assistant)",
		},
		{
			name:        "unaliased sibling uses agent slug",
			agent:       "bot-c",
			wantDocID:   "discord:bot-c:th-1:10-10",
			wantContent: "Owner: status?\nbot-c: all green",
			wantContext: "Discord thread th-1 in channel ch-1 — identities: Owner (the user), bot-c (the assistant)",
		},
		{
			name:        "default stack uses AssistantName",
			agent:       "aerial",
			wantDocID:   "discord:aerial:th-1:10-10",
			wantContent: "Owner: status?\nAtlas: all green",
			wantContext: "Discord thread th-1 in channel ch-1 — identities: Owner (the user), Atlas (the assistant)",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			batch := buildHindsightDiscordBatch(cfg, tc.agent, "th-1", turns, 50)
			require.Len(t, batch.RetainReq.Items, 1)
			assert.Equal(t, tc.wantDocID, batch.RetainReq.DocumentID)
			assert.Equal(t, tc.wantContent, batch.RetainReq.Items[0].Content)
			assert.Equal(t, tc.wantContext, batch.RetainReq.Items[0].Context)
		})
	}
}

func TestDispatchHindsightMemoryStoreRetain(t *testing.T) {
	t.Parallel()
	type capturedCall struct {
		path           string
		idempotencyKey string
		body           HindsightRetainRequest
	}
	tests := []struct {
		name           string
		action         string
		factID         int64
		factText       string
		sourceAgent    string
		sourceThreadID string
		statusCode     int
		wantDocID      string
		wantUpdateKey  bool
		wantContext    string
		wantTags       []string
	}{
		{
			name:           "inserted fact with thread and aliased sibling",
			action:         "inserted",
			factID:         42,
			factText:       "Prefers dark roast coffee in the morning",
			sourceAgent:    "bot-b",
			sourceThreadID: "th-coffee",
			statusCode:     http.StatusAccepted,
			wantDocID:      "memory_store:fact:42",
			wantUpdateKey:  false,
			wantContext:    "Explicit memory_store save in thread th-coffee — identities: Owner (the user), Bravo (the assistant)",
			wantTags:       []string{"source:memory_store", "agent:bot-b", "domain:personal"},
		},
		{
			name:           "updated fact without thread uses distinct send key",
			action:         "updated",
			factID:         42,
			factText:       "Prefers oolong tea in the morning",
			sourceAgent:    "bot-c",
			sourceThreadID: "   ",
			statusCode:     http.StatusAccepted,
			wantDocID:      "memory_store:fact:42",
			wantUpdateKey:  true,
			wantContext:    "Explicit memory_store save — identities: Owner (the user), bot-c (the assistant)",
			wantTags:       []string{"source:memory_store", "agent:bot-c", "domain:personal"},
		},
		{
			name:           "restate error is swallowed without panic",
			action:         "inserted",
			factID:         77,
			factText:       "Durable preference fact for testing errors",
			sourceAgent:    "aerial",
			sourceThreadID: "",
			statusCode:     http.StatusInternalServerError,
			wantDocID:      "memory_store:fact:77",
			wantUpdateKey:  false,
			wantContext:    "Explicit memory_store save — identities: Owner (the user), Atlas (the assistant)",
			wantTags:       []string{"source:memory_store", "agent:aerial", "domain:personal"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			var calls []capturedCall
			mockRestate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				raw, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				var req HindsightRetainRequest
				assert.NoError(t, json.Unmarshal(raw, &req))
				mu.Lock()
				calls = append(calls, capturedCall{
					path:           r.URL.Path,
					idempotencyKey: r.Header.Get("Idempotency-Key"),
					body:           req,
				})
				mu.Unlock()
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(`{"invocationId":"inv-1"}`))
			}))
			defer mockRestate.Close()

			worker := NewWorker(WorkerConfig{
				Stack:             "aerial",
				RestateIngressURL: mockRestate.URL,
				HTTPClient:        mockRestate.Client(),
				Hindsight: config.HindsightConfig{
					Enabled:         true,
					URL:             "http://hindsight.test:8888",
					BankID:          "shared-personal",
					DefaultUserName: "Owner",
					AssistantName:   "Atlas",
					SpeakerAliases: map[string]string{
						"bot-b": "Bravo",
					},
				},
			})

			dispatchHindsightMemoryStoreRetain(t.Context(), worker, tc.factID, tc.action, tc.factText, tc.sourceAgent, tc.sourceThreadID)

			mu.Lock()
			defer mu.Unlock()
			require.Len(t, calls, 1)
			got := calls[0]
			assert.Equal(t, "/HindsightRetainService/Retain/send", got.path)
			assert.Equal(t, "http://hindsight.test:8888", got.body.BaseURL)
			assert.Equal(t, "shared-personal", got.body.BankID)
			assert.Equal(t, hindsightSourceMemoryStore, got.body.Source)
			assert.Equal(t, tc.wantDocID, got.body.DocumentID)
			if tc.wantUpdateKey {
				assert.True(t, strings.HasPrefix(got.body.SendKeyBase, tc.wantDocID+":u:"), "sendKeyBase=%q", got.body.SendKeyBase)
				assert.NotEqual(t, tc.wantDocID, got.body.SendKeyBase)
			} else {
				assert.Equal(t, tc.wantDocID, got.body.SendKeyBase)
			}
			assert.Equal(t, got.body.SendKeyBase, got.body.IdempotencyKey)
			assert.Equal(t, "hindsight:retain:"+got.body.SendKeyBase+":a0", got.idempotencyKey)
			require.Len(t, got.body.Items, 1)
			item := got.body.Items[0]
			assert.Equal(t, tc.factText, item.Content)
			assert.Equal(t, tc.wantDocID, item.DocumentID)
			assert.Equal(t, tc.wantContext, item.Context)
			assert.Equal(t, tc.wantTags, item.Tags)
			_, err := time.Parse(time.RFC3339, item.Timestamp)
			assert.NoError(t, err)
		})
	}
}

func TestDispatchHindsightMemoryStoreRetain_NoOps(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var hitCount int
	mockRestate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		hitCount++
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(mockRestate.Close)
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		assert.Zero(t, hitCount)
	})

	enabledCfg := config.HindsightConfig{
		Enabled: true,
		URL:     "http://hindsight.test:8888",
		BankID:  "shared-personal",
	}
	tests := []struct {
		name     string
		worker   *Worker
		factID   int64
		action   string
		factText string
	}{
		{name: "nil worker", worker: nil, factID: 1, action: "inserted", factText: "valid fact text"},
		{name: "disabled config", worker: NewWorker(WorkerConfig{RestateIngressURL: mockRestate.URL, HTTPClient: mockRestate.Client(), Hindsight: config.HindsightConfig{Enabled: false, URL: "http://hindsight.test:8888", BankID: "b"}}), factID: 1, action: "inserted", factText: "valid fact text"},
		{name: "empty hindsight url", worker: NewWorker(WorkerConfig{RestateIngressURL: mockRestate.URL, HTTPClient: mockRestate.Client(), Hindsight: config.HindsightConfig{Enabled: true, BankID: "b"}}), factID: 1, action: "inserted", factText: "valid fact text"},
		{name: "empty bank id", worker: NewWorker(WorkerConfig{RestateIngressURL: mockRestate.URL, HTTPClient: mockRestate.Client(), Hindsight: config.HindsightConfig{Enabled: true, URL: "http://hindsight.test:8888"}}), factID: 1, action: "inserted", factText: "valid fact text"},
		{name: "empty restate ingress url", worker: NewWorker(WorkerConfig{HTTPClient: mockRestate.Client(), Hindsight: enabledCfg}), factID: 1, action: "inserted", factText: "valid fact text"},
		{name: "reinforced action skipped", worker: NewWorker(WorkerConfig{RestateIngressURL: mockRestate.URL, HTTPClient: mockRestate.Client(), Hindsight: enabledCfg}), factID: 1, action: "reinforced", factText: "valid fact text"},
		{name: "non-positive fact id skipped", worker: NewWorker(WorkerConfig{RestateIngressURL: mockRestate.URL, HTTPClient: mockRestate.Client(), Hindsight: enabledCfg}), factID: 0, action: "inserted", factText: "valid fact text"},
		{name: "blank fact text skipped", worker: NewWorker(WorkerConfig{RestateIngressURL: mockRestate.URL, HTTPClient: mockRestate.Client(), Hindsight: enabledCfg}), factID: 1, action: "inserted", factText: "   "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dispatchHindsightMemoryStoreRetain(t.Context(), tc.worker, tc.factID, tc.action, tc.factText, "aerial", "")
			hook := newHindsightMemoryStoreHook(tc.worker)
			hook(t.Context(), tc.factID, tc.action, tc.factText, "aerial", "")
		})
	}
}

func TestNewHindsightMemoryStoreHook_AsyncDispatch(t *testing.T) {
	t.Parallel()
	done := make(chan HindsightRetainRequest, 1)
	mockRestate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		var req HindsightRetainRequest
		assert.NoError(t, json.Unmarshal(raw, &req))
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"invocationId":"inv-async"}`))
		done <- req
	}))
	defer mockRestate.Close()

	worker := NewWorker(WorkerConfig{
		Stack:             "aerial",
		RestateIngressURL: mockRestate.URL,
		HTTPClient:        mockRestate.Client(),
		Hindsight: config.HindsightConfig{
			Enabled:         true,
			URL:             "http://hindsight.test:8888",
			BankID:          "shared-personal",
			DefaultUserName: "Owner",
			AssistantName:   "Atlas",
		},
	})

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	hook := newHindsightMemoryStoreHook(worker)
	hook(ctx, 99, "inserted", "Survives caller context cancel", "aerial", "th-99")

	select {
	case req := <-done:
		assert.Equal(t, "memory_store:fact:99", req.DocumentID)
		assert.Equal(t, hindsightSourceMemoryStore, req.Source)
	case <-time.After(5 * time.Second):
		require.Fail(t, "timed out waiting for async memory_store retain dispatch")
	}
}
