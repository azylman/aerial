package server

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
)

func TestHandleGoogleOAuthCallback_Success(t *testing.T) {
	t.Parallel()

	var gotPath, gotQuery string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<h1>Authorized!</h1>"))
	}))
	t.Cleanup(upstream.Close)

	srv := NewServer(Deps{
		GoogleMCPBaseURL: upstream.URL,
		HTTPClient:       upstream.Client(),
	})

	// Deliberately omit X-Aerial-Setup CSRF header to verify /oauth2callback is unguarded.
	req := httptest.NewRequest(http.MethodGet, "/oauth2callback?code=abc123&state=xyz789", http.NoBody)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, "text/html; charset=utf-8", rec.Header().Get("Content-Type"))
	assert.Empty(t, rec.Header().Get("Content-Security-Policy-Report-Only"))
	assert.Contains(t, rec.Header().Get("Content-Security-Policy"), "script-src 'self' 'nonce-")
	assert.Contains(t, rec.Header().Get("Content-Security-Policy"), "style-src 'self'")
	assert.Contains(t, rec.Body.String(), `<link rel="stylesheet" href="/setup/oauth/assets/oauth.css">`)
	assert.Contains(t, rec.Body.String(), `<script type="module" src="/setup/oauth/assets/oauth.js" defer></script>`)
	assert.Contains(t, rec.Body.String(), "Google Workspace connected")
	assert.Contains(t, rec.Body.String(), "Aerial Setup Wizard")
	assert.NotContains(t, rec.Body.String(), "<h1>Authorized!</h1>")
	assert.Equal(t, "/oauth2callback", gotPath)
	assert.Equal(t, "code=abc123&state=xyz789", gotQuery)
}

func TestHandleGoogleOAuthCallback_ErrorQueryAndUpstreamStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		callbackQuery  string
		upstreamStatus int
		upstreamBody   string
		wantContains   string
		wantNotContain string
	}{
		{
			name:           "200 with access_denied query renders error page without raw error_description or upstream body",
			callbackQuery:  "?error=access_denied&error_description=RAW_SECRET_DESC&state=xyz789",
			upstreamStatus: http.StatusOK,
			upstreamBody:   "<h1>RAW UPSTREAM HTML</h1>",
			wantContains:   "Google Workspace authorization was cancelled or denied",
			wantNotContain: "RAW_SECRET_DESC",
		},
		{
			name:           "200 with custom error query renders sanitized error page",
			callbackQuery:  "?error=temporarily_unavailable&error_description=leaked_detail",
			upstreamStatus: http.StatusOK,
			upstreamBody:   "<h1>RAW UPSTREAM HTML</h1>",
			wantContains:   "temporarily_unavailable",
			wantNotContain: "RAW UPSTREAM HTML",
		},
		{
			name:           "non-2xx upstream preserves status and hides upstream body",
			callbackQuery:  "?code=abc123&state=xyz789",
			upstreamStatus: http.StatusBadRequest,
			upstreamBody:   "<script>alert(1)</script>upstream error",
			wantContains:   "HTTP 400",
			wantNotContain: "<script>alert(1)</script>",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(tc.upstreamStatus)
				_, _ = w.Write([]byte(tc.upstreamBody))
			}))
			t.Cleanup(upstream.Close)

			srv := NewServer(Deps{
				GoogleMCPBaseURL: upstream.URL,
				HTTPClient:       upstream.Client(),
			})

			req := httptest.NewRequest(http.MethodGet, "/oauth2callback"+tc.callbackQuery, http.NoBody)
			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, req)

			assert.Equal(t, tc.upstreamStatus, rec.Code)
			assert.Equal(t, "text/html; charset=utf-8", rec.Header().Get("Content-Type"))
			assert.Empty(t, rec.Header().Get("Content-Security-Policy-Report-Only"))
			assert.Contains(t, rec.Header().Get("Content-Security-Policy"), "script-src 'self' 'nonce-")
			assert.Contains(t, rec.Body.String(), "Google Workspace authorization failed")
			assert.Contains(t, rec.Body.String(), tc.wantContains)
			assert.NotContains(t, rec.Body.String(), tc.wantNotContain)
		})
	}
}

func TestHandleGoogleOAuthCallback_StatusConnectedTracking(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		callbackQuery  string
		upstreamStatus int
		wantConnected  bool
	}{
		{
			name:           "marks connected on 200 without error query",
			callbackQuery:  "?code=abc123&state=xyz789",
			upstreamStatus: http.StatusOK,
			wantConnected:  true,
		},
		{
			name:           "does not mark connected when callback has error query",
			callbackQuery:  "?error=access_denied&state=xyz789",
			upstreamStatus: http.StatusOK,
			wantConnected:  false,
		},
		{
			name:           "does not mark connected on non-2xx upstream status",
			callbackQuery:  "?code=abc123&state=xyz789",
			upstreamStatus: http.StatusBadRequest,
			wantConnected:  false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.upstreamStatus)
				_, _ = w.Write([]byte("ok"))
			}))
			t.Cleanup(upstream.Close)

			srv := NewServer(Deps{
				GoogleMCPBaseURL: upstream.URL,
				HTTPClient:       upstream.Client(),
			})
			handler := srv.Handler()

			cbReq := httptest.NewRequest(http.MethodGet, "/oauth2callback"+tc.callbackQuery, http.NoBody)
			cbRec := httptest.NewRecorder()
			handler.ServeHTTP(cbRec, cbReq)
			require.Equal(t, tc.upstreamStatus, cbRec.Code)

			statusReq := newLocalReq(http.MethodGet, "/api/status", nil)
			statusRec := httptest.NewRecorder()
			handler.ServeHTTP(statusRec, statusReq)
			require.Equal(t, http.StatusOK, statusRec.Code)

			var payload map[string]any
			require.NoError(t, json.Unmarshal(statusRec.Body.Bytes(), &payload))
			if tc.wantConnected {
				assert.Equal(t, true, payload["google_oauth_connected"])
			} else {
				_, exists := payload["google_oauth_connected"]
				assert.False(t, exists)
			}
		})
	}
}

func TestHandleGoogleOAuthCallback_UnconfiguredAndUnreachable(t *testing.T) {
	t.Parallel()

	closedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	closedURL := closedSrv.URL
	closedClient := closedSrv.Client()
	closedSrv.Close()

	tests := []struct {
		name            string
		baseURL         string
		accept          string
		wantStatus      int
		wantContentType string
		wantHTML        bool
	}{
		{
			name:            "unconfigured base url json",
			baseURL:         "",
			accept:          "application/json",
			wantStatus:      http.StatusServiceUnavailable,
			wantContentType: "application/json",
			wantHTML:        false,
		},
		{
			name:            "unconfigured base url html",
			baseURL:         "",
			accept:          "text/html,application/xhtml+xml",
			wantStatus:      http.StatusServiceUnavailable,
			wantContentType: "text/html; charset=utf-8",
			wantHTML:        true,
		},
		{
			name:            "invalid base url json",
			baseURL:         "://bad-url",
			accept:          "application/json",
			wantStatus:      http.StatusBadGateway,
			wantContentType: "application/json",
			wantHTML:        false,
		},
		{
			name:            "unreachable upstream json",
			baseURL:         closedURL,
			accept:          "application/json",
			wantStatus:      http.StatusBadGateway,
			wantContentType: "application/json",
			wantHTML:        false,
		},
		{
			name:            "unreachable upstream html",
			baseURL:         closedURL,
			accept:          "text/html",
			wantStatus:      http.StatusBadGateway,
			wantContentType: "text/html; charset=utf-8",
			wantHTML:        true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := NewServer(Deps{
				GoogleMCPBaseURL: tc.baseURL,
				HTTPClient:       closedClient,
			})
			req := httptest.NewRequest(http.MethodGet, "/oauth2callback?code=test", http.NoBody)
			if tc.accept != "" {
				req.Header.Set("Accept", tc.accept)
			}
			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, req)

			assert.Equal(t, tc.wantStatus, rec.Code)
			assert.Equal(t, tc.wantContentType, rec.Header().Get("Content-Type"))
			if tc.wantHTML {
				assert.Empty(t, rec.Header().Get("Content-Security-Policy-Report-Only"))
				assert.Contains(t, rec.Header().Get("Content-Security-Policy"), "script-src 'self' 'nonce-")
				assert.Contains(t, rec.Body.String(), "Google Workspace authorization failed")
			}
		})
	}
}

func TestHandleGoogleAuthStart_Success(t *testing.T) {
	t.Parallel()

	const expectedAuthURL = "https://accounts.google.com/o/oauth2/auth?client_id=123&redirect_uri=http%3A%2F%2Flocalhost%3A30090%2Foauth2callback"

	tests := []struct {
		name string
		sse  bool
	}{
		{name: "json mcp response", sse: false},
		{name: "sse mcp response", sse: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var methods []string
			var gotSessionOnCall string
			var gotEmail string

			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, "/mcp", r.URL.Path)
				var rpc struct {
					ID     any            `json:"id"`
					Method string         `json:"method"`
					Params map[string]any `json:"params"`
				}
				require.NoError(t, json.NewDecoder(r.Body).Decode(&rpc))
				methods = append(methods, rpc.Method)

				switch rpc.Method {
				case "initialize":
					w.Header().Set(mcpSessionHeader, "sess-42")
					writeMCPTestResponse(w, tc.sse, `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2025-03-26"}}`)
				case "notifications/initialized":
					assert.Equal(t, "sess-42", r.Header.Get(mcpSessionHeader))
					w.WriteHeader(http.StatusAccepted)
				case "tools/call":
					gotSessionOnCall = r.Header.Get(mcpSessionHeader)
					args, _ := rpc.Params["arguments"].(map[string]any)
					gotEmail, _ = args["user_google_email"].(string)
					payload := `{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"Open this URL to authorize: ` + expectedAuthURL + `"}]}}`
					writeMCPTestResponse(w, tc.sse, payload)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(upstream.Close)

			srv := NewServer(Deps{
				GoogleMCPBaseURL: upstream.URL,
				HTTPClient:       upstream.Client(),
			})

			req := httptest.NewRequest(http.MethodPost, "http://localhost:30090/api/addons/google/auth-start", strings.NewReader(`{"email":" user@example.com "}`))
			req.Header.Set("X-Aerial-Setup", "1")
			req.Header.Set("Origin", "http://localhost:30090")
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, req)

			require.Equal(t, http.StatusOK, rec.Code)
			var out map[string]string
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
			assert.Equal(t, expectedAuthURL, out["auth_url"])
			assert.Contains(t, out["message"], expectedAuthURL)
			assert.Equal(t, []string{"initialize", "notifications/initialized", "tools/call"}, methods)
			assert.Equal(t, "sess-42", gotSessionOnCall)
			assert.Equal(t, "user@example.com", gotEmail)
		})
	}
}

func TestHandleGoogleAuthStart_InvalidInput(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		body       string
		wantStatus int
	}{
		{name: "invalid json", body: `{bad`, wantStatus: http.StatusBadRequest},
		{name: "empty email", body: `{"email":"   "}`, wantStatus: http.StatusBadRequest},
		{name: "missing at sign", body: `{"email":"not-an-email"}`, wantStatus: http.StatusBadRequest},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := NewServer(Deps{GoogleMCPBaseURL: "http://google-mcp.aerial:8000"})
			req := httptest.NewRequest(http.MethodPost, "http://localhost:30090/api/addons/google/auth-start", strings.NewReader(tc.body))
			req.Header.Set("X-Aerial-Setup", "1")
			req.Header.Set("Origin", "http://localhost:30090")
			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, req)

			assert.Equal(t, tc.wantStatus, rec.Code)
		})
	}
}

func TestHandleGoogleAuthStart_Unconfigured(t *testing.T) {
	t.Parallel()

	srv := NewServer(Deps{})
	req := httptest.NewRequest(http.MethodPost, "http://localhost:30090/api/addons/google/auth-start", strings.NewReader(`{"email":"user@example.com"}`))
	req.Header.Set("X-Aerial-Setup", "1")
	req.Header.Set("Origin", "http://localhost:30090")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)

	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
}

func TestHandleGoogleAuthStart_MCPErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		httpStatus  int
		initBody    string
		notifStatus int
		callStatus  int
		sse         bool
		callBody    string
		wantStatus  int
	}{
		{
			name:       "http 503 from google-mcp",
			httpStatus: http.StatusServiceUnavailable,
			wantStatus: http.StatusBadGateway,
		},
		{
			name:       "invalid json on initialize",
			httpStatus: http.StatusOK,
			initBody:   `{bad`,
			wantStatus: http.StatusBadGateway,
		},
		{
			name:        "http error on initialized notification",
			httpStatus:  http.StatusOK,
			notifStatus: http.StatusInternalServerError,
			wantStatus:  http.StatusBadGateway,
		},
		{
			name:       "http error on tools/call",
			httpStatus: http.StatusOK,
			callStatus: http.StatusBadGateway,
			wantStatus: http.StatusBadGateway,
		},
		{
			name:       "invalid tool result json",
			httpStatus: http.StatusOK,
			callBody:   `{"jsonrpc":"2.0","id":2,"result":"not-an-object"}`,
			wantStatus: http.StatusBadGateway,
		},
		{
			name:       "rpc error response",
			httpStatus: http.StatusOK,
			callBody:   `{"jsonrpc":"2.0","id":2,"error":{"code":-32000,"message":"oauth credentials missing"}}`,
			wantStatus: http.StatusBadGateway,
		},
		{
			name:       "tool isError response",
			httpStatus: http.StatusOK,
			callBody:   `{"jsonrpc":"2.0","id":2,"result":{"isError":true,"content":[{"type":"text","text":"missing client secret"}]}}`,
			wantStatus: http.StatusBadGateway,
		},
		{
			name:       "missing auth url in tool text",
			httpStatus: http.StatusOK,
			callBody:   `{"jsonrpc":"2.0","id":2,"result":{"content":[{"type":"text","text":"already authenticated"}]}}`,
			wantStatus: http.StatusBadGateway,
		},
		{
			name:       "empty sse stream",
			httpStatus: http.StatusOK,
			sse:        true,
			wantStatus: http.StatusBadGateway,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			upstream := newErrorGoogleMCPServer(t, tc.httpStatus, tc.initBody, tc.notifStatus, tc.callStatus, tc.sse, tc.callBody)
			srv := NewServer(Deps{
				GoogleMCPBaseURL: upstream.URL,
				HTTPClient:       upstream.Client(),
			})
			req := httptest.NewRequest(http.MethodPost, "http://localhost:30090/api/addons/google/auth-start", strings.NewReader(`{"email":"user@example.com"}`))
			req.Header.Set("X-Aerial-Setup", "1")
			req.Header.Set("Origin", "http://localhost:30090")
			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, req)

			assert.Equal(t, tc.wantStatus, rec.Code)
		})
	}
}

func newErrorGoogleMCPServer(t *testing.T, httpStatus int, initBody string, notifStatus, callStatus int, sse bool, callBody string) *httptest.Server {
	t.Helper()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rpc struct {
			Method string `json:"method"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&rpc))
		switch rpc.Method {
		case "initialize":
			if httpStatus != http.StatusOK {
				w.WriteHeader(httpStatus)
				return
			}
			body := initBody
			if body == "" {
				body = `{"jsonrpc":"2.0","id":1,"result":{}}`
			}
			writeMCPTestResponse(w, false, body)
		case "notifications/initialized":
			if notifStatus != 0 {
				w.WriteHeader(notifStatus)
				return
			}
			w.WriteHeader(http.StatusAccepted)
		case "tools/call":
			if callStatus != 0 {
				w.WriteHeader(callStatus)
				return
			}
			if sse {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("event: message\ndata: [DONE]\n\n"))
				return
			}
			writeMCPTestResponse(w, false, callBody)
		}
	}))
	t.Cleanup(upstream.Close)
	return upstream
}

func writeMCPTestResponse(w http.ResponseWriter, sse bool, jsonPayload string) {
	if sse {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("event: message\ndata: " + jsonPayload + "\n\n"))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(jsonPayload))
}

type errRoundTripper struct {
	err error
}

func (e errRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, e.err
}

type timeoutNetError struct{}

func (timeoutNetError) Error() string   { return "i/o timeout" }
func (timeoutNetError) Timeout() bool   { return true }
func (timeoutNetError) Temporary() bool { return true }

func TestIsGoogleMCPStartingError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil error", err: nil, want: false},
		{name: "dns error", err: &net.DNSError{Err: "no such host", Name: "google-mcp.aerial", IsNotFound: true}, want: true},
		{name: "op error", err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("failed")}, want: true},
		{name: "timeout net error", err: timeoutNetError{}, want: true},
		{name: "econnrefused", err: syscall.ECONNREFUSED, want: true},
		{name: "no such host string", err: errors.New("lookup google-mcp.aerial: no such host"), want: true},
		{name: "connection refused string", err: errors.New("dial tcp google-mcp.aerial:8000: connection refused"), want: true},
		{name: "rpc error", err: errors.New("google-mcp rpc error: oauth credentials missing"), want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, isGoogleMCPStartingError(tc.err))
		})
	}
}

func TestHandleGoogleAuthStart_StartingUpReturns503(t *testing.T) {
	t.Parallel()

	closedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	closedURL := closedSrv.URL
	closedClient := closedSrv.Client()
	closedSrv.Close()

	dnsClient := &http.Client{
		Transport: errRoundTripper{
			err: &net.OpError{
				Op:  "dial",
				Net: "tcp",
				Err: &net.DNSError{Err: "no such host", Name: "google-mcp.aerial", IsNotFound: true},
			},
		},
	}

	tests := []struct {
		name    string
		baseURL string
		client  *http.Client
	}{
		{
			name:    "unreachable closed server",
			baseURL: closedURL,
			client:  closedClient,
		},
		{
			name:    "dns no such host",
			baseURL: "http://google-mcp.aerial:8000",
			client:  dnsClient,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := NewServer(Deps{
				GoogleMCPBaseURL: tc.baseURL,
				HTTPClient:       tc.client,
			})
			req := httptest.NewRequest(http.MethodPost, "http://localhost:30090/api/addons/google/auth-start", strings.NewReader(`{"email":"user@example.com"}`))
			req.Header.Set("X-Aerial-Setup", "1")
			req.Header.Set("Origin", "http://localhost:30090")
			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, req)

			require.Equal(t, http.StatusServiceUnavailable, rec.Code)
			body := rec.Body.String()
			assert.Contains(t, body, "Starting the Google connector…")
			assert.NotContains(t, body, "dial tcp")
			assert.NotContains(t, body, "no such host")
		})
	}
}

func TestHandleGoogleAuthStart_StartingUpEnrichedWithK8sStatus(t *testing.T) {
	t.Parallel()

	dnsClient := &http.Client{
		Transport: errRoundTripper{
			err: &net.OpError{
				Op:  "dial",
				Net: "tcp",
				Err: &net.DNSError{Err: "no such host", Name: "google-mcp.aerial", IsNotFound: true},
			},
		},
	}

	tests := []struct {
		name      string
		k8s       K8sClient
		wantError string
		wantStage string
	}{
		{
			name: "enriches 503 with pod phase and stage",
			k8s: &fakeK8s{
				googleMCPStatus: k8sboot.GoogleMCPPodStatus{
					PodPresent: true,
					Stage:      k8sboot.GoogleMCPStagePullingImage,
					Message:    "Downloading the Google connector…",
				},
			},
			wantError: "Downloading the Google connector…",
			wantStage: k8sboot.GoogleMCPStagePullingImage,
		},
		{
			name: "falls back when k8s inspect returns error",
			k8s: &fakeK8s{
				googleMCPStatusErr: errors.New("k8s api unreachable"),
			},
			wantError: "Starting the Google connector…",
			wantStage: "",
		},
		{
			name: "falls back when k8s inspect returns empty message",
			k8s: &fakeK8s{
				googleMCPStatus: k8sboot.GoogleMCPPodStatus{
					PodPresent: true,
					Stage:      k8sboot.GoogleMCPStageStarting,
					Message:    "   ",
				},
			},
			wantError: "Starting the Google connector…",
			wantStage: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := NewServer(Deps{
				K8s:              tc.k8s,
				GoogleMCPBaseURL: "http://google-mcp.aerial:8000",
				HTTPClient:       dnsClient,
			})
			req := httptest.NewRequest(http.MethodPost, "http://localhost:30090/api/addons/google/auth-start", strings.NewReader(`{"email":"user@example.com"}`))
			req.Header.Set("X-Aerial-Setup", "1")
			req.Header.Set("Origin", "http://localhost:30090")
			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, req)

			require.Equal(t, http.StatusServiceUnavailable, rec.Code)
			var payload struct {
				Error string `json:"error"`
				Stage string `json:"stage"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &payload))
			assert.Equal(t, tc.wantError, payload.Error)
			assert.Equal(t, tc.wantStage, payload.Stage)
		})
	}
}

func TestServer_OAuthAssetsRoutes(t *testing.T) {
	t.Parallel()

	assetsDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(assetsDir, "oauth.css"), []byte(":root{--ae-canvas:#181825}"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(assetsDir, "oauth.js"), []byte("console.log('oauth');"), 0o600))

	srv := NewServer(Deps{OAuthAssetsDir: assetsDir})
	handler := srv.Handler()

	for _, prefix := range []string{"/oauth/assets", "/setup/oauth/assets"} {
		cssRec := httptest.NewRecorder()
		handler.ServeHTTP(cssRec, httptest.NewRequest(http.MethodGet, prefix+"/oauth.css", http.NoBody))
		assert.Equal(t, http.StatusOK, cssRec.Code, prefix)
		assert.Equal(t, "text/css; charset=utf-8", cssRec.Header().Get("Content-Type"))
		assert.Equal(t, "nosniff", cssRec.Header().Get("X-Content-Type-Options"))
		assert.Equal(t, "no-cache, must-revalidate", cssRec.Header().Get("Cache-Control"))
		assert.Equal(t, ":root{--ae-canvas:#181825}", cssRec.Body.String())

		jsRec := httptest.NewRecorder()
		handler.ServeHTTP(jsRec, httptest.NewRequest(http.MethodGet, prefix+"/oauth.js", http.NoBody))
		assert.Equal(t, http.StatusOK, jsRec.Code, prefix)
		assert.Equal(t, "text/javascript; charset=utf-8", jsRec.Header().Get("Content-Type"))
		assert.Equal(t, "console.log('oauth');", jsRec.Body.String())
	}
}
