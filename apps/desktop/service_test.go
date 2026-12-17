package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/azylman/aerial/apps/desktop/internal/installer"
	"github.com/azylman/aerial/apps/desktop/internal/vm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeVMDriver struct {
	mu           sync.Mutex
	status       vm.VMStatus
	statusErr    error
	ensurePath   string
	ensureErr    error
	startErr     error
	stopErr      error
	restartErr   error
	resetErr     error
	wizardURL    string
	wizardErr    error
	logs         []string
	logsErr      error
	lastStartCfg vm.VMConfig
	lastLines    int
}

func (f *fakeVMDriver) Status(_ context.Context) (vm.VMStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.statusErr != nil {
		return vm.VMStatus{}, f.statusErr
	}
	return f.status, nil
}

func (f *fakeVMDriver) EnsureImage(_ context.Context, cfg vm.VMConfig) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ensureErr != nil {
		return "", f.ensureErr
	}
	if f.ensurePath != "" {
		return f.ensurePath, nil
	}
	return cfg.ImagePath, nil
}

func (f *fakeVMDriver) Start(_ context.Context, cfg vm.VMConfig) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastStartCfg = cfg
	if f.startErr != nil {
		return f.startErr
	}
	f.status = vm.VMStatus{State: vm.VMStateRunning, CPUs: cfg.CPUs, MemoryGiB: cfg.MemoryGiB}
	return nil
}

func (f *fakeVMDriver) Stop(_ context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stopErr != nil {
		return f.stopErr
	}
	f.status = vm.VMStatus{State: vm.VMStateStopped}
	return nil
}

func (f *fakeVMDriver) Restart(_ context.Context, cfg vm.VMConfig) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastStartCfg = cfg
	if f.restartErr != nil {
		return f.restartErr
	}
	f.status = vm.VMStatus{State: vm.VMStateRunning, CPUs: cfg.CPUs, MemoryGiB: cfg.MemoryGiB}
	return nil
}

func (f *fakeVMDriver) Reset(_ context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.resetErr != nil {
		return f.resetErr
	}
	f.status = vm.VMStatus{State: vm.VMStateNotInstalled}
	return nil
}

func (f *fakeVMDriver) ReadWizardURL(_ context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.wizardErr != nil {
		return "", f.wizardErr
	}
	return f.wizardURL, nil
}

func (f *fakeVMDriver) TailLogs(_ context.Context, lines int) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastLines = lines
	if f.logsErr != nil {
		return nil, f.logsErr
	}
	return f.logs, nil
}

type fakeImageFetcher struct {
	path string
	err  error
}

func (f *fakeImageFetcher) Fetch(_ context.Context, _, _, _ string, progress installer.ProgressFunc) (string, error) {
	if progress != nil {
		progress(50, 100)
		progress(100, 100)
	}
	if f.err != nil {
		return "", f.err
	}
	return f.path, nil
}

type recordedEvent struct {
	name string
	data any
}

type recordingEmitter struct {
	mu     sync.Mutex
	events []recordedEvent
	notify chan string
}

func newRecordingEmitter() *recordingEmitter {
	return &recordingEmitter{
		notify: make(chan string, 32),
	}
}

func (e *recordingEmitter) Emit(event string, data any) {
	e.mu.Lock()
	e.events = append(e.events, recordedEvent{name: event, data: data})
	e.mu.Unlock()
	select {
	case e.notify <- event:
	default:
	}
}

func (e *recordingEmitter) Snapshot() []recordedEvent {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]recordedEvent, len(e.events))
	copy(out, e.events)
	return out
}

func defaultTestHostResources() vm.HostResources {
	return vm.HostResources{CPUs: 8, MemoryGiB: 32}
}

func TestDesktopService_Validation(t *testing.T) {
	t.Parallel()

	_, err := NewDesktopService(DesktopServiceConfig{})
	require.ErrorContains(t, err, "VM driver is required")

	_, err = NewDesktopService(DesktopServiceConfig{
		Driver:         &fakeVMDriver{},
		InitialProfile: ResourceProfile("invalid"),
	})
	require.ErrorContains(t, err, "unsupported resource profile")
}

func TestDesktopService_SupportsResourceProfile(t *testing.T) {
	t.Parallel()

	defaultSvc, err := NewDesktopService(DesktopServiceConfig{
		Driver: &fakeVMDriver{},
	})
	require.NoError(t, err)
	assert.True(t, defaultSvc.Snapshot().SupportsResourceProfile)

	disabledSvc, err := NewDesktopService(DesktopServiceConfig{
		Driver:                 &fakeVMDriver{},
		DisableResourceProfile: true,
	})
	require.NoError(t, err)
	assert.False(t, disabledSvc.Snapshot().SupportsResourceProfile)
}

func TestDesktopService_LifecycleAndProgress(t *testing.T) {
	t.Parallel()

	driver := &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateNotInstalled}}
	fetcher := &fakeImageFetcher{path: "/tmp/aerial-k3s-arm64.qcow2"}
	emitter := newRecordingEmitter()

	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:               driver,
		Fetcher:              fetcher,
		Emitter:              emitter,
		ReleaseVersion:       "v1.0.0",
		ImageDir:             t.TempDir(),
		HostResourceDetector: defaultTestHostResources,
	})
	require.NoError(t, err)

	require.NoError(t, svc.Start(t.Context()))
	snap := svc.Snapshot()
	assert.Equal(t, vm.VMStateRunning, snap.Status.State)
	assert.Equal(t, ResourceProfileStandard, snap.Profile)
	assert.Nil(t, snap.Progress)

	events := emitter.Snapshot()
	var sawDownload, sawStarting, sawStatus bool
	for _, ev := range events {
		if ev.name == EventVMProgress {
			if p, ok := ev.data.(ProgressEvent); ok {
				if p.Stage == "downloading" && p.Percent == 50 {
					sawDownload = true
				}
				if p.Stage == "starting" {
					sawStarting = true
				}
			}
		}
		if ev.name == EventVMStatus {
			sawStatus = true
		}
	}
	assert.True(t, sawDownload)
	assert.True(t, sawStarting)
	assert.True(t, sawStatus)

	require.NoError(t, svc.Stop(t.Context()))
	assert.Equal(t, vm.VMStateStopped, svc.Snapshot().Status.State)

	require.NoError(t, svc.Restart(t.Context()))
	assert.Equal(t, vm.VMStateRunning, svc.Snapshot().Status.State)

	require.NoError(t, svc.Reset(t.Context()))
	assert.Equal(t, vm.VMStateNotInstalled, svc.Snapshot().Status.State)
}

func TestDesktopService_StartRefetchesMissingCachedImage(t *testing.T) {
	t.Parallel()

	imageDir := t.TempDir()
	firstPath := filepath.Join(imageDir, "first.qcow2")
	require.NoError(t, os.WriteFile(firstPath, []byte("qcow2-v1"), 0o644))

	driver := &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateNotInstalled}}
	fetcher := &fakeImageFetcher{path: firstPath}

	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:         driver,
		Fetcher:        fetcher,
		ReleaseVersion: "v1.0.0",
		ImageDir:       imageDir,
	})
	require.NoError(t, err)

	// Initial start fetches and caches the image path.
	require.NoError(t, svc.Start(t.Context()))
	assert.Equal(t, firstPath, svc.currentVMConfig().ImagePath)
	assert.Equal(t, firstPath, driver.lastStartCfg.ImagePath)

	// Subsequent start in VMStateNotInstalled reuses an existing regular file without re-fetching.
	driver.mu.Lock()
	driver.status = vm.VMStatus{State: vm.VMStateNotInstalled}
	driver.mu.Unlock()
	fetcher.err = errors.New("unexpected fetch when cached image exists")

	require.NoError(t, svc.Start(t.Context()))
	assert.Equal(t, firstPath, svc.currentVMConfig().ImagePath)
	assert.Equal(t, firstPath, driver.lastStartCfg.ImagePath)

	// Removing the cached file on disk triggers a fresh fetch on Start.
	require.NoError(t, os.Remove(firstPath))
	secondPath := filepath.Join(imageDir, "second.qcow2")
	require.NoError(t, os.WriteFile(secondPath, []byte("qcow2-v2"), 0o644))
	driver.mu.Lock()
	driver.status = vm.VMStatus{State: vm.VMStateNotInstalled}
	driver.mu.Unlock()
	fetcher.err = nil
	fetcher.path = secondPath

	require.NoError(t, svc.Start(t.Context()))
	assert.Equal(t, secondPath, svc.currentVMConfig().ImagePath)
	assert.Equal(t, secondPath, driver.lastStartCfg.ImagePath)

	// Reset clears the cached image path so a subsequent Start fetches again.
	require.NoError(t, svc.Reset(t.Context()))
	assert.Empty(t, svc.currentVMConfig().ImagePath)

	thirdPath := filepath.Join(imageDir, "third.qcow2")
	fetcher.path = thirdPath
	require.NoError(t, svc.Start(t.Context()))
	assert.Equal(t, thirdPath, svc.currentVMConfig().ImagePath)
	assert.Equal(t, thirdPath, driver.lastStartCfg.ImagePath)

	// A directory path is treated as missing and triggers a refetch.
	svc.mu.Lock()
	svc.vmCfg.ImagePath = imageDir
	svc.mu.Unlock()
	driver.mu.Lock()
	driver.status = vm.VMStatus{State: vm.VMStateNotInstalled}
	driver.mu.Unlock()
	fourthPath := filepath.Join(imageDir, "fourth.qcow2")
	fetcher.path = fourthPath

	require.NoError(t, svc.Start(t.Context()))
	assert.Equal(t, fourthPath, svc.currentVMConfig().ImagePath)
	assert.Equal(t, fourthPath, driver.lastStartCfg.ImagePath)
}

func TestDesktopService_ResourceProfiles(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		profile     ResourceProfile
		wantCPUs    int
		wantMemGiB  int
		wantErrText string
	}{
		{
			name:       "standard profile",
			profile:    ResourceProfileStandard,
			wantCPUs:   vm.DefaultCPUs,
			wantMemGiB: vm.DefaultMemoryGiB,
		},
		{
			name:       "compact profile",
			profile:    ResourceProfileCompact,
			wantCPUs:   vm.CompactCPUs,
			wantMemGiB: vm.CompactMemoryGiB,
		},
		{
			name:        "invalid profile",
			profile:     ResourceProfile("mega"),
			wantErrText: "unsupported resource profile",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			emitter := newRecordingEmitter()
			svc, err := NewDesktopService(DesktopServiceConfig{
				Driver:               &fakeVMDriver{},
				Emitter:              emitter,
				HostResourceDetector: defaultTestHostResources,
			})
			require.NoError(t, err)
			assert.Equal(t, ResourceProfileStandard, svc.ResourceProfile())

			cfg, err := svc.SetResourceProfile(tc.profile)
			if tc.wantErrText != "" {
				require.ErrorContains(t, err, tc.wantErrText)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantCPUs, cfg.CPUs)
			assert.Equal(t, tc.wantMemGiB, cfg.MemoryGiB)
			assert.Equal(t, tc.profile, svc.ResourceProfile())

			events := emitter.Snapshot()
			require.Len(t, events, 2)
			assert.Equal(t, EventVMProfile, events[0].name)
			assert.Equal(t, EventVMSnapshot, events[1].name)
		})
	}
}

func TestDesktopService_BrowserAndLogs(t *testing.T) {
	t.Parallel()

	var opened []string
	driver := &fakeVMDriver{
		wizardURL: "http://127.0.0.1:30090/?token=secret",
		logs:      []string{"line 1", "line 2"},
	}
	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver: driver,
		OpenBrowser: func(u string) error {
			opened = append(opened, u)
			return nil
		},
	})
	require.NoError(t, err)

	gotWizard, err := svc.OpenSetupWizard(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "http://127.0.0.1:30090/?token=secret", gotWizard)

	gotConsole, err := svc.OpenConsole(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "http://127.0.0.1:30080/console/", gotConsole)
	assert.Equal(t, []string{gotWizard, gotConsole}, opened)

	logs, err := svc.GetLogs(t.Context(), 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"line 1", "line 2"}, logs)
	assert.Equal(t, defaultLogLines, driver.lastLines)
}

func TestDesktopService_GetLogsBootingAndErrors(t *testing.T) {
	t.Parallel()

	const bootingPlaceholder = "Aerial is still starting up — logs will appear in a moment. Click Refresh to check again."

	tests := []struct {
		name          string
		starting      bool
		lastState     vm.VMState
		driverLogs    []string
		driverErr     error
		wantLogs      []string
		wantErrExact  string
		wantNoDupWrap bool
	}{
		{
			name:      "booting via starting flag returns placeholder",
			starting:  true,
			lastState: vm.VMStateStopped,
			driverErr: errors.New("tail VM logs: limactl shell exit 255"),
			wantLogs:  []string{bootingPlaceholder},
		},
		{
			name:      "booting via lastStatus starting returns placeholder",
			starting:  false,
			lastState: vm.VMStateStarting,
			driverErr: errors.New("limactl shell exit 255"),
			wantLogs:  []string{bootingPlaceholder},
		},
		{
			name:       "passthrough when TailLogs succeeds while starting",
			starting:   true,
			lastState:  vm.VMStateStarting,
			driverLogs: []string{"k3s ready", "setup-wizard listening"},
			wantLogs:   []string{"k3s ready", "setup-wizard listening"},
		},
		{
			name:          "not starting avoids duplicated tail VM logs prefix",
			starting:      false,
			lastState:     vm.VMStateRunning,
			driverErr:     errors.New("tail VM logs: exit status 255"),
			wantErrExact:  "tail VM logs: exit status 255",
			wantNoDupWrap: true,
		},
		{
			name:         "not starting wraps raw error once",
			starting:     false,
			lastState:    vm.VMStateError,
			driverErr:    errors.New("connection refused"),
			wantErrExact: "tail VM logs: connection refused",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			driver := &fakeVMDriver{
				logs:    tc.driverLogs,
				logsErr: tc.driverErr,
			}
			svc, err := NewDesktopService(DesktopServiceConfig{Driver: driver})
			require.NoError(t, err)

			svc.mu.Lock()
			svc.starting = tc.starting
			svc.lastStatus = vm.VMStatus{State: tc.lastState}
			svc.mu.Unlock()

			got, err := svc.GetLogs(t.Context(), 50)
			if tc.wantErrExact != "" {
				require.EqualError(t, err, tc.wantErrExact)
				if tc.wantNoDupWrap {
					assert.Equal(t, 1, strings.Count(err.Error(), "tail VM logs"))
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantLogs, got)
		})
	}
}

func TestDesktopService_ErrorsAndPolling(t *testing.T) {
	t.Parallel()

	boom := errors.New("boom")
	driver := &fakeVMDriver{
		statusErr:  boom,
		ensureErr:  boom,
		startErr:   boom,
		stopErr:    boom,
		restartErr: boom,
		resetErr:   boom,
		wizardErr:  boom,
		logsErr:    boom,
	}
	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:  driver,
		Fetcher: &fakeImageFetcher{err: boom},
	})
	require.NoError(t, err)

	_, err = svc.GetLogs(t.Context(), 50)
	require.Error(t, err)

	_, err = svc.Status(t.Context())
	require.Error(t, err)
	require.Error(t, svc.Start(t.Context()))
	require.Error(t, svc.Stop(t.Context()))
	require.Error(t, svc.Restart(t.Context()))
	require.Error(t, svc.Reset(t.Context()))
	_, err = svc.OpenSetupWizard(t.Context())
	require.Error(t, err)
	_, err = svc.OpenConsole(t.Context())
	require.ErrorContains(t, err, "browser opener is not configured")
	activityLogs, err := svc.GetLogs(t.Context(), 50)
	require.NoError(t, err)
	assert.NotEmpty(t, activityLogs)

	// Verify polling emits status events and stops cleanly.
	pollDriver := &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}}
	emitter := newRecordingEmitter()
	pollSvc, err := NewDesktopService(DesktopServiceConfig{
		Driver: pollDriver,
	})
	require.NoError(t, err)
	pollSvc.SetEmitter(emitter)
	pollSvc.SetBrowserOpener(func(string) error { return nil })

	pollSvc.StartPolling(t.Context(), 20*time.Millisecond)
	t.Cleanup(pollSvc.StopPolling)

	select {
	case ev := <-emitter.notify:
		assert.Equal(t, EventVMStatus, ev)
	case <-time.After(2 * time.Second):
		require.Fail(t, "timed out waiting for polled status event")
	}

	pollSvc.StopPolling()
}

type fakePrefsStore struct {
	mu      sync.Mutex
	prefs   DesktopPrefs
	loadErr error
	saveErr error
}

func (f *fakePrefsStore) Load() (DesktopPrefs, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.loadErr != nil {
		return DesktopPrefs{}, f.loadErr
	}
	return f.prefs, nil
}

func (f *fakePrefsStore) Save(p DesktopPrefs) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.saveErr != nil {
		return f.saveErr
	}
	f.prefs = p
	return nil
}

type fakeLaunchAgent struct {
	mu      sync.Mutex
	enabled bool
	err     error
}

func (f *fakeLaunchAgent) SetEnabled(enabled bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.enabled = enabled
	return nil
}

func TestDesktopService_VersionInfoAndQuit(t *testing.T) {
	t.Parallel()

	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:         &fakeVMDriver{},
		DesktopVersion: "v0.2.0",
		ReleaseVersion: "v0.1.0",
	})
	require.NoError(t, err)

	assert.Equal(t, VersionInfo{
		DesktopVersion: "v0.2.0",
		VMVersion:      "v0.1.0",
	}, svc.VersionInfo())

	require.ErrorContains(t, svc.Quit(), "quitter is not configured")

	var quitCalled bool
	svc.SetQuitter(func() { quitCalled = true })
	require.NoError(t, svc.Quit())
	assert.True(t, quitCalled)
}

func TestDesktopService_RepullVMImage(t *testing.T) {
	t.Parallel()

	emitter := newRecordingEmitter()
	fetcher := &fakeImageFetcher{path: "/tmp/refetched-aerial.qcow2"}
	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:         &fakeVMDriver{},
		Fetcher:        fetcher,
		Emitter:        emitter,
		ReleaseVersion: "v0.1.0",
		ImageDir:       t.TempDir(),
	})
	require.NoError(t, err)

	require.NoError(t, svc.RepullVMImage(t.Context()))
	assert.Equal(t, "/tmp/refetched-aerial.qcow2", svc.currentVMConfig().ImagePath)
	assert.Nil(t, svc.Snapshot().Progress)

	var sawProgress bool
	for _, ev := range emitter.Snapshot() {
		if ev.name == EventVMProgress {
			if p, ok := ev.data.(ProgressEvent); ok && p.Stage == "downloading" && p.Percent == 50 {
				sawProgress = true
			}
		}
	}
	assert.True(t, sawProgress)

	// Unconfigured fetcher returns an error.
	unconfigured, err := NewDesktopService(DesktopServiceConfig{Driver: &fakeVMDriver{}})
	require.NoError(t, err)
	require.ErrorContains(t, unconfigured.RepullVMImage(t.Context()), "image fetcher is not configured")

	// Fetcher failure clears progress, preserves previous ImagePath, and returns error.
	failSvc, err := NewDesktopService(DesktopServiceConfig{
		Driver:         &fakeVMDriver{},
		Fetcher:        &fakeImageFetcher{err: errors.New("network down")},
		ReleaseVersion: "v0.1.0",
		ImageDir:       t.TempDir(),
	})
	require.NoError(t, err)
	failSvc.mu.Lock()
	failSvc.vmCfg.ImagePath = "/tmp/previous-valid.qcow2"
	failSvc.mu.Unlock()
	require.ErrorContains(t, failSvc.RepullVMImage(t.Context()), "fetch VM image")
	assert.Equal(t, "/tmp/previous-valid.qcow2", failSvc.currentVMConfig().ImagePath)
	assert.Nil(t, failSvc.Snapshot().Progress)
}

func TestDesktopService_Preferences(t *testing.T) {
	t.Parallel()

	store := &fakePrefsStore{prefs: DesktopPrefs{
		AutoStartVM:   true,
		ConfigRepoURL: "ssh://git@github.com/example/aerial-config.git",
	}}
	agent := &fakeLaunchAgent{}
	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:               &fakeVMDriver{},
		PrefsStore:           store,
		LaunchAgent:          agent,
		HostResourceDetector: defaultTestHostResources,
	})
	require.NoError(t, err)
	assert.Equal(t, DesktopPrefs{
		AutoStartVM:      true,
		KeepAwakeOnPower: boolPtr(false),
		ResourceProfile:  ResourceProfileStandard,
		ConfigRepoURL:    "https://github.com/example/aerial-config",
	}, svc.GetPreferences())

	updated, err := svc.SetPreferences(DesktopPrefs{LaunchAtLogin: true, AutoStartVM: false})
	require.NoError(t, err)
	assert.Equal(t, DesktopPrefs{
		LaunchAtLogin:    true,
		AutoStartVM:      false,
		KeepAwakeOnPower: boolPtr(false),
		ResourceProfile:  ResourceProfileStandard,
		ConfigRepoURL:    "https://github.com/example/aerial-config",
	}, updated)
	assert.Equal(t, updated, svc.GetPreferences())
	assert.True(t, agent.enabled)
	assert.Equal(t, updated, store.prefs)

	// LaunchAgent error preserves previous prefs.
	agent.err = errors.New("permission denied")
	got, err := svc.SetPreferences(DesktopPrefs{LaunchAtLogin: false, AutoStartVM: true})
	require.ErrorContains(t, err, "update launch at login")
	assert.Equal(t, updated, got)
	agent.err = nil

	// Store save error preserves previous prefs.
	store.saveErr = errors.New("disk full")
	got, err = svc.SetPreferences(DesktopPrefs{LaunchAtLogin: false, AutoStartVM: true})
	require.ErrorContains(t, err, "save desktop preferences")
	assert.Equal(t, updated, got)

	// Store load error falls back to defaults rather than failing startup.
	fallbackSvc, err := NewDesktopService(DesktopServiceConfig{
		Driver:         &fakeVMDriver{},
		PrefsStore:     &fakePrefsStore{loadErr: errors.New("corrupt")},
		InitialProfile: ResourceProfileCompact,
	})
	require.NoError(t, err)
	assert.Equal(t, DesktopPrefs{
		KeepAwakeOnPower: boolPtr(false),
		ResourceProfile:  ResourceProfileCompact,
	}, fallbackSvc.GetPreferences())
	assert.Equal(t, ResourceProfileCompact, fallbackSvc.ResourceProfile())
}

type reportingFakeDriver struct {
	fakeVMDriver
	reporter      func(stage, message, detail string)
	onStartHook   func()
	startProgress []struct{ stage, message, detail string }
}

func (r *reportingFakeDriver) SetProgressReporter(fn func(stage, message, detail string)) {
	r.reporter = fn
}

func (r *reportingFakeDriver) Start(ctx context.Context, cfg vm.VMConfig) error {
	for _, p := range r.startProgress {
		if r.reporter != nil {
			r.reporter(p.stage, p.message, p.detail)
		}
	}
	if r.onStartHook != nil {
		r.onStartHook()
	}
	return r.fakeVMDriver.Start(ctx, cfg)
}

type reportingFakeFetcher struct {
	fakeImageFetcher
	stageFn installer.StageFunc
}

func (r *reportingFakeFetcher) SetStageFunc(fn installer.StageFunc) {
	r.stageFn = fn
}

func (r *reportingFakeFetcher) Fetch(ctx context.Context, v, a, d string, progress installer.ProgressFunc) (string, error) {
	if r.stageFn != nil {
		r.stageFn("resolving", "Resolving latest VM release...", 0, 0)
		r.stageFn("downloading", "Downloading Aerial VM image (part 1 of 2)...", 1, 2)
	}
	return r.fakeImageFetcher.Fetch(ctx, v, a, d, progress)
}

func TestDesktopService_StartingStateGuardAndLifecycleProgress(t *testing.T) {
	t.Parallel()

	emitter := newRecordingEmitter()
	driver := &reportingFakeDriver{
		fakeVMDriver: fakeVMDriver{
			status: vm.VMStatus{State: vm.VMStateNotInstalled},
		},
		startProgress: []struct{ stage, message, detail string }{
			{stage: "booting", message: "Booting Aerial VM...", detail: "Starting VM"},
			{stage: "waiting_cluster", message: "Starting k3s and Setup Wizard...", detail: "Waiting for Setup Wizard health check..."},
		},
	}
	fetcher := &reportingFakeFetcher{
		fakeImageFetcher: fakeImageFetcher{path: "/tmp/aerial.qcow2"},
	}

	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:               driver,
		Fetcher:              fetcher,
		Emitter:              emitter,
		ReleaseVersion:       "v1.0.0",
		ImageDir:             t.TempDir(),
		HostResourceDetector: defaultTestHostResources,
	})
	require.NoError(t, err)

	var statusDuringStart vm.VMState
	driver.onStartHook = func() {
		driver.mu.Lock()
		driver.status = vm.VMStatus{State: vm.VMStateRunning}
		driver.mu.Unlock()
		st, stErr := svc.Status(t.Context())
		require.NoError(t, stErr)
		statusDuringStart = st.State
	}

	require.NoError(t, svc.Start(t.Context()))
	assert.Equal(t, vm.VMStateStarting, statusDuringStart)
	assert.Equal(t, vm.VMStateRunning, svc.Snapshot().Status.State)

	require.NoError(t, svc.Stop(t.Context()))
	require.NoError(t, svc.Restart(t.Context()))
	require.NoError(t, svc.Reset(t.Context()))

	var (
		sawResolving      bool
		sawPartDownload   bool
		sawBootingDetail  bool
		sawWaitingCluster bool
		sawStopping       bool
		sawRestarting     bool
		sawResetting      bool
	)
	for _, ev := range emitter.Snapshot() {
		if ev.name != EventVMProgress {
			continue
		}
		p, ok := ev.data.(ProgressEvent)
		if !ok {
			continue
		}
		assert.Greater(t, p.StartedAt, int64(0))
		switch p.Stage {
		case "resolving":
			sawResolving = true
			assert.True(t, p.Indeterminate)
		case "downloading":
			if p.PartIndex == 1 && p.PartCount == 2 && p.Percent == 50 {
				sawPartDownload = true
			}
		case "booting":
			if p.Detail == "Starting VM" {
				sawBootingDetail = true
			}
		case "waiting_cluster":
			sawWaitingCluster = true
		case "stopping":
			sawStopping = true
			assert.True(t, p.Indeterminate)
		case "restarting":
			sawRestarting = true
			assert.True(t, p.Indeterminate)
		case "resetting":
			sawResetting = true
			assert.True(t, p.Indeterminate)
		}
	}
	assert.True(t, sawResolving)
	assert.True(t, sawPartDownload)
	assert.True(t, sawBootingDetail)
	assert.True(t, sawWaitingCluster)
	assert.True(t, sawStopping)
	assert.True(t, sawRestarting)
	assert.True(t, sawResetting)
}

func TestDesktopService_DownloadProgressUnknownTotal(t *testing.T) {
	t.Parallel()

	emitter := newRecordingEmitter()
	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:  &fakeVMDriver{},
		Emitter: emitter,
	})
	require.NoError(t, err)

	cb := svc.downloadProgressCallback(12345)
	cb(1024, -1)

	events := emitter.Snapshot()
	require.Len(t, events, 1)
	p, ok := events[0].data.(ProgressEvent)
	require.True(t, ok)
	assert.Equal(t, "downloading", p.Stage)
	assert.True(t, p.Indeterminate)
	assert.Equal(t, float64(0), p.Percent)
	assert.Equal(t, int64(1024), p.Downloaded)
	assert.Equal(t, int64(12345), p.StartedAt)
}

func TestDesktopService_Hide(t *testing.T) {
	t.Parallel()

	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver: &fakeVMDriver{},
	})
	require.NoError(t, err)

	require.ErrorContains(t, svc.Hide(), "hider is not configured")

	var hideCalls int
	svc.SetHider(func() {
		hideCalls++
	})
	require.NoError(t, svc.Hide())
	assert.Equal(t, 1, hideCalls)

	var cfgHideCalls int
	svcWithCfg, err := NewDesktopService(DesktopServiceConfig{
		Driver: &fakeVMDriver{},
		Hider: func() {
			cfgHideCalls++
		},
	})
	require.NoError(t, err)
	require.NoError(t, svcWithCfg.Hide())
	assert.Equal(t, 1, cfgHideCalls)
}

func TestDesktopService_ProfilePersistenceAcrossRelaunch(t *testing.T) {
	t.Parallel()

	prefsPath := filepath.Join(t.TempDir(), "prefs.json")
	store := NewFilePrefsStore(prefsPath)

	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:               &fakeVMDriver{},
		PrefsStore:           store,
		InitialProfile:       ResourceProfileStandard,
		HostResourceDetector: defaultTestHostResources,
	})
	require.NoError(t, err)
	assert.Equal(t, ResourceProfileStandard, svc.ResourceProfile())

	cfg, err := svc.SetResourceProfile(ResourceProfileCompact)
	require.NoError(t, err)
	assert.Equal(t, vm.CompactCPUs, cfg.CPUs)
	assert.Equal(t, vm.CompactMemoryGiB, cfg.MemoryGiB)

	// Toggling startup preferences without ResourceProfile preserves Compact.
	updated, err := svc.SetPreferences(DesktopPrefs{AutoStartVM: true})
	require.NoError(t, err)
	assert.Equal(t, ResourceProfileCompact, updated.ResourceProfile)

	// Relaunching with a new DesktopService restores Compact over InitialProfile.
	relaunched, err := NewDesktopService(DesktopServiceConfig{
		Driver:         &fakeVMDriver{},
		PrefsStore:     store,
		InitialProfile: ResourceProfileStandard,
	})
	require.NoError(t, err)
	assert.Equal(t, ResourceProfileCompact, relaunched.ResourceProfile())
	assert.Equal(t, DesktopPrefs{
		AutoStartVM:      true,
		KeepAwakeOnPower: boolPtr(false),
		ResourceProfile:  ResourceProfileCompact,
	}, relaunched.GetPreferences())

	// Save failure in SetResourceProfile returns an error without mutating active profile.
	failStore := &fakePrefsStore{saveErr: errors.New("read-only fs")}
	failSvc, err := NewDesktopService(DesktopServiceConfig{
		Driver:               &fakeVMDriver{},
		PrefsStore:           failStore,
		HostResourceDetector: defaultTestHostResources,
	})
	require.NoError(t, err)
	_, err = failSvc.SetResourceProfile(ResourceProfileCompact)
	require.ErrorContains(t, err, "save resource profile preference")
	assert.Equal(t, ResourceProfileStandard, failSvc.ResourceProfile())
}

func TestDesktopService_ConcurrentLifecycleRejection(t *testing.T) {
	t.Parallel()

	started := make(chan struct{})
	release := make(chan struct{})
	driver := &reportingFakeDriver{
		fakeVMDriver: fakeVMDriver{
			status: vm.VMStatus{State: vm.VMStateStopped},
		},
		onStartHook: func() {
			close(started)
			<-release
		},
	}

	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:         driver,
		Fetcher:        &fakeImageFetcher{path: "/tmp/aerial.qcow2"},
		ReleaseVersion: "v1.0.0",
		ImageDir:       t.TempDir(),
	})
	require.NoError(t, err)

	startErrCh := make(chan error, 1)
	go func() {
		startErrCh <- svc.Start(t.Context())
	}()

	<-started
	assert.Equal(t, "start", svc.Snapshot().ActiveOp)

	require.ErrorContains(t, svc.Start(t.Context()), "already in progress")
	require.ErrorContains(t, svc.Stop(t.Context()), "already in progress")
	require.ErrorContains(t, svc.Restart(t.Context()), "already in progress")
	require.ErrorContains(t, svc.Reset(t.Context()), "already in progress")
	require.ErrorContains(t, svc.RepullVMImage(t.Context()), "already in progress")

	close(release)
	require.NoError(t, <-startErrCh)
	assert.Empty(t, svc.Snapshot().ActiveOp)
}

func TestDesktopService_StartSkipsFetchAndEnsureForExistingVM(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		state vm.VMState
	}{
		{name: "stopped VM", state: vm.VMStateStopped},
		{name: "running VM", state: vm.VMStateRunning},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			driver := &fakeVMDriver{
				status:    vm.VMStatus{State: tc.state},
				ensureErr: errors.New("EnsureImage must not be called for existing VM"),
			}
			fetcher := &fakeImageFetcher{
				err: errors.New("Fetcher.Fetch must not be called for existing VM"),
			}

			svc, err := NewDesktopService(DesktopServiceConfig{
				Driver:         driver,
				Fetcher:        fetcher,
				ReleaseVersion: "v1.0.0",
				ImageDir:       t.TempDir(),
			})
			require.NoError(t, err)

			require.NoError(t, svc.Start(t.Context()))
			assert.Equal(t, vm.VMStateRunning, svc.Snapshot().Status.State)
		})
	}
}

type blockingFetcher struct {
	started chan struct{}
}

func (f *blockingFetcher) Fetch(ctx context.Context, _, _, _ string, _ installer.ProgressFunc) (string, error) {
	close(f.started)
	<-ctx.Done()
	return "", ctx.Err()
}

type blockingStartDriver struct {
	fakeVMDriver
	started chan struct{}
}

func (d *blockingStartDriver) Start(ctx context.Context, _ vm.VMConfig) error {
	close(d.started)
	<-ctx.Done()
	return ctx.Err()
}

func TestDesktopService_CancelOperation(t *testing.T) {
	t.Parallel()

	t.Run("returns false when idle", func(t *testing.T) {
		t.Parallel()
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver: &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateStopped}},
		})
		require.NoError(t, err)
		assert.False(t, svc.CancelOperation())
	})

	t.Run("cancels in-flight Start download", func(t *testing.T) {
		t.Parallel()
		fetcher := &blockingFetcher{started: make(chan struct{})}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:         &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateNotInstalled}},
			Fetcher:        fetcher,
			ReleaseVersion: "v1.0.0",
			ImageDir:       t.TempDir(),
		})
		require.NoError(t, err)

		errCh := make(chan error, 1)
		go func() {
			errCh <- svc.Start(t.Context())
		}()

		<-fetcher.started
		assert.Equal(t, "start", svc.Snapshot().ActiveOp)
		assert.True(t, svc.CancelOperation())
		assert.False(t, svc.CancelOperation())

		err = <-errCh
		require.ErrorIs(t, err, context.Canceled)
		snap := svc.Snapshot()
		assert.Empty(t, snap.ActiveOp)
		assert.Nil(t, snap.Progress)
		assert.Equal(t, vm.VMStateNotInstalled, snap.Status.State)
	})

	t.Run("cancels in-flight Start boot", func(t *testing.T) {
		t.Parallel()
		driver := &blockingStartDriver{
			fakeVMDriver: fakeVMDriver{status: vm.VMStatus{State: vm.VMStateStopped}},
			started:      make(chan struct{}),
		}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver: driver,
		})
		require.NoError(t, err)

		errCh := make(chan error, 1)
		go func() {
			errCh <- svc.Start(t.Context())
		}()

		<-driver.started
		assert.Equal(t, "start", svc.Snapshot().ActiveOp)
		assert.True(t, svc.CancelOperation())

		err = <-errCh
		require.ErrorIs(t, err, context.Canceled)
		snap := svc.Snapshot()
		assert.Empty(t, snap.ActiveOp)
		assert.Nil(t, snap.Progress)
		assert.Equal(t, vm.VMStateStopped, snap.Status.State)
	})

	t.Run("cancels in-flight RepullVMImage", func(t *testing.T) {
		t.Parallel()
		fetcher := &blockingFetcher{started: make(chan struct{})}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:         &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}},
			Fetcher:        fetcher,
			ReleaseVersion: "v1.0.0",
			ImageDir:       t.TempDir(),
		})
		require.NoError(t, err)

		errCh := make(chan error, 1)
		go func() {
			errCh <- svc.RepullVMImage(t.Context())
		}()

		<-fetcher.started
		assert.Equal(t, "repull", svc.Snapshot().ActiveOp)
		assert.True(t, svc.CancelOperation())

		err = <-errCh
		require.ErrorIs(t, err, context.Canceled)
		snap := svc.Snapshot()
		assert.Empty(t, snap.ActiveOp)
		assert.Nil(t, snap.Progress)
		assert.Equal(t, vm.VMStateRunning, snap.Status.State)
	})
}

type fakeUpdateFetcher struct {
	info installer.DesktopUpdateInfo
	err  error
}

func (f *fakeUpdateFetcher) Fetch(context.Context, string, string, string, installer.ProgressFunc) (string, error) {
	return "", nil
}

func (f *fakeUpdateFetcher) CheckDesktopUpdate(_ context.Context, currentVersion string) (installer.DesktopUpdateInfo, error) {
	if f.err != nil {
		return installer.DesktopUpdateInfo{}, f.err
	}
	info := f.info
	if info.CurrentVersion == "" {
		info.CurrentVersion = currentVersion
	}
	return info, nil
}

func TestDesktopService_StopAndQuit(t *testing.T) {
	t.Parallel()

	t.Run("stops running VM before quitting", func(t *testing.T) {
		t.Parallel()
		driver := &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}}
		quitCalled := false
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:  driver,
			Quitter: func() { quitCalled = true },
		})
		require.NoError(t, err)

		require.NoError(t, svc.StopAndQuit(t.Context()))
		st, err := driver.Status(t.Context())
		require.NoError(t, err)
		assert.Equal(t, vm.VMStateStopped, st.State)
		assert.True(t, quitCalled)
	})

	t.Run("returns stop error without quitting", func(t *testing.T) {
		t.Parallel()
		driver := &fakeVMDriver{
			status:  vm.VMStatus{State: vm.VMStateRunning},
			stopErr: errors.New("stop failed"),
		}
		quitCalled := false
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:  driver,
			Quitter: func() { quitCalled = true },
		})
		require.NoError(t, err)

		err = svc.StopAndQuit(t.Context())
		require.ErrorContains(t, err, "stop failed")
		st, err := driver.Status(t.Context())
		require.NoError(t, err)
		assert.Equal(t, vm.VMStateRunning, st.State)
		assert.False(t, quitCalled)
	})

	t.Run("quits directly when VM is not running", func(t *testing.T) {
		t.Parallel()
		driver := &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateStopped}}
		quitCalled := false
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:  driver,
			Quitter: func() { quitCalled = true },
		})
		require.NoError(t, err)

		require.NoError(t, svc.StopAndQuit(t.Context()))
		st, err := driver.Status(t.Context())
		require.NoError(t, err)
		assert.Equal(t, vm.VMStateStopped, st.State)
		assert.True(t, quitCalled)
	})
}

func TestDesktopService_CheckForUpdate(t *testing.T) {
	t.Parallel()

	t.Run("delegates to update-capable fetcher", func(t *testing.T) {
		t.Parallel()
		fetcher := &fakeUpdateFetcher{
			info: installer.DesktopUpdateInfo{
				LatestVersion:   "desktop/v1.2.0",
				ReleaseURL:      "https://github.com/azylman/aerial/releases/tag/desktop/v1.2.0",
				UpdateAvailable: true,
			},
		}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:         &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateStopped}},
			Fetcher:        fetcher,
			DesktopVersion: "v1.1.0",
		})
		require.NoError(t, err)

		info, err := svc.CheckForUpdate(t.Context())
		require.NoError(t, err)
		assert.Equal(t, installer.DesktopUpdateInfo{
			CurrentVersion:  "v1.1.0",
			LatestVersion:   "desktop/v1.2.0",
			ReleaseURL:      "https://github.com/azylman/aerial/releases/tag/desktop/v1.2.0",
			UpdateAvailable: true,
		}, info)
	})

	t.Run("returns current version when fetcher does not support update checks", func(t *testing.T) {
		t.Parallel()
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:         &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateStopped}},
			DesktopVersion: "v1.1.0",
		})
		require.NoError(t, err)

		info, err := svc.CheckForUpdate(t.Context())
		require.NoError(t, err)
		assert.Equal(t, installer.DesktopUpdateInfo{
			CurrentVersion: "v1.1.0",
		}, info)
	})
}

func TestDesktopService_OpenURL(t *testing.T) {
	t.Parallel()

	t.Run("opens valid https URL", func(t *testing.T) {
		t.Parallel()
		var opened string
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:      &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateStopped}},
			OpenBrowser: func(u string) error { opened = u; return nil },
		})
		require.NoError(t, err)

		require.NoError(t, svc.OpenURL("https://github.com/azylman/aerial/releases/tag/desktop/v1.2.0"))
		assert.Equal(t, "https://github.com/azylman/aerial/releases/tag/desktop/v1.2.0", opened)
	})

	t.Run("rejects non-https schemes", func(t *testing.T) {
		t.Parallel()
		opened := false
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:      &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateStopped}},
			OpenBrowser: func(string) error { opened = true; return nil },
		})
		require.NoError(t, err)

		for _, bad := range []string{"http://example.com", "javascript:alert(1)", "file:///etc/passwd", "", "https://"} {
			err := svc.OpenURL(bad)
			require.Error(t, err, "expected error for %q", bad)
		}
		assert.False(t, opened)
	})
}

func TestDesktopService_OpenLogFolder(t *testing.T) {
	t.Parallel()

	t.Run("returns error when logDir is empty", func(t *testing.T) {
		t.Parallel()
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:      &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateStopped}},
			OpenBrowser: func(string) error { return nil },
		})
		require.NoError(t, err)

		err = svc.OpenLogFolder()
		require.ErrorContains(t, err, "log directory is not configured")
	})

	t.Run("opens configured logDir as file URL", func(t *testing.T) {
		t.Parallel()
		var opened string
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:      &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateStopped}},
			LogDir:      "/Users/tester/Library/Logs/Aerial",
			OpenBrowser: func(u string) error { opened = u; return nil },
		})
		require.NoError(t, err)

		require.NoError(t, svc.OpenLogFolder())
		assert.Equal(t, "file:///Users/tester/Library/Logs/Aerial", opened)
	})
}

func TestDesktopService_BuildDiagnostics(t *testing.T) {
	t.Parallel()

	t.Run("includes version, VM resources, profile, and recent logs", func(t *testing.T) {
		t.Parallel()
		driver := &fakeVMDriver{
			status: vm.VMStatus{
				State:     vm.VMStateRunning,
				CPUs:      4,
				MemoryGiB: 10,
				DiskGiB:   60,
				Arch:      "arm64",
			},
			logs: []string{"k3s ready", "aerial-eri healthy"},
		}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:         driver,
			DesktopVersion: "v1.1.0",
			ReleaseVersion: "v0.9.0",
			InitialProfile: ResourceProfileCompact,
		})
		require.NoError(t, err)

		diag, err := svc.BuildDiagnostics(t.Context())
		require.NoError(t, err)
		assert.Contains(t, diag, "Desktop Version: v1.1.0")
		assert.Contains(t, diag, "VM Version: v0.9.0")
		assert.Contains(t, diag, "VM State: running")
		assert.Contains(t, diag, "VM Resources: 4 CPUs, 10 GiB RAM, 60 GiB disk")
		assert.Contains(t, diag, "Resource Profile: compact")
		assert.Contains(t, diag, "Active Operation: none")
		assert.Contains(t, diag, "k3s ready")
		assert.Contains(t, diag, "aerial-eri healthy")
	})

	t.Run("handles unavailable logs gracefully", func(t *testing.T) {
		t.Parallel()
		driver := &fakeVMDriver{
			status:  vm.VMStatus{State: vm.VMStateStopped},
			logsErr: errors.New("vm is stopped"),
		}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:         driver,
			DesktopVersion: "v1.1.0",
			ReleaseVersion: "v0.9.0",
		})
		require.NoError(t, err)

		diag, err := svc.BuildDiagnostics(t.Context())
		require.NoError(t, err)
		assert.Contains(t, diag, "VM State: stopped")
		assert.Contains(t, diag, "logs unavailable")
		assert.Contains(t, diag, "vm is stopped")
	})
}

func TestDesktopService_SetupCompleteProbe(t *testing.T) {
	t.Parallel()

	t.Run("sets SetupComplete true when wizard reports day2", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/status" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"mode":"day2"}`))
		}))
		t.Cleanup(srv.Close)

		driver := &fakeVMDriver{
			status:    vm.VMStatus{State: vm.VMStateRunning},
			wizardURL: srv.URL + "/?token=abc",
		}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:     driver,
			HTTPClient: srv.Client(),
		})
		require.NoError(t, err)

		_, err = svc.Status(t.Context())
		require.NoError(t, err)
		assert.True(t, svc.Snapshot().SetupComplete)
	})

	t.Run("sets SetupComplete false when wizard reports setup", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"mode":"setup"}`))
		}))
		t.Cleanup(srv.Close)

		driver := &fakeVMDriver{
			status:    vm.VMStatus{State: vm.VMStateRunning},
			wizardURL: srv.URL + "/?token=abc",
		}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:     driver,
			HTTPClient: srv.Client(),
		})
		require.NoError(t, err)

		_, err = svc.Status(t.Context())
		require.NoError(t, err)
		assert.False(t, svc.Snapshot().SetupComplete)
	})
}

func TestDesktopService_ShowWindows(t *testing.T) {
	t.Parallel()

	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver: &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateStopped}},
	})
	require.NoError(t, err)

	require.ErrorContains(t, svc.ShowSettings(), "settings window is not configured")
	require.ErrorContains(t, svc.ShowOnboarding(), "onboarding window is not configured")

	var settingsShown, onboardingShown bool
	svc.SetSettingsShower(func() { settingsShown = true })
	svc.SetOnboardingShower(func() { onboardingShown = true })

	require.NoError(t, svc.ShowSettings())
	require.NoError(t, svc.ShowOnboarding())
	assert.True(t, settingsShown)
	assert.True(t, onboardingShown)
}
