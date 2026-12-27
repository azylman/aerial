package config

import (
	"errors"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/samber/oops"
	"gopkg.in/yaml.v3"

	"github.com/azylman/aerial/pkg/configrepo"
	"github.com/azylman/aerial/pkg/discordutil"
	"github.com/azylman/aerial/pkg/githubapi"
	"github.com/azylman/aerial/pkg/k8sauth"
	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/services/synapse/internal/model"
)

const errDomain = "synapse.config"

// BotConfig holds configuration for one Discord bot managed by synapse.
type BotConfig struct {
	TokenEnv     string `yaml:"token_env"`
	DiscordToken string `yaml:"-"`
	EriURL       string `yaml:"eri_url"`
	DefaultOwner bool   `yaml:"default_owner"`
}

// Config holds runtime configuration for synapse.
type Config struct {
	Port        string
	GitHubToken string
	// GitHubAPIURL is the GitHub REST base URL: https://api.github.com in
	// production. Tests point it at a local server through this field.
	GitHubAPIURL        string
	GitHubCredential    string
	GitHubWebhookSecret string
	// GitHubOwner qualifies bare repo names ("aerial" -> "<owner>/aerial")
	// before they address a Restate PRObject/RepoObject. Bound at startup.
	GitHubOwner string
	// GitHubAppID and GitHubAppInstallationID identify the GitHub App
	// (non-secret), resolved via pkg/configrepo: config.yaml config_repo
	// first, then the legacy service YAML keys, then the GITHUB_APP_ID /
	// GITHUB_APP_INSTALLATION_ID env vars. The token source is built once
	// at startup, so both require a restart.
	GitHubAppID             string
	GitHubAppInstallationID string
	RestateURL              string
	RestatePRService        string
	RestateRepoService      string
	BrainURL                string
	EriURL                  string
	NATSURL                 string
	SystemChannelID         string
	AutoUpdatePRAuthors     []string
	// Bots maps each agent to its Discord bot. Required: ValidateRequired
	// rejects an empty map, so startup fails and a hot reload keeps the
	// last known good config.
	Bots                 map[string]BotConfig
	K8sAuthEnabled       bool
	K8sAuthConfig        k8sauth.Config
	CollaboratorCIAlerts []CollaboratorCIAlertRule
	ChannelModes         map[string]string
}

// CollaboratorCIAlertRule defines a notification rule for unregistered collaborator pull requests.
type CollaboratorCIAlertRule struct {
	Repo      string            `yaml:"repo"`
	ChannelID string            `yaml:"channel_id"`
	Authors   map[string]string `yaml:"authors"`
}

// RouterYAMLConfig defines the declarative file schema for services/synapse/synapse.yaml.
type RouterYAMLConfig struct {
	Port    string `yaml:"port"`
	EriURL  string `yaml:"eri_url"`
	NATSURL string `yaml:"nats_url"`
	// RestateURL is the Restate ingress synapse sends every PR lifecycle
	// event to. Required: a config without it fails validation, and a hot
	// reload without it keeps the last known good config.
	RestateURL           string                    `yaml:"restate_url"`
	RestatePRService     string                    `yaml:"restate_pr_service"`
	RestateRepoService   string                    `yaml:"restate_repo_service"`
	SystemChannelID      string                    `yaml:"system_channel_id"`
	AutoUpdatePRAuthors  []string                  `yaml:"auto_update_pr_authors"`
	Bots                 map[string]BotConfig      `yaml:"bots"`
	K8sAuthEnabled       bool                      `yaml:"k8s_auth_enabled"`
	K8sAuthConfig        k8sauth.Config            `yaml:"k8s_auth"`
	CollaboratorCIAlerts []CollaboratorCIAlertRule `yaml:"collaborator_ci_alerts"`
	// GitHubCredential picks the credential synapse attaches to GitHub REST
	// calls: "app" (GitHub App installation token, the default when unset)
	// or "pat" (GITHUB_PAT). It is read per request, so an aerial-config PR
	// moves traffic without a restart. With the GITHUB_APP_* env unset,
	// "app" also stays on the PAT. A hot reload carrying any other value is
	// rejected and the last good config stays live.
	GitHubCredential string `yaml:"github_credential"`
	// GitHubOwner is the GitHub account that owns bare repo names. No code
	// default: with it unset, bare repos are rejected before any Restate
	// request. Changing it requires a restart.
	GitHubOwner string `yaml:"github_owner"`
	// GitHubAppID and GitHubAppInstallationID are the GitHub App's numeric
	// IDs (not secrets; the private key stays env). Empty means PAT auth.
	GitHubAppID             string `yaml:"github_app_id"`
	GitHubAppInstallationID string `yaml:"github_app_installation_id"`
	ChannelsConfigPath      string `yaml:"channels_config_path"`
}

// GitHub credential choices for github_credential.
const (
	GitHubCredentialApp = "app"
	GitHubCredentialPAT = "pat"
)

// NormalizeGitHubCredential lowercases and trims a github_credential value;
// unset selects app. ok is false for anything other than app or pat.
func NormalizeGitHubCredential(raw string) (string, bool) {
	switch v := strings.ToLower(strings.TrimSpace(raw)); v {
	case "", GitHubCredentialApp:
		return GitHubCredentialApp, true
	case GitHubCredentialPAT:
		return v, true
	default:
		return v, false
	}
}

// ConfigSource yields the live synapse configuration snapshot. Callers read
// Current() once per request, call, or worker tick and never mutate it.
type ConfigSource interface {
	Current() *Config
}

// LoadConfig loads configuration from an optional YAML file (CONFIG_PATH) with environment variable overrides.
// A YAML file that fails to parse is logged and ignored here; RunServer then
// rejects the resulting config through ValidateRequired (no bots, no restate_url).
func LoadConfig(configPath string) Config {
	fileCfg, err := readRouterYAML(configPath)
	if err != nil {
		log.Printf("[Synapse] Warning: %v", err)
	}
	channelModes, err := loadChannelModes(configPath, fileCfg.ChannelsConfigPath)
	if err != nil {
		log.Printf("[Synapse] Warning: %v", err)
	}
	repo, err := resolveConfigRepo(configPath, fileCfg)
	if err != nil {
		log.Printf("[Synapse] Warning: %v", err)
	}
	cfg := buildConfig(fileCfg, repo)
	cfg.ChannelModes = channelModes
	return cfg
}

// LoadConfigStrict resolves configuration exactly like LoadConfig but returns
// an error when the resolved YAML file exists and cannot be read or parsed.
// Hot reloads use it so a bad commit never replaces the last known good config.
func LoadConfigStrict(configPath string) (Config, error) {
	fileCfg, err := readRouterYAML(configPath)
	if err != nil {
		return Config{}, err
	}
	if v, ok := NormalizeGitHubCredential(fileCfg.GitHubCredential); !ok {
		return Config{}, oops.In(errDomain).Errorf("github_credential %q is not app or pat", v)
	}
	channelModes, err := loadChannelModes(configPath, fileCfg.ChannelsConfigPath)
	if err != nil {
		return Config{}, err
	}
	repo, err := resolveConfigRepo(configPath, fileCfg)
	if err != nil {
		return Config{}, err
	}
	cfg := buildConfig(fileCfg, repo)
	cfg.ChannelModes = channelModes
	if err := ValidateRequired(&cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

// ErrRestateURLRequired rejects a config without restate_url: synapse sends
// every PR lifecycle event to Restate and has no other path.
var ErrRestateURLRequired = errors.New("restate_url is required")

// ErrBotsRequired rejects a config without a bots: block: every install,
// single-bot included, declares its Discord bots there.
var ErrBotsRequired = errors.New("synapse.yaml must define at least one bot under bots:")

// ValidateRequired reports the first required setting cfg is missing.
func ValidateRequired(cfg *Config) error {
	if cfg == nil || strings.TrimSpace(cfg.RestateURL) == "" {
		return ErrRestateURLRequired
	}
	if len(cfg.Bots) == 0 {
		return ErrBotsRequired
	}
	return nil
}

// LoadConfigFromEnv initializes configuration from environment variables with optional CONFIG_PATH fallback.
func LoadConfigFromEnv() Config {
	return LoadConfig(os.Getenv("CONFIG_PATH"))
}

// LoadConfigFromEnvStrict is the hot-reload loader: it re-reads CONFIG_PATH
// through LoadConfigStrict so a malformed file keeps the last known good config.
func LoadConfigFromEnvStrict() (*Config, error) {
	cfg, err := LoadConfigStrict(os.Getenv("CONFIG_PATH"))
	if err != nil {
		return nil, err
	}
	return &cfg, nil
}

const defaultAgentName = "aerial"

// OwnsDefault reports whether one of this instance's bots is marked
// default_owner, so it handles default-owned work (dependabot PRs, deploy
// alerts, approval status, unowned chunk PRs). parseBotsConfig marks a lone
// bot, so single-bot installs own default work too.
func (c *Config) OwnsDefault() bool {
	if c == nil {
		return false
	}
	for _, bot := range c.Bots {
		if bot.DefaultOwner {
			return true
		}
	}
	return false
}

// DefaultOwnerAgent returns the agent with DefaultOwner == true. With none
// marked it prefers "aerial", then the first agent by name, then "aerial".
func (c *Config) DefaultOwnerAgent() string {
	if c == nil || len(c.Bots) == 0 {
		return defaultAgentName
	}
	for agent, bot := range c.Bots {
		if bot.DefaultOwner {
			return agent
		}
	}
	if _, ok := c.Bots[defaultAgentName]; ok {
		return defaultAgentName
	}
	var keys []string
	for k := range c.Bots {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	if len(keys) > 0 {
		return keys[0]
	}
	return defaultAgentName
}

func botsEqual(a, b map[string]BotConfig) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok || va != vb {
			return false
		}
	}
	return true
}

// RestartRequired reports whether moving from old to next changes a
// field that is bound once at startup (listener, Discord gateway session,
// outbound dispatcher and Restate ingress) and therefore can only take
// effect through a graceful process restart.
func RestartRequired(old, next *Config) bool {
	if old == nil || next == nil {
		return true
	}
	return old.Port != next.Port ||
		old.BrainURL != next.BrainURL ||
		old.NATSURL != next.NATSURL ||
		old.RestateURL != next.RestateURL ||
		old.RestatePRService != next.RestatePRService ||
		old.RestateRepoService != next.RestateRepoService ||
		old.GitHubOwner != next.GitHubOwner ||
		old.GitHubAppID != next.GitHubAppID ||
		old.GitHubAppInstallationID != next.GitHubAppInstallationID ||
		old.K8sAuthEnabled != next.K8sAuthEnabled ||
		!botsEqual(old.Bots, next.Bots)
}

// HasCollaboratorCIAlertsForRepo reports whether any collaborator alert rules are configured for repo.
func HasCollaboratorCIAlertsForRepo(cfg *Config, repo string) bool {
	if cfg == nil || len(cfg.CollaboratorCIAlerts) == 0 {
		return false
	}
	targetRepo := githubapi.QualifyRepo(cfg.GitHubOwner, repo)
	if targetRepo == "" {
		return false
	}
	for _, rule := range cfg.CollaboratorCIAlerts {
		if strings.EqualFold(rule.Repo, targetRepo) {
			return true
		}
	}
	return false
}

// LookupCollaboratorCIAlert finds the matching channel ID and user mention for an author in repo.
func LookupCollaboratorCIAlert(cfg *Config, repo, author string) (channelID, mention string, ok bool) {
	if cfg == nil || len(cfg.CollaboratorCIAlerts) == 0 {
		return "", "", false
	}
	targetRepo := githubapi.QualifyRepo(cfg.GitHubOwner, repo)
	cleanAuthor := strings.ToLower(strings.TrimSpace(author))
	if targetRepo == "" || cleanAuthor == "" {
		return "", "", false
	}
	for _, rule := range cfg.CollaboratorCIAlerts {
		if strings.EqualFold(rule.Repo, targetRepo) {
			if m, found := rule.Authors[cleanAuthor]; found && strings.TrimSpace(m) != "" {
				return rule.ChannelID, strings.TrimSpace(m), true
			}
		}
	}
	return "", "", false
}

// NormalizeCollaboratorCIAlerts drops incomplete rules and qualifies each
// rule repo with owner, so rule matching compares owner-qualified names.
func NormalizeCollaboratorCIAlerts(owner string, rules []CollaboratorCIAlertRule) []CollaboratorCIAlertRule {
	if len(rules) == 0 {
		return nil
	}
	var out []CollaboratorCIAlertRule
	for _, rule := range rules {
		repo := githubapi.QualifyRepo(owner, rule.Repo)
		chanID := model.NormalizeDiscordTargetID(rule.ChannelID)
		if repo == "" || !model.IsValidDiscordSnowflake(chanID) {
			continue
		}
		cleanedAuthors := make(map[string]string)
		for k, v := range rule.Authors {
			author := strings.ToLower(strings.TrimSpace(k))
			mention := strings.TrimSpace(v)
			if author != "" && mention != "" {
				cleanedAuthors[author] = mention
			}
		}
		if len(cleanedAuthors) == 0 {
			continue
		}
		out = append(out, CollaboratorCIAlertRule{
			Repo:      repo,
			ChannelID: chanID,
			Authors:   cleanedAuthors,
		})
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func resolveRouterYAMLPath(configPath string) string {
	if targetPath := strings.TrimSpace(configPath); targetPath != "" {
		if fi, err := os.Stat(targetPath); err == nil && fi.Size() > 0 {
			return targetPath
		}
	}
	return ""
}

func readRouterYAML(configPath string) (RouterYAMLConfig, error) {
	var fileCfg RouterYAMLConfig
	targetPath := resolveRouterYAMLPath(configPath)
	if targetPath == "" {
		return fileCfg, nil
	}
	data, err := os.ReadFile(targetPath)
	if err != nil {
		return fileCfg, oops.In(errDomain).Wrapf(err, "failed to read yaml config at %s", targetPath)
	}
	if err := yaml.Unmarshal(data, &fileCfg); err != nil {
		return fileCfg, oops.In(errDomain).Wrapf(err, "failed to parse yaml config at %s", targetPath)
	}
	return fileCfg, nil
}

func normalizeChannelKey(raw string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "#"))
}

func loadChannelModes(configPath, explicitPath string) (modes map[string]string, err error) {
	targetPath := strings.TrimSpace(explicitPath)
	isExplicit := targetPath != ""
	if !isExplicit {
		cleanConfigPath := strings.TrimSpace(configPath)
		if cleanConfigPath == "" {
			return modes, nil
		}
		targetPath = filepath.Join(filepath.Dir(filepath.Dir(filepath.Dir(cleanConfigPath))), "config.yaml")
	}

	data, readErr := os.ReadFile(targetPath)
	if readErr != nil {
		if errors.Is(readErr, os.ErrNotExist) && !isExplicit {
			return modes, nil
		}
		return nil, oops.In(errDomain).Wrapf(readErr, "failed to read channels config at %s", targetPath)
	}

	var doc struct {
		Channels map[string]struct {
			Mode string `yaml:"mode"`
		} `yaml:"channels"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to parse channels config at %s", targetPath)
	}
	if len(doc.Channels) == 0 {
		return modes, nil
	}

	parsed := make(map[string]string, len(doc.Channels))
	for k, v := range doc.Channels {
		key := normalizeChannelKey(k)
		mode := strings.ToLower(strings.TrimSpace(v.Mode))
		if key != "" && mode != "" {
			parsed[key] = mode
		}
	}
	if len(parsed) == 0 {
		return modes, nil
	}
	return parsed, nil
}

// IsChannelAllowed reports whether a Discord channel is permitted by channelModes.
// systemChannelID is always allowed, an empty channelModes map fails open, and
// lookup checks channelID, channelName, then "default".
func IsChannelAllowed(channelModes map[string]string, systemChannelID, channelID, channelName string) bool {
	cleanSys := strings.TrimSpace(systemChannelID)
	cleanID := strings.TrimSpace(channelID)
	if cleanSys != "" && cleanID == cleanSys {
		return true
	}
	if len(channelModes) == 0 {
		return true
	}

	mode := ""
	if key := normalizeChannelKey(cleanID); key != "" {
		if m, ok := channelModes[key]; ok {
			mode = m
		}
	}
	if mode == "" {
		if key := normalizeChannelKey(channelName); key != "" {
			if m, ok := channelModes[key]; ok {
				mode = m
			}
		}
	}
	if mode == "" {
		mode = channelModes["default"]
	}

	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "ignore", "disabled":
		return false
	default:
		return true
	}
}

// Single Restate PR lifecycle Virtual Objects. Every bot's events address
// these one services; restate_pr_service/restate_repo_service override them
// explicitly and are never derived from the bot ID.
const (
	defaultRestatePRService   = "PRObject"
	defaultRestateRepoService = "RepoObject"
)

const defaultGitHubAPIURL = "https://api.github.com"

// parseBotsConfig resolves each bot's token env (token_env, else
// DISCORD_TOKEN_<AGENT>; agent "aerial" falls back to DISCORD_TOKEN) and eri
// URL. With no bot marked default_owner, a lone bot is marked.
func parseBotsConfig(fileCfg RouterYAMLConfig, eriURL string) map[string]BotConfig {
	bots := make(map[string]BotConfig, len(fileCfg.Bots))
	hasExplicitDefault := false
	for k, bot := range fileCfg.Bots {
		agent := strings.ToLower(strings.TrimSpace(k))
		if agent == "" {
			continue
		}
		tokenEnv := strings.TrimSpace(bot.TokenEnv)
		if tokenEnv == "" {
			tokenEnv = discordutil.TokenEnvKey(agent)
		}
		bot.TokenEnv = tokenEnv
		bot.DiscordToken = strings.TrimSpace(os.Getenv(tokenEnv))
		if agent == defaultAgentName && bot.DiscordToken == "" {
			bot.DiscordToken = strings.TrimSpace(os.Getenv("DISCORD_TOKEN"))
		}
		if bot.EriURL == "" {
			bot.EriURL = eriURL
		} else {
			bot.EriURL = strings.TrimRight(bot.EriURL, "/")
		}
		if bot.DefaultOwner {
			hasExplicitDefault = true
		}
		bots[agent] = bot
	}
	if !hasExplicitDefault && len(bots) == 1 {
		for agent, bot := range bots {
			bot.DefaultOwner = true
			bots[agent] = bot
		}
	}
	return bots
}

// resolveK8sAuthConfig merges the YAML k8s auth block with the
// K8S_AUTH_ENABLED override; an unparsable override keeps the YAML value and
// logs the error.
func resolveK8sAuthConfig(fileCfg RouterYAMLConfig, kubeServer string) (bool, k8sauth.Config) {
	k8sCfg := fileCfg.K8sAuthConfig
	k8sCfg.Enabled = fileCfg.K8sAuthEnabled
	if err := k8sauth.ApplyEnvOverride(&k8sCfg, os.Getenv); err != nil {
		log.Printf("[Synapse] config error: %v; keeping k8s_auth_enabled=%v", err, k8sCfg.Enabled)
	}
	if k8sCfg.APIServerURL == "" && kubeServer != "" {
		k8sCfg.APIServerURL = strings.TrimRight(kubeServer, "/")
	}
	return k8sCfg.Enabled, k8sCfg
}

// resolveConfigRepo resolves the GitHub owner and App IDs through
// pkg/configrepo: config.yaml's config_repo block, then legacy service YAML
// values, then env. On error it still returns the legacy-only resolution.
func resolveConfigRepo(configPath string, fileCfg RouterYAMLConfig) (configrepo.ConfigRepo, error) {
	rootPath := strings.TrimSpace(fileCfg.ChannelsConfigPath)
	if rootPath == "" {
		rootPath = configrepo.RootConfigPathFromServicePath(strings.TrimSpace(configPath))
	}
	legacy := configrepo.LegacyValues{
		Owner:                   fileCfg.GitHubOwner,
		GitHubAppID:             fileCfg.GitHubAppID,
		GitHubAppInstallationID: fileCfg.GitHubAppInstallationID,
	}
	repo, err := configrepo.Load(rootPath, os.ReadFile, legacy, os.Getenv)
	if err != nil {
		// Resolve cannot fail on empty YAML; the error is intentionally dropped.
		fallback, resolveErr := configrepo.Resolve(nil, legacy, os.Getenv)
		_ = resolveErr
		return fallback, oops.In(errDomain).Wrapf(err, "resolve config_repo")
	}
	return repo, nil
}

func buildConfig(fileCfg RouterYAMLConfig, repo configrepo.ConfigRepo) Config {
	autoUpdateAuthors := model.DedupeTrimmedStrings(fileCfg.AutoUpdatePRAuthors)
	owner := repo.Owner
	collaboratorAlerts := NormalizeCollaboratorCIAlerts(owner, fileCfg.CollaboratorCIAlerts)

	var kubeServer string
	if host, port := os.Getenv("KUBERNETES_SERVICE_HOST"), os.Getenv("KUBERNETES_SERVICE_PORT"); host != "" && port != "" {
		kubeServer = "https://" + net.JoinHostPort(host, port)
	}
	eriURL := strings.TrimRight(strutil.FirstNonEmpty(os.Getenv("ERI_URL"), fileCfg.EriURL, "http://127.0.0.1:8088"), "/")

	bots := parseBotsConfig(fileCfg, eriURL)

	k8sAuthEnabled, k8sCfg := resolveK8sAuthConfig(fileCfg, kubeServer)

	ghCredential, ok := NormalizeGitHubCredential(fileCfg.GitHubCredential)
	if !ok {
		log.Printf("[Synapse] config error: github_credential %q is not app or pat; using app", ghCredential)
		ghCredential = GitHubCredentialApp
	}

	return Config{
		Port:                    strutil.FirstNonEmpty(os.Getenv("PORT"), fileCfg.Port, "4020"),
		GitHubToken:             os.Getenv("GITHUB_PAT"),
		GitHubAPIURL:            defaultGitHubAPIURL,
		GitHubCredential:        ghCredential,
		GitHubWebhookSecret:     strings.TrimSpace(os.Getenv("GITHUB_WEBHOOK_SECRET")),
		GitHubOwner:             owner,
		GitHubAppID:             repo.GitHubAppID,
		GitHubAppInstallationID: repo.GitHubAppInstallationID,
		BrainURL:                eriURL,
		EriURL:                  eriURL,
		NATSURL:                 strutil.FirstNonEmpty(os.Getenv("NATS_URL"), fileCfg.NATSURL, "nats://nats.aerial:4222"),
		RestateURL:              strings.TrimRight(strings.TrimSpace(fileCfg.RestateURL), "/"),
		RestatePRService:        strutil.FirstNonEmpty(strings.TrimSpace(fileCfg.RestatePRService), defaultRestatePRService),
		RestateRepoService:      strutil.FirstNonEmpty(strings.TrimSpace(fileCfg.RestateRepoService), defaultRestateRepoService),
		SystemChannelID:         strings.TrimSpace(fileCfg.SystemChannelID),
		AutoUpdatePRAuthors:     autoUpdateAuthors,
		Bots:                    bots,
		K8sAuthEnabled:          k8sAuthEnabled,
		K8sAuthConfig:           k8sCfg,
		CollaboratorCIAlerts:    collaboratorAlerts,
	}
}
