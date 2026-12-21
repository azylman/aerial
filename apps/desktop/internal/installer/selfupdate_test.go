package installer

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type tarFixtureEntry struct {
	name     string
	typeflag byte
	body     string
	linkname string
	mode     int64
}

func writeTarGzFixture(t *testing.T, archivePath string, entries []tarFixtureEntry) {
	t.Helper()
	f, err := os.Create(archivePath)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()

	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, entry := range entries {
		mode := entry.mode
		if mode == 0 {
			if entry.typeflag == tar.TypeDir {
				mode = 0o755
			} else {
				mode = 0o644
			}
		}
		hdr := &tar.Header{
			Name:     entry.name,
			Typeflag: entry.typeflag,
			Mode:     mode,
			Size:     int64(len(entry.body)),
			Linkname: entry.linkname,
		}
		require.NoError(t, tw.WriteHeader(hdr))
		if entry.typeflag == tar.TypeReg && len(entry.body) > 0 {
			_, err := tw.Write([]byte(entry.body))
			require.NoError(t, err)
		}
	}
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())
}

func validBundleEntries() []tarFixtureEntry {
	return []tarFixtureEntry{
		{name: "Aerial.app/", typeflag: tar.TypeDir, mode: 0o755},
		{name: "Aerial.app/Contents/", typeflag: tar.TypeDir, mode: 0o755},
		{name: "Aerial.app/Contents/MacOS/", typeflag: tar.TypeDir, mode: 0o755},
		{name: "Aerial.app/Contents/MacOS/Aerial", typeflag: tar.TypeReg, body: "#!/bin/sh\n", mode: 0o755},
		{name: "Aerial.app/Contents/Resources/", typeflag: tar.TypeDir, mode: 0o755},
		{name: "Aerial.app/Contents/Resources/entitlements-limactl.plist", typeflag: tar.TypeReg, body: "<plist/>", mode: 0o644},
		{name: "Aerial.app/Contents/Resources/lima/", typeflag: tar.TypeDir, mode: 0o755},
		{name: "Aerial.app/Contents/Resources/lima/bin/", typeflag: tar.TypeDir, mode: 0o755},
		{name: "Aerial.app/Contents/Resources/lima/bin/limactl", typeflag: tar.TypeReg, body: "#!/bin/sh\n", mode: 0o755},
		{name: "Aerial.app/Contents/Resources/limactl-link", typeflag: tar.TypeSymlink, linkname: "lima/bin/limactl"},
	}
}

func TestResolveAppBundlePath(t *testing.T) {
	t.Parallel()

	t.Run("valid_bundle_and_symlink", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		appDir := filepath.Join(root, "Aerial.app")
		binPath := filepath.Join(appDir, "Contents", "MacOS", "Aerial")
		require.NoError(t, os.MkdirAll(filepath.Dir(binPath), 0o755))
		require.NoError(t, os.WriteFile(binPath, []byte("bin"), 0o755))

		got, err := ResolveAppBundlePath(binPath)
		require.NoError(t, err)
		resolvedApp, err := filepath.EvalSymlinks(appDir)
		require.NoError(t, err)
		assert.Equal(t, resolvedApp, got)

		linkPath := filepath.Join(root, "aerial-link")
		require.NoError(t, os.Symlink(binPath, linkPath))
		gotFromLink, err := ResolveAppBundlePath(linkPath)
		require.NoError(t, err)
		assert.Equal(t, resolvedApp, gotFromLink)
	})

	t.Run("rejects_non_app_and_invalid_paths", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		plainBin := filepath.Join(root, "Aerial")
		require.NoError(t, os.WriteFile(plainBin, []byte("bin"), 0o755))

		_, err := ResolveAppBundlePath("")
		require.ErrorContains(t, err, "required")

		_, err = ResolveAppBundlePath(plainBin)
		require.ErrorContains(t, err, "Contents/MacOS")

		_, err = ResolveAppBundlePath(filepath.Join(root, "missing"))
		require.Error(t, err)

		dotApp := filepath.Join(root, ".app", "Contents", "MacOS", "Aerial")
		require.NoError(t, os.MkdirAll(filepath.Dir(dotApp), 0o755))
		require.NoError(t, os.WriteFile(dotApp, []byte("bin"), 0o755))
		_, err = ResolveAppBundlePath(dotApp)
		require.ErrorContains(t, err, ".app bundle")

		badContents := filepath.Join(root, "Aerial.app", "Other", "MacOS", "Aerial")
		require.NoError(t, os.MkdirAll(filepath.Dir(badContents), 0o755))
		require.NoError(t, os.WriteFile(badContents, []byte("bin"), 0o755))
		_, err = ResolveAppBundlePath(badContents)
		require.ErrorContains(t, err, "Contents")

		dirPath := filepath.Join(root, "Aerial.app", "Contents", "MacOS", "Dir")
		require.NoError(t, os.MkdirAll(dirPath, 0o755))
		_, err = ResolveAppBundlePath(dirPath)
		require.ErrorContains(t, err, "must be a file")
	})

	t.Run("rejects_unwritable_parent_dir", func(t *testing.T) {
		t.Parallel()
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("POSIX non-root directory permissions required")
		}
		parent := filepath.Join(t.TempDir(), "Applications")
		binPath := filepath.Join(parent, "Aerial.app", "Contents", "MacOS", "Aerial")
		require.NoError(t, os.MkdirAll(filepath.Dir(binPath), 0o755))
		require.NoError(t, os.WriteFile(binPath, []byte("bin"), 0o755))
		require.NoError(t, os.Chmod(parent, 0o555))
		t.Cleanup(func() { _ = os.Chmod(parent, 0o755) })

		_, err := ResolveAppBundlePath(binPath)
		require.ErrorContains(t, err, "not writable")
	})
}

func TestDesktopArchiveName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		goarch  string
		want    string
		wantErr bool
	}{
		{name: "arm64", goarch: "arm64", want: "Aerial-macos-arm64.tar.gz"},
		{name: "amd64", goarch: "amd64", want: "Aerial-macos-x86_64.tar.gz"},
		{name: "trim_and_case", goarch: " ARM64 ", want: "Aerial-macos-arm64.tar.gz"},
		{name: "unsupported_386", goarch: "386", wantErr: true},
		{name: "unsupported_empty", goarch: "", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := DesktopArchiveName(tc.goarch)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestValidateDesktopReleaseTag(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		tag     string
		wantErr bool
	}{
		{name: "valid_basic", tag: "desktop/v0.1.0"},
		{name: "valid_multi_digit", tag: "desktop/v1.23.45"},
		{name: "empty", tag: "", wantErr: true},
		{name: "whitespace", tag: " desktop/v0.1.0", wantErr: true},
		{name: "vm_prefix", tag: "vm/v0.1.0", wantErr: true},
		{name: "bare_v", tag: "v0.1.0", wantErr: true},
		{name: "prerelease_hyphen", tag: "desktop/v0.1.0-rc1", wantErr: true},
		{name: "double_v", tag: "desktop/vv0.1.0", wantErr: true},
		{name: "missing_patch", tag: "desktop/v0.1", wantErr: true},
		{name: "extra_segment", tag: "desktop/v0.1.0/extra", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := ValidateDesktopReleaseTag(tc.tag)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestFetchChecksumPlan_RetryAndSizeLimit(t *testing.T) {
	t.Parallel()

	t.Run("retries_transient_503", func(t *testing.T) {
		t.Parallel()
		payload := []byte("tar-gz-bytes")
		digest := sha256Hex(payload)
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/desktop/v1.0.0/SHA256SUMS" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if hits.Add(1) == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte(digest + "  Aerial-macos-arm64.tar.gz\n"))
		}))
		t.Cleanup(srv.Close)

		fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
			BaseURL:        srv.URL,
			HTTPClient:     srv.Client(),
			MaxPartRetries: 2,
			RetryBackoff:   -1,
		})
		plan, err := fetcher.fetchChecksumPlan(t.Context(), "desktop/v1.0.0", "Aerial-macos-arm64.tar.gz")
		require.NoError(t, err)
		assert.Equal(t, digest, plan.FullSHA256)
		assert.Equal(t, int32(2), hits.Load())
	})

	t.Run("rejects_oversized_sha256sums", func(t *testing.T) {
		t.Parallel()
		oversized := strings.Repeat("#", maxChecksumBodyBytes+10)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(oversized))
		}))
		t.Cleanup(srv.Close)

		fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
			BaseURL:        srv.URL,
			HTTPClient:     srv.Client(),
			MaxPartRetries: 1,
			RetryBackoff:   -1,
		})
		_, err := fetcher.fetchChecksumPlan(t.Context(), "desktop/v1.0.0", "Aerial-macos-arm64.tar.gz")
		require.ErrorContains(t, err, "maximum allowed size")
	})
}

func TestFetchDesktopArchive(t *testing.T) {
	t.Parallel()

	t.Run("happy_path_stages_and_disk_threshold_under_10gib", func(t *testing.T) {
		t.Parallel()
		payload := []byte("fake-macos-desktop-tarball")
		digest := sha256Hex(payload)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/desktop/v1.2.3/SHA256SUMS":
				_, _ = w.Write([]byte(digest + "  Aerial-macos-arm64.tar.gz\n"))
			case "/desktop/v1.2.3/Aerial-macos-arm64.tar.gz":
				w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
				if r.Method != http.MethodHead {
					_, _ = w.Write(payload)
				}
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		t.Cleanup(srv.Close)

		var (
			mu     sync.Mutex
			stages []string
		)
		fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
			BaseURL:      srv.URL,
			HTTPClient:   srv.Client(),
			MinFreeBytes: DefaultMinFreeBytes,                                                 // 10 GiB (must be ignored by FetchDesktopArchive)
			DiskSpace:    func(string) (uint64, error) { return 1 * 1024 * 1024 * 1024, nil }, // 1 GiB
			RetryBackoff: -1,
			StageFunc: func(stage, _ string, _, _ int) {
				mu.Lock()
				stages = append(stages, stage)
				mu.Unlock()
			},
		})

		gotPath, err := fetcher.FetchDesktopArchive(t.Context(), "desktop/v1.2.3", "arm64", t.TempDir(), nil)
		require.NoError(t, err)
		assert.Equal(t, "Aerial-macos-arm64.tar.gz", filepath.Base(gotPath))
		gotBytes, err := os.ReadFile(gotPath)
		require.NoError(t, err)
		assert.Equal(t, payload, gotBytes)
		assert.Contains(t, stages, "app_downloading")
		assert.Contains(t, stages, "app_verifying")
		assert.NotContains(t, stages, "downloading")
		assert.NotContains(t, stages, "verifying")
	})

	t.Run("retry_recovery_and_bad_checksum", func(t *testing.T) {
		t.Parallel()
		payload := []byte("recovered-desktop-archive")
		digest := sha256Hex(payload)
		var hits atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/desktop/v1.2.3/SHA256SUMS":
				_, _ = w.Write([]byte(digest + "  Aerial-macos-x86_64.tar.gz\n"))
			case "/desktop/v1.2.3/Aerial-macos-x86_64.tar.gz":
				if r.Method == http.MethodHead {
					w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
					return
				}
				if hits.Add(1) == 1 {
					_, _ = w.Write([]byte("corrupt-bytes"))
					return
				}
				_, _ = w.Write(payload)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		t.Cleanup(srv.Close)

		fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
			BaseURL:        srv.URL,
			HTTPClient:     srv.Client(),
			DiskSpace:      func(string) (uint64, error) { return 1024 * 1024 * 1024, nil },
			MaxPartRetries: 2,
			RetryBackoff:   -1,
		})
		gotPath, err := fetcher.FetchDesktopArchive(t.Context(), "desktop/v1.2.3", "amd64", t.TempDir(), nil)
		require.NoError(t, err)
		assert.Equal(t, int32(2), hits.Load())
		gotBytes, err := os.ReadFile(gotPath)
		require.NoError(t, err)
		assert.Equal(t, payload, gotBytes)

		badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/desktop/v1.2.3/SHA256SUMS" {
				_, _ = w.Write([]byte(digest + "  Aerial-macos-arm64.tar.gz\n"))
				return
			}
			_, _ = w.Write([]byte("always-bad"))
		}))
		t.Cleanup(badSrv.Close)
		badFetcher := NewReleaseFetcher(ReleaseFetcherConfig{
			BaseURL:        badSrv.URL,
			HTTPClient:     badSrv.Client(),
			DiskSpace:      func(string) (uint64, error) { return 1024 * 1024 * 1024, nil },
			MaxPartRetries: 1,
			RetryBackoff:   -1,
		})
		_, err = badFetcher.FetchDesktopArchive(t.Context(), "desktop/v1.2.3", "arm64", t.TempDir(), nil)
		require.ErrorContains(t, err, "checksum mismatch")
	})

	t.Run("enforces_desktop_free_space_threshold", func(t *testing.T) {
		t.Parallel()
		payload := []byte("small-payload")
		digest := sha256Hex(payload)
		const contentLen int64 = 400 * 1024 * 1024 // 400 MiB -> requires 800 MiB
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/desktop/v1.2.3/SHA256SUMS" {
				_, _ = w.Write([]byte(digest + "  Aerial-macos-arm64.tar.gz\n"))
				return
			}
			w.Header().Set("Content-Length", strconv.FormatInt(contentLen, 10))
		}))
		t.Cleanup(srv.Close)

		fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
			BaseURL:      srv.URL,
			HTTPClient:   srv.Client(),
			DiskSpace:    func(string) (uint64, error) { return 600 * 1024 * 1024, nil }, // < 800 MiB
			RetryBackoff: -1,
		})
		_, err := fetcher.FetchDesktopArchive(t.Context(), "desktop/v1.2.3", "arm64", t.TempDir(), nil)
		require.ErrorContains(t, err, "insufficient free disk space")
	})

	t.Run("rejects_https_to_http_redirect_downgrade", func(t *testing.T) {
		t.Parallel()
		plainSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("insecure"))
		}))
		t.Cleanup(plainSrv.Close)

		tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, plainSrv.URL+"/SHA256SUMS", http.StatusFound)
		}))
		t.Cleanup(tlsSrv.Close)

		fetcher := NewReleaseFetcher(ReleaseFetcherConfig{
			BaseURL:        tlsSrv.URL,
			DiskSpace:      func(string) (uint64, error) { return 1024 * 1024 * 1024, nil },
			MaxPartRetries: 1,
			RetryBackoff:   -1,
		})
		fetcher.httpClient.Transport = tlsSrv.Client().Transport
		_, err := fetcher.FetchDesktopArchive(t.Context(), "desktop/v1.2.3", "arm64", t.TempDir(), nil)
		require.ErrorContains(t, err, "non-HTTPS redirect")

		defaultFetcher := NewReleaseFetcher(ReleaseFetcherConfig{
			BaseURL: plainSrv.URL,
		})
		_, err = defaultFetcher.FetchDesktopArchive(t.Context(), "desktop/v1.2.3", "arm64", t.TempDir(), nil)
		require.ErrorContains(t, err, "must use https")
	})

	t.Run("check_https_redirect_rejects_too_many_redirects", func(t *testing.T) {
		t.Parallel()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "https://example.com", nil)
		require.NoError(t, err)
		via := make([]*http.Request, 10)
		err = checkHTTPSRedirect(req, via)
		require.ErrorContains(t, err, "10 redirects")
	})
}

func TestStageDesktopBundle(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX tar staging test")
	}
	tarPath, err := exec.LookPath("tar")
	require.NoError(t, err)

	t.Run("valid_bundle_preserves_exec_bit_and_0700_stage_dir", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		archive := filepath.Join(root, "Aerial-macos-arm64.tar.gz")
		writeTarGzFixture(t, archive, validBundleEntries())

		parentDir := filepath.Join(root, "Applications")
		require.NoError(t, os.MkdirAll(parentDir, 0o755))

		stageDir, stagedApp, err := StageDesktopBundle(t.Context(), tarPath, archive, parentDir)
		require.NoError(t, err)
		t.Cleanup(func() { _ = os.RemoveAll(stageDir) })

		assert.Equal(t, parentDir, filepath.Dir(stageDir))
		assert.Equal(t, filepath.Join(stageDir, "Aerial.app"), stagedApp)

		dirInfo, err := os.Stat(stageDir)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o700), dirInfo.Mode().Perm())

		binInfo, err := os.Stat(filepath.Join(stagedApp, "Contents", "MacOS", "Aerial"))
		require.NoError(t, err)
		assert.NotZero(t, binInfo.Mode().Perm()&0o111)
	})

	t.Run("rejects_traversal_and_outside_entries", func(t *testing.T) {
		t.Parallel()
		tests := []struct {
			name    string
			entry   tarFixtureEntry
			wantErr string
		}{
			{
				name:    "absolute_path",
				entry:   tarFixtureEntry{name: "/etc/passwd", typeflag: tar.TypeReg, body: "x"},
				wantErr: "absolute path",
			},
			{
				name:    "parent_traversal",
				entry:   tarFixtureEntry{name: "Aerial.app/../evil", typeflag: tar.TypeReg, body: "x"},
				wantErr: "traversal",
			},
			{
				name:    "outside_bundle",
				entry:   tarFixtureEntry{name: "Other.app/Contents/MacOS/X", typeflag: tar.TypeReg, body: "x"},
				wantErr: "outside Aerial.app",
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				root := t.TempDir()
				archive := filepath.Join(root, "bad.tar.gz")
				writeTarGzFixture(t, archive, []tarFixtureEntry{tc.entry})
				_, _, err := StageDesktopBundle(t.Context(), tarPath, archive, root)
				require.ErrorContains(t, err, tc.wantErr)
			})
		}
	})

	t.Run("rejects_escaping_symlink_and_missing_required_file", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()

		absLinkEntries := append(validBundleEntries(), tarFixtureEntry{
			name: "Aerial.app/Contents/Resources/abs-link", typeflag: tar.TypeSymlink, linkname: "/etc/passwd",
		})
		absArchive := filepath.Join(root, "abs-link.tar.gz")
		writeTarGzFixture(t, absArchive, absLinkEntries)
		_, _, err := StageDesktopBundle(t.Context(), tarPath, absArchive, root)
		require.ErrorContains(t, err, "absolute symlink")

		relLinkEntries := append(validBundleEntries(), tarFixtureEntry{
			name: "Aerial.app/Contents/Resources/escape-link", typeflag: tar.TypeSymlink, linkname: "../../../../etc/passwd",
		})
		relArchive := filepath.Join(root, "rel-link.tar.gz")
		writeTarGzFixture(t, relArchive, relLinkEntries)
		_, _, err = StageDesktopBundle(t.Context(), tarPath, relArchive, root)
		require.ErrorContains(t, err, "escapes app bundle")

		fifoEntries := append(validBundleEntries(), tarFixtureEntry{
			name: "Aerial.app/Contents/Resources/pipe", typeflag: tar.TypeFifo, mode: 0o644,
		})
		fifoArchive := filepath.Join(root, "fifo.tar.gz")
		writeTarGzFixture(t, fifoArchive, fifoEntries)
		_, _, err = StageDesktopBundle(t.Context(), tarPath, fifoArchive, root)
		require.ErrorContains(t, err, "FIFO")

		missingEntries := validBundleEntries()[:5]
		missingArchive := filepath.Join(root, "missing.tar.gz")
		writeTarGzFixture(t, missingArchive, missingEntries)
		_, _, err = StageDesktopBundle(t.Context(), tarPath, missingArchive, root)
		require.ErrorContains(t, err, "missing required bundle file")

		symlinkRequired := validBundleEntries()
		symlinkRequired[3] = tarFixtureEntry{
			name: "Aerial.app/Contents/MacOS/Aerial", typeflag: tar.TypeSymlink, linkname: "../Resources/entitlements-limactl.plist",
		}
		symReqArchive := filepath.Join(root, "sym-req.tar.gz")
		writeTarGzFixture(t, symReqArchive, symlinkRequired)
		_, _, err = StageDesktopBundle(t.Context(), tarPath, symReqArchive, root)
		require.ErrorContains(t, err, "not a regular file")
	})

	t.Run("requires_explicit_tar_path", func(t *testing.T) {
		t.Parallel()
		_, _, err := StageDesktopBundle(t.Context(), "", "/tmp/x.tar.gz", t.TempDir())
		require.ErrorContains(t, err, "tar binary path is required")
	})
}

func TestSignStagedMacBundle(t *testing.T) {
	t.Parallel()

	stagedApp := filepath.Join("/tmp", "stage", "Aerial.app")
	limactl := filepath.Join(stagedApp, "Contents", "Resources", "lima", "bin", "limactl")
	entitlements := filepath.Join(stagedApp, "Contents", "Resources", "entitlements-limactl.plist")

	t.Run("orders_commands_and_never_uses_deep", func(t *testing.T) {
		t.Parallel()
		var calls []string
		runner := func(_ context.Context, name string, args ...string) ([]byte, error) {
			calls = append(calls, name+" "+strings.Join(args, " "))
			if name == "codesign" && len(args) > 0 && args[0] == "-d" {
				return []byte("[Dict]\n  [Key] com.apple.security.virtualization\n"), nil
			}
			return nil, nil
		}

		err := signStagedMacBundle(t.Context(), stagedApp, runner)
		require.NoError(t, err)
		assert.Equal(t, []string{
			"xattr -cr " + stagedApp,
			"codesign --force --sign - --entitlements " + entitlements + " " + limactl,
			"codesign -d --entitlements - " + limactl,
			"codesign --force --sign - " + stagedApp,
		}, calls)
	})

	t.Run("fails_on_missing_entitlement_or_command_error", func(t *testing.T) {
		t.Parallel()
		missingEntRunner := func(_ context.Context, name string, args ...string) ([]byte, error) {
			if name == "codesign" && len(args) > 0 && args[0] == "-d" {
				return []byte("no entitlements"), nil
			}
			return nil, nil
		}
		err := signStagedMacBundle(t.Context(), stagedApp, missingEntRunner)
		require.ErrorContains(t, err, "missing virtualization entitlement")

		xattrFail := func(_ context.Context, name string, _ ...string) ([]byte, error) {
			if name == "xattr" {
				return []byte("xattr denied"), errors.New("exit 1")
			}
			return nil, nil
		}
		err = signStagedMacBundle(t.Context(), stagedApp, xattrFail)
		require.ErrorContains(t, err, "clear extended attributes")

		signFail := func(_ context.Context, name string, args ...string) ([]byte, error) {
			if name == "codesign" && len(args) > 0 && args[0] == "--force" && args[len(args)-1] == stagedApp {
				return []byte("sign failed"), errors.New("exit 1")
			}
			if name == "codesign" && len(args) > 0 && args[0] == "-d" {
				return []byte(limactlEntitlementKey), nil
			}
			return nil, nil
		}
		err = signStagedMacBundle(t.Context(), stagedApp, signFail)
		require.ErrorContains(t, err, "codesign staged app bundle")
	})
}

func runMacUpdaterScriptWithStubs(t *testing.T, stubPreamble string, args ...string) (string, error) {
	t.Helper()
	script := stubPreamble + "\n" + BuildMacUpdaterScript()
	cmdArgs := append([]string{"-c", script, "--"}, args...)
	out, err := exec.CommandContext(t.Context(), "/bin/sh", cmdArgs...).CombinedOutput()
	return string(out), err
}

func TestMacUpdaterScript(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX sh updater script test")
	}

	t.Run("happy_swap_clears_err_file_and_cleans_dirs", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		appDir := filepath.Join(root, "Aerial.app")
		stageDir := filepath.Join(root, ".aerial-update-1")
		stagedApp := filepath.Join(stageDir, "Aerial.app")
		backupDir := filepath.Join(root, ".aerial-backup-1")
		errFile := filepath.Join(root, "self-update-error.txt")
		openLog := filepath.Join(root, "open.log")

		require.NoError(t, os.MkdirAll(appDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(appDir, "version"), []byte("old"), 0o644))
		require.NoError(t, os.MkdirAll(stagedApp, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(stagedApp, "version"), []byte("new"), 0o644))
		require.NoError(t, os.MkdirAll(backupDir, 0o700))
		require.NoError(t, os.WriteFile(errFile, []byte("old error"), 0o600))

		preamble := `
kill() { return 1; }
sleep() { :; }
open() { printf '%s\n' "$*" > '` + openLog + `'; }
`
		out, err := runMacUpdaterScriptWithStubs(t, preamble, "999999", appDir, stagedApp, stageDir, backupDir, errFile)
		require.NoError(t, err, out)

		gotVer, err := os.ReadFile(filepath.Join(appDir, "version"))
		require.NoError(t, err)
		assert.Equal(t, "new", string(gotVer))
		assert.NoFileExists(t, errFile)
		assert.NoDirExists(t, stageDir)
		assert.NoDirExists(t, backupDir)

		gotOpen, err := os.ReadFile(openLog)
		require.NoError(t, err)
		assert.Equal(t, appDir+"\n", string(gotOpen))
	})

	t.Run("retries_transient_mv_failure_and_succeeds", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		appDir := filepath.Join(root, "Aerial.app")
		stageDir := filepath.Join(root, ".aerial-update-2")
		stagedApp := filepath.Join(stageDir, "Aerial.app")
		backupDir := filepath.Join(root, ".aerial-backup-2")
		errFile := filepath.Join(root, "self-update-error.txt")
		mvCount := filepath.Join(root, "mv.count")

		require.NoError(t, os.MkdirAll(appDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(appDir, "version"), []byte("old"), 0o644))
		require.NoError(t, os.MkdirAll(stagedApp, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(stagedApp, "version"), []byte("new"), 0o644))
		require.NoError(t, os.MkdirAll(backupDir, 0o700))

		preamble := `
kill() { return 1; }
sleep() { :; }
open() { :; }
mv() {
  c=0
  if [ -f '` + mvCount + `' ]; then c=$(cat '` + mvCount + `'); fi
  c=$((c + 1))
  printf '%s' "$c" > '` + mvCount + `'
  if [ "$c" -eq 1 ]; then return 1; fi
  command mv "$@"
}
`
		out, err := runMacUpdaterScriptWithStubs(t, preamble, "999999", appDir, stagedApp, stageDir, backupDir, errFile)
		require.NoError(t, err, out)

		gotVer, err := os.ReadFile(filepath.Join(appDir, "version"))
		require.NoError(t, err)
		assert.Equal(t, "new", string(gotVer))
		assert.NoDirExists(t, stageDir)
		assert.NoDirExists(t, backupDir)
	})

	t.Run("exhausted_retries_rollback_without_nesting_and_write_err_file", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		appDir := filepath.Join(root, "Aerial.app")
		stageDir := filepath.Join(root, ".aerial-update-3")
		stagedApp := filepath.Join(stageDir, "Aerial.app")
		backupDir := filepath.Join(root, ".aerial-backup-3")
		errFile := filepath.Join(root, "self-update-error.txt")
		openLog := filepath.Join(root, "open.log")

		require.NoError(t, os.MkdirAll(appDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(appDir, "version"), []byte("old"), 0o644))
		require.NoError(t, os.MkdirAll(stagedApp, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(stagedApp, "version"), []byte("new"), 0o644))
		require.NoError(t, os.MkdirAll(backupDir, 0o700))

		// Allow backup move, fail every move of staged_app after leaving a partial app_dir behind,
		// then allow restore move of backup_app -> app_dir.
		preamble := `
kill() { return 1; }
sleep() { :; }
open() { printf '%s\n' "$*" > '` + openLog + `'; }
mv() {
  for a in "$@"; do
    if [ "$a" = '` + stagedApp + `' ]; then
      mkdir -p '` + appDir + `'
      echo partial > '` + filepath.Join(appDir, "partial") + `'
      return 1
    fi
  done
  command mv "$@"
}
`
		_, err := runMacUpdaterScriptWithStubs(t, preamble, "999999", appDir, stagedApp, stageDir, backupDir, errFile)
		require.Error(t, err)

		gotVer, err := os.ReadFile(filepath.Join(appDir, "version"))
		require.NoError(t, err)
		assert.Equal(t, "old", string(gotVer))
		assert.NoDirExists(t, filepath.Join(appDir, "Aerial.app"))
		assert.NoFileExists(t, filepath.Join(appDir, "partial"))
		assert.NoDirExists(t, stageDir)
		assert.NoDirExists(t, backupDir)

		gotErr, err := os.ReadFile(errFile)
		require.NoError(t, err)
		assert.Contains(t, string(gotErr), "Retry Update")

		gotOpen, err := os.ReadFile(openLog)
		require.NoError(t, err)
		assert.Equal(t, appDir+"\n", string(gotOpen))
	})

	t.Run("pid_wait_timeout_writes_err_file_and_cleans_up", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		appDir := filepath.Join(root, "Aerial.app")
		stageDir := filepath.Join(root, ".aerial-update-4")
		stagedApp := filepath.Join(stageDir, "Aerial.app")
		backupDir := filepath.Join(root, ".aerial-backup-4")
		errFile := filepath.Join(root, "self-update-error.txt")
		openLog := filepath.Join(root, "open.log")

		require.NoError(t, os.MkdirAll(appDir, 0o755))
		require.NoError(t, os.MkdirAll(stagedApp, 0o755))
		require.NoError(t, os.MkdirAll(backupDir, 0o700))

		preamble := `
kill() { return 0; }
sleep() { :; }
open() { printf '%s\n' "$*" > '` + openLog + `'; }
`
		_, err := runMacUpdaterScriptWithStubs(t, preamble, "12345", appDir, stagedApp, stageDir, backupDir, errFile)
		require.Error(t, err)

		gotErr, err := os.ReadFile(errFile)
		require.NoError(t, err)
		assert.Contains(t, string(gotErr), "Retry Update")
		assert.NoDirExists(t, stageDir)
		assert.NoDirExists(t, backupDir)

		gotOpen, err := os.ReadFile(openLog)
		require.NoError(t, err)
		assert.Equal(t, appDir+"\n", string(gotOpen))
	})

	t.Run("rejects_invalid_args", func(t *testing.T) {
		t.Parallel()
		const stubPreamble = `
mv() { echo "unexpected mv $*" >&2; return 99; }
sleep() { :; }
open() { echo "unexpected open $*" >&2; return 99; }
kill() { return 1; }
`
		tests := []struct {
			name    string
			args    []string
			wantErr string
		}{
			{
				name:    "wrong_arg_count",
				args:    []string{"1", "/a", "/b"},
				wantErr: "invalid argument count",
			},
			{
				name:    "non_numeric_pid",
				args:    []string{"abc", "/a", "/b", "/c", "/d", "/e"},
				wantErr: "invalid pid",
			},
			{
				name:    "empty_argument",
				args:    []string{"1", "", "/b", "/c", "/d", "/e"},
				wantErr: "empty updater argument",
			},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				out, err := runMacUpdaterScriptWithStubs(t, stubPreamble, tc.args...)
				require.Error(t, err)
				assert.Contains(t, out, tc.wantErr)
			})
		}
	})
}

func TestSpawnDetachedUpdater_Validation(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		err := SpawnDetachedUpdater(MacUpdaterArgs{})
		require.ErrorContains(t, err, "not supported")
		return
	}
	err := SpawnDetachedUpdater(MacUpdaterArgs{OldPID: 0})
	require.ErrorContains(t, err, "positive")
	err = SpawnDetachedUpdater(MacUpdaterArgs{OldPID: 10})
	require.ErrorContains(t, err, "required")
}
