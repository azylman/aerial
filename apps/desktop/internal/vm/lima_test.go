package vm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

type recordedCall struct {
	name string
	args []string
	env  []string
}

type stubRunnerResult struct {
	stdout []byte
	stderr []byte
	err    error
}

type stubRunner struct {
	mu      sync.Mutex
	calls   []recordedCall
	results []stubRunnerResult
}

func (s *stubRunner) Run(_ context.Context, name string, args []string, env []string) ([]byte, []byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls = append(s.calls, recordedCall{
		name: name,
		args: append([]string(nil), args...),
		env:  append([]string(nil), env...),
	})
	if len(s.results) == 0 {
		return nil, nil, nil
	}
	res := s.results[0]
	s.results = s.results[1:]
	return res.stdout, res.stderr, res.err
}

func TestVMConfig_WithDefaults(t *testing.T) {
	t.Parallel()

	partial := VMConfig{
		Name:      "custom-aerial",
		CPUs:      2,
		ImagePath: "/tmp/img.qcow2",
	}.WithDefaults()

	assert.Equal(t, "custom-aerial", partial.Name)
	assert.Equal(t, 2, partial.CPUs)
	assert.Equal(t, "/tmp/img.qcow2", partial.ImagePath)
	assert.Equal(t, 16, partial.MemoryGiB)
	assert.Equal(t, 60, partial.DiskGiB)
	assert.Equal(t, 30090, partial.WizardPort)
	assert.Equal(t, 30080, partial.GatewayPort)
	assert.NotEmpty(t, partial.Arch)

	compact := CompactVMConfig()
	assert.Equal(t, CompactCPUs, compact.CPUs)
	assert.Equal(t, CompactMemoryGiB, compact.MemoryGiB)
	assert.Equal(t, DefaultWizardPort, compact.WizardPort)
	assert.Equal(t, DefaultGatewayHostPort, compact.GatewayPort)
	assert.Less(t, compact.CPUs, DefaultVMConfig().CPUs)
	assert.Less(t, compact.MemoryGiB, DefaultVMConfig().MemoryGiB)
}

func TestDefaultLimaHome(t *testing.T) {
	t.Parallel()
	got := DefaultLimaHome("/Users/tester")
	assert.Equal(t, filepath.Join("/Users/tester", "Library", "Application Support", "Aerial", "lima"), got)
}

func TestDefaultLimaHomeForOS(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		goos        string
		homeDir     string
		xdgDataHome string
		want        string
	}{
		{
			name:        "linux uses XDG_DATA_HOME when set",
			goos:        "linux",
			homeDir:     "/home/tester",
			xdgDataHome: "/srv/xdg-data",
			want:        filepath.Join("/srv/xdg-data", "aerial", "lima"),
		},
		{
			name:    "linux falls back to ~/.local/share",
			goos:    "linux",
			homeDir: "/home/tester",
			want:    filepath.Join("/home/tester", ".local", "share", "aerial", "lima"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, DefaultLimaHomeForOS(tc.goos, tc.homeDir, tc.xdgDataHome))
		})
	}
}

func TestDefaultLimaDriverConfig(t *testing.T) {
	t.Parallel()

	homeDir := t.TempDir()
	execPath := filepath.Join(t.TempDir(), "Aerial.app", "Contents", "MacOS", "Aerial")

	cfg, err := DefaultLimaDriverConfig(homeDir, execPath, func(name string) (string, error) {
		assert.Equal(t, "limactl", name)
		return "/opt/homebrew/bin/limactl", nil
	})
	require.NoError(t, err)
	assert.Equal(t, "/opt/homebrew/bin/limactl", cfg.LimaCtlPath)
	assert.Equal(t, DefaultLimaHome(homeDir), cfg.LimaHome)

	driver, err := NewLimaDriver(cfg)
	require.NoError(t, err)
	assert.NotNil(t, driver)
}

func TestDefaultLimaDriverConfig_Errors(t *testing.T) {
	t.Parallel()

	_, err := DefaultLimaDriverConfig("", "/Applications/Aerial.app/Contents/MacOS/Aerial", nil)
	require.ErrorContains(t, err, "home directory is required")

	_, err = DefaultLimaDriverConfig(t.TempDir(), filepath.Join(t.TempDir(), "Aerial"), nil)
	require.ErrorContains(t, err, "bundled limactl not found")
}

func TestNewLimaDriver_Validation(t *testing.T) {
	t.Parallel()

	_, err := NewLimaDriver(LimaDriverConfig{LimaHome: "/tmp/lima"})
	require.ErrorContains(t, err, "limactl path is required")

	_, err = NewLimaDriver(LimaDriverConfig{LimaCtlPath: "/usr/local/bin/limactl"})
	require.ErrorContains(t, err, "LIMA_HOME path is required")

	_, err = NewLimaDriver(LimaDriverConfig{
		LimaCtlPath: "/opt/aerial/limactl",
		LimaHome:    "/tmp/lima",
	})
	require.NoError(t, err)
}

func TestRenderLimaYAML_Architectures(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		arch        string
		wantArch    string
		wantRosetta bool
	}{
		{name: "arm64 enables rosetta", arch: "arm64", wantArch: "aarch64", wantRosetta: true},
		{name: "aarch64 enables rosetta", arch: "aarch64", wantArch: "aarch64", wantRosetta: true},
		{name: "amd64 omits rosetta", arch: "amd64", wantArch: "x86_64", wantRosetta: false},
		{name: "x86_64 omits rosetta", arch: "x86_64", wantArch: "x86_64", wantRosetta: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := DefaultVMConfig()
			cfg.Arch = tc.arch
			cfg.ImagePath = "/tmp/aerial-k3s.qcow2"

			raw, err := RenderLimaYAML(cfg)
			require.NoError(t, err)

			var parsed limaTemplate
			require.NoError(t, yaml.Unmarshal(raw, &parsed))
			assert.Equal(t, "vz", parsed.VMType)
			assert.Equal(t, tc.wantArch, parsed.Arch)
			assert.Equal(t, 4, parsed.CPUs)
			assert.Equal(t, "16GiB", parsed.Memory)
			assert.Equal(t, "60GiB", parsed.Disk)
			require.Len(t, parsed.Images, 1)
			assert.Equal(t, "/tmp/aerial-k3s.qcow2", parsed.Images[0].Location)
			assert.Equal(t, tc.wantArch, parsed.Images[0].Arch)
			require.Len(t, parsed.PortForwards, 2)
			assert.Equal(t, limaPortForward{GuestPort: 30090, HostPort: 30090, HostIP: "127.0.0.1"}, parsed.PortForwards[0])
			assert.Equal(t, limaPortForward{GuestPort: 80, HostPort: 30080, HostIP: "0.0.0.0"}, parsed.PortForwards[1])

			if tc.wantRosetta {
				require.NotNil(t, parsed.Rosetta)
				assert.True(t, parsed.Rosetta.Enabled)
				assert.True(t, parsed.Rosetta.Binfmt)
			} else {
				assert.Nil(t, parsed.Rosetta)
			}

			require.NotNil(t, parsed.Containerd)
			assert.False(t, parsed.Containerd.System)
			assert.False(t, parsed.Containerd.User)
		})
	}
}

func TestRenderLimaYAML_Errors(t *testing.T) {
	t.Parallel()

	_, err := RenderLimaYAML(VMConfig{Arch: "arm64"})
	require.ErrorContains(t, err, "image path is required")

	_, err = RenderLimaYAML(VMConfig{Arch: "riscv64", ImagePath: "/tmp/img.qcow2"})
	require.ErrorContains(t, err, "unsupported VM architecture")

	_, err = RenderLimaYAML(VMConfig{Arch: "amd64", VMType: "hyperv", ImagePath: "/tmp/img.qcow2"})
	require.ErrorContains(t, err, "unsupported VM type")

	_, err = RenderLimaYAML(VMConfig{Arch: "amd64", VMType: "qemu", WizardHostIP: "not-an-ip", ImagePath: "/tmp/img.qcow2"})
	require.ErrorContains(t, err, "invalid wizard host IP")
}

func TestRenderLimaYAML_VMTypesAndWizardHostIP(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		vmType           string
		arch             string
		wizardHostIP     string
		wantVMType       string
		wantArch         string
		wantRosetta      bool
		wantEmptyMounts  bool
		wantWizardHostIP string
	}{
		{
			name:             "qemu amd64 disables mounts and rosetta with 0.0.0.0 wizard bind",
			vmType:           "qemu",
			arch:             "amd64",
			wizardHostIP:     "0.0.0.0",
			wantVMType:       "qemu",
			wantArch:         "x86_64",
			wantRosetta:      false,
			wantEmptyMounts:  true,
			wantWizardHostIP: "0.0.0.0",
		},
		{
			name:             "qemu arm64 disables mounts and rosetta with default wizard bind",
			vmType:           "qemu",
			arch:             "arm64",
			wizardHostIP:     "",
			wantVMType:       "qemu",
			wantArch:         "aarch64",
			wantRosetta:      false,
			wantEmptyMounts:  true,
			wantWizardHostIP: "127.0.0.1",
		},
		{
			name:             "vz arm64 enables rosetta and omits mounts",
			vmType:           "vz",
			arch:             "arm64",
			wizardHostIP:     "127.0.0.1",
			wantVMType:       "vz",
			wantArch:         "aarch64",
			wantRosetta:      true,
			wantEmptyMounts:  false,
			wantWizardHostIP: "127.0.0.1",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := DefaultVMConfig()
			cfg.Arch = tc.arch
			cfg.VMType = tc.vmType
			cfg.WizardHostIP = tc.wizardHostIP
			cfg.ImagePath = "/tmp/aerial-k3s.qcow2"

			raw, err := RenderLimaYAML(cfg)
			require.NoError(t, err)

			var parsed limaTemplate
			require.NoError(t, yaml.Unmarshal(raw, &parsed))
			assert.Equal(t, tc.wantVMType, parsed.VMType)
			assert.Equal(t, tc.wantArch, parsed.Arch)
			require.Len(t, parsed.PortForwards, 2)
			assert.Equal(t, tc.wantWizardHostIP, parsed.PortForwards[0].HostIP)

			if tc.wantRosetta {
				require.NotNil(t, parsed.Rosetta)
				assert.True(t, parsed.Rosetta.Enabled)
			} else {
				assert.Nil(t, parsed.Rosetta)
			}

			if tc.wantEmptyMounts {
				assert.Contains(t, string(raw), "mounts: []")
			} else {
				assert.NotContains(t, string(raw), "mounts:")
			}
		})
	}
}

func TestRedactWizardURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "", want: ""},
		{name: "url with token", in: "http://127.0.0.1:30090/?token=supersecret123", want: "http://127.0.0.1:30090/?token=[REDACTED]"},
		{name: "url without token", in: "http://127.0.0.1:30090/healthz", want: "http://127.0.0.1:30090/healthz"},
		{name: "log line with token", in: "wizard ready at http://127.0.0.1:30090/setup?token=abc999&mode=init ok", want: "wizard ready at http://127.0.0.1:30090/setup?token=[REDACTED]&mode=init ok"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, RedactWizardURL(tc.in))
		})
	}
}

func TestLimaDriver_Status(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		stdout    string
		wantState VMState
		wantCPUs  int
		wantMem   int
		wantDisk  int
	}{
		{
			name:      "running instance",
			stdout:    "{\"name\":\"other\",\"status\":\"Stopped\"}\n{\"name\":\"aerial\",\"status\":\"Running\",\"arch\":\"aarch64\",\"cpus\":4,\"memory\":10737418240,\"disk\":32212254720}\n",
			wantState: VMStateRunning,
			wantCPUs:  4,
			wantMem:   10,
			wantDisk:  30,
		},
		{
			name:      "stopped instance",
			stdout:    "{\"name\":\"aerial\",\"status\":\"Stopped\",\"arch\":\"x86_64\",\"cpus\":2,\"memory\":8589934592,\"disk\":32212254720}\n",
			wantState: VMStateStopped,
			wantCPUs:  2,
			wantMem:   8,
			wantDisk:  30,
		},
		{
			name:      "starting instance",
			stdout:    "{\"name\":\"aerial\",\"status\":\"Starting\"}\n",
			wantState: VMStateStarting,
		},
		{
			name:      "broken instance maps to error",
			stdout:    "{\"name\":\"aerial\",\"status\":\"Broken\"}\n",
			wantState: VMStateError,
		},
		{
			name:      "not installed when absent",
			stdout:    "{\"name\":\"other\",\"status\":\"Running\"}\n",
			wantState: VMStateNotInstalled,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runner := &stubRunner{
				results: []stubRunnerResult{{stdout: []byte(tc.stdout)}},
			}
			d, err := NewLimaDriver(LimaDriverConfig{
				LimaCtlPath: "/bin/limactl",
				LimaHome:    t.TempDir(),
				Runner:      runner,
			})
			require.NoError(t, err)

			st, err := d.Status(t.Context())
			require.NoError(t, err)
			assert.Equal(t, tc.wantState, st.State)
			assert.Equal(t, tc.wantCPUs, st.CPUs)
			assert.Equal(t, tc.wantMem, st.MemoryGiB)
			assert.Equal(t, tc.wantDisk, st.DiskGiB)
			require.Len(t, runner.calls, 1)
			assert.Equal(t, []string{"list", "--json"}, runner.calls[0].args)
			assert.Contains(t, runner.calls[0].env[0], "LIMA_HOME=")
		})
	}
}

func TestLimaDriver_StatusErrors(t *testing.T) {
	t.Parallel()

	runnerErr := &stubRunner{
		results: []stubRunnerResult{{stderr: []byte("boom"), err: errors.New("exit 1")}},
	}
	d1, err := NewLimaDriver(LimaDriverConfig{LimaCtlPath: "/bin/limactl", LimaHome: t.TempDir(), Runner: runnerErr})
	require.NoError(t, err)
	st, err := d1.Status(t.Context())
	require.Error(t, err)
	assert.Equal(t, VMStateError, st.State)

	runnerBadJSON := &stubRunner{
		results: []stubRunnerResult{{stdout: []byte("not-json\n")}},
	}
	d2, err := NewLimaDriver(LimaDriverConfig{LimaCtlPath: "/bin/limactl", LimaHome: t.TempDir(), Runner: runnerBadJSON})
	require.NoError(t, err)
	st, err = d2.Status(t.Context())
	require.ErrorContains(t, err, "parse limactl list json")
	assert.Equal(t, VMStateError, st.State)
}

func TestLimaDriver_EnsureImage(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	imgFile := filepath.Join(tmpDir, "aerial-k3s-arm64.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	d, err := NewLimaDriver(LimaDriverConfig{LimaCtlPath: "/bin/limactl", LimaHome: tmpDir, Runner: &stubRunner{}})
	require.NoError(t, err)

	got, err := d.EnsureImage(t.Context(), VMConfig{ImagePath: imgFile})
	require.NoError(t, err)
	assert.Equal(t, imgFile, got)

	_, err = d.EnsureImage(t.Context(), VMConfig{})
	require.ErrorContains(t, err, "image path is empty")

	_, err = d.EnsureImage(t.Context(), VMConfig{ImagePath: filepath.Join(tmpDir, "missing.qcow2")})
	require.ErrorContains(t, err, "stat VM image")

	dWithHook, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath: "/bin/limactl",
		LimaHome:    tmpDir,
		Runner:      &stubRunner{},
		ImageEnsurer: func(_ context.Context, _ VMConfig) (string, error) {
			return "/downloaded/image.qcow2", nil
		},
	})
	require.NoError(t, err)
	got, err = dWithHook.EnsureImage(t.Context(), VMConfig{})
	require.NoError(t, err)
	assert.Equal(t, "/downloaded/image.qcow2", got)

	dFailHook, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath: "/bin/limactl",
		LimaHome:    tmpDir,
		Runner:      &stubRunner{},
		ImageEnsurer: func(_ context.Context, _ VMConfig) (string, error) {
			return "", errors.New("network down")
		},
	})
	require.NoError(t, err)
	_, err = dFailHook.EnsureImage(t.Context(), VMConfig{})
	require.ErrorContains(t, err, "ensure VM image")
}

func TestLimaDriver_StartLifecycle(t *testing.T) {
	t.Parallel()

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/healthz" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if hits.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	tmpDir := t.TempDir()
	limaHome := filepath.Join(tmpDir, "lima")
	imgFile := filepath.Join(tmpDir, "aerial.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("")}, // Status -> NotInstalled
			{stdout: []byte("")}, // start --name=aerial --tty=false <yaml>
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath:        "/opt/lima/bin/limactl",
		LimaHome:           limaHome,
		HealthURL:          srv.URL + "/healthz",
		HealthPollInterval: 5 * time.Millisecond,
		HealthTimeout:      2 * time.Second,
		Runner:             runner,
		HTTPClient:         srv.Client(),
		PortChecker:        func(int) error { return nil },
	})
	require.NoError(t, err)

	cfg := DefaultVMConfig()
	cfg.Arch = "arm64"
	cfg.ImagePath = imgFile

	require.NoError(t, d.Start(t.Context(), cfg))
	require.Len(t, runner.calls, 4)
	assert.Equal(t, []string{"list", "--json"}, runner.calls[0].args)
	assert.Equal(t, []string{"disk", "list", "--json"}, runner.calls[1].args)
	assert.Equal(t, []string{"disk", "create", DefaultDataDiskName, "--size", "40GiB", "--format", "raw"}, runner.calls[2].args)
	assert.Equal(t, []string{"start", "--name=aerial", "--tty=false", filepath.Join(limaHome, "aerial.yaml")}, runner.calls[3].args)

	yamlBytes, err := os.ReadFile(filepath.Join(limaHome, "aerial.yaml"))
	require.NoError(t, err)
	assert.Contains(t, string(yamlBytes), "vmType: vz")
	assert.Contains(t, string(yamlBytes), "hostIP: 127.0.0.1")
}

func TestLimaDriver_StartAlreadyStoppedAndRunning(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	tmpDir := t.TempDir()
	imgFile := filepath.Join(tmpDir, "aerial.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	runnerStopped := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Stopped\"}\n")},
			{stdout: []byte("")},
		},
	}
	dStopped, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath:        "/bin/limactl",
		LimaHome:           filepath.Join(tmpDir, "lima1"),
		HealthURL:          srv.URL + "/healthz",
		HealthPollInterval: 5 * time.Millisecond,
		HealthTimeout:      time.Second,
		Runner:             runnerStopped,
		HTTPClient:         srv.Client(),
		PortChecker:        func(int) error { return nil },
	})
	require.NoError(t, err)
	require.NoError(t, dStopped.Start(t.Context(), VMConfig{Arch: "amd64", ImagePath: imgFile}))
	require.Len(t, runnerStopped.calls, 2)
	assert.Equal(t, []string{"start", "--tty=false", "aerial"}, runnerStopped.calls[1].args)

	runnerRunning := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Running\"}\n")},
		},
	}
	dRunning, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath:        "/bin/limactl",
		LimaHome:           filepath.Join(tmpDir, "lima2"),
		HealthURL:          srv.URL + "/healthz",
		HealthPollInterval: 5 * time.Millisecond,
		HealthTimeout:      time.Second,
		Runner:             runnerRunning,
		HTTPClient:         srv.Client(),
		PortChecker:        func(int) error { return nil },
	})
	require.NoError(t, err)
	require.NoError(t, dRunning.Start(t.Context(), VMConfig{Arch: "amd64", ImagePath: imgFile}))
	require.Len(t, runnerRunning.calls, 1)
}

func TestLimaDriver_StartHealthTimeout(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)

	tmpDir := t.TempDir()
	imgFile := filepath.Join(tmpDir, "aerial.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Running\"}\n")},
		},
	}
	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath:        "/bin/limactl",
		LimaHome:           filepath.Join(tmpDir, "lima"),
		HealthURL:          srv.URL + "/healthz",
		HealthPollInterval: 5 * time.Millisecond,
		HealthTimeout:      25 * time.Millisecond,
		Runner:             runner,
		HTTPClient:         srv.Client(),
		PortChecker:        func(int) error { return nil },
	})
	require.NoError(t, err)

	err = d.Start(t.Context(), VMConfig{Arch: "arm64", ImagePath: imgFile})
	require.ErrorContains(t, err, "timed out waiting for Aerial to become ready")
}

func TestLimaDriver_StopRestartReset(t *testing.T) {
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
			{}, // Stop
			{}, // Restart -> Stop
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Stopped\",\"cpus\":4,\"memory\":10737418240}\n")}, // Restart -> Start -> Status
			{}, // Restart -> Start -> edit (resource drift)
			{}, // Restart -> Start -> start
			{}, // Reset -> delete instance
			{}, // Reset -> disk delete aerial-data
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

	compactCfg := CompactVMConfig()
	compactCfg.Arch = "arm64"
	compactCfg.ImagePath = imgFile

	require.NoError(t, d.Stop(t.Context()))
	require.NoError(t, d.Restart(t.Context(), compactCfg))
	require.NoError(t, d.Reset(t.Context()))

	require.Len(t, runner.calls, 7)
	assert.Equal(t, []string{"stop", "aerial"}, runner.calls[0].args)
	assert.Equal(t, []string{"stop", "aerial"}, runner.calls[1].args)
	assert.Equal(t, []string{"edit", "--cpus", "2", "--memory", "8", "aerial"}, runner.calls[3].args)
	assert.Equal(t, []string{"start", "--tty=false", "aerial"}, runner.calls[4].args)
	assert.Equal(t, []string{"delete", "--force", "aerial"}, runner.calls[5].args)
	assert.Equal(t, []string{"disk", "delete", "--force", DefaultDataDiskName}, runner.calls[6].args)
}

func TestLimaDriver_ReadWizardURLAndRedaction(t *testing.T) {
	t.Parallel()

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("http://127.0.0.1:30090/?token=secret-token-xyz\n")},
			{stdout: []byte("")},
			{stdout: []byte("ftp://bad-scheme?token=secret-token-xyz\n")},
			{stderr: []byte("failed reading http://127.0.0.1:30090/?token=leaked-tok"), err: errors.New("exit 1")},
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath: "/bin/limactl",
		LimaHome:    t.TempDir(),
		Runner:      runner,
	})
	require.NoError(t, err)

	wizardURL, err := d.ReadWizardURL(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "http://127.0.0.1:30090/?token=secret-token-xyz", wizardURL)
	assert.Equal(t, []string{"shell", "aerial", "--", "sudo", "cat", "/var/lib/aerial/setup-wizard-url.txt"}, runner.calls[0].args)

	_, err = d.ReadWizardURL(t.Context())
	require.ErrorContains(t, err, "empty")

	_, err = d.ReadWizardURL(t.Context())
	require.ErrorContains(t, err, "invalid setup-wizard URL")
	assert.NotContains(t, err.Error(), "secret-token-xyz")

	_, err = d.ReadWizardURL(t.Context())
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "leaked-tok")
}

func TestLimaDriver_TailLogsRedactsTokens(t *testing.T) {
	t.Parallel()

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("line1 ok\nline2 http://127.0.0.1:30090/?token=topsecret999\n")},
			{stdout: []byte("")},
			{err: errors.New("shell failed")},
		},
	}

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath: "/bin/limactl",
		LimaHome:    t.TempDir(),
		Runner:      runner,
	})
	require.NoError(t, err)

	lines, err := d.TailLogs(t.Context(), 50)
	require.NoError(t, err)
	assert.Equal(t, []string{"line1 ok", "line2 http://127.0.0.1:30090/?token=[REDACTED]"}, lines)
	assert.Equal(t, []string{"shell", "aerial", "--", "sudo", "journalctl", "-n", "50", "--no-pager"}, runner.calls[0].args)

	emptyLines, err := d.TailLogs(t.Context(), 0)
	require.NoError(t, err)
	assert.Empty(t, emptyLines)
	assert.True(t, strings.Contains(strings.Join(runner.calls[1].args, " "), "-n 100"))

	_, err = d.TailLogs(t.Context(), 10)
	require.ErrorContains(t, err, "tail VM logs")
}

func TestLimaDriver_StartFailures(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	imgFile := filepath.Join(tmpDir, "aerial.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	noopPortCheck := func(int) error { return nil }

	// EnsureImage error
	d1, err := NewLimaDriver(LimaDriverConfig{LimaCtlPath: "/bin/limactl", LimaHome: filepath.Join(tmpDir, "l1"), Runner: &stubRunner{}, PortChecker: noopPortCheck})
	require.NoError(t, err)
	require.ErrorContains(t, d1.Start(t.Context(), VMConfig{Arch: "arm64"}), "image path is empty")

	// RenderLimaYAML error
	require.ErrorContains(t, d1.Start(t.Context(), VMConfig{Arch: "mips", ImagePath: imgFile}), "unsupported VM architecture")

	// Status error during Start
	rStatusErr := &stubRunner{results: []stubRunnerResult{{err: errors.New("status fail")}}}
	d2, err := NewLimaDriver(LimaDriverConfig{LimaCtlPath: "/bin/limactl", LimaHome: filepath.Join(tmpDir, "l2"), Runner: rStatusErr, PortChecker: noopPortCheck})
	require.NoError(t, err)
	require.Error(t, d2.Start(t.Context(), VMConfig{Arch: "arm64", ImagePath: imgFile}))

	// limactl start error when NotInstalled
	rStartNewErr := &stubRunner{results: []stubRunnerResult{{stdout: []byte("")}, {err: errors.New("start new fail")}}}
	d3, err := NewLimaDriver(LimaDriverConfig{LimaCtlPath: "/bin/limactl", LimaHome: filepath.Join(tmpDir, "l3"), Runner: rStartNewErr, PortChecker: noopPortCheck})
	require.NoError(t, err)
	require.Error(t, d3.Start(t.Context(), VMConfig{Arch: "arm64", ImagePath: imgFile}))

	// limactl start error when Stopped
	rStartStoppedErr := &stubRunner{results: []stubRunnerResult{{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Stopped\"}\n")}, {err: errors.New("start stopped fail")}}}
	d4, err := NewLimaDriver(LimaDriverConfig{LimaCtlPath: "/bin/limactl", LimaHome: filepath.Join(tmpDir, "l4"), Runner: rStartStoppedErr, PortChecker: noopPortCheck})
	require.NoError(t, err)
	require.Error(t, d4.Start(t.Context(), VMConfig{Arch: "arm64", ImagePath: imgFile}))

	// Restart fails when Stop fails
	rStopErr := &stubRunner{results: []stubRunnerResult{{err: errors.New("stop fail")}}}
	d5, err := NewLimaDriver(LimaDriverConfig{LimaCtlPath: "/bin/limactl", LimaHome: filepath.Join(tmpDir, "l5"), Runner: rStopErr, PortChecker: noopPortCheck})
	require.NoError(t, err)
	require.Error(t, d5.Restart(t.Context(), VMConfig{Arch: "arm64", ImagePath: imgFile}))

	// checkHealthOnce returns false on invalid URL and network error
	d6, err := NewLimaDriver(LimaDriverConfig{LimaCtlPath: "/bin/limactl", LimaHome: filepath.Join(tmpDir, "l6"), HealthURL: "://bad-url", Runner: &stubRunner{}})
	require.NoError(t, err)
	assert.False(t, d6.checkHealthOnce(t.Context()))

	// OSExecRunner wraps execution failures with binary context.
	missingBin := filepath.Join(tmpDir, "no-such-bin")
	_, _, err = (OSExecRunner{}).Run(t.Context(), missingBin, []string{"--version"}, []string{"FOO=bar"})
	require.ErrorContains(t, err, "exec "+missingBin+" failed")

	_, _, err = (OSExecRunner{}).RunStreaming(t.Context(), missingBin, []string{"--version"}, []string{"FOO=bar"}, nil)
	require.ErrorContains(t, err, "start "+missingBin+" failed")
}

type streamingStubRunner struct {
	stubRunner
	streamLines []string
}

func (s *streamingStubRunner) RunStreaming(ctx context.Context, name string, args []string, env []string, onLine func(line string)) ([]byte, []byte, error) {
	for _, line := range s.streamLines {
		if onLine != nil {
			onLine(line)
		}
	}
	return s.Run(ctx, name, args, env)
}

func TestParseLimaLogLine(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "   ", want: ""},
		{
			name: "suppresses unmapped lima structured msg",
			in:   `time="2026-12-09T22:00:00Z" level=info msg="Starting the instance \"aerial\" with VM driver \"vz\""`,
			want: "",
		},
		{
			name: "suppresses unmapped line with token",
			in:   `time="2026-12-09T22:00:01Z" level=info msg="Ready at http://127.0.0.1:30090/?token=secret123"`,
			want: "",
		},
		{
			name: "suppresses plain unmapped line",
			in:   "Waiting for the essential requirement 1 of 4: ssh",
			want: "",
		},
		{
			name: "suppresses gvproxy API request",
			in:   `time="2026-12-09T22:00:02Z" level=debug msg="gvproxy API request: GET /services/forwarder/all"`,
			want: "",
		},
		{
			name: "suppresses time sync",
			in:   `time="2026-12-09T22:00:03Z" level=info msg="Time sync: guest clock adjusted"`,
			want: "",
		},
		{
			name: "suppresses DNS servers",
			in:   `time="2026-12-09T22:00:04Z" level=info msg="using DNS servers [192.0.2.1]"`,
			want: "",
		},
		{
			name: "suppresses hostagent socket created",
			in:   `time="2026-12-09T22:00:05Z" level=info msg="hostagent socket created at /tmp/ha.sock"`,
			want: "",
		},
		{
			name: "maps Starting VZ",
			in:   `time="2026-12-09T22:00:06Z" level=info msg="Starting VZ driver"`,
			want: "Starting Aerial environment...",
		},
		{
			name: "maps VZ vm state running",
			in:   `time="2026-12-09T22:00:07Z" level=info msg="[VZ] - vm state change: running"`,
			want: "Starting Aerial environment...",
		},
		{
			name: "maps Starting QEMU",
			in:   `time="2026-12-09T22:00:07Z" level=info msg="Starting QEMU driver"`,
			want: "Starting Aerial environment...",
		},
		{
			name: "maps qemu-system launch",
			in:   `time="2026-12-09T22:00:07Z" level=info msg="Running qemu-system-x86_64 with KVM"`,
			want: "Starting Aerial environment...",
		},
		{
			name: "maps waiting for port",
			in:   `time="2026-12-09T22:00:08Z" level=info msg="Waiting for port to become available: 22"`,
			want: "Finishing startup...",
		},
		{
			name: "maps waiting for guest agent",
			in:   `time="2026-12-09T22:00:09Z" level=info msg="Waiting for the guest agent to be running"`,
			want: "Finishing startup...",
		},
		{
			name: "maps SSH Local Port",
			in:   `time="2026-12-09T22:00:10Z" level=info msg="SSH Local Port: 60022"`,
			want: "Starting Aerial services...",
		},
		{
			name: "maps READY",
			in:   `time="2026-12-09T22:00:11Z" level=info msg="READY. Run limactl shell aerial to open a shell."`,
			want: "Starting Aerial services...",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, parseLimaLogLine(tc.in))
		})
	}
}

func TestLimaDriver_StartStreamingProgress(t *testing.T) {
	t.Parallel()

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if hits.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	tmpDir := t.TempDir()
	imgFile := filepath.Join(tmpDir, "aerial.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	runner := &streamingStubRunner{
		stubRunner: stubRunner{
			results: []stubRunnerResult{
				{stdout: []byte("")}, // Status -> NotInstalled
				{stdout: []byte("")}, // start
			},
		},
		streamLines: []string{
			`time="2026-12-09T22:00:00Z" level=info msg="Starting VZ driver"`,
			`time="2026-12-09T22:00:01Z" level=info msg="[VZ] - vm state change: running"`,                    // duplicate milestone should be deduplicated
			`time="2026-12-09T22:00:02Z" level=info msg="Wizard http://127.0.0.1:30090/?token=leaked-secret"`, // unmapped line suppressed
			`time="2026-12-09T22:00:03Z" level=info msg="READY. Run limactl shell aerial"`,
		},
	}

	type progressNote struct {
		stage   string
		message string
		detail  string
	}
	var (
		mu     sync.Mutex
		events []progressNote
	)

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath:        "/opt/lima/bin/limactl",
		LimaHome:           filepath.Join(tmpDir, "lima"),
		HealthURL:          srv.URL + "/healthz",
		HealthPollInterval: 5 * time.Millisecond,
		HealthTimeout:      2 * time.Second,
		Runner:             runner,
		HTTPClient:         srv.Client(),
		PortChecker:        func(int) error { return nil },
	})
	require.NoError(t, err)

	d.SetProgressReporter(func(stage, message, detail string) {
		mu.Lock()
		events = append(events, progressNote{stage: stage, message: message, detail: detail})
		mu.Unlock()
	})

	require.NoError(t, d.Start(t.Context(), VMConfig{Arch: "arm64", ImagePath: imgFile}))

	mu.Lock()
	got := append([]progressNote(nil), events...)
	mu.Unlock()

	assert.Equal(t, []progressNote{
		{stage: "booting", message: "Starting Aerial...", detail: "Preparing local environment..."},
		{stage: "booting", message: "Starting Aerial...", detail: "Starting Aerial environment..."},
		{stage: "booting", message: "Starting Aerial...", detail: "Starting Aerial services..."},
		{stage: "waiting_cluster", message: "Starting Aerial services...", detail: "Waiting for Aerial to become ready..."},
		{stage: "waiting_cluster", message: "Starting Aerial services...", detail: "Waiting for Aerial to become ready..."},
	}, got)
}

func TestLimaDriver_StartWithoutImagePath(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	tests := []struct {
		name        string
		results     []stubRunnerResult
		cfg         VMConfig
		wantErrText string
		wantCalls   [][]string
	}{
		{
			name: "stopped VM matching profile skips image and yaml",
			results: []stubRunnerResult{
				{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Stopped\",\"cpus\":4,\"memory\":17179869184}\n")},
				{stdout: []byte("")},
			},
			cfg: DefaultVMConfig(),
			wantCalls: [][]string{
				{"list", "--json"},
				{"start", "--tty=false", "aerial"},
			},
		},
		{
			name: "stopped VM with changed profile applies edit without image",
			results: []stubRunnerResult{
				{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Stopped\",\"cpus\":4,\"memory\":10737418240}\n")},
				{stdout: []byte("")},
				{stdout: []byte("")},
			},
			cfg: CompactVMConfig(),
			wantCalls: [][]string{
				{"list", "--json"},
				{"edit", "--cpus", "2", "--memory", "8", "aerial"},
				{"start", "--tty=false", "aerial"},
			},
		},
		{
			name: "running VM skips image and yaml",
			results: []stubRunnerResult{
				{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Running\",\"cpus\":4,\"memory\":10737418240}\n")},
			},
			cfg: DefaultVMConfig(),
			wantCalls: [][]string{
				{"list", "--json"},
			},
		},
		{
			name: "not installed VM still requires image path",
			results: []stubRunnerResult{
				{stdout: []byte("")},
			},
			cfg:         DefaultVMConfig(),
			wantErrText: "image path is empty",
			wantCalls: [][]string{
				{"list", "--json"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			limaHome := filepath.Join(t.TempDir(), "lima")
			runner := &stubRunner{results: tc.results}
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

			err = d.Start(t.Context(), tc.cfg)
			if tc.wantErrText != "" {
				require.ErrorContains(t, err, tc.wantErrText)
			} else {
				require.NoError(t, err)
			}

			gotCalls := make([][]string, len(runner.calls))
			for i, call := range runner.calls {
				gotCalls[i] = call.args
			}
			assert.Equal(t, tc.wantCalls, gotCalls)
			_, statErr := os.Stat(filepath.Join(limaHome, "aerial.yaml"))
			assert.ErrorIs(t, statErr, os.ErrNotExist)
		})
	}
}

func TestLimaDriver_RestartExistingWithoutImage(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	limaHome := filepath.Join(t.TempDir(), "lima")
	runner := &stubRunner{
		results: []stubRunnerResult{
			{}, // Stop
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Stopped\",\"cpus\":4,\"memory\":10737418240}\n")}, // Status
			{}, // edit
			{}, // start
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

	require.NoError(t, d.Restart(t.Context(), CompactVMConfig()))
	require.Len(t, runner.calls, 4)
	assert.Equal(t, []string{"stop", "aerial"}, runner.calls[0].args)
	assert.Equal(t, []string{"list", "--json"}, runner.calls[1].args)
	assert.Equal(t, []string{"edit", "--cpus", "2", "--memory", "8", "aerial"}, runner.calls[2].args)
	assert.Equal(t, []string{"start", "--tty=false", "aerial"}, runner.calls[3].args)
	_, statErr := os.Stat(filepath.Join(limaHome, "aerial.yaml"))
	assert.ErrorIs(t, statErr, os.ErrNotExist)
}

func TestLimaDriver_StartPortPreflight(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	tests := []struct {
		name             string
		statusJSON       string
		conflictPort     int
		wantErrText      string
		wantCheckedPorts []int
		wantCalls        [][]string
	}{
		{
			name:             "not installed fails fast when wizard port in use",
			statusJSON:       "",
			conflictPort:     DefaultWizardPort,
			wantErrText:      "host port 30090 is already in use",
			wantCheckedPorts: []int{DefaultWizardPort},
			wantCalls: [][]string{
				{"list", "--json"},
			},
		},
		{
			name:             "stopped fails fast when gateway port in use",
			statusJSON:       "{\"name\":\"aerial\",\"status\":\"Stopped\"}\n",
			conflictPort:     DefaultGatewayHostPort,
			wantErrText:      "host port 30080 is already in use",
			wantCheckedPorts: []int{DefaultWizardPort, DefaultGatewayHostPort},
			wantCalls: [][]string{
				{"list", "--json"},
			},
		},
		{
			name:             "running skips port preflight",
			statusJSON:       "{\"name\":\"aerial\",\"status\":\"Running\"}\n",
			conflictPort:     DefaultWizardPort,
			wantCheckedPorts: nil,
			wantCalls: [][]string{
				{"list", "--json"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var checked []int
			runner := &stubRunner{
				results: []stubRunnerResult{
					{stdout: []byte(tc.statusJSON)},
				},
			}
			d, err := NewLimaDriver(LimaDriverConfig{
				LimaCtlPath:        "/bin/limactl",
				LimaHome:           filepath.Join(t.TempDir(), "lima"),
				HealthURL:          srv.URL + "/healthz",
				HealthPollInterval: 5 * time.Millisecond,
				HealthTimeout:      time.Second,
				Runner:             runner,
				HTTPClient:         srv.Client(),
				PortChecker: func(port int) error {
					checked = append(checked, port)
					if port == tc.conflictPort {
						return errors.New("host port " + strconv.Itoa(port) + " is already in use by another application; free the port and retry")
					}
					return nil
				},
			})
			require.NoError(t, err)

			err = d.Start(t.Context(), DefaultVMConfig())
			if tc.wantErrText != "" {
				require.ErrorContains(t, err, tc.wantErrText)
			} else {
				require.NoError(t, err)
			}

			assert.Equal(t, tc.wantCheckedPorts, checked)
			gotCalls := make([][]string, len(runner.calls))
			for i, call := range runner.calls {
				gotCalls[i] = call.args
			}
			assert.Equal(t, tc.wantCalls, gotCalls)
		})
	}
}

func TestLimaDriver_LogReporterAndRedaction(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	tmpDir := t.TempDir()
	imgFile := filepath.Join(tmpDir, "aerial.qcow2")
	require.NoError(t, os.WriteFile(imgFile, []byte("qcow2"), 0o600))

	runner := &streamingStubRunner{
		stubRunner: stubRunner{
			results: []stubRunnerResult{
				{stdout: []byte("")}, // Status -> NotInstalled
				{stdout: []byte("")}, // limactl start
			},
		},
		streamLines: []string{
			`time="2026-12-09T22:00:00Z" level=info msg="Starting VZ driver"`,
			`time="2026-12-09T22:00:01Z" level=info msg="Unmapped lima line with http://127.0.0.1:30090/?token=supersecret"`,
			`   `,
			`time="2026-12-09T22:00:02Z" level=info msg="READY"`,
		},
	}

	var (
		mu   sync.Mutex
		logs []string
	)

	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath:        "/opt/lima/bin/limactl",
		LimaHome:           filepath.Join(tmpDir, "lima"),
		HealthURL:          srv.URL + "/healthz",
		HealthPollInterval: 5 * time.Millisecond,
		HealthTimeout:      time.Second,
		Runner:             runner,
		HTTPClient:         srv.Client(),
		PortChecker:        func(int) error { return nil },
	})
	require.NoError(t, err)

	d.SetLogReporter(func(line string) {
		mu.Lock()
		logs = append(logs, line)
		mu.Unlock()
	})

	require.NoError(t, d.Start(t.Context(), VMConfig{Arch: "arm64", ImagePath: imgFile}))

	mu.Lock()
	joined := strings.Join(logs, "\n")
	mu.Unlock()

	assert.Contains(t, joined, "Rendering aerial.yaml")
	assert.Contains(t, joined, `Running limactl start for new instance "aerial"`)
	assert.Contains(t, joined, "Starting VZ driver")
	assert.Contains(t, joined, "http://127.0.0.1:30090/?token=[REDACTED]")
	assert.NotContains(t, joined, "supersecret")
	assert.Contains(t, joined, `limactl start completed for instance "aerial"`)
	assert.Contains(t, joined, "Checking Aerial cluster health")
	assert.Contains(t, joined, "Aerial cluster is ready")
}

func TestLimaDriver_StartStoppedReconcilesWizardHostIP(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	tests := []struct {
		name             string
		initialWizardIP  string
		initialGatewayIP string
		cfgWizardIP      string
		wantWizardIP     string
		wantGatewayIP    string
	}{
		{
			name:             "updates wizard bind from loopback to wildcard without altering gateway bind",
			initialWizardIP:  "127.0.0.1",
			initialGatewayIP: "192.0.2.10",
			cfgWizardIP:      "0.0.0.0",
			wantWizardIP:     "0.0.0.0",
			wantGatewayIP:    "192.0.2.10",
		},
		{
			name:             "empty WizardHostIP restores loopback bind from wildcard",
			initialWizardIP:  "0.0.0.0",
			initialGatewayIP: "0.0.0.0",
			cfgWizardIP:      "",
			wantWizardIP:     "127.0.0.1",
			wantGatewayIP:    "0.0.0.0",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			limaHome := filepath.Join(t.TempDir(), "lima")
			instanceDir := filepath.Join(limaHome, "aerial")
			require.NoError(t, os.MkdirAll(instanceDir, 0o700))

			initialYAML := "vmType: qemu\narch: x86_64\nportForwards:\n  - guestPort: 30090\n    hostPort: 30090\n    hostIP: " + tc.initialWizardIP + "\n  - guestPort: 80\n    hostPort: 30080\n    hostIP: " + tc.initialGatewayIP + "\n"
			limaYAMLPath := filepath.Join(instanceDir, "lima.yaml")
			require.NoError(t, os.WriteFile(limaYAMLPath, []byte(initialYAML), 0o600))

			runner := &stubRunner{
				results: []stubRunnerResult{
					{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Stopped\",\"cpus\":4,\"memory\":10737418240}\n")},
					{stdout: []byte("")},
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
			cfg.VMType = "qemu"
			cfg.WizardHostIP = tc.cfgWizardIP
			require.NoError(t, d.Start(t.Context(), cfg))

			updatedBytes, err := os.ReadFile(limaYAMLPath)
			require.NoError(t, err)
			var parsed limaTemplate
			require.NoError(t, yaml.Unmarshal(updatedBytes, &parsed))
			require.Len(t, parsed.PortForwards, 2)
			assert.Equal(t, tc.wantWizardIP, parsed.PortForwards[0].HostIP)
			assert.Equal(t, tc.wantGatewayIP, parsed.PortForwards[1].HostIP)
		})
	}
}

func TestReconcileWizardHostIP_InvalidAndMissingYAML(t *testing.T) {
	t.Parallel()

	_, err := reconcileWizardHostIP(filepath.Join(t.TempDir(), "lima.yaml"), 30090, "not-an-ip")
	require.ErrorContains(t, err, "invalid wizard host IP")

	changed, err := reconcileWizardHostIP(filepath.Join(t.TempDir(), "missing.yaml"), 30090, "0.0.0.0")
	require.NoError(t, err)
	assert.False(t, changed)

	badYAML := filepath.Join(t.TempDir(), "bad.yaml")
	require.NoError(t, os.WriteFile(badYAML, []byte("portForwards:\n  - [\n"), 0o600))
	_, err = reconcileWizardHostIP(badYAML, 30090, "0.0.0.0")
	require.ErrorContains(t, err, "parse instance lima.yaml")

	noHostIPYAML := filepath.Join(t.TempDir(), "no-hostip.yaml")
	require.NoError(t, os.WriteFile(noHostIPYAML, []byte("portForwards:\n  - guestPort: 30090\n    hostPort: 30090\n"), 0o600))
	changed, err = reconcileWizardHostIP(noHostIPYAML, 30090, "0.0.0.0")
	require.NoError(t, err)
	assert.True(t, changed)

	// Calling again with same IP is a no-op.
	changed, err = reconcileWizardHostIP(noHostIPYAML, 30090, "0.0.0.0")
	require.NoError(t, err)
	assert.False(t, changed)
}

func TestLimaDriver_PruneDisk_RunningRunsPreRolloutWithFallback(t *testing.T) {
	t.Parallel()

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Running\"}\n")},
			{stdout: []byte("")},
		},
	}
	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath: "/bin/limactl",
		LimaHome:    t.TempDir(),
		Runner:      runner,
	})
	require.NoError(t, err)

	var pruner DiskPruner = d
	require.NoError(t, pruner.PruneDisk(t.Context()))
	require.Len(t, runner.calls, 2)
	assert.Equal(t, []string{"list", "--json"}, runner.calls[0].args)
	assert.Equal(t, []string{"shell", "aerial", "--", "sudo", "sh", "-c", preRolloutPruneScript}, runner.calls[1].args)
	script := runner.calls[1].args[len(runner.calls[1].args)-1]
	assert.Contains(t, script, "-x /usr/local/bin/aerial-prune-cache.sh")
	assert.Contains(t, script, "/usr/local/bin/aerial-prune-cache.sh --pre-rollout;")
	assert.Contains(t, script, "else /usr/local/bin/k3s crictl rmi --prune;")
	assert.NotContains(t, script, "|| true")
}

func TestLimaDriver_PruneDisk_NonRunningNoOp(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		statusJSON string
	}{
		{name: "stopped", statusJSON: "{\"name\":\"aerial\",\"status\":\"Stopped\"}\n"},
		{name: "starting", statusJSON: "{\"name\":\"aerial\",\"status\":\"Starting\"}\n"},
		{name: "not installed", statusJSON: ""},
		{name: "error state", statusJSON: "{\"name\":\"aerial\",\"status\":\"Broken\"}\n"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			runner := &stubRunner{
				results: []stubRunnerResult{{stdout: []byte(tc.statusJSON)}},
			}
			d, err := NewLimaDriver(LimaDriverConfig{
				LimaCtlPath: "/bin/limactl",
				LimaHome:    t.TempDir(),
				Runner:      runner,
			})
			require.NoError(t, err)

			require.NoError(t, d.PruneDisk(t.Context()))
			require.Len(t, runner.calls, 1)
			assert.Equal(t, []string{"list", "--json"}, runner.calls[0].args)
		})
	}
}

func TestLimaDriver_PruneDisk_Errors(t *testing.T) {
	t.Parallel()

	statusErrRunner := &stubRunner{
		results: []stubRunnerResult{{err: errors.New("status boom")}},
	}
	d1, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath: "/bin/limactl",
		LimaHome:    t.TempDir(),
		Runner:      statusErrRunner,
	})
	require.NoError(t, err)
	require.ErrorContains(t, d1.PruneDisk(t.Context()), "limactl list --json failed")

	shellErrRunner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("{\"name\":\"aerial\",\"status\":\"Running\"}\n")},
			{stderr: []byte("ssh dropped"), err: errors.New("exit 255")},
		},
	}
	d2, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath: "/bin/limactl",
		LimaHome:    t.TempDir(),
		Runner:      shellErrRunner,
	})
	require.NoError(t, err)
	require.ErrorContains(t, d2.PruneDisk(t.Context()), "prune VM disk")
}
