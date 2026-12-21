// Package githubapp implements the GitHub App Manifest Flow and least-privilege
// Pull Request creation against a user's aerial-config repository.
package githubapp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/githubauth"
)

const (
	errDomain = "setup-wizard.githubapp"

	githubAPIVersion = "2022-11-28"
	maxResponseBytes = 1 << 20
	defaultTimeout   = 15 * time.Second
	permRead         = "read"
	permWrite        = "write"

	// DefaultWebhookPlaceholderURL is a non-routable RFC 2606 placeholder URL
	// used in the GitHub App manifest until Tailscale Funnel is wired.
	DefaultWebhookPlaceholderURL = "https://example.com/webhooks/github"
	defaultHookURL               = DefaultWebhookPlaceholderURL
)

// ManifestOptions configures the GitHub App manifest generated for zero-PAT onboarding.
type ManifestOptions struct {
	Name        string
	URL         string
	RedirectURL string
	SetupURL    string
	Public      bool
}

// Manifest is the JSON payload submitted to GitHub's App Manifest creation endpoint.
type Manifest struct {
	Name               string            `json:"name"`
	URL                string            `json:"url"`
	RedirectURL        string            `json:"redirect_url"`
	SetupURL           string            `json:"setup_url,omitempty"`
	Public             bool              `json:"public"`
	DefaultPermissions map[string]string `json:"default_permissions"`
	DefaultEvents      []string          `json:"default_events"`
	HookAttributes     map[string]any    `json:"hook_attributes"`
}

// BuildManifest constructs a minimal, least-privilege GitHub App manifest
// scoped to managing branches and Pull Requests in the user's config repository.
func BuildManifest(opts ManifestOptions) (Manifest, error) {
	redirectURL := strings.TrimSpace(opts.RedirectURL)
	parsedRedirect, err := validateHTTPURL("redirect_url", redirectURL)
	if err != nil {
		return Manifest{}, err
	}

	appURL := strings.TrimSpace(opts.URL)
	if appURL == "" {
		appURL = parsedRedirect.Scheme + "://" + parsedRedirect.Host
	} else if _, err := validateHTTPURL("url", appURL); err != nil {
		return Manifest{}, err
	}

	setupURL := strings.TrimSpace(opts.SetupURL)
	if setupURL != "" {
		if _, err := validateHTTPURL("setup_url", setupURL); err != nil {
			return Manifest{}, err
		}
	}

	name := strings.TrimSpace(opts.Name)
	if name == "" {
		name = "aerial-setup"
	}

	return Manifest{
		Name:        name,
		URL:         appURL,
		RedirectURL: redirectURL,
		SetupURL:    setupURL,
		Public:      opts.Public,
		DefaultPermissions: map[string]string{
			"contents":      permWrite,
			"pull_requests": permWrite,
			"metadata":      permRead,
			"checks":        permWrite,
			"actions":       permRead,
			"statuses":      permRead,
		},
		DefaultEvents: []string{
			"push",
			"pull_request",
			"pull_request_review",
			"check_run",
			"workflow_run",
		},
		HookAttributes: map[string]any{
			"url":    defaultHookURL,
			"active": true,
		},
	}, nil
}

// AppCredentials holds the credentials returned by GitHub's manifest conversion API.
type AppCredentials struct {
	AppID         int64  `json:"id"`
	PEM           string `json:"pem"`
	ClientID      string `json:"client_id"`
	WebhookSecret string `json:"webhook_secret"`
	Slug          string `json:"slug"`
	HTMLURL       string `json:"html_url"`
}

// ExchangeManifestCode converts a temporary GitHub App manifest code into
// durable App credentials via POST /app-manifests/{code}/conversions.
func ExchangeManifestCode(ctx context.Context, client *http.Client, apiBaseURL, code string) (AppCredentials, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return AppCredentials{}, oops.In(errDomain).New("manifest code is required")
	}

	base := strings.TrimRight(strings.TrimSpace(apiBaseURL), "/")
	if base == "" {
		base = githubauth.DefaultAPIURL
	}
	if client == nil {
		client = &http.Client{Transport: http.DefaultTransport, Timeout: defaultTimeout}
	}

	endpoint := base + "/app-manifests/" + url.PathEscape(code) + "/conversions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, http.NoBody)
	if err != nil {
		return AppCredentials{}, oops.In(errDomain).Wrapf(err, "build manifest conversion request")
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-Github-Api-Version", githubAPIVersion)

	resp, err := client.Do(req)
	if err != nil {
		return AppCredentials{}, oops.In(errDomain).Wrapf(err, "exchange manifest code")
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return AppCredentials{}, oops.In(errDomain).Wrapf(err, "read manifest conversion response")
	}
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return AppCredentials{}, oops.In(errDomain).With("status_code", resp.StatusCode).Errorf("manifest conversion failed with status %d", resp.StatusCode)
	}

	var creds AppCredentials
	if err := json.Unmarshal(body, &creds); err != nil {
		return AppCredentials{}, oops.In(errDomain).Wrapf(err, "decode manifest conversion response")
	}
	if creds.AppID <= 0 || strings.TrimSpace(creds.PEM) == "" {
		return AppCredentials{}, oops.In(errDomain).New("manifest conversion response missing app id or private key")
	}
	return creds, nil
}

// AppInfo describes metadata for the authenticated GitHub App from GET /app.
type AppInfo struct {
	Slug       string   `json:"slug"`
	HTMLURL    string   `json:"html_url"`
	OwnerLogin string   `json:"owner_login"`
	OwnerType  string   `json:"owner_type"`
	Events     []string `json:"events"`
}

// WebhookConfig describes the GitHub App webhook configuration from GET /app/hook/config.
type WebhookConfig struct {
	URL         string `json:"url"`
	ContentType string `json:"content_type"`
	InsecureSSL string `json:"insecure_ssl"`
}

// AppSettingsURL returns the GitHub App settings page URL for an organization or personal app.
func AppSettingsURL(info AppInfo) string {
	slug := strings.TrimSpace(info.Slug)
	if slug == "" {
		return ""
	}
	if strings.EqualFold(strings.TrimSpace(info.OwnerType), "Organization") {
		if owner := strings.TrimSpace(info.OwnerLogin); owner != "" {
			return "https://github.com/organizations/" + url.PathEscape(owner) + "/settings/apps/" + url.PathEscape(slug)
		}
	}
	return "https://github.com/settings/apps/" + url.PathEscape(slug)
}

func newAppJWTClient(client *http.Client, apiBaseURL string, appID int64, pem string) (*ghClient, error) {
	jwt, err := githubauth.SignAppJWT(appID, pem, time.Now())
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "sign github app jwt")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(apiBaseURL), "/")
	if baseURL == "" {
		baseURL = githubauth.DefaultAPIURL
	}
	if client == nil {
		client = &http.Client{Transport: http.DefaultTransport, Timeout: defaultTimeout}
	}
	return &ghClient{
		httpClient: client,
		baseURL:    baseURL,
		token:      jwt,
	}, nil
}

// GetAppInfo fetches metadata and subscribed webhook events for the authenticated GitHub App via GET /app.
func GetAppInfo(ctx context.Context, client *http.Client, apiBaseURL string, appID int64, pem string) (AppInfo, error) {
	gh, err := newAppJWTClient(client, apiBaseURL, appID, pem)
	if err != nil {
		return AppInfo{}, err
	}
	status, body, err := gh.doJSON(ctx, http.MethodGet, "/app", nil)
	if err != nil {
		return AppInfo{}, err
	}
	if status != http.StatusOK {
		return AppInfo{}, oops.In(errDomain).With("status_code", status).Errorf("get app info failed with status %d", status)
	}
	var raw struct {
		Slug    string   `json:"slug"`
		HTMLURL string   `json:"html_url"`
		Events  []string `json:"events"`
		Owner   struct {
			Login string `json:"login"`
			Type  string `json:"type"`
		} `json:"owner"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return AppInfo{}, oops.In(errDomain).Wrapf(err, "decode app info response")
	}
	return AppInfo{
		Slug:       raw.Slug,
		HTMLURL:    raw.HTMLURL,
		OwnerLogin: raw.Owner.Login,
		OwnerType:  raw.Owner.Type,
		Events:     raw.Events,
	}, nil
}

// GetWebhookConfig fetches the GitHub App's current webhook configuration via GET /app/hook/config.
func GetWebhookConfig(ctx context.Context, client *http.Client, apiBaseURL string, appID int64, pem string) (WebhookConfig, error) {
	gh, err := newAppJWTClient(client, apiBaseURL, appID, pem)
	if err != nil {
		return WebhookConfig{}, err
	}
	status, body, err := gh.doJSON(ctx, http.MethodGet, "/app/hook/config", nil)
	if err != nil {
		return WebhookConfig{}, err
	}
	if status != http.StatusOK {
		return WebhookConfig{}, oops.In(errDomain).With("status_code", status).Errorf("get webhook config failed with status %d", status)
	}
	var cfg WebhookConfig
	if err := json.Unmarshal(body, &cfg); err != nil {
		return WebhookConfig{}, oops.In(errDomain).Wrapf(err, "decode webhook config response")
	}
	return cfg, nil
}

// UpdateWebhookConfig updates the GitHub App's webhook endpoint and secret via PATCH /app/hook/config.
func UpdateWebhookConfig(ctx context.Context, client *http.Client, apiBaseURL string, appID int64, pem, webhookURL, secret string) error {
	trimmedURL := strings.TrimSpace(webhookURL)
	if _, err := validateHTTPURL("webhook_url", trimmedURL); err != nil {
		return err
	}
	gh, err := newAppJWTClient(client, apiBaseURL, appID, pem)
	if err != nil {
		return err
	}
	payload := map[string]string{
		"url":          trimmedURL,
		"content_type": "json",
		"insecure_ssl": "0",
	}
	if strings.TrimSpace(secret) != "" {
		payload["secret"] = secret
	}
	status, _, err := gh.doJSON(ctx, http.MethodPatch, "/app/hook/config", payload)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return oops.In(errDomain).With("status_code", status).Errorf("update webhook config failed with status %d", status)
	}
	return nil
}

// ConfigPROptions configures opening or updating a configuration Pull Request.
type ConfigPROptions struct {
	AppID             int64
	InstallationID    int64
	PrivateKeyPEM     string
	InstallationToken string
	Owner             string
	Repo              string
	BaseBranch        string
	Branch            string
	Title             string
	Body              string
	CommitMessage     string
	Files             map[string]string
	DirectCommit      bool
	APIBaseURL        string
	HTTPClient        *http.Client
}

// PRResult describes the created or updated Pull Request.
type PRResult struct {
	Number       int    `json:"number"`
	HTMLURL      string `json:"html_url"`
	Branch       string `json:"branch"`
	DirectCommit bool   `json:"direct_commit,omitempty"`
}

// Installation describes a GitHub App installation discovered via GET /app/installations.
type Installation struct {
	ID           int64  `json:"id"`
	AccountLogin string `json:"account_login"`
	TargetType   string `json:"target_type"`
	HTMLURL      string `json:"html_url"`
}

// RepoSummary describes a repository accessible to a GitHub App installation.
type RepoSummary struct {
	FullName      string `json:"full_name"`
	CloneURL      string `json:"clone_url"`
	Private       bool   `json:"private"`
	DefaultBranch string `json:"default_branch"`
	CreatedAt     string `json:"created_at,omitempty"`
}

// DiscoveryOptions configures GitHub App installation discovery.
type DiscoveryOptions struct {
	AppID         int64
	PrivateKeyPEM string
	APIBaseURL    string
	HTTPClient    *http.Client
}

// DiscoverInstallations lists all installations of a GitHub App using an App JWT.
func DiscoverInstallations(ctx context.Context, opts DiscoveryOptions) ([]Installation, error) {
	jwt, err := githubauth.SignAppJWT(opts.AppID, opts.PrivateKeyPEM, time.Now())
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "sign github app jwt")
	}

	baseURL := strings.TrimRight(strings.TrimSpace(opts.APIBaseURL), "/")
	if baseURL == "" {
		baseURL = githubauth.DefaultAPIURL
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Transport: http.DefaultTransport, Timeout: defaultTimeout}
	}

	gh := &ghClient{
		httpClient: client,
		baseURL:    baseURL,
		token:      jwt,
	}

	installations := []Installation{}
	for nextPath := "/app/installations?per_page=100"; nextPath != ""; {
		status, body, headers, err := gh.doJSONWithHeader(ctx, http.MethodGet, nextPath, nil)
		if err != nil {
			return nil, err
		}
		if status != http.StatusOK {
			return nil, oops.In(errDomain).With("status_code", status).Errorf("list app installations failed with status %d", status)
		}

		var raw []struct {
			ID         int64  `json:"id"`
			TargetType string `json:"target_type"`
			HTMLURL    string `json:"html_url"`
			Account    struct {
				Login string `json:"login"`
			} `json:"account"`
		}
		if err := json.Unmarshal(body, &raw); err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "decode app installations response")
		}
		for _, item := range raw {
			installations = append(installations, Installation{
				ID:           item.ID,
				AccountLogin: item.Account.Login,
				TargetType:   item.TargetType,
				HTMLURL:      item.HTMLURL,
			})
		}
		nextPath = nextPagePath(baseURL, headers.Get("Link"))
	}
	return installations, nil
}

// ListInstallationRepos mints a short-lived installation token and returns the
// repositories accessible to the installation, preferring aerial*config
// repositories (newest first), then remaining repositories by creation time
// (newest first), with FullName as a deterministic tie-breaker.
func ListInstallationRepos(ctx context.Context, opts ConfigPROptions) ([]RepoSummary, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(opts.APIBaseURL), "/")
	if baseURL == "" {
		baseURL = githubauth.DefaultAPIURL
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Transport: http.DefaultTransport, Timeout: defaultTimeout}
	}

	token := strings.TrimSpace(opts.InstallationToken)
	if token == "" {
		tokenSrc, err := githubauth.NewAppTokenSource(githubauth.AppConfig{
			AppID:          opts.AppID,
			InstallationID: opts.InstallationID,
			PrivateKeyPEM:  opts.PrivateKeyPEM,
			APIURL:         baseURL,
		}, client, nil, "")
		if err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "init github app token source")
		}
		token, _, err = tokenSrc.Token(ctx)
		if err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "mint installation token")
		}
	}

	gh := &ghClient{
		httpClient: client,
		baseURL:    baseURL,
		token:      token,
	}

	repos := []RepoSummary{}
	for nextPath := "/installation/repositories?per_page=100"; nextPath != ""; {
		status, body, headers, err := gh.doJSONWithHeader(ctx, http.MethodGet, nextPath, nil)
		if err != nil {
			return nil, err
		}
		if status != http.StatusOK {
			return nil, oops.In(errDomain).With("status_code", status).Errorf("list installation repositories failed with status %d", status)
		}

		var payload struct {
			Repositories []RepoSummary `json:"repositories"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "decode installation repositories response")
		}
		repos = append(repos, payload.Repositories...)
		nextPath = nextPagePath(baseURL, headers.Get("Link"))
	}

	slices.SortFunc(repos, compareRepoPreference)
	return repos, nil
}

func matchesAerialConfigPattern(fullName string) bool {
	name := fullName
	if _, after, ok := strings.CutLast(fullName, "/"); ok {
		name = after
	}
	name = strings.ToLower(name)
	return strings.HasPrefix(name, "aerial") && strings.HasSuffix(name, "config")
}

func parseRepoCreatedAt(raw string) (time.Time, bool) {
	if raw == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func compareRepoPreference(a, b RepoSummary) int {
	aMatch := matchesAerialConfigPattern(a.FullName)
	bMatch := matchesAerialConfigPattern(b.FullName)
	if aMatch != bMatch {
		if aMatch {
			return -1
		}
		return 1
	}

	aTime, aOK := parseRepoCreatedAt(a.CreatedAt)
	bTime, bOK := parseRepoCreatedAt(b.CreatedAt)
	if aOK != bOK {
		if aOK {
			return -1
		}
		return 1
	}
	if aOK && bOK {
		if aTime.After(bTime) {
			return -1
		}
		if aTime.Before(bTime) {
			return 1
		}
	}

	return strings.Compare(a.FullName, b.FullName)
}

func nextPagePath(baseURL, linkHeader string) string {
	if linkHeader == "" {
		return ""
	}
	baseParsed, err := url.Parse(baseURL)
	if err != nil {
		return ""
	}
	for part := range strings.SplitSeq(linkHeader, ",") {
		if !strings.Contains(part, `rel="next"`) {
			continue
		}
		start := strings.IndexByte(part, '<')
		end := strings.IndexByte(part, '>')
		if start < 0 || end <= start+1 {
			continue
		}
		u, err := url.Parse(strings.TrimSpace(part[start+1 : end]))
		if err != nil {
			continue
		}
		if u.Host != "" && u.Host != baseParsed.Host {
			continue
		}
		return u.RequestURI()
	}
	return ""
}

// CreateConfigPR mints a short-lived GitHub App installation token, writes all
// Files to opts.Branch, and opens (or reuses) a Pull Request against opts.BaseBranch.
func CreateConfigPR(ctx context.Context, opts ConfigPROptions) (PRResult, error) {
	if err := validateConfigPROptions(opts); err != nil {
		return PRResult{}, err
	}

	baseURL := strings.TrimRight(strings.TrimSpace(opts.APIBaseURL), "/")
	if baseURL == "" {
		baseURL = githubauth.DefaultAPIURL
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Transport: http.DefaultTransport, Timeout: defaultTimeout}
	}

	token := strings.TrimSpace(opts.InstallationToken)
	if token == "" {
		tokenSrc, err := githubauth.NewAppTokenSource(githubauth.AppConfig{
			AppID:          opts.AppID,
			InstallationID: opts.InstallationID,
			PrivateKeyPEM:  opts.PrivateKeyPEM,
			APIURL:         baseURL,
		}, client, nil, "")
		if err != nil {
			return PRResult{}, oops.In(errDomain).Wrapf(err, "init github app token source")
		}
		token, _, err = tokenSrc.Token(ctx)
		if err != nil {
			return PRResult{}, oops.In(errDomain).Wrapf(err, "mint installation token")
		}
	}

	baseBranch := strings.TrimSpace(opts.BaseBranch)
	if baseBranch == "" {
		baseBranch = "main"
	}
	commitMsg := strings.TrimSpace(opts.CommitMessage)
	if commitMsg == "" {
		commitMsg = opts.Title
	}

	gh := &ghClient{
		httpClient: client,
		baseURL:    baseURL,
		token:      token,
		owner:      opts.Owner,
		repo:       opts.Repo,
	}

	baseSHA, err := gh.getBranchSHA(ctx, baseBranch)
	if err != nil {
		return PRResult{}, err
	}

	paths := make([]string, 0, len(opts.Files))
	for p := range opts.Files {
		paths = append(paths, p)
	}
	slices.Sort(paths)

	if opts.DirectCommit {
		committed, directErr := gh.tryDirectCommit(ctx, baseBranch, baseSHA, paths, opts.Files, commitMsg)
		if directErr != nil {
			return PRResult{}, directErr
		}
		if committed {
			return PRResult{Branch: baseBranch, DirectCommit: true}, nil
		}
	}

	if err := gh.ensureBranch(ctx, opts.Branch, baseBranch, baseSHA); err != nil {
		return PRResult{}, err
	}

	for _, p := range paths {
		if _, err := gh.upsertFile(ctx, opts.Branch, p, opts.Files[p], commitMsg); err != nil {
			return PRResult{}, err
		}
	}

	return gh.ensurePR(ctx, opts.Branch, baseBranch, opts.Title, opts.Body)
}

func validateConfigPROptions(opts ConfigPROptions) error {
	if strings.TrimSpace(opts.Owner) == "" {
		return oops.In(errDomain).New("owner is required")
	}
	if strings.TrimSpace(opts.Repo) == "" {
		return oops.In(errDomain).New("repo is required")
	}
	if strings.TrimSpace(opts.Branch) == "" {
		return oops.In(errDomain).New("branch is required")
	}
	if strings.TrimSpace(opts.Title) == "" {
		return oops.In(errDomain).New("title is required")
	}
	if len(opts.Files) == 0 {
		return oops.In(errDomain).New("at least one file is required")
	}
	return nil
}

type ghClient struct {
	httpClient *http.Client
	baseURL    string
	token      string
	owner      string
	repo       string
}

func (c *ghClient) tryDirectCommit(ctx context.Context, baseBranch, baseSHA string, paths []string, files map[string]string, commitMsg string) (bool, error) {
	baseTreeSHA, err := c.getCommitTreeSHA(ctx, baseSHA)
	if err != nil {
		return false, err
	}
	entries := make([]map[string]string, 0, len(paths))
	for _, p := range paths {
		entries = append(entries, map[string]string{
			"path":    p,
			"mode":    "100644",
			"type":    "blob",
			"content": files[p],
		})
	}
	newTreeSHA, err := c.postGitObject(ctx, "trees", map[string]any{
		"base_tree": baseTreeSHA,
		"tree":      entries,
	}, "git tree")
	if err != nil {
		return false, err
	}
	newCommitSHA, err := c.postGitObject(ctx, "commits", map[string]any{
		"message": commitMsg,
		"tree":    newTreeSHA,
		"parents": []string{baseSHA},
	}, "git commit")
	if err != nil {
		return false, err
	}
	refPath := "/repos/" + url.PathEscape(c.owner) + "/" + url.PathEscape(c.repo) + "/git/refs/heads/" + escapePathSegments(baseBranch)
	status, _, err := c.doJSON(ctx, http.MethodPatch, refPath, struct {
		SHA string `json:"sha"`
	}{SHA: newCommitSHA})
	if err != nil {
		return false, err
	}
	switch status {
	case http.StatusOK:
		return true, nil
	case http.StatusForbidden, http.StatusConflict, http.StatusUnprocessableEntity:
		return false, nil
	default:
		return false, oops.In(errDomain).With("status_code", status).With("branch", baseBranch).Errorf("update base branch ref failed with status %d", status)
	}
}

func (c *ghClient) getCommitTreeSHA(ctx context.Context, commitSHA string) (string, error) {
	path := "/repos/" + url.PathEscape(c.owner) + "/" + url.PathEscape(c.repo) + "/git/commits/" + url.PathEscape(commitSHA)
	status, body, err := c.doJSON(ctx, http.MethodGet, path, nil)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", oops.In(errDomain).With("status_code", status).Errorf("get base commit failed with status %d", status)
	}
	var commit struct {
		Tree struct {
			SHA string `json:"sha"`
		} `json:"tree"`
	}
	if err := json.Unmarshal(body, &commit); err != nil || commit.Tree.SHA == "" {
		return "", oops.In(errDomain).New("invalid git commit response")
	}
	return commit.Tree.SHA, nil
}

func (c *ghClient) postGitObject(ctx context.Context, resource string, payload any, label string) (string, error) {
	path := "/repos/" + url.PathEscape(c.owner) + "/" + url.PathEscape(c.repo) + "/git/" + resource
	status, body, err := c.doJSON(ctx, http.MethodPost, path, payload)
	if err != nil {
		return "", err
	}
	if status != http.StatusCreated {
		return "", oops.In(errDomain).With("status_code", status).Errorf("create %s failed with status %d", label, status)
	}
	var obj struct {
		SHA string `json:"sha"`
	}
	if err := json.Unmarshal(body, &obj); err != nil || obj.SHA == "" {
		return "", oops.In(errDomain).Errorf("invalid created %s response", label)
	}
	return obj.SHA, nil
}

func (c *ghClient) doJSON(ctx context.Context, method, path string, payload any) (int, []byte, error) {
	status, body, _, err := c.doJSONWithHeader(ctx, method, path, payload)
	return status, body, err
}

func (c *ghClient) doJSONWithHeader(ctx context.Context, method, path string, payload any) (int, []byte, http.Header, error) {
	var body io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, nil, oops.In(errDomain).Wrapf(err, "marshal github request")
		}
		body = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return 0, nil, nil, oops.In(errDomain).Wrapf(err, "build github request")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-Github-Api-Version", githubAPIVersion)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, nil, nil, oops.In(errDomain).Wrapf(err, "github api %s %s", method, path)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return resp.StatusCode, nil, resp.Header, oops.In(errDomain).Wrapf(err, "read github response")
	}
	return resp.StatusCode, respBody, resp.Header, nil
}

func (c *ghClient) getBranchSHA(ctx context.Context, branch string) (string, error) {
	path := "/repos/" + url.PathEscape(c.owner) + "/" + url.PathEscape(c.repo) + "/git/ref/heads/" + escapePathSegments(branch)
	status, body, err := c.doJSON(ctx, http.MethodGet, path, nil)
	if err != nil {
		return "", err
	}
	if status == http.StatusConflict {
		return "", oops.In(errDomain).With("status_code", status).With("branch", branch).Errorf("repository is empty or branch %q has no commits yet (status 409)", branch)
	}
	if status != http.StatusOK {
		return "", oops.In(errDomain).With("status_code", status).With("branch", branch).Errorf("get base branch ref failed with status %d", status)
	}
	var ref struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	if err := json.Unmarshal(body, &ref); err != nil || ref.Object.SHA == "" {
		return "", oops.In(errDomain).New("invalid git ref response")
	}
	return ref.Object.SHA, nil
}

func (c *ghClient) ensureBranch(ctx context.Context, branch, baseBranch, sha string) error {
	createPath := "/repos/" + url.PathEscape(c.owner) + "/" + url.PathEscape(c.repo) + "/git/refs"
	status, _, err := c.doJSON(ctx, http.MethodPost, createPath, map[string]any{
		"ref": "refs/heads/" + branch,
		"sha": sha,
	})
	if err != nil {
		return err
	}
	if status == http.StatusCreated {
		return nil
	}
	if status != http.StatusUnprocessableEntity {
		return oops.In(errDomain).With("status_code", status).With("branch", branch).Errorf("create branch failed with status %d", status)
	}

	// Keep the branch intact when an open PR already exists so earlier commits are preserved.
	_, found, findErr := c.findOpenPR(ctx, branch, baseBranch)
	if findErr != nil {
		return findErr
	}
	if found {
		return nil
	}

	updatePath := "/repos/" + url.PathEscape(c.owner) + "/" + url.PathEscape(c.repo) + "/git/refs/heads/" + escapePathSegments(branch)
	status, _, err = c.doJSON(ctx, http.MethodPatch, updatePath, map[string]any{
		"sha":   sha,
		"force": true,
	})
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return oops.In(errDomain).With("status_code", status).With("branch", branch).Errorf("update branch failed with status %d", status)
	}
	return nil
}

func (c *ghClient) upsertFile(ctx context.Context, branch, filePath, content, commitMsg string) (int, error) {
	base := "/repos/" + url.PathEscape(c.owner) + "/" + url.PathEscape(c.repo) + "/contents/" + escapePathSegments(filePath)
	status, body, err := c.doJSON(ctx, http.MethodGet, base+"?ref="+url.QueryEscape(branch), nil)
	if err != nil {
		return 0, err
	}

	var existingSHA string
	switch status {
	case http.StatusOK:
		var existing struct {
			SHA string `json:"sha"`
		}
		if unmarshalErr := json.Unmarshal(body, &existing); unmarshalErr != nil {
			return 0, oops.In(errDomain).Wrapf(unmarshalErr, "decode existing file metadata")
		}
		existingSHA = existing.SHA
	case http.StatusNotFound:
		// New file.
	default:
		return status, oops.In(errDomain).With("status_code", status).With("path", filePath).Errorf("get file metadata failed with status %d", status)
	}

	payload := map[string]any{
		"message": commitMsg,
		"content": base64.StdEncoding.EncodeToString([]byte(content)),
		"branch":  branch,
	}
	if existingSHA != "" {
		payload["sha"] = existingSHA
	}

	status, _, err = c.doJSON(ctx, http.MethodPut, base, payload)
	if err != nil {
		return 0, err
	}
	if status != http.StatusOK && status != http.StatusCreated {
		return status, oops.In(errDomain).With("status_code", status).With("path", filePath).Errorf("put file failed with status %d", status)
	}
	return status, nil
}

func (c *ghClient) ensurePR(ctx context.Context, branch, baseBranch, title, body string) (PRResult, error) {
	pullsPath := "/repos/" + url.PathEscape(c.owner) + "/" + url.PathEscape(c.repo) + "/pulls"
	status, respBody, err := c.doJSON(ctx, http.MethodPost, pullsPath, map[string]any{
		"title": title,
		"body":  body,
		"head":  branch,
		"base":  baseBranch,
	})
	if err != nil {
		return PRResult{}, err
	}
	if status == http.StatusCreated {
		var pr struct {
			Number  int    `json:"number"`
			HTMLURL string `json:"html_url"`
		}
		if unmarshalErr := json.Unmarshal(respBody, &pr); unmarshalErr != nil || pr.Number <= 0 {
			return PRResult{}, oops.In(errDomain).New("invalid pull request response")
		}
		return PRResult{Number: pr.Number, HTMLURL: pr.HTMLURL, Branch: branch}, nil
	}
	if status != http.StatusUnprocessableEntity {
		return PRResult{}, oops.In(errDomain).With("status_code", status).Errorf("create pull request failed with status %d", status)
	}

	pr, found, err := c.findOpenPR(ctx, branch, baseBranch)
	if err != nil {
		return PRResult{}, err
	}
	if !found {
		return PRResult{}, oops.In(errDomain).New("pull request already exists but could not be located")
	}
	return pr, nil
}

func (c *ghClient) findOpenPR(ctx context.Context, branch, baseBranch string) (PRResult, bool, error) {
	pullsPath := "/repos/" + url.PathEscape(c.owner) + "/" + url.PathEscape(c.repo) + "/pulls"
	listPath := pullsPath + "?state=open&head=" + url.QueryEscape(c.owner+":"+branch) + "&base=" + url.QueryEscape(baseBranch)
	status, respBody, err := c.doJSON(ctx, http.MethodGet, listPath, nil)
	if err != nil {
		return PRResult{}, false, err
	}
	if status != http.StatusOK {
		return PRResult{}, false, oops.In(errDomain).With("status_code", status).Errorf("list pull requests failed with status %d", status)
	}
	var prs []struct {
		Number  int    `json:"number"`
		HTMLURL string `json:"html_url"`
	}
	if unmarshalErr := json.Unmarshal(respBody, &prs); unmarshalErr != nil {
		return PRResult{}, false, oops.In(errDomain).Wrapf(unmarshalErr, "decode pull requests response")
	}
	if len(prs) == 0 {
		return PRResult{}, false, nil
	}
	return PRResult{Number: prs[0].Number, HTMLURL: prs[0].HTMLURL, Branch: branch}, true, nil
}

func validateHTTPURL(field, raw string) (*url.URL, error) {
	if raw == "" {
		return nil, oops.In(errDomain).With("field", field).Errorf("%s is required", field)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, oops.In(errDomain).With("field", field).Errorf("%s must be a valid http or https URL", field)
	}
	return u, nil
}

func escapePathSegments(p string) string {
	parts := strings.Split(strings.TrimPrefix(p, "/"), "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return strings.Join(parts, "/")
}
