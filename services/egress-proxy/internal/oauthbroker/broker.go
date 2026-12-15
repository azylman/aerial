package oauthbroker

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/sanitizer"
)

const (
	defaultTokenTimeout   = 15 * time.Second
	defaultAlertTimeout   = 5 * time.Second
	maxTokenResponseBytes = 64 << 10
	maxLastErrorLen       = 256
)

var (
	// ErrUnknownProvider is returned when a requested provider is not in the active config.
	ErrUnknownProvider = errors.New("unknown oauth broker provider")
	// ErrUnknownAccount is returned when a requested account is not declared for the provider.
	ErrUnknownAccount = errors.New("unknown oauth broker account")
	// ErrMissingCredential is returned when a required env var (static token or client ID/secret) is unset.
	ErrMissingCredential = errors.New("missing provider credential in environment")
	// ErrStoreUnavailable is returned when an OAuth2 operation is attempted without a configured Store.
	ErrStoreUnavailable = errors.New("oauth store is not configured")
)

// ProviderStatus is the non-secret status summary returned by GET /oauth/status.
type ProviderStatus struct {
	Provider        string     `json:"provider"`
	Account         string     `json:"account"`
	AuthType        string     `json:"auth_type"`
	Connected       bool       `json:"connected"`
	Status          string     `json:"status"`
	Scope           string     `json:"scope,omitempty"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
	LastError       string     `json:"last_error,omitempty"`
	LastRefreshedAt *time.Time `json:"last_refreshed_at,omitempty"`
}

// Option customizes a Broker instance.
type Option func(*Broker)

// WithGetenv overrides os.Getenv for reading credentials from the environment.
func WithGetenv(fn func(string) string) Option {
	return func(b *Broker) {
		if fn != nil {
			b.getenv = fn
		}
	}
}

// WithTokenClient overrides the HTTP client used for OAuth2 token endpoint requests.
func WithTokenClient(c *http.Client) Option {
	return func(b *Broker) {
		if c != nil {
			b.tokenClient = c
		}
	}
}

// WithProxyClient overrides the HTTP client used for upstream MCP proxy requests.
func WithProxyClient(c *http.Client) Option {
	return func(b *Broker) {
		if c != nil {
			b.proxyClient = c
		}
	}
}

// WithAlertClient overrides the HTTP client used for permanent-error alerts.
func WithAlertClient(c *http.Client) Option {
	return func(b *Broker) {
		if c != nil {
			b.alertClient = c
		}
	}
}

// WithClock overrides time.Now for deterministic expiry testing.
func WithClock(fn func() time.Time) Option {
	return func(b *Broker) {
		if fn != nil {
			b.now = fn
		}
	}
}

// Broker manages OAuth2 and static Bearer credentials for upstream MCP providers.
type Broker struct {
	cfg         *ConfigHolder
	store       *Store
	getenv      func(string) string
	tokenClient *http.Client
	proxyClient *http.Client
	alertClient *http.Client
	now         func() time.Time
}

// NewBroker constructs a Broker. When store is nil, static Bearer providers
// remain active while OAuth2 operations return ErrStoreUnavailable.
func NewBroker(cfg *ConfigHolder, store *Store, opts ...Option) (*Broker, error) {
	if cfg == nil || cfg.Current() == nil {
		return nil, oops.In(errDomain).New("config holder is nil or empty")
	}
	b := &Broker{
		cfg:    cfg,
		store:  store,
		getenv: os.Getenv,
		tokenClient: &http.Client{
			Timeout:   defaultTokenTimeout,
			Transport: cloneDefaultTransport(),
		},
		proxyClient: &http.Client{
			Timeout:   0,
			Transport: cloneDefaultTransport(),
		},
		alertClient: &http.Client{
			Timeout:   defaultAlertTimeout,
			Transport: cloneDefaultTransport(),
		},
		now: time.Now,
	}
	for _, opt := range opts {
		opt(b)
	}
	return b, nil
}

func cloneDefaultTransport() *http.Transport {
	if dt, ok := http.DefaultTransport.(*http.Transport); ok && dt != nil {
		return dt.Clone()
	}
	return &http.Transport{}
}

func (b *Broker) lookupProvider(provider string) (*Config, ProviderConfig, error) {
	cfg := b.cfg.Current()
	pc, ok := cfg.Providers[provider]
	if !ok {
		return nil, ProviderConfig{}, ErrUnknownProvider
	}
	return cfg, pc, nil
}

func (b *Broker) lookupProviderAccount(provider, account string) (*Config, ProviderConfig, string, error) {
	cfg, pc, err := b.lookupProvider(provider)
	if err != nil {
		return nil, ProviderConfig{}, "", err
	}
	acc := normalizeAccount(account)
	if !pc.HasAccount(acc) {
		return nil, ProviderConfig{}, "", ErrUnknownAccount
	}
	return cfg, pc, acc, nil
}

// GetAccessToken returns a valid Bearer token for (provider, account).
// Empty account defaults to DefaultAccount.
// Static providers resolve directly from env with zero DB access.
// OAuth2 providers read from Postgres and proactively refresh within refresh_leeway.
func (b *Broker) GetAccessToken(ctx context.Context, provider, account string) (string, error) {
	cfg, pc, acc, err := b.lookupProviderAccount(provider, account)
	if err != nil {
		return "", err
	}
	if pc.AuthType == AuthTypeStatic {
		tok := strings.TrimSpace(b.getenv(pc.StaticTokenEnv))
		if tok == "" {
			return "", oops.In(errDomain).With("provider", provider).Wrapf(ErrMissingCredential, "static token env %q is empty", pc.StaticTokenEnv)
		}
		return tok, nil
	}
	if b.store == nil {
		return "", ErrStoreUnavailable
	}

	conn, err := b.store.GetConnection(ctx, provider, acc)
	if err != nil {
		return "", err
	}
	if conn.Status == StatusNeedsReauth {
		return "", ErrNeedsReauth
	}
	if !needsRefresh(conn, pc.EffectiveRefreshLeeway(), b.now()) {
		return conn.AccessToken, nil
	}
	tok, refreshErr := b.refreshLocked(ctx, cfg, provider, acc, pc, "")
	if refreshErr != nil {
		if !errors.Is(refreshErr, ErrNeedsReauth) && (conn.ExpiresAt == nil || conn.ExpiresAt.After(b.now())) {
			slog.Warn("oauthbroker: proactive refresh failed transiently; serving unexpired token", "provider", provider, "account", acc, "error", refreshErr)
			return conn.AccessToken, nil
		}
		return "", refreshErr
	}
	return tok, nil
}

// RefreshIfTokenMatches performs a compare-and-swap refresh inside a Postgres
// FOR UPDATE transaction when an upstream returns 401 for usedAccessToken.
// If another caller or pod already refreshed the token, it returns the fresh token
// without calling the upstream token endpoint again.
func (b *Broker) RefreshIfTokenMatches(ctx context.Context, provider, account, usedAccessToken string) (string, error) {
	cfg, pc, acc, err := b.lookupProviderAccount(provider, account)
	if err != nil {
		return "", err
	}
	if pc.AuthType != AuthTypeOAuth2 {
		return "", oops.In(errDomain).With("provider", provider).New("cannot refresh non-oauth2 provider")
	}
	if b.store == nil {
		return "", ErrStoreUnavailable
	}
	return b.refreshLocked(ctx, cfg, provider, acc, pc, usedAccessToken)
}

func (b *Broker) refreshLocked(ctx context.Context, cfg *Config, provider, account string, pc ProviderConfig, usedAccessToken string) (string, error) {
	res, err := b.store.WithLockedConnection(ctx, provider, account, func(txCtx context.Context, conn *Connection) (*RefreshUpdate, error) {
		if conn.Status == StatusNeedsReauth {
			return nil, ErrNeedsReauth
		}
		if usedAccessToken != "" {
			if conn.AccessToken != usedAccessToken {
				return &RefreshUpdate{NoChange: true}, nil
			}
		} else if !needsRefresh(conn, pc.EffectiveRefreshLeeway(), b.now()) {
			return &RefreshUpdate{NoChange: true}, nil
		}

		if conn.RefreshToken == "" {
			return &RefreshUpdate{PermanentErr: "missing refresh token"}, nil
		}

		form := url.Values{
			"grant_type":    {"refresh_token"},
			"refresh_token": {conn.RefreshToken},
		}
		tok, err := b.exchangeToken(txCtx, provider, pc, form)
		if err != nil {
			var tokErr *oauthTokenError
			if errors.As(err, &tokErr) && tokErr.permanent {
				return &RefreshUpdate{PermanentErr: tokErr.sanitized}, nil
			}
			return nil, err
		}

		var expiresAt *time.Time
		if tok.ExpiresIn > 0 {
			t := b.now().Add(time.Duration(tok.ExpiresIn) * time.Second)
			expiresAt = &t
		}
		return &RefreshUpdate{
			AccessToken:  tok.AccessToken,
			RefreshToken: tok.RefreshToken,
			TokenType:    tok.TokenType,
			Scope:        tok.Scope,
			ExpiresAt:    expiresAt,
		}, nil
	})
	if err != nil {
		return "", err
	}
	if res.Permanent {
		if res.ShouldAlert {
			alertCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), defaultAlertTimeout)
			defer cancel()
			b.sendReauthAlert(alertCtx, cfg, provider, account, res.Connection.LastError)
		}
		return "", ErrNeedsReauth
	}
	return res.Connection.AccessToken, nil
}

// ExchangeAuthCode exchanges an authorization code and PKCE verifier for tokens
// and upserts an active connection in Postgres for (provider, account).
func (b *Broker) ExchangeAuthCode(ctx context.Context, provider, account, code, codeVerifier string) (*Connection, error) {
	cfg, pc, acc, err := b.lookupProviderAccount(provider, account)
	if err != nil {
		return nil, err
	}
	if pc.AuthType != AuthTypeOAuth2 {
		return nil, oops.In(errDomain).With("provider", provider).New("provider does not use oauth2")
	}
	if b.store == nil {
		return nil, ErrStoreUnavailable
	}

	redirectURI := strings.TrimRight(cfg.CallbackBaseURL, "/") + "/oauth/" + url.PathEscape(provider) + "/callback"
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"redirect_uri":  {redirectURI},
		"code_verifier": {codeVerifier},
	}
	tok, err := b.exchangeToken(ctx, provider, pc, form)
	if err != nil {
		return nil, err
	}

	var expiresAt *time.Time
	if tok.ExpiresIn > 0 {
		t := b.now().Add(time.Duration(tok.ExpiresIn) * time.Second)
		expiresAt = &t
	}
	conn := &Connection{
		Provider:     provider,
		Account:      acc,
		AccessToken:  tok.AccessToken,
		RefreshToken: tok.RefreshToken,
		TokenType:    tok.TokenType,
		Scope:        tok.Scope,
		ExpiresAt:    expiresAt,
		Status:       StatusActive,
	}
	if err := b.store.UpsertConnection(ctx, conn); err != nil {
		return nil, err
	}
	return conn, nil
}

// Status returns non-secret connection status for all configured (provider, account) pairs.
func (b *Broker) Status(ctx context.Context) ([]ProviderStatus, error) {
	cfg := b.cfg.Current()

	var dbStatuses map[ConnectionKey]ConnectionStatus
	if b.store != nil && cfg.HasOAuth2Providers() {
		var err error
		dbStatuses, err = b.store.ListConnectionStatuses(ctx)
		if err != nil {
			return nil, err
		}
	}

	names := make([]string, 0, len(cfg.Providers))
	for name := range cfg.Providers {
		names = append(names, name)
	}
	sort.Strings(names)

	out := make([]ProviderStatus, 0, len(names))
	for _, name := range names {
		pc := cfg.Providers[name]
		if pc.AuthType == AuthTypeStatic {
			configured := strings.TrimSpace(b.getenv(pc.StaticTokenEnv)) != ""
			status := "configured"
			if !configured {
				status = "missing_env"
			}
			out = append(out, ProviderStatus{
				Provider:  name,
				Account:   DefaultAccount,
				AuthType:  pc.AuthType,
				Connected: configured,
				Status:    status,
			})
			continue
		}
		for _, acc := range pc.EffectiveAccounts() {
			if b.store == nil {
				out = append(out, ProviderStatus{
					Provider:  name,
					Account:   acc,
					AuthType:  pc.AuthType,
					Connected: false,
					Status:    "store_unavailable",
				})
				continue
			}
			if cs, ok := dbStatuses[ConnectionKey{Provider: name, Account: acc}]; ok {
				out = append(out, ProviderStatus{
					Provider:        name,
					Account:         acc,
					AuthType:        pc.AuthType,
					Connected:       cs.Status == StatusActive,
					Status:          cs.Status,
					Scope:           cs.Scope,
					ExpiresAt:       cs.ExpiresAt,
					LastError:       cs.LastError,
					LastRefreshedAt: cs.LastRefreshedAt,
				})
				continue
			}
			out = append(out, ProviderStatus{
				Provider:  name,
				Account:   acc,
				AuthType:  pc.AuthType,
				Connected: false,
				Status:    "disconnected",
			})
		}
	}
	return out, nil
}

type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	Scope        string `json:"scope"`
	ExpiresIn    int64  `json:"expires_in"`
}

type oauthErrorResponse struct {
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

type oauthTokenError struct {
	statusCode int
	code       string
	permanent  bool
	sanitized  string
}

func (e *oauthTokenError) Error() string {
	return e.sanitized
}

func (b *Broker) exchangeToken(ctx context.Context, provider string, pc ProviderConfig, form url.Values) (*tokenResponse, error) {
	clientID := pc.ResolveClientID(b.getenv)
	if clientID == "" {
		if strings.TrimSpace(pc.ClientIDEnv) != "" {
			return nil, oops.In(errDomain).With("provider", provider).Wrapf(ErrMissingCredential, "client_id env %q is empty", pc.ClientIDEnv)
		}
		return nil, oops.In(errDomain).With("provider", provider).Wrapf(ErrMissingCredential, "client_id is empty")
	}
	var clientSecret string
	style := pc.EffectiveAuthStyle()
	if style == AuthStyleBasic || style == AuthStyleParams {
		clientSecret = strings.TrimSpace(b.getenv(pc.ClientSecretEnv))
		if clientSecret == "" {
			return nil, oops.In(errDomain).With("provider", provider).Wrapf(ErrMissingCredential, "client_secret env %q is empty", pc.ClientSecretEnv)
		}
	}

	switch style {
	case AuthStyleParams:
		form.Set("client_id", clientID)
		form.Set("client_secret", clientSecret)
	case AuthStylePKCEPublic:
		form.Set("client_id", clientID)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, pc.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, oops.In(errDomain).With("provider", provider).Wrapf(err, "build token request")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if style == AuthStyleBasic {
		req.SetBasicAuth(clientID, clientSecret)
	}

	resp, err := b.tokenClient.Do(req)
	if err != nil {
		return nil, oops.In(errDomain).With("provider", provider).Wrapf(err, "token endpoint request failed")
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxTokenResponseBytes))
	if err != nil {
		return nil, oops.In(errDomain).With("provider", provider).Wrapf(err, "read token response")
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, classifyTokenError(resp.StatusCode, body)
	}

	var tok tokenResponse
	if err := json.Unmarshal(body, &tok); err != nil {
		return nil, oops.In(errDomain).With("provider", provider).Wrapf(err, "decode token response")
	}
	if tok.AccessToken == "" {
		return nil, oops.In(errDomain).With("provider", provider).New("token response missing access_token")
	}
	return &tok, nil
}

func classifyTokenError(statusCode int, body []byte) error {
	var parsed oauthErrorResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		parsed = oauthErrorResponse{}
	}
	code := strings.TrimSpace(parsed.Error)
	permanent := isPermanentOAuthError(code, parsed.ErrorDescription)

	msg := code
	if parsed.ErrorDescription != "" {
		if msg != "" {
			msg += ": " + parsed.ErrorDescription
		} else {
			msg = parsed.ErrorDescription
		}
	}
	if msg == "" {
		msg = "upstream token endpoint returned HTTP " + http.StatusText(statusCode)
	}
	msg = sanitizeErrorText(msg)
	return &oauthTokenError{
		statusCode: statusCode,
		code:       code,
		permanent:  permanent,
		sanitized:  msg,
	}
}

func isPermanentOAuthError(code, description string) bool {
	switch code {
	case "invalid_grant", "invalid_client", "unauthorized_client":
		return true
	case "invalid_request":
		desc := strings.ToLower(description)
		return strings.Contains(desc, "token was invalid") ||
			strings.Contains(desc, "invalid refresh token") ||
			strings.Contains(desc, "refresh token")
	default:
		return false
	}
}

func sanitizeErrorText(raw string) string {
	cleaned := sanitizer.SanitizeString(strings.TrimSpace(raw))
	cleaned = strings.ReplaceAll(cleaned, "\r", " ")
	cleaned = strings.ReplaceAll(cleaned, "\n", " ")
	if len(cleaned) > maxLastErrorLen {
		cleaned = cleaned[:maxLastErrorLen]
	}
	return cleaned
}

func needsRefresh(conn *Connection, leeway time.Duration, now time.Time) bool {
	if conn.ExpiresAt == nil {
		return false
	}
	return !now.Add(leeway).Before(*conn.ExpiresAt)
}

func (b *Broker) sendReauthAlert(ctx context.Context, cfg *Config, provider, account, reason string) {
	if cfg == nil || strings.TrimSpace(cfg.AlertURL) == "" {
		return
	}
	label := provider
	if acc := normalizeAccount(account); acc != DefaultAccount {
		label = provider + " (" + acc + ")"
	}
	payload, err := json.Marshal(map[string]string{
		"channel_id": cfg.EffectiveSystemChannel(),
		"content":    "OAuth2 provider " + label + " requires re-authorization (" + sanitizeErrorText(reason) + ").",
	})
	if err != nil {
		return
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.AlertURL, bytes.NewReader(payload))
	if err != nil {
		slog.Warn("oauthbroker: failed to build alert request", "provider", provider, "error", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.alertClient.Do(req)
	if err != nil {
		slog.Warn("oauthbroker: failed to send reauth alert", "provider", provider, "error", err)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		slog.Warn("oauthbroker: reauth alert rejected by alert endpoint", "provider", provider, "status", resp.StatusCode)
	}
	if _, err := io.Copy(io.Discard, io.LimitReader(resp.Body, 4096)); err != nil {
		slog.Warn("oauthbroker: failed to drain alert response", "provider", provider, "error", err)
	}
}
