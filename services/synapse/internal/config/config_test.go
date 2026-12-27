package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/hermetictest"
	"github.com/azylman/aerial/pkg/k8sauth"
)

// TestMain runs the package under the hermetic leak and env checks.
func TestMain(m *testing.M) {
	hermetictest.Main(m)
}

// synapseConfigKeysToClear lists every env key buildConfig reads (besides
// CONFIG_PATH and per-bot token keys), so a poisoned pod env cannot leak in.
var synapseConfigKeysToClear = []string{
	"PORT", "KUBERNETES_SERVICE_HOST", "KUBERNETES_SERVICE_PORT", "GITHUB_PAT", "GITHUB_WEBHOOK_SECRET",
	"DISCORD_TOKEN", "ERI_URL", "NATS_URL", "K8S_AUTH_ENABLED", "AUTH_ENABLED",
	"GITHUB_APP_ID", "GITHUB_APP_INSTALLATION_ID", "AERIAL_CONFIG_REPO_URL",
}

const loadDefaultEriURL = "http://127.0.0.1:8088"

// loadConfigFiles writes the row's synapse.yaml (zero bytes when empty) into
// a temp dir, clears the env, sets CONFIG_PATH to it and then applies env
// (which may blank CONFIG_PATH). It returns the dir.
func loadConfigFiles(t *testing.T, local string, env map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "synapse.yaml"), []byte(local), 0o644), "WriteFile(synapse.yaml)")
	for _, k := range synapseConfigKeysToClear {
		t.Setenv(k, "")
	}
	t.Setenv("CONFIG_PATH", filepath.Join(dir, "synapse.yaml"))
	for k, v := range env {
		t.Setenv(k, v)
	}
	return dir
}

// loadWant overlays the non-zero fields of overlay onto the config an empty
// file and empty env resolve to.
func loadWant(overlay Config) Config {
	return withField(Config{
		Port: "4020", GitHubAPIURL: "https://api.github.com", GitHubCredential: "app",
		BrainURL: loadDefaultEriURL, EriURL: loadDefaultEriURL, NATSURL: "nats://nats.aerial:4222",
		RestatePRService: "PRObject", RestateRepoService: "RepoObject", Bots: map[string]BotConfig{},
	}, overlay)
}

// loadBot builds a one-bot Bots map.
func loadBot(id, tokenEnv, token, eriURL string, owner bool) map[string]BotConfig {
	return map[string]BotConfig{id: {TokenEnv: tokenEnv, DiscordToken: token, EriURL: eriURL, DefaultOwner: owner}}
}

func TestLoadConfig(t *testing.T) {
	const brainURL, restateURL = "http://brain.example:8088", "http://restate.example:8080"
	const aerialBot = "bots:\n  aerial: {}\n"
	alphaEri, betaEri := "http://eri-alpha.example:8088", "http://eri-beta.example:8088"
	tests := []struct {
		name  string
		local string
		env   map[string]string
		want  Config
	}{
		// Environment.
		{name: "empty file and env resolve to defaults", want: loadWant(Config{})},
		{name: "port env", env: map[string]string{"PORT": "9999"}, want: loadWant(Config{Port: "9999"})},
		{name: "in-cluster kube host and port", env: map[string]string{"KUBERNETES_SERVICE_HOST": "192.0.2.1", "KUBERNETES_SERVICE_PORT": "443"}, want: loadWant(Config{K8sAuthConfig: k8sauth.Config{APIServerURL: "https://192.0.2.1:443"}})},
		{name: "github envs", env: map[string]string{"GITHUB_PAT": "pat123", "GITHUB_WEBHOOK_SECRET": " hook-key "}, want: loadWant(Config{GitHubToken: "pat123", GitHubWebhookSecret: "hook-key"})},
		{name: "discord token env fills the aerial bot", local: aerialBot, env: map[string]string{"DISCORD_TOKEN": "bot-token"}, want: loadWant(Config{Bots: loadBot("aerial", "DISCORD_TOKEN", "bot-token", loadDefaultEriURL, true)})},
		{name: "eri url env is the bot default", local: aerialBot, env: map[string]string{"ERI_URL": alphaEri + "/"}, want: loadWant(Config{BrainURL: alphaEri, EriURL: alphaEri, Bots: loadBot("aerial", "DISCORD_TOKEN", "", alphaEri, true)})},
		{name: "nats url env", env: map[string]string{"NATS_URL": "nats://nats.example:4222"}, want: loadWant(Config{NATSURL: "nats://nats.example:4222"})},
		// File resolution.
		{name: "yaml port and eri url", local: "port: \"4099\"\neri_url: \"" + brainURL + "\"\n", want: loadWant(Config{Port: "4099", BrainURL: brainURL, EriURL: brainURL})},
		{name: "env overrides yaml", local: "port: \"4099\"\neri_url: \"" + brainURL + "\"\n", env: map[string]string{"PORT": "5000"}, want: loadWant(Config{Port: "5000", BrainURL: brainURL, EriURL: brainURL})},
		{name: "stale flux_receiver_url key is ignored", local: "port: \"4099\"\nflux_receiver_url: \"http://flux.example:8080/hook/\"\n", want: loadWant(Config{Port: "4099"})},
		{name: "empty config path keeps defaults", env: map[string]string{"CONFIG_PATH": ""}, want: loadWant(Config{})},
		{name: "invalid yaml keeps defaults", local: "invalid: [yaml", want: loadWant(Config{})},
		{name: "type-mismatched yaml keeps decoded fields", local: "port: \"4099\"\nbots: [\"not-a-map\"]\n", want: loadWant(Config{Port: "4099"})},
		// GitHub settings.
		{name: "minimal yaml keeps app credential and empty app ids", local: "port: \"4020\"\n", want: loadWant(Config{})},
		{name: "github_credential pat is trimmed and lowercased", local: "github_credential: \" PAT \"\n", want: loadWant(Config{GitHubCredential: "pat"})},
		{name: "github_credential app", local: "github_credential: app\n", want: loadWant(Config{})},
		{name: "invalid github_credential falls back to app", local: "github_credential: token\n", want: loadWant(Config{})},
		{name: "github app ids from yaml", local: "github_app_id: 1111\ngithub_app_installation_id: \" 2222 \"\n", want: loadWant(Config{GitHubAppID: "1111", GitHubAppInstallationID: "2222"})},
		{name: "non-integer github app id passes through", local: "github_app_id: not-a-number\n", want: loadWant(Config{GitHubAppID: "not-a-number"})},
		// System channel, authors and collaborator alerts.
		{name: "system_channel_id from yaml", local: "system_channel_id: \" 112233445566778899 \"\n", want: loadWant(Config{SystemChannelID: "112233445566778899"})},
		{name: "auto_update_pr_authors from yaml", local: "auto_update_pr_authors:\n  - \"author-a\"\n  - \" author-b \"\n  - \"author-a\"\n", want: loadWant(Config{AutoUpdatePRAuthors: []string{"author-a", "author-b"}})},
		{
			name:  "collaborator_ci_alerts from yaml qualified by github_owner",
			local: "github_owner: \" acme \"\ncollaborator_ci_alerts:\n  - repo: \"mirrormere\"\n    channel_id: \"123456789012345678\"\n    authors:\n      Collaborator-User: \"<@111222>\"\n",
			want:  loadWant(Config{GitHubOwner: "acme", CollaboratorCIAlerts: []CollaboratorCIAlertRule{{Repo: "acme/mirrormere", ChannelID: "123456789012345678", Authors: map[string]string{"collaborator-user": "<@111222>"}}}}),
		},
		// Bots.
		{
			name:  "bots map with custom token env and per-bot eri url",
			local: "bots:\n  aerial:\n    token_env: \"CUSTOM_DISCORD_TOKEN\"\n    eri_url: \"" + alphaEri + "/\"\n    default_owner: true\n  agent-alpha:\n    eri_url: \"" + betaEri + "\"\n",
			env:   map[string]string{"CUSTOM_DISCORD_TOKEN": "tok-aerial", "DISCORD_TOKEN_AGENT_ALPHA": "tok-alpha"},
			want: loadWant(Config{Bots: map[string]BotConfig{
				"aerial":      {TokenEnv: "CUSTOM_DISCORD_TOKEN", DiscordToken: "tok-aerial", EriURL: alphaEri, DefaultOwner: true},
				"agent-alpha": {TokenEnv: "DISCORD_TOKEN_AGENT_ALPHA", DiscordToken: "tok-alpha", EriURL: betaEri},
			}}),
		},
		{
			name:  "lone non-aerial bot defaults token env and becomes default owner",
			local: "bots:\n  Agent-Beta: {}\n",
			env:   map[string]string{"DISCORD_TOKEN_AGENT_BETA": "tok-beta", "DISCORD_TOKEN": "tok-aerial"},
			want:  loadWant(Config{Bots: loadBot("agent-beta", "DISCORD_TOKEN_AGENT_BETA", "tok-beta", loadDefaultEriURL, true)}),
		},
		{
			name:  "blank bot key is dropped and the lone aerial bot owns default",
			local: "bots:\n  \"\":\n    eri_url: \"http://ignore.example\"\n  aerial: {}\n",
			env:   map[string]string{"DISCORD_TOKEN": "token-for-aerial"},
			want:  loadWant(Config{Bots: loadBot("aerial", "DISCORD_TOKEN", "token-for-aerial", loadDefaultEriURL, true)}),
		},
		{
			name:  "two unmarked bots stay unmarked",
			local: "bots:\n  agent-alpha: {}\n  aerial: {}\n",
			env:   map[string]string{"DISCORD_TOKEN": "tok-aerial"},
			want: loadWant(Config{Bots: map[string]BotConfig{
				"agent-alpha": {TokenEnv: "DISCORD_TOKEN_AGENT_ALPHA", EriURL: loadDefaultEriURL},
				"aerial":      {TokenEnv: "DISCORD_TOKEN", DiscordToken: "tok-aerial", EriURL: loadDefaultEriURL},
			}}),
		},
		// Kubernetes auth.
		{name: "K8S_AUTH_ENABLED 1 enables yaml k8s_auth", local: "k8s_auth:\n  api_server_url: \"https://k8s.example\"\n", env: map[string]string{"K8S_AUTH_ENABLED": "1"}, want: loadWant(Config{K8sAuthEnabled: true, K8sAuthConfig: k8sauth.Config{Enabled: true, APIServerURL: "https://k8s.example"}})},
		{name: "invalid K8S_AUTH_ENABLED keeps yaml value", local: "k8s_auth_enabled: true\nk8s_auth:\n  api_server_url: \"https://k8s.example\"\n", env: map[string]string{"K8S_AUTH_ENABLED": "yes"}, want: loadWant(Config{K8sAuthEnabled: true, K8sAuthConfig: k8sauth.Config{Enabled: true, APIServerURL: "https://k8s.example"}})},
		{name: "K8S_AUTH_ENABLED false overrides yaml true", local: "k8s_auth_enabled: true\n", env: map[string]string{"K8S_AUTH_ENABLED": "false"}, want: loadWant(Config{})},
		{name: "AUTH_ENABLED env is not read", local: "port: \"4020\"\n", env: map[string]string{"AUTH_ENABLED": "true"}, want: loadWant(Config{})},
		// Restate ingress.
		{name: "restate url and services from yaml", local: "restate_url: \"" + restateURL + "/\"\nrestate_pr_service: \"PRObject\"\nrestate_repo_service: \"RepoObject\"\n", want: loadWant(Config{RestateURL: restateURL})},
		{name: "custom restate service names preserved", local: "restate_url: \"" + restateURL + "\"\nrestate_pr_service: \"PRObject-green\"\nrestate_repo_service: \"RepoObject-green\"\n", want: loadWant(Config{RestateURL: restateURL, RestatePRService: "PRObject-green", RestateRepoService: "RepoObject-green"})},
		{name: "blank restate service names use defaults", local: "restate_url: \"" + restateURL + "\"\nrestate_pr_service: \"   \"\nrestate_repo_service: \"\"\n", want: loadWant(Config{RestateURL: restateURL})},
		{name: "RESTATE_URL env never injects the endpoint", local: "port: \"4020\"\n", env: map[string]string{"RESTATE_URL": "http://evil.example:8080"}, want: loadWant(Config{})},
		{name: "non-default agent still targets the single services", local: "restate_url: \"" + restateURL + "\"\nbots:\n  agent-alpha: {}\n", want: loadWant(Config{RestateURL: restateURL, Bots: loadBot("agent-alpha", "DISCORD_TOKEN_AGENT_ALPHA", "", loadDefaultEriURL, true)})},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			loadConfigFiles(t, tc.local, tc.env)
			assert.Equal(t, tc.want, LoadConfigFromEnv(), "LoadConfigFromEnv() =\n")
		})
	}
}

func withField(base, overlay Config) Config {
	dst := reflect.ValueOf(&base).Elem()
	src := reflect.ValueOf(overlay)
	for i := range src.NumField() {
		if !src.Field(i).IsZero() {
			dst.Field(i).Set(src.Field(i))
		}
	}
	return base
}

var restartBase = Config{
	Port: "4020", BrainURL: "http://eri:8080", EriURL: "http://eri:8080",
	SystemChannelID: "111", AutoUpdatePRAuthors: []string{"a"},
	RestateURL: "http://restate.example:8080", RestatePRService: "PRObject", RestateRepoService: "RepoObject",
	Bots: map[string]BotConfig{"aerial": {DiscordToken: "tok", EriURL: "http://eri:8080", DefaultOwner: true}},
}

// restartNext returns restartBase with overlay's non-zero fields applied.
func restartNext(overlay Config) *Config {
	next := withField(restartBase, overlay)
	return &next
}

func TestRestartRequired(t *testing.T) {
	t.Parallel()
	aerialBot := restartBase.Bots["aerial"]
	alerts := []CollaboratorCIAlertRule{{Repo: "acme/aerial", ChannelID: "111", Authors: map[string]string{"dev": "<@1>"}}}
	tests := []struct {
		name      string
		old, next *Config
		want      bool
	}{
		{"nil old config", nil, &restartBase, true},
		{"nil next config", &restartBase, nil, true},
		{"identical config", &restartBase, restartNext(Config{}), false},
		{"system channel changes live", &restartBase, restartNext(Config{SystemChannelID: "222"}), false},
		{"auto-update authors change live", &restartBase, restartNext(Config{AutoUpdatePRAuthors: []string{"b"}}), false},
		{"collaborator alerts change live", &restartBase, restartNext(Config{CollaboratorCIAlerts: alerts}), false},
		{"port requires restart", &restartBase, restartNext(Config{Port: "4021"}), true},
		{"eri url requires restart", &restartBase, restartNext(Config{BrainURL: "http://eri2:8080", EriURL: "http://eri2:8080"}), true},
		{"nats url requires restart", &restartBase, restartNext(Config{NATSURL: "nats://nats2:4222"}), true},
		{"restate url requires restart", &restartBase, restartNext(Config{RestateURL: "http://restate2.example:8080"}), true},
		{"restate pr service requires restart", &restartBase, restartNext(Config{RestatePRService: "PRObject-green"}), true},
		{"restate repo service requires restart", &restartBase, restartNext(Config{RestateRepoService: "RepoObject-green"}), true},
		{"github owner requires restart", &restartBase, restartNext(Config{GitHubOwner: "acme"}), true},
		{"github app id requires restart", &restartBase, restartNext(Config{GitHubAppID: "1111"}), true},
		{"github app installation id requires restart", &restartBase, restartNext(Config{GitHubAppInstallationID: "2222"}), true},
		{"k8s auth enabled requires restart", &restartBase, restartNext(Config{K8sAuthEnabled: true}), true},
		{"bots count mismatch requires restart", &restartBase, restartNext(Config{Bots: map[string]BotConfig{"aerial": aerialBot, "agent-alpha": {DefaultOwner: true}}}), true},
		{"bot token change requires restart", &restartBase, restartNext(Config{Bots: map[string]BotConfig{"aerial": {DiscordToken: "tok2", EriURL: "http://eri:8080", DefaultOwner: true}}}), true},
		{"bot default owner change requires restart", &restartBase, restartNext(Config{Bots: map[string]BotConfig{"aerial": {DiscordToken: "tok", EriURL: "http://eri:8080"}}}), true},
		{"bots key mismatch requires restart", &restartBase, restartNext(Config{Bots: map[string]BotConfig{"agent-alpha": aerialBot}}), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, RestartRequired(tc.old, tc.next), "RestartRequired()")
		})
	}
}

func TestLoadConfigFromEnvStrict(t *testing.T) {
	const restateLine = "restate_url: \"http://restate.example:8080\"\n"
	const validBase = restateLine + "bots:\n  aerial: {}\n"
	tests := []struct {
		name         string
		local        string
		env          map[string]string
		wantPort     string
		wantURL      string
		wantErr      string
		wantSentinel error
	}{
		{name: "valid yaml loads like LoadConfig", local: "port: \"5050\"\n" + validBase, wantPort: "5050", wantURL: "http://restate.example:8080"},
		{name: "pat credential accepted", local: validBase + "github_credential: \" PAT \"\n", wantPort: "4020", wantURL: "http://restate.example:8080"},
		{name: "missing restate url is rejected", local: "port: \"4020\"\nbots:\n  aerial: {}\n", wantErr: "restate_url is required", wantSentinel: ErrRestateURLRequired},
		{name: "blank restate url is rejected", local: "restate_url: \"   \"\nbots:\n  aerial: {}\n", wantErr: "restate_url is required", wantSentinel: ErrRestateURLRequired},
		{name: "RESTATE_URL env never injects the endpoint", local: "port: \"4020\"\n", env: map[string]string{"RESTATE_URL": "http://evil.example:8080"}, wantErr: "restate_url is required", wantSentinel: ErrRestateURLRequired},
		{name: "zero-byte local file requires restate url", wantErr: "restate_url is required", wantSentinel: ErrRestateURLRequired},
		{name: "missing bots block is rejected", local: restateLine, wantErr: "synapse.yaml must define at least one bot under bots:", wantSentinel: ErrBotsRequired},
		{name: "empty bots map is rejected", local: restateLine + "bots: {}\n", wantErr: "synapse.yaml must define at least one bot under bots:", wantSentinel: ErrBotsRequired},
		{name: "bots with only a blank key is rejected", local: restateLine + "bots:\n  \"  \": {}\n", wantErr: "synapse.yaml must define at least one bot under bots:", wantSentinel: ErrBotsRequired},
		{name: "invalid github_credential rejected", local: validBase + "github_credential: token\n", wantErr: `github_credential "token" is not app or pat`},
		{name: "invalid yaml rejected", local: "invalid: [yaml", wantErr: "failed to parse yaml config at DIR/synapse.yaml: yaml: line 1: did not find expected ',' or ']'"},
		{name: "type-mismatched yaml rejected", local: restateLine + "bots: [\"not-a-map\"]\n", wantErr: "failed to parse yaml config at DIR/synapse.yaml: yaml: unmarshal errors:\n  line 2: cannot unmarshal !!seq into map[string]config.BotConfig"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := loadConfigFiles(t, tc.local, tc.env)
			got, err := LoadConfigFromEnvStrict()
			gotErr := ""
			if err != nil {
				gotErr = strings.ReplaceAll(err.Error(), dir, "DIR")
			}
			require.Equal(t, tc.wantErr, gotErr, "LoadConfigFromEnvStrict() err")
			if tc.wantSentinel != nil {
				require.ErrorIs(t, err, tc.wantSentinel, "LoadConfigFromEnvStrict() sentinel")
			}
			var gotPort, gotURL string
			if got != nil {
				gotPort, gotURL = got.Port, got.RestateURL
				assert.Equal(t, LoadConfigFromEnv(), *got, "LoadConfigFromEnvStrict()")
			}
			assert.Equal(t, tc.wantPort, gotPort, "Port")
			assert.Equal(t, tc.wantURL, gotURL, "RestateURL")
		})
	}
}

func TestOwnsDefault(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		cfg  *Config
		want bool
	}{
		{name: "nil config", cfg: nil, want: false},
		{name: "no bots", cfg: &Config{}, want: false},
		{name: "marked bot", cfg: &Config{Bots: map[string]BotConfig{"aerial": {}, "agent-alpha": {DefaultOwner: true}}}, want: true},
		{name: "no marked bot", cfg: &Config{Bots: map[string]BotConfig{"aerial": {}, "agent-alpha": {}}}, want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, tc.cfg.OwnsDefault(), "cfg.OwnsDefault()")
		})
	}
}

func TestDefaultOwnerAgent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		cfg  *Config
		want string
	}{
		{
			name: "nil config returns aerial",
			cfg:  nil,
			want: "aerial",
		},
		{
			name: "empty bots returns aerial",
			cfg:  &Config{Bots: nil},
			want: "aerial",
		},
		{
			name: "explicit default owner found",
			cfg: &Config{
				Bots: map[string]BotConfig{
					"aerial":      {DefaultOwner: false},
					"agent-alpha": {DefaultOwner: true},
				},
			},
			want: "agent-alpha",
		},
		{
			name: "no explicit default owner falls back to aerial",
			cfg: &Config{
				Bots: map[string]BotConfig{
					"aerial":      {DefaultOwner: false},
					"agent-alpha": {DefaultOwner: false},
				},
			},
			want: "aerial",
		},
		{
			name: "no explicit default owner without aerial falls back to first sorted",
			cfg: &Config{
				Bots: map[string]BotConfig{
					"agent-beta":  {DefaultOwner: false},
					"agent-alpha": {DefaultOwner: false},
				},
			},
			want: "agent-alpha",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, tc.cfg.DefaultOwnerAgent(), "cfg.DefaultOwnerAgent()")
		})
	}
}

func TestNormalizeCollaboratorCIAlerts(t *testing.T) {
	t.Parallel()

	paddedAuthor := " Collaborator-User "

	tests := []struct {
		name  string
		owner string
		rules []CollaboratorCIAlertRule
		want  []CollaboratorCIAlertRule
	}{
		{
			name:  "nil input returns nil",
			rules: nil,
			want:  nil,
		},
		{
			name:  "empty input returns nil",
			rules: []CollaboratorCIAlertRule{},
			want:  nil,
		},
		{
			name: "drops rules with invalid channel id or empty repo",
			rules: []CollaboratorCIAlertRule{
				{Repo: "", ChannelID: "123456789012345678", Authors: map[string]string{"user": "<@1>"}},
				{Repo: "aerial", ChannelID: "invalid-id", Authors: map[string]string{"user": "<@1>"}},
				{Repo: "aerial", ChannelID: "123456789012345678", Authors: map[string]string{"": "<@1>", "user": "  "}},
			},
			want: nil,
		},
		{
			name:  "normalizes valid rules and lowercases author logins",
			owner: "acme",
			rules: []CollaboratorCIAlertRule{
				{
					Repo:      " mirrormere ",
					ChannelID: "123456789012345678",
					Authors: map[string]string{
						paddedAuthor: " <@111222> ",
						"":           "<@222333>",
					},
				},
			},
			want: []CollaboratorCIAlertRule{
				{
					Repo:      "acme/mirrormere",
					ChannelID: "123456789012345678",
					Authors: map[string]string{
						"collaborator-user": "<@111222>",
					},
				},
			},
		},
		{
			name:  "qualified rule repo keeps its owner",
			owner: "acme",
			rules: []CollaboratorCIAlertRule{{Repo: "x/y", ChannelID: "123456789012345678", Authors: map[string]string{"user": "<@1>"}}},
			want:  []CollaboratorCIAlertRule{{Repo: "x/y", ChannelID: "123456789012345678", Authors: map[string]string{"user": "<@1>"}}},
		},
		{
			name:  "empty owner keeps bare rule repo",
			rules: []CollaboratorCIAlertRule{{Repo: "aerial", ChannelID: "123456789012345678", Authors: map[string]string{"user": "<@1>"}}},
			want:  []CollaboratorCIAlertRule{{Repo: "aerial", ChannelID: "123456789012345678", Authors: map[string]string{"user": "<@1>"}}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := NormalizeCollaboratorCIAlerts(tc.owner, tc.rules)
			assert.Equal(t, tc.want, got, "NormalizeCollaboratorCIAlerts()")
		})
	}
}

func TestLookupCollaboratorCIAlert(t *testing.T) {
	t.Parallel()

	rules := []CollaboratorCIAlertRule{
		{
			Repo:      "acme/mirrormere",
			ChannelID: "123456789012345678",
			Authors: map[string]string{
				"collaborator-user": "<@111222>",
			},
		},
	}
	cfg := Config{GitHubOwner: "acme", CollaboratorCIAlerts: rules}

	tests := []struct {
		name          string
		cfg           *Config
		repo          string
		author        string
		wantChannelID string
		wantMention   string
		wantOk        bool
	}{
		{
			name:          "matching repo and case-insensitive author returns alert info",
			cfg:           &cfg,
			repo:          "mirrormere",
			author:        "Collaborator-User",
			wantChannelID: "123456789012345678",
			wantMention:   "<@111222>",
			wantOk:        true,
		},
		{
			name:   "unconfigured author returns false",
			cfg:    &cfg,
			repo:   "mirrormere",
			author: "someone-else",
			wantOk: false,
		},
		{
			name:   "unconfigured repo returns false",
			cfg:    &cfg,
			repo:   "aerial",
			author: "collaborator-user",
			wantOk: false,
		},
		{
			name:   "nil config returns false",
			cfg:    nil,
			repo:   "mirrormere",
			author: "collaborator-user",
			wantOk: false,
		},
		{
			name:   "empty repo returns false",
			cfg:    &cfg,
			repo:   "",
			author: "collaborator-user",
			wantOk: false,
		},
		{
			name:   "empty author returns false",
			cfg:    &cfg,
			repo:   "mirrormere",
			author: "",
			wantOk: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			channelID, mention, ok := LookupCollaboratorCIAlert(tc.cfg, tc.repo, tc.author)
			assert.Equal(t, tc.wantOk, ok, "LookupCollaboratorCIAlert(%q, %q) ok", tc.repo, tc.author)
			assert.Equal(t, tc.wantChannelID, channelID, "LookupCollaboratorCIAlert(%q, %q) channelID", tc.repo, tc.author)
			assert.Equal(t, tc.wantMention, mention, "LookupCollaboratorCIAlert(%q, %q) mention", tc.repo, tc.author)
		})
	}

	assert.True(t, HasCollaboratorCIAlertsForRepo(&cfg, "mirrormere"), "expected HasCollaboratorCIAlertsForRepo(mirrormere) to be true")
	assert.False(t, HasCollaboratorCIAlertsForRepo(&cfg, "aerial"), "expected HasCollaboratorCIAlertsForRepo(aerial) to be false")
	assert.False(t, HasCollaboratorCIAlertsForRepo(&cfg, ""), "expected HasCollaboratorCIAlertsForRepo with empty repo to be false")
	cfgNoAlerts := Config{}
	assert.False(t, HasCollaboratorCIAlertsForRepo(&cfgNoAlerts, "mirrormere"), "expected false for cfgNoAlerts HasCollaboratorCIAlertsForRepo")
	_, _, ok := LookupCollaboratorCIAlert(&cfgNoAlerts, "mirrormere", "collaborator-user")
	assert.False(t, ok, "expected false for cfgNoAlerts LookupCollaboratorCIAlert")
	assert.False(t, HasCollaboratorCIAlertsForRepo(nil, "mirrormere"), "expected HasCollaboratorCIAlertsForRepo on nil config to be false")
}

func TestNormalizeGitHubCredential(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		raw    string
		want   string
		wantOK bool
	}{
		{name: "empty selects app", raw: "", want: "app", wantOK: true},
		{name: "whitespace selects app", raw: "   ", want: "app", wantOK: true},
		{name: "app", raw: "app", want: "app", wantOK: true},
		{name: "upper pat", raw: " PAT ", want: "pat", wantOK: true},
		{name: "unknown value", raw: "Token", want: "token", wantOK: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := NormalizeGitHubCredential(tc.raw)
			assert.Equal(t, tc.want, got, "NormalizeGitHubCredential(%q)", tc.raw)
			assert.Equal(t, tc.wantOK, ok, "NormalizeGitHubCredential(%q) ok", tc.raw)
		})
	}
}

func TestIsChannelAllowed(t *testing.T) {
	t.Parallel()
	modes := map[string]string{
		"111222":     "all",
		"ignored-ch": "ignore",
		"off-ch":     "disabled",
		"dev-ch":     "mention",
		"default":    "ignore",
	}
	tests := []struct {
		name            string
		channelModes    map[string]string
		systemChannelID string
		channelID       string
		channelName     string
		want            bool
	}{
		{name: "system channel always allowed even under default ignore", channelModes: modes, systemChannelID: "999888", channelID: "999888", channelName: "ignored-ch", want: true},
		{name: "system channel whitespace trimmed", channelModes: modes, systemChannelID: " 999888 ", channelID: "999888", want: true},
		{name: "empty channel modes fails open", channelModes: nil, channelID: "555", channelName: "anything", want: true},
		{name: "matched by channel ID takes precedence over ignored name", channelModes: modes, channelID: "111222", channelName: "ignored-ch", want: true},
		{name: "matched by channel name ignore", channelModes: modes, channelID: "333", channelName: "#Ignored-Ch", want: false},
		{name: "matched by channel name disabled", channelModes: modes, channelID: "333", channelName: "OFF-CH", want: false},
		{name: "matched by channel name allowed", channelModes: modes, channelID: "333", channelName: "#dev-ch", want: true},
		{name: "falls back to default ignore", channelModes: modes, channelID: "444", channelName: "unknown", want: false},
		{name: "falls back to default allow when default is mention", channelModes: map[string]string{"default": "mention"}, channelID: "444", channelName: "unknown", want: true},
		{name: "no match and no default allows", channelModes: map[string]string{"ignored-ch": "ignore"}, channelID: "444", channelName: "unknown", want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := IsChannelAllowed(tc.channelModes, tc.systemChannelID, tc.channelID, tc.channelName)
			assert.Equal(t, tc.want, got, "IsChannelAllowed()")
		})
	}
}

func TestLoadConfig_ChannelModes(t *testing.T) {
	t.Parallel()
	const baseSynapse = "restate_url: \"http://restate.example:8080\"\nbots:\n  aerial: {}\n"

	t.Run("loads sibling config.yaml channels map", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		synapseDir := filepath.Join(root, "services", "synapse")
		require.NoError(t, os.MkdirAll(synapseDir, 0o755))
		synapsePath := filepath.Join(synapseDir, "synapse.yaml")
		require.NoError(t, os.WriteFile(synapsePath, []byte(baseSynapse), 0o644))
		configYAML := "channels:\n  \"#Aerial-Dev\":\n    mode: \" ALL \"\n  \"123456\":\n    mode: \"Ignore\"\n  default:\n    mode: \"disabled\"\n"
		require.NoError(t, os.WriteFile(filepath.Join(root, "config.yaml"), []byte(configYAML), 0o644))

		wantModes := map[string]string{
			"aerial-dev": "all",
			"123456":     "ignore",
			"default":    "disabled",
		}
		cfg := LoadConfig(synapsePath)
		assert.Equal(t, wantModes, cfg.ChannelModes)

		strictCfg, err := LoadConfigStrict(synapsePath)
		require.NoError(t, err)
		assert.Equal(t, wantModes, strictCfg.ChannelModes)
	})

	t.Run("missing implicit sibling config.yaml leaves ChannelModes nil", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		synapseDir := filepath.Join(root, "services", "synapse")
		require.NoError(t, os.MkdirAll(synapseDir, 0o755))
		synapsePath := filepath.Join(synapseDir, "synapse.yaml")
		require.NoError(t, os.WriteFile(synapsePath, []byte(baseSynapse), 0o644))

		cfg := LoadConfig(synapsePath)
		assert.Nil(t, cfg.ChannelModes)

		strictCfg, err := LoadConfigStrict(synapsePath)
		require.NoError(t, err)
		assert.Nil(t, strictCfg.ChannelModes)
	})

	t.Run("explicit channels_config_path overrides sibling config.yaml", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		customPath := filepath.Join(root, "custom-channels.yaml")
		require.NoError(t, os.WriteFile(customPath, []byte("channels:\n  \"#Allowed\":\n    mode: mention\n"), 0o644))
		synapsePath := filepath.Join(root, "synapse.yaml")
		require.NoError(t, os.WriteFile(synapsePath, []byte(baseSynapse+"channels_config_path: \""+customPath+"\"\n"), 0o644))

		strictCfg, err := LoadConfigStrict(synapsePath)
		require.NoError(t, err)
		assert.Equal(t, map[string]string{"allowed": "mention"}, strictCfg.ChannelModes)
	})

	t.Run("missing explicit channels_config_path errors in strict mode", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		synapsePath := filepath.Join(root, "synapse.yaml")
		missingPath := filepath.Join(root, "missing.yaml")
		require.NoError(t, os.WriteFile(synapsePath, []byte(baseSynapse+"channels_config_path: \""+missingPath+"\"\n"), 0o644))

		_, err := LoadConfigStrict(synapsePath)
		require.Error(t, err)
	})
}

// writeRootConfig writes <root>/config.yaml and a service yaml at
// <root>/services/synapse/synapse.yaml and returns the service path.
func writeRootConfig(t *testing.T, rootYAML, svcYAML string) string {
	t.Helper()
	root := t.TempDir()
	svcDir := filepath.Join(root, "services", "synapse")
	require.NoError(t, os.MkdirAll(svcDir, 0o755))
	if rootYAML != "" {
		require.NoError(t, os.WriteFile(filepath.Join(root, "config.yaml"), []byte(rootYAML), 0o644))
	}
	svc := filepath.Join(svcDir, "synapse.yaml")
	require.NoError(t, os.WriteFile(svc, []byte(svcYAML), 0o644))
	for _, k := range synapseConfigKeysToClear {
		t.Setenv(k, "")
	}
	return svc
}

func TestLoadConfigRepoResolution(t *testing.T) {
	cases := []struct {
		name, root, svc string
		env             map[string]string
		owner, app, ins string
	}{
		{name: "config_repo wins over legacy", root: "config_repo:\n  owner: canon\n  github_app_id: \"1\"\n  github_app_installation_id: \"2\"\n", svc: "github_owner: legacy\ngithub_app_id: 9\n", owner: "canon", app: "1", ins: "2"},
		{name: "legacy fallback", root: "", svc: "github_owner: legacy\ngithub_app_id: 9\ngithub_app_installation_id: 8\n", owner: "legacy", app: "9", ins: "8"},
		{name: "env fallback with placeholder owner", root: "", svc: "github_owner: example-user\n", env: map[string]string{"GITHUB_APP_ID": "5", "GITHUB_APP_INSTALLATION_ID": "6", "AERIAL_CONFIG_REPO_URL": "https://github.com/envowner/cfg"}, owner: "envowner", app: "5", ins: "6"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := writeRootConfig(t, tc.root, tc.svc)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			cfg := LoadConfig(svc)
			assert.Equal(t, tc.owner, cfg.GitHubOwner)
			assert.Equal(t, tc.app, cfg.GitHubAppID)
			assert.Equal(t, tc.ins, cfg.GitHubAppInstallationID)
		})
	}
}

func TestLoadConfigStrictMalformedRootConfig(t *testing.T) {
	svc := writeRootConfig(t, "config_repo: [\n", "github_owner: legacy\n")
	_, err := LoadConfigStrict(svc)
	require.Error(t, err)

	cfg := LoadConfig(svc)
	assert.Equal(t, "legacy", cfg.GitHubOwner)
}
