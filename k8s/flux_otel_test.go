package k8s_test

import (
	"net/url"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFluxOTelTracingProviderAlert(t *testing.T) {
	t.Parallel()

	type doc struct {
		Kind     string `yaml:"kind"`
		Metadata struct {
			Name        string            `yaml:"name"`
			Namespace   string            `yaml:"namespace"`
			Annotations map[string]string `yaml:"annotations"`
		} `yaml:"metadata"`
		Spec struct {
			Type        string `yaml:"type"`
			Address     string `yaml:"address"`
			ProviderRef struct {
				Name string `yaml:"name"`
			} `yaml:"providerRef"`
			EventSeverity string `yaml:"eventSeverity"`
			EventSources  []struct {
				Kind string `yaml:"kind"`
				Name string `yaml:"name"`
			} `yaml:"eventSources"`
		} `yaml:"spec"`
	}

	const prune = "kustomize.toolkit.fluxcd.io/prune"
	var provider, alert *doc
	var collectorSvc bool
	docs := decodeYAMLDocs[doc](t, "observability-and-mcp.yaml")
	for i := range docs {
		d := &docs[i]
		switch {
		case d.Kind == "Provider" && d.Metadata.Name == "otel-collector" && d.Metadata.Namespace == "flux-system":
			provider = d
		case d.Kind == "Alert" && d.Metadata.Name == "flux-otel-tracing" && d.Metadata.Namespace == "flux-system":
			alert = d
		case d.Kind == "Service" && d.Metadata.Name == "otel-collector" && d.Metadata.Namespace == "default":
			collectorSvc = true
		}
	}
	require.NotNil(t, provider, "Provider flux-system/otel-collector missing")
	require.NotNil(t, alert, "Alert flux-system/flux-otel-tracing missing")
	require.True(t, collectorSvc, "Service default/otel-collector missing")

	require.Equal(t, "otel", provider.Spec.Type)
	require.Equal(t, "disabled", provider.Metadata.Annotations[prune])
	require.Equal(t, "disabled", alert.Metadata.Annotations[prune])
	u, err := url.Parse(provider.Spec.Address)
	require.NoError(t, err)
	require.Equal(t, "otel-collector.default.svc.cluster.local", u.Hostname(), "Provider must target Service/otel-collector in namespace default")
	require.Equal(t, "4318", u.Port())
	require.Equal(t, "/v1/traces", u.Path)

	require.Equal(t, provider.Metadata.Name, alert.Spec.ProviderRef.Name)
	require.Equal(t, "info", alert.Spec.EventSeverity)
	kinds := map[string]bool{}
	for _, src := range alert.Spec.EventSources {
		require.Equal(t, "*", src.Name)
		kinds[src.Kind] = true
	}
	for _, k := range []string{"GitRepository", "OCIRepository", "Kustomization", "HelmRelease"} {
		require.True(t, kinds[k], "Alert eventSources missing %s", k)
	}
}
