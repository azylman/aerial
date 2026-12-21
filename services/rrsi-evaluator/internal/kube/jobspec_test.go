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
		{name: "optional domains_repo_url", cfg: noDomains},
		{name: "missing namespace", cfg: noNS, wantErr: "namespace"},
		{name: "missing trial_harness_image", cfg: noHarness, wantErr: "trial_harness_image"},
		{name: "missing aerial_repo_url", cfg: noAerial, wantErr: "aerial_repo_url"},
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

func findInitContainer(t *testing.T, containers []corev1.Container, name string) corev1.Container {
	t.Helper()
	for _, c := range containers {
		if c.Name == name {
			return c
		}
	}
	require.FailNowf(t, "init container not found", "init container %q not found", name)
	return corev1.Container{}
}

func TestBuildEvalJob_StandardAndArbitraryImage(t *testing.T) {
	t.Parallel()

	cfg := testConfig()
	cfg.AllowedRunnerImages = []string{"localhost:5000/custom/trial:v2"}
	cfg.AllowedDomainImages = []string{"localhost:5000/custom/domain:v1"}
	req := testReq()
	req.RunnerImage = "localhost:5000/custom/trial:v2"
	req.DomainImage = "localhost:5000/custom/domain:v1"

	job, err := kube.BuildEvalJob(cfg, req)
	require.NoError(t, err)
	require.Equal(t, "rrsi-run-01", job.Name)
	require.Equal(t, "aerial", job.Namespace)
	require.Equal(t, "rrsi-trial", job.Spec.Template.Spec.ServiceAccountName)
	require.Len(t, job.Spec.Template.Spec.ImagePullSecrets, 1)
	require.Equal(t, "ghcr-creds", job.Spec.Template.Spec.ImagePullSecrets[0].Name)
	require.Equal(t, map[string]string{"kubernetes.io/hostname": "control-plane-gpu-node"}, job.Spec.Template.Spec.NodeSelector)

	// Verify init container ordering.
	initNames := make([]string, 0, len(job.Spec.Template.Spec.InitContainers))
	for _, ic := range job.Spec.Template.Spec.InitContainers {
		initNames = append(initNames, ic.Name)
	}
	require.Equal(t, []string{
		"init-artifacts-dir",
		"init-rrsi-bin",
		"git-sync-aerial",
		"init-domain-spec",
		"postgres",
		"nats",
		"restate",
		"restate-replay",
		"trial",
	}, initNames)

	initSpec := findInitContainer(t, job.Spec.Template.Spec.InitContainers, "init-domain-spec")
	require.Equal(t, "localhost:5000/custom/domain:v1", initSpec.Image)
	require.Equal(t, corev1.PullAlways, initSpec.ImagePullPolicy)
	require.Equal(t, []string{"/bin/sh", "-eu", "-c", "mkdir -p /share/domain && cp -a /domain/spec/. /share/domain/"}, initSpec.Command)

	trial := findInitContainer(t, job.Spec.Template.Spec.InitContainers, "trial")
	require.Equal(t, "localhost:5000/custom/trial:v2", trial.Image)
	require.Equal(t, corev1.PullAlways, trial.ImagePullPolicy)
	require.Equal(t, []string{"/opt/rrsi/rrsi-trial"}, trial.Command)
	require.Contains(t, trial.Args, "--skip-verify")
	require.Contains(t, trial.Args, "--domain-dir")
	require.Contains(t, trial.Args, "/share/domain")
	require.Contains(t, trial.Args, "--domains-root")
	require.Contains(t, trial.Args, "/share")
	require.Contains(t, trial.Args, "--source-aerial-dir")
	require.Contains(t, trial.Args, "/share/aerial")
	require.Contains(t, trial.Args, "--model")
	require.NotNil(t, trial.SecurityContext)
	require.NotNil(t, trial.SecurityContext.Privileged)
	require.True(t, *trial.SecurityContext.Privileged)

	require.Len(t, job.Spec.Template.Spec.Containers, 1)
	verify := job.Spec.Template.Spec.Containers[0]
	require.Equal(t, "verify", verify.Name)
	require.Equal(t, "localhost:5000/custom/domain:v1", verify.Image)
	require.Equal(t, corev1.PullAlways, verify.ImagePullPolicy)
	require.Equal(t, []string{"/domain/verify"}, verify.Command)
	require.Equal(t, []string{
		"-workspace", "/artifacts/run-01/claude-treatment/workspace",
		"-advertise-host", "127.0.0.1",
		"-out", "/artifacts/run-01/claude-treatment/grade.json",
	}, verify.Args)
	require.NotNil(t, verify.SecurityContext)
	require.NotNil(t, verify.SecurityContext.AllowPrivilegeEscalation)
	require.False(t, *verify.SecurityContext.AllowPrivilegeEscalation)
	require.NotNil(t, verify.SecurityContext.Capabilities)
	require.Equal(t, []corev1.Capability{"ALL"}, verify.SecurityContext.Capabilities.Drop)

	initArtifacts := findInitContainer(t, job.Spec.Template.Spec.InitContainers, "init-artifacts-dir")
	require.Equal(t, cfg.TrialHarnessImage, initArtifacts.Image)
	require.Equal(t, corev1.PullAlways, initArtifacts.ImagePullPolicy)

	initBin := findInitContainer(t, job.Spec.Template.Spec.InitContainers, "init-rrsi-bin")
	require.Equal(t, cfg.TrialHarnessImage, initBin.Image)
	require.Equal(t, corev1.PullAlways, initBin.ImagePullPolicy)

	gitAerial := findInitContainer(t, job.Spec.Template.Spec.InitContainers, "git-sync-aerial")
	require.Contains(t, gitAerial.Args, "--ref=rrsi/cand-1")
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
	trial := findInitContainer(t, job.Spec.Template.Spec.InitContainers, "trial")
	require.Equal(t, cfg.TrialHarnessImage, trial.Image)
	verify := job.Spec.Template.Spec.Containers[0]
	require.Equal(t, "ghcr.io/azylman/rrsi-domain-system-design-resilience-pulse:latest", verify.Image)
	require.True(t, cfg.IsAllowedDomainImage(req.Domain, "ghcr.io/azylman/rrsi-domain-system-design-resilience-pulse:latest"))
}

func TestBuildEvalJob_EnginesAndErrors(t *testing.T) {
	t.Parallel()

	cfg := testConfig()

	// Codex engine mounts codex-auth and passes --auth-rw-dir.
	codexReq := testReq()
	codexReq.Engine = "codex"
	job, err := kube.BuildEvalJob(cfg, codexReq)
	require.NoError(t, err)
	require.Contains(t, findInitContainer(t, job.Spec.Template.Spec.InitContainers, "trial").Args, "--auth-rw-dir")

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
	require.Contains(t, findInitContainer(t, job.Spec.Template.Spec.InitContainers, "trial").Args, "--auth-file")

	// Unauthorized runner_image fails with ErrRunnerImageNotAllowed.
	unauthReq := testReq()
	unauthReq.RunnerImage = "evil.example.com/attacker/root:latest"
	_, err = kube.BuildEvalJob(cfg, unauthReq)
	require.ErrorIs(t, err, kube.ErrRunnerImageNotAllowed)

	// Unauthorized domain_image fails with ErrDomainImageNotAllowed.
	unauthDomainReq := testReq()
	unauthDomainReq.DomainImage = "evil.example.com/attacker/domain:latest"
	_, err = kube.BuildEvalJob(cfg, unauthDomainReq)
	require.ErrorIs(t, err, kube.ErrDomainImageNotAllowed)

	// Invalid config fails.
	_, err = kube.BuildEvalJob(kube.JobTemplateConfig{}, testReq())
	require.ErrorContains(t, err, "invalid job template config")

	// Invalid request fails.
	_, err = kube.BuildEvalJob(cfg, model.RunRequest{})
	require.ErrorContains(t, err, "invalid run request")
}

func TestBuildEvalJob_HarnessImageVolume(t *testing.T) {
	t.Parallel()

	// Without HarnessImagePrefix, no harness volume or mount is added.
	cfgNoPrefix := testConfig()
	jobNoPrefix, err := kube.BuildEvalJob(cfgNoPrefix, testReq())
	require.NoError(t, err)
	for _, v := range jobNoPrefix.Spec.Template.Spec.Volumes {
		require.NotEqual(t, "harness", v.Name)
	}
	trialNoPrefix := findInitContainer(t, jobNoPrefix.Spec.Template.Spec.InitContainers, "trial")
	for _, vm := range trialNoPrefix.VolumeMounts {
		require.NotEqual(t, "harness", vm.Name)
	}

	// With HarnessImagePrefix, an OCI ImageVolume is mounted read-only at /opt/harness.
	cfg := testConfig()
	cfg.HarnessImagePrefix = "ghcr.io/azylman/aerial-harness-"
	req := testReq()
	req.Engine = "claude"

	job, err := kube.BuildEvalJob(cfg, req)
	require.NoError(t, err)

	var foundVol *corev1.Volume
	for i := range job.Spec.Template.Spec.Volumes {
		if job.Spec.Template.Spec.Volumes[i].Name == "harness" {
			foundVol = &job.Spec.Template.Spec.Volumes[i]
			break
		}
	}
	require.NotNil(t, foundVol, "expected harness volume")
	require.NotNil(t, foundVol.Image, "expected OCI ImageVolumeSource")
	require.Equal(t, "ghcr.io/azylman/aerial-harness-claude:latest", foundVol.Image.Reference)
	require.Equal(t, corev1.PullAlways, foundVol.Image.PullPolicy)

	trial := findInitContainer(t, job.Spec.Template.Spec.InitContainers, "trial")
	var foundMount *corev1.VolumeMount
	for i := range trial.VolumeMounts {
		if trial.VolumeMounts[i].Name == "harness" {
			foundMount = &trial.VolumeMounts[i]
			break
		}
	}
	require.NotNil(t, foundMount, "expected harness volumeMount on trial container")
	require.Equal(t, "/opt/harness", foundMount.MountPath)
	require.True(t, foundMount.ReadOnly)

	var foundRRSIEnv *corev1.EnvVar
	for i := range trial.Env {
		if trial.Env[i].Name == "CLAUDE_RRSI_OAUTH_TOKEN" {
			foundRRSIEnv = &trial.Env[i]
			break
		}
	}
	require.NotNil(t, foundRRSIEnv, "expected optional CLAUDE_RRSI_OAUTH_TOKEN env var for claude trial")
	require.NotNil(t, foundRRSIEnv.ValueFrom)
	require.NotNil(t, foundRRSIEnv.ValueFrom.SecretKeyRef)
	require.NotNil(t, foundRRSIEnv.ValueFrom.SecretKeyRef.Optional)
	require.True(t, *foundRRSIEnv.ValueFrom.SecretKeyRef.Optional)
	require.Equal(t, cfg.AuthSecretName, foundRRSIEnv.ValueFrom.SecretKeyRef.Name)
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
			require.Equal(t, tc.wantImage, findInitContainer(t, job.Spec.Template.Spec.InitContainers, "trial").Image)
			require.True(t, cfg.IsAllowedRunnerImage(tc.wantImage))
		})
	}
}

func TestBuildEvalJob_RustToolchainImageVolume(t *testing.T) {
	t.Parallel()

	t.Run("rust domain mounts toolchain-rust and sets env", func(t *testing.T) {
		t.Parallel()

		cfg := testConfig()
		cfg.RustToolchainImage = "ghcr.io/azylman/aerial-toolchain-rust:latest"
		req := testReq()
		req.Domain = "writing-rust/foundry"

		job, err := kube.BuildEvalJob(cfg, req)
		require.NoError(t, err)

		var foundVol *corev1.Volume
		for i := range job.Spec.Template.Spec.Volumes {
			if job.Spec.Template.Spec.Volumes[i].Name == "toolchain-rust" {
				foundVol = &job.Spec.Template.Spec.Volumes[i]
				break
			}
		}
		require.NotNil(t, foundVol, "expected toolchain-rust volume")
		require.NotNil(t, foundVol.Image, "expected OCI ImageVolumeSource")
		require.Equal(t, "ghcr.io/azylman/aerial-toolchain-rust:latest", foundVol.Image.Reference)
		require.Equal(t, corev1.PullAlways, foundVol.Image.PullPolicy)

		trial := findInitContainer(t, job.Spec.Template.Spec.InitContainers, "trial")
		var foundMount *corev1.VolumeMount
		for i := range trial.VolumeMounts {
			if trial.VolumeMounts[i].Name == "toolchain-rust" {
				foundMount = &trial.VolumeMounts[i]
				break
			}
		}
		require.NotNil(t, foundMount, "expected toolchain-rust volumeMount on trial container")
		require.Equal(t, "/opt/rust", foundMount.MountPath)
		require.True(t, foundMount.ReadOnly)

		envMap := make(map[string]string, len(trial.Env))
		for _, e := range trial.Env {
			envMap[e.Name] = e.Value
		}
		require.Equal(t, "/opt/rust/rustup", envMap["RUSTUP_HOME"])
		require.Equal(t, "/tmp/cargo", envMap["CARGO_HOME"])
		require.Contains(t, envMap["PATH"], "/opt/rust/cargo/bin")
	})

	omittedCases := []struct {
		name               string
		domain             string
		rustToolchainImage string
	}{
		{
			name:               "non-rust go domain omits toolchain-rust",
			domain:             "writing-go/anvil",
			rustToolchainImage: "ghcr.io/azylman/aerial-toolchain-rust:latest",
		},
		{
			name:               "empty rust toolchain image omits toolchain-rust",
			domain:             "writing-rust/foundry",
			rustToolchainImage: "",
		},
	}

	for _, tc := range omittedCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			cfg := testConfig()
			cfg.RustToolchainImage = tc.rustToolchainImage
			req := testReq()
			req.Domain = tc.domain

			job, err := kube.BuildEvalJob(cfg, req)
			require.NoError(t, err)

			for _, v := range job.Spec.Template.Spec.Volumes {
				require.NotEqual(t, "toolchain-rust", v.Name)
			}
			trial := findInitContainer(t, job.Spec.Template.Spec.InitContainers, "trial")
			for _, vm := range trial.VolumeMounts {
				require.NotEqual(t, "toolchain-rust", vm.Name)
			}
			for _, e := range trial.Env {
				require.NotEqual(t, "RUSTUP_HOME", e.Name)
				require.NotEqual(t, "CARGO_HOME", e.Name)
				require.NotEqual(t, "PATH", e.Name)
			}
		})
	}
}
