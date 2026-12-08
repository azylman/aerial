package tools

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/prospera/internal/config"
	"github.com/azylman/aerial/services/prospera/internal/delivery"
	"github.com/azylman/aerial/services/prospera/internal/fakes"
	"github.com/azylman/aerial/services/prospera/internal/mediastream"
	"github.com/azylman/aerial/services/prospera/internal/model"
	"github.com/azylman/aerial/services/prospera/internal/twilio"
)

type testToolEnv struct {
	handler *ToolHandler
	store   *fakes.FakeStore
	twilio  *fakes.FakeTwilio
}

func setupTestToolEnv() testToolEnv {
	cfg := &config.Config{
		TwilioFromNumber:      "+15105550100",
		PublicWebhookBaseURL:  "https://webhooks.example.com",
		DefaultDiscordChannel: "prospera",
		MaxConcurrentCalls:    5,
		SMSReplyAllowlist:     []string{"+15105550199"},
	}
	store := fakes.NewFakeStore()
	twilioMock := &fakes.FakeTwilio{}
	tokenMgr := twilio.NewStreamTokenManager(time.Now, nil)
	sessionMgr := mediastream.NewCallSessionManager(fakes.StaticConfig{Cfg: cfg}, store, twilioMock, nil, tokenMgr)
	reporter := delivery.NewReporter(fakes.StaticConfig{Cfg: cfg}, store, twilioMock)

	handler := NewToolHandler(fakes.StaticConfig{Cfg: cfg}, store, twilioMock, sessionMgr, reporter)
	return testToolEnv{
		handler: handler,
		store:   store,
		twilio:  twilioMock,
	}
}

type toolHandlerInitiateCallTestCase struct {
	name               string
	args               InitiateCallArgs
	twilioErr          string
	updateStateErr     string
	storeErr           string
	bindErr            string
	wantErr            bool
	wantErrContains    string
	wantErrNotContains string
	wantMode           string
	wantStatus         string
}

func initCallCase(name string, args InitiateCallArgs, twilioErr, updateStateErr, storeErr, bindErr string, wantErr bool, wantErrContains, wantErrNotContains, wantMode, wantStatus string) toolHandlerInitiateCallTestCase {
	return toolHandlerInitiateCallTestCase{name: name, args: args, twilioErr: twilioErr, updateStateErr: updateStateErr, storeErr: storeErr, bindErr: bindErr, wantErr: wantErr, wantErrContains: wantErrContains, wantErrNotContains: wantErrNotContains, wantMode: wantMode, wantStatus: wantStatus}
}

func TestToolHandler_InitiateCall(t *testing.T) {
	t.Parallel()

	tests := []toolHandlerInitiateCallTestCase{
		initCallCase("valid initiate call", InitiateCallArgs{To: "+15105550199", Message: "Hello, this is an automated confirmation call."}, "", "", "", "", false, "", "", "conversation", "initiated"),
		initCallCase("valid initiate call with partial brief", InitiateCallArgs{To: "+15105550199", Message: "Hello, this is an automated confirmation call.", Brief: model.CallBrief{Context: "Context details"}}, "", "", "", "", false, "", "", "conversation", "initiated"),
		initCallCase("valid initiate call with notify mode", InitiateCallArgs{To: "+15105550199", Message: "Hello, notification only.", Mode: "notify"}, "", "", "", "", false, "", "", "notify", "initiated"),
		initCallCase("invalid phone number", InitiateCallArgs{To: "not-a-number", Message: "Hello"}, "", "", "", "", true, "", "", "", ""),
		initCallCase("empty message and task", InitiateCallArgs{To: "+15105550199"}, "", "", "", "", true, "", "", "", ""),
		initCallCase("twilio error with state update failure", InitiateCallArgs{To: "+15105550199", Message: "Hello, this is an automated confirmation call."}, "twilio network error", "db write failed", "", "", true, "twilio network error", "db write failed", "", ""),
		initCallCase("store error on initiate", InitiateCallArgs{To: "+15105550199", Message: "hello"}, "", "", "db error", "", true, "db error", "", "", ""),
		initCallCase("twilio error alone", InitiateCallArgs{To: "+15105550199", Message: "hello"}, "twilio network error", "", "", "", true, "twilio network error", "", "", ""),
		initCallCase("twilio dial fail and store op error", InitiateCallArgs{To: "+15105550199", Message: "hello"}, "dial fail", "", "db error", "", true, "db error", "", "", ""),
		initCallCase("bind provider sid error fallback", InitiateCallArgs{To: "+15105550199", Message: "hello"}, "", "", "", "bind failure", false, "", "", "", "initiated"),
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runToolHandlerInitiateCallCase(t, tc)
		})
	}
}

func runToolHandlerInitiateCallCase(t *testing.T, tc toolHandlerInitiateCallTestCase) {
	t.Helper()
	env := setupTestToolEnv()
	if tc.twilioErr != "" {
		env.twilio.CreateCallErr = errors.New(tc.twilioErr)
	}
	if tc.updateStateErr != "" {
		env.store.UpdateStateErr = errors.New(tc.updateStateErr)
	}
	if tc.storeErr != "" {
		env.store.OpErr = errors.New(tc.storeErr)
	}
	if tc.bindErr != "" {
		env.store.BindErr = errors.New(tc.bindErr)
	}

	out, err := env.handler.InitiateCall(context.Background(), tc.args)
	if tc.wantErr {
		require.Error(t, err, "InitiateCall()")
		if tc.wantErrContains != "" {
			require.ErrorContains(t, err, tc.wantErrContains, "InitiateCall()")
		}
		if tc.wantErrNotContains != "" {
			require.NotContains(t, err.Error(), tc.wantErrNotContains, "InitiateCall()")
		}
		return
	}
	require.NoError(t, err, "InitiateCall()")
	if tc.wantStatus != "" {
		require.Equal(t, tc.wantStatus, out.Status, "InitiateCall() out.Status")
	}
	if tc.bindErr == "" {
		assertToolHandlerInitiateCallSuccess(t, tc, out, env.store, env.twilio)
	}
}

func assertToolHandlerInitiateCallSuccess(t *testing.T, tc toolHandlerInitiateCallTestCase, out InitiateCallOutput, store *fakes.FakeStore, twilioMock *fakes.FakeTwilio) {
	t.Helper()
	require.NotEmpty(t, out.CallID, "InitiateCall() out.CallID")
	require.NotEmpty(t, out.ProviderCallSID, "InitiateCall() out.ProviderCallSID")
	require.Equal(t, "initiated", out.Status, "InitiateCall() out.Status")
	require.Contains(t, twilioMock.LastCreateCallReq.TwiMLURL, "?call_id="+out.CallID, "TwiMLURL does not contain call_id")
	require.Contains(t, twilioMock.LastCreateCallReq.StatusCallback, "?call_id="+out.CallID, "StatusCallback does not contain call_id")
	require.Contains(t, twilioMock.LastCreateCallReq.AsyncAmdStatusCallback, "?call_id="+out.CallID, "AsyncAmdStatusCallback does not contain call_id")
	savedCall, getErr := store.GetCall(context.Background(), out.CallID)
	require.NoError(t, getErr, "GetCall(%s)", out.CallID)
	require.NotNil(t, savedCall, "GetCall(%s)", out.CallID)
	require.Equal(t, tc.args.Message, savedCall.Brief.Task, "savedCall.Brief.Task")
	if tc.wantMode != "" {
		require.Equal(t, tc.wantMode, savedCall.Brief.Mode, "savedCall.Brief.Mode")
	}
}

type toolHandlerSteerCallTestCase struct {
	name          string
	callID        string
	msg           string
	mode          string
	nilSessionMgr bool
	wantErr       bool
}

func steerCase(name, callID, msg, mode string, nilSessionMgr, wantErr bool) toolHandlerSteerCallTestCase {
	return toolHandlerSteerCallTestCase{name: name, callID: callID, msg: msg, mode: mode, nilSessionMgr: nilSessionMgr, wantErr: wantErr}
}

func TestToolHandler_SteerCall(t *testing.T) {
	t.Parallel()

	tests := []toolHandlerSteerCallTestCase{
		steerCase("empty call id", "", "say this", "", false, true),
		steerCase("empty message", "call-1", "", "", false, true),
		steerCase("message too long", "call-1", strings.Repeat("a", 501), "", false, true),
		steerCase("call not active returns error", "call-non-existent", "Wrap up the call please.", "guidance", false, true),
		steerCase("active call steers successfully", "call-steer-active", "Wrap up the call please.", "guidance", false, false),
		steerCase("steer call with nil session manager", "c1", "msg", "", true, true),
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runToolHandlerSteerCallCase(t, tc)
		})
	}
}

// steerableSession is a minimal live session whose Steer succeeds.
type steerableSession struct{ mediastream.Session }

func (steerableSession) Steer(string, string) error { return nil }

func setupMockGeminiSession(t *testing.T, callID string, handler *ToolHandler) {
	t.Helper()
	handler.sessionMgr.RegisterSession(callID, steerableSession{})
}

func runToolHandlerSteerCallCase(t *testing.T, tc toolHandlerSteerCallTestCase) {
	t.Helper()
	env := setupTestToolEnv()
	if tc.nilSessionMgr {
		env.handler = NewToolHandler(env.handler.cfgSrc, env.store, env.twilio, nil, nil)
	} else if tc.callID == "call-steer-active" {
		setupMockGeminiSession(t, tc.callID, env.handler)
	}

	_, err := env.handler.SteerCall(context.Background(), SteerCallArgs{
		CallID:  tc.callID,
		Message: tc.msg,
		Mode:    tc.mode,
	})
	if tc.wantErr {
		require.Error(t, err, "SteerCall()")
	} else {
		require.NoError(t, err, "SteerCall()")
	}
}

type toolHandlerEndCallTestCase struct {
	name             string
	callID           string
	reportStatus     string
	storeErr         string
	hangupErr        string
	updateErr        string
	hasReporter      bool
	wantErr          bool
	wantStatus       string
	wantReportStatus string
}

func endCallCase(name, callID, reportStatus, storeErr, hangupErr, updateErr string, hasReporter, wantErr bool, wantStatus, wantReportStatus string) toolHandlerEndCallTestCase {
	return toolHandlerEndCallTestCase{name: name, callID: callID, reportStatus: reportStatus, storeErr: storeErr, hangupErr: hangupErr, updateErr: updateErr, hasReporter: hasReporter, wantErr: wantErr, wantStatus: wantStatus, wantReportStatus: wantReportStatus}
}

func runToolHandlerEndCallCase(t *testing.T, tc toolHandlerEndCallTestCase) {
	t.Helper()
	env := setupTestToolEnv()

	if strings.HasPrefix(tc.callID, "call-active-") {
		require.NoError(t, env.store.CreateOutboundCall(context.Background(), model.VoiceCall{
			CallID:          tc.callID,
			ProviderCallSID: "CA999",
			State:           "in-progress",
			FromNumber:      "+15105550100",
			ToNumber:        "+15105550199",
			ReportStatus:    tc.reportStatus,
		}, 5), "CreateOutboundCall")
	}
	if tc.storeErr != "" {
		env.store.OpErr = errors.New(tc.storeErr)
	}
	if tc.hangupErr != "" {
		env.twilio.HangupErr = errors.New(tc.hangupErr)
	}
	if tc.updateErr != "" {
		env.store.UpdateStateErr = errors.New(tc.updateErr)
	}
	if tc.hasReporter {
		rep := delivery.NewReporter(fakes.StaticConfig{Cfg: &config.Config{BrainURL: ""}}, env.store, env.twilio)
		env.handler = NewToolHandler(env.handler.cfgSrc, env.store, env.twilio, nil, rep)
	}

	out, err := env.handler.EndCall(context.Background(), EndCallArgs{CallID: tc.callID})
	if tc.wantErr {
		require.Error(t, err, "EndCall()")
	} else {
		require.NoError(t, err, "EndCall()")
	}
	if tc.wantStatus != "" {
		require.Equal(t, tc.wantStatus, out.Status, "EndCall() status")
	}
	if tc.wantReportStatus != "" {
		updated, getErr := env.store.GetCall(context.Background(), tc.callID)
		require.NoError(t, getErr, "GetCall()")
		require.NotNil(t, updated, "GetCall()")
		require.Equal(t, tc.wantReportStatus, updated.ReportStatus, "ReportStatus")
	}
}

func TestToolHandler_EndCall(t *testing.T) {
	t.Parallel()

	tests := []toolHandlerEndCallTestCase{
		endCallCase("empty call id", "", "", "", "", "", false, true, "", ""),
		endCallCase("call not found", "call-missing", "", "", "", "", false, true, "", ""),
		endCallCase("existing call ends successfully", "call-active-1", "", "", "", "", false, false, "ended", ""),
		endCallCase("existing call with pending report leaves delivery to ProsperaReport", "call-active-1", "pending", "", "", "", false, false, "ended", "pending"),
		endCallCase("end call store error", "c1", "", "db error", "", "", false, true, "", ""),
		endCallCase("end call with twilio hangup error and reporter error fallback", "call-active-1", "", "", "hangup failed", "", true, false, "ended", ""),
		endCallCase("end call update state error fallback", "call-active-1", "", "", "", "update state failure", false, false, "ended", ""),
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runToolHandlerEndCallCase(t, tc)
		})
	}
}

type toolHandlerGetCallStatusTestCase struct {
	name     string
	callID   string
	storeErr string
	wantErr  bool
}

func getCallCase(name, callID, storeErr string, wantErr bool) toolHandlerGetCallStatusTestCase {
	return toolHandlerGetCallStatusTestCase{name: name, callID: callID, storeErr: storeErr, wantErr: wantErr}
}

func TestToolHandler_GetCallStatus(t *testing.T) {
	t.Parallel()

	tests := []toolHandlerGetCallStatusTestCase{
		getCallCase("get existing call", "call-test-get", "", false),
		getCallCase("get empty call id fails", "", "", true),
		getCallCase("get non-existent call", "call-does-not-exist", "", true),
		getCallCase("get call status store error", "c1", "db error", true),
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := setupTestToolEnv()
			if tc.callID == "call-test-get" {
				require.NoError(t, env.store.CreateOutboundCall(context.Background(), model.VoiceCall{
					CallID: "call-test-get", State: "in-progress", FromNumber: "+15105550100", ToNumber: "+15105550199",
				}, 5), "CreateOutboundCall")
			}
			if tc.storeErr != "" {
				env.store.OpErr = errors.New(tc.storeErr)
			}
			out, err := env.handler.GetCallStatus(context.Background(), GetCallStatusArgs{CallID: tc.callID})
			if tc.wantErr {
				require.Error(t, err, "GetCallStatus()")
			} else {
				require.NoError(t, err, "GetCallStatus()")
			}
			if !tc.wantErr {
				require.NotNil(t, out.Call, "GetCallStatus() out.Call")
				require.Equal(t, tc.callID, out.Call.CallID, "GetCallStatus() out.Call.CallID")
			}
		})
	}
}

type toolHandlerListCallsTestCase struct {
	name       string
	limit      int
	emptyStore bool
	storeErr   string
	wantErr    bool
	wantCalls  bool
	wantEmpty  bool
}

func listCallsCase(name string, limit int, emptyStore bool, storeErr string, wantErr, wantCalls, wantEmpty bool) toolHandlerListCallsTestCase {
	return toolHandlerListCallsTestCase{name: name, limit: limit, emptyStore: emptyStore, storeErr: storeErr, wantErr: wantErr, wantCalls: wantCalls, wantEmpty: wantEmpty}
}

func TestToolHandler_ListCalls(t *testing.T) {
	t.Parallel()

	tests := []toolHandlerListCallsTestCase{
		listCallsCase("list calls limit 10", 10, false, "", false, true, false),
		listCallsCase("empty store returns empty non-nil calls", 0, true, "", false, false, true),
		listCallsCase("list calls store error", 0, false, "db error", true, false, false),
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := setupTestToolEnv()
			if tc.emptyStore {
				env.store = fakes.NewFakeStore()
				env.handler = NewToolHandler(env.handler.cfgSrc, env.store, env.twilio, nil, nil)
			} else {
				require.NoError(t, env.store.CreateOutboundCall(context.Background(), model.VoiceCall{
					CallID: "call-list-1", State: "in-progress", FromNumber: "+15105550100", ToNumber: "+15105550199",
				}, 5), "CreateOutboundCall")
			}
			if tc.storeErr != "" {
				env.store.OpErr = errors.New(tc.storeErr)
			}
			out, err := env.handler.ListCalls(context.Background(), ListCallsArgs{Limit: tc.limit})
			if tc.wantErr {
				require.Error(t, err, "ListCalls()")
			} else {
				require.NoError(t, err, "ListCalls()")
			}
			if tc.wantCalls {
				require.NotEmpty(t, out.Calls, "ListCalls() expected calls")
			}
			if tc.wantEmpty {
				require.NotNil(t, out.Calls, "ListCalls() expected non-nil calls slice")
				require.Empty(t, out.Calls, "ListCalls() expected empty calls slice")
			}
		})
	}
}

type toolHandlerSendSMSTestCase struct {
	name            string
	to              string
	from            string
	body            string
	noConfigFrom    bool
	noWebhookBase   bool
	twilioErr       string
	saveErr         string
	wantErr         bool
	wantErrContains string
	wantStatus      string
	wantCallback    string
	wantBody        string
	wantEncoding    string
	wantSegments    int
}

func sendSMSCase(name, to, from, body string, noConfigFrom, noWebhookBase bool, twilioErr, saveErr string, wantErr bool, wantStatus, wantCallback string) toolHandlerSendSMSTestCase {
	return toolHandlerSendSMSTestCase{
		name:          name,
		to:            to,
		from:          from,
		body:          body,
		noConfigFrom:  noConfigFrom,
		noWebhookBase: noWebhookBase,
		twilioErr:     twilioErr,
		saveErr:       saveErr,
		wantErr:       wantErr,
		wantStatus:    wantStatus,
		wantCallback:  wantCallback,
		wantBody:      body,
		wantEncoding:  "gsm-7",
		wantSegments:  1,
	}
}

func TestToolHandler_SendSMS(t *testing.T) {
	t.Parallel()

	const wantHook = "https://webhooks.example.com/api/webhooks/twilio/sms/status"
	tests := []toolHandlerSendSMSTestCase{
		sendSMSCase("valid send", "+15105550199", "", "Test SMS message", false, false, "", "", false, "queued", wantHook),
		sendSMSCase("valid send without webhook base url", "+15105550199", "", "Test SMS no hook", false, true, "", "", false, "queued", ""),
		sendSMSCase("custom from number", "+15105550199", "+1 (510) 555-0188", "Test custom from", false, false, "", "", false, "queued", wantHook),
		{
			name:         "normalizes smart typography to gsm-7 before dispatch",
			to:           "+15105550199",
			body:         "  \u201CHello\u201D \u2014 it\u2019s ready\u2026\u200B  ",
			wantStatus:   "queued",
			wantCallback: wantHook,
			wantBody:     `"Hello" - it's ready...`,
			wantEncoding: "gsm-7",
			wantSegments: 1,
		},
		{
			name:         "ucs-2 emoji within segment limit succeeds",
			to:           "+15105550199",
			body:         "Dinner at 7 \U0001F35C",
			wantStatus:   "queued",
			wantCallback: wantHook,
			wantBody:     "Dinner at 7 \U0001F35C",
			wantEncoding: "ucs-2",
			wantSegments: 1,
		},
		sendSMSCase("invalid phone number", "invalid", "", "Test", false, false, "", "", true, "", ""),
		sendSMSCase("invalid source number", "+15105550199", "invalid-source-number", "Test", false, false, "", "", true, "", ""),
		sendSMSCase("empty body", "+15105550199", "", "", false, false, "", "", true, "", ""),
		{
			name:            "zero-width only body rejected as empty",
			to:              "+15105550199",
			body:            "\u200B\u200C\u200D\uFEFF \u00A0",
			wantErr:         true,
			wantErrContains: "body cannot be empty",
		},
		{
			name:            "gsm-7 over max segments rejected before twilio",
			to:              "+15105550199",
			body:            strings.Repeat("a", 919),
			wantErr:         true,
			wantErrContains: "7 gsm-7 segments",
		},
		{
			name:            "ucs-2 over max segments rejected with offending rune",
			to:              "+15105550199",
			body:            strings.Repeat("a", 402) + "\U0001F600",
			wantErr:         true,
			wantErrContains: "U+1F600",
		},
		sendSMSCase("missing from in config", "+15105550199", "", "hi", true, false, "", "", true, "", ""),
		sendSMSCase("twilio sms error", "+15105550199", "", "test", false, false, "twilio sms fail", "", true, "", ""),
		sendSMSCase("store save error fallback", "+15105550199", "", "Test SMS message", false, false, "", "save failure", false, "queued", wantHook),
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := setupTestToolEnv()
			if tc.noConfigFrom {
				env.handler = NewToolHandler(fakes.StaticConfig{Cfg: &config.Config{SMSReplyAllowlist: []string{"+15105550199"}}}, nil, nil, nil, nil)
			} else if tc.noWebhookBase {
				env.handler = NewToolHandler(fakes.StaticConfig{Cfg: &config.Config{TwilioFromNumber: "+15105550100", SMSReplyAllowlist: []string{"+15105550199"}}}, env.store, env.twilio, nil, nil)
			}
			if tc.twilioErr != "" {
				env.twilio.SendSMSErr = errors.New(tc.twilioErr)
			}
			if tc.saveErr != "" {
				env.store.OpErr = errors.New(tc.saveErr)
				env.store.SaveErr = errors.New(tc.saveErr)
			}
			out, err := env.handler.SendSMS(context.Background(), SendSMSArgs{
				To:   tc.to,
				From: tc.from,
				Body: tc.body,
			})
			if tc.wantErr {
				require.Error(t, err, "SendSMS()")
				if tc.wantErrContains != "" {
					require.ErrorContains(t, err, tc.wantErrContains, "SendSMS()")
				}
				if tc.twilioErr == "" {
					require.Empty(t, env.twilio.SMSList, "twilio should not be called on preflight rejection")
					msgs, listErr := env.store.ListVoiceMessages(context.Background(), 10)
					require.NoError(t, listErr, "ListVoiceMessages()")
					require.Empty(t, msgs, "store should not save message on preflight rejection")
				}
				return
			}
			require.NoError(t, err, "SendSMS()")
			require.Equal(t, tc.wantStatus, out.Status, "SendSMS() out.Status")
			require.Equal(t, tc.wantEncoding, out.Encoding, "SendSMS() out.Encoding")
			require.Equal(t, tc.wantSegments, out.Segments, "SendSMS() out.Segments")
			require.NotEmpty(t, out.MessageSID, "SendSMS() out.MessageSID")
			require.Equal(t, tc.wantCallback, env.twilio.LastSendSMSStatusCallback, "LastSendSMSStatusCallback")
			require.Equal(t, []string{tc.to + ":" + tc.wantBody}, env.twilio.SMSList, "twilio SMSList")
			if tc.saveErr == "" {
				msgs, listErr := env.store.ListVoiceMessages(context.Background(), 10)
				require.NoError(t, listErr, "ListVoiceMessages()")
				require.Len(t, msgs, 1, "saved voice messages")
				require.Equal(t, "queued", msgs[0].DeliveryStatus, "saved DeliveryStatus")
				require.Equal(t, tc.wantBody, msgs[0].Body, "saved Body")
			}
		})
	}
}

type toolHandlerListSMSTestCase struct {
	name       string
	limit      int
	emptyStore bool
	storeErr   string
	wantErr    bool
	wantEmpty  bool
}

func listSMSCase(name string, limit int, emptyStore bool, storeErr string, wantErr, wantEmpty bool) toolHandlerListSMSTestCase {
	return toolHandlerListSMSTestCase{name: name, limit: limit, emptyStore: emptyStore, storeErr: storeErr, wantErr: wantErr, wantEmpty: wantEmpty}
}

func TestToolHandler_ListSMS(t *testing.T) {
	t.Parallel()

	tests := []toolHandlerListSMSTestCase{
		listSMSCase("list sms limit 5", 5, false, "", false, false),
		listSMSCase("empty store returns empty non-nil messages", 0, true, "", false, true),
		listSMSCase("list sms store error", 0, false, "db error", true, false),
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := setupTestToolEnv()
			if tc.emptyStore {
				env.store = fakes.NewFakeStore()
				env.handler = NewToolHandler(env.handler.cfgSrc, env.store, env.twilio, nil, nil)
			}
			if tc.storeErr != "" {
				env.store.OpErr = errors.New(tc.storeErr)
			}
			out, err := env.handler.ListSMS(context.Background(), ListSMSArgs{Limit: tc.limit})
			if tc.wantErr {
				require.Error(t, err, "ListSMS()")
			} else {
				require.NoError(t, err, "ListSMS()")
			}
			if tc.wantEmpty {
				require.NotNil(t, out.Messages, "ListSMS() expected non-nil messages")
				require.Empty(t, out.Messages, "ListSMS() expected empty messages")
			}
		})
	}
}

type toolHandlerEnsurePhoneTestCase struct {
	name      string
	areaCode  string
	noTwilio  bool
	twilioErr string
	wantErr   bool
	wantWeb   string
}

func ensurePhoneCase(name, areaCode string, noTwilio bool, twilioErr string, wantErr bool, wantWeb string) toolHandlerEnsurePhoneTestCase {
	return toolHandlerEnsurePhoneTestCase{name: name, areaCode: areaCode, noTwilio: noTwilio, twilioErr: twilioErr, wantErr: wantErr, wantWeb: wantWeb}
}

func TestToolHandler_EnsurePhoneNumber(t *testing.T) {
	t.Parallel()

	tests := []toolHandlerEnsurePhoneTestCase{
		ensurePhoneCase("configured area code", "510", false, "", false, "https://webhooks.example.com/api/webhooks"),
		ensurePhoneCase("default area code", "", false, "", false, ""),
		ensurePhoneCase("missing twilio client returns error", "", true, "", true, ""),
		ensurePhoneCase("twilio error returns error", "510", false, "twilio phone fail", true, ""),
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := setupTestToolEnv()
			if tc.noTwilio {
				env.handler = NewToolHandler(env.handler.cfgSrc, env.store, nil, nil, nil)
			}
			if tc.twilioErr != "" {
				env.twilio.EnsurePhoneErr = errors.New(tc.twilioErr)
			}
			out, err := env.handler.EnsurePhoneNumber(context.Background(), EnsurePhoneNumberArgs{AreaCode: tc.areaCode})
			if tc.wantErr {
				require.Error(t, err, "EnsurePhoneNumber()")
			} else {
				require.NoError(t, err, "EnsurePhoneNumber()")
			}
			if !tc.wantErr {
				require.NotEmpty(t, out.PhoneNumber, "EnsurePhoneNumber() out.PhoneNumber")
				require.Equal(t, "configured", out.Status, "EnsurePhoneNumber() out.Status")
				if tc.wantWeb != "" {
					require.Equal(t, tc.wantWeb, env.twilio.LastWebhookBaseURL, "LastWebhookBaseURL")
				}
			}
		})
	}
}

func TestMCPStreamableHTTPHandler(t *testing.T) {
	t.Parallel()

	env := setupTestToolEnv()
	mcpServer := mcp.NewServer(&mcp.Implementation{Name: "prospera", Version: "1.0.0"}, nil)
	RegisterProsperaMCPTools(mcpServer, env.handler)

	streamHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return mcpServer
	}, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Accept", "application/json, text/event-stream")
		streamHandler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	client := srv.Client()

	// Prepopulate a call for MCP call tests
	require.NoError(t, env.store.CreateOutboundCall(context.Background(), model.VoiceCall{
		CallID:          "call-mcp-active",
		ProviderCallSID: "CA-mcp-1",
		State:           "in-progress",
		FromNumber:      "+15105550100",
		ToNumber:        "+15105550199",
	}, 5), "CreateOutboundCall")

	tests := []struct {
		name     string
		body     string
		wantCode int
		wantSub  string
	}{
		{name: "initialize", body: `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","capabilities":{},"clientInfo":{"name":"test-client","version":"1.0"}}}`, wantCode: http.StatusOK, wantSub: `"protocolVersion"`},
		{name: "tools list", body: `{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`, wantCode: http.StatusOK, wantSub: `initiate_call`},
		{name: "tools call initiate_call", body: `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"initiate_call","arguments":{"to":"+15105550199","message":"hello","brief":{"context":"reservation details"}}}}`, wantCode: http.StatusOK, wantSub: `"call_id"`},
		{name: "tools call steer_call", body: `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"steer_call","arguments":{"call_id":"call-nonexistent","message":"steer"}}}`, wantCode: http.StatusOK, wantSub: `"isError":true`},
		{name: "tools call end_call", body: `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"end_call","arguments":{"call_id":"call-mcp-active"}}}`, wantCode: http.StatusOK, wantSub: `"ended"`},
		{name: "tools call get_call_status", body: `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"get_call_status","arguments":{"call_id":"call-mcp-active"}}}`, wantCode: http.StatusOK, wantSub: `call-mcp-active`},
		{name: "tools call list_calls", body: `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"list_calls","arguments":{"limit":5}}}`, wantCode: http.StatusOK, wantSub: `"calls"`},
		{name: "tools call send_sms", body: `{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"send_sms","arguments":{"to":"+15105550199","body":"test"}}}`, wantCode: http.StatusOK, wantSub: `"queued"`},
		{name: "tools call list_sms", body: `{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"list_sms","arguments":{"limit":5}}}`, wantCode: http.StatusOK, wantSub: `"messages"`},
		{name: "tools call ensure_phone_number", body: `{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"ensure_phone_number","arguments":{"area_code":"510"}}}`, wantCode: http.StatusOK, wantSub: `"configured"`},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req, err := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(tc.body))
			require.NoError(t, err, "new request")
			req.Header.Set("Content-Type", "application/json")

			resp, err := client.Do(req)
			require.NoError(t, err, "client.Do")
			defer resp.Body.Close()

			respBytes, err := io.ReadAll(resp.Body)
			require.NoError(t, err, "ReadAll")
			require.Equal(t, tc.wantCode, resp.StatusCode, "status code, body: %s", string(respBytes))
			require.Contains(t, string(respBytes), tc.wantSub, "response body")
		})
	}
}

func TestToolHandler_InitiateCall_ApprovalGate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		allowlist []string
		approved  bool
		to        string
		wantErr   bool
	}{
		{
			name:      "non-allowlisted unapproved blocked",
			allowlist: []string{"+15105550199"},
			approved:  false,
			to:        "+14155550199",
			wantErr:   true,
		},
		{
			name:      "allowlisted unapproved allowed",
			allowlist: []string{"+15105550199"},
			approved:  false,
			to:        "+15105550199",
			wantErr:   false,
		},
		{
			name:      "non-allowlisted approved allowed",
			allowlist: []string{"+15105550199"},
			approved:  true,
			to:        "+14155550199",
			wantErr:   false,
		},
		{
			name:      "empty allowlist unapproved blocked",
			allowlist: nil,
			approved:  false,
			to:        "+15105550199",
			wantErr:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := &config.Config{
				TwilioFromNumber:      "+15105550100",
				PublicWebhookBaseURL:  "https://webhooks.example.com",
				DefaultDiscordChannel: "prospera",
				MaxConcurrentCalls:    5,
				SMSReplyAllowlist:     tc.allowlist,
			}
			st := fakes.NewFakeStore()
			tw := &fakes.FakeTwilio{}
			h := NewToolHandler(fakes.StaticConfig{Cfg: cfg}, st, tw, nil, nil)

			ctx := context.Background()
			if tc.approved {
				ctx = WithApprovedCall(ctx, true)
			}
			out, err := h.InitiateCall(ctx, InitiateCallArgs{
				To:      tc.to,
				Message: "Hello, checking in.",
			})
			if tc.wantErr {
				require.Error(t, err, "InitiateCall()")
				require.ErrorContains(t, err, "approvals/stage_approval", "InitiateCall()")
				require.Empty(t, tw.LastCreateCallReq.To, "twilio should not be called when blocked")
				calls, listErr := st.ListCalls(context.Background(), 10)
				require.NoError(t, listErr, "ListCalls()")
				require.Empty(t, calls, "store should not create call when blocked")
				return
			}
			require.NoError(t, err, "InitiateCall()")
			require.Equal(t, "initiated", out.Status, "InitiateCall() status")
			require.Equal(t, tc.to, tw.LastCreateCallReq.To, "twilio CreateCall To")
		})
	}
}

func TestToolHandler_SendSMS_ApprovalGate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		allowlist []string
		approved  bool
		to        string
		wantErr   bool
	}{
		{
			name:      "non-allowlisted unapproved blocked",
			allowlist: []string{"+15105550199"},
			approved:  false,
			to:        "+14155550199",
			wantErr:   true,
		},
		{
			name:      "allowlisted unapproved allowed",
			allowlist: []string{"+15105550199"},
			approved:  false,
			to:        "+15105550199",
			wantErr:   false,
		},
		{
			name:      "non-allowlisted approved allowed",
			allowlist: []string{"+15105550199"},
			approved:  true,
			to:        "+14155550199",
			wantErr:   false,
		},
		{
			name:      "empty allowlist unapproved blocked",
			allowlist: nil,
			approved:  false,
			to:        "+15105550199",
			wantErr:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := &config.Config{
				TwilioFromNumber:     "+15105550100",
				PublicWebhookBaseURL: "https://webhooks.example.com",
				SMSReplyAllowlist:    tc.allowlist,
			}
			st := fakes.NewFakeStore()
			tw := &fakes.FakeTwilio{}
			h := NewToolHandler(fakes.StaticConfig{Cfg: cfg}, st, tw, nil, nil)

			ctx := context.Background()
			if tc.approved {
				ctx = WithApprovedCall(ctx, true)
			}
			out, err := h.SendSMS(ctx, SendSMSArgs{
				To:   tc.to,
				Body: "Hello there",
			})
			if tc.wantErr {
				require.Error(t, err, "SendSMS()")
				require.ErrorContains(t, err, "approvals/stage_approval", "SendSMS()")
				require.Empty(t, tw.SMSList, "twilio should not be called when blocked")
				msgs, listErr := st.ListVoiceMessages(context.Background(), 10)
				require.NoError(t, listErr, "ListVoiceMessages()")
				require.Empty(t, msgs, "store should not save message when blocked")
				return
			}
			require.NoError(t, err, "SendSMS()")
			require.Equal(t, "queued", out.Status, "SendSMS() status")
			require.Len(t, tw.SMSList, 1, "twilio SMSList")
		})
	}
}

func TestIsApprovedCall_NilContext(t *testing.T) {
	t.Parallel()
	var nilCtx context.Context
	require.False(t, IsApprovedCall(nilCtx), "IsApprovedCall(nil)")
}

func TestMCPStreamableHTTPHandler_TranscriptToolArgs(t *testing.T) {
	t.Parallel()

	env := setupTestToolEnv()
	mcpServer := mcp.NewServer(&mcp.Implementation{Name: "prospera", Version: "1.0.0"}, nil)
	RegisterProsperaMCPTools(mcpServer, env.handler)

	streamHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return mcpServer
	}, &mcp.StreamableHTTPOptions{
		Stateless:    true,
		JSONResponse: true,
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("Accept", "application/json, text/event-stream")
		streamHandler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	client := srv.Client()

	require.NoError(t, env.store.CreateOutboundCall(context.Background(), model.VoiceCall{
		CallID:          "call-tool-args",
		ProviderCallSID: "CA-tool-args-1",
		State:           "completed",
		FromNumber:      "+15105550100",
		ToNumber:        "+15105550199",
	}, 5), "CreateOutboundCall")
	require.NoError(t, env.store.AppendTranscriptTurn(context.Background(), "call-tool-args", model.TranscriptTurn{
		Role:       model.RoleToolCall,
		ToolCallID: "tc-1",
		ToolName:   "consult_memory",
		ToolArgs:   json.RawMessage(`{"query":"hours"}`),
	}), "AppendTranscriptTurn")

	tests := []struct {
		name string
		body string
	}{
		{
			name: "get_call_status",
			body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"get_call_status","arguments":{"call_id":"call-tool-args"}}}`,
		},
		{
			name: "list_calls",
			body: `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_calls","arguments":{"limit":5}}}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req, err := http.NewRequest(http.MethodPost, srv.URL, strings.NewReader(tc.body))
			require.NoError(t, err, "new request")
			req.Header.Set("Content-Type", "application/json")

			resp, err := client.Do(req)
			require.NoError(t, err, "client.Do")
			defer resp.Body.Close()

			respBytes, err := io.ReadAll(resp.Body)
			require.NoError(t, err, "ReadAll")
			require.Equal(t, http.StatusOK, resp.StatusCode, "status code, body: %s", string(respBytes))

			var rpcResp struct {
				Error  any `json:"error"`
				Result struct {
					IsError bool `json:"isError"`
				} `json:"result"`
			}
			require.NoError(t, json.Unmarshal(respBytes, &rpcResp), "unmarshal response: %s", string(respBytes))
			require.Nil(t, rpcResp.Error, "jsonrpc error, body: %s", string(respBytes))
			require.False(t, rpcResp.Result.IsError, "isError should be false, body: %s", string(respBytes))
			require.Contains(t, string(respBytes), `"query":"hours"`, "tool_args object missing in response")
		})
	}
}
