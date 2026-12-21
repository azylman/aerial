package server

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/githubauth"
	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
)

type installationTokenKey struct {
	baseURL        string
	appID          int64
	installationID int64
	pemHash        [32]byte
}

type cachedTokenSource struct {
	src githubauth.TokenSource
	obs *mintObserverTransport
}

type installationTokenCache struct {
	mu      sync.Mutex
	sources map[installationTokenKey]cachedTokenSource
}

func newInstallationTokenCache() *installationTokenCache {
	return &installationTokenCache{
		sources: make(map[installationTokenKey]cachedTokenSource),
	}
}

type defaultGitHubAppClient struct {
	apiBaseURL string
	httpClient *http.Client
	tokenCache *installationTokenCache
}

func newDefaultGitHubAppClient(httpClient *http.Client) defaultGitHubAppClient {
	return defaultGitHubAppClient{
		httpClient: httpClient,
		tokenCache: newInstallationTokenCache(),
	}
}

func (d defaultGitHubAppClient) resolveClientAndBase(opts githubapp.ConfigPROptions) (string, *http.Client) {
	baseURL := strings.TrimRight(strings.TrimSpace(opts.APIBaseURL), "/")
	if baseURL == "" {
		baseURL = strings.TrimRight(strings.TrimSpace(d.apiBaseURL), "/")
	}
	if baseURL == "" {
		baseURL = githubauth.DefaultAPIURL
	}
	hc := opts.HTTPClient
	if hc == nil {
		hc = d.httpClient
	}
	return baseURL, hc
}

func (d defaultGitHubAppClient) ExchangeManifestCode(ctx context.Context, code string) (githubapp.AppCredentials, error) {
	return githubapp.ExchangeManifestCode(ctx, d.httpClient, d.apiBaseURL, code)
}

func (d defaultGitHubAppClient) DiscoverInstallations(ctx context.Context, opts githubapp.DiscoveryOptions) ([]githubapp.Installation, error) {
	if opts.APIBaseURL == "" {
		opts.APIBaseURL = d.apiBaseURL
	}
	if opts.HTTPClient == nil {
		opts.HTTPClient = d.httpClient
	}
	return githubapp.DiscoverInstallations(ctx, opts)
}

func (d defaultGitHubAppClient) ListInstallationRepos(ctx context.Context, opts githubapp.ConfigPROptions) ([]githubapp.RepoSummary, error) {
	baseURL, hc := d.resolveClientAndBase(opts)
	opts.APIBaseURL = baseURL
	opts.HTTPClient = hc
	if strings.TrimSpace(opts.InstallationToken) == "" && d.tokenCache != nil {
		entry, err := d.getTokenSource(baseURL, hc, opts)
		if err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "init github app token source")
		}
		token, _, err := entry.src.Token(ctx)
		if err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "mint installation token")
		}
		opts.InstallationToken = token
	}
	return githubapp.ListInstallationRepos(ctx, opts)
}

type mintObserverTransport struct {
	base   http.RoundTripper
	mu     sync.Mutex
	status int
	err    error
}

func (m *mintObserverTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := m.base.RoundTrip(req)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		m.status = 0
		m.err = err
		return nil, err
	}
	m.status = resp.StatusCode
	m.err = nil
	return resp, nil
}

func (m *mintObserverTransport) last() (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.status, m.err
}

func (d defaultGitHubAppClient) getTokenSource(baseURL string, hc *http.Client, opts githubapp.ConfigPROptions) (cachedTokenSource, error) {
	key := installationTokenKey{
		baseURL:        baseURL,
		appID:          opts.AppID,
		installationID: opts.InstallationID,
		pemHash:        sha256.Sum256([]byte(opts.PrivateKeyPEM)),
	}
	if d.tokenCache != nil {
		d.tokenCache.mu.Lock()
		if entry, ok := d.tokenCache.sources[key]; ok {
			d.tokenCache.mu.Unlock()
			return entry, nil
		}
		d.tokenCache.mu.Unlock()
	}

	baseTransport := http.DefaultTransport
	var timeout time.Duration
	if hc != nil {
		timeout = hc.Timeout
		if hc.Transport != nil {
			baseTransport = hc.Transport
		}
	}
	obs := &mintObserverTransport{base: baseTransport}
	mintClient := &http.Client{Transport: obs, Timeout: timeout}
	src, err := githubauth.NewAppTokenSource(githubauth.AppConfig{
		AppID:          opts.AppID,
		InstallationID: opts.InstallationID,
		PrivateKeyPEM:  opts.PrivateKeyPEM,
		APIURL:         baseURL,
	}, mintClient, nil, "")
	if err != nil {
		return cachedTokenSource{}, err
	}
	entry := cachedTokenSource{src: src, obs: obs}
	if d.tokenCache != nil {
		d.tokenCache.mu.Lock()
		if existing, ok := d.tokenCache.sources[key]; ok {
			d.tokenCache.mu.Unlock()
			return existing, nil
		}
		d.tokenCache.sources[key] = entry
		d.tokenCache.mu.Unlock()
	}
	return entry, nil
}

func isRateLimitForbidden(resp *http.Response) bool {
	if resp.StatusCode != http.StatusForbidden {
		return false
	}
	return resp.Header.Get("X-Ratelimit-Remaining") == "0" || resp.Header.Get("Retry-After") != ""
}

func (d defaultGitHubAppClient) VerifyAppAccess(ctx context.Context, opts githubapp.ConfigPROptions) error {
	baseURL, hc := d.resolveClientAndBase(opts)
	entry, err := d.getTokenSource(baseURL, hc, opts)
	if err != nil {
		return oops.In(errDomain).Wrapf(errGitHubAppAuth, "invalid github app credentials")
	}
	token, _, err := entry.src.Token(ctx)
	if err != nil {
		obsStatus, obsErr := entry.obs.last()
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) ||
			obsErr != nil || obsStatus == http.StatusTooManyRequests || obsStatus >= http.StatusInternalServerError {
			return oops.In(errDomain).Wrapf(errGitHubAppUpstream, "github installation token request failed; try again")
		}
		return oops.In(errDomain).Wrapf(errGitHubAppAuth, "github app installation authentication failed; verify App ID, Installation ID, and private key")
	}
	endpoint := baseURL + "/repos/" + url.PathEscape(opts.Owner) + "/" + url.PathEscape(opts.Repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, http.NoBody)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "build github repo check request")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-Github-Api-Version", "2022-11-28")
	resp, err := hc.Do(req)
	if err != nil {
		return oops.In(errDomain).Wrapf(errGitHubAppUpstream, "reach github repository check")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= http.StatusInternalServerError || isRateLimitForbidden(resp) {
		return oops.In(errDomain).With("status_code", resp.StatusCode).Wrapf(errGitHubAppUpstream, "github returned status %d checking repository access", resp.StatusCode)
	}
	return oops.In(errDomain).With("status_code", resp.StatusCode).Wrapf(errGitHubAppAuth, "github app cannot access %s/%s (status %d); verify installation permissions", opts.Owner, opts.Repo, resp.StatusCode)
}

func (d defaultGitHubAppClient) CreateConfigPR(ctx context.Context, opts githubapp.ConfigPROptions) (githubapp.PRResult, error) {
	baseURL, hc := d.resolveClientAndBase(opts)
	opts.APIBaseURL = baseURL
	opts.HTTPClient = hc
	if strings.TrimSpace(opts.InstallationToken) == "" && d.tokenCache != nil {
		entry, err := d.getTokenSource(baseURL, hc, opts)
		if err != nil {
			return githubapp.PRResult{}, oops.In(errDomain).Wrapf(err, "init github app token source")
		}
		token, _, err := entry.src.Token(ctx)
		if err != nil {
			return githubapp.PRResult{}, oops.In(errDomain).Wrapf(err, "mint installation token")
		}
		opts.InstallationToken = token
	}
	return githubapp.CreateConfigPR(ctx, opts)
}

func (d defaultGitHubAppClient) ReadFile(ctx context.Context, opts githubapp.ConfigPROptions, filePath string) (string, bool, error) {
	baseURL, hc := d.resolveClientAndBase(opts)
	entry, err := d.getTokenSource(baseURL, hc, opts)
	if err != nil {
		return "", false, oops.In(errDomain).Wrapf(err, "init github token source for read")
	}
	token, _, err := entry.src.Token(ctx)
	if err != nil {
		return "", false, oops.In(errDomain).Wrapf(err, "mint github token for read")
	}
	ref := strings.TrimSpace(opts.BaseBranch)
	if ref == "" {
		ref = "main"
	}
	endpoint := baseURL + "/repos/" + url.PathEscape(opts.Owner) + "/" + url.PathEscape(opts.Repo) +
		"/contents/" + strings.TrimPrefix(filePath, "/") + "?ref=" + url.QueryEscape(ref)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, http.NoBody)
	if err != nil {
		return "", false, oops.In(errDomain).Wrapf(err, "build github read request")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := hc.Do(req)
	if err != nil {
		return "", false, oops.In(errDomain).Wrapf(err, "read github file %s", filePath)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return "", false, nil
	}
	if resp.StatusCode == http.StatusConflict {
		return "", false, oops.In(errDomain).With("status_code", resp.StatusCode).Errorf("repository is empty while reading %s (status 409); initialize the repository with an initial commit and retry", filePath)
	}
	if resp.StatusCode != http.StatusOK {
		return "", false, oops.In(errDomain).With("status_code", resp.StatusCode).Errorf("read github file %s failed with status %d", filePath, resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONBodyBytes))
	if err != nil {
		return "", false, oops.In(errDomain).Wrapf(err, "read github file body")
	}
	var fileResp struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
	}
	if unmarshalErr := json.Unmarshal(body, &fileResp); unmarshalErr != nil {
		return "", false, oops.In(errDomain).Wrapf(unmarshalErr, "decode github file response")
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(fileResp.Content, "\n", ""))
	if err != nil {
		return "", false, oops.In(errDomain).Wrapf(err, "decode base64 file content")
	}
	return string(decoded), true, nil
}

func (d defaultGitHubAppClient) GetAppInfo(ctx context.Context, appID int64, pem string) (githubapp.AppInfo, error) {
	return githubapp.GetAppInfo(ctx, d.httpClient, d.apiBaseURL, appID, pem)
}

func (d defaultGitHubAppClient) GetWebhookConfig(ctx context.Context, appID int64, pem string) (githubapp.WebhookConfig, error) {
	return githubapp.GetWebhookConfig(ctx, d.httpClient, d.apiBaseURL, appID, pem)
}

func (d defaultGitHubAppClient) UpdateWebhookConfig(ctx context.Context, appID int64, pem, webhookURL, secret string) error {
	return githubapp.UpdateWebhookConfig(ctx, d.httpClient, d.apiBaseURL, appID, pem, webhookURL, secret)
}
