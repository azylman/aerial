package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// NewTestConfig returns a hermetic in-memory *Config initialized with DefaultConfigData().
func NewTestConfig(mutators ...func(*ConfigData)) *Config {
	data := DefaultConfigData()
	data.DatabaseURL = ":memory:"
	data.Port = "0"
	data.DiscordToken = ""
	data.APIKey = ""
	data.HarnessAPIKey = ""
	data.GitHubPAT = ""
	data.GeminiHomeDir = filepath.Join(os.TempDir(), "aerial-test-gemini")
	data.DataDir = filepath.Join(os.TempDir(), "aerial-test-data")
	for _, fn := range mutators {
		if fn != nil {
			fn(data)
		}
	}
	return NewFromData(data)
}

func (c *Config) getChannelPolicyRaw(key string) (ChannelPolicy, bool) {
	return getChannelPolicyRaw(c.Current().Channels, key)
}

func writeTempYAML(t *testing.T, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(p, []byte(content), 0o600), "writeTempYAML")
	return p
}

func mapLookup(kv map[string]string) func(string) string {
	return func(k string) string {
		if kv == nil {
			return ""
		}
		return kv[k]
	}
}

type loadConfigIngestionCase struct {
	name              string
	content           string
	envMap            map[string]string
	wantModel         string
	wantTimezone      string
	wantSystemChannel string
	wantEngine        string
	wantCodexBin      string
	wantTx            TranscriptsConfig
}

func assertLoadConfigIngestionCase(t *testing.T, tc loadConfigIngestionCase) {
	t.Helper()
	lookup := mapLookup(tc.envMap)
	p := writeTempYAML(t, tc.content)
	cfg, err := LoadConfigFromLookup(lookup, p)
	require.NoError(t, err, "unexpected error")
	cur := cfg.Current()
	if tc.wantModel != "" {
		assert.Equal(t, tc.wantModel, cur.Model, "Model = %q, want %q", cur.Model, tc.wantModel)
	}
	if tc.wantTimezone != "" {
		assert.Equal(t, tc.wantTimezone, cur.Timezone, "Timezone = %q, want %q", cur.Timezone, tc.wantTimezone)
	}
	if tc.wantSystemChannel != "" {
		assert.Equal(t, tc.wantSystemChannel, cur.SystemChannel, "SystemChannel = %q, want %q", cur.SystemChannel, tc.wantSystemChannel)
	}
	if tc.wantEngine != "" {
		assert.Equal(t, tc.wantEngine, cur.Engine, "Engine = %q, want %q", cur.Engine, tc.wantEngine)
	}
	if tc.wantCodexBin != "" {
		assert.Equal(t, tc.wantCodexBin, cur.CodexBin, "CodexBin = %q, want %q", cur.CodexBin, tc.wantCodexBin)
	}
	assert.Equal(t, tc.wantTx, cur.Transcripts, "Transcripts = %+v, want %+v", cur.Transcripts, tc.wantTx)
}

func loadConfigIngestionCases() []loadConfigIngestionCase {
	return []loadConfigIngestionCase{
		{
			name:              "valid modern yaml",
			content:           "model: \"gemini-1.5-pro\"\ntimezone: \"America/New_York\"\nsystem_channel: \"my-alerts\"\nchannels:\n  default:\n    mode: \"threads\"\nmcp_servers:\n  discord:\n    weather:\n      serverUrl: \"http://weather:8080/mcp\"\n",
			wantModel:         "gemini-1.5-pro",
			wantTimezone:      "America/New_York",
			wantSystemChannel: "my-alerts",
		},
		{
			name:    "env interpolation",
			content: "model: \"${TEST_EXPAND_MODEL}\"\nsystem_channel: \"${TEST_EXPAND_CHAN}\"\nport: \"${TEST_EXPAND_PORT}\"\nchannels:\n  default:\n    mode: \"threads\"\n",
			envMap: map[string]string{
				"TEST_EXPAND_MODEL": "interpolated-gemini-model",
				"TEST_EXPAND_CHAN":  "interpolated-channel",
				"TEST_EXPAND_PORT":  "9090",
			},
			wantModel:         "interpolated-gemini-model",
			wantSystemChannel: "interpolated-channel",
		},
		{
			name:              "bare dollar names survive verbatim",
			content:           "model: \"m-$x-${TEST_EXPAND_MODEL}\"\nsystem_channel: \"$args.offset\"\nchannels:\n  default:\n    mode: \"threads\"\n",
			envMap:            map[string]string{"x": "leaked", "args": "leaked", "TEST_EXPAND_MODEL": "braced"},
			wantModel:         "m-$x-braced",
			wantSystemChannel: "$args.offset",
		},
		{
			name:              "dollar before non-identifier survives verbatim",
			content:           "model: \"a$1-$ -${not-valid}-${unclosed\"\nsystem_channel: \"${}$\"\nchannels:\n  default:\n    mode: \"threads\"\n",
			envMap:            map[string]string{"1": "leaked", "not-valid": "leaked", "unclosed": "leaked"},
			wantModel:         "a$1-$ -${not-valid}-${unclosed",
			wantSystemChannel: "${}$",
		},
		{
			name:              "unset braced var expands to empty",
			content:           "model: \"pre-${TEST_EXPAND_MISSING}-post\"\nsystem_channel: \"x${TEST_EXPAND_MISSING}y\"\nchannels:\n  default:\n    mode: \"threads\"\n",
			wantModel:         "pre--post",
			wantSystemChannel: "xy",
		},
		{
			name:              "legacy and unknown keys unmarshal safely",
			content:           "model: \"gemini-3.7-flash\"\ntimezone: \"America/Los_Angeles\"\nsystem_channel: \"aerial-dev\"\ngit_sync:\n  enabled: true\n  interval: \"30s\"\nclassifier_model: \"gemini-test-deprecated\"\nlow_effort_model: \"gemini-test-lem\"\nchannels:\n  default:\n    mode: \"threads\"\n",
			wantModel:         "gemini-3.7-flash",
			wantTimezone:      "America/Los_Angeles",
			wantSystemChannel: "aerial-dev",
		},
		{
			name:      "hashed default channel normalization",
			content:   "channels:\n  \"#default\":\n    mode: \"channel\"\n",
			wantModel: DefaultConfigData().Model,
		},
		{
			name:      "minimal valid channels config",
			content:   "channels:\n  default:\n    mode: \"threads\"\n",
			wantModel: DefaultConfigData().Model,
		},
		{
			name:      "isolated config",
			content:   "model: \"isolated-model-123\"\nsystem_channel: \"isolated-channel-456\"\nchannels:\n  default:\n    mode: \"threads\"\n",
			wantModel: "isolated-model-123",
		},
		{
			name:      "retired keys ignored",
			content:   "channels:\n  default:\n    mode: \"threads\"\nmcp_config:\n  mcpServers:\n    s2:\n      serverUrl: \"http://s2:2000\"\nollama:\n  base_url: http://ollama:11434\nsystem_prompt: legacy\n",
			wantModel: DefaultConfigData().Model,
		},
		{
			name:      "stray turn_queue key ignored",
			content:   "model: \"gemini-1.5-pro\"\nchannels:\n  default:\n    mode: \"threads\"\nturn_queue: coordinator\n",
			wantModel: "gemini-1.5-pro",
		},
		{
			name:         "codex engine and codex_bin unmarshaling",
			content:      "engine: \"codex\"\ncodex_bin: \"/opt/codex/bin/codex\"\nchannels:\n  default:\n    mode: \"threads\"\n",
			wantEngine:   "codex",
			wantCodexBin: "/opt/codex/bin/codex",
		},
		{
			name:    "transcripts indexer url",
			content: "transcripts:\n  stack: \" stack-b \"\n  indexer_url: \"  http://indexer.internal:4060/  \"\n  max_batch_bytes: 65536\nchannels:\n  default:\n    mode: \"threads\"\n",
			wantTx:  TranscriptsConfig{Stack: "stack-b", IndexerURL: "http://indexer.internal:4060"},
		},
	}
}

type loadConfigURLAndErrorCase struct {
	name                            string
	content                         string
	envMap                          map[string]string
	wantBotID                       string
	wantSynapseURL                  string
	wantVanadisURL                  string
	wantHaroURL                     string
	wantCovenURL                    string
	wantRelationshipExcludeEntities []string
	wantNATSURL                     string
	wantErr                         bool
	errContains                     string
}

func assertLoadConfigURLAndErrorCase(t *testing.T, tc loadConfigURLAndErrorCase) {
	t.Helper()
	lookup := mapLookup(tc.envMap)
	p := writeTempYAML(t, tc.content)
	cfg, err := LoadConfigFromLookup(lookup, p)
	if tc.wantErr {
		require.Error(t, err, "expected error containing %q, got nil", tc.errContains)
		require.ErrorContains(t, err, tc.errContains, "expected error containing %q", tc.errContains)
		return
	}
	require.NoError(t, err, "unexpected error")
	cur := cfg.Current()
	if tc.wantBotID != "" {
		assert.Equal(t, tc.wantBotID, cur.BotID, "BotID = %q, want %q", cur.BotID, tc.wantBotID)
	}
	if tc.wantSynapseURL != "" {
		assert.Equal(t, tc.wantSynapseURL, cur.SynapseURL, "SynapseURL = %q, want %q", cur.SynapseURL, tc.wantSynapseURL)
	}
	if tc.wantVanadisURL != "" {
		assert.Equal(t, tc.wantVanadisURL, cur.VanadisURL, "VanadisURL = %q, want %q", cur.VanadisURL, tc.wantVanadisURL)
	}
	if tc.wantHaroURL != "" {
		assert.Equal(t, tc.wantHaroURL, cur.HaroURL, "HaroURL = %q, want %q", cur.HaroURL, tc.wantHaroURL)
	}
	if tc.wantCovenURL != "" {
		assert.Equal(t, tc.wantCovenURL, cur.CovenURL, "CovenURL = %q, want %q", cur.CovenURL, tc.wantCovenURL)
	}
	if tc.wantRelationshipExcludeEntities != nil {
		assert.Equal(t, tc.wantRelationshipExcludeEntities, cur.RelationshipExcludeEntities, "RelationshipExcludeEntities")
	}
	if tc.wantNATSURL != "" {
		assert.Equal(t, tc.wantNATSURL, cur.NATSURL, "NATSURL = %q, want %q", cur.NATSURL, tc.wantNATSURL)
	}
}

func loadConfigURLAndErrorCases() []loadConfigURLAndErrorCase {
	return []loadConfigURLAndErrorCase{
		{
			name:           "service urls trimming and bot id",
			content:        "bot_id: \"  aerial-prime  \"\nsynapse_url: \"  http://synapse.internal:4020///  \"\nvanadis_url: \"http://vanadis.internal:4025/  \"\nharo_url: \"  http://haro.internal:4026  \"\ncoven_url: \"http://coven.internal:4027/\"\nnats_url: \"  nats://nats-cluster:4222/  \"\nchannels:\n  default:\n    mode: \"threads\"\n",
			wantBotID:      "aerial-prime",
			wantSynapseURL: "http://synapse.internal:4020",
			wantVanadisURL: "http://vanadis.internal:4025",
			wantHaroURL:    "http://haro.internal:4026",
			wantCovenURL:   "http://coven.internal:4027",
			wantNATSURL:    "nats://nats-cluster:4222",
		},
		{
			name:        "nats url env override",
			content:     "channels:\n  default:\n    mode: \"threads\"\nnats_url: \"nats://file-nats:4222\"\n",
			envMap:      map[string]string{"NATS_URL": "nats://env-nats:4222"},
			wantNATSURL: "nats://env-nats:4222",
		},
		{
			name:                            "relationship exclude entities trims drops empty and deduplicates case insensitively",
			content:                         "relationship_exclude_entities:\n  - \"  Principal  \"\n  - \"\"\n  - \"   \"\n  - \"assistant\"\n  - \"principal\"\n  - \"ASSISTANT\"\n  - \"  household_bot  \"\nchannels:\n  default:\n    mode: \"threads\"\n",
			wantRelationshipExcludeEntities: []string{"Principal", "assistant", "household_bot"},
		},
		{
			name:        "invalid yaml syntax",
			content:     "model: [invalid {::",
			wantErr:     true,
			errContains: "failed to parse",
		},
		{
			name:        "missing channels section",
			content:     "model: \"gemini-flash\"",
			wantErr:     true,
			errContains: "channels.default is required",
		},
	}
}

func TestLoadConfig_Ingestion(t *testing.T) {
	origGlobal := activeGlobalConfig.Current()
	t.Cleanup(func() {
		activeGlobalConfig.update(origGlobal)
	})

	tests := loadConfigIngestionCases()
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assertLoadConfigIngestionCase(t, tc)
		})
	}

	t.Setenv("CONFIG_PATH", "")
	_, err := New()
	require.ErrorContains(t, err, "no configuration file found in search paths", "expected error containing 'no configuration file found in search paths', got: %v", err)
}

func TestLoadConfig_ServiceURLsAndErrors(t *testing.T) {
	origGlobal := activeGlobalConfig.Current()
	t.Cleanup(func() {
		activeGlobalConfig.update(origGlobal)
	})

	tests := loadConfigURLAndErrorCases()
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assertLoadConfigURLAndErrorCase(t, tc)
		})
	}

	t.Run("relationship exclude entities all blank normalizes to nil", func(t *testing.T) {
		p := writeTempYAML(t, "relationship_exclude_entities:\n  - \"\"\n  - \"   \"\nchannels:\n  default:\n    mode: \"threads\"\n")
		cfg, err := LoadConfigFromLookup(mapLookup(nil), p)
		require.NoError(t, err)
		assert.Nil(t, cfg.Current().RelationshipExcludeEntities)
	})
}

type loadConfigLKGCBootCase struct {
	name          string
	files         []string
	wantModel     string
	wantErr       string
	badReloadYAML string
}

func assertReloadWithSupplierCases(t *testing.T) {
	t.Helper()
	assert.Error(t, ReloadWithSupplier(nil, New), "expected error for ReloadWithSupplier(nil, New)")
	assert.Error(t, ReloadWithSupplier(nil, nil), "expected error for ReloadWithSupplier(nil)")
	assert.Error(t, ReloadWithSupplier(ActiveConfig(), func() (*Config, error) {
		return nil, fmt.Errorf("supplier failed")
	}), "expected error for ReloadWithSupplier failure")
	assert.NoError(t, ReloadWithSupplier(ActiveConfig(), func() (*Config, error) {
		return NewTestConfig(func(d *ConfigData) { d.Model = "reloaded-hermetic" }), nil
	}), "expected ReloadWithSupplier success")
	assert.Equal(t, "reloaded-hermetic", ActiveConfig().Current().Model, "model after ReloadWithSupplier")
	assert.Error(t, ReloadWithSupplier(ActiveConfig(), nil), "expected error for nil supplier")
	if err := ReloadWithSupplier(ActiveConfig(), New); err == nil {
		assert.NotNil(t, ActiveConfig().Current(), "unexpected nil config after ReloadWithSupplier")
	}
}

func assertLoadConfigLKGCBootCase(t *testing.T, tc loadConfigLKGCBootCase) {
	t.Helper()
	tmpDir := t.TempDir()
	paths := make([]string, 0, len(tc.files))
	for _, f := range tc.files {
		parts := strings.SplitN(f, ":", 2)
		p := filepath.Join(tmpDir, parts[0])
		if len(parts) == 2 {
			require.NoError(t, os.WriteFile(p, []byte(parts[1]), 0o600), "failed to write %s", p)
		}
		paths = append(paths, p)
	}

	// An empty map lookup keeps live POSTGRES_*, PORT and token vars out of the loaded config.
	lookup := mapLookup(nil)
	cfg, err := LoadConfigFromLookup(lookup, paths...)
	if tc.wantErr != "" {
		require.ErrorContains(t, err, tc.wantErr, "expected error containing %q, got: %v", tc.wantErr, err)
		return
	}
	require.NoError(t, err, "unexpected error")
	if tc.wantModel != "" {
		require.Equal(t, tc.wantModel, cfg.Current().Model, "got model %q, want %q", cfg.Current().Model, tc.wantModel)
	}

	if tc.badReloadYAML != "" {
		primaryPath := paths[0]
		require.NoError(t, os.WriteFile(primaryPath, []byte(tc.badReloadYAML), 0o600), "failed to write %s", primaryPath)
		errReload := ReloadWithSupplier(cfg, func() (*Config, error) {
			return LoadConfigFromLookup(lookup, primaryPath)
		})
		require.NotNil(t, errReload, "expected ReloadWithSupplier to fail on corrupted file")
		assert.Equal(t, tc.wantModel, cfg.Current().Model, "active config failed to retain LKGC: got %q, want %q", cfg.Current().Model, tc.wantModel)
	}
}

func assertColdBootConfig(t *testing.T, tmpDir, validBoot string) {
	t.Helper()
	waitForColdBootConfig([]string{validBoot}, 500*time.Millisecond)
	waitForColdBootConfig([]string{filepath.Join(tmpDir, "absent")}, 1*time.Millisecond)
	waitForColdBootConfig(nil, 1*time.Millisecond)
	waitForColdBootConfig([]string{filepath.Join(tmpDir, "absent")}, 0)

	assert.False(t, isContainerColdBoot(validBoot), "expected validBoot not to be cold boot")
}

func TestLoadConfig_LKGCAndColdBoot(t *testing.T) {
	origGlobal := activeGlobalConfig.Current()
	t.Cleanup(func() {
		activeGlobalConfig.update(origGlobal)
	})

	threads := "channels:\n  default:\n    mode: threads\n"
	tests := []loadConfigLKGCBootCase{
		{name: "missing search paths fails", files: []string{"nonexistent.yaml"}, wantErr: "no configuration file found in search paths"},
		{name: "corrupted yaml fails fast", files: []string{"broken.yaml:model: [broken {::"}, wantErr: "failed to load configuration from any path"},
		{name: "corrupted primary corrupted fallback fails", files: []string{"p1.yaml:model: [broken1", "p2.yaml:model: [broken2"}, wantErr: "failed to load configuration from any path"},
		{
			name: "stale openobserve keys are ignored",
			files: []string{
				"stale.yaml:model: gemini-stale-keys\nopenobserve_url: http://openobserve:5080/openobserve\nopenobserve_org: default\nopenobserve_user: root@example.com\n" + threads,
			},
			wantModel: "gemini-stale-keys",
		},
		{name: "corrupted primary on-disk lkgc fallback succeeds", files: []string{"primary.yaml:model: [broken", "lkgc.yaml:model: gemini-disk-lkgc\n" + threads}, wantModel: "gemini-disk-lkgc"},
		{
			name:          "reload corrupt retains in-memory lkgc",
			files:         []string{"active.yaml:model: gemini-retained\nsystem_channel: retained-alerts\n" + threads},
			wantModel:     "gemini-retained",
			badReloadYAML: "corrupt: [broken:::",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assertLoadConfigLKGCBootCase(t, tc)
		})
	}

	tmpDir := t.TempDir()
	validBoot := filepath.Join(tmpDir, "boot.yaml")
	require.NoError(t, os.WriteFile(validBoot, []byte("model: test\nchannels:\n  default:\n    mode: threads\n"), 0o600), "failed to write %s", validBoot)
	assertColdBootConfig(t, tmpDir, validBoot)

	assertReloadWithSupplierCases(t)

	defaultPaths := []string{"/default/a.yaml", "/default/b.yaml"}
	got := ResolveConfigSearchPaths(nil, defaultPaths...)
	assert.Len(t, got, len(defaultPaths), "ResolveConfigSearchPaths(nil) = %v, want %v", got, defaultPaths)
	assert.Equal(t, defaultPaths[0], got[0], "ResolveConfigSearchPaths(nil) = %v, want %v", got, defaultPaths)
	got = ResolveConfigSearchPaths(func(k string) string { return "" }, defaultPaths...)
	assert.Len(t, got, len(defaultPaths), "ResolveConfigSearchPaths(empty) = %v, want %v", got, defaultPaths)
	assert.Equal(t, defaultPaths[0], got[0], "ResolveConfigSearchPaths(empty) = %v, want %v", got, defaultPaths)
	custom := ResolveConfigSearchPaths(func(k string) string {
		if k == "CONFIG_PATH" {
			return "/custom/config.yaml"
		}
		return ""
	}, defaultPaths...)
	if assert.Len(t, custom, len(defaultPaths)+1, "ResolveConfigSearchPaths(custom) = %v, want prepended /custom/config.yaml", custom) {
		assert.Equal(t, "/custom/config.yaml", custom[0], "ResolveConfigSearchPaths(custom) = %v", custom)
		assert.Equal(t, defaultPaths[0], custom[1], "ResolveConfigSearchPaths(custom) = %v", custom)
	}

	t.Setenv("CONFIG_PATH", "")
	_, err := New()
	require.ErrorContains(t, err, "no configuration file found in search paths", "New() with empty CONFIG_PATH expected error containing 'no configuration file found in search paths', got: %v", err)

	nonexistentBoot := filepath.Join(tmpDir, "nonexistent-config.yaml")
	t.Setenv("CONFIG_PATH", nonexistentBoot)
	_, err = New()
	require.ErrorContains(t, err, "no configuration file found in search paths", "New() with nonexistent CONFIG_PATH expected error containing 'no configuration file found in search paths', got: %v", err)

	t.Setenv("CONFIG_PATH", validBoot)
	newCfg, errNew := New()
	require.Nil(t, errNew, "New() with CONFIG_PATH=%s failed: %v", validBoot, errNew)
	assert.Equal(t, "test", newCfg.Current().Model, "New() got model %q, want %q", newCfg.Current().Model, "test")
}

type channelPolicyResolutionCase struct {
	channels            map[string]ChannelPolicy
	channelID           string
	channelName         string
	wantMode            string
	wantEffort          string
	wantWake            string
	wantIgnore          bool
	wantBotIgn          bool
	wantNoProgressCards bool
	wantThreshold       float64
	wantHasHook         bool
}

func assertChannelPolicyResolutionCase(t *testing.T, tc channelPolicyResolutionCase) {
	t.Helper()
	res := ResolveChannelPolicy(tc.channels, tc.channelID, tc.channelName)
	if tc.wantMode != "" {
		assert.Equal(t, tc.wantMode, res.Mode, "Mode = %q, want %q", res.Mode, tc.wantMode)
	}
	if tc.wantEffort != "" {
		assert.Equal(t, tc.wantEffort, res.GetEffort(), "Effort = %q, want %q", res.GetEffort(), tc.wantEffort)
	}
	if tc.wantWake != "" {
		assert.Equal(t, tc.wantWake, res.GetWakeMode(), "WakeMode = %q, want %q", res.GetWakeMode(), tc.wantWake)
	}
	assert.Equal(t, tc.wantIgnore, res.IsIgnored(), "IsIgnored = %v, want %v", res.IsIgnored(), tc.wantIgnore)
	assert.Equal(t, tc.wantBotIgn, res.IsBotIgnored(), "IsBotIgnored = %v, want %v", res.IsBotIgnored(), tc.wantBotIgn)
	assert.Equal(t, tc.wantNoProgressCards, res.NoProgressCards, "NoProgressCards = %v, want %v", res.NoProgressCards, tc.wantNoProgressCards)
	if tc.wantThreshold > 0 {
		assert.Equal(t, tc.wantThreshold, res.GetAmbientWakeThreshold(), "AmbientWakeThreshold = %v, want %v", res.GetAmbientWakeThreshold(), tc.wantThreshold)
	}
	if tc.wantHasHook && assert.NotNil(t, res.Hooks.OnWake, "expected inherited OnWake hook, got nil") {
		assert.NotEmpty(t, res.Hooks.OnWake.URL, "expected inherited OnWake hook URL")
	}
}

type channelPolicyValidationCase struct {
	name        string
	yaml        string
	expectedErr string
}

func channelPolicyValidationCases() []channelPolicyValidationCase {
	return []channelPolicyValidationCase{
		{name: "missing channels", yaml: `model: "gemini-flash"`, expectedErr: "channels.default is required"},
		{
			name: "missing default channel",
			yaml: `
channels:
  general:
    mode: "channel"
`,
			expectedErr: "channels.default is required",
		},
		{
			name: "invalid default mode",
			yaml: `
channels:
  default:
    mode: "unsupported_mode"
`,
			expectedErr: "mode must be 'threads', 'channel', 'ignore', or 'disabled'",
		},
		{
			name: "invalid non-default mode",
			yaml: `
channels:
  default:
    mode: "threads"
  lounge:
    mode: "invalid_mode"
`,
			expectedErr: "mode must be 'threads', 'channel', 'ignore', or 'disabled'",
		},
		{
			name: "negative default ambient threshold",
			yaml: `
channels:
  default:
    mode: "threads"
    ambient_wake_threshold: -0.1
`,
			expectedErr: "channels.default ambient_wake_threshold must be between 0.0 and 1.0",
		},
		{
			name: "excessive non-default ambient threshold",
			yaml: `
channels:
  default:
    mode: "threads"
  lounge:
    mode: "channel"
    ambient_wake_threshold: 1.5
`,
			expectedErr: "channel \"lounge\" ambient_wake_threshold must be between 0.0 and 1.0",
		},
		{
			name: "invalid default wake_mode",
			yaml: `
channels:
  default:
    mode: "channel"
    wake_mode: "unsupported_wake"
`,
			expectedErr: "wake_mode must be 'mention', 'classifier', or 'all'",
		},
		{
			name: "invalid non-default wake_mode",
			yaml: `
channels:
  default:
    mode: "channel"
  lounge:
    wake_mode: "unsupported_wake"
`,
			expectedErr: "wake_mode must be 'mention', 'classifier', or 'all'",
		},
		{
			name: "invalid classifier_protocol",
			yaml: `
classifier_protocol: "unsupported"
channels:
  default:
    mode: "threads"
`,
			expectedErr: "classifier_protocol must be 'systemone' or 'ollama'",
		},
		{
			name: "systemone protocol missing url",
			yaml: `
classifier_protocol: "systemone"
channels:
  default:
    mode: "threads"
`,
			expectedErr: "classifier_url is required when classifier_protocol is 'systemone'",
		},
		{
			name: "empty webhook url",
			yaml: `
channels:
  default:
    mode: "threads"
    hooks:
      on_wake:
        url: ""
`,
			expectedErr: "webhook url is required",
		},
		{
			name: "invalid webhook url scheme",
			yaml: `
channels:
  default:
    mode: "threads"
    hooks:
      on_wake:
        url: "ftp://example.com"
`,
			expectedErr: "must be a valid http or https URL",
		},
		{
			name: "negative webhook timeout",
			yaml: `
channels:
  default:
    mode: "threads"
    hooks:
      on_wake:
        url: "https://example.com"
        timeout_ms: -1
`,
			expectedErr: "webhook timeout_ms cannot be negative",
		},
		{
			name:        "invalid channel effort",
			yaml:        "channels:\n  default:\n    mode: threads\n    effort: ultra\n",
			expectedErr: "effort must be 'low', 'medium', or 'high'",
		},
	}
}

func runChannelPolicyValidationTests(t *testing.T) {
	t.Helper()
	validationTests := channelPolicyValidationCases()
	for _, tc := range validationTests {
		t.Run("validate_"+tc.name, func(t *testing.T) {
			p := writeTempYAML(t, tc.yaml)
			_, err := LoadConfigFromLookup(nil, p)
			require.Error(t, err, "expected error containing %q, got nil", tc.expectedErr)
			assert.ErrorContains(t, err, tc.expectedErr, "expected error containing %q", tc.expectedErr)
		})
	}
}

func channelPolicyResolutionCases(channels map[string]ChannelPolicy) []channelPolicyResolutionCase {
	return []channelPolicyResolutionCase{
		{
			channels:            channels,
			channelID:           "12345",
			channelName:         "lounge",
			wantMode:            "mention",
			wantEffort:          "medium",
			wantWake:            "mention",
			wantBotIgn:          true,
			wantNoProgressCards: true,
			wantThreshold:       0.75,
			wantHasHook:         true,
		},
		{
			channels:      channels,
			channelID:     "1543668253363150928",
			channelName:   "dev",
			wantMode:      "channel",
			wantEffort:    "medium",
			wantWake:      "mention",
			wantBotIgn:    false,
			wantThreshold: 0.75,
			wantHasHook:   true,
		},
		{
			channels:      channels,
			channelID:     "99999",
			channelName:   "#General",
			wantMode:      "channel",
			wantEffort:    "low",
			wantWake:      "classifier",
			wantBotIgn:    true,
			wantThreshold: 0.85,
			wantHasHook:   true,
		},
		{
			channels:      channels,
			channelID:     "88888",
			channelName:   "random-topic",
			wantMode:      "threads",
			wantEffort:    "medium",
			wantWake:      "mention",
			wantBotIgn:    true,
			wantThreshold: 0.75,
			wantHasHook:   true,
		},
		{channels: channels, channelID: "77777", channelName: "ignored-channel", wantMode: "ignore", wantIgnore: true},
		{channels: channels, channelID: "66666", channelName: "disabled-channel", wantMode: "disabled", wantIgnore: true},
		{channels: nil, channelID: "", channelName: "any-chan", wantMode: "threads", wantEffort: "high", wantBotIgn: true, wantThreshold: 0.0},
	}
}

func runChannelPolicyResolutionTests(t *testing.T) {
	t.Helper()
	thresh := 0.75
	channels := map[string]ChannelPolicy{
		"default": {
			Mode:                 "threads",
			Effort:               "medium",
			IgnoreBots:           new(true),
			WakeMode:             "mention",
			AmbientWakeThreshold: &thresh,
			Hooks: ChannelHooksConfig{
				OnWake:   &WebhookEndpoint{URL: "https://example.com/wake", TimeoutMs: 200, OnTimeoutAction: "ignore"},
				PreTurn:  &WebhookEndpoint{URL: "https://example.com/pre", TimeoutMs: 300},
				PostTurn: &WebhookEndpoint{URL: "https://example.com/post", TimeoutMs: 400},
			},
		},
		"general": {
			Mode:                 "channel",
			Effort:               "low",
			WakeMode:             "classifier",
			AmbientWakeThreshold: new(0.85),
		},
		"aerial-dev": {
			IgnoreBots: new(false),
		},
		"lounge": {
			Mode:            "mention",
			NoProgressCards: true,
		},
		"1543668253363150928": {
			Mode:       "channel",
			IgnoreBots: new(false),
		},
		"ignored-channel": {
			Mode: "ignore",
		},
		"disabled-channel": {
			Mode: "disabled",
		},
	}

	resolutionTests := channelPolicyResolutionCases(channels)
	for _, tc := range resolutionTests {
		t.Run("resolve_"+tc.channelName, func(t *testing.T) {
			assertChannelPolicyResolutionCase(t, tc)
		})
	}

	_, ok := getChannelPolicyRaw(nil, "default")
	assert.False(t, ok, "expected getChannelPolicyRaw(nil) to return false")
	_, ok = getChannelPolicyRaw(channels, "")
	assert.False(t, ok, "expected getChannelPolicyRaw('', empty) to return false")

	cfgWrap := NewFromData(&ConfigData{Channels: channels})
	_, ok = cfgWrap.getChannelPolicyRaw("general")
	assert.True(t, ok, "expected cfgWrap.getChannelPolicyRaw to find general")
	resWrap := cfgWrap.ResolveChannelPolicy("1543668253363150928", "dev")
	assert.Equal(t, "channel", resWrap.Mode, "cfgWrap.ResolveChannelPolicy mode = %q, want 'channel'", resWrap.Mode)

	defaultBlockedChannels := map[string]ChannelPolicy{
		"default": {
			Mode:            "threads",
			NoProgressCards: true,
		},
		"open": {
			Mode: "channel",
		},
	}
	resInherited := ResolveChannelPolicy(defaultBlockedChannels, "any-id", "open")
	assert.True(t, resInherited.NoProgressCards, "expected NoProgressCards to be inherited from default")

	hooks := channels["default"].Hooks
	if assert.NotNil(t, hooks.OnWake, "GetTimeout() unexpected value") {
		assert.Equal(t, 200*time.Millisecond, hooks.OnWake.GetTimeout(), "GetTimeout() unexpected value")
	}
	assert.Equal(t, "ignore", hooks.OnWake.GetOnTimeout("drop"), "GetOnTimeout() unexpected value: %q", hooks.OnWake.GetOnTimeout("drop"))
	var nilEndpoint *WebhookEndpoint
	assert.Equal(t, 3000*time.Millisecond, nilEndpoint.GetTimeout(), "nil WebhookEndpoint methods unexpected")
	assert.Equal(t, "fallback", nilEndpoint.GetOnTimeout("fallback"), "nil WebhookEndpoint methods unexpected")
}

func TestChannelPolicy_ValidationAndResolution(t *testing.T) {
	runChannelPolicyValidationTests(t)
	runChannelPolicyResolutionTests(t)
}

type envOverrideFields struct {
	Port, HarnessAPIKey, DiscordToken, GitHubPAT, ClassifierProtocol, GeminiHomeDir, DataDir, NATSURL string
}

func projectEnvOverrideFields(d *ConfigData) envOverrideFields {
	return envOverrideFields{
		Port: d.Port, HarnessAPIKey: d.HarnessAPIKey, DiscordToken: d.DiscordToken, GitHubPAT: d.GitHubPAT,
		ClassifierProtocol: d.ClassifierProtocol, GeminiHomeDir: d.GeminiHomeDir, DataDir: d.DataDir, NATSURL: d.NATSURL,
	}
}

func TestConfig_EnvironmentAndDSN(t *testing.T) {
	lookupTests := []struct {
		name     string
		lookup   map[string]string
		key      string
		defVal   string
		expected string
		isNil    bool
	}{
		{"existing key", map[string]string{"K": "v1"}, "K", "def", "v1", false},
		{"missing key", map[string]string{"K": "v1"}, "MISSING", "def", "def", false},
		{"nil lookup", nil, "K", "def", "def", true},
	}
	for _, tc := range lookupTests {
		t.Run("lookup_"+tc.name, func(t *testing.T) {
			var fn func(string) string
			if !tc.isNil {
				fn = mapLookup(tc.lookup)
			}
			assert.Equal(t, tc.expected, getEnvFromLookup(fn, tc.key, tc.defVal), "getEnvFromLookup()")
		})
	}

	dsnTests := []struct {
		name     string
		envMap   map[string]string
		expected string
		wantErr  string
	}{
		{name: "unset host returns empty", envMap: map[string]string{}, expected: ""},
		{
			name:    "host only fails fast without password",
			envMap:  map[string]string{"POSTGRES_HOST": "db.internal"},
			wantErr: "POSTGRES_PASSWORD is required when POSTGRES_HOST is set",
		},
		{
			name: "full custom postgres overrides",
			envMap: map[string]string{
				"POSTGRES_HOST":     "custom-pg",
				"POSTGRES_PORT":     "5433",
				"POSTGRES_USER":     "myuser",
				"POSTGRES_PASSWORD": "mypassword",
				"POSTGRES_DB":       "mydb",
			},
			expected: "postgres://myuser:mypassword@custom-pg:5433/mydb?sslmode=disable",
		},
		{
			name: "database url direct precedence",
			envMap: map[string]string{
				"DATABASE_URL":  "postgres://direct:conn@db:5432/app",
				"POSTGRES_HOST": "custom-pg",
			},
			expected: "postgres://direct:conn@db:5432/app",
		},
	}
	for _, tc := range dsnTests {
		t.Run("dsn_"+tc.name, func(t *testing.T) {
			got, err := buildPostgresDSN(mapLookup(tc.envMap))
			if tc.wantErr != "" {
				require.Error(t, err, "buildPostgresDSN() err = %v, want %q", err, tc.wantErr)
				require.Equal(t, tc.wantErr, err.Error(), "buildPostgresDSN() err = %v, want %q", err, tc.wantErr)
				assert.Equal(t, "", got, "buildPostgresDSN() = %q, want empty on error", got)
				return
			}
			require.NoError(t, err, "buildPostgresDSN() unexpected error")
			assert.Equal(t, tc.expected, got, "buildPostgresDSN() = %q, want %q", got, tc.expected)
		})
	}

	overrideTests := []struct {
		name   string
		envMap map[string]string
		want   envOverrideFields
	}{
		{
			name: "set env vars override config",
			envMap: map[string]string{
				"PORT":                   "8081",
				"GEMINI_HARNESS_API_KEY": "harness-key",
				"DISCORD_TOKEN":          "discord-token",
				"GITHUB_PAT":             "pat-value",
				"CLASSIFIER_PROTOCOL":    " SystemOne ",
				"GEMINI_HOME_DIR":        "/data/gemini",
				"DATA_DIR":               "/data",
				"NATS_URL":               "nats://nats:4222",
			},
			want: envOverrideFields{
				Port: "8081", HarnessAPIKey: "harness-key", DiscordToken: "discord-token", GitHubPAT: "pat-value",
				ClassifierProtocol: "systemone", GeminiHomeDir: "/data/gemini", DataDir: "/data", NATSURL: "nats://nats:4222",
			},
		},
		{
			name:   "discord bot token fallback",
			envMap: map[string]string{"DISCORD_BOT_TOKEN": "fallback-bot-token-123"},
			want:   envOverrideFields{DiscordToken: "fallback-bot-token-123"},
		},
	}
	for _, tc := range overrideTests {
		t.Run("override_"+tc.name, func(t *testing.T) {
			data := &ConfigData{}
			require.NoError(t, applyEnvironmentOverrides(data, mapLookup(tc.envMap)), "applyEnvironmentOverrides() unexpected error")
			assert.Equal(t, tc.want, projectEnvOverrideFields(data), "applyEnvironmentOverrides() fields")
		})
	}

	require.NoError(t, applyEnvironmentOverrides(nil, mapLookup(nil)), "applyEnvironmentOverrides(nil, ...) unexpected error")
	require.NoError(t, applyEnvironmentOverrides(DefaultConfigData(), nil), "applyEnvironmentOverrides(..., nil) unexpected error")
}

func assertConfigBasics(t *testing.T, nilCfg *Config) {
	t.Helper()
	assert.NotNil(t, nilCfg.Current(), "expected DefaultConfigData on nil Config, got nil")
	assert.NotNil(t, (&Config{}).Current(), "expected DefaultConfigData on empty Config, got nil")
	assert.NotNil(t, NewFromData(nil).Current(), "expected DefaultConfigData on NewFromData(nil), got nil")
	_, ok := nilCfg.getChannelPolicyRaw("nonexistent")
	assert.False(t, ok, "expected false from nilCfg.getChannelPolicyRaw")
	assert.NotNil(t, nilCfg.Get(), "expected DefaultConfigData from nilCfg.Get()")
	assert.Equal(t, "agy", nilCfg.VoiceEngine(), "expected agy voice engine on nil Config, got %q", nilCfg.VoiceEngine())
	assert.NotNil(t, nilCfg.VoicePrewarmedTargets(), "expected non-nil prewarmed targets on nil Config")
	assert.Empty(t, DefaultConfigData().Voice.PrewarmedTargets, "expected empty default voice prewarmed targets")
	assert.Equal(t, 0, DefaultConfigData().EphemeralWorkerCount(), "expected 0 default ephemeral workers")
}

func TestEphemeralWorkers(t *testing.T) {
	t.Parallel()

	yamlTests := []struct {
		name      string
		yaml      string
		wantCount int
		wantErr   bool
	}{
		{
			name:      "default omitted is zero",
			yaml:      "channels: {default: {mode: threads}}\n",
			wantCount: 0,
		},
		{
			name:      "explicit zero",
			yaml:      "channels: {default: {mode: threads}}\nephemeral_workers: 0\n",
			wantCount: 0,
		},
		{
			name:      "valid positive",
			yaml:      "channels: {default: {mode: threads}}\nephemeral_workers: 2\n",
			wantCount: 2,
		},
		{
			name:      "max allowed",
			yaml:      "channels: {default: {mode: threads}}\nephemeral_workers: 16\n",
			wantCount: 16,
		},
		{
			name:    "negative rejected",
			yaml:    "channels: {default: {mode: threads}}\nephemeral_workers: -1\n",
			wantErr: true,
		},
		{
			name:    "above max rejected",
			yaml:    "channels: {default: {mode: threads}}\nephemeral_workers: 17\n",
			wantErr: true,
		},
	}

	for _, tc := range yamlTests {
		t.Run("yaml_"+tc.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := LoadConfigFromLookup(func(string) string { return "" }, writeTempYAML(t, tc.yaml))
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantCount, cfg.Current().EphemeralWorkerCount())
		})
	}

	accessorTests := []struct {
		name string
		data *ConfigData
		want int
	}{
		{name: "nil receiver", data: nil, want: 0},
		{name: "zero", data: &ConfigData{EphemeralWorkers: 0}, want: 0},
		{name: "negative clamped to zero", data: &ConfigData{EphemeralWorkers: -5}, want: 0},
		{name: "positive", data: &ConfigData{EphemeralWorkers: 3}, want: 3},
		{name: "above max clamped", data: &ConfigData{EphemeralWorkers: MaxEphemeralWorkers + 10}, want: MaxEphemeralWorkers},
	}

	for _, tc := range accessorTests {
		t.Run("accessor_"+tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, tc.data.EphemeralWorkerCount())
		})
	}
}

func runConfigAccessors(t *testing.T) {
	t.Helper()
	var nilCfg *Config
	assertConfigBasics(t, nilCfg)
	origGlobal := ActiveConfig().Current()
	ActiveConfig().Update(&ConfigData{Timezone: "", SystemChannel: ""})
	assert.Equal(t, "", ActiveConfig().Current().SystemChannel, "expected empty on updated ActiveConfig")
	assert.Equal(t, "", ActiveConfig().Current().Timezone, "expected empty on updated ActiveConfig")
	ActiveConfig().Update(&ConfigData{Timezone: "UTC", SystemChannel: "custom-sys"})
	assert.Equal(t, "custom-sys", ActiveConfig().Current().SystemChannel, "expected custom values on ActiveConfig")
	assert.Equal(t, "UTC", ActiveConfig().Current().Timezone, "expected custom values on ActiveConfig")
	ActiveConfig().Update(origGlobal)
	assert.Equal(t, "", nilCfg.GeminiHomeDir(), "expected empty dirs on nil Config")
	assert.Equal(t, "", nilCfg.DataDir(), "expected empty dirs on nil Config")
	var nilData *ConfigData
	assert.Equal(t, "agy", nilData.VoiceEngine(), "unexpected nil ConfigData responses")
	assert.Equal(t, "minimal", nilData.VoiceThinkingLevel(), "unexpected nil ConfigData VoiceThinkingLevel")
	assert.Nil(t, nilData.VoiceAmbientContext(), "unexpected nil ConfigData responses")
	assert.Nil(t, nilData.VoiceAllowedTools(), "expected nil tools on nil ConfigData")
	assert.Nil(t, nilData.ToolProfileNames(), "expected nil tool profile names on nil ConfigData")
	_, ok := nilData.ToolProfile("readonly_social")
	assert.False(t, ok, "expected false ToolProfile lookup on nil ConfigData")
	assert.Nil(t, cloneConfigData(nil), "expected nil from cloneConfigData(nil)")

	testCfg := NewTestConfig(func(d *ConfigData) {
		d.Model = "test-model-override"
	})
	testCfg.Update(nil)
	nilCfg.Update(DefaultConfigData())
	cur := testCfg.Current()
	assert.Equal(t, "test-model-override", cur.Model, "NewTestConfig unexpected values: %+v", cur)
	assert.Equal(t, ":memory:", cur.DatabaseURL, "NewTestConfig unexpected values: %+v", cur)
	assert.Equal(t, "0", cur.Port, "NewTestConfig unexpected values: %+v", cur)
	assert.Equal(t, cur.GeminiHomeDir, testCfg.GeminiHomeDir(), "dirs mismatch: %q vs %q", testCfg.DataDir(), cur.DataDir)
	assert.Equal(t, cur.DataDir, testCfg.DataDir(), "dirs mismatch: %q vs %q", testCfg.DataDir(), cur.DataDir)
	testCfg.Update(&ConfigData{Model: "updated-model"})
	assert.Equal(t, "updated-model", testCfg.Current().Model, "Update failed: got %q", testCfg.Current().Model)
}

func runConfigConcurrency(t *testing.T) {
	t.Helper()
	origCD := &ConfigData{
		AdminUsers: []string{"u1"},
		Channels:   map[string]ChannelPolicy{"default": {Mode: "threads"}},
		McpServers: TargetMcpConfig{
			Discord: map[string]json.RawMessage{"s": json.RawMessage(`{}`)},
		},
	}
	clonedCD := cloneConfigData(origCD)
	origCD.AdminUsers[0] = "mutated"
	assert.NotEqual(t, "mutated", clonedCD.AdminUsers[0], "slice backing array shared after clone")
	origCD.Channels["mutated"] = ChannelPolicy{Mode: "channel"}
	_, exists := clonedCD.Channels["mutated"]
	assert.False(t, exists, "channels map shared after clone")

	raceCfg := NewFromData(&ConfigData{
		Model:    "init",
		Channels: map[string]ChannelPolicy{"default": {Mode: "threads"}},
	})
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			for range 50 {
				cur := raceCfg.Current()
				_ = cur.Model
				_ = cur.Channels["default"].Mode
			}
		})
	}
	for i := range 4 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			for j := range 25 {
				raceCfg.update(&ConfigData{
					Model:    fmt.Sprintf("m-%d-%d", idx, j),
					Channels: map[string]ChannelPolicy{"default": {Mode: "threads"}},
				})
			}
		}(i)
	}
	wg.Wait()

	rc := GetRuntimeConfig()
	require.NotEqual(t, "", rc.Model, "GetRuntimeConfig returned empty Model")
	origG := activeGlobalConfig.Current()
	activeGlobalConfig.update(&ConfigData{
		Timezone:      "America/New_York",
		SystemChannel: "ops-channel",
	})
	assert.Equal(t, "America/New_York", activeGlobalConfig.Current().Timezone, "expected updated timezone and channel from globals")
	assert.Equal(t, "ops-channel", activeGlobalConfig.Current().SystemChannel, "expected updated timezone and channel from globals")
	activeGlobalConfig.update(origG)

	cfgWithAmbient := NewFromData(&ConfigData{
		Voice: VoiceConfig{
			AmbientContext: &AmbientContextConfig{CacheTTL: "5m"},
		},
	})
	assert.NotNil(t, cfgWithAmbient.Current().VoiceAmbientContext(), "expected non-nil voice ambient context")

	assert.Equal(t, "", LoadScopeInstructions("general"), "LoadScopeInstructions(general)")
}

func TestVoiceDirectEngineAndThinkingLevel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name              string
		yaml              string
		wantEngine        string
		wantThinkingLevel string
	}{
		{
			name:              "defaults when omitted",
			yaml:              "channels: {default: {mode: threads}}\n",
			wantEngine:        EngineAgy,
			wantThinkingLevel: "minimal",
		},
		{
			name:              "direct engine and uppercase thinking level normalized",
			yaml:              "channels: {default: {mode: threads}}\nvoice: {engine: ' DIRECT ', thinking_level: ' LOW '}\n",
			wantEngine:        EngineDirect,
			wantThinkingLevel: "low",
		},
		{
			name:              "direct engine with blank thinking level defaults to minimal",
			yaml:              "channels: {default: {mode: threads}}\nvoice: {engine: direct, thinking_level: '   '}\n",
			wantEngine:        EngineDirect,
			wantThinkingLevel: "minimal",
		},
		{
			name:              "medium thinking level preserved",
			yaml:              "channels: {default: {mode: threads}}\nvoice: {engine: direct, thinking_level: medium}\n",
			wantEngine:        EngineDirect,
			wantThinkingLevel: "medium",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := LoadConfigFromLookup(func(string) string { return "" }, writeTempYAML(t, tc.yaml))
			require.NoError(t, err)
			assert.Equal(t, tc.wantEngine, cfg.VoiceEngine())
			assert.Equal(t, tc.wantEngine, cfg.Current().VoiceEngine())
			assert.Equal(t, tc.wantThinkingLevel, cfg.Current().VoiceThinkingLevel())
		})
	}

	orig := &ConfigData{Voice: VoiceConfig{Engine: EngineDirect, ThinkingLevel: "low"}}
	cloned := cloneConfigData(orig)
	require.Equal(t, "low", cloned.Voice.ThinkingLevel)
	cloned.Voice.ThinkingLevel = "high"
	assert.Equal(t, "low", orig.Voice.ThinkingLevel)
	assert.Equal(t, "high", cloned.Voice.ThinkingLevel)
}

func TestToolProfiles_ValidationAndAccessors(t *testing.T) {
	t.Parallel()

	const validYAML = `
model: test-model
channels:
  default:
    mode: threads
tool_profiles:
  z-profile:
    allowed_tools:
      - escalate_to_discord
    allowed_native_tools:
      - read_file
  readonly_social:
    allowed_tools:
      - x_get_mentions
      - escalate_to_discord
`
	var parsed ConfigData
	require.NoError(t, yaml.Unmarshal([]byte(validYAML), &parsed))
	assert.Equal(t, []string{"readonly_social", "z-profile"}, parsed.ToolProfileNames())

	prof, ok := parsed.ToolProfile("readonly_social")
	require.True(t, ok)
	assert.Equal(t, []string{"x_get_mentions", "escalate_to_discord"}, prof.AllowedTools)
	assert.Empty(t, prof.AllowedNativeTools)

	// Mutating returned profile or original ConfigData must not affect the other.
	prof.AllowedTools[0] = "mutated"
	profAgain, ok := parsed.ToolProfile("readonly_social")
	require.True(t, ok)
	assert.Equal(t, "x_get_mentions", profAgain.AllowedTools[0])

	cloned := cloneConfigData(&parsed)
	parsed.ToolProfiles["readonly_social"].AllowedTools[0] = "mutated-orig"
	clonedProf, ok := cloned.ToolProfile("readonly_social")
	require.True(t, ok)
	assert.Equal(t, "x_get_mentions", clonedProf.AllowedTools[0])

	_, missing := parsed.ToolProfile("nonexistent")
	assert.False(t, missing)

	invalidNames := []string{
		"UpperCase",
		"-starts-dash",
		"_starts-underscore",
		"has space",
		"has/slash",
		"has.dot",
		strings.Repeat("a", 64),
	}
	for _, name := range invalidNames {
		t.Run("invalid_"+name, func(t *testing.T) {
			t.Parallel()
			badYAML := "tool_profiles:\n  \"" + name + "\":\n    allowed_tools: [\"x\"]\n"
			var cd ConfigData
			err := yaml.Unmarshal([]byte(badYAML), &cd)
			require.Error(t, err)
			assert.ErrorContains(t, err, "invalid tool_profiles name")
		})
	}
}

func TestConfig_AccessorsAndConcurrency(t *testing.T) {
	adminTests := []struct {
		name       string
		adminUsers []string
		ids        []string
		wantAdmin  bool
	}{
		{"exact snowflake", []string{"1234567890"}, []string{"1234567890"}, true},
		{"exact username", []string{"testadmin"}, []string{"testadmin"}, true},
		{"case and @ prefix", []string{"@AliceAdmin"}, []string{"aliceadmin"}, true},
		{"variadic match", []string{"admin1"}, []string{"user", "admin1", "other"}, true},
		{"no match", []string{"admin1"}, []string{"regular-user"}, false},
		{"empty identifiers", []string{"admin1"}, []string{"", "  ", "@"}, false},
		{"nil admin list", nil, []string{"admin1"}, false},
	}
	for _, tc := range adminTests {
		t.Run("admin_"+tc.name, func(t *testing.T) {
			got := IsAdmin(tc.adminUsers, tc.ids...)
			assert.Equal(t, tc.wantAdmin, got, "IsAdmin(%v, %v) = %v, want %v", tc.adminUsers, tc.ids, got, tc.wantAdmin)
			cfg := NewFromData(&ConfigData{AdminUsers: tc.adminUsers})
			assert.Equal(t, tc.wantAdmin, cfg.IsAdmin(tc.ids...), "cfg.IsAdmin()")
		})
	}

	normTests := []struct {
		input    string
		expected string
	}{
		{"general", "general"},
		{"#general", "general"},
		{"#Dev Chat", "dev chat"},
		{"../../etc/passwd", ""},
		{"/secret", ""},
		{"..\\windows", ""},
		{".", ""},
		{"", ""},
	}
	for _, tc := range normTests {
		t.Run("norm_"+tc.input, func(t *testing.T) {
			got := NormalizeChannelName(tc.input)
			assert.Equal(t, tc.expected, got, "NormalizeChannelName(%q) = %q, want %q", tc.input, got, tc.expected)
			got = NormalizeScopeName(tc.input)
			assert.Equal(t, tc.expected, got, "NormalizeScopeName(%q) = %q, want %q", tc.input, got, tc.expected)
		})
	}

	policyTests := []struct {
		mode       string
		wantIgnore bool
		wantThread bool
	}{
		{"ignore", true, false},
		{"disabled", true, false},
		{"threads", false, true},
		{"thread", false, true},
		{"channel", false, false},
	}
	for _, tc := range policyTests {
		t.Run("policy_"+tc.mode, func(t *testing.T) {
			p := ChannelPolicy{Mode: tc.mode}
			assert.Equal(t, tc.wantIgnore, p.IsIgnored(), "p.IsIgnored() = %v, want %v", p.IsIgnored(), tc.wantIgnore)
			assert.Equal(t, tc.wantThread, p.IsThread(), "p.IsThread() = %v, want %v", p.IsThread(), tc.wantThread)
		})
	}

	runConfigAccessors(t)
	runConfigConcurrency(t)
}

func slicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestPushScanConfig_PrefixesFor(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		yaml  string
		owner string
		repo  string
		want  []string
	}{
		{name: "absent key defaults empty", yaml: "model: m\n", owner: "acme", repo: "widgets"},
		{name: "matches repo case-insensitively", yaml: "push_scan:\n  regex_allowlist:\n    - \"Acme/Widgets:testdata/\"\n    - \"acme/widgets:/pkg/guard/\"\n    - \"acme/other:docs/\"\n", owner: "acme", repo: "widgets", want: []string{"testdata/", "pkg/guard/"}},
		{name: "malformed and empty prefixes skipped", yaml: "push_scan:\n  regex_allowlist:\n    - \"acme/widgets\"\n    - \"acme/widgets:\"\n", owner: "acme", repo: "widgets"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var cd ConfigData
			require.NoError(t, yaml.Unmarshal([]byte(tc.yaml), &cd), "unmarshal")
			cloned := cloneConfigData(&cd)
			got := cloned.PushScan.PrefixesFor(tc.owner, tc.repo)
			require.Equal(t, fmt.Sprint(tc.want), fmt.Sprint(got), "PrefixesFor = %v, want %v", got, tc.want)
		})
	}
}

func TestPushScanConfig_SecretNamesFor(t *testing.T) {
	t.Parallel()
	const allowlistYAML = `
push_scan:
  secret_allowlist:
    - "acme/widgets:hooks:GITHUB_WEBHOOK_SECRET"
    - "acme/widgets:hooks:GITHUB_WEBHOOK_SECRET"
    - "org/*:hooks:ORG_WILDCARD_SECRET"
    - "*:admin/hooks:GLOBAL_SECRET"
    - "*/*:all/hooks:GLOBAL_STAR_STAR_SECRET"
    - "malformed-two-parts:hooks"
    - "acme/widgets:hooks:"
    - "acme/widgets:hooks/../bad:UNCLEAN_PREFIX_SECRET"
`
	tests := []struct {
		name    string
		yaml    string
		owner   string
		repo    string
		subpath string
		want    []string
	}{
		{name: "absent key defaults empty", yaml: "model: m\n", owner: "acme", repo: "widgets", subpath: "hooks"},
		{name: "exact owner/repo match", yaml: allowlistYAML, owner: "acme", repo: "widgets", subpath: "hooks", want: []string{"GITHUB_WEBHOOK_SECRET"}},
		{name: "exact owner/repo case-insensitive", yaml: allowlistYAML, owner: "Acme", repo: "Widgets", subpath: "hooks", want: []string{"GITHUB_WEBHOOK_SECRET"}},
		{name: "subpath boundary nested match", yaml: allowlistYAML, owner: "acme", repo: "widgets", subpath: "hooks/123/config", want: []string{"GITHUB_WEBHOOK_SECRET"}},
		{name: "subpath leading and trailing slashes stripped", yaml: allowlistYAML, owner: "acme", repo: "widgets", subpath: "/hooks/713429223/", want: []string{"GITHUB_WEBHOOK_SECRET"}},
		{name: "subpath non-boundary prefix not matched", yaml: allowlistYAML, owner: "acme", repo: "widgets", subpath: "hooks-extra"},
		{name: "subpath prefix in middle not matched", yaml: allowlistYAML, owner: "acme", repo: "widgets", subpath: "contents/hooks"},
		{name: "owner wildcard matches repo under owner", yaml: allowlistYAML, owner: "org", repo: "anything", subpath: "hooks", want: []string{"ORG_WILDCARD_SECRET"}},
		{name: "owner wildcard does not match other owner", yaml: allowlistYAML, owner: "other", repo: "anything", subpath: "hooks"},
		{name: "global wildcard * matches any repo", yaml: allowlistYAML, owner: "any", repo: "repo", subpath: "admin/hooks", want: []string{"GLOBAL_SECRET"}},
		{name: "global wildcard */* matches any repo", yaml: allowlistYAML, owner: "any", repo: "repo", subpath: "all/hooks", want: []string{"GLOBAL_STAR_STAR_SECRET"}},
		{name: "unclean prefix in allowlist ignored", yaml: allowlistYAML, owner: "acme", repo: "widgets", subpath: "bad"},
		{name: "path-traversal in subpath rejected", yaml: allowlistYAML, owner: "acme", repo: "widgets", subpath: "hooks/../issues/1/comments"},
		{name: "subpath with fragment rejected", yaml: allowlistYAML, owner: "acme", repo: "widgets", subpath: "hooks/123#frag"},
		{name: "subpath with query rejected", yaml: allowlistYAML, owner: "acme", repo: "widgets", subpath: "hooks/123?query"},
		{name: "empty owner rejected", yaml: allowlistYAML, owner: "", repo: "widgets", subpath: "admin/hooks"},
		{name: "empty repo rejected", yaml: allowlistYAML, owner: "acme", repo: "", subpath: "admin/hooks"},
		{name: "dotdot owner rejected", yaml: allowlistYAML, owner: "..", repo: "widgets", subpath: "admin/hooks"},
		{name: "dotdot repo rejected", yaml: allowlistYAML, owner: "acme", repo: "..", subpath: "admin/hooks"},
		{name: "dot owner rejected", yaml: allowlistYAML, owner: ".", repo: "widgets", subpath: "admin/hooks"},
		{name: "dot repo rejected", yaml: allowlistYAML, owner: "acme", repo: ".", subpath: "admin/hooks"},
		{name: "owner with invalid char rejected", yaml: allowlistYAML, owner: "acme#", repo: "widgets", subpath: "admin/hooks"},
		{name: "repo with invalid char rejected", yaml: allowlistYAML, owner: "acme", repo: "widgets#", subpath: "admin/hooks"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var cd ConfigData
			require.NoError(t, yaml.Unmarshal([]byte(tc.yaml), &cd), "unmarshal")
			cloned := cloneConfigData(&cd)
			got := cloned.PushScan.SecretNamesFor(tc.owner, tc.repo, tc.subpath)
			require.Equal(t, fmt.Sprint(tc.want), fmt.Sprint(got), "SecretNamesFor(%q, %q, %q) = %v, want %v", tc.owner, tc.repo, tc.subpath, got, tc.want)
		})
	}
}

func TestEgressScanConfig_Blocks(t *testing.T) {
	t.Parallel()
	const blocklist = "egress_scan:\n  blocked_mcp:\n    - \" Discord \"\n    - \"github/Add_Issue_Comment\"\n    - \"\"\n    - \"/orphan_tool\"\n"
	tests := []struct {
		name   string
		yaml   string
		server string
		tool   string
		want   bool
	}{
		{name: "absent key blocks nothing", yaml: "model: m\n", server: "discord", tool: "send"},
		{name: "server entry blocks every tool", yaml: blocklist, server: "discord", tool: "discord_send_message", want: true},
		{name: "server entry matches case and whitespace", yaml: blocklist, server: " DISCORD ", tool: "anything", want: true},
		{name: "server/tool entry blocks that tool", yaml: blocklist, server: "GitHub", tool: "add_issue_comment", want: true},
		{name: "server/tool entry leaves sibling tool", yaml: blocklist, server: "github", tool: "get_file_contents"},
		{name: "unlisted server passes", yaml: blocklist, server: "kernel", tool: "browser_type"},
		{name: "empty server never blocked", yaml: blocklist, server: "", tool: "orphan_tool"},
		{name: "server prefix is not a match", yaml: blocklist, server: "discord-mcp", tool: "send"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var cd ConfigData
			require.NoError(t, yaml.Unmarshal([]byte(tc.yaml), &cd), "unmarshal")
			cloned := cloneConfigData(&cd)
			got := cloned.EgressScan.Blocks(tc.server, tc.tool)
			require.Equal(t, tc.want, got, "Blocks(%q, %q) = %t, want %t", tc.server, tc.tool, got, tc.want)
		})
	}
}

func TestGitHubAppConfigFields(t *testing.T) {
	t.Parallel()
	var cd ConfigData
	rawYAML := "github_app_id: \" 12345 \"\ngithub_app_installation_id: \" 67890 \"\ngithub_credential: \" PAT \"\ngit_author_email: \" dev@example.com \"\n"
	require.NoError(t, yaml.Unmarshal([]byte(rawYAML), &cd))
	require.NoError(t, applyEnvironmentOverrides(&cd, mapLookup(map[string]string{
		"GITHUB_APP_PRIVATE_KEY": "dummy-test-app-private-key-material",
	})))
	cloned := cloneConfigData(&cd)
	assert.Equal(t, "12345", cloned.GitHubAppID)
	assert.Equal(t, "67890", cloned.GitHubAppInstallationID)
	assert.Equal(t, "pat", cloned.GitHubCredential)
	assert.Equal(t, "dev@example.com", cloned.GitAuthorEmail)
	assert.Equal(t, "dummy-test-app-private-key-material", cloned.GitHubAppPrivateKey)
	assert.Contains(t, collectCoreTokens(cloned), "dummy-test-app-private-key-material")
}

func TestHindsightConfig_UnmarshalCloneAndRouting(t *testing.T) {
	t.Parallel()
	p := writeTempYAML(t, "hindsight:\n  url: \"  http://hindsight.memory.svc:8888///  \"\n  live_recall: true\n  thoughts_enabled: true\n  bank_id: \"  aerial-default  \"\n  engineering_bank_id: \"  aerial-eng  \"\n  engineering_channel_ids: [\"  111222333  \", \"\", \"   \", \"444555666\", \"111222333\"]\n  recall_types: [\"  Observation  \", \"\", \"world\", \"OBSERVATION\"]\n  max_tokens: 0\n  min_score: 0.85\n  timeout_seconds: 0\nchannels:\n  default:\n    mode: \"threads\"\n")
	cfg, err := LoadConfigFromLookup(mapLookup(nil), p)
	require.NoError(t, err)
	got := cfg.Current().Hindsight
	assert.Equal(t, "http://hindsight.memory.svc:8888", got.URL)
	assert.True(t, got.LiveRecall)
	assert.True(t, got.ThoughtsEnabled)
	assert.Equal(t, "aerial-default", got.BankID)
	assert.Equal(t, "aerial-eng", got.EngineeringBankID)
	assert.Equal(t, []string{"111222333", "444555666"}, got.EngineeringChannelIDs)
	assert.Equal(t, []string{"observation", "world"}, got.RecallTypes)
	assert.Equal(t, DefaultHindsightMaxTokens, got.MaxTokens)
	assert.Equal(t, 0.85, got.MinScore)
	assert.Equal(t, DefaultHindsightTimeoutSeconds, got.TimeoutSeconds)
	assert.Equal(t, 5*time.Second, got.GetTimeout())
	assert.Equal(t, "low", got.Budget)
	for in, want := range map[string]string{"mid": "mid", "HIGH": "high", "bogus": "low", "": "low"} {
		bp := writeTempYAML(t, "hindsight:\n  budget: \""+in+"\"\nchannels:\n  default:\n    mode: \"threads\"\n")
		bc, bErr := LoadConfigFromLookup(mapLookup(nil), bp)
		assert.Equal(t, want, bc.Current().Hindsight.Budget, bErr)
	}
	assert.Equal(t, "mid", cloneConfigData(&ConfigData{Hindsight: HindsightConfig{Budget: "mid"}}).Hindsight.Budget)

	cloned := cloneConfigData(cfg.Current())
	assert.True(t, cloned.Hindsight.ThoughtsEnabled)
	cloned.Hindsight.EngineeringChannelIDs[0] = "mutated"
	cloned.Hindsight.RecallTypes[0] = "mutated"
	assert.Equal(t, "111222333", cfg.Current().Hindsight.EngineeringChannelIDs[0])
	assert.Equal(t, "observation", cfg.Current().Hindsight.RecallTypes[0])

	negYAML := writeTempYAML(t, "hindsight:\n  min_score: -0.5\n  recall_types: [\"  \", \"\"]\n  max_tokens: -10\nchannels:\n  default:\n    mode: \"threads\"\n")
	negCfg, err := LoadConfigFromLookup(mapLookup(nil), negYAML)
	require.NoError(t, err)
	assert.Equal(t, 0.0, negCfg.Current().Hindsight.MinScore)
	assert.Equal(t, []string{"observation"}, negCfg.Current().Hindsight.RecallTypes)
	assert.Equal(t, DefaultHindsightMaxTokens, negCfg.Current().Hindsight.MaxTokens)

	assert.Equal(t, HindsightConfig{
		MentalModelsMaxTokens: DefaultHindsightMentalModelsMaxTokens,
		TimeoutSeconds:        DefaultHindsightTimeoutSeconds,
		MaxTokens:             DefaultHindsightMaxTokens,
		RecallTypes:           []string{"observation"},
		Budget:                DefaultHindsightBudget,
	}, DefaultConfigData().Hindsight)

	base := HindsightConfig{BankID: "default-bank", EngineeringBankID: "eng-bank", EngineeringChannelIDs: []string{"100", "200"}}
	tests := []struct {
		name, parentID, threadID, wantBank string
		cfg                                HindsightConfig
		wantEng                            bool
		wantTimeout                        time.Duration
		wantTypes                          []string
		wantMaxTokens                      int
	}{
		{name: "matches parent channel ID", cfg: base, parentID: "100", threadID: "999", wantBank: "eng-bank", wantEng: true, wantTimeout: 5 * time.Second, wantTypes: []string{"observation"}, wantMaxTokens: 512},
		{name: "matches thread ID", cfg: base, parentID: "555", threadID: "200", wantBank: "eng-bank", wantEng: true, wantTimeout: 5 * time.Second, wantTypes: []string{"observation"}, wantMaxTokens: 512},
		{name: "falls back to default bank", cfg: base, parentID: "555", threadID: "666", wantBank: "default-bank", wantEng: false, wantTimeout: 5 * time.Second, wantTypes: []string{"observation"}, wantMaxTokens: 512},
		{name: "empty eng bank falls back and negative timeout defaults", cfg: HindsightConfig{BankID: "default-bank", EngineeringChannelIDs: []string{"100"}, TimeoutSeconds: -3, MaxTokens: -5}, parentID: "100", wantBank: "default-bank", wantEng: true, wantTimeout: 5 * time.Second, wantTypes: []string{"observation"}, wantMaxTokens: 512},
		{name: "explicit positive values and trimmed IDs", cfg: HindsightConfig{BankID: "  default-bank  ", EngineeringBankID: "  eng-bank  ", EngineeringChannelIDs: []string{"  100  ", ""}, TimeoutSeconds: 12, RecallTypes: []string{"  Observation ", "WORLD"}, MaxTokens: 256}, parentID: " 100 ", wantBank: "eng-bank", wantEng: true, wantTimeout: 12 * time.Second, wantTypes: []string{"observation", "world"}, wantMaxTokens: 256},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.wantBank, tc.cfg.ResolveBankID(tc.parentID, tc.threadID))
			assert.Equal(t, tc.wantEng, tc.cfg.IsEngineeringChannel(tc.parentID, tc.threadID))
			assert.Equal(t, tc.wantTimeout, tc.cfg.GetTimeout())
			assert.Equal(t, tc.wantTypes, tc.cfg.GetRecallTypes())
			assert.Equal(t, tc.wantMaxTokens, tc.cfg.GetMaxTokens())
		})
	}
}
