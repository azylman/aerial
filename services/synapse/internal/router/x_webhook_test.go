package router

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pubsubtest"
)

func TestHandleXWebhookCRC(t *testing.T) {
	t.Parallel()

	const secret = "test-x-secret"
	const token = "crc-token-123"
	wantRespToken := computeXWebhookSignature(secret, []byte(token))

	tests := []struct {
		name           string
		secret         string
		path           string
		wantStatus     int
		wantRespToken  string
		wantErrContain string
	}{
		{
			name:          "valid crc on /webhooks/x",
			secret:        secret,
			path:          "/webhooks/x?crc_token=" + token,
			wantStatus:    http.StatusOK,
			wantRespToken: wantRespToken,
		},
		{
			name:          "valid crc on /api/webhooks/x",
			secret:        secret,
			path:          "/api/webhooks/x?crc_token=" + token,
			wantStatus:    http.StatusOK,
			wantRespToken: wantRespToken,
		},
		{
			name:           "missing crc_token returns 400",
			secret:         secret,
			path:           "/webhooks/x",
			wantStatus:     http.StatusBadRequest,
			wantErrContain: "crc_token",
		},
		{
			name:           "unset secret fails closed with 503",
			secret:         "",
			path:           "/webhooks/x?crc_token=" + token,
			wantStatus:     http.StatusServiceUnavailable,
			wantErrContain: "not configured",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := NewRouterServer(fixedConfig(Config{XWebhookSecret: tc.secret}), nil)
			req := httptest.NewRequest(http.MethodGet, tc.path, http.NoBody)
			w := httptest.NewRecorder()
			srv.Routes().ServeHTTP(w, req)

			require.Equal(t, tc.wantStatus, w.Code)
			var body map[string]string
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
			if tc.wantRespToken != "" {
				assert.Equal(t, tc.wantRespToken, body["response_token"])
			}
			if tc.wantErrContain != "" {
				assert.Contains(t, body["error"], tc.wantErrContain)
			}
		})
	}
}

func TestHandleXWebhook_AuthAndValidationErrors(t *testing.T) {
	t.Parallel()

	const secret = "test-x-secret"
	validBody := `{"data":{"event_type":"post.reply.create","event_uuid":"evt-1","filter":{"user_id":"111111"},"payload":{"id":"900","author_id":"222222","text":"hi"}}}`

	tests := []struct {
		name       string
		secret     string
		sigHeader  string
		sigValue   string
		body       string
		wantStatus int
	}{
		{
			name:       "unset secret fails closed with 503",
			secret:     "",
			sigHeader:  xWebhookSignatureOAuth2Header,
			sigValue:   computeXWebhookSignature(secret, []byte(validBody)),
			body:       validBody,
			wantStatus: http.StatusServiceUnavailable,
		},
		{
			name:       "missing signature returns 401",
			secret:     secret,
			body:       validBody,
			wantStatus: http.StatusUnauthorized,
		},
		{
			name:       "bad oauth2 signature returns 403",
			secret:     secret,
			sigHeader:  xWebhookSignatureOAuth2Header,
			sigValue:   "sha256=invalid",
			body:       validBody,
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "bad legacy signature returns 403",
			secret:     secret,
			sigHeader:  xWebhookSignatureLegacyHeader,
			sigValue:   "sha256=invalid",
			body:       validBody,
			wantStatus: http.StatusForbidden,
		},
		{
			name:       "invalid json returns 400",
			secret:     secret,
			sigHeader:  xWebhookSignatureOAuth2Header,
			sigValue:   computeXWebhookSignature(secret, []byte("{not-json")),
			body:       "{not-json",
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "missing event_type returns 400",
			secret:     secret,
			sigHeader:  xWebhookSignatureOAuth2Header,
			sigValue:   computeXWebhookSignature(secret, []byte(`{"for_user_id":"111111"}`)),
			body:       `{"for_user_id":"111111"}`,
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "missing target user id returns 400",
			secret:     secret,
			sigHeader:  xWebhookSignatureOAuth2Header,
			sigValue:   computeXWebhookSignature(secret, []byte(`{"event_type":"dm.received"}`)),
			body:       `{"event_type":"dm.received"}`,
			wantStatus: http.StatusBadRequest,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			memBus := pubsubtest.NewMemoryBus()
			defer memBus.Close()
			srv := NewRouterServer(fixedConfig(Config{XWebhookSecret: tc.secret}), nil)
			srv.SetEventBus(memBus)

			req := httptest.NewRequest(http.MethodPost, "/webhooks/x", strings.NewReader(tc.body))
			if tc.sigHeader != "" {
				req.Header.Set(tc.sigHeader, tc.sigValue)
			}
			w := httptest.NewRecorder()
			srv.Routes().ServeHTTP(w, req)

			assert.Equal(t, tc.wantStatus, w.Code)
		})
	}
}

func TestHandleXWebhook_EventsPublished(t *testing.T) {
	t.Parallel()

	const secret = "test-x-secret"
	accounts := map[string]string{"111111": "bot"}

	noUUIDBody := `{"event_type":"post.mention.create","for_user_id":"333333","payload":{"id":"p3","author_id":"222222","text":"hey @someone"}}`
	noUUIDSum := sha256.Sum256([]byte(noUUIDBody))
	noUUIDID := hex.EncodeToString(noUUIDSum[:])

	tests := []struct {
		name             string
		path             string
		sigHeader        string
		body             string
		wantTopic        string
		wantEventID      string
		wantEventType    string
		wantTargets      []string
		wantHeaderSubstr string
	}{
		{
			name:             "post.reply.create via oauth2 signature and ActivityStreamResponse shape",
			path:             "/webhooks/x",
			sigHeader:        xWebhookSignatureOAuth2Header,
			body:             `{"data":{"event_type":"post.reply.create","event_uuid":"evt-reply-1","created_at":"2026-12-07T18:00:00Z","filter":{"user_id":"111111"},"payload":{"id":"p1","author_id":"222222","conversation_id":"c1","text":"nice thread"}}}`,
			wantTopic:        "aerial.events.x.post_reply_create",
			wantEventID:      "evt-reply-1",
			wantEventType:    "post.reply.create",
			wantTargets:      []string{"bot", "111111"},
			wantHeaderSubstr: "conversation_id=c1",
		},
		{
			name:             "post.quote.create via legacy signature on /api/webhooks/x",
			path:             "/api/webhooks/x",
			sigHeader:        xWebhookSignatureLegacyHeader,
			body:             `{"data":{"event_type":"post.quote.create","event_uuid":"evt-quote-1","filter":{"user_id":"111111"},"payload":{"id":"p2","author_id":"222222","text":"quoting this"}}}`,
			wantTopic:        "aerial.events.x.post_quote_create",
			wantEventID:      "evt-quote-1",
			wantEventType:    "post.quote.create",
			wantTargets:      []string{"bot", "111111"},
			wantHeaderSubstr: "quoting this",
		},
		{
			name:             "post.mention.create unmapped account without event_uuid uses sha256 fallback",
			path:             "/webhooks/x",
			sigHeader:        xWebhookSignatureOAuth2Header,
			body:             noUUIDBody,
			wantTopic:        "aerial.events.x.post_mention_create",
			wantEventID:      noUUIDID,
			wantEventType:    "post.mention.create",
			wantTargets:      []string{"333333"},
			wantHeaderSubstr: "hey @someone",
		},
		{
			name:             "dm.received with top-level event_data and message_create shape",
			path:             "/webhooks/x",
			sigHeader:        xWebhookSignatureOAuth2Header,
			body:             `{"event_type":"dm.received","event_uuid":"evt-dm-1","for_user_id":"111111","event_data":{"id":"dm1","message_create":{"sender_id":"222222","message_data":{"text":"hello dm"}}}}`,
			wantTopic:        "aerial.events.x.dm_received",
			wantEventID:      "evt-dm-1",
			wantEventType:    "dm.received",
			wantTargets:      []string{"bot", "111111"},
			wantHeaderSubstr: "hello dm",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			memBus := pubsubtest.NewMemoryBus()
			defer memBus.Close()
			tracker := newEventTracker(t, memBus, "aerial.events.x.>", "test-x-webhook")

			srv := NewRouterServer(fixedConfig(Config{
				XWebhookSecret: secret,
				XAccounts:      accounts,
			}), nil)
			srv.SetEventBus(memBus)

			req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
			req.Header.Set(tc.sigHeader, computeXWebhookSignature(secret, []byte(tc.body)))
			w := httptest.NewRecorder()
			srv.Routes().ServeHTTP(w, req)

			require.Equal(t, http.StatusOK, w.Code)
			events, topics := tracker.waitEvents(t, 1)
			require.Len(t, events, 1)
			assert.Equal(t, tc.wantTopic, topics[0])
			assert.Equal(t, "x", events[0].Source)
			assert.Equal(t, tc.wantEventID, events[0].EventID)
			assert.Equal(t, tc.wantEventType, events[0].EventType)
			assert.Equal(t, tc.wantTargets, events[0].Targets)
			assert.Contains(t, events[0].ContextHeader, tc.wantHeaderSubstr)
			assert.False(t, events[0].OccurredAt.IsZero())
		})
	}
}

func TestHandleXWebhook_SelfAuthoredIgnored(t *testing.T) {
	t.Parallel()

	const secret = "test-x-secret"
	tests := []struct {
		name string
		body string
	}{
		{
			name: "self-authored post reply ignored",
			body: `{"data":{"event_type":"post.reply.create","event_uuid":"evt-self-1","filter":{"user_id":"111111"},"payload":{"id":"p1","author_id":"111111","text":"self reply"}}}`,
		},
		{
			name: "self-authored dm ignored",
			body: `{"event_type":"dm.received","event_uuid":"evt-self-2","for_user_id":"111111","event_data":{"id":"dm1","sender_id":"111111","text":"self dm"}}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			recBus := &mockEventBus{}
			srv := NewRouterServer(fixedConfig(Config{XWebhookSecret: secret}), nil)
			srv.SetEventBus(recBus)

			req := httptest.NewRequest(http.MethodPost, "/webhooks/x", strings.NewReader(tc.body))
			req.Header.Set(xWebhookSignatureOAuth2Header, computeXWebhookSignature(secret, []byte(tc.body)))
			w := httptest.NewRecorder()
			srv.Routes().ServeHTTP(w, req)

			require.Equal(t, http.StatusOK, w.Code)
			var resp map[string]string
			require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp))
			assert.Equal(t, "ignored", resp["status"])
			assert.Zero(t, recBus.publishCount())
		})
	}
}

func TestHandleXWebhook_BusFailureReturns503(t *testing.T) {
	t.Parallel()

	const secret = "test-x-secret"
	body := `{"data":{"event_type":"post.reply.create","event_uuid":"evt-fail-1","filter":{"user_id":"111111"},"payload":{"id":"p1","author_id":"222222","text":"hello"}}}`

	t.Run("nil bus returns 503", func(t *testing.T) {
		t.Parallel()
		srv := NewRouterServer(fixedConfig(Config{XWebhookSecret: secret}), nil)
		req := httptest.NewRequest(http.MethodPost, "/webhooks/x", strings.NewReader(body))
		req.Header.Set(xWebhookSignatureOAuth2Header, computeXWebhookSignature(secret, []byte(body)))
		w := httptest.NewRecorder()
		srv.Routes().ServeHTTP(w, req)
		assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	})

	t.Run("publish error returns 503", func(t *testing.T) {
		t.Parallel()
		recBus := &mockEventBus{err: errors.New("jetstream unavailable")}
		srv := NewRouterServer(fixedConfig(Config{XWebhookSecret: secret}), nil)
		srv.SetEventBus(recBus)

		req := httptest.NewRequest(http.MethodPost, "/webhooks/x", strings.NewReader(body))
		req.Header.Set(xWebhookSignatureOAuth2Header, computeXWebhookSignature(secret, []byte(body)))
		w := httptest.NewRecorder()
		srv.Routes().ServeHTTP(w, req)
		assert.Equal(t, http.StatusServiceUnavailable, w.Code)
	})
}
