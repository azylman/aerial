package mediastream

import (
	"context"
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genai"

	"github.com/azylman/aerial/services/prospera/internal/audio"
	"github.com/azylman/aerial/services/prospera/internal/config"
	"github.com/azylman/aerial/services/prospera/internal/fakes"
	"github.com/azylman/aerial/services/prospera/internal/gemini"
	"github.com/azylman/aerial/services/prospera/internal/model"
	"github.com/azylman/aerial/services/prospera/internal/testutil"
)

func TestMediaStream_DirectHandlers(t *testing.T) {
	t.Parallel()

	st := testutil.SetUpTestStore(t)
	consultClient := &mockConsultClient{
		calendarResp: "Confirmed 3pm meeting",
		memoryResp:   "Primary contact: Jane Doe",
	}

	sess := NewMediaStreamSession(MediaStreamSessionConfig{
		CallID:        "call-direct-test",
		Store:         st,
		ConsultClient: consultClient,
	})

	sess.handleServerContent(context.Background(), &genai.LiveServerContent{
		InputTranscription: &genai.Transcription{Text: "Caller hello "},
	})
	sess.handleServerContent(context.Background(), &genai.LiveServerContent{
		InputTranscription:  &genai.Transcription{Text: "world"},
		OutputTranscription: &genai.Transcription{Text: "Hi from "},
	})
	sess.handleServerContent(context.Background(), &genai.LiveServerContent{
		OutputTranscription: &genai.Transcription{Text: "Prospera"},
		GenerationComplete:  true,
	})
	sess.handleServerContent(context.Background(), &genai.LiveServerContent{
		Interrupted: true,
		ModelTurn: &genai.Content{
			Parts: []*genai.Part{
				{
					Text: "Assistant turn response",
				},
				{
					Text:    "Hidden internal thought",
					Thought: true,
				},
				{
					InlineData: &genai.Blob{
						MIMEType: "audio/pcm;rate=24000",
						Data:     make([]byte, 480),
					},
				},
			},
		},
	})

	sess.handleServerContent(context.Background(), &genai.LiveServerContent{
		OutputTranscription: &genai.Transcription{Text: "Closing words before tool call"},
	})
	sess.executeToolCall(context.Background(), &genai.FunctionCall{
		ID:   "call_dtmf_good",
		Name: "send_dtmf",
		Args: map[string]any{"digits": "123#"},
	})
	sess.executeToolCall(context.Background(), &genai.FunctionCall{
		ID:   "call_dtmf_bad",
		Name: "send_dtmf",
		Args: map[string]any{"digits": "BAD"},
	})

	sess.executeToolCall(context.Background(), &genai.FunctionCall{
		ID:   "call_cal_good",
		Name: "consult_calendar",
		Args: map[string]any{"query": "schedule"},
	})

	sess.executeToolCall(context.Background(), &genai.FunctionCall{
		ID:   "call_mem_good",
		Name: "consult_memory",
		Args: map[string]any{"query": "preferences"},
	})

	sess.executeToolCall(context.Background(), &genai.FunctionCall{
		ID:   "call_end_good",
		Name: "end_call",
		Args: map[string]any{"reason": "finished"},
	})

	consultClientErr := &mockConsultClient{
		calendarErr: errors.New("cal error"),
		memoryErr:   errors.New("mem error"),
	}
	sessErr := NewMediaStreamSession(MediaStreamSessionConfig{
		CallID:        "call-err-test",
		ConsultClient: consultClientErr,
	})
	sessErr.executeToolCall(context.Background(), &genai.FunctionCall{
		ID:   "call_cal_err",
		Name: "consult_calendar",
		Args: map[string]any{"query": "error"},
	})
	sessErr.executeToolCall(context.Background(), &genai.FunctionCall{
		ID:   "call_mem_err",
		Name: "consult_memory",
		Args: map[string]any{"query": "error"},
	})

	sessNil := NewMediaStreamSession(MediaStreamSessionConfig{
		CallID: "call-nil-client",
	})
	sessNil.executeToolCall(context.Background(), &genai.FunctionCall{
		ID:   "call_cal_nil",
		Name: "consult_calendar",
		Args: map[string]any{"query": "nil"},
	})
	sessNil.executeToolCall(context.Background(), &genai.FunctionCall{
		ID:   "call_mem_nil",
		Name: "consult_memory",
		Args: map[string]any{"query": "nil"},
	})

	sess.InitiateHangup("test_hangup")
	sess.enqueueOutboundUlaw(make([]byte, 1005*160))
}

func TestMediaStreamSession_RecordsThoughtAndToolWireEvents(t *testing.T) {
	t.Parallel()

	fakeStore := fakes.NewFakeStore()
	callID := "call-wire-events"
	require.NoError(t, fakeStore.CreateOutboundCall(context.Background(), model.VoiceCall{CallID: callID}, 5), "CreateOutboundCall")

	consultClient := &mockConsultClient{
		calendarResp: "3pm slot available",
		memoryErr:    errors.New("memory offline"),
	}
	sess := NewMediaStreamSession(MediaStreamSessionConfig{
		CallID:        callID,
		Store:         fakeStore,
		ConsultClient: consultClient,
	})

	sess.handleModelTurnPart(context.Background(), &genai.Part{
		Text:    "Checking calendar first",
		Thought: true,
	})
	sess.handleModelTurnPart(context.Background(), &genai.Part{
		Text: "Let me check that for you.",
	})
	sess.executeToolCall(context.Background(), &genai.FunctionCall{
		ID:   "fc-cal",
		Name: "consult_calendar",
		Args: map[string]any{"query": "tomorrow"},
	})
	sess.executeToolCall(context.Background(), &genai.FunctionCall{
		ID:   "fc-mem",
		Name: "consult_memory",
		Args: map[string]any{"query": "preferences"},
	})
	sess.executeToolCall(context.Background(), &genai.FunctionCall{
		ID:   "fc-dtmf-ok",
		Name: "send_dtmf",
		Args: map[string]any{"digits": "1"},
	})
	sess.executeToolCall(context.Background(), &genai.FunctionCall{
		ID:   "fc-dtmf-err",
		Name: "send_dtmf",
		Args: map[string]any{"digits": "INVALID"},
	})
	sess.executeToolCall(context.Background(), &genai.FunctionCall{
		ID:   "fc-end",
		Name: "end_call",
		Args: map[string]any{"reason": "done"},
	})

	call, err := fakeStore.GetCall(context.Background(), callID)
	require.NoError(t, err, "GetCall")

	// Expected sequence: thought, assistant, 5x (tool_call + tool_result) = 12 turns
	require.Len(t, call.Transcript, 12, "Transcript")
	checks := []struct {
		idx      int
		role     string
		thinking string
		textSub  string
		toolID   string
		toolName string
		argsSub  string
		wantErr  bool
	}{
		{idx: 0, role: model.RoleThought, thinking: "Checking calendar first"},
		{idx: 1, role: "assistant", textSub: "Let me check that for you."},
		{idx: 2, role: model.RoleToolCall, toolID: "fc-cal", toolName: "consult_calendar", argsSub: `"tomorrow"`},
		{idx: 3, role: model.RoleToolResult, toolID: "fc-cal", toolName: "consult_calendar", textSub: "3pm slot available"},
		{idx: 5, role: model.RoleToolResult, toolID: "fc-mem", toolName: "consult_memory", wantErr: true},
		{idx: 7, role: model.RoleToolResult, toolID: "fc-dtmf-ok", toolName: "send_dtmf", textSub: `"sent"`},
		{idx: 9, role: model.RoleToolResult, toolID: "fc-dtmf-err", toolName: "send_dtmf", wantErr: true},
		{idx: 11, role: model.RoleToolResult, toolID: "fc-end", toolName: "end_call", textSub: `"ending"`},
	}
	for _, c := range checks {
		got := call.Transcript[c.idx]
		require.Equal(t, c.role, got.Role, "turn[%d].Role", c.idx)
		require.Equal(t, c.thinking, got.Thinking, "turn[%d].Thinking", c.idx)
		require.Equal(t, c.toolID, got.ToolCallID, "turn[%d].ToolCallID", c.idx)
		require.Equal(t, c.toolName, got.ToolName, "turn[%d].ToolName", c.idx)
		if c.textSub != "" {
			require.Contains(t, got.Text, c.textSub, "turn[%d].Text", c.idx)
		}
		if c.argsSub != "" {
			require.Contains(t, string(got.ToolArgs), c.argsSub, "turn[%d].ToolArgs", c.idx)
		}
		require.Equal(t, c.wantErr, got.ToolError != "", "turn[%d].ToolError = %q", c.idx, got.ToolError)
	}
}

func TestMediaStreamSession_NilConnAndDialFallbacks(t *testing.T) {
	t.Parallel()

	sessNoDialer := NewMediaStreamSession(MediaStreamSessionConfig{
		CallID: "c-nodialer",
		Config: nil,
	})
	sessNoDialerCfg := NewMediaStreamSession(MediaStreamSessionConfig{
		CallID: "c-nodialer-key",
		Config: &config.Config{GeminiAPIKey: "key"},
	})

	// A canceled context fails the dial before any network use, keeping the
	// no-dialer fallback hermetic while covering both Config branches.
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, sess := range []*MediaStreamSession{sessNoDialer, sessNoDialerCfg} {
		_, err := sess.dialGemini(canceledCtx, "model", nil)
		require.ErrorIs(t, err, context.Canceled, "dialGemini()")
	}

	sessFailDial := NewMediaStreamSession(MediaStreamSessionConfig{
		CallID: "c-faildial",
		GeminiDialer: func(ctx context.Context, modelName string, cfg *genai.LiveConnectConfig) (gemini.LiveSession, error) {
			return nil, errors.New("dial failed")
		},
	})
	sessFailDial.Run(context.Background())
	select {
	case <-sessFailDial.Done():
	case <-time.After(3 * time.Second):
		require.FailNow(t, "timed out waiting for failed-dial session to complete")
	}

	sessNilConsult := NewMediaStreamSession(MediaStreamSessionConfig{
		CallID: "c-nil-consult",
	})
	sessNilConsult.executeToolCall(context.Background(), &genai.FunctionCall{
		ID:   "call_cal_nil",
		Name: "consult_calendar",
		Args: map[string]any{"query": "q"},
	})
	sessNilConsult.executeToolCall(context.Background(), &genai.FunctionCall{
		ID:   "call_mem_nil",
		Name: "consult_memory",
		Args: map[string]any{"query": "q"},
	})
	sessNilConsult.executeToolCall(context.Background(), &genai.FunctionCall{
		ID:   "call_end_nil",
		Name: "end_call",
		Args: map[string]any{"reason": "done"},
	})

	sessFailReconnect := NewMediaStreamSession(MediaStreamSessionConfig{
		CallID: "c-fail-recon",
		GeminiDialer: func(ctx context.Context, modelName string, cfg *genai.LiveConnectConfig) (gemini.LiveSession, error) {
			return nil, errors.New("fail reconnect")
		},
	})
	assert.False(t, sessFailReconnect.reconnectGemini(context.Background()), "reconnectGemini should return false when dial fails")

	sessHelpers := NewMediaStreamSession(MediaStreamSessionConfig{CallID: "c-helpers"})
	sessHelpers.sendTwilioMedia([]byte{0x01})
	sessHelpers.sendTwilioClear()
	sessHelpers.sendTwilioMark("mark")
	assert.Error(t, sessHelpers.sendGeminiAudio(genai.LiveRealtimeInput{}), "expected error when sending audio with nil session")
	assert.Error(t, sessHelpers.sendGeminiClientContent(genai.LiveClientContentInput{}), "expected error when sending client content with nil session")
	assert.Error(t, sessHelpers.sendGeminiToolResponse(genai.LiveToolResponseInput{}), "expected error when sending tool response with nil session")
	sessHelpers.handleInboundTwilioMedia(base64.StdEncoding.EncodeToString(make([]byte, 160)))
	sessHelpers.handleInboundTwilioMedia(base64.StdEncoding.EncodeToString([]byte{}))
}

func TestMediaStreamSession_DisconnectedAMDActions(t *testing.T) {
	t.Parallel()
	sessNoGemini := &MediaStreamSession{
		openingGreeting: "Hello from opening",
	}
	sessNoGemini.handleAMDAction(audio.AMDActionSwitchToVoicemail)
	sessNoGemini.handleAMDAction(audio.AMDActionSpeakVoicemailAndHangup)
	sessNoGemini.handleAMDAction(audio.AMDActionReleaseGreeting)
	assert.True(t, sessNoGemini.greetingReleased, "expected greeting released after AMDActionReleaseGreeting")

	sessWithDialFail := &MediaStreamSession{
		geminiDialer: func(ctx context.Context, modelName string, cfg *genai.LiveConnectConfig) (gemini.LiveSession, error) {
			return nil, errors.New("dial fail")
		},
	}
	require.False(t, sessWithDialFail.reconnectGemini(context.Background()), "expected reconnect failure")
}

func TestMediaStreamSession_TestConnSends(t *testing.T) {
	t.Parallel()

	fakeSess := newFakeLiveSession(nil)
	sessLive := NewMediaStreamSession(MediaStreamSessionConfig{CallID: "call-testconn-live"})
	sessLive.mu.Lock()
	sessLive.geminiSession = fakeSess
	sessLive.mu.Unlock()
	require.NoError(t, sessLive.Steer("say hello now", "say"), "Steer()")

	got := fakeSess.lastClientContentText()
	require.Contains(t, got, "say immediately", "gemini payload, want say-immediately instruction")
	require.Contains(t, got, "say hello now", "gemini payload, want say-immediately instruction")
}

func TestMediaStreamSession_HandleTwilioHangupMark(t *testing.T) {
	t.Parallel()

	st := testutil.SetUpTestStore(t)
	require.NoError(t, st.CreateOutboundCall(context.Background(), model.VoiceCall{
		CallID:     "call-hangup-stored",
		Direction:  "outbound",
		State:      "in-progress",
		FromNumber: "+15105550100",
		ToNumber:   "+15105550199",
		Brief:      model.CallBrief{Task: "Confirm doctor visit"},
		StartedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}, 5), "CreateOutboundCall")

	failingClient := &fakes.FakeTwilio{HangupErr: errors.New("hangup boom")}
	plainClient := &fakes.FakeTwilio{}

	tests := []struct {
		name      string
		callID    string
		sid       string
		client    *fakes.FakeTwilio
		withStore bool
	}{
		{name: "hangup error surfaces caller sid", callID: "call-hangup-err", sid: "CA_hang_err", client: failingClient},
		{name: "stored call transitions to completed", callID: "call-hangup-stored", sid: "CA_hang_ok", client: plainClient, withStore: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sess := NewMediaStreamSession(MediaStreamSessionConfig{CallID: tc.callID})
			sess.twilioClient = tc.client
			if tc.withStore {
				sess.store = st
			}
			sess.SetProviderCallSID(tc.sid)
			sess.handleTwilioHangupMark(context.Background())
			require.Equal(t, []string{tc.sid}, tc.client.HungUpCallSIDs, "hungUpCallSIDs")
			if tc.withStore {
				got, err := st.GetCall(context.Background(), tc.callID)
				require.NoError(t, err, "GetCall()")
				require.NotNil(t, got, "stored call")
				require.Equal(t, "completed", got.State, "stored state")
			}
		})
	}
}

func TestMediaStreamSession_ClearTruncation(t *testing.T) {
	t.Parallel()

	sess := NewMediaStreamSession(MediaStreamSessionConfig{CallID: "call-clear-trunc"})
	sess.recordedPCM = make([]int16, 320)
	sess.inCursor = 160
	sess.outCursor = 200
	sess.sendTwilioClear()
	require.Equal(t, 160, sess.outCursor, "outCursor after clear truncation")
	require.Len(t, sess.recordedPCM, 160, "recordedPCM after clear truncation")
}

func TestMediaStreamSession_RecordingEdges(t *testing.T) {
	t.Parallel()

	sess := NewMediaStreamSession(MediaStreamSessionConfig{CallID: "call-rec-edge"})
	sess.recordedPCM = make([]int16, 4)
	sess.inCursor = 1
	sess.recordInboundPCM([]int16{7, 8})
	require.Equal(t, int16(7), sess.recordedPCM[1], "recordedPCM[1]")
	require.Equal(t, int16(8), sess.recordedPCM[2], "recordedPCM[2]")
	require.Len(t, sess.recordedPCM, 4, "recordedPCM")
	sess.inCursor = 4
	sess.recordInboundPCM([]int16{5})
	require.Len(t, sess.recordedPCM, 5, "recordedPCM after append")

	sessFull := NewMediaStreamSession(MediaStreamSessionConfig{CallID: "call-rec-full"})
	sessFull.inCursor = maxRecordingSamples
	sessFull.recordInboundPCM([]int16{9})
	require.Equal(t, maxRecordingSamples, sessFull.inCursor, "inCursor cap")

	sessOut := NewMediaStreamSession(MediaStreamSessionConfig{CallID: "call-rec-out"})
	sessOut.recordedPCM = make([]int16, 4)
	sessOut.recordOutboundUlaw([]byte{0xFE})
	require.Len(t, sessOut.recordedPCM, 4, "recordedPCM")

	sessOutFull := NewMediaStreamSession(MediaStreamSessionConfig{CallID: "call-rec-out-full"})
	sessOutFull.inCursor = maxRecordingSamples
	sessOutFull.outCursor = maxRecordingSamples
	sessOutFull.recordOutboundUlaw([]byte{0xFE})
	require.Equal(t, maxRecordingSamples, sessOutFull.outCursor, "outCursor cap")
}
