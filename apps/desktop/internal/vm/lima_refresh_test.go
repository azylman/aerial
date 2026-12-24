package vm

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
	require.NoError(t, d.Reset(t.Context()))
	require.Len(t, runner.calls, 2)
	assert.Equal(t, []string{"disk", "delete", "--force", DefaultDataDiskName}, runner.calls[1].args)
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

func TestLimaDriver_RefreshRuntime_AlreadyMigratedRunning(t *testing.T) {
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

	require.Len(t, runner.calls, 8)
	assert.Equal(t, []string{"delete", "--force", "aerial"}, runner.calls[5].args)
	assert.Equal(t, []string{"start", "--name=aerial", "--tty=false", filepath.Join(limaHome, "aerial.yaml")}, runner.calls[6].args)
	assert.Equal(t, []string{"shell", "aerial", "--", "sudo", "mountpoint", "-q", "/var/lib/rancher/k3s/server"}, runner.calls[7].args)
}

func TestLimaDriver_RefreshRuntime_AlreadyMigratedStopped(t *testing.T) {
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
	assert.Equal(t, []string{"delete", "--force", "aerial"}, runner.calls[6].args)
}

func TestLimaDriver_RefreshRuntime_LegacyMigration(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	tmpDir := t.TempDir()
	limaHome := filepath.Join(tmpDir, "lima")
	instanceDir := filepath.Join(limaHome, "aerial")
	require.NoError(t, os.MkdirAll(instanceDir, 0o700))
	limaYAMLPath := filepath.Join(instanceDir, "lima.yaml")
	require.NoError(t, os.WriteFile(limaYAMLPath, []byte("vmType: vz\ncpus: 4\n"), 0o600))

	imgFile := filepath.Join(tmpDir, "aerial-v2.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Running\"}\n")},
			{stdout: []byte("")},
			{},
			{},
			{stdout: []byte("")},
			{},
			{},
			{},
			{},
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

	require.Len(t, runner.calls, 14)
	assert.Equal(t, []string{"disk", "create", DefaultDataDiskName, "--size", "40GiB", "--format", "raw"}, runner.calls[5].args)
	assert.Equal(t, []string{"shell", "aerial", "--", "sudo", "sh"}, runner.calls[7].args[:5])
	assert.Equal(t, []string{"shell", "aerial", "--", "sudo", "bash"}, runner.calls[8].args[:5])
	assert.Equal(t, []string{"delete", "--force", "aerial"}, runner.calls[11].args)

	patchedBytes, err := os.ReadFile(limaYAMLPath)
	require.NoError(t, err)
	assert.Contains(t, string(patchedBytes), "additionalDisks:")
	assert.Contains(t, string(patchedBytes), "name: aerial-data")
}

func TestLimaDriver_RefreshRuntime_LegacyMigrationAbortsWithoutDeleteOnCopyFailure(t *testing.T) {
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
			{stdout: []byte("")},
			{stdout: []byte("")},
			{},
			{},
			{},
			{stderr: []byte("tar: No space left on device"), err: errors.New("exit 2")},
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
	require.ErrorContains(t, err, "migrate stateful data to persistent data disk")

	for _, call := range runner.calls {
		assert.NotEqual(t, "delete", call.args[0], "must not delete old VM when migration copy fails")
	}
}

func TestLimaDriver_RefreshRuntime_PostRefreshMountpointFailure(t *testing.T) {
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
			{stderr: []byte("not a mountpoint"), err: errors.New("exit 1")},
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
	err = d.RefreshRuntime(t.Context(), cfg)
	require.ErrorContains(t, err, "post-refresh verification failed")
}

func TestLimaDriver_RefreshRuntime_StaleMarkerNotMountedRecopiesState(t *testing.T) {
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
			{stdout: []byte("unmounted\n")}, // isUsingPersistentDataDisk returns false -> must recopy
			{},                              // quiesceGuest before copy
			{},                              // migrateLegacyStateToDataDisk recopy
			{},                              // quiesceGuest before stop
			{},                              // Stop
			{},                              // delete --force aerial
			{},                              // start --name=aerial
			{},                              // mountpoint -q /var/lib/rancher/k3s/server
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

	require.Len(t, runner.calls, 10)
	assert.Equal(t, []string{"shell", "aerial", "--", "sudo", "sh"}, runner.calls[3].args[:5])
	assert.Equal(t, []string{"shell", "aerial", "--", "sudo", "bash"}, runner.calls[4].args[:5])
	assert.Equal(t, []string{"delete", "--force", "aerial"}, runner.calls[7].args)
}

func TestLimaDriver_RefreshRuntime_RetryAfterPostRefreshFailureDoesNotOverwriteDataDisk(t *testing.T) {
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
			// First RefreshRuntime fails at post-refresh mountpoint verification.
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Running\"}\n")},
			{stdout: []byte("{\"name\":\"aerial-data\"}\n")},
			{stdout: []byte("mounted\n")},
			{},
			{},
			{},
			{},
			{stderr: []byte("not a mountpoint"), err: errors.New("exit 1")},
			// Retry on same LIMA_HOME skips legacy migration and mount probe.
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Running\"}\n")},
			{stdout: []byte("{\"name\":\"aerial-data\"}\n")},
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
	err = d.RefreshRuntime(t.Context(), cfg)
	require.ErrorContains(t, err, "post-refresh verification failed")

	firstRunCalls := len(runner.calls)
	require.NoError(t, d.RefreshRuntime(t.Context(), cfg))

	retryCalls := runner.calls[firstRunCalls:]
	require.Len(t, retryCalls, 7)
	for _, call := range retryCalls {
		if len(call.args) >= 5 && call.args[0] == "shell" {
			assert.NotEqual(t, "bash", call.args[4], "must not run legacy migration copy after root was already replaced")
		}
	}
}

func TestLimaDriver_RefreshRuntime_DeleteFailureDoesNotWriteRootReplacedMarker(t *testing.T) {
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
			{stdout: []byte("")},
			{stdout: []byte("")},
			{},
			{},
			{},
			{},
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
	assert.False(t, d.hasRootReplacedMarker(), "must not write root-replaced marker when delete fails")
}

func TestLimaDriver_RefreshRuntime_QuiesceFailureAbortsWithoutDelete(t *testing.T) {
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
