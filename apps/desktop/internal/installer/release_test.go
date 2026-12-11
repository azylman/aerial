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
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
		RetryBackoff: -1,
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
	if runtime.GOOS == "windows" {
		require.ErrorContains(t, err, "GetDiskFreeSpaceEx failed")
	} else {
		require.ErrorContains(t, err, "statfs failed")
	}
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
		RetryBackoff: -1,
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

func TestParseAssetChecksumPlan(t *testing.T) {
	t.Parallel()

	part0 := sha256Hex([]byte("part-zero"))
	part1 := sha256Hex([]byte("part-one"))
	part2 := sha256Hex([]byte("part-two"))
	full := sha256Hex([]byte("part-zeropart-onepart-two"))
	other := sha256Hex([]byte("other-arch"))

	tests := []struct {
		name      string
		content   string
		asset     string
		wantFull  string
		wantParts []AssetPart
		wantErr   string
	}{
		{
			name:     "unsplit single asset",
			content:  full + "  aerial-k3s-arm64.qcow2\n" + other + "  aerial-k3s-amd64.qcow2\n",
			asset:    "aerial-k3s-arm64.qcow2",
			wantFull: full,
		},
		{
			name: "split parts sorted lexicographically",
			content: strings.Join([]string{
				"# release checksums",
				part2 + "  *dist/aerial-k3s-arm64.qcow2.part02",
				full + "  aerial-k3s-arm64.qcow2",
				part0 + "  aerial-k3s-arm64.qcow2.part00",
				other + "  aerial-k3s-amd64.qcow2.part00",
				part1 + "  aerial-k3s-arm64.qcow2.part01",
			}, "\n"),
			asset:    "aerial-k3s-arm64.qcow2",
			wantFull: full,
			wantParts: []AssetPart{
				{Name: "aerial-k3s-arm64.qcow2.part00", SHA256: part0},
				{Name: "aerial-k3s-arm64.qcow2.part01", SHA256: part1},
				{Name: "aerial-k3s-arm64.qcow2.part02", SHA256: part2},
			},
		},
		{
			name:    "invalid part digest length",
			content: full + "  aerial-k3s-arm64.qcow2\nshort  aerial-k3s-arm64.qcow2.part00\n",
			asset:   "aerial-k3s-arm64.qcow2",
			wantErr: "invalid sha256 digest length",
		},
		{
			name:    "missing full asset digest",
			content: part0 + "  aerial-k3s-arm64.qcow2.part00\n",
			asset:   "aerial-k3s-arm64.qcow2",
			wantErr: "checksum not found",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			plan, err := ParseAssetChecksumPlan(strings.NewReader(tc.content), tc.asset)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantFull, plan.FullSHA256)
			assert.Equal(t, tc.wantParts, plan.Parts)
		})
	}
}

func TestReleaseFetcher_FetchSplitPartsSuccessAndCacheHit(t *testing.T) {
	t.Parallel()

	p0 := []byte("alpha-chunk-00-")
	p1 := []byte("beta-chunk-01-")
	p2 := []byte("gamma-chunk-02")
	combined := append(append(append([]byte(nil), p0...), p1...), p2...)

	// Intentionally list parts out of order in SHA256SUMS to verify lexicographical ordering.
	sums := strings.Join([]string{
		sha256Hex(p2) + "  aerial-k3s-arm64.qcow2.part02",
		sha256Hex(combined) + "  aerial-k3s-arm64.qcow2",
		sha256Hex(p0) + "  aerial-k3s-arm64.qcow2.part00",
		sha256Hex(p1) + "  aerial-k3s-arm64.qcow2.part01",
	}, "\n") + "\n"

	var partHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		servePart := func(data []byte) {
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusOK)
				return
			}
			partHits.Add(1)
			_, _ = w.Write(data)
		}
		switch r.URL.Path {
		case "/v1.0.0/SHA256SUMS":
			_, _ = w.Write([]byte(sums))
		case "/v1.0.0/aerial-k3s-arm64.qcow2.part00":
			servePart(p0)
		case "/v1.0.0/aerial-k3s-arm64.qcow2.part01":
			servePart(p1)
		case "/v1.0.0/aerial-k3s-arm64.qcow2.part02":
			servePart(p2)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	destDir := t.TempDir()
	fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
		BaseURL:      srv.URL,
		HTTPClient:   srv.Client(),
		MinFreeBytes: 32,
		DiskSpace:    func(string) (uint64, error) { return 1024 * 1024, nil },
	})

	var progressPoints []int64
	var lastTotal int64
	gotPath, err := fetcher.Fetch(t.Context(), "v1.0.0", "arm64", destDir, func(downloaded, total int64) {
		progressPoints = append(progressPoints, downloaded)
		lastTotal = total
	})
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(destDir, "aerial-k3s-arm64.qcow2"), gotPath)
	assert.Equal(t, int32(3), partHits.Load())
	assert.Equal(t, int64(len(combined)), lastTotal)
	require.NotEmpty(t, progressPoints)
	assert.Equal(t, int64(len(combined)), progressPoints[len(progressPoints)-1])
	for i := 1; i < len(progressPoints); i++ {
		assert.GreaterOrEqual(t, progressPoints[i], progressPoints[i-1])
	}

	diskBytes, err := os.ReadFile(gotPath)
	require.NoError(t, err)
	assert.Equal(t, combined, diskBytes)

	// Second call should hit local cache via FullSHA256 without downloading any parts.
	gotPath2, err := fetcher.Fetch(t.Context(), "v1.0.0", "arm64", destDir, nil)
	require.NoError(t, err)
	assert.Equal(t, gotPath, gotPath2)
	assert.Equal(t, int32(3), partHits.Load())
}

func TestReleaseFetcher_FetchSplitPartsErrorsCleanTempFile(t *testing.T) {
	t.Parallel()

	p0 := []byte("0123456789")
	p1 := []byte("abcdefghij")
	combined := append(append([]byte(nil), p0...), p1...)

	tests := []struct {
		name       string
		sums       string
		part1Body  []byte
		part1Code  int
		freeBytes  uint64
		wantErrMsg string
	}{
		{
			name: "per-part sha256 mismatch",
			sums: sha256Hex(combined) + "  aerial-k3s-arm64.qcow2\n" +
				sha256Hex(p0) + "  aerial-k3s-arm64.qcow2.part00\n" +
				sha256Hex([]byte("wrong-part1")) + "  aerial-k3s-arm64.qcow2.part01\n",
			part1Body:  p1,
			part1Code:  http.StatusOK,
			freeBytes:  1024,
			wantErrMsg: "SHA-256 checksum mismatch for release part",
		},
		{
			name: "combined sha256 mismatch",
			sums: sha256Hex([]byte("wrong-combined")) + "  aerial-k3s-arm64.qcow2\n" +
				sha256Hex(p0) + "  aerial-k3s-arm64.qcow2.part00\n" +
				sha256Hex(p1) + "  aerial-k3s-arm64.qcow2.part01\n",
			part1Body:  p1,
			part1Code:  http.StatusOK,
			freeBytes:  1024,
			wantErrMsg: "SHA-256 checksum mismatch",
		},
		{
			name: "http error on subsequent part",
			sums: sha256Hex(combined) + "  aerial-k3s-arm64.qcow2\n" +
				sha256Hex(p0) + "  aerial-k3s-arm64.qcow2.part00\n" +
				sha256Hex(p1) + "  aerial-k3s-arm64.qcow2.part01\n",
			part1Code:  http.StatusInternalServerError,
			freeBytes:  1024,
			wantErrMsg: "HTTP 500",
		},
		{
			name: "disk exhaustion on subsequent part",
			sums: sha256Hex(combined) + "  aerial-k3s-arm64.qcow2\n" +
				sha256Hex(p0) + "  aerial-k3s-arm64.qcow2.part00\n" +
				sha256Hex(p1) + "  aerial-k3s-arm64.qcow2.part01\n",
			part1Body:  p1,
			part1Code:  http.StatusOK,
			freeBytes:  15,
			wantErrMsg: "insufficient free disk space",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1.0.0/SHA256SUMS":
					_, _ = w.Write([]byte(tc.sums))
				case "/v1.0.0/aerial-k3s-arm64.qcow2.part00":
					_, _ = w.Write(p0)
				case "/v1.0.0/aerial-k3s-arm64.qcow2.part01":
					if tc.part1Code != http.StatusOK {
						w.WriteHeader(tc.part1Code)
						return
					}
					_, _ = w.Write(tc.part1Body)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(srv.Close)

			destDir := t.TempDir()
			fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
				BaseURL:      srv.URL,
				HTTPClient:   srv.Client(),
				MinFreeBytes: 5,
				DiskSpace:    func(string) (uint64, error) { return tc.freeBytes, nil },
				RetryBackoff: -1,
			})

			_, err := fetcher.Fetch(t.Context(), "v1.0.0", "arm64", destDir, nil)
			require.ErrorContains(t, err, tc.wantErrMsg)

			entries, readErr := os.ReadDir(destDir)
			require.NoError(t, readErr)
			assert.Empty(t, entries)
		})
	}
}

func TestReleaseFetcher_ResolveLatestVMVersion(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		statusCode int
		body       string
		wantTag    string
		wantErr    string
	}{
		{
			name:       "prefers vm/v over desktop/v and legacy vm-",
			statusCode: http.StatusOK,
			body: `<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry><id>tag:github.com,2008:Repository/1348066760/desktop/v0.2.0</id></entry>
  <entry><id>tag:github.com,2008:Repository/1348066760/vm-20261209-234509</id></entry>
  <entry><id>tag:github.com,2008:Repository/1348066760/vm/v0.1.0</id></entry>
  <entry><id>tag:github.com,2008:Repository/1348066760/vm/v0.0.9</id></entry>
</feed>`,
			wantTag: "vm/v0.1.0",
		},
		{
			name:       "falls back to legacy vm- when no vm/v exists",
			statusCode: http.StatusOK,
			body: `<feed>
  <entry><id>tag:github.com,2008:Repository/1348066760/desktop/v0.1.0</id></entry>
  <entry><id>tag:github.com,2008:Repository/1348066760/vm-20261209-234509</id></entry>
</feed>`,
			wantTag: "vm-20261209-234509",
		},
		{
			name:       "skips prerelease and unrecognized entry ids",
			statusCode: http.StatusOK,
			body: `<feed>
  <entry><id>tag:github.com,2008:Other/1348066760/vm/v0.9.0</id></entry>
  <entry><id>tag:github.com,2008:Repository/1348066760</id></entry>
  <entry><id>tag:github.com,2008:Repository/1348066760/vm/v0.2.0-rc.1</id></entry>
  <entry><id>tag:github.com,2008:Repository/1348066760/vm/v0.1.0</id></entry>
</feed>`,
			wantTag: "vm/v0.1.0",
		},
		{
			name:       "http 500 error",
			statusCode: http.StatusInternalServerError,
			body:       `internal error`,
			wantErr:    "HTTP 500",
		},
		{
			name:       "http 404 error",
			statusCode: http.StatusNotFound,
			body:       `not found`,
			wantErr:    "HTTP 404",
		},
		{
			name:       "malformed xml",
			statusCode: http.StatusOK,
			body:       `<feed><entry><id>unclosed`,
			wantErr:    "decode releases feed",
		},
		{
			name:       "empty releases feed",
			statusCode: http.StatusOK,
			body:       `<feed></feed>`,
			wantErr:    "no published VM release found",
		},
		{
			name:       "only desktop and prerelease entries",
			statusCode: http.StatusOK,
			body: `<feed>
  <entry><id>tag:github.com,2008:Repository/1348066760/desktop/v0.1.0</id></entry>
  <entry><id>tag:github.com,2008:Repository/1348066760/vm/v0.1.0-rc.1</id></entry>
</feed>`,
			wantErr: "no published VM release found",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var gotAccept, gotUserAgent string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotAccept = r.Header.Get("Accept")
				gotUserAgent = r.Header.Get("User-Agent")
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)

			fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
				ReleasesFeedURL: srv.URL,
				HTTPClient:      srv.Client(),
			})

			tag, err := fetcher.ResolveLatestVMVersion(t.Context())
			assert.Equal(t, "application/atom+xml", gotAccept)
			assert.Equal(t, "aerial-desktop", gotUserAgent)
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantTag, tag)
		})
	}
}

func TestReleaseFetcher_ResolveLatestVMVersion_RequestAndTransportErrors(t *testing.T) {
	t.Parallel()

	badURLFetcher := NewReleaseFetcher(ReleaseFetcherConfig{
		ReleasesFeedURL: "://bad-url",
	})
	_, err := badURLFetcher.ResolveLatestVMVersion(t.Context())
	require.ErrorContains(t, err, "build releases feed request")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`<feed></feed>`))
	}))
	t.Cleanup(srv.Close)

	cancelCtx, cancel := context.WithCancel(t.Context())
	cancel()
	fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
		ReleasesFeedURL: srv.URL,
		HTTPClient:      srv.Client(),
	})
	_, err = fetcher.ResolveLatestVMVersion(cancelCtx)
	require.ErrorContains(t, err, "fetch releases feed")
}

func TestReleaseFetcher_FetchLatestResolvesVMTagAndDownloadsSplitParts(t *testing.T) {
	t.Parallel()

	p0 := []byte("vm-part-zero-")
	p1 := []byte("vm-part-one")
	combined := append(append([]byte(nil), p0...), p1...)
	sums := strings.Join([]string{
		sha256Hex(combined) + "  aerial-k3s-arm64.qcow2",
		sha256Hex(p0) + "  aerial-k3s-arm64.qcow2.part00",
		sha256Hex(p1) + "  aerial-k3s-arm64.qcow2.part01",
	}, "\n") + "\n"

	var feedHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases.atom":
			feedHits.Add(1)
			_, _ = w.Write([]byte(`<feed>
  <entry><id>tag:github.com,2008:Repository/1348066760/desktop/v0.1.0</id></entry>
  <entry><id>tag:github.com,2008:Repository/1348066760/vm/v0.1.0</id></entry>
</feed>`))
		case "/download/vm/v0.1.0/SHA256SUMS":
			_, _ = w.Write([]byte(sums))
		case "/download/vm/v0.1.0/aerial-k3s-arm64.qcow2.part00":
			_, _ = w.Write(p0)
		case "/download/vm/v0.1.0/aerial-k3s-arm64.qcow2.part01":
			_, _ = w.Write(p1)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	destDir := t.TempDir()
	fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
		BaseURL:         srv.URL + "/download",
		ReleasesFeedURL: srv.URL + "/releases.atom",
		HTTPClient:      srv.Client(),
		MinFreeBytes:    16,
		DiskSpace:       func(string) (uint64, error) { return 1024 * 1024, nil },
	})

	gotPath, err := fetcher.Fetch(t.Context(), "latest", "arm64", destDir, nil)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(destDir, "aerial-k3s-arm64.qcow2"), gotPath)
	assert.Equal(t, int32(1), feedHits.Load())

	diskBytes, err := os.ReadFile(gotPath)
	require.NoError(t, err)
	assert.Equal(t, combined, diskBytes)

	// Error from ResolveLatestVMVersion propagates through Fetch.
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(errSrv.Close)

	errFetcher := NewReleaseFetcher(ReleaseFetcherConfig{
		BaseURL:         srv.URL + "/download",
		ReleasesFeedURL: errSrv.URL,
		HTTPClient:      errSrv.Client(),
		MinFreeBytes:    16,
		DiskSpace:       func(string) (uint64, error) { return 1024 * 1024, nil },
	})
	_, err = errFetcher.Fetch(t.Context(), "LATEST", "arm64", t.TempDir(), nil)
	require.ErrorContains(t, err, "HTTP 500")
}

func TestReleaseFetcher_FetchSplitPartsStreamingDiskExhaustion(t *testing.T) {
	t.Parallel()

	p0 := []byte("01234567890123456789")
	sums := sha256Hex(p0) + "  aerial-k3s-arm64.qcow2\n" +
		sha256Hex(p0) + "  aerial-k3s-arm64.qcow2.part00\n"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0.0/SHA256SUMS":
			_, _ = w.Write([]byte(sums))
		case "/v1.0.0/aerial-k3s-arm64.qcow2.part00":
			// Flush headers first so Content-Length is unknown (-1) and streaming guard triggers.
			w.WriteHeader(http.StatusOK)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			_, _ = w.Write(p0)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	destDir := t.TempDir()
	fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
		BaseURL:      srv.URL,
		HTTPClient:   srv.Client(),
		MinFreeBytes: 5,
		DiskSpace:    func(string) (uint64, error) { return 10, nil },
	})

	_, err := fetcher.Fetch(t.Context(), "v1.0.0", "arm64", destDir, nil)
	require.ErrorContains(t, err, "insufficient free disk space while streaming release part")

	entries, readErr := os.ReadDir(destDir)
	require.NoError(t, readErr)
	assert.Empty(t, entries)
}

func TestReleaseFetcher_StageCallbacks(t *testing.T) {
	t.Parallel()

	p0 := []byte("part-zero-")
	p1 := []byte("part-one")
	combined := append(append([]byte(nil), p0...), p1...)
	sums := strings.Join([]string{
		sha256Hex(combined) + "  aerial-k3s-arm64.qcow2",
		sha256Hex(p0) + "  aerial-k3s-arm64.qcow2.part00",
		sha256Hex(p1) + "  aerial-k3s-arm64.qcow2.part01",
	}, "\n") + "\n"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases.atom":
			_, _ = w.Write([]byte(`<feed><entry><id>tag:github.com,2008:Repository/1/vm/v0.2.0</id></entry></feed>`))
		case "/download/vm/v0.2.0/SHA256SUMS":
			_, _ = w.Write([]byte(sums))
		case "/download/vm/v0.2.0/aerial-k3s-arm64.qcow2.part00":
			w.Header().Set("Content-Length", strconv.Itoa(len(p0)))
			if r.Method != http.MethodHead {
				_, _ = w.Write(p0)
			}
		case "/download/vm/v0.2.0/aerial-k3s-arm64.qcow2.part01":
			w.Header().Set("Content-Length", strconv.Itoa(len(p1)))
			if r.Method != http.MethodHead {
				_, _ = w.Write(p1)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	type recordedStage struct {
		stage     string
		message   string
		partIndex int
		partCount int
	}
	var stages []recordedStage

	destDir := t.TempDir()
	fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
		BaseURL:         srv.URL + "/download",
		ReleasesFeedURL: srv.URL + "/releases.atom",
		HTTPClient:      srv.Client(),
		MinFreeBytes:    16,
		DiskSpace:       func(string) (uint64, error) { return 1024 * 1024, nil },
		StageFunc: func(stage, message string, partIndex, partCount int) {
			stages = append(stages, recordedStage{
				stage:     stage,
				message:   message,
				partIndex: partIndex,
				partCount: partCount,
			})
		},
	})

	_, err := fetcher.Fetch(t.Context(), "latest", "arm64", destDir, nil)
	require.NoError(t, err)
	assert.Equal(t, []recordedStage{
		{stage: "resolving", message: "Resolving latest VM release..."},
		{stage: "resolving", message: "Fetching image checksums..."},
		{stage: "resolving", message: "Preparing split image download...", partCount: 2},
		{stage: "downloading", message: "Downloading Aerial VM image (part 1 of 2)...", partIndex: 1, partCount: 2},
		{stage: "downloading", message: "Downloading Aerial VM image (part 2 of 2)...", partIndex: 2, partCount: 2},
		{stage: "verifying", message: "Verifying downloaded image checksum..."},
	}, stages)

	// Re-fetching with SetStageFunc replaced verifies cached image stage emission.
	var cachedStages []recordedStage
	fetcher.SetStageFunc(func(stage, message string, partIndex, partCount int) {
		cachedStages = append(cachedStages, recordedStage{
			stage:     stage,
			message:   message,
			partIndex: partIndex,
			partCount: partCount,
		})
	})

	_, err = fetcher.Fetch(t.Context(), "vm/v0.2.0", "arm64", destDir, nil)
	require.NoError(t, err)
	assert.Equal(t, []recordedStage{
		{stage: "resolving", message: "Fetching image checksums..."},
		{stage: "verifying", message: "Verifying cached VM image..."},
	}, cachedStages)
}

func TestAssetNameWithSuffix(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		arch    string
		suffix  string
		want    string
		wantErr bool
	}{
		{name: "default suffix when empty", arch: "amd64", suffix: "", want: "aerial-k3s-amd64.qcow2"},
		{name: "rootfs amd64", arch: "amd64", suffix: "-rootfs.tar.gz", want: "aerial-k3s-amd64-rootfs.tar.gz"},
		{name: "rootfs x86_64", arch: "x86_64", suffix: "-rootfs.tar.gz", want: "aerial-k3s-amd64-rootfs.tar.gz"},
		{name: "rootfs arm64", arch: "arm64", suffix: "-rootfs.tar.gz", want: "aerial-k3s-arm64-rootfs.tar.gz"},
		{name: "unsupported arch", arch: "riscv64", suffix: "-rootfs.tar.gz", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := AssetNameWithSuffix(tc.arch, tc.suffix)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestReleaseFetcher_FetchRootfsSplitParts(t *testing.T) {
	t.Parallel()

	p0 := []byte("rootfs-part-zero-")
	p1 := []byte("rootfs-part-one")
	full := append(append([]byte{}, p0...), p1...)

	sums := strings.Join([]string{
		sha256Hex(full) + "  aerial-k3s-amd64-rootfs.tar.gz",
		sha256Hex(p0) + "  aerial-k3s-amd64-rootfs.tar.gz.part00",
		sha256Hex(p1) + "  aerial-k3s-amd64-rootfs.tar.gz.part01",
	}, "\n") + "\n"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0.0/SHA256SUMS":
			_, _ = w.Write([]byte(sums))
		case "/v1.0.0/aerial-k3s-amd64-rootfs.tar.gz.part00":
			w.Header().Set("Content-Length", strconv.Itoa(len(p0)))
			if r.Method != http.MethodHead {
				_, _ = w.Write(p0)
			}
		case "/v1.0.0/aerial-k3s-amd64-rootfs.tar.gz.part01":
			w.Header().Set("Content-Length", strconv.Itoa(len(p1)))
			if r.Method != http.MethodHead {
				_, _ = w.Write(p1)
			}
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	destDir := t.TempDir()
	fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
		BaseURL:      srv.URL,
		AssetSuffix:  "-rootfs.tar.gz",
		HTTPClient:   srv.Client(),
		MinFreeBytes: 16,
		DiskSpace:    func(string) (uint64, error) { return 1024 * 1024, nil },
	})

	gotPath, err := fetcher.Fetch(t.Context(), "v1.0.0", "amd64", destDir, nil)
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(destDir, "aerial-k3s-amd64-rootfs.tar.gz"), gotPath)

	gotBytes, err := os.ReadFile(gotPath)
	require.NoError(t, err)
	assert.Equal(t, full, gotBytes)
}

func TestNewReleaseFetcher_DefaultHTTPClientHasNoTotalTimeout(t *testing.T) {
	t.Parallel()

	fetcher := NewReleaseFetcher(ReleaseFetcherConfig{})
	require.NotNil(t, fetcher.httpClient)
	assert.Zero(t, fetcher.httpClient.Timeout)
}

func TestReleaseFetcher_StalledBodyReadTriggersRetryRecovery(t *testing.T) {
	t.Parallel()

	payload := []byte("recovered-after-body-stall")
	digest := sha256Hex(payload)
	releaseStall := make(chan struct{})
	t.Cleanup(func() { close(releaseStall) })

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0.0/SHA256SUMS":
			_, _ = w.Write([]byte(digest + "  aerial-k3s-arm64.qcow2\n"))
		case "/v1.0.0/aerial-k3s-arm64.qcow2":
			if hits.Add(1) == 1 {
				w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(payload[:4])
				if flusher, ok := w.(http.Flusher); ok {
					flusher.Flush()
				}
				select {
				case <-r.Context().Done():
				case <-releaseStall:
				}
				return
			}
			_, _ = w.Write(payload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	destDir := t.TempDir()
	fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
		BaseURL:         srv.URL,
		HTTPClient:      srv.Client(),
		MinFreeBytes:    16,
		DiskSpace:       func(string) (uint64, error) { return 1024 * 1024, nil },
		MaxPartRetries:  2,
		RetryBackoff:    -1,
		ReadIdleTimeout: 50 * time.Millisecond,
	})

	gotPath, err := fetcher.Fetch(t.Context(), "v1.0.0", "arm64", destDir, nil)
	require.NoError(t, err)
	assert.Equal(t, int32(2), hits.Load())

	gotBytes, err := os.ReadFile(gotPath)
	require.NoError(t, err)
	assert.Equal(t, payload, gotBytes)
}

func writeTruncatedResponse(w http.ResponseWriter, fullLen int, partial []byte) {
	w.Header().Set("Content-Length", strconv.Itoa(fullLen))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(partial)
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		return
	}
	if conn, _, err := hj.Hijack(); err == nil {
		_ = conn.Close()
	}
}

func TestReleaseFetcher_SplitPartRetryRecovery(t *testing.T) {
	t.Parallel()

	p0 := []byte("part-zero-payload-")
	p1 := []byte("part-one-payload-complete")
	combined := append(append([]byte(nil), p0...), p1...)
	sums := strings.Join([]string{
		sha256Hex(combined) + "  aerial-k3s-arm64.qcow2",
		sha256Hex(p0) + "  aerial-k3s-arm64.qcow2.part00",
		sha256Hex(p1) + "  aerial-k3s-arm64.qcow2.part01",
	}, "\n") + "\n"

	tests := []struct {
		name           string
		failAttempts   int32
		failStatusCode int
		failBody       []byte
		truncateStream bool
		wantPart1Hits  int32
	}{
		{
			name:           "transient HTTP 503 recovers on retry",
			failAttempts:   2,
			failStatusCode: http.StatusServiceUnavailable,
			wantPart1Hits:  3,
		},
		{
			name:           "transient HTTP 429 recovers on retry",
			failAttempts:   1,
			failStatusCode: http.StatusTooManyRequests,
			wantPart1Hits:  2,
		},
		{
			name:           "mid-stream drop recovers on retry",
			failAttempts:   1,
			failStatusCode: http.StatusOK,
			failBody:       p1[:6],
			truncateStream: true,
			wantPart1Hits:  2,
		},
		{
			name:           "part sha256 mismatch recovers on retry",
			failAttempts:   1,
			failStatusCode: http.StatusOK,
			failBody:       []byte("corrupted-part-one-bytes!"),
			wantPart1Hits:  2,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var part1Hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1.0.0/SHA256SUMS":
					_, _ = w.Write([]byte(sums))
				case "/v1.0.0/aerial-k3s-arm64.qcow2.part00":
					w.Header().Set("Content-Length", strconv.Itoa(len(p0)))
					if r.Method != http.MethodHead {
						_, _ = w.Write(p0)
					}
				case "/v1.0.0/aerial-k3s-arm64.qcow2.part01":
					if r.Method == http.MethodHead {
						w.Header().Set("Content-Length", strconv.Itoa(len(p1)))
						w.WriteHeader(http.StatusOK)
						return
					}
					hit := part1Hits.Add(1)
					if hit <= tc.failAttempts && tc.truncateStream {
						writeTruncatedResponse(w, len(p1), tc.failBody)
						return
					}
					if hit <= tc.failAttempts && tc.failStatusCode != http.StatusOK {
						w.WriteHeader(tc.failStatusCode)
						return
					}
					if hit <= tc.failAttempts {
						_, _ = w.Write(tc.failBody)
						return
					}
					w.Header().Set("Content-Length", strconv.Itoa(len(p1)))
					_, _ = w.Write(p1)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			t.Cleanup(srv.Close)

			destDir := t.TempDir()
			fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
				BaseURL:        srv.URL,
				HTTPClient:     srv.Client(),
				MinFreeBytes:   32,
				DiskSpace:      func(string) (uint64, error) { return 1024 * 1024, nil },
				MaxPartRetries: 3,
				RetryBackoff:   -1,
			})

			var lastDownloaded, lastTotal int64
			gotPath, err := fetcher.Fetch(t.Context(), "v1.0.0", "arm64", destDir, func(downloaded, total int64) {
				lastDownloaded = downloaded
				lastTotal = total
			})
			require.NoError(t, err)
			assert.Equal(t, tc.wantPart1Hits, part1Hits.Load())
			assert.Equal(t, int64(len(combined)), lastDownloaded)
			assert.Equal(t, int64(len(combined)), lastTotal)

			gotBytes, err := os.ReadFile(gotPath)
			require.NoError(t, err)
			assert.Equal(t, combined, gotBytes)

			entries, err := os.ReadDir(destDir)
			require.NoError(t, err)
			require.Len(t, entries, 1)
			assert.Equal(t, "aerial-k3s-arm64.qcow2", entries[0].Name())
		})
	}
}

func TestReleaseFetcher_SingleAssetRetryRecovery(t *testing.T) {
	t.Parallel()

	payload := []byte("single-file-image-payload")
	digest := sha256Hex(payload)

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0.0/SHA256SUMS":
			_, _ = w.Write([]byte(digest + "  aerial-k3s-arm64.qcow2\n"))
		case "/v1.0.0/aerial-k3s-arm64.qcow2":
			if hits.Add(1) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write(payload)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	destDir := t.TempDir()
	fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
		BaseURL:        srv.URL,
		HTTPClient:     srv.Client(),
		MinFreeBytes:   16,
		DiskSpace:      func(string) (uint64, error) { return 1024 * 1024, nil },
		MaxPartRetries: 2,
		RetryBackoff:   -1,
	})

	gotPath, err := fetcher.Fetch(t.Context(), "v1.0.0", "arm64", destDir, nil)
	require.NoError(t, err)
	assert.Equal(t, int32(2), hits.Load())

	gotBytes, err := os.ReadFile(gotPath)
	require.NoError(t, err)
	assert.Equal(t, payload, gotBytes)
}

func TestReleaseFetcher_NonRetryableHTTP404FailsImmediately(t *testing.T) {
	t.Parallel()

	p0 := []byte("part-zero")
	p1 := []byte("part-one")
	combined := append(append([]byte(nil), p0...), p1...)
	sums := strings.Join([]string{
		sha256Hex(combined) + "  aerial-k3s-arm64.qcow2",
		sha256Hex(p0) + "  aerial-k3s-arm64.qcow2.part00",
		sha256Hex(p1) + "  aerial-k3s-arm64.qcow2.part01",
	}, "\n") + "\n"

	var part1Hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0.0/SHA256SUMS":
			_, _ = w.Write([]byte(sums))
		case "/v1.0.0/aerial-k3s-arm64.qcow2.part00":
			_, _ = w.Write(p0)
		case "/v1.0.0/aerial-k3s-arm64.qcow2.part01":
			if r.Method != http.MethodHead {
				part1Hits.Add(1)
			}
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	destDir := t.TempDir()
	fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
		BaseURL:        srv.URL,
		HTTPClient:     srv.Client(),
		MinFreeBytes:   16,
		DiskSpace:      func(string) (uint64, error) { return 1024 * 1024, nil },
		MaxPartRetries: 3,
		RetryBackoff:   -1,
	})

	_, err := fetcher.Fetch(t.Context(), "v1.0.0", "arm64", destDir, nil)
	require.ErrorContains(t, err, "HTTP 404")
	assert.Equal(t, int32(1), part1Hits.Load())

	entries, err := os.ReadDir(destDir)
	require.NoError(t, err)
	assert.Empty(t, entries)
}

func TestReleaseFetcher_ContextCancellationAbortsRetries(t *testing.T) {
	t.Parallel()

	p0 := []byte("part-zero")
	sums := strings.Join([]string{
		sha256Hex(p0) + "  aerial-k3s-arm64.qcow2",
		sha256Hex(p0) + "  aerial-k3s-arm64.qcow2.part00",
	}, "\n") + "\n"

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	var partHits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1.0.0/SHA256SUMS":
			_, _ = w.Write([]byte(sums))
		case "/v1.0.0/aerial-k3s-arm64.qcow2.part00":
			if r.Method == http.MethodHead {
				w.Header().Set("Content-Length", strconv.Itoa(len(p0)))
				w.WriteHeader(http.StatusOK)
				return
			}
			if partHits.Add(1) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				cancel()
				return
			}
			_, _ = w.Write(p0)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	destDir := t.TempDir()
	fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
		BaseURL:        srv.URL,
		HTTPClient:     srv.Client(),
		MinFreeBytes:   16,
		DiskSpace:      func(string) (uint64, error) { return 1024 * 1024, nil },
		MaxPartRetries: 3,
		RetryBackoff:   5 * time.Second,
	})

	_, err := fetcher.Fetch(ctx, "v1.0.0", "arm64", destDir, nil)
	require.Error(t, err)
	assert.Equal(t, int32(1), partHits.Load())

	entries, err := os.ReadDir(destDir)
	require.NoError(t, err)
	assert.Empty(t, entries)
}
