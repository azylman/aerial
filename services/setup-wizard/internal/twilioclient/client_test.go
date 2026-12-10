package twilioclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewClient_Defaults(t *testing.T) {
	t.Parallel()

	c := NewClient("", nil)
	require.NotNil(t, c)
	assert.Equal(t, defaultBaseURL, c.baseURL)
	require.NotNil(t, c.httpClient)
	assert.Equal(t, defaultTimeout, c.httpClient.Timeout)
	assert.NotNil(t, c.httpClient.Transport)
}

func TestWirePhoneNumberWebhooks_ValidationErrors(t *testing.T) {
	t.Parallel()

	c := NewClient("https://example.invalid", nil)
	tests := []struct {
		name           string
		accountSID     string
		authToken      string
		phoneNumber    string
		webhookBaseURL string
		wantErr        string
	}{
		{
			name:           "missing account SID",
			authToken:      "tok",
			phoneNumber:    "+15551234567",
			webhookBaseURL: "https://voice.example.com",
			wantErr:        "account SID",
		},
		{
			name:           "missing auth token",
			accountSID:     "AC123",
			phoneNumber:    "+15551234567",
			webhookBaseURL: "https://voice.example.com",
			wantErr:        "auth token",
		},
		{
			name:           "missing phone number",
			accountSID:     "AC123",
			authToken:      "tok",
			webhookBaseURL: "https://voice.example.com",
			wantErr:        "phone number",
		},
		{
			name:        "missing webhook base URL",
			accountSID:  "AC123",
			authToken:   "tok",
			phoneNumber: "+15551234567",
			wantErr:     "webhook base URL",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := c.WirePhoneNumberWebhooks(t.Context(), tc.accountSID, tc.authToken, tc.phoneNumber, tc.webhookBaseURL)
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestWirePhoneNumberWebhooks_Success(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		webhookBaseURL string
		wantVoice      string
		wantStatus     string
		wantSMS        string
	}{
		{
			name:           "appends api webhooks prefix",
			webhookBaseURL: "https://voice.example.com/",
			wantVoice:      "https://voice.example.com/api/webhooks/twilio/voice",
			wantStatus:     "https://voice.example.com/api/webhooks/twilio/status",
			wantSMS:        "https://voice.example.com/api/webhooks/twilio/sms",
		},
		{
			name:           "preserves existing api webhooks suffix",
			webhookBaseURL: "https://voice.example.com/api/webhooks/",
			wantVoice:      "https://voice.example.com/api/webhooks/twilio/voice",
			wantStatus:     "https://voice.example.com/api/webhooks/twilio/status",
			wantSMS:        "https://voice.example.com/api/webhooks/twilio/sms",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var gotVoice, gotStatus, gotSMS string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				user, pass, ok := r.BasicAuth()
				assert.True(t, ok)
				assert.Equal(t, "AC123456", user)
				assert.Equal(t, "secret-token", pass)

				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/2010-04-01/Accounts/AC123456/IncomingPhoneNumbers.json":
					assert.Equal(t, "+15551234567", r.URL.Query().Get("PhoneNumber"))
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"incoming_phone_numbers":[{"sid":"PN999888"}]}`))
				case r.Method == http.MethodPost && r.URL.Path == "/2010-04-01/Accounts/AC123456/IncomingPhoneNumbers/PN999888.json":
					assert.Equal(t, "application/x-www-form-urlencoded", r.Header.Get("Content-Type"))
					require.NoError(t, r.ParseForm())
					gotVoice = r.FormValue("VoiceUrl")
					gotStatus = r.FormValue("StatusCallback")
					gotSMS = r.FormValue("SmsUrl")
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"sid":"PN999888"}`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()

			c := NewClient(srv.URL, srv.Client())
			res, err := c.WirePhoneNumberWebhooks(t.Context(), "AC123456", "secret-token", "+15551234567", tc.webhookBaseURL)
			require.NoError(t, err)
			assert.Equal(t, WebhookResult{
				PhoneSID:       "PN999888",
				VoiceURL:       tc.wantVoice,
				StatusCallback: tc.wantStatus,
				SMSURL:         tc.wantSMS,
			}, res)
			assert.Equal(t, tc.wantVoice, gotVoice)
			assert.Equal(t, tc.wantStatus, gotStatus)
			assert.Equal(t, tc.wantSMS, gotSMS)
		})
	}
}

func TestWirePhoneNumberWebhooks_PhoneNotFound(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"incoming_phone_numbers":[]}`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, srv.Client())
	_, err := c.WirePhoneNumberWebhooks(t.Context(), "AC123456", "secret-token", "+15550000000", "https://voice.example.com")
	require.Error(t, err)
	assert.ErrorContains(t, err, "not found on the Twilio account")
}

func TestWirePhoneNumberWebhooks_LookupHTTPError(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	c := NewClient(srv.URL, srv.Client())
	_, err := c.WirePhoneNumberWebhooks(t.Context(), "AC123456", "bad-token", "+15551234567", "https://voice.example.com")
	require.Error(t, err)
	assert.ErrorContains(t, err, "status 401")
}

func TestWirePhoneNumberWebhooks_LookupInvalidJSON(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`not-json`))
	}))
	defer srv.Close()

	c := NewClient(srv.URL, srv.Client())
	_, err := c.WirePhoneNumberWebhooks(t.Context(), "AC123456", "secret-token", "+15551234567", "https://voice.example.com")
	require.Error(t, err)
	assert.ErrorContains(t, err, "decode twilio phone lookup response")
}

func TestWirePhoneNumberWebhooks_UpdateHTTPError(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"incoming_phone_numbers":[{"sid":"PN123"}]}`))
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	c := NewClient(srv.URL, srv.Client())
	_, err := c.WirePhoneNumberWebhooks(t.Context(), "AC123456", "secret-token", "+15551234567", "https://voice.example.com")
	require.Error(t, err)
	assert.ErrorContains(t, err, "status 500")
}

func TestWirePhoneNumberWebhooks_CancelledContext(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	c := NewClient(srv.URL, srv.Client())
	_, err := c.WirePhoneNumberWebhooks(ctx, "AC123456", "secret-token", "+15551234567", "https://voice.example.com")
	require.Error(t, err)
}

func TestWirePhoneNumberWebhooks_InvalidBaseURL(t *testing.T) {
	t.Parallel()

	c := NewClient("://bad-url", nil)
	_, err := c.WirePhoneNumberWebhooks(t.Context(), "AC123456", "secret-token", "+15551234567", "https://voice.example.com")
	require.Error(t, err)
	assert.ErrorContains(t, err, "build twilio phone lookup request")
}

func TestWirePhoneNumberWebhooks_UpdateTransportError(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"incoming_phone_numbers":[{"sid":"PN123"}]}`))
			return
		}
		cancel()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := NewClient(srv.URL, srv.Client())
	_, err := c.WirePhoneNumberWebhooks(ctx, "AC123456", "secret-token", "+15551234567", "https://voice.example.com")
	require.Error(t, err)
	assert.ErrorContains(t, err, "update twilio phone webhooks")
}
