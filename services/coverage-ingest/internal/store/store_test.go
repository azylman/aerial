package store

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pgtest"
	"github.com/azylman/aerial/pkg/pgutil"
	"github.com/azylman/aerial/services/coverage-ingest/internal/config"
)

// TestMain runs the package against one throwaway Postgres server loaded from
// the production schema; every test clones its own database.
func TestMain(m *testing.M) {
	os.Exit(pgtest.Main(m))
}

// openCoverageStore opens a private cloned database through the production
// pool constructor (pgutil.NewPool, as Run does).
func openCoverageStore(t *testing.T) (PostgresStore, *pgxpool.Pool) {
	t.Helper()
	pool, err := pgutil.NewPool(context.Background(), pgtest.NewDSN(t), pgutil.PoolOptions{MaxConns: 4, Ping: true})
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	return PostgresStore{DB: pool}, pool
}

// seedCoverage inserts seed through the production UpsertService path.
func seedCoverage(t *testing.T, store PostgresStore, seed map[string][]config.CoverageRow) {
	t.Helper()
	for service, rows := range seed {
		require.NoError(t, store.UpsertService(context.Background(), service, rows))
	}
}

// loadCoverage reads back every row stored for service in file order.
func loadCoverage(t *testing.T, pool *pgxpool.Pool, service string) []config.CoverageRow {
	t.Helper()
	rows, err := pool.Query(context.Background(), `SELECT file, function_name, coverage_percent FROM production_code_coverage WHERE service = $1 ORDER BY file`, service)
	require.NoError(t, err)
	defer rows.Close()
	var out []config.CoverageRow
	for rows.Next() {
		var r config.CoverageRow
		require.NoError(t, rows.Scan(&r.File, &r.Function, &r.Percent))
		out = append(out, r)
	}
	require.NoError(t, rows.Err())
	return out
}

// pgtestFailFunc raises on every row event so the triggering statement fails.
const pgtestFailFunc = `CREATE OR REPLACE FUNCTION pgtest_fail() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	RAISE EXCEPTION 'sabotaged % on %', TG_OP, TG_TABLE_NAME;
END $$;`

// failStatement makes every event on table fail immediately.
func failStatement(table, event string) string {
	return pgtestFailFunc + fmt.Sprintf(` CREATE TRIGGER pgtest_fail_%[1]s_%[2]s BEFORE %[2]s ON %[1]s FOR EACH ROW EXECUTE FUNCTION pgtest_fail();`, table, event)
}

// failCommit lets event succeed but fails the enclosing transaction's COMMIT
// via a deferred constraint trigger.
func failCommit(table, event string) string {
	return pgtestFailFunc + fmt.Sprintf(` CREATE CONSTRAINT TRIGGER pgtest_commit_%[1]s_%[2]s AFTER %[2]s ON %[1]s DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION pgtest_fail();`, table, event)
}

// dropServiceColumn breaks statement planning so tx.Query itself fails.
const dropServiceColumn = `ALTER TABLE production_code_coverage DROP COLUMN service;`

func TestExecCovdataFunc(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		goBin   string
		wantErr string
	}{
		{name: "missing go binary", goBin: filepath.Join(t.TempDir(), "no-such-go"), wantErr: "covdata func"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := ExecCovdata{GoBin: tc.goBin}.Func(context.Background(), []string{t.TempDir()})
			require.ErrorContains(t, err, tc.wantErr)
			require.Empty(t, out)
		})
	}
}

// TestExecCovdataFunc_Argv proves the argv Func builds (the former covdataArgs
// unit) by running a stub go binary that echoes each argument on its own line.
func TestExecCovdataFunc_Argv(t *testing.T) {
	t.Parallel()
	stub := filepath.Join(t.TempDir(), "go")
	require.NoError(t, os.WriteFile(stub, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\"\n"), 0o755))
	out, err := ExecCovdata{GoBin: stub}.Func(context.Background(), []string{"/w/a", "/w/b"})
	require.NoError(t, err)
	require.Equal(t, []string{"tool", "covdata", "func", "-i=/w/a,/w/b"}, strings.Split(strings.TrimSpace(string(out)), "\n"))
}

func TestPostgresStoreUpsertService(t *testing.T) {
	t.Parallel()
	twoRows := []config.CoverageRow{{File: "a.go", Function: "F", Percent: 50}, {File: "b.go", Function: "G", Percent: 0}}
	staleRow := []config.CoverageRow{{File: "stale.go", Function: "S", Percent: 5}}
	tests := []struct {
		name     string
		rows     []config.CoverageRow
		stale    []config.CoverageRow
		sabotage string
		wantErr  string
		want     []config.CoverageRow
	}{
		{name: "upsert lands rows", rows: twoRows, want: twoRows},
		{name: "empty rows is a no-op", rows: nil, stale: staleRow, want: staleRow},
		{name: "upsert fails rolls back", rows: twoRows, sabotage: failStatement("production_code_coverage", "INSERT"), wantErr: "upsert eri"},
		{name: "prune fails rolls back", rows: twoRows, stale: staleRow, sabotage: failStatement("production_code_coverage", "DELETE"), wantErr: "prune eri", want: staleRow},
		{name: "commit fails rolls back", rows: twoRows, sabotage: failCommit("production_code_coverage", "INSERT"), wantErr: "commit eri"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store, pool := openCoverageStore(t)
			for _, r := range tc.stale {
				_, err := pool.Exec(context.Background(), `INSERT INTO production_code_coverage (service, file, function_name, coverage_percent) VALUES ('eri', $1, $2, $3)`, r.File, r.Function, r.Percent)
				require.NoError(t, err, "seed stale row")
			}
			if tc.sabotage != "" {
				_, err := pool.Exec(context.Background(), tc.sabotage)
				require.NoError(t, err, "apply sabotage")
			}
			err := store.UpsertService(context.Background(), "eri", tc.rows)
			if tc.wantErr == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.wantErr)
			}
			require.Equal(t, tc.want, loadCoverage(t, pool, "eri"))
		})
	}

	guardTests := []struct {
		name               string
		seedPct            float64
		seedLastExecAgo    time.Duration
		seedLastExecNull   bool
		seedUpdatedAgo     time.Duration
		upsertPct          float64
		wantPct            float64
		wantUpdatedRefresh bool
		wantExecRefresh    bool
	}{
		{
			name:               "unchanged 0 percent leaves updated_at unchanged",
			seedPct:            0,
			seedLastExecNull:   true,
			seedUpdatedAgo:     2 * time.Hour,
			upsertPct:          0,
			wantPct:            0,
			wantUpdatedRefresh: false,
			wantExecRefresh:    false,
		},
		{
			name:               "unchanged nonzero within 1 hour leaves timestamps unchanged",
			seedPct:            50,
			seedLastExecAgo:    10 * time.Minute,
			seedUpdatedAgo:     10 * time.Minute,
			upsertPct:          50,
			wantPct:            50,
			wantUpdatedRefresh: false,
			wantExecRefresh:    false,
		},
		{
			name:               "changed nonzero updates percent and timestamps immediately",
			seedPct:            50,
			seedLastExecAgo:    10 * time.Minute,
			seedUpdatedAgo:     10 * time.Minute,
			upsertPct:          75,
			wantPct:            75,
			wantUpdatedRefresh: true,
			wantExecRefresh:    true,
		},
		{
			name:               "unchanged nonzero older than 1 hour refreshes timestamps",
			seedPct:            50,
			seedLastExecAgo:    2 * time.Hour,
			seedUpdatedAgo:     2 * time.Hour,
			upsertPct:          50,
			wantPct:            50,
			wantUpdatedRefresh: true,
			wantExecRefresh:    true,
		},
	}
	for _, tc := range guardTests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store, pool := openCoverageStore(t)
			ctx := context.Background()
			now := time.Now().UTC().Truncate(time.Microsecond)
			seedUpdated := now.Add(-tc.seedUpdatedAgo)
			var seedLastExec *time.Time
			if !tc.seedLastExecNull {
				ts := now.Add(-tc.seedLastExecAgo)
				seedLastExec = &ts
			}
			_, err := pool.Exec(ctx,
				`INSERT INTO production_code_coverage (service, file, function_name, coverage_percent, last_executed_at, updated_at)
				 VALUES ('eri', 'a.go', 'F', $1, $2, $3)`,
				tc.seedPct, seedLastExec, seedUpdated,
			)
			require.NoError(t, err, "seed row")

			require.NoError(t, store.UpsertService(ctx, "eri", []config.CoverageRow{{File: "a.go", Function: "F", Percent: tc.upsertPct}}))

			var gotPct float64
			var gotLastExec *time.Time
			var gotUpdated time.Time
			err = pool.QueryRow(ctx,
				`SELECT coverage_percent, last_executed_at, updated_at
				 FROM production_code_coverage
				 WHERE service = 'eri' AND file = 'a.go' AND function_name = 'F'`,
			).Scan(&gotPct, &gotLastExec, &gotUpdated)
			require.NoError(t, err)
			require.Equal(t, tc.wantPct, gotPct)

			if tc.wantUpdatedRefresh {
				require.True(t, gotUpdated.After(seedUpdated), "expected updated_at to refresh")
			} else {
				require.True(t, gotUpdated.Equal(seedUpdated), "expected updated_at to remain unchanged")
			}

			switch {
			case tc.wantExecRefresh:
				require.NotNil(t, gotLastExec)
				if seedLastExec != nil {
					require.True(t, gotLastExec.After(*seedLastExec), "expected last_executed_at to refresh")
				}
			case seedLastExec == nil:
				require.Nil(t, gotLastExec)
			default:
				require.NotNil(t, gotLastExec)
				require.True(t, gotLastExec.Equal(*seedLastExec), "expected last_executed_at to remain unchanged")
			}
		})
	}
}

// TestPostgresStoreUpsertService_PrunesAbsent proves the real delete-absent
// SQL: re-upserting a subset deletes retired functions, a 0% sample never
// lowers the recorded percent, and other services are untouched.
func TestPostgresStoreUpsertService_PrunesAbsent(t *testing.T) {
	t.Parallel()
	store, pool := openCoverageStore(t)
	ctx := context.Background()
	require.NoError(t, store.UpsertService(ctx, "eri", []config.CoverageRow{{File: "a.go", Function: "F", Percent: 50}, {File: "b.go", Function: "G", Percent: 10}}))
	require.NoError(t, store.UpsertService(ctx, "hangar", []config.CoverageRow{{File: "h.go", Function: "H", Percent: 30}}))
	require.NoError(t, store.UpsertService(ctx, "eri", []config.CoverageRow{{File: "a.go", Function: "F", Percent: 0}}))
	require.Equal(t, []config.CoverageRow{{File: "a.go", Function: "F", Percent: 50}}, loadCoverage(t, pool, "eri"))
	require.Equal(t, []config.CoverageRow{{File: "h.go", Function: "H", Percent: 30}}, loadCoverage(t, pool, "hangar"))
}

func TestPostgresStorePruneServices(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		seed     map[string][]config.CoverageRow
		keep     []string
		sabotage string
		want     map[string]int64
		wantErr  string
	}{
		{
			name: "prunes retired",
			seed: map[string][]config.CoverageRow{
				"eri":       {{File: "e.go", Function: "E", Percent: 80}},
				"dashboard": {{File: "d1.go", Function: "D1", Percent: 10}, {File: "d2.go", Function: "D2", Percent: 20}},
				"hangar":    {{File: "h.go", Function: "H", Percent: 30}},
			},
			keep: []string{"eri"},
			want: map[string]int64{"dashboard": 2, "hangar": 1},
		},
		{
			name: "nothing to prune",
			seed: map[string][]config.CoverageRow{"eri": {{File: "e.go", Function: "E", Percent: 80}}},
			keep: []string{"eri"},
			want: map[string]int64{},
		},
		{
			name:    "empty keep set refused",
			seed:    map[string][]config.CoverageRow{"eri": {{File: "e.go", Function: "E", Percent: 80}}},
			keep:    nil,
			wantErr: "refusing empty keep set",
		},
		{
			name:     "query fails rolls back",
			seed:     map[string][]config.CoverageRow{"eri": {{File: "e.go", Function: "E", Percent: 80}}, "hangar": {{File: "h.go", Function: "H", Percent: 30}}},
			keep:     []string{"eri"},
			sabotage: dropServiceColumn,
			wantErr:  "prune:",
		},
		{
			name:     "prune rows fails rolls back",
			seed:     map[string][]config.CoverageRow{"eri": {{File: "e.go", Function: "E", Percent: 80}}, "hangar": {{File: "h.go", Function: "H", Percent: 30}}},
			keep:     []string{"eri"},
			sabotage: failStatement("production_code_coverage", "DELETE"),
			wantErr:  "prune rows",
		},
		{
			name:     "commit fails rolls back",
			seed:     map[string][]config.CoverageRow{"eri": {{File: "e.go", Function: "E", Percent: 80}}, "hangar": {{File: "h.go", Function: "H", Percent: 30}}},
			keep:     []string{"eri"},
			sabotage: failCommit("production_code_coverage", "DELETE"),
			wantErr:  "commit prune",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store, pool := openCoverageStore(t)
			seedCoverage(t, store, tc.seed)
			if tc.sabotage != "" {
				_, err := pool.Exec(context.Background(), tc.sabotage)
				require.NoError(t, err, "apply sabotage")
			}
			got, err := store.PruneServices(context.Background(), tc.keep)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				// count(*) touches no dropped column, so it proves rollback
				// even when the sabotage removed service.
				var total int
				require.NoError(t, pool.QueryRow(context.Background(), `SELECT count(*) FROM production_code_coverage`).Scan(&total))
				wantTotal := 0
				for _, rows := range tc.seed {
					wantTotal += len(rows)
				}
				require.Equal(t, wantTotal, total, "seed survives rollback")
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
			for service, rows := range tc.seed {
				if slices.Contains(tc.keep, service) {
					require.Equal(t, rows, loadCoverage(t, pool, service))
				} else {
					require.Empty(t, loadCoverage(t, pool, service))
				}
			}
		})
	}
}

// TestPostgresStoreBeginFails proves both methods surface a dead pool through
// their begin wrappers.
func TestPostgresStoreBeginFails(t *testing.T) {
	t.Parallel()
	store, pool := openCoverageStore(t)
	pool.Close()
	require.ErrorContains(t, store.UpsertService(context.Background(), "eri", []config.CoverageRow{{File: "a.go", Function: "F", Percent: 50}}), "begin eri")
	_, err := store.PruneServices(context.Background(), []string{"eri"})
	require.ErrorContains(t, err, "begin prune")
}
