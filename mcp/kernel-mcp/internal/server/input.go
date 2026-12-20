package server

import (
	"context"
	"math"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/samber/oops"
)

const (
	mouseMoveStepsMin = 5
	mouseMoveStepsMax = 10
	mouseMoveStepMin  = 8 * time.Millisecond
	mouseMoveStepMax  = 20 * time.Millisecond
	clickHoldMin      = 50 * time.Millisecond
	clickHoldMax      = 110 * time.Millisecond
	keystrokeDelayMin = 35 * time.Millisecond
	keystrokeDelayMax = 95 * time.Millisecond
	modAlt            = 1
	modControl        = 2
	modMeta           = 4
	modShift          = 8
)

type mousePoint struct {
	x int
	y int
}

func randomDuration(minDelay, maxDelay time.Duration) time.Duration {
	//nolint:gosec // G404: non-security human-pacing jitter for mouse/keyboard events.
	return minDelay + time.Duration(rand.Int64N(int64(maxDelay-minDelay)+1))
}

func randomStartPoint() (int, int) {
	// Typical 1280x720 viewport interior avoiding edges/corners.
	//nolint:gosec // G404: non-security starting coordinate for human-like mouse trajectory.
	return 160 + rand.IntN(960), 120 + rand.IntN(480)
}

func buildPointerTrajectory(startX, startY, endX, endY, steps int, arcOffset float64) []mousePoint {
	pts := make([]mousePoint, 0, steps)
	dx := float64(endX - startX)
	dy := float64(endY - startY)
	dist := math.Hypot(dx, dy)
	var perpX, perpY float64
	if dist > 0 {
		perpX = -dy / dist
		perpY = dx / dist
	}
	for i := 1; i <= steps; i++ {
		if i == steps {
			pts = append(pts, mousePoint{x: endX, y: endY})
			continue
		}
		t := float64(i) / float64(steps)
		ease := t * t * (3 - 2*t)
		arc := math.Sin(math.Pi*t) * arcOffset
		px := float64(startX) + dx*ease + perpX*arc
		py := float64(startY) + dy*ease + perpY*arc
		pts = append(pts, mousePoint{
			x: int(math.Round(px)),
			y: int(math.Round(py)),
		})
	}
	return pts
}

func (c *CDPClient) humanPacingEnabled() bool {
	return c.cfg != nil && c.cfg.SettleDelay > 0
}

func (c *CDPClient) waitHumanDelay(ctx context.Context, minDelay, maxDelay time.Duration) error {
	if !c.humanPacingEnabled() {
		return ctx.Err()
	}
	timer := time.NewTimer(randomDuration(minDelay, maxDelay))
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type asciiSymbolSpec struct {
	code    string
	vk      int
	shifted bool
}

var asciiSymbolSpecs = map[byte]asciiSymbolSpec{
	'-':  {code: "Minus", vk: 189},
	'=':  {code: "Equal", vk: 187},
	'[':  {code: "BracketLeft", vk: 219},
	']':  {code: "BracketRight", vk: 221},
	'\\': {code: "Backslash", vk: 220},
	';':  {code: "Semicolon", vk: 186},
	'\'': {code: "Quote", vk: 222},
	'`':  {code: "Backquote", vk: 192},
	',':  {code: "Comma", vk: 188},
	'.':  {code: "Period", vk: 190},
	'/':  {code: "Slash", vk: 191},
	'!':  {code: "Digit1", vk: 49, shifted: true},
	'@':  {code: "Digit2", vk: 50, shifted: true},
	'#':  {code: "Digit3", vk: 51, shifted: true},
	'$':  {code: "Digit4", vk: 52, shifted: true},
	'%':  {code: "Digit5", vk: 53, shifted: true},
	'^':  {code: "Digit6", vk: 54, shifted: true},
	'&':  {code: "Digit7", vk: 55, shifted: true},
	'*':  {code: "Digit8", vk: 56, shifted: true},
	'(':  {code: "Digit9", vk: 57, shifted: true},
	')':  {code: "Digit0", vk: 48, shifted: true},
	'_':  {code: "Minus", vk: 189, shifted: true},
	'+':  {code: "Equal", vk: 187, shifted: true},
	'{':  {code: "BracketLeft", vk: 219, shifted: true},
	'}':  {code: "BracketRight", vk: 221, shifted: true},
	'|':  {code: "Backslash", vk: 220, shifted: true},
	':':  {code: "Semicolon", vk: 186, shifted: true},
	'"':  {code: "Quote", vk: 222, shifted: true},
	'~':  {code: "Backquote", vk: 192, shifted: true},
	'<':  {code: "Comma", vk: 188, shifted: true},
	'>':  {code: "Period", vk: 190, shifted: true},
	'?':  {code: "Slash", vk: 191, shifted: true},
}

type keySpec struct {
	key       string
	code      string
	vk        int
	text      string
	modifiers int
}

var namedKeySpecs = map[string]keySpec{
	"arrowdown":  {key: "ArrowDown", code: "ArrowDown", vk: 40},
	"arrowup":    {key: "ArrowUp", code: "ArrowUp", vk: 38},
	"arrowleft":  {key: "ArrowLeft", code: "ArrowLeft", vk: 37},
	"arrowright": {key: "ArrowRight", code: "ArrowRight", vk: 39},
	"enter":      {key: "Enter", code: "Enter", vk: 13, text: "\r"},
	"tab":        {key: "Tab", code: "Tab", vk: 9},
	"escape":     {key: "Escape", code: "Escape", vk: 27},
	"backspace":  {key: keyBackspace, code: keyBackspace, vk: 8},
	"delete":     {key: "Delete", code: "Delete", vk: 46},
	"home":       {key: "Home", code: "Home", vk: 36},
	"end":        {key: "End", code: "End", vk: 35},
	"pageup":     {key: "PageUp", code: "PageUp", vk: 33},
	"pagedown":   {key: "PageDown", code: "PageDown", vk: 34},
	"space":      {key: " ", code: "Space", vk: 32, text: " "},
}

func resolveRuneKeySpec(r rune) (keySpec, bool) {
	if r == ' ' {
		return namedKeySpecs["space"], true
	}
	if r < 0x21 || r > 0x7E {
		return keySpec{}, false
	}
	spec, modMask := resolvePrintableASCIIKey(byte(r), 0)
	spec.modifiers = modMask
	return spec, true
}

func resolvePrintableASCIIKey(ch byte, modMask int) (keySpec, int) {
	s := string(ch)
	spec := keySpec{key: s, text: s}
	switch {
	case ch >= 'a' && ch <= 'z':
		upper := ch - 'a' + 'A'
		spec.code = "Key" + string(upper)
		spec.vk = int(upper)
		if modMask&modShift != 0 {
			spec.key = string(upper)
			spec.text = string(upper)
		}
	case ch >= 'A' && ch <= 'Z':
		spec.code = "Key" + s
		spec.vk = int(ch)
		if modMask&(modAlt|modControl|modMeta) == 0 {
			modMask |= modShift
		}
	case ch >= '0' && ch <= '9':
		spec.code = "Digit" + s
		spec.vk = int(ch)
	default:
		if sym, ok := asciiSymbolSpecs[ch]; ok {
			spec.code = sym.code
			spec.vk = sym.vk
			if sym.shifted && modMask&(modAlt|modControl|modMeta) == 0 {
				modMask |= modShift
			}
		}
	}
	return spec, modMask
}

func parseModifiers(modifiers []string) (int, error) {
	var modMask int
	for _, m := range modifiers {
		switch strings.ToLower(strings.TrimSpace(m)) {
		case "alt":
			modMask |= modAlt
		case "control", "ctrl":
			modMask |= modControl
		case "meta", "command", "cmd":
			modMask |= modMeta
		case "shift":
			modMask |= modShift
		default:
			return 0, oops.In(errDomain).Errorf("unknown modifier %q", m)
		}
	}
	return modMask, nil
}

func resolveKeySpec(key string, modifiers []string) (keySpec, error) {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return keySpec{}, oops.In(errDomain).New("key is required")
	}

	modMask, err := parseModifiers(modifiers)
	if err != nil {
		return keySpec{}, err
	}

	var spec keySpec
	switch {
	case namedKeySpecs[strings.ToLower(trimmed)].key != "":
		spec = namedKeySpecs[strings.ToLower(trimmed)]
	case len(trimmed) == 1 && trimmed[0] >= 0x21 && trimmed[0] <= 0x7E:
		spec, modMask = resolvePrintableASCIIKey(trimmed[0], modMask)
	default:
		return keySpec{}, oops.In(errDomain).Errorf("unsupported key %q", key)
	}

	spec.modifiers = modMask
	if modMask&(modAlt|modControl|modMeta) != 0 {
		spec.text = ""
	}
	return spec, nil
}
