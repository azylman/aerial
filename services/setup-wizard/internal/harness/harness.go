// Package harness defines supported LLM CLI engines and orchestrates
// write-only credential storage in Infisical.
package harness

import (
	"context"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/samber/oops"
	"gopkg.in/yaml.v3"
)

const (
	errDomain          = "setup-wizard.harness"
	defaultEnv         = "default"
	authModeOAuth      = "oauth"
	defaultGeminiModel = "gemini-4-neon-medium"
	engineAgy          = "agy"
	engineCodex        = "codex"
	engineMuse         = "muse"
	authOAuthPath      = "/local/auth/antigravity-oauth-token"
	authCodexPath      = "/local/auth/codex-auth.json"
	authMusePath       = "/local/auth/muse-auth.json"
)

// SecretUpserter writes secrets to Infisical without reading them back.
type SecretUpserter interface {
	UpsertSecret(ctx context.Context, projectID, env, key, value string) error
}

// ModelOption describes a selectable model for a CLI engine.
type ModelOption struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name"`
}

// EngineSpec describes a supported CLI engine's metadata and credential keys.
type EngineSpec struct {
	ID           string        `json:"id"`
	DisplayName  string        `json:"display_name"`
	AuthModes    []string      `json:"auth_modes"`
	SecretKeys   []string      `json:"secret_keys"`
	DefaultModel string        `json:"default_model"`
	Models       []ModelOption `json:"models"`
}

var supportedEngines = []EngineSpec{
	{
		ID:           engineAgy,
		DisplayName:  "Antigravity (Gemini)",
		AuthModes:    []string{"api_key", authModeOAuth},
		SecretKeys:   []string{"GEMINI_HARNESS_API_KEY", "ANTIGRAVITY_OAUTH_TOKEN"},
		DefaultModel: defaultGeminiModel,
		Models: []ModelOption{
			{ID: defaultGeminiModel, DisplayName: "Gemini 4 Neon (Medium)"},
			{ID: "gemini-4-neon-high", DisplayName: "Gemini 4 Neon (High)"},
			{ID: "gemini-4-neon-low", DisplayName: "Gemini 4 Neon (Low)"},
			{ID: "gemini-4-carbon-medium", DisplayName: "Gemini 4 Carbon (Medium)"},
			{ID: "gemini-4-hydrogen-medium", DisplayName: "Gemini 4 Hydrogen (Medium)"},
			{ID: "gemini-4-hydrogen-low", DisplayName: "Gemini 4 Hydrogen (Low)"},
		},
	},
	{
		ID:           "claude",
		DisplayName:  "Claude Code",
		AuthModes:    []string{authModeOAuth},
		SecretKeys:   []string{"CLAUDE_CODE_OAUTH_TOKEN"},
		DefaultModel: "claude-sonnet-4-6",
		Models: []ModelOption{
			{ID: "claude-sonnet-4-6", DisplayName: "Claude Sonnet 4.6"},
			{ID: "claude-opus-4-6", DisplayName: "Claude Opus 4.6"},
			{ID: "claude-haiku-4-5", DisplayName: "Claude Haiku 4.5"},
		},
	},
	{
		ID:           engineCodex,
		DisplayName:  "OpenAI Codex",
		AuthModes:    []string{"device_code"},
		SecretKeys:   []string{"CODEX_AUTH_JSON"},
		DefaultModel: "gpt-6-luna",
		Models: []ModelOption{
			{ID: "gpt-6-luna", DisplayName: "GPT-6 Luna"},
			{ID: "gpt-5.6-luna", DisplayName: "GPT-5.6 Luna"},
		},
	},
	{
		ID:           engineMuse,
		DisplayName:  "Muse",
		AuthModes:    []string{authModeOAuth},
		SecretKeys:   []string{"MUSE_AUTH_JSON"},
		DefaultModel: "muse-spark-1.3-contributor",
		Models: []ModelOption{
			{ID: "muse-spark-1.3-contributor", DisplayName: "Muse Spark 1.3 Contributor"},
		},
	},
}

func cloneEngineSpec(spec EngineSpec) EngineSpec {
	return EngineSpec{
		ID:           spec.ID,
		DisplayName:  spec.DisplayName,
		AuthModes:    slices.Clone(spec.AuthModes),
		SecretKeys:   slices.Clone(spec.SecretKeys),
		DefaultModel: spec.DefaultModel,
		Models:       slices.Clone(spec.Models),
	}
}

// SupportedEngines returns a defensive copy of all supported CLI engine specs.
func SupportedEngines() []EngineSpec {
	out := make([]EngineSpec, len(supportedEngines))
	for i, spec := range supportedEngines {
		out[i] = cloneEngineSpec(spec)
	}
	return out
}

// LookupEngine returns the EngineSpec for id, if supported.
func LookupEngine(id string) (EngineSpec, bool) {
	norm := strings.ToLower(strings.TrimSpace(id))
	for _, spec := range supportedEngines {
		if spec.ID == norm {
			return cloneEngineSpec(spec), true
		}
	}
	return EngineSpec{}, false
}

// MergeDiscoveredModels replaces the curated Models slice for engineID with
// discovered when discovered is non-empty. It preserves the engine's
// DefaultModel if present in discovered, otherwise falls back to discovered[0].ID.
func MergeDiscoveredModels(engines []EngineSpec, engineID string, discovered []ModelOption) []EngineSpec {
	out := make([]EngineSpec, len(engines))
	for i, spec := range engines {
		out[i] = cloneEngineSpec(spec)
	}
	norm := strings.ToLower(strings.TrimSpace(engineID))
	if norm == "" || len(discovered) == 0 {
		return out
	}
	for i := range out {
		if out[i].ID != norm {
			continue
		}
		out[i].Models = slices.Clone(discovered)
		hasDefault := slices.ContainsFunc(discovered, func(opt ModelOption) bool {
			return opt.ID == out[i].DefaultModel
		})
		if !hasDefault {
			out[i].DefaultModel = discovered[0].ID
		}
		break
	}
	return out
}

// ValidateEngineConfig verifies that engine is supported and model is valid.
// When model is empty, it returns the engine's recommended default model.
func ValidateEngineConfig(engine, model string) (EngineSpec, string, error) {
	spec, ok := LookupEngine(engine)
	if !ok {
		return EngineSpec{}, "", oops.In(errDomain).With("engine", engine).Errorf("unsupported engine %q", engine)
	}
	trimmedModel := strings.TrimSpace(model)
	if trimmedModel == "" {
		trimmedModel = spec.DefaultModel
	}
	if strings.ContainsAny(trimmedModel, "\r\n\t ") {
		return EngineSpec{}, "", oops.In(errDomain).With("engine", spec.ID).New("model must not contain whitespace")
	}
	return spec, trimmedModel, nil
}

// SaveCredentialsRequest describes an engine credential upsert and optional default change.
type SaveCredentialsRequest struct {
	Engine      string            `json:"engine"`
	Model       string            `json:"model,omitempty"`
	Environment string            `json:"environment,omitempty"`
	SetDefault  bool              `json:"set_default,omitempty"`
	Secrets     map[string]string `json:"secrets"`
}

// SaveCredentialsResult summarizes the write-only upsert and any config.yaml patch needed.
type SaveCredentialsResult struct {
	Engine      string            `json:"engine"`
	Model       string            `json:"model"`
	StoredKeys  []string          `json:"stored_keys"`
	PatchNeeded bool              `json:"patch_needed"`
	ConfigPatch map[string]string `json:"config_patch,omitempty"`
}

// SaveEngineCredentials upserts validated engine credentials into Infisical
// (write-only) and returns the aerial-config/config.yaml patch when SetDefault
// is true or the engine requires a file-based credential_sources entry.
func SaveEngineCredentials(ctx context.Context, client SecretUpserter, projectID string, req SaveCredentialsRequest) (SaveCredentialsResult, error) {
	if client == nil {
		return SaveCredentialsResult{}, oops.In(errDomain).New("infisical client is required")
	}
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		return SaveCredentialsResult{}, oops.In(errDomain).New("projectID is required")
	}
	spec, resolvedModel, err := ValidateEngineConfig(req.Engine, req.Model)
	if err != nil {
		return SaveCredentialsResult{}, err
	}
	if len(req.Secrets) == 0 {
		return SaveCredentialsResult{}, oops.In(errDomain).With("engine", spec.ID).New("at least one secret value is required")
	}

	env := strings.TrimSpace(req.Environment)
	if env == "" {
		env = defaultEnv
	}

	keys := make([]string, 0, len(req.Secrets))
	for k := range req.Secrets {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	stored := make([]string, 0, len(keys))
	for _, key := range keys {
		if !slices.Contains(spec.SecretKeys, key) {
			return SaveCredentialsResult{}, oops.In(errDomain).With("engine", spec.ID).With("secret_key", key).Errorf("secret key %q is not valid for engine %q", key, spec.ID)
		}
		val := strings.TrimSpace(req.Secrets[key])
		if val == "" {
			return SaveCredentialsResult{}, oops.In(errDomain).With("engine", spec.ID).With("secret_key", key).Errorf("secret value for %q must not be empty", key)
		}
		if err := client.UpsertSecret(ctx, pid, env, key, val); err != nil {
			return SaveCredentialsResult{}, oops.In(errDomain).With("engine", spec.ID).With("secret_key", key).Wrapf(err, "upsert engine secret")
		}
		stored = append(stored, key)
	}

	patchNeeded := req.SetDefault || hasCanonicalCredentialSource(spec.ID)
	res := SaveCredentialsResult{
		Engine:      spec.ID,
		Model:       resolvedModel,
		StoredKeys:  stored,
		PatchNeeded: patchNeeded,
	}
	if patchNeeded {
		merged, err := MergeEngineConfigYAML("", spec.ID, resolvedModel, req.SetDefault)
		if err != nil {
			return SaveCredentialsResult{}, err
		}
		res.ConfigPatch = map[string]string{
			"config.yaml": merged,
		}
	}
	return res, nil
}

// MergeConfigYAML updates the top-level engine, model, and credential_sources
// keys in an existing aerial-config/config.yaml document, preserving all
// unrelated settings and any explicitly configured non-empty credential paths.
func MergeConfigYAML(existingYAML, engine, model string) (string, error) {
	return MergeEngineConfigYAML(existingYAML, engine, model, true)
}

// MergeEngineConfigYAML updates credential_sources for engine in an existing
// aerial-config/config.yaml document. When setDefault is true, it also updates
// the top-level engine and model keys; when false, existing top-level engine
// and model keys are preserved.
func MergeEngineConfigYAML(existingYAML, engine, model string, setDefault bool) (string, error) {
	doc := map[string]any{}
	if strings.TrimSpace(existingYAML) != "" {
		if err := yaml.Unmarshal([]byte(existingYAML), &doc); err != nil {
			return "", oops.In(errDomain).Wrapf(err, "unmarshal existing config.yaml")
		}
	}
	if doc == nil {
		doc = map[string]any{}
	}
	if setDefault {
		doc["engine"] = engine
		doc["model"] = model
		alignEffortModelsForEngine(doc, engine, model)
	}
	ensureCredentialSources(doc, engine)
	raw, err := yaml.Marshal(doc)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "marshal merged config.yaml")
	}
	return string(raw), nil
}

// inferModelEngine returns the engine ID associated with well-known model prefixes,
// or "" when the prefix is unknown (so custom/proxy model IDs are preserved).
func inferModelEngine(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.HasPrefix(m, "gemini-"):
		return engineAgy
	case strings.HasPrefix(m, "claude-"):
		return "claude"
	case strings.HasPrefix(m, "gpt-"), strings.HasPrefix(m, "o1-"), strings.HasPrefix(m, "o3-"), strings.HasPrefix(m, "o4-"), strings.HasPrefix(m, "codex-"):
		return engineCodex
	case strings.HasPrefix(m, "muse-"):
		return engineMuse
	default:
		return ""
	}
}

func alignEffortModelsForEngine(doc map[string]any, engine, defaultModel string) {
	normEngine := strings.ToLower(strings.TrimSpace(engine))
	for _, key := range []string{"low_effort_model", "medium_effort_model"} {
		existing, ok := doc[key].(string)
		if !ok || strings.TrimSpace(existing) == "" {
			continue
		}
		if inferred := inferModelEngine(existing); inferred != "" && inferred != normEngine {
			doc[key] = defaultModel
		}
	}
}

func hasCanonicalCredentialSource(engine string) bool {
	norm := strings.ToLower(strings.TrimSpace(engine))
	for _, spec := range canonicalCredentialSources {
		if spec.engine == norm {
			return true
		}
	}
	return false
}

type credentialSourceSpec struct {
	key    string
	engine string
	path   string
}

var canonicalCredentialSources = []credentialSourceSpec{
	{key: "oauth", engine: engineAgy, path: authOAuthPath},
	{key: engineCodex, engine: engineCodex, path: authCodexPath},
	{key: engineMuse, engine: engineMuse, path: authMusePath},
}

func ensureCredentialSources(doc map[string]any, selectedEngine string, extraEnabled ...string) {
	selected := strings.ToLower(strings.TrimSpace(selectedEngine))
	cs, ok := doc["credential_sources"].(map[string]any)
	if !ok || cs == nil {
		cs = map[string]any{}
		doc["credential_sources"] = cs
	}
	for _, spec := range canonicalCredentialSources {
		entry, ok := cs[spec.key].(map[string]any)
		if !ok || entry == nil {
			entry = map[string]any{}
		}
		enabled := selected == spec.engine || slices.ContainsFunc(extraEnabled, func(e string) bool {
			return strings.EqualFold(strings.TrimSpace(e), spec.engine)
		})
		if enabled {
			entry["path"] = spec.path
			delete(entry, "disabled")
			cs[spec.key] = entry
			continue
		}
		if existingPath, ok := entry["path"].(string); ok && strings.TrimSpace(existingPath) != "" {
			cs[spec.key] = entry
			continue
		}
		delete(entry, "path")
		entry["disabled"] = true
		cs[spec.key] = entry
	}
}

// BootstrapConfigPatch describes First-Boot fields to merge into config.yaml.
type BootstrapConfigPatch struct {
	ConfigRepoOwner          string
	ConfigRepoName           string
	GitHubAppID              int64
	GitHubInstallationID     int64
	Timezone                 string
	AdminUser                string
	SystemChannel            string
	EnabledCredentialEngines []string
}

// MergeBootstrapConfigYAML merges GitHub App credentials, timezone, admin_users,
// and default-deny channel routing into an existing aerial-config/config.yaml
// document while preserving unrelated keys. It returns changed=true only when
// at least one field was added or updated.
func MergeBootstrapConfigYAML(existingYAML string, opts BootstrapConfigPatch) (string, bool, error) {
	doc := map[string]any{}
	if strings.TrimSpace(existingYAML) != "" {
		if err := yaml.Unmarshal([]byte(existingYAML), &doc); err != nil {
			return "", false, oops.In(errDomain).Wrapf(err, "unmarshal existing config.yaml")
		}
	}
	if doc == nil {
		doc = map[string]any{}
	}

	changed := mergeConfigRepoBlock(doc, opts)
	if opts.GitHubAppID > 0 && opts.GitHubInstallationID > 0 && doc["github_credential"] != "app" {
		doc["github_credential"] = "app"
		changed = true
	}

	if tz := strings.TrimSpace(opts.Timezone); tz != "" {
		if doc["timezone"] != tz {
			doc["timezone"] = tz
			changed = true
		}
	}

	if admin := strings.TrimSpace(opts.AdminUser); admin != "" {
		admins, err := extractStringSlice(doc["admin_users"])
		if err != nil {
			return "", false, err
		}
		if !slices.Contains(admins, admin) {
			admins = append(admins, admin)
			doc["admin_users"] = admins
			changed = true
		}
	}

	channelChanged, err := mergeSystemChannelConfig(doc, opts.SystemChannel)
	if err != nil {
		return "", false, err
	}
	if channelChanged {
		changed = true
	}

	if !changed {
		return existingYAML, false, nil
	}
	existingEngine := ""
	if s, ok := doc["engine"].(string); ok {
		existingEngine = s
	}
	ensureCredentialSources(doc, existingEngine, opts.EnabledCredentialEngines...)
	raw, err := yaml.Marshal(doc)
	if err != nil {
		return "", false, oops.In(errDomain).Wrapf(err, "marshal merged config.yaml")
	}
	return string(raw), true, nil
}

// mergeConfigRepoBlock writes the canonical config_repo block (owner, name,
// github_app_id, github_app_installation_id), preserving unrelated keys.
func mergeConfigRepoBlock(doc map[string]any, opts BootstrapConfigPatch) bool {
	values := map[string]string{
		"owner": strings.TrimSpace(opts.ConfigRepoOwner),
		"name":  strings.TrimSpace(opts.ConfigRepoName),
	}
	if opts.GitHubAppID > 0 {
		values["github_app_id"] = strconv.FormatInt(opts.GitHubAppID, 10)
	}
	if opts.GitHubInstallationID > 0 {
		values["github_app_installation_id"] = strconv.FormatInt(opts.GitHubInstallationID, 10)
	}
	block, ok := doc["config_repo"].(map[string]any)
	if !ok || block == nil {
		block = map[string]any{}
	}
	changed := false
	for k, v := range values {
		if v != "" && block[k] != v {
			block[k] = v
			changed = true
		}
	}
	if changed {
		doc["config_repo"] = block
	}
	return changed
}

func extractStringSlice(v any) ([]string, error) {
	if v == nil {
		return nil, nil
	}
	items, ok := v.([]any)
	if !ok {
		return nil, oops.In(errDomain).Errorf("admin_users must be a list, got %T", v)
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		switch val := item.(type) {
		case string:
			out = append(out, val)
		case int:
			out = append(out, strconv.Itoa(val))
		default:
			return nil, oops.In(errDomain).Errorf("unsupported admin_users entry type %T", item)
		}
	}
	return out, nil
}

func mergeSystemChannelConfig(doc map[string]any, rawChannel string) (bool, error) {
	ch := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(rawChannel), "#"))
	if ch == "" {
		return false, nil
	}
	changed := false
	if doc["system_channel"] != ch {
		doc["system_channel"] = ch
		changed = true
	}
	channels, created, err := ensureChannelsMap(doc)
	if err != nil {
		return false, err
	}
	if created {
		changed = true
	}
	wantDefault := map[string]any{"mode": "ignore"}
	if !reflect.DeepEqual(channels["default"], wantDefault) {
		channels["default"] = wantDefault
		changed = true
	}
	wantChannel := map[string]any{
		"mode":        "channel",
		"wake_mode":   "mention",
		"ignore_bots": true,
	}
	if !reflect.DeepEqual(channels[ch], wantChannel) {
		channels[ch] = wantChannel
		changed = true
	}
	return changed, nil
}

func ensureChannelsMap(doc map[string]any) (map[string]any, bool, error) {
	rawChannels, exists := doc["channels"]
	if !exists || rawChannels == nil {
		channels := map[string]any{}
		doc["channels"] = channels
		return channels, true, nil
	}
	channels, ok := rawChannels.(map[string]any)
	if !ok {
		return nil, false, oops.In(errDomain).Errorf("channels must be a map, got %T", rawChannels)
	}
	return channels, false, nil
}
