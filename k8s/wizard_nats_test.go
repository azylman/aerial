package k8s_test

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSetupWizardOptionalNATSEnv(t *testing.T) {
	t.Parallel()

	type envDoc struct {
		Kind     string `yaml:"kind"`
		Metadata struct {
			Name string `yaml:"name"`
		} `yaml:"metadata"`
		Spec struct {
			Template struct {
				Spec struct {
					Containers []struct {
						Name string `yaml:"name"`
						Env  []struct {
							Name      string `yaml:"name"`
							Value     string `yaml:"value"`
							ValueFrom *struct {
								SecretKeyRef *struct {
									Name     string `yaml:"name"`
									Key      string `yaml:"key"`
									Optional bool   `yaml:"optional"`
								} `yaml:"secretKeyRef"`
							} `yaml:"valueFrom"`
						} `yaml:"env"`
					} `yaml:"containers"`
				} `yaml:"spec"`
			} `yaml:"template"`
		} `yaml:"spec"`
	}

	for _, doc := range decodeYAMLDocs[envDoc](t, "core-services.yaml") {
		if doc.Kind != "Deployment" || doc.Metadata.Name != "setup-wizard" {
			continue
		}
		for _, c := range doc.Spec.Template.Spec.Containers {
			if c.Name != "setup-wizard" {
				continue
			}
			var foundPassword, foundURL bool
			for _, e := range c.Env {
				switch e.Name {
				case "NATS_AERIAL_PASSWORD":
					require.NotNil(t, e.ValueFrom, "NATS_AERIAL_PASSWORD must use valueFrom")
					require.NotNil(t, e.ValueFrom.SecretKeyRef, "NATS_AERIAL_PASSWORD must use secretKeyRef")
					require.Equal(t, "nats-aerial-client", e.ValueFrom.SecretKeyRef.Name)
					require.Equal(t, "NATS_AERIAL_PASSWORD", e.ValueFrom.SecretKeyRef.Key)
					require.True(t, e.ValueFrom.SecretKeyRef.Optional, "NATS_AERIAL_PASSWORD secretKeyRef must be optional: true")
					foundPassword = true
				case "NATS_URL":
					require.Equal(t, "nats://aerial:$(NATS_AERIAL_PASSWORD)@nats.aerial:4222", e.Value)
					foundURL = true
				}
			}
			require.True(t, foundPassword, "setup-wizard must declare NATS_AERIAL_PASSWORD")
			require.True(t, foundURL, "setup-wizard must declare NATS_URL")
			return
		}
	}
	require.Fail(t, "Deployment/setup-wizard container setup-wizard not found in core-services.yaml")
}
