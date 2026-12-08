package oauthbroker

import (
	"net/url"
	"os"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/samber/oops"
	"gopkg.in/yaml.v3"
)

const (
	errDomain = "egress-proxy.oauthbroker"

	// DefaultAccount is the implicit account key for single-account providers and legacy rows.
	DefaultAccount = "default"

	// AuthTypeOAuth2 configures a provider that uses OAuth2 authorization code + PKCE and refresh tokens.
	AuthTypeOAuth2 = "oauth2"
	// AuthTypeStatic configures a provider that injects a static Bearer token from an environment variable.
	AuthTypeStatic = "static"

	// AuthStyleBasic sends client credentials via HTTP Basic auth to the token endpoint.
	AuthStyleBasic = "basic"
	// AuthStyleParams sends client credentials in the form body to the token endpoint.
	AuthStyleParams = "params"
	// AuthStylePKCEPublic sends only client_id in the form body (public PKCE client without client_secret).
	AuthStylePKCEPublic = "pkce_public"

	// DefaultRefreshLeeway is the default window before token expiry when proactive refresh triggers.
	DefaultRefreshLeeway = 5 * time.Minute
	// DefaultSystemChannel is the fallback Discord channel name for permanent OAuth2 alerts.
	DefaultSystemChannel = "#aerial-dev"
)

// Config holds the top-level OAuth2 and static Bearer MCP broker configuration.
type Config struct {
	CallbackBaseURL string                    `yaml:"callback_base_url" json:"callback_base_url"`
	AlertURL        string                    `yaml:"alert_url"         json:"alert_url"`
	SystemChannel   string                    `yaml:"system_channel"    json:"system_channel"`
	Providers       map[string]ProviderConfig `yaml:"providers"         json:"providers"`
}

// AccountConfig defines optional per-account overrides for a multi-account OAuth2 provider.
type AccountConfig struct {
	Scopes []string `yaml:"scopes" json:"scopes"`
}

// ProviderConfig defines one upstream MCP provider served by the broker.
type ProviderConfig struct {
	UpstreamURL     string                   `yaml:"upstream_url"      json:"upstream_url"`
	AuthType        string                   `yaml:"auth_type"         json:"auth_type"`
	StaticTokenEnv  string                   `yaml:"static_token_env"  json:"static_token_env"`
	AuthURL         string                   `yaml:"auth_url"          json:"auth_url"`
	TokenURL        string                   `yaml:"token_url"         json:"token_url"`
	ClientID        string                   `yaml:"client_id"         json:"client_id"`
	ClientIDEnv     string                   `yaml:"client_id_env"     json:"client_id_env"`
	ClientSecretEnv string                   `yaml:"client_secret_env" json:"client_secret_env"`
	Scopes          []string                 `yaml:"scopes"            json:"scopes"`
	Accounts        map[string]AccountConfig `yaml:"accounts"          json:"accounts"`
	AuthStyle       string                   `yaml:"auth_style"        json:"auth_style"`
	RefreshLeeway   time.Duration            `yaml:"refresh_leeway"    json:"refresh_leeway"`
	ScanEgress      *bool                    `yaml:"scan_egress"       json:"scan_egress"`
}

func normalizeAccount(account string) string {
	if account == "" {
		return DefaultAccount
	}
	return account
}

// EffectiveAccounts returns the sorted list of configured account names,
// or []string{DefaultAccount} when Accounts is empty.
func (p ProviderConfig) EffectiveAccounts() []string {
	if len(p.Accounts) == 0 {
		return []string{DefaultAccount}
	}
	names := make([]string, 0, len(p.Accounts))
	for name := range p.Accounts {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// EffectiveScopes returns account-specific scopes when configured, falling back to provider Scopes.
func (p ProviderConfig) EffectiveScopes(account string) []string {
	acc := normalizeAccount(account)
	if ac, ok := p.Accounts[acc]; ok && len(ac.Scopes) > 0 {
		return ac.Scopes
	}
	return p.Scopes
}

// HasAccount reports whether account is valid for this provider.
// When Accounts is empty, only DefaultAccount is valid.
// When Accounts is non-empty, only declared account keys are valid.
func (p ProviderConfig) HasAccount(account string) bool {
	acc := normalizeAccount(account)
	if len(p.Accounts) == 0 {
		return acc == DefaultAccount
	}
	_, ok := p.Accounts[acc]
	return ok
}

// EffectiveRefreshLeeway returns RefreshLeeway or DefaultRefreshLeeway when unset.
func (p ProviderConfig) EffectiveRefreshLeeway() time.Duration {
	if p.RefreshLeeway > 0 {
		return p.RefreshLeeway
	}
	return DefaultRefreshLeeway
}

// EffectiveAuthStyle returns AuthStyle or AuthStyleBasic when unset.
func (p ProviderConfig) EffectiveAuthStyle() string {
	if p.AuthStyle == "" {
		return AuthStyleBasic
	}
	return p.AuthStyle
}

// ShouldScanEgress reports whether outbound request bodies should be scanned for secrets.
// Defaults to true when ScanEgress is nil.
func (p ProviderConfig) ShouldScanEgress() bool {
	if p.ScanEgress == nil {
		return true
	}
	return *p.ScanEgress
}

// ResolveClientID returns the inline ClientID if non-empty, otherwise resolves ClientIDEnv via getenv.
func (p ProviderConfig) ResolveClientID(getenv func(string) string) string {
	if id := strings.TrimSpace(p.ClientID); id != "" {
		return id
	}
	if getenv == nil || strings.TrimSpace(p.ClientIDEnv) == "" {
		return ""
	}
	return strings.TrimSpace(getenv(p.ClientIDEnv))
}

// HasOAuth2Providers reports whether any configured provider uses OAuth2.
func (c *Config) HasOAuth2Providers() bool {
	for _, p := range c.Providers {
		if p.AuthType == AuthTypeOAuth2 {
			return true
		}
	}
	return false
}

// EffectiveSystemChannel returns SystemChannel or DefaultSystemChannel when empty.
func (c *Config) EffectiveSystemChannel() string {
	if c == nil || strings.TrimSpace(c.SystemChannel) == "" {
		return DefaultSystemChannel
	}
	return strings.TrimSpace(c.SystemChannel)
}

// Validate checks that all configured providers and top-level URLs are valid.
func (c *Config) Validate() error {
	if c == nil {
		return oops.In(errDomain).New("config is nil")
	}
	if c.HasOAuth2Providers() {
		if err := validateHTTPSURL("callback_base_url", c.CallbackBaseURL); err != nil {
			return err
		}
	}
	for name, p := range c.Providers {
		if err := validateProviderName(name); err != nil {
			return err
		}
		if err := p.validate(name); err != nil {
			return err
		}
	}
	return nil
}

func validateProviderName(name string) error {
	if name == "" || strings.ContainsAny(name, "/ \t\r\n") {
		return oops.In(errDomain).With("provider", name).Errorf("invalid provider name %q", name)
	}
	return nil
}

func validateAccountName(name string) error {
	if name == "" || strings.ContainsAny(name, "/@ \t\r\n") {
		return oops.In(errDomain).With("account", name).Errorf("invalid account name %q", name)
	}
	return nil
}

func (p ProviderConfig) validate(name string) error {
	if err := validateHTTPSURL("upstream_url", p.UpstreamURL); err != nil {
		return oops.In(errDomain).With("provider", name).Wrapf(err, "provider %q", name)
	}
	if p.RefreshLeeway < 0 {
		return oops.In(errDomain).With("provider", name).Errorf("provider %q: refresh_leeway must be non-negative", name)
	}
	switch p.AuthType {
	case AuthTypeStatic:
		if strings.TrimSpace(p.StaticTokenEnv) == "" {
			return oops.In(errDomain).With("provider", name).Errorf("provider %q: static_token_env is required for static auth_type", name)
		}
		if len(p.Accounts) > 0 {
			return oops.In(errDomain).With("provider", name).Errorf("provider %q: accounts is not supported for static auth_type", name)
		}
		return nil
	case AuthTypeOAuth2:
		for accName := range p.Accounts {
			if err := validateAccountName(accName); err != nil {
				return oops.In(errDomain).With("provider", name).Wrapf(err, "provider %q", name)
			}
		}
		if err := validateHTTPSURL("auth_url", p.AuthURL); err != nil {
			return oops.In(errDomain).With("provider", name).Wrapf(err, "provider %q", name)
		}
		if err := validateHTTPSURL("token_url", p.TokenURL); err != nil {
			return oops.In(errDomain).With("provider", name).Wrapf(err, "provider %q", name)
		}
		hasClientID := strings.TrimSpace(p.ClientID) != ""
		hasClientIDEnv := strings.TrimSpace(p.ClientIDEnv) != ""
		if !hasClientID && !hasClientIDEnv {
			return oops.In(errDomain).With("provider", name).Errorf("provider %q: either client_id or client_id_env is required for oauth2 auth_type", name)
		}
		if hasClientID && hasClientIDEnv {
			return oops.In(errDomain).With("provider", name).Errorf("provider %q: client_id and client_id_env are mutually exclusive", name)
		}
		switch p.EffectiveAuthStyle() {
		case AuthStyleBasic, AuthStyleParams:
			if strings.TrimSpace(p.ClientSecretEnv) == "" {
				return oops.In(errDomain).With("provider", name).Errorf("provider %q: client_secret_env is required for auth_style %q", name, p.EffectiveAuthStyle())
			}
		case AuthStylePKCEPublic:
			// Public PKCE clients do not require a client secret.
		default:
			return oops.In(errDomain).With("provider", name).Errorf("provider %q: unsupported auth_style %q", name, p.AuthStyle)
		}
		return nil
	default:
		return oops.In(errDomain).With("provider", name).Errorf("provider %q: unsupported auth_type %q", name, p.AuthType)
	}
}

func validateHTTPSURL(field, raw string) error {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return oops.In(errDomain).Errorf("%s is required", field)
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "parse %s", field)
	}
	if u.Scheme != "https" || u.Host == "" {
		return oops.In(errDomain).Errorf("%s must be a valid https URL with a host", field)
	}
	return nil
}

// ParseConfig unmarshals and validates YAML broker configuration bytes.
func ParseConfig(data []byte) (*Config, error) {
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "unmarshal oauth broker config")
	}
	if cfg.Providers == nil {
		cfg.Providers = map[string]ProviderConfig{}
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

// LoadConfig reads, parses, and validates a YAML broker configuration file.
func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, oops.In(errDomain).With("path", path).Wrapf(err, "read oauth broker config")
	}
	return ParseConfig(data)
}

// ConfigHolder provides lock-free atomic reads and hot reloads of Config.
type ConfigHolder struct {
	current atomic.Pointer[Config]
}

// NewConfigHolder initializes a ConfigHolder with an already-validated Config.
func NewConfigHolder(cfg *Config) (*ConfigHolder, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	h := &ConfigHolder{}
	h.current.Store(cfg)
	return h, nil
}

// Current returns the active Config snapshot.
func (h *ConfigHolder) Current() *Config {
	return h.current.Load()
}

// Store validates and atomically swaps in a new Config snapshot.
func (h *ConfigHolder) Store(cfg *Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	h.current.Store(cfg)
	return nil
}

// ReloadFile reads, validates, and atomically swaps in a new Config from disk.
// On error, the previous Last Known Good Config remains active.
func (h *ConfigHolder) ReloadFile(path string) error {
	cfg, err := LoadConfig(path)
	if err != nil {
		return err
	}
	h.current.Store(cfg)
	return nil
}
