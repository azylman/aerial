package infisical

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/sanitizer"
)

func TestNewClient_Validation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		baseURL string
		token   string
		wantErr string
	}{
		{name: "empty baseURL", baseURL: "", token: "tok-valid-123456", wantErr: "baseURL is required"},
		{name: "invalid baseURL", baseURL: "://bad", token: "tok-valid-123456", wantErr: "invalid baseURL"},
		{name: "missing host", baseURL: "/relative/only", token: "tok-valid-123456", wantErr: "invalid baseURL"},
		{name: "empty token", baseURL: "http://infisical.local:8080", token: "   ", wantErr: "token is required"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, err := NewClient(tc.baseURL, tc.token, nil)
			assert.Nil(t, c)
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestNewClient_DefaultHTTPClient(t *testing.T) {
	t.Parallel()
	c, err := NewClient("http://infisical.local:8080/", "infisical-test-token-9999", nil)
	require.NoError(t, err)
	assert.Equal(t, "http://infisical.local:8080", c.baseURL)
	assert.NotNil(t, c.httpClient)
	assert.Equal(t, "[REDACTED]", sanitizer.SanitizeString("infisical-test-token-9999"))
}

func TestResolveProjectID_EnvelopeAndArray(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		response string
		slug     string
		wantID   string
	}{
		{
			name:     "projects envelope by slug",
			response: `{"projects":[{"id":"proj-123","slug":"aerial","name":"Aerial"}]}`,
			slug:     "aerial",
			wantID:   "proj-123",
		},
		{
			name:     "array response by alt _id and name",
			response: `[{"_id":"proj-alt-456","slug":"other","name":"homelab"}]`,
			slug:     "homelab",
			wantID:   "proj-alt-456",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/api/v1/projects", r.URL.Path)
				assert.Equal(t, "Bearer test-bearer-token", r.Header.Get("Authorization"))
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.response))
			}))
			t.Cleanup(srv.Close)

			c, err := NewClient(srv.URL, "test-bearer-token", srv.Client())
			require.NoError(t, err)

			id, err := c.ResolveProjectID(t.Context(), tc.slug)
			require.NoError(t, err)
			assert.Equal(t, tc.wantID, id)
		})
	}
}

func TestResolveProjectID_Errors(t *testing.T) {
	t.Parallel()

	t.Run("empty slug", func(t *testing.T) {
		t.Parallel()
		c, err := NewClient("http://infisical.local:8080", "tok-abc-1234", nil)
		require.NoError(t, err)
		_, err = c.ResolveProjectID(t.Context(), "  ")
		require.ErrorContains(t, err, "projectSlug is required")
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"projects":[{"id":"proj-1","slug":"other"}]}`))
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "tok-abc-1234", srv.Client())
		require.NoError(t, err)
		_, err = c.ResolveProjectID(t.Context(), "missing-slug")
		require.ErrorIs(t, err, ErrProjectNotFound)
	})

	t.Run("non-2xx status", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "tok-abc-1234", srv.Client())
		require.NoError(t, err)
		_, err = c.ResolveProjectID(t.Context(), "aerial")
		require.ErrorContains(t, err, "status 500")
	})

	t.Run("invalid json payloads", func(t *testing.T) {
		t.Parallel()
		for _, body := range []string{`{not-json`, `[{not-json]`} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(body))
			}))
			t.Cleanup(srv.Close)

			c, err := NewClient(srv.URL, "tok-abc-1234", srv.Client())
			require.NoError(t, err)
			_, err = c.ResolveProjectID(t.Context(), "aerial")
			require.ErrorContains(t, err, "decode projects response")
		}
	})

	t.Run("empty body returns not found", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "tok-abc-1234", srv.Client())
		require.NoError(t, err)
		_, err = c.ResolveProjectID(t.Context(), "aerial")
		require.ErrorIs(t, err, ErrProjectNotFound)
	})

	t.Run("canceled context", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "tok-abc-1234", srv.Client())
		require.NoError(t, err)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err = c.ResolveProjectID(ctx, "aerial")
		require.Error(t, err)
	})
}

func TestUpsertSecret_PatchSuccess(t *testing.T) {
	t.Parallel()

	var patchCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPatch, r.Method)
		assert.Equal(t, "/api/v3/secrets/raw/DISCORD_BOT_TOKEN", r.URL.Path)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		var payload upsertSecretPayload
		assert.NoError(t, json.Unmarshal(body, &payload))
		assert.Equal(t, "proj-1", payload.WorkspaceID)
		assert.Equal(t, "default", payload.Environment)
		assert.Equal(t, "/", payload.SecretPath)
		assert.Equal(t, "super-secret-value-xyz", payload.SecretValue)
		patchCalls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	c, err := NewClient(srv.URL, "tok-upsert-1", srv.Client())
	require.NoError(t, err)

	err = c.UpsertSecret(t.Context(), "proj-1", "default", "DISCORD_BOT_TOKEN", "super-secret-value-xyz")
	require.NoError(t, err)
	assert.Equal(t, int32(1), patchCalls.Load())
	assert.Equal(t, "[REDACTED]", sanitizer.SanitizeString("super-secret-value-xyz"))
}

func TestUpsertSecret_FallbackToPostOn404(t *testing.T) {
	t.Parallel()

	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		if r.Method == http.MethodPatch {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusCreated)
	}))
	t.Cleanup(srv.Close)

	c, err := NewClient(srv.URL, "tok-upsert-2", srv.Client())
	require.NoError(t, err)

	err = c.UpsertSecret(t.Context(), "proj-1", "default", "NEW_KEY", "new-secret-value-abc")
	require.NoError(t, err)
	assert.Equal(t, []string{http.MethodPatch, http.MethodPost}, methods)
}

func TestUpsertSecret_Errors(t *testing.T) {
	t.Parallel()

	t.Run("missing fields", func(t *testing.T) {
		t.Parallel()
		c, err := NewClient("http://infisical.local:8080", "tok-upsert-3", nil)
		require.NoError(t, err)
		err = c.UpsertSecret(t.Context(), "", "default", "KEY", "val")
		require.ErrorContains(t, err, "required")
	})

	t.Run("patch non-404 error", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "tok-upsert-4", srv.Client())
		require.NoError(t, err)
		err = c.UpsertSecret(t.Context(), "proj-1", "default", "KEY", "val-secret-403")
		require.ErrorContains(t, err, "status 403")
		assert.NotContains(t, err.Error(), "val-secret-403")
	})

	t.Run("post fallback error", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPatch {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusInternalServerError)
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "tok-upsert-5", srv.Client())
		require.NoError(t, err)
		err = c.UpsertSecret(t.Context(), "proj-1", "default", "KEY", "val-secret-500")
		require.ErrorContains(t, err, "status 500")
		assert.NotContains(t, err.Error(), "val-secret-500")
	})

	t.Run("canceled context on patch", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "tok-upsert-6", srv.Client())
		require.NoError(t, err)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		err = c.UpsertSecret(ctx, "proj-1", "default", "KEY", "val-secret-cancel")
		require.Error(t, err)
	})

	t.Run("canceled context on post fallback", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(t.Context())
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPatch {
				cancel()
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "tok-upsert-7", srv.Client())
		require.NoError(t, err)
		err = c.UpsertSecret(ctx, "proj-1", "default", "KEY", "val-secret-cancel-post")
		require.Error(t, err)
	})
}

func TestSecretExists(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		statusCode int
		wantExists bool
		wantErr    string
	}{
		{name: "exists", statusCode: http.StatusOK, wantExists: true},
		{name: "not found", statusCode: http.StatusNotFound, wantExists: false},
		{name: "server error", statusCode: http.StatusBadGateway, wantExists: false, wantErr: "status 502"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/api/v3/secrets/raw/MY_SECRET", r.URL.Path)
				assert.Equal(t, "proj-1", r.URL.Query().Get("workspaceId"))
				assert.Equal(t, "default", r.URL.Query().Get("environment"))
				assert.Equal(t, "/", r.URL.Query().Get("secretPath"))
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(`{"secret":{"secretValue":"never-returned"}}`))
			}))
			t.Cleanup(srv.Close)

			c, err := NewClient(srv.URL, "tok-exists-1", srv.Client())
			require.NoError(t, err)

			exists, err := c.SecretExists(t.Context(), "proj-1", "default", "MY_SECRET")
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				assert.False(t, exists)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantExists, exists)
		})
	}
}

func TestSecretExists_Validation(t *testing.T) {
	t.Parallel()
	c, err := NewClient("http://infisical.local:8080", "tok-exists-2", nil)
	require.NoError(t, err)
	exists, err := c.SecretExists(t.Context(), "proj-1", "", "KEY")
	assert.False(t, exists)
	require.ErrorContains(t, err, "required")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	exists, err = c.SecretExists(ctx, "proj-1", "default", "KEY")
	assert.False(t, exists)
	require.Error(t, err)
}

func TestClient_TruncatedResponseBody(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Length", "100")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	c, err := NewClient(srv.URL, "tok-trunc-1", srv.Client())
	require.NoError(t, err)

	_, err = c.ResolveProjectID(t.Context(), "aerial")
	require.ErrorContains(t, err, "read projects response")

	_, err = c.SecretExists(t.Context(), "proj-1", "default", "KEY")
	require.ErrorContains(t, err, "check secret")

	_, _, err = c.GetSecret(t.Context(), "proj-1", "default", "KEY")
	require.ErrorContains(t, err, "read secret")

	_, err = c.ListSecretKeys(t.Context(), "proj-1", "default")
	require.ErrorContains(t, err, "read secret keys response")
}

func TestGetSecret(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		statusCode int
		body       string
		wantVal    string
		wantFound  bool
		wantErr    string
	}{
		{
			name:       "nested secret envelope",
			statusCode: http.StatusOK,
			body:       `{"secret":{"secretValue":"  bot-secret-nested-999  "}}`,
			wantVal:    "bot-secret-nested-999",
			wantFound:  true,
		},
		{
			name:       "flat secret value",
			statusCode: http.StatusOK,
			body:       `{"secretValue":"bot-secret-flat-888"}`,
			wantVal:    "bot-secret-flat-888",
			wantFound:  true,
		},
		{
			name:       "empty secret value treated as not found",
			statusCode: http.StatusOK,
			body:       `{"secret":{"secretValue":"   "}}`,
			wantVal:    "",
			wantFound:  false,
		},
		{
			name:       "not found",
			statusCode: http.StatusNotFound,
			body:       `{"message":"not found"}`,
			wantVal:    "",
			wantFound:  false,
		},
		{
			name:       "server error",
			statusCode: http.StatusBadGateway,
			body:       `{"message":"upstream down"}`,
			wantErr:    "status 502",
		},
		{
			name:       "invalid json",
			statusCode: http.StatusOK,
			body:       `{not-json`,
			wantErr:    "decode secret",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/api/v3/secrets/raw/DISCORD_BOT_TOKEN", r.URL.Path)
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)

			c, err := NewClient(srv.URL, "tok-get-1", srv.Client())
			require.NoError(t, err)

			val, found, err := c.GetSecret(t.Context(), "proj-1", "default", "DISCORD_BOT_TOKEN")
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				assert.False(t, found)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantFound, found)
			assert.Equal(t, tc.wantVal, val)
			if tc.wantVal != "" {
				assert.Equal(t, "[REDACTED]", sanitizer.SanitizeString(tc.wantVal))
			}
		})
	}
}

func TestGetSecret_Validation(t *testing.T) {
	t.Parallel()
	c, err := NewClient("http://infisical.local:8080", "tok-get-2", nil)
	require.NoError(t, err)

	_, found, err := c.GetSecret(t.Context(), "proj-1", "", "KEY")
	assert.False(t, found)
	require.ErrorContains(t, err, "required")
}

func TestListSecretKeys(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		statusCode int
		body       string
		wantKeys   []string
		wantErr    string
	}{
		{
			name:       "lists non-empty key names only",
			statusCode: http.StatusOK,
			body:       `{"secrets":[{"secretKey":"BSKY_MAIN_APP_PASSWORD","secretValue":"never-returned"},{"secretKey":"  "},{"secretKey":"TWILIO_AUTH_TOKEN","secretValue":"also-ignored"}]}`,
			wantKeys:   []string{"BSKY_MAIN_APP_PASSWORD", "TWILIO_AUTH_TOKEN"},
		},
		{
			name:       "empty secrets array",
			statusCode: http.StatusOK,
			body:       `{"secrets":[]}`,
			wantKeys:   []string{},
		},
		{
			name:       "server error",
			statusCode: http.StatusBadGateway,
			body:       `{"message":"upstream down"}`,
			wantErr:    "status 502",
		},
		{
			name:       "invalid json",
			statusCode: http.StatusOK,
			body:       `{bad-json`,
			wantErr:    "decode secret keys",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/api/v3/secrets/raw", r.URL.Path)
				assert.Equal(t, "proj-1", r.URL.Query().Get("workspaceId"))
				assert.Equal(t, "default", r.URL.Query().Get("environment"))
				assert.Equal(t, "/", r.URL.Query().Get("secretPath"))
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)

			c, err := NewClient(srv.URL, "tok-list-1", srv.Client())
			require.NoError(t, err)

			keys, err := c.ListSecretKeys(t.Context(), "proj-1", "default")
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantKeys, keys)
		})
	}
}

func TestListSecretKeys_Validation(t *testing.T) {
	t.Parallel()
	c, err := NewClient("http://infisical.local:8080", "tok-list-2", nil)
	require.NoError(t, err)

	_, err = c.ListSecretKeys(t.Context(), "proj-1", "")
	require.ErrorContains(t, err, "required")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = c.ListSecretKeys(ctx, "proj-1", "default")
	require.ErrorIs(t, err, context.Canceled)
}
