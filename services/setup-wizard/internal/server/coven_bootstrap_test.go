package server

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServer_PatchBootstrapServiceConfigs_CovenRepoFields(t *testing.T) {
	t.Parallel()
	srv := &Server{}
	params := configPRParams{Owner: "myorg", Repo: "my-config"}

	files := map[string]string{}
	err := srv.patchBootstrapServiceConfigs(params, "", bootstrapPrefetch{
		covenExists:   true,
		existingCoven: "config_repo_owner: \"example-user\"\nconfig_repo_name: aerial-config\nother: keep\n",
	}, files)
	require.NoError(t, err)
	assert.Contains(t, files[covenConfigPath], "config_repo_owner: myorg")
	assert.Contains(t, files[covenConfigPath], "config_repo_name: my-config")
	assert.Contains(t, files[covenConfigPath], "other: keep")

	files = map[string]string{}
	err = srv.patchBootstrapServiceConfigs(params, "", bootstrapPrefetch{
		covenExists:   true,
		existingCoven: "config_repo_owner: myorg\nconfig_repo_name: my-config\n",
	}, files)
	require.NoError(t, err)
	assert.NotContains(t, files, covenConfigPath)

	files = map[string]string{}
	require.NoError(t, srv.patchBootstrapServiceConfigs(params, "", bootstrapPrefetch{}, files))
	assert.Empty(t, files)

	err = srv.patchBootstrapServiceConfigs(params, "", bootstrapPrefetch{covenExists: true, existingCoven: ":\tinvalid"}, map[string]string{})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "coven.yaml")
}
