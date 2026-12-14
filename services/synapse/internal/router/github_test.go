package router

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/githubauth"
	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/services/synapse/internal/config"
	"github.com/azylman/aerial/services/synapse/internal/metrics"
)

// --- 3. GitHub Webhook HTTP Handler & Event Processing ---

const testGitHubWebhookSecret = "test-secret"

func signTestGitHubWebhook(secret, payload string) string {
	mac := hmac.New(sha256.New, []byte(strings.TrimSpace(secret)))
	mac.Write([]byte(payload))
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

type ghWebhookTestCase struct {
	name, path, wantMetricSubstr string
	body                         io.Reader
	headers                      map[string]string
	bus                          *mockEventBus
	webhookSecret                string
	noWebhookSecret              bool
	wantStatus, wantInserted     int
}

func assertGitHubWebhookResponse(t *testing.T, tc ghWebhookTestCase, rec *httptest.ResponseRecorder, routes http.Handler) {
	t.Helper()
	require.Equal(t, tc.wantStatus, rec.Code)
	if tc.wantInserted > 0 && tc.bus != nil {
		require.Len(t, tc.bus.insertedJobs, tc.wantInserted)
		var resp map[string]any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp), "failed to parse json response")
		assert.Equal(t, "accepted", resp["status"], "unexpected response body: %+v", resp)
		assert.Equal(t, tc.headers["X-GitHub-Event"], resp["event"], "unexpected response body: %+v", resp)
		assert.Equal(t, tc.headers["X-GitHub-Delivery"], resp["delivery"], "unexpected response body: %+v", resp)
		assert.Equal(t, tc.headers["X-GitHub-Event"], tc.bus.insertedJobs[0].Event, "unexpected inserted jobs: %+v", tc.bus.insertedJobs)
		assert.Equal(t, tc.headers["X-GitHub-Delivery"], tc.bus.insertedJobs[0].Delivery, "unexpected inserted jobs: %+v", tc.bus.insertedJobs)
	}
	if tc.wantMetricSubstr != "" {
		recM := doHTTPRequest(routes, http.MethodGet, "/metrics", nil, nil)
		assert.Contains(t, recM.Body.String(), tc.wantMetricSubstr)
	}
}

func runGitHubWebhookCase(t *testing.T, tc ghWebhookTestCase) {
	t.Helper()
	t.Parallel()
	secret := tc.webhookSecret
	if secret == "" && !tc.noWebhookSecret {
		secret = testGitHubWebhookSecret
	}
	srv := NewRouterServer(fixedConfig(Config{GitHubWebhookSecret: secret}), nil)
	if tc.bus != nil {
		srv.SetEventBus(tc.bus)
	}
	routes := srv.Routes()
	rec := doHTTPRequest(routes, http.MethodPost, tc.path, tc.body, tc.headers)
	assertGitHubWebhookResponse(t, tc, rec, routes)
}

func TestHandleGitHubWebhook(t *testing.T) {
	t.Parallel()

	pingBody := `{"zen":"Keep it simple"}`
	validPingSig := signTestGitHubWebhook(testGitHubWebhookSecret, pingBody)

	tests := []ghWebhookTestCase{
		{name: "missing X-GitHub-Event header", path: "/api/webhooks/github", body: strings.NewReader(`{}`), wantStatus: http.StatusBadRequest},
		{name: "read error in body", path: "/api/webhooks/github", body: errReader{}, headers: map[string]string{"X-GitHub-Event": "ping"}, wantStatus: http.StatusBadRequest},
		{name: "bus publish error", path: "/api/webhooks/github", body: strings.NewReader(pingBody), headers: map[string]string{"X-GitHub-Event": "ping", "X-Hub-Signature-256": validPingSig}, bus: &mockEventBus{err: errors.New("simulated database failure")}, wantStatus: http.StatusInternalServerError},
		{name: "api path success", path: "/api/webhooks/github", body: strings.NewReader(pingBody), headers: map[string]string{"X-GitHub-Event": "ping", "X-GitHub-Delivery": "del-1234", "X-Hub-Signature-256": validPingSig}, bus: &mockEventBus{}, wantStatus: http.StatusOK, wantInserted: 1},
		{name: "legacy path success", path: "/webhooks/github", body: strings.NewReader(pingBody), headers: map[string]string{"X-GitHub-Event": "ping", "X-GitHub-Delivery": "del-1234", "X-Hub-Signature-256": validPingSig}, bus: &mockEventBus{}, wantStatus: http.StatusOK, wantInserted: 1},
		{name: "empty secret fails closed without signature", path: "/api/webhooks/github", body: strings.NewReader(pingBody), headers: map[string]string{"X-GitHub-Event": "ping"}, noWebhookSecret: true, wantStatus: http.StatusUnauthorized},
		{name: "empty secret fails closed even with signature header", path: "/api/webhooks/github", body: strings.NewReader(pingBody), headers: map[string]string{"X-GitHub-Event": "ping", "X-Hub-Signature-256": validPingSig}, noWebhookSecret: true, wantStatus: http.StatusUnauthorized},
		{name: "secret configured missing signature header", path: "/api/webhooks/github", body: strings.NewReader(pingBody), headers: map[string]string{"X-GitHub-Event": "ping"}, webhookSecret: testGitHubWebhookSecret, wantStatus: http.StatusUnauthorized},
		{name: "secret configured malformed signature prefix", path: "/api/webhooks/github", body: strings.NewReader(pingBody), headers: map[string]string{"X-GitHub-Event": "ping", "X-Hub-Signature-256": "sha1=1234"}, webhookSecret: testGitHubWebhookSecret, wantStatus: http.StatusUnauthorized},
		{name: "secret configured malformed signature hex", path: "/api/webhooks/github", body: strings.NewReader(pingBody), headers: map[string]string{"X-GitHub-Event": "ping", "X-Hub-Signature-256": "sha256=invalidhex!"}, webhookSecret: testGitHubWebhookSecret, wantStatus: http.StatusUnauthorized},
		{name: "secret configured mismatched hmac digest", path: "/api/webhooks/github", body: strings.NewReader(pingBody), headers: map[string]string{"X-GitHub-Event": "ping", "X-Hub-Signature-256": "sha256=0000000000000000000000000000000000000000000000000000000000000000"}, webhookSecret: testGitHubWebhookSecret, wantStatus: http.StatusUnauthorized},
		{name: "secret configured valid hmac digest", path: "/api/webhooks/github", body: strings.NewReader(pingBody), headers: map[string]string{"X-GitHub-Event": "ping", "X-GitHub-Delivery": "del-sig-1", "X-Hub-Signature-256": validPingSig}, bus: &mockEventBus{}, webhookSecret: testGitHubWebhookSecret, wantStatus: http.StatusOK, wantInserted: 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runGitHubWebhookCase(t, tc)
		})
	}
}

func TestIsForeignBotEvent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		nilCfg      bool
		cfgBots     map[string]BotConfig
		meta        AerialPRMetadata
		wantForeign bool
	}{
		{
			name:        "nil cfgSrc returns false",
			nilCfg:      true,
			meta:        AerialPRMetadata{Agent: "aerial"},
			wantForeign: false,
		},
		{
			name:        "empty agent is not foreign",
			cfgBots:     map[string]BotConfig{"aerial": {}},
			meta:        AerialPRMetadata{},
			wantForeign: false,
		},
		{
			name:        "configured bot is not foreign",
			cfgBots:     map[string]BotConfig{"aerial": {}, "agent-alpha": {}},
			meta:        AerialPRMetadata{Agent: "agent-alpha"},
			wantForeign: false,
		},
		{
			name:        "case-insensitive configured bot is not foreign",
			cfgBots:     map[string]BotConfig{"aerial": {}, "agent-alpha": {}},
			meta:        AerialPRMetadata{Agent: "AGENT-ALPHA"},
			wantForeign: false,
		},
		{
			name:        "unconfigured bot is foreign",
			cfgBots:     map[string]BotConfig{"aerial": {}},
			meta:        AerialPRMetadata{Agent: "agent-beta"},
			wantForeign: true,
		},
		{
			name:        "bot_id metadata naming a configured bot is not foreign",
			cfgBots:     map[string]BotConfig{"aerial": {}},
			meta:        AerialPRMetadata{BotID: "aerial"},
			wantForeign: false,
		},
		{
			name:        "bot_id metadata naming an unconfigured bot is foreign",
			cfgBots:     map[string]BotConfig{"aerial": {}},
			meta:        AerialPRMetadata{BotID: "agent-beta"},
			wantForeign: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var srv *RouterServer
			if tc.nilCfg {
				srv = &RouterServer{}
			} else {
				srv = newTestRouter(Config{Bots: tc.cfgBots}, nil, nil)
			}
			got := srv.isForeignBotEvent(tc.meta)
			assert.Equal(t, tc.wantForeign, got)
		})
	}
}

// authRecorder serves GitHub REST JSON and records each Authorization header.
type authRecorder struct {
	mu   sync.Mutex
	auth []string
}

func (a *authRecorder) server(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.mu.Lock()
		a.auth = append(a.auth, r.Header.Get("Authorization"))
		a.mu.Unlock()
		w.Header().Set("X-Ratelimit-Remaining", "4321")
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func (a *authRecorder) headers() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.auth...)
}

func TestRouterGitHubTransportCredential(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		pat        string
		src        githubauth.TokenSource
		wantGitHub string
	}{
		{name: "no token source attaches config PAT", pat: "pat-secret", wantGitHub: "Bearer pat-secret"},
		{name: "no token source and no PAT is unauthenticated", wantGitHub: ""},
		{name: "injected source wins over config PAT", pat: "pat-secret", src: githubauth.NewStaticTokenSource("injected"), wantGitHub: "Bearer injected"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gh := &authRecorder{}
			ghSrv := gh.server(t)
			other := &authRecorder{}
			otherSrv := other.server(t)
			srv := NewRouterServer(fixedConfig(Config{GitHubAPIURL: ghSrv.URL, GitHubToken: tc.pat}), nil, WithGitHubTokenSource(tc.src))
			var out map[string]any
			require.NoError(t, srv.getGitHubJSON(context.Background(), "/repos/o/r", 1<<20, &out), "getGitHubJSON")
			req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, otherSrv.URL+"/blob", http.NoBody)
			require.NoError(t, err, "NewRequest")
			resp, err := srv.githubClient.Do(req)
			require.NoError(t, err, "non-GitHub host request")
			_ = resp.Body.Close()
			assert.Equal(t, []string{tc.wantGitHub}, gh.headers(), "GitHub Authorization")
			assert.Equal(t, []string{""}, other.headers(), "non-GitHub Authorization")
		})
	}
}

func testAppKeyPEM(t *testing.T) string {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err, "GenerateKey")
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))
}

// newAppMintServer answers installation 42 token mints with app-token.
func newAppMintServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/app/installations/42/access_tokens" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"token":"app-token","expires_at":"2099-01-01T00:00:00Z"}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestNewGitHubTokenSource mutates the process-wide credential gauge, so it
// runs serially.
func TestNewGitHubTokenSource(t *testing.T) {
	keyPEM := testAppKeyPEM(t)
	mint := newAppMintServer(t)
	appEnv := gitHubAppEnv{AppID: "7", InstallationID: "42", PrivateKeyPEM: keyPEM}
	tests := []struct {
		name       string
		credential string
		env        gitHubAppEnv
		wantValue  string
		wantSource string
		wantAppG   float64
	}{
		{name: "app with App env mints app token", credential: "app", env: appEnv, wantValue: "app-token", wantSource: "app", wantAppG: 1},
		{name: "pat with App env uses PAT", credential: "pat", env: appEnv, wantValue: "pat-secret", wantSource: "pat", wantAppG: 0},
		{name: "app without App env stays on PAT", credential: "app", wantValue: "pat-secret", wantSource: "pat", wantAppG: 1},
		{name: "partial App env stays on PAT", credential: "app", env: gitHubAppEnv{AppID: "7"}, wantValue: "pat-secret", wantSource: "pat", wantAppG: 1},
		{name: "non-integer App ID falls back to PAT", credential: "app", env: gitHubAppEnv{AppID: "not-a-number", InstallationID: "42", PrivateKeyPEM: keyPEM}, wantValue: "pat-secret", wantSource: "pat", wantAppG: 1},
		{name: "app with unreachable mint falls back to PAT", credential: "app", env: gitHubAppEnv{AppID: "7", InstallationID: "99", PrivateKeyPEM: keyPEM}, wantValue: "pat-secret", wantSource: "pat", wantAppG: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfgSrc := fixedConfig(Config{GitHubAPIURL: mint.URL, GitHubToken: "pat-secret", GitHubCredential: tc.credential})
			src := newGitHubTokenSource(cfgSrc, tc.env)
			value, source, err := src.Token(context.Background())
			require.NoError(t, err, "Token")
			assert.Equal(t, tc.wantValue, value, "Token = (%q, %q), want (%q, %q)", value, source, tc.wantValue, tc.wantSource)
			assert.Equal(t, tc.wantSource, source, "Token = (%q, %q), want (%q, %q)", value, source, tc.wantValue, tc.wantSource)
			assert.Equal(t, tc.wantAppG, testutil.ToFloat64(metrics.GitHubCredentialConfigured.WithLabelValues("app")))
		})
	}
}

func TestConfigPATSource(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		cfgSrc ConfigSource
		want   string
	}{
		{name: "nil config source", want: ""},
		{name: "nil snapshot", cfgSrc: &nilConfigSource{}, want: ""},
		{name: "trimmed PAT", cfgSrc: fixedConfig(Config{GitHubToken: " pat-x "}), want: "pat-x"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			src := configPATSource{cfgSrc: tc.cfgSrc}
			src.Invalidate("ignored")
			value, source, err := src.Token(context.Background())
			assert.NoError(t, err, "Token = (%q, %q, %v), want (%q, pat, nil)", value, source, err, tc.want)
			assert.Equal(t, tc.want, value, "Token = (%q, %q, %v), want (%q, pat, nil)", value, source, err, tc.want)
			assert.Equal(t, githubauth.SourcePAT, source, "Token = (%q, %q, %v), want (%q, pat, nil)", value, source, err, tc.want)
		})
	}
}

func TestGitHubAPIHost(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		cfgSrc ConfigSource
		want   string
	}{
		{name: "nil config source", want: "api.github.com"},
		{name: "nil snapshot", cfgSrc: &nilConfigSource{}, want: "api.github.com"},
		{name: "empty URL", cfgSrc: fixedConfig(Config{}), want: "api.github.com"},
		{name: "enterprise URL host", cfgSrc: fixedConfig(Config{GitHubAPIURL: "https://ghe.example.com/api/v3"}), want: "ghe.example.com"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, githubAPIHost(tc.cfgSrc))
		})
	}
}

// nilConfigSource returns a nil snapshot.
type nilConfigSource struct{}

func (*nilConfigSource) Current() *Config { return nil }

// githubBodyServer answers every GitHub API request with code and body and
// counts the requests.
func githubBodyServer(t *testing.T, code int, body string, calls *atomic.Int64) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestResolveAutoMergeDisabledPR(t *testing.T) {
	t.Parallel()
	known := true
	tests := []struct {
		name       string
		res        ResolvedGitHubEvent
		pr         GitHubPullRequest
		ghCode     int
		ghBody     string
		wantOK     bool
		wantErr    bool
		wantState  string
		wantBranch string
		wantCalls  int64
	}{
		{name: "known mergeability passes through without a fetch", res: ResolvedGitHubEvent{Repo: "example/aerial", PRNumber: 7}, pr: GitHubPullRequest{Number: 7, Mergeable: &known, MergeableState: "clean"}, wantOK: true, wantState: "clean"},
		{name: "pr-less event passes through without a fetch", res: ResolvedGitHubEvent{Repo: "example/aerial"}, pr: GitHubPullRequest{}, wantOK: true},
		{
			name: "unknown mergeability is fetched and filled from the event", res: ResolvedGitHubEvent{Repo: "example/aerial", PRNumber: 7, Branch: "feat", HeadSHA: "h1"}, pr: GitHubPullRequest{Number: 7},
			ghCode: http.StatusOK, ghBody: `{"number":7,"state":"open","mergeable_state":"dirty","head":{"sha":"h1"}}`, wantOK: true, wantState: "dirty", wantBranch: "feat", wantCalls: 1,
		},
		{name: "merged pr is skipped", res: ResolvedGitHubEvent{Repo: "example/aerial", PRNumber: 7}, ghCode: http.StatusOK, ghBody: `{"number":7,"merged":true,"mergeable_state":"clean"}`, wantCalls: 1},
		{name: "closed pr is skipped", res: ResolvedGitHubEvent{Repo: "example/aerial", PRNumber: 7}, ghCode: http.StatusOK, ghBody: `{"number":7,"state":"closed","mergeable_state":"clean"}`, wantCalls: 1},
		{name: "moved head is skipped", res: ResolvedGitHubEvent{Repo: "example/aerial", PRNumber: 7, HeadSHA: "h1"}, ghCode: http.StatusOK, ghBody: `{"number":7,"state":"open","mergeable_state":"dirty","head":{"sha":"h2"}}`, wantCalls: 1},
		{name: "fetch failure surfaces", res: ResolvedGitHubEvent{Repo: "example/aerial", PRNumber: 7}, ghCode: http.StatusInternalServerError, ghBody: `{}`, wantErr: true, wantCalls: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int64
			gh := githubBodyServer(t, tc.ghCode, tc.ghBody, &calls)
			srv := newTestRouter(Config{GitHubAPIURL: gh.URL}, gh.Client(), nil)
			res := tc.res
			got, ok, err := srv.resolveAutoMergeDisabledPR(context.Background(), &res, tc.pr)
			require.Equal(t, tc.wantErr, err != nil, "resolveAutoMergeDisabledPR() = ok %v err %v, want ok %v wantErr %v", ok, err, tc.wantOK, tc.wantErr)
			require.Equal(t, tc.wantOK, ok, "resolveAutoMergeDisabledPR() = ok %v err %v, want ok %v wantErr %v", ok, err, tc.wantOK, tc.wantErr)
			if ok {
				assert.Equal(t, tc.wantState, got.MergeableState, "pr = state %q branch %q, want %q %q", got.MergeableState, got.Head.Ref, tc.wantState, tc.wantBranch)
				assert.Equal(t, tc.wantBranch, got.Head.Ref, "pr = state %q branch %q, want %q %q", got.MergeableState, got.Head.Ref, tc.wantState, tc.wantBranch)
			}
			assert.Equal(t, tc.wantCalls, calls.Load())
		})
	}
}

func TestFetchLatestRoboRevComment(t *testing.T) {
	t.Parallel()
	const head = "abcdef1234567890"
	tests := []struct {
		name      string
		owner     string
		botLogins []string
		prNumber  int
		ghCode    int
		ghBody    string
		want      string
	}{
		{name: "latest matching roborev comment wins", botLogins: []string{"custom-app[bot]"}, prNumber: 7, ghCode: http.StatusOK, ghBody: `[{"user":{"login":"github-actions[bot]"},"body":"## roborev: old ` + "`abcdef1" + `"},{"user":{"login":"github-actions[bot]"},"body":"unrelated"},{"user":{"login":"custom-app[bot]"},"body":"## roborev: newest ` + "`abcdef1" + `"}]`, want: "## roborev: newest `abcdef1"},
		{name: "unconfigured bot roborev comment is ignored", prNumber: 7, ghCode: http.StatusOK, ghBody: `[{"user":{"login":"aerial-synapse[bot]"},"body":"## roborev: unconfigured ` + "`abcdef1" + `"}]`},
		{name: "override comment from repo owner counts", owner: "azylman", prNumber: 7, ghCode: http.StatusOK, ghBody: `[{"user":{"login":"azylman"},"body":"## roborev-override for ` + head + `"}]`, want: "## roborev-override for " + head},
		{name: "spoofed roborev comment from untrusted user is ignored", owner: "azylman", prNumber: 7, ghCode: http.StatusOK, ghBody: `[{"user":{"login":"evil-user"},"body":"## roborev: spoofed ` + "`abcdef1" + `"}]`},
		{name: "spoofed override comment from untrusted user is ignored", owner: "azylman", prNumber: 7, ghCode: http.StatusOK, ghBody: `[{"user":{"login":"evil-user"},"body":"## roborev-override for ` + head + `"}]`},
		{name: "comment with missing user login is ignored", prNumber: 7, ghCode: http.StatusOK, ghBody: `[{"body":"## roborev: missing user ` + "`abcdef1" + `"}]`},
		{name: "untrusted newer comment is skipped for earlier trusted comment", owner: "azylman", prNumber: 7, ghCode: http.StatusOK, ghBody: `[{"user":{"login":"github-actions[bot]"},"body":"## roborev: trusted ` + "`abcdef1" + `"},{"user":{"login":"evil-user"},"body":"## roborev-override for ` + head + `"}]`, want: "## roborev: trusted `abcdef1"},
		{name: "comment for another head is ignored", prNumber: 7, ghCode: http.StatusOK, ghBody: `[{"user":{"login":"github-actions[bot]"},"body":"## roborev: ` + "`9999999" + `"}]`},
		{name: "fetch failure yields nothing", prNumber: 7, ghCode: http.StatusInternalServerError, ghBody: `{}`},
		{name: "pr-less lookup yields nothing", prNumber: 0, ghCode: http.StatusOK, ghBody: `[]`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int64
			gh := githubBodyServer(t, tc.ghCode, tc.ghBody, &calls)
			srv := newTestRouter(Config{GitHubAPIURL: gh.URL, GitHubOwner: tc.owner}, gh.Client(), nil)
			srv.trustedBotLogins = tc.botLogins
			assert.Equal(t, tc.want, strings.TrimSpace(srv.fetchLatestRoboRevComment(context.Background(), "example/aerial", tc.prNumber, head)), "fetchLatestRoboRevComment()")
		})
	}
}

// TestLogBuildMetadataWarning swaps the process-wide slog default, so it
// runs before the parallel tests instead of alongside them.
func TestLogBuildMetadataWarning(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey {
			return slog.Attr{}
		}
		return a
	}})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	logBuildMetadataWarning(context.Background(), "refreshing build metadata", "example/aerial", 42, errors.New("boom"))

	const want = `level=WARN msg="[synapse] [build_metadata] refreshing build metadata" repo=example/aerial pr=42 error=boom` + "\n"
	assert.Contains(t, buf.String(), want)
}

func TestParseAerialPRMetadata(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, body, wantTarget, wantBotID string
		wantOK                            bool
	}{
		{name: "no trailer", body: "Standard PR body\n<!-- regular comment -->"},
		{name: "unclosed trailer", body: "Body\n<!-- aerial-pr: {\"target_id\":\"100000000000000002\"}"},
		{name: "invalid json", body: "Body\n<!-- aerial-pr: {bad-json} -->"},
		{name: "invalid target and empty", body: "Body\n<!-- aerial-pr: {\"target_id\":\"bad\"} -->"},
		{name: "valid target", body: "<!-- x -->\n<!-- aerial-pr: {\"target_id\":\"100000000000000002\"} -->", wantTarget: "100000000000000002", wantOK: true},
		{name: "discord prefixed target and pool prefix", body: "<!-- aerial-pr: {\"target_id\":\"stateful_medium:discord-100000000000000002\"} -->", wantTarget: "100000000000000002", wantOK: true},
		{name: "valid bot id only", body: "<!-- aerial-pr: {\"bot_id\":\"eri-sub\"} -->", wantBotID: "eri-sub", wantOK: true},
		{name: "valid target and bot id", body: "<!-- aerial-pr: {\"target_id\":\"100000000000000002\",\"bot_id\":\"eri-sub\"} -->", wantTarget: "100000000000000002", wantBotID: "eri-sub", wantOK: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ParseAerialPRMetadata(tc.body)
			require.Equal(t, tc.wantOK, got.OK(), "ParseAerialPRMetadata() = %+v (ok=%v), want target=%q bot=%q ok=%v", got, got.OK(), tc.wantTarget, tc.wantBotID, tc.wantOK)
			require.Equal(t, tc.wantTarget, got.TargetID, "ParseAerialPRMetadata() = %+v (ok=%v), want target=%q bot=%q ok=%v", got, got.OK(), tc.wantTarget, tc.wantBotID, tc.wantOK)
			require.Equal(t, tc.wantBotID, got.BotID, "ParseAerialPRMetadata() = %+v (ok=%v), want target=%q bot=%q ok=%v", got, got.OK(), tc.wantTarget, tc.wantBotID, tc.wantOK)
		})
	}
}

const testChunkTag = "van" + "adis"

func TestExtractChunkIDFromBranch(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, repo, branch, want string
	}{
		{name: "empty repo", repo: "", branch: "feat/aerial-pr-" + testChunkTag + "-c1-012345", want: ""},
		{name: "empty branch", repo: "aerial", branch: "", want: ""},
		{name: "standalone branch without chunk tag", repo: "aerial", branch: "feat/aerial-pr-20261116-123456", want: ""},
		{name: "valid with refs/heads", repo: "azylman/aerial", branch: "refs/heads/feat/aerial-pr-" + testChunkTag + "-chunk-1-router-a1b2c3", want: "chunk-1-router"},
		{name: "valid bare branch", repo: "aerial", branch: "feat/aerial-pr-" + testChunkTag + "-c1-012345", want: "c1"},
		{name: "valid with target id", repo: "azylman/aerial", branch: "feat/aerial-pr-" + testChunkTag + "-chunk-1-t111111111111111111-a1b2c3", want: "chunk-1"},
		{name: "valid uppercase hex", repo: "aerial", branch: "feat/aerial-pr-" + testChunkTag + "-c1-ABCDEF", want: "c1"},
		{name: "git suffix repo", repo: "aerial.git", branch: "feat/aerial-pr-" + testChunkTag + "-c1-012345", want: "c1"},
		{name: "repo and chunk containing delimiter", repo: "owner/demo-pr-" + testChunkTag + "-tools", branch: "feat/demo-pr-" + testChunkTag + "-tools-pr-" + testChunkTag + "-c1-pr-" + testChunkTag + "-2-a1b2c3", want: "c1-pr-" + testChunkTag + "-2"},
		{name: "invalid suffix too short", repo: "aerial", branch: "feat/aerial-pr-" + testChunkTag + "-c1-12345", want: ""},
		{name: "invalid suffix too long", repo: "aerial", branch: "feat/aerial-pr-" + testChunkTag + "-c1-1234567", want: ""},
		{name: "invalid suffix non-hex", repo: "aerial", branch: "feat/aerial-pr-" + testChunkTag + "-c1-12345g", want: ""},
		{name: "no separator after chunk tag", repo: "aerial", branch: "feat/aerial-pr-" + testChunkTag + "-c1", want: ""},
		{name: "empty chunk id", repo: "aerial", branch: "feat/aerial-pr-" + testChunkTag + "--123456", want: ""},
		{name: "invalid chunk characters", repo: "aerial", branch: "feat/aerial-pr-" + testChunkTag + "-c1!-012345", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, ExtractChunkIDFromBranch(tc.repo, tc.branch), "ExtractChunkIDFromBranch(%q, %q)", tc.repo, tc.branch)
		})
	}
}

func TestExtractTargetIDFromBranch(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, repo, branch, want string
	}{
		{name: "empty repo", repo: "", branch: "feat/aerial-pr-t111111111111111111-012345", want: ""},
		{name: "empty branch", repo: "aerial", branch: "", want: ""},
		{name: "standalone branch with target id", repo: "aerial", branch: "feat/aerial-pr-t111111111111111111-a1b2c3", want: "111111111111111111"},
		{name: "standalone branch with timestamp before target id", repo: "aerial", branch: "feat/aerial-pr-20261124203346-t1574989632892829757-8bb0f1", want: "1574989632892829757"},
		{name: "legacy standalone branch with target id before timestamp rejected", repo: "aerial", branch: "feat/aerial-pr-t1574989632892829757-20261124203346-8bb0f1", want: ""},
		{name: "standalone branch with refs/heads and target id", repo: "azylman/aerial", branch: "refs/heads/feat/aerial-pr-t111111111111111111-a1b2c3", want: "111111111111111111"},
		{name: "standalone branch timestamp without target", repo: "aerial", branch: "feat/aerial-pr-20261116-123456", want: ""},
		{name: "chunk branch with target id", repo: "aerial", branch: "feat/aerial-pr-" + testChunkTag + "-chunk-1-t111111111111111111-a1b2c3", want: "111111111111111111"},
		{name: "chunk branch without target id", repo: "aerial", branch: "feat/aerial-pr-" + testChunkTag + "-chunk-1-a1b2c3", want: ""},
		{name: "target id too short (16 digits)", repo: "aerial", branch: "feat/aerial-pr-t1111111111111111-a1b2c3", want: ""},
		{name: "target id too long (21 digits)", repo: "aerial", branch: "feat/aerial-pr-t111111111111111111111-a1b2c3", want: ""},
		{name: "target id non digits", repo: "aerial", branch: "feat/aerial-pr-tabcdefabcdefabcde-a1b2c3", want: ""},
		{name: "invalid suffix non-hex", repo: "aerial", branch: "feat/aerial-pr-t111111111111111111-12345g", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, ExtractTargetIDFromBranch(tc.repo, tc.branch), "ExtractTargetIDFromBranch(%q, %q)", tc.repo, tc.branch)
		})
	}
}

func TestResolveAerialPRMetadata(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, repo, branch, body, wantTarget, wantBotID string
		wantOK                                          bool
	}{
		{
			name:       "body trailer wins over branch target",
			repo:       "aerial",
			branch:     "feat/aerial-pr-t111111111111111111-a1b2c3",
			body:       "<!-- aerial-pr: {\"target_id\":\"222222222222222222\",\"bot_id\":\"aerial\"} -->",
			wantTarget: "222222222222222222",
			wantBotID:  "aerial",
			wantOK:     true,
		},
		{
			name:       "empty body resolves branch target",
			repo:       "aerial",
			branch:     "feat/aerial-pr-t111111111111111111-a1b2c3",
			body:       "Just a regular PR body with no comment",
			wantTarget: "111111111111111111",
			wantOK:     true,
		},
		{
			name:       "body with bot id only resolves branch target",
			repo:       "aerial",
			branch:     "feat/aerial-pr-t111111111111111111-a1b2c3",
			body:       "<!-- aerial-pr: {\"bot_id\":\"eri\"} -->",
			wantTarget: "111111111111111111",
			wantBotID:  "eri",
			wantOK:     true,
		},
		{
			name:   "empty body and timestamp branch yields empty metadata",
			repo:   "aerial",
			branch: "feat/aerial-pr-20261116-123456",
			body:   "Plain body",
			wantOK: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ResolveAerialPRMetadata(tc.repo, tc.branch, tc.body)
			require.Equal(t, tc.wantOK, got.OK(), "ResolveAerialPRMetadata() = %+v (ok=%v), want target=%q bot=%q ok=%v", got, got.OK(), tc.wantTarget, tc.wantBotID, tc.wantOK)
			require.Equal(t, tc.wantTarget, got.TargetID, "ResolveAerialPRMetadata() = %+v (ok=%v), want target=%q bot=%q ok=%v", got, got.OK(), tc.wantTarget, tc.wantBotID, tc.wantOK)
			require.Equal(t, tc.wantBotID, got.BotID, "ResolveAerialPRMetadata() = %+v (ok=%v), want target=%q bot=%q ok=%v", got, got.OK(), tc.wantTarget, tc.wantBotID, tc.wantOK)
		})
	}
}

func TestResolveCollaboratorAlertTargetBranchMetadata(t *testing.T) {
	t.Parallel()
	srv := newTestRouter(Config{
		CollaboratorCIAlerts: []config.CollaboratorCIAlertRule{
			{
				Repo:      "azylman/aerial",
				ChannelID: "111111111111111111",
				Authors:   map[string]string{"collab-user": "<@123>"},
			},
		},
	}, nil, nil)

	tests := []struct {
		name   string
		branch string
		body   string
		wantOK bool
	}{
		{
			name:   "collaborator branch with no metadata is alerted",
			branch: "feat/some-collab-branch",
			body:   "Plain body",
			wantOK: true,
		},
		{
			name:   "branch with encoded target is treated as bot managed",
			branch: "feat/aerial-pr-t111111111111111111-a1b2c3",
			body:   "Plain body",
			wantOK: false,
		},
		{
			name:   "chunk branch without target is treated as bot managed",
			branch: "feat/aerial-pr-" + testChunkTag + "-c1-a1b2c3",
			body:   "Plain body",
			wantOK: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pr := GitHubPullRequest{
				Number: 1,
				State:  "open",
				Head:   GitHubPRRef{Ref: tc.branch, SHA: "sha1"},
				Body:   tc.body,
				User: struct {
					Login string `json:"login"`
				}{Login: "collab-user"},
			}
			_, _, _, ok, err := srv.resolveCollaboratorAlertTarget(context.Background(), "azylman/aerial", 1, "sha1", pr)
			require.NoError(t, err, "resolveCollaboratorAlertTarget() unexpected err")
			require.Equal(t, tc.wantOK, ok)
		})
	}
}

func TestAutoUpdatePolicy(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		cfg  Config
		repo string
		want *prwire.AutoUpdatePolicy
	}{
		{
			name: "authors, default owner, and the repo's collaborators sorted by author",
			cfg: Config{AutoUpdatePRAuthors: []string{"bot"}, Bots: defaultOwnerBots, CollaboratorCIAlerts: []config.CollaboratorCIAlertRule{
				{Repo: "azylman/aerial", ChannelID: "111111111111111111", Authors: map[string]string{"zed": "<@2>", "amy": "<@1>", "blank": " "}},
				{Repo: "azylman/mirrormere", ChannelID: "333333333333333333", Authors: map[string]string{"other": "<@3>"}},
			}},
			repo: "azylman/aerial",
			want: &prwire.AutoUpdatePolicy{Authors: []string{"bot"}, DefaultOwner: true, Collaborators: []prwire.CollaboratorAlert{
				{Author: "amy", ChannelID: "111111111111111111", Mention: "<@1>"},
				{Author: "zed", ChannelID: "111111111111111111", Mention: "<@2>"},
			}},
		},
		{name: "empty config renders an empty policy", repo: "azylman/aerial", want: &prwire.AutoUpdatePolicy{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := NewRouterServer(fixedConfig(tc.cfg), nil)
			assert.Equal(t, tc.want, srv.autoUpdatePolicy(tc.repo), "autoUpdatePolicy()")
		})
	}
}

func TestTrustedSelfRegistrationAuthor(t *testing.T) {
	t.Parallel()
	cfg := Config{
		GitHubOwner:         "azylman",
		AutoUpdatePRAuthors: []string{"mcarmody", "brockventures"},
	}
	tests := []struct {
		name  string
		login string
		want  bool
	}{
		{name: "empty login rejected", login: "", want: false},
		{name: "whitespace login rejected", login: "   ", want: false},
		{name: "repo owner trusted", login: "Azylman", want: true},
		{name: "configured auto-update author trusted", login: "mcarmody", want: true},
		{name: "dependabot bot trusted", login: "dependabot[bot]", want: true},
		{name: "unconfigured bot login rejected", login: "aerial-synapse[bot]", want: false},
		{name: "arbitrary external user rejected", login: "evil-user", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := NewRouterServer(fixedConfig(cfg), nil)
			assert.Equal(t, tc.want, srv.isTrustedSelfRegistrationAuthor(t.Context(), tc.login), "isTrustedSelfRegistrationAuthor(%q)", tc.login)
		})
	}
}

func TestDependabotCIHealRegistration(t *testing.T) {
	t.Parallel()
	const sysChan = "999999999999999999"
	tests := []struct {
		name      string
		res       ResolvedGitHubEvent
		prs       []GitHubCheckRunPR
		botLogins []string
		ghCode    int
		ghBody    string
		wantOK    bool
		wantErr   bool
		wantCalls int64
	}{
		{
			name:   "head and base repo id mismatch in payload rejects without github call",
			res:    ResolvedGitHubEvent{Repo: "azylman/aerial", PRNumber: 42, Branch: "dependabot/go/x"},
			prs:    []GitHubCheckRunPR{{Number: 42, Head: GitHubPRRef{Repo: &GitHubPRRepo{ID: 999}}, Base: GitHubPRRef{Repo: &GitHubPRRepo{ID: 100}}}},
			ghCode: http.StatusOK, ghBody: `{}`, wantOK: false, wantCalls: 0,
		},
		{
			name:   "github api 503 returns error for retry",
			res:    ResolvedGitHubEvent{Repo: "azylman/aerial", PRNumber: 42, Branch: "dependabot/go/x"},
			ghCode: http.StatusServiceUnavailable, ghBody: `{}`, wantOK: false, wantErr: true, wantCalls: 1,
		},
		{
			name:   "github api 404 skips registration without error",
			res:    ResolvedGitHubEvent{Repo: "azylman/aerial", PRNumber: 42, Branch: "dependabot/go/x"},
			ghCode: http.StatusNotFound, ghBody: `{}`, wantOK: false, wantErr: false, wantCalls: 1,
		},
		{
			name:   "github api 403 permission error skips registration without error",
			res:    ResolvedGitHubEvent{Repo: "azylman/aerial", PRNumber: 42, Branch: "dependabot/go/x"},
			ghCode: http.StatusForbidden, ghBody: `{}`, wantOK: false, wantErr: false, wantCalls: 1,
		},
		{
			name:   "github api 429 rate limit returns error for retry",
			res:    ResolvedGitHubEvent{Repo: "azylman/aerial", PRNumber: 42, Branch: "dependabot/go/x"},
			ghCode: http.StatusTooManyRequests, ghBody: `{}`, wantOK: false, wantErr: true, wantCalls: 1,
		},
		{
			name:   "api returns deleted fork null head repo",
			res:    ResolvedGitHubEvent{Repo: "azylman/aerial", PRNumber: 42, Branch: "dependabot/go/x"},
			ghCode: http.StatusOK, ghBody: `{"number":42,"user":{"login":"dependabot[bot]"},"head":{"ref":"dependabot/go/x","repo":null}}`,
			wantOK: false, wantCalls: 1,
		},
		{
			name:   "api returns cross-repo head",
			res:    ResolvedGitHubEvent{Repo: "azylman/aerial", PRNumber: 42, Branch: "dependabot/go/x"},
			ghCode: http.StatusOK, ghBody: `{"number":42,"user":{"login":"dependabot[bot]"},"head":{"ref":"dependabot/go/x","repo":{"full_name":"evil/aerial","fork":true}}}`,
			wantOK: false, wantCalls: 1,
		},
		{
			name:   "api returns same-repo head in forked repository",
			res:    ResolvedGitHubEvent{Repo: "azylman/aerial", PRNumber: 42, Branch: "dependabot/go/x"},
			ghCode: http.StatusOK, ghBody: `{"number":42,"user":{"login":"dependabot[bot]"},"head":{"ref":"dependabot/go/x","repo":{"full_name":"azylman/aerial","fork":true}}}`,
			wantOK: true, wantCalls: 1,
		},
		{
			name:   "api returns non-dependabot user",
			res:    ResolvedGitHubEvent{Repo: "azylman/aerial", PRNumber: 42, Branch: "dependabot/go/x"},
			ghCode: http.StatusOK, ghBody: `{"number":42,"user":{"login":"evil-user"},"head":{"ref":"dependabot/go/x","repo":{"full_name":"azylman/aerial","fork":false}}}`,
			wantOK: false, wantCalls: 1,
		},
		{
			name:   "api returns non-dependabot branch",
			res:    ResolvedGitHubEvent{Repo: "azylman/aerial", PRNumber: 42, Branch: "dependabot/go/x"},
			ghCode: http.StatusOK, ghBody: `{"number":42,"user":{"login":"dependabot[bot]"},"head":{"ref":"feat/other","repo":{"full_name":"azylman/aerial","fork":false}}}`,
			wantOK: false, wantCalls: 1,
		},
		{
			name:   "valid same-repo dependabot pr registers",
			res:    ResolvedGitHubEvent{Repo: "azylman/aerial", PRNumber: 42, Branch: "dependabot/go/x"},
			prs:    []GitHubCheckRunPR{{Number: 42, Head: GitHubPRRef{Repo: &GitHubPRRepo{ID: 100}}, Base: GitHubPRRef{Repo: &GitHubPRRepo{ID: 100}}}},
			ghCode: http.StatusOK, ghBody: `{"number":42,"user":{"login":"dependabot[bot]"},"head":{"ref":"dependabot/go/x","repo":{"full_name":"azylman/aerial","fork":false}}}`,
			wantOK: true, wantCalls: 1,
		},
		{
			name:      "valid same-repo renovate pr registers for configured bot",
			res:       ResolvedGitHubEvent{Repo: "azylman/aerial", PRNumber: 42, Branch: "renovate/go-minor"},
			prs:       []GitHubCheckRunPR{{Number: 42, Head: GitHubPRRef{Repo: &GitHubPRRepo{ID: 100}}, Base: GitHubPRRef{Repo: &GitHubPRRepo{ID: 100}}}},
			botLogins: []string{"custom-app[bot]"},
			ghCode:    http.StatusOK, ghBody: `{"number":42,"user":{"login":"custom-app[bot]"},"head":{"ref":"renovate/go-minor","repo":{"full_name":"azylman/aerial","fork":false}}}`,
			wantOK: true, wantCalls: 1,
		},
		{
			name:   "renovate branch by unconfigured bot does not register",
			res:    ResolvedGitHubEvent{Repo: "azylman/aerial", PRNumber: 42, Branch: "renovate/go-minor"},
			prs:    []GitHubCheckRunPR{{Number: 42, Head: GitHubPRRef{Repo: &GitHubPRRepo{ID: 100}}, Base: GitHubPRRef{Repo: &GitHubPRRepo{ID: 100}}}},
			ghCode: http.StatusOK, ghBody: `{"number":42,"user":{"login":"aerial-synapse[bot]"},"head":{"ref":"renovate/go-minor","repo":{"full_name":"azylman/aerial","fork":false}}}`,
			wantOK: false, wantCalls: 1,
		},
		{
			name:   "renovate branch by untrusted user does not register",
			res:    ResolvedGitHubEvent{Repo: "azylman/aerial", PRNumber: 42, Branch: "renovate/go-minor"},
			ghCode: http.StatusOK, ghBody: `{"number":42,"user":{"login":"evil-user"},"head":{"ref":"renovate/go-minor","repo":{"full_name":"azylman/aerial","fork":false}}}`,
			wantOK: false, wantCalls: 1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int64
			gh := githubBodyServer(t, tc.ghCode, tc.ghBody, &calls)
			srv := newTestRouter(Config{Bots: defaultOwnerBots, SystemChannelID: sysChan, GitHubAPIURL: gh.URL}, gh.Client(), nil)
			srv.trustedBotLogins = tc.botLogins
			reg, ok, err := srv.dependabotCIHealRegistration(context.Background(), &tc.res, tc.prs)
			require.Equal(t, tc.wantErr, err != nil, "dependabotCIHealRegistration() err = %v, wantErr %v", err, tc.wantErr)
			require.Equal(t, tc.wantOK, ok, "dependabotCIHealRegistration() ok = %v, want %v (reg=%+v)", ok, tc.wantOK, reg)
			if ok {
				assert.Equal(t, reg.TargetID, sysChan)
			}
			assert.Equal(t, tc.wantCalls, calls.Load())
		})
	}
}

type trustedBotCase struct {
	name          string
	login         string
	resolvedLogin string
	want          bool
	wantCalls     int64
}

func runTrustedBotCases(t *testing.T, cfg Config, cases []trustedBotCase, check func(*RouterServer, context.Context, string) bool) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var calls atomic.Int64
			srv := NewRouterServer(fixedConfig(cfg), nil, WithTrustedBotLogins("static-app[bot]"), WithTrustedBotLoginResolver(func(context.Context) string {
				calls.Add(1)
				return tc.resolvedLogin
			}))
			assert.Equal(t, tc.want, check(srv, t.Context(), tc.login))
			assert.Equal(t, tc.wantCalls, calls.Load())
		})
	}
}

func TestConfiguredBotTrust(t *testing.T) {
	t.Parallel()
	cfg := Config{
		GitHubOwner:         "azylman",
		AutoUpdatePRAuthors: []string{"mcarmody"},
	}

	t.Run("self registration trusts resolved custom app bot and skips resolver on static match", func(t *testing.T) {
		t.Parallel()
		tests := []trustedBotCase{
			{name: "custom app bot trusted case-insensitively", login: "My-Aerial-App[bot]", resolvedLogin: "my-aerial-app[bot]", want: true, wantCalls: 1},
			{name: "unconfigured aerial-synapse[bot] rejected after resolver check", login: "aerial-synapse[bot]", resolvedLogin: "my-aerial-app[bot]", want: false, wantCalls: 1},
			{name: "untrusted stranger rejected", login: "evil-stranger", resolvedLogin: "my-aerial-app[bot]", want: false, wantCalls: 1},
			{name: "static configured bot skips resolver", login: "static-app[bot]", resolvedLogin: "my-aerial-app[bot]", want: true, wantCalls: 0},
			{name: "static owner skips resolver", login: "azylman", resolvedLogin: "my-aerial-app[bot]", want: true, wantCalls: 0},
			{name: "static dependabot skips resolver", login: "dependabot[bot]", resolvedLogin: "my-aerial-app[bot]", want: true, wantCalls: 0},
			{name: "static auto-update author skips resolver", login: "mcarmody", resolvedLogin: "my-aerial-app[bot]", want: true, wantCalls: 0},
			{name: "empty resolved login rejects stranger", login: "my-aerial-app[bot]", resolvedLogin: "", want: false, wantCalls: 1},
		}
		runTrustedBotCases(t, cfg, tests, func(srv *RouterServer, ctx context.Context, login string) bool {
			return srv.isTrustedSelfRegistrationAuthor(ctx, login)
		})
	})

	t.Run("roborev comment trust accepts resolved custom app bot", func(t *testing.T) {
		t.Parallel()
		tests := []trustedBotCase{
			{name: "custom app bot trusted", login: "my-aerial-app[bot]", resolvedLogin: "my-aerial-app[bot]", want: true, wantCalls: 1},
			{name: "unconfigured aerial-synapse[bot] rejected after resolver check", login: "aerial-synapse[bot]", resolvedLogin: "my-aerial-app[bot]", want: false, wantCalls: 1},
			{name: "untrusted stranger rejected", login: "evil-stranger", resolvedLogin: "my-aerial-app[bot]", want: false, wantCalls: 1},
			{name: "static github-actions[bot] skips resolver", login: "github-actions[bot]", resolvedLogin: "my-aerial-app[bot]", want: true, wantCalls: 0},
			{name: "static configured bot skips resolver", login: "static-app[bot]", resolvedLogin: "my-aerial-app[bot]", want: true, wantCalls: 0},
			{name: "static owner skips resolver", login: "azylman", resolvedLogin: "my-aerial-app[bot]", want: true, wantCalls: 0},
		}
		runTrustedBotCases(t, cfg, tests, func(srv *RouterServer, ctx context.Context, login string) bool {
			return srv.isTrustedRoboRevCommentAuthor(ctx, login)
		})
	})

	t.Run("renovate branch detection accepts resolved custom app bot", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name          string
			branch        string
			login         string
			resolvedLogin string
			want          bool
			wantCalls     int64
		}{
			{name: "renovate branch with custom app bot trusted", branch: "renovate/go-minor", login: "my-aerial-app[bot]", resolvedLogin: "my-aerial-app[bot]", want: true, wantCalls: 1},
			{name: "renovate branch with refs/heads and custom app bot trusted", branch: "refs/heads/renovate/go-minor", login: "My-Aerial-App[bot]", resolvedLogin: "my-aerial-app[bot]", want: true, wantCalls: 1},
			{name: "renovate branch with static configured bot skips resolver", branch: "renovate/go-minor", login: "static-app[bot]", resolvedLogin: "my-aerial-app[bot]", want: true, wantCalls: 0},
			{name: "renovate branch with unconfigured aerial-synapse[bot] rejected", branch: "renovate/go-minor", login: "aerial-synapse[bot]", resolvedLogin: "my-aerial-app[bot]", want: false, wantCalls: 1},
			{name: "renovate branch with untrusted stranger rejected", branch: "renovate/go-minor", login: "evil-stranger", resolvedLogin: "my-aerial-app[bot]", want: false, wantCalls: 1},
			{name: "dependabot branch with dependabot[bot] skips resolver", branch: "dependabot/go/x", login: "dependabot[bot]", resolvedLogin: "my-aerial-app[bot]", want: true, wantCalls: 0},
			{name: "dependabot branch with custom app bot rejected without resolver", branch: "dependabot/go/x", login: "my-aerial-app[bot]", resolvedLogin: "my-aerial-app[bot]", want: false, wantCalls: 0},
			{name: "feature branch rejected without resolver", branch: "feat/other", login: "my-aerial-app[bot]", resolvedLogin: "my-aerial-app[bot]", want: false, wantCalls: 0},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				var calls atomic.Int64
				srv := NewRouterServer(fixedConfig(cfg), nil, WithTrustedBotLogins("static-app[bot]"), WithTrustedBotLoginResolver(func(context.Context) string {
					calls.Add(1)
					return tc.resolvedLogin
				}))
				assert.Equal(t, tc.want, srv.isAutomatedDepAuthorForBranch(t.Context(), tc.branch, tc.login))
				assert.Equal(t, tc.wantCalls, calls.Load())

				payload := GitHubPullRequestPayload{}
				payload.Repository.FullName = "azylman/aerial"
				payload.PullRequest.Head = GitHubPRRef{Ref: tc.branch, Repo: &GitHubPRRepo{FullName: "azylman/aerial"}}
				payload.PullRequest.User.Login = tc.login
				assert.Equal(t, tc.want, srv.isDependabotPR(t.Context(), payload))
			})
		}
	})

	t.Run("WithTrustedBotLogins static option trusts custom bot", func(t *testing.T) {
		t.Parallel()
		srv := NewRouterServer(fixedConfig(cfg), nil, WithTrustedBotLogins("custom-bot[bot]"))
		assert.True(t, srv.isTrustedSelfRegistrationAuthor(t.Context(), "custom-bot[bot]"))
		assert.True(t, srv.isTrustedRoboRevCommentAuthor(t.Context(), "custom-bot[bot]"))
		assert.True(t, srv.isAutomatedDepAuthorForBranch(t.Context(), "renovate/deps", "custom-bot[bot]"))
		assert.False(t, srv.isTrustedSelfRegistrationAuthor(t.Context(), "stranger"))
	})
}

func TestNewTrustedBotLoginResolver(t *testing.T) {
	t.Parallel()
	keyPEM := testAppKeyPEM(t)

	t.Run("missing or invalid app credentials returns nil", func(t *testing.T) {
		t.Parallel()
		assert.Nil(t, newTrustedBotLoginResolver(t.Context(), "", keyPEM, "", nil))
		assert.Nil(t, newTrustedBotLoginResolver(t.Context(), "not-a-number", keyPEM, "", nil))
		assert.Nil(t, newTrustedBotLoginResolver(t.Context(), "7", "", "", nil))
	})

	t.Run("valid credentials warm and resolve app slug", func(t *testing.T) {
		t.Parallel()
		var calls atomic.Int64
		gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			assert.Equal(t, "/app", r.URL.Path)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"slug":"custom-synapse"}`))
		}))
		t.Cleanup(gh.Close)

		fn := newTrustedBotLoginResolver(t.Context(), "7", keyPEM, gh.URL, gh.Client())
		require.NotNil(t, fn)
		assert.Equal(t, "custom-synapse[bot]", fn(t.Context()))
		assert.Equal(t, int64(1), calls.Load())
	})

	t.Run("transient lookup failure returns empty login without failing startup", func(t *testing.T) {
		t.Parallel()
		var calls atomic.Int64
		gh := githubBodyServer(t, http.StatusBadGateway, `{}`, &calls)

		fn := newTrustedBotLoginResolver(t.Context(), "7", keyPEM, gh.URL, gh.Client())
		require.NotNil(t, fn)
		assert.Equal(t, "", fn(t.Context()))
		assert.Equal(t, int64(1), calls.Load())
	})
}
