// Package discordbot verifies Discord bot tokens, builds least-privilege
// OAuth2 invite URLs, and renders zero-PII assistant identity rule overrides.
package discordbot

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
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
	minSnowflakeLen      = 17
	maxSnowflakeLen      = 20
	maxListGuilds        = 20
	channelTypeText      = 0
	channelTypeNews      = 5
)

var (
	// ErrInvalidChannelID indicates a Discord channel ID is not a 17-20 digit snowflake.
	ErrInvalidChannelID = errors.New("discord channel ID must be 17-20 digits")
	// ErrChannelForbidden indicates the Discord bot lacks access to the channel.
	ErrChannelForbidden = errors.New("discord bot lacks access to channel")
	// ErrChannelNotFound indicates the Discord channel was not found.
	ErrChannelNotFound = errors.New("discord channel not found")
)

// ChannelInfo describes a resolved Discord channel and its optional guild name.
type ChannelInfo struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	GuildID   string `json:"guild_id,omitempty"`
	GuildName string `json:"guild_name,omitempty"`
}

// BotIdentity describes the verified Discord bot user and its invite URL.
type BotIdentity struct {
	ID                   string `json:"id"`
	Username             string `json:"username"`
	GlobalName           string `json:"global_name"`
	SuggestedName        string `json:"suggested_name"`
	AvatarURL            string `json:"avatar_url,omitempty"`
	InviteURL            string `json:"invite_url"`
	MessageContentIntent *bool  `json:"message_content_intent,omitempty"`
	OwnerID              string `json:"-"`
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

	messageContentIntent, ownerID := c.fetchApplicationMeta(ctx, trimmed)
	return BotIdentity{
		ID:                   strings.TrimSpace(user.ID),
		Username:             strings.TrimSpace(user.Username),
		GlobalName:           strings.TrimSpace(user.GlobalName),
		SuggestedName:        suggested,
		AvatarURL:            BuildAvatarURL(user.ID, user.Avatar),
		InviteURL:            BuildInviteURL(strings.TrimSpace(user.ID)),
		MessageContentIntent: messageContentIntent,
		OwnerID:              ownerID,
	}, nil
}

const messageContentIntentFlags int64 = (1 << 18) | (1 << 19)

func (c *Client) getOptionalJSON(ctx context.Context, token, path string, dst any) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, http.NoBody)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bot "+token)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return false
	}
	return json.Unmarshal(body, dst) == nil
}

func (c *Client) fetchApplicationMeta(ctx context.Context, token string) (messageContentIntent *bool, ownerID string) {
	var app struct {
		Flags *int64 `json:"flags"`
		Owner *struct {
			ID string `json:"id"`
		} `json:"owner"`
		Team *struct {
			OwnerUserID string `json:"owner_user_id"`
		} `json:"team"`
	}
	if !c.getOptionalJSON(ctx, token, "/applications/@me", &app) {
		return nil, ""
	}
	if app.Flags != nil {
		enabled := (*app.Flags & messageContentIntentFlags) != 0
		messageContentIntent = &enabled
	}
	if app.Team != nil {
		if teamOwner := strings.TrimSpace(app.Team.OwnerUserID); IsSnowflake(teamOwner) {
			ownerID = teamOwner
		}
	}
	if ownerID == "" && app.Owner != nil {
		if appOwner := strings.TrimSpace(app.Owner.ID); IsSnowflake(appOwner) {
			ownerID = appOwner
		}
	}
	return messageContentIntent, ownerID
}

// IsSnowflake reports whether s is a 17-20 ASCII digit Discord snowflake ID.
func IsSnowflake(s string) bool {
	if len(s) < minSnowflakeLen || len(s) > maxSnowflakeLen {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// ResolveChannel resolves a Discord channel ID to its name and optional guild
// name using token without logging or echoing the token in errors or responses.
func (c *Client) ResolveChannel(ctx context.Context, token, channelID string) (ChannelInfo, error) {
	trimmedID := strings.TrimSpace(channelID)
	if !IsSnowflake(trimmedID) {
		return ChannelInfo{}, oops.In(errDomain).Wrapf(ErrInvalidChannelID, "validate discord channel id")
	}
	trimmedToken := strings.TrimSpace(token)
	if trimmedToken == "" {
		return ChannelInfo{}, oops.In(errDomain).New("bot token is required")
	}
	sanitizer.RegisterSensitiveTokens(trimmedToken)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/channels/"+url.PathEscape(trimmedID), http.NoBody)
	if err != nil {
		return ChannelInfo{}, oops.In(errDomain).Wrapf(err, "build discord channel request")
	}
	req.Header.Set("Authorization", "Bot "+trimmedToken)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return ChannelInfo{}, oops.In(errDomain).Wrapf(err, "resolve discord channel")
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return ChannelInfo{}, oops.In(errDomain).Wrapf(err, "read discord channel response")
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return ChannelInfo{}, oops.In(errDomain).With("status_code", resp.StatusCode).Wrapf(ErrChannelForbidden, "discord channel lookup")
	case resp.StatusCode == http.StatusNotFound:
		return ChannelInfo{}, oops.In(errDomain).With("status_code", resp.StatusCode).Wrapf(ErrChannelNotFound, "discord channel lookup")
	case resp.StatusCode < 200 || resp.StatusCode >= 300:
		return ChannelInfo{}, oops.In(errDomain).With("status_code", resp.StatusCode).Errorf("discord channel lookup failed with status %d", resp.StatusCode)
	}

	var ch struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		GuildID string `json:"guild_id"`
	}
	if err := json.Unmarshal(body, &ch); err != nil {
		return ChannelInfo{}, oops.In(errDomain).Wrapf(err, "decode discord channel response")
	}
	id := strings.TrimSpace(ch.ID)
	name := strings.TrimSpace(ch.Name)
	if id == "" || name == "" {
		return ChannelInfo{}, oops.In(errDomain).New("discord channel response missing id or name")
	}
	guildID := strings.TrimSpace(ch.GuildID)
	var guildName string
	if guildID != "" {
		guildName = c.lookupGuildName(ctx, trimmedToken, guildID)
	}

	return ChannelInfo{
		ID:        id,
		Name:      name,
		GuildID:   guildID,
		GuildName: guildName,
	}, nil
}

func (c *Client) lookupGuildName(ctx context.Context, token, guildID string) string {
	var guild struct {
		Name string `json:"name"`
	}
	if !c.getOptionalJSON(ctx, token, "/guilds/"+url.PathEscape(guildID), &guild) {
		return ""
	}
	return strings.TrimSpace(guild.Name)
}

// ListChannels lists accessible text and announcement channels across up to 20
// guilds the bot belongs to, sorted deterministically by guild name, channel
// name (case-insensitive), and channel ID.
func (c *Client) ListChannels(ctx context.Context, token string) ([]ChannelInfo, error) {
	trimmedToken := strings.TrimSpace(token)
	if trimmedToken == "" {
		return nil, oops.In(errDomain).New("bot token is required")
	}
	sanitizer.RegisterSensitiveTokens(trimmedToken)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/users/@me/guilds", http.NoBody)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "build discord guild list request")
	}
	req.Header.Set("Authorization", "Bot "+trimmedToken)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "list discord guilds")
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "read discord guild list response")
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, oops.In(errDomain).With("status_code", resp.StatusCode).Wrapf(ErrChannelForbidden, "discord guild list")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, oops.In(errDomain).With("status_code", resp.StatusCode).Errorf("discord guild list failed with status %d", resp.StatusCode)
	}

	var guilds []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(body, &guilds); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "decode discord guild list response")
	}
	if len(guilds) > maxListGuilds {
		guilds = guilds[:maxListGuilds]
	}

	channels := make([]ChannelInfo, 0)
	for _, g := range guilds {
		guildID := strings.TrimSpace(g.ID)
		if guildID == "" {
			continue
		}
		channels = append(channels, c.listGuildChannels(ctx, trimmedToken, guildID, strings.TrimSpace(g.Name))...)
	}

	slices.SortFunc(channels, func(a, b ChannelInfo) int {
		if c := cmp.Compare(strings.ToLower(a.GuildName), strings.ToLower(b.GuildName)); c != 0 {
			return c
		}
		if c := cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return channels, nil
}

func (c *Client) listGuildChannels(ctx context.Context, token, guildID, guildName string) []ChannelInfo {
	var rawChannels []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Type int    `json:"type"`
	}
	if !c.getOptionalJSON(ctx, token, "/guilds/"+url.PathEscape(guildID)+"/channels", &rawChannels) {
		return nil
	}
	out := make([]ChannelInfo, 0, len(rawChannels))
	for _, ch := range rawChannels {
		if ch.Type != channelTypeText && ch.Type != channelTypeNews {
			continue
		}
		id := strings.TrimSpace(ch.ID)
		name := strings.TrimSpace(ch.Name)
		if id == "" || name == "" {
			continue
		}
		out = append(out, ChannelInfo{
			ID:        id,
			Name:      name,
			GuildID:   guildID,
			GuildName: guildName,
		})
	}
	return out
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
