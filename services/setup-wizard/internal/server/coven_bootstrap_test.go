package server

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestServer_PatchBootstrapServiceConfigs_NoDuplicatedRepoFields(t *testing.T) {
	t.Parallel()
	srv := &Server{}

	files := map[string]string{}
	require.NoError(t, srv.patchBootstrapServiceConfigs("123", bootstrapPrefetch{
		vanadisExists:   true,
		existingVanadis: "vanadis_restate:\n  github_credential: pat\n",
		synapseExists:   true,
		existingSynapse: "github_owner: old\n",
	}, files))
	for _, content := range files {
		assert.NotContains(t, content, "github_app_id")
		assert.NotContains(t, content, "config_repo_owner")
		assert.NotContains(t, content, "config_repo_name")
		assert.NotContains(t, content, "myorg")
	}
	assert.Contains(t, files[vanadisConfigPath], "github_credential: app")
	assert.Contains(t, files[vanadisConfigPath], "max_active_chunks: 1")
	assert.Contains(t, files[synapseConfigPath], `system_channel_id: "123"`)

	files = map[string]string{}
	require.NoError(t, srv.patchBootstrapServiceConfigs("", bootstrapPrefetch{}, files))
	assert.Empty(t, files)

	err := srv.patchBootstrapServiceConfigs("", bootstrapPrefetch{vanadisExists: true, existingVanadis: ":\tinvalid"}, map[string]string{})
	require.Error(t, err)
	err = srv.patchBootstrapServiceConfigs("", bootstrapPrefetch{synapseExists: true, existingSynapse: ":\tinvalid"}, map[string]string{})
	require.Error(t, err)
}
