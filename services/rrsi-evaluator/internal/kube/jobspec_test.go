package kube_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"

	"github.com/azylman/aerial/services/rrsi-evaluator/internal/kube"
	"github.com/azylman/aerial/services/rrsi-evaluator/internal/model"
)

func testConfig() kube.JobTemplateConfig {
	return kube.JobTemplateConfig{
		Namespace:         "aerial",
		TrialHarnessImage: "ghcr.io/azylman/aerial-rrsi-trial:latest",
		RunnerImage:       "ghcr.io/azylman/aerial-rrsi-domains-trial:latest",
		AerialRepoURL:     "https://github.com/azylman/aerial.git",
		DomainsRepoURL:    "https://github.com/azylman/aerial-rrsi-domains.git",
		ArtifactsHostPath: "/var/lib/aerial/brain-data/eval-artifacts",
		CodexHostPath:     "/var/lib/aerial/codex-auth",
		AuthSecretName:    "rrsi-trial-auth",
		ImagePullSecret:   "ghcr-creds",
		NodeHostname:      "control-plane-gpu-node",
	}
}

func testReq() model.RunRequest {
	return model.RunRequest{
		RunID:          "run-01",
		Engine:         "claude",
		Mode:           "treatment",
		Model:          "claude-sonnet-4-6",
		Domain:         "system-design-resilience/pulse",
		DomainsRef:     "main",
		GitRef:         "rrsi/cand-1",
		TimeoutSeconds: 900,
	}
}

func TestJobTemplateConfig_Validate(t *testing.T) {
	t.Parallel()

	noNS := testConfig()
	noNS.Namespace = ""
	noHarness := testConfig()
	noHarness.TrialHarnessImage = ""
	noAerial := testConfig()
	noAerial.AerialRepoURL = ""
	noDomains := testConfig()
	noDomains.DomainsRepoURL = ""
	noArtifacts := testConfig()
	noArtifacts.ArtifactsHostPath = ""
	noAuth := testConfig()
	noAuth.AuthSecretName = ""

	tests := []struct {
		name    string
		cfg     kube.JobTemplateConfig
		wantErr string
	}{
		{name: "valid", cfg: testConfig()},
		{name: "missing namespace", cfg: noNS, wantErr: "namespace"},
		{name: "missing trial_harness_image", cfg: noHarness, wantErr: "trial_harness_image"},
		{name: "missing aerial_repo_url", cfg: noAerial, wantErr: "aerial_repo_url"},
		{name: "missing domains_repo_url", cfg: noDomains, wantErr: "domains_repo_url"},
		{name: "missing artifacts_host_path", cfg: noArtifacts, wantErr: "artifacts_host_path"},
		{name: "missing auth_secret_name", cfg: noAuth, wantErr: "auth_secret_name"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.cfg.Validate()
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestBuildEvalJob_StandardAndArbitraryImage(t *testing.T) {
	t.Parallel()

	cfg := testConfig()
	cfg.AllowedRunnerImages = []string{"localhost:5000/custom/trial:v2"}
	req := testReq()
	req.RunnerImage = "localhost:5000/custom/trial:v2"

	job, err := kube.BuildEvalJob(cfg, req)
	require.NoError(t, err)
	require.Equal(t, "rrsi-run-01", job.Name)
	require.Equal(t, "aerial", job.Namespace)
	require.Equal(t, "rrsi-trial", job.Spec.Template.Spec.ServiceAccountName)
	require.Len(t, job.Spec.Template.Spec.ImagePullSecrets, 1)
	require.Equal(t, "ghcr-creds", job.Spec.Template.Spec.ImagePullSecrets[0].Name)
	require.Equal(t, map[string]string{"kubernetes.io/hostname": "control-plane-gpu-node"}, job.Spec.Template.Spec.NodeSelector)

	runner := job.Spec.Template.Spec.Containers[0]
	require.Equal(t, "localhost:5000/custom/trial:v2", runner.Image)
	require.Equal(t, corev1.PullAlways, runner.ImagePullPolicy)
	require.Equal(t, []string{"/opt/rrsi/rrsi-trial"}, runner.Command)
	require.Contains(t, runner.Args, "--domain-dir")
	require.Contains(t, runner.Args, "/share/domains/domains/system-design-resilience/pulse")
	require.Contains(t, runner.Args, "--domains-root")
	require.Contains(t, runner.Args, "/share/domains")
	require.Contains(t, runner.Args, "--source-aerial-dir")
	require.Contains(t, runner.Args, "/share/aerial")
	require.Contains(t, runner.Args, "--model")

	initByName := make(map[string]corev1.Container)
	for _, ic := range job.Spec.Template.Spec.InitContainers {
		initByName[ic.Name] = ic
	}
	require.Contains(t, initByName, "init-artifacts-dir")
	require.Equal(t, cfg.TrialHarnessImage, initByName["init-artifacts-dir"].Image)
	require.Equal(t, corev1.PullAlways, initByName["init-artifacts-dir"].ImagePullPolicy)

	require.Contains(t, initByName, "init-rrsi-bin")
	require.Equal(t, cfg.TrialHarnessImage, initByName["init-rrsi-bin"].Image)
	require.Equal(t, corev1.PullAlways, initByName["init-rrsi-bin"].ImagePullPolicy)

	require.Contains(t, initByName, "git-sync-aerial")
	require.Contains(t, initByName["git-sync-aerial"].Args, "--ref=rrsi/cand-1")

	require.Contains(t, initByName, "git-sync-domains")
	require.Contains(t, initByName["git-sync-domains"].Args, "--repo="+cfg.DomainsRepoURL)
	require.Contains(t, initByName["git-sync-domains"].Args, "--root=/share/.sync/domains")
	require.Contains(t, initByName["git-sync-domains"].Args, "--link=/share/domains")
}

func TestBuildEvalJob_FallbackImageAndOmittedPullSecret(t *testing.T) {
	t.Parallel()

	cfg := testConfig()
	cfg.RunnerImage = ""
	cfg.ImagePullSecret = ""
	req := testReq()
	req.GitRef = ""
	req.DomainsRef = ""

	job, err := kube.BuildEvalJob(cfg, req)
	require.NoError(t, err)
	require.Empty(t, job.Spec.Template.Spec.ImagePullSecrets)
	require.Equal(t, cfg.TrialHarnessImage, job.Spec.Template.Spec.Containers[0].Image)
}

func TestBuildEvalJob_EnginesAndErrors(t *testing.T) {
	t.Parallel()

	cfg := testConfig()

	// Codex engine mounts codex-auth and passes --auth-rw-dir.
	codexReq := testReq()
	codexReq.Engine = "codex"
	job, err := kube.BuildEvalJob(cfg, codexReq)
	require.NoError(t, err)
	require.Contains(t, job.Spec.Template.Spec.Containers[0].Args, "--auth-rw-dir")

	// Codex without CodexHostPath fails.
	noCodexCfg := cfg
	noCodexCfg.CodexHostPath = ""
	_, err = kube.BuildEvalJob(noCodexCfg, codexReq)
	require.ErrorContains(t, err, "codex_host_path")

	// Agy engine mounts secret auth file and passes --auth-file.
	agyReq := testReq()
	agyReq.Engine = "agy"
	job, err = kube.BuildEvalJob(cfg, agyReq)
	require.NoError(t, err)
	require.Contains(t, job.Spec.Template.Spec.Containers[0].Args, "--auth-file")

	// Unauthorized runner_image fails with ErrRunnerImageNotAllowed.
	unauthReq := testReq()
	unauthReq.RunnerImage = "evil.example.com/attacker/root:latest"
	_, err = kube.BuildEvalJob(cfg, unauthReq)
	require.ErrorIs(t, err, kube.ErrRunnerImageNotAllowed)

	// Invalid config fails.
	_, err = kube.BuildEvalJob(kube.JobTemplateConfig{}, testReq())
	require.ErrorContains(t, err, "invalid job template config")

	// Invalid request fails.
	_, err = kube.BuildEvalJob(cfg, model.RunRequest{})
	require.ErrorContains(t, err, "invalid run request")
}

func TestBuildEvalJob_PerEngineRunnerImage(t *testing.T) {
	t.Parallel()

	cfg := testConfig()
	cfg.TrialHarnessImage = "ghcr.io/azylman/aerial-rrsi-trial-agy:latest"
	cfg.RunnerImage = ""
	cfg.RunnerImages = map[string]string{
		"agy":    "ghcr.io/azylman/aerial-rrsi-trial-agy:v1",
		"claude": "ghcr.io/azylman/aerial-rrsi-trial-claude:v1",
		"codex":  "ghcr.io/azylman/aerial-rrsi-trial-codex:v1",
		"muse":   "ghcr.io/azylman/aerial-rrsi-trial-muse:v1",
	}

	tests := []struct {
		engine    string
		wantImage string
	}{
		{engine: "agy", wantImage: "ghcr.io/azylman/aerial-rrsi-trial-agy:v1"},
		{engine: "claude", wantImage: "ghcr.io/azylman/aerial-rrsi-trial-claude:v1"},
		{engine: "codex", wantImage: "ghcr.io/azylman/aerial-rrsi-trial-codex:v1"},
		{engine: "muse", wantImage: "ghcr.io/azylman/aerial-rrsi-trial-muse:v1"},
	}

	for _, tc := range tests {
		t.Run(tc.engine, func(t *testing.T) {
			t.Parallel()
			req := testReq()
			req.Engine = tc.engine
			job, err := kube.BuildEvalJob(cfg, req)
			require.NoError(t, err)
			require.Equal(t, tc.wantImage, job.Spec.Template.Spec.Containers[0].Image)
			require.True(t, cfg.IsAllowedRunnerImage(tc.wantImage))
		})
	}
}
