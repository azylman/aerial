package k8s_test

import (
	"maps"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func testHindsightHelmReleaseAndNetpols(t *testing.T) {
	t.Parallel()
	t.Run("helmrelease_values_from", testHindsightHelmReleaseValuesFrom)
	t.Run("values_base_watch_label", testHindsightValuesBaseWatchLabel)
	t.Run("hindsight_netpol_ingress", testHindsightNetpolIngress)
}

func testHindsightHelmReleaseValuesFrom(t *testing.T) {
	t.Parallel()
	type helmReleaseDoc struct {
		Kind     string `yaml:"kind"`
		Metadata struct {
			Name      string `yaml:"name"`
			Namespace string `yaml:"namespace"`
		} `yaml:"metadata"`
		Spec map[string]any `yaml:"spec"`
	}
	type valuesFromRef struct {
		Kind      string `yaml:"kind"`
		Name      string `yaml:"name"`
		ValuesKey string `yaml:"valuesKey"`
		Optional  bool   `yaml:"optional"`
	}

	var found bool
	for _, doc := range decodeYAMLDocs[helmReleaseDoc](t, "hindsight.yaml") {
		if doc.Kind != "HelmRelease" || doc.Metadata.Name != "hindsight" {
			continue
		}
		found = true
		require.Equal(t, "default", doc.Metadata.Namespace)
		_, hasInlineValues := doc.Spec["values"]
		require.False(t, hasInlineValues, "HelmRelease/hindsight must omit inline spec.values so valuesFrom layering takes effect")

		rawValuesFrom, err := yaml.Marshal(doc.Spec["valuesFrom"])
		require.NoError(t, err, "marshal HelmRelease/hindsight spec.valuesFrom")
		var refs []valuesFromRef
		require.NoError(t, yaml.Unmarshal(rawValuesFrom, &refs), "unmarshal HelmRelease/hindsight spec.valuesFrom")
		require.Equal(t, []valuesFromRef{
			{Kind: "ConfigMap", Name: "hindsight-values-base", ValuesKey: "values.yaml", Optional: false},
			{Kind: "ConfigMap", Name: "hindsight-values-override", ValuesKey: "values.yaml", Optional: true},
		}, refs, "HelmRelease/hindsight valuesFrom order and optionality")
	}
	require.True(t, found, "HelmRelease/hindsight not found in k8s/hindsight.yaml")
}

func testHindsightValuesBaseWatchLabel(t *testing.T) {
	t.Parallel()
	type cmDoc struct {
		Kind     string `yaml:"kind"`
		Metadata struct {
			Name   string            `yaml:"name"`
			Labels map[string]string `yaml:"labels"`
		} `yaml:"metadata"`
	}
	var found bool
	for _, doc := range decodeYAMLDocs[cmDoc](t, "hindsight.yaml") {
		if doc.Kind != "ConfigMap" || doc.Metadata.Name != "hindsight-values-base" {
			continue
		}
		found = true
		require.Equal(t, "Enabled", doc.Metadata.Labels["reconcile.fluxcd.io/watch"])
	}
	require.True(t, found, "ConfigMap/hindsight-values-base not found")
}

func testHindsightNetpolIngress(t *testing.T) {
	t.Parallel()
	type netpolIngressRule struct {
		From []struct {
			PodSelector struct {
				MatchLabels map[string]string `yaml:"matchLabels"`
			} `yaml:"podSelector"`
		} `yaml:"from"`
		Ports []struct {
			Port     int    `yaml:"port"`
			Protocol string `yaml:"protocol"`
		} `yaml:"ports"`
	}
	type netpolDoc struct {
		Kind     string `yaml:"kind"`
		Metadata struct {
			Name string `yaml:"name"`
		} `yaml:"metadata"`
		Spec struct {
			Ingress []netpolIngressRule `yaml:"ingress"`
		} `yaml:"spec"`
	}

	wantLabels := map[string]string{
		"app.kubernetes.io/name":      "hindsight",
		"app.kubernetes.io/instance":  "hindsight",
		"app.kubernetes.io/component": "api",
	}
	found := map[string]bool{}
	for _, doc := range decodeYAMLDocs[netpolDoc](t, "gateways-and-networkpolicies.yaml") {
		if doc.Kind != "NetworkPolicy" {
			continue
		}
		if doc.Metadata.Name != "eri-ingress-netpol" && doc.Metadata.Name != "embeddings-ingress-netpol" {
			continue
		}
		found[doc.Metadata.Name] = true
		allowed := false
		for i, rule := range doc.Spec.Ingress {
			if doc.Metadata.Name == "eri-ingress-netpol" && i == 0 {
				continue
			}
			hasPort8080 := false
			for _, p := range rule.Ports {
				if p.Port == 8080 && p.Protocol == "TCP" {
					hasPort8080 = true
					break
				}
			}
			if !hasPort8080 {
				continue
			}
			for _, f := range rule.From {
				if maps.Equal(f.PodSelector.MatchLabels, wantLabels) {
					allowed = true
					break
				}
			}
		}
		require.True(t, allowed, "NetworkPolicy/%s must allow hindsight (component: api) on TCP port 8080", doc.Metadata.Name)
	}
	require.True(t, found["eri-ingress-netpol"], "NetworkPolicy/eri-ingress-netpol not found")
	require.True(t, found["embeddings-ingress-netpol"], "NetworkPolicy/embeddings-ingress-netpol not found")
}
