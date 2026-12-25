package k8s_test

import (
	"net/url"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

type fluxOTelDoc struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
	} `yaml:"metadata"`
	Spec struct {
		Type        string `yaml:"type"`
		Address     string `yaml:"address"`
		ProviderRef struct {
			Name string `yaml:"name"`
		} `yaml:"providerRef"`
		EventSources []struct {
			Kind      string `yaml:"kind"`
			Name      string `yaml:"name"`
			Namespace string `yaml:"namespace"`
		} `yaml:"eventSources"`
		Ports []struct {
			Port int `yaml:"port"`
		} `yaml:"ports"`
	} `yaml:"spec"`
}

// TestFluxOTelTracingProviderAlert checks the Flux otel Provider resolves to a
// real Service port, the Alert resolves to the Provider, and every HelmRelease
// in the manifests is matched by an Alert event source on kind and namespace.
func TestFluxOTelTracingProviderAlert(t *testing.T) {
	t.Parallel()

	var provider, alert, svc *fluxOTelDoc
	docs := decodeYAMLDocs[fluxOTelDoc](t, "observability-and-mcp.yaml")
	for i := range docs {
		d := &docs[i]
		switch {
		case d.Kind == "Provider" && d.Metadata.Name == "otel-collector" && d.Metadata.Namespace == "flux-system":
			provider = d
		case d.Kind == "Alert" && d.Metadata.Name == "flux-otel-tracing" && d.Metadata.Namespace == "flux-system":
			alert = d
		case d.Kind == "Service" && d.Metadata.Name == "otel-collector" && d.Metadata.Namespace == "default":
			svc = d
		}
	}
	require.NotNil(t, provider, "Provider flux-system/otel-collector missing")
	require.NotNil(t, alert, "Alert flux-system/flux-otel-tracing missing")
	require.NotNil(t, svc, "Service default/otel-collector missing")

	require.Equal(t, "otel", provider.Spec.Type)
	require.Equal(t, provider.Metadata.Name, alert.Spec.ProviderRef.Name)
	u, err := url.Parse(provider.Spec.Address)
	require.NoError(t, err)
	require.Equal(t, "otel-collector.default.svc.cluster.local", u.Hostname())
	port, err := strconv.Atoi(u.Port())
	require.NoError(t, err, "Provider address must include a port")
	var exposed bool
	for _, p := range svc.Spec.Ports {
		exposed = exposed || p.Port == port
	}
	require.True(t, exposed, "Service default/otel-collector must expose port %d", port)

	requireHelmReleasesCovered(t, alert)
}

func requireHelmReleasesCovered(t *testing.T, alert *fluxOTelDoc) {
	t.Helper()
	k8sDir := resolveK8sFile(".")
	var files []string
	for _, pattern := range []string{"*.yaml", "operators/*.yaml", "operators/core/*.yaml", "addons/*/*.yaml"} {
		found, globErr := filepath.Glob(filepath.Join(k8sDir, pattern))
		require.NoError(t, globErr)
		files = append(files, found...)
	}
	var helmReleases int
	for _, f := range files {
		rel, relErr := filepath.Rel(k8sDir, f)
		require.NoError(t, relErr)
		for _, d := range decodeYAMLDocs[fluxOTelDoc](t, rel) {
			if d.Kind != "HelmRelease" {
				continue
			}
			helmReleases++
			var matched bool
			for _, src := range alert.Spec.EventSources {
				ns := src.Namespace
				if ns == "" {
					ns = alert.Metadata.Namespace
				}
				matched = matched || (src.Kind == "HelmRelease" && src.Name == "*" && ns == d.Metadata.Namespace)
			}
			require.True(t, matched, "HelmRelease %s/%s (%s) has no matching flux-otel-tracing event source", d.Metadata.Namespace, d.Metadata.Name, rel)
		}
	}
	require.Positive(t, helmReleases, "expected HelmReleases in k8s manifests")
}
