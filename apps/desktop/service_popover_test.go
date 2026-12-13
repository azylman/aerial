package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDesktopService_ResizePopover(t *testing.T) {
	t.Parallel()

	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver: &fakeVMDriver{},
	})
	require.NoError(t, err)

	// Unconfigured resizer is a no-op returning nil.
	require.NoError(t, svc.ResizePopover(320))

	var got []int
	svc.SetPopoverResizer(func(height int) {
		got = append(got, height)
	})

	cases := []struct {
		name   string
		input  int
		expect int
	}{
		{name: "below_min_clamped", input: 80, expect: 160},
		{name: "exact_min", input: 160, expect: 160},
		{name: "in_range", input: 312, expect: 312},
		{name: "exact_max", input: 560, expect: 560},
		{name: "above_max_clamped", input: 900, expect: 560},
	}

	for _, tc := range cases {
		require.NoError(t, svc.ResizePopover(tc.input), tc.name)
	}
	assert.Equal(t, []int{160, 160, 312, 560, 560}, got)
}
