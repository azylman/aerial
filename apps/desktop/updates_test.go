package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/azylman/aerial/apps/desktop/internal/installer"
	"github.com/azylman/aerial/apps/desktop/internal/vm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeUnifiedUpdateFetcher struct {
	desktopInfo installer.DesktopUpdateInfo
	desktopErr  error
	vmInfo      installer.VMUpdateInfo
	vmErr       error
	resolvedTag string
	resolveErr  error
	fetchPath   string
	fetchErr    error

	mu          sync.Mutex
	onFetch     func()
	fetchCalls  int
	lastVMCheck string
}

func (f *fakeUnifiedUpdateFetcher) Fetch(_ context.Context, _, _, _ string, _ installer.ProgressFunc) (string, error) {
	f.mu.Lock()
	f.fetchCalls++
	cb := f.onFetch
	f.mu.Unlock()
	if cb != nil {
		cb()
	}
	if f.fetchErr != nil {
		return "", f.fetchErr
	}
	if f.fetchPath != "" {
		return f.fetchPath, nil
	}
	return "/tmp/aerial-vm.qcow2", nil
}

func (f *fakeUnifiedUpdateFetcher) CheckDesktopUpdate(_ context.Context, _ string) (installer.DesktopUpdateInfo, error) {
	if f.desktopErr != nil {
		return installer.DesktopUpdateInfo{}, f.desktopErr
	}
	return f.desktopInfo, nil
}

func (f *fakeUnifiedUpdateFetcher) CheckVMUpdate(_ context.Context, currentVersion string) (installer.VMUpdateInfo, error) {
	f.mu.Lock()
	f.lastVMCheck = currentVersion
	f.mu.Unlock()
	if f.vmErr != nil {
		return installer.VMUpdateInfo{}, f.vmErr
	}
	info := f.vmInfo
	if info.CurrentVersion == "" {
		info.CurrentVersion = currentVersion
	}
	return info, nil
}

func (f *fakeUnifiedUpdateFetcher) ResolveLatestVMVersion(_ context.Context) (string, error) {
	if f.resolveErr != nil {
		return "", f.resolveErr
	}
	return f.resolvedTag, nil
}

func TestDesktopService_CheckAllUpdates(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		vmState        vm.VMState
		desktopInfo    installer.DesktopUpdateInfo
		vmInfo         installer.VMUpdateInfo
		installedVMVer string
		coreStatusCode int
		coreBody       string
		wantAnyCluster bool
		wantAnyUpdate  bool
		wantCoreAvail  bool
		wantCoreUpdate bool
	}{
		{
			name:           "all_up_to_date",
			vmState:        vm.VMStateRunning,
			installedVMVer: "vm/v0.2.0",
			desktopInfo:    installer.DesktopUpdateInfo{CurrentVersion: "desktop/v0.2.0", LatestVersion: "desktop/v0.2.0", UpdateAvailable: false},
			vmInfo:         installer.VMUpdateInfo{CurrentVersion: "vm/v0.2.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: false},
			coreStatusCode: http.StatusOK,
			coreBody:       `{"available":true,"pinned":true,"current_commit":"abc1234","latest_commit":"abc1234","update_available":false}`,
			wantAnyCluster: false,
			wantAnyUpdate:  false,
			wantCoreAvail:  true,
			wantCoreUpdate: false,
		},
		{
			name:           "desktop_only_update",
			vmState:        vm.VMStateRunning,
			installedVMVer: "vm/v0.2.0",
			desktopInfo:    installer.DesktopUpdateInfo{CurrentVersion: "desktop/v0.1.0", LatestVersion: "desktop/v0.2.0", UpdateAvailable: true},
			vmInfo:         installer.VMUpdateInfo{CurrentVersion: "vm/v0.2.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: false},
			coreStatusCode: http.StatusOK,
			coreBody:       `{"available":true,"pinned":true,"current_commit":"abc1234","latest_commit":"abc1234","update_available":false}`,
			wantAnyCluster: false,
			wantAnyUpdate:  true,
			wantCoreAvail:  true,
			wantCoreUpdate: false,
		},
		{
			name:           "runtime_only_update",
			vmState:        vm.VMStateRunning,
			installedVMVer: "vm/v0.1.0",
			desktopInfo:    installer.DesktopUpdateInfo{CurrentVersion: "desktop/v0.2.0", LatestVersion: "desktop/v0.2.0", UpdateAvailable: false},
			vmInfo:         installer.VMUpdateInfo{CurrentVersion: "vm/v0.1.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: true},
			coreStatusCode: http.StatusOK,
			coreBody:       `{"available":true,"pinned":true,"current_commit":"abc1234","latest_commit":"abc1234","update_available":false}`,
			wantAnyCluster: true,
			wantAnyUpdate:  true,
			wantCoreAvail:  true,
			wantCoreUpdate: false,
		},
		{
			name:           "core_only_update",
			vmState:        vm.VMStateRunning,
			installedVMVer: "vm/v0.2.0",
			desktopInfo:    installer.DesktopUpdateInfo{CurrentVersion: "desktop/v0.2.0", LatestVersion: "desktop/v0.2.0", UpdateAvailable: false},
			vmInfo:         installer.VMUpdateInfo{CurrentVersion: "vm/v0.2.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: false},
			coreStatusCode: http.StatusOK,
			coreBody:       `{"available":true,"pinned":true,"current_commit":"abc1234","latest_commit":"def5678","update_available":true,"changed_services":["eri","synapse"]}`,
			wantAnyCluster: true,
			wantAnyUpdate:  true,
			wantCoreAvail:  true,
			wantCoreUpdate: true,
		},
		{
			name:           "older_setup_wizard_404_degrades_gracefully",
			vmState:        vm.VMStateRunning,
			installedVMVer: "vm/v0.2.0",
			desktopInfo:    installer.DesktopUpdateInfo{CurrentVersion: "desktop/v0.2.0", LatestVersion: "desktop/v0.2.0", UpdateAvailable: false},
			vmInfo:         installer.VMUpdateInfo{CurrentVersion: "vm/v0.2.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: false},
			coreStatusCode: http.StatusNotFound,
			wantAnyCluster: false,
			wantAnyUpdate:  false,
			wantCoreAvail:  false,
			wantCoreUpdate: false,
		},
		{
			name:           "vm_stopped_degrades_core_gracefully",
			vmState:        vm.VMStateStopped,
			installedVMVer: "vm/v0.2.0",
			desktopInfo:    installer.DesktopUpdateInfo{CurrentVersion: "desktop/v0.2.0", LatestVersion: "desktop/v0.2.0", UpdateAvailable: false},
			vmInfo:         installer.VMUpdateInfo{CurrentVersion: "vm/v0.2.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: false},
			coreStatusCode: http.StatusOK,
			coreBody:       `{"available":true,"pinned":true,"update_available":true}`,
			wantAnyCluster: false,
			wantAnyUpdate:  false,
			wantCoreAvail:  false,
			wantCoreUpdate: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/updates/core-pin" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				if tc.coreStatusCode != http.StatusOK {
					w.WriteHeader(tc.coreStatusCode)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tc.coreBody))
			}))
			t.Cleanup(srv.Close)

			store := &fakePrefsStore{prefs: DesktopPrefs{InstalledVMVersion: tc.installedVMVer}}
			fetcher := &fakeUnifiedUpdateFetcher{
				desktopInfo: tc.desktopInfo,
				vmInfo:      tc.vmInfo,
			}
			svc, err := NewDesktopService(DesktopServiceConfig{
				Driver:         &fakeVMDriver{status: vm.VMStatus{State: tc.vmState}, wizardURL: srv.URL + "/?token=abc"},
				Fetcher:        fetcher,
				HTTPClient:     srv.Client(),
				PrefsStore:     store,
				DesktopVersion: tc.desktopInfo.CurrentVersion,
				ReleaseVersion: "latest",
			})
			require.NoError(t, err)

			got, err := svc.CheckAllUpdates(t.Context())
			require.NoError(t, err)
			assert.Equal(t, tc.wantAnyCluster, got.AnyCluster)
			assert.Equal(t, tc.wantAnyUpdate, got.AnyUpdate)
			assert.Equal(t, tc.wantCoreAvail, got.Core.Available)
			assert.Equal(t, tc.wantCoreUpdate, got.Core.UpdateAvailable)
			assert.Equal(t, tc.installedVMVer, fetcher.lastVMCheck)
		})
	}
}

func TestDesktopService_ApplyClusterUpdates_SequentialOrder(t *testing.T) {
	t.Parallel()

	var (
		mu             sync.Mutex
		order          []string
		gotSetupHeader string
		gotOrigin      string
		gotContentType string
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/updates/core-pin" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"available":true,"pinned":true,"current_commit":"aaa1111","latest_commit":"bbb2222","update_available":true,"changed_services":["eri"]}`))
			return
		}
		if r.Method == http.MethodPost {
			mu.Lock()
			order = append(order, "core")
			gotSetupHeader = r.Header.Get("X-Aerial-Setup")
			gotOrigin = r.Header.Get("Origin")
			gotContentType = r.Header.Get("Content-Type")
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(CorePinUpdateResult{
				Updated:         true,
				CurrentCommit:   "aaa1111",
				LatestCommit:    "bbb2222",
				ChangedServices: []string{"eri"},
				PR: &CorePinPRResult{
					Number:  42,
					HTMLURL: "https://github.com/example/aerial-config/pull/42",
					Branch:  "aerial/core-pin-bbb2222",
				},
			})
			return
		}
		w.WriteHeader(http.StatusMethodNotAllowed)
	}))
	t.Cleanup(srv.Close)

	store := &fakePrefsStore{prefs: DesktopPrefs{InstalledVMVersion: "vm/v0.1.0"}}
	fetcher := &fakeUnifiedUpdateFetcher{
		desktopInfo: installer.DesktopUpdateInfo{CurrentVersion: "desktop/v0.2.0", LatestVersion: "desktop/v0.2.0"},
		vmInfo:      installer.VMUpdateInfo{CurrentVersion: "vm/v0.1.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: true},
		resolvedTag: "vm/v0.2.0",
		onFetch: func() {
			mu.Lock()
			order = append(order, "runtime")
			mu.Unlock()
		},
	}

	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:         &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: srv.URL + "/?token=xyz"},
		Fetcher:        fetcher,
		HTTPClient:     srv.Client(),
		PrefsStore:     store,
		DesktopVersion: "desktop/v0.2.0",
		ReleaseVersion: "latest",
		ImageDir:       t.TempDir(),
	})
	require.NoError(t, err)

	res, err := svc.ApplyClusterUpdates(t.Context())
	require.NoError(t, err)
	assert.True(t, res.RuntimeUpdated)
	assert.True(t, res.CoreUpdated)
	assert.Equal(t, "bbb2222", res.Core.LatestCommit)
	require.NotNil(t, res.Core.PR)
	assert.Equal(t, 42, res.Core.PR.Number)
	assert.Equal(t, []string{"runtime", "core"}, order)
	assert.Equal(t, "1", gotSetupHeader)
	assert.Equal(t, srv.URL, gotOrigin)
	assert.Equal(t, "application/json", gotContentType)
	assert.Equal(t, "vm/v0.2.0", svc.VersionInfo().VMVersion)
	assert.Equal(t, "vm/v0.2.0", store.prefs.InstalledVMVersion)
}

func TestDesktopService_ApplyClusterUpdates_RuntimeFailureStopsBeforeCore(t *testing.T) {
	t.Parallel()

	corePostCalled := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/updates/core-pin" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"available":true,"pinned":true,"current_commit":"aaa1111","latest_commit":"bbb2222","update_available":true}`))
			return
		}
		corePostCalled = true
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	fetcher := &fakeUnifiedUpdateFetcher{
		desktopInfo: installer.DesktopUpdateInfo{CurrentVersion: "desktop/v0.2.0"},
		vmInfo:      installer.VMUpdateInfo{CurrentVersion: "vm/v0.1.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: true},
		fetchErr:    errors.New("download failed"),
	}

	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:         &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: srv.URL},
		Fetcher:        fetcher,
		HTTPClient:     srv.Client(),
		ReleaseVersion: "latest",
		ImageDir:       t.TempDir(),
	})
	require.NoError(t, err)

	res, err := svc.ApplyClusterUpdates(t.Context())
	require.ErrorContains(t, err, "apply VM runtime update")
	assert.False(t, res.RuntimeUpdated)
	assert.False(t, res.CoreUpdated)
	assert.False(t, corePostCalled)
}

func TestDesktopService_ApplyClusterUpdates_CoreFailureAfterRuntimeSuccess(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/updates/core-pin" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"available":true,"pinned":true,"current_commit":"aaa1111","latest_commit":"bbb2222","update_available":true}`))
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("github unavailable"))
	}))
	t.Cleanup(srv.Close)

	fetcher := &fakeUnifiedUpdateFetcher{
		desktopInfo: installer.DesktopUpdateInfo{CurrentVersion: "desktop/v0.2.0"},
		vmInfo:      installer.VMUpdateInfo{CurrentVersion: "vm/v0.1.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: true},
		resolvedTag: "vm/v0.2.0",
	}

	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:         &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: srv.URL},
		Fetcher:        fetcher,
		HTTPClient:     srv.Client(),
		ReleaseVersion: "latest",
		ImageDir:       t.TempDir(),
	})
	require.NoError(t, err)

	res, err := svc.ApplyClusterUpdates(t.Context())
	require.ErrorContains(t, err, "apply Aerial Core update")
	assert.True(t, res.RuntimeUpdated)
	assert.False(t, res.CoreUpdated)
}

func TestDesktopService_DesktopFeedFailureDegradesAndDoesNotBlockClusterUpdates(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/updates/core-pin" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`{"available":true,"pinned":true,"current_commit":"aaa1111","latest_commit":"bbb2222","update_available":true}`))
			return
		}
		_ = json.NewEncoder(w).Encode(CorePinUpdateResult{
			Updated:       true,
			CurrentCommit: "aaa1111",
			LatestCommit:  "bbb2222",
		})
	}))
	t.Cleanup(srv.Close)

	fetcher := &fakeUnifiedUpdateFetcher{
		desktopErr:  errors.New("github desktop feed 503"),
		vmInfo:      installer.VMUpdateInfo{CurrentVersion: "vm/v0.1.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: true},
		resolvedTag: "vm/v0.2.0",
	}

	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:         &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: srv.URL},
		Fetcher:        fetcher,
		HTTPClient:     srv.Client(),
		DesktopVersion: "desktop/v0.2.0",
		ReleaseVersion: "latest",
		ImageDir:       t.TempDir(),
	})
	require.NoError(t, err)

	status, err := svc.CheckAllUpdates(t.Context())
	require.NoError(t, err)
	assert.False(t, status.Desktop.UpdateAvailable)
	assert.Equal(t, "desktop/v0.2.0", status.Desktop.CurrentVersion)
	assert.True(t, status.Runtime.UpdateAvailable)
	assert.True(t, status.Core.UpdateAvailable)
	assert.True(t, status.AnyCluster)
	assert.True(t, status.AnyUpdate)

	res, err := svc.ApplyClusterUpdates(t.Context())
	require.NoError(t, err)
	assert.True(t, res.RuntimeUpdated)
	assert.True(t, res.CoreUpdated)
}
