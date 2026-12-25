package prstate

// Kubernetes and Flux client for restate-owned Flux and image effects:
// git-push dispatch to the Flux notification receiver, image-tag promotion
// into ConfigMap/aerial-image-tags, and Flux Kustomization reconcile
// requests. Ported from services/synapse/internal/kube (client.go, auth.go)
// without importing it: synapse is a separate module and its packages are
// internal. Only the write paths these effects need are ported; discovery
// stays in synapse, which carries the resolved Kustomizations in the event.
// The API-server transport, service-account token cache and image-tag key
// rules come from pkg/k8sauth and pkg/prwire.
//
// Error classification is data, not error types, so a journaled result
// replays identically: KubeError carries the HTTP status. Transport
// failures, 5xx, 409 and 429 are retryable; every other 4xx is terminal.

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/k8sauth"
	"github.com/azylman/aerial/pkg/k8sclient"
	"github.com/azylman/aerial/pkg/prwire"
)

// In-cluster service-account paths and the Flux objects the effects read/write.
const (
	DefaultKubeTokenPath = k8sauth.DefaultTokenPath
	DefaultKubeCAPath    = k8sauth.DefaultCAPath

	fluxNamespace                      = "flux-system"
	imageTagsConfigMap                 = "aerial-image-tags"
	fluxReconcileRequestedAtAnnotation = "reconcile.fluxcd.io/requestedAt"
	fluxKustomizationNameLabel         = "kustomize.toolkit.fluxcd.io/name"
	fluxKustomizationNamespaceLabel    = "kustomize.toolkit.fluxcd.io/namespace"
	kubeResponseLimit                  = 64 << 10
	kubeReadResponseLimit              = 64 << 20

	kindConfigMap         = "ConfigMap"
	kindStatefulSet       = "StatefulSet"
	kindRestateDeployment = "RestateDeployment"
	kindRestateCluster    = "RestateCluster"
	kindKustomization     = "Kustomization"
)

var (
	rolloutKustomizationNamespaces = []string{fluxNamespace}

	rolloutWorkloadKinds = []struct{ Kind, Path string }{
		{Kind: "Deployment", Path: "/apis/apps/v1/deployments"},
		{Kind: kindStatefulSet, Path: "/apis/apps/v1/statefulsets"},
		{Kind: "DaemonSet", Path: "/apis/apps/v1/daemonsets"},
		{Kind: kindRestateDeployment, Path: "/apis/restate.dev/v1beta1/restatedeployments"},
		{Kind: kindRestateCluster, Path: "/apis/restate.dev/v1/restateclusters"},
	}

	workloadListPaths = []string{
		"/apis/apps/v1/deployments",
		"/apis/apps/v1/statefulsets",
		"/apis/apps/v1/daemonsets",
		"/apis/batch/v1/jobs",
		"/apis/batch/v1/cronjobs",
		"/apis/restate.dev/v1beta1/restatedeployments",
		"/apis/restate.dev/v1/restateclusters",
	}
)

// KubeError is one failed Kubernetes or Flux receiver call. Status is 0 for
// transport and configuration errors.
type KubeError struct {
	Status  int    `json:"status"`
	Message string `json:"message"`
}

func (e *KubeError) Error() string {
	if e == nil {
		return ""
	}
	if e.Status == 0 {
		return e.Message
	}
	return fmt.Sprintf("kube status %d: %s", e.Status, e.Message)
}

// Retryable reports whether a later attempt can succeed: transport
// failures, 5xx, conflicts and throttling.
func (e *KubeError) Retryable() bool {
	if e == nil {
		return false
	}
	return e.Status == 0 || e.Status >= http.StatusInternalServerError || e.Status == http.StatusConflict || e.Status == http.StatusTooManyRequests
}

// GitPushRequest is the Flux receiver payload for one main push, matching
// synapse model.GitPushEventRequest on the wire.
type GitPushRequest struct {
	Repo     string `json:"repo"`
	Ref      string `json:"ref"`
	Commit   string `json:"commit"`
	TargetID string `json:"target_id,omitempty"`
	PRNumber int    `json:"pr_number,omitempty"`
}

// ImagePromotionRequest promotes one image to a commit SHA, matching synapse
// model.ImageReadyEventRequest on the wire (it is also the receiver payload).
type ImagePromotionRequest struct {
	Image     string `json:"image"`
	Repo      string `json:"repo,omitempty"`
	CommitSHA string `json:"commit_sha,omitempty"`
	PRNumber  int    `json:"pr_number,omitempty"`
	TargetID  string `json:"target_id,omitempty"`
}

// FluxKustomizationRef identifies a Flux Kustomization object.
type FluxKustomizationRef struct {
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Path      string `json:"path,omitempty"`
}

// FluxSourceRef is a Kustomization spec.sourceRef.
type FluxSourceRef struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Namespace string `json:"namespace"`
}

// FluxCondition represents a condition status in Flux and Kubernetes resources.
type FluxCondition struct {
	Type    string `json:"type"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
	Message string `json:"message,omitempty"`
}

// KustomizationObservation is the live state of one Flux Kustomization.
type KustomizationObservation struct {
	Ref                    FluxKustomizationRef `json:"ref"`
	Suspended              bool                 `json:"suspended,omitempty"`
	RequestedAt            string               `json:"requested_at,omitempty"`
	LastHandledReconcileAt string               `json:"last_handled_reconcile_at,omitempty"`
	LastAppliedRevision    string               `json:"last_applied_revision,omitempty"`
	SourceRef              FluxSourceRef        `json:"source_ref"`
	Conditions             []FluxCondition      `json:"conditions,omitempty"`
}

// KubeResourceRequirements defines CPU and memory limits and requests.
type KubeResourceRequirements struct {
	Limits   map[string]string `json:"limits,omitempty"`
	Requests map[string]string `json:"requests,omitempty"`
}

// KubeLabelSelector defines Kubernetes label match requirements.
type KubeLabelSelector struct {
	MatchLabels      map[string]string `json:"matchLabels,omitempty"`
	MatchExpressions []struct {
		Key      string   `json:"key"`
		Operator string   `json:"operator"`
		Values   []string `json:"values,omitempty"`
	} `json:"matchExpressions,omitempty"`
}

// KubeManagedField is one metadata.managedFields entry.
type KubeManagedField struct {
	Time        time.Time `json:"time"`
	Subresource string    `json:"subresource"`
}

// KubeObjectMeta is the object metadata read from Kubernetes workloads and ConfigMaps.
type KubeObjectMeta struct {
	UID               string             `json:"uid,omitempty"`
	Labels            map[string]string  `json:"labels,omitempty"`
	Name              string             `json:"name"`
	Namespace         string             `json:"namespace"`
	Generation        int64              `json:"generation,omitempty"`
	Annotations       map[string]string  `json:"annotations,omitempty"`
	ManagedFields     []KubeManagedField `json:"managedFields,omitempty"`
	DeletionTimestamp string             `json:"deletionTimestamp,omitempty"`
	Finalizers        []string           `json:"finalizers,omitempty"`
}

// WorkloadRollout is the rollout state of one Deployment, StatefulSet, DaemonSet, RestateDeployment or RestateCluster.
type WorkloadRollout struct {
	UID                      string                   `json:"uid,omitempty"`
	Selector                 *KubeLabelSelector       `json:"selector,omitempty"`
	Kind                     string                   `json:"kind"`
	Namespace                string                   `json:"namespace"`
	Name                     string                   `json:"name"`
	Images                   []string                 `json:"images,omitempty"`
	ChangedAt                time.Time                `json:"changed_at,omitempty"`
	Annotations              map[string]string        `json:"annotations,omitempty"`
	ConfigMapRefs            []string                 `json:"config_map_refs,omitempty"`
	Generation               int64                    `json:"generation,omitempty"`
	ObservedGeneration       int64                    `json:"observed_generation,omitempty"`
	Replicas                 int32                    `json:"replicas,omitempty"`
	UpdatedReplicas          int32                    `json:"updated_replicas,omitempty"`
	AvailableReplicas        int32                    `json:"available_replicas,omitempty"`
	StatusReplicas           int32                    `json:"status_replicas,omitempty"`
	UpdateRevision           string                   `json:"update_revision,omitempty"`
	CurrentRevision          string                   `json:"current_revision,omitempty"`
	DesiredNumberScheduled   int32                    `json:"desired_number_scheduled,omitempty"`
	UpdatedNumberScheduled   int32                    `json:"updated_number_scheduled,omitempty"`
	NumberAvailable          int32                    `json:"number_available,omitempty"`
	ProgressDeadlineExceeded bool                     `json:"progress_deadline_exceeded,omitempty"`
	ReadyReplicas            int32                    `json:"ready_replicas,omitempty"`
	DeploymentID             string                   `json:"deployment_id,omitempty"`
	ReadyConditionTrue       bool                     `json:"ready_condition_true,omitempty"`
	ManagedWorkloads         []WorkloadRollout        `json:"managed_workloads,omitempty"`
	Env                      map[string]string        `json:"env,omitempty"`
	Resources                KubeResourceRequirements `json:"resources,omitempty"`
	DeletionTimestamp        string                   `json:"deletion_timestamp,omitempty"`
	Finalizers               []string                 `json:"finalizers,omitempty"`
}

// ConfigMapChange records when a Flux-managed ConfigMap was last written.
type ConfigMapChange struct {
	Namespace string    `json:"namespace"`
	Name      string    `json:"name"`
	ChangedAt time.Time `json:"changed_at"`
}

// WorkloadImageRef is the subset of a workload needed to map images to their owning Kustomization.
type WorkloadImageRef struct {
	Labels            map[string]string `json:"labels,omitempty"`
	Images            []string          `json:"images,omitempty"`
	DeletionTimestamp string            `json:"deletion_timestamp,omitempty"`
}

// KubeEffector is the Kubernetes/Flux boundary for restate-owned Flux and
// image effects and non-watch cluster reads. *KubeClient satisfies it; the
// Restate binding wraps every call in one journaled restate.Run.
type KubeEffector interface {
	DispatchGitPush(ctx context.Context, req GitPushRequest) *KubeError
	PromoteImageTag(ctx context.Context, req ImagePromotionRequest) (string, *KubeError)
	ReconcileKustomization(ctx context.Context, namespace, name, requestedAt string) *KubeError
	DiscoverRepoKustomizations(ctx context.Context, repo string) ([]FluxKustomizationRef, *KubeError)
	DiscoverImageKustomizations(ctx context.Context, imageNames []string) ([]FluxKustomizationRef, *KubeError)
	GetKustomizationObservation(ctx context.Context, ref FluxKustomizationRef) (KustomizationObservation, *KubeError)
	ListKustomizationWorkloads(ctx context.Context, ref FluxKustomizationRef) ([]WorkloadRollout, *KubeError)
	ListKustomizationConfigMaps(ctx context.Context, ref FluxKustomizationRef) ([]ConfigMapChange, *KubeError)
	ResolveFluxSourceRepo(ctx context.Context, obj prwire.FluxInvolvedObject) (string, *KubeError)
}

var _ KubeEffector = (*KubeClient)(nil)

// KubeClient writes the Flux objects restate-owned effects touch. An empty
// API server disables Kubernetes writes and an empty receiver URL disables
// receiver forwards, exactly like synapse.
type KubeClient struct {
	http        *http.Client
	apiServer   string
	tokens      *k8sauth.TokenSource
	receiverURL string
}

// NewKubeClient builds a client for apiServer authenticating with the token
// at tokenPath, re-read at most once a minute (projected tokens rotate); an
// empty tokenPath sends no token. The HTTP client comes from
// k8sclient.NewAPIServerClient: client as-is for plain-HTTP servers, a
// transport trusting caPath for HTTPS servers.
func NewKubeClient(client *http.Client, apiServer, tokenPath, caPath, receiverURL string) *KubeClient {
	apiServer = strings.TrimRight(strings.TrimSpace(apiServer), "/")
	var tokens *k8sauth.TokenSource
	if tokenPath = strings.TrimSpace(tokenPath); tokenPath != "" {
		tokens = k8sauth.NewTokenSource(tokenPath, nil)
	}
	return &KubeClient{http: k8sclient.NewAPIServerClient(apiServer, client, caPath), apiServer: apiServer, tokens: tokens, receiverURL: normalizeReceiverURL(receiverURL)}
}

// InClusterAPIServer returns the API server URL from the in-cluster service
// host and port, or "" outside a cluster.
func InClusterAPIServer(host, port string) string {
	return k8sclient.InClusterAPIServer(host, port)
}

// normalizeReceiverURL trims the receiver URL and drops a bare
// notification-controller root, which is the Flux event server rather than
// a receiver webhook (synapse isFluxEventServerRootURL).
func normalizeReceiverURL(raw string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(raw), "/")
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return trimmed
	}
	host := strings.ToLower(u.Hostname())
	if (host == "notification-controller" || strings.HasPrefix(host, "notification-controller.")) && strings.Trim(u.Path, "/") == "" {
		return ""
	}
	return trimmed
}

// token returns the cached service-account token, or "" when no token path
// is configured or the token cannot be read.
func (c *KubeClient) token() string {
	if c.tokens == nil {
		return ""
	}
	tok, err := c.tokens.Token()
	if err != nil {
		return ""
	}
	return tok
}

// do sends one request via k8sclient.DoJSON and translates HTTP status and
// transport failures into a replayable *KubeError (redacting receiver URLs).
func (c *KubeClient) do(ctx context.Context, method, endpoint, contentType string, body []byte, auth bool) *KubeError {
	var bearerToken string
	if auth {
		bearerToken = c.token()
	}
	_, err := k8sclient.DoJSON(ctx, c.http, method, endpoint, contentType, bearerToken, body, kubeResponseLimit)
	if err == nil {
		return nil
	}
	if statusErr, ok := errors.AsType[*k8sclient.APIStatusError](err); ok {
		msg := statusErr.Error()
		if !auth {
			msg = fmt.Sprintf("flux receiver returned status %d", statusErr.StatusCode)
			if statusErr.Body != "" {
				msg += ": " + statusErr.Body
			}
		}
		return &KubeError{Status: statusErr.StatusCode, Message: msg}
	}
	return &KubeError{Message: fmt.Sprintf("%s request failed: %v", method, redactURLError(err))}
}

// redactURLError drops the request URL a transport *url.Error embeds: the
// Flux receiver URL is a tokenized secret and KubeError messages reach logs
// and deploy-failure facts.
func redactURLError(err error) error {
	if uerr, ok := errors.AsType[*url.Error](err); ok {
		return oops.In(errDomain).Wrapf(uerr.Err, "%s", uerr.Op)
	}
	return err
}

// forwardReceiver posts payload to the Flux receiver; no URL is a no-op.
func (c *KubeClient) forwardReceiver(ctx context.Context, payload any) *KubeError {
	if c.receiverURL == "" {
		return nil
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return &KubeError{Message: fmt.Sprintf("marshal flux receiver payload: %v", err)}
	}
	return c.do(ctx, http.MethodPost, c.receiverURL, "application/json", body, false)
}

// DispatchGitPush forwards one main push to the Flux receiver, mirroring
// synapse kube.Client.DispatchGitPush.
func (c *KubeClient) DispatchGitPush(ctx context.Context, req GitPushRequest) *KubeError {
	return c.forwardReceiver(ctx, req)
}

// PromoteImageTag writes the image tag into ConfigMap/aerial-image-tags and
// forwards the promotion to the Flux receiver, mirroring synapse
// kube.Client.PromoteImageTag: the promotion succeeds when either write
// succeeds, and returns the workload name ("" when nothing was promoted).
func (c *KubeClient) PromoteImageTag(ctx context.Context, req ImagePromotionRequest) (string, *KubeError) {
	tagKey, _, workloadName := prwire.ResolveImageTag(req.Repo, req.Image)
	if workloadName == "" {
		return "", nil
	}
	var kubeOK, fluxOK bool
	var kubeErr, fluxErr *KubeError
	if commit := strings.TrimSpace(req.CommitSHA); c.apiServer != "" && commit != "" && !prwire.IsZeroSHA(commit) {
		if kubeErr = c.upsertImageTag(ctx, tagKey, commit); kubeErr == nil {
			kubeOK = true
		}
	}
	if c.receiverURL != "" {
		if fluxErr = c.forwardReceiver(ctx, req); fluxErr == nil {
			fluxOK = true
		}
	}
	switch {
	case kubeErr != nil && !fluxOK:
		return "", kubeErr
	case fluxErr != nil && !kubeOK:
		return "", fluxErr
	case kubeOK || fluxOK:
		return workloadName, nil
	default:
		return "", nil
	}
}

// upsertImageTag strategic-merge-patches the tag key; a missing ConfigMap is
// created, and a create race (409) falls back to one more patch.
func (c *KubeClient) upsertImageTag(ctx context.Context, tagKey, commitSHA string) *KubeError {
	body, err := json.Marshal(map[string]any{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata":   map[string]any{"name": imageTagsConfigMap, "namespace": fluxNamespace, "labels": map[string]string{"reconcile.fluxcd.io/watch": "Enabled"}},
		"data":       map[string]string{tagKey: commitSHA},
	})
	if err != nil {
		return &KubeError{Message: fmt.Sprintf("marshal configmap body: %v", err)}
	}
	base := c.apiServer + "/api/v1/namespaces/" + fluxNamespace + "/configmaps"
	patch := func() *KubeError {
		return c.do(ctx, http.MethodPatch, base+"/"+imageTagsConfigMap, "application/strategic-merge-patch+json", body, true)
	}
	kerr := patch()
	if kerr == nil || kerr.Status != http.StatusNotFound {
		return kerr
	}
	kerr = c.do(ctx, http.MethodPost, base, "application/json", body, true)
	if kerr != nil && kerr.Status == http.StatusConflict {
		return patch()
	}
	return kerr
}

// ReconcileKustomization requests a Flux reconcile by merge-patching the
// requestedAt annotation, mirroring synapse kube.Client.ReconcileKustomization.
// Re-patching the same value is a no-op for Flux, so a retry is safe.
func (c *KubeClient) ReconcileKustomization(ctx context.Context, namespace, name, requestedAt string) *KubeError {
	if c.apiServer == "" {
		return &KubeError{Message: "kube api server not configured"}
	}
	namespace = strings.TrimSpace(namespace)
	if namespace == "" {
		namespace = fluxNamespace
	}
	body, err := json.Marshal(map[string]any{
		"metadata": map[string]any{"annotations": map[string]string{fluxReconcileRequestedAtAnnotation: requestedAt}},
	})
	if err != nil {
		return &KubeError{Message: fmt.Sprintf("marshal kustomization patch: %v", err)}
	}
	endpoint := c.apiServer + "/apis/kustomize.toolkit.fluxcd.io/v1/namespaces/" + url.PathEscape(namespace) + "/kustomizations/" + url.PathEscape(strings.TrimSpace(name))
	return c.do(ctx, http.MethodPatch, endpoint, "application/merge-patch+json", body, true)
}

func (c *KubeClient) doRead(ctx context.Context, path string) ([]byte, *KubeError) {
	if c.apiServer == "" {
		return nil, &KubeError{Message: "kube api server not configured"}
	}
	body, err := k8sclient.DoJSON(ctx, c.http, http.MethodGet, c.apiServer+path, "", c.token(), nil, kubeReadResponseLimit)
	if err == nil {
		return body, nil
	}
	if statusErr, ok := errors.AsType[*k8sclient.APIStatusError](err); ok {
		return nil, &KubeError{Status: statusErr.StatusCode, Message: statusErr.Error()}
	}
	return nil, &KubeError{Message: fmt.Sprintf("GET request failed: %v", redactURLError(err))}
}

func kustomizationSelector(ref FluxKustomizationRef) url.Values {
	return url.Values{"labelSelector": {fluxKustomizationNameLabel + "=" + ref.Name + "," + fluxKustomizationNamespaceLabel + "=" + ref.Namespace}}
}

func kustomizationPath(ref FluxKustomizationRef) string {
	ns := cmp.Or(strings.TrimSpace(ref.Namespace), fluxNamespace)
	path := "/apis/kustomize.toolkit.fluxcd.io/v1/namespaces/" + url.PathEscape(ns) + "/kustomizations"
	if name := strings.TrimSpace(ref.Name); name != "" {
		path += "/" + url.PathEscape(name)
	}
	return path
}

func gitRepositoryPath(namespace, name string) string {
	return "/apis/source.toolkit.fluxcd.io/v1/namespaces/" + url.PathEscape(namespace) + "/gitrepositories/" + url.PathEscape(name)
}

func compareKustomizationRefs(a, b FluxKustomizationRef) int {
	if c := strings.Compare(a.Namespace, b.Namespace); c != 0 {
		return c
	}
	return strings.Compare(a.Name, b.Name)
}

// GitRepoSlug extracts "owner/repo" from a git remote URL.
func GitRepoSlug(rawURL string) string {
	ref := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSpace(rawURL), "/"), ".git")
	if i := strings.Index(ref, "://"); i != -1 {
		ref = ref[i+3:]
		j := strings.Index(ref, "/")
		if j == -1 {
			return ""
		}
		ref = ref[j+1:]
	} else if i := strings.Index(ref, ":"); i != -1 {
		ref = ref[i+1:]
	}
	parts := strings.Split(strings.Trim(ref, "/"), "/")
	if len(parts) < 2 || parts[len(parts)-2] == "" || parts[len(parts)-1] == "" {
		return ""
	}
	return parts[len(parts)-2] + "/" + parts[len(parts)-1]
}

// ImageRepositoryBasename extracts the repository basename from an image reference.
func ImageRepositoryBasename(image string) string {
	ref := strings.TrimSpace(image)
	if i := strings.Index(ref, "@"); i != -1 {
		ref = ref[:i]
	}
	if i := strings.LastIndex(ref, "/"); i != -1 {
		ref = ref[i+1:]
	}
	if i := strings.Index(ref, ":"); i != -1 {
		ref = ref[:i]
	}
	return ref
}

func (c *KubeClient) gitRepositorySlug(ctx context.Context, source FluxSourceRef) (string, *KubeError) {
	if source.Kind != "GitRepository" || source.Name == "" {
		return "", nil
	}
	body, kerr := c.doRead(ctx, gitRepositoryPath(source.Namespace, source.Name))
	if kerr != nil {
		return "", kerr
	}
	var repo struct {
		Spec struct {
			URL string `json:"url"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(body, &repo); err != nil {
		return "", &KubeError{Message: fmt.Sprintf("decode gitrepository %s/%s: %v", source.Namespace, source.Name, err)}
	}
	return GitRepoSlug(repo.Spec.URL), nil
}

// ResolveFluxSourceRepo returns the owner/repo of the GitRepository behind a Flux object.
func (c *KubeClient) ResolveFluxSourceRepo(ctx context.Context, obj prwire.FluxInvolvedObject) (string, *KubeError) {
	namespace := cmp.Or(strings.TrimSpace(obj.Namespace), fluxNamespace)
	source := FluxSourceRef{Kind: obj.Kind, Name: strings.TrimSpace(obj.Name), Namespace: namespace}
	if obj.Kind == kindKustomization {
		body, kerr := c.doRead(ctx, kustomizationPath(FluxKustomizationRef{Namespace: namespace, Name: source.Name}))
		if kerr != nil {
			return "", kerr
		}
		var k struct {
			Spec struct {
				SourceRef FluxSourceRef `json:"sourceRef"`
			} `json:"spec"`
		}
		if err := json.Unmarshal(body, &k); err != nil {
			return "", &KubeError{Message: fmt.Sprintf("decode kustomization %s/%s: %v", namespace, source.Name, err)}
		}
		source = k.Spec.SourceRef
		source.Namespace = cmp.Or(source.Namespace, namespace)
	}
	return c.gitRepositorySlug(ctx, source)
}

// GetKustomizationObservation fetches the live state of one Flux Kustomization.
func (c *KubeClient) GetKustomizationObservation(ctx context.Context, ref FluxKustomizationRef) (KustomizationObservation, *KubeError) {
	ns := cmp.Or(strings.TrimSpace(ref.Namespace), fluxNamespace)
	name := strings.TrimSpace(ref.Name)
	if name == "" {
		return KustomizationObservation{}, &KubeError{Status: http.StatusBadRequest, Message: "kustomization name is required"}
	}
	body, kerr := c.doRead(ctx, kustomizationPath(FluxKustomizationRef{Namespace: ns, Name: name}))
	if kerr != nil {
		return KustomizationObservation{}, kerr
	}
	var item struct {
		Metadata struct {
			Name        string            `json:"name"`
			Namespace   string            `json:"namespace"`
			Annotations map[string]string `json:"annotations"`
		} `json:"metadata"`
		Spec struct {
			Path      string        `json:"path"`
			Suspend   bool          `json:"suspend"`
			SourceRef FluxSourceRef `json:"sourceRef"`
		} `json:"spec"`
		Status struct {
			LastHandledReconcileAt string          `json:"lastHandledReconcileAt"`
			LastAppliedRevision    string          `json:"lastAppliedRevision"`
			Conditions             []FluxCondition `json:"conditions"`
		} `json:"status"`
	}
	if err := json.Unmarshal(body, &item); err != nil {
		return KustomizationObservation{}, &KubeError{Message: fmt.Sprintf("decode kustomization %s/%s: %v", ns, name, err)}
	}
	itemNS := cmp.Or(item.Metadata.Namespace, ns)
	sourceRef := item.Spec.SourceRef
	sourceRef.Namespace = cmp.Or(sourceRef.Namespace, itemNS)
	return KustomizationObservation{
		Ref:                    FluxKustomizationRef{Namespace: itemNS, Name: cmp.Or(item.Metadata.Name, name), Path: strings.TrimSpace(item.Spec.Path)},
		Suspended:              item.Spec.Suspend,
		RequestedAt:            item.Metadata.Annotations[fluxReconcileRequestedAtAnnotation],
		LastHandledReconcileAt: item.Status.LastHandledReconcileAt,
		LastAppliedRevision:    item.Status.LastAppliedRevision,
		SourceRef:              sourceRef,
		Conditions:             item.Status.Conditions,
	}, nil
}

// DiscoverRepoKustomizations returns the sorted Kustomizations whose GitRepository source is repo.
func (c *KubeClient) DiscoverRepoKustomizations(ctx context.Context, repo string) ([]FluxKustomizationRef, *KubeError) {
	repo = strings.TrimSpace(repo)
	if c.apiServer == "" || repo == "" {
		return nil, nil
	}
	slugs := make(map[FluxSourceRef]string)
	var refs []FluxKustomizationRef
	for _, namespace := range rolloutKustomizationNamespaces {
		body, kerr := c.doRead(ctx, kustomizationPath(FluxKustomizationRef{Namespace: namespace}))
		if kerr != nil {
			return nil, kerr
		}
		observations, err := decodeKustomizationList(body, namespace)
		if err != nil {
			return nil, &KubeError{Message: fmt.Sprintf("decode kustomization list: %v", err)}
		}
		for _, obs := range observations {
			if obs.Suspended {
				continue
			}
			slug, ok := slugs[obs.SourceRef]
			if !ok {
				if slug, kerr = c.gitRepositorySlug(ctx, obs.SourceRef); kerr != nil {
					return nil, kerr
				}
				slugs[obs.SourceRef] = slug
			}
			if slug != "" && strings.EqualFold(strings.TrimSpace(slug), repo) {
				refs = append(refs, obs.Ref)
			}
		}
	}
	slices.SortFunc(refs, compareKustomizationRefs)
	return refs, nil
}

func normalizeKustomizationPath(p string) string {
	p = strings.TrimSpace(p)
	for strings.HasPrefix(p, "./") {
		p = strings.TrimPrefix(p, "./")
	}
	p = strings.Trim(p, "/")
	if p == "." {
		return ""
	}
	return p
}

func normalizeChangedFilePath(p string) string {
	p = strings.TrimSpace(p)
	for strings.HasPrefix(p, "./") {
		p = strings.TrimPrefix(p, "./")
	}
	return strings.TrimLeft(p, "/")
}

// FilterKustomizationsByFiles returns the subset of refs whose spec.path matches
// at least one path in changedFiles. A ref whose normalized path is "" or "."
// represents the repository root and matches any non-empty changedFiles list.
func FilterKustomizationsByFiles(refs []FluxKustomizationRef, changedFiles []string) []FluxKustomizationRef {
	if len(refs) == 0 || len(changedFiles) == 0 {
		return nil
	}
	normFiles := make([]string, 0, len(changedFiles))
	for _, f := range changedFiles {
		if nf := normalizeChangedFilePath(f); nf != "" {
			normFiles = append(normFiles, nf)
		}
	}
	if len(normFiles) == 0 {
		return nil
	}
	var matched []FluxKustomizationRef
	for _, ref := range refs {
		normPath := normalizeKustomizationPath(ref.Path)
		if normPath == "" {
			matched = append(matched, ref)
			continue
		}
		prefix := normPath + "/"
		for _, nf := range normFiles {
			if nf == normPath || strings.HasPrefix(nf, prefix) {
				matched = append(matched, ref)
				break
			}
		}
	}
	return matched
}

// DiscoverImageKustomizations returns every Flux Kustomization owning a workload that runs one of imageNames.
func (c *KubeClient) DiscoverImageKustomizations(ctx context.Context, imageNames []string) ([]FluxKustomizationRef, *KubeError) {
	if c.apiServer == "" || len(imageNames) == 0 {
		return nil, nil
	}
	var workloads []WorkloadImageRef
	for _, path := range workloadListPaths {
		body, kerr := c.doRead(ctx, path)
		if kerr != nil {
			if kerr.Status == http.StatusNotFound {
				continue
			}
			return nil, kerr
		}
		refs, err := decodeWorkloadImageRefs(body)
		if err != nil {
			return nil, &KubeError{Message: fmt.Sprintf("decode %s: %v", path, err)}
		}
		workloads = append(workloads, refs...)
	}
	if refs := kustomizationsForImages(workloads, imageNames); len(refs) > 0 {
		return refs, nil
	}
	body, kerr := c.doRead(ctx, kustomizationPath(FluxKustomizationRef{Namespace: fluxNamespace}))
	if kerr != nil {
		return nil, kerr
	}
	refs, err := decodeImageTagKustomizations(body)
	if err != nil {
		return nil, &KubeError{Message: fmt.Sprintf("decode kustomizations: %v", err)}
	}
	return refs, nil
}

// ListKustomizationConfigMaps lists when each ConfigMap applied by ref last changed.
func (c *KubeClient) ListKustomizationConfigMaps(ctx context.Context, ref FluxKustomizationRef) ([]ConfigMapChange, *KubeError) {
	body, kerr := c.doRead(ctx, "/api/v1/configmaps?"+kustomizationSelector(ref).Encode())
	if kerr != nil {
		return nil, kerr
	}
	changes, err := decodeConfigMapChanges(body)
	if err != nil {
		return nil, &KubeError{Message: fmt.Sprintf("decode %s configmaps: %v", ref.Name, err)}
	}
	return changes, nil
}

// ListKustomizationWorkloads lists the Deployments, StatefulSets, DaemonSets, RestateDeployments and RestateClusters applied by ref.
func (c *KubeClient) ListKustomizationWorkloads(ctx context.Context, ref FluxKustomizationRef) ([]WorkloadRollout, *KubeError) {
	query := kustomizationSelector(ref)
	var workloads []WorkloadRollout
	for _, k := range rolloutWorkloadKinds {
		body, kerr := c.doRead(ctx, k.Path+"?"+query.Encode())
		if kerr != nil {
			if kerr.Status == http.StatusNotFound {
				continue
			}
			return nil, kerr
		}
		decoded, err := decodeWorkloadRollouts(k.Kind, body)
		if err != nil {
			return nil, &KubeError{Message: fmt.Sprintf("decode %s: %v", k.Path, err)}
		}
		workloads = append(workloads, decoded...)
	}
	return workloads, nil
}

func workloadMatchesImageSet(images []string, targets map[string]struct{}) bool {
	for _, img := range images {
		if _, ok := targets[ImageRepositoryBasename(img)]; ok {
			return true
		}
	}
	return false
}

func kustomizationsForImages(workloads []WorkloadImageRef, imageNames []string) []FluxKustomizationRef {
	if len(workloads) == 0 || len(imageNames) == 0 {
		return nil
	}
	targets := make(map[string]struct{}, len(imageNames))
	for _, n := range imageNames {
		if trimmed := strings.TrimSpace(n); trimmed != "" {
			targets[trimmed] = struct{}{}
		}
	}
	seen := make(map[FluxKustomizationRef]struct{})
	var refs []FluxKustomizationRef
	for _, w := range workloads {
		if strings.TrimSpace(w.DeletionTimestamp) != "" || w.Labels[fluxKustomizationNameLabel] == "" {
			continue
		}
		if !workloadMatchesImageSet(w.Images, targets) {
			continue
		}
		ref := FluxKustomizationRef{
			Namespace: cmp.Or(w.Labels[fluxKustomizationNamespaceLabel], fluxNamespace),
			Name:      w.Labels[fluxKustomizationNameLabel],
		}
		if _, dup := seen[ref]; !dup {
			seen[ref] = struct{}{}
			refs = append(refs, ref)
		}
	}
	slices.SortFunc(refs, compareKustomizationRefs)
	return refs
}

func decodeImageTagKustomizations(body []byte) ([]FluxKustomizationRef, error) {
	var list struct {
		Items []struct {
			Metadata struct {
				Name      string `json:"name"`
				Namespace string `json:"namespace"`
			} `json:"metadata"`
			Spec struct {
				PostBuild struct {
					SubstituteFrom []struct {
						Kind string `json:"kind"`
						Name string `json:"name"`
					} `json:"substituteFrom"`
				} `json:"postBuild"`
			} `json:"spec"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, err
	}
	var refs []FluxKustomizationRef
	for _, item := range list.Items {
		for _, s := range item.Spec.PostBuild.SubstituteFrom {
			if s.Kind == kindConfigMap && s.Name == imageTagsConfigMap {
				refs = append(refs, FluxKustomizationRef{
					Namespace: item.Metadata.Namespace,
					Name:      item.Metadata.Name,
				})
				break
			}
		}
	}
	slices.SortFunc(refs, compareKustomizationRefs)
	return refs, nil
}

func decodeWorkloadImageRefs(body []byte) ([]WorkloadImageRef, error) {
	var list struct {
		Items []struct {
			Metadata struct {
				Labels            map[string]string `json:"labels"`
				DeletionTimestamp string            `json:"deletionTimestamp"`
			} `json:"metadata"`
			Spec struct {
				Template struct {
					Spec struct {
						Containers []struct {
							Image string `json:"image"`
						} `json:"containers"`
						InitContainers []struct {
							Image string `json:"image"`
						} `json:"initContainers"`
					} `json:"spec"`
				} `json:"template"`
				JobTemplate struct {
					Spec struct {
						Template struct {
							Spec struct {
								Containers []struct {
									Image string `json:"image"`
								} `json:"containers"`
								InitContainers []struct {
									Image string `json:"image"`
								} `json:"initContainers"`
							} `json:"spec"`
						} `json:"template"`
					} `json:"spec"`
				} `json:"jobTemplate"`
				Compute struct {
					Image string `json:"image"`
				} `json:"compute"`
			} `json:"spec"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, err
	}
	var refs []WorkloadImageRef
	for _, item := range list.Items {
		var images []string
		for _, c := range item.Spec.Template.Spec.Containers {
			images = append(images, c.Image)
		}
		for _, c := range item.Spec.Template.Spec.InitContainers {
			images = append(images, c.Image)
		}
		for _, c := range item.Spec.JobTemplate.Spec.Template.Spec.Containers {
			images = append(images, c.Image)
		}
		for _, c := range item.Spec.JobTemplate.Spec.Template.Spec.InitContainers {
			images = append(images, c.Image)
		}
		if item.Spec.Compute.Image != "" {
			images = append(images, item.Spec.Compute.Image)
		}
		refs = append(refs, WorkloadImageRef{
			Labels:            item.Metadata.Labels,
			Images:            images,
			DeletionTimestamp: strings.TrimSpace(item.Metadata.DeletionTimestamp),
		})
	}
	return refs, nil
}

func latestManagedFieldTime(fields []KubeManagedField) time.Time {
	var latest time.Time
	for _, f := range fields {
		if f.Subresource == "" && f.Time.After(latest) {
			latest = f.Time
		}
	}
	return latest
}

func decodeConfigMapChanges(body []byte) ([]ConfigMapChange, error) {
	var list struct {
		Items []struct {
			Metadata KubeObjectMeta `json:"metadata"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, err
	}
	changes := make([]ConfigMapChange, 0, len(list.Items))
	for _, item := range list.Items {
		changes = append(changes, ConfigMapChange{
			Namespace: item.Metadata.Namespace,
			Name:      item.Metadata.Name,
			ChangedAt: latestManagedFieldTime(item.Metadata.ManagedFields),
		})
	}
	return changes, nil
}

func decodeKustomizationList(body []byte, namespace string) ([]KustomizationObservation, error) {
	var list struct {
		Items []struct {
			Metadata struct {
				Name        string            `json:"name"`
				Namespace   string            `json:"namespace"`
				Annotations map[string]string `json:"annotations"`
			} `json:"metadata"`
			Spec struct {
				Path      string        `json:"path"`
				Suspend   bool          `json:"suspend"`
				SourceRef FluxSourceRef `json:"sourceRef"`
			} `json:"spec"`
			Status struct {
				LastHandledReconcileAt string          `json:"lastHandledReconcileAt"`
				LastAppliedRevision    string          `json:"lastAppliedRevision"`
				Conditions             []FluxCondition `json:"conditions"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, err
	}
	observations := make([]KustomizationObservation, 0, len(list.Items))
	for _, item := range list.Items {
		itemNS := cmp.Or(item.Metadata.Namespace, namespace)
		sourceRef := item.Spec.SourceRef
		sourceRef.Namespace = cmp.Or(sourceRef.Namespace, itemNS)
		observations = append(observations, KustomizationObservation{
			Ref:                    FluxKustomizationRef{Namespace: itemNS, Name: item.Metadata.Name, Path: strings.TrimSpace(item.Spec.Path)},
			Suspended:              item.Spec.Suspend,
			RequestedAt:            item.Metadata.Annotations[fluxReconcileRequestedAtAnnotation],
			LastHandledReconcileAt: item.Status.LastHandledReconcileAt,
			LastAppliedRevision:    item.Status.LastAppliedRevision,
			SourceRef:              sourceRef,
			Conditions:             item.Status.Conditions,
		})
	}
	return observations, nil
}

type kubeEnvVar struct {
	Name      string `json:"name"`
	Value     string `json:"value"`
	ValueFrom *struct {
		ConfigMapKeyRef *struct {
			Name string `json:"name"`
		} `json:"configMapKeyRef"`
	} `json:"valueFrom"`
}

type kubeContainerSpec struct {
	Image   string       `json:"image"`
	Env     []kubeEnvVar `json:"env"`
	EnvFrom []struct {
		ConfigMapRef *struct {
			Name string `json:"name"`
		} `json:"configMapRef"`
	} `json:"envFrom"`
	Resources KubeResourceRequirements `json:"resources"`
}

type kubeWorkloadItem struct {
	Metadata KubeObjectMeta `json:"metadata"`
	Spec     struct {
		Replicas *int32             `json:"replicas"`
		Selector *KubeLabelSelector `json:"selector"`
		Template struct {
			Spec struct {
				Containers     []kubeContainerSpec `json:"containers"`
				InitContainers []kubeContainerSpec `json:"initContainers"`
				Volumes        []struct {
					ConfigMap *struct {
						Name string `json:"name"`
					} `json:"configMap"`
				} `json:"volumes"`
			} `json:"spec"`
		} `json:"template"`
		Compute struct {
			Image     string                   `json:"image"`
			Replicas  *int32                   `json:"replicas"`
			Env       []kubeEnvVar             `json:"env"`
			Resources KubeResourceRequirements `json:"resources"`
		} `json:"compute"`
	} `json:"spec"`
	Status struct {
		ObservedGeneration     int64           `json:"observedGeneration"`
		Replicas               int32           `json:"replicas"`
		UpdatedReplicas        int32           `json:"updatedReplicas"`
		AvailableReplicas      int32           `json:"availableReplicas"`
		ReadyReplicas          int32           `json:"readyReplicas"`
		DeploymentID           string          `json:"deploymentId"`
		UpdateRevision         string          `json:"updateRevision"`
		CurrentRevision        string          `json:"currentRevision"`
		DesiredNumberScheduled int32           `json:"desiredNumberScheduled"`
		UpdatedNumberScheduled int32           `json:"updatedNumberScheduled"`
		NumberAvailable        int32           `json:"numberAvailable"`
		Conditions             []FluxCondition `json:"conditions"`
	} `json:"status"`
}

func (item kubeWorkloadItem) extractConfigMapRefs() []string {
	var refs []string
	add := func(name string) {
		if name != "" && !slices.Contains(refs, name) {
			refs = append(refs, name)
		}
	}
	for _, v := range item.Spec.Template.Spec.Volumes {
		if v.ConfigMap != nil {
			add(v.ConfigMap.Name)
		}
	}
	for _, c := range append(slices.Clone(item.Spec.Template.Spec.Containers), item.Spec.Template.Spec.InitContainers...) {
		for _, ef := range c.EnvFrom {
			if ef.ConfigMapRef != nil {
				add(ef.ConfigMapRef.Name)
			}
		}
		for _, e := range c.Env {
			if e.ValueFrom != nil && e.ValueFrom.ConfigMapKeyRef != nil {
				add(e.ValueFrom.ConfigMapKeyRef.Name)
			}
		}
	}
	return refs
}

func (item kubeWorkloadItem) extractEnvAndResources() (map[string]string, KubeResourceRequirements) {
	var envVars []kubeEnvVar
	var res KubeResourceRequirements
	if len(item.Spec.Template.Spec.Containers) > 0 {
		envVars = item.Spec.Template.Spec.Containers[0].Env
		res = item.Spec.Template.Spec.Containers[0].Resources
	} else if len(item.Spec.Compute.Env) > 0 || len(item.Spec.Compute.Resources.Limits) > 0 || len(item.Spec.Compute.Resources.Requests) > 0 {
		envVars = item.Spec.Compute.Env
		res = item.Spec.Compute.Resources
	}
	var env map[string]string
	if len(envVars) > 0 {
		env = make(map[string]string, len(envVars))
		for _, e := range envVars {
			if e.Name != "" {
				env[e.Name] = e.Value
			}
		}
	}
	return env, res
}

func (item kubeWorkloadItem) toRollout(kind string) WorkloadRollout {
	var images []string
	for _, c := range item.Spec.Template.Spec.Containers {
		images = append(images, c.Image)
	}
	for _, c := range item.Spec.Template.Spec.InitContainers {
		images = append(images, c.Image)
	}
	if item.Spec.Compute.Image != "" {
		images = append(images, item.Spec.Compute.Image)
	}
	replicas := cmp.Or(item.Spec.Replicas, item.Spec.Compute.Replicas)
	env, res := item.extractEnvAndResources()
	st := item.Status
	return WorkloadRollout{
		Kind:                   kind,
		UID:                    item.Metadata.UID,
		Selector:               item.Spec.Selector,
		Namespace:              item.Metadata.Namespace,
		Name:                   item.Metadata.Name,
		Images:                 images,
		ChangedAt:              latestManagedFieldTime(item.Metadata.ManagedFields),
		Annotations:            item.Metadata.Annotations,
		ConfigMapRefs:          item.extractConfigMapRefs(),
		Generation:             item.Metadata.Generation,
		ObservedGeneration:     st.ObservedGeneration,
		Replicas:               *cmp.Or(replicas, new(int32(1))),
		UpdatedReplicas:        st.UpdatedReplicas,
		AvailableReplicas:      st.AvailableReplicas,
		StatusReplicas:         st.Replicas,
		ReadyReplicas:          st.ReadyReplicas,
		DeploymentID:           st.DeploymentID,
		UpdateRevision:         st.UpdateRevision,
		CurrentRevision:        st.CurrentRevision,
		DesiredNumberScheduled: st.DesiredNumberScheduled,
		UpdatedNumberScheduled: st.UpdatedNumberScheduled,
		NumberAvailable:        st.NumberAvailable,
		ProgressDeadlineExceeded: slices.ContainsFunc(st.Conditions, func(c FluxCondition) bool {
			return c.Type == "Progressing" && c.Status == "False" && c.Reason == "ProgressDeadlineExceeded"
		}),
		ReadyConditionTrue: slices.ContainsFunc(st.Conditions, func(c FluxCondition) bool {
			return c.Type == "Ready" && c.Status == "True"
		}),
		Env:               env,
		Resources:         res,
		DeletionTimestamp: strings.TrimSpace(item.Metadata.DeletionTimestamp),
		Finalizers:        slices.Clone(item.Metadata.Finalizers),
	}
}

func decodeWorkloadRollouts(kind string, body []byte) ([]WorkloadRollout, error) {
	var list struct {
		Items []kubeWorkloadItem `json:"items"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, err
	}
	workloads := make([]WorkloadRollout, 0, len(list.Items))
	for _, item := range list.Items {
		workloads = append(workloads, item.toRollout(kind))
	}
	return workloads, nil
}
