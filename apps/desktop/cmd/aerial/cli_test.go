package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/apps/desktop/internal/installer"
	"github.com/azylman/aerial/apps/desktop/internal/vm"
)

type fakeDriver struct {
	status         vm.VMStatus
	statusErr      error
	startErr       error
	stopErr        error
	restartErr     error
	resetErr       error
	wizardURL      string
	wizardURLErr   error
	wizardURLErrs  []error
	wizardURLCalls int
	onReadWizard   func(call int)
	blockReadUntil bool
	logs           []string
	logsErr        error

	startedCfg   vm.VMConfig
	restartedCfg vm.VMConfig
	stopCalled   bool
	resetCalled  bool
	tailLines    int
	onLog        func(string)
}

func (f *fakeDriver) Status(_ context.Context) (vm.VMStatus, error) {
	return f.status, f.statusErr
}

func (f *fakeDriver) EnsureImage(_ context.Context, cfg vm.VMConfig) (string, error) {
	return cfg.ImagePath, nil
}

func (f *fakeDriver) Start(_ context.Context, cfg vm.VMConfig) error {
	f.startedCfg = cfg
	if f.onLog != nil {
		f.onLog("booting with http://127.0.0.1:30090/?token=secret123")
	}
	return f.startErr
}

func (f *fakeDriver) Stop(_ context.Context) error {
	f.stopCalled = true
	return f.stopErr
}

func (f *fakeDriver) Restart(_ context.Context, cfg vm.VMConfig) error {
	f.restartedCfg = cfg
	return f.restartErr
}

func (f *fakeDriver) Reset(_ context.Context) error {
	f.resetCalled = true
	return f.resetErr
}

func (f *fakeDriver) ReadWizardURL(ctx context.Context) (string, error) {
	f.wizardURLCalls++
	if f.onReadWizard != nil {
		f.onReadWizard(f.wizardURLCalls)
	}
	if f.blockReadUntil {
		<-ctx.Done()
		return "", ctx.Err()
	}
	if len(f.wizardURLErrs) > 0 {
		err := f.wizardURLErrs[0]
		f.wizardURLErrs = f.wizardURLErrs[1:]
		if err != nil {
			return "", err
		}
		return f.wizardURL, nil
	}
	return f.wizardURL, f.wizardURLErr
}

func (f *fakeDriver) TailLogs(_ context.Context, lines int) ([]string, error) {
	f.tailLines = lines
	return f.logs, f.logsErr
}

type fakeRefreshDriver struct {
	*fakeDriver
	refreshErr    error
	refreshCalled bool
	refreshedCfg  vm.VMConfig
}

func (f *fakeRefreshDriver) RefreshRuntime(_ context.Context, cfg vm.VMConfig) error {
	f.refreshCalled = true
	f.refreshedCfg = cfg
	if f.onLog != nil {
		f.onLog("refreshing with http://127.0.0.1:30090/?token=secret456")
	}
	return f.refreshErr
}

type fakeImageFetcher struct {
	path      string
	err       error
	called    bool
	version   string
	arch      string
	destDir   string
	emitBytes bool
}

func (f *fakeImageFetcher) Fetch(_ context.Context, version, arch, destDir string, progress installer.ProgressFunc) (string, error) {
	f.called = true
	f.version = version
	f.arch = arch
	f.destDir = destDir
	if f.emitBytes && progress != nil {
		progress(50, 100)
		progress(100, 100)
	}
	return f.path, f.err
}

type testCLIHarness struct {
	cli    *CLI
	stdout *bytes.Buffer
	stderr *bytes.Buffer
}

func newTestCLI(t *testing.T, drv *fakeDriver, fetcher *fakeImageFetcher) testCLIHarness {
	t.Helper()
	tmp := t.TempDir()
	var stdout, stderr bytes.Buffer
	cli := NewCLI(CLIConfig{
		ReleaseVersion:         "v1.2.3",
		VMReleaseVersion:       "v0.9.0",
		ExecPath:               "/home/tester/.local/share/aerial-cli/bin/aerial",
		DataDir:                filepath.Join(tmp, "data"),
		ConfigDir:              filepath.Join(tmp, "config"),
		ImageDir:               filepath.Join(tmp, "data", "images"),
		LimaHome:               filepath.Join(tmp, "data", "lima"),
		Arch:                   "amd64",
		Username:               "tester",
		Hostname:               "linux-box",
		HomeDir:                tmp,
		Getenv:                 func(string) string { return "" },
		WizardURLRetryInterval: 5 * time.Millisecond,
		WizardURLTimeout:       50 * time.Millisecond,
		DriverFactory: func(onLog func(string)) (vm.VMDriver, error) {
			drv.onLog = onLog
			return drv, nil
		},
		ImageFetcher: fetcher,
		PreflightChecker: func(vm.LinuxPreflightOptions) error {
			return nil
		},
		LANIPDetector: func() string { return "198.51.100.42" },
		TTYDetector:   func(io.Reader) bool { return false },
		HostResourceDetector: func() vm.HostResources {
			return vm.HostResources{CPUs: 8, MemoryGiB: 32}
		},
		Stdin:  strings.NewReader(""),
		Stdout: &stdout,
		Stderr: &stderr,
	})
	return testCLIHarness{cli: cli, stdout: &stdout, stderr: &stderr}
}

func TestResolveXDGPaths(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		homeDir       string
		xdgDataHome   string
		xdgConfigHome string
		wantData      string
		wantConfig    string
		wantImage     string
		wantLima      string
	}{
		{
			name:       "defaults under home",
			homeDir:    "/home/alice",
			wantData:   "/home/alice/.local/share/aerial",
			wantConfig: "/home/alice/.config/aerial",
			wantImage:  "/home/alice/.local/share/aerial/images",
			wantLima:   "/home/alice/.local/share/aerial/lima",
		},
		{
			name:          "explicit XDG overrides",
			homeDir:       "/home/alice",
			xdgDataHome:   "/srv/data",
			xdgConfigHome: "/srv/config",
			wantData:      "/srv/data/aerial",
			wantConfig:    "/srv/config/aerial",
			wantImage:     "/srv/data/aerial/images",
			wantLima:      "/srv/data/aerial/lima",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			getenv := func(k string) string {
				switch k {
				case "XDG_DATA_HOME":
					return tc.xdgDataHome
				case "XDG_CONFIG_HOME":
					return tc.xdgConfigHome
				default:
					return ""
				}
			}
			dataDir, configDir, imageDir, limaHome := resolveXDGPaths(tc.homeDir, getenv)
			assert.Equal(t, filepath.FromSlash(tc.wantData), dataDir)
			assert.Equal(t, filepath.FromSlash(tc.wantConfig), configDir)
			assert.Equal(t, filepath.FromSlash(tc.wantImage), imageDir)
			assert.Equal(t, filepath.FromSlash(tc.wantLima), limaHome)
		})
	}
}

func TestResolveExecutablePath_SymlinkResolvesBundledLimaCtl(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	realBinDir := filepath.Join(tmp, "share", "aerial-cli", "bin")
	limaBinDir := filepath.Join(tmp, "share", "aerial-cli", "lima", "bin")
	symlinkDir := filepath.Join(tmp, "bin")
	require.NoError(t, os.MkdirAll(realBinDir, 0o755))
	require.NoError(t, os.MkdirAll(limaBinDir, 0o755))
	require.NoError(t, os.MkdirAll(symlinkDir, 0o755))

	realBinary := filepath.Join(realBinDir, "aerial")
	require.NoError(t, os.WriteFile(realBinary, []byte("#!/bin/sh\n"), 0o755))

	bundledLimaCtl := filepath.Join(limaBinDir, "limactl")
	require.NoError(t, os.WriteFile(bundledLimaCtl, []byte("#!/bin/sh\n"), 0o755))

	symlinkBinary := filepath.Join(symlinkDir, "aerial")
	require.NoError(t, os.Symlink(realBinary, symlinkBinary))

	resolved := resolveExecutablePath(symlinkBinary)
	wantReal, err := filepath.EvalSymlinks(realBinary)
	require.NoError(t, err)
	assert.Equal(t, wantReal, resolved)

	gotLimaCtl, err := vm.ResolveLimaCtlPathWithOptions(vm.LimaCtlResolveOptions{
		ExecPath: resolved,
		Getenv:   func(string) string { return "" },
		CanExec:  func(string) bool { return true },
	})
	require.NoError(t, err)
	wantLimaCtl, err := filepath.EvalSymlinks(bundledLimaCtl)
	require.NoError(t, err)
	assert.Equal(t, wantLimaCtl, gotLimaCtl)
}

func TestCLI_Up_ReadWizardURLRetrySuccess(t *testing.T) {
	t.Parallel()

	drv := &fakeDriver{
		wizardURL: "http://127.0.0.1:30090/",
		wizardURLErrs: []error{
			errors.New("setup-wizard-url.txt not ready yet"),
			errors.New("setup-wizard-url.txt still writing"),
			nil,
		},
	}
	h := newTestCLI(t, drv, &fakeImageFetcher{path: "/tmp/img.qcow2"})

	err := h.cli.Run(t.Context(), []string{"up", "--no-progress"})
	require.NoError(t, err)
	assert.Equal(t, 3, drv.wizardURLCalls)
	assert.Contains(t, h.stdout.String(), "http://198.51.100.42:30090/")
}

func TestCLI_Up_ReadWizardURLRetryTimeout(t *testing.T) {
	t.Parallel()

	drv := &fakeDriver{
		wizardURLErr: errors.New("setup-wizard-url.txt missing"),
	}
	h := newTestCLI(t, drv, &fakeImageFetcher{path: "/tmp/img.qcow2"})

	err := h.cli.Run(t.Context(), []string{"up", "--no-progress"})
	require.Error(t, err)
	assert.ErrorContains(t, err, "setup-wizard-url.txt missing")
	assert.GreaterOrEqual(t, drv.wizardURLCalls, 2)
}

func TestCLI_Up_ReadWizardURLRetryCanceled(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	drv := &fakeDriver{
		wizardURLErr: errors.New("setup-wizard-url.txt missing"),
		onReadWizard: func(call int) {
			if call == 1 {
				cancel()
			}
		},
	}
	h := newTestCLI(t, drv, &fakeImageFetcher{path: "/tmp/img.qcow2"})
	h.cli.wizardURLRetryInterval = 5 * time.Second
	h.cli.wizardURLTimeout = 30 * time.Second

	err := h.cli.Run(ctx, []string{"up", "--no-progress"})
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 1, drv.wizardURLCalls)
}

func TestCLI_Up_ReadWizardURLRetryBoundedHungRead(t *testing.T) {
	t.Parallel()

	drv := &fakeDriver{
		blockReadUntil: true,
	}
	h := newTestCLI(t, drv, &fakeImageFetcher{path: "/tmp/img.qcow2"})
	h.cli.wizardURLRetryInterval = 5 * time.Millisecond
	h.cli.wizardURLTimeout = 25 * time.Millisecond

	err := h.cli.Run(t.Context(), []string{"up", "--no-progress"})
	require.Error(t, err)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Equal(t, 1, drv.wizardURLCalls)
}

func TestCLI_Up_LANDefaultAndSecurityWarning(t *testing.T) {
	t.Parallel()

	drv := &fakeDriver{
		wizardURL: "http://127.0.0.1:30090/",
	}
	fetcher := &fakeImageFetcher{
		path:      "/tmp/aerial-k3s-amd64.qcow2",
		emitBytes: true,
	}
	h := newTestCLI(t, drv, fetcher)
	cli, stdout, stderr := h.cli, h.stdout, h.stderr

	err := cli.Run(t.Context(), []string{"up"})
	require.NoError(t, err)

	assert.True(t, fetcher.called)
	assert.Equal(t, "v0.9.0", fetcher.version)
	assert.Equal(t, "amd64", fetcher.arch)
	assert.Equal(t, "qemu", drv.startedCfg.VMType)
	assert.Equal(t, "0.0.0.0", drv.startedCfg.WizardHostIP)
	assert.Equal(t, "/tmp/aerial-k3s-amd64.qcow2", drv.startedCfg.ImagePath)

	out := stdout.String()
	assert.Contains(t, out, "http://198.51.100.42:30090/")
	assert.Contains(t, out, "http://198.51.100.42:30080/console/")
	assert.Contains(t, out, "ssh -L 30090:127.0.0.1:30090 tester@198.51.100.42")

	errOut := stderr.String()
	assert.Contains(t, errOut, "WARNING: Setup Wizard is bound to 0.0.0.0:30090")
	assert.Contains(t, errOut, "--wizard-bind 127.0.0.1")
	assert.Contains(t, errOut, "Downloading VM image: 50%")
	assert.Contains(t, errOut, "Downloading VM image: 100%")
	assert.NotContains(t, errOut, "secret123")
	assert.Contains(t, errOut, "token=[REDACTED]")
}

func TestCLI_Up_LocalhostBindNoWarningAndConfigPersisted(t *testing.T) {
	t.Parallel()

	drv := &fakeDriver{
		wizardURL: "http://127.0.0.1:30090/",
	}
	fetcher := &fakeImageFetcher{path: "/tmp/img.qcow2"}
	h := newTestCLI(t, drv, fetcher)
	cli, stdout, stderr := h.cli, h.stdout, h.stderr

	err := cli.Run(t.Context(), []string{
		"start",
		"--wizard-bind", "127.0.0.1",
		"--profile", "compact",
		"--cpus", "6",
		"--memory", "12",
		"--disk", "80",
		"--no-progress",
	})
	require.NoError(t, err)

	assert.Equal(t, "127.0.0.1", drv.startedCfg.WizardHostIP)
	assert.Equal(t, 6, drv.startedCfg.CPUs)
	assert.Equal(t, 12, drv.startedCfg.MemoryGiB)
	assert.Equal(t, 80, drv.startedCfg.DiskGiB)
	assert.Contains(t, stdout.String(), "http://127.0.0.1:30090/")
	assert.Contains(t, stdout.String(), "http://127.0.0.1:30080/console/")
	assert.NotContains(t, stderr.String(), "WARNING:")

	// Subsequent restart should reuse persisted config.
	stdout.Reset()
	require.NoError(t, cli.Run(t.Context(), []string{"restart"}))
	assert.Equal(t, "127.0.0.1", drv.restartedCfg.WizardHostIP)
	assert.Equal(t, "qemu", drv.restartedCfg.VMType)
	assert.Equal(t, 6, drv.restartedCfg.CPUs)
	assert.Equal(t, 12, drv.restartedCfg.MemoryGiB)
	assert.Equal(t, 80, drv.restartedCfg.DiskGiB)
}

func TestCLI_Up_PreflightRunsBeforeDownload(t *testing.T) {
	t.Parallel()

	drv := &fakeDriver{}
	fetcher := &fakeImageFetcher{path: "/tmp/img.qcow2"}
	cli := newTestCLI(t, drv, fetcher).cli
	cli.preflight = func(vm.LinuxPreflightOptions) error {
		return errors.New("/dev/kvm not found")
	}

	err := cli.Run(t.Context(), []string{"up"})
	require.Error(t, err)
	assert.ErrorContains(t, err, "/dev/kvm not found")
	assert.False(t, fetcher.called, "image download must not start when preflight fails")
}

func TestCLI_Up_InvalidProfile(t *testing.T) {
	t.Parallel()

	drv := &fakeDriver{}
	fetcher := &fakeImageFetcher{}
	cli := newTestCLI(t, drv, fetcher).cli

	err := cli.Run(t.Context(), []string{"up", "--profile", "ultra"})
	require.Error(t, err)
	assert.ErrorContains(t, err, "invalid profile")
	assert.False(t, fetcher.called)
}

func TestCLI_Up_DegradesDefaultResourcesToHostLimits(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		host      vm.HostResources
		wantCPUs  int
		wantMemGB int
	}{
		{
			name:      "32 GiB 8-core host gets full 4 CPU 16 GiB default",
			host:      vm.HostResources{CPUs: 8, MemoryGiB: 32},
			wantCPUs:  4,
			wantMemGB: 16,
		},
		{
			name:      "16 GiB 8-core host degrades memory to 14 GiB",
			host:      vm.HostResources{CPUs: 8, MemoryGiB: 16},
			wantCPUs:  4,
			wantMemGB: 14,
		},
		{
			name:      "8 GiB 2-core host degrades to 2 CPU 6 GiB",
			host:      vm.HostResources{CPUs: 2, MemoryGiB: 8},
			wantCPUs:  2,
			wantMemGB: 6,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			drv := &fakeDriver{wizardURL: "http://127.0.0.1:30090/"}
			fetcher := &fakeImageFetcher{path: "/tmp/img.qcow2"}
			h := newTestCLI(t, drv, fetcher)
			h.cli.detectHostResources = func() vm.HostResources { return tc.host }

			require.NoError(t, h.cli.Run(t.Context(), []string{"up", "--no-progress"}))
			assert.Equal(t, tc.wantCPUs, drv.startedCfg.CPUs)
			assert.Equal(t, tc.wantMemGB, drv.startedCfg.MemoryGiB)
		})
	}
}

func TestCLI_Status_JSONCleanStdout(t *testing.T) {
	t.Parallel()

	drv := &fakeDriver{
		status: vm.VMStatus{
			State:     vm.VMStateRunning,
			CPUs:      4,
			MemoryGiB: 10,
			DiskGiB:   60,
			Arch:      "amd64",
		},
		wizardURL: "http://127.0.0.1:30090/",
	}
	h := newTestCLI(t, drv, &fakeImageFetcher{})
	cli, stdout, stderr := h.cli, h.stdout, h.stderr

	require.NoError(t, cli.Run(t.Context(), []string{"status", "--json"}))
	assert.Empty(t, stderr.String())

	var parsed statusOutput
	require.NoError(t, json.Unmarshal(stdout.Bytes(), &parsed))
	assert.Equal(t, vm.VMStateRunning, parsed.State)
	assert.Equal(t, 4, parsed.CPUs)
	assert.Equal(t, 10, parsed.MemoryGiB)
	assert.Equal(t, 60, parsed.DiskGiB)
	assert.Equal(t, "amd64", parsed.Arch)
	assert.Equal(t, "0.0.0.0", parsed.WizardBind)
	assert.Equal(t, "http://198.51.100.42:30090/", parsed.WizardURL)
	assert.Equal(t, "http://198.51.100.42:30080/console/", parsed.ConsoleURL)
}

func TestCLI_Status_HumanReadable(t *testing.T) {
	t.Parallel()

	drv := &fakeDriver{
		status: vm.VMStatus{
			State:     vm.VMStateRunning,
			CPUs:      2,
			MemoryGiB: 8,
			DiskGiB:   60,
			Arch:      "arm64",
			Message:   "healthy",
		},
		wizardURL: "http://127.0.0.1:30090/",
	}
	h := newTestCLI(t, drv, &fakeImageFetcher{})
	cli, stdout := h.cli, h.stdout

	require.NoError(t, cli.Run(t.Context(), []string{"status"}))
	out := stdout.String()
	assert.Contains(t, out, "State:        running")
	assert.Contains(t, out, "Arch:         arm64")
	assert.Contains(t, out, "2 CPUs, 8 GiB RAM, 60 GiB Disk")
	assert.Contains(t, out, "http://198.51.100.42:30090/")
	assert.Contains(t, out, "http://198.51.100.42:30080/console/")
	assert.Contains(t, out, "Message:      healthy")
}

func TestCLI_StopAndLogs(t *testing.T) {
	t.Parallel()

	drv := &fakeDriver{
		logs: []string{
			"line 1",
			"wizard at http://127.0.0.1:30090/?token=topsecret",
		},
	}
	h := newTestCLI(t, drv, &fakeImageFetcher{})
	cli, stdout := h.cli, h.stdout

	require.NoError(t, cli.Run(t.Context(), []string{"stop"}))
	assert.True(t, drv.stopCalled)
	assert.Contains(t, stdout.String(), "Aerial VM stopped.")

	stdout.Reset()
	require.NoError(t, cli.Run(t.Context(), []string{"logs", "-n", "25"}))
	assert.Equal(t, 25, drv.tailLines)
	assert.Contains(t, stdout.String(), "line 1")
	assert.Contains(t, stdout.String(), "token=[REDACTED]")
	assert.NotContains(t, stdout.String(), "topsecret")
}

func TestCLI_Reset_NonTTYRejected(t *testing.T) {
	t.Parallel()

	drv := &fakeDriver{}
	cli := newTestCLI(t, drv, &fakeImageFetcher{}).cli

	err := cli.Run(t.Context(), []string{"reset"})
	require.Error(t, err)
	assert.ErrorContains(t, err, "--yes")
	assert.False(t, drv.resetCalled)
}

func TestCLI_Reset_WithYesFlag(t *testing.T) {
	t.Parallel()

	drv := &fakeDriver{}
	h := newTestCLI(t, drv, &fakeImageFetcher{})
	cli, stdout := h.cli, h.stdout

	require.NoError(t, cli.Run(t.Context(), []string{"reset", "--yes"}))
	assert.True(t, drv.resetCalled)
	assert.Contains(t, stdout.String(), "reset complete")
}

func TestCLI_Reset_TTYPrompt(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		input      string
		wantReset  bool
		wantOutput string
	}{
		{
			name:       "declined",
			input:      "no\n",
			wantReset:  false,
			wantOutput: "Reset cancelled.",
		},
		{
			name:       "confirmed",
			input:      "yes\n",
			wantReset:  true,
			wantOutput: "Aerial VM reset complete.",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			drv := &fakeDriver{}
			h := newTestCLI(t, drv, &fakeImageFetcher{})
			cli, stdout := h.cli, h.stdout
			cli.isTTY = func(io.Reader) bool { return true }
			cli.stdin = strings.NewReader(tc.input)

			require.NoError(t, cli.Run(t.Context(), []string{"reset"}))
			assert.Equal(t, tc.wantReset, drv.resetCalled)
			assert.Contains(t, stdout.String(), tc.wantOutput)
		})
	}
}

func TestCLI_VersionHelpAndUnknown(t *testing.T) {
	t.Parallel()

	h := newTestCLI(t, &fakeDriver{}, &fakeImageFetcher{})
	cli, stdout := h.cli, h.stdout

	require.NoError(t, cli.Run(t.Context(), []string{"version"}))
	assert.Equal(t, "aerial v1.2.3 (vm: v0.9.0)\n", stdout.String())

	stdout.Reset()
	require.NoError(t, cli.Run(t.Context(), nil))
	assert.Contains(t, stdout.String(), "Usage: aerial <command>")

	stdout.Reset()
	require.NoError(t, cli.Run(t.Context(), []string{"help"}))
	assert.Contains(t, stdout.String(), "Usage: aerial <command>")

	err := cli.Run(t.Context(), []string{"bogus"})
	require.Error(t, err)
	assert.ErrorContains(t, err, "unknown command")

	err = cli.Run(t.Context(), []string{"refresh"})
	require.Error(t, err)
	assert.ErrorContains(t, err, "unknown command")
}

func TestCLI_RedactsTokenInErrors(t *testing.T) {
	t.Parallel()

	drv := &fakeDriver{
		stopErr: errors.New("failed calling http://127.0.0.1:30090/?token=mysecret"),
	}
	cli := newTestCLI(t, drv, &fakeImageFetcher{}).cli

	err := cli.Run(t.Context(), []string{"stop"})
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "mysecret")
	assert.Contains(t, err.Error(), "token=[REDACTED]")
}

func TestRewriteWizardURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		rawURL     string
		wizardBind string
		lanIP      string
		want       string
	}{
		{
			name:       "rewrites loopback when bound to 0.0.0.0",
			rawURL:     "http://127.0.0.1:30090/setup",
			wizardBind: "0.0.0.0",
			lanIP:      "203.0.113.5",
			want:       "http://203.0.113.5:30090/setup",
		},
		{
			name:       "rewrites localhost when bound to 0.0.0.0",
			rawURL:     "http://localhost:30090/",
			wizardBind: "0.0.0.0",
			lanIP:      "203.0.113.5",
			want:       "http://203.0.113.5:30090/",
		},
		{
			name:       "keeps loopback when bound to 127.0.0.1",
			rawURL:     "http://127.0.0.1:30090/",
			wizardBind: "127.0.0.1",
			lanIP:      "203.0.113.5",
			want:       "http://127.0.0.1:30090/",
		},
		{
			name:       "keeps non-loopback host untouched",
			rawURL:     "http://192.0.2.10:30090/",
			wizardBind: "0.0.0.0",
			lanIP:      "203.0.113.5",
			want:       "http://192.0.2.10:30090/",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, rewriteWizardURL(tc.rawURL, tc.wizardBind, tc.lanIP))
		})
	}
}

func TestRunMain_InProcess(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	err := runMain(
		t.Context(),
		[]string{"version"},
		func(string) string { return "" },
		func() (string, error) { return "/usr/local/bin/aerial", nil },
		func() (string, error) { return t.TempDir(), nil },
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	require.NoError(t, err)
	assert.Contains(t, stdout.String(), "aerial ")

	err = runMain(
		t.Context(),
		[]string{"version"},
		func(string) string { return "" },
		func() (string, error) { return "", errors.New("exec boom") },
		func() (string, error) { return t.TempDir(), nil },
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	require.Error(t, err)
	assert.ErrorContains(t, err, "resolve executable path")

	err = runMain(
		t.Context(),
		[]string{"version"},
		func(string) string { return "" },
		func() (string, error) { return "/usr/local/bin/aerial", nil },
		func() (string, error) { return "", errors.New("home boom") },
		strings.NewReader(""),
		&stdout,
		&stderr,
	)
	require.Error(t, err)
	assert.ErrorContains(t, err, "resolve user home directory")
}

func TestSelectPrimaryIPv4(t *testing.T) {
	t.Parallel()

	parseCIDR := func(s string) net.Addr {
		ip, ipNet, err := net.ParseCIDR(s)
		require.NoError(t, err)
		ipNet.IP = ip
		return ipNet
	}

	privIP := net.IPv4(172, 16, 0, 5)
	privAddr := &net.IPNet{IP: privIP, Mask: net.CIDRMask(16, 32)}

	tests := []struct {
		name  string
		addrs []net.Addr
		want  string
	}{
		{
			name:  "skips loopback and IPv6",
			addrs: []net.Addr{parseCIDR("127.0.0.1/8"), parseCIDR("::1/128"), parseCIDR("2001:db8::1/64")},
			want:  "",
		},
		{
			name:  "prefers private IPv4 over public IPv4",
			addrs: []net.Addr{parseCIDR("198.51.100.10/24"), privAddr},
			want:  privIP.String(),
		},
		{
			name:  "falls back to public IPv4 when no private IPv4 exists",
			addrs: []net.Addr{parseCIDR("127.0.0.1/8"), parseCIDR("198.51.100.10/24")},
			want:  "198.51.100.10",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, selectPrimaryIPv4(tc.addrs))
		})
	}
}

func TestCLI_Up_SkipsFetchWhenInstalledAndRestartsOnBindChange(t *testing.T) {
	t.Parallel()

	drv := &fakeDriver{
		status:    vm.VMStatus{State: vm.VMStateRunning},
		wizardURL: "http://127.0.0.1:30090/",
	}
	fetcher := &fakeImageFetcher{path: "/tmp/img.qcow2"}
	h := newTestCLI(t, drv, fetcher)

	// Failing Restart must keep config unapplied so status reports pending and a retry calls Restart again.
	drv.restartErr = errors.New("limactl stop failed")
	err := h.cli.Run(t.Context(), []string{"up", "--wizard-bind", "127.0.0.1", "--no-progress"})
	require.Error(t, err)
	assert.ErrorContains(t, err, "limactl stop failed")
	assert.False(t, fetcher.called, "image fetch must be skipped when VM is already installed")

	// Status must report wizard_bind as pending rather than claiming 127.0.0.1 is live.
	h.stdout.Reset()
	require.NoError(t, h.cli.Run(t.Context(), []string{"status", "--json"}))
	var pendingStatus statusOutput
	require.NoError(t, json.Unmarshal(h.stdout.Bytes(), &pendingStatus))
	assert.Equal(t, "pending", pendingStatus.WizardBind)
	assert.Empty(t, pendingStatus.WizardURL)
	assert.Contains(t, pendingStatus.Message, "pending")

	// Retry after failed Restart must call Restart again and succeed.
	drv.restartErr = nil
	drv.restartedCfg = vm.VMConfig{}
	require.NoError(t, h.cli.Run(t.Context(), []string{"up", "--wizard-bind", "127.0.0.1", "--no-progress"}))
	assert.False(t, fetcher.called)
	assert.Equal(t, "127.0.0.1", drv.restartedCfg.WizardHostIP)
	assert.Empty(t, drv.startedCfg.WizardHostIP)

	// Changing --disk on an already-installed VM is rejected, while repeating the current size succeeds.
	drv.status.DiskGiB = 60
	err = h.cli.Run(t.Context(), []string{"up", "--disk", "100"})
	require.Error(t, err)
	assert.ErrorContains(t, err, "--disk cannot be changed")
	require.NoError(t, h.cli.Run(t.Context(), []string{"up", "--disk", "60", "--no-progress"}))

	// Invalid --wizard-bind is rejected before preflight and download.
	err = h.cli.Run(t.Context(), []string{"up", "--wizard-bind", "localhost"})
	require.Error(t, err)
	assert.ErrorContains(t, err, "invalid --wizard-bind")
}

func TestCLI_Up_PreservesWizardBindAcrossFailedFirstStart(t *testing.T) {
	t.Parallel()

	drv := &fakeDriver{
		startErr:  errors.New("healthz timeout"),
		wizardURL: "http://127.0.0.1:30090/",
	}
	fetcher := &fakeImageFetcher{path: "/tmp/img.qcow2"}
	h := newTestCLI(t, drv, fetcher)

	// First install with --wizard-bind 127.0.0.1 fails during health wait.
	err := h.cli.Run(t.Context(), []string{"up", "--wizard-bind", "127.0.0.1", "--no-progress"})
	require.Error(t, err)
	assert.ErrorContains(t, err, "healthz timeout")

	// Subsequent plain `up` (e.g. retry or systemd) must preserve 127.0.0.1 and not fall back to 0.0.0.0.
	drv.startErr = nil
	drv.status = vm.VMStatus{State: vm.VMStateStopped}
	require.NoError(t, h.cli.Run(t.Context(), []string{"up", "--no-progress"}))
	assert.Equal(t, "127.0.0.1", drv.startedCfg.WizardHostIP)
	assert.NotContains(t, h.stderr.String(), "WARNING:")
}

func TestNewCLI_DefaultsAndHelpers(t *testing.T) {
	t.Parallel()

	cli := NewCLI(CLIConfig{})
	assert.Equal(t, releaseVersion, cli.releaseVersion)
	assert.Equal(t, vmReleaseVersion, cli.vmReleaseVersion)
	assert.Equal(t, "user", cli.username)
	assert.Equal(t, "localhost", cli.hostname)

	assert.False(t, isTerminalReader(strings.NewReader("hi")))
	f, err := os.CreateTemp(t.TempDir(), "non-tty-*")
	require.NoError(t, err)
	assert.False(t, isTerminalReader(f))
	require.NoError(t, f.Close())
	assert.False(t, isTerminalReader(f))

	assert.Equal(t, "", resolveExecutablePath("   "))
	assert.Equal(t, "/nonexistent/aerial", resolveExecutablePath("/nonexistent/aerial"))
	assert.Nil(t, redactError(nil))
	assert.Equal(t, "http://127.0.0.1:30080/console/", buildConsoleURL("127.0.0.1", "", 0))
}

func TestCLI_ConfigLoadErrorsAndDefaults(t *testing.T) {
	t.Parallel()

	cli := newTestCLI(t, &fakeDriver{}, &fakeImageFetcher{}).cli
	require.NoError(t, os.MkdirAll(cli.configDir, 0o755))

	// Corrupt JSON returns parse error.
	require.NoError(t, os.WriteFile(cli.configPath(), []byte("{bad"), 0o644))
	_, err := cli.loadConfig()
	require.Error(t, err)
	assert.ErrorContains(t, err, "parse CLI config")

	// Empty JSON object fills defaults.
	require.NoError(t, os.WriteFile(cli.configPath(), []byte("{}"), 0o644))
	cfg, err := cli.loadConfig()
	require.NoError(t, err)
	assert.Equal(t, defaultWizardBind, cfg.WizardBind)
	assert.Equal(t, defaultProfile, cfg.Profile)
	assert.Equal(t, "v0.9.0", cfg.VMReleaseVersion)

	// Empty configDir is a no-op for load and save.
	cli.configDir = ""
	_, err = cli.loadConfig()
	require.NoError(t, err)
	require.NoError(t, cli.saveConfig(cfg))
}

func TestCLI_SubcommandErrorPaths(t *testing.T) {
	t.Parallel()

	t.Run("up flag parse error", func(t *testing.T) {
		t.Parallel()
		cli := newTestCLI(t, &fakeDriver{}, &fakeImageFetcher{}).cli
		assert.Error(t, cli.Run(t.Context(), []string{"up", "--unknown-flag"}))
	})

	t.Run("up fetch error", func(t *testing.T) {
		t.Parallel()
		cli := newTestCLI(t, &fakeDriver{}, &fakeImageFetcher{err: errors.New("network down")}).cli
		err := cli.Run(t.Context(), []string{"up"})
		require.Error(t, err)
		assert.ErrorContains(t, err, "fetch VM image")
	})

	t.Run("up start and read wizard errors", func(t *testing.T) {
		t.Parallel()
		drv := &fakeDriver{startErr: errors.New("start failed")}
		cli := newTestCLI(t, drv, &fakeImageFetcher{path: "/tmp/img.qcow2"}).cli
		assert.ErrorContains(t, cli.Run(t.Context(), []string{"up"}), "start failed")

		drv.startErr = nil
		drv.wizardURLErr = errors.New("wizard unreadable")
		assert.ErrorContains(t, cli.Run(t.Context(), []string{"up"}), "wizard unreadable")
	})

	t.Run("driver factory failure across commands", func(t *testing.T) {
		t.Parallel()
		cli := newTestCLI(t, &fakeDriver{}, &fakeImageFetcher{path: "/tmp/img.qcow2"}).cli
		cli.driverFactory = func(func(string)) (vm.VMDriver, error) {
			return nil, errors.New("limactl missing")
		}
		for _, args := range [][]string{
			{"up"},
			{"stop"},
			{"restart"},
			{"status"},
			{"logs"},
			{"reset", "--yes"},
		} {
			err := cli.Run(t.Context(), args)
			require.Error(t, err)
			assert.ErrorContains(t, err, "limactl missing")
		}
	})

	t.Run("driver operation errors and bad flags", func(t *testing.T) {
		t.Parallel()
		drv := &fakeDriver{
			restartErr: errors.New("restart boom"),
			statusErr:  errors.New("status boom"),
			logsErr:    errors.New("logs boom"),
			resetErr:   errors.New("reset boom"),
		}
		cli := newTestCLI(t, drv, &fakeImageFetcher{}).cli
		assert.ErrorContains(t, cli.Run(t.Context(), []string{"restart"}), "restart boom")
		assert.ErrorContains(t, cli.Run(t.Context(), []string{"status"}), "status boom")
		assert.ErrorContains(t, cli.Run(t.Context(), []string{"logs"}), "logs boom")
		assert.ErrorContains(t, cli.Run(t.Context(), []string{"reset", "--yes"}), "reset boom")
		assert.Error(t, cli.Run(t.Context(), []string{"status", "--bad"}))
		assert.Error(t, cli.Run(t.Context(), []string{"logs", "--bad"}))
		assert.Error(t, cli.Run(t.Context(), []string{"reset", "--bad"}))
	})
}

func newTestCLIWithRefreshDriver(t *testing.T, drv *fakeRefreshDriver, fetcher *fakeImageFetcher) testCLIHarness {
	t.Helper()
	h := newTestCLI(t, drv.fakeDriver, fetcher)
	h.cli.driverFactory = func(onLog func(string)) (vm.VMDriver, error) {
		drv.onLog = onLog
		return drv, nil
	}
	return h
}

type fakeCheckingImageFetcher struct {
	*fakeImageFetcher
	checkInfo   installer.VMUpdateInfo
	checkErr    error
	checkCalled bool
}

func (f *fakeCheckingImageFetcher) CheckVMUpdate(_ context.Context, _ string) (installer.VMUpdateInfo, error) {
	f.checkCalled = true
	return f.checkInfo, f.checkErr
}

func newFakeWizardServer(t *testing.T, getResp corePinUpdateInfo, postResp corePinUpdateResult, postCalled *bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/updates/core-pin", r.URL.Path)
		assert.Equal(t, "1", r.Header.Get("X-Aerial-Setup"))
		assert.NotEmpty(t, r.Header.Get("Origin"))
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(getResp)
		case http.MethodPost:
			if postCalled != nil {
				*postCalled = true
			}
			assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
			_ = json.NewEncoder(w).Encode(postResp)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestCLI_Update_DefaultBothLayers(t *testing.T) {
	t.Parallel()

	postCalled := false
	srv := newFakeWizardServer(t,
		corePinUpdateInfo{Available: true, CurrentCommit: "1111111aaaaaaa", LatestCommit: "2222222bbbbbbb", UpdateAvailable: true},
		corePinUpdateResult{CurrentCommit: "1111111aaaaaaa", LatestCommit: "2222222bbbbbbb", PR: &corePinPRResult{HTMLURL: "https://github.com/example/aerial-config/pull/42"}},
		&postCalled,
	)

	drv := &fakeRefreshDriver{fakeDriver: &fakeDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: srv.URL + "/?token=secret123"}}
	fetcher := &fakeImageFetcher{path: "/tmp/aerial-k3s-amd64-v0.9.0.qcow2", emitBytes: true}
	h := newTestCLIWithRefreshDriver(t, drv, fetcher)
	h.cli.httpClient = srv.Client()

	require.NoError(t, h.cli.saveConfig(PersistedConfig{WizardBind: "127.0.0.1", Profile: "compact", VMReleaseVersion: "v0.8.0"}))
	require.NoError(t, h.cli.Run(t.Context(), []string{"update"}))

	assert.True(t, fetcher.called)
	assert.Equal(t, "v0.9.0", fetcher.version)
	assert.True(t, drv.refreshCalled)
	assert.True(t, postCalled)

	saved, err := h.cli.loadConfig()
	require.NoError(t, err)
	assert.Equal(t, "v0.9.0", saved.VMReleaseVersion)
	assert.Empty(t, saved.PendingUpdateVMVersion)
	assert.True(t, saved.Applied)

	out := h.stdout.String()
	assert.Contains(t, out, "VM Runtime updated (vm: v0.9.0).")
	assert.Contains(t, out, "Aerial Core updated (1111111 -> 2222222).")
	assert.Contains(t, out, "PR: https://github.com/example/aerial-config/pull/42")

	errOut := h.stderr.String()
	assert.Contains(t, errOut, "Downloading VM image: 50%")
	assert.Contains(t, errOut, "Downloading VM image: 100%")
	assert.NotContains(t, errOut, "secret456")
	assert.Contains(t, errOut, "token=[REDACTED]")
}

func TestCLI_Update_CheckReadOnlyWithCheckpoint(t *testing.T) {
	t.Parallel()

	postCalled := false
	srv := newFakeWizardServer(t,
		corePinUpdateInfo{Available: true, CurrentCommit: "1111111aaaaaaa", LatestCommit: "9999999fffffff", NextCommit: "abcdef1234567890", PendingCheckpoints: 2, UpdateAvailable: true},
		corePinUpdateResult{},
		&postCalled,
	)

	preflightCalled := false
	drv := &fakeRefreshDriver{fakeDriver: &fakeDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: srv.URL + "/"}}
	baseFetcher := &fakeImageFetcher{path: "/tmp/img.qcow2"}
	checkingFetcher := &fakeCheckingImageFetcher{
		fakeImageFetcher: baseFetcher,
		checkInfo:        installer.VMUpdateInfo{CurrentVersion: "v0.8.0", LatestVersion: "v0.9.0", UpdateAvailable: true},
	}
	h := newTestCLIWithRefreshDriver(t, drv, baseFetcher)
	h.cli.imageFetcher = checkingFetcher
	h.cli.httpClient = srv.Client()
	h.cli.preflight = func(vm.LinuxPreflightOptions) error { preflightCalled = true; return nil }

	require.NoError(t, h.cli.saveConfig(PersistedConfig{WizardBind: "127.0.0.1", Profile: "standard", VMReleaseVersion: "v0.8.0", Applied: true}))
	require.NoError(t, h.cli.Run(t.Context(), []string{"update", "--check"}))

	assert.True(t, checkingFetcher.checkCalled)
	assert.False(t, preflightCalled)
	assert.False(t, baseFetcher.called)
	assert.False(t, drv.refreshCalled)
	assert.False(t, postCalled)

	out := h.stdout.String()
	assert.Contains(t, out, "VM Runtime: update available (v0.8.0 -> v0.9.0)")
	assert.Contains(t, out, "Aerial Core · Step 1 of 3 (migration checkpoint abcdef1)")
	assert.Contains(t, out, "Run 'aerial update' again once this rollout finishes.")
}

func TestCLI_Update_CoreOnlyWithCheckpointApply(t *testing.T) {
	t.Parallel()

	postCalled := false
	srv := newFakeWizardServer(t,
		corePinUpdateInfo{Available: true, CurrentCommit: "1111111aaaaaaa", LatestCommit: "9999999fffffff", NextCommit: "deadbee1234567", PendingCheckpoints: 1, UpdateAvailable: true},
		corePinUpdateResult{CurrentCommit: "1111111aaaaaaa", LatestCommit: "9999999fffffff", NextCommit: "deadbee1234567", PendingCheckpoints: 1},
		&postCalled,
	)

	drv := &fakeRefreshDriver{fakeDriver: &fakeDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: srv.URL + "/"}}
	fetcher := &fakeImageFetcher{path: "/tmp/img.qcow2"}
	h := newTestCLIWithRefreshDriver(t, drv, fetcher)
	h.cli.httpClient = srv.Client()

	require.NoError(t, h.cli.Run(t.Context(), []string{"update", "--core"}))
	assert.False(t, fetcher.called)
	assert.False(t, drv.refreshCalled)
	assert.True(t, postCalled)

	out := h.stdout.String()
	assert.NotContains(t, out, "VM Runtime")
	assert.Contains(t, out, "Aerial Core · Step 1 of 2 (migration checkpoint deadbee)")
	assert.Contains(t, out, "Run 'aerial update' again once this rollout finishes.")
}

func TestCLI_Update_CorePin404ReturnsError(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, err := w.Write([]byte("not found"))
		assert.NoError(t, err)
	}))
	t.Cleanup(srv.Close)

	drv := &fakeRefreshDriver{fakeDriver: &fakeDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: srv.URL + "/"}}
	h := newTestCLIWithRefreshDriver(t, drv, &fakeImageFetcher{})
	h.cli.httpClient = srv.Client()

	err := h.cli.Run(t.Context(), []string{"update", "--core", "--check"})
	require.ErrorContains(t, err, "HTTP 404")

	err = h.cli.Run(t.Context(), []string{"update", "--core"})
	require.ErrorContains(t, err, "HTTP 404")
}

func TestCLI_Update_RuntimeOnlyAndForce(t *testing.T) {
	t.Parallel()

	drv := &fakeRefreshDriver{
		fakeDriver: &fakeDriver{
			status: vm.VMStatus{State: vm.VMStateRunning},
		},
	}
	fetcher := &fakeImageFetcher{
		path: "/tmp/aerial-k3s-amd64-v0.9.0.qcow2",
	}
	h := newTestCLIWithRefreshDriver(t, drv, fetcher)

	// Already at v0.9.0 without --force: skips download and refresh.
	require.NoError(t, h.cli.Run(t.Context(), []string{"update", "--runtime", "--no-progress"}))
	assert.False(t, fetcher.called)
	assert.False(t, drv.refreshCalled)
	assert.Contains(t, h.stdout.String(), "VM Runtime is already up to date (vm: v0.9.0).")

	// With --force: forces re-download and refresh.
	h.stdout.Reset()
	require.NoError(t, h.cli.Run(t.Context(), []string{"update", "--runtime", "--force", "--no-progress"}))
	assert.True(t, fetcher.called)
	assert.Equal(t, "v0.9.0", fetcher.version)
	assert.True(t, drv.refreshCalled)
	assert.Equal(t, "VM Runtime updated (vm: v0.9.0).\n", h.stdout.String())
}

func TestCLI_Update_VMVersionOverride(t *testing.T) {
	t.Parallel()

	drv := &fakeRefreshDriver{
		fakeDriver: &fakeDriver{
			status: vm.VMStatus{State: vm.VMStateStopped},
		},
	}
	fetcher := &fakeImageFetcher{
		path: "/tmp/aerial-k3s-amd64-v1.0.0.qcow2",
	}
	h := newTestCLIWithRefreshDriver(t, drv, fetcher)

	err := h.cli.Run(t.Context(), []string{"update", "--runtime", "--vm-version", "v1.0.0", "--no-progress"})
	require.NoError(t, err)

	assert.True(t, fetcher.called)
	assert.Equal(t, "v1.0.0", fetcher.version)
	assert.True(t, drv.refreshCalled)
	assert.Equal(t, "/tmp/aerial-k3s-amd64-v1.0.0.qcow2", drv.refreshedCfg.ImagePath)

	saved, err := h.cli.loadConfig()
	require.NoError(t, err)
	assert.Equal(t, "v1.0.0", saved.VMReleaseVersion)
	assert.True(t, saved.Applied)
	assert.Equal(t, "VM Runtime updated (vm: v1.0.0).\n", h.stdout.String())
	assert.Empty(t, h.stderr.String())
}

func TestCLI_Update_NotInstalled(t *testing.T) {
	t.Parallel()

	for _, state := range []vm.VMState{"", vm.VMStateNotInstalled} {
		drv := &fakeRefreshDriver{
			fakeDriver: &fakeDriver{
				status: vm.VMStatus{State: state},
			},
		}
		fetcher := &fakeImageFetcher{path: "/tmp/img.qcow2"}
		h := newTestCLIWithRefreshDriver(t, drv, fetcher)

		err := h.cli.Run(t.Context(), []string{"update", "--runtime", "--force", "--no-progress"})
		require.Error(t, err)
		assert.ErrorContains(t, err, "aerial up")
		assert.False(t, fetcher.called)
		assert.False(t, drv.refreshCalled)
	}
}

func TestCLI_Update_FetchFailureDoesNotRefreshOrOverwriteConfig(t *testing.T) {
	t.Parallel()

	drv := &fakeRefreshDriver{
		fakeDriver: &fakeDriver{
			status: vm.VMStatus{State: vm.VMStateRunning},
		},
	}
	fetcher := &fakeImageFetcher{
		err: errors.New("download timeout"),
	}
	h := newTestCLIWithRefreshDriver(t, drv, fetcher)

	require.NoError(t, h.cli.saveConfig(PersistedConfig{
		WizardBind:       "0.0.0.0",
		Profile:          "standard",
		VMReleaseVersion: "v0.8.0",
		Applied:          true,
	}))

	err := h.cli.Run(t.Context(), []string{"update", "--runtime", "--vm-version", "v1.0.0", "--no-progress"})
	require.Error(t, err)
	assert.ErrorContains(t, err, "fetch VM image")
	assert.False(t, drv.refreshCalled)

	saved, err := h.cli.loadConfig()
	require.NoError(t, err)
	assert.Equal(t, "v0.8.0", saved.VMReleaseVersion)
}

func TestCLI_Update_UnsupportedDriver(t *testing.T) {
	t.Parallel()

	drv := &fakeDriver{
		status: vm.VMStatus{State: vm.VMStateRunning},
	}
	fetcher := &fakeImageFetcher{path: "/tmp/img.qcow2"}
	h := newTestCLI(t, drv, fetcher)

	err := h.cli.Run(t.Context(), []string{"update", "--runtime", "--force", "--no-progress"})
	require.Error(t, err)
	assert.ErrorContains(t, err, "does not support runtime refresh")
	assert.False(t, fetcher.called)
}

func TestCLI_Update_ErrorPaths(t *testing.T) {
	t.Parallel()

	t.Run("bad flag and empty vm-version", func(t *testing.T) {
		t.Parallel()
		h := newTestCLIWithRefreshDriver(t, &fakeRefreshDriver{fakeDriver: &fakeDriver{}}, &fakeImageFetcher{})
		assert.Error(t, h.cli.Run(t.Context(), []string{"update", "--unknown"}))
		assert.ErrorContains(t, h.cli.Run(t.Context(), []string{"update", "--runtime", "--vm-version", "   "}), "vm-version cannot be empty")
	})

	t.Run("preflight failure", func(t *testing.T) {
		t.Parallel()
		drv := &fakeRefreshDriver{fakeDriver: &fakeDriver{status: vm.VMStatus{State: vm.VMStateRunning}}}
		fetcher := &fakeImageFetcher{path: "/tmp/img.qcow2"}
		h := newTestCLIWithRefreshDriver(t, drv, fetcher)
		h.cli.preflight = func(vm.LinuxPreflightOptions) error {
			return errors.New("/dev/kvm missing")
		}
		err := h.cli.Run(t.Context(), []string{"update", "--runtime", "--force"})
		require.Error(t, err)
		assert.ErrorContains(t, err, "/dev/kvm missing")
		assert.False(t, fetcher.called)
		assert.False(t, drv.refreshCalled)
	})

	t.Run("driver factory, status, and refresh errors", func(t *testing.T) {
		t.Parallel()
		h := newTestCLI(t, &fakeDriver{}, &fakeImageFetcher{})
		h.cli.driverFactory = func(func(string)) (vm.VMDriver, error) {
			return nil, errors.New("limactl missing")
		}
		assert.ErrorContains(t, h.cli.Run(t.Context(), []string{"update", "--runtime", "--force"}), "limactl missing")

		drv := &fakeRefreshDriver{
			fakeDriver: &fakeDriver{
				status:    vm.VMStatus{State: vm.VMStateRunning},
				statusErr: errors.New("status boom"),
			},
		}
		h2 := newTestCLIWithRefreshDriver(t, drv, &fakeImageFetcher{path: "/tmp/img.qcow2"})
		assert.ErrorContains(t, h2.cli.Run(t.Context(), []string{"update", "--runtime", "--force"}), "status boom")

		drv.statusErr = nil
		drv.refreshErr = errors.New("refresh boom")
		assert.ErrorContains(t, h2.cli.Run(t.Context(), []string{"update", "--runtime", "--force", "--no-progress"}), "refresh boom")
	})
}

func TestCLI_Update_ResumesAfterInstanceDeletedOnFailure(t *testing.T) {
	t.Parallel()

	drv := &fakeRefreshDriver{
		fakeDriver: &fakeDriver{
			status:     vm.VMStatus{State: vm.VMStateRunning},
			wizardURL:  "http://127.0.0.1:30090/",
			restartErr: nil,
		},
		refreshErr: errors.New("limactl start failed after delete"),
	}
	fetcher := &fakeImageFetcher{
		path: "/tmp/aerial-k3s-amd64-v1.0.0.qcow2",
	}
	h := newTestCLIWithRefreshDriver(t, drv, fetcher)

	require.NoError(t, h.cli.saveConfig(PersistedConfig{
		WizardBind:       "127.0.0.1",
		Profile:          "standard",
		VMReleaseVersion: "v0.8.0",
		Applied:          true,
	}))

	err := h.cli.Run(t.Context(), []string{"update", "--runtime", "--vm-version", "v1.0.0", "--no-progress"})
	require.Error(t, err)
	assert.ErrorContains(t, err, "limactl start failed after delete")

	midCfg, err := h.cli.loadConfig()
	require.NoError(t, err)
	assert.Equal(t, "v1.0.0", midCfg.PendingUpdateVMVersion)
	assert.Equal(t, "v0.8.0", midCfg.VMReleaseVersion)

	// Simulate the old Lima instance having been deleted before failure; retry without --vm-version.
	drv.status = vm.VMStatus{State: vm.VMStateNotInstalled}
	drv.refreshErr = nil
	drv.refreshCalled = false
	fetcher.called = false
	fetcher.version = ""

	require.NoError(t, h.cli.Run(t.Context(), []string{"update", "--runtime", "--no-progress"}))
	assert.True(t, fetcher.called)
	assert.Equal(t, "v1.0.0", fetcher.version)
	assert.False(t, drv.refreshCalled)
	assert.Equal(t, "/tmp/aerial-k3s-amd64-v1.0.0.qcow2", drv.startedCfg.ImagePath)

	doneCfg, err := h.cli.loadConfig()
	require.NoError(t, err)
	assert.Equal(t, "v1.0.0", doneCfg.VMReleaseVersion)
	assert.Empty(t, doneCfg.PendingUpdateVMVersion)
	assert.True(t, doneCfg.Applied)
	assert.Equal(t, "VM Runtime updated (vm: v1.0.0).\n", h.stdout.String())
}

func TestCLI_Up_ResumesPendingUpdateAfterInstanceDeleted(t *testing.T) {
	t.Parallel()

	drv := &fakeDriver{
		status:    vm.VMStatus{State: vm.VMStateNotInstalled},
		wizardURL: "http://127.0.0.1:30090/",
	}
	fetcher := &fakeImageFetcher{
		path: "/tmp/aerial-k3s-amd64-v1.0.0.qcow2",
	}
	h := newTestCLI(t, drv, fetcher)

	require.NoError(t, h.cli.saveConfig(PersistedConfig{
		WizardBind:             "127.0.0.1",
		Profile:                "standard",
		VMReleaseVersion:       "v0.8.0",
		PendingUpdateVMVersion: "v1.0.0",
		Applied:                true,
	}))

	require.NoError(t, h.cli.Run(t.Context(), []string{"up", "--no-progress"}))
	assert.True(t, fetcher.called)
	assert.Equal(t, "v1.0.0", fetcher.version)
	assert.Equal(t, "/tmp/aerial-k3s-amd64-v1.0.0.qcow2", drv.startedCfg.ImagePath)

	saved, err := h.cli.loadConfig()
	require.NoError(t, err)
	assert.Equal(t, "v1.0.0", saved.VMReleaseVersion)
	assert.Empty(t, saved.PendingUpdateVMVersion)
	assert.True(t, saved.Applied)
}

func TestCLI_Reset_ClearsPendingUpdateTarget(t *testing.T) {
	t.Parallel()

	drv := &fakeRefreshDriver{
		fakeDriver: &fakeDriver{
			status:    vm.VMStatus{State: vm.VMStateNotInstalled},
			wizardURL: "http://127.0.0.1:30090/",
		},
	}
	fetcher := &fakeImageFetcher{path: "/tmp/aerial-k3s-amd64-v0.8.0.qcow2"}
	h := newTestCLIWithRefreshDriver(t, drv, fetcher)

	require.NoError(t, h.cli.saveConfig(PersistedConfig{
		WizardBind:             "127.0.0.1",
		Profile:                "compact",
		VMReleaseVersion:       "v0.8.0",
		PendingUpdateVMVersion: "v1.0.0",
		Applied:                true,
	}))

	require.NoError(t, h.cli.Run(t.Context(), []string{"reset", "--yes"}))
	assert.True(t, drv.resetCalled)

	afterReset, err := h.cli.loadConfig()
	require.NoError(t, err)
	assert.Empty(t, afterReset.PendingUpdateVMVersion)
	assert.Equal(t, "v0.8.0", afterReset.VMReleaseVersion)
	assert.Equal(t, "127.0.0.1", afterReset.WizardBind)
	assert.Equal(t, "compact", afterReset.Profile)

	// Subsequent update --runtime --force must reject as not installed; subsequent up must fetch v0.8.0.
	err = h.cli.Run(t.Context(), []string{"update", "--runtime", "--force", "--no-progress"})
	require.Error(t, err)
	assert.ErrorContains(t, err, "aerial up")
	assert.False(t, fetcher.called)

	require.NoError(t, h.cli.Run(t.Context(), []string{"up", "--no-progress"}))
	assert.True(t, fetcher.called)
	assert.Equal(t, "v0.8.0", fetcher.version)
}
