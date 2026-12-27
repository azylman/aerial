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
	"sync/atomic"
	"testing"
	"time"

	"github.com/azylman/aerial/apps/desktop/internal/installer"
	"github.com/azylman/aerial/apps/desktop/internal/vm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordedQueueServer struct {
	server *httptest.Server

	mu            sync.Mutex
	pendingReq    *SystemUpdateRequest
	claimStatus   int
	claimOverride *SystemUpdateRequest
	reportStatus  int
	coreStatus    int
	coreInfoBody  string
	coreResult    CorePinUpdateResult

	pendingHits    int
	claimHits      int
	corePostHits   int
	claimHeaders   []http.Header
	pendingHeaders []http.Header
	reportHeaders  []http.Header
	reports        []SystemUpdateReportRequest

	onPending func()
	onCore    func()
	onReport  func(SystemUpdateReportRequest)
}

func newRecordedQueueServer(t *testing.T) *recordedQueueServer {
	t.Helper()
	qs := &recordedQueueServer{
		claimStatus:  http.StatusOK,
		reportStatus: http.StatusOK,
		coreStatus:   http.StatusOK,
		coreInfoBody: `{"available":true,"pinned":true,"current_commit":"aaa1111","latest_commit":"bbb2222","update_available":true,"changed_services":["eri"]}`,
		coreResult: CorePinUpdateResult{
			Updated:            true,
			CurrentCommit:      "aaa1111",
			LatestCommit:       "bbb2222",
			NextCommit:         "ccc3333444455",
			PendingCheckpoints: 1,
			ChangedServices:    []string{"eri"},
		},
	}

	qs.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case updateQueuePendingPath:
			qs.mu.Lock()
			qs.pendingHits++
			qs.pendingHeaders = append(qs.pendingHeaders, r.Header.Clone())
			req := qs.pendingReq
			cb := qs.onPending
			qs.mu.Unlock()
			if cb != nil {
				cb()
			}
			_ = json.NewEncoder(w).Encode(struct {
				Request *SystemUpdateRequest `json:"request"`
			}{Request: req})

		case updateQueueClaimPath:
			var body struct {
				ID string `json:"id"`
			}
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			qs.mu.Lock()
			qs.claimHits++
			qs.claimHeaders = append(qs.claimHeaders, r.Header.Clone())
			status := qs.claimStatus
			override := qs.claimOverride
			req := qs.pendingReq
			qs.mu.Unlock()
			if status != http.StatusOK {
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"error":"cannot claim"}`))
				return
			}
			resp := req
			if override != nil {
				resp = override
			}
			_ = json.NewEncoder(w).Encode(resp)

		case updateQueueReportPath:
			var report SystemUpdateReportRequest
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&report))
			qs.mu.Lock()
			qs.reportHeaders = append(qs.reportHeaders, r.Header.Clone())
			qs.reports = append(qs.reports, report)
			status := qs.reportStatus
			cb := qs.onReport
			qs.mu.Unlock()
			if cb != nil {
				cb(report)
			}
			if status != http.StatusOK {
				w.WriteHeader(status)
				_, _ = w.Write([]byte(`{"error":"report rejected"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"id": report.ID, "status": report.Status})

		case "/api/updates/core-pin":
			if r.Method == http.MethodGet {
				qs.mu.Lock()
				body := qs.coreInfoBody
				qs.mu.Unlock()
				_, _ = w.Write([]byte(body))
				return
			}
			qs.mu.Lock()
			qs.corePostHits++
			status := qs.coreStatus
			res := qs.coreResult
			cb := qs.onCore
			qs.mu.Unlock()
			if cb != nil {
				cb()
			}
			if status != http.StatusOK {
				w.WriteHeader(status)
				_, _ = w.Write([]byte("core update failed"))
				return
			}
			_ = json.NewEncoder(w).Encode(res)

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(qs.server.Close)
	return qs
}

func (qs *recordedQueueServer) snapshotReports() []SystemUpdateReportRequest {
	qs.mu.Lock()
	defer qs.mu.Unlock()
	return append([]SystemUpdateReportRequest(nil), qs.reports...)
}

type hookPrefsStore struct {
	mu       sync.Mutex
	prefs    DesktopPrefs
	savedLog []DesktopPrefs
	saveErr  error
	onSave   func(DesktopPrefs)
}

func (h *hookPrefsStore) Load() (DesktopPrefs, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	cp := h.prefs
	cp.PendingDesktopUpdate = clonePendingDesktopUpdate(h.prefs.PendingDesktopUpdate)
	return cp, nil
}

func (h *hookPrefsStore) Save(p DesktopPrefs) error {
	h.mu.Lock()
	if h.saveErr != nil {
		err := h.saveErr
		h.mu.Unlock()
		return err
	}
	cp := p
	cp.PendingDesktopUpdate = clonePendingDesktopUpdate(p.PendingDesktopUpdate)
	h.prefs = cp
	h.savedLog = append(h.savedLog, cp)
	cb := h.onSave
	h.mu.Unlock()
	if cb != nil {
		cb(cp)
	}
	return nil
}

func (h *hookPrefsStore) snapshotSaved() []DesktopPrefs {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]DesktopPrefs(nil), h.savedLog...)
}

type hookSelfUpdater struct {
	fakeSelfUpdater
	onFetch func()
}

func (h *hookSelfUpdater) FetchArchive(ctx context.Context, tag, goarch, destDir string, progress installer.ProgressFunc) (string, error) {
	if h.onFetch != nil {
		h.onFetch()
	}
	return h.fakeSelfUpdater.FetchArchive(ctx, tag, goarch, destDir, progress)
}

func TestDesktopPrefs_PendingDesktopUpdateRoundTrip(t *testing.T) {
	t.Parallel()

	prefsPath := filepath.Join(t.TempDir(), "prefs.json")
	store := NewFilePrefsStore(prefsPath)
	want := DesktopPrefs{
		LaunchAtLogin: true,
		PendingDesktopUpdate: &PendingDesktopUpdate{
			RequestID: "upd-abc123",
			Version:   "desktop/v0.2.0",
			StartedAt: "2026-12-21T16:00:00Z",
		},
	}
	require.NoError(t, store.Save(want))

	got, err := store.Load()
	require.NoError(t, err)
	assert.Equal(t, want, got)
}

func TestDesktopService_SetPreferences_PreservesPendingDesktopUpdateBothLocks(t *testing.T) {
	t.Parallel()

	initial := &PendingDesktopUpdate{
		RequestID: "upd-lock-1",
		Version:   "desktop/v0.2.0",
		StartedAt: "2026-12-21T16:00:00Z",
	}
	concurrent := &PendingDesktopUpdate{
		RequestID: "upd-lock-2",
		Version:   "desktop/v0.3.0",
		StartedAt: "2026-12-21T16:05:00Z",
	}

	var svc *DesktopService
	store := &hookPrefsStore{
		prefs: DesktopPrefs{
			ResourceProfile:      ResourceProfileStandard,
			PendingDesktopUpdate: clonePendingDesktopUpdate(initial),
		},
	}
	store.onSave = func(_ DesktopPrefs) {
		// Mutate in-memory PendingDesktopUpdate between lock block 1 and lock block 2 of SetPreferences.
		svc.mu.Lock()
		svc.prefs.PendingDesktopUpdate = clonePendingDesktopUpdate(concurrent)
		svc.mu.Unlock()
	}

	var err error
	svc, err = NewDesktopService(DesktopServiceConfig{
		Driver:     &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}},
		PrefsStore: store,
	})
	require.NoError(t, err)

	// Frontend sends preferences without PendingDesktopUpdate (nil).
	returned, err := svc.SetPreferences(DesktopPrefs{
		LaunchAtLogin: true,
		AutoStartVM:   true,
	})
	require.NoError(t, err)

	// Lock block 1 preserved initial PendingDesktopUpdate in the persisted payload.
	saved := store.snapshotSaved()
	require.Len(t, saved, 1)
	require.NotNil(t, saved[0].PendingDesktopUpdate)
	assert.Equal(t, *initial, *saved[0].PendingDesktopUpdate)

	// Lock block 2 preserved the concurrently updated PendingDesktopUpdate in memory and return value.
	require.NotNil(t, returned.PendingDesktopUpdate)
	assert.Equal(t, *concurrent, *returned.PendingDesktopUpdate)

	// Mutating returned pointer must not mutate internal state.
	returned.PendingDesktopUpdate.RequestID = "mutated"
	got := svc.GetPreferences()
	require.NotNil(t, got.PendingDesktopUpdate)
	assert.Equal(t, concurrent.RequestID, got.PendingDesktopUpdate.RequestID)
}

func TestUpdateQueue_SingleFlightAndNoReentrancyFromStatusOrRepull(t *testing.T) {
	t.Parallel()

	qs := newRecordedQueueServer(t)
	qs.pendingReq = &SystemUpdateRequest{
		ID:     "upd-vm-1",
		Action: systemUpdateActionVM,
		Status: "pending",
	}

	var fetchStarted = make(chan struct{})
	var releaseFetch = make(chan struct{})
	var fetchCalls atomic.Int32
	fetcher := &fakeUnifiedUpdateFetcher{
		vmInfo:      installer.VMUpdateInfo{CurrentVersion: "vm/v0.1.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: true},
		resolvedTag: "vm/v0.2.0",
		onFetch: func() {
			if fetchCalls.Add(1) == 1 {
				close(fetchStarted)
				<-releaseFetch
			}
		},
	}

	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:         &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL + "/?token=secret"},
		Fetcher:        fetcher,
		HTTPClient:     qs.server.Client(),
		ReleaseVersion: "latest",
		ImageDir:       t.TempDir(),
	})
	require.NoError(t, err)

	// Calling Status() directly never touches the update queue endpoints.
	_, err = svc.Status(t.Context())
	require.NoError(t, err)
	qs.mu.Lock()
	assert.Equal(t, 0, qs.pendingHits)
	assert.Equal(t, 0, qs.claimHits)
	qs.mu.Unlock()

	// Start RepullVMImage in background and verify poller skips claiming while activeOp is busy
	// and never re-enters after RepullVMImage calls Status().
	repullDone := make(chan error, 1)
	go func() {
		repullDone <- svc.RepullVMImage(t.Context())
	}()

	<-fetchStarted

	// Poller hits /pending (heartbeat) but skips /claim because RepullVMImage holds activeOp.
	svc.pollUpdateQueueOnce(t.Context())
	qs.mu.Lock()
	assert.Equal(t, 1, qs.pendingHits)
	assert.Equal(t, 0, qs.claimHits)
	qs.mu.Unlock()

	close(releaseFetch)
	require.NoError(t, <-repullDone)

	// After RepullVMImage finished (and internally called Status()), still zero claims/re-entry.
	qs.mu.Lock()
	assert.Equal(t, 1, qs.pendingHits)
	assert.Equal(t, 0, qs.claimHits)
	assert.Empty(t, qs.reports)
	qs.mu.Unlock()

	// Verify CAS single-flight guard prevents concurrent pollUpdateQueueOnce executions.
	entered := make(chan struct{})
	unblock := make(chan struct{})
	var concurrentPending atomic.Int32
	qs.mu.Lock()
	qs.pendingReq = nil
	qs.onPending = func() {
		if concurrentPending.Add(1) == 1 {
			close(entered)
			<-unblock
		}
	}
	qs.mu.Unlock()

	firstDone := make(chan struct{})
	go func() {
		defer close(firstDone)
		svc.pollUpdateQueueOnce(t.Context())
	}()
	<-entered
	// Second concurrent call exits immediately without hitting /pending.
	svc.pollUpdateQueueOnce(t.Context())
	assert.Equal(t, int32(1), concurrentPending.Load())
	close(unblock)
	<-firstDone
}

func TestUpdateQueue_GuardHeadersAndClaimGuards(t *testing.T) {
	t.Parallel()

	qs := newRecordedQueueServer(t)
	qs.pendingReq = &SystemUpdateRequest{
		ID:     "upd-bad-action",
		Action: "exec_shell",
		Status: "pending",
	}

	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:     &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL + "/?token=xyz"},
		HTTPClient: qs.server.Client(),
	})
	require.NoError(t, err)

	// Disallowed action is ignored before claiming.
	svc.pollUpdateQueueOnce(t.Context())
	qs.mu.Lock()
	require.Len(t, qs.pendingHeaders, 1)
	assert.Equal(t, "1", qs.pendingHeaders[0].Get("X-Aerial-Setup"))
	assert.Equal(t, 0, qs.claimHits)
	qs.mu.Unlock()

	// 409 Conflict and 412 Precondition Failed on claim skip cleanly.
	for _, status := range []int{http.StatusConflict, http.StatusPreconditionFailed} {
		qs.mu.Lock()
		qs.pendingReq = &SystemUpdateRequest{ID: "upd-skip", Action: systemUpdateActionVM, Status: "pending"}
		qs.claimStatus = status
		qs.reports = nil
		qs.mu.Unlock()

		svc.pollUpdateQueueOnce(t.Context())
		assert.Empty(t, qs.snapshotReports())
	}

	qs.mu.Lock()
	require.Len(t, qs.claimHeaders, 2)
	assert.Equal(t, "1", qs.claimHeaders[0].Get("X-Aerial-Setup"))
	assert.Equal(t, qs.server.URL, qs.claimHeaders[0].Get("Origin"))
	assert.Equal(t, "application/json", qs.claimHeaders[0].Get("Content-Type"))
	qs.mu.Unlock()
}

func TestUpdateQueue_UpdateAll_StrictOrderAndLaunchPersistsPending(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	appDir := filepath.Join(root, "Aerial.app")
	require.NoError(t, os.MkdirAll(appDir, 0o755))

	qs := newRecordedQueueServer(t)
	qs.pendingReq = &SystemUpdateRequest{
		ID:     "upd-all-1",
		Action: systemUpdateActionAll,
		Status: "pending",
	}

	var orderMu sync.Mutex
	var order []string
	recordOrder := func(step string) {
		orderMu.Lock()
		order = append(order, step)
		orderMu.Unlock()
	}
	qs.onCore = func() { recordOrder("core") }

	updater := &hookSelfUpdater{
		fakeSelfUpdater: fakeSelfUpdater{createStage: true},
		onFetch:         func() { recordOrder("desktop") },
	}
	fetcher := &fakeUnifiedUpdateFetcher{
		desktopInfo: installer.DesktopUpdateInfo{
			CurrentVersion:  "desktop/v0.1.0",
			LatestVersion:   "desktop/v0.2.0",
			UpdateAvailable: true,
		},
		vmInfo: installer.VMUpdateInfo{
			CurrentVersion:  "vm/v0.1.0",
			LatestVersion:   "vm/v0.2.0",
			UpdateAvailable: true,
		},
		resolvedTag: "vm/v0.2.0",
		onFetch:     func() { recordOrder("vm") },
	}
	store := &hookPrefsStore{prefs: DesktopPrefs{InstalledVMVersion: "vm/v0.1.0"}}

	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:         &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL + "/?token=abc"},
		Fetcher:        fetcher,
		HTTPClient:     qs.server.Client(),
		PrefsStore:     store,
		SelfUpdater:    updater,
		AppBundlePath:  appDir,
		DesktopVersion: "desktop/v0.1.0",
		ReleaseVersion: "latest",
		ImageDir:       t.TempDir(),
	})
	require.NoError(t, err)
	forceQuitCalled := false
	svc.SetForceQuitter(func() { forceQuitCalled = true })

	svc.pollUpdateQueueOnce(t.Context())
	t.Cleanup(func() {
		if updater.spawnedArgs.StageDir != "" {
			_ = os.RemoveAll(updater.spawnedArgs.StageDir)
		}
		if updater.spawnedArgs.BackupDir != "" {
			_ = os.RemoveAll(updater.spawnedArgs.BackupDir)
		}
	})

	// Strict execution order: VM -> Core (1 checkpoint) -> Desktop.
	assert.Equal(t, []string{"vm", "core", "desktop"}, order)
	assert.True(t, forceQuitCalled)

	qs.mu.Lock()
	assert.Equal(t, 1, qs.corePostHits)
	reportHeaders := append([]http.Header(nil), qs.reportHeaders...)
	qs.mu.Unlock()
	require.Len(t, reportHeaders, 3)
	for _, h := range reportHeaders {
		assert.Equal(t, "1", h.Get("X-Aerial-Setup"))
		assert.Equal(t, qs.server.URL, h.Get("Origin"))
		assert.Equal(t, "application/json", h.Get("Content-Type"))
	}

	reports := qs.snapshotReports()
	require.Len(t, reports, 3)
	assert.Equal(t, "running", reports[0].Status)
	assert.Contains(t, reports[0].Summary, "Step 1/3 complete")
	assert.Equal(t, "running", reports[1].Status)
	assert.Contains(t, reports[1].Summary, "Step 2/3 complete")
	require.NotNil(t, reports[1].CorePinResult)
	assert.Equal(t, 1, reports[1].PendingCheckpoints)
	assert.Equal(t, "running", reports[2].Status)
	assert.Contains(t, reports[2].Summary, "Step 3/3 launched")

	// PendingDesktopUpdate remains persisted for the relaunched instance.
	pending := svc.GetPreferences().PendingDesktopUpdate
	require.NotNil(t, pending)
	assert.Equal(t, "upd-all-1", pending.RequestID)
	assert.Equal(t, "desktop/v0.2.0", pending.Version)
	assert.NotEmpty(t, pending.StartedAt)

	// Dying process does not reconcile or clear PendingDesktopUpdate on a subsequent tick.
	svc.pollUpdateQueueOnce(t.Context())
	assert.NotNil(t, svc.GetPreferences().PendingDesktopUpdate)
	assert.Len(t, qs.snapshotReports(), 3)
}

func TestUpdateQueue_UpdateAll_StopsOnEarlierFailure(t *testing.T) {
	t.Parallel()

	t.Run("vm failure stops before core and desktop", func(t *testing.T) {
		t.Parallel()

		qs := newRecordedQueueServer(t)
		qs.pendingReq = &SystemUpdateRequest{ID: "upd-all-vm-fail", Action: systemUpdateActionAll, Status: "pending"}
		updater := &hookSelfUpdater{fakeSelfUpdater: fakeSelfUpdater{createStage: true}}
		fetcher := &fakeUnifiedUpdateFetcher{
			vmInfo:   installer.VMUpdateInfo{CurrentVersion: "vm/v0.1.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: true},
			fetchErr: errors.New("vm download failed"),
			desktopInfo: installer.DesktopUpdateInfo{
				CurrentVersion:  "desktop/v0.1.0",
				LatestVersion:   "desktop/v0.2.0",
				UpdateAvailable: true,
			},
		}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:         &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL},
			Fetcher:        fetcher,
			HTTPClient:     qs.server.Client(),
			SelfUpdater:    updater,
			AppBundlePath:  filepath.Join(t.TempDir(), "Aerial.app"),
			DesktopVersion: "desktop/v0.1.0",
			ReleaseVersion: "latest",
			ImageDir:       t.TempDir(),
		})
		require.NoError(t, err)
		svc.SetForceQuitter(func() {})

		svc.pollUpdateQueueOnce(t.Context())

		qs.mu.Lock()
		assert.Equal(t, 0, qs.corePostHits)
		qs.mu.Unlock()
		assert.Empty(t, updater.order)
		reports := qs.snapshotReports()
		require.Len(t, reports, 1)
		assert.Equal(t, "failed", reports[0].Status)
		assert.Contains(t, reports[0].Error, "vm download failed")
	})

	t.Run("core failure stops before desktop", func(t *testing.T) {
		t.Parallel()

		qs := newRecordedQueueServer(t)
		qs.pendingReq = &SystemUpdateRequest{ID: "upd-all-core-fail", Action: systemUpdateActionAll, Status: "pending"}
		qs.coreStatus = http.StatusInternalServerError
		updater := &hookSelfUpdater{fakeSelfUpdater: fakeSelfUpdater{createStage: true}}
		fetcher := &fakeUnifiedUpdateFetcher{
			vmInfo:      installer.VMUpdateInfo{CurrentVersion: "vm/v0.1.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: true},
			resolvedTag: "vm/v0.2.0",
			desktopInfo: installer.DesktopUpdateInfo{
				CurrentVersion:  "desktop/v0.1.0",
				LatestVersion:   "desktop/v0.2.0",
				UpdateAvailable: true,
			},
		}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:         &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL},
			Fetcher:        fetcher,
			HTTPClient:     qs.server.Client(),
			SelfUpdater:    updater,
			AppBundlePath:  filepath.Join(t.TempDir(), "Aerial.app"),
			DesktopVersion: "desktop/v0.1.0",
			ReleaseVersion: "latest",
			ImageDir:       t.TempDir(),
		})
		require.NoError(t, err)
		svc.SetForceQuitter(func() {})

		svc.pollUpdateQueueOnce(t.Context())

		qs.mu.Lock()
		assert.Equal(t, 1, qs.corePostHits)
		qs.mu.Unlock()
		assert.Empty(t, updater.order)
		reports := qs.snapshotReports()
		require.Len(t, reports, 2)
		assert.Equal(t, "running", reports[0].Status)
		assert.Equal(t, "failed", reports[1].Status)
		assert.Contains(t, reports[1].Error, "core update failed")
	})
}

func TestUpdateQueue_UpdateDesktop_ClearsPendingWhenNotLaunched(t *testing.T) {
	t.Parallel()

	t.Run("up to date clears pending and reports completed", func(t *testing.T) {
		t.Parallel()

		qs := newRecordedQueueServer(t)
		qs.pendingReq = &SystemUpdateRequest{ID: "upd-desk-noop", Action: systemUpdateActionDesktop, Status: "pending"}
		store := &hookPrefsStore{}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver: &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL},
			Fetcher: &fakeUnifiedUpdateFetcher{
				desktopInfo: installer.DesktopUpdateInfo{
					CurrentVersion:  "desktop/v0.2.0",
					LatestVersion:   "desktop/v0.2.0",
					UpdateAvailable: false,
				},
			},
			HTTPClient:     qs.server.Client(),
			PrefsStore:     store,
			SelfUpdater:    &fakeSelfUpdater{},
			AppBundlePath:  filepath.Join(t.TempDir(), "Aerial.app"),
			DesktopVersion: "desktop/v0.2.0",
		})
		require.NoError(t, err)
		svc.SetForceQuitter(func() {})

		svc.pollUpdateQueueOnce(t.Context())

		// Verify PendingDesktopUpdate was persisted before UpdateDesktopApp and cleared after launched == false.
		saved := store.snapshotSaved()
		require.Len(t, saved, 2)
		require.NotNil(t, saved[0].PendingDesktopUpdate)
		assert.Equal(t, "upd-desk-noop", saved[0].PendingDesktopUpdate.RequestID)
		assert.Nil(t, saved[1].PendingDesktopUpdate)
		assert.Nil(t, svc.GetPreferences().PendingDesktopUpdate)

		reports := qs.snapshotReports()
		require.Len(t, reports, 1)
		assert.Equal(t, "completed", reports[0].Status)
		assert.Equal(t, "Desktop app is already up to date", reports[0].Summary)
	})

	t.Run("failure before relaunch clears pending and reports failed", func(t *testing.T) {
		t.Parallel()

		root := t.TempDir()
		appDir := filepath.Join(root, "Aerial.app")
		require.NoError(t, os.MkdirAll(appDir, 0o755))

		qs := newRecordedQueueServer(t)
		qs.pendingReq = &SystemUpdateRequest{ID: "upd-desk-fail", Action: systemUpdateActionDesktop, Status: "pending"}
		store := &hookPrefsStore{}
		updater := &fakeSelfUpdater{createStage: true, signErr: errors.New("codesign boom")}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver: &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL},
			Fetcher: &fakeUnifiedUpdateFetcher{
				desktopInfo: installer.DesktopUpdateInfo{
					CurrentVersion:  "desktop/v0.1.0",
					LatestVersion:   "desktop/v0.2.0",
					UpdateAvailable: true,
				},
			},
			HTTPClient:     qs.server.Client(),
			PrefsStore:     store,
			SelfUpdater:    updater,
			AppBundlePath:  appDir,
			DesktopVersion: "desktop/v0.1.0",
		})
		require.NoError(t, err)
		svc.SetForceQuitter(func() {})

		svc.pollUpdateQueueOnce(t.Context())

		saved := store.snapshotSaved()
		require.Len(t, saved, 2)
		require.NotNil(t, saved[0].PendingDesktopUpdate)
		assert.Nil(t, saved[1].PendingDesktopUpdate)
		assert.Nil(t, svc.GetPreferences().PendingDesktopUpdate)

		reports := qs.snapshotReports()
		require.Len(t, reports, 1)
		assert.Equal(t, "failed", reports[0].Status)
		assert.Contains(t, reports[0].Error, "codesign boom")
	})

	t.Run("prefs save failure aborts before launching updater", func(t *testing.T) {
		t.Parallel()

		qs := newRecordedQueueServer(t)
		qs.pendingReq = &SystemUpdateRequest{ID: "upd-desk-save-err", Action: systemUpdateActionDesktop, Status: "pending"}
		store := &hookPrefsStore{saveErr: errors.New("disk full")}
		updater := &fakeSelfUpdater{createStage: true}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver: &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL},
			Fetcher: &fakeUnifiedUpdateFetcher{
				desktopInfo: installer.DesktopUpdateInfo{
					CurrentVersion:  "desktop/v0.1.0",
					LatestVersion:   "desktop/v0.2.0",
					UpdateAvailable: true,
				},
			},
			HTTPClient:     qs.server.Client(),
			PrefsStore:     store,
			SelfUpdater:    updater,
			AppBundlePath:  filepath.Join(t.TempDir(), "Aerial.app"),
			DesktopVersion: "desktop/v0.1.0",
		})
		require.NoError(t, err)
		svc.SetForceQuitter(func() {})

		svc.pollUpdateQueueOnce(t.Context())

		assert.Empty(t, updater.order)
		reports := qs.snapshotReports()
		require.Len(t, reports, 1)
		assert.Equal(t, "failed", reports[0].Status)
		assert.Contains(t, reports[0].Error, "disk full")
	})
}

func TestUpdateQueue_PostRelaunchReconciliation(t *testing.T) {
	t.Parallel()

	t.Run("reports failed when self-update-error.txt exists and clears pending", func(t *testing.T) {
		t.Parallel()

		errFile := filepath.Join(t.TempDir(), "self-update-error.txt")
		require.NoError(t, os.WriteFile(errFile, []byte("signature mismatch after swap\n"), 0o600))

		qs := newRecordedQueueServer(t)
		store := &hookPrefsStore{
			prefs: DesktopPrefs{
				PendingDesktopUpdate: &PendingDesktopUpdate{
					RequestID: "upd-relaunch-fail",
					Version:   "desktop/v0.2.0",
					StartedAt: "2026-12-21T16:00:00Z",
				},
			},
		}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:              &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL},
			HTTPClient:          qs.server.Client(),
			PrefsStore:          store,
			SelfUpdateErrorPath: errFile,
			DesktopVersion:      "desktop/v0.1.0",
		})
		require.NoError(t, err)

		svc.pollUpdateQueueOnce(t.Context())

		reports := qs.snapshotReports()
		require.Len(t, reports, 1)
		assert.Equal(t, "upd-relaunch-fail", reports[0].ID)
		assert.Equal(t, "failed", reports[0].Status)
		assert.Equal(t, "signature mismatch after swap", reports[0].Error)
		assert.Nil(t, svc.GetPreferences().PendingDesktopUpdate)
		// Error file remains readable for UI display.
		assert.FileExists(t, errFile)
	})

	t.Run("reports completed when no error file exists and clears pending", func(t *testing.T) {
		t.Parallel()

		qs := newRecordedQueueServer(t)
		store := &hookPrefsStore{
			prefs: DesktopPrefs{
				PendingDesktopUpdate: &PendingDesktopUpdate{
					RequestID: "upd-relaunch-ok",
					Version:   "desktop/v0.2.0",
					StartedAt: "2026-12-21T16:00:00Z",
				},
			},
		}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:              &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL},
			HTTPClient:          qs.server.Client(),
			PrefsStore:          store,
			SelfUpdateErrorPath: filepath.Join(t.TempDir(), "missing-err.txt"),
			DesktopVersion:      "desktop/v0.2.0",
		})
		require.NoError(t, err)

		svc.pollUpdateQueueOnce(t.Context())

		reports := qs.snapshotReports()
		require.Len(t, reports, 1)
		assert.Equal(t, "upd-relaunch-ok", reports[0].ID)
		assert.Equal(t, "completed", reports[0].Status)
		assert.Contains(t, reports[0].Summary, "desktop/v0.2.0")
		assert.Nil(t, svc.GetPreferences().PendingDesktopUpdate)
	})

	t.Run("412 stale request ID clears pending so it never retries forever", func(t *testing.T) {
		t.Parallel()

		qs := newRecordedQueueServer(t)
		qs.reportStatus = http.StatusPreconditionFailed
		store := &hookPrefsStore{
			prefs: DesktopPrefs{
				PendingDesktopUpdate: &PendingDesktopUpdate{
					RequestID: "upd-stale-412",
					Version:   "desktop/v0.2.0",
					StartedAt: "2026-12-21T16:00:00Z",
				},
			},
		}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:         &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL},
			HTTPClient:     qs.server.Client(),
			PrefsStore:     store,
			DesktopVersion: "desktop/v0.2.0",
		})
		require.NoError(t, err)

		svc.pollUpdateQueueOnce(t.Context())
		assert.Len(t, qs.snapshotReports(), 1)
		assert.Nil(t, svc.GetPreferences().PendingDesktopUpdate)

		// Second poll does not retry the stale report.
		svc.pollUpdateQueueOnce(t.Context())
		assert.Len(t, qs.snapshotReports(), 1)
	})

	t.Run("transient 502 keeps pending and retries once reachable", func(t *testing.T) {
		t.Parallel()

		qs := newRecordedQueueServer(t)
		qs.reportStatus = http.StatusBadGateway
		store := &hookPrefsStore{
			prefs: DesktopPrefs{
				PendingDesktopUpdate: &PendingDesktopUpdate{
					RequestID: "upd-retry-502",
					Version:   "desktop/v0.2.0",
					StartedAt: "2026-12-21T16:00:00Z",
				},
			},
		}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:         &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL},
			HTTPClient:     qs.server.Client(),
			PrefsStore:     store,
			DesktopVersion: "desktop/v0.2.0",
		})
		require.NoError(t, err)

		svc.pollUpdateQueueOnce(t.Context())
		require.NotNil(t, svc.GetPreferences().PendingDesktopUpdate)
		qs.mu.Lock()
		assert.Equal(t, 0, qs.pendingHits)
		qs.mu.Unlock()

		qs.mu.Lock()
		qs.reportStatus = http.StatusOK
		qs.mu.Unlock()

		svc.pollUpdateQueueOnce(t.Context())
		assert.Nil(t, svc.GetPreferences().PendingDesktopUpdate)
		assert.Len(t, qs.snapshotReports(), 2)
		qs.mu.Lock()
		assert.Equal(t, 1, qs.pendingHits)
		qs.mu.Unlock()
	})
}

func TestUpdateQueue_StartPollingReconcilesAndStopsCleanly(t *testing.T) {
	t.Parallel()

	qs := newRecordedQueueServer(t)
	reported := make(chan SystemUpdateReportRequest, 1)
	qs.onReport = func(r SystemUpdateReportRequest) {
		select {
		case reported <- r:
		default:
		}
	}

	store := &hookPrefsStore{
		prefs: DesktopPrefs{
			PendingDesktopUpdate: &PendingDesktopUpdate{
				RequestID: "upd-poller-start",
				Version:   "desktop/v0.2.0",
				StartedAt: "2026-12-21T16:00:00Z",
			},
		},
	}
	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:                  &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL},
		HTTPClient:              qs.server.Client(),
		PrefsStore:              store,
		DesktopVersion:          "desktop/v0.2.0",
		UpdateQueuePollInterval: 20 * time.Millisecond,
	})
	require.NoError(t, err)

	svc.StartPolling(t.Context(), 50*time.Millisecond)
	t.Cleanup(svc.StopPolling)

	select {
	case rep := <-reported:
		assert.Equal(t, "upd-poller-start", rep.ID)
		assert.Equal(t, "completed", rep.Status)
	case <-time.After(2 * time.Second):
		require.Fail(t, "timed out waiting for poller reconciliation report")
	}

	require.Eventually(t, func() bool {
		return svc.GetPreferences().PendingDesktopUpdate == nil
	}, 2*time.Second, 10*time.Millisecond)

	svc.StopPolling()
}

func TestUpdateQueue_CoreOnlyAndHelpers(t *testing.T) {
	t.Parallel()

	qs := newRecordedQueueServer(t)
	qs.pendingReq = &SystemUpdateRequest{ID: "upd-core-1", Action: systemUpdateActionCore, Status: "pending"}
	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:     &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL},
		HTTPClient: qs.server.Client(),
	})
	require.NoError(t, err)

	svc.pollUpdateQueueOnce(t.Context())
	reports := qs.snapshotReports()
	require.Len(t, reports, 1)
	assert.Equal(t, "completed", reports[0].Status)
	require.NotNil(t, reports[0].CorePinResult)
	assert.Equal(t, 1, reports[0].PendingCheckpoints)
	assert.Contains(t, reports[0].Summary, "ccc3333")
	assert.Contains(t, reports[0].Summary, "1 checkpoint(s) remaining")

	assert.Equal(t, "Updated VM runtime to vm/v0.2.0", formatVMUpdateSummary(true, "vm/v0.2.0"))
	assert.Equal(t, "Updated VM runtime", formatVMUpdateSummary(true, ""))
	assert.Equal(t, "Aerial Core is already up to date", formatCoreUpToDateSummary(""))
	assert.Equal(t, "Aerial Core is already up to date at aaa1111", formatCoreUpToDateSummary("aaa11112222"))
	assert.Equal(t, "Updated Aerial Core pin", formatCorePinResultSummary(CorePinUpdateResult{Updated: true}))
	assert.Equal(t, "Aerial Core is already up to date at aaa1111", formatCorePinResultSummary(CorePinUpdateResult{Updated: false, CurrentCommit: "aaa1111"}))

	// Post-relaunch reconciliation requires running version to match target version.
	mismatch := buildPendingDesktopUpdateReport(PendingDesktopUpdate{RequestID: "r1", Version: "desktop/v0.2.0"}, "", "desktop/v0.1.0")
	assert.Equal(t, systemUpdateStatusFailed, mismatch.Status)
	assert.Contains(t, mismatch.Error, "did not take effect")
	missingTarget := buildPendingDesktopUpdateReport(PendingDesktopUpdate{RequestID: "r2"}, "", "desktop/v0.2.0")
	assert.Equal(t, systemUpdateStatusFailed, missingTarget.Status)
	assert.Contains(t, missingTarget.Error, "did not record a target version")
	prefixedMatch := buildPendingDesktopUpdateReport(PendingDesktopUpdate{RequestID: "r3", Version: "desktop/v0.2.0"}, "", "v0.2.0")
	assert.Equal(t, systemUpdateStatusCompleted, prefixedMatch.Status)
	assert.Equal(t, "Updated Desktop app to v0.2.0", prefixedMatch.Summary)
}

func TestUpdateQueue_UpdateVMAndCoreResults(t *testing.T) {
	t.Parallel()

	t.Run("update_vm up to date and fetch error", func(t *testing.T) {
		t.Parallel()

		qs := newRecordedQueueServer(t)
		qs.pendingReq = &SystemUpdateRequest{ID: "upd-vm-noop", Action: systemUpdateActionVM, Status: "pending"}
		fetcher := &fakeUnifiedUpdateFetcher{
			vmInfo: installer.VMUpdateInfo{CurrentVersion: "vm/v0.2.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: false},
		}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:         &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL},
			Fetcher:        fetcher,
			HTTPClient:     qs.server.Client(),
			ReleaseVersion: "latest",
			ImageDir:       t.TempDir(),
		})
		require.NoError(t, err)

		svc.pollUpdateQueueOnce(t.Context())
		reports := qs.snapshotReports()
		require.Len(t, reports, 1)
		assert.Equal(t, "completed", reports[0].Status)
		assert.Equal(t, "VM runtime is already up to date", reports[0].Summary)

		qs.mu.Lock()
		qs.pendingReq = &SystemUpdateRequest{ID: "upd-vm-check-err", Action: systemUpdateActionVM, Status: "pending"}
		qs.mu.Unlock()
		fetcher.vmErr = errors.New("vm feed offline")
		svc.pollUpdateQueueOnce(t.Context())
		reports = qs.snapshotReports()
		require.Len(t, reports, 2)
		assert.Equal(t, "failed", reports[1].Status)
		assert.Contains(t, reports[1].Error, "vm feed offline")
	})

	t.Run("update_core up to date, unavailable, and apply failure", func(t *testing.T) {
		t.Parallel()

		qs := newRecordedQueueServer(t)
		qs.coreInfoBody = `{"available":true,"pinned":true,"current_commit":"aaa1111","latest_commit":"aaa1111","update_available":false}`
		qs.pendingReq = &SystemUpdateRequest{ID: "upd-core-noop", Action: systemUpdateActionCore, Status: "pending"}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:     &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL},
			HTTPClient: qs.server.Client(),
		})
		require.NoError(t, err)

		svc.pollUpdateQueueOnce(t.Context())
		reports := qs.snapshotReports()
		require.Len(t, reports, 1)
		assert.Equal(t, "completed", reports[0].Status)
		assert.Equal(t, "Aerial Core is already up to date at aaa1111", reports[0].Summary)

		qs.mu.Lock()
		qs.coreInfoBody = `{"available":false}`
		qs.pendingReq = &SystemUpdateRequest{ID: "upd-core-unavail", Action: systemUpdateActionCore, Status: "pending"}
		qs.mu.Unlock()
		svc.pollUpdateQueueOnce(t.Context())
		reports = qs.snapshotReports()
		require.Len(t, reports, 2)
		assert.Equal(t, "failed", reports[1].Status)
		assert.Contains(t, reports[1].Error, "unavailable")

		qs.mu.Lock()
		qs.coreInfoBody = `{"available":true,"pinned":true,"current_commit":"aaa1111","latest_commit":"bbb2222","update_available":true}`
		qs.coreStatus = http.StatusBadGateway
		qs.pendingReq = &SystemUpdateRequest{ID: "upd-core-err", Action: systemUpdateActionCore, Status: "pending"}
		qs.mu.Unlock()
		svc.pollUpdateQueueOnce(t.Context())
		reports = qs.snapshotReports()
		require.Len(t, reports, 3)
		assert.Equal(t, "failed", reports[2].Status)
		assert.Contains(t, reports[2].Error, "core update failed")
	})

	t.Run("update_desktop standalone launch persists pending and reports running", func(t *testing.T) {
		t.Parallel()

		root := t.TempDir()
		appDir := filepath.Join(root, "Aerial.app")
		require.NoError(t, os.MkdirAll(appDir, 0o755))

		qs := newRecordedQueueServer(t)
		qs.pendingReq = &SystemUpdateRequest{ID: "upd-desk-launch", Action: systemUpdateActionDesktop, Status: "pending"}
		updater := &fakeSelfUpdater{createStage: true}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver: &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL},
			Fetcher: &fakeUnifiedUpdateFetcher{
				desktopInfo: installer.DesktopUpdateInfo{
					CurrentVersion:  "desktop/v0.1.0",
					LatestVersion:   "desktop/v0.2.0",
					UpdateAvailable: true,
				},
			},
			HTTPClient:     qs.server.Client(),
			PrefsStore:     &hookPrefsStore{},
			SelfUpdater:    updater,
			AppBundlePath:  appDir,
			DesktopVersion: "desktop/v0.1.0",
		})
		require.NoError(t, err)
		t.Cleanup(func() {
			if updater.spawnedArgs.StageDir != "" {
				_ = os.RemoveAll(updater.spawnedArgs.StageDir)
			}
			if updater.spawnedArgs.BackupDir != "" {
				_ = os.RemoveAll(updater.spawnedArgs.BackupDir)
			}
		})
		svc.SetForceQuitter(func() {})

		svc.pollUpdateQueueOnce(t.Context())
		reports := qs.snapshotReports()
		require.Len(t, reports, 1)
		assert.Equal(t, "running", reports[0].Status)
		assert.Contains(t, reports[0].Summary, "desktop/v0.2.0")
		require.NotNil(t, svc.GetPreferences().PendingDesktopUpdate)
	})

	t.Run("update_all completes when desktop up to date", func(t *testing.T) {
		t.Parallel()

		qs := newRecordedQueueServer(t)
		qs.pendingReq = &SystemUpdateRequest{ID: "upd-all-done", Action: systemUpdateActionAll, Status: "pending"}
		fetcher := &fakeUnifiedUpdateFetcher{
			vmInfo:      installer.VMUpdateInfo{CurrentVersion: "vm/v0.2.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: false},
			desktopInfo: installer.DesktopUpdateInfo{CurrentVersion: "desktop/v0.2.0", LatestVersion: "desktop/v0.2.0", UpdateAvailable: false},
		}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:         &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL},
			Fetcher:        fetcher,
			HTTPClient:     qs.server.Client(),
			PrefsStore:     &hookPrefsStore{},
			SelfUpdater:    &fakeSelfUpdater{},
			AppBundlePath:  filepath.Join(t.TempDir(), "Aerial.app"),
			DesktopVersion: "desktop/v0.2.0",
			ReleaseVersion: "latest",
			ImageDir:       t.TempDir(),
		})
		require.NoError(t, err)
		svc.SetForceQuitter(func() {})

		svc.pollUpdateQueueOnce(t.Context())
		reports := qs.snapshotReports()
		require.Len(t, reports, 3)
		assert.Equal(t, "completed", reports[2].Status)
		assert.Contains(t, reports[2].Summary, "VM runtime is already up to date")
		assert.Contains(t, reports[2].Summary, "Desktop app is already up to date")
	})

	t.Run("update_all skips unsupported desktop, fails on real desktop error, and standalone update_desktop still fails", func(t *testing.T) {
		t.Parallel()

		fetcher := &fakeUnifiedUpdateFetcher{
			vmInfo:      installer.VMUpdateInfo{CurrentVersion: "vm/v0.2.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: false},
			desktopInfo: installer.DesktopUpdateInfo{CurrentVersion: "desktop/v0.2.0", LatestVersion: "desktop/v0.2.0", UpdateAvailable: false},
		}

		// When self-update is unsupported, update_all skips the desktop step and reports completed.
		qsSkip := newRecordedQueueServer(t)
		qsSkip.pendingReq = &SystemUpdateRequest{ID: "upd-all-skip", Action: systemUpdateActionAll, Status: "pending"}
		svcSkip, err := NewDesktopService(DesktopServiceConfig{
			Driver:         &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qsSkip.server.URL},
			Fetcher:        fetcher,
			HTTPClient:     qsSkip.server.Client(),
			PrefsStore:     &hookPrefsStore{},
			DesktopVersion: "desktop/v0.2.0",
			ReleaseVersion: "latest",
			ImageDir:       t.TempDir(),
		})
		require.NoError(t, err)
		svcSkip.pollUpdateQueueOnce(t.Context())
		reportsSkip := qsSkip.snapshotReports()
		require.Len(t, reportsSkip, 3)
		assert.Equal(t, "completed", reportsSkip[2].Status)
		assert.Contains(t, reportsSkip[2].Summary, "skipped (not supported")

		// Real desktop update failure inside update_all still reports failed.
		root := t.TempDir()
		appDir := filepath.Join(root, "Aerial.app")
		require.NoError(t, os.MkdirAll(appDir, 0o755))
		qsRealErr := newRecordedQueueServer(t)
		qsRealErr.pendingReq = &SystemUpdateRequest{ID: "upd-all-sign-err", Action: systemUpdateActionAll, Status: "pending"}
		svcRealErr, err := NewDesktopService(DesktopServiceConfig{
			Driver: &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qsRealErr.server.URL},
			Fetcher: &fakeUnifiedUpdateFetcher{
				vmInfo:      installer.VMUpdateInfo{CurrentVersion: "vm/v0.2.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: false},
				desktopInfo: installer.DesktopUpdateInfo{CurrentVersion: "desktop/v0.1.0", LatestVersion: "desktop/v0.2.0", UpdateAvailable: true},
			},
			HTTPClient:     qsRealErr.server.Client(),
			PrefsStore:     &hookPrefsStore{},
			SelfUpdater:    &fakeSelfUpdater{createStage: true, signErr: errors.New("codesign failed")},
			AppBundlePath:  appDir,
			DesktopVersion: "desktop/v0.1.0",
			ReleaseVersion: "latest",
			ImageDir:       t.TempDir(),
		})
		require.NoError(t, err)
		svcRealErr.SetForceQuitter(func() {})
		svcRealErr.pollUpdateQueueOnce(t.Context())
		reportsRealErr := qsRealErr.snapshotReports()
		require.Len(t, reportsRealErr, 3)
		assert.Equal(t, "failed", reportsRealErr[2].Status)
		assert.Contains(t, reportsRealErr[2].Error, "codesign failed")

		// Standalone update_desktop still fails when self-update is unsupported.
		qsDesk := newRecordedQueueServer(t)
		qsDesk.pendingReq = &SystemUpdateRequest{ID: "upd-desk-unsupported", Action: systemUpdateActionDesktop, Status: "pending"}
		svcDesk, err := NewDesktopService(DesktopServiceConfig{
			Driver:         &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qsDesk.server.URL},
			HTTPClient:     qsDesk.server.Client(),
			PrefsStore:     &hookPrefsStore{},
			DesktopVersion: "desktop/v0.2.0",
		})
		require.NoError(t, err)
		svcDesk.pollUpdateQueueOnce(t.Context())
		reportsDesk := qsDesk.snapshotReports()
		require.Len(t, reportsDesk, 1)
		assert.Equal(t, "failed", reportsDesk[0].Status)
		assert.Contains(t, reportsDesk[0].Error, "not supported")
	})

	t.Run("retries unsent terminal report before fetching new work without rerunning update", func(t *testing.T) {
		t.Parallel()

		qs := newRecordedQueueServer(t)
		qs.pendingReq = &SystemUpdateRequest{ID: "upd-core-retry", Action: systemUpdateActionCore, Status: "pending"}
		qs.reportStatus = http.StatusBadGateway
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:     &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL},
			HTTPClient: qs.server.Client(),
		})
		require.NoError(t, err)

		// First poll executes Core update once; terminal report gets 502 and is queued for retry.
		svc.pollUpdateQueueOnce(t.Context())
		qs.mu.Lock()
		assert.Equal(t, 1, qs.corePostHits)
		assert.Equal(t, 1, qs.pendingHits)
		qs.mu.Unlock()
		require.NotNil(t, svc.getPendingReport())

		// While report still fails with 502, poller retries report and does NOT fetch new work or rerun Core.
		svc.pollUpdateQueueOnce(t.Context())
		qs.mu.Lock()
		assert.Equal(t, 1, qs.corePostHits)
		assert.Equal(t, 1, qs.pendingHits)
		qs.mu.Unlock()
		assert.Len(t, qs.snapshotReports(), 2)
		require.NotNil(t, svc.getPendingReport())

		// Once setup-wizard recovers (200 OK), poller flushes report, clears retry state, and resumes polling.
		qs.mu.Lock()
		qs.reportStatus = http.StatusOK
		qs.pendingReq = nil
		qs.mu.Unlock()
		svc.pollUpdateQueueOnce(t.Context())
		assert.Nil(t, svc.getPendingReport())
		qs.mu.Lock()
		assert.Equal(t, 1, qs.corePostHits)
		assert.Equal(t, 2, qs.pendingHits)
		qs.mu.Unlock()
		reports := qs.snapshotReports()
		require.Len(t, reports, 3)
		assert.Equal(t, "completed", reports[2].Status)
		require.NotNil(t, reports[2].CorePinResult)
		assert.Equal(t, 1, reports[2].PendingCheckpoints)
	})

	t.Run("renews lease and host heartbeat while update step executes", func(t *testing.T) {
		t.Parallel()

		qs := newRecordedQueueServer(t)
		qs.pendingReq = &SystemUpdateRequest{ID: "upd-hb-1", Action: systemUpdateActionVM, Status: "pending"}

		hbSeen := make(chan struct{}, 1)
		qs.onReport = func(r SystemUpdateReportRequest) {
			if r.Status == systemUpdateStatusRunning && r.Summary == "" {
				select {
				case hbSeen <- struct{}{}:
				default:
				}
			}
		}

		fetchDone := make(chan struct{})
		releaseFetch := make(chan struct{})
		fetcher := &fakeUnifiedUpdateFetcher{
			vmInfo:      installer.VMUpdateInfo{CurrentVersion: "vm/v0.1.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: true},
			resolvedTag: "vm/v0.2.0",
			onFetch: func() {
				close(fetchDone)
				<-releaseFetch
			},
		}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:                       &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL},
			Fetcher:                      fetcher,
			HTTPClient:                   qs.server.Client(),
			ReleaseVersion:               "latest",
			ImageDir:                     t.TempDir(),
			UpdateQueueHeartbeatInterval: 15 * time.Millisecond,
		})
		require.NoError(t, err)

		pollDone := make(chan struct{})
		go func() {
			defer close(pollDone)
			svc.pollUpdateQueueOnce(t.Context())
		}()

		<-fetchDone
		select {
		case <-hbSeen:
		case <-time.After(2 * time.Second):
			require.Fail(t, "timed out waiting for lease-renewal heartbeat during update execution")
		}
		// Host heartbeat also ran via /pending while executing.
		require.Eventually(t, func() bool {
			qs.mu.Lock()
			defer qs.mu.Unlock()
			return qs.pendingHits >= 2
		}, 2*time.Second, 10*time.Millisecond)

		close(releaseFetch)
		<-pollDone

		reports := qs.snapshotReports()
		require.NotEmpty(t, reports)
		assert.Equal(t, "completed", reports[len(reports)-1].Status)
	})

	t.Run("defends against disallowed claimed action, empty request ID, and 409 conflict", func(t *testing.T) {
		t.Parallel()

		qs := newRecordedQueueServer(t)
		qs.pendingReq = &SystemUpdateRequest{ID: "upd-tampered", Action: systemUpdateActionVM, Status: "pending"}
		qs.claimOverride = &SystemUpdateRequest{ID: "upd-tampered", Action: "shell_exec", Status: "running"}
		store := &hookPrefsStore{}
		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver:     &fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL},
			HTTPClient: qs.server.Client(),
			PrefsStore: store,
		})
		require.NoError(t, err)

		svc.pollUpdateQueueOnce(t.Context())
		reports := qs.snapshotReports()
		require.Len(t, reports, 1)
		assert.Equal(t, "failed", reports[0].Status)
		assert.Contains(t, reports[0].Error, "disallowed update action")

		// Empty RequestID in PendingDesktopUpdate is cleared cleanly without reporting.
		require.NoError(t, svc.setPendingDesktopUpdate(&PendingDesktopUpdate{RequestID: "   "}))
		qs.mu.Lock()
		qs.pendingReq = nil
		qs.claimOverride = nil
		qs.reports = nil
		qs.mu.Unlock()
		svc.pollUpdateQueueOnce(t.Context())
		assert.Nil(t, svc.GetPreferences().PendingDesktopUpdate)
		assert.Empty(t, qs.snapshotReports())

		// 409 Conflict during reconciliation clears stale PendingDesktopUpdate.
		require.NoError(t, svc.setPendingDesktopUpdate(&PendingDesktopUpdate{RequestID: "upd-409"}))
		qs.mu.Lock()
		qs.reportStatus = http.StatusConflict
		qs.mu.Unlock()
		svc.pollUpdateQueueOnce(t.Context())
		assert.Nil(t, svc.GetPreferences().PendingDesktopUpdate)
	})
}

type pruningVMDriver struct {
	fakeVMDriver
	mu           sync.Mutex
	pruneCalls   int
	pruneErr     error
	pruneHasDL   bool
	bootstrapped int
	onPrune      func()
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
	p.mu.Unlock()
	return nil
}

func (p *pruningVMDriver) pruneState() (int, bool, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.pruneCalls, p.pruneHasDL, p.bootstrapped
}

func TestUpdateQueue_PruneDiskBeforeUpdateAllRunsOnce(t *testing.T) {
	t.Parallel()
	qs := newRecordedQueueServer(t)
	qs.pendingReq = &SystemUpdateRequest{ID: "upd-all-prune", Action: systemUpdateActionAll, Status: "pending"}
	var mu sync.Mutex
	var order []string
	record := func(step string) { mu.Lock(); order = append(order, step); mu.Unlock() }
	qs.onCore = func() { record("core") }
	drv := &pruningVMDriver{fakeVMDriver: fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL}, onPrune: func() { record("prune") }}
	fetcher := &fakeUnifiedUpdateFetcher{vmInfo: installer.VMUpdateInfo{CurrentVersion: "vm/v0.1.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: true}, resolvedTag: "vm/v0.2.0", onFetch: func() { record("vm") }}
	svc, err := NewDesktopService(DesktopServiceConfig{Driver: drv, Fetcher: fetcher, HTTPClient: qs.server.Client(), ReleaseVersion: "latest", ImageDir: t.TempDir()})
	require.NoError(t, err)
	svc.pollUpdateQueueOnce(t.Context())
	calls, hasDL, bootstraps := drv.pruneState()
	assert.Equal(t, []any{1, true, 0}, []any{calls, hasDL, bootstraps})
	assert.Equal(t, []string{"prune", "vm", "core"}, order)
	require.Len(t, qs.snapshotReports(), 3)
	assert.Equal(t, systemUpdateStatusCompleted, qs.snapshotReports()[2].Status)
}

const testCoreNoop = `{"available":true,"pinned":true,"current_commit":"aaa1111","latest_commit":"aaa1111","update_available":false}`
const testCoreUpd = `{"available":true,"pinned":true,"current_commit":"aaa1111","latest_commit":"bbb2222","update_available":true}`

func TestUpdateQueue_PruneDiskStandaloneAndErrorResilience(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, action, coreInfo string
		vmUpd, wantWarn        bool
		pruneErr               error
		wantPrunes, wantPosts  int
	}{
		{"update_vm prunes when available", systemUpdateActionVM, testCoreNoop, true, false, nil, 1, 0},
		{"update_vm skips when up to date", systemUpdateActionVM, testCoreNoop, false, false, nil, 0, 0},
		{"update_core prunes when available", systemUpdateActionCore, testCoreUpd, false, false, nil, 1, 1},
		{"update_core skips when up to date", systemUpdateActionCore, testCoreNoop, false, false, nil, 0, 0},
		{"update_core continues on prune error", systemUpdateActionCore, testCoreUpd, false, true, errors.New("ssh hiccup"), 1, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			qs := newRecordedQueueServer(t)
			qs.pendingReq = &SystemUpdateRequest{ID: "upd-prune", Action: tc.action, Status: "pending"}
			qs.coreInfoBody = tc.coreInfo
			drv := &pruningVMDriver{fakeVMDriver: fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: qs.server.URL}, pruneErr: tc.pruneErr}
			fetcher := &fakeUnifiedUpdateFetcher{vmInfo: installer.VMUpdateInfo{CurrentVersion: "vm/v0.1.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: tc.vmUpd}, resolvedTag: "vm/v0.2.0"}
			svc, err := NewDesktopService(DesktopServiceConfig{Driver: drv, Fetcher: fetcher, HTTPClient: qs.server.Client(), ReleaseVersion: "latest", ImageDir: t.TempDir()})
			require.NoError(t, err)
			svc.pollUpdateQueueOnce(t.Context())
			calls, _, bootstraps := drv.pruneState()
			assert.Equal(t, []int{tc.wantPrunes, 0}, []int{calls, bootstraps})
			qs.mu.Lock()
			assert.Equal(t, tc.wantPosts, qs.corePostHits)
			qs.mu.Unlock()
			require.Len(t, qs.snapshotReports(), 1)
			assert.Equal(t, systemUpdateStatusCompleted, qs.snapshotReports()[0].Status)
			logs := strings.Join(svc.snapshotActivityLogs(), "\n")
			assert.Equal(t, tc.wantPrunes > 0, strings.Contains(logs, "Clearing stale VM caches before update..."))
			assert.Equal(t, tc.wantWarn, strings.Contains(logs, "Warning: VM cache cleanup failed (continuing update): ssh hiccup"))
		})
	}
}

func TestApplyClusterUpdates_PruneDiskBehavior(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name, coreInfo            string
		vmUpd, legacyFirst        bool
		pruneErr                  error
		wantPrunes, wantBootstrap int
	}{
		{"skips when up to date", testCoreNoop, false, false, nil, 0, 0},
		{"prunes once for runtime and core", testCoreUpd, true, false, nil, 1, 0},
		{"prunes once for core with prune error", testCoreUpd, false, false, errors.New("prune failed"), 1, 0},
		{"prunes once before legacy bootstrap and core", testCoreUpd, false, true, nil, 1, 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var getHits atomic.Int32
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
				w.Header().Set("Content-Type", "application/json")
				_, err := w.Write([]byte(`{"updated":true,"current_commit":"aaa1111","latest_commit":"bbb2222"}`))
				assert.NoError(t, err)
			}))
			t.Cleanup(srv.Close)
			drv := &pruningVMDriver{fakeVMDriver: fakeVMDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: srv.URL}, pruneErr: tc.pruneErr}
			fetcher := &fakeUnifiedUpdateFetcher{vmInfo: installer.VMUpdateInfo{CurrentVersion: "vm/v0.1.0", LatestVersion: "vm/v0.2.0", UpdateAvailable: tc.vmUpd}, resolvedTag: "vm/v0.2.0"}
			svc, err := NewDesktopService(DesktopServiceConfig{Driver: drv, Fetcher: fetcher, HTTPClient: srv.Client(), ReleaseVersion: "latest", ImageDir: t.TempDir()})
			require.NoError(t, err)
			_, err = svc.ApplyClusterUpdates(t.Context())
			require.NoError(t, err)
			calls, _, bootstraps := drv.pruneState()
			assert.Equal(t, []int{tc.wantPrunes, tc.wantBootstrap}, []int{calls, bootstraps})
		})
	}
}
