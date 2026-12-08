package config

import (
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/samber/oops"
	"gopkg.in/yaml.v3"
)

const errDomain = "bsky-mcp.config"

var safeAliasPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

const (
	defaultListenAddr   = "0.0.0.0:8080"
	defaultPDSURL       = "https://bsky.social"
	defaultPollInterval = 45 * time.Second
)

// Config holds the declarative runtime configuration for bsky-mcp.
type Config struct {
	ListenAddr   string
	PDSURL       string
	PollInterval time.Duration
	Accounts     map[string]AccountConfig
}

// AccountConfig defines a single Bluesky account bound to an MCP endpoint and poller.
type AccountConfig struct {
	Handle      string
	Alias       string
	PasswordEnv string
	Password    string
}

type rawConfig struct {
	ListenAddr   string                      `yaml:"listen_addr"`
	PDSURL       string                      `yaml:"pds_url"`
	PollInterval string                      `yaml:"poll_interval"`
	Accounts     map[string]rawAccountConfig `yaml:"accounts"`
}

type rawAccountConfig struct {
	Handle      string `yaml:"handle"`
	Alias       string `yaml:"alias"`
	PasswordEnv string `yaml:"password_env"`
}

// Load reads, parses, and validates the YAML configuration file at path.
// Account App Passwords are resolved via getenv and fail closed if missing.
func Load(path string, getenv func(string) string) (*Config, error) {
	if strings.TrimSpace(path) == "" {
		return nil, oops.In(errDomain).New("config path is required")
	}
	if getenv == nil {
		getenv = os.Getenv
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, oops.In(errDomain).With("path", path).Wrapf(err, "read config %q", path)
	}

	return Parse(data, getenv)
}

// Parse unmarshals and validates YAML configuration bytes.
func Parse(data []byte, getenv func(string) string) (*Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}

	var raw rawConfig
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "parse config yaml")
	}

	listenAddr := strings.TrimSpace(raw.ListenAddr)
	if listenAddr == "" {
		listenAddr = defaultListenAddr
	}

	pdsURL := strings.TrimSpace(raw.PDSURL)
	if pdsURL == "" {
		pdsURL = defaultPDSURL
	}
	parsedPDS, err := url.Parse(pdsURL)
	if err != nil || (parsedPDS.Scheme != "http" && parsedPDS.Scheme != "https") || parsedPDS.Host == "" {
		return nil, oops.In(errDomain).With("pds_url", pdsURL).Errorf("invalid pds_url %q: must be an http or https URL", pdsURL)
	}
	pdsURL = strings.TrimRight(pdsURL, "/")

	pollInterval := defaultPollInterval
	if s := strings.TrimSpace(raw.PollInterval); s != "" {
		d, parseErr := time.ParseDuration(s)
		if parseErr != nil {
			return nil, oops.In(errDomain).With("poll_interval", s).Wrapf(parseErr, "invalid poll_interval %q", s)
		}
		if d <= 0 {
			return nil, oops.In(errDomain).With("poll_interval", d).Errorf("poll_interval must be positive, got %s", d)
		}
		pollInterval = d
	}

	if len(raw.Accounts) == 0 {
		return nil, oops.In(errDomain).New("at least one account must be configured")
	}

	accounts := make(map[string]AccountConfig, len(raw.Accounts))
	seenAliases := make(map[string]string, len(raw.Accounts))
	for key, ra := range raw.Accounts {
		acct, acctErr := validateAccount(key, ra, getenv)
		if acctErr != nil {
			return nil, acctErr
		}
		if prevKey, dup := seenAliases[acct.Alias]; dup {
			return nil, oops.In(errDomain).With("account", key, "alias", acct.Alias).Errorf("account %q: duplicate alias %q (already used by %q)", key, acct.Alias, prevKey)
		}
		seenAliases[acct.Alias] = key
		accounts[key] = acct
	}

	return &Config{
		ListenAddr:   listenAddr,
		PDSURL:       pdsURL,
		PollInterval: pollInterval,
		Accounts:     accounts,
	}, nil
}

func validateAccount(key string, ra rawAccountConfig, getenv func(string) string) (AccountConfig, error) {
	k := strings.TrimSpace(key)
	if k == "" {
		return AccountConfig{}, oops.In(errDomain).New("account key must not be empty")
	}

	handle := strings.TrimSpace(ra.Handle)
	if handle == "" {
		return AccountConfig{}, oops.In(errDomain).With("account", k).Errorf("account %q: handle is required", k)
	}

	alias := strings.TrimSpace(ra.Alias)
	if alias == "" {
		alias = k
	}
	if !safeAliasPattern.MatchString(alias) {
		return AccountConfig{}, oops.In(errDomain).With("account", k, "alias", alias).Errorf("account %q: invalid alias %q: must match %s", k, alias, safeAliasPattern.String())
	}

	passwordEnv := strings.TrimSpace(ra.PasswordEnv)
	if passwordEnv == "" {
		return AccountConfig{}, oops.In(errDomain).With("account", k).Errorf("account %q: password_env is required", k)
	}

	password := strings.TrimSpace(getenv(passwordEnv))
	if password == "" {
		return AccountConfig{}, oops.In(errDomain).With("account", k, "password_env", passwordEnv).Errorf("account %q: environment variable %s is not set", k, passwordEnv)
	}

	return AccountConfig{
		Handle:      handle,
		Alias:       alias,
		PasswordEnv: passwordEnv,
		Password:    password,
	}, nil
}
