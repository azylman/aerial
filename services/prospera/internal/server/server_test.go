package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genai"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/services/prospera/internal/config"
	"github.com/azylman/aerial/services/prospera/internal/delivery"
	"github.com/azylman/aerial/services/prospera/internal/fakes"
	"github.com/azylman/aerial/services/prospera/internal/gemini"
	"github.com/azylman/aerial/services/prospera/internal/mediastream"
	"github.com/azylman/aerial/services/prospera/internal/model"
	voiceStore "github.com/azylman/aerial/services/prospera/internal/store"
	"github.com/azylman/aerial/services/prospera/internal/tools"
	"github.com/azylman/aerial/services/prospera/internal/twilio"
)

// ---- webhook/route tests (moved from root server_test.go) ----

func setupTestServer() (*Server, *fakes.FakeStore, *config.Config) {
	cfg := &config.Config{
		Port:                  "4019",
		TwilioAuthToken:       "secret-token-123",
		TwilioFromNumber:      "+15105550100",
		PublicWebhookBaseURL:  "https://webhooks.example.com",
		DefaultDiscordChannel: "prospera",
		CallbackWindowMinutes: 10080,
		AllowFrom:             []string{"+15105550111"},
	}

	store := fakes.NewFakeStore()
	twilioMock := &fakes.FakeTwilio{
		AudioData:   []byte("test-audio"),
		ContentType: "audio/wav",
	}
	tokenMgr := twilio.NewStreamTokenManager(time.Now, nil)
	sessionMgr := mediastream.NewCallSessionManager(fakes.StaticConfig{Cfg: cfg}, store, twilioMock, nil, tokenMgr,
		mediastream.WithSessionFactory(newProsperaMediaSession),
	)
	reporter := delivery.NewReporter(fakes.StaticConfig{Cfg: cfg}, store, twilioMock)

	server := NewServer(newTestConfigSource(cfg), store, twilioMock, tokenMgr, sessionMgr, reporter)
	return server, store, cfg
}

type threeTierInboundTestCase struct {
	name         string
	form         url.Values
	validSig     bool
	wantCode     int
	wantBodySub  string
	wantCallTier string
}

func TestTwilioVoiceWebhook_ThreeTierInbound(t *testing.T) {
	t.Parallel()

	server, store, cfg := setupTestServer()
	mux := server.Routes()

	// Pre-populate outbound call dialed 3 days ago for Tier 2 test
	require.NoError(t, store.CreateOutboundCall(context.Background(), model.VoiceCall{
		CallID: "call-out-prior", Direction: "outbound", FromNumber: cfg.TwilioFromNumber, ToNumber: "+15105550222",
		State: "completed", ReportStatus: "delivered", StartedAt: time.Now().UTC().Add(-72 * time.Hour), UpdatedAt: time.Now().UTC().Add(-72 * time.Hour),
		Brief: model.CallBrief{Task: "Dentist appointment confirmation"},
	}, 5), "CreateOutboundCall(call-out-prior)")

	// Pre-populate an outbound call waiting for connect
	require.NoError(t, store.CreateOutboundCall(context.Background(), model.VoiceCall{
		CallID: "call-out-active", ProviderCallSID: "CA-out-123", Direction: "outbound", FromNumber: cfg.TwilioFromNumber,
		ToNumber: "+15105550333", State: "initiated", ReportStatus: "pending", StartedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}, 5), "CreateOutboundCall(call-out-active)")

	tests := []threeTierInboundTestCase{
		{
			name: "invalid twilio signature returns forbidden",
			form: url.Values{
				"CallSid": []string{"CA-untrusted"},
				"From":    []string{"+15105550111"},
				"To":      []string{cfg.TwilioFromNumber},
			},
			validSig: false,
			wantCode: http.StatusForbidden,
		},
		{
			name: "outbound call answer returns stream twiml",
			form: url.Values{
				"CallSid":   []string{"CA-out-123"},
				"Direction": []string{"outbound-api"},
				"From":      []string{cfg.TwilioFromNumber},
				"To":        []string{"+15105550333"},
			},
			validSig:    true,
			wantCode:    http.StatusOK,
			wantBodySub: "<Connect>",
		},
		{
			name: "tier 1 allowlist caller returns stream twiml",
			form: url.Values{
				"CallSid": []string{"CA-in-tier1"},
				"From":    []string{"+15105550111"},
				"To":      []string{cfg.TwilioFromNumber},
			},
			validSig:     true,
			wantCode:     http.StatusOK,
			wantBodySub:  "<Connect>",
			wantCallTier: "tier1",
		},
		{
			name: "tier 2 7-day callback caller returns stream twiml with callback brief",
			form: url.Values{
				"CallSid": []string{"CA-in-tier2"},
				"From":    []string{"+15105550222"},
				"To":      []string{cfg.TwilioFromNumber},
			},
			validSig:     true,
			wantCode:     http.StatusOK,
			wantBodySub:  "<Connect>",
			wantCallTier: "tier2",
		},
		{
			name: "tier 3 unknown caller returns voicemail record twiml",
			form: url.Values{
				"CallSid": []string{"CA-in-tier3"},
				"From":    []string{"+15105550999"},
				"To":      []string{cfg.TwilioFromNumber},
			},
			validSig:     true,
			wantCode:     http.StatusOK,
			wantBodySub:  "<Record",
			wantCallTier: "tier3",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runThreeTierInboundCase(t, tc, cfg, mux, store)
		})
	}
}

func runThreeTierInboundCase(t *testing.T, tc threeTierInboundTestCase, cfg *config.Config, mux http.Handler, store *fakes.FakeStore) {
	t.Helper()
	path := "/api/webhooks/twilio/voice"
	fullURL := cfg.PublicWebhookBaseURL + path

	sig := "invalid-signature"
	if tc.validSig {
		sig = fakes.TwilioSignature(cfg.TwilioAuthToken, fullURL, tc.form)
	}

	req := httptest.NewRequest(http.MethodPost, fullURL, strings.NewReader(tc.form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Twilio-Signature", sig)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	require.Equal(t, tc.wantCode, rec.Code, "status code")

	if tc.wantBodySub != "" {
		require.Contains(t, rec.Body.String(), tc.wantBodySub, "response body")
	}

	assertThreeTierCall(t, tc, store)
}

func assertThreeTierCall(t *testing.T, tc threeTierInboundTestCase, store *fakes.FakeStore) {
	t.Helper()
	switch tc.wantCallTier {
	case "tier1":
		c, err := store.GetCallByProviderSID(context.Background(), "CA-in-tier1")
		require.NoError(t, err, "tier1 call not found in store")
		require.NotNil(t, c, "tier1 call not found in store")
		require.Contains(t, c.Brief.Task, "Greet the caller professionally", "tier1 Task")
		require.NotEmpty(t, c.Brief.Approvals, "tier1 Approvals should be set to model.DefaultApprovalFirewall")
	case "tier2":
		c, err := store.GetCallByProviderSID(context.Background(), "CA-in-tier2")
		require.NoError(t, err, "tier2 call not found in store")
		require.NotNil(t, c, "tier2 call not found in store")
		require.Equal(t, "call-out-prior", c.CallbackOfCallID, "tier2 CallbackOfCallID")
		require.Contains(t, c.Brief.Context, "Dentist appointment confirmation", "tier2 Context")
	case "tier3":
		c, err := store.GetCallByProviderSID(context.Background(), "CA-in-tier3")
		require.NoError(t, err, "tier3 call not found in store")
		require.NotNil(t, c, "tier3 call not found in store")
		require.Equal(t, "awaiting_recording", c.ReportStatus, "tier3 ReportStatus")
	}
}

func TestTwilioStatusAndVoicemailOrder(t *testing.T) {
	t.Parallel()

	server, store, cfg := setupTestServer()
	mux := server.Routes()

	// Tier 3 inbound call created in awaiting_recording status
	callID := "call-vm-ordering-test"
	providerSID := "CA-ordering-123"
	require.NoError(t, store.CreateInboundCall(context.Background(), model.VoiceCall{
		CallID: callID, ProviderCallSID: providerSID, Direction: "inbound", FromNumber: "+15105550999",
		ToNumber: cfg.TwilioFromNumber, State: "in-progress", ReportStatus: "awaiting_recording",
		StartedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}), "CreateInboundCall")

	// Step 1: /status webhook arrives first with CallStatus=completed
	statusForm := url.Values{
		"CallSid":    []string{providerSID},
		"CallStatus": []string{"completed"},
	}
	statusURL := cfg.PublicWebhookBaseURL + "/api/webhooks/twilio/status"
	sig := fakes.TwilioSignature(cfg.TwilioAuthToken, statusURL, statusForm)

	req := httptest.NewRequest(http.MethodPost, statusURL, strings.NewReader(statusForm.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Twilio-Signature", sig)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, "/status")
	server.Wait()

	callAfterStatus, err := store.GetCall(context.Background(), callID)
	require.NoError(t, err, "GetCall")
	require.Equal(t, "completed", callAfterStatus.State, "call state")
	// Crucial check: ReportStatus MUST STILL BE awaiting_recording!
	require.Equal(t, "awaiting_recording", callAfterStatus.ReportStatus, "ReportStatus was overwritten to")

	// Step 2: /voicemail webhook arrives with recording URL
	vmForm := url.Values{
		"CallSid":      []string{providerSID},
		"RecordingUrl": []string{"https://api.twilio.com/recordings/RE123.wav"},
	}
	vmURL := cfg.PublicWebhookBaseURL + "/api/webhooks/twilio/voicemail?call_id=" + callID
	sigVM := fakes.TwilioSignature(cfg.TwilioAuthToken, vmURL, vmForm)

	reqVM := httptest.NewRequest(http.MethodPost, vmURL, strings.NewReader(vmForm.Encode()))
	reqVM.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqVM.Header.Set("X-Twilio-Signature", sigVM)

	recVM := httptest.NewRecorder()
	mux.ServeHTTP(recVM, reqVM)

	require.Equal(t, http.StatusOK, recVM.Code, "/voicemail")
	server.Wait()
}

func TestTwilioWebhook_AMD(t *testing.T) {
	t.Parallel()

	server, store, cfg := setupTestServer()
	mux := server.Routes()

	require.NoError(t, store.CreateOutboundCall(context.Background(), model.VoiceCall{
		CallID: "call-amd-test", ProviderCallSID: "CA-amd-1", Direction: "outbound",
		FromNumber: cfg.TwilioFromNumber, ToNumber: "+15105550888", State: "in-progress",
	}, 5), "CreateOutboundCall")

	form := url.Values{
		"CallSid":    []string{"CA-amd-1"},
		"AnsweredBy": []string{"machine_start"},
	}
	path := "/api/webhooks/twilio/amd"
	fullURL := cfg.PublicWebhookBaseURL + path
	sig := fakes.TwilioSignature(cfg.TwilioAuthToken, fullURL, form)

	req := httptest.NewRequest(http.MethodPost, fullURL, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Twilio-Signature", sig)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, "amd")

	c, err := store.GetCall(context.Background(), "call-amd-test")
	require.NoError(t, err, "GetCall")
	require.Equal(t, "machine_start", c.AnsweredBy, "answered by")
}

func TestTwilioWebhook_SMS(t *testing.T) {
	t.Parallel()

	server, store, cfg := setupTestServer()
	mux := server.Routes()

	require.NoError(t, store.CreateOutboundCall(context.Background(), model.VoiceCall{
		CallID: "call-prior-sms", Direction: "outbound", FromNumber: cfg.TwilioFromNumber, ToNumber: "+15105550888",
	}, 5), "CreateOutboundCall")

	form := url.Values{
		"MessageSid": []string{"SM-test-1"},
		"From":       []string{"+15105550888"},
		"To":         []string{cfg.TwilioFromNumber},
		"Body":       []string{"Confirmation code: 4421"},
		"NumMedia":   []string{"1"},
		"MediaUrl0":  []string{"https://media.twilio.com/img1.png"},
	}
	path := "/api/webhooks/twilio/sms"
	fullURL := cfg.PublicWebhookBaseURL + path
	sig := fakes.TwilioSignature(cfg.TwilioAuthToken, fullURL, form)

	req := httptest.NewRequest(http.MethodPost, fullURL, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Twilio-Signature", sig)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, "sms")

	msgs, err := store.ListVoiceMessages(context.Background(), 10)
	require.NoError(t, err, "ListVoiceMessages")
	require.NotEmpty(t, msgs, "expected saved message SM-test-1")
	require.Equal(t, "SM-test-1", msgs[0].MessageSID, "saved message SID")
	require.Equal(t, "call-prior-sms", msgs[0].RelatedCallID, "expected related call ID 'call-prior-sms'")
}

type smsStatusTestCase struct {
	name           string
	path           string
	seedMsg        *model.VoiceMessage
	form           url.Values
	badSig         bool
	wantCode       int
	wantStatus     string
	wantErrCode    string
	wantAlertCount int
	wantAlertSub   string
}

func runSMSStatusCase(t *testing.T, tc smsStatusTestCase) {
	t.Helper()

	var recorded []fakes.RecordedRequest
	discordSrv := fakes.NewStubUpstreamServer(t, fakes.StubUpstreamConfig{
		DiscordStatusCode: http.StatusOK,
		RecordedRequests:  &recorded,
	})

	st := fakes.NewFakeStore()
	if tc.seedMsg != nil {
		_, err := st.SaveVoiceMessage(context.Background(), *tc.seedMsg)
		require.NoError(t, err)
	}

	cfg := &config.Config{
		Port:                  "8080",
		BrainURL:              discordSrv.URL,
		DefaultDiscordChannel: "prospera",
		TwilioAuthToken:       "test-auth-token",
		TwilioFromNumber:      "+15105550100",
		PublicWebhookBaseURL:  "https://hooks.example.com",
	}
	cfgSrc := fakes.StaticConfig{Cfg: cfg}
	tw := &fakes.FakeTwilio{}
	rep := delivery.NewReporter(cfgSrc, st, tw)
	srv := NewServer(newTestConfigSource(cfg), st, tw, nil, nil, rep)
	mux := srv.Routes()

	fullURL := cfg.PublicWebhookBaseURL + tc.path
	sig := fakes.TwilioSignature(cfg.TwilioAuthToken, fullURL, tc.form)
	if tc.badSig {
		sig = "invalid-sig"
	}

	req := httptest.NewRequest(http.MethodPost, fullURL, strings.NewReader(tc.form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Twilio-Signature", sig)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	srv.Wait()

	require.Equal(t, tc.wantCode, rec.Code)
	if tc.seedMsg != nil && tc.wantCode == http.StatusOK {
		msgs, err := st.ListVoiceMessages(context.Background(), 10)
		require.NoError(t, err)
		require.Len(t, msgs, 1)
		assert.Equal(t, tc.wantStatus, msgs[0].DeliveryStatus)
		assert.Equal(t, tc.wantErrCode, msgs[0].ErrorCode)
	}

	require.Len(t, recorded, tc.wantAlertCount)
	if tc.wantAlertSub != "" && len(recorded) > 0 {
		assert.Contains(t, string(recorded[0].Body), tc.wantAlertSub)
	}
}

func TestTwilioWebhook_SMSStatus(t *testing.T) {
	t.Parallel()

	tests := []smsStatusTestCase{
		{
			name:   "invalid signature returns 403",
			path:   "/api/webhooks/twilio/sms/status",
			badSig: true,
			form: url.Values{
				"MessageSid":    []string{"SM-sig-fail"},
				"MessageStatus": []string{"delivered"},
			},
			wantCode:       http.StatusForbidden,
			wantAlertCount: 0,
		},
		{
			name: "delivered updates store without alert",
			path: "/api/webhooks/twilio/sms/status",
			seedMsg: &model.VoiceMessage{
				MessageSID: "SM-deliv-1",
				Direction:  "outbound",
				FromNumber: "+15105550100",
				ToNumber:   "+15105550199",
				Body:       "Hello",
			},
			form: url.Values{
				"MessageSid":    []string{"SM-deliv-1"},
				"MessageStatus": []string{"delivered"},
				"From":          []string{"+15105550100"},
				"To":            []string{"+15105550199"},
			},
			wantCode:       http.StatusOK,
			wantStatus:     "delivered",
			wantAlertCount: 0,
		},
		{
			name: "undelivered 30034 updates store and alerts discord",
			path: "/api/webhooks/twilio/sms/status",
			seedMsg: &model.VoiceMessage{
				MessageSID: "SM-fail-30034",
				Direction:  "outbound",
				FromNumber: "+15105550100",
				ToNumber:   "+15105550199",
				Body:       "Appointment reminder",
			},
			form: url.Values{
				"MessageSid":    []string{"SM-fail-30034"},
				"MessageStatus": []string{"undelivered"},
				"ErrorCode":     []string{"30034"},
				"ErrorMessage":  []string{"Message from an Unregistered Number"},
				"From":          []string{"+15105550100"},
				"To":            []string{"+15105550199"},
			},
			wantCode:       http.StatusOK,
			wantStatus:     "undelivered",
			wantErrCode:    "30034",
			wantAlertCount: 1,
			wantAlertSub:   "30034",
		},
		{
			name: "duplicate undelivered retry is idempotent",
			path: "/twilio/sms/status",
			seedMsg: &model.VoiceMessage{
				MessageSID:     "SM-dup-fail",
				Direction:      "outbound",
				FromNumber:     "+15105550100",
				ToNumber:       "+15105550199",
				Body:           "Already failed",
				DeliveryStatus: "undelivered",
				ErrorCode:      "30034",
			},
			form: url.Values{
				"MessageSid":    []string{"SM-dup-fail"},
				"MessageStatus": []string{"undelivered"},
				"ErrorCode":     []string{"30034"},
				"From":          []string{"+15105550100"},
				"To":            []string{"+15105550199"},
			},
			wantCode:       http.StatusOK,
			wantStatus:     "undelivered",
			wantErrCode:    "30034",
			wantAlertCount: 0,
		},
		{
			name: "failed after undelivered does not send second alert",
			path: "/twilio/sms/status",
			seedMsg: &model.VoiceMessage{
				MessageSID:     "SM-fail-after-undeliv",
				Direction:      "outbound",
				FromNumber:     "+15105550100",
				ToNumber:       "+15105550199",
				Body:           "Already failed",
				DeliveryStatus: "undelivered",
				ErrorCode:      "30034",
			},
			form: url.Values{
				"MessageSid":    []string{"SM-fail-after-undeliv"},
				"MessageStatus": []string{"failed"},
				"ErrorCode":     []string{"30034"},
				"From":          []string{"+15105550100"},
				"To":            []string{"+15105550199"},
			},
			wantCode:       http.StatusOK,
			wantStatus:     "failed",
			wantErrCode:    "30034",
			wantAlertCount: 0,
		},
		{
			name: "unknown message_sid failure still alerts discord",
			path: "/api/webhooks/twilio/sms/status",
			form: url.Values{
				"SmsSid":       []string{"SM-untracked"},
				"SmsStatus":    []string{"failed"},
				"ErrorCode":    []string{"30008"},
				"ErrorMessage": []string{"Unknown error"},
				"From":         []string{"+15105550100"},
				"To":           []string{"+15105550188"},
			},
			wantCode:       http.StatusOK,
			wantAlertCount: 1,
			wantAlertSub:   "30008",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runSMSStatusCase(t, tc)
		})
	}
}

func TestToWSS(t *testing.T) {
	t.Parallel()
	tests := []struct {
		input string
		want  string
	}{
		{"https://webhooks.example.com", "wss://webhooks.example.com"},
		{"http://webhooks.example.com", "ws://webhooks.example.com"},
		{"webhooks.example.com", "wss://webhooks.example.com"},
	}
	for _, tc := range tests {
		t.Run(tc.input, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, toWSS(tc.input), "toWSS(%q)", tc.input)
		})
	}
}

func TestNewServer_NilConfigPanics(t *testing.T) {
	t.Parallel()
	defer func() {
		require.NotNil(t, recover(), "expected panic on nil config")
	}()
	NewServer(nil, nil, nil, nil, nil, nil)
}

func TestServer_StreamHandlerWithoutSessionManager(t *testing.T) {
	t.Parallel()
	srv := &Server{}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/webhooks/twilio/stream/tok", http.NoBody)
	srv.handleTwilioStream(rec, req)
	require.Equal(t, http.StatusServiceUnavailable, rec.Code, "status")
}

func TestServer_RouteGuards(t *testing.T) {
	t.Parallel()

	server, store, cfg := setupTestServer()
	mux := server.Routes()
	t.Cleanup(server.Wait)

	require.NoError(t, store.CreateInboundCall(context.Background(), model.VoiceCall{
		CallID:          "call-vm-by-sid",
		ProviderCallSID: "CA-vm-sid-1",
		ReportStatus:    "awaiting_recording",
	}), "CreateInboundCall")

	tests := []struct {
		name       string
		method     string
		path       string
		form       url.Values
		body       string
		wantStatus int
		wantBody   string
	}{
		{
			name:       "status webhook with non-terminal status",
			method:     http.MethodPost,
			path:       "/api/webhooks/twilio/status",
			form:       url.Values{"CallSid": []string{"CA-unknown-sid"}, "CallStatus": []string{"ringing"}},
			wantStatus: http.StatusOK,
		},
		{
			name:       "voicemail webhook resolves call id from call sid",
			method:     http.MethodPost,
			path:       "/api/webhooks/twilio/voicemail",
			form:       url.Values{"CallSid": []string{"CA-vm-sid-1"}, "RecordingUrl": []string{"https://api.twilio.com/rec.wav"}},
			wantStatus: http.StatusOK,
		},
		{
			name:       "voice webhook with invalid phone numbers",
			method:     http.MethodPost,
			path:       "/api/webhooks/twilio/voice",
			form:       url.Values{"CallSid": []string{"CA-invalid-num"}, "From": []string{"not-a-phone"}, "To": []string{cfg.TwilioFromNumber}},
			wantStatus: http.StatusBadRequest,
		},
		{
			name:       "mcp server route POST ping",
			method:     http.MethodPost,
			path:       "/mcp",
			body:       `{"jsonrpc":"2.0","id":10,"method":"ping"}`,
			wantStatus: http.StatusOK,
		},
		{
			name:       "mcp server route GET banner",
			method:     http.MethodGet,
			path:       "/mcp",
			wantStatus: http.StatusOK,
			wantBody:   "Prospera",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var req *http.Request
			switch {
			case tc.form != nil:
				fullURL := cfg.PublicWebhookBaseURL + tc.path
				sig := fakes.TwilioSignature(cfg.TwilioAuthToken, fullURL, tc.form)
				req = httptest.NewRequest(tc.method, fullURL, strings.NewReader(tc.form.Encode()))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				req.Header.Set("X-Twilio-Signature", sig)
			case tc.body != "":
				req = httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
				req.Header.Set("Content-Type", "application/json")
			default:
				req = httptest.NewRequest(tc.method, tc.path, http.NoBody)
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			require.Equal(t, tc.wantStatus, rec.Code, "%s status", tc.name)
			if tc.wantBody != "" {
				require.Contains(t, rec.Body.String(), tc.wantBody, "%s body", tc.name)
			}
		})
	}
}

func TestWebhooks_InvalidRequests(t *testing.T) {
	t.Parallel()
	server, _, cfg := setupTestServer()
	mux := server.Routes()

	tests := []struct {
		name       string
		endpoint   string
		body       string
		sig        string
		wantStatus int
	}{
		{name: "amd bad sig", endpoint: "/api/webhooks/twilio/amd", body: "CallSid=CA123", sig: "bad-sig", wantStatus: http.StatusForbidden},
		{name: "status bad sig", endpoint: "/api/webhooks/twilio/status", body: "CallSid=CA123", sig: "bad-sig", wantStatus: http.StatusForbidden},
		{name: "voicemail bad sig", endpoint: "/api/webhooks/twilio/voicemail", body: "CallSid=CA123", sig: "bad-sig", wantStatus: http.StatusForbidden},
		{name: "sms bad sig", endpoint: "/api/webhooks/twilio/sms", body: "CallSid=CA123", sig: "bad-sig", wantStatus: http.StatusForbidden},
		{name: "voice bad form", endpoint: "/api/webhooks/twilio/voice", body: "%%invalid-url-encoded-form", wantStatus: http.StatusBadRequest},
		{name: "amd bad form", endpoint: "/api/webhooks/twilio/amd", body: "%%invalid-url-encoded-form", wantStatus: http.StatusBadRequest},
		{name: "status bad form", endpoint: "/api/webhooks/twilio/status", body: "%%invalid-url-encoded-form", wantStatus: http.StatusBadRequest},
		{name: "voicemail bad form", endpoint: "/api/webhooks/twilio/voicemail", body: "%%invalid-url-encoded-form", wantStatus: http.StatusBadRequest},
		{name: "sms bad form", endpoint: "/api/webhooks/twilio/sms", body: "%%invalid-url-encoded-form", wantStatus: http.StatusBadRequest},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fullURL := cfg.PublicWebhookBaseURL + tc.endpoint
			req := httptest.NewRequest(http.MethodPost, fullURL, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if tc.sig != "" {
				req.Header.Set("X-Twilio-Signature", tc.sig)
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			require.Equal(t, tc.wantStatus, rec.Code, "%s status", tc.name)
		})
	}
}

func TestIsTerminalState(t *testing.T) {
	t.Parallel()
	tests := []struct {
		state string
		want  bool
	}{
		{"completed", true},
		{"busy", true},
		{"no-answer", true},
		{"failed", true},
		{"canceled", true},
		{"in-progress", false},
		{"ringing", false},
		{"queued", false},
	}
	for _, tc := range tests {
		assert.Equal(t, tc.want, isTerminalState(tc.state), "isTerminalState(%q)", tc.state)
	}
}

func TestServer_VoicemailVariations(t *testing.T) {
	t.Parallel()
	server, _, cfg := setupTestServer()
	mux := server.Routes()

	// 1. call_id in post form
	form := url.Values{
		"call_id":      []string{"call-form-id"},
		"RecordingUrl": []string{"https://api.twilio.com/rec.wav"},
	}
	vmURL := cfg.PublicWebhookBaseURL + "/api/webhooks/twilio/voicemail"
	sig := fakes.TwilioSignature(cfg.TwilioAuthToken, vmURL, form)
	req := httptest.NewRequest(http.MethodPost, vmURL, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Twilio-Signature", sig)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "voicemail with call_id in form")
	server.Wait()

	// 2. empty call_id and no CallSid
	formEmpty := url.Values{
		"RecordingUrl": []string{"https://api.twilio.com/rec.wav"},
	}
	sigEmpty := fakes.TwilioSignature(cfg.TwilioAuthToken, vmURL, formEmpty)
	reqEmpty := httptest.NewRequest(http.MethodPost, vmURL, strings.NewReader(formEmpty.Encode()))
	reqEmpty.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqEmpty.Header.Set("X-Twilio-Signature", sigEmpty)
	recEmpty := httptest.NewRecorder()
	mux.ServeHTTP(recEmpty, reqEmpty)
	require.Equal(t, http.StatusOK, recEmpty.Code, "voicemail with empty call_id")
	server.Wait()
}

func TestServer_StoreErrorsInHandlers(t *testing.T) {
	t.Parallel()

	server, store, cfg := setupTestServer()
	mux := server.Routes()
	store.OpErr = errors.New("db down")

	vURL := cfg.PublicWebhookBaseURL + "/api/webhooks/twilio/voice"

	// 1a. Voice webhook with store error on tier 1 (covers create inbound call error)
	formTier1 := url.Values{
		"CallSid": []string{"CA-store-err-tier1"},
		"From":    []string{"+15105550111"},
		"To":      []string{cfg.TwilioFromNumber},
	}
	sigTier1 := fakes.TwilioSignature(cfg.TwilioAuthToken, vURL, formTier1)
	reqTier1 := httptest.NewRequest(http.MethodPost, vURL, strings.NewReader(formTier1.Encode()))
	reqTier1.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqTier1.Header.Set("X-Twilio-Signature", sigTier1)
	recTier1 := httptest.NewRecorder()
	mux.ServeHTTP(recTier1, reqTier1)
	require.Equal(t, http.StatusOK, recTier1.Code, "voice tier1")
	assert.Contains(t, recTier1.Body.String(), "<Connect>", "expected <Connect> in response body")

	// 1b. Voice webhook with store error on tier 2 (covers find recent call error falling back to voicemail recording)
	formTier2 := url.Values{
		"CallSid": []string{"CA-store-err-tier2"},
		"From":    []string{"+15105550222"},
		"To":      []string{cfg.TwilioFromNumber},
	}
	sigTier2 := fakes.TwilioSignature(cfg.TwilioAuthToken, vURL, formTier2)
	reqTier2 := httptest.NewRequest(http.MethodPost, vURL, strings.NewReader(formTier2.Encode()))
	reqTier2.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqTier2.Header.Set("X-Twilio-Signature", sigTier2)
	recTier2 := httptest.NewRecorder()
	mux.ServeHTTP(recTier2, reqTier2)
	require.Equal(t, http.StatusOK, recTier2.Code, "voice tier2")
	assert.Contains(t, recTier2.Body.String(), "<Record", "expected <Record> fallback in response body")

	// 1c. Voice webhook with store error on tier 3
	form := url.Values{
		"CallSid": []string{"CA-store-err"},
		"From":    []string{"+15105550999"},
		"To":      []string{cfg.TwilioFromNumber},
	}
	sig := fakes.TwilioSignature(cfg.TwilioAuthToken, vURL, form)
	req := httptest.NewRequest(http.MethodPost, vURL, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Twilio-Signature", sig)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "voice")
	assert.Contains(t, rec.Body.String(), "<Record", "expected <Record> in response body")

	// Reset OpErr and configure specific error hooks for state update and message save.
	store.OpErr = nil
	store.UpdateStateErr = errors.New("update state failed")
	store.SaveErr = errors.New("save message failed")
	require.NoError(t, store.CreateOutboundCall(context.Background(), model.VoiceCall{
		CallID:          "call-store-err",
		ProviderCallSID: "CA-store-err",
		Direction:       "outbound",
		State:           "in-progress",
	}, 5), "CreateOutboundCall failed")

	// 2. AMD webhook with store error
	amdForm := url.Values{
		"CallSid":    []string{"CA-store-err"},
		"AnsweredBy": []string{"human"},
	}
	amdURL := cfg.PublicWebhookBaseURL + "/api/webhooks/twilio/amd"
	sigAMD := fakes.TwilioSignature(cfg.TwilioAuthToken, amdURL, amdForm)
	reqAMD := httptest.NewRequest(http.MethodPost, amdURL, strings.NewReader(amdForm.Encode()))
	reqAMD.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqAMD.Header.Set("X-Twilio-Signature", sigAMD)
	recAMD := httptest.NewRecorder()
	mux.ServeHTTP(recAMD, reqAMD)
	require.Equal(t, http.StatusOK, recAMD.Code, "amd")
	assert.Contains(t, recAMD.Body.String(), "<Response/>", "expected <Response/> in amd response")

	// 3. Status webhook with store error
	statForm := url.Values{
		"CallSid":    []string{"CA-store-err"},
		"CallStatus": []string{"completed"},
	}
	statURL := cfg.PublicWebhookBaseURL + "/api/webhooks/twilio/status"
	sigStat := fakes.TwilioSignature(cfg.TwilioAuthToken, statURL, statForm)
	reqStat := httptest.NewRequest(http.MethodPost, statURL, strings.NewReader(statForm.Encode()))
	reqStat.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqStat.Header.Set("X-Twilio-Signature", sigStat)
	recStat := httptest.NewRecorder()
	mux.ServeHTTP(recStat, reqStat)
	require.Equal(t, http.StatusOK, recStat.Code, "status")
	assert.Contains(t, recStat.Body.String(), "<Response/>", "expected <Response/> in status response")
	server.Wait()

	// 4. SMS webhook with store error
	smsForm := url.Values{
		"MessageSid": []string{"SM-err-1"},
		"From":       []string{"+15105550888"},
		"To":         []string{cfg.TwilioFromNumber},
		"Body":       []string{"hello"},
	}
	smsURL := cfg.PublicWebhookBaseURL + "/api/webhooks/twilio/sms"
	sigSMS := fakes.TwilioSignature(cfg.TwilioAuthToken, smsURL, smsForm)
	reqSMS := httptest.NewRequest(http.MethodPost, smsURL, strings.NewReader(smsForm.Encode()))
	reqSMS.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqSMS.Header.Set("X-Twilio-Signature", sigSMS)
	recSMS := httptest.NewRecorder()
	mux.ServeHTTP(recSMS, reqSMS)
	require.Equal(t, http.StatusOK, recSMS.Code, "sms")
	assert.Contains(t, recSMS.Body.String(), "<Response/>", "expected <Response/> in sms response")
}

func TestServer_InboundVoiceRouting_ZeroWindow(t *testing.T) {
	t.Parallel()
	server, store, defaultCfg := setupTestServer()
	require.NotNil(t, defaultCfg, "setupTestServer returned nil config")
	cfg := &config.Config{
		Port:                  "4019",
		TwilioAuthToken:       "secret-token-123",
		TwilioFromNumber:      "+15105550100",
		PublicWebhookBaseURL:  "https://webhooks.example.com",
		DefaultDiscordChannel: "prospera",
		CallbackWindowMinutes: 0,
	}
	server.cfgSrc = newTestConfigSource(cfg)
	mux := server.Routes()

	// Seed an outbound call placed 48 hours ago to caller +15105550333.
	// With CallbackWindowMinutes == 0, webhooks.go falls back to the default 7-day (10080 min) window.
	// Because 48 hours is well within 7 days, this call is matched, yielding <Connect>.
	require.NoError(t, store.CreateOutboundCall(context.Background(), model.VoiceCall{
		CallID:       "call-out-prior-zero",
		Direction:    "outbound",
		FromNumber:   cfg.TwilioFromNumber,
		ToNumber:     "+15105550333",
		State:        "completed",
		ReportStatus: "delivered",
		StartedAt:    time.Now().UTC().Add(-48 * time.Hour),
		UpdatedAt:    time.Now().UTC().Add(-48 * time.Hour),
		Brief:        model.CallBrief{Task: "Verify zero window fallback"},
	}, 5), "CreateOutboundCall failed")

	vURL := cfg.PublicWebhookBaseURL + "/api/webhooks/twilio/voice"
	form := url.Values{
		"CallSid": []string{"CA-zero-window"},
		"From":    []string{"+15105550333"},
		"To":      []string{cfg.TwilioFromNumber},
	}
	sig := fakes.TwilioSignature(cfg.TwilioAuthToken, vURL, form)
	req := httptest.NewRequest(http.MethodPost, vURL, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Twilio-Signature", sig)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, "voice zero window")
	assert.Contains(t, rec.Body.String(), "<Connect>", "expected <Connect> stream response with default window fallback")
	assert.Equal(t, 10080*time.Minute, store.GetLastRecentWindow(), "expected default callback window 10080m")
}

func TestServer_TokenIssueFailures(t *testing.T) {
	t.Parallel()
	server, store, cfg := setupTestServer()
	tokenMgrFail := twilio.NewStreamTokenManager(nil, func([]byte) (int, error) {
		return 0, errors.New("entropy failure")
	})
	server.tokenMgr = tokenMgrFail
	mux := server.Routes()

	// 1. Outbound connect token issue failure -> 500
	require.NoError(t, store.CreateOutboundCall(context.Background(), model.VoiceCall{
		CallID:          "call-out-err",
		ProviderCallSID: "CA-out-err",
		Direction:       "outbound",
	}, 5), "CreateOutboundCall")
	formOut := url.Values{
		"CallSid":   []string{"CA-out-err"},
		"Direction": []string{"outbound-api"},
	}
	vURL := cfg.PublicWebhookBaseURL + "/api/webhooks/twilio/voice"
	sigOut := fakes.TwilioSignature(cfg.TwilioAuthToken, vURL, formOut)
	reqOut := httptest.NewRequest(http.MethodPost, vURL, strings.NewReader(formOut.Encode()))
	reqOut.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqOut.Header.Set("X-Twilio-Signature", sigOut)
	recOut := httptest.NewRecorder()
	mux.ServeHTTP(recOut, reqOut)
	require.Equal(t, http.StatusInternalServerError, recOut.Code, "outbound token fail")

	// 2. Inbound connect token issue failure -> 500
	formIn := url.Values{
		"CallSid": []string{"CA-in-allow"},
		"From":    []string{"+15105550111"},
		"To":      []string{cfg.TwilioFromNumber},
	}
	sigIn := fakes.TwilioSignature(cfg.TwilioAuthToken, vURL, formIn)
	reqIn := httptest.NewRequest(http.MethodPost, vURL, strings.NewReader(formIn.Encode()))
	reqIn.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqIn.Header.Set("X-Twilio-Signature", sigIn)
	recIn := httptest.NewRecorder()
	mux.ServeHTTP(recIn, reqIn)
	require.Equal(t, http.StatusInternalServerError, recIn.Code, "inbound token fail")
}

func TestServer_UnnormalizedPhonesAndReporterErrors(t *testing.T) {
	t.Parallel()
	server, _, cfg := setupTestServer()
	cfg.AllowFrom = []string{"not-a-valid-phone", "+15105550111"}
	mux := server.Routes()

	// 1. SMS with unnormalized from/to and media parsing
	smsForm := url.Values{
		"MessageSid": []string{"SM-unnorm"},
		"From":       []string{"123"},
		"To":         []string{"456"},
		"Body":       []string{"unnormalized test"},
		"NumMedia":   []string{"2"},
		"MediaUrl0":  []string{"https://img1"},
		"MediaUrl1":  []string{"https://img2"},
	}
	smsURL := cfg.PublicWebhookBaseURL + "/api/webhooks/twilio/sms"
	sigSMS := fakes.TwilioSignature(cfg.TwilioAuthToken, smsURL, smsForm)
	reqSMS := httptest.NewRequest(http.MethodPost, smsURL, strings.NewReader(smsForm.Encode()))
	reqSMS.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqSMS.Header.Set("X-Twilio-Signature", sigSMS)
	recSMS := httptest.NewRecorder()
	mux.ServeHTTP(recSMS, reqSMS)
	require.Equal(t, http.StatusOK, recSMS.Code, "sms")

	// 2. Inbound voice call hits unnormalized allow from
	voiceForm := url.Values{
		"CallSid": []string{"CA-allow-test"},
		"From":    []string{"+15105550111"},
		"To":      []string{cfg.TwilioFromNumber},
	}
	vURL := cfg.PublicWebhookBaseURL + "/api/webhooks/twilio/voice"
	sigV := fakes.TwilioSignature(cfg.TwilioAuthToken, vURL, voiceForm)
	reqV := httptest.NewRequest(http.MethodPost, vURL, strings.NewReader(voiceForm.Encode()))
	reqV.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqV.Header.Set("X-Twilio-Signature", sigV)
	recV := httptest.NewRecorder()
	mux.ServeHTTP(recV, reqV)
	require.Equal(t, http.StatusOK, recV.Code, "voice")

	// 3. Status completed with failing reporter
	serverFailRep, storeFail, cfgFail := setupTestServer()
	serverFailRep.reporter = delivery.NewReporter(fakes.StaticConfig{Cfg: &config.Config{BrainURL: ""}}, storeFail, nil)
	muxFail := serverFailRep.Routes()
	require.NoError(t, storeFail.CreateOutboundCall(context.Background(), model.VoiceCall{
		CallID:          "call-stat-failrep",
		ProviderCallSID: "CA-stat-failrep",
		ReportStatus:    "pending",
	}, 5), "CreateOutboundCall")
	statForm := url.Values{
		"CallSid":    []string{"CA-stat-failrep"},
		"CallStatus": []string{"completed"},
	}
	statURL := cfgFail.PublicWebhookBaseURL + "/api/webhooks/twilio/status"
	sigStat := fakes.TwilioSignature(cfgFail.TwilioAuthToken, statURL, statForm)
	reqStat := httptest.NewRequest(http.MethodPost, statURL, strings.NewReader(statForm.Encode()))
	reqStat.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqStat.Header.Set("X-Twilio-Signature", sigStat)
	recStat := httptest.NewRecorder()
	muxFail.ServeHTTP(recStat, reqStat)
	require.Equal(t, http.StatusOK, recStat.Code, "status")
	serverFailRep.Wait()
}

type failResponseWriter struct {
	header http.Header
}

func (f *failResponseWriter) Header() http.Header     { return f.header }
func (*failResponseWriter) WriteHeader(int)           {}
func (*failResponseWriter) Write([]byte) (int, error) { return 0, errors.New("write error") }

func TestWriteXML_Error(t *testing.T) {
	t.Parallel()
	w := &failResponseWriter{header: make(http.Header)}
	writeXML(w, "<Response/>")
}

func TestTwilioVoiceWebhook_CallIDResolutionAndNotFound(t *testing.T) {
	t.Parallel()

	server, store, cfg := setupTestServer()
	mux := server.Routes()

	// 1. Unbound outbound call arrives before BindProviderCallSID commits.
	require.NoError(t, store.CreateOutboundCall(context.Background(), model.VoiceCall{
		CallID: "call-out-unbound", Direction: "outbound", FromNumber: cfg.TwilioFromNumber, ToNumber: "+15105550777",
		State: "initiated", StartedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}, 5), "CreateOutboundCall")

	form := url.Values{
		"CallSid":   []string{"CA-fast-arrival"},
		"Direction": []string{"outbound-api"},
	}
	vURL := cfg.PublicWebhookBaseURL + "/api/webhooks/twilio/voice?call_id=call-out-unbound"
	sig := fakes.TwilioSignature(cfg.TwilioAuthToken, vURL, form)

	req := httptest.NewRequest(http.MethodPost, vURL, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Twilio-Signature", sig)

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, "unbound voice webhook code")
	require.Contains(t, rec.Body.String(), "<Connect>", "unbound voice response")

	boundCall, err := store.GetCall(context.Background(), "call-out-unbound")
	require.NoError(t, err, "GetCall call-out-unbound")
	require.NotNil(t, boundCall, "call-out-unbound not found")
	require.Equal(t, "CA-fast-arrival", boundCall.ProviderCallSID, "call was not bound to CA-fast-arrival")

	// 1b. Unbound outbound call with call_id in form body
	require.NoError(t, store.CreateOutboundCall(context.Background(), model.VoiceCall{
		CallID: "call-out-unbound-form", Direction: "outbound", FromNumber: cfg.TwilioFromNumber, ToNumber: "+15105550778",
		State: "initiated", StartedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}, 5), "CreateOutboundCall")

	formB := url.Values{
		"CallSid":   []string{"CA-fast-arrival-form"},
		"Direction": []string{"outbound-api"},
		"call_id":   []string{"call-out-unbound-form"},
	}
	vURLB := cfg.PublicWebhookBaseURL + "/api/webhooks/twilio/voice"
	sigB := fakes.TwilioSignature(cfg.TwilioAuthToken, vURLB, formB)

	reqB := httptest.NewRequest(http.MethodPost, vURLB, strings.NewReader(formB.Encode()))
	reqB.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqB.Header.Set("X-Twilio-Signature", sigB)

	recB := httptest.NewRecorder()
	mux.ServeHTTP(recB, reqB)

	require.Equal(t, http.StatusOK, recB.Code, "unbound form voice webhook code")

	// 2. Outbound connect with unknown / missing call returns 404
	formNotFound := url.Values{
		"CallSid":   []string{"CA-unknown"},
		"Direction": []string{"outbound-api"},
	}
	vURLNotFound := cfg.PublicWebhookBaseURL + "/api/webhooks/twilio/voice"
	sigNotFound := fakes.TwilioSignature(cfg.TwilioAuthToken, vURLNotFound, formNotFound)

	reqNotFound := httptest.NewRequest(http.MethodPost, vURLNotFound, strings.NewReader(formNotFound.Encode()))
	reqNotFound.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqNotFound.Header.Set("X-Twilio-Signature", sigNotFound)

	recNotFound := httptest.NewRecorder()
	mux.ServeHTTP(recNotFound, reqNotFound)

	require.Equal(t, http.StatusNotFound, recNotFound.Code, "unknown outbound connect code")
}

func TestTwilioStatusAndAMD_CallIDResolution(t *testing.T) {
	t.Parallel()

	server, store, cfg := setupTestServer()
	mux := server.Routes()

	// 1. Status webhook with unbound SID resolves by call_id query param
	require.NoError(t, store.CreateOutboundCall(context.Background(), model.VoiceCall{
		CallID: "call-unbound-stat", Direction: "outbound", State: "initiated",
		StartedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}, 5), "CreateOutboundCall")

	statForm := url.Values{
		"CallSid":    []string{"CA-stat-unbound"},
		"CallStatus": []string{"in-progress"},
	}
	statURL := cfg.PublicWebhookBaseURL + "/api/webhooks/twilio/status?call_id=call-unbound-stat"
	sigStat := fakes.TwilioSignature(cfg.TwilioAuthToken, statURL, statForm)

	reqStat := httptest.NewRequest(http.MethodPost, statURL, strings.NewReader(statForm.Encode()))
	reqStat.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqStat.Header.Set("X-Twilio-Signature", sigStat)

	recStat := httptest.NewRecorder()
	mux.ServeHTTP(recStat, reqStat)

	require.Equal(t, http.StatusOK, recStat.Code, "status webhook with call_id code")

	boundStatCall, statErr := store.GetCall(context.Background(), "call-unbound-stat")
	require.NoError(t, statErr, "GetCall call-unbound-stat")
	require.NotNil(t, boundStatCall, "call-unbound-stat not found")
	require.Equal(t, "CA-stat-unbound", boundStatCall.ProviderCallSID, "status call not bound to CA-stat-unbound")
	require.Equal(t, "in-progress", boundStatCall.State, "status call state")

	// 2. AMD webhook with unbound SID resolves by call_id query param
	require.NoError(t, store.CreateOutboundCall(context.Background(), model.VoiceCall{
		CallID: "call-unbound-amd", Direction: "outbound", State: "in-progress",
		StartedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(),
	}, 5), "CreateOutboundCall")

	sess := mediastream.NewMediaStreamSession(mediastream.MediaStreamSessionConfig{
		CallID: "call-unbound-amd",
	})
	server.sessionMgr.RegisterSession("call-unbound-amd", sess)

	amdForm := url.Values{
		"CallSid":    []string{"CA-amd-unbound"},
		"AnsweredBy": []string{"human"},
	}
	amdURL := cfg.PublicWebhookBaseURL + "/api/webhooks/twilio/amd?call_id=call-unbound-amd"
	sigAMD := fakes.TwilioSignature(cfg.TwilioAuthToken, amdURL, amdForm)

	reqAMD := httptest.NewRequest(http.MethodPost, amdURL, strings.NewReader(amdForm.Encode()))
	reqAMD.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqAMD.Header.Set("X-Twilio-Signature", sigAMD)

	recAMD := httptest.NewRecorder()
	mux.ServeHTTP(recAMD, reqAMD)

	require.Equal(t, http.StatusOK, recAMD.Code, "amd webhook with call_id code")

	boundAMDCall, amdErr := store.GetCall(context.Background(), "call-unbound-amd")
	require.NoError(t, amdErr, "GetCall call-unbound-amd")
	require.NotNil(t, boundAMDCall, "call-unbound-amd not found")
	require.Equal(t, "CA-amd-unbound", boundAMDCall.ProviderCallSID, "amd call not bound to CA-amd-unbound")
	require.Equal(t, "human", boundAMDCall.AnsweredBy, "amd call AnsweredBy")
}

func TestServer_ReloadEndpointSwapsLiveConfig(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		reloadedCfg  *config.Config
		wantStatus   string
		wantSMSFrom  string
		wantRestarts bool
	}{
		{
			name:        "live field applied to next tool call",
			reloadedCfg: &config.Config{Port: "4019", TwilioFromNumber: "+15105550222"},
			wantStatus:  `"status":"reloaded"`,
			wantSMSFrom: "+15105550222",
		},
		{
			name:         "restart field keeps serving old snapshot",
			reloadedCfg:  &config.Config{Port: "5000", TwilioFromNumber: "+15105550222"},
			wantStatus:   `"status":"restarting"`,
			wantSMSFrom:  "+15105550100",
			wantRestarts: true,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfgSrc := httpkit.NewReloadable(&config.Config{Port: "4019", TwilioFromNumber: "+15105550100"},
				func() (*config.Config, error) { return tc.reloadedCfg, nil }, config.RestartRequired)
			twilioMock := &fakes.FakeTwilio{}
			server := NewServer(cfgSrc, fakes.NewFakeStore(), twilioMock, nil, nil, nil)

			req := httptest.NewRequest(http.MethodPost, "/-/reload", http.NoBody)
			req.RemoteAddr = "127.0.0.1:5555"
			rec := httptest.NewRecorder()
			server.Routes().ServeHTTP(rec, req)
			require.Equal(t, http.StatusOK, rec.Code, "reload status (body %s)", rec.Body.String())
			require.Contains(t, rec.Body.String(), tc.wantStatus, "reload body")

			_, err := server.toolHandler.SendSMS(tools.WithApprovedCall(context.Background(), true), tools.SendSMSArgs{To: "+15105550199", Body: "hi"})
			require.NoError(t, err, "SendSMS()")
			assert.Equal(t, tc.wantSMSFrom, twilioMock.LastSendSMSFrom, "SMS from")
			select {
			case <-cfgSrc.RestartRequested():
				assert.True(t, tc.wantRestarts, "restart requested unexpectedly")
			default:
				assert.False(t, tc.wantRestarts, "restart not requested")
			}
		})
	}
}

func TestServer_RoutesMediaStreamUpgrade(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		validToken bool
		wantStatus int
	}{
		{name: "traced mux still upgrades the media stream", validToken: true, wantStatus: http.StatusSwitchingProtocols},
		{name: "bad token is rejected before upgrade", wantStatus: http.StatusUnauthorized},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := &config.Config{GeminiLiveModel: "gemini-3.8-live"}
			store := fakes.NewFakeStore()
			tokenMgr := twilio.NewStreamTokenManager(time.Now, nil)
			built := make(chan struct{}, 1)
			sessionMgr := mediastream.NewCallSessionManager(fakes.StaticConfig{Cfg: cfg}, store, nil, nil, tokenMgr,
				mediastream.WithSessionFactory(func(sc mediastream.SessionConfig) mediastream.Session {
					sc.GeminiDialer = func(context.Context, string, *genai.LiveConnectConfig) (gemini.LiveSession, error) {
						return nil, errors.New("gemini unavailable")
					}
					sess := newProsperaMediaSession(sc)
					built <- struct{}{}
					return sess
				}),
			)
			server := NewServer(newTestConfigSource(cfg), store, nil, tokenMgr, sessionMgr, delivery.NewReporter(fakes.StaticConfig{Cfg: cfg}, store, nil))
			srv := httptest.NewServer(server.Routes())
			t.Cleanup(srv.Close)

			token := "bad-token"
			if tc.validToken {
				var issueErr error
				token, issueErr = tokenMgr.Issue("call-upgrade", 30*time.Second)
				require.NoError(t, issueErr, "tokenMgr.Issue")
			}
			conn, resp, dialErr := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/api/webhooks/twilio/stream/"+token, nil)
			require.Equal(t, tc.validToken, dialErr == nil, "Dial() err = %v", dialErr)
			if conn != nil {
				_ = conn.Close()
			}
			require.NotNil(t, resp, "no handshake response")
			_ = resp.Body.Close()
			assert.Equal(t, tc.wantStatus, resp.StatusCode, "handshake status")
			if !tc.validToken {
				return
			}
			select {
			case <-built:
			case <-time.After(5 * time.Second):
				require.FailNow(t, "upgraded stream never built a prospera media session")
			}
		})
	}
}

// ---- instructions test (moved from root instructions_test.go) ----

func TestServerInstructions(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{TwilioFromNumber: "+15105550100", MaxConcurrentCalls: 5}
	ts := httptest.NewServer(NewServer(newTestConfigSource(cfg), fakes.NewFakeStore(), &fakes.FakeTwilio{}, nil, nil, nil).Routes())
	t.Cleanup(ts.Close)

	tests := []struct {
		name     string
		path     string
		wantTool string
	}{
		{"initialize advertises workflow instructions", "/mcp", "ensure_phone_number"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client := mcp.NewClient(&mcp.Implementation{Name: "instructions-test", Version: "1.0.0"}, nil)
			session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
				Endpoint:             ts.URL + tc.path,
				HTTPClient:           ts.Client(),
				DisableStandaloneSSE: true,
			}, nil)
			require.NoError(t, err, "Connect")
			defer session.Close()

			got := session.InitializeResult().Instructions
			require.NotEmpty(t, got, "instructions")
			require.LessOrEqual(t, len(got), 1024, "instructions length")
			assert.Contains(t, got, tc.wantTool, "instructions missing tool name")
		})
	}
}

// WithServerHTTPClient configures an HTTP client for Server outbound calls in tests.
func WithServerHTTPClient(client *http.Client) ServerOption {
	return func(s *Server) {
		s.httpClient = client
	}
}

type triggerPostCallReportTestCase struct {
	name          string
	callID        string
	ingressStatus int
	emptyIngress  bool
	noReporter    bool
	wantIngress   bool
	wantPath      string
	wantKey       string
	wantErr       bool
}

func runTriggerPostCallReportTest(t *testing.T, tc triggerPostCallReportTestCase) {
	t.Helper()
	var calledIngress bool
	var receivedPath string
	var receivedKey string
	var mu sync.Mutex

	ingressCode := tc.ingressStatus
	if ingressCode == 0 {
		ingressCode = http.StatusOK
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "ProsperaReport") {
			mu.Lock()
			calledIngress = true
			receivedPath = r.URL.Path
			receivedKey = r.Header.Get("Idempotency-Key")
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(ingressCode)
			if ingressCode >= 200 && ingressCode < 300 {
				_, _ = w.Write([]byte(`{"invocationId":"test-inv","status":"Accepted"}`))
			} else {
				_, _ = w.Write([]byte(`{"message":"restate error","code":500}`))
			}
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ingressURL := srv.URL
	if tc.emptyIngress {
		ingressURL = ""
	}

	cfg := &config.Config{
		Port:                  "4019",
		RestateIngressURL:     ingressURL,
		DefaultDiscordChannel: "prospera",
		BrainURL:              srv.URL,
	}
	st := fakes.NewFakeStore()
	if strings.TrimSpace(tc.callID) != "" {
		require.NoError(t, st.CreateOutboundCall(context.Background(), model.VoiceCall{
			CallID:       tc.callID,
			ReportStatus: "pending",
		}, 5), "CreateOutboundCall")
	}
	var rep *delivery.Reporter
	if !tc.noReporter {
		rep = delivery.NewReporter(fakes.StaticConfig{Cfg: cfg}, st, &fakes.FakeTwilio{})
	}
	server := NewServer(newTestConfigSource(cfg), st, &fakes.FakeTwilio{}, nil, nil, rep, WithServerHTTPClient(srv.Client()))

	err := server.triggerPostCallReport(context.Background(), tc.callID)
	require.Equal(t, tc.wantErr, err != nil, "triggerPostCallReport err = %v", err)
	server.Wait()

	mu.Lock()
	gotIngress := calledIngress
	path := receivedPath
	key := receivedKey
	mu.Unlock()

	assert.Equal(t, tc.wantIngress, gotIngress, "calledIngress")
	if tc.wantPath != "" {
		assert.Equal(t, tc.wantPath, path, "path")
	}
	if tc.wantKey != "" {
		assert.Equal(t, tc.wantKey, key, "key")
	}

	// Only the ProsperaReport object delivers; triggering never posts directly.
	call, err := st.GetCall(context.Background(), tc.callID)
	require.NoError(t, err, "GetCall")
	if call != nil {
		assert.Equal(t, "pending", call.ReportStatus, "call report status")
	}
}

func TestServer_TriggerPostCallReport_RestateIngress(t *testing.T) {
	t.Parallel()

	tests := []triggerPostCallReportTestCase{
		{name: "empty call id returns nil", callID: "   "},
		{name: "successful restate ingress invocation", callID: "call-restate-ok", wantIngress: true, wantPath: "/ProsperaReport/call-restate-ok/DeliverReport/send", wantKey: "prospera:report:call-restate-ok"},
		{name: "restate ingress failure without a bus returns error", callID: "call-restate-fail", ingressStatus: http.StatusInternalServerError, wantIngress: true, wantKey: "prospera:report:call-restate-fail", wantErr: true},
		{name: "empty restate ingress url returns error", callID: "call-no-ingress", emptyIngress: true, wantErr: true},
		{name: "no reporter returns error", callID: "call-no-mech", noReporter: true, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runTriggerPostCallReportTest(t, tc)
		})
	}
}

func TestServer_HangupActiveSessions(t *testing.T) {
	t.Parallel()

	// 1. Nil server or nil session manager returns cleanly
	var nilS *Server
	nilS.HangupActiveSessions()
	nilS.Drain(context.Background())
	emptyS := &Server{}
	emptyS.HangupActiveSessions()
	emptyS.Drain(context.Background())

	// 2. Active sessions have hangup initiated
	server, _, cfg := setupTestServer()
	require.NotNil(t, cfg, "setupTestServer returned nil config")
	server.Drain(nil)
	server.Drain(context.Background())

	sess := &stubSession{}
	server.sessionMgr.RegisterSession("call-hangup-1", sess)
	require.Equal(t, 1, server.sessionMgr.ActiveCount(), "active count")
	server.HangupActiveSessions()
	require.Equal(t, 1, sess.hangupCount(), "hangup count")
}

func TestServer_ResolveAndBindCall(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		nilStore  bool
		callID    string
		bindErr   string
		sid       string
		wantFound bool
	}{
		{name: "nil store returns nil", nilStore: true, callID: "c1", sid: "CA1", wantFound: false},
		{name: "bind provider sid error logs warning", callID: "call-bind-err", bindErr: "bind failure", sid: "CA-bind-err", wantFound: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var st voiceStore.Store
			if !tc.nilStore {
				fake := fakes.NewFakeStore()
				if tc.bindErr != "" {
					fake.BindErr = errors.New(tc.bindErr)
				}
				if tc.callID != "" {
					require.NoError(t, fake.CreateOutboundCall(context.Background(), model.VoiceCall{CallID: tc.callID}, 5), "CreateOutboundCall")
				}
				st = fake
			}
			server := NewServer(newTestConfigSource(&config.Config{}), st, nil, nil, nil, nil)
			req := httptest.NewRequest(http.MethodGet, "/?call_id="+tc.callID, http.NoBody)
			call := server.resolveAndBindCall(context.Background(), req, tc.sid)
			require.Equal(t, tc.wantFound, call != nil, "resolveAndBindCall() found")
		})
	}
}
