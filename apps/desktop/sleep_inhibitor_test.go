package main

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"github.com/azylman/aerial/apps/desktop/internal/vm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeSleepProcess struct {
	mu       sync.Mutex
	release  chan struct{}
	stopErr  error
	stopped  bool
	waited   bool
	released bool
}

func newFakeSleepProcess(stopErr error) *fakeSleepProcess {
	return &fakeSleepProcess{
		release: make(chan struct{}),
		stopErr: stopErr,
	}
}

func (p *fakeSleepProcess) Wait() error {
	<-p.release
	p.mu.Lock()
	p.waited = true
	p.mu.Unlock()
	return nil
}

func (p *fakeSleepProcess) Stop() error {
	p.mu.Lock()
	p.stopped = true
	err := p.stopErr
	p.mu.Unlock()
	p.finish()
	return err
}

func (p *fakeSleepProcess) finish() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.released {
		p.released = true
		close(p.release)
	}
}

func TestCaffeinateInhibitor_LifecycleAndIdempotency(t *testing.T) {
	t.Parallel()

	var (
		mu       sync.Mutex
		starts   int
		lastCmd  string
		lastArgs []string
		procs    []*fakeSleepProcess
	)
	inh := newCaffeinateInhibitorWithStarter(4242, func(name string, args ...string) (sleepProcess, error) {
		mu.Lock()
		defer mu.Unlock()
		starts++
		lastCmd = name
		lastArgs = append([]string(nil), args...)
		p := newFakeSleepProcess(nil)
		procs = append(procs, p)
		return p, nil
	})

	// Disabling before ever starting is a no-op.
	require.NoError(t, inh.SetActive(false))
	assert.Equal(t, 0, starts)

	// Activating spawns `caffeinate -s -w 4242`.
	require.NoError(t, inh.SetActive(true))
	assert.Equal(t, 1, starts)
	assert.Equal(t, "caffeinate", lastCmd)
	assert.Equal(t, []string{"-s", "-w", "4242"}, lastArgs)

	// Repeated SetActive(true) while running is idempotent.
	require.NoError(t, inh.SetActive(true))
	assert.Equal(t, 1, starts)

	// Simulate child exiting unexpectedly; next SetActive(true) restarts it.
	procs[0].finish()
	require.Eventually(t, func() bool {
		procs[0].mu.Lock()
		defer procs[0].mu.Unlock()
		return procs[0].waited
	}, 5e8, 5e6)

	require.NoError(t, inh.SetActive(true))
	assert.Equal(t, 2, starts)

	// Deactivating stops and waits on the active child.
	require.NoError(t, inh.SetActive(false))
	procs[1].mu.Lock()
	assert.True(t, procs[1].stopped)
	assert.True(t, procs[1].waited)
	procs[1].mu.Unlock()

	// Closing after stop is a clean no-op and rejects subsequent activation.
	require.NoError(t, inh.Close())
	require.NoError(t, inh.SetActive(false))
	require.ErrorContains(t, inh.SetActive(true), "sleep inhibitor is closed")
}

func TestCaffeinateInhibitor_CloseStopsActiveAndPropagatesErrors(t *testing.T) {
	t.Parallel()

	startErr := errors.New("spawn failed")
	failingInh := newCaffeinateInhibitorWithStarter(100, func(string, ...string) (sleepProcess, error) {
		return nil, startErr
	})
	require.ErrorIs(t, failingInh.SetActive(true), startErr)

	stopErr := errors.New("signal failed")
	var proc *fakeSleepProcess
	inh := newCaffeinateInhibitorWithStarter(100, func(string, ...string) (sleepProcess, error) {
		proc = newFakeSleepProcess(stopErr)
		return proc, nil
	})
	require.NoError(t, inh.SetActive(true))
	require.ErrorIs(t, inh.Close(), stopErr)
	require.NotNil(t, proc)
	proc.mu.Lock()
	assert.True(t, proc.stopped)
	assert.True(t, proc.waited)
	proc.mu.Unlock()
}

func TestParseHasInternalBattery(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		output string
		want   bool
	}{
		{
			name:   "macbook with battery installed",
			output: "+-o AppleSmartBattery  <class AppleSmartBattery>\n  {\n    \"BatteryInstalled\" = Yes\n  }\n",
			want:   true,
		},
		{
			name:   "desktop mac without battery controller",
			output: "",
			want:   false,
		},
		{
			name:   "battery installed explicitly no",
			output: "  \"BatteryInstalled\" = No\n",
			want:   false,
		},
		{
			name:   "lowercase yes",
			output: "  \"BatteryInstalled\" = yes\n",
			want:   true,
		},
		{
			name:   "unrelated ioreg output",
			output: "+-o Root  <class IORegistryEntry>\n  \"ExternalConnected\" = Yes\n",
			want:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, parseHasInternalBattery(tc.output))
			assert.Equal(t, !tc.want, defaultKeepAwakeOnPower(parseHasInternalBattery(tc.output)))
		})
	}
}

type fakeSleepInhibitor struct {
	mu      sync.Mutex
	active  bool
	closed  bool
	history []bool
	err     error
}

func (f *fakeSleepInhibitor) SetActive(active bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.active = active
	f.history = append(f.history, active)
	return nil
}

func (f *fakeSleepInhibitor) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.active = false
	f.closed = true
	return f.err
}

func (f *fakeSleepInhibitor) isActive() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.active
}

func (f *fakeSleepInhibitor) isClosed() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.closed
}

func TestDesktopService_KeepAwakeDefaultsAndPersistence(t *testing.T) {
	t.Parallel()

	t.Run("seeds true on desktop Mac and reports SupportsKeepAwake", func(t *testing.T) {
		t.Parallel()
		inh := &fakeSleepInhibitor{}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:                  &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateStopped}},
			PrefsStore:              NewFilePrefsStore(filepath.Join(t.TempDir(), "prefs.json")),
			SleepInhibitor:          inh,
			DefaultKeepAwakeOnPower: func() bool { return true },
		})
		require.NoError(t, err)

		prefs := svc.GetPreferences()
		require.NotNil(t, prefs.KeepAwakeOnPower)
		assert.True(t, *prefs.KeepAwakeOnPower)
		assert.True(t, svc.Snapshot().SupportsKeepAwake)
	})

	t.Run("seeds false on MacBook", func(t *testing.T) {
		t.Parallel()
		inh := &fakeSleepInhibitor{}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:                  &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateStopped}},
			PrefsStore:              NewFilePrefsStore(filepath.Join(t.TempDir(), "prefs.json")),
			SleepInhibitor:          inh,
			DefaultKeepAwakeOnPower: func() bool { return false },
		})
		require.NoError(t, err)

		prefs := svc.GetPreferences()
		require.NotNil(t, prefs.KeepAwakeOnPower)
		assert.False(t, *prefs.KeepAwakeOnPower)
		assert.True(t, svc.Snapshot().SupportsKeepAwake)
	})

	t.Run("preserves explicit saved false over desktop Mac default", func(t *testing.T) {
		t.Parallel()
		store := NewFilePrefsStore(filepath.Join(t.TempDir(), "prefs.json"))
		require.NoError(t, store.Save(DesktopPrefs{KeepAwakeOnPower: boolPtr(false)}))

		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:                  &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateStopped}},
			PrefsStore:              store,
			SleepInhibitor:          &fakeSleepInhibitor{},
			DefaultKeepAwakeOnPower: func() bool { return true },
		})
		require.NoError(t, err)

		prefs := svc.GetPreferences()
		require.NotNil(t, prefs.KeepAwakeOnPower)
		assert.False(t, *prefs.KeepAwakeOnPower)
	})

	t.Run("reports SupportsKeepAwake false without SleepInhibitor", func(t *testing.T) {
		t.Parallel()
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:                  &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateStopped}},
			DefaultKeepAwakeOnPower: func() bool { return true },
		})
		require.NoError(t, err)

		prefs := svc.GetPreferences()
		require.NotNil(t, prefs.KeepAwakeOnPower)
		assert.False(t, *prefs.KeepAwakeOnPower)
		assert.False(t, svc.Snapshot().SupportsKeepAwake)
	})
}

func TestDesktopService_SleepInhibitorReconciliation(t *testing.T) {
	t.Parallel()

	driver := &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}}
	inh := &fakeSleepInhibitor{}
	store := NewFilePrefsStore(filepath.Join(t.TempDir(), "prefs.json"))

	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:                  driver,
		PrefsStore:              store,
		SleepInhibitor:          inh,
		DefaultKeepAwakeOnPower: func() bool { return true },
	})
	require.NoError(t, err)

	// Running VM + enabled pref activates inhibitor.
	_, err = svc.Status(t.Context())
	require.NoError(t, err)
	assert.True(t, inh.isActive())

	// SetPreferences with nil KeepAwakeOnPower preserves current value and keeps active.
	updated, err := svc.SetPreferences(DesktopPrefs{AutoStartVM: true})
	require.NoError(t, err)
	require.NotNil(t, updated.KeepAwakeOnPower)
	assert.True(t, *updated.KeepAwakeOnPower)
	assert.True(t, inh.isActive())

	// Disabling KeepAwakeOnPower immediately deactivates inhibitor.
	_, err = svc.SetPreferences(DesktopPrefs{AutoStartVM: true, KeepAwakeOnPower: boolPtr(false)})
	require.NoError(t, err)
	assert.False(t, inh.isActive())

	// Re-enabling immediately reactivates while VM is running.
	_, err = svc.SetPreferences(DesktopPrefs{AutoStartVM: true, KeepAwakeOnPower: boolPtr(true)})
	require.NoError(t, err)
	assert.True(t, inh.isActive())

	// Starting state keeps inhibitor active.
	driver.mu.Lock()
	driver.status = vm.VMStatus{State: vm.VMStateStarting}
	driver.mu.Unlock()
	_, err = svc.Status(t.Context())
	require.NoError(t, err)
	assert.True(t, inh.isActive())

	// Stopped state deactivates inhibitor.
	driver.mu.Lock()
	driver.status = vm.VMStatus{State: vm.VMStateStopped}
	driver.mu.Unlock()
	_, err = svc.Status(t.Context())
	require.NoError(t, err)
	assert.False(t, inh.isActive())

	// Running again -> StopPolling releases inhibitor -> Close closes inhibitor.
	driver.mu.Lock()
	driver.status = vm.VMStatus{State: vm.VMStateRunning}
	driver.mu.Unlock()
	_, err = svc.Status(t.Context())
	require.NoError(t, err)
	assert.True(t, inh.isActive())

	svc.StopPolling()
	assert.False(t, inh.isActive())

	require.NoError(t, svc.Close())
	assert.True(t, inh.isClosed())
}
