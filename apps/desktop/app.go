//go:build darwin

package main

import (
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
	})

	svc.SetEmitter(wailsEventEmitter{app: app})
	svc.SetBrowserOpener(app.Browser.OpenURL)
	svc.SetQuitter(app.Quit)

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

	app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(_ *application.ApplicationEvent) {
		window.Show()
		window.Focus()
	})

	systemTray := app.SystemTray.New()
	systemTray.SetIcon(trayIconLight)
	systemTray.SetDarkModeIcon(trayIconDark)
	systemTray.SetTooltip("Aerial Local Cluster")
	systemTray.AttachWindow(window).WindowOffset(6)

	return app, nil
}
