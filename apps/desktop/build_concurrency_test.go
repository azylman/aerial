package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/azylman/aerial/apps/desktop/internal/vm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDesktopService_VMResourcesAndClamping(t *testing.T) {
	t.Parallel()

	// On an 8 GiB / 4-core host (max 6 GiB), Standard (16 GiB) clamps to custom (4 CPUs, 6 GiB).
	smallSvc, err := NewDesktopService(DesktopServiceConfig{
		Driver: &fakeVMDriver{},
		HostResourceDetector: func() vm.HostResources {
			return vm.HostResources{CPUs: 4, MemoryGiB: 8}
		},
	})
	require.NoError(t, err)
	snap := smallSvc.Snapshot()
	assert.Equal(t, ResourceProfileCustom, snap.Profile)
	assert.Equal(t, vm.VMResources{CPUs: 4, MemoryGiB: 6}, snap.VMResources)
	assert.Equal(t, 6, snap.ResourceLimits.MaxMemoryGiB)

	// SetResourceProfile rejects presets exceeding host limits.
	_, err = smallSvc.SetResourceProfile(ResourceProfileStandard)
	require.ErrorContains(t, err, "VM memory")

	// Disabled resource profile rejects both SetResourceProfile and SetVMResources.
	disabledSvc, err := NewDesktopService(DesktopServiceConfig{
		Driver:                 &fakeVMDriver{},
		DisableResourceProfile: true,
		HostResourceDetector: func() vm.HostResources {
			return vm.HostResources{CPUs: 8, MemoryGiB: 16}
		},
	})
	require.NoError(t, err)
	_, err = disabledSvc.SetResourceProfile(ResourceProfileCompact)
	require.ErrorContains(t, err, "not supported")
	_, err = disabledSvc.SetVMResources(4, 10)
	require.ErrorContains(t, err, "not supported")

	// Normal 16 GiB / 8-core host: default 16 GiB degrades to 14 GiB; custom sizing, preset matching, and SetPreferences preservation.
	store := &fakePrefsStore{}
	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:     &fakeVMDriver{},
		PrefsStore: store,
		HostResourceDetector: func() vm.HostResources {
			return vm.HostResources{CPUs: 8, MemoryGiB: 16}
		},
	})
	require.NoError(t, err)
	assert.Equal(t, ResourceProfileCustom, svc.ResourceProfile())
	assert.Equal(t, vm.VMResources{CPUs: 4, MemoryGiB: 14}, svc.Snapshot().VMResources)

	cfg, err := svc.SetVMResources(6, 12)
	require.NoError(t, err)
	assert.Equal(t, 6, cfg.CPUs)
	assert.Equal(t, 12, cfg.MemoryGiB)
	assert.Equal(t, ResourceProfileCustom, svc.ResourceProfile())
	assert.Equal(t, vm.VMResources{CPUs: 6, MemoryGiB: 12}, svc.Snapshot().VMResources)

	// Out-of-range values are rejected.
	_, err = svc.SetVMResources(9, 12)
	require.ErrorContains(t, err, "VM CPUs")
	_, err = svc.SetVMResources(6, 15)
	require.ErrorContains(t, err, "VM memory")

	// SetPreferences unconditionally preserves ResourceProfile, VMCPUs, and VMMemoryGiB.
	saved, err := svc.SetPreferences(DesktopPrefs{
		LaunchAtLogin:   true,
		AutoStartVM:     true,
		ResourceProfile: ResourceProfileCompact,
		VMCPUs:          2,
		VMMemoryGiB:     8,
	})
	require.NoError(t, err)
	assert.Equal(t, ResourceProfileCustom, saved.ResourceProfile)
	assert.Equal(t, 6, saved.VMCPUs)
	assert.Equal(t, 12, saved.VMMemoryGiB)

	// Matching a preset via SetVMResources selects that preset.
	_, err = svc.SetVMResources(vm.CompactCPUs, vm.CompactMemoryGiB)
	require.NoError(t, err)
	assert.Equal(t, ResourceProfileCompact, svc.ResourceProfile())
}

func TestDesktopService_BuildConcurrency(t *testing.T) {
	t.Parallel()

	var (
		gotMethod      string
		gotSetupHeader string
		gotOrigin      string
		concurrencyHit int
		statusCode     = http.StatusOK
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/status":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"mode":"day2"}`))
		case "/api/settings/build-concurrency":
			concurrencyHit++
			gotMethod = r.Method
			gotSetupHeader = r.Header.Get("X-Aerial-Setup")
			gotOrigin = r.Header.Get("Origin")
			if statusCode != http.StatusOK {
				w.WriteHeader(statusCode)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodPut {
				_, _ = w.Write([]byte(`{"max_active_chunks":4,"configured":true,"min":1,"max":6,"bootstrap_default":1}`))
				return
			}
			_, _ = w.Write([]byte(`{"max_active_chunks":2,"configured":true,"min":1,"max":6,"bootstrap_default":1}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	driver := &fakeVMDriver{
		status:    vm.VMStatus{State: vm.VMStateStopped},
		wizardURL: srv.URL + "/?token=abc",
	}
	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:     driver,
		HTTPClient: srv.Client(),
	})
	require.NoError(t, err)

	// Stopped VM degrades to Available: false without hitting HTTP.
	got, err := svc.GetBuildConcurrency(t.Context())
	require.NoError(t, err)
	assert.False(t, got.Available)
	assert.Equal(t, 0, concurrencyHit)

	// Running VM: Status() must NOT poll /api/settings/build-concurrency.
	driver.status = vm.VMStatus{State: vm.VMStateRunning}
	_, err = svc.Status(t.Context())
	require.NoError(t, err)
	assert.Equal(t, 0, concurrencyHit)

	// On-demand GET succeeds.
	got, err = svc.GetBuildConcurrency(t.Context())
	require.NoError(t, err)
	assert.True(t, got.Available)
	assert.Equal(t, 2, got.MaxActiveChunks)
	assert.Equal(t, http.MethodGet, gotMethod)

	// PUT validates range and sends X-Aerial-Setup + matching Origin.
	_, err = svc.SetBuildConcurrency(t.Context(), 0)
	require.ErrorContains(t, err, "max_active_chunks")
	_, err = svc.SetBuildConcurrency(t.Context(), 7)
	require.ErrorContains(t, err, "max_active_chunks")

	updated, err := svc.SetBuildConcurrency(t.Context(), 4)
	require.NoError(t, err)
	assert.True(t, updated.Available)
	assert.Equal(t, 4, updated.MaxActiveChunks)
	assert.Equal(t, http.MethodPut, gotMethod)
	assert.Equal(t, "1", gotSetupHeader)
	assert.Equal(t, srv.URL, gotOrigin)

	// 404/502 degrades gracefully to Available: false.
	statusCode = http.StatusNotFound
	got, err = svc.GetBuildConcurrency(t.Context())
	require.NoError(t, err)
	assert.False(t, got.Available)

	statusCode = http.StatusBadGateway
	got, err = svc.GetBuildConcurrency(t.Context())
	require.NoError(t, err)
	assert.False(t, got.Available)
}
