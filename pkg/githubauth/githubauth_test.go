package githubauth

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// t0 is 2026-11-21T12:00:00Z (unix 1795262400).
var t0 = time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)

var testKey = sync.OnceValue(func() *rsa.PrivateKey {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return k
})

// pemFixture returns the PEM text for a named key fixture.
func pemFixture(kind string) string {
	switch kind {
	case "pkcs1":
		return string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(testKey())}))
	case "pkcs8":
		der, err := x509.MarshalPKCS8PrivateKey(testKey())
		if err != nil {
			panic(err)
		}
		return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	case "ec":
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			panic(err)
		}
		der, err := x509.MarshalPKCS8PrivateKey(k)
		if err != nil {
			panic(err)
		}
		return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	case "garbage-pem":
		return "-----BEGIN RSA PRIVATE " + "KEY-----\neyJhbGciOiJSUzI1NiJ9\n-----END RSA PRIVATE " + "KEY-----\n"
	default:
		return kind
	}
}

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type fakeMetrics struct {
	mu        sync.Mutex
	requests  map[string]int
	remaining map[string]float64
	mints     map[string]int
}

func newFakeMetrics() *fakeMetrics {
	return &fakeMetrics{requests: map[string]int{}, remaining: map[string]float64{}, mints: map[string]int{}}
}

func (m *fakeMetrics) IncRequest(source string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.requests[source]++
}

func (m *fakeMetrics) SetRateLimitRemaining(source string, v float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.remaining[source] = v
}

func (m *fakeMetrics) IncTokenMint(result string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mints[result]++
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func newTestLogger() (*slog.Logger, *syncBuffer) {
	buf := &syncBuffer{}
	return slog.New(slog.NewTextHandler(buf, nil)), buf
}

func assertNoSecrets(t *testing.T, label, text string) {
	t.Helper()
	for _, marker := range []string{"eyJ", "ghs_", "BEGIN"} {
		require.NotContains(t, text, marker, "%s leaks %q", label, marker)
	}
}

type mintReply struct {
	status int
	body   string
}

// newMintServer serves POST /app/installations/42/access_tokens, answering
// call i with replies[min(i, len-1)] after verifying the App JWT.
func newMintServer(t *testing.T, replies []mintReply) *httptest.Server {
	t.Helper()
	var calls atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/app/installations/42/access_tokens" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if !validJWT(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")) {
			http.Error(w, "bad jwt", http.StatusUnauthorized)
			return
		}
		i := int(calls.Add(1)) - 1
		if i >= len(replies) {
			i = len(replies) - 1
		}
		w.WriteHeader(replies[i].status)
		_, _ = w.Write([]byte(replies[i].body))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func validJWT(jwt string) bool {
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		return false
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	return rsa.VerifyPKCS1v15(&testKey().PublicKey, crypto.SHA256, digest[:], sig) == nil
}

const (
	tok1Body = `{"token":"tok-1","expires_at":"2026-11-21T13:00:00Z"}`
	tok2Body = `{"token":"tok-2","expires_at":"2026-11-21T14:00:00Z"}`
	leakBody = `{"message":"Bad credentials ghs_leaked eyJleaked"}`
)

func TestSignJWT(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		appID      int64
		now        time.Time
		wantClaims string
	}{
		{"t0", 12345, t0, `{"iat":1795262340,"exp":1795262700,"iss":"12345"}`},
		{"epoch plus 100s", 7, time.Unix(100, 0), `{"iat":40,"exp":400,"iss":"7"}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			jwt, err := signJWT(testKey(), tc.appID, tc.now)
			require.NoError(t, err, "signJWT()")
			parts := strings.Split(jwt, ".")
			require.Len(t, parts, 3, "jwt parts")
			require.Equal(t, "eyJhbGciOiJSUzI1NiIsInR5cCI6IkpXVCJ9", parts[0], "header")
			claims, err := base64.RawURLEncoding.DecodeString(parts[1])
			require.NoError(t, err, "decode claims")
			require.Equal(t, tc.wantClaims, string(claims), "claims")
			require.True(t, validJWT(jwt), "signature does not verify")
		})
	}
}

func TestSignAppJWT(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		appID      int64
		pemKind    string
		now        time.Time
		wantClaims string
		wantErr    string
	}{
		{
			name:       "valid pkcs1",
			appID:      12345,
			pemKind:    "pkcs1",
			now:        t0,
			wantClaims: `{"iat":1795262340,"exp":1795262700,"iss":"12345"}`,
		},
		{
			name:    "zero app id",
			appID:   0,
			pemKind: "pkcs1",
			now:     t0,
			wantErr: "app id must be positive",
		},
		{
			name:    "invalid pem",
			appID:   12345,
			pemKind: "garbage-pem",
			now:     t0,
			wantErr: "neither PKCS#1 nor PKCS#8",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			jwt, err := SignAppJWT(tc.appID, pemFixture(tc.pemKind), tc.now)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				assertNoSecrets(t, "error", err.Error())
				return
			}
			require.NoError(t, err)
			parts := strings.Split(jwt, ".")
			require.Len(t, parts, 3)
			claims, err := base64.RawURLEncoding.DecodeString(parts[1])
			require.NoError(t, err)
			require.Equal(t, tc.wantClaims, string(claims))
			require.True(t, validJWT(jwt))
		})
	}
}

func TestResolveAppBotLogin(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name      string
		appID     int64
		pemKind   string
		status    int
		body      string
		wantLogin string
		wantErr   string
	}{
		{
			name:      "resolves valid slug",
			appID:     12345,
			pemKind:   "pkcs1",
			status:    http.StatusOK,
			body:      `{"slug":"my-custom-app"}`,
			wantLogin: "my-custom-app[bot]",
		},
		{
			name:    "zero app id rejected",
			appID:   0,
			pemKind: "pkcs1",
			wantErr: "app id must be positive",
		},
		{
			name:    "invalid pem rejected",
			appID:   12345,
			pemKind: "garbage-pem",
			wantErr: "neither PKCS#1 nor PKCS#8",
		},
		{
			name:    "non-200 status rejected without body leak",
			appID:   12345,
			pemKind: "pkcs1",
			status:  http.StatusUnauthorized,
			body:    leakBody,
			wantErr: "app lookup returned status 401",
		},
		{
			name:    "invalid json rejected",
			appID:   12345,
			pemKind: "pkcs1",
			status:  http.StatusOK,
			body:    `{not-json`,
			wantErr: "decode app lookup response",
		},
		{
			name:    "empty slug rejected",
			appID:   12345,
			pemKind: "pkcs1",
			status:  http.StatusOK,
			body:    `{"slug":""}`,
			wantErr: "invalid slug",
		},
		{
			name:    "slug with whitespace rejected",
			appID:   12345,
			pemKind: "pkcs1",
			status:  http.StatusOK,
			body:    `{"slug":"bad slug"}`,
			wantErr: "invalid slug",
		},
		{
			name:    "slug with slash rejected",
			appID:   12345,
			pemKind: "pkcs1",
			status:  http.StatusOK,
			body:    `{"slug":"org/app"}`,
			wantErr: "invalid slug",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/app", r.URL.Path)
				auth := r.Header.Get("Authorization")
				assert.True(t, strings.HasPrefix(auth, "Bearer "))
				assert.True(t, validJWT(strings.TrimPrefix(auth, "Bearer ")))
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			got, err := ResolveAppBotLogin(t.Context(), AppConfig{
				AppID:         tc.appID,
				PrivateKeyPEM: pemFixture(tc.pemKind),
				APIURL:        srv.URL,
			}, srv.Client(), func() time.Time { return now })
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				assertNoSecrets(t, "error", err.Error())
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantLogin, got)
		})
	}
}

func TestAppBotLoginResolver_CacheAndBackoff(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 4, 15, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	calls := 0
	statuses := []int{http.StatusServiceUnavailable, http.StatusOK}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		idx := calls
		calls++
		mu.Unlock()
		status := statuses[len(statuses)-1]
		if idx < len(statuses) {
			status = statuses[idx]
		}
		w.WriteHeader(status)
		if status == http.StatusOK {
			_, _ = w.Write([]byte(`{"slug":"cluster-app"}`))
		} else {
			_, _ = w.Write([]byte(leakBody))
		}
	}))
	defer srv.Close()

	resolver := NewAppBotLoginResolver(AppConfig{
		AppID:         12345,
		PrivateKeyPEM: pemFixture("pkcs1"),
		APIURL:        srv.URL,
	}, srv.Client(), func() time.Time { return now })

	cachedLogin := func(r *AppBotLoginResolver) string {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.login
	}

	assert.Empty(t, cachedLogin(resolver))

	// First call fails -> enters 60s backoff.
	_, err := resolver.Resolve(t.Context())
	require.ErrorContains(t, err, "status 503")
	assertNoSecrets(t, "error", err.Error())
	assert.Empty(t, cachedLogin(resolver))

	// Within 60s backoff -> returns cached error without hitting server again.
	now = now.Add(30 * time.Second)
	_, err = resolver.Resolve(t.Context())
	require.ErrorContains(t, err, "status 503")
	mu.Lock()
	assert.Equal(t, 1, calls)
	mu.Unlock()

	// After 60s backoff -> retries and caches permanently.
	now = now.Add(31 * time.Second)
	login, err := resolver.Resolve(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "cluster-app[bot]", login)
	assert.Equal(t, "cluster-app[bot]", cachedLogin(resolver))

	// Subsequent calls return cached login without hitting server again.
	now = now.Add(24 * time.Hour)
	login, err = resolver.Resolve(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "cluster-app[bot]", login)
	mu.Lock()
	assert.Equal(t, 2, calls)
	mu.Unlock()
}

func TestAppBotLoginResolver_NilAndCanceledContext(t *testing.T) {
	t.Parallel()
	var nilResolver *AppBotLoginResolver
	_, err := nilResolver.Resolve(t.Context())
	require.ErrorContains(t, err, "nil app bot login resolver")

	// Cancelled context does not trigger backoff.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"slug":"retry-app"}`))
	}))
	defer srv.Close()

	resolver := NewAppBotLoginResolver(AppConfig{
		AppID:         12345,
		PrivateKeyPEM: pemFixture("pkcs1"),
		APIURL:        srv.URL,
	}, srv.Client(), nil)

	cancelledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = resolver.Resolve(cancelledCtx)
	require.ErrorIs(t, err, context.Canceled)

	login, err := resolver.Resolve(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "retry-app[bot]", login)

	// Invalid URL exercises request-build error branch.
	_, err = ResolveAppBotLogin(t.Context(), AppConfig{
		AppID:         12345,
		PrivateKeyPEM: pemFixture("pkcs1"),
		APIURL:        "://bad-url",
	}, nil, nil)
	require.ErrorContains(t, err, "build app lookup request")
}

func TestNewAppTokenSource(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		appID          int64
		installationID int64
		pemKind        string
		wantErr        string
	}{
		{"pkcs1", 1, 42, "pkcs1", ""},
		{"pkcs8", 1, 42, "pkcs8", ""},
		{"ecdsa key", 1, 42, "ec", "not RSA"},
		{"not pem", 1, 42, "eyJnot-a-key ghs_x", "not PEM encoded"},
		{"garbage pem body", 1, 42, "garbage-pem", "neither PKCS#1 nor PKCS#8"},
		{"empty pem", 1, 42, "", "not PEM encoded"},
		{"zero app id", 0, 42, "pkcs1", "app id must be positive"},
		{"zero installation id", 1, 0, "pkcs1", "installation id must be positive"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			src, err := NewAppTokenSource(AppConfig{
				AppID:          tc.appID,
				InstallationID: tc.installationID,
				PrivateKeyPEM:  pemFixture(tc.pemKind),
			}, nil, nil, "")
			if tc.wantErr == "" {
				require.NoError(t, err, "NewAppTokenSource()")
				require.NotNil(t, src, "NewAppTokenSource()")
				return
			}
			require.ErrorContains(t, err, tc.wantErr, "NewAppTokenSource()")
			assertNoSecrets(t, "error", err.Error())
		})
	}
}

type tokenStep struct {
	advance    time.Duration
	invalidate string
	cancel     bool
	concurrent int
	wantValue  string
	wantSource string
	wantErr    bool
}

func TestAppTokenSourceToken(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		replies   []mintReply
		pat       string
		steps     []tokenStep
		wantMints map[string]int
		wantLog   string
	}{
		{
			name:    "caches until five minutes before expiry",
			replies: []mintReply{{201, tok1Body}, {201, tok2Body}},
			steps: []tokenStep{
				{wantValue: "tok-1", wantSource: "app"},
				{advance: 54 * time.Minute, wantValue: "tok-1", wantSource: "app"},
				{advance: 2 * time.Minute, wantValue: "tok-2", wantSource: "app"},
			},
			wantMints: map[string]int{"success": 2},
		},
		{
			name:    "mint failure falls back to PAT for 60s",
			replies: []mintReply{{500, leakBody}, {201, tok2Body}},
			pat:     "pat-x",
			steps: []tokenStep{
				{wantValue: "pat-x", wantSource: "pat"},
				{advance: 59 * time.Second, wantValue: "pat-x", wantSource: "pat"},
				{advance: time.Second, wantValue: "tok-2", wantSource: "app"},
			},
			wantMints: map[string]int{"error": 1, "success": 1},
			wantLog:   "mint returned status 500",
		},
		{
			name:      "mint failure without PAT errors",
			replies:   []mintReply{{403, leakBody}},
			steps:     []tokenStep{{wantErr: true}, {advance: time.Second, wantErr: true}},
			wantMints: map[string]int{"error": 1},
			wantLog:   "mint returned status 403",
		},
		{
			name:    "invalidate drops only the matching token",
			replies: []mintReply{{201, tok1Body}, {201, tok2Body}},
			steps: []tokenStep{
				{wantValue: "tok-1", wantSource: "app"},
				{invalidate: "other", wantValue: "tok-1", wantSource: "app"},
				{invalidate: "tok-1", wantValue: "tok-2", wantSource: "app"},
			},
			wantMints: map[string]int{"success": 2},
		},
		{
			name:      "malformed mint body falls back",
			replies:   []mintReply{{201, `{"token":"ghs_partial"`}},
			pat:       "pat-x",
			steps:     []tokenStep{{wantValue: "pat-x", wantSource: "pat"}},
			wantMints: map[string]int{"error": 1},
			wantLog:   "decode mint response",
		},
		{
			name:      "mint body without expiry falls back",
			replies:   []mintReply{{201, `{"token":"ghs_noexpiry"}`}},
			pat:       "pat-x",
			steps:     []tokenStep{{wantValue: "pat-x", wantSource: "pat"}},
			wantMints: map[string]int{"error": 1},
			wantLog:   "missing token or expires_at",
		},
		{
			name:    "canceled context does not arm backoff",
			replies: []mintReply{{201, tok1Body}},
			pat:     "pat-x",
			steps: []tokenStep{
				{cancel: true, wantErr: true},
				{wantValue: "tok-1", wantSource: "app"},
			},
			wantMints: map[string]int{"error": 1, "success": 1},
		},
		{
			name:      "concurrent callers share one mint",
			replies:   []mintReply{{201, tok1Body}, {201, tok2Body}},
			steps:     []tokenStep{{concurrent: 16, wantValue: "tok-1", wantSource: "app"}},
			wantMints: map[string]int{"success": 1},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := newMintServer(t, tc.replies)
			clock := &fakeClock{t: t0}
			metrics := newFakeMetrics()
			logger, logs := newTestLogger()
			src, err := NewAppTokenSource(AppConfig{
				AppID:          12345,
				InstallationID: 42,
				PrivateKeyPEM:  pemFixture("pkcs1"),
				APIURL:         srv.URL + "/",
				Logger:         logger,
				Metrics:        metrics,
			}, srv.Client(), clock.Now, tc.pat)
			require.NoError(t, err, "NewAppTokenSource()")
			for i, st := range tc.steps {
				runTokenStep(t, src, clock, i, st)
			}
			metrics.mu.Lock()
			assertCounts(t, "mint metrics", metrics.mints, tc.wantMints)
			metrics.mu.Unlock()
			out := logs.String()
			require.Contains(t, out, tc.wantLog, "logs")
			assertNoSecrets(t, "logs", out)
		})
	}
}

// runTokenStep advances the clock, applies the step's Invalidate, then calls
// Token (concurrently when st.concurrent > 1) and checks every result.
func runTokenStep(t *testing.T, src TokenSource, clock *fakeClock, i int, st tokenStep) {
	t.Helper()
	clock.Advance(st.advance)
	if st.invalidate != "" {
		src.Invalidate(st.invalidate)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if st.cancel {
		cancel()
	}
	n := max(st.concurrent, 1)
	values := make([]string, n)
	sources := make([]string, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for j := range n {
		wg.Go(func() { values[j], sources[j], errs[j] = src.Token(ctx) })
	}
	wg.Wait()
	for j := range n {
		if st.wantErr {
			require.Error(t, errs[j], "step %d: Token()", i)
			assertNoSecrets(t, "error", errs[j].Error())
		} else {
			require.NoError(t, errs[j], "step %d: Token()", i)
		}
		require.Equal(t, st.wantValue, values[j], "step %d: Token() value", i)
		require.Equal(t, st.wantSource, sources[j], "step %d: Token() source", i)
	}
}

func assertCounts[V int | float64](t *testing.T, label string, got, want map[string]V) {
	t.Helper()
	require.Len(t, got, len(want), "%s = %v, want %v", label, got, want)
	for k, v := range want {
		require.Contains(t, got, k, "%s = %v, want %v", label, got, want)
		require.Equal(t, v, got[k], "%s = %v, want %v", label, got, want)
	}
}

func TestNewStaticTokenSource(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		pat        string
		invalidate string
		wantValue  string
	}{
		{"trims whitespace", "  pat-a \n", "pat-a", "pat-a"},
		{"empty means unauthenticated", "", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			src := NewStaticTokenSource(tc.pat)
			src.Invalidate(tc.invalidate)
			value, source, err := src.Token(context.Background())
			require.NoError(t, err, "Token()")
			require.Equal(t, tc.wantValue, value, "Token() value")
			require.Equal(t, "pat", source, "Token() source")
		})
	}
}

func TestNewTokenSourceFromValues(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		appID          string
		installationID string
		pemKind        string
		pat            string
		wantValue      string
		wantSource     string
		wantLog        string
	}{
		{"no app config uses PAT", "", "", "", "pat-a", "pat-a", "pat", ""},
		{"whitespace-only app config uses PAT", " ", "\n", " ", "pat-a", "pat-a", "pat", ""},
		{"missing key", "12345", "42", "", "pat-a", "pat-a", "pat", "missing=GITHUB_APP_PRIVATE_KEY"},
		{"missing ids", "", "", "pkcs1", "pat-a", "pat-a", "pat", "missing=GITHUB_APP_ID,GITHUB_APP_INSTALLATION_ID"},
		{"non-numeric app id", "abc", "42", "pkcs1", "pat-a", "pat-a", "pat", "GITHUB_APP_ID is not an integer"},
		{"non-numeric installation id", "12345", "x42", "pkcs1", "pat-a", "pat-a", "pat", "GITHUB_APP_INSTALLATION_ID is not an integer"},
		{"bad pem", "12345", "42", "garbage-pem", "pat-a", "pat-a", "pat", "neither PKCS#1 nor PKCS#8"},
		{"zero app id", "0", "42", "pkcs8", "pat-a", "pat-a", "pat", "app id must be positive"},
		{"full app config mints", " 12345 ", "42", "pkcs8", "pat-a", "tok-1", "app", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := newMintServer(t, []mintReply{{201, tok1Body}})
			logger, logs := newTestLogger()
			clock := &fakeClock{t: t0}
			src := NewTokenSourceFromValues(tc.appID, tc.installationID, pemFixture(tc.pemKind), tc.pat, FromValuesOptions{
				APIURL: srv.URL,
				Client: srv.Client(),
				Now:    clock.Now,
				Logger: logger,
			})
			value, source, err := src.Token(context.Background())
			require.NoError(t, err, "Token()")
			require.Equal(t, tc.wantValue, value, "Token() value")
			require.Equal(t, tc.wantSource, source, "Token() source")
			out := logs.String()
			if tc.wantLog == "" {
				require.Empty(t, out, "unexpected logs")
			}
			require.Contains(t, out, tc.wantLog, "logs")
			assertNoSecrets(t, "logs", out)
		})
	}
}

func TestNewTrustedBotLoginResolver(t *testing.T) {
	t.Parallel()
	keyPEM := pemFixture("pkcs1")

	t.Run("missing or invalid app credentials returns nil", func(t *testing.T) {
		t.Parallel()
		assert.Nil(t, NewTrustedBotLoginResolver(t.Context(), "", keyPEM, "", nil, nil))
		assert.Nil(t, NewTrustedBotLoginResolver(t.Context(), "not-a-number", keyPEM, "", nil, nil))
		assert.Nil(t, NewTrustedBotLoginResolver(t.Context(), "0", keyPEM, "", nil, nil))
		assert.Nil(t, NewTrustedBotLoginResolver(t.Context(), "7", "", "", nil, nil))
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

		logger, logs := newTestLogger()
		fn := NewTrustedBotLoginResolver(t.Context(), "7", keyPEM, gh.URL, gh.Client(), logger)
		require.NotNil(t, fn)
		assert.Equal(t, "custom-synapse[bot]", fn(t.Context()))
		assert.Equal(t, int64(1), calls.Load())
		assert.Contains(t, logs.String(), "custom-synapse[bot]")
	})

	t.Run("transient lookup failure returns empty login without failing startup", func(t *testing.T) {
		t.Parallel()
		var calls atomic.Int64
		gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			w.WriteHeader(http.StatusBadGateway)
		}))
		t.Cleanup(gh.Close)

		logger, logs := newTestLogger()
		fn := NewTrustedBotLoginResolver(t.Context(), "7", keyPEM, gh.URL, gh.Client(), logger)
		require.NotNil(t, fn)
		assert.Empty(t, fn(t.Context()))
		assert.Equal(t, int64(1), calls.Load())
		assert.Contains(t, logs.String(), "github app bot login lookup failed")
	})
}
