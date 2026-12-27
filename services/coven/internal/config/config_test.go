package config

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// covenDarkBaseConfig is a complete, valid coven config; rows append keys or swap values on it.
const covenDarkBaseConfig = `port: '4011'
database_url: 'postgres://localhost/coven_test'
eri_url: 'http://eri.aerial'
eri_llm_url: 'http://eri.aerial/internal/llm'
pr_register_url: 'http://synapse.aerial/internal/pr/register'
custom_skills_dir: '/custom/skills'
config_repo_owner: 'example-owner'
config_repo_name: 'example-config'
ollama:
  base_url: 'http://senses.aerial:8080'
  model: 'bge-small-en-v1.5'
  num_ctx: 512
`

// covenExtractorConfig is the minimal extractor-role config: no PR or config repo keys.
const covenExtractorConfig = `port: '4011'
database_url: 'postgres://localhost/coven_test'
eri_url: 'http://eri.aerial'
eri_llm_url: 'http://eri.aerial/internal/llm'
role: 'extractor'
stack: 'agent-alpha'
ollama:
  base_url: 'http://senses.aerial:8080'
  model: 'bge-small-en-v1.5'
  num_ctx: 512
`

// covenConfigSwap returns base with each old/new pair replaced.
func covenConfigSwap(base string, oldNew ...string) string {
	return strings.NewReplacer(oldNew...).Replace(base)
}

// covenConfigFields renders every asserted Config field (and derived accessor) by name.
func covenConfigFields(cfg *Config) map[string]string {
	return map[string]string{
		"Port":                    cfg.Port,
		"RestatePort":             cfg.RestatePort,
		"RestateIngressURL":       cfg.RestateIngressURL,
		"RestateAdminURL":         cfg.RestateAdminURL,
		"RestateAdvertiseURL":     cfg.RestateAdvertiseURL,
		"DatabaseURL":             cfg.DatabaseURL,
		"EriURL":                  cfg.EriURL,
		"EriLLMURL":               cfg.EriLLMURL,
		"PRRegisterURL":           cfg.PRRegisterURL,
		"CustomSkillsDir":         cfg.CustomSkillsDir,
		"GitHubPAT":               cfg.GitHubPAT,
		"GitHubAppID":             cfg.GitHubAppID,
		"GitHubAppInstallationID": cfg.GitHubAppInstallationID,
		"GitHubAppPrivateKey":     cfg.GitHubAppPrivateKey,
		"GitHubCredential":        cfg.GitHubCredential,
		"ConfigRepoOwner":         cfg.ConfigRepoOwner,
		"ConfigRepoName":          cfg.ConfigRepoName,
		"SystemChannelID":         cfg.SystemChannelID,
		"Role":                    cfg.Role,
		"TranscriptsURL":          cfg.TranscriptsURL,
		"EffectiveStack":          cfg.EffectiveStack(),
		"ExtractTimeout":          cfg.ExtractTimeout().String(),
		"ExtractBatchLimit":       strconv.Itoa(cfg.ExtractBatchLimit()),
		"Auth.Enabled":            strconv.FormatBool(cfg.Auth.Enabled),
		"Ollama.APIFormat":        cfg.Ollama.APIFormat,
	}
}

// covenLoadConfig writes yaml to a temp file (or resolves path under a temp dir when yaml is empty)
// and loads it through LoadConfigFile when dbArg is set, else through LoadConfig.
func covenLoadConfig(t *testing.T, yaml, path, dbArg string, env map[string]string) (*Config, error) {
	t.Helper()
	if yaml != "" {
		path = filepath.Join(t.TempDir(), "coven.yaml")
		require.NoError(t, os.WriteFile(path, []byte(yaml), 0o644), "write config")
	} else if path != "" {
		path = filepath.Join(t.TempDir(), path)
	}
	if dbArg != "" {
		return LoadConfigFile(path, dbArg, mapEnv(env))
	}
	return LoadConfig(path, mapEnv(env))
}

// covenAssertFields checks each named field in want against covenConfigFields(cfg).
func covenAssertFields(t *testing.T, cfg *Config, want map[string]string) {
	t.Helper()
	got := covenConfigFields(cfg)
	for field, wantVal := range want {
		require.Contains(t, got, field, "unknown want field %q", field)
		assert.Equal(t, wantVal, got[field], field)
	}
}

// covenTestDSN is the database URL passed to LoadConfigFile by rows that set dbArg.
const covenTestDSN = "postgres://localhost/coven_test"

// covenLoadConfigCases drives TestLoadConfigFile: LoadConfigFile when dbArg is set, else LoadConfig.
// yaml empty means no file is written and path is used as given (joined under a temp dir when set).
// want lists the fields to check by covenConfigFields name; wantErr is a literal error substring.
var covenLoadConfigCases = []struct {
	name    string
	yaml    string
	path    string
	dbArg   string
	env     map[string]string
	wantErr string
	want    map[string]string
}{
	{
		name:  "empty stack defaults to aerial with transcripts, timeout and auth defaults",
		yaml:  covenDarkBaseConfig,
		dbArg: covenTestDSN,
		want: map[string]string{
			"EffectiveStack":      "aerial",
			"Role":                "",
			"TranscriptsURL":      "http://transcripts.aerial",
			"ExtractTimeout":      "2m0s",
			"ExtractBatchLimit":   "50",
			"Auth.Enabled":        "false",
			"RestatePort":         "9080",
			"RestateIngressURL":   "http://restate.aerial:8080",
			"RestateAdminURL":     "http://restate.aerial:9070",
			"RestateAdvertiseURL": "http://coven.default.svc.cluster.local:9080",
			"GitHubCredential":    "app",
		},
	},
	{
		name:  "github app config loads from yaml and env",
		yaml:  covenDarkBaseConfig + "github_app_id: '12345'\ngithub_app_installation_id: '67890'\ngithub_credential: 'PAT'\n",
		dbArg: covenTestDSN,
		env: map[string]string{
			"GITHUB_APP_PRIVATE_KEY": "test-pem-key-value",
		},
		want: map[string]string{
			"GitHubAppID":             "12345",
			"GitHubAppInstallationID": "67890",
			"GitHubAppPrivateKey":     "test-pem-key-value",
			"GitHubCredential":        "pat",
		},
	},
	{
		name:  "github app ids fall back to env when omitted from yaml",
		yaml:  covenDarkBaseConfig,
		dbArg: covenTestDSN,
		env: map[string]string{
			"GITHUB_APP_ID":              "54321",
			"GITHUB_APP_INSTALLATION_ID": "98765",
			"GITHUB_APP_PRIVATE_KEY":     "test-pem-key-value",
		},
		want: map[string]string{
			"GitHubAppID":             "54321",
			"GitHubAppInstallationID": "98765",
			"GitHubAppPrivateKey":     "test-pem-key-value",
			"GitHubCredential":        "app",
		},
	},
	{
		name:  "github app ids in yaml override env fallback",
		yaml:  covenDarkBaseConfig + "github_app_id: '11111'\ngithub_app_installation_id: '22222'\n",
		dbArg: covenTestDSN,
		env: map[string]string{
			"GITHUB_APP_ID":              "54321",
			"GITHUB_APP_INSTALLATION_ID": "98765",
			"GITHUB_APP_PRIVATE_KEY":     "test-pem-key-value",
		},
		want: map[string]string{
			"GitHubAppID":             "11111",
			"GitHubAppInstallationID": "22222",
			"GitHubAppPrivateKey":     "test-pem-key-value",
			"GitHubCredential":        "app",
		},
	},
	{
		name:  "restate config loads from yaml without env",
		yaml:  covenDarkBaseConfig + "restate_port: '9081'\nrestate_ingress_url: 'http://yaml.restate:8080'\nrestate_admin_url: 'http://yaml.restate:9070'\nrestate_advertise_url: 'http://yaml.coven:9080'\n",
		dbArg: covenTestDSN,
		want: map[string]string{
			"RestatePort":         "9081",
			"RestateIngressURL":   "http://yaml.restate:8080",
			"RestateAdminURL":     "http://yaml.restate:9070",
			"RestateAdvertiseURL": "http://yaml.coven:9080",
		},
	},
	{
		name:  "restate config loads from yaml and env overrides",
		yaml:  covenDarkBaseConfig + "restate_port: '9081'\nrestate_ingress_url: 'http://yaml.restate:8080'\nrestate_admin_url: 'http://yaml.restate:9070'\nrestate_advertise_url: 'http://yaml.coven:9080'\n",
		dbArg: covenTestDSN,
		env: map[string]string{
			"RESTATE_PORT":        "9082",
			"RESTATE_INGRESS_URL": "http://env.restate:8080",
			"RESTATE_ADMIN_URL":   "http://env.restate:9070",
		},
		want: map[string]string{
			"RestatePort":         "9082",
			"RestateIngressURL":   "http://env.restate:8080",
			"RestateAdminURL":     "http://env.restate:9070",
			"RestateAdvertiseURL": "http://yaml.coven:9080",
		},
	},
	{
		name:  "explicit stack fields load",
		dbArg: covenTestDSN,
		yaml: covenDarkBaseConfig + "stack: 'canary'\nrole: 'coven_aerial'\ntranscripts_url: 'http://indexer:4020'\n" +
			"extract_timeout_seconds: 30\nextract_max_steps: 25\n",
		want: map[string]string{
			"EffectiveStack":    "canary",
			"Role":              "coven_aerial",
			"TranscriptsURL":    "http://indexer:4020",
			"ExtractTimeout":    "30s",
			"ExtractBatchLimit": "25",
		},
	},
	{
		name:  "non-aerial stack with empty transcripts_url does not default",
		yaml:  covenDarkBaseConfig + "stack: 'canary'\n",
		dbArg: covenTestDSN,
		want: map[string]string{
			"EffectiveStack":    "canary",
			"Role":              "",
			"TranscriptsURL":    "",
			"ExtractTimeout":    "2m0s",
			"ExtractBatchLimit": "50",
		},
	},
	{
		name:  "unset extract env keeps yaml values",
		yaml:  covenDarkBaseConfig + "extract_timeout_seconds: 30\nextract_max_steps: 25\n",
		dbArg: covenTestDSN,
		want:  map[string]string{"ExtractTimeout": "30s", "ExtractBatchLimit": "25"},
	},
	{
		name:  "extractor role succeeds without pr and config repo keys",
		yaml:  covenExtractorConfig,
		dbArg: covenTestDSN,
		want:  map[string]string{"Role": "extractor"},
	},
	{
		name:    "all role requires pr_register_url",
		yaml:    covenConfigSwap(covenExtractorConfig, "role: 'extractor'", "role: 'all'", "stack: 'agent-alpha'", "stack: 'aerial'"),
		dbArg:   covenTestDSN,
		wantErr: "config: pr_register_url is required in ",
	},
	{name: "malformed yaml returns error", yaml: "port: [bad yaml", dbArg: covenTestDSN, wantErr: "config: failed to parse YAML from "},
	{
		name:    "missing port returns error",
		yaml:    covenConfigSwap(covenExtractorConfig, "port: '4011'", "port: ''"),
		dbArg:   covenTestDSN,
		wantErr: "config: port is required in ",
	},
	{
		name:  "auth enabled from yaml",
		yaml:  covenDarkBaseConfig + "auth:\n  enabled: true\n",
		dbArg: covenTestDSN,
		want:  map[string]string{"Auth.Enabled": "true"},
	},
	{
		name:  "auth env enables over yaml",
		yaml:  covenDarkBaseConfig + "auth:\n  enabled: false\n",
		dbArg: covenTestDSN,
		env:   map[string]string{"K8S_AUTH_ENABLED": "true"},
		want:  map[string]string{"Auth.Enabled": "true"},
	},
	{
		name:  "auth env disables over yaml",
		yaml:  covenDarkBaseConfig + "auth:\n  enabled: true\n",
		dbArg: covenTestDSN,
		env:   map[string]string{"K8S_AUTH_ENABLED": "false"},
		want:  map[string]string{"Auth.Enabled": "false"},
	},
	{
		name:    "invalid auth env fails config load",
		yaml:    covenDarkBaseConfig + "auth:\n  enabled: true\n",
		dbArg:   covenTestDSN,
		env:     map[string]string{"K8S_AUTH_ENABLED": "yes-please"},
		wantErr: `config: invalid K8S_AUTH_ENABLED "yes-please"`,
	},
	{
		name: "yaml fields load and env database url wins",
		yaml: covenDarkBaseConfig,
		env:  map[string]string{"DATABASE_URL": "postgres://localhost/testdb"},
		want: map[string]string{
			"Port":          "4011",
			"DatabaseURL":   "postgres://localhost/testdb",
			"EriURL":        "http://eri.aerial",
			"EriLLMURL":     "http://eri.aerial/internal/llm",
			"PRRegisterURL": "http://synapse.aerial/internal/pr/register",
		},
	},
	{
		name: "yaml database url used when env has none",
		yaml: covenDarkBaseConfig,
		want: map[string]string{"Port": "4011", "DatabaseURL": "postgres://localhost/coven_test"},
	},
	{
		name: "custom eri urls load from yaml",
		yaml: covenConfigSwap(covenDarkBaseConfig,
			"eri_url: 'http://eri.aerial'", "eri_url: 'http://custom-eri:8000'",
			"eri_llm_url: 'http://eri.aerial/internal/llm'", "eri_llm_url: 'http://custom-proxy:9000/v1/llm'"),
		want: map[string]string{"EriURL": "http://custom-eri:8000", "EriLLMURL": "http://custom-proxy:9000/v1/llm"},
	},
	{
		name: "decomposed POSTGRES_PASSWORD builds database url",
		yaml: covenConfigSwap(covenDarkBaseConfig, "database_url: 'postgres://localhost/coven_test'", "database_url: ''"),
		env:  map[string]string{"POSTGRES_PASSWORD": "secretpass"},
		want: map[string]string{
			"Port":        "4011",
			"DatabaseURL": "postgres://aerial:secretpass@postgres:5432/aerial?sslmode=disable",
		},
	},
	{
		name:    "missing database url returns error",
		yaml:    covenConfigSwap(covenDarkBaseConfig, "database_url: 'postgres://localhost/coven_test'", "database_url: ''"),
		wantErr: "config: database connection string is required",
	},
	{
		name: "secrets and repo fields load from yaml",
		yaml: covenDarkBaseConfig + "github_pat: 'pat-from-yaml'\nsystem_channel_id: '1562837549255495693'\n",
		want: map[string]string{
			"CustomSkillsDir": "/custom/skills",
			"GitHubPAT":       "pat-from-yaml",
			"ConfigRepoOwner": "example-owner",
			"ConfigRepoName":  "example-config",
			"PRRegisterURL":   "http://synapse.aerial/internal/pr/register",
			"SystemChannelID": "1562837549255495693",
		},
	},
	{
		name: "secret env overrides yaml and non-secret env is ignored",
		yaml: covenDarkBaseConfig + "github_pat: 'pat-from-yaml'\nsystem_channel_id: '1562837549255495693'\n",
		env: map[string]string{
			"CUSTOM_SKILLS_DIR":     "/env/custom-skills",
			"GITHUB_PAT":            "pat-from-env",
			"CONFIG_REPO_OWNER":     "env-owner",
			"CONFIG_REPO_NAME":      "env-repo",
			"BRAIN_PR_REGISTER_URL": "http://env-brain/pr/reg",
			"SYSTEM_CHANNEL_ID":     "1562837549255495694",
		},
		want: map[string]string{
			"CustomSkillsDir": "/custom/skills",
			"GitHubPAT":       "pat-from-env",
			"ConfigRepoOwner": "example-owner",
			"ConfigRepoName":  "example-config",
			"PRRegisterURL":   "http://synapse.aerial/internal/pr/register",
			"SystemChannelID": "1562837549255495693",
		},
	},
	{
		name: "non-numeric system channel id is cleared",
		yaml: covenDarkBaseConfig + "github_pat: 'pat-from-yaml'\nsystem_channel_id: 'general-channel-name'\n",
		want: map[string]string{"GitHubPAT": "pat-from-yaml", "SystemChannelID": ""},
	},
	{name: "empty path returns error", wantErr: "config: path cannot be empty"},
	{name: "nonexistent path returns error", path: "nonexistent.yaml", wantErr: "config: failed to read "},
	{
		name:    "missing eri_url returns error",
		yaml:    covenConfigSwap(covenDarkBaseConfig, "eri_url: 'http://eri.aerial'", "eri_url: ''"),
		wantErr: "config: eri_url is required in ",
	},
	{
		name:    "missing eri_llm_url returns error",
		yaml:    covenConfigSwap(covenDarkBaseConfig, "eri_llm_url: 'http://eri.aerial/internal/llm'", "eri_llm_url: ''"),
		wantErr: "config: eri_llm_url is required in ",
	},
	{
		name:    "missing pr_register_url returns error",
		yaml:    covenConfigSwap(covenDarkBaseConfig, "pr_register_url: 'http://synapse.aerial/internal/pr/register'", "pr_register_url: ''"),
		wantErr: "config: pr_register_url is required in ",
	},
	{
		name:    "missing custom_skills_dir returns error",
		yaml:    covenConfigSwap(covenDarkBaseConfig, "custom_skills_dir: '/custom/skills'", "custom_skills_dir: ''"),
		wantErr: "config: custom_skills_dir is required in ",
	},
	{
		name: "empty config_repo_owner is allowed",
		yaml: covenConfigSwap(covenDarkBaseConfig, "config_repo_owner: 'example-owner'", "config_repo_owner: ''"),
		want: map[string]string{"ConfigRepoOwner": ""},
	},
	{
		name: "empty config_repo_name is allowed",
		yaml: covenConfigSwap(covenDarkBaseConfig, "config_repo_name: 'example-config'", "config_repo_name: ''"),
		want: map[string]string{"ConfigRepoName": ""},
	},
	{
		name:    "missing ollama base_url returns error",
		yaml:    covenConfigSwap(covenDarkBaseConfig, "base_url: 'http://senses.aerial:8080'", "base_url: ''"),
		wantErr: "config: ollama.base_url is required in ",
	},
	{
		name:    "missing ollama model returns error",
		yaml:    covenConfigSwap(covenDarkBaseConfig, "model: 'bge-small-en-v1.5'", "model: ''"),
		wantErr: "config: ollama.model is required in ",
	},
	{
		name:    "zero ollama num_ctx returns error",
		yaml:    covenConfigSwap(covenDarkBaseConfig, "num_ctx: 512", "num_ctx: 0"),
		wantErr: "config: ollama.num_ctx must be positive in ",
	},
	{
		name: "omitted ollama api_format defaults to ollama",
		yaml: covenDarkBaseConfig,
		want: map[string]string{"Ollama.APIFormat": "ollama"},
	},
	{
		name: "valid ollama api_format openai is normalized",
		yaml: covenConfigSwap(covenDarkBaseConfig, "num_ctx: 512", "num_ctx: 512\n  api_format: '  OpenAI  '"),
		want: map[string]string{"Ollama.APIFormat": "openai"},
	},
	{
		name: "valid ollama api_format ollama is preserved",
		yaml: covenConfigSwap(covenDarkBaseConfig, "num_ctx: 512", "num_ctx: 512\n  api_format: 'OLLAMA'"),
		want: map[string]string{"Ollama.APIFormat": "ollama"},
	},
	{
		name:    "invalid ollama api_format returns error",
		yaml:    covenConfigSwap(covenDarkBaseConfig, "num_ctx: 512", "num_ctx: 512\n  api_format: 'bedrock'"),
		wantErr: "config: ollama.api_format must be",
	},
}

func TestLoadConfigFile(t *testing.T) {
	t.Parallel()
	for _, tc := range covenLoadConfigCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := covenLoadConfig(t, tc.yaml, tc.path, tc.dbArg, tc.env)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			covenAssertFields(t, cfg, tc.want)
		})
	}
}

func TestNilConfigDarkDefaults(t *testing.T) {
	var cfg *Config
	assert.Equal(t, DefaultStack, cfg.EffectiveStack(), "nil EffectiveStack()")
	assert.Equal(t, DefaultExtractTimeout, cfg.ExtractTimeout(), "nil ExtractTimeout()")
	assert.Equal(t, DefaultExtractMaxSteps, cfg.ExtractBatchLimit(), "nil ExtractBatchLimit()")
}

func TestLoadConfigFile_HaroURL(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		yaml    string
		wantURL string
	}{
		{
			name:    "DefaultsToDefaultHaroURL",
			yaml:    covenDarkBaseConfig,
			wantURL: DefaultHaroURL,
		},
		{
			name:    "ExplicitHaroURL",
			yaml:    covenDarkBaseConfig + "\nharo_url: 'http://haro.custom:4005'\n",
			wantURL: "http://haro.custom:4005",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := covenLoadConfig(t, tc.yaml, "", "postgres://user:pass@localhost/db", nil)
			require.NoError(t, err)
			assert.Equal(t, tc.wantURL, cfg.HaroURL)
		})
	}
}

func TestLoadConfigFile_EmailIngestion(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		yaml    string
		want    EmailIngestionConfig
		wantErr string
	}{
		{
			name: "disabled by default",
			yaml: covenDarkBaseConfig,
			want: EmailIngestionConfig{},
		},
		{
			name: "enabled valid with defaults",
			yaml: covenDarkBaseConfig + `
email_ingestion:
  enabled: true
  mcp_url: '  http://google-mcp.default.svc.cluster.local:8000/mcp  '
  user_email: '  user@example.com  '
`,
			want: EmailIngestionConfig{
				Enabled:                        true,
				MCPURL:                         "http://google-mcp.default.svc.cluster.local:8000/mcp",
				UserEmail:                      "user@example.com",
				LookbackDays:                   2,
				MaxThreadsPerRun:               25,
				MaxRecipientsForEntityCreation: 10,
			},
		},
		{
			name: "enabled with custom overrides and normalized blocklists",
			yaml: covenDarkBaseConfig + `
email_ingestion:
  enabled: true
  mcp_url: 'http://google-mcp.aerial:8000/mcp'
  user_email: 'user@example.com'
  lookback_days: 5
  max_threads_per_run: 40
  max_recipients_for_entity_creation: 6
  blocked_sender_prefixes: ['  No-Reply@ ', 'DONOTREPLY@', '   ']
  blocked_domains: ['  MailChimp.COM ', 'SendGrid.Net']
`,
			want: EmailIngestionConfig{
				Enabled:                        true,
				MCPURL:                         "http://google-mcp.aerial:8000/mcp",
				UserEmail:                      "user@example.com",
				LookbackDays:                   5,
				MaxThreadsPerRun:               40,
				MaxRecipientsForEntityCreation: 6,
				BlockedSenderPrefixes:          []string{"no-reply@", "donotreply@"},
				BlockedDomains:                 []string{"mailchimp.com", "sendgrid.net"},
			},
		},
		{
			name: "enabled without mcp_url returns error",
			yaml: covenDarkBaseConfig + `
email_ingestion:
  enabled: true
  user_email: 'user@example.com'
`,
			wantErr: "config: email_ingestion.mcp_url is required",
		},
		{
			name: "enabled without user_email returns error",
			yaml: covenDarkBaseConfig + `
email_ingestion:
  enabled: true
  mcp_url: 'http://google-mcp.aerial:8000/mcp'
`,
			wantErr: "config: email_ingestion.user_email is required",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := covenLoadConfig(t, tc.yaml, "", covenTestDSN, nil)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, cfg.EmailIngestion)
		})
	}
}

func TestLoadConfigFile_CalendarIngestion(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		yaml    string
		want    CalendarIngestionConfig
		wantErr string
	}{
		{
			name: "disabled by default",
			yaml: covenDarkBaseConfig,
			want: CalendarIngestionConfig{},
		},
		{
			name: "enabled valid with defaults",
			yaml: covenDarkBaseConfig + `
calendar_ingestion:
  enabled: true
  mcp_url: '  http://google-mcp.default.svc.cluster.local:8000/mcp  '
  user_email: '  user@example.com  '
  calendar_ids: ['   ', '']
`,
			want: CalendarIngestionConfig{
				Enabled:         true,
				MCPURL:          "http://google-mcp.default.svc.cluster.local:8000/mcp",
				UserEmail:       "user@example.com",
				CalendarIDs:     []string{"primary"},
				LookbackDays:    14,
				LookaheadDays:   14,
				MaxAttendees:    6,
				MaxEventsPerRun: 40,
			},
		},
		{
			name: "enabled with custom calendar_ids and bounds",
			yaml: covenDarkBaseConfig + `
calendar_ingestion:
  enabled: true
  mcp_url: 'http://google-mcp.aerial:8000/mcp'
  user_email: 'user@example.com'
  calendar_ids: ['  primary ', '  family-cal@group.calendar.google.com  ', '   ']
  lookback_days: 7
  lookahead_days: 21
  max_attendees: 4
  max_events_per_run: 60
`,
			want: CalendarIngestionConfig{
				Enabled:         true,
				MCPURL:          "http://google-mcp.aerial:8000/mcp",
				UserEmail:       "user@example.com",
				CalendarIDs:     []string{"primary", "family-cal@group.calendar.google.com"},
				LookbackDays:    7,
				LookaheadDays:   21,
				MaxAttendees:    4,
				MaxEventsPerRun: 60,
			},
		},
		{
			name: "enabled without mcp_url returns error",
			yaml: covenDarkBaseConfig + `
calendar_ingestion:
  enabled: true
  user_email: 'user@example.com'
`,
			wantErr: "config: calendar_ingestion.mcp_url is required",
		},
		{
			name: "enabled without user_email returns error",
			yaml: covenDarkBaseConfig + `
calendar_ingestion:
  enabled: true
  mcp_url: 'http://google-mcp.aerial:8000/mcp'
`,
			wantErr: "config: calendar_ingestion.user_email is required",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := covenLoadConfig(t, tc.yaml, "", covenTestDSN, nil)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, cfg.CalendarIngestion)
		})
	}
}

func TestLoadConfigFile_Hindsight(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		yaml    string
		want    HindsightConfig
		wantErr string
	}{
		{
			name: "disabled by default",
			yaml: covenDarkBaseConfig,
			want: HindsightConfig{},
		},
		{
			name: "enabled valid with defaults",
			yaml: covenDarkBaseConfig + `
hindsight:
  enabled: true
  url: '  http://hindsight.aerial:8888/  '
  bank_id: '  personal  '
`,
			want: HindsightConfig{
				Enabled:         true,
				URL:             "http://hindsight.aerial:8888",
				BankID:          "personal",
				IntervalMinutes: DefaultHindsightIntervalMinutes,
				TimeoutSeconds:  DefaultHindsightTimeoutSeconds,
				MaxConcurrency:  DefaultHindsightMaxConcurrency,
			},
		},
		{
			name: "enabled with custom overrides, speaker config, and trimmed channel ids",
			yaml: covenDarkBaseConfig + `
hindsight:
  enabled: true
  url: 'http://hindsight.aerial:8888'
  bank_id: 'aerial-personal'
  engineering_bank_id: '  aerial-eng  '
  engineering_channel_ids: ['  111 ', '   ', '222']
  default_user_name: '  Casey  '
  assistant_name: '  Aria  '
  email_enabled: true
  calendar_enabled: true
  interval_minutes: 30
  timeout_seconds: 90
  max_concurrency: 12
  min_score: 0.75
`,
			want: HindsightConfig{
				Enabled:               true,
				URL:                   "http://hindsight.aerial:8888",
				BankID:                "aerial-personal",
				EngineeringBankID:     "aerial-eng",
				EngineeringChannelIDs: []string{"111", "222"},
				DefaultUserName:       "Casey",
				AssistantName:         "Aria",
				EmailEnabled:          true,
				CalendarEnabled:       true,
				IntervalMinutes:       30,
				TimeoutSeconds:        90,
				MaxConcurrency:        12,
				MinScore:              0.75,
			},
		},
		{
			name: "negative min_score clamps to zero",
			yaml: covenDarkBaseConfig + `
hindsight:
  enabled: true
  url: 'http://hindsight.aerial:8888'
  bank_id: 'personal'
  min_score: -0.5
`,
			want: HindsightConfig{
				Enabled:         true,
				URL:             "http://hindsight.aerial:8888",
				BankID:          "personal",
				IntervalMinutes: DefaultHindsightIntervalMinutes,
				TimeoutSeconds:  DefaultHindsightTimeoutSeconds,
				MaxConcurrency:  DefaultHindsightMaxConcurrency,
				MinScore:        0,
			},
		},
		{
			name: "enabled without url returns error",
			yaml: covenDarkBaseConfig + `
hindsight:
  enabled: true
  bank_id: 'personal'
`,
			wantErr: "config: hindsight.url is required",
		},
		{
			name: "enabled without bank_id returns error",
			yaml: covenDarkBaseConfig + `
hindsight:
  enabled: true
  url: 'http://hindsight.aerial:8888'
`,
			wantErr: "config: hindsight.bank_id is required",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := covenLoadConfig(t, tc.yaml, "", covenTestDSN, nil)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, cfg.Hindsight)
			if tc.want.Enabled {
				assert.Equal(t, tc.want.IntervalMinutes, int(cfg.Hindsight.Interval().Minutes()), "Interval()")
				assert.Equal(t, tc.want.TimeoutSeconds, int(cfg.Hindsight.Timeout().Seconds()), "Timeout()")
				assert.Equal(t, tc.want.MaxConcurrency, cfg.Hindsight.MaxConcurrent(), "MaxConcurrent()")
			}
		})
	}
}

func TestHindsightConfig_ZeroDefaults(t *testing.T) {
	t.Parallel()
	var cfg HindsightConfig
	assert.Equal(t, 60, int(cfg.Interval().Minutes()))
	assert.Equal(t, 300, int(cfg.Timeout().Seconds()))
	assert.Equal(t, 8, cfg.MaxConcurrent())
	assert.Zero(t, cfg.MinScore)
}

func TestNormalizeHindsightMinScore(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		in   float64
		want float64
	}{
		{name: "zero stays zero", in: 0, want: 0},
		{name: "positive preserved", in: 0.72, want: 0.72},
		{name: "negative clamped to zero", in: -0.25, want: 0},
		{name: "nan clamped to zero", in: math.NaN(), want: 0},
		{name: "positive inf clamped to zero", in: math.Inf(1), want: 0},
		{name: "negative inf clamped to zero", in: math.Inf(-1), want: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, NormalizeHindsightMinScore(tc.in))
		})
	}
}

func TestLoadConfigFile_RelationshipExtraction(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		yaml    string
		want    RelationshipExtractionConfig
		wantErr string
	}{
		{
			name: "disabled by default when omitted",
			yaml: covenDarkBaseConfig,
			want: RelationshipExtractionConfig{},
		},
		{
			name: "disabled preserves explicit false include_bot_messages",
			yaml: covenDarkBaseConfig + `
relationship_extraction:
  enabled: false
  include_bot_messages: false
`,
			want: RelationshipExtractionConfig{
				Enabled:            false,
				IncludeBotMessages: false,
			},
		},
		{
			name: "enabled applies defaults including include_bot_messages true",
			yaml: covenDarkBaseConfig + `
relationship_extraction:
  enabled: true
`,
			want: RelationshipExtractionConfig{
				Enabled:              true,
				IntervalMinutes:      60,
				MaxMessagesPerRun:    150,
				MaxThreadsPerRun:     15,
				InitialLookbackHours: 24,
				IncludeBotMessages:   true,
			},
		},
		{
			name: "enabled with custom overrides and trimmed exclusions",
			yaml: covenDarkBaseConfig + `
relationship_extraction:
  enabled: true
  interval_minutes: 30
  max_messages_per_run: 200
  max_threads_per_run: 20
  initial_lookback_hours: 48
  include_bot_messages: false
  excluded_channel_ids: ['  111 ', '   ', '222']
  excluded_author_ids: [' 333 ', '']
`,
			want: RelationshipExtractionConfig{
				Enabled:              true,
				IntervalMinutes:      30,
				MaxMessagesPerRun:    200,
				MaxThreadsPerRun:     20,
				InitialLookbackHours: 48,
				IncludeBotMessages:   false,
				ExcludedChannelIDs:   []string{"111", "222"},
				ExcludedAuthorIDs:    []string{"333"},
			},
		},
		{
			name: "malformed field returns yaml error",
			yaml: covenDarkBaseConfig + `
relationship_extraction:
  enabled: true
  interval_minutes: 'not-a-number'
`,
			wantErr: "config: failed to parse YAML from ",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := covenLoadConfig(t, tc.yaml, "", covenTestDSN, nil)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, cfg.RelationshipExtraction)
		})
	}
}

func TestNormalizeStack(t *testing.T) {
	tests := []struct {
		name  string
		stack string
		want  string
	}{
		{name: "empty defaults to aerial", stack: "", want: "aerial"},
		{name: "whitespace defaults to aerial", stack: "   ", want: "aerial"},
		{name: "keeps explicit stack", stack: "canary", want: "canary"},
		{name: "trims padding", stack: "  aerial  ", want: "aerial"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, NormalizeStack(tc.stack), "NormalizeStack(%q)", tc.stack)
		})
	}
}

// mapEnv returns a getenv backed by m so loaders never read the process env.
func mapEnv(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestResolveConfigPath(t *testing.T) {
	oldLocal := localConfigPath
	defer func() {
		localConfigPath = oldLocal
	}()
	tmpDir := t.TempDir()
	existingLocal := filepath.Join(tmpDir, "local.yaml")
	require.NoError(t, os.WriteFile(existingLocal, []byte("port: '4015'\n"), 0o644), "write file")
	missingLocal := filepath.Join(tmpDir, "nonexistent.yaml")

	tests := []struct {
		name      string
		localPath string
		envPath   string
		fallback  string
		want      string
	}{
		{
			name:      "EnvConfigPathSet",
			localPath: missingLocal,
			envPath:   "/custom/path.yaml",
			fallback:  "/default/path.yaml",
			want:      "/custom/path.yaml",
		},
		{
			name:      "LocalConfigFileExists",
			localPath: existingLocal,
			fallback:  "/default/path.yaml",
			want:      existingLocal,
		},
		{
			name:      "LocalConfigPrecedesDefaultConfigPath",
			localPath: existingLocal,
			fallback:  DefaultConfigPath,
			want:      existingLocal,
		},
		{
			name:      "FallbackUsed",
			localPath: missingLocal,
			fallback:  "/default/path.yaml",
			want:      "/default/path.yaml",
		},
		{
			name:      "EmptyFallbackUsesDefaultConfigPath",
			localPath: missingLocal,
			fallback:  "",
			want:      DefaultConfigPath,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			localConfigPath = tc.localPath
			t.Setenv("CONFIG_PATH", tc.envPath)
			assert.Equal(t, tc.want, ResolveConfigPath(tc.fallback), "ResolveConfigPath()")
		})
	}
}

func TestScopedThreadKey(t *testing.T) {
	tests := []struct {
		name     string
		stack    string
		threadID string
		want     string
	}{
		{name: "explicit stack scopes key", stack: "canary", threadID: "th-1", want: "canary/th-1"},
		{name: "empty stack defaults to aerial", stack: "", threadID: "th-1", want: "aerial/th-1"},
		{name: "whitespace stack defaults to aerial", stack: "  ", threadID: "th-1", want: "aerial/th-1"},
		{name: "trims padding", stack: "  aerial  ", threadID: "  th-1 ", want: "aerial/th-1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, ScopedThreadKey(tc.stack, tc.threadID), "ScopedThreadKey(%q, %q)", tc.stack, tc.threadID)
		})
	}
}

func TestIsPlaceholderConfigRepoOwner(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		owner string
		want  bool
	}{
		{name: "empty", owner: "", want: true},
		{name: "whitespace", owner: "   \t ", want: true},
		{name: "example-user lowercase", owner: "example-user", want: true},
		{name: "example-user mixed case padded", owner: "  Example-User ", want: true},
		{name: "your-github-username lowercase", owner: "your-github-username", want: true},
		{name: "your-github-username uppercase", owner: "YOUR-GITHUB-USERNAME", want: true},
		{name: "valid owner", owner: "example-owner", want: false},
		{name: "valid octocat", owner: "octocat", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, IsPlaceholderConfigRepoOwner(tc.owner))
		})
	}
}

func TestParseScopedThreadKey(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		key        string
		wantAgent  string
		wantThread string
	}{
		{name: "standard scoped key", key: "agent/th-123", wantAgent: "agent", wantThread: "th-123"},
		{name: "unscoped thread key", key: "th-456", wantAgent: "aerial", wantThread: "th-456"},
		{name: "empty key", key: "", wantAgent: "aerial", wantThread: ""},
		{name: "multi slash key", key: "aerial/dev/th-789", wantAgent: "aerial", wantThread: "dev/th-789"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotAgent, gotThread := ParseScopedThreadKey(tc.key)
			require.Equal(t, []string{tc.wantAgent, tc.wantThread}, []string{gotAgent, gotThread}, "ParseScopedThreadKey(%q)", tc.key)
		})
	}
}

func TestLoadConfigFileConfigRepoResolution(t *testing.T) {
	t.Parallel()
	const placeholder = "config_repo_owner: 'example-user'\nconfig_repo_name: ''\n"
	cases := []struct {
		name      string
		rootYAML  string
		extraYAML string
		env       map[string]string
		want      map[string]string
	}{
		{
			name:     "config_repo block wins over coven.yaml",
			rootYAML: "config_repo:\n  owner: root-owner\n  name: root-name\n  github_app_id: '7'\n  github_app_installation_id: '8'\n",
			env:      map[string]string{"AERIAL_CONFIG_REPO_URL": "https://github.com/env-owner/env-name"},
			want:     map[string]string{"ConfigRepoOwner": "root-owner", "ConfigRepoName": "root-name", "GitHubAppID": "7", "GitHubAppInstallationID": "8"},
		},
		{
			name:      "placeholder owner falls through to env URL",
			extraYAML: placeholder,
			env:       map[string]string{"AERIAL_CONFIG_REPO_URL": "https://github.com/env-owner/env-name"},
			want:      map[string]string{"ConfigRepoOwner": "env-owner", "ConfigRepoName": "env-name"},
		},
		{
			name:      "legacy coven.yaml used when config.yaml absent",
			extraYAML: "config_repo_owner: legacy-owner\nconfig_repo_name: legacy-name\ngithub_app_id: '11'\ngithub_app_installation_id: '22'\n",
			want:      map[string]string{"ConfigRepoOwner": "legacy-owner", "ConfigRepoName": "legacy-name", "GitHubAppID": "11", "GitHubAppInstallationID": "22"},
		},
		{
			name:      "root github_app_id beats legacy and env",
			rootYAML:  "github_app_id: '99'\n",
			extraYAML: "github_app_id: '11'\n",
			env:       map[string]string{"GITHUB_APP_ID": "55"},
			want:      map[string]string{"GitHubAppID": "99"},
		},
		{
			name: "env app id used last",
			env:  map[string]string{"GITHUB_APP_ID": "55"},
			want: map[string]string{"GitHubAppID": "55"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			svcDir := filepath.Join(root, "services", "coven")
			require.NoError(t, os.MkdirAll(svcDir, 0o755))
			if tc.rootYAML != "" {
				require.NoError(t, os.WriteFile(filepath.Join(root, "config.yaml"), []byte(tc.rootYAML), 0o644))
			}
			base := strings.ReplaceAll(covenDarkBaseConfig, "config_repo_owner: 'example-owner'\nconfig_repo_name: 'example-config'\n", "")
			path := filepath.Join(svcDir, "coven.yaml")
			require.NoError(t, os.WriteFile(path, []byte(base+tc.extraYAML), 0o644))
			cfg, err := LoadConfigFile(path, covenTestDSN, mapEnv(tc.env))
			require.NoError(t, err)
			covenAssertFields(t, cfg, tc.want)
		})
	}
}

func TestLoadConfigFileConfigRepoMalformedRoot(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	svcDir := filepath.Join(root, "services", "coven")
	require.NoError(t, os.MkdirAll(svcDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "config.yaml"), []byte("config_repo: [\n"), 0o644))
	path := filepath.Join(svcDir, "coven.yaml")
	require.NoError(t, os.WriteFile(path, []byte(covenDarkBaseConfig), 0o644))
	_, err := LoadConfigFile(path, covenTestDSN, mapEnv(nil))
	require.ErrorContains(t, err, "resolve config repo")
}
