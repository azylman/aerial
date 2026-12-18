package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckNoImperativeDDL(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		relPath     string
		content     string
		writeFile   bool
		expectCount int
	}{
		{
			name:        "clean_go_code",
			relPath:     "services/eri/internal/server/main.go",
			content:     "package main\n\nfunc Run() {}\n",
			writeFile:   true,
			expectCount: 0,
		},
		{
			name:        "imperative_create_table",
			relPath:     "services/eri/internal/server/main.go",
			content:     "package main\n\nconst q = `CREATE TABLE users (id int)`\n",
			writeFile:   true,
			expectCount: 1,
		},
		{
			name:        "imperative_alter_table",
			relPath:     "services/eri/internal/server/main.go",
			content:     "package main\n\nfunc m() { db.Exec(\"ALTER TABLE foo ADD col text\") }\n",
			writeFile:   true,
			expectCount: 1,
		},
		{
			name:        "commented_ddl",
			relPath:     "services/eri/internal/server/main.go",
			content:     "package main\n// CREATE TABLE test (id int)\n",
			writeFile:   true,
			expectCount: 0,
		},
		{
			name:        "test_file_exempt",
			relPath:     "services/eri/internal/server/main_test.go",
			content:     "package main\n\nfunc TestX() { db.Exec(\"CREATE TABLE t (id int)\") }\n",
			writeFile:   true,
			expectCount: 0,
		},
		{
			name:        "sql_file_exempt",
			relPath:     "services/eri/pkg/db/migrations/001_init.sql",
			content:     "CREATE TABLE schema_migrations (version int);\n",
			writeFile:   true,
			expectCount: 0,
		},
		{
			name:        "nonexistent_file_skipped",
			relPath:     "services/eri/internal/server/nonexistent.go",
			content:     "",
			writeFile:   false,
			expectCount: 0,
		},
		{
			name:        "python_create_table",
			relPath:     "services/foo/main.py",
			content:     "query = 'CREATE TABLE foo (id INT)'\n",
			writeFile:   true,
			expectCount: 1,
		},
		{
			name:        "python_comment_exempt",
			relPath:     "services/foo/main.py",
			content:     "# CREATE TABLE foo (id INT)\n",
			writeFile:   true,
			expectCount: 0,
		},
		{
			name:        "ts_alter_table",
			relPath:     "services/console/ui/db.ts",
			content:     "const q = 'ALTER TABLE bar ADD COLUMN x INT';\n",
			writeFile:   true,
			expectCount: 1,
		},
		{
			name:        "ts_test_exempt",
			relPath:     "services/console/ui/db.test.ts",
			content:     "const q = 'ALTER TABLE bar ADD COLUMN x INT';\n",
			writeFile:   true,
			expectCount: 0,
		},
		{
			name:        "python_test_exempt",
			relPath:     "services/foo/test_bar.py",
			content:     "q = 'CREATE TABLE foo (id INT)'\n",
			writeFile:   true,
			expectCount: 0,
		},
		{
			name:        "scripts_py_exempt",
			relPath:     "scripts/build.py",
			content:     "q = 'CREATE TABLE foo (id INT)'\n",
			writeFile:   true,
			expectCount: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tc.writeFile {
				writeTestFile(t, dir, tc.relPath, tc.content)
			}

			require.Len(t, checkNoImperativeDDL(dir, []string{tc.relPath}), tc.expectCount)
		})
	}
}

func TestCheckSynapseZeroVanadis(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	pClean := filepath.Join(dir, "services", "synapse", "internal", "clean.go")
	pDirty := filepath.Join(dir, "services", "synapse", "internal", "dirty.go")
	require.NoError(t, os.MkdirAll(filepath.Dir(pClean), 0o755))
	require.NoError(t, os.WriteFile(pClean, []byte("package internal\n\nfunc Clean() {}\n"), 0o644))
	require.NoError(t, os.WriteFile(pDirty, []byte("package internal\n\n// calls vanadis\n"), 0o644))

	tests := []struct {
		name        string
		targets     []string
		expectCount int
	}{
		{
			name:        "clean_synapse_file",
			targets:     []string{"services/synapse/internal/clean.go"},
			expectCount: 0,
		},
		{
			name:        "vanadis_in_synapse",
			targets:     []string{"services/synapse/internal/dirty.go"},
			expectCount: 1,
		},
		{
			name:        "non_synapse_service_allowed",
			targets:     []string{"services/haro/client.go"},
			expectCount: 0,
		},
		{
			name:        "nonexistent_file_skipped",
			targets:     []string{"services/synapse/internal/missing.go"},
			expectCount: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			v := checkSynapseZeroVanadis(dir, tc.targets)
			require.Len(t, v, tc.expectCount)
		})
	}
}

func TestCheckUTF8BOM(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		writeFile   bool
		prefixBOM   bool
		expectCount int
	}{
		{
			name:        "clean_file",
			writeFile:   true,
			prefixBOM:   false,
			expectCount: 0,
		},
		{
			name:        "file_with_bom",
			writeFile:   true,
			prefixBOM:   true,
			expectCount: 1,
		},
		{
			name:        "nonexistent_file",
			writeFile:   false,
			prefixBOM:   false,
			expectCount: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tc.writeFile {
				content := []byte("package main\n")
				if tc.prefixBOM {
					content = append([]byte{0xef, 0xbb, 0xbf}, content...)
				}
				fullPath := filepath.Join(dir, "file.go")
				require.NoError(t, os.WriteFile(fullPath, content, 0o644))
			}

			v := checkUTF8BOM(dir, []string{"file.go"})
			require.Len(t, v, tc.expectCount)
		})
	}
}

func writeTestFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	full := filepath.Join(dir, rel)
	require.NoError(t, os.MkdirAll(filepath.Dir(full), 0o755))
	require.NoError(t, os.WriteFile(full, []byte(content), 0o644))
}

func TestCheckNoMainInTests(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		rel         string
		content     string
		writeFile   bool
		expectCount int
	}{
		{
			name:        "normal_eri_test",
			rel:         "services/eri/eri_test.go",
			content:     "package eri_test\n// main() in comment\nfunc TestX(t *testing.T) { runMain() }\n",
			writeFile:   true,
			expectCount: 0,
		},
		{
			name:        "direct_main_call_in_eri",
			rel:         "services/eri/internal/server_test.go",
			content:     "package server_test\n\nfunc TestX(t *testing.T) { main() }\n",
			writeFile:   true,
			expectCount: 1,
		},
		{
			name:        "non_eri_service_exempt",
			rel:         "services/haro/haro_test.go",
			content:     "package haro_test\n\nfunc TestH(t *testing.T) { main() }\n",
			writeFile:   true,
			expectCount: 0,
		},
		{
			name:        "nonexistent_test_skipped",
			rel:         "services/eri/nonexistent_test.go",
			content:     "",
			writeFile:   false,
			expectCount: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tc.writeFile {
				writeTestFile(t, dir, tc.rel, tc.content)
			}

			require.Len(t, checkNoMainInTests(dir, []string{tc.rel}), tc.expectCount)
		})
	}
}

func TestCheckRenovateConfig(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		writeRenovate bool
		renovate      string
		manifests     []string
		expectCount   int
	}{
		{
			name:          "valid_config",
			writeRenovate: true,
			renovate:      `{"extends":["config:recommended"]}`,
			manifests:     []string{"go.mod", "services/console/ui/package.json"},
			expectCount:   0,
		},
		{
			name:          "renovate_file_missing",
			writeRenovate: false,
			renovate:      "",
			manifests:     []string{"go.mod"},
			expectCount:   1,
		},
		{
			name:          "invalid_json",
			writeRenovate: true,
			renovate:      `{"extends": [`,
			manifests:     []string{"go.mod"},
			expectCount:   1,
		},
		{
			name:          "empty_object",
			writeRenovate: true,
			renovate:      `{}`,
			manifests:     []string{"go.mod"},
			expectCount:   1,
		},
		{
			name:          "null_config",
			writeRenovate: true,
			renovate:      `null`,
			manifests:     []string{"go.mod"},
			expectCount:   1,
		},
		{
			name:          "no_manifests",
			writeRenovate: false,
			renovate:      "",
			manifests:     nil,
			expectCount:   0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tc.writeRenovate {
				require.NoError(t, os.WriteFile(filepath.Join(dir, "renovate.json"), []byte(tc.renovate), 0o644))
			}

			for _, m := range tc.manifests {
				mPath := filepath.Join(dir, m)
				require.NoError(t, os.MkdirAll(filepath.Dir(mPath), 0o755))
				require.NoError(t, os.WriteFile(mPath, []byte("{}"), 0o644))
			}

			v := checkRenovateConfig(dir)
			require.Len(t, v, tc.expectCount)
		})
	}
}

func TestCheckRuleMarkdownSize(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		relPath     string
		size        int
		writeFile   bool
		expectCount int
	}{
		{
			name:        "rule_under_limit",
			relPath:     "rules/common/01-identity.md",
			size:        1024,
			writeFile:   true,
			expectCount: 0,
		},
		{
			name:        "rule_at_exact_limit",
			relPath:     "rules/common/02-exact.md",
			size:        23040,
			writeFile:   true,
			expectCount: 0,
		},
		{
			name:        "rule_two_levels_exceeds_limit",
			relPath:     "rules/discord/01-messaging.md",
			size:        23041,
			writeFile:   true,
			expectCount: 1,
		},
		{
			name:        "rule_three_levels_exceeds_limit",
			relPath:     "rules/discord/gemini/01-extra.md",
			size:        25000,
			writeFile:   true,
			expectCount: 1,
		},
		{
			name:        "gemini_md_exceeds_limit",
			relPath:     "GEMINI.md",
			size:        23041,
			writeFile:   true,
			expectCount: 1,
		},
		{
			name:        "agents_md_exceeds_limit",
			relPath:     "AGENTS.md",
			size:        23041,
			writeFile:   true,
			expectCount: 1,
		},
		{
			name:        "agents_md_at_limit",
			relPath:     "AGENTS.md",
			size:        23040,
			writeFile:   true,
			expectCount: 0,
		},
		{
			name:        "non_rule_markdown_exempt",
			relPath:     "README.md",
			size:        30000,
			writeFile:   true,
			expectCount: 0,
		},
		{
			name:        "rule_top_level_exempt",
			relPath:     "rules/README.md",
			size:        30000,
			writeFile:   true,
			expectCount: 0,
		},
		{
			name:        "rule_too_deep_exempt",
			relPath:     "rules/a/b/c/deep.md",
			size:        30000,
			writeFile:   true,
			expectCount: 0,
		},
		{
			name:        "rule_non_markdown_exempt",
			relPath:     "rules/common/notes.txt",
			size:        30000,
			writeFile:   true,
			expectCount: 0,
		},
		{
			name:        "nonexistent_file_skipped",
			relPath:     "rules/common/missing.md",
			size:        0,
			writeFile:   false,
			expectCount: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tc.writeFile {
				writeTestFile(t, dir, tc.relPath, string(make([]byte, tc.size)))
			}

			v := checkRuleMarkdownSize(dir, []string{tc.relPath})
			require.Len(t, v, tc.expectCount)
		})
	}
}

func TestCheckNoStdlibErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		rel       string
		content   string
		writeFile bool
		wantLines []int
	}{
		{
			name:      "package_sentinel_allowed",
			rel:       "pkg/store/errors.go",
			content:   "package store\n\nimport \"errors\"\n\nvar ErrNotFound = errors.New(\"not found\")\n",
			writeFile: true,
		},
		{
			name:      "errors_new_in_func_banned",
			rel:       "pkg/store/load.go",
			content:   "package store\n\nimport \"errors\"\n\nfunc Load() error {\n\treturn errors.New(\"boom\")\n}\n",
			writeFile: true,
			wantLines: []int{6},
		},
		{
			name:      "fmt_errorf_in_closure_banned",
			rel:       "pkg/store/closure.go",
			content:   "package store\n\nimport \"fmt\"\n\nvar wrap = func(err error) error {\n\treturn fmt.Errorf(\"wrap: %w\", err)\n}\n",
			writeFile: true,
			wantLines: []int{6},
		},
		{
			name:      "errors_new_in_package_closure_banned",
			rel:       "pkg/store/lazy.go",
			content:   "package store\n\nimport \"errors\"\n\nvar mk = func() error { return errors.New(\"x\") }\n",
			writeFile: true,
			wantLines: []int{5},
		},
		{
			name:      "fmt_errorf_at_package_level_banned",
			rel:       "pkg/store/init.go",
			content:   "package store\n\nimport \"fmt\"\n\nvar errInit = fmt.Errorf(\"init %d\", 1)\n",
			writeFile: true,
			wantLines: []int{5},
		},
		{
			name:      "aliased_errors_import_banned",
			rel:       "pkg/store/alias.go",
			content:   "package store\n\nimport stderrors \"errors\"\n\nfunc F() error { return stderrors.New(\"x\") }\n",
			writeFile: true,
			wantLines: []int{5},
		},
		{
			name:      "third_party_errors_package_allowed",
			rel:       "pkg/store/third.go",
			content:   "package store\n\nimport \"github.com/pkg/errors\"\n\nfunc F() error { return errors.New(\"x\") }\n",
			writeFile: true,
		},
		{
			name:      "oops_allowed",
			rel:       "pkg/store/oops.go",
			content:   "package store\n\nimport \"github.com/samber/oops\"\n\nfunc F(err error) error { return oops.In(\"store\").Wrapf(err, \"load\") }\n",
			writeFile: true,
		},
		{
			name:      "test_file_exempt",
			rel:       "pkg/store/load_test.go",
			content:   "package store\n\nimport \"fmt\"\n\nfunc f() error { return fmt.Errorf(\"fixture\") }\n",
			writeFile: true,
		},
		{
			name:      "generated_exempt",
			rel:       "pkg/store/gen.go",
			content:   "// Code generated by tool; DO NOT EDIT.\n\npackage store\n\nimport \"fmt\"\n\nfunc f() error { return fmt.Errorf(\"x\") }\n",
			writeFile: true,
		},
		{
			name:      "unparsable_skipped",
			rel:       "pkg/store/broken.go",
			content:   "package store\n\nfunc {\n",
			writeFile: true,
		},
		{
			name: "nonexistent_file_skipped",
			rel:  "pkg/store/missing.go",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tc.writeFile {
				writeTestFile(t, dir, tc.rel, tc.content)
			}
			v := checkNoStdlibErrors(dir, []string{tc.rel})
			require.Len(t, v, len(tc.wantLines), "violations: %v", v)
			for i, line := range tc.wantLines {
				assert.True(t, strings.HasPrefix(v[i], fmt.Sprintf("%s:%d: ", tc.rel, line)), "violation[%d] = %q", i, v[i])
				assert.Contains(t, v[i], "oops.In(errDomain)")
			}
		})
	}
}

func TestCheckTestifyAssertions(t *testing.T) {
	t.Parallel()
	const header = "package pkg\n\nimport \"testing\"\n\n"
	tests := []struct {
		name      string
		rel       string
		content   string
		wantLines []int
	}{
		{
			name:      "fatalf_in_helper",
			rel:       "pkg/helper_test.go",
			content:   header + "func mustLoad(t *testing.T) {\n\tt.Helper()\n\tt.Fatalf(\"load: %v\", 1)\n}\n",
			wantLines: []int{7},
		},
		{
			name:      "errorf_in_subtest_closure",
			rel:       "pkg/sub_test.go",
			content:   header + "func TestX(t *testing.T) {\n\tt.Run(\"a\", func(t *testing.T) {\n\t\tt.Errorf(\"bad\")\n\t})\n}\n",
			wantLines: []int{7},
		},
		{
			name:      "outer_t_in_goroutine_closure",
			rel:       "pkg/go_test.go",
			content:   header + "func TestX(t *testing.T) {\n\tgo func() {\n\t\tt.Error(\"bad\")\n\t}()\n}\n",
			wantLines: []int{7},
		},
		{
			name:      "tb_b_and_f_params",
			rel:       "pkg/kinds_test.go",
			content:   header + "func h(tb testing.TB) { tb.Fatal(\"x\") }\n\nfunc BenchmarkX(b *testing.B) { b.Fatalf(\"x\") }\n\nfunc FuzzX(f *testing.F) { f.Error(\"x\") }\n",
			wantLines: []int{5, 7, 9},
		},
		{
			name:    "log_skip_cleanup_allowed",
			rel:     "pkg/log_test.go",
			content: header + "func TestX(t *testing.T) {\n\tt.Log(\"x\")\n\tt.Logf(\"%d\", 1)\n\tt.Cleanup(func() {})\n\tt.Skip(\"x\")\n}\n",
		},
		{
			name:    "non_testing_receiver_named_t_allowed",
			rel:     "pkg/recv_test.go",
			content: header + "type thing struct{}\n\nfunc (t thing) Errorf(string, ...any) {}\n\nfunc (t thing) use() { t.Errorf(\"x\") }\n",
		},
		{
			name:    "closure_param_shadows_outer_t",
			rel:     "pkg/shadow_test.go",
			content: header + "type fake struct{}\n\nfunc (fake) Fatal(...any) {}\n\nfunc TestX(t *testing.T) {\n\tfunc(t fake) { t.Fatal(\"x\") }(fake{})\n}\n",
		},
		{
			name:    "value_testing_t_is_not_a_handle",
			rel:     "pkg/value_test.go",
			content: header + "func h(t testing.T) { t.Fatal(\"x\") }\n",
		},
		{
			name:    "no_testing_import_skipped",
			rel:     "pkg/plain_test.go",
			content: "package pkg\n\ntype T struct{}\n\nfunc (T) Fatal() {}\n\nfunc h(t *T) { t.Fatal() }\n",
		},
		{
			name:    "non_test_file_skipped",
			rel:     "pkg/plain.go",
			content: header + "func h(t *testing.T) { t.Fatal(\"x\") }\n",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			writeTestFile(t, dir, tc.rel, tc.content)
			v := checkTestifyAssertions(dir, []string{tc.rel})
			require.Len(t, v, len(tc.wantLines), "violations: %v", v)
			for i, line := range tc.wantLines {
				assert.True(t, strings.HasPrefix(v[i], fmt.Sprintf("%s:%d: ", tc.rel, line)), "violation[%d] = %q", i, v[i])
				assert.Contains(t, v[i], "testify")
			}
		})
	}
}

func TestCheckNoUnbundledVanillaUI(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		relPath     string
		writeFile   bool
		expectCount int
	}{
		{
			name:        "new_service_web_js_fails",
			relPath:     "services/foo/web/app.js",
			writeFile:   true,
			expectCount: 1,
		},
		{
			name:        "new_service_static_js_fails",
			relPath:     "services/foo/static/main.js",
			writeFile:   true,
			expectCount: 1,
		},
		{
			name:        "nested_service_web_js_fails",
			relPath:     "services/foo/web/components/panel.js",
			writeFile:   true,
			expectCount: 1,
		},
		{
			name:        "setup_wizard_web_js_fails",
			relPath:     "services/setup-wizard/web/app.js",
			writeFile:   true,
			expectCount: 1,
		},
		{
			name:        "vite_static_assets_bundle_passes",
			relPath:     "services/console/static/assets/index.js",
			writeFile:   true,
			expectCount: 0,
		},
		{
			name:        "vite_ui_dist_bundle_passes",
			relPath:     "services/foo/ui/dist/app.js",
			writeFile:   true,
			expectCount: 0,
		},
		{
			name:        "service_web_dist_bundle_passes",
			relPath:     "services/foo/web/dist/app.js",
			writeFile:   true,
			expectCount: 0,
		},
		{
			name:        "non_js_web_asset_passes",
			relPath:     "services/foo/web/favicon.svg",
			writeFile:   true,
			expectCount: 0,
		},
		{
			name:        "non_web_static_service_js_passes",
			relPath:     "services/homepage/prepare-config.js",
			writeFile:   true,
			expectCount: 0,
		},
		{
			name:        "nonexistent_file_skipped",
			relPath:     "services/foo/web/missing.js",
			writeFile:   false,
			expectCount: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if tc.writeFile {
				writeTestFile(t, dir, tc.relPath, "console.log('hi');\n")
			}

			v := checkNoUnbundledVanillaUI(dir, []string{tc.relPath})
			require.Len(t, v, tc.expectCount, "violations: %v", v)
			if tc.expectCount > 0 {
				assert.Contains(t, v[0], "frontend-design/SKILL.md")
				assert.Contains(t, v[0], "services/console/ui/")
			}
		})
	}
}

func TestMigrationLintDDL(t *testing.T) {
	t.Parallel()
	const validCheckpoint = `{"checkpoints":[{"commit":"0123456789abcdef0123456789abcdef01234567","reason":"drop legacy table"}]}`
	const emptyCheckpoints = `{"checkpoints":[]}`

	tests := []struct {
		name            string
		sql             string
		checkpointsJSON string
		prevCount       int
		wantCount       int
		wantSubstr      string
	}{
		{
			name:            "additive_create_table_passes",
			sql:             "CREATE TABLE widgets (id BIGSERIAL PRIMARY KEY, name TEXT NOT NULL DEFAULT '');\n",
			checkpointsJSON: emptyCheckpoints,
			wantCount:       0,
		},
		{
			name:            "additive_column_with_default_passes",
			sql:             "ALTER TABLE widgets ADD COLUMN active BOOLEAN NOT NULL DEFAULT true;\n",
			checkpointsJSON: emptyCheckpoints,
			wantCount:       0,
		},
		{
			name:            "destructive_drop_table_fails",
			sql:             "DROP TABLE legacy_widgets;\n",
			checkpointsJSON: emptyCheckpoints,
			wantCount:       1,
			wantSubstr:      "DROP TABLE",
		},
		{
			name:            "destructive_drop_column_fails",
			sql:             "ALTER TABLE widgets DROP COLUMN obsolete;\n",
			checkpointsJSON: emptyCheckpoints,
			wantCount:       1,
			wantSubstr:      "DROP COLUMN",
		},
		{
			name:            "destructive_rename_column_fails",
			sql:             "ALTER TABLE widgets RENAME COLUMN old_name TO new_name;\n",
			checkpointsJSON: emptyCheckpoints,
			wantCount:       1,
			wantSubstr:      "RENAME COLUMN/TABLE",
		},
		{
			name:            "destructive_alter_column_type_fails",
			sql:             "ALTER TABLE widgets ALTER COLUMN count TYPE BIGINT;\n",
			checkpointsJSON: emptyCheckpoints,
			wantCount:       1,
			wantSubstr:      "ALTER COLUMN ... TYPE",
		},
		{
			name:            "destructive_add_not_null_without_default_fails",
			sql:             "ALTER TABLE widgets ADD COLUMN required_code TEXT NOT NULL;\n",
			checkpointsJSON: emptyCheckpoints,
			wantCount:       1,
			wantSubstr:      "ADD COLUMN ... NOT NULL without DEFAULT",
		},
		{
			name:            "nolint_without_checkpoint_fails",
			sql:             "-- atlas:nolint destructive\nDROP TABLE legacy_widgets;\n",
			checkpointsJSON: emptyCheckpoints,
			wantCount:       1,
			wantSubstr:      "checkpoints.json",
		},
		{
			name:            "nolint_with_invalid_sha_checkpoint_fails",
			sql:             "-- atlas:nolint destructive\nDROP TABLE legacy_widgets;\n",
			checkpointsJSON: `{"checkpoints":[{"commit":"not-a-sha","reason":"drop"}]}`,
			wantCount:       1,
			wantSubstr:      "checkpoints.json",
		},
		{
			name:            "nolint_with_unchanged_checkpoint_count_fails",
			sql:             "-- atlas:nolint destructive\nDROP TABLE legacy_widgets;\n",
			checkpointsJSON: validCheckpoint,
			prevCount:       1,
			wantCount:       1,
			wantSubstr:      "checkpoints.json",
		},
		{
			name:            "nolint_with_invalid_json_checkpoint_fails",
			sql:             "-- atlas:nolint destructive\nDROP TABLE legacy_widgets;\n",
			checkpointsJSON: `{invalid`,
			wantCount:       1,
			wantSubstr:      "checkpoints.json",
		},
		{
			name:            "nolint_with_valid_checkpoint_passes",
			sql:             "-- atlas:nolint destructive\nDROP TABLE legacy_widgets;\n",
			checkpointsJSON: validCheckpoint,
			prevCount:       0,
			wantCount:       0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			v := checkMigrationLintDDL("services/eri/pkg/db/migrations/20261217000000_test.sql", tc.sql, []byte(tc.checkpointsJSON), tc.prevCount)
			require.Len(t, v, tc.wantCount, "violations: %v", v)
			if tc.wantSubstr != "" {
				assert.Contains(t, v[0], tc.wantSubstr)
			}
		})
	}
}
