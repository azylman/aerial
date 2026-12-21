//go:build !windows

package installer

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/samber/oops"
)

// SpawnDetachedUpdater starts the POSIX updater script in a new session with logs written
// to desktop-update.log (0600) inside args.LogDir.
func SpawnDetachedUpdater(args MacUpdaterArgs) error {
	if args.OldPID <= 0 {
		return oops.In(errDomain).With("old_pid", args.OldPID).New("old PID must be positive")
	}
	if strings.TrimSpace(args.AppDir) == "" ||
		strings.TrimSpace(args.StagedApp) == "" ||
		strings.TrimSpace(args.StageDir) == "" ||
		strings.TrimSpace(args.BackupDir) == "" ||
		strings.TrimSpace(args.ErrFile) == "" ||
		strings.TrimSpace(args.LogDir) == "" {
		return oops.In(errDomain).New("all macOS updater paths are required")
	}

	if err := os.MkdirAll(args.LogDir, 0o700); err != nil {
		return oops.In(errDomain).With("log_dir", args.LogDir).Wrapf(err, "create updater log directory")
	}
	logPath := filepath.Join(args.LogDir, "desktop-update.log")
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return oops.In(errDomain).With("log_path", logPath).Wrapf(err, "open updater log file")
	}
	defer func() { _ = logFile.Close() }()

	cmd := exec.Command(
		"/bin/sh",
		"-c",
		BuildMacUpdaterScript(),
		"--",
		strconv.Itoa(args.OldPID),
		args.AppDir,
		args.StagedApp,
		args.StageDir,
		args.BackupDir,
		args.ErrFile,
	)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return oops.In(errDomain).Wrapf(err, "start detached macOS updater")
	}
	if err := cmd.Process.Release(); err != nil {
		return oops.In(errDomain).Wrapf(err, "release detached macOS updater")
	}
	return nil
}
