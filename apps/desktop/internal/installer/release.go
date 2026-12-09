package installer

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/samber/oops"
)

const (
	errDomain = "desktop.installer"

	DefaultBaseURL      = "https://github.com/azylman/aerial/releases/download"
	DefaultMinFreeBytes = 10 * 1024 * 1024 * 1024 // 10 GiB
	sumsFileName        = "SHA256SUMS"
)

// ProgressFunc reports download progress in bytes (total may be -1 if unknown).
type ProgressFunc func(downloaded, total int64)

// DiskSpaceChecker returns available free bytes on the filesystem containing dir.
type DiskSpaceChecker func(dir string) (uint64, error)

// ReleaseFetcherConfig configures a ReleaseFetcher.
type ReleaseFetcherConfig struct {
	BaseURL      string
	HTTPClient   *http.Client
	MinFreeBytes uint64
	DiskSpace    DiskSpaceChecker
}

// ReleaseFetcher downloads and verifies Aerial VM disk images from GitHub Releases.
type ReleaseFetcher struct {
	baseURL      string
	httpClient   *http.Client
	minFreeBytes uint64
	diskSpace    DiskSpaceChecker
}

// NewReleaseFetcher creates a ReleaseFetcher with sensible defaults.
func NewReleaseFetcher(cfg ReleaseFetcherConfig) *ReleaseFetcher {
	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{
			Transport: &http.Transport{},
			Timeout:   30 * time.Minute,
		}
	}
	minFree := cfg.MinFreeBytes
	if minFree == 0 {
		minFree = DefaultMinFreeBytes
	}
	diskSpace := cfg.DiskSpace
	if diskSpace == nil {
		diskSpace = defaultDiskSpaceChecker
	}
	return &ReleaseFetcher{
		baseURL:      baseURL,
		httpClient:   client,
		minFreeBytes: minFree,
		diskSpace:    diskSpace,
	}
}

func defaultDiskSpaceChecker(dir string) (uint64, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(dir, &stat); err != nil {
		return 0, oops.In(errDomain).With("dir", dir).Wrapf(err, "statfs failed")
	}
	return stat.Bavail * uint64(stat.Bsize), nil
}

// AssetName returns the expected qcow2 release asset filename for the given architecture.
func AssetName(arch string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(arch)) {
	case "arm64", "aarch64":
		return "aerial-k3s-arm64.qcow2", nil
	case "amd64", "x86_64":
		return "aerial-k3s-amd64.qcow2", nil
	default:
		return "", oops.In(errDomain).With("arch", arch).Errorf("unsupported release architecture %q", arch)
	}
}

// ParseSHA256SUMS extracts the expected lowercase hex SHA-256 digest for assetName.
func ParseSHA256SUMS(r io.Reader, assetName string) (string, error) {
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		digest := strings.ToLower(fields[0])
		name := strings.TrimPrefix(fields[1], "*")
		name = filepath.Base(name)
		if name != assetName {
			continue
		}
		if len(digest) != 64 {
			return "", oops.In(errDomain).With("asset", assetName).New("invalid sha256 digest length")
		}
		if _, err := hex.DecodeString(digest); err != nil {
			return "", oops.In(errDomain).With("asset", assetName).Wrapf(err, "invalid hex sha256 digest")
		}
		return digest, nil
	}
	if err := scanner.Err(); err != nil {
		return "", oops.In(errDomain).Wrapf(err, "scan SHA256SUMS")
	}
	return "", oops.In(errDomain).With("asset", assetName).Errorf("checksum not found for %s", assetName)
}

// Fetch downloads aerial-k3s-<arch>.qcow2 for version into destDir with SHA-256 verification and atomic rename.
func (f *ReleaseFetcher) Fetch(ctx context.Context, version, arch, destDir string, progress ProgressFunc) (string, error) {
	if strings.TrimSpace(version) == "" {
		return "", oops.In(errDomain).New("release version is required")
	}
	if strings.TrimSpace(destDir) == "" {
		return "", oops.In(errDomain).New("destination directory is required")
	}
	asset, err := AssetName(arch)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", oops.In(errDomain).With("dest_dir", destDir).Wrapf(err, "create destination directory")
	}

	expectedHash, err := f.fetchExpectedHash(ctx, version, asset)
	if err != nil {
		return "", err
	}

	destPath := filepath.Join(destDir, asset)
	if ok, err := verifyFileSHA256(destPath, expectedHash); err == nil && ok {
		return destPath, nil
	}

	freeBytes, err := f.diskSpace(destDir)
	if err != nil {
		return "", oops.In(errDomain).With("dest_dir", destDir).Wrapf(err, "check free disk space")
	}
	if freeBytes < f.minFreeBytes {
		return "", oops.In(errDomain).
			With("free_bytes", freeBytes).
			With("required_bytes", f.minFreeBytes).
			Errorf("insufficient free disk space: have %d bytes, need at least %d bytes", freeBytes, f.minFreeBytes)
	}

	assetURL := f.baseURL + "/" + version + "/" + asset
	if err := f.downloadAndVerify(ctx, assetURL, destDir, destPath, expectedHash, freeBytes, progress); err != nil {
		return "", err
	}
	return destPath, nil
}

func (f *ReleaseFetcher) fetchExpectedHash(ctx context.Context, version, asset string) (string, error) {
	sumsURL := f.baseURL + "/" + version + "/" + sumsFileName
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sumsURL, nil)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "build SHA256SUMS request")
	}
	resp, err := f.httpClient.Do(req)
	if err != nil {
		return "", oops.In(errDomain).With("url", sumsURL).Wrapf(err, "fetch SHA256SUMS")
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return "", oops.In(errDomain).
			With("url", sumsURL).
			With("status_code", resp.StatusCode).
			Errorf("fetch SHA256SUMS returned HTTP %d", resp.StatusCode)
	}
	return ParseSHA256SUMS(resp.Body, asset)
}

func (f *ReleaseFetcher) downloadAndVerify(
	ctx context.Context,
	assetURL, destDir, destPath, expectedHash string,
	freeBytes uint64,
	progress ProgressFunc,
) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, assetURL, nil)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "build asset request")
	}
	resp, err := f.httpClient.Do(req)
	if err != nil {
		return oops.In(errDomain).With("url", assetURL).Wrapf(err, "download release asset")
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return oops.In(errDomain).
			With("url", assetURL).
			With("status_code", resp.StatusCode).
			Errorf("download release asset returned HTTP %d", resp.StatusCode)
	}

	if resp.ContentLength > 0 && uint64(resp.ContentLength) > freeBytes {
		return oops.In(errDomain).
			With("free_bytes", freeBytes).
			With("content_length", resp.ContentLength).
			Errorf("insufficient free disk space for asset: have %d bytes, asset is %d bytes", freeBytes, resp.ContentLength)
	}

	tmpFile, err := os.CreateTemp(destDir, filepath.Base(destPath)+".tmp-*")
	if err != nil {
		return oops.In(errDomain).With("dest_dir", destDir).Wrapf(err, "create temp file")
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	writer := io.MultiWriter(tmpFile, hasher)
	if progress != nil {
		writer = &progressWriter{
			w:        writer,
			total:    resp.ContentLength,
			callback: progress,
		}
	}

	if _, err := io.Copy(writer, resp.Body); err != nil {
		if resp.ContentLength <= 0 {
			return oops.In(errDomain).With("url", assetURL).Wrapf(err, "stream release asset to disk (content length unknown; verify free disk space)")
		}
		return oops.In(errDomain).With("url", assetURL).Wrapf(err, "stream release asset to disk")
	}

	actualHash := hex.EncodeToString(hasher.Sum(nil))
	if actualHash != expectedHash {
		return oops.In(errDomain).
			With("expected_sha256", expectedHash).
			With("actual_sha256", actualHash).
			New("SHA-256 checksum mismatch")
	}

	if err := tmpFile.Sync(); err != nil {
		return oops.In(errDomain).Wrapf(err, "sync temp file")
	}
	if err := tmpFile.Close(); err != nil {
		return oops.In(errDomain).Wrapf(err, "close temp file")
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		return oops.In(errDomain).With("dest_path", destPath).Wrapf(err, "atomic rename release asset")
	}
	cleanup = false
	return nil
}

type progressWriter struct {
	w          io.Writer
	total      int64
	downloaded int64
	callback   ProgressFunc
}

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	if n > 0 {
		p.downloaded += int64(n)
		p.callback(p.downloaded, p.total)
	}
	return n, err
}

func verifyFileSHA256(path, expectedHash string) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()

	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return false, err
	}
	return hex.EncodeToString(h.Sum(nil)) == expectedHash, nil
}
