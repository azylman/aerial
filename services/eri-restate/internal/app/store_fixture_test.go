package app

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pgtest"
	"github.com/azylman/aerial/services/eri/pkg/db"
)

// TestMain starts one throwaway Postgres for the package (pgtest.Main).
func TestMain(m *testing.M) {
	os.Exit(pgtest.Main(m))
}

// newTestStore returns a production SQLStore over a private cloned database.
func newTestStore(t testing.TB) *db.SQLStore {
	t.Helper()
	conn, err := db.Open(pgtest.NewDSN(t))
	require.NoError(t, err, "open test database")
	t.Cleanup(func() { _ = conn.Close() })
	return db.NewSQLStore(conn)
}
