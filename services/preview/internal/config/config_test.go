package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func envFromMap(values map[string]string) func(string) string {
	return func(key string) string {
		return values[key]
	}
}

func TestLoad_Defaults(t *testing.T) {
	t.Parallel()

	cfg, err := Load(nil)
	require.NoError(t, err)
	assert.Equal(t, Config{
		Port:              4033,
		DataDir:           "/data/previews",
		DefaultTTL:        72 * time.Hour,
		MaxBundleBytes:    50 << 20,
		MaxExtractedBytes: 100 << 20,
		MaxFiles:          2000,
		MaxPreviews:       100,
		SweepInterval:     5 * time.Minute,
	}, cfg)
}

func TestLoad_Overrides(t *testing.T) {
	t.Parallel()

	cfg, err := Load(envFromMap(map[string]string{
		"PREVIEW_PORT":                "8080",
		"PREVIEW_DATA_DIR":            " /tmp/previews ",
		"PREVIEW_DEFAULT_TTL":         "24h",
		"PREVIEW_MAX_BUNDLE_BYTES":    "1024",
		"PREVIEW_MAX_EXTRACTED_BYTES": "4096",
		"PREVIEW_MAX_FILES":           "50",
		"PREVIEW_MAX_PREVIEWS":        "10",
		"PREVIEW_SWEEP_INTERVAL":      "30s",
	}))
	require.NoError(t, err)
	assert.Equal(t, Config{
		Port:              8080,
		DataDir:           "/tmp/previews",
		DefaultTTL:        24 * time.Hour,
		MaxBundleBytes:    1024,
		MaxExtractedBytes: 4096,
		MaxFiles:          50,
		MaxPreviews:       10,
		SweepInterval:     30 * time.Second,
	}, cfg)
}

func TestLoad_InvalidValues(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		key  string
		val  string
	}{
		{name: "port non-numeric", key: "PREVIEW_PORT", val: "abc"},
		{name: "port zero", key: "PREVIEW_PORT", val: "0"},
		{name: "port negative", key: "PREVIEW_PORT", val: "-1"},
		{name: "port too high", key: "PREVIEW_PORT", val: "65536"},
		{name: "ttl invalid", key: "PREVIEW_DEFAULT_TTL", val: "notaduration"},
		{name: "ttl zero", key: "PREVIEW_DEFAULT_TTL", val: "0s"},
		{name: "ttl negative", key: "PREVIEW_DEFAULT_TTL", val: "-1m"},
		{name: "max bundle non-numeric", key: "PREVIEW_MAX_BUNDLE_BYTES", val: "big"},
		{name: "max bundle zero", key: "PREVIEW_MAX_BUNDLE_BYTES", val: "0"},
		{name: "max extracted non-numeric", key: "PREVIEW_MAX_EXTRACTED_BYTES", val: "big"},
		{name: "max extracted negative", key: "PREVIEW_MAX_EXTRACTED_BYTES", val: "-5"},
		{name: "max files invalid", key: "PREVIEW_MAX_FILES", val: "x"},
		{name: "max files zero", key: "PREVIEW_MAX_FILES", val: "0"},
		{name: "max previews invalid", key: "PREVIEW_MAX_PREVIEWS", val: "x"},
		{name: "max previews negative", key: "PREVIEW_MAX_PREVIEWS", val: "-2"},
		{name: "sweep interval invalid", key: "PREVIEW_SWEEP_INTERVAL", val: "soon"},
		{name: "sweep interval zero", key: "PREVIEW_SWEEP_INTERVAL", val: "0s"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := Load(envFromMap(map[string]string{tc.key: tc.val}))
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.key)
		})
	}
}
