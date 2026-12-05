package fakes

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/propagation"

	"github.com/azylman/aerial/services/prospera/internal/config"
	"github.com/azylman/aerial/services/prospera/internal/model"
	"github.com/azylman/aerial/services/prospera/internal/twilio"
)

func TestMain(m *testing.M) {
	InstallTestTracing()
	os.Exit(m.Run())
}

func fakesErrText(err error) string {
	if err == nil {
		return "<nil>"
	}
	return err.Error()
}

func fakesCallText(c *model.VoiceCall, err error) string {
	if c == nil {
		return "nil " + fakesErrText(err)
	}
	return fmt.Sprintf("%s/%s/%s/%s/%s turns=%d cursor=%d instr=%d vm=%s report=%s/%s %s", c.CallID, c.ProviderCallSID, c.State, c.EndReason,
		c.AnsweredBy, len(c.Transcript), c.LiveTranscriptCursor, len(c.OwnerInstructions), c.VoicemailRecordingURL, c.ReportStatus, c.ReportSummary, fakesErrText(err))
}

// fakesScript drives every fake method once per branch and logs each outcome.
func fakesScript(s *FakeStore, tw *FakeTwilio, failTo []string) []string {
	ctx := context.Background()
	SeedFailTransitions(s, failTo)
	var log []string
	add := func(format string, a ...any) { log = append(log, fmt.Sprintf(format, a...)) }

	add("create-out %s", fakesErrText(s.CreateOutboundCall(ctx, model.VoiceCall{CallID: "c1", Direction: "outbound", ToNumber: "+15105550123", ReportStatus: "pending"}, 1)))
	add("create-in %s", fakesErrText(s.CreateInboundCall(ctx, model.VoiceCall{CallID: "c2", Direction: "inbound"})))
	add("bind %s %s", fakesErrText(s.BindProviderCallSID(ctx, "c1", "CA1")), fakesErrText(s.BindProviderCallSID(ctx, "missing", "CA9")))
	add("get %s | %s", fakesCallText(s.GetCall(ctx, "c1")), fakesCallText(s.GetCall(ctx, "missing")))
	add("by-sid %s | %s", fakesCallText(s.GetCallByProviderSID(ctx, "CA1")), fakesCallText(s.GetCallByProviderSID(ctx, "CA9")))
	calls, err := s.ListCalls(ctx, 10)
	add("list-calls %d %s", len(calls), fakesErrText(err))
	unfin, err := s.ListUnfinishedReportCalls(ctx, 10)
	add("list-unfin %d %s", len(unfin), fakesErrText(err))
	add("recent %s | %s", fakesCallText(s.FindRecentOutboundCall(ctx, "+15105550123", time.Hour)), fakesCallText(s.FindRecentOutboundCall(ctx, "+15105550199", time.Hour)))
	add("state %s %s %s", fakesErrText(s.UpdateCallState(ctx, "c1", "ended", "hangup", "human")),
		fakesErrText(s.UpdateCallState(ctx, "c1", "done", "", "")), fakesErrText(s.UpdateCallState(ctx, "missing", "done", "", "")))
	add("turn %s %s", fakesErrText(s.AppendTranscriptTurn(ctx, "c1", model.TranscriptTurn{})), fakesErrText(s.AppendTranscriptTurn(ctx, "missing", model.TranscriptTurn{})))
	adv1, err1 := s.AdvanceLiveTranscriptCursor(ctx, "c1", 0, 2)
	adv2, err2 := s.AdvanceLiveTranscriptCursor(ctx, "c1", 0, 3)
	adv3, err3 := s.AdvanceLiveTranscriptCursor(ctx, "missing", 0, 1)
	add("advance %t %s %t %s %t %s", adv1, fakesErrText(err1), adv2, fakesErrText(err2), adv3, fakesErrText(err3))
	add("instr %s %s", fakesErrText(s.AppendOwnerInstruction(ctx, "c1", model.OwnerInstruction{})),
		fakesErrText(s.AppendOwnerInstruction(ctx, "missing", model.OwnerInstruction{})))
	add("vm %s %s", fakesErrText(s.SetVoicemailRecording(ctx, "c1", "https://rec.example.com/1")),
		fakesErrText(s.SetVoicemailRecording(ctx, "missing", "https://rec.example.com/2")))
	t1, terr1 := s.TransitionReportStatus(ctx, "c1", []string{"pending"}, "reported", "sum")
	t2, terr2 := s.TransitionReportStatus(ctx, "c1", []string{"pending"}, "retry", "")
	t3, terr3 := s.TransitionReportStatus(ctx, "c1", nil, "final", "")
	t4, terr4 := s.TransitionReportStatus(ctx, "missing", nil, "final", "")
	add("trans %t %s %t %s %t %s %t %s", t1, fakesErrText(terr1), t2, fakesErrText(terr2), t3, fakesErrText(terr3), t4, fakesErrText(terr4))
	n, err := s.ReconcileOrphanedCalls(ctx, nil)
	add("reconcile %d %s", n, fakesErrText(err))
	saved, err := s.SaveVoiceMessage(ctx, model.VoiceMessage{MessageSID: "m1"})
	add("save %t %s", saved, fakesErrText(err))
	add("mark %s %s", fakesErrText(s.MarkVoiceMessageDelivered(ctx, "m1")), fakesErrText(s.MarkVoiceMessageDelivered(ctx, "missing")))
	msgs, err := s.ListVoiceMessages(ctx, 10)
	delivered := slices.ContainsFunc(msgs, func(m model.VoiceMessage) bool { return m.DiscordDelivered })
	add("list-msgs %d %t %s", len(msgs), delivered, fakesErrText(err))
	add("final %s", fakesCallText(s.GetCall(ctx, "c1")))
	add("store advances=%d trans=%v vm=%q close=%s", s.advances, s.statusTrans, s.vmRecordings["c1"], fakesErrText(s.Close()))

	sid, err := tw.CreateCall(ctx, twilio.CreateCallRequest{To: "+15105550123"})
	add("tw-call %s %s", sid, fakesErrText(err))
	add("tw-hangup %s", fakesErrText(tw.HangupCall(ctx, "CA1")))
	active, err := tw.IsCallActive(ctx, "CA1")
	add("tw-active %t %s", active, fakesErrText(err))
	sid, err = tw.SendSMS(ctx, "+15105550123", "+15105550100", "hi", "")
	add("tw-sms %s %s", sid, fakesErrText(err))
	num, err := tw.EnsurePhoneNumber(ctx, "510", "https://hooks.example.com")
	add("tw-phone %s %s", num, fakesErrText(err))
	data, ctype, err := tw.DownloadRecording(ctx, "https://rec.example.com/1")
	add("tw-download %q %q %s", data, ctype, fakesErrText(err))
	add("tw-recorded to=%s last=%s/%s/%s calls=%d hungup=%v sms=%v", tw.LastCreateCallReq.To, tw.LastSendSMSTo, tw.LastSendSMSFrom,
		tw.LastWebhookBaseURL, len(tw.CreatedCalls), tw.HungUpCallSIDs, tw.SMSList)

	traced, traceID := TraceCaller(true)
	header := http.Header{}
	propagation.TraceContext{}.Inject(traced, propagation.HeaderCarrier(header))
	bare, bareID := TraceCaller(false)
	add("trace %t %t %q %q %t", traceID != "" && HeaderTraceID(header) == traceID, bare != nil, bareID, HeaderTraceID(http.Header{}),
		StaticConfig{Cfg: &config.Config{BrainURL: "http://brain"}}.Current().BrainURL == "http://brain")
	return log
}

func TestFakeStore_UpdateVoiceMessageStatus(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	s := NewFakeStore()
	_, err := s.SaveVoiceMessage(ctx, model.VoiceMessage{
		MessageSID: "SM1",
		Direction:  "outbound",
		FromNumber: "+15105550100",
		ToNumber:   "+15105550199",
		Body:       "hello",
	})
	require.NoError(t, err)

	prev, msg, err := s.UpdateVoiceMessageStatus(ctx, "SM1", "undelivered", "30034", "Unregistered")
	require.NoError(t, err)
	assert.Empty(t, prev)
	require.NotNil(t, msg)
	assert.Equal(t, "undelivered", msg.DeliveryStatus)
	assert.Equal(t, "30034", msg.ErrorCode)
	assert.Equal(t, "Unregistered", msg.ErrorMessage)

	prev2, msg2, err := s.UpdateVoiceMessageStatus(ctx, "SM1", "sent", "", "")
	require.NoError(t, err)
	assert.Equal(t, "undelivered", prev2)
	require.NotNil(t, msg2)
	assert.Equal(t, "undelivered", msg2.DeliveryStatus)
	assert.Equal(t, "30034", msg2.ErrorCode)

	prev3, msg3, err := s.UpdateVoiceMessageStatus(ctx, "SM1", "failed", "30008", "Unknown")
	require.NoError(t, err)
	assert.Equal(t, "undelivered", prev3)
	require.NotNil(t, msg3)
	assert.Equal(t, "failed", msg3.DeliveryStatus)

	prevMissing, missing, err := s.UpdateVoiceMessageStatus(ctx, "SM-missing", "failed", "30034", "err")
	require.NoError(t, err)
	assert.Empty(t, prevMissing)
	assert.Nil(t, missing)

	s.OpErr = errors.New("boom")
	_, _, err = s.UpdateVoiceMessageStatus(ctx, "SM1", "delivered", "", "")
	require.EqualError(t, err, "boom")
}

func TestFakeTwilio_SendSMSStatusCallback(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	tw := &FakeTwilio{}

	sid, err := tw.SendSMS(ctx, "+15105550199", "+15105550100", "hello", "https://webhooks.example.com/api/webhooks/twilio/sms/status")
	require.NoError(t, err)
	assert.Equal(t, "SM12345", sid)
	assert.Equal(t, "https://webhooks.example.com/api/webhooks/twilio/sms/status", tw.LastSendSMSStatusCallback)

	_, err = tw.SendSMS(ctx, "+15105550199", "+15105550100", "hello2", "")
	require.NoError(t, err)
	assert.Empty(t, tw.LastSendSMSStatusCallback)
}

func TestFakes(t *testing.T) {
	t.Parallel()
	errOp, errBind, errState, errTrans := errors.New("op"), errors.New("bind"), errors.New("state"), errors.New("trans")
	errAdv, errVM, errMark, errSave := errors.New("advance"), errors.New("vmrec"), errors.New("mark"), errors.New("save")
	errDL, errCall, errSMS, errPhone, errHang := errors.New("download"), errors.New("call"), errors.New("sms"), errors.New("phone"), errors.New("hangup")

	tests := []struct {
		name   string
		store  *FakeStore
		twilio *FakeTwilio
		failTo []string
		want   []string
	}{
		{
			name:   "happy path",
			store:  NewFakeStore(),
			twilio: &FakeTwilio{AudioData: []byte("wav"), ContentType: "audio/wav"},
			want: []string{
				"create-out <nil>",
				"create-in <nil>",
				"bind <nil> <nil>",
				"get c1/CA1/// turns=0 cursor=0 instr=0 vm= report=pending/ <nil> | nil <nil>",
				"by-sid c1/CA1/// turns=0 cursor=0 instr=0 vm= report=pending/ <nil> | nil <nil>",
				"list-calls 2 <nil>",
				"list-unfin 0 <nil>",
				"recent c1/CA1/// turns=0 cursor=0 instr=0 vm= report=pending/ <nil> | nil <nil>",
				"state <nil> <nil> <nil>",
				"turn <nil> <nil>",
				"advance true <nil> false <nil> false <nil>",
				"instr <nil> <nil>",
				"vm <nil> <nil>",
				"trans true <nil> false <nil> true <nil> false <nil>",
				"reconcile 0 <nil>",
				"save true <nil>",
				"mark <nil> <nil>",
				"list-msgs 1 true <nil>",
				"final c1/CA1/done/hangup/human turns=1 cursor=2 instr=1 vm=https://rec.example.com/1 report=final/sum <nil>",
				`store advances=1 trans=[reported final] vm="https://rec.example.com/1" close=<nil>`,
				"tw-call CA12345 <nil>",
				"tw-hangup <nil>",
				"tw-active true <nil>",
				"tw-sms SM12345 <nil>",
				"tw-phone +15105550100 <nil>",
				`tw-download "wav" "audio/wav" <nil>`,
				"tw-recorded to=+15105550123 last=+15105550123/+15105550100/https://hooks.example.com calls=1 hungup=[CA1] sms=[+15105550123:hi]",
				`trace true true "" "" true`,
			},
		},
		{
			name: "injected errors",
			store: &FakeStore{
				calls: map[string]*model.VoiceCall{}, messages: map[string]*model.VoiceMessage{}, vmRecordings: map[string]string{},
				OpErr: errOp, BindErr: errBind, UpdateStateErr: errState, TransErr: errTrans, AdvanceErr: errAdv, VMRecErr: errVM, MarkErr: errMark, SaveErr: errSave,
			},
			twilio: &FakeTwilio{DownloadErr: errDL, CreateCallErr: errCall, SendSMSErr: errSMS, EnsurePhoneErr: errPhone, HangupErr: errHang},
			want: []string{
				"create-out op",
				"create-in <nil>",
				"bind bind bind",
				"get nil op | nil op",
				"by-sid nil op | nil op",
				"list-calls 0 op",
				"list-unfin 0 op",
				"recent nil <nil> | nil <nil>",
				"state state state state",
				"turn <nil> <nil>",
				"advance false advance false advance false advance",
				"instr <nil> <nil>",
				"vm vmrec vmrec",
				"trans false trans false trans false trans false trans",
				"reconcile 0 <nil>",
				"save false save",
				"mark mark mark",
				"list-msgs 0 false op",
				"final nil op",
				`store advances=0 trans=[] vm="" close=<nil>`,
				"tw-call  call",
				"tw-hangup hangup",
				"tw-active true <nil>",
				"tw-sms  sms",
				"tw-phone  phone",
				`tw-download "" "" download`,
				"tw-recorded to=+15105550123 last=+15105550123/+15105550100/https://hooks.example.com calls=1 hungup=[CA1] sms=[+15105550123:hi]",
				`trace true true "" "" true`,
			},
		},
		{
			name:   "seeded failed transition",
			store:  NewFakeStore(),
			twilio: &FakeTwilio{},
			failTo: []string{"reported"},
			want: []string{
				"create-out <nil>",
				"create-in <nil>",
				"bind <nil> <nil>",
				"get c1/CA1/// turns=0 cursor=0 instr=0 vm= report=pending/ <nil> | nil <nil>",
				"by-sid c1/CA1/// turns=0 cursor=0 instr=0 vm= report=pending/ <nil> | nil <nil>",
				"list-calls 2 <nil>",
				"list-unfin 0 <nil>",
				"recent c1/CA1/// turns=0 cursor=0 instr=0 vm= report=pending/ <nil> | nil <nil>",
				"state <nil> <nil> <nil>",
				"turn <nil> <nil>",
				"advance true <nil> false <nil> false <nil>",
				"instr <nil> <nil>",
				"vm <nil> <nil>",
				"trans false transition to reported failed true <nil> true <nil> false <nil>",
				"reconcile 0 <nil>",
				"save true <nil>",
				"mark <nil> <nil>",
				"list-msgs 1 true <nil>",
				"final c1/CA1/done/hangup/human turns=1 cursor=2 instr=1 vm=https://rec.example.com/1 report=final/ <nil>",
				`store advances=1 trans=[retry final] vm="https://rec.example.com/1" close=<nil>`,
				"tw-call CA12345 <nil>",
				"tw-hangup <nil>",
				"tw-active true <nil>",
				"tw-sms SM12345 <nil>",
				"tw-phone +15105550100 <nil>",
				`tw-download "" "" <nil>`,
				"tw-recorded to=+15105550123 last=+15105550123/+15105550100/https://hooks.example.com calls=1 hungup=[CA1] sms=[+15105550123:hi]",
				`trace true true "" "" true`,
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := fakesScript(tc.store, tc.twilio, tc.failTo)
			assert.Equal(t, tc.want, got, "script log mismatch")
		})
	}
}

func TestTwilioSignature(t *testing.T) {
	t.Parallel()
	const hook = "https://example.com/twilio/voice"
	tests := []struct {
		name string
		form url.Values
		want string
	}{
		{"empty form signs url only", nil, "SFP0X3QJ6D9JMwhi4ysYEBK+lYc="},
		{"keys sorted", url.Values{"From": {"+15105550100"}, "CallSid": {"CA1"}}, "uw0rWi6HmuFpXh6Trr4McXJi6UM="},
		{"every value of a key in order", url.Values{"Media": {"b", "a"}}, "xfOJPvR1N8WDxfW/Oi8bbN/X9bc="},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, TwilioSignature("token-a", hook, tc.form), "TwilioSignature()")
		})
	}
}

func TestNewStubUpstreamServer(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		path       string
		cfg        StubUpstreamConfig
		wantStatus int
		wantBody   string
	}{
		{name: "discord default", path: "/discord/message", cfg: StubUpstreamConfig{}, wantStatus: http.StatusOK, wantBody: `{"status":"ok"}`},
		{name: "discord custom", path: "/discord/message", cfg: StubUpstreamConfig{DiscordStatusCode: http.StatusAccepted, DiscordResponseBody: `accepted`}, wantStatus: http.StatusAccepted, wantBody: `accepted`},
		{name: "whisper default", path: "/v1/audio/transcriptions", cfg: StubUpstreamConfig{}, wantStatus: http.StatusOK, wantBody: `{"text":"transcribed text"}`},
		{name: "whisper custom", path: "/v1/audio/transcriptions", cfg: StubUpstreamConfig{WhisperStatusCode: http.StatusBadRequest, WhisperResponseBody: `bad request`}, wantStatus: http.StatusBadRequest, wantBody: `bad request`},
		{name: "chat default", path: "/v1/chat/completions", cfg: StubUpstreamConfig{}, wantStatus: http.StatusOK, wantBody: `{"choices":[{"message":{"content":"ok"}}]}`},
		{name: "chat custom", path: "/v1/chat/completions", cfg: StubUpstreamConfig{ChatStatusCode: http.StatusInternalServerError, ChatResponseBody: `server error`}, wantStatus: http.StatusInternalServerError, wantBody: `server error`},
		{name: "gemini default", path: "/models/gemini:generateContent", cfg: StubUpstreamConfig{}, wantStatus: http.StatusOK, wantBody: `{"candidates":[{"content":{"parts":[{"text":"gemini text"}]}}]}`},
		{name: "gemini custom", path: "/models/gemini:generateContent", cfg: StubUpstreamConfig{GeminiStatusCode: http.StatusForbidden, GeminiResponseBody: `forbidden`}, wantStatus: http.StatusForbidden, wantBody: `forbidden`},
		{name: "fallback default", path: "/unknown", cfg: StubUpstreamConfig{}, wantStatus: http.StatusOK, wantBody: ""},
		{name: "fallback custom", path: "/restate/ProsperaReport", cfg: StubUpstreamConfig{DefaultStatusCode: http.StatusAccepted, DefaultResponseBody: "accepted"}, wantStatus: http.StatusAccepted, wantBody: "accepted"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var recorded []RecordedRequest
			var onRequestCalled bool
			cfg := tc.cfg
			cfg.RecordedRequests = &recorded
			cfg.OnRequest = func(r *http.Request, body []byte) {
				onRequestCalled = true
			}
			srv := NewStubUpstreamServer(t, cfg)
			resp, err := srv.Client().Post(srv.URL+tc.path, "application/json", strings.NewReader(`{"hello":"world"}`))
			require.NoError(t, err, "POST %s", tc.path)
			defer resp.Body.Close()
			assert.Equal(t, tc.wantStatus, resp.StatusCode, "status")
			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err, "ReadAll")
			assert.Equal(t, tc.wantBody, string(body), "body")
			assert.True(t, onRequestCalled, "OnRequest called")
			if assert.Len(t, recorded, 1, "recorded requests") {
				assert.Equal(t, `{"hello":"world"}`, string(recorded[0].Body), "recorded request body")
			}
		})
	}
}
