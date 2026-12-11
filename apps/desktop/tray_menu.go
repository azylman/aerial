package main

import "github.com/azylman/aerial/apps/desktop/internal/vm"

// trayMenuState holds the derived enablement and label state for the native system tray menu.
type trayMenuState struct {
	OpenConsoleEnabled bool
	OpenWizardEnabled  bool
	StartStopLabel     string
	StartStopEnabled   bool
	StartStopIsStop    bool
}

// formatTrayTooltip returns the human-readable system tray tooltip for a VM lifecycle state.
func formatTrayTooltip(state vm.VMState) string {
	switch state {
	case vm.VMStateRunning:
		return "Aerial — Running"
	case vm.VMStateStarting:
		return "Aerial — Starting"
	case vm.VMStateStopped:
		return "Aerial — Stopped"
	case vm.VMStateNotInstalled:
		return "Aerial — Not Installed"
	case vm.VMStateError:
		return "Aerial — Error"
	default:
		return "Aerial Local Cluster"
	}
}

// computeTrayMenuState derives the native tray menu labels and enabled states from VM state and busy status.
func computeTrayMenuState(state vm.VMState, busy bool) trayMenuState {
	running := state == vm.VMStateRunning
	ms := trayMenuState{
		OpenConsoleEnabled: running,
		OpenWizardEnabled:  running,
	}

	switch state {
	case vm.VMStateRunning:
		ms.StartStopLabel = "Stop Cluster"
		ms.StartStopIsStop = true
		ms.StartStopEnabled = !busy
	case vm.VMStateNotInstalled:
		ms.StartStopLabel = "Install Aerial"
		ms.StartStopIsStop = false
		ms.StartStopEnabled = !busy
	default:
		ms.StartStopLabel = "Start Cluster"
		ms.StartStopIsStop = false
		ms.StartStopEnabled = !busy && state != vm.VMStateStarting
	}

	return ms
}
