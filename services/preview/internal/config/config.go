// Package config loads and validates runtime configuration for the preview service.
package config

import (
	"strconv"
	"strings"
	"time"

	"github.com/samber/oops"
)

const (
	errDomain = "preview.config"

	// DefaultPort is the default HTTP listen port.
	DefaultPort = 4033
	// DefaultDataDir is the default directory for persisted preview bundles and metadata.
	DefaultDataDir = "/data/previews"
	// DefaultTTL is the default retention window for a published preview.
	DefaultTTL = 72 * time.Hour
	// DefaultMaxBundleBytes caps incoming raw or gzip-compressed archive size (50 MiB).
	DefaultMaxBundleBytes int64 = 50 << 20
	// DefaultMaxExtractedBytes caps total uncompressed bytes extracted per bundle (100 MiB).
	DefaultMaxExtractedBytes int64 = 100 << 20
	// DefaultMaxFiles caps total archive entries allowed per bundle.
	DefaultMaxFiles = 2000
	// DefaultMaxPreviews caps the number of active previews retained on disk.
	DefaultMaxPreviews = 100
	// DefaultSweepInterval is the default cadence for expired preview cleanup.
	DefaultSweepInterval = 5 * time.Minute

	maxPort = 65535
)

// Config holds runtime settings for the preview service.
type Config struct {
	Port              int
	DataDir           string
	DefaultTTL        time.Duration
	MaxBundleBytes    int64
	MaxExtractedBytes int64
	MaxFiles          int
	MaxPreviews       int
	SweepInterval     time.Duration
}

// Load parses preview configuration from getenv, applying defaults and validating limits.
func Load(getenv func(string) string) (Config, error) {
	lookup := func(key string) string {
		if getenv == nil {
			return ""
		}
		return strings.TrimSpace(getenv(key))
	}

	cfg := Config{
		Port:              DefaultPort,
		DataDir:           DefaultDataDir,
		DefaultTTL:        DefaultTTL,
		MaxBundleBytes:    DefaultMaxBundleBytes,
		MaxExtractedBytes: DefaultMaxExtractedBytes,
		MaxFiles:          DefaultMaxFiles,
		MaxPreviews:       DefaultMaxPreviews,
		SweepInterval:     DefaultSweepInterval,
	}

	var err error
	if cfg.Port, err = parsePositiveInt(lookup, "PREVIEW_PORT", cfg.Port); err != nil {
		return Config{}, err
	}
	if cfg.Port > maxPort {
		return Config{}, oops.In(errDomain).With("key", "PREVIEW_PORT").With("value", cfg.Port).Errorf("PREVIEW_PORT must be <= %d", maxPort)
	}
	if v := lookup("PREVIEW_DATA_DIR"); v != "" {
		cfg.DataDir = v
	}
	if cfg.DefaultTTL, err = parsePositiveDuration(lookup, "PREVIEW_DEFAULT_TTL", cfg.DefaultTTL); err != nil {
		return Config{}, err
	}
	if cfg.MaxBundleBytes, err = parsePositiveInt64(lookup, "PREVIEW_MAX_BUNDLE_BYTES", cfg.MaxBundleBytes); err != nil {
		return Config{}, err
	}
	if cfg.MaxExtractedBytes, err = parsePositiveInt64(lookup, "PREVIEW_MAX_EXTRACTED_BYTES", cfg.MaxExtractedBytes); err != nil {
		return Config{}, err
	}
	if cfg.MaxFiles, err = parsePositiveInt(lookup, "PREVIEW_MAX_FILES", cfg.MaxFiles); err != nil {
		return Config{}, err
	}
	if cfg.MaxPreviews, err = parsePositiveInt(lookup, "PREVIEW_MAX_PREVIEWS", cfg.MaxPreviews); err != nil {
		return Config{}, err
	}
	if cfg.SweepInterval, err = parsePositiveDuration(lookup, "PREVIEW_SWEEP_INTERVAL", cfg.SweepInterval); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

func parsePositiveInt(lookup func(string) string, key string, def int) (int, error) {
	raw := lookup(key)
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil {
		return 0, oops.In(errDomain).With("key", key).With("value", raw).Wrapf(err, "parse %s", key)
	}
	if n <= 0 {
		return 0, oops.In(errDomain).With("key", key).With("value", n).Errorf("%s must be positive", key)
	}
	return n, nil
}

func parsePositiveInt64(lookup func(string) string, key string, def int64) (int64, error) {
	raw := lookup(key)
	if raw == "" {
		return def, nil
	}
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, oops.In(errDomain).With("key", key).With("value", raw).Wrapf(err, "parse %s", key)
	}
	if n <= 0 {
		return 0, oops.In(errDomain).With("key", key).With("value", n).Errorf("%s must be positive", key)
	}
	return n, nil
}

func parsePositiveDuration(lookup func(string) string, key string, def time.Duration) (time.Duration, error) {
	raw := lookup(key)
	if raw == "" {
		return def, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, oops.In(errDomain).With("key", key).With("value", raw).Wrapf(err, "parse %s", key)
	}
	if d <= 0 {
		return 0, oops.In(errDomain).With("key", key).With("value", raw).Errorf("%s must be positive", key)
	}
	return d, nil
}
