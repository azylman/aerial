package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/k8sauth"
)

var configEnvKeys = []string{
	"PORT", "DATABASE_URL", "POSTGRES_URL", "POSTGRES_HOST", "POSTGRES_PORT",
	"POSTGRES_USER", "POSTGRES_PASSWORD", "POSTGRES_DB", "ERI_URL", "NATS_URL",
	"RESTATE_INGRESS_URL", "K8S_AUTH_ENABLED",
}

func clearConfigEnv(t *testing.T) {
	t.Helper()
	for _, k := range configEnvKeys {
		t.Setenv(k, "")
	}
}

func TestLoadConfigFromEnv(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    Config
		wantErr string
	}{
		{name: "unconfigured defaults", want: Config{Port: "4025"}},
		{
			name: "decomposed postgres password",
			env:  map[string]string{"POSTGRES_PASSWORD": "custom_vanadis_pass"},
			want: Config{Port: "4025", PostgresURL: "postgres://aerial:custom_vanadis_pass@postgres:5432/aerial?sslmode=disable"},
		},
		{
			name: "env values applied",
			env: map[string]string{
				"PORT": "4030", "DATABASE_URL": "postgres://env:5432/db", "ERI_URL": " http://env-eri:8088/ ",
				"NATS_URL": "nats://env-nats:4222", "K8S_AUTH_ENABLED": "TRUE",
			},
			want: Config{
				Port: "4030", PostgresURL: "postgres://env:5432/db", BrainURL: "http://env-eri:8088",
				NATSURL: "nats://env-nats:4222", Auth: k8sauth.Config{Enabled: true},
			},
		},
		{name: "postgres host without password fails fast", env: map[string]string{"POSTGRES_HOST": "postgres"}, wantErr: "POSTGRES_PASSWORD"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clearConfigEnv(t)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			got, err := LoadConfigFromEnv()
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr, "LoadConfigFromEnv()")
				return
			}
			require.NoError(t, err, "LoadConfigFromEnv()")
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestLoadRestateConfig(t *testing.T) {
	tests := []struct {
		name    string
		ingress string
		wantURL string
	}{
		{name: "unset ingress url", ingress: "", wantURL: ""},
		{name: "ingress url trimmed", ingress: " http://env-restate:8080/ ", wantURL: "http://env-restate:8080"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clearConfigEnv(t)
			t.Setenv("RESTATE_INGRESS_URL", tc.ingress)
			assert.Equal(t, RestateConfig{RestateIngressURL: tc.wantURL}, LoadRestateConfig())
		})
	}
}
