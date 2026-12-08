package kube

import (
	"fmt"
	"slices"
	"strings"

	"github.com/samber/oops"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"

	"github.com/azylman/aerial/services/rrsi-evaluator/internal/model"
)

const errDomain = "rrsi-evaluator.kube"

const (
	labelAppName    = "app.kubernetes.io/name"
	labelManagedBy  = "app.kubernetes.io/managed-by"
	labelEvalRunID  = "aerial.dev/rrsi-run-id"
	labelEvalEngine = "aerial.dev/rrsi-engine"
	labelEvalMode   = "aerial.dev/rrsi-mode"

	runnerServiceAccount     = "rrsi-trial"
	trialContainerName       = "trial"
	verifyContainerName      = "verify"
	defaultDomainImagePrefix = "ghcr.io/azylman/rrsi-domain-"
	defaultDomainImageTag    = "latest"
	engineAgy                = "agy"
	engineClaude             = "claude"
	engineCodex              = "codex"
	engineMuse               = "muse"
	secretAuthMountDir       = "/secrets"
	agyAuthSecretKey         = "ANTIGRAVITY_OAUTH_TOKEN"
	agyAuthFilename          = "antigravity-oauth-token"
	agyAuthFilePath          = secretAuthMountDir + "/" + agyAuthFilename
	museAuthSecretKey        = "MUSE_AUTH_JSON"
	museAuthFilename         = "muse-auth.json"
	museAuthFilePath         = secretAuthMountDir + "/" + museAuthFilename
	volumeShare              = "share"
	volumeArtifacts          = "artifacts"
	shareMountDir            = "/share"
	artifactsMountDir        = "/artifacts"
	volumeRRSIBin            = "rrsi-bin"
	rrsiBinMountDir          = "/opt/rrsi"
	rrsiTrialBinPath         = rrsiBinMountDir + "/rrsi-trial"
	volumeRustToolchain      = "toolchain-rust"
	rustToolchainMountDir    = "/opt/rust"
	rustDomainPrefix         = "writing-rust/"
	rustupHomeValue          = "/opt/rust/rustup"
	cargoHomeValue           = "/tmp/cargo"
	rustCargoBinDir          = "/opt/rust/cargo/bin"
	defaultTrialPath         = rustCargoBinDir + ":/opt/harness/bin:/opt/npm-global/bin:/usr/local/go/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	postgresDBName           = "pulse"
	restateDataDir           = "/restate-data"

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

// JobTemplateConfig holds static, operator-configured defaults for RRSI trial Jobs.
type JobTemplateConfig struct {
	Namespace           string
	TrialHarnessImage   string
	RunnerImage         string
	RunnerImages        map[string]string
	AllowedRunnerImages []string
	HarnessImagePrefix  string
	RustToolchainImage  string
	DomainImagePrefix   string
	DomainImageTag      string
	AllowedDomainImages []string
	AerialRepoURL       string
	DomainsRepoURL      string
	ArtifactsHostPath   string
	CodexHostPath       string
	AuthSecretName      string
	ImagePullSecret     string
	NodeHostname        string
}

// EffectiveDomainImage resolves the OCI image for the domain spec and verify containers.
func (c JobTemplateConfig) EffectiveDomainImage(domain, reqDomainImage string) string {
	if reqDomainImage != "" {
		return reqDomainImage
	}
	prefix := c.DomainImagePrefix
	if prefix == "" {
		prefix = defaultDomainImagePrefix
	}
	tag := c.DomainImageTag
	if tag == "" {
		tag = defaultDomainImageTag
	}
	return prefix + strings.ReplaceAll(domain, "/", "-") + ":" + tag
}

// IsAllowedDomainImage reports whether reqDomainImage is authorized by the operator configuration.
func (c JobTemplateConfig) IsAllowedDomainImage(domain, reqDomainImage string) bool {
	if reqDomainImage == "" {
		return true
	}
	if reqDomainImage == c.EffectiveDomainImage(domain, "") {
		return true
	}
	return slices.Contains(c.AllowedDomainImages, reqDomainImage)
}

// IsAllowedRunnerImage reports whether reqRunnerImage is authorized by the operator configuration.
// Empty requests always use the operator default. Otherwise the image must match TrialHarnessImage,
// RunnerImage, a configured per-engine RunnerImages entry, or an explicit entry in AllowedRunnerImages.
func (c JobTemplateConfig) IsAllowedRunnerImage(reqRunnerImage string) bool {
	if reqRunnerImage == "" {
		return true
	}
	if reqRunnerImage == c.TrialHarnessImage || (c.RunnerImage != "" && reqRunnerImage == c.RunnerImage) {
		return true
	}
	for _, img := range c.RunnerImages {
		if img != "" && reqRunnerImage == img {
			return true
		}
	}
	return slices.Contains(c.AllowedRunnerImages, reqRunnerImage)
}

// EffectiveRunnerImage resolves the OCI image for the runner container:
// request override > per-engine --runner-image-<engine> > operator --runner-image > operator --trial-harness-image.
func (c JobTemplateConfig) EffectiveRunnerImage(engine, reqRunnerImage string) string {
	if reqRunnerImage != "" {
		return reqRunnerImage
	}
	if img := c.RunnerImages[engine]; img != "" {
		return img
	}
	if c.RunnerImage != "" {
		return c.RunnerImage
	}
	return c.TrialHarnessImage
}

// Validate checks that required operator configuration fields are populated.
func (c JobTemplateConfig) Validate() error {
	if c.Namespace == "" {
		return oops.In(errDomain).New("namespace is required")
	}
	if c.TrialHarnessImage == "" {
		return oops.In(errDomain).New("trial_harness_image is required")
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
	return "rrsi-" + runID
}

// ArtifactsDir returns the container-side output directory for a run.
func ArtifactsDir(runID, engine, mode string) string {
	return fmt.Sprintf("/artifacts/%s/%s-%s", runID, engine, mode)
}

// BuildEvalJob constructs the co-located batch/v1 Job for a validated RunRequest.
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
	if !cfg.IsAllowedRunnerImage(req.RunnerImage) {
		return nil, oops.In(errDomain).With("runner_image", req.RunnerImage).Errorf("%w: %s", ErrRunnerImageNotAllowed, req.RunnerImage)
	}
	if !cfg.IsAllowedDomainImage(req.Domain, req.DomainImage) {
		return nil, oops.In(errDomain).With("domain_image", req.DomainImage).Errorf("%w: %s", ErrDomainImageNotAllowed, req.DomainImage)
	}

	runnerImage := cfg.EffectiveRunnerImage(req.Engine, req.RunnerImage)
	domainImage := cfg.EffectiveDomainImage(req.Domain, req.DomainImage)
	outDir := ArtifactsDir(req.RunID, req.Engine, req.Mode)
	labels := map[string]string{
		labelAppName:    "rrsi-trial",
		labelManagedBy:  "rrsi-evaluator",
		labelEvalRunID:  req.RunID,
		labelEvalEngine: req.Engine,
		labelEvalMode:   req.Mode,
	}

	runnerCmd, runnerArgs := buildRunnerCommand(req, outDir)
	runnerEnv := buildRunnerEnv(cfg, req)
	runnerMounts := []corev1.VolumeMount{
		{Name: volumeShare, MountPath: shareMountDir, ReadOnly: true},
		{Name: volumeRRSIBin, MountPath: rrsiBinMountDir, ReadOnly: true},
		{Name: volumeArtifacts, MountPath: artifactsMountDir},
	}

	volumes := []corev1.Volume{
		emptyDirVolume(volumeShare),
		emptyDirVolume(volumeRRSIBin),
		emptyDirVolume("tmp"),
		emptyDirVolume("pgdata"),
		emptyDirVolume("nats-data"),
		emptyDirVolume("restate-data"),
		emptyDirVolume("restate-replay-data"),
		hostPathVolume(volumeArtifacts, cfg.ArtifactsHostPath, corev1.HostPathDirectoryOrCreate),
	}

	if cfg.HarnessImagePrefix != "" {
		runnerMounts = append(runnerMounts, corev1.VolumeMount{Name: "harness", MountPath: "/opt/harness", ReadOnly: true})
		volumes = append(volumes, imageVolume("harness", cfg.HarnessImagePrefix+req.Engine+":latest"))
	}
	if wantsRustToolchain(cfg, req) {
		runnerMounts = append(runnerMounts, corev1.VolumeMount{
			Name:      volumeRustToolchain,
			MountPath: rustToolchainMountDir,
			ReadOnly:  true,
		})
		volumes = append(volumes, imageVolume(volumeRustToolchain, cfg.RustToolchainImage))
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

	var imagePullSecrets []corev1.LocalObjectReference
	if cfg.ImagePullSecret != "" {
		imagePullSecrets = []corev1.LocalObjectReference{
			{Name: cfg.ImagePullSecret},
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
					ImagePullSecrets: imagePullSecrets,
					NodeSelector:     nodeSelector,
					InitContainers: []corev1.Container{
						buildArtifactsInitContainer(cfg.TrialHarnessImage),
						buildRRSIBinInitContainer(cfg.TrialHarnessImage),
						buildGitSyncInitContainer("git-sync-aerial", cfg.AerialRepoURL, req.GitRef, "/share/.sync/aerial", "/share/aerial", cfg.AuthSecretName),
						buildDomainSpecInitContainer(domainImage),
						buildPostgresSidecar(),
						buildNATSSidecar(),
						buildRestateSidecar(),
						buildRestateReplaySidecar(),
						{
							Name:            trialContainerName,
							Image:           runnerImage,
							ImagePullPolicy: corev1.PullAlways,
							Command:         runnerCmd,
							Args:            runnerArgs,
							Env:             runnerEnv,
							SecurityContext: &corev1.SecurityContext{
								Privileged: &privileged,
							},
							VolumeMounts: runnerMounts,
						},
					},
					Containers: []corev1.Container{
						buildVerifyContainer(domainImage, outDir),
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

func imageVolume(name, reference string) corev1.Volume {
	return corev1.Volume{
		Name: name,
		Image: &corev1.ImageVolumeSource{
			Reference:  reference,
			PullPolicy: corev1.PullAlways,
		},
	}
}

func buildRunnerCommand(req model.RunRequest, outDir string) ([]string, []string) {
	args := []string{
		"--skip-verify",
		"--engine", req.Engine,
		"--mode", req.Mode,
		"--domain-dir", "/share/domain",
		"--domains-root", shareMountDir,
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
		args = append(args, "--model", req.Model)
	}
	if req.Engine == engineCodex {
		args = append(args, "--auth-rw-dir", "/data/codex")
	}
	if authFile, ok := engineAuthFiles[req.Engine]; ok {
		args = append(args, "--auth-file", authFile.filePath)
	}
	return []string{rrsiTrialBinPath}, args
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
	if wantsRustToolchain(cfg, req) {
		env = append(env,
			corev1.EnvVar{Name: "RUSTUP_HOME", Value: rustupHomeValue},
			corev1.EnvVar{Name: "CARGO_HOME", Value: cargoHomeValue},
			corev1.EnvVar{Name: "PATH", Value: defaultTrialPath},
		)
	}
	return env
}

func wantsRustToolchain(cfg JobTemplateConfig, req model.RunRequest) bool {
	return cfg.RustToolchainImage != "" && strings.HasPrefix(req.Domain, rustDomainPrefix)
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

func optionalSecretEnvVar(envName, secretName, key string) corev1.EnvVar {
	optional := true
	ev := secretEnvVar(envName, secretName, key)
	ev.ValueFrom.SecretKeyRef.Optional = &optional
	return ev
}

func shCommand(script string) []string {
	return []string{"/bin/sh", "-eu", "-c", script}
}

func buildDomainSpecInitContainer(domainImage string) corev1.Container {
	return corev1.Container{
		Name:            "init-domain-spec",
		Image:           domainImage,
		ImagePullPolicy: corev1.PullAlways,
		Command:         shCommand("mkdir -p /share/domain && cp -a /domain/spec/. /share/domain/"),
		VolumeMounts: []corev1.VolumeMount{
			{Name: volumeShare, MountPath: shareMountDir},
		},
	}
}

func buildVerifyContainer(domainImage, outDir string) corev1.Container {
	allowPrivEsc := false
	return corev1.Container{
		Name:            verifyContainerName,
		Image:           domainImage,
		ImagePullPolicy: corev1.PullAlways,
		Command:         []string{"/domain/verify"},
		Args: []string{
			"-workspace", outDir + "/workspace",
			"-advertise-host", "127.0.0.1",
			"-out", outDir + "/grade.json",
		},
		Env: []corev1.EnvVar{
			{Name: "DATABASE_URL", Value: databaseURL},
			{Name: "NATS_URL", Value: natsURL},
			{Name: "RESTATE_INGRESS_URL", Value: restateIngressURL},
			{Name: "RESTATE_ADMIN_URL", Value: restateAdminURL},
			{Name: "RESTATE_REPLAY_INGRESS_URL", Value: restateReplayIngressURL},
			{Name: "RESTATE_REPLAY_ADMIN_URL", Value: restateReplayAdminURL},
			{Name: "GOCACHE", Value: "/tmp/go-build"},
			{Name: "HOME", Value: "/tmp"},
		},
		SecurityContext: &corev1.SecurityContext{
			AllowPrivilegeEscalation: &allowPrivEsc,
			Capabilities: &corev1.Capabilities{
				Drop: []corev1.Capability{"ALL"},
			},
		},
		VolumeMounts: []corev1.VolumeMount{
			{Name: volumeArtifacts, MountPath: artifactsMountDir},
			{Name: "tmp", MountPath: "/tmp"},
		},
	}
}

func buildArtifactsInitContainer(trialHarnessImage string) corev1.Container {
	rootUID := int64(0)
	return corev1.Container{
		Name:            "init-artifacts-dir",
		Image:           trialHarnessImage,
		ImagePullPolicy: corev1.PullAlways,
		Command:         shCommand("mkdir -p /artifacts && chown 1000:1000 /artifacts"),
		SecurityContext: &corev1.SecurityContext{
			RunAsUser:  &rootUID,
			RunAsGroup: &rootUID,
		},
		VolumeMounts: []corev1.VolumeMount{
			{Name: volumeArtifacts, MountPath: artifactsMountDir},
		},
	}
}

func buildRRSIBinInitContainer(trialHarnessImage string) corev1.Container {
	return corev1.Container{
		Name:            "init-rrsi-bin",
		Image:           trialHarnessImage,
		ImagePullPolicy: corev1.PullAlways,
		Command:         shCommand("cp /usr/local/bin/rrsi-trial /opt/rrsi/rrsi-trial && chmod 0755 /opt/rrsi/rrsi-trial"),
		VolumeMounts: []corev1.VolumeMount{
			{Name: volumeRRSIBin, MountPath: rrsiBinMountDir},
		},
	}
}

func buildGitSyncInitContainer(name, repoURL, gitRef, syncRoot, linkPath, authSecretName string) corev1.Container {
	ref := gitRef
	if ref == "" {
		ref = "main"
	}
	return corev1.Container{
		Name:  name,
		Image: gitSyncImage,
		Args: []string{
			"--repo=" + repoURL,
			"--ref=" + ref,
			"--root=" + syncRoot,
			"--link=" + linkPath,
			"--one-time",
		},
		Env: []corev1.EnvVar{
			{Name: "GIT_CONFIG_COUNT", Value: "1"},
			{Name: "GIT_CONFIG_KEY_0", Value: "safe.directory"},
			{Name: "GIT_CONFIG_VALUE_0", Value: "*"},
			{Name: "GITSYNC_USERNAME", Value: "x-access-token"},
			optionalSecretEnvVar("GITSYNC_PASSWORD", authSecretName, "GITHUB_PAT"),
		},
		VolumeMounts: []corev1.VolumeMount{
			{Name: volumeShare, MountPath: shareMountDir},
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
			{Name: "RESTATE_CLUSTER_NAME", Value: "rrsi-trials"},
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
			{Name: "RESTATE_CLUSTER_NAME", Value: "rrsi-trials-replay"},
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
