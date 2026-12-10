package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/twilioclient"
)

type fakeTwilio struct {
	res      twilioclient.WebhookResult
	err      error
	lastSID  string
	lastTok  string
	lastFrom string
	lastBase string
}

func (f *fakeTwilio) WirePhoneNumberWebhooks(_ context.Context, accountSID, authToken, phoneNumber, webhookBaseURL string) (twilioclient.WebhookResult, error) {
	f.lastSID = accountSID
	f.lastTok = authToken
	f.lastFrom = phoneNumber
	f.lastBase = webhookBaseURL
	if f.err != nil {
		return twilioclient.WebhookResult{}, f.err
	}
	return f.res, nil
}

func TestServer_TwilioWebhookAutoWiring(t *testing.T) {
	t.Parallel()

	inf := &fakeInfisical{
		projectID: "proj-1",
		stored:    map[string]string{"TWILIO_AUTH_TOKEN": "stored-tok"},
	}
	tw := &fakeTwilio{
		res: twilioclient.WebhookResult{
			PhoneSID:       "PN123",
			VoiceURL:       "https://voice.example.com/api/webhooks/twilio/voice",
			StatusCallback: "https://voice.example.com/api/webhooks/twilio/status",
			SMSURL:         "https://voice.example.com/api/webhooks/twilio/sms",
		},
	}
	s := NewServer(Deps{
		Infisical:          inf,
		InfisicalProjectID: "proj-1",
		Twilio:             tw,
	})

	// Uses submitted TWILIO_AUTH_TOKEN and returns wired status + callback URLs.
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/twilio", map[string]any{
		"twilio_account_sid":      "AC1234567890",
		"twilio_from_number":      "+15551234567",
		"public_webhook_base_url": "https://voice.example.com",
		"secrets":                 map[string]string{"TWILIO_AUTH_TOKEN": "fresh-tok"},
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "fresh-tok", tw.lastTok)
	assert.Contains(t, rec.Body.String(), `"twilio_webhooks_status":"wired"`)
	assert.Contains(t, rec.Body.String(), `"https://voice.example.com/api/webhooks/twilio/voice"`)
	assert.Contains(t, rec.Body.String(), `"https://voice.example.com/api/webhooks/twilio/sms"`)

	// Best-effort: Twilio API error does not fail addon save.
	tw.err = errors.New("phone number was not found on the Twilio account")
	rec = httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/twilio", map[string]any{
		"twilio_account_sid":      "AC1234567890",
		"twilio_from_number":      "+15551234567",
		"public_webhook_base_url": "https://voice.example.com",
		"secrets":                 map[string]string{"TWILIO_AUTH_TOKEN": "fresh-tok"},
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, rec.Body.String(), `"twilio_webhooks_status":"error"`)
	assert.Contains(t, rec.Body.String(), `"twilio_webhooks_error":"phone number was not found on the Twilio account"`)
}

func TestServer_TwilioWebhookAutoWiring_InfisicalFallback(t *testing.T) {
	t.Parallel()

	inf := &fakeInfisical{
		projectID: "proj-1",
		stored:    map[string]string{"TWILIO_AUTH_TOKEN": "stored-tok"},
	}
	tw := &fakeTwilio{
		res: twilioclient.WebhookResult{
			PhoneSID:       "PN123",
			VoiceURL:       "https://voice.example.com/api/webhooks/twilio/voice",
			StatusCallback: "https://voice.example.com/api/webhooks/twilio/status",
			SMSURL:         "https://voice.example.com/api/webhooks/twilio/sms",
		},
	}
	s := NewServer(Deps{
		Infisical:          inf,
		InfisicalProjectID: "proj-1",
		Twilio:             tw,
	})

	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/addons/twilio", map[string]any{
		"project_id":              "proj-1",
		"twilio_account_sid":      "AC1234567890",
		"twilio_from_number":      "+15551234567",
		"public_webhook_base_url": "https://voice.example.com",
	}))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "stored-tok", tw.lastTok)
	assert.Contains(t, rec.Body.String(), `"twilio_webhooks_status":"wired"`)
}
