package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/samber/oops"

	"github.com/azylman/aerial/apps/desktop/internal/vm"
)

const systemdUnitName = "aerial-vm.service"

func quoteSystemdExecArg(arg string) string {
	escaped := strings.ReplaceAll(arg, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `"`, `\"`)
	escaped = strings.ReplaceAll(escaped, `%`, `%%`)
	return `"` + escaped + `"`
}

// RenderSystemdUnit generates the systemd --user unit file for auto-starting the Aerial VM.
func RenderSystemdUnit(execPath string) (string, error) {
	return RenderSystemdUnitWithEnv(execPath, "")
}

// RenderSystemdUnitWithEnv generates the systemd --user unit file, optionally carrying
// an AERIAL_LIMACTL override into the service environment when non-empty.
func RenderSystemdUnitWithEnv(execPath, aerialLimaCtl string) (string, error) {
	trimmed := strings.TrimSpace(execPath)
	if trimmed == "" {
		return "", oops.In(errDomain).New("executable path is required to render systemd unit")
	}
	quotedExec := quoteSystemdExecArg(trimmed)
	envLine := ""
	if trimmedLima := strings.TrimSpace(aerialLimaCtl); trimmedLima != "" {
		absLima := trimmedLima
		if path.IsAbs(trimmedLima) {
			absLima = path.Clean(trimmedLima)
		} else {
			var err error
			absLima, err = filepath.Abs(trimmedLima)
			if err != nil {
				return "", oops.In(errDomain).With("aerial_limactl", trimmedLima).Wrapf(err, "resolve absolute AERIAL_LIMACTL path")
			}
		}
		envLine = fmt.Sprintf("Environment=%s\n", quoteSystemdExecArg("AERIAL_LIMACTL="+absLima))
	}
	return fmt.Sprintf(`[Unit]
Description=Aerial Local Kubernetes VM
After=network-online.target
Wants=network-online.target

[Service]
Type=oneshot
RemainAfterExit=yes
TimeoutStartSec=0
TimeoutStopSec=120s
%sExecStart=%s up --no-progress
ExecStop=%s stop

[Install]
WantedBy=default.target
`, envLine, quotedExec, quotedExec), nil
}

func systemdUnitPath(homeDir string) string {
	return filepath.Join(homeDir, ".config", "systemd", "user", systemdUnitName)
}

// InstallSystemdService writes, reloads, and enables the systemd --user unit and checks loginctl linger.
func InstallSystemdService(
	ctx context.Context,
	runner vm.ExecRunner,
	homeDir string,
	execPath string,
	username string,
	stdout io.Writer,
	stderr io.Writer,
) error {
	return InstallSystemdServiceWithEnv(ctx, runner, homeDir, execPath, username, "", stdout, stderr)
}

// InstallSystemdServiceWithEnv writes, reloads, and enables the systemd --user unit,
// carrying AERIAL_LIMACTL into the unit when aerialLimaCtl is non-empty.
func InstallSystemdServiceWithEnv(
	ctx context.Context,
	runner vm.ExecRunner,
	homeDir string,
	execPath string,
	username string,
	aerialLimaCtl string,
	stdout io.Writer,
	stderr io.Writer,
) error {
	if strings.TrimSpace(homeDir) == "" {
		return oops.In(errDomain).New("home directory is required to install systemd service")
	}
	if runner == nil {
		runner = vm.OSExecRunner{}
	}
	unitContent, err := RenderSystemdUnitWithEnv(execPath, aerialLimaCtl)
	if err != nil {
		return err
	}

	unitPath := systemdUnitPath(homeDir)
	if err := os.MkdirAll(filepath.Dir(unitPath), 0o755); err != nil {
		return oops.In(errDomain).With("path", unitPath).Wrapf(err, "create systemd user directory")
	}
	if err := os.WriteFile(unitPath, []byte(unitContent), 0o644); err != nil {
		return oops.In(errDomain).With("path", unitPath).Wrapf(err, "write systemd unit file")
	}

	if _, stderrBytes, err := runner.Run(ctx, "systemctl", []string{"--user", "daemon-reload"}, nil); err != nil {
		return oops.In(errDomain).With("stderr", strings.TrimSpace(string(stderrBytes))).Wrapf(err, "systemctl --user daemon-reload failed")
	}
	if _, stderrBytes, err := runner.Run(ctx, "systemctl", []string{"--user", "enable", systemdUnitName}, nil); err != nil {
		return oops.In(errDomain).With("stderr", strings.TrimSpace(string(stderrBytes))).Wrapf(err, "systemctl --user enable failed")
	}

	user := strings.TrimSpace(username)
	if user == "" {
		user = "$USER"
	}
	lingerOut, _, lingerErr := runner.Run(ctx, "loginctl", []string{"show-user", user, "-p", "Linger"}, nil)
	if lingerErr != nil || !strings.Contains(strings.ToLower(string(lingerOut)), "linger=yes") {
		_, _ = fmt.Fprintf(stderr, "WARNING: systemd user lingering is not enabled for %s; the VM may stop on SSH logout. Enable it with: sudo loginctl enable-linger %s\n", user, user)
	}

	_, _ = fmt.Fprintf(stdout, "Installed and enabled %s at %s\n", systemdUnitName, unitPath)
	return nil
}

// UninstallSystemdService disables and removes the systemd --user unit.
func UninstallSystemdService(
	ctx context.Context,
	runner vm.ExecRunner,
	homeDir string,
	stdout io.Writer,
) error {
	if strings.TrimSpace(homeDir) == "" {
		return oops.In(errDomain).New("home directory is required to uninstall systemd service")
	}
	if runner == nil {
		runner = vm.OSExecRunner{}
	}
	_, _, _ = runner.Run(ctx, "systemctl", []string{"--user", "disable", "--now", systemdUnitName}, nil)

	unitPath := systemdUnitPath(homeDir)
	if err := os.Remove(unitPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return oops.In(errDomain).With("path", unitPath).Wrapf(err, "remove systemd unit file")
	}
	if _, stderrBytes, err := runner.Run(ctx, "systemctl", []string{"--user", "daemon-reload"}, nil); err != nil {
		return oops.In(errDomain).With("stderr", strings.TrimSpace(string(stderrBytes))).Wrapf(err, "systemctl --user daemon-reload failed")
	}

	_, _ = fmt.Fprintf(stdout, "Uninstalled %s\n", systemdUnitName)
	return nil
}

// SystemdServiceStatus reports whether the systemd --user unit is installed, enabled, and active.
func SystemdServiceStatus(
	ctx context.Context,
	runner vm.ExecRunner,
	homeDir string,
	stdout io.Writer,
) error {
	if strings.TrimSpace(homeDir) == "" {
		return oops.In(errDomain).New("home directory is required to check systemd service status")
	}
	if runner == nil {
		runner = vm.OSExecRunner{}
	}
	unitPath := systemdUnitPath(homeDir)
	if _, err := os.Stat(unitPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			_, _ = fmt.Fprintf(stdout, "%s is not installed\n", systemdUnitName)
			return nil
		}
		return oops.In(errDomain).With("path", unitPath).Wrapf(err, "stat systemd unit file")
	}

	enabledOut, _, _ := runner.Run(ctx, "systemctl", []string{"--user", "is-enabled", systemdUnitName}, nil)
	activeOut, _, _ := runner.Run(ctx, "systemctl", []string{"--user", "is-active", systemdUnitName}, nil)
	enabled := strings.TrimSpace(string(enabledOut))
	if enabled == "" {
		enabled = "unknown"
	}
	active := strings.TrimSpace(string(activeOut))
	if active == "" {
		active = "unknown"
	}
	_, _ = fmt.Fprintf(stdout, "Unit:    %s\nEnabled: %s\nActive:  %s\n", unitPath, enabled, active)
	return nil
}
