package config_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/mcp/bsky-mcp/internal/config"
)

func mapEnv(m map[string]string) func(string) string {
	return func(k string) string {
		return m[k]
	}
}

func TestParse_ValidFullConfig(t *testing.T) {
	t.Parallel()

	yamlData := []byte(`
listen_addr: "127.0.0.1:9090"
pds_url: "https://pds.example.com/"
poll_interval: "30s"
accounts:
  bot:
    handle: "bot.example.com"
    alias: "bot-alias"
    password_env: "BOT_PASS"
  personal:
    handle: "user.example.com"
    password_env: "USER_PASS"
`)

	cfg, err := config.Parse(yamlData, mapEnv(map[string]string{
		"BOT_PASS":  "secret-bot",
		"USER_PASS": "secret-user",
	}))
	require.NoError(t, err)

	assert.Equal(t, "127.0.0.1:9090", cfg.ListenAddr)
	assert.Equal(t, "https://pds.example.com", cfg.PDSURL)
	assert.Equal(t, 30*time.Second, cfg.PollInterval)
	require.Len(t, cfg.Accounts, 2)

	assert.Equal(t, config.AccountConfig{
		Handle:      "bot.example.com",
		Alias:       "bot-alias",
		PasswordEnv: "BOT_PASS",
		Password:    "secret-bot",
	}, cfg.Accounts["bot"])

	assert.Equal(t, config.AccountConfig{
		Handle:      "user.example.com",
		Alias:       "personal",
		PasswordEnv: "USER_PASS",
		Password:    "secret-user",
	}, cfg.Accounts["personal"])
}

func TestParse_Defaults(t *testing.T) {
	t.Parallel()

	yamlData := []byte(`
accounts:
  bot:
    handle: "bot.example.com"
    password_env: "BOT_PASS"
`)

	cfg, err := config.Parse(yamlData, mapEnv(map[string]string{"BOT_PASS": "pw"}))
	require.NoError(t, err)

	assert.Equal(t, "0.0.0.0:8080", cfg.ListenAddr)
	assert.Equal(t, "https://bsky.social", cfg.PDSURL)
	assert.Equal(t, 45*time.Second, cfg.PollInterval)
}

func TestParse_ValidationErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		yaml    string
		env     map[string]string
		wantErr string
	}{
		{
			name:    "invalid yaml",
			yaml:    "listen_addr: [unclosed",
			wantErr: "parse config yaml",
		},
		{
			name: "invalid pds_url scheme",
			yaml: `
pds_url: "ftp://bsky.social"
accounts:
  bot:
    handle: "bot.example.com"
    password_env: "BOT_PASS"
`,
			env:     map[string]string{"BOT_PASS": "pw"},
			wantErr: "invalid pds_url",
		},
		{
			name: "invalid poll_interval syntax",
			yaml: `
poll_interval: "not-a-duration"
accounts:
  bot:
    handle: "bot.example.com"
    password_env: "BOT_PASS"
`,
			env:     map[string]string{"BOT_PASS": "pw"},
			wantErr: "invalid poll_interval",
		},
		{
			name: "non-positive poll_interval",
			yaml: `
poll_interval: "-5s"
accounts:
  bot:
    handle: "bot.example.com"
    password_env: "BOT_PASS"
`,
			env:     map[string]string{"BOT_PASS": "pw"},
			wantErr: "poll_interval must be positive",
		},
		{
			name:    "no accounts",
			yaml:    "listen_addr: 0.0.0.0:8080\n",
			wantErr: "at least one account must be configured",
		},
		{
			name: "empty account key",
			yaml: `
accounts:
  "":
    handle: "bot.example.com"
    password_env: "BOT_PASS"
`,
			env:     map[string]string{"BOT_PASS": "pw"},
			wantErr: "account key must not be empty",
		},
		{
			name: "missing handle",
			yaml: `
accounts:
  bot:
    password_env: "BOT_PASS"
`,
			env:     map[string]string{"BOT_PASS": "pw"},
			wantErr: "handle is required",
		},
		{
			name: "missing password_env",
			yaml: `
accounts:
  bot:
    handle: "bot.example.com"
`,
			wantErr: "password_env is required",
		},
		{
			name: "missing password env value",
			yaml: `
accounts:
  bot:
    handle: "bot.example.com"
    password_env: "BOT_PASS"
`,
			env:     map[string]string{},
			wantErr: "BOT_PASS is not set",
		},
		{
			name: "unsafe alias with slash",
			yaml: `
accounts:
  bot:
    handle: "bot.example.com"
    alias: "bad/alias"
    password_env: "BOT_PASS"
`,
			env:     map[string]string{"BOT_PASS": "pw"},
			wantErr: `account "bot": invalid alias "bad/alias"`,
		},
		{
			name: "duplicate alias across accounts",
			yaml: `
accounts:
  first:
    handle: "first.example.com"
    alias: "shared"
    password_env: "P1"
  second:
    handle: "second.example.com"
    alias: "shared"
    password_env: "P2"
`,
			env:     map[string]string{"P1": "pw1", "P2": "pw2"},
			wantErr: `duplicate alias "shared"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := config.Parse([]byte(tc.yaml), mapEnv(tc.env))
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestLoad_FromFile(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	content := []byte("accounts:\n  a:\n    handle: a.example.com\n    password_env: A_PASS\n")
	require.NoError(t, os.WriteFile(path, content, 0o600))

	cfg, err := config.Load(path, mapEnv(map[string]string{"A_PASS": "pw"}))
	require.NoError(t, err)
	assert.Equal(t, "a.example.com", cfg.Accounts["a"].Handle)
}

func TestLoad_Errors(t *testing.T) {
	t.Parallel()

	_, err := config.Load("", nil)
	require.Error(t, err)
	assert.ErrorContains(t, err, "config path is required")

	_, err = config.Load(filepath.Join(t.TempDir(), "missing.yaml"), nil)
	require.Error(t, err)
	assert.ErrorContains(t, err, "read config")
}

func TestParse_NilGetenv(t *testing.T) {
	t.Parallel()

	yamlData := []byte("accounts:\n  a:\n    handle: a.example.com\n    password_env: UNLIKELY_BSKY_TEST_ENV_VAR_999\n")
	_, err := config.Parse(yamlData, nil)
	require.Error(t, err)
	assert.ErrorContains(t, err, "UNLIKELY_BSKY_TEST_ENV_VAR_999 is not set")
}
