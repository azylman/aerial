package k8sboot

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/sanitizer"
)

const (
	errDomain              = "setup-wizard.k8sboot"
	defaultInClusterURL    = "https://kubernetes.default.svc"
	nsDefault              = "default"
	nsFluxSystem           = "flux-system"
	fluxConfigName         = "aerial-config"
	wizardStateSecretName  = "setup-wizard-state"
	tailscaleContainerName = "tailscale"

	// WizardStateSystemUpdateRequestKey stores non-secret JSON queue state in Secret/setup-wizard-state.
	WizardStateSystemUpdateRequestKey = "system_update_request"
	// WizardStateSystemUpdateHostSeenAtKey stores the last Desktop poll timestamp in Secret/setup-wizard-state.
	WizardStateSystemUpdateHostSeenAtKey = "system_update_host_seen_at"
)

func isNonSecretWizardStateKey(key string) bool {
	return key == WizardStateSystemUpdateRequestKey || key == WizardStateSystemUpdateHostSeenAtKey
}

var (
	defaultServiceAccDir = "/var/run/secrets/kubernetes.io/serviceaccount"
	tsNetFQDNPattern     = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)+\.ts\.net$`)
	tsDeviceIDPattern    = regexp.MustCompile(`^[A-Za-z0-9_-]{4,64}$`)
	rfc1123LabelPattern  = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

// Mode represents whether the cluster is in initial First-Boot setup or Day-2 steady state.
type Mode string

const (
	ModeFirstBoot Mode = "first_boot"
	ModeDay2      Mode = "day2"
)

// ModeInfo summarizes cluster boot state and dynamically discovered Infisical project slug.
type ModeInfo struct {
	Mode                 Mode   `json:"mode"`
	HasSecretStore       bool   `json:"has_secret_store"`
	HasGitRepository     bool   `json:"has_git_repository"`
	InfisicalProjectSlug string `json:"infisical_project_slug"`
	ConfigRepoURL        string `json:"config_repo_url,omitempty"`
}

// ComponentStatus reports non-secret readiness for a single core deployment.
type ComponentStatus struct {
	Name            string `json:"name"`
	Namespace       string `json:"namespace"`
	Present         bool   `json:"present"`
	Ready           bool   `json:"ready"`
	ReadyReplicas   int32  `json:"ready_replicas"`
	DesiredReplicas int32  `json:"desired_replicas"`
}

// ClusterSummary aggregates readiness across core cluster components.
type ClusterSummary struct {
	Components []ComponentStatus `json:"components"`
	AllReady   bool              `json:"all_ready"`
}

// TailscaleFunnelHealth summarizes live health and classified errors for the tailscale-funnel pod.
type TailscaleFunnelHealth struct {
	PodPresent   bool
	DeviceID     string
	ErrorCode    string
	ErrorMessage string
	Stage        string
	StageMessage string
}

// Client is a lightweight Kubernetes REST API client using stdlib net/http.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

// NewClient constructs a Kubernetes REST client with explicit dependencies.
func NewClient(baseURL, token string, httpClient *http.Client) (*Client, error) {
	if httpClient == nil {
		httpClient = &http.Client{
			Transport: &http.Transport{},
			Timeout:   15 * time.Second,
		}
	}
	endpoint, err := validateEndpoint(baseURL)
	if err != nil {
		return nil, err
	}
	bearer := strings.TrimSpace(token)
	if bearer == "" {
		return nil, oops.In(errDomain).New("token is required")
	}
	sanitizer.RegisterSensitiveTokens(bearer)
	return &Client{
		baseURL:    endpoint,
		token:      bearer,
		httpClient: httpClient,
	}, nil
}

func validateEndpoint(raw string) (string, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	if trimmed == "" {
		return "", oops.In(errDomain).New("baseURL is required")
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", oops.In(errDomain).With("base_url", trimmed).New("invalid baseURL")
	}
	return trimmed, nil
}

// NewInClusterClient builds a Client using the pod's mounted ServiceAccount token and CA bundle.
func NewInClusterClient() (*Client, error) {
	return NewInClusterClientFromDir(defaultInClusterURL, defaultServiceAccDir)
}

// NewInClusterClientFromDir builds a Client from a ServiceAccount directory containing token and ca.crt.
func NewInClusterClientFromDir(baseURL, saDir string) (*Client, error) {
	tokenBytes, err := os.ReadFile(filepath.Join(saDir, "token"))
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "read serviceaccount token")
	}
	caBytes, err := os.ReadFile(filepath.Join(saDir, "ca.crt"))
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "read serviceaccount ca.crt")
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caBytes) {
		return nil, oops.In(errDomain).New("parse serviceaccount ca.crt: no valid certificates")
	}
	httpClient := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				MinVersion: tls.VersionTLS12,
				RootCAs:    pool,
			},
		},
		Timeout: 15 * time.Second,
	}
	return NewClient(baseURL, string(tokenBytes), httpClient)
}

type secretStoreResource struct {
	Spec struct {
		Provider struct {
			Infisical struct {
				SecretsScope struct {
					ProjectSlug string `json:"projectSlug"`
				} `json:"secretsScope"`
			} `json:"infisical"`
		} `json:"provider"`
	} `json:"spec"`
}

// DetectMode inspects SecretStore/ClusterSecretStore and Flux GitRepository/aerial-config
// to determine FirstBoot vs Day2 mode and discover the Infisical projectSlug dynamically.
func (c *Client) DetectMode(ctx context.Context) (ModeInfo, error) {
	info := ModeInfo{Mode: ModeFirstBoot}

	// Probe ClusterSecretStore/infisical, ClusterSecretStore/infisical-cluster, and SecretStore/infisical.
	storePaths := []string{
		"/apis/external-secrets.io/v1/clustersecretstores/infisical",
		"/apis/external-secrets.io/v1/clustersecretstores/infisical-cluster",
		"/apis/external-secrets.io/v1/namespaces/default/secretstores/infisical",
	}
	for _, p := range storePaths {
		body, found, err := c.getOptional(ctx, p)
		if err != nil {
			return ModeInfo{}, oops.In(errDomain).With("path", p).Wrapf(err, "inspect secret store")
		}
		if !found {
			continue
		}
		info.HasSecretStore = true
		if info.InfisicalProjectSlug == "" {
			var store secretStoreResource
			if err := json.Unmarshal(body, &store); err != nil {
				return ModeInfo{}, oops.In(errDomain).With("path", p).Wrapf(err, "decode secret store")
			}
			if slug := strings.TrimSpace(store.Spec.Provider.Infisical.SecretsScope.ProjectSlug); slug != "" {
				info.InfisicalProjectSlug = slug
			}
		}
	}

	type gitRepositoryResource struct {
		Spec struct {
			URL string `json:"url"`
		} `json:"spec"`
	}

	gitRepoPaths := []string{
		"/apis/source.toolkit.fluxcd.io/v1/namespaces/flux-system/gitrepositories/aerial-config",
		"/apis/source.toolkit.fluxcd.io/v1/namespaces/flux-system/gitrepositories/flux-system",
	}
	for _, gitRepoPath := range gitRepoPaths {
		body, hasGitRepo, err := c.getOptional(ctx, gitRepoPath)
		if err != nil {
			return ModeInfo{}, oops.In(errDomain).With("path", gitRepoPath).Wrapf(err, "inspect flux gitrepository")
		}
		if hasGitRepo {
			info.HasGitRepository = true
			if len(body) > 0 {
				var repo gitRepositoryResource
				if json.Unmarshal(body, &repo) == nil {
					info.ConfigRepoURL = strings.TrimSpace(repo.Spec.URL)
				}
			}
			break
		}
	}

	if info.HasSecretStore && info.HasGitRepository {
		info.Mode = ModeDay2
	}
	return info, nil
}

// fluxGitHubAppKey maps a bootstrap key to the key name expected by Flux source-controller
// in Secret/github-app-auth, or returns "" if the key is not a GitHub App credential.
func fluxGitHubAppKey(k string) string {
	switch k {
	case "GITHUB_APP_ID", "githubAppID":
		return "githubAppID"
	case "GITHUB_APP_INSTALLATION_ID", "githubAppInstallationID":
		return "githubAppInstallationID"
	case "GITHUB_APP_PRIVATE_KEY", "githubAppPrivateKey":
		return "githubAppPrivateKey"
	default:
		return ""
	}
}

func (c *Client) applySecretWithFluxMirror(ctx context.Context, secretName, label string, data map[string][]byte, registerSensitive bool) error {
	if len(data) == 0 {
		return oops.In(errDomain).Errorf("%s data is empty", label)
	}

	encodedData := make(map[string]string, len(data))
	githubAppData := make(map[string]string)
	for k, v := range data {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		if registerSensitive && len(v) > 0 && (secretName != wizardStateSecretName || !isNonSecretWizardStateKey(key)) {
			sanitizer.RegisterSensitiveTokens(string(v))
		}
		encoded := base64.StdEncoding.EncodeToString(v)
		encodedData[key] = encoded
		if fluxKey := fluxGitHubAppKey(key); fluxKey != "" {
			githubAppData[fluxKey] = encoded
		}
	}

	if len(encodedData) == 0 {
		return oops.In(errDomain).Errorf("%s data has no valid keys", label)
	}
	if err := c.upsertSecret(ctx, nsDefault, secretName, encodedData); err != nil {
		return err
	}
	if len(githubAppData) > 0 {
		if err := c.upsertSecret(ctx, nsFluxSystem, "github-app-auth", githubAppData); err != nil {
			return err
		}
	}
	return nil
}

// ApplyBootstrapSecrets creates or patches Secret/aerial-bootstrap-secrets in namespace default
// and Secret/github-app-auth in namespace flux-system using explicit create-or-patch semantics.
func (c *Client) ApplyBootstrapSecrets(ctx context.Context, data map[string][]byte) error {
	return c.applySecretWithFluxMirror(ctx, "aerial-bootstrap-secrets", "bootstrap secret", data, true)
}

// GetBootstrapSecrets reads Secret/aerial-bootstrap-secrets in namespace default
// and returns its base64-decoded string data. Returns nil, nil when the Secret does not exist.
func (c *Client) GetBootstrapSecrets(ctx context.Context) (map[string]string, error) {
	return c.getDecodedSecret(ctx, nsDefault, "aerial-bootstrap-secrets", "bootstrap secrets")
}

// DeleteBootstrapSecrets deletes Secret/aerial-bootstrap-secrets in namespace default.
// It returns nil when the Secret does not exist (HTTP 404).
func (c *Client) DeleteBootstrapSecrets(ctx context.Context) error {
	const path = "/api/v1/namespaces/" + nsDefault + "/secrets/aerial-bootstrap-secrets"
	status, err := c.doWrite(ctx, http.MethodDelete, path, "", nil)
	if err != nil {
		return oops.In(errDomain).With("path", path).Wrapf(err, "delete bootstrap secrets")
	}
	if status == http.StatusNotFound || (status >= 200 && status < 300) {
		return nil
	}
	return oops.In(errDomain).With("path", path).With("status_code", status).Errorf("delete bootstrap secrets failed with status %d", status)
}

// GetWizardState reads Secret/setup-wizard-state in namespace default
// and returns its base64-decoded string data. Returns nil, nil when the Secret does not exist.
func (c *Client) GetWizardState(ctx context.Context) (map[string]string, error) {
	return c.getDecodedSecret(ctx, nsDefault, wizardStateSecretName, "wizard state")
}

// GetFluxGitHubAppSecret reads Secret/github-app-auth in namespace flux-system
// and returns its base64-decoded string data. Returns nil, nil when the Secret does not exist.
func (c *Client) GetFluxGitHubAppSecret(ctx context.Context) (map[string]string, error) {
	return c.getDecodedSecret(ctx, nsFluxSystem, "github-app-auth", "flux github app secret")
}

// ApplyWizardState creates or patches Secret/setup-wizard-state in namespace default
// and mirrors non-secret GitHub App IDs into flux-system/github-app-auth.
// It never touches Secret/aerial-bootstrap-secrets or registers values as sensitive tokens.
func (c *Client) ApplyWizardState(ctx context.Context, data map[string][]byte) error {
	return c.applySecretWithFluxMirror(ctx, wizardStateSecretName, "wizard state", data, false)
}

// ClusterUID reads namespace kube-system and returns its metadata.uid as a stable
// cluster fingerprint. When kube-system is forbidden (HTTP 403, e.g. older VM
// images whose baked RBAC predates the kube-system rule), it falls back to
// Deployment/setup-wizard in namespace default. Returns "", nil when not found.
func (c *Client) ClusterUID(ctx context.Context) (string, error) {
	uid, err := c.readResourceUID(ctx, "/api/v1/namespaces/kube-system", "kube-system namespace")
	if err != nil && isHTTPStatus(err, http.StatusForbidden) {
		return c.readResourceUID(ctx, "/apis/apps/v1/namespaces/default/deployments/setup-wizard", "setup-wizard deployment")
	}
	return uid, err
}

func (c *Client) readResourceUID(ctx context.Context, path, label string) (string, error) {
	body, found, err := c.getOptional(ctx, path)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "read %s", label)
	}
	if !found {
		return "", nil
	}
	var obj struct {
		Metadata struct {
			UID string `json:"uid"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(body, &obj); err != nil {
		return "", oops.In(errDomain).Wrapf(err, "decode %s", label)
	}
	return strings.TrimSpace(obj.Metadata.UID), nil
}

func isHTTPStatus(err error, want int) bool {
	oopsErr, ok := oops.AsOops(err)
	if !ok {
		return false
	}
	code, ok := oopsErr.Context()["status_code"].(int)
	return ok && code == want
}

func (c *Client) getDecodedSecret(ctx context.Context, namespace, name, label string) (map[string]string, error) {
	path := "/api/v1/namespaces/" + namespace + "/secrets/" + name
	body, found, err := c.getOptional(ctx, path)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "read %s", label)
	}
	if !found {
		return nil, nil //nolint:nilnil // NotFound returns nil map and nil error by contract.
	}
	var secret struct {
		Data map[string]string `json:"data"`
	}
	if err := json.Unmarshal(body, &secret); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "decode %s", label)
	}
	out := make(map[string]string, len(secret.Data))
	for k, encoded := range secret.Data {
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
		if err != nil {
			return nil, oops.In(errDomain).With("key", k).Wrapf(err, "decode %s value", strings.TrimSuffix(label, "s"))
		}
		val := string(decoded)
		if val != "" && (namespace != nsDefault || name != wizardStateSecretName || !isNonSecretWizardStateKey(k)) {
			sanitizer.RegisterSensitiveTokens(val)
		}
		out[k] = val
	}
	return out, nil
}

// GetInfisicalToken reads Secret/infisical-universal-auth in namespace default
// and returns its base64-decoded, trimmed INFISICAL_TOKEN value.
// Returns "", nil when the Secret does not exist or has no INFISICAL_TOKEN entry.
func (c *Client) GetInfisicalToken(ctx context.Context) (string, error) {
	const path = "/api/v1/namespaces/" + nsDefault + "/secrets/infisical-universal-auth"
	body, found, err := c.getOptional(ctx, path)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "read infisical universal auth secret")
	}
	if !found {
		return "", nil
	}
	var secret struct {
		Data map[string]string `json:"data"`
	}
	if err = json.Unmarshal(body, &secret); err != nil {
		return "", oops.In(errDomain).Wrapf(err, "decode infisical universal auth secret")
	}
	encoded := strings.TrimSpace(secret.Data["INFISICAL_TOKEN"])
	if encoded == "" {
		return "", nil
	}
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "decode INFISICAL_TOKEN value")
	}
	val := strings.TrimSpace(string(decoded))
	if val != "" {
		sanitizer.RegisterSensitiveTokens(val)
	}
	return val, nil
}

type objectMeta struct {
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
}

type secretManifest struct {
	APIVersion string            `json:"apiVersion"`
	Kind       string            `json:"kind"`
	Metadata   objectMeta        `json:"metadata"`
	Type       string            `json:"type"`
	Data       map[string]string `json:"data"`
}

func (c *Client) upsertSecret(ctx context.Context, namespace, name string, b64Data map[string]string) error {
	obj := secretManifest{
		APIVersion: "v1",
		Kind:       "Secret",
		Metadata:   objectMeta{Name: name, Namespace: namespace},
		Type:       "Opaque",
		Data:       b64Data,
	}
	createPath := "/api/v1/namespaces/" + namespace + "/secrets"
	patchPath := createPath + "/" + name
	return c.createOrPatch(ctx, createPath, patchPath, obj)
}

// ForceSyncExternalSecret annotates an ExternalSecret with a fresh force-sync
// timestamp so External Secrets Operator reconciles it immediately.
func (c *Client) ForceSyncExternalSecret(ctx context.Context, namespace, name string) error {
	ns := strings.TrimSpace(namespace)
	secretName := strings.TrimSpace(name)
	if ns == "" || secretName == "" {
		return oops.In(errDomain).New("namespace and name are required")
	}

	path := "/apis/external-secrets.io/v1/namespaces/" + url.PathEscape(ns) + "/externalsecrets/" + url.PathEscape(secretName)
	return c.patchAnnotation(ctx, path, "externalsecret", "force-sync", strconv.FormatInt(time.Now().Unix(), 10))
}

// ReconcileFluxGitRepository annotates a Flux GitRepository in namespace
// flux-system with reconcile.fluxcd.io/requestedAt so source-controller
// pulls new commits immediately instead of waiting for the poll interval.
func (c *Client) ReconcileFluxGitRepository(ctx context.Context, name string) error {
	repoName := strings.TrimSpace(name)
	if repoName == "" {
		return oops.In(errDomain).New("name is required")
	}

	path := "/apis/source.toolkit.fluxcd.io/v1/namespaces/flux-system/gitrepositories/" + url.PathEscape(repoName)
	return c.patchAnnotation(ctx, path, "flux gitrepository", "reconcile.fluxcd.io/requestedAt", time.Now().UTC().Format(time.RFC3339Nano))
}

// PrepullImage creates an idempotent short-lived batch/v1 Job in namespace default
// that pulls the given container image onto the standard compute tier and exits immediately.
func (c *Client) PrepullImage(ctx context.Context, jobName, image string) error {
	name := strings.TrimSpace(jobName)
	if !rfc1123LabelPattern.MatchString(name) {
		return oops.In(errDomain).With("job_name", jobName).New("jobName must be a valid lowercase RFC-1123 DNS label")
	}
	img := strings.TrimSpace(image)
	if img == "" {
		return oops.In(errDomain).New("image is required")
	}

	const path = "/apis/batch/v1/namespaces/" + nsDefault + "/jobs"
	job := map[string]any{
		"apiVersion": "batch/v1",
		"kind":       "Job",
		"metadata": objectMeta{
			Name:      name,
			Namespace: nsDefault,
		},
		"spec": map[string]any{
			"ttlSecondsAfterFinished": 60,
			"backoffLimit":            0,
			"activeDeadlineSeconds":   120,
			"template": map[string]any{
				"spec": map[string]any{
					"restartPolicy":                "Never",
					"automountServiceAccountToken": false,
					"securityContext": map[string]any{
						"runAsNonRoot": true,
						"runAsUser":    1000,
						"runAsGroup":   1000,
						"seccompProfile": map[string]any{
							"type": "RuntimeDefault",
						},
					},
					"affinity": map[string]any{
						"nodeAffinity": map[string]any{
							"preferredDuringSchedulingIgnoredDuringExecution": []map[string]any{
								{
									"weight": 100,
									"preference": map[string]any{
										"matchExpressions": []map[string]any{
											{
												"key":      "compute-tier",
												"operator": "In",
												"values":   []string{"standard"},
											},
										},
									},
								},
							},
						},
					},
					"containers": []map[string]any{
						{
							"name":            "prepull",
							"image":           img,
							"imagePullPolicy": "IfNotPresent",
							"command":         []string{"sh", "-c", "exit 0"},
							"securityContext": map[string]any{
								"allowPrivilegeEscalation": false,
								"readOnlyRootFilesystem":   true,
								"capabilities": map[string]any{
									"drop": []string{"ALL"},
								},
							},
							"resources": map[string]any{
								"requests": map[string]string{
									"cpu":    "10m",
									"memory": "16Mi",
								},
								"limits": map[string]string{
									"cpu":    "100m",
									"memory": "64Mi",
								},
							},
						},
					},
				},
			},
		},
	}

	payload, err := json.Marshal(job)
	if err != nil {
		return oops.In(errDomain).With("path", path).Wrapf(err, "marshal prepull job")
	}

	status, err := c.doWrite(ctx, http.MethodPost, path, "application/json", payload)
	if err != nil {
		return oops.In(errDomain).With("path", path).With("job_name", name).Wrapf(err, "create prepull job")
	}
	if status == http.StatusOK || status == http.StatusCreated || status == http.StatusConflict {
		return nil
	}
	return oops.In(errDomain).With("path", path).With("job_name", name).With("status_code", status).Errorf("create prepull job %s failed with status %d", name, status)
}

func (c *Client) patchAnnotation(ctx context.Context, path, resource, key, value string) error {
	patch := map[string]any{
		"metadata": map[string]any{
			"annotations": map[string]string{
				key: value,
			},
		},
	}
	payload, err := json.Marshal(patch)
	if err != nil {
		return oops.In(errDomain).With("path", path).Wrapf(err, "marshal %s annotation patch", resource)
	}

	status, err := c.doWrite(ctx, http.MethodPatch, path, "application/merge-patch+json", payload)
	if err != nil {
		return oops.In(errDomain).With("path", path).Wrapf(err, "patch %s", resource)
	}
	if status < 200 || status >= 300 {
		return oops.In(errDomain).With("path", path).With("status_code", status).Errorf("patch %s %s failed with status %d", resource, path, status)
	}
	return nil
}

type namedRef struct {
	Name string `json:"name"`
}

type gitRepoRef struct {
	Branch string `json:"branch"`
}

type gitRepoSpec struct {
	Interval  string     `json:"interval"`
	URL       string     `json:"url"`
	Provider  string     `json:"provider,omitempty"`
	Ref       gitRepoRef `json:"ref"`
	SecretRef *namedRef  `json:"secretRef,omitempty"`
}

type gitRepoManifest struct {
	APIVersion string      `json:"apiVersion"`
	Kind       string      `json:"kind"`
	Metadata   objectMeta  `json:"metadata"`
	Spec       gitRepoSpec `json:"spec"`
}

type sourceRef struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

type kustomizationSpec struct {
	Interval  string    `json:"interval"`
	Path      string    `json:"path"`
	Prune     bool      `json:"prune"`
	SourceRef sourceRef `json:"sourceRef"`
}

type kustomizationManifest struct {
	APIVersion string            `json:"apiVersion"`
	Kind       string            `json:"kind"`
	Metadata   objectMeta        `json:"metadata"`
	Spec       kustomizationSpec `json:"spec"`
}

// ApplyFluxGitRepository creates or patches Flux GitRepository/aerial-config and
// Kustomization/aerial-config in namespace flux-system during First-Boot.
func (c *Client) ApplyFluxGitRepository(ctx context.Context, repoURL, secretRef string) error {
	trimmedURL := strings.TrimSpace(repoURL)
	if trimmedURL == "" {
		return oops.In(errDomain).New("repoURL is required")
	}

	gitSpec := gitRepoSpec{
		Interval: "1m",
		URL:      trimmedURL,
		Ref:      gitRepoRef{Branch: "main"},
	}
	if ref := strings.TrimSpace(secretRef); ref != "" {
		gitSpec.SecretRef = &namedRef{Name: ref}
		if ref == "github-app-auth" {
			gitSpec.Provider = "github"
		}
	}
	gitRepoObj := gitRepoManifest{
		APIVersion: "source.toolkit.fluxcd.io/v1",
		Kind:       "GitRepository",
		Metadata:   objectMeta{Name: fluxConfigName, Namespace: nsFluxSystem},
		Spec:       gitSpec,
	}
	if err := c.createOrPatch(
		ctx,
		"/apis/source.toolkit.fluxcd.io/v1/namespaces/flux-system/gitrepositories",
		"/apis/source.toolkit.fluxcd.io/v1/namespaces/flux-system/gitrepositories/aerial-config",
		gitRepoObj,
	); err != nil {
		return err
	}

	kustomizationObj := kustomizationManifest{
		APIVersion: "kustomize.toolkit.fluxcd.io/v1",
		Kind:       "Kustomization",
		Metadata:   objectMeta{Name: fluxConfigName, Namespace: nsFluxSystem},
		Spec: kustomizationSpec{
			Interval:  "5m",
			Path:      "./k8s",
			Prune:     true,
			SourceRef: sourceRef{Kind: "GitRepository", Name: fluxConfigName},
		},
	}
	return c.createOrPatch(
		ctx,
		"/apis/kustomize.toolkit.fluxcd.io/v1/namespaces/flux-system/kustomizations",
		"/apis/kustomize.toolkit.fluxcd.io/v1/namespaces/flux-system/kustomizations/aerial-config",
		kustomizationObj,
	)
}

type deploymentTarget struct {
	label      string
	namespace  string
	deployment string
	isRestate  bool
}

var coreDeploymentTargets = []deploymentTarget{
	{label: "eri", namespace: nsDefault, deployment: "eri"},
	{label: "eri-restate", namespace: nsDefault, deployment: "eri-restate", isRestate: true},
	{label: "egress-proxy", namespace: nsDefault, deployment: "egress-proxy"},
	{label: "infisical", namespace: nsDefault, deployment: "infisical"},
	{label: "synapse", namespace: nsDefault, deployment: "synapse"},
	{label: "haro", namespace: nsDefault, deployment: "haro"},
	{label: "flux", namespace: nsFluxSystem, deployment: "kustomize-controller"},
}

type podTarget struct {
	label         string
	namespace     string
	labelSelector string
}

var corePodTargets = []podTarget{
	{label: "postgres-19", namespace: nsDefault, labelSelector: "cnpg.io/cluster=postgres-19,role=primary"},
	{label: "nats", namespace: nsDefault, labelSelector: "app.kubernetes.io/name=nats"},
}

type statusCondition struct {
	Type   string `json:"type"`
	Status string `json:"status"`
}

func hasReadyCondition(conditions []statusCondition) bool {
	for _, cond := range conditions {
		if cond.Type == "Ready" && cond.Status == "True" {
			return true
		}
	}
	return false
}

type deploymentResource struct {
	Spec struct {
		Replicas *int32 `json:"replicas"`
	} `json:"spec"`
	Status struct {
		ReadyReplicas int32             `json:"readyReplicas"`
		Conditions    []statusCondition `json:"conditions"`
	} `json:"status"`
}

func (t deploymentTarget) resourcePath() string {
	if t.isRestate {
		return "/apis/restate.dev/v1beta1/namespaces/" + t.namespace + "/restatedeployments/" + t.deployment
	}
	return "/apis/apps/v1/namespaces/" + t.namespace + "/deployments/" + t.deployment
}

// ClusterStatus returns a non-secret readiness summary of core cluster deployments
// and stateful dependencies (postgres-19, nats, and restate-green).
func (c *Client) ClusterStatus(ctx context.Context) (ClusterSummary, error) {
	summary := ClusterSummary{
		Components: make([]ComponentStatus, 0, len(coreDeploymentTargets)+len(corePodTargets)+1),
		AllReady:   true,
	}
	for _, target := range coreDeploymentTargets {
		body, found, err := c.getOptional(ctx, target.resourcePath())
		if err != nil {
			return ClusterSummary{}, oops.In(errDomain).With("component", target.label).Wrapf(err, "query deployment %s", target.label)
		}
		if !found {
			summary.Components = append(summary.Components, ComponentStatus{
				Name:      target.label,
				Namespace: target.namespace,
				Present:   false,
				Ready:     false,
			})
			summary.AllReady = false
			continue
		}

		var dep deploymentResource
		if err := json.Unmarshal(body, &dep); err != nil {
			return ClusterSummary{}, oops.In(errDomain).With("component", target.label).Wrapf(err, "decode deployment %s", target.label)
		}
		desired := int32(1)
		if dep.Spec.Replicas != nil {
			desired = *dep.Spec.Replicas
		}
		ready := desired > 0 && dep.Status.ReadyReplicas >= desired
		if target.isRestate && len(dep.Status.Conditions) > 0 {
			ready = hasReadyCondition(dep.Status.Conditions)
		}
		summary.Components = append(summary.Components, ComponentStatus{
			Name:            target.label,
			Namespace:       target.namespace,
			Present:         true,
			Ready:           ready,
			ReadyReplicas:   dep.Status.ReadyReplicas,
			DesiredReplicas: desired,
		})
		if !ready {
			summary.AllReady = false
		}
	}
	for _, target := range corePodTargets {
		comp, err := c.checkPodTarget(ctx, target)
		if err != nil {
			return ClusterSummary{}, err
		}
		summary.Components = append(summary.Components, comp)
		if !comp.Ready {
			summary.AllReady = false
		}
	}
	if comp, ok, err := c.checkRestateClusterStatus(ctx); err != nil {
		return ClusterSummary{}, err
	} else if ok {
		summary.Components = append(summary.Components, comp)
		if !comp.Ready {
			summary.AllReady = false
		}
	}
	return summary, nil
}

func (c *Client) checkPodTarget(ctx context.Context, target podTarget) (ComponentStatus, error) {
	path := "/api/v1/namespaces/" + target.namespace + "/pods?labelSelector=" + url.QueryEscape(target.labelSelector)
	body, found, err := c.getOptional(ctx, path)
	if err != nil {
		return ComponentStatus{}, oops.In(errDomain).With("component", target.label).Wrapf(err, "query pods %s", target.label)
	}
	if !found {
		return ComponentStatus{
			Name:      target.label,
			Namespace: target.namespace,
			Present:   false,
			Ready:     false,
		}, nil
	}
	var list podListResponse
	if err := json.Unmarshal(body, &list); err != nil {
		return ComponentStatus{}, oops.In(errDomain).With("component", target.label).Wrapf(err, "decode pods %s", target.label)
	}
	active := activePods(list.Items)
	if len(active) == 0 {
		return ComponentStatus{
			Name:      target.label,
			Namespace: target.namespace,
			Present:   false,
			Ready:     false,
		}, nil
	}
	var readyCount int32
	for _, pod := range active {
		if hasReadyCondition(pod.Status.Conditions) {
			readyCount++
		}
	}
	desired := int32(len(active))
	return ComponentStatus{
		Name:            target.label,
		Namespace:       target.namespace,
		Present:         true,
		Ready:           readyCount >= desired,
		ReadyReplicas:   readyCount,
		DesiredReplicas: desired,
	}, nil
}

func (c *Client) checkRestateClusterStatus(ctx context.Context) (ComponentStatus, bool, error) {
	const (
		targetName = "restate-green"
		targetPath = "/apis/restate.dev/v1/restateclusters/restate-green"
	)
	body, found, err := c.getOptional(ctx, targetPath)
	if err != nil {
		if isHTTPStatus(err, http.StatusForbidden) {
			return ComponentStatus{}, false, nil
		}
		return ComponentStatus{}, false, oops.In(errDomain).With("component", targetName).Wrapf(err, "query restatecluster %s", targetName)
	}
	if !found {
		return ComponentStatus{
			Name:      targetName,
			Namespace: targetName,
			Present:   false,
			Ready:     false,
		}, true, nil
	}
	var rc deploymentResource
	if err := json.Unmarshal(body, &rc); err != nil {
		return ComponentStatus{}, false, oops.In(errDomain).With("component", targetName).Wrapf(err, "decode restatecluster %s", targetName)
	}
	ready := hasReadyCondition(rc.Status.Conditions)
	var readyReplicas int32
	if ready {
		readyReplicas = 1
	}
	return ComponentStatus{
		Name:            targetName,
		Namespace:       targetName,
		Present:         true,
		Ready:           ready,
		ReadyReplicas:   readyReplicas,
		DesiredReplicas: 1,
	}, true, nil
}

type tailscaleFunnelState struct {
	fqdn      string
	deviceID  string
	certReady bool
}

func hasNonEmptySecretField(data map[string]string, key string) bool {
	raw, ok := data[key]
	return ok && strings.TrimSpace(raw) != ""
}

// GetTailscaleFunnelFQDN reads Secret/tailscale-funnel-state in namespace default,
// decodes data["device_fqdn"], strips any trailing dot, and validates it as a .ts.net FQDN.
// Returns "", nil when the Secret does not exist or device_fqdn is absent.
func (c *Client) GetTailscaleFunnelFQDN(ctx context.Context) (string, error) {
	state, err := c.readTailscaleFunnelState(ctx)
	return state.fqdn, err
}

func (c *Client) readTailscaleFunnelState(ctx context.Context) (tailscaleFunnelState, error) {
	const path = "/api/v1/namespaces/default/secrets/tailscale-funnel-state"
	body, found, err := c.getOptional(ctx, path)
	if err != nil {
		return tailscaleFunnelState{}, oops.In(errDomain).Wrapf(err, "read tailscale funnel state secret")
	}
	if !found {
		return tailscaleFunnelState{}, nil
	}
	var secret struct {
		Data map[string]string `json:"data"`
	}
	if unmarshalErr := json.Unmarshal(body, &secret); unmarshalErr != nil {
		return tailscaleFunnelState{}, oops.In(errDomain).Wrapf(unmarshalErr, "decode tailscale funnel state secret")
	}

	var deviceID string
	if rawID, ok := secret.Data["device_id"]; ok && strings.TrimSpace(rawID) != "" {
		if decodedID, decodeErr := base64.StdEncoding.DecodeString(strings.TrimSpace(rawID)); decodeErr == nil {
			if candidate := strings.TrimSpace(string(decodedID)); tsDeviceIDPattern.MatchString(candidate) {
				deviceID = candidate
			}
		}
	}

	rawEncoded, ok := secret.Data["device_fqdn"]
	if !ok || strings.TrimSpace(rawEncoded) == "" {
		return tailscaleFunnelState{deviceID: deviceID}, nil
	}
	decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(rawEncoded))
	if err != nil {
		return tailscaleFunnelState{deviceID: deviceID}, oops.In(errDomain).Wrapf(err, "decode tailscale funnel device_fqdn")
	}
	fqdn := strings.TrimSuffix(strings.TrimSpace(string(decoded)), ".")
	if fqdn == "" {
		return tailscaleFunnelState{deviceID: deviceID}, nil
	}
	if !tsNetFQDNPattern.MatchString(fqdn) {
		return tailscaleFunnelState{deviceID: deviceID}, oops.In(errDomain).New("tailscale funnel device_fqdn is not a valid .ts.net hostname")
	}
	certReady := hasNonEmptySecretField(secret.Data, fqdn+".crt") || hasNonEmptySecretField(secret.Data, "https_endpoint")
	return tailscaleFunnelState{
		fqdn:      fqdn,
		deviceID:  deviceID,
		certReady: certReady,
	}, nil
}

const (
	FunnelErrorInvalidAuthKey   = "invalid_auth_key"
	FunnelErrorFunnelNotEnabled = "funnel_not_enabled"
	FunnelErrorPolicyRequired   = "funnel_policy_required"
	FunnelErrorPodError         = "pod_error"

	FunnelStageDeploying        = "deploying"
	FunnelStageStarting         = "starting"
	FunnelStageJoining          = "joining"
	FunnelStageProvisioningCert = "provisioning_cert"
	FunnelStageOnline           = "online"
)

var (
	invalidAuthKeyPatterns = []string{
		"invalid key",
		"api key not valid",
		"api key does not exist",
		"invalid authkey",
		"authkey expired",
		"authkey is invalid",
		"authkey not found",
		"key has expired",
		"already used",
		"401 unauthorized",
	}
	funnelNotEnabledPatterns = []string{
		"funnel not available",
		"funnel is not enabled",
		"https is not enabled",
		"not able to issue tls certs",
		"ensure that https is enabled",
		"magicdns must be enabled",
		"magicdns is not enabled",
		"not allowed to enable funnel",
		"missing funnel nodeattrs",
	}
	podWaitingErrorReasons = map[string]struct{}{
		"CrashLoopBackOff":           {},
		"ImagePullBackOff":           {},
		"ErrImagePull":               {},
		"CreateContainerConfigError": {},
	}
)

// ClassifyTailscaleFunnelLog inspects tailscale-funnel container logs and returns
// a structured error code and user-facing message when a known failure is detected.
func ClassifyTailscaleFunnelLog(logText string) (string, string) {
	lower := strings.ToLower(logText)
	if strings.TrimSpace(lower) == "" {
		return "", ""
	}
	for _, pat := range invalidAuthKeyPatterns {
		if strings.Contains(lower, pat) {
			return FunnelErrorInvalidAuthKey, "Tailscale rejected the auth key (invalid, expired, or already used). Generate a new Reusable auth key in the Tailscale Admin Console and retry."
		}
	}
	for _, pat := range funnelNotEnabledPatterns {
		if strings.Contains(lower, pat) {
			return FunnelErrorFunnelNotEnabled, "Tailscale Funnel is not enabled for this tailnet. Enable MagicDNS and HTTPS Certificates in Tailscale DNS settings, then retry."
		}
	}
	return "", ""
}

type podContainerWaiting struct {
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

type podContainerTerminated struct {
	ExitCode int32  `json:"exitCode"`
	Reason   string `json:"reason"`
	Message  string `json:"message"`
}

type podContainerRunning struct {
	StartedAt string `json:"startedAt"`
}

type podContainerState struct {
	Waiting    *podContainerWaiting    `json:"waiting"`
	Running    *podContainerRunning    `json:"running"`
	Terminated *podContainerTerminated `json:"terminated"`
}

type podContainerStatus struct {
	Name         string            `json:"name"`
	RestartCount int32             `json:"restartCount"`
	State        podContainerState `json:"state"`
}

type podItem struct {
	Metadata struct {
		Name              string `json:"name"`
		CreationTimestamp string `json:"creationTimestamp"`
		DeletionTimestamp string `json:"deletionTimestamp"`
	} `json:"metadata"`
	Status struct {
		Conditions        []statusCondition    `json:"conditions"`
		ContainerStatuses []podContainerStatus `json:"containerStatuses"`
	} `json:"status"`
}

type podListResponse struct {
	Items []podItem `json:"items"`
}

// InspectTailscaleFunnelHealth queries tailscale-funnel pods and container logs in
// namespace default to surface auth, Funnel/DNS, or container startup errors.
func (c *Client) InspectTailscaleFunnelHealth(ctx context.Context) (TailscaleFunnelHealth, error) {
	const listPath = "/api/v1/namespaces/default/pods?labelSelector=app.kubernetes.io%2Fname%3Dtailscale-funnel"
	body, found, err := c.getOptional(ctx, listPath)
	if err != nil {
		return TailscaleFunnelHealth{}, oops.In(errDomain).Wrapf(err, "list tailscale-funnel pods")
	}
	if !found {
		stage, stageMsg := classifyTailscaleFunnelProgress(false, nil, "", false)
		return TailscaleFunnelHealth{
			PodPresent:   false,
			Stage:        stage,
			StageMessage: stageMsg,
		}, nil
	}

	var list podListResponse
	if err := json.Unmarshal(body, &list); err != nil {
		return TailscaleFunnelHealth{}, oops.In(errDomain).Wrapf(err, "decode tailscale-funnel pod list")
	}
	active := activePods(list.Items)
	if len(active) == 0 {
		stage, stageMsg := classifyTailscaleFunnelProgress(false, nil, "", false)
		return TailscaleFunnelHealth{
			PodPresent:   false,
			Stage:        stage,
			StageMessage: stageMsg,
		}, nil
	}

	newest := pickNewestPod(active)
	health := TailscaleFunnelHealth{PodPresent: true}
	var certReady bool
	if state, stateErr := c.readTailscaleFunnelState(ctx); stateErr == nil {
		health.DeviceID = state.deviceID
		certReady = state.certReady
	}

	var logText string
	logPath := "/api/v1/namespaces/default/pods/" + url.PathEscape(newest.Metadata.Name) + "/log?container=tailscale&tailLines=80"
	if logBytes, found, err := c.getBody(ctx, logPath, "application/json, */*", 256<<10, true); err == nil && found {
		logText = string(logBytes)
		if code, msg := ClassifyTailscaleFunnelLog(logText); code != "" {
			health.ErrorCode = code
			health.ErrorMessage = sanitizer.SanitizeString(msg)
			return health, nil
		}
	}

	if shouldCheckPreviousLogs(newest.Status.ContainerStatuses) {
		if prevBytes, found, err := c.getBody(ctx, logPath+"&previous=true", "application/json, */*", 256<<10, true); err == nil && found {
			if code, msg := ClassifyTailscaleFunnelLog(string(prevBytes)); code != "" {
				health.ErrorCode = code
				health.ErrorMessage = sanitizer.SanitizeString(msg)
				return health, nil
			}
		}
	}

	if code, msg := classifyPodContainerError(newest.Status.ContainerStatuses); code != "" {
		health.ErrorCode = code
		health.ErrorMessage = sanitizer.SanitizeString(msg)
		return health, nil
	}

	health.Stage, health.StageMessage = classifyTailscaleFunnelProgress(true, newest.Status.ContainerStatuses, logText, certReady)
	return health, nil
}

const (
	// GoogleMCPStageDeploying indicates no google-mcp pod has been created yet.
	GoogleMCPStageDeploying = "deploying"
	// GoogleMCPStageScheduling indicates a google-mcp pod exists without container statuses yet.
	GoogleMCPStageScheduling = "scheduling"
	// GoogleMCPStagePullingImage indicates the google-mcp container is waiting to pull/create.
	GoogleMCPStagePullingImage = "pulling_image"
	// GoogleMCPStageStarting indicates the google-mcp container is running but not yet ready.
	GoogleMCPStageStarting = "starting"
	// GoogleMCPStageRestarting indicates the google-mcp container terminated and is restarting.
	GoogleMCPStageRestarting = "restarting"
	// GoogleMCPStagePodError indicates the google-mcp container is in a fatal waiting error state.
	GoogleMCPStagePodError = "pod_error"

	googleMCPContainerName = "google-mcp"
	googleMCPStartingMsg   = "Starting the Google connector…"
)

// GoogleMCPPodStatus describes the observed Kubernetes pod startup stage for google-mcp.
type GoogleMCPPodStatus struct {
	PodPresent bool   `json:"pod_present"`
	Stage      string `json:"stage"`
	Message    string `json:"message"`
}

// InspectGoogleMCPStatus queries google-mcp pods in namespace default and returns the
// current container startup stage and user-facing status message.
func (c *Client) InspectGoogleMCPStatus(ctx context.Context) (GoogleMCPPodStatus, error) {
	const listPath = "/api/v1/namespaces/default/pods?labelSelector=app.kubernetes.io%2Fname%3Dgoogle-mcp"
	body, found, err := c.getOptional(ctx, listPath)
	if err != nil {
		return GoogleMCPPodStatus{}, oops.In(errDomain).Wrapf(err, "list google-mcp pods")
	}
	if !found {
		return GoogleMCPPodStatus{
			PodPresent: false,
			Stage:      GoogleMCPStageDeploying,
			Message:    googleMCPStartingMsg,
		}, nil
	}

	var list podListResponse
	if err := json.Unmarshal(body, &list); err != nil {
		return GoogleMCPPodStatus{}, oops.In(errDomain).Wrapf(err, "decode google-mcp pod list")
	}
	active := activePods(list.Items)
	if len(active) == 0 {
		return GoogleMCPPodStatus{
			PodPresent: false,
			Stage:      GoogleMCPStageDeploying,
			Message:    googleMCPStartingMsg,
		}, nil
	}

	newest := pickNewestPod(active)
	statuses := newest.Status.ContainerStatuses
	if len(statuses) == 0 {
		return GoogleMCPPodStatus{
			PodPresent: true,
			Stage:      GoogleMCPStageScheduling,
			Message:    googleMCPStartingMsg,
		}, nil
	}

	target := statuses[0]
	for _, cs := range statuses {
		if cs.Name == googleMCPContainerName {
			target = cs
			break
		}
	}

	switch {
	case target.State.Waiting != nil:
		if _, isErr := podWaitingErrorReasons[target.State.Waiting.Reason]; isErr {
			return GoogleMCPPodStatus{
				PodPresent: true,
				Stage:      GoogleMCPStagePodError,
				Message:    sanitizer.SanitizeString("The Google connector failed to start (" + target.State.Waiting.Reason + ")."),
			}, nil
		}
		return GoogleMCPPodStatus{
			PodPresent: true,
			Stage:      GoogleMCPStagePullingImage,
			Message:    "Downloading the Google connector…",
		}, nil
	case target.State.Running != nil:
		return GoogleMCPPodStatus{
			PodPresent: true,
			Stage:      GoogleMCPStageStarting,
			Message:    "Almost ready…",
		}, nil
	case target.State.Terminated != nil:
		return GoogleMCPPodStatus{
			PodPresent: true,
			Stage:      GoogleMCPStageRestarting,
			Message:    "Restarting the Google connector…",
		}, nil
	default:
		return GoogleMCPPodStatus{
			PodPresent: true,
			Stage:      GoogleMCPStageScheduling,
			Message:    googleMCPStartingMsg,
		}, nil
	}
}

// ClassifyTailscaleFunnelLogProgress scans tailscale-funnel container logs in chronological
// order and returns the current startup stage and user-facing progress message.
func ClassifyTailscaleFunnelLogProgress(logText string) (string, string) {
	certPending := false
	certReady := false
	startupComplete := false

	for line := range strings.SplitSeq(logText, "\n") {
		lower := strings.ToLower(line)
		switch {
		case strings.Contains(lower, "health(warnable=tls-cert-pending): ok"),
			strings.Contains(lower, "got cert"):
			certPending = false
			certReady = true
		case strings.Contains(lower, "tls-cert-pending"),
			strings.Contains(lower, "starting setdns call for _acme-challenge"),
			strings.Contains(lower, "requesting cert..."):
			certPending = true
			certReady = false
		}
		if strings.Contains(lower, "startup complete") {
			startupComplete = true
		}
	}

	if certPending {
		return FunnelStageProvisioningCert, "Activating HTTPS…"
	}
	if certReady || startupComplete {
		return FunnelStageOnline, "Tailscale Funnel is online — waiting for public hostname..."
	}
	return FunnelStageJoining, "Joining your tailnet..."
}

const (
	funnelMsgSettingUpWebAddress = "Setting up your secure web address…"
)

func classifyTailscaleFunnelProgress(podPresent bool, statuses []podContainerStatus, logText string, certReady bool) (string, string) {
	if !podPresent {
		return FunnelStageDeploying, funnelMsgSettingUpWebAddress
	}
	if len(statuses) == 0 {
		return FunnelStageStarting, funnelMsgSettingUpWebAddress
	}
	target := statuses[0]
	for _, cs := range statuses {
		if cs.Name == tailscaleContainerName {
			target = cs
			break
		}
	}
	if target.State.Waiting != nil || (target.State.Running == nil && target.State.Terminated == nil) {
		return FunnelStageStarting, funnelMsgSettingUpWebAddress
	}
	stage, msg := ClassifyTailscaleFunnelLogProgress(logText)
	if stage == FunnelStageJoining && certReady {
		return FunnelStageOnline, "Tailscale Funnel is online."
	}
	return stage, msg
}

func activePods(items []podItem) []podItem {
	active := make([]podItem, 0, len(items))
	for _, item := range items {
		if strings.TrimSpace(item.Metadata.DeletionTimestamp) != "" {
			continue
		}
		active = append(active, item)
	}
	return active
}

func pickNewestPod(items []podItem) podItem {
	newest := items[0]
	newestTime, parseErr := time.Parse(time.RFC3339, newest.Metadata.CreationTimestamp)
	if parseErr != nil {
		newestTime = time.Time{}
	}
	for _, item := range items[1:] {
		t, err := time.Parse(time.RFC3339, item.Metadata.CreationTimestamp)
		if err == nil && t.After(newestTime) {
			newest = item
			newestTime = t
		}
	}
	return newest
}

func shouldCheckPreviousLogs(statuses []podContainerStatus) bool {
	if len(statuses) == 0 {
		return false
	}
	target := statuses[0]
	for _, cs := range statuses {
		if cs.Name == tailscaleContainerName {
			target = cs
			break
		}
	}
	return target.RestartCount > 0 || target.State.Waiting != nil || target.State.Terminated != nil
}

func classifyPodContainerError(statuses []podContainerStatus) (string, string) {
	if len(statuses) == 0 {
		return "", ""
	}
	target := statuses[0]
	for _, cs := range statuses {
		if cs.Name == tailscaleContainerName {
			target = cs
			break
		}
	}
	if w := target.State.Waiting; w != nil {
		if _, isErr := podWaitingErrorReasons[w.Reason]; isErr {
			msg := strings.TrimSpace(w.Message)
			if msg == "" {
				return FunnelErrorPodError, "tailscale-funnel pod error: " + w.Reason
			}
			return FunnelErrorPodError, "tailscale-funnel pod error (" + w.Reason + "): " + msg
		}
	}
	if term := target.State.Terminated; term != nil && term.ExitCode != 0 {
		reason := strings.TrimSpace(term.Reason)
		if reason == "" {
			reason = "Error"
		}
		msg := strings.TrimSpace(term.Message)
		if msg == "" {
			return FunnelErrorPodError, "tailscale-funnel pod exited with error: " + reason
		}
		return FunnelErrorPodError, "tailscale-funnel pod exited (" + reason + "): " + msg
	}
	return "", ""
}

func (c *Client) createOrPatch(ctx context.Context, createPath, patchPath string, obj any) error {
	payload, err := json.Marshal(obj)
	if err != nil {
		return oops.In(errDomain).With("path", createPath).Wrapf(err, "marshal kubernetes resource")
	}

	status, err := c.doWrite(ctx, http.MethodPost, createPath, "application/json", payload)
	if err != nil {
		return oops.In(errDomain).With("path", createPath).Wrapf(err, "create kubernetes resource")
	}
	if status >= 200 && status < 300 {
		return nil
	}
	if status != http.StatusConflict {
		return oops.In(errDomain).With("path", createPath).With("status_code", status).Errorf("create resource %s failed with status %d", createPath, status)
	}

	status, err = c.doWrite(ctx, http.MethodPatch, patchPath, "application/merge-patch+json", payload)
	if err != nil {
		return oops.In(errDomain).With("path", patchPath).Wrapf(err, "patch kubernetes resource")
	}
	if status >= 200 && status < 300 {
		return nil
	}
	return oops.In(errDomain).With("path", patchPath).With("status_code", status).Errorf("patch resource %s failed with status %d", patchPath, status)
}

func (c *Client) getOptional(ctx context.Context, path string) ([]byte, bool, error) {
	return c.getBody(ctx, path, "application/json", 2<<20, false)
}

func (c *Client) getBody(ctx context.Context, path, accept string, maxBytes int64, ignoreBadRequest bool) ([]byte, bool, error) {
	req, err := c.newRequest(ctx, http.MethodGet, path, "", nil)
	if err != nil {
		return nil, false, err
	}
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	if err != nil {
		return nil, false, err
	}
	if resp.StatusCode == http.StatusNotFound || (ignoreBadRequest && resp.StatusCode == http.StatusBadRequest) {
		return nil, false, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false, oops.In(errDomain).With("path", path).With("status_code", resp.StatusCode).Errorf("GET %s failed with status %d", path, resp.StatusCode)
	}
	return body, true, nil
}

func (c *Client) doWrite(ctx context.Context, method, path, contentType string, body []byte) (int, error) {
	req, err := c.newRequest(ctx, method, path, contentType, body)
	if err != nil {
		return 0, err
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	if _, err := io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20)); err != nil {
		return 0, err
	}
	return resp.StatusCode, nil
}

func (c *Client) newRequest(ctx context.Context, method, path, contentType string, body []byte) (*http.Request, error) {
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, bodyReader)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "build request %s %s", method, path)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return req, nil
}
