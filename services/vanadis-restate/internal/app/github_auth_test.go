package app

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	"github.com/stretchr/testify/require"
)

func TestParseGitHubCredential(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		data        string
		readErr     error
		last        string
		want        string
		wantProblem string
	}{
		{name: "missing file selects app", readErr: fs.ErrNotExist, last: "pat", want: "app"},
		{name: "unreadable file keeps last", readErr: fs.ErrPermission, last: "pat", want: "pat", wantProblem: "read config: permission denied"},
		{name: "unset key selects app", data: "deploy_ui_url: x\n", last: "pat", want: "app"},
		{name: "empty section selects app", data: "vanadis_restate: {}\n", last: "pat", want: "app"},
		{name: "blank value selects app", data: "vanadis_restate:\n  github_credential: \" \"\n", last: "pat", want: "app"},
		{name: "app", data: "vanadis_restate:\n  github_credential: app\n", last: "pat", want: "app"},
		{name: "pat", data: "vanadis_restate:\n  github_credential: pat\n", last: "app", want: "pat"},
		{name: "value is case insensitive", data: "vanadis_restate:\n  github_credential: \" PAT \"\n", last: "app", want: "pat"},
		{name: "invalid value keeps last", data: "vanadis_restate:\n  github_credential: oauth\n", last: "pat", want: "pat", wantProblem: `github_credential "oauth" is not app or pat`},
		{name: "bad yaml keeps last", data: "vanadis_restate: [\n", last: "pat", want: "pat", wantProblem: "parse config: yaml: line 1: did not find expected node content"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, problem := parseGitHubCredential([]byte(tc.data), tc.readErr, tc.last)
			require.Equal(t, tc.want, got)
			require.Equal(t, tc.wantProblem, problem)
		})
	}
}

// staticConfigFile serves one fixed read result.
type staticConfigFile struct {
	data string
	err  error
}

func (f staticConfigFile) read(string) ([]byte, error) { return []byte(f.data), f.err }

func TestReadServiceSettings(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		file    staticConfigFile
		want    ServiceSettings
		wantErr string
	}{
		{name: "owner set", file: staticConfigFile{data: "vanadis_restate:\n  github_owner: acme\n"}, want: ServiceSettings{GitHubOwner: "acme"}},
		{name: "owner trimmed", file: staticConfigFile{data: "vanadis_restate:\n  github_owner: \" acme/ \"\n"}, want: ServiceSettings{GitHubOwner: "acme"}},
		{name: "owner beside credential", file: staticConfigFile{data: "vanadis_restate:\n  github_credential: pat\n  github_owner: agent-alpha\n"}, want: ServiceSettings{GitHubOwner: "agent-alpha"}},
		{name: "app ids as yaml ints", file: staticConfigFile{data: "vanadis_restate:\n  github_owner: acme\n  github_app_id: 1111\n  github_app_installation_id: 2222\n"}, want: ServiceSettings{GitHubOwner: "acme", GitHubAppID: "1111", GitHubAppInstallationID: "2222"}},
		{name: "app ids as trimmed strings", file: staticConfigFile{data: "vanadis_restate:\n  github_owner: acme\n  github_app_id: \" 1111 \"\n  github_app_installation_id: \"2222\"\n"}, want: ServiceSettings{GitHubOwner: "acme", GitHubAppID: "1111", GitHubAppInstallationID: "2222"}},
		{name: "non-integer app id passes through", file: staticConfigFile{data: "vanadis_restate:\n  github_owner: acme\n  github_app_id: not-a-number\n"}, want: ServiceSettings{GitHubOwner: "acme", GitHubAppID: "not-a-number"}},
		{name: "owner unset", file: staticConfigFile{data: "vanadis_restate:\n  github_credential: app\n  github_app_id: 1111\n"}, wantErr: "vanadis_restate.github_owner is not set in /cfg/vanadis.yaml"},
		{name: "owner blank", file: staticConfigFile{data: "vanadis_restate:\n  github_owner: \" / \"\n"}, wantErr: "vanadis_restate.github_owner is not set in /cfg/vanadis.yaml"},
		{name: "missing file", file: staticConfigFile{err: fs.ErrNotExist}, wantErr: "read service config /cfg/vanadis.yaml: file does not exist"},
		{name: "bad yaml", file: staticConfigFile{data: "vanadis_restate: [\n"}, wantErr: "parse service config /cfg/vanadis.yaml: yaml: line 1: did not find expected node content"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ReadServiceSettings("/cfg/vanadis.yaml", tc.file.read)
			require.Equal(t, tc.want, got)
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.EqualError(t, err, tc.wantErr)
		})
	}
}

func TestConfigWithServiceSettings(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name               string
		settings           ServiceSettings
		wantAppID          string
		wantInstallationID string
	}{
		{name: "yaml ids applied", settings: ServiceSettings{GitHubOwner: "acme", GitHubAppID: "1111", GitHubAppInstallationID: "2222"}, wantAppID: "1111", wantInstallationID: "2222"},
		{name: "empty yaml clears prior ids", settings: ServiceSettings{GitHubOwner: "acme"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			base := Config{GitHubAppID: "9991", GitHubAppInstallationID: "9992", GitHubAppPrivateKey: "pem-text", GitHubToken: "pat-x"}
			got := base.WithServiceSettings(tc.settings)
			want := base
			want.GitHubOwner = "acme"
			want.GitHubAppID = tc.wantAppID
			want.GitHubAppInstallationID = tc.wantInstallationID
			require.Equal(t, want, got)
		})
	}
}

// fakeConfigFile serves a sequence of file reads; the last one repeats.
type fakeConfigFile struct {
	mu    sync.Mutex
	reads []string
	calls int
}

func (f *fakeConfigFile) read(string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	data := f.reads[min(f.calls, len(f.reads)-1)]
	f.calls++
	if data == "<missing>" {
		return nil, fs.ErrNotExist
	}
	return []byte(data), nil
}

func TestCredentialSettingCurrent(t *testing.T) {
	t.Parallel()
	const patYAML = "vanadis_restate:\n  github_credential: pat\n"
	const appYAML = "vanadis_restate:\n  github_credential: app\n"
	const badYAML = "vanadis_restate:\n  github_credential: nope\n"
	tests := []struct {
		name      string
		reads     []string
		advance   time.Duration
		want      []string
		wantCalls int
	}{
		{name: "missing file defaults to app", reads: []string{"<missing>"}, advance: time.Second, want: []string{"app", "app"}, wantCalls: 1},
		{name: "cached within the reload interval", reads: []string{patYAML, appYAML}, advance: 29 * time.Second, want: []string{"pat", "pat"}, wantCalls: 1},
		{name: "hot reload after the interval", reads: []string{patYAML, appYAML}, advance: 30 * time.Second, want: []string{"pat", "app"}, wantCalls: 2},
		{name: "invalid reload keeps last good", reads: []string{patYAML, badYAML}, advance: time.Minute, want: []string{"pat", "pat"}, wantCalls: 2},
		{name: "invalid first read keeps the app default", reads: []string{badYAML}, advance: time.Minute, want: []string{"app", "app"}, wantCalls: 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			file := &fakeConfigFile{reads: tc.reads}
			now := time.Date(2026, 11, 21, 20, 0, 0, 0, time.UTC)
			setting := newCredentialSetting("/cfg/vanadis.yaml", file.read, func() time.Time { return now }, slog.New(slog.DiscardHandler))
			first := setting.Current()
			now = now.Add(tc.advance)
			got := []string{first, setting.Current()}
			require.Equal(t, tc.want, got)
			require.Equal(t, tc.wantCalls, file.calls)
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func newTestAppKeyPEM(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	return string(pem.EncodeToMemory(&pem.Block{Type: "RSA " + "PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
}

func TestGitHubHTTPClientCredential(t *testing.T) {
	t.Parallel()
	keyPEM := newTestAppKeyPEM(t)
	tests := []struct {
		name       string
		appEnv     bool
		pat        string
		mintStatus int
		choice     string
		target     string
		// appID overrides the App ID (default 12345) when appEnv is set.
		appID     string
		wantAuth  string
		wantMints int
	}{
		{name: "app env unset with app setting uses the pat", pat: "pat-1", choice: "app", target: "https://api.github.com/repos/o/r", wantAuth: "Bearer pat-1"},
		{name: "app env unset with pat setting uses the pat", pat: "pat-1", choice: "pat", target: "https://api.github.com/repos/o/r", wantAuth: "Bearer pat-1"},
		{name: "app env unset without a pat is unauthenticated", choice: "app", target: "https://api.github.com/repos/o/r"},
		{name: "app setting uses the minted installation token", appEnv: true, pat: "pat-1", mintStatus: 201, choice: "app", target: "https://api.github.com/repos/o/r", wantAuth: "Bearer ghs_minted", wantMints: 1},
		{name: "pat setting skips the app", appEnv: true, pat: "pat-1", mintStatus: 201, choice: "pat", target: "https://api.github.com/repos/o/r", wantAuth: "Bearer pat-1"},
		{name: "failed mint falls back to the pat", appEnv: true, pat: "pat-1", mintStatus: 500, choice: "app", target: "https://api.github.com/repos/o/r", wantAuth: "Bearer pat-1", wantMints: 1},
		{name: "non-integer app id falls back to the pat", appEnv: true, appID: "not-a-number", pat: "pat-1", mintStatus: 201, choice: "app", target: "https://api.github.com/repos/o/r", wantAuth: "Bearer pat-1"},
		{name: "other hosts never carry a credential", appEnv: true, pat: "pat-1", mintStatus: 201, choice: "app", target: "https://blob.example.com/log"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			mints := 0
			mintClient := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				mu.Lock()
				mints++
				mu.Unlock()
				body := `{"token":"ghs_minted","expires_at":"2099-01-01T00:00:00Z"}`
				if tc.mintStatus != http.StatusCreated {
					body = `{"message":"boom"}`
				}
				return &http.Response{StatusCode: tc.mintStatus, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}, Request: r}, nil
			})}
			vals := gitHubAuthValues{PAT: tc.pat}
			if tc.appEnv {
				vals.AppID, vals.InstallationID, vals.PrivateKeyPEM = "12345", "678", keyPEM
				if tc.appID != "" {
					vals.AppID = tc.appID
				}
			}
			choice := tc.choice
			src := newGitHubTokenSource(vals, func() string { return choice }, mintClient, slog.New(slog.DiscardHandler))
			var gotAuth string
			base := roundTripFunc(func(r *http.Request) (*http.Response, error) {
				gotAuth = r.Header.Get("Authorization")
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("{}")), Header: http.Header{}, Request: r}, nil
			})
			client := newGitHubHTTPClient(src, base, 5*time.Second)
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, tc.target, http.NoBody)
			require.NoError(t, err)
			resp, err := client.Do(req)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			require.Equal(t, tc.wantAuth, gotAuth)
			require.Equal(t, tc.wantMints, mints)
		})
	}
}

func TestPromGitHubMetrics(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		source string
	}{
		{name: "app source", source: "app"},
		{name: "pat source", source: "pat"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			m := promGitHubMetrics{}
			before := metricValue(t, githubRequestsBySource.WithLabelValues(tc.source))
			m.IncRequest(tc.source)
			m.SetRateLimitRemaining(tc.source, 42)
			m.IncTokenMint("success")
			require.GreaterOrEqual(t, metricValue(t, githubRequestsBySource.WithLabelValues(tc.source)), before+1)
			require.Equal(t, 42.0, metricValue(t, githubRateLimitRemaining.WithLabelValues(tc.source)))
			require.GreaterOrEqual(t, metricValue(t, githubTokenMints.WithLabelValues("success")), 1.0)
		})
	}
}

// metricValue reads one counter or gauge child's current value.
func metricValue(t *testing.T, c prometheus.Metric) float64 {
	t.Helper()
	var m dto.Metric
	require.NoError(t, c.Write(&m))
	if m.GetCounter() != nil {
		return m.GetCounter().GetValue()
	}
	return m.GetGauge().GetValue()
}

func TestParseMaxActiveChunks(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		data           string
		readErr        error
		last           int
		lastConfigured bool
		want           int
		wantConfigured bool
		wantProblem    string
	}{
		{name: "missing file defaults to 6", readErr: fs.ErrNotExist, last: 2, lastConfigured: true, want: 6, wantConfigured: false},
		{name: "unreadable file keeps last", readErr: fs.ErrPermission, last: 2, lastConfigured: true, want: 2, wantConfigured: true, wantProblem: "read config: permission denied"},
		{name: "unset key defaults to 6", data: "vanadis_restate:\n  github_credential: app\n", last: 2, lastConfigured: true, want: 6, wantConfigured: false},
		{name: "valid min 1", data: "vanadis_restate:\n  max_active_chunks: 1\n", last: 6, lastConfigured: false, want: 1, wantConfigured: true},
		{name: "valid mid 3", data: "vanadis_restate:\n  max_active_chunks: 3\n", last: 6, lastConfigured: false, want: 3, wantConfigured: true},
		{name: "valid max 6", data: "vanadis_restate:\n  max_active_chunks: 6\n", last: 1, lastConfigured: true, want: 6, wantConfigured: true},
		{name: "below min keeps last", data: "vanadis_restate:\n  max_active_chunks: 0\n", last: 2, lastConfigured: true, want: 2, wantConfigured: true, wantProblem: "max_active_chunks 0 is outside [1, 6]"},
		{name: "above max keeps last", data: "vanadis_restate:\n  max_active_chunks: 7\n", last: 2, lastConfigured: true, want: 2, wantConfigured: true, wantProblem: "max_active_chunks 7 is outside [1, 6]"},
		{name: "bad yaml keeps last", data: "vanadis_restate: [\n", last: 2, lastConfigured: true, want: 2, wantConfigured: true, wantProblem: "parse config: yaml: line 1: did not find expected node content"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, configured, problem := parseMaxActiveChunks([]byte(tc.data), tc.readErr, tc.last, tc.lastConfigured)
			require.Equal(t, tc.want, got)
			require.Equal(t, tc.wantConfigured, configured)
			require.Equal(t, tc.wantProblem, problem)
		})
	}
}

func TestMaxActiveChunksSettingCurrent(t *testing.T) {
	t.Parallel()
	const oneYAML = "vanadis_restate:\n  max_active_chunks: 1\n"
	const fourYAML = "vanadis_restate:\n  max_active_chunks: 4\n"
	const badYAML = "vanadis_restate:\n  max_active_chunks: 99\n"
	tests := []struct {
		name           string
		reads          []string
		advance        time.Duration
		want           []int
		wantConfigured []bool
		wantCalls      int
	}{
		{name: "missing file defaults to 6", reads: []string{"<missing>"}, advance: time.Second, want: []int{6, 6}, wantConfigured: []bool{false, false}, wantCalls: 1},
		{name: "cached within reload interval", reads: []string{oneYAML, fourYAML}, advance: 29 * time.Second, want: []int{1, 1}, wantConfigured: []bool{true, true}, wantCalls: 1},
		{name: "hot reload after interval", reads: []string{oneYAML, fourYAML}, advance: 30 * time.Second, want: []int{1, 4}, wantConfigured: []bool{true, true}, wantCalls: 2},
		{name: "invalid reload keeps last good", reads: []string{oneYAML, badYAML}, advance: time.Minute, want: []int{1, 1}, wantConfigured: []bool{true, true}, wantCalls: 2},
		{name: "invalid first read keeps default 6", reads: []string{badYAML}, advance: time.Minute, want: []int{6, 6}, wantConfigured: []bool{false, false}, wantCalls: 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			file := &fakeConfigFile{reads: tc.reads}
			now := time.Date(2026, 12, 12, 17, 0, 0, 0, time.UTC)
			setting := newMaxActiveChunksSetting("/cfg/vanadis.yaml", file.read, func() time.Time { return now }, slog.New(slog.DiscardHandler))
			first, firstCfg := setting.Current()
			now = now.Add(tc.advance)
			second, secondCfg := setting.Current()
			require.Equal(t, tc.want, []int{first, second})
			require.Equal(t, tc.wantConfigured, []bool{firstCfg, secondCfg})
			require.Equal(t, second, setting.CurrentLimit())
			require.Equal(t, tc.wantCalls, file.calls)
		})
	}
}

func TestBuildConcurrencyHandler(t *testing.T) {
	t.Parallel()
	mux := SetupHealthMux()
	mux.HandleFunc("GET /internal/config/build-concurrency", buildConcurrencyHandler(func() (int, bool) {
		return 2, true
	}))

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/internal/config/build-concurrency", http.NoBody))
	require.Equal(t, http.StatusOK, rec.Code)

	var got buildConcurrencyResponse
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &got))
	require.Equal(t, buildConcurrencyResponse{
		MaxActiveChunks: 2,
		Configured:      true,
		Min:             1,
		Max:             6,
		Default:         6,
	}, got)
}

type pathFiles map[string]string

func (f pathFiles) read(p string) ([]byte, error) {
	if d, ok := f[p]; ok {
		return []byte(d), nil
	}
	return nil, fs.ErrNotExist
}

func TestReadServiceSettingsWithFallback(t *testing.T) {
	t.Parallel()
	errRead := errors.New("boom")
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	tests := []struct {
		name    string
		files   pathFiles
		env     map[string]string
		want    ServiceSettings
		wantErr string
	}{
		{
			name: "config_repo wins over vanadis.yaml",
			files: pathFiles{
				"/svc":  "vanadis_restate:\n  github_owner: legacy\n  github_app_id: 1\n",
				"/root": "config_repo:\n  owner: canon\n  github_app_id: 7\n  github_app_installation_id: 8\n",
			},
			want: ServiceSettings{GitHubOwner: "canon", GitHubAppID: "7", GitHubAppInstallationID: "8"},
		},
		{
			name: "legacy vanadis.yaml fallback",
			files: pathFiles{
				"/svc": "vanadis_restate:\n  github_owner: legacy\n  github_app_id: 1\n  github_app_installation_id: 2\n",
			},
			want: ServiceSettings{GitHubOwner: "legacy", GitHubAppID: "1", GitHubAppInstallationID: "2"},
		},
		{
			name:  "env fallback with missing yaml",
			files: pathFiles{},
			env:   map[string]string{"AERIAL_CONFIG_REPO_URL": "https://github.com/envown/cfg", "GITHUB_APP_ID": "3", "GITHUB_APP_INSTALLATION_ID": "4"},
			want:  ServiceSettings{GitHubOwner: "envown", GitHubAppID: "3", GitHubAppInstallationID: "4"},
		},
		{
			name:  "env fallback with placeholder owner",
			files: pathFiles{"/svc": "vanadis_restate:\n  github_owner: example-user\n"},
			env:   map[string]string{"AERIAL_CONFIG_REPO_URL": "https://github.com/envown/cfg"},
			want:  ServiceSettings{GitHubOwner: "envown"},
		},
		{name: "owner unresolved", files: pathFiles{}, wantErr: "github owner is not set"},
		{name: "bad vanadis yaml", files: pathFiles{"/svc": "vanadis_restate: [\n"}, wantErr: "parse service config /svc"},
		{name: "bad root yaml", files: pathFiles{"/root": "config_repo: [\n"}, wantErr: "resolve config_repo"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ReadServiceSettingsWithFallback("/svc", "/root", tc.files.read, env(tc.env))
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}

	_, err := ReadServiceSettingsWithFallback("/svc", "/root", func(string) ([]byte, error) { return nil, errRead }, env(nil))
	require.ErrorContains(t, err, "read service config /svc")
}
