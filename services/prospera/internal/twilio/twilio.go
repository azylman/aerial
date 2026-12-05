package twilio

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/tracing"
)

// errDomain is the oops domain for errors built in this package.
const errDomain = "prospera.twilio"

var twilioHostRegex = regexp.MustCompile(`^(?:api\.twilio\.com|.*\.twiliocdn\.com)$`)

func readBodySnippet(r io.Reader) string {
	b, err := io.ReadAll(io.LimitReader(r, 4096))
	if err != nil {
		return ""
	}
	return string(b)
}

// CreateCallRequest encapsulates arguments for dialing an outbound call via Twilio.
type CreateCallRequest struct {
	To                     string
	From                   string
	TwiMLURL               string
	StatusCallback         string
	AsyncAmdStatusCallback string
	SendDigits             string
	MachineDetection       string
	AsyncAmd               string
}

// TwilioClient defines the outbound Twilio telephony interface.
type TwilioClient interface {
	CreateCall(ctx context.Context, req CreateCallRequest) (string, error)
	HangupCall(ctx context.Context, providerCallSID string) error
	IsCallActive(ctx context.Context, providerCallSID string) (bool, error)
	SendSMS(ctx context.Context, to, from, body, statusCallback string) (string, error)
	EnsurePhoneNumber(ctx context.Context, areaCode, webhookBaseURL string) (string, error)
	DownloadRecording(ctx context.Context, recordingURL string) ([]byte, string, error)
}

// TwilioOption configures HTTPTwilioClient.
type TwilioOption func(*HTTPTwilioClient)

// HTTPTwilioClient implements TwilioClient using standard HTTP requests.
type HTTPTwilioClient struct {
	accountSID string
	authToken  string
	baseURL    string
	httpClient *http.Client
}

// NewHTTPTwilioClient initializes an HTTPTwilioClient.
func NewHTTPTwilioClient(accountSID, authToken string, opts ...TwilioOption) *HTTPTwilioClient {
	c := &HTTPTwilioClient{
		accountSID: accountSID,
		authToken:  authToken,
		baseURL:    "https://api.twilio.com",
		httpClient: tracing.ExternalClient(&http.Client{Timeout: 30 * time.Second}),
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

func (c *HTTPTwilioClient) accountURL(relPath string) string {
	return fmt.Sprintf("%s/2010-04-01/Accounts/%s/%s", c.baseURL, c.accountSID, relPath)
}

func (c *HTTPTwilioClient) doAccountRequest(ctx context.Context, method, relPath string, form url.Values, opLabel string) (*http.Response, error) {
	var body io.Reader = http.NoBody
	if form != nil {
		body = strings.NewReader(form.Encode())
	}

	httpReq, err := http.NewRequestWithContext(ctx, method, c.accountURL(relPath), body)
	if err != nil {
		return nil, err
	}
	if form != nil {
		httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	httpReq.SetBasicAuth(c.accountSID, c.authToken)

	resp, err := c.httpClient.Do(httpReq)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "twilio: %s", opLabel)
	}
	return resp, nil
}

func (c *HTTPTwilioClient) doAccountJSON(ctx context.Context, method, relPath string, form url.Values, opLabel, decodeLabel string, dst any) error {
	resp, err := c.doAccountRequest(ctx, method, relPath, form, opLabel)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return oops.In(errDomain).Errorf("twilio: %s status %d: %s", opLabel, resp.StatusCode, readBodySnippet(resp.Body))
	}

	if err := json.NewDecoder(resp.Body).Decode(dst); err != nil {
		return oops.In(errDomain).Wrapf(err, "twilio: %s", decodeLabel)
	}
	return nil
}

func (c *HTTPTwilioClient) getJSON(ctx context.Context, relPath, opLabel, decodeLabel string, dst any) error {
	return c.doAccountJSON(ctx, http.MethodGet, relPath, nil, opLabel, decodeLabel, dst)
}

func (c *HTTPTwilioClient) postFormJSON(ctx context.Context, relPath, opLabel, decodeLabel string, data url.Values, dst any) error {
	return c.doAccountJSON(ctx, http.MethodPost, relPath, data, opLabel, decodeLabel, dst)
}

func (c *HTTPTwilioClient) postFormNoContent(ctx context.Context, relPath, opLabel string, data url.Values) error {
	resp, err := c.doAccountRequest(ctx, http.MethodPost, relPath, data, opLabel)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return oops.In(errDomain).Errorf("twilio: %s status %d: %s", opLabel, resp.StatusCode, readBodySnippet(resp.Body))
	}
	return nil
}

// CreateCall initiates an outbound call with Async AMD enabled.
func (c *HTTPTwilioClient) CreateCall(ctx context.Context, req CreateCallRequest) (string, error) {
	if req.To == "" || req.From == "" || req.TwiMLURL == "" {
		return "", oops.In(errDomain).Errorf("twilio: to, from, and url are required")
	}

	vals := url.Values{}
	vals.Set("To", req.To)
	vals.Set("From", req.From)
	vals.Set("Url", req.TwiMLURL)
	if req.StatusCallback != "" {
		vals.Set("StatusCallback", req.StatusCallback)
	}
	if req.SendDigits != "" {
		vals.Set("SendDigits", req.SendDigits)
	}

	machDetection := req.MachineDetection
	if machDetection == "" {
		machDetection = "DetectMessageEnd"
	}
	asyncAmd := req.AsyncAmd
	if asyncAmd == "" {
		asyncAmd = "true"
	}
	vals.Set("MachineDetection", machDetection)
	vals.Set("AsyncAmd", asyncAmd)
	if req.AsyncAmdStatusCallback != "" {
		vals.Set("AsyncAmdStatusCallback", req.AsyncAmdStatusCallback)
	}

	var result struct {
		SID string `json:"sid"`
	}
	if err := c.postFormJSON(ctx, "Calls.json", "create call", "decode call response", vals, &result); err != nil {
		return "", err
	}
	if result.SID == "" {
		return "", oops.In(errDomain).Errorf("twilio: missing call sid in response")
	}
	return result.SID, nil
}

// HangupCall completes or cancels an active call.
func (c *HTTPTwilioClient) HangupCall(ctx context.Context, providerCallSID string) error {
	if providerCallSID == "" {
		return oops.In(errDomain).Errorf("twilio: call sid is required")
	}

	vals := url.Values{}
	vals.Set("Status", "completed")

	return c.postFormNoContent(ctx, fmt.Sprintf("Calls/%s.json", providerCallSID), "hangup call", vals)
}

// IsCallActive checks if the remote Twilio call is queued, ringing, or in-progress.
func (c *HTTPTwilioClient) IsCallActive(ctx context.Context, providerCallSID string) (bool, error) {
	if providerCallSID == "" {
		return false, oops.In(errDomain).Errorf("twilio: call sid is required")
	}

	resp, err := c.doAccountRequest(ctx, http.MethodGet, fmt.Sprintf("Calls/%s.json", providerCallSID), nil, "is call active")
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return false, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, oops.In(errDomain).Errorf("twilio: query call status %d: %s", resp.StatusCode, readBodySnippet(resp.Body))
	}

	var result struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return false, oops.In(errDomain).Wrapf(err, "twilio: decode call status")
	}

	switch strings.ToLower(result.Status) {
	case "queued", "ringing", "in-progress":
		return true, nil
	default:
		return false, nil
	}
}

// SendSMS transmits an outbound SMS message via Twilio REST.
func (c *HTTPTwilioClient) SendSMS(ctx context.Context, to, from, body, statusCallback string) (string, error) {
	if to == "" || from == "" || body == "" {
		return "", oops.In(errDomain).Errorf("twilio: to, from, and body are required")
	}

	vals := url.Values{}
	vals.Set("To", to)
	vals.Set("From", from)
	vals.Set("Body", body)
	if cb := strings.TrimSpace(statusCallback); cb != "" {
		vals.Set("StatusCallback", cb)
	}

	var result struct {
		SID string `json:"sid"`
	}
	if err := c.postFormJSON(ctx, "Messages.json", "send sms", "decode sms response", vals, &result); err != nil {
		return "", err
	}
	return result.SID, nil
}

// EnsurePhoneNumber discovers or purchases an incoming phone number and updates webhook URLs.
func (c *HTTPTwilioClient) EnsurePhoneNumber(ctx context.Context, areaCode, webhookBaseURL string) (string, error) {
	var voiceURL, statusURL, smsURL string
	if webhookBaseURL != "" {
		webhookBaseURL = strings.TrimRight(webhookBaseURL, "/")
		if !strings.HasSuffix(webhookBaseURL, "/api/webhooks") {
			webhookBaseURL += "/api/webhooks"
		}
		voiceURL = webhookBaseURL + "/twilio/voice"
		statusURL = webhookBaseURL + "/twilio/status"
		smsURL = webhookBaseURL + "/twilio/sms"
	}

	existing, err := c.listIncomingPhoneNumbers(ctx)
	if err != nil {
		return "", err
	}

	if len(existing) > 0 {
		target := existing[0]
		if target.VoiceURL != voiceURL || target.StatusCallback != statusURL || target.SmsURL != smsURL {
			if err := c.updatePhoneNumberWebhooks(ctx, target.SID, voiceURL, statusURL, smsURL); err != nil {
				return "", err
			}
		}
		return target.PhoneNumber, nil
	}

	return c.searchAndPurchasePhoneNumber(ctx, areaCode, voiceURL, statusURL, smsURL)
}

type incomingNumberRecord struct {
	SID            string `json:"sid"`
	PhoneNumber    string `json:"phone_number"`
	VoiceURL       string `json:"voice_url"`
	StatusCallback string `json:"status_callback"`
	SmsURL         string `json:"sms_url"`
}

func (c *HTTPTwilioClient) listIncomingPhoneNumbers(ctx context.Context) ([]incomingNumberRecord, error) {
	var listRes struct {
		IncomingPhoneNumbers []incomingNumberRecord `json:"incoming_phone_numbers"`
	}
	if err := c.getJSON(ctx, "IncomingPhoneNumbers.json", "list incoming numbers", "decode incoming numbers", &listRes); err != nil {
		return nil, err
	}
	return listRes.IncomingPhoneNumbers, nil
}

func (c *HTTPTwilioClient) updatePhoneNumberWebhooks(ctx context.Context, sid, voiceURL, statusURL, smsURL string) error {
	vals := url.Values{}
	vals.Set("VoiceUrl", voiceURL)
	vals.Set("StatusCallback", statusURL)
	vals.Set("SmsUrl", smsURL)

	return c.postFormNoContent(ctx, fmt.Sprintf("IncomingPhoneNumbers/%s.json", sid), "update incoming number", vals)
}

func (c *HTTPTwilioClient) searchAndPurchasePhoneNumber(ctx context.Context, areaCode, voiceURL, statusURL, smsURL string) (string, error) {
	if areaCode == "" {
		areaCode = "510"
	}

	var searchRes struct {
		AvailablePhoneNumbers []struct {
			PhoneNumber string `json:"phone_number"`
		} `json:"available_phone_numbers"`
	}
	searchPath := "AvailablePhoneNumbers/US/Local.json?AreaCode=" + url.QueryEscape(areaCode)
	if err := c.getJSON(ctx, searchPath, "search available numbers", "decode available numbers", &searchRes); err != nil {
		return "", err
	}
	if len(searchRes.AvailablePhoneNumbers) == 0 {
		return "", oops.In(errDomain).Errorf("twilio: no available phone numbers found in area code %s", areaCode)
	}

	chosen := searchRes.AvailablePhoneNumbers[0].PhoneNumber

	buyVals := url.Values{}
	buyVals.Set("PhoneNumber", chosen)
	buyVals.Set("VoiceUrl", voiceURL)
	buyVals.Set("StatusCallback", statusURL)
	buyVals.Set("SmsUrl", smsURL)

	var buyRes struct {
		PhoneNumber string `json:"phone_number"`
	}
	if err := c.postFormJSON(ctx, "IncomingPhoneNumbers.json", "purchase phone number", "decode purchased phone number", buyVals, &buyRes); err != nil {
		return "", err
	}
	return buyRes.PhoneNumber, nil
}

// DownloadRecording downloads and validates a Twilio recording with SSRF, redirect, and size bounds.
func (c *HTTPTwilioClient) DownloadRecording(ctx context.Context, recordingURL string) ([]byte, string, error) {
	parsed, err := url.Parse(recordingURL)
	if err != nil {
		return nil, "", oops.In(errDomain).Wrapf(err, "invalid recording url")
	}
	if parsed.Scheme != "https" {
		return nil, "", oops.In(errDomain).Errorf("insecure recording url scheme %q: https required", parsed.Scheme)
	}
	hostname := parsed.Hostname()
	if !twilioHostRegex.MatchString(hostname) {
		return nil, "", oops.In(errDomain).Errorf("untrusted recording host %q: must be twilio domain", hostname)
	}

	redirectClient := &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return oops.In(errDomain).Errorf("stopped after 10 redirects")
			}
			if req.URL.Scheme != "https" {
				return oops.In(errDomain).Errorf("redirect to insecure scheme: %s", req.URL.Scheme)
			}
			if !twilioHostRegex.MatchString(req.URL.Hostname()) {
				return oops.In(errDomain).Errorf("redirect to untrusted host: %s", req.URL.Hostname())
			}
			if len(via) > 0 && req.URL.Hostname() != via[0].URL.Hostname() {
				req.Header.Del("Authorization")
			}
			return nil
		},
	}
	if c.httpClient != nil && c.httpClient.Transport != nil {
		redirectClient.Transport = c.httpClient.Transport
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, recordingURL, http.NoBody)
	if err != nil {
		return nil, "", err
	}
	if parsed.Hostname() == "api.twilio.com" {
		httpReq.SetBasicAuth(c.accountSID, c.authToken)
	}

	resp, err := redirectClient.Do(httpReq)
	if err != nil {
		return nil, "", oops.In(errDomain).Wrapf(err, "download recording request failed")
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", oops.In(errDomain).Errorf("download recording returned status %d", resp.StatusCode)
	}

	const maxSize = 8 << 20 // 8 MB
	limited := io.LimitReader(resp.Body, maxSize+1)
	data, err := io.ReadAll(limited)
	if err != nil {
		return nil, "", oops.In(errDomain).Wrapf(err, "read recording body")
	}
	if len(data) > maxSize {
		return nil, "", oops.In(errDomain).Errorf("recording exceeds maximum size limit of 8MB")
	}

	contentType := resp.Header.Get("Content-Type")
	return data, contentType, nil
}
