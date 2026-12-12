// Package oauthpage renders self-contained, dual-theme, CSP-hardened OAuth
// browser screens (start, success, and error) built on Aerial's shared web/theme
// tokens.
package oauthpage

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"html/template"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/azylman/aerial/web/theme"
)

// StartData configures the OAuth authorization start screen.
type StartData struct {
	Provider    string
	Account     string
	ActionPath  string
	Scopes      []string
	Heading     string
	Message     string
	ButtonLabel string
}

// SuccessData configures the OAuth authorization success screen.
type SuccessData struct {
	Provider    string
	Account     string
	Heading     string
	Message     string
	PopupMode   bool
	ReturnURL   string
	ReturnLabel string
}

// ErrorData configures the OAuth authorization error screen.
type ErrorData struct {
	Provider    string
	Account     string
	Heading     string
	Message     string
	TryAgainURL string
}

type scopeRow struct {
	Label   string
	IconKey string
}

type pageModel struct {
	Variant       string // "start", "success", "error"
	Nonce         string
	PageTitle     string
	Heading       string
	Message       string
	ProviderKey   string
	ProviderLabel string
	ProviderSVG   template.HTML
	Account       string
	ActionPath    string
	ButtonLabel   string
	ScopeRows     []scopeRow
	RawScopes     []string
	PopupMode     bool
	ReturnURL     template.URL
	ReturnLabel   string
	TryAgainURL   string
	ScrubQuery    bool
	TokensCSS     template.CSS
	ThemeJS       template.JS
	MarkDarkSVG   template.HTML
	MarkLightSVG  template.HTML
}

const (
	iconShield   = "shield"
	iconRefresh  = "refresh"
	iconMessage  = "message"
	iconMail     = "mail"
	iconUser     = "user"
	iconCalendar = "calendar"
	iconFolder   = "folder"
	iconCheck    = "check"

	labelViewProfile = "View your profile"
	labelViewEmail   = "View your email address"
)

var (
	pageTmpl         = template.Must(template.New("oauthpage").Parse(pageHTML))
	discordChannelRE = regexp.MustCompile(`^discord://discord\.com/channels/\d{17,20}/\d{17,20}$`)
	scopeLabels      = map[string]scopeRow{
		"offline.access":           {Label: "Stay signed in automatically", IconKey: iconRefresh},
		"offline_access":           {Label: "Stay signed in automatically", IconKey: iconRefresh},
		"tweet.read":               {Label: "Read posts on X", IconKey: iconMessage},
		"tweet.write":              {Label: "Post on X", IconKey: iconMessage},
		"dm.read":                  {Label: "Read direct messages", IconKey: iconMail},
		"dm.write":                 {Label: "Send direct messages", IconKey: iconMail},
		"users.read":               {Label: labelViewProfile, IconKey: iconUser},
		"user:read":                {Label: labelViewProfile, IconKey: iconUser},
		"read:user":                {Label: labelViewProfile, IconKey: iconUser},
		"profile":                  {Label: labelViewProfile, IconKey: iconUser},
		"userinfo.profile":         {Label: labelViewProfile, IconKey: iconUser},
		"openid":                   {Label: "Verify your identity", IconKey: iconShield},
		"email":                    {Label: labelViewEmail, IconKey: iconMail},
		"user:email":               {Label: labelViewEmail, IconKey: iconMail},
		"userinfo.email":           {Label: labelViewEmail, IconKey: iconMail},
		"gmail.readonly":           {Label: "Read your Gmail messages", IconKey: iconMail},
		"gmail.send":               {Label: "Send email via Gmail", IconKey: iconMail},
		"gmail.modify":             {Label: "Read and modify Gmail messages", IconKey: iconMail},
		"gmail.compose":            {Label: "Compose and send Gmail messages", IconKey: iconMail},
		"https://mail.google.com":  {Label: "Full access to your Gmail (read, send, delete)", IconKey: iconMail},
		"calendar.readonly":        {Label: "View your Google Calendar", IconKey: iconCalendar},
		"calendar.events.readonly": {Label: "View your Google Calendar", IconKey: iconCalendar},
		"calendar":                 {Label: "View and edit your Google Calendar", IconKey: iconCalendar},
		"calendar.events":          {Label: "View and edit your Google Calendar", IconKey: iconCalendar},
		"drive.readonly":           {Label: "View your Google Drive files", IconKey: iconFolder},
		"drive.metadata.readonly":  {Label: "View Google Drive file metadata", IconKey: iconFolder},
		"drive":                    {Label: "View and manage Google Drive files", IconKey: iconFolder},
		"drive.file":               {Label: "Access Google Drive files this app creates or opens", IconKey: iconFolder},
		"tasks.readonly":           {Label: "View your Google Tasks", IconKey: iconCheck},
		"tasks":                    {Label: "View and manage Google Tasks", IconKey: iconCheck},
	}
)

// WriteStart renders the OAuth start screen with enforcing CSP and no-store headers.
func WriteStart(w http.ResponseWriter, status int, data StartData) {
	if status <= 0 {
		status = http.StatusOK
	}
	label := FormatProviderLabel(data.Provider)
	heading := strings.TrimSpace(data.Heading)
	if heading == "" {
		heading = "Connect " + label
	}
	msg := strings.TrimSpace(data.Message)
	if msg == "" {
		msg = "Authorize Aerial to connect your " + label + " account."
	}
	btn := strings.TrimSpace(data.ButtonLabel)
	if btn == "" {
		btn = "Continue with " + label
	}
	rawScopes := cleanScopes(data.Scopes)
	model := pageModel{
		Variant:       "start",
		PageTitle:     heading + " — Aerial",
		Heading:       heading,
		Message:       msg,
		ProviderKey:   strings.ToLower(strings.TrimSpace(data.Provider)),
		ProviderLabel: label,
		ProviderSVG:   providerMarkSVG(data.Provider, label),
		Account:       normalizeAccount(data.Account),
		ActionPath:    safeRelativeURL(data.ActionPath),
		ButtonLabel:   btn,
		ScopeRows:     buildScopeRows(data.Provider, rawScopes),
		RawScopes:     rawScopes,
		ScrubQuery:    false,
	}
	writePage(w, status, model, "form-action 'self' https:", "same-origin")
}

// WriteSuccess renders the OAuth completion screen with enforcing CSP and query scrubbing.
func WriteSuccess(w http.ResponseWriter, status int, data SuccessData) {
	if status <= 0 {
		status = http.StatusOK
	}
	label := FormatProviderLabel(data.Provider)
	heading := strings.TrimSpace(data.Heading)
	if heading == "" {
		heading = label + " Connected"
	}
	msg := strings.TrimSpace(data.Message)
	if msg == "" {
		msg = "Authorization complete. You're all set."
	}
	retURL := safeReturnURL(data.ReturnURL)
	retLabel := strings.TrimSpace(data.ReturnLabel)
	if retURL != "" && retLabel == "" {
		if strings.HasPrefix(string(retURL), "discord://") {
			retLabel = "Return to Discord"
		} else {
			retLabel = "Return to Aerial"
		}
	}
	model := pageModel{
		Variant:       "success",
		PageTitle:     heading + " — Aerial",
		Heading:       heading,
		Message:       msg,
		ProviderKey:   strings.ToLower(strings.TrimSpace(data.Provider)),
		ProviderLabel: label,
		ProviderSVG:   providerMarkSVG(data.Provider, label),
		Account:       normalizeAccount(data.Account),
		PopupMode:     data.PopupMode,
		ReturnURL:     retURL,
		ReturnLabel:   retLabel,
		ScrubQuery:    true,
	}
	writePage(w, status, model, "form-action 'none'", "no-referrer")
}

// WriteError renders the OAuth error screen with enforcing CSP and query scrubbing.
func WriteError(w http.ResponseWriter, status int, data ErrorData) {
	if status <= 0 {
		status = http.StatusBadRequest
	}
	label := FormatProviderLabel(data.Provider)
	heading := strings.TrimSpace(data.Heading)
	if heading == "" {
		heading = "Authorization Failed"
	}
	msg := strings.TrimSpace(data.Message)
	if msg == "" {
		msg = "Something went wrong while completing authorization. Please try again."
	}
	model := pageModel{
		Variant:       "error",
		PageTitle:     heading + " — Aerial",
		Heading:       heading,
		Message:       msg,
		ProviderKey:   strings.ToLower(strings.TrimSpace(data.Provider)),
		ProviderLabel: label,
		ProviderSVG:   providerMarkSVG(data.Provider, label),
		Account:       normalizeAccount(data.Account),
		TryAgainURL:   safeRelativeURL(data.TryAgainURL),
		ScrubQuery:    true,
	}
	writePage(w, status, model, "form-action 'none'", "no-referrer")
}

// FormatProviderLabel returns a human-friendly title for an OAuth provider key.
func FormatProviderLabel(provider string) string {
	raw := strings.TrimSpace(provider)
	if raw == "" {
		return "Account"
	}
	switch strings.ToLower(raw) {
	case "google":
		return "Google"
	case "github":
		return "GitHub"
	case "openai":
		return "OpenAI"
	case "anthropic":
		return "Anthropic"
	case "discord":
		return "Discord"
	case "spotify":
		return "Spotify"
	case "microsoft":
		return "Microsoft"
	case "slack":
		return "Slack"
	case "linear":
		return "Linear"
	case "notion":
		return "Notion"
	case "stripe":
		return "Stripe"
	case "x", "twitter":
		return "X"
	case "bsky", "bluesky":
		return "Bluesky"
	}

	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == '-' || r == '_' || unicode.IsSpace(r)
	})
	if len(parts) == 0 {
		return "Account"
	}
	for i, part := range parts {
		runes := []rune(strings.ToLower(part))
		if len(runes) > 0 {
			runes[0] = unicode.ToUpper(runes[0])
		}
		parts[i] = string(runes)
	}
	return strings.Join(parts, " ")
}

// TranslateScope maps a raw OAuth scope slug to a plain-English label and icon key.
func TranslateScope(_ string, scope string) (label, iconKey string) {
	trimmed := strings.TrimSpace(scope)
	if trimmed == "" {
		return "Basic account access", iconShield
	}
	lower := strings.ToLower(trimmed)
	normalized := strings.TrimPrefix(lower, "https://www.googleapis.com/auth/")
	normalized = strings.TrimSuffix(normalized, "/")

	if row, ok := scopeLabels[normalized]; ok {
		return row.Label, row.IconKey
	}

	cleaned := strings.TrimPrefix(trimmed, "https://")
	cleaned = strings.TrimPrefix(cleaned, "http://")
	parts := strings.FieldsFunc(cleaned, func(r rune) bool {
		return r == '.' || r == '_' || r == ':' || r == '-' || r == '/' || unicode.IsSpace(r)
	})
	if len(parts) == 0 {
		return "Basic account access", iconShield
	}
	for i, part := range parts {
		runes := []rune(strings.ToLower(part))
		if len(runes) > 0 {
			runes[0] = unicode.ToUpper(runes[0])
		}
		parts[i] = string(runes)
	}
	return strings.Join(parts, " "), iconShield
}

func buildScopeRows(provider string, scopes []string) []scopeRow {
	if len(scopes) == 0 {
		return nil
	}
	has := make(map[string]bool, len(scopes))
	for _, s := range scopes {
		has[strings.ToLower(strings.TrimSpace(s))] = true
	}
	combineTweets := has["tweet.read"] && has["tweet.write"]
	combineDMs := has["dm.read"] && has["dm.write"]

	seen := make(map[string]bool, len(scopes))
	rows := make([]scopeRow, 0, len(scopes))
	for _, s := range scopes {
		low := strings.ToLower(strings.TrimSpace(s))
		var row scopeRow
		switch {
		case combineTweets && (low == "tweet.read" || low == "tweet.write"):
			row = scopeRow{Label: "Read & post on X", IconKey: iconMessage}
		case combineDMs && (low == "dm.read" || low == "dm.write"):
			row = scopeRow{Label: "Read & send direct messages", IconKey: iconMail}
		default:
			label, icon := TranslateScope(provider, s)
			row = scopeRow{Label: label, IconKey: icon}
		}
		if seen[row.Label] {
			continue
		}
		seen[row.Label] = true
		rows = append(rows, row)
	}
	return rows
}

func providerMarkSVG(provider, label string) template.HTML {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "x", "twitter":
		return `<svg width="20" height="20" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M18.244 2.25h3.308l-7.227 8.26 8.502 11.24H16.17l-5.214-6.817L4.99 21.75H1.68l7.73-8.835L1.254 2.25H8.08l4.713 6.231zm-1.161 17.52h1.833L7.084 4.126H5.117z"/></svg>`
	case "google":
		return `<svg width="20" height="20" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M21.35 11.1h-9.18v2.98h5.27c-.23 1.38-1.56 4.05-5.27 4.05-3.17 0-5.76-2.63-5.76-5.88s2.59-5.88 5.76-5.88c1.81 0 3.02.77 3.71 1.43l2.53-2.44C16.79 3.85 14.69 3 12.17 3 7.21 3 3.2 7.03 3.2 12.25s4.01 9.25 8.97 9.25c5.18 0 8.62-3.64 8.62-8.77 0-.59-.07-1.04-.14-1.63z"/></svg>`
	case "github":
		return `<svg width="20" height="20" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M12 2C6.477 2 2 6.484 2 12.017c0 4.425 2.865 8.18 6.839 9.504.5.092.682-.217.682-.483 0-.237-.008-.868-.013-1.703-2.782.605-3.369-1.343-3.369-1.343-.454-1.158-1.11-1.466-1.11-1.466-.908-.62.069-.608.069-.608 1.003.07 1.53 1.032 1.53 1.032.892 1.53 2.341 1.088 2.91.832.092-.647.35-1.088.636-1.338-2.22-.253-4.555-1.113-4.555-4.951 0-1.093.39-1.988 1.029-2.688-.103-.253-.446-1.272.098-2.65 0 0 .84-.27 2.75 1.026A9.564 9.564 0 0 1 12 6.844a9.59 9.59 0 0 1 2.504.337c1.909-1.296 2.747-1.027 2.747-1.027.546 1.379.202 2.398.1 2.651.64.7 1.028 1.595 1.028 2.688 0 3.848-2.339 4.695-4.566 4.943.359.309.678.92.678 1.855 0 1.338-.012 2.419-.012 2.747 0 .268.18.58.688.482A10.02 10.02 0 0 0 22 12.017C22 6.484 17.522 2 12 2z"/></svg>`
	case "discord":
		return `<svg width="20" height="20" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M20.317 4.37a19.79 19.79 0 0 0-4.885-1.515.074.074 0 0 0-.079.037c-.21.375-.444.864-.608 1.25a18.27 18.27 0 0 0-5.487 0 12.64 12.64 0 0 0-.617-1.25.077.077 0 0 0-.079-.037A19.74 19.74 0 0 0 3.677 4.37a.07.07 0 0 0-.032.027C.533 9.046-.32 13.58.099 18.057a.082.082 0 0 0 .031.057 19.9 19.9 0 0 0 5.993 3.03.078.078 0 0 0 .084-.028c.462-.63.874-1.295 1.226-1.994a.076.076 0 0 0-.041-.106 13.1 13.1 0 0 1-1.872-.892.077.077 0 0 1-.008-.128c.126-.094.252-.192.372-.292a.074.074 0 0 1 .077-.01c3.928 1.793 8.18 1.793 12.062 0a.074.074 0 0 1 .078.01c.12.098.246.198.373.292a.077.077 0 0 1-.006.127 12.3 12.3 0 0 1-1.873.892.077.077 0 0 0-.041.107c.36.698.772 1.362 1.225 1.993a.076.076 0 0 0 .084.028 19.84 19.84 0 0 0 6.002-3.03.077.077 0 0 0 .032-.054c.5-5.177-.838-9.674-3.549-13.66a.061.061 0 0 0-.031-.028zM8.02 15.33c-1.183 0-2.157-1.085-2.157-2.419 0-1.333.956-2.419 2.157-2.419 1.21 0 2.176 1.096 2.157 2.42 0 1.333-.956 2.418-2.157 2.418zm7.975 0c-1.183 0-2.157-1.085-2.157-2.419 0-1.333.955-2.419 2.157-2.419 1.21 0 2.176 1.096 2.157 2.42 0 1.333-.946 2.418-2.157 2.418z"/></svg>`
	case "bsky", "bluesky":
		return `<svg width="20" height="20" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M5.202 3.857C7.954 5.922 10.913 10.11 12 12.357c1.087-2.247 4.046-6.435 6.798-8.5 1.986-1.491 5.202-2.644 5.202 1.024 0 .732-.42 6.153-.666 7.033-.856 3.061-3.978 3.842-6.754 3.37 4.854.826 6.089 3.562 3.422 6.299-5.065 5.196-7.28-1.304-7.847-2.97-.104-.305-.152-.448-.155-.327-.003-.121-.051.022-.155.327-.567 1.666-2.782 8.166-7.847 2.97-2.667-2.737-1.432-5.473 3.422-6.299-2.776.472-5.898-.309-6.754-3.37C.42 11.034 0 5.613 0 4.881 0 1.213 3.216 2.366 5.202 3.857z"/></svg>`
	case "openai":
		return `<svg width="20" height="20" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><circle cx="12" cy="12" r="4"/><path d="M12 2a5 5 0 0 1 4.33 7.5"/><path d="M20.66 7a5 5 0 0 1-4.33 7.5"/><path d="M20.66 17a5 5 0 0 1-8.66 0"/><path d="M12 22a5 5 0 0 1-4.33-7.5"/><path d="M3.34 17a5 5 0 0 1 4.33-7.5"/><path d="M3.34 7a5 5 0 0 1 8.66 0"/></svg>`
	case "anthropic":
		return `<svg width="20" height="20" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M14.3 4h2.9l5.3 16h-3l-1.1-3.5h-4.6L12.7 20H9.8L14.3 4zm.3 10h3.1l-1.5-5.1L14.6 14zM6.8 4h2.9L15 20h-2.9L8.2 8.1 4.4 20H1.5L6.8 4z"/></svg>`
	case "stripe":
		return `<svg width="20" height="20" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true"><path d="M13.98 10.64c0-.88.72-1.22 1.91-1.22 1.71 0 3.87.52 5.58 1.44V5.58A14.8 14.8 0 0 0 15.89 4.5C11.33 4.5 8.3 6.88 8.3 10.86c0 6.2 8.54 5.21 8.54 7.88 0 1.04-.91 1.38-2.18 1.38-1.88 0-4.29-.78-6.2-1.82v5.35c2.11.91 4.24 1.3 6.2 1.3 4.67 0 7.88-2.31 7.88-6.34-.02-6.69-8.56-5.51-8.56-7.97z"/></svg>`
	default:
		initial := "A"
		for _, r := range strings.TrimSpace(label) {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				initial = string(unicode.ToUpper(r))
				break
			}
		}
		// initial is guaranteed to be a single alphanumeric rune.
		return template.HTML(`<svg width="20" height="20" viewBox="0 0 24 24" aria-hidden="true"><text x="12" y="16.5" text-anchor="middle" fill="currentColor" font-size="14" font-weight="700" font-family="-apple-system, BlinkMacSystemFont, sans-serif">` + initial + `</text></svg>`) //nolint:gosec // G203: single alphanumeric rune
	}
}

// WantsHTML reports whether the request explicitly accepts text/html.
func WantsHTML(r *http.Request) bool {
	if r == nil {
		return false
	}
	return strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/html")
}

func writePage(w http.ResponseWriter, status int, model pageModel, formAction, referrerPolicy string) {
	nonce := generateNonce()
	model.Nonce = nonce
	// Only static embedded assets from web/theme are cast to trusted template types.
	model.TokensCSS = template.CSS(theme.TokensCSS)        //nolint:gosec // G203: static embedded theme CSS
	model.ThemeJS = template.JS(theme.ThemeJS)             //nolint:gosec // G203: static embedded theme JS
	model.MarkDarkSVG = template.HTML(theme.MarkDarkSVG)   //nolint:gosec // G203: static embedded brand SVG
	model.MarkLightSVG = template.HTML(theme.MarkLightSVG) //nolint:gosec // G203: static embedded brand SVG

	var buf bytes.Buffer
	if err := pageTmpl.Execute(&buf, model); err != nil {
		http.Error(w, "internal rendering error", http.StatusInternalServerError)
		return
	}

	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	h.Set("Pragma", "no-cache")
	h.Set("Referrer-Policy", referrerPolicy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Del("Content-Security-Policy-Report-Only")
	h.Set("Content-Security-Policy",
		"default-src 'none'; "+
			"script-src 'nonce-"+nonce+"'; "+
			"style-src 'nonce-"+nonce+"'; "+
			"img-src 'self' data:; "+
			"base-uri 'none'; "+
			"frame-ancestors 'none'; "+
			formAction,
	)

	w.WriteHeader(status)
	if _, err := w.Write(buf.Bytes()); err != nil {
		return
	}
}

func generateNonce() string {
	var raw [16]byte
	_, _ = rand.Read(raw[:])
	return base64.RawURLEncoding.EncodeToString(raw[:])
}

func normalizeAccount(account string) string {
	trimmed := strings.TrimSpace(account)
	if trimmed == "" || strings.EqualFold(trimmed, "default") {
		return ""
	}
	return trimmed
}

func cleanScopes(scopes []string) []string {
	if len(scopes) == 0 {
		return nil
	}
	out := make([]string, 0, len(scopes))
	for _, s := range scopes {
		trimmed := strings.TrimSpace(s)
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// safeRelativeURL allows only same-origin relative paths starting with a single
// slash ("/") and rejects protocol-relative ("//"), external, or javascript: URLs.
func safeRelativeURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	if !strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "//") {
		return ""
	}
	if strings.ContainsAny(trimmed, "\r\n\\") {
		return ""
	}
	return trimmed
}

// safeReturnURL allows only same-origin paths (single-slash "/" or relative
// "./" / "../" paths) or validated Discord deep links ("discord://" or
// "discord://discord.com/channels/{17-20d}/{17-20d}").
// Only validated strings are cast to template.URL so html/template never emits #ZgotmplZ.
func safeReturnURL(raw string) template.URL {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	for _, r := range trimmed {
		if unicode.IsControl(r) || unicode.IsSpace(r) || r == '\\' {
			return ""
		}
	}
	if strings.HasPrefix(trimmed, "/") && !strings.HasPrefix(trimmed, "//") {
		return template.URL(trimmed) //nolint:gosec // G203: validated same-origin relative path
	}
	if strings.HasPrefix(trimmed, "./") || strings.HasPrefix(trimmed, "../") {
		if u, err := url.Parse(trimmed); err == nil && u.Scheme == "" && u.Host == "" {
			return template.URL(trimmed) //nolint:gosec // G203: validated same-origin relative path
		}
	}
	if trimmed == "discord://" || discordChannelRE.MatchString(trimmed) {
		return template.URL(trimmed) //nolint:gosec // G203: validated Discord deep link
	}
	return ""
}

const pageHTML = `<!doctype html>
<html lang="en" data-theme="dark">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover">
  <meta name="theme-color" id="ae-theme-color" content="#181825">
  <title>{{.PageTitle}}</title>
  <style nonce="{{.Nonce}}">
{{.TokensCSS}}
:root {
  color-scheme: dark light;
  --ae-font-sans: "SF Pro Display", "SF Pro Text", -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
  --ae-font-mono: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  --ae-btn-ink: #181825;
  --ae-card-bg: rgb(30 30 46 / 0.78);
  --ae-hairline: rgb(255 255 255 / 0.10);
  --ae-inset-fill: rgb(255 255 255 / 0.04);
  --ae-card-highlight: inset 0 1px 0 rgb(255 255 255 / 0.08);
  --ae-shadow: 0 24px 64px rgb(0 0 0 / 0.42), 0 2px 8px rgb(0 0 0 / 0.24);
  --ae-subtle-ink: #b4bcd0;
}

:root[data-theme="light"] {
  --ae-btn-ink: #ffffff;
  --ae-card-bg: rgb(255 255 255 / 0.82);
  --ae-hairline: rgb(15 23 42 / 0.10);
  --ae-inset-fill: rgb(15 23 42 / 0.035);
  --ae-card-highlight: inset 0 1px 0 rgb(255 255 255 / 0.9);
  --ae-shadow: 0 20px 56px rgb(15 23 42 / 0.10), 0 2px 6px rgb(15 23 42 / 0.05);
  --ae-subtle-ink: #475569;
}

*, *::before, *::after {
  box-sizing: border-box;
}

html, body {
  margin: 0;
  padding: 0;
  min-height: 100dvh;
  overscroll-behavior: contain;
  background-color: var(--ae-canvas);
  color: var(--ae-ink);
  font-family: var(--ae-font-sans);
  font-optical-sizing: auto;
  line-height: 1.5;
  -webkit-font-smoothing: antialiased;
}

body {
  display: flex;
  align-items: center;
  justify-content: center;
  padding:
    max(24px, env(safe-area-inset-top))
    max(16px, env(safe-area-inset-right))
    max(24px, env(safe-area-inset-bottom))
    max(16px, env(safe-area-inset-left));
  background-image:
    radial-gradient(640px 420px at 50% 12%, rgb(var(--ae-accent-rgb) / 0.16), transparent 70%),
    radial-gradient(480px 320px at 50% 88%, rgb(var(--ae-accent-rgb) / 0.06), transparent 72%);
}

.theme-toggle {
  position: fixed;
  top: max(16px, env(safe-area-inset-top));
  right: max(16px, env(safe-area-inset-right));
  z-index: 10;
  appearance: none;
  border: 0.5px solid var(--ae-hairline);
  background-color: var(--ae-card-bg);
  -webkit-backdrop-filter: blur(12px);
  backdrop-filter: blur(12px);
  box-shadow: var(--ae-card-highlight);
  color: var(--ae-subtle-ink);
  width: 36px;
  height: 36px;
  border-radius: 999px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition-property: transform, opacity;
  transition-duration: 160ms;
  transition-timing-function: cubic-bezier(0.22, 1, 0.36, 1);
}

.theme-toggle:hover {
  opacity: 0.92;
  transform: scale(1.04);
}

.theme-toggle:active {
  transform: scale(0.98);
}

.theme-toggle:focus-visible,
.btn:focus-visible,
.tech-details summary:focus-visible {
  outline: 2px solid var(--ae-accent);
  outline-offset: 2px;
}

.icon-sun {
  display: inline-flex;
}

.icon-moon {
  display: none;
}

:root[data-theme="light"] .icon-sun {
  display: none;
}

:root[data-theme="light"] .icon-moon {
  display: inline-flex;
}

@keyframes ae-card-in {
  0% {
    opacity: 0;
    transform: translateY(10px) scale(0.985);
  }
  100% {
    opacity: 1;
    transform: translateY(0) scale(1);
  }
}

@keyframes ae-check-draw {
  0% {
    stroke-dashoffset: 32;
  }
  100% {
    stroke-dashoffset: 0;
  }
}

.card {
  width: 100%;
  max-width: 420px;
  background-color: var(--ae-card-bg);
  -webkit-backdrop-filter: blur(16px);
  backdrop-filter: blur(16px);
  border: 0.5px solid var(--ae-hairline);
  border-radius: 24px;
  box-shadow: var(--ae-card-highlight), var(--ae-shadow);
  padding: 32px 28px 28px;
  display: flex;
  flex-direction: column;
  gap: 22px;
  animation: ae-card-in 380ms cubic-bezier(0.22, 1, 0.36, 1) both;
}

.content {
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  gap: 12px;
}

.pair-mark {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 10px;
  margin-bottom: 4px;
}

.mark-badge {
  width: 46px;
  height: 46px;
  border-radius: 14px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  background-color: var(--ae-surface-elevated);
  border: 0.5px solid var(--ae-hairline);
  color: var(--ae-ink);
  box-shadow: var(--ae-card-highlight);
}

.mark-badge .brand-mark {
  display: inline-flex;
  width: 24px;
  height: 18px;
}

.mark-badge .brand-mark svg {
  width: 100%;
  height: 100%;
  display: block;
}

.brand-mark-light {
  display: none;
}

:root[data-theme="light"] .brand-mark-dark {
  display: none;
}

:root[data-theme="light"] .brand-mark-light {
  display: inline-flex;
}

.pair-link {
  display: inline-flex;
  align-items: center;
  color: var(--ae-subtle-ink);
  opacity: 0.75;
}

.emblem {
  width: 56px;
  height: 56px;
  border-radius: 16px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border: 0.5px solid transparent;
  box-shadow: inset 0 1px 0 rgb(255 255 255 / 0.14);
  margin-bottom: 4px;
}

.emblem-success {
  background-color: rgb(var(--ae-ok-rgb) / 0.14);
  border-color: rgb(var(--ae-ok-rgb) / 0.30);
  color: var(--ae-ok);
}

.emblem-success .check-path {
  stroke-dasharray: 32;
  stroke-dashoffset: 0;
  animation: ae-check-draw 420ms cubic-bezier(0.22, 1, 0.36, 1) 140ms both;
}

.emblem-error {
  background-color: rgb(var(--ae-danger-rgb) / 0.14);
  border-color: rgb(var(--ae-danger-rgb) / 0.30);
  color: var(--ae-danger);
}

h1 {
  margin: 0;
  font-size: 1.4rem;
  font-weight: 600;
  font-optical-sizing: auto;
  letter-spacing: -0.025em;
  line-height: 1.25;
  color: var(--ae-ink);
}

.account-pill {
  display: inline-flex;
  align-items: center;
  padding: 3px 10px;
  border-radius: 999px;
  font-size: 0.8rem;
  font-weight: 500;
  font-family: var(--ae-font-mono);
  background-color: var(--ae-inset-fill);
  border: 0.5px solid var(--ae-hairline);
  color: var(--ae-subtle-ink);
}

.message {
  margin: 0;
  font-size: 0.94rem;
  color: var(--ae-subtle-ink);
  max-width: 34ch;
  overflow-wrap: anywhere;
}

.scopes {
  width: 100%;
  text-align: left;
  background-color: var(--ae-inset-fill);
  border: 0.5px solid var(--ae-hairline);
  border-radius: 16px;
  padding: 14px 16px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.scopes-label {
  font-size: 0.82rem;
  font-weight: 600;
  color: var(--ae-subtle-ink);
}

.scope-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-direction: column;
}

.scope-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 9px 0;
  font-size: 0.9rem;
  color: var(--ae-ink);
  border-bottom: 0.5px solid var(--ae-hairline);
}

.scope-row:last-child {
  border-bottom: none;
  padding-bottom: 2px;
}

.scope-icon {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 20px;
  height: 20px;
  color: var(--ae-accent);
  flex-shrink: 0;
}

.tech-details {
  margin-top: 4px;
}

.tech-details summary {
  font-size: 0.8rem;
  font-weight: 500;
  color: var(--ae-subtle-ink);
  cursor: pointer;
  list-style: none;
  display: inline-flex;
  align-items: center;
  gap: 6px;
  border-radius: 6px;
  padding: 2px 4px;
  margin-left: -4px;
}

.tech-details summary::-webkit-details-marker {
  display: none;
}

.tech-details summary::before {
  content: "▸";
  font-size: 0.72rem;
  display: inline-block;
  transition-property: transform;
  transition-duration: 150ms;
  transition-timing-function: ease;
}

.tech-details[open] summary::before {
  transform: rotate(90deg);
}

.raw-scopes {
  list-style: none;
  margin: 8px 0 0;
  padding: 8px 0 0;
  border-top: 0.5px solid var(--ae-hairline);
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.raw-scope-slug {
  font-family: var(--ae-font-mono);
  font-size: 0.74rem;
  color: var(--ae-subtle-ink);
  overflow-wrap: anywhere;
}

.actions {
  display: flex;
  flex-direction: column;
  gap: 10px;
  width: 100%;
}

.btn {
  appearance: none;
  width: 100%;
  min-height: 44px;
  padding: 11px 16px;
  border-radius: 12px;
  border: 1px solid transparent;
  font-family: var(--ae-font-sans);
  font-size: 0.95rem;
  font-weight: 600;
  text-decoration: none;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 8px;
  cursor: pointer;
  transition-property: opacity, transform;
  transition-duration: 150ms;
  transition-timing-function: cubic-bezier(0.22, 1, 0.36, 1);
}

.btn:active {
  transform: scale(0.98);
}

.btn-primary {
  background-color: var(--ae-accent);
  color: var(--ae-btn-ink);
}

.btn-primary:hover {
  opacity: 0.92;
}

.btn-primary:disabled {
  opacity: 0.65;
  cursor: wait;
  transform: none;
}

.hint {
  margin: 0;
  font-size: 0.84rem;
  color: var(--ae-subtle-ink);
  text-align: center;
}

@media (prefers-reduced-motion: reduce) {
  *, *::before, *::after {
    transition: none !important;
    animation: none !important;
  }
}
  </style>
  <script nonce="{{.Nonce}}">{{.ThemeJS}}</script>
  <script nonce="{{.Nonce}}">
(function () {
  'use strict';
  var THEME_KEY = 'aerial-setup-theme';

  function applyTheme(t) {
    var mode = t === 'light' ? 'light' : 'dark';
    document.documentElement.setAttribute('data-theme', mode);
    var meta = document.getElementById('ae-theme-color');
    if (meta) {
      meta.setAttribute('content', mode === 'light' ? '#f8fafc' : '#181825');
    }
    var btn = document.getElementById('ae-theme-toggle');
    if (btn) {
      btn.setAttribute('aria-pressed', mode === 'light' ? 'true' : 'false');
    }
  }

  var initial = window.AerialTheme ? window.AerialTheme.get(THEME_KEY) : 'dark';
  applyTheme(initial);

  if (window.AerialTheme) {
    window.AerialTheme.subscribe(applyTheme);
  }
{{- if .ScrubQuery}}
  if (window.history && typeof window.history.replaceState === 'function' && window.location.search) {
    try {
      window.history.replaceState(null, '', window.location.pathname);
    } catch (_) {}
  }
{{- end}}

  document.addEventListener('DOMContentLoaded', function () {
    applyTheme(document.documentElement.getAttribute('data-theme'));

    var toggle = document.getElementById('ae-theme-toggle');
    if (toggle) {
      toggle.addEventListener('click', function () {
        var current = document.documentElement.getAttribute('data-theme');
        var next = current === 'light' ? 'dark' : 'light';
        applyTheme(next);
        if (window.AerialTheme) {
          window.AerialTheme.set(next);
        }
      });
    }

    var form = document.getElementById('ae-oauth-form');
    if (form) {
      var submitted = false;
      form.addEventListener('submit', function (ev) {
        if (submitted) {
          ev.preventDefault();
          return;
        }
        submitted = true;
        var btn = document.getElementById('ae-submit-btn');
        if (btn) {
          btn.disabled = true;
          btn.setAttribute('aria-busy', 'true');
          btn.textContent = 'Redirecting...';
        }
      });
    }
{{- if eq .Variant "success"}}
    var popupMode = {{if .PopupMode}}true{{else}}false{{end}};
    var isPopup = popupMode || Boolean(window.opener);
    if (isPopup) {
      try {
        if (typeof BroadcastChannel === 'function') {
          var ch = new BroadcastChannel('aerial-oauth');
          ch.postMessage({
            type: 'oauth-complete',
            provider: {{.ProviderKey}},
            account: {{.Account}}
          });
          ch.close();
        }
      } catch (_) {}
      window.setTimeout(function () {
        window.close();
        var hint = document.getElementById('ae-success-hint');
        if (hint) {
          hint.textContent = 'You can safely close this tab now.';
        }
      }, 1200);
    }
{{- end}}
  });
})();
  </script>
</head>
<body>
  <button type="button" id="ae-theme-toggle" class="theme-toggle" aria-label="Toggle color theme" aria-pressed="false">
    <span class="icon-sun" aria-hidden="true">
      <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">
        <circle cx="12" cy="12" r="4"></circle>
        <path d="M12 2v2"></path>
        <path d="M12 20v2"></path>
        <path d="m4.93 4.93 1.41 1.41"></path>
        <path d="m17.66 17.66 1.41 1.41"></path>
        <path d="M2 12h2"></path>
        <path d="M20 12h2"></path>
        <path d="m6.34 17.66-1.41 1.41"></path>
        <path d="m19.07 4.93-1.41 1.41"></path>
      </svg>
    </span>
    <span class="icon-moon" aria-hidden="true">
      <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">
        <path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"></path>
      </svg>
    </span>
  </button>

  <main class="card" role="main">
    <section class="content">
{{- if eq .Variant "start"}}
      <div class="pair-mark" aria-hidden="true">
        <span class="mark-badge">
          <span class="brand-mark brand-mark-dark">{{.MarkDarkSVG}}</span>
          <span class="brand-mark brand-mark-light">{{.MarkLightSVG}}</span>
        </span>
        <span class="pair-link">
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">
            <path d="m8 7-5 5 5 5"></path>
            <path d="m16 7 5 5-5 5"></path>
            <path d="M3 12h18"></path>
          </svg>
        </span>
        <span class="mark-badge">{{.ProviderSVG}}</span>
      </div>
{{- else if eq .Variant "success"}}
      <div class="emblem emblem-success" aria-hidden="true">
        <svg width="26" height="26" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">
          <path class="check-path" d="M20 6 9 17l-5-5"></path>
        </svg>
      </div>
{{- else}}
      <div class="emblem emblem-error" aria-hidden="true">
        <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">
          <circle cx="12" cy="12" r="10"></circle>
          <line x1="12" x2="12" y1="8" y2="12"></line>
          <line x1="12" x2="12.01" y1="16" y2="16"></line>
        </svg>
      </div>
{{- end}}

      <h1>{{.Heading}}</h1>
{{- if .Account}}
      <span class="account-pill">{{.Account}}</span>
{{- end}}
      <p class="message">{{.Message}}</p>
    </section>

{{- if and (eq .Variant "start") .ScopeRows}}
    <section class="scopes" aria-label="Permissions requested">
      <span class="scopes-label">Aerial will be able to</span>
      <ul class="scope-list">
{{- range .ScopeRows}}
        <li class="scope-row">
          <span class="scope-icon" aria-hidden="true">
{{- if eq .IconKey "refresh"}}
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><path d="M21 12a9 9 0 0 0-9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/><path d="M3 3v5h5"/><path d="M3 12a9 9 0 0 0 9 9 9.75 9.75 0 0 0 6.74-2.74L21 16"/><path d="M16 16h5v5"/></svg>
{{- else if eq .IconKey "mail"}}
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><rect width="20" height="16" x="2" y="4" rx="2"/><path d="m22 7-8.97 5.7a1.94 1.94 0 0 1-2.06 0L2 7"/></svg>
{{- else if eq .IconKey "message"}}
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><path d="M21 15a2 2 0 0 1-2 2H7l-4 4V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2z"/></svg>
{{- else if eq .IconKey "calendar"}}
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><rect width="18" height="18" x="3" y="4" rx="2"/><line x1="16" x2="16" y1="2" y2="6"/><line x1="8" x2="8" y1="2" y2="6"/><line x1="3" x2="21" y1="10" y2="10"/></svg>
{{- else if eq .IconKey "folder"}}
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"/></svg>
{{- else if eq .IconKey "user"}}
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><path d="M19 21v-2a4 4 0 0 0-4-4H9a4 4 0 0 0-4 4v2"/><circle cx="12" cy="7" r="4"/></svg>
{{- else if eq .IconKey "check"}}
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><path d="M20 6 9 17l-5-5"/></svg>
{{- else}}
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round"><path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10"/></svg>
{{- end}}
          </span>
          <span>{{.Label}}</span>
        </li>
{{- end}}
      </ul>
{{- if .RawScopes}}
      <details class="tech-details">
        <summary>Technical details</summary>
        <ul class="raw-scopes">
{{- range .RawScopes}}
          <li class="raw-scope-slug">{{.}}</li>
{{- end}}
        </ul>
      </details>
{{- end}}
    </section>
{{- end}}

    <div class="actions">
{{- if eq .Variant "start"}}
      <form id="ae-oauth-form" method="POST"{{if .ActionPath}} action="{{.ActionPath}}"{{end}}>
        <button type="submit" id="ae-submit-btn" class="btn btn-primary">{{.ButtonLabel}}</button>
      </form>
{{- else if eq .Variant "success"}}
{{- if .ReturnURL}}
      <a href="{{.ReturnURL}}" class="btn btn-primary">{{.ReturnLabel}}</a>
{{- end}}
      <p id="ae-success-hint" class="hint">{{if .PopupMode}}Closing this window automatically...{{else}}You can safely close this tab now.{{end}}</p>
{{- else}}
{{- if .TryAgainURL}}
      <a href="{{.TryAgainURL}}" class="btn btn-primary">Try Again</a>
{{- end}}
      <p class="hint">You can close this tab or retry from Aerial.</p>
{{- end}}
    </div>
  </main>
</body>
</html>
`
