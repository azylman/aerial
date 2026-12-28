package vm

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

func TestRenderLimaYAML_RendersPersistentDataDisk(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		vmType string
		arch   string
	}{
		{name: "vz arm64", vmType: "vz", arch: "arm64"},
		{name: "qemu amd64", vmType: "qemu", arch: "amd64"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := RenderLimaYAML(VMConfig{
				VMType:    tc.vmType,
				Arch:      tc.arch,
				ImagePath: "/tmp/aerial.qcow2",
			})
			require.NoError(t, err)

			var parsed limaTemplate
			require.NoError(t, yaml.Unmarshal(out, &parsed))
			require.Len(t, parsed.AdditionalDisks, 1)
			assert.Equal(t, limaAdditionalDisk{
				Name:       DefaultDataDiskName,
				Format:     true,
				FSType:     "ext4",
				MountPoint: DefaultDataDiskMountPoint,
			}, parsed.AdditionalDisks[0])
		})
	}
}

func TestLimaDriver_StartSkipsExistingDataDisk(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	tmpDir := t.TempDir()
	imgFile := filepath.Join(tmpDir, "aerial.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("")},
			{stdout: []byte("{\"name\":\"aerial-data\"}\n")},
			{},
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath:        "/bin/limactl",
		LimaHome:           filepath.Join(tmpDir, "lima"),
		HealthURL:          srv.URL + "/healthz",
		HealthPollInterval: 5 * time.Millisecond,
		HealthTimeout:      time.Second,
		Runner:             runner,
		HTTPClient:         srv.Client(),
		PortChecker:        func(int) error { return nil },
	})
	require.NoError(t, err)

	cfg := DefaultVMConfig()
	cfg.Arch = "arm64"
	cfg.ImagePath = imgFile
	require.NoError(t, d.Start(t.Context(), cfg))

	require.Len(t, runner.calls, 3)
	assert.Equal(t, []string{"list", "--json"}, runner.calls[0].args)
	assert.Equal(t, []string{"disk", "list", "--json"}, runner.calls[1].args)
	assert.Equal(t, "start", runner.calls[2].args[0])
}

func TestLimaDriver_ResetIgnoresNotFoundDataDisk(t *testing.T) {
	t.Parallel()

	runner := &stubRunner{
		results: []stubRunnerResult{
			{},
			{stderr: []byte(`disk "aerial-data" does not exist`), err: errors.New("exit 1")},
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath: "/bin/limactl",
		LimaHome:    t.TempDir(),
		Runner:      runner,
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(d.pendingRefreshYAMLPath(), []byte("networks: []\n"), 0o600))
	require.NoError(t, os.WriteFile(d.refreshInProgressMarkerPath(), []byte("v1\n"), 0o600))
	require.NoError(t, d.Reset(t.Context()))
	require.Len(t, runner.calls, 2)
	assert.Equal(t, []string{"disk", "delete", "--force", DefaultDataDiskName}, runner.calls[1].args)
	_, err = os.Stat(d.pendingRefreshYAMLPath())
	assert.ErrorIs(t, err, os.ErrNotExist)
	_, err = os.Stat(d.refreshInProgressMarkerPath())
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func TestLimaDriver_RefreshRuntime_NotInstalled(t *testing.T) {
	t.Parallel()

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("")},
		},
	}
	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath: "/bin/limactl",
		LimaHome:    t.TempDir(),
		Runner:      runner,
	})
	require.NoError(t, err)

	var refresher RuntimeRefresher = d
	require.NoError(t, refresher.RefreshRuntime(t.Context(), DefaultVMConfig()))
	require.Len(t, runner.calls, 1)
}

func TestLimaDriver_RefreshRuntime_Running(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	tmpDir := t.TempDir()
	limaHome := filepath.Join(tmpDir, "lima")
	instanceDir := filepath.Join(limaHome, "aerial")
	require.NoError(t, os.MkdirAll(instanceDir, 0o700))
	require.NoError(t, os.WriteFile(
		filepath.Join(instanceDir, "lima.yaml"),
		[]byte("vmType: vz\nadditionalDisks:\n  - name: aerial-data\n    format: true\n"),
		0o600,
	))
	imgFile := filepath.Join(tmpDir, "aerial-v2.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Running\"}\n")},
			{stdout: []byte("{\"name\":\"aerial-data\"}\n")},
			{stdout: []byte("mounted\n")},
			{},
			{},
			{},
			{},
			{},
		},
	}

	var stages []string
	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath:        "/bin/limactl",
		LimaHome:           limaHome,
		HealthURL:          srv.URL + "/healthz",
		HealthPollInterval: 5 * time.Millisecond,
		HealthTimeout:      time.Second,
		Runner:             runner,
		HTTPClient:         srv.Client(),
		OnProgress: func(stage, _, _ string) {
			stages = append(stages, stage)
		},
	})
	require.NoError(t, err)

	cfg := DefaultVMConfig()
	cfg.Arch = "arm64"
	cfg.ImagePath = imgFile
	require.NoError(t, d.RefreshRuntime(t.Context(), cfg))

	require.Len(t, runner.calls, 8)
	assert.NotContains(t, runner.calls[2].args[6], "while ")
	assert.Equal(t, []string{"delete", "--force", "aerial"}, runner.calls[5].args)
	assert.Equal(t, []string{"start", "--name=aerial", "--tty=false", filepath.Join(limaHome, "aerial.yaml")}, runner.calls[6].args)
	assert.Equal(t, []string{"shell", "aerial", "--", "sudo", "mountpoint", "-q", "/var/lib/rancher/k3s/server"}, runner.calls[7].args)
	assert.Equal(t, []string{"refreshing", "booting", "waiting_cluster"}, stages)
	assert.False(t, d.hasRefreshInProgressMarker())
}

func TestLimaDriver_RefreshRuntime_Stopped(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	tmpDir := t.TempDir()
	limaHome := filepath.Join(tmpDir, "lima")
	instanceDir := filepath.Join(limaHome, "aerial")
	require.NoError(t, os.MkdirAll(instanceDir, 0o700))
	require.NoError(t, os.WriteFile(
		filepath.Join(instanceDir, "lima.yaml"),
		[]byte("vmType: vz\nadditionalDisks:\n  - name: aerial-data\n    format: true\n"),
		0o600,
	))
	imgFile := filepath.Join(tmpDir, "aerial-v2.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Stopped\"}\n")},
			{stdout: []byte("{\"name\":\"aerial-data\"}\n")},
			{},
			{stdout: []byte("mounted\n")},
			{},
			{},
			{},
			{},
			{},
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath:        "/bin/limactl",
		LimaHome:           limaHome,
		HealthURL:          srv.URL + "/healthz",
		HealthPollInterval: 5 * time.Millisecond,
		HealthTimeout:      time.Second,
		Runner:             runner,
		HTTPClient:         srv.Client(),
	})
	require.NoError(t, err)

	cfg := DefaultVMConfig()
	cfg.Arch = "arm64"
	cfg.ImagePath = imgFile
	require.NoError(t, d.RefreshRuntime(t.Context(), cfg))

	require.Len(t, runner.calls, 9)
	assert.Equal(t, []string{"start", "--tty=false", "aerial"}, runner.calls[2].args)
	assert.Contains(t, runner.calls[3].args[6], "while [ \"$i\" -lt 30 ]")
	assert.Equal(t, []string{"delete", "--force", "aerial"}, runner.calls[6].args)
	assert.Equal(t, []string{"start", "--name=aerial", "--tty=false", filepath.Join(limaHome, "aerial.yaml")}, runner.calls[7].args)
	assert.Equal(t, []string{"shell", "aerial", "--", "sudo", "mountpoint", "-q", "/var/lib/rancher/k3s/server"}, runner.calls[8].args)
	assert.False(t, d.hasRefreshInProgressMarker())
}

func TestLimaDriver_RefreshRuntime_MissingDataDiskAbortsWithoutDelete(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	limaHome := filepath.Join(tmpDir, "lima")
	instanceDir := filepath.Join(limaHome, "aerial")
	require.NoError(t, os.MkdirAll(instanceDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(instanceDir, "lima.yaml"), []byte("vmType: vz\n"), 0o600))

	imgFile := filepath.Join(tmpDir, "aerial-v2.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Running\"}\n")},
			{stdout: []byte("")},
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath: "/bin/limactl",
		LimaHome:    limaHome,
		Runner:      runner,
	})
	require.NoError(t, err)

	cfg := DefaultVMConfig()
	cfg.Arch = "arm64"
	cfg.ImagePath = imgFile
	err = d.RefreshRuntime(t.Context(), cfg)
	require.ErrorContains(t, err, "persistent data disk \"aerial-data\" does not exist")

	require.Len(t, runner.calls, 2)
	assert.Equal(t, []string{"list", "--json"}, runner.calls[0].args)
	assert.Equal(t, []string{"disk", "list", "--json"}, runner.calls[1].args)
}

func TestLimaDriver_RefreshRuntime_DataDiskListFailureAbortsWithoutDelete(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	limaHome := filepath.Join(tmpDir, "lima")
	imgFile := filepath.Join(tmpDir, "aerial-v2.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Running\"}\n")},
			{stderr: []byte("disk list failed"), err: errors.New("exit 1")},
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath: "/bin/limactl",
		LimaHome:    limaHome,
		Runner:      runner,
	})
	require.NoError(t, err)

	cfg := DefaultVMConfig()
	cfg.Arch = "arm64"
	cfg.ImagePath = imgFile
	err = d.RefreshRuntime(t.Context(), cfg)
	require.ErrorContains(t, err, "disk list --json")

	require.Len(t, runner.calls, 2)
}

func TestLimaDriver_RefreshRuntime_UnattachedDataDiskAbortsWithoutDelete(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	limaHome := filepath.Join(tmpDir, "lima")
	instanceDir := filepath.Join(limaHome, "aerial")
	require.NoError(t, os.MkdirAll(instanceDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(instanceDir, "lima.yaml"), []byte("vmType: vz\n"), 0o600))

	imgFile := filepath.Join(tmpDir, "aerial-v2.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Stopped\"}\n")},
			{stdout: []byte("{\"name\":\"aerial-data\"}\n")},
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath: "/bin/limactl",
		LimaHome:    limaHome,
		Runner:      runner,
	})
	require.NoError(t, err)

	cfg := DefaultVMConfig()
	cfg.Arch = "arm64"
	cfg.ImagePath = imgFile
	err = d.RefreshRuntime(t.Context(), cfg)
	require.ErrorContains(t, err, "does not attach persistent data disk \"aerial-data\"")
	require.Len(t, runner.calls, 2)
}

func TestLimaDriver_RefreshRuntime_UnmountedDataDiskAbortsWithoutDelete(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	limaHome := filepath.Join(tmpDir, "lima")
	instanceDir := filepath.Join(limaHome, "aerial")
	require.NoError(t, os.MkdirAll(instanceDir, 0o700))
	require.NoError(t, os.WriteFile(
		filepath.Join(instanceDir, "lima.yaml"),
		[]byte("vmType: vz\nadditionalDisks:\n  - name: aerial-data\n    format: true\n"),
		0o600,
	))
	imgFile := filepath.Join(tmpDir, "aerial-v2.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Running\"}\n")},
			{stdout: []byte("{\"name\":\"aerial-data\"}\n")},
			{stdout: []byte("unmounted\n")},
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath: "/bin/limactl",
		LimaHome:    limaHome,
		Runner:      runner,
	})
	require.NoError(t, err)

	cfg := DefaultVMConfig()
	cfg.Arch = "arm64"
	cfg.ImagePath = imgFile
	err = d.RefreshRuntime(t.Context(), cfg)
	require.ErrorContains(t, err, "not actively mounted")
	require.Len(t, runner.calls, 3)
}

func TestLimaDriver_RefreshRuntime_DataDiskVerifyErrorAbortsWithoutDelete(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	limaHome := filepath.Join(tmpDir, "lima")
	instanceDir := filepath.Join(limaHome, "aerial")
	require.NoError(t, os.MkdirAll(instanceDir, 0o700))
	require.NoError(t, os.WriteFile(
		filepath.Join(instanceDir, "lima.yaml"),
		[]byte("vmType: vz\nadditionalDisks:\n  - name: aerial-data\n    format: true\n"),
		0o600,
	))
	imgFile := filepath.Join(tmpDir, "aerial-v2.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Running\"}\n")},
			{stdout: []byte("{\"name\":\"aerial-data\"}\n")},
			{stderr: []byte("ssh failed"), err: errors.New("exit 255")},
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath: "/bin/limactl",
		LimaHome:    limaHome,
		Runner:      runner,
	})
	require.NoError(t, err)

	cfg := DefaultVMConfig()
	cfg.Arch = "arm64"
	cfg.ImagePath = imgFile
	err = d.RefreshRuntime(t.Context(), cfg)
	require.ErrorContains(t, err, "verify persistent data disk mount state")
	require.Len(t, runner.calls, 3)
}

func TestLimaDriver_RefreshRuntime_StoppedStartFailureAbortsWithoutDelete(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	limaHome := filepath.Join(tmpDir, "lima")
	instanceDir := filepath.Join(limaHome, "aerial")
	require.NoError(t, os.MkdirAll(instanceDir, 0o700))
	require.NoError(t, os.WriteFile(
		filepath.Join(instanceDir, "lima.yaml"),
		[]byte("vmType: vz\nadditionalDisks:\n  - name: aerial-data\n    format: true\n"),
		0o600,
	))
	imgFile := filepath.Join(tmpDir, "aerial-v2.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Stopped\"}\n")},
			{stdout: []byte("{\"name\":\"aerial-data\"}\n")},
			{stderr: []byte("start failed"), err: errors.New("exit 1")},
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath: "/bin/limactl",
		LimaHome:    limaHome,
		Runner:      runner,
	})
	require.NoError(t, err)

	cfg := DefaultVMConfig()
	cfg.Arch = "arm64"
	cfg.ImagePath = imgFile
	err = d.RefreshRuntime(t.Context(), cfg)
	require.ErrorContains(t, err, "start --tty=false aerial")
	require.Len(t, runner.calls, 3)
}

func TestLimaDriver_RefreshRuntime_RetryAfterFailedReplacementSkipsProbeAndRecovers(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	tmpDir := t.TempDir()
	limaHome := filepath.Join(tmpDir, "lima")
	instanceDir := filepath.Join(limaHome, "aerial")
	require.NoError(t, os.MkdirAll(instanceDir, 0o700))
	require.NoError(t, os.WriteFile(
		filepath.Join(instanceDir, "lima.yaml"),
		[]byte("vmType: vz\nadditionalDisks:\n  - name: aerial-data\n    format: true\n"),
		0o600,
	))
	imgBroken := filepath.Join(tmpDir, "aerial-broken.qcow2")
	imgFixed := filepath.Join(tmpDir, "aerial-fixed.qcow2")
	require.NoError(t, os.WriteFile(imgBroken, []byte("qcow2-broken"), 0o600))
	require.NoError(t, os.WriteFile(imgFixed, []byte("qcow2-fixed"), 0o600))

	runner := &stubRunner{
		results: []stubRunnerResult{
			// First refresh verifies the running split-disk VM, replaces it, and fails post-refresh mountpoint check.
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Running\"}\n")},
			{stdout: []byte("{\"name\":\"aerial-data\"}\n")},
			{stdout: []byte("mounted\n")},
			{},
			{},
			{},
			{},
			{stderr: []byte("not a mountpoint"), err: errors.New("exit 1")},
			// Retry with a fixed image must skip start/verify/quiesce/stop on the broken replacement VM.
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Stopped\"}\n")},
			{stdout: []byte("{\"name\":\"aerial-data\"}\n")},
			{},
			{},
			{},
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath:        "/bin/limactl",
		LimaHome:           limaHome,
		HealthURL:          srv.URL + "/healthz",
		HealthPollInterval: 5 * time.Millisecond,
		HealthTimeout:      time.Second,
		Runner:             runner,
		HTTPClient:         srv.Client(),
	})
	require.NoError(t, err)

	cfg := DefaultVMConfig()
	cfg.Arch = "arm64"
	cfg.ImagePath = imgBroken
	err = d.RefreshRuntime(t.Context(), cfg)
	require.ErrorContains(t, err, "post-refresh verification failed")
	require.True(t, d.hasRefreshInProgressMarker())

	firstRunCalls := len(runner.calls)
	cfg.ImagePath = imgFixed
	require.NoError(t, d.RefreshRuntime(t.Context(), cfg))
	assert.False(t, d.hasRefreshInProgressMarker())

	retryCalls := runner.calls[firstRunCalls:]
	require.Len(t, retryCalls, 5)
	assert.Equal(t, []string{"list", "--json"}, retryCalls[0].args)
	assert.Equal(t, []string{"disk", "list", "--json"}, retryCalls[1].args)
	assert.Equal(t, []string{"delete", "--force", "aerial"}, retryCalls[2].args)
	assert.Equal(t, []string{"start", "--name=aerial", "--tty=false", filepath.Join(limaHome, "aerial.yaml")}, retryCalls[3].args)
	assert.Equal(t, []string{"shell", "aerial", "--", "sudo", "mountpoint", "-q", "/var/lib/rancher/k3s/server"}, retryCalls[4].args)
}

func TestLimaDriver_RefreshRuntime_RetryAfterHealthTimeoutQuiescesRunningVM(t *testing.T) {
	t.Parallel()

	var healthy atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if healthy.Load() {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)

	tmpDir := t.TempDir()
	limaHome := filepath.Join(tmpDir, "lima")
	instanceDir := filepath.Join(limaHome, "aerial")
	require.NoError(t, os.MkdirAll(instanceDir, 0o700))
	require.NoError(t, os.WriteFile(
		filepath.Join(instanceDir, "lima.yaml"),
		[]byte("vmType: vz\nadditionalDisks:\n  - name: aerial-data\n    format: true\n"),
		0o600,
	))
	imgFile := filepath.Join(tmpDir, "aerial-v2.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	runner := &stubRunner{
		results: []stubRunnerResult{
			// First refresh deletes old VM and starts replacement, then health check times out.
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Running\"}\n")},
			{stdout: []byte("{\"name\":\"aerial-data\"}\n")},
			{stdout: []byte("mounted\n")},
			{},
			{},
			{},
			{},
			// Second refresh sees leftover marker and a healthy, mounted running VM:
			// must verify mount, quiesce, and stop before delete.
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Running\"}\n")},
			{stdout: []byte("{\"name\":\"aerial-data\"}\n")},
			{stdout: []byte("mounted\n")},
			{},
			{},
			{},
			{},
			{},
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath:        "/bin/limactl",
		LimaHome:           limaHome,
		HealthURL:          srv.URL + "/healthz",
		HealthPollInterval: 5 * time.Millisecond,
		HealthTimeout:      30 * time.Millisecond,
		Runner:             runner,
		HTTPClient:         srv.Client(),
	})
	require.NoError(t, err)

	cfg := DefaultVMConfig()
	cfg.Arch = "arm64"
	cfg.ImagePath = imgFile
	err = d.RefreshRuntime(t.Context(), cfg)
	require.Error(t, err)
	require.True(t, d.hasRefreshInProgressMarker())

	firstRunCalls := len(runner.calls)
	healthy.Store(true)
	require.NoError(t, d.RefreshRuntime(t.Context(), cfg))
	assert.False(t, d.hasRefreshInProgressMarker())

	retryCalls := runner.calls[firstRunCalls:]
	require.Len(t, retryCalls, 8)
	assert.Equal(t, []string{"list", "--json"}, retryCalls[0].args)
	assert.Equal(t, []string{"disk", "list", "--json"}, retryCalls[1].args)
	assert.Equal(t, "shell", retryCalls[2].args[0])
	assert.Contains(t, retryCalls[2].args[6], "mountpoint -q /var/lib/rancher/k3s/server")
	assert.Equal(t, "shell", retryCalls[3].args[0])
	assert.Contains(t, retryCalls[3].args[6], "k3s-killall.sh")
	assert.Equal(t, []string{"stop", "aerial"}, retryCalls[4].args)
	assert.Equal(t, []string{"delete", "--force", "aerial"}, retryCalls[5].args)
	assert.Equal(t, []string{"start", "--name=aerial", "--tty=false", filepath.Join(limaHome, "aerial.yaml")}, retryCalls[6].args)
	assert.Equal(t, []string{"shell", "aerial", "--", "sudo", "mountpoint", "-q", "/var/lib/rancher/k3s/server"}, retryCalls[7].args)
}

func TestLimaDriver_RefreshRuntime_RetryWithMarkerAbortsOnQuiesceFailure(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	limaHome := filepath.Join(tmpDir, "lima")
	require.NoError(t, os.MkdirAll(limaHome, 0o700))
	imgFile := filepath.Join(tmpDir, "aerial-v2.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Running\"}\n")},
			{stdout: []byte("{\"name\":\"aerial-data\"}\n")},
			{stdout: []byte("mounted\n")},
			{stderr: []byte("quiesce failed"), err: errors.New("exit 1")},
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath: "/bin/limactl",
		LimaHome:    limaHome,
		Runner:      runner,
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(d.refreshInProgressMarkerPath(), []byte("v1\n"), 0o600))

	cfg := DefaultVMConfig()
	cfg.Arch = "arm64"
	cfg.ImagePath = imgFile
	err = d.RefreshRuntime(t.Context(), cfg)
	require.ErrorContains(t, err, "quiesce guest workloads")
	require.Len(t, runner.calls, 4)
	assert.True(t, d.hasRefreshInProgressMarker())
}

func TestLimaDriver_RefreshRuntime_RetryWithMarkerSkipsQuiesceWhenRunningVMUnprobeable(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	tmpDir := t.TempDir()
	limaHome := filepath.Join(tmpDir, "lima")
	require.NoError(t, os.MkdirAll(limaHome, 0o700))
	imgFile := filepath.Join(tmpDir, "aerial-fixed.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Running\"}\n")},
			{stdout: []byte("{\"name\":\"aerial-data\"}\n")},
			{stderr: []byte("ssh failed"), err: errors.New("exit 255")},
			{},
			{},
			{},
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath:        "/bin/limactl",
		LimaHome:           limaHome,
		HealthURL:          srv.URL + "/healthz",
		HealthPollInterval: 5 * time.Millisecond,
		HealthTimeout:      time.Second,
		Runner:             runner,
		HTTPClient:         srv.Client(),
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(d.refreshInProgressMarkerPath(), []byte("v1\n"), 0o600))

	cfg := DefaultVMConfig()
	cfg.Arch = "arm64"
	cfg.ImagePath = imgFile
	require.NoError(t, d.RefreshRuntime(t.Context(), cfg))
	assert.False(t, d.hasRefreshInProgressMarker())

	require.Len(t, runner.calls, 6)
	assert.Equal(t, []string{"delete", "--force", "aerial"}, runner.calls[3].args)
}

func TestLimaDriver_StartClearsRefreshMarkerOnlyWhenMounted(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	tmpDir := t.TempDir()
	limaHome := filepath.Join(tmpDir, "lima")
	require.NoError(t, os.MkdirAll(limaHome, 0o700))

	runner := &stubRunner{
		results: []stubRunnerResult{
			// First Start: health passes, mount check fails -> keep marker.
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Running\"}\n")},
			{stderr: []byte("not a mountpoint"), err: errors.New("exit 1")},
			// Second Start: health passes, mount check succeeds -> clear marker.
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Running\"}\n")},
			{},
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath:        "/bin/limactl",
		LimaHome:           limaHome,
		HealthURL:          srv.URL + "/healthz",
		HealthPollInterval: 5 * time.Millisecond,
		HealthTimeout:      time.Second,
		Runner:             runner,
		HTTPClient:         srv.Client(),
		PortChecker:        func(int) error { return nil },
	})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(d.refreshInProgressMarkerPath(), []byte("v1\n"), 0o600))

	cfg := DefaultVMConfig()
	require.NoError(t, d.Start(t.Context(), cfg))
	assert.True(t, d.hasRefreshInProgressMarker())

	require.NoError(t, d.Start(t.Context(), cfg))
	assert.False(t, d.hasRefreshInProgressMarker())
	require.Len(t, runner.calls, 4)
	assert.Equal(t, []string{"shell", "aerial", "--", "sudo", "mountpoint", "-q", "/var/lib/rancher/k3s/server"}, runner.calls[1].args)
	assert.Equal(t, []string{"shell", "aerial", "--", "sudo", "mountpoint", "-q", "/var/lib/rancher/k3s/server"}, runner.calls[3].args)
}

func TestLimaDriver_RefreshRuntime_DeleteFailureRemovesPendingRefreshYAML(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	limaHome := filepath.Join(tmpDir, "lima")
	instanceDir := filepath.Join(limaHome, "aerial")
	require.NoError(t, os.MkdirAll(instanceDir, 0o700))
	require.NoError(t, os.WriteFile(
		filepath.Join(instanceDir, "lima.yaml"),
		[]byte("vmType: vz\nadditionalDisks:\n  - name: aerial-data\n    format: true\n"),
		0o600,
	))

	imgFile := filepath.Join(tmpDir, "aerial-v2.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Stopped\"}\n")},
			{stdout: []byte("{\"name\":\"aerial-data\"}\n")},
			{},
			{stdout: []byte("mounted\n")},
			{},
			{},
			{stderr: []byte("delete failed"), err: errors.New("exit 1")},
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath: "/bin/limactl",
		LimaHome:    limaHome,
		Runner:      runner,
	})
	require.NoError(t, err)

	cfg := DefaultVMConfig()
	cfg.Arch = "arm64"
	cfg.ImagePath = imgFile
	err = d.RefreshRuntime(t.Context(), cfg)
	require.ErrorContains(t, err, "delete --force aerial")
	assert.False(t, d.hasRefreshInProgressMarker(), "must not write refresh-in-progress marker when delete fails")
	_, statErr := os.Stat(d.pendingRefreshYAMLPath())
	assert.ErrorIs(t, statErr, os.ErrNotExist, "must remove pending refresh file when delete fails")
}

func TestLimaDriver_RefreshRuntime_QuiesceFailureAbortsWithoutDelete(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	limaHome := filepath.Join(tmpDir, "lima")
	instanceDir := filepath.Join(limaHome, "aerial")
	require.NoError(t, os.MkdirAll(instanceDir, 0o700))
	require.NoError(t, os.WriteFile(
		filepath.Join(instanceDir, "lima.yaml"),
		[]byte("vmType: vz\nadditionalDisks:\n  - name: aerial-data\n    format: true\n"),
		0o600,
	))

	imgFile := filepath.Join(tmpDir, "aerial-v2.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Running\"}\n")},
			{stdout: []byte("{\"name\":\"aerial-data\"}\n")},
			{stdout: []byte("mounted\n")},
			{stderr: []byte("k3s-killall.sh failed"), err: errors.New("exit 1")},
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath: "/bin/limactl",
		LimaHome:    limaHome,
		Runner:      runner,
	})
	require.NoError(t, err)

	cfg := DefaultVMConfig()
	cfg.Arch = "arm64"
	cfg.ImagePath = imgFile
	err = d.RefreshRuntime(t.Context(), cfg)
	require.ErrorContains(t, err, "quiesce guest workloads")

	for _, call := range runner.calls {
		assert.NotEqual(t, "delete", call.args[0], "must not delete old VM when quiesce fails")
	}
}

func TestLimaDriver_QuiesceGuest_SignalsEriRestateBeforeKillall(t *testing.T) {
	t.Parallel()

	runner := &stubRunner{
		results: []stubRunnerResult{
			{},
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath: "/bin/limactl",
		LimaHome:    t.TempDir(),
		Runner:      runner,
	})
	require.NoError(t, err)

	require.NoError(t, d.quiesceGuest(t.Context()))
	require.Len(t, runner.calls, 1)
	require.Len(t, runner.calls[0].args, 7)
	assert.Equal(t, []string{"shell", "aerial", "--", "sudo", "sh", "-c"}, runner.calls[0].args[:6])

	script := runner.calls[0].args[6]
	assert.True(t, strings.HasPrefix(script, "set -e;"))

	stopIdx := strings.Index(script, "systemctl stop aerial-first-boot.service k3s.service || true;")
	sigIdx := strings.Index(script, "pkill -TERM -x eri-restate")
	waitIdx := strings.Index(script, "pgrep -x eri-restate")
	killIdx := strings.Index(script, "/usr/local/bin/k3s-killall.sh;")
	assert.Greater(t, stopIdx, 0, "quiesce script must stop aerial-first-boot.service and k3s.service")
	assert.Greater(t, sigIdx, stopIdx, "quiesce script must signal eri-restate after stopping k3s.service")
	assert.Greater(t, waitIdx, sigIdx, "quiesce script must poll for eri-restate exit after signalling")
	assert.Greater(t, killIdx, waitIdx, "quiesce script must wait for eri-restate before running k3s-killall.sh")
	assert.Contains(t, script, "if systemctl is-active --quiet k3s.service; then exit 1; fi; sync")
}

func TestMergeLimaYAML_PreservesCustomizationsAndKeepsManagedFields(t *testing.T) {
	t.Parallel()

	rendered, err := RenderLimaYAML(VMConfig{
		VMType:       "qemu",
		Arch:         "amd64",
		CPUs:         6,
		MemoryGiB:    24,
		DiskGiB:      80,
		ImagePath:    "/images/aerial-v2.qcow2",
		WizardPort:   30090,
		WizardHostIP: "127.0.0.1",
		GatewayPort:  30080,
	})
	require.NoError(t, err)

	existing := []byte(`
vmType: vz
arch: aarch64
cpus: 2
memory: 8GiB
disk: 40GiB
images:
  - location: /images/aerial-v1.qcow2
    arch: aarch64
additionalDisks:
  - name: aerial-data
    format: true
  - name: extra-data
    format: false
    fsType: ext4
    mountPoint: /mnt/extra
portForwards:
  - guestPort: 30090
    hostPort: 30090
    hostIP: 0.0.0.0
  - guestPort: 80
    hostPort: 30080
    hostIP: 127.0.0.1
  - guestPort: 8123
    hostPort: 8123
    hostIP: 0.0.0.0
  - guestPort: 9999
    hostPort: 30080
    hostIP: 0.0.0.0
  - guestPort: 0
    guestPortRange: [1, 65535]
    ignore: true
mounts:
  - location: "~/shared"
    writable: true
networks:
  - vzNAT: true
  - lima: bridged
    interface: en0
env:
  HTTP_PROXY: http://proxy.local:8080
provision:
  - mode: system
    script: echo custom
`)

	merged, err := mergeLimaYAML(rendered, existing)
	require.NoError(t, err)

	var doc map[string]any
	require.NoError(t, yaml.Unmarshal(merged, &doc))

	// Aerial-managed fields stay authoritative from rendered template.
	assert.Equal(t, "qemu", doc["vmType"])
	assert.Equal(t, "x86_64", doc["arch"])
	assert.Equal(t, 6, doc["cpus"])
	assert.Equal(t, "24GiB", doc["memory"])
	assert.Equal(t, "80GiB", doc["disk"])

	images, ok := doc["images"].([]any)
	require.True(t, ok)
	require.Len(t, images, 1)
	assert.Equal(t, "/images/aerial-v2.qcow2", images[0].(map[string]any)["location"])

	// additionalDisks keeps canonical aerial-data first and appends user disks.
	disks, ok := doc["additionalDisks"].([]any)
	require.True(t, ok)
	require.Len(t, disks, 2)
	assert.Equal(t, "aerial-data", disks[0].(map[string]any)["name"])
	assert.Equal(t, "/mnt/lima-aerial-data", disks[0].(map[string]any)["mountPoint"])
	assert.Equal(t, "extra-data", disks[1].(map[string]any)["name"])

	// portForwards keeps managed wizard/gateway entries and appends non-colliding custom rules.
	forwards, ok := doc["portForwards"].([]any)
	require.True(t, ok)
	require.Len(t, forwards, 4)
	assert.Equal(t, "127.0.0.1", forwards[0].(map[string]any)["hostIP"])
	assert.Equal(t, "0.0.0.0", forwards[1].(map[string]any)["hostIP"])
	assert.Equal(t, 8123, forwards[2].(map[string]any)["guestPort"])
	assert.Equal(t, true, forwards[3].(map[string]any)["ignore"])

	// Custom top-level fields and mounts are preserved verbatim.
	mounts, ok := doc["mounts"].([]any)
	require.True(t, ok)
	require.Len(t, mounts, 1)
	assert.Equal(t, "~/shared", mounts[0].(map[string]any)["location"])

	networks, ok := doc["networks"].([]any)
	require.True(t, ok)
	require.Len(t, networks, 2)
	assert.Equal(t, "bridged", networks[1].(map[string]any)["lima"])
	assert.Equal(t, "en0", networks[1].(map[string]any)["interface"])

	assert.Equal(t, "http://proxy.local:8080", doc["env"].(map[string]any)["HTTP_PROXY"])
	provision, ok := doc["provision"].([]any)
	require.True(t, ok)
	require.Len(t, provision, 1)
}

func TestMergeLimaYAML_EmptyAndNullExisting(t *testing.T) {
	t.Parallel()

	rendered := []byte("vmType: vz\narch: aarch64\n")
	tests := []struct {
		name     string
		existing string
	}{
		{name: "empty", existing: ""},
		{name: "whitespace", existing: "  \n\t\n"},
		{name: "null", existing: "null\n"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := mergeLimaYAML(rendered, []byte(tc.existing))
			require.NoError(t, err)
			assert.Equal(t, rendered, out)
		})
	}
}

func TestMergeLimaYAML_MissingRenderedSequencesAndEdgeShapes(t *testing.T) {
	t.Parallel()

	rendered := []byte("vmType: vz\narch: aarch64\n")
	existing := []byte(`
additionalDisks:
  - name: extra-disk
portForwards:
  - guestPort: 8123
    hostPort: 8123
mounts: []
customFlag: true
`)

	out, err := mergeLimaYAML(rendered, existing)
	require.NoError(t, err)

	var doc map[string]any
	require.NoError(t, yaml.Unmarshal(out, &doc))
	assert.Len(t, doc["additionalDisks"], 1)
	assert.Len(t, doc["portForwards"], 1)
	mounts, exists := doc["mounts"]
	require.True(t, exists)
	assert.NotNil(t, mounts)
	assert.Empty(t, mounts)
	assert.Equal(t, true, doc["customFlag"])

	// Non-sequence overrides leave rendered sequences (including empty mounts: []) intact.
	nonSeqOut, err := mergeLimaYAML(
		[]byte("vmType: vz\nmounts: []\nadditionalDisks:\n  - name: aerial-data\nportForwards:\n  - guestPort: 80\n    hostPort: 30080\n"),
		[]byte("additionalDisks: null\nportForwards: invalid\nmounts: null\n"),
	)
	require.NoError(t, err)
	var nonSeqDoc map[string]any
	require.NoError(t, yaml.Unmarshal(nonSeqOut, &nonSeqDoc))
	assert.Len(t, nonSeqDoc["additionalDisks"], 1)
	assert.Len(t, nonSeqDoc["portForwards"], 1)
	nonSeqMounts, exists := nonSeqDoc["mounts"]
	require.True(t, exists)
	assert.NotNil(t, nonSeqMounts)
	assert.Empty(t, nonSeqMounts)

	scalarMountsOut, err := mergeLimaYAML(
		[]byte("vmType: vz\nmounts: []\n"),
		[]byte("mounts: invalid\n"),
	)
	require.NoError(t, err)
	var scalarMountsDoc map[string]any
	require.NoError(t, yaml.Unmarshal(scalarMountsOut, &scalarMountsDoc))
	scalarMounts, exists := scalarMountsDoc["mounts"]
	require.True(t, exists)
	assert.NotNil(t, scalarMounts)
	assert.Empty(t, scalarMounts)

	// String-typed/zero/negative port numbers and non-mapping disk entries are handled safely.
	edgeOut, err := mergeLimaYAML(
		[]byte("vmType: vz\nadditionalDisks:\n  - name: aerial-data\nportForwards:\n  - guestPort: 80\n    hostPort: 30080\n"),
		[]byte("additionalDisks:\n  - scalar-disk\nportForwards:\n  - guestPort: \"not-an-int\"\n    hostPort: -1\n  - guestPort: \"80\"\n    hostPort: 9999\n"),
	)
	require.NoError(t, err)
	var edgeDoc map[string]any
	require.NoError(t, yaml.Unmarshal(edgeOut, &edgeDoc))
	assert.Len(t, edgeDoc["additionalDisks"], 2)
	assert.Len(t, edgeDoc["portForwards"], 2)
}

func TestMergeLimaYAML_DeduplicatesScalarAndMappingDisks(t *testing.T) {
	t.Parallel()

	rendered := []byte("vmType: vz\nadditionalDisks:\n  - name: aerial-data\n    mountPoint: /mnt/lima-aerial-data\n")
	existing := []byte("additionalDisks:\n  - aerial-data\n  - scratch\n  - name: scratch\n  - name: null\n  - name: extra\n")

	out, err := mergeLimaYAML(rendered, existing)
	require.NoError(t, err)

	var doc map[string]any
	require.NoError(t, yaml.Unmarshal(out, &doc))
	disks, ok := doc["additionalDisks"].([]any)
	require.True(t, ok)
	require.Len(t, disks, 4)
	assert.Equal(t, "aerial-data", disks[0].(map[string]any)["name"])
	assert.Equal(t, "/mnt/lima-aerial-data", disks[0].(map[string]any)["mountPoint"])
	assert.Equal(t, "scratch", disks[1])
	assert.Nil(t, disks[2].(map[string]any)["name"])
	assert.Equal(t, "extra", disks[3].(map[string]any)["name"])

	assert.Equal(t, "", additionalDiskName(&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: "123"}))
}

func TestMergeLimaYAML_Errors(t *testing.T) {
	t.Parallel()

	rendered := []byte("vmType: vz\n")
	tests := []struct {
		name     string
		rendered string
		existing string
		wantErr  string
	}{
		{name: "invalid existing yaml", rendered: string(rendered), existing: ":\n  - [bad", wantErr: "parse existing instance lima.yaml"},
		{name: "non-mapping existing yaml", rendered: string(rendered), existing: "- a\n- b\n", wantErr: "must be a YAML mapping"},
		{name: "invalid rendered yaml", rendered: ":\n  - [bad", existing: "networks: []\n", wantErr: "parse rendered aerial.yaml"},
		{name: "non-mapping rendered yaml", rendered: "- a\n", existing: "networks: []\n", wantErr: "rendered aerial.yaml must be a YAML mapping"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := mergeLimaYAML([]byte(tc.rendered), []byte(tc.existing))
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestReadExistingLimaYAML(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	raw, err := readExistingLimaYAML(filepath.Join(tmpDir, "missing.yaml"))
	require.NoError(t, err)
	assert.Nil(t, raw)

	_, err = readExistingLimaYAML(tmpDir)
	require.ErrorContains(t, err, "read instance lima.yaml")

	existingPath := filepath.Join(tmpDir, "lima.yaml")
	require.NoError(t, os.WriteFile(existingPath, []byte("networks: []\n"), 0o600))
	raw, err = readExistingLimaYAML(existingPath)
	require.NoError(t, err)
	assert.Equal(t, []byte("networks: []\n"), raw)
}

func TestLimaDriver_RefreshRuntime_PreservesCustomLimaYAML(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	tmpDir := t.TempDir()
	limaHome := filepath.Join(tmpDir, "lima")
	instanceDir := filepath.Join(limaHome, "aerial")
	require.NoError(t, os.MkdirAll(instanceDir, 0o700))
	require.NoError(t, os.WriteFile(
		filepath.Join(instanceDir, "lima.yaml"),
		[]byte(`vmType: vz
additionalDisks:
  - name: aerial-data
    format: true
  - name: scratch
    format: false
networks:
  - lima: bridged
    interface: en0
portForwards:
  - guestPort: 8123
    hostPort: 8123
    hostIP: 0.0.0.0
env:
  CUSTOM_VAR: "1"
`),
		0o600,
	))
	imgFile := filepath.Join(tmpDir, "aerial-v2.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Running\"}\n")},
			{stdout: []byte("{\"name\":\"aerial-data\"}\n")},
			{stdout: []byte("mounted\n")},
			{},
			{},
			{},
			{},
			{},
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath:        "/bin/limactl",
		LimaHome:           limaHome,
		HealthURL:          srv.URL + "/healthz",
		HealthPollInterval: 5 * time.Millisecond,
		HealthTimeout:      time.Second,
		Runner:             runner,
		HTTPClient:         srv.Client(),
	})
	require.NoError(t, err)

	cfg := DefaultVMConfig()
	cfg.Arch = "arm64"
	cfg.ImagePath = imgFile
	require.NoError(t, d.RefreshRuntime(t.Context(), cfg))

	aerialYAMLBytes, err := os.ReadFile(filepath.Join(limaHome, "aerial.yaml"))
	require.NoError(t, err)

	var doc map[string]any
	require.NoError(t, yaml.Unmarshal(aerialYAMLBytes, &doc))

	images := doc["images"].([]any)
	assert.Equal(t, imgFile, images[0].(map[string]any)["location"])

	networks := doc["networks"].([]any)
	require.Len(t, networks, 1)
	assert.Equal(t, "bridged", networks[0].(map[string]any)["lima"])
	assert.Equal(t, "en0", networks[0].(map[string]any)["interface"])

	disks := doc["additionalDisks"].([]any)
	require.Len(t, disks, 2)
	assert.Equal(t, "aerial-data", disks[0].(map[string]any)["name"])
	assert.Equal(t, "scratch", disks[1].(map[string]any)["name"])

	forwards := doc["portForwards"].([]any)
	require.Len(t, forwards, 3)
	assert.Equal(t, 8123, forwards[2].(map[string]any)["guestPort"])

	assert.Equal(t, "1", doc["env"].(map[string]any)["CUSTOM_VAR"])
	_, statErr := os.Stat(d.pendingRefreshYAMLPath())
	assert.ErrorIs(t, statErr, os.ErrNotExist)
}

func TestLimaDriver_RefreshRuntime_PreservesPendingConfigAcrossFailedStart(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	tmpDir := t.TempDir()
	limaHome := filepath.Join(tmpDir, "lima")
	instanceDir := filepath.Join(limaHome, "aerial")
	require.NoError(t, os.MkdirAll(instanceDir, 0o700))
	require.NoError(t, os.WriteFile(
		filepath.Join(instanceDir, "lima.yaml"),
		[]byte(`vmType: vz
additionalDisks:
  - aerial-data
  - scratch
mounts:
  - location: "~/shared"
    writable: true
networks:
  - lima: bridged
    interface: en0
portForwards:
  - guestPort: 8123
    hostPort: 8123
    hostIP: 0.0.0.0
env:
  CUSTOM_VAR: "1"
provision:
  - mode: system
    script: echo custom
`),
		0o600,
	))
	imgV2 := filepath.Join(tmpDir, "aerial-v2.qcow2")
	imgV3 := filepath.Join(tmpDir, "aerial-v3.qcow2")
	require.NoError(t, os.WriteFile(imgV2, []byte("qcow2-v2"), 0o600))
	require.NoError(t, os.WriteFile(imgV3, []byte("qcow2-v3"), 0o600))

	runner := &stubRunner{
		results: []stubRunnerResult{
			// RefreshRuntime (Stopped) fails on post-delete start.
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Stopped\"}\n")},
			{stdout: []byte("{\"name\":\"aerial-data\"}\n")},
			{},
			{stdout: []byte("mounted\n")},
			{},
			{},
			{},
			{stderr: []byte("start failed"), err: errors.New("exit 1")},
			// Follow-up Start sees NotInstalled and must merge pending refresh customizations.
			{stdout: []byte("")},
			{stdout: []byte("{\"name\":\"aerial-data\"}\n")},
			{},
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath:        "/bin/limactl",
		LimaHome:           limaHome,
		HealthURL:          srv.URL + "/healthz",
		HealthPollInterval: 5 * time.Millisecond,
		HealthTimeout:      time.Second,
		Runner:             runner,
		HTTPClient:         srv.Client(),
		PortChecker:        func(int) error { return nil },
	})
	require.NoError(t, err)

	cfg := DefaultVMConfig()
	cfg.Arch = "arm64"
	cfg.ImagePath = imgV2
	err = d.RefreshRuntime(t.Context(), cfg)
	require.ErrorContains(t, err, "start --name=aerial")
	_, statErr := os.Stat(d.pendingRefreshYAMLPath())
	require.NoError(t, statErr, "pending refresh YAML must remain durable after post-delete start failure")

	// Simulate the deleted instance directory being gone when Start runs later with a newer image.
	require.NoError(t, os.RemoveAll(instanceDir))
	cfg.ImagePath = imgV3
	require.NoError(t, d.Start(t.Context(), cfg))

	aerialYAMLBytes, err := os.ReadFile(filepath.Join(limaHome, "aerial.yaml"))
	require.NoError(t, err)

	var doc map[string]any
	require.NoError(t, yaml.Unmarshal(aerialYAMLBytes, &doc))

	images := doc["images"].([]any)
	assert.Equal(t, imgV3, images[0].(map[string]any)["location"])

	disks := doc["additionalDisks"].([]any)
	require.Len(t, disks, 2)
	assert.Equal(t, "aerial-data", disks[0].(map[string]any)["name"])
	assert.Equal(t, "scratch", disks[1])

	mounts := doc["mounts"].([]any)
	require.Len(t, mounts, 1)
	assert.Equal(t, "~/shared", mounts[0].(map[string]any)["location"])

	networks := doc["networks"].([]any)
	require.Len(t, networks, 1)
	assert.Equal(t, "bridged", networks[0].(map[string]any)["lima"])

	forwards := doc["portForwards"].([]any)
	require.Len(t, forwards, 3)
	assert.Equal(t, 8123, forwards[2].(map[string]any)["guestPort"])

	assert.Equal(t, "1", doc["env"].(map[string]any)["CUSTOM_VAR"])
	provision := doc["provision"].([]any)
	require.Len(t, provision, 1)

	_, statErr = os.Stat(d.pendingRefreshYAMLPath())
	assert.ErrorIs(t, statErr, os.ErrNotExist, "pending refresh YAML must be removed once Start succeeds")
}

func TestLimaDriver_StartNotInstalled_PendingRefreshError(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	limaHome := filepath.Join(tmpDir, "lima")
	imgFile := filepath.Join(tmpDir, "aerial.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("")},
			{stdout: []byte("{\"name\":\"aerial-data\"}\n")},
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath: "/bin/limactl",
		LimaHome:    limaHome,
		Runner:      runner,
		PortChecker: func(int) error { return nil },
	})
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(d.pendingRefreshYAMLPath(), 0o700))

	cfg := DefaultVMConfig()
	cfg.Arch = "arm64"
	cfg.ImagePath = imgFile
	err = d.Start(t.Context(), cfg)
	require.ErrorContains(t, err, "read instance lima.yaml")

	// Also verify invalid pending YAML aborts rather than overwriting customizations.
	require.NoError(t, os.RemoveAll(d.pendingRefreshYAMLPath()))
	require.NoError(t, os.WriteFile(d.pendingRefreshYAMLPath(), []byte("- bad\n"), 0o600))
	runner.results = []stubRunnerResult{
		{stdout: []byte("")},
		{stdout: []byte("{\"name\":\"aerial-data\"}\n")},
	}
	err = d.Start(t.Context(), cfg)
	require.ErrorContains(t, err, "must be a YAML mapping")
}

func TestLimaDriver_RefreshRuntime_AbortsWithoutDeleteOnInvalidExistingYAML(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	limaHome := filepath.Join(tmpDir, "lima")
	instanceDir := filepath.Join(limaHome, "aerial")
	require.NoError(t, os.MkdirAll(instanceDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(instanceDir, "lima.yaml"), []byte("- not-a-mapping\n"), 0o600))

	imgFile := filepath.Join(tmpDir, "aerial-v2.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Stopped\"}\n")},
			{stdout: []byte("{\"name\":\"aerial-data\"}\n")},
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath: "/bin/limactl",
		LimaHome:    limaHome,
		Runner:      runner,
	})
	require.NoError(t, err)

	cfg := DefaultVMConfig()
	cfg.Arch = "arm64"
	cfg.ImagePath = imgFile
	err = d.RefreshRuntime(t.Context(), cfg)
	require.ErrorContains(t, err, "must be a YAML mapping")

	for _, call := range runner.calls {
		assert.NotEqual(t, "delete", call.args[0], "must not delete VM when existing lima.yaml cannot be merged")
	}
}
