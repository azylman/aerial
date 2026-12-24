package k8sboot

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type legacyPullSecretCase struct {
	name           string
	namespace      string
	secretName     string
	podsStatus     int
	podsBody       string
	getStatus      int
	postStatus     int
	wantCreated    bool
	wantGetSecret  bool
	wantPostSecret bool
	wantErr        string
}

func runLegacyPullSecretCases(t *testing.T, cases []legacyPullSecretCase) {
	t.Helper()

	const (
		podsPath    = "/api/v1/namespaces/default/pods"
		secretsPath = "/api/v1/namespaces/default/secrets"
		secretPath  = "/api/v1/namespaces/default/secrets/ghcr-creds"
	)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var gotGetSecret, gotPostSecret bool
			var created secretManifest
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && r.URL.Path == podsPath:
					w.WriteHeader(tc.podsStatus)
					if tc.podsBody != "" {
						_, _ = w.Write([]byte(tc.podsBody))
					}
				case r.Method == http.MethodGet && r.URL.Path == secretPath:
					gotGetSecret = true
					w.WriteHeader(tc.getStatus)
					if tc.getStatus == http.StatusOK {
						_, _ = w.Write([]byte(`{"metadata":{"name":"ghcr-creds"}}`))
					}
				case r.Method == http.MethodPost && r.URL.Path == secretsPath:
					gotPostSecret = true
					assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
					assert.NoError(t, json.NewDecoder(r.Body).Decode(&created))
					w.WriteHeader(tc.postStatus)
				default:
					assert.Failf(t, "unexpected request", "method=%s path=%s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(srv.Close)

			c, err := NewClient(srv.URL, "k8s-tok-legacy-pull", srv.Client())
			require.NoError(t, err)

			gotCreated, err := c.EnsureLegacyImagePullSecretIfReferenced(t.Context(), tc.namespace, tc.secretName)
			assert.Equal(t, tc.wantGetSecret, gotGetSecret)
			assert.Equal(t, tc.wantPostSecret, gotPostSecret)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				assert.False(t, gotCreated)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantCreated, gotCreated)
			if tc.wantPostSecret {
				assert.Equal(t, "v1", created.APIVersion)
				assert.Equal(t, "Secret", created.Kind)
				assert.Equal(t, "ghcr-creds", created.Metadata.Name)
				assert.Equal(t, "default", created.Metadata.Namespace)
				assert.Equal(t, map[string]string{"aerial.io/legacy-compat": "true"}, created.Metadata.Labels)
				assert.Equal(t, "kubernetes.io/dockerconfigjson", created.Type)
				decoded, decErr := base64.StdEncoding.DecodeString(created.Data[".dockerconfigjson"])
				require.NoError(t, decErr)
				assert.JSONEq(t, `{"auths":{}}`, string(decoded))
			}
		})
	}
}

func TestEnsureLegacyImagePullSecretIfReferenced_Guards(t *testing.T) {
	t.Parallel()

	const (
		ns         = "default"
		secretName = "ghcr-creds"
		podWithRef = `{"items":[{"metadata":{"name":"eri-restate-legacy"},"spec":{"imagePullSecrets":[{"name":"ghcr-creds"}]}}]}`
		podNoRef   = `{"items":[{"metadata":{"name":"eri-restate-new"},"spec":{"imagePullSecrets":[{"name":"other-secret"}]}}]}`
	)

	runLegacyPullSecretCases(t, []legacyPullSecretCase{
		{
			name:       "empty namespace rejected",
			namespace:  " ",
			secretName: secretName,
			wantErr:    "namespace and secretName are required",
		},
		{
			name:       "empty secretName rejected",
			namespace:  ns,
			secretName: "",
			wantErr:    "namespace and secretName are required",
		},
		{
			name:       "pod list not found is no-op",
			namespace:  ns,
			secretName: secretName,
			podsStatus: http.StatusNotFound,
		},
		{
			name:       "pod list server error returns error",
			namespace:  ns,
			secretName: secretName,
			podsStatus: http.StatusInternalServerError,
			wantErr:    "list pods in default",
		},
		{
			name:       "pod list invalid json returns error",
			namespace:  ns,
			secretName: secretName,
			podsStatus: http.StatusOK,
			podsBody:   `{bad`,
			wantErr:    "decode pods in default",
		},
		{
			name:       "no pod references ghcr-creds is no-op",
			namespace:  ns,
			secretName: secretName,
			podsStatus: http.StatusOK,
			podsBody:   podNoRef,
		},
		{
			name:          "secret already exists is no-op",
			namespace:     ns,
			secretName:    secretName,
			podsStatus:    http.StatusOK,
			podsBody:      podWithRef,
			getStatus:     http.StatusOK,
			wantGetSecret: true,
		},
		{
			name:          "secret inspect error returns error",
			namespace:     ns,
			secretName:    secretName,
			podsStatus:    http.StatusOK,
			podsBody:      podWithRef,
			getStatus:     http.StatusInternalServerError,
			wantGetSecret: true,
			wantErr:       "inspect secret default/ghcr-creds",
		},
	})
}

func TestEnsureLegacyImagePullSecretIfReferenced_CreatePaths(t *testing.T) {
	t.Parallel()

	const (
		ns         = "default"
		secretName = "ghcr-creds"
		podWithRef = `{"items":[{"metadata":{"name":"eri-restate-legacy"},"spec":{"imagePullSecrets":[{"name":"ghcr-creds"}]}}]}`
	)

	runLegacyPullSecretCases(t, []legacyPullSecretCase{
		{
			name:           "pod references ghcr-creds and secret missing creates empty dockerconfigjson secret",
			namespace:      ns,
			secretName:     secretName,
			podsStatus:     http.StatusOK,
			podsBody:       podWithRef,
			getStatus:      http.StatusNotFound,
			postStatus:     http.StatusCreated,
			wantCreated:    true,
			wantGetSecret:  true,
			wantPostSecret: true,
		},
		{
			name:           "terminating pod referencing ghcr-creds still creates secret",
			namespace:      ns,
			secretName:     secretName,
			podsStatus:     http.StatusOK,
			podsBody:       `{"items":[{"metadata":{"name":"eri-restate-old","deletionTimestamp":"2026-12-24T00:00:00Z"},"spec":{"imagePullSecrets":[{"name":"ghcr-creds"}]}}]}`,
			getStatus:      http.StatusNotFound,
			postStatus:     http.StatusCreated,
			wantCreated:    true,
			wantGetSecret:  true,
			wantPostSecret: true,
		},
		{
			name:           "secret get 403 on create-only role proceeds to create-only POST",
			namespace:      ns,
			secretName:     secretName,
			podsStatus:     http.StatusOK,
			podsBody:       podWithRef,
			getStatus:      http.StatusForbidden,
			postStatus:     http.StatusCreated,
			wantCreated:    true,
			wantGetSecret:  true,
			wantPostSecret: true,
		},
		{
			name:           "409 already exists on create handled cleanly",
			namespace:      ns,
			secretName:     secretName,
			podsStatus:     http.StatusOK,
			podsBody:       podWithRef,
			getStatus:      http.StatusNotFound,
			postStatus:     http.StatusConflict,
			wantCreated:    true,
			wantGetSecret:  true,
			wantPostSecret: true,
		},
		{
			name:           "403 get followed by 409 already exists does not overwrite",
			namespace:      ns,
			secretName:     secretName,
			podsStatus:     http.StatusOK,
			podsBody:       podWithRef,
			getStatus:      http.StatusForbidden,
			postStatus:     http.StatusConflict,
			wantCreated:    true,
			wantGetSecret:  true,
			wantPostSecret: true,
		},
		{
			name:           "create failure returns error",
			namespace:      ns,
			secretName:     secretName,
			podsStatus:     http.StatusOK,
			podsBody:       podWithRef,
			getStatus:      http.StatusNotFound,
			postStatus:     http.StatusForbidden,
			wantGetSecret:  true,
			wantPostSecret: true,
			wantErr:        "status 403",
		},
	})
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

func TestEnsureLegacyImagePullSecretIfReferenced_CreateRequestError(t *testing.T) {
	t.Parallel()

	client := &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/api/v1/namespaces/default/pods":
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(bytes.NewBufferString(`{"items":[{"metadata":{"name":"eri-restate-old"},"spec":{"imagePullSecrets":[{"name":"ghcr-creds"}]}}]}`)),
					Header:     make(http.Header),
				}, nil
			case r.Method == http.MethodGet && r.URL.Path == "/api/v1/namespaces/default/secrets/ghcr-creds":
				return &http.Response{
					StatusCode: http.StatusNotFound,
					Body:       io.NopCloser(bytes.NewBuffer(nil)),
					Header:     make(http.Header),
				}, nil
			case r.Method == http.MethodPost && r.URL.Path == "/api/v1/namespaces/default/secrets":
				return nil, errors.New("connection reset by peer")
			default:
				return nil, errors.New("unexpected request")
			}
		}),
	}

	c, err := NewClient("https://kubernetes.default.svc", "k8s-tok-legacy-post-err", client)
	require.NoError(t, err)

	created, err := c.EnsureLegacyImagePullSecretIfReferenced(t.Context(), "default", "ghcr-creds")
	assert.False(t, created)
	require.ErrorContains(t, err, "create legacy image pull secret default/ghcr-creds")
}
