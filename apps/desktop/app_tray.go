//go:build darwin || windows

package main

import (
	"context"
	"log/slog"
	"sync/atomic"

	"github.com/azylman/aerial/apps/desktop/internal/vm"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func attachTrayMenu(app *application.App, systemTray *application.SystemTray, svc *DesktopService) func(vm.VMStatus) {
	var startStopIsStop atomic.Bool
	trayMenu := app.Menu.New()
	openConsoleItem := trayMenu.Add("Open Console")
	openWizardItem := trayMenu.Add("Open Setup Wizard")
	startStopItem := trayMenu.Add("Start Aerial")
	trayMenu.AddSeparator()
	settingsItem := trayMenu.Add("Settings...")
	trayMenu.AddSeparator()
	quitItem := trayMenu.Add("Quit Aerial")

	openConsoleItem.OnClick(func(_ *application.Context) {
		go func() {
			if _, err := svc.OpenConsole(context.Background()); err != nil {
				slog.Warn("tray open console failed", "error", err)
			}
		}()
	})
	openWizardItem.OnClick(func(_ *application.Context) {
		go func() {
			if _, err := svc.OpenSetupWizard(context.Background()); err != nil {
				slog.Warn("tray open setup wizard failed", "error", err)
			}
		}()
	})
	startStopItem.OnClick(func(_ *application.Context) {
		isStop := startStopIsStop.Load()
		go func() {
			if isStop {
				if err := svc.Stop(context.Background()); err != nil {
					slog.Warn("tray stop cluster failed", "error", err)
				}
				return
			}
			if err := svc.Start(context.Background()); err != nil {
				slog.Warn("tray start cluster failed", "error", err)
			}
		}()
	})
	settingsItem.OnClick(func(_ *application.Context) {
		if err := svc.ShowSettings(); err != nil {
			slog.Warn("tray open settings failed", "error", err)
		}
	})
	quitItem.OnClick(func(_ *application.Context) {
		if err := svc.Quit(); err != nil {
			slog.Warn("tray quit failed", "error", err)
		}
	})

	syncTray := func(st vm.VMStatus) {
		snap := svc.Snapshot()
		systemTray.SetTooltip(formatTrayTooltip(st.State))
		ms := computeTrayMenuState(st.State, snap.ActiveOp != "", snap.SetupComplete)
		startStopIsStop.Store(ms.StartStopIsStop)
		openConsoleItem.SetEnabled(ms.OpenConsoleEnabled)
		openWizardItem.SetEnabled(ms.OpenWizardEnabled)
		startStopItem.SetLabel(ms.StartStopLabel)
		startStopItem.SetEnabled(ms.StartStopEnabled)
		trayMenu.Update()
	}

	systemTray.SetMenu(trayMenu)
	systemTray.OnRightClick(func() {
		systemTray.OpenMenu()
	})
	syncTray(svc.Snapshot().Status)
	return syncTray
}
