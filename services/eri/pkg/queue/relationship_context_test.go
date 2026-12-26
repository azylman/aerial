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

	"github.com/bwmarrin/discordgo"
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

func TestNormalizeHindsightRecallQuery(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		burst          []db.Message
		matchedAliases map[string]string
		botUserID      string
		botNames       []string
		want           string
	}{
		{
			name:  "empty burst",
			burst: nil,
			want:  "",
		},
		{
			name: "strips only matching bot discord mention and bot names case-insensitively",
			burst: []db.Message{
				{Content: "<@123456> what tea do I like?"},
				{Content: "<@!123456>, @Aerial: check the build"},
				{Content: "<@999999> what tea do they like?"},
				{Content: "<@123456> <@999999> check status"},
				{Content: "@aerial_other keep this prefix"},
			},
			botUserID: "123456",
			botNames:  []string{"aerial", "Aerial Prime"},
			want:      "what tea do I like?\ncheck the build\n<@999999> what tea do they like?\n<@999999> check status\n@aerial_other keep this prefix",
		},
		{
			name: "bare bot mentions and blank messages are skipped",
			burst: []db.Message{
				{AuthorName: "peer_bot", Content: "   "},
				{AuthorName: "peer_bot", Content: "<@123456> @aerial:"},
			},
			botUserID: "123456",
			botNames:  []string{"aerial"},
			want:      "",
		},
		{
			name: "empty botUserID preserves leading numeric mentions",
			burst: []db.Message{
				{Content: "<@999999> check status"},
			},
			botNames: []string{"aerial"},
			want:     "<@999999> check status",
		},
		{
			name: "rewrites aliases longest-first and prepends author only for first-person turns",
			burst: []db.Message{
				{AuthorName: "user123", Content: "<@123456> ask @sam lee and sam about sam leex"},
				{AuthorName: "user123", Content: "<@123456> tell @sam lee about my order"},
			},
			matchedAliases: map[string]string{
				"user123": "Taylor Example",
				"sam":     "Sam",
				"sam lee": "Samuel Lee",
			},
			botUserID: "123456",
			botNames:  []string{"aerial"},
			want:      "ask Samuel Lee and Sam about Sam leex\nTaylor Example: tell Samuel Lee about my order",
		},
		{
			name: "protects already-canonical names from partial alias rewriting",
			burst: []db.Message{
				{AuthorName: "Sam Lee", Content: "ask Sam Lee and sam about our plan"},
			},
			matchedAliases: map[string]string{
				"sam": "Sam Lee",
			},
			want: "Sam Lee: ask Sam Lee and Sam Lee about our plan",
		},
		{
			name: "prevents double replacement and preserves emails and partial words",
			burst: []db.Message{
				{Content: "ping @sam lee, email user@sam.com, check patterson"},
			},
			matchedAliases: map[string]string{
				"sam lee": "Sam Lee",
				"sam":     "Sam Lee",
				"pat":     "Pat Example",
			},
			want: "ping Sam Lee, email user@sam.com, check patterson",
		},
		{
			name: "handles @-prefixed alias keys and empty alias map",
			burst: []db.Message{
				{AuthorName: "jdoe", Content: "hey @jdoe and @bob, check my status"},
			},
			matchedAliases: map[string]string{
				"@jdoe": "Jane Doe",
				"":      "Ignored",
			},
			want: "Jane Doe: hey Jane Doe and @bob, check my status",
		},
		{
			name: "nil matched aliases leaves author intact on first-person turns and omits it otherwise",
			burst: []db.Message{
				{AuthorName: "user123", Content: "@aerial status please"},
				{AuthorName: "user123", Content: "@aerial what is my status"},
			},
			botNames: []string{"aerial"},
			want:     "status please\nuser123: what is my status",
		},
		{
			name: "deduplicates identical normalized lines preserving order",
			burst: []db.Message{
				{AuthorName: "user123", Content: "<@123> check deploy"},
				{AuthorName: "user123", Content: "@aerial: check deploy"},
				{AuthorName: "user123", Content: "check logs"},
			},
			matchedAliases: map[string]string{"user123": "Taylor Example"},
			botUserID:      "123",
			botNames:       []string{"aerial"},
			want:           "check deploy\ncheck logs",
		},
		{
			name: "skips low-signal acknowledgments and synthetic vanadis wake prompts",
			burst: []db.Message{
				{AuthorName: "user123", Content: "yeah do it"},
				{AuthorName: "user123", Content: "okay let's do this!"},
				{AuthorName: "user123", Content: "I think won’t do"},
				{AuthorName: "user123", Content: "   ...   "},
				{AuthorName: "vanadis", Content: "[VANADIS BUILD COMPLETED]\nAll chunks completed successfully."},
				{AuthorName: "vanadis", Content: "[vanadis chunk failed]\nChunk 1 failed"},
			},
			matchedAliases: map[string]string{"user123": "Taylor Example"},
			want:           "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, normalizeHindsightRecallQuery(tc.burst, tc.matchedAliases, tc.botUserID, tc.botNames, ""))
		})
	}
}

func TestNormalizeHindsightRecallQuery_ContractionsAndFillerAliases(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		burst          []db.Message
		matchedAliases map[string]string
		want           string
	}{
		{
			name: "prefixes apostrophe-less first-person contractions and leaves ambiguous words unprefixed",
			burst: []db.Message{
				{AuthorName: "user123", Content: "im looking for dinner ideas"},
				{AuthorName: "user123", Content: "ive got a grill question"},
				{AuthorName: "user123", Content: "ill patient check"},
				{AuthorName: "user123", Content: "check the id"},
				{AuthorName: "user123", Content: "were deploys green"},
			},
			matchedAliases: map[string]string{"user123": "Taylor Example"},
			want:           "Taylor Example: im looking for dinner ideas\nTaylor Example: ive got a grill question\nill patient check\ncheck the id\nwere deploys green",
		},
		{
			name: "keeps filler-overlapping alias mentions for other people and skips speaker's own",
			burst: []db.Message{
				{AuthorName: "user123", Content: "is Ty here"},
				{AuthorName: "ty", Content: "ty"},
				{AuthorName: "will", Content: "will do"},
				{AuthorName: "user123", Content: "will"},
			},
			matchedAliases: map[string]string{
				"user123": "Taylor Example",
				"ty":      "Ty",
				"will":    "Will",
			},
			want: "is Ty here\nWill",
		},
		{
			name: "skips filler words matching no alias",
			burst: []db.Message{
				{AuthorName: "user123", Content: "ty"},
				{AuthorName: "user123", Content: "will do"},
			},
			matchedAliases: map[string]string{"user123": "Taylor Example"},
			want:           "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, normalizeHindsightRecallQuery(tc.burst, tc.matchedAliases, "", nil, ""))
		})
	}
}

func TestNormalizeHindsightRecallQuery_WarmThreadAnchor(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		burst          []db.Message
		matchedAliases map[string]string
		anchorTitle    string
		want           string
	}{
		{
			name:           "anchors with thread title and omits author prefix on first-person turn",
			burst:          []db.Message{{AuthorName: "user123", Content: "how do we disable it for scheduled crons"}},
			matchedAliases: map[string]string{"user123": "Taylor Example"},
			anchorTitle:    "Hindsight thoughts config",
			want:           "Hindsight thoughts config: how do we disable it for scheduled crons",
		},
		{
			name: "still skips low-signal filler and synthetic wakes when anchored",
			burst: []db.Message{
				{AuthorName: "user123", Content: "sounds good"},
				{AuthorName: "user123", Content: "[VANADIS BUILD] chunk done"},
			},
			matchedAliases: map[string]string{"user123": "Taylor Example"},
			anchorTitle:    "Hindsight thoughts config",
			want:           "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, normalizeHindsightRecallQuery(tc.burst, tc.matchedAliases, "", nil, tc.anchorTitle))
		})
	}
}

func captureWarmThreadAnchorQuery(ctx context.Context, t *testing.T, store db.Store, te *turnExecution) string {
	t.Helper()
	var gotQuery string
	hindsightSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req hindsightRecallRequest
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		gotQuery = req.Query
		w.WriteHeader(http.StatusOK)
		_, writeErr := io.WriteString(w, `{"results":[]}`)
		assert.NoError(t, writeErr)
	}))
	t.Cleanup(hindsightSrv.Close)

	covenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, writeErr := io.WriteString(w, `{"entities":[],"context":"","matched_aliases":{"user123":"Taylor Example"}}`)
		assert.NoError(t, writeErr)
	}))
	t.Cleanup(covenSrv.Close)

	appCfg := config.NewFromData(&config.ConfigData{
		BotID:    "aerial",
		CovenURL: covenSrv.URL,
		Hindsight: config.HindsightConfig{
			URL:                   hindsightSrv.URL,
			LiveRecall:            true,
			BankID:                "default-bank",
			EngineeringChannelIDs: []string{"eng-chan"},
			TimeoutSeconds:        5,
		},
	})
	te.pool = &WorkerPool{
		appCfg: appCfg,
		cfg: WorkerPoolConfig{
			Store:         store,
			EriHTTPClient: covenSrv.Client(),
		},
	}
	_, err := te.resolveRelationshipPromptContext(ctx)
	require.NoError(t, err)
	return gotQuery
}

func TestResolveRelationshipPromptContext_WarmThreadAnchor(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name              string
		effectiveID       string
		threadID          string
		isThread          bool
		isCold            bool
		isEphemeral       bool
		previousSessionID string
		threadName        string
		burst             []db.Message
		wantQuery         string
	}{
		{
			name:        "warm engineering thread anchors with thread title and omits author prefix",
			effectiveID: "eng-chan",
			threadID:    "thread-1",
			isThread:    true,
			isCold:      false,
			threadName:  "Hindsight memory injection quality review",
			burst:       []db.Message{{AuthorName: "user123", Content: "Anything else in this thread we discussed?"}},
			wantQuery:   "Hindsight memory injection quality review: Anything else in this thread we discussed?",
		},
		{
			name:              "rotated engineering thread anchors with thread title",
			effectiveID:       "eng-chan",
			threadID:          "thread-2",
			isThread:          true,
			isCold:            true,
			previousSessionID: "prev-sess-1",
			threadName:        "Hindsight thoughts config",
			burst:             []db.Message{{AuthorName: "user123", Content: "How do we disable it for scheduled crons?"}},
			wantQuery:         "Hindsight thoughts config: How do we disable it for scheduled crons?",
		},
		{
			name:        "warm engineering thread falls back to burst ThreadName",
			effectiveID: "eng-chan",
			threadID:    "thread-3",
			isThread:    true,
			isCold:      false,
			burst:       []db.Message{{AuthorName: "user123", ThreadName: "Burst Topic", Content: "Can we retry the deploy?"}},
			wantQuery:   "Burst Topic: Can we retry the deploy?",
		},
		{
			name:        "cold engineering thread turn 1 keeps author prefix",
			effectiveID: "eng-chan",
			threadID:    "thread-4",
			isThread:    true,
			isCold:      true,
			threadName:  "New engineering thread",
			burst:       []db.Message{{AuthorName: "user123", Content: "Can we check our deploy status?"}},
			wantQuery:   "Taylor Example: Can we check our deploy status?",
		},
		{
			name:        "ephemeral engineering thread keeps author prefix even when isCold is false",
			effectiveID: "eng-chan",
			threadID:    "thread-eph",
			isThread:    true,
			isCold:      false,
			isEphemeral: true,
			threadName:  "New ephemeral thread",
			burst:       []db.Message{{AuthorName: "user123", Content: "Can we check our deploy status?"}},
			wantQuery:   "Taylor Example: Can we check our deploy status?",
		},
		{
			name:        "warm personal thread keeps author prefix",
			effectiveID: "home-chan",
			threadID:    "thread-5",
			isThread:    true,
			isCold:      false,
			threadName:  "Dinner ideas",
			burst:       []db.Message{{AuthorName: "user123", Content: "do we have any food allergies?"}},
			wantQuery:   "Taylor Example: do we have any food allergies?",
		},
		{
			name:        "non-thread engineering channel keeps author prefix",
			effectiveID: "eng-chan",
			threadID:    "eng-chan",
			isThread:    false,
			isCold:      false,
			threadName:  "Ignored title",
			burst:       []db.Message{{AuthorName: "user123", Content: "Can we check our deploy status?"}},
			wantQuery:   "Taylor Example: Can we check our deploy status?",
		},
		{
			name:        "warm engineering thread without title keeps author prefix",
			effectiveID: "eng-chan",
			threadID:    "thread-6",
			isThread:    true,
			isCold:      false,
			burst:       []db.Message{{AuthorName: "user123", Content: "Can we check our deploy status?"}},
			wantQuery:   "Taylor Example: Can we check our deploy status?",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			te := &turnExecution{
				effectiveID:       tc.effectiveID,
				threadID:          tc.threadID,
				effectiveName:     "dev",
				isThread:          tc.isThread,
				isCold:            tc.isCold,
				isEphemeral:       tc.isEphemeral,
				previousSessionID: tc.previousSessionID,
				threadName:        tc.threadName,
				burst:             tc.burst,
			}
			assert.Equal(t, tc.wantQuery, captureWarmThreadAnchorQuery(context.Background(), t, nil, te))
		})
	}
}

func TestResolveRelationshipPromptContext_WarmThreadAnchorFromLease(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		threadID  string
		sessionID string
		turnCount int
		wantQuery string
	}{
		{
			name:      "second turn with stored turn count 1 and session ID anchors despite cold lease",
			threadID:  "thread-lease-turn-2",
			sessionID: "sess-1",
			turnCount: 1,
			wantQuery: "Hindsight thoughts config: Can we retry it?",
		},
		{
			name:      "turn 1 with stored turn count 1 and no persisted session ID keeps author prefix",
			threadID:  "thread-lease-turn-1",
			sessionID: "",
			turnCount: 1,
			wantQuery: "Taylor Example: Can we retry it?",
		},
		{
			name:      "turn 1 retry with stored turn count 2 and no persisted session ID keeps author prefix",
			threadID:  "thread-lease-turn-1-retry",
			sessionID: "",
			turnCount: 2,
			wantQuery: "Taylor Example: Can we retry it?",
		},
		{
			name:      "persisted session ID with turn count 0 keeps author prefix",
			threadID:  "thread-lease-turn-0",
			sessionID: "sess-0",
			turnCount: 0,
			wantQuery: "Taylor Example: Can we retry it?",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			store, sqlDB := newTestStore(t)
			require.NoError(t, sqlDB.PingContext(ctx))
			if tc.sessionID != "" {
				require.NoError(t, store.SaveSessionID(ctx, tc.threadID, tc.sessionID))
			}
			for range tc.turnCount {
				_, err := store.IncrementSessionTurnCount(ctx, tc.threadID)
				require.NoError(t, err)
			}

			leasePool := newTestRunnerAgentPool(WorkerPoolConfig{Store: store}, nil)
			lease, err := leasePool.AcquireLease(ctx, tc.threadID)
			require.NoError(t, err)
			t.Cleanup(func() {
				assert.NoError(t, lease.Release())
			})
			require.True(t, lease.IsCold())
			require.Equal(t, 0, lease.TurnCount())
			require.Empty(t, lease.PreviousSessionID())

			te := &turnExecution{
				lease:             lease,
				effectiveID:       "eng-chan",
				threadID:          tc.threadID,
				effectiveName:     "dev",
				isThread:          true,
				isCold:            lease.IsCold(),
				isEphemeral:       lease.IsEphemeral(),
				previousSessionID: lease.PreviousSessionID(),
				turnCount:         lease.TurnCount(),
				threadName:        "Hindsight thoughts config",
				burst:             []db.Message{{AuthorName: "user123", Content: "Can we retry it?"}},
			}
			assert.Equal(t, tc.wantQuery, captureWarmThreadAnchorQuery(ctx, t, store, te))
		})
	}
}

func TestFilterHindsightRecallResults(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		results      []hindsightRecallResult
		minScore     float64
		wantIDs      []string
		wantTopScore float64
	}{
		{
			name:         "empty results",
			results:      nil,
			minScore:     0.85,
			wantIDs:      nil,
			wantTopScore: 0,
		},
		{
			name: "minScore zero keeps all results including nil scores",
			results: []hindsightRecallResult{
				{ID: "a", Text: "one", Scores: &hindsightRecallScores{Final: 0.4}},
				{ID: "b", Text: "two", Scores: nil},
				{ID: "c", Text: "three", Scores: &hindsightRecallScores{Final: 1.02}},
			},
			minScore:     0,
			wantIDs:      []string{"a", "b", "c"},
			wantTopScore: 1.02,
		},
		{
			name: "minScore filters below threshold and nil scores",
			results: []hindsightRecallResult{
				{ID: "hit-1", Text: "strong", Scores: &hindsightRecallScores{Final: 1.12, Reranker: 0.99}},
				{ID: "edge", Text: "exact floor", Scores: &hindsightRecallScores{Final: 0.85, Reranker: 0.90}},
				{ID: "miss", Text: "noise", Scores: &hindsightRecallScores{Final: 0.84, Reranker: 0.80}},
				{ID: "unscored", Text: "no score", Scores: nil},
			},
			minScore:     0.85,
			wantIDs:      []string{"hit-1", "edge"},
			wantTopScore: 1.12,
		},
		{
			name: "all misses return empty slice and still report top score",
			results: []hindsightRecallResult{
				{ID: "m1", Text: "miss one", Scores: &hindsightRecallScores{Final: 0.31}},
				{ID: "m2", Text: "miss two", Scores: &hindsightRecallScores{Final: 0.62}},
			},
			minScore:     0.85,
			wantIDs:      nil,
			wantTopScore: 0.62,
		},
		{
			name: "negative scores track max when minScore disabled",
			results: []hindsightRecallResult{
				{ID: "n1", Text: "neg one", Scores: &hindsightRecallScores{Final: -0.9}},
				{ID: "n2", Text: "neg two", Scores: &hindsightRecallScores{Final: -0.2}},
			},
			minScore:     0,
			wantIDs:      []string{"n1", "n2"},
			wantTopScore: -0.2,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			kept, topScore := filterHindsightRecallResults(tc.results, tc.minScore)
			var gotIDs []string
			for _, item := range kept {
				gotIDs = append(gotIDs, item.ID)
			}
			assert.Equal(t, tc.wantIDs, gotIDs)
			assert.Equal(t, tc.wantTopScore, topScore)
		})
	}
}

func newTestBotSession(t *testing.T, id, username string) *discordgo.Session {
	t.Helper()
	sess, err := discordgo.New("Bot test-token")
	require.NoError(t, err)
	sess.State.User = &discordgo.User{ID: id, Username: username}
	return sess
}

type hindsightLiveRecallCase struct {
	name               string
	covenResp          string
	burst              []db.Message
	hindsightStatus    int
	hindsightBody      string
	wantHindsightCalls int32
	wantStatus         string
	wantQuery          string
	wantMemoryContext  string
	wantMemoryCount    int
	wantPromptContains []string
	wantPromptExcludes []string
	wantWarnLog        bool
	budget             string
	wantBudget         string
}

func runHindsightLiveRecallCase(t *testing.T, tc hindsightLiveRecallCase) {
	t.Helper()

	var gotIncludeMemory bool
	var hindsightCalls atomic.Int32
	var gotReq hindsightRecallRequest
	var gotPath string

	hindsightSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hindsightCalls.Add(1)
		gotPath = r.URL.Path
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&gotReq))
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
		var req covenEntityMatchRequest
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		gotIncludeMemory = req.IncludeMemory
		w.WriteHeader(http.StatusOK)
		_, err := io.WriteString(w, tc.covenResp)
		assert.NoError(t, err)
	}))
	t.Cleanup(covenSrv.Close)

	var logBuf lockedBuffer
	appCfg := config.NewFromData(&config.ConfigData{
		BotID:    "aerial",
		CovenURL: covenSrv.URL,
		Hindsight: config.HindsightConfig{
			URL:            hindsightSrv.URL,
			LiveRecall:     true,
			BankID:         "default-bank",
			RecallTypes:    []string{"observation"},
			MaxTokens:      512,
			Budget:         tc.budget,
			MinScore:       0.85,
			TimeoutSeconds: 5,
		},
	})
	pool := &WorkerPool{
		appCfg: appCfg,
		cfg: WorkerPoolConfig{
			EriHTTPClient:  covenSrv.Client(),
			DiscordSession: newTestBotSession(t, "12345", "aerial"),
			Logger:         slog.New(slog.NewJSONHandler(&logBuf, nil)),
		},
	}
	te := &turnExecution{
		pool:          pool,
		effectiveID:   "555",
		threadID:      "666",
		effectiveName: "general",
		burst:         tc.burst,
	}

	var before float64
	if tc.wantStatus != "" {
		before = testutil.ToFloat64(metrics.HindsightLiveRecallTotal.WithLabelValues(tc.wantStatus))
	}

	res, err := te.resolveRelationshipPromptContext(context.Background())
	pool.wg.Wait()
	require.NoError(t, err)
	assert.False(t, gotIncludeMemory)
	assert.Equal(t, tc.wantMemoryContext, res.MemoryContext)
	assert.Equal(t, tc.wantMemoryCount, res.MemoryCount)
	assert.Equal(t, tc.wantHindsightCalls, hindsightCalls.Load())
	if tc.wantHindsightCalls > 0 {
		assert.Equal(t, "/v1/default/banks/default-bank/memories/recall", gotPath)
		assert.Equal(t, tc.wantQuery, gotReq.Query)
		assert.Equal(t, []string{"observation"}, gotReq.Types)
		assert.Equal(t, 512, gotReq.MaxTokens)
		wantBudget := tc.wantBudget
		if wantBudget == "" {
			wantBudget = "low"
		}
		assert.Equal(t, wantBudget, gotReq.Budget)
		assert.Equal(t, before+1, testutil.ToFloat64(metrics.HindsightLiveRecallTotal.WithLabelValues(tc.wantStatus)))
	}
	if tc.wantWarnLog {
		rec := findJSONLog(t, logBuf.String(), "hindsight live recall failed; failing open with empty memory")
		assert.Equal(t, hindsightStatusServerError, rec["status"])
	}
	assert.NotContains(t, logBuf.String(), "hindsight shadow recall completed")

	require.NoError(t, te.buildTurnPrompt(context.Background()))
	for _, sub := range tc.wantPromptContains {
		assert.Contains(t, te.turnPrompt, sub)
	}
	for _, sub := range tc.wantPromptExcludes {
		assert.NotContains(t, te.turnPrompt, sub)
	}
}

func TestResolveRelationshipPromptContext_HindsightLiveRecall(t *testing.T) {
	// Subtests run sequentially because Prometheus counters are global to metrics.Registry.
	tests := []hindsightLiveRecallCase{
		{
			name:               "populates MemoryContext from filtered hindsight observations with coven include_memory=false",
			covenResp:          `{"entities":[{"id":1,"canonical_name":"Sam","kind":"person","summary":"Lead"}],"context":"Sam (person): Lead","matched_aliases":{"user123":"Taylor Example"}}`,
			burst:              []db.Message{{AuthorName: "user123", Content: "<@12345> @aerial: what is my matcha order?"}},
			hindsightStatus:    http.StatusOK,
			hindsightBody:      `{"results":[{"id":"obs-1","text":"Prefers iced oat matcha","type":"observation","scores":{"final":1.10,"reranker":0.99}},{"id":"obs-2","text":"Unrelated tail","type":"observation","scores":{"final":0.42,"reranker":0.25}}]}`,
			wantHindsightCalls: 1,
			wantStatus:         hindsightStatusSuccess,
			wantQuery:          "Taylor Example: what is my matcha order?",
			wantMemoryContext:  "- [id:obs-1] Prefers iced oat matcha",
			wantMemoryCount:    1,
			wantPromptContains: []string{"<retrieved_memory>", "- [id:obs-1] Prefers iced oat matcha", "<RELATIONSHIP_CONTEXT>", "Sam (person): Lead"},
			wantPromptExcludes: []string{"Unrelated tail"},
		},
		{
			name:               "all misses below min_score inject zero memory",
			budget:             "high",
			wantBudget:         "high",
			covenResp:          `{"entities":[],"context":""}`,
			burst:              []db.Message{{Content: "random greeting"}},
			hindsightStatus:    http.StatusOK,
			hindsightBody:      `{"results":[{"id":"obs-m","text":"Off topic","type":"observation","scores":{"final":0.55,"reranker":0.30}}]}`,
			wantHindsightCalls: 1,
			wantStatus:         hindsightStatusSuccess,
			wantQuery:          "random greeting",
			wantMemoryContext:  "",
			wantMemoryCount:    0,
			wantPromptExcludes: []string{"<retrieved_memory>", "Off topic"},
		},
		{
			name:               "hindsight error fails open to empty memory and preserves relationship context",
			covenResp:          `{"entities":[{"id":1,"canonical_name":"Sam","kind":"person","summary":"Lead"}],"context":"Sam (person): Lead"}`,
			burst:              []db.Message{{Content: "deploy check"}},
			hindsightStatus:    http.StatusInternalServerError,
			hindsightBody:      `{"error":"boom"}`,
			wantHindsightCalls: 1,
			wantStatus:         hindsightStatusServerError,
			wantQuery:          "deploy check",
			wantMemoryContext:  "",
			wantMemoryCount:    0,
			wantPromptContains: []string{"<RELATIONSHIP_CONTEXT>", "Sam (person): Lead"},
			wantPromptExcludes: []string{"<retrieved_memory>"},
			wantWarnLog:        true,
		},
		{
			name:               "bare bot mention skips hindsight live recall",
			covenResp:          `{"entities":[],"context":""}`,
			burst:              []db.Message{{AuthorName: "user123", Content: "<@12345> @aerial"}},
			wantHindsightCalls: 0,
			wantMemoryContext:  "",
			wantMemoryCount:    0,
			wantPromptExcludes: []string{"<retrieved_memory>"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runHindsightLiveRecallCase(t, tc)
		})
	}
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
			LiveRecall:     true,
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

	before := testutil.ToFloat64(metrics.HindsightLiveRecallTotal.WithLabelValues(hindsightStatusSuccess))
	_, err := te.resolveRelationshipPromptContext(context.Background())
	require.NoError(t, err)
	pool.wg.Wait()
	assert.Equal(t, before+1, testutil.ToFloat64(metrics.HindsightLiveRecallTotal.WithLabelValues(hindsightStatusSuccess)))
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
