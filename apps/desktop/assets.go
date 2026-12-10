package main

import (
	"embed"
	"io/fs"

	"github.com/samber/oops"
)

const assetsErrDomain = "desktop.assets"

//go:embed all:frontend/dist
var frontendAssets embed.FS

// frontendDistFS returns the embedded frontend/dist subtree for Wails AssetFileServerFS.
func frontendDistFS() (fs.FS, error) {
	sub, err := fs.Sub(frontendAssets, "frontend/dist")
	if err != nil {
		return nil, oops.In(assetsErrDomain).Wrapf(err, "open embedded frontend/dist")
	}
	return sub, nil
}

// trayIconTemplate is a 36x36 (@2x Retina) monochrome black-on-transparent
// macOS menu bar template icon rendered from the Aerial XVX silhouette.
//
//go:embed tray-icon-template.png
var trayIconTemplate []byte

// trayIconColor is a 64x64 color PNG tray icon derived from web/site/public/icon-512.png
// for visibility on Windows 11 dark and light taskbars.
//
//go:embed tray-icon-color.png
var trayIconColor []byte
