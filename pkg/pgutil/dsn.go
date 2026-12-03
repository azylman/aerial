package pgutil

import (
	"net"
	"net/url"
	"strings"

	"github.com/samber/oops"
)

// BuildPostgresDSN constructs a PostgreSQL connection DSN from environment lookup and optional defaultDB.
// If lookup is nil or both POSTGRES_HOST and POSTGRES_PASSWORD (and URL overrides) are empty, it returns "", nil.
// If POSTGRES_HOST is set without POSTGRES_PASSWORD (and no URL override is set), it returns an error.
func BuildPostgresDSN(lookup func(string) string, defaultDB string) (string, error) {
	if lookup == nil {
		return "", nil
	}
	rawURL := strings.TrimSpace(lookup("POSTGRES_URL"))
	if rawURL == "" {
		rawURL = strings.TrimSpace(lookup("DATABASE_URL"))
	}
	if rawURL != "" {
		if explicitDB := strings.TrimSpace(lookup("POSTGRES_DB")); explicitDB != "" {
			if u, err := url.Parse(rawURL); err == nil && u.Scheme != "" {
				u.Path = "/" + strings.TrimPrefix(explicitDB, "/")
				return u.String(), nil
			}
		}
		return rawURL, nil
	}

	dbHost := strings.TrimSpace(lookup("POSTGRES_HOST"))
	passVal := strings.TrimSpace(lookup("POSTGRES_PASSWORD"))
	if dbHost == "" && passVal != "" {
		dbHost = "postgres"
	}
	if dbHost == "" && passVal == "" {
		return "", nil
	}
	if passVal == "" {
		return "", oops.In(errDomain).Errorf("POSTGRES_PASSWORD is required when POSTGRES_HOST is set")
	}

	dbPort := strings.TrimSpace(lookup("POSTGRES_PORT"))
	if idx := strings.LastIndex(dbPort, ":"); idx >= 0 {
		dbPort = dbPort[idx+1:]
	}
	if dbPort == "" {
		dbPort = "5432"
	}
	dbUser := strings.TrimSpace(lookup("POSTGRES_USER"))
	if dbUser == "" {
		dbUser = "aerial"
	}
	dbName := strings.TrimSpace(lookup("POSTGRES_DB"))
	if dbName == "" {
		dbName = strings.TrimSpace(defaultDB)
	}
	if dbName == "" {
		dbName = "aerial"
	}
	dbName = strings.TrimPrefix(dbName, "/")

	u := &url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(dbUser, passVal),
		Host:     net.JoinHostPort(dbHost, dbPort),
		Path:     "/" + dbName,
		RawQuery: "sslmode=disable",
	}
	return u.String(), nil
}
