package installer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestAssetName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		arch    string
		want    string
		wantErr bool
	}{
		{name: "arm64", arch: "arm64", want: "aerial-k3s-arm64.qcow2"},
		{name: "aarch64", arch: "aarch64", want: "aerial-k3s-arm64.qcow2"},
		{name: "amd64", arch: "amd64", want: "aerial-k3s-amd64.qcow2"},
		{name: "x86_64", arch: "x86_64", want: "aerial-k3s-amd64.qcow2"},
		{name: "unsupported", arch: "mips", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := AssetName(tc.arch)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestParseSHA256SUMS(t *testing.T) {
	t.Parallel()

	validHash := sha256Hex([]byte("hello"))
	content := "# comment\n\n" + validHash + "  *dist/aerial-k3s-arm64.qcow2\n"

	got, err := ParseSHA256SUMS(strings.NewReader(content), "aerial-k3s-arm64.qcow2")
	require.NoError(t, err)
	assert.Equal(t, validHash, got)

	_, err = ParseSHA256SUMS(strings.NewReader(content), "aerial-k3s-amd64.qcow2")
	require.ErrorContains(t, err, "checksum not found")

	_, err = ParseSHA256SUMS(strings.NewReader("short  aerial-k3s-arm64.qcow2\n"), "aerial-k3s-arm64.qcow2")
	require.ErrorContains(t, err, "invalid sha256 digest length")

	badHex := strings.Repeat("z", 64) + "  aerial-k3s-arm64.qcow2\n"
	_, err = ParseSHA256SUMS(strings.NewReader(badHex), "aerial-k3s-arm64.qcow2")
	require.ErrorContains(t, err, "invalid hex sha256 digest")

	singleField := "malformed-line-without-filename\n" + validHash + "  aerial-k3s-arm64.qcow2\n"
	got, err = ParseSHA256SUMS(strings.NewReader(singleField), "aerial-k3s-arm64.qcow2")
	require.NoError(t, err)
	assert.Equal(t, validHash, got)
}

func TestReleaseFetcher_FetchSuccessAndCacheHit(t *testing.T) {
	t.Parallel()

	payload := []byte("fake-qcow2-image-content-for-testing")
	digest := sha256Hex(payload)

	var assetHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0.0/SHA256SUMS":
			_, _ = w.Write([]byte(digest + "  aerial-k3s-arm64.qcow2\n"))
		case "/v1.0.0/aerial-k3s-arm64.qcow2":
			assetHits.Add(1)
			_, _ = w.Write(payload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	destDir := t.TempDir()
	fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
		BaseURL:      srv.URL,
		HTTPClient:   srv.Client(),
		MinFreeBytes: 1024,
		DiskSpace:    func(string) (uint64, error) { return 1024 * 1024, nil },
	})

	var lastDownloaded, lastTotal int64
	gotPath, err := fetcher.Fetch(t.Context(), "v1.0.0", "arm64", destDir, func(downloaded, total int64) {
		lastDownloaded = downloaded
		lastTotal = total
	})
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(destDir, "aerial-k3s-arm64.qcow2"), gotPath)
	assert.Equal(t, int64(len(payload)), lastDownloaded)
	assert.Equal(t, int64(len(payload)), lastTotal)
	assert.Equal(t, int32(1), assetHits.Load())

	diskBytes, err := os.ReadFile(gotPath)
	require.NoError(t, err)
	assert.Equal(t, payload, diskBytes)

	// Second call with matching SHA-256 should hit local cache without re-downloading.
	gotPath2, err := fetcher.Fetch(t.Context(), "v1.0.0", "arm64", destDir, nil)
	require.NoError(t, err)
	assert.Equal(t, gotPath, gotPath2)
	assert.Equal(t, int32(1), assetHits.Load())
}

func TestReleaseFetcher_FetchChecksumMismatchCleansTempFile(t *testing.T) {
	t.Parallel()

	wrongDigest := sha256Hex([]byte("expected-different-bytes"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0.0/SHA256SUMS":
			_, _ = w.Write([]byte(wrongDigest + "  aerial-k3s-amd64.qcow2\n"))
		case "/v1.0.0/aerial-k3s-amd64.qcow2":
			_, _ = w.Write([]byte("corrupted-payload"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	destDir := t.TempDir()
	fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
		BaseURL:      srv.URL,
		HTTPClient:   srv.Client(),
		MinFreeBytes: 64,
		DiskSpace:    func(string) (uint64, error) { return 1024 * 1024, nil },
	})

	_, err := fetcher.Fetch(t.Context(), "v1.0.0", "amd64", destDir, nil)
	require.ErrorContains(t, err, "checksum mismatch")

	entries, err := os.ReadDir(destDir)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestReleaseFetcher_DiskPreflightAndValidationErrors(t *testing.T) {
	t.Parallel()

	payload := []byte("0123456789")
	digest := sha256Hex(payload)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0.0/SHA256SUMS":
			_, _ = w.Write([]byte(digest + "  aerial-k3s-arm64.qcow2\n"))
		case "/v1.0.0/aerial-k3s-arm64.qcow2":
			_, _ = w.Write(payload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
		BaseURL:      srv.URL,
		HTTPClient:   srv.Client(),
		MinFreeBytes: 1000,
		DiskSpace:    func(string) (uint64, error) { return 500, nil },
	})

	_, err := fetcher.Fetch(t.Context(), "", "arm64", t.TempDir(), nil)
	require.ErrorContains(t, err, "release version is required")

	_, err = fetcher.Fetch(t.Context(), "v1.0.0", "arm64", "", nil)
	require.ErrorContains(t, err, "destination directory is required")

	_, err = fetcher.Fetch(t.Context(), "v1.0.0", "riscv64", t.TempDir(), nil)
	require.ErrorContains(t, err, "unsupported release architecture")

	_, err = fetcher.Fetch(t.Context(), "v1.0.0", "arm64", t.TempDir(), nil)
	require.ErrorContains(t, err, "insufficient free disk space")

	errFetcher := NewReleaseFetcher(ReleaseFetcherConfig{
		BaseURL:      srv.URL,
		HTTPClient:   srv.Client(),
		MinFreeBytes: 10,
		DiskSpace:    func(string) (uint64, error) { return 0, errors.New("statfs failed") },
	})
	_, err = errFetcher.Fetch(t.Context(), "v1.0.0", "arm64", t.TempDir(), nil)
	require.ErrorContains(t, err, "check free disk space")

	notFoundFetcher := NewReleaseFetcher(ReleaseFetcherConfig{
		BaseURL:      srv.URL,
		HTTPClient:   srv.Client(),
		MinFreeBytes: 10,
		DiskSpace:    func(string) (uint64, error) { return 1024, nil },
	})
	_, err = notFoundFetcher.Fetch(t.Context(), "v9.9.9", "arm64", t.TempDir(), nil)
	require.ErrorContains(t, err, "HTTP 404")

	// Exercise defaultDiskSpaceChecker on a real temp directory.
	free, err := defaultDiskSpaceChecker(t.TempDir())
	require.NoError(t, err)
	assert.Greater(t, free, uint64(0))

	_, err = defaultDiskSpaceChecker(filepath.Join(t.TempDir(), "does-not-exist"))
	require.ErrorContains(t, err, "statfs failed")

	// Exercise NewReleaseFetcher defaults.
	def := NewReleaseFetcher(ReleaseFetcherConfig{})
	assert.Equal(t, DefaultBaseURL, def.baseURL)
	assert.Equal(t, uint64(DefaultMinFreeBytes), def.minFreeBytes)
	assert.NotNil(t, def.httpClient)
	assert.NotNil(t, def.diskSpace)
}

func TestReleaseFetcher_AssetHTTPErrorAndContentLengthTooLarge(t *testing.T) {
	t.Parallel()

	payload := []byte("01234567890123456789")
	digest := sha256Hex(payload)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0.0/SHA256SUMS":
			_, _ = w.Write([]byte(digest + "  aerial-k3s-arm64.qcow2\n"))
		case "/v1.0.0/aerial-k3s-arm64.qcow2":
			w.WriteHeader(http.StatusInternalServerError)
		case "/v2.0.0/SHA256SUMS":
			_, _ = w.Write([]byte(digest + "  aerial-k3s-arm64.qcow2\n"))
		case "/v2.0.0/aerial-k3s-arm64.qcow2":
			_, _ = w.Write(payload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	f1 := NewReleaseFetcher(ReleaseFetcherConfig{
		BaseURL:      srv.URL,
		HTTPClient:   srv.Client(),
		MinFreeBytes: 5,
		DiskSpace:    func(string) (uint64, error) { return 100, nil },
	})
	_, err := f1.Fetch(t.Context(), "v1.0.0", "arm64", t.TempDir(), nil)
	require.ErrorContains(t, err, "HTTP 500")

	// DiskSpace > MinFreeBytes (10 > 5), but ContentLength (20) > freeBytes (10).
	f2 := NewReleaseFetcher(ReleaseFetcherConfig{
		BaseURL:      srv.URL,
		HTTPClient:   srv.Client(),
		MinFreeBytes: 5,
		DiskSpace:    func(string) (uint64, error) { return 10, nil },
	})
	_, err = f2.Fetch(t.Context(), "v2.0.0", "arm64", t.TempDir(), nil)
	require.ErrorContains(t, err, "insufficient free disk space for asset")

	// Bad base URL fails request construction.
	f3 := NewReleaseFetcher(ReleaseFetcherConfig{
		BaseURL:      "://bad-url",
		HTTPClient:   srv.Client(),
		MinFreeBytes: 5,
		DiskSpace:    func(string) (uint64, error) { return 100, nil },
	})
	_, err = f3.Fetch(t.Context(), "v1.0.0", "arm64", t.TempDir(), nil)
	require.ErrorContains(t, err, "build SHA256SUMS request")

	// Cancelled context fails HTTP request.
	cancelCtx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = f1.Fetch(cancelCtx, "v2.0.0", "arm64", t.TempDir(), nil)
	require.ErrorContains(t, err, "fetch SHA256SUMS")

	// Atomic rename error when destination path is an existing directory.
	dirCollision := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dirCollision, "aerial-k3s-arm64.qcow2"), 0o755))
	_, err = f1.Fetch(t.Context(), "v2.0.0", "arm64", dirCollision, nil)
	require.ErrorContains(t, err, "atomic rename")
}
