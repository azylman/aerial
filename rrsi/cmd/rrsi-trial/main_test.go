package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/rrsi/pkg/sandbox"
)

func TestRun_DomainManifestAndVerifier(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	domainDir := filepath.Join(root, "domains", "system-design-resilience", "pulse")
	require.NoError(t, os.MkdirAll(domainDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(domainDir, "requirements.md"), []byte("# pulse\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(domainDir, "rrsi.json"), []byte(`{
		"schema_version": 1,
		"skill": "system-design-resilience",
		"spec": "requirements.md",
		"verifier": "pulse-chaos"
	}`), 0o644))

	outDir := t.TempDir()
	var gotCfg sandbox.TrialConfig
	var gotBin string
	var gotArgs []string

	var stdout, stderr bytes.Buffer
	code := run(t.Context(), []string{
		"--engine", "claude",
		"--mode", "treatment",
		"--domain-dir", domainDir,
		"--domains-root", root,
		"--verifier-dir", "/custom/verifiers",
		"--out-dir", outDir,
	}, &stdout, &stderr, func(string) string { return "" }, runnerFuncs{
		runTrial: func(_ context.Context, cfg sandbox.TrialConfig, _ sandbox.RunnerDeps) (sandbox.TrialResult, error) {
			gotCfg = cfg
			return sandbox.TrialResult{Engine: cfg.Engine, Mode: cfg.Mode, ExitCode: 0}, nil
		},
		runVerifier: func(_ context.Context, bin string, args []string) error {
			gotBin = bin
			gotArgs = args
			return nil
		},
	})

	assert.Equal(t, 0, code)
	assert.Equal(t, "system-design-resilience", gotCfg.SkillName)
	assert.Equal(t, filepath.Join(domainDir, "requirements.md"), gotCfg.SpecPath)
	assert.Equal(t, "/custom/verifiers/pulse-chaos", gotBin)
	assert.Equal(t, []string{
		"-workspace", filepath.Join(outDir, "workspace"),
		"-advertise-host", "127.0.0.1",
		"-out", filepath.Join(outDir, "grade.json"),
	}, gotArgs)
	assert.Contains(t, stdout.String(), "trial completed: engine=claude mode=treatment")
}

func TestRun_DomainManifestError(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	code := run(t.Context(), []string{
		"--domain-dir", "/nonexistent/domain",
		"--domains-root", t.TempDir(),
	}, &stdout, &stderr, func(string) string { return "" }, runnerFuncs{})

	assert.Equal(t, 1, code)
	assert.Contains(t, stderr.String(), "load domain manifest failed")
}

func TestRun_VerifierError(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	domainDir := filepath.Join(root, "domains", "aerial-go", "anvil")
	require.NoError(t, os.MkdirAll(domainDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(domainDir, "requirements.md"), []byte("# anvil\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(domainDir, "rrsi.json"), []byte(`{
		"schema_version": 1,
		"skill": "aerial-go",
		"spec": "requirements.md",
		"verifier": "anvil-grader"
	}`), 0o644))

	var stdout, stderr bytes.Buffer
	code := run(t.Context(), []string{
		"--domain-dir", domainDir,
		"--domains-root", root,
		"--out-dir", t.TempDir(),
	}, &stdout, &stderr, func(string) string { return "" }, runnerFuncs{
		runTrial: func(_ context.Context, cfg sandbox.TrialConfig, _ sandbox.RunnerDeps) (sandbox.TrialResult, error) {
			return sandbox.TrialResult{Engine: cfg.Engine, Mode: cfg.Mode, ExitCode: 0}, nil
		},
		runVerifier: func(_ context.Context, _ string, _ []string) error {
			return errors.New("boom")
		},
	})

	assert.Equal(t, 1, code)
	assert.Contains(t, stderr.String(), "verifier anvil-grader failed: boom")
}

func TestRun_InnerAndPruneAndInvalidFlag(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	code := run(t.Context(), []string{"--unknown-flag"}, &stdout, &stderr, func(string) string { return "" }, runnerFuncs{})
	assert.Equal(t, 2, code)

	stdout.Reset()
	stderr.Reset()
	code = run(t.Context(), []string{"--prune-binaries", "/tmp/ws"}, &stdout, &stderr, func(string) string { return "" }, runnerFuncs{
		pruneBinaries: func(string) (int, error) { return 3, nil },
	})
	assert.Equal(t, 0, code)
	assert.Contains(t, stdout.String(), "pruned 3 ELF binaries")

	stdout.Reset()
	stderr.Reset()
	code = run(t.Context(), []string{"--inner", "--engine", "agy"}, &stdout, &stderr, func(string) string { return "" }, runnerFuncs{
		runInner: func(_ context.Context, cfg sandbox.InnerConfig, _ sandbox.RunnerDeps) (sandbox.TrialResult, error) {
			return sandbox.TrialResult{Engine: cfg.Engine, Mode: cfg.Mode, ExitCode: 0}, nil
		},
	})
	assert.Equal(t, 0, code)

	// Error branches for prune, inner, and outer trial.
	code = run(t.Context(), []string{"--prune-binaries", "/tmp/ws"}, &stdout, &stderr, func(string) string { return "" }, runnerFuncs{
		pruneBinaries: func(string) (int, error) { return 0, errors.New("prune boom") },
	})
	assert.Equal(t, 1, code)

	code = run(t.Context(), []string{"--inner", "--engine", "agy"}, &stdout, &stderr, func(string) string { return "" }, runnerFuncs{
		runInner: func(_ context.Context, _ sandbox.InnerConfig, _ sandbox.RunnerDeps) (sandbox.TrialResult, error) {
			return sandbox.TrialResult{}, errors.New("inner boom")
		},
	})
	assert.Equal(t, 1, code)

	code = run(t.Context(), []string{"--engine", "agy"}, &stdout, &stderr, func(string) string { return "" }, runnerFuncs{
		runTrial: func(_ context.Context, _ sandbox.TrialConfig, _ sandbox.RunnerDeps) (sandbox.TrialResult, error) {
			return sandbox.TrialResult{}, errors.New("trial boom")
		},
	})
	assert.Equal(t, 1, code)

	code = runWithSignals([]string{"--prune-binaries", "/tmp/ws"}, &stdout, &stderr, nil, runnerFuncs{
		pruneBinaries: func(string) (int, error) { return 0, nil },
	})
	assert.Equal(t, 0, code)
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

func TestRun_WriterErrors(t *testing.T) {
	t.Parallel()

	code := run(t.Context(), []string{"--prune-binaries", "/tmp/ws"}, failingWriter{}, failingWriter{}, func(string) string { return "" }, runnerFuncs{
		pruneBinaries: func(string) (int, error) { return 1, nil },
	})
	assert.Equal(t, 1, code)

	code = run(t.Context(), []string{"--prune-binaries", "/tmp/ws"}, failingWriter{}, failingWriter{}, func(string) string { return "" }, runnerFuncs{
		pruneBinaries: func(string) (int, error) { return 0, errors.New("boom") },
	})
	assert.Equal(t, 1, code)

	code = run(t.Context(), []string{"--inner", "--engine", "agy"}, failingWriter{}, failingWriter{}, func(string) string { return "" }, runnerFuncs{
		runInner: func(_ context.Context, _ sandbox.InnerConfig, _ sandbox.RunnerDeps) (sandbox.TrialResult, error) {
			return sandbox.TrialResult{}, errors.New("inner boom")
		},
	})
	assert.Equal(t, 1, code)

	code = run(t.Context(), []string{"--engine", "agy"}, failingWriter{}, failingWriter{}, func(string) string { return "" }, runnerFuncs{
		runTrial: func(_ context.Context, _ sandbox.TrialConfig, _ sandbox.RunnerDeps) (sandbox.TrialResult, error) {
			return sandbox.TrialResult{Engine: "agy", Mode: "control"}, nil
		},
	})
	assert.Equal(t, 1, code)

	code = run(t.Context(), []string{"--engine", "agy"}, failingWriter{}, failingWriter{}, func(string) string { return "" }, runnerFuncs{
		runTrial: func(_ context.Context, _ sandbox.TrialConfig, _ sandbox.RunnerDeps) (sandbox.TrialResult, error) {
			return sandbox.TrialResult{}, errors.New("trial boom")
		},
	})
	assert.Equal(t, 1, code)

	code = run(t.Context(), []string{"--domain-dir", "/nonexistent", "--domains-root", t.TempDir()}, failingWriter{}, failingWriter{}, func(string) string { return "" }, runnerFuncs{})
	assert.Equal(t, 1, code)

	root := t.TempDir()
	domainDir := filepath.Join(root, "domains", "aerial-go", "anvil")
	require.NoError(t, os.MkdirAll(domainDir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(domainDir, "requirements.md"), []byte("# anvil\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(domainDir, "rrsi.json"), []byte(`{"schema_version":1,"skill":"aerial-go","spec":"requirements.md","verifier":"anvil-grader"}`), 0o644))
	code = run(t.Context(), []string{"--domain-dir", domainDir, "--domains-root", root, "--out-dir", t.TempDir()}, failingWriter{}, failingWriter{}, func(string) string { return "" }, runnerFuncs{
		runTrial: func(_ context.Context, cfg sandbox.TrialConfig, _ sandbox.RunnerDeps) (sandbox.TrialResult, error) {
			return sandbox.TrialResult{Engine: cfg.Engine, Mode: cfg.Mode}, nil
		},
		runVerifier: func(_ context.Context, _ string, _ []string) error {
			return errors.New("verifier boom")
		},
	})
	assert.Equal(t, 1, code)
}

func TestDefaultRunVerifier(t *testing.T) {
	t.Parallel()

	exe, err := os.Executable()
	require.NoError(t, err)

	// Verify expected arguments arrive intact and exit 0 succeeds.
	okArgs := []string{
		"-test.run=^TestHelperVerifierProcess$",
		"--",
		"-workspace", "/tmp/ws",
		"-advertise-host", "127.0.0.1",
		"-out", "/tmp/grade.json",
	}
	require.NoError(t, defaultRunVerifier(t.Context(), exe, okArgs))

	// Verify non-zero exit (e.g. missing/wrong arguments) is returned as an error.
	badArgs := []string{
		"-test.run=^TestHelperVerifierProcess$",
		"--",
		"-workspace", "/tmp/wrong",
	}
	require.Error(t, defaultRunVerifier(t.Context(), exe, badArgs))
}

func TestHelperVerifierProcess(t *testing.T) {
	sepIdx := -1
	for i, arg := range os.Args {
		if arg == "--" {
			sepIdx = i
			break
		}
	}
	if sepIdx < 0 {
		return
	}
	got := os.Args[sepIdx+1:]
	want := []string{"-workspace", "/tmp/ws", "-advertise-host", "127.0.0.1", "-out", "/tmp/grade.json"}
	if len(got) != len(want) {
		os.Exit(3)
	}
	for i := range want {
		if got[i] != want[i] {
			os.Exit(4)
		}
	}
	os.Exit(0)
}
