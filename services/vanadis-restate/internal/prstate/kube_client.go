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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/k8sauth"
	"github.com/azylman/aerial/pkg/k8sclient"
	"github.com/azylman/aerial/pkg/prwire"
)

// In-cluster service-account paths and the Flux objects the effects write.
const (
	DefaultKubeTokenPath = k8sauth.DefaultTokenPath
	DefaultKubeCAPath    = k8sauth.DefaultCAPath

	fluxNamespace                      = "flux-system"
	imageTagsConfigMap                 = "aerial-image-tags"
	fluxReconcileRequestedAtAnnotation = "reconcile.fluxcd.io/requestedAt"
	kubeResponseLimit                  = 64 << 10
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

// KubeEffector is the Kubernetes/Flux boundary for restate-owned Flux and
// image effects. *KubeClient satisfies it; the Restate binding wraps every
// call in one journaled restate.Run.
type KubeEffector interface {
	DispatchGitPush(ctx context.Context, req GitPushRequest) *KubeError
	PromoteImageTag(ctx context.Context, req ImagePromotionRequest) (string, *KubeError)
	ReconcileKustomization(ctx context.Context, namespace, name, requestedAt string) *KubeError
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
		"metadata":   map[string]string{"name": imageTagsConfigMap, "namespace": fluxNamespace},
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
