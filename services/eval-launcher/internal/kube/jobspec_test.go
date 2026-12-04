package kube_test

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"

	"github.com/azylman/aerial/services/eval-launcher/internal/kube"
	"github.com/azylman/aerial/services/eval-launcher/internal/model"
)

func testTemplateConfig() kube.JobTemplateConfig {
	return kube.JobTemplateConfig{
		Namespace:         "aerial",
		RunnerImage:       "ghcr.io/azylman/aerial-eval-runner:latest",
		AerialRepoURL:     "https://github.com/azylman/aerial.git",
		ArtifactsHostPath: "/var/lib/aerial/brain-data/eval-artifacts",
		CodexHostPath:     "/var/lib/aerial/brain-data/codex",
		AuthSecretName:    "eval-runner-auth",
		NodeHostname:      "control-plane-gpu",
	}
}

func claudeGraderRequest() model.RunRequest {
	return model.RunRequest{
		RunID:          "pulse-claude-01",
		Engine:         "claude",
		Mode:           "treatment",
		Model:          "claude-sonnet-4-6",
		Spec:           "evals/specs/pulse/requirements.md",
		Skill:          "system-design-resilience",
		Grader:         "pulse-chaos",
		TimeoutSeconds: 1800,
	}
}

func TestBuildEvalJob_MetadataAndPodSecurity(t *testing.T) {
	t.Parallel()

	job, err := kube.BuildEvalJob(testTemplateConfig(), claudeGraderRequest())
	require.NoError(t, err, "BuildEvalJob()")
	require.Equal(t, "eval-pulse-claude-01", job.Name, "job name")
	require.Equal(t, "aerial", job.Namespace, "job namespace")
	require.NotNil(t, job.Spec.BackoffLimit, "BackoffLimit")
	require.Equal(t, int32(0), *job.Spec.BackoffLimit, "BackoffLimit")
	require.NotNil(t, job.Spec.TTLSecondsAfterFinished, "TTLSecondsAfterFinished")
	require.Equal(t, int32(3600), *job.Spec.TTLSecondsAfterFinished, "TTLSecondsAfterFinished")

	podSpec := job.Spec.Template.Spec
	require.Equal(t, "eval-runner", podSpec.ServiceAccountName, "ServiceAccountName")
	require.NotNil(t, podSpec.AutomountServiceAccountToken, "AutomountServiceAccountToken")
	require.False(t, *podSpec.AutomountServiceAccountToken, "AutomountServiceAccountToken")
	require.NotNil(t, podSpec.SecurityContext, "PodSecurityContext")
	require.NotNil(t, podSpec.SecurityContext.RunAsUser, "RunAsUser")
	require.Equal(t, int64(1000), *podSpec.SecurityContext.RunAsUser, "RunAsUser")
	require.NotNil(t, podSpec.SecurityContext.RunAsGroup, "RunAsGroup")
	require.Equal(t, int64(1000), *podSpec.SecurityContext.RunAsGroup, "RunAsGroup")
	require.NotNil(t, podSpec.SecurityContext.FSGroup, "FSGroup")
	require.Equal(t, int64(1000), *podSpec.SecurityContext.FSGroup, "FSGroup")
	require.Equal(t, "control-plane-gpu", podSpec.NodeSelector["kubernetes.io/hostname"], "NodeSelector = %v", podSpec.NodeSelector)
}

func TestBuildEvalJob_SidecarsAndInitContainers(t *testing.T) {
	t.Parallel()

	job, err := kube.BuildEvalJob(testTemplateConfig(), claudeGraderRequest())
	require.NoError(t, err, "BuildEvalJob()")

	inits := job.Spec.Template.Spec.InitContainers
	require.Len(t, inits, 6, "InitContainers")
	require.Equal(t, "init-artifacts-dir", inits[0].Name, "init[0] name")
	require.Nil(t, inits[0].RestartPolicy, "init[0] must be one-shot")
	require.NotNil(t, inits[0].SecurityContext, "init-artifacts-dir must run as uid 0 to chown hostPath")
	require.NotNil(t, inits[0].SecurityContext.RunAsUser, "init-artifacts-dir must run as uid 0 to chown hostPath")
	require.Equal(t, int64(0), *inits[0].SecurityContext.RunAsUser, "init-artifacts-dir must run as uid 0 to chown hostPath")
	require.Equal(t, "git-sync-aerial", inits[1].Name, "init[1] name")
	require.Nil(t, inits[1].RestartPolicy, "init[1] must be one-shot")
	require.Contains(t, inits[1].Args, "--ref=main", "git-sync-aerial Args for empty GitRef")
	for _, c := range inits[2:] {
		require.NotNil(t, c.RestartPolicy, "sidecar %s RestartPolicy", c.Name)
		require.Equal(t, corev1.ContainerRestartPolicyAlways, *c.RestartPolicy, "sidecar %s RestartPolicy", c.Name)
		require.NotNil(t, c.StartupProbe, "sidecar %s missing StartupProbe", c.Name)
	}

	assertGitSyncRef(t, "eval/round-1", "--ref=eval/round-1")
	assertGitSyncRef(t, "0123456789abcdef0123456789abcdef01234567", "--ref=0123456789abcdef0123456789abcdef01234567")
}

func assertGitSyncRef(t *testing.T, gitRef, wantArg string) {
	t.Helper()
	req := claudeGraderRequest()
	req.GitRef = gitRef
	gotJob, err := kube.BuildEvalJob(testTemplateConfig(), req)
	require.NoError(t, err, "BuildEvalJob(%q)", gitRef)
	gitSync := gotJob.Spec.Template.Spec.InitContainers[1]
	require.Contains(t, gitSync.Args, wantArg, "git-sync-aerial Args")
}

func TestBuildEvalJob_ClaudeAuthAndGrader(t *testing.T) {
	t.Parallel()

	job, err := kube.BuildEvalJob(testTemplateConfig(), claudeGraderRequest())
	require.NoError(t, err, "BuildEvalJob()")

	podSpec := job.Spec.Template.Spec
	runner := podSpec.Containers[0]
	require.NotNil(t, runner.SecurityContext, "runner must be privileged for bubblewrap")
	require.NotNil(t, runner.SecurityContext.Privileged, "runner must be privileged for bubblewrap")
	require.True(t, *runner.SecurityContext.Privileged, "runner must be privileged for bubblewrap")

	envNames := make([]string, 0, len(runner.Env))
	for _, e := range runner.Env {
		envNames = append(envNames, e.Name)
	}
	require.Contains(t, envNames, "CLAUDE_CODE_OAUTH_TOKEN", "runner env")
	require.NotContains(t, envNames, "GEMINI_API_KEY", "unexpected non-claude secret keys in runner env")
	require.NotContains(t, envNames, "MUSE_API_KEY", "unexpected non-claude secret keys in runner env")
	require.Len(t, runner.Command, 5, "runner.Command = %v, want [/bin/sh -eu -c <script> --]", runner.Command)
	require.Equal(t, "/bin/sh", runner.Command[0], "runner.Command[0]")
	require.Equal(t, "-eu", runner.Command[1], "runner.Command[1]")
	require.Equal(t, "-c", runner.Command[2], "runner.Command[2]")
	require.Equal(t, "--", runner.Command[4], "runner.Command[4]")
	script := runner.Command[3]
	for _, forbidden := range []string{"pulse-claude-01", "pulse-chaos", "claude-sonnet-4-6", "system-design-resilience"} {
		require.NotContains(t, script, forbidden, "runner script must not interpolate request value %q", forbidden)
	}
	require.GreaterOrEqual(t, len(runner.Args), 3, "runner.Args too short: %v", runner.Args)
	require.Equal(t, "/artifacts/pulse-claude-01/claude-treatment", runner.Args[0], "runner.Args[0]")
	require.Equal(t, "pulse-chaos", runner.Args[1], "runner.Args[1]")
	require.Equal(t, "--engine", runner.Args[2], "runner.Args[2]")
}

func TestBuildEvalJob_CodexMountsAuthDirOnly(t *testing.T) {
	t.Parallel()

	req := model.RunRequest{
		RunID:          "pulse-codex-01",
		Engine:         "codex",
		Mode:           "control",
		Spec:           "evals/specs/pulse/requirements.md",
		TimeoutSeconds: 900,
	}

	job, err := kube.BuildEvalJob(testTemplateConfig(), req)
	require.NoError(t, err, "BuildEvalJob()")

	podSpec := job.Spec.Template.Spec
	runner := podSpec.Containers[0]
	require.Len(t, runner.Command, 5, "runner.Command = %v, want [/bin/sh -eu -c <script> --]", runner.Command)
	script := runner.Command[3]
	require.NotContains(t, script, "pulse-codex-01", "runner script must not interpolate request value")
	require.GreaterOrEqual(t, len(runner.Args), 2, "runner.Args too short: %v", runner.Args)
	require.Equal(t, "/artifacts/pulse-codex-01/codex-control", runner.Args[0], "runner.Args[0]")
	require.Equal(t, "--engine", runner.Args[1], "runner.Args[1]")
	require.Contains(t, runner.Args, "--auth-rw-dir", "runner args")
	require.Contains(t, runner.Args, "/data/codex", "runner args")
	for _, e := range runner.Env {
		require.False(t, e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil, "codex engine must not mount secret key %s", e.Name)
	}

	var foundCodexVol bool
	for _, v := range podSpec.Volumes {
		if v.Name == "codex-auth" && v.HostPath != nil && v.HostPath.Path == "/var/lib/aerial/brain-data/codex" {
			foundCodexVol = true
		}
	}
	require.True(t, foundCodexVol, "expected codex-auth hostPath volume for codex engine")
}

func TestBuildEvalJob_AgyMountsOAuthTokenFile(t *testing.T) {
	t.Parallel()

	req := model.RunRequest{
		RunID:          "forge-v2-agy-control",
		Engine:         "agy",
		Mode:           "control",
		Model:          "gemini-4-hydrogen-medium",
		Spec:           "evals/specs/spec-02-dag-orchestrator/requirements.md",
		TimeoutSeconds: 1800,
	}

	job, err := kube.BuildEvalJob(testTemplateConfig(), req)
	require.NoError(t, err, "BuildEvalJob()")

	podSpec := job.Spec.Template.Spec
	runner := podSpec.Containers[0]
	for _, e := range runner.Env {
		require.NotEqual(t, "GEMINI_API_KEY", e.Name, "agy engine must not require GEMINI_API_KEY secret env var")
	}
	require.Contains(t, runner.Args, "--auth-file", "runner args")
	require.Contains(t, runner.Args, "/secrets/antigravity-oauth-token", "runner args")
	assertReadOnlyMount(t, runner.VolumeMounts, "agy-auth", "/secrets")
	assertSecretVolumeItem(t, podSpec.Volumes, "agy-auth", "eval-runner-auth", "ANTIGRAVITY_OAUTH_TOKEN", "antigravity-oauth-token")
}

func TestBuildEvalJob_MuseMountsAuthJSONFile(t *testing.T) {
	t.Parallel()

	req := model.RunRequest{
		RunID:          "crucible-muse-control",
		Engine:         "muse",
		Mode:           "control",
		Model:          "muse-default",
		Spec:           "evals/specs/spec-04-crucible/requirements.md",
		TimeoutSeconds: 1800,
	}

	job, err := kube.BuildEvalJob(testTemplateConfig(), req)
	require.NoError(t, err, "BuildEvalJob()")

	podSpec := job.Spec.Template.Spec
	runner := podSpec.Containers[0]
	for _, e := range runner.Env {
		require.NotContains(t, []string{"MUSE_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN"}, e.Name, "muse engine must not inject secret env var %s", e.Name)
	}
	require.Contains(t, runner.Args, "--auth-file", "runner args")
	require.Contains(t, runner.Args, "/secrets/muse-auth.json", "runner args")
	assertReadOnlyMount(t, runner.VolumeMounts, "muse-auth", "/secrets")
	assertSecretVolumeItem(t, podSpec.Volumes, "muse-auth", "eval-runner-auth", "MUSE_AUTH_JSON", "muse-auth.json")
}

func assertReadOnlyMount(t *testing.T, mounts []corev1.VolumeMount, name, mountPath string) {
	t.Helper()
	for _, m := range mounts {
		if m.Name == name && m.MountPath == mountPath && m.ReadOnly {
			return
		}
	}
	require.FailNow(t, "expected read-only volumeMount", "%s at %s, got %+v", name, mountPath, mounts)
}

func assertSecretVolumeItem(t *testing.T, volumes []corev1.Volume, volName, secretName, key, path string) {
	t.Helper()
	for _, v := range volumes {
		if v.Name != volName || v.Secret == nil || v.Secret.SecretName != secretName || len(v.Secret.Items) != 1 {
			continue
		}
		item := v.Secret.Items[0]
		if item.Key == key && item.Path == path {
			return
		}
	}
	require.FailNow(t, "expected secret volume projection", "%s projecting %s/%s -> %s", volName, secretName, key, path)
}

func TestJobTemplateConfigValidate_Errors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		cfg  kube.JobTemplateConfig
	}{
		{name: "missing namespace", cfg: kube.JobTemplateConfig{RunnerImage: "img", AerialRepoURL: "url", ArtifactsHostPath: "/a", AuthSecretName: "s"}},
		{name: "missing runner_image and runner_images", cfg: kube.JobTemplateConfig{Namespace: "aerial", AerialRepoURL: "url", ArtifactsHostPath: "/a", AuthSecretName: "s"}},
		{name: "partial runner_images without fallback", cfg: kube.JobTemplateConfig{Namespace: "aerial", RunnerImages: map[string]string{"agy": "img-agy", "claude": "img-claude", "codex": "img-codex"}, AerialRepoURL: "url", ArtifactsHostPath: "/a", AuthSecretName: "s"}},
		{name: "missing aerial_repo_url", cfg: kube.JobTemplateConfig{Namespace: "aerial", RunnerImage: "img", ArtifactsHostPath: "/a", AuthSecretName: "s"}},
		{name: "missing artifacts_host_path", cfg: kube.JobTemplateConfig{Namespace: "aerial", RunnerImage: "img", AerialRepoURL: "url", AuthSecretName: "s"}},
		{name: "missing auth_secret_name", cfg: kube.JobTemplateConfig{Namespace: "aerial", RunnerImage: "img", AerialRepoURL: "url", ArtifactsHostPath: "/a"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Error(t, tc.cfg.Validate(), "Validate()")
			_, err := kube.BuildEvalJob(tc.cfg, claudeGraderRequest())
			require.Error(t, err, "BuildEvalJob()")
		})
	}
}

func TestBuildEvalJob_ValidationErrors(t *testing.T) {
	t.Parallel()

	_, err := kube.BuildEvalJob(testTemplateConfig(), model.RunRequest{RunID: "INVALID"})
	require.Error(t, err, "expected error for invalid RunRequest")

	cfg := testTemplateConfig()
	cfg.CodexHostPath = ""
	req := claudeGraderRequest()
	req.Engine = "codex"
	_, err = kube.BuildEvalJob(cfg, req)
	require.Error(t, err, "expected error for codex with empty CodexHostPath")
}

func TestBuildEvalJob_SeedDirAndPromptFile(t *testing.T) {
	t.Parallel()

	t.Run("omitted when empty", func(t *testing.T) {
		t.Parallel()
		job, err := kube.BuildEvalJob(testTemplateConfig(), claudeGraderRequest())
		require.NoError(t, err, "BuildEvalJob()")
		args := job.Spec.Template.Spec.Containers[0].Args
		require.NotContains(t, args, "--seed-dir", "did not expect --seed-dir when SeedDir is empty")
		require.NotContains(t, args, "--prompt-file", "did not expect --prompt-file when PromptFile is empty")
	})

	t.Run("emitted with /share/aerial prefix when set", func(t *testing.T) {
		t.Parallel()
		req := model.RunRequest{
			RunID:          "dockyard-claude-01",
			Engine:         "claude",
			Mode:           "treatment",
			Spec:           "evals/specs/spec-05-brownfield/requirements.md",
			SeedDir:        "evals/specs/spec-05-brownfield/seed",
			PromptFile:     "evals/specs/spec-05-brownfield/prompt.md",
			Grader:         "dockyard-chaos",
			TimeoutSeconds: 1800,
		}
		job, err := kube.BuildEvalJob(testTemplateConfig(), req)
		require.NoError(t, err, "BuildEvalJob()")
		args := job.Spec.Template.Spec.Containers[0].Args
		assertFlagValue(t, args, "--seed-dir", "/share/aerial/evals/specs/spec-05-brownfield/seed")
		assertFlagValue(t, args, "--prompt-file", "/share/aerial/evals/specs/spec-05-brownfield/prompt.md")
	})
}

func TestJobTemplateConfig_RunnerImageForEngine(t *testing.T) {
	t.Parallel()

	perEngineImages := map[string]string{
		"agy":    "ghcr.io/azylman/aerial-eval-runner-agy:latest",
		"claude": "ghcr.io/azylman/aerial-eval-runner-claude:latest",
		"codex":  "ghcr.io/azylman/aerial-eval-runner-codex:latest",
		"muse":   "ghcr.io/azylman/aerial-eval-runner-muse:latest",
	}

	tests := []struct {
		name    string
		cfg     kube.JobTemplateConfig
		engine  string
		wantImg string
		wantErr bool
	}{
		{
			name: "per-engine image selected over fallback",
			cfg: kube.JobTemplateConfig{
				RunnerImage:  "ghcr.io/azylman/aerial-eval-runner:latest",
				RunnerImages: perEngineImages,
			},
			engine:  "claude",
			wantImg: "ghcr.io/azylman/aerial-eval-runner-claude:latest",
		},
		{
			name: "per-engine image without fallback",
			cfg: kube.JobTemplateConfig{
				RunnerImages: perEngineImages,
			},
			engine:  "agy",
			wantImg: "ghcr.io/azylman/aerial-eval-runner-agy:latest",
		},
		{
			name: "fallback to RunnerImage when engine missing from map",
			cfg: kube.JobTemplateConfig{
				RunnerImage:  "ghcr.io/azylman/aerial-eval-runner:latest",
				RunnerImages: map[string]string{"agy": "ghcr.io/azylman/aerial-eval-runner-agy:latest"},
			},
			engine:  "codex",
			wantImg: "ghcr.io/azylman/aerial-eval-runner:latest",
		},
		{
			name:    "error when neither per-engine nor fallback configured",
			cfg:     kube.JobTemplateConfig{},
			engine:  "muse",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := tc.cfg.RunnerImageForEngine(tc.engine)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantImg, got)
		})
	}
}

func TestBuildEvalJob_PerEngineRunnerImage(t *testing.T) {
	t.Parallel()

	cfg := testTemplateConfig()
	cfg.RunnerImage = ""
	cfg.RunnerImages = map[string]string{
		"agy":    "ghcr.io/azylman/aerial-eval-runner-agy:v1",
		"claude": "ghcr.io/azylman/aerial-eval-runner-claude:v1",
		"codex":  "ghcr.io/azylman/aerial-eval-runner-codex:v1",
		"muse":   "ghcr.io/azylman/aerial-eval-runner-muse:v1",
	}

	for _, tc := range []struct {
		engine  string
		wantImg string
	}{
		{engine: "agy", wantImg: "ghcr.io/azylman/aerial-eval-runner-agy:v1"},
		{engine: "claude", wantImg: "ghcr.io/azylman/aerial-eval-runner-claude:v1"},
		{engine: "codex", wantImg: "ghcr.io/azylman/aerial-eval-runner-codex:v1"},
		{engine: "muse", wantImg: "ghcr.io/azylman/aerial-eval-runner-muse:v1"},
	} {
		t.Run(tc.engine, func(t *testing.T) {
			t.Parallel()
			req := claudeGraderRequest()
			req.Engine = tc.engine
			job, err := kube.BuildEvalJob(cfg, req)
			require.NoError(t, err)
			require.Equal(t, tc.wantImg, job.Spec.Template.Spec.InitContainers[0].Image, "init-artifacts-dir image")
			require.Equal(t, tc.wantImg, job.Spec.Template.Spec.Containers[0].Image, "runner image")
		})
	}
}

func assertFlagValue(t *testing.T, args []string, flag, want string) {
	t.Helper()
	idx := slices.Index(args, flag)
	require.GreaterOrEqual(t, idx, 0, "expected %s %s in args, got %v", flag, want, args)
	require.Less(t, idx+1, len(args), "expected %s %s in args, got %v", flag, want, args)
	require.Equal(t, want, args[idx+1], "%s", flag)
}
