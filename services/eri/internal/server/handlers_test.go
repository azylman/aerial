package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/services/eri/internal/restateclient"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/delivery"
	"github.com/azylman/aerial/services/eri/pkg/llmcall"
	"github.com/azylman/aerial/services/eri/pkg/queue"
)

func runHTTP(h http.HandlerFunc, method, target string, body io.Reader, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, body)
	for i := 0; i+1 < len(headers); i += 2 {
		if headers[i] != "" && headers[i+1] != "" {
			req.Header.Set(headers[i], headers[i+1])
		}
	}
	w := httptest.NewRecorder()
	h(w, req)
	return w
}

// restateCapture is an httptest Restate ingress that answers every call with
// a fixed response and keeps the body of the last request it received.
type restateCapture struct {
	mu   sync.Mutex
	last []byte
}

func (c *restateCapture) decodeLast(t *testing.T, out any) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	require.NotEmpty(t, c.last, "restate ingress received no request")
	require.NoError(t, json.Unmarshal(c.last, out), "decode restate request")
}

// installRestateCapture swaps the active Restate ingress client for one
// backed by a capturing fake until the test ends. Callers must not run in parallel.
func installRestateCapture(t *testing.T, status int, resp string) *restateCapture {
	t.Helper()
	capture := &restateCapture{}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		capture.mu.Lock()
		capture.last = body
		capture.mu.Unlock()
		w.WriteHeader(status)
		_, _ = w.Write([]byte(resp))
	}))
	t.Cleanup(ts.Close)
	orig := restateclient.SwapActiveRestateIngressClient(restateclient.NewRestateIngressClient(ts.URL, "aerial", ts.Client()))
	t.Cleanup(func() { restateclient.StoreActiveRestateIngressClient(orig) })
	return capture
}

type promptPayloadCase struct {
	name          string
	pool          *queue.WorkerPool
	payload       string
	msgID         string
	wantThreadID  string
	wantChannelID string
	wantEffort    string
	wantModel     string
	wantContent   string
}

func assertPromptPayloadCase(t *testing.T, capture *restateCapture, tc promptPayloadCase) {
	t.Helper()
	w := runHTTP(handlePrompt(tc.pool), http.MethodPost, "/prompt", strings.NewReader(tc.payload))
	require.Equal(t, http.StatusAccepted, w.Code, "response (body: %s)", w.Body.String())
	if tc.wantThreadID != "" {
		assert.Contains(t, w.Body.String(), fmt.Sprintf(`"session_id":"%s"`, tc.wantThreadID), "response body missing session_id")
	}
	if tc.wantChannelID != "" {
		assert.Contains(t, w.Body.String(), fmt.Sprintf(`"channel_id":"%s"`, tc.wantChannelID), "response body missing channel_id")
	}
	var got queue.ThreadEnqueueRequest
	capture.decodeLast(t, &got)
	if tc.msgID != "" {
		assert.Equal(t, tc.msgID, got.MessageID, "message_id")
	}
	if tc.wantChannelID != "" {
		assert.Equal(t, tc.wantChannelID, got.ChannelID, "channel_id")
	}
	if tc.wantContent != "" {
		assert.Equal(t, tc.wantContent, got.Prompt, "prompt")
	}
	if tc.wantEffort != "" {
		assert.Equal(t, tc.wantEffort, got.Effort, "effort")
	}
	if tc.wantModel != "" {
		assert.Equal(t, tc.wantModel, got.Model, "model")
	}
}

func TestHandlePromptValidation(t *testing.T) {
	capture := installRestateCapture(t, http.StatusOK, `{"status":"accepted"}`)
	store := newTestStore(t)
	pool := newTestWorkerPool(store)
	pool.Start()
	defer pool.Stop()

	mockSess, err := discordgo.New("Bot fake-token")
	require.NoError(t, err, "failed to create discord session")
	mockSess.State = discordgo.NewState()
	mockSess.State.GuildAdd(&discordgo.Guild{
		ID: "guild-1",
		Channels: []*discordgo.Channel{
			{ID: "1564150557705248879", Name: "prospera"},
		},
	})
	prosperaPromptPool := queue.New(nil, queue.WorkerPoolConfig{
		Store:          store,
		DiscordSession: mockSess,
		RunnerFunc: func(ctx context.Context, agyBin, prompt, sessionID, apiKey, model string, timeoutMinutes int) (string, string, int, error) {
			return `{"event":"result","result":{"status":"SUCCESS","response":"mock"}}`, "", 0, nil
		},
		DeliveryFunc: func(s *discordgo.Session, channelID, text string) error { return nil },
	})
	defer prosperaPromptPool.Stop()

	for _, tc := range []struct {
		name       string
		method     string
		pool       *queue.WorkerPool
		body       io.Reader
		wantStatus int
		wantSubstr string
	}{
		{"method not allowed", http.MethodGet, pool, nil, http.StatusMethodNotAllowed, "Method not allowed"},
		{"read error", http.MethodPost, pool, &errReadCloser{readErr: errors.New("simulated network read error")}, http.StatusBadRequest, "Failed to read request body"},
		{"invalid JSON", http.MethodPost, pool, strings.NewReader("{invalid-json"), http.StatusBadRequest, "Invalid JSON payload"},
		{"empty prompt", http.MethodPost, pool, strings.NewReader(`{"prompt":""}`), http.StatusBadRequest, "Invalid payload: 'prompt' field is required and cannot be empty"},
		{"whitespace prompt", http.MethodPost, pool, strings.NewReader(`{"prompt":"   "}`), http.StatusBadRequest, "Invalid payload: 'prompt' field is required and cannot be empty"},
		{"missing channel_id", http.MethodPost, pool, strings.NewReader(`{"prompt":"hello"}`), http.StatusBadRequest, "Invalid payload: 'channel_id' field is required and cannot be empty"},
		{"non-snowflake channel_id", http.MethodPost, pool, strings.NewReader(`{"prompt":"hello","channel_id":"not-a-snowflake"}`), http.StatusBadRequest, "Invalid payload: 'channel_id' must be a valid numeric Discord snowflake"},
		{"unknown effort", http.MethodPost, pool, strings.NewReader(`{"prompt":"hello","channel_id":"1542423172400291873","effort":"extreme"}`), http.StatusBadRequest, "Invalid payload: 'effort' must be 'low', 'medium', or 'high'"},
		{"channel name resolution prospera", http.MethodPost, prosperaPromptPool, strings.NewReader(`{"prompt":"hello","channel_id":"prospera"}`), http.StatusAccepted, "1564150557705248879"},
		{"channel name resolution hash prospera", http.MethodPost, prosperaPromptPool, strings.NewReader(`{"prompt":"hello","channel_id":"#prospera"}`), http.StatusAccepted, "1564150557705248879"},
		{"channel name unresolvable falls back to snowflake validation", http.MethodPost, prosperaPromptPool, strings.NewReader(`{"prompt":"hello","channel_id":"unknown-channel"}`), http.StatusBadRequest, "must be a valid numeric Discord snowflake"},
		{"body close error", http.MethodPost, pool, &errReadCloser{reader: strings.NewReader(`{"prompt":"hello","channel_id":"1542423172400291873"}`), closeErr: errors.New("close error")}, http.StatusAccepted, "channel_id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := runHTTP(handlePrompt(tc.pool), tc.method, "/prompt", tc.body)
			require.Equal(t, tc.wantStatus, w.Code, "status (body: %s)", w.Body.String())
			require.Contains(t, w.Body.String(), tc.wantSubstr)
		})
	}

	for _, tc := range []promptPayloadCase{
		{"default effort", pool, `{"prompt":"Test valid prompt","channel_id":"1542423172400291873","message_id":"msg-123"}`, "msg-123", "1542423172400291873", "1542423172400291873", "", "", "Test valid prompt"},
		{"explicit effort", pool, `{"prompt":"Test explicit effort","channel_id":"1542423172400291873","effort":"high","message_id":"msg-effort-high"}`, "msg-effort-high", "1542423172400291873", "1542423172400291873", "high", "", "Test explicit effort"},
		{"inferred medium effort", pool, `{"prompt":"Test medium effort","channel_id":"1542423172400291873","model":"model-medium","message_id":"msg-effort-med"}`, "msg-effort-med", "1542423172400291873", "1542423172400291873", "medium", "model-medium", "Test medium effort"},
		{"inferred low effort", pool, `{"prompt":"Test low effort","channel_id":"1542423172400291873","model":"model-flash","message_id":"msg-effort-flash"}`, "msg-effort-flash", "1542423172400291873", "1542423172400291873", "low", "model-flash", "Test low effort"},
		{"nil pool", nil, `{"prompt":"hello nil pool","channel_id":"1542423172400291873","message_id":"msg-nil-pool"}`, "msg-nil-pool", "1542423172400291873", "1542423172400291873", "", "", "hello nil pool"},
		{"derived id when message_id omitted", pool, `{"prompt":"auto uuid prompt","channel_id":"1542423172400291873"}`, "", "", "", "", "", "auto uuid prompt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertPromptPayloadCase(t, capture, tc)
		})
	}
}

func TestHandleDispatch(t *testing.T) {
	capture := installRestateCapture(t, http.StatusOK, `{"status":"accepted"}`)
	// Rows share the capture, so they run sequentially against one private
	// database; every accepted row uses a distinct dispatch id.
	store := newTestStore(t)
	for _, tc := range []struct {
		name               string
		method             string
		body               string
		wantStatus         int
		wantSubstr         string
		checkID            string
		wantTargetID       string
		wantVanadisChunkID string
	}{
		{"method not allowed", http.MethodGet, "", http.StatusMethodNotAllowed, "Method not allowed", "", "", ""},
		{"invalid json", http.MethodPost, `{bad`, http.StatusBadRequest, "Invalid JSON payload", "", "", ""},
		{"missing source", http.MethodPost, `{"prompt":"test"}`, http.StatusBadRequest, "'source' must match", "", "", ""},
		{"invalid source", http.MethodPost, `{"source":"unknown!bad","prompt":"test"}`, http.StatusBadRequest, "'source' must match", "", "", ""},
		{"empty prompt", http.MethodPost, `{"source":"heartbeat","prompt":" "}`, http.StatusBadRequest, "'prompt' field is required", "", "", ""},
		{"numeric session_id rejected", http.MethodPost, `{"source":"heartbeat","prompt":"test","session_id":"1234567890"}`, http.StatusBadRequest, "cannot be a numeric snowflake", "", "", ""},
		{"discord prefix session_id rejected", http.MethodPost, `{"source":"heartbeat","prompt":"test","session_id":"discord-123"}`, http.StatusBadRequest, "cannot be a numeric snowflake", "", "", ""},
		{"invalid chars session_id rejected", http.MethodPost, `{"source":"heartbeat","prompt":"test","session_id":"bad:session"}`, http.StatusBadRequest, "cannot be a numeric snowflake", "", "", ""},
		{"invalid effort rejected", http.MethodPost, `{"source":"heartbeat","prompt":"test","effort":"ultra"}`, http.StatusBadRequest, "'effort' must be 'low', 'medium', or 'high'", "", "", ""},
		{"valid stateful accepted", http.MethodPost, `{"id":"disp-1","source":"heartbeat","session_id":"heartbeat-1","prompt":"run check","effort":"low"}`, http.StatusAccepted, `"status":"accepted"`, "disp-1", "", ""},
		{"valid ephemeral accepted", http.MethodPost, `{"id":"disp-2","source":"vanadis","prompt":"execute build"}`, http.StatusAccepted, `"status":"accepted"`, "disp-2", "", ""},
		{"valid with target_id normalized and chunk_id propagated", http.MethodPost, `{"id":"disp-norm-1","source":"vanadis","prompt":"execute chunk","target_id":"discord-987654321012345678","vanadis_chunk_id":"  build-42-chunk-1  "}`, http.StatusAccepted, `"status":"accepted"`, "disp-norm-1", "987654321012345678", "build-42-chunk-1"},
		{"valid with pooled target_id normalized", http.MethodPost, `{"id":"disp-norm-2","source":"vanadis","prompt":"execute chunk","target_id":"stateful_medium:discord-11223344","vanadis_chunk_id":"build-42-chunk-2"}`, http.StatusAccepted, `"status":"accepted"`, "disp-norm-2", "11223344", "build-42-chunk-2"},
		{"headless target_id blanked", http.MethodPost, `{"id":"disp-norm-3","source":"heartbeat","prompt":"pulse","target_id":"heartbeat-hb-1","vanadis_chunk_id":""}`, http.StatusAccepted, `"status":"accepted"`, "disp-norm-3", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := runHTTP(handleDispatch(store), tc.method, "/dispatch", strings.NewReader(tc.body))
			require.Equal(t, tc.wantStatus, w.Code, "status (body: %s)", w.Body.String())
			require.Contains(t, w.Body.String(), tc.wantSubstr)
			if tc.checkID != "" {
				var d eriwire.BrainDispatchRequest
				capture.decodeLast(t, &d)
				assert.Equal(t, tc.checkID, d.ID)
				assert.Equal(t, tc.wantTargetID, d.TargetID)
				assert.Equal(t, tc.wantVanadisChunkID, d.VanadisChunkID)
			}
		})
	}
}

func TestHandleCancelDispatch(t *testing.T) {
	capture := installRestateCapture(t, http.StatusOK, `{"status":"ok","cancelled_count":0}`)
	for _, tc := range []struct {
		name           string
		method         string
		body           string
		wantStatus     int
		wantSubstr     string
		wantDispatchID string
		wantBuildID    string
		wantReason     string
	}{
		{"method not allowed", http.MethodGet, "", http.StatusMethodNotAllowed, "Method not allowed", "", "", ""},
		{"invalid json", http.MethodPost, `{invalid`, http.StatusBadRequest, "Invalid JSON payload", "", "", ""},
		{"missing ids", http.MethodPost, `{"reason":"no ids"}`, http.StatusBadRequest, "'dispatch_id' (or 'message_id') or 'build_id' is required", "", "", ""},
		{"cancel by build_id", http.MethodPost, `{"build_id":"build-99"}`, http.StatusOK, `"status":"ok"`, "", "build-99", "cancelled vanadis build build-99"},
		{"cancel by chunk_id", http.MethodPost, `{"chunk_id":"build-99"}`, http.StatusOK, `"status":"ok"`, "", "build-99", "cancelled vanadis build build-99"},
		{"cancel by dispatch_id", http.MethodPost, `{"dispatch_id":"disp-single"}`, http.StatusOK, `"status":"ok"`, "disp-single", "", "cancelled dispatch disp-single"},
		{"cancel by dispatch_id custom reason", http.MethodPost, `{"dispatch_id":"disp-single","reason":"superseded"}`, http.StatusOK, `"status":"ok"`, "disp-single", "", "superseded"},
		{"cancel by message_id alias", http.MethodPost, `{"message_id":"disp-single"}`, http.StatusOK, `"status":"ok"`, "disp-single", "", "cancelled dispatch disp-single"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := runHTTP(handleCancelDispatch(), tc.method, "/dispatch/cancel", strings.NewReader(tc.body))
			require.Equal(t, tc.wantStatus, w.Code, "status (body: %s)", w.Body.String())
			require.Contains(t, w.Body.String(), tc.wantSubstr)
			if tc.wantReason == "" {
				return
			}
			var got queue.CancelDispatchControlRequest
			capture.decodeLast(t, &got)
			assert.Equal(t, tc.wantDispatchID, got.DispatchID, "cancel request dispatch_id")
			assert.Equal(t, tc.wantBuildID, got.BuildID, "cancel request build_id")
			assert.Equal(t, tc.wantReason, got.Reason, "cancel request reason")
		})
	}
}

type directMessageCase struct {
	name       string
	method     string
	pool       *queue.WorkerPool
	body       io.Reader
	wantStatus int
	wantSubstr string
}

func assertDirectMessageCase(t *testing.T, tc directMessageCase) {
	t.Helper()
	w := runHTTP(handleDirectMessage(tc.pool), tc.method, "/discord/message", tc.body)
	require.Equal(t, tc.wantStatus, w.Code, "status (body: %s)", w.Body.String())
	require.Contains(t, w.Body.String(), tc.wantSubstr)
}

func runDirectMessageDeliveryCases(t *testing.T) {
	t.Helper()
	var capturedChannelID, capturedText string
	handler := handleDirectMessage(queue.New(nil, queue.WorkerPoolConfig{
		DeliveryFunc: func(s *discordgo.Session, channelID, text string) error {
			capturedChannelID, capturedText = channelID, text
			return nil
		},
	}))

	w := runHTTP(handler, http.MethodPost, "/discord/message", strings.NewReader(`{"channel_id":"1542423172400291873","content":"Deploy succeeded!"}`))
	require.Equal(t, http.StatusOK, w.Code, "unexpected delivery code")
	require.Equal(t, "1542423172400291873", capturedChannelID, "unexpected delivery channel")
	require.Equal(t, "Deploy succeeded!", capturedText, "unexpected delivery text")
	var resp map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &resp), "failed to unmarshal response")
	require.Equal(t, "sent", resp["status"], "unexpected response body")
	require.Equal(t, "1542423172400291873", resp["channel_id"], "unexpected response body")

	w2 := runHTTP(handler, http.MethodPost, "/discord/message", strings.NewReader(`{"thread_id":"1542423172400291874","text":"Deploy failed!"}`))
	require.Equal(t, http.StatusOK, w2.Code, "unexpected fallback code")
	require.Equal(t, "1542423172400291874", capturedChannelID, "unexpected fallback channel")
	require.Equal(t, "Deploy failed!", capturedText, "unexpected fallback text")

	w3 := runHTTP(handler, http.MethodPost, "/discord/message", strings.NewReader(`{"channel_id":"1542423172400291873","thread_id":"1542423172400291875","content":"Priority check"}`))
	require.Equal(t, http.StatusOK, w3.Code, "unexpected thread priority code")
	require.Equal(t, "1542423172400291875", capturedChannelID, "unexpected thread priority channel")
	require.Equal(t, "Priority check", capturedText, "unexpected thread priority text")

	var capturedAtts []*delivery.Attachment
	attHandler := handleDirectMessage(queue.New(nil, queue.WorkerPoolConfig{
		DeliveryWithAttachmentsFunc: func(s *discordgo.Session, channelID, text string, atts []*delivery.Attachment) error {
			capturedChannelID, capturedText, capturedAtts = channelID, text, atts
			return nil
		},
	}))
	wAtt := runHTTP(attHandler, http.MethodPost, "/discord/message", strings.NewReader(`{"channel_id":"1542423172400291873","content":"Voicemail received","attachments":[{"filename":"test.wav","content_type":"audio/wav","content_base64":"UklGRg=="}]}`))
	require.Equal(t, http.StatusOK, wAtt.Code, "unexpected attachment delivery code")
	require.Len(t, capturedAtts, 1, "unexpected attachment delivery")
	require.Equal(t, "test.wav", capturedAtts[0].Filename, "unexpected attachment filename")
	require.Equal(t, "RIFF", string(capturedAtts[0].Data), "unexpected attachment data")
}

func runDirectMessageMuxCases(t *testing.T) {
	t.Helper()
	pool := queue.New(nil, queue.WorkerPoolConfig{
		DeliveryFunc: func(s *discordgo.Session, channelID, text string) error { return nil },
	})
	mux := SetupBrainMux(nil, pool, "aerial")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/discord/message", strings.NewReader(`{"channel_id":"1542423172400291873","content":"test"}`)))
	assert.Equal(t, http.StatusOK, w.Code, "expected 200 for /discord/message")
	wInternal := httptest.NewRecorder()
	mux.ServeHTTP(wInternal, httptest.NewRequest(http.MethodPost, "/internal/message", strings.NewReader(`{"channel_id":"1542423172400291873","content":"test"}`)))
	assert.Equal(t, http.StatusNotFound, wInternal.Code, "expected 404 for dropped /internal/message")
}

func TestHandleDirectMessage(t *testing.T) {
	mockSess, err := discordgo.New("Bot fake-token")
	require.NoError(t, err, "failed to create discord session")
	mockSess.State = discordgo.NewState()
	mockSess.State.GuildAdd(&discordgo.Guild{
		ID: "guild-1",
		Channels: []*discordgo.Channel{
			{ID: "1564150557705248879", Name: "prospera"},
		},
	})

	prosperaPool := queue.New(nil, queue.WorkerPoolConfig{
		DiscordSession: mockSess,
		DeliveryFunc: func(s *discordgo.Session, channelID, text string) error {
			return nil
		},
		DeliveryWithAttachmentsFunc: func(s *discordgo.Session, channelID, text string, atts []*delivery.Attachment) error {
			return nil
		},
	})
	restErrPool := queue.New(nil, queue.WorkerPoolConfig{
		DeliveryFunc: func(s *discordgo.Session, channelID, text string) error {
			return &discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusForbidden}}
		},
	})
	sendErrPool := queue.New(nil, queue.WorkerPoolConfig{
		DeliveryFunc: func(s *discordgo.Session, channelID, text string) error {
			return errors.New("cannot send messages to this thread")
		},
	})

	opaqueErrPool := queue.New(nil, queue.WorkerPoolConfig{
		DeliveryFunc: func(s *discordgo.Session, channelID, text string) error {
			return errors.New("gateway exploded")
		},
	})

	oversizedB64 := base64.StdEncoding.EncodeToString(make([]byte, 8*1024*1024+1))

	for _, tc := range []directMessageCase{
		{"method not allowed", http.MethodGet, &queue.WorkerPool{}, nil, http.StatusMethodNotAllowed, "Method not allowed"},
		{"nil pool", http.MethodPost, nil, strings.NewReader(`{"channel_id":"1542423172400291873","content":"hello"}`), http.StatusInternalServerError, "Worker pool not available"},
		{"read and close error", http.MethodPost, &queue.WorkerPool{}, &errReadCloser{readErr: errors.New("read err"), closeErr: errors.New("close err")}, http.StatusBadRequest, "Failed to read request body"},
		{"invalid JSON", http.MethodPost, &queue.WorkerPool{}, strings.NewReader("{invalid-json"), http.StatusBadRequest, "Invalid JSON payload"},
		{"missing channel_id", http.MethodPost, &queue.WorkerPool{}, strings.NewReader(`{"content":"hello"}`), http.StatusBadRequest, "Invalid payload: 'channel_id' field is required and cannot be empty"},
		{"non-snowflake channel_id", http.MethodPost, &queue.WorkerPool{}, strings.NewReader(`{"channel_id":"not-a-snowflake","content":"hello"}`), http.StatusBadRequest, "Invalid payload: 'channel_id' must be a valid numeric Discord snowflake"},
		{"unresolvable channel name", http.MethodPost, prosperaPool, strings.NewReader(`{"channel_id":"unknown-channel","content":"hello"}`), http.StatusBadRequest, "Invalid payload: 'channel_id' must be a valid numeric Discord snowflake"},
		{"resolve channel name prospera", http.MethodPost, prosperaPool, strings.NewReader(`{"channel_id":"prospera","content":"hello"}`), http.StatusOK, "1564150557705248879"},
		{"resolve hash channel name prospera", http.MethodPost, prosperaPool, strings.NewReader(`{"channel_id":"#prospera","content":"hello"}`), http.StatusOK, "1564150557705248879"},
		{"empty content without attachments", http.MethodPost, &queue.WorkerPool{}, strings.NewReader(`{"channel_id":"1542423172400291873","content":"  "}`), http.StatusBadRequest, "Invalid payload: 'content' field is required and cannot be empty"},
		{"too many attachments", http.MethodPost, prosperaPool, strings.NewReader(`{"channel_id":"1542423172400291873","content":"hi","attachments":[{"filename":"1","content_base64":"YQ=="},{"filename":"2","content_base64":"YQ=="},{"filename":"3","content_base64":"YQ=="},{"filename":"4","content_base64":"YQ=="},{"filename":"5","content_base64":"YQ=="},{"filename":"6","content_base64":"YQ=="},{"filename":"7","content_base64":"YQ=="},{"filename":"8","content_base64":"YQ=="},{"filename":"9","content_base64":"YQ=="},{"filename":"10","content_base64":"YQ=="},{"filename":"11","content_base64":"YQ=="}]}`), http.StatusBadRequest, "Too many attachments"},
		{"empty attachment filename", http.MethodPost, prosperaPool, strings.NewReader(`{"channel_id":"1542423172400291873","attachments":[{"filename":"   ","content_base64":"YQ=="}]}`), http.StatusBadRequest, "Invalid attachment: 'filename' is required"},
		{"invalid base64", http.MethodPost, prosperaPool, strings.NewReader(`{"channel_id":"1542423172400291873","attachments":[{"filename":"a.txt","content_base64":"not@base64"}]}`), http.StatusBadRequest, "Invalid attachment base64"},
		{"empty base64 decoded data", http.MethodPost, prosperaPool, strings.NewReader(`{"channel_id":"1542423172400291873","attachments":[{"filename":"a.txt","content_base64":""}]}`), http.StatusBadRequest, "Invalid attachment: payload is empty"},
		{"oversized attachment", http.MethodPost, prosperaPool, strings.NewReader(`{"channel_id":"1542423172400291873","attachments":[{"filename":"huge.bin","content_base64":"` + oversizedB64 + `"}]}`), http.StatusBadRequest, "exceeds maximum size"},
		{"attachment with empty content allowed", http.MethodPost, prosperaPool, strings.NewReader(`{"channel_id":"1542423172400291873","attachments":[{"filename":"audio.wav","content_base64":"UklGRg=="}]}`), http.StatusOK, "sent"},
		{"discord session not connected", http.MethodPost, &queue.WorkerPool{}, strings.NewReader(`{"channel_id":"1542423172400291873","content":"hello"}`), http.StatusServiceUnavailable, "Discord session not connected"},
		{"discord client RESTError", http.MethodPost, restErrPool, strings.NewReader(`{"channel_id":"1542423172400291873","content":"hello"}`), http.StatusForbidden, "Discord client error"},
		{"discord client cannot send", http.MethodPost, sendErrPool, strings.NewReader(`{"channel_id":"1542423172400291873","content":"hello"}`), http.StatusBadRequest, "Discord client error"},
		{"opaque delivery error", http.MethodPost, opaqueErrPool, strings.NewReader(`{"channel_id":"1542423172400291873","content":"hello"}`), http.StatusInternalServerError, "Failed to deliver message: gateway exploded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assertDirectMessageCase(t, tc)
		})
	}
}

func TestHandleDirectMessage_Delivery(t *testing.T) {
	runDirectMessageDeliveryCases(t)
}

func TestHandleDirectMessage_MuxRoutes(t *testing.T) {
	runDirectMessageMuxCases(t)
}

func runHandleTasksFilterCases(t *testing.T, handler http.HandlerFunc, now time.Time) {
	t.Helper()
	for _, tc := range []struct {
		name string
		path string
	}{
		{name: "status filter", path: "/tasks?status=PENDING,PROCESSING"},
		{name: "thread_id filter", path: "/tasks?thread_id=thread-1"},
		{name: "is_admin filter", path: "/tasks?is_admin=true"},
		{name: "since filter", path: "/tasks?since=" + url.QueryEscape(now.Add(-time.Hour).Format(time.RFC3339))},
		{name: "after_row_id filter", path: "/tasks?after_row_id=0"},
		{name: "before_row_id filter", path: "/tasks?before_row_id=100"},
		{name: "limit filter", path: "/tasks?limit=10"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rr := runHTTP(handler, http.MethodGet, tc.path, nil)
			require.Equal(t, http.StatusOK, rr.Code, "expected 200 OK (body: %s)", rr.Body.String())
		})
	}
}

func TestParseTasksFilter_Order(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		raw       string
		wantOrder string
		wantRange bool
	}{
		{name: "absent order unset", raw: "", wantOrder: "", wantRange: false},
		{name: "asc sets order", raw: "order=asc", wantOrder: db.TasksOrderAsc, wantRange: true},
		{name: "desc sets order", raw: "order=desc", wantOrder: db.TasksOrderDesc, wantRange: true},
		{name: "uppercase normalized", raw: "order=ASC", wantOrder: db.TasksOrderAsc, wantRange: true},
		{name: "padded normalized", raw: "order=%20desc%20", wantOrder: db.TasksOrderDesc, wantRange: true},
		{name: "invalid ignored", raw: "order=sideways", wantOrder: "", wantRange: false},
		{name: "empty ignored", raw: "order=%20%20", wantOrder: "", wantRange: false},
		{name: "order combines with limit", raw: "order=asc&limit=10", wantOrder: db.TasksOrderAsc, wantRange: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			q, err := url.ParseQuery(tc.raw)
			require.NoError(t, err, "ParseQuery(%q) failed", tc.raw)
			filter, hasFilter := parseTasksFilter(q)
			assert.Equal(t, tc.wantOrder, filter.Order, "parseTasksFilter(%q).Order", tc.raw)
			assert.Equal(t, tc.wantRange, hasFilter, "parseTasksFilter(%q) hasFilter", tc.raw)
		})
	}
}

func runHandleTasksErrorCases(t *testing.T, handler http.HandlerFunc) {
	t.Helper()
	require.Equal(t, http.StatusMethodNotAllowed, runHTTP(handler, http.MethodPost, "/tasks", nil).Code, "expected 405 Method Not Allowed")

	closedStore := newClosedTestStore(t)
	for _, tc := range []struct {
		name    string
		handler http.HandlerFunc
	}{
		{"nil store", handleTasks(nil)},
		{"closed store", handleTasks(closedStore)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, http.StatusInternalServerError, runHTTP(tc.handler, http.MethodGet, "/tasks", nil).Code)
		})
	}
}

func TestHandleTasks(t *testing.T) {
	t.Parallel()
	store := newTestStore(t)
	now := time.Now().UTC()
	longPrompt := strings.Repeat("A", 600) + " plain-internal-detail"
	require.NoError(t, store.InsertMessage(context.Background(), db.Message{
		ID: "msg-test-task", ThreadID: "thread-1", AuthorID: "user-1",
		AuthorName: "Tester",
		Content:    "Internal prompt " + longPrompt,
		Status:     db.StatusProcessing, CreatedAt: now, UpdatedAt: now,
	}), "failed to insert message")

	handler := handleTasks(store)
	rr := runHTTP(handler, http.MethodGet, "/tasks", nil)
	require.Equal(t, http.StatusOK, rr.Code, "expected 200 OK (body: %s)", rr.Body.String())

	var resp struct {
		Status string          `json:"status"`
		Total  int             `json:"total"`
		Tasks  []db.ActiveTask `json:"tasks"`
	}
	require.NoError(t, json.NewDecoder(rr.Body).Decode(&resp), "failed to decode response")
	require.Equal(t, "ok", resp.Status, "unexpected response payload")
	require.Equal(t, 1, resp.Total, "unexpected response payload")
	require.Len(t, resp.Tasks, 1, "unexpected response payload")

	task := resp.Tasks[0]
	assert.Equal(t, "Internal prompt "+longPrompt, task.Prompt, "internal task prompt altered")
	assert.NotEmpty(t, task.Summary, "internal task summary empty")
	assert.Equal(t, "Tester", task.AuthorName, "internal task author altered")
	assert.GreaterOrEqual(t, len(task.Prompt), 600, "prompt unexpectedly truncated")

	require.NoError(t, store.InsertMessage(context.Background(), db.Message{
		ID: "msg-test-task-2", ThreadID: "thread-2", AuthorID: "user-2", AuthorName: "Tester 2",
		Content: "Second prompt", Status: db.StatusPending, CreatedAt: now.Add(time.Second), UpdatedAt: now.Add(time.Second),
	}), "failed to insert message")
	rrCached := runHTTP(handler, http.MethodGet, "/tasks", nil)
	var cachedResp struct {
		Status string          `json:"status"`
		Total  int             `json:"total"`
		Tasks  []db.ActiveTask `json:"tasks"`
	}
	require.NoError(t, json.NewDecoder(rrCached.Body).Decode(&cachedResp), "failed to decode cached response")
	assert.Equal(t, 1, cachedResp.Total, "expected 1 cached task within 1s TTL")
	assert.Len(t, cachedResp.Tasks, 1, "expected 1 cached task within 1s TTL")

	runHandleTasksFilterCases(t, handler, now)
	runHandleTasksErrorCases(t, handler)

	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			handler(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/tasks", http.NoBody))
		})
	}
	wg.Wait()
}

func TestNormalizeRoute(t *testing.T) {
	t.Parallel()

	tests := []struct {
		input, expected string
	}{
		{"/prompt", "/prompt"},
		{"/dispatch", "/dispatch"},
		{"/dispatch/cancel", "/dispatch/cancel"},
		{"/transcripts/abc-123", "/transcripts"},
		{"/api/transcripts/steps", "/transcripts"},
		{"/api/transcripts/search", "/transcripts"},
		{"/tasks", "/tasks"},
		{"/tasks/456", "/tasks"},
		{"/internal/llm", "/internal/llm"},
		{"/internal/discord/message", "/internal/discord/message"},
		{"/internal/discord/interaction", "/internal/discord/interaction"},
		{"/schedules", "unmatched"},
		{"/schedules/runs", "unmatched"},
		{"/transcripts", "unmatched"},
		{"/health", "/health"},
		{"/healthz", "/health"},
		{"/metrics", "/metrics"},
		{"/voice/ask", "/voice/ask"},
		{"/api/voice/ask", "/voice/ask"},
		{"/unknown/path", "unmatched"},
		{"/random", "unmatched"},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tt.expected, normalizeRoute(tt.input), "normalizeRoute(%q)", tt.input)
		})
	}
}

func TestMetricsMiddleware(t *testing.T) {
	t.Parallel()

	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("/unknown", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("/implicit", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})

	handler := metricsMiddleware(mux)

	tests := []struct {
		name     string
		method   string
		path     string
		wantCode int
	}{
		{"explicit 200", http.MethodGet, "/health", http.StatusOK},
		{"explicit 404", http.MethodGet, "/unknown", http.StatusNotFound},
		{"implicit 200 on write", http.MethodGet, "/implicit", http.StatusOK},
		{"empty method served as GET", "", "/health", http.StatusOK},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(http.MethodGet, tc.path, http.NoBody)
			req.Method = tc.method
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			require.Equal(t, tc.wantCode, w.Code, "status")
		})
	}
}

// errWriteRecorder is a flushable recorder whose body writes always fail, as
// when the client connection has gone away mid-response.
type errWriteRecorder struct {
	*httptest.ResponseRecorder
}

func (errWriteRecorder) Write([]byte) (int, error) {
	return 0, errors.New("simulated client write failure")
}

type mockFlusherRecorder struct {
	*httptest.ResponseRecorder

	flushed bool
}

func (m *mockFlusherRecorder) Flush() {
	m.flushed = true
}

func TestStatusRecorder_Flush(t *testing.T) {
	t.Parallel()

	// With flusher
	rec := &mockFlusherRecorder{ResponseRecorder: httptest.NewRecorder()}
	sr := &statusRecorder{ResponseWriter: rec, statusCode: http.StatusOK}
	sr.Flush()
	assert.True(t, rec.flushed, "Expected Flush() to be forwarded to underlying flusher")

	// Without flusher
	plainRec := httptest.NewRecorder()
	srPlain := &statusRecorder{ResponseWriter: struct{ http.ResponseWriter }{plainRec}, statusCode: http.StatusOK}
	srPlain.Flush() // should not panic
}

// llmIngressCapture is what the Restate ingress stub saw for one call.
type llmIngressCapture struct {
	path    string
	idemKey string
	hasKey  bool
	req     llmcall.Request
}

// newLLMIngressStub serves the Restate ingress with a fixed status and body,
// recording each request into the returned channel.
func newLLMIngressStub(t *testing.T, status int, body string) (*httptest.Server, <-chan llmIngressCapture) {
	t.Helper()
	seen := make(chan llmIngressCapture, 1)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := llmIngressCapture{path: r.URL.Path}
		c.idemKey = r.Header.Get("Idempotency-Key")
		_, c.hasKey = r.Header["Idempotency-Key"]
		if err := json.NewDecoder(r.Body).Decode(&c.req); err != nil && err != io.EOF {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		seen <- c
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(ts.Close)
	return ts, seen
}

func TestHandleInternalLLM(t *testing.T) {
	t.Parallel()

	const att1 = "http://vision.aerial/api/events/1/snapshot.jpg"
	const att2 = "http://vision.aerial/api/events/1/clip.mp4"
	tooMany := make([]string, 0, 33)
	for i := range 33 {
		tooMany = append(tooMany, fmt.Sprintf(`{"url":"%s","filename":"f%d.jpg"}`, att1, i))
	}
	tooManyBody := `{"prompt":"inspect","attachments":[` + strings.Join(tooMany, ",") + `]}`

	tests := []struct {
		name       string
		method     string
		agent      string
		nilClient  bool
		callerKey  string
		body       string
		stubStatus int
		stubBody   string
		wantStatus int
		wantPath   string
		wantReq    *llmcall.Request
		wantBody   string
	}{
		{name: "method not allowed", method: http.MethodGet, agent: "aerial", wantStatus: http.StatusMethodNotAllowed},
		{name: "nil client", method: http.MethodPost, nilClient: true, body: `{"prompt":"hi"}`, wantStatus: http.StatusServiceUnavailable},
		{name: "invalid json", method: http.MethodPost, agent: "aerial", body: `{bad`, wantStatus: http.StatusBadRequest},
		{name: "empty prompt", method: http.MethodPost, agent: "aerial", body: `{"prompt":"   "}`, wantStatus: http.StatusBadRequest},
		{name: "invalid effort", method: http.MethodPost, agent: "aerial", body: `{"prompt":"extract","effort":"turbo"}`, wantStatus: http.StatusBadRequest},
		{name: "caller key with whitespace", method: http.MethodPost, agent: "aerial", callerKey: "coven:extract a", body: `{"prompt":"extract"}`, wantStatus: http.StatusBadRequest},
		{name: "empty attachment url", method: http.MethodPost, agent: "aerial", body: `{"prompt":"test","attachments":[{"url":"","filename":"a.jpg"}]}`, wantStatus: http.StatusBadRequest},
		{name: "duplicate attachment filename", method: http.MethodPost, agent: "aerial", body: `{"prompt":"test","attachments":[{"url":"` + att1 + `","filename":"dup.jpg"},{"url":"` + att2 + `","filename":"DUP.JPG"}]}`, wantStatus: http.StatusBadRequest},
		{name: "exceeds max attachments", method: http.MethodPost, agent: "aerial", body: tooManyBody, wantStatus: http.StatusBadRequest},
		{
			name: "unkeyed call", method: http.MethodPost, agent: "aerial", body: `{"prompt":"  extract  "}`,
			stubStatus: http.StatusOK, stubBody: `{"response":"facts"}`,
			wantStatus: http.StatusOK, wantPath: "/LLM/Complete", wantReq: &llmcall.Request{Prompt: "extract"}, wantBody: "facts",
		},
		{
			name: "keyed call forwards attachments and effort", method: http.MethodPost, agent: "aerial", callerKey: "vision:caption:event:42:init",
			body:       `{"prompt":"caption","effort":"Medium","attachments":[{"url":"` + att1 + `","filename":"snap.jpg"},{"url":"` + att2 + `","filename":"clip.mp4"}]}`,
			stubStatus: http.StatusOK, stubBody: `{"response":"a cat"}`,
			wantStatus: http.StatusOK, wantPath: "/LLM/Complete",
			wantReq: &llmcall.Request{
				Prompt: "caption", Effort: "medium", CallerKey: "vision:caption:event:42:init",
				Attachments: []llmcall.Attachment{{URL: att1, Filename: "snap.jpg"}, {URL: att2, Filename: "clip.mp4"}},
			},
			wantBody: "a cat",
		},
		{
			name: "sibling agent service", method: http.MethodPost, agent: "agent-alpha", callerKey: "coven:extract:agent-alpha:t1:7", body: `{"prompt":"extract"}`,
			stubStatus: http.StatusOK, stubBody: `{"response":"ok"}`,
			wantStatus: http.StatusOK, wantPath: "/LLM-agent-alpha/Complete", wantReq: &llmcall.Request{Prompt: "extract", CallerKey: "coven:extract:agent-alpha:t1:7"}, wantBody: "ok",
		},
		{
			name: "restate 400 stays 400", method: http.MethodPost, agent: "aerial", body: `{"prompt":"extract"}`,
			stubStatus: http.StatusBadRequest, stubBody: `{"message":"attachment fetch returned 404"}`,
			wantStatus: http.StatusBadRequest, wantPath: "/LLM/Complete", wantReq: &llmcall.Request{Prompt: "extract"}, wantBody: "attachment fetch returned 404",
		},
		{
			name: "restate 500 maps to 502", method: http.MethodPost, agent: "aerial", body: `{"prompt":"extract"}`,
			stubStatus: http.StatusInternalServerError, stubBody: `{"message":"engine down"}`,
			wantStatus: http.StatusBadGateway, wantPath: "/LLM/Complete", wantReq: &llmcall.Request{Prompt: "extract"}, wantBody: "engine down",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ts, seen := newLLMIngressStub(t, tc.stubStatus, tc.stubBody)
			var client *restateclient.RestateIngressClient
			if !tc.nilClient {
				client = restateclient.NewRestateIngressClient(ts.URL, tc.agent, ts.Client())
			}
			w := runHTTP(handleInternalLLM(client), tc.method, "/internal/llm", strings.NewReader(tc.body), "Idempotency-Key", tc.callerKey)
			require.Equal(t, tc.wantStatus, w.Code, "status (body: %s)", w.Body.String())
			assert.Contains(t, w.Body.String(), tc.wantBody, "body %q does not contain %q", w.Body.String(), tc.wantBody)
			if tc.wantReq == nil {
				require.Empty(t, seen, "Restate ingress was called for a rejected request")
				return
			}
			got := <-seen
			assert.Equal(t, tc.wantPath, got.path, "path")
			assert.Equal(t, *tc.wantReq, got.req, "forwarded request")
			wantKey := llmcall.IdempotencyKey(*tc.wantReq)
			assert.Equal(t, wantKey != "", got.hasKey, "Idempotency-Key present")
			assert.Equal(t, wantKey, got.idemKey, "Idempotency-Key")
		})
	}
}

func TestSetupBrainMux_And_Endpoints(t *testing.T) {
	installRestateCapture(t, http.StatusOK, `{"status":"accepted"}`)
	store := newTestStore(t)
	pool := newTestWorkerPool(store)
	mux := SetupBrainMux(store, pool, "aerial")

	assert.Equal(t, http.StatusOK, runHTTP(mux.ServeHTTP, http.MethodGet, "/health", nil).Code, "Expected 200 from /health")
	assert.Equal(t, http.StatusOK, runHTTP(mux.ServeHTTP, http.MethodGet, "/healthz", nil).Code, "Expected 200 from /healthz")
	failedHealth := errWriteRecorder{httptest.NewRecorder()}
	mux.ServeHTTP(failedHealth, httptest.NewRequest(http.MethodGet, "/health", http.NoBody))
	assert.Equal(t, http.StatusOK, failedHealth.Code, "health with failing writer")
	assert.Empty(t, failedHealth.Body.String(), "health with failing writer should have no body")

	assert.Equal(t, http.StatusOK, runHTTP(mux.ServeHTTP, http.MethodGet, "/tasks", nil).Code, "Expected 200 from /tasks")
	assert.Equal(t, http.StatusAccepted, runHTTP(mux.ServeHTTP, http.MethodPost, "/dispatch", strings.NewReader(`{"source":"heartbeat","prompt":"test"}`)).Code, "Expected 202 from /dispatch")
	assert.Equal(t, http.StatusOK, runHTTP(mux.ServeHTTP, http.MethodPost, "/dispatch/cancel", strings.NewReader(`{"dispatch_id":"disp-1"}`)).Code, "Expected 200 from /dispatch/cancel")
	assert.Equal(t, http.StatusNotFound, runHTTP(mux.ServeHTTP, http.MethodGet, "/transcripts", nil).Code, "Expected 404 from deleted /transcripts")

	oldFn := httpkit.WriteCountersDirFn
	defer func() { httpkit.WriteCountersDirFn = oldFn }()
	oldMetaFn := httpkit.WriteMetaDirFn
	defer func() { httpkit.WriteMetaDirFn = oldMetaFn }()

	called, metaCalled := false, false
	httpkit.WriteCountersDirFn = func(dir string) error {
		called = true
		return nil
	}
	httpkit.WriteMetaDirFn = func(dir string) error {
		metaCalled = true
		return nil
	}

	assert.Equal(t, http.StatusOK, runHTTP(mux.ServeHTTP, http.MethodGet, "/debug/coverage/flush", nil).Code, "expected 200 OK with mocks called")
	assert.True(t, called, "expected flush mock called")
	assert.True(t, metaCalled, "expected meta flush mock called")

	httpkit.WriteMetaDirFn = func(dir string) error { return errors.New("simulated meta flush error") }
	assert.Equal(t, http.StatusOK, runHTTP(mux.ServeHTTP, http.MethodGet, "/debug/coverage/flush", nil).Code, "expected 200 OK when meta flush errors")

	httpkit.WriteCountersDirFn = func(dir string) error { return errors.New("simulated flush error") }
	assert.Equal(t, http.StatusInternalServerError, runHTTP(mux.ServeHTTP, http.MethodGet, "/debug/coverage/flush", nil).Code, "expected 500 on flush error")
}

func TestHandlePromptDispatch_RelaysRestateStatus(t *testing.T) {
	tests := []struct {
		name       string
		dispatch   bool
		serverResp string
		body       string
		wantCode   int
		wantSubstr string
	}{
		{"prompt skipped_active relayed", false, `{"status":"skipped_active"}`, `{"prompt":"p","channel_id":"1542423172400291873","skip_if_active":true}`, http.StatusOK, `"status":"skipped_active"`},
		{"prompt accepted relayed", false, `{"status":"accepted"}`, `{"prompt":"p","channel_id":"1542423172400291873","skip_if_active":true}`, http.StatusAccepted, `"status":"accepted"`},
		{"dispatch skipped_active relayed", true, `{"status":"skipped_active"}`, `{"source":"heartbeat","session_id":"s1","prompt":"p","skip_if_active":true}`, http.StatusOK, `"status":"skipped_active"`},
		{"dispatch accepted relayed", true, `{"status":"accepted"}`, `{"source":"heartbeat","session_id":"s1","prompt":"p","skip_if_active":true}`, http.StatusAccepted, `"status":"accepted"`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runWithMockRestate(http.StatusOK, tc.serverResp, func() {
				h := handlePrompt(nil)
				path := "/prompt"
				if tc.dispatch {
					// No row sends a dispatch id, so the duplicate check never
					// reaches the store.
					h = handleDispatch(nil)
					path = "/dispatch"
				}
				w := httptest.NewRecorder()
				h(w, httptest.NewRequest(http.MethodPost, path, strings.NewReader(tc.body)))
				require.Equal(t, tc.wantCode, w.Code, "status (body: %s)", w.Body.String())
				require.Contains(t, w.Body.String(), tc.wantSubstr)
			})
		})
	}
}
