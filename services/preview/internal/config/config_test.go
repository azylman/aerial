package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadFile_EmptyPathReturnsDefaults(t *testing.T) {
	t.Parallel()

	cfg, err := LoadFile("   ")
	require.NoError(t, err)
	assert.Equal(t, Config{
		Port:              4033,
		DataDir:           "/data/previews",
		StorybookDir:      "/app/storybook",
		UIDir:             "/app/ui",
		DefaultTTL:        72 * time.Hour,
		MaxBundleBytes:    50 << 20,
		MaxExtractedBytes: 100 << 20,
		MaxFiles:          2000,
		MaxPreviews:       100,
		SweepInterval:     5 * time.Minute,
	}, cfg)
}

func TestLoadFile_ReadsAndOverrides(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "preview.yaml")
	err := os.WriteFile(path, []byte(`
port: 8080
data_dir: " /tmp/previews "
storybook_dir: " /tmp/storybook "
ui_dir: " /tmp/ui "
default_ttl: 24h
max_bundle_bytes: 1024
max_extracted_bytes: 4096
max_files: 50
max_previews: 10
sweep_interval: 30s
`), 0o600)
	require.NoError(t, err)

	cfg, err := LoadFile(path)
	require.NoError(t, err)
	assert.Equal(t, Config{
		Port:              8080,
		DataDir:           "/tmp/previews",
		StorybookDir:      "/tmp/storybook",
		UIDir:             "/tmp/ui",
		DefaultTTL:        24 * time.Hour,
		MaxBundleBytes:    1024,
		MaxExtractedBytes: 4096,
		MaxFiles:          50,
		MaxPreviews:       10,
		SweepInterval:     30 * time.Second,
	}, cfg)

	_, err = LoadFile(filepath.Join(t.TempDir(), "missing.yaml"))
	require.Error(t, err)
}

func TestParse_EmptyAndPartialYAML(t *testing.T) {
	t.Parallel()

	cfg, err := Parse([]byte("  \n"))
	require.NoError(t, err)
	assert.Equal(t, 4033, cfg.Port)

	cfg, err = Parse([]byte("port: 9090\n"))
	require.NoError(t, err)
	assert.Equal(t, 9090, cfg.Port)
	assert.Equal(t, "/data/previews", cfg.DataDir)
	assert.Equal(t, "/app/ui", cfg.UIDir)
	assert.Equal(t, 72*time.Hour, cfg.DefaultTTL)
}

func TestParse_InvalidValues(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		yaml string
		want string
	}{
		{name: "unknown field", yaml: "bogus: 1\n", want: "bogus"},
		{name: "bad syntax", yaml: "port: [1, 2\n", want: "parse config yaml"},
		{name: "port zero", yaml: "port: 0\n", want: "port"},
		{name: "port negative", yaml: "port: -1\n", want: "port"},
		{name: "port too high", yaml: "port: 65536\n", want: "port"},
		{name: "empty data dir", yaml: "data_dir: \"  \"\n", want: "data_dir"},
		{name: "ttl invalid", yaml: "default_ttl: notaduration\n", want: "parse config yaml"},
		{name: "ttl zero", yaml: "default_ttl: 0s\n", want: "default_ttl"},
		{name: "ttl negative", yaml: "default_ttl: -1m\n", want: "default_ttl"},
		{name: "max bundle zero", yaml: "max_bundle_bytes: 0\n", want: "max_bundle_bytes"},
		{name: "max extracted negative", yaml: "max_extracted_bytes: -5\n", want: "max_extracted_bytes"},
		{name: "max files zero", yaml: "max_files: 0\n", want: "max_files"},
		{name: "max previews negative", yaml: "max_previews: -2\n", want: "max_previews"},
		{name: "sweep interval zero", yaml: "sweep_interval: 0s\n", want: "sweep_interval"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := Parse([]byte(tc.yaml))
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.want)
		})
	}
}
