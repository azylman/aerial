package main

import (
	"testing"

	"github.com/azylman/aerial/apps/desktop/internal/vm"
	"github.com/stretchr/testify/assert"
)

func TestFormatTrayTooltip(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		state vm.VMState
		want  string
	}{
		{name: "running", state: vm.VMStateRunning, want: "Aerial — Running"},
		{name: "starting", state: vm.VMStateStarting, want: "Aerial — Starting"},
		{name: "stopped", state: vm.VMStateStopped, want: "Aerial — Stopped"},
		{name: "not_installed", state: vm.VMStateNotInstalled, want: "Aerial — Not Installed"},
		{name: "error", state: vm.VMStateError, want: "Aerial — Error"},
		{name: "unknown_fallback", state: vm.VMState("unknown"), want: "Aerial"},
		{name: "empty_fallback", state: vm.VMState(""), want: "Aerial"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, formatTrayTooltip(tc.state))
		})
	}
}

func TestShouldConfirmQuit(t *testing.T) {
	t.Parallel()

	assert.True(t, shouldConfirmQuit(vm.VMStateRunning))
	assert.False(t, shouldConfirmQuit(vm.VMStateStopped))
	assert.False(t, shouldConfirmQuit(vm.VMStateStarting))
	assert.False(t, shouldConfirmQuit(vm.VMStateNotInstalled))
	assert.False(t, shouldConfirmQuit(vm.VMStateError))
}

func TestComputeTrayMenuState(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		state         vm.VMState
		busy          bool
		setupComplete bool
		want          trayMenuState
	}{
		{
			name:          "running_idle_setup_complete",
			state:         vm.VMStateRunning,
			busy:          false,
			setupComplete: true,
			want: trayMenuState{
				OpenConsoleEnabled: true,
				OpenConsolePrimary: true,
				OpenWizardEnabled:  true,
				StartStopLabel:     "Stop Aerial",
				StartStopEnabled:   true,
				StartStopIsStop:    true,
			},
		},
		{
			name:          "running_idle_setup_pending",
			state:         vm.VMStateRunning,
			busy:          false,
			setupComplete: false,
			want: trayMenuState{
				OpenConsoleEnabled: false,
				OpenConsolePrimary: false,
				OpenWizardEnabled:  true,
				StartStopLabel:     "Stop Aerial",
				StartStopEnabled:   true,
				StartStopIsStop:    true,
			},
		},
		{
			name:          "running_busy",
			state:         vm.VMStateRunning,
			busy:          true,
			setupComplete: true,
			want: trayMenuState{
				OpenConsoleEnabled: true,
				OpenConsolePrimary: true,
				OpenWizardEnabled:  true,
				StartStopLabel:     "Stop Aerial",
				StartStopEnabled:   false,
				StartStopIsStop:    true,
			},
		},
		{
			name:  "not_installed_idle",
			state: vm.VMStateNotInstalled,
			busy:  false,
			want: trayMenuState{
				OpenConsoleEnabled: false,
				OpenConsolePrimary: false,
				OpenWizardEnabled:  false,
				StartStopLabel:     "Install Aerial",
				StartStopEnabled:   true,
				StartStopIsStop:    false,
			},
		},
		{
			name:  "not_installed_busy",
			state: vm.VMStateNotInstalled,
			busy:  true,
			want: trayMenuState{
				OpenConsoleEnabled: false,
				OpenConsolePrimary: false,
				OpenWizardEnabled:  false,
				StartStopLabel:     "Install Aerial",
				StartStopEnabled:   false,
				StartStopIsStop:    false,
			},
		},
		{
			name:  "stopped_idle",
			state: vm.VMStateStopped,
			busy:  false,
			want: trayMenuState{
				OpenConsoleEnabled: false,
				OpenConsolePrimary: false,
				OpenWizardEnabled:  false,
				StartStopLabel:     "Start Aerial",
				StartStopEnabled:   true,
				StartStopIsStop:    false,
			},
		},
		{
			name:  "stopped_busy",
			state: vm.VMStateStopped,
			busy:  true,
			want: trayMenuState{
				OpenConsoleEnabled: false,
				OpenConsolePrimary: false,
				OpenWizardEnabled:  false,
				StartStopLabel:     "Start Aerial",
				StartStopEnabled:   false,
				StartStopIsStop:    false,
			},
		},
		{
			name:  "starting_idle",
			state: vm.VMStateStarting,
			busy:  false,
			want: trayMenuState{
				OpenConsoleEnabled: false,
				OpenConsolePrimary: false,
				OpenWizardEnabled:  false,
				StartStopLabel:     "Start Aerial",
				StartStopEnabled:   false,
				StartStopIsStop:    false,
			},
		},
		{
			name:  "starting_busy",
			state: vm.VMStateStarting,
			busy:  true,
			want: trayMenuState{
				OpenConsoleEnabled: false,
				OpenConsolePrimary: false,
				OpenWizardEnabled:  false,
				StartStopLabel:     "Start Aerial",
				StartStopEnabled:   false,
				StartStopIsStop:    false,
			},
		},
		{
			name:  "error_idle",
			state: vm.VMStateError,
			busy:  false,
			want: trayMenuState{
				OpenConsoleEnabled: false,
				OpenConsolePrimary: false,
				OpenWizardEnabled:  false,
				StartStopLabel:     "Start Aerial",
				StartStopEnabled:   true,
				StartStopIsStop:    false,
			},
		},
		{
			name:  "error_busy",
			state: vm.VMStateError,
			busy:  true,
			want: trayMenuState{
				OpenConsoleEnabled: false,
				OpenConsolePrimary: false,
				OpenWizardEnabled:  false,
				StartStopLabel:     "Start Aerial",
				StartStopEnabled:   false,
				StartStopIsStop:    false,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, computeTrayMenuState(tc.state, tc.busy, tc.setupComplete))
		})
	}
}
