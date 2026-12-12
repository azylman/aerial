package oauthpage_test

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/oauthpage"
	"github.com/azylman/aerial/web/theme"
)

var nonceRE = regexp.MustCompile(`script-src 'nonce-([A-Za-z0-9+/=_-]+)'`)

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
	assert.Equal(t, "no-referrer", rec.Header().Get("Referrer-Policy"))
	assert.Equal(t, "nosniff", rec.Header().Get("X-Content-Type-Options"))
	assert.Equal(t, "DENY", rec.Header().Get("X-Frame-Options"))
	assert.Empty(t, rec.Header().Get("Content-Security-Policy-Report-Only"))

	csp := rec.Header().Get("Content-Security-Policy")
	m := nonceRE.FindStringSubmatch(csp)
	require.Len(t, m, 2)
	nonce := m[1]
	assert.Contains(t, csp, "default-src 'none'")
	assert.Contains(t, csp, "style-src 'nonce-"+nonce+"'")
	assert.Contains(t, csp, "form-action 'self' https:")
	assert.NotContains(t, csp, "unsafe-inline")

	body := rec.Body.String()
	assert.Contains(t, body, `nonce="`+nonce+`"`)
	assert.NotContains(t, body, `style="`)
	assert.NotContains(t, body, `class="topbar"`)
	assert.Contains(t, body, `class="pair-mark"`)
	assert.Contains(t, body, "Connect Google")
	assert.Contains(t, body, "work@example.com")
	assert.Contains(t, body, `method="POST" action="/oauth/google/start"`)
	assert.Contains(t, body, "View your Google Calendar")
	assert.Contains(t, body, "Send email via Gmail")
	assert.Contains(t, body, "<summary>Technical details</summary>")
	assert.Contains(t, body, "calendar.readonly")
	assert.Contains(t, body, "gmail.send")
	assert.Contains(t, body, "Continue with Google")
	assert.NotContains(t, body, "OAuth 2.0 PKCE")
	assert.NotContains(t, body, "history.replaceState")
	assert.Contains(t, body, "prefers-reduced-motion: reduce")
	assert.Contains(t, body, `--ae-font-sans: "SF Pro Display", "SF Pro Text"`)
	assert.Contains(t, body, "font-optical-sizing: auto;")
	assert.Contains(t, body, "--ae-hairline: rgb(255 255 255 / 0.10);")
	assert.Contains(t, body, "--ae-hairline: rgb(15 23 42 / 0.10);")
	assert.Contains(t, body, "--ae-card-highlight: inset 0 1px 0 rgb(255 255 255 / 0.08);")
	assert.Contains(t, body, "border: 0.5px solid var(--ae-hairline);")
	assert.Contains(t, body, "transform: scale(0.98);")
	assert.Contains(t, body, ".btn-secondary")
	assert.Contains(t, body, `stroke-width="1.75"`)
	assert.NotContains(t, body, `stroke-width="2"`)
	assert.NotContains(t, body, `stroke-width="2.4"`)
	assert.NotContains(t, body, `stroke-width="1.8"`)
	assert.Equal(t, 1, strings.Count(body, `id="aerial-mark-grad"`))
}

func TestWriteStart_CombinesXScopes(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	oauthpage.WriteStart(rec, http.StatusOK, oauthpage.StartData{
		Provider: "x",
		Scopes:   []string{"tweet.read", "tweet.write", "dm.read", "dm.write", "users.read", "offline.access"},
	})
	body := rec.Body.String()
	assert.Contains(t, body, "Read &amp; post on X")
	assert.Contains(t, body, "Read &amp; send direct messages")
	assert.Contains(t, body, "View your profile")
	assert.Contains(t, body, "Stay signed in automatically")
	assert.NotContains(t, body, `style="`)
}

func TestWriteStart_ProviderMarks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		provider string
		wantSVG  string
	}{
		{provider: "x", wantSVG: `M18.244 2.25h3.308`},
		{provider: "twitter", wantSVG: `M18.244 2.25h3.308`},
		{provider: "google", wantSVG: `M21.35 11.1h-9.18`},
		{provider: "github", wantSVG: `M12 2C6.477 2 2 6.484`},
		{provider: "discord", wantSVG: `M20.317 4.37a19.79`},
		{provider: "bluesky", wantSVG: `M5.202 3.857C7.954`},
		{provider: "openai", wantSVG: `M20.66 7a5 5 0 0 1-4.33`},
		{provider: "anthropic", wantSVG: `M14.3 4h2.9l5.3 16h-3`},
		{provider: "stripe", wantSVG: `M13.98 10.64c0-.88`},
		{provider: "custom-app", wantSVG: `>C</text>`},
	}

	for _, tc := range tests {
		t.Run(tc.provider, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			oauthpage.WriteStart(rec, http.StatusOK, oauthpage.StartData{
				Provider: tc.provider,
			})
			body := rec.Body.String()
			assert.Contains(t, body, `class="pair-mark"`)
			assert.Contains(t, body, tc.wantSVG)
		})
	}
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

	body := rec.Body.String()
	assert.Contains(t, body, "Custom Heading")
	assert.Contains(t, body, "Custom Message")
	assert.Contains(t, body, "Custom Button")
	assert.NotContains(t, body, `class="account-pill"`)
	assert.NotContains(t, body, `class="scopes"`)
	assert.NotContains(t, body, "evil.example")
}

func TestWriteSuccess_HeadersQueryScrubbingAndNoDeadCloseButton(t *testing.T) {
	t.Parallel()

	rec := httptest.NewRecorder()
	oauthpage.WriteSuccess(rec, 0, oauthpage.SuccessData{
		Provider: "github",
		Account:  "personal",
	})

	assert.Equal(t, http.StatusOK, rec.Code)
	csp := rec.Header().Get("Content-Security-Policy")
	assert.Contains(t, csp, "form-action 'none'")

	body := rec.Body.String()
	assert.Contains(t, body, "GitHub Connected")
	assert.Contains(t, body, "personal")
	assert.NotContains(t, body, "Close Window")
	assert.NotContains(t, body, "ae-close-btn")
	assert.Contains(t, body, "history.replaceState")
	assert.Contains(t, body, "BroadcastChannel('aerial-oauth')")
	assert.Contains(t, body, "var popupMode = false;")
	assert.Contains(t, body, `class="check-path"`)
	assert.Contains(t, body, "border-radius: 16px;")
	assert.Contains(t, body, "box-shadow: inset 0 1px 0 rgb(255 255 255 / 0.14);")
	assert.Contains(t, body, `stroke-width="1.75"`)
	assert.NotContains(t, body, `stroke-width="2.4"`)
	assert.NotContains(t, body, `style="`)
}

func TestWriteSuccess_PopupModeAndSafeReturnURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		popupMode   bool
		returnURL   string
		returnLabel string
		wantHref    string
		wantLabel   string
	}{
		{
			name:      "discord root deep link",
			returnURL: "discord://",
			wantHref:  `href="discord://"`,
			wantLabel: "Return to Discord",
		},
		{
			name:        "discord channel deep link with custom label",
			returnURL:   "discord://discord.com/channels/123456789012345678/987654321098765432",
			returnLabel: "Back to #aerial-dev",
			wantHref:    `href="discord://discord.com/channels/123456789012345678/987654321098765432"`,
			wantLabel:   "Back to #aerial-dev",
		},
		{
			name:      "same origin path",
			returnURL: "/setup?step=done",
			wantHref:  `href="/setup?step=done"`,
			wantLabel: "Return to Aerial",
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
			if tc.popupMode {
				assert.Contains(t, body, "var popupMode = true;")
				assert.Contains(t, body, "Closing this window automatically...")
			} else {
				assert.Contains(t, body, "var popupMode = false;")
			}
			if tc.wantHref != "" {
				assert.Contains(t, body, tc.wantHref)
				assert.Contains(t, body, tc.wantLabel)
			} else {
				assert.NotContains(t, body, `class="btn btn-primary"`)
			}
		})
	}
}

func TestWriteError_TryAgainURLValidation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		tryAgainURL string
		wantLink    bool
	}{
		{name: "valid relative", tryAgainURL: "/oauth/google/start", wantLink: true},
		{name: "valid relative with query", tryAgainURL: "/oauth/google/start?account=work", wantLink: true},
		{name: "empty", tryAgainURL: "", wantLink: false},
		{name: "protocol relative", tryAgainURL: "//evil.example/phish", wantLink: false},
		{name: "external https", tryAgainURL: "https://evil.example/phish", wantLink: false},
		{name: "javascript scheme", tryAgainURL: "javascript:alert(1)", wantLink: false},
		{name: "crlf injection", tryAgainURL: "/ok\r\nLocation: https://evil.example", wantLink: false},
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
			assert.Contains(t, rec.Header().Get("Content-Security-Policy"), "form-action 'none'")
			body := rec.Body.String()
			assert.Contains(t, body, "Authorization Failed")
			assert.Contains(t, body, "state mismatch")
			assert.Contains(t, body, "history.replaceState")
			assert.Contains(t, body, `stroke-width="1.75"`)
			assert.NotContains(t, body, `stroke-width="2"`)
			assert.NotContains(t, body, `style="`)
			if tc.wantLink {
				assert.Contains(t, body, "Try Again")
			} else {
				assert.NotContains(t, body, "Try Again")
			}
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
	assert.Contains(t, body, "Something went wrong while completing authorization.")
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
