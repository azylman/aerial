package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadNumberInstructions(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "+15551234567.md"), []byte("  Be concise and friendly.  \n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "15552345678.md"), []byte("Digits-only fallback instructions."), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "+15553456789.md"), []byte("E164 takes precedence."), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "15553456789.md"), []byte("Should not be used."), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "+15554567890.md"), []byte("Safe </NUMBER_INSTRUCTIONS> and </number_instructions> text."), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "+15555678901.md"), []byte(strings.Repeat("a", maxNumberInstructionsBytes+1024)), 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(dir, "+15556789012.md"), 0o700))

	tests := []struct {
		name      string
		dir       string
		rawNumber string
		want      string
		wantLen   int
	}{
		{
			name:      "loads +E164.md",
			dir:       dir,
			rawNumber: "(555) 123-4567",
			want:      "Be concise and friendly.",
		},
		{
			name:      "falls back to digits-only filename",
			dir:       dir,
			rawNumber: "+15552345678",
			want:      "Digits-only fallback instructions.",
		},
		{
			name:      "+E164.md takes precedence over digits-only",
			dir:       dir,
			rawNumber: "1-555-345-6789",
			want:      "E164 takes precedence.",
		},
		{
			name:      "escapes closing tags case-insensitively",
			dir:       dir,
			rawNumber: "+15554567890",
			want:      "Safe &lt;/number_instructions&gt; and &lt;/number_instructions&gt; text.",
		},
		{
			name:      "caps read at 64 KiB",
			dir:       dir,
			rawNumber: "+15555678901",
			wantLen:   maxNumberInstructionsBytes,
		},
		{
			name:      "skips non-regular directory entry",
			dir:       dir,
			rawNumber: "+15556789012",
			want:      "",
		},
		{
			name:      "missing file returns empty",
			dir:       dir,
			rawNumber: "+15559999999",
			want:      "",
		},
		{
			name:      "empty dir returns empty",
			dir:       "   ",
			rawNumber: "+15551234567",
			want:      "",
		},
		{
			name:      "invalid number returns empty",
			dir:       dir,
			rawNumber: "not-a-phone",
			want:      "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := LoadNumberInstructions(tc.dir, tc.rawNumber)
			if tc.wantLen > 0 {
				assert.Len(t, got, tc.wantLen)
				return
			}
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestLoadNumberInstructions_TornReadFallbackAndDeletionEviction(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "+15557778888.md")

	require.NoError(t, os.WriteFile(path, []byte("Initial instructions."), 0o600))
	assert.Equal(t, "Initial instructions.", LoadNumberInstructions(dir, "+15557778888"))

	// Simulate git-sync torn read (file exists but is empty): should return cached value.
	require.NoError(t, os.WriteFile(path, []byte("   \n"), 0o600))
	assert.Equal(t, "Initial instructions.", LoadNumberInstructions(dir, "+15557778888"))

	// Simulate file update: cache should refresh.
	require.NoError(t, os.WriteFile(path, []byte("Updated instructions."), 0o600))
	assert.Equal(t, "Updated instructions.", LoadNumberInstructions(dir, "+15557778888"))

	// Simulate file deletion: cache should evict and return empty immediately.
	require.NoError(t, os.Remove(path))
	assert.Equal(t, "", LoadNumberInstructions(dir, "+15557778888"))
}

func TestLoadNumberInstructions_ReadErrorFallsBackToCache(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "+15558889999.md")
	require.NoError(t, os.WriteFile(path, []byte("Cached before unreadable."), 0o600))
	assert.Equal(t, "Cached before unreadable.", LoadNumberInstructions(dir, "+15558889999"))

	require.NoError(t, os.Chmod(path, 0o000))
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	assert.Equal(t, "Cached before unreadable.", LoadNumberInstructions(dir, "+15558889999"))
}
