package server

import (
	"context"
	"log/slog"
	"strings"
)

const (
	defaultExternalSecretNamespace = "default"
	githubAppPrivateKeyKey         = "GITHUB_APP_PRIVATE_KEY"
	synapseExternalSecret          = "synapse-secret"
	sharedExternalSecret           = "shared-secrets"
)

// secretKeyExternalSecrets maps Infisical secret keys to the ExternalSecrets in
// namespace default that project them. Order is deterministic.
var secretKeyExternalSecrets = map[string][]string{
	discordBotTokenKey: {
		synapseExternalSecret,
		"eri-secret",
		"discord-mcp-secret",
		sharedExternalSecret,
	},
	githubAppPrivateKeyKey: {
		"git-sync-secret",
		"coven-secret",
		"vanadis-secret",
		synapseExternalSecret,
		"setup-wizard-github-app",
		sharedExternalSecret,
	},
	"GITHUB_WEBHOOK_SECRET": {
		synapseExternalSecret,
		sharedExternalSecret,
	},
}

// addonExternalSecrets maps setup-wizard addon names to their dedicated
// ExternalSecrets in namespace default (shared-secrets is appended automatically
// whenever non-empty secrets are upserted).
var addonExternalSecrets = map[string][]string{
	addonTailscaleFunnel: {"tailscale-funnel-secret"},
	addonX:               {"egress-proxy-oauth-secret"},
	addonCloudflare:      {"egress-proxy-oauth-secret"},
	addonGoogle:          {"google-mcp-secret"},
	addonBluesky:         {"bsky-mcp-secret"},
	addonTwilio:          {"prospera-secret"},
}

// externalSecretRestateDeployments maps ExternalSecrets to RestateDeployments
// in namespace default that must be restarted on secret updates because
// Stakater Reloader does not watch restate.dev/v1beta1 RestateDeployments.
var externalSecretRestateDeployments = map[string][]string{
	"eri-secret": {"eri-restate"},
}

// forceSyncExternalSecrets triggers best-effort ForceSyncExternalSecret calls in
// namespace default for each unique, non-empty ExternalSecret name in order.
// For ExternalSecrets backing RestateDeployments, it triggers a rolling restart
// immediately after a successful sync so newly updated env secrets take effect.
func (s *Server) forceSyncExternalSecrets(ctx context.Context, names ...string) {
	if s.deps.K8s == nil || len(names) == 0 {
		return
	}
	seen := make(map[string]struct{}, len(names))
	for _, raw := range names {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		if syncErr := s.deps.K8s.ForceSyncExternalSecret(ctx, defaultExternalSecretNamespace, name); syncErr != nil {
			slog.WarnContext(ctx, "force-sync external secret failed",
				"namespace", defaultExternalSecretNamespace,
				"external_secret", name,
				"error", syncErr,
			)
			continue
		}
		for _, rd := range externalSecretRestateDeployments[name] {
			if restartErr := s.deps.K8s.RestartRestateDeployment(ctx, defaultExternalSecretNamespace, rd); restartErr != nil {
				slog.WarnContext(ctx, "restart restatedeployment after external secret sync failed",
					"namespace", defaultExternalSecretNamespace,
					"external_secret", name,
					"restatedeployment", rd,
					"error", restartErr,
				)
			}
		}
	}
}

// forceSyncExternalSecretsForKeys triggers best-effort force-sync for all
// ExternalSecrets affected by the given Infisical secret keys, deduplicated in
// deterministic order.
func (s *Server) forceSyncExternalSecretsForKeys(ctx context.Context, keys ...string) {
	if s.deps.K8s == nil || len(keys) == 0 {
		return
	}
	var targets []string
	for _, key := range keys {
		targets = append(targets, secretKeyExternalSecrets[key]...)
	}
	s.forceSyncExternalSecrets(ctx, targets...)
}

// forceSyncAddonExternalSecrets triggers best-effort force-sync for an addon's
// dedicated ExternalSecret(s) plus shared-secrets.
func (s *Server) forceSyncAddonExternalSecrets(ctx context.Context, addon string) {
	targets := append([]string(nil), addonExternalSecrets[addon]...)
	targets = append(targets, sharedExternalSecret)
	s.forceSyncExternalSecrets(ctx, targets...)
}
