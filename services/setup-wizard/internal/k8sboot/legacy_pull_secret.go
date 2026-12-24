package k8sboot

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/samber/oops"
)

const (
	legacyCompatLabelKey   = "aerial.io/legacy-compat"
	legacyCompatLabelValue = "true"
	emptyDockerConfigJSON  = `{"auths":{}}`
)

// EnsureLegacyImagePullSecretIfReferenced checks pods in namespace for any
// spec.imagePullSecrets reference to secretName. When no pod references it,
// it returns (false, nil) without creating a Secret. When referenced and the
// Secret is absent (or unreadable due to HTTP 403 on create-only RBAC roles),
// it creates an empty-auth kubernetes.io/dockerconfigjson Secret labeled
// aerial.io/legacy-compat=true without overwriting an existing Secret.
// HTTP 409 Conflict is treated as success and returns (true, nil).
func (c *Client) EnsureLegacyImagePullSecretIfReferenced(ctx context.Context, namespace, secretName string) (bool, error) {
	ns := strings.TrimSpace(namespace)
	name := strings.TrimSpace(secretName)
	if ns == "" || name == "" {
		return false, oops.In(errDomain).New("namespace and secretName are required")
	}

	podsPath := "/api/v1/namespaces/" + url.PathEscape(ns) + "/pods"
	body, found, err := c.getBody(ctx, podsPath, "application/json", 8<<20, false)
	if err != nil {
		return false, oops.In(errDomain).With("namespace", ns).With("secret_name", name).Wrapf(err, "list pods in %s", ns)
	}
	if !found {
		return false, nil
	}

	var list podListResponse
	if unmarshalErr := json.Unmarshal(body, &list); unmarshalErr != nil {
		return false, oops.In(errDomain).With("namespace", ns).With("secret_name", name).Wrapf(unmarshalErr, "decode pods in %s", ns)
	}
	if !podsReferenceImagePullSecret(list.Items, name) {
		return false, nil
	}

	secretsPath := "/api/v1/namespaces/" + url.PathEscape(ns) + "/secrets"
	secretPath := secretsPath + "/" + url.PathEscape(name)
	// Least-privilege setup-wizard Roles grant `create` on secrets without
	// `get` on arbitrary secret names, so treat 403 as unknown existence and
	// rely on create-only POST (which never overwrites existing secrets).
	_, exists, err := c.getOptional(ctx, secretPath)
	if err != nil && !isHTTPStatus(err, http.StatusForbidden) {
		return false, oops.In(errDomain).With("namespace", ns).With("secret_name", name).Wrapf(err, "inspect secret %s/%s", ns, name)
	}
	if exists {
		return false, nil
	}

	obj := secretManifest{
		APIVersion: "v1",
		Kind:       "Secret",
		Metadata: objectMeta{
			Name:      name,
			Namespace: ns,
			Labels: map[string]string{
				legacyCompatLabelKey: legacyCompatLabelValue,
			},
		},
		Type: "kubernetes.io/dockerconfigjson",
		Data: map[string]string{
			".dockerconfigjson": base64.StdEncoding.EncodeToString([]byte(emptyDockerConfigJSON)),
		},
	}
	payload, err := json.Marshal(obj)
	if err != nil {
		return false, oops.In(errDomain).With("namespace", ns).With("secret_name", name).Wrapf(err, "marshal legacy image pull secret")
	}

	status, err := c.doWrite(ctx, http.MethodPost, secretsPath, "application/json", payload)
	if err != nil {
		return false, oops.In(errDomain).With("namespace", ns).With("secret_name", name).Wrapf(err, "create legacy image pull secret %s/%s", ns, name)
	}
	if status == http.StatusOK || status == http.StatusCreated || status == http.StatusConflict {
		return true, nil
	}
	return false, oops.In(errDomain).With("namespace", ns).With("secret_name", name).With("status_code", status).Errorf("create legacy image pull secret %s/%s failed with status %d", ns, name, status)
}

func podsReferenceImagePullSecret(items []podItem, secretName string) bool {
	for _, pod := range items {
		for _, ref := range pod.Spec.ImagePullSecrets {
			if strings.TrimSpace(ref.Name) == secretName {
				return true
			}
		}
	}
	return false
}
