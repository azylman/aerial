// Package configrepo resolves the canonical config_repo settings with
// per-field fallback through legacy YAML keys and environment variables.
package configrepo

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/samber/oops"
	"gopkg.in/yaml.v3"
)

const errDomain = "pkg.configrepo"

// ConfigRepo is the canonical config_repo block of config.yaml.
type ConfigRepo struct {
	Owner                   string `yaml:"owner"                      json:"owner"`
	Name                    string `yaml:"name"                       json:"name"`
	GitHubAppID             string `yaml:"github_app_id"              json:"github_app_id"`
	GitHubAppInstallationID string `yaml:"github_app_installation_id" json:"github_app_installation_id"`
}

// LegacyValues carries values from service-specific legacy settings.
type LegacyValues struct {
	Owner, Name, GitHubAppID, GitHubAppInstallationID string
}

type rootDoc struct {
	ConfigRepo              ConfigRepo `yaml:"config_repo"`
	GitHubAppID             string     `yaml:"github_app_id"`
	GitHubAppInstallationID string     `yaml:"github_app_installation_id"`
}

// IsPlaceholder reports whether v is empty or a known placeholder value.
func IsPlaceholder(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "example-user", "your-github-username", "example-repo":
		return true
	}
	return false
}

// ParseRepoURL extracts owner and repo name from a GitHub repository URL.
func ParseRepoURL(raw string) (owner, name string) {
	s := strings.TrimSpace(raw)
	var path string
	switch {
	case strings.HasPrefix(s, "https://github.com/"):
		path = strings.TrimPrefix(s, "https://github.com/")
	case strings.HasPrefix(s, "http://github.com/"):
		path = strings.TrimPrefix(s, "http://github.com/")
	case strings.HasPrefix(s, "ssh://git@github.com/"):
		path = strings.TrimPrefix(s, "ssh://git@github.com/")
	case strings.HasPrefix(s, "git@github.com:"):
		path = strings.TrimPrefix(s, "git@github.com:")
	default:
		return "", ""
	}
	path = strings.Trim(path, "/")
	path = strings.TrimSuffix(path, ".git")
	path = strings.Trim(path, "/")
	parts := strings.Split(path, "/")
	if len(parts) != 2 || IsPlaceholder(parts[0]) || IsPlaceholder(parts[1]) {
		return "", ""
	}
	return parts[0], parts[1]
}

// RootConfigPathFromServicePath derives <root>/config.yaml from
// <root>/services/<svc>/<file>.yaml.
func RootConfigPathFromServicePath(serviceConfigPath string) string {
	if serviceConfigPath == "" {
		return ""
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(serviceConfigPath)))
	return filepath.Join(root, "config.yaml")
}

func pick(vals ...string) string {
	for _, v := range vals {
		if !IsPlaceholder(v) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func pickRepo(vals ...string) string {
	for _, v := range vals {
		t := strings.Trim(strings.TrimSpace(v), "/")
		if !IsPlaceholder(t) {
			return t
		}
	}
	return ""
}

// Resolve merges config.yaml, legacy values, and environment fallbacks.
func Resolve(configYAMLData []byte, legacy LegacyValues, getenv func(string) string) (ConfigRepo, error) {
	var doc rootDoc
	if len(configYAMLData) > 0 {
		if err := yaml.Unmarshal(configYAMLData, &doc); err != nil {
			return ConfigRepo{}, oops.In(errDomain).Wrapf(err, "parse config.yaml")
		}
	}
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	envOwner, envName := ParseRepoURL(getenv("AERIAL_CONFIG_REPO_URL"))
	return ConfigRepo{
		Owner: pickRepo(doc.ConfigRepo.Owner, legacy.Owner, envOwner),
		Name:  pickRepo(doc.ConfigRepo.Name, legacy.Name, envName),
		GitHubAppID: pick(doc.ConfigRepo.GitHubAppID, doc.GitHubAppID,
			legacy.GitHubAppID, getenv("GITHUB_APP_ID")),
		GitHubAppInstallationID: pick(doc.ConfigRepo.GitHubAppInstallationID,
			doc.GitHubAppInstallationID, legacy.GitHubAppInstallationID,
			getenv("GITHUB_APP_INSTALLATION_ID")),
	}, nil
}

// Load reads configYAMLPath (missing file is treated as empty) and resolves.
func Load(configYAMLPath string, readFile func(string) ([]byte, error), legacy LegacyValues, getenv func(string) string) (ConfigRepo, error) {
	var data []byte
	if configYAMLPath != "" && readFile != nil {
		b, err := readFile(configYAMLPath)
		switch {
		case err == nil:
			data = b
		case errors.Is(err, os.ErrNotExist):
		default:
			return ConfigRepo{}, oops.In(errDomain).Wrapf(err, "read %s", configYAMLPath)
		}
	}
	return Resolve(data, legacy, getenv)
}
