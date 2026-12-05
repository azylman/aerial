package ericlient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/synapse/internal/metrics"
	"github.com/azylman/aerial/services/synapse/internal/model"
)

const errDomain = "synapse.ericlient"

// Client handles outbound HTTP dispatch to the Eri agent runtime and Discord ingress APIs.
type Client struct {
	brainURL                 string
	httpClient               *http.Client
	discordMsgClient         *http.Client
	discordInteractionClient *http.Client
	retryDelay               time.Duration
	maxAttempts              int
}

// Option configures a Client at construction.
type Option func(*Client)

// WithRetry sets the backoff delay and attempt bound for retried eri posts.
func WithRetry(delay time.Duration, maxAttempts int) Option {
	return func(c *Client) {
		c.retryDelay = delay
		c.maxAttempts = maxAttempts
	}
}

// NewClient constructs a Client configured for Eri dispatch.
func NewClient(brainURL string, client *http.Client, opts ...Option) *Client {
	discordMsgClient := client
	discordInteractionClient := client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
		discordMsgClient = &http.Client{Timeout: 20 * time.Second}
		discordInteractionClient = &http.Client{Timeout: 2500 * time.Millisecond}
	}
	c := &Client{
		brainURL:                 strings.TrimRight(brainURL, "/"),
		httpClient:               tracing.Client(client),
		discordMsgClient:         tracing.Client(discordMsgClient),
		discordInteractionClient: tracing.Client(discordInteractionClient),
		retryDelay:               1500 * time.Millisecond,
		maxAttempts:              6,
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// ValidateBrainChannel checks that the channel identifier is a valid Discord channel.
func ValidateBrainChannel(channelID string) error {
	if !model.IsValidDiscordChannel(channelID) {
		return oops.In(errDomain).With("channel_id", channelID).Errorf("invalid discord snowflake channel id: %q", channelID)
	}
	return nil
}

// AdvanceBackoffDelay calculates the next backoff delay when exponential backoff is active.
func AdvanceBackoffDelay(delay time.Duration, expBackoff bool) time.Duration {
	if expBackoff {
		delay = min(time.Duration(float64(delay)*1.5), 5*time.Second)
	}
	return delay
}

// PostBrainWithRetry executes an HTTP POST to an Eri endpoint with retry backoff.
func (c *Client) PostBrainWithRetry(ctx context.Context, endpointPath, reqLabel, statusLabel, channelID string, maxAttempts int, defaultDelay time.Duration, expBackoff bool, payload any) error {
	if strings.TrimSpace(c.brainURL) == "" {
		return oops.In(errDomain).New("brain URL is not configured")
	}
	if err := ValidateBrainChannel(channelID); err != nil {
		return err
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "marshal %s request", reqLabel)
	}
	delay := c.retryDelay
	if delay <= 0 {
		delay = defaultDelay
	}
	if maxAttempts <= 0 {
		maxAttempts = 6
	}
	endpoint := c.brainURL + endpointPath
	var lastErr error

	for attempt := range maxAttempts {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if attempt > 0 {
			metrics.RecordJobRetry(metrics.QueueDefault, "brain_http_dispatch", "brain_http_retry")
		}
		httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
		if err != nil {
			return oops.In(errDomain).Wrapf(err, "create %s request", reqLabel)
		}
		httpReq.Header.Set("Content-Type", "application/json")

		resp, err := c.httpClient.Do(httpReq)
		if err != nil {
			lastErr = oops.In(errDomain).Wrapf(err, "%s request failed (attempt %d/%d)", reqLabel, attempt+1, maxAttempts)
		} else {
			respBody, readErr := io.ReadAll(resp.Body)
			if readErr != nil {
				respBody = []byte(fmt.Sprintf("error reading body: %v", readErr))
			}
			resp.Body.Close()

			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return nil
			}
			if resp.StatusCode < 500 {
				return oops.In(errDomain).Errorf("%s returned status %d: %s", statusLabel, resp.StatusCode, string(respBody))
			}
			lastErr = oops.In(errDomain).Errorf("%s returned status %d (attempt %d/%d): %s", statusLabel, resp.StatusCode, attempt+1, maxAttempts, string(respBody))
		}
		if attempt+1 < maxAttempts {
			select {
			case <-time.After(delay):
				delay = AdvanceBackoffDelay(delay, expBackoff)
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
	return lastErr
}

// DispatchDirectMessage sends a direct proactive message through Eri.
func (c *Client) DispatchDirectMessage(ctx context.Context, req model.DirectMessageRequest) error {
	return c.PostBrainWithRetry(ctx, "/discord/message", "direct message", "brain internal message", req.ChannelID, 3, 500*time.Millisecond, false, req)
}

// PostDiscordInternalJSONToURL executes an HTTP POST to an arbitrary Eri base URL.
func (c *Client) PostDiscordInternalJSONToURL(ctx context.Context, eriBaseURL string, client *http.Client, timeout time.Duration, path, reqLabel, statusLabel string, payload any) error {
	baseURL := strings.TrimRight(strings.TrimSpace(eriBaseURL), "/")
	if baseURL == "" {
		baseURL = c.brainURL
	}
	if baseURL == "" {
		return oops.In(errDomain).New("brain URL is not configured")
	}
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "marshal %s request", reqLabel)
	}
	endpoint := baseURL + path
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "create %s request", reqLabel)
	}
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(httpReq)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "%s request failed", reqLabel)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "read %s response", reqLabel)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return oops.In(errDomain).Errorf("%s returned status %d: %s", statusLabel, resp.StatusCode, string(respBody))
	}
	return nil
}

// DispatchDiscordMessageToURL sends an inbound Discord message payload to a specific Eri base URL.
func (c *Client) DispatchDiscordMessageToURL(ctx context.Context, eriURL string, req model.DiscordMessageIngressRequest) error {
	return c.PostDiscordInternalJSONToURL(ctx, eriURL, c.discordMsgClient, 20*time.Second, "/internal/discord/message", "discord message ingress", "discord ingress", req)
}

// DispatchDiscordInteractionToURL sends an inbound Discord interaction event payload to a specific Eri base URL.
func (c *Client) DispatchDiscordInteractionToURL(ctx context.Context, eriURL string, interaction *discordgo.Interaction) error {
	return c.PostDiscordInternalJSONToURL(ctx, eriURL, c.discordInteractionClient, 2500*time.Millisecond, "/internal/discord/interaction", "discord interaction", "discord interaction", interaction)
}
