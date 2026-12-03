package bootstrap

import (
	"database/sql"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/config"
)

func openLazyPostgres(*config.Config) (*sql.DB, error) {
	return sql.Open("pgx", "postgres://localhost/test")
}

func failOpen(err error) func(*config.Config) (*sql.DB, error) {
	return func(*config.Config) (*sql.DB, error) { return nil, err }
}

func TestInitDefaultStores(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		openErr error
		dbURL   string
		stack   string
		wantErr string
	}{
		{name: "open error", openErr: errors.New("dial refused"), wantErr: "failed to initialize database: dial refused"},
		{name: "transcript stack error", wantErr: "failed to resolve transcript stack"},
		{name: "success", dbURL: "postgres://localhost/test", stack: "aerial-test"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			open := openLazyPostgres
			if tc.openErr != nil {
				open = failOpen(tc.openErr)
			}
			cfg := config.NewFromData(&config.ConfigData{
				DatabaseURL: tc.dbURL,
				Transcripts: config.TranscriptsConfig{Stack: tc.stack},
			})
			store, txStore, cleanup, err := InitDefaultStores(open, cfg, cfg.Current(), "")
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr, "err = %v, want containing %q", err, tc.wantErr)
				require.Nil(t, store, "expected nil results on error")
				require.Nil(t, txStore, "expected nil results on error")
				require.Nil(t, cleanup, "expected nil results on error")
				return
			}
			require.NoError(t, err, "unexpected error")
			require.NotNil(t, store, "expected store, transcript store and cleanup")
			require.NotNil(t, txStore, "expected store, transcript store and cleanup")
			require.NotNil(t, cleanup, "expected store, transcript store and cleanup")
			cleanup()
		})
	}
}
