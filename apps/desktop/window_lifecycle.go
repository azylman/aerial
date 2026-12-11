package main

import "sync/atomic"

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
