package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/azylman/aerial/apps/desktop/internal/installer"
	"github.com/azylman/aerial/apps/desktop/internal/vm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testCoreNoop = `{"available":true,"pinned":true,"current_commit":"aaa1111","latest_commit":"aaa1111","update_available":false}`
	testCoreUpd  = `{"available":true,"pinned":true,"current_commit":"aaa1111","latest_commit":"bbb2222","update_available":true}`
)

type pruningVMDriver struct {
	fakeVMDriver
	mu           sync.Mutex
	pruneCalls   int
	pruneErr     error
	pruneHasDL   bool
	bootstrapped int
	onPrune      func()
	onBootstrap  func()
}

func (p *pruningVMDriver) PruneDisk(ctx context.Context) error {
	p.mu.Lock()
	p.pruneCalls++
	_, p.pruneHasDL = ctx.Deadline()
	err, cb := p.pruneErr, p.onPrune
	p.mu.Unlock()
	if cb != nil {
		cb()
	}
	return err
}

func (p *pruningVMDriver) BootstrapLegacySetupWizard(_ context.Context) error {
	p.mu.Lock()
	p.bootstrapped++
	cb := p.onBootstrap
	p.mu.Unlock()
	if cb != nil {
		cb()
	}
	return nil
}

func (p *pruningVMDriver) pruneState() (int, bool, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.pruneCalls, p.pruneHasDL, p.bootstrapped
}

func TestUpdateQueue_PruneDiskBeforeUpdateAllRunsOnce(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		coreInfo   string
		vmUpd      bool
		wantPrunes int
		wantOrder  []string
	}{
		{
			name:       "prunes once before vm and core",
			coreInfo:   testCoreUpd,
			vmUpd:      true,
			wantPrunes: 1,
			wantOrder:  []string{"prune", "vm", "core"},
		},
		{
			name:       "skips prune when vm and core are up to date",
			coreInfo:   testCoreNoop,
			vmUpd:      false,
			wantPrunes: 0,
			wantOrder:  nil,
		},
		{
			name:       "prunes lazily before core when vm is up to date",
			coreInfo:   testCoreUpd,
			vmUpd:      false,
			wantPrunes: 1,
			wantOrder:  []string{"prune", "core"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			qs := newRecordedQueueServer(t)
			qs.pendingReq = &SystemUpdateRequest{ID: "upd-all-prune", Action: systemUpdateActionAll, Status: "pending"}
			qs.coreInfoBody = tc.coreInfo

			var mu sync.Mutex
			var order []string
			record := func(step string) {
				mu.Lock()
				order = append(order, step)
				mu.Unlock()
			}
			qs.onCore = func() { record("core") }

			drv := &pruningVMDriver{
				fakeVMDriver: fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL},
				onPrune:      func() { record("prune") },
			}
			fetcher := &fakeUnifiedUpdateFetcher{
				vmInfo:      installer.VMUpdateInfo{CurrentVersion: "vm/v0.1.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: tc.vmUpd},
				resolvedTag: "vm/v0.2.0",
				onFetch:     func() { record("vm") },
			}
			svc, err := NewDesktopService(DesktopServiceConfig{
				Driver:         drv,
				Fetcher:        fetcher,
				HTTPClient:     qs.server.Client(),
				ReleaseVersion: "latest",
				ImageDir:       t.TempDir(),
			})
			require.NoError(t, err)

			svc.pollUpdateQueueOnce(t.Context())

			calls, hasDL, bootstraps := drv.pruneState()
			assert.Equal(t, tc.wantPrunes, calls)
			assert.Equal(t, tc.wantPrunes > 0, hasDL)
			assert.Equal(t, 0, bootstraps)
			mu.Lock()
			assert.Equal(t, tc.wantOrder, order)
			mu.Unlock()
			reports := qs.snapshotReports()
			require.Len(t, reports, 3)
			assert.Equal(t, systemUpdateStatusCompleted, reports[2].Status)
		})
	}
}

func TestUpdateQueue_PruneDiskStandaloneAndErrorResilience(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		action     string
		coreInfo   string
		vmUpd      bool
		pruneErr   error
		wantPrunes int
		wantPosts  int
		wantWarn   bool
	}{
		{
			name:       "update_vm prunes when available",
			action:     systemUpdateActionVM,
			coreInfo:   testCoreNoop,
			vmUpd:      true,
			wantPrunes: 1,
		},
		{
			name:     "update_vm skips when up to date",
			action:   systemUpdateActionVM,
			coreInfo: testCoreNoop,
			vmUpd:    false,
		},
		{
			name:       "update_core prunes when available",
			action:     systemUpdateActionCore,
			coreInfo:   testCoreUpd,
			wantPrunes: 1,
			wantPosts:  1,
		},
		{
			name:     "update_core skips when up to date",
			action:   systemUpdateActionCore,
			coreInfo: testCoreNoop,
		},
		{
			name:       "update_core continues on prune error",
			action:     systemUpdateActionCore,
			coreInfo:   testCoreUpd,
			pruneErr:   errors.New("ssh hiccup"),
			wantPrunes: 1,
			wantPosts:  1,
			wantWarn:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			qs := newRecordedQueueServer(t)
			qs.pendingReq = &SystemUpdateRequest{ID: "upd-prune", Action: tc.action, Status: "pending"}
			qs.coreInfoBody = tc.coreInfo

			drv := &pruningVMDriver{
				fakeVMDriver: fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL},
				pruneErr:     tc.pruneErr,
			}
			fetcher := &fakeUnifiedUpdateFetcher{
				vmInfo:      installer.VMUpdateInfo{CurrentVersion: "vm/v0.1.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: tc.vmUpd},
				resolvedTag: "vm/v0.2.0",
			}
			svc, err := NewDesktopService(DesktopServiceConfig{
				Driver:         drv,
				Fetcher:        fetcher,
				HTTPClient:     qs.server.Client(),
				ReleaseVersion: "latest",
				ImageDir:       t.TempDir(),
			})
			require.NoError(t, err)

			svc.pollUpdateQueueOnce(t.Context())

			calls, _, bootstraps := drv.pruneState()
			assert.Equal(t, tc.wantPrunes, calls)
			assert.Equal(t, 0, bootstraps)
			qs.mu.Lock()
			assert.Equal(t, tc.wantPosts, qs.corePostHits)
			qs.mu.Unlock()
			reports := qs.snapshotReports()
			require.Len(t, reports, 1)
			assert.Equal(t, systemUpdateStatusCompleted, reports[0].Status)
			logs := strings.Join(svc.snapshotActivityLogs(), "\n")
			assert.Equal(t, tc.wantPrunes > 0, strings.Contains(logs, "Clearing stale VM caches before update..."))
			assert.Equal(t, tc.wantWarn, strings.Contains(logs, "Warning: VM cache cleanup failed (continuing update): ssh hiccup"))
		})
	}
}

func TestApplyClusterUpdates_PruneDiskBehavior(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		coreInfo      string
		vmUpd         bool
		legacyFirst   bool
		pruneErr      error
		wantPrunes    int
		wantBootstrap int
		wantOrder     []string
	}{
		{
			name:     "skips when up to date",
			coreInfo: testCoreNoop,
		},
		{
			name:       "prunes once before runtime and core",
			coreInfo:   testCoreUpd,
			vmUpd:      true,
			wantPrunes: 1,
			wantOrder:  []string{"prune", "vm", "core"},
		},
		{
			name:       "prunes once before core with prune error",
			coreInfo:   testCoreUpd,
			pruneErr:   errors.New("prune failed"),
			wantPrunes: 1,
			wantOrder:  []string{"prune", "core"},
		},
		{
			name:          "prunes once before legacy bootstrap and core",
			coreInfo:      testCoreUpd,
			legacyFirst:   true,
			wantPrunes:    1,
			wantBootstrap: 1,
			wantOrder:     []string{"prune", "bootstrap", "core"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var getHits atomic.Int32
			var mu sync.Mutex
			var order []string
			record := func(step string) {
				mu.Lock()
				order = append(order, step)
				mu.Unlock()
			}

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/api/updates/core-pin" {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				if r.Method == http.MethodGet {
					if tc.legacyFirst && getHits.Add(1) == 1 {
						w.WriteHeader(http.StatusNotFound)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					_, err := w.Write([]byte(tc.coreInfo))
					assert.NoError(t, err)
					return
				}
				record("core")
				w.Header().Set("Content-Type", "application/json")
				_, err := w.Write([]byte(`{"updated":true,"current_commit":"aaa1111","latest_commit":"bbb2222"}`))
				assert.NoError(t, err)
			}))
			t.Cleanup(srv.Close)

			drv := &pruningVMDriver{
				fakeVMDriver: fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: srv.URL},
				pruneErr:     tc.pruneErr,
				onPrune:      func() { record("prune") },
				onBootstrap:  func() { record("bootstrap") },
			}
			fetcher := &fakeUnifiedUpdateFetcher{
				vmInfo:      installer.VMUpdateInfo{CurrentVersion: "vm/v0.1.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: tc.vmUpd},
				resolvedTag: "vm/v0.2.0",
				onFetch:     func() { record("vm") },
			}
			svc, err := NewDesktopService(DesktopServiceConfig{
				Driver:         drv,
				Fetcher:        fetcher,
				HTTPClient:     srv.Client(),
				ReleaseVersion: "latest",
				ImageDir:       t.TempDir(),
			})
			require.NoError(t, err)

			_, err = svc.ApplyClusterUpdates(t.Context())
			require.NoError(t, err)

			calls, _, bootstraps := drv.pruneState()
			assert.Equal(t, tc.wantPrunes, calls)
			assert.Equal(t, tc.wantBootstrap, bootstraps)
			mu.Lock()
			assert.Equal(t, tc.wantOrder, order)
			mu.Unlock()
		})
	}
}
