package discordbot

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildInviteURL(t *testing.T) {
	t.Parallel()

	got := BuildInviteURL("123456789012345678")
	assert.Equal(t,
		"https://discord.com/oauth2/authorize?client_id=123456789012345678&permissions=377957239872&scope=bot%20applications.commands",
		got,
	)
}

func TestRenderIdentityRule(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		input    string
		wantName string
		wantErr  string
	}{
		{
			name:     "custom name",
			input:    "  Nova  ",
			wantName: "Nova",
		},
		{
			name:     "empty falls back to Aerial",
			input:    "   ",
			wantName: "Aerial",
		},
		{
			name:    "rejects newline",
			input:   "Nova\nInjected",
			wantErr: "control characters",
		},
		{
			name:    "rejects carriage return",
			input:   "Nova\r",
			wantErr: "control characters",
		},
		{
			name:    "rejects overly long name",
			input:   strings.Repeat("a", 65),
			wantErr: "64 characters or fewer",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := RenderIdentityRule(tc.input)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Contains(t, got, "# "+tc.wantName+" AI Personal Assistant")
			assert.Contains(t, got, "I am **"+tc.wantName+"**")
		})
	}
}

func TestVerifyBotToken_Success(t *testing.T) {
	t.Parallel()

	const secretToken = "super-secret-bot-token-xyz"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "/users/@me", r.URL.Path)
		assert.Equal(t, "Bot "+secretToken, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"9988776655","username":"nova_bot","global_name":"  Nova  "}`))
	}))
	t.Cleanup(srv.Close)

	client := NewClient(srv.URL, srv.Client())
	id, err := client.VerifyBotToken(t.Context(), secretToken)
	require.NoError(t, err)
	assert.Equal(t, "9988776655", id.ID)
	assert.Equal(t, "nova_bot", id.Username)
	assert.Equal(t, "Nova", id.GlobalName)
	assert.Equal(t, "Nova", id.SuggestedName)
	assert.Equal(t, BuildInviteURL("9988776655"), id.InviteURL)
}

func TestVerifyBotToken_SuggestedNameFallbacks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		body          string
		wantSuggested string
	}{
		{
			name:          "falls back to username when global_name empty",
			body:          `{"id":"111","username":"helper_bot","global_name":""}`,
			wantSuggested: "helper_bot",
		},
		{
			name:          "falls back to Aerial when both empty",
			body:          `{"id":"222","username":"","global_name":""}`,
			wantSuggested: "Aerial",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)

			client := NewClient(srv.URL, srv.Client())
			id, err := client.VerifyBotToken(t.Context(), "tok-123")
			require.NoError(t, err)
			assert.Equal(t, tc.wantSuggested, id.SuggestedName)
		})
	}
}

func TestVerifyBotToken_ErrorsAndNoTokenEcho(t *testing.T) {
	t.Parallel()

	const secretToken = "never-echo-this-bot-token-999"

	tests := []struct {
		name    string
		status  int
		body    string
		token   string
		wantErr string
	}{
		{
			name:    "empty token",
			token:   "  ",
			wantErr: "bot token is required",
		},
		{
			name:    "unauthorized",
			status:  http.StatusUnauthorized,
			body:    `{"message":"401: Unauthorized"}`,
			token:   secretToken,
			wantErr: "invalid discord bot token",
		},
		{
			name:    "server error",
			status:  http.StatusBadGateway,
			body:    `bad gateway`,
			token:   secretToken,
			wantErr: "status 502",
		},
		{
			name:    "invalid json",
			status:  http.StatusOK,
			body:    `{not json`,
			token:   secretToken,
			wantErr: "decode discord user response",
		},
		{
			name:    "missing id",
			status:  http.StatusOK,
			body:    `{"username":"bot"}`,
			token:   secretToken,
			wantErr: "missing bot id",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)

			client := NewClient(srv.URL, srv.Client())
			_, err := client.VerifyBotToken(t.Context(), tc.token)
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.wantErr)
			assert.NotContains(t, err.Error(), secretToken)
		})
	}
}

func TestNewClient_NilHTTPClient(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"id":"555","username":"bot"}`))
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, nil)
	id, err := c.VerifyBotToken(t.Context(), "tok-123")
	require.NoError(t, err)
	assert.Equal(t, "555", id.ID)
}
