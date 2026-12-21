package dispatch

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"

	restatesdk "github.com/restatedev/sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/azylman/aerial/pkg/eriwire"
)

// spanRecorder captures every span ended through the global provider; tests filter by trace id.
var spanRecorder = tracetest.NewSpanRecorder()

func TestMain(m *testing.M) {
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spanRecorder)))
	otel.SetTextMapPropagator(propagation.TraceContext{})
	os.Exit(m.Run())
}

// dispatchServerURL in a row's brain or restate column is replaced with the recording server's URL.
const dispatchServerURL = "{server}"

type dispatchRequest struct {
	path        string
	idempotency string
	contentType string
	body        []byte
}

type dispatchRecording struct {
	mu   sync.Mutex
	last dispatchRequest
}

func (r *dispatchRecording) snapshot() dispatchRequest {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.last
}

// newDispatchRecordingServer replies with status/body and records the last request.
func newDispatchRecordingServer(t *testing.T, status int, body string) (*httptest.Server, *dispatchRecording) {
	t.Helper()
	rec := &dispatchRecording{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqBody, err := io.ReadAll(r.Body)
		assert.NoError(t, err, "read request body")
		rec.mu.Lock()
		rec.last = dispatchRequest{path: r.URL.Path, idempotency: r.Header.Get("Idempotency-Key"), contentType: r.Header.Get("Content-Type"), body: reqBody}
		rec.mu.Unlock()
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	return server, rec
}

var nilDispatcher = dispatcherTarget{nilDispatcher: true}

// dispatcherTarget is the dispatcher-construction half of a row: brain/restate URLs (dispatchServerURL
// expands to the recording server), the agent, a nil dispatcher, or a server closed before the call.
type dispatcherTarget struct {
	brain         string
	restate       string
	agent         string
	nilDispatcher bool
	closeServer   bool
}

func newTargetDispatcher(t *testing.T, target dispatcherTarget, status int, body string) (*HTTPPromptDispatcher, *dispatchRecording) {
	t.Helper()
	server, rec := newDispatchRecordingServer(t, status, body)
	if target.closeServer {
		server.Close()
	}
	brain := strings.ReplaceAll(target.brain, dispatchServerURL, server.URL)
	restate := strings.ReplaceAll(target.restate, dispatchServerURL, server.URL)
	if target.nilDispatcher {
		return nil, rec
	}
	return NewHTTPPromptDispatcher(brain, restate, target.agent), rec
}

func assertDispatchRecording(t *testing.T, rec dispatchRequest, wantPath, wantIdempotency string) {
	t.Helper()
	if wantPath != "" {
		assert.Equal(t, wantPath, rec.path, "path")
	}
	if wantIdempotency != "" {
		assert.Equal(t, wantIdempotency, rec.idempotency, "Idempotency-Key")
	}
	if rec.path != "" {
		assert.Equal(t, "application/json", rec.contentType, "Content-Type")
	}
}

// terminalCode returns err's Restate terminal code, or 0 when err is nil or retryable.
func terminalCode(err error) int {
	if err == nil || !restatesdk.IsTerminalError(err) {
		return 0
	}
	return int(restatesdk.AsTerminalError(err).Code())
}

func assertDispatchErr(t *testing.T, err error, wantErr string) bool {
	t.Helper()
	if wantErr == "" {
		require.NoError(t, err, "unexpected")
		return false
	}
	require.ErrorContains(t, err, wantErr)
	return true
}

func TestHTTPPromptDispatcherDispatchPrompt(t *testing.T) {
	t.Parallel()
	restate := func(agent string) dispatcherTarget {
		return dispatcherTarget{brain: "http://eri:8080", restate: dispatchServerURL, agent: agent}
	}
	tests := []struct {
		name            string
		target          dispatcherTarget
		status          int
		body            string
		req             PromptDispatchRequest
		wantPath        string
		wantIdempotency string
		wantErr         string
		wantCode        int
		wantStatus      string
		wantChannelID   string
	}{
		{name: "nil dispatcher returns error", target: nilDispatcher, req: PromptDispatchRequest{Prompt: "test"}, wantErr: "dispatcher is nil"},
		{
			name: "restate default aerial", target: restate("aerial"), status: http.StatusOK,
			body:     `{"status":"accepted","channel_id":"ch-123","message_id":"msg-abc"}`,
			req:      PromptDispatchRequest{ChannelID: "ch-123", MessageID: "msg-abc", Prompt: "hello restate", PromptContext: "<PROACTIVE_PREFERENCES>\n- [global] Quiet\n</PROACTIVE_PREFERENCES>"},
			wantPath: "/ThreadSession/ch-123/Enqueue", wantIdempotency: "prompt:ch-123:msg-abc", wantStatus: "accepted", wantChannelID: "ch-123",
		},
		{
			name: "restate custom agent from dispatcher and empty json object", target: restate("agent-alpha"), status: http.StatusOK,
			body:     `{}`,
			req:      PromptDispatchRequest{ChannelID: "ch-456", MessageID: "msg-456", Prompt: "hello alpha"},
			wantPath: "/ThreadSession-agent-alpha/ch-456/Enqueue", wantIdempotency: "prompt:ch-456:msg-456", wantStatus: "accepted", wantChannelID: "ch-456",
		},
		{
			name: "restate per-request agent override", target: restate("aerial"), status: http.StatusOK,
			body:     `{"status":"accepted","channel_id":"ch-789","message_id":"msg-789"}`,
			req:      PromptDispatchRequest{ChannelID: "ch-789", MessageID: "msg-789", Prompt: "hello beta", Agent: "agent-beta"},
			wantPath: "/ThreadSession-agent-beta/ch-789/Enqueue", wantIdempotency: "prompt:ch-789:msg-789", wantStatus: "accepted", wantChannelID: "ch-789",
		},
		{
			name: "restate missing message_id fails", target: restate(""),
			req:     PromptDispatchRequest{ChannelID: "ch-auto", Prompt: "missing msg id"},
			wantErr: "message_id cannot be empty for restate prompt dispatch", wantCode: 400,
		},
		{
			name: "restate missing channel_id fails", target: restate("aerial"),
			req: PromptDispatchRequest{Prompt: "no channel"}, wantErr: "channel_id cannot be empty", wantCode: 400,
		},
		{
			name: "restate error response message", target: restate("aerial"), status: http.StatusInternalServerError,
			body: `{"message":"something went wrong in restate"}`,
			req:  PromptDispatchRequest{ChannelID: "ch-err", MessageID: "msg-err", Prompt: "trigger err"}, wantPath: "/ThreadSession/ch-err/Enqueue",
			wantErr: "restate prompt dispatch error (500): something went wrong in restate",
		},
		{
			name: "restate bad request 400 is terminal", target: restate("aerial"), status: http.StatusBadRequest, body: `{"message":"invalid prompt"}`,
			req: PromptDispatchRequest{ChannelID: "ch-err-2", MessageID: "msg-err-2", Prompt: "trigger err 2"}, wantPath: "/ThreadSession/ch-err-2/Enqueue",
			wantErr: "restate prompt dispatch error (400): invalid prompt", wantCode: 400,
		},
		{
			name: "restate throttled 429 stays retryable", target: restate("aerial"), status: http.StatusTooManyRequests, body: `{"message":"slow down"}`,
			req: PromptDispatchRequest{ChannelID: "ch-429", MessageID: "msg-429", Prompt: "throttled"}, wantPath: "/ThreadSession/ch-429/Enqueue",
			wantErr: "restate prompt dispatch error (429): slow down",
		},
		{
			name: "restate not found 404 is terminal", target: restate("aerial"), status: http.StatusNotFound, body: `{"message":"service not found"}`,
			req: PromptDispatchRequest{ChannelID: "ch-404", MessageID: "msg-404", Prompt: "missing"}, wantPath: "/ThreadSession/ch-404/Enqueue",
			wantErr: "restate prompt dispatch error (404): service not found", wantCode: 404,
		},
		{
			name: "restate empty message 502 stays retryable", target: restate("aerial"), status: http.StatusBadGateway, body: `{}`,
			req: PromptDispatchRequest{ChannelID: "ch-err-empty", MessageID: "msg-err-empty", Prompt: "trigger empty 502"}, wantPath: "/ThreadSession/ch-err-empty/Enqueue",
			wantErr: "restate prompt dispatch returned HTTP 502:",
		},
		{
			name: "restate non-json error body stays retryable", target: restate("aerial"), status: http.StatusBadGateway, body: `bad gateway upstream`,
			req: PromptDispatchRequest{ChannelID: "ch-err-3", MessageID: "msg-err-3", Prompt: "trigger err 3"}, wantPath: "/ThreadSession/ch-err-3/Enqueue",
			wantErr: "failed to unmarshal error response",
		},
		{
			name: "restate invalid json on 200", target: restate("aerial"), status: http.StatusOK, body: `invalid-json`,
			req: PromptDispatchRequest{ChannelID: "ch-inv", MessageID: "msg-inv", Prompt: "inv"}, wantPath: "/ThreadSession/ch-inv/Enqueue",
			wantErr: "failed to unmarshal response data",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			disp, rec := newTargetDispatcher(t, tc.target, tc.status, tc.body)
			resp, err := disp.DispatchPrompt(context.Background(), tc.req)
			got := rec.snapshot()
			assertDispatchRecording(t, got, tc.wantPath, tc.wantIdempotency)
			assert.Equal(t, tc.wantCode, terminalCode(err), "terminal code (err %v)", err)
			if assertDispatchErr(t, err, tc.wantErr) {
				return
			}
			assert.Equal(t, tc.wantStatus, resp.Status, "resp = %+v", resp)
			assert.Equal(t, tc.wantChannelID, resp.ChannelID, "resp = %+v", resp)
			var sent PromptDispatchRequest
			require.NoError(t, json.Unmarshal(got.body, &sent), "decode sent body")
			assert.Equal(t, resp.ChannelID, sent.ChannelID, "sent channel id")
			assert.Equal(t, resp.MessageID, sent.MessageID, "sent message id")
			var raw map[string]any
			require.NoError(t, json.Unmarshal(got.body, &raw), "decode raw body")
			if tc.req.PromptContext == "" {
				_, present := raw["prompt_context"]
				assert.False(t, present, "empty prompt_context should be omitted")
			} else {
				assert.Equal(t, tc.req.PromptContext, raw["prompt_context"], "raw prompt_context wire key")
			}
		})
	}
}

func TestHTTPPromptDispatcherDispatch(t *testing.T) {
	t.Parallel()
	restate := func(agent string) dispatcherTarget {
		return dispatcherTarget{brain: "http://eri:8080", restate: dispatchServerURL, agent: agent}
	}
	hb := eriwire.BrainDispatchRequest{Source: "heartbeat", Prompt: "test"}
	tests := []struct {
		name            string
		target          dispatcherTarget
		status          int
		body            string
		req             eriwire.BrainDispatchRequest
		wantPath        string
		wantIdempotency string
		wantErr         string
		wantCode        int
		wantStatus      string
		wantDispatchID  string
	}{
		{name: "nil dispatcher returns error", target: nilDispatcher, req: hb, wantErr: "dispatcher is nil"},
		{name: "empty source returns error", target: restate("aerial"), req: eriwire.BrainDispatchRequest{Source: "  ", Prompt: "test"}, wantErr: "source cannot be", wantCode: 400},
		{name: "empty prompt returns error", target: restate("aerial"), req: eriwire.BrainDispatchRequest{Source: "heartbeat", Prompt: " "}, wantErr: "prompt cannot", wantCode: 400},
		{
			name: "restate default session_id", target: restate("aerial"), status: http.StatusOK, body: `{"status":"accepted","dispatch_id":"disp-1"}`,
			req:      eriwire.BrainDispatchRequest{ID: "disp-1", Source: "heartbeat", SessionID: "sess-custom", Prompt: "check something"},
			wantPath: "/DispatchSession/sess-custom/Enqueue", wantIdempotency: "disp-1", wantStatus: "accepted", wantDispatchID: "disp-1",
		},
		{
			name: "restate fallback session key from id agent-alpha", target: restate("agent-alpha"), status: http.StatusOK, body: `{}`,
			req:      eriwire.BrainDispatchRequest{ID: "disp-2", Source: "vanadis", Prompt: "build chunk"},
			wantPath: "/DispatchSession-agent-alpha/dispatch-disp-2/Enqueue", wantIdempotency: "disp-2", wantStatus: "accepted", wantDispatchID: "disp-2",
		},
		{
			name: "restate per-request agent override", target: restate("aerial"), status: http.StatusOK, body: `{"status":"accepted","dispatch_id":"disp-3"}`,
			req:      eriwire.BrainDispatchRequest{ID: "disp-3", Source: "heartbeat", Prompt: "build chunk override", Agent: "agent-beta"},
			wantPath: "/DispatchSession-agent-beta/dispatch-disp-3/Enqueue", wantIdempotency: "disp-3", wantStatus: "accepted", wantDispatchID: "disp-3",
		},
		{
			name:    "restate missing id fails",
			target:  restate("aerial"),
			req:     eriwire.BrainDispatchRequest{Source: "heartbeat", Prompt: "missing id"},
			wantErr: "id cannot be empty for restate dispatch", wantCode: 400,
		},
		{
			name: "restate forwards full typed brain dispatch request", target: restate("aerial"), status: http.StatusOK, body: `{"status":"accepted","dispatch_id":"disp-vanadis"}`,
			req: eriwire.BrainDispatchRequest{
				ID: "disp-vanadis", Source: "vanadis", SessionID: "sess-v",
				Prompt: "build chunk 1", VanadisBuildID: "build-1", VanadisChunkID: "chunk-1",
			},
			wantPath: "/DispatchSession/sess-v/Enqueue", wantIdempotency: "disp-vanadis", wantStatus: "accepted", wantDispatchID: "disp-vanadis",
		},
		{
			name: "restate conflict error", target: restate("aerial"), status: http.StatusConflict, body: `{"message":"active turn running"}`,
			req:      eriwire.BrainDispatchRequest{ID: "disp-conflict", Source: "heartbeat", Prompt: "conflict test"},
			wantPath: "/DispatchSession/dispatch-disp-conflict/Enqueue", wantIdempotency: "disp-conflict",
			wantErr: "restate dispatch error (409): active turn running", wantCode: 412,
		},
		{
			name: "restate invalid json on 200", target: restate("aerial"), status: http.StatusOK, body: `not-json`,
			req:      eriwire.BrainDispatchRequest{ID: "disp-bad-json", Source: "heartbeat", Prompt: "bad json"},
			wantPath: "/DispatchSession/dispatch-disp-bad-json/Enqueue", wantIdempotency: "disp-bad-json",
			wantErr: "failed to unmarshal response data",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			disp, rec := newTargetDispatcher(t, tc.target, tc.status, tc.body)
			resp, err := disp.Dispatch(context.Background(), tc.req)
			assertDispatchRecording(t, rec.snapshot(), tc.wantPath, tc.wantIdempotency)
			assert.Equal(t, tc.wantCode, terminalCode(err), "terminal code (err %v)", err)
			if assertDispatchErr(t, err, tc.wantErr) {
				return
			}
			assert.Equal(t, tc.wantStatus, resp.Status)
			if tc.wantDispatchID != "" {
				assert.Equal(t, tc.wantDispatchID, resp.DispatchID, "resp.DispatchID")
			}
			if tc.req.VanadisBuildID != "" {
				var sentReq eriwire.BrainDispatchRequest
				require.NoError(t, json.Unmarshal(rec.snapshot().body, &sentReq), "decode sent body")
				assert.Equal(t, tc.req.VanadisBuildID, sentReq.VanadisBuildID, "sent vanadis build id")
				assert.Equal(t, tc.req.VanadisChunkID, sentReq.VanadisChunkID, "sent vanadis chunk id")
			}
		})
	}
}

func TestNewHTTPPromptDispatcher(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		brainURL    string
		restateOpts []string
		wantPanic   bool
		wantBrain   string
		wantRestate string
		wantAgent   string
	}{
		{name: "empty URL panics", brainURL: "   ", wantPanic: true},
		{name: "brain only defaults agent", brainURL: " http://eri:8080 ", wantBrain: "http://eri:8080", wantAgent: "aerial"},
		{
			name: "restate opts trimmed", brainURL: "http://eri:8080", restateOpts: []string{"http://restate:8080/", "agent-alpha"},
			wantBrain: "http://eri:8080", wantRestate: "http://restate:8080", wantAgent: "agent-alpha",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			defer func() {
				r := recover()
				assert.Equal(t, tc.wantPanic, r != nil, "recover() = %v, wantPanic %v", r, tc.wantPanic)
			}()
			d := NewHTTPPromptDispatcher(tc.brainURL, tc.restateOpts...)
			assert.Equal(t, tc.wantBrain, d.brainURL, "brainURL")
			assert.Equal(t, tc.wantRestate, d.restateURL, "restateURL")
			assert.Equal(t, tc.wantAgent, d.agentName, "agentName")
		})
	}
}

func TestServiceNameHelpers(t *testing.T) {
	t.Parallel()
	tests := []struct {
		agent        string
		wantThread   string
		wantDispatch string
	}{
		{"", "ThreadSession", "DispatchSession"},
		{"agent-alpha", "ThreadSession-agent-alpha", "DispatchSession-agent-alpha"},
	}
	for _, tc := range tests {
		t.Run("agent_"+tc.agent, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.wantThread, ThreadSessionServiceName(tc.agent), "ThreadSessionServiceName(%q)", tc.agent)
			assert.Equal(t, tc.wantDispatch, DispatchSessionServiceName(tc.agent), "DispatchSessionServiceName(%q)", tc.agent)
		})
	}
}

func TestRestateRequestError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		err     error
		wantErr string
	}{
		{name: "url parse error", err: &url.Error{Op: "parse", URL: "http://bad host", Err: errors.New("invalid character in host name")}, wantErr: `failed to create http request: parse "http://bad host": invalid character in host name`},
		{name: "transport error", err: &url.Error{Op: "Post", URL: "http://restate:8080", Err: errors.New("connection refused")}, wantErr: `dispatch failed: Post "http://restate:8080": connection refused`},
		{name: "read error", err: errors.New("simulated read failure"), wantErr: "failed to read response body: simulated read failure"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := restateRequestError("dispatch", tc.err)
			assert.Equal(t, tc.wantErr, got.Error())
			if !strings.HasPrefix(tc.wantErr, "restate ") {
				assert.ErrorIs(t, got, tc.err, "restateRequestError() does not wrap %v", tc.err)
			}
		})
	}
}

// recordedParent starts and ends a span on its own in-memory recorder and returns a context
// carrying it plus the trace id the recorder saw.
func recordedParent(t *testing.T) (context.Context, string) {
	t.Helper()
	sr := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sr))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	ctx, span := tp.Tracer("test").Start(context.Background(), "parent")
	span.End()
	return ctx, sr.Ended()[0].SpanContext().TraceID().String()
}

type traceFireTestCase struct {
	name         string
	scheduleType string
	scheduleID   string
	withParent   bool
	dispatchErr  error
	wantStatus   codes.Code
}

func findSpanBySpanID(spanID trace.SpanID) sdktrace.ReadOnlySpan {
	for _, s := range spanRecorder.Ended() {
		if s.SpanContext().SpanID() == spanID {
			return s
		}
	}
	return nil
}

func assertSpanStatusAndAttrs(t *testing.T, span sdktrace.ReadOnlySpan, tc traceFireTestCase) {
	t.Helper()
	assert.Equal(t, tc.wantStatus, span.Status().Code, "status = %+v", span.Status())
	if tc.wantStatus == codes.Error {
		assert.Equal(t, "dispatch failed", span.Status().Description, "want generic description")
	}
	attrs := map[string]string{}
	for _, kv := range span.Attributes() {
		attrs[string(kv.Key)] = kv.Value.String()
	}
	want := map[string]string{"haro.schedule.type": tc.scheduleType, "haro.schedule.id": tc.scheduleID}
	assert.Equal(t, want, attrs, "attributes")
}

func runTraceFireCase(t *testing.T, tc traceFireTestCase) {
	t.Helper()
	parentCtx, parentTraceID := recordedParent(t)
	ctx := context.Background()
	if tc.withParent {
		ctx = parentCtx
	}
	var dispatchSC trace.SpanContext
	_, err := TraceFire(ctx, tc.scheduleType, tc.scheduleID, func(ctx context.Context) (eriwire.DispatchEnqueueResponse, error) {
		dispatchSC = trace.SpanContextFromContext(ctx)
		return eriwire.DispatchEnqueueResponse{}, tc.dispatchErr
	})
	require.ErrorIs(t, err, tc.dispatchErr)
	span := findSpanBySpanID(dispatchSC.SpanID())
	require.NotNil(t, span, "fire span was not recorded")
	assert.Equal(t, "haro.fire "+tc.scheduleType, span.Name(), "span name")
	assert.Equal(t, trace.SpanKindProducer, span.SpanKind(), "span kind")

	assert.Equal(t, tc.withParent, span.SpanContext().TraceID().String() == parentTraceID, "trace id = %s, parent %s, want continues=%v", span.SpanContext().TraceID(), parentTraceID, tc.withParent)
	assertSpanStatusAndAttrs(t, span, tc)
}

func TestTraceFire(t *testing.T) {
	t.Parallel()
	tests := []traceFireTestCase{
		{name: "cron fire roots a trace", scheduleType: "cron", scheduleID: "cron-1", wantStatus: codes.Unset},
		{name: "event trigger continues the webhook trace", scheduleType: "event_watch", scheduleID: "trig-1", withParent: true, wantStatus: codes.Unset},
		{name: "dispatch failure marks the span without error text", scheduleType: "heartbeat", scheduleID: "hb-1", dispatchErr: errors.New("brain /dispatch returned HTTP 500: secret prompt echo"), wantStatus: codes.Error},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runTraceFireCase(t, tc)
		})
	}
}
