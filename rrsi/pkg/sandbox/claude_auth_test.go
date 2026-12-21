package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildInnerPoolEnvAndSeedClaudeCredentials(t *testing.T) {
	t.Parallel()
	const credsJSON = `{"claudeAiOauth":{"accessToken":"sk-ant-oat01-json","refreshToken":"sk-ant-ort01-ref"}}`
	const rawToken = "sk-ant-oat01-raw"

	baseJSON, extraJSON := buildInnerPoolEnv("claude", []string{"PATH=/bin", "CLAUDE_CODE_OAUTH_TOKEN=" + credsJSON})
	for _, entry := range append(baseJSON, extraJSON...) {
		assert.False(t, strings.HasPrefix(entry, "CLAUDE_CODE_OAUTH_TOKEN="), "credentials JSON must not be passed in env, got %q", entry)
	}

	_, extraRaw := buildInnerPoolEnv("claude", []string{"PATH=/bin", "CLAUDE_CODE_OAUTH_TOKEN=" + rawToken})
	assert.True(t, slices.Contains(extraRaw, "CLAUDE_CODE_OAUTH_TOKEN="+rawToken), "expected raw CLAUDE_CODE_OAUTH_TOKEN in extraEnv, got %v", extraRaw)

	rtHome := filepath.Join(t.TempDir(), "runtime")
	require.NoError(t, seedClaudeCredentialsFromEnv("claude", InnerConfig{}, []string{"CLAUDE_CODE_OAUTH_TOKEN=" + credsJSON}, rtHome))
	credPath := filepath.Join(rtHome, ".claude", ".credentials.json")
	got, err := os.ReadFile(credPath)
	require.NoError(t, err)
	assert.Equal(t, credsJSON, string(got))
	info, err := os.Stat(credPath)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

	rtRaw := filepath.Join(t.TempDir(), "runtime-raw")
	require.NoError(t, seedClaudeCredentialsFromEnv("claude", InnerConfig{}, []string{"CLAUDE_CODE_OAUTH_TOKEN=" + rawToken}, rtRaw))
	_, statErr := os.Stat(filepath.Join(rtRaw, ".claude", ".credentials.json"))
	assert.True(t, os.IsNotExist(statErr))

	// Blocked parent path returns an error.
	blocker := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(blocker, []byte("x"), 0o600))
	require.Error(t, seedClaudeCredentialsFromEnv("claude", InnerConfig{}, []string{"CLAUDE_CODE_OAUTH_TOKEN=" + credsJSON}, blocker))

	// Existing directory at .credentials.json fails os.WriteFile.
	dirCredHome := filepath.Join(t.TempDir(), "dir-cred")
	require.NoError(t, os.MkdirAll(filepath.Join(dirCredHome, ".claude", ".credentials.json"), 0o755))
	require.Error(t, seedClaudeCredentialsFromEnv("claude", InnerConfig{}, []string{"CLAUDE_CODE_OAUTH_TOKEN=" + credsJSON}, dirCredHome))
}
