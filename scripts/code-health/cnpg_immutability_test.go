package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}

func TestCheckCNPGImmutability(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name           string
		baseYAML       string
		headYAML       string
		wantViolations int
		wantSubstr     string
	}{
		{
			name: "unchanged_database",
			baseYAML: `apiVersion: postgresql.cnpg.io/v1
kind: Database
metadata:
  name: aerial
spec:
  cluster:
    name: postgres-19
`,
			headYAML: `apiVersion: postgresql.cnpg.io/v1
kind: Database
metadata:
  name: aerial
spec:
  cluster:
    name: postgres-19
`,
			wantViolations: 0,
		},
		{
			name: "mutated_database_cluster_name",
			baseYAML: `apiVersion: postgresql.cnpg.io/v1
kind: Database
metadata:
  name: aerial
spec:
  cluster:
    name: postgres-18
`,
			headYAML: `apiVersion: postgresql.cnpg.io/v1
kind: Database
metadata:
  name: aerial
spec:
  cluster:
    name: postgres-19
`,
			wantViolations: 1,
			wantSubstr:     "Database 'default/aerial' changes spec.cluster.name from 'postgres-18' to 'postgres-19'",
		},
		{
			name: "mutated_scheduled_backup_with_namespace",
			baseYAML: `apiVersion: postgresql.cnpg.io/v1
kind: ScheduledBackup
metadata:
  name: nightly
  namespace: db
spec:
  schedule: "0 0 * * *"
  cluster:
    name: pg-old
`,
			headYAML: `apiVersion: postgresql.cnpg.io/v1
kind: ScheduledBackup
metadata:
  name: nightly
  namespace: db
spec:
  schedule: "0 0 * * *"
  cluster:
    name: pg-new
`,
			wantViolations: 1,
			wantSubstr:     "ScheduledBackup 'db/nightly' changes spec.cluster.name from 'pg-old' to 'pg-new'",
		},
		{
			name: "new_database_name_allowed",
			baseYAML: `apiVersion: postgresql.cnpg.io/v1
kind: Database
metadata:
  name: aerial-old
spec:
  cluster:
    name: postgres-18
`,
			headYAML: `apiVersion: postgresql.cnpg.io/v1
kind: Database
metadata:
  name: aerial-new
spec:
  cluster:
    name: postgres-19
`,
			wantViolations: 0,
		},
		{
			name: "non_cnpg_resource_ignored",
			baseYAML: `apiVersion: example.io/v1
kind: Database
metadata:
  name: app
spec:
  cluster:
    name: old
`,
			headYAML: `apiVersion: example.io/v1
kind: Database
metadata:
  name: app
spec:
  cluster:
    name: new
`,
			wantViolations: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			runGit(t, dir, "init", "-b", "main")
			k8sDir := filepath.Join(dir, "k8s")
			if err := os.MkdirAll(k8sDir, 0o755); err != nil {
				t.Fatalf("mkdir k8s: %v", err)
			}
			manifest := filepath.Join(k8sDir, "postgres.yaml")
			if err := os.WriteFile(manifest, []byte(tc.baseYAML), 0o644); err != nil {
				t.Fatalf("write base yaml: %v", err)
			}
			runGit(t, dir, "add", ".")
			runGit(t, dir, "commit", "-m", "base")
			runGit(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")

			if err := os.WriteFile(manifest, []byte(tc.headYAML), 0o644); err != nil {
				t.Fatalf("write head yaml: %v", err)
			}

			got := checkCNPGImmutability(dir)
			if len(got) != tc.wantViolations {
				t.Fatalf("checkCNPGImmutability() returned %d violations (%v), want %d", len(got), got, tc.wantViolations)
			}
			if tc.wantSubstr != "" && !strings.Contains(got[0], tc.wantSubstr) {
				t.Fatalf("violation %q does not contain %q", got[0], tc.wantSubstr)
			}
		})
	}
}

func TestParseCNPGResourcesIncompleteAndSort(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")
	k8sDir := filepath.Join(dir, "k8s")
	if err := os.MkdirAll(k8sDir, 0o755); err != nil {
		t.Fatalf("mkdir k8s: %v", err)
	}
	baseYAML := strings.Join([]string{
		"apiVersion: postgresql.cnpg.io/v1\nkind: Cluster\nmetadata:\n  name: ignored",
		"apiVersion: postgresql.cnpg.io/v1\nkind: Database\nspec:\n  cluster:\n    name: no-meta",
		"apiVersion: postgresql.cnpg.io/v1\nkind: Database\nmetadata:\n  namespace: db\nspec:\n  cluster:\n    name: no-name",
		"apiVersion: postgresql.cnpg.io/v1\nkind: Database\nmetadata:\n  name: no-spec",
		"apiVersion: postgresql.cnpg.io/v1\nkind: Database\nmetadata:\n  name: no-cluster\nspec:\n  owner: app",
		"apiVersion: postgresql.cnpg.io/v1\nkind: Database\nmetadata:\n  name: c-db\n  namespace: ns-a\nspec:\n  cluster:\n    name: pg-1",
		"apiVersion: postgresql.cnpg.io/v1\nkind: Database\nmetadata:\n  name: b-db\n  namespace: ns-b\nspec:\n  cluster:\n    name: pg-1",
		"apiVersion: postgresql.cnpg.io/v1\nkind: Database\nmetadata:\n  name: a-db\n  namespace: ns-a\nspec:\n  cluster:\n    name: pg-1",
		"apiVersion: postgresql.cnpg.io/v1\nkind: ScheduledBackup\nmetadata:\n  name: z-bak\n  namespace: ns-a\nspec:\n  cluster:\n    name: pg-1",
	}, "\n---\n")
	parsed := parseCNPGResources(baseYAML)
	wantParsed := map[cnpgResourceKey]string{
		{kind: "Database", namespace: "ns-a", name: "a-db"}:         "pg-1",
		{kind: "Database", namespace: "ns-a", name: "c-db"}:         "pg-1",
		{kind: "Database", namespace: "ns-b", name: "b-db"}:         "pg-1",
		{kind: "ScheduledBackup", namespace: "ns-a", name: "z-bak"}: "pg-1",
	}
	if len(parsed) != len(wantParsed) {
		t.Fatalf("parseCNPGResources() returned %d entries (%v), want %d", len(parsed), parsed, len(wantParsed))
	}
	for k, wantCluster := range wantParsed {
		if gotCluster, ok := parsed[k]; !ok || gotCluster != wantCluster {
			t.Fatalf("parsed[%v] = (%q, %v), want (%q, true)", k, gotCluster, ok, wantCluster)
		}
	}

	manifest := filepath.Join(k8sDir, "postgres.yaml")
	if err := os.WriteFile(manifest, []byte(baseYAML), 0o644); err != nil {
		t.Fatalf("write base: %v", err)
	}
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "base")
	runGit(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")

	headYAML := strings.ReplaceAll(baseYAML, "pg-1", "pg-2")
	if err := os.WriteFile(manifest, []byte(headYAML), 0o644); err != nil {
		t.Fatalf("write head: %v", err)
	}
	// Also write a brand-new file not in origin/main to cover git show miss.
	newManifest := filepath.Join(k8sDir, "new.yaml")
	if err := os.WriteFile(newManifest, []byte("apiVersion: postgresql.cnpg.io/v1\nkind: Database\nmetadata:\n  name: brand-new\nspec:\n  cluster:\n    name: pg-2\n"), 0o644); err != nil {
		t.Fatalf("write new: %v", err)
	}

	got := checkCNPGImmutability(dir)
	wantOrder := []string{
		"Database 'ns-a/a-db'",
		"Database 'ns-a/c-db'",
		"Database 'ns-b/b-db'",
		"ScheduledBackup 'ns-a/z-bak'",
	}
	if len(got) != len(wantOrder) {
		t.Fatalf("expected %d violations, got %d: %v", len(wantOrder), len(got), got)
	}
	for i, wantSub := range wantOrder {
		if !strings.Contains(got[i], wantSub) {
			t.Fatalf("violation[%d] = %q, want substring %q", i, got[i], wantSub)
		}
	}

	// Empty k8s dir with origin/main present returns nil.
	emptyDir := t.TempDir()
	runGit(t, emptyDir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(emptyDir, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatalf("write readme: %v", err)
	}
	runGit(t, emptyDir, "add", ".")
	runGit(t, emptyDir, "commit", "-m", "init")
	runGit(t, emptyDir, "update-ref", "refs/remotes/origin/main", "HEAD")
	if got := checkCNPGImmutability(emptyDir); len(got) != 0 {
		t.Fatalf("expected nil violations without k8s yaml, got %v", got)
	}
}
