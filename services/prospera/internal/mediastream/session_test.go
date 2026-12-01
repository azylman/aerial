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
	toolResponses   []genai.LiveToolResponseInput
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

func (f *fakeLiveSession) SendToolResponse(input genai.LiveToolResponseInput) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return io.EOF
	}
	f.toolResponses = append(f.toolResponses, input)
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
		t.Fatal("timed out waiting for the bridge session to run")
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
	if err != nil {
		t.Fatalf("Issue() err = %v", err)
	}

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
	if err != nil {
		t.Fatalf("dial twilio media stream failed: %v", err)
	}
	defer twilioWS.Close()

	startMsg := map[string]any{
		"event":     "start",
		"streamSid": "MZ123",
		"start": map[string]any{
			"streamSid": "MZ123",
			"callSid":   "CA_twilio_123",
		},
	}
	if err = twilioWS.WriteJSON(startMsg); err != nil {
		t.Fatalf("write start event: %v", err)
	}

	sess := requireBridgeSession(t, bridgeRan)

	select {
	case <-sess.Started():
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for session start event")
	}

	if got := sess.ProviderCallSID(); got != "CA_twilio_123" {
		t.Fatalf("ProviderCallSID() = %q, want CA_twilio_123 from start event", got)
	}

	injectTwilioAudioFrames(t, twilioWS)

	exerciseBridgeSteerAndAMD(t, sessionMgr, "call-test-bridge", "CA_twilio_123")

	waitForMediaFrame(t, twilioWS)

	if err := sessionMgr.SteerCall(t.Context(), "call-test-bridge", "test_end_trigger", "guidance"); err != nil {
		t.Fatalf("trigger end_call err: %v", err)
	}

	waitForHangupMark(t, twilioWS)

	select {
	case <-sess.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for session to complete")
	}

	if !fakeGem.hasRealtimeAudio() {
		t.Error("expected Gemini Live to receive realtimeInput.audio chunk after normalized AMD cadence release")
	}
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
		if err := ws.WriteJSON(map[string]any{
			"event":     "media",
			"streamSid": "MZ123",
			"media": map[string]any{
				"payload": loudPayload,
			},
		}); err != nil {
			t.Fatalf("WriteJSON media frame failed: %v", err)
		}
	}
	for range 31 {
		if err := ws.WriteJSON(map[string]any{
			"event":     "media",
			"streamSid": "MZ123",
			"media": map[string]any{
				"payload": quietPayload,
			},
		}); err != nil {
			t.Fatalf("WriteJSON media frame failed: %v", err)
		}
	}
}

func waitForMediaFrame(t *testing.T, ws *websocket.Conn) {
	t.Helper()
	for {
		if err := ws.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatalf("SetReadDeadline failed: %v", err)
		}
		_, data, err := ws.ReadMessage()
		if err != nil {
			t.Fatalf("reading from Twilio WS failed: %v", err)
		}
		var evt map[string]any
		if err := json.Unmarshal(data, &evt); err != nil {
			continue
		}
		if evt["event"] == "media" {
			if evt["streamSid"] != "MZ123" {
				t.Errorf("outbound media frame streamSid = %v, want MZ123", evt["streamSid"])
			}
			return
		}
	}
}

func waitForHangupMark(t *testing.T, ws *websocket.Conn) {
	t.Helper()
	for {
		if err := ws.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
			t.Fatalf("SetReadDeadline failed: %v", err)
		}
		_, data, err := ws.ReadMessage()
		if err != nil {
			t.Fatalf("reading from Twilio WS failed before hangup mark: %v", err)
		}
		var evt map[string]any
		if err := json.Unmarshal(data, &evt); err != nil {
			continue
		}
		if markObj, ok := evt["mark"].(map[string]any); ok && evt["event"] == "mark" && markObj["name"] == "hangup" {
			if err := ws.WriteJSON(map[string]any{
				"event":     "mark",
				"streamSid": "MZ123",
				"mark":      map[string]any{"name": "hangup"},
			}); err != nil {
				t.Fatalf("WriteJSON hangup mark failed: %v", err)
			}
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
	if err != nil {
		t.Fatalf("Issue failed: %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sessionMgr.HandleMediaWebSocket(w, r)
	}))
	t.Cleanup(server.Close)

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "?token=" + token
	twilioWS, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	if err != nil {
		t.Fatalf("dial twilio ws failed: %v", err)
	}
	defer twilioWS.Close()

	if err := twilioWS.WriteJSON(map[string]any{
		"event":     "start",
		"streamSid": "MZ_recon",
		"start":     map[string]any{"streamSid": "MZ_recon", "callSid": "CA_recon"},
	}); err != nil {
		t.Fatalf("WriteJSON start failed: %v", err)
	}

	select {
	case <-reconnected:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Gemini reconnection")
	}

	countMu.Lock()
	finalCount := connCount
	countMu.Unlock()

	if finalCount < 2 {
		t.Fatalf("expected Gemini to reconnect (connCount >= 2), got %d", finalCount)
	}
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
	if err != nil {
		t.Fatalf("Issue failed: %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sessionMgr.HandleMediaWebSocket(w, r)
	}))
	t.Cleanup(server.Close)

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "?token=" + token
	twilioWS, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	if err != nil {
		t.Fatalf("dial twilio ws failed: %v", err)
	}
	defer twilioWS.Close()

	if err := twilioWS.WriteJSON(map[string]any{
		"event":     "start",
		"streamSid": "MZ_barge",
		"start":     map[string]any{"streamSid": "MZ_barge", "callSid": "CA_barge"},
	}); err != nil {
		t.Fatalf("WriteJSON start failed: %v", err)
	}

	sess := requireBridgeSession(t, bridgeRan)

	select {
	case <-sess.Started():
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for start")
	}

	sess.handleAMDAction(audio.AMDActionReleaseGreeting)
	sess.handleAMDAction(audio.AMDActionSwitchToVoicemail)
	sess.handleAMDAction(audio.AMDActionSpeakVoicemailAndHangup)
	sess.HandleAMD("human")

	if err := sess.Steer("guidance instruction", "guidance"); err != nil {
		t.Fatalf("Steer failed: %v", err)
	}
	if err := sess.Steer("say instruction", "say"); err != nil {
		t.Fatalf("Steer failed: %v", err)
	}

	sess.handleInboundTwilioMedia("")
	sess.handleInboundTwilioMedia("invalid-base64!!!")

	executeBargeInToolCalls(context.Background(), sess)

	if !waitForClearEvent(twilioWS) {
		t.Error("expected to see clear event on Twilio WS after barge-in/voicemail")
	}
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
	if err != nil {
		t.Fatalf("Issue failed: %v", err)
	}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sessionMgr.HandleMediaWebSocket(w, r)
	}))
	t.Cleanup(server.Close)

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "?token=" + token
	twilioWS, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	if err != nil {
		t.Fatalf("dial twilio ws failed: %v", err)
	}
	defer twilioWS.Close()

	if err := twilioWS.WriteJSON(map[string]any{
		"event":     "start",
		"streamSid": tc.streamSID,
		"start":     map[string]any{"streamSid": tc.streamSID, "callSid": tc.providerSID},
	}); err != nil {
		t.Fatalf("WriteJSON start failed: %v", err)
	}

	sess := requireBridgeSession(t, bridgeRan)

	if tc.wantPromptSub != "" && !strings.Contains(sess.systemPrompt, tc.wantPromptSub) {
		t.Fatalf("system prompt missing %q:\n%s", tc.wantPromptSub, sess.systemPrompt)
	}
	if tc.wantGreetSub != "" && !strings.Contains(sess.openingGreeting, tc.wantGreetSub) {
		t.Fatalf("openingGreeting missing %q: %s", tc.wantGreetSub, sess.openingGreeting)
	}

	select {
	case <-sess.Started():
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for start")
	}

	if err := twilioWS.WriteJSON(map[string]any{
		"event": "stop",
		"stop":  map[string]any{"callSid": tc.providerSID},
	}); err != nil {
		t.Fatalf("WriteJSON stop failed: %v", err)
	}

	select {
	case <-sess.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for done")
	}
}

func exerciseBridgeSteerAndAMD(t *testing.T, sessionMgr *CallSessionManager, callID, providerSID string) {
	t.Helper()
	if err := sessionMgr.SteerCall(t.Context(), callID, "Focus on price confirmation", "guidance"); err != nil {
		t.Fatalf("SteerCall(guidance) error: %v", err)
	}
	if err := sessionMgr.SteerCall(t.Context(), callID, "Understood, thank you", "say"); err != nil {
		t.Fatalf("SteerCall(say) error: %v", err)
	}
	if err := sessionMgr.SteerCall(t.Context(), callID, "test_dtmf_trigger", "guidance"); err != nil {
		t.Fatalf("trigger dtmf err: %v", err)
	}
	if err := sessionMgr.SteerCall(t.Context(), callID, "test_calendar_trigger", "guidance"); err != nil {
		t.Fatalf("trigger calendar err: %v", err)
	}
	if err := sessionMgr.SteerCall(t.Context(), callID, "test_memory_trigger", "guidance"); err != nil {
		t.Fatalf("trigger memory err: %v", err)
	}
	if err := sessionMgr.HandleAMDWebhook(t.Context(), providerSID, "human"); err != nil {
		t.Fatalf("HandleAMDWebhook() error: %v", err)
	}
}

func setupMediaWebSocketStoreCall(t *testing.T, st *store.PGStore, tc mediaWebSocketModeTestCase) {
	t.Helper()
	ctx := t.Context()
	switch tc.direction {
	case "outbound":
		if err := st.CreateOutboundCall(ctx, model.VoiceCall{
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
		}, 5); err != nil {
			t.Fatalf("CreateOutboundCall failed: %v", err)
		}
	case "inbound":
		if err := st.CreateInboundCall(ctx, model.VoiceCall{
			CallID:     tc.callID,
			Direction:  "inbound",
			State:      "in-progress",
			FromNumber: "+15105550111",
			ToNumber:   "+15105550100",
			StartedAt:  time.Now().UTC(),
			UpdatedAt:  time.Now().UTC(),
		}); err != nil {
			t.Fatalf("CreateInboundCall failed: %v", err)
		}
	}
}
