package infisical

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/sanitizer"
)

const errDomain = "setup-wizard.infisical"

// ErrProjectNotFound is returned when no Infisical project matches the requested slug.
var ErrProjectNotFound = errors.New("infisical project not found")

// Client communicates with the Infisical HTTP API using write-only secret semantics.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

// NewClient constructs an Infisical API client with explicit dependencies.
func NewClient(baseURL, token string, httpClient *http.Client) (*Client, error) {
	trimmedURL := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmedURL == "" {
		return nil, oops.In(errDomain).New("baseURL is required")
	}
	parsed, err := url.Parse(trimmedURL)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil, oops.In(errDomain).With("base_url", trimmedURL).New("invalid baseURL")
	}
	trimmedToken := strings.TrimSpace(token)
	if trimmedToken == "" {
		return nil, oops.In(errDomain).New("token is required")
	}
	sanitizer.RegisterSensitiveTokens(trimmedToken)

	client := httpClient
	if client == nil {
		client = &http.Client{
			Transport: &http.Transport{},
			Timeout:   15 * time.Second,
		}
	}
	return &Client{
		baseURL:    trimmedURL,
		token:      trimmedToken,
		httpClient: client,
	}, nil
}

type projectItem struct {
	ID    string `json:"id"`
	AltID string `json:"_id"`
	Slug  string `json:"slug"`
	Name  string `json:"name"`
}

func (p projectItem) resolvedID() string {
	if p.ID != "" {
		return p.ID
	}
	return p.AltID
}

type projectListEnvelope struct {
	Projects []projectItem `json:"projects"`
}

// ResolveProjectID dynamically resolves an Infisical workspace/project ID from its slug.
func (c *Client) ResolveProjectID(ctx context.Context, projectSlug string) (string, error) {
	slug := strings.TrimSpace(projectSlug)
	if slug == "" {
		return "", oops.In(errDomain).New("projectSlug is required")
	}

	req, err := c.newRequest(ctx, http.MethodGet, "/api/v1/projects", nil)
	if err != nil {
		return "", err
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", oops.In(errDomain).With("project_slug", slug).Wrapf(err, "list infisical projects")
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", oops.In(errDomain).With("project_slug", slug).Wrapf(err, "read projects response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", oops.In(errDomain).With("status_code", resp.StatusCode).Errorf("list infisical projects failed with status %d", resp.StatusCode)
	}

	projects, err := decodeProjects(body)
	if err != nil {
		return "", oops.In(errDomain).With("project_slug", slug).Wrapf(err, "decode projects response")
	}
	for _, p := range projects {
		if p.Slug == slug || p.Name == slug {
			if id := p.resolvedID(); id != "" {
				return id, nil
			}
		}
	}
	return "", oops.In(errDomain).With("project_slug", slug).Wrapf(ErrProjectNotFound, "resolve project %q", slug)
}

func decodeProjects(body []byte) ([]projectItem, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, nil
	}
	if trimmed[0] == '[' {
		var items []projectItem
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil, err
		}
		return items, nil
	}
	var env projectListEnvelope
	if err := json.Unmarshal(trimmed, &env); err != nil {
		return nil, err
	}
	return env.Projects, nil
}

type upsertSecretPayload struct {
	WorkspaceID string `json:"workspaceId"`
	Environment string `json:"environment"`
	SecretPath  string `json:"secretPath"`
	SecretValue string `json:"secretValue"`
}

// UpsertSecret writes a secret via Infisical v3 API, trying PATCH first and falling back to POST on 404.
// All written values are registered with pkg/sanitizer so they are redacted from logs.
func (c *Client) UpsertSecret(ctx context.Context, projectID, env, key, value string) error {
	pid := strings.TrimSpace(projectID)
	environment := strings.TrimSpace(env)
	secretKey := strings.TrimSpace(key)
	if pid == "" || environment == "" || secretKey == "" {
		return oops.In(errDomain).New("projectID, env, and key are required")
	}
	sanitizer.RegisterSensitiveTokens(value)

	payload, err := json.Marshal(upsertSecretPayload{
		WorkspaceID: pid,
		Environment: environment,
		SecretPath:  "/",
		SecretValue: value,
	})
	if err != nil {
		return oops.In(errDomain).With("secret_key", secretKey).Wrapf(err, "marshal secret payload")
	}

	endpoint := "/api/v3/secrets/raw/" + url.PathEscape(secretKey)
	status, err := c.doStatus(ctx, http.MethodPatch, endpoint, payload)
	if err != nil {
		return oops.In(errDomain).With("secret_key", secretKey).Wrapf(err, "patch secret %q", secretKey)
	}
	if status >= 200 && status < 300 {
		return nil
	}
	if status != http.StatusNotFound {
		return oops.In(errDomain).With("secret_key", secretKey).With("status_code", status).Errorf("patch secret %q failed with status %d", secretKey, status)
	}

	status, err = c.doStatus(ctx, http.MethodPost, endpoint, payload)
	if err != nil {
		return oops.In(errDomain).With("secret_key", secretKey).Wrapf(err, "create secret %q", secretKey)
	}
	if status >= 200 && status < 300 {
		return nil
	}
	return oops.In(errDomain).With("secret_key", secretKey).With("status_code", status).Errorf("create secret %q failed with status %d", secretKey, status)
}

type secretEnvelope struct {
	Secret struct {
		SecretValue string `json:"secretValue"`
	} `json:"secret"`
	SecretValue string `json:"secretValue"`
}

// GetSecret fetches a secret value from Infisical for internal server-side use (e.g. verifying
// an already-stored bot token on Day-2 reload). The value is immediately registered with
// pkg/sanitizer so it is redacted from logs and responses.
func (c *Client) GetSecret(ctx context.Context, projectID, env, key string) (string, bool, error) {
	pid := strings.TrimSpace(projectID)
	environment := strings.TrimSpace(env)
	secretKey := strings.TrimSpace(key)
	if pid == "" || environment == "" || secretKey == "" {
		return "", false, oops.In(errDomain).New("projectID, env, and key are required")
	}

	query := url.Values{}
	query.Set("workspaceId", pid)
	query.Set("environment", environment)
	query.Set("secretPath", "/")
	endpoint := "/api/v3/secrets/raw/" + url.PathEscape(secretKey) + "?" + query.Encode()

	req, err := c.newRequest(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", false, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", false, oops.In(errDomain).With("secret_key", secretKey).Wrapf(err, "get secret %q", secretKey)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", false, oops.In(errDomain).With("secret_key", secretKey).Wrapf(err, "read secret %q response", secretKey)
	}
	if resp.StatusCode == http.StatusNotFound {
		return "", false, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", false, oops.In(errDomain).With("secret_key", secretKey).With("status_code", resp.StatusCode).Errorf("get secret %q failed with status %d", secretKey, resp.StatusCode)
	}

	var envResp secretEnvelope
	if err := json.Unmarshal(body, &envResp); err != nil {
		return "", false, oops.In(errDomain).With("secret_key", secretKey).Wrapf(err, "decode secret %q response", secretKey)
	}
	val := envResp.Secret.SecretValue
	if val == "" {
		val = envResp.SecretValue
	}
	val = strings.TrimSpace(val)
	if val == "" {
		return "", false, nil
	}
	sanitizer.RegisterSensitiveTokens(val)
	return val, true, nil
}

// SecretExists checks whether a secret key exists in Infisical without returning its value.
func (c *Client) SecretExists(ctx context.Context, projectID, env, key string) (bool, error) {
	pid := strings.TrimSpace(projectID)
	environment := strings.TrimSpace(env)
	secretKey := strings.TrimSpace(key)
	if pid == "" || environment == "" || secretKey == "" {
		return false, oops.In(errDomain).New("projectID, env, and key are required")
	}

	query := url.Values{}
	query.Set("workspaceId", pid)
	query.Set("environment", environment)
	query.Set("secretPath", "/")
	endpoint := "/api/v3/secrets/raw/" + url.PathEscape(secretKey) + "?" + query.Encode()

	status, err := c.doStatus(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return false, oops.In(errDomain).With("secret_key", secretKey).Wrapf(err, "check secret %q", secretKey)
	}
	if status >= 200 && status < 300 {
		return true, nil
	}
	if status == http.StatusNotFound {
		return false, nil
	}
	return false, oops.In(errDomain).With("secret_key", secretKey).With("status_code", status).Errorf("check secret %q failed with status %d", secretKey, status)
}

type secretListEnvelope struct {
	Secrets []struct {
		SecretKey string `json:"secretKey"`
	} `json:"secrets"`
}

// ListSecretKeys returns only secret key names in Infisical without parsing or returning values.
func (c *Client) ListSecretKeys(ctx context.Context, projectID, env string) ([]string, error) {
	pid := strings.TrimSpace(projectID)
	environment := strings.TrimSpace(env)
	if pid == "" || environment == "" {
		return nil, oops.In(errDomain).New("projectID and env are required")
	}

	query := url.Values{}
	query.Set("workspaceId", pid)
	query.Set("environment", environment)
	query.Set("secretPath", "/")
	endpoint := "/api/v3/secrets/raw?" + query.Encode()

	req, err := c.newRequest(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "list secret keys")
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "read secret keys response")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, oops.In(errDomain).With("status_code", resp.StatusCode).Errorf("list secret keys failed with status %d", resp.StatusCode)
	}

	var envResp secretListEnvelope
	if err := json.Unmarshal(body, &envResp); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "decode secret keys response")
	}
	keys := make([]string, 0, len(envResp.Secrets))
	for _, item := range envResp.Secrets {
		if k := strings.TrimSpace(item.SecretKey); k != "" {
			keys = append(keys, k)
		}
	}
	return keys, nil
}

func (c *Client) doStatus(ctx context.Context, method, endpoint string, body []byte) (int, error) {
	req, err := c.newRequest(ctx, method, endpoint, body)
	if err != nil {
		return 0, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	if _, err := io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20)); err != nil {
		return 0, err
	}
	return resp.StatusCode, nil
}

func (c *Client) newRequest(ctx context.Context, method, endpoint string, body []byte) (*http.Request, error) {
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+endpoint, bodyReader)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "build request %s %s", method, endpoint)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return req, nil
}
