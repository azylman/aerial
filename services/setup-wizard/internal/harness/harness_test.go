package harness

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

type fakeUpserter struct {
	stored map[string]string
	err    error
}

func (f *fakeUpserter) UpsertSecret(_ context.Context, projectID, env, key, value string) error {
	if f.err != nil {
		return f.err
	}
	if f.stored == nil {
		f.stored = make(map[string]string)
	}
	f.stored[projectID+"/"+env+"/"+key] = value
	return nil
}

func TestSupportedEngines_DefensiveCopy(t *testing.T) {
	t.Parallel()

	engines := SupportedEngines()
	require.NotEmpty(t, engines)
	orig := engines[0].SecretKeys[0]
	engines[0].SecretKeys[0] = "MUTATED"
	require.NotEmpty(t, engines[0].Models)
	origModel := engines[0].Models[0].ID
	engines[0].Models[0].ID = "MUTATED-MODEL"

	again, ok := LookupEngine(engines[0].ID)
	require.True(t, ok)
	assert.Equal(t, orig, again.SecretKeys[0])
	assert.Equal(t, origModel, again.Models[0].ID)
}

func TestMergeDiscoveredModels(t *testing.T) {
	t.Parallel()

	t.Run("preserves default when present in discovered", func(t *testing.T) {
		t.Parallel()
		discovered := []ModelOption{
			{ID: "gemini-4-neon-high", DisplayName: "Gemini 4 Neon (High)"},
			{ID: "gemini-4-neon-medium", DisplayName: "Gemini 4 Neon (Medium)"},
		}
		merged := MergeDiscoveredModels(SupportedEngines(), " AGY ", discovered)
		require.Equal(t, "agy", merged[0].ID)
		assert.Equal(t, "gemini-4-neon-medium", merged[0].DefaultModel)
		assert.Equal(t, discovered, merged[0].Models)

		// Defensive copy check.
		discovered[0].ID = "mutated"
		assert.Equal(t, "gemini-4-neon-high", merged[0].Models[0].ID)
	})

	t.Run("falls back to first discovered when default absent", func(t *testing.T) {
		t.Parallel()
		discovered := []ModelOption{
			{ID: "claude-opus-5", DisplayName: "Claude Opus 5"},
		}
		merged := MergeDiscoveredModels(SupportedEngines(), "claude", discovered)
		assert.Equal(t, "claude-opus-5", merged[1].DefaultModel)
		assert.Equal(t, discovered, merged[1].Models)
	})

	t.Run("empty discovered or unknown engine keeps curated defaults", func(t *testing.T) {
		t.Parallel()
		base := SupportedEngines()
		assert.Equal(t, base, MergeDiscoveredModels(base, "agy", nil))
		assert.Equal(t, base, MergeDiscoveredModels(base, "unknown", []ModelOption{{ID: "m1", DisplayName: "M1"}}))
	})
}

func TestMergeConfigYAML_PreservesUnrelatedKeys(t *testing.T) {
	t.Parallel()

	existing := "timezone: America/Los_Angeles\nsystem_channel: aerial-dev\nengine: agy\nmodel: old-model\n"
	merged, err := MergeEngineConfigYAML(existing, "claude", "claude-sonnet-4-6", true)
	require.NoError(t, err)
	assert.Contains(t, merged, "timezone: America/Los_Angeles")
	assert.Contains(t, merged, "system_channel: aerial-dev")
	assert.Contains(t, merged, "engine: claude")
	assert.Contains(t, merged, "model: claude-sonnet-4-6")

	_, err = MergeEngineConfigYAML(":\tinvalid", "agy", "gemini-4-neon-medium", true)
	require.Error(t, err)
}

func TestMergeEngineConfigYAML_AlignsEffortModelsOnEngineSwitch(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		existing   string
		engine     string
		model      string
		setDefault bool
		wantLow    string
		wantMedium string
	}{
		{
			name:       "switching agy to codex replaces stale gemini effort models",
			existing:   "engine: agy\nmodel: gemini-4-neon-medium\nlow_effort_model: gemini-4-hydrogen-medium\nmedium_effort_model: gemini-4-neon-low\n",
			engine:     "codex",
			model:      "gpt-6-luna",
			setDefault: true,
			wantLow:    "gpt-6-luna",
			wantMedium: "gpt-6-luna",
		},
		{
			name:       "switching agy to claude replaces stale gemini effort models",
			existing:   "engine: agy\nlow_effort_model: gemini-4-hydrogen-medium\nmedium_effort_model: gemini-4-neon-low\n",
			engine:     "claude",
			model:      "claude-sonnet-4-6",
			setDefault: true,
			wantLow:    "claude-sonnet-4-6",
			wantMedium: "claude-sonnet-4-6",
		},
		{
			name:       "uppercase gemini effort models are replaced when switching to claude",
			existing:   "engine: agy\nlow_effort_model: Gemini-4-Hydrogen-Medium\nmedium_effort_model: Gemini-4-Neon-Low\n",
			engine:     "claude",
			model:      "claude-sonnet-4-6",
			setDefault: true,
			wantLow:    "claude-sonnet-4-6",
			wantMedium: "claude-sonnet-4-6",
		},
		{
			name:       "uppercase padded target engine preserves matching claude effort models",
			existing:   "engine: claude\nlow_effort_model: claude-haiku-4-5\nmedium_effort_model: claude-opus-4-6\n",
			engine:     " CLAUDE ",
			model:      "claude-sonnet-4-6",
			setDefault: true,
			wantLow:    "claude-haiku-4-5",
			wantMedium: "claude-opus-4-6",
		},
		{
			name:       "switching claude to agy replaces stale claude effort models",
			existing:   "engine: claude\nmodel: claude-sonnet-4-6\nlow_effort_model: claude-haiku-4-5\nmedium_effort_model: claude-sonnet-4-6\n",
			engine:     "agy",
			model:      "gemini-4-neon-medium",
			setDefault: true,
			wantLow:    "gemini-4-neon-medium",
			wantMedium: "gemini-4-neon-medium",
		},
		{
			name:       "switching agy to muse replaces stale gemini effort models",
			existing:   "engine: agy\nlow_effort_model: gemini-4-hydrogen-medium\nmedium_effort_model: gemini-4-neon-low\n",
			engine:     "muse",
			model:      "muse-spark-1.3-contributor",
			setDefault: true,
			wantLow:    "muse-spark-1.3-contributor",
			wantMedium: "muse-spark-1.3-contributor",
		},
		{
			name:       "switching codex to agy replaces stale gpt effort models",
			existing:   "engine: codex\nlow_effort_model: gpt-6-luna\nmedium_effort_model: o3-mini\n",
			engine:     "agy",
			model:      "gemini-4-neon-medium",
			setDefault: true,
			wantLow:    "gemini-4-neon-medium",
			wantMedium: "gemini-4-neon-medium",
		},
		{
			name:       "same-engine and custom effort models are preserved",
			existing:   "engine: agy\nlow_effort_model: gemini-4-hydrogen-low\nmedium_effort_model: custom-router-model\n",
			engine:     "agy",
			model:      "gemini-4-neon-high",
			setDefault: true,
			wantLow:    "gemini-4-hydrogen-low",
			wantMedium: "custom-router-model",
		},
		{
			name:       "setDefault false leaves effort models untouched",
			existing:   "engine: agy\nlow_effort_model: gemini-4-hydrogen-medium\nmedium_effort_model: gemini-4-neon-low\n",
			engine:     "codex",
			model:      "gpt-6-luna",
			setDefault: false,
			wantLow:    "gemini-4-hydrogen-medium",
			wantMedium: "gemini-4-neon-low",
		},
		{
			name:       "empty effort models are not added",
			existing:   "engine: agy\n",
			engine:     "codex",
			model:      "gpt-6-luna",
			setDefault: true,
			wantLow:    "",
			wantMedium: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := MergeEngineConfigYAML(tc.existing, tc.engine, tc.model, tc.setDefault)
			require.NoError(t, err)
			var parsed struct {
				LowEffortModel    string `yaml:"low_effort_model"`
				MediumEffortModel string `yaml:"medium_effort_model"`
			}
			require.NoError(t, yaml.Unmarshal([]byte(got), &parsed))
			assert.Equal(t, tc.wantLow, parsed.LowEffortModel)
			assert.Equal(t, tc.wantMedium, parsed.MediumEffortModel)
		})
	}
}

func TestMergeConfigYAML_CredentialSources(t *testing.T) {
	t.Parallel()

	type wantSource struct {
		path     string
		disabled bool
	}

	tests := []struct {
		name     string
		existing string
		engine   string
		model    string
		want     map[string]wantSource
	}{
		{
			name:   "agy enables oauth path and disables codex and muse",
			engine: "agy",
			model:  "gemini-4-neon-medium",
			want: map[string]wantSource{
				"oauth": {path: "/local/auth/antigravity-oauth-token"},
				"codex": {disabled: true},
				"muse":  {disabled: true},
			},
		},
		{
			name:   "claude disables all file-backed credential sources",
			engine: "claude",
			model:  "claude-sonnet-4-6",
			want: map[string]wantSource{
				"oauth": {disabled: true},
				"codex": {disabled: true},
				"muse":  {disabled: true},
			},
		},
		{
			name:   "codex enables codex path and disables oauth and muse",
			engine: "codex",
			model:  "gpt-6-luna",
			want: map[string]wantSource{
				"oauth": {disabled: true},
				"codex": {path: "/local/auth/codex-auth.json"},
				"muse":  {disabled: true},
			},
		},
		{
			name:   "muse enables muse path and disables oauth and codex",
			engine: "muse",
			model:  "muse-spark-1.3-contributor",
			want: map[string]wantSource{
				"oauth": {disabled: true},
				"codex": {disabled: true},
				"muse":  {path: "/local/auth/muse-auth.json"},
			},
		},
		{
			name: "switching engine preserves existing non-empty paths and clears disabled on selected",
			existing: "credential_sources:\n" +
				"  oauth:\n" +
				"    path: /custom/oauth-token\n" +
				"  codex:\n" +
				"    disabled: true\n",
			engine: "codex",
			model:  "gpt-6-luna",
			want: map[string]wantSource{
				"oauth": {path: "/custom/oauth-token"},
				"codex": {path: "/local/auth/codex-auth.json"},
				"muse":  {disabled: true},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := MergeEngineConfigYAML(tc.existing, tc.engine, tc.model, true)
			require.NoError(t, err)

			var parsed struct {
				CredentialSources map[string]struct {
					Path     string `yaml:"path"`
					Disabled bool   `yaml:"disabled"`
				} `yaml:"credential_sources"`
			}
			require.NoError(t, yaml.Unmarshal([]byte(got), &parsed))
			for key, want := range tc.want {
				actual, ok := parsed.CredentialSources[key]
				require.True(t, ok, "missing credential_sources.%s", key)
				assert.Equal(t, want.path, actual.Path, "credential_sources.%s.path", key)
				assert.Equal(t, want.disabled, actual.Disabled, "credential_sources.%s.disabled", key)
			}
		})
	}
}

func TestMergeBootstrapConfigYAML_CredentialSources(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		existing  string
		patch     BootstrapConfigPatch
		wantOAuth string
		wantCodex bool
		wantMuse  bool
	}{
		{
			name:      "empty doc defaults all credential sources to disabled",
			existing:  "",
			patch:     BootstrapConfigPatch{Timezone: "America/Los_Angeles"},
			wantOAuth: "",
			wantCodex: true,
			wantMuse:  true,
		},
		{
			name:      "existing agy engine enables oauth path and disables others",
			existing:  "engine: agy\n",
			patch:     BootstrapConfigPatch{Timezone: "America/Los_Angeles"},
			wantOAuth: "/local/auth/antigravity-oauth-token",
			wantCodex: true,
			wantMuse:  true,
		},
		{
			name:      "preserves existing custom oauth path on bootstrap",
			existing:  "engine: claude\ncredential_sources:\n  oauth:\n    path: /custom/oauth\n",
			patch:     BootstrapConfigPatch{Timezone: "UTC"},
			wantOAuth: "/custom/oauth",
			wantCodex: true,
			wantMuse:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, changed, err := MergeBootstrapConfigYAML(tc.existing, tc.patch)
			require.NoError(t, err)
			require.True(t, changed)

			var parsed struct {
				CredentialSources map[string]struct {
					Path     string `yaml:"path"`
					Disabled bool   `yaml:"disabled"`
				} `yaml:"credential_sources"`
			}
			require.NoError(t, yaml.Unmarshal([]byte(got), &parsed))
			assert.Equal(t, tc.wantOAuth, parsed.CredentialSources["oauth"].Path)
			assert.Equal(t, tc.wantOAuth == "", parsed.CredentialSources["oauth"].Disabled)
			assert.Equal(t, tc.wantCodex, parsed.CredentialSources["codex"].Disabled)
			assert.Equal(t, tc.wantMuse, parsed.CredentialSources["muse"].Disabled)
		})
	}
}

func TestMergeBootstrapConfigYAML_EnabledCredentialEngines(t *testing.T) {
	t.Parallel()

	got, changed, err := MergeBootstrapConfigYAML("", BootstrapConfigPatch{
		Timezone:                 "America/Los_Angeles",
		EnabledCredentialEngines: []string{"agy", "CODEX", "muse"},
	})
	require.NoError(t, err)
	require.True(t, changed)

	var parsed struct {
		CredentialSources map[string]struct {
			Path     string `yaml:"path"`
			Disabled bool   `yaml:"disabled"`
		} `yaml:"credential_sources"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(got), &parsed))
	assert.Equal(t, "/local/auth/antigravity-oauth-token", parsed.CredentialSources["oauth"].Path)
	assert.False(t, parsed.CredentialSources["oauth"].Disabled)
	assert.Equal(t, "/local/auth/codex-auth.json", parsed.CredentialSources["codex"].Path)
	assert.False(t, parsed.CredentialSources["codex"].Disabled)
	assert.Equal(t, "/local/auth/muse-auth.json", parsed.CredentialSources["muse"].Path)
	assert.False(t, parsed.CredentialSources["muse"].Disabled)
}

func TestMergeBootstrapConfigYAML_ConfigRepoBlock(t *testing.T) {
	t.Parallel()

	got, changed, err := MergeBootstrapConfigYAML("config_repo:\n  extra: keep\ngithub_app_id: \"1\"\n", BootstrapConfigPatch{
		ConfigRepoOwner:      " myorg ",
		ConfigRepoName:       "my-config",
		GitHubAppID:          42,
		GitHubInstallationID: 77,
	})
	require.NoError(t, err)
	require.True(t, changed)
	var parsed struct {
		ConfigRepo map[string]string `yaml:"config_repo"`
		TopAppID   string            `yaml:"github_app_id"`
		Credential string            `yaml:"github_credential"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(got), &parsed))
	assert.Equal(t, map[string]string{
		"extra": "keep", "owner": "myorg", "name": "my-config",
		"github_app_id": "42", "github_app_installation_id": "77",
	}, parsed.ConfigRepo)
	assert.Equal(t, "1", parsed.TopAppID)
	assert.Equal(t, "app", parsed.Credential)

	_, changed, err = MergeBootstrapConfigYAML(got, BootstrapConfigPatch{ConfigRepoOwner: "myorg", ConfigRepoName: "my-config"})
	require.NoError(t, err)
	assert.False(t, changed)

	fresh, changed, err := MergeBootstrapConfigYAML("config_repo: nope\n", BootstrapConfigPatch{ConfigRepoOwner: "o"})
	require.NoError(t, err)
	assert.True(t, changed)
	assert.Contains(t, fresh, "owner: o")
}

func TestMergeBootstrapConfigYAML(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		existing     string
		patch        BootstrapConfigPatch
		wantChanged  bool
		wantContains []string
		wantErr      bool
	}{
		{
			name:        "empty doc with empty patch is no-op",
			existing:    "",
			patch:       BootstrapConfigPatch{},
			wantChanged: false,
		},
		{
			name:     "empty doc populates github app timezone and admin_users",
			existing: "",
			patch: BootstrapConfigPatch{
				GitHubAppID:          12345,
				GitHubInstallationID: 67890,
				Timezone:             "America/Los_Angeles",
				AdminUser:            "111222333",
			},
			wantChanged: true,
			wantContains: []string{
				"config_repo:",
				`github_app_id: "12345"`,
				`github_app_installation_id: "67890"`,
				"github_credential: app",
				"timezone: America/Los_Angeles",
				`- "111222333"`,
			},
		},
		{
			name:     "preserves unrelated keys and unquoted numeric admin_users",
			existing: "system_channel: aerial-dev\nengine: agy\nadmin_users:\n  - 111222333444555666\n",
			patch: BootstrapConfigPatch{
				GitHubAppID:          42,
				GitHubInstallationID: 99,
				Timezone:             "UTC",
				AdminUser:            "222",
			},
			wantChanged: true,
			wantContains: []string{
				"system_channel: aerial-dev",
				"engine: agy",
				`github_app_id: "42"`,
				`github_app_installation_id: "99"`,
				"github_credential: app",
				"timezone: UTC",
				`- "111222333444555666"`,
				`- "222"`,
			},
		},
		{
			name:     "duplicate unquoted numeric admin user and matching fields report unchanged",
			existing: "config_repo:\n  github_app_id: \"42\"\n  github_app_installation_id: \"99\"\ngithub_credential: app\ntimezone: UTC\nadmin_users:\n  - 111\n",
			patch: BootstrapConfigPatch{
				GitHubAppID:          42,
				GitHubInstallationID: 99,
				Timezone:             "UTC",
				AdminUser:            "111",
			},
			wantChanged: false,
		},
		{
			name:     "scalar admin_users returns error instead of overwriting",
			existing: "admin_users: \"111\"\n",
			patch:    BootstrapConfigPatch{AdminUser: "222"},
			wantErr:  true,
		},
		{
			name:     "unsupported admin_users entry type returns error",
			existing: "admin_users:\n  - {nested: true}\n",
			patch:    BootstrapConfigPatch{AdminUser: "222"},
			wantErr:  true,
		},
		{
			name:     "invalid yaml returns error",
			existing: ":\tinvalid",
			patch:    BootstrapConfigPatch{Timezone: "UTC"},
			wantErr:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, changed, err := MergeBootstrapConfigYAML(tc.existing, tc.patch)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantChanged, changed)
			for _, sub := range tc.wantContains {
				assert.Contains(t, got, sub)
			}
		})
	}
}

func TestMergeBootstrapConfigYAML_SystemChannel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		existing       string
		systemChannel  string
		wantChanged    bool
		wantErr        bool
		wantSysChannel string
		wantChanKey    string
		wantPreserved  string
	}{
		{
			name:           "empty config sets system_channel and default-deny channels",
			existing:       "",
			systemChannel:  "aerial-dev",
			wantChanged:    true,
			wantSysChannel: "aerial-dev",
			wantChanKey:    "aerial-dev",
		},
		{
			name:           "strips leading hash and trims whitespace",
			existing:       "timezone: UTC\n",
			systemChannel:  " #general ",
			wantChanged:    true,
			wantSysChannel: "general",
			wantChanKey:    "general",
		},
		{
			name: "preserves unrelated channel overrides",
			existing: `timezone: UTC
channels:
  other-room:
    mode: thread
    wake_mode: all
`,
			systemChannel:  "aerial-dev",
			wantChanged:    true,
			wantSysChannel: "aerial-dev",
			wantChanKey:    "aerial-dev",
			wantPreserved:  "other-room",
		},
		{
			name: "idempotent when system_channel and channels already match",
			existing: `system_channel: aerial-dev
channels:
  default:
    mode: ignore
  aerial-dev:
    mode: channel
    wake_mode: mention
    ignore_bots: true
`,
			systemChannel:  "aerial-dev",
			wantChanged:    false,
			wantSysChannel: "aerial-dev",
			wantChanKey:    "aerial-dev",
		},
		{
			name: "updates default mode when not ignore",
			existing: `system_channel: aerial-dev
channels:
  default:
    mode: channel
  aerial-dev:
    mode: channel
    wake_mode: mention
    ignore_bots: true
`,
			systemChannel:  "aerial-dev",
			wantChanged:    true,
			wantSysChannel: "aerial-dev",
			wantChanKey:    "aerial-dev",
		},
		{
			name:          "non-map channels returns error",
			existing:      "channels: invalid\n",
			systemChannel: "aerial-dev",
			wantErr:       true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, changed, err := MergeBootstrapConfigYAML(tc.existing, BootstrapConfigPatch{
				SystemChannel: tc.systemChannel,
			})
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantChanged, changed)

			var parsed struct {
				SystemChannel string                    `yaml:"system_channel"`
				Channels      map[string]map[string]any `yaml:"channels"`
			}
			require.NoError(t, yaml.Unmarshal([]byte(got), &parsed))
			assert.Equal(t, tc.wantSysChannel, parsed.SystemChannel)
			assert.Equal(t, map[string]any{"mode": "ignore"}, parsed.Channels["default"])
			assert.Equal(t, map[string]any{
				"mode":        "channel",
				"wake_mode":   "mention",
				"ignore_bots": true,
			}, parsed.Channels[tc.wantChanKey])
			if tc.wantPreserved != "" {
				assert.Equal(t, map[string]any{
					"mode":      "thread",
					"wake_mode": "all",
				}, parsed.Channels[tc.wantPreserved])
			}
		})
	}
}

func TestValidateEngineConfig(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		engine    string
		model     string
		wantID    string
		wantModel string
		wantErr   string
	}{
		{
			name:      "agy default model",
			engine:    "agy",
			model:     "",
			wantID:    "agy",
			wantModel: "gemini-4-neon-medium",
		},
		{
			name:      "claude custom model trimmed",
			engine:    " CLAUDE ",
			model:     " claude-opus-4-6 ",
			wantID:    "claude",
			wantModel: "claude-opus-4-6",
		},
		{
			name:    "unsupported engine",
			engine:  "unknown",
			wantErr: "unsupported engine",
		},
		{
			name:    "model with whitespace",
			engine:  "agy",
			model:   "gemini 2.5",
			wantErr: "must not contain whitespace",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			spec, model, err := ValidateEngineConfig(tc.engine, tc.model)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantID, spec.ID)
			assert.Equal(t, tc.wantModel, model)
		})
	}
}

func TestSaveEngineCredentials_Success(t *testing.T) {
	t.Parallel()

	upserter := &fakeUpserter{}
	res, err := SaveEngineCredentials(t.Context(), upserter, "proj-123", SaveCredentialsRequest{
		Engine:     "agy",
		Model:      "gemini-4-neon-low",
		SetDefault: true,
		Secrets: map[string]string{
			"GEMINI_HARNESS_API_KEY": "secret-val-1",
		},
	})
	require.NoError(t, err)
	assert.Equal(t, "agy", res.Engine)
	assert.Equal(t, "gemini-4-neon-low", res.Model)
	assert.Equal(t, []string{"GEMINI_HARNESS_API_KEY"}, res.StoredKeys)
	assert.True(t, res.PatchNeeded)
	assert.Contains(t, res.ConfigPatch["config.yaml"], "engine: agy")
	assert.Contains(t, res.ConfigPatch["config.yaml"], "model: gemini-4-neon-low")
	assert.Equal(t, "secret-val-1", upserter.stored["proj-123/default/GEMINI_HARNESS_API_KEY"])
}

func TestSaveEngineCredentials_NoPatchWhenNotDefault(t *testing.T) {
	t.Parallel()

	upserter := &fakeUpserter{}
	res, err := SaveEngineCredentials(t.Context(), upserter, "proj-123", SaveCredentialsRequest{
		Engine:      "claude",
		Environment: "staging",
		SetDefault:  false,
		Secrets: map[string]string{
			"CLAUDE_CODE_OAUTH_TOKEN": "tok-123",
		},
	})
	require.NoError(t, err)
	assert.False(t, res.PatchNeeded)
	assert.Empty(t, res.ConfigPatch)
	assert.Equal(t, "tok-123", upserter.stored["proj-123/staging/CLAUDE_CODE_OAUTH_TOKEN"])
}

func TestSaveEngineCredentials_FileBasedEnginesRequirePatchWhenNotDefault(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		engine          string
		secretKey       string
		wantPatchNeeded bool
		wantPath        string
	}{
		{
			name:            "agy requires credential_sources patch even when not default",
			engine:          "agy",
			secretKey:       "ANTIGRAVITY_OAUTH_TOKEN",
			wantPatchNeeded: true,
			wantPath:        "/local/auth/antigravity-oauth-token",
		},
		{
			name:            "codex requires credential_sources patch even when not default",
			engine:          "codex",
			secretKey:       "CODEX_AUTH_JSON",
			wantPatchNeeded: true,
			wantPath:        "/local/auth/codex-auth.json",
		},
		{
			name:            "muse requires credential_sources patch even when not default",
			engine:          "muse",
			secretKey:       "MUSE_AUTH_JSON",
			wantPatchNeeded: true,
			wantPath:        "/local/auth/muse-auth.json",
		},
		{
			name:            "claude uses env var and does not require patch when not default",
			engine:          "claude",
			secretKey:       "CLAUDE_CODE_OAUTH_TOKEN",
			wantPatchNeeded: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			upserter := &fakeUpserter{}
			res, err := SaveEngineCredentials(t.Context(), upserter, "proj-123", SaveCredentialsRequest{
				Engine:     tc.engine,
				SetDefault: false,
				Secrets:    map[string]string{tc.secretKey: "secret-value"},
			})
			require.NoError(t, err)
			assert.Equal(t, tc.wantPatchNeeded, res.PatchNeeded)
			if !tc.wantPatchNeeded {
				assert.Empty(t, res.ConfigPatch)
				return
			}
			cfg := res.ConfigPatch["config.yaml"]
			assert.Contains(t, cfg, tc.wantPath)
			assert.NotContains(t, cfg, "engine:")
			assert.NotContains(t, cfg, "model:")
		})
	}
}

func TestMergeEngineConfigYAML_PreserveDefaultWhenSetDefaultFalse(t *testing.T) {
	t.Parallel()

	existing := "engine: claude\nmodel: claude-sonnet-4-6\ncredential_sources:\n  oauth:\n    path: /local/auth/antigravity-oauth-token\n  codex:\n    disabled: true\n  muse:\n    disabled: true\n"
	merged, err := MergeEngineConfigYAML(existing, "codex", "gpt-6-luna", false)
	require.NoError(t, err)

	var parsed struct {
		Engine            string `yaml:"engine"`
		Model             string `yaml:"model"`
		CredentialSources map[string]struct {
			Path     string `yaml:"path"`
			Disabled bool   `yaml:"disabled"`
		} `yaml:"credential_sources"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(merged), &parsed))
	assert.Equal(t, "claude", parsed.Engine)
	assert.Equal(t, "claude-sonnet-4-6", parsed.Model)
	assert.Equal(t, "/local/auth/antigravity-oauth-token", parsed.CredentialSources["oauth"].Path)
	assert.False(t, parsed.CredentialSources["oauth"].Disabled)
	assert.Equal(t, "/local/auth/codex-auth.json", parsed.CredentialSources["codex"].Path)
	assert.False(t, parsed.CredentialSources["codex"].Disabled)
	assert.True(t, parsed.CredentialSources["muse"].Disabled)
}

func TestSaveEngineCredentials_ValidationErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		nilClient bool
		projectID string
		req       SaveCredentialsRequest
		wantErr   string
	}{
		{
			name:      "nil client",
			nilClient: true,
			projectID: "proj-1",
			req:       SaveCredentialsRequest{Engine: "agy", Secrets: map[string]string{"GEMINI_HARNESS_API_KEY": "k"}},
			wantErr:   "infisical client is required",
		},
		{
			name:      "empty projectID",
			projectID: " ",
			req:       SaveCredentialsRequest{Engine: "agy", Secrets: map[string]string{"GEMINI_HARNESS_API_KEY": "k"}},
			wantErr:   "projectID is required",
		},
		{
			name:      "unsupported engine",
			projectID: "proj-1",
			req:       SaveCredentialsRequest{Engine: "bad", Secrets: map[string]string{"K": "V"}},
			wantErr:   "unsupported engine",
		},
		{
			name:      "no secrets",
			projectID: "proj-1",
			req:       SaveCredentialsRequest{Engine: "agy"},
			wantErr:   "at least one secret value is required",
		},
		{
			name:      "disallowed secret key",
			projectID: "proj-1",
			req:       SaveCredentialsRequest{Engine: "claude", Secrets: map[string]string{"GEMINI_HARNESS_API_KEY": "k"}},
			wantErr:   "not valid for engine",
		},
		{
			name:      "empty secret value",
			projectID: "proj-1",
			req:       SaveCredentialsRequest{Engine: "claude", Secrets: map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "  "}},
			wantErr:   "must not be empty",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var client SecretUpserter
			if !tc.nilClient {
				client = &fakeUpserter{}
			}
			_, err := SaveEngineCredentials(t.Context(), client, tc.projectID, tc.req)
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestSaveEngineCredentials_UpsertFailure(t *testing.T) {
	t.Parallel()

	upserter := &fakeUpserter{err: errors.New("infisical unavailable")}
	_, err := SaveEngineCredentials(t.Context(), upserter, "proj-1", SaveCredentialsRequest{
		Engine:  "codex",
		Secrets: map[string]string{"CODEX_AUTH_JSON": `{"token":"abc"}`},
	})
	require.Error(t, err)
	assert.ErrorContains(t, err, "infisical unavailable")
}
