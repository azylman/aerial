//go:build darwin

package main

import (
	"context"
	"log/slog"
	"os"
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
	if err := run(context.Background()); err != nil {
		slog.Error("aerial desktop exited with error", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "resolve user home directory")
	}
	supportDir := filepath.Join(homeDir, "Library", "Application Support", "Aerial")
	imageDir := filepath.Join(supportDir, "images")

	driver, err := vm.NewLimaDriver(vm.LimaDriverConfig{})
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "initialize Lima VM driver")
	}

	fetcher := installer.NewReleaseFetcher(installer.ReleaseFetcherConfig{})
	prefsStore := NewFilePrefsStore(filepath.Join(supportDir, "prefs.json"))
	launchAgent := NewDarwinLaunchAgentManager(DefaultLaunchAgentPlistPath(homeDir), "")
	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:         driver,
		Fetcher:        fetcher,
		PrefsStore:     prefsStore,
		LaunchAgent:    launchAgent,
		DesktopVersion: releaseVersion,
		ReleaseVersion: vmReleaseVersion,
		ImageDir:       imageDir,
		InitialProfile: ResourceProfileStandard,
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
