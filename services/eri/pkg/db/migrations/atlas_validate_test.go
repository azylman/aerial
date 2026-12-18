package migrations_test

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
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

func TestMigrationReplayAndSchemaParity(t *testing.T) {
	t.Parallel()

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

	aerialURL := pgURL("aerial", "aerial", sockDir)

	// Replay the full migration chain from scratch as the unprivileged aerial role (without --allow-dirty).
	applyCmd := exec.CommandContext(t.Context(), atlasBin,
		"migrate", "apply",
		"--dir", "file://migrations",
		"--url", aerialURL,
	)
	applyCmd.Dir = dbDir
	applyOut, applyErr := applyCmd.CombinedOutput()
	require.NoError(t, applyErr, "atlas migrate apply failed:\n%s", string(applyOut))

	// Verify schema parity between the migrated database and declarative schema.sql.
	devURL := pgURL("postgres", "atlas_dev", sockDir)
	diffCmd := exec.CommandContext(t.Context(), atlasBin,
		"schema", "diff",
		"--from", aerialURL,
		"--to", "file://schema.sql",
		"--dev-url", devURL,
		"--exclude", "atlas_schema_revisions",
	)
	diffCmd.Dir = dbDir
	diffOut, diffErr := diffCmd.CombinedOutput()
	require.NoError(t, diffErr, "atlas schema diff failed:\n%s", string(diffOut))
	require.Equal(t, "Schemas are synced, no changes to be made.", strings.TrimSpace(string(diffOut)),
		"drift detected between replayed migrations and schema.sql:\n%s", string(diffOut))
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
