package k8sboot

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/sanitizer"
)

func TestWizardState_SkipsSanitizerForSystemUpdateKeys(t *testing.T) {
	t.Parallel()

	const (
		reqJSON       = `{"id":"upd-queue-unredacted-01","action":"update_all","status":"pending","request_secret_key":"upd-leaf-unredacted-02"}`
		hostSeenAtVal = "2026-12-21T16:43:36Z"
		otherVal      = "wizard-other-sensitive-val-99"
	)

	t.Run("GetWizardState skips sanitizer for system update keys only", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, http.MethodGet, r.Method)
			assert.Equal(t, "/api/v1/namespaces/default/secrets/setup-wizard-state", r.URL.Path)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{` +
				`"` + WizardStateSystemUpdateRequestKey + `":"` + base64.StdEncoding.EncodeToString([]byte(reqJSON)) + `",` +
				`"` + WizardStateSystemUpdateHostSeenAtKey + `":"` + base64.StdEncoding.EncodeToString([]byte(hostSeenAtVal)) + `",` +
				`"OTHER_STATE_KEY":"` + base64.StdEncoding.EncodeToString([]byte(otherVal)) + `"` +
				`}}`))
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "k8s-tok-upd-get", srv.Client())
		require.NoError(t, err)

		got, err := c.GetWizardState(t.Context())
		require.NoError(t, err)
		assert.Equal(t, reqJSON, got[WizardStateSystemUpdateRequestKey])
		assert.Equal(t, hostSeenAtVal, got[WizardStateSystemUpdateHostSeenAtKey])
		assert.Equal(t, otherVal, got["OTHER_STATE_KEY"])

		assert.Equal(t, "upd-leaf-unredacted-02", sanitizer.SanitizeString("upd-leaf-unredacted-02"))
		assert.Equal(t, hostSeenAtVal, sanitizer.SanitizeString(hostSeenAtVal))
		assert.Equal(t, "[REDACTED]", sanitizer.SanitizeString(otherVal))
	})

	t.Run("getDecodedSecret still registers same key names on non-wizard secrets", func(t *testing.T) {
		t.Parallel()
		const foreignSeenAt = "2027-01-02T03:04:05Z"
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "/api/v1/namespaces/default/secrets/aerial-bootstrap-secrets", r.URL.Path)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"data":{` +
				`"` + WizardStateSystemUpdateHostSeenAtKey + `":"` + base64.StdEncoding.EncodeToString([]byte(foreignSeenAt)) + `"` +
				`}}`))
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "k8s-tok-upd-foreign", srv.Client())
		require.NoError(t, err)

		got, err := c.GetBootstrapSecrets(t.Context())
		require.NoError(t, err)
		assert.Equal(t, foreignSeenAt, got[WizardStateSystemUpdateHostSeenAtKey])
		assert.Equal(t, "[REDACTED]", sanitizer.SanitizeString(foreignSeenAt))
	})

	t.Run("applySecretWithFluxMirror skips sanitizer for system update keys on setup-wizard-state", func(t *testing.T) {
		t.Parallel()
		const (
			applyReqJSON    = `{"id":"upd-apply-unredacted-03","action":"update_vm","status":"pending","token":"upd-apply-leaf-04"}`
			applyHostSeenAt = "2026-12-22T09:10:11Z"
			applyOtherVal   = "wizard-apply-sensitive-val-88"
		)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusCreated)
		}))
		t.Cleanup(srv.Close)

		c, err := NewClient(srv.URL, "k8s-tok-upd-apply", srv.Client())
		require.NoError(t, err)

		err = c.applySecretWithFluxMirror(t.Context(), wizardStateSecretName, "wizard state", map[string][]byte{
			WizardStateSystemUpdateRequestKey:    []byte(applyReqJSON),
			WizardStateSystemUpdateHostSeenAtKey: []byte(applyHostSeenAt),
			"SENSITIVE_TEST_KEY":                 []byte(applyOtherVal),
		}, true)
		require.NoError(t, err)

		assert.Equal(t, "upd-apply-leaf-04", sanitizer.SanitizeString("upd-apply-leaf-04"))
		assert.Equal(t, applyHostSeenAt, sanitizer.SanitizeString(applyHostSeenAt))
		assert.Equal(t, "[REDACTED]", sanitizer.SanitizeString(applyOtherVal))
	})
}
