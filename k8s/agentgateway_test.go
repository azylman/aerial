package k8s_test

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

type agentgatewayProbe struct {
	HTTPGet struct {
		Path string `yaml:"path"`
		Port int    `yaml:"port"`
	} `yaml:"httpGet"`
}

type agentgatewayContainer struct {
	Name  string   `yaml:"name"`
	Image string   `yaml:"image"`
	Args  []string `yaml:"args"`
	Env   []struct {
		Name      string `yaml:"name"`
		ValueFrom struct {
			SecretKeyRef struct {
				Name     string `yaml:"name"`
				Key      string `yaml:"key"`
				Optional *bool  `yaml:"optional"`
			} `yaml:"secretKeyRef"`
		} `yaml:"valueFrom"`
	} `yaml:"env"`
	Ports []struct {
		ContainerPort int    `yaml:"containerPort"`
		Protocol      string `yaml:"protocol"`
	} `yaml:"ports"`
	ReadinessProbe *agentgatewayProbe `yaml:"readinessProbe"`
	LivenessProbe  *agentgatewayProbe `yaml:"livenessProbe"`
	VolumeMounts   []struct {
		Name      string `yaml:"name"`
		MountPath string `yaml:"mountPath"`
		ReadOnly  bool   `yaml:"readOnly"`
	} `yaml:"volumeMounts"`
}

type agentgatewayNetpolPort struct {
	Port     int    `yaml:"port"`
	Protocol string `yaml:"protocol"`
}

type agentgatewayDoc struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name        string            `yaml:"name"`
		Namespace   string            `yaml:"namespace"`
		Labels      map[string]string `yaml:"labels"`
		Annotations map[string]string `yaml:"annotations"`
	} `yaml:"metadata"`
	Data map[string]string `yaml:"data"`
	Spec struct {
		Type               string   `yaml:"type"`
		PolicyTypes        []string `yaml:"policyTypes"`
		ServiceAccountName string   `yaml:"serviceAccountName"`
		Ports              []struct {
			Port       int    `yaml:"port"`
			TargetPort int    `yaml:"targetPort"`
			Protocol   string `yaml:"protocol"`
		} `yaml:"ports"`
		Ingress []struct {
			From []struct {
				PodSelector struct {
					MatchExpressions []struct {
						Key      string   `yaml:"key"`
						Operator string   `yaml:"operator"`
						Values   []string `yaml:"values"`
					} `yaml:"matchExpressions"`
				} `yaml:"podSelector"`
			} `yaml:"from"`
			Ports []agentgatewayNetpolPort `yaml:"ports"`
		} `yaml:"ingress"`
		Template struct {
			Spec struct {
				ServiceAccountName string                  `yaml:"serviceAccountName"`
				InitContainers     []agentgatewayContainer `yaml:"initContainers"`
				Containers         []agentgatewayContainer `yaml:"containers"`
				Volumes            []struct {
					Name      string `yaml:"name"`
					ConfigMap *struct {
						Name     string `yaml:"name"`
						Optional *bool  `yaml:"optional"`
					} `yaml:"configMap"`
					EmptyDir map[string]any `yaml:"emptyDir"`
				} `yaml:"volumes"`
			} `yaml:"spec"`
		} `yaml:"template"`
	} `yaml:"spec"`
}

type agentgatewayBaseConfig struct {
	Config struct {
		AdminAddr     string `yaml:"adminAddr"`
		ReadinessAddr string `yaml:"readinessAddr"`
		StatsAddr     string `yaml:"statsAddr"`
	} `yaml:"config"`
	FrontendPolicies struct {
		Tracing struct {
			Host           string `yaml:"host"`
			Protocol       string `yaml:"protocol"`
			RandomSampling *bool  `yaml:"randomSampling"`
			ClientSampling *bool  `yaml:"clientSampling"`
		} `yaml:"tracing"`
	} `yaml:"frontendPolicies"`
	Gateways map[string]struct {
		Port     int    `yaml:"port"`
		Protocol string `yaml:"protocol"`
	} `yaml:"gateways"`
	MCP struct {
		Gateways   []string `yaml:"gateways"`
		PrefixMode string   `yaml:"prefixMode"`
		Policies   struct {
			JWTAuth struct {
				Mode      string   `yaml:"mode"`
				Issuer    string   `yaml:"issuer"`
				Audiences []string `yaml:"audiences"`
				JWKS      struct {
					File string `yaml:"file"`
				} `yaml:"jwks"`
			} `yaml:"jwtAuth"`
			BackendAuth struct {
				Passthrough map[string]any `yaml:"passthrough"`
			} `yaml:"backendAuth"`
			Authorization struct {
				Rules []struct {
					Require string `yaml:"require"`
				} `yaml:"rules"`
			} `yaml:"authorization"`
			MCPAuthorization struct {
				Rules []struct {
					Require string `yaml:"require"`
				} `yaml:"rules"`
			} `yaml:"mcpAuthorization"`
		} `yaml:"policies"`
		Endpoints []struct {
			Path    string `yaml:"path"`
			Targets []struct {
				Name string `yaml:"name"`
				MCP  struct {
					Host string `yaml:"host"`
				} `yaml:"mcp"`
			} `yaml:"targets"`
		} `yaml:"endpoints"`
	} `yaml:"mcp"`
	LLM any `yaml:"llm"`
}

func testAgentgatewayCoreManifests(t *testing.T) {
	t.Parallel()

	rawBytes, err := os.ReadFile(resolveK8sFile("agentgateway.yaml"))
	require.NoError(t, err, "read k8s/agentgateway.yaml")
	rawLower := strings.ToLower(string(rawBytes))
	for _, forbidden := range []string{
		"eri-miorine",
		"eri-suletta",
		"rrsi-evaluator",
		"unifi",
		"prospera",
		"vision",
		"x-chat",
		"bsky",
	} {
		require.NotContains(t, rawLower, forbidden, "k8s/agentgateway.yaml must not contain personal or sibling-bot reference %q", forbidden)
	}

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
		case "ServiceAccount/agentgateway":
			require.Equal(t, "agentgateway", doc.Metadata.Labels["app.kubernetes.io/name"])
		case "ConfigMap/agentgateway-base-config":
			assertAgentgatewayBaseConfigMap(t, doc)
		case "Deployment/agentgateway":
			assertAgentgatewayDeployment(t, doc)
		case "Service/agentgateway":
			assertAgentgatewayService(t, doc)
		case "NetworkPolicy/agentgateway-ingress-netpol":
			assertAgentgatewayNetpol(t, doc)
		default:
			require.Fail(t, "unexpected resource in k8s/agentgateway.yaml", "resource=%s", key)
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
	require.NotContains(t, configText, "$", "agentgateway-base-config must contain zero dollar-sign env var references (even in comments)")

	var cfg agentgatewayBaseConfig
	require.NoError(t, yaml.Unmarshal([]byte(configText), &cfg), "parse agentgateway-base-config config.yaml")
	require.Nil(t, cfg.LLM, "agentgateway-base-config must omit llm section")
	require.Equal(t, "127.0.0.1:15000", cfg.Config.AdminAddr)
	require.Equal(t, "0.0.0.0:19001", cfg.Config.ReadinessAddr)
	require.Equal(t, "0.0.0.0:19002", cfg.Config.StatsAddr)
	require.Equal(t, "otel-collector.aerial:4317", cfg.FrontendPolicies.Tracing.Host)
	require.Equal(t, "grpc", cfg.FrontendPolicies.Tracing.Protocol)
	require.NotNil(t, cfg.FrontendPolicies.Tracing.RandomSampling)
	require.False(t, *cfg.FrontendPolicies.Tracing.RandomSampling)
	require.NotNil(t, cfg.FrontendPolicies.Tracing.ClientSampling)
	require.True(t, *cfg.FrontendPolicies.Tracing.ClientSampling)
	require.Equal(t, 3000, cfg.Gateways["mcp"].Port)
	require.Equal(t, "HTTP", cfg.Gateways["mcp"].Protocol)
	require.Equal(t, []string{"mcp"}, cfg.MCP.Gateways)
	require.Equal(t, "never", cfg.MCP.PrefixMode)
	require.Equal(t, "strict", cfg.MCP.Policies.JWTAuth.Mode)
	require.Equal(t, "https://kubernetes.default.svc.cluster.local", cfg.MCP.Policies.JWTAuth.Issuer)
	require.Equal(t, []string{"https://kubernetes.default.svc.cluster.local", "k3s"}, cfg.MCP.Policies.JWTAuth.Audiences)
	require.Equal(t, "/var/run/agentgateway/jwks.json", cfg.MCP.Policies.JWTAuth.JWKS.File)
	require.NotNil(t, cfg.MCP.Policies.BackendAuth.Passthrough)
	require.Len(t, cfg.MCP.Policies.Authorization.Rules, 1)
	require.Contains(t, cfg.MCP.Policies.Authorization.Rules[0].Require, "system:serviceaccount:default:eri-aerial")
	require.Len(t, cfg.MCP.Policies.MCPAuthorization.Rules, 2)
	require.Contains(t, cfg.MCP.Policies.MCPAuthorization.Rules[0].Require, "system:serviceaccount:default:eri-aerial")
	require.Contains(t, cfg.MCP.Policies.MCPAuthorization.Rules[1].Require, "pods_run")
	require.Contains(t, cfg.MCP.Policies.MCPAuthorization.Rules[1].Require, "projects_list")

	wantEndpoints := map[string]string{
		"/memory":          "http://coven.aerial/mcp",
		"/scheduler":       "http://haro.aerial/mcp",
		"/docket":          "http://docket-mcp.aerial/mcp",
		"/github":          "http://egress-proxy.aerial:4029/internal/github-mcp/",
		"/kubernetes":      "http://kubernetes-mcp.aerial/mcp",
		"/infisical":       "http://infisical-mcp.aerial/mcp/",
		"/discord":         "http://discord-mcp.aerial/mcp",
		"/kernel":          "http://kernel-mcp.aerial/mcp",
		"/vanadis":         "http://vanadis.aerial/mcp",
		"/victoriametrics": "http://victoriametrics-mcp.aerial/mcp",
		"/victorialogs":    "http://victorialogs-mcp.aerial/mcp",
		"/victoriatraces":  "http://victoriatraces-mcp.aerial/mcp",
	}
	gotEndpoints := make(map[string]string, len(cfg.MCP.Endpoints))
	for _, ep := range cfg.MCP.Endpoints {
		require.Len(t, ep.Targets, 1, "endpoint %s targets", ep.Path)
		gotEndpoints[ep.Path] = ep.Targets[0].MCP.Host
	}
	require.Equal(t, wantEndpoints, gotEndpoints)
}

func assertAgentgatewayDeployment(t *testing.T, doc agentgatewayDoc) {
	t.Helper()
	require.Equal(t, "true", doc.Metadata.Labels["aerial.dev/hardened"])
	require.Equal(t, "true", doc.Metadata.Labels["aerial.dev/userns"])
	require.Equal(t, "agentgateway", doc.Metadata.Labels["app.kubernetes.io/name"])
	require.Equal(t, "agentgateway-base-config,agentgateway-config-override", doc.Metadata.Annotations["configmap.reloader.stakater.com/reload"])
	require.Equal(t, "agentgateway", doc.Spec.Template.Spec.ServiceAccountName)

	vols := make(map[string]struct {
		cmName   string
		optional *bool
		emptyDir bool
	}, len(doc.Spec.Template.Spec.Volumes))
	for _, v := range doc.Spec.Template.Spec.Volumes {
		entry := struct {
			cmName   string
			optional *bool
			emptyDir bool
		}{emptyDir: v.EmptyDir != nil}
		if v.ConfigMap != nil {
			entry.cmName = v.ConfigMap.Name
			entry.optional = v.ConfigMap.Optional
		}
		vols[v.Name] = entry
	}
	require.Equal(t, "agentgateway-base-config", vols["agentgateway-base-config"].cmName)
	require.Equal(t, "agentgateway-config-override", vols["agentgateway-config-override"].cmName)
	require.NotNil(t, vols["agentgateway-config-override"].optional, "agentgateway-config-override volume must set optional")
	require.True(t, *vols["agentgateway-config-override"].optional, "agentgateway-config-override volume must be optional: true")
	require.True(t, vols["jwks"].emptyDir, "jwks volume must be emptyDir")

	require.Len(t, doc.Spec.Template.Spec.InitContainers, 1)
	initC := doc.Spec.Template.Spec.InitContainers[0]
	require.Equal(t, "fetch-jwks", initC.Name)
	require.Equal(t, "curlimages/curl:8.24.0", initC.Image)
	script := strings.Join(initC.Args, "\n")
	require.Contains(t, script, "/openid/v1/jwks")
	require.Contains(t, script, "/etc/agentgateway-override/config.yaml")
	require.Contains(t, script, "/etc/agentgateway-base/config.yaml")
	require.Contains(t, script, "/var/run/agentgateway/config.yaml")
	require.Contains(t, script, "chmod 0444 /var/run/agentgateway/config.yaml")
	initMounts := make(map[string]string, len(initC.VolumeMounts))
	for _, m := range initC.VolumeMounts {
		initMounts[m.Name] = m.MountPath
		if m.Name != "jwks" {
			require.True(t, m.ReadOnly, "initContainer mount %s must be readOnly", m.Name)
		}
	}
	require.Equal(t, "/var/run/agentgateway", initMounts["jwks"])
	require.Equal(t, "/etc/agentgateway-base", initMounts["agentgateway-base-config"])
	require.Equal(t, "/etc/agentgateway-override", initMounts["agentgateway-config-override"])

	require.Len(t, doc.Spec.Template.Spec.Containers, 1)
	c := doc.Spec.Template.Spec.Containers[0]
	require.Equal(t, "agentgateway", c.Name)
	require.Equal(t, "cr.agentgateway.dev/agentgateway:v1.8.1", c.Image)
	require.Equal(t, []string{"-f", "/var/run/agentgateway/config.yaml"}, c.Args)
	require.NotNil(t, c.ReadinessProbe)
	require.Equal(t, "/healthz/ready", c.ReadinessProbe.HTTPGet.Path)
	require.Equal(t, 19001, c.ReadinessProbe.HTTPGet.Port)
	require.NotNil(t, c.LivenessProbe)
	require.Equal(t, "/healthz/ready", c.LivenessProbe.HTTPGet.Path)
	require.Equal(t, 19001, c.LivenessProbe.HTTPGet.Port)

	ports := make([]int, 0, len(c.Ports))
	for _, p := range c.Ports {
		ports = append(ports, p.ContainerPort)
	}
	require.ElementsMatch(t, []int{3000, 3001, 19001, 19002}, ports)

	wantEnvKeys := map[string]string{
		"GEMINI_API_KEY":    "GEMINI_HARNESS_API_KEY",
		"OPENAI_API_KEY":    "OPENAI_API_KEY",
		"ANTHROPIC_API_KEY": "ANTHROPIC_API_KEY",
	}
	gotEnvKeys := make(map[string]string, len(c.Env))
	for _, e := range c.Env {
		require.Equal(t, "shared-secrets", e.ValueFrom.SecretKeyRef.Name, "env %s secret name", e.Name)
		require.NotNil(t, e.ValueFrom.SecretKeyRef.Optional, "env %s optional must be set", e.Name)
		require.True(t, *e.ValueFrom.SecretKeyRef.Optional, "env %s must be optional: true", e.Name)
		gotEnvKeys[e.Name] = e.ValueFrom.SecretKeyRef.Key
	}
	require.Equal(t, wantEnvKeys, gotEnvKeys)
}

func assertAgentgatewayService(t *testing.T, doc agentgatewayDoc) {
	t.Helper()
	require.Equal(t, "ClusterIP", doc.Spec.Type)
	require.Equal(t, "true", doc.Metadata.Annotations["prometheus.io/scrape"])
	require.Equal(t, "19002", doc.Metadata.Annotations["prometheus.io/port"])
	require.Equal(t, "/metrics", doc.Metadata.Annotations["prometheus.io/path"])
	ports := make([]int, 0, len(doc.Spec.Ports))
	for _, p := range doc.Spec.Ports {
		ports = append(ports, p.Port)
	}
	require.ElementsMatch(t, []int{3000, 3001, 19001, 19002}, ports)
}

func assertAgentgatewayNetpol(t *testing.T, doc agentgatewayDoc) {
	t.Helper()
	require.Equal(t, []string{"Ingress"}, doc.Spec.PolicyTypes)
	for _, app := range []string{"eri", "eri-restate"} {
		for _, port := range []int{3000, 3001, 19001, 19002} {
			require.True(t, agentgatewayNetpolAllows(doc, app, port), "agentgateway-ingress-netpol must allow %s on TCP port %d", app, port)
		}
	}
	for _, app := range []string{"vmsingle", "gatus"} {
		for _, port := range []int{19001, 19002} {
			require.True(t, agentgatewayNetpolAllows(doc, app, port), "agentgateway-ingress-netpol must allow %s on TCP port %d", app, port)
		}
	}
}

func agentgatewayNetpolAllows(doc agentgatewayDoc, app string, port int) bool {
	for _, rule := range doc.Spec.Ingress {
		if !slices.ContainsFunc(rule.Ports, func(p agentgatewayNetpolPort) bool {
			return p.Port == port && p.Protocol == "TCP"
		}) {
			continue
		}
		for _, f := range rule.From {
			for _, expr := range f.PodSelector.MatchExpressions {
				if expr.Key == "app.kubernetes.io/name" && expr.Operator == "In" && slices.Contains(expr.Values, app) {
					return true
				}
			}
		}
	}
	return false
}
