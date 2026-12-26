package server

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func encodeTestPNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func makeSolidRGBA(w, h int, fill color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, fill)
		}
	}
	return img
}

func countChangedPixels(t *testing.T, before, after image.Image) int {
	t.Helper()
	require.Equal(t, before.Bounds().Size(), after.Bounds().Size())
	changed := 0
	bBefore := before.Bounds()
	bAfter := after.Bounds()
	for y := range bBefore.Dy() {
		for x := range bBefore.Dx() {
			r1, g1, b1, a1 := before.At(bBefore.Min.X+x, bBefore.Min.Y+y).RGBA()
			r2, g2, b2, a2 := after.At(bAfter.Min.X+x, bAfter.Min.Y+y).RGBA()
			if r1 != r2 || g1 != g2 || b1 != b2 || a1 != a2 {
				changed++
			}
		}
	}
	return changed
}

func TestParseOverlayMode(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		raw     string
		want    OverlayMode
		wantErr string
	}{
		{"empty", "", OverlayNone, ""},
		{"whitespace", "   ", OverlayNone, ""},
		{"boxes lowercase", "boxes", OverlayBoxes, ""},
		{"boxes mixed case and spaces", "  Boxes  ", OverlayBoxes, ""},
		{"grid lowercase", "grid", OverlayGrid, ""},
		{"grid uppercase", "GRID", OverlayGrid, ""},
		{"invalid mode", "heatmap", OverlayNone, "invalid overlay mode"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseOverlayMode(tc.raw)
			checkCDPErr(t, "ParseOverlayMode", err, tc.wantErr)
			if tc.wantErr == "" {
				require.Equal(t, tc.want, got)
			}
		})
	}
}

func TestCompositeBoxesOverlay_DrawsScaledBordersAndBadges(t *testing.T) {
	t.Parallel()

	base := makeSolidRGBA(400, 200, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	input := encodeTestPNG(t, base)

	// 2x DPR: 200x100 CSS viewport mapped onto 400x200 PNG.
	visibleOnly := []OverlayBox{
		{Index: 0, Tag: "button", Text: "Go", X: 100, Y: 50, Width: 40, Height: 20},
		{Index: 12, Tag: "a", Text: "Edge", X: 198, Y: 98, Width: 10, Height: 10},
	}
	withSkipped := append(append([]OverlayBox(nil), visibleOnly...),
		OverlayBox{Index: 99, Tag: "button", Text: "Zero", X: 20, Y: 20, Width: 0, Height: 10},
		OverlayBox{Index: 98, Tag: "button", Text: "OffscreenRight", X: 250, Y: 50, Width: 20, Height: 20},
		OverlayBox{Index: 97, Tag: "button", Text: "OffscreenBottom", X: 50, Y: 150, Width: 20, Height: 20},
	)

	outVisible, err := CompositeBoxesOverlay(input, ViewportMetrics{Width: 200, Height: 100}, visibleOnly)
	require.NoError(t, err)
	out, err := CompositeBoxesOverlay(input, ViewportMetrics{Width: 200, Height: 100}, withSkipped)
	require.NoError(t, err)
	require.Equal(t, outVisible, out, "zero-size and offscreen boxes must be skipped without changing pixels")

	decoded, err := png.Decode(bytes.NewReader(out))
	require.NoError(t, err)
	require.Equal(t, image.Rect(0, 0, 400, 200), decoded.Bounds())
	require.Positive(t, countChangedPixels(t, base, decoded))

	// Box 0 CSS bounds [80, 120] x [40, 60] -> PNG bounds [160, 240] x [80, 120].
	cBorder := decoded.At(200, 119)
	r, g, b, a := cBorder.RGBA()
	assert.NotEqual(t, uint32(0xffff), r&g&b, "bottom border of scaled box 0 must be drawn")
	assert.Equal(t, uint32(0xffff), a)

	// Negative index and degenerate box still stay within image bounds without panicking.
	outEdge, err := CompositeBoxesOverlay(input, ViewportMetrics{}, []OverlayBox{
		{Index: -1, Tag: "button", X: 0, Y: 0, Width: 1, Height: 1},
	})
	require.NoError(t, err)
	decodedEdge, err := png.Decode(bytes.NewReader(outEdge))
	require.NoError(t, err)
	require.Positive(t, countChangedPixels(t, base, decodedEdge))

	// Downscaled 1x1 CSS box exercises minimum 1px width/height clamping (x1<=x0, y1<=y0).
	tinyPNG := encodeTestPNG(t, makeSolidRGBA(50, 50, color.RGBA{R: 255, G: 255, B: 255, A: 255}))
	outTiny, err := CompositeBoxesOverlay(tinyPNG, ViewportMetrics{Width: 1000, Height: 1000}, []OverlayBox{
		{Index: 5, Tag: "button", X: 500, Y: 500, Width: 1, Height: 1},
	})
	require.NoError(t, err)
	decodedTiny, err := png.Decode(bytes.NewReader(outTiny))
	require.NoError(t, err)
	require.Positive(t, countChangedPixels(t, makeSolidRGBA(50, 50, color.RGBA{R: 255, G: 255, B: 255, A: 255}), decodedTiny))
}

func TestCompositeBoxesOverlay_HandlesNonRGBAPNGFormats(t *testing.T) {
	t.Parallel()

	gray := image.NewGray(image.Rect(0, 0, 100, 80))
	for y := range 80 {
		for x := range 100 {
			gray.SetGray(x, y, color.Gray{Y: 220})
		}
	}
	nrgba := image.NewNRGBA(image.Rect(0, 0, 100, 80))
	for y := range 80 {
		for x := range 100 {
			nrgba.SetNRGBA(x, y, color.NRGBA{R: 200, G: 210, B: 220, A: 128})
		}
	}
	palette := color.Palette{color.RGBA{R: 240, G: 240, B: 240, A: 255}, color.RGBA{R: 20, G: 30, B: 40, A: 255}}
	paletted := image.NewPaletted(image.Rect(0, 0, 100, 80), palette)

	tests := []struct {
		name string
		img  image.Image
	}{
		{"gray", gray},
		{"nrgba_translucent", nrgba},
		{"paletted", paletted},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			input := encodeTestPNG(t, tc.img)
			out, err := CompositeBoxesOverlay(input, ViewportMetrics{Width: 100, Height: 80}, []OverlayBox{
				{Index: 3, Tag: "button", Text: "OK", X: 50, Y: 40, Width: 30, Height: 20},
			})
			require.NoError(t, err)
			decoded, err := png.Decode(bytes.NewReader(out))
			require.NoError(t, err)
			require.Positive(t, countChangedPixels(t, tc.img, decoded))

			// Untouched pixel outside box [35,65]x[30,50] must preserve source content.
			sr, sg, sb, sa := tc.img.At(5, 5).RGBA()
			dr, dg, db, da := decoded.At(5, 5).RGBA()
			assert.InDelta(t, sr, dr, 257)
			assert.InDelta(t, sg, dg, 257)
			assert.InDelta(t, sb, db, 257)
			assert.InDelta(t, sa, da, 257)
		})
	}
}

func TestCompositeGridOverlay_StepClampingAndScaling(t *testing.T) {
	t.Parallel()

	base := makeSolidRGBA(200, 120, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	input := encodeTestPNG(t, base)

	tests := []struct {
		name    string
		vp      ViewportMetrics
		step    int
		lineX   int
		blankX  int
		sampleY int
	}{
		{"default step 100 when zero", ViewportMetrics{Width: 200, Height: 120}, 0, 100, 50, 110},
		{"clamps tiny step to 10", ViewportMetrics{Width: 100, Height: 60}, 3, 60, 66, 110},
		{"fallback scale when viewport empty", ViewportMetrics{}, 50, 50, 25, 110},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out, err := CompositeGridOverlay(input, tc.vp, tc.step)
			require.NoError(t, err)
			decoded, err := png.Decode(bytes.NewReader(out))
			require.NoError(t, err)
			require.Equal(t, image.Rect(0, 0, 200, 120), decoded.Bounds())

			lr, lg, lb, la := decoded.At(tc.lineX, tc.sampleY).RGBA()
			assert.Less(t, lr, uint32(0xffff), "expected grid line at x=%d y=%d", tc.lineX, tc.sampleY)
			assert.Less(t, lg, uint32(0xffff))
			assert.Less(t, lb, uint32(0xffff))
			assert.Equal(t, uint32(0xffff), la)

			br, bg, bb, ba := decoded.At(tc.blankX, tc.sampleY).RGBA()
			assert.Equal(t, uint32(0xffff), br, "expected untouched background at x=%d y=%d", tc.blankX, tc.sampleY)
			assert.Equal(t, uint32(0xffff), bg)
			assert.Equal(t, uint32(0xffff), bb)
			assert.Equal(t, uint32(0xffff), ba)
		})
	}

	// Verify 2x DPR vertical line at CSS x=100 lands on PNG x=200 of a 400x200 image.
	hiDPI := makeSolidRGBA(400, 200, color.RGBA{R: 255, G: 255, B: 255, A: 255})
	hiOut, err := CompositeGridOverlay(encodeTestPNG(t, hiDPI), ViewportMetrics{Width: 200, Height: 100}, 100)
	require.NoError(t, err)
	hiDecoded, err := png.Decode(bytes.NewReader(hiOut))
	require.NoError(t, err)
	r, g, b, a := hiDecoded.At(200, 100).RGBA()
	assert.Less(t, r, uint32(0xffff), "vertical grid line at CSS x=100 must blend at PNG x=200")
	assert.Less(t, g, uint32(0xffff))
	assert.Less(t, b, uint32(0xffff))
	assert.Equal(t, uint32(0xffff), a)
}

func TestCompositeOverlay_InvalidPNG(t *testing.T) {
	t.Parallel()

	_, err := CompositeBoxesOverlay([]byte("not-a-png"), ViewportMetrics{Width: 100, Height: 100}, nil)
	require.ErrorContains(t, err, "decode png screenshot")

	_, err = CompositeGridOverlay([]byte("not-a-png"), ViewportMetrics{Width: 100, Height: 100}, 100)
	require.ErrorContains(t, err, "decode png screenshot")
}

func (s *fakeCDPServer) layoutMetricsReply(id int64) any {
	if s.opts.layoutMetrics != nil {
		return map[string]any{"id": id, "result": s.opts.layoutMetrics}
	}
	return map[string]any{
		"id": id,
		"result": map[string]any{
			"cssVisualViewport": map[string]any{"clientWidth": 1280, "clientHeight": 720},
		},
	}
}

func TestCDPClient_GetViewportMetricsMissingTab(t *testing.T) {
	t.Parallel()
	_, cfg := startFakeCDPServer(t, fakeCDPOptions{})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })

	_, err := client.GetViewportMetrics(t.Context(), "nonexistent-tab")
	require.ErrorIs(t, err, ErrTabNotFound)
}

func TestCDPClient_AttachPopupFailureClosesTarget(t *testing.T) {
	t.Parallel()
	fake, cfg := startFakeCDPServer(t, fakeCDPOptions{faults: map[string]fakeCDPFault{}})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })

	opener, err := client.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)

	before := client.SnapshotPageTargetIDs(t.Context())
	fake.wsMu.Lock()
	fake.opts.faults["Target.attachToTarget"] = fakeCDPFault{code: -32000, msg: "popup attach failed"}
	fake.targets["popup-fail"] = cdpTargetInfo{
		TargetID: "popup-fail",
		Type:     targetTypePage,
		URL:      "https://example.com/popup",
		OpenerID: opener.TabID,
	}
	fake.wsMu.Unlock()

	_, ok, err := client.FindAndAttachPopup(t.Context(), opener.TabID, before)
	require.False(t, ok)
	require.ErrorContains(t, err, "Target.attachToTarget popup")
	require.Contains(t, fake.getClosedTargets(), "popup-fail")
}

func TestCDPClient_GetViewportMetricsTable(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		opts    fakeCDPOptions
		want    ViewportMetrics
		wantErr string
	}{
		{
			name: "default cssVisualViewport",
			opts: fakeCDPOptions{},
			want: ViewportMetrics{Width: 1280, Height: 720},
		},
		{
			name: "prefers innerWidth over scrollbar-excluding layout metrics",
			opts: fakeCDPOptions{
				layoutMetrics: map[string]any{
					"cssVisualViewport": map[string]any{"clientWidth": 1265, "clientHeight": 720},
				},
				evals: []fakeCDPEval{
					{match: "window.innerWidth", value: map[string]any{"width": 1280, "height": 720}},
				},
			},
			want: ViewportMetrics{Width: 1280, Height: 720},
		},
		{
			name: "rounds fractional cssVisualViewport",
			opts: fakeCDPOptions{
				layoutMetrics: map[string]any{
					"cssVisualViewport": map[string]any{"clientWidth": 1440.6, "clientHeight": 899.4},
				},
			},
			want: ViewportMetrics{Width: 1441, Height: 899},
		},
		{
			name: "fallback to visualViewport",
			opts: fakeCDPOptions{
				layoutMetrics: map[string]any{
					"cssVisualViewport": map[string]any{"clientWidth": 0, "clientHeight": 0},
					"visualViewport":    map[string]any{"clientWidth": 1024, "clientHeight": 768},
				},
			},
			want: ViewportMetrics{Width: 1024, Height: 768},
		},
		{
			name: "fallback to cssLayoutViewport",
			opts: fakeCDPOptions{
				layoutMetrics: map[string]any{
					"cssLayoutViewport": map[string]any{"clientWidth": 800, "clientHeight": 600},
				},
			},
			want: ViewportMetrics{Width: 800, Height: 600},
		},
		{
			name: "fallback to layoutViewport",
			opts: fakeCDPOptions{
				layoutMetrics: map[string]any{
					"layoutViewport": map[string]any{"clientWidth": 390, "clientHeight": 844},
				},
			},
			want: ViewportMetrics{Width: 390, Height: 844},
		},
		{
			name:    "cdp command error",
			opts:    fakeCDPFailOn("Page.getLayoutMetrics"),
			wantErr: "Page.getLayoutMetrics",
		},
		{
			name:    "unmarshal error",
			opts:    fakeCDPOptions{layoutMetrics: "not-an-object"},
			wantErr: "unmarshal Page.getLayoutMetrics",
		},
		{
			name:    "missing positive dimensions",
			opts:    fakeCDPOptions{layoutMetrics: map[string]any{}},
			wantErr: "viewport metrics missing positive dimensions",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fake, cfg := startFakeCDPServer(t, tc.opts)
			client := NewCDPClient(cfg)
			t.Cleanup(func() { _ = client.Close() })

			tab, err := client.OpenTab(t.Context(), "https://example.com")
			require.NoError(t, err)

			got, err := client.GetViewportMetrics(t.Context(), tab.TabID)
			checkCDPErr(t, "GetViewportMetrics", err, tc.wantErr)
			if tc.wantErr == "" {
				require.Equal(t, tc.want, got)
			}
			require.Empty(t, fake.getActivatedTargets(), "GetViewportMetrics must remain background-safe")
		})
	}
}
