package queue

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/metrics"
)

func newTestAppConfigWithCovenURL(covenURL string) *config.Config {
	return config.NewFromData(&config.ConfigData{CovenURL: covenURL})
}

func newTestAppConfigWithCoven(covenURL string, excludeEntities []string) *config.Config {
	return config.NewFromData(&config.ConfigData{
		CovenURL:                    covenURL,
		RelationshipExcludeEntities: excludeEntities,
	})
}

func assertRelationshipSpan(t *testing.T, spans []sdktrace.ReadOnlySpan, wantEntities, wantChars int) {
	t.Helper()
	for _, s := range spans {
		if s.Name() != spanPromptRelationshipContext {
			continue
		}
		attrs := make(map[attribute.Key]attribute.Value)
		for _, a := range s.Attributes() {
			attrs[a.Key] = a.Value
		}
		assert.Equal(t, attribute.IntValue(wantEntities), attrs[attrPromptRelationshipEntities])
		assert.Equal(t, attribute.IntValue(wantChars), attrs[attrPromptRelationshipChars])
		return
	}
	assert.Failf(t, "missing span", "expected %s span to be recorded", spanPromptRelationshipContext)
}

type relationshipContextCase struct {
	name                string
	burst               []db.Message
	excludeEntities     []string
	statusCode          int
	responseBody        string
	disableCovenURL     bool
	wantErr             bool
	wantErrContains     string
	wantCalled          bool
	wantMatchText       string
	wantMemoryQueryText *string
	wantExcludeEntities []string
	wantContains        []string
	wantExcludes        []string
	wantEntityCount     int
	wantContextChars    int
}

func runRelationshipContextCase(t *testing.T, tc relationshipContextCase) {
	t.Helper()

	var called atomic.Bool
	var gotMethod, gotPath, gotText string
	var gotMemoryQueryText *string
	var gotIncludeMemory bool
	var gotExcludeEntities []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/alignment/active" {
			w.WriteHeader(http.StatusOK)
			_, writeErr := io.WriteString(w, `{"agent":"","synthesis":"","open_repairs":[]}`)
			assert.NoError(t, writeErr)
			return
		}
		called.Store(true)
		gotMethod = r.Method
		gotPath = r.URL.Path
		body, readErr := io.ReadAll(r.Body)
		assert.NoError(t, readErr)
		var req covenEntityMatchRequest
		assert.NoError(t, json.Unmarshal(body, &req))
		gotText = req.Text
		gotMemoryQueryText = req.MemoryQueryText
		gotIncludeMemory = req.IncludeMemory
		gotExcludeEntities = req.ExcludeEntities
		w.WriteHeader(tc.statusCode)
		_, writeErr := io.WriteString(w, tc.responseBody)
		assert.NoError(t, writeErr)
	}))
	t.Cleanup(srv.Close)

	covenURL := srv.URL
	if tc.disableCovenURL {
		covenURL = ""
	}
	appCfg := newTestAppConfigWithCoven(covenURL, tc.excludeEntities)

	sr := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sr))
	t.Cleanup(func() {
		assert.NoError(t, tp.Shutdown(context.Background()))
	})

	pool := &WorkerPool{
		appCfg: appCfg,
		cfg: WorkerPoolConfig{
			EriHTTPClient:  srv.Client(),
			TracerProvider: tp,
		},
	}
	te := &turnExecution{
		pool:          pool,
		threadID:      "thread-rel-1",
		effectiveName: "general",
		burst:         tc.burst,
	}

	ctx, root := tp.Tracer("test").Start(context.Background(), spanPrompt)
	err := te.buildTurnPrompt(ctx)
	root.End()

	assert.Equal(t, tc.wantCalled, called.Load())
	if tc.wantCalled {
		assert.Equal(t, http.MethodPost, gotMethod)
		assert.Equal(t, "/entities/match", gotPath)
		assert.Equal(t, tc.wantMatchText, gotText)
		if tc.wantMemoryQueryText != nil {
			require.NotNil(t, gotMemoryQueryText)
			assert.Equal(t, *tc.wantMemoryQueryText, *gotMemoryQueryText)
		}
		assert.True(t, gotIncludeMemory)
		assert.Equal(t, tc.wantExcludeEntities, gotExcludeEntities)
	}

	if tc.wantErr {
		require.Error(t, err)
		assert.ErrorContains(t, err, tc.wantErrContains)
		assert.Empty(t, te.turnPrompt)
		return
	}

	require.NoError(t, err)
	for _, sub := range tc.wantContains {
		assert.Contains(t, te.turnPrompt, sub)
	}
	for _, sub := range tc.wantExcludes {
		assert.NotContains(t, te.turnPrompt, sub)
	}
	if tc.wantCalled {
		assertRelationshipSpan(t, sr.Ended(), tc.wantEntityCount, tc.wantContextChars)
	}
}

func TestBuildTurnPrompt_RelationshipContext(t *testing.T) {
	t.Parallel()

	tests := []relationshipContextCase{
		{
			name:             "matching entities inject RELATIONSHIP_CONTEXT and span attributes",
			burst:            []db.Message{{Content: "tell Sam about the release"}},
			statusCode:       http.StatusOK,
			responseBody:     `{"entities":[{"id":1,"canonical_name":"Sam","kind":"person","summary":"Release lead"}],"context":"Sam (person): Release lead"}`,
			wantCalled:       true,
			wantMatchText:    "tell Sam about the release",
			wantContains:     []string{"<RELATIONSHIP_CONTEXT>", "Sam (person): Release lead", "</RELATIONSHIP_CONTEXT>", "tell Sam about the release"},
			wantEntityCount:  1,
			wantContextChars: len("Sam (person): Release lead"),
		},
		{
			name:             "matching entities and memory inject both RELATIONSHIP_CONTEXT and retrieved_memory",
			burst:            []db.Message{{Content: "ask Sam about matcha"}},
			statusCode:       http.StatusOK,
			responseBody:     `{"entities":[{"id":1,"canonical_name":"Sam","kind":"person","summary":"Release lead"}],"context":"Sam (person): Release lead","memory_context":"- [id:7] Prefers iced matcha","memory_count":1}`,
			wantCalled:       true,
			wantMatchText:    "ask Sam about matcha",
			wantContains:     []string{"<retrieved_memory>", "- [id:7] Prefers iced matcha", "</retrieved_memory>", "<RELATIONSHIP_CONTEXT>", "Sam (person): Release lead", "</RELATIONSHIP_CONTEXT>", "ask Sam about matcha"},
			wantEntityCount:  1,
			wantContextChars: len("Sam (person): Release lead"),
		},
		{
			name:             "memory without entities injects retrieved_memory only",
			burst:            []db.Message{{Content: "what tea do I like?"}},
			statusCode:       http.StatusOK,
			responseBody:     `{"entities":[],"context":"","memory_context":"- [id:9] Drinks sencha","memory_count":1}`,
			wantCalled:       true,
			wantMatchText:    "what tea do I like?",
			wantContains:     []string{"<retrieved_memory>", "- [id:9] Drinks sencha", "</retrieved_memory>", "what tea do I like?"},
			wantExcludes:     []string{"<RELATIONSHIP_CONTEXT>"},
			wantEntityCount:  0,
			wantContextChars: 0,
		},
		{
			name:             "zero matches succeed with zero extra prompt tokens",
			burst:            []db.Message{{Content: "what is the weather?"}},
			statusCode:       http.StatusOK,
			responseBody:     `{"entities":[],"context":""}`,
			wantCalled:       true,
			wantMatchText:    "what is the weather?",
			wantContains:     []string{"what is the weather?"},
			wantExcludes:     []string{"<RELATIONSHIP_CONTEXT>"},
			wantEntityCount:  0,
			wantContextChars: 0,
		},
		{
			name:            "empty CovenURL bypasses coven lookup",
			burst:           []db.Message{{Content: "hello world"}},
			disableCovenURL: true,
			wantCalled:      false,
			wantContains:    []string{"hello world"},
			wantExcludes:    []string{"<RELATIONSHIP_CONTEXT>"},
		},
		{
			name:         "empty burst bypasses coven lookup",
			burst:        []db.Message{{Content: "   "}},
			statusCode:   http.StatusOK,
			responseBody: `{"entities":[],"context":""}`,
			wantCalled:   false,
			wantExcludes: []string{"<RELATIONSHIP_CONTEXT>"},
		},
		{
			name:         "display name only burst bypasses coven lookup",
			burst:        []db.Message{{AuthorGlobalName: "Spoofed Household Member", Content: "   "}},
			statusCode:   http.StatusOK,
			responseBody: `{"entities":[],"context":""}`,
			wantCalled:   false,
			wantExcludes: []string{"<RELATIONSHIP_CONTEXT>"},
		},
		{
			name:                "speaker username only triggers coven lookup with empty memory query",
			burst:               []db.Message{{AuthorName: "peer_bot", Content: "   "}},
			statusCode:          http.StatusOK,
			responseBody:        `{"entities":[{"id":2,"canonical_name":"Peer","kind":"agent","summary":"Teammate bot"}],"context":"Peer (agent): Teammate bot"}`,
			wantCalled:          true,
			wantMatchText:       "peer_bot",
			wantMemoryQueryText: new(""),
			wantContains:        []string{"<RELATIONSHIP_CONTEXT>", "Peer (agent): Teammate bot", "</RELATIONSHIP_CONTEXT>"},
			wantEntityCount:     1,
			wantContextChars:    len("Peer (agent): Teammate bot"),
		},
		{
			name:                "forwards configured exclude_entities in coven match request",
			burst:               []db.Message{{Content: "ping Sam"}},
			excludeEntities:     []string{"principal", "assistant"},
			statusCode:          http.StatusOK,
			responseBody:        `{"entities":[{"id":1,"canonical_name":"Sam","kind":"person","summary":"Release lead"}],"context":"Sam (person): Release lead"}`,
			wantCalled:          true,
			wantMatchText:       "ping Sam",
			wantExcludeEntities: []string{"principal", "assistant"},
			wantContains:        []string{"<RELATIONSHIP_CONTEXT>", "Sam (person): Release lead", "</RELATIONSHIP_CONTEXT>"},
			wantEntityCount:     1,
			wantContextChars:    len("Sam (person): Release lead"),
		},
		{
			name:         "reply target author only burst bypasses coven lookup",
			burst:        []db.Message{{ReplyingToAuthor: "teammate", Content: "   "}},
			statusCode:   http.StatusOK,
			responseBody: `{"entities":[],"context":""}`,
			wantCalled:   false,
			wantExcludes: []string{"<RELATIONSHIP_CONTEXT>"},
		},
		{
			name:            "HTTP 500 fails closed",
			burst:           []db.Message{{Content: "ping Sam"}},
			statusCode:      http.StatusInternalServerError,
			responseBody:    `{"error":"database down"}`,
			wantCalled:      true,
			wantMatchText:   "ping Sam",
			wantErr:         true,
			wantErrContains: "returned status 500",
		},
		{
			name:            "HTTP 400 fails closed",
			burst:           []db.Message{{Content: "ping Sam"}},
			statusCode:      http.StatusBadRequest,
			responseBody:    `{"error":"bad request"}`,
			wantCalled:      true,
			wantMatchText:   "ping Sam",
			wantErr:         true,
			wantErrContains: "returned status 400",
		},
		{
			name:            "invalid JSON fails closed",
			burst:           []db.Message{{Content: "ping Sam"}},
			statusCode:      http.StatusOK,
			responseBody:    `{"entities": [broken`,
			wantCalled:      true,
			wantMatchText:   "ping Sam",
			wantErr:         true,
			wantErrContains: "decode coven entity match response",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runRelationshipContextCase(t, tc)
		})
	}
}

func TestBuildTurnPrompt_RelationshipContext_AuthorExcludedFromMemoryQuery(t *testing.T) {
	t.Parallel()
	runRelationshipContextCase(t, relationshipContextCase{
		name:                "long author name stays in text while memory query uses content only",
		burst:               []db.Message{{AuthorName: "alexander_h", Content: "yeah do it"}},
		statusCode:          http.StatusOK,
		responseBody:        `{"entities":[],"context":""}`,
		wantCalled:          true,
		wantMatchText:       "alexander_h\nyeah do it",
		wantMemoryQueryText: new("yeah do it"),
		wantContains:        []string{"yeah do it"},
	})
}

func TestBuildTurnPrompt_PromptContextExcludedFromCovenMatch(t *testing.T) {
	t.Parallel()
	runRelationshipContextCase(t, relationshipContextCase{
		name:             "prompt context is preserved in turn prompt while omitted from coven match",
		burst:            []db.Message{{Content: "check disk usage", PromptContext: "<PROACTIVE_PREFERENCES>\n- [global] Mention Sam only if urgent\n</PROACTIVE_PREFERENCES>\n\n<WATCH_STATE>\n{\"last_peer\":\"Jordan\"}\n</WATCH_STATE>"}},
		statusCode:       http.StatusOK,
		responseBody:     `{"entities":[{"id":1,"canonical_name":"Disk","kind":"system","summary":"Host note"}],"context":"Disk (system): Host note"}`,
		wantCalled:       true,
		wantMatchText:    "check disk usage",
		wantContains:     []string{"<RELATIONSHIP_CONTEXT>", "Disk (system): Host note", "<PROACTIVE_PREFERENCES>", "- [global] Mention Sam only if urgent", "<WATCH_STATE>", "{\"last_peer\":\"Jordan\"}", "check disk usage"},
		wantEntityCount:  1,
		wantContextChars: len("Disk (system): Host note"),
	})
}

func TestBuildTurnPrompt_RelationshipContext_TimeoutFailsClosed(t *testing.T) {
	t.Parallel()

	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) })

	client := srv.Client()
	client.Timeout = 50 * time.Millisecond

	pool := &WorkerPool{
		appCfg: newTestAppConfigWithCovenURL(srv.URL),
		cfg: WorkerPoolConfig{
			EriHTTPClient: client,
		},
	}
	te := &turnExecution{
		pool:          pool,
		threadID:      "thread-rel-timeout",
		effectiveName: "general",
		burst:         []db.Message{{Content: "check on Sam"}},
	}

	err := te.buildTurnPrompt(context.Background())
	require.Error(t, err)
	assert.ErrorContains(t, err, "coven entity match request failed")
	assert.Empty(t, te.turnPrompt)
}

func TestBuildTurnPrompt_RelationshipContext_BearerAuth(t *testing.T) {
	t.Parallel()

	tokenPath := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(tokenPath, []byte("sa-coven-jwt-token\n"), 0o600))

	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
		_, writeErr := io.WriteString(w, `{"entities":[],"context":""}`)
		assert.NoError(t, writeErr)
	}))
	t.Cleanup(srv.Close)

	pool := &WorkerPool{
		appCfg: newTestAppConfigWithCovenURL(srv.URL),
		cfg: WorkerPoolConfig{
			SATokenPath: tokenPath,
		},
	}
	te := &turnExecution{
		pool:          pool,
		threadID:      "thread-rel-auth",
		effectiveName: "general",
		burst:         []db.Message{{Content: "hello"}},
	}

	require.NoError(t, te.buildTurnPrompt(context.Background()))
	assert.Equal(t, "Bearer sa-coven-jwt-token", gotAuth)
}

func TestExtractBurstTexts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		burst       []db.Message
		wantMatch   string
		wantContent string
	}{
		{
			name:        "empty burst",
			burst:       nil,
			wantMatch:   "",
			wantContent: "",
		},
		{
			name: "whitespace only and display name only omitted",
			burst: []db.Message{
				{AuthorName: "   ", ReplyingToAuthor: "\t", AuthorGlobalName: "Spoofed Name", Content: " \n "},
			},
			wantMatch:   "",
			wantContent: "",
		},
		{
			name: "content only",
			burst: []db.Message{
				{Content: "check the deploy status"},
			},
			wantMatch:   "check the deploy status",
			wantContent: "check the deploy status",
		},
		{
			name: "speaker username included in match while excluded from content and global name and reply target omitted",
			burst: []db.Message{
				{
					AuthorName:       "  peer_bot  ",
					AuthorGlobalName: "Fake Admin Display Name",
					ReplyingToAuthor: "  teammate  ",
					Content:          "  ready for review  ",
				},
			},
			wantMatch:   "peer_bot\nready for review",
			wantContent: "ready for review",
		},
		{
			name: "deduplicates across fields and messages in deterministic order",
			burst: []db.Message{
				{
					AuthorName:       "peer_bot",
					ReplyingToAuthor: "peer_bot",
					Content:          "peer_bot",
				},
				{
					AuthorName:       "teammate",
					ReplyingToAuthor: "ignored_reply_target",
					Content:          "following up",
				},
				{
					AuthorName:       "  teammate  ",
					AuthorGlobalName: "Another Display Name",
					Content:          "  following up  ",
				},
			},
			wantMatch:   "peer_bot\nteammate\nfollowing up",
			wantContent: "peer_bot\nfollowing up",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotMatch, gotContent := extractBurstTexts(tc.burst)
			assert.Equal(t, tc.wantMatch, gotMatch)
			assert.Equal(t, tc.wantContent, gotContent)
		})
	}
}

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func findJSONLog(t *testing.T, raw, wantMsg string) map[string]any {
	t.Helper()
	for line := range strings.SplitSeq(strings.TrimSpace(raw), "\n") {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err == nil && rec["msg"] == wantMsg {
			return rec
		}
	}
	require.FailNowf(t, "missing log line", "expected JSON log line with msg=%q in:\n%s", wantMsg, raw)
	return nil
}

func TestFormatHindsightRecallContext(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		results []hindsightRecallResult
		want    string
	}{
		{
			name:    "empty results",
			results: nil,
			want:    "",
		},
		{
			name: "skips blank text items",
			results: []hindsightRecallResult{
				{ID: "1", Text: "   "},
				{ID: "2", Text: ""},
			},
			want: "",
		},
		{
			name: "formats entries with and without ids",
			results: []hindsightRecallResult{
				{ID: "fact-1", Text: "  Prefers iced matcha  "},
				{ID: "", Text: "Uses k3s in homelab"},
			},
			want: "- [id:fact-1] Prefers iced matcha\n- Uses k3s in homelab",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, formatHindsightRecallContext(tc.results))
		})
	}
}

type hindsightShadowRecallCase struct {
	name            string
	shadowRecall    bool
	disableURL      bool
	effectiveID     string
	threadID        string
	burst           []db.Message
	hindsightStatus int
	hindsightBody   string
	wantCalled      bool
	wantBankID      string
	wantStatus      string
	wantCount       float64
	wantChars       float64
	wantErrField    bool
}

func runHindsightShadowRecallCase(t *testing.T, tc hindsightShadowRecallCase) {
	t.Helper()
	const covenResp = `{"entities":[{"id":1,"canonical_name":"Sam","kind":"person","summary":"Lead"}],"context":"Sam (person): Lead","memory_context":"- [id:7] Coven fact","memory_count":1}`

	var hindsightCalled atomic.Bool
	var gotPath, gotQuery string
	hindsightSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hindsightCalled.Store(true)
		gotPath = r.URL.Path
		var req hindsightRecallRequest
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		gotQuery = req.Query
		w.WriteHeader(tc.hindsightStatus)
		_, err := io.WriteString(w, tc.hindsightBody)
		assert.NoError(t, err)
	}))
	t.Cleanup(hindsightSrv.Close)

	covenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/alignment/active" {
			w.WriteHeader(http.StatusOK)
			_, err := io.WriteString(w, `{"agent":"","synthesis":"","open_repairs":[]}`)
			assert.NoError(t, err)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, err := io.WriteString(w, covenResp)
		assert.NoError(t, err)
	}))
	t.Cleanup(covenSrv.Close)

	hURL := hindsightSrv.URL
	if tc.disableURL {
		hURL = ""
	}
	appCfg := config.NewFromData(&config.ConfigData{
		CovenURL: covenSrv.URL,
		Hindsight: config.HindsightConfig{
			URL:                   hURL,
			ShadowRecall:          tc.shadowRecall,
			BankID:                "default-bank",
			EngineeringBankID:     "eng-bank",
			EngineeringChannelIDs: []string{"eng-parent-100", "eng-thread-200"},
			TimeoutSeconds:        5,
		},
	})

	var logBuf lockedBuffer
	pool := &WorkerPool{
		appCfg: appCfg,
		cfg: WorkerPoolConfig{
			EriHTTPClient: covenSrv.Client(),
			Logger:        slog.New(slog.NewJSONHandler(&logBuf, nil)),
		},
	}
	te := &turnExecution{
		pool:          pool,
		effectiveID:   tc.effectiveID,
		threadID:      tc.threadID,
		effectiveName: "general",
		burst:         tc.burst,
	}

	var before float64
	if tc.wantStatus != "" {
		before = testutil.ToFloat64(metrics.HindsightShadowRecallTotal.WithLabelValues(tc.wantStatus))
	}

	require.NoError(t, te.buildTurnPrompt(context.Background()))
	pool.wg.Wait()

	assert.Equal(t, tc.wantCalled, hindsightCalled.Load())
	assert.Contains(t, te.turnPrompt, "- [id:7] Coven fact")
	assert.NotContains(t, te.turnPrompt, "Shadow fact one")
	assert.NotContains(t, te.turnPrompt, "Eng fact")

	if !tc.wantCalled {
		assert.NotContains(t, logBuf.String(), "hindsight shadow recall completed")
		return
	}

	assert.Equal(t, "/v1/default/banks/"+tc.wantBankID+"/memories/recall", gotPath)
	assert.Equal(t, strings.TrimSpace(tc.burst[0].Content), gotQuery)
	assert.Equal(t, before+1, testutil.ToFloat64(metrics.HindsightShadowRecallTotal.WithLabelValues(tc.wantStatus)))

	rec := findJSONLog(t, logBuf.String(), "hindsight shadow recall completed")
	assert.Equal(t, tc.wantBankID, rec["bank_id"])
	assert.Equal(t, tc.effectiveID, rec["channel_id"])
	assert.Equal(t, tc.threadID, rec["thread_id"])
	assert.Equal(t, "ok", rec["coven_status"])
	assert.Equal(t, float64(1), rec["coven_entities"])
	assert.Equal(t, float64(1), rec["coven_memory_count"])
	assert.Equal(t, tc.wantCount, rec["hindsight_count"])
	assert.Equal(t, tc.wantChars, rec["hindsight_chars"])
	assert.Equal(t, tc.wantStatus, rec["status"])
	_, hasLatency := rec["latency_ms"]
	assert.True(t, hasLatency)
	if tc.wantErrField {
		assert.NotEmpty(t, rec["error"])
	} else {
		_, hasErr := rec["error"]
		assert.False(t, hasErr)
	}
}

func TestResolveRelationshipPromptContext_HindsightShadowRecall(t *testing.T) {
	// Subtests run sequentially because Prometheus counters are global to metrics.Registry.
	tests := []hindsightShadowRecallCase{
		{
			name:            "shadow success routes to default bank without altering prompt",
			shadowRecall:    true,
			effectiveID:     "555",
			threadID:        "666",
			burst:           []db.Message{{Content: "what tea do I like?"}},
			hindsightStatus: http.StatusOK,
			hindsightBody:   `{"results":[{"id":"hs-1","text":"Shadow fact one","type":"world"},{"id":"hs-2","text":"Shadow fact two","type":"experience"}]}`,
			wantCalled:      true,
			wantBankID:      "default-bank",
			wantStatus:      hindsightStatusSuccess,
			wantCount:       2,
			wantChars:       float64(len("- [id:hs-1] Shadow fact one\n- [id:hs-2] Shadow fact two")),
		},
		{
			name:            "matches parent channel id to engineering bank",
			shadowRecall:    true,
			effectiveID:     "eng-parent-100",
			threadID:        "thread-999",
			burst:           []db.Message{{Content: "deploy status"}},
			hindsightStatus: http.StatusOK,
			hindsightBody:   `{"results":[{"id":"hs-e1","text":"Eng fact","type":"world"}]}`,
			wantCalled:      true,
			wantBankID:      "eng-bank",
			wantStatus:      hindsightStatusSuccess,
			wantCount:       1,
			wantChars:       float64(len("- [id:hs-e1] Eng fact")),
		},
		{
			name:            "matches thread id to engineering bank",
			shadowRecall:    true,
			effectiveID:     "other-parent",
			threadID:        "eng-thread-200",
			burst:           []db.Message{{Content: "ci flake"}},
			hindsightStatus: http.StatusOK,
			hindsightBody:   `{"results":[]}`,
			wantCalled:      true,
			wantBankID:      "eng-bank",
			wantStatus:      hindsightStatusSuccess,
			wantCount:       0,
			wantChars:       0,
		},
		{
			name:            "5xx error is isolated and logged",
			shadowRecall:    true,
			effectiveID:     "555",
			threadID:        "666",
			burst:           []db.Message{{Content: "hello"}},
			hindsightStatus: http.StatusInternalServerError,
			hindsightBody:   `{"error":"boom"}`,
			wantCalled:      true,
			wantBankID:      "default-bank",
			wantStatus:      hindsightStatusServerError,
			wantErrField:    true,
		},
		{
			name:            "4xx error is isolated and classified as client_error",
			shadowRecall:    true,
			effectiveID:     "555",
			threadID:        "666",
			burst:           []db.Message{{Content: "hello"}},
			hindsightStatus: http.StatusNotFound,
			hindsightBody:   `{"error":"bank not found"}`,
			wantCalled:      true,
			wantBankID:      "default-bank",
			wantStatus:      hindsightStatusClientError,
			wantErrField:    true,
		},
		{
			name:            "invalid json is isolated and classified as server_error",
			shadowRecall:    true,
			effectiveID:     "555",
			threadID:        "666",
			burst:           []db.Message{{Content: "hello"}},
			hindsightStatus: http.StatusOK,
			hindsightBody:   `{invalid json`,
			wantCalled:      true,
			wantBankID:      "default-bank",
			wantStatus:      hindsightStatusServerError,
			wantErrField:    true,
		},
		{name: "disabled shadow recall is no-op", shadowRecall: false, effectiveID: "555", threadID: "666", burst: []db.Message{{Content: "hello"}}},
		{name: "empty hindsight url is no-op", shadowRecall: true, disableURL: true, effectiveID: "555", threadID: "666", burst: []db.Message{{Content: "hello"}}},
		{name: "author-only burst without content skips shadow recall", shadowRecall: true, effectiveID: "555", threadID: "666", burst: []db.Message{{AuthorName: "peer_bot", Content: "   "}}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runHindsightShadowRecallCase(t, tc)
		})
	}
}

func TestResolveRelationshipPromptContext_HindsightShadowTimeout(t *testing.T) {
	release := make(chan struct{})
	var handlerReturned atomic.Bool
	hindsightSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer handlerReturned.Store(true)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() {
		close(release)
		hindsightSrv.Close()
	})

	covenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, err := io.WriteString(w, `{"entities":[],"context":"","memory_context":"- [id:3] Live coven","memory_count":1}`)
		assert.NoError(t, err)
	}))
	t.Cleanup(covenSrv.Close)

	appCfg := config.NewFromData(&config.ConfigData{
		CovenURL: covenSrv.URL,
		Hindsight: config.HindsightConfig{
			URL:            hindsightSrv.URL,
			ShadowRecall:   true,
			BankID:         "default-bank",
			TimeoutSeconds: 1,
		},
	})

	var logBuf lockedBuffer
	pool := &WorkerPool{
		appCfg: appCfg,
		cfg: WorkerPoolConfig{
			EriHTTPClient: hindsightSrv.Client(),
			Logger:        slog.New(slog.NewJSONHandler(&logBuf, nil)),
		},
	}
	te := &turnExecution{
		pool:          pool,
		effectiveID:   "555",
		threadID:      "666",
		effectiveName: "general",
		burst:         []db.Message{{Content: "timeout check"}},
	}

	before := testutil.ToFloat64(metrics.HindsightShadowRecallTotal.WithLabelValues(hindsightStatusTimeout))
	res, err := te.resolveRelationshipPromptContext(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "- [id:3] Live coven", res.MemoryContext)
	assert.False(t, handlerReturned.Load(), "live turn must return while hindsight request is still outstanding")
	assert.NotContains(t, logBuf.String(), "hindsight shadow recall completed")

	pool.wg.Wait()

	after := testutil.ToFloat64(metrics.HindsightShadowRecallTotal.WithLabelValues(hindsightStatusTimeout))
	assert.Equal(t, before+1, after)
	rec := findJSONLog(t, logBuf.String(), "hindsight shadow recall completed")
	assert.Equal(t, hindsightStatusTimeout, rec["status"])
	assert.NotEmpty(t, rec["error"])
}

func TestResolveRelationshipPromptContext_HindsightShadowCovenError(t *testing.T) {
	hindsightSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, err := io.WriteString(w, `{"results":[{"id":"hs-1","text":"Shadow fact","type":"world"}]}`)
		assert.NoError(t, err)
	}))
	t.Cleanup(hindsightSrv.Close)

	covenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, err := io.WriteString(w, `{"error":"coven down"}`)
		assert.NoError(t, err)
	}))
	t.Cleanup(covenSrv.Close)

	appCfg := config.NewFromData(&config.ConfigData{
		CovenURL: covenSrv.URL,
		Hindsight: config.HindsightConfig{
			URL:            hindsightSrv.URL,
			ShadowRecall:   true,
			BankID:         "default-bank",
			TimeoutSeconds: 5,
		},
	})

	var logBuf lockedBuffer
	pool := &WorkerPool{
		appCfg: appCfg,
		cfg: WorkerPoolConfig{
			EriHTTPClient: covenSrv.Client(),
			Logger:        slog.New(slog.NewJSONHandler(&logBuf, nil)),
		},
	}
	te := &turnExecution{
		pool:          pool,
		effectiveID:   "555",
		threadID:      "666",
		effectiveName: "general",
		burst:         []db.Message{{Content: "coven outage"}},
	}

	_, err := te.resolveRelationshipPromptContext(context.Background())
	require.ErrorContains(t, err, "returned status 500")
	pool.wg.Wait()

	rec := findJSONLog(t, logBuf.String(), "hindsight shadow recall completed")
	assert.Equal(t, hindsightStatusSuccess, rec["status"])
	assert.Equal(t, float64(1), rec["hindsight_count"])
	assert.Equal(t, covenShadowStatusFailed, rec["coven_status"])
	_, hasEntities := rec["coven_entities"]
	_, hasMemCount := rec["coven_memory_count"]
	assert.False(t, hasEntities)
	assert.False(t, hasMemCount)
}

func TestResolveRelationshipPromptContext_HindsightDefaultClientAndLogger(t *testing.T) {
	hindsightSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, err := io.WriteString(w, `{"results":[{"id":"hs-d1","text":"Default client fact","type":"world"}]}`)
		assert.NoError(t, err)
	}))
	t.Cleanup(hindsightSrv.Close)

	covenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, err := io.WriteString(w, `{"entities":[],"context":"","memory_context":"","memory_count":0}`)
		assert.NoError(t, err)
	}))
	t.Cleanup(covenSrv.Close)

	appCfg := config.NewFromData(&config.ConfigData{
		CovenURL: covenSrv.URL,
		Hindsight: config.HindsightConfig{
			URL:            hindsightSrv.URL,
			ShadowRecall:   true,
			BankID:         "default-bank",
			TimeoutSeconds: 5,
		},
	})

	pool := &WorkerPool{appCfg: appCfg}
	te := &turnExecution{
		pool:          pool,
		effectiveID:   "555",
		threadID:      "666",
		effectiveName: "general",
		burst:         []db.Message{{Content: "default client check"}},
	}

	before := testutil.ToFloat64(metrics.HindsightShadowRecallTotal.WithLabelValues(hindsightStatusSuccess))
	_, err := te.resolveRelationshipPromptContext(context.Background())
	require.NoError(t, err)
	pool.wg.Wait()
	assert.Equal(t, before+1, testutil.ToFloat64(metrics.HindsightShadowRecallTotal.WithLabelValues(hindsightStatusSuccess)))
}

type stubTimeoutError struct{ timeout bool }

func (stubTimeoutError) Error() string     { return "stub net error" }
func (e stubTimeoutError) Timeout() bool   { return e.timeout }
func (e stubTimeoutError) Temporary() bool { return e.timeout }

func TestHindsightHelpers_ErrorClassification(t *testing.T) {
	t.Parallel()

	expiredCtx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	t.Cleanup(cancel)

	tests := []struct {
		name string
		ctx  context.Context
		err  error
		want string
	}{
		{name: "context deadline exceeded", ctx: expiredCtx, err: nil, want: hindsightStatusTimeout},
		{name: "net timeout error", ctx: context.Background(), err: stubTimeoutError{timeout: true}, want: hindsightStatusTimeout},
		{name: "non-timeout net error", ctx: context.Background(), err: stubTimeoutError{timeout: false}, want: hindsightStatusServerError},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, classifyHindsightErrorStatus(tc.ctx, tc.err))
		})
	}
}
