package config

import (
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/samber/oops"
	"gopkg.in/yaml.v3"

	"github.com/azylman/aerial/pkg/httpkit"
)

// errDomain is the oops domain for errors raised by this package.
const errDomain = "console.config"

// DefaultConfigPath is the canonical in-container configuration path.
const DefaultConfigPath = "/config/console.yaml"

// DefaultStartpageConfigPath is the default path for the optional user startpage YAML overlay.
const DefaultStartpageConfigPath = "/config/startpage/startpage.yaml"

var localConfigPath = "/local/config.yaml"

// ResolveConfigPath returns the config file path, checking CONFIG_PATH env,
// then /local/config.yaml (if size > 0), falling back to fallbackPath.
func ResolveConfigPath(fallbackPath string) string {
	if fallbackPath != "" {
		return httpkit.ResolveConfigPathWithLocal("CONFIG_PATH", localConfigPath, fallbackPath)
	}
	return httpkit.ResolveConfigPathWithLocal("CONFIG_PATH", localConfigPath, DefaultConfigPath, "console.yaml", "config.yaml")
}

type rawUserConfig struct {
	GitHubRepos []string `yaml:"github_repos"`
}

// loadRawUserConfig parses and unmarshals rawUserConfig from the given path.
func loadRawUserConfig(configPath string) (rawUserConfig, bool) {
	configPath = strings.TrimSpace(configPath)
	if configPath == "" {
		return rawUserConfig{}, false
	}
	configPath = filepath.Clean(configPath)

	data, err := os.ReadFile(configPath)
	if err != nil {
		return rawUserConfig{}, false
	}

	var cfg rawUserConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		log.Printf("[Console] Warning: failed to parse %s: %v", configPath, err)
		return rawUserConfig{}, false
	}
	return cfg, true
}

// LoadConsoleRepos parses the list of GitHub repositories configured for console monitoring.
func LoadConsoleRepos(configPath string) []string {
	cfg, ok := loadRawUserConfig(configPath)
	if !ok {
		return nil
	}

	return parseConsoleRepos(cfg.GitHubRepos)
}

// ConsoleConfig holds configuration settings for the console web server.
type ConsoleConfig struct {
	Port                string
	BrainURL            string
	MemoryURL           string
	GHRepos             []string
	GHToken             string
	GitCommit           string
	ConfigPath          string
	KubeAPIServer       string
	VanadisURL          string
	HaroURL             string
	DocketURL           string
	StartpageConfigPath string
	// TokenPath is the ServiceAccount token file for brain/haro/vanadis requests; empty means
	// k8sauth.DefaultTokenPath.
	TokenPath string
}

// ConsoleYAMLConfig defines the declarative file schema for console.yaml.
type ConsoleYAMLConfig struct {
	Port                string   `yaml:"port"`
	EriURL              string   `yaml:"eri_url"`
	MemoryURL           string   `yaml:"memory_url"`
	GHRepos             []string `yaml:"github_repos"`
	ConfigPath          string   `yaml:"config_path"`
	KubeAPIServer       string   `yaml:"kube_api_server"`
	VanadisURL          string   `yaml:"vanadis_url"`
	HaroURL             string   `yaml:"haro_url"`
	DocketURL           string   `yaml:"docket_url"`
	StartpageConfigPath string   `yaml:"startpage_config_path"`
}

// LoadConfig loads configuration from path using os.Getenv.
func LoadConfig(path string) (ConsoleConfig, error) {
	return LoadConfigFile(path, os.Getenv)
}

func parseConsoleRepos(rawRepos []string) []string {
	var repos []string
	seen := make(map[string]bool)
	for _, r := range rawRepos {
		trimmed := strings.TrimSpace(r)
		if trimmed != "" && !seen[trimmed] {
			seen[trimmed] = true
			repos = append(repos, trimmed)
		}
	}
	return repos
}

func firstNonEmptyPort(val, fallback string) string {
	trimmed := strings.TrimSpace(val)
	if trimmed != "" {
		return trimmed
	}
	return fallback
}

// LoadConfigFile loads and strictly validates console configuration from a YAML file.
func LoadConfigFile(path string, lookup func(string) string) (ConsoleConfig, error) {
	if lookup == nil {
		lookup = os.Getenv
	}

	cleanPath := strings.TrimSpace(path)
	if cleanPath == "" {
		return ConsoleConfig{}, oops.In(errDomain).Errorf("config: path cannot be empty")
	}

	data, err := os.ReadFile(cleanPath)
	if err != nil {
		return ConsoleConfig{}, oops.In(errDomain).Wrapf(err, "config: failed to read %s", cleanPath)
	}

	var ycfg ConsoleYAMLConfig
	if err := yaml.Unmarshal(data, &ycfg); err != nil {
		return ConsoleConfig{}, oops.In(errDomain).Wrapf(err, "config: failed to parse YAML from %s", cleanPath)
	}

	port := strings.TrimSpace(ycfg.Port)
	if port == "" {
		return ConsoleConfig{}, oops.In(errDomain).Errorf("config: port is required in %s", cleanPath)
	}
	eriURL := strings.TrimSpace(ycfg.EriURL)
	if eriURL == "" {
		return ConsoleConfig{}, oops.In(errDomain).Errorf("config: eri_url is required in %s", cleanPath)
	}
	memoryURL := strings.TrimSpace(ycfg.MemoryURL)
	if memoryURL == "" {
		return ConsoleConfig{}, oops.In(errDomain).Errorf("config: memory_url is required in %s", cleanPath)
	}
	haroURL := strings.TrimSpace(ycfg.HaroURL)
	if haroURL == "" {
		return ConsoleConfig{}, oops.In(errDomain).Errorf("config: haro_url is required in %s", cleanPath)
	}
	vanadisURL := strings.TrimSpace(ycfg.VanadisURL)
	if vanadisURL == "" {
		return ConsoleConfig{}, oops.In(errDomain).Errorf("config: vanadis_url is required in %s", cleanPath)
	}

	repos := parseConsoleRepos(ycfg.GHRepos)
	if len(repos) == 0 {
		return ConsoleConfig{}, oops.In(errDomain).Errorf("config: github_repos is required in %s", cleanPath)
	}

	ghToken := strings.TrimSpace(lookup("GITHUB_PAT"))

	cfgPath := strings.TrimSpace(ycfg.ConfigPath)
	if cfgPath == "" {
		cfgPath = cleanPath
	}

	kubeAPIServer := strings.TrimSpace(ycfg.KubeAPIServer)
	if kubeAPIServer == "" {
		host := strings.TrimSpace(lookup("KUBERNETES_SERVICE_HOST"))
		if host != "" {
			kubePort := firstNonEmptyPort(lookup("KUBERNETES_SERVICE_PORT"), "443")
			kubeAPIServer = "https://" + net.JoinHostPort(host, kubePort)
		}
	}

	startpageConfigPath := strings.TrimSpace(ycfg.StartpageConfigPath)
	if startpageConfigPath == "" {
		startpageConfigPath = DefaultStartpageConfigPath
	}

	return ConsoleConfig{
		Port:                port,
		BrainURL:            eriURL,
		MemoryURL:           memoryURL,
		GHRepos:             repos,
		GHToken:             ghToken,
		ConfigPath:          cfgPath,
		KubeAPIServer:       kubeAPIServer,
		VanadisURL:          vanadisURL,
		HaroURL:             haroURL,
		DocketURL:           strings.TrimSpace(ycfg.DocketURL),
		StartpageConfigPath: startpageConfigPath,
	}, nil
}
