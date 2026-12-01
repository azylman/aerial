package pgutil

import "testing"

func TestBuildPostgresDSN(t *testing.T) {
	t.Parallel()

	// A nil env map means a nil lookup func; an empty map is a lookup with nothing set.
	tests := []struct {
		name      string
		env       map[string]string
		defaultDB string
		want      string
		wantErr   string
	}{
		{name: "nil lookup returns empty", env: nil, defaultDB: "aerial", want: ""},
		{name: "empty env returns empty", env: map[string]string{}, defaultDB: "aerial", want: ""},
		{
			name:      "postgres url precedence over database url",
			env:       map[string]string{"POSTGRES_URL": "postgres://pguser:pgpass@pghost:5432/primary_db", "DATABASE_URL": "postgres://dbuser:dbpass@dbhost:5432/ignored_db"},
			defaultDB: "aerial", want: "postgres://pguser:pgpass@pghost:5432/primary_db",
		},
		{
			name:      "database url with explicit postgres db path override",
			env:       map[string]string{"DATABASE_URL": "postgres://app:secret@db:5432/olddb", "POSTGRES_DB": "overridedb"},
			defaultDB: "aerial", want: "postgres://app:secret@db:5432/overridedb",
		},
		{
			name:      "postgres password only auto defaults host to postgres",
			env:       map[string]string{"POSTGRES_PASSWORD": "secretpassword"},
			defaultDB: "aerial", want: "postgres://aerial:secretpassword@postgres:5432/aerial?sslmode=disable",
		},
		{
			name:      "custom host port user and db",
			env:       map[string]string{"POSTGRES_HOST": "custom-pg", "POSTGRES_PORT": "5433", "POSTGRES_USER": "myuser", "POSTGRES_PASSWORD": "mypassword", "POSTGRES_DB": "mydb"},
			defaultDB: "aerial", want: "postgres://myuser:mypassword@custom-pg:5433/mydb?sslmode=disable",
		},
		{
			name:      "kubernetes service link tcp port normalized",
			env:       map[string]string{"POSTGRES_PASSWORD": "secretpassword", "POSTGRES_PORT": "tcp://192.0.2.188:5432"},
			defaultDB: "aerial", want: "postgres://aerial:secretpassword@postgres:5432/aerial?sslmode=disable",
		},
		{
			name:      "default db fallback when postgres db unset",
			env:       map[string]string{"POSTGRES_HOST": "postgres", "POSTGRES_PASSWORD": "pass"},
			defaultDB: "custom_default", want: "postgres://aerial:pass@postgres:5432/custom_default?sslmode=disable",
		},
		{
			name:      "default db fallback to aerial when both unset",
			env:       map[string]string{"POSTGRES_HOST": "postgres", "POSTGRES_PASSWORD": "pass"},
			defaultDB: "", want: "postgres://aerial:pass@postgres:5432/aerial?sslmode=disable",
		},
		{
			name:      "host without password returns error",
			env:       map[string]string{"POSTGRES_HOST": "postgres"},
			defaultDB: "", wantErr: "POSTGRES_PASSWORD is required when POSTGRES_HOST is set",
		},
		{
			name:      "special character url encoding in passwords",
			env:       map[string]string{"POSTGRES_HOST": "postgres", "POSTGRES_PASSWORD": "p@ss:w/ord"},
			defaultDB: "aerial", want: "postgres://aerial:p%40ss%3Aw%2Ford@postgres:5432/aerial?sslmode=disable",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var lookup func(string) string
			if tc.env != nil {
				lookup = func(k string) string { return tc.env[k] }
			}

			got, err := BuildPostgresDSN(lookup, tc.defaultDB)
			if tc.wantErr != "" {
				if err == nil || err.Error() != tc.wantErr {
					t.Fatalf("BuildPostgresDSN() err = %v, want %q", err, tc.wantErr)
				}
				if got != "" {
					t.Errorf("BuildPostgresDSN() = %q, want empty on error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("BuildPostgresDSN() unexpected error: %v", err)
			}
			if got != tc.want {
				t.Errorf("BuildPostgresDSN() = %q, want %q", got, tc.want)
			}
		})
	}
}
