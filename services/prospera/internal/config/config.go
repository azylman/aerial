package config

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/samber/oops"
	"gopkg.in/yaml.v3"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/pgutil"
)

const errDomain = "prospera.config"

// DefaultConfigPath is the canonical in-container configuration path.
const DefaultConfigPath = "/config/prospera.yaml"

var localConfigPath = "/local/config.yaml"

// ResolveConfigPath returns the config file path, checking CONFIG_PATH env,
// then /local/config.yaml (if size > 0), falling back to fallbackPath.
func ResolveConfigPath(fallbackPath string) string {
	if fallbackPath != "" {
		return httpkit.ResolveConfigPathWithLocal("CONFIG_PATH", localConfigPath, fallbackPath)
	}
	return httpkit.ResolveConfigPathWithLocal("CONFIG_PATH", localConfigPath, DefaultConfigPath, "config.yaml")
}

// Config encapsulates configuration settings for services/prospera.
type Config struct {
	Port                  string
	DatabaseURL           string
	TwilioAccountSID      string
	TwilioAuthToken       string
	TwilioFromNumber      string
	PublicWebhookBaseURL  string
	GeminiAPIKey          string
	GeminiLiveModel       string
	GeminiFallbackModel   string
	GeminiVoiceName       string
	BrainURL              string
	GoogleMCPURL          string
	CovenURL              string
	WhisperURL            string
	DefaultDiscordChannel string
	SMSReplyAllowlist     []string
	SMSReplyChannel       string
	NumberInstructionsDir string
	CallbackWindowMinutes int
	MaxConcurrentCalls    int
	AllowFrom             []string
	NATSURL               string
	RestatePort           string
	RestateIngressURL     string
	RestateAdminURL       string
	RestateAdvertiseURL   string
	// TokenPath is the ServiceAccount token file sent to coven; empty means
	// k8sauth.DefaultTokenPath.
	TokenPath string
}

// ConfigSource yields the live configuration snapshot. Callers read Current()
// once per request, call, or batch and must never mutate the returned value.
type ConfigSource interface {
	Current() *Config
}

// ReloadableConfigSource is a ConfigSource that also serves the loopback-only
// git-sync reload webhook. *httpkit.Reloadable[Config] satisfies it.
type ReloadableConfigSource interface {
	ConfigSource
	Handler(service string) http.Handler
}

// ProsperaYAMLConfig defines the declarative file schema for prospera.yaml.
type ProsperaYAMLConfig struct {
	Port                  string   `yaml:"port"`
	NATSURL               string   `yaml:"nats_url"`
	EriURL                string   `yaml:"eri_url"`
	GoogleMCPURL          string   `yaml:"google_mcp_url"`
	CovenURL              string   `yaml:"coven_url"`
	WhisperURL            string   `yaml:"whisper_url"`
	DefaultDiscordChannel string   `yaml:"default_discord_channel"`
	SMSReplyAllowlist     []string `yaml:"sms_reply_allowlist"`
	SMSReplyChannel       string   `yaml:"sms_reply_channel"`
	NumberInstructionsDir string   `yaml:"number_instructions_dir"`
	PublicWebhookBaseURL  string   `yaml:"public_webhook_base_url"`
	GeminiLiveModel       string   `yaml:"gemini_live_model"`
	GeminiFallbackModel   string   `yaml:"gemini_fallback_model"`
	GeminiVoiceName       string   `yaml:"gemini_voice_name"`
	CallbackWindowMinutes int      `yaml:"callback_window_minutes"`
	MaxConcurrentCalls    int      `yaml:"max_concurrent_calls"`
	TwilioAccountSID      string   `yaml:"twilio_account_sid"`
	TwilioFromNumber      string   `yaml:"twilio_from_number"`
	RestatePort           string   `yaml:"restate_port"`
	RestateIngressURL     string   `yaml:"restate_ingress_url"`
	RestateAdminURL       string   `yaml:"restate_admin_url"`
	RestateAdvertiseURL   string   `yaml:"restate_advertise_url"`
}

var e164Regex = regexp.MustCompile(`^\+[1-9]\d{1,14}$`)

// NormalizeE164 normalizes a raw phone number into strict ITU-T E.164 format (+[1-9][0-9]{1,14}).
func NormalizeE164(raw string) (string, error) {
	cleaned := strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\r', '\n', '-', '.', '(', ')', '/', '\\':
			return -1
		default:
			return r
		}
	}, raw)

	if cleaned == "" {
		return "", oops.In(errDomain).Errorf("empty phone number")
	}

	var candidate string
	switch {
	case strings.HasPrefix(cleaned, "+"):
		candidate = cleaned
	case len(cleaned) == 11 && strings.HasPrefix(cleaned, "1"):
		candidate = "+" + cleaned
	case len(cleaned) == 10 && cleaned[0] >= '2' && cleaned[0] <= '9':
		candidate = "+1" + cleaned
	default:
		return "", oops.In(errDomain).Errorf("invalid E.164 phone number: %q", raw)
	}

	if !e164Regex.MatchString(candidate) {
		return "", oops.In(errDomain).Errorf("invalid E.164 phone number: %q", raw)
	}
	return candidate, nil
}

func parseFromNumber(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", oops.In(errDomain).Errorf("config: twilio_from_number is required")
	}
	normFrom, err := NormalizeE164(trimmed)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "config: invalid twilio_from_number")
	}
	return normFrom, nil
}

func parseAllowFrom(raw string) ([]string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return []string{}, nil
	}
	parts := strings.Split(trimmed, ",")
	var allowed []string
	for _, p := range parts {
		item := strings.TrimSpace(p)
		if item == "" {
			continue
		}
		norm, err := NormalizeE164(item)
		if err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "config: invalid ALLOW_FROM number %q", item)
		}
		allowed = append(allowed, norm)
	}
	return allowed, nil
}

func parseSMSReplyAllowlist(raw []string) ([]string, error) {
	allowed := []string{}
	seen := make(map[string]struct{}, len(raw))
	for _, entry := range raw {
		item := strings.TrimSpace(entry)
		if item == "" {
			continue
		}
		norm, err := NormalizeE164(item)
		if err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "config: invalid sms_reply_allowlist number %q", item)
		}
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		allowed = append(allowed, norm)
	}
	return allowed, nil
}

func validateProsperaYAML(ycfg ProsperaYAMLConfig, cleanPath string, eriURL string) error {
	if strings.TrimSpace(ycfg.Port) == "" {
		return oops.In(errDomain).Errorf("config: port is required in %s", cleanPath)
	}
	if eriURL == "" {
		return oops.In(errDomain).Errorf("config: eri_url is required in %s", cleanPath)
	}
	if strings.TrimSpace(ycfg.GoogleMCPURL) == "" {
		return oops.In(errDomain).Errorf("config: google_mcp_url is required in %s", cleanPath)
	}
	if strings.TrimSpace(ycfg.CovenURL) == "" {
		return oops.In(errDomain).Errorf("config: coven_url is required in %s", cleanPath)
	}
	if strings.TrimSpace(ycfg.DefaultDiscordChannel) == "" {
		return oops.In(errDomain).Errorf("config: default_discord_channel is required in %s", cleanPath)
	}
	if strings.TrimSpace(ycfg.TwilioAccountSID) == "" {
		return oops.In(errDomain).Errorf("config: twilio_account_sid is required in %s", cleanPath)
	}
	publicWebhookBaseURL := strings.TrimRight(strings.TrimSpace(ycfg.PublicWebhookBaseURL), "/")
	if publicWebhookBaseURL == "" {
		return oops.In(errDomain).Errorf("config: public_webhook_base_url is required in %s", cleanPath)
	}
	if !strings.HasPrefix(publicWebhookBaseURL, "https://") || len(publicWebhookBaseURL) <= len("https://") {
		return oops.In(errDomain).Errorf("config: public_webhook_base_url must be an https:// URL in %s", cleanPath)
	}
	if strings.TrimSpace(ycfg.GeminiLiveModel) == "" {
		return oops.In(errDomain).Errorf("config: gemini_live_model is required in %s", cleanPath)
	}
	if strings.TrimSpace(ycfg.GeminiFallbackModel) == "" {
		return oops.In(errDomain).Errorf("config: gemini_fallback_model is required in %s", cleanPath)
	}
	if strings.TrimSpace(ycfg.GeminiVoiceName) == "" {
		return oops.In(errDomain).Errorf("config: gemini_voice_name is required in %s", cleanPath)
	}
	if ycfg.CallbackWindowMinutes <= 0 {
		return oops.In(errDomain).Errorf("config: callback_window_minutes must be positive in %s", cleanPath)
	}
	if ycfg.MaxConcurrentCalls <= 0 {
		return oops.In(errDomain).Errorf("config: max_concurrent_calls must be positive in %s", cleanPath)
	}
	return nil
}

func resolveRestateConfig(ycfg ProsperaYAMLConfig, getenv func(string) string) (port, ingressURL, adminURL, advertiseURL string) {
	port = strings.TrimSpace(getenv("RESTATE_PORT"))
	if port == "" {
		port = strings.TrimSpace(ycfg.RestatePort)
	}
	if port == "" {
		port = "9080"
	}

	ingressURL = strings.TrimRight(strings.TrimSpace(getenv("RESTATE_INGRESS_URL")), "/")
	if ingressURL == "" {
		ingressURL = strings.TrimRight(strings.TrimSpace(ycfg.RestateIngressURL), "/")
	}
	if ingressURL == "" {
		ingressURL = "http://restate.aerial:8080"
	}

	adminURL = strings.TrimRight(strings.TrimSpace(getenv("RESTATE_ADMIN_URL")), "/")
	if adminURL == "" {
		adminURL = strings.TrimRight(strings.TrimSpace(ycfg.RestateAdminURL), "/")
	}
	if adminURL == "" {
		adminURL = "http://restate.aerial:9070"
	}

	advertiseURL = strings.TrimRight(strings.TrimSpace(ycfg.RestateAdvertiseURL), "/")
	if advertiseURL == "" {
		advertiseURL = "http://prospera.default.svc.cluster.local:9080"
	}
	return port, ingressURL, adminURL, advertiseURL
}

// LoadConfigFile loads and strictly validates configuration from the YAML file at path and secrets from getenv.
func LoadConfigFile(path string, getenv func(string) string) (*Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}

	cleanPath := strings.TrimSpace(path)
	if cleanPath == "" {
		return nil, oops.In(errDomain).Errorf("config: path cannot be empty")
	}

	data, err := os.ReadFile(cleanPath)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "config: failed to read %s", cleanPath)
	}

	var ycfg ProsperaYAMLConfig
	if err = yaml.Unmarshal(data, &ycfg); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "config: failed to parse YAML from %s", cleanPath)
	}

	eriURL := strings.TrimSpace(ycfg.EriURL)

	if err = validateProsperaYAML(ycfg, cleanPath, eriURL); err != nil {
		return nil, err
	}

	geminiKey := strings.TrimSpace(getenv("GEMINI_HARNESS_API_KEY"))
	if geminiKey == "" {
		return nil, oops.In(errDomain).Errorf("config: GEMINI_HARNESS_API_KEY is required")
	}

	twilioAuthToken := strings.TrimSpace(getenv("TWILIO_AUTH_TOKEN"))
	if twilioAuthToken == "" {
		return nil, oops.In(errDomain).Errorf("config: TWILIO_AUTH_TOKEN is required")
	}

	publicWebhookBaseURL := strings.TrimRight(strings.TrimSpace(ycfg.PublicWebhookBaseURL), "/")

	dbURL, err := pgutil.BuildPostgresDSN(getenv, "aerial")
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "config")
	}
	if dbURL == "" {
		return nil, oops.In(errDomain).Errorf("config: DATABASE_URL is required")
	}

	fromNum, err := parseFromNumber(ycfg.TwilioFromNumber)
	if err != nil {
		return nil, err
	}

	allowList, err := parseAllowFrom(getenv("ALLOW_FROM"))
	if err != nil {
		return nil, err
	}

	smsReplyAllowlist, err := parseSMSReplyAllowlist(ycfg.SMSReplyAllowlist)
	if err != nil {
		return nil, err
	}

	natsURL := strings.TrimSpace(getenv("NATS_URL"))
	if natsURL == "" {
		natsURL = strings.TrimSpace(ycfg.NATSURL)
	}

	restatePort, restateIngressURL, restateAdminURL, restateAdvertiseURL := resolveRestateConfig(ycfg, getenv)

	numberInstructionsDir := strings.TrimSpace(ycfg.NumberInstructionsDir)
	if numberInstructionsDir != "" {
		numberInstructionsDir = filepath.Clean(numberInstructionsDir)
	} else {
		numberInstructionsDir = filepath.Join(filepath.Dir(cleanPath), "numbers")
	}

	return &Config{
		Port:                  strings.TrimSpace(ycfg.Port),
		NATSURL:               natsURL,
		DatabaseURL:           dbURL,
		TwilioAccountSID:      strings.TrimSpace(ycfg.TwilioAccountSID),
		TwilioAuthToken:       twilioAuthToken,
		TwilioFromNumber:      fromNum,
		PublicWebhookBaseURL:  publicWebhookBaseURL,
		GeminiAPIKey:          geminiKey,
		GeminiLiveModel:       strings.TrimSpace(ycfg.GeminiLiveModel),
		GeminiFallbackModel:   strings.TrimSpace(ycfg.GeminiFallbackModel),
		GeminiVoiceName:       strings.TrimSpace(ycfg.GeminiVoiceName),
		BrainURL:              eriURL,
		GoogleMCPURL:          strings.TrimSpace(ycfg.GoogleMCPURL),
		CovenURL:              strings.TrimSpace(ycfg.CovenURL),
		WhisperURL:            strings.TrimSpace(ycfg.WhisperURL),
		DefaultDiscordChannel: strings.TrimSpace(ycfg.DefaultDiscordChannel),
		SMSReplyAllowlist:     smsReplyAllowlist,
		SMSReplyChannel:       strings.TrimSpace(ycfg.SMSReplyChannel),
		NumberInstructionsDir: numberInstructionsDir,
		CallbackWindowMinutes: ycfg.CallbackWindowMinutes,
		MaxConcurrentCalls:    ycfg.MaxConcurrentCalls,
		AllowFrom:             allowList,
		RestatePort:           restatePort,
		RestateIngressURL:     restateIngressURL,
		RestateAdminURL:       restateAdminURL,
		RestateAdvertiseURL:   restateAdvertiseURL,
	}, nil
}

// RestartRequired reports whether next changes a setting that RunApp
// binds once at startup (listen port, database, Twilio client credentials,
// consult client endpoints) and therefore can only take effect after a restart.
func RestartRequired(old, next *Config) bool {
	return old.Port != next.Port ||
		old.RestatePort != next.RestatePort ||
		old.DatabaseURL != next.DatabaseURL ||
		old.TwilioAccountSID != next.TwilioAccountSID ||
		old.TwilioAuthToken != next.TwilioAuthToken ||
		old.GoogleMCPURL != next.GoogleMCPURL ||
		old.CovenURL != next.CovenURL ||
		old.NATSURL != next.NATSURL
}
