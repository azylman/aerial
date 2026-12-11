// Package addons provides declarative presets and pure YAML/manifest renderers
// for Aerial's opt-in core addons (Google Workspace, Bluesky, X, Home Assistant,
// and Cloudflare).
package addons

import (
	"bytes"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/samber/oops"
	"gopkg.in/yaml.v3"
)

const errDomain = "setup-wizard.addons"

var (
	aliasPattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,31}$`)
	hostnamePattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	e164Pattern     = regexp.MustCompile(`^\+[1-9]\d{1,14}$`)
)

const defaultTailscaleFunnelHostname = "aerial-edge"

// RenderedAddon is the deterministic output of an addon renderer.
type RenderedAddon struct {
	// Files maps repo-relative file paths to rendered YAML content.
	Files map[string]string `json:"files"`
	// SecretKeys lists the Infisical secret key names required by this addon.
	SecretKeys []string `json:"secret_keys"`
	// MCPServers maps logical MCP server names to their cluster-internal URLs.
	MCPServers map[string]string `json:"mcp_servers"`
	// RequireApprovalTools maps logical MCP server names to tool names that require user approval.
	RequireApprovalTools map[string][]string `json:"require_approval_tools,omitempty"`
	// CallbackURLs lists any OAuth callback URLs the user must register upstream.
	CallbackURLs []string `json:"callback_urls,omitempty"`
}

// BlueskyAccount configures a single Bluesky account served by bsky-mcp.
type BlueskyAccount struct {
	Alias                   string `json:"alias"                      yaml:"alias"`
	Handle                  string `json:"handle"                     yaml:"handle"`
	RequireApprovalOnWrites bool   `json:"require_approval_on_writes" yaml:"require_approval_on_writes"`
}

// XAccount configures a single X account under egress-proxy's multi-account OAuth provider.
type XAccount struct {
	Alias  string   `json:"alias"            yaml:"alias"`
	Scopes []string `json:"scopes,omitempty" yaml:"scopes,omitempty"`
}

// XAddonConfig configures the multi-account X OAuth addon.
type XAddonConfig struct {
	ClientID        string     `json:"client_id"`
	CallbackBaseURL string     `json:"callback_base_url"`
	Accounts        []XAccount `json:"accounts"`
}

// TwilioAddonConfig configures the opt-in Twilio phone calls and SMS addon.
type TwilioAddonConfig struct {
	AccountSID            string   `json:"account_sid"`
	FromNumber            string   `json:"from_number"`
	PublicWebhookBaseURL  string   `json:"public_webhook_base_url"`
	DefaultDiscordChannel string   `json:"default_discord_channel,omitempty"`
	SMSReplyAllowlist     []string `json:"sms_reply_allowlist,omitempty"`
	ConfigRepoURL         string   `json:"config_repo_url,omitempty"`
	GitHubAppID           string   `json:"github_app_id,omitempty"`
	GitHubInstallationID  string   `json:"github_installation_id,omitempty"`
}

// RenderGoogleAddon renders the Flux Kustomization, MCP server entry, and
// required Infisical secret keys for the Google Workspace addon (google-mcp).
func RenderGoogleAddon() RenderedAddon {
	return RenderedAddon{
		Files: map[string]string{
			"k8s/addons/google-mcp.yaml": renderFluxKustomization("addon-google-mcp", "./k8s/addons/google-mcp"),
		},
		SecretKeys: []string{
			"GOOGLE_OAUTH_CLIENT_ID",
			"GOOGLE_OAUTH_CLIENT_SECRET",
		},
		MCPServers: map[string]string{
			"google": "http://google-mcp.aerial:8000/mcp",
		},
	}
}

// RenderBlueskyAddon renders the Flux Kustomization, multi-account
// services/bsky-mcp/config.yaml, per-account secret keys, and per-account
// MCP server entries for the Bluesky addon (bsky-mcp).
func RenderBlueskyAddon(accounts []BlueskyAccount) (RenderedAddon, error) {
	if len(accounts) == 0 {
		return RenderedAddon{}, oops.In(errDomain).New("at least one bluesky account is required")
	}

	sorted := make([]BlueskyAccount, len(accounts))
	copy(sorted, accounts)
	slices.SortFunc(sorted, func(a, b BlueskyAccount) int {
		return strings.Compare(strings.ToLower(strings.TrimSpace(a.Alias)), strings.ToLower(strings.TrimSpace(b.Alias)))
	})

	type bskyYAMLAccount struct {
		Handle      string `yaml:"handle"`
		Alias       string `yaml:"alias"`
		PasswordEnv string `yaml:"password_env"`
	}
	type bskyYAMLConfig struct {
		Accounts map[string]bskyYAMLAccount `yaml:"accounts"`
	}

	cfg := bskyYAMLConfig{Accounts: make(map[string]bskyYAMLAccount, len(sorted))}
	secrets := make([]string, 0, len(sorted))
	mcpServers := make(map[string]string, len(sorted))
	var approvalTools map[string][]string

	for _, acct := range sorted {
		alias := strings.ToLower(strings.TrimSpace(acct.Alias))
		if !aliasPattern.MatchString(alias) {
			return RenderedAddon{}, oops.In(errDomain).With("alias", alias).Errorf(
				"invalid bluesky account alias %q: must start with a letter or number and contain only letters, numbers, hyphens, or underscores (max 32 characters)",
				alias,
			)
		}
		if _, dup := cfg.Accounts[alias]; dup {
			return RenderedAddon{}, oops.In(errDomain).With("alias", alias).Errorf("duplicate bluesky account alias %q", alias)
		}
		handle := strings.TrimSpace(acct.Handle)
		if handle == "" {
			return RenderedAddon{}, oops.In(errDomain).With("alias", alias).Errorf("bluesky handle is required for alias %q", alias)
		}

		secretKey := "BSKY_" + envUpper(alias) + "_APP_PASSWORD"
		cfg.Accounts[alias] = bskyYAMLAccount{
			Handle:      handle,
			Alias:       alias,
			PasswordEnv: secretKey,
		}
		secrets = append(secrets, secretKey)
		serverName := "bsky-" + alias
		mcpServers[serverName] = "http://bsky-mcp.aerial:8080/mcp/" + alias
		if acct.RequireApprovalOnWrites {
			if approvalTools == nil {
				approvalTools = make(map[string][]string)
			}
			approvalTools[serverName] = []string{
				"bsky_accept_convo",
				"bsky_create_post",
				"bsky_delete_post",
				"bsky_send_dm",
				"bsky_upload_blob",
			}
		}
	}

	slices.Sort(secrets)
	rawYAML, err := yaml.Marshal(cfg)
	if err != nil {
		return RenderedAddon{}, oops.In(errDomain).Wrapf(err, "marshal bluesky config")
	}

	return RenderedAddon{
		Files: map[string]string{
			"k8s/addons/bsky-mcp.yaml": renderFluxKustomizationWithPostBuild(
				"addon-bsky-mcp",
				"./k8s/addons/bsky-mcp",
				[]string{"aerial-core-pin", "aerial-image-tags"},
				nil,
			),
			"services/bsky-mcp/config.yaml": string(rawYAML),
		},
		SecretKeys:           secrets,
		MCPServers:           mcpServers,
		RequireApprovalTools: approvalTools,
	}, nil
}

// RenderXAddon renders a single multi-account providers.x block in
// services/egress-proxy/oauth.yaml, computes the single OAuth callback URL,
// and emits per-account MCP server entries.
func RenderXAddon(cfg XAddonConfig) (RenderedAddon, error) {
	clientID := strings.TrimSpace(cfg.ClientID)
	if clientID == "" {
		return RenderedAddon{}, oops.In(errDomain).New("x client_id is required")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.CallbackBaseURL), "/")
	u, err := url.Parse(baseURL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return RenderedAddon{}, oops.In(errDomain).With("callback_base_url", cfg.CallbackBaseURL).New("callback_base_url must be a valid https URL")
	}
	if len(cfg.Accounts) == 0 {
		return RenderedAddon{}, oops.In(errDomain).New("at least one x account is required")
	}

	sorted := make([]XAccount, len(cfg.Accounts))
	copy(sorted, cfg.Accounts)
	slices.SortFunc(sorted, func(a, b XAccount) int {
		return strings.Compare(strings.ToLower(strings.TrimSpace(a.Alias)), strings.ToLower(strings.TrimSpace(b.Alias)))
	})

	type xYAMLAccount struct {
		Scopes []string `yaml:"scopes,omitempty"`
	}
	type xYAMLProvider struct {
		UpstreamURL     string                  `yaml:"upstream_url"`
		AuthType        string                  `yaml:"auth_type"`
		AuthURL         string                  `yaml:"auth_url"`
		TokenURL        string                  `yaml:"token_url"`
		ClientID        string                  `yaml:"client_id"`
		ClientSecretEnv string                  `yaml:"client_secret_env"`
		AuthStyle       string                  `yaml:"auth_style"`
		Accounts        map[string]xYAMLAccount `yaml:"accounts"`
	}
	type oauthYAML struct {
		CallbackBaseURL string                   `yaml:"callback_base_url"`
		Providers       map[string]xYAMLProvider `yaml:"providers"`
	}

	defaultScopes := []string{"tweet.read", "tweet.write", "users.read", "offline.access"}
	acctMap := make(map[string]xYAMLAccount, len(sorted))
	mcpServers := make(map[string]string, len(sorted))

	for _, acct := range sorted {
		alias := strings.ToLower(strings.TrimSpace(acct.Alias))
		if !aliasPattern.MatchString(alias) {
			return RenderedAddon{}, oops.In(errDomain).With("alias", alias).Errorf(
				"invalid x account alias %q: must start with a letter or number and contain only letters, numbers, hyphens, or underscores (max 32 characters)",
				alias,
			)
		}
		if _, dup := acctMap[alias]; dup {
			return RenderedAddon{}, oops.In(errDomain).With("alias", alias).Errorf("duplicate x account alias %q", alias)
		}
		scopes := acct.Scopes
		if len(scopes) == 0 {
			scopes = defaultScopes
		}
		acctMap[alias] = xYAMLAccount{Scopes: scopes}
		mcpServers["x-"+alias] = "http://egress-proxy.aerial:4029/internal/oauth-mcp/x/@" + alias + "/mcp"
	}

	doc := oauthYAML{
		CallbackBaseURL: baseURL,
		Providers: map[string]xYAMLProvider{
			"x": {
				UpstreamURL:     "https://api.x.com/2/mcp",
				AuthType:        "oauth2",
				AuthURL:         "https://x.com/i/oauth2/authorize",
				TokenURL:        "https://api.x.com/2/oauth2/token",
				ClientID:        clientID,
				ClientSecretEnv: "X_OAUTH_CLIENT_SECRET",
				AuthStyle:       "basic",
				Accounts:        acctMap,
			},
		},
	}

	rawYAML, err := yaml.Marshal(doc)
	if err != nil {
		return RenderedAddon{}, oops.In(errDomain).Wrapf(err, "marshal x oauth config")
	}

	return RenderedAddon{
		Files: map[string]string{
			"services/egress-proxy/oauth.yaml": string(rawYAML),
		},
		SecretKeys:   []string{"X_OAUTH_CLIENT_SECRET"},
		MCPServers:   mcpServers,
		CallbackURLs: []string{baseURL + "/oauth/x/callback"},
	}, nil
}

// RenderHomeAssistantAddon renders the MCP server entry and required Infisical
// secret keys for Home Assistant (ha-mcp).
func RenderHomeAssistantAddon() RenderedAddon {
	return RenderedAddon{
		Files: map[string]string{},
		SecretKeys: []string{
			"HA_TOKEN",
			"HA_URL",
		},
		MCPServers: map[string]string{
			"ha": "http://ha-mcp.aerial:8080/mcp",
		},
	}
}

// RenderCloudflareAddon renders the static Bearer providers.cloudflare block
// in services/egress-proxy/oauth.yaml, required secret key, and MCP server entry.
func RenderCloudflareAddon() RenderedAddon {
	content := strings.Join([]string{
		"providers:",
		"  cloudflare:",
		"    upstream_url: https://mcp.cloudflare.com/mcp",
		"    auth_type: static",
		"    static_token_env: CLOUDFLARE_MCP_TOKEN",
		"",
	}, "\n")
	return RenderedAddon{
		Files: map[string]string{
			"services/egress-proxy/oauth.yaml": content,
		},
		SecretKeys: []string{"CLOUDFLARE_MCP_TOKEN"},
		MCPServers: map[string]string{
			"cloudflare": "http://egress-proxy.aerial:4029/internal/oauth-mcp/cloudflare/mcp",
		},
	}
}

// MergeOAuthYAML merges one or more rendered oauth.yaml fragments into an
// existing services/egress-proxy/oauth.yaml document, preserving existing
// top-level fields (alert_url, system_channel) and previously configured
// providers. It sets callback_base_url when unset, allows identical values,
// and returns an error if a fragment changes callback_base_url while another
// oauth2 provider is already configured.
func MergeOAuthYAML(existingYAML string, fragments ...string) (string, error) {
	merged := map[string]any{}
	if strings.TrimSpace(existingYAML) != "" {
		if err := yaml.Unmarshal([]byte(existingYAML), &merged); err != nil {
			return "", oops.In(errDomain).Wrapf(err, "unmarshal existing oauth.yaml")
		}
	}
	if merged == nil {
		merged = map[string]any{}
	}

	providers, ok := merged["providers"].(map[string]any)
	if !ok || providers == nil {
		providers = map[string]any{}
	}

	for _, frag := range fragments {
		if strings.TrimSpace(frag) == "" {
			continue
		}
		var doc map[string]any
		if err := yaml.Unmarshal([]byte(frag), &doc); err != nil {
			return "", oops.In(errDomain).Wrapf(err, "unmarshal oauth.yaml fragment")
		}
		fragProviders, hasFragProviders := doc["providers"].(map[string]any)
		if err := mergeCallbackBaseURL(merged, providers, fragProviders, doc["callback_base_url"]); err != nil {
			return "", err
		}
		if hasFragProviders {
			maps.Copy(providers, fragProviders)
		}
	}

	merged["providers"] = providers
	raw, err := yaml.Marshal(merged)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "marshal merged oauth.yaml")
	}
	return string(raw), nil
}

func mergeCallbackBaseURL(merged, providers, fragProviders map[string]any, rawCB any) error {
	cb, ok := rawCB.(string)
	if !ok {
		return nil
	}
	newCB := strings.TrimRight(strings.TrimSpace(cb), "/")
	if newCB == "" {
		return nil
	}
	existingCB := ""
	if prev, ok := merged["callback_base_url"].(string); ok {
		existingCB = strings.TrimRight(strings.TrimSpace(prev), "/")
	}
	if existingCB != "" && existingCB != newCB {
		if conflict := conflictingOAuth2Provider(providers, fragProviders); conflict != "" {
			return oops.In(errDomain).
				With("existing_callback_base_url", existingCB).
				With("new_callback_base_url", newCB).
				With("provider", conflict).
				Errorf("callback_base_url %q conflicts with existing %q used by oauth2 provider %q", newCB, existingCB, conflict)
		}
	}
	merged["callback_base_url"] = newCB
	return nil
}

func conflictingOAuth2Provider(providers, fragProviders map[string]any) string {
	for name, raw := range providers {
		if _, replacing := fragProviders[name]; replacing {
			continue
		}
		if p, ok := raw.(map[string]any); ok && p["auth_type"] == "oauth2" {
			return name
		}
	}
	return ""
}

// RenderTailscaleFunnelAddon renders the Flux Kustomization and required
// Infisical secret key for the opt-in userspace Tailscale Funnel addon.
func RenderTailscaleFunnelAddon(hostname string) (RenderedAddon, error) {
	h := strings.TrimSpace(hostname)
	if h == "" {
		h = defaultTailscaleFunnelHostname
	}
	if !hostnamePattern.MatchString(h) {
		return RenderedAddon{}, oops.In(errDomain).
			With("hostname", h).
			Errorf("invalid tailscale funnel hostname %q: must be a lowercase DNS label", h)
	}
	return RenderedAddon{
		Files: map[string]string{
			"k8s/addons/tailscale-funnel.yaml": renderFluxKustomizationWithSubstitute(
				"addon-tailscale-funnel",
				"./k8s/addons/tailscale-funnel",
				map[string]string{"TAILSCALE_FUNNEL_HOSTNAME": h},
			),
		},
		SecretKeys: []string{"TAILSCALE_AUTHKEY"},
		MCPServers: map[string]string{},
	}, nil
}

// RenderTwilioAddon renders the Flux Kustomization, services/prospera/prospera.yaml,
// required Infisical secret keys, and MCP server entry for the opt-in Twilio addon.
func RenderTwilioAddon(cfg TwilioAddonConfig) (RenderedAddon, error) {
	accountSID := strings.TrimSpace(cfg.AccountSID)
	if accountSID == "" {
		return RenderedAddon{}, oops.In(errDomain).New("twilio_account_sid is required")
	}
	fromNumber := strings.TrimSpace(cfg.FromNumber)
	if !e164Pattern.MatchString(fromNumber) {
		return RenderedAddon{}, oops.In(errDomain).
			With("twilio_from_number", cfg.FromNumber).
			New("twilio_from_number must be a valid E.164 phone number")
	}
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.PublicWebhookBaseURL), "/")
	u, err := url.Parse(baseURL)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return RenderedAddon{}, oops.In(errDomain).
			With("public_webhook_base_url", cfg.PublicWebhookBaseURL).
			New("public_webhook_base_url must be a valid https URL")
	}

	defaultChannel := strings.TrimSpace(cfg.DefaultDiscordChannel)
	if defaultChannel == "" {
		defaultChannel = "general"
	}

	var allowlist []string
	for _, entry := range cfg.SMSReplyAllowlist {
		if trimmed := strings.TrimSpace(entry); trimmed != "" {
			allowlist = append(allowlist, trimmed)
		}
	}

	type prosperaYAML struct {
		Port                  string   `yaml:"port"`
		EriURL                string   `yaml:"eri_url"`
		GoogleMCPURL          string   `yaml:"google_mcp_url"`
		CovenURL              string   `yaml:"coven_url"`
		WhisperURL            string   `yaml:"whisper_url"`
		DefaultDiscordChannel string   `yaml:"default_discord_channel"`
		SMSReplyAllowlist     []string `yaml:"sms_reply_allowlist,omitempty"`
		PublicWebhookBaseURL  string   `yaml:"public_webhook_base_url"`
		GeminiLiveModel       string   `yaml:"gemini_live_model"`
		GeminiFallbackModel   string   `yaml:"gemini_fallback_model"`
		GeminiVoiceName       string   `yaml:"gemini_voice_name"`
		CallbackWindowMinutes int      `yaml:"callback_window_minutes"`
		MaxConcurrentCalls    int      `yaml:"max_concurrent_calls"`
		TwilioAccountSID      string   `yaml:"twilio_account_sid"`
		TwilioFromNumber      string   `yaml:"twilio_from_number"`
	}

	doc := prosperaYAML{
		Port:                  "8080",
		EriURL:                "http://eri.aerial",
		GoogleMCPURL:          "http://google-mcp.aerial/mcp",
		CovenURL:              "http://coven.aerial",
		WhisperURL:            "http://senses.aerial",
		DefaultDiscordChannel: defaultChannel,
		SMSReplyAllowlist:     allowlist,
		PublicWebhookBaseURL:  baseURL,
		GeminiLiveModel:       "gemini-3.8-live",
		GeminiFallbackModel:   "gemini-3.1-flash-live-preview",
		GeminiVoiceName:       "Kore",
		CallbackWindowMinutes: 10080,
		MaxConcurrentCalls:    2,
		TwilioAccountSID:      accountSID,
		TwilioFromNumber:      fromNumber,
	}

	rawYAML, err := yaml.Marshal(doc)
	if err != nil {
		return RenderedAddon{}, oops.In(errDomain).Wrapf(err, "marshal prospera config")
	}

	substitute := map[string]string{}
	if v := strings.TrimSpace(cfg.ConfigRepoURL); v != "" {
		substitute["AERIAL_CONFIG_REPO_URL"] = v
	}
	if v := strings.TrimSpace(cfg.GitHubAppID); v != "" {
		substitute["GITHUB_APP_ID"] = v
	}
	if v := strings.TrimSpace(cfg.GitHubInstallationID); v != "" {
		substitute["GITHUB_APP_INSTALLATION_ID"] = v
	}

	return RenderedAddon{
		Files: map[string]string{
			"k8s/addons/prospera.yaml": renderFluxKustomizationWithPostBuild(
				"addon-prospera",
				"./k8s/addons/prospera",
				[]string{"aerial-core-pin", "aerial-image-tags"},
				substitute,
			),
			"services/prospera/prospera.yaml": string(rawYAML),
		},
		SecretKeys: []string{"GEMINI_HARNESS_API_KEY", "TWILIO_AUTH_TOKEN"},
		MCPServers: map[string]string{
			"prospera": "http://prospera.aerial:8080/mcp",
		},
	}, nil
}

func renderFluxKustomization(name, path string) string {
	return renderFluxKustomizationWithPostBuild(name, path, nil, nil)
}

func renderFluxKustomizationWithSubstitute(name, path string, substitute map[string]string) string {
	return renderFluxKustomizationWithPostBuild(name, path, nil, substitute)
}

func renderFluxKustomizationWithPostBuild(name, path string, substituteFromConfigMaps []string, substitute map[string]string) string {
	lines := []string{
		"apiVersion: kustomize.toolkit.fluxcd.io/v1",
		"kind: Kustomization",
		"metadata:",
		"  name: " + name,
		"  namespace: flux-system",
		"spec:",
		"  interval: 5m",
		"  path: " + path,
		"  prune: true",
		"  sourceRef:",
		"    kind: GitRepository",
		"    name: aerial",
	}
	if len(substituteFromConfigMaps) > 0 || len(substitute) > 0 {
		lines = append(lines, "  postBuild:")
		if len(substituteFromConfigMaps) > 0 {
			lines = append(lines, "    substituteFrom:")
			for _, cm := range substituteFromConfigMaps {
				lines = append(lines,
					"      - kind: ConfigMap",
					"        name: "+cm,
					"        optional: true",
				)
			}
		}
		if len(substitute) > 0 {
			keys := make([]string, 0, len(substitute))
			for k := range substitute {
				keys = append(keys, k)
			}
			slices.Sort(keys)
			lines = append(lines, "    substitute:")
			for _, k := range keys {
				lines = append(lines, "      "+k+": "+strconv.Quote(substitute[k]))
			}
		}
	}
	lines = append(lines, "")
	return strings.Join(lines, "\n")
}

func envUpper(alias string) string {
	return strings.ToUpper(strings.ReplaceAll(alias, "-", "_"))
}

// MergeKustomizationResources idempotently inserts any missing resource paths
// into the top-level resources: list of a k8s/kustomization.yaml document while
// preserving existing comments, ordering, and sibling blocks.
func MergeKustomizationResources(existingYAML string, resourcePaths []string) (string, bool, error) {
	cleaned := make([]string, 0, len(resourcePaths))
	for _, raw := range resourcePaths {
		p := strings.TrimSpace(raw)
		if p != "" && !slices.Contains(cleaned, p) {
			cleaned = append(cleaned, p)
		}
	}
	if len(cleaned) == 0 {
		return existingYAML, false, nil
	}

	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(existingYAML), &doc); err != nil {
		return "", false, oops.In(errDomain).Wrapf(err, "unmarshal kustomization.yaml")
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return "", false, oops.In(errDomain).New("kustomization.yaml must be a YAML mapping")
	}

	root := doc.Content[0]
	resourcesNode, err := findOrCreateResourcesNode(root)
	if err != nil {
		return "", false, err
	}

	existing := make(map[string]struct{}, len(resourcesNode.Content))
	for _, item := range resourcesNode.Content {
		if item.Kind == yaml.ScalarNode {
			existing[strings.TrimSpace(item.Value)] = struct{}{}
		}
	}

	changed := false
	for _, p := range cleaned {
		if _, ok := existing[p]; ok {
			continue
		}
		resourcesNode.Content = append(resourcesNode.Content, &yaml.Node{
			Kind:  yaml.ScalarNode,
			Tag:   "!!str",
			Value: p,
		})
		existing[p] = struct{}{}
		changed = true
	}
	if !changed {
		return existingYAML, false, nil
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return "", false, oops.In(errDomain).Wrapf(err, "marshal kustomization.yaml")
	}
	if err := enc.Close(); err != nil {
		return "", false, oops.In(errDomain).Wrapf(err, "close kustomization.yaml encoder")
	}
	return buf.String(), true, nil
}

func findOrCreateResourcesNode(root *yaml.Node) (*yaml.Node, error) {
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Kind == yaml.ScalarNode && root.Content[i].Value == "resources" {
			if root.Content[i+1].Kind != yaml.SequenceNode {
				return nil, oops.In(errDomain).New("kustomization.yaml resources must be a YAML sequence")
			}
			return root.Content[i+1], nil
		}
	}
	keyNode := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "resources"}
	resourcesNode := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	root.Content = append(root.Content, keyNode, resourcesNode)
	return resourcesNode, nil
}
