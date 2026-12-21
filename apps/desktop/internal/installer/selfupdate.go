package installer

import (
	"bytes"
	"context"
	"io"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/samber/oops"
)

const (
	minDesktopFreeBytes   uint64 = 512 * 1024 * 1024 // 512 MiB
	limactlEntitlementKey        = "com.apple.security.virtualization"
)

var requiredMacBundleFiles = []string{
	filepath.Join("Contents", "MacOS", "Aerial"),
	filepath.Join("Contents", "Resources", "entitlements-limactl.plist"),
	filepath.Join("Contents", "Resources", "lima", "bin", "limactl"),
}

// CommandRunner executes a command and returns its combined stdout/stderr output.
type CommandRunner func(ctx context.Context, name string, args ...string) ([]byte, error)

func defaultCommandRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

// MacUpdaterArgs specifies the arguments passed to the detached macOS updater script.
type MacUpdaterArgs struct {
	OldPID    int
	AppDir    string
	StagedApp string
	StageDir  string
	BackupDir string
	ErrFile   string
	LogDir    string
}

// MacSelfUpdater coordinates downloading, staging, signing, and spawning the detached updater.
type MacSelfUpdater struct {
	fetcher *ReleaseFetcher
	tarPath string
}

// NewMacSelfUpdater creates a MacSelfUpdater backed by fetcher and the given tar binary path.
func NewMacSelfUpdater(fetcher *ReleaseFetcher, tarPath string) *MacSelfUpdater {
	return &MacSelfUpdater{
		fetcher: fetcher,
		tarPath: strings.TrimSpace(tarPath),
	}
}

// FetchArchive downloads and SHA-256 verifies the macOS desktop archive for tag and goarch.
func (u *MacSelfUpdater) FetchArchive(ctx context.Context, tag, goarch, destDir string, progress ProgressFunc) (string, error) {
	if u.fetcher == nil {
		return "", oops.In(errDomain).New("release fetcher is required")
	}
	return u.fetcher.FetchDesktopArchive(ctx, tag, goarch, destDir, progress)
}

// StageBundle extracts and validates archivePath inside a 0700 stage directory under parentDir.
func (u *MacSelfUpdater) StageBundle(ctx context.Context, archivePath, parentDir string) (string, string, error) {
	return StageDesktopBundle(ctx, u.tarPath, archivePath, parentDir)
}

// SignBundle ad-hoc signs limactl with virtualization entitlements and then signs Aerial.app.
func (u *MacSelfUpdater) SignBundle(ctx context.Context, stagedApp string) error {
	return SignStagedMacBundle(ctx, stagedApp)
}

// SpawnUpdater launches the detached POSIX updater script that swaps Aerial.app and relaunches it.
func (u *MacSelfUpdater) SpawnUpdater(args MacUpdaterArgs) error {
	return SpawnDetachedUpdater(args)
}

// ResolveAppBundlePath resolves execPath through symlinks, requires the exact
// <Name>.app/Contents/MacOS/<bin> layout, and probes parent-directory writability
// by creating and removing a temporary file.
func ResolveAppBundlePath(execPath string) (string, error) {
	trimmed := strings.TrimSpace(execPath)
	if trimmed == "" {
		return "", oops.In(errDomain).New("executable path is required")
	}
	resolved, err := filepath.EvalSymlinks(trimmed)
	if err != nil {
		return "", oops.In(errDomain).With("exec_path", trimmed).Wrapf(err, "resolve executable symlinks")
	}
	resolved = filepath.Clean(resolved)
	info, err := os.Stat(resolved)
	if err != nil {
		return "", oops.In(errDomain).With("exec_path", resolved).Wrapf(err, "stat executable")
	}
	if info.IsDir() {
		return "", oops.In(errDomain).With("exec_path", resolved).New("executable path must be a file")
	}

	macosDir := filepath.Dir(resolved)
	if filepath.Base(macosDir) != "MacOS" {
		return "", oops.In(errDomain).With("exec_path", resolved).New("executable is not inside an app bundle Contents/MacOS directory")
	}
	contentsDir := filepath.Dir(macosDir)
	if filepath.Base(contentsDir) != "Contents" {
		return "", oops.In(errDomain).With("exec_path", resolved).New("executable is not inside an app bundle Contents directory")
	}
	appDir := filepath.Dir(contentsDir)
	appBase := filepath.Base(appDir)
	if !strings.HasSuffix(appBase, ".app") || len(appBase) <= len(".app") {
		return "", oops.In(errDomain).With("app_dir", appDir).New("executable is not inside a .app bundle")
	}

	parentDir := filepath.Dir(appDir)
	probe, err := os.CreateTemp(parentDir, ".aerial-write-probe-*")
	if err != nil {
		return "", oops.In(errDomain).With("parent_dir", parentDir).Wrapf(err, "app bundle parent directory is not writable")
	}
	probePath := probe.Name()
	_ = probe.Close()
	if rmErr := os.Remove(probePath); rmErr != nil {
		return "", oops.In(errDomain).With("probe_path", probePath).Wrapf(rmErr, "remove writability probe file")
	}
	return appDir, nil
}

// DesktopArchiveName maps Go architecture identifiers to the macOS release tarball filename.
func DesktopArchiveName(goarch string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(goarch)) {
	case "arm64":
		return "Aerial-macos-arm64.tar.gz", nil
	case "amd64":
		return "Aerial-macos-x86_64.tar.gz", nil
	default:
		return "", oops.In(errDomain).With("arch", goarch).Errorf("unsupported macOS desktop architecture %q", goarch)
	}
}

// ValidateDesktopReleaseTag enforces stable desktop/v<x>.<y>.<z> release tags with no hyphen.
func ValidateDesktopReleaseTag(tag string) error {
	if tag == "" || tag != strings.TrimSpace(tag) {
		return oops.In(errDomain).With("tag", tag).New("desktop release tag is invalid")
	}
	suffix, ok := strings.CutPrefix(tag, "desktop/v")
	if !ok || suffix == "" || strings.HasPrefix(suffix, "v") || strings.ContainsAny(suffix, "-/\\ \t\r\n") {
		return oops.In(errDomain).With("tag", tag).Errorf("invalid desktop release tag %q; expected desktop/vX.Y.Z", tag)
	}
	if _, valid := parseSemver(suffix); !valid {
		return oops.In(errDomain).With("tag", tag).Errorf("invalid desktop release semver %q; expected desktop/vX.Y.Z", tag)
	}
	return nil
}

func requiredDesktopFreeBytes(contentLength int64) uint64 {
	if contentLength <= 0 {
		return minDesktopFreeBytes
	}
	cl := uint64(contentLength)
	if cl > math.MaxUint64/2 {
		return math.MaxUint64
	}
	doubled := cl * 2
	if doubled > minDesktopFreeBytes {
		return doubled
	}
	return minDesktopFreeBytes
}

func (f *ReleaseFetcher) probeAssetContentLength(ctx context.Context, assetURL string) int64 {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, assetURL, nil)
	if err != nil {
		return 0
	}
	resp, err := f.httpClient.Do(req)
	if err != nil {
		return 0
	}
	defer func() {
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusOK || resp.ContentLength <= 0 {
		return 0
	}
	return resp.ContentLength
}

// FetchDesktopArchive downloads and SHA-256 verifies Aerial-macos-<arch>.tar.gz for tag into destDir.
func (f *ReleaseFetcher) FetchDesktopArchive(ctx context.Context, tag, goarch, destDir string, progress ProgressFunc) (string, error) {
	if err := ValidateDesktopReleaseTag(tag); err != nil {
		return "", err
	}
	asset, err := DesktopArchiveName(goarch)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(destDir) == "" {
		return "", oops.In(errDomain).New("destination directory is required")
	}
	if f.usesDefaultClient {
		parsed, parseErr := url.Parse(f.baseURL)
		if parseErr != nil || !strings.EqualFold(parsed.Scheme, "https") {
			return "", oops.In(errDomain).With("base_url", f.baseURL).New("desktop update base URL must use https")
		}
	}
	if err := os.MkdirAll(destDir, 0o700); err != nil {
		return "", oops.In(errDomain).With("dest_dir", destDir).Wrapf(err, "create destination directory")
	}

	f.emitStage("app_verifying", "Checking update details...", 0, 0)
	plan, err := f.fetchChecksumPlan(ctx, tag, asset)
	if err != nil {
		return "", err
	}

	destPath := filepath.Join(destDir, asset)
	if _, statErr := os.Stat(destPath); statErr == nil {
		f.emitStage("app_verifying", "Verifying Aerial update...", 0, 0)
		if ok, err := verifyFileSHA256(destPath, plan.FullSHA256); err == nil && ok {
			return destPath, nil
		}
	}

	assetURL := f.baseURL + "/" + tag + "/" + asset
	contentLength := f.probeAssetContentLength(ctx, assetURL)
	requiredBytes := requiredDesktopFreeBytes(contentLength)

	freeBytes, err := f.diskSpace(destDir)
	if err != nil {
		return "", oops.In(errDomain).With("dest_dir", destDir).Wrapf(err, "check free disk space")
	}
	if freeBytes < requiredBytes {
		return "", oops.In(errDomain).
			With("free_bytes", freeBytes).
			With("required_bytes", requiredBytes).
			Errorf("insufficient free disk space: %s available, need at least %s", formatByteSize(freeBytes), formatByteSize(requiredBytes))
	}

	if err := f.downloadAndVerifyWithStages(ctx, assetURL, destDir, destPath, plan.FullSHA256, freeBytes, progress, desktopDownloadStages); err != nil {
		return "", err
	}
	return destPath, nil
}

func validateTarEntry(raw string) error {
	if strings.ContainsRune(raw, 0) {
		return oops.In(errDomain).New("archive entry contains NUL byte")
	}
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, `\`) {
		return oops.In(errDomain).With("entry", raw).New("archive contains absolute path entry")
	}
	if strings.ContainsRune(raw, '\\') {
		return oops.In(errDomain).With("entry", raw).New("archive entry contains invalid path separator")
	}
	for _, seg := range strings.Split(raw, "/") {
		if seg == ".." {
			return oops.In(errDomain).With("entry", raw).New("archive entry contains parent directory traversal")
		}
	}
	trimmed := strings.TrimSuffix(raw, "/")
	if trimmed != "Aerial.app" && !strings.HasPrefix(trimmed, "Aerial.app/") {
		return oops.In(errDomain).With("entry", raw).New("archive entry is outside Aerial.app/")
	}
	return nil
}

func isWithinDir(base, candidate string) bool {
	rel, err := filepath.Rel(base, candidate)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)))
}

// StageDesktopBundle validates and extracts archivePath into a 0700 stage directory under parentDir.
// Callers must pass an explicit tarPath (never hardcoded outside darwin).
func StageDesktopBundle(ctx context.Context, tarPath, archivePath, parentDir string) (string, string, error) {
	if strings.TrimSpace(tarPath) == "" {
		return "", "", oops.In(errDomain).New("tar binary path is required")
	}
	if strings.TrimSpace(archivePath) == "" {
		return "", "", oops.In(errDomain).New("archive path is required")
	}
	if strings.TrimSpace(parentDir) == "" {
		return "", "", oops.In(errDomain).New("parent directory is required")
	}

	var listStderr bytes.Buffer
	listCmd := exec.CommandContext(ctx, tarPath, "-tzf", archivePath)
	listCmd.Stderr = &listStderr
	listOut, err := listCmd.Output()
	if err != nil {
		return "", "", oops.In(errDomain).
			With("archive_path", archivePath).
			With("output", strings.TrimSpace(listStderr.String())).
			Wrapf(err, "list desktop archive entries")
	}
	entryCount := 0
	for _, line := range strings.Split(strings.ReplaceAll(string(listOut), "\r\n", "\n"), "\n") {
		if line == "" {
			continue
		}
		if err := validateTarEntry(line); err != nil {
			return "", "", err
		}
		entryCount++
	}
	if entryCount == 0 {
		return "", "", oops.In(errDomain).With("archive_path", archivePath).New("desktop archive is empty")
	}

	stageDir, err := os.MkdirTemp(parentDir, ".aerial-update-*")
	if err != nil {
		return "", "", oops.In(errDomain).With("parent_dir", parentDir).Wrapf(err, "create stage directory")
	}
	if err := os.Chmod(stageDir, 0o700); err != nil {
		_ = os.RemoveAll(stageDir)
		return "", "", oops.In(errDomain).With("stage_dir", stageDir).Wrapf(err, "set stage directory permissions")
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(stageDir)
		}
	}()

	extractOut, err := exec.CommandContext(ctx, tarPath, "--no-same-owner", "-xzf", archivePath, "-C", stageDir).CombinedOutput()
	if err != nil {
		return "", "", oops.In(errDomain).
			With("archive_path", archivePath).
			With("output", strings.TrimSpace(string(extractOut))).
			Wrapf(err, "extract desktop archive")
	}

	stagedApp := filepath.Join(stageDir, "Aerial.app")
	appInfo, err := os.Lstat(stagedApp)
	if err != nil {
		return "", "", oops.In(errDomain).With("staged_app", stagedApp).Wrapf(err, "stat staged app bundle")
	}
	if !appInfo.IsDir() || appInfo.Mode()&os.ModeSymlink != 0 {
		return "", "", oops.In(errDomain).With("staged_app", stagedApp).New("staged Aerial.app must be a regular directory")
	}
	realAppRoot, err := filepath.EvalSymlinks(stagedApp)
	if err != nil {
		return "", "", oops.In(errDomain).With("staged_app", stagedApp).Wrapf(err, "resolve staged app bundle root")
	}

	if err := validateStagedBundleTree(stagedApp, realAppRoot); err != nil {
		return "", "", err
	}
	for _, rel := range requiredMacBundleFiles {
		full := filepath.Join(stagedApp, rel)
		info, err := os.Lstat(full)
		if err != nil {
			return "", "", oops.In(errDomain).With("required_file", rel).Wrapf(err, "missing required bundle file")
		}
		if !info.Mode().IsRegular() {
			return "", "", oops.In(errDomain).With("required_file", rel).Errorf("required bundle entry %s is not a regular file", rel)
		}
	}

	cleanup = false
	return stageDir, stagedApp, nil
}

func validateStagedBundleTree(stagedApp, realAppRoot string) error {
	return filepath.WalkDir(stagedApp, func(path string, _ fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return oops.In(errDomain).With("path", path).Wrapf(walkErr, "walk staged bundle")
		}
		info, err := os.Lstat(path)
		if err != nil {
			return oops.In(errDomain).With("path", path).Wrapf(err, "lstat staged bundle entry")
		}
		mode := info.Mode()
		switch {
		case mode&os.ModeNamedPipe != 0:
			return oops.In(errDomain).With("path", path).New("staged bundle contains FIFO")
		case mode&os.ModeDevice != 0 || mode&os.ModeCharDevice != 0:
			return oops.In(errDomain).With("path", path).New("staged bundle contains device node")
		case mode&os.ModeSocket != 0:
			return oops.In(errDomain).With("path", path).New("staged bundle contains socket")
		case mode&os.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return oops.In(errDomain).With("path", path).Wrapf(err, "read staged symlink")
			}
			if filepath.IsAbs(target) {
				return oops.In(errDomain).With("path", path).With("target", target).New("staged bundle contains absolute symlink")
			}
			joined := filepath.Clean(filepath.Join(filepath.Dir(path), target))
			if !isWithinDir(stagedApp, joined) && !isWithinDir(realAppRoot, joined) {
				return oops.In(errDomain).With("path", path).With("target", target).New("staged bundle symlink escapes app bundle")
			}
			if resolved, evalErr := filepath.EvalSymlinks(path); evalErr == nil && !isWithinDir(realAppRoot, resolved) {
				return oops.In(errDomain).With("path", path).With("resolved", resolved).New("staged bundle symlink chain escapes app bundle")
			}
		}
		return nil
	})
}

// SignStagedMacBundle clears quarantine xattrs, ad-hoc signs limactl with virtualization
// entitlements, verifies the entitlement, and ad-hoc signs stagedApp without --deep.
func SignStagedMacBundle(ctx context.Context, stagedApp string) error {
	return signStagedMacBundle(ctx, stagedApp, defaultCommandRunner)
}

func signStagedMacBundle(ctx context.Context, stagedApp string, runner CommandRunner) error {
	if strings.TrimSpace(stagedApp) == "" {
		return oops.In(errDomain).New("staged app bundle path is required")
	}
	if runner == nil {
		return oops.In(errDomain).New("command runner is required")
	}
	entitlements := filepath.Join(stagedApp, "Contents", "Resources", "entitlements-limactl.plist")
	limactl := filepath.Join(stagedApp, "Contents", "Resources", "lima", "bin", "limactl")

	if out, err := runner(ctx, "xattr", "-cr", stagedApp); err != nil {
		return oops.In(errDomain).
			With("staged_app", stagedApp).
			With("output", strings.TrimSpace(string(out))).
			Wrapf(err, "clear extended attributes on staged bundle")
	}
	if out, err := runner(ctx, "codesign", "--force", "--sign", "-", "--entitlements", entitlements, limactl); err != nil {
		return oops.In(errDomain).
			With("limactl", limactl).
			With("output", strings.TrimSpace(string(out))).
			Wrapf(err, "codesign staged limactl")
	}
	entOut, err := runner(ctx, "codesign", "-d", "--entitlements", "-", limactl)
	if err != nil {
		return oops.In(errDomain).
			With("limactl", limactl).
			With("output", strings.TrimSpace(string(entOut))).
			Wrapf(err, "verify staged limactl entitlements")
	}
	if !strings.Contains(string(entOut), limactlEntitlementKey) {
		return oops.In(errDomain).
			With("limactl", limactl).
			With("expected_entitlement", limactlEntitlementKey).
			New("staged limactl is missing virtualization entitlement")
	}
	if out, err := runner(ctx, "codesign", "--force", "--sign", "-", stagedApp); err != nil {
		return oops.In(errDomain).
			With("staged_app", stagedApp).
			With("output", strings.TrimSpace(string(out))).
			Wrapf(err, "codesign staged app bundle")
	}
	return nil
}

// BuildMacUpdaterScript returns the compact POSIX /bin/sh script executed detached after app quit.
// Positional args: $1=old_pid, $2=app_dir, $3=staged_app, $4=stage_dir, $5=backup_dir, $6=err_file.
func BuildMacUpdaterScript() string {
	return `set -u
umask 077
PATH=/usr/bin:/bin:/usr/sbin:/sbin
export PATH

if [ "$#" -ne 6 ]; then
  echo "invalid argument count: $#" >&2
  exit 2
fi

old_pid="$1"
app_dir="$2"
staged_app="$3"
stage_dir="$4"
backup_dir="$5"
err_file="$6"

if [ -z "$old_pid" ] || [ -z "$app_dir" ] || [ -z "$staged_app" ] || [ -z "$stage_dir" ] || [ -z "$backup_dir" ] || [ -z "$err_file" ]; then
  echo "empty updater argument" >&2
  exit 2
fi

case "$old_pid" in
  ''|*[!0-9]*)
    echo "invalid pid: $old_pid" >&2
    exit 2
    ;;
esac

backup_app="${backup_dir}/Aerial.app"

write_err() {
  mkdir -p -- "$(dirname -- "$err_file")" 2>/dev/null || true
  printf '%s\n' "$1" > "$err_file"
}

cleanup_dirs() {
  rm -rf -- "$stage_dir" "$backup_dir"
}

wait_count=0
while kill -0 "$old_pid" 2>/dev/null; do
  if [ "$wait_count" -ge 30 ]; then
    echo "timed out waiting for pid $old_pid to exit" >&2
    write_err "Update cancelled: Aerial did not finish closing in time. Retry Update to try again."
    cleanup_dirs
    if [ -e "$app_dir" ]; then
      open "$app_dir" || true
    fi
    exit 1
  fi
  wait_count=$((wait_count + 1))
  sleep 1
done

swapped=0
attempt=0
while [ "$attempt" -lt 3 ]; do
  attempt=$((attempt + 1))
  if [ ! -e "$backup_app" ] && [ -e "$app_dir" ]; then
    if ! mv -- "$app_dir" "$backup_app"; then
      echo "mv attempt $attempt failed moving old app to backup" >&2
      if [ "$attempt" -lt 3 ]; then
        sleep 1
      fi
      continue
    fi
  fi
  if mv -- "$staged_app" "$app_dir"; then
    swapped=1
    break
  fi
  echo "mv attempt $attempt failed moving staged app into place" >&2
  if [ "$attempt" -lt 3 ]; then
    sleep 1
  fi
done

if [ "$swapped" -ne 1 ]; then
  if [ -e "$backup_app" ]; then
    if [ -e "$app_dir" ] || [ -L "$app_dir" ]; then
      rm -rf -- "$app_dir"
    fi
    mv -- "$backup_app" "$app_dir" || true
  fi
  write_err "Update failed while replacing Aerial.app and was rolled back. Retry Update to try again."
  cleanup_dirs
  if [ -e "$app_dir" ]; then
    open "$app_dir" || true
  fi
  exit 1
fi

rm -f -- "$err_file"
cleanup_dirs
open "$app_dir"
`
}
