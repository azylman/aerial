// Package theme embeds Aerial's shared dual-theme CSS tokens, theme sync script,
// and brand crest SVGs for first-party Go HTTP handlers.
package theme

import _ "embed"

// TokensCSS is the canonical Obsidian Glass (dark) and Ice Slate & Indigo Cobalt (light)
// CSS custom properties stylesheet.
//
//go:embed aerial-tokens.css
var TokensCSS string

// ThemeJS is the framework-free shared light/dark theme synchronization script.
//
//go:embed aerial-theme.js
var ThemeJS string

// MarkDarkSVG is the Aerial XVX V-Fin crest SVG for dark surfaces.
//
//go:embed aerial-mark.svg
var MarkDarkSVG string

// MarkLightSVG is the Aerial XVX V-Fin crest SVG for light surfaces.
//
//go:embed aerial-mark-light.svg
var MarkLightSVG string
