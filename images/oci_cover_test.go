package images_test

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/samber/oops"
	"github.com/stretchr/testify/require"
)

const errDomain = "images.images"

func findRunfile(relPath string) (string, error) {
	if srcdir := os.Getenv("TEST_SRCDIR"); srcdir != "" {
		workspace := os.Getenv("TEST_WORKSPACE")
		if workspace == "" {
			workspace = "_main"
		}
		candidate := filepath.Join(srcdir, workspace, relPath)
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil
		}
	}
	candidates := []string{
		relPath,
		filepath.Join("images", filepath.Base(relPath)),
		filepath.Join("..", relPath),
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c, nil
		}
	}
	return "", oops.In(errDomain).Errorf("runfile %q not found", relPath)
}

func TestTarLayers(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name              string
		tarRelPath        string
		requiredEntries   []string
		forbiddenPrefixes []string
	}{
		{
			name:            "coverage ingest tools layer",
			tarRelPath:      "images/coverage_ingest_tools_layer.tar",
			requiredEntries: []string{"usr/local/bin/go", "usr/local/bin/covdata"},
		},
		{
			name:       "eri restate scripts layer preserves paths",
			tarRelPath: "images/eri_restate_scripts_layer.tar",
			requiredEntries: []string{
				"usr/local/bin/aerial-pr.sh",
				"usr/local/bin/lib/coverage-gate.awk",
			},
		},
		{
			name:       "eri restate community skills layer packages upstream skills",
			tarRelPath: "images/eri_restate_community_skills_layer.tar",
			requiredEntries: []string{
				"opt/skills/wear-compose-m3/SKILL.md",
				"opt/skills/wear-widgets/SKILL.md",
				"opt/skills/wear-widgets/references/remote-compose-layouts.md",
				"opt/skills/jetpack-compose-performance/SKILL.md",
				"opt/skill-references/writing-go/golang-safety/SKILL.md",
				"opt/skill-references/writing-go/golang-concurrency/references/channels-and-select.md",
				"opt/skills/rust-best-practices/SKILL.md",
				"opt/skills/rust-best-practices/references/effective-rust.md",
				"opt/skills/state-and-background-footguns/SKILL.md",
				"opt/skills/kotlin-tooling-kotlin-toolchain/SKILL.md",
				"opt/skills/docker-build-strategies/SKILL.md",
				"opt/skills/docker-project-foundations/SKILL.md",
			},
			forbiddenPrefixes: []string{
				"opt/skills/golang-",
			},
		},
		{
			name:       "github runner bins layer",
			tarRelPath: "images/github_runner_bins_layer.tar",
			requiredEntries: []string{
				"usr/local/bin/roborev",
				"usr/local/bin/runner-entrypoint",
			},
		},
		{
			name:       "infisical mcp entrypoint layer",
			tarRelPath: "images/infisical_mcp_entrypoint_layer.tar",
			requiredEntries: []string{
				"usr/local/bin/entrypoint.js",
			},
		},
		{
			name:       "infisical mcp standby layer",
			tarRelPath: "images/infisical_mcp_standby_layer.tar",
			requiredEntries: []string{
				"usr/local/bin/standby.js",
			},
		},
		{
			name:       "kernel mcp entrypoint layer",
			tarRelPath: "images/kernel_mcp_entrypoint_layer.tar",
			requiredEntries: []string{
				"usr/local/bin/entrypoint.js",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tarPath, err := findRunfile(tc.tarRelPath)
			require.NoError(t, err, "resolve %s", tc.tarRelPath)
			tarFile, err := os.Open(tarPath)
			require.NoError(t, err, "open %s", tc.tarRelPath)
			defer tarFile.Close()

			tr := tar.NewReader(tarFile)
			tarEntries := make(map[string]bool)
			for {
				hdr, err := tr.Next()
				if err == io.EOF {
					break
				}
				require.NoError(t, err, "read tar entry")
				tarEntries[strings.TrimLeft(hdr.Name, "./")] = true
			}

			for _, required := range tc.requiredEntries {
				require.Contains(t, tarEntries, required, "expected %s to package %q", tc.tarRelPath, required)
			}
			for entry := range tarEntries {
				for _, prefix := range tc.forbiddenPrefixes {
					require.False(t, strings.HasPrefix(entry, prefix), "expected %s not to package %q", tc.tarRelPath, entry)
				}
			}
		})
	}
}

func TestProdCoverBinaryFlush(t *testing.T) {
	t.Parallel()

	sampleBin, err := findRunfile("images/cmd/testsample/testsample_/testsample")
	require.NoError(t, err, "resolve sample binary")
	covdataBin, err := findRunfile("images/covdata")
	require.NoError(t, err, "resolve covdata binary")
	goWrapperBin, err := findRunfile("images/go_wrapper_bin/go")
	require.NoError(t, err, "resolve go wrapper binary")

	flushDir := t.TempDir()

	cmd := exec.Command(sampleBin)
	cmd.Env = append(os.Environ(), "FLUSH_DIR="+flushDir)
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "run sample binary\noutput: %s", string(output))

	entries, err := os.ReadDir(flushDir)
	require.NoError(t, err, "read flush dir")

	var hasMeta, hasCounters bool
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, "covmeta.") {
			hasMeta = true
		}
		if strings.HasPrefix(name, "covcounters.") {
			hasCounters = true
		}
	}

	require.True(t, hasMeta, "expected covmeta.* file in %s, got entries: %v", flushDir, entries)
	require.True(t, hasCounters, "expected covcounters.* file in %s, got entries: %v", flushDir, entries)

	covCmd := exec.Command(goWrapperBin, "tool", "covdata", "func", "-i="+flushDir)
	covCmd.Env = append(os.Environ(), "COVDATA_BIN="+covdataBin)
	var covOut, covErr bytes.Buffer
	covCmd.Stdout = &covOut
	covCmd.Stderr = &covErr
	runErr := covCmd.Run()
	require.NoError(t, runErr, "run go tool covdata func via wrapper\nstderr: %s", covErr.String())

	report := covOut.String()
	require.Regexp(t, `Add\s+100\.0%`, report, "expected coverage report to show Add function at 100.0%% coverage")
}
