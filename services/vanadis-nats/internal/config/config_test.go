package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadConfigFromEnv(t *testing.T) {
	tests := []struct {
		name       string
		envPort    string
		envNATS    string
		envRestate string
		want       Config
	}{
		{name: "defaults when empty leave restate unset", want: Config{Port: "4027"}},
		{
			name: "env values applied", envPort: "6060", envNATS: "nats://env:4222", envRestate: " http://restate-env:8080/ ",
			want: Config{Port: "6060", NATSURL: "nats://env:4222", RestateIngressURL: "http://restate-env:8080"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("PORT", tc.envPort)
			t.Setenv("NATS_URL", tc.envNATS)
			t.Setenv("RESTATE_INGRESS_URL", tc.envRestate)
			assert.Equal(t, tc.want, LoadConfigFromEnv())
		})
	}
}

func TestConfigValidate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		cfg     Config
		wantErr string
	}{
		{name: "restate ingress url set", cfg: Config{RestateIngressURL: "http://restate-env:8080"}, wantErr: ""},
		{name: "restate ingress url missing", cfg: Config{}, wantErr: "restate ingress URL is required: set RESTATE_INGRESS_URL"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.cfg.Validate()
			if tc.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.EqualError(t, err, tc.wantErr)
		})
	}
}
