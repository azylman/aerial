package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/azylman/aerial/apps/desktop/internal/vm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDesktopService_ActivityLogsRingBufferAndRedaction(t *testing.T) {
	t.Parallel()

	emitter := newRecordingEmitter()
	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver:  &fakeVMDriver{logsErr: errors.New("vm not running")},
		Emitter: emitter,
	})
	require.NoError(t, err)

	svc.appendActivityLog("install", "   ")
	svc.appendActivityLog("vm", "Wizard ready at http://127.0.0.1:30090/?token=my-secret-token")

	logs, err := svc.GetLogs(t.Context(), 50)
	require.NoError(t, err)
	require.Len(t, logs, 1)
	assert.Contains(t, logs[0], "[vm] Wizard ready at http://127.0.0.1:30090/?token=[REDACTED]")
	assert.NotContains(t, logs[0], "my-secret-token")

	var emittedLogs []string
	for _, ev := range emitter.Snapshot() {
		if ev.name == EventVMLog {
			if s, ok := ev.data.(string); ok {
				emittedLogs = append(emittedLogs, s)
			}
		}
	}
	require.Len(t, emittedLogs, 1)
	assert.Equal(t, logs[0], emittedLogs[0])

	// Verify ring buffer caps at maxActivityLogLines (500).
	for i := 0; i < maxActivityLogLines+50; i++ {
		svc.appendActivityLog("lifecycle", fmt.Sprintf("entry-%d", i))
	}
	buffered := svc.snapshotActivityLogs()
	require.Len(t, buffered, maxActivityLogLines)
	assert.Contains(t, buffered[0], "entry-50")
	assert.Contains(t, buffered[len(buffered)-1], fmt.Sprintf("entry-%d", maxActivityLogLines+49))
}

func TestDesktopService_DownloadMilestoneThrottling(t *testing.T) {
	t.Parallel()

	svc, err := NewDesktopService(DesktopServiceConfig{
		Driver: &fakeVMDriver{logsErr: errors.New("not installed")},
	})
	require.NoError(t, err)

	cb := svc.downloadProgressCallback(time.Now().UnixMilli())
	total := int64(100 * 1024 * 1024)

	svc.handleFetchStage("downloading", "Downloading part 1", 1, 2)
	cb(5*1024*1024, total)   // 5% -> below 10% bucket
	cb(100*1024*1024, total) // 100% (done bypasses interval)

	svc.handleFetchStage("downloading", "Downloading part 2", 2, 2)
	cb(100*1024*1024, total) // 100% for part 2

	lines := svc.snapshotActivityLogs()
	joined := strings.Join(lines, "\n")
	assert.Contains(t, joined, "[install] Downloading part 1")
	assert.Contains(t, joined, "[install] Downloading part 1/2: 100%")
	assert.Contains(t, joined, "[install] Downloading part 2")
	assert.Contains(t, joined, "[install] Downloading part 2/2: 100%")
}

func TestDesktopService_GetLogsAcrossStatesAndDesktopLogFallback(t *testing.T) {
	t.Parallel()

	t.Run("desktop.log fallback when buffer is empty", func(t *testing.T) {
		t.Parallel()
		logDir := t.TempDir()
		logFile := filepath.Join(logDir, "desktop.log")
		require.NoError(t, os.WriteFile(logFile, []byte("line 1\nhttp://127.0.0.1:30090/?token=file-secret\nline 3\n"), 0o600))

		svc, err := NewDesktopService(DesktopServiceConfig{
			Driver: &fakeVMDriver{logsErr: errors.New("vm stopped")},
			LogDir: logDir,
		})
		require.NoError(t, err)

		got, err := svc.GetLogs(t.Context(), 2)
		require.NoError(t, err)
		assert.Equal(t, []string{
			"http://127.0.0.1:30090/?token=[REDACTED]",
			"line 3",
		}, got)
	})

	tests := []struct {
		name           string
		activityLines  []string
		driverLogs     []string
		driverErr      error
		starting       bool
		lastState      vm.VMState
		limit          int
		wantSubstrings []string
		wantErr        bool
	}{
		{
			name:           "not installed with activity logs returns activity logs",
			activityLines:  []string{"Resolving release"},
			driverErr:      errors.New("vm not installed"),
			lastState:      vm.VMStateNotInstalled,
			limit:          50,
			wantSubstrings: []string{"[install] Resolving release"},
		},
		{
			name:           "booting with activity logs returns activity logs instead of placeholder",
			activityLines:  []string{"Starting VZ driver"},
			driverErr:      errors.New("ssh unavailable"),
			starting:       true,
			lastState:      vm.VMStateStarting,
			limit:          50,
			wantSubstrings: []string{"[install] Starting VZ driver"},
		},
		{
			name:           "running with both activity and VM logs includes separator",
			activityLines:  []string{"Starting Aerial"},
			driverLogs:     []string{"k3s ready", "setup-wizard ready"},
			lastState:      vm.VMStateRunning,
			limit:          50,
			wantSubstrings: []string{"[install] Starting Aerial", "--- VM Journal ---", "k3s ready", "setup-wizard ready"},
		},
		{
			name:      "stopped with no activity logs returns wrapped error",
			driverErr: errors.New("vm stopped"),
			lastState: vm.VMStateStopped,
			limit:     50,
			wantErr:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			svc, err := NewDesktopService(DesktopServiceConfig{
				Driver: &fakeVMDriver{
					logs:    tc.driverLogs,
					logsErr: tc.driverErr,
				},
			})
			require.NoError(t, err)
			svc.mu.Lock()
			svc.starting = tc.starting
			svc.lastStatus = vm.VMStatus{State: tc.lastState}
			svc.mu.Unlock()
			for _, line := range tc.activityLines {
				svc.appendActivityLog("install", line)
			}

			got, err := svc.GetLogs(t.Context(), tc.limit)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			joined := strings.Join(got, "\n")
			for _, sub := range tc.wantSubstrings {
				assert.Contains(t, joined, sub)
			}
		})
	}
}
