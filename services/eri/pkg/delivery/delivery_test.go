package delivery

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/sanitizer"
)

type splitMessageTestCase struct {
	name       string
	text       string
	limit      int
	wantChunks int
	wantFirst  string
	wantLast   string
	checkCode  bool
}

func runSplitMessageCase(t *testing.T, tc splitMessageTestCase) {
	t.Helper()
	res := SplitMessage(tc.text, tc.limit)
	effLimit := tc.limit
	if effLimit <= 0 {
		effLimit = 2000
	}
	if tc.text == "" {
		require.Empty(t, res, "expected 0 chunks for empty input")
		return
	}
	require.GreaterOrEqual(t, len(res), tc.wantChunks, "expected at least")
	for i, chunk := range res {
		assert.LessOrEqual(t, len([]rune(chunk)), effLimit, "chunk %d exceeds limit %d: %d runes", i, effLimit, len([]rune(chunk)))
		if tc.checkCode {
			fenceCount := strings.Count(chunk, "```")
			assert.Equal(t, 0, fenceCount%2, "chunk %d has unclosed/odd code fences (%d): %q", i, fenceCount, chunk)
		}
	}
	if tc.wantFirst != "" && len(res) > 0 {
		assert.Equal(t, tc.wantFirst, res[0], "first chunk")
	}
	if tc.wantLast != "" && len(res) > 0 {
		assert.Equal(t, tc.wantLast, res[len(res)-1], "last chunk")
	}
}

func TestSplitMessage(t *testing.T) {
	t.Parallel()
	p1 := strings.Repeat("A", 1200)
	p2 := strings.Repeat("B", 1200)

	tests := []splitMessageTestCase{
		{name: "EmptyString", text: "", limit: 2000, wantChunks: 0},
		{
			name:       "ShortTextWithinLimit",
			text:       "Hello world! This is a simple test message.",
			limit:      2000,
			wantChunks: 1,
			wantFirst:  "Hello world! This is a simple test message.",
		},
		{name: "MultiParagraphExceedingLimit", text: p1 + "\n\n" + p2, limit: 2000, wantChunks: 2, wantFirst: p1, wantLast: p2},
		{name: "GiantSingleContinuousString", text: strings.Repeat("X", 4500), limit: 2000, wantChunks: 3},
		{name: "SmallLimitWordBoundary", text: "The quick brown fox jumps over the lazy dog", limit: 20, wantChunks: 3},
		{name: "UnicodeAndEmojiSafety", text: strings.Repeat("✨🌸", 1500), limit: 2000, wantChunks: 2},
		{
			name:       "MarkdownFencesSplit",
			text:       "```python\nline1 = 'hello'\nline2 = 'world'\nline3 = 'foo'\nline4 = 'bar'\n```",
			limit:      35,
			wantChunks: 2,
			checkCode:  true,
		},
		{name: "ZeroLimitDefaultsToMax", text: "Hello world with zero limit", limit: 0, wantChunks: 1, wantFirst: "Hello world with zero limit"},
		{name: "CodeBlockOverflow", text: "```go\n" + strings.Repeat("x", 100) + "\n```", limit: 40, wantChunks: 3, checkCode: true},
		{name: "LongCodeBlockLines", text: "```go\n" + strings.Repeat("x", 2500) + "\n```", limit: 2000, wantChunks: 2, checkCode: true},
		{name: "CodeBlockClosedFollowedByText", text: "```python\nprint(1)\n```\n" + strings.Repeat("A", 1990), limit: 2000, wantChunks: 2},
		{name: "ExactClosingFenceAtLimit", text: "```go\n" + strings.Repeat("x", 1990) + "\n```", limit: 2000, wantChunks: 1},
		{name: "SmallLimitCodeFence", text: "```go\n" + strings.Repeat("a", 100) + "\n```", limit: 50, wantChunks: 3, checkCode: true},
		{
			name:       "LongLineInsideCodeBlockExceedingLimit",
			text:       "```python\n" + strings.Repeat("x", 2500) + "\n```",
			limit:      500,
			wantChunks: 2,
			checkCode:  true,
		},
		{name: "ProseNearLimitBeforeOpeningFence", text: strings.Repeat("A", 1997) + "\n```go\nfmt.Println(1)\n```", limit: 2000, wantChunks: 2, wantFirst: strings.Repeat("A", 1997), wantLast: "```go\nfmt.Println(1)\n```"},
		{name: "ProseWhereOpeningFenceFitsButCodeLineDoesNot", text: strings.Repeat("A", 1989) + "\n```go\nfmt.Println(1)\n```", limit: 2000, wantChunks: 2, wantFirst: strings.Repeat("A", 1989), wantLast: "```go\nfmt.Println(1)\n```"},
		{name: "IndentedClosingFenceExceedingChunkLimit", text: "```go\n" + strings.Repeat("x", 1989) + "\n    ```", limit: 2000, wantChunks: 1, wantFirst: "```go\n" + strings.Repeat("x", 1989) + "\n```", wantLast: "```go\n" + strings.Repeat("x", 1989) + "\n```", checkCode: true},
		{name: "SingleLineInlineCodeFenceAtBoundary", text: strings.Repeat("A", 1990) + "\n```inline```\n" + strings.Repeat("B", 20), limit: 2000, wantChunks: 2, wantFirst: strings.Repeat("A", 1990), wantLast: "```inline```\n" + strings.Repeat("B", 20)},
		{name: "FenceWithLongLanguageTagAtSmallLimit", text: "```javascript\nconsole.log(1)\n```", limit: 12, wantChunks: 2, checkCode: true},
		{
			name:       "NestedListKeepsParentHeaderWithSubbullets",
			text:       strings.Repeat("A", 1930) + "\n- **Core Daemons**:\n  - **coven**: cpu = 100\n  - **hangar**: cpu = 100\n  - **agentsview**: cpu = 1000",
			limit:      2000,
			wantChunks: 2,
			wantFirst:  strings.Repeat("A", 1930),
			wantLast:   "- **Core Daemons**:\n  - **coven**: cpu = 100\n  - **hangar**: cpu = 100\n  - **agentsview**: cpu = 1000",
		},
		{
			name:       "OversizedSublistKeepsFirstChildAndDedentsOrphanChunk",
			text:       strings.Repeat("A", 35) + "\n- **Parent**:\n  1. " + strings.Repeat("B", 20) + "\n  2. " + strings.Repeat("C", 20) + "\n    - nested\n\n  3. " + strings.Repeat("D", 10),
			limit:      60,
			wantChunks: 3,
			wantFirst:  strings.Repeat("A", 35),
			wantLast:   "2. " + strings.Repeat("C", 20) + "\n  - nested\n\n3. " + strings.Repeat("D", 10),
		},
		{
			name:       "DeepToShallowOrphanSublistRatchetsDedent",
			text:       "  \n    * deep item\n  - shallow sibling\n    - child of sibling\nNormal line",
			limit:      2000,
			wantChunks: 1,
			wantFirst:  "* deep item\n- shallow sibling\n  - child of sibling\nNormal line",
		},
		{
			name:       "ThreeLevelNestedListExceedingLimitDoesNotOrphanParent",
			text:       strings.Repeat("A", 35) + "\n- **Parent**:\n  - **Subparent**:\n    - **Grandchild**:" + strings.Repeat("x", 15),
			limit:      60,
			wantChunks: 3,
			wantFirst:  strings.Repeat("A", 35),
			wantLast:   "- **Grandchild**:" + strings.Repeat("x", 15),
		},
		{
			name:       "OversizedSublistWhereEvenFirstChildExceedsLimit",
			text:       strings.Repeat("A", 10) + "\n- **Parent**:\n  - " + strings.Repeat("B", 60),
			limit:      30,
			wantChunks: 3,
			wantFirst:  strings.Repeat("A", 10) + "\n- **Parent**:",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runSplitMessageCase(t, tc)
		})
	}
}

// mockRoundTripper is the closure transport media_test.go uses for its internal HTTP client.
type mockRoundTripper struct {
	roundTrip func(req *http.Request) (*http.Response, error)
}

func (m *mockRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return m.roundTrip(req)
}

// deliveryRoute is one scripted Discord REST response.
type deliveryRoute struct {
	status int // 0 means 200
	body   string
	err    error // transport error instead of a response
}

// deliveryRequest is one request the fake Discord API received.
type deliveryRequest struct {
	Method, Path, ContentType, Body string
}

// deliveryAPI is a declarative fake Discord REST API: routes are keyed by exact URL path and
// every other request gets the default route. It records every request.
type deliveryAPI struct {
	def    deliveryRoute
	routes map[string]deliveryRoute

	mu       sync.Mutex
	requests []deliveryRequest
}

func (f *deliveryAPI) RoundTrip(req *http.Request) (*http.Response, error) {
	var body []byte
	if req.Body != nil {
		var err error
		body, err = io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
	}
	f.mu.Lock()
	f.requests = append(f.requests, deliveryRequest{
		Method:      req.Method,
		Path:        req.URL.Path,
		ContentType: req.Header.Get("Content-Type"),
		Body:        string(body),
	})
	f.mu.Unlock()
	route, ok := f.routes[req.URL.Path]
	if !ok {
		route = f.def
	}
	if route.err != nil {
		return nil, route.err
	}
	status := route.status
	if status == 0 {
		status = http.StatusOK
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(route.body)), Header: make(http.Header)}, nil
}

// session returns a bot session whose REST calls go to the fake.
func (f *deliveryAPI) session() *discordgo.Session {
	s, err := discordgo.New("Bot mock_token")
	if err != nil {
		panic(err)
	}
	s.Client = &http.Client{Transport: f}
	return s
}

// payloads returns the non-empty request bodies in order.
func (f *deliveryAPI) payloads() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, r := range f.requests {
		if r.Body != "" {
			out = append(out, r.Body)
		}
	}
	return out
}

func (f *deliveryAPI) last() deliveryRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.requests) == 0 {
		return deliveryRequest{}
	}
	return f.requests[len(f.requests)-1]
}

// deliverySession returns nil when nilSession is set, else a session on api (a default 200
// message API when api is nil).
func deliverySession(nilSession bool, api **deliveryAPI) *discordgo.Session {
	if *api == nil {
		*api = &deliveryAPI{def: deliveryRoute{body: messageResponse}}
	}
	if nilSession {
		return nil
	}
	return (*api).session()
}

func checkDeliveryErr(t *testing.T, err error, wantErr string) bool {
	t.Helper()
	if wantErr == "" {
		require.NoError(t, err, "unexpected")
		return false
	}
	require.ErrorContains(t, err, wantErr)
	return true
}

const dummyOutboundSecret = "plain-dummy-outbound-secret"

func registerDummyOutboundSecret(t *testing.T) {
	t.Helper()
	sanitizer.RegisterSensitiveTokens(dummyOutboundSecret)
	t.Cleanup(sanitizer.ResetSensitiveTokensForTest)
}

// assertNoSecret fails when any recorded payload carries the registered outbound secret.
func assertNoSecret(t *testing.T, payloads []string) {
	t.Helper()
	for i, p := range payloads {
		assert.NotContains(t, p, dummyOutboundSecret, "payload %d leaked secret: %s", i, p)
	}
}

const (
	messageResponse = `{"id":"msg-1","channel_id":"ch-1","content":"ok"}`
	threadResponse  = `{"id":"th-1","type":11,"name":"t"}`
)

func TestSendMessageWithAttachments(t *testing.T) {
	registerDummyOutboundSecret(t)
	att := []*Attachment{{Filename: "img.png", ContentType: "image/png", Data: []byte("fake png")}}
	failAPI := func() *deliveryAPI {
		return &deliveryAPI{def: deliveryRoute{status: http.StatusBadRequest, body: `{"message":"Missing permissions","code":50013}`}}
	}
	tests := []struct {
		name            string
		nilSession      bool
		api             *deliveryAPI // nil means a 200 message API
		channelID       string
		text            string
		attachments     []*Attachment
		replyToID       string
		wantErr         string
		wantPayloads    int
		wantFirst       string // substring of payload[0]
		wantFirstRef    string // message_reference id expected on payload[0]
		wantSecondNoRef bool
	}{
		{name: "NilSession", nilSession: true, channelID: "12345", text: "hello", wantErr: "discord session is nil"},
		{name: "SingleMessageNoReply", channelID: "12345", text: "Hello world", wantPayloads: 1, wantFirst: `"content":"Hello world"`},
		{name: "SingleMessageWithReplyRef", channelID: "12345", text: "Hello reply", replyToID: "9876543210", wantPayloads: 1, wantFirstRef: `"message_id":"9876543210"`},
		{
			name: "MultiChunkAttachmentsAndReplyOnFirstChunkOnly", channelID: "12345", text: strings.Repeat("A", 2500), attachments: att, replyToID: "9876543210",
			wantPayloads: 2, wantFirstRef: `"message_id":"9876543210"`, wantSecondNoRef: true,
		},
		{name: "AttachmentsOnlyWithReplyRef", channelID: "12345", attachments: att, replyToID: "1122334455", wantPayloads: 1, wantFirstRef: `"message_id":"1122334455"`},
		{name: "WhitespaceReplyIDIgnored", channelID: "12345", text: "Hello", replyToID: "   ", wantPayloads: 1},
		{name: "EmptyTextAndEmptyAttachments", channelID: "12345"},
		{name: "EmptyChannelIDError", text: "hello", wantErr: "channelID cannot be empty"},
		{name: "APITextSendFailure", api: failAPI(), channelID: "12345", text: "Hello fail", wantErr: "failed to send message chunk 0", wantPayloads: 1},
		{name: "APIAttachmentOnlySendFailure", api: failAPI(), channelID: "12345", attachments: att, wantErr: "failed to send attachments", wantPayloads: 1},
		{name: "SecretMaskedInMessage", channelID: "ch-1", text: "here is the key: " + dummyOutboundSecret, wantPayloads: 1, wantFirst: "here is the key: [REDACTED]"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sess := deliverySession(tc.nilSession, &tc.api)
			err := SendMessageWithAttachments(sess, tc.channelID, tc.text, tc.attachments, tc.replyToID)
			checkDeliveryErr(t, err, tc.wantErr)
			payloads := tc.api.payloads()
			assertNoSecret(t, payloads)
			require.Len(t, payloads, tc.wantPayloads, "payloads")
			if tc.wantPayloads == 0 {
				return
			}
			assert.Contains(t, payloads[0], `"flags":4`, "payload[0] missing flags:4")
			assert.Contains(t, payloads[0], tc.wantFirst, "payload[0] missing")
			if tc.wantFirstRef == "" {
				assert.NotContains(t, payloads[0], `"message_reference"`, "payload[0] should omit message_reference")
			} else {
				assert.Contains(t, payloads[0], tc.wantFirstRef, "payload[0] missing reference")
				assert.Contains(t, payloads[0], `"fail_if_not_exists":false`, "payload[0] missing fail_if_not_exists:false")
			}
			if tc.wantSecondNoRef {
				assert.NotContains(t, payloads[1], `"message_reference"`, "payload[1] should omit message_reference")
			}
		})
	}
}

func TestTurnChunkNonce(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		turnID     string
		chunkIndex int
		wantEmpty  bool
	}{
		{name: "EmptyTurnID", turnID: "", chunkIndex: 0, wantEmpty: true},
		{name: "WhitespaceTurnID", turnID: "   \t\n", chunkIndex: 0, wantEmpty: true},
		{name: "ChunkZero", turnID: "turn-abc-123", chunkIndex: 0},
		{name: "ChunkOne", turnID: "turn-abc-123", chunkIndex: 1},
		{name: "DifferentTurnID", turnID: "turn-xyz-999", chunkIndex: 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := TurnChunkNonce(tc.turnID, tc.chunkIndex)
			if tc.wantEmpty {
				assert.Empty(t, got)
				return
			}
			assert.Len(t, got, 24, "nonce must fit within Discord's 25-char limit")
			assert.Regexp(t, `^[0-9a-f]{24}$`, got, "nonce must be lowercase hex")
			assert.Equal(t, got, TurnChunkNonce(tc.turnID, tc.chunkIndex), "nonce must be deterministic")
		})
	}

	// Verify distinctness across chunks and turn IDs.
	n0 := TurnChunkNonce("turn-abc-123", 0)
	n1 := TurnChunkNonce("turn-abc-123", 1)
	nOther := TurnChunkNonce("turn-xyz-999", 0)
	assert.NotEqual(t, n0, n1)
	assert.NotEqual(t, n0, nOther)
}

func decodeRecordedPayloadJSON(t *testing.T, req deliveryRequest) (discordNonceMessagePayload, []string) {
	t.Helper()
	if strings.HasPrefix(req.ContentType, "multipart/form-data") {
		mediaType, params, err := mime.ParseMediaType(req.ContentType)
		require.NoError(t, err)
		require.Equal(t, "multipart/form-data", mediaType)
		mr := multipart.NewReader(strings.NewReader(req.Body), params["boundary"])
		var payload discordNonceMessagePayload
		var filenames []string
		var gotJSON bool
		for {
			part, err := mr.NextPart()
			if errors.Is(err, io.EOF) {
				break
			}
			require.NoError(t, err)
			data, err := io.ReadAll(part)
			require.NoError(t, err)
			if part.FormName() == "payload_json" {
				require.NoError(t, json.Unmarshal(data, &payload))
				gotJSON = true
			} else if part.FileName() != "" {
				filenames = append(filenames, part.FileName())
			}
		}
		require.True(t, gotJSON, "multipart request missing payload_json")
		return payload, filenames
	}

	var payload discordNonceMessagePayload
	require.NoError(t, json.Unmarshal([]byte(req.Body), &payload))
	return payload, nil
}

func TestSendMessageWithOptions(t *testing.T) {
	att := []*Attachment{{Filename: "img.png", ContentType: "image/png", Data: []byte("fake png")}}
	failAPI := func() *deliveryAPI {
		return &deliveryAPI{def: deliveryRoute{status: http.StatusBadRequest, body: `{"message":"Bad Request","code":50035}`}}
	}

	tests := []struct {
		name           string
		api            *deliveryAPI
		text           string
		opts           SendOptions
		wantErr        string
		wantRequests   int
		wantEnforce    bool
		wantFirstRef   string
		wantSecondFile string
	}{
		{
			name:         "EmptyNonceKeyOmitsNonce",
			text:         "hello",
			opts:         SendOptions{NonceKey: ""},
			wantRequests: 1,
			wantEnforce:  false,
		},
		{
			name:         "WhitespaceNonceKeyOmitsNonce",
			text:         "hello",
			opts:         SendOptions{NonceKey: "   "},
			wantRequests: 1,
			wantEnforce:  false,
		},
		{
			name:         "JSONOnlyWithNonceAndReply",
			text:         "hello nonce",
			opts:         SendOptions{NonceKey: "turn-json-1", ReplyToMessageID: "msg-99"},
			wantRequests: 1,
			wantEnforce:  true,
			wantFirstRef: "msg-99",
		},
		{
			name:           "MultipartAttachmentOnlyWithNonce",
			text:           "",
			opts:           SendOptions{NonceKey: "turn-att-1", Attachments: att, ReplyToMessageID: "msg-77"},
			wantRequests:   1,
			wantEnforce:    true,
			wantFirstRef:   "msg-77",
			wantSecondFile: "img.png",
		},
		{
			name:           "MultiChunkWithAttachmentsDistinctNonces",
			text:           strings.Repeat("A", 2500),
			opts:           SendOptions{NonceKey: "turn-multi-1", Attachments: att, ReplyToMessageID: "msg-55"},
			wantRequests:   2,
			wantEnforce:    true,
			wantFirstRef:   "msg-55",
			wantSecondFile: "img.png",
		},
		{
			name:         "APIErrorWithNonce",
			api:          failAPI(),
			text:         "fail",
			opts:         SendOptions{NonceKey: "turn-err-1"},
			wantErr:      "failed to send message chunk 0",
			wantRequests: 1,
		},
		{
			name:         "APIAttachmentErrorWithNonce",
			api:          failAPI(),
			opts:         SendOptions{NonceKey: "turn-err-2", Attachments: att},
			wantErr:      "failed to send attachments",
			wantRequests: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sess := deliverySession(false, &tc.api)
			err := SendMessageWithOptions(sess, "chan-1", tc.text, tc.opts)
			if checkDeliveryErr(t, err, tc.wantErr) {
				return
			}

			tc.api.mu.Lock()
			reqs := append([]deliveryRequest(nil), tc.api.requests...)
			tc.api.mu.Unlock()
			require.Len(t, reqs, tc.wantRequests)

			if !tc.wantEnforce {
				assert.NotContains(t, reqs[0].Body, `"nonce"`)
				assert.NotContains(t, reqs[0].Body, `"enforce_nonce"`)
				return
			}

			seenNonces := make(map[string]struct{}, len(reqs))
			for i, req := range reqs {
				payload, files := decodeRecordedPayloadJSON(t, req)
				assert.Equal(t, discordgo.MessageFlagsSuppressEmbeds, payload.Flags)
				assert.True(t, payload.EnforceNonce, "chunk %d enforce_nonce", i)
				assert.Equal(t, TurnChunkNonce(tc.opts.NonceKey, i), payload.Nonce, "chunk %d nonce", i)
				_, dup := seenNonces[payload.Nonce]
				assert.False(t, dup, "duplicate nonce across chunks: %s", payload.Nonce)
				seenNonces[payload.Nonce] = struct{}{}

				if i == 0 && tc.wantFirstRef != "" {
					require.NotNil(t, payload.MessageReference)
					assert.Equal(t, tc.wantFirstRef, payload.MessageReference.MessageID)
				} else {
					assert.Nil(t, payload.MessageReference, "chunk %d should not carry message_reference", i)
				}

				if i == len(reqs)-1 && tc.wantSecondFile != "" {
					assert.Equal(t, []string{tc.wantSecondFile}, files)
				} else {
					assert.Empty(t, files)
				}
			}
		})
	}
}

func TestStartTyping(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		nilSession   bool
		channelID    string
		api          *deliveryAPI
		wantRequests int
	}{
		{name: "NilSession", nilSession: true, channelID: "12345"},
		{name: "EmptyChannel", channelID: "", api: &deliveryAPI{def: deliveryRoute{status: http.StatusNoContent}}},
		{name: "TypingSent", channelID: "12345", api: &deliveryAPI{def: deliveryRoute{status: http.StatusNoContent}}, wantRequests: 1},
		{name: "TypingErrorOnlyLogged", channelID: "chan-typing-error", api: &deliveryAPI{def: deliveryRoute{err: errors.New("simulated network typing failure")}}, wantRequests: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sess := deliverySession(tc.nilSession, &tc.api)
			stop := StartTyping(sess, tc.channelID)
			require.NotNil(t, stop, "StartTyping returned a nil stop function")
			stop()
			stop() // repeated stops are safe
			tc.api.mu.Lock()
			got := len(tc.api.requests)
			tc.api.mu.Unlock()
			assert.Equal(t, tc.wantRequests, got, "typing requests")
		})
	}
}

// resolveStateGuild is the cached guild ResolveChannelByNameOrID rows find channels in.
func resolveStateGuild() *discordgo.Guild {
	return &discordgo.Guild{ID: "guild-1", Channels: []*discordgo.Channel{
		{ID: "chan-general", Name: "general"},
		{ID: "chan-aerial-dev", Name: "aerial-dev"},
		{ID: "chan-alerts", Name: "aerial-alerts"},
	}}
}

func TestResolveChannelByNameOrID(t *testing.T) {
	t.Parallel()
	emptyGuilds := func() *deliveryAPI { return &deliveryAPI{def: deliveryRoute{body: `[]`}} }
	tests := []struct {
		name       string
		nilSession bool
		inState    bool // seed resolveStateGuild into the session state
		api        *deliveryAPI
		in         string
		want       string
		wantErr    string
	}{
		{name: "NilSession", nilSession: true, in: "aerial-dev", wantErr: "discord session is nil"},
		{name: "Empty", api: emptyGuilds(), in: "", wantErr: "cannot be empty"},
		{name: "BareHash", api: emptyGuilds(), in: "#", wantErr: "cannot be empty"},
		{name: "Snowflake", api: emptyGuilds(), in: "123456789012345678", want: "123456789012345678"},
		{name: "StateName", inState: true, api: emptyGuilds(), in: "aerial-dev", want: "chan-aerial-dev"},
		{name: "StateHashName", inState: true, api: emptyGuilds(), in: "#aerial-dev", want: "chan-aerial-dev"},
		{name: "StateCaseInsensitive", inState: true, api: emptyGuilds(), in: "#AERIAL-DEV", want: "chan-aerial-dev"},
		{name: "NotFound", inState: true, api: emptyGuilds(), in: "non-existent-channel", wantErr: `channel "non-existent-channel" not found`},
		{
			name: "RESTFallback", in: "remote-channel", want: "chan-remote-999",
			api: &deliveryAPI{def: deliveryRoute{status: http.StatusNotFound, body: `{"message":"Not found"}`}, routes: map[string]deliveryRoute{
				"/api/v9/users/@me/guilds":     {body: `[{"id":"g100","name":"Guild"}]`},
				"/api/v9/guilds/g100/channels": {body: `[{"id":"chan-remote-999","name":"remote-channel"}]`},
			}},
		},
		{
			name: "RESTGuildChannelsErrorSkipsGuild", in: "any-channel", wantErr: `channel "any-channel" not found`,
			api: &deliveryAPI{def: deliveryRoute{status: http.StatusNotFound, body: `{"message":"not found"}`}, routes: map[string]deliveryRoute{
				"/api/v9/users/@me/guilds":      {body: `[{"id":"g-err","name":"Error Guild"}]`},
				"/api/v9/guilds/g-err/channels": {err: errors.New("guild channels fetch failed")},
			}},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sess := deliverySession(tc.nilSession, &tc.api)
			if tc.inState {
				err := sess.State.GuildAdd(resolveStateGuild())
				require.NoError(t, err, "GuildAdd")
			}
			got, err := ResolveChannelByNameOrID(sess, tc.in)
			if checkDeliveryErr(t, err, tc.wantErr) {
				return
			}
			assert.Equal(t, tc.want, got, "ResolveChannelByNameOrID(%q) = %q, want %q", tc.in, got, tc.want)
		})
	}
}

func TestSendSystemAlert(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		nilSession  bool
		api         *deliveryAPI
		channel     string
		wantErr     string
		wantPayload string
	}{
		{name: "NilSession", nilSession: true, channel: "aerial-dev", wantErr: "discord session is nil"},
		{name: "ChannelNotFound", api: &deliveryAPI{def: deliveryRoute{body: `[]`}}, channel: "missing-chan", wantErr: `failed to resolve system alert channel "missing-chan"`},
		{name: "Delivered", channel: "aerial-alerts", wantPayload: `Aerial System Alert: System Alert**\n\nEverything operational`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sess := deliverySession(tc.nilSession, &tc.api)
			if sess != nil {
				err := sess.State.GuildAdd(resolveStateGuild())
				require.NoError(t, err, "GuildAdd")
			}
			err := SendSystemAlert(sess, tc.channel, " System Alert ", " Everything operational ")
			if checkDeliveryErr(t, err, tc.wantErr) {
				return
			}
			got := tc.api.last()
			assert.Equal(t, "/api/v9/channels/chan-alerts/messages", got.Path, "alert request")
			assert.Contains(t, got.Body, tc.wantPayload, "alert request")
		})
	}
}

func TestEditMessage(t *testing.T) {
	registerDummyOutboundSecret(t)
	tests := []struct {
		name        string
		nilSession  bool
		channelID   string
		messageID   string
		text        string
		wantErr     string
		wantPayload string
	}{
		{name: "NilSession", nilSession: true, channelID: "ch1", messageID: "msg1", text: "hello", wantErr: "discord session is nil"},
		{name: "EmptyChannel", messageID: "msg1", text: "hello", wantErr: "channelID cannot be empty"},
		{name: "EmptyMessage", channelID: "ch1", text: "hello", wantErr: "messageID cannot be empty"},
		{name: "BlankText", channelID: "ch1", messageID: "msg1", text: "   ", wantErr: "text cannot be empty"},
		{name: "Edited", channelID: "ch1", messageID: "msg1", text: "updated text", wantPayload: `"content":"updated text"`},
		{name: "TruncatedToDiscordLimit", channelID: "ch1", messageID: "msg1", text: strings.Repeat("A", 2500), wantPayload: `"content":"` + strings.Repeat("A", 2000) + `"`},
		{name: "SecretMaskedInEdit", channelID: "ch1", messageID: "msg1", text: "updated key: " + dummyOutboundSecret, wantPayload: "updated key: [REDACTED]"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var api *deliveryAPI
			sess := deliverySession(tc.nilSession, &api)
			if checkDeliveryErr(t, EditMessage(sess, tc.channelID, tc.messageID, tc.text), tc.wantErr) {
				return
			}
			got := api.last()
			assertNoSecret(t, []string{got.Body})
			assert.Equal(t, http.MethodPatch, got.Method, "edit request")
			assert.Equal(t, "/api/v9/channels/ch1/messages/msg1", got.Path, "edit request")
			assert.Contains(t, got.Body, `"flags":4`, "edit body")
			assert.Contains(t, got.Body, tc.wantPayload, "edit body")
		})
	}
}

func TestDeleteMessage(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		nilSession bool
		channelID  string
		messageID  string
		wantErr    string
	}{
		{name: "NilSession", nilSession: true, channelID: "ch1", messageID: "msg1", wantErr: "discord session is nil"},
		{name: "EmptyChannel", messageID: "msg1", wantErr: "channelID cannot be empty"},
		{name: "EmptyMessage", channelID: "ch1", wantErr: "messageID cannot be empty"},
		{name: "Deleted", channelID: "ch1", messageID: "msg1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			api := &deliveryAPI{def: deliveryRoute{status: http.StatusNoContent}}
			sess := deliverySession(tc.nilSession, &api)
			if checkDeliveryErr(t, DeleteMessage(sess, tc.channelID, tc.messageID), tc.wantErr) {
				return
			}
			got := api.last()
			assert.Equal(t, http.MethodDelete, got.Method, "delete request")
			assert.Equal(t, "/api/v9/channels/ch1/messages/msg1", got.Path, "delete request")
		})
	}
}

func TestErrorClassifiers(t *testing.T) {
	t.Parallel()
	restStatus := func(code int) error { return &discordgo.RESTError{Response: &http.Response{StatusCode: code}} }
	restCode := func(code int) error {
		return &discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusBadRequest}, Message: &discordgo.APIErrorMessage{Code: code}}
	}
	tests := []struct {
		name           string
		err            error
		wantNotFound   bool
		wantArchived   bool
		wantPermission bool
	}{
		{"nil", nil, false, false, false},
		{"unrelated", errors.New("connection reset by peer"), false, false, false},
		{"text 10008 unknown message", errors.New("HTTP 404 Not Found, 10008 Unknown Message"), true, false, false},
		{"text 50083 archived", errors.New("HTTP 400 Bad Request, 50083 Thread is archived"), false, true, false},
		{"text 50084 locked", errors.New("HTTP 403 Forbidden, 50084 Thread is locked"), false, true, true},
		{"text 403", errors.New("HTTP 403 Forbidden"), false, false, true},
		{"text 50001 missing access", errors.New("HTTP 403 Forbidden, 50001 Missing Access"), false, false, true},
		{"text 50013 missing permissions", errors.New("HTTP 403 Forbidden, 50013 Missing Permissions"), false, false, true},
		{"REST 404", restStatus(http.StatusNotFound), true, false, false},
		{"REST 10008", restCode(10008), true, false, false},
		{"REST 50083", restCode(50083), false, true, false},
		{"REST 50084", restCode(50084), false, true, false},
		{"REST 403", restStatus(http.StatusForbidden), false, false, true},
		{"REST 50001", restCode(50001), false, false, true},
		{"REST 50013", restCode(50013), false, false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := IsMessageNotFoundError(tc.err)
			assert.Equal(t, tc.wantNotFound, got, "IsMessageNotFoundError")
			got = IsThreadArchivedOrLockedError(tc.err)
			assert.Equal(t, tc.wantArchived, got, "IsThreadArchivedOrLockedError")
			got = IsPermissionError(tc.err)
			assert.Equal(t, tc.wantPermission, got, "IsPermissionError")
		})
	}
}

func TestRedactOutbound(t *testing.T) {
	registerDummyOutboundSecret(t)
	t.Setenv("AERIAL_EGRESS_PROXY_URL", "")
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"empty", "", ""},
		{"clean text passes through", "deploy finished", "deploy finished"},
		{"registered secret masked", "key " + dummyOutboundSecret + " here", "key [REDACTED] here"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := RedactOutbound(tc.input)
			assert.Equal(t, tc.want, got, "RedactOutbound(%q) = %q, want %q", tc.input, got, tc.want)
		})
	}

	t.Run("remote redaction 200 OK", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, http.MethodPost, r.Method)
			assert.Equal(t, "/internal/guard/redact", r.URL.Path)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"text":"remote [REDACTED] ok"}`))
		}))
		t.Cleanup(srv.Close)
		t.Setenv("AERIAL_EGRESS_PROXY_URL", srv.URL+"/")
		assert.Equal(t, "remote [REDACTED] ok", RedactOutbound("secret text"))
		assert.Equal(t, "", RedactOutbound(""))
	})

	t.Run("remote redaction 503 fails closed", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		t.Cleanup(srv.Close)
		t.Setenv("AERIAL_EGRESS_PROXY_URL", srv.URL)
		assert.Equal(t, redactUnavailableNotice, RedactOutbound("secret text"))
	})

	t.Run("remote redaction invalid json fails closed", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`not-json`))
		}))
		t.Cleanup(srv.Close)
		t.Setenv("AERIAL_EGRESS_PROXY_URL", srv.URL)
		assert.Equal(t, redactUnavailableNotice, RedactOutbound("secret text"))
	})

	t.Run("remote redaction unreachable fails closed", func(t *testing.T) {
		t.Setenv("AERIAL_EGRESS_PROXY_URL", "http://127.0.0.1:1")
		assert.Equal(t, redactUnavailableNotice, RedactOutbound("secret text"))
	})
}

func TestSendSingleMessage(t *testing.T) {
	registerDummyOutboundSecret(t)
	tests := []struct {
		name       string
		nilSession bool
		channelID  string
		text       string
		wantID     string
		wantErr    string
		wantSubstr string
	}{
		{name: "nil session", nilSession: true, channelID: "ch-1", text: "hi", wantErr: "discord session is nil"},
		{name: "empty channel", text: "hi", wantErr: "channelID cannot be empty"},
		{name: "secret masked in status message", channelID: "ch-1", text: "status " + dummyOutboundSecret, wantID: "msg-1", wantSubstr: "status [REDACTED]"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var api *deliveryAPI
			id, err := SendSingleMessage(deliverySession(tc.nilSession, &api), tc.channelID, tc.text)
			if checkDeliveryErr(t, err, tc.wantErr) {
				return
			}
			assert.Equal(t, tc.wantID, id, "SendSingleMessage id")
			body := api.last().Body
			assertNoSecret(t, []string{body})
			assert.Contains(t, body, tc.wantSubstr, "payload missing")
		})
	}
}

func TestStartMessageThread(t *testing.T) {
	registerDummyOutboundSecret(t)
	tests := []struct {
		name       string
		nilSession bool
		title      string
		wantID     string
		wantErr    string
		wantSubstr string
	}{
		{name: "nil session", nilSession: true, title: "t", wantErr: "discord session is nil"},
		{name: "secret masked in thread title", title: "Title " + dummyOutboundSecret, wantID: "th-1", wantSubstr: "Title [REDACTED]"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			api := &deliveryAPI{def: deliveryRoute{body: threadResponse}}
			ch, err := StartMessageThread(deliverySession(tc.nilSession, &api), "ch-1", "msg-1", tc.title)
			if checkDeliveryErr(t, err, tc.wantErr) {
				return
			}
			require.NotNil(t, ch, "StartMessageThread channel")
			require.Equal(t, tc.wantID, ch.ID, "StartMessageThread channel")
			body := api.last().Body
			assertNoSecret(t, []string{body})
			assert.Contains(t, body, tc.wantSubstr, "payload missing")
		})
	}
}

func TestStartThread(t *testing.T) {
	registerDummyOutboundSecret(t)
	tests := []struct {
		name       string
		nilSession bool
		title      string
		wantID     string
		wantErr    string
		wantSubstr string
	}{
		{name: "nil session", nilSession: true, title: "t", wantErr: "discord session is nil"},
		{name: "secret masked in standalone thread title", title: "Routine " + dummyOutboundSecret, wantID: "th-1", wantSubstr: "Routine [REDACTED]"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			api := &deliveryAPI{def: deliveryRoute{body: threadResponse}}
			ch, err := StartThread(deliverySession(tc.nilSession, &api), "ch-1", tc.title)
			if checkDeliveryErr(t, err, tc.wantErr) {
				return
			}
			require.NotNil(t, ch, "StartThread channel")
			require.Equal(t, tc.wantID, ch.ID, "StartThread channel")
			body := api.last().Body
			assertNoSecret(t, []string{body})
			assert.Contains(t, body, tc.wantSubstr, "payload missing")
		})
	}
}
