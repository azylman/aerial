//go:build darwin

package main

import (
	"sync/atomic"

	"github.com/samber/oops"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

type wailsEventEmitter struct {
	app *application.App
}

func (e wailsEventEmitter) Emit(event string, data any) {
	e.app.Event.Emit(event, data)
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

	svc.SetEmitter(wailsEventEmitter{app: app})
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
		Hidden:        false,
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

	systemTray := app.SystemTray.New()
	systemTray.SetTemplateIcon(trayIconTemplate)
	systemTray.SetTooltip("Aerial Local Cluster")
	systemTray.AttachWindow(window).WindowOffset(6)
	systemTray.OnClick(func() {
		lifecycle.OnTrayClick(window.IsVisible, systemTray.ShowWindow, systemTray.HideWindow)
	})

	return app, nil
}
