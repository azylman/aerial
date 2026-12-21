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

func TestBuildInnerPoolEnvAndValidateClaudeTrialEnv(t *testing.T) {
	t.Parallel()
	const credsJSON = `{"claudeAiOauth":{"accessToken":"sk-ant-oat01-json","refreshToken":"sk-ant-ort01-ref"}}`
	const rawToken = "sk-ant-oat01-raw"
	const rrsiToken = "sk-ant-oat01-rrsi-long-lived"

	// Credentials JSON is stripped from env and rejected without CLAUDE_RRSI_OAUTH_TOKEN.
	baseJSON, extraJSON := buildInnerPoolEnv("claude", []string{"PATH=/bin", "CLAUDE_CODE_OAUTH_TOKEN=" + credsJSON})
	for _, entry := range append(baseJSON, extraJSON...) {
		assert.False(t, strings.HasPrefix(entry, "CLAUDE_CODE_OAUTH_TOKEN="), "credentials JSON must not be passed in env, got %q", entry)
	}
	rtHome := filepath.Join(t.TempDir(), "runtime")
	err := validateClaudeTrialEnv("claude", InnerConfig{}, []string{"CLAUDE_CODE_OAUTH_TOKEN=" + credsJSON})
	require.ErrorContains(t, err, "CLAUDE_RRSI_OAUTH_TOKEN")
	_, statErr := os.Stat(filepath.Join(rtHome, ".claude", ".credentials.json"))
	assert.True(t, os.IsNotExist(statErr))

	// Dedicated CLAUDE_RRSI_OAUTH_TOKEN takes precedence, maps to CLAUDE_CODE_OAUTH_TOKEN, and passes validation.
	baseRRSI, extraRRSI := buildInnerPoolEnv("claude", []string{
		"PATH=/bin",
		"CLAUDE_CODE_OAUTH_TOKEN=" + credsJSON,
		"CLAUDE_RRSI_OAUTH_TOKEN=" + rrsiToken,
	})
	assert.True(t, slices.Contains(extraRRSI, "CLAUDE_CODE_OAUTH_TOKEN="+rrsiToken), "got extra=%v", extraRRSI)
	for _, entry := range append(baseRRSI, extraRRSI...) {
		assert.False(t, strings.HasPrefix(entry, "CLAUDE_RRSI_OAUTH_TOKEN="), "CLAUDE_RRSI_OAUTH_TOKEN should not leak into child env, got %q", entry)
	}
	require.NoError(t, validateClaudeTrialEnv("claude", InnerConfig{}, []string{
		"CLAUDE_CODE_OAUTH_TOKEN=" + credsJSON,
		"CLAUDE_RRSI_OAUTH_TOKEN=" + rrsiToken,
	}))

	// Legacy raw CLAUDE_CODE_OAUTH_TOKEN continues to pass through.
	_, extraRaw := buildInnerPoolEnv("claude", []string{"PATH=/bin", "CLAUDE_CODE_OAUTH_TOKEN=" + rawToken})
	assert.True(t, slices.Contains(extraRaw, "CLAUDE_CODE_OAUTH_TOKEN="+rawToken), "got extra=%v", extraRaw)
	require.NoError(t, validateClaudeTrialEnv("claude", InnerConfig{}, []string{"CLAUDE_CODE_OAUTH_TOKEN=" + rawToken}))
}

func TestAppendBwrapEnv_DropsClaudeCredentialsJSON(t *testing.T) {
	const credsJSON = `{"claudeAiOauth":{"accessToken":"sk-ant-oat01-json","refreshToken":"sk-ant-ort01-ref"}}`
	const rrsiToken = "sk-ant-oat01-rrsi"
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", credsJSON)
	t.Setenv("CLAUDE_RRSI_OAUTH_TOKEN", rrsiToken)

	args := appendBwrapEnv(nil, "claude")
	joined := strings.Join(args, " ")
	assert.NotContains(t, joined, "CLAUDE_CODE_OAUTH_TOKEN")
	assert.Contains(t, joined, "--setenv CLAUDE_RRSI_OAUTH_TOKEN "+rrsiToken)
}
