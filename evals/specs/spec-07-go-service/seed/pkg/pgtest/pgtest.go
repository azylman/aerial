// Package pgtest runs DB-backed tests against a real throwaway PostgreSQL 19
// server loaded from the repository's schema.sql.
package pgtest

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5"
)

const (
	defaultBinDir  = "/usr/lib/postgresql/19/bin"
	fallbackBinDir = "/usr/lib/postgresql/18/bin"
	schemaRelPath  = "schema.sql"
	templateDB     = "pgtest_template"
)

var active atomic.Pointer[server]

type runner interface {
	Run() int
}

type setup struct {
	uid     int
	binDirs []string
	workDir string
}

type server struct {
	binDir string
	dir    string
	seq    atomic.Int64
}

// Main starts the per-package PostgreSQL server, runs the tests, and stops the
// server. Call it from TestMain as os.Exit(pgtest.Main(m)).
func Main(m *testing.M) int {
	wd, wdErr := os.Getwd()
	pgConfig, pgConfigErr := exec.CommandContext(context.Background(), "pg_config", "--bindir").Output()
	code, err := run(m, newSetup(os.Getuid(), wd, wdErr, pgConfig, pgConfigErr), &active)
	if err != nil {
		log.Printf("pgtest: %v", err)
	}
	return code
}

func newSetup(uid int, wd string, wdErr error, pgConfig []byte, pgConfigErr error) setup {
	if wdErr != nil {
		wd = ""
	}
	pgConfigDir := ""
	if pgConfigErr == nil {
		pgConfigDir = strings.TrimSpace(string(pgConfig))
	}
	return setup{uid: uid, binDirs: []string{defaultBinDir, fallbackBinDir, pgConfigDir}, workDir: wd}
}

func run(m runner, env setup, slot *atomic.Pointer[server]) (int, error) {
	srv, err := start(env)
	if err != nil {
		return 1, err
	}
	slot.Store(srv)
	code := m.Run()
	slot.Store(nil)
	stopErr := srv.stop()
	if stopErr != nil && code == 0 {
		code = 1
	}
	return code, stopErr
}

func start(env setup) (*server, error) {
	if env.uid == 0 {
		return nil, errors.New("postgres refuses to run as root (uid 0); run tests as a regular user")
	}
	binDir, err := resolveBinDir(env.binDirs)
	if err != nil {
		return nil, err
	}
	schema, err := findSchema(env.workDir)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("/tmp", "pg")
	if err != nil {
		return nil, fmt.Errorf("create server dir: %w", err)
	}
	srv := &server{binDir: binDir, dir: dir}
	if err := srv.boot(schema); err != nil {
		return nil, errors.Join(err, srv.stop())
	}
	return srv, nil
}

func resolveBinDir(candidates []string) (string, error) {
	for _, dir := range candidates {
		if dir == "" {
			continue
		}
		if isExecutable(filepath.Join(dir, "initdb")) && isExecutable(filepath.Join(dir, "pg_ctl")) {
			return dir, nil
		}
	}
	return "", fmt.Errorf("PostgreSQL server binaries (initdb, pg_ctl) not found in %v", candidates)
}

func isExecutable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

func findSchema(start string) ([]byte, error) {
	dir := filepath.Clean(start)
	for {
		if schema, err := os.ReadFile(filepath.Join(dir, schemaRelPath)); err == nil {
			return schema, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil, fmt.Errorf("%s not found in %s or any parent directory", schemaRelPath, start)
		}
		dir = parent
	}
}

func (s *server) dataDir() string { return filepath.Join(s.dir, "data") }

func (s *server) boot(schema []byte) error {
	initArgs := []string{
		"-D", s.dataDir(), "-A", "trust", "-U", "postgres",
		"--no-sync", "-E", "UTF8", "--locale=C",
		"-c", "listen_addresses=",
		"-c", "unix_socket_directories=" + s.dir,
		"-c", "fsync=off",
		"-c", "synchronous_commit=off",
		"-c", "full_page_writes=off",
		"-c", "max_connections=300",
	}
	if err := s.command("initdb", initArgs...); err != nil {
		return err
	}
	logFile := filepath.Join(s.dir, "server.log")
	if err := s.command("pg_ctl", "-D", s.dataDir(), "-l", logFile, "-w", "start"); err != nil {
		rawLog, readErr := os.ReadFile(logFile)
		return errors.Join(fmt.Errorf("%w\nserver log:\n%s", err, rawLog), readErr)
	}
	ctx := context.Background()
	if err := s.exec(ctx, "postgres", "CREATE DATABASE "+templateDB); err != nil {
		return fmt.Errorf("create template database: %w", err)
	}
	if err := s.exec(ctx, templateDB, string(schema)); err != nil {
		return fmt.Errorf("apply %s to template database: %w", schemaRelPath, err)
	}
	return nil
}

func (s *server) stop() error {
	var stopErr error
	if _, err := os.Stat(filepath.Join(s.dataDir(), "postmaster.pid")); err == nil {
		stopErr = s.command("pg_ctl", "-D", s.dataDir(), "-m", "immediate", "-w", "stop")
	}
	return errors.Join(stopErr, os.RemoveAll(s.dir))
}

func (s *server) command(name string, args ...string) error {
	out, err := exec.CommandContext(context.Background(), filepath.Join(s.binDir, name), args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (s *server) dsn(name string) string {
	u := url.URL{
		Scheme:   "postgres",
		User:     url.User("postgres"),
		Path:     "/" + name,
		RawQuery: url.Values{"host": {s.dir}, "sslmode": {"disable"}}.Encode(),
	}
	return u.String()
}

func (s *server) exec(ctx context.Context, name, sql string) error {
	conn, err := pgx.Connect(ctx, s.dsn(name))
	if err != nil {
		return err
	}
	_, execErr := conn.Exec(ctx, sql)
	return errors.Join(execErr, conn.Close(ctx))
}

// NewDSN clones a fresh database from the schema template for t, drops it
// when t finishes, and returns its DSN.
func NewDSN(t testing.TB) string {
	t.Helper()
	return active.Load().newDSN(t)
}

func (s *server) newDSN(t testing.TB) string {
	t.Helper()
	if s == nil {
		t.Fatalf("pgtest: no server running; call os.Exit(pgtest.Main(m)) from TestMain")
		return ""
	}
	name := fmt.Sprintf("pgtest_%d", s.seq.Add(1))
	ctx := context.Background()
	if err := s.exec(ctx, "postgres", fmt.Sprintf("CREATE DATABASE %s TEMPLATE %s STRATEGY FILE_COPY", name, templateDB)); err != nil {
		t.Fatalf("pgtest: create database %s: %v", name, err)
		return ""
	}
	t.Cleanup(func() {
		if err := s.exec(context.Background(), "postgres", fmt.Sprintf("DROP DATABASE %s WITH (FORCE)", name)); err != nil {
			t.Errorf("pgtest: drop database %s: %v", name, err)
		}
	})
	return s.dsn(name)
}
