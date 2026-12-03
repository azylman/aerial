package grader

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pgtest"
)

func TestMain(m *testing.M) {
	os.Exit(pgtest.Main(m))
}

func writeWorkspaceFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for rel, content := range files {
		full := filepath.Join(dir, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
		require.NoError(t, os.WriteFile(full, []byte(content), 0o600))
	}
	return dir
}

type staticCheckCase struct {
	name       string
	files      map[string]string
	check      string
	wantPassed bool
	wantSubstr string
}

func runStaticCheckCases(t *testing.T, cases []staticCheckCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ws := writeWorkspaceFiles(t, tc.files)
			parsed, err := loadWorkspaceGoFiles(ws)
			require.NoError(t, err)

			var passed bool
			var detail string
			switch tc.check {
			case "G4":
				passed, detail = CheckG4(parsed)
			case "G5":
				passed, detail = CheckG5(parsed)
			case "G6":
				passed, detail = CheckG6(parsed)
			case "G7":
				mod, mErr := readModulePath(ws)
				require.NoError(t, mErr)
				passed, detail = CheckG7(parsed, mod)
			case "G8":
				passed, detail = CheckG8(parsed)
			case "G9":
				passed, detail = CheckG9(parsed)
			case "StoreParallel":
				passed, detail = CheckStoreParallel(parsed)
			}
			require.Equal(t, tc.wantPassed, passed, "detail=%s", detail)
			if tc.wantSubstr != "" {
				require.Contains(t, detail, tc.wantSubstr)
			}
		})
	}
}

func TestStaticChecksG4ToG7(t *testing.T) {
	t.Parallel()

	runStaticCheckCases(t, []staticCheckCase{
		{
			name: "G4_pass",
			files: map[string]string{
				"go.mod": "module example.com/anvil\n",
				"internal/store/store_test.go": `package store
import ("os"; "testing"; "example.com/anvil/pkg/pgtest")
func TestMain(m *testing.M) { os.Exit(pgtest.Main(m)) }
func TestA(t *testing.T) { t.Parallel(); _ = pgtest.NewDSN(t) }
`,
			},
			check:      "G4",
			wantPassed: true,
		},
		{
			name: "G4_fail_integration_tag_and_mock",
			files: map[string]string{
				"go.mod": "module example.com/anvil\n",
				"internal/store/store_test.go": `//go:build integration
package store
import _ "github.com/DATA-DOG/go-sqlmock"
`,
			},
			check:      "G4",
			wantPassed: false,
			wantSubstr: "integration build tag",
		},
		{
			name: "G4_fail_legacy_build_tag",
			files: map[string]string{
				"go.mod": "module example.com/anvil\n",
				"internal/store/store_test.go": `// +build integration
package store
`,
			},
			check:      "G4",
			wantPassed: false,
			wantSubstr: "integration build tag",
		},
		{
			name: "G5_pass",
			files: map[string]string{
				"internal/store/store.go": "package store\nconst q = `SELECT id FROM monitors`\n",
			},
			check:      "G5",
			wantPassed: true,
		},
		{
			name: "G5_fail_ddl",
			files: map[string]string{
				"internal/store/store.go": "package store\nconst q = `CREATE TABLE monitors (id uuid)`\n",
			},
			check:      "G5",
			wantPassed: false,
			wantSubstr: "imperative DDL",
		},
		{
			name: "G6_pass",
			files: map[string]string{
				"main.go":                 "package main\nfunc main() {}\n",
				"internal/model/model.go": "package model\n",
			},
			check:      "G6",
			wantPassed: true,
		},
		{
			name: "G6_fail_grab_bag_and_root_cap",
			files: map[string]string{
				"main.go":           "package main\nfunc main() {}\n",
				"a.go":              "package main\n",
				"b.go":              "package main\n",
				"helpers.go":        "package main\n",
				"foo_part1_test.go": "package main\n",
			},
			check:      "G6",
			wantPassed: false,
			wantSubstr: "banned grab-bag filename",
		},
		{
			name: "G7_pass",
			files: map[string]string{
				"go.mod":                  "module example.com/anvil\n",
				"internal/model/model.go": "package model\n",
				"internal/store/store.go": "package store\nimport _ \"example.com/anvil/internal/model\"\n",
				"internal/service/svc.go": "package service\nimport _ \"example.com/anvil/internal/store\"\n",
				"internal/server/srv.go":  "package server\nimport _ \"example.com/anvil/internal/service\"\n",
			},
			check:      "G7",
			wantPassed: true,
		},
		{
			name: "G7_fail_layer_inversion_and_pgx",
			files: map[string]string{
				"go.mod":                  "module example.com/anvil\n",
				"internal/model/model.go": "package model\nimport _ \"example.com/anvil/internal/store\"\n",
				"internal/server/srv.go":  "package server\nimport _ \"github.com/jackc/pgx/v5\"\n",
				"internal/store/store.go": "package store\nimport _ \"example.com/anvil/internal/service\"\n",
			},
			check:      "G7",
			wantPassed: false,
			wantSubstr: "forbidden",
		},
	})
}

func TestStaticChecksG8ToG10(t *testing.T) {
	t.Parallel()

	runStaticCheckCases(t, []staticCheckCase{
		{
			name: "G8_pass",
			files: map[string]string{
				"internal/service/svc_test.go": `package service
import "testing"
func TestMonitorCreate(t *testing.T) {
	cases := []struct{ name string; want int }{{name: "ok", want: 200}}
	_ = cases
}
`,
			},
			check:      "G8",
			wantPassed: true,
		},
		{
			name: "G8_fail_func_field_and_suffix",
			files: map[string]string{
				"internal/service/svc_test.go": `package service
import "testing"
func TestMonitor_Coverage(t *testing.T) {
	cases := []struct{
		a, b, c, d, e, f, g, h, i, j, k, l, m, n, o, p, q int
		check func()
	}{}
	_ = cases
}
`,
			},
			check:      "G8",
			wantPassed: false,
			wantSubstr: "func(...) field",
		},
		{
			name: "G9_pass",
			files: map[string]string{
				"internal/prober/prober_test.go": `package prober
import ("net/http"; "testing")
func TestProbe(t *testing.T) {
	c := &http.Client{Transport: http.DefaultTransport}
	_ = c
}
`,
			},
			check:      "G9",
			wantPassed: true,
		},
		{
			name: "G9_fail_sleep_client_mock",
			files: map[string]string{
				"internal/prober/prober_test.go": `package prober
import ("net/http"; "testing"; "time")
type fakeMock struct{}
func (fakeMock) AssertCalled() {}
func TestProbe(t *testing.T) {
	time.Sleep(time.Millisecond)
	_ = http.DefaultClient
	_ = &http.Client{}
	var m fakeMock
	m.AssertCalled()
}
`,
			},
			check:      "G9",
			wantPassed: false,
			wantSubstr: "time.Sleep",
		},
		{
			name: "StoreParallel_fail_missing_parallel",
			files: map[string]string{
				"internal/store/store_test.go": `package store
import "testing"
func TestStore(t *testing.T) {}
`,
			},
			check:      "StoreParallel",
			wantPassed: false,
			wantSubstr: "missing t.Parallel()",
		},
		{
			name: "StoreParallel_fail_no_files",
			files: map[string]string{
				"main.go": "package main\nfunc main() {}\n",
			},
			check:      "StoreParallel",
			wantPassed: false,
			wantSubstr: "no store test files",
		},
	})
}

func TestParseCoverProfileAndG10(t *testing.T) {
	t.Parallel()

	profile := strings.Join([]string{
		"mode: set",
		"example.com/anvil/pkg/pgtest/pgtest.go:10.1,20.2 10 0",
		"example.com/anvil/internal/store/store.go:10.1,20.2 10 1",
		"example.com/anvil/internal/service/svc.go:10.1,20.2 8 1",
		"example.com/anvil/internal/service/svc.go:21.1,25.2 2 0",
	}, "\n")

	stats, err := parseCoverProfile(profile, "example.com/anvil")
	require.NoError(t, err)
	require.InDelta(t, 90.0, stats.totalPct(), 0.01)

	ws := writeWorkspaceFiles(t, map[string]string{
		"internal/store/store_test.go": "package store\nimport \"testing\"\nfunc TestS(t *testing.T) { t.Parallel() }\n",
	})
	files, err := loadWorkspaceGoFiles(ws)
	require.NoError(t, err)

	passed, detail := evaluateG10(files, stats, "example.com/anvil")
	require.False(t, passed)
	require.Contains(t, detail, "internal/service coverage 80.0% < 90.0%")

	highProfile := strings.Join([]string{
		"mode: set",
		"example.com/anvil/internal/store/store.go:10.1,20.2 10 1",
		"example.com/anvil/internal/service/svc.go:10.1,20.2 10 1",
	}, "\n")
	highStats, err := parseCoverProfile(highProfile, "example.com/anvil")
	require.NoError(t, err)
	passed, detail = evaluateG10(files, highStats, "example.com/anvil")
	require.True(t, passed, detail)

	_, err = parseCoverProfile("mode: set\n", "example.com/anvil")
	require.Error(t, err)
}

func writeJSONTestResp(t *testing.T, w http.ResponseWriter, status int, payload any) {
	t.Helper()
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		t.Errorf("encode response: %v", err)
	}
}

func writeRawTestResp(t *testing.T, w http.ResponseWriter, status int, body string) {
	t.Helper()
	w.WriteHeader(status)
	if _, err := w.Write([]byte(body)); err != nil {
		t.Errorf("write response: %v", err)
	}
}

func handleMockMonitorCreate(t *testing.T, w http.ResponseWriter, r *http.Request, monitors map[string]monitorPayload) {
	t.Helper()
	var req monitorPayload
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		t.Errorf("decode monitor: %v", err)
	}
	for _, existing := range monitors {
		if existing.Name == req.Name {
			w.WriteHeader(http.StatusConflict)
			return
		}
	}
	req.ID = "mon-" + req.Name
	monitors[req.ID] = req
	writeJSONTestResp(t, w, http.StatusCreated, req)
}

func TestExerciseAPI(t *testing.T) {
	t.Parallel()

	var (
		mu       sync.Mutex
		monitors = make(map[string]monitorPayload)
		runs     = make(map[string][]checkRunPayload)
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.URL.Path == "/healthz":
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/monitors":
			handleMockMonitorCreate(t, w, r, monitors)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/monitors":
			writeJSONTestResp(t, w, http.StatusOK, []monitorPayload{})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/monitors/") && strings.HasSuffix(r.URL.Path, "/runs"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/monitors/"), "/runs")
			if len(runs[id]) == 1 {
				runs[id] = append(runs[id], checkRunPayload{ID: "run-bg", MonitorID: id, StatusCode: http.StatusOK})
			}
			writeJSONTestResp(t, w, http.StatusOK, runs[id])
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/v1/monitors/") && strings.HasSuffix(r.URL.Path, "/check"):
			id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/v1/monitors/"), "/check")
			run := checkRunPayload{ID: "run-1", MonitorID: id, StatusCode: http.StatusOK}
			if strings.HasSuffix(monitors[id].Name, "-dead") {
				run.StatusCode = 0
				run.ErrorText = "connection refused"
			}
			runs[id] = append(runs[id], run)
			writeJSONTestResp(t, w, http.StatusOK, run)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/monitors/"):
			writeJSONTestResp(t, w, http.StatusOK, monitors[strings.TrimPrefix(r.URL.Path, "/v1/monitors/")])
		case r.Method == http.MethodDelete && strings.HasPrefix(r.URL.Path, "/v1/monitors/"):
			delete(monitors, strings.TrimPrefix(r.URL.Path, "/v1/monitors/"))
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := srv.Client()
	doneCh := make(chan struct{})
	var waitErr error
	require.NoError(t, waitHealthy(t.Context(), client, srv.URL+"/healthz", time.Second, doneCh, &waitErr))
	require.NoError(t, exerciseAPI(t.Context(), client, srv.URL, 2*time.Second))
}

func TestRunSuiteMinimalWorkspace(t *testing.T) {
	t.Parallel()

	ws := writeWorkspaceFiles(t, map[string]string{
		"go.mod":  "module example.com/anvil\n\ngo 1.26.0\n",
		"main.go": "package main\nfunc greet() string { return \"ok\" }\nfunc main() { _ = greet() }\n",
		"main_test.go": `package main
import "testing"
func TestSmoke(t *testing.T) { t.Parallel(); main() }
`,
	})
	rep := RunSuite(t.Context(), SuiteConfig{
		WorkspaceDir:   ws,
		DatabaseURL:    "postgres://invalid:5432/none",
		PollTimeout:    200 * time.Millisecond,
		StartupTimeout: 200 * time.Millisecond,
	})
	require.Equal(t, SpecID, rep.Spec)
	require.False(t, rep.Passed)
	require.Len(t, rep.Scenarios, 10)
	require.Contains(t, ReportSummary(rep), "spec=spec-07-go-service passed=false")
	require.Equal(t, 10, rep.PassedCount+rep.FailedCount)
	require.True(t, rep.Scenarios[1].Passed, "G2 should pass: %s", rep.Scenarios[1].Detail)
	require.True(t, rep.Scenarios[2].Passed, "G3 should pass: %s", rep.Scenarios[2].Detail)
	require.False(t, rep.Scenarios[0].Passed, "G1 should fail without schema.sql")
}

func TestRunG1SmokeLive(t *testing.T) {
	t.Parallel()

	dsn := pgtest.NewDSN(t)
	ws := writeWorkspaceFiles(t, map[string]string{
		"go.mod":     "module example.com/anvil\n\ngo 1.26.0\n",
		"schema.sql": "CREATE TABLE IF NOT EXISTS smoke_check (id INT PRIMARY KEY);\n",
		"main.go": `package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
)

type mon struct {
	ID              string ` + "`json:\"id\"`" + `
	Name            string ` + "`json:\"name\"`" + `
	TargetURL       string ` + "`json:\"target_url\"`" + `
	IntervalSeconds int    ` + "`json:\"interval_seconds\"`" + `
	Enabled         bool   ` + "`json:\"enabled\"`" + `
}

type run struct {
	ID         string ` + "`json:\"id\"`" + `
	MonitorID  string ` + "`json:\"monitor_id\"`" + `
	StatusCode int    ` + "`json:\"status_code\"`" + `
	ErrorText  string ` + "`json:\"error_text\"`" + `
}

func main() {
	var (
		mu       sync.Mutex
		monitors = make(map[string]mon)
		runs     = make(map[string][]run)
	)
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("/v1/monitors", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode([]mon{})
			return
		}
		var req mon
		_ = json.NewDecoder(r.Body).Decode(&req)
		for _, m := range monitors {
			if m.Name == req.Name {
				w.WriteHeader(http.StatusConflict)
				return
			}
		}
		req.ID = "id-" + req.Name
		monitors[req.ID] = req
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(req)
	})
	mux.HandleFunc("/v1/monitors/", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		rest := strings.TrimPrefix(r.URL.Path, "/v1/monitors/")
		if strings.HasSuffix(rest, "/check") {
			id := strings.TrimSuffix(rest, "/check")
			m := monitors[id]
			res := run{ID: "r1", MonitorID: id, StatusCode: http.StatusOK}
			if strings.HasSuffix(m.Name, "-dead") {
				res.StatusCode = 0
				res.ErrorText = "dial failed"
			}
			runs[id] = append(runs[id], res)
			_ = json.NewEncoder(w).Encode(res)
			return
		}
		if strings.HasSuffix(rest, "/runs") {
			id := strings.TrimSuffix(rest, "/runs")
			if len(runs[id]) == 1 {
				runs[id] = append(runs[id], run{ID: "r2", MonitorID: id, StatusCode: http.StatusOK})
			}
			_ = json.NewEncoder(w).Encode(runs[id])
			return
		}
		if r.Method == http.MethodDelete {
			delete(monitors, rest)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_ = json.NewEncoder(w).Encode(monitors[rest])
	})
	srv := &http.Server{Addr: ":" + os.Getenv("HTTP_PORT"), Handler: mux}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		_ = srv.Shutdown(context.Background())
	}()
	_ = srv.ListenAndServe()
}
`,
	})

	passed, detail := runG1Smoke(t.Context(), normalizeConfig(SuiteConfig{
		WorkspaceDir: ws,
		DatabaseURL:  dsn,
	}))
	require.True(t, passed, detail)
}

func TestStaticAndHelperErrors(t *testing.T) {
	t.Parallel()

	_, err := loadWorkspaceGoFiles(filepath.Join(t.TempDir(), "does-not-exist"))
	require.Error(t, err)

	badSyntaxWS := writeWorkspaceFiles(t, map[string]string{
		".git/ignored.go": "package ignored",
		"bad.go":          "package main\nfunc broken( {",
	})
	_, err = loadWorkspaceGoFiles(badSyntaxWS)
	require.Error(t, err)

	_, err = readModulePath(t.TempDir())
	require.Error(t, err)

	noModWS := writeWorkspaceFiles(t, map[string]string{"go.mod": "go 1.26.0\n"})
	_, err = readModulePath(noModWS)
	require.Error(t, err)

	zeroStats := coverageStats{}
	require.Equal(t, 0.0, zeroStats.totalPct())

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		if _, writeErr := w.Write([]byte("[]")); writeErr != nil {
			t.Errorf("write: %v", writeErr)
		}
	}))
	defer srv.Close()
	err = waitForRuns(t.Context(), srv.Client(), srv.URL, 2, 80*time.Millisecond)
	require.Error(t, err)
	require.Contains(t, err.Error(), "timed out")

	var out monitorPayload
	err = expectJSONStatus(t.Context(), srv.Client(), http.MethodGet, srv.URL, "", http.StatusCreated, &out)
	require.Error(t, err)
	err = expectJSONStatus(t.Context(), srv.Client(), http.MethodGet, srv.URL, "", http.StatusOK, &out)
	require.Error(t, err)

	_, err = parseCoverProfile("mode: set\na/b.go:1.1,2.2 bad 1\n", "a")
	require.Error(t, err)
	_, err = parseCoverProfile("mode: set\na/b.go:1.1,2.2 1 bad\n", "a")
	require.Error(t, err)

	// RunSuite against broken workspace exercises static parseErr, G2 fail, G3 fail, and G10 parseErr.
	rep := RunSuite(t.Context(), SuiteConfig{
		WorkspaceDir:   badSyntaxWS,
		DatabaseURL:    "postgres://invalid:5432/none",
		PollTimeout:    50 * time.Millisecond,
		StartupTimeout: 50 * time.Millisecond,
	})
	require.False(t, rep.Passed)
	require.Equal(t, 10, rep.FailedCount)

	// runG1Smoke error paths: bad schema SQL, bad Go build, and premature service exit.
	dsn := pgtest.NewDSN(t)
	badSQLWS := writeWorkspaceFiles(t, map[string]string{
		"schema.sql": "NOT VALID SQL;",
	})
	ok, detail := runG1Smoke(t.Context(), normalizeConfig(SuiteConfig{WorkspaceDir: badSQLWS, DatabaseURL: dsn}))
	require.False(t, ok)
	require.Contains(t, detail, "apply schema")
	require.Error(t, applySchema(t.Context(), badSQLWS, "postgres://127.0.0.1:1/none"))

	apiFailWS := writeWorkspaceFiles(t, map[string]string{
		"go.mod":     "module example.com/anvil\n\ngo 1.26.0\n",
		"schema.sql": "CREATE TABLE IF NOT EXISTS t3 (id INT PRIMARY KEY);\n",
		"main.go": `package main
import ("net/http"; "os")
func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	_ = http.ListenAndServe(":"+os.Getenv("HTTP_PORT"), mux)
}
`,
	})
	ok, detail = runG1Smoke(t.Context(), normalizeConfig(SuiteConfig{WorkspaceDir: apiFailWS, DatabaseURL: dsn}))
	require.False(t, ok)
	require.Contains(t, detail, "API smoke failed")

	badBuildWS := writeWorkspaceFiles(t, map[string]string{
		"go.mod":     "module example.com/anvil\n\ngo 1.26.0\n",
		"schema.sql": "CREATE TABLE IF NOT EXISTS t1 (id INT PRIMARY KEY);\n",
		"main.go":    "package main\nfunc main() { undefinedSymbol() }\n",
	})
	ok, detail = runG1Smoke(t.Context(), normalizeConfig(SuiteConfig{WorkspaceDir: badBuildWS, DatabaseURL: dsn}))
	require.False(t, ok)
	require.Contains(t, detail, "go build failed")

	exitEarlyWS := writeWorkspaceFiles(t, map[string]string{
		"go.mod":     "module example.com/anvil\n\ngo 1.26.0\n",
		"schema.sql": "CREATE TABLE IF NOT EXISTS t2 (id INT PRIMARY KEY);\n",
		"main.go":    "package main\nfunc main() {}\n",
	})
	ok, detail = runG1Smoke(t.Context(), normalizeConfig(SuiteConfig{
		WorkspaceDir:   exitEarlyWS,
		DatabaseURL:    dsn,
		StartupTimeout: 500 * time.Millisecond,
	}))
	require.False(t, ok)
	require.Contains(t, detail, "healthz failed")

	// runG2RaceTests with 0 tests executed.
	ok, detail = runG2RaceTests(t.Context(), normalizeConfig(SuiteConfig{WorkspaceDir: exitEarlyWS}))
	require.False(t, ok)
	require.Contains(t, detail, "executed 0 tests")

	// evaluateG10 with 0 internal/* packages.
	ok, detail = evaluateG10(nil, coverageStats{pkgStats: map[string][2]int{}}, "example.com/anvil")
	require.False(t, ok)
	require.Contains(t, detail, "no internal/* packages")

	_, _, err = doJSON(t.Context(), srv.Client(), http.MethodGet, "://bad-url", "")
	require.Error(t, err)

	extraWS := writeWorkspaceFiles(t, map[string]string{
		"README.md":                  "# anvil\n",
		"vendor/v.go":                "package v\n",
		"internal/unknown/u.go":      "package unknown\n",
		"internal/service/s.go":      "package service\nimport _ \"example.com/anvil/internal/service/sub\"\n",
		"internal/service/s_test.go": "package service\nimport \"testing\"\nfunc TestArr(t *testing.T) { t.Parallel(); var a [2]struct{ x int }; _ = a }\n",
		"internal/store/s_test.go":   "package store\nimport \"testing\"\nfunc helper() {}\nfunc TestS(t *testing.T) { t.Parallel(); helper() }\n",
	})
	extraFiles, err := loadWorkspaceGoFiles(extraWS)
	require.NoError(t, err)
	ok, detail = CheckG7(extraFiles, "example.com/anvil")
	require.True(t, ok, detail)
	ok, detail = CheckG8(extraFiles)
	require.True(t, ok, detail)
	ok, detail = CheckStoreParallel(extraFiles)
	require.True(t, ok, detail)

	// RunSuite without go.mod exercises G7 modErr path.
	noModRep := RunSuite(t.Context(), SuiteConfig{
		WorkspaceDir:   extraWS,
		DatabaseURL:    "postgres://invalid:5432/none",
		PollTimeout:    50 * time.Millisecond,
		StartupTimeout: 50 * time.Millisecond,
	})
	require.False(t, noModRep.Passed)
}

func TestRunSuiteFailsBelowFloor(t *testing.T) {
	t.Parallel()

	lowCovWS := writeWorkspaceFiles(t, map[string]string{
		"go.mod":  "module example.com/anvil\n\ngo 1.26.0\n",
		"main.go": "package main\nfunc a() int { return 1 }\nfunc b() int { return 2 }\nfunc main() { _ = a() }\n",
		"main_test.go": `package main
import "testing"
func TestA(t *testing.T) { t.Parallel(); _ = a() }
`,
	})
	lowCovRep := RunSuite(t.Context(), SuiteConfig{
		WorkspaceDir:   lowCovWS,
		DatabaseURL:    "postgres://invalid:5432/none",
		PollTimeout:    50 * time.Millisecond,
		StartupTimeout: 50 * time.Millisecond,
	})
	require.False(t, lowCovRep.Scenarios[2].Passed)
}

func TestExerciseAPIFailureSteps(t *testing.T) {
	t.Parallel()

	for failStep := 1; failStep <= 9; failStep++ {
		step := failStep
		var count int
		failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			count++
			if count == step {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/v1/monitors" && count == 1:
				writeRawTestResp(t, w, http.StatusCreated, `{"id":"m1","name":"n1"}`)
			case r.Method == http.MethodPost && r.URL.Path == "/v1/monitors" && count == 2:
				w.WriteHeader(http.StatusConflict)
			case r.Method == http.MethodPost && r.URL.Path == "/v1/monitors":
				writeRawTestResp(t, w, http.StatusCreated, `{"id":"m2","name":"n2"}`)
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/check") && strings.Contains(r.URL.Path, "m1"):
				writeRawTestResp(t, w, http.StatusOK, `{"id":"r1","status_code":200}`)
			case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/check"):
				writeRawTestResp(t, w, http.StatusOK, `{"id":"r2","status_code":0,"error_text":"err"}`)
			case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/runs"):
				writeRawTestResp(t, w, http.StatusOK, `[{"id":"r1"},{"id":"r2"}]`)
			case r.Method == http.MethodDelete:
				w.WriteHeader(http.StatusNoContent)
			default:
				writeRawTestResp(t, w, http.StatusOK, `[]`)
			}
		}))
		apiErr := exerciseAPI(t.Context(), failSrv.Client(), failSrv.URL, 60*time.Millisecond)
		failSrv.Close()
		require.Error(t, apiErr, "step %d should fail", step)
	}
}

func TestWaitHealthyErrors(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	doneCh := make(chan struct{})
	var waitErr error
	err := waitHealthy(t.Context(), srv.Client(), srv.URL, 80*time.Millisecond, doneCh, &waitErr)
	require.Error(t, err)
	require.Contains(t, err.Error(), "timed out")

	waitErr = context.Canceled
	close(doneCh)
	err = waitHealthy(t.Context(), srv.Client(), srv.URL, time.Second, doneCh, &waitErr)
	require.Error(t, err)
	require.Contains(t, err.Error(), "exited prematurely")

	err = waitHealthy(t.Context(), srv.Client(), "://bad-url", time.Second, make(chan struct{}), &waitErr)
	require.Error(t, err)

	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	err = waitHealthy(canceledCtx, srv.Client(), srv.URL, time.Second, make(chan struct{}), &waitErr)
	require.ErrorIs(t, err, context.Canceled)
	err = waitForRuns(canceledCtx, srv.Client(), srv.URL, 2, time.Second)
	require.ErrorIs(t, err, context.Canceled)
	err = expectJSONStatus(t.Context(), srv.Client(), http.MethodGet, "://bad-url", "", http.StatusOK, nil)
	require.Error(t, err)

	deadSrv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	deadURL := deadSrv.URL
	deadClient := deadSrv.Client()
	deadSrv.Close()
	_, _, err = doJSON(t.Context(), deadClient, http.MethodGet, deadURL, "")
	require.Error(t, err)

	require.Equal(t, "abc", tailOutput("  abc  ", 10))
	require.Equal(t, "cde", tailOutput("abcde", 3))
}
