package httpkit

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type failingWriter struct {
	err error
}

func (f *failingWriter) Write([]byte) (int, error) {
	return 0, f.err
}

func TestArchiveCoverageDir_TableDriven(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(tmpDir, "file1.txt"), []byte("sample-data"), 0o600))

	subDirParent := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(subDirParent, "nested"), 0o700))

	tests := []struct {
		name       string
		writer     io.Writer
		dir        string
		wantErrMsg string
	}{
		{"successful archive", io.Discard, tmpDir, ""},
		{"nonexistent directory error", io.Discard, filepath.Join(tmpDir, "nonexistent"), "no such file or directory"},
		{"unreadable subdirectory entry error", io.Discard, subDirParent, "is a directory"},
		{"failing writer error", &failingWriter{err: errors.New("write failure")}, tmpDir, "write failure"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := archiveCoverageDir(tc.writer, tc.dir)
			if tc.wantErrMsg == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tc.wantErrMsg)
		})
	}
}

func TestHandleCoverageFlush_TableDriven(t *testing.T) {
	// Not t.Parallel() because it mutates package variables WriteCountersDirFn/WriteMetaDirFn and TMPDIR
	origCounters := WriteCountersDirFn
	origMeta := WriteMetaDirFn
	origArchive := archiveCoverageDir
	defer func() {
		WriteCountersDirFn = origCounters
		WriteMetaDirFn = origMeta
		archiveCoverageDir = origArchive
	}()

	tests := []struct {
		name           string
		invalidTmpDir  bool
		writeDummyFile bool
		archiveErr     error
		metaErr        error
		countersErr    error
		wantStatus     int
		wantCT         string
		wantBodySubstr string
	}{
		{name: "successful flush streams tar archive", writeDummyFile: true, wantStatus: http.StatusOK, wantCT: "application/x-tar", wantBodySubstr: "covmeta.test"},
		{name: "meta error still succeeds when counters succeed", metaErr: errors.New("meta failure"), wantStatus: http.StatusOK, wantCT: "application/x-tar"},
		{
			name: "counters error returns 500", countersErr: errors.New("counters write failed"), wantStatus: http.StatusInternalServerError,
			wantBodySubstr: "counters write failed",
		},
		{name: "mkdirtemp error returns 500", invalidTmpDir: true, wantStatus: http.StatusInternalServerError},
		{name: "archive error returns 500", archiveErr: errors.New("tar archive failed"), wantStatus: http.StatusInternalServerError, wantBodySubstr: "tar archive failed"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.invalidTmpDir {
				t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "nonexistent", "subdir"))
			}

			WriteMetaDirFn = func(dir string) error {
				if tc.writeDummyFile {
					if err := os.WriteFile(filepath.Join(dir, "covmeta.test"), []byte("meta-bytes"), 0o600); err != nil {
						return err
					}
				}
				return tc.metaErr
			}
			WriteCountersDirFn = func(string) error {
				return tc.countersErr
			}
			archiveCoverageDir = func(w io.Writer, dir string) error {
				if tc.archiveErr != nil {
					return tc.archiveErr
				}
				return origArchive(w, dir)
			}

			handler := HandleCoverageFlush("test-svc")
			req := httptest.NewRequest(http.MethodPost, "/debug/coverage/flush", http.NoBody)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			assert.Equal(t, tc.wantStatus, rec.Code, "HandleCoverageFlush status")
			if tc.wantCT != "" {
				assert.Equal(t, tc.wantCT, rec.Header().Get("Content-Type"), "HandleCoverageFlush Content-Type")
			}
			assert.Contains(t, rec.Body.String(), tc.wantBodySubstr, "HandleCoverageFlush body")
		})
	}
}

// writeCoverageFile returns a coverage writer stub that drops name into the
// flush directory (when name is set) and returns err.
func writeCoverageFile(name string, err error) func(string) error {
	return func(dir string) error {
		if name != "" {
			if wErr := os.WriteFile(filepath.Join(dir, name), []byte(name+"-bytes"), 0o600); wErr != nil {
				return wErr
			}
		}
		return err
	}
}

// archiveEntries returns the entry names of a coverage tar archive, failing
// when an entry's content or mode differs from what writeCoverageFile wrote.
func archiveEntries(t *testing.T, r io.Reader) []string {
	t.Helper()
	var got []string
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return got
		}
		require.NoError(t, err, "read archive")
		data, err := io.ReadAll(tr)
		require.NoError(t, err, "read archive entry")
		assert.Equal(t, hdr.Name+"-bytes", string(data), "entry %s content", hdr.Name)
		assert.Equal(t, int64(0o600), hdr.Mode, "entry %s mode", hdr.Name)
		got = append(got, hdr.Name)
	}
}

func TestArchiveCoverage_ArchiveFiles(t *testing.T) {
	// Not t.Parallel(): the mkdir row overrides TMPDIR via t.Setenv.
	// A writer is passed only when its row sets a file or an error; otherwise it is nil.
	tests := []struct {
		name          string
		invalidTmpDir bool
		metaFile      string
		metaErr       error
		countersFile  string
		countersErr   error
		wantErr       string
		wantFiles     []string
	}{
		{name: "archives meta and counters files", metaFile: "covmeta.1", countersFile: "covcounters.1", wantFiles: []string{"covcounters.1", "covmeta.1"}},
		{name: "nil writers produce empty archive"},
		{
			name: "meta error is tolerated", metaFile: "covmeta.1", metaErr: errors.New("meta failure"), countersFile: "covcounters.1",
			wantFiles: []string{"covcounters.1", "covmeta.1"},
		},
		{name: "counters error is returned", countersErr: errors.New("counters write failed"), wantErr: "counters write failed"},
		{name: "mkdirtemp error is returned", invalidTmpDir: true, wantErr: "no such file or directory"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.invalidTmpDir {
				t.Setenv("TMPDIR", filepath.Join(t.TempDir(), "nonexistent", "subdir"))
			}

			var writeMeta, writeCounters func(string) error
			if tc.metaFile != "" || tc.metaErr != nil {
				writeMeta = writeCoverageFile(tc.metaFile, tc.metaErr)
			}
			if tc.countersFile != "" || tc.countersErr != nil {
				writeCounters = writeCoverageFile(tc.countersFile, tc.countersErr)
			}

			var buf bytes.Buffer
			err := ArchiveCoverage(&buf, writeMeta, writeCounters)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr, "ArchiveCoverage error")
				return
			}
			require.NoError(t, err, "ArchiveCoverage")

			got := archiveEntries(t, &buf)
			assert.Equal(t, tc.wantFiles, got, "archive files")
		})
	}
}
