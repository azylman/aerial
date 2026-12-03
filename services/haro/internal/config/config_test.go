package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/sanitizer"
)

func TestResolveConfigPath(t *testing.T) {
	tmpDir := t.TempDir()
	validLocal, emptyLocal, nonExistent := filepath.Join(tmpDir, "valid.yaml"), filepath.Join(tmpDir, "empty.yaml"), filepath.Join(tmpDir, "missing.yaml")
	fallbackFile := filepath.Join(tmpDir, "haro.yaml")
	require.NoError(t, os.WriteFile(validLocal, []byte("port: '4004'\n"), 0o644), "write valid.yaml")
	require.NoError(t, os.WriteFile(emptyLocal, []byte{}, 0o644), "write empty.yaml")
	require.NoError(t, os.WriteFile(fallbackFile, []byte("port: '4004'\n"), 0o644), "write haro.yaml")

	fallback := "/config/haro.yaml"
	tests := []struct {
		name         string
		envVal       string
		localPath    string
		fallbackPath string
		want         string
	}{
		{"env override takes precedence", "/custom/override.yaml", validLocal, fallback, "/custom/override.yaml"},
		{"local config non-empty exists", "", validLocal, fallback, validLocal},
		{"local config empty falls back to fallbackFile", "", emptyLocal, fallbackFile, fallbackFile},
		{"local config missing falls back to fallbackFile", "", nonExistent, fallbackFile, fallbackFile},
		{"fallback missing falls back to default", "", nonExistent, fallback, fallback},
		{"fallback empty falls back to defaultConfigPath", "", nonExistent, "", defaultConfigPath},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CONFIG_PATH", tc.envVal)
			oldLocal := localConfigPath
			localConfigPath = tc.localPath
			defer func() {
				localConfigPath = oldLocal
			}()

			assert.Equal(t, tc.want, ResolveConfigPath(tc.fallbackPath), "ResolveConfigPath(%q)", tc.fallbackPath)
		})
	}
}

func TestLoadConfigFile(t *testing.T) {
	tmpDir := t.TempDir()
	validPath, noPortPath, noTZPath, malformedPath := filepath.Join(tmpDir, "valid.yaml"), filepath.Join(tmpDir, "no_port.yaml"), filepath.Join(tmpDir, "no_tz.yaml"), filepath.Join(tmpDir, "malformed.yaml")
	extraPath := filepath.Join(tmpDir, "extra.yaml")
	require.NoError(t, os.WriteFile(validPath, []byte("port: '4005'\ntimezone: 'America/Chicago'\neri_url: 'http://eri:8080'\nvanadis_url: 'http://vanadis:8080'\n"), 0o644), "write valid.yaml")
	require.NoError(t, os.WriteFile(extraPath, []byte("port: '4005'\ntimezone: 'America/Chicago'\neri_url: 'http://eri:8080'\nvanadis_url: 'http://vanadis:8080'\nextra_event_sources:\n  - ' Custom_Source '\n  - ''\n  - 'custom_source'\n"), 0o644), "write extra.yaml")
	require.NoError(t, os.WriteFile(noPortPath, []byte("timezone: 'America/Chicago'\neri_url: 'http://eri:8080'\nvanadis_url: 'http://vanadis:8080'\n"), 0o644), "write no_port.yaml")
	require.NoError(t, os.WriteFile(noTZPath, []byte("port: '4005'\neri_url: 'http://eri:8080'\nvanadis_url: 'http://vanadis:8080'\n"), 0o644), "write no_tz.yaml")
	require.NoError(t, os.WriteFile(malformedPath, []byte("port: [unclosed"), 0o644), "write malformed.yaml")

	tests := []struct {
		name        string
		path        string
		dbURL       string
		envPassword string
		envAuth     string
		wantErr     bool
		wantPort    string
		wantTZ      string
		wantDB      string
		wantSources int
		wantAuth    bool
	}{
		{"valid config", validPath, "postgres://user:pass@host:5432/db", "", "", false, "4005", "America/Chicago", "postgres://user:pass@host:5432/db", 0, false},
		{"valid config with extra_event_sources", extraPath, "postgres://user:pass@host:5432/db", "", "", false, "4005", "America/Chicago", "postgres://user:pass@host:5432/db", 1, false},
		{"empty dbURL falls back to decomposed POSTGRES_PASSWORD", validPath, "", "secretpass", "", false, "4005", "America/Chicago", "postgres://aerial:secretpass@postgres:5432/aerial?sslmode=disable", 0, false},
		{"valid K8S_AUTH_ENABLED true overrides yaml", validPath, "postgres://user:pass@host:5432/db", "", "true", false, "4005", "America/Chicago", "postgres://user:pass@host:5432/db", 0, true},
		{"invalid K8S_AUTH_ENABLED returns error", validPath, "postgres://user:pass@host:5432/db", "", "not-a-bool", true, "", "", "", 0, false},
		{"missing file", filepath.Join(tmpDir, "missing.yaml"), "postgres://localhost/db", "", "", true, "", "", "", 0, false},
		{"malformed yaml", malformedPath, "postgres://localhost/db", "", "", true, "", "", "", 0, false},
		{"missing port", noPortPath, "postgres://localhost/db", "", "", true, "", "", "", 0, false},
		{"missing timezone", noTZPath, "postgres://localhost/db", "", "", true, "", "", "", 0, false},
		{"empty dbURL", validPath, "", "", "", true, "", "", "", 0, false},
		{"empty path", "", "postgres://localhost/db", "", "", true, "", "", "", 0, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ERI_URL", "")
			t.Setenv("VANADIS_URL", "")
			t.Setenv("DATABASE_URL", "")
			t.Setenv("POSTGRES_URL", "")
			t.Setenv("POSTGRES_HOST", "")
			t.Setenv("POSTGRES_PORT", "")
			t.Setenv("POSTGRES_USER", "")
			t.Setenv("POSTGRES_PASSWORD", tc.envPassword)
			t.Setenv("POSTGRES_DB", "")
			t.Setenv("K8S_AUTH_ENABLED", tc.envAuth)

			cfg, err := LoadConfigFile(tc.path, tc.dbURL)
			require.Equal(t, tc.wantErr, err != nil, "LoadConfigFile() err = %v, wantErr = %v", err, tc.wantErr)
			if !tc.wantErr {
				require.Equal(t, tc.wantPort, cfg.Port, "unexpected config: %+v", cfg)
				require.Equal(t, tc.wantTZ, cfg.Timezone, "unexpected config: %+v", cfg)
				require.Equal(t, tc.wantDB, cfg.DatabaseURL, "unexpected config: %+v", cfg)
				require.Len(t, cfg.ExtraEventSources, tc.wantSources, "unexpected config: %+v", cfg)
				require.Equal(t, tc.wantAuth, cfg.Auth.Enabled, "unexpected config: %+v", cfg)
			}
		})
	}
}

func writeTestConfigs(t *testing.T, tmpDir string) (pathWithBoth, pathWithoutEri, pathWithoutVanadis, pathWithRestate string) {
	t.Helper()
	pathWithBoth = filepath.Join(tmpDir, "with_both.yaml")
	pathWithoutEri = filepath.Join(tmpDir, "without_eri.yaml")
	pathWithoutVanadis = filepath.Join(tmpDir, "without_vanadis.yaml")
	pathWithRestate = filepath.Join(tmpDir, "with_restate.yaml")
	for _, f := range []struct {
		path    string
		content string
	}{
		{pathWithBoth, "port: '4005'\ntimezone: 'UTC'\neri_url: 'http://yaml.eri:8088/'\nvanadis_url: 'http://yaml.vanadis:4025/'\n"},
		{pathWithoutEri, "port: '4005'\ntimezone: 'UTC'\nvanadis_url: 'http://yaml.vanadis:8080'\n"},
		{pathWithoutVanadis, "port: '4005'\ntimezone: 'UTC'\neri_url: 'http://yaml.eri:8080'\n"},
		{pathWithRestate, "port: '4005'\ntimezone: 'UTC'\neri_url: 'http://yaml.eri:8088/'\nvanadis_url: 'http://yaml.vanadis:4025/'\nrestate_url: 'http://yaml.restate:8080/'\nagent_name: 'agent-alpha'\n"},
	} {
		require.NoError(t, os.WriteFile(f.path, []byte(f.content), 0o644), "write %s", f.path)
	}
	return
}

func TestLoadConfig_URLResolution(t *testing.T) {
	tmpDir := t.TempDir()
	pathWithBoth, pathWithoutEri, pathWithoutVanadis, pathWithRestate := writeTestConfigs(t, tmpDir)

	tests := []struct {
		name             string
		path             string
		env              map[string]string
		wantErr          bool
		wantEriURL       string
		wantVanadisURL   string
		wantRestateURL   string
		wantRestatePort  string
		wantRestateAdmin string
		wantRestateAdv   string
		wantAgentName    string
	}{
		{
			name:             "env eri url takes precedence over yaml",
			path:             pathWithBoth,
			env:              map[string]string{"ERI_URL": "http://eri.aerial:9001/"},
			wantEriURL:       "http://eri.aerial:9001",
			wantVanadisURL:   "http://yaml.vanadis:4025",
			wantRestateURL:   "http://restate.aerial:8080",
			wantRestatePort:  "9080",
			wantRestateAdmin: "http://restate.aerial:9070",
			wantRestateAdv:   "http://haro.default.svc.cluster.local:9080",
			wantAgentName:    "aerial",
		},
		{
			name:             "env vanadis url takes precedence over yaml",
			path:             pathWithBoth,
			env:              map[string]string{"VANADIS_URL": "http://env.vanadis:4025/"},
			wantEriURL:       "http://yaml.eri:8088",
			wantVanadisURL:   "http://env.vanadis:4025",
			wantRestateURL:   "http://restate.aerial:8080",
			wantRestatePort:  "9080",
			wantRestateAdmin: "http://restate.aerial:9070",
			wantRestateAdv:   "http://haro.default.svc.cluster.local:9080",
			wantAgentName:    "aerial",
		},
		{
			name:             "yaml urls used when env empty",
			path:             pathWithBoth,
			wantEriURL:       "http://yaml.eri:8088",
			wantVanadisURL:   "http://yaml.vanadis:4025",
			wantRestateURL:   "http://restate.aerial:8080",
			wantRestatePort:  "9080",
			wantRestateAdmin: "http://restate.aerial:9070",
			wantRestateAdv:   "http://haro.default.svc.cluster.local:9080",
			wantAgentName:    "aerial",
		},
		{
			name:             "restate url and agent name loaded from yaml",
			path:             pathWithRestate,
			wantEriURL:       "http://yaml.eri:8088",
			wantVanadisURL:   "http://yaml.vanadis:4025",
			wantRestateURL:   "http://yaml.restate:8080",
			wantRestatePort:  "9080",
			wantRestateAdmin: "http://restate.aerial:9070",
			wantRestateAdv:   "http://haro.default.svc.cluster.local:9080",
			wantAgentName:    "agent-alpha",
		},
		{
			name: "env restate url and agent name take precedence over yaml",
			path: pathWithRestate,
			env: map[string]string{
				"RESTATE_INGRESS_URL":   "http://env.restate:8080/",
				"RESTATE_PORT":          "9099",
				"RESTATE_ADMIN_URL":     "http://admin.restate:9070/",
				"RESTATE_ADVERTISE_URL": "http://adv.restate:9080/",
				"AGENT_NAME":            "agent-beta",
			},
			wantEriURL:       "http://yaml.eri:8088",
			wantVanadisURL:   "http://yaml.vanadis:4025",
			wantRestateURL:   "http://env.restate:8080",
			wantRestatePort:  "9099",
			wantRestateAdmin: "http://admin.restate:9070",
			wantRestateAdv:   "http://adv.restate:9080",
			wantAgentName:    "agent-beta",
		},
		{
			name:    "missing eri url returns error",
			path:    pathWithoutEri,
			wantErr: true,
		},
		{
			name:    "missing vanadis url returns error",
			path:    pathWithoutVanadis,
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("ERI_URL", tc.env["ERI_URL"])
			t.Setenv("VANADIS_URL", tc.env["VANADIS_URL"])
			t.Setenv("RESTATE_INGRESS_URL", tc.env["RESTATE_INGRESS_URL"])
			t.Setenv("RESTATE_PORT", tc.env["RESTATE_PORT"])
			t.Setenv("RESTATE_ADMIN_URL", tc.env["RESTATE_ADMIN_URL"])
			t.Setenv("RESTATE_ADVERTISE_URL", tc.env["RESTATE_ADVERTISE_URL"])
			t.Setenv("AGENT_NAME", tc.env["AGENT_NAME"])
			dbURL := "postgres://localhost/db"
			if val, ok := tc.env["DATABASE_URL"]; ok {
				dbURL = val
			}
			t.Setenv("DATABASE_URL", dbURL)
			t.Setenv("POSTGRES_URL", "")
			t.Setenv("POSTGRES_HOST", "")
			t.Setenv("POSTGRES_PORT", "")
			t.Setenv("POSTGRES_USER", "")
			t.Setenv("POSTGRES_PASSWORD", "")
			t.Setenv("POSTGRES_DB", "")

			cfg, err := LoadConfig(tc.path)
			require.Equal(t, tc.wantErr, err != nil, "LoadConfig() err = %v, wantErr = %v", err, tc.wantErr)
			if !tc.wantErr {
				assert.Equal(t, tc.wantEriURL, cfg.EriURL, "cfg.EriURL")
				assert.Equal(t, tc.wantVanadisURL, cfg.VanadisURL, "cfg.VanadisURL")
				assert.Equal(t, tc.wantRestateURL, cfg.RestateURL, "cfg.RestateURL")
				assert.Equal(t, tc.wantRestatePort, cfg.RestatePort, "cfg.RestatePort")
				assert.Equal(t, tc.wantRestateAdmin, cfg.RestateAdminURL, "cfg.RestateAdminURL")
				assert.Equal(t, tc.wantRestateAdv, cfg.RestateAdvertiseURL, "cfg.RestateAdvertiseURL")
				assert.Equal(t, tc.wantAgentName, cfg.AgentName, "cfg.AgentName")
			}
		})
	}
}

func TestRegisterConfigTokens_TableDriven(t *testing.T) {
	tempDir := t.TempDir()
	secretsDir := filepath.Join(tempDir, "shared_secrets")
	require.NoError(t, os.MkdirAll(secretsDir, 0o755), "failed to create secrets dir")
	require.NoError(t, os.WriteFile(filepath.Join(secretsDir, "DISCORD_TOKEN"), []byte("shared_bot_token_secret"), 0o600), "write DISCORD_TOKEN")

	oldPath := sanitizer.DefaultSharedSecretsPath
	sanitizer.DefaultSharedSecretsPath = secretsDir
	t.Cleanup(func() { sanitizer.DefaultSharedSecretsPath = oldPath })

	tests := []struct {
		name         string
		cfg          *Config
		envVars      map[string]string
		input        string
		shouldRedact []string
	}{
		{
			name: "database and nats passwords registered from config and env",
			cfg: &Config{
				DatabaseURL: "postgres://user:db_cfg_pass@host:5432/db",
				NATSURL:     "nats://natsuser:nats_cfg_pass@nats:4222",
			},
			envVars: map[string]string{
				"POSTGRES_PASSWORD": "env_pg_password_99",
				"GITHUB_PAT":        "ghp_" + "test_token_from_env_123",
			},
			input: "Connecting with db_cfg_pass and nats_cfg_pass and env_pg_password_99 and " + "ghp_" + "test_token_from_env_123 and shared_bot_token_secret",
			shouldRedact: []string{
				"db_cfg_pass",
				"nats_cfg_pass",
				"env_pg_password_99",
				"ghp_" + "test_token_from_env_123",
				"shared_bot_token_secret",
			},
		},
		{
			name: "nil config registers env and shared secrets safely",
			cfg:  nil,
			envVars: map[string]string{
				"POSTGRES_PASSWORD": "standalone_pg_pass",
			},
			input: "Leak standalone_pg_pass and shared_bot_token_secret",
			shouldRedact: []string{
				"standalone_pg_pass",
				"shared_bot_token_secret",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sanitizer.ResetSensitiveTokensForTest()
			defer sanitizer.ResetSensitiveTokensForTest()

			for k, v := range tc.envVars {
				t.Setenv(k, v)
			}

			RegisterConfigTokens(tc.cfg)
			got := sanitizer.SanitizeString(tc.input)

			for _, redacted := range tc.shouldRedact {
				assert.NotContains(t, got, redacted)
			}
		})
	}
}
