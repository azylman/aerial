package harness

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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

	again, ok := LookupEngine(engines[0].ID)
	require.True(t, ok)
	assert.Equal(t, orig, again.SecretKeys[0])
}

func TestMergeConfigYAML_PreservesUnrelatedKeys(t *testing.T) {
	t.Parallel()

	existing := "timezone: America/Los_Angeles\nsystem_channel: aerial-dev\nengine: agy\nmodel: old-model\n"
	merged, err := MergeConfigYAML(existing, "claude", "claude-sonnet-4-6")
	require.NoError(t, err)
	assert.Contains(t, merged, "timezone: America/Los_Angeles")
	assert.Contains(t, merged, "system_channel: aerial-dev")
	assert.Contains(t, merged, "engine: claude")
	assert.Contains(t, merged, "model: claude-sonnet-4-6")

	_, err = MergeConfigYAML(":\tinvalid", "agy", "gemini-2.5-pro")
	require.Error(t, err)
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
			wantModel: "gemini-2.5-pro",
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
		Model:      "gemini-2.5-flash",
		SetDefault: true,
		Secrets: map[string]string{
			"GEMINI_HARNESS_API_KEY": "secret-val-1",
		},
	})
	require.NoError(t, err)
	assert.Equal(t, "agy", res.Engine)
	assert.Equal(t, "gemini-2.5-flash", res.Model)
	assert.Equal(t, []string{"GEMINI_HARNESS_API_KEY"}, res.StoredKeys)
	assert.True(t, res.PatchNeeded)
	assert.Contains(t, res.ConfigPatch["config.yaml"], "engine: agy")
	assert.Contains(t, res.ConfigPatch["config.yaml"], "model: gemini-2.5-flash")
	assert.Equal(t, "secret-val-1", upserter.stored["proj-123/prod/GEMINI_HARNESS_API_KEY"])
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
