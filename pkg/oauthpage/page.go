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
	Provider string
	Account  string
	Heading  string
	Message  string
}

// ErrorData configures the OAuth authorization error screen.
type ErrorData struct {
	Provider    string
	Account     string
	Heading     string
	Message     string
	TryAgainURL string
}

type pageModel struct {
	Variant      string // "start", "success", "error"
	Nonce        string
	PageTitle    string
	Heading      string
	Message      string
	Account      string
	ActionPath   string
	ButtonLabel  string
	Scopes       []string
	TryAgainURL  string
	ScrubQuery   bool
	TokensCSS    template.CSS
	ThemeJS      template.JS
	MarkDarkSVG  template.HTML
	MarkLightSVG template.HTML
}

var pageTmpl = template.Must(template.New("oauthpage").Parse(pageHTML))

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
	model := pageModel{
		Variant:     "start",
		PageTitle:   heading + " — Aerial",
		Heading:     heading,
		Message:     msg,
		Account:     normalizeAccount(data.Account),
		ActionPath:  safeRelativeURL(data.ActionPath),
		ButtonLabel: btn,
		Scopes:      cleanScopes(data.Scopes),
		ScrubQuery:  false,
	}
	writePage(w, status, model, "form-action 'self' https:")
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
		msg = "Authorization complete. You can close this window and return to Aerial."
	}
	model := pageModel{
		Variant:    "success",
		PageTitle:  heading + " — Aerial",
		Heading:    heading,
		Message:    msg,
		Account:    normalizeAccount(data.Account),
		ScrubQuery: true,
	}
	writePage(w, status, model, "form-action 'none'")
}

// WriteError renders the OAuth error screen with enforcing CSP and query scrubbing.
func WriteError(w http.ResponseWriter, status int, data ErrorData) {
	if status <= 0 {
		status = http.StatusBadRequest
	}
	heading := strings.TrimSpace(data.Heading)
	if heading == "" {
		heading = "Authorization Failed"
	}
	msg := strings.TrimSpace(data.Message)
	if msg == "" {
		msg = "Something went wrong while completing authorization. Please try again."
	}
	model := pageModel{
		Variant:     "error",
		PageTitle:   heading + " — Aerial",
		Heading:     heading,
		Message:     msg,
		Account:     normalizeAccount(data.Account),
		TryAgainURL: safeRelativeURL(data.TryAgainURL),
		ScrubQuery:  true,
	}
	writePage(w, status, model, "form-action 'none'")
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

// WantsHTML reports whether the request explicitly accepts text/html.
func WantsHTML(r *http.Request) bool {
	if r == nil {
		return false
	}
	return strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/html")
}

func writePage(w http.ResponseWriter, status int, model pageModel, formAction string) {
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
	h.Set("Referrer-Policy", "no-referrer")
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
	if strings.ContainsAny(trimmed, "\r\n") {
		return ""
	}
	return trimmed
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
  --ae-font-sans: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, Oxygen, Ubuntu, Cantarell, sans-serif;
  --ae-font-mono: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
  --ae-btn-ink: #181825;
  --ae-shadow: 0 20px 50px rgb(0 0 0 / 0.35);
}

:root[data-theme="light"] {
  --ae-btn-ink: #ffffff;
  --ae-shadow: 0 18px 40px rgb(15 23 42 / 0.08);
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
  background-image: radial-gradient(
    circle at 50% 0%,
    rgb(var(--ae-accent-rgb) / 0.12),
    transparent 55%
  );
}

.card {
  width: 100%;
  max-width: 440px;
  background-color: var(--ae-surface);
  border: 1px solid var(--ae-border);
  border-radius: 20px;
  box-shadow: var(--ae-shadow);
  padding: 24px;
  display: flex;
  flex-direction: column;
  gap: 20px;
}

.topbar {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 6px 8px 6px 12px;
  border-radius: 999px;
  background-color: var(--ae-surface-elevated);
  border: 1px solid var(--ae-border);
}

.brand {
  display: inline-flex;
  align-items: center;
  gap: 10px;
  font-weight: 600;
  font-size: 0.95rem;
  letter-spacing: 0.01em;
  color: var(--ae-ink);
}

.brand-mark {
  display: inline-flex;
  width: 24px;
  height: 18px;
  flex-shrink: 0;
}

.brand-mark svg {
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

.theme-toggle {
  appearance: none;
  border: 1px solid var(--ae-border);
  background-color: var(--ae-surface);
  color: var(--ae-ink-muted);
  width: 34px;
  height: 34px;
  border-radius: 999px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  cursor: pointer;
  transition-property: background-color, border-color, color;
  transition-duration: 150ms;
  transition-timing-function: ease;
}

.theme-toggle:hover {
  color: var(--ae-ink);
  border-color: var(--ae-accent);
}

.theme-toggle:focus-visible,
.btn:focus-visible {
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

.content {
  display: flex;
  flex-direction: column;
  align-items: center;
  text-align: center;
  gap: 12px;
  padding: 4px 4px 0;
}

.emblem {
  width: 52px;
  height: 52px;
  border-radius: 16px;
  display: inline-flex;
  align-items: center;
  justify-content: center;
  border: 1px solid transparent;
}

.emblem-start {
  background-color: rgb(var(--ae-accent-rgb) / 0.14);
  border-color: rgb(var(--ae-accent-rgb) / 0.35);
  color: var(--ae-accent);
}

.emblem-success {
  background-color: rgb(var(--ae-ok-rgb) / 0.14);
  border-color: rgb(var(--ae-ok-rgb) / 0.35);
  color: var(--ae-ok);
}

.emblem-error {
  background-color: rgb(var(--ae-danger-rgb) / 0.14);
  border-color: rgb(var(--ae-danger-rgb) / 0.35);
  color: var(--ae-danger);
}

h1 {
  margin: 0;
  font-size: 1.35rem;
  font-weight: 700;
  letter-spacing: -0.015em;
  color: var(--ae-ink);
}

.account-pill {
  display: inline-flex;
  align-items: center;
  padding: 3px 10px;
  border-radius: 999px;
  font-size: 0.8rem;
  font-weight: 600;
  font-family: var(--ae-font-mono);
  background-color: var(--ae-surface-elevated);
  border: 1px solid var(--ae-border);
  color: var(--ae-ink-muted);
}

.message {
  margin: 0;
  font-size: 0.95rem;
  color: var(--ae-ink-muted);
  max-width: 36ch;
  overflow-wrap: anywhere;
}

.scopes {
  width: 100%;
  text-align: left;
  background-color: var(--ae-surface-elevated);
  border: 1px solid var(--ae-border);
  border-radius: 14px;
  padding: 12px 14px;
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.scopes-label {
  font-size: 0.75rem;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: var(--ae-ink-muted);
}

.scope-list {
  list-style: none;
  margin: 0;
  padding: 0;
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
}

.scope-pill {
  font-family: var(--ae-font-mono);
  font-size: 0.78rem;
  padding: 3px 9px;
  border-radius: 999px;
  background-color: var(--ae-surface);
  border: 1px solid var(--ae-border);
  color: var(--ae-ink);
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
  transition-property: background-color, border-color, opacity, transform;
  transition-duration: 150ms;
  transition-timing-function: ease;
}

.btn:active {
  transform: translateY(1px);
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

.btn-secondary {
  background-color: var(--ae-surface-elevated);
  border-color: var(--ae-border);
  color: var(--ae-ink);
}

.btn-secondary:hover {
  border-color: var(--ae-accent);
}

.hint {
  margin: 0;
  font-size: 0.8rem;
  color: var(--ae-ink-muted);
  text-align: center;
}

.pkce-note {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  gap: 6px;
  font-size: 0.78rem;
  color: var(--ae-ink-muted);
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

    var closeBtn = document.getElementById('ae-close-btn');
    if (closeBtn) {
      closeBtn.addEventListener('click', function () {
        window.close();
      });
    }
  });
})();
  </script>
</head>
<body>
  <main class="card" role="main">
    <header class="topbar">
      <div class="brand">
        <span class="brand-mark brand-mark-dark" aria-hidden="true">{{.MarkDarkSVG}}</span>
        <span class="brand-mark brand-mark-light" aria-hidden="true">{{.MarkLightSVG}}</span>
        <span>Aerial</span>
      </div>
      <button type="button" id="ae-theme-toggle" class="theme-toggle" aria-label="Toggle color theme" aria-pressed="false">
        <span class="icon-sun" aria-hidden="true">
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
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
          <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
            <path d="M12 3a6 6 0 0 0 9 9 9 9 0 1 1-9-9Z"></path>
          </svg>
        </span>
      </button>
    </header>

    <section class="content">
{{- if eq .Variant "start"}}
      <div class="emblem emblem-start" aria-hidden="true">
        <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
          <rect width="18" height="11" x="3" y="11" rx="2" ry="2"></rect>
          <path d="M7 11V7a5 5 0 0 1 10 0v4"></path>
        </svg>
      </div>
{{- else if eq .Variant "success"}}
      <div class="emblem emblem-success" aria-hidden="true">
        <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round" stroke-linejoin="round">
          <path d="M20 6 9 17l-5-5"></path>
        </svg>
      </div>
{{- else}}
      <div class="emblem emblem-error" aria-hidden="true">
        <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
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

{{- if and (eq .Variant "start") .Scopes}}
    <section class="scopes" aria-label="Requested permissions">
      <span class="scopes-label">Requested permissions</span>
      <ul class="scope-list">
{{- range .Scopes}}
        <li class="scope-pill">{{.}}</li>
{{- end}}
      </ul>
    </section>
{{- end}}

    <div class="actions">
{{- if eq .Variant "start"}}
      <form id="ae-oauth-form" method="POST"{{if .ActionPath}} action="{{.ActionPath}}"{{end}}>
        <button type="submit" id="ae-submit-btn" class="btn btn-primary">{{.ButtonLabel}}</button>
      </form>
      <p class="pkce-note">
        <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
          <path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10"></path>
        </svg>
        <span>Secured with OAuth 2.0 PKCE</span>
      </p>
{{- else if eq .Variant "success"}}
      <button type="button" id="ae-close-btn" class="btn btn-primary">Close Window</button>
      <p class="hint">If this tab doesn't close automatically, you can close it safely.</p>
{{- else}}
{{- if .TryAgainURL}}
      <a href="{{.TryAgainURL}}" class="btn btn-primary">Try Again</a>
{{- end}}
      <button type="button" id="ae-close-btn" class="btn btn-secondary">Close Window</button>
      <p class="hint">If this tab doesn't close automatically, you can close it safely.</p>
{{- end}}
    </div>
  </main>
</body>
</html>
`
