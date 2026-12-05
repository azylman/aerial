// Package config holds vanadis-nats runtime configuration.
package config

import (
	"errors"
	"os"
	"strings"

	"github.com/azylman/aerial/pkg/strutil"
)

// Config holds runtime configuration for the vanadis-nats bridge service.
type Config struct {
	Port              string
	NATSURL           string
	RestateIngressURL string
}

// ErrRestateIngressURLRequired reports a config with no Restate ingress URL.
var ErrRestateIngressURLRequired = errors.New("restate ingress URL is required: set RESTATE_INGRESS_URL")

// Validate reports missing required settings so startup fails with a clear error.
func (c Config) Validate() error {
	if c.RestateIngressURL == "" {
		return ErrRestateIngressURLRequired
	}
	return nil
}

// LoadConfigFromEnv initializes configuration from environment variables.
func LoadConfigFromEnv() Config {
	return Config{
		Port:              strutil.FirstNonEmpty(os.Getenv("PORT"), "4027"),
		NATSURL:           os.Getenv("NATS_URL"),
		RestateIngressURL: strings.TrimRight(strings.TrimSpace(os.Getenv("RESTATE_INGRESS_URL")), "/"),
	}
}
