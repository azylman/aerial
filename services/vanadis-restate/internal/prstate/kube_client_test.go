package prstate

import (
	"context"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
)

// kubeCallLog is one request the hermetic Kubernetes server received.
type kubeCallLog struct {
	route string
	auth  string
	body  string
}

// kubeServer is the declarative hermetic Kubernetes API and Flux receiver:
// each "METHOD path" route answers its statuses in order, repeating the
// last; unknown routes answer 404.
type kubeServer struct {
	mu     sync.Mutex
	routes map[string][]int
	calls  []kubeCallLog
}

func (k *kubeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	route := r.Method + " " + r.URL.Path
	k.mu.Lock()
	k.calls = append(k.calls, kubeCallLog{route: route, auth: r.Header.Get("Authorization"), body: string(body)})
	status := http.StatusNotFound
	if seq := k.routes[route]; len(seq) > 0 {
		status = seq[0]
		if len(seq) > 1 {
			k.routes[route] = seq[1:]
		}
	}
	k.mu.Unlock()
	w.WriteHeader(status)
	_, _ = w.Write([]byte("{}"))
}

func (k *kubeServer) routesCalled() []string {
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.calls) == 0 {
		return nil
	}
	out := make([]string, 0, len(k.calls))
	for _, c := range k.calls {
		out = append(out, c.route)
	}
	return out
}

func (k *kubeServer) first() kubeCallLog {
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.calls) == 0 {
		return kubeCallLog{}
	}
	return k.calls[0]
}

// newKubeServer starts a plain-HTTP hermetic server for routes.
func newKubeServer(t *testing.T, routes map[string][]int) (*httptest.Server, *kubeServer) {
	t.Helper()
	ks := &kubeServer{routes: routes}
	srv := httptest.NewServer(ks)
	t.Cleanup(srv.Close)
	return srv, ks
}

// newKubeServerOnly starts a plain-HTTP hermetic server for routes returning only the server.
func newKubeServerOnly(t *testing.T, routes map[string][]int) *httptest.Server {
	t.Helper()
	ks := &kubeServer{routes: routes}
	srv := httptest.NewServer(ks)
	t.Cleanup(srv.Close)
	return srv
}

// writeToken writes a service-account token file and returns its path.
func writeToken(t *testing.T, token string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(path, []byte(token+"\n"), 0o600))
	return path
}

const (
	cmPath        = "/api/v1/namespaces/flux-system/configmaps/aerial-image-tags"
	cmCreatePath  = "/api/v1/namespaces/flux-system/configmaps"
	coreKustPath  = "/apis/kustomize.toolkit.fluxcd.io/v1/namespaces/flux-system/kustomizations/core"
	receiverRoute = "POST /hook"
)

func TestKubeClientDispatchGitPush(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		routes      map[string][]int
		noReceiver  bool
		deadServer  bool
		wantStatus  int
		wantErr     bool
		wantRoutes  []string
		wantPayload string
	}{
		{name: "no receiver url is a no-op", noReceiver: true},
		{
			name: "receiver accepts the push", routes: map[string][]int{receiverRoute: {202}}, wantRoutes: []string{receiverRoute},
			wantPayload: `{"repo":"azylman/aerial","ref":"refs/heads/main","commit":"m1","pr_number":7}`,
		},
		{name: "receiver failure keeps its status", routes: map[string][]int{receiverRoute: {500}}, wantErr: true, wantStatus: 500, wantRoutes: []string{receiverRoute}},
		{name: "unreachable receiver is a transport error", deadServer: true, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv, ks := newKubeServer(t, tc.routes)
			receiver := srv.URL + "/hook"
			if tc.noReceiver {
				receiver = ""
			}
			if tc.deadServer {
				srv.Close()
			}
			c := NewKubeClient(srv.Client(), "", "", "", receiver)
			kerr := c.DispatchGitPush(context.Background(), GitPushRequest{Repo: "azylman/aerial", Ref: "refs/heads/main", Commit: "m1", PRNumber: 7})
			require.Equal(t, tc.wantErr, kerr != nil)
			if kerr != nil {
				require.Equal(t, tc.wantStatus, kerr.Status)
			}
			require.Equal(t, tc.wantRoutes, ks.routesCalled())
			if tc.wantPayload != "" {
				require.Equal(t, tc.wantPayload, ks.first().body)
			}
		})
	}
}

func TestKubeClientPromoteImageTag(t *testing.T) {
	t.Parallel()
	patch, post := "PATCH "+cmPath, "POST "+cmCreatePath
	tests := []struct {
		name         string
		routes       map[string][]int
		image        string
		commit       string
		noAPI        bool
		receiver     bool
		missingToken bool
		wantWorkload string
		wantStatus   int
		wantErr      bool
		wantRoutes   []string
		wantBody     string
		wantAuth     string
	}{
		{name: "none image promotes nothing", image: "ghcr.io/azylman/none:abc", commit: "s1"},
		{
			name: "patch writes the tag", routes: map[string][]int{patch: {200}}, image: "ghcr.io/azylman/aerial-eri:s1", commit: "s1",
			wantWorkload: "aerial-eri", wantRoutes: []string{patch}, wantAuth: "Bearer tok",
			wantBody: `{"apiVersion":"v1","data":{"TAG_AERIAL_ERI":"s1"},"kind":"ConfigMap","metadata":{"labels":{"reconcile.fluxcd.io/watch":"Enabled"},"name":"aerial-image-tags","namespace":"flux-system"}}`,
		},
		{name: "missing configmap is created", routes: map[string][]int{patch: {404}, post: {201}}, image: "eri", commit: "s1", wantWorkload: "eri", wantRoutes: []string{patch, post}, wantAuth: "Bearer tok"},
		{name: "create race falls back to patch", routes: map[string][]int{patch: {404, 200}, post: {409}}, image: "eri", commit: "s1", wantWorkload: "eri", wantRoutes: []string{patch, post, patch}, wantAuth: "Bearer tok"},
		{name: "create rejection is terminal", routes: map[string][]int{patch: {404}, post: {422}}, image: "eri", commit: "s1", wantErr: true, wantStatus: 422, wantRoutes: []string{patch, post}, wantAuth: "Bearer tok"},
		{name: "forbidden patch without receiver fails", routes: map[string][]int{patch: {403}}, image: "eri", commit: "s1", wantErr: true, wantStatus: 403, wantRoutes: []string{patch}, wantAuth: "Bearer tok"},
		{name: "receiver success covers a failed patch", routes: map[string][]int{patch: {500}, receiverRoute: {200}}, image: "eri", commit: "s1", receiver: true, wantWorkload: "eri", wantRoutes: []string{patch, receiverRoute}, wantAuth: "Bearer tok"},
		{name: "receiver failure without api fails", routes: map[string][]int{receiverRoute: {502}}, image: "eri", commit: "s1", noAPI: true, receiver: true, wantErr: true, wantStatus: 502, wantRoutes: []string{receiverRoute}},
		{name: "zero commit without receiver writes nothing", image: "eri", commit: "0000000000000000000000000000000000000000"},
		{name: "unreadable token sends no auth", routes: map[string][]int{patch: {200}}, image: "eri", commit: "s1", missingToken: true, wantWorkload: "eri", wantRoutes: []string{patch}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv, ks := newKubeServer(t, tc.routes)
			api, receiver := srv.URL, ""
			if tc.noAPI {
				api = ""
			}
			if tc.receiver {
				receiver = srv.URL + "/hook"
			}
			tokenPath := writeToken(t, "tok")
			if tc.missingToken {
				tokenPath = filepath.Join(t.TempDir(), "absent")
			}
			c := NewKubeClient(srv.Client(), api, tokenPath, "", receiver)
			workload, kerr := c.PromoteImageTag(context.Background(), ImagePromotionRequest{Image: tc.image, Repo: "azylman/aerial", CommitSHA: tc.commit})
			require.Equal(t, tc.wantWorkload, workload)
			require.Equal(t, tc.wantErr, kerr != nil)
			if kerr != nil {
				require.Equal(t, tc.wantStatus, kerr.Status)
			}
			require.Equal(t, tc.wantRoutes, ks.routesCalled())
			if tc.wantBody != "" {
				require.Equal(t, tc.wantBody, ks.first().body)
			}
			require.Equal(t, tc.wantAuth, ks.first().auth)
		})
	}
}

func TestKubeClientReconcileKustomization(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		routes     map[string][]int
		namespace  string
		noAPI      bool
		wantErr    bool
		wantStatus int
		wantRetry  bool
		wantRoutes []string
		wantBody   string
	}{
		{
			name: "patch requests the reconcile", routes: map[string][]int{"PATCH " + coreKustPath: {200}}, namespace: "flux-system",
			wantRoutes: []string{"PATCH " + coreKustPath}, wantBody: `{"metadata":{"annotations":{"reconcile.fluxcd.io/requestedAt":"2026-11-20T00:00:00Z"}}}`,
		},
		{name: "empty namespace defaults to flux-system", routes: map[string][]int{"PATCH " + coreKustPath: {200}}, wantRoutes: []string{"PATCH " + coreKustPath}},
		{name: "missing kustomization is terminal", namespace: "flux-system", wantErr: true, wantStatus: 404, wantRoutes: []string{"PATCH " + coreKustPath}},
		{name: "throttled patch is retryable", routes: map[string][]int{"PATCH " + coreKustPath: {429}}, namespace: "flux-system", wantErr: true, wantStatus: 429, wantRetry: true, wantRoutes: []string{"PATCH " + coreKustPath}},
		{name: "no api server is a retryable configuration error", noAPI: true, wantErr: true, wantRetry: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv, ks := newKubeServer(t, tc.routes)
			api := srv.URL
			if tc.noAPI {
				api = ""
			}
			c := NewKubeClient(srv.Client(), api, "", "", "")
			kerr := c.ReconcileKustomization(context.Background(), tc.namespace, "core", "2026-11-20T00:00:00Z")
			require.Equal(t, tc.wantErr, kerr != nil)
			if kerr != nil {
				require.Equal(t, tc.wantStatus, kerr.Status)
				require.Equal(t, tc.wantRetry, kerr.Retryable())
			}
			require.Equal(t, tc.wantRoutes, ks.routesCalled())
			if tc.wantBody != "" {
				require.Equal(t, tc.wantBody, ks.first().body)
			}
		})
	}
}

func TestKubeClientTLS(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		withCA  bool
		wantErr bool
	}{
		{name: "service-account ca is trusted", withCA: true},
		{name: "missing ca keeps the system pool and fails verification", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewTLSServer(&kubeServer{routes: map[string][]int{"PATCH " + coreKustPath: {200}}})
			t.Cleanup(srv.Close)
			caPath := filepath.Join(t.TempDir(), "ca.crt")
			if tc.withCA {
				pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
				require.NoError(t, os.WriteFile(caPath, pemBytes, 0o600))
			}
			c := NewKubeClient(nil, srv.URL, "", caPath, "")
			kerr := c.ReconcileKustomization(context.Background(), "", "core", "t1")
			require.Equal(t, tc.wantErr, kerr != nil)
		})
	}
}

func TestNormalizeReceiverURL(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "receiver webhook is kept and trimmed", raw: " http://receiver.flux/hook/abc/ ", want: "http://receiver.flux/hook/abc"},
		{name: "notification controller root is the event server", raw: "http://notification-controller.flux-system/", want: ""},
		{name: "notification controller receiver path is kept", raw: "http://notification-controller:9292/hook/abc", want: "http://notification-controller:9292/hook/abc"},
		{name: "unparseable value is kept as is", raw: "not a url", want: "not a url"},
		{name: "empty stays empty", raw: "", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, normalizeReceiverURL(tc.raw))
		})
	}
}

func TestInClusterAPIServer(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		host string
		port string
		want string
	}{
		{name: "ipv4 service host", host: "192.0.2.1", port: "443", want: "https://192.0.2.1:443"},
		{name: "ipv6 service host is bracketed", host: "fd00::1", port: "443", want: "https://[fd00::1]:443"},
		{name: "outside a cluster", host: "", port: "443", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, InClusterAPIServer(tc.host, tc.port))
		})
	}
}

func TestKubeError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		err       *KubeError
		wantRetry bool
		wantText  string
	}{
		{name: "nil is not retryable", err: nil, wantText: ""},
		{name: "transport failure is retryable", err: &KubeError{Message: "dial"}, wantRetry: true, wantText: "dial"},
		{name: "server error is retryable", err: &KubeError{Status: 503, Message: "down"}, wantRetry: true, wantText: "kube status 503: down"},
		{name: "conflict is retryable", err: &KubeError{Status: 409, Message: "conflict"}, wantRetry: true, wantText: "kube status 409: conflict"},
		{name: "forbidden is terminal", err: &KubeError{Status: 403, Message: "rbac"}, wantText: "kube status 403: rbac"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.wantRetry, tc.err.Retryable())
			require.Equal(t, tc.wantText, tc.err.Error())
		})
	}
}

func TestKubeClientTransportErrorRedactsReceiverURL(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		secret string
	}{
		{name: "tokenized receiver path never reaches the error", secret: "s3cr3t-receiver-token"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := newKubeServerOnly(t, nil)
			receiver := srv.URL + "/hook/" + tc.secret
			srv.Close()
			kerr := NewKubeClient(srv.Client(), "", "", "", receiver).DispatchGitPush(context.Background(), GitPushRequest{Repo: "azylman/aerial", Ref: "refs/heads/main", Commit: "m1"})
			require.NotNil(t, kerr)
			require.True(t, kerr.Retryable())
			require.NotContains(t, kerr.Error(), tc.secret)
		})
	}
}

func TestKubeClientReceiverStatusErrorRedactsReceiverURL(t *testing.T) {
	t.Parallel()
	secret := "s3cr3t-receiver-token"
	srv := newKubeServerOnly(t, map[string][]int{"POST /hook/" + secret: {500}})
	receiver := srv.URL + "/hook/" + secret
	kerr := NewKubeClient(srv.Client(), "", "", "", receiver).DispatchGitPush(context.Background(), GitPushRequest{Repo: "azylman/aerial", Ref: "refs/heads/main", Commit: "m1"})
	require.NotNil(t, kerr)
	require.Equal(t, 500, kerr.Status)
	require.True(t, kerr.Retryable())
	require.NotContains(t, kerr.Error(), secret)
}

func TestKubeClientReadMethods(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/apis/kustomize.toolkit.fluxcd.io/v1/namespaces/flux-system/kustomizations":
			_, _ = w.Write([]byte(`{"items":[
				{"metadata":{"name":"aerial","namespace":"flux-system","annotations":{"reconcile.fluxcd.io/requestedAt":"2026-04-10T12:00:00Z"}},"spec":{"path":"./k8s","sourceRef":{"kind":"GitRepository","name":"aerial","namespace":"flux-system"},"postBuild":{"substituteFrom":[{"kind":"ConfigMap","name":"aerial-image-tags"}]}},"status":{"lastHandledReconcileAt":"2026-04-10T12:00:05Z","lastAppliedRevision":"main@sha1:abc123","conditions":[{"type":"Ready","status":"True"}]}},
				{"metadata":{"name":"paused","namespace":"flux-system"},"spec":{"path":"./k8s/paused","suspend":true,"sourceRef":{"kind":"GitRepository","name":"aerial","namespace":"flux-system"}}}
			]}`))
		case "/apis/kustomize.toolkit.fluxcd.io/v1/namespaces/flux-system/kustomizations/aerial":
			_, _ = w.Write([]byte(`{"metadata":{"name":"aerial","namespace":"flux-system","annotations":{"reconcile.fluxcd.io/requestedAt":"2026-04-10T12:00:00Z"}},"spec":{"path":"./k8s","sourceRef":{"kind":"GitRepository","name":"aerial","namespace":"flux-system"}},"status":{"lastHandledReconcileAt":"2026-04-10T12:00:05Z","lastAppliedRevision":"main@sha1:abc123","conditions":[{"type":"Ready","status":"True"}]}}`))
		case "/apis/source.toolkit.fluxcd.io/v1/namespaces/flux-system/gitrepositories/aerial":
			_, _ = w.Write([]byte(`{"spec":{"url":"https://github.com/azylman/aerial.git"}}`))
		case "/apis/apps/v1/deployments":
			_, _ = w.Write([]byte(`{"items":[{"metadata":{"name":"eri","namespace":"default","generation":2,"labels":{"kustomize.toolkit.fluxcd.io/name":"aerial","kustomize.toolkit.fluxcd.io/namespace":"flux-system"}},"spec":{"replicas":1,"template":{"spec":{"containers":[{"image":"ghcr.io/azylman/aerial-eri:abc123"}]}}},"status":{"observedGeneration":2,"replicas":1,"updatedReplicas":1,"availableReplicas":1}}]}`))
		case "/api/v1/configmaps":
			_, _ = w.Write([]byte(`{"items":[{"metadata":{"name":"app-cfg","namespace":"default","managedFields":[{"time":"2026-04-10T12:00:01Z"}]}}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	c := NewKubeClient(srv.Client(), srv.URL, "", "", "")

	refs, kerr := c.DiscoverRepoKustomizations(context.Background(), "azylman/aerial")
	require.Nil(t, kerr)
	require.Equal(t, []FluxKustomizationRef{{Namespace: "flux-system", Name: "aerial", Path: "./k8s"}}, refs)

	imgRefs, kerr := c.DiscoverImageKustomizations(context.Background(), []string{"aerial-eri"})
	require.Nil(t, kerr)
	require.Equal(t, []FluxKustomizationRef{{Namespace: "flux-system", Name: "aerial"}}, imgRefs)

	obs, kerr := c.GetKustomizationObservation(context.Background(), FluxKustomizationRef{Namespace: "flux-system", Name: "aerial"})
	require.Nil(t, kerr)
	require.Equal(t, "./k8s", obs.Ref.Path)
	require.Equal(t, "main@sha1:abc123", obs.LastAppliedRevision)

	workloads, kerr := c.ListKustomizationWorkloads(context.Background(), FluxKustomizationRef{Namespace: "flux-system", Name: "aerial"})
	require.Nil(t, kerr)
	require.Len(t, workloads, 1)
	require.Equal(t, "eri", workloads[0].Name)

	cms, kerr := c.ListKustomizationConfigMaps(context.Background(), FluxKustomizationRef{Namespace: "flux-system", Name: "aerial"})
	require.Nil(t, kerr)
	require.Len(t, cms, 1)
	require.Equal(t, "app-cfg", cms[0].Name)

	repo, kerr := c.ResolveFluxSourceRepo(context.Background(), prwire.FluxInvolvedObject{Kind: "Kustomization", Name: "aerial", Namespace: "flux-system"})
	require.Nil(t, kerr)
	require.Equal(t, "azylman/aerial", repo)
}

func TestGitRepoSlugAndKubeReadFallbacks(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "azylman/aerial", GitRepoSlug("https://github.com/azylman/aerial.git"))
	assert.Equal(t, "azylman/aerial", GitRepoSlug("git@github.com:azylman/aerial.git"))
	assert.Empty(t, GitRepoSlug("https://github.com"))

	// Unconfigured API server returns nil for discovery and error for observation
	empty := NewKubeClient(nil, "", "", "", "")
	refs, kerr := empty.DiscoverRepoKustomizations(context.Background(), "azylman/aerial")
	require.Nil(t, kerr)
	assert.Nil(t, refs)
	_, kerr = empty.GetKustomizationObservation(context.Background(), FluxKustomizationRef{Name: "aerial"})
	require.NotNil(t, kerr)
	_, kerr = empty.GetKustomizationObservation(context.Background(), FluxKustomizationRef{})
	require.NotNil(t, kerr)
	assert.Equal(t, http.StatusBadRequest, kerr.Status)

	// DiscoverImageKustomizations fallback to aerial-image-tags substituteFrom
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/apis/kustomize.toolkit.fluxcd.io/v1/namespaces/flux-system/kustomizations" {
			_, _ = w.Write([]byte(`{"items":[{"metadata":{"name":"apps","namespace":"flux-system"},"spec":{"postBuild":{"substituteFrom":[{"kind":"ConfigMap","name":"aerial-image-tags"}]}}}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	c := NewKubeClient(srv.Client(), srv.URL, "", "", "")
	got, kerr := c.DiscoverImageKustomizations(context.Background(), []string{"unseen-image"})
	require.Nil(t, kerr)
	assert.Equal(t, []FluxKustomizationRef{{Namespace: "flux-system", Name: "apps"}}, got)
}

func TestDecodeWorkloadImageRefsAndKustomizationReady(t *testing.T) {
	t.Parallel()
	body := []byte(`{"items":[{
		"metadata":{"labels":{"kustomize.toolkit.fluxcd.io/name":"aerial"}},
		"spec":{
			"template":{"spec":{"containers":[{"image":"ghcr.io/azylman/a:1"}],"initContainers":[{"image":"ghcr.io/azylman/b:1"}]}},
			"jobTemplate":{"spec":{"template":{"spec":{"containers":[{"image":"ghcr.io/azylman/c:1"}],"initContainers":[{"image":"ghcr.io/azylman/d:1"}]}}}},
			"compute":{"image":"ghcr.io/azylman/e:1"}
		}
	}]}`)
	refs, err := decodeWorkloadImageRefs(body)
	require.NoError(t, err)
	require.Len(t, refs, 1)
	assert.Len(t, refs[0].Images, 5)

	assert.True(t, KustomizationRequestHandled("raw-token", "raw-token"))
	assert.False(t, KustomizationRequestHandled("raw-token", "other"))
	ready, failed, reason := KustomizationReady(nil)
	assert.False(t, ready)
	assert.False(t, failed)
	assert.Empty(t, reason)
}

func TestDecodeWorkloadRolloutsConfigMapsEnvResources(t *testing.T) {
	t.Parallel()
	body := []byte(`{"items":[{
		"metadata":{"name":"eri","namespace":"default","generation":1},
		"spec":{
			"replicas":1,
			"template":{"spec":{
				"volumes":[{"configMap":{"name":"vol-cm"}}],
				"containers":[{
					"image":"ghcr.io/azylman/aerial-eri:sha1",
					"envFrom":[{"configMapRef":{"name":"envfrom-cm"}}],
					"env":[{"name":"FOO","value":"bar"},{"name":"FROM_CM","valueFrom":{"configMapKeyRef":{"name":"key-cm"}}}],
					"resources":{"limits":{"cpu":"2"},"requests":{"cpu":"1"}}
				}]
			}}
		},
		"status":{"observedGeneration":1,"replicas":1,"updatedReplicas":1,"availableReplicas":1}
	}]}`)
	workloads, err := decodeWorkloadRollouts("Deployment", body)
	require.NoError(t, err)
	require.Len(t, workloads, 1)
	assert.Equal(t, []string{"vol-cm", "envfrom-cm", "key-cm"}, workloads[0].ConfigMapRefs)
	assert.Equal(t, map[string]string{"FOO": "bar", "FROM_CM": ""}, workloads[0].Env)
	assert.Equal(t, map[string]string{"cpu": "2"}, workloads[0].Resources.Limits)
	assert.Equal(t, map[string]string{"cpu": "1"}, workloads[0].Resources.Requests)
}

func TestFilterKustomizationsByFiles(t *testing.T) {
	t.Parallel()
	k8sRef := FluxKustomizationRef{Namespace: "flux-system", Name: "aerial", Path: "./k8s"}
	prosperaRef := FluxKustomizationRef{Namespace: "flux-system", Name: "prospera", Path: "./k8s/addons/prospera/"}
	rootDotRef := FluxKustomizationRef{Namespace: "flux-system", Name: "root-dot", Path: "."}
	rootDotSlashRef := FluxKustomizationRef{Namespace: "flux-system", Name: "root-dot-slash", Path: "./"}
	rootEmptyRef := FluxKustomizationRef{Namespace: "flux-system", Name: "root-empty", Path: ""}

	tests := []struct {
		name  string
		refs  []FluxKustomizationRef
		files []string
		want  []FluxKustomizationRef
	}{
		{
			name:  "non-manifest files skip k8s kustomizations",
			refs:  []FluxKustomizationRef{k8sRef, prosperaRef},
			files: []string{"apps/desktop/src/main.ts", "README.md"},
			want:  nil,
		},
		{
			name:  "nested prospera path matches both parent k8s and prospera",
			refs:  []FluxKustomizationRef{k8sRef, prosperaRef},
			files: []string{"k8s/addons/prospera/deploy.yaml"},
			want:  []FluxKustomizationRef{k8sRef, prosperaRef},
		},
		{
			name:  "top-level k8s file matches only parent k8s",
			refs:  []FluxKustomizationRef{k8sRef, prosperaRef},
			files: []string{"./k8s/eri.yaml"},
			want:  []FluxKustomizationRef{k8sRef},
		},
		{
			name:  "prefix boundary does not match sibling directory",
			refs:  []FluxKustomizationRef{k8sRef},
			files: []string{"k8s-other/foo.yaml"},
			want:  nil,
		},
		{
			name:  "root paths match any non-empty changed files",
			refs:  []FluxKustomizationRef{rootDotRef, rootDotSlashRef, rootEmptyRef},
			files: []string{"apps/desktop/index.html"},
			want:  []FluxKustomizationRef{rootDotRef, rootDotSlashRef, rootEmptyRef},
		},
		{
			name:  "empty changed files matches nothing including root",
			refs:  []FluxKustomizationRef{rootEmptyRef, k8sRef},
			files: nil,
			want:  nil,
		},
		{
			name:  "whitespace-only changed files matches nothing",
			refs:  []FluxKustomizationRef{rootEmptyRef},
			files: []string{"   ", "/"},
			want:  nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := FilterKustomizationsByFiles(tc.refs, tc.files)
			assert.Equal(t, tc.want, got)
		})
	}
}
