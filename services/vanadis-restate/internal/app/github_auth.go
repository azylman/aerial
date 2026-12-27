package app

// GitHub REST authentication for vanadis-restate: every GitHub REST client
// (prstate, cilog, executor REST) shares one githubauth.Transport whose
// credential is picked per request by the github_credential setting in
// DefaultServiceConfigPath (vanadis_restate.github_credential: app|pat,
// default app). The App private key stays env; the App IDs are non-secret
// YAML read once at startup; the choice is non-secret YAML
// read JIT so an aerial-config PR moves traffic without a restart.

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/samber/oops"
	"gopkg.in/yaml.v3"

	"github.com/azylman/aerial/pkg/configrepo"
	"github.com/azylman/aerial/pkg/githubauth"
	"github.com/azylman/aerial/pkg/tracing"
)

// DefaultServiceConfigPath is the non-secret vanadis YAML holding the
// vanadis_restate section.
const DefaultServiceConfigPath = "/share/aerial-config/services/vanadis/vanadis.yaml"

// credentialReloadInterval bounds how often the credential file is re-read.
const credentialReloadInterval = 30 * time.Second

// githubAPIHost is the only host the transport authenticates.
const githubAPIHost = "api.github.com"

var (
	githubRequestsBySource = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "github_requests_by_source_total",
		Help: "GitHub REST requests sent, by credential source (app or pat).",
	}, []string{"source"})
	githubRateLimitRemaining = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "github_rate_limit_remaining",
		Help: "Last X-RateLimit-Remaining GitHub returned, by credential source.",
	}, []string{"source"})
	githubTokenMints = prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "github_token_mint_total",
		Help: "GitHub App installation token mints, by result.",
	}, []string{"result"})
	githubCredentialConfigured = prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "github_credential_configured",
		Help: "1 for the github_credential choice currently configured (app or pat), 0 otherwise.",
	}, []string{"credential"})
)

func init() {
	for _, c := range []prometheus.Collector{githubRequestsBySource, githubRateLimitRemaining, githubTokenMints, githubCredentialConfigured} {
		if err := prometheus.Register(c); err != nil {
			if _, ok := errors.AsType[prometheus.AlreadyRegisteredError](err); !ok {
				panic(fmt.Sprintf("app: register metric: %v", err))
			}
		}
	}
}

// promGitHubMetrics backs githubauth.Metrics with the default registry.
type promGitHubMetrics struct{}

func (promGitHubMetrics) IncRequest(source string) {
	githubRequestsBySource.WithLabelValues(source).Inc()
}

func (promGitHubMetrics) SetRateLimitRemaining(source string, remaining float64) {
	githubRateLimitRemaining.WithLabelValues(source).Set(remaining)
}

func (promGitHubMetrics) IncTokenMint(result string) {
	githubTokenMints.WithLabelValues(result).Inc()
}

// DefaultMaxActiveChunks is the default per-build max parallel chunk concurrency.
const (
	MinMaxActiveChunks     = 1
	MaxMaxActiveChunks     = 6
	DefaultMaxActiveChunks = 6
)

// serviceYAML is the subset of DefaultServiceConfigPath vanadis-restate reads.
type serviceYAML struct {
	VanadisRestate struct {
		GitHubCredential *string `yaml:"github_credential"`
		// MaxActiveChunks overrides the per-build max parallel chunk concurrency (1..6).
		MaxActiveChunks *int `yaml:"max_active_chunks"`
		// GitHubOwner qualifies bare repo names; read once at startup.
		GitHubOwner string `yaml:"github_owner"`
		// GitHubAppID and GitHubAppInstallationID are the GitHub App's
		// numeric IDs (not secrets); read once at startup.
		GitHubAppID             string `yaml:"github_app_id"`
		GitHubAppInstallationID string `yaml:"github_app_installation_id"`
	} `yaml:"vanadis_restate"`
}

// ServiceSettings are the startup values read from the service config.
type ServiceSettings struct {
	GitHubOwner             string
	GitHubAppID             string
	GitHubAppInstallationID string
}

// ReadServiceSettings reads the vanadis_restate startup settings from the
// service config at path. A read or parse failure, or an unset or blank
// github_owner, is an error: there is no code default, so vanadis-restate
// refuses to start without it. The App IDs are optional.
func ReadServiceSettings(path string, readFile func(string) ([]byte, error)) (ServiceSettings, error) {
	data, err := readFile(path)
	if err != nil {
		return ServiceSettings{}, oops.In(errDomain).Wrapf(err, "read service config %s", path)
	}
	var cfg serviceYAML
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return ServiceSettings{}, oops.In(errDomain).Wrapf(err, "parse service config %s", path)
	}
	owner := strings.Trim(strings.TrimSpace(cfg.VanadisRestate.GitHubOwner), "/")
	if owner == "" {
		return ServiceSettings{}, oops.In(errDomain).Errorf("vanadis_restate.github_owner is not set in %s", path)
	}
	return ServiceSettings{
		GitHubOwner:             owner,
		GitHubAppID:             strings.TrimSpace(cfg.VanadisRestate.GitHubAppID),
		GitHubAppInstallationID: strings.TrimSpace(cfg.VanadisRestate.GitHubAppInstallationID),
	}, nil
}

// ReadServiceSettingsWithFallback resolves the owner and App IDs through
// pkg/configrepo: config.yaml's config_repo block wins, then the legacy
// vanadis.yaml values, then AERIAL_CONFIG_REPO_URL / GITHUB_APP_ID /
// GITHUB_APP_INSTALLATION_ID. A missing vanadis.yaml is allowed; any other
// read or parse failure, or an owner unresolved from every source, is an error.
func ReadServiceSettingsWithFallback(servicePath, rootConfigPath string, readFile func(string) ([]byte, error), getenv func(string) string) (ServiceSettings, error) {
	var cfg serviceYAML
	data, err := readFile(servicePath)
	switch {
	case err == nil:
		if uErr := yaml.Unmarshal(data, &cfg); uErr != nil {
			return ServiceSettings{}, oops.In(errDomain).Wrapf(uErr, "parse service config %s", servicePath)
		}
	case errors.Is(err, os.ErrNotExist):
	default:
		return ServiceSettings{}, oops.In(errDomain).Wrapf(err, "read service config %s", servicePath)
	}
	vr := cfg.VanadisRestate
	resolved, err := configrepo.Load(rootConfigPath, readFile, configrepo.LegacyValues{
		Owner:                   vr.GitHubOwner,
		GitHubAppID:             vr.GitHubAppID,
		GitHubAppInstallationID: vr.GitHubAppInstallationID,
	}, getenv)
	if err != nil {
		return ServiceSettings{}, oops.In(errDomain).Wrapf(err, "resolve config_repo")
	}
	owner := strings.Trim(strings.TrimSpace(resolved.Owner), "/")
	if owner == "" {
		return ServiceSettings{}, oops.In(errDomain).Errorf("github owner is not set in config_repo (%s), vanadis_restate.github_owner (%s), or AERIAL_CONFIG_REPO_URL", rootConfigPath, servicePath)
	}
	return ServiceSettings{
		GitHubOwner:             owner,
		GitHubAppID:             strings.TrimSpace(resolved.GitHubAppID),
		GitHubAppInstallationID: strings.TrimSpace(resolved.GitHubAppInstallationID),
	}, nil
}

// WithServiceSettings returns c with the resolved owner and App IDs applied.
func (c Config) WithServiceSettings(s ServiceSettings) Config {
	c.GitHubOwner = s.GitHubOwner
	c.GitHubAppID = s.GitHubAppID
	c.GitHubAppInstallationID = s.GitHubAppInstallationID
	return c
}

// parseGitHubCredential resolves the github_credential choice from one read
// of the config file. A missing file or unset key selects app; a read or
// parse failure or an unknown value keeps last and reports the problem.
func parseGitHubCredential(data []byte, readErr error, last string) (string, string) {
	if readErr != nil {
		if errors.Is(readErr, os.ErrNotExist) {
			return githubauth.SourceApp, ""
		}
		return last, fmt.Sprintf("read config: %v", readErr)
	}
	var cfg serviceYAML
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return last, fmt.Sprintf("parse config: %v", err)
	}
	if cfg.VanadisRestate.GitHubCredential == nil {
		return githubauth.SourceApp, ""
	}
	switch v := strings.ToLower(strings.TrimSpace(*cfg.VanadisRestate.GitHubCredential)); v {
	case "":
		return githubauth.SourceApp, ""
	case githubauth.SourceApp, githubauth.SourcePAT:
		return v, ""
	default:
		return last, fmt.Sprintf("github_credential %q is not app or pat", v)
	}
}

// credentialSetting serves the github_credential choice, re-reading the
// config file at most every credentialReloadInterval and keeping the last
// good value on errors.
type credentialSetting struct {
	path     string
	readFile func(string) ([]byte, error)
	now      func() time.Time
	logger   *slog.Logger

	mu      sync.Mutex
	current string
	readAt  time.Time
	loaded  bool
}

func newCredentialSetting(path string, readFile func(string) ([]byte, error), now func() time.Time, logger *slog.Logger) *credentialSetting {
	return &credentialSetting{path: path, readFile: readFile, now: now, logger: logger, current: githubauth.SourceApp}
}

// Current returns the configured credential ("app" or "pat").
func (c *credentialSetting) Current() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if c.loaded && now.Sub(c.readAt) < credentialReloadInterval {
		return c.current
	}
	data, err := c.readFile(c.path)
	next, problem := parseGitHubCredential(data, err, c.current)
	if problem != "" {
		c.logger.Error("[vanadis-restate] github_credential config error; keeping last good value", "path", c.path, "error", problem, "credential", next)
	} else if next != c.current || !c.loaded {
		c.logger.Info("[vanadis-restate] github_credential configured", "credential", next)
	}
	c.current, c.readAt, c.loaded = next, now, true
	for _, cred := range []string{githubauth.SourceApp, githubauth.SourcePAT} {
		v := 0.0
		if cred == next {
			v = 1
		}
		githubCredentialConfigured.WithLabelValues(cred).Set(v)
	}
	return next
}

// parseMaxActiveChunks resolves vanadis_restate.max_active_chunks from one read
// of the config file. A missing file or unset key selects DefaultMaxActiveChunks
// with configured=false; a read or parse failure or out-of-range value keeps
// last/lastConfigured and reports the problem.
func parseMaxActiveChunks(data []byte, readErr error, last int, lastConfigured bool) (int, bool, string) {
	if readErr != nil {
		if errors.Is(readErr, os.ErrNotExist) {
			return DefaultMaxActiveChunks, false, ""
		}
		return last, lastConfigured, fmt.Sprintf("read config: %v", readErr)
	}
	var cfg serviceYAML
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return last, lastConfigured, fmt.Sprintf("parse config: %v", err)
	}
	if cfg.VanadisRestate.MaxActiveChunks == nil {
		return DefaultMaxActiveChunks, false, ""
	}
	v := *cfg.VanadisRestate.MaxActiveChunks
	if v < MinMaxActiveChunks || v > MaxMaxActiveChunks {
		return last, lastConfigured, fmt.Sprintf("max_active_chunks %d is outside [%d, %d]", v, MinMaxActiveChunks, MaxMaxActiveChunks)
	}
	return v, true, ""
}

// maxActiveChunksSetting serves vanadis_restate.max_active_chunks, re-reading
// the config file at most every credentialReloadInterval and keeping the last
// good value on errors.
type maxActiveChunksSetting struct {
	path     string
	readFile func(string) ([]byte, error)
	now      func() time.Time
	logger   *slog.Logger

	mu         sync.Mutex
	current    int
	configured bool
	readAt     time.Time
	loaded     bool
}

func newMaxActiveChunksSetting(path string, readFile func(string) ([]byte, error), now func() time.Time, logger *slog.Logger) *maxActiveChunksSetting {
	return &maxActiveChunksSetting{
		path:     path,
		readFile: readFile,
		now:      now,
		logger:   logger,
		current:  DefaultMaxActiveChunks,
	}
}

// Current returns the effective max active chunks (1..6) and whether it was
// explicitly configured in the service YAML.
func (m *maxActiveChunksSetting) Current() (int, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.now()
	if m.loaded && now.Sub(m.readAt) < credentialReloadInterval {
		return m.current, m.configured
	}
	data, err := m.readFile(m.path)
	next, nextConfigured, problem := parseMaxActiveChunks(data, err, m.current, m.configured)
	if problem != "" {
		m.logger.Error("[vanadis-restate] max_active_chunks config error; keeping last good value", "path", m.path, "error", problem, "max_active_chunks", next)
	} else if next != m.current || nextConfigured != m.configured || !m.loaded {
		m.logger.Info("[vanadis-restate] max_active_chunks configured", "max_active_chunks", next, "configured", nextConfigured)
	}
	m.current, m.configured, m.readAt, m.loaded = next, nextConfigured, now, true
	return next, nextConfigured
}

// CurrentLimit returns the effective max active chunks limit.
func (m *maxActiveChunksSetting) CurrentLimit() int {
	limit, _ := m.Current()
	return limit
}

// gitHubAuthValues are the GitHub credential inputs fixed at startup.
type gitHubAuthValues struct {
	AppID          string
	InstallationID string
	PrivateKeyPEM  string
	PAT            string
}

// newGitHubTokenSource builds the app source (falling back to PAT when it
// cannot mint, and plain PAT when the App env is unset) plus a static PAT
// source, selected per request by choose.
func newGitHubTokenSource(v gitHubAuthValues, choose func() string, mintClient *http.Client, logger *slog.Logger) githubauth.TokenSource {
	app := githubauth.NewTokenSourceFromValues(v.AppID, v.InstallationID, v.PrivateKeyPEM, v.PAT, githubauth.FromValuesOptions{
		Client:  mintClient,
		Logger:  logger,
		Metrics: promGitHubMetrics{},
	})
	return githubauth.NewSelectingTokenSource(app, githubauth.NewStaticTokenSource(v.PAT), choose)
}

// newGitHubHTTPClient returns a traced client whose transport injects the
// src credential into api.github.com requests over base (nil means
// http.DefaultTransport) and records per-source metrics. Requests to any other host pass through without credentials.
func newGitHubHTTPClient(src githubauth.TokenSource, base http.RoundTripper, timeout time.Duration) *http.Client {
	return tracing.ExternalClient(&http.Client{
		Timeout:   timeout,
		Transport: githubauth.NewTransport(base, src, githubAPIHost, githubauth.WithMetrics(promGitHubMetrics{})),
	})
}
