package sandbox

import (
	"context"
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
	err := validateClaudeTrialEnv("claude", "", []string{"CLAUDE_CODE_OAUTH_TOKEN=" + credsJSON})
	require.ErrorContains(t, err, "CLAUDE_RRSI_OAUTH_TOKEN")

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
	require.NoError(t, validateClaudeTrialEnv("claude", "", []string{
		"CLAUDE_CODE_OAUTH_TOKEN=" + credsJSON,
		"CLAUDE_RRSI_OAUTH_TOKEN=" + rrsiToken,
	}))

	// ANTHROPIC_API_KEY alone allows skipping credentials JSON without CLAUDE_RRSI_OAUTH_TOKEN.
	require.NoError(t, validateClaudeTrialEnv("claude", "", []string{
		"CLAUDE_CODE_OAUTH_TOKEN=" + credsJSON,
		"ANTHROPIC_API_KEY=sk-ant-api-key",
	}))

	// Legacy raw CLAUDE_CODE_OAUTH_TOKEN continues to pass through.
	_, extraRaw := buildInnerPoolEnv("claude", []string{"PATH=/bin", "CLAUDE_CODE_OAUTH_TOKEN=" + rawToken})
	assert.True(t, slices.Contains(extraRaw, "CLAUDE_CODE_OAUTH_TOKEN="+rawToken), "got extra=%v", extraRaw)
	require.NoError(t, validateClaudeTrialEnv("claude", "", []string{"CLAUDE_CODE_OAUTH_TOKEN=" + rawToken}))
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

func TestRunTrial_ClaudeAuthValidation(t *testing.T) {
	const credsJSON = `{"claudeAiOauth":{"accessToken":"sk-ant-oat01-json","refreshToken":"sk-ant-ort01-ref"}}`
	const rawToken = "sk-ant-oat01-raw"
	const rrsiToken = "sk-ant-oat01-rrsi"
	const apiKey = "sk-ant-api-key"

	srcAerial := createFakeAerialSource(t)
	specFile := filepath.Join(t.TempDir(), "req.md")
	require.NoError(t, os.WriteFile(specFile, []byte("# Spec"), 0o644))

	cases := []struct {
		name           string
		engine         string
		authFilePath   string
		oauthEnv       string
		rrsiEnv        string
		apiKeyEnv      string
		wantErr        string
		wantBwrapCalls int
		wantContains   []string
		wantAbsent     []string
	}{
		{
			name:           "credentials JSON without RRSI token or auth file fails before bwrap",
			engine:         "claude",
			oauthEnv:       credsJSON,
			wantErr:        "CLAUDE_RRSI_OAUTH_TOKEN",
			wantBwrapCalls: 0,
		},
		{
			name:           "credentials JSON allowed with CLAUDE_RRSI_OAUTH_TOKEN",
			engine:         "Claude",
			oauthEnv:       credsJSON,
			rrsiEnv:        rrsiToken,
			wantBwrapCalls: 1,
			wantContains:   []string{"--setenv CLAUDE_RRSI_OAUTH_TOKEN " + rrsiToken},
			wantAbsent:     []string{"CLAUDE_CODE_OAUTH_TOKEN"},
		},
		{
			name:           "credentials JSON allowed with auth file",
			engine:         "claude",
			authFilePath:   "/secrets/claude",
			oauthEnv:       credsJSON,
			wantBwrapCalls: 1,
			wantContains:   []string{"--auth-file /secrets/claude"},
			wantAbsent:     []string{"CLAUDE_CODE_OAUTH_TOKEN"},
		},
		{
			name:           "credentials JSON allowed with ANTHROPIC_API_KEY",
			engine:         "claude",
			oauthEnv:       credsJSON,
			apiKeyEnv:      apiKey,
			wantBwrapCalls: 1,
			wantContains:   []string{"--setenv ANTHROPIC_API_KEY " + apiKey},
			wantAbsent:     []string{"CLAUDE_CODE_OAUTH_TOKEN"},
		},
		{
			name:           "raw CLAUDE_CODE_OAUTH_TOKEN allowed",
			engine:         "claude",
			oauthEnv:       rawToken,
			wantBwrapCalls: 1,
			wantContains:   []string{"--setenv CLAUDE_CODE_OAUTH_TOKEN " + rawToken},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", tc.oauthEnv)
			t.Setenv("CLAUDE_RRSI_OAUTH_TOKEN", tc.rrsiEnv)
			t.Setenv("ANTHROPIC_API_KEY", tc.apiKeyEnv)

			bwrapCalls := 0
			var gotArgs string
			_, err := RunTrial(context.Background(), TrialConfig{
				Engine:          tc.engine,
				Mode:            ModeControl,
				AuthFilePath:    tc.authFilePath,
				SpecPath:        specFile,
				OutputDir:       filepath.Join(t.TempDir(), "out"),
				SourceAerialDir: srcAerial,
			}, RunnerDeps{
				SelfBin: func() (string, error) { return "/bin/eval-runner", nil },
				ExecBwrap: func(_ context.Context, args []string) (int, error) {
					bwrapCalls++
					gotArgs = strings.Join(args, " ")
					return 0, nil
				},
			})
			assert.Equal(t, tc.wantBwrapCalls, bwrapCalls)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			for _, want := range tc.wantContains {
				assert.Contains(t, gotArgs, want)
			}
			for _, absent := range tc.wantAbsent {
				assert.NotContains(t, gotArgs, absent)
			}
		})
	}
}
