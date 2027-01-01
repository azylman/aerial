// Package oauthpage renders dual-theme, CSP-hardened OAuth browser screens
// (start, success, and error) powered by Aerial's @aerial/ui React bundle
// served off disk via AssetHandler.
package oauthpage

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

const (
	// DefaultAssetBasePath is the default URL prefix where oauth.css and oauth.js are served.
	DefaultAssetBasePath = "/oauth/assets"
	// DefaultAssetsDir is the default container directory containing compiled oauth.css and oauth.js.
	DefaultAssetsDir = "/app/oauth-assets"
)

// StartData configures the OAuth authorization start screen.
type StartData struct {
	Provider      string
	Account       string
	ActionPath    string
	Scopes        []string
	Heading       string
	Message       string
	ButtonLabel   string
	AssetBasePath string
}

// SuccessData configures the OAuth authorization success screen.
type SuccessData struct {
	Provider      string
	Account       string
	Heading       string
	Message       string
	PopupMode     bool
	ReturnURL     string
	ReturnLabel   string
	AssetBasePath string
}

// ErrorData configures the OAuth authorization error screen.
type ErrorData struct {
	Provider      string
	Account       string
	Heading       string
	Message       string
	TryAgainURL   string
	AssetBasePath string
}

type scopeRow struct {
	Label   string `json:"label"`
	IconKey string `json:"icon_key"`
}

type pageState struct {
	Variant       string     `json:"variant"` // "start", "success", "error"
	Heading       string     `json:"heading"`
	Message       string     `json:"message"`
	ProviderKey   string     `json:"provider_key"`
	ProviderLabel string     `json:"provider_label"`
	Account       string     `json:"account,omitempty"`
	ActionPath    string     `json:"action_path,omitempty"`
	ButtonLabel   string     `json:"button_label,omitempty"`
	ScopeRows     []scopeRow `json:"scope_rows,omitempty"`
	RawScopes     []string   `json:"raw_scopes,omitempty"`
	PopupMode     bool       `json:"popup_mode"`
	ReturnURL     string     `json:"return_url,omitempty"`
	ReturnLabel   string     `json:"return_label,omitempty"`
	TryAgainURL   string     `json:"try_again_url,omitempty"`
	ScrubQuery    bool       `json:"scrub_query"`
}

type pageShell struct {
	Nonce         string
	PageTitle     string
	AssetBasePath string
	StateJSON     template.JS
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
	state := pageState{
		Variant:       "start",
		Heading:       heading,
		Message:       msg,
		ProviderKey:   strings.ToLower(strings.TrimSpace(data.Provider)),
		ProviderLabel: label,
		Account:       normalizeAccount(data.Account),
		ActionPath:    safeRelativeURL(data.ActionPath),
		ButtonLabel:   btn,
		ScopeRows:     buildScopeRows(data.Provider, rawScopes),
		RawScopes:     rawScopes,
		ScrubQuery:    false,
	}
	writePage(w, status, heading+" — Aerial", state, data.AssetBasePath, "form-action 'self' https:", "same-origin")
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
		if strings.HasPrefix(retURL, "discord://") {
			retLabel = "Return to Discord"
		} else {
			retLabel = "Return to Aerial"
		}
	}
	state := pageState{
		Variant:       "success",
		Heading:       heading,
		Message:       msg,
		ProviderKey:   strings.ToLower(strings.TrimSpace(data.Provider)),
		ProviderLabel: label,
		Account:       normalizeAccount(data.Account),
		PopupMode:     data.PopupMode,
		ReturnURL:     retURL,
		ReturnLabel:   retLabel,
		ScrubQuery:    true,
	}
	writePage(w, status, heading+" — Aerial", state, data.AssetBasePath, "form-action 'none'", "no-referrer")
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
	state := pageState{
		Variant:       "error",
		Heading:       heading,
		Message:       msg,
		ProviderKey:   strings.ToLower(strings.TrimSpace(data.Provider)),
		ProviderLabel: label,
		Account:       normalizeAccount(data.Account),
		TryAgainURL:   safeRelativeURL(data.TryAgainURL),
		ScrubQuery:    true,
	}
	writePage(w, status, heading+" — Aerial", state, data.AssetBasePath, "form-action 'none'", "no-referrer")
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

// WantsHTML reports whether the request explicitly accepts text/html.
func WantsHTML(r *http.Request) bool {
	if r == nil {
		return false
	}
	return strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/html")
}

func marshalStateJSON(state pageState) (template.JS, error) {
	raw, err := json.Marshal(state)
	if err != nil {
		return "", err
	}
	safe := strings.ReplaceAll(string(raw), "\u2028", `\u2028`)
	safe = strings.ReplaceAll(safe, "\u2029", `\u2029`)
	return template.JS(safe), nil //nolint:gosec // G203: encoding/json escapes <, >, & for safe inline JSON script embedding
}

// AssetHandler serves the compiled oauth.css and oauth.js bundles from dir
// with nosniff and revalidation caching headers. Callers mounting under a URL
// prefix should wrap it with http.StripPrefix.
func AssetHandler(dir string) http.Handler {
	root := ResolveAssetsDir(dir)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var (
			fileName    string
			contentType string
		)
		switch strings.TrimPrefix(r.URL.Path, "/") {
		case "oauth.css":
			fileName = "oauth.css"
			contentType = "text/css; charset=utf-8"
		case "oauth.js":
			fileName = "oauth.js"
			contentType = "text/javascript; charset=utf-8"
		default:
			http.NotFound(w, r)
			return
		}
		data, err := os.ReadFile(filepath.Join(root, fileName))
		if err != nil {
			if os.IsNotExist(err) {
				http.NotFound(w, r)
				return
			}
			http.Error(w, "failed to read asset", http.StatusInternalServerError)
			return
		}
		h := w.Header()
		h.Set("Content-Type", contentType)
		h.Set("Cache-Control", "no-cache, must-revalidate")
		h.Set("X-Content-Type-Options", "nosniff")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodHead {
			return
		}
		if _, err := w.Write(data); err != nil {
			return
		}
	})
}

// ResolveAssetsDir returns dir trimmed of surrounding whitespace, falling back
// to DefaultAssetsDir when dir is empty or whitespace-only.
func ResolveAssetsDir(dir string) string {
	if root := strings.TrimSpace(dir); root != "" {
		return root
	}
	return DefaultAssetsDir
}

func resolveAssetBasePath(raw string) string {
	safe := safeRelativeURL(raw)
	if safe == "" {
		return DefaultAssetBasePath
	}
	trimmed := strings.TrimRight(safe, "/")
	if trimmed == "" {
		return DefaultAssetBasePath
	}
	return trimmed
}

func writePage(w http.ResponseWriter, status int, pageTitle string, state pageState, assetBasePath, formAction, referrerPolicy string) {
	stateJSON, err := marshalStateJSON(state)
	if err != nil {
		http.Error(w, "internal rendering error", http.StatusInternalServerError)
		return
	}
	nonce := generateNonce()
	shell := pageShell{
		Nonce:         nonce,
		PageTitle:     pageTitle,
		AssetBasePath: resolveAssetBasePath(assetBasePath),
		StateJSON:     stateJSON,
	}

	var buf bytes.Buffer
	if err := pageTmpl.Execute(&buf, shell); err != nil {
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
			"script-src 'self' 'nonce-"+nonce+"'; "+
			"style-src 'self'; "+
			"img-src 'self' data:; "+
			"font-src 'self' data:; "+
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
func safeReturnURL(raw string) string {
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
		return trimmed
	}
	if strings.HasPrefix(trimmed, "./") || strings.HasPrefix(trimmed, "../") {
		if u, err := url.Parse(trimmed); err == nil && u.Scheme == "" && u.Host == "" {
			return trimmed
		}
	}
	if trimmed == "discord://" || discordChannelRE.MatchString(trimmed) {
		return trimmed
	}
	return ""
}

const pageHTML = `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1.0, viewport-fit=cover">
  <meta name="theme-color" content="#181825">
  <meta name="color-scheme" content="dark light">
  <title>{{.PageTitle}}</title>
  <link rel="stylesheet" href="{{.AssetBasePath}}/oauth.css">
  <script nonce="{{.Nonce}}">
(function () {
  var theme = null;
  try {
    if (localStorage.getItem('aerial-theme-mode') === 'auto') {
      theme = window.matchMedia && !window.matchMedia('(prefers-color-scheme: dark)').matches ? 'light' : 'dark';
    }
  } catch (_) {}
  if (!theme) {
    try {
      var m = /(?:^|;\s*)theme=(dark|light)(?=;|\s|$)/.exec(document.cookie);
      if (m) theme = m[1];
    } catch (_) {}
  }
  if (!theme) {
    try {
      var keys = ['aerial-theme', 'aerial-setup-theme'];
      for (var i = 0; i < keys.length && !theme; i++) {
        var s = localStorage.getItem(keys[i]);
        if (s === 'dark' || s === 'light') theme = s;
      }
    } catch (_) {}
  }
  if (!theme) {
    try {
      if (window.matchMedia && !window.matchMedia('(prefers-color-scheme: dark)').matches) theme = 'light';
    } catch (_) {}
  }
  var mode = theme === 'light' ? 'light' : 'dark';
  document.documentElement.dataset.theme = mode;
  document.documentElement.style.colorScheme = mode;
  var meta = document.querySelector('meta[name="theme-color"]');
  if (meta) meta.content = mode === 'light' ? '#eff1f5' : '#181825';
})();
  </script>
</head>
<body>
  <div id="root"></div>
  <script id="oauth-state" type="application/json">{{.StateJSON}}</script>
  <script type="module" src="{{.AssetBasePath}}/oauth.js" defer></script>
</body>
</html>
`
