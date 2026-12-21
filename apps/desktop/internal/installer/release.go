package installer

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/samber/oops"
)

const (
	errDomain = "desktop.installer"

	DefaultBaseURL         = "https://github.com/azylman/aerial/releases/download"
	DefaultReleasesFeedURL = "https://github.com/azylman/aerial/releases.atom"
	DefaultMinFreeBytes    = 10 * 1024 * 1024 * 1024 // 10 GiB
	DefaultAssetSuffix     = ".qcow2"
	DefaultMaxPartRetries  = 3
	DefaultRetryBackoff    = 500 * time.Millisecond
	DefaultReadIdleTimeout = 60 * time.Second
	maxChecksumBodyBytes   = 1 << 20 // 1 MiB
	sumsFileName           = "SHA256SUMS"
)

var errInsufficientDiskSpace = errors.New("insufficient free disk space")

// ProgressFunc reports download progress in bytes (total may be -1 if unknown).
type ProgressFunc func(downloaded, total int64)

// StageFunc reports high-level fetch lifecycle phases and optional 1-indexed split-part counts.
type StageFunc func(stage, message string, partIndex, partCount int)

// DiskSpaceChecker returns available free bytes on the filesystem containing dir.
type DiskSpaceChecker func(dir string) (uint64, error)

// ReleaseFetcherConfig configures a ReleaseFetcher.
type ReleaseFetcherConfig struct {
	BaseURL         string
	ReleasesFeedURL string
	AssetSuffix     string
	HTTPClient      *http.Client
	MinFreeBytes    uint64
	DiskSpace       DiskSpaceChecker
	StageFunc       StageFunc
	MaxPartRetries  int
	RetryBackoff    time.Duration
	ReadIdleTimeout time.Duration
}

// ReleaseFetcher downloads and verifies Aerial VM disk images from GitHub Releases.
type ReleaseFetcher struct {
	baseURL           string
	releasesFeedURL   string
	assetSuffix       string
	httpClient        *http.Client
	usesDefaultClient bool
	minFreeBytes      uint64
	diskSpace         DiskSpaceChecker
	maxPartRetries    int
	retryBackoff      time.Duration
	readIdleTimeout   time.Duration
	stageMu           sync.RWMutex
	stageFunc         StageFunc
}

func checkHTTPSRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return oops.In(errDomain).New("stopped after 10 redirects")
	}
	if !strings.EqualFold(req.URL.Scheme, "https") {
		return oops.In(errDomain).
			With("url", req.URL.Redacted()).
			Errorf("refusing non-HTTPS redirect to scheme %q", req.URL.Scheme)
	}
	return nil
}

// NewReleaseFetcher creates a ReleaseFetcher with sensible defaults.
func NewReleaseFetcher(cfg ReleaseFetcherConfig) *ReleaseFetcher {
	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	if baseURL == "" {
		baseURL = DefaultBaseURL
	}
	releasesFeedURL := strings.TrimSpace(cfg.ReleasesFeedURL)
	if releasesFeedURL == "" {
		releasesFeedURL = DefaultReleasesFeedURL
	}
	usesDefaultClient := cfg.HTTPClient == nil
	client := cfg.HTTPClient
	if client == nil {
		dialer := &net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}
		client = &http.Client{
			CheckRedirect: checkHTTPSRedirect,
			Transport: &http.Transport{
				Proxy:                 http.ProxyFromEnvironment,
				DialContext:           dialer.DialContext,
				TLSHandshakeTimeout:   15 * time.Second,
				ResponseHeaderTimeout: 30 * time.Second,
				IdleConnTimeout:       90 * time.Second,
				ExpectContinueTimeout: 1 * time.Second,
			},
		}
	}
	minFree := cfg.MinFreeBytes
	if minFree == 0 {
		minFree = DefaultMinFreeBytes
	}
	assetSuffix := strings.TrimSpace(cfg.AssetSuffix)
	if assetSuffix == "" {
		assetSuffix = DefaultAssetSuffix
	}
	diskSpace := cfg.DiskSpace
	if diskSpace == nil {
		diskSpace = defaultDiskSpaceChecker
	}
	maxPartRetries := cfg.MaxPartRetries
	if maxPartRetries <= 0 {
		maxPartRetries = DefaultMaxPartRetries
	}
	retryBackoff := cfg.RetryBackoff
	switch {
	case retryBackoff < 0:
		retryBackoff = 0
	case retryBackoff == 0:
		retryBackoff = DefaultRetryBackoff
	}
	readIdleTimeout := cfg.ReadIdleTimeout
	if readIdleTimeout <= 0 {
		readIdleTimeout = DefaultReadIdleTimeout
	}
	return &ReleaseFetcher{
		baseURL:           baseURL,
		releasesFeedURL:   releasesFeedURL,
		assetSuffix:       assetSuffix,
		httpClient:        client,
		usesDefaultClient: usesDefaultClient,
		minFreeBytes:      minFree,
		diskSpace:         diskSpace,
		maxPartRetries:    maxPartRetries,
		retryBackoff:      retryBackoff,
		readIdleTimeout:   readIdleTimeout,
		stageFunc:         cfg.StageFunc,
	}
}

// SetStageFunc attaches or replaces the stage callback invoked during Fetch.
func (f *ReleaseFetcher) SetStageFunc(fn StageFunc) {
	f.stageMu.Lock()
	f.stageFunc = fn
	f.stageMu.Unlock()
}

func (f *ReleaseFetcher) emitStage(stage, message string, partIndex, partCount int) {
	f.stageMu.RLock()
	fn := f.stageFunc
	f.stageMu.RUnlock()
	if fn != nil {
		fn(stage, message, partIndex, partCount)
	}
}

// AssetName returns the expected qcow2 release asset filename for the given architecture.
func AssetName(arch string) (string, error) {
	return AssetNameWithSuffix(arch, DefaultAssetSuffix)
}

// AssetNameWithSuffix returns the expected release asset filename for the given architecture and suffix.
func AssetNameWithSuffix(arch, suffix string) (string, error) {
	suffix = strings.TrimSpace(suffix)
	if suffix == "" {
		suffix = DefaultAssetSuffix
	}
	switch strings.ToLower(strings.TrimSpace(arch)) {
	case "arm64", "aarch64":
		return "aerial-k3s-arm64" + suffix, nil
	case "amd64", "x86_64":
		return "aerial-k3s-amd64" + suffix, nil
	default:
		return "", oops.In(errDomain).With("arch", arch).Errorf("unsupported release architecture %q", arch)
	}
}

// AssetPart describes a single split release asset part and its expected SHA-256 digest.
type AssetPart struct {
	Name   string
	SHA256 string
}

// AssetChecksumPlan describes the expected full-asset SHA-256 digest and any split parts.
type AssetChecksumPlan struct {
	FullSHA256 string
	Parts      []AssetPart
}

func validateSHA256Digest(digest, assetName string) error {
	if len(digest) != 64 {
		return oops.In(errDomain).With("asset", assetName).New("invalid sha256 digest length")
	}
	if _, err := hex.DecodeString(digest); err != nil {
		return oops.In(errDomain).With("asset", assetName).Wrapf(err, "invalid hex sha256 digest")
	}
	return nil
}

// ParseAssetChecksumPlan extracts the expected full-asset SHA-256 digest and any
// lexicographically sorted split part digests (<assetName>.part*) from SHA256SUMS.
func ParseAssetChecksumPlan(r io.Reader, assetName string) (AssetChecksumPlan, error) {
	var plan AssetChecksumPlan
	partPrefix := assetName + ".part"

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
		name := filepath.Base(strings.TrimPrefix(fields[1], "*"))
		switch {
		case name == assetName:
			if err := validateSHA256Digest(digest, assetName); err != nil {
				return AssetChecksumPlan{}, err
			}
			plan.FullSHA256 = digest
		case strings.HasPrefix(name, partPrefix):
			if err := validateSHA256Digest(digest, name); err != nil {
				return AssetChecksumPlan{}, err
			}
			plan.Parts = append(plan.Parts, AssetPart{
				Name:   name,
				SHA256: digest,
			})
		}
	}
	if err := scanner.Err(); err != nil {
		return AssetChecksumPlan{}, oops.In(errDomain).Wrapf(err, "scan SHA256SUMS")
	}
	if plan.FullSHA256 == "" {
		return AssetChecksumPlan{}, oops.In(errDomain).With("asset", assetName).Errorf("checksum not found for %s", assetName)
	}
	slices.SortFunc(plan.Parts, func(a, b AssetPart) int {
		return strings.Compare(a.Name, b.Name)
	})
	return plan, nil
}

// ParseSHA256SUMS extracts the expected lowercase hex SHA-256 digest for assetName.
func ParseSHA256SUMS(r io.Reader, assetName string) (string, error) {
	plan, err := ParseAssetChecksumPlan(r, assetName)
	if err != nil {
		return "", err
	}
	return plan.FullSHA256, nil
}

type atomReleasesFeed struct {
	Entries []atomReleaseEntry `xml:"entry"`
}

type atomReleaseEntry struct {
	ID string `xml:"id"`
}

func extractAtomReleaseTag(id string) string {
	const marker = "Repository/"
	_, rest, ok := strings.Cut(strings.TrimSpace(id), marker)
	if !ok {
		return ""
	}
	_, tag, ok := strings.Cut(rest, "/")
	if !ok {
		return ""
	}
	return strings.TrimSpace(tag)
}

func (f *ReleaseFetcher) fetchReleasesFeed(ctx context.Context) (atomReleasesFeed, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.releasesFeedURL, nil)
	if err != nil {
		return atomReleasesFeed{}, oops.In(errDomain).With("url", f.releasesFeedURL).Wrapf(err, "build releases feed request")
	}
	req.Header.Set("Accept", "application/atom+xml")
	req.Header.Set("User-Agent", "aerial-desktop")

	resp, err := f.httpClient.Do(req)
	if err != nil {
		return atomReleasesFeed{}, oops.In(errDomain).With("url", f.releasesFeedURL).Wrapf(err, "fetch releases feed")
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return atomReleasesFeed{}, oops.In(errDomain).
			With("url", f.releasesFeedURL).
			With("status_code", resp.StatusCode).
			Errorf("releases feed returned HTTP %d", resp.StatusCode)
	}

	var feed atomReleasesFeed
	if err := xml.NewDecoder(resp.Body).Decode(&feed); err != nil {
		return atomReleasesFeed{}, oops.In(errDomain).With("url", f.releasesFeedURL).Wrapf(err, "decode releases feed")
	}
	return feed, nil
}

// ResolveLatestVMVersion queries the GitHub Releases Atom feed and returns the latest
// published stable VM release tag, preferring "vm/v*" and falling back to "vm-*".
func (f *ReleaseFetcher) ResolveLatestVMVersion(ctx context.Context) (string, error) {
	feed, err := f.fetchReleasesFeed(ctx)
	if err != nil {
		return "", err
	}

	var legacyTag string
	for _, entry := range feed.Entries {
		tag := extractAtomReleaseTag(entry.ID)
		if tag == "" {
			continue
		}
		if suffix, ok := strings.CutPrefix(tag, "vm/v"); ok && !strings.Contains(suffix, "-") {
			return tag, nil
		}
		if legacyTag == "" && strings.HasPrefix(tag, "vm-") {
			legacyTag = tag
		}
	}
	if legacyTag != "" {
		return legacyTag, nil
	}
	return "", oops.In(errDomain).With("url", f.releasesFeedURL).New("no published VM release found")
}

func formatByteSize(bytes uint64) string {
	const (
		mb = 1024 * 1024
		gb = 1024 * 1024 * 1024
	)
	if bytes >= gb {
		return fmt.Sprintf("%.1f GB", float64(bytes)/float64(gb))
	}
	return fmt.Sprintf("%.0f MB", float64(bytes)/float64(mb))
}

// Fetch downloads aerial-k3s-<arch>.qcow2 for version into destDir with SHA-256 verification and atomic rename.
func (f *ReleaseFetcher) Fetch(ctx context.Context, version, arch, destDir string, progress ProgressFunc) (string, error) {
	version = strings.TrimSpace(version)
	if version == "" {
		return "", oops.In(errDomain).New("release version is required")
	}
	if strings.TrimSpace(destDir) == "" {
		return "", oops.In(errDomain).New("destination directory is required")
	}
	asset, err := AssetNameWithSuffix(arch, f.assetSuffix)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", oops.In(errDomain).With("dest_dir", destDir).Wrapf(err, "create destination directory")
	}

	if strings.EqualFold(version, "latest") {
		f.emitStage("resolving", "Checking for latest release...", 0, 0)
		resolved, err := f.ResolveLatestVMVersion(ctx)
		if err != nil {
			return "", err
		}
		version = resolved
	}

	f.emitStage("resolving", "Verifying release details...", 0, 0)
	plan, err := f.fetchChecksumPlan(ctx, version, asset)
	if err != nil {
		return "", err
	}

	destPath := filepath.Join(destDir, asset)
	if _, statErr := os.Stat(destPath); statErr == nil {
		f.emitStage("verifying", "Verifying downloaded files...", 0, 0)
		if ok, err := verifyFileSHA256(destPath, plan.FullSHA256); err == nil && ok {
			return destPath, nil
		}
	}

	freeBytes, err := f.diskSpace(destDir)
	if err != nil {
		return "", oops.In(errDomain).With("dest_dir", destDir).Wrapf(err, "check free disk space")
	}
	if freeBytes < f.minFreeBytes {
		return "", oops.In(errDomain).
			With("free_bytes", freeBytes).
			With("required_bytes", f.minFreeBytes).
			Errorf("insufficient free disk space: %s available, need at least %s", formatByteSize(freeBytes), formatByteSize(f.minFreeBytes))
	}

	if len(plan.Parts) > 0 {
		if err := f.downloadPartsAndVerify(ctx, version, destDir, destPath, plan, freeBytes, progress); err != nil {
			return "", err
		}
		return destPath, nil
	}

	assetURL := f.baseURL + "/" + version + "/" + asset
	if err := f.downloadAndVerify(ctx, assetURL, destDir, destPath, plan.FullSHA256, freeBytes, progress); err != nil {
		return "", err
	}
	return destPath, nil
}

func (f *ReleaseFetcher) fetchChecksumPlan(ctx context.Context, version, asset string) (AssetChecksumPlan, error) {
	sumsURL := f.baseURL + "/" + version + "/" + sumsFileName
	var plan AssetChecksumPlan
	err := f.retryDownload(ctx, func() (bool, error) {
		p, retryable, err := f.fetchChecksumPlanAttempt(ctx, sumsURL, asset)
		if err != nil {
			return retryable, err
		}
		plan = p
		return false, nil
	})
	if err != nil {
		return AssetChecksumPlan{}, err
	}
	return plan, nil
}

func (f *ReleaseFetcher) fetchChecksumPlanAttempt(ctx context.Context, sumsURL, asset string) (AssetChecksumPlan, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sumsURL, nil)
	if err != nil {
		return AssetChecksumPlan{}, false, oops.In(errDomain).Wrapf(err, "build SHA256SUMS request")
	}
	resp, err := f.httpClient.Do(req)
	if err != nil {
		return AssetChecksumPlan{}, ctx.Err() == nil, oops.In(errDomain).With("url", sumsURL).Wrapf(err, "fetch SHA256SUMS")
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxChecksumBodyBytes+1))
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return AssetChecksumPlan{}, isRetryableHTTPStatus(resp.StatusCode), oops.In(errDomain).
			With("url", sumsURL).
			With("status_code", resp.StatusCode).
			Errorf("fetch SHA256SUMS returned HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxChecksumBodyBytes+1))
	if err != nil {
		return AssetChecksumPlan{}, ctx.Err() == nil, oops.In(errDomain).With("url", sumsURL).Wrapf(err, "read SHA256SUMS")
	}
	if int64(len(data)) > maxChecksumBodyBytes {
		return AssetChecksumPlan{}, false, oops.In(errDomain).
			With("url", sumsURL).
			With("max_bytes", maxChecksumBodyBytes).
			New("SHA256SUMS exceeds maximum allowed size")
	}
	plan, err := ParseAssetChecksumPlan(bytes.NewReader(data), asset)
	if err != nil {
		return AssetChecksumPlan{}, false, err
	}
	return plan, false, nil
}

func (f *ReleaseFetcher) downloadPartsAndVerify(
	ctx context.Context,
	version, destDir, destPath string,
	plan AssetChecksumPlan,
	freeBytes uint64,
	progress ProgressFunc,
) error {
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

	fullHasher := sha256.New()
	partCount := len(plan.Parts)
	f.emitStage("resolving", "Preparing download...", 0, partCount)
	totalBytes := f.probePartsTotalBytes(ctx, version, plan.Parts)
	var cumulativeWritten int64
	for i, part := range plan.Parts {
		f.emitStage("downloading", fmt.Sprintf("Downloading Aerial (part %d of %d)...", i+1, partCount), i+1, partCount)
		partURL := f.baseURL + "/" + version + "/" + part.Name
		if err := f.downloadPartWithRetry(ctx, partURL, part, destDir, tmpFile, fullHasher, freeBytes, totalBytes, &cumulativeWritten, progress); err != nil {
			return err
		}
	}

	f.emitStage("verifying", "Verifying download integrity...", 0, 0)
	actualFullHash := hex.EncodeToString(fullHasher.Sum(nil))
	if actualFullHash != plan.FullSHA256 {
		return oops.In(errDomain).
			With("expected_sha256", plan.FullSHA256).
			With("actual_sha256", actualFullHash).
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

func (f *ReleaseFetcher) probePartsTotalBytes(ctx context.Context, version string, parts []AssetPart) int64 {
	var total int64
	for _, part := range parts {
		partURL := f.baseURL + "/" + version + "/" + part.Name
		req, err := http.NewRequestWithContext(ctx, http.MethodHead, partURL, nil)
		if err != nil {
			return -1
		}
		resp, err := f.httpClient.Do(req)
		if err != nil {
			return -1
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || resp.ContentLength <= 0 {
			return -1
		}
		total += resp.ContentLength
	}
	if total <= 0 {
		return -1
	}
	return total
}

func isRetryableHTTPStatus(statusCode int) bool {
	return statusCode == http.StatusTooManyRequests || statusCode >= http.StatusInternalServerError
}

func (f *ReleaseFetcher) waitRetryBackoff(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return oops.In(errDomain).Wrapf(err, "download cancelled before retry")
	}
	if f.retryBackoff <= 0 {
		return nil
	}
	timer := time.NewTimer(f.retryBackoff)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return oops.In(errDomain).Wrapf(ctx.Err(), "download cancelled during retry backoff")
	case <-timer.C:
		return nil
	}
}

func (f *ReleaseFetcher) retryDownload(ctx context.Context, attemptFn func() (bool, error)) error {
	var lastErr error
	for attempt := 0; attempt <= f.maxPartRetries; attempt++ {
		retryable, err := attemptFn()
		if err == nil {
			return nil
		}
		lastErr = err
		if !retryable || attempt == f.maxPartRetries || ctx.Err() != nil {
			return err
		}
		if waitErr := f.waitRetryBackoff(ctx); waitErr != nil {
			return waitErr
		}
	}
	return lastErr
}

func (f *ReleaseFetcher) downloadPartWithRetry(
	ctx context.Context,
	partURL string,
	part AssetPart,
	destDir string,
	dst io.Writer,
	fullHasher io.Writer,
	freeBytes uint64,
	totalBytes int64,
	cumulativeWritten *int64,
	progress ProgressFunc,
) error {
	partStartOffset := *cumulativeWritten
	return f.retryDownload(ctx, func() (bool, error) {
		*cumulativeWritten = partStartOffset
		partTmpPath, retryable, err := f.downloadPart(ctx, partURL, part, destDir, freeBytes, totalBytes, cumulativeWritten, progress)
		if err != nil {
			*cumulativeWritten = partStartOffset
			return retryable, err
		}
		return false, copyVerifiedPartAndRemove(partTmpPath, part.Name, dst, fullHasher)
	})
}

func copyVerifiedPartAndRemove(partTmpPath, partName string, dst, fullHasher io.Writer) error {
	defer func() {
		_ = os.Remove(partTmpPath)
	}()
	partFile, err := os.Open(partTmpPath)
	if err != nil {
		return oops.In(errDomain).With("part", partName).Wrapf(err, "open verified part temp file")
	}
	defer func() {
		_ = partFile.Close()
	}()
	if _, err := io.Copy(io.MultiWriter(dst, fullHasher), partFile); err != nil {
		return oops.In(errDomain).With("part", partName).Wrapf(err, "append verified part to assembled image")
	}
	return nil
}

type idleTimeoutReader struct {
	r       io.Reader
	timeout time.Duration
	timer   *time.Timer
}

func newIdleTimeoutReader(r io.Reader, timeout time.Duration, cancel context.CancelFunc) *idleTimeoutReader {
	return &idleTimeoutReader{
		r:       r,
		timeout: timeout,
		timer:   time.AfterFunc(timeout, cancel),
	}
}

func (ir *idleTimeoutReader) Read(p []byte) (int, error) {
	ir.timer.Reset(ir.timeout)
	n, err := ir.r.Read(p)
	if n > 0 {
		ir.timer.Reset(ir.timeout)
	}
	return n, err
}

func (ir *idleTimeoutReader) Stop() {
	ir.timer.Stop()
}

func (f *ReleaseFetcher) downloadPart(
	ctx context.Context,
	partURL string,
	part AssetPart,
	destDir string,
	freeBytes uint64,
	totalBytes int64,
	cumulativeWritten *int64,
	progress ProgressFunc,
) (string, bool, error) {
	attemptCtx, cancelAttempt := context.WithCancel(ctx)
	defer cancelAttempt()

	req, err := http.NewRequestWithContext(attemptCtx, http.MethodGet, partURL, nil)
	if err != nil {
		return "", false, oops.In(errDomain).With("part", part.Name).Wrapf(err, "build asset part request")
	}
	resp, err := f.httpClient.Do(req)
	if err != nil {
		return "", ctx.Err() == nil, oops.In(errDomain).With("url", partURL).With("part", part.Name).Wrapf(err, "download release asset part")
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return "", isRetryableHTTPStatus(resp.StatusCode), oops.In(errDomain).
			With("url", partURL).
			With("part", part.Name).
			With("status_code", resp.StatusCode).
			Errorf("download release asset part returned HTTP %d", resp.StatusCode)
	}

	if resp.ContentLength > 0 && uint64(*cumulativeWritten)+uint64(resp.ContentLength) > freeBytes {
		needed := uint64(*cumulativeWritten) + uint64(resp.ContentLength)
		return "", false, oops.In(errDomain).
			With("part", part.Name).
			With("free_bytes", freeBytes).
			With("written_bytes", *cumulativeWritten).
			With("content_length", resp.ContentLength).
			Errorf("insufficient free disk space: %s available, need %s", formatByteSize(freeBytes), formatByteSize(needed))
	}

	partTmpFile, err := os.CreateTemp(destDir, filepath.Base(part.Name)+".part-tmp-*")
	if err != nil {
		return "", false, oops.In(errDomain).With("dest_dir", destDir).With("part", part.Name).Wrapf(err, "create part temp file")
	}
	partTmpPath := partTmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = partTmpFile.Close()
			_ = os.Remove(partTmpPath)
		}
	}()

	partHasher := sha256.New()
	writer := &partStreamWriter{
		w:        io.MultiWriter(partTmpFile, partHasher),
		written:  cumulativeWritten,
		total:    totalBytes,
		maxBytes: freeBytes,
		progress: progress,
	}

	bodyReader := newIdleTimeoutReader(resp.Body, f.readIdleTimeout, cancelAttempt)
	defer bodyReader.Stop()

	if _, err := io.Copy(writer, bodyReader); err != nil {
		retryable := ctx.Err() == nil && !errors.Is(err, errInsufficientDiskSpace)
		return "", retryable, oops.In(errDomain).With("url", partURL).With("part", part.Name).Wrapf(err, "stream release asset part to disk")
	}

	actualPartHash := hex.EncodeToString(partHasher.Sum(nil))
	if actualPartHash != part.SHA256 {
		return "", true, oops.In(errDomain).
			With("part", part.Name).
			With("expected_sha256", part.SHA256).
			With("actual_sha256", actualPartHash).
			New("SHA-256 checksum mismatch for release part")
	}

	if err := partTmpFile.Close(); err != nil {
		return "", false, oops.In(errDomain).With("part", part.Name).Wrapf(err, "close part temp file")
	}
	cleanup = false
	return partTmpPath, false, nil
}

type partStreamWriter struct {
	w        io.Writer
	written  *int64
	total    int64
	maxBytes uint64
	progress ProgressFunc
}

func (p *partStreamWriter) Write(b []byte) (int, error) {
	if uint64(*p.written)+uint64(len(b)) > p.maxBytes {
		return 0, oops.In(errDomain).
			With("free_bytes", p.maxBytes).
			With("written_bytes", *p.written).
			Wrapf(errInsufficientDiskSpace, "insufficient free disk space while streaming release part")
	}
	n, err := p.w.Write(b)
	if n > 0 {
		*p.written += int64(n)
		if p.progress != nil {
			p.progress(*p.written, p.total)
		}
	}
	return n, err
}

type downloadStages struct {
	downloading    string
	downloadingMsg string
	verifying      string
	verifyingMsg   string
}

var (
	vmDownloadStages = downloadStages{
		downloading:    "downloading",
		downloadingMsg: "Downloading Aerial...",
		verifying:      "verifying",
		verifyingMsg:   "Verifying downloaded image checksum...",
	}
	desktopDownloadStages = downloadStages{
		downloading:    "app_downloading",
		downloadingMsg: "Downloading Aerial update...",
		verifying:      "app_verifying",
		verifyingMsg:   "Verifying Aerial update...",
	}
)

func (f *ReleaseFetcher) downloadAndVerify(
	ctx context.Context,
	assetURL, destDir, destPath, expectedHash string,
	freeBytes uint64,
	progress ProgressFunc,
) error {
	return f.downloadAndVerifyWithStages(ctx, assetURL, destDir, destPath, expectedHash, freeBytes, progress, vmDownloadStages)
}

func (f *ReleaseFetcher) downloadAndVerifyWithStages(
	ctx context.Context,
	assetURL, destDir, destPath, expectedHash string,
	freeBytes uint64,
	progress ProgressFunc,
	stages downloadStages,
) error {
	return f.retryDownload(ctx, func() (bool, error) {
		return f.downloadAndVerifyAttempt(ctx, assetURL, destDir, destPath, expectedHash, freeBytes, progress, stages)
	})
}

func (f *ReleaseFetcher) downloadAndVerifyAttempt(
	ctx context.Context,
	assetURL, destDir, destPath, expectedHash string,
	freeBytes uint64,
	progress ProgressFunc,
	stages downloadStages,
) (bool, error) {
	attemptCtx, cancelAttempt := context.WithCancel(ctx)
	defer cancelAttempt()

	req, err := http.NewRequestWithContext(attemptCtx, http.MethodGet, assetURL, nil)
	if err != nil {
		return false, oops.In(errDomain).Wrapf(err, "build asset request")
	}
	resp, err := f.httpClient.Do(req)
	if err != nil {
		return ctx.Err() == nil, oops.In(errDomain).With("url", assetURL).Wrapf(err, "download release asset")
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return isRetryableHTTPStatus(resp.StatusCode), oops.In(errDomain).
			With("url", assetURL).
			With("status_code", resp.StatusCode).
			Errorf("download release asset returned HTTP %d", resp.StatusCode)
	}

	if resp.ContentLength > 0 && uint64(resp.ContentLength) > freeBytes {
		return false, oops.In(errDomain).
			With("free_bytes", freeBytes).
			With("content_length", resp.ContentLength).
			Errorf("insufficient free disk space: %s available, need %s", formatByteSize(freeBytes), formatByteSize(uint64(resp.ContentLength)))
	}

	tmpFile, err := os.CreateTemp(destDir, filepath.Base(destPath)+".tmp-*")
	if err != nil {
		return false, oops.In(errDomain).With("dest_dir", destDir).Wrapf(err, "create temp file")
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = tmpFile.Close()
			_ = os.Remove(tmpPath)
		}
	}()

	f.emitStage(stages.downloading, stages.downloadingMsg, 0, 0)
	hasher := sha256.New()
	writer := io.MultiWriter(tmpFile, hasher)
	if progress != nil {
		writer = &progressWriter{
			w:        writer,
			total:    resp.ContentLength,
			callback: progress,
		}
	}

	bodyReader := newIdleTimeoutReader(resp.Body, f.readIdleTimeout, cancelAttempt)
	defer bodyReader.Stop()

	if _, err := io.Copy(writer, bodyReader); err != nil {
		retryable := ctx.Err() == nil
		if resp.ContentLength <= 0 {
			return retryable, oops.In(errDomain).With("url", assetURL).Wrapf(err, "stream release asset to disk (content length unknown; verify free disk space)")
		}
		return retryable, oops.In(errDomain).With("url", assetURL).Wrapf(err, "stream release asset to disk")
	}

	f.emitStage(stages.verifying, stages.verifyingMsg, 0, 0)
	actualHash := hex.EncodeToString(hasher.Sum(nil))
	if actualHash != expectedHash {
		return true, oops.In(errDomain).
			With("expected_sha256", expectedHash).
			With("actual_sha256", actualHash).
			New("SHA-256 checksum mismatch")
	}

	if err := tmpFile.Sync(); err != nil {
		return false, oops.In(errDomain).Wrapf(err, "sync temp file")
	}
	if err := tmpFile.Close(); err != nil {
		return false, oops.In(errDomain).Wrapf(err, "close temp file")
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		return false, oops.In(errDomain).With("dest_path", destPath).Wrapf(err, "atomic rename release asset")
	}
	cleanup = false
	return false, nil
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
