package config

import (
	"bytes"
	"encoding/json"
	"log"
	"math"
	"os"
	stdpath "path"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/samber/oops"
	"gopkg.in/yaml.v3"

	"github.com/azylman/aerial/pkg/pgutil"
	"github.com/azylman/aerial/pkg/sanitizer"
)

// Channel effort tiers returned by ChannelPolicy.GetEffort.
const (
	EffortLow    = "low"
	EffortMedium = "medium"
	EffortHigh   = "high"
)

// Canonical wake modes returned by ChannelPolicy.GetWakeMode.
const (
	WakeModeMention    = "mention"
	WakeModeClassifier = "classifier"
	WakeModeAll        = "all"
)

// Channel interaction modes accepted in ChannelPolicy.Mode.
const (
	channelModeThread     = "thread"
	channelModeThreads    = "threads"
	channelModeIgnore     = "ignore"
	channelModeMention    = "mention"
	channelModeClassifier = "classifier"
	channelModeChannel    = "channel"
	channelModeDisabled   = "disabled"
)

// defaultChannelKey names the fallback policy entry in the channels map.
const defaultChannelKey = "default"

// Execution engines returned by GetEngine and VoiceEngine.
const (
	EngineAgy    = "agy"
	EngineClaude = "claude"
	EngineCodex  = "codex"
	EngineMuse   = "muse"
	EngineDirect = "direct"
)

var ConfigSearchPaths = []string{
	"/local/config.yaml",
	"/share/aerial-config/config.yaml",
	"/share/aerial-config/config.yml",
	"/app/config.yaml",
	"/share/aerial/config.yaml",
}

// SharedSecretsPath defines the filesystem location for shared cluster secrets.
var SharedSecretsPath = "/secrets"

type WebhookEndpoint struct {
	URL             string `yaml:"url"                  json:"url"`
	TimeoutMs       int    `yaml:"timeout_ms,omitempty" json:"timeout_ms,omitempty"`
	OnTimeoutAction string `yaml:"on_timeout,omitempty" json:"on_timeout,omitempty"` // "proceed", "drop", "retry", "classify", "wake"
}

type ChannelHooksConfig struct {
	OnWake   *WebhookEndpoint `yaml:"on_wake,omitempty"   json:"on_wake,omitempty"`
	PreTurn  *WebhookEndpoint `yaml:"pre_turn,omitempty"  json:"pre_turn,omitempty"`
	PostTurn *WebhookEndpoint `yaml:"post_turn,omitempty" json:"post_turn,omitempty"`
}

type AmbientToolConfig struct {
	Name      string         `yaml:"name"                json:"name"`
	Server    string         `yaml:"server,omitempty"    json:"server,omitempty"`
	Tool      string         `yaml:"tool"                json:"tool"`
	Arguments map[string]any `yaml:"arguments,omitempty" json:"arguments,omitempty"`
}

type AmbientContextConfig struct {
	CacheTTL  string              `yaml:"cache_ttl,omitempty"  json:"cache_ttl,omitempty"`
	TimeoutMs int                 `yaml:"timeout_ms,omitempty" json:"timeout_ms,omitempty"`
	Template  string              `yaml:"template,omitempty"   json:"template,omitempty"`
	Tools     []AmbientToolConfig `yaml:"tools,omitempty"      json:"tools,omitempty"`
}

type ChannelPolicy struct {
	Mode                 string                `yaml:"mode"                             json:"mode"`
	Effort               string                `yaml:"effort,omitempty"                 json:"effort,omitempty"`
	WakeMode             string                `yaml:"wake_mode,omitempty"              json:"wake_mode,omitempty"`
	IgnoreBots           *bool                 `yaml:"ignore_bots,omitempty"            json:"ignore_bots,omitempty"`
	AmbientWakeThreshold *float64              `yaml:"ambient_wake_threshold,omitempty" json:"ambient_wake_threshold,omitempty"`
	NoProgressCards      bool                  `yaml:"no_progress_cards,omitempty"      json:"no_progress_cards,omitempty"`
	Hooks                ChannelHooksConfig    `yaml:"hooks,omitempty"                  json:"hooks,omitempty"`
	AmbientContext       *AmbientContextConfig `yaml:"ambient_context,omitempty"        json:"ambient_context,omitempty"`
}

// GetEffort returns the normalized effort tier for this channel policy ("low", "medium", or "high"), defaulting to "high".
func (p ChannelPolicy) GetEffort() string {
	switch strings.ToLower(strings.TrimSpace(p.Effort)) {
	case EffortLow:
		return EffortLow
	case EffortMedium:
		return EffortMedium
	default:
		return EffortHigh
	}
}

// IsThread reports whether the channel policy specifies thread-based interaction.
func (p ChannelPolicy) IsThread() bool {
	m := strings.ToLower(strings.TrimSpace(p.Mode))
	return m == channelModeThread || m == channelModeThreads
}

// IsIgnored reports whether the channel policy specifies an ignored/disabled channel.
func (p ChannelPolicy) IsIgnored() bool {
	m := strings.ToLower(strings.TrimSpace(p.Mode))
	return m == channelModeIgnore || m == channelModeDisabled
}

// GetWakeMode returns the effective wake mode for this channel policy.
// Supported canonical values: "mention", "classifier", "all".
func (p ChannelPolicy) GetWakeMode() string {
	if p.WakeMode != "" {
		wm := strings.ToLower(strings.TrimSpace(p.WakeMode))
		switch wm {
		case WakeModeMention, "mentions", "direct":
			return WakeModeMention
		case WakeModeClassifier, "ambient":
			return WakeModeClassifier
		case WakeModeAll, "always":
			return WakeModeAll
		}
	}
	m := strings.ToLower(strings.TrimSpace(p.Mode))
	switch m {
	case channelModeMention:
		return WakeModeMention
	case channelModeClassifier, channelModeChannel:
		return WakeModeClassifier
	case channelModeThread, channelModeThreads:
		return WakeModeAll
	case channelModeIgnore, channelModeDisabled:
		return channelModeIgnore
	}
	return WakeModeAll
}

// GetAmbientWakeThreshold returns the ambient wake threshold, defaulting to 0.50 for classifier mode and 0.0 otherwise.
func (p ChannelPolicy) GetAmbientWakeThreshold() float64 {
	if p.AmbientWakeThreshold != nil {
		return *p.AmbientWakeThreshold
	}
	m := strings.ToLower(strings.TrimSpace(p.Mode))
	if m == channelModeClassifier || m == channelModeChannel {
		return 0.50
	}
	return 0.0
}

// IsBotIgnored reports whether bot messages should be ignored for this channel policy.
func (p ChannelPolicy) IsBotIgnored() bool {
	if p.IgnoreBots != nil {
		return *p.IgnoreBots
	}
	return false
}

// GetTimeout returns the configured timeout duration, defaulting to 3000ms if unspecified or non-positive.
func (e *WebhookEndpoint) GetTimeout() time.Duration {
	if e == nil || e.TimeoutMs <= 0 {
		return 3000 * time.Millisecond
	}
	return time.Duration(e.TimeoutMs) * time.Millisecond
}

// GetOnTimeout returns the normalized lowercase on_timeout action, or defaultAction if unspecified.
func (e *WebhookEndpoint) GetOnTimeout(defaultAction string) string {
	if e == nil || strings.TrimSpace(e.OnTimeoutAction) == "" {
		return defaultAction
	}
	return strings.ToLower(strings.TrimSpace(e.OnTimeoutAction))
}

type TargetMcpConfig struct {
	Common    map[string]json.RawMessage `yaml:"common,omitempty"    json:"common,omitempty"`
	Discord   map[string]json.RawMessage `yaml:"discord,omitempty"   json:"discord,omitempty"`
	Voice     map[string]json.RawMessage `yaml:"voice,omitempty"     json:"voice,omitempty"`
	Ephemeral map[string]json.RawMessage `yaml:"ephemeral,omitempty" json:"ephemeral,omitempty"`
}

// MCPServerConfig defines an MCP server configuration.
type MCPServerConfig struct {
	Command   string            `json:"command,omitempty"   yaml:"command,omitempty"`
	Args      []string          `json:"args,omitempty"      yaml:"args,omitempty"`
	Env       map[string]string `json:"env,omitempty"       yaml:"env,omitempty"`
	ServerURL string            `json:"serverUrl,omitempty" yaml:"server_url,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"   yaml:"headers,omitempty"`
}

// ToolProfileConfig defines the MCP and native tool allowlist for an isolated execution profile.
type ToolProfileConfig struct {
	AllowedTools       []string `yaml:"allowed_tools,omitempty"        json:"allowed_tools,omitempty"`
	AllowedNativeTools []string `yaml:"allowed_native_tools,omitempty" json:"allowed_native_tools,omitempty"`
}

var toolProfileNameRegexp = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

func validateToolProfiles(profiles map[string]ToolProfileConfig) error {
	for name := range profiles {
		if !toolProfileNameRegexp.MatchString(name) {
			return oops.In(errDomain).Errorf("invalid tool_profiles name %q: must match %s", name, toolProfileNameRegexp.String())
		}
	}
	return nil
}

func cloneToolProfileConfig(src ToolProfileConfig) ToolProfileConfig {
	return ToolProfileConfig{
		AllowedTools:       cloneStringSlice(src.AllowedTools),
		AllowedNativeTools: cloneStringSlice(src.AllowedNativeTools),
	}
}

func cloneToolProfilesMap(src map[string]ToolProfileConfig) map[string]ToolProfileConfig {
	if src == nil {
		return nil
	}
	dst := make(map[string]ToolProfileConfig, len(src))
	for k, v := range src {
		dst[k] = cloneToolProfileConfig(v)
	}
	return dst
}

type VoiceConfig struct {
	Engine           string                `yaml:"engine,omitempty"            json:"engine,omitempty"`
	Model            string                `yaml:"model,omitempty"             json:"model,omitempty"`
	ThinkingLevel    string                `yaml:"thinking_level,omitempty"    json:"thinking_level,omitempty"`
	PrewarmedTargets []string              `yaml:"prewarmed_targets,omitempty" json:"prewarmed_targets,omitempty"`
	AllowedTools     []string              `yaml:"allowed_tools,omitempty"     json:"allowed_tools,omitempty"`
	AmbientContext   *AmbientContextConfig `yaml:"ambient_context,omitempty"   json:"ambient_context,omitempty"`
}

// Default Hindsight recall limits and memory type.
const (
	DefaultHindsightTimeoutSeconds = 5
	DefaultHindsightMaxTokens      = 512
	defaultHindsightRecallType     = "observation"
)

// HindsightConfig configures shadow and live recall against a Hindsight memory server.
type HindsightConfig struct {
	URL                   string   `yaml:"url,omitempty"                     json:"url,omitempty"`
	ShadowRecall          bool     `yaml:"shadow_recall,omitempty"           json:"shadow_recall,omitempty"`
	LiveRecall            bool     `yaml:"live_recall,omitempty"             json:"live_recall,omitempty"`
	BankID                string   `yaml:"bank_id,omitempty"                 json:"bank_id,omitempty"`
	EngineeringBankID     string   `yaml:"engineering_bank_id,omitempty"     json:"engineering_bank_id,omitempty"`
	EngineeringChannelIDs []string `yaml:"engineering_channel_ids,omitempty" json:"engineering_channel_ids,omitempty"`
	RecallTypes           []string `yaml:"recall_types,omitempty"            json:"recall_types,omitempty"`
	MaxTokens             int      `yaml:"max_tokens,omitempty"              json:"max_tokens,omitempty"`
	MinScore              float64  `yaml:"min_score,omitempty"               json:"min_score,omitempty"`
	TimeoutSeconds        int      `yaml:"timeout_seconds,omitempty"         json:"timeout_seconds,omitempty"`
}

// GetTimeout returns the configured Hindsight recall timeout, defaulting to DefaultHindsightTimeoutSeconds.
func (h HindsightConfig) GetTimeout() time.Duration {
	if h.TimeoutSeconds <= 0 {
		return DefaultHindsightTimeoutSeconds * time.Second
	}
	return time.Duration(h.TimeoutSeconds) * time.Second
}

// GetRecallTypes returns the normalized Hindsight recall memory types, defaulting to ["observation"].
func (h HindsightConfig) GetRecallTypes() []string {
	out := normalizeRelationshipExcludeEntities(h.RecallTypes)
	if len(out) == 0 {
		return []string{defaultHindsightRecallType}
	}
	for i, v := range out {
		out[i] = strings.ToLower(v)
	}
	return out
}

// GetMaxTokens returns the configured Hindsight recall token budget, defaulting to DefaultHindsightMaxTokens.
func (h HindsightConfig) GetMaxTokens() int {
	if h.MaxTokens <= 0 {
		return DefaultHindsightMaxTokens
	}
	return h.MaxTokens
}

// ResolveBankID returns EngineeringBankID when either parentChannelID or threadID matches
// EngineeringChannelIDs (and EngineeringBankID is non-empty); otherwise BankID.
func (h HindsightConfig) ResolveBankID(parentChannelID, threadID string) string {
	if engBank := strings.TrimSpace(h.EngineeringBankID); engBank != "" {
		parent, thread := strings.TrimSpace(parentChannelID), strings.TrimSpace(threadID)
		for _, id := range h.EngineeringChannelIDs {
			trimmed := strings.TrimSpace(id)
			if trimmed != "" && ((parent != "" && trimmed == parent) || (thread != "" && trimmed == thread)) {
				return engBank
			}
		}
	}
	return strings.TrimSpace(h.BankID)
}

func normalizeHindsightConfig(raw HindsightConfig) HindsightConfig {
	timeout, minScore := raw.TimeoutSeconds, raw.MinScore
	if timeout <= 0 {
		timeout = DefaultHindsightTimeoutSeconds
	}
	if minScore < 0 || math.IsNaN(minScore) {
		minScore = 0
	}
	return HindsightConfig{
		URL:                   strings.TrimRight(strings.TrimSpace(raw.URL), "/"),
		ShadowRecall:          raw.ShadowRecall,
		LiveRecall:            raw.LiveRecall,
		BankID:                strings.TrimSpace(raw.BankID),
		EngineeringBankID:     strings.TrimSpace(raw.EngineeringBankID),
		EngineeringChannelIDs: normalizeRelationshipExcludeEntities(raw.EngineeringChannelIDs),
		RecallTypes:           raw.GetRecallTypes(),
		MaxTokens:             raw.GetMaxTokens(),
		MinScore:              minScore,
		TimeoutSeconds:        timeout,
	}
}

// TranscriptsConfig points the transcript index at the transcripts service or stack label.
// Stack labels the rows this instance writes (empty defaults to its own DatabaseURL DB name).
type TranscriptsConfig struct {
	Stack      string `yaml:"stack,omitempty"       json:"stack,omitempty"`
	IndexerURL string `yaml:"indexer_url,omitempty" json:"indexer_url,omitempty"`
}

// CredentialSource selects an explicit credential file or disables provisioning.
type CredentialSource struct {
	Path     string `yaml:"path"     json:"path"`
	Disabled bool   `yaml:"disabled" json:"disabled"`
}

// CredentialSources declares runtime credential inputs without implicit defaults.
type CredentialSources struct {
	OAuth CredentialSource `yaml:"oauth"          json:"oauth"`
	Codex CredentialSource `yaml:"codex"          json:"codex"`
	Muse  CredentialSource `yaml:"muse,omitempty" json:"muse,omitempty"`
}

// Validate requires each source to select exactly one path or disabled state.
// Loading does not enforce this contract until the runtime migration is ready.
func (c CredentialSources) Validate() error {
	for _, entry := range []struct {
		name   string
		source CredentialSource
	}{{"oauth", c.OAuth}, {"codex", c.Codex}} {
		if (strings.TrimSpace(entry.source.Path) != "") == entry.source.Disabled {
			return oops.In(errDomain).Errorf("credential_sources.%s must specify exactly one nonblank path or disabled: true", entry.name)
		}
	}
	if strings.TrimSpace(c.Muse.Path) != "" && c.Muse.Disabled {
		return oops.In(errDomain).Errorf("credential_sources.muse must specify exactly one nonblank path or disabled: true")
	}
	return nil
}

type ConfigData struct {
	CredentialSources           CredentialSources            `yaml:"credential_sources"            json:"credential_sources"`
	Model                       string                       `yaml:"model"                         json:"model"`
	Timezone                    string                       `yaml:"timezone"                      json:"timezone"`
	SystemChannel               string                       `yaml:"system_channel"                json:"system_channel"`
	AdminUsers                  []string                     `yaml:"admin_users"                   json:"admin_users"`
	Channels                    map[string]ChannelPolicy     `yaml:"channels"                      json:"channels"`
	McpServers                  TargetMcpConfig              `yaml:"mcp_servers,omitempty"         json:"mcp_servers,omitempty"`
	ToolProfiles                map[string]ToolProfileConfig `yaml:"tool_profiles,omitempty"       json:"tool_profiles,omitempty"`
	Voice                       VoiceConfig                  `yaml:"voice,omitempty"               json:"voice,omitempty"`
	DatabaseURL                 string                       `yaml:"database_url"                  json:"database_url"`
	Port                        string                       `yaml:"port"                          json:"port"`
	AgyBin                      string                       `yaml:"agy_bin"                       json:"agy_bin"`
	APIKey                      string                       `yaml:"api_key"                       json:"api_key"`
	HarnessAPIKey               string                       `yaml:"harness_api_key,omitempty"     json:"harness_api_key,omitempty"`
	DiscordToken                string                       `yaml:"discord_token"                 json:"discord_token"`
	GitHubPAT                   string                       `yaml:"github_pat"                    json:"github_pat"`
	LowEffortModel              string                       `yaml:"low_effort_model"              json:"low_effort_model"`
	MediumEffortModel           string                       `yaml:"medium_effort_model"           json:"medium_effort_model"`
	ClassifierURL               string                       `yaml:"classifier_url,omitempty"      json:"classifier_url,omitempty"`
	ClassifierModel             string                       `yaml:"classifier_model,omitempty"    json:"classifier_model,omitempty"`
	ClassifierProtocol          string                       `yaml:"classifier_protocol,omitempty" json:"classifier_protocol,omitempty"`
	GeminiHomeDir               string                       `yaml:"gemini_home_dir,omitempty"     json:"gemini_home_dir,omitempty"`
	DataDir                     string                       `yaml:"data_dir,omitempty"            json:"data_dir,omitempty"`
	Engine                      string                       `yaml:"engine,omitempty"              json:"engine,omitempty"`
	ClaudeBin                   string                       `yaml:"claude_bin,omitempty"          json:"claude_bin,omitempty"`
	CodexBin                    string                       `yaml:"codex_bin,omitempty"           json:"codex_bin,omitempty"`
	MuseBin                     string                       `yaml:"muse_bin,omitempty"            json:"muse_bin,omitempty"`
	BotID                       string                       `yaml:"bot_id"                        json:"bot_id"`
	SynapseURL                  string                       `yaml:"synapse_url"                   json:"synapse_url"`
	VanadisURL                  string                       `yaml:"vanadis_url"                   json:"vanadis_url"`
	HaroURL                     string                       `yaml:"haro_url"                      json:"haro_url"`
	CovenURL                    string                       `yaml:"coven_url"                     json:"coven_url"`
	Hindsight                   HindsightConfig              `yaml:"hindsight,omitempty"           json:"hindsight,omitempty"`
	RelationshipExcludeEntities []string                     `yaml:"relationship_exclude_entities" json:"relationship_exclude_entities"`
	NATSURL                     string                       `yaml:"nats_url"                      json:"nats_url"`
	RestateAdminURL             string                       `yaml:"restate_admin_url"             json:"restate_admin_url"`
	Transcripts                 TranscriptsConfig            `yaml:"transcripts,omitempty"         json:"transcripts,omitempty"`
	PushScan                    PushScanConfig               `yaml:"push_scan,omitempty"           json:"push_scan,omitempty"`
	EgressScan                  EgressScanConfig             `yaml:"egress_scan,omitempty"         json:"egress_scan,omitempty"`
	// TurnTimeoutMinutes caps one turn attempt; 0 (unset) resolves to DefaultTurnTimeoutMinutes.
	// Read it through TurnTimeout, never directly.
	TurnTimeoutMinutes int `yaml:"turn_timeout_minutes,omitempty" json:"turn_timeout_minutes,omitempty"`
	// EphemeralWorkers sets the number of prewarmed ephemeral worker daemons; 0 (default)
	// prewarms none and serves ephemeral requests via on-demand overflow workers.
	// Read it through EphemeralWorkerCount, never directly.
	EphemeralWorkers int `yaml:"ephemeral_workers,omitempty" json:"ephemeral_workers,omitempty"`

	// GitHub App authentication and commit author settings.
	GitHubAppID             string `yaml:"github_app_id,omitempty"              json:"github_app_id,omitempty"`
	GitHubAppInstallationID string `yaml:"github_app_installation_id,omitempty" json:"github_app_installation_id,omitempty"`
	GitHubCredential        string `yaml:"github_credential,omitempty"          json:"github_credential,omitempty"`
	GitAuthorEmail          string `yaml:"git_author_email,omitempty"           json:"git_author_email,omitempty"`
	GitHubAppPrivateKey     string `yaml:"-"                                    json:"-"`
}

// Turn attempt cap bounds for ConfigData.TurnTimeoutMinutes. Restate service timeouts that can
// bound a running turn derive from MaxTurnTimeoutMinutes, because service options are fixed at
// registration and cannot follow the live value.
const (
	DefaultTurnTimeoutMinutes = 120
	MaxTurnTimeoutMinutes     = 240
)

// ParseTurnTimeoutMinutes validates a turn_timeout_minutes value: 0 means unset, negative or
// above MaxTurnTimeoutMinutes is rejected.
func ParseTurnTimeoutMinutes(v int) error {
	if v < 0 || v > MaxTurnTimeoutMinutes {
		return oops.In(errDomain).Errorf("invalid turn_timeout_minutes %d: want 0 (default %d) to %d", v, DefaultTurnTimeoutMinutes, MaxTurnTimeoutMinutes)
	}
	return nil
}

// TurnTimeout returns the per-attempt turn cap in minutes, resolving unset to
// DefaultTurnTimeoutMinutes. A nil receiver also resolves to the default.
func (c *ConfigData) TurnTimeout() int {
	if c == nil || c.TurnTimeoutMinutes <= 0 {
		return DefaultTurnTimeoutMinutes
	}
	return min(c.TurnTimeoutMinutes, MaxTurnTimeoutMinutes)
}

// MaxEphemeralWorkers bounds ConfigData.EphemeralWorkers.
const MaxEphemeralWorkers = 16

// ParseEphemeralWorkers validates an ephemeral_workers value: 0 means no prewarmed workers,
// negative or above MaxEphemeralWorkers is rejected.
func ParseEphemeralWorkers(v int) error {
	if v < 0 || v > MaxEphemeralWorkers {
		return oops.In(errDomain).Errorf("invalid ephemeral_workers %d: want 0 to %d", v, MaxEphemeralWorkers)
	}
	return nil
}

// EphemeralWorkerCount returns the number of prewarmed ephemeral worker daemons,
// returning 0 when nil or <= 0 and clamping above MaxEphemeralWorkers.
func (c *ConfigData) EphemeralWorkerCount() int {
	if c == nil || c.EphemeralWorkers <= 0 {
		return 0
	}
	return min(c.EphemeralWorkers, MaxEphemeralWorkers)
}

// PushScanConfig tunes the GitHub egress proxy secret scan.
type PushScanConfig struct {
	// RegexAllowlist entries are "owner/repo:path/prefix/"; token and private-IP
	// regex hits under a listed prefix are dropped. Registered secret values are
	// never allowlisted.
	RegexAllowlist []string `yaml:"regex_allowlist,omitempty" json:"regex_allowlist,omitempty"`
	// SecretAllowlist entries are "<repo-pattern>:<subpath-prefix>:<SECRET_KEY>";
	// registered secret values matching the key are allowed on matching GitHub API subpaths.
	SecretAllowlist []string `yaml:"secret_allowlist,omitempty" json:"secret_allowlist,omitempty"`
}

// PrefixesFor returns the allowlisted path prefixes for owner/repo, matching
// owner and repo case-insensitively.
func (p PushScanConfig) PrefixesFor(owner, repo string) []string {
	want := strings.ToLower(owner + "/" + repo)
	var out []string
	for _, entry := range p.RegexAllowlist {
		target, prefix, ok := strings.Cut(strings.TrimSpace(entry), ":")
		prefix = strings.TrimPrefix(strings.TrimSpace(prefix), "/")
		if ok && prefix != "" && strings.ToLower(strings.TrimSpace(target)) == want {
			out = append(out, prefix)
		}
	}
	return out
}

// SecretNamesFor returns the allowlisted secret keys for owner, repo, and apiSubpath.
// Each entry in p.SecretAllowlist has the form "<repo-pattern>:<subpath-prefix>:<SECRET_KEY>".
func (p PushScanConfig) SecretNamesFor(owner, repo, apiSubpath string) []string {
	owner = strings.TrimSpace(owner)
	repo = strings.TrimSpace(repo)
	if !isValidGitHubName(owner) || !isValidGitHubName(repo) {
		return nil
	}
	cleanSubpath := strings.Trim(strings.TrimSpace(apiSubpath), "/")
	if cleanSubpath == "" || cleanSubpath == "." || strings.HasPrefix(cleanSubpath, "..") || stdpath.Clean(cleanSubpath) != cleanSubpath || strings.ContainsAny(cleanSubpath, "?#%") {
		return nil
	}

	ownerLower := strings.ToLower(owner)
	repoLower := strings.ToLower(repo)
	cleanSubpathLower := strings.ToLower(cleanSubpath)

	var out []string
	for _, entry := range p.SecretAllowlist {
		parts := strings.SplitN(strings.TrimSpace(entry), ":", 3)
		if len(parts) < 3 {
			continue
		}
		repoPattern := strings.TrimSpace(parts[0])
		rawPrefix := strings.Trim(strings.TrimSpace(parts[1]), "/")
		secretKey := strings.TrimSpace(parts[2])
		if repoPattern == "" || rawPrefix == "" || secretKey == "" {
			continue
		}
		if !matchRepoPattern(repoPattern, ownerLower, repoLower) {
			continue
		}
		if !matchSubpathPrefix(cleanSubpath, cleanSubpathLower, rawPrefix) {
			continue
		}
		if !slices.Contains(out, secretKey) {
			out = append(out, secretKey)
		}
	}
	return out
}

func isValidGitHubName(s string) bool {
	if s == "" || s == "." || s == ".." || len(s) > 100 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-' || c == '_' || c == '.' {
			continue
		}
		return false
	}
	return true
}

func matchRepoPattern(pattern, ownerLower, repoLower string) bool {
	p := strings.ToLower(pattern)
	if p == "*" || p == "*/*" {
		return true
	}
	if patOwner, ok := strings.CutSuffix(p, "/*"); ok {
		return patOwner == ownerLower
	}
	return p == ownerLower+"/"+repoLower
}

func matchSubpathPrefix(cleanSubpath, cleanSubpathLower, rawPrefix string) bool {
	if strings.ContainsAny(rawPrefix, "?#%") {
		return false
	}
	cleanPrefix := stdpath.Clean(rawPrefix)
	if cleanPrefix == "." || strings.HasPrefix(cleanPrefix, "..") || stdpath.Clean(rawPrefix) != rawPrefix {
		return false
	}
	cleanPrefixLower := strings.ToLower(cleanPrefix)
	return cleanSubpath == cleanPrefix || strings.HasPrefix(cleanSubpath, cleanPrefix+"/") ||
		cleanSubpathLower == cleanPrefixLower || strings.HasPrefix(cleanSubpathLower, cleanPrefixLower+"/")
}

// EgressScanConfig lists MCP destinations that are never a legitimate place
// for a secret. Tool arguments bound for a listed destination are scanned for
// registered secret values and token patterns; every other MCP call is not.
type EgressScanConfig struct {
	// BlockedMCP entries are either "server" (every tool on that server) or
	// "server/tool" (one tool), matched case-insensitively.
	BlockedMCP []string `yaml:"blocked_mcp,omitempty" json:"blocked_mcp,omitempty"`
}

// Blocks reports whether the MCP call server/tool is on the blocklist.
func (e EgressScanConfig) Blocks(server, tool string) bool {
	server = strings.TrimSpace(server)
	tool = strings.TrimSpace(tool)
	if server == "" {
		return false
	}
	for _, entry := range e.BlockedMCP {
		entryServer, entryTool, hasTool := strings.Cut(strings.TrimSpace(entry), "/")
		entryServer = strings.TrimSpace(entryServer)
		entryTool = strings.TrimSpace(entryTool)
		if entryServer == "" || !strings.EqualFold(entryServer, server) {
			continue
		}
		if !hasTool || entryTool == "" || strings.EqualFold(entryTool, tool) {
			return true
		}
	}
	return false
}

// normalizeBlockedMCP trims entries and drops empty ones.
func normalizeBlockedMCP(entries []string) []string {
	var out []string
	for _, entry := range entries {
		if trimmed := strings.TrimSpace(entry); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// normalizeRelationshipExcludeEntities trims entries, drops empty ones, and deduplicates
// case-insensitively while preserving order.
func normalizeRelationshipExcludeEntities(entries []string) []string {
	if len(entries) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(entries))
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		key := strings.ToLower(trimmed)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, trimmed)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizePrewarmedTargets(targets []string) []string {
	if targets == nil {
		return []string{}
	}
	cleanTargets := make([]string, 0, len(targets))
	for _, t := range targets {
		trimmed := strings.TrimSpace(t)
		if trimmed != "" {
			cleanTargets = append(cleanTargets, trimmed)
		}
	}
	return cleanTargets
}

func populateTargetMcpServers(rawServers map[string]any) (TargetMcpConfig, error) {
	cfg := TargetMcpConfig{
		Common:    make(map[string]json.RawMessage),
		Discord:   make(map[string]json.RawMessage),
		Voice:     make(map[string]json.RawMessage),
		Ephemeral: make(map[string]json.RawMessage),
	}
	if rawServers == nil {
		return cfg, nil
	}
	for targetKey, targetVal := range rawServers {
		normalizedKey := strings.ToLower(strings.TrimSpace(targetKey))
		var targetMap map[string]json.RawMessage
		switch normalizedKey {
		case "common":
			targetMap = cfg.Common
		case "discord":
			targetMap = cfg.Discord
		case "voice":
			targetMap = cfg.Voice
		case "ephemeral":
			targetMap = cfg.Ephemeral
		default:
			return cfg, oops.In(errDomain).Errorf("mcp_servers contains unrecognized target category %q: only 'common', 'discord', 'voice', and 'ephemeral' are allowed", targetKey)
		}

		if targetVal == nil {
			continue
		}
		subMap, ok := targetVal.(map[string]any)
		if !ok {
			return cfg, oops.In(errDomain).Errorf("mcp_servers category %q must be a mapping of server names to configurations", targetKey)
		}
		for srvName, srvConf := range subMap {
			b, err := json.Marshal(srvConf)
			if err != nil {
				return cfg, oops.In(errDomain).Wrapf(err, "failed to marshal mcp_server %s/%s to JSON", targetKey, srvName)
			}
			targetMap[srvName] = json.RawMessage(b)
		}
	}
	return cfg, nil
}

func (c *ConfigData) UnmarshalYAML(value *yaml.Node) error {
	type rawConfigHelper struct {
		CredentialSources           CredentialSources            `yaml:"credential_sources"`
		GeminiHomeDir               string                       `yaml:"gemini_home_dir"`
		DataDir                     string                       `yaml:"data_dir"`
		Model                       string                       `yaml:"model"`
		Timezone                    string                       `yaml:"timezone"`
		SystemChannel               string                       `yaml:"system_channel"`
		AdminUsers                  []string                     `yaml:"admin_users"`
		Channels                    map[string]ChannelPolicy     `yaml:"channels"`
		McpServers                  map[string]any               `yaml:"mcp_servers"`
		ToolProfiles                map[string]ToolProfileConfig `yaml:"tool_profiles"`
		Voice                       VoiceConfig                  `yaml:"voice"`
		DatabaseURL                 string                       `yaml:"database_url"`
		Port                        string                       `yaml:"port"`
		AgyBin                      string                       `yaml:"agy_bin"`
		APIKey                      string                       `yaml:"api_key"`
		HarnessAPIKey               string                       `yaml:"harness_api_key"`
		DiscordToken                string                       `yaml:"discord_token"`
		GitHubPAT                   string                       `yaml:"github_pat"`
		GitHubAppID                 string                       `yaml:"github_app_id"`
		GitHubAppInstallationID     string                       `yaml:"github_app_installation_id"`
		GitHubCredential            string                       `yaml:"github_credential"`
		GitAuthorEmail              string                       `yaml:"git_author_email"`
		LowEffortModel              string                       `yaml:"low_effort_model"`
		MediumEffortModel           string                       `yaml:"medium_effort_model"`
		ClassifierURL               string                       `yaml:"classifier_url"`
		ClassifierModel             string                       `yaml:"classifier_model"`
		ClassifierProtocol          string                       `yaml:"classifier_protocol"`
		Engine                      string                       `yaml:"engine"`
		ClaudeBin                   string                       `yaml:"claude_bin"`
		CodexBin                    string                       `yaml:"codex_bin"`
		MuseBin                     string                       `yaml:"muse_bin"`
		BotID                       string                       `yaml:"bot_id"`
		SynapseURL                  string                       `yaml:"synapse_url"`
		VanadisURL                  string                       `yaml:"vanadis_url"`
		HaroURL                     string                       `yaml:"haro_url"`
		CovenURL                    string                       `yaml:"coven_url"`
		Hindsight                   HindsightConfig              `yaml:"hindsight"`
		RelationshipExcludeEntities []string                     `yaml:"relationship_exclude_entities"`
		NATSURL                     string                       `yaml:"nats_url"`
		RestateAdminURL             string                       `yaml:"restate_admin_url"`
		Transcripts                 TranscriptsConfig            `yaml:"transcripts"`
		PushScan                    PushScanConfig               `yaml:"push_scan"`
		EgressScan                  EgressScanConfig             `yaml:"egress_scan"`
		TurnTimeoutMinutes          int                          `yaml:"turn_timeout_minutes"`
		EphemeralWorkers            int                          `yaml:"ephemeral_workers"`
	}

	var raw rawConfigHelper
	if err := value.Decode(&raw); err != nil {
		return err
	}

	c.CredentialSources = raw.CredentialSources
	c.Model = raw.Model
	c.Timezone = raw.Timezone
	c.SystemChannel = raw.SystemChannel
	c.AdminUsers = raw.AdminUsers
	c.Channels = raw.Channels
	c.Voice = raw.Voice
	c.Voice.Engine = strings.TrimSpace(raw.Voice.Engine)
	c.Voice.ThinkingLevel = strings.ToLower(strings.TrimSpace(raw.Voice.ThinkingLevel))
	c.Voice.PrewarmedTargets = normalizePrewarmedTargets(raw.Voice.PrewarmedTargets)
	c.DatabaseURL = raw.DatabaseURL
	c.Port = raw.Port
	c.AgyBin = raw.AgyBin
	c.Engine = raw.Engine
	c.ClaudeBin = raw.ClaudeBin
	c.CodexBin = raw.CodexBin
	c.MuseBin = raw.MuseBin
	c.BotID = strings.TrimSpace(raw.BotID)
	c.SynapseURL = strings.TrimRight(strings.TrimSpace(raw.SynapseURL), "/")
	c.VanadisURL = strings.TrimRight(strings.TrimSpace(raw.VanadisURL), "/")
	c.HaroURL = strings.TrimRight(strings.TrimSpace(raw.HaroURL), "/")
	c.CovenURL = strings.TrimRight(strings.TrimSpace(raw.CovenURL), "/")
	c.Hindsight = normalizeHindsightConfig(raw.Hindsight)
	c.RelationshipExcludeEntities = normalizeRelationshipExcludeEntities(raw.RelationshipExcludeEntities)
	c.NATSURL = strings.TrimRight(strings.TrimSpace(raw.NATSURL), "/")
	c.RestateAdminURL = strings.TrimRight(strings.TrimSpace(raw.RestateAdminURL), "/")
	c.Transcripts = TranscriptsConfig{
		Stack:      strings.TrimSpace(raw.Transcripts.Stack),
		IndexerURL: strings.TrimRight(strings.TrimSpace(raw.Transcripts.IndexerURL), "/"),
	}
	c.PushScan = PushScanConfig{
		RegexAllowlist:  cloneStringSlice(raw.PushScan.RegexAllowlist),
		SecretAllowlist: cloneStringSlice(raw.PushScan.SecretAllowlist),
	}
	c.EgressScan = EgressScanConfig{BlockedMCP: normalizeBlockedMCP(raw.EgressScan.BlockedMCP)}
	if err := ParseTurnTimeoutMinutes(raw.TurnTimeoutMinutes); err != nil {
		return err
	}
	c.TurnTimeoutMinutes = raw.TurnTimeoutMinutes
	if err := ParseEphemeralWorkers(raw.EphemeralWorkers); err != nil {
		return err
	}
	c.EphemeralWorkers = raw.EphemeralWorkers
	c.APIKey = raw.APIKey
	c.HarnessAPIKey = raw.HarnessAPIKey
	c.DiscordToken = raw.DiscordToken
	c.GitHubPAT = raw.GitHubPAT
	c.GitHubAppID = strings.TrimSpace(raw.GitHubAppID)
	c.GitHubAppInstallationID = strings.TrimSpace(raw.GitHubAppInstallationID)
	c.GitHubCredential = strings.ToLower(strings.TrimSpace(raw.GitHubCredential))
	c.GitAuthorEmail = strings.TrimSpace(raw.GitAuthorEmail)
	c.LowEffortModel = strings.TrimSpace(raw.LowEffortModel)
	c.MediumEffortModel = strings.TrimSpace(raw.MediumEffortModel)
	c.ClassifierURL = strings.TrimSpace(raw.ClassifierURL)
	c.ClassifierModel = strings.TrimSpace(raw.ClassifierModel)
	c.ClassifierProtocol = strings.ToLower(strings.TrimSpace(raw.ClassifierProtocol))
	c.GeminiHomeDir = raw.GeminiHomeDir
	c.DataDir = raw.DataDir

	mcpServers, err := populateTargetMcpServers(raw.McpServers)
	if err != nil {
		return err
	}
	c.McpServers = mcpServers

	if err := validateToolProfiles(raw.ToolProfiles); err != nil {
		return err
	}
	c.ToolProfiles = cloneToolProfilesMap(raw.ToolProfiles)

	return nil
}

type Config struct {
	current atomic.Pointer[ConfigData]
}

func cloneAmbientContextConfig(src *AmbientContextConfig) *AmbientContextConfig {
	if src == nil {
		return nil
	}
	dst := *src
	if src.Tools != nil {
		dst.Tools = make([]AmbientToolConfig, len(src.Tools))
		for i, t := range src.Tools {
			tool := t
			if t.Arguments != nil {
				tool.Arguments = cloneInterfaceMap(t.Arguments)
			}
			dst.Tools[i] = tool
		}
	}
	return &dst
}

func cloneValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		return cloneInterfaceMap(val)
	case []any:
		res := make([]any, len(val))
		for i, item := range val {
			res[i] = cloneValue(item)
		}
		return res
	default:
		return val
	}
}

func cloneInterfaceMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	res := make(map[string]any, len(m))
	for k, v := range m {
		res[k] = cloneValue(v)
	}
	return res
}

func clonePtr[T any](src *T) *T {
	if src == nil {
		return nil
	}
	v := *src
	return &v
}

func cloneStringSlice(src []string) []string {
	if src == nil {
		return nil
	}
	dst := make([]string, len(src))
	copy(dst, src)
	return dst
}

func cloneRawMessageMap(src map[string]json.RawMessage) map[string]json.RawMessage {
	if src == nil {
		return nil
	}
	dst := make(map[string]json.RawMessage, len(src))
	for k, v := range src {
		dst[k] = append(json.RawMessage(nil), v...)
	}
	return dst
}

func cloneChannelPolicy(p ChannelPolicy) ChannelPolicy {
	cp := p
	cp.IgnoreBots = clonePtr(p.IgnoreBots)
	cp.AmbientWakeThreshold = clonePtr(p.AmbientWakeThreshold)
	cp.Hooks.OnWake = clonePtr(p.Hooks.OnWake)
	cp.Hooks.PreTurn = clonePtr(p.Hooks.PreTurn)
	cp.Hooks.PostTurn = clonePtr(p.Hooks.PostTurn)
	if p.AmbientContext != nil {
		cp.AmbientContext = cloneAmbientContextConfig(p.AmbientContext)
	}
	return cp
}

func cloneConfigData(src *ConfigData) *ConfigData {
	if src == nil {
		return nil
	}
	dst := *src
	dst.AdminUsers = cloneStringSlice(src.AdminUsers)
	dst.Hindsight = HindsightConfig{
		URL:                   src.Hindsight.URL,
		ShadowRecall:          src.Hindsight.ShadowRecall,
		LiveRecall:            src.Hindsight.LiveRecall,
		BankID:                src.Hindsight.BankID,
		EngineeringBankID:     src.Hindsight.EngineeringBankID,
		EngineeringChannelIDs: cloneStringSlice(src.Hindsight.EngineeringChannelIDs),
		RecallTypes:           cloneStringSlice(src.Hindsight.RecallTypes),
		MaxTokens:             src.Hindsight.MaxTokens,
		MinScore:              src.Hindsight.MinScore,
		TimeoutSeconds:        src.Hindsight.TimeoutSeconds,
	}
	dst.RelationshipExcludeEntities = cloneStringSlice(src.RelationshipExcludeEntities)
	dst.PushScan.RegexAllowlist = cloneStringSlice(src.PushScan.RegexAllowlist)
	dst.PushScan.SecretAllowlist = cloneStringSlice(src.PushScan.SecretAllowlist)
	dst.EgressScan.BlockedMCP = cloneStringSlice(src.EgressScan.BlockedMCP)
	if src.Channels != nil {
		dst.Channels = make(map[string]ChannelPolicy, len(src.Channels))
		for k, v := range src.Channels {
			dst.Channels[k] = cloneChannelPolicy(v)
		}
	}
	dst.McpServers = TargetMcpConfig{
		Common:    cloneRawMessageMap(src.McpServers.Common),
		Discord:   cloneRawMessageMap(src.McpServers.Discord),
		Voice:     cloneRawMessageMap(src.McpServers.Voice),
		Ephemeral: cloneRawMessageMap(src.McpServers.Ephemeral),
	}
	dst.ToolProfiles = cloneToolProfilesMap(src.ToolProfiles)
	dst.Voice = VoiceConfig{
		Engine:           src.Voice.Engine,
		Model:            src.Voice.Model,
		ThinkingLevel:    src.Voice.ThinkingLevel,
		PrewarmedTargets: cloneStringSlice(src.Voice.PrewarmedTargets),
		AllowedTools:     cloneStringSlice(src.Voice.AllowedTools),
	}
	if dst.Voice.PrewarmedTargets == nil {
		dst.Voice.PrewarmedTargets = []string{}
	}
	if src.Voice.AmbientContext != nil {
		dst.Voice.AmbientContext = cloneAmbientContextConfig(src.Voice.AmbientContext)
	}
	return &dst
}

func DefaultConfigData() *ConfigData {
	defaultIgnoreBots := true
	return &ConfigData{
		Model:         "gemini-3.6-flash-low",
		Timezone:      "America/Los_Angeles",
		SystemChannel: "aerial-dev",
		AdminUsers:    []string{},
		Channels: map[string]ChannelPolicy{
			defaultChannelKey: {
				Mode:       channelModeThreads,
				IgnoreBots: &defaultIgnoreBots,
			},
		},
		McpServers: TargetMcpConfig{
			Common:    make(map[string]json.RawMessage),
			Discord:   make(map[string]json.RawMessage),
			Voice:     make(map[string]json.RawMessage),
			Ephemeral: make(map[string]json.RawMessage),
		},
		Voice: VoiceConfig{
			Engine:           EngineAgy,
			PrewarmedTargets: []string{},
			AllowedTools:     nil,
		},
		Port:               "8080",
		AgyBin:             "agy",
		LowEffortModel:     "gemini-3.8-flash-low",
		MediumEffortModel:  "gemini-3.8-flash-medium",
		ClassifierURL:      "",
		ClassifierModel:    "",
		ClassifierProtocol: "",
		DataDir:            "",
		GeminiHomeDir:      "",
		Engine:             EngineAgy,
		ClaudeBin:          "claude",
		CodexBin:           "codex",
		MuseBin:            "muse",
		NATSURL:            "",
		Hindsight: HindsightConfig{
			TimeoutSeconds: DefaultHindsightTimeoutSeconds,
			RecallTypes:    []string{defaultHindsightRecallType},
			MaxTokens:      DefaultHindsightMaxTokens,
		},
	}
}

func (c *Config) Current() *ConfigData {
	if c == nil {
		return DefaultConfigData()
	}
	cur := c.current.Load()
	if cur == nil {
		return DefaultConfigData()
	}
	return cur
}

// Get returns the current ConfigData pointer (alias for Current).
func (c *Config) Get() *ConfigData {
	return c.Current()
}

// Engine returns the process-wide execution engine ("claude" or "agy"), defaulting to "agy".
func (c *Config) Engine() string {
	if c == nil {
		return EngineAgy
	}
	return c.Current().GetEngine()
}

// GetEngine returns the process-wide execution engine ("claude", "codex", "muse", or "agy"), defaulting to "agy".
func (c *ConfigData) GetEngine() string {
	if c == nil {
		return EngineAgy
	}
	if strings.EqualFold(strings.TrimSpace(c.Engine), EngineClaude) {
		return EngineClaude
	}
	if strings.EqualFold(strings.TrimSpace(c.Engine), EngineCodex) {
		return EngineCodex
	}
	if strings.EqualFold(strings.TrimSpace(c.Engine), EngineMuse) {
		return EngineMuse
	}
	return EngineAgy
}

// VoicePrewarmedTargets returns a defensive copy of configured voice daemon targets to eagerly pre-warm.
func (c *Config) VoicePrewarmedTargets() []string {
	if c == nil {
		return []string{}
	}
	cur := c.Current()
	if cur == nil || len(cur.Voice.PrewarmedTargets) == 0 {
		return []string{}
	}
	targets := make([]string, len(cur.Voice.PrewarmedTargets))
	copy(targets, cur.Voice.PrewarmedTargets)
	return targets
}

// ToolProfile returns a defensive copy of the named tool profile configuration, if present.
func (c *ConfigData) ToolProfile(name string) (ToolProfileConfig, bool) {
	if c == nil || len(c.ToolProfiles) == 0 {
		return ToolProfileConfig{}, false
	}
	p, ok := c.ToolProfiles[name]
	if !ok {
		return ToolProfileConfig{}, false
	}
	return cloneToolProfileConfig(p), true
}

// ToolProfileNames returns the configured tool profile names in sorted order.
func (c *ConfigData) ToolProfileNames() []string {
	if c == nil || len(c.ToolProfiles) == 0 {
		return nil
	}
	names := make([]string, 0, len(c.ToolProfiles))
	for name := range c.ToolProfiles {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// VoiceAllowedTools returns a defensive copy of configured voice allowed tools on ConfigData.
// A nil return indicates unconstrained (all tools allowed); an empty non-nil slice indicates zero tools allowed.
func (c *ConfigData) VoiceAllowedTools() []string {
	if c == nil || c.Voice.AllowedTools == nil {
		return nil
	}
	tools := make([]string, len(c.Voice.AllowedTools))
	copy(tools, c.Voice.AllowedTools)
	return tools
}

// VoiceEngine returns the configured voice engine, defaulting to the process-wide engine when unset.
func (c *Config) VoiceEngine() string {
	if c == nil {
		return EngineAgy
	}
	return c.Current().VoiceEngine()
}

// VoiceEngine returns the configured voice engine, defaulting to the process-wide engine when unset.
func (c *ConfigData) VoiceEngine() string {
	if c == nil {
		return EngineAgy
	}
	engine := strings.ToLower(strings.TrimSpace(c.Voice.Engine))
	if engine == "" {
		return c.GetEngine()
	}
	switch engine {
	case EngineClaude:
		return EngineClaude
	case EngineCodex:
		return EngineCodex
	case EngineMuse:
		return EngineMuse
	case EngineDirect:
		return EngineDirect
	case EngineAgy:
		return EngineAgy
	default:
		return EngineAgy
	}
}

// VoiceThinkingLevel returns the configured voice thinking level normalized to lowercase,
// defaulting to "minimal" when unset.
func (c *ConfigData) VoiceThinkingLevel() string {
	if c == nil {
		return "minimal"
	}
	level := strings.ToLower(strings.TrimSpace(c.Voice.ThinkingLevel))
	if level == "" {
		return "minimal"
	}
	return level
}

// VoiceAmbientContext returns a deep copy of the configured voice ambient context, or nil if unset.
func (c *ConfigData) VoiceAmbientContext() *AmbientContextConfig {
	if c == nil || c.Voice.AmbientContext == nil {
		return nil
	}
	return cloneAmbientContextConfig(c.Voice.AmbientContext)
}

// GeminiHomeDir returns the configured base directory for .gemini files.
func (c *Config) GeminiHomeDir() string {
	return c.Current().GeminiHomeDir
}

// DataDir returns the configured base directory for persistent data.
func (c *Config) DataDir() string {
	return c.Current().DataDir
}

// Update atomically swaps the underlying ConfigData snapshot.
func (c *Config) Update(fresh *ConfigData) {
	c.update(fresh)
}

func (c *Config) update(fresh *ConfigData) {
	if c == nil || fresh == nil {
		return
	}
	c.current.Store(cloneConfigData(fresh))
}

func NewFromData(data *ConfigData) *Config {
	if data == nil {
		data = DefaultConfigData()
	}
	cfg := &Config{}
	cfg.current.Store(cloneConfigData(data))
	return cfg
}

// ResolveConfigSearchPaths returns defaultPaths with CONFIG_PATH prepended if lookup is non-nil
// and CONFIG_PATH resolves to a non-empty trimmed string. Otherwise it returns a copy of defaultPaths.
func ResolveConfigSearchPaths(lookup func(string) string, defaultPaths ...string) []string {
	if lookup != nil {
		if p := strings.TrimSpace(lookup("CONFIG_PATH")); p != "" {
			res := make([]string, 0, len(defaultPaths)+1)
			res = append(res, p)
			res = append(res, defaultPaths...)
			return res
		}
	}
	res := make([]string, len(defaultPaths))
	copy(res, defaultPaths)
	return res
}

func New() (*Config, error) {
	if testing.Testing() {
		p := strings.TrimSpace(os.Getenv("CONFIG_PATH"))
		if p == "" {
			return nil, oops.In(errDomain).Errorf("no configuration file found in search paths: []")
		}
		return LoadConfigFromPaths(p)
	}
	return LoadConfigFromPaths(ResolveConfigSearchPaths(os.Getenv, ConfigSearchPaths...)...)
}

func ReloadWithSupplier(activeCfg *Config, supplier func() (*Config, error)) error {
	if activeCfg == nil {
		return oops.In(errDomain).Errorf("config: activeCfg cannot be nil")
	}
	if supplier == nil {
		supplier = New
	}
	fresh, err := supplier()
	if err != nil {
		return err
	}
	activeCfg.update(fresh.Current())
	return nil
}

// LoadSharedSecrets reads shared secrets from path, which can be either a Kubernetes
// secret directory mount (e.g. /secrets) or a JSON file (e.g. /secrets/shared-secrets.json).
// If path is empty, missing, or invalid, an empty map is returned.
// Values are trimmed, and alias fallbacks are populated when the primary key is empty.
func LoadSharedSecrets(path string) map[string]string {
	return sanitizer.LoadSharedSecrets(path)
}

// WithSharedSecretsLookup wraps a primary lookup function (e.g. os.Getenv) with shared secrets file fallbacks.
func WithSharedSecretsLookup(primary func(string) string, secretsPath string) func(string) string {
	secrets := LoadSharedSecrets(secretsPath)
	if primary == nil {
		primary = func(string) string { return "" }
	}
	return func(k string) string {
		if v := primary(k); v != "" {
			return v
		}
		if v := secrets[k]; v != "" {
			return v
		}
		return ""
	}
}

func buildPostgresDSN(lookup func(string) string) (string, error) {
	return pgutil.BuildPostgresDSN(lookup, "aerial")
}

func overrideEnvStr(dst *string, lookup func(string) string, keys ...string) {
	for _, k := range keys {
		if v := getEnvFromLookup(lookup, k, ""); v != "" {
			*dst = v
			return
		}
	}
}

func applyEnvironmentOverrides(data *ConfigData, lookup func(string) string) error {
	if data == nil {
		return nil
	}
	if lookup == nil {
		lookup = func(string) string { return "" }
	}
	overrideEnvStr(&data.Port, lookup, "PORT")
	overrideEnvStr(&data.HarnessAPIKey, lookup, "GEMINI_HARNESS_API_KEY")
	overrideEnvStr(&data.DiscordToken, lookup, "DISCORD_TOKEN", "DISCORD_BOT_TOKEN")
	overrideEnvStr(&data.GitHubPAT, lookup, "GITHUB_PAT")
	overrideEnvStr(&data.GitHubAppPrivateKey, lookup, "GITHUB_APP_PRIVATE_KEY")
	dsn, err := buildPostgresDSN(lookup)
	if err != nil {
		return err
	}
	if dsn != "" {
		data.DatabaseURL = dsn
	}
	overrideEnvStr(&data.ClassifierURL, lookup, "CLASSIFIER_URL")
	overrideEnvStr(&data.ClassifierModel, lookup, "CLASSIFIER_MODEL")
	if cp := getEnvFromLookup(lookup, "CLASSIFIER_PROTOCOL", ""); cp != "" {
		data.ClassifierProtocol = strings.ToLower(strings.TrimSpace(cp))
	}
	overrideEnvStr(&data.GeminiHomeDir, lookup, "GEMINI_HOME_DIR")
	overrideEnvStr(&data.DataDir, lookup, "DATA_DIR")
	overrideEnvStr(&data.NATSURL, lookup, "NATS_URL")
	overrideEnvStr(&data.RestateAdminURL, lookup, "RESTATE_ADMIN_URL")
	return nil
}

var activeGlobalConfig = NewFromData(DefaultConfigData())

// ActiveConfig returns the global active *Config instance.
func ActiveConfig() *Config {
	return activeGlobalConfig
}

func GetRuntimeConfig() ConfigData {
	return *activeGlobalConfig.Current()
}

func isContainerColdBoot(paths ...string) bool {
	for _, p := range paths {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Size() > 0 {
			return false
		}
	}
	if fi, err := os.Stat("/share/aerial-config"); err == nil && fi.IsDir() {
		return true
	}
	return false
}

// coldBootPollInterval is how often waitForColdBootConfig re-checks the
// candidate paths while waiting for git-sync to populate them.
const coldBootPollInterval = 10 * time.Millisecond

// firstPopulatedConfig returns the first path that is a non-empty regular file.
func firstPopulatedConfig(paths []string) (string, bool) {
	for _, p := range paths {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Size() > 0 {
			return p, true
		}
	}
	return "", false
}

func waitForColdBootConfig(paths []string, timeout time.Duration) {
	if len(paths) == 0 {
		return
	}
	ticker := time.NewTicker(coldBootPollInterval)
	defer ticker.Stop()
	deadline := time.NewTimer(max(timeout, 0))
	defer deadline.Stop()
	for timedOut := false; ; {
		if p, ok := firstPopulatedConfig(paths); ok {
			log.Printf("[Config] Cold-boot configuration detected at %s", p)
			return
		}
		if timedOut {
			log.Printf("[Config] Cold-boot wait timed out after %v, proceeding with search", timeout)
			return
		}
		select {
		case <-deadline.C:
			timedOut = true
		case <-ticker.C:
		}
	}
}

// expandBracedEnv replaces each ${NAME} (NAME matching [A-Za-z_][A-Za-z0-9_]*) with lookup(NAME)
// and leaves every other "$" verbatim. Config files embed jq programs whose bare $variables
// ($args, $l, ...) must survive; os.Expand would blank them and break the filters.
func expandBracedEnv(raw string, lookup func(string) string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for {
		i := strings.Index(raw, "${")
		if i < 0 {
			b.WriteString(raw)
			return b.String()
		}
		end := strings.IndexByte(raw[i+2:], '}')
		if end < 0 || !isEnvName(raw[i+2:i+2+end]) {
			b.WriteString(raw[:i+2])
			raw = raw[i+2:]
			continue
		}
		b.WriteString(raw[:i])
		b.WriteString(lookup(raw[i+2 : i+2+end]))
		raw = raw[i+3+end:]
	}
}

func isEnvName(name string) bool {
	if name == "" {
		return false
	}
	for i, c := range name {
		switch {
		case c == '_', c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z':
		case i > 0 && c >= '0' && c <= '9':
		default:
			return false
		}
	}
	return true
}

// LoadConfigFromLookup loads configuration searching the given paths and applying
// braced ${NAME} environment interpolation and overrides using the provided lookup function.
// It returns a newly allocated, isolated *Config instance without mutating the global active config.
func LoadConfigFromLookup(lookup func(string) string, paths ...string) (*Config, error) {
	if lookup == nil {
		lookup = func(string) string { return "" }
	}
	var loadedPath string
	var lastErr error
	var data *ConfigData

	for _, p := range paths {
		rawData, err := os.ReadFile(p)
		if err != nil || len(bytes.TrimSpace(rawData)) == 0 {
			continue
		}

		expanded := expandBracedEnv(string(rawData), lookup)
		var parsed ConfigData
		if err := yaml.Unmarshal([]byte(expanded), &parsed); err != nil {
			log.Printf("[Config] Warning: Failed to parse %s: %v. Checking fallback search paths...", p, err)
			lastErr = oops.In(errDomain).Wrapf(err, "failed to parse %s", p)
			continue
		}

		if err := validateChannels(&parsed, p); err != nil {
			log.Printf("[Config] Warning: Validation error for %s: %v. Checking fallback search paths...", p, err)
			lastErr = err
			continue
		}
		if err := validateToolProfiles(parsed.ToolProfiles); err != nil {
			log.Printf("[Config] Warning: Validation error for %s: %v. Checking fallback search paths...", p, err)
			lastErr = err
			continue
		}

		loadedPath = p
		data = &parsed
		break
	}

	if loadedPath == "" {
		if lastErr != nil {
			return nil, oops.In(errDomain).Wrapf(lastErr, "failed to load configuration from any path in %v", paths)
		}
		return nil, oops.In(errDomain).Errorf("no configuration file found in search paths: %v", paths)
	}

	if err := applyEnvironmentOverrides(data, lookup); err != nil {
		return nil, err
	}
	log.Printf("[Config] Successfully loaded configuration from %s (model=%s, timezone=%s, channel=%s)",
		loadedPath, data.Model, data.Timezone, data.SystemChannel)
	return NewFromData(data), nil
}

func LoadConfigFromPaths(paths ...string) (*Config, error) {
	secretsPath := SharedSecretsPath
	if testing.Testing() {
		if secretsPath == "/secrets" {
			secretsPath = ""
		}
	} else if isContainerColdBoot(paths...) {
		waitForColdBootConfig(paths, 5*time.Second)
	}

	lookup := WithSharedSecretsLookup(os.Getenv, secretsPath)
	fresh, err := LoadConfigFromLookup(lookup, paths...)
	if err != nil {
		return nil, err
	}
	activeGlobalConfig.update(fresh.Current())
	return activeGlobalConfig, nil
}

func getEnvFromLookup(lookup func(string) string, key, defaultVal string) string {
	if lookup == nil {
		return defaultVal
	}
	if val := lookup(key); val != "" {
		return val
	}
	return defaultVal
}
