package ericlient

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/restateingresstest"
)

// eriClosedURL returns the URL of an httptest server that is already closed,
// so dialing it fails with connection refused on loopback.
func eriClosedURL(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	return srv.URL
}

// requireErrText asserts err is nil when want is empty, else that its text
// contains want.
func requireErrText(t *testing.T, err error, want string) {
	t.Helper()
	if want == "" {
		require.NoError(t, err)
		return
	}
	require.ErrorContains(t, err, want)
}

func TestServiceNaming(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		agent      string
		wantThread string
		wantDisp   string
	}{
		{name: "empty defaults to aerial", agent: "", wantThread: "ThreadSession", wantDisp: "DispatchSession"},
		{name: "aerial explicit", agent: "aerial", wantThread: "ThreadSession", wantDisp: "DispatchSession"},
		{name: "agent-alpha lowercase", agent: "agent-alpha", wantThread: "ThreadSession-agent-alpha", wantDisp: "DispatchSession-agent-alpha"},
		{name: "agent-beta uppercase trimmed", agent: "  Agent-Beta  ", wantThread: "ThreadSession-agent-beta", wantDisp: "DispatchSession-agent-beta"},
		{name: "unsafe characters fallback", agent: "bad/agent@name!", wantThread: "ThreadSession", wantDisp: "DispatchSession"},
		{name: "safe hyphens and underscores", agent: "bot-1_test", wantThread: "ThreadSession-bot-1_test", wantDisp: "DispatchSession-bot-1_test"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.wantThread, ThreadSessionServiceName(tc.agent), "ThreadSessionServiceName(%q)", tc.agent)
			assert.Equal(t, tc.wantDisp, DispatchSessionServiceName(tc.agent), "DispatchSessionServiceName(%q)", tc.agent)
		})
	}
}

// mockDeliverer is a plain deliverer with no agent-routing capabilities; the
// fakes that embed it add them and record the last direct message.
type mockDeliverer struct {
	err         error
	lastChannel string
	lastContent string
}

var errBoom = errors.New("boom")

// deliveryRecorder is implemented by the fake deliverers.
type deliveryRecorder interface{ delivered() string }

// restateClientFake starts a recording Restate ingress and a recording eri,
// both replying status and body on path (other paths reply 200 with no body).
func restateClientFake(t *testing.T, path string, status int, body string) (ingress, eri *restateingresstest.Server) {
	t.Helper()
	routes := map[string]restateingresstest.Response{path: {Status: status, Body: body}}
	ingress, eri = restateingresstest.New(t), restateingresstest.New(t)
	ingress.Routes, eri.Routes = routes, routes
	return ingress, eri
}

// restateClientURLs picks the URLs a row configures: restateURL overrides the
// fake ingress, noRestate and noEri leave that URL empty.
func restateClientURLs(ingress, eri *restateingresstest.Server, noRestate, noEri bool, restateURL string) (string, string) {
	if restateURL == "" && !noRestate {
		restateURL = ingress.URL()
	}
	eriURL := ""
	if !noEri {
		eriURL = eri.URL()
	}
	return restateURL, eriURL
}

// restateClientCalls lists both fakes' requests as "restate <path>
// key=<Idempotency-Key>" and "eri <path>", ingress first.
func restateClientCalls(ingress, eri *restateingresstest.Server) []string {
	ingressCalls, eriCalls := ingress.Calls(), eri.Calls()
	if len(ingressCalls)+len(eriCalls) == 0 {
		return nil
	}
	calls := make([]string, 0, len(ingressCalls)+len(eriCalls))
	for _, c := range ingressCalls {
		calls = append(calls, fmt.Sprintf("restate %s key=%s", c.Path, c.IdempotencyKey))
	}
	for _, c := range eriCalls {
		calls = append(calls, "eri "+c.Path)
	}
	return calls
}

func TestRestateEriClient_Dispatch(t *testing.T) {
	t.Parallel()
	closedURL := eriClosedURL(t)
	accepted := `{"status":"accepted","dispatch_id":"d1"}`
	d1 := eriwire.BrainDispatchRequest{ID: "d1", Source: "test"}
	tests := []struct {
		name       string
		noRestate  bool
		noEri      bool
		restateURL string
		req        eriwire.BrainDispatchRequest
		path       string
		status     int
		body       string
		wantErr    string
		wantCalls  []string
	}{
		{
			name: "restate accepted on the chunk session", req: eriwire.BrainDispatchRequest{ID: "d1", VanadisChunkID: "c1", Source: "test"}, path: "/DispatchSession/vanadis-c1/Enqueue", body: accepted,
			wantCalls: []string{"restate /DispatchSession/vanadis-c1/Enqueue key=d1"},
		},
		{
			name: "request agent picks the agent session", req: eriwire.BrainDispatchRequest{ID: "d1", Agent: "agent-alpha", VanadisChunkID: "c1", Source: "test"},
			path: "/DispatchSession-agent-alpha/vanadis-c1/Enqueue", body: accepted, wantCalls: []string{"restate /DispatchSession-agent-alpha/vanadis-c1/Enqueue key=d1"},
		},
		{
			name: "skipped active maps to dispatch active", req: d1, path: "/DispatchSession/dispatch-d1/Enqueue", body: `{"status":"skipped_active"}`,
			wantErr: eriwire.ErrDispatchActive.Error(), wantCalls: []string{"restate /DispatchSession/dispatch-d1/Enqueue key=d1"},
		},
		{
			name: "unknown status is rejected", req: d1, path: "/DispatchSession/dispatch-d1/Enqueue", body: `{"status":"rejected"}`,
			wantErr: `restate rejected dispatch "d1" (status "rejected")`, wantCalls: []string{"restate /DispatchSession/dispatch-d1/Enqueue key=d1"},
		},
		{
			name: "http 500 carries the message field", req: d1, path: "/DispatchSession/dispatch-d1/Enqueue", status: 500, body: `{"message":"actor busy"}`,
			wantErr: "restate dispatch error (500): actor busy", wantCalls: []string{"restate /DispatchSession/dispatch-d1/Enqueue key=d1"},
		},
		{
			name: "http 500 empty message falls back to status text", req: d1, path: "/DispatchSession/dispatch-d1/Enqueue", status: 500, body: `{}`,
			wantErr: "restate dispatch returned HTTP 500:", wantCalls: []string{"restate /DispatchSession/dispatch-d1/Enqueue key=d1"},
		},
		{
			name: "http 400 carries the message field", req: d1, path: "/DispatchSession/dispatch-d1/Enqueue", status: 400, body: `{"message":"invalid payload"}`,
			wantErr: "restate dispatch error (400): invalid payload", wantCalls: []string{"restate /DispatchSession/dispatch-d1/Enqueue key=d1"},
		},
		{
			name: "http 502 non json surfaces as transport/decode failure", req: d1, path: "/DispatchSession/dispatch-d1/Enqueue", status: 502, body: "raw text gateway error",
			wantErr: "dispatch failed: ", wantCalls: []string{"restate /DispatchSession/dispatch-d1/Enqueue key=d1"},
		},
		{
			name: "malformed json reply errors", req: d1, path: "/DispatchSession/dispatch-d1/Enqueue", body: "{invalid-json",
			wantErr: "dispatch failed: ", wantCalls: []string{"restate /DispatchSession/dispatch-d1/Enqueue key=d1"},
		},
		{name: "bad restate url fails building the request", restateURL: "http://127.0.0.1:0\nbad", req: d1, wantErr: "dispatch failed: "},
		{name: "unreachable restate fails", restateURL: closedURL, req: d1, wantErr: "dispatch failed: "},
		{name: "no restate url errors", noRestate: true, req: d1, wantErr: "restate url not configured"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ingress, eri := restateClientFake(t, tc.path, tc.status, tc.body)
			restateURL, eriURL := restateClientURLs(ingress, eri, tc.noRestate, tc.noEri, tc.restateURL)
			err := NewRestateEriClient(restateURL, eriURL, "aerial", nil, nil).Dispatch(context.Background(), tc.req)
			requireErrText(t, err, tc.wantErr)
			assert.Equal(t, tc.wantCalls, restateClientCalls(ingress, eri))
		})
	}
}

func TestRestateEriClient_DispatchAccepted(t *testing.T) {
	t.Parallel()
	accepted := `{"status":"accepted","dispatch_id":"d1"}`
	d1 := eriwire.BrainDispatchRequest{ID: "d1", Source: "test"}
	const path = "/DispatchSession/dispatch-d1/Enqueue"
	tests := []struct {
		name      string
		noRestate bool
		req       eriwire.BrainDispatchRequest
		path      string
		body      string
		wantErr   string
		wantCalls []string
	}{
		{name: "accepted with dispatch id", req: d1, path: path, body: accepted, wantCalls: []string{"restate " + path + " key=d1"}},
		{name: "already exists with message id", req: d1, path: path, body: `{"status":"already_exists","message_id":"d1"}`, wantCalls: []string{"restate " + path + " key=d1"}},
		{
			name: "skipped active maps to dispatch active", req: d1, path: path, body: `{"status":"skipped_active"}`, wantErr: eriwire.ErrDispatchActive.Error(),
			wantCalls: []string{"restate " + path + " key=d1"},
		},
		{
			name: "mismatched identity errors", req: d1, path: path, body: `{"status":"accepted","dispatch_id":"other"}`,
			wantErr: `restate did not accept dispatch "d1" (status "accepted", identity "other")`, wantCalls: []string{"restate " + path + " key=d1"},
		},
		{name: "empty object reply errors", req: d1, path: path, body: `{}`, wantErr: `restate did not accept dispatch "d1" (status "", identity "")`, wantCalls: []string{"restate " + path + " key=d1"}},
		{name: "no restate url errors", noRestate: true, req: d1, wantErr: "restate url not configured"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ingress, eri := restateClientFake(t, tc.path, 0, tc.body)
			restateURL, eriURL := restateClientURLs(ingress, eri, tc.noRestate, false, "")
			err := NewRestateEriClient(restateURL, eriURL, "aerial", nil, nil).DispatchAccepted(context.Background(), tc.req)
			requireErrText(t, err, tc.wantErr)
			assert.Equal(t, tc.wantCalls, restateClientCalls(ingress, eri))
		})
	}
}

func TestRestateEriClient_CancelDispatch(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		noRestate bool
		noEri     bool
		chunkID   string
		path      string
		wantErr   string
		wantCalls []string
	}{
		{name: "restate cancels the chunk session", chunkID: "c1", path: "/DispatchSession/vanadis-c1/Cancel", wantCalls: []string{"restate /DispatchSession/vanadis-c1/Cancel key="}},
		{name: "blank chunk is a noop", chunkID: " "},
		{name: "no restate url errors", noRestate: true, chunkID: "c1", wantErr: "restate url not configured"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ingress, eri := restateClientFake(t, tc.path, 0, `{"status":"ok"}`)
			restateURL, eriURL := restateClientURLs(ingress, eri, tc.noRestate, tc.noEri, "")
			requireErrText(t, NewRestateEriClient(restateURL, eriURL, "aerial", nil, nil).CancelDispatch(context.Background(), tc.chunkID), tc.wantErr)
			assert.Equal(t, tc.wantCalls, restateClientCalls(ingress, eri))
		})
	}
}

func TestRestateEriClient_PromptKeyed(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		noRestate bool
		thread    string
		prompt    string
		key       string
		path      string
		wantErr   string
		wantCalls []string
	}{
		{
			name: "restate enqueues on the thread session with occurrence key", thread: "th-1", prompt: "hello world", key: "occ-1", path: "/ThreadSession/th-1/Enqueue",
			wantCalls: []string{"restate /ThreadSession/th-1/Enqueue key=prompt:th-1:" + deterministicPromptMessageID("th-1", "occ-1")},
		},
		{name: "blank thread is a noop", thread: " ", prompt: "hello", key: "occ-1"},
		{name: "blank prompt is a noop", thread: "th-1", prompt: " ", key: "occ-1"},
		{name: "blank key errors", thread: "th-1", prompt: "hello", key: " ", wantErr: "prompt idempotency key is required"},
		{name: "no restate url errors", noRestate: true, thread: "th-1", prompt: "hello", key: "occ-1", wantErr: "restate url not configured"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ingress, eri := restateClientFake(t, tc.path, 0, `{"status":"accepted"}`)
			restateURL, eriURL := restateClientURLs(ingress, eri, tc.noRestate, false, "")
			requireErrText(t, NewRestateEriClient(restateURL, eriURL, "aerial", nil, nil).PromptKeyed(context.Background(), tc.thread, tc.prompt, tc.key), tc.wantErr)
			assert.Equal(t, tc.wantCalls, restateClientCalls(ingress, eri))
		})
	}

	t.Run("distinct keys produce distinct headers and message ids while same key replays identically", func(t *testing.T) {
		t.Parallel()
		ingress, eri := restateClientFake(t, "/ThreadSession/th-1/Enqueue", 0, `{"status":"accepted"}`)
		client := NewRestateEriClient(ingress.URL(), eri.URL(), "aerial", nil, nil)
		require.NoError(t, client.PromptKeyed(context.Background(), "th-1", "identical banner", "occ-1"))
		require.NoError(t, client.PromptKeyed(context.Background(), "th-1", "identical banner", "occ-1"))
		require.NoError(t, client.PromptKeyed(context.Background(), "th-1", "identical banner", "occ-2"))
		calls := ingress.Calls()
		require.Len(t, calls, 3)
		assert.Equal(t, calls[0].IdempotencyKey, calls[1].IdempotencyKey)
		assert.Equal(t, string(calls[0].Body), string(calls[1].Body))
		assert.NotEqual(t, calls[0].IdempotencyKey, calls[2].IdempotencyKey)
		assert.NotEqual(t, string(calls[0].Body), string(calls[2].Body))
	})
}

func TestRestateEriClient_PromptKeyedWithContext(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		noRestate bool
		thread    string
		prompt    string
		promptCtx string
		key       string
		path      string
		wantErr   string
		wantCalls []string
		wantBody  string
	}{
		{
			name:      "sends prompt and prompt_context separately",
			thread:    "th-1",
			prompt:    "concise summary",
			promptCtx: "  verbose directive and logs  ",
			key:       "occ-ctx-1",
			path:      "/ThreadSession/th-1/Enqueue",
			wantCalls: []string{"restate /ThreadSession/th-1/Enqueue key=prompt:th-1:" + deterministicPromptMessageID("th-1", "occ-ctx-1")},
			wantBody:  `{"channel_id":"th-1","prompt":"concise summary","prompt_context":"verbose directive and logs","message_id":"` + deterministicPromptMessageID("th-1", "occ-ctx-1") + `"}`,
		},
		{
			name:      "omits prompt_context when empty or whitespace",
			thread:    "th-1",
			prompt:    "concise summary",
			promptCtx: "   ",
			key:       "occ-ctx-2",
			path:      "/ThreadSession/th-1/Enqueue",
			wantCalls: []string{"restate /ThreadSession/th-1/Enqueue key=prompt:th-1:" + deterministicPromptMessageID("th-1", "occ-ctx-2")},
			wantBody:  `{"channel_id":"th-1","prompt":"concise summary","message_id":"` + deterministicPromptMessageID("th-1", "occ-ctx-2") + `"}`,
		},
		{name: "blank thread is a noop", thread: " ", prompt: "hello", promptCtx: "ctx", key: "occ-1"},
		{name: "blank prompt is a noop", thread: "th-1", prompt: " ", promptCtx: "ctx", key: "occ-1"},
		{name: "blank key errors", thread: "th-1", prompt: "hello", promptCtx: "ctx", key: " ", wantErr: "prompt idempotency key is required"},
		{name: "no restate url errors", noRestate: true, thread: "th-1", prompt: "hello", promptCtx: "ctx", key: "occ-1", wantErr: "restate url not configured"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ingress, eri := restateClientFake(t, tc.path, 0, `{"status":"accepted"}`)
			restateURL, eriURL := restateClientURLs(ingress, eri, tc.noRestate, false, "")
			requireErrText(t, NewRestateEriClient(restateURL, eriURL, "aerial", nil, nil).PromptKeyedWithContext(context.Background(), tc.thread, tc.prompt, tc.promptCtx, tc.key), tc.wantErr)
			assert.Equal(t, tc.wantCalls, restateClientCalls(ingress, eri))
			if tc.wantBody != "" {
				calls := ingress.Calls()
				require.Len(t, calls, 1)
				assert.JSONEq(t, tc.wantBody, string(calls[0].Body))
				if tc.promptCtx == "   " {
					assert.NotContains(t, string(calls[0].Body), `"prompt_context"`)
				}
			}
		})
	}
}

func TestRestateEriClient_Prompt(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		noRestate bool
		noEri     bool
		thread    string
		prompt    string
		path      string
		wantErr   string
		wantCalls []string
	}{
		{
			name: "restate enqueues on the thread session", thread: "th-1", prompt: "hello world", path: "/ThreadSession/th-1/Enqueue",
			wantCalls: []string{"restate /ThreadSession/th-1/Enqueue key=prompt:th-1:vanadis-prompt-83e7044d26ed4a0c7faf9d30d9d2089e"},
		},
		{name: "blank thread and prompt is a noop", thread: " ", prompt: " "},
		{name: "no restate url errors", noRestate: true, thread: "th-1", prompt: "hello", wantErr: "restate url not configured"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ingress, eri := restateClientFake(t, tc.path, 0, `{"status":"accepted"}`)
			restateURL, eriURL := restateClientURLs(ingress, eri, tc.noRestate, tc.noEri, "")
			requireErrText(t, NewRestateEriClient(restateURL, eriURL, "aerial", nil, nil).Prompt(context.Background(), tc.thread, tc.prompt), tc.wantErr)
			assert.Equal(t, tc.wantCalls, restateClientCalls(ingress, eri))
		})
	}
}

// The widget and message tables set Discord auth with SetDiscordAuth, so the
// DISCORD_TOKEN the constructor reads from the process env never matters.

func TestRestateEriClient_DispatchStatus(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		nilClient bool
		noRestate bool
		chunkID   string
		status    int
		body      string
		want      DispatchSessionStatus
		wantErr   string
		wantCalls []string
	}{
		{
			name:      "active and pending items returned",
			chunkID:   "c1",
			body:      `{"active":{"item_ids":["d1"]},"pending":["d2"]}`,
			want:      DispatchSessionStatus{Active: true, ItemIDs: []string{"d1", "d2"}},
			wantCalls: []string{"restate /DispatchSession/vanadis-c1/Status key="},
		},
		{
			name:      "idle session",
			chunkID:   "c1",
			body:      `{"active":null,"pending":[]}`,
			want:      DispatchSessionStatus{},
			wantCalls: []string{"restate /DispatchSession/vanadis-c1/Status key="},
		},
		{name: "blank chunk id is a noop", chunkID: " ", body: `{}`},
		{name: "nil client errors", nilClient: true, chunkID: "c1", wantErr: "restate eri client is nil"},
		{name: "no restate url errors", noRestate: true, chunkID: "c1", wantErr: "restate url not configured"},
		{
			name:      "restate error propagates",
			chunkID:   "c1",
			status:    http.StatusBadGateway,
			body:      `{"message":"upstream down"}`,
			wantErr:   "restate dispatch status error (502)",
			wantCalls: []string{"restate /DispatchSession/vanadis-c1/Status key="},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ingress, eri := restateClientFake(t, "/DispatchSession/vanadis-c1/Status", tc.status, tc.body)
			restateURL, eriURL := restateClientURLs(ingress, eri, tc.noRestate, false, "")
			var client *RestateEriClient
			if !tc.nilClient {
				client = NewRestateEriClient(restateURL, eriURL, "aerial", nil, nil)
			}
			got, err := client.DispatchStatus(context.Background(), tc.chunkID)
			requireErrText(t, err, tc.wantErr)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.wantCalls, restateClientCalls(ingress, eri))
			if len(tc.wantCalls) > 0 {
				calls := ingress.Calls()
				require.Len(t, calls, 1)
				assert.Empty(t, calls[0].Body)
			}
		})
	}
}

func errorDeliverer(err error) *agentDeliverer {
	d := &agentDeliverer{}
	d.err = err
	return d
}

func TestRestateEriClient_Message(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		auth          bool
		noRestate     bool
		noEri         bool
		deliverer     StatusWidgetDeliverer
		channel       string
		wantErr       string
		wantDelivered string
		wantCalls     []string
	}{
		{name: "plain deliverer fails without agent routing", auth: true, deliverer: &mockDeliverer{}, channel: "ch-1", wantErr: "direct message delivery is unconfigured"},
		{name: "agent deliverer routes through the client agent", auth: true, deliverer: &agentDeliverer{}, channel: "ch-1", wantDelivered: "aerial ch-1 test content"},
		{name: "deliverer error propagates", auth: true, deliverer: errorDeliverer(errBoom), channel: "ch-1", wantErr: "boom", wantDelivered: "aerial ch-1 test content"},
		{name: "missing auth errors", deliverer: &mockDeliverer{}, channel: "ch-1", wantErr: "direct message delivery is unconfigured"},
		{name: "missing restate url errors", auth: true, noRestate: true, deliverer: &mockDeliverer{}, channel: "ch-1", wantErr: "restate url not configured"},
		{name: "no deliverer errors", auth: true, channel: "ch-1", wantErr: "direct message delivery is unconfigured"},
		{name: "blank channel is a noop", auth: true, channel: " "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ingress, eri := restateClientFake(t, "/discord/message", 0, `{"status":"ok"}`)
			restateURL, eriURL := restateClientURLs(ingress, eri, tc.noRestate, tc.noEri, "")
			client := NewRestateEriClient(restateURL, eriURL, "aerial", nil, nil, tc.deliverer)
			client.SetDiscordAuth(tc.auth)
			requireErrText(t, client.Message(context.Background(), tc.channel, "test content"), tc.wantErr)
			delivered := ""
			if rec, ok := tc.deliverer.(deliveryRecorder); ok {
				delivered = rec.delivered()
			}
			assert.Equal(t, tc.wantDelivered, delivered)
			assert.Equal(t, tc.wantCalls, restateClientCalls(ingress, eri))
		})
	}
}

func TestRestateEriClient_NilReceiver(t *testing.T) {
	t.Parallel()

	var nilClient *RestateEriClient
	ctx := context.Background()

	assert.Error(t, nilClient.Dispatch(ctx, eriwire.BrainDispatchRequest{}), "expected error on nil client Dispatch")
	assert.Error(t, nilClient.DispatchAccepted(ctx, eriwire.BrainDispatchRequest{}), "expected error on nil client DispatchAccepted")
	assert.Error(t, nilClient.CancelDispatch(ctx, "c1"), "expected error on nil client CancelDispatch")
	assert.Error(t, nilClient.Prompt(ctx, "th1", "p"), "expected error on nil client Prompt")
	assert.Error(t, nilClient.PromptKeyed(ctx, "th1", "p", "k"), "expected error on nil client PromptKeyed")
	assert.Error(t, nilClient.PromptKeyedWithContext(ctx, "th1", "p", "ctx", "k"), "expected error on nil client PromptKeyedWithContext")
	assert.Error(t, nilClient.Message(ctx, "ch1", "m"), "expected error on nil client Message")
	assert.Error(t, nilClient.MessageAgent(ctx, "a", "ch1", "m"), "expected error on nil client MessageAgent")
	got, err := nilClient.ResolveBuildThread(ctx, "a", " ch1 ", "t")
	assert.NoError(t, err, "nil client ResolveBuildThread")
	assert.Equal(t, "ch1", got, "expected nil client ResolveBuildThread to return trimmed channel")
	_, err = nilClient.ClaimChecklistHandoff(ctx, "th1", "b1")
	assert.Error(t, err, "expected error on nil client ClaimChecklistHandoff")
}

func TestRestateEriClient_ClaimChecklistHandoff(t *testing.T) {
	t.Parallel()
	started := time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC)
	claimedBody := `{"claimed":true,"channel_id":"th-1","message_id":"1576669280727077027","items":["Step 1","Step 2"],"started_at":"2026-11-20T09:00:00Z"}`
	tests := []struct {
		name      string
		agentCtx  string
		threadID  string
		buildID   string
		noRestate bool
		status    int
		body      string
		wantResp  cardwire.ClaimChecklistHandoffResponse
		wantErr   string
		wantCalls []string
		wantReq   string
	}{
		{
			name:     "claims handoff for default agent",
			threadID: "th-1",
			buildID:  "b-1",
			status:   http.StatusOK,
			body:     claimedBody,
			wantResp: cardwire.ClaimChecklistHandoffResponse{
				Claimed: true, ChannelID: "th-1", MessageID: "1576669280727077027",
				Items: []string{"Step 1", "Step 2"}, StartedAt: started,
			},
			wantCalls: []string{"restate /ThreadSession/th-1/ClaimChecklistHandoff key=handoff:b-1"},
			wantReq:   `{"build_id":"b-1"}`,
		},
		{
			name:      "uses agent from context",
			agentCtx:  "calibarn",
			threadID:  "th-2",
			buildID:   "b-2",
			status:    http.StatusOK,
			body:      `{"claimed":false}`,
			wantResp:  cardwire.ClaimChecklistHandoffResponse{Claimed: false},
			wantCalls: []string{"restate /ThreadSession-calibarn/th-2/ClaimChecklistHandoff key=handoff:b-2"},
			wantReq:   `{"build_id":"b-2"}`,
		},
		{
			name:      "empty object response returns zero response",
			threadID:  "th-1",
			buildID:   "b-3",
			status:    http.StatusOK,
			body:      `{}`,
			wantCalls: []string{"restate /ThreadSession/th-1/ClaimChecklistHandoff key=handoff:b-3"},
		},
		{name: "blank thread id is a noop", threadID: " ", buildID: "b-1"},
		{name: "blank build id is a noop", threadID: "th-1", buildID: " "},
		{name: "missing restate url errors", threadID: "th-1", buildID: "b-1", noRestate: true, wantErr: "restate url not configured"},
		{
			name:      "restate error propagates",
			threadID:  "th-1",
			buildID:   "b-err",
			status:    http.StatusBadRequest,
			body:      `{"message":"bad build_id"}`,
			wantErr:   "restate claim checklist handoff error (400): bad build_id",
			wantCalls: []string{"restate /ThreadSession/th-1/ClaimChecklistHandoff key=handoff:b-err"},
		},
		{
			name:      "invalid json errors",
			threadID:  "th-1",
			buildID:   "b-bad-json",
			status:    http.StatusOK,
			body:      "{not-json",
			wantErr:   "claim checklist handoff failed:",
			wantCalls: []string{"restate /ThreadSession/th-1/ClaimChecklistHandoff key=handoff:b-bad-json"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := "/ThreadSession/th-1/ClaimChecklistHandoff"
			if tc.agentCtx != "" {
				path = "/ThreadSession-" + tc.agentCtx + "/" + tc.threadID + "/ClaimChecklistHandoff"
			}
			ingress, eri := restateClientFake(t, path, tc.status, tc.body)
			restateURL, eriURL := restateClientURLs(ingress, eri, tc.noRestate, false, "")
			client := NewRestateEriClient(restateURL, eriURL, "aerial", nil, nil)
			ctx := context.Background()
			if tc.agentCtx != "" {
				ctx = WithAgent(ctx, tc.agentCtx)
			}
			got, err := client.ClaimChecklistHandoff(ctx, tc.threadID, tc.buildID)
			requireErrText(t, err, tc.wantErr)
			assert.Equal(t, tc.wantResp, got)
			assert.Equal(t, tc.wantCalls, restateClientCalls(ingress, eri))
			if tc.wantReq != "" {
				calls := ingress.Calls()
				require.Len(t, calls, 1)
				assert.JSONEq(t, tc.wantReq, string(calls[0].Body))
			}
		})
	}
}

type threadResolvingDeliverer struct {
	resolvedID  string
	resolveErr  error
	called      bool
	lastAgent   string
	lastChannel string
	lastTitle   string
}

func (d *threadResolvingDeliverer) ResolveBuildThread(_ context.Context, agentName, channelID, title string) (string, error) {
	d.called = true
	d.lastAgent = agentName
	d.lastChannel = channelID
	d.lastTitle = title
	return d.resolvedID, d.resolveErr
}

func TestRestateEriClient_ResolveBuildThread(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		auth       bool
		resolver   *threadResolvingDeliverer
		plainMock  bool
		agent      string
		channelID  string
		title      string
		wantID     string
		wantErr    string
		wantCalled bool
		wantAgent  string
	}{
		{
			name:       "delegates when auth and resolver present",
			auth:       true,
			resolver:   &threadResolvingDeliverer{resolvedID: "th-resolved"},
			agent:      "Beta",
			channelID:  " ch-lounge ",
			title:      "My Build",
			wantID:     "th-resolved",
			wantCalled: true,
			wantAgent:  "beta",
		},
		{
			name:       "propagates resolver error",
			auth:       true,
			resolver:   &threadResolvingDeliverer{resolveErr: errBoom},
			channelID:  "ch-lounge",
			title:      "My Build",
			wantErr:    "boom",
			wantCalled: true,
			wantAgent:  "aerial",
		},
		{
			name:      "missing auth returns trimmed channel without delegating",
			auth:      false,
			resolver:  &threadResolvingDeliverer{resolvedID: "th-resolved"},
			channelID: " ch-lounge ",
			title:     "My Build",
			wantID:    "ch-lounge",
		},
		{
			name:      "plain deliverer without resolver returns trimmed channel",
			auth:      true,
			plainMock: true,
			channelID: " ch-lounge ",
			title:     "My Build",
			wantID:    "ch-lounge",
		},
		{
			name:      "blank channel returns empty without delegating",
			auth:      true,
			resolver:  &threadResolvingDeliverer{resolvedID: "th-resolved"},
			channelID: "   ",
			title:     "My Build",
			wantID:    "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var deliverer StatusWidgetDeliverer
			if tc.resolver != nil {
				deliverer = tc.resolver
			} else if tc.plainMock {
				deliverer = &mockDeliverer{}
			}
			client := NewRestateEriClient("", "", "aerial", nil, nil, deliverer)
			client.SetDiscordAuth(tc.auth)

			got, err := client.ResolveBuildThread(context.Background(), tc.agent, tc.channelID, tc.title)
			requireErrText(t, err, tc.wantErr)
			assert.Equal(t, tc.wantID, got)
			if tc.resolver != nil {
				assert.Equal(t, tc.wantCalled, tc.resolver.called)
				if tc.wantCalled {
					assert.Equal(t, tc.wantAgent, tc.resolver.lastAgent)
					assert.Equal(t, "ch-lounge", tc.resolver.lastChannel)
					assert.Equal(t, tc.title, tc.resolver.lastTitle)
				}
			}
		})
	}
}

func TestAgentContextAndEffectiveResolution(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	assert.Empty(t, AgentFromContext(ctx))
	assert.Empty(t, AgentFromContext(WithAgent(ctx, "   ")))
	assert.Equal(t, "aerial", AgentFromContext(WithAgent(ctx, "aerial")))

	tests := []struct {
		name          string
		clientAgent   string
		ctxAgent      string
		explicitAgent string
		wantAgent     string
	}{
		{
			name:      "all empty falls back to default agent",
			wantAgent: "aerial",
		},
		{
			name:        "client agent used when context and explicit empty",
			clientAgent: "agent-alpha",
			wantAgent:   "agent-alpha",
		},
		{
			name:        "context agent overrides client agent",
			clientAgent: "agent-alpha",
			ctxAgent:    "agent-beta",
			wantAgent:   "agent-beta",
		},
		{
			name:        "empty with-agent context preserves fallback",
			clientAgent: "agent-alpha",
			ctxAgent:    "   ",
			wantAgent:   "agent-alpha",
		},
		{
			name:          "explicit agent overrides context and client",
			clientAgent:   "agent-alpha",
			ctxAgent:      "agent-beta",
			explicitAgent: "agent-gamma",
			wantAgent:     "agent-gamma",
		},
		{
			name:          "whitespace trimmed from explicit agent",
			clientAgent:   "agent-alpha",
			explicitAgent: "  agent-beta  ",
			wantAgent:     "agent-beta",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			if tc.ctxAgent != "" {
				ctx = WithAgent(ctx, tc.ctxAgent)
			}
			c := NewRestateEriClient("", "", tc.clientAgent, nil, nil)
			var got string
			if tc.explicitAgent != "" {
				got = c.effectiveAgent(ctx, tc.explicitAgent)
			} else {
				got = c.effectiveAgent(ctx)
			}
			assert.Equal(t, tc.wantAgent, got, "effectiveAgent()")
		})
	}
}

func TestWidgetTimeoutContext(t *testing.T) {
	t.Parallel()

	type keyType struct{}
	parent := context.WithValue(context.Background(), keyType{}, "base-val")

	tests := []struct {
		name        string
		setupCtx    context.Context
		wantTimeout time.Duration
		wantBaseVal any
	}{
		{
			name:        "nil context returns nil and zero duration",
			setupCtx:    nil,
			wantTimeout: 0,
			wantBaseVal: nil,
		},
		{
			name:        "context without timeout returns original context and zero duration",
			setupCtx:    parent,
			wantTimeout: 0,
			wantBaseVal: "base-val",
		},
		{
			name:        "timeout <= 0 returns original context and zero duration",
			setupCtx:    WithWidgetTimeout(parent, 0),
			wantTimeout: 0,
			wantBaseVal: "base-val",
		},
		{
			name:        "positive timeout stores un-timed parent and duration",
			setupCtx:    WithWidgetTimeout(parent, 10*time.Second),
			wantTimeout: 10 * time.Second,
			wantBaseVal: "base-val",
		},
		{
			name:        "nested WithWidgetTimeout preserves original un-timed parent",
			setupCtx:    WithWidgetTimeout(WithWidgetTimeout(parent, 5*time.Second), 10*time.Second),
			wantTimeout: 10 * time.Second,
			wantBaseVal: "base-val",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			baseCtx, timeout := WidgetTimeoutFromContext(tc.setupCtx)
			assert.Equal(t, tc.wantTimeout, timeout, "WidgetTimeoutFromContext() timeout")
			if tc.wantBaseVal == nil {
				assert.Nil(t, baseCtx, "WidgetTimeoutFromContext() baseCtx")
				return
			}
			require.NotNil(t, baseCtx, "WidgetTimeoutFromContext() baseCtx = nil, want non-nil")
			assert.Equal(t, tc.wantBaseVal, baseCtx.Value(keyType{}), "baseCtx.Value()")
			// Verify that baseCtx does not have an active deadline
			_, hasDeadline := baseCtx.Deadline()
			assert.False(t, hasDeadline, "expected baseCtx to have no deadline")
		})
	}
}

// recordingCardPublisher records card wakeups and returns err for every publish.
type recordingCardPublisher struct {
	mu       sync.Mutex
	err      error
	subjects []string
	pokes    []cardwire.CardSyncPoke
}

func (p *recordingCardPublisher) Publish(_ context.Context, subject, _ string, payload any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return p.err
	}
	p.subjects = append(p.subjects, subject)
	if poke, ok := payload.(cardwire.CardSyncPoke); ok {
		p.pokes = append(p.pokes, poke)
	}
	return nil
}

// newCardEri serves eri's card write API with a fixed status and body and
// returns a reader for the last "METHOD path" it received.
func newCardEri(t *testing.T, status int, body string) (*httptest.Server, func() string) {
	t.Helper()
	var mu sync.Mutex
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = r.Method + " " + r.URL.Path
		mu.Unlock()
		w.WriteHeader(status)
		_, err := w.Write([]byte(body))
		assert.NoError(t, err)
	}))
	t.Cleanup(srv.Close)
	return srv, func() string {
		mu.Lock()
		defer mu.Unlock()
		return got
	}
}

func TestRestateEriClient_UpsertCardPublishesWakeup(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		reqAgent    string
		eriBody     string
		wantSubject string
		wantAgent   string
	}{
		{"eri reports foreign agent", "miorine", `{"status":"ok","message_id":"msg-42","agent":"miorine"}`, "aerial.coalesced.cards.miorine.build_build-x", "miorine"},
		{"old eri without agent falls back to request agent", "suletta", `{"status":"ok","message_id":"msg-42"}`, "aerial.coalesced.cards.suletta.build_build-x", "suletta"},
		{"empty request agent uses client agent", "", `{"status":"ok","message_id":"msg-42"}`, "aerial.coalesced.cards.aerial.build_build-x", "aerial"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv, gotReq := newCardEri(t, http.StatusOK, tc.eriBody)
			pub := &recordingCardPublisher{}
			c := NewRestateEriClient("http://restate", srv.URL, "aerial", srv.Client(), pub)

			msgID, err := c.UpsertCard(context.Background(), "build:build-x", cardwire.UpsertCardRequest{Agent: tc.reqAgent, ChannelID: "ch-1", Header: "Build", Source: "vanadis"})
			require.NoError(t, err)
			assert.Equal(t, "msg-42", msgID)
			assert.Equal(t, "PUT /internal/cards/build:build-x", gotReq())
			assert.Equal(t, []string{tc.wantSubject}, pub.subjects)
			assert.Equal(t, []cardwire.CardSyncPoke{{CardKey: "build:build-x", Agent: tc.wantAgent, ChannelID: "ch-1", Source: "vanadis"}}, pub.pokes)
		})
	}
}

func TestRestateEriClient_SinkCardPublishesWakeup(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		eriBody     string
		wantSubject string
		wantAgent   string
	}{
		{"eri reports card agent", `{"status":"ok","message_id":"msg-7","agent":"miorine"}`, "aerial.coalesced.cards.miorine.build_build-x", "miorine"},
		{"old eri without agent falls back to client agent", `{"status":"ok","message_id":"msg-7"}`, "aerial.coalesced.cards.suletta.build_build-x", "suletta"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv, gotReq := newCardEri(t, http.StatusOK, tc.eriBody)
			pub := &recordingCardPublisher{}
			c := NewRestateEriClient("http://restate", srv.URL, "suletta", srv.Client(), pub)

			msgID, err := c.SinkCard(context.Background(), "build:build-x", cardwire.SinkCardRequest{Source: "vanadis-restate"})
			require.NoError(t, err)
			assert.Equal(t, "msg-7", msgID)
			assert.Equal(t, "POST /internal/cards/build:build-x/sink", gotReq())
			assert.Equal(t, []string{tc.wantSubject}, pub.subjects)
			assert.Equal(t, []cardwire.CardSyncPoke{{CardKey: "build:build-x", Agent: tc.wantAgent, Source: "vanadis-restate"}}, pub.pokes)
		})
	}
}

// cardFailureCase is shared by the upsert and sink failure tables: eri's reply
// and the publisher's result, and the error the write must return.
type cardFailureCase struct {
	name       string
	status     int
	body       string
	publishErr error
	wantErr    string
}

var cardFailureCases = []cardFailureCase{
	{"publish error after write", http.StatusOK, `{"status":"ok","agent":"miorine"}`, errors.New("nats down"), "cards client: publish card wakeup on aerial.coalesced.cards.miorine.build_build-x: nats down"},
	{"eri unavailable skips publish", http.StatusServiceUnavailable, "unavailable", nil, "returned status 503: unavailable"},
	{"card missing skips publish", http.StatusNotFound, "card not found", nil, "returned status 404: card not found"},
}

func TestRestateEriClient_UpsertCardFailures(t *testing.T) {
	t.Parallel()
	for _, tc := range cardFailureCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv, gotReq := newCardEri(t, tc.status, tc.body)
			pub := &recordingCardPublisher{err: tc.publishErr}
			c := NewRestateEriClient("http://restate", srv.URL, "aerial", srv.Client(), pub)

			msgID, err := c.UpsertCard(context.Background(), "build:build-x", cardwire.UpsertCardRequest{Agent: "miorine", ChannelID: "ch-1"})
			require.ErrorContains(t, err, tc.wantErr)
			assert.Empty(t, msgID)
			assert.Equal(t, "PUT /internal/cards/build:build-x", gotReq())
			assert.Empty(t, pub.subjects)
		})
	}
}

func TestRestateEriClient_SinkCardFailures(t *testing.T) {
	t.Parallel()
	for _, tc := range cardFailureCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv, gotReq := newCardEri(t, tc.status, tc.body)
			pub := &recordingCardPublisher{err: tc.publishErr}
			c := NewRestateEriClient("http://restate", srv.URL, "aerial", srv.Client(), pub)

			msgID, err := c.SinkCard(context.Background(), "build:build-x", cardwire.SinkCardRequest{})
			require.ErrorContains(t, err, tc.wantErr)
			assert.Empty(t, msgID)
			assert.Equal(t, "POST /internal/cards/build:build-x/sink", gotReq())
			assert.Empty(t, pub.subjects)
		})
	}
}

func TestRestateEriClient_CardWriteRequiresPublisher(t *testing.T) {
	t.Parallel()
	srv, gotReq := newCardEri(t, http.StatusOK, `{"status":"ok","agent":"miorine"}`)
	c := NewRestateEriClient("http://restate", srv.URL, "aerial", srv.Client(), nil)

	msgID, err := c.UpsertCard(context.Background(), "build:build-x", cardwire.UpsertCardRequest{Agent: "miorine", ChannelID: "ch-1"})
	require.EqualError(t, err, "cards client: card publisher not configured")
	assert.Empty(t, msgID)
	assert.Equal(t, "PUT /internal/cards/build:build-x", gotReq())
}

func TestRestateEriClient_UpsertCardRequiresEriURL(t *testing.T) {
	t.Parallel()
	pub := &recordingCardPublisher{}
	msgID, err := NewRestateEriClient("http://restate", "", "aerial", nil, pub).UpsertCard(context.Background(), "build:b1", cardwire.UpsertCardRequest{})
	require.EqualError(t, err, "eri url not configured")
	assert.Empty(t, msgID)
	assert.Empty(t, pub.subjects)
}
