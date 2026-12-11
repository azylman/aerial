package main

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestHandleWindowClosing(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		quitting   bool
		wantCancel bool
		wantHide   bool
	}{
		{
			name:       "non-quitting close cancels and hides",
			quitting:   false,
			wantCancel: true,
			wantHide:   true,
		},
		{
			name:       "quitting close does not cancel or hide",
			quitting:   true,
			wantCancel: false,
			wantHide:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var quitting atomic.Bool
			quitting.Store(tc.quitting)

			cancelled := false
			hidden := false
			handleWindowClosing(&quitting, func() {
				cancelled = true
			}, func() {
				hidden = true
			})

			assert.Equal(t, tc.wantCancel, cancelled)
			assert.Equal(t, tc.wantHide, hidden)
		})
	}
}

func TestHandleWindowClosing_NilGuards(t *testing.T) {
	t.Parallel()

	cancelled := false
	hidden := false
	handleWindowClosing(nil, func() {
		cancelled = true
	}, func() {
		hidden = true
	})
	assert.True(t, cancelled)
	assert.True(t, hidden)

	var quitting atomic.Bool
	assert.NotPanics(t, func() {
		handleWindowClosing(&quitting, nil, nil)
	})
}

func TestPopoverLifecycle_OnLostFocus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		quitting bool
		wantHide bool
	}{
		{
			name:     "hides popover when not quitting",
			quitting: false,
			wantHide: true,
		},
		{
			name:     "no-op when quitting",
			quitting: true,
			wantHide: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var quitting atomic.Bool
			quitting.Store(tc.quitting)
			now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
			lc := newPopoverLifecycle(&quitting, 250*time.Millisecond, func() time.Time { return now })

			hidden := false
			lc.OnLostFocus(func() { hidden = true })

			assert.Equal(t, tc.wantHide, hidden)
		})
	}
}

func TestPopoverLifecycle_OnTrayClick(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		visible          bool
		triggerFocusLoss bool
		elapsed          time.Duration
		wantShow         bool
		wantHide         bool
	}{
		{
			name:             "visible popover hides on tray click",
			visible:          true,
			triggerFocusLoss: false,
			elapsed:          0,
			wantShow:         false,
			wantHide:         true,
		},
		{
			name:             "hidden popover without prior focus loss shows on tray click",
			visible:          false,
			triggerFocusLoss: false,
			elapsed:          0,
			wantShow:         true,
			wantHide:         false,
		},
		{
			name:             "tray click within debounce window after focus-loss hide is ignored",
			visible:          false,
			triggerFocusLoss: true,
			elapsed:          100 * time.Millisecond,
			wantShow:         false,
			wantHide:         false,
		},
		{
			name:             "tray click after debounce window re-opens popover",
			visible:          false,
			triggerFocusLoss: true,
			elapsed:          300 * time.Millisecond,
			wantShow:         true,
			wantHide:         false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var quitting atomic.Bool
			clock := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
			lc := newPopoverLifecycle(&quitting, 250*time.Millisecond, func() time.Time { return clock })

			if tc.triggerFocusLoss {
				lc.OnLostFocus(func() {})
				clock = clock.Add(tc.elapsed)
			}

			shown := false
			hidden := false
			lc.OnTrayClick(
				func() bool { return tc.visible },
				func() { shown = true },
				func() { hidden = true },
			)

			assert.Equal(t, tc.wantShow, shown)
			assert.Equal(t, tc.wantHide, hidden)
		})
	}
}

func TestPopoverLifecycle_DefaultsAndNilGuards(t *testing.T) {
	t.Parallel()

	lc := newPopoverLifecycle(nil, 0, nil)
	assert.Equal(t, defaultPopoverDebounce, lc.debounce)
	assert.NotNil(t, lc.now)

	assert.NotPanics(t, func() {
		lc.OnLostFocus(nil)
		lc.OnTrayClick(nil, nil, nil)
		lc.OnTrayClick(func() bool { return true }, nil, nil)
	})
}
