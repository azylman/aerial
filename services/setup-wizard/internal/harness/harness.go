// Package harness defines supported LLM CLI engines and orchestrates
// write-only credential storage in Infisical.
package harness

import (
	"context"
	"slices"
	"strings"

	"github.com/samber/oops"
	"gopkg.in/yaml.v3"
)

const (
	errDomain     = "setup-wizard.harness"
	defaultEnv    = "prod"
	authModeOAuth = "oauth"
)

// SecretUpserter writes secrets to Infisical without reading them back.
type SecretUpserter interface {
	UpsertSecret(ctx context.Context, projectID, env, key, value string) error
}

// EngineSpec describes a supported CLI engine's metadata and credential keys.
type EngineSpec struct {
	ID           string   `json:"id"`
	DisplayName  string   `json:"display_name"`
	AuthModes    []string `json:"auth_modes"`
	SecretKeys   []string `json:"secret_keys"`
	DefaultModel string   `json:"default_model"`
}

var supportedEngines = []EngineSpec{
	{
		ID:           "agy",
		DisplayName:  "Antigravity (Gemini)",
		AuthModes:    []string{"api_key", authModeOAuth},
		SecretKeys:   []string{"GEMINI_HARNESS_API_KEY", "ANTIGRAVITY_OAUTH_TOKEN"},
		DefaultModel: "gemini-2.5-pro",
	},
	{
		ID:           "claude",
		DisplayName:  "Claude Code",
		AuthModes:    []string{authModeOAuth},
		SecretKeys:   []string{"CLAUDE_CODE_OAUTH_TOKEN"},
		DefaultModel: "claude-sonnet-4-6",
	},
	{
		ID:           "codex",
		DisplayName:  "OpenAI Codex",
		AuthModes:    []string{"device_code"},
		SecretKeys:   []string{"CODEX_AUTH_JSON"},
		DefaultModel: "gpt-5.4",
	},
	{
		ID:           "muse",
		DisplayName:  "Muse",
		AuthModes:    []string{authModeOAuth},
		SecretKeys:   []string{"MUSE_AUTH_JSON"},
		DefaultModel: "gemini-2.5-pro",
	},
}

// SupportedEngines returns a defensive copy of all supported CLI engine specs.
func SupportedEngines() []EngineSpec {
	out := make([]EngineSpec, len(supportedEngines))
	for i, spec := range supportedEngines {
		out[i] = EngineSpec{
			ID:           spec.ID,
			DisplayName:  spec.DisplayName,
			AuthModes:    slices.Clone(spec.AuthModes),
			SecretKeys:   slices.Clone(spec.SecretKeys),
			DefaultModel: spec.DefaultModel,
		}
	}
	return out
}

// LookupEngine returns the EngineSpec for id, if supported.
func LookupEngine(id string) (EngineSpec, bool) {
	norm := strings.ToLower(strings.TrimSpace(id))
	for _, spec := range supportedEngines {
		if spec.ID == norm {
			return EngineSpec{
				ID:           spec.ID,
				DisplayName:  spec.DisplayName,
				AuthModes:    slices.Clone(spec.AuthModes),
				SecretKeys:   slices.Clone(spec.SecretKeys),
				DefaultModel: spec.DefaultModel,
			}, true
		}
	}
	return EngineSpec{}, false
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
// (write-only) and returns the aerial-config/config.yaml patch when SetDefault is true.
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

	res := SaveCredentialsResult{
		Engine:      spec.ID,
		Model:       resolvedModel,
		StoredKeys:  stored,
		PatchNeeded: req.SetDefault,
	}
	if req.SetDefault {
		merged, err := MergeConfigYAML("", spec.ID, resolvedModel)
		if err != nil {
			return SaveCredentialsResult{}, err
		}
		res.ConfigPatch = map[string]string{
			"config.yaml": merged,
		}
	}
	return res, nil
}

// MergeConfigYAML updates only the top-level engine and model keys in an
// existing aerial-config/config.yaml document, preserving all unrelated settings.
func MergeConfigYAML(existingYAML, engine, model string) (string, error) {
	doc := map[string]any{}
	if strings.TrimSpace(existingYAML) != "" {
		if err := yaml.Unmarshal([]byte(existingYAML), &doc); err != nil {
			return "", oops.In(errDomain).Wrapf(err, "unmarshal existing config.yaml")
		}
	}
	if doc == nil {
		doc = map[string]any{}
	}
	doc["engine"] = engine
	doc["model"] = model
	raw, err := yaml.Marshal(doc)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "marshal merged config.yaml")
	}
	return string(raw), nil
}
