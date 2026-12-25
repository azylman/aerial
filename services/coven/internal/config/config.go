package config

import (
	"math"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/samber/oops"
	"gopkg.in/yaml.v3"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/k8sauth"
	"github.com/azylman/aerial/pkg/ollama"
	"github.com/azylman/aerial/pkg/pgutil"
	"github.com/azylman/aerial/pkg/strutil"
)

const errDomain = "coven.config"

// DefaultConfigPath is the canonical in-container configuration path.
const DefaultConfigPath = "/config/coven.yaml"

// DefaultPort is the fallback port when unspecified.
const DefaultPort = "4008"

// DefaultRestatePort is the fallback port for Restate HTTP/2 service.
const DefaultRestatePort = "9080"

// DefaultRestateIngressURL is the default ingress URL for Restate cluster.
const DefaultRestateIngressURL = "http://restate.aerial:8080"

// DefaultRestateAdminURL is the default admin URL for Restate cluster.
const DefaultRestateAdminURL = "http://restate.aerial:9070"

// DefaultRestateAdvertiseURL is the default advertisement URL for Coven to Restate.
const DefaultRestateAdvertiseURL = "http://coven.default.svc.cluster.local:9080"

// DefaultOllamaModel is the default embedding model.
const DefaultOllamaModel = "bge-small-en-v1.5"

// DefaultOllamaNumCtx is the default context length for embedding generation.
const DefaultOllamaNumCtx = 512

// DefaultCustomSkillsDir is the default path to scanned custom skills.
const DefaultCustomSkillsDir = "/config/custom-skills"

// DefaultConfigRepoOwner is the default owner of the configuration repository.
const DefaultConfigRepoOwner = "azylman"

// DefaultConfigRepoName is the default repository name of the configuration repository.
const DefaultConfigRepoName = "aerial-config"

// DefaultHaroURL is the default base URL for the Haro scheduler service.
const DefaultHaroURL = "http://haro.aerial"

var systemChannelIDRegex = regexp.MustCompile(`^\d{17,20}$`)

var localConfigPath = "/local/config.yaml"

// ResolveConfigPath returns the config file path, checking CONFIG_PATH env,
// then /local/config.yaml (if size > 0), falling back to fallbackPath.
func ResolveConfigPath(fallbackPath string) string {
	if fallbackPath != "" {
		return httpkit.ResolveConfigPathWithLocal("CONFIG_PATH", localConfigPath, fallbackPath)
	}
	return httpkit.ResolveConfigPathWithLocal("CONFIG_PATH", localConfigPath, DefaultConfigPath, "config.yaml")
}

// OllamaConfig defines Ollama embedding client settings.
type OllamaConfig = ollama.Config

// DefaultStack is the stack every coven serves when no stack is configured (K8s N2).
const DefaultStack = "aerial"

// DefaultExtractTimeout is the fallback per-thread extraction deadline.
const DefaultExtractTimeout = 120 * time.Second

// DefaultExtractMaxSteps caps one extraction batch before timeout-driven halving.
const DefaultExtractMaxSteps = 50

// DefaultRelationshipIntervalMinutes is the default interval between hourly relationship extraction runs.
const DefaultRelationshipIntervalMinutes = 60

// DefaultRelationshipMaxMessagesPerRun caps fetched messages per relationship extraction run.
const DefaultRelationshipMaxMessagesPerRun = 150

// DefaultRelationshipMaxThreadsPerRun caps distinct threads processed per relationship extraction run.
const DefaultRelationshipMaxThreadsPerRun = 15

// DefaultRelationshipInitialLookbackHours bounds the cold-start lookback window for relationship extraction.
const DefaultRelationshipInitialLookbackHours = 24

// DefaultHindsightIntervalMinutes is the default interval between Hindsight Gmail/Calendar ingest runs.
const DefaultHindsightIntervalMinutes = 60

// DefaultHindsightTimeoutSeconds is the default HTTP timeout for Hindsight retain calls.
const DefaultHindsightTimeoutSeconds = 300

// DefaultHindsightMaxConcurrency is the default maximum number of concurrent local Hindsight retain calls.
const DefaultHindsightMaxConcurrency = 8

// HindsightConfig defines parallel shadow memory ingestion settings for Hindsight.
type HindsightConfig struct {
	Enabled               bool              `yaml:"enabled"`
	URL                   string            `yaml:"url"`
	BankID                string            `yaml:"bank_id"`
	EngineeringBankID     string            `yaml:"engineering_bank_id"`
	EngineeringChannelIDs []string          `yaml:"engineering_channel_ids"`
	DefaultUserName       string            `yaml:"default_user_name"`
	AssistantName         string            `yaml:"assistant_name"`
	SpeakerAliases        map[string]string `yaml:"speaker_aliases"`
	EmailEnabled          bool              `yaml:"email_enabled"`
	CalendarEnabled       bool              `yaml:"calendar_enabled"`
	IntervalMinutes       int               `yaml:"interval_minutes"`
	TimeoutSeconds        int               `yaml:"timeout_seconds"`
	MaxConcurrency        int               `yaml:"max_concurrency"`
	MinScore              float64           `yaml:"min_score"`
}

// Interval returns the configured ingest interval, defaulting to DefaultHindsightIntervalMinutes.
func (c HindsightConfig) Interval() time.Duration {
	if c.IntervalMinutes <= 0 {
		return DefaultHindsightIntervalMinutes * time.Minute
	}
	return time.Duration(c.IntervalMinutes) * time.Minute
}

// Timeout returns the configured HTTP retain timeout, defaulting to DefaultHindsightTimeoutSeconds.
func (c HindsightConfig) Timeout() time.Duration {
	if c.TimeoutSeconds <= 0 {
		return DefaultHindsightTimeoutSeconds * time.Second
	}
	return time.Duration(c.TimeoutSeconds) * time.Second
}

// MaxConcurrent returns the configured max concurrent retain calls, defaulting to DefaultHindsightMaxConcurrency.
func (c HindsightConfig) MaxConcurrent() int {
	if c.MaxConcurrency <= 0 {
		return DefaultHindsightMaxConcurrency
	}
	return c.MaxConcurrency
}

// RelationshipExtractionConfig defines channel-agnostic hourly relationship extraction settings for CovenRelationships.
type RelationshipExtractionConfig struct {
	Enabled              bool     `yaml:"enabled"`
	IntervalMinutes      int      `yaml:"interval_minutes"`
	MaxMessagesPerRun    int      `yaml:"max_messages_per_run"`
	MaxThreadsPerRun     int      `yaml:"max_threads_per_run"`
	InitialLookbackHours int      `yaml:"initial_lookback_hours"`
	IncludeBotMessages   bool     `yaml:"include_bot_messages"`
	ExcludedChannelIDs   []string `yaml:"excluded_channel_ids"`
	ExcludedAuthorIDs    []string `yaml:"excluded_author_ids"`
}

// UnmarshalYAML defaults include_bot_messages to true when omitted from YAML.
func (c *RelationshipExtractionConfig) UnmarshalYAML(value *yaml.Node) error {
	var raw struct {
		Enabled              bool     `yaml:"enabled"`
		IntervalMinutes      int      `yaml:"interval_minutes"`
		MaxMessagesPerRun    int      `yaml:"max_messages_per_run"`
		MaxThreadsPerRun     int      `yaml:"max_threads_per_run"`
		InitialLookbackHours int      `yaml:"initial_lookback_hours"`
		IncludeBotMessages   *bool    `yaml:"include_bot_messages"`
		ExcludedChannelIDs   []string `yaml:"excluded_channel_ids"`
		ExcludedAuthorIDs    []string `yaml:"excluded_author_ids"`
	}
	if err := value.Decode(&raw); err != nil {
		return err
	}
	includeBots := true
	if raw.IncludeBotMessages != nil {
		includeBots = *raw.IncludeBotMessages
	}
	*c = RelationshipExtractionConfig{
		Enabled:              raw.Enabled,
		IntervalMinutes:      raw.IntervalMinutes,
		MaxMessagesPerRun:    raw.MaxMessagesPerRun,
		MaxThreadsPerRun:     raw.MaxThreadsPerRun,
		InitialLookbackHours: raw.InitialLookbackHours,
		IncludeBotMessages:   includeBots,
		ExcludedChannelIDs:   raw.ExcludedChannelIDs,
		ExcludedAuthorIDs:    raw.ExcludedAuthorIDs,
	}
	return nil
}

// EmailIngestionConfig defines opt-in Gmail thread ingestion settings for CovenDreamer.
type EmailIngestionConfig struct {
	Enabled                        bool     `yaml:"enabled"`
	MCPURL                         string   `yaml:"mcp_url"`
	UserEmail                      string   `yaml:"user_email"`
	LookbackDays                   int      `yaml:"lookback_days"`
	MaxThreadsPerRun               int      `yaml:"max_threads_per_run"`
	MaxRecipientsForEntityCreation int      `yaml:"max_recipients_for_entity_creation"`
	BlockedSenderPrefixes          []string `yaml:"blocked_sender_prefixes"`
	BlockedDomains                 []string `yaml:"blocked_domains"`
	ExcludedSentDomains            []string `yaml:"excluded_sent_domains"`
}

// CalendarIngestionConfig defines opt-in Google Calendar ingestion settings for CovenDreamer.
type CalendarIngestionConfig struct {
	Enabled         bool     `yaml:"enabled"`
	MCPURL          string   `yaml:"mcp_url"`
	UserEmail       string   `yaml:"user_email"`
	CalendarIDs     []string `yaml:"calendar_ids"`
	LookbackDays    int      `yaml:"lookback_days"`
	LookaheadDays   int      `yaml:"lookahead_days"`
	MaxAttendees    int      `yaml:"max_attendees"`
	MaxEventsPerRun int      `yaml:"max_events_per_run"`
}

// Config represents runtime configuration for the memory MCP server.
type Config struct {
	Port                    string                       `yaml:"port"`
	RestatePort             string                       `yaml:"restate_port"`
	RestateIngressURL       string                       `yaml:"restate_ingress_url"`
	RestateAdminURL         string                       `yaml:"restate_admin_url"`
	RestateAdvertiseURL     string                       `yaml:"restate_advertise_url"`
	DatabaseURL             string                       `yaml:"database_url"`
	EriURL                  string                       `yaml:"eri_url"`
	EriLLMURL               string                       `yaml:"eri_llm_url"`
	HaroURL                 string                       `yaml:"haro_url"`
	Ollama                  OllamaConfig                 `yaml:"ollama"`
	CustomSkillsDir         string                       `yaml:"custom_skills_dir"`
	ConfigPath              string                       `yaml:"-"`
	GitHubPAT               string                       `yaml:"github_pat"`
	GitHubAppID             string                       `yaml:"github_app_id"`
	GitHubAppInstallationID string                       `yaml:"github_app_installation_id"`
	GitHubAppPrivateKey     string                       `yaml:"-"`
	GitHubCredential        string                       `yaml:"github_credential"`
	ConfigRepoOwner         string                       `yaml:"config_repo_owner"`
	ConfigRepoName          string                       `yaml:"config_repo_name"`
	PRRegisterURL           string                       `yaml:"pr_register_url"`
	SystemChannelID         string                       `yaml:"system_channel_id"`
	NATSURL                 string                       `yaml:"nats_url"`
	Stack                   string                       `yaml:"stack"`
	Role                    string                       `yaml:"role"`
	TranscriptsURL          string                       `yaml:"transcripts_url"`
	ExtractTimeoutSeconds   int                          `yaml:"extract_timeout_seconds"`
	ExtractMaxSteps         int                          `yaml:"extract_max_steps"`
	Auth                    k8sauth.Config               `yaml:"auth"`
	EmailIngestion          EmailIngestionConfig         `yaml:"email_ingestion"`
	CalendarIngestion       CalendarIngestionConfig      `yaml:"calendar_ingestion"`
	RelationshipExtraction  RelationshipExtractionConfig `yaml:"relationship_extraction"`
	Hindsight               HindsightConfig              `yaml:"hindsight"`
}

// NormalizeStack trims s and defaults empty stacks to DefaultStack.
func NormalizeStack(s string) string {
	if trimmed := strings.TrimSpace(s); trimmed != "" {
		return trimmed
	}
	return DefaultStack
}

// ScopedThreadKey namespaces a thread under its stack for watermark reads.
func ScopedThreadKey(stack, threadID string) string {
	return NormalizeStack(stack) + "/" + strings.TrimSpace(threadID)
}

// ParseScopedThreadKey splits a scoped thread key into (stack, threadID).
func ParseScopedThreadKey(key string) (string, string) {
	key = strings.TrimSpace(key)
	parts := strings.SplitN(key, "/", 2)
	if len(parts) == 2 {
		return NormalizeStack(parts[0]), strings.TrimSpace(parts[1])
	}
	return DefaultStack, key
}

// EffectiveStack returns the configured stack, defaulting to DefaultStack.
func (c *Config) EffectiveStack() string {
	if c == nil {
		return DefaultStack
	}
	return NormalizeStack(c.Stack)
}

// ExtractTimeout returns the configured per-thread extraction deadline.
func (c *Config) ExtractTimeout() time.Duration {
	if c == nil || c.ExtractTimeoutSeconds <= 0 {
		return DefaultExtractTimeout
	}
	return time.Duration(c.ExtractTimeoutSeconds) * time.Second
}

// ExtractBatchLimit returns the configured max steps per extraction batch.
func (c *Config) ExtractBatchLimit() int {
	if c == nil || c.ExtractMaxSteps <= 0 {
		return DefaultExtractMaxSteps
	}
	return c.ExtractMaxSteps
}

// LoadConfig loads configuration from path using the database DSN built from getenv.
func LoadConfig(path string, getenv func(string) string) (*Config, error) {
	dbURL, err := pgutil.BuildPostgresDSN(getenv, "aerial")
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "config")
	}
	return LoadConfigFile(path, dbURL, getenv)
}

// LoadConfigFile loads and strictly validates configuration from a YAML file and secrets.
// Fails fast if the file is missing, malformed, or required fields are absent.
func LoadConfigFile(path string, dbURL string, getenv func(string) string) (*Config, error) {
	cleanPath := strings.TrimSpace(path)
	if cleanPath == "" {
		return nil, oops.In(errDomain).Errorf("config: path cannot be empty")
	}

	data, err := os.ReadFile(cleanPath)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "config: failed to read %s", cleanPath)
	}

	var ycfg Config
	if err = yaml.Unmarshal(data, &ycfg); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "config: failed to parse YAML from %s", cleanPath)
	}

	port := strings.TrimSpace(ycfg.Port)
	if port == "" {
		return nil, oops.In(errDomain).Errorf("config: port is required in %s", cleanPath)
	}
	eriURL := strings.TrimSpace(ycfg.EriURL)
	if eriURL == "" {
		return nil, oops.In(errDomain).Errorf("config: eri_url is required in %s", cleanPath)
	}
	eriLLMURL := strings.TrimSpace(ycfg.EriLLMURL)
	if eriLLMURL == "" {
		return nil, oops.In(errDomain).Errorf("config: eri_llm_url is required in %s", cleanPath)
	}
	role := strings.TrimSpace(ycfg.Role)
	stack := strings.TrimSpace(ycfg.Stack)

	prRegisterURL := strings.TrimSpace(ycfg.PRRegisterURL)
	customSkillsDir := strings.TrimSpace(ycfg.CustomSkillsDir)
	configRepoOwner := strings.TrimSpace(ycfg.ConfigRepoOwner)
	configRepoName := strings.TrimSpace(ycfg.ConfigRepoName)

	if err = validateSkillSynthesisConfig(role, prRegisterURL, customSkillsDir, configRepoOwner, configRepoName, cleanPath); err != nil {
		return nil, err
	}
	ollamaCfg, err := validateOllamaConfig(ycfg.Ollama, cleanPath)
	if err != nil {
		return nil, err
	}
	emailIngestionCfg, err := validateEmailIngestionConfig(ycfg.EmailIngestion, cleanPath)
	if err != nil {
		return nil, err
	}
	calendarIngestionCfg, err := validateCalendarIngestionConfig(ycfg.CalendarIngestion, cleanPath)
	if err != nil {
		return nil, err
	}
	relationshipExtractionCfg := validateRelationshipExtractionConfig(ycfg.RelationshipExtraction)
	hindsightCfg, err := validateHindsightConfig(ycfg.Hindsight, cleanPath)
	if err != nil {
		return nil, err
	}

	envDB, err := pgutil.BuildPostgresDSN(getenv, "aerial")
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "config")
	}
	databaseURL := strutil.FirstNonEmpty(dbURL, envDB, ycfg.DatabaseURL)
	if databaseURL == "" {
		return nil, oops.In(errDomain).Errorf("config: database connection string is required")
	}

	gitHubPAT := strutil.FirstNonEmpty(getenv("GITHUB_PAT"), ycfg.GitHubPAT)
	gitHubAppID := strutil.FirstNonEmpty(ycfg.GitHubAppID, getenv("GITHUB_APP_ID"))
	gitHubAppInstallationID := strutil.FirstNonEmpty(ycfg.GitHubAppInstallationID, getenv("GITHUB_APP_INSTALLATION_ID"))
	gitHubAppPrivateKey := strings.TrimSpace(getenv("GITHUB_APP_PRIVATE_KEY"))
	gitHubCredential := strings.ToLower(strings.TrimSpace(ycfg.GitHubCredential))
	if gitHubCredential == "" {
		gitHubCredential = "app"
	}
	systemChannelID := strings.TrimSpace(ycfg.SystemChannelID)
	if !systemChannelIDRegex.MatchString(systemChannelID) {
		systemChannelID = ""
	}
	natsURL := strutil.FirstNonEmpty(getenv("NATS_URL"), ycfg.NATSURL)
	transcriptsURL := strings.TrimSpace(ycfg.TranscriptsURL)
	if transcriptsURL == "" && NormalizeStack(stack) == DefaultStack {
		transcriptsURL = "http://transcripts.aerial"
	}

	authCfg := ycfg.Auth
	if err := k8sauth.ApplyEnvOverride(&authCfg, getenv); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "config")
	}

	restatePort := strutil.FirstNonEmpty(getenv("RESTATE_PORT"), ycfg.RestatePort, DefaultRestatePort)
	restateIngressURL := strutil.FirstNonEmpty(getenv("RESTATE_INGRESS_URL"), ycfg.RestateIngressURL, DefaultRestateIngressURL)
	restateAdminURL := strutil.FirstNonEmpty(getenv("RESTATE_ADMIN_URL"), ycfg.RestateAdminURL, DefaultRestateAdminURL)
	restateAdvertiseURL := strutil.FirstNonEmpty(ycfg.RestateAdvertiseURL, DefaultRestateAdvertiseURL)
	haroURL := strutil.FirstNonEmpty(ycfg.HaroURL, DefaultHaroURL)

	return &Config{
		Port:                    port,
		RestatePort:             strings.TrimSpace(restatePort),
		RestateIngressURL:       strings.TrimSpace(restateIngressURL),
		RestateAdminURL:         strings.TrimSpace(restateAdminURL),
		RestateAdvertiseURL:     strings.TrimSpace(restateAdvertiseURL),
		DatabaseURL:             databaseURL,
		EriURL:                  eriURL,
		EriLLMURL:               eriLLMURL,
		HaroURL:                 strings.TrimSpace(haroURL),
		ConfigPath:              cleanPath,
		CustomSkillsDir:         customSkillsDir,
		GitHubPAT:               gitHubPAT,
		GitHubAppID:             gitHubAppID,
		GitHubAppInstallationID: gitHubAppInstallationID,
		GitHubAppPrivateKey:     gitHubAppPrivateKey,
		GitHubCredential:        gitHubCredential,
		ConfigRepoOwner:         configRepoOwner,
		ConfigRepoName:          configRepoName,
		PRRegisterURL:           prRegisterURL,
		SystemChannelID:         systemChannelID,
		NATSURL:                 natsURL,
		Stack:                   strings.TrimSpace(stack),
		Role:                    strings.TrimSpace(role),
		TranscriptsURL:          strings.TrimSpace(transcriptsURL),
		ExtractTimeoutSeconds:   ycfg.ExtractTimeoutSeconds,
		ExtractMaxSteps:         ycfg.ExtractMaxSteps,
		Ollama:                  ollamaCfg,
		Auth:                    authCfg,
		EmailIngestion:          emailIngestionCfg,
		CalendarIngestion:       calendarIngestionCfg,
		RelationshipExtraction:  relationshipExtractionCfg,
		Hindsight:               hindsightCfg,
	}, nil
}

func validateOllamaConfig(cfg OllamaConfig, cleanPath string) (OllamaConfig, error) {
	baseURL := strings.TrimSpace(cfg.BaseURL)
	if baseURL == "" {
		return OllamaConfig{}, oops.In(errDomain).Errorf("config: ollama.base_url is required in %s", cleanPath)
	}
	model := strings.TrimSpace(cfg.Model)
	if model == "" {
		return OllamaConfig{}, oops.In(errDomain).Errorf("config: ollama.model is required in %s", cleanPath)
	}
	if cfg.NumCtx <= 0 {
		return OllamaConfig{}, oops.In(errDomain).Errorf("config: ollama.num_ctx must be positive in %s", cleanPath)
	}
	apiFormat := strings.ToLower(strings.TrimSpace(cfg.APIFormat))
	switch apiFormat {
	case "":
		apiFormat = ollama.APIFormatOllama
	case ollama.APIFormatOllama, ollama.APIFormatOpenAI:
	default:
		return OllamaConfig{}, oops.In(errDomain).Errorf("config: ollama.api_format must be %q or %q in %s", ollama.APIFormatOllama, ollama.APIFormatOpenAI, cleanPath)
	}
	return OllamaConfig{
		BaseURL:     baseURL,
		Model:       model,
		QueryPrefix: cfg.QueryPrefix,
		NumCtx:      cfg.NumCtx,
		APIFormat:   apiFormat,
	}, nil
}

func validateEmailIngestionConfig(cfg EmailIngestionConfig, cleanPath string) (EmailIngestionConfig, error) {
	if !cfg.Enabled {
		return cfg, nil
	}
	mcpURL := strings.TrimSpace(cfg.MCPURL)
	if mcpURL == "" {
		return EmailIngestionConfig{}, oops.In(errDomain).Errorf("config: email_ingestion.mcp_url is required when email_ingestion.enabled is true in %s", cleanPath)
	}
	userEmail := strings.TrimSpace(cfg.UserEmail)
	if userEmail == "" {
		return EmailIngestionConfig{}, oops.In(errDomain).Errorf("config: email_ingestion.user_email is required when email_ingestion.enabled is true in %s", cleanPath)
	}
	lookbackDays := cfg.LookbackDays
	if lookbackDays <= 0 {
		lookbackDays = 2
	}
	maxThreadsPerRun := cfg.MaxThreadsPerRun
	if maxThreadsPerRun <= 0 {
		maxThreadsPerRun = 25
	}
	maxRecipientsForEntityCreation := cfg.MaxRecipientsForEntityCreation
	if maxRecipientsForEntityCreation <= 0 {
		maxRecipientsForEntityCreation = 10
	}
	return EmailIngestionConfig{
		Enabled:                        true,
		MCPURL:                         mcpURL,
		UserEmail:                      userEmail,
		LookbackDays:                   lookbackDays,
		MaxThreadsPerRun:               maxThreadsPerRun,
		MaxRecipientsForEntityCreation: maxRecipientsForEntityCreation,
		BlockedSenderPrefixes:          normalizeLowerSlice(cfg.BlockedSenderPrefixes),
		BlockedDomains:                 normalizeLowerSlice(cfg.BlockedDomains),
	}, nil
}

func validateCalendarIngestionConfig(cfg CalendarIngestionConfig, cleanPath string) (CalendarIngestionConfig, error) {
	if !cfg.Enabled {
		return cfg, nil
	}
	mcpURL := strings.TrimSpace(cfg.MCPURL)
	if mcpURL == "" {
		return CalendarIngestionConfig{}, oops.In(errDomain).Errorf("config: calendar_ingestion.mcp_url is required when calendar_ingestion.enabled is true in %s", cleanPath)
	}
	userEmail := strings.TrimSpace(cfg.UserEmail)
	if userEmail == "" {
		return CalendarIngestionConfig{}, oops.In(errDomain).Errorf("config: calendar_ingestion.user_email is required when calendar_ingestion.enabled is true in %s", cleanPath)
	}
	calendarIDs := normalizeTrimmedSlice(cfg.CalendarIDs)
	if len(calendarIDs) == 0 {
		calendarIDs = []string{"primary"}
	}
	lookbackDays := cfg.LookbackDays
	if lookbackDays <= 0 {
		lookbackDays = 14
	}
	lookaheadDays := cfg.LookaheadDays
	if lookaheadDays <= 0 {
		lookaheadDays = 14
	}
	maxAttendees := cfg.MaxAttendees
	if maxAttendees <= 0 {
		maxAttendees = 6
	}
	maxEventsPerRun := cfg.MaxEventsPerRun
	if maxEventsPerRun <= 0 {
		maxEventsPerRun = 40
	}
	return CalendarIngestionConfig{
		Enabled:         true,
		MCPURL:          mcpURL,
		UserEmail:       userEmail,
		CalendarIDs:     calendarIDs,
		LookbackDays:    lookbackDays,
		LookaheadDays:   lookaheadDays,
		MaxAttendees:    maxAttendees,
		MaxEventsPerRun: maxEventsPerRun,
	}, nil
}

// NormalizeHindsightMinScore clamps negative, NaN, and infinite Hindsight recall score floors to 0 (unfiltered),
// matching eri's hindsight.min_score semantics.
func NormalizeHindsightMinScore(v float64) float64 {
	if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return v
}

func validateHindsightConfig(cfg HindsightConfig, cleanPath string) (HindsightConfig, error) {
	if !cfg.Enabled {
		return cfg, nil
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	if baseURL == "" {
		return HindsightConfig{}, oops.In(errDomain).Errorf("config: hindsight.url is required when hindsight.enabled is true in %s", cleanPath)
	}
	bankID := strings.TrimSpace(cfg.BankID)
	if bankID == "" {
		return HindsightConfig{}, oops.In(errDomain).Errorf("config: hindsight.bank_id is required when hindsight.enabled is true in %s", cleanPath)
	}
	interval := cfg.IntervalMinutes
	if interval <= 0 {
		interval = DefaultHindsightIntervalMinutes
	}
	timeout := cfg.TimeoutSeconds
	if timeout <= 0 {
		timeout = DefaultHindsightTimeoutSeconds
	}
	maxConcurrency := cfg.MaxConcurrency
	if maxConcurrency <= 0 {
		maxConcurrency = DefaultHindsightMaxConcurrency
	}
	return HindsightConfig{
		Enabled:               true,
		URL:                   baseURL,
		BankID:                bankID,
		EngineeringBankID:     strings.TrimSpace(cfg.EngineeringBankID),
		EngineeringChannelIDs: normalizeTrimmedSlice(cfg.EngineeringChannelIDs),
		DefaultUserName:       strings.TrimSpace(cfg.DefaultUserName),
		AssistantName:         strings.TrimSpace(cfg.AssistantName),
		SpeakerAliases:        NormalizeSpeakerAliases(cfg.SpeakerAliases),
		EmailEnabled:          cfg.EmailEnabled,
		CalendarEnabled:       cfg.CalendarEnabled,
		IntervalMinutes:       interval,
		TimeoutSeconds:        timeout,
		MaxConcurrency:        maxConcurrency,
		MinScore:              NormalizeHindsightMinScore(cfg.MinScore),
	}, nil
}

// NormalizeSpeakerAliases lowercases and trims map keys, trims values, and drops empty entries
// deterministically by processing keys in sorted order.
func NormalizeSpeakerAliases(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		normKey := strings.ToLower(strings.TrimSpace(k))
		normVal := strings.TrimSpace(in[k])
		if normKey == "" || normVal == "" {
			continue
		}
		out[normKey] = normVal
	}
	return out
}

func validateRelationshipExtractionConfig(cfg RelationshipExtractionConfig) RelationshipExtractionConfig {
	if !cfg.Enabled {
		return cfg
	}
	interval := cfg.IntervalMinutes
	if interval <= 0 {
		interval = DefaultRelationshipIntervalMinutes
	}
	maxMessages := cfg.MaxMessagesPerRun
	if maxMessages <= 0 {
		maxMessages = DefaultRelationshipMaxMessagesPerRun
	}
	maxThreads := cfg.MaxThreadsPerRun
	if maxThreads <= 0 {
		maxThreads = DefaultRelationshipMaxThreadsPerRun
	}
	lookback := cfg.InitialLookbackHours
	if lookback <= 0 {
		lookback = DefaultRelationshipInitialLookbackHours
	}
	return RelationshipExtractionConfig{
		Enabled:              true,
		IntervalMinutes:      interval,
		MaxMessagesPerRun:    maxMessages,
		MaxThreadsPerRun:     maxThreads,
		InitialLookbackHours: lookback,
		IncludeBotMessages:   cfg.IncludeBotMessages,
		ExcludedChannelIDs:   normalizeTrimmedSlice(cfg.ExcludedChannelIDs),
		ExcludedAuthorIDs:    normalizeTrimmedSlice(cfg.ExcludedAuthorIDs),
	}
}

func normalizeTrimmedSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeLowerSlice(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := make([]string, 0, len(in))
	for _, s := range in {
		if trimmed := strings.ToLower(strings.TrimSpace(s)); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func validateSkillSynthesisConfig(role, prRegisterURL, customSkillsDir, configRepoOwner, configRepoName, cleanPath string) error {
	if strings.EqualFold(role, "extractor") {
		return nil
	}
	if prRegisterURL == "" {
		return oops.In(errDomain).Errorf("config: pr_register_url is required in %s", cleanPath)
	}
	if customSkillsDir == "" {
		return oops.In(errDomain).Errorf("config: custom_skills_dir is required in %s", cleanPath)
	}
	if configRepoOwner == "" {
		return oops.In(errDomain).Errorf("config: config_repo_owner is required in %s", cleanPath)
	}
	if configRepoName == "" {
		return oops.In(errDomain).Errorf("config: config_repo_name is required in %s", cleanPath)
	}
	return nil
}
