package server

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
)

const (
	defaultExternalSecretNamespace = "default"
	githubAppPrivateKeyKey         = "GITHUB_APP_PRIVATE_KEY"
	synapseExternalSecret          = "synapse-secret"
	sharedExternalSecret           = "shared-secrets"
	externalSecretSyncWaitTimeout  = 10 * time.Second
	externalSecretSyncPollInterval = 250 * time.Millisecond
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
	addonCloudflared:     {"cloudflared-secret"},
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
// For ExternalSecrets backing RestateDeployments, it records the pre-sync
// status, waits until External Secrets Operator refreshes the Secret past that
// baseline (within a bounded timeout), and then triggers a rolling restart so
// newly updated env secrets take effect without racing the Secret update.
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

		restateTargets := externalSecretRestateDeployments[name]
		var (
			baseline    k8sboot.ExternalSecretStatus
			hasBaseline bool
		)
		if len(restateTargets) > 0 {
			var baselineErr error
			baseline, _, baselineErr = s.deps.K8s.GetExternalSecretStatus(ctx, defaultExternalSecretNamespace, name)
			if baselineErr != nil {
				slog.WarnContext(ctx, "read external secret baseline status failed",
					"namespace", defaultExternalSecretNamespace,
					"external_secret", name,
					"error", baselineErr,
				)
			} else {
				hasBaseline = true
			}
		}

		syncRequestedAt := time.Now().UTC()
		if syncErr := s.deps.K8s.ForceSyncExternalSecret(ctx, defaultExternalSecretNamespace, name); syncErr != nil {
			slog.WarnContext(ctx, "force-sync external secret failed",
				"namespace", defaultExternalSecretNamespace,
				"external_secret", name,
				"error", syncErr,
			)
			continue
		}
		if len(restateTargets) == 0 {
			continue
		}
		if waitErr := s.waitForExternalSecretRefresh(ctx, defaultExternalSecretNamespace, name, baseline, hasBaseline, syncRequestedAt, externalSecretSyncWaitTimeout, externalSecretSyncPollInterval); waitErr != nil {
			slog.WarnContext(ctx, "external secret refresh wait failed; skipping restatedeployment restart",
				"namespace", defaultExternalSecretNamespace,
				"external_secret", name,
				"error", waitErr,
			)
			continue
		}
		for _, rd := range restateTargets {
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

func externalSecretRefreshed(baseline k8sboot.ExternalSecretStatus, hasBaseline bool, cur k8sboot.ExternalSecretStatus, syncRequestedAt time.Time) bool {
	if !cur.Ready || cur.RefreshTime.IsZero() {
		return false
	}
	if !hasBaseline {
		return !cur.RefreshTime.Before(syncRequestedAt.Truncate(time.Second))
	}
	if cur.RefreshTime.After(baseline.RefreshTime) {
		return true
	}
	return baseline.SyncedResourceVersion != "" &&
		cur.SyncedResourceVersion != "" &&
		cur.SyncedResourceVersion != baseline.SyncedResourceVersion
}

func (s *Server) waitForExternalSecretRefresh(
	ctx context.Context,
	namespace, name string,
	baseline k8sboot.ExternalSecretStatus,
	hasBaseline bool,
	syncRequestedAt time.Time,
	timeout, interval time.Duration,
) error {
	waitCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	var lastErr error
	for {
		select {
		case <-waitCtx.Done():
			if lastErr != nil {
				return oops.In(errDomain).With("external_secret", name).Wrapf(lastErr, "timed out waiting for externalsecret %s refresh", name)
			}
			return oops.In(errDomain).With("external_secret", name).Wrapf(waitCtx.Err(), "wait for externalsecret %s refresh", name)
		case <-ticker.C:
			cur, found, err := s.deps.K8s.GetExternalSecretStatus(waitCtx, namespace, name)
			if err != nil {
				lastErr = err
				continue
			}
			if !found {
				lastErr = oops.In(errDomain).With("external_secret", name).Errorf("externalsecret %s not found", name)
				continue
			}
			lastErr = nil
			if externalSecretRefreshed(baseline, hasBaseline, cur, syncRequestedAt) {
				return nil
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
