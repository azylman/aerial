package mediastream

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genai"

	"github.com/azylman/aerial/services/prospera/internal/audio"
	"github.com/azylman/aerial/services/prospera/internal/config"
	"github.com/azylman/aerial/services/prospera/internal/fakes"
	"github.com/azylman/aerial/services/prospera/internal/gemini"
	"github.com/azylman/aerial/services/prospera/internal/model"
	"github.com/azylman/aerial/services/prospera/internal/store"
	"github.com/azylman/aerial/services/prospera/internal/testutil"
	"github.com/azylman/aerial/services/prospera/internal/twilio"
)

type fakeLiveSession struct {
	mu              sync.Mutex
	recvCh          chan *genai.LiveServerMessage
	closeCh         chan struct{}
	closed          bool
	onClientContent func(s *fakeLiveSession, input genai.LiveClientContentInput)
	audioInputs     []genai.LiveRealtimeInput
	clientContents  []genai.LiveClientContentInput
}

func newFakeLiveSession(onClientContent func(s *fakeLiveSession, input genai.LiveClientContentInput)) *fakeLiveSession {
	return &fakeLiveSession{
		recvCh:          make(chan *genai.LiveServerMessage, 32),
		closeCh:         make(chan struct{}),
		onClientContent: onClientContent,
	}
}

func (f *fakeLiveSession) enqueue(msg *genai.LiveServerMessage) {
	select {
	case f.recvCh <- msg:
	case <-f.closeCh:
	}
}

func (f *fakeLiveSession) Receive() (*genai.LiveServerMessage, error) {
	select {
	case msg := <-f.recvCh:
		return msg, nil
	case <-f.closeCh:
		return nil, io.EOF
	}
}

func (f *fakeLiveSession) SendRealtimeInput(input genai.LiveRealtimeInput) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return io.EOF
	}
	f.audioInputs = append(f.audioInputs, input)
	return nil
}

func (f *fakeLiveSession) SendClientContent(input genai.LiveClientContentInput) error {
	f.mu.Lock()
	if f.closed {
		f.mu.Unlock()
		return io.EOF
	}
	f.clientContents = append(f.clientContents, input)
	cb := f.onClientContent
	f.mu.Unlock()
	if cb != nil {
		cb(f, input)
	}
	return nil
}

func (f *fakeLiveSession) SendToolResponse(_ genai.LiveToolResponseInput) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return io.EOF
	}
	return nil
}

func (f *fakeLiveSession) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.closed {
		f.closed = true
		close(f.closeCh)
	}
	return nil
}

func (f *fakeLiveSession) hasRealtimeAudio() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, in := range f.audioInputs {
		if in.Audio != nil && in.Audio.MIMEType == "audio/pcm;rate=16000" && len(in.Audio.Data) > 0 {
			return true
		}
	}
	return false
}

func (f *fakeLiveSession) lastClientContentText() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.clientContents) == 0 {
		return ""
	}
	last := f.clientContents[len(f.clientContents)-1]
	var sb strings.Builder
	for _, turn := range last.Turns {
		if turn == nil {
			continue
		}
		for _, p := range turn.Parts {
			if p != nil {
				sb.WriteString(p.Text)
			}
		}
	}
	return sb.String()
}

func clientContentText(input genai.LiveClientContentInput) string {
	var sb strings.Builder
	for _, turn := range input.Turns {
		if turn == nil {
			continue
		}
		for _, p := range turn.Parts {
			if p != nil {
				sb.WriteString(p.Text)
			}
		}
	}
	return sb.String()
}

type mockConsultClient struct {
	mu           sync.Mutex
	calendarResp string
	calendarErr  error
	memoryResp   string
	memoryErr    error
}

func (m *mockConsultClient) ConsultCalendar(ctx context.Context, query, startISO, endISO string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calendarResp, m.calendarErr
}

func (m *mockConsultClient) ConsultMemory(ctx context.Context, query string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.memoryResp, m.memoryErr
}

// newBridgeTestSession adapts a manager session request to the concrete bridge implementation.
func newBridgeTestSession(cfg SessionConfig) Session {
	return newBridgeMediaSession(cfg)
}

// newBridgeMediaSession builds the concrete bridge for a manager session request.
func newBridgeMediaSession(cfg SessionConfig) *MediaStreamSession {
	return NewMediaStreamSession(MediaStreamSessionConfig{
		CallID:           cfg.CallID,
		TwilioConn:       cfg.Conn,
		Config:           cfg.Config,
		Store:            cfg.Store,
		TwilioClient:     cfg.TwilioClient,
		ConsultClient:    cfg.ConsultClient,
		OpeningGreeting:  cfg.OpeningGreeting,
		VoicemailMessage: cfg.VoicemailMessage,
		SystemPrompt:     cfg.SystemPrompt,
		Language:         cfg.Language,
		PacerInterval:    cfg.PacerInterval,
		GeminiDialer:     cfg.GeminiDialer,
	})
}

// signalingBridgeSession announces its bridge on ran before delegating Run.
// The manager calls Run only after RegisterSession, so a receive on ran
// means the session is registered and live.
type signalingBridgeSession struct {
	*MediaStreamSession

	ran chan<- *MediaStreamSession
}

func (s signalingBridgeSession) Run(ctx context.Context) {
	s.ran <- s.MediaStreamSession
	s.MediaStreamSession.Run(ctx)
}

// newSignalingBridgeFactory returns a bridge factory plus the channel its
// sessions report on when Run starts.
func newSignalingBridgeFactory() (SessionFactory, <-chan *MediaStreamSession) {
	ran := make(chan *MediaStreamSession, 1)
	factory := func(cfg SessionConfig) Session {
		return signalingBridgeSession{MediaStreamSession: newBridgeMediaSession(cfg), ran: ran}
	}
	return factory, ran
}

// requireBridgeSession waits for the bridge session built by a signaling factory to start running.
func requireBridgeSession(t *testing.T, ran <-chan *MediaStreamSession) *MediaStreamSession {
	t.Helper()
	select {
	case sess := <-ran:
		return sess
	case <-time.After(5 * time.Second):
		require.FailNow(t, "timed out waiting for the bridge session to run")
		return nil
	}
}

func TestMediaStreamBridge_Lifecycle(t *testing.T) {
	t.Parallel()

	fakeGem := newFakeLiveSession(respondLifecycleGeminiEvent)

	cfg := &config.Config{
		GeminiLiveModel:     "gemini-3.8-live",
		GeminiFallbackModel: "gemini-3.1-flash-live-preview",
		GeminiVoiceName:     "Kore",
	}

	twilioClient := &fakes.FakeTwilio{}
	consultClient := &mockConsultClient{
		calendarResp: "Dentist appointment at 2pm",
		memoryResp:   "Home address: 123 Example St",
	}
	tokenMgr := twilio.NewStreamTokenManager(time.Now, nil)

	bridgeFactory, bridgeRan := newSignalingBridgeFactory()
	sessionMgr := NewCallSessionManager(fakes.StaticConfig{Cfg: cfg}, nil, twilioClient, consultClient, tokenMgr,
		WithPacerInterval(1*time.Millisecond),
		WithGeminiDialer(func(ctx context.Context, modelName string, cfg *genai.LiveConnectConfig) (gemini.LiveSession, error) {
			return fakeGem, nil
		}),
		WithSessionFactory(bridgeFactory),
	)

	token, err := tokenMgr.Issue("call-test-bridge", 30*time.Second)
	require.NoError(t, err, "Issue()")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sessionMgr.HandleMediaWebSocket(w, r)
	}))
	t.Cleanup(server.Close)

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "?token=" + token

	dialer := websocket.DefaultDialer
	twilioWS, resp, err := dialer.Dial(wsURL, nil)
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	require.NoError(t, err, "dial twilio media stream")
	defer twilioWS.Close()

	startMsg := map[string]any{
		"event":     "start",
		"streamSid": "MZ123",
		"start": map[string]any{
			"streamSid": "MZ123",
			"callSid":   "CA_twilio_123",
		},
	}
	require.NoError(t, twilioWS.WriteJSON(startMsg), "write start event")

	sess := requireBridgeSession(t, bridgeRan)

	select {
	case <-sess.Started():
	case <-time.After(3 * time.Second):
		require.FailNow(t, "timed out waiting for session start event")
	}

	require.Equal(t, "CA_twilio_123", sess.ProviderCallSID(), "ProviderCallSID() from start event")

	injectTwilioAudioFrames(t, twilioWS)

	exerciseBridgeSteerAndAMD(t, sessionMgr, "call-test-bridge", "CA_twilio_123")

	waitForMediaFrame(t, twilioWS)

	require.NoError(t, sessionMgr.SteerCall(t.Context(), "call-test-bridge", "test_end_trigger", "guidance"), "trigger end_call")

	waitForHangupMark(t, twilioWS)

	select {
	case <-sess.Done():
	case <-time.After(3 * time.Second):
		require.FailNow(t, "timed out waiting for session to complete")
	}

	assert.True(t, fakeGem.hasRealtimeAudio(), "expected Gemini Live to receive realtimeInput.audio chunk after normalized AMD cadence release")
}

func respondLifecycleGeminiEvent(fakeGem *fakeLiveSession, input genai.LiveClientContentInput) {
	msgStr := clientContentText(input)
	switch {
	case strings.Contains(msgStr, "Call connected"):
		fakeGem.enqueue(&genai.LiveServerMessage{
			ServerContent: &genai.LiveServerContent{
				ModelTurn: &genai.Content{
					Parts: []*genai.Part{
						{
							InlineData: &genai.Blob{
								MIMEType: "audio/pcm;rate=24000",
								Data:     make([]byte, 4800),
							},
						},
						{
							Text:    "Internal thinking reasoning",
							Thought: true,
						},
					},
				},
				OutputTranscription: &genai.Transcription{
					Text: "Hello, this is Prospera speaking.",
				},
				TurnComplete: true,
			},
		})
	case strings.Contains(msgStr, "test_dtmf_trigger"):
		fakeGem.enqueue(&genai.LiveServerMessage{
			ToolCall: &genai.LiveServerToolCall{
				FunctionCalls: []*genai.FunctionCall{
					{
						ID:   "call_dtmf_1",
						Name: "send_dtmf",
						Args: map[string]any{"digits": "12w3"},
					},
				},
			},
		})
	case strings.Contains(msgStr, "test_calendar_trigger"):
		fakeGem.enqueue(&genai.LiveServerMessage{
			ToolCall: &genai.LiveServerToolCall{
				FunctionCalls: []*genai.FunctionCall{
					{
						ID:   "call_cal_1",
						Name: "consult_calendar",
						Args: map[string]any{"query": "dentist", "start_iso": "2026-10-26T00:00:00Z"},
					},
				},
			},
		})
	case strings.Contains(msgStr, "test_memory_trigger"):
		fakeGem.enqueue(&genai.LiveServerMessage{
			ToolCall: &genai.LiveServerToolCall{
				FunctionCalls: []*genai.FunctionCall{
					{
						ID:   "call_mem_1",
						Name: "consult_memory",
						Args: map[string]any{"query": "address"},
					},
				},
			},
		})
	case strings.Contains(msgStr, "test_end_trigger"):
		fakeGem.enqueue(&genai.LiveServerMessage{
			ToolCall: &genai.LiveServerToolCall{
				FunctionCalls: []*genai.FunctionCall{
					{
						ID:   "call_end_1",
						Name: "end_call",
						Args: map[string]any{"reason": "task_completed"},
					},
				},
			},
		})
	}
}

func injectTwilioAudioFrames(t *testing.T, ws *websocket.Conn) {
	t.Helper()
	quietUlaw := make([]byte, 160)
	for i := range quietUlaw {
		quietUlaw[i] = 0xFE
	}
	quietPayload := base64.StdEncoding.EncodeToString(quietUlaw)
	loudUlaw := make([]byte, 160)
	for i := range loudUlaw {
		loudUlaw[i] = 0x00
	}
	loudPayload := base64.StdEncoding.EncodeToString(loudUlaw)

	for range 15 {
		require.NoError(t, ws.WriteJSON(map[string]any{
			"event":     "media",
			"streamSid": "MZ123",
			"media": map[string]any{
				"payload": loudPayload,
			},
		}), "WriteJSON media frame")
	}
	for range 31 {
		require.NoError(t, ws.WriteJSON(map[string]any{
			"event":     "media",
			"streamSid": "MZ123",
			"media": map[string]any{
				"payload": quietPayload,
			},
		}), "WriteJSON media frame")
	}
}

func waitForMediaFrame(t *testing.T, ws *websocket.Conn) {
	t.Helper()
	for {
		require.NoError(t, ws.SetReadDeadline(time.Now().Add(3*time.Second)), "SetReadDeadline")
		_, data, err := ws.ReadMessage()
		require.NoError(t, err, "reading from Twilio WS")
		var evt map[string]any
		if err := json.Unmarshal(data, &evt); err != nil {
			continue
		}
		if evt["event"] == "media" {
			assert.Equal(t, "MZ123", evt["streamSid"], "outbound media frame streamSid")
			return
		}
	}
}

func waitForHangupMark(t *testing.T, ws *websocket.Conn) {
	t.Helper()
	for {
		require.NoError(t, ws.SetReadDeadline(time.Now().Add(3*time.Second)), "SetReadDeadline")
		_, data, err := ws.ReadMessage()
		require.NoError(t, err, "reading from Twilio WS failed before hangup mark")
		var evt map[string]any
		if err := json.Unmarshal(data, &evt); err != nil {
			continue
		}
		if markObj, ok := evt["mark"].(map[string]any); ok && evt["event"] == "mark" && markObj["name"] == "hangup" {
			require.NoError(t, ws.WriteJSON(map[string]any{
				"event":     "mark",
				"streamSid": "MZ123",
				"mark":      map[string]any{"name": "hangup"},
			}), "WriteJSON hangup mark")
			return
		}
	}
}

func TestMediaStream_TransparentReconnect(t *testing.T) {
	t.Parallel()

	var connCount int
	var countMu sync.Mutex
	reconnected := make(chan struct{})
	var reconnectedOnce sync.Once

	cfg := &config.Config{
		GeminiLiveModel:     "gemini-3.8-live",
		GeminiFallbackModel: "gemini-3.1-flash-live-preview",
		GeminiVoiceName:     "Kore",
	}

	tokenMgr := twilio.NewStreamTokenManager(time.Now, nil)
	sessionMgr := NewCallSessionManager(fakes.StaticConfig{Cfg: cfg}, nil, nil, nil, tokenMgr,
		WithPacerInterval(1*time.Millisecond),
		WithGeminiDialer(func(ctx context.Context, modelName string, cfg *genai.LiveConnectConfig) (gemini.LiveSession, error) {
			countMu.Lock()
			connCount++
			c := connCount
			countMu.Unlock()

			sess := newFakeLiveSession(nil)
			if c == 1 {
				_ = sess.Close()
				return sess, nil
			}
			reconnectedOnce.Do(func() {
				close(reconnected)
			})
			return sess, nil
		}),
		WithSessionFactory(newBridgeTestSession),
	)

	token, err := tokenMgr.Issue("call-reconnect", 30*time.Second)
	require.NoError(t, err, "Issue")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sessionMgr.HandleMediaWebSocket(w, r)
	}))
	t.Cleanup(server.Close)

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "?token=" + token
	twilioWS, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	require.NoError(t, err, "dial twilio ws")
	defer twilioWS.Close()

	require.NoError(t, twilioWS.WriteJSON(map[string]any{
		"event":     "start",
		"streamSid": "MZ_recon",
		"start":     map[string]any{"streamSid": "MZ_recon", "callSid": "CA_recon"},
	}), "WriteJSON start")

	select {
	case <-reconnected:
	case <-time.After(3 * time.Second):
		require.FailNow(t, "timed out waiting for Gemini reconnection")
	}

	countMu.Lock()
	finalCount := connCount
	countMu.Unlock()

	require.GreaterOrEqual(t, finalCount, 2, "expected Gemini to reconnect (connCount >= 2)")
}

func TestMediaStream_BargeInAndVoicemail(t *testing.T) {
	t.Parallel()

	fakeGem := newFakeLiveSession(nil)
	fakeGem.enqueue(&genai.LiveServerMessage{
		ServerContent: &genai.LiveServerContent{
			Interrupted: true,
			ModelTurn: &genai.Content{
				Parts: []*genai.Part{
					{Text: "Spoken text during turn"},
					{
						InlineData: &genai.Blob{
							MIMEType: "audio/pcm;rate=24000",
							Data:     make([]byte, 480),
						},
					},
				},
			},
		},
	})

	tokenMgr := twilio.NewStreamTokenManager(time.Now, nil)

	consultClient := &mockConsultClient{
		calendarErr: errors.New("calendar failed"),
		memoryErr:   errors.New("memory failed"),
	}

	bargeStore := testutil.SetUpTestStore(t)
	bridgeFactory, bridgeRan := newSignalingBridgeFactory()
	sessionMgr := NewCallSessionManager(fakes.StaticConfig{Cfg: &config.Config{}}, bargeStore, nil, consultClient, tokenMgr,
		WithPacerInterval(1*time.Millisecond),
		WithGeminiDialer(func(ctx context.Context, modelName string, cfg *genai.LiveConnectConfig) (gemini.LiveSession, error) {
			return fakeGem, nil
		}),
		WithSessionFactory(bridgeFactory),
	)

	token, err := tokenMgr.Issue("call-bargein", 30*time.Second)
	require.NoError(t, err, "Issue")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sessionMgr.HandleMediaWebSocket(w, r)
	}))
	t.Cleanup(server.Close)

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "?token=" + token
	twilioWS, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	require.NoError(t, err, "dial twilio ws")
	defer twilioWS.Close()

	require.NoError(t, twilioWS.WriteJSON(map[string]any{
		"event":     "start",
		"streamSid": "MZ_barge",
		"start":     map[string]any{"streamSid": "MZ_barge", "callSid": "CA_barge"},
	}), "WriteJSON start")

	sess := requireBridgeSession(t, bridgeRan)

	select {
	case <-sess.Started():
	case <-time.After(2 * time.Second):
		require.FailNow(t, "timed out waiting for start")
	}

	sess.handleAMDAction(audio.AMDActionReleaseGreeting)
	sess.handleAMDAction(audio.AMDActionSwitchToVoicemail)
	sess.handleAMDAction(audio.AMDActionSpeakVoicemailAndHangup)
	sess.HandleAMD("human")

	require.NoError(t, sess.Steer("guidance instruction", "guidance"), "Steer")
	require.NoError(t, sess.Steer("say instruction", "say"), "Steer")

	sess.handleInboundTwilioMedia("")
	sess.handleInboundTwilioMedia("invalid-base64!!!")

	executeBargeInToolCalls(context.Background(), sess)

	assert.True(t, waitForClearEvent(twilioWS), "expected to see clear event on Twilio WS after barge-in/voicemail")
}

func executeBargeInToolCalls(ctx context.Context, sess *MediaStreamSession) {
	sess.executeToolCall(ctx, &genai.FunctionCall{
		ID:   "call_dtmf_good",
		Name: "send_dtmf",
		Args: map[string]any{"digits": "123"},
	})
	sess.executeToolCall(ctx, &genai.FunctionCall{
		ID:   "call_cal_good",
		Name: "consult_calendar",
		Args: map[string]any{"query": "schedule"},
	})
	sess.executeToolCall(ctx, &genai.FunctionCall{
		ID:   "call_mem_good",
		Name: "consult_memory",
		Args: map[string]any{"query": "preferences"},
	})
	sess.executeToolCall(ctx, &genai.FunctionCall{
		ID:   "call_dtmf_bad",
		Name: "send_dtmf",
		Args: map[string]any{"digits": "INVALID_DIGIT"},
	})
	sess.executeToolCall(ctx, &genai.FunctionCall{
		ID:   "call_cal_bad",
		Name: "consult_calendar",
		Args: map[string]any{"query": "bad"},
	})
	sess.executeToolCall(ctx, &genai.FunctionCall{
		ID:   "call_mem_bad",
		Name: "consult_memory",
		Args: map[string]any{"query": "bad"},
	})
}

func waitForClearEvent(ws *websocket.Conn) bool {
	for range 20 {
		if err := ws.SetReadDeadline(time.Now().Add(100 * time.Millisecond)); err != nil {
			return false
		}
		_, data, err := ws.ReadMessage()
		if err != nil {
			break
		}
		var evt map[string]any
		if err := json.Unmarshal(data, &evt); err == nil && evt["event"] == "clear" {
			return true
		}
	}
	return false
}

type mediaWebSocketModeTestCase struct {
	name          string
	callID        string
	streamSID     string
	providerSID   string
	direction     string
	callMode      string
	task          string
	voicemailMsg  string
	wantPromptSub string
	wantGreetSub  string
}

func TestHandleMediaWebSocket_LifecycleModes(t *testing.T) {
	t.Parallel()

	tests := []mediaWebSocketModeTestCase{
		{
			name:        "stop event terminates session",
			callID:      "call-stop-event",
			streamSID:   "MZ_stop",
			providerSID: "CA_stop",
		},
		{
			name:         "with store call configured",
			callID:       "call-store-configured",
			streamSID:    "MZ_store_cfg",
			providerSID:  "CA_store_cfg",
			direction:    "outbound",
			task:         "Confirm doctor visit",
			voicemailMsg: "Please call the account owner back",
		},
		{
			name:          "inbound mode sets receptionist prompt and greeting",
			callID:        "call-inbound-mode-test",
			streamSID:     "MZ_inbound_test",
			providerSID:   "CA_inbound_test",
			direction:     "inbound",
			wantPromptSub: "CALLBACK RECEPTIONIST MODE:",
			wantGreetSub:  "Answer the incoming call with a warm, brief greeting",
		},
		{
			name:          "notify mode sets notify prompt",
			callID:        "call-notify-mode-test",
			streamSID:     "MZ_notify_test",
			providerSID:   "CA_notify_test",
			direction:     "outbound",
			callMode:      "notify",
			task:          "Alert: package delivered",
			wantPromptSub: "NOTIFY MODE:",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runMediaWebSocketModeCase(t, tc)
		})
	}
}

func runMediaWebSocketModeCase(t *testing.T, tc mediaWebSocketModeTestCase) {
	t.Helper()

	st := testutil.SetUpTestStore(t)
	setupMediaWebSocketStoreCall(t, st, tc)

	tokenMgr := twilio.NewStreamTokenManager(time.Now, nil)
	bridgeFactory, bridgeRan := newSignalingBridgeFactory()
	sessionMgr := NewCallSessionManager(fakes.StaticConfig{Cfg: &config.Config{}}, st, nil, nil, tokenMgr,
		WithPacerInterval(1*time.Millisecond),
		WithGeminiDialer(func(ctx context.Context, modelName string, cfg *genai.LiveConnectConfig) (gemini.LiveSession, error) {
			return newFakeLiveSession(nil), nil
		}),
		WithSessionFactory(bridgeFactory),
	)

	token, err := tokenMgr.Issue(tc.callID, 30*time.Second)
	require.NoError(t, err, "Issue")

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sessionMgr.HandleMediaWebSocket(w, r)
	}))
	t.Cleanup(server.Close)

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "?token=" + token
	twilioWS, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	require.NoError(t, err, "dial twilio ws")
	defer twilioWS.Close()

	require.NoError(t, twilioWS.WriteJSON(map[string]any{
		"event":     "start",
		"streamSid": tc.streamSID,
		"start":     map[string]any{"streamSid": tc.streamSID, "callSid": tc.providerSID},
	}), "WriteJSON start")

	sess := requireBridgeSession(t, bridgeRan)

	if tc.wantPromptSub != "" {
		require.Contains(t, sess.systemPrompt, tc.wantPromptSub, "system prompt")
	}
	if tc.wantGreetSub != "" {
		require.Contains(t, sess.openingGreeting, tc.wantGreetSub, "openingGreeting")
	}

	select {
	case <-sess.Started():
	case <-time.After(3 * time.Second):
		require.FailNow(t, "timed out waiting for start")
	}

	require.NoError(t, twilioWS.WriteJSON(map[string]any{
		"event": "stop",
		"stop":  map[string]any{"callSid": tc.providerSID},
	}), "WriteJSON stop")

	select {
	case <-sess.Done():
	case <-time.After(3 * time.Second):
		require.FailNow(t, "timed out waiting for done")
	}
}

func exerciseBridgeSteerAndAMD(t *testing.T, sessionMgr *CallSessionManager, callID, providerSID string) {
	t.Helper()
	require.NoError(t, sessionMgr.SteerCall(t.Context(), callID, "Focus on price confirmation", "guidance"), "SteerCall(guidance)")
	require.NoError(t, sessionMgr.SteerCall(t.Context(), callID, "Understood, thank you", "say"), "SteerCall(say)")
	require.NoError(t, sessionMgr.SteerCall(t.Context(), callID, "test_dtmf_trigger", "guidance"), "trigger dtmf")
	require.NoError(t, sessionMgr.SteerCall(t.Context(), callID, "test_calendar_trigger", "guidance"), "trigger calendar")
	require.NoError(t, sessionMgr.SteerCall(t.Context(), callID, "test_memory_trigger", "guidance"), "trigger memory")
	require.NoError(t, sessionMgr.HandleAMDWebhook(t.Context(), providerSID, "human"), "HandleAMDWebhook()")
}

func setupMediaWebSocketStoreCall(t *testing.T, st *store.PGStore, tc mediaWebSocketModeTestCase) {
	t.Helper()
	ctx := t.Context()
	switch tc.direction {
	case "outbound":
		require.NoError(t, st.CreateOutboundCall(ctx, model.VoiceCall{
			CallID:     tc.callID,
			Direction:  "outbound",
			State:      "initiated",
			FromNumber: "+15105550100",
			ToNumber:   "+15105550199",
			Brief: model.CallBrief{
				Mode:             tc.callMode,
				Task:             tc.task,
				VoicemailMessage: tc.voicemailMsg,
			},
			StartedAt: time.Now().UTC(),
			UpdatedAt: time.Now().UTC(),
		}, 5), "CreateOutboundCall")
	case "inbound":
		require.NoError(t, st.CreateInboundCall(ctx, model.VoiceCall{
			CallID:     tc.callID,
			Direction:  "inbound",
			State:      "in-progress",
			FromNumber: "+15105550111",
			ToNumber:   "+15105550100",
			StartedAt:  time.Now().UTC(),
			UpdatedAt:  time.Now().UTC(),
		}), "CreateInboundCall")
	}
}

func TestMediaStreamSession_InterruptedTranscriptTag(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	st := testutil.SetUpTestStore(t)
	const callID = "call-interrupted-transcript"
	require.NoError(t, st.CreateOutboundCall(ctx, model.VoiceCall{
		CallID:     callID,
		Direction:  "outbound",
		State:      "in-progress",
		FromNumber: "+15105550100",
		ToNumber:   "+15105550199",
		StartedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}, 5), "CreateOutboundCall")

	sess := NewMediaStreamSession(MediaStreamSessionConfig{
		CallID: callID,
		Store:  st,
	})

	// 1. Interrupted with buffered assistant output appends " — [interrupted]".
	sess.handleServerContent(ctx, &genai.LiveServerContent{
		OutputTranscription: &genai.Transcription{Text: "The inspection is $9.99 and alignment is $149.99."},
	})
	sess.handleServerContent(ctx, &genai.LiveServerContent{
		Interrupted: true,
	})

	// 2. Interrupted with an empty output buffer emits no empty turn.
	sess.handleServerContent(ctx, &genai.LiveServerContent{
		Interrupted: true,
	})

	// 3. Normal TurnComplete flushes without the interrupted suffix.
	sess.handleServerContent(ctx, &genai.LiveServerContent{
		OutputTranscription: &genai.Transcription{Text: "Yes, it is an electric vehicle."},
		TurnComplete:        true,
	})

	call, err := st.GetCall(ctx, callID)
	require.NoError(t, err, "GetCall")
	require.NotNil(t, call, "call should exist")
	require.Len(t, call.Transcript, 2, "expected exactly 2 transcript turns")
	assert.Equal(t, "assistant", call.Transcript[0].Role)
	assert.Equal(t, "The inspection is $9.99 and alignment is $149.99. — [interrupted]", call.Transcript[0].Text)
	assert.Equal(t, "assistant", call.Transcript[1].Role)
	assert.Equal(t, "Yes, it is an electric vehicle.", call.Transcript[1].Text)
}
