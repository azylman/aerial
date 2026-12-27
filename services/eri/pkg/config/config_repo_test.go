package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestConfigRepoBlockAndFallbacks(t *testing.T) {
	t.Parallel()
	parse := func(y string) ConfigData {
		var c ConfigData
		require.NoError(t, yaml.Unmarshal([]byte(y), &c))
		return c
	}
	canon := parse("config_repo:\n  owner: o\n  name: n\n  github_app_id: '1'\n  github_app_installation_id: '2'\ngithub_app_id: '9'\ngithub_app_installation_id: '8'\n")
	assert.Equal(t, "1", canon.GitHubAppID)
	assert.Equal(t, "2", canon.GitHubAppInstallationID)
	assert.Equal(t, "o", canon.ConfigRepo.Owner)
	assert.Equal(t, "o", cloneConfigData(&canon).ConfigRepo.Owner)

	legacy := parse("github_app_id: '9'\ngithub_app_installation_id: '8'\nconfig_repo:\n  github_app_id: example-user\n")
	assert.Equal(t, "9", legacy.GitHubAppID)
	assert.Equal(t, "8", legacy.GitHubAppInstallationID)

	env := map[string]string{
		"AERIAL_CONFIG_REPO_URL":     "https://github.com/eo/en.git",
		"GITHUB_APP_ID":              "5",
		"GITHUB_APP_INSTALLATION_ID": "6",
	}
	unset := ConfigData{}
	require.NoError(t, applyEnvironmentOverrides(&unset, mapLookup(env)))
	assert.Equal(t, "eo", unset.ConfigRepo.Owner)
	assert.Equal(t, "en", unset.ConfigRepo.Name)
	assert.Equal(t, "5", unset.GitHubAppID)
	assert.Equal(t, "6", unset.GitHubAppInstallationID)

	explicit := canon
	require.NoError(t, applyEnvironmentOverrides(&explicit, mapLookup(env)))
	assert.Equal(t, "o", explicit.ConfigRepo.Owner)
	assert.Equal(t, "n", explicit.ConfigRepo.Name)
	assert.Equal(t, "1", explicit.GitHubAppID)
	assert.Equal(t, "2", explicit.GitHubAppInstallationID)
}
