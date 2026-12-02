package config

import "testing"

func TestLoadFromLookup(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		env     map[string]string
		want    Config
		wantErr bool
	}{
		{
			name: "defaults http port",
			env: map[string]string{
				"DATABASE_URL": "postgres://user:pass@localhost:5432/ledger",
				"NATS_URL":     "nats://localhost:4222",
			},
			want: Config{
				DatabaseURL: "postgres://user:pass@localhost:5432/ledger",
				NATSURL:     "nats://localhost:4222",
				HTTPPort:    DefaultHTTPPort,
			},
		},
		{
			name: "custom http port trimmed",
			env: map[string]string{
				"DATABASE_URL": "  postgres://localhost/ledger  ",
				"NATS_URL":     "  nats://localhost:4222  ",
				"HTTP_PORT":    " 9090 ",
			},
			want: Config{
				DatabaseURL: "postgres://localhost/ledger",
				NATSURL:     "nats://localhost:4222",
				HTTPPort:    "9090",
			},
		},
		{
			name:    "missing database url",
			env:     map[string]string{"NATS_URL": "nats://localhost:4222"},
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := LoadFromLookup(func(key string) (string, bool) {
				v, ok := tc.env[key]
				return v, ok
			})
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}
