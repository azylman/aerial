package migrations_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
)

func resolveAtlasEnv(t *testing.T) (atlasBin, dbDir string) {
	t.Helper()

	var wsRoot string
	if srcDir := os.Getenv("TEST_SRCDIR"); srcDir != "" {
		ws := os.Getenv("TEST_WORKSPACE")
		if ws == "" {
			ws = "_main"
		}
		wsRoot = filepath.Join(srcDir, ws)
	}

	atlasBin = os.Getenv("ATLAS_BIN")
	if atlasBin == "" {
		atlasBin = "atlas"
	} else if !filepath.IsAbs(atlasBin) && wsRoot != "" {
		atlasBin = filepath.Join(wsRoot, atlasBin)
	}

	dbDir = ".."
	if wsRoot != "" {
		dbDir = filepath.Join(wsRoot, "services", "eri", "pkg", "db")
	}

	return atlasBin, dbDir
}

func TestAtlasValidate(t *testing.T) {
	t.Parallel()

	atlasBin, dbDir := resolveAtlasEnv(t)

	cmd := exec.CommandContext(t.Context(), atlasBin, "migrate", "validate", "--dir", "file://migrations")
	cmd.Dir = dbDir
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "atlas migrate validate failed:\n%s", string(out))
}

type tempPostgres struct {
	atlasBin  string
	dbDir     string
	aerialURL string
	devURL    string
}

func setupTempPostgres(t *testing.T) tempPostgres {
	t.Helper()

	atlasBin, dbDir := resolveAtlasEnv(t)
	binDir := resolvePostgresBinDir(t)

	// Keep the unix socket path short (under ~107 bytes) even under Bazel's TEST_TMPDIR.
	sockDir, err := os.MkdirTemp("/tmp", "pgmig") //nolint:usetesting // short /tmp path required for postgres unix socket limit
	require.NoError(t, err, "create temp dir for postgres")
	t.Cleanup(func() {
		_ = os.RemoveAll(sockDir)
	})

	dataDir := filepath.Join(sockDir, "data")
	runPGTool(t, binDir, "initdb",
		"-D", dataDir,
		"-A", "trust",
		"-U", "postgres",
		"--no-sync",
		"-E", "UTF8",
		"--locale=C",
		"-c", "listen_addresses=",
		"-c", "unix_socket_directories="+sockDir,
		"-c", "fsync=off",
		"-c", "synchronous_commit=off",
		"-c", "full_page_writes=off",
	)

	logPath := filepath.Join(sockDir, "server.log")
	runPGTool(t, binDir, "pg_ctl", "-D", dataDir, "-l", logPath, "-w", "start")
	t.Cleanup(func() {
		cmd := exec.CommandContext(context.Background(), filepath.Join(binDir, "pg_ctl"), "-D", dataDir, "-m", "immediate", "-w", "stop")
		_ = cmd.Run()
	})

	// Create unprivileged LOGIN role aerial, target database aerial, and clean dev database for atlas schema diff.
	postgresURL := pgURL("postgres", "postgres", sockDir)
	execPG(t, postgresURL, "CREATE ROLE aerial LOGIN;")
	execPG(t, postgresURL, "CREATE DATABASE aerial OWNER aerial;")
	execPG(t, postgresURL, "CREATE DATABASE atlas_dev OWNER postgres;")
	execPG(t, pgURL("postgres", "aerial", sockDir), "CREATE EXTENSION IF NOT EXISTS vector;")
	execPG(t, pgURL("postgres", "atlas_dev", sockDir), "CREATE EXTENSION IF NOT EXISTS vector;")

	return tempPostgres{
		atlasBin:  atlasBin,
		dbDir:     dbDir,
		aerialURL: pgURL("aerial", "aerial", sockDir),
		devURL:    pgURL("postgres", "atlas_dev", sockDir),
	}
}

func TestMigrationReplayAndSchemaParity(t *testing.T) {
	t.Parallel()

	pg := setupTempPostgres(t)

	// Replay the full migration chain from scratch as the unprivileged aerial role (without --allow-dirty).
	applyCmd := exec.CommandContext(t.Context(), pg.atlasBin,
		"migrate", "apply",
		"--dir", "file://migrations",
		"--url", pg.aerialURL,
	)
	applyCmd.Dir = pg.dbDir
	applyOut, applyErr := applyCmd.CombinedOutput()
	require.NoError(t, applyErr, "atlas migrate apply failed:\n%s", string(applyOut))

	// Verify schema parity between the migrated database and declarative schema.sql.
	diffCmd := exec.CommandContext(t.Context(), pg.atlasBin,
		"schema", "diff",
		"--from", pg.aerialURL,
		"--to", "file://schema.sql",
		"--dev-url", pg.devURL,
		"--exclude", "atlas_schema_revisions",
	)
	diffCmd.Dir = pg.dbDir
	diffOut, diffErr := diffCmd.CombinedOutput()
	require.NoError(t, diffErr, "atlas schema diff failed:\n%s", string(diffOut))
	require.Equal(t, "Schemas are synced, no changes to be made.", strings.TrimSpace(string(diffOut)),
		"drift detected between replayed migrations and schema.sql:\n%s", string(diffOut))
}

func TestMigration_CronSchedulesActiveUnique(t *testing.T) {
	t.Parallel()

	pg := setupTempPostgres(t)

	const targetMigration = "20261225191645_cron_schedules_active_unique.sql"
	entries, err := os.ReadDir(filepath.Join(pg.dbDir, "migrations"))
	require.NoError(t, err, "read migrations directory")
	preCount := 0
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() && strings.HasSuffix(name, ".sql") && name < targetMigration {
			preCount++
		}
	}
	require.Positive(t, preCount, "expected migrations prior to %s", targetMigration)

	// Apply all migrations prior to 20261225191645_cron_schedules_active_unique.sql using positional count for compatibility with pinned Atlas binaries.
	preCmd := exec.CommandContext(t.Context(), pg.atlasBin,
		"migrate", "apply",
		"--dir", "file://migrations",
		"--url", pg.aerialURL,
		strconv.Itoa(preCount),
	)
	preCmd.Dir = pg.dbDir
	preOut, preErr := preCmd.CombinedOutput()
	require.NoError(t, preErr, "pre-migration atlas apply failed:\n%s", string(preOut))

	// Build a >4 KB poorly compressible prompt via chained SHA-256 hex blocks.
	var sb strings.Builder
	sum := sha256.Sum256([]byte("migration-seed"))
	for i := range 70 {
		sum = sha256.Sum256(append(sum[:], byte(i)))
		sb.WriteString(hex.EncodeToString(sum[:]))
	}
	longPrompt := sb.String()
	require.Greater(t, len(longPrompt), 4096)

	conn, err := pgx.Connect(t.Context(), pg.aerialURL)
	require.NoError(t, err)
	defer func() {
		require.NoError(t, conn.Close(context.Background()))
	}()

	seedSQL := `INSERT INTO cron_schedules (id, agent, target_id, title_prefix, cron_expr, prompt, timezone, next_run_at, enabled, created_at) VALUES
		('t-old',      'aerial', 'ch1', 'Digest', '0 9 * * *', 'p1', 'America/Los_Angeles', '2026-12-26T17:00:00Z', TRUE,  '2026-12-01T00:00:00Z'),
		('t-dup-new',  'aerial', 'ch1', 'Digest', '0 9 * * *', 'p2', 'America/Los_Angeles', '2026-12-26T17:00:00Z', TRUE,  '2026-12-02T00:00:00Z'),
		('t-z-tie',    'aerial', 'ch1', 'Digest', '0 9 * * *', 'p3', 'America/Los_Angeles', '2026-12-26T17:00:00Z', TRUE,  '2026-12-01T00:00:00Z'),
		('t-tz-diff',  'aerial', 'ch1', 'Digest', '0 9 * * *', 'p4', 'Asia/Tokyo',          '2026-12-26T00:00:00Z', TRUE,  '2026-12-03T00:00:00Z'),
		('t-disabled', 'aerial', 'ch1', 'Digest', '0 9 * * *', 'p5', 'America/Los_Angeles', '2026-12-26T17:00:00Z', FALSE, '2026-11-30T00:00:00Z'),
		('u-old',      'aerial', 'ch1', '',       '0 8 * * *', 'same', 'America/Los_Angeles', '2026-12-26T16:00:00Z', TRUE,  '2026-12-01T00:00:00Z'),
		('u-dup-new',  'aerial', 'ch1', '',       '0 8 * * *', 'same', 'America/Los_Angeles', '2026-12-26T16:00:00Z', TRUE,  '2026-12-02T00:00:00Z'),
		('u-diff',     'aerial', 'ch1', '',       '0 8 * * *', 'other','America/Los_Angeles', '2026-12-26T16:00:00Z', TRUE,  '2026-12-02T00:00:00Z'),
		('u-disabled', 'aerial', 'ch1', '',       '0 8 * * *', 'same', 'America/Los_Angeles', '2026-12-26T16:00:00Z', FALSE, '2026-11-30T00:00:00Z')`
	_, err = conn.Exec(t.Context(), seedSQL)
	require.NoError(t, err, "seed cron schedules")

	// Seed enabled untitled schedule with a multi-KB poorly compressible prompt.
	_, err = conn.Exec(t.Context(),
		`INSERT INTO cron_schedules (id, agent, target_id, title_prefix, cron_expr, prompt, timezone, next_run_at, enabled, created_at)
		 VALUES ('u-long', 'aerial', 'ch1', '', '0 7 * * *', $1, 'America/Los_Angeles', '2026-12-26T15:00:00Z', TRUE, '2026-12-01T00:00:00Z')`,
		longPrompt,
	)
	require.NoError(t, err, "seed long untitled cron schedule")

	// Apply the deduplication + unique-index migration only.
	postCmd := exec.CommandContext(t.Context(), pg.atlasBin,
		"migrate", "apply",
		"--dir", "file://migrations",
		"--url", pg.aerialURL,
		"1",
	)
	postCmd.Dir = pg.dbDir
	postOut, postErr := postCmd.CombinedOutput()
	require.NoError(t, postErr, "migration 20261225191645 failed:\n%s", string(postOut))

	wantEnabled := map[string]bool{
		"t-old":      true,
		"t-dup-new":  false,
		"t-z-tie":    false,
		"t-tz-diff":  true,
		"t-disabled": false,
		"u-old":      true,
		"u-dup-new":  false,
		"u-diff":     true,
		"u-disabled": false,
		"u-long":     true,
	}
	rows, err := conn.Query(t.Context(), `SELECT id, enabled FROM cron_schedules`)
	require.NoError(t, err)
	defer rows.Close()
	gotEnabled := make(map[string]bool, len(wantEnabled))
	for rows.Next() {
		var id string
		var enabled bool
		require.NoError(t, rows.Scan(&id, &enabled))
		gotEnabled[id] = enabled
	}
	require.NoError(t, rows.Err())
	require.Equal(t, wantEnabled, gotEnabled, "unexpected enabled flags after migration")

	for _, idxName := range []string{"uq_cron_schedules_active_titled", "uq_cron_schedules_active_untitled"} {
		var exists bool
		err := conn.QueryRow(t.Context(), `SELECT EXISTS (SELECT 1 FROM pg_indexes WHERE tablename = 'cron_schedules' AND indexname = $1)`, idxName).Scan(&exists)
		require.NoError(t, err, "check index %s", idxName)
		require.True(t, exists, "expected unique index %s to exist", idxName)
	}
}

func resolvePostgresBinDir(t *testing.T) string {
	t.Helper()

	candidates := []string{
		"/usr/lib/postgresql/19/bin",
		"/usr/lib/postgresql/18/bin",
	}
	if out, err := exec.CommandContext(t.Context(), "pg_config", "--bindir").Output(); err == nil {
		if dir := strings.TrimSpace(string(out)); dir != "" {
			candidates = append(candidates, dir)
		}
	}

	for _, dir := range candidates {
		if isExecutable(filepath.Join(dir, "initdb")) && isExecutable(filepath.Join(dir, "pg_ctl")) {
			return dir
		}
	}
	require.FailNowf(t, "postgres binaries not found",
		"PostgreSQL 19 (or 18) server binaries (initdb, pg_ctl) not found in %v", candidates)
	return ""
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

func runPGTool(t *testing.T, binDir, name string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), filepath.Join(binDir, name), args...)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s %s failed:\n%s", name, strings.Join(args, " "), string(out))
}

func pgURL(user, db, sockDir string) string {
	u := url.URL{
		Scheme:   "postgres",
		User:     url.User(user),
		Path:     "/" + db,
		RawQuery: url.Values{"host": {sockDir}, "sslmode": {"disable"}}.Encode(),
	}
	return u.String()
}

func execPG(t *testing.T, dsn, sql string) {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), dsn)
	require.NoError(t, err, "connect to postgres %s", dsn)
	defer func() {
		require.NoError(t, conn.Close(context.Background()))
	}()
	_, err = conn.Exec(t.Context(), sql)
	require.NoError(t, err, "exec sql:\n%s", sql)
}
