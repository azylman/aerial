package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/apps/desktop/internal/installer"
	"github.com/azylman/aerial/apps/desktop/internal/vm"
)

type fakeBootstrapDriver struct {
	*fakeRefreshDriver
	bootstrapCalled bool
	bootstrapErr    error
	resumeCalled    bool
	resumeErr       error
	onBootstrap     func()
}

func (f *fakeBootstrapDriver) BootstrapLegacySetupWizard(_ context.Context) error {
	f.bootstrapCalled = true
	if f.onBootstrap != nil {
		f.onBootstrap()
	}
	return f.bootstrapErr
}

func (f *fakeBootstrapDriver) ResumeCoreReconciliation(_ context.Context) error {
	f.resumeCalled = true
	return f.resumeErr
}

func TestCLI_Update_CheckLegacyWizardGraceful(t *testing.T) {
	t.Parallel()

	srv404 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/updates/core-pin", r.URL.Path)
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("404 page not found"))
	}))
	t.Cleanup(srv404.Close)

	drv := &fakeRefreshDriver{fakeDriver: &fakeDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: srv404.URL + "/"}}
	baseFetcher := &fakeImageFetcher{path: "/tmp/img.qcow2"}
	checkingFetcher := &fakeCheckingImageFetcher{
		fakeImageFetcher: baseFetcher,
		checkInfo:        installer.VMUpdateInfo{CurrentVersion: "v0.8.0", LatestVersion: "v0.9.0", UpdateAvailable: true},
	}
	h := newTestCLIWithRefreshDriver(t, drv, baseFetcher)
	h.cli.imageFetcher = checkingFetcher
	h.cli.httpClient = srv404.Client()

	require.NoError(t, h.cli.saveConfig(PersistedConfig{WizardBind: "127.0.0.1", Profile: "standard", VMReleaseVersion: "v0.8.0", Applied: true}))
	require.NoError(t, h.cli.Run(t.Context(), []string{"update", "--check"}))

	out := h.stdout.String()
	assert.Contains(t, out, "VM Runtime: update available (v0.8.0 -> v0.9.0)")
	assert.Contains(t, out, "Aerial Core: legacy setup-wizard (will bootstrap automatically on 'aerial update')")

	// Non-404 errors must still propagate.
	srv500 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("server error"))
	}))
	t.Cleanup(srv500.Close)
	drv.wizardURL = srv500.URL + "/"
	err := h.cli.Run(t.Context(), []string{"update", "--check", "--core"})
	require.ErrorContains(t, err, "HTTP 500")
}

func TestCLI_Update_LegacyWizardAutoBootstraps(t *testing.T) {
	t.Parallel()

	var (
		bootstrapped atomic.Bool
		getCalls     int
		postCalled   bool
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/updates/core-pin", r.URL.Path)
		switch r.Method {
		case http.MethodGet:
			getCalls++
			if !bootstrapped.Load() {
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte("not found"))
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(corePinUpdateInfo{
				Available:       true,
				CurrentCommit:   "1111111aaaaaaa",
				LatestCommit:    "2222222bbbbbbb",
				UpdateAvailable: true,
			})
		case http.MethodPost:
			postCalled = true
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(corePinUpdateResult{
				CurrentCommit: "1111111aaaaaaa",
				LatestCommit:  "2222222bbbbbbb",
			})
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(srv.Close)

	base := &fakeRefreshDriver{fakeDriver: &fakeDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: srv.URL + "/"}}
	drv := &fakeBootstrapDriver{
		fakeRefreshDriver: base,
		onBootstrap: func() {
			bootstrapped.Store(true)
		},
	}
	h := newTestCLI(t, base.fakeDriver, &fakeImageFetcher{path: "/tmp/img.qcow2"})
	h.cli.driverFactory = func(onLog func(string)) (vm.VMDriver, error) {
		drv.onLog = onLog
		return drv, nil
	}
	h.cli.httpClient = srv.Client()

	require.NoError(t, h.cli.Run(t.Context(), []string{"update", "--core"}))
	assert.True(t, drv.bootstrapCalled)
	assert.True(t, drv.resumeCalled)
	assert.Equal(t, 2, getCalls)
	assert.True(t, postCalled)
	assert.Contains(t, h.stdout.String(), "Detected legacy setup-wizard; bootstrapping latest setup-wizard image...")
	assert.Contains(t, h.stdout.String(), "Aerial Core updated (1111111 -> 2222222).")
}

func TestCLI_Update_LegacyWizardRetriesTransientEOFAndResumes(t *testing.T) {
	t.Parallel()

	var (
		bootstrapped atomic.Bool
		getCalls     atomic.Int32
		postCalled   atomic.Bool
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			call := getCalls.Add(1)
			if !bootstrapped.Load() {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			if call == 2 {
				hj, ok := w.(http.Hijacker)
				if ok {
					conn, _, err := hj.Hijack()
					if err == nil {
						_ = conn.Close()
						return
					}
				}
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(corePinUpdateInfo{
				Available:       true,
				CurrentCommit:   "1111111aaaaaaa",
				LatestCommit:    "2222222bbbbbbb",
				UpdateAvailable: true,
			})
		case http.MethodPost:
			postCalled.Store(true)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(corePinUpdateResult{
				CurrentCommit: "1111111aaaaaaa",
				LatestCommit:  "2222222bbbbbbb",
			})
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(srv.Close)

	base := &fakeRefreshDriver{fakeDriver: &fakeDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: srv.URL + "/"}}
	drv := &fakeBootstrapDriver{
		fakeRefreshDriver: base,
		resumeErr:         errors.New("transient resume warn"),
		onBootstrap: func() {
			bootstrapped.Store(true)
		},
	}
	h := newTestCLI(t, base.fakeDriver, &fakeImageFetcher{path: "/tmp/img.qcow2"})
	h.cli.driverFactory = func(onLog func(string)) (vm.VMDriver, error) {
		drv.onLog = onLog
		return drv, nil
	}
	h.cli.httpClient = srv.Client()

	require.NoError(t, h.cli.Run(t.Context(), []string{"update", "--core"}))
	assert.True(t, drv.bootstrapCalled)
	assert.True(t, drv.resumeCalled)
	assert.Equal(t, int32(3), getCalls.Load())
	assert.True(t, postCalled.Load())
	assert.Contains(t, h.stderr.String(), "Warning: failed to resume Flux aerial-core reconciliation")
}

func TestIsTransientCorePinError(t *testing.T) {
	t.Parallel()

	assert.False(t, isTransientCorePinError(nil))
	assert.True(t, isTransientCorePinError(errors.New("Get http://x: EOF")))
	assert.True(t, isTransientCorePinError(errors.New("read tcp: connection reset by peer")))
	assert.False(t, isTransientCorePinError(errors.New("HTTP 500: internal server error")))
}

func TestCLI_Update_LegacyWizardBootstrapErrors(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)

	t.Run("bootstrap failure is wrapped", func(t *testing.T) {
		t.Parallel()
		base := &fakeRefreshDriver{fakeDriver: &fakeDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: srv.URL + "/"}}
		drv := &fakeBootstrapDriver{fakeRefreshDriver: base, bootstrapErr: errors.New("lockfile unreachable")}
		h := newTestCLI(t, base.fakeDriver, &fakeImageFetcher{})
		h.cli.driverFactory = func(onLog func(string)) (vm.VMDriver, error) {
			drv.onLog = onLog
			return drv, nil
		}
		h.cli.httpClient = srv.Client()

		err := h.cli.Run(t.Context(), []string{"update", "--core"})
		require.ErrorContains(t, err, "bootstrap legacy setup-wizard")
		assert.ErrorContains(t, err, "lockfile unreachable")
		assert.True(t, drv.bootstrapCalled)
	})

	t.Run("driver without bootstrapper returns unsupported error", func(t *testing.T) {
		t.Parallel()
		drv := &fakeDriver{status: vm.VMStatus{State: vm.VMStateRunning}, wizardURL: srv.URL + "/"}
		h := newTestCLI(t, drv, &fakeImageFetcher{})
		h.cli.httpClient = srv.Client()

		err := h.cli.Run(t.Context(), []string{"update", "--core"})
		require.ErrorIs(t, err, errCorePinUnsupported)
	})
}
