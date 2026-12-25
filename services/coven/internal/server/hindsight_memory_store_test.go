package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/restatetest"
	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
)

type recordingRoundTripper struct {
	calls atomic.Int64
}

func (r *recordingRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	r.calls.Add(1)
	return nil, errors.New("unexpected transport call")
}

func TestResolveHindsightAssistantName(t *testing.T) {
	t.Parallel()
	cfg := hindsightResolvedConfig{
		AssistantName: "Atlas", SpeakerAliases: map[string]string{
			"bot-b": "Bravo",
			"bot-c": "Charlie",
		},
	}
	tests := []struct {
		name  string
		cfg   hindsightResolvedConfig
		agent string
		want  string
	}{
		{name: "empty agent uses AssistantName", cfg: cfg, agent: "", want: "Atlas"},
		{name: "whitespace agent uses AssistantName", cfg: cfg, agent: "   ", want: "Atlas"},
		{name: "default stack uses AssistantName when unaliased", cfg: cfg, agent: "aerial", want: "Atlas"},
		{name: "default stack uses alias when configured", cfg: hindsightResolvedConfig{HindsightConfig: config.HindsightConfig{AssistantName: "Atlas"}, SpeakerAliases: map[string]string{"aerial": "PrimaryBot"}}, agent: "AERIAL", want: "PrimaryBot"},
		{name: "aliased sibling resolves canonical name", cfg: cfg, agent: "  BOT-B  ", want: "Bravo"},
		{name: "unaliased sibling returns trimmed agent instead of AssistantName", cfg: cfg, agent: "  bot-d  ", want: "bot-d"},
		{name: "empty agent and AssistantName falls back to Assistant", cfg: hindsightResolvedConfig{HindsightConfig: config.HindsightConfig{}}, agent: "", want: "Assistant"},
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
	cfg := hindsightResolvedConfig{
		DefaultUserName: "Jordan Taylor",
		AssistantName:   "Atlas", SpeakerAliases: map[string]string{
			"bot-b": "Bravo",
		},
	}
	tests := []struct {
		name  string
		cfg   hindsightResolvedConfig
		agent string
		base  string
		want  string
	}{
		{name: "default stack anchors AssistantName", cfg: cfg, agent: "aerial", base: "Discord thread th-1", want: "Discord thread th-1 — identities: Jordan Taylor (the user), Atlas (the assistant)"},
		{name: "aliased sibling anchors canonical name", cfg: cfg, agent: "bot-b", base: "Discord thread th-2", want: "Discord thread th-2 — identities: Jordan Taylor (the user), Bravo (the assistant)"},
		{name: "unaliased sibling anchors agent name", cfg: cfg, agent: "bot-c", base: "Discord thread th-3", want: "Discord thread th-3 — identities: Jordan Taylor (the user), bot-c (the assistant)"},
		{name: "unaliased sibling without user or AssistantName still anchors agent", cfg: hindsightResolvedConfig{HindsightConfig: config.HindsightConfig{}}, agent: "bot-c", base: "Discord thread th-4", want: "Discord thread th-4 — identities: bot-c (the assistant)"},
		{name: "default stack with empty user and AssistantName preserves base", cfg: hindsightResolvedConfig{HindsightConfig: config.HindsightConfig{}}, agent: "aerial", base: "Discord thread th-5", want: "Discord thread th-5"},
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
	cfg := hindsightResolvedConfig{
		URL:             "http://hindsight.test:8888",
		BankID:          "shared-personal",
		DefaultUserName: "Owner",
		AssistantName:   "Atlas", SpeakerAliases: map[string]string{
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
		wantBankID     string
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
			wantBankID:     "shared-personal",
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
			wantBankID:     "shared-personal",
			wantDocID:      "memory_store:fact:42",
			wantUpdateKey:  true,
			wantContext:    "Explicit memory_store save — identities: Owner (the user), bot-c (the assistant)",
			wantTags:       []string{"source:memory_store", "agent:bot-c", "domain:personal"},
		},
		{
			name:           "engineering thread routes to engineering bank",
			action:         "inserted",
			factID:         55,
			factText:       "Deployments in this channel require race tests",
			sourceAgent:    "aerial",
			sourceThreadID: "th-eng-1",
			statusCode:     http.StatusAccepted,
			wantBankID:     "shared-engineering",
			wantDocID:      "memory_store:fact:55",
			wantUpdateKey:  false,
			wantContext:    "Explicit memory_store save in thread th-eng-1 — identities: Owner (the user), Atlas (the assistant)",
			wantTags:       []string{"source:memory_store", "agent:aerial", "domain:engineering"},
		},
		{
			name:           "restate error is swallowed without panic",
			action:         "inserted",
			factID:         77,
			factText:       "Durable preference fact for testing errors",
			sourceAgent:    "aerial",
			sourceThreadID: "",
			statusCode:     http.StatusInternalServerError,
			wantBankID:     "shared-personal",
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

			aliasStore := store.NewSQLStore(newTestDB(t))
			require.NoError(t, aliasStore.UpsertEntityGraph(t.Context(), store.EntityGraphUpdate{
				Entities: []store.EntityUpsertInput{{CanonicalName: "Bravo", Kind: "agent", Aliases: []string{"bot-b"}}},
			}))
			worker := NewWorker(WorkerConfig{
				Store:             aliasStore,
				Stack:             "aerial",
				RestateIngressURL: mockRestate.URL,
				HTTPClient:        mockRestate.Client(),
				Hindsight: config.HindsightConfig{
					Enabled:               true,
					URL:                   "http://hindsight.test:8888",
					BankID:                "shared-personal",
					EngineeringBankID:     "shared-engineering",
					EngineeringChannelIDs: []string{"th-eng-1"},
					DefaultUserName:       "Owner",
					AssistantName:         "Atlas",
				},
			})

			dispatchHindsightMemoryStoreRetain(t.Context(), worker, tc.factID, tc.action, tc.factText, tc.sourceAgent, tc.sourceThreadID)

			mu.Lock()
			defer mu.Unlock()
			require.Len(t, calls, 1)
			got := calls[0]
			assert.Equal(t, "/HindsightRetainService/Retain/send", got.path)
			assert.Equal(t, "http://hindsight.test:8888", got.body.BaseURL)
			assert.Equal(t, tc.wantBankID, got.body.BankID)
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
		{name: "reinforced action skipped", worker: NewWorker(WorkerConfig{RestateIngressURL: mockRestate.URL, HTTPClient: mockRestate.Client(), Hindsight: enabledCfg}), factID: 1, action: "reinforced", factText: "valid fact text"},
		{name: "non-positive fact id skipped", worker: NewWorker(WorkerConfig{RestateIngressURL: mockRestate.URL, HTTPClient: mockRestate.Client(), Hindsight: enabledCfg}), factID: 0, action: "inserted", factText: "valid fact text"},
		{name: "blank fact text skipped", worker: NewWorker(WorkerConfig{RestateIngressURL: mockRestate.URL, HTTPClient: mockRestate.Client(), Hindsight: enabledCfg}), factID: 1, action: "inserted", factText: "   "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dispatchHindsightMemoryStoreRetain(t.Context(), tc.worker, tc.factID, tc.action, tc.factText, "aerial", "")
		})
	}
}

func TestDispatchHindsightMemoryStoreRetain_EmptyIngressSkipsTransport(t *testing.T) {
	t.Parallel()
	rt := &recordingRoundTripper{}
	worker := NewWorker(WorkerConfig{
		HTTPClient: &http.Client{Transport: rt},
		Hindsight: config.HindsightConfig{
			Enabled: true,
			URL:     "http://hindsight.test:8888",
			BankID:  "shared-personal",
		},
	})
	dispatchHindsightMemoryStoreRetain(t.Context(), worker, 1, "inserted", "valid fact text", "aerial", "")
	assert.Zero(t, rt.calls.Load())
}

func TestDispatchHindsightMemoryStoreRetain_DynamicAliasesAndEnrichment(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	require.NoError(t, s.UpsertEntityGraph(t.Context(), store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{
			{CanonicalName: "Bravo", Kind: "agent", Aliases: []string{"bot-b"}},
			{CanonicalName: "Acme Corp", Kind: "org", Aliases: []string{"acme_hq"}},
		},
	}))

	var got HindsightRetainRequest
	mockRestate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.NoError(t, json.Unmarshal(raw, &got))
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"invocationId":"inv-dyn"}`))
	}))
	defer mockRestate.Close()

	worker := NewWorker(WorkerConfig{
		Store:             s,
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
	dispatchHindsightMemoryStoreRetain(t.Context(), worker, 88, "inserted", "Contact acme_hq for invoice questions", "bot-b", "th-inv")
	require.Len(t, got.Items, 1)
	assert.Equal(t, "Explicit memory_store save in thread th-inv — identities: Owner (the user), Bravo (the assistant) — aliases: acme_hq=Acme Corp", got.Items[0].Context)
	assert.Equal(t, []HindsightEntityInput{{Text: "Acme Corp", Type: "ORG"}}, got.Items[0].Entities)
}

type blockingAliasStore struct {
	store.Store
}

func (blockingAliasStore) ListEntityAliases(ctx context.Context) (map[string]string, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func (blockingAliasStore) MatchEntityRefs(ctx context.Context, _ string) ([]store.Entity, map[string]string, error) {
	<-ctx.Done()
	return nil, nil, ctx.Err()
}

func TestDispatchHindsightMemoryStoreRetain_SlowEnrichmentDoesNotExhaustSendTimeout(t *testing.T) {
	t.Parallel()
	var received atomic.Bool
	mockRestate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		received.Store(true)
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"invocationId":"inv-ok"}`))
	}))
	defer mockRestate.Close()

	worker := NewWorker(WorkerConfig{
		Store:             blockingAliasStore{},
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
	dispatchHindsightMemoryStoreRetainWithTimeouts(t.Context(), worker, 99, "inserted", "Still delivered", "aerial", "", 25*time.Millisecond, 2*time.Second)
	assert.True(t, received.Load())
}

func TestNewHindsightMemoryStoreHook_AsyncDispatch(t *testing.T) {
	t.Parallel()
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	done := make(chan HindsightRetainRequest, 1)

	mockRestate := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		var req HindsightRetainRequest
		assert.NoError(t, json.Unmarshal(raw, &req))
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"invocationId":"inv-async"}`))
		done <- req
	}))
	t.Cleanup(mockRestate.Close)
	t.Cleanup(unblock)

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
	hookReturned := make(chan struct{})
	go func() {
		hook(ctx, 99, "inserted", "Survives caller context cancel", "aerial", "th-99")
		close(hookReturned)
	}()

	select {
	case <-hookReturned:
	case <-time.After(2 * time.Second):
		require.Fail(t, "hook blocked while Restate ingress handler was still held open")
	}

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		require.Fail(t, "timed out waiting for async dispatch to reach Restate ingress")
	}

	unblock()

	select {
	case req := <-done:
		assert.Equal(t, "memory_store:fact:99", req.DocumentID)
		assert.Equal(t, hindsightSourceMemoryStore, req.Source)
	case <-time.After(5 * time.Second):
		require.Fail(t, "timed out waiting for async memory_store retain dispatch")
	}
}

func TestHindsightRetainService_MemoryStoreStaleGuard(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	s := store.NewSQLStore(db)
	currentID, err := s.InsertFact(t.Context(), "Current fact text", testEmbedding(1.0), "aerial")
	require.NoError(t, err)
	supersededID, err := s.InsertFact(t.Context(), "Newer updated fact text", testEmbedding(0.5), "aerial")
	require.NoError(t, err)

	tests := []struct {
		name      string
		source    string
		docID     string
		itemDocID string
		content   string
		wantCalls int
	}{
		{
			name:      "matching current fact is retained",
			source:    hindsightSourceMemoryStore,
			docID:     "memory_store:fact:1",
			content:   "Current fact text",
			wantCalls: 1,
		},
		{
			name:      "superseded fact is dropped",
			source:    hindsightSourceMemoryStore,
			docID:     "memory_store:fact:2",
			content:   "Old inserted fact text",
			wantCalls: 0,
		},
		{
			name:      "deleted fact is dropped via item document id fallback",
			source:    hindsightSourceMemoryStore,
			docID:     "",
			itemDocID: "memory_store:fact:999",
			content:   "Deleted fact text",
			wantCalls: 0,
		},
		{
			name:      "non-memory_store source bypasses guard even with parseable fact doc id",
			source:    hindsightSourceDiscord,
			docID:     "memory_store:fact:999",
			content:   "User: hi\nAtlas: hello",
			wantCalls: 1,
		},
		{
			name:      "non-numeric memory_store doc id bypasses guard",
			source:    hindsightSourceMemoryStore,
			docID:     "memory_store:fact:not-a-number",
			content:   "Unparsed document id",
			wantCalls: 1,
		},
	}
	require.Equal(t, int64(1), currentID)
	require.Equal(t, int64(2), supersededID)

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client := &stubHindsightClient{results: []HindsightRetainResult{{Kind: HindsightRetainOK, StatusCode: http.StatusOK}}}
			worker := NewWorker(WorkerConfig{
				Store:           s,
				HindsightClient: client,
				Hindsight:       config.HindsightConfig{Enabled: true, URL: "http://hindsight.test:8888", BankID: "shared-personal"},
			})
			itemDocID := tc.itemDocID
			if itemDocID == "" {
				itemDocID = tc.docID
			}
			req := HindsightRetainRequest{
				BaseURL:    "http://hindsight.test:8888",
				BankID:     "shared-personal",
				Source:     tc.source,
				DocumentID: tc.docID,
				Items:      []HindsightRetainItem{{Content: tc.content, DocumentID: itemDocID}},
			}
			h := restatetest.NewObjectHarness(t, "svc")
			require.NoError(t, NewHindsightRetainService(worker).Retain(h.ObjCtx, req))
			assert.Len(t, client.calls, tc.wantCalls)
		})
	}
}

func TestHindsightRetainService_MemoryStoreStaleGuard_DBErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		sabotageSQL  string
		closeDB      bool
		wantTermCode int
	}{
		{
			name:         "closed db stays retryable",
			closeDB:      true,
			wantTermCode: 0,
		},
		{
			name:         "missing table 42P01 stays retryable for rolling migrations",
			sabotageSQL:  sabotageFacts,
			wantTermCode: 0,
		},
		{
			name:         "deterministic SQLSTATE 22012 fails terminally",
			sabotageSQL:  `DROP TABLE facts CASCADE; CREATE VIEW facts AS SELECT 1::bigint AS id, 'x'::text AS fact_text, now() AS created_at, now() AS last_reinforced_at, 1 AS reinforce_count, ''::text AS source_agent, ''::text AS source_thread_id, NULL::bigint AS superseded_from_id WHERE 1 / 0 = 1`,
			wantTermCode: http.StatusBadRequest,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := newTestDB(t)
			s := store.NewSQLStore(db)
			if tc.sabotageSQL != "" {
				execSQL(t, db, tc.sabotageSQL)
			}
			if tc.closeDB {
				require.NoError(t, db.Close())
			}
			client := &stubHindsightClient{}
			worker := NewWorker(WorkerConfig{
				Store:           s,
				HindsightClient: client,
				Hindsight:       config.HindsightConfig{Enabled: true, URL: "http://hindsight.test:8888", BankID: "shared-personal"},
			})
			req := HindsightRetainRequest{
				BaseURL:    "http://hindsight.test:8888",
				BankID:     "shared-personal",
				Source:     hindsightSourceMemoryStore,
				DocumentID: "memory_store:fact:1",
				Items:      []HindsightRetainItem{{Content: "Fact text", DocumentID: "memory_store:fact:1"}},
			}
			h := restatetest.NewObjectHarness(t, "svc")
			err := NewHindsightRetainService(worker).Retain(h.ObjCtx, req)
			require.Error(t, err)
			assert.Equal(t, tc.wantTermCode, restatetest.TerminalCode(err), "err=%v", err)
			assert.Empty(t, client.calls)
		})
	}
}

func TestMetrics_MemoryStoreSourcePreInitialized(t *testing.T) {
	t.Parallel()
	families, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)
	found := false
	for _, mf := range families {
		if mf.GetName() != "coven_hindsight_retain_total" {
			continue
		}
		for _, m := range mf.GetMetric() {
			var src, status string
			for _, lp := range m.GetLabel() {
				switch lp.GetName() {
				case "source":
					src = lp.GetValue()
				case "status":
					status = lp.GetValue()
				}
			}
			if src == hindsightSourceMemoryStore && status == hindsightStatusRateLimited {
				found = true
			}
		}
	}
	assert.True(t, found, "expected coven_hindsight_retain_total series for source=memory_store,status=rate_limited to be pre-initialized")
}

func TestServer_HandleFacts_HindsightCutover(t *testing.T) {
	t.Parallel()
	stub := &stubHindsightClient{
		listResp: HindsightListMemoriesResponse{
			Items: []HindsightMemoryItem{
				{
					ID:         "obs-http-1",
					Text:       "Prefers oat milk lattes",
					Type:       "observation",
					CreatedAt:  "2026-06-05T08:00:00Z",
					DocumentID: "discord:aerial:th-latte",
					Tags:       []string{"agent:aerial"},
				},
			},
			Total: 9,
		},
	}
	h := NewToolHandler(&config.Config{
		Stack: "aerial",
		Hindsight: config.HindsightConfig{
			Enabled: true,
			URL:     "http://hindsight.test:8888",
			BankID:  "aerial",
		},
	}, nil, nil)
	h.SetHindsightClient(stub)
	srv := NewServer(h, nil)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/facts?q=latte&limit=5&offset=2", http.NoBody)
	srv.Routes().ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "body=%s", rec.Body.String())

	var payload struct {
		Total  int `json:"total"`
		Limit  int `json:"limit"`
		Offset int `json:"offset"`
		Facts  []struct {
			ID        int64  `json:"id"`
			FactText  string `json:"fact_text"`
			CreatedAt string `json:"created_at"`
		} `json:"facts"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
	assert.Equal(t, 9, payload.Total)
	assert.Equal(t, 5, payload.Limit)
	assert.Equal(t, 2, payload.Offset)
	require.Len(t, payload.Facts, 1)
	assert.Equal(t, stableHindsightFactID("obs-http-1", "Prefers oat milk lattes"), payload.Facts[0].ID)
	assert.Equal(t, "Prefers oat milk lattes", payload.Facts[0].FactText)
	assert.Equal(t, "2026-06-05T08:00:00Z", payload.Facts[0].CreatedAt)

	stub.listErr = errors.New("hindsight down")
	recErr := httptest.NewRecorder()
	reqErr := httptest.NewRequest(http.MethodGet, "/facts?limit=5", http.NoBody)
	srv.Routes().ServeHTTP(recErr, reqErr)
	require.Equal(t, http.StatusInternalServerError, recErr.Code)
}

func TestServer_HandleMetrics_HindsightStatsBoundedAndCached(t *testing.T) {
	// Not t.Parallel(): asserts exact value of the process-global coven_facts_total gauge.
	stub := &stubHindsightClient{
		statsResp: HindsightBankStats{
			BankID:          "aerial",
			TotalNodes:      100,
			NodesByFactType: map[string]int{"observation": 37, "world": 63},
		},
	}
	h := NewToolHandler(&config.Config{
		Stack: "aerial",
		Hindsight: config.HindsightConfig{
			Enabled: true,
			URL:     "http://hindsight.test:8888",
			BankID:  "aerial",
		},
	}, nil, nil)
	h.SetHindsightClient(stub)
	srv := NewServer(h, nil)

	rec1 := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/metrics", http.NoBody))
	require.Equal(t, http.StatusOK, rec1.Code)
	assert.Contains(t, rec1.Body.String(), "coven_facts_total 37")
	assert.Empty(t, stub.listCalls, "/metrics must not invoke memories/list")

	// Second immediate scrape must reuse the cached gauge instead of re-querying Stats.
	stub.statsResp = HindsightBankStats{
		BankID:          "aerial",
		TotalNodes:      200,
		NodesByFactType: map[string]int{"observation": 99, "world": 101},
	}
	rec2 := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/metrics", http.NoBody))
	require.Equal(t, http.StatusOK, rec2.Code)
	assert.Contains(t, rec2.Body.String(), "coven_facts_total 37")
	assert.Equal(t, 1, stub.statsCalls)
}
