package k8sauth

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestWriteError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantBody   string
	}{
		{name: "validation error is 400", err: &ValidationError{Message: "bad target"}, wantStatus: http.StatusBadRequest, wantBody: "{\"error\":\"bad target\"}\n"},
		{name: "unauthorized error is 401", err: &UnauthorizedError{Message: "no token"}, wantStatus: http.StatusUnauthorized, wantBody: "{\"error\":\"no token\"}\n"},
		{name: "forbidden error is 403", err: &ForbiddenError{Message: "denied"}, wantStatus: http.StatusForbidden, wantBody: "{\"error\":\"denied\"}\n"},
		{name: "wrapped forbidden error is 403", err: fmt.Errorf("authorize: %w", &ForbiddenError{Message: "denied"}), wantStatus: http.StatusForbidden, wantBody: "{\"error\":\"authorize: denied\"}\n"},
		{name: "plain error is 500 with generic body", err: errors.New("token review: connection refused"), wantStatus: http.StatusInternalServerError, wantBody: "{\"error\":\"internal error\"}\n"},
		{name: "wrapped plain error is 500 with generic body", err: fmt.Errorf("authorize: %w", errors.New("boom")), wantStatus: http.StatusInternalServerError, wantBody: "{\"error\":\"internal error\"}\n"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := httptest.NewRecorder()
			WriteError(rec, tc.err)
			assert.Equal(t, tc.wantStatus, rec.Code, "status")
			assert.Equal(t, "application/json", rec.Header().Get("Content-Type"), "Content-Type")
			assert.Equal(t, tc.wantBody, rec.Body.String(), "body")
		})
	}
}

func TestApplyEnvOverride(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		env         string
		start       bool
		wantEnabled bool
		wantErr     bool
	}{
		{name: "empty leaves enabled config alone", env: "", start: true, wantEnabled: true},
		{name: "blank leaves disabled config alone", env: "  ", start: false, wantEnabled: false},
		{name: "true enables", env: "true", start: false, wantEnabled: true},
		{name: "FALSE disables", env: "FALSE", start: true, wantEnabled: false},
		{name: "bad value errors and keeps config", env: "maybe", start: true, wantEnabled: true, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := Config{Enabled: tc.start}
			getenv := func(key string) string {
				if key == "K8S_AUTH_ENABLED" {
					return tc.env
				}
				return ""
			}
			err := ApplyEnvOverride(&cfg, getenv)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tc.wantEnabled, cfg.Enabled, "Enabled")
		})
	}
}

func writeTestCA(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	require.NoError(t, os.WriteFile(path, data, 0o600), "write %s", path)
	return path
}

func TestLoadCAPool(t *testing.T) {
	t.Parallel()

	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(srv.Close)
	validPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	dir := t.TempDir()

	tests := []struct {
		name       string
		path       string
		wantPool   bool
		wantTrusts bool
	}{
		{name: "empty path", path: ""},
		{name: "missing file", path: filepath.Join(dir, "missing.crt")},
		{name: "empty file", path: writeTestCA(t, dir, "empty.crt", nil)},
		{name: "garbage file", path: writeTestCA(t, dir, "garbage.crt", []byte("not pem"))},
		{name: "valid pem", path: writeTestCA(t, dir, "valid.crt", validPEM), wantPool: true, wantTrusts: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pool := LoadCAPool(tc.path)
			require.Equal(t, tc.wantPool, pool != nil, "pool non-nil")
			if pool == nil {
				return
			}
			_, err := srv.Certificate().Verify(x509.VerifyOptions{Roots: pool})
			if tc.wantTrusts {
				assert.NoError(t, err, "verify")
			} else {
				assert.Error(t, err, "verify")
			}
		})
	}
}

func TestDefaultK8sHTTPClient(t *testing.T) {
	t.Parallel()

	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(srv.Close)
	validPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	validDir := t.TempDir()
	writeTestCA(t, validDir, "ca.crt", validPEM)
	garbageDir := t.TempDir()
	writeTestCA(t, garbageDir, "ca.crt", []byte("not pem"))

	tests := []struct {
		name        string
		apiServer   string
		tokenPath   string
		wantRootCAs bool
		wantNilTr   bool
	}{
		{name: "http server uses default transport", apiServer: "http://kube.test", tokenPath: filepath.Join(validDir, "token"), wantNilTr: true},
		{name: "token dir ca.crt is trusted", apiServer: "https://kubernetes.default.svc", tokenPath: filepath.Join(validDir, "token"), wantRootCAs: true},
		{name: "garbage token dir ca.crt leaves default roots", apiServer: "https://kubernetes.default.svc", tokenPath: filepath.Join(garbageDir, "token")},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client := defaultK8sHTTPClient(tc.apiServer, tc.tokenPath)
			assert.Equal(t, 10*time.Second, client.Timeout, "Timeout")
			if tc.wantNilTr {
				assert.Nil(t, client.Transport, "expected nil transport for http")
				return
			}
			transport, ok := client.Transport.(*http.Transport)
			require.True(t, ok, "transport type = %T", client.Transport)
			gotRootCAs := transport.TLSClientConfig != nil && transport.TLSClientConfig.RootCAs != nil
			require.Equal(t, tc.wantRootCAs, gotRootCAs, "RootCAs set")
			if !tc.wantRootCAs {
				return
			}
			_, err := srv.Certificate().Verify(x509.VerifyOptions{Roots: transport.TLSClientConfig.RootCAs})
			assert.NoError(t, err, "cluster CA not trusted")
		})
	}
}
