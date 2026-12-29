package k8s_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

type agentgatewayDoc struct {
	Kind     string `yaml:"kind"`
	Metadata struct {
		Name        string            `yaml:"name"`
		Namespace   string            `yaml:"namespace"`
		Annotations map[string]string `yaml:"annotations"`
	} `yaml:"metadata"`
	Data map[string]string `yaml:"data"`
	Spec struct {
		Template struct {
			Spec struct {
				Containers []struct {
					Name string `yaml:"name"`
					Env  []struct {
						Name      string `yaml:"name"`
						ValueFrom *struct {
							SecretKeyRef *struct {
								Optional *bool `yaml:"optional"`
							} `yaml:"secretKeyRef"`
						} `yaml:"valueFrom"`
					} `yaml:"env"`
				} `yaml:"containers"`
				Volumes []struct {
					Name      string `yaml:"name"`
					ConfigMap *struct {
						Name     string `yaml:"name"`
						Optional *bool  `yaml:"optional"`
					} `yaml:"configMap"`
				} `yaml:"volumes"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

func testAgentgatewayCoreManifests(t *testing.T) {
	t.Parallel()

	var kustomization struct {
		Resources []string `yaml:"resources"`
	}
	kustRaw, err := os.ReadFile(resolveK8sFile("kustomization.yaml"))
	require.NoError(t, err, "read k8s/kustomization.yaml")
	require.NoError(t, yaml.Unmarshal(kustRaw, &kustomization), "parse k8s/kustomization.yaml")
	require.Contains(t, kustomization.Resources, "agentgateway.yaml")

	found := map[string]bool{}
	for _, doc := range decodeYAMLDocs[agentgatewayDoc](t, "agentgateway.yaml") {
		key := doc.Kind + "/" + doc.Metadata.Name
		found[key] = true
		require.Equal(t, "default", doc.Metadata.Namespace, "%s namespace", key)

		switch key {
		case "ConfigMap/agentgateway-base-config":
			assertAgentgatewayBaseConfigMap(t, doc)
		case "Deployment/agentgateway":
			assertAgentgatewayOptionalRefs(t, doc)
		}
	}

	for _, want := range []string{
		"ServiceAccount/agentgateway",
		"ConfigMap/agentgateway-base-config",
		"Deployment/agentgateway",
		"Service/agentgateway",
		"NetworkPolicy/agentgateway-ingress-netpol",
	} {
		require.True(t, found[want], "missing %s in k8s/agentgateway.yaml", want)
	}
}

func assertAgentgatewayBaseConfigMap(t *testing.T, doc agentgatewayDoc) {
	t.Helper()
	require.Equal(t, "disabled", doc.Metadata.Annotations["kustomize.toolkit.fluxcd.io/substitute"])
	configText, ok := doc.Data["config.yaml"]
	require.True(t, ok, "agentgateway-base-config must define data[config.yaml]")
	// agentgateway v1.8.1 runs shellexpand::full over the raw file before YAML
	// parsing and aborts startup on any unset dollar-sign variable reference.
	require.NotContains(t, configText, "$", "agentgateway-base-config must contain zero dollar-sign env var references (even in comments)")

	var parsed map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(configText), &parsed), "parse agentgateway-base-config config.yaml")
	_, hasLLM := parsed["llm"]
	require.False(t, hasLLM, "agentgateway-base-config must omit llm section")
}

func assertAgentgatewayOptionalRefs(t *testing.T, doc agentgatewayDoc) {
	t.Helper()
	foundOverride := false
	for _, v := range doc.Spec.Template.Spec.Volumes {
		if v.ConfigMap == nil || v.ConfigMap.Name != "agentgateway-config-override" {
			continue
		}
		foundOverride = true
		require.NotNil(t, v.ConfigMap.Optional, "agentgateway-config-override volume must set optional")
		require.True(t, *v.ConfigMap.Optional, "agentgateway-config-override volume must be optional: true")
	}
	require.True(t, foundOverride, "Deployment/agentgateway must mount agentgateway-config-override")

	require.NotEmpty(t, doc.Spec.Template.Spec.Containers)
	secretRefCount := 0
	for _, c := range doc.Spec.Template.Spec.Containers {
		for _, e := range c.Env {
			if e.ValueFrom == nil || e.ValueFrom.SecretKeyRef == nil {
				continue
			}
			secretRefCount++
			require.NotNil(t, e.ValueFrom.SecretKeyRef.Optional, "env %s secretKeyRef must set optional", e.Name)
			require.True(t, *e.ValueFrom.SecretKeyRef.Optional, "env %s secretKeyRef must be optional: true", e.Name)
		}
	}
	require.Positive(t, secretRefCount, "Deployment/agentgateway must keep optional secretKeyRef env vars for LLM overrides")
}
