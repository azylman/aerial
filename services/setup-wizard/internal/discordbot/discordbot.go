// Package discordbot verifies Discord bot tokens, builds least-privilege
// OAuth2 invite URLs, and renders zero-PII assistant identity rule overrides.
package discordbot

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/sanitizer"
)

const (
	errDomain            = "setup-wizard.discordbot"
	defaultAssistantName = "Aerial"
	invitePermissions    = "377957239872"
	maxResponseBytes     = 1 << 20
	maxAssistantNameLen  = 64
)

// BotIdentity describes the verified Discord bot user and its invite URL.
type BotIdentity struct {
	ID                   string `json:"id"`
	Username             string `json:"username"`
	GlobalName           string `json:"global_name"`
	SuggestedName        string `json:"suggested_name"`
	AvatarURL            string `json:"avatar_url,omitempty"`
	InviteURL            string `json:"invite_url"`
	MessageContentIntent *bool  `json:"message_content_intent,omitempty"`
}

// Client verifies Discord bot tokens against the Discord REST API.
type Client struct {
	baseURL    string
	httpClient *http.Client
}

// NewClient constructs a Discord API client with explicit dependencies.
func NewClient(baseURL string, httpClient *http.Client) *Client {
	client := httpClient
	if client == nil {
		client = &http.Client{
			Transport: &http.Transport{},
			Timeout:   15 * time.Second,
		}
	}
	return &Client{
		baseURL:    strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		httpClient: client,
	}
}

// VerifyBotToken validates token against GET {baseURL}/users/@me without
// logging or echoing the token in errors or responses.
func (c *Client) VerifyBotToken(ctx context.Context, token string) (BotIdentity, error) {
	trimmed := strings.TrimSpace(token)
	if trimmed == "" {
		return BotIdentity{}, oops.In(errDomain).New("bot token is required")
	}
	sanitizer.RegisterSensitiveTokens(trimmed)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/users/@me", http.NoBody)
	if err != nil {
		return BotIdentity{}, oops.In(errDomain).Wrapf(err, "build discord verify request")
	}
	req.Header.Set("Authorization", "Bot "+trimmed)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return BotIdentity{}, oops.In(errDomain).Wrapf(err, "verify discord bot token")
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return BotIdentity{}, oops.In(errDomain).Wrapf(err, "read discord verify response")
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return BotIdentity{}, oops.In(errDomain).With("status_code", resp.StatusCode).New("invalid discord bot token")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return BotIdentity{}, oops.In(errDomain).With("status_code", resp.StatusCode).Errorf("discord verify failed with status %d", resp.StatusCode)
	}

	var user struct {
		ID         string `json:"id"`
		Username   string `json:"username"`
		GlobalName string `json:"global_name"`
		Avatar     string `json:"avatar"`
	}
	if err := json.Unmarshal(body, &user); err != nil {
		return BotIdentity{}, oops.In(errDomain).Wrapf(err, "decode discord user response")
	}
	if strings.TrimSpace(user.ID) == "" {
		return BotIdentity{}, oops.In(errDomain).New("discord verify response missing bot id")
	}

	suggested := strings.TrimSpace(user.GlobalName)
	if suggested == "" {
		suggested = strings.TrimSpace(user.Username)
	}
	if suggested == "" {
		suggested = defaultAssistantName
	}

	return BotIdentity{
		ID:                   strings.TrimSpace(user.ID),
		Username:             strings.TrimSpace(user.Username),
		GlobalName:           strings.TrimSpace(user.GlobalName),
		SuggestedName:        suggested,
		AvatarURL:            BuildAvatarURL(user.ID, user.Avatar),
		InviteURL:            BuildInviteURL(strings.TrimSpace(user.ID)),
		MessageContentIntent: c.checkMessageContentIntent(ctx, trimmed),
	}, nil
}

const messageContentIntentFlags int64 = (1 << 18) | (1 << 19)

func (c *Client) checkMessageContentIntent(ctx context.Context, token string) *bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/applications/@me", http.NoBody)
	if err != nil {
		return nil
	}
	req.Header.Set("Authorization", "Bot "+token)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil
	}

	var app struct {
		Flags *int64 `json:"flags"`
	}
	if err := json.Unmarshal(body, &app); err != nil || app.Flags == nil {
		return nil
	}
	enabled := (*app.Flags & messageContentIntentFlags) != 0
	return &enabled
}

// BuildAvatarURL returns the Discord CDN avatar URL for botID and avatarHash,
// or an empty string if either is empty. Animated hashes ("a_*") use GIF.
func BuildAvatarURL(botID, avatarHash string) string {
	id := strings.TrimSpace(botID)
	hash := strings.TrimSpace(avatarHash)
	if id == "" || hash == "" {
		return ""
	}
	ext := "png"
	if strings.HasPrefix(hash, "a_") {
		ext = "gif"
	}
	return "https://cdn.discordapp.com/avatars/" + url.PathEscape(id) + "/" + url.PathEscape(hash) + "." + ext + "?size=128"
}

// BuildInviteURL builds the Discord OAuth2 bot invite URL with least-privilege permissions:
// View Channels, Send Messages, Threads, Embed Links, Attach Files, Read Message History, Add Reactions.
func BuildInviteURL(botID string) string {
	return "https://discord.com/oauth2/authorize?client_id=" + url.QueryEscape(strings.TrimSpace(botID)) +
		"&permissions=" + invitePermissions + "&scope=bot%20applications.commands"
}

// RenderIdentityRule sanitizes assistantName and renders a zero-PII
// rules/common/01-identity.md overriding aerial/rules/common/01-identity.md.
func RenderIdentityRule(assistantName string) (string, error) {
	for _, r := range assistantName {
		if unicode.IsControl(r) {
			return "", oops.In(errDomain).New("assistant name must not contain control characters or newlines")
		}
	}
	trimmed := strings.TrimSpace(assistantName)
	if len([]rune(trimmed)) > maxAssistantNameLen {
		return "", oops.In(errDomain).New("assistant name must be 64 characters or fewer")
	}
	if trimmed == "" {
		trimmed = defaultAssistantName
	}

	return fmt.Sprintf(`# %s AI Personal Assistant - Identity & Role

## Identity & Role
I am **%s**, an autonomous AI personal assistant. I manage automations, monitor services, assist with household routines, and communicate directly with the user via Voice and Discord.

## Capabilities & Household Domain
- **Smart Home & Devices**: Control and monitor smart home devices and automations via Home Assistant.
- **Routines & Reminders**: Manage persistent timers, follow-up reminders, and recurring schedules via the persistent scheduler.
- **Planning & Household**: Coordinate calendar events, culinary recipes, food preparation, and household tasks.
`, trimmed, trimmed), nil
}
