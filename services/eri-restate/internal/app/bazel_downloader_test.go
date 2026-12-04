package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnsureBazelDownloaderConfig(t *testing.T) {
	t.Parallel()

	const proxyURL = "http://egress-proxy.default.svc.cluster.local:4029"
	const wantCfgContent = "rewrite https://ghcr.io/token(.*) http://egress-proxy.default.svc.cluster.local:4029/internal/github-ghcr-token$1\n"

	tests := []struct {
		name               string
		proxyURL           string
		createDockerConfig bool
		existingBazelrc    string
		wantBazelrcExists  bool
		wantBazelrcContent string
	}{
		{name: "empty proxy URL is a no-op"},
		{name: "docker config exists is a no-op", proxyURL: proxyURL, createDockerConfig: true},
		{
			name:               "writes downloader config and bazelrc when docker config absent",
			proxyURL:           proxyURL + "/",
			wantBazelrcExists:  true,
			wantBazelrcContent: "common --downloader_config=%CFG%\n",
		},
		{
			name:               "appends newline when existing bazelrc lacks trailing newline",
			proxyURL:           proxyURL,
			existingBazelrc:    "common --config=cluster",
			wantBazelrcExists:  true,
			wantBazelrcContent: "common --config=cluster\ncommon --downloader_config=%CFG%\n",
		},
		{
			name:               "replaces existing root-baked downloader_config line",
			proxyURL:           proxyURL,
			existingBazelrc:    "common --config=cluster\ncommon --downloader_config=/etc/bazel-downloader.cfg\nbuild --jobs=4\n",
			wantBazelrcExists:  true,
			wantBazelrcContent: "common --config=cluster\ncommon --downloader_config=%CFG%\nbuild --jobs=4\n",
		},
		{
			name:               "idempotent when line already present",
			proxyURL:           proxyURL,
			existingBazelrc:    "common --config=cluster\ncommon --downloader_config=%CFG%\n",
			wantBazelrcExists:  true,
			wantBazelrcContent: "common --config=cluster\ncommon --downloader_config=%CFG%\n",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tmpDir := t.TempDir()
			homeDir, dockerDir := filepath.Join(tmpDir, "home"), filepath.Join(tmpDir, "docker")
			require.NoError(t, os.MkdirAll(homeDir, 0o755))
			if tc.createDockerConfig {
				require.NoError(t, os.MkdirAll(dockerDir, 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(dockerDir, "config.json"), []byte(`{}`), 0o600))
			}
			cfgPath := filepath.Join(homeDir, ".bazel-downloader.cfg")
			bazelrcPath := filepath.Join(homeDir, ".bazelrc")
			if tc.existingBazelrc != "" {
				require.NoError(t, os.WriteFile(bazelrcPath, []byte(strings.ReplaceAll(tc.existingBazelrc, "%CFG%", cfgPath)), 0o644))
			}

			require.NoError(t, ensureBazelDownloaderConfig(homeDir, dockerDir, tc.proxyURL))
			require.NoError(t, ensureBazelDownloaderConfig(homeDir, dockerDir, tc.proxyURL))

			data, readErr := os.ReadFile(bazelrcPath)
			if !tc.wantBazelrcExists {
				assert.True(t, os.IsNotExist(readErr), "expected .bazelrc not to exist, got err=%v", readErr)
				return
			}
			require.NoError(t, readErr)
			assert.Equal(t, strings.ReplaceAll(tc.wantBazelrcContent, "%CFG%", cfgPath), string(data))

			cfgData, cfgErr := os.ReadFile(cfgPath)
			require.NoError(t, cfgErr)
			assert.Equal(t, wantCfgContent, string(cfgData))
		})
	}

	t.Run("edge and error branches", func(t *testing.T) {
		t.Parallel()
		tmpDir := t.TempDir()

		// Empty homeDir must be a no-op.
		require.NoError(t, ensureBazelDownloaderConfig("", filepath.Join(tmpDir, "empty-docker"), proxyURL))

		homeDir := filepath.Join(tmpDir, "home")
		require.NoError(t, os.MkdirAll(filepath.Join(homeDir, ".docker"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(homeDir, ".docker", "config.json"), []byte(`{}`), 0o600))
		require.NoError(t, ensureBazelDownloaderConfig(homeDir, "", proxyURL))
		_, statErr := os.Stat(filepath.Join(homeDir, ".bazelrc"))
		assert.True(t, os.IsNotExist(statErr))

		regularFile := filepath.Join(tmpDir, "file")
		require.NoError(t, os.WriteFile(regularFile, []byte("x"), 0o644))
		assert.Error(t, ensureBazelDownloaderConfig(tmpDir, regularFile, proxyURL))
		assert.Error(t, ensureBazelDownloaderConfig(regularFile, filepath.Join(tmpDir, "docker"), proxyURL))

		homeDirWithDir := filepath.Join(tmpDir, "home-dir-bazelrc")
		require.NoError(t, os.MkdirAll(filepath.Join(homeDirWithDir, ".bazelrc"), 0o755))
		assert.Error(t, ensureBazelDownloaderConfig(homeDirWithDir, filepath.Join(tmpDir, "docker"), proxyURL))

		roHome := filepath.Join(tmpDir, "ro-home")
		require.NoError(t, os.MkdirAll(roHome, 0o555))
		t.Cleanup(func() { _ = os.Chmod(roHome, 0o755) })
		assert.Error(t, ensureBazelDownloaderConfig(roHome, filepath.Join(tmpDir, "docker"), proxyURL))
	})

	t.Run("configureBazelDownloader wires env and extra runtime homes", func(t *testing.T) {
		t.Parallel()
		tmpDir := t.TempDir()
		customProxy := "http://custom-proxy:4029"

		procHome, discordHome, ephemHome := filepath.Join(tmpDir, "proc"), filepath.Join(tmpDir, "discord"), filepath.Join(tmpDir, "ephem")
		badHomeFile := filepath.Join(tmpDir, "bad-home-file")
		require.NoError(t, os.WriteFile(badHomeFile, []byte("x"), 0o644))
		envMap := map[string]string{"HOME": procHome, "DOCKER_CONFIG": filepath.Join(tmpDir, "no-docker")}
		configureBazelDownloader(func(k string) string { return envMap[k] }, &customProxy, discordHome, ephemHome, "", badHomeFile)

		for _, h := range []string{procHome, discordHome, ephemHome} {
			cfgPath := filepath.Join(h, ".bazel-downloader.cfg")
			got, err := os.ReadFile(filepath.Join(h, ".bazelrc"))
			require.NoError(t, err)
			assert.Equal(t, "common --downloader_config="+cfgPath+"\n", string(got))

			cfgData, err := os.ReadFile(cfgPath)
			require.NoError(t, err)
			assert.Equal(t, "rewrite https://ghcr.io/token(.*) http://custom-proxy:4029/internal/github-ghcr-token$1\n", string(cfgData))
		}

		freshHome := filepath.Join(tmpDir, "fresh-home")
		dockerWithCreds := filepath.Join(tmpDir, "docker-creds")
		require.NoError(t, os.MkdirAll(dockerWithCreds, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dockerWithCreds, "config.json"), []byte(`{}`), 0o600))
		envCreds := map[string]string{"HOME": freshHome, "DOCKER_CONFIG": dockerWithCreds}
		configureBazelDownloader(func(k string) string { return envCreds[k] }, &customProxy)
		_, statErr := os.Stat(filepath.Join(freshHome, ".bazelrc"))
		assert.True(t, os.IsNotExist(statErr))
	})
}
