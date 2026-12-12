package main

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"

	"github.com/azylman/aerial/apps/desktop/internal/vm"
	"github.com/samber/oops"
)

const trayIconErrDomain = "desktop.tray_icon"

var (
	badgeColorRunning  = color.NRGBA{R: 0x22, G: 0xc5, B: 0x5e, A: 0xff}
	badgeColorStarting = color.NRGBA{R: 0xf5, G: 0x9e, B: 0x0b, A: 0xff}
	badgeColorError    = color.NRGBA{R: 0xef, G: 0x44, B: 0x44, A: 0xff}
	badgeColorOutline  = color.NRGBA{R: 0x0f, G: 0x17, B: 0x2a, A: 0xdc}
	badgeColorTemplate = color.NRGBA{R: 0x00, G: 0x00, B: 0x00, A: 0xff}
)

// trayIconSet caches pre-rendered PNG tray icons for each VM lifecycle state.
type trayIconSet struct {
	base  []byte
	icons map[vm.VMState][]byte
}

// newTrayIconSet decodes basePNG and pre-renders state-aware tray icon variants
// for running, starting, stopped, not_installed, and error states.
func newTrayIconSet(basePNG []byte, isTemplate bool) (*trayIconSet, error) {
	decoded, err := png.Decode(bytes.NewReader(basePNG))
	if err != nil {
		return nil, oops.In(trayIconErrDomain).Wrapf(err, "decode base tray icon PNG")
	}

	baseImg := cloneNRGBA(decoded)
	dimmedImg := dimNRGBA(baseImg)

	dimmedPNG, err := encodePNG(dimmedImg)
	if err != nil {
		return nil, oops.In(trayIconErrDomain).Wrapf(err, "encode dimmed tray icon")
	}

	runningImg := cloneNRGBA(baseImg)
	drawStateBadge(runningImg, vm.VMStateRunning, isTemplate)
	runningPNG, err := encodePNG(runningImg)
	if err != nil {
		return nil, oops.In(trayIconErrDomain).Wrapf(err, "encode running tray icon")
	}

	startingImg := cloneNRGBA(baseImg)
	drawStateBadge(startingImg, vm.VMStateStarting, isTemplate)
	startingPNG, err := encodePNG(startingImg)
	if err != nil {
		return nil, oops.In(trayIconErrDomain).Wrapf(err, "encode starting tray icon")
	}

	errorImg := cloneNRGBA(baseImg)
	drawStateBadge(errorImg, vm.VMStateError, isTemplate)
	errorPNG, err := encodePNG(errorImg)
	if err != nil {
		return nil, oops.In(trayIconErrDomain).Wrapf(err, "encode error tray icon")
	}

	baseCopy := append([]byte(nil), basePNG...)
	return &trayIconSet{
		base: baseCopy,
		icons: map[vm.VMState][]byte{
			vm.VMStateRunning:      runningPNG,
			vm.VMStateStarting:     startingPNG,
			vm.VMStateStopped:      dimmedPNG,
			vm.VMStateNotInstalled: dimmedPNG,
			vm.VMStateError:        errorPNG,
		},
	}, nil
}

// iconForState returns the pre-rendered PNG bytes for state, falling back to the base icon.
func (s *trayIconSet) iconForState(state vm.VMState) []byte {
	if icon, ok := s.icons[state]; ok {
		return icon
	}
	return s.base
}

func cloneNRGBA(src image.Image) *image.NRGBA {
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

func dimNRGBA(src *image.NRGBA) *image.NRGBA {
	b := src.Bounds()
	dst := image.NewNRGBA(b)
	copy(dst.Pix, src.Pix)
	for i := 3; i < len(dst.Pix); i += 4 {
		dst.Pix[i] = dst.Pix[i] / 2
	}
	return dst
}

func encodePNG(img image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, oops.In(trayIconErrDomain).Wrapf(err, "encode PNG")
	}
	return buf.Bytes(), nil
}

func drawStateBadge(img *image.NRGBA, state vm.VMState, isTemplate bool) {
	b := img.Bounds()
	minDim := min(b.Dx(), b.Dy())
	if minDim <= 0 {
		return
	}

	r := max(3.0, float64(minDim)*0.20)
	margin := max(1.0, float64(minDim)*0.04)
	cx := float64(b.Max.X) - margin - r
	cy := float64(b.Max.Y) - margin - r

	if isTemplate {
		drawTemplateBadge(img, cx, cy, r, state)
		return
	}

	var fill color.NRGBA
	switch state {
	case vm.VMStateRunning:
		fill = badgeColorRunning
	case vm.VMStateStarting:
		fill = badgeColorStarting
	case vm.VMStateError:
		fill = badgeColorError
	default:
		return
	}
	drawColorDot(img, cx, cy, r, fill, badgeColorOutline)
}

func drawColorDot(img *image.NRGBA, cx, cy, r float64, fill, outline color.NRGBA) {
	b := img.Bounds()
	innerR := max(1.0, r-max(1.0, r*0.18))
	minX := max(b.Min.X, int(math.Floor(cx-r-1)))
	maxX := min(b.Max.X-1, int(math.Ceil(cx+r+1)))
	minY := max(b.Min.Y, int(math.Floor(cy-r-1)))
	maxY := min(b.Max.Y-1, int(math.Ceil(cy+r+1)))

	for y := minY; y <= maxY; y++ {
		dy := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			dx := float64(x) + 0.5 - cx
			dist := math.Hypot(dx, dy)
			switch {
			case dist <= innerR:
				img.SetNRGBA(x, y, fill)
			case dist <= r:
				img.SetNRGBA(x, y, outline)
			}
		}
	}
}

const templateBadgeHaloWidth = 1.8

func drawTemplateBadge(img *image.NRGBA, cx, cy, r float64, state vm.VMState) {
	b := img.Bounds()
	haloR := r + templateBadgeHaloWidth
	minX := max(b.Min.X, int(math.Floor(cx-haloR-1)))
	maxX := min(b.Max.X-1, int(math.Ceil(cx+haloR+1)))
	minY := max(b.Min.Y, int(math.Floor(cy-haloR-1)))
	maxY := min(b.Max.Y-1, int(math.Ceil(cy+haloR+1)))

	clearPixel := color.NRGBA{R: 0, G: 0, B: 0, A: 0}

	for y := minY; y <= maxY; y++ {
		dy := float64(y) + 0.5 - cy
		for x := minX; x <= maxX; x++ {
			dx := float64(x) + 0.5 - cx
			dist := math.Hypot(dx, dy)
			if dist > haloR {
				continue
			}
			if dist > r {
				img.SetNRGBA(x, y, clearPixel)
				continue
			}
			switch state {
			case vm.VMStateRunning:
				img.SetNRGBA(x, y, badgeColorTemplate)
			case vm.VMStateStarting:
				if dist >= r*0.55 {
					img.SetNRGBA(x, y, badgeColorTemplate)
				} else {
					img.SetNRGBA(x, y, clearPixel)
				}
			case vm.VMStateError:
				switch {
				case dist >= r*0.62 || dist <= r*0.34:
					img.SetNRGBA(x, y, badgeColorTemplate)
				default:
					img.SetNRGBA(x, y, clearPixel)
				}
			}
		}
	}
}
