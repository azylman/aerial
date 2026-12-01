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

	tests := []struct {
		name               string
		createDownloader   bool
		createDockerConfig bool
		existingBazelrc    string
		wantBazelrcExists  bool
		wantBazelrcContent string
	}{
		{name: "downloader config absent is a no-op"},
		{name: "docker config exists is a no-op", createDownloader: true, createDockerConfig: true},
		{
			name:               "appends downloader config when present and docker config absent",
			createDownloader:   true,
			wantBazelrcExists:  true,
			wantBazelrcContent: "common --downloader_config=%CFG%\n",
		},
		{
			name:               "appends newline when existing bazelrc lacks trailing newline",
			createDownloader:   true,
			existingBazelrc:    "common --config=cluster",
			wantBazelrcExists:  true,
			wantBazelrcContent: "common --config=cluster\ncommon --downloader_config=%CFG%\n",
		},
		{
			name:               "idempotent when line already present",
			createDownloader:   true,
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
			cfgPath := filepath.Join(tmpDir, "bazel-downloader.cfg")
			if tc.createDownloader {
				require.NoError(t, os.WriteFile(cfgPath, []byte("rewrite https://ghcr.io/token(.*) http://127.0.0.1:4028/internal/github-ghcr-token$1\n"), 0o644))
			}
			bazelrcPath := filepath.Join(homeDir, ".bazelrc")
			if tc.existingBazelrc != "" {
				require.NoError(t, os.WriteFile(bazelrcPath, []byte(strings.ReplaceAll(tc.existingBazelrc, "%CFG%", cfgPath)), 0o644))
			}

			require.NoError(t, ensureBazelDownloaderConfig(homeDir, dockerDir, cfgPath))
			require.NoError(t, ensureBazelDownloaderConfig(homeDir, dockerDir, cfgPath))

			data, readErr := os.ReadFile(bazelrcPath)
			if !tc.wantBazelrcExists {
				assert.True(t, os.IsNotExist(readErr), "expected .bazelrc not to exist, got err=%v", readErr)
				return
			}
			require.NoError(t, readErr)
			assert.Equal(t, strings.ReplaceAll(tc.wantBazelrcContent, "%CFG%", cfgPath), string(data))
		})
	}

	t.Run("edge and error branches", func(t *testing.T) {
		t.Parallel()
		tmpDir := t.TempDir()
		cfgPath := filepath.Join(tmpDir, "bazel-downloader.cfg")
		require.NoError(t, os.WriteFile(cfgPath, []byte("rewrite x y\n"), 0o644))

		// Empty homeDir must be a no-op even when downloaderCfgPath exists and dockerConfigDir is empty.
		require.NoError(t, ensureBazelDownloaderConfig("", filepath.Join(tmpDir, "empty-docker"), cfgPath))

		homeDir := filepath.Join(tmpDir, "home")
		require.NoError(t, os.MkdirAll(filepath.Join(homeDir, ".docker"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(homeDir, ".docker", "config.json"), []byte(`{}`), 0o600))
		require.NoError(t, ensureBazelDownloaderConfig(homeDir, "", cfgPath))
		_, statErr := os.Stat(filepath.Join(homeDir, ".bazelrc"))
		assert.True(t, os.IsNotExist(statErr))

		regularFile := filepath.Join(tmpDir, "file")
		require.NoError(t, os.WriteFile(regularFile, []byte("x"), 0o644))
		assert.Error(t, ensureBazelDownloaderConfig(tmpDir, "", filepath.Join(regularFile, "cfg")))
		assert.Error(t, ensureBazelDownloaderConfig(tmpDir, regularFile, cfgPath))
		assert.Error(t, ensureBazelDownloaderConfig(regularFile, filepath.Join(tmpDir, "docker"), cfgPath))

		homeDirWithDir := filepath.Join(tmpDir, "home-dir-bazelrc")
		require.NoError(t, os.MkdirAll(filepath.Join(homeDirWithDir, ".bazelrc"), 0o755))
		assert.Error(t, ensureBazelDownloaderConfig(homeDirWithDir, filepath.Join(tmpDir, "docker"), cfgPath))

		roHome := filepath.Join(tmpDir, "ro-home")
		require.NoError(t, os.MkdirAll(roHome, 0o555))
		t.Cleanup(func() { _ = os.Chmod(roHome, 0o755) })
		assert.Error(t, ensureBazelDownloaderConfig(roHome, filepath.Join(tmpDir, "docker"), cfgPath))
	})

	t.Run("configureBazelDownloader wires env and extra runtime homes", func(t *testing.T) {
		t.Parallel()
		tmpDir := t.TempDir()
		cfgPath := filepath.Join(tmpDir, "bazel-downloader.cfg")
		require.NoError(t, os.WriteFile(cfgPath, []byte("rewrite x y\n"), 0o644))

		procHome, discordHome, ephemHome := filepath.Join(tmpDir, "proc"), filepath.Join(tmpDir, "discord"), filepath.Join(tmpDir, "ephem")
		badHomeFile := filepath.Join(tmpDir, "bad-home-file")
		require.NoError(t, os.WriteFile(badHomeFile, []byte("x"), 0o644))
		envMap := map[string]string{"HOME": procHome, "DOCKER_CONFIG": filepath.Join(tmpDir, "no-docker")}
		configureBazelDownloader(func(k string) string { return envMap[k] }, &cfgPath, discordHome, ephemHome, "", badHomeFile)

		want := "common --downloader_config=" + cfgPath + "\n"
		for _, h := range []string{procHome, discordHome, ephemHome} {
			got, err := os.ReadFile(filepath.Join(h, ".bazelrc"))
			require.NoError(t, err)
			assert.Equal(t, want, string(got))
		}

		freshHome := filepath.Join(tmpDir, "fresh-home")
		dockerWithCreds := filepath.Join(tmpDir, "docker-creds")
		require.NoError(t, os.MkdirAll(dockerWithCreds, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dockerWithCreds, "config.json"), []byte(`{}`), 0o600))
		envCreds := map[string]string{"HOME": freshHome, "DOCKER_CONFIG": dockerWithCreds}
		configureBazelDownloader(func(k string) string { return envCreds[k] }, &cfgPath)
		_, statErr := os.Stat(filepath.Join(freshHome, ".bazelrc"))
		assert.True(t, os.IsNotExist(statErr))
	})
}
