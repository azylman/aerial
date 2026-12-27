package server

import (
	"context"
	"strings"

	"golang.org/x/sync/errgroup"

	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
	"github.com/azylman/aerial/services/setup-wizard/internal/harness"
	"github.com/azylman/aerial/services/setup-wizard/internal/haroclient"
)

type bootstrapPrefetch struct {
	systemChannel     string
	botOwnerID        string
	corePinSnap       CorePinSnapshot
	corePinErr        error
	corePinFetched    bool
	existingOverrides string
	overridesExist    bool
	existingKust      string
	kustExists        bool
	kustErr           error
	existingVanadis   string
	vanadisExists     bool
	existingSynapse   string
	synapseExists     bool
	existingCoven     string
	covenExists       bool
	existingCfg       string
	heartbeatStatus   string
}

type bootstrapPrefetchParams struct {
	discordToken    string
	configRepoURL   string
	systemChannelID string
	timezone        string
	adminUser       string
	provisionHB     bool
	prConfigured    bool
	prParams        configPRParams
	prOpts          githubapp.ConfigPROptions
}

func (s *Server) prefetchBootstrapInputs(ctx context.Context, p bootstrapPrefetchParams) (bootstrapPrefetch, error) {
	var prefetched bootstrapPrefetch
	g, gctx := errgroup.WithContext(ctx)

	g.Go(func() error {
		prefetched.systemChannel = s.resolveBootstrapSystemChannel(gctx, p.discordToken, p.systemChannelID)
		return nil
	})

	if strings.TrimSpace(p.adminUser) == "" && s.deps.Discord != nil {
		g.Go(func() error {
			prefetched.botOwnerID = s.resolveBootstrapBotOwnerID(gctx, p.discordToken)
			return nil
		})
	}

	if p.prConfigured && s.deps.CorePin != nil {
		g.Go(func() error {
			prefetched.corePinSnap, prefetched.corePinErr = s.deps.CorePin.FetchCorePin(gctx)
			prefetched.corePinFetched = true
			return nil
		})
		g.Go(func() error {
			prefetched.existingKust, prefetched.kustExists, prefetched.kustErr = s.ghApp.ReadFile(gctx, p.prOpts, kustomizationYAMLPath)
			return nil
		})
	}

	if p.prConfigured {
		g.Go(func() error {
			var err error
			prefetched.existingOverrides, prefetched.overridesExist, err = s.ghApp.ReadFile(gctx, p.prOpts, clusterOverridesPath)
			return err
		})
		g.Go(func() error {
			var err error
			prefetched.existingVanadis, prefetched.vanadisExists, err = s.ghApp.ReadFile(gctx, p.prOpts, vanadisConfigPath)
			return err
		})
		g.Go(func() error {
			var err error
			prefetched.existingSynapse, prefetched.synapseExists, err = s.ghApp.ReadFile(gctx, p.prOpts, synapseConfigPath)
			return err
		})
		g.Go(func() error {
			var err error
			prefetched.existingCoven, prefetched.covenExists, err = s.ghApp.ReadFile(gctx, p.prOpts, covenConfigPath)
			return err
		})
		g.Go(func() error {
			var err error
			prefetched.existingCfg, _, err = s.ghApp.ReadFile(gctx, p.prOpts, configYAMLPath)
			return err
		})
	}

	if p.provisionHB && strings.TrimSpace(p.systemChannelID) != "" && s.deps.Haro != nil {
		g.Go(func() error {
			hbCtx, cancel := context.WithTimeout(gctx, bootstrapHeartbeatTimeout)
			defer cancel()
			if err := s.deps.Haro.ProvisionClusterTelemetryHeartbeat(hbCtx, haroclient.ClusterHeartbeatOptions{
				ChannelID: p.systemChannelID,
				Timezone:  p.timezone,
			}); err != nil {
				prefetched.heartbeatStatus = statusDeferred
			} else {
				prefetched.heartbeatStatus = statusProvisioned
			}
			return nil
		})
	}

	if err := g.Wait(); err != nil {
		return bootstrapPrefetch{}, err
	}
	return prefetched, nil
}

func (s *Server) openBootstrapConfigPR(ctx context.Context, prParams configPRParams, prOpts githubapp.ConfigPROptions, ruleContent string, cfgPatch harness.BootstrapConfigPatch, systemChannelID string, prefetched bootstrapPrefetch, resp map[string]any) (githubapp.PRResult, error) {
	if !prParams.isConfigured() {
		if ruleContent != "" {
			resp["pr_skipped"] = true
			resp["identity_rule_rendered"] = true
		}
		return githubapp.PRResult{}, nil
	}
	files := map[string]string{}
	if ruleContent != "" {
		files[identityRulePath] = ruleContent
		resp["identity_rule_rendered"] = true
	}
	overridesPlaced := false
	overridesChanged := false
	if prefetched.overridesExist {
		withRepo := replaceTemplatePlaceholders(prefetched.existingOverrides, prParams.Owner, prParams.Repo)
		patched, changed, placed := patchClusterOverridesGitHubApp(withRepo, prParams.AppID, prParams.InstallationID)
		overridesPlaced = placed
		if changed || withRepo != prefetched.existingOverrides {
			files[clusterOverridesPath] = patched
			overridesChanged = true
		}
	}
	overridesChanged, err := s.applyBootstrapCorePin(prefetched, overridesChanged, files, resp)
	if err != nil {
		return githubapp.PRResult{}, err
	}
	if err = s.patchBootstrapServiceConfigs(prParams, systemChannelID, prefetched, files); err != nil {
		return githubapp.PRResult{}, err
	}
	mergedCfg, cfgChanged, err := harness.MergeBootstrapConfigYAML(prefetched.existingCfg, cfgPatch)
	if err != nil {
		return githubapp.PRResult{}, err
	}
	if cfgChanged {
		files[configYAMLPath] = mergedCfg
	}
	resp["overrides_patched"] = overridesPlaced
	if !overridesPlaced {
		if !prefetched.overridesExist {
			resp["overrides_warning"] = "k8s/cluster-overrides.yaml was not found in the repository; ensure your config repository is initialized from the template or add GITHUB_APP_ID and GITHUB_APP_INSTALLATION_ID manually so core git-sync can authenticate."
		} else {
			resp["overrides_warning"] = "Could not locate the aerial-core substitute block in k8s/cluster-overrides.yaml; add GITHUB_APP_ID and GITHUB_APP_INSTALLATION_ID manually so core git-sync can authenticate."
		}
	}
	if len(files) == 0 {
		return githubapp.PRResult{}, nil
	}
	prOpts.Files = files
	pr, err := s.ghApp.CreateConfigPR(ctx, prOpts)
	if err != nil {
		return githubapp.PRResult{}, err
	}
	if pr.DirectCommit {
		resp["direct_commit"] = true
	} else if overridesChanged {
		resp["overrides_pr_included"] = true
	}
	resp["identity_pr"] = pr
	return pr, nil
}

// applyBootstrapClusterState persists secrets and creates Flux GitRepository/aerial-config
// only after repo validation and config bootstrap succeed, so failures (such as an empty
// repo 409) leave the cluster in first-boot mode for clean retries.
func (s *Server) applyBootstrapClusterState(ctx context.Context, discordToken, configRepoURL, systemChannelID string, prParams configPRParams, pr githubapp.PRResult) error {
	if err := s.persistBootstrapState(ctx, discordToken, prParams); err != nil {
		return err
	}
	if err := s.deps.K8s.ApplyFluxGitRepository(ctx, configRepoURL, "github-app-auth"); err != nil {
		return err
	}
	s.persistDiscordDefaultChannelIDBestEffort(ctx, systemChannelID)
	s.maybeReconcileFluxConfig(ctx, pr)
	return nil
}
