package oauthpage_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/oauthpage"
	"github.com/azylman/aerial/web/theme"
)

var (
	nonceRE      = regexp.MustCompile(`script-src 'self' 'nonce-([A-Za-z0-9+/=_-]+)'`)
	oauthStateRE = regexp.MustCompile(`(?s)<script id="oauth-state" type="application/json">(.*?)</script>`)
)

type decodedScopeRow struct {
	Label   string `json:"label"`
	IconKey string `json:"icon_key"`
}

type decodedState struct {
	Variant       string            `json:"variant"`
	Heading       string            `json:"heading"`
	Message       string            `json:"message"`
	ProviderKey   string            `json:"provider_key"`
	ProviderLabel string            `json:"provider_label"`
	Account       string            `json:"account"`
	ActionPath    string            `json:"action_path"`
	ButtonLabel   string            `json:"button_label"`
	ScopeRows     []decodedScopeRow `json:"scope_rows"`
	RawScopes     []string          `json:"raw_scopes"`
	PopupMode     bool              `json:"popup_mode"`
	ReturnURL     string            `json:"return_url"`
	ReturnLabel   string            `json:"return_label"`
	TryAgainURL   string            `json:"try_again_url"`
	ScrubQuery    bool              `json:"scrub_query"`
}

func extractState(t *testing.T, body string) decodedState {
	t.Helper()
	m := oauthStateRE.FindStringSubmatch(body)
	require.Len(t, m, 2, "expected embedded oauth-state JSON script")
	var state decodedState
	require.NoError(t, json.Unmarshal([]byte(m[1]), &state))
	return state
}

func TestThemeAssetsSafeForInlineEmbedding(t *testing.T) {
	t.Parallel()

	assert.NotEmpty(t, theme.TokensCSS)
	assert.NotEmpty(t, theme.ThemeJS)
	assert.NotEmpty(t, theme.MarkDarkSVG)
	assert.NotEmpty(t, theme.MarkLightSVG)
	assert.NotContains(t, strings.ToLower(theme.ThemeJS), "</script")
	assert.NotContains(t, strings.ToLower(theme.TokensCSS), "</style")
}

func TestFormatProviderLabel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		provider string
		want     string
	}{
		{name: "empty", provider: "", want: "Account"},
		{name: "whitespace", provider: "   ", want: "Account"},
		{name: "separators only", provider: "---___", want: "Account"},
		{name: "google", provider: "google", want: "Google"},
		{name: "github mixed case", provider: "GitHub", want: "GitHub"},
		{name: "openai", provider: "openai", want: "OpenAI"},
		{name: "anthropic", provider: "anthropic", want: "Anthropic"},
		{name: "discord", provider: "discord", want: "Discord"},
		{name: "spotify", provider: "spotify", want: "Spotify"},
		{name: "microsoft", provider: "microsoft", want: "Microsoft"},
		{name: "slack", provider: "slack", want: "Slack"},
		{name: "linear", provider: "linear", want: "Linear"},
		{name: "notion", provider: "notion", want: "Notion"},
		{name: "stripe", provider: "stripe", want: "Stripe"},
		{name: "x", provider: "x", want: "X"},
		{name: "twitter alias", provider: "twitter", want: "X"},
		{name: "bsky alias", provider: "bsky", want: "Bluesky"},
		{name: "bluesky", provider: "bluesky", want: "Bluesky"},
		{name: "hyphenated custom", provider: "my-custom_provider", want: "My Custom Provider"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, oauthpage.FormatProviderLabel(tc.provider))
		})
	}
}

func TestTranslateScope(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		provider  string
		scope     string
		wantLabel string
		wantIcon  string
	}{
		{name: "empty", provider: "google", scope: "   ", wantLabel: "Basic account access", wantIcon: "shield"},
		{name: "separators only", provider: "x", scope: "...___", wantLabel: "Basic account access", wantIcon: "shield"},
		{name: "offline.access", provider: "x", scope: "offline.access", wantLabel: "Stay signed in automatically", wantIcon: "refresh"},
		{name: "offline_access", provider: "google", scope: "offline_access", wantLabel: "Stay signed in automatically", wantIcon: "refresh"},
		{name: "tweet.read", provider: "x", scope: "tweet.read", wantLabel: "Read posts on X", wantIcon: "message"},
		{name: "tweet.write", provider: "x", scope: "tweet.write", wantLabel: "Post on X", wantIcon: "message"},
		{name: "dm.read", provider: "x", scope: "dm.read", wantLabel: "Read direct messages", wantIcon: "mail"},
		{name: "dm.write", provider: "x", scope: "dm.write", wantLabel: "Send direct messages", wantIcon: "mail"},
		{name: "users.read", provider: "x", scope: "users.read", wantLabel: "View your profile", wantIcon: "user"},
		{name: "openid", provider: "google", scope: "openid", wantLabel: "Verify your identity", wantIcon: "shield"},
		{name: "email", provider: "google", scope: "email", wantLabel: "View your email address", wantIcon: "mail"},
		{name: "gmail readonly url", provider: "google", scope: "https://www.googleapis.com/auth/gmail.readonly", wantLabel: "Read your Gmail messages", wantIcon: "mail"},
		{name: "gmail send", provider: "google", scope: "gmail.send", wantLabel: "Send email via Gmail", wantIcon: "mail"},
		{name: "gmail modify", provider: "google", scope: "https://www.googleapis.com/auth/gmail.modify", wantLabel: "Read and modify Gmail messages", wantIcon: "mail"},
		{name: "gmail compose", provider: "google", scope: "gmail.compose", wantLabel: "Compose and send Gmail messages", wantIcon: "mail"},
		{name: "gmail full access", provider: "google", scope: "https://mail.google.com/", wantLabel: "Full access to your Gmail (read, send, delete)", wantIcon: "mail"},
		{name: "calendar readonly", provider: "google", scope: "calendar.readonly", wantLabel: "View your Google Calendar", wantIcon: "calendar"},
		{name: "calendar write", provider: "google", scope: "https://www.googleapis.com/auth/calendar.events", wantLabel: "View and edit your Google Calendar", wantIcon: "calendar"},
		{name: "drive readonly", provider: "google", scope: "drive.readonly", wantLabel: "View your Google Drive files", wantIcon: "folder"},
		{name: "drive metadata readonly", provider: "google", scope: "drive.metadata.readonly", wantLabel: "View Google Drive file metadata", wantIcon: "folder"},
		{name: "drive file", provider: "google", scope: "https://www.googleapis.com/auth/drive.file", wantLabel: "Access Google Drive files this app creates or opens", wantIcon: "folder"},
		{name: "tasks readonly", provider: "google", scope: "tasks.readonly", wantLabel: "View your Google Tasks", wantIcon: "check"},
		{name: "tasks write", provider: "google", scope: "https://www.googleapis.com/auth/tasks", wantLabel: "View and manage Google Tasks", wantIcon: "check"},
		{name: "fallback capitalization", provider: "custom", scope: "repo:status_check", wantLabel: "Repo Status Check", wantIcon: "shield"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotLabel, gotIcon := oauthpage.TranslateScope(tc.provider, tc.scope)
			assert.Equal(t, tc.wantLabel, gotLabel)
			assert.Equal(t, tc.wantIcon, gotIcon)
		})
	}
}

func TestWantsHTML(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		accept string
		want   bool
	}{
		{name: "empty", accept: "", want: false},
		{name: "json", accept: "application/json", want: false},
		{name: "wildcard", accept: "*/*", want: false},
		{name: "html", accept: "text/html", want: true},
		{name: "browser accept", accept: "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8", want: true},
		{name: "uppercase html", accept: "TEXT/HTML; charset=utf-8", want: true},
	}

	assert.False(t, oauthpage.WantsHTML(nil))

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(http.MethodGet, "/oauth/start", http.NoBody)
			if tc.accept != "" {
				req.Header.Set("Accept", tc.accept)
			}
			assert.Equal(t, tc.want, oauthpage.WantsHTML(req))
		})
	}
}

func TestWriteStart_DefaultsAndSecurityHeaders(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	rec.Header().Set("Content-Security-Policy-Report-Only", "default-src 'self'")

	oauthpage.WriteStart(rec, 0, oauthpage.StartData{
		Provider:   "google",
		Account:    "work@example.com",
		ActionPath: "/oauth/google/start",
		Scopes:     []string{"calendar.readonly", "  ", "gmail.send", "drive.readonly", "tasks.readonly"},
	})

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "text/html; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	assert.Equal(t, "no-cache", rec.Header().Get("Pragma"))
	assert.Equal(t, "same-origin", rec.Header().Get("Referrer-Policy"))
	assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	assert.Equal(t, "DENY", rec.Header().Get("X-Frame-Options"))
	assert.Empty(t, rec.Header().Get("Content-Security-Policy-Report-Only"))

	csp := rec.Header().Get("Content-Security-Policy")
	m := nonceRE.FindStringSubmatch(csp)
	require.Len(t, m, 2)
	nonce := m[1]
	assert.Contains(t, csp, "default-src 'none'")
	assert.Contains(t, csp, "style-src 'self'")
	assert.Contains(t, csp, "font-src 'self' data:")
	assert.Contains(t, csp, "form-action 'self' https:")
	assert.NotContains(t, csp, "unsafe-inline")

	body := rec.Body.String()
	lowerBody := strings.ToLower(body)
	assert.Equal(t, 0, strings.Count(lowerBody, "</style"))
	assert.Equal(t, 3, strings.Count(lowerBody, "</script"))
	assert.Contains(t, body, `<div id="root"></div>`)
	assert.Contains(t, body, `<link rel="stylesheet" href="/oauth/assets/oauth.css">`)
	assert.Contains(t, body, `<script type="module" src="/oauth/assets/oauth.js" defer></script>`)
	assert.Contains(t, body, `<script nonce="`+nonce+`">`)
	assert.Contains(t, body, `<title>Connect Google — Aerial</title>`)

	state := extractState(t, body)
	assert.Equal(t, "start", state.Variant)
	assert.Equal(t, "Connect Google", state.Heading)
	assert.Equal(t, "Authorize Aerial to connect your Google account.", state.Message)
	assert.Equal(t, "google", state.ProviderKey)
	assert.Equal(t, "Google", state.ProviderLabel)
	assert.Equal(t, "work@example.com", state.Account)
	assert.Equal(t, "/oauth/google/start", state.ActionPath)
	assert.Equal(t, "Continue with Google", state.ButtonLabel)
	assert.False(t, state.ScrubQuery)
	assert.Equal(t, []string{"calendar.readonly", "gmail.send", "drive.readonly", "tasks.readonly"}, state.RawScopes)
	assert.Contains(t, state.ScopeRows, decodedScopeRow{Label: "View your Google Calendar", IconKey: "calendar"})
	assert.Contains(t, state.ScopeRows, decodedScopeRow{Label: "Send email via Gmail", IconKey: "mail"})
}

func TestWriteStart_CombinesXScopes(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	oauthpage.WriteStart(rec, http.StatusOK, oauthpage.StartData{
		Provider: "x",
		Scopes:   []string{"tweet.read", "tweet.write", "dm.read", "dm.write", "users.read", "offline.access"},
	})
	state := extractState(t, rec.Body.String())
	assert.Equal(t, []decodedScopeRow{
		{Label: "Read & post on X", IconKey: "message"},
		{Label: "Read & send direct messages", IconKey: "mail"},
		{Label: "View your profile", IconKey: "user"},
		{Label: "Stay signed in automatically", IconKey: "refresh"},
	}, state.ScopeRows)
}

func TestWriteStart_OmitsDefaultAccountAndInvalidAction(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	oauthpage.WriteStart(rec, http.StatusOK, oauthpage.StartData{
		Provider:    "github",
		Account:     "DEFAULT",
		ActionPath:  "https://evil.example/steal",
		Scopes:      []string{"   "},
		Heading:     "Custom Heading",
		Message:     "Custom Message",
		ButtonLabel: "Custom Button",
	})

	state := extractState(t, rec.Body.String())
	assert.Equal(t, "Custom Heading", state.Heading)
	assert.Equal(t, "Custom Message", state.Message)
	assert.Equal(t, "Custom Button", state.ButtonLabel)
	assert.Empty(t, state.Account)
	assert.Empty(t, state.ActionPath)
	assert.Empty(t, state.ScopeRows)
	assert.Empty(t, state.RawScopes)
	assert.NotContains(t, rec.Body.String(), "evil.example")
}

func TestWriteSuccess_HeadersAndQueryScrubbing(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	oauthpage.WriteSuccess(rec, 0, oauthpage.SuccessData{
		Provider: "github",
		Account:  "personal",
	})

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
	assert.Contains(t, rec.Header().Get("Content-Security-Policy"), "form-action 'none'")

	state := extractState(t, rec.Body.String())
	assert.Equal(t, "success", state.Variant)
	assert.Equal(t, "GitHub Connected", state.Heading)
	assert.Equal(t, "personal", state.Account)
	assert.False(t, state.PopupMode)
	assert.True(t, state.ScrubQuery)
	assert.Empty(t, state.ReturnURL)
}

func TestWriteSuccess_PopupModeAndSafeReturnURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		popupMode   bool
		returnURL   string
		returnLabel string
		wantURL     string
		wantLabel   string
	}{
		{
			name:      "discord root deep link",
			returnURL: "discord://",
			wantURL:   "discord://",
			wantLabel: "Return to Discord",
		},
		{
			name:        "discord channel deep link with custom label",
			returnURL:   "discord://discord.com/channels/123456789012345678/987654321098765432",
			returnLabel: "Back to #aerial-dev",
			wantURL:     "discord://discord.com/channels/123456789012345678/987654321098765432",
			wantLabel:   "Back to #aerial-dev",
		},
		{
			name:      "same origin path",
			returnURL: "/setup?step=done",
			wantURL:   "/setup?step=done",
			wantLabel: "Return to Aerial",
		},
		{
			name:        "relative parent path",
			returnURL:   "../../?step=3&github_installed=1&installation_id=98765",
			returnLabel: "Return to Setup Wizard",
			wantURL:     "../../?step=3&github_installed=1&installation_id=98765",
			wantLabel:   "Return to Setup Wizard",
		},
		{
			name:      "popup mode",
			popupMode: true,
		},
		{
			name:      "rejects javascript scheme",
			returnURL: "javascript:alert(1)",
		},
		{
			name:      "rejects external https",
			returnURL: "https://evil.example/phish",
		},
		{
			name:      "rejects protocol relative",
			returnURL: "//evil.example/phish",
		},
		{
			name:      "rejects leading backslash",
			returnURL: `/\evil.example/phish`,
		},
		{
			name:      "rejects malformed discord path",
			returnURL: "discord://discord.com/channels/123/456",
		},
		{
			name:      "rejects crlf in path",
			returnURL: "/setup\r\nX-Injected: 1",
		},
		{
			name:      "rejects whitespace in url",
			returnURL: "/setup bad",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			oauthpage.WriteSuccess(rec, http.StatusOK, oauthpage.SuccessData{
				Provider:    "x",
				Account:     "aerial",
				PopupMode:   tc.popupMode,
				ReturnURL:   tc.returnURL,
				ReturnLabel: tc.returnLabel,
			})

			body := rec.Body.String()
			assert.NotContains(t, body, "#ZgotmplZ")
			state := extractState(t, body)
			assert.Equal(t, tc.popupMode, state.PopupMode)
			assert.Equal(t, tc.wantURL, state.ReturnURL)
			assert.Equal(t, tc.wantLabel, state.ReturnLabel)
		})
	}
}

func TestWriteError_TryAgainURLValidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		tryAgainURL string
		wantURL     string
	}{
		{name: "valid relative", tryAgainURL: "/oauth/google/start", wantURL: "/oauth/google/start"},
		{name: "valid relative with query", tryAgainURL: "/oauth/google/start?account=work", wantURL: "/oauth/google/start?account=work"},
		{name: "empty", tryAgainURL: "", wantURL: ""},
		{name: "protocol relative", tryAgainURL: "//evil.example/phish", wantURL: ""},
		{name: "external https", tryAgainURL: "https://evil.example/phish", wantURL: ""},
		{name: "javascript scheme", tryAgainURL: "javascript:alert(1)", wantURL: ""},
		{name: "crlf injection", tryAgainURL: "/ok\r\nLocation: https://evil.example", wantURL: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			oauthpage.WriteError(rec, 0, oauthpage.ErrorData{
				Message:     "state mismatch",
				TryAgainURL: tc.tryAgainURL,
			})

			assert.Equal(t, http.StatusBadRequest, rec.Code)
			assert.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
			assert.Contains(t, rec.Header().Get("Content-Security-Policy"), "form-action 'none'")
			state := extractState(t, rec.Body.String())
			assert.Equal(t, "error", state.Variant)
			assert.Equal(t, "Authorization Failed", state.Heading)
			assert.Equal(t, "state mismatch", state.Message)
			assert.True(t, state.ScrubQuery)
			assert.Equal(t, tc.wantURL, state.TryAgainURL)
		})
	}
}

func TestWriteError_DefaultMessageAndXSSAutoEscaping(t *testing.T) {
	t.Parallel()

	payload := `<script>alert("xss")</script>`
	rec := httptest.NewRecorder()
	oauthpage.WriteError(rec, http.StatusForbidden, oauthpage.ErrorData{
		Account: payload,
		Heading: payload,
		Message: "",
	})

	assert.Equal(t, http.StatusForbidden, rec.Code)
	body := rec.Body.String()
	assert.NotContains(t, body, payload)
	assert.Contains(t, body, `&lt;script&gt;alert(&#34;xss&#34;)&lt;/script&gt;`)
	assert.Contains(t, body, `\u003c/script\u003e`)

	state := extractState(t, body)
	assert.Equal(t, payload, state.Account)
	assert.Equal(t, payload, state.Heading)
	assert.Equal(t, "Something went wrong while completing authorization. Please try again.", state.Message)
}

func TestWriteStart_UniqueNoncesPerRequest(t *testing.T) {
	t.Parallel()

	rec1 := httptest.NewRecorder()
	rec2 := httptest.NewRecorder()
	oauthpage.WriteStart(rec1, http.StatusOK, oauthpage.StartData{Provider: "google"})
	oauthpage.WriteStart(rec2, http.StatusOK, oauthpage.StartData{Provider: "google"})

	m1 := nonceRE.FindStringSubmatch(rec1.Header().Get("Content-Security-Policy"))
	m2 := nonceRE.FindStringSubmatch(rec2.Header().Get("Content-Security-Policy"))
	require.Len(t, m1, 2)
	require.Len(t, m2, 2)
	assert.NotEqual(t, m1[1], m2[1])
}

func TestAssetBasePathResolution(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		basePath string
		wantBase string
	}{
		{name: "custom path", basePath: "/setup/oauth/assets", wantBase: "/setup/oauth/assets"},
		{name: "trims trailing slash", basePath: "/setup/oauth/assets/", wantBase: "/setup/oauth/assets"},
		{name: "root slash defaults", basePath: "/", wantBase: "/oauth/assets"},
		{name: "rejects external url", basePath: "https://evil.example/assets", wantBase: "/oauth/assets"},
		{name: "rejects protocol relative", basePath: "//evil.example/assets", wantBase: "/oauth/assets"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			oauthpage.WriteStart(rec, http.StatusOK, oauthpage.StartData{
				Provider:      "google",
				AssetBasePath: tc.basePath,
			})
			body := rec.Body.String()
			assert.Contains(t, body, `<link rel="stylesheet" href="`+tc.wantBase+`/oauth.css">`)
			assert.Contains(t, body, `<script type="module" src="`+tc.wantBase+`/oauth.js" defer></script>`)
		})
	}
}

func TestResolveAssetsDir(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		dir  string
		want string
	}{
		{name: "empty defaults", dir: "", want: oauthpage.DefaultAssetsDir},
		{name: "whitespace defaults", dir: "   \t ", want: oauthpage.DefaultAssetsDir},
		{name: "explicit dir preserved", dir: "/custom/oauth-assets", want: "/custom/oauth-assets"},
		{name: "trims surrounding whitespace", dir: "  /custom/oauth-assets  ", want: "/custom/oauth-assets"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, oauthpage.ResolveAssetsDir(tc.dir))
		})
	}
}

func TestAssetHandler(t *testing.T) {
	t.Parallel()

	parentDir := t.TempDir()
	dir := filepath.Join(parentDir, "assets")
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "sub"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(parentDir, "secret.txt"), []byte("secret"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "oauth.css"), []byte(":root{--ae-canvas:#181825}"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "oauth.js"), []byte("console.log('oauth');"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>not served</html>"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "sub", "oauth.css"), []byte("body{}"), 0o600))
	handler := oauthpage.AssetHandler(dir)

	serveCases := []struct {
		name     string
		path     string
		wantType string
		wantBody string
	}{
		{name: "serves oauth.css", path: "/oauth.css", wantType: "text/css; charset=utf-8", wantBody: ":root{--ae-canvas:#181825}"},
		{name: "serves oauth.js", path: "/oauth.js", wantType: "text/javascript; charset=utf-8", wantBody: "console.log('oauth');"},
	}
	for _, tc := range serveCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, http.NoBody))
			assert.Equal(t, http.StatusOK, rec.Code)
			assert.Equal(t, tc.wantType, rec.Header().Get("Content-Type"))
			assert.Equal(t, "no-cache, must-revalidate", rec.Header().Get("Cache-Control"))
			assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
			assert.Equal(t, tc.wantBody, rec.Body.String())
		})
	}

	t.Run("head omits body", func(t *testing.T) {
		t.Parallel()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodHead, "/oauth.css", http.NoBody))
		assert.Equal(t, http.StatusOK, rec.Code)
		assert.Equal(t, "text/css; charset=utf-8", rec.Header().Get("Content-Type"))
		assert.Empty(t, rec.Body.String())
	})

	t.Run("rejects non-get method", func(t *testing.T) {
		t.Parallel()
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/oauth.css", http.NoBody))
		assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)
		assert.Equal(t, "GET, HEAD", rec.Header().Get("Allow"))
	})

	notFoundCases := []struct {
		name string
		path string
	}{
		{name: "unknown file", path: "/index.html"},
		{name: "path traversal", path: "/../secret.txt"},
		{name: "nested path", path: "/sub/oauth.css"},
		{name: "empty path", path: "/"},
	}
	for _, tc := range notFoundCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, http.NoBody))
			assert.Equal(t, http.StatusNotFound, rec.Code)
		})
	}

	t.Run("missing file returns 404", func(t *testing.T) {
		t.Parallel()
		emptyHandler := oauthpage.AssetHandler(t.TempDir())
		rec := httptest.NewRecorder()
		emptyHandler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/oauth.css", http.NoBody))
		assert.Equal(t, http.StatusNotFound, rec.Code)
	})

	t.Run("unreadable directory entry returns 500", func(t *testing.T) {
		t.Parallel()
		badDir := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(badDir, "oauth.css"), 0o700))
		badHandler := oauthpage.AssetHandler(badDir)
		rec := httptest.NewRecorder()
		badHandler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/oauth.css", http.NoBody))
		assert.Equal(t, http.StatusInternalServerError, rec.Code)
	})
}

func TestWriteStart_CanonicalThemeInitAndNoStaticTheme(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	oauthpage.WriteStart(rec, http.StatusOK, oauthpage.StartData{Provider: "google"})
	body := rec.Body.String()

	assert.Contains(t, body, `<html lang="en">`)
	assert.NotContains(t, body, `<html lang="en" data-theme=`)

	m := nonceRE.FindStringSubmatch(rec.Header().Get("Content-Security-Policy"))
	require.Len(t, m, 2)
	assert.Contains(t, body, `<script nonce="`+m[1]+`">`)

	autoIdx := strings.Index(body, `aerial-theme-mode`)
	cookieIdx := strings.Index(body, `document.cookie`)
	storeIdx := strings.Index(body, `'aerial-theme'`)
	legacyIdx := strings.Index(body, `'aerial-setup-theme'`)
	osIdx := strings.LastIndex(body, `prefers-color-scheme`)
	assert.Greater(t, autoIdx, 0)
	assert.Less(t, autoIdx, cookieIdx)
	assert.Less(t, cookieIdx, storeIdx)
	assert.Less(t, storeIdx, legacyIdx)
	assert.Less(t, legacyIdx, osIdx)
	assert.Contains(t, body, `meta[name="theme-color"]`)
}
