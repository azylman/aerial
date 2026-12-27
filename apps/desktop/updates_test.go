package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
		name                   string
		vmState                vm.VMState
		desktopInfo            installer.DesktopUpdateInfo
		vmInfo                 installer.VMUpdateInfo
		installedVMVer         string
		coreStatusCode         int
		coreBody               string
		wantAnyCluster         bool
		wantAnyUpdate          bool
		wantCoreAvail          bool
		wantCoreLegacy         bool
		wantCoreUpdate         bool
		wantNextCommit         string
		wantPendingCheckpoints int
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
			name:                   "core_only_update",
			vmState:                vm.VMStateRunning,
			installedVMVer:         "vm/v0.2.0",
			desktopInfo:            installer.DesktopUpdateInfo{CurrentVersion: "desktop/v0.2.0", LatestVersion: "desktop/v0.2.0", UpdateAvailable: false},
			vmInfo:                 installer.VMUpdateInfo{CurrentVersion: "vm/v0.2.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: false},
			coreStatusCode:         http.StatusOK,
			coreBody:               `{"available":true,"pinned":true,"current_commit":"abc1234","latest_commit":"def5678","update_available":true,"changed_services":["eri","synapse"]}`,
			wantAnyCluster:         true,
			wantAnyUpdate:          true,
			wantCoreAvail:          true,
			wantCoreUpdate:         true,
			wantNextCommit:         "",
			wantPendingCheckpoints: 0,
		},
		{
			name:                   "core_checkpoint_update",
			vmState:                vm.VMStateRunning,
			installedVMVer:         "vm/v0.2.0",
			desktopInfo:            installer.DesktopUpdateInfo{CurrentVersion: "desktop/v0.2.0", LatestVersion: "desktop/v0.2.0", UpdateAvailable: false},
			vmInfo:                 installer.VMUpdateInfo{CurrentVersion: "vm/v0.2.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: false},
			coreStatusCode:         http.StatusOK,
			coreBody:               `{"available":true,"pinned":true,"current_commit":"abc1234","latest_commit":"def5678","next_commit":"chk9876543210","pending_checkpoints":2,"update_available":true,"changed_services":["eri"]}`,
			wantAnyCluster:         true,
			wantAnyUpdate:          true,
			wantCoreAvail:          true,
			wantCoreUpdate:         true,
			wantNextCommit:         "chk9876543210",
			wantPendingCheckpoints: 2,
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
			wantCoreLegacy: true,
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
			wantCoreLegacy: false,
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
			assert.Equal(t, tc.wantCoreLegacy, got.Core.LegacyWizard)
			assert.Equal(t, tc.wantCoreUpdate, got.Core.HasUpdate)
			assert.Equal(t, tc.wantNextCommit, got.Core.NextCommit)
			assert.Equal(t, tc.wantPendingCheckpoints, got.Core.PendingCheckpoints)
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
				Updated:            true,
				CurrentCommit:      "aaa1111",
				LatestCommit:       "bbb2222",
				NextCommit:         "ccc3333444455",
				PendingCheckpoints: 2,
				ChangedServices:    []string{"eri"},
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
	assert.Equal(t, "ccc3333444455", res.Core.NextCommit)
	assert.Equal(t, 2, res.Core.PendingCheckpoints)
	require.NotNil(t, res.Core.PR)
	assert.Equal(t, 42, res.Core.PR.Number)
	assert.Equal(t, []string{"runtime", "core"}, order)
	assert.Equal(t, "1", gotSetupHeader)
	assert.Equal(t, srv.URL, gotOrigin)
	assert.Equal(t, "application/json", gotContentType)
	assert.Equal(t, "vm/v0.2.0", svc.VersionInfo().VMVersion)
	assert.Equal(t, "vm/v0.2.0", store.prefs.InstalledVMVersion)
	logs := svc.snapshotActivityLogs()
	require.NotEmpty(t, logs)
	assert.Contains(t, logs[len(logs)-1], "Applied Aerial Core migration checkpoint ccc3333 (2 steps remaining; run Update again after rollout finishes)")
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
	assert.True(t, status.Core.HasUpdate)
	assert.True(t, status.AnyCluster)
	assert.True(t, status.AnyUpdate)

	res, err := svc.ApplyClusterUpdates(t.Context())
	require.NoError(t, err)
	assert.True(t, res.RuntimeUpdated)
	assert.True(t, res.CoreUpdated)
}

type fakeLegacyBootstrapDriver struct {
	*fakeVMDriver
	bootstrapErr error
	resumeErr    error
	onBootstrap  func()
	onResume     func()
}

func (f *fakeLegacyBootstrapDriver) BootstrapLegacySetupWizard(_ context.Context) error {
	if f.onBootstrap != nil {
		f.onBootstrap()
	}
	return f.bootstrapErr
}

func (f *fakeLegacyBootstrapDriver) ResumeCoreReconciliation(_ context.Context) error {
	if f.onResume != nil {
		f.onResume()
	}
	return f.resumeErr
}

func (f *fakeLegacyBootstrapDriver) RefreshRuntime(_ context.Context, _ vm.VMConfig) error {
	f.mu.Lock()
	f.status.State = vm.VMStateRunning
	f.mu.Unlock()
	return nil
}

func TestDesktopService_ApplyClusterUpdates_LegacyWizardBootstraps(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name               string
		initialVMState     vm.VMState
		runtimeUpdateAvail bool
		hasBootstrapper    bool
		bootstrapErr       error
		wantOrder          []string
		wantRuntimeUpdated bool
		wantCoreUpdated    bool
		wantErrText        string
	}{
		{
			name:               "running_with_runtime_update_bootstraps_after_runtime",
			initialVMState:     vm.VMStateRunning,
			runtimeUpdateAvail: true,
			hasBootstrapper:    true,
			wantOrder:          []string{"runtime", "bootstrap", "core", "resume"},
			wantRuntimeUpdated: true,
			wantCoreUpdated:    true,
		},
		{
			name:               "running_without_runtime_update_bootstraps_and_applies_core",
			initialVMState:     vm.VMStateRunning,
			runtimeUpdateAvail: false,
			hasBootstrapper:    true,
			wantOrder:          []string{"bootstrap", "core", "resume"},
			wantRuntimeUpdated: false,
			wantCoreUpdated:    true,
		},
		{
			name:               "stopped_initially_rechecks_after_runtime_and_bootstraps",
			initialVMState:     vm.VMStateStopped,
			runtimeUpdateAvail: true,
			hasBootstrapper:    true,
			wantOrder:          []string{"runtime", "bootstrap", "core", "resume"},
			wantRuntimeUpdated: true,
			wantCoreUpdated:    true,
		},
		{
			name:               "bootstrap_failure_returns_error",
			initialVMState:     vm.VMStateRunning,
			runtimeUpdateAvail: false,
			hasBootstrapper:    true,
			bootstrapErr:       errors.New("kubectl failed"),
			wantOrder:          []string{"bootstrap", "resume"},
			wantErrText:        "bootstrap legacy setup-wizard",
		},
		{
			name:               "driver_without_bootstrapper_skips_core_cleanly",
			initialVMState:     vm.VMStateRunning,
			runtimeUpdateAvail: false,
			hasBootstrapper:    false,
			wantOrder:          nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var (
				mu           sync.Mutex
				bootstrapped bool
				order        []string
			)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/updates/core-pin" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				mu.Lock()
				ready := bootstrapped
				mu.Unlock()
				switch r.Method {
				case http.MethodGet:
					if !ready {
						w.WriteHeader(http.StatusNotFound)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = w.Write([]byte(`{"available":true,"pinned":true,"current_commit":"aaa1111","latest_commit":"bbb2222","update_available":true}`))
				case http.MethodPost:
					mu.Lock()
					order = append(order, "core")
					mu.Unlock()
					w.Header().Set("Content-Type", "application/json")
					_ = json.NewEncoder(w).Encode(CorePinUpdateResult{
						Updated:       true,
						CurrentCommit: "aaa1111",
						LatestCommit:  "bbb2222",
					})
				default:
					w.WriteHeader(http.StatusMethodNotAllowed)
				}
			}))
			t.Cleanup(srv.Close)

			baseDriver := &fakeVMDriver{status: vm.VMStatus{State: tc.initialVMState}, wizardURL: srv.URL + "/?token=xyz"}
			var drv vm.VMDriver = baseDriver
			if tc.hasBootstrapper {
				drv = &fakeLegacyBootstrapDriver{
					fakeVMDriver: baseDriver,
					bootstrapErr: tc.bootstrapErr,
					onBootstrap: func() {
						mu.Lock()
						order = append(order, "bootstrap")
						if tc.bootstrapErr == nil {
							bootstrapped = true
						}
						mu.Unlock()
					},
					onResume: func() {
						mu.Lock()
						order = append(order, "resume")
						mu.Unlock()
					},
				}
			}

			fetcher := &fakeUnifiedUpdateFetcher{
				desktopInfo: installer.DesktopUpdateInfo{CurrentVersion: "desktop/v0.2.0"},
				vmInfo:      installer.VMUpdateInfo{CurrentVersion: "vm/v0.1.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: tc.runtimeUpdateAvail},
				resolvedTag: "vm/v0.2.0",
				onFetch: func() {
					mu.Lock()
					order = append(order, "runtime")
					mu.Unlock()
				},
			}

			svc, err := NewDesktopService(DesktopServiceConfig{
				Driver:         drv,
				Fetcher:        fetcher,
				HTTPClient:     srv.Client(),
				DesktopVersion: "desktop/v0.2.0",
				ReleaseVersion: "latest",
				ImageDir:       t.TempDir(),
			})
			require.NoError(t, err)

			res, err := svc.ApplyClusterUpdates(t.Context())
			if tc.wantErrText != "" {
				require.ErrorContains(t, err, tc.wantErrText)
				assert.Equal(t, tc.wantOrder, order)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantRuntimeUpdated, res.RuntimeUpdated)
			assert.Equal(t, tc.wantCoreUpdated, res.CoreUpdated)
			assert.Equal(t, tc.wantOrder, order)
		})
	}
}

func TestDesktopService_ApplyClusterUpdates_LegacyResumesOnCorePostFailure(t *testing.T) {
	t.Parallel()

	var (
		mu           sync.Mutex
		bootstrapped bool
		order        []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ready := bootstrapped
		mu.Unlock()
		switch r.Method {
		case http.MethodGet:
			if !ready {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"available":true,"pinned":true,"current_commit":"aaa1111","latest_commit":"bbb2222","update_available":true}`))
		case http.MethodPost:
			mu.Lock()
			order = append(order, "core")
			mu.Unlock()
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("boom"))
		}
	}))
	t.Cleanup(srv.Close)

	baseDriver := &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: srv.URL + "/?token=xyz"}
	drv := &fakeLegacyBootstrapDriver{
		fakeVMDriver: baseDriver,
		onBootstrap: func() {
			mu.Lock()
			order = append(order, "bootstrap")
			bootstrapped = true
			mu.Unlock()
		},
		onResume: func() {
			mu.Lock()
			order = append(order, "resume")
			mu.Unlock()
		},
	}
	fetcher := &fakeUnifiedUpdateFetcher{
		desktopInfo: installer.DesktopUpdateInfo{CurrentVersion: "desktop/v0.2.0"},
		vmInfo:      installer.VMUpdateInfo{CurrentVersion: "vm/v0.1.0", LatestVersion: "vm/v0.1.0", UpdateAvailable: false},
	}

	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:         drv,
		Fetcher:        fetcher,
		HTTPClient:     srv.Client(),
		DesktopVersion: "desktop/v0.2.0",
		ReleaseVersion: "latest",
		ImageDir:       t.TempDir(),
	})
	require.NoError(t, err)

	_, err = svc.ApplyClusterUpdates(t.Context())
	require.ErrorContains(t, err, "apply Aerial Core update")
	assert.Equal(t, []string{"bootstrap", "core", "resume"}, order)
}

func TestDesktopService_ApplyClusterUpdates_DistinguishesResumeReadError(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		resumeErr   error
		wantContain string
		wantOmit    string
	}{
		{
			name:        "read_error_omits_manual_command",
			resumeErr:   errors.Join(vm.ErrCoreSuspendStateRead, errors.New("api unreachable")),
			wantContain: "Warning: could not check Flux aerial-core/aerial-config suspension state",
			wantOmit:    vm.ManualResumeCoreCmd,
		},
		{
			name:        "patch_error_includes_manual_command",
			resumeErr:   errors.New("patch denied"),
			wantContain: vm.ManualResumeCoreCmd,
			wantOmit:    "could not check",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var resumeCalls int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"available":true,"pinned":true,"current_commit":"bbb2222","latest_commit":"bbb2222","update_available":false}`))
			}))
			t.Cleanup(srv.Close)

			baseDriver := &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: srv.URL + "/?token=xyz"}
			drv := &fakeLegacyBootstrapDriver{
				fakeVMDriver: baseDriver,
				resumeErr:    tc.resumeErr,
				onResume: func() {
					resumeCalls++
				},
			}
			fetcher := &fakeUnifiedUpdateFetcher{
				desktopInfo: installer.DesktopUpdateInfo{CurrentVersion: "desktop/v0.2.0"},
				vmInfo:      installer.VMUpdateInfo{CurrentVersion: "vm/v0.1.0", LatestVersion: "vm/v0.1.0", UpdateAvailable: false},
			}

			svc, err := NewDesktopService(DesktopServiceConfig{
				Driver:         drv,
				Fetcher:        fetcher,
				HTTPClient:     srv.Client(),
				DesktopVersion: "desktop/v0.2.0",
				ReleaseVersion: "latest",
				ImageDir:       t.TempDir(),
			})
			require.NoError(t, err)

			_, err = svc.ApplyClusterUpdates(t.Context())
			require.NoError(t, err)
			assert.Equal(t, 3, resumeCalls)
			logs := strings.Join(svc.snapshotActivityLogs(), "\n")
			assert.Contains(t, logs, tc.wantContain)
			assert.NotContains(t, logs, tc.wantOmit)
		})
	}
}

func TestDesktopService_GetCorePinUpdateStatus_Errors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		statusCode int
		body       string
		wizardErr  error
	}{
		{name: "server_500", statusCode: http.StatusInternalServerError, body: "boom"},
		{name: "invalid_json", statusCode: http.StatusOK, body: "{bad"},
		{name: "wizard_url_error", statusCode: http.StatusOK, wizardErr: errors.New("no url")},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)

			svc, err := NewDesktopService(DesktopServiceConfig{
				Driver:     &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: srv.URL, wizardErr: tc.wizardErr},
				HTTPClient: srv.Client(),
			})
			require.NoError(t, err)

			got := svc.getCorePinUpdateStatus(t.Context())
			assert.False(t, got.Available)
			assert.False(t, got.LegacyWizard)
			assert.False(t, got.HasUpdate)
		})
	}
}

type fakeSelfUpdater struct {
	mu          sync.Mutex
	order       []string
	stageDir    string
	signErr     error
	spawnErr    error
	spawnedArgs installer.MacUpdaterArgs
	createStage bool
}

func (f *fakeSelfUpdater) FetchArchive(_ context.Context, _, _, destDir string, progress installer.ProgressFunc) (string, error) {
	f.mu.Lock()
	f.order = append(f.order, "fetch")
	f.mu.Unlock()
	if progress != nil {
		progress(50, 100)
	}
	path := filepath.Join(destDir, "Aerial-macos-arm64.tar.gz")
	if err := os.WriteFile(path, []byte("archive"), 0o600); err != nil {
		return "", err
	}
	return path, nil
}

func (f *fakeSelfUpdater) StageBundle(_ context.Context, _, parentDir string) (string, string, error) {
	f.mu.Lock()
	f.order = append(f.order, "stage")
	f.mu.Unlock()
	stageDir := f.stageDir
	if stageDir == "" && f.createStage {
		dir, err := os.MkdirTemp(parentDir, ".aerial-update-*")
		if err != nil {
			return "", "", err
		}
		stageDir = dir
		f.mu.Lock()
		f.stageDir = dir
		f.mu.Unlock()
	}
	var stagedApp string
	if stageDir != "" {
		stagedApp = filepath.Join(stageDir, "Aerial.app")
	}
	return stageDir, stagedApp, nil
}

func (f *fakeSelfUpdater) SignBundle(_ context.Context, _ string) error {
	f.mu.Lock()
	f.order = append(f.order, "sign")
	f.mu.Unlock()
	return f.signErr
}

func (f *fakeSelfUpdater) SpawnUpdater(args installer.MacUpdaterArgs) error {
	f.mu.Lock()
	f.order = append(f.order, "spawn")
	f.spawnedArgs = args
	f.mu.Unlock()
	return f.spawnErr
}

type recordingEventEmitter struct {
	mu     sync.Mutex
	events []ProgressEvent
}

func (r *recordingEventEmitter) Emit(event string, data any) {
	if event != EventVMProgress {
		return
	}
	if ev, ok := data.(ProgressEvent); ok {
		r.mu.Lock()
		r.events = append(r.events, ev)
		r.mu.Unlock()
	}
}

func TestDesktopService_UpdateDesktopApp_HappyPathAndClearsPriorError(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	appDir := filepath.Join(root, "Aerial.app")
	errFile := filepath.Join(root, "self-update-error.txt")
	logDir := filepath.Join(root, "logs")
	require.NoError(t, os.MkdirAll(appDir, 0o755))
	require.NoError(t, os.WriteFile(errFile, []byte("  previous rollback error  \n"), 0o600))

	updater := &fakeSelfUpdater{createStage: true}
	emitter := &recordingEventEmitter{}
	fetcher := &fakeUnifiedUpdateFetcher{
		desktopInfo: installer.DesktopUpdateInfo{
			CurrentVersion:  "desktop/v0.1.0",
			LatestVersion:   "desktop/v0.2.0",
			UpdateAvailable: true,
		},
	}

	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:              &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}},
		Fetcher:             fetcher,
		Emitter:             emitter,
		SelfUpdater:         updater,
		AppBundlePath:       appDir,
		SelfUpdateErrorPath: errFile,
		LogDir:              logDir,
		DesktopVersion:      "desktop/v0.1.0",
	})
	require.NoError(t, err)

	snap := svc.Snapshot()
	assert.True(t, snap.SupportsSelfUpdate)
	assert.Equal(t, "previous rollback error", snap.LastSelfUpdateError)

	forceQuitCalled := false
	var (
		leftoverDownloadDirs []string
		globErr              error
	)
	svc.SetForceQuitter(func() {
		forceQuitCalled = true
		leftoverDownloadDirs, globErr = filepath.Glob(filepath.Join(root, ".aerial-download-*"))
	})

	relaunching, err := svc.UpdateDesktopApp(t.Context())
	require.NoError(t, err)
	assert.True(t, relaunching)
	assert.True(t, forceQuitCalled)
	require.NoError(t, globErr)
	assert.Empty(t, leftoverDownloadDirs)
	assert.Equal(t, []string{"fetch", "stage", "sign", "spawn"}, updater.order)
	logs := svc.snapshotActivityLogs()
	var seenUpdateLog bool
	for _, line := range logs {
		assert.NotContains(t, line, "Downloading image:")
		if strings.Contains(line, "Downloading update: 50%") {
			seenUpdateLog = true
		}
	}
	assert.True(t, seenUpdateLog)
	assert.NoFileExists(t, errFile)
	assert.Empty(t, svc.Snapshot().LastSelfUpdateError)
	assert.Equal(t, appDir, updater.spawnedArgs.AppDir)
	assert.Equal(t, errFile, updater.spawnedArgs.ErrFile)
	assert.Equal(t, logDir, updater.spawnedArgs.LogDir)
	assert.DirExists(t, updater.spawnedArgs.StageDir)
	assert.DirExists(t, updater.spawnedArgs.BackupDir)
	t.Cleanup(func() {
		_ = os.RemoveAll(updater.spawnedArgs.StageDir)
		_ = os.RemoveAll(updater.spawnedArgs.BackupDir)
	})

	emitter.mu.Lock()
	defer emitter.mu.Unlock()
	require.NotEmpty(t, emitter.events)
	var seenDownloading, seenStaging bool
	for _, ev := range emitter.events {
		assert.True(t, ev.NonCancellable)
		if ev.Stage == "app_downloading" {
			seenDownloading = true
		}
		if ev.Stage == "app_staging" {
			seenStaging = true
		}
	}
	assert.True(t, seenDownloading)
	assert.True(t, seenStaging)
}

func TestDesktopService_UpdateDesktopApp_UpToDateNoOp(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	errFile := filepath.Join(root, "self-update-error.txt")
	require.NoError(t, os.WriteFile(errFile, []byte("stale rollback error\n"), 0o600))

	updater := &fakeSelfUpdater{createStage: true}
	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:              &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}},
		Fetcher:             &fakeUnifiedUpdateFetcher{desktopInfo: installer.DesktopUpdateInfo{CurrentVersion: "desktop/v0.2.0", LatestVersion: "desktop/v0.2.0", UpdateAvailable: false}},
		SelfUpdater:         updater,
		AppBundlePath:       filepath.Join(root, "Aerial.app"),
		SelfUpdateErrorPath: errFile,
		DesktopVersion:      "desktop/v0.2.0",
	})
	require.NoError(t, err)
	forceQuitCalled := false
	svc.SetForceQuitter(func() { forceQuitCalled = true })

	relaunching, err := svc.UpdateDesktopApp(t.Context())
	require.NoError(t, err)
	assert.False(t, relaunching)
	assert.False(t, forceQuitCalled)
	assert.Empty(t, updater.order)
	assert.NoFileExists(t, errFile)
	assert.Empty(t, svc.Snapshot().LastSelfUpdateError)
}

func TestDesktopService_ClearSelfUpdateError(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	errFile := filepath.Join(root, "self-update-error.txt")
	require.NoError(t, os.WriteFile(errFile, []byte("rollback error\n"), 0o600))

	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:              &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}},
		SelfUpdateErrorPath: errFile,
	})
	require.NoError(t, err)

	assert.Equal(t, "rollback error", svc.Snapshot().LastSelfUpdateError)
	require.NoError(t, svc.ClearSelfUpdateError())
	assert.NoFileExists(t, errFile)
	assert.Empty(t, svc.Snapshot().LastSelfUpdateError)

	// Clearing again when absent is a no-op.
	require.NoError(t, svc.ClearSelfUpdateError())

	// Empty path is a no-op.
	emptySvc, err := NewDesktopService(DesktopServiceConfig{
		Driver: &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}},
	})
	require.NoError(t, err)
	require.NoError(t, emptySvc.ClearSelfUpdateError())

	// Non-empty directory fails to remove and returns an error.
	dirPath := filepath.Join(root, "err-dir")
	require.NoError(t, os.MkdirAll(filepath.Join(dirPath, "child"), 0o700))
	dirSvc, err := NewDesktopService(DesktopServiceConfig{
		Driver:              &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}},
		SelfUpdateErrorPath: dirPath,
	})
	require.NoError(t, err)
	require.ErrorContains(t, dirSvc.ClearSelfUpdateError(), "clear self-update error file")
}

func TestDesktopService_UpdateDesktopApp_UnsupportedAndDevGuard(t *testing.T) {
	t.Parallel()

	appDir := filepath.Join(t.TempDir(), "Aerial.app")
	devSvc, err := NewDesktopService(DesktopServiceConfig{
		Driver:         &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}},
		SelfUpdater:    &fakeSelfUpdater{},
		AppBundlePath:  appDir,
		DesktopVersion: "dev",
	})
	require.NoError(t, err)
	assert.False(t, devSvc.Snapshot().SupportsSelfUpdate)
	relaunching, err := devSvc.UpdateDesktopApp(t.Context())
	assert.False(t, relaunching)
	require.ErrorContains(t, err, "not supported")

	noUpdaterSvc, err := NewDesktopService(DesktopServiceConfig{
		Driver:         &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}},
		AppBundlePath:  appDir,
		DesktopVersion: "desktop/v0.1.0",
	})
	require.NoError(t, err)
	assert.False(t, noUpdaterSvc.Snapshot().SupportsSelfUpdate)
	relaunching, err = noUpdaterSvc.UpdateDesktopApp(t.Context())
	assert.False(t, relaunching)
	require.ErrorContains(t, err, "not supported")

	noQuitSvc, err := NewDesktopService(DesktopServiceConfig{
		Driver:         &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}},
		SelfUpdater:    &fakeSelfUpdater{},
		AppBundlePath:  appDir,
		DesktopVersion: "desktop/v0.1.0",
	})
	require.NoError(t, err)
	assert.True(t, noQuitSvc.Snapshot().SupportsSelfUpdate)
	relaunching, err = noQuitSvc.UpdateDesktopApp(t.Context())
	assert.False(t, relaunching)
	require.ErrorContains(t, err, "force quitter")
}

func TestDesktopService_UpdateDesktopApp_SignFailureSkipsQuitAndCleansStage(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	appDir := filepath.Join(root, "Aerial.app")
	require.NoError(t, os.MkdirAll(appDir, 0o755))

	updater := &fakeSelfUpdater{
		createStage: true,
		signErr:     errors.New("codesign failed"),
	}
	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver: &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}},
		Fetcher: &fakeUnifiedUpdateFetcher{
			desktopInfo: installer.DesktopUpdateInfo{
				CurrentVersion:  "desktop/v0.1.0",
				LatestVersion:   "desktop/v0.2.0",
				UpdateAvailable: true,
			},
		},
		SelfUpdater:    updater,
		AppBundlePath:  appDir,
		DesktopVersion: "desktop/v0.1.0",
	})
	require.NoError(t, err)

	forceQuitCalled := false
	svc.SetForceQuitter(func() { forceQuitCalled = true })

	relaunching, err := svc.UpdateDesktopApp(t.Context())
	assert.False(t, relaunching)
	require.ErrorContains(t, err, "sign desktop update")
	assert.False(t, forceQuitCalled)
	assert.Equal(t, []string{"fetch", "stage", "sign"}, updater.order)
	assert.NoDirExists(t, updater.stageDir)
}

func TestDesktopService_UpdateDesktopApp_SpawnFailureSkipsQuitAndCleansDirs(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	appDir := filepath.Join(root, "Aerial.app")
	require.NoError(t, os.MkdirAll(appDir, 0o755))

	updater := &fakeSelfUpdater{
		createStage: true,
		spawnErr:    errors.New("spawn failed"),
	}
	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver: &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}},
		Fetcher: &fakeUnifiedUpdateFetcher{
			desktopInfo: installer.DesktopUpdateInfo{
				CurrentVersion:  "desktop/v0.1.0",
				LatestVersion:   "desktop/v0.2.0",
				UpdateAvailable: true,
			},
		},
		SelfUpdater:    updater,
		AppBundlePath:  appDir,
		DesktopVersion: "desktop/v0.1.0",
	})
	require.NoError(t, err)

	forceQuitCalled := false
	svc.SetForceQuitter(func() { forceQuitCalled = true })

	relaunching, err := svc.UpdateDesktopApp(t.Context())
	assert.False(t, relaunching)
	require.ErrorContains(t, err, "spawn detached macOS updater")
	assert.False(t, forceQuitCalled)
	assert.NoDirExists(t, updater.stageDir)
	assert.NoDirExists(t, updater.spawnedArgs.BackupDir)
}

func TestDesktopService_CheckVMUpdate_LegacyMissingInstalledVersion(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name               string
		driverRefresher    bool
		vmState            vm.VMState
		statusErr          error
		releaseVersion     string
		installedVMVersion string
		vmInfo             installer.VMUpdateInfo
		vmErr              error
		wantAvailable      bool
		wantErr            bool
	}{
		{
			name:            "installed_running_vm_missing_version_surfaces_update",
			driverRefresher: true,
			vmState:         vm.VMStateRunning,
			releaseVersion:  "latest",
			vmInfo:          installer.VMUpdateInfo{LatestVersion: "vm/v0.1.29", UpdateAvailable: false},
			wantAvailable:   true,
		},
		{
			name:            "installed_stopped_vm_missing_version_surfaces_update",
			driverRefresher: true,
			vmState:         vm.VMStateStopped,
			releaseVersion:  "latest",
			vmInfo:          installer.VMUpdateInfo{LatestVersion: "vm/v0.1.29", UpdateAvailable: false},
			wantAvailable:   true,
		},
		{
			name:            "not_installed_vm_stays_suppressed",
			driverRefresher: true,
			vmState:         vm.VMStateNotInstalled,
			releaseVersion:  "latest",
			vmInfo:          installer.VMUpdateInfo{LatestVersion: "vm/v0.1.29", UpdateAvailable: false},
			wantAvailable:   false,
		},
		{
			name:            "error_vm_state_stays_suppressed",
			driverRefresher: true,
			vmState:         vm.VMStateError,
			releaseVersion:  "latest",
			vmInfo:          installer.VMUpdateInfo{LatestVersion: "vm/v0.1.29", UpdateAvailable: false},
			wantAvailable:   false,
		},
		{
			name:            "status_error_stays_suppressed",
			driverRefresher: true,
			vmState:         vm.VMStateRunning,
			statusErr:       errors.New("limactl failed"),
			releaseVersion:  "latest",
			vmInfo:          installer.VMUpdateInfo{LatestVersion: "vm/v0.1.29", UpdateAvailable: false},
			wantAvailable:   false,
		},
		{
			name:            "non_refresher_driver_stays_suppressed",
			driverRefresher: false,
			vmState:         vm.VMStateRunning,
			releaseVersion:  "latest",
			vmInfo:          installer.VMUpdateInfo{LatestVersion: "vm/v0.1.29", UpdateAvailable: false},
			wantAvailable:   false,
		},
		{
			name:            "dev_release_stays_suppressed",
			driverRefresher: true,
			vmState:         vm.VMStateRunning,
			releaseVersion:  "dev",
			vmInfo:          installer.VMUpdateInfo{LatestVersion: "vm/v0.1.29", UpdateAvailable: false},
			wantAvailable:   false,
		},
		{
			name:               "recorded_installed_version_uses_semver_result",
			driverRefresher:    true,
			vmState:            vm.VMStateRunning,
			releaseVersion:     "latest",
			installedVMVersion: "vm/v0.1.29",
			vmInfo:             installer.VMUpdateInfo{CurrentVersion: "vm/v0.1.29", LatestVersion: "vm/v0.1.29", UpdateAvailable: false},
			wantAvailable:      false,
		},
		{
			name:            "empty_latest_version_stays_suppressed",
			driverRefresher: true,
			vmState:         vm.VMStateRunning,
			releaseVersion:  "latest",
			vmInfo:          installer.VMUpdateInfo{LatestVersion: "", UpdateAvailable: false},
			wantAvailable:   false,
		},
		{
			name:            "checker_error_propagates",
			driverRefresher: true,
			vmState:         vm.VMStateRunning,
			releaseVersion:  "latest",
			vmErr:           errors.New("feed unavailable"),
			wantErr:         true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			baseDriver := fakeVMDriver{
				status:    vm.VMStatus{State: tc.vmState},
				statusErr: tc.statusErr,
			}
			var driver vm.VMDriver = &baseDriver
			if tc.driverRefresher {
				driver = &fakeLegacyBootstrapDriver{fakeVMDriver: &baseDriver}
			}
			store := &fakePrefsStore{prefs: DesktopPrefs{InstalledVMVersion: tc.installedVMVersion}}
			svc, err := NewDesktopService(DesktopServiceConfig{
				Driver:         driver,
				Fetcher:        &fakeUnifiedUpdateFetcher{vmInfo: tc.vmInfo, vmErr: tc.vmErr},
				PrefsStore:     store,
				ReleaseVersion: tc.releaseVersion,
			})
			require.NoError(t, err)

			got, err := svc.checkVMUpdate(t.Context())
			if tc.wantErr {
				require.ErrorContains(t, err, "feed unavailable")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantAvailable, got.UpdateAvailable)
		})
	}
}
