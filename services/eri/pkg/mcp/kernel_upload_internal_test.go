package mcp

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestKernelUploadLayout(t *testing.T) kernelUploadRoots {
	t.Helper()
	base := t.TempDir()
	brain := filepath.Join(base, "brain")
	runtimes := filepath.Join(base, "runtimes")
	require.NoError(t, os.MkdirAll(brain, 0o700))
	require.NoError(t, os.MkdirAll(runtimes, 0o700))
	return kernelUploadRoots{
		brain:    brain,
		runtimes: runtimes,
		allowed:  []string{brain, runtimes},
	}
}

func writeFixtureFile(t *testing.T, path string, data []byte) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))
	require.NoError(t, os.WriteFile(path, data, 0o600))
}

func TestLoadKernelUploadFileWithRoots_AllowedArtifacts(t *testing.T) {
	t.Parallel()
	roots := newTestKernelUploadLayout(t)

	// Resolved /data/brain/<id> artifacts (direct, scratch, .user_uploaded).
	brainArtifact := filepath.Join(roots.brain, "conv-1", "report.txt")
	writeFixtureFile(t, brainArtifact, []byte("brain-artifact"))

	scratchArtifact := filepath.Join(roots.brain, "conv-1", "scratch", "notes.txt")
	writeFixtureFile(t, scratchArtifact, []byte("scratch-artifact"))

	uploadedArtifact := filepath.Join(roots.brain, "conv-1", ".user_uploaded", "photo.txt")
	writeFixtureFile(t, uploadedArtifact, []byte("user-uploaded"))

	// Discord runtime symlink: runtimes/discord/.gemini/antigravity-cli/brain -> brain.
	discordBrainLink := filepath.Join(roots.runtimes, "discord", ".gemini", "antigravity-cli", "brain")
	require.NoError(t, os.MkdirAll(filepath.Dir(discordBrainLink), 0o700))
	require.NoError(t, os.Symlink(roots.brain, discordBrainLink))
	discordSymlinkArtifact := filepath.Join(discordBrainLink, "conv-1", "report.txt")

	// Ephemeral runtime real dir: runtimes/ephemeral/.gemini/antigravity-cli/brain/<id>/file.
	ephemeralArtifact := filepath.Join(roots.runtimes, "ephemeral", ".gemini", "antigravity-cli", "brain", "conv-2", "out.txt")
	writeFixtureFile(t, ephemeralArtifact, []byte("ephemeral-artifact"))

	// Legacy antigravity brain path.
	legacyArtifact := filepath.Join(roots.runtimes, "discord", ".gemini", "antigravity", "brain", "conv-3", "legacy.txt")
	writeFixtureFile(t, legacyArtifact, []byte("legacy-artifact"))

	tests := []struct {
		name     string
		path     string
		wantName string
		wantSize int64
	}{
		{name: "direct brain artifact", path: brainArtifact, wantName: "report.txt", wantSize: int64(len("brain-artifact"))},
		{name: "brain scratch artifact", path: scratchArtifact, wantName: "notes.txt", wantSize: int64(len("scratch-artifact"))},
		{name: "brain user uploaded artifact", path: uploadedArtifact, wantName: "photo.txt", wantSize: int64(len("user-uploaded"))},
		{name: "runtime brain symlink to brain artifact", path: discordSymlinkArtifact, wantName: "report.txt", wantSize: int64(len("brain-artifact"))},
		{name: "ephemeral runtime real brain artifact", path: ephemeralArtifact, wantName: "out.txt", wantSize: int64(len("ephemeral-artifact"))},
		{name: "legacy antigravity runtime brain artifact", path: legacyArtifact, wantName: "legacy.txt", wantSize: int64(len("legacy-artifact"))},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			payload, size, err := loadKernelUploadFileWithRoots(tc.path, MaxKernelUploadTotalBytes, roots)
			require.NoError(t, err)
			assert.Equal(t, tc.wantName, payload.Name)
			assert.Equal(t, tc.wantSize, size)
		})
	}
}

func TestLoadKernelUploadFileWithRoots_DeniedLocationsAndSymlinks(t *testing.T) {
	t.Parallel()
	roots := newTestKernelUploadLayout(t)

	brainConfig := filepath.Join(roots.brain, "discord", ".config", "link-cli-nodejs", "config.json")
	writeFixtureFile(t, brainConfig, []byte(`{"token":"secret"}`))

	runtimeConfig := filepath.Join(roots.runtimes, "discord", ".config", "link-cli-nodejs", "config.json")
	writeFixtureFile(t, runtimeConfig, []byte(`{"token":"secret"}`))

	runtimeCodex := filepath.Join(roots.runtimes, "discord", ".codex", "auth.json")
	writeFixtureFile(t, runtimeCodex, []byte(`{"token":"secret"}`))

	runtimeClaude := filepath.Join(roots.runtimes, "discord", ".claude", ".credentials.json")
	writeFixtureFile(t, runtimeClaude, []byte(`{"token":"secret"}`))

	runtimeGeminiTok := filepath.Join(roots.runtimes, "discord", ".gemini", "antigravity-cli", "antigravity-oauth-token")
	writeFixtureFile(t, runtimeGeminiTok, []byte("secret"))

	runtimeGeminiState := filepath.Join(roots.runtimes, "discord", ".gemini", "antigravity-cli", "jetski_state.pbtxt")
	writeFixtureFile(t, runtimeGeminiState, []byte("secret"))

	runtimeMuse := filepath.Join(roots.runtimes, "ephemeral", ".config", "muse", "auth.json")
	writeFixtureFile(t, runtimeMuse, []byte(`{"token":"secret"}`))

	runtimeBrainDir := filepath.Join(roots.runtimes, "ephemeral", ".gemini", "antigravity-cli", "brain", "conv-2")
	require.NoError(t, os.MkdirAll(runtimeBrainDir, 0o700))

	runtimeWrongTop := filepath.Join(roots.runtimes, "discord", ".other", "antigravity-cli", "brain", "conv-2", "file.txt")
	writeFixtureFile(t, runtimeWrongTop, []byte("secret"))

	runtimeWrongEngine := filepath.Join(roots.runtimes, "discord", ".gemini", "other-cli", "brain", "conv-2", "file.txt")
	writeFixtureFile(t, runtimeWrongEngine, []byte("secret"))

	brainAuthFile := filepath.Join(roots.brain, "conv-1", "auth.json")
	writeFixtureFile(t, brainAuthFile, []byte(`{"token":"secret"}`))

	discordBrainLink := filepath.Join(roots.runtimes, "discord", ".gemini", "antigravity-cli", "brain")
	require.NoError(t, os.MkdirAll(filepath.Dir(discordBrainLink), 0o700))
	require.NoError(t, os.Symlink(roots.brain, discordBrainLink))
	brainConfigViaSymlink := filepath.Join(discordBrainLink, "discord", ".config", "link-cli-nodejs", "config.json")

	linkToBrainConfig := filepath.Join(roots.brain, "conv-1", "innocent.png")
	writeFixtureFile(t, filepath.Join(roots.brain, "conv-1", "placeholder.txt"), []byte("ok"))
	require.NoError(t, os.Symlink(brainConfig, linkToBrainConfig))

	linkToCodexAuth := filepath.Join(roots.brain, "conv-1", "innocent-codex.png")
	require.NoError(t, os.Symlink(runtimeCodex, linkToCodexAuth))

	tests := []struct {
		name string
		path string
	}{
		{name: "brain .config regular file", path: brainConfig},
		{name: "runtime .config regular file", path: runtimeConfig},
		{name: "runtime .codex auth regular file", path: runtimeCodex},
		{name: "runtime .claude credentials regular file", path: runtimeClaude},
		{name: "runtime .gemini oauth token regular file", path: runtimeGeminiTok},
		{name: "runtime .gemini jetski state regular file", path: runtimeGeminiState},
		{name: "runtime .config muse auth regular file", path: runtimeMuse},
		{name: "runtime brain directory without artifact", path: runtimeBrainDir},
		{name: "runtime deep path outside .gemini", path: runtimeWrongTop},
		{name: "runtime deep path outside antigravity brain", path: runtimeWrongEngine},
		{name: "brain denied credential filename", path: brainAuthFile},
		{name: "brain .config reached via runtime brain symlink", path: brainConfigViaSymlink},
		{name: "brain artifact symlink targeting brain .config", path: linkToBrainConfig},
		{name: "brain artifact symlink targeting runtime .codex auth", path: linkToCodexAuth},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, _, err := loadKernelUploadFileWithRoots(tc.path, MaxKernelUploadTotalBytes, roots)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "restricted credential or configuration location")
		})
	}
}
