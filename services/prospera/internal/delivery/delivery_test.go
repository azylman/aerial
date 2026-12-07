package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/transcriptwire"
	"github.com/azylman/aerial/services/prospera/internal/config"
	"github.com/azylman/aerial/services/prospera/internal/fakes"
	"github.com/azylman/aerial/services/prospera/internal/model"
	"github.com/azylman/aerial/services/prospera/internal/store"
)

func TestMain(m *testing.M) {
	fakes.InstallTestTracing()
	os.Exit(m.Run())
}

type flushLiveTranscriptTestCase struct {
	name        string
	call        *model.VoiceCall
	callID      string
	nilStore    bool
	storeOpErr  error
	discordResp int
	advanceErr  error
	wantErr     bool
	wantAdvance bool
}

func runFlushLiveTranscriptCase(t *testing.T, tc flushLiveTranscriptTestCase) {
	t.Helper()

	var st store.Store
	var fakeStore *fakes.FakeStore
	if !tc.nilStore {
		fakeStore = fakes.NewFakeStore()
		fakeStore.AdvanceErr = tc.advanceErr
		fakeStore.OpErr = tc.storeOpErr
		if tc.call != nil {
			require.NoError(t, fakeStore.CreateOutboundCall(context.Background(), *tc.call, 5), "CreateOutboundCall")
		}
		st = fakeStore
	}

	srv := fakes.NewStubUpstreamServer(t, fakes.StubUpstreamConfig{
		DiscordStatusCode: tc.discordResp,
	})

	cfg := &config.Config{
		BrainURL:              srv.URL,
		DefaultDiscordChannel: "prospera",
	}

	reporter := NewReporter(fakes.StaticConfig{Cfg: cfg}, st, &fakes.FakeTwilio{}, WithReporterHTTPClient(srv.Client()))
	callID := tc.callID
	if tc.call != nil {
		callID = tc.call.CallID
	}
	err := reporter.FlushLiveTranscript(context.Background(), callID)

	require.Equal(t, tc.wantErr, err != nil, "FlushLiveTranscript() err = %v", err)

	if !tc.wantErr && tc.call != nil && fakeStore != nil {
		updated, err := fakeStore.GetCall(context.Background(), tc.call.CallID)
		require.NoError(t, err, "GetCall")
		advanced := updated.LiveTranscriptCursor > tc.call.LiveTranscriptCursor
		require.Equal(t, tc.wantAdvance, advanced, "cursor advanced")
	}
}

func TestFlushLiveTranscript(t *testing.T) {
	t.Parallel()

	tests := []flushLiveTranscriptTestCase{
		{
			name: "flushes unsent turns",
			call: &model.VoiceCall{
				CallID:               "call-10",
				LiveTranscriptCursor: 0,
				Transcript: []model.TranscriptTurn{
					{Role: "user", Text: "Hello"},
					{Role: "model", Text: "Hi there"},
				},
			},
			discordResp: http.StatusOK,
			wantAdvance: true,
		},
		{
			name: "empty turns with advance error returns error",
			call: &model.VoiceCall{
				CallID:               "call-10-empty-err",
				LiveTranscriptCursor: 0,
				Transcript: []model.TranscriptTurn{
					{Role: "user", Text: "   "},
				},
			},
			discordResp: http.StatusOK,
			advanceErr:  errors.New("advance failed"),
			wantErr:     true,
			wantAdvance: false,
		},
		{
			name: "empty text turns advance without posting",
			call: &model.VoiceCall{
				CallID:               "call-empty-turn",
				LiveTranscriptCursor: 0,
				Transcript: []model.TranscriptTurn{
					{Role: "user", Text: "   "},
				},
			},
			discordResp: http.StatusOK,
			wantAdvance: true,
		},
		{
			name: "posted turns with advance error returns error",
			call: &model.VoiceCall{
				CallID:               "call-10-posted-err",
				LiveTranscriptCursor: 0,
				Transcript: []model.TranscriptTurn{
					{Role: "user", Text: "Hello"},
				},
			},
			discordResp: http.StatusOK,
			advanceErr:  errors.New("advance failed"),
			wantErr:     true,
			wantAdvance: false,
		},
		{
			name: "no new turns",
			call: &model.VoiceCall{
				CallID:               "call-11",
				LiveTranscriptCursor: 2,
				Transcript: []model.TranscriptTurn{
					{Role: "user", Text: "Hello"},
					{Role: "model", Text: "Hi there"},
				},
			},
			discordResp: http.StatusOK,
			wantAdvance: false,
		},
		{
			name: "discord server error",
			call: &model.VoiceCall{
				CallID:               "call-12",
				LiveTranscriptCursor: 0,
				Transcript: []model.TranscriptTurn{
					{Role: "user", Text: "Hello"},
				},
			},
			discordResp: http.StatusInternalServerError,
			wantErr:     true,
			wantAdvance: false,
		},
		{
			name:     "nil store returns error",
			callID:   "call-1",
			nilStore: true,
			wantErr:  true,
		},
		{
			name:    "nonexistent call returns error",
			callID:  "call-nonexistent",
			wantErr: true,
		},
		{
			name:       "store op error returns error",
			callID:     "call-operr",
			storeOpErr: errors.New("db error"),
			wantErr:    true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runFlushLiveTranscriptCase(t, tc)
		})
	}
}

type voicemailRecordingGuardCase struct {
	name          string
	initialStatus string
	nilStore      bool
	missingCall   bool
	transErr      error
	wantErr       bool
	wantStatus    string
}

func TestProcessVoicemailRecording_GuardsAndSkips(t *testing.T) {
	t.Parallel()

	tests := []voicemailRecordingGuardCase{
		{
			name:          "already delivered skipped",
			initialStatus: "delivered",
			wantStatus:    "delivered",
		},
		{
			name:     "nil store returns error",
			nilStore: true,
			wantErr:  true,
		},
		{
			name:        "nonexistent call returns error",
			missingCall: true,
			wantErr:     true,
		},
		{
			name:          "transition to processing error returns error",
			initialStatus: "awaiting_recording",
			transErr:      errors.New("transition failed"),
			wantErr:       true,
			wantStatus:    "awaiting_recording",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runVoicemailRecordingGuardCase(t, tc)
		})
	}
}

func seedVoicemailGuardStore(t *testing.T, tc voicemailRecordingGuardCase, callID string) *fakes.FakeStore {
	t.Helper()
	fakeStore := fakes.NewFakeStore()
	fakeStore.TransErr = tc.transErr
	if tc.missingCall {
		return fakeStore
	}
	initStatus := tc.initialStatus
	if initStatus == "" {
		initStatus = "awaiting_recording"
	}
	call := model.VoiceCall{
		CallID:       callID,
		FromNumber:   "+15105550199",
		ToNumber:     "+15105550100",
		ReportStatus: initStatus,
	}
	require.NoError(t, fakeStore.CreateInboundCall(context.Background(), call), "CreateInboundCall")
	return fakeStore
}

func runVoicemailRecordingGuardCase(t *testing.T, tc voicemailRecordingGuardCase) {
	t.Helper()

	callID := "call-vm-guard"
	if tc.missingCall {
		callID = "call-nonexistent"
	}

	var st store.Store
	var fakeStore *fakes.FakeStore
	if !tc.nilStore {
		fakeStore = seedVoicemailGuardStore(t, tc, callID)
		st = fakeStore
	}

	cfg := &config.Config{
		BrainURL:              "http://brain.local",
		WhisperURL:            "http://voice.local",
		GeminiAPIKey:          "test-key",
		GeminiFallbackModel:   "gemini-3.5-flash-lite",
		DefaultDiscordChannel: "prospera",
	}

	reporter := NewReporter(fakes.StaticConfig{Cfg: cfg}, st, &fakes.FakeTwilio{})
	err := reporter.ProcessVoicemailRecording(context.Background(), callID, "https://api.twilio.com/recording.wav")

	require.Equal(t, tc.wantErr, err != nil, "ProcessVoicemailRecording() err = %v", err)

	if fakeStore != nil && !tc.missingCall && tc.wantStatus != "" {
		updated, err := fakeStore.GetCall(context.Background(), callID)
		require.NoError(t, err, "GetCall")
		require.Equal(t, tc.wantStatus, updated.ReportStatus, "final ReportStatus")
	}
}

type voicemailRecordingTestCase struct {
	name                  string
	initialStatus         string
	emptyAudioContentType bool
	whisperCode           int
	whisperResp           string
	geminiCode            int
	geminiResp            string
	downloadErr           error
	discordCode           int
	vmRecErr              error
	failTransitions       []string
	wantErrSub            string
	wantStatus            string
}

func TestProcessVoicemailRecording(t *testing.T) {
	t.Parallel()

	tests := []voicemailRecordingTestCase{
		{
			name:          "whisper success",
			initialStatus: "awaiting_recording",
			whisperCode:   http.StatusOK,
			whisperResp:   `{"text":"Please call back tomorrow morning."}`,
			wantStatus:    "delivered",
		},
		{
			name:          "whisper fails gemini fallback succeeds",
			initialStatus: "awaiting_recording",
			whisperCode:   http.StatusInternalServerError,
			geminiCode:    http.StatusOK,
			geminiResp:    `{"candidates":[{"content":{"parts":[{"text":"Fallback transcribed text."}]}}]}`,
			wantStatus:    "delivered",
		},
		{
			name:          "recording error still transcribes and delivers",
			initialStatus: "awaiting_recording",
			whisperCode:   http.StatusOK,
			whisperResp:   `{"text":"Please call back tomorrow morning."}`,
			vmRecErr:      errors.New("recording unavailable"),
			wantStatus:    "delivered",
		},
		{
			name:            "download error with failed-transition error",
			initialStatus:   "awaiting_recording",
			downloadErr:     errors.New("download timeout"),
			failTransitions: []string{"failed"},
			wantErrSub:      "download recording",
			wantStatus:      "processing",
		},
		{
			name:            "delivered transition error keeps processing",
			initialStatus:   "awaiting_recording",
			whisperCode:     http.StatusOK,
			whisperResp:     `{"text":"Please call back tomorrow morning."}`,
			failTransitions: []string{"delivered"},
			wantStatus:      "processing",
		},
		{
			name:            "discord failure with failed-transition error",
			initialStatus:   "awaiting_recording",
			whisperCode:     http.StatusOK,
			whisperResp:     `{"text":"Please call back tomorrow morning."}`,
			discordCode:     http.StatusInternalServerError,
			failTransitions: []string{"failed"},
			wantErrSub:      "discord returned status",
			wantStatus:      "processing",
		},
		{
			name:          "retry after failed status succeeds",
			initialStatus: "failed",
			whisperCode:   http.StatusOK,
			whisperResp:   `{"text":"Retry succeeded."}`,
			wantStatus:    "delivered",
		},
		{
			name:                  "whisper and gemini fail fallback to unavailable message",
			initialStatus:         "awaiting_recording",
			emptyAudioContentType: true,
			whisperCode:           http.StatusInternalServerError,
			geminiCode:            http.StatusInternalServerError,
			wantStatus:            "delivered",
		},
		{
			name:          "download error returns error",
			initialStatus: "awaiting_recording",
			downloadErr:   errors.New("download timeout"),
			wantErrSub:    "download timeout",
			wantStatus:    "failed",
		},
		{
			name:          "discord delivery error returns error",
			initialStatus: "awaiting_recording",
			whisperCode:   http.StatusOK,
			whisperResp:   `{"text":"Please call back."}`,
			discordCode:   http.StatusInternalServerError,
			wantErrSub:    "discord returned status",
			wantStatus:    "failed",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runProcessVoicemailRecordingCase(t, tc)
		})
	}
}

func seedVoicemailStore(t *testing.T, tc voicemailRecordingTestCase, callID string) *fakes.FakeStore {
	t.Helper()
	fakeStore := fakes.NewFakeStore()
	fakeStore.VMRecErr = tc.vmRecErr
	fakes.SeedFailTransitions(fakeStore, tc.failTransitions)
	initStatus := tc.initialStatus
	if initStatus == "" {
		initStatus = "awaiting_recording"
	}
	call := model.VoiceCall{
		CallID:       callID,
		FromNumber:   "+15105550199",
		ToNumber:     "+15105550100",
		ReportStatus: initStatus,
	}
	require.NoError(t, fakeStore.CreateInboundCall(context.Background(), call), "CreateInboundCall")
	return fakeStore
}

func runProcessVoicemailRecordingCase(t *testing.T, tc voicemailRecordingTestCase) {
	t.Helper()

	callID := "call-vm-1"
	fakeStore := seedVoicemailStore(t, tc, callID)

	discordCode := tc.discordCode
	if discordCode == 0 {
		discordCode = http.StatusOK
	}
	srv := fakes.NewStubUpstreamServer(t, fakes.StubUpstreamConfig{
		WhisperStatusCode:   tc.whisperCode,
		WhisperResponseBody: tc.whisperResp,
		GeminiStatusCode:    tc.geminiCode,
		GeminiResponseBody:  tc.geminiResp,
		DiscordStatusCode:   discordCode,
	})

	cfg := &config.Config{
		BrainURL:              srv.URL,
		WhisperURL:            srv.URL,
		GeminiAPIKey:          "test-key",
		GeminiFallbackModel:   "gemini-3.5-flash-lite",
		DefaultDiscordChannel: "prospera",
	}

	contentType := "audio/wav"
	if tc.emptyAudioContentType {
		contentType = ""
	}
	twilioMock := &fakes.FakeTwilio{
		AudioData:   []byte("fake-wav-audio-content"),
		ContentType: contentType,
		DownloadErr: tc.downloadErr,
	}

	reporter := NewReporter(fakes.StaticConfig{Cfg: cfg}, fakeStore, twilioMock, WithReporterHTTPClient(srv.Client()), WithReporterGeminiBaseURL(srv.URL))
	err := reporter.ProcessVoicemailRecording(context.Background(), callID, "https://api.twilio.com/recording.wav")

	if tc.wantErrSub != "" {
		require.ErrorContains(t, err, tc.wantErrSub, "ProcessVoicemailRecording()")
	} else {
		require.NoError(t, err, "ProcessVoicemailRecording()")
	}

	if tc.wantStatus != "" {
		updated, err := fakeStore.GetCall(context.Background(), callID)
		require.NoError(t, err, "GetCall")
		require.Equal(t, tc.wantStatus, updated.ReportStatus, "final ReportStatus")
	}
}

type deliverInboundSMSTestCase struct {
	name          string
	msg           model.VoiceMessage
	discordCode   int
	markErr       error
	emptyBrainURL bool
	wantErr       bool
}

func assertInboundSMSDelivered(t *testing.T, tc deliverInboundSMSTestCase, fakeStore *fakes.FakeStore, recorded []fakes.RecordedRequest) {
	t.Helper()
	if assert.Len(t, recorded, 1, "discord payload") {
		assert.Contains(t, string(recorded[0].Body), tc.msg.Body, "discord payload missing sms body")
	}
	if tc.markErr != nil {
		return
	}
	msgs, err := fakeStore.ListVoiceMessages(context.Background(), 10)
	require.NoError(t, err, "ListVoiceMessages")
	if len(msgs) > 0 {
		require.True(t, msgs[0].DiscordDelivered, "expected message to be marked delivered")
	}
}

func runDeliverInboundSMSCase(t *testing.T, tc deliverInboundSMSTestCase) {
	t.Helper()

	fakeStore := fakes.NewFakeStore()
	fakeStore.MarkErr = tc.markErr
	_, err := fakeStore.SaveVoiceMessage(context.Background(), tc.msg)
	require.NoError(t, err, "SaveVoiceMessage")

	var recorded []fakes.RecordedRequest
	srv := fakes.NewStubUpstreamServer(t, fakes.StubUpstreamConfig{
		DiscordStatusCode: tc.discordCode,
		RecordedRequests:  &recorded,
	})

	brainURL := srv.URL
	if tc.emptyBrainURL {
		brainURL = ""
	}
	cfg := &config.Config{
		BrainURL:              brainURL,
		DefaultDiscordChannel: "prospera",
	}

	reporter := NewReporter(fakes.StaticConfig{Cfg: cfg}, fakeStore, &fakes.FakeTwilio{}, WithReporterHTTPClient(srv.Client()))
	err = reporter.DeliverInboundSMS(context.Background(), tc.msg)

	require.Equal(t, tc.wantErr, err != nil, "DeliverInboundSMS() err = %v", err)

	if !tc.wantErr && !tc.emptyBrainURL {
		assertInboundSMSDelivered(t, tc, fakeStore, recorded)
	}
}

func TestDeliverSMSFailureAlert(t *testing.T) {
	t.Parallel()

	longBody := strings.Repeat("a", 200)
	tests := []struct {
		name           string
		msg            model.VoiceMessage
		relatedCall    *model.VoiceCall
		discordCode    int
		wantErr        bool
		wantChannel    string
		wantThread     string
		wantSubstrings []string
	}{
		{
			name: "default channel with error code, message, and truncated body",
			msg: model.VoiceMessage{
				MessageSID:     "SM-fail-1",
				FromNumber:     "+15105550100",
				ToNumber:       "+15105550199",
				DeliveryStatus: "undelivered",
				ErrorCode:      "30034",
				ErrorMessage:   "Message from an Unregistered Number",
				Body:           longBody,
			},
			discordCode: http.StatusOK,
			wantChannel: "chan-default",
			wantSubstrings: []string{
				"+15105550199",
				"+15105550100",
				"undelivered",
				"30034",
				"Message from an Unregistered Number",
				strings.Repeat("a", 160) + "...",
			},
		},
		{
			name: "related call inherits discord channel and thread",
			msg: model.VoiceMessage{
				MessageSID:     "SM-fail-2",
				FromNumber:     "+15105550100",
				ToNumber:       "+15105550188",
				RelatedCallID:  "call-rel-1",
				DeliveryStatus: "failed",
				ErrorCode:      "30008",
				Body:           "Short body",
			},
			relatedCall: &model.VoiceCall{
				CallID:           "call-rel-1",
				DiscordChannelID: "chan-custom",
				DiscordThreadID:  "thread-custom",
			},
			discordCode: http.StatusOK,
			wantChannel: "chan-custom",
			wantThread:  "thread-custom",
			wantSubstrings: []string{
				"+15105550188",
				"failed",
				"30008",
				"Short body",
			},
		},
		{
			name: "discord error returns error",
			msg: model.VoiceMessage{
				MessageSID:     "SM-fail-3",
				FromNumber:     "+15105550100",
				ToNumber:       "+15105550177",
				DeliveryStatus: "undelivered",
			},
			discordCode: http.StatusInternalServerError,
			wantErr:     true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fakeStore := fakes.NewFakeStore()
			if tc.relatedCall != nil {
				require.NoError(t, fakeStore.CreateOutboundCall(context.Background(), *tc.relatedCall, 5))
			}

			var recorded []fakes.RecordedRequest
			srv := fakes.NewStubUpstreamServer(t, fakes.StubUpstreamConfig{
				DiscordStatusCode: tc.discordCode,
				RecordedRequests:  &recorded,
			})
			cfg := &config.Config{
				BrainURL:              srv.URL,
				DefaultDiscordChannel: "chan-default",
			}

			reporter := NewReporter(fakes.StaticConfig{Cfg: cfg}, fakeStore, &fakes.FakeTwilio{}, WithReporterHTTPClient(srv.Client()))
			err := reporter.DeliverSMSFailureAlert(context.Background(), tc.msg)
			require.Equal(t, tc.wantErr, err != nil, "DeliverSMSFailureAlert() err = %v", err)
			if tc.wantErr {
				return
			}

			require.Len(t, recorded, 1, "expected 1 discord request")
			body := string(recorded[0].Body)
			assert.Contains(t, body, tc.wantChannel)
			if tc.wantThread != "" {
				assert.Contains(t, body, tc.wantThread)
			}
			for _, sub := range tc.wantSubstrings {
				assert.Contains(t, body, sub)
			}
		})
	}
}

func TestDeliverInboundSMS(t *testing.T) {
	t.Parallel()

	tests := []deliverInboundSMSTestCase{
		{
			name: "deliver text and media sms",
			msg: model.VoiceMessage{
				MessageSID: "SM999",
				FromNumber: "+15105550199",
				ToNumber:   "+15105550100",
				Body:       "Here is the confirmation picture",
				MediaURLs:  []string{"https://media.twilio.com/pic1.jpg"},
			},
			discordCode: http.StatusOK,
			wantErr:     false,
		},
		{
			name: "discord error returns err",
			msg: model.VoiceMessage{
				MessageSID: "SM1000",
				FromNumber: "+15105550199",
				ToNumber:   "+15105550100",
				Body:       "Hello",
			},
			discordCode: http.StatusInternalServerError,
			wantErr:     true,
		},
		{
			name: "mark delivered error still succeeds",
			msg: model.VoiceMessage{
				MessageSID: "SM1001",
				FromNumber: "+15105550199",
				ToNumber:   "+15105550100",
				Body:       "Hello",
			},
			discordCode: http.StatusOK,
			markErr:     errors.New("mark failed"),
			wantErr:     false,
		},
		{
			name: "empty brain url returns err",
			msg: model.VoiceMessage{
				MessageSID: "SM1",
				Body:       "test",
			},
			emptyBrainURL: true,
			wantErr:       true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runDeliverInboundSMSCase(t, tc)
		})
	}
}

func TestDeliverInboundSMS_AllowlistedRoutesToProsperaSMS(t *testing.T) {
	t.Parallel()

	var discordCalls int
	var restateCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/ProsperaSMS/"):
			restateCalls++
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"invocationId":"inv-allow-1","status":"Accepted"}`))
		case r.URL.Path == "/discord/message":
			discordCalls++
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	fakeStore := fakes.NewFakeStore()
	cfg := &config.Config{
		BrainURL:              srv.URL,
		RestateIngressURL:     srv.URL,
		DefaultDiscordChannel: "prospera",
		TwilioFromNumber:      "+15105550100",
		SMSReplyAllowlist:     []string{"+15105550199"},
	}
	reporter := NewReporter(fakes.StaticConfig{Cfg: cfg}, fakeStore, &fakes.FakeTwilio{}, WithReporterHTTPClient(srv.Client()))
	err := reporter.DeliverInboundSMS(context.Background(), model.VoiceMessage{
		MessageSID: "SM-allow-1",
		FromNumber: "+15105550199",
		ToNumber:   "+15105550100",
		Body:       "Check garage door",
	})
	require.NoError(t, err)
	assert.Equal(t, 1, restateCalls)
	assert.Equal(t, 0, discordCalls)
}

type transcriptionBranchTestCase struct {
	name       string
	backend    string
	code       int
	body       string
	whisperURL string
	failClient bool
	wantErr    bool
	wantResult string
}

func TestTranscribeAndSummarize(t *testing.T) {
	t.Parallel()
	tests := []transcriptionBranchTestCase{
		{name: "summary http 500", backend: "gemini_summary", code: http.StatusInternalServerError, body: `server error`, wantErr: true},
		{name: "summary bad json", backend: "gemini_summary", code: http.StatusOK, body: `{invalid json`, wantErr: true},
		{name: "summary empty candidates", backend: "gemini_summary", code: http.StatusOK, body: `{"candidates":[]}`, wantErr: true},
		{name: "summary success", backend: "gemini_summary", code: http.StatusOK, body: `{"candidates":[{"content":{"parts":[{"text":"summary text"}]}}]}`, wantResult: "summary text"},
		{name: "summary transport error", backend: "gemini_summary", code: http.StatusOK, failClient: true, wantErr: true},
		{name: "whisper http 500", backend: "whisper", code: http.StatusInternalServerError, body: `server error`, wantErr: true},
		{name: "whisper bad json", backend: "whisper", code: http.StatusOK, body: `{bad json`, wantErr: true},
		{name: "whisper success", backend: "whisper", code: http.StatusOK, body: `{"text":"hello from whisper"}`, wantResult: "hello from whisper"},
		{name: "whisper request creation error", backend: "whisper", code: http.StatusOK, whisperURL: ":\x7f", wantErr: true},
		{name: "flash http 500", backend: "flash", code: http.StatusInternalServerError, body: `server error`, wantErr: true},
		{name: "flash bad json", backend: "flash", code: http.StatusOK, body: `{bad json`, wantErr: true},
		{name: "flash empty candidates", backend: "flash", code: http.StatusOK, body: `{"candidates":[]}`, wantErr: true},
		{name: "flash success", backend: "flash", code: http.StatusOK, body: `{"candidates":[{"content":{"parts":[{"text":"flash text"}]}}]}`, wantResult: "flash text"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runTranscriptionBranchCase(t, tc)
		})
	}
}

func runTranscriptionBranchCase(t *testing.T, tc transcriptionBranchTestCase) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(tc.code)
		_, _ = w.Write([]byte(tc.body))
	}))
	t.Cleanup(srv.Close)

	geminiBaseURL := srv.URL
	whisperURL := srv.URL
	if tc.whisperURL != "" {
		whisperURL = tc.whisperURL
	}
	httpClient := srv.Client()
	if tc.failClient {
		httpClient = &http.Client{
			Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
				return nil, errors.New("network drop")
			}),
		}
	}
	cfg := &config.Config{
		GeminiAPIKey:        "test-key",
		GeminiFallbackModel: "gemini-3.5-flash-lite",
		WhisperURL:          whisperURL,
	}
	rep := NewReporter(fakes.StaticConfig{Cfg: cfg}, nil, &fakes.FakeTwilio{}, WithReporterHTTPClient(httpClient), WithReporterGeminiBaseURL(geminiBaseURL))

	var res string
	var err error
	switch tc.backend {
	case "gemini_summary":
		res, err = rep.generateGeminiSummary(context.Background(), rep.cfgSrc.Current(), "test prompt")
	case "whisper":
		res, err = rep.transcribeViaWhisper(context.Background(), rep.cfgSrc.Current(), []byte("audio"))
	case "flash":
		res, err = rep.transcribeViaGeminiFlash(context.Background(), rep.cfgSrc.Current(), []byte("audio"), "audio/wav")
	}

	if tc.wantErr {
		require.Error(t, err, tc.name)
		return
	}
	require.NoError(t, err, tc.name)
	require.Equal(t, tc.wantResult, res, tc.name)
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestDelivery_WebhookAndStoreErrorPropagation(t *testing.T) {
	t.Parallel()

	// 1. postDiscordMessage client error
	failingClient := &http.Client{
		Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
			return nil, errors.New("network drop")
		}),
	}
	rBadURL := NewReporter(fakes.StaticConfig{Cfg: &config.Config{BrainURL: ":\x7f"}}, nil, nil)
	require.Error(t, rBadURL.postDiscordMessage(context.Background(), rBadURL.cfgSrc.Current(), "c1", "", "msg", nil), "expected postDiscordMessage request creation error")
	rFail := NewReporter(fakes.StaticConfig{Cfg: &config.Config{BrainURL: "http://brain.local"}}, nil, nil, WithReporterHTTPClient(failingClient))
	require.Error(t, rFail.postDiscordMessage(context.Background(), rFail.cfgSrc.Current(), "c1", "", "msg", nil), "expected postDiscordMessage network error")

	// 2. FlushLiveTranscript speaker roles and store error
	storeErr := fakes.NewFakeStore()
	storeErr.OpErr = errors.New("db error")
	rStoreErr := NewReporter(fakes.StaticConfig{Cfg: &config.Config{BrainURL: "http://brain.local"}}, storeErr, nil)
	require.Error(t, rStoreErr.FlushLiveTranscript(context.Background(), "c1"), "expected get call error")
	require.Error(t, rStoreErr.ProcessVoicemailRecording(context.Background(), "c1", "http://rec"), "expected get call error")

	// 3. FlushLiveTranscript speaker roles ("system", "caller", "prospera")
	storeRoles := fakes.NewFakeStore()
	require.NoError(t, storeRoles.CreateOutboundCall(context.Background(), model.VoiceCall{
		CallID: "call-roles",
		Transcript: []model.TranscriptTurn{
			{Role: "system", Text: "system turn"},
			{Role: "caller", Text: "caller turn"},
			{Role: "prospera", Text: "agent turn"},
		},
	}, 5), "CreateOutboundCall")
	rRoles := NewReporter(fakes.StaticConfig{Cfg: &config.Config{
		BrainURL:              "http://brain.local",
		DefaultDiscordChannel: "prospera",
	}}, storeRoles, nil, WithReporterHTTPClient(&http.Client{
		Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader("ok")),
			}, nil
		}),
	}))
	require.NoError(t, rRoles.FlushLiveTranscript(context.Background(), "call-roles"), "flush roles")

	// 4. generateGeminiSummary nil config and empty key
	rNilCfg := NewReporter(fakes.StaticConfig{Cfg: nil}, nil, nil)
	_, err := rNilCfg.generateGeminiSummary(context.Background(), rNilCfg.cfgSrc.Current(), "p")
	require.Error(t, err, "expected error on nil cfg")
	rEmptyKey := NewReporter(fakes.StaticConfig{Cfg: &config.Config{GeminiAPIKey: ""}}, nil, nil)
	_, err = rEmptyKey.generateGeminiSummary(context.Background(), rEmptyKey.cfgSrc.Current(), "p")
	require.Error(t, err, "expected error on empty key")
	_, err = rEmptyKey.transcribeAudio(context.Background(), rEmptyKey.cfgSrc.Current(), []byte("a"), "audio/wav")
	require.Error(t, err, "expected error when no backends configured")

	// 5. DeliverInboundSMS mark delivered error
	storeSMS := fakes.NewFakeStore()
	storeSMS.OpErr = errors.New("mark err")
	rSMS := NewReporter(fakes.StaticConfig{Cfg: &config.Config{
		BrainURL: "http://brain.local",
	}}, storeSMS, nil, WithReporterHTTPClient(&http.Client{
		Transport: roundTripperFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader("ok")),
			}, nil
		}),
	}))
	require.NoError(t, rSMS.DeliverInboundSMS(context.Background(), model.VoiceMessage{MessageSID: "SM1", Body: "hello"}), "deliver sms")

	// 6. transcribeViaWhisper and transcribeViaGeminiFlash transport error
	rFailTransport := NewReporter(fakes.StaticConfig{Cfg: &config.Config{
		WhisperURL:   "http://whisper.local",
		GeminiAPIKey: "key-123",
	}}, nil, nil, WithReporterHTTPClient(failingClient))
	_, err = rFailTransport.transcribeViaWhisper(context.Background(), rFailTransport.cfgSrc.Current(), []byte("audio"))
	require.Error(t, err, "expected whisper transport error")
	_, err = rFailTransport.transcribeViaGeminiFlash(context.Background(), rFailTransport.cfgSrc.Current(), []byte("audio"), "audio/wav")
	require.Error(t, err, "expected flash transport error")
}

func TestResolveDiscordChannel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		cfg       *config.Config
		channelID string
		want      string
	}{
		{name: "configured default", cfg: &config.Config{DefaultDiscordChannel: "custom-chan"}, want: "custom-chan"},
		{name: "explicit channel wins", cfg: &config.Config{DefaultDiscordChannel: "custom-chan"}, channelID: "specific-chan", want: "specific-chan"},
		{name: "nil config falls back", cfg: nil, want: "prospera"},
		{name: "empty default falls back", cfg: &config.Config{}, want: "prospera"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, ResolveDiscordChannel(tc.cfg, tc.channelID), "ResolveDiscordChannel()")
		})
	}
}

func TestNewReporter_TraceHeaders(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		withParent bool
	}{
		{name: "eri call continues the caller trace; third parties get no headers", withParent: true},
		{name: "eri call roots a trace without a caller; third parties get no headers"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var mu sync.Mutex
			got := map[string]string{}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				if got[r.URL.Path] == "" { // keep any leaked header across repeat calls to one path
					got[r.URL.Path] = r.Header.Get("Traceparent")
				}
				mu.Unlock()
				_, _ = w.Write([]byte(`{"text":"ok","candidates":[{"content":{"parts":[{"text":"ok"}]}}]}`))
			}))
			t.Cleanup(srv.Close)
			cfg := &config.Config{BrainURL: srv.URL, GeminiAPIKey: "k", WhisperURL: srv.URL, GeminiFallbackModel: "gemini-test"}
			r := NewReporter(fakes.StaticConfig{Cfg: cfg}, fakes.NewFakeStore(), nil, WithReporterGeminiBaseURL(srv.URL))
			ctx, parentTraceID := fakes.TraceCaller(tc.withParent)

			require.NoError(t, r.postDiscordMessage(ctx, cfg, "chan", "", "hi", nil), "postDiscordMessage")
			_, err := r.generateGeminiSummary(ctx, cfg, "summarize")
			require.NoError(t, err, "generateGeminiSummary")
			_, err = r.transcribeViaWhisper(ctx, cfg, []byte("wav"))
			require.NoError(t, err, "transcribeViaWhisper")
			_, err = r.transcribeViaGeminiFlash(ctx, cfg, []byte("wav"), "audio/wav")
			require.NoError(t, err, "transcribeViaGeminiFlash")

			mu.Lock()
			defer mu.Unlock()
			eriTrace := fakes.HeaderTraceID(http.Header{"Traceparent": {got["/discord/message"]}})
			assert.NotEmpty(t, eriTrace, "eri traceparent")
			assert.Equal(t, tc.withParent, eriTrace == parentTraceID, "eri traceparent %q, caller trace %q, want continues", got["/discord/message"], parentTraceID)
			for _, path := range []string{"/v1beta/models/gemini-test:generateContent", "/v1/audio/transcriptions"} {
				v, ok := got[path]
				assert.True(t, ok, "%s not reached", path)
				assert.Empty(t, v, "%s traceparent", path)
			}
		})
	}
}

func TestResolveRESTModel(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		cfg  *config.Config
		want string
	}{
		{name: "nil config falls back to default", cfg: nil, want: "gemini-3.5-flash-lite"},
		{name: "empty model falls back to default", cfg: &config.Config{}, want: "gemini-3.5-flash-lite"},
		{name: "live model falls back to default", cfg: &config.Config{GeminiFallbackModel: "gemini-live-2.5-flash"}, want: "gemini-3.5-flash-lite"},
		{name: "explicit non-live model is preserved", cfg: &config.Config{GeminiFallbackModel: "gemini-3.5-flash-lite"}, want: "gemini-3.5-flash-lite"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, resolveRESTModel(tc.cfg), "resolveRESTModel()")
		})
	}
}

type recordingBus struct {
	mu     sync.Mutex
	calls  []publishedRecord
	pubErr error
}

type publishedRecord struct {
	subject string
	msgID   string
	batch   transcriptwire.TranscriptStepBatch
}

func (b *recordingBus) Publish(_ context.Context, subject, msgID string, data any) error {
	if b.pubErr != nil {
		return b.pubErr
	}
	batch, ok := data.(transcriptwire.TranscriptStepBatch)
	if !ok {
		return errors.New("unexpected payload type")
	}
	b.mu.Lock()
	b.calls = append(b.calls, publishedRecord{subject: subject, msgID: msgID, batch: batch})
	b.mu.Unlock()
	return nil
}

func (*recordingBus) Subscribe(context.Context, string, string, pubsub.Handler) (pubsub.Subscription, error) {
	return nil, nil
}

func (*recordingBus) ConsumeQueue(context.Context, string, string, pubsub.Handler) (pubsub.Subscription, error) {
	return nil, nil
}

func (*recordingBus) EnsureCoreStreams(context.Context) error { return nil }
func (*recordingBus) Close() error                            { return nil }

func TestFormatTranscriptTurns_SkipsInternalRoles(t *testing.T) {
	t.Parallel()

	turns := []model.TranscriptTurn{
		{Role: "user", Text: "Hello"},
		{Role: model.RoleThought, Thinking: "Internal reasoning"},
		{Role: model.RoleToolCall, ToolCallID: "tc-1", ToolName: "consult_memory", ToolArgs: json.RawMessage(`{"query":"hours"}`)},
		{Role: model.RoleToolResult, ToolCallID: "tc-1", ToolName: "consult_memory", Text: "Open 9-5"},
		{Role: "assistant", Text: "We are open 9 to 5."},
		{Role: "system", Text: "Call connected"},
	}

	got := formatTranscriptTurns(turns)
	want := "**Caller**: Hello\n**Prospera**: We are open 9 to 5.\n**System**: Call connected"
	require.Equal(t, want, got, "formatTranscriptTurns()")
}

func TestBuildTranscriptSteps(t *testing.T) {
	t.Parallel()

	ts := time.Date(2026, 12, 2, 18, 0, 0, 0, time.UTC)
	call := &model.VoiceCall{
		CallID: "call-steps-1",
		Transcript: []model.TranscriptTurn{
			{Role: "user", Text: "Hi", Timestamp: ts},
			{Role: model.RoleThought, Thinking: "Plan next step", Timestamp: ts},
			{Role: model.RoleToolCall, ToolCallID: "tc-1", ToolName: "consult_calendar", ToolArgs: json.RawMessage(`{"query":"fri"}`), Timestamp: ts},
			{Role: model.RoleToolResult, ToolCallID: "tc-1", ToolName: "consult_calendar", Text: "Free at 2pm", Timestamp: ts},
			{Role: model.RoleToolResult, ToolCallID: "tc-2", ToolName: "consult_memory", ToolError: "timeout", Timestamp: ts},
			{Role: "assistant", Text: "Friday at 2pm works.", Timestamp: ts},
			{Role: "system", Text: "Ended", Timestamp: ts},
		},
	}

	steps := BuildTranscriptSteps(call)
	want := []transcriptwire.TranscriptStep{
		{StepIndex: 1, Source: "USER_EXPLICIT", Type: "USER_INPUT", Status: "DONE", CreatedAt: ts.Format(time.RFC3339Nano), Content: "Hi"},
		{StepIndex: 2, Source: "MODEL", Type: "PLANNER_RESPONSE", Status: "DONE", CreatedAt: ts.Format(time.RFC3339Nano), Content: "Plan next step", Thinking: "Plan next step"},
		{StepIndex: 3, Source: "MODEL", Type: "PLANNER_RESPONSE", Status: "DONE", CreatedAt: ts.Format(time.RFC3339Nano), Content: `{"query":"fri"}`, ToolName: "consult_calendar", ToolCalls: []transcriptwire.TranscriptToolCall{{Name: "consult_calendar", Args: json.RawMessage(`{"query":"fri"}`), ID: "tc-1"}}},
		{StepIndex: 4, Source: "SYSTEM", Type: "TOOL_RESPONSE", Status: "DONE", CreatedAt: ts.Format(time.RFC3339Nano), ToolName: "consult_calendar", Content: "Free at 2pm"},
		{StepIndex: 5, Source: "SYSTEM", Type: "TOOL_RESPONSE", Status: "ERROR", CreatedAt: ts.Format(time.RFC3339Nano), ToolName: "consult_memory", Content: "timeout"},
		{StepIndex: 6, Source: "MODEL", Type: "PLANNER_RESPONSE", Status: "DONE", CreatedAt: ts.Format(time.RFC3339Nano), Content: "Friday at 2pm works."},
		{StepIndex: 7, Source: "SYSTEM", Type: "SYSTEM", Status: "DONE", CreatedAt: ts.Format(time.RFC3339Nano), Content: "Ended"},
	}

	gotJSON, err := json.Marshal(steps)
	require.NoError(t, err, "marshal steps")
	wantJSON, err := json.Marshal(want)
	require.NoError(t, err, "marshal")
	require.Equal(t, wantJSON, gotJSON, "BuildTranscriptSteps()")
	require.Nil(t, BuildTranscriptSteps(nil), "BuildTranscriptSteps(nil)")
}

func TestReporter_PublishCallTranscript(t *testing.T) {
	t.Parallel()

	ended := time.Date(2026, 12, 2, 18, 5, 0, 0, time.UTC)
	call := &model.VoiceCall{
		CallID:          "call-export-1",
		Direction:       "outbound",
		DiscordThreadID: "thread-42",
		Brief:           model.CallBrief{Task: "Confirm reservation"},
		OwnerInstructions: []model.OwnerInstruction{
			{Instruction: "Ask for patio seating"},
		},
		Transcript: []model.TranscriptTurn{
			{Role: "user", Text: "Hello", Timestamp: ended},
			{Role: "assistant", Text: "Hi, confirming our reservation.", Timestamp: ended},
		},
		EndedAt: &ended,
	}

	t.Run("nil bus is no-op", func(t *testing.T) {
		t.Parallel()
		r := NewReporter(fakes.StaticConfig{Cfg: &config.Config{}}, nil, &fakes.FakeTwilio{})
		require.NoError(t, r.PublishCallTranscript(context.Background(), call), "PublishCallTranscript()")
	})

	t.Run("publishes batch with expected metadata and subject", func(t *testing.T) {
		t.Parallel()
		bus := &recordingBus{}
		r := NewReporter(fakes.StaticConfig{Cfg: &config.Config{}}, nil, &fakes.FakeTwilio{}, WithReporterEventBus(bus))
		require.NoError(t, r.PublishCallTranscript(context.Background(), call), "PublishCallTranscript()")
		require.Len(t, bus.calls, 1)
		rec := bus.calls[0]
		wantSubject := pubsub.SubjectTranscriptsStepsForAgent("aerial", call.CallID)
		require.Equal(t, wantSubject, rec.subject, "subject")
		require.Equal(t, transcriptwire.MsgID(rec.batch), rec.msgID, "msgID")
		require.Equal(t, "aerial", rec.batch.Agent, "batch Agent")
		require.Equal(t, "aerial", rec.batch.Stack, "batch Stack")
		require.Equal(t, "prospera", rec.batch.Engine, "batch Engine")
		require.Equal(t, "prospera", rec.batch.Source, "batch Source")
		require.Equal(t, call.CallID, rec.batch.SessionID, "batch SessionID")
		require.Equal(t, "thread-42", rec.batch.ThreadID, "batch ThreadID")
		require.True(t, rec.batch.Reset, "batch Reset")
		require.True(t, rec.batch.Final, "batch Final")
		require.True(t, rec.batch.FileMtime.Equal(ended), "FileMtime = %v, want %v", rec.batch.FileMtime, ended)
		require.Contains(t, rec.batch.Step0Prompt, "Confirm reservation", "Step0Prompt missing brief")
		require.Contains(t, rec.batch.Step0Prompt, "Ask for patio seating", "Step0Prompt missing owner instruction")
		require.Len(t, rec.batch.Steps, 2)
	})

	t.Run("propagates publish error", func(t *testing.T) {
		t.Parallel()
		bus := &recordingBus{pubErr: errors.New("nats down")}
		r := NewReporter(fakes.StaticConfig{Cfg: &config.Config{}}, nil, &fakes.FakeTwilio{})
		r.SetEventBus(bus)
		require.Error(t, r.PublishCallTranscript(context.Background(), call), "PublishCallTranscript() err = nil, want error")
	})
}

func TestReporter_PublishCallTranscript_Fallbacks(t *testing.T) {
	t.Parallel()

	updated := time.Date(2026, 12, 2, 19, 0, 0, 0, time.UTC)
	inboundCall := &model.VoiceCall{
		CallID:    "call-export-inbound",
		Direction: "inbound",
		UpdatedAt: updated,
		Brief:     model.CallBrief{Mode: "notify", Task: "Answer callback"},
		Transcript: []model.TranscriptTurn{
			{Role: model.RoleThought, Text: "Fallback thought text"},
		},
	}
	bus := &recordingBus{}
	r := NewReporter(fakes.StaticConfig{Cfg: &config.Config{}}, nil, &fakes.FakeTwilio{}, WithReporterEventBus(bus))
	require.NoError(t, r.PublishCallTranscript(context.Background(), inboundCall), "PublishCallTranscript()")
	require.Len(t, bus.calls, 1, "inbound batches")
	require.True(t, bus.calls[0].batch.FileMtime.Equal(updated), "inbound batch FileMtime = %v, want %v", bus.calls[0].batch.FileMtime, updated)
	require.Equal(t, "Fallback thought text", bus.calls[0].batch.Steps[0].Thinking, "Thinking")
}

func TestReporter_PublishCallTranscript_NumberInstructions(t *testing.T) {
	t.Parallel()

	instrDir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(instrDir, "+15551112222.md"), []byte("Inbound caller preference."), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(instrDir, "+15553334444.md"), []byte("Outbound recipient preference."), 0o600))

	tests := []struct {
		name      string
		direction string
		wantText  string
	}{
		{
			name:      "inbound uses FromNumber",
			direction: "inbound",
			wantText:  "Inbound caller preference.",
		},
		{
			name:      "outbound uses ToNumber",
			direction: "outbound",
			wantText:  "Outbound recipient preference.",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bus := &recordingBus{}
			r := NewReporter(
				fakes.StaticConfig{Cfg: &config.Config{NumberInstructionsDir: instrDir}},
				nil,
				&fakes.FakeTwilio{},
				WithReporterEventBus(bus),
			)
			call := &model.VoiceCall{
				CallID:     "call-instr-" + tc.direction,
				Direction:  tc.direction,
				FromNumber: "+15551112222",
				ToNumber:   "+15553334444",
				Brief:      model.CallBrief{Task: "Check status"},
			}
			require.NoError(t, r.PublishCallTranscript(context.Background(), call))
			require.Len(t, bus.calls, 1)
			assert.Contains(t, bus.calls[0].batch.Step0Prompt, "NUMBER-SPECIFIC INSTRUCTIONS:\n"+tc.wantText)
		})
	}
}
