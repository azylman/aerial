package main

import (
	"bytes"
	"image"
	"image/png"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTrayIconTemplate_Valid36x36PNG(t *testing.T) {
	t.Parallel()

	img, err := png.Decode(bytes.NewReader(trayIconTemplate))
	require.NoError(t, err)
	require.Equal(t, image.Rect(0, 0, 36, 36), img.Bounds())

	hasTransparent := false
	hasOpaque := false
	bounds := img.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			_, _, _, a := img.At(x, y).RGBA()
			if a == 0 {
				hasTransparent = true
			}
			if a > 0 {
				hasOpaque = true
			}
		}
	}

	assert.True(t, hasTransparent, "tray icon should contain transparent background pixels")
	assert.True(t, hasOpaque, "tray icon should contain non-transparent foreground pixels")
}

func TestTrayIconColor_Valid64x64PNG(t *testing.T) {
	t.Parallel()

	img, err := png.Decode(bytes.NewReader(trayIconColor))
	require.NoError(t, err)
	require.Equal(t, image.Rect(0, 0, 64, 64), img.Bounds())

	hasColor := false
	bounds := img.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, a := img.At(x, y).RGBA()
			if a > 0 && (r > 0 || g > 0 || b > 0) {
				hasColor = true
				break
			}
		}
		if hasColor {
			break
		}
	}

	assert.True(t, hasColor, "color tray icon should contain visible non-black pixels")
}
