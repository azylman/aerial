//go:build darwin

package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/azylman/aerial/apps/desktop/internal/installer"
	"github.com/azylman/aerial/apps/desktop/internal/vm"
	"github.com/samber/oops"
)

var (
	releaseVersion   = "dev"
	vmReleaseVersion = "latest"
)

func main() {
	closeLog := configureLogging()
	defer closeLog()

	if err := run(context.Background()); err != nil {
		slog.Error("aerial desktop exited with error", "error", err)
		os.Exit(1)
	}
}

func configureLogging() func() {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return func() {}
	}
	logDir := filepath.Join(homeDir, "Library", "Logs", "Aerial")
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return func() {}
	}
	f, err := os.OpenFile(filepath.Join(logDir, "desktop.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return func() {}
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(io.MultiWriter(os.Stderr, f), nil)))
	return func() { _ = f.Close() }
}

func run(ctx context.Context) error {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "resolve user home directory")
	}
	supportDir := filepath.Join(homeDir, "Library", "Application Support", "Aerial")
	imageDir := filepath.Join(supportDir, "images")
	logDir := filepath.Join(homeDir, "Library", "Logs", "Aerial")

	execPath, err := os.Executable()
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "resolve desktop executable path")
	}
	if resolved, evalErr := filepath.EvalSymlinks(execPath); evalErr == nil {
		execPath = resolved
	}

	limaCfg, err := vm.DefaultLimaDriverConfig(homeDir, execPath, exec.LookPath)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "resolve Lima VM driver configuration")
	}
	driver, err := vm.NewLimaDriver(limaCfg)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "initialize Lima VM driver")
	}

	fetcher := installer.NewReleaseFetcher(installer.ReleaseFetcherConfig{})
	prefsStore := NewFilePrefsStore(filepath.Join(supportDir, "prefs.json"))
	launchAgent := NewDarwinLaunchAgentManager(DefaultLaunchAgentPlistPath(homeDir), "")

	var (
		appBundlePath       string
		selfUpdater         SelfUpdater
		selfUpdateErrorPath string
	)
	if resolvedApp, resolveErr := installer.ResolveAppBundlePath(execPath); resolveErr != nil {
		slog.Info("in-app self-update disabled for executable path", "path", execPath, "error", resolveErr)
	} else if mkErr := os.MkdirAll(supportDir, 0o700); mkErr != nil {
		slog.Warn("failed to prepare support directory; disabling in-app self-update", "dir", supportDir, "error", mkErr)
	} else {
		appBundlePath = resolvedApp
		selfUpdateErrorPath = filepath.Join(supportDir, "self-update-error.txt")
		selfUpdater = installer.NewMacSelfUpdater(fetcher, "/usr/bin/tar")
	}

	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:                  driver,
		Fetcher:                 fetcher,
		PrefsStore:              prefsStore,
		LaunchAgent:             launchAgent,
		SleepInhibitor:          NewCaffeinateInhibitor(os.Getpid()),
		SelfUpdater:             selfUpdater,
		AppBundlePath:           appBundlePath,
		SelfUpdateErrorPath:     selfUpdateErrorPath,
		DefaultKeepAwakeOnPower: func() bool { return defaultKeepAwakeOnPower(DetectMacHasBattery()) },
		DesktopVersion:          releaseVersion,
		ReleaseVersion:          vmReleaseVersion,
		ImageDir:                imageDir,
		LogDir:                  logDir,
		InitialProfile:          ResourceProfileStandard,
	})
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "initialize desktop service")
	}
	defer func() { _ = svc.Close() }()

	app, err := newDesktopApp(svc)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "initialize Wails application")
	}

	svc.StartPolling(ctx, 5*time.Second)
	defer svc.StopPolling()

	if svc.GetPreferences().AutoStartVM {
		go func() {
			st, statusErr := svc.Status(ctx)
			if statusErr == nil && st.State == vm.VMStateRunning {
				return
			}
			if startErr := svc.Start(ctx); startErr != nil {
				slog.Warn("auto-start VM failed", "error", startErr)
			}
		}()
	}

	if err := app.Run(); err != nil {
		return oops.In(errDomain).Wrapf(err, "run Wails application")
	}
	return nil
}
