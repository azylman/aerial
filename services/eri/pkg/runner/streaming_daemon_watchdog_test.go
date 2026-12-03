package runner

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStreamingDaemon_WatchdogRescue(t *testing.T) {
	tests := []struct {
		name          string
		rescuedText   string
		startTool     bool
		closeStdout   bool
		wantResp      string
		wantErrSubstr string
		wantAborted   bool
	}{
		{
			name:        "QuiescentTerminalRescue",
			rescuedText: "Rescued substantive response via watchdog",
			wantResp:    "Rescued substantive response via watchdog",
		},
		{
			name:        "InflightToolAbortedOnRescue",
			rescuedText: "Rescued turn after hanging tool",
			startTool:   true,
			wantResp:    "Rescued turn after hanging tool",
			wantAborted: true,
		},
		{name: "NonSubstantiveIgnoredFallsBackToEOF", rescuedText: "", closeStdout: true, wantErrSubstr: "unexpected EOF"},
	}
	for _, tc := range tests {
		rescuerChecked := make(chan struct{}, 1)
		cfg := DaemonConfig{
			SessionID:           "00000000-0000-0000-0000-000000000105",
			WatchdogInterval:    5 * time.Millisecond,
			WatchdogIdleTimeout: 15 * time.Millisecond,
			TerminalTurnRescuer: func(ctx context.Context, convID string, since time.Time) string {
				select {
				case rescuerChecked <- struct{}{}:
				default:
				}
				return tc.rescuedText
			},
		}
		h := startTestStreamingDaemon(t, cfg, "", true)
		sink := newMockTurnSink()
		turn := &TurnContext{
			TurnID:    "turn-" + tc.name,
			Prompt:    "prompt",
			Sink:      sink,
			CreatedAt: time.Now().Add(-20 * time.Millisecond),
		}
		require.NoError(t, h.daemon.Send(turn.Prompt, turn), "%s: send failed", tc.name)
		if tc.startTool {
			h.daemon.dispatchNDJSONLine(`{"event":"step_update","step_update":{"state":"RUNNING","type":"tool_call","step_index":1,"tool_name":"stalled_tool"}}`)
		}
		if tc.closeStdout {
			select {
			case <-rescuerChecked:
			case <-time.After(500 * time.Millisecond):
				require.FailNow(t, "timed out waiting for rescuer check", tc.name)
			}
			_ = h.outW.Close()
		}
		waitAndAssertSinkResult(t, tc.name, sink, tc.wantResp, "", tc.wantErrSubstr)
		if tc.wantAborted {
			sink.mu.Lock()
			details := sink.completedToolDetails
			sink.mu.Unlock()
			if assert.NotEmpty(t, details, "%s: expected stalled_tool aborted", tc.name) {
				assert.Equal(t, "stalled_tool", details[0].ToolName, "%s: details %+v", tc.name, details)
				assert.Equal(t, "aborted", details[0].Status, "%s: details %+v", tc.name, details)
			}
		}
		if tc.wantResp != "" {
			assert.True(t, h.daemon.IsDirty(), "%s: expected daemon to be dirty after watchdog rescue", tc.name)
			assert.Equal(t, 1, h.daemon.TurnCount(), "%s: expected turn count 1", tc.name)
			assert.Equal(t, StateClosed, h.daemon.State(), "%s: expected StateClosed", tc.name)
		}
	}
}

func TestStreamingDaemon_RescueContextFallbacks(t *testing.T) {
	d := &StreamingDaemon{sessionID: "sess-res"}
	assert.Empty(t, d.rescueTranscript(nil), "expected empty string for nil turn")
	assert.Empty(t, d.rescueTerminalTurn(nil), "expected empty string for nil turn")

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	d.cfg.TranscriptRescuer = func(ctx context.Context, convID string, since time.Time) string {
		return "recovered"
	}
	d.cfg.TerminalTurnRescuer = func(ctx context.Context, convID string, since time.Time) string {
		return "recovered"
	}

	assert.Empty(t, d.rescueTranscript(&TurnContext{Ctx: canceledCtx}), "expected empty string for canceled context")
	assert.Empty(t, d.rescueTerminalTurn(&TurnContext{Ctx: canceledCtx}), "expected empty string for canceled context")

	dEmpty := &StreamingDaemon{}
	assert.Empty(t, dEmpty.rescueTranscript(&TurnContext{}), "expected empty string for empty session ID")
	assert.Empty(t, dEmpty.rescueTerminalTurn(&TurnContext{}), "expected empty string for empty session ID")
}

func TestStreamingDaemon_WatchdogConditions(t *testing.T) {
	d := &StreamingDaemon{sessionID: "sess-branches"}
	d.closed.Store(true)
	d.checkWatchdog(time.Millisecond)
	require.False(t, d.IsDirty(), "expected closed daemon to skip watchdog without mutating state")
	require.Zero(t, d.TurnCount(), "expected closed daemon to skip watchdog without mutating state")

	d.closed.Store(false)
	d.lastStdoutNano.Store(time.Now().UnixNano())
	d.checkWatchdog(time.Hour)
	require.False(t, d.IsDirty(), "expected recent stdout to skip watchdog without mutating state")
	require.Zero(t, d.TurnCount(), "expected recent stdout to skip watchdog without mutating state")

	d.lastStdoutNano.Store(time.Now().Add(-2 * time.Hour).UnixNano())
	d.checkWatchdog(time.Hour)
	require.False(t, d.IsDirty(), "expected empty inflight to skip watchdog without mutating state")
	require.Zero(t, d.TurnCount(), "expected empty inflight to skip watchdog without mutating state")

	enqueueInflightTurn(d, "turn-nil-sink", nil)
	d.checkWatchdog(time.Hour)
	require.False(t, d.IsDirty(), "expected turn with nil sink to skip watchdog without mutating state")
	require.Zero(t, d.TurnCount(), "expected turn with nil sink to skip watchdog without mutating state")
	require.Len(t, d.inflight, 1, "expected inflight queue to remain intact with nil sink")

	d.inflightMu.Lock()
	d.inflight = nil
	d.inflightMu.Unlock()

	sink := newMockTurnSink()
	enqueueInflightTurn(d, "turn-tool-req", sink)
	d.cfg.TerminalTurnRescuer = func(ctx context.Context, convID string, since time.Time) string {
		return "[Tool Call Requested]: invoke_subagent"
	}
	d.checkWatchdog(time.Hour)
	sink.mu.Lock()
	called := sink.result != nil
	sink.mu.Unlock()
	require.False(t, called, "expected sink.OnResult NOT called for [Tool Call Requested] prefix")
	require.False(t, d.IsDirty(), "expected [Tool Call Requested] to skip rescue without marking dirty")
	require.Zero(t, d.TurnCount(), "expected [Tool Call Requested] to skip rescue without marking dirty")
	require.Len(t, d.inflight, 1, "expected inflight queue to remain intact when tool call requested")

	otherTurn := &TurnContext{TurnID: "turn-other"}
	d.rescueWedgedTurn(otherTurn, "substantive response")
	require.False(t, d.IsDirty(), "expected non-matching turn to not be rescued")
	require.Zero(t, d.TurnCount(), "expected non-matching turn to not be rescued")
	require.Len(t, d.inflight, 1, "expected inflight turn-tool-req untouched by rescueWedgedTurn for other turn")
	require.Equal(t, "turn-tool-req", d.inflight[0].TurnID, "expected inflight turn-tool-req untouched by rescueWedgedTurn for other turn")

	assert.Nil(t, d.drainInFlightToolsLocked(), "expected nil from drainInFlightToolsLocked on empty map")
}
