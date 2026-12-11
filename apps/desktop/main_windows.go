//go:build windows

package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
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

func resolveWindowsAppDataDir() (string, error) {
	if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
		return filepath.Join(localAppData, "Aerial"), nil
	}
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "resolve windows user config directory")
	}
	return filepath.Join(configDir, "Aerial"), nil
}

func configureLogging() func() {
	appDataDir, err := resolveWindowsAppDataDir()
	if err != nil {
		return func() {}
	}
	if err := os.MkdirAll(appDataDir, 0o700); err != nil {
		return func() {}
	}
	f, err := os.OpenFile(filepath.Join(appDataDir, "desktop.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return func() {}
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(io.MultiWriter(os.Stderr, f), nil)))
	return func() { _ = f.Close() }
}

func run(ctx context.Context) error {
	appDataDir, err := resolveWindowsAppDataDir()
	if err != nil {
		return err
	}
	imageDir := filepath.Join(appDataDir, "images")
	distroDir := filepath.Join(appDataDir, "wsl", "aerial")

	driver, err := vm.NewWSL2Driver(vm.WSL2DriverConfig{
		DistroDir: distroDir,
	})
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "initialize WSL2 VM driver")
	}
	defer func() { _ = driver.Close() }()

	fetcher := installer.NewReleaseFetcher(installer.ReleaseFetcherConfig{
		AssetSuffix: "-rootfs.tar.gz",
	})
	prefsStore := NewFilePrefsStore(filepath.Join(appDataDir, "prefs.json"))
	launchAgent := NewWindowsStartupManager(newHKCURunRegistryStore(), "")
	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:                 driver,
		Fetcher:                fetcher,
		PrefsStore:             prefsStore,
		LaunchAgent:            launchAgent,
		DesktopVersion:         releaseVersion,
		ReleaseVersion:         vmReleaseVersion,
		ImageDir:               imageDir,
		LogDir:                 appDataDir,
		InitialProfile:         ResourceProfileStandard,
		DisableResourceProfile: true,
	})
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "initialize desktop service")
	}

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
