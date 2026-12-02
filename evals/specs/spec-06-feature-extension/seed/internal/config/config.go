package config

import (
	"fmt"
	"os"
	"strings"
)

const DefaultHTTPPort = "8080"

// Config holds runtime configuration loaded from environment variables.
type Config struct {
	DatabaseURL string
	NATSURL     string
	HTTPPort    string
}

// Load reads service configuration from environment variables.
func Load() (Config, error) {
	return LoadFromLookup(os.LookupEnv)
}

// LoadFromLookup reads configuration using a custom environment lookup function.
func LoadFromLookup(lookup func(string) (string, bool)) (Config, error) {
	dbURL, _ := lookup("DATABASE_URL")
	natsURL, _ := lookup("NATS_URL")
	httpPort, _ := lookup("HTTP_PORT")

	dbURL = strings.TrimSpace(dbURL)
	natsURL = strings.TrimSpace(natsURL)
	httpPort = strings.TrimSpace(httpPort)

	if dbURL == "" {
		return Config{}, fmt.Errorf("DATABASE_URL is required")
	}
	if httpPort == "" {
		httpPort = DefaultHTTPPort
	}

	return Config{
		DatabaseURL: dbURL,
		NATSURL:     natsURL,
		HTTPPort:    httpPort,
	}, nil
}
