package main

import (
	"context"
	"errors"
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

func TestDesktopService_Validation(t *testing.T) {
	t.Parallel()

	_, err := NewDesktopService(DesktopServiceConfig{})
	require.ErrorContains(t, err, "VM driver is required")

	_, err = NewDesktopService(DesktopServiceConfig{
		Driver:         &fakeVMDriver{},
		InitialProfile: MemoryProfile("invalid"),
	})
	require.ErrorContains(t, err, "unsupported memory profile")
}

func TestDesktopService_LifecycleAndProgress(t *testing.T) {
	t.Parallel()

	driver := &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateStopped}}
	fetcher := &fakeImageFetcher{path: "/tmp/aerial-k3s-arm64.qcow2"}
	emitter := newRecordingEmitter()

	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:         driver,
		Fetcher:        fetcher,
		Emitter:        emitter,
		ReleaseVersion: "v1.0.0",
		ImageDir:       t.TempDir(),
	})
	require.NoError(t, err)

	require.NoError(t, svc.Start(t.Context()))
	snap := svc.Snapshot()
	assert.Equal(t, vm.VMStateRunning, snap.Status.State)
	assert.Equal(t, MemoryProfileStandard, snap.Profile)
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

func TestDesktopService_MemoryProfiles(t *testing.T) {
	t.Parallel()

	driver := &fakeVMDriver{}
	emitter := newRecordingEmitter()
	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:  driver,
		Emitter: emitter,
	})
	require.NoError(t, err)
	assert.Equal(t, MemoryProfileStandard, svc.MemoryProfile())

	cfg, err := svc.SetMemoryProfile(MemoryProfileLowMemory)
	require.NoError(t, err)
	assert.Equal(t, vm.LowMemoryCPUs, cfg.CPUs)
	assert.Equal(t, vm.LowMemoryGiB, cfg.MemoryGiB)
	assert.Equal(t, MemoryProfileLowMemory, svc.MemoryProfile())

	_, err = svc.SetMemoryProfile(MemoryProfile("mega"))
	require.ErrorContains(t, err, "unsupported memory profile")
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
	assert.Equal(t, "http://127.0.0.1:30090/console/", gotConsole)
	assert.Equal(t, []string{gotWizard, gotConsole}, opened)

	logs, err := svc.GetLogs(t.Context(), 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"line 1", "line 2"}, logs)
	assert.Equal(t, defaultLogLines, driver.lastLines)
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
	_, err = svc.GetLogs(t.Context(), 50)
	require.Error(t, err)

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

func TestFrontendDistFS(t *testing.T) {
	t.Parallel()

	sub, err := frontendDistFS()
	require.NoError(t, err)
	require.NotNil(t, sub)
}
