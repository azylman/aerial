// Package twilioclient configures Twilio IncomingPhoneNumbers voice, status,
// and SMS webhook URLs via the Twilio REST API.
package twilioclient

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/sanitizer"
)

const (
	errDomain        = "setup-wizard.twilioclient"
	defaultBaseURL   = "https://api.twilio.com"
	defaultTimeout   = 15 * time.Second
	maxResponseBytes = 1 << 20
)

// WebhookResult describes the Twilio phone number SID and wired webhook URLs.
type WebhookResult struct {
	PhoneSID       string `json:"phone_sid"`
	VoiceURL       string `json:"voice_url"`
	StatusCallback string `json:"status_callback"`
	SMSURL         string `json:"sms_url"`
}

// Client configures Twilio phone number webhooks against the Twilio REST API.
type Client struct {
	baseURL    string
	httpClient *http.Client
}

// NewClient constructs a Twilio REST API client with explicit dependencies.
func NewClient(baseURL string, httpClient *http.Client) *Client {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmed == "" {
		trimmed = defaultBaseURL
	}
	client := httpClient
	if client == nil {
		client = &http.Client{
			Transport: &http.Transport{},
			Timeout:   defaultTimeout,
		}
	}
	return &Client{
		baseURL:    trimmed,
		httpClient: client,
	}
}

// WirePhoneNumberWebhooks looks up phoneNumber on the Twilio account and updates
// its VoiceUrl, StatusCallback, and SmsUrl to match Prospera's webhook paths.
func (c *Client) WirePhoneNumberWebhooks(ctx context.Context, accountSID, authToken, phoneNumber, webhookBaseURL string) (WebhookResult, error) {
	sid := strings.TrimSpace(accountSID)
	tok := strings.TrimSpace(authToken)
	phone := strings.TrimSpace(phoneNumber)
	base := strings.TrimRight(strings.TrimSpace(webhookBaseURL), "/")

	if sid == "" {
		return WebhookResult{}, oops.In(errDomain).New("twilio account SID is required")
	}
	if tok == "" {
		return WebhookResult{}, oops.In(errDomain).New("twilio auth token is required")
	}
	if phone == "" {
		return WebhookResult{}, oops.In(errDomain).New("twilio phone number is required")
	}
	if base == "" {
		return WebhookResult{}, oops.In(errDomain).New("webhook base URL is required")
	}

	sanitizer.RegisterSensitiveTokens(tok)

	if !strings.HasSuffix(base, "/api/webhooks") {
		base += "/api/webhooks"
	}
	voiceURL := base + "/twilio/voice"
	statusURL := base + "/twilio/status"
	smsURL := base + "/twilio/sms"

	phoneSID, err := c.lookupPhoneNumberSID(ctx, sid, tok, phone)
	if err != nil {
		return WebhookResult{}, err
	}

	if err := c.updatePhoneNumberWebhooks(ctx, sid, tok, phoneSID, voiceURL, statusURL, smsURL); err != nil {
		return WebhookResult{}, err
	}

	return WebhookResult{
		PhoneSID:       phoneSID,
		VoiceURL:       voiceURL,
		StatusCallback: statusURL,
		SMSURL:         smsURL,
	}, nil
}

func (c *Client) lookupPhoneNumberSID(ctx context.Context, accountSID, authToken, phoneNumber string) (string, error) {
	endpoint := c.baseURL + "/2010-04-01/Accounts/" + url.PathEscape(accountSID) + "/IncomingPhoneNumbers.json?PhoneNumber=" + url.QueryEscape(phoneNumber)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, http.NoBody)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "build twilio phone lookup request")
	}
	req.SetBasicAuth(accountSID, authToken)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "lookup twilio phone number")
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "read twilio phone lookup response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", oops.In(errDomain).With("status_code", resp.StatusCode).Errorf("twilio phone lookup failed with status %d", resp.StatusCode)
	}

	var payload struct {
		IncomingPhoneNumbers []struct {
			SID string `json:"sid"`
		} `json:"incoming_phone_numbers"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return "", oops.In(errDomain).Wrapf(err, "decode twilio phone lookup response")
	}
	if len(payload.IncomingPhoneNumbers) == 0 || strings.TrimSpace(payload.IncomingPhoneNumbers[0].SID) == "" {
		return "", oops.In(errDomain).With("phone_number", phoneNumber).New("phone number was not found on the Twilio account")
	}
	return strings.TrimSpace(payload.IncomingPhoneNumbers[0].SID), nil
}

func (c *Client) updatePhoneNumberWebhooks(ctx context.Context, accountSID, authToken, phoneSID, voiceURL, statusURL, smsURL string) error {
	endpoint := c.baseURL + "/2010-04-01/Accounts/" + url.PathEscape(accountSID) + "/IncomingPhoneNumbers/" + url.PathEscape(phoneSID) + ".json"
	form := url.Values{
		"VoiceUrl":       {voiceURL},
		"StatusCallback": {statusURL},
		"SmsUrl":         {smsURL},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "build twilio webhook update request")
	}
	req.SetBasicAuth(accountSID, authToken)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "update twilio phone webhooks")
	}
	defer func() { _ = resp.Body.Close() }()

	if _, err := io.Copy(io.Discard, io.LimitReader(resp.Body, maxResponseBytes)); err != nil {
		return oops.In(errDomain).Wrapf(err, "read twilio webhook update response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return oops.In(errDomain).With("status_code", resp.StatusCode).With("phone_sid", phoneSID).Errorf("twilio webhook update failed with status %d", resp.StatusCode)
	}
	return nil
}
