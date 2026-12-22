package k8sboot

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInspectTailscaleFunnelHealth(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		podsStatus  int
		podsBody    string
		logStatus   int
		logBody     string
		prevStatus  int
		prevBody    string
		wantPresent bool
		wantCode    string
		wantMsgPart string
		wantStage   string
		wantErr     string
	}{
		{name: "no pods present", podsStatus: http.StatusOK, podsBody: `{"items":[]}`, wantPresent: false, wantStage: FunnelStageDeploying},
		{name: "pods endpoint 404 returns not present", podsStatus: http.StatusNotFound, wantPresent: false, wantStage: FunnelStageDeploying},
		{name: "malformed pod list json", podsStatus: http.StatusOK, podsBody: `{bad`, wantErr: "decode tailscale-funnel pod list"},
		{
			name:        "crashloopbackoff with empty message",
			podsStatus:  http.StatusOK,
			podsBody:    `{"items":[{"metadata":{"name":"ts-1","creationTimestamp":"invalid-ts"},"status":{"containerStatuses":[{"name":"tailscale","state":{"waiting":{"reason":"ImagePullBackOff"}}}]}}]}`,
			logStatus:   http.StatusNotFound,
			prevStatus:  http.StatusNotFound,
			wantPresent: true,
			wantCode:    FunnelErrorPodError,
			wantMsgPart: "ImagePullBackOff",
		},
		{
			name:        "terminated non-zero exit with empty reason and message",
			podsStatus:  http.StatusOK,
			podsBody:    `{"items":[{"metadata":{"name":"ts-1","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"containerStatuses":[{"name":"tailscale","state":{"terminated":{"exitCode":2}}}]}}]}`,
			logStatus:   http.StatusNotFound,
			prevStatus:  http.StatusNotFound,
			wantPresent: true,
			wantCode:    FunnelErrorPodError,
			wantMsgPart: "Error",
		},
		{
			name:        "healthy pod with clean logs ignores stale previous log",
			podsStatus:  http.StatusOK,
			podsBody:    `{"items":[{"metadata":{"name":"ts-1","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"containerStatuses":[{"name":"tailscale","restartCount":0}]}}]}`,
			logStatus:   http.StatusOK,
			logBody:     "tailscaled running normally",
			prevStatus:  http.StatusOK,
			prevBody:    "login failed: invalid key",
			wantPresent: true,
		},
		{
			name:        "picks newest pod and classifies invalid auth key",
			podsStatus:  http.StatusOK,
			podsBody:    `{"items":[{"metadata":{"name":"ts-old","creationTimestamp":"2026-01-01T00:00:00Z"}},{"metadata":{"name":"ts-new","creationTimestamp":"2026-01-02T00:00:00Z"}}]}`,
			logStatus:   http.StatusOK,
			logBody:     "login failed: api key does not exist",
			wantPresent: true,
			wantCode:    FunnelErrorInvalidAuthKey,
			wantMsgPart: "Reusable auth key",
		},
		{
			name:        "falls back to previous log for funnel not enabled",
			podsStatus:  http.StatusOK,
			podsBody:    `{"items":[{"metadata":{"name":"ts-1","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"containerStatuses":[{"name":"tailscale","restartCount":2}]}}]}`,
			logStatus:   http.StatusBadRequest,
			prevStatus:  http.StatusOK,
			prevBody:    "HTTPS is not enabled on tailnet",
			wantPresent: true,
			wantCode:    FunnelErrorFunnelNotEnabled,
			wantMsgPart: "MagicDNS",
		},
		{
			name:        "crashloopbackoff pod error when logs unclassified",
			podsStatus:  http.StatusOK,
			podsBody:    `{"items":[{"metadata":{"name":"ts-1","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"containerStatuses":[{"name":"tailscale","state":{"waiting":{"reason":"CrashLoopBackOff","message":"back-off 5m0s restarting failed container"}}}]}}]}`,
			logStatus:   http.StatusOK,
			logBody:     "starting...",
			prevStatus:  http.StatusNotFound,
			wantPresent: true,
			wantCode:    FunnelErrorPodError,
			wantMsgPart: "CrashLoopBackOff",
		},
		{
			name:        "terminated non-zero exit pod error",
			podsStatus:  http.StatusOK,
			podsBody:    `{"items":[{"metadata":{"name":"ts-1","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"containerStatuses":[{"name":"tailscale","state":{"terminated":{"exitCode":1,"reason":"Error","message":"exited"}}}]}}]}`,
			logStatus:   http.StatusOK,
			logBody:     "",
			prevStatus:  http.StatusNotFound,
			wantPresent: true,
			wantCode:    FunnelErrorPodError,
			wantMsgPart: "exited",
		},
		{
			name:       "k8s list pods forbidden",
			podsStatus: http.StatusForbidden,
			wantErr:    "list tailscale-funnel pods",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/namespaces/default/pods":
					assert.Equal(t, "app.kubernetes.io/name=tailscale-funnel", r.URL.Query().Get("labelSelector"))
					w.WriteHeader(tc.podsStatus)
					_, _ = w.Write([]byte(tc.podsBody))
				case "/api/v1/namespaces/default/pods/ts-1/log", "/api/v1/namespaces/default/pods/ts-new/log":
					if r.URL.Query().Get("previous") == "true" {
						w.WriteHeader(tc.prevStatus)
						_, _ = w.Write([]byte(tc.prevBody))
						return
					}
					w.WriteHeader(tc.logStatus)
					_, _ = w.Write([]byte(tc.logBody))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(srv.Close)

			c, err := NewClient(srv.URL, "k8s-tok-health", srv.Client())
			require.NoError(t, err)

			got, err := c.InspectTailscaleFunnelHealth(t.Context())
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantPresent, got.PodPresent)
			assert.Equal(t, tc.wantCode, got.ErrorCode)
			if tc.wantMsgPart != "" {
				assert.Contains(t, got.ErrorMessage, tc.wantMsgPart)
			}
			if tc.wantStage != "" {
				assert.Equal(t, tc.wantStage, got.Stage)
				assert.NotEmpty(t, got.StageMessage)
			}
		})
	}
}

func TestInspectTailscaleFunnelHealth_Stages(t *testing.T) {
	t.Parallel()

	encode := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	const runningPodBody = `{"items":[{"metadata":{"name":"ts-1","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"containerStatuses":[{"name":"tailscale","state":{"running":{"startedAt":"2026-01-01T00:00:01Z"}}}]}}]}`
	const waitingPodBody = `{"items":[{"metadata":{"name":"ts-1","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"containerStatuses":[{"name":"tailscale","state":{"waiting":{"reason":"ContainerCreating"}}}]}}]}`

	tests := []struct {
		name       string
		podBody    string
		secretBody string
		logBody    string
		wantStage  string
	}{
		{
			name:      "running pod provisioning tls cert reports provisioning_cert stage",
			logBody:   "Startup complete\nstarting SetDNS call for _acme-challenge.aerial.tail1234.ts.net",
			wantStage: FunnelStageProvisioningCert,
		},
		{
			name:      "running pod with cert ready reports online stage",
			logBody:   "health(warnable=tls-cert-pending): error: pending\nhealth(warnable=tls-cert-pending): ok",
			wantStage: FunnelStageOnline,
		},
		{
			name:       "running pod with noisy logs and crt in secret reports online stage",
			secretBody: `{"data":{"device_fqdn":"` + encode("aerial-edge.tail1234.ts.net") + `","aerial-edge.tail1234.ts.net.crt":"` + encode("CERTDATA") + `"}}`,
			logBody:    "proxy request handled\nmetrics scraped",
			wantStage:  FunnelStageOnline,
		},
		{
			name:       "running pod with noisy logs and https_endpoint in secret reports online stage",
			secretBody: `{"data":{"device_fqdn":"` + encode("aerial-edge.tail1234.ts.net") + `","https_endpoint":"` + encode("https://aerial-edge.tail1234.ts.net") + `"}}`,
			logBody:    "proxy request handled\nmetrics scraped",
			wantStage:  FunnelStageOnline,
		},
		{
			name:       "running pod with noisy logs and only device_fqdn reports joining stage",
			secretBody: `{"data":{"device_fqdn":"` + encode("aerial-edge.tail1234.ts.net") + `"}}`,
			logBody:    "proxy request handled\nmetrics scraped",
			wantStage:  FunnelStageJoining,
		},
		{
			name:       "waiting container with cert in secret reports starting stage",
			podBody:    waitingPodBody,
			secretBody: `{"data":{"device_fqdn":"` + encode("aerial-edge.tail1234.ts.net") + `","aerial-edge.tail1234.ts.net.crt":"` + encode("CERTDATA") + `"}}`,
			logBody:    "",
			wantStage:  FunnelStageStarting,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			podBody := tc.podBody
			if podBody == "" {
				podBody = runningPodBody
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/namespaces/default/pods":
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(podBody))
				case "/api/v1/namespaces/default/secrets/tailscale-funnel-state":
					if tc.secretBody == "" {
						w.WriteHeader(http.StatusNotFound)
						return
					}
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(tc.secretBody))
				case "/api/v1/namespaces/default/pods/ts-1/log":
					assert.Contains(t, r.Header.Get("Accept"), "application/json")
					assert.NotEqual(t, "text/plain", r.Header.Get("Accept"))
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(tc.logBody))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(srv.Close)

			c, err := NewClient(srv.URL, "k8s-tok-stage", srv.Client())
			require.NoError(t, err)

			got, err := c.InspectTailscaleFunnelHealth(t.Context())
			require.NoError(t, err)
			assert.True(t, got.PodPresent)
			assert.Empty(t, got.ErrorCode)
			assert.Equal(t, tc.wantStage, got.Stage)
			assert.NotEmpty(t, got.StageMessage)
		})
	}
}

func TestInspectTailscaleFunnelHealth_DeviceID(t *testing.T) {
	t.Parallel()

	encode := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

	tests := []struct {
		name         string
		secretBody   string
		wantDeviceID string
	}{
		{
			name:         "extracts valid device_id from state secret",
			secretBody:   `{"data":{"device_id":"` + encode("nJDwxT9uQP11CNTRL") + `","device_fqdn":"` + encode("aerial-edge.tail1234.ts.net.") + `"}}`,
			wantDeviceID: "nJDwxT9uQP11CNTRL",
		},
		{
			name:         "ignores invalid device_id with unsafe characters",
			secretBody:   `{"data":{"device_id":"` + encode("../bad?x=1") + `"}}`,
			wantDeviceID: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/namespaces/default/pods":
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(`{"items":[{"metadata":{"name":"ts-1","creationTimestamp":"2026-01-01T00:00:00Z"}}]}`))
				case "/api/v1/namespaces/default/secrets/tailscale-funnel-state":
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(tc.secretBody))
				case "/api/v1/namespaces/default/pods/ts-1/log":
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte("tailscaled running normally"))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(srv.Close)

			c, err := NewClient(srv.URL, "k8s-tok-id", srv.Client())
			require.NoError(t, err)

			got, err := c.InspectTailscaleFunnelHealth(t.Context())
			require.NoError(t, err)
			assert.True(t, got.PodPresent)
			assert.Equal(t, tc.wantDeviceID, got.DeviceID)
		})
	}
}

func TestInspectTailscaleFunnelHealth_TerminatingPods(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		podsBody    string
		logBody     string
		wantPresent bool
		wantStage   string
	}{
		{
			name:        "only terminating pod during rollout returns deploying instead of pod error",
			podsBody:    `{"items":[{"metadata":{"name":"ts-1","creationTimestamp":"2026-01-01T00:00:00Z","deletionTimestamp":"2026-01-01T00:00:05Z"},"status":{"containerStatuses":[{"name":"tailscale","state":{"terminated":{"exitCode":1,"reason":"Error"}}}]}}]}`,
			wantPresent: false,
			wantStage:   FunnelStageDeploying,
		},
		{
			name:        "terminating pod ignored when active replacement pod exists",
			podsBody:    `{"items":[{"metadata":{"name":"ts-old","creationTimestamp":"2026-01-02T00:00:00Z","deletionTimestamp":"2026-01-02T00:00:05Z"},"status":{"containerStatuses":[{"name":"tailscale","state":{"terminated":{"exitCode":1,"reason":"Error"}}}]}},{"metadata":{"name":"ts-new","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"containerStatuses":[{"name":"tailscale","state":{"running":{"startedAt":"2026-01-01T00:00:01Z"}}}]}}]}`,
			logBody:     "Startup complete",
			wantPresent: true,
			wantStage:   FunnelStageOnline,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/namespaces/default/pods":
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(tc.podsBody))
				case "/api/v1/namespaces/default/pods/ts-new/log":
					w.WriteHeader(http.StatusOK)
					_, _ = w.Write([]byte(tc.logBody))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(srv.Close)

			c, err := NewClient(srv.URL, "k8s-tok-term", srv.Client())
			require.NoError(t, err)

			got, err := c.InspectTailscaleFunnelHealth(t.Context())
			require.NoError(t, err)
			assert.Equal(t, tc.wantPresent, got.PodPresent)
			assert.Empty(t, got.ErrorCode)
			assert.Equal(t, tc.wantStage, got.Stage)
			assert.NotEmpty(t, got.StageMessage)
		})
	}
}

func TestClassifyTailscaleFunnelLogForFQDN(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		logText     string
		currentFQDN string
		wantCode    string
	}{
		{
			name:        "ignores stale funnel error referencing previous hostname",
			logText:     `2026/12/22 06:45:29 cert("aerial-edge-18.tail59c9bb.ts.net"): acme: using dns-01: Funnel is not enabled for aerial-edge-18.tail59c9bb.ts.net:443`,
			currentFQDN: "aerial-e2e-r3.tail59c9bb.ts.net",
			wantCode:    "",
		},
		{
			name:        "reports funnel error referencing current hostname",
			logText:     `2026/12/22 06:45:29 cert("aerial-e2e-r3.tail59c9bb.ts.net"): acme: using dns-01: Funnel is not enabled for aerial-e2e-r3.tail59c9bb.ts.net:443`,
			currentFQDN: "aerial-e2e-r3.tail59c9bb.ts.net.",
			wantCode:    FunnelErrorFunnelNotEnabled,
		},
		{
			name:        "reports funnel error when current hostname appears after stale line",
			logText:     "cert(\"old.tail59c9bb.ts.net\"): Funnel is not enabled for old.tail59c9bb.ts.net:443\ncert(\"new.tail59c9bb.ts.net\"): Funnel is not enabled for new.tail59c9bb.ts.net:443",
			currentFQDN: "new.tail59c9bb.ts.net",
			wantCode:    FunnelErrorFunnelNotEnabled,
		},
		{
			name:        "reports generic tailnet funnel error without hostname",
			logText:     "HTTPS is not enabled on tailnet",
			currentFQDN: "aerial-e2e-r3.tail59c9bb.ts.net",
			wantCode:    FunnelErrorFunnelNotEnabled,
		},
		{
			name:        "reports invalid auth key regardless of hostname",
			logText:     "aerial-edge-18.tail59c9bb.ts.net login failed: invalid key",
			currentFQDN: "aerial-e2e-r3.tail59c9bb.ts.net",
			wantCode:    FunnelErrorInvalidAuthKey,
		},
		{
			name:        "reports funnel error when current hostname unknown",
			logText:     `cert("aerial-edge-18.tail59c9bb.ts.net"): Funnel is not enabled for aerial-edge-18.tail59c9bb.ts.net:443`,
			currentFQDN: "",
			wantCode:    FunnelErrorFunnelNotEnabled,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			code, msg := classifyTailscaleFunnelLogForFQDN(tc.logText, tc.currentFQDN)
			assert.Equal(t, tc.wantCode, code)
			if tc.wantCode == "" {
				assert.Empty(t, msg)
			} else {
				assert.NotEmpty(t, msg)
			}
		})
	}
}

func TestInspectTailscaleFunnelHealth_IgnoresStaleHostnameError(t *testing.T) {
	t.Parallel()

	encode := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	secretBody := `{"data":{"device_fqdn":"` + encode("aerial-e2e-r3.tail59c9bb.ts.net.") + `","aerial-e2e-r3.tail59c9bb.ts.net.crt":"` + encode("CERTDATA") + `"}}`
	podBody := `{"items":[{"metadata":{"name":"ts-1","creationTimestamp":"2026-01-01T00:00:00Z"},"status":{"containerStatuses":[{"name":"tailscale","state":{"running":{"startedAt":"2026-01-01T00:00:01Z"}}}]}}]}`
	logBody := `2026/12/22 06:45:29 cert("aerial-edge-18.tail59c9bb.ts.net"): acme: using dns-01: Funnel is not enabled for aerial-edge-18.tail59c9bb.ts.net:443`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/namespaces/default/pods":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(podBody))
		case "/api/v1/namespaces/default/secrets/tailscale-funnel-state":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(secretBody))
		case "/api/v1/namespaces/default/pods/ts-1/log":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(logBody))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	c, err := NewClient(srv.URL, "k8s-tok-stale-fqdn", srv.Client())
	require.NoError(t, err)

	got, err := c.InspectTailscaleFunnelHealth(t.Context())
	require.NoError(t, err)
	assert.True(t, got.PodPresent)
	assert.Empty(t, got.ErrorCode)
	assert.Equal(t, FunnelStageOnline, got.Stage)
}
