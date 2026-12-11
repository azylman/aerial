package main

import (
	"bytes"
	"image/png"
	"testing"

	"github.com/azylman/aerial/apps/desktop/internal/vm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func totalAlpha(t *testing.T, pngBytes []byte) uint64 {
	t.Helper()
	img, err := png.Decode(bytes.NewReader(pngBytes))
	require.NoError(t, err)
	b := img.Bounds()
	var sum uint64
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			_, _, _, a := img.At(x, y).RGBA()
			sum += uint64(a >> 8)
		}
	}
	return sum
}

func TestNewTrayIconSet_Variants(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		basePNG    []byte
		isTemplate bool
		wantWidth  int
		wantHeight int
	}{
		{
			name:       "macos_template_icon",
			basePNG:    trayIconTemplate,
			isTemplate: true,
			wantWidth:  36,
			wantHeight: 36,
		},
		{
			name:       "windows_color_icon",
			basePNG:    trayIconColor,
			isTemplate: false,
			wantWidth:  64,
			wantHeight: 64,
		},
	}

	states := []vm.VMState{
		vm.VMStateRunning,
		vm.VMStateStarting,
		vm.VMStateStopped,
		vm.VMStateNotInstalled,
		vm.VMStateError,
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			set, err := newTrayIconSet(tc.basePNG, tc.isTemplate)
			require.NoError(t, err)
			require.NotNil(t, set)

			for _, st := range states {
				rendered := set.iconForState(st)
				require.NotEmpty(t, rendered, "state %s should have icon bytes", st)

				img, err := png.Decode(bytes.NewReader(rendered))
				require.NoError(t, err, "state %s should decode as valid PNG", st)
				assert.Equal(t, tc.wantWidth, img.Bounds().Dx(), "state %s width", st)
				assert.Equal(t, tc.wantHeight, img.Bounds().Dy(), "state %s height", st)
			}

			// Stopped and not_installed share dimmed 50% alpha rendering.
			assert.Equal(t, set.iconForState(vm.VMStateStopped), set.iconForState(vm.VMStateNotInstalled))

			baseAlpha := totalAlpha(t, tc.basePNG)
			stoppedAlpha := totalAlpha(t, set.iconForState(vm.VMStateStopped))
			assert.Less(t, stoppedAlpha, baseAlpha, "stopped icon should be dimmed relative to base")
			assert.Greater(t, stoppedAlpha, uint64(0), "stopped icon should remain visible")

			// Running, starting, stopped, and error must all produce distinct PNGs.
			distinct := map[string]vm.VMState{}
			for _, st := range []vm.VMState{
				vm.VMStateRunning,
				vm.VMStateStarting,
				vm.VMStateStopped,
				vm.VMStateError,
			} {
				key := string(set.iconForState(st))
				prev, exists := distinct[key]
				assert.False(t, exists, "state %s rendered identical bytes to %s", st, prev)
				distinct[key] = st
			}

			// Unknown state falls back to the base icon.
			assert.Equal(t, tc.basePNG, set.iconForState(vm.VMState("unknown")))
		})
	}
}

func TestNewTrayIconSet_InvalidPNG(t *testing.T) {
	t.Parallel()

	set, err := newTrayIconSet([]byte("not a png"), false)
	require.Error(t, err)
	assert.Nil(t, set)
}

func TestTrayIconSet_NilFallback(t *testing.T) {
	t.Parallel()

	var set *trayIconSet
	assert.Nil(t, set.iconForState(vm.VMStateRunning))
}
