package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordedCall struct {
	name string
	args []string
}

type fakeSystemdRunner struct {
	calls   []recordedCall
	outputs map[string]string
	errs    map[string]error
}

func (f *fakeSystemdRunner) Run(_ context.Context, name string, args []string, _ []string) ([]byte, []byte, error) {
	f.calls = append(f.calls, recordedCall{name: name, args: append([]string(nil), args...)})
	key := name + " " + strings.Join(args, " ")
	out := f.outputs[key]
	err := f.errs[key]
	if err != nil {
		return []byte(out), []byte(err.Error()), err
	}
	return []byte(out), nil, nil
}

func TestRenderSystemdUnit(t *testing.T) {
	t.Parallel()

	unit, err := RenderSystemdUnit("/home/alice/.local/share/aerial-cli/bin/aerial")
	require.NoError(t, err)

	assert.Contains(t, unit, "After=network-online.target")
	assert.Contains(t, unit, "Wants=network-online.target")
	assert.Contains(t, unit, "Type=oneshot")
	assert.Contains(t, unit, "RemainAfterExit=yes")
	assert.Contains(t, unit, "TimeoutStartSec=0")
	assert.Contains(t, unit, "TimeoutStopSec=120s")
	assert.Contains(t, unit, `ExecStart="/home/alice/.local/share/aerial-cli/bin/aerial" up --no-progress`)
	assert.Contains(t, unit, `ExecStop="/home/alice/.local/share/aerial-cli/bin/aerial" stop`)
	assert.Contains(t, unit, "WantedBy=default.target")

	spacedUnit, err := RenderSystemdUnit("/home/alice/my dir/100%/aerial")
	require.NoError(t, err)
	assert.Contains(t, spacedUnit, `ExecStart="/home/alice/my dir/100%%/aerial" up --no-progress`)
	assert.Contains(t, spacedUnit, `ExecStop="/home/alice/my dir/100%%/aerial" stop`)

	_, err = RenderSystemdUnit("   ")
	require.Error(t, err)
	assert.ErrorContains(t, err, "executable path is required")
	assert.NotContains(t, unit, "Environment=")
}

func TestRenderSystemdUnitWithEnv_CarriesAerialLimaCtl(t *testing.T) {
	t.Parallel()

	escaped, err := RenderSystemdUnitWithEnv("/home/alice/bin/aerial", `/opt/my dir/100%/limactl`)
	require.NoError(t, err)
	assert.Contains(t, escaped, `Environment="AERIAL_LIMACTL=/opt/my dir/100%%/limactl"`)

	relUnit, err := RenderSystemdUnitWithEnv("/home/alice/bin/aerial", "./lima/bin/limactl")
	require.NoError(t, err)
	wantAbs, err := filepath.Abs("./lima/bin/limactl")
	require.NoError(t, err)
	wantEscaped := strings.ReplaceAll(wantAbs, `\`, `\\`)
	assert.Contains(t, relUnit, `Environment="AERIAL_LIMACTL=`+wantEscaped+`"`)
}

func TestCLI_ServiceInstall_CarriesAerialLimaCtlEnv(t *testing.T) {
	t.Parallel()

	homeDir := t.TempDir()
	runner := &fakeSystemdRunner{
		outputs: map[string]string{
			"loginctl show-user tester -p Linger": "Linger=yes\n",
		},
	}
	h := newTestCLI(t, &fakeDriver{}, &fakeImageFetcher{})
	h.cli.homeDir = homeDir
	h.cli.systemdRunner = runner
	h.cli.getenv = func(k string) string {
		if k == "AERIAL_LIMACTL" {
			return "/nix/store/abc-lima/bin/limactl"
		}
		return ""
	}

	require.NoError(t, h.cli.Run(t.Context(), []string{"service", "install"}))
	unitPath := filepath.Join(homeDir, ".config", "systemd", "user", systemdUnitName)
	data, err := os.ReadFile(unitPath)
	require.NoError(t, err)
	assert.Contains(t, string(data), `Environment="AERIAL_LIMACTL=/nix/store/abc-lima/bin/limactl"`)
}

func TestInstallSystemdService_LingerDisabledWarns(t *testing.T) {
	t.Parallel()

	homeDir := t.TempDir()
	runner := &fakeSystemdRunner{
		outputs: map[string]string{
			"loginctl show-user alice -p Linger": "Linger=no\n",
		},
	}
	var stdout, stderr bytes.Buffer

	err := InstallSystemdService(
		t.Context(),
		runner,
		homeDir,
		"/home/alice/.local/share/aerial-cli/bin/aerial",
		"alice",
		&stdout,
		&stderr,
	)
	require.NoError(t, err)

	unitPath := filepath.Join(homeDir, ".config", "systemd", "user", systemdUnitName)
	data, err := os.ReadFile(unitPath)
	require.NoError(t, err)
	assert.Contains(t, string(data), `ExecStart="/home/alice/.local/share/aerial-cli/bin/aerial" up --no-progress`)

	assert.Contains(t, stderr.String(), "sudo loginctl enable-linger alice")
	assert.Contains(t, stdout.String(), "Installed and enabled aerial-vm.service")
	require.Len(t, runner.calls, 3)
	assert.Equal(t, []string{"--user", "daemon-reload"}, runner.calls[0].args)
	assert.Equal(t, []string{"--user", "enable", "aerial-vm.service"}, runner.calls[1].args)
	assert.Equal(t, []string{"show-user", "alice", "-p", "Linger"}, runner.calls[2].args)
}

func TestInstallSystemdService_Errors(t *testing.T) {
	t.Parallel()

	var stdout, stderr bytes.Buffer
	err := InstallSystemdService(t.Context(), &fakeSystemdRunner{}, "", "/bin/aerial", "alice", &stdout, &stderr)
	require.Error(t, err)
	assert.ErrorContains(t, err, "home directory is required")

	runner := &fakeSystemdRunner{
		errs: map[string]error{
			"systemctl --user daemon-reload": errors.New("dbus unavailable"),
		},
	}
	err = InstallSystemdService(t.Context(), runner, t.TempDir(), "/bin/aerial", "alice", &stdout, &stderr)
	require.Error(t, err)
	assert.ErrorContains(t, err, "daemon-reload failed")

	runnerEnableFail := &fakeSystemdRunner{
		errs: map[string]error{
			"systemctl --user enable aerial-vm.service": errors.New("enable failed"),
		},
	}
	err = InstallSystemdService(t.Context(), runnerEnableFail, t.TempDir(), "/bin/aerial", "alice", &stdout, &stderr)
	require.Error(t, err)
	assert.ErrorContains(t, err, "enable failed")
}

func TestUninstallAndStatusSystemdService(t *testing.T) {
	t.Parallel()

	homeDir := t.TempDir()
	runner := &fakeSystemdRunner{
		outputs: map[string]string{
			"loginctl show-user tester -p Linger":           "Linger=yes\n",
			"systemctl --user is-enabled aerial-vm.service": "enabled\n",
			"systemctl --user is-active aerial-vm.service":  "active\n",
		},
	}
	h := newTestCLI(t, &fakeDriver{}, &fakeImageFetcher{})
	cli, stdout, stderr := h.cli, h.stdout, h.stderr
	cli.homeDir = homeDir
	cli.systemdRunner = runner

	// Status before install.
	require.NoError(t, cli.Run(t.Context(), []string{"service", "status"}))
	assert.Contains(t, stdout.String(), "not installed")

	// Install via CLI subcommand.
	stdout.Reset()
	require.NoError(t, cli.Run(t.Context(), []string{"service", "install"}))
	assert.Contains(t, stdout.String(), "Installed and enabled")
	assert.Empty(t, stderr.String())

	// Status after install.
	stdout.Reset()
	require.NoError(t, cli.Run(t.Context(), []string{"service", "status"}))
	assert.Contains(t, stdout.String(), "Enabled: enabled")
	assert.Contains(t, stdout.String(), "Active:  active")

	// Uninstall via CLI subcommand.
	stdout.Reset()
	require.NoError(t, cli.Run(t.Context(), []string{"service", "uninstall"}))
	assert.Contains(t, stdout.String(), "Uninstalled aerial-vm.service")

	unitPath := filepath.Join(homeDir, ".config", "systemd", "user", systemdUnitName)
	_, statErr := os.Stat(unitPath)
	assert.ErrorIs(t, statErr, os.ErrNotExist)

	// Missing/unknown service subcommand.
	assert.Error(t, cli.Run(t.Context(), []string{"service"}))
	assert.Error(t, cli.Run(t.Context(), []string{"service", "bogus"}))

	// Error paths for empty homeDir and daemon-reload failure on uninstall.
	assert.Error(t, UninstallSystemdService(t.Context(), runner, "", stdout))
	assert.Error(t, SystemdServiceStatus(t.Context(), runner, "", stdout))
	failReload := &fakeSystemdRunner{
		errs: map[string]error{
			"systemctl --user daemon-reload": errors.New("reload boom"),
		},
	}
	assert.ErrorContains(t, UninstallSystemdService(t.Context(), failReload, homeDir, stdout), "daemon-reload failed")
}
