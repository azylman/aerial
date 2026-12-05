package twilio_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/trace"

	"github.com/azylman/aerial/services/prospera/internal/fakes"
	"github.com/azylman/aerial/services/prospera/internal/twilio"
)

func TestMain(m *testing.M) {
	fakes.InstallTestTracing()
	os.Exit(m.Run())
}

func TestValidateTwilioSignature(t *testing.T) {
	t.Parallel()

	token := "12345authtoken"
	targetURL := "https://prospera.aerial/twilio/voice?call_id=c123"
	form := url.Values{
		"CallSid": {"CA1234567890abcdef"},
		"From":    {"+15105550100"},
		"To":      {"+15105550199"},
		"Digits":  {"4"},
	}

	validSig := fakes.TwilioSignature(token, targetURL, form)

	tests := []struct {
		name      string
		token     string
		fullURL   string
		form      url.Values
		sig       string
		wantValid bool
	}{
		{
			name:      "exact match with form",
			token:     token,
			fullURL:   targetURL,
			form:      form,
			sig:       validSig,
			wantValid: true,
		},
		{
			name:      "nil form match",
			token:     token,
			fullURL:   targetURL,
			form:      nil,
			sig:       fakes.TwilioSignature(token, targetURL, nil),
			wantValid: true,
		},
		{
			name:      "tampered url",
			token:     token,
			fullURL:   targetURL + "&extra=1",
			form:      form,
			sig:       validSig,
			wantValid: false,
		},
		{
			name:      "tampered form value",
			token:     token,
			fullURL:   targetURL,
			form:      url.Values{"CallSid": {"CA999999"}},
			sig:       validSig,
			wantValid: false,
		},
		{
			name:      "wrong signature",
			token:     token,
			fullURL:   targetURL,
			form:      form,
			sig:       "invalid_base64_sig==",
			wantValid: false,
		},
		{
			name:      "empty auth token",
			token:     "",
			fullURL:   targetURL,
			form:      form,
			sig:       validSig,
			wantValid: false,
		},
		{
			name:      "empty signature",
			token:     token,
			fullURL:   targetURL,
			form:      form,
			sig:       "",
			wantValid: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := twilio.ValidateTwilioSignature(tc.token, tc.fullURL, tc.form, tc.sig)
			require.Equal(t, tc.wantValid, got, "ValidateTwilioSignature()")
		})
	}
}

func TestStreamTokenManager(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	mgr := twilio.NewStreamTokenManager(func() time.Time {
		return now
	}, nil)

	tests := []struct {
		name       string
		callID     string
		ttl        time.Duration
		advance    time.Duration
		wantFirst  bool
		wantReplay bool
	}{
		{
			name:       "valid token consumed once and rejected on replay",
			callID:     "call-101",
			ttl:        30 * time.Second,
			advance:    5 * time.Second,
			wantFirst:  true,
			wantReplay: false,
		},
		{
			name:       "expired token ttl zero rejected",
			callID:     "call-102",
			ttl:        0,
			advance:    0,
			wantFirst:  false,
			wantReplay: false,
		},
		{
			name:       "expired token past ttl rejected",
			callID:     "call-103",
			ttl:        10 * time.Second,
			advance:    15 * time.Second,
			wantFirst:  false,
			wantReplay: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			currentTime := now
			mgrInstance := twilio.NewStreamTokenManager(func() time.Time {
				return currentTime
			}, nil)

			token, err := mgrInstance.Issue(tc.callID, tc.ttl)
			require.NoError(t, err, "Issue() failed")
			require.Len(t, token, 64)

			currentTime = currentTime.Add(tc.advance)
			gotCallID, ok := mgrInstance.Consume(token)
			require.Equal(t, tc.wantFirst, ok, "first Consume() ok")
			if tc.wantFirst {
				require.Equal(t, tc.callID, gotCallID, "first Consume() callID")
			}

			gotReplayID, replayOK := mgrInstance.Consume(token)
			require.Equal(t, tc.wantReplay, replayOK, "replay Consume() ok")
			if replayOK {
				require.Empty(t, gotReplayID, "replay Consume() should return empty callID")
			}
		})
	}

	// Consume non-existent token
	_, ok := mgr.Consume("nonexistent_token_123")
	require.False(t, ok, "Consume(nonexistent) returned ok = true, want false")
}

func TestGenerateConnectStreamTwiML(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		streamURL   string
		mustContain []string
	}{
		{
			name:        "connect stream twiml with escaped url",
			streamURL:   "wss://prospera.aerial/twilio/media-stream?token=abc&call=123",
			mustContain: []string{"<Connect>", "<Stream url=\"wss://prospera.aerial/twilio/media-stream?token=abc&amp;call=123\"", "</Connect>"},
		},
		{
			name:        "connect stream twiml with query parameters",
			streamURL:   "wss://example.com/stream?a=1&b=2",
			mustContain: []string{"<Connect>", "<Stream url=\"wss://example.com/stream?a=1&amp;b=2\"", "</Connect>"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := twilio.GenerateConnectStreamTwiML(tc.streamURL)
			for _, exp := range tc.mustContain {
				require.Contains(t, got, exp, "generated TwiML")
			}
		})
	}
}

func TestGenerateVoicemailTwiML(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		greeting    string
		actionURL   string
		mustContain []string
	}{
		{
			name:        "voicemail twiml with escaped greeting and action",
			greeting:    "Hello & welcome to Aerial's line",
			actionURL:   "https://prospera.aerial/twilio/voicemail?call=1&foo=bar",
			mustContain: []string{"<Say>Hello &amp; welcome to Aerial&#39;s line</Say>", "<Record action=\"https://prospera.aerial/twilio/voicemail?call=1&amp;foo=bar\""},
		},
		{
			name:        "escape xml chars in greeting and callback",
			greeting:    "Hello <User> & friends",
			actionURL:   "https://example.com/cb?x=1&y=2",
			mustContain: []string{"Hello &lt;User&gt; &amp; friends", "https://example.com/cb?x=1&amp;y=2"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := twilio.GenerateVoicemailTwiML(tc.greeting, tc.actionURL)
			for _, exp := range tc.mustContain {
				require.Contains(t, got, exp, "generated TwiML")
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

type downloadRecordingTestCase struct {
	name         string
	rawURL       string
	redirectURL  string
	mockStatus   int
	mockBody     []byte
	mockType     string
	transportErr error
	redirectLoop bool
	failBodyRead bool
	wantErrSub   string
}

func TestDownloadRecording(t *testing.T) {
	t.Parallel()

	tests := []downloadRecordingTestCase{
		{
			name:       "rejects invalid url",
			rawURL:     "::not-a-url",
			wantErrSub: "invalid recording url",
		},
		{
			name:       "rejects non-https scheme",
			rawURL:     "http://169.254.169.254/latest/meta-data",
			wantErrSub: "https required",
		},
		{
			name:       "rejects untrusted host",
			rawURL:     "https://evil.example.com/recording.wav",
			wantErrSub: "untrusted recording host",
		},
		{
			name:         "transport failure",
			rawURL:       "https://api.twilio.com/rec.wav",
			transportErr: errors.New("network drop"),
			wantErrSub:   "download recording request failed",
		},
		{
			name:        "successful download with twiliocdn redirect and auth strip",
			rawURL:      "https://api.twilio.com/2010-04-01/Accounts/AC123/Recordings/RE123.wav",
			redirectURL: "https://media.twiliocdn.com/rec123.wav",
			mockStatus:  http.StatusOK,
			mockBody:    []byte("WAVE-AUDIO-DATA-BYTES"),
			mockType:    "audio/wav",
		},
		{
			name:       "rejects recording exceeding 8MB limit",
			rawURL:     "https://api.twilio.com/2010-04-01/Accounts/AC123/Recordings/huge.wav",
			mockStatus: http.StatusOK,
			mockBody:   make([]byte, 9*1024*1024),
			mockType:   "audio/wav",
			wantErrSub: "exceeds maximum size limit",
		},
		{
			name:        "rejects redirect to untrusted host",
			rawURL:      "https://api.twilio.com/2010-04-01/Accounts/AC123/Recordings/bad_redirect.wav",
			redirectURL: "https://attacker.com/stolen.wav",
			wantErrSub:  "redirect to untrusted host",
		},
		{
			name:       "rejects recording download with 404 status",
			rawURL:     "https://api.twilio.com/2010-04-01/Accounts/AC123/Recordings/notfound.wav",
			mockStatus: http.StatusNotFound,
			wantErrSub: "download recording returned status 404",
		},
		{
			name:         "rejects redirect loop after 10 redirects",
			rawURL:       "https://api.twilio.com/2010-04-01/Accounts/AC123/Recordings/loop.wav",
			redirectLoop: true,
			wantErrSub:   "stopped after 10 redirects",
		},
		{
			name:        "rejects redirect to insecure scheme",
			rawURL:      "https://api.twilio.com/2010-04-01/Accounts/AC123/Recordings/plain.wav",
			redirectURL: "http://insecure.example.com/rec.wav",
			wantErrSub:  "redirect to insecure scheme",
		},
		{
			name:         "rejects recording body read failure",
			rawURL:       "https://api.twilio.com/2010-04-01/Accounts/AC123/Recordings/unreadable.wav",
			mockStatus:   http.StatusOK,
			mockType:     "audio/wav",
			failBodyRead: true,
			wantErrSub:   "read recording body",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runDownloadRecordingCase(t, tc)
		})
	}
}

func runDownloadRecordingCase(t *testing.T, tc downloadRecordingTestCase) {
	t.Helper()
	tripper := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if tc.transportErr != nil {
			return nil, tc.transportErr
		}
		if tc.redirectLoop {
			header := make(http.Header)
			header.Set("Location", req.URL.String())
			return &http.Response{
				StatusCode: http.StatusFound,
				Header:     header,
				Body:       io.NopCloser(strings.NewReader("")),
			}, nil
		}
		if req.URL.Hostname() == "api.twilio.com" && tc.redirectURL != "" {
			assert.True(t, strings.HasPrefix(req.Header.Get("Authorization"), "Basic "), "api.twilio.com request missing Basic auth, got %q", req.Header.Get("Authorization"))
			header := make(http.Header)
			header.Set("Location", tc.redirectURL)
			return &http.Response{
				StatusCode: http.StatusFound,
				Header:     header,
				Body:       io.NopCloser(strings.NewReader("")),
			}, nil
		}
		if tc.redirectURL != "" && req.URL.Hostname() == "media.twiliocdn.com" {
			assert.Empty(t, req.Header.Get("Authorization"), "CDN redirect still contains Authorization header")
		}
		header := make(http.Header)
		if tc.mockType != "" {
			header.Set("Content-Type", tc.mockType)
		}
		rc := io.NopCloser(bytes.NewReader(tc.mockBody))
		if tc.failBodyRead {
			rc = io.NopCloser(&errSnippetReader{})
		}
		return &http.Response{
			StatusCode: tc.mockStatus,
			Header:     header,
			Body:       rc,
		}, nil
	})

	client := twilio.NewHTTPTwilioClient("AC123", "token123", twilio.WithTwilioHTTPClient(&http.Client{
		Transport: tripper,
	}))

	data, contentType, err := client.DownloadRecording(context.Background(), tc.rawURL)
	if tc.wantErrSub != "" {
		require.ErrorContains(t, err, tc.wantErrSub, "DownloadRecording()")
		return
	}
	require.NoError(t, err, "DownloadRecording()")
	require.Equal(t, tc.mockBody, data, "DownloadRecording() data")
	require.Equal(t, tc.mockType, contentType, "DownloadRecording() contentType")
}

type createCallTestCase struct {
	name       string
	req        twilio.CreateCallRequest
	statusCode int
	respBody   string
	wantSID    string
	wantErr    bool
	wantErrSub string
}

func TestHTTPTwilioClient_CreateCall(t *testing.T) {
	t.Parallel()

	tests := []createCallTestCase{
		{
			name: "successful call creation with AMD and SendDigits",
			req: twilio.CreateCallRequest{
				To:                     "+15105550199",
				From:                   "+15105550100",
				TwiMLURL:               "https://prospera.aerial/twilio/voice",
				AsyncAmdStatusCallback: "https://prospera.aerial/twilio/amd",
				SendDigits:             "ww1w2",
			},
			statusCode: http.StatusOK,
			respBody:   `{"sid":"CA9988776655"}`,
			wantSID:    "CA9988776655",
		},
		{
			name: "validation failure missing To",
			req: twilio.CreateCallRequest{
				From:     "+15105550100",
				TwiMLURL: "https://prospera.aerial/twilio/voice",
			},
			wantErr: true,
		},
		{
			name: "server returns 500 error",
			req: twilio.CreateCallRequest{
				To:       "+15105550199",
				From:     "+15105550100",
				TwiMLURL: "https://prospera.aerial/twilio/voice",
			},
			statusCode: http.StatusInternalServerError,
			respBody:   "internal error",
			wantErr:    true,
		},
		{
			name: "missing SID in response body",
			req: twilio.CreateCallRequest{
				To:       "+15105550199",
				From:     "+15105550100",
				TwiMLURL: "https://prospera.aerial/twilio/voice",
			},
			statusCode: http.StatusOK,
			respBody:   `{"status":"queued"}`,
			wantErr:    true,
		},
		{
			name: "successful call creation with status callback",
			req: twilio.CreateCallRequest{
				To:             "+15105550199",
				From:           "+15105550100",
				TwiMLURL:       "https://prospera.aerial/twilio/voice",
				StatusCallback: "https://prospera.aerial/twilio/status",
			},
			statusCode: http.StatusOK,
			respBody:   `{"sid":"CA1122334455"}`,
			wantSID:    "CA1122334455",
		},
		{
			name: "malformed JSON response body",
			req: twilio.CreateCallRequest{
				To:       "+15105550199",
				From:     "+15105550100",
				TwiMLURL: "https://prospera.aerial/twilio/voice",
			},
			statusCode: http.StatusOK,
			respBody:   `{"sid":`,
			wantErr:    true,
			wantErrSub: "decode call response",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runCreateCallCase(t, tc)
		})
	}
}

func runCreateCallCase(t *testing.T, tc createCallTestCase) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/2010-04-01/Accounts/AC123/Calls.json" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if tc.req.StatusCallback != "" && r.FormValue("StatusCallback") != tc.req.StatusCallback {
			http.Error(w, "missing StatusCallback", http.StatusBadRequest)
			return
		}
		if tc.req.SendDigits != "" && r.FormValue("SendDigits") != tc.req.SendDigits {
			http.Error(w, "missing SendDigits", http.StatusBadRequest)
			return
		}
		if tc.req.AsyncAmdStatusCallback != "" && r.FormValue("AsyncAmdStatusCallback") != tc.req.AsyncAmdStatusCallback {
			http.Error(w, "missing AsyncAmdStatusCallback", http.StatusBadRequest)
			return
		}
		if r.FormValue("AsyncAmd") != "true" || r.FormValue("MachineDetection") != "DetectMessageEnd" {
			http.Error(w, "missing AMD params", http.StatusBadRequest)
			return
		}
		if tc.statusCode != 0 {
			w.WriteHeader(tc.statusCode)
		}
		_, _ = w.Write([]byte(tc.respBody))
	}))
	t.Cleanup(server.Close)

	client := twilio.NewHTTPTwilioClient("AC123", "token123", twilio.WithTwilioBaseURL(server.URL), twilio.WithTwilioHTTPClient(server.Client()))
	sid, err := client.CreateCall(context.Background(), tc.req)
	if tc.wantErr {
		require.Error(t, err, "expected error, got nil")
		if tc.wantErrSub != "" {
			require.ErrorContains(t, err, tc.wantErrSub, "CreateCall()")
		}
		return
	}
	require.NoError(t, err)
	require.Equal(t, tc.wantSID, sid, "sid")
}

func TestHTTPTwilioClient_HangupCall(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		callSID    string
		statusCode int
		wantErr    bool
	}{
		{
			name:       "successful hangup",
			callSID:    "CA123",
			statusCode: http.StatusOK,
		},
		{
			name:    "empty call sid fails",
			callSID: "",
			wantErr: true,
		},
		{
			name:       "server returns 500 error",
			callSID:    "CA123",
			statusCode: http.StatusInternalServerError,
			wantErr:    true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/2010-04-01/Accounts/AC123/Calls/"+tc.callSID+".json" {
					http.Error(w, "not found", http.StatusNotFound)
					return
				}
				if err := r.ParseForm(); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				if r.FormValue("Status") != "completed" {
					http.Error(w, "expected completed status", http.StatusBadRequest)
					return
				}
				w.WriteHeader(tc.statusCode)
			}))
			t.Cleanup(server.Close)

			client := twilio.NewHTTPTwilioClient("AC123", "token123", twilio.WithTwilioBaseURL(server.URL), twilio.WithTwilioHTTPClient(server.Client()))
			err := client.HangupCall(context.Background(), tc.callSID)
			if tc.wantErr {
				require.Error(t, err, "expected error, got nil")
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestHTTPTwilioClient_IsCallActive(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		callSID       string
		statusCode    int
		respBody      string
		forceNotFound bool
		wantActive    bool
		wantErr       bool
	}{
		{
			name:       "active in-progress call",
			callSID:    "CA_active",
			statusCode: http.StatusOK,
			respBody:   `{"status":"in-progress"}`,
			wantActive: true,
		},
		{
			name:       "completed inactive call",
			callSID:    "CA_ended",
			statusCode: http.StatusOK,
			respBody:   `{"status":"completed"}`,
			wantActive: false,
		},
		{
			name:    "empty call sid fails",
			callSID: "",
			wantErr: true,
		},
		{
			name:       "server returns 500 error",
			callSID:    "CA123",
			statusCode: http.StatusInternalServerError,
			respBody:   "error",
			wantErr:    true,
		},
		{
			name:          "missing remote call reports inactive",
			callSID:       "CA_missing",
			forceNotFound: true,
			wantActive:    false,
		},
		{
			name:       "malformed JSON status body",
			callSID:    "CA123",
			statusCode: http.StatusOK,
			respBody:   `{"status":`,
			wantErr:    true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.forceNotFound {
					http.NotFound(w, r)
					return
				}
				if r.Method != http.MethodGet || r.URL.Path != "/2010-04-01/Accounts/AC123/Calls/"+tc.callSID+".json" {
					http.Error(w, "not found", http.StatusNotFound)
					return
				}
				if tc.statusCode != 0 {
					w.WriteHeader(tc.statusCode)
				}
				_, _ = w.Write([]byte(tc.respBody))
			}))
			t.Cleanup(server.Close)

			client := twilio.NewHTTPTwilioClient("AC123", "token123", twilio.WithTwilioBaseURL(server.URL), twilio.WithTwilioHTTPClient(server.Client()))
			active, err := client.IsCallActive(context.Background(), tc.callSID)
			if tc.wantErr {
				require.Error(t, err, "expected error, got nil")
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantActive, active, "active")
		})
	}
}

type sendSMSTestCase struct {
	name               string
	to                 string
	from               string
	body               string
	statusCallback     string
	wantStatusCallback string
	statusCode         int
	respBody           string
	wantSID            string
	wantErr            bool
}

func TestHTTPTwilioClient_SendSMS(t *testing.T) {
	t.Parallel()

	tests := []sendSMSTestCase{
		{
			name:       "successful sms dispatch without status callback",
			to:         "+15105550199",
			from:       "+15105550100",
			body:       "Hello test message",
			statusCode: http.StatusOK,
			respBody:   `{"sid":"SM12345"}`,
			wantSID:    "SM12345",
		},
		{
			name:               "successful sms dispatch with status callback",
			to:                 "+15105550199",
			from:               "+15105550100",
			body:               "Hello test message",
			statusCallback:     "  https://webhooks.example.com/api/webhooks/twilio/sms/status  ",
			wantStatusCallback: "https://webhooks.example.com/api/webhooks/twilio/sms/status",
			statusCode:         http.StatusOK,
			respBody:           `{"sid":"SM12346"}`,
			wantSID:            "SM12346",
		},
		{
			name:           "whitespace status callback is omitted",
			to:             "+15105550199",
			from:           "+15105550100",
			body:           "Hello test message",
			statusCallback: "   ",
			statusCode:     http.StatusOK,
			respBody:       `{"sid":"SM12347"}`,
			wantSID:        "SM12347",
		},
		{
			name:    "empty fields validation error",
			to:      "",
			from:    "",
			body:    "",
			wantErr: true,
		},
		{
			name:       "server returns 500 error",
			to:         "+15105550199",
			from:       "+15105550100",
			body:       "Hello test message",
			statusCode: http.StatusInternalServerError,
			respBody:   "internal error",
			wantErr:    true,
		},
		{
			name:       "malformed JSON response body",
			to:         "+15105550199",
			from:       "+15105550100",
			body:       "Hello test message",
			statusCode: http.StatusOK,
			respBody:   `{"sid":`,
			wantErr:    true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runSendSMSCase(t, tc)
		})
	}
}

func runSendSMSCase(t *testing.T, tc sendSMSTestCase) {
	t.Helper()
	var hasStatusCallback bool
	var gotStatusCallback string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/2010-04-01/Accounts/AC123/Messages.json" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if r.FormValue("To") != tc.to || r.FormValue("Body") != tc.body {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		hasStatusCallback = r.Form.Has("StatusCallback")
		gotStatusCallback = r.FormValue("StatusCallback")
		if tc.statusCode != 0 {
			w.WriteHeader(tc.statusCode)
		}
		_, _ = w.Write([]byte(tc.respBody))
	}))
	t.Cleanup(server.Close)

	client := twilio.NewHTTPTwilioClient("AC123", "token123", twilio.WithTwilioBaseURL(server.URL), twilio.WithTwilioHTTPClient(server.Client()))
	sid, err := client.SendSMS(context.Background(), tc.to, tc.from, tc.body, tc.statusCallback)
	if tc.wantErr {
		require.Error(t, err, "expected error, got nil")
		return
	}
	require.NoError(t, err)
	require.Equal(t, tc.wantSID, sid, "sid")
	if tc.wantStatusCallback != "" {
		require.True(t, hasStatusCallback, "expected StatusCallback form parameter")
		require.Equal(t, tc.wantStatusCallback, gotStatusCallback, "StatusCallback")
	} else {
		require.False(t, hasStatusCallback, "expected StatusCallback form parameter to be omitted")
	}
}

type ensurePhoneNumberTestCase struct {
	name                string
	ownedBody           string
	ownedCode           int
	updateCode          int
	searchBody          string
	searchCode          int
	buyBody             string
	buyCode             int
	emptyAreaCode       bool
	failSearchTransport bool
	failBuyTransport    bool
	wantNumber          string
	wantErr             bool
	wantErrSub          string
}

func TestHTTPTwilioClient_EnsurePhoneNumber(t *testing.T) {
	t.Parallel()

	tests := []ensurePhoneNumberTestCase{
		{
			name:       "existing owned number updated",
			ownedBody:  `{"incoming_phone_numbers":[{"sid":"PN111","phone_number":"+15105550100","voice_url":"http://old"}]}`,
			ownedCode:  http.StatusOK,
			updateCode: http.StatusOK,
			wantNumber: "+15105550100",
		},
		{
			name:       "purchase available number when none owned",
			ownedBody:  `{"incoming_phone_numbers":[]}`,
			ownedCode:  http.StatusOK,
			searchBody: `{"available_phone_numbers":[{"phone_number":"+15105550999"}]}`,
			searchCode: http.StatusOK,
			buyBody:    `{"phone_number":"+15105550999"}`,
			buyCode:    http.StatusOK,
			wantNumber: "+15105550999",
		},
		{
			name:      "list incoming numbers returns error",
			ownedCode: http.StatusInternalServerError,
			wantErr:   true,
		},
		{
			name:       "search numbers returns error",
			ownedBody:  `{"incoming_phone_numbers":[]}`,
			ownedCode:  http.StatusOK,
			searchCode: http.StatusInternalServerError,
			wantErr:    true,
		},
		{
			name:       "no numbers available in area code",
			ownedBody:  `{"incoming_phone_numbers":[]}`,
			ownedCode:  http.StatusOK,
			searchBody: `{"available_phone_numbers":[]}`,
			searchCode: http.StatusOK,
			wantErr:    true,
		},
		{
			name:       "owned number webhook update failure",
			ownedBody:  `{"incoming_phone_numbers":[{"sid":"PN111","phone_number":"+15105550100","voice_url":"http://old"}]}`,
			ownedCode:  http.StatusOK,
			updateCode: http.StatusInternalServerError,
			wantErr:    true,
		},
		{
			name:       "malformed owned numbers body",
			ownedBody:  `{"incoming_phone_numbers":`,
			ownedCode:  http.StatusOK,
			wantErr:    true,
			wantErrSub: "decode incoming numbers",
		},
		{
			name:          "default area code purchase when empty",
			ownedBody:     `{"incoming_phone_numbers":[]}`,
			ownedCode:     http.StatusOK,
			searchBody:    `{"available_phone_numbers":[{"phone_number":"+15105550100"}]}`,
			searchCode:    http.StatusOK,
			buyBody:       `{"phone_number":"+15105550100"}`,
			buyCode:       http.StatusOK,
			emptyAreaCode: true,
			wantNumber:    "+15105550100",
		},
		{
			name:                "search transport failure",
			ownedBody:           `{"incoming_phone_numbers":[]}`,
			ownedCode:           http.StatusOK,
			failSearchTransport: true,
			wantErr:             true,
		},
		{
			name:       "malformed search body",
			ownedBody:  `{"incoming_phone_numbers":[]}`,
			ownedCode:  http.StatusOK,
			searchBody: `{"available_phone_numbers":`,
			searchCode: http.StatusOK,
			wantErr:    true,
			wantErrSub: "decode available numbers",
		},
		{
			name:             "buy transport failure",
			ownedBody:        `{"incoming_phone_numbers":[]}`,
			ownedCode:        http.StatusOK,
			searchBody:       `{"available_phone_numbers":[{"phone_number":"+15105550999"}]}`,
			searchCode:       http.StatusOK,
			failBuyTransport: true,
			wantErr:          true,
		},
		{
			name:       "buy status failure",
			ownedBody:  `{"incoming_phone_numbers":[]}`,
			ownedCode:  http.StatusOK,
			searchBody: `{"available_phone_numbers":[{"phone_number":"+15105550999"}]}`,
			searchCode: http.StatusOK,
			buyBody:    "purchase failed",
			buyCode:    http.StatusInternalServerError,
			wantErr:    true,
		},
		{
			name:       "malformed buy body",
			ownedBody:  `{"incoming_phone_numbers":[]}`,
			ownedCode:  http.StatusOK,
			searchBody: `{"available_phone_numbers":[{"phone_number":"+15105550999"}]}`,
			searchCode: http.StatusOK,
			buyBody:    `{"phone_number":`,
			buyCode:    http.StatusOK,
			wantErr:    true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runEnsurePhoneNumberCase(t, tc)
		})
	}
}

func handleEnsurePhoneMock(t *testing.T, w http.ResponseWriter, r *http.Request, tc ensurePhoneNumberTestCase) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/2010-04-01/Accounts/AC123/IncomingPhoneNumbers.json":
		if tc.ownedCode != 0 {
			w.WriteHeader(tc.ownedCode)
		}
		_, _ = w.Write([]byte(tc.ownedBody))
	case r.Method == http.MethodPost && r.URL.Path == "/2010-04-01/Accounts/AC123/IncomingPhoneNumbers/PN111.json":
		handleUpdatePhoneNumberMock(t, w, r, tc.updateCode)
	case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "AvailablePhoneNumbers"):
		if tc.emptyAreaCode {
			assert.Equal(t, "510", r.URL.Query().Get("AreaCode"), "AreaCode want 510 default")
		}
		if tc.searchCode != 0 {
			w.WriteHeader(tc.searchCode)
		}
		_, _ = w.Write([]byte(tc.searchBody))
	case r.Method == http.MethodPost && r.URL.Path == "/2010-04-01/Accounts/AC123/IncomingPhoneNumbers.json":
		handleBuyPhoneNumberMock(t, w, r, tc.buyCode, tc.buyBody)
	default:
		http.NotFound(w, r)
	}
}

func handleUpdatePhoneNumberMock(t *testing.T, w http.ResponseWriter, r *http.Request, code int) {
	t.Helper()
	assert.NoError(t, r.ParseForm(), "ParseForm failed")
	assert.Equal(t, "https://prospera.aerial/api/webhooks/twilio/voice", r.FormValue("VoiceUrl"), "VoiceUrl")
	assert.Equal(t, "https://prospera.aerial/api/webhooks/twilio/status", r.FormValue("StatusCallback"), "StatusCallback")
	assert.Equal(t, "https://prospera.aerial/api/webhooks/twilio/sms", r.FormValue("SmsUrl"), "SmsUrl")
	if code != 0 {
		w.WriteHeader(code)
	}
}

func handleBuyPhoneNumberMock(t *testing.T, w http.ResponseWriter, r *http.Request, code int, body string) {
	t.Helper()
	assert.NoError(t, r.ParseForm(), "ParseForm failed")
	if r.FormValue("VoiceUrl") != "" {
		assert.Equal(t, "https://prospera.aerial/api/webhooks/twilio/voice", r.FormValue("VoiceUrl"), "buy VoiceUrl")
	}
	if code != 0 {
		w.WriteHeader(code)
	}
	_, _ = w.Write([]byte(body))
}

func runEnsurePhoneNumberCase(t *testing.T, tc ensurePhoneNumberTestCase) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handleEnsurePhoneMock(t, w, r, tc)
	}))
	t.Cleanup(server.Close)

	httpClient := server.Client()
	if tc.failSearchTransport || tc.failBuyTransport {
		baseTransport := httpClient.Transport
		httpClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			if tc.failSearchTransport && req.Method == http.MethodGet && strings.Contains(req.URL.Path, "AvailablePhoneNumbers") {
				return nil, errors.New("search transport drop")
			}
			if tc.failBuyTransport && req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/IncomingPhoneNumbers.json") {
				return nil, errors.New("buy transport drop")
			}
			return baseTransport.RoundTrip(req)
		})}
	}

	area := "510"
	if tc.emptyAreaCode {
		area = ""
	}
	client := twilio.NewHTTPTwilioClient("AC123", "token123", twilio.WithTwilioBaseURL(server.URL), twilio.WithTwilioHTTPClient(httpClient))
	phone, err := client.EnsurePhoneNumber(context.Background(), area, "https://prospera.aerial")
	if tc.wantErr {
		require.Error(t, err, "expected error, got nil")
		if tc.wantErrSub != "" {
			require.ErrorContains(t, err, tc.wantErrSub, "EnsurePhoneNumber()")
		}
		return
	}
	require.NoError(t, err)
	require.Equal(t, tc.wantNumber, phone, "phone")
}

func TestHTTPTwilioClient_NetworkErrors(t *testing.T) {
	t.Parallel()

	clientBad := twilio.NewHTTPTwilioClient("AC123", "token123", twilio.WithTwilioBaseURL("http://127.0.0.1:1"))

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	_, err := clientBad.CreateCall(ctx, twilio.CreateCallRequest{To: "+15105550199", From: "+15105550100", TwiMLURL: "https://test"})
	assert.Error(t, err, "expected create call network error")
	assert.Error(t, clientBad.HangupCall(ctx, "CA123"), "expected hangup network error")
	_, err = clientBad.IsCallActive(ctx, "CA123")
	assert.Error(t, err, "expected is call active network error")
	_, err = clientBad.SendSMS(ctx, "+15105550199", "+15105550100", "test", "")
	assert.Error(t, err, "expected send sms network error")
	_, err = clientBad.EnsurePhoneNumber(ctx, "510", "https://test")
	assert.Error(t, err, "expected ensure phone number network error")
}

func TestReadBodySnippet(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "sample error body", twilio.ReadBodySnippet(strings.NewReader("sample error body")), "readBodySnippet")
	assert.Empty(t, twilio.ReadBodySnippet(&errSnippetReader{}), "readBodySnippet on error")
}

type errSnippetReader struct{}

func (*errSnippetReader) Read(p []byte) (int, error) {
	return 0, errors.New("read error")
}

func TestEscapeXML(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in   string
		want string
	}{
		{"normal", "normal"},
		{"<tag>&'\"", "&lt;tag&gt;&amp;&#39;&#34;"},
	}
	for _, tc := range tests {
		require.Equal(t, tc.want, twilio.EscapeXML(tc.in), "EscapeXML(%q)", tc.in)
	}
}

func TestStreamTokenManager_EntropyError(t *testing.T) {
	t.Parallel()
	mgr := twilio.NewStreamTokenManager(nil, func([]byte) (int, error) {
		return 0, errors.New("entropy error")
	})
	_, err := mgr.Issue("c1", time.Minute)
	require.Error(t, err, "expected error on entropy failure")
}

func TestNewHTTPTwilioClient_TraceHeaders(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		withParent bool
	}{
		{name: "traced caller sends no trace headers to twilio", withParent: true},
		{name: "untraced caller sends no trace headers to twilio"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := "unreached"
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r.Header.Get("Traceparent")
				w.WriteHeader(http.StatusOK)
			}))
			t.Cleanup(srv.Close)
			ctx := context.Background()
			if tc.withParent {
				var span trace.Span
				ctx, span = otel.Tracer("test").Start(ctx, "caller")
				span.End()
			}
			require.NoError(t, twilio.NewHTTPTwilioClient("AC1", "tok", twilio.WithTwilioBaseURL(srv.URL)).HangupCall(ctx, "CA1"), "HangupCall")
			assert.Empty(t, got, "twilio request traceparent")
		})
	}
}
