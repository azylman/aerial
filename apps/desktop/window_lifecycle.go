package main

import (
	"sync"
	"sync/atomic"
	"time"
)

const defaultPopoverDebounce = 250 * time.Millisecond

func handleWindowClosing(quitting *atomic.Bool, cancel func(), hide func()) {
	if quitting != nil && quitting.Load() {
		return
	}
	if cancel != nil {
		cancel()
	}
	if hide != nil {
		hide()
	}
}

type popoverLifecycle struct {
	mu            sync.Mutex
	quitting      *atomic.Bool
	debounce      time.Duration
	now           func() time.Time
	lastFocusHide time.Time
}

func newPopoverLifecycle(quitting *atomic.Bool, debounce time.Duration, now func() time.Time) *popoverLifecycle {
	if debounce <= 0 {
		debounce = defaultPopoverDebounce
	}
	if now == nil {
		now = time.Now
	}
	return &popoverLifecycle{
		quitting: quitting,
		debounce: debounce,
		now:      now,
	}
}

func (p *popoverLifecycle) OnLostFocus(hide func()) {
	if p.quitting != nil && p.quitting.Load() {
		return
	}
	p.mu.Lock()
	p.lastFocusHide = p.now()
	p.mu.Unlock()
	if hide != nil {
		hide()
	}
}

func (p *popoverLifecycle) OnTrayClick(isVisible func() bool, show func(), hide func()) {
	if isVisible != nil && isVisible() {
		if hide != nil {
			hide()
		}
		return
	}
	p.mu.Lock()
	lastHide := p.lastFocusHide
	p.mu.Unlock()
	if !lastHide.IsZero() && p.now().Sub(lastHide) < p.debounce {
		return
	}
	if show != nil {
		show()
	}
}
