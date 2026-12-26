package server

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"strconv"
	"strings"

	"github.com/samber/oops"
)

// OverlayMode selects the server-side visual annotation drawn onto captured screenshots.
type OverlayMode string

const (
	OverlayNone  OverlayMode = ""
	OverlayBoxes OverlayMode = "boxes"
	OverlayGrid  OverlayMode = "grid"
)

// ParseOverlayMode validates and normalizes an overlay mode string.
func ParseOverlayMode(raw string) (OverlayMode, error) {
	switch OverlayMode(strings.ToLower(strings.TrimSpace(raw))) {
	case OverlayNone:
		return OverlayNone, nil
	case OverlayBoxes:
		return OverlayBoxes, nil
	case OverlayGrid:
		return OverlayGrid, nil
	default:
		return OverlayNone, oops.In(errDomain).Errorf("invalid overlay mode %q: expected boxes, grid, or empty", raw)
	}
}

// OverlayBox describes an interactive element hit-box in CSS viewport pixels.
// X and Y are the rounded center coordinates matching Input.dispatchMouseEvent.
type OverlayBox struct {
	Index  int    `json:"index"`
	Tag    string `json:"tag"`
	Text   string `json:"text"`
	X      int    `json:"x"`
	Y      int    `json:"y"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

const (
	glyphWidth        = 5
	glyphHeight       = 7
	glyphSpacing      = 1
	boxBorderWidth    = 2
	defaultGridStep   = 100
	minGridStep       = 10
	gridLineThickness = 1
)

// digitGlyphs encodes ASCII digits '0'-'9' as 5x7 monochrome bitmaps (bit 4 is leftmost pixel).
var digitGlyphs = [10][glyphHeight]byte{
	{0x0E, 0x11, 0x13, 0x15, 0x19, 0x11, 0x0E}, // 0
	{0x04, 0x0C, 0x04, 0x04, 0x04, 0x04, 0x0E}, // 1
	{0x0E, 0x11, 0x01, 0x06, 0x08, 0x10, 0x1F}, // 2
	{0x1E, 0x01, 0x01, 0x0E, 0x01, 0x01, 0x1E}, // 3
	{0x02, 0x06, 0x0A, 0x12, 0x1F, 0x02, 0x02}, // 4
	{0x1F, 0x10, 0x1E, 0x01, 0x01, 0x11, 0x0E}, // 5
	{0x06, 0x08, 0x10, 0x1E, 0x11, 0x11, 0x0E}, // 6
	{0x1F, 0x01, 0x02, 0x04, 0x08, 0x08, 0x08}, // 7
	{0x0E, 0x11, 0x11, 0x0E, 0x11, 0x11, 0x0E}, // 8
	{0x0E, 0x11, 0x11, 0x0F, 0x01, 0x02, 0x0C}, // 9
}

var boxPalette = []color.NRGBA{
	{R: 225, G: 29, B: 72, A: 255},  // crimson
	{R: 37, G: 99, B: 235, A: 255},  // royal blue
	{R: 5, G: 150, B: 105, A: 255},  // emerald
	{R: 217, G: 119, B: 6, A: 255},  // amber
	{R: 124, G: 58, B: 237, A: 255}, // violet
}

var (
	badgeTextColor = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	gridLineColor  = color.NRGBA{R: 0, G: 180, B: 220, A: 110}
	gridBadgeColor = color.NRGBA{R: 15, G: 23, B: 42, A: 195}
)

func decodePNGToRGBA(pngBytes []byte) (*image.RGBA, error) {
	src, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "decode png screenshot")
	}
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst, nil
}

func encodeRGBAToPNG(img *image.RGBA) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "encode overlay png")
	}
	return buf.Bytes(), nil
}

func overlayScale(imgBounds image.Rectangle, vp ViewportMetrics) (float64, float64) {
	scaleX := 1.0
	scaleY := 1.0
	if vp.Width > 0 {
		scaleX = float64(imgBounds.Dx()) / float64(vp.Width)
	}
	if vp.Height > 0 {
		scaleY = float64(imgBounds.Dy()) / float64(vp.Height)
	}
	return scaleX, scaleY
}

func clampInt(val, lo, hi int) int {
	if val < lo {
		return lo
	}
	if val > hi {
		return hi
	}
	return val
}

func blendPixel(img *image.RGBA, x, y int, c color.NRGBA) {
	if !image.Pt(x, y).In(img.Bounds()) || c.A == 0 {
		return
	}
	if c.A == 255 {
		img.SetRGBA(x, y, color.RGBA{R: c.R, G: c.G, B: c.B, A: 255})
		return
	}
	dst := img.RGBAAt(x, y)
	srcA := uint32(c.A)
	invA := 255 - srcA
	outR := (uint32(c.R)*srcA + uint32(dst.R)*invA + 127) / 255
	outG := (uint32(c.G)*srcA + uint32(dst.G)*invA + 127) / 255
	outB := (uint32(c.B)*srcA + uint32(dst.B)*invA + 127) / 255
	outA := srcA + (uint32(dst.A)*invA+127)/255
	img.SetRGBA(x, y, color.RGBA{
		R: uint8(min(outR, 255)),
		G: uint8(min(outG, 255)),
		B: uint8(min(outB, 255)),
		A: uint8(min(outA, 255)),
	})
}

func fillRect(img *image.RGBA, x0, y0, x1, y1 int, c color.NRGBA) {
	b := img.Bounds()
	cx0 := clampInt(x0, b.Min.X, b.Max.X)
	cy0 := clampInt(y0, b.Min.Y, b.Max.Y)
	cx1 := clampInt(x1, b.Min.X, b.Max.X)
	cy1 := clampInt(y1, b.Min.Y, b.Max.Y)
	for y := cy0; y < cy1; y++ {
		for x := cx0; x < cx1; x++ {
			blendPixel(img, x, y, c)
		}
	}
}

func strokeRect(img *image.RGBA, x0, y0, x1, y1, thickness int, c color.NRGBA) {
	fillRect(img, x0, y0, x1, min(y1, y0+thickness), c)
	fillRect(img, x0, max(y0, y1-thickness), x1, y1, c)
	fillRect(img, x0, y0, min(x1, x0+thickness), y1, c)
	fillRect(img, max(x0, x1-thickness), y0, x1, y1, c)
}

func drawBadge(img *image.RGBA, x, y int, digits string, fontScale int, bg, fg color.NRGBA) {
	if digits == "" || fontScale <= 0 {
		return
	}
	b := img.Bounds()
	pad := 2 * fontScale
	textW := len(digits)*glyphWidth*fontScale + (len(digits)-1)*glyphSpacing*fontScale
	textH := glyphHeight * fontScale
	badgeW := textW + 2*pad
	badgeH := textH + 2*pad

	bx := clampInt(x, b.Min.X, max(b.Min.X, b.Max.X-badgeW))
	by := clampInt(y, b.Min.Y, max(b.Min.Y, b.Max.Y-badgeH))
	fillRect(img, bx, by, bx+badgeW, by+badgeH, bg)

	cursorX := bx + pad
	cursorY := by + pad
	for i := range len(digits) {
		ch := digits[i]
		if ch < '0' || ch > '9' {
			continue
		}
		glyph := digitGlyphs[ch-'0']
		for row, bits := range glyph {
			for col := range glyphWidth {
				if bits&(1<<(glyphWidth-1-col)) == 0 {
					continue
				}
				px := cursorX + col*fontScale
				py := cursorY + row*fontScale
				fillRect(img, px, py, px+fontScale, py+fontScale, fg)
			}
		}
		cursorX += (glyphWidth + glyphSpacing) * fontScale
	}
}

func boxColorForIndex(index int) color.NRGBA {
	idx := index % len(boxPalette)
	if idx < 0 {
		idx += len(boxPalette)
	}
	return boxPalette[idx]
}

// CompositeBoxesOverlay draws numbered 2px high-contrast hit-boxes over pngBytes
// by scaling CSS viewport coordinates into image pixels without mutating the page DOM.
func CompositeBoxesOverlay(pngBytes []byte, vp ViewportMetrics, boxes []OverlayBox) ([]byte, error) {
	img, err := decodePNGToRGBA(pngBytes)
	if err != nil {
		return nil, err
	}

	b := img.Bounds()
	imgW, imgH := b.Dx(), b.Dy()
	scaleX, scaleY := overlayScale(b, vp)
	fontScale := 1
	if min(scaleX, scaleY) >= 1.5 {
		fontScale = 2
	}

	type renderedBox struct {
		x0, y0 int
		index  int
		col    color.NRGBA
	}
	badges := make([]renderedBox, 0, len(boxes))

	for _, box := range boxes {
		if box.Width <= 0 || box.Height <= 0 {
			continue
		}
		cssLeft := float64(box.X) - float64(box.Width)/2
		cssRight := float64(box.X) + float64(box.Width)/2
		cssTop := float64(box.Y) - float64(box.Height)/2
		cssBottom := float64(box.Y) + float64(box.Height)/2
		if vp.Width > 0 && (cssRight <= 0 || cssLeft >= float64(vp.Width)) {
			continue
		}
		if vp.Height > 0 && (cssBottom <= 0 || cssTop >= float64(vp.Height)) {
			continue
		}

		x0 := clampInt(int(math.Round(cssLeft*scaleX)), 0, imgW-1)
		y0 := clampInt(int(math.Round(cssTop*scaleY)), 0, imgH-1)
		x1 := clampInt(int(math.Round(cssRight*scaleX)), 0, imgW)
		y1 := clampInt(int(math.Round(cssBottom*scaleY)), 0, imgH)
		if x1 <= x0 {
			x1 = min(imgW, x0+1)
		}
		if y1 <= y0 {
			y1 = min(imgH, y0+1)
		}

		col := boxColorForIndex(box.Index)
		strokeRect(img, x0, y0, x1, y1, boxBorderWidth, col)
		badges = append(badges, renderedBox{x0: x0, y0: y0, index: box.Index, col: col})
	}

	for _, badge := range badges {
		drawBadge(img, badge.x0, badge.y0, strconv.Itoa(badge.index), fontScale, badge.col, badgeTextColor)
	}

	return encodeRGBAToPNG(img)
}

// CompositeGridOverlay draws a semi-transparent CSS-pixel coordinate grid and numeric
// edge labels onto pngBytes. Step defaults to 100 when <= 0 and clamps to at least 10.
func CompositeGridOverlay(pngBytes []byte, vp ViewportMetrics, step int) ([]byte, error) {
	img, err := decodePNGToRGBA(pngBytes)
	if err != nil {
		return nil, err
	}

	if step <= 0 {
		step = defaultGridStep
	}
	if step < minGridStep {
		step = minGridStep
	}

	b := img.Bounds()
	imgW, imgH := b.Dx(), b.Dy()
	scaleX, scaleY := overlayScale(b, vp)
	fontScale := 1
	if min(scaleX, scaleY) >= 1.5 {
		fontScale = 2
	}

	cssW := vp.Width
	if cssW <= 0 {
		cssW = imgW
	}
	cssH := vp.Height
	if cssH <= 0 {
		cssH = imgH
	}

	for cx := step; cx < cssW; cx += step {
		px := int(math.Round(float64(cx) * scaleX))
		if px >= 0 && px < imgW {
			fillRect(img, px, 0, px+gridLineThickness, imgH, gridLineColor)
		}
		drawBadge(img, px+2, 2, strconv.Itoa(cx), fontScale, gridBadgeColor, badgeTextColor)
	}

	for cy := step; cy < cssH; cy += step {
		py := int(math.Round(float64(cy) * scaleY))
		if py >= 0 && py < imgH {
			fillRect(img, 0, py, imgW, py+gridLineThickness, gridLineColor)
		}
		drawBadge(img, 2, py+2, strconv.Itoa(cy), fontScale, gridBadgeColor, badgeTextColor)
	}

	return encodeRGBAToPNG(img)
}
