// Package config loads and validates declarative YAML configuration for the preview service.
package config

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/samber/oops"
	"gopkg.in/yaml.v3"
)

const (
	errDomain = "preview.config"

	// DefaultPort is the default HTTP listen port.
	DefaultPort = 4033
	// DefaultDataDir is the default directory for persisted preview bundles and metadata.
	DefaultDataDir = "/data/previews"
	// DefaultStorybookDir is the default directory containing the bundled @aerial/ui Storybook static build.
	DefaultStorybookDir = "/app/storybook"
	// DefaultUIDir is the default directory containing the built React preview UI assets.
	DefaultUIDir = "/app/ui"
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
	Port              int           `yaml:"port"`
	DataDir           string        `yaml:"data_dir"`
	StorybookDir      string        `yaml:"storybook_dir"`
	UIDir             string        `yaml:"ui_dir"`
	DefaultTTL        time.Duration `yaml:"default_ttl"`
	MaxBundleBytes    int64         `yaml:"max_bundle_bytes"`
	MaxExtractedBytes int64         `yaml:"max_extracted_bytes"`
	MaxFiles          int           `yaml:"max_files"`
	MaxPreviews       int           `yaml:"max_previews"`
	SweepInterval     time.Duration `yaml:"sweep_interval"`
}

func defaultConfig() Config {
	return Config{
		Port:              DefaultPort,
		DataDir:           DefaultDataDir,
		StorybookDir:      DefaultStorybookDir,
		UIDir:             DefaultUIDir,
		DefaultTTL:        DefaultTTL,
		MaxBundleBytes:    DefaultMaxBundleBytes,
		MaxExtractedBytes: DefaultMaxExtractedBytes,
		MaxFiles:          DefaultMaxFiles,
		MaxPreviews:       DefaultMaxPreviews,
		SweepInterval:     DefaultSweepInterval,
	}
}

// LoadFile reads preview configuration from a YAML file at path.
// An empty path returns default configuration.
func LoadFile(path string) (Config, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return defaultConfig(), nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, oops.In(errDomain).With("path", path).Wrapf(err, "read config file")
	}
	return Parse(data)
}

// Parse decodes strict YAML preview configuration, applying defaults for omitted
// fields and validating port bounds and positive limits.
func Parse(data []byte) (Config, error) {
	cfg := defaultConfig()
	if len(bytes.TrimSpace(data)) == 0 {
		return cfg, nil
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&cfg); err != nil && !errors.Is(err, io.EOF) {
		return Config{}, oops.In(errDomain).Wrapf(err, "parse config yaml")
	}
	cfg.DataDir = strings.TrimSpace(cfg.DataDir)
	cfg.StorybookDir = strings.TrimSpace(cfg.StorybookDir)
	cfg.UIDir = strings.TrimSpace(cfg.UIDir)
	if err := validate(cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func validate(cfg Config) error {
	if cfg.Port <= 0 || cfg.Port > maxPort {
		return oops.In(errDomain).With("field", "port").With("value", cfg.Port).Errorf("port must be between 1 and %d", maxPort)
	}
	if cfg.DataDir == "" {
		return oops.In(errDomain).With("field", "data_dir").New("data_dir must not be empty")
	}
	if cfg.DefaultTTL <= 0 {
		return oops.In(errDomain).With("field", "default_ttl").With("value", cfg.DefaultTTL).New("default_ttl must be positive")
	}
	if cfg.MaxBundleBytes <= 0 {
		return oops.In(errDomain).With("field", "max_bundle_bytes").With("value", cfg.MaxBundleBytes).New("max_bundle_bytes must be positive")
	}
	if cfg.MaxExtractedBytes <= 0 {
		return oops.In(errDomain).With("field", "max_extracted_bytes").With("value", cfg.MaxExtractedBytes).New("max_extracted_bytes must be positive")
	}
	if cfg.MaxFiles <= 0 {
		return oops.In(errDomain).With("field", "max_files").With("value", cfg.MaxFiles).New("max_files must be positive")
	}
	if cfg.MaxPreviews <= 0 {
		return oops.In(errDomain).With("field", "max_previews").With("value", cfg.MaxPreviews).New("max_previews must be positive")
	}
	if cfg.SweepInterval <= 0 {
		return oops.In(errDomain).With("field", "sweep_interval").With("value", cfg.SweepInterval).New("sweep_interval must be positive")
	}
	return nil
}
