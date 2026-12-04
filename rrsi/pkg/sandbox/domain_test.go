package sandbox

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadDomainManifest_Valid(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	domainDir := filepath.Join(root, "domains", "system-design-resilience", "pulse")
	require.NoError(t, os.MkdirAll(filepath.Join(domainDir, "seed"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(domainDir, "requirements.md"), []byte("# spec\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(domainDir, "prompt.md"), []byte("build it\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(domainDir, "rrsi.json"), []byte(`{
		"schema_version": 1,
		"skill": "system-design-resilience",
		"spec": "requirements.md",
		"prompt_file": "prompt.md",
		"seed_dir": "seed",
		"verifier": "pulse-chaos",
		"critic_denylist": ["pulse-chaos", "BUILD_EVENTS"],
		"split": "id"
	}`), 0o644))

	got, err := LoadDomainManifest(domainDir, root, false)
	require.NoError(t, err)
	assert.Equal(t, 1, got.Manifest.SchemaVersion)
	assert.Equal(t, "system-design-resilience", got.Manifest.Skill)
	assert.Equal(t, "pulse-chaos", got.Manifest.Verifier)
	assert.Equal(t, []string{"pulse-chaos", "BUILD_EVENTS"}, got.Manifest.CriticDenylist)
	assert.Equal(t, filepath.Join(got.DomainDir, "requirements.md"), got.SpecPath)
	assert.Equal(t, filepath.Join(got.DomainDir, "prompt.md"), got.PromptFilePath)
	assert.Equal(t, filepath.Join(got.DomainDir, "seed"), got.SeedDir)
}

func TestLoadDomainManifest_ValidationErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		manifestJSON string
		allowRetired bool
		wantErr      string
	}{
		{
			name:         "bad_schema_version",
			manifestJSON: `{"schema_version": 2, "skill": "aerial-go", "spec": "requirements.md"}`,
			wantErr:      "unsupported schema_version",
		},
		{
			name:         "missing_skill",
			manifestJSON: `{"schema_version": 1, "spec": "requirements.md"}`,
			wantErr:      "manifest skill is required",
		},
		{
			name:         "invalid_skill_traversal",
			manifestJSON: `{"schema_version": 1, "skill": "../escape", "spec": "requirements.md"}`,
			wantErr:      "invalid manifest skill",
		},
		{
			name:         "missing_spec",
			manifestJSON: `{"schema_version": 1, "skill": "aerial-go"}`,
			wantErr:      "manifest spec is required",
		},
		{
			name:         "invalid_verifier_uppercase",
			manifestJSON: `{"schema_version": 1, "skill": "aerial-go", "spec": "requirements.md", "verifier": "Bad_Bin"}`,
			wantErr:      "invalid manifest verifier",
		},
		{
			name:         "invalid_verifier_traversal",
			manifestJSON: `{"schema_version": 1, "skill": "aerial-go", "spec": "requirements.md", "verifier": "../bin"}`,
			wantErr:      "invalid manifest verifier",
		},
		{
			name:         "retired_disallowed",
			manifestJSON: `{"schema_version": 1, "skill": "aerial-go", "spec": "requirements.md", "retired": true}`,
			allowRetired: false,
			wantErr:      "domain is retired",
		},
		{
			name:         "absolute_spec_path",
			manifestJSON: `{"schema_version": 1, "skill": "aerial-go", "spec": "/etc/passwd"}`,
			wantErr:      "must be relative",
		},
		{
			name:         "invalid_json",
			manifestJSON: `{not json`,
			wantErr:      "parse manifest",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			domainDir := filepath.Join(root, "domains", "aerial-go", "anvil")
			require.NoError(t, os.MkdirAll(domainDir, 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(domainDir, "requirements.md"), []byte("# spec\n"), 0o644))
			require.NoError(t, os.WriteFile(filepath.Join(domainDir, "rrsi.json"), []byte(tc.manifestJSON), 0o644))

			_, err := LoadDomainManifest(domainDir, root, tc.allowRetired)
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestLoadDomainManifest_RetiredAllowed(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	domainDir := filepath.Join(root, "domains", "system-design-resilience", "dockyard")
	require.NoError(t, os.MkdirAll(domainDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(domainDir, "requirements.md"), []byte("# spec\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(domainDir, "rrsi.json"), []byte(`{
		"schema_version": 1,
		"skill": "system-design-resilience",
		"spec": "requirements.md",
		"retired": true
	}`), 0o644))

	got, err := LoadDomainManifest(domainDir, root, true)
	require.NoError(t, err)
	assert.True(t, got.Manifest.Retired)
}

func TestLoadDomainManifest_SymlinkEscapeBlocked(t *testing.T) {
	t.Parallel()

	outside := t.TempDir()
	secretFile := filepath.Join(outside, "secret.txt")
	require.NoError(t, os.WriteFile(secretFile, []byte("secret"), 0o644))

	root := t.TempDir()
	domainDir := filepath.Join(root, "domains", "aerial-go", "anvil")
	require.NoError(t, os.MkdirAll(domainDir, 0o755))
	require.NoError(t, os.Symlink(secretFile, filepath.Join(domainDir, "requirements.md")))
	require.NoError(t, os.WriteFile(filepath.Join(domainDir, "rrsi.json"), []byte(`{
		"schema_version": 1,
		"skill": "aerial-go",
		"spec": "requirements.md"
	}`), 0o644))

	_, err := LoadDomainManifest(domainDir, root, false)
	require.Error(t, err)
	assert.ErrorContains(t, err, "resolves outside")
}

func TestLoadDomainManifest_RequiredArgs(t *testing.T) {
	t.Parallel()

	_, err := LoadDomainManifest("", "/tmp", false)
	require.ErrorContains(t, err, "domain directory is required")

	_, err = LoadDomainManifest("/tmp", "", false)
	require.ErrorContains(t, err, "domains root is required")

	_, err = LoadDomainManifest("/nonexistent/domain", "/nonexistent/root", false)
	require.ErrorContains(t, err, "resolve domains root")
}

func TestLoadDomainManifest_PathTypeErrors(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	domainDir := filepath.Join(root, "domains", "aerial-go", "anvil")
	require.NoError(t, os.MkdirAll(filepath.Join(domainDir, "asdir"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(domainDir, "requirements.md"), []byte("# spec\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(domainDir, "notadir"), []byte("file"), 0o644))

	tests := []struct {
		name         string
		manifestJSON string
		wantErr      string
	}{
		{
			name:         "spec_is_dir",
			manifestJSON: `{"schema_version": 1, "skill": "aerial-go", "spec": "asdir"}`,
			wantErr:      "is a directory",
		},
		{
			name:         "prompt_is_dir",
			manifestJSON: `{"schema_version": 1, "skill": "aerial-go", "spec": "requirements.md", "prompt_file": "asdir"}`,
			wantErr:      "is a directory",
		},
		{
			name:         "prompt_abs",
			manifestJSON: `{"schema_version": 1, "skill": "aerial-go", "spec": "requirements.md", "prompt_file": "/etc/passwd"}`,
			wantErr:      "must be relative",
		},
		{
			name:         "seed_not_dir",
			manifestJSON: `{"schema_version": 1, "skill": "aerial-go", "spec": "requirements.md", "seed_dir": "notadir"}`,
			wantErr:      "is not a directory",
		},
		{
			name:         "seed_abs",
			manifestJSON: `{"schema_version": 1, "skill": "aerial-go", "spec": "requirements.md", "seed_dir": "/tmp"}`,
			wantErr:      "must be relative",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := filepath.Join(t.TempDir(), "domains", "aerial-go", "anvil")
			require.NoError(t, os.MkdirAll(filepath.Join(d, "asdir"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(d, "requirements.md"), []byte("# spec\n"), 0o644))
			require.NoError(t, os.WriteFile(filepath.Join(d, "notadir"), []byte("file"), 0o644))
			require.NoError(t, os.WriteFile(filepath.Join(d, "rrsi.json"), []byte(tc.manifestJSON), 0o644))

			_, err := LoadDomainManifest(d, filepath.Dir(filepath.Dir(filepath.Dir(d))), false)
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}
