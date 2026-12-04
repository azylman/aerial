package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPruneELFBinaries_NoOpPaths(t *testing.T) {
	t.Parallel()

	missingDir := filepath.Join(t.TempDir(), "does-not-exist")
	emptyDir := t.TempDir()

	tests := []struct {
		name string
		dir  string
	}{
		{name: "empty path", dir: ""},
		{name: "missing dir", dir: missingDir},
		{name: "empty dir", dir: emptyDir},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := PruneELFBinaries(tc.dir)
			require.NoError(t, err, "PruneELFBinaries(%q)", tc.dir)
			require.Equal(t, 0, got, "removed count")
		})
	}
}

func TestPruneELFBinaries_RemovesELFOnly(t *testing.T) {
	t.Parallel()

	elfPayload := append([]byte("\x7fELF"), []byte{2, 1, 1, 0, 0, 0, 0, 0}...)

	outside := t.TempDir()
	outsideTarget := filepath.Join(outside, "real-elf")
	writeTestFile(t, outsideTarget, elfPayload)

	root := t.TempDir()
	writeTestFile(t, filepath.Join(root, "server"), elfPayload)
	writeTestFile(t, filepath.Join(root, "cmd", "worker", "worker"), elfPayload)
	writeTestFile(t, filepath.Join(root, "main.go"), []byte("package main\n"))
	writeTestFile(t, filepath.Join(root, "schema.sql"), []byte("CREATE TABLE t (id INT);\n"))
	writeTestFile(t, filepath.Join(root, "config.yaml"), []byte("port: 8080\n"))
	writeTestFile(t, filepath.Join(root, "grade.json"), []byte(`{"passed":true}`))
	writeTestFile(t, filepath.Join(root, "README.md"), []byte("# Notes\n"))
	writeTestFile(t, filepath.Join(root, "run.sh"), []byte("#!/bin/sh\necho ok\n"))
	writeTestFile(t, filepath.Join(root, "tiny"), []byte("\x7fEL"))
	writeTestFile(t, filepath.Join(root, "empty"), nil)
	require.NoError(t, os.Symlink(outsideTarget, filepath.Join(root, "link-to-elf")))

	got, err := PruneELFBinaries(root)
	require.NoError(t, err, "PruneELFBinaries(%q)", root)
	require.Equal(t, 2, got, "removed count")

	kept := []string{
		"main.go",
		"schema.sql",
		"config.yaml",
		"grade.json",
		"README.md",
		"run.sh",
		"tiny",
		"empty",
		"link-to-elf",
	}
	for _, rel := range kept {
		_, statErr := os.Lstat(filepath.Join(root, rel))
		require.NoError(t, statErr, "expected %s to be preserved", rel)
	}

	gone := []string{
		"server",
		filepath.Join("cmd", "worker", "worker"),
	}
	for _, rel := range gone {
		_, statErr := os.Stat(filepath.Join(root, rel))
		require.ErrorIs(t, statErr, os.ErrNotExist, "expected %s to be removed", rel)
	}

	_, outsideErr := os.Stat(outsideTarget)
	require.NoError(t, outsideErr, "symlink target outside root must not be removed")
}

func TestPruneELFBinaries_Errors(t *testing.T) {
	t.Parallel()

	t.Run("dir is a regular file", func(t *testing.T) {
		t.Parallel()
		filePath := filepath.Join(t.TempDir(), "not-a-dir")
		writeTestFile(t, filePath, []byte("hello"))

		removed, err := PruneELFBinaries(filePath)
		require.Error(t, err, "expected error when target is a regular file")
		require.Equal(t, 0, removed)
	})

	if os.Geteuid() != 0 {
		t.Run("unreadable file returns error", func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			unreadable := filepath.Join(root, "secret")
			writeTestFile(t, unreadable, []byte("\x7fELF"))
			require.NoError(t, os.Chmod(unreadable, 0o000))
			t.Cleanup(func() { _ = os.Chmod(unreadable, 0o644) })

			_, err := PruneELFBinaries(root)
			require.Error(t, err, "expected error when file cannot be opened")
		})

		t.Run("read-only directory prevents remove", func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			sub := filepath.Join(root, "locked")
			writeTestFile(t, filepath.Join(sub, "bin"), []byte("\x7fELF\x02\x01"))
			require.NoError(t, os.Chmod(sub, 0o555))
			t.Cleanup(func() { _ = os.Chmod(sub, 0o755) })

			_, err := PruneELFBinaries(root)
			require.Error(t, err, "expected error when directory is read-only")
		})

		t.Run("unreadable subdirectory returns error", func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			sub := filepath.Join(root, "unreadable-dir")
			writeTestFile(t, filepath.Join(sub, "bin"), []byte("\x7fELF"))
			require.NoError(t, os.Chmod(sub, 0o000))
			t.Cleanup(func() { _ = os.Chmod(sub, 0o755) })

			_, err := PruneELFBinaries(root)
			require.Error(t, err, "expected error when subdirectory cannot be listed")
		})
	}
}

func writeTestFile(t *testing.T, path string, content []byte) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, content, 0o644))
}

type errCloser struct {
	err error
}

func (e errCloser) Close() error {
	return e.err
}

func TestCloseChecked(t *testing.T) {
	t.Parallel()

	var dst error
	want := errors.New("close failed")
	closeChecked(errCloser{err: want}, &dst)
	require.ErrorIs(t, dst, want)

	existing := errors.New("primary failed")
	dst = existing
	closeChecked(errCloser{err: want}, &dst)
	require.ErrorIs(t, dst, existing)
}
