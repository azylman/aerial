package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeE164(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{name: "already e164", raw: "+15105550199", want: "+15105550199"},
		{name: "us 10 digit formatted", raw: "(510) 555-0199", want: "+15105550199"},
		{name: "us 11 digit leading 1", raw: "1-510-555-0199", want: "+15105550199"},
		{name: "international with spaces", raw: "+44 20 7183 8750", want: "+442071838750"},
		{name: "with dots", raw: "1.510.555.0199", want: "+15105550199"},
		{name: "with slashes", raw: "510/555/0199", want: "+15105550199"},
		{name: "invalid short digits", raw: "123", wantErr: true},
		{name: "invalid empty", raw: "", wantErr: true},
		{name: "invalid letters", raw: "+1510555abcd", wantErr: true},
		{name: "invalid letters 10 digit", raw: "510-555-abcd", wantErr: true},
		{name: "invalid letters 11 digit", raw: "1-510-555-abcd", wantErr: true},
		{name: "invalid zero country code", raw: "+0123456789", wantErr: true},
		{name: "invalid too long", raw: "+1234567890123456", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := NormalizeE164(tc.raw)
			if tc.wantErr {
				require.Error(t, err, "NormalizeE164(%q)", tc.raw)
			} else {
				require.NoError(t, err, "NormalizeE164(%q)", tc.raw)
			}
			require.Equal(t, tc.want, got, "NormalizeE164(%q)", tc.raw)
		})
	}
}

func TestResolveConfigPath(t *testing.T) {
	tmpDir := t.TempDir()
	validLocal := filepath.Join(tmpDir, "local_valid.yaml")
	require.NoError(t, os.WriteFile(validLocal, []byte("port: '4019'\n"), 0o644), "WriteFile(validLocal)")
	emptyLocal := filepath.Join(tmpDir, "local_empty.yaml")
	require.NoError(t, os.WriteFile(emptyLocal, []byte(""), 0o644), "WriteFile(emptyLocal)")
	nonExistent := filepath.Join(tmpDir, "nonexistent.yaml")
	fallbackFile := filepath.Join(tmpDir, "fallback.yaml")
	require.NoError(t, os.WriteFile(fallbackFile, []byte("port: '4019'\n"), 0o644), "WriteFile(fallbackFile)")

	fallback := "/config/prospera.yaml"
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
		{"fallback empty falls back to DefaultConfigPath", "", nonExistent, "", DefaultConfigPath},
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

type loadConfigFileValidCase struct {
	name   string
	path   string
	env    map[string]string
	nilEnv bool
	want   Config
}

func TestLoadConfigFile_TableDriven(t *testing.T) {
	tmpDir := t.TempDir()
	paths := setupLoadConfigFileFixtures(t, tmpDir)
	tests := append(loadConfigValidBaseCases(paths), loadConfigValidOverrideCases(paths)...)

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runLoadConfigFileCase(t, tc)
		})
	}
}

func setupLoadConfigFileFixtures(t *testing.T, tmpDir string) map[string]string {
	t.Helper()
	validYAML := `
port: "4019"
eri_url: "http://eri.aerial"
google_mcp_url: "http://google-mcp.aerial/mcp"
coven_url: "http://coven.aerial"
whisper_url: "http://voice.aerial"
default_discord_channel: "prospera"
twilio_account_sid: "AC1234567890"
twilio_from_number: "+15105550100"
public_webhook_base_url: "https://webhooks.example.com/"
gemini_live_model: "gemini-3.8-live"
gemini_fallback_model: "gemini-3.1-flash-live-preview"
gemini_voice_name: "Kore"
callback_window_minutes: 10080
max_concurrent_calls: 2
`
	files := map[string]string{
		"valid":               validYAML,
		"bad":                 `port: [unclosed`,
		"missing_port":        strings.Replace(validYAML, `port: "4019"`, `port: ""`, 1),
		"missing_brain":       strings.Replace(validYAML, `eri_url: "http://eri.aerial"`, `eri_url: ""`, 1),
		"eri":                 strings.Replace(validYAML, `eri_url: "http://eri.aerial"`, `eri_url: "http://eri-prospera.aerial"`, 1),
		"missing_google":      strings.Replace(validYAML, `google_mcp_url: "http://google-mcp.aerial/mcp"`, `google_mcp_url: ""`, 1),
		"missing_coven":       strings.Replace(validYAML, `coven_url: "http://coven.aerial"`, `coven_url: ""`, 1),
		"missing_whisper":     strings.Replace(validYAML, `whisper_url: "http://voice.aerial"`, `whisper_url: ""`, 1),
		"missing_channel":     strings.Replace(validYAML, `default_discord_channel: "prospera"`, `default_discord_channel: ""`, 1),
		"missing_twilio_sid":  strings.Replace(validYAML, `twilio_account_sid: "AC1234567890"`, `twilio_account_sid: ""`, 1),
		"missing_twilio_from": strings.Replace(validYAML, `twilio_from_number: "+15105550100"`, `twilio_from_number: ""`, 1),
		"missing_webhook":     strings.Replace(validYAML, `public_webhook_base_url: "https://webhooks.example.com/"`, `public_webhook_base_url: ""`, 1),
		"http_webhook":        strings.Replace(validYAML, `public_webhook_base_url: "https://webhooks.example.com/"`, `public_webhook_base_url: "http://webhooks.example.com"`, 1),
		"bare_https_webhook":  strings.Replace(validYAML, `public_webhook_base_url: "https://webhooks.example.com/"`, `public_webhook_base_url: "https://"`, 1),
		"missing_live":        strings.Replace(validYAML, `gemini_live_model: "gemini-3.8-live"`, `gemini_live_model: ""`, 1),
		"missing_fallback":    strings.Replace(validYAML, `gemini_fallback_model: "gemini-3.1-flash-live-preview"`, `gemini_fallback_model: ""`, 1),
		"missing_voice":       strings.Replace(validYAML, `gemini_voice_name: "Kore"`, `gemini_voice_name: ""`, 1),
		"bad_window":          strings.Replace(validYAML, `callback_window_minutes: 10080`, `callback_window_minutes: 0`, 1),
		"bad_calls":           strings.Replace(validYAML, `max_concurrent_calls: 2`, `max_concurrent_calls: 0`, 1),
		"twilio": strings.Replace(
			strings.Replace(validYAML, `twilio_account_sid: "AC1234567890"`, `twilio_account_sid: "AC_from_yaml"`, 1),
			`twilio_from_number: "+15105550100"`, `twilio_from_number: "(510) 555-0999"`, 1,
		),
		"bad_twilio": strings.Replace(validYAML, `twilio_from_number: "+15105550100"`, `twilio_from_number: "not-a-number"`, 1),
		"nats": validYAML + `nats_url: "nats://nats.aerial:4222"
`,
		"restate": validYAML + `restate_port: "9081"
restate_ingress_url: "http://restate-custom.aerial:8080"
restate_admin_url: "http://restate-custom.aerial:9070"
restate_advertise_url: "http://prospera-custom:9080"
`,
	}

	paths := make(map[string]string, len(files))
	for name, content := range files {
		path := filepath.Join(tmpDir, name+".yaml")
		require.NoError(t, os.WriteFile(path, []byte(content), 0o644), "failed to write %s.yaml", name)
		paths[name] = path
	}
	return paths
}

func loadConfigValidBaseCases(paths map[string]string) []loadConfigFileValidCase {
	return []loadConfigFileValidCase{
		{
			name: "valid complete configuration",
			path: paths["valid"],
			env: map[string]string{
				"DATABASE_URL":           "postgres://user:pass@localhost:5432/testdb",
				"GEMINI_HARNESS_API_KEY": "key-123",
				"TWILIO_AUTH_TOKEN":      "tok-123",
				"ALLOW_FROM":             "+15105550101, +15105550102",
			},
			want: Config{
				Port:                  "4019",
				DatabaseURL:           "postgres://user:pass@localhost:5432/testdb",
				TwilioAccountSID:      "AC1234567890",
				TwilioAuthToken:       "tok-123",
				TwilioFromNumber:      "+15105550100",
				PublicWebhookBaseURL:  "https://webhooks.example.com",
				GeminiAPIKey:          "key-123",
				GeminiLiveModel:       "gemini-3.8-live",
				GeminiFallbackModel:   "gemini-3.1-flash-live-preview",
				GeminiVoiceName:       "Kore",
				BrainURL:              "http://eri.aerial",
				GoogleMCPURL:          "http://google-mcp.aerial/mcp",
				CovenURL:              "http://coven.aerial",
				WhisperURL:            "http://voice.aerial",
				DefaultDiscordChannel: "prospera",
				CallbackWindowMinutes: 10080,
				MaxConcurrentCalls:    2,
				AllowFrom:             []string{"+15105550101", "+15105550102"},
				RestatePort:           "9080",
				RestateIngressURL:     "http://restate.aerial:8080",
				RestateAdminURL:       "http://restate.aerial:9070",
				RestateAdvertiseURL:   "http://prospera.default.svc.cluster.local:9080",
			},
		},
		{
			name: "gemini harness fallback and allow_from with spaces",
			path: paths["valid"],
			env: map[string]string{
				"DATABASE_URL":           "postgres://user:pass@localhost:5432/testdb",
				"GEMINI_HARNESS_API_KEY": "harness-key-456",
				"TWILIO_AUTH_TOKEN":      "tok-123",
				"ALLOW_FROM":             " , +15105550199 , ",
			},
			want: Config{
				Port:         "4019",
				GeminiAPIKey: "harness-key-456",
				AllowFrom:    []string{"+15105550199"},
			},
		},
		{
			name:   "nil getenv falls back to process env",
			path:   paths["valid"],
			nilEnv: true,
			env: map[string]string{
				"DATABASE_URL":           "postgres://user:pass@localhost:5432/testdb",
				"GEMINI_HARNESS_API_KEY": "key-123",
				"TWILIO_AUTH_TOKEN":      "tok-123",
			},
			want: Config{
				Port: "4019",
			},
		},
		{
			name: "eri_url in yaml",
			path: paths["eri"],
			env: map[string]string{
				"DATABASE_URL":           "postgres://user:pass@localhost:5432/testdb",
				"GEMINI_HARNESS_API_KEY": "key-123",
				"TWILIO_AUTH_TOKEN":      "tok-123",
			},
			want: Config{
				Port:     "4019",
				BrainURL: "http://eri-prospera.aerial",
			},
		},
		{
			name: "decomposed POSTGRES_PASSWORD resolution",
			path: paths["valid"],
			env: map[string]string{
				"POSTGRES_PASSWORD":      "secretpassword",
				"GEMINI_HARNESS_API_KEY": "key-123",
				"TWILIO_AUTH_TOKEN":      "tok-123",
			},
			want: Config{
				Port:        "4019",
				DatabaseURL: "postgres://aerial:secretpassword@postgres:5432/aerial?sslmode=disable",
			},
		},
	}
}

func loadConfigValidOverrideCases(paths map[string]string) []loadConfigFileValidCase {
	return []loadConfigFileValidCase{
		{
			name: "twilio fields loaded from yaml when env unset",
			path: paths["twilio"],
			env: map[string]string{
				"DATABASE_URL":           "postgres://user:pass@localhost:5432/testdb",
				"GEMINI_HARNESS_API_KEY": "key-123",
				"TWILIO_AUTH_TOKEN":      "tok-123",
			},
			want: Config{
				Port:             "4019",
				TwilioAccountSID: "AC_from_yaml",
				TwilioFromNumber: "+15105550999",
			},
		},
		{
			name: "nats_url loaded from yaml",
			path: paths["nats"],
			env: map[string]string{
				"DATABASE_URL":           "postgres://user:pass@localhost:5432/testdb",
				"GEMINI_HARNESS_API_KEY": "key-123",
				"TWILIO_AUTH_TOKEN":      "tok-123",
			},
			want: Config{
				Port:    "4019",
				NATSURL: "nats://nats.aerial:4222",
			},
		},
		{
			name: "nats_url in env overrides yaml",
			path: paths["nats"],
			env: map[string]string{
				"DATABASE_URL":           "postgres://user:pass@localhost:5432/testdb",
				"GEMINI_HARNESS_API_KEY": "key-123",
				"TWILIO_AUTH_TOKEN":      "tok-123",
				"NATS_URL":               "nats://override.aerial:4222",
			},
			want: Config{
				Port:    "4019",
				NATSURL: "nats://override.aerial:4222",
			},
		},
		{
			name: "restate settings loaded from yaml",
			path: paths["restate"],
			env: map[string]string{
				"DATABASE_URL":           "postgres://user:pass@localhost:5432/testdb",
				"GEMINI_HARNESS_API_KEY": "key-123",
				"TWILIO_AUTH_TOKEN":      "tok-123",
			},
			want: Config{
				Port:                "4019",
				RestatePort:         "9081",
				RestateIngressURL:   "http://restate-custom.aerial:8080",
				RestateAdminURL:     "http://restate-custom.aerial:9070",
				RestateAdvertiseURL: "http://prospera-custom:9080",
			},
		},
		{
			name: "restate port and urls in env override yaml",
			path: paths["restate"],
			env: map[string]string{
				"DATABASE_URL":           "postgres://user:pass@localhost:5432/testdb",
				"GEMINI_HARNESS_API_KEY": "key-123",
				"TWILIO_AUTH_TOKEN":      "tok-123",
				"RESTATE_PORT":           "9082",
				"RESTATE_INGRESS_URL":    "http://restate-env.aerial:8080/",
				"RESTATE_ADMIN_URL":      "http://restate-env.aerial:9070/",
			},
			want: Config{
				Port:                "4019",
				RestatePort:         "9082",
				RestateIngressURL:   "http://restate-env.aerial:8080",
				RestateAdminURL:     "http://restate-env.aerial:9070",
				RestateAdvertiseURL: "http://prospera-custom:9080",
			},
		},
	}
}

type loadConfigFileErrorCase struct {
	name            string
	path            string
	env             map[string]string
	wantErr         bool
	wantErrContains string
}

func TestLoadConfigFile_Errors(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	paths := setupLoadConfigFileFixtures(t, tmpDir)
	tests := loadConfigErrorCases(tmpDir, paths)

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			getenv := func(key string) string {
				if tc.env == nil {
					return ""
				}
				return tc.env[key]
			}
			_, err := LoadConfigFile(tc.path, getenv)
			if tc.wantErr {
				require.Error(t, err, "LoadConfigFile()")
				if tc.wantErrContains != "" {
					require.ErrorContains(t, err, tc.wantErrContains, "LoadConfigFile()")
				}
			} else {
				require.NoError(t, err, "LoadConfigFile()")
			}
		})
	}
}

func loadConfigErrorCases(tmpDir string, paths map[string]string) []loadConfigFileErrorCase {
	validEnv := map[string]string{
		"DATABASE_URL":           "postgres://localhost/test",
		"GEMINI_HARNESS_API_KEY": "key-123",
		"TWILIO_AUTH_TOKEN":      "tok-123",
	}
	return []loadConfigFileErrorCase{
		{name: "empty path error", path: "", wantErr: true},
		{name: "nonexistent file error", path: filepath.Join(tmpDir, "nonexistent.yaml"), wantErr: true},
		{name: "bad yaml syntax error", path: paths["bad"], wantErr: true},
		{name: "missing port error", path: paths["missing_port"], wantErr: true},
		{name: "missing brain url error", path: paths["missing_brain"], wantErr: true},
		{name: "missing google mcp url error", path: paths["missing_google"], wantErr: true},
		{name: "missing coven url error", path: paths["missing_coven"], wantErr: true},
		{name: "missing default discord channel error", path: paths["missing_channel"], wantErr: true},
		{name: "missing twilio account sid error", path: paths["missing_twilio_sid"], wantErr: true, wantErrContains: "twilio_account_sid"},
		{name: "missing public webhook base url error", path: paths["missing_webhook"], wantErr: true, wantErrContains: "public_webhook_base_url"},
		{name: "non-https public webhook base url error", path: paths["http_webhook"], wantErr: true, wantErrContains: "https://"},
		{name: "bare https public webhook base url error", path: paths["bare_https_webhook"], wantErr: true, wantErrContains: "https://"},
		{name: "missing live model error", path: paths["missing_live"], wantErr: true, wantErrContains: "gemini_live_model"},
		{name: "missing fallback model error", path: paths["missing_fallback"], wantErr: true, wantErrContains: "gemini_fallback_model"},
		{name: "missing voice name error", path: paths["missing_voice"], wantErr: true, wantErrContains: "gemini_voice_name"},
		{name: "callback window <= 0 error", path: paths["bad_window"], wantErr: true},
		{name: "max concurrent calls <= 0 error", path: paths["bad_calls"], wantErr: true},
		{
			name:            "missing gemini api key error",
			path:            paths["valid"],
			env:             map[string]string{"DATABASE_URL": "postgres://localhost/test", "TWILIO_AUTH_TOKEN": "tok-123"},
			wantErr:         true,
			wantErrContains: "GEMINI_HARNESS_API_KEY",
		},
		{
			name:            "missing twilio auth token error",
			path:            paths["valid"],
			env:             map[string]string{"DATABASE_URL": "postgres://localhost/test", "GEMINI_HARNESS_API_KEY": "key-123"},
			wantErr:         true,
			wantErrContains: "TWILIO_AUTH_TOKEN",
		},
		{
			name:            "missing database url error",
			path:            paths["valid"],
			env:             map[string]string{"GEMINI_HARNESS_API_KEY": "key-123", "TWILIO_AUTH_TOKEN": "tok-123"},
			wantErr:         true,
			wantErrContains: "DATABASE_URL",
		},
		{name: "missing twilio from number error", path: paths["missing_twilio_from"], env: validEnv, wantErr: true, wantErrContains: "twilio_from_number"},
		{name: "invalid twilio from number error", path: paths["bad_twilio"], env: validEnv, wantErr: true, wantErrContains: "twilio_from_number"},
		{
			name:            "invalid allow from error",
			path:            paths["valid"],
			env:             map[string]string{"DATABASE_URL": "postgres://localhost/test", "GEMINI_HARNESS_API_KEY": "key-123", "TWILIO_AUTH_TOKEN": "tok-123", "ALLOW_FROM": "invalid"},
			wantErr:         true,
			wantErrContains: "ALLOW_FROM",
		},
	}
}

func runLoadConfigFileCase(t *testing.T, tc loadConfigFileValidCase) {
	t.Helper()
	var getenv func(string) string
	if tc.nilEnv {
		for k, v := range tc.env {
			t.Setenv(k, v)
		}
	} else {
		getenv = func(key string) string {
			if tc.env == nil {
				return ""
			}
			return tc.env[key]
		}
	}

	cfg, err := LoadConfigFile(tc.path, getenv)
	require.NoError(t, err, "LoadConfigFile()")
	assertLoadedConfig(t, tc.want, cfg)
}

func assertLoadedConfig(t *testing.T, want Config, cfg *Config) {
	t.Helper()
	strChecks := []struct {
		got, want, field string
	}{
		{cfg.Port, want.Port, "Port"},
		{cfg.DatabaseURL, want.DatabaseURL, "DatabaseURL"},
		{cfg.TwilioAccountSID, want.TwilioAccountSID, "TwilioAccountSID"},
		{cfg.TwilioAuthToken, want.TwilioAuthToken, "TwilioAuthToken"},
		{cfg.TwilioFromNumber, want.TwilioFromNumber, "TwilioFromNumber"},
		{cfg.PublicWebhookBaseURL, want.PublicWebhookBaseURL, "PublicWebhookBaseURL"},
		{cfg.GeminiAPIKey, want.GeminiAPIKey, "GeminiAPIKey"},
		{cfg.GeminiLiveModel, want.GeminiLiveModel, "GeminiLiveModel"},
		{cfg.GeminiFallbackModel, want.GeminiFallbackModel, "GeminiFallbackModel"},
		{cfg.GeminiVoiceName, want.GeminiVoiceName, "GeminiVoiceName"},
		{cfg.GoogleMCPURL, want.GoogleMCPURL, "GoogleMCPURL"},
		{cfg.CovenURL, want.CovenURL, "CovenURL"},
		{cfg.WhisperURL, want.WhisperURL, "WhisperURL"},
		{cfg.DefaultDiscordChannel, want.DefaultDiscordChannel, "DefaultDiscordChannel"},
		{cfg.NATSURL, want.NATSURL, "NATSURL"},
		{cfg.RestatePort, want.RestatePort, "RestatePort"},
		{cfg.RestateIngressURL, want.RestateIngressURL, "RestateIngressURL"},
		{cfg.RestateAdminURL, want.RestateAdminURL, "RestateAdminURL"},
		{cfg.RestateAdvertiseURL, want.RestateAdvertiseURL, "RestateAdvertiseURL"},
	}
	for _, c := range strChecks {
		if c.want != "" {
			assert.Equal(t, c.want, c.got, "cfg.%s", c.field)
		}
	}
	if want.BrainURL != "" {
		assert.Equal(t, want.BrainURL, cfg.BrainURL, "cfg.BrainURL")
	}
	if want.CallbackWindowMinutes != 0 {
		assert.Equal(t, want.CallbackWindowMinutes, cfg.CallbackWindowMinutes, "cfg.CallbackWindowMinutes")
	}
	if want.MaxConcurrentCalls != 0 {
		assert.Equal(t, want.MaxConcurrentCalls, cfg.MaxConcurrentCalls, "cfg.MaxConcurrentCalls")
	}
	if want.AllowFrom != nil {
		assert.Equal(t, want.AllowFrom, cfg.AllowFrom, "cfg.AllowFrom")
	}
}

func TestLoadConfigFile_OptionalWhisperURL(t *testing.T) {
	t.Parallel()
	tmpDir := t.TempDir()
	paths := setupLoadConfigFileFixtures(t, tmpDir)
	env := map[string]string{
		"DATABASE_URL":           "postgres://user:pass@localhost:5432/testdb",
		"GEMINI_HARNESS_API_KEY": "key-123",
		"TWILIO_AUTH_TOKEN":      "tok-123",
	}
	getenv := func(key string) string { return env[key] }

	cfg, err := LoadConfigFile(paths["missing_whisper"], getenv)
	require.NoError(t, err, "LoadConfigFile(missing_whisper)")
	assert.Empty(t, cfg.WhisperURL, "cfg.WhisperURL")
}

func TestRestartRequired(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		next Config
		want bool
	}{
		{"identical", Config{}, false},
		{"live fields change", Config{GeminiLiveModel: "live-2", DefaultDiscordChannel: "chan", MaxConcurrentCalls: 9, SMSReplyAllowlist: []string{"+15105550199"}, SMSReplyChannel: "prospera-sms"}, false},
		{"port change", Config{Port: "9090"}, true},
		{"restate port change", Config{RestatePort: "9081"}, true},
		{"database change", Config{DatabaseURL: "postgres://db2/app"}, true},
		{"twilio account change", Config{TwilioAccountSID: "AC2"}, true},
		{"twilio token change", Config{TwilioAuthToken: "tok2"}, true},
		{"google mcp change", Config{GoogleMCPURL: "http://google-mcp-2"}, true},
		{"coven change", Config{CovenURL: "http://coven-2"}, true},
		{"nats url change", Config{NATSURL: "nats://nats.example.com:4222"}, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, RestartRequired(&Config{}, &tc.next), "RestartRequired()")
		})
	}
}

func TestLoadConfigFile_SMSReplyConfig(t *testing.T) {
	t.Parallel()

	baseYAML := "port: \"8080\"\neri_url: \"http://eri:8080\"\ngoogle_mcp_url: \"http://google-mcp:8080\"\ncoven_url: \"http://coven:4008\"\ndefault_discord_channel: \"prospera\"\ntwilio_account_sid: \"AC1234567890\"\ntwilio_from_number: \"+15105550100\"\npublic_webhook_base_url: \"https://webhooks.example.com\"\ngemini_live_model: \"gemini-3.8-live\"\ngemini_fallback_model: \"gemini-3.1-flash-live-preview\"\ngemini_voice_name: \"Kore\"\ncallback_window_minutes: 30\nmax_concurrent_calls: 2\n"
	env := map[string]string{
		"DATABASE_URL":           "postgres://user:pass@localhost:5432/testdb",
		"GEMINI_HARNESS_API_KEY": "key-123",
		"TWILIO_AUTH_TOKEN":      "tok-123",
	}
	getenv := func(key string) string { return env[key] }

	tests := []struct {
		name            string
		extraYAML       string
		wantAllowlist   []string
		wantChannel     string
		wantErrContains string
	}{
		{
			name:          "unset defaults to empty slice",
			extraYAML:     "",
			wantAllowlist: []string{},
			wantChannel:   "",
		},
		{
			name:          "normalizes deduplicates and trims channel",
			extraYAML:     "sms_reply_channel: \" prospera-sms \"\nsms_reply_allowlist:\n  - \"(510) 555-0199\"\n  - \"\"\n  - \"+15105550199\"\n  - \"1-415-555-0100\"\n  - \"415.555.0100\"\n",
			wantAllowlist: []string{"+15105550199", "+14155550100"},
			wantChannel:   "prospera-sms",
		},
		{
			name:            "rejects invalid e164 entry",
			extraYAML:       "sms_reply_allowlist:\n  - \"not-a-phone\"\n",
			wantErrContains: "sms_reply_allowlist",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "prospera.yaml")
			require.NoError(t, os.WriteFile(path, []byte(baseYAML+tc.extraYAML), 0o600))
			cfg, err := LoadConfigFile(path, getenv)
			if tc.wantErrContains != "" {
				require.ErrorContains(t, err, tc.wantErrContains)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantAllowlist, cfg.SMSReplyAllowlist)
			assert.Equal(t, tc.wantChannel, cfg.SMSReplyChannel)
		})
	}
}

func TestLoadConfigFile_NumberInstructionsDir(t *testing.T) {
	t.Parallel()

	baseYAML := "port: \"8080\"\neri_url: \"http://eri:8080\"\ngoogle_mcp_url: \"http://google-mcp:8080\"\ncoven_url: \"http://coven:4008\"\ndefault_discord_channel: \"prospera\"\ntwilio_account_sid: \"AC1234567890\"\ntwilio_from_number: \"+15105550100\"\npublic_webhook_base_url: \"https://webhooks.example.com\"\ngemini_live_model: \"gemini-3.8-live\"\ngemini_fallback_model: \"gemini-3.1-flash-live-preview\"\ngemini_voice_name: \"Kore\"\ncallback_window_minutes: 30\nmax_concurrent_calls: 2\n"
	env := map[string]string{
		"DATABASE_URL":           "postgres://user:pass@localhost:5432/testdb",
		"GEMINI_HARNESS_API_KEY": "key-123",
		"TWILIO_AUTH_TOKEN":      "tok-123",
	}
	getenv := func(key string) string { return env[key] }

	tests := []struct {
		name      string
		extraYAML string
		wantDir   string
	}{
		{
			name:      "defaults to sibling numbers directory",
			extraYAML: "",
			wantDir:   "",
		},
		{
			name:      "uses cleaned explicit override",
			extraYAML: "number_instructions_dir: \" /custom/prospera//numbers/ \"\n",
			wantDir:   "/custom/prospera/numbers",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			path := filepath.Join(dir, "prospera.yaml")
			require.NoError(t, os.WriteFile(path, []byte(baseYAML+tc.extraYAML), 0o600))
			cfg, err := LoadConfigFile(path, getenv)
			require.NoError(t, err)
			want := tc.wantDir
			if want == "" {
				want = filepath.Join(dir, "numbers")
			}
			assert.Equal(t, want, cfg.NumberInstructionsDir)
		})
	}
}
