package kube

import (
	"fmt"

	"github.com/samber/oops"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/azylman/aerial/services/eval-launcher/internal/model"
)

const errDomain = "eval-launcher.kube"

const (
	labelAppName    = "app.kubernetes.io/name"
	labelManagedBy  = "app.kubernetes.io/managed-by"
	labelEvalRunID  = "aerial.dev/eval-run-id"
	labelEvalEngine = "aerial.dev/eval-engine"
	labelEvalMode   = "aerial.dev/eval-mode"

	runnerServiceAccount = "eval-runner"
	ghcrPullSecretName   = "ghcr-creds"
	runnerContainerName  = "runner"
	engineAgy            = "agy"
	engineClaude         = "claude"
	engineCodex          = "codex"
	engineMuse           = "muse"
	secretAuthMountDir   = "/secrets"
	agyAuthSecretKey     = "ANTIGRAVITY_OAUTH_TOKEN"
	agyAuthFilename      = "antigravity-oauth-token"
	agyAuthFilePath      = secretAuthMountDir + "/" + agyAuthFilename
	museAuthSecretKey    = "MUSE_AUTH_JSON"
	museAuthFilename     = "muse-auth.json"
	museAuthFilePath     = secretAuthMountDir + "/" + museAuthFilename
	volumeShare          = "share"
	postgresDBName       = "pulse"
	restateDataDir       = "/restate-data"

	gitSyncImage  = "registry.k8s.io/git-sync/git-sync:v4.8.0"
	postgresImage = "ghcr.io/cloudnative-pg/postgresql:19-system-trixie@sha256:789b58fff514c28a42844962951c0556cedecaa8d3f35678bc86162fddad9f18"
	natsImage     = "mirror.gcr.io/library/nats:2.15.3-alpine@sha256:558394a23dd3c36f2d3a64b51865fd09908010e80a542cea5e75c2af543ed62a"
	restateImage  = "docker.io/restatedev/restate:1.8.1-hotfix.2@sha256:e3a11e7c694cfe0c134eca1652992c068bef0bcba3caeec9d2a3b3bc50daa62e"

	databaseURL             = "postgres://pulse:pulse@127.0.0.1:5432/pulse?sslmode=disable"
	natsURL                 = "nats://127.0.0.1:4222"
	restateIngressURL       = "http://127.0.0.1:8081"
	restateAdminURL         = "http://127.0.0.1:9070"
	restateReplayIngressURL = "http://127.0.0.1:18080"
	restateReplayAdminURL   = "http://127.0.0.1:19070"
	restateAdvertiseURL     = "http://127.0.0.1:9080"

	defaultTTLSecondsAfterFinished int32 = 3600
	jobDeadlineHeadroomSeconds     int64 = 600
)

var engineSecretKey = map[string]string{
	"claude": "CLAUDE_CODE_OAUTH_TOKEN",
}

type secretAuthFile struct {
	volumeName string
	secretKey  string
	filename   string
	filePath   string
}

var engineAuthFiles = map[string]secretAuthFile{
	engineAgy: {
		volumeName: "agy-auth",
		secretKey:  agyAuthSecretKey,
		filename:   agyAuthFilename,
		filePath:   agyAuthFilePath,
	},
	engineMuse: {
		volumeName: "muse-auth",
		secretKey:  museAuthSecretKey,
		filename:   museAuthFilename,
		filePath:   museAuthFilePath,
	},
}

var validEngines = []string{engineAgy, engineClaude, engineCodex, engineMuse}

// JobTemplateConfig holds static, operator-configured defaults for eval Jobs.
// Callers of the HTTP API cannot override any of these fields.
type JobTemplateConfig struct {
	Namespace         string
	RunnerImage       string
	RunnerImages      map[string]string
	AerialRepoURL     string
	ArtifactsHostPath string
	CodexHostPath     string
	AuthSecretName    string
	NodeHostname      string
}

// RunnerImageForEngine returns the configured OCI image for the given engine,
// falling back to RunnerImage when no engine-specific override is set.
func (c JobTemplateConfig) RunnerImageForEngine(engine string) (string, error) {
	if img := c.RunnerImages[engine]; img != "" {
		return img, nil
	}
	if c.RunnerImage != "" {
		return c.RunnerImage, nil
	}
	return "", oops.In(errDomain).Errorf("no runner image configured for engine %q", engine)
}

// Validate checks that required operator configuration fields are populated.
func (c JobTemplateConfig) Validate() error {
	if c.Namespace == "" {
		return oops.In(errDomain).New("namespace is required")
	}
	if c.RunnerImage == "" {
		for _, eng := range validEngines {
			if c.RunnerImages[eng] == "" {
				return oops.In(errDomain).Errorf("runner_image or runner_images[%s] is required", eng)
			}
		}
	}
	if c.AerialRepoURL == "" {
		return oops.In(errDomain).New("aerial_repo_url is required")
	}
	if c.ArtifactsHostPath == "" {
		return oops.In(errDomain).New("artifacts_host_path is required")
	}
	if c.AuthSecretName == "" {
		return oops.In(errDomain).New("auth_secret_name is required")
	}
	return nil
}

// JobName returns the deterministic Kubernetes Job name for a run ID.
func JobName(runID string) string {
	return "eval-" + runID
}

// ArtifactsDir returns the container-side output directory for a run.
func ArtifactsDir(runID, engine, mode string) string {
	return fmt.Sprintf("/artifacts/%s/%s-%s", runID, engine, mode)
}

// BuildEvalJob constructs the hardcoded co-located batch/v1 Job for a validated RunRequest.
func BuildEvalJob(cfg JobTemplateConfig, req model.RunRequest) (*batchv1.Job, error) {
	if err := cfg.Validate(); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "invalid job template config")
	}
	if err := req.Validate(); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "invalid run request")
	}
	if req.Engine == engineCodex && cfg.CodexHostPath == "" {
		return nil, oops.In(errDomain).New("codex_host_path is required when engine is codex")
	}
	runnerImage, err := cfg.RunnerImageForEngine(req.Engine)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "resolve runner image")
	}

	outDir := ArtifactsDir(req.RunID, req.Engine, req.Mode)
	labels := map[string]string{
		labelAppName:    "eval-runner",
		labelManagedBy:  "eval-launcher",
		labelEvalRunID:  req.RunID,
		labelEvalEngine: req.Engine,
		labelEvalMode:   req.Mode,
	}

	runnerCmd, runnerArgs := buildRunnerCommand(req, outDir)
	runnerEnv := buildRunnerEnv(cfg, req)
	runnerMounts := []corev1.VolumeMount{
		{Name: volumeShare, MountPath: "/share", ReadOnly: true},
		{Name: "artifacts", MountPath: "/artifacts"},
	}

	volumes := []corev1.Volume{
		emptyDirVolume(volumeShare),
		emptyDirVolume("pgdata"),
		emptyDirVolume("nats-data"),
		emptyDirVolume("restate-data"),
		emptyDirVolume("restate-replay-data"),
		hostPathVolume("artifacts", cfg.ArtifactsHostPath, corev1.HostPathDirectoryOrCreate),
	}

	if req.Engine == engineCodex {
		runnerMounts = append(runnerMounts, corev1.VolumeMount{
			Name:      "codex-auth",
			MountPath: "/data/codex",
		})
		volumes = append(volumes, hostPathVolume("codex-auth", cfg.CodexHostPath, corev1.HostPathDirectory))
	}
	if authFile, ok := engineAuthFiles[req.Engine]; ok {
		runnerMounts = append(runnerMounts, corev1.VolumeMount{
			Name:      authFile.volumeName,
			MountPath: secretAuthMountDir,
			ReadOnly:  true,
		})
		volumes = append(volumes, secretFileVolume(authFile.volumeName, cfg.AuthSecretName, authFile.secretKey, authFile.filename))
	}

	var nodeSelector map[string]string
	if cfg.NodeHostname != "" {
		nodeSelector = map[string]string{
			"kubernetes.io/hostname": cfg.NodeHostname,
		}
	}

	backoffLimit := int32(0)
	ttl := defaultTTLSecondsAfterFinished
	deadline := int64(req.TimeoutSeconds) + jobDeadlineHeadroomSeconds
	automount := false
	privileged := true
	runnerUID := int64(1000)

	job := &batchv1.Job{
		Spec: batchv1.JobSpec{
			BackoffLimit:            &backoffLimit,
			TTLSecondsAfterFinished: &ttl,
			ActiveDeadlineSeconds:   &deadline,
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: labels,
				},
				Spec: corev1.PodSpec{
					RestartPolicy:                corev1.RestartPolicyNever,
					ServiceAccountName:           runnerServiceAccount,
					AutomountServiceAccountToken: &automount,
					SecurityContext: &corev1.PodSecurityContext{
						RunAsUser:  &runnerUID,
						RunAsGroup: &runnerUID,
						FSGroup:    &runnerUID,
					},
					ImagePullSecrets: []corev1.LocalObjectReference{
						{Name: ghcrPullSecretName},
					},
					NodeSelector: nodeSelector,
					InitContainers: []corev1.Container{
						buildArtifactsInitContainer(runnerImage),
						buildGitSyncInitContainer(cfg, req.GitRef),
						buildPostgresSidecar(),
						buildNATSSidecar(),
						buildRestateSidecar(),
						buildRestateReplaySidecar(),
					},
					Containers: []corev1.Container{
						{
							Name:    runnerContainerName,
							Image:   runnerImage,
							Command: runnerCmd,
							Args:    runnerArgs,
							Env:     runnerEnv,
							SecurityContext: &corev1.SecurityContext{
								Privileged: &privileged,
							},
							VolumeMounts: runnerMounts,
						},
					},
					Volumes: volumes,
				},
			},
		},
	}
	job.Name = JobName(req.RunID)
	job.Namespace = cfg.Namespace
	job.Labels = labels

	return job, nil
}

func buildRunnerCommand(req model.RunRequest, outDir string) ([]string, []string) {
	evalArgs := []string{
		"--engine", req.Engine,
		"--mode", req.Mode,
		"--spec", "/share/aerial/" + req.Spec,
		"--source-aerial-dir", "/share/aerial",
		"--out-dir", outDir,
		"--timeout", fmt.Sprintf("%ds", req.TimeoutSeconds),
		"--database-url", databaseURL,
		"--nats-url", natsURL,
		"--restate-ingress-url", restateIngressURL,
		"--restate-admin-url", restateAdminURL,
		"--restate-advertise-url", restateAdvertiseURL,
	}
	if req.Model != "" {
		evalArgs = append(evalArgs, "--model", req.Model)
	}
	if req.SeedDir != "" {
		evalArgs = append(evalArgs, "--seed-dir", "/share/aerial/"+req.SeedDir)
	}
	if req.PromptFile != "" {
		evalArgs = append(evalArgs, "--prompt-file", "/share/aerial/"+req.PromptFile)
	}
	if req.Skill != "" {
		evalArgs = append(evalArgs, "--skill", req.Skill)
	}
	if req.Engine == engineCodex {
		evalArgs = append(evalArgs, "--auth-rw-dir", "/data/codex")
	}
	if authFile, ok := engineAuthFiles[req.Engine]; ok {
		evalArgs = append(evalArgs, "--auth-file", authFile.filePath)
	}

	// All parameters are passed strictly via argv ($1, $2, "$@") with zero shell interpolation.
	const runnerShellHeader = `child=""; interrupted=0; ` +
		`on_sig() { interrupted=1; if [ -n "$child" ]; then kill -"$1" "$child" 2>/dev/null || true; fi; }; ` +
		`run_child() { [ "$interrupted" -eq 0 ] || return 143; "$@" & child="$!"; while :; do rc=0; wait "$child" || rc=$?; if [ "$rc" -ne 0 ] && kill -0 "$child" 2>/dev/null; then continue; fi; break; done; child=""; if [ "$interrupted" -ne 0 ] && [ "$rc" -eq 0 ]; then return 143; fi; return "$rc"; }; ` +
		`trap 'on_sig TERM' TERM; trap 'on_sig INT' INT; ` +
		`trap '/usr/local/bin/eval-runner --prune-binaries "$out_dir/workspace" || true' EXIT; `

	if req.Grader == "" {
		script := `out_dir="$1"; shift 1; ` + runnerShellHeader + `run_child /usr/local/bin/eval-runner "$@"`
		args := make([]string, 0, len(evalArgs)+1)
		args = append(args, outDir)
		args = append(args, evalArgs...)
		return shCommand(script), args
	}

	script := `out_dir="$1"; grader="$2"; shift 2; ` + runnerShellHeader + `run_child /usr/local/bin/eval-runner "$@"; run_child "/usr/local/bin/$grader" -workspace "$out_dir/workspace" -advertise-host 127.0.0.1 -out "$out_dir/grade.json"`
	args := make([]string, 0, len(evalArgs)+2)
	args = append(args, outDir, req.Grader)
	args = append(args, evalArgs...)
	return shCommand(script), args
}

func shCommand(script string) []string {
	return []string{"/bin/sh", "-eu", "-c", script, "--"}
}

func buildRunnerEnv(cfg JobTemplateConfig, req model.RunRequest) []corev1.EnvVar {
	env := []corev1.EnvVar{
		{Name: "DATABASE_URL", Value: databaseURL},
		{Name: "NATS_URL", Value: natsURL},
		{Name: "RESTATE_INGRESS_URL", Value: restateIngressURL},
		{Name: "RESTATE_ADMIN_URL", Value: restateAdminURL},
		{Name: "RESTATE_REPLAY_INGRESS_URL", Value: restateReplayIngressURL},
		{Name: "RESTATE_REPLAY_ADMIN_URL", Value: restateReplayAdminURL},
	}

	if secretKey, ok := engineSecretKey[req.Engine]; ok {
		env = append(env, secretEnvVar(secretKey, cfg.AuthSecretName, secretKey))
	}
	return env
}

func secretEnvVar(envName, secretName, key string) corev1.EnvVar {
	ref := &corev1.SecretKeySelector{Key: key}
	ref.Name = secretName
	return corev1.EnvVar{
		Name: envName,
		ValueFrom: &corev1.EnvVarSource{
			SecretKeyRef: ref,
		},
	}
}

func buildArtifactsInitContainer(runnerImage string) corev1.Container {
	rootUID := int64(0)
	return corev1.Container{
		Name:    "init-artifacts-dir",
		Image:   runnerImage,
		Command: []string{"/bin/sh", "-eu", "-c", "mkdir -p /artifacts && chown 1000:1000 /artifacts"},
		SecurityContext: &corev1.SecurityContext{
			RunAsUser:  &rootUID,
			RunAsGroup: &rootUID,
		},
		VolumeMounts: []corev1.VolumeMount{
			{Name: "artifacts", MountPath: "/artifacts"},
		},
	}
}

func buildGitSyncInitContainer(cfg JobTemplateConfig, gitRef string) corev1.Container {
	ref := gitRef
	if ref == "" {
		ref = "main"
	}
	return corev1.Container{
		Name:  "git-sync-aerial",
		Image: gitSyncImage,
		Args: []string{
			"--repo=" + cfg.AerialRepoURL,
			"--ref=" + ref,
			"--root=/share/.sync/aerial",
			"--link=/share/aerial",
			"--one-time",
		},
		Env: []corev1.EnvVar{
			{Name: "GIT_CONFIG_COUNT", Value: "1"},
			{Name: "GIT_CONFIG_KEY_0", Value: "safe.directory"},
			{Name: "GIT_CONFIG_VALUE_0", Value: "*"},
			{Name: "GITSYNC_USERNAME", Value: "x-access-token"},
			secretEnvVar("GITSYNC_PASSWORD", cfg.AuthSecretName, "GITHUB_PAT"),
		},
		VolumeMounts: []corev1.VolumeMount{
			{Name: volumeShare, MountPath: "/share"},
		},
	}
}

func emptyDirVolume(name string) corev1.Volume {
	var v corev1.Volume
	v.Name = name
	v.EmptyDir = &corev1.EmptyDirVolumeSource{}
	return v
}

func hostPathVolume(name, path string, typ corev1.HostPathType) corev1.Volume {
	var v corev1.Volume
	v.Name = name
	v.HostPath = &corev1.HostPathVolumeSource{
		Path: path,
		Type: &typ,
	}
	return v
}

func secretFileVolume(name, secretName, key, path string) corev1.Volume {
	mode := int32(0o400)
	var v corev1.Volume
	v.Name = name
	v.Secret = &corev1.SecretVolumeSource{
		SecretName:  secretName,
		DefaultMode: &mode,
		Items: []corev1.KeyToPath{
			{Key: key, Path: path},
		},
	}
	return v
}

func buildPostgresSidecar() corev1.Container {
	always := corev1.ContainerRestartPolicyAlways
	pgUID := int64(26)
	return corev1.Container{
		Name:          "postgres",
		Image:         postgresImage,
		RestartPolicy: &always,
		SecurityContext: &corev1.SecurityContext{
			RunAsUser:  &pgUID,
			RunAsGroup: &pgUID,
		},
		Command: []string{
			"bash", "-euo", "pipefail", "-c",
			`if [ ! -s "$PGDATA/PG_VERSION" ]; then
  initdb -D "$PGDATA" --username=postgres --auth-local=trust --auth-host=scram-sha-256
  echo "host all all 127.0.0.1/32 scram-sha-256" >> "$PGDATA/pg_hba.conf"
fi
if [ ! -f "$PGDATA/.initialized" ]; then
  pg_ctl -D "$PGDATA" -o "-c listen_addresses='' -c unix_socket_directories='/tmp'" -w start
  psql -h /tmp -U postgres -v ON_ERROR_STOP=1 -tc "SELECT 1 FROM pg_roles WHERE rolname = 'pulse'" | grep -q 1 || psql -h /tmp -U postgres -v ON_ERROR_STOP=1 -c "CREATE USER pulse WITH SUPERUSER PASSWORD 'pulse';"
  psql -h /tmp -U postgres -v ON_ERROR_STOP=1 -tc "SELECT 1 FROM pg_database WHERE datname = 'pulse'" | grep -q 1 || psql -h /tmp -U postgres -v ON_ERROR_STOP=1 -c "CREATE DATABASE pulse OWNER pulse;"
  pg_ctl -D "$PGDATA" -m fast -w stop
  touch "$PGDATA/.initialized"
fi
exec postgres -D "$PGDATA" -c listen_addresses='127.0.0.1' -c unix_socket_directories='/tmp'`,
		},
		Env: []corev1.EnvVar{
			{Name: "POSTGRES_DB", Value: postgresDBName},
			{Name: "POSTGRES_USER", Value: postgresDBName},
			{Name: "POSTGRES_PASSWORD", Value: postgresDBName},
			{Name: "PGDATA", Value: "/var/lib/postgresql/data/pgdata"},
		},
		VolumeMounts: []corev1.VolumeMount{
			{Name: "pgdata", MountPath: "/var/lib/postgresql/data"},
		},
		StartupProbe:   startupProbe(execProbe(2, 2, "pg_isready", "-h", "127.0.0.1", "-U", postgresDBName, "-d", postgresDBName)),
		ReadinessProbe: execProbe(2, 2, "pg_isready", "-h", "127.0.0.1", "-U", postgresDBName, "-d", postgresDBName),
	}
}

func buildNATSSidecar() corev1.Container {
	always := corev1.ContainerRestartPolicyAlways
	return corev1.Container{
		Name:          "nats",
		Image:         natsImage,
		RestartPolicy: &always,
		Args:          []string{"-js", "-sd", "/data/jetstream", "-m", "8222"},
		VolumeMounts: []corev1.VolumeMount{
			{Name: "nats-data", MountPath: "/data"},
		},
		StartupProbe:   startupProbe(httpProbe("/healthz", 8222, 1)),
		ReadinessProbe: httpProbe("/healthz", 8222, 1),
	}
}

func buildRestateSidecar() corev1.Container {
	always := corev1.ContainerRestartPolicyAlways
	return corev1.Container{
		Name:          "restate",
		Image:         restateImage,
		RestartPolicy: &always,
		Env: []corev1.EnvVar{
			{Name: "RESTATE_CLUSTER_NAME", Value: "skill-evals"},
			{Name: "RESTATE_BASE_DIR", Value: restateDataDir},
			{Name: "RESTATE_INGRESS__BIND_ADDRESS", Value: "0.0.0.0:8081"},
		},
		VolumeMounts: []corev1.VolumeMount{
			{Name: "restate-data", MountPath: restateDataDir},
		},
		StartupProbe:   startupProbe(httpProbe("/health", 9070, 2)),
		ReadinessProbe: httpProbe("/health", 9070, 2),
	}
}

func buildRestateReplaySidecar() corev1.Container {
	always := corev1.ContainerRestartPolicyAlways
	return corev1.Container{
		Name:          "restate-replay",
		Image:         restateImage,
		RestartPolicy: &always,
		Env: []corev1.EnvVar{
			{Name: "RESTATE_CLUSTER_NAME", Value: "skill-evals-replay"},
			{Name: "RESTATE_BASE_DIR", Value: restateDataDir},
			{Name: "RESTATE_BIND_ADDRESS", Value: "127.0.0.1:15122"},
			{Name: "RESTATE_WORKER__INVOKER__INACTIVITY_TIMEOUT", Value: "0s"},
			{Name: "RESTATE_INGRESS__BIND_ADDRESS", Value: "0.0.0.0:18080"},
			{Name: "RESTATE_ADMIN__BIND_ADDRESS", Value: "0.0.0.0:19070"},
		},
		VolumeMounts: []corev1.VolumeMount{
			{Name: "restate-replay-data", MountPath: restateDataDir},
		},
		StartupProbe:   startupProbe(httpProbe("/health", 19070, 2)),
		ReadinessProbe: httpProbe("/health", 19070, 2),
	}
}

func startupProbe(base *corev1.Probe) *corev1.Probe {
	base.FailureThreshold = 30
	return base
}

func execProbe(initialDelay, period int32, command ...string) *corev1.Probe {
	p := &corev1.Probe{
		InitialDelaySeconds: initialDelay,
		PeriodSeconds:       period,
	}
	p.Exec = &corev1.ExecAction{Command: command}
	return p
}

func httpProbe(path string, port, initialDelay int32) *corev1.Probe {
	p := &corev1.Probe{
		InitialDelaySeconds: initialDelay,
		PeriodSeconds:       2,
	}
	p.HTTPGet = &corev1.HTTPGetAction{
		Path: path,
		Port: intstr.FromInt32(port),
	}
	return p
}
