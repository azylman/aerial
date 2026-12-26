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
	t.Run("hindsight_netpol_ingress", testHindsightNetpolIngress)
	t.Run("values_base_worker", testHindsightValuesBaseWorker)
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
		_, hasChart := doc.Spec["chart"]
		require.False(t, hasChart, "HelmRelease/hindsight must use chartRef, not spec.chart")
		require.Equal(t, map[string]any{"kind": "OCIRepository", "name": "hindsight", "namespace": "flux-system"}, doc.Spec["chartRef"])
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

func testHindsightNetpolIngress(t *testing.T) {
	t.Parallel()
	found := map[string]bool{}
	for _, doc := range decodeYAMLDocs[netpolDoc](t, "gateways-and-networkpolicies.yaml") {
		if doc.Kind != "NetworkPolicy" {
			continue
		}
		if doc.Metadata.Name != "eri-ingress-netpol" && doc.Metadata.Name != "embeddings-ingress-netpol" {
			continue
		}
		found[doc.Metadata.Name] = true
		skipFirst := doc.Metadata.Name == "eri-ingress-netpol"
		allowed := hindsightAllowedComponents(doc.Spec.Ingress, skipFirst)
		for _, component := range []string{"api", "worker"} {
			require.True(t, allowed[component], "NetworkPolicy/%s must allow hindsight (component: %s) on TCP port 8080", doc.Metadata.Name, component)
		}
	}
	require.True(t, found["eri-ingress-netpol"], "NetworkPolicy/eri-ingress-netpol not found")
	require.True(t, found["embeddings-ingress-netpol"], "NetworkPolicy/embeddings-ingress-netpol not found")
}

func hindsightAllowedComponents(rules []netpolIngressRule, skipFirst bool) map[string]bool {
	allowed := map[string]bool{}
	for i, rule := range rules {
		if skipFirst && i == 0 {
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
			for _, component := range []string{"api", "worker"} {
				want := map[string]string{
					"app.kubernetes.io/name":      "hindsight",
					"app.kubernetes.io/instance":  "hindsight",
					"app.kubernetes.io/component": component,
				}
				if maps.Equal(f.PodSelector.MatchLabels, want) {
					allowed[component] = true
				}
			}
		}
	}
	return allowed
}

func testHindsightValuesBaseWorker(t *testing.T) {
	t.Parallel()
	type cmDoc struct {
		Kind     string `yaml:"kind"`
		Metadata struct {
			Name string `yaml:"name"`
		} `yaml:"metadata"`
		Data map[string]string `yaml:"data"`
	}
	var found bool
	for _, doc := range decodeYAMLDocs[cmDoc](t, "hindsight.yaml") {
		if doc.Kind != "ConfigMap" || doc.Metadata.Name != "hindsight-values-base" {
			continue
		}
		found = true
		var values struct {
			API struct {
				Env map[string]any `yaml:"env"`
			} `yaml:"api"`
			Worker struct {
				Enabled      bool `yaml:"enabled"`
				ReplicaCount int  `yaml:"replicaCount"`
			} `yaml:"worker"`
		}
		require.NoError(t, yaml.Unmarshal([]byte(doc.Data["values.yaml"]), &values))
		require.True(t, values.Worker.Enabled, "worker.enabled must be true")
		require.Equal(t, 1, values.Worker.ReplicaCount)
		require.Equal(t, "synapse.default.svc.cluster.local", values.API.Env["HINDSIGHT_API_WEBHOOK_ALLOWED_HOSTS"])
		require.Equal(t, "http://synapse.default.svc.cluster.local:4020/webhooks/hindsight", values.API.Env["HINDSIGHT_API_WEBHOOK_URL"])
		require.Equal(t, "retain.completed,consolidation.completed,mental_model.refreshed,memory_defense.triggered", values.API.Env["HINDSIGHT_API_WEBHOOK_EVENT_TYPES"])
		require.NotContains(t, values.API.Env, "HINDSIGHT_API_WORKER_ID", "chart injects worker ID via fieldRef; duplicate env breaks server-side apply")
	}
	require.True(t, found, "ConfigMap/hindsight-values-base not found")
}
