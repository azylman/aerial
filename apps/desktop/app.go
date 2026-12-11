//go:build darwin

package main

import (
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
			ActivationPolicy: application.ActivationPolicyRegular,
		},
		ShouldQuit: func() bool {
			quitting.Store(true)
			return true
		},
	})

	svc.SetBrowserOpener(app.Browser.OpenURL)
	svc.SetQuitter(func() {
		quitting.Store(true)
		app.Quit()
	})

	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:          "aerial-tray-popover",
		Title:         "Aerial",
		Width:         380,
		Height:        540,
		Frameless:     true,
		Hidden:        true,
		AlwaysOnTop:   true,
		DisableResize: true,
	})
	svc.SetHider(func() {
		window.Hide()
	})

	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		handleWindowClosing(&quitting, e.Cancel, func() {
			window.Hide()
		})
	})

	lifecycle := newPopoverLifecycle(&quitting, 0, nil)
	window.OnWindowEvent(events.Common.WindowLostFocus, func(_ *application.WindowEvent) {
		lifecycle.OnLostFocus(func() {
			window.Hide()
		})
	})

	app.Event.OnApplicationEvent(events.Mac.ApplicationWillTerminate, func(_ *application.ApplicationEvent) {
		quitting.Store(true)
	})

	app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(_ *application.ApplicationEvent) {
		window.Show()
		window.Focus()
	})

	trayIcons, err := newTrayIconSet(trayIconTemplate, true)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "build tray icon set")
	}

	systemTray := app.SystemTray.New()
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
		},
	})

	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(_ *application.ApplicationEvent) {
		systemTray.ShowWindow()
	})

	return app, nil
}
