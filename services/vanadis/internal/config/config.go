// Package config holds Vanadis runtime configuration types and loaders.
package config

import (
	"os"
	"strings"

	"github.com/azylman/aerial/pkg/k8sauth"
	"github.com/azylman/aerial/pkg/pgutil"
	"github.com/azylman/aerial/pkg/strutil"
)

// Config holds runtime configuration for the Vanadis orchestrator service.
type Config struct {
	Port        string
	PostgresURL string
	BrainURL    string
	NATSURL     string
	Auth        k8sauth.Config
}

// RestateConfig holds Restate durable workflow runtime configuration for Vanadis.
type RestateConfig struct {
	RestateIngressURL string
}

// LoadConfigFromEnv initializes configuration from environment variables.
func LoadConfigFromEnv() (Config, error) {
	pgURL, err := pgutil.BuildPostgresDSN(os.Getenv, "aerial")
	if err != nil {
		return Config{}, err
	}
	return Config{
		Port:        strutil.FirstNonEmpty(os.Getenv("PORT"), "4025"),
		PostgresURL: pgURL,
		BrainURL:    strings.TrimRight(strings.TrimSpace(os.Getenv("ERI_URL")), "/"),
		NATSURL:     os.Getenv("NATS_URL"),
		Auth:        k8sauth.Config{Enabled: strings.EqualFold(os.Getenv("K8S_AUTH_ENABLED"), "true")},
	}, nil
}

// LoadRestateConfig loads Restate configuration from RESTATE_INGRESS_URL.
func LoadRestateConfig() RestateConfig {
	return RestateConfig{
		RestateIngressURL: strings.TrimRight(strings.TrimSpace(os.Getenv("RESTATE_INGRESS_URL")), "/"),
	}
}
