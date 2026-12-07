package mediastream

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/prospera/internal/config"
	"github.com/azylman/aerial/services/prospera/internal/fakes"
	"github.com/azylman/aerial/services/prospera/internal/model"
	"github.com/azylman/aerial/services/prospera/internal/store"
	"github.com/azylman/aerial/services/prospera/internal/testutil"
	"github.com/azylman/aerial/services/prospera/internal/twilio"
)

type fakeManagedSession struct {
	mu           sync.Mutex
	providerSID  string
	wav          []byte
	steerErr     error
	steeredMsg   string
	steeredMode  string
	amdAnswers   []string
	hangupReason string
	ran          chan struct{}
	runOnce      sync.Once
}

func newFakeManagedSession(providerSID string, wav []byte) *fakeManagedSession {
	return &fakeManagedSession{providerSID: providerSID, wav: wav, ran: make(chan struct{})}
}

func (s *fakeManagedSession) ProviderCallSID() string {
	return s.providerSID
}

func (s *fakeManagedSession) RecordingWAV() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.wav
}

func (s *fakeManagedSession) Steer(message, mode string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.steeredMsg = message
	s.steeredMode = mode
	return s.steerErr
}

func (s *fakeManagedSession) steered() (string, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.steeredMsg, s.steeredMode
}

func (s *fakeManagedSession) HandleAMD(answeredBy string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.amdAnswers = append(s.amdAnswers, answeredBy)
}

func (s *fakeManagedSession) amdCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.amdAnswers)
}

func (s *fakeManagedSession) InitiateHangup(reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hangupReason = reason
}

func (s *fakeManagedSession) hangup() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hangupReason
}

func (s *fakeManagedSession) Run(_ context.Context) {
	s.runOnce.Do(func() { close(s.ran) })
}

func newTestManager() *CallSessionManager {
	return NewCallSessionManager(fakes.StaticConfig{Cfg: &config.Config{}}, nil, nil, nil, twilio.NewStreamTokenManager(time.Now, nil))
}

func TestCallSessionManager_GetSession(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		register  bool
		lookup    string
		wantFound bool
	}{
		{name: "miss on empty manager", register: false, lookup: "call-1", wantFound: false},
		{name: "hit after register", register: true, lookup: "call-1", wantFound: true},
		{name: "miss for unknown id", register: true, lookup: "call-other", wantFound: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mgr := newTestManager()
			sess := newFakeManagedSession("CA_1", nil)
			if tc.register {
				mgr.RegisterSession("call-1", sess)
			}
			found, ok := mgr.GetSession(tc.lookup)
			require.Equal(t, tc.wantFound, ok, "GetSession(%q) ok", tc.lookup)
			if tc.wantFound {
				require.Same(t, sess, found, "GetSession returned unexpected session")
			}
		})
	}
}

func TestCallSessionManager_GetSessionByProviderSID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		lookup    string
		wantFound bool
	}{
		{name: "hit on matching provider sid", lookup: "CA_match", wantFound: true},
		{name: "miss on unknown provider sid", lookup: "CA_unknown", wantFound: false},
		{name: "miss on empty sid", lookup: "", wantFound: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mgr := newTestManager()
			mgr.RegisterSession("call-1", newFakeManagedSession("CA_match", nil))
			found, ok := mgr.GetSessionByProviderSID(tc.lookup)
			require.Equal(t, tc.wantFound, ok, "GetSessionByProviderSID(%q) ok", tc.lookup)
			if tc.wantFound {
				require.Equal(t, "CA_match", found.ProviderCallSID(), "ProviderCallSID()")
			}
		})
	}
}

func TestCallSessionManager_ActiveIDsAndCount(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		ids       []string
		wantCount int
	}{
		{name: "empty manager", ids: nil, wantCount: 0},
		{name: "single session", ids: []string{"call-a"}, wantCount: 1},
		{name: "two sessions", ids: []string{"call-a", "call-b"}, wantCount: 2},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mgr := newTestManager()
			for _, id := range tc.ids {
				mgr.RegisterSession(id, newFakeManagedSession("", nil))
			}
			require.Equal(t, tc.wantCount, mgr.ActiveCount(), "ActiveCount()")
			gotIDs := mgr.ActiveCallIDs()
			require.Len(t, gotIDs, len(tc.ids), "ActiveCallIDs()")
			for _, id := range tc.ids {
				require.Contains(t, gotIDs, id, "ActiveCallIDs()")
			}
		})
	}
}

func TestCallSessionManager_Deregister(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		register      []string
		deregister    string
		wantRemaining []string
	}{
		{name: "removes registered session", register: []string{"call-a", "call-b"}, deregister: "call-a", wantRemaining: []string{"call-b"}},
		{name: "unknown id is a noop", register: []string{"call-a"}, deregister: "call-ghost", wantRemaining: []string{"call-a"}},
		{name: "nil session skips recording snapshot", register: nil, deregister: "call-nil", wantRemaining: []string{}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mgr := newTestManager()
			for _, id := range tc.register {
				mgr.RegisterSession(id, newFakeManagedSession("", nil))
			}
			if tc.register == nil {
				mgr.RegisterSession(tc.deregister, nil)
			}
			mgr.DeregisterSession(tc.deregister)
			require.Equal(t, len(tc.wantRemaining), mgr.ActiveCount(), "ActiveCount()")
			for _, id := range tc.wantRemaining {
				_, ok := mgr.GetSession(id)
				require.True(t, ok, "GetSession(%q) missed after deregister", id)
			}
			require.Nil(t, mgr.GetRecordingWAV(tc.deregister), "GetRecordingWAV(%q)", tc.deregister)
		})
	}
}

func TestCallSessionManager_SteerCall(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		registered  bool
		withStore   bool
		steerErr    bool
		wantErrSub  string
		wantMessage string
		wantMode    string
	}{
		{name: "missing session returns not-active error", registered: false, withStore: false, steerErr: false, wantErrSub: `session: call "call-steer" is not currently active`},
		{name: "steers without store", registered: true, withStore: false, steerErr: false, wantMessage: "be polite", wantMode: "guidance"},
		{name: "steers with store", registered: true, withStore: true, steerErr: false, wantMessage: "say hello", wantMode: "say"},
		{name: "session steer error propagates", registered: true, withStore: false, steerErr: true, wantErrSub: "bridge offline"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := makeSteerStore(t, tc.withStore)
			mgr := NewCallSessionManager(fakes.StaticConfig{Cfg: &config.Config{}}, st, nil, nil, twilio.NewStreamTokenManager(time.Now, nil))
			sess := newFakeManagedSession("", nil)
			if tc.steerErr {
				sess.steerErr = errors.New("bridge offline")
			}
			if tc.registered {
				mgr.RegisterSession("call-steer", sess)
			}
			err := mgr.SteerCall(context.Background(), "call-steer", tc.wantMessage, tc.wantMode)
			if tc.wantErrSub != "" {
				require.ErrorContains(t, err, tc.wantErrSub, "SteerCall")
				return
			}
			require.NoError(t, err, "SteerCall")
			gotMsg, gotMode := sess.steered()
			require.Equal(t, tc.wantMessage, gotMsg, "steered message")
			require.Equal(t, tc.wantMode, gotMode, "steered mode")
			if tc.withStore {
				assertSteeredInstruction(t, st, tc.wantMessage, tc.wantMode)
			}
		})
	}
}

func makeSteerStore(t *testing.T, withStore bool) store.Store {
	t.Helper()
	if !withStore {
		return nil
	}
	st := store.Store(testutil.SetUpTestStore(t))
	require.NoError(t, st.CreateOutboundCall(context.Background(), model.VoiceCall{
		CallID:     "call-steer",
		Direction:  "outbound",
		State:      "initiated",
		FromNumber: "+15105550100",
		ToNumber:   "+15105550199",
		StartedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}, 5), "CreateOutboundCall")
	return st
}

func assertSteeredInstruction(t *testing.T, st store.Store, wantMessage, wantMode string) {
	t.Helper()
	call, err := st.GetCall(context.Background(), "call-steer")
	require.NoError(t, err, "GetCall")
	require.Len(t, call.OwnerInstructions, 1, "OwnerInstructions")
	got := call.OwnerInstructions[0]
	require.Equal(t, wantMessage, got.Instruction, "persisted instruction")
	require.Equal(t, wantMode, got.Mode, "persisted instruction mode")
}

type handleAMDWebhookTestCase struct {
	name          string
	directHit     bool
	storeFallback bool
	storeErr      bool
	withStore     bool
	wantErrSub    string
}

func TestCallSessionManager_HandleAMDWebhook(t *testing.T) {
	t.Parallel()

	tests := []handleAMDWebhookTestCase{
		{name: "missing sid without store returns not-found", directHit: false, storeFallback: false, storeErr: false, withStore: false, wantErrSub: `session: no active session found for provider call sid "CA_missing"`},
		{name: "routes to direct session", directHit: true, storeFallback: false, storeErr: false, withStore: false, wantErrSub: ""},
		{name: "resolves via store lookup", directHit: false, storeFallback: true, storeErr: false, withStore: true, wantErrSub: ""},
		{name: "store error returns not-found", directHit: false, storeFallback: false, storeErr: true, withStore: true, wantErrSub: "no active session found"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runHandleAMDWebhookCase(t, tc)
		})
	}
}

func runHandleAMDWebhookCase(t *testing.T, tc handleAMDWebhookTestCase) {
	t.Helper()
	var st store.Store
	if tc.withStore {
		st = testutil.SetUpTestStore(t)
	}
	if tc.storeErr {
		st = errStore{Store: st}
	}
	mgr := NewCallSessionManager(fakes.StaticConfig{Cfg: &config.Config{}}, st, nil, nil, twilio.NewStreamTokenManager(time.Now, nil))
	sid := "CA_missing"
	sess := newFakeManagedSession("CA_direct", nil)
	if tc.directHit {
		sid = "CA_direct"
		mgr.RegisterSession("call-amd", sess)
	}
	if tc.storeFallback {
		sid = "CA_store_prov"
		require.NoError(t, st.CreateOutboundCall(context.Background(), model.VoiceCall{
			CallID:     "call-amd-store",
			Direction:  "outbound",
			State:      "initiated",
			FromNumber: "+15105550100",
			ToNumber:   "+15105550199",
			StartedAt:  time.Now().UTC(),
			UpdatedAt:  time.Now().UTC(),
		}, 5), "CreateOutboundCall")
		require.NoError(t, st.BindProviderCallSID(context.Background(), "call-amd-store", sid), "BindProviderCallSID")
		mgr.RegisterSession("call-amd-store", sess)
	}
	err := mgr.HandleAMDWebhook(context.Background(), sid, "human")
	if tc.wantErrSub != "" {
		require.ErrorContains(t, err, tc.wantErrSub, "HandleAMDWebhook")
		return
	}
	require.NoError(t, err, "HandleAMDWebhook")
	require.Equal(t, 1, sess.amdCount(), "HandleAMD calls")
}

func TestCallSessionManager_EndCall(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		registered bool
		wantErrSub string
	}{
		{name: "missing call returns not-found", registered: false, wantErrSub: `session: call "call-end" not found`},
		{name: "hangs up active session", registered: true, wantErrSub: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mgr := newTestManager()
			sess := newFakeManagedSession("", nil)
			if tc.registered {
				mgr.RegisterSession("call-end", sess)
			}
			err := mgr.EndCall("call-end")
			if tc.wantErrSub != "" {
				require.ErrorContains(t, err, tc.wantErrSub, "EndCall")
				return
			}
			require.NoError(t, err, "EndCall")
			require.Equal(t, "operator_requested", sess.hangup(), "hangup reason")
		})
	}
}

func TestCallSessionManager_GetRecordingWAV(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		registered   bool
		haveWAV      bool
		deregistered bool
		deleted      bool
		wantLen      int
		wantNextLen  int
	}{
		{name: "missing call returns nil", wantLen: 0, wantNextLen: 0},
		{name: "active session snapshots wav", registered: true, haveWAV: true, wantLen: 7, wantNextLen: 7},
		{name: "active session without wav returns nil", registered: true, wantLen: 0, wantNextLen: 0},
		{name: "deregistered recording survives repeated reads", registered: true, haveWAV: true, deregistered: true, wantLen: 7, wantNextLen: 7},
		{name: "deleted recording is gone", registered: true, haveWAV: true, deregistered: true, deleted: true, wantLen: 7, wantNextLen: 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mgr := newTestManager()
			if tc.registered {
				var wav []byte
				if tc.haveWAV {
					wav = []byte("wavdata")
				}
				mgr.RegisterSession("call-rec", newFakeManagedSession("", wav))
			}
			if tc.deregistered {
				mgr.DeregisterSession("call-rec")
			}
			require.Len(t, mgr.GetRecordingWAV("call-rec"), tc.wantLen, "GetRecordingWAV")
			if tc.deleted {
				mgr.DeleteRecording("call-rec")
			}
			require.Len(t, mgr.GetRecordingWAV("call-rec"), tc.wantNextLen, "second GetRecordingWAV")
		})
	}
}

func TestCallSessionManager_RecordingCap(t *testing.T) {
	t.Parallel()

	mgr := newTestManager()
	for i := range 33 {
		id := "call-cap-" + strconv.Itoa(i)
		mgr.RegisterSession(id, newFakeManagedSession("", []byte("wavdata")))
		mgr.DeregisterSession(id)
	}
	mgr.mu.RLock()
	recorded := len(mgr.recordings)
	mgr.mu.RUnlock()
	require.LessOrEqual(t, recorded, 32, "stored recordings")
	require.NotEmpty(t, mgr.GetRecordingWAV("call-cap-32"), "latest recording was evicted, want it retained")
}

type errStore struct {
	store.Store
}

func (errStore) GetCall(_ context.Context, _ string) (*model.VoiceCall, error) {
	return nil, errors.New("store unavailable")
}

func (errStore) GetCallByProviderSID(_ context.Context, _ string) (*model.VoiceCall, error) {
	return nil, errors.New("store unavailable")
}

type captureFactory struct {
	mu   sync.Mutex
	cfgs []SessionConfig
	sess *fakeManagedSession
}

func (f *captureFactory) factory(cfg SessionConfig) Session {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cfgs = append(f.cfgs, cfg)
	return f.sess
}

func (f *captureFactory) last() (SessionConfig, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.cfgs) == 0 {
		return SessionConfig{}, false
	}
	return f.cfgs[len(f.cfgs)-1], true
}

func TestCallSessionManager_HandleMediaWebSocketRejects(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		token      string
		wantStatus int
	}{
		{name: "invalid token is unauthorized", token: "invalid", wantStatus: http.StatusUnauthorized},
		{name: "empty token is unauthorized", token: "", wantStatus: http.StatusUnauthorized},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			mgr := NewCallSessionManager(fakes.StaticConfig{Cfg: &config.Config{}}, nil, nil, nil, twilio.NewStreamTokenManager(time.Now, nil),
				WithSessionFactory(func(_ SessionConfig) Session { return newFakeManagedSession("", nil) }),
			)
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/twilio/media-stream?token="+tc.token, http.NoBody)
			mgr.HandleMediaWebSocket(rec, req)
			require.Equal(t, tc.wantStatus, rec.Code, "status")
		})
	}
}

func TestCallSessionManager_HandleMediaWebSocketRequiresFactory(t *testing.T) {
	t.Parallel()

	tokenMgr := twilio.NewStreamTokenManager(time.Now, nil)
	mgr := NewCallSessionManager(fakes.StaticConfig{Cfg: &config.Config{}}, nil, nil, nil, tokenMgr)
	validTok, err := tokenMgr.Issue("call-no-factory", 10*time.Second)
	require.NoError(t, err, "Issue")
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/twilio/media-stream?token="+validTok, http.NoBody)
	mgr.HandleMediaWebSocket(rec, req)
	require.Equal(t, http.StatusInternalServerError, rec.Code, "status")
	require.Equal(t, 0, mgr.ActiveCount(), "ActiveCount()")
	_, ok := tokenMgr.Consume(validTok)
	require.True(t, ok, "stream token was consumed by the factory-less rejection, want it preserved for retry")
}

func TestCallSessionManager_HandleMediaWebSocket_NumberInstructions(t *testing.T) {
	t.Parallel()

	instrDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(instrDir, "+15551112222.md"), []byte("Inbound caller guidance."), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(instrDir, "+15553334444.md"), []byte("Outbound recipient guidance."), 0o600))

	tests := []struct {
		name      string
		direction string
		wantText  string
	}{
		{
			name:      "inbound uses FromNumber",
			direction: "inbound",
			wantText:  "Inbound caller guidance.",
		},
		{
			name:      "outbound uses ToNumber",
			direction: "outbound",
			wantText:  "Outbound recipient guidance.",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fakeStore := fakes.NewFakeStore()
			callID := "call-ws-instr-" + tc.direction
			require.NoError(t, fakeStore.CreateOutboundCall(context.Background(), model.VoiceCall{
				CallID:     callID,
				Direction:  tc.direction,
				FromNumber: "+15551112222",
				ToNumber:   "+15553334444",
				Brief:      model.CallBrief{Task: "Check appointment"},
			}, 5))

			sess := newFakeManagedSession("", nil)
			capFac := &captureFactory{sess: sess}
			tokenMgr := twilio.NewStreamTokenManager(time.Now, nil)
			tok, err := tokenMgr.Issue(callID, 10*time.Second)
			require.NoError(t, err)

			mgr := NewCallSessionManager(
				fakes.StaticConfig{Cfg: &config.Config{NumberInstructionsDir: instrDir}},
				fakeStore,
				nil,
				nil,
				tokenMgr,
				WithSessionFactory(capFac.factory),
			)
			srv := httptest.NewServer(http.HandlerFunc(mgr.HandleMediaWebSocket))
			t.Cleanup(srv.Close)

			wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "?token=" + tok
			conn, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
			if resp != nil && resp.Body != nil {
				t.Cleanup(func() { _ = resp.Body.Close() })
			}
			require.NoError(t, err)
			t.Cleanup(func() { _ = conn.Close() })

			select {
			case <-sess.ran:
			case <-time.After(3 * time.Second):
				require.FailNow(t, "timed out waiting for session.Run")
			}

			gotCfg, ok := capFac.last()
			require.True(t, ok)
			require.Contains(t, gotCfg.SystemPrompt, "NUMBER-SPECIFIC INSTRUCTIONS:\n"+tc.wantText)
		})
	}
}

type streamServeCase struct {
	name          string
	withStore     bool
	storeErr      bool
	direction     string
	briefMode     string
	briefTask     string
	wantGreetSub  string
	wantPromptSub string
	wantLanguage  string
}

func makeServeStore(t *testing.T, tc streamServeCase, callID string) store.Store {
	t.Helper()
	if !tc.withStore {
		return nil
	}
	st := store.Store(testutil.SetUpTestStore(t))
	if tc.storeErr || tc.direction == "" {
		if tc.storeErr {
			return errStore{Store: st}
		}
		return st
	}
	call := model.VoiceCall{
		CallID:     callID,
		Direction:  tc.direction,
		State:      "initiated",
		FromNumber: "+15105550100",
		ToNumber:   "+15105550199",
		Brief: model.CallBrief{
			Mode:     tc.briefMode,
			Task:     tc.briefTask,
			Language: "en-US",
		},
		StartedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}
	ctx := context.Background()
	if tc.direction == "inbound" {
		require.NoError(t, st.CreateInboundCall(ctx, call), "CreateInboundCall")
	} else {
		require.NoError(t, st.CreateOutboundCall(ctx, call, 5), "CreateOutboundCall")
	}
	return st
}

func serveStreamToClose(t *testing.T, mgr *CallSessionManager, tokenMgr *twilio.StreamTokenManager, callID string) {
	t.Helper()
	token, err := tokenMgr.Issue(callID, 30*time.Second)
	require.NoError(t, err, "Issue")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mgr.HandleMediaWebSocket(w, r)
	}))
	t.Cleanup(server.Close)

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + "?token=" + token
	twilioWS, resp, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	require.NoError(t, err, "dial twilio ws")
	defer twilioWS.Close()

	require.NoError(t, twilioWS.SetReadDeadline(time.Now().Add(5*time.Second)), "SetReadDeadline")
	for {
		if _, _, err := twilioWS.ReadMessage(); err != nil {
			break
		}
	}
}

func assertStreamConfig(t *testing.T, fc *captureFactory, callID string, tc streamServeCase) {
	t.Helper()
	gotCfg, ok := fc.last()
	require.True(t, ok, "factory captured no session config")
	require.Equal(t, callID, gotCfg.CallID, "factory CallID")
	require.Equal(t, 1*time.Millisecond, gotCfg.PacerInterval, "factory PacerInterval")
	require.Contains(t, gotCfg.OpeningGreeting, tc.wantGreetSub, "greeting")
	require.Contains(t, gotCfg.SystemPrompt, tc.wantPromptSub, "prompt")
	require.Equal(t, tc.wantLanguage, gotCfg.Language, "language")
}

func TestCallSessionManager_HandleMediaWebSocketServesStream(t *testing.T) {
	t.Parallel()

	tests := []streamServeCase{
		{name: "default greeting without store", wantGreetSub: "Hello, I am calling to help with an inquiry.", wantPromptSub: "Aerial, an assistant making"},
		{name: "store error falls back to defaults", withStore: true, storeErr: true, wantGreetSub: "Hello, I am calling to help", wantPromptSub: "Aerial, an assistant making"},
		{name: "outbound notify uses task greeting", withStore: true, direction: "outbound", briefMode: string(model.ModeNotify), briefTask: "Alert: package delivered", wantGreetSub: "Alert: package delivered", wantPromptSub: "NOTIFY MODE:", wantLanguage: "en-US"},
		{name: "inbound uses receptionist prompt", withStore: true, direction: "inbound", briefTask: "Question about bill", wantGreetSub: "Answer the incoming call with a warm, brief greeting", wantPromptSub: "CALLBACK RECEPTIONIST MODE:", wantLanguage: "en-US"},
		{name: "outbound conversation uses task greeting", withStore: true, direction: "outbound", briefMode: string(model.ModeConversation), briefTask: "Confirm doctor visit", wantGreetSub: "Confirm doctor visit", wantPromptSub: "Confirm doctor visit", wantLanguage: "en-US"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			callID := "call-ws-" + strings.ReplaceAll(strings.ToLower(tc.name), " ", "-")
			st := makeServeStore(t, tc, callID)
			tokenMgr := twilio.NewStreamTokenManager(time.Now, nil)
			fc := &captureFactory{sess: newFakeManagedSession("", nil)}
			mgr := NewCallSessionManager(fakes.StaticConfig{Cfg: &config.Config{}}, st, nil, nil, tokenMgr,
				WithPacerInterval(1*time.Millisecond),
				WithSessionFactory(fc.factory),
			)
			serveStreamToClose(t, mgr, tokenMgr, callID)
			select {
			case <-fc.sess.ran:
			default:
				require.FailNow(t, "session factory was not invoked")
			}
			require.Equal(t, 0, mgr.ActiveCount(), "ActiveCount() after handler return")
			assertStreamConfig(t, fc, callID, tc)
		})
	}
}
