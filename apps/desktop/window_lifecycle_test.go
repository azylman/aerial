package main

import (
	"sync/atomic"
	"testing"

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
