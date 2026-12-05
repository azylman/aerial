package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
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
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %v failed\n%s", args, string(out))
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
			require.NoError(t, os.MkdirAll(k8sDir, 0o755), "mkdir k8s")
			manifest := filepath.Join(k8sDir, "postgres.yaml")
			require.NoError(t, os.WriteFile(manifest, []byte(tc.baseYAML), 0o644), "write base yaml")
			runGit(t, dir, "add", ".")
			runGit(t, dir, "commit", "-m", "base")
			runGit(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")

			require.NoError(t, os.WriteFile(manifest, []byte(tc.headYAML), 0o644), "write head yaml")

			got := checkCNPGImmutability(dir)
			require.Len(t, got, tc.wantViolations)
			if tc.wantSubstr != "" {
				require.Contains(t, got[0], tc.wantSubstr)
			}
		})
	}
}

func TestParseCNPGResourcesIncompleteAndSort(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")
	k8sDir := filepath.Join(dir, "k8s")
	require.NoError(t, os.MkdirAll(k8sDir, 0o755), "mkdir k8s")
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
	require.Len(t, parsed, len(wantParsed))
	for k, wantCluster := range wantParsed {
		gotCluster, ok := parsed[k]
		require.True(t, ok, "parsed[%v] missing", k)
		require.Equal(t, wantCluster, gotCluster, "parsed[%v]", k)
	}

	manifest := filepath.Join(k8sDir, "postgres.yaml")
	require.NoError(t, os.WriteFile(manifest, []byte(baseYAML), 0o644), "write base")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "base")
	runGit(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")

	headYAML := strings.ReplaceAll(baseYAML, "pg-1", "pg-2")
	require.NoError(t, os.WriteFile(manifest, []byte(headYAML), 0o644), "write head")
	// Also write a brand-new file not in origin/main to cover git show miss.
	newManifest := filepath.Join(k8sDir, "new.yaml")
	require.NoError(t, os.WriteFile(newManifest, []byte("apiVersion: postgresql.cnpg.io/v1\nkind: Database\nmetadata:\n  name: brand-new\nspec:\n  cluster:\n    name: pg-2\n"), 0o644), "write new")

	got := checkCNPGImmutability(dir)
	wantOrder := []string{
		"Database 'ns-a/a-db'",
		"Database 'ns-a/c-db'",
		"Database 'ns-b/b-db'",
		"ScheduledBackup 'ns-a/z-bak'",
	}
	require.Len(t, got, len(wantOrder))
	for i, wantSub := range wantOrder {
		require.Contains(t, got[i], wantSub, "violation[%d]", i)
	}

	// Empty k8s dir with origin/main present returns nil.
	emptyDir := t.TempDir()
	runGit(t, emptyDir, "init", "-b", "main")
	require.NoError(t, os.WriteFile(filepath.Join(emptyDir, "README.md"), []byte("hi\n"), 0o644), "write readme")
	runGit(t, emptyDir, "add", ".")
	runGit(t, emptyDir, "commit", "-m", "init")
	runGit(t, emptyDir, "update-ref", "refs/remotes/origin/main", "HEAD")
	require.Empty(t, checkCNPGImmutability(emptyDir))
}

func TestCheckCNPGImmutabilityInfra(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")
	infraDir := filepath.Join(dir, "k8s", "infra")
	require.NoError(t, os.MkdirAll(infraDir, 0o755), "mkdir k8s/infra")
	manifest := filepath.Join(infraDir, "postgres-and-secrets.yaml")
	baseYAML := "apiVersion: postgresql.cnpg.io/v1\nkind: Database\nmetadata:\n  name: aerial\nspec:\n  cluster:\n    name: postgres-18\n"
	headYAML := "apiVersion: postgresql.cnpg.io/v1\nkind: Database\nmetadata:\n  name: aerial\nspec:\n  cluster:\n    name: postgres-19\n"
	require.NoError(t, os.WriteFile(manifest, []byte(baseYAML), 0o644), "write base yaml")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "base")
	runGit(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")

	require.NoError(t, os.WriteFile(manifest, []byte(headYAML), 0o644), "write head yaml")

	got := checkCNPGImmutability(dir)
	require.Len(t, got, 1)
	require.Contains(t, got[0], "k8s/infra/postgres-and-secrets.yaml: Database 'default/aerial' changes spec.cluster.name from 'postgres-18' to 'postgres-19'")
}
