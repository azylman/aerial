//go:build darwin

package main

import (
	"context"
	"log/slog"
	"sync/atomic"

	"github.com/azylman/aerial/apps/desktop/internal/vm"
	"github.com/samber/oops"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

type wailsEventEmitter struct {
	app      *application.App
	onStatus func(vm.VMStatus)
}

func (e wailsEventEmitter) Emit(event string, data any) {
	e.app.Event.Emit(event, data)
	if event == EventVMStatus && e.onStatus != nil {
		if st, ok := data.(vm.VMStatus); ok {
			e.onStatus(st)
		}
	}
}

func newDesktopApp(svc *DesktopService) (*application.App, error) {
	distFS, err := frontendDistFS()
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "load frontend assets")
	}

	var quitting atomic.Bool
	var systemTray *application.SystemTray

	app := application.New(application.Options{
		Name:        "Aerial",
		Description: "Aerial Local Cluster",
		Services: []application.Service{
			application.NewService(svc),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(distFS),
		},
		Mac: application.MacOptions{
			ActivationPolicy: application.ActivationPolicyAccessory,
		},
		ShouldQuit: func() bool {
			quitting.Store(true)
			return true
		},
	})

	requestQuit := func() {
		if !shouldConfirmQuit(svc.Snapshot().Status.State) {
			quitting.Store(true)
			app.Quit()
			return
		}
		dlg := app.Dialog.Question().
			SetTitle("Quit Aerial?").
			SetMessage("Aerial is currently running in the background. Would you like to stop it before quitting?")
		stopBtn := dlg.AddButton("Stop & Quit").OnClick(func() {
			go func() {
				if err := svc.StopAndQuit(context.Background()); err != nil {
					slog.Warn("stop and quit failed", "error", err)
				}
			}()
		})
		dlg.AddButton("Keep Running & Quit").OnClick(func() {
			quitting.Store(true)
			app.Quit()
		})
		cancelBtn := dlg.AddButton("Cancel")
		dlg.SetDefaultButton(stopBtn)
		dlg.SetCancelButton(cancelBtn)
		dlg.Show()
	}

	svc.SetBrowserOpener(app.Browser.OpenURL)
	svc.SetQuitter(requestQuit)
	svc.SetForceQuitter(func() {
		quitting.Store(true)
		app.Quit()
	})

	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:           "aerial-tray-popover",
		Title:          "Aerial",
		Width:          340,
		Height:         340,
		Frameless:      true,
		Hidden:         true,
		AlwaysOnTop:    true,
		DisableResize:  true,
		BackgroundType: application.BackgroundTypeTranslucent,
		Mac: application.MacWindow{
			Backdrop: application.MacBackdropTranslucent,
		},
	})
	svc.SetHider(func() {
		window.Hide()
	})
	svc.SetPopoverResizer(func(height int) {
		window.SetSize(340, height)
		if systemTray != nil && window.IsVisible() {
			_ = systemTray.PositionWindow(window, 6)
		}
	})

	onboardingWin := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:           "aerial-onboarding",
		Title:          "Welcome to Aerial",
		Width:          520,
		Height:         480,
		URL:            "/?view=onboarding",
		Hidden:         true,
		DisableResize:  true,
		BackgroundType: application.BackgroundTypeTranslucent,
		Mac: application.MacWindow{
			TitleBar: application.MacTitleBarHiddenInsetUnified,
			Backdrop: application.MacBackdropTranslucent,
		},
	})

	settingsWin := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:           "aerial-settings",
		Title:          "Aerial Settings",
		Width:          560,
		Height:         520,
		URL:            "/?view=settings",
		Hidden:         true,
		BackgroundType: application.BackgroundTypeTranslucent,
		Mac: application.MacWindow{
			TitleBar: application.MacTitleBarHiddenInsetUnified,
			Backdrop: application.MacBackdropTranslucent,
		},
	})

	showWindow := func(w *application.WebviewWindow) {
		w.Center()
		w.Show()
		w.Focus()
	}
	svc.SetOnboardingShower(func() {
		showWindow(onboardingWin)
	})
	svc.SetSettingsShower(func() {
		showWindow(settingsWin)
	})

	for _, w := range []*application.WebviewWindow{window, onboardingWin, settingsWin} {
		win := w
		win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
			handleWindowClosing(&quitting, e.Cancel, func() {
				win.Hide()
			})
		})
	}

	appMenu := app.Menu.New()
	aerialMenu := appMenu.AddSubmenu("Aerial")
	aerialMenu.Add("Settings").SetAccelerator("CmdOrCtrl+,").OnClick(func(_ *application.Context) {
		showWindow(settingsWin)
	})
	aerialMenu.AddSeparator()
	aerialMenu.AddRole(application.Hide)
	aerialMenu.AddSeparator()
	aerialMenu.Add("Quit Aerial").SetAccelerator("CmdOrCtrl+Q").OnClick(func(_ *application.Context) {
		requestQuit()
	})
	windowMenu := appMenu.AddSubmenu("Window")
	windowMenu.Add("Close Window").SetAccelerator("CmdOrCtrl+W").OnClick(func(_ *application.Context) {
		if w := app.Window.Current(); w != nil {
			w.Hide()
		}
	})
	app.Menu.SetApplicationMenu(appMenu)

	lifecycle := newPopoverLifecycle(&quitting, 0, nil)
	window.OnWindowEvent(events.Common.WindowLostFocus, func(_ *application.WindowEvent) {
		lifecycle.OnLostFocus(func() {
			window.Hide()
		})
	})

	app.Event.OnApplicationEvent(events.Mac.ApplicationWillTerminate, func(_ *application.ApplicationEvent) {
		quitting.Store(true)
	})

	trayIcons, err := newTrayIconSet(trayIconTemplate, true)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "build tray icon set")
	}

	systemTray = app.SystemTray.New()
	systemTray.SetTemplateIcon(trayIcons.iconForState(svc.Snapshot().Status.State))
	systemTray.AttachWindow(window).WindowOffset(6)
	systemTray.OnClick(func() {
		lifecycle.OnTrayClick(window.IsVisible, systemTray.ShowWindow, systemTray.HideWindow)
	})

	syncTray := attachTrayMenu(app, systemTray, svc)
	svc.SetEmitter(wailsEventEmitter{
		app: app,
		onStatus: func(st vm.VMStatus) {
			systemTray.SetTemplateIcon(trayIcons.iconForState(st.State))
			syncTray(st)
			if svc.Snapshot().SetupComplete && onboardingWin.IsVisible() {
				onboardingWin.Hide()
			}
		},
	})

	app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(_ *application.ApplicationEvent) {
		systemTray.ShowWindow()
	})

	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(_ *application.ApplicationEvent) {
		systemTray.ShowWindow()
	})

	return app, nil
}
