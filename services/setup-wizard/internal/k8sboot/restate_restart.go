package k8sboot

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/samber/oops"
)

type restateRestartPatch struct {
	Spec struct {
		Template struct {
			Metadata struct {
				Annotations map[string]string `json:"annotations"`
			} `json:"metadata"`
		} `json:"template"`
	} `json:"spec"`
}

// ExternalSecretStatus captures the reconciliation state of an ExternalSecret.
type ExternalSecretStatus struct {
	Ready                 bool
	RefreshTime           time.Time
	SyncedResourceVersion string
}

type externalSecretResource struct {
	Status struct {
		Conditions            []statusCondition `json:"conditions"`
		RefreshTime           string            `json:"refreshTime"`
		SyncedResourceVersion string            `json:"syncedResourceVersion"`
	} `json:"status"`
}

// GetExternalSecretStatus reads status.conditions[Ready], status.refreshTime,
// and status.syncedResourceVersion for an ExternalSecret.
// Returns found=false when the ExternalSecret does not exist.
func (c *Client) GetExternalSecretStatus(ctx context.Context, namespace, name string) (ExternalSecretStatus, bool, error) {
	ns := strings.TrimSpace(namespace)
	secretName := strings.TrimSpace(name)
	if ns == "" || secretName == "" {
		return ExternalSecretStatus{}, false, oops.In(errDomain).New("namespace and name are required")
	}

	path := "/apis/external-secrets.io/v1/namespaces/" + url.PathEscape(ns) + "/externalsecrets/" + url.PathEscape(secretName)
	body, found, err := c.getOptional(ctx, path)
	if err != nil {
		return ExternalSecretStatus{}, false, oops.In(errDomain).With("path", path).Wrapf(err, "get externalsecret status")
	}
	if !found {
		return ExternalSecretStatus{}, false, nil
	}

	var es externalSecretResource
	if err := json.Unmarshal(body, &es); err != nil {
		return ExternalSecretStatus{}, false, oops.In(errDomain).With("path", path).Wrapf(err, "decode externalsecret status")
	}

	var refreshTime time.Time
	if raw := strings.TrimSpace(es.Status.RefreshTime); raw != "" {
		parsed, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return ExternalSecretStatus{}, false, oops.In(errDomain).With("path", path).Wrapf(err, "parse externalsecret refreshTime")
		}
		refreshTime = parsed
	}

	return ExternalSecretStatus{
		Ready:                 hasReadyCondition(es.Status.Conditions),
		RefreshTime:           refreshTime,
		SyncedResourceVersion: strings.TrimSpace(es.Status.SyncedResourceVersion),
	}, true, nil
}

// RestartRestateDeployment triggers a rolling revision update on a RestateDeployment
// by merge-patching spec.template.metadata.annotations["kubectl.kubernetes.io/restartedAt"].
func (c *Client) RestartRestateDeployment(ctx context.Context, namespace, name string) error {
	ns := strings.TrimSpace(namespace)
	rdName := strings.TrimSpace(name)
	if ns == "" || rdName == "" {
		return oops.In(errDomain).New("namespace and name are required")
	}

	path := "/apis/restate.dev/v1beta1/namespaces/" + url.PathEscape(ns) + "/restatedeployments/" + url.PathEscape(rdName)
	var patch restateRestartPatch
	patch.Spec.Template.Metadata.Annotations = map[string]string{
		"kubectl.kubernetes.io/restartedAt": time.Now().UTC().Format(time.RFC3339Nano),
	}
	payload, err := json.Marshal(patch)
	if err != nil {
		return oops.In(errDomain).With("path", path).Wrapf(err, "marshal restatedeployment restart patch")
	}

	status, err := c.doWrite(ctx, http.MethodPatch, path, "application/merge-patch+json", payload)
	if err != nil {
		return oops.In(errDomain).With("path", path).Wrapf(err, "patch restatedeployment")
	}
	if status < 200 || status >= 300 {
		return oops.In(errDomain).With("path", path).With("status_code", status).Errorf("patch restatedeployment %s failed with status %d", path, status)
	}
	return nil
}
