package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

func cloneWizardSummary(in *WizardSummary) *WizardSummary {
	if in == nil {
		return nil
	}
	cp := *in
	if len(in.ConnectedApps) > 0 {
		cp.ConnectedApps = append([]string(nil), in.ConnectedApps...)
	}
	return &cp
}

func wizardSummaryEqual(a, b *WizardSummary) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if a.DiscordChannelURL != b.DiscordChannelURL ||
		a.DiscordWebURL != b.DiscordWebURL ||
		a.DiscordChannelName != b.DiscordChannelName ||
		len(a.ConnectedApps) != len(b.ConnectedApps) {
		return false
	}
	for i := range a.ConnectedApps {
		if a.ConnectedApps[i] != b.ConnectedApps[i] {
			return false
		}
	}
	return true
}

func isDiscordSnowflake(s string) bool {
	if len(s) < 17 || len(s) > 20 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isValidDiscordChannelURL(rawURL, expectedScheme string) bool {
	trimmed := strings.TrimSpace(rawURL)
	parsed, err := url.Parse(trimmed)
	if err != nil || !strings.EqualFold(parsed.Scheme, expectedScheme) || !strings.EqualFold(parsed.Host, "discord.com") {
		return false
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(parsed.Path, "/"), "/")
	if len(parts) != 3 || parts[0] != "channels" {
		return false
	}
	return isDiscordSnowflake(parts[1]) && isDiscordSnowflake(parts[2])
}

type wizardStatusResponse struct {
	Mode                 string                `json:"mode"`
	ModeInfo             *wizardModeInfo       `json:"mode_info,omitempty"`
	DiscordChannel       *wizardDiscordChannel `json:"discord_channel,omitempty"`
	DiscordBot           *wizardDiscordBot     `json:"discord_bot,omitempty"`
	ConfiguredKeys       map[string]bool       `json:"configured_keys,omitempty"`
	GoogleOAuthConnected bool                  `json:"google_oauth_connected,omitempty"`
}

type wizardModeInfo struct {
	ConfigRepoURL string `json:"config_repo_url,omitempty"`
}

type wizardDiscordChannel struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	GuildID string `json:"guild_id"`
}

type wizardDiscordBot struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}

func deriveConnectedApps(payload wizardStatusResponse) []string {
	keys := payload.ConfiguredKeys
	hasKey := func(names ...string) bool {
		for _, name := range names {
			if keys[name] {
				return true
			}
		}
		return false
	}
	hasAIEngine := false
	for k, ok := range keys {
		if !ok {
			continue
		}
		if strings.HasPrefix(k, "ANTHROPIC_") ||
			strings.HasPrefix(k, "OPENAI_") ||
			strings.HasPrefix(k, "GEMINI_") ||
			strings.HasPrefix(k, "CLAUDE_") ||
			strings.HasPrefix(k, "CODEX_") ||
			strings.HasPrefix(k, "AGY_") ||
			k == "GOOGLE_API_KEY" {
			hasAIEngine = true
			break
		}
	}

	var apps []string
	if hasKey("DISCORD_BOT_TOKEN") ||
		(payload.DiscordBot != nil && (strings.TrimSpace(payload.DiscordBot.ID) != "" || strings.TrimSpace(payload.DiscordBot.Username) != "")) ||
		(payload.DiscordChannel != nil && strings.TrimSpace(payload.DiscordChannel.ID) != "") {
		apps = append(apps, "Discord")
	}
	if hasKey("GITHUB_APP_PRIVATE_KEY", "GITHUB_PAT") {
		apps = append(apps, "GitHub")
	}
	if hasAIEngine {
		apps = append(apps, "AI Engine")
	}
	if hasKey("TAILSCALE_AUTHKEY") {
		apps = append(apps, "Tailscale")
	}
	if hasKey("CLOUDFLARED_TUNNEL_TOKEN") {
		apps = append(apps, "Cloudflare Tunnel")
	}
	if payload.GoogleOAuthConnected || hasKey("GOOGLE_OAUTH_CLIENT_SECRET") {
		apps = append(apps, "Google")
	}
	if hasKey("HA_TOKEN") {
		apps = append(apps, "Home Assistant")
	}
	if hasKey("BLUESKY_APP_PASSWORD", "BSKY_APP_PASSWORD", "BLUESKY_HANDLE") {
		apps = append(apps, "Bluesky")
	}
	if hasKey("X_OAUTH_CLIENT_SECRET", "X_BEARER_TOKEN") {
		apps = append(apps, "X")
	}
	if hasKey("TWILIO_AUTH_TOKEN", "TWILIO_ACCOUNT_SID") {
		apps = append(apps, "Phone")
	}
	return apps
}

func buildWizardSummary(payload wizardStatusResponse) *WizardSummary {
	summary := &WizardSummary{
		ConnectedApps: deriveConnectedApps(payload),
	}
	if payload.DiscordChannel != nil {
		guildID := strings.TrimSpace(payload.DiscordChannel.GuildID)
		channelID := strings.TrimSpace(payload.DiscordChannel.ID)
		if isDiscordSnowflake(guildID) && isDiscordSnowflake(channelID) {
			summary.DiscordChannelURL = fmt.Sprintf("discord://discord.com/channels/%s/%s", guildID, channelID)
			summary.DiscordWebURL = fmt.Sprintf("https://discord.com/channels/%s/%s", guildID, channelID)
		}
		if name := strings.TrimSpace(payload.DiscordChannel.Name); name != "" {
			summary.DiscordChannelName = name
		}
	}
	if summary.DiscordChannelURL == "" && summary.DiscordWebURL == "" && summary.DiscordChannelName == "" && len(summary.ConnectedApps) == 0 {
		return nil
	}
	return summary
}

// normalizeConfigRepoURL converts valid https://, ssh://, or SCP-style git@host:owner/repo
// remotes into a browser-safe https:// URL without trailing .git or slashes.
func normalizeConfigRepoURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || strings.ContainsAny(trimmed, "?#") {
		return ""
	}
	isSSH := false
	candidate := trimmed
	if !strings.Contains(trimmed, "://") {
		left, right, ok := strings.Cut(trimmed, ":")
		if !ok {
			return ""
		}
		user, host, hasAt := strings.Cut(left, "@")
		if !hasAt || user == "" || host == "" || strings.ContainsAny(host, "/\\ \t\r\n") {
			return ""
		}
		pathPart := strings.TrimPrefix(right, "/")
		if pathPart == "" {
			return ""
		}
		isSSH = true
		candidate = "https://" + host + "/" + pathPart
	}

	parsed, err := url.Parse(candidate)
	if err != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return ""
	}
	switch strings.ToLower(parsed.Scheme) {
	case "https":
		if !isSSH && parsed.User != nil {
			return ""
		}
	case "ssh":
		isSSH = true
	default:
		return ""
	}

	hostname := parsed.Hostname()
	if hostname == "" || strings.ContainsAny(hostname, " \t\r\n") {
		return ""
	}
	outHost := parsed.Host
	if isSSH {
		outHost = hostname
	}

	cleanPath := strings.TrimRight(parsed.Path, "/")
	cleanPath = strings.TrimSuffix(cleanPath, ".git")
	cleanPath = strings.TrimRight(cleanPath, "/")
	if strings.Trim(cleanPath, "/") == "" {
		return ""
	}
	if !strings.HasPrefix(cleanPath, "/") {
		cleanPath = "/" + cleanPath
	}

	return (&url.URL{
		Scheme: "https",
		Host:   outHost,
		Path:   cleanPath,
	}).String()
}

func (s *DesktopService) probeWizardSummary(ctx context.Context) (bool, *WizardSummary, string) {
	probeCtx, cancel := context.WithTimeout(ctx, wizardStatusTimeout)
	defer cancel()

	rawURL, err := s.driver.ReadWizardURL(probeCtx)
	if err != nil {
		return false, nil, ""
	}
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return false, nil, ""
	}
	statusURL := (&url.URL{
		Scheme: parsed.Scheme,
		Host:   parsed.Host,
		Path:   "/api/status",
	}).String()

	req, err := http.NewRequestWithContext(probeCtx, http.MethodGet, statusURL, nil)
	if err != nil {
		return false, nil, ""
	}
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return false, nil, ""
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK {
		return false, nil, ""
	}
	var payload wizardStatusResponse
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return false, nil, ""
	}
	setupComplete := strings.EqualFold(strings.TrimSpace(payload.Mode), "day2")
	var repoURL string
	if payload.ModeInfo != nil {
		repoURL = normalizeConfigRepoURL(payload.ModeInfo.ConfigRepoURL)
	}
	return setupComplete, buildWizardSummary(payload), repoURL
}
