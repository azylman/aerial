package main

import (
	"context"
	"errors"
	"testing"

	"github.com/azylman/aerial/apps/desktop/internal/vm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeRefresherDriver struct {
	fakeVMDriver
	refreshErr     error
	lastRefreshCfg vm.VMConfig
	refreshCalls   int
	refreshStarted chan struct{}
	refreshRelease chan struct{}
}

func (f *fakeRefresherDriver) RefreshRuntime(ctx context.Context, cfg vm.VMConfig) error {
	f.mu.Lock()
	f.refreshCalls++
	f.lastRefreshCfg = cfg
	started := f.refreshStarted
	release := f.refreshRelease
	err := f.refreshErr
	f.mu.Unlock()

	if started != nil {
		close(started)
	}
	if release != nil {
		<-release
	}
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	f.mu.Lock()
	f.status = vm.VMStatus{State: vm.VMStateRunning, CPUs: cfg.CPUs, MemoryGiB: cfg.MemoryGiB}
	f.mu.Unlock()
	return nil
}

func TestDesktopService_RepullVMImage_PreservesImagePathOnCancel(t *testing.T) {
	t.Parallel()

	fetcher := &blockingFetcher{started: make(chan struct{})}
	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:         &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}},
		Fetcher:        fetcher,
		ReleaseVersion: "v0.1.0",
		ImageDir:       t.TempDir(),
	})
	require.NoError(t, err)
	svc.mu.Lock()
	svc.vmCfg.ImagePath = "/tmp/existing-image.qcow2"
	svc.mu.Unlock()

	errCh := make(chan error, 1)
	go func() {
		errCh <- svc.RepullVMImage(t.Context())
	}()

	<-fetcher.started
	assert.True(t, svc.CancelOperation())
	require.ErrorIs(t, <-errCh, context.Canceled)
	assert.Equal(t, "/tmp/existing-image.qcow2", svc.currentVMConfig().ImagePath)
	assert.Nil(t, svc.Snapshot().Progress)
}

func TestDesktopService_RepullVMImage_InvokesRuntimeRefresher(t *testing.T) {
	t.Parallel()

	emitter := newRecordingEmitter()
	driver := &fakeRefresherDriver{
		fakeVMDriver: fakeVMDriver{status: vm.VMStatus{State: vm.VMStateStopped}},
	}
	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:         driver,
		Fetcher:        &fakeImageFetcher{path: "/tmp/new-runtime.qcow2"},
		Emitter:        emitter,
		ReleaseVersion: "v0.2.0",
		ImageDir:       t.TempDir(),
	})
	require.NoError(t, err)

	require.NoError(t, svc.RepullVMImage(t.Context()))
	assert.Equal(t, 1, driver.refreshCalls)
	assert.Equal(t, "/tmp/new-runtime.qcow2", driver.lastRefreshCfg.ImagePath)
	assert.Equal(t, "/tmp/new-runtime.qcow2", svc.currentVMConfig().ImagePath)
	assert.Equal(t, vm.VMStateRunning, svc.Snapshot().Status.State)
	assert.Empty(t, svc.Snapshot().ActiveOp)
	assert.Nil(t, svc.Snapshot().Progress)

	var sawRefreshing bool
	for _, ev := range emitter.Snapshot() {
		if ev.name == EventVMProgress {
			if p, ok := ev.data.(ProgressEvent); ok && p.Stage == "refreshing" && p.Indeterminate && p.Message == "Updating Aerial runtime..." {
				sawRefreshing = true
			}
		}
	}
	assert.True(t, sawRefreshing)
}

func TestDesktopService_RepullVMImage_RefreshErrorClearsProgress(t *testing.T) {
	t.Parallel()

	driver := &fakeRefresherDriver{
		fakeVMDriver: fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}},
		refreshErr:   errors.New("mountpoint check failed"),
	}
	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:         driver,
		Fetcher:        &fakeImageFetcher{path: "/tmp/new-runtime.qcow2"},
		ReleaseVersion: "v0.2.0",
		ImageDir:       t.TempDir(),
	})
	require.NoError(t, err)

	require.ErrorContains(t, svc.RepullVMImage(t.Context()), "refresh Aerial runtime")
	assert.Equal(t, 1, driver.refreshCalls)
	assert.Empty(t, svc.Snapshot().ActiveOp)
	assert.Nil(t, svc.Snapshot().Progress)
}

func TestDesktopService_RepullVMImage_CancelDisabledDuringRefresh(t *testing.T) {
	t.Parallel()

	driver := &fakeRefresherDriver{
		fakeVMDriver:   fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}},
		refreshStarted: make(chan struct{}),
		refreshRelease: make(chan struct{}),
	}
	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:         driver,
		Fetcher:        &fakeImageFetcher{path: "/tmp/new-runtime.qcow2"},
		ReleaseVersion: "v0.2.0",
		ImageDir:       t.TempDir(),
	})
	require.NoError(t, err)

	errCh := make(chan error, 1)
	go func() {
		errCh <- svc.RepullVMImage(t.Context())
	}()

	<-driver.refreshStarted
	snap := svc.Snapshot()
	require.NotNil(t, snap.Progress)
	assert.Equal(t, "refreshing", snap.Progress.Stage)
	assert.False(t, svc.CancelOperation())

	close(driver.refreshRelease)
	require.NoError(t, <-errCh)
	assert.Equal(t, vm.VMStateRunning, svc.Snapshot().Status.State)
	assert.Empty(t, svc.Snapshot().ActiveOp)
	assert.Nil(t, svc.Snapshot().Progress)
}
