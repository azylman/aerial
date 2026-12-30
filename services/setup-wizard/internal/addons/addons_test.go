package addons_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/azylman/aerial/services/setup-wizard/internal/addons"
)

func TestRenderGoogleAddon(t *testing.T) {
	t.Parallel()

	got, err := addons.RenderGoogleAddon("  google-client-123  ", "")
	require.NoError(t, err)
	assert.Contains(t, got.Files["k8s/addons/google-mcp.yaml"], "path: ./k8s/addons/google-mcp")
	assert.Equal(t, []string{"GOOGLE_OAUTH_CLIENT_SECRET"}, got.SecretKeys)
	assert.Equal(t, map[string]string{"google": "http://google-mcp.aerial:8000/mcp"}, got.MCPServers)
	assert.Equal(t, []addons.ConfigMapGeneratorEntry{
		{
			Name:                  "google-mcp-config",
			Namespace:             "default",
			DisableNameSuffixHash: true,
			Literals:              []string{"GOOGLE_OAUTH_CLIENT_ID=google-client-123"},
		},
	}, got.ConfigMapGenerators)

	empty, err := addons.RenderGoogleAddon("   ", "")
	require.NoError(t, err)
	assert.Equal(t, []string{"GOOGLE_OAUTH_CLIENT_SECRET"}, empty.SecretKeys)
	assert.Empty(t, empty.ConfigMapGenerators)

	var fluxDoc struct {
		Metadata struct {
			Annotations map[string]string `yaml:"annotations"`
		} `yaml:"metadata"`
		Spec struct {
			DependsOn []struct {
				Name string `yaml:"name"`
			} `yaml:"dependsOn"`
			PostBuild struct {
				SubstituteFrom []struct {
					Kind     string `yaml:"kind"`
					Name     string `yaml:"name"`
					Optional bool   `yaml:"optional"`
				} `yaml:"substituteFrom"`
				Substitute map[string]string `yaml:"substitute"`
			} `yaml:"postBuild"`
		} `yaml:"spec"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(got.Files["k8s/addons/google-mcp.yaml"]), &fluxDoc))
	assert.Equal(t, "disabled", fluxDoc.Metadata.Annotations["kustomize.toolkit.fluxcd.io/substitute"])
	require.Len(t, fluxDoc.Spec.DependsOn, 1)
	assert.Equal(t, "aerial-infra", fluxDoc.Spec.DependsOn[0].Name)
	require.Len(t, fluxDoc.Spec.PostBuild.SubstituteFrom, 2)
	assert.Equal(t, "ConfigMap", fluxDoc.Spec.PostBuild.SubstituteFrom[0].Kind)
	assert.Equal(t, "aerial-core-pin", fluxDoc.Spec.PostBuild.SubstituteFrom[0].Name)
	assert.True(t, fluxDoc.Spec.PostBuild.SubstituteFrom[0].Optional)
	assert.Equal(t, "ConfigMap", fluxDoc.Spec.PostBuild.SubstituteFrom[1].Kind)
	assert.Equal(t, "aerial-image-tags", fluxDoc.Spec.PostBuild.SubstituteFrom[1].Name)
	assert.True(t, fluxDoc.Spec.PostBuild.SubstituteFrom[1].Optional)
	assert.Equal(t, map[string]string{"AERIAL_POSTBUILD_ENVSUBST": "1"}, fluxDoc.Spec.PostBuild.Substitute)
}

func TestRenderGoogleAddon_CallbackBaseURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		callbackBaseURL string
		wantRedirectURI string
	}{
		{
			name:            "tailscale funnel https origin",
			callbackBaseURL: "https://aerial.tailnet.ts.net",
			wantRedirectURI: "https://aerial.tailnet.ts.net/oauth2callback",
		},
		{
			name:            "trims trailing slashes and whitespace",
			callbackBaseURL: "  https://aerial.tailnet.ts.net///  ",
			wantRedirectURI: "https://aerial.tailnet.ts.net/oauth2callback",
		},
		{
			name:            "local http origin",
			callbackBaseURL: "http://localhost:30090",
			wantRedirectURI: "http://localhost:30090/oauth2callback",
		},
		{
			name:            "empty leaves substitute nil",
			callbackBaseURL: "   ",
			wantRedirectURI: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := addons.RenderGoogleAddon("cid", tc.callbackBaseURL)
			require.NoError(t, err)

			var fluxDoc struct {
				Spec struct {
					PostBuild struct {
						Substitute map[string]string `yaml:"substitute"`
					} `yaml:"postBuild"`
				} `yaml:"spec"`
			}
			require.NoError(t, yaml.Unmarshal([]byte(got.Files["k8s/addons/google-mcp.yaml"]), &fluxDoc))
			if tc.wantRedirectURI == "" {
				assert.Equal(t, map[string]string{"AERIAL_POSTBUILD_ENVSUBST": "1"}, fluxDoc.Spec.PostBuild.Substitute)
				return
			}
			assert.Equal(t, tc.wantRedirectURI, fluxDoc.Spec.PostBuild.Substitute["GOOGLE_OAUTH_REDIRECT_URI"])
		})
	}
}

func TestRenderGoogleAddon_InvalidCallbackBaseURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		callbackBaseURL string
	}{
		{name: "ftp scheme", callbackBaseURL: "ftp://aerial.tailnet.ts.net"},
		{name: "missing host https", callbackBaseURL: "https://"},
		{name: "missing host http", callbackBaseURL: "http://"},
		{name: "relative path", callbackBaseURL: "/oauth2callback"},
		{name: "bare hostname", callbackBaseURL: "aerial.tailnet.ts.net"},
		{name: "malformed url", callbackBaseURL: "://bad"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := addons.RenderGoogleAddon("cid", tc.callbackBaseURL)
			require.Error(t, err)
			assert.ErrorContains(t, err, "callback_base_url must be a valid http or https URL")
		})
	}
}

func TestRenderBlueskyAddon_MultiAccount(t *testing.T) {
	t.Parallel()

	got, err := addons.RenderBlueskyAddon([]addons.BlueskyAccount{
		{Alias: "work-bot", Handle: "work.bsky.social", RequireApprovalOnWrites: true},
		{Alias: "personal", Handle: "me.bsky.social", RequireApprovalOnWrites: false},
	})
	require.NoError(t, err)
	assert.Contains(t, got.Files["k8s/addons/bsky-mcp.yaml"], "path: ./k8s/addons/bsky-mcp")
	var bskyFlux struct {
		Metadata struct {
			Annotations map[string]string `yaml:"annotations"`
		} `yaml:"metadata"`
		Spec struct {
			DependsOn []struct {
				Name string `yaml:"name"`
			} `yaml:"dependsOn"`
			PostBuild struct {
				SubstituteFrom []struct {
					Kind     string `yaml:"kind"`
					Name     string `yaml:"name"`
					Optional bool   `yaml:"optional"`
				} `yaml:"substituteFrom"`
				Substitute map[string]string `yaml:"substitute"`
			} `yaml:"postBuild"`
		} `yaml:"spec"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(got.Files["k8s/addons/bsky-mcp.yaml"]), &bskyFlux))
	assert.Equal(t, "disabled", bskyFlux.Metadata.Annotations["kustomize.toolkit.fluxcd.io/substitute"])
	require.Len(t, bskyFlux.Spec.DependsOn, 1)
	assert.Equal(t, "aerial-infra", bskyFlux.Spec.DependsOn[0].Name)
	require.Len(t, bskyFlux.Spec.PostBuild.SubstituteFrom, 2)
	assert.Equal(t, "aerial-core-pin", bskyFlux.Spec.PostBuild.SubstituteFrom[0].Name)
	assert.True(t, bskyFlux.Spec.PostBuild.SubstituteFrom[0].Optional)
	assert.Equal(t, "aerial-image-tags", bskyFlux.Spec.PostBuild.SubstituteFrom[1].Name)
	assert.True(t, bskyFlux.Spec.PostBuild.SubstituteFrom[1].Optional)
	assert.Equal(t, map[string]string{"AERIAL_POSTBUILD_ENVSUBST": "1"}, bskyFlux.Spec.PostBuild.Substitute)
	assert.Equal(t, []string{
		"BSKY_PERSONAL_APP_PASSWORD",
		"BSKY_WORK_BOT_APP_PASSWORD",
	}, got.SecretKeys)
	assert.Equal(t, map[string]string{
		"bsky-personal": "http://bsky-mcp.aerial:8080/mcp/personal",
		"bsky-work-bot": "http://bsky-mcp.aerial:8080/mcp/work-bot",
	}, got.MCPServers)

	var parsed struct {
		Accounts map[string]struct {
			Handle      string `yaml:"handle"`
			Alias       string `yaml:"alias"`
			PasswordEnv string `yaml:"password_env"`
		} `yaml:"accounts"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(got.Files["services/bsky-mcp/config.yaml"]), &parsed))
	assert.Equal(t, "me.bsky.social", parsed.Accounts["personal"].Handle)
	assert.Equal(t, "personal", parsed.Accounts["personal"].Alias)
	assert.Equal(t, "BSKY_PERSONAL_APP_PASSWORD", parsed.Accounts["personal"].PasswordEnv)
	assert.Equal(t, "work.bsky.social", parsed.Accounts["work-bot"].Handle)
	assert.Equal(t, "work-bot", parsed.Accounts["work-bot"].Alias)
	assert.Equal(t, "BSKY_WORK_BOT_APP_PASSWORD", parsed.Accounts["work-bot"].PasswordEnv)

	assert.Equal(t, []string{
		"bsky_accept_convo",
		"bsky_create_post",
		"bsky_delete_post",
		"bsky_send_dm",
		"bsky_upload_blob",
	}, got.RequireApprovalTools["bsky-work-bot"])
	assert.NotContains(t, got.RequireApprovalTools, "bsky-personal")
	assert.Equal(t, []addons.ConfigMapGeneratorEntry{
		{
			Name:                  "bsky-mcp-config",
			Namespace:             "default",
			DisableNameSuffixHash: true,
			Files:                 []string{"config.yaml=../services/bsky-mcp/config.yaml"},
		},
	}, got.ConfigMapGenerators)
}

func TestRenderBlueskyAddon_NormalizesMixedCaseAlias(t *testing.T) {
	t.Parallel()

	got, err := addons.RenderBlueskyAddon([]addons.BlueskyAccount{
		{Alias: "  AerialAgent ", Handle: "aerial.bsky.social", RequireApprovalOnWrites: true},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"BSKY_AERIALAGENT_APP_PASSWORD"}, got.SecretKeys)
	assert.Equal(t, map[string]string{
		"bsky-aerialagent": "http://bsky-mcp.aerial:8080/mcp/aerialagent",
	}, got.MCPServers)
	assert.Contains(t, got.RequireApprovalTools, "bsky-aerialagent")

	var parsed struct {
		Accounts map[string]struct {
			Handle      string `yaml:"handle"`
			Alias       string `yaml:"alias"`
			PasswordEnv string `yaml:"password_env"`
		} `yaml:"accounts"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(got.Files["services/bsky-mcp/config.yaml"]), &parsed))
	require.Contains(t, parsed.Accounts, "aerialagent")
	assert.Equal(t, "aerialagent", parsed.Accounts["aerialagent"].Alias)
	assert.Equal(t, "BSKY_AERIALAGENT_APP_PASSWORD", parsed.Accounts["aerialagent"].PasswordEnv)
}

func TestRenderBlueskyAddon_ValidationErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		accounts []addons.BlueskyAccount
	}{
		{name: "empty accounts", accounts: nil},
		{name: "invalid alias", accounts: []addons.BlueskyAccount{{Alias: "Bad Alias", Handle: "a.bsky.social"}}},
		{
			name: "duplicate alias",
			accounts: []addons.BlueskyAccount{
				{Alias: "main", Handle: "a.bsky.social"},
				{Alias: "main", Handle: "b.bsky.social"},
			},
		},
		{
			name: "case-insensitive duplicate alias",
			accounts: []addons.BlueskyAccount{
				{Alias: "Aerial", Handle: "a.bsky.social"},
				{Alias: "aerial", Handle: "b.bsky.social"},
			},
		},
		{name: "missing handle", accounts: []addons.BlueskyAccount{{Alias: "main", Handle: ""}}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := addons.RenderBlueskyAddon(tc.accounts)
			assert.Error(t, err)
		})
	}

	_, err := addons.RenderBlueskyAddon([]addons.BlueskyAccount{{Alias: "Bad Alias!", Handle: "a.bsky.social"}})
	require.Error(t, err)
	assert.ErrorContains(t, err, "must start with a letter or number and contain only letters, numbers, hyphens, or underscores (max 32 characters)")
}

func TestRenderXAddon_MultiAccount(t *testing.T) {
	t.Parallel()

	got, err := addons.RenderXAddon(addons.XAddonConfig{
		ClientID:        "x-client-123",
		CallbackBaseURL: "https://oauth.example.com/",
		Accounts: []addons.XAccount{
			{Alias: "bot", Scopes: []string{"tweet.read", "tweet.write"}},
			{Alias: "primary"},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"X_OAUTH_CLIENT_SECRET"}, got.SecretKeys)
	assert.Equal(t, []string{"https://oauth.example.com/oauth/x/callback"}, got.CallbackURLs)
	assert.Equal(t, map[string]string{
		"x-bot":     "http://egress-proxy.aerial:4029/internal/oauth-mcp/x/@bot/mcp",
		"x-primary": "http://egress-proxy.aerial:4029/internal/oauth-mcp/x/@primary/mcp",
	}, got.MCPServers)

	var parsed struct {
		CallbackBaseURL string `yaml:"callback_base_url"`
		Providers       map[string]struct {
			UpstreamURL     string `yaml:"upstream_url"`
			AuthType        string `yaml:"auth_type"`
			ClientID        string `yaml:"client_id"`
			ClientSecretEnv string `yaml:"client_secret_env"`
			Accounts        map[string]struct {
				Scopes []string `yaml:"scopes"`
			} `yaml:"accounts"`
		} `yaml:"providers"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(got.Files["services/egress-proxy/oauth.yaml"]), &parsed))
	assert.Equal(t, "https://oauth.example.com", parsed.CallbackBaseURL)
	require.Contains(t, parsed.Providers, "x")
	assert.Equal(t, "https://api.x.com", parsed.Providers["x"].UpstreamURL)
	assert.Equal(t, "oauth2", parsed.Providers["x"].AuthType)
	assert.Equal(t, "x-client-123", parsed.Providers["x"].ClientID)
	assert.Equal(t, []string{"tweet.read", "tweet.write"}, parsed.Providers["x"].Accounts["bot"].Scopes)
	assert.NotEmpty(t, parsed.Providers["x"].Accounts["primary"].Scopes)
}

func TestRenderXAddon_NormalizesMixedCaseAlias(t *testing.T) {
	t.Parallel()

	got, err := addons.RenderXAddon(addons.XAddonConfig{
		ClientID:        "x-client-123",
		CallbackBaseURL: "https://oauth.example.com",
		Accounts: []addons.XAccount{
			{Alias: " AerialAgent "},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, map[string]string{
		"x-aerialagent": "http://egress-proxy.aerial:4029/internal/oauth-mcp/x/@aerialagent/mcp",
	}, got.MCPServers)

	var parsed struct {
		Providers map[string]struct {
			Accounts map[string]struct {
				Scopes []string `yaml:"scopes"`
			} `yaml:"accounts"`
		} `yaml:"providers"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(got.Files["services/egress-proxy/oauth.yaml"]), &parsed))
	require.Contains(t, parsed.Providers["x"].Accounts, "aerialagent")
}

func TestRenderXAddon_ValidationErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		cfg  addons.XAddonConfig
	}{
		{
			name: "missing client id",
			cfg:  addons.XAddonConfig{CallbackBaseURL: "https://oauth.example.com", Accounts: []addons.XAccount{{Alias: "main"}}},
		},
		{
			name: "invalid callback url scheme ftp",
			cfg:  addons.XAddonConfig{ClientID: "cid", CallbackBaseURL: "ftp://bad", Accounts: []addons.XAccount{{Alias: "main"}}},
		},
		{
			name: "http callback url rejected",
			cfg:  addons.XAddonConfig{ClientID: "cid", CallbackBaseURL: "http://aerial.lan", Accounts: []addons.XAccount{{Alias: "main"}}},
		},
		{
			name: "empty accounts",
			cfg:  addons.XAddonConfig{ClientID: "cid", CallbackBaseURL: "https://oauth.example.com"},
		},
		{
			name: "invalid alias",
			cfg:  addons.XAddonConfig{ClientID: "cid", CallbackBaseURL: "https://oauth.example.com", Accounts: []addons.XAccount{{Alias: "BAD!"}}},
		},
		{
			name: "duplicate alias",
			cfg: addons.XAddonConfig{
				ClientID:        "cid",
				CallbackBaseURL: "https://oauth.example.com",
				Accounts:        []addons.XAccount{{Alias: "main"}, {Alias: "main"}},
			},
		},
		{
			name: "case-insensitive duplicate alias",
			cfg: addons.XAddonConfig{
				ClientID:        "cid",
				CallbackBaseURL: "https://oauth.example.com",
				Accounts:        []addons.XAccount{{Alias: "Aerial"}, {Alias: "aerial"}},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := addons.RenderXAddon(tc.cfg)
			assert.Error(t, err)
		})
	}

	_, err := addons.RenderXAddon(addons.XAddonConfig{
		ClientID:        "cid",
		CallbackBaseURL: "https://oauth.example.com",
		Accounts:        []addons.XAccount{{Alias: "BAD!"}},
	})
	require.Error(t, err)
	assert.ErrorContains(t, err, "must start with a letter or number and contain only letters, numbers, hyphens, or underscores (max 32 characters)")
}

func TestRenderHomeAssistantAddon(t *testing.T) {
	t.Parallel()

	got := addons.RenderHomeAssistantAddon()
	assert.Empty(t, got.Files)
	assert.Equal(t, []string{"HA_TOKEN"}, got.SecretKeys)
	assert.Equal(t, map[string]string{"ha-mcp": "${HA_TOKEN}"}, got.MCPServers)
}

func TestRenderCloudflareAddon(t *testing.T) {
	t.Parallel()

	got := addons.RenderCloudflareAddon()
	assert.Contains(t, got.Files["services/egress-proxy/oauth.yaml"], "static_token_env: CLOUDFLARE_MCP_TOKEN")
	assert.Equal(t, []string{"CLOUDFLARE_MCP_TOKEN"}, got.SecretKeys)
	assert.Equal(t, map[string]string{"cloudflare": "http://egress-proxy.aerial:4029/internal/oauth-mcp/cloudflare/"}, got.MCPServers)
}

func TestMergeOAuthYAML_PreservesExistingAndMergesXAndCloudflare(t *testing.T) {
	t.Parallel()

	existing := "alert_url: http://eri.aerial:8080/discord/message\nsystem_channel: '#ops'\nproviders:\n  custom:\n    upstream_url: https://custom.example.com/mcp\n    auth_type: static\n    static_token_env: CUSTOM_TOKEN\n"
	xRendered, err := addons.RenderXAddon(addons.XAddonConfig{
		ClientID:        "x-cid",
		CallbackBaseURL: "https://oauth.example.com",
		Accounts:        []addons.XAccount{{Alias: "primary"}},
	})
	require.NoError(t, err)
	cfRendered := addons.RenderCloudflareAddon()

	merged, err := addons.MergeOAuthYAML(
		existing,
		xRendered.Files["services/egress-proxy/oauth.yaml"],
		cfRendered.Files["services/egress-proxy/oauth.yaml"],
	)
	require.NoError(t, err)

	var parsed struct {
		CallbackBaseURL string         `yaml:"callback_base_url"`
		AlertURL        string         `yaml:"alert_url"`
		SystemChannel   string         `yaml:"system_channel"`
		Providers       map[string]any `yaml:"providers"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(merged), &parsed))
	assert.Equal(t, "https://oauth.example.com", parsed.CallbackBaseURL)
	assert.Equal(t, "http://eri.aerial:8080/discord/message", parsed.AlertURL)
	assert.Equal(t, "#ops", parsed.SystemChannel)
	assert.Contains(t, parsed.Providers, "custom")
	assert.Contains(t, parsed.Providers, "x")
	assert.Contains(t, parsed.Providers, "cloudflare")

	nullMerged, err := addons.MergeOAuthYAML("---\n", cfRendered.Files["services/egress-proxy/oauth.yaml"])
	require.NoError(t, err)
	assert.Contains(t, nullMerged, "CLOUDFLARE_MCP_TOKEN")

	_, err = addons.MergeOAuthYAML(":::bad yaml")
	assert.Error(t, err)
	_, err = addons.MergeOAuthYAML("", ":::bad fragment")
	assert.Error(t, err)
}

func TestMergeOAuthYAML_CallbackBaseURLConflict(t *testing.T) {
	t.Parallel()

	existing := strings.Join([]string{
		"callback_base_url: https://existing.example.com",
		"providers:",
		"  github:",
		"    upstream_url: https://api.github.com/mcp",
		"    auth_type: oauth2",
		"",
	}, "\n")

	xSame, err := addons.RenderXAddon(addons.XAddonConfig{
		ClientID:        "x-cid",
		CallbackBaseURL: "https://existing.example.com/",
		Accounts:        []addons.XAccount{{Alias: "primary"}},
	})
	require.NoError(t, err)
	merged, err := addons.MergeOAuthYAML(existing, xSame.Files["services/egress-proxy/oauth.yaml"])
	require.NoError(t, err)
	assert.Contains(t, merged, "callback_base_url: https://existing.example.com")

	xConflict, err := addons.RenderXAddon(addons.XAddonConfig{
		ClientID:        "x-cid",
		CallbackBaseURL: "https://different.example.com",
		Accounts:        []addons.XAccount{{Alias: "primary"}},
	})
	require.NoError(t, err)
	_, err = addons.MergeOAuthYAML(existing, xConflict.Files["services/egress-proxy/oauth.yaml"])
	assert.ErrorContains(t, err, "conflicts with existing")

	staticExisting := strings.Join([]string{
		"callback_base_url: https://existing.example.com",
		"providers:",
		"  cloudflare:",
		"    upstream_url: https://mcp.cloudflare.com/mcp",
		"    auth_type: static",
		"",
	}, "\n")
	mergedStatic, err := addons.MergeOAuthYAML(staticExisting, xConflict.Files["services/egress-proxy/oauth.yaml"])
	require.NoError(t, err)
	assert.Contains(t, mergedStatic, "callback_base_url: https://different.example.com")

	mergedBlank, err := addons.MergeOAuthYAML(staticExisting, "callback_base_url: \"   \"\n")
	require.NoError(t, err)
	assert.Contains(t, mergedBlank, "callback_base_url: https://existing.example.com")
	resetMap, err := addons.MergeOAuthYAML("providers: not-a-map\n")
	require.NoError(t, err)
	assert.Contains(t, resetMap, "providers: {}")
}

func TestRenderTailscaleFunnelAddon_ValidHostnames(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		hostname     string
		wantHostname string
	}{
		{name: "empty defaults to aerial-edge", hostname: "", wantHostname: "aerial-edge"},
		{name: "whitespace defaults to aerial-edge", hostname: "   ", wantHostname: "aerial-edge"},
		{name: "custom lowercase dns label", hostname: "my-aerial-01", wantHostname: "my-aerial-01"},
		{name: "single char label", hostname: "a", wantHostname: "a"},
		{name: "all-digit label stays string", hostname: "123", wantHostname: "123"},
		{name: "yaml boolean label stays string", hostname: "true", wantHostname: "true"},
		{name: "yaml null label stays string", hostname: "null", wantHostname: "null"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := addons.RenderTailscaleFunnelAddon(tc.hostname)
			require.NoError(t, err)
			assert.Equal(t, []string{"TAILSCALE_AUTHKEY"}, got.SecretKeys)
			assert.Empty(t, got.MCPServers)

			manifest, ok := got.Files["k8s/addons/tailscale-funnel.yaml"]
			require.True(t, ok)

			var parsed struct {
				Metadata struct {
					Name        string            `yaml:"name"`
					Annotations map[string]string `yaml:"annotations"`
				} `yaml:"metadata"`
				Spec struct {
					DependsOn []struct {
						Name string `yaml:"name"`
					} `yaml:"dependsOn"`
					Path      string `yaml:"path"`
					PostBuild struct {
						Substitute    map[string]string `yaml:"substitute"`
						SubstituteAny map[string]any    `yaml:"-"`
					} `yaml:"postBuild"`
				} `yaml:"spec"`
			}
			require.NoError(t, yaml.Unmarshal([]byte(manifest), &parsed))
			assert.Equal(t, "addon-tailscale-funnel", parsed.Metadata.Name)
			assert.Equal(t, "disabled", parsed.Metadata.Annotations["kustomize.toolkit.fluxcd.io/substitute"])
			require.Len(t, parsed.Spec.DependsOn, 2)
			assert.Equal(t, "aerial-infra", parsed.Spec.DependsOn[0].Name)
			assert.Equal(t, "aerial-core", parsed.Spec.DependsOn[1].Name)
			assert.Equal(t, "./k8s/addons/tailscale-funnel", parsed.Spec.Path)
			assert.Equal(t, tc.wantHostname, parsed.Spec.PostBuild.Substitute["TAILSCALE_FUNNEL_HOSTNAME"])

			var rawDoc struct {
				Spec struct {
					PostBuild struct {
						Substitute map[string]any `yaml:"substitute"`
					} `yaml:"postBuild"`
				} `yaml:"spec"`
			}
			require.NoError(t, yaml.Unmarshal([]byte(manifest), &rawDoc))
			assert.IsType(t, "", rawDoc.Spec.PostBuild.Substitute["TAILSCALE_FUNNEL_HOSTNAME"])
			assert.Equal(t, tc.wantHostname, rawDoc.Spec.PostBuild.Substitute["TAILSCALE_FUNNEL_HOSTNAME"])
		})
	}
}

func TestRenderTailscaleFunnelAddon_InvalidHostnames(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		hostname string
	}{
		{name: "uppercase letters", hostname: "Aerial-Edge"},
		{name: "leading hyphen", hostname: "-aerial"},
		{name: "trailing hyphen", hostname: "aerial-"},
		{name: "contains underscore", hostname: "aerial_edge"},
		{name: "contains dot", hostname: "aerial.edge"},
		{name: "exceeds 63 chars", hostname: strings.Repeat("a", 64)},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := addons.RenderTailscaleFunnelAddon(tc.hostname)
			assert.Error(t, err)
		})
	}
}

func TestRenderCloudflaredAddon_ValidHostnames(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		hostname     string
		wantHostname string
	}{
		{name: "simple fqdn", hostname: "webhooks.example.com", wantHostname: "webhooks.example.com"},
		{name: "two-label domain", hostname: "example.com", wantHostname: "example.com"},
		{name: "trims surrounding whitespace", hostname: "  hooks-01.aerial.example.org  ", wantHostname: "hooks-01.aerial.example.org"},
		{name: "single-char labels", hostname: "a.b", wantHostname: "a.b"},
		{name: "all-digit labels stay string", hostname: "123.456", wantHostname: "123.456"},
		{name: "yaml boolean label stays string", hostname: "true.false", wantHostname: "true.false"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			got, err := addons.RenderCloudflaredAddon(tc.hostname)
			require.NoError(t, err)
			assert.Equal(t, []string{"CLOUDFLARED_TUNNEL_TOKEN"}, got.SecretKeys)
			assert.Empty(t, got.MCPServers)

			manifest, ok := got.Files["k8s/addons/cloudflared.yaml"]
			require.True(t, ok)

			var parsed struct {
				Metadata struct {
					Name        string            `yaml:"name"`
					Annotations map[string]string `yaml:"annotations"`
				} `yaml:"metadata"`
				Spec struct {
					DependsOn []struct {
						Name string `yaml:"name"`
					} `yaml:"dependsOn"`
					Path      string `yaml:"path"`
					PostBuild struct {
						Substitute map[string]any `yaml:"substitute"`
					} `yaml:"postBuild"`
				} `yaml:"spec"`
			}
			require.NoError(t, yaml.Unmarshal([]byte(manifest), &parsed))
			assert.Equal(t, "addon-cloudflared", parsed.Metadata.Name)
			assert.Equal(t, "disabled", parsed.Metadata.Annotations["kustomize.toolkit.fluxcd.io/substitute"])
			require.Len(t, parsed.Spec.DependsOn, 2)
			assert.Equal(t, "aerial-infra", parsed.Spec.DependsOn[0].Name)
			assert.Equal(t, "aerial-core", parsed.Spec.DependsOn[1].Name)
			assert.Equal(t, "./k8s/addons/cloudflared", parsed.Spec.Path)
			assert.IsType(t, "", parsed.Spec.PostBuild.Substitute["CLOUDFLARED_HOSTNAME"])
			assert.Equal(t, tc.wantHostname, parsed.Spec.PostBuild.Substitute["CLOUDFLARED_HOSTNAME"])
		})
	}
}

func TestRenderCloudflaredAddon_InvalidHostnames(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		hostname string
	}{
		{name: "empty", hostname: ""},
		{name: "whitespace only", hostname: "   "},
		{name: "bare label without dot", hostname: "webhooks"},
		{name: "https scheme", hostname: "https://webhooks.example.com"},
		{name: "http scheme", hostname: "http://webhooks.example.com"},
		{name: "contains path slash", hostname: "webhooks.example.com/hook"},
		{name: "uppercase letters", hostname: "Webhooks.example.com"},
		{name: "trailing dot", hostname: "webhooks.example.com."},
		{name: "leading dot", hostname: ".webhooks.example.com"},
		{name: "double dot", hostname: "webhooks..example.com"},
		{name: "leading hyphen label", hostname: "-webhooks.example.com"},
		{name: "trailing hyphen label", hostname: "webhooks-.example.com"},
		{name: "contains underscore", hostname: "web_hooks.example.com"},
		{name: "contains port colon", hostname: "webhooks.example.com:443"},
		{name: "internal whitespace", hostname: "webhooks .example.com"},
		{name: "label exceeds 63 chars", hostname: strings.Repeat("a", 64) + ".example.com"},
		{name: "fqdn exceeds 253 chars", hostname: strings.Repeat("a.", 127) + "b"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := addons.RenderCloudflaredAddon(tc.hostname)
			assert.Error(t, err)
		})
	}
}

func TestMergeKustomizationResources(t *testing.T) {
	t.Parallel()

	baseYAML := strings.Join([]string{
		"# Aerial cluster kustomization",
		"apiVersion: kustomize.config.k8s.io/v1beta1",
		"kind: Kustomization",
		"resources:",
		"  - cluster-overrides.yaml",
		"configMapGenerator:",
		"  - name: aerial-env",
		"    literals:",
		"      - FOO=bar",
		"",
	}, "\n")

	t.Run("inserts missing resource while preserving comments and sibling blocks", func(t *testing.T) {
		t.Parallel()
		merged, changed, err := addons.MergeKustomizationResources(baseYAML, []string{"addons/tailscale-funnel.yaml"})
		require.NoError(t, err)
		assert.True(t, changed)
		assert.Contains(t, merged, "# Aerial cluster kustomization")
		assert.Contains(t, merged, "configMapGenerator:")
		assert.Contains(t, merged, "addons/tailscale-funnel.yaml")
	})

	t.Run("idempotent when resource already present", func(t *testing.T) {
		t.Parallel()
		merged, changed, err := addons.MergeKustomizationResources(baseYAML, []string{"cluster-overrides.yaml"})
		require.NoError(t, err)
		assert.False(t, changed)
		assert.Equal(t, baseYAML, merged)
	})

	t.Run("adds resources list when absent", func(t *testing.T) {
		t.Parallel()
		noResources := "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\n"
		merged, changed, err := addons.MergeKustomizationResources(noResources, []string{"addons/tailscale-funnel.yaml"})
		require.NoError(t, err)
		assert.True(t, changed)
		assert.Contains(t, merged, "resources:")
		assert.Contains(t, merged, "addons/tailscale-funnel.yaml")
	})

	t.Run("returns error on invalid yaml or non-sequence resources", func(t *testing.T) {
		t.Parallel()
		_, _, err := addons.MergeKustomizationResources(":::bad", []string{"addons/a.yaml"})
		assert.Error(t, err)
		_, _, err = addons.MergeKustomizationResources("resources: not-a-list\n", []string{"addons/a.yaml"})
		assert.Error(t, err)
	})
}

func TestRenderTwilioAddon_Valid(t *testing.T) {
	t.Parallel()

	got, err := addons.RenderTwilioAddon(addons.TwilioAddonConfig{
		AccountSID:           "AC1234567890abcdef",
		FromNumber:           "+15551234567",
		PublicWebhookBaseURL: "https://voice.example.com/",
		SMSReplyAllowlist:    []string{" +15559876543 ", "", "+15551112222"},
		ConfigRepoURL:        "https://github.com/acme/aerial-config",
		GitHubAppID:          "12345",
		GitHubInstallationID: "67890",
	})
	require.NoError(t, err)
	assert.Equal(t, []string{"GEMINI_HARNESS_API_KEY", "TWILIO_AUTH_TOKEN"}, got.SecretKeys)
	assert.Equal(t, map[string]string{"prospera": "http://prospera.aerial:8080/mcp"}, got.MCPServers)

	var fluxDoc struct {
		Metadata struct {
			Name        string            `yaml:"name"`
			Annotations map[string]string `yaml:"annotations"`
		} `yaml:"metadata"`
		Spec struct {
			DependsOn []struct {
				Name string `yaml:"name"`
			} `yaml:"dependsOn"`
			Path      string `yaml:"path"`
			PostBuild struct {
				SubstituteFrom []struct {
					Kind     string `yaml:"kind"`
					Name     string `yaml:"name"`
					Optional bool   `yaml:"optional"`
				} `yaml:"substituteFrom"`
				Substitute map[string]string `yaml:"substitute"`
			} `yaml:"postBuild"`
		} `yaml:"spec"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(got.Files["k8s/addons/prospera.yaml"]), &fluxDoc))
	assert.Equal(t, "addon-prospera", fluxDoc.Metadata.Name)
	assert.Equal(t, "disabled", fluxDoc.Metadata.Annotations["kustomize.toolkit.fluxcd.io/substitute"])
	require.Len(t, fluxDoc.Spec.DependsOn, 2)
	assert.Equal(t, "aerial-infra", fluxDoc.Spec.DependsOn[0].Name)
	assert.Equal(t, "aerial-core", fluxDoc.Spec.DependsOn[1].Name)
	assert.Equal(t, "./k8s/addons/prospera", fluxDoc.Spec.Path)
	require.Len(t, fluxDoc.Spec.PostBuild.SubstituteFrom, 2)
	assert.Equal(t, "ConfigMap", fluxDoc.Spec.PostBuild.SubstituteFrom[0].Kind)
	assert.Equal(t, "aerial-core-pin", fluxDoc.Spec.PostBuild.SubstituteFrom[0].Name)
	assert.True(t, fluxDoc.Spec.PostBuild.SubstituteFrom[0].Optional)
	assert.Equal(t, "ConfigMap", fluxDoc.Spec.PostBuild.SubstituteFrom[1].Kind)
	assert.Equal(t, "aerial-image-tags", fluxDoc.Spec.PostBuild.SubstituteFrom[1].Name)
	assert.True(t, fluxDoc.Spec.PostBuild.SubstituteFrom[1].Optional)
	assert.Equal(t, map[string]string{"AERIAL_POSTBUILD_ENVSUBST": "1"}, fluxDoc.Spec.PostBuild.Substitute)

	var cfgDoc struct {
		Port                  string   `yaml:"port"`
		EriURL                string   `yaml:"eri_url"`
		GoogleMCPURL          string   `yaml:"google_mcp_url"`
		CovenURL              string   `yaml:"coven_url"`
		WhisperURL            string   `yaml:"whisper_url"`
		DefaultDiscordChannel string   `yaml:"default_discord_channel"`
		SMSReplyAllowlist     []string `yaml:"sms_reply_allowlist"`
		PublicWebhookBaseURL  string   `yaml:"public_webhook_base_url"`
		GeminiLiveModel       string   `yaml:"gemini_live_model"`
		GeminiFallbackModel   string   `yaml:"gemini_fallback_model"`
		GeminiVoiceName       string   `yaml:"gemini_voice_name"`
		CallbackWindowMinutes int      `yaml:"callback_window_minutes"`
		MaxConcurrentCalls    int      `yaml:"max_concurrent_calls"`
		TwilioAccountSID      string   `yaml:"twilio_account_sid"`
		TwilioFromNumber      string   `yaml:"twilio_from_number"`
	}
	require.NoError(t, yaml.Unmarshal([]byte(got.Files["services/prospera/prospera.yaml"]), &cfgDoc))
	assert.Equal(t, "8080", cfgDoc.Port)
	assert.Equal(t, "http://eri.aerial", cfgDoc.EriURL)
	assert.Equal(t, "http://google-mcp.aerial/mcp", cfgDoc.GoogleMCPURL)
	assert.Equal(t, "http://coven.aerial", cfgDoc.CovenURL)
	assert.Equal(t, "http://senses.aerial", cfgDoc.WhisperURL)
	assert.Equal(t, "general", cfgDoc.DefaultDiscordChannel)
	assert.Equal(t, []string{"+15559876543", "+15551112222"}, cfgDoc.SMSReplyAllowlist)
	assert.Equal(t, "https://voice.example.com", cfgDoc.PublicWebhookBaseURL)
	assert.Equal(t, "gemini-3.8-live", cfgDoc.GeminiLiveModel)
	assert.Equal(t, "gemini-3.1-flash-live-preview", cfgDoc.GeminiFallbackModel)
	assert.Equal(t, "Kore", cfgDoc.GeminiVoiceName)
	assert.Equal(t, 10080, cfgDoc.CallbackWindowMinutes)
	assert.Equal(t, 2, cfgDoc.MaxConcurrentCalls)
	assert.Equal(t, "AC1234567890abcdef", cfgDoc.TwilioAccountSID)
	assert.Equal(t, "+15551234567", cfgDoc.TwilioFromNumber)
}

func TestRenderTwilioAddon_ValidationErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		cfg  addons.TwilioAddonConfig
	}{
		{
			name: "missing account sid",
			cfg:  addons.TwilioAddonConfig{FromNumber: "+15551234567", PublicWebhookBaseURL: "https://voice.example.com"},
		},
		{
			name: "invalid from number without plus",
			cfg:  addons.TwilioAddonConfig{AccountSID: "AC123", FromNumber: "15551234567", PublicWebhookBaseURL: "https://voice.example.com"},
		},
		{
			name: "invalid from number leading zero",
			cfg:  addons.TwilioAddonConfig{AccountSID: "AC123", FromNumber: "+0123456789", PublicWebhookBaseURL: "https://voice.example.com"},
		},
		{
			name: "http webhook url rejected",
			cfg:  addons.TwilioAddonConfig{AccountSID: "AC123", FromNumber: "+15551234567", PublicWebhookBaseURL: "http://voice.example.com"},
		},
		{
			name: "missing webhook url",
			cfg:  addons.TwilioAddonConfig{AccountSID: "AC123", FromNumber: "+15551234567"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := addons.RenderTwilioAddon(tc.cfg)
			assert.Error(t, err)
		})
	}
}

func TestMergeKustomizationConfigMapGenerators(t *testing.T) {
	t.Parallel()

	baseWithGenerator := strings.Join([]string{
		"# Aerial cluster kustomization",
		"apiVersion: kustomize.config.k8s.io/v1beta1",
		"kind: Kustomization",
		"resources:",
		"  - cluster-overrides.yaml",
		"configMapGenerator:",
		"  - name: aerial-env",
		"    literals:",
		"      - FOO=bar",
		"",
	}, "\n")

	bskyEntry := addons.ConfigMapGeneratorEntry{
		Name:                  "bsky-mcp-config",
		Namespace:             "default",
		DisableNameSuffixHash: true,
		Files:                 []string{"config.yaml=../services/bsky-mcp/config.yaml"},
	}

	tests := []struct {
		name         string
		existingYAML string
		entries      []addons.ConfigMapGeneratorEntry
		wantChanged  bool
		wantContains []string
		wantExact    string
	}{
		{
			name:         "appends to existing configMapGenerator while preserving comments and sibling blocks",
			existingYAML: baseWithGenerator,
			entries:      []addons.ConfigMapGeneratorEntry{bskyEntry},
			wantChanged:  true,
			wantContains: []string{
				"# Aerial cluster kustomization",
				"name: aerial-env",
				"name: bsky-mcp-config",
				"namespace: default",
				"disableNameSuffixHash: true",
				"config.yaml=../services/bsky-mcp/config.yaml",
			},
		},
		{
			name:         "creates missing configMapGenerator section",
			existingYAML: "apiVersion: kustomize.config.k8s.io/v1beta1\nkind: Kustomization\nresources:\n  - base.yaml\n",
			entries:      []addons.ConfigMapGeneratorEntry{bskyEntry},
			wantChanged:  true,
			wantContains: []string{
				"configMapGenerator:",
				"name: bsky-mcp-config",
				"namespace: default",
				"disableNameSuffixHash: true",
				"config.yaml=../services/bsky-mcp/config.yaml",
			},
		},
		{
			name:         "idempotent no-op when entry already matches",
			existingYAML: baseWithGenerator,
			entries: []addons.ConfigMapGeneratorEntry{
				{Name: "aerial-env", Literals: []string{"FOO=bar"}},
			},
			wantChanged: false,
			wantExact:   baseWithGenerator,
		},
		{
			name: "replaces existing entry in place when fields differ",
			existingYAML: strings.Join([]string{
				"apiVersion: kustomize.config.k8s.io/v1beta1",
				"kind: Kustomization",
				"configMapGenerator:",
				"  - name: google-mcp-config",
				"    namespace: default",
				"    options:",
				"      disableNameSuffixHash: true",
				"    literals:",
				"      - GOOGLE_OAUTH_CLIENT_ID=old-cid",
				"  - name: aerial-env",
				"    literals:",
				"      - FOO=bar",
				"",
			}, "\n"),
			entries: []addons.ConfigMapGeneratorEntry{
				{
					Name:                  "google-mcp-config",
					Namespace:             "default",
					DisableNameSuffixHash: true,
					Literals:              []string{"GOOGLE_OAUTH_CLIENT_ID=new-cid"},
				},
			},
			wantChanged: true,
			wantContains: []string{
				"name: google-mcp-config",
				"GOOGLE_OAUTH_CLIENT_ID=new-cid",
				"name: aerial-env",
			},
		},
		{
			name:         "idempotent no-op when entries slice is empty",
			existingYAML: baseWithGenerator,
			entries:      nil,
			wantChanged:  false,
			wantExact:    baseWithGenerator,
		},
		{
			name:         "skips entry with empty name",
			existingYAML: baseWithGenerator,
			entries:      []addons.ConfigMapGeneratorEntry{{Name: "   ", Namespace: "default"}},
			wantChanged:  false,
			wantExact:    baseWithGenerator,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			merged, changed, err := addons.MergeKustomizationConfigMapGenerators(tc.existingYAML, tc.entries)
			require.NoError(t, err)
			assert.Equal(t, tc.wantChanged, changed)
			for _, sub := range tc.wantContains {
				assert.Contains(t, merged, sub)
			}
			if tc.wantExact != "" {
				assert.Equal(t, tc.wantExact, merged)
			}
		})
	}
}

func TestMergeKustomizationConfigMapGenerators_Errors(t *testing.T) {
	t.Parallel()

	entry := []addons.ConfigMapGeneratorEntry{{Name: "bsky-mcp-config"}}
	_, _, err := addons.MergeKustomizationConfigMapGenerators(":::bad", entry)
	assert.Error(t, err)

	_, _, err = addons.MergeKustomizationConfigMapGenerators("configMapGenerator: not-a-list\n", entry)
	assert.Error(t, err)

	_, _, err = addons.MergeKustomizationConfigMapGenerators("- just-a-list\n", entry)
	assert.Error(t, err)
}

func TestMergeAddonMCPServers(t *testing.T) {
	t.Parallel()

	existingConfig := strings.Join([]string{
		"# Main Aerial config",
		"timezone: America/Los_Angeles",
		"mcp_servers:",
		"  common:",
		"    kubernetes:",
		"      serverUrl: http://kubernetes-mcp.aerial:8080/mcp",
		"  discord:",
		"    discord-mcp:",
		"      serverUrl: http://discord-mcp.aerial:8080/mcp",
		"",
	}, "\n")

	existingWithGoogle := strings.Join([]string{
		"mcp_servers:",
		"  common:",
		"    google:",
		"      serverUrl: http://google-mcp.aerial:8000/mcp",
		"      requireApprovalTools:",
		"        - send_gmail_message",
		"",
	}, "\n")

	tests := []struct {
		name                 string
		existingYAML         string
		mcpServers           map[string]string
		requireApprovalTools map[string][]string
		wantChanged          bool
		wantContains         []string
		wantExact            string
	}{
		{
			name:         "inserts into existing mcp_servers.common while preserving siblings and comments",
			existingYAML: existingConfig,
			mcpServers: map[string]string{
				"google": "http://google-mcp.aerial:8000/mcp",
			},
			wantChanged: true,
			wantContains: []string{
				"# Main Aerial config",
				"timezone: America/Los_Angeles",
				"kubernetes:",
				"discord:",
				"google:",
				"serverUrl: http://google-mcp.aerial:8000/mcp",
			},
		},
		{
			name:         "creates missing mcp_servers when config is blank",
			existingYAML: "",
			mcpServers: map[string]string{
				"prospera": "http://prospera.aerial:8080/mcp",
			},
			wantChanged: true,
			wantContains: []string{
				"mcp_servers:",
				"common:",
				"prospera:",
				"serverUrl: http://prospera.aerial:8080/mcp",
			},
		},
		{
			name:         "includes sorted requireApprovalTools",
			existingYAML: existingConfig,
			mcpServers: map[string]string{
				"bsky-work": "http://bsky-mcp.aerial:8080/mcp/work",
			},
			requireApprovalTools: map[string][]string{
				"bsky-work": {"bsky_send_dm", "bsky_create_post"},
			},
			wantChanged: true,
			wantContains: []string{
				"bsky-work:",
				"serverUrl: http://bsky-mcp.aerial:8080/mcp/work",
				"requireApprovalTools:",
				"- bsky_create_post\n        - bsky_send_dm",
			},
		},
		{
			name:         "idempotent no-op when entries already match",
			existingYAML: existingWithGoogle,
			mcpServers: map[string]string{
				"google": "http://google-mcp.aerial:8000/mcp",
			},
			requireApprovalTools: map[string][]string{
				"google": {"send_gmail_message"},
			},
			wantChanged: false,
			wantExact:   existingWithGoogle,
		},
		{
			name:         "updates existing serverUrl when changed",
			existingYAML: existingWithGoogle,
			mcpServers: map[string]string{
				"google": "http://google-mcp.aerial:9000/mcp",
			},
			wantChanged: true,
			wantContains: []string{
				"serverUrl: http://google-mcp.aerial:9000/mcp",
			},
		},
		{
			name:         "updates existing requireApprovalTools when list changes",
			existingYAML: existingWithGoogle,
			mcpServers: map[string]string{
				"google": "http://google-mcp.aerial:8000/mcp",
			},
			requireApprovalTools: map[string][]string{
				"google": {"manage_event", "send_gmail_message"},
			},
			wantChanged: true,
			wantContains: []string{
				"- manage_event\n        - send_gmail_message",
			},
		},
		{
			name:         "idempotent no-op when mcpServers is empty",
			existingYAML: existingConfig,
			mcpServers:   nil,
			wantChanged:  false,
			wantExact:    existingConfig,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			merged, changed, err := addons.MergeAddonMCPServers(tc.existingYAML, tc.mcpServers, tc.requireApprovalTools)
			require.NoError(t, err)
			assert.Equal(t, tc.wantChanged, changed)
			for _, sub := range tc.wantContains {
				assert.Contains(t, merged, sub)
			}
			if tc.wantExact != "" {
				assert.Equal(t, tc.wantExact, merged)
			}
		})
	}
}

func TestMergeAddonMCPServers_Errors(t *testing.T) {
	t.Parallel()

	servers := map[string]string{"google": "http://google-mcp.aerial:8000/mcp"}
	_, _, err := addons.MergeAddonMCPServers(":::bad", servers, nil)
	assert.Error(t, err)

	_, _, err = addons.MergeAddonMCPServers("- not-a-mapping\n", servers, nil)
	assert.Error(t, err)

	_, _, err = addons.MergeAddonMCPServers("mcp_servers: not-a-mapping\n", servers, nil)
	assert.Error(t, err)

	_, _, err = addons.MergeAddonMCPServers("mcp_servers:\n  common: not-a-mapping\n", servers, nil)
	assert.Error(t, err)

	_, _, err = addons.MergeAddonMCPServers("mcp_servers:\n  common:\n    google: not-a-mapping\n", servers, nil)
	assert.Error(t, err)
}
