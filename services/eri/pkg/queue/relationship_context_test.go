package queue

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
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
