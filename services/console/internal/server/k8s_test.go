package server

import (
	"context"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/k8sauth"
)

type parseK8sClusterStateTestCase struct {
	name            string
	deploymentsJSON string
	podsJSON        string
	now             time.Time
	wantErr         string
	wantCount       int
	wantStatuses    map[string]string
	wantUptimes     map[string]int64
	wantCommits     map[string]string
	wantImages      map[string]string
}

// dep renders one Deployment whose status.replicas equals its desired replicas.
func dep(name string, replicas, ready, updated int) string {
	return fmt.Sprintf(`{"metadata":{"name":%q},"spec":{"replicas":%d},"status":{"replicas":%d,"readyReplicas":%d,"updatedReplicas":%d}}`, name, replicas, replicas, ready, updated)
}

// pod renders one Pod. label is "key=value" ("" for none); a non-empty waitingReason adds a
// waiting container status and a non-zero startedAt sets status.startTime.
func pod(name, label, phase, waitingReason string, startedAt time.Time) string {
	meta := fmt.Sprintf(`"name":%q`, name)
	if key, value, ok := strings.Cut(label, "="); ok {
		meta += fmt.Sprintf(`,"labels":{%q:%q}`, key, value)
	}
	status := fmt.Sprintf(`"phase":%q`, phase)
	if !startedAt.IsZero() {
		status += `,"startTime":"` + startedAt.Format(time.RFC3339) + `"`
	}
	if waitingReason != "" {
		status += fmt.Sprintf(`,"containerStatuses":[{"name":"main","ready":false,"state":{"waiting":{"reason":%q}}}]`, waitingReason)
	}
	return `{"metadata":{` + meta + `},"status":{` + status + `}}`
}

func deps(items ...string) string { return `{"items":[` + strings.Join(items, ",") + `]}` }

func pods(items ...string) string { return `{"items":[` + strings.Join(items, ",") + `]}` }

func TestParseK8sClusterState(t *testing.T) {
	refTime := time.Date(2026, 11, 6, 12, 0, 0, 0, time.UTC)
	tenSecAgo := refTime.Add(-10 * time.Second)
	twentySecAgo := refTime.Add(-20 * time.Second)
	const (
		sha    = "de22ef4a238e56b6f9fb67cb7eb676f39d6596c3"
		synImg = "ghcr.io/example/aerial-synapse:" + sha
		eriImg = "ghcr.io/example/aerial-eri:" + sha
	)
	var noTime time.Time

	tests := []parseK8sClusterStateTestCase{
		{name: "empty deployments data error", now: refTime, wantErr: "empty deployments data"},
		{name: "invalid deployments json error", deploymentsJSON: "{invalid-json", podsJSON: pods(), now: refTime, wantErr: "failed to parse k8s deployments"},
		{name: "invalid pods json error", deploymentsJSON: deps(dep("eri", 1, 1, 1)), podsJSON: "{invalid-pods-json", now: refTime, wantErr: "failed to parse k8s pods"},
		{
			name:            "healthy deployment uptime from pod start time over creation timestamp",
			deploymentsJSON: `{"items":[{"metadata":{"name":"eri","creationTimestamp":"` + twentySecAgo.Format(time.RFC3339) + `"},"spec":{"replicas":1},"status":{"replicas":1,"readyReplicas":1,"updatedReplicas":1}}]}`,
			podsJSON:        pods(pod("eri-7bfd-1234", "app.kubernetes.io/name=eri", "Running", "", tenSecAgo)),
			now:             refTime, wantCount: 1, wantStatuses: map[string]string{"eri": "healthy"}, wantUptimes: map[string]int64{"eri": 10},
		},
		{
			name:            "prefix matching disambiguation with overlapping hyphenated names",
			deploymentsJSON: deps(dep("victoriametrics", 1, 1, 1), dep("victoriametrics-mcp", 1, 1, 1)),
			podsJSON:        pods(pod("victoriametrics-mcp-7bfd-1234", "", "Running", "", tenSecAgo)),
			now:             refTime, wantCount: 2,
			wantStatuses: map[string]string{"victoriametrics": "healthy", "victoriametrics-mcp": "healthy"},
			wantUptimes:  map[string]int64{"victoriametrics": 0, "victoriametrics-mcp": 10},
		},
		{
			name: "starting deployment with pending pod", deploymentsJSON: deps(dep("haro", 1, 0, 0)), podsJSON: pods(pod("haro-xyz", "app=haro", "Pending", "", noTime)),
			now: refTime, wantCount: 1, wantStatuses: map[string]string{"haro": "starting"},
		},
		{
			name: "starting deployment readyReplicas less than replicas without crashloop", deploymentsJSON: deps(dep("coven", 2, 1, 1)),
			podsJSON: pods(pod("coven-abc", "", "Running", "", tenSecAgo)), now: refTime, wantCount: 1, wantStatuses: map[string]string{"coven": "starting"},
		},
		{
			name: "unhealthy container crashloop backoff", deploymentsJSON: deps(dep("vanadis", 1, 0, 0)),
			podsJSON: pods(pod("vanadis-crash", "aerial.service=vanadis", "Running", "CrashLoopBackOff", noTime)), now: refTime, wantCount: 1, wantStatuses: map[string]string{"vanadis": "unhealthy"},
		},
		{
			name: "unhealthy container image pull backoff", deploymentsJSON: deps(dep("synapse", 1, 0, 0)),
			podsJSON: pods(pod("synapse-pull", "app.kubernetes.io/name=synapse", "Waiting", "ImagePullBackOff", noTime)), now: refTime, wantCount: 1, wantStatuses: map[string]string{"synapse": "unhealthy"},
		},
		{
			name: "unhealthy container err image pull matched by pod name", deploymentsJSON: deps(dep("dashboard", 1, 0, 0)),
			podsJSON: pods(pod("dashboard", "", "Waiting", "ErrImagePull", noTime)), now: refTime, wantCount: 1, wantStatuses: map[string]string{"dashboard": "unhealthy"},
		},
		{
			name: "unhealthy initContainer crashloop backoff", deploymentsJSON: deps(dep("hangar", 1, 0, 0)),
			podsJSON: `{"items":[{"metadata":{"name":"hangar-init","labels":{"app.kubernetes.io/name":"hangar"}},"status":{"phase":"Pending","initContainerStatuses":[{"name":"git-sync","ready":false,"state":{"waiting":{"reason":"CrashLoopBackOff"}}}]}}]}`,
			now:      refTime, wantCount: 1, wantStatuses: map[string]string{"hangar": "unhealthy"},
		},
		{
			name: "healthy deployment ignores stale failed pod", deploymentsJSON: deps(dep("eri", 1, 1, 1)),
			podsJSON: pods(pod("eri-new", "app=eri", "Running", "", tenSecAgo), pod("eri-old", "app=eri", "Failed", "", twentySecAgo)),
			now:      refTime, wantCount: 1, wantStatuses: map[string]string{"eri": "healthy"}, wantUptimes: map[string]int64{"eri": 10},
		},
		{
			name: "healthy deployment ignores older succeeded pod", deploymentsJSON: deps(dep("eri", 1, 1, 1)),
			podsJSON: pods(pod("eri-job", "app=eri", "Succeeded", "", twentySecAgo), pod("eri-new", "app=eri", "Running", "", tenSecAgo)),
			now:      refTime, wantCount: 1, wantStatuses: map[string]string{"eri": "healthy"}, wantUptimes: map[string]int64{"eri": 10},
		},
		{
			name: "rolling deployment with pending pod and stale failed pod is starting", deploymentsJSON: deps(dep("eri", 1, 0, 0)),
			podsJSON: pods(pod("eri-new", "app=eri", "Pending", "", noTime), pod("eri-old", "app=eri", "Failed", "", twentySecAgo)),
			now:      refTime, wantCount: 1, wantStatuses: map[string]string{"eri": "starting"},
		},
		{
			name: "rolling deployment with running not-ready pod and stale failed pod is starting", deploymentsJSON: deps(dep("eri", 1, 0, 0)),
			podsJSON: pods(pod("eri-new", "app=eri", "Running", "", tenSecAgo), pod("eri-old", "app=eri", "Failed", "", twentySecAgo)),
			now:      refTime, wantCount: 1, wantStatuses: map[string]string{"eri": "starting"},
		},
		{
			name: "unhealthy pod phase failed", deploymentsJSON: deps(dep("coredns", 1, 0, 0)),
			podsJSON: pods(pod("coredns-fail", "app.kubernetes.io/name=coredns", "Failed", "", noTime)), now: refTime, wantCount: 1, wantStatuses: map[string]string{"coredns": "unhealthy"},
		},
		{name: "unhealthy deployment zero replicas", deploymentsJSON: deps(dep("stopped-svc", 0, 0, 0)), podsJSON: pods(), now: refTime, wantCount: 1, wantStatuses: map[string]string{"stopped-svc": "unhealthy"}},
		{
			name: "multiple deployments sorted alphabetically with uptime fallback",
			deploymentsJSON: deps(
				`{"metadata":{"name":"synapse","creationTimestamp":"`+tenSecAgo.Format(time.RFC3339)+`"},"spec":{"replicas":1},"status":{"replicas":1,"readyReplicas":1,"updatedReplicas":1}}`,
				`{"metadata":{"name":"coven","creationTimestamp":"`+twentySecAgo.Format(time.RFC3339)+`"},"spec":{"replicas":1},"status":{"replicas":1,"readyReplicas":1,"updatedReplicas":1}}`,
				dep("", 1, 1, 1), dep("eri", 1, 1, 1),
			),
			now:       noTime, // exercises the now.IsZero() fallback
			wantCount: 3, wantStatuses: map[string]string{"coven": "healthy", "eri": "healthy", "synapse": "healthy"},
		},
		{
			name:            "fills commit and image from container named like deployment",
			deploymentsJSON: `{"items":[{"metadata":{"name":"synapse","generation":3},"spec":{"replicas":1,"template":{"spec":{"containers":[{"name":"otel","image":"ghcr.io/example/aerial-eri:1111222233334444555566667777888899990000"},{"name":"synapse","image":"` + synImg + `"}]}}},"status":{"replicas":1,"readyReplicas":1,"updatedReplicas":1,"observedGeneration":3}}]}`,
			now:             refTime, wantCount: 1,
			wantStatuses: map[string]string{"synapse": "healthy"}, wantCommits: map[string]string{"synapse": sha}, wantImages: map[string]string{"synapse": synImg},
		},
		{
			name:            "sibling deployment picks first sha-tagged container",
			deploymentsJSON: `{"items":[{"metadata":{"name":"eri-agent-beta"},"spec":{"replicas":1,"template":{"spec":{"containers":[{"name":"git-sync","image":"registry.k8s.io/git-sync/git-sync:v4.4.0"},{"name":"eri","image":"` + eriImg + `"}]}}},"status":{"replicas":1,"readyReplicas":1,"updatedReplicas":1}}]}`,
			now:             refTime, wantCount: 1, wantCommits: map[string]string{"eri-agent-beta": sha}, wantImages: map[string]string{"eri-agent-beta": eriImg},
		},
		{
			name:            "non-sha tag keeps image without commit",
			deploymentsJSON: `{"items":[{"metadata":{"name":"grafana"},"spec":{"replicas":1,"template":{"spec":{"containers":[{"name":"grafana","image":"grafana/grafana:11.3.0"}]}}},"status":{"replicas":1,"readyReplicas":1,"updatedReplicas":1}}]}`,
			now:             refTime, wantCount: 1, wantCommits: map[string]string{"grafana": ""}, wantImages: map[string]string{"grafana": "grafana/grafana:11.3.0"},
		},
		{
			name:            "scaled to zero keeps status and drops commit",
			deploymentsJSON: `{"items":[{"metadata":{"name":"synapse"},"spec":{"replicas":0,"template":{"spec":{"containers":[{"name":"synapse","image":"` + synImg + `"}]}}},"status":{}}]}`,
			now:             refTime, wantCount: 1,
			wantStatuses: map[string]string{"synapse": "unhealthy"}, wantCommits: map[string]string{"synapse": ""}, wantImages: map[string]string{"synapse": synImg},
		},
		{name: "updated replicas below desired is starting", deploymentsJSON: deps(dep("synapse", 2, 2, 1)), now: refTime, wantCount: 1, wantStatuses: map[string]string{"synapse": "starting"}},
		{
			name:            "old replicaset pods still present is starting",
			deploymentsJSON: `{"items":[{"metadata":{"name":"synapse"},"spec":{"replicas":1},"status":{"replicas":2,"readyReplicas":1,"updatedReplicas":1}}]}`,
			now:             refTime, wantCount: 1, wantStatuses: map[string]string{"synapse": "starting"},
		},
		{
			name:            "unobserved generation is starting",
			deploymentsJSON: `{"items":[{"metadata":{"name":"synapse","generation":5},"spec":{"replicas":1},"status":{"replicas":1,"readyReplicas":1,"updatedReplicas":1,"observedGeneration":4}}]}`,
			now:             refTime, wantCount: 1, wantStatuses: map[string]string{"synapse": "starting"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			services, err := ParseK8sClusterState([]byte(tc.deploymentsJSON), []byte(tc.podsJSON), tc.now)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err, "unexpected error")
			assertParsedK8sServices(t, tc, services)
		})
	}
}

// assertParsedK8sServices checks count, name ordering and every per-service expectation map.
func assertParsedK8sServices(t *testing.T, tc parseK8sClusterStateTestCase, services []ServiceStatus) {
	t.Helper()
	require.Len(t, services, tc.wantCount)
	for i := 1; i < len(services); i++ {
		assert.GreaterOrEqual(t, services[i].Name, services[i-1].Name, "services not sorted alphabetically at index %d", i)
	}
	for _, svc := range services {
		if want, ok := tc.wantStatuses[svc.Name]; ok {
			assert.Equal(t, want, svc.Status, "service %q status", svc.Name)
		}
		if want, ok := tc.wantCommits[svc.Name]; ok {
			assert.Equal(t, want, svc.Commit, "service %q commit", svc.Name)
		}
		if want, ok := tc.wantImages[svc.Name]; ok {
			assert.Equal(t, want, svc.Image, "service %q image", svc.Name)
		}
		if want, ok := tc.wantUptimes[svc.Name]; ok {
			assert.Equal(t, want, svc.UptimeSeconds, "service %q uptime", svc.Name)
		}
	}
}

type fetchK8sClusterStateTestCase struct {
	name          string
	tokenPath     string
	caPath        string
	subpath       string
	overrideAddr  string
	wantAuth      string
	wantErr       bool
	wantErrSubstr string
	wantCount     int
	wantName      string
	wantStatus    string
}

func TestFetchK8sClusterState(t *testing.T) {
	origClient := k8sHTTPClient
	origTokenSource := k8sTokenSource
	origTokenPath := kubeTokenPath
	origCAPath := kubeCAPath
	t.Cleanup(func() {
		k8sHTTPClient = origClient
		k8sTokenSource = origTokenSource
		kubeTokenPath = origTokenPath
		kubeCAPath = origCAPath
		if k8sHTTPClient != nil {
			k8sHTTPClient.CloseIdleConnections()
		}
	})

	k8sAPI := newFakeK8sAPI(t)

	mockTLSServer := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/apis/apps/v1/namespaces/default/deployments":
			_, _ = w.Write([]byte(`{"items": [{"metadata": {"name": "eri-tls"}, "spec": {"replicas": 1}, "status": {"replicas": 1, "readyReplicas": 1, "updatedReplicas": 1}}]}`))
		case "/api/v1/namespaces/default/pods":
			_, _ = w.Write([]byte(`{"items": []}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockTLSServer.Close()

	tempDir := t.TempDir()
	tokenFile := filepath.Join(tempDir, "token")
	require.NoError(t, os.WriteFile(tokenFile, []byte("mock-k8s-bearer-token"), 0o600), "failed to write token file")

	caFile := writeTestCA(t, mockTLSServer)

	tests := []fetchK8sClusterStateTestCase{
		{
			name:       "success with bearer token",
			tokenPath:  tokenFile,
			subpath:    "/ok",
			wantAuth:   "Bearer mock-k8s-bearer-token",
			wantCount:  1,
			wantName:   "k8s-brain",
			wantStatus: "healthy",
		},
		{
			name:       "success without token file",
			tokenPath:  filepath.Join(tempDir, "nonexistent"),
			subpath:    "/ok",
			wantCount:  1,
			wantName:   "k8s-brain",
			wantStatus: "healthy",
		},
		{
			name:         "success with in-cluster ca certificate",
			tokenPath:    tokenFile,
			caPath:       caFile,
			overrideAddr: mockTLSServer.URL,
			wantCount:    1,
			wantName:     "eri-tls",
			wantStatus:   "healthy",
		},
		{name: "tls server without ca fails verification", tokenPath: tokenFile, overrideAddr: mockTLSServer.URL, wantErr: true, wantErrSubstr: "certificate"},
		{
			name:          "empty kube api server",
			overrideAddr:  "   ",
			wantErr:       true,
			wantErrSubstr: "empty kubernetes API server address",
		},
		{
			name:         "invalid url",
			overrideAddr: "http:// ",
			wantErr:      true,
		},
		{
			name:          "deployments http 500 error",
			subpath:       "/dep500",
			wantErr:       true,
			wantErrSubstr: "k8s deployments returned HTTP 500",
		},
		{
			name:          "pods http 500 error",
			subpath:       "/pod500",
			wantErr:       true,
			wantErrSubstr: "k8s pods returned HTTP 500",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runFetchK8sClusterStateCase(t, tc, tempDir, k8sAPI)
		})
	}
}

// fakeK8sAPI serves Deployment and Pod lists under per-scenario path prefixes:
// /ok (one healthy k8s-brain), /degraded (k8s-brain crash-looping), /dep500
// (deployments list fails) and /pod500 (pods list fails). It records the last
// non-empty Authorization header.
type fakeK8sAPI struct {
	*httptest.Server

	lastAuth atomic.Value
}

const (
	k8sDeploymentsPath = "/apis/apps/v1/namespaces/default/deployments"
	k8sPodsPath        = "/api/v1/namespaces/default/pods"
)

var fakeK8sRoutes = map[string]string{
	"/ok" + k8sDeploymentsPath:       deps(dep("k8s-brain", 1, 1, 1)),
	"/ok" + k8sPodsPath:              pods(pod("k8s-brain-pod", "app.kubernetes.io/name=k8s-brain", "Running", "", time.Time{})),
	"/degraded" + k8sDeploymentsPath: deps(dep("k8s-brain", 1, 0, 1)),
	"/degraded" + k8sPodsPath:        pods(pod("k8s-brain-pod", "app.kubernetes.io/name=k8s-brain", "Running", "CrashLoopBackOff", time.Time{})),
	"/pod500" + k8sDeploymentsPath:   deps(dep("k8s-brain", 1, 1, 1)),
}

func newFakeK8sAPI(t *testing.T) *fakeK8sAPI {
	t.Helper()
	f := &fakeK8sAPI{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if auth := r.Header.Get("Authorization"); auth != "" {
			f.lastAuth.Store(auth)
		}
		body, ok := fakeK8sRoutes[r.URL.Path]
		if !ok {
			http.Error(w, "k8s server error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(f.Close)
	return f
}

// writeTestCA writes srv's self-signed certificate as a PEM CA bundle and returns its path.
func writeTestCA(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ca.crt")
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	require.NoError(t, os.WriteFile(path, pemBytes, 0o600), "write CA")
	return path
}

func (c *k8sClusterStateCache) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.entries)
	clear(c.inFlight)
}

func runFetchK8sClusterStateCase(t *testing.T, tc fetchK8sClusterStateTestCase, tempDir string, k8sAPI *fakeK8sAPI) {
	t.Helper()
	k8sStateCache.reset()
	k8sAPI.lastAuth.Store("")
	if tc.tokenPath != "" {
		kubeTokenPath = tc.tokenPath
	} else {
		kubeTokenPath = filepath.Join(tempDir, "nonexistent")
	}
	k8sTokenSource = k8sauth.NewTokenSource(kubeTokenPath, nil)

	if tc.caPath != "" {
		kubeCAPath = tc.caPath
	} else {
		kubeCAPath = filepath.Join(tempDir, "nonexistent-ca")
	}
	k8sHTTPClient = buildK8sHTTPClient()
	t.Cleanup(k8sHTTPClient.CloseIdleConnections)

	addr := tc.overrideAddr
	if addr == "" {
		addr = k8sAPI.URL + tc.subpath
	}

	services, err := fetchK8sClusterState(context.Background(), addr)
	if tc.wantErr {
		require.Error(t, err)
		if tc.wantErrSubstr != "" {
			assert.ErrorContains(t, err, tc.wantErrSubstr)
		}
		return
	}
	require.NoError(t, err, "unexpected error")
	require.Len(t, services, tc.wantCount)
	if len(services) > 0 {
		assert.Equal(t, tc.wantName, services[0].Name, "unexpected service: %+v", services[0])
		assert.Equal(t, tc.wantStatus, services[0].Status, "unexpected service: %+v", services[0])
	}
	if tc.wantAuth != "" {
		val, _ := k8sAPI.lastAuth.Load().(string)
		assert.Equal(t, tc.wantAuth, val, "Authorization header")
	}
}

func useTestK8sClient(t *testing.T) {
	t.Helper()
	origClient := k8sHTTPClient
	origTokenSource := k8sTokenSource
	origTokenPath := kubeTokenPath
	origCAPath := kubeCAPath
	origCache := k8sStateCache
	t.Cleanup(func() {
		if k8sHTTPClient != nil {
			k8sHTTPClient.CloseIdleConnections()
		}
		k8sHTTPClient = origClient
		k8sTokenSource = origTokenSource
		kubeTokenPath = origTokenPath
		kubeCAPath = origCAPath
		k8sStateCache = origCache
		if k8sHTTPClient != nil {
			k8sHTTPClient.CloseIdleConnections()
		}
	})
	tempDir := t.TempDir()
	kubeTokenPath = filepath.Join(tempDir, "nonexistent")
	kubeCAPath = filepath.Join(tempDir, "nonexistent-ca")
	k8sTokenSource = k8sauth.NewTokenSource(kubeTokenPath, nil)
	k8sHTTPClient = buildK8sHTTPClient()
}

func TestFetchK8sClusterState_FetchesDeploymentsAndPodsConcurrently(t *testing.T) {
	useTestK8sClient(t)
	k8sStateCache = newK8sClusterStateCache(nil)

	depsEntered := make(chan struct{})
	podsEntered := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case k8sDeploymentsPath:
			close(depsEntered)
			select {
			case <-podsEntered:
			case <-r.Context().Done():
				http.Error(w, "timed out waiting for pods request", http.StatusGatewayTimeout)
				return
			}
			_, _ = w.Write([]byte(deps(dep("eri", 1, 1, 1))))
		case k8sPodsPath:
			close(podsEntered)
			select {
			case <-depsEntered:
			case <-r.Context().Done():
				http.Error(w, "timed out waiting for deployments request", http.StatusGatewayTimeout)
				return
			}
			_, _ = w.Write([]byte(pods(pod("eri-1", "app.kubernetes.io/name=eri", "Running", "", time.Time{}))))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	services, err := fetchK8sClusterState(ctx, srv.URL)
	require.NoError(t, err)
	require.Len(t, services, 1)
	assert.Equal(t, "eri", services[0].Name)
	assert.Equal(t, healthHealthy, services[0].Status)
}

func TestFetchK8sClusterState_CacheHitExpiryAndDefensiveCopy(t *testing.T) {
	useTestK8sClient(t)

	var clockMu sync.Mutex
	curNow := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	k8sStateCache = newK8sClusterStateCache(func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curNow
	})

	var depCalls, podCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case k8sDeploymentsPath:
			n := depCalls.Add(1)
			name := fmt.Sprintf("svc-%d", n)
			_, _ = w.Write([]byte(deps(dep(name, 1, 1, 1))))
		case k8sPodsPath:
			podCalls.Add(1)
			_, _ = w.Write([]byte(pods()))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	first, err := fetchK8sClusterState(context.Background(), srv.URL+"/")
	require.NoError(t, err)
	require.Len(t, first, 1)
	assert.Equal(t, "svc-1", first[0].Name)
	assert.Equal(t, int32(1), depCalls.Load())
	assert.Equal(t, int32(1), podCalls.Load())

	// Mutating the returned slice must not corrupt cached entries.
	first[0].Name = "mutated"

	clockMu.Lock()
	curNow = curNow.Add(defaultK8sCacheTTL - time.Millisecond)
	clockMu.Unlock()

	second, err := fetchK8sClusterState(context.Background(), srv.URL)
	require.NoError(t, err)
	require.Len(t, second, 1)
	assert.Equal(t, "svc-1", second[0].Name)
	assert.Equal(t, int32(1), depCalls.Load())
	assert.Equal(t, int32(1), podCalls.Load())

	// After TTL expires, cache refreshes from upstream.
	clockMu.Lock()
	curNow = curNow.Add(time.Millisecond)
	clockMu.Unlock()

	third, err := fetchK8sClusterState(context.Background(), srv.URL)
	require.NoError(t, err)
	require.Len(t, third, 1)
	assert.Equal(t, "svc-2", third[0].Name)
	assert.Equal(t, int32(2), depCalls.Load())
	assert.Equal(t, int32(2), podCalls.Load())
}

func TestFetchK8sClusterState_DoesNotCacheErrors(t *testing.T) {
	useTestK8sClient(t)
	k8sStateCache = newK8sClusterStateCache(nil)

	var depCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case k8sDeploymentsPath:
			if depCalls.Add(1) == 1 {
				http.Error(w, "temporary error", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(deps(dep("recovered", 1, 1, 1))))
		case k8sPodsPath:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(pods()))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	_, err := fetchK8sClusterState(context.Background(), srv.URL)
	require.ErrorContains(t, err, "k8s deployments returned HTTP 500")
	assert.Equal(t, int32(1), depCalls.Load())

	services, err := fetchK8sClusterState(context.Background(), srv.URL)
	require.NoError(t, err)
	require.Len(t, services, 1)
	assert.Equal(t, "recovered", services[0].Name)
	assert.Equal(t, int32(2), depCalls.Load())
}

func TestFetchK8sClusterState_CoalescesConcurrentRequests(t *testing.T) {
	useTestK8sClient(t)
	k8sStateCache = newK8sClusterStateCache(nil)

	var depCalls, podCalls atomic.Int32
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case k8sDeploymentsPath:
			depCalls.Add(1)
			select {
			case entered <- struct{}{}:
			default:
			}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			_, _ = w.Write([]byte(deps(dep("coalesced", 1, 1, 1))))
		case k8sPodsPath:
			podCalls.Add(1)
			_, _ = w.Write([]byte(pods()))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	type result struct {
		services []ServiceStatus
		err      error
	}
	resCh := make(chan result, 2)

	var wg sync.WaitGroup
	wg.Go(func() {
		svcs, err := fetchK8sClusterState(context.Background(), srv.URL)
		resCh <- result{services: svcs, err: err}
	})

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "leader fetch did not start")
	}

	wg.Go(func() {
		svcs, err := fetchK8sClusterState(context.Background(), srv.URL)
		resCh <- result{services: svcs, err: err}
	})

	close(release)
	wg.Wait()
	close(resCh)

	var results []result
	for res := range resCh {
		require.NoError(t, res.err)
		require.Len(t, res.services, 1)
		assert.Equal(t, "coalesced", res.services[0].Name)
		results = append(results, res)
	}
	require.Len(t, results, 2)
	results[0].services[0].Name = "mutated"
	assert.Equal(t, "coalesced", results[1].services[0].Name)
	assert.Equal(t, int32(1), depCalls.Load())
	assert.Equal(t, int32(1), podCalls.Load())
}

func TestK8sClusterStateCache_WaiterCancellationAndPanic(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		cache := newK8sClusterStateCache(nil)

		started := make(chan struct{})
		release := make(chan struct{})
		fetchErr := fmt.Errorf("upstream boom")

		leaderErrCh := make(chan error, 1)
		go func() {
			_, err := cache.getOrFetch(context.Background(), "https://k8s.test", func(context.Context) ([]ServiceStatus, error) {
				close(started)
				<-release
				return nil, fetchErr
			})
			leaderErrCh <- err
		}()
		<-started

		waiterCtx, cancelWaiter := context.WithCancel(context.Background())
		waiterErrCh := make(chan error, 1)
		go func() {
			_, err := cache.getOrFetch(waiterCtx, "https://k8s.test", func(context.Context) ([]ServiceStatus, error) {
				return nil, fmt.Errorf("should not execute")
			})
			waiterErrCh <- err
		}()
		synctest.Wait()

		cancelWaiter()
		require.ErrorIs(t, <-waiterErrCh, context.Canceled)

		close(release)
		require.ErrorIs(t, <-leaderErrCh, fetchErr)

		// Panic in fetch must unblock waiters and must not cache.
		panicStarted := make(chan struct{})
		panicRelease := make(chan struct{})
		panicDone := make(chan any, 1)
		go func() {
			defer func() { panicDone <- recover() }()
			if _, err := cache.getOrFetch(context.Background(), "https://k8s.panic", func(context.Context) ([]ServiceStatus, error) {
				close(panicStarted)
				<-panicRelease
				panic("boom")
			}); err != nil {
				panicDone <- err
			}
		}()
		<-panicStarted

		panicWaiterErrCh := make(chan error, 1)
		go func() {
			_, wErr := cache.getOrFetch(context.Background(), "https://k8s.panic", func(context.Context) ([]ServiceStatus, error) {
				return nil, fmt.Errorf("should not execute")
			})
			panicWaiterErrCh <- wErr
		}()
		synctest.Wait()

		close(panicRelease)
		require.Equal(t, "boom", <-panicDone)
		require.ErrorContains(t, <-panicWaiterErrCh, "k8s cluster state fetch aborted")

		// Next call after panic succeeds and is not poisoned by cache.
		svcs, err := cache.getOrFetch(context.Background(), "https://k8s.panic", func(context.Context) ([]ServiceStatus, error) {
			return []ServiceStatus{{Name: "ok", Status: healthHealthy}}, nil
		})
		require.NoError(t, err)
		require.Len(t, svcs, 1)
		assert.Equal(t, "ok", svcs[0].Name)
	})
}

func TestK8sClusterStateCache_WaiterReceivesLeaderResultAndError(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		cache := newK8sClusterStateCache(nil)

		// Error propagation to coalesced waiter.
		started := make(chan struct{})
		release := make(chan struct{})
		fetchErr := fmt.Errorf("shared upstream error")

		leaderErrCh := make(chan error, 1)
		go func() {
			_, err := cache.getOrFetch(context.Background(), "https://k8s.err", func(context.Context) ([]ServiceStatus, error) {
				close(started)
				<-release
				return nil, fetchErr
			})
			leaderErrCh <- err
		}()
		<-started

		waiterErrCh := make(chan error, 1)
		go func() {
			_, err := cache.getOrFetch(context.Background(), "https://k8s.err", func(context.Context) ([]ServiceStatus, error) {
				return nil, fmt.Errorf("should not execute")
			})
			waiterErrCh <- err
		}()
		synctest.Wait()

		close(release)
		require.ErrorIs(t, <-leaderErrCh, fetchErr)
		require.ErrorIs(t, <-waiterErrCh, fetchErr)

		// Success propagation with defensive copy to coalesced waiter.
		okStarted := make(chan struct{})
		okRelease := make(chan struct{})
		type res struct {
			svcs []ServiceStatus
			err  error
		}
		leaderResCh := make(chan res, 1)
		go func() {
			svcs, err := cache.getOrFetch(context.Background(), "https://k8s.ok", func(context.Context) ([]ServiceStatus, error) {
				close(okStarted)
				<-okRelease
				return []ServiceStatus{{Name: "shared", Status: healthHealthy}}, nil
			})
			leaderResCh <- res{svcs: svcs, err: err}
		}()
		<-okStarted

		waiterResCh := make(chan res, 1)
		go func() {
			svcs, err := cache.getOrFetch(context.Background(), "https://k8s.ok", func(context.Context) ([]ServiceStatus, error) {
				return nil, fmt.Errorf("should not execute")
			})
			waiterResCh <- res{svcs: svcs, err: err}
		}()
		synctest.Wait()

		close(okRelease)
		leaderRes := <-leaderResCh
		waiterRes := <-waiterResCh
		require.NoError(t, leaderRes.err)
		require.NoError(t, waiterRes.err)
		require.Len(t, leaderRes.svcs, 1)
		require.Len(t, waiterRes.svcs, 1)
		leaderRes.svcs[0].Name = "mutated"
		assert.Equal(t, "shared", waiterRes.svcs[0].Name)
	})
}

func TestK8sClusterStateCache_StartWarmer_Guards(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		cache := newK8sClusterStateCache(nil)
		var calls atomic.Int32
		noopFetch := func(context.Context) ([]ServiceStatus, error) {
			calls.Add(1)
			return nil, nil
		}

		canceledCtx, cancel := context.WithCancel(context.Background())
		cancel()

		tests := []struct {
			name   string
			ctx    context.Context
			server string
			fetch  bool
		}{
			{name: "empty server", ctx: context.Background(), server: "   ", fetch: true},
			{name: "nil fetch", ctx: context.Background(), server: "https://k8s.test", fetch: false},
			{name: "canceled context", ctx: canceledCtx, server: "https://k8s.test", fetch: true},
		}

		for _, tc := range tests {
			var fn func(context.Context) ([]ServiceStatus, error)
			if tc.fetch {
				fn = noopFetch
			}
			done := cache.StartWarmer(tc.ctx, tc.server, defaultK8sWarmInterval, fn)
			select {
			case <-done:
			default:
				require.FailNowf(t, "expected closed done channel", "case=%s", tc.name)
			}
		}
		assert.Equal(t, int32(0), calls.Load())
	})
}

func TestK8sClusterStateCache_StartWarmer_ImmediateRefreshErrorRetentionAndCancel(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		cache := newK8sClusterStateCache(time.Now)

		var calls atomic.Int32
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		done := cache.StartWarmer(ctx, " https://k8s.test/ ", 0, func(context.Context) ([]ServiceStatus, error) {
			n := calls.Add(1)
			switch n {
			case 1:
				return []ServiceStatus{{Name: "svc-1", Status: healthHealthy}}, nil
			case 2:
				return []ServiceStatus{{Name: "svc-2", Status: healthHealthy}}, nil
			case 3:
				return nil, fmt.Errorf("transient kube API failure")
			default:
				return []ServiceStatus{{Name: fmt.Sprintf("svc-%d", n), Status: healthHealthy}}, nil
			}
		})

		// Immediate initial warm completes before any interval elapses.
		synctest.Wait()
		require.Equal(t, int32(1), calls.Load())
		got, err := cache.getOrFetch(context.Background(), "https://k8s.test", func(context.Context) ([]ServiceStatus, error) {
			return nil, fmt.Errorf("unexpected uncached fetch after warm")
		})
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, "svc-1", got[0].Name)

		// Default warm interval (4s) refreshes before the 10s cache TTL expires.
		<-time.After(defaultK8sWarmInterval)
		synctest.Wait()
		require.Equal(t, int32(2), calls.Load())
		got, err = cache.getOrFetch(context.Background(), "https://k8s.test", func(context.Context) ([]ServiceStatus, error) {
			return nil, fmt.Errorf("unexpected uncached fetch after refresh")
		})
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, "svc-2", got[0].Name)

		// Failed warm tick keeps the previously cached good snapshot intact.
		<-time.After(defaultK8sWarmInterval)
		synctest.Wait()
		require.Equal(t, int32(3), calls.Load())
		got, err = cache.getOrFetch(context.Background(), "https://k8s.test", func(context.Context) ([]ServiceStatus, error) {
			return nil, fmt.Errorf("unexpected uncached fetch after failed warm")
		})
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, "svc-2", got[0].Name)

		// Next successful warm tick replaces the retained snapshot.
		<-time.After(defaultK8sWarmInterval)
		synctest.Wait()
		require.Equal(t, int32(4), calls.Load())
		got, err = cache.getOrFetch(context.Background(), "https://k8s.test", func(context.Context) ([]ServiceStatus, error) {
			return nil, fmt.Errorf("unexpected uncached fetch after recovery")
		})
		require.NoError(t, err)
		require.Len(t, got, 1)
		assert.Equal(t, "svc-4", got[0].Name)

		// Canceling context stops the warmer cleanly.
		cancel()
		synctest.Wait()
		select {
		case <-done:
		default:
			require.FailNow(t, "expected warmer done channel to close after cancel")
		}
	})
}

func TestK8sClusterStateCache_StartWarmer_CancelDuringInitialWarm(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		cache := newK8sClusterStateCache(time.Now)
		started := make(chan struct{})
		release := make(chan struct{})

		ctx, cancel := context.WithCancel(context.Background())
		done := cache.StartWarmer(ctx, "https://k8s.cancel", defaultK8sWarmInterval, func(fetchCtx context.Context) ([]ServiceStatus, error) {
			close(started)
			<-release
			return nil, fetchCtx.Err()
		})

		<-started
		cancel()
		close(release)
		synctest.Wait()

		select {
		case <-done:
		default:
			require.FailNow(t, "expected warmer to exit immediately after canceled initial warm")
		}
	})
}

func newCountingFakeK8sServer(t *testing.T, svcName string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var depCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case k8sDeploymentsPath:
			depCalls.Add(1)
			_, _ = w.Write([]byte(deps(dep(svcName, 1, 1, 1))))
		case k8sPodsPath:
			_, _ = w.Write([]byte(pods(pod(svcName+"-0", "app.kubernetes.io/name="+svcName, "Running", "", time.Time{}))))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &depCalls
}

func TestStartK8sStateWarmer_WarmsCacheAndStopsCleanly(t *testing.T) {
	useTestK8sClient(t)
	k8sStateCache = newK8sClusterStateCache(nil)

	srv, depCalls := newCountingFakeK8sServer(t, "warmed-svc")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	done := startK8sStateWarmer(ctx, srv.URL+"/", time.Hour)
	require.Eventually(t, func() bool {
		k8sStateCache.mu.Lock()
		_, ok := k8sStateCache.entries[srv.URL]
		k8sStateCache.mu.Unlock()
		return ok
	}, 2*time.Second, 5*time.Millisecond)

	svcs, err := fetchK8sClusterState(context.Background(), srv.URL)
	require.NoError(t, err)
	require.Len(t, svcs, 1)
	assert.Equal(t, "warmed-svc", svcs[0].Name)
	assert.Equal(t, int32(1), depCalls.Load())

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "startK8sStateWarmer did not exit on cancel")
	}
}
