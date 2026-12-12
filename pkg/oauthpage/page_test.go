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
		Scopes:     []string{"calendar.readonly", "  ", "gmail.send"},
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
	assert.Contains(t, body, "Connect Google")
	assert.Contains(t, body, "work@example.com")
	assert.Contains(t, body, `method="POST" action="/oauth/google/start"`)
	assert.Contains(t, body, "calendar.readonly")
	assert.Contains(t, body, "gmail.send")
	assert.Contains(t, body, "Continue with Google")
	assert.Contains(t, body, "OAuth 2.0 PKCE")
	assert.NotContains(t, body, "history.replaceState")
	assert.Equal(t, 1, strings.Count(body, `id="aerial-mark-grad"`))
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

func TestWriteSuccess_HeadersAndQueryScrubbing(t *testing.T) {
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
	assert.Contains(t, body, "Close Window")
	assert.Contains(t, body, "history.replaceState")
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
