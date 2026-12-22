package gemini

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genai"

	"github.com/azylman/aerial/services/prospera/internal/fakes"
)

func TestMain(m *testing.M) {
	fakes.InstallTestTracing()
	os.Exit(m.Run())
}

func TestConnectLive(t *testing.T) {
	t.Parallel()

	upgrader := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return true }}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Goog-Api-Key") != "my-test-key" {
			http.Error(w, "missing key", http.StatusUnauthorized)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		if _, _, err := conn.ReadMessage(); err != nil {
			return
		}
		if err := conn.WriteJSON(map[string]any{"setupComplete": map[string]any{}}); err != nil {
			return
		}
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")

	tests := []struct {
		name    string
		baseURL string
		apiKey  string
		wantErr bool
	}{
		{
			name:    "successful connect with setup handshake",
			baseURL: wsURL,
			apiKey:  "my-test-key",
			wantErr: false,
		},
		{
			name:    "unauthorized connect error",
			baseURL: wsURL,
			apiKey:  "wrong-key",
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := BuildLiveConnectConfig("gemini-3.8-live", "system instructions")
			sess, err := ConnectLive(context.Background(), tc.apiKey, tc.baseURL, "gemini-3.8-live", cfg)
			require.Equal(t, tc.wantErr, err != nil, "ConnectLive(%q, %q) err = %v", tc.baseURL, tc.apiKey, err)
			if sess != nil {
				_ = sess.Close()
			}
		})
	}
}

func TestConnectLive_ContextCanceled(t *testing.T) {
	t.Parallel()

	started := make(chan struct{}, 1)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
	}))
	t.Cleanup(func() {
		close(release)
		server.Close()
	})

	wsURL := "ws" + strings.TrimPrefix(server.URL, "http")
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-started
		cancel()
	}()

	cfg := BuildLiveConnectConfig("gemini-3.8-live", "system instructions")
	sess, err := ConnectLive(ctx, "my-test-key", wsURL, "gemini-3.8-live", cfg)
	require.ErrorIs(t, err, context.Canceled, "ConnectLive()")
	if sess != nil {
		_ = sess.Close()
	}
	require.Nil(t, sess, "expected nil session on canceled connect")
}

func TestConnectLive_PreCanceled(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	cfg := BuildLiveConnectConfig("gemini-3.8-live", "system instructions")
	sess, err := ConnectLive(ctx, "my-test-key", "ws://127.0.0.1:1", "gemini-3.8-live", cfg)
	require.ErrorIs(t, err, context.Canceled, "ConnectLive()")
	require.Nil(t, sess, "expected nil session on pre-canceled context")
}

func TestBuildLiveConnectConfig(t *testing.T) {
	t.Parallel()

	cfg := BuildLiveConnectConfig("gemini-3.8-live", "system instructions")
	assert.Equal(t, []genai.Modality{genai.ModalityAudio}, cfg.ResponseModalities, "ResponseModalities")
	if assert.NotEmpty(t, cfg.Tools, "tools") {
		assert.Len(t, cfg.Tools[0].FunctionDeclarations, 4, "tool declarations")
	}
	if assert.NotNil(t, cfg.InputAudioTranscription, "expected InputAudioTranscription enabled in config") {
		assert.Equal(t, []string{"en-US"}, cfg.InputAudioTranscription.LanguageCodes, "input transcription languageCodes")
	}
	if assert.NotNil(t, cfg.OutputAudioTranscription, "expected OutputAudioTranscription enabled in config") {
		assert.Equal(t, []string{"en-US"}, cfg.OutputAudioTranscription.LanguageCodes, "output transcription languageCodes")
	}
	if assert.NotNil(t, cfg.RealtimeInputConfig, "expected RealtimeInputConfig enabled in config") &&
		assert.NotNil(t, cfg.RealtimeInputConfig.AutomaticActivityDetection, "expected AutomaticActivityDetection configured") {
		aad := cfg.RealtimeInputConfig.AutomaticActivityDetection
		assert.Equal(t, genai.EndSensitivityLow, aad.EndOfSpeechSensitivity, "EndOfSpeechSensitivity")
		if assert.NotNil(t, aad.SilenceDurationMs, "SilenceDurationMs") {
			assert.Equal(t, int32(700), *aad.SilenceDurationMs, "SilenceDurationMs value")
		}
	}
	assert.Equal(t, "Kore", cfg.SpeechConfig.VoiceConfig.PrebuiltVoiceConfig.VoiceName, "voice")
	assert.Equal(t, "en-US", cfg.SpeechConfig.LanguageCode, "languageCode")
	assert.Nil(t, cfg.EnableAffectiveDialog, "EnableAffectiveDialog want nil for non-native-audio model")

	cfgNative := BuildLiveConnectConfig("gemini-2.5-flash-native-audio-latest", "system instructions", "   ", "   ")
	if assert.NotNil(t, cfgNative.EnableAffectiveDialog, "expected EnableAffectiveDialog for native-audio model") {
		assert.True(t, *cfgNative.EnableAffectiveDialog, "expected EnableAffectiveDialog=true for native-audio model")
	}
	assert.Equal(t, "Kore", cfgNative.SpeechConfig.VoiceConfig.PrebuiltVoiceConfig.VoiceName, "fallback voice")
	assert.Equal(t, "en-US", cfgNative.SpeechConfig.LanguageCode, "fallback languageCode")
	assert.Equal(t, []string{"en-US"}, cfgNative.InputAudioTranscription.LanguageCodes, "fallback input languageCodes")
	assert.Equal(t, []string{"en-US"}, cfgNative.OutputAudioTranscription.LanguageCodes, "fallback output languageCodes")

	cfgCustomVoice := BuildLiveConnectConfig("models/gemini-3.8-live", "system instructions", "Aoede", "es-US")
	assert.Equal(t, "Aoede", cfgCustomVoice.SpeechConfig.VoiceConfig.PrebuiltVoiceConfig.VoiceName, "custom voice")
	assert.Equal(t, "es-US", cfgCustomVoice.SpeechConfig.LanguageCode, "custom languageCode")
	assert.Equal(t, []string{"es-US"}, cfgCustomVoice.InputAudioTranscription.LanguageCodes, "custom input languageCodes")
	assert.Equal(t, []string{"es-US"}, cfgCustomVoice.OutputAudioTranscription.LanguageCodes, "custom output languageCodes")
}

func TestBuildLiveMessages(t *testing.T) {
	t.Parallel()

	// 1. Audio input
	rawAudio := []byte{0x01, 0x02}
	chunk := BuildAudioInput(rawAudio)
	if assert.NotNil(t, chunk.Audio, "expected raw 16kHz PCM audio chunk") {
		assert.Equal(t, rawAudio, chunk.Audio.Data, "audio chunk data")
		assert.Equal(t, "audio/pcm;rate=16000", chunk.Audio.MIMEType, "audio chunk MIME type")
	}

	// 2. Client content
	content := BuildClientContent("instruction", "")
	if assert.NotEmpty(t, content.Turns, "expected user role client content") {
		assert.Equal(t, genai.RoleUser, content.Turns[0].Role, "client content role")
	}
	if assert.NotNil(t, content.TurnComplete, "expected TurnComplete=true") {
		assert.True(t, *content.TurnComplete, "expected TurnComplete=true")
	}

	// 3. Tool response
	toolResp := BuildToolResponse("call_1", "send_dtmf", map[string]any{"result": "ok"})
	if assert.NotEmpty(t, toolResp.FunctionResponses, "expected function response for call_1 / send_dtmf") {
		assert.Equal(t, "call_1", toolResp.FunctionResponses[0].ID, "function response ID")
		assert.Equal(t, "send_dtmf", toolResp.FunctionResponses[0].Name, "function response name")
	}
}

// newCalendarMCPServer serves google-mcp's get_events tool from an in-process
// go-sdk streamable server. It replies with parts (isError when fail is set)
// and records the arguments of the last call.
func newCalendarMCPServer(t *testing.T, parts []string, fail bool, gotArgs *atomic.Value) string {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "fake-google-mcp", Version: "1.0"}, nil)
	srv.AddTool(&mcp.Tool{Name: "get_events", InputSchema: map[string]any{"type": "object"}}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args map[string]any
		if len(req.Params.Arguments) > 0 {
			assert.NoError(t, json.Unmarshal(req.Params.Arguments, &args), "json.Unmarshal arguments")
		}
		gotArgs.Store(args)
		content := make([]mcp.Content, 0, len(parts))
		for _, p := range parts {
			content = append(content, &mcp.TextContent{Text: p})
		}
		return &mcp.CallToolResult{IsError: fail, Content: content}, nil
	})
	ts := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil))
	t.Cleanup(ts.Close)
	return ts.URL
}

func TestHTTPContextConsultClient_ConsultCalendar(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		url         string
		startISO    string
		endISO      string
		parts       []string
		fail        bool
		wantText    string
		wantErr     string
		wantTimeMin string
		wantTimeMax string
		wantSpan    time.Duration
		wantNoCall  bool
	}{
		{name: "explicit range trimmed and forwarded, parts joined", startISO: " 2026-11-01T00:00:00Z ", endISO: "2026-11-02T00:00:00Z", parts: []string{"Line 1", "Line 2"}, wantText: "Line 1\nLine 2", wantTimeMin: "2026-11-01T00:00:00Z", wantTimeMax: "2026-11-02T00:00:00Z", wantSpan: 24 * time.Hour},
		{name: "default range is the next 30 days", parts: []string{"Sunday is free"}, wantText: "Sunday is free", wantSpan: 720 * time.Hour},
		{name: "empty result falls back", startISO: "2026-11-01T00:00:00Z", endISO: "2026-11-02T00:00:00Z", wantText: "No matching calendar events found.", wantTimeMin: "2026-11-01T00:00:00Z", wantTimeMax: "2026-11-02T00:00:00Z", wantSpan: 24 * time.Hour},
		{name: "isError tool result is an error", startISO: "2026-11-01T00:00:00Z", endISO: "2026-11-02T00:00:00Z", parts: []string{"quota exceeded"}, fail: true, wantErr: "tool returned error: quota exceeded", wantTimeMin: "2026-11-01T00:00:00Z", wantTimeMax: "2026-11-02T00:00:00Z", wantSpan: 24 * time.Hour},
		{name: "closed endpoint fails session init", url: "closed", wantErr: "session init failed", wantNoCall: true},
		{name: "empty url returns unavailable", url: "none", wantText: "Calendar consultation unavailable (no Google MCP configured)", wantNoCall: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var gotArgs atomic.Value
			calURL := newCalendarMCPServer(t, tc.parts, tc.fail, &gotArgs)
			switch tc.url {
			case "none":
				calURL = ""
			case "closed":
				dead := httptest.NewServer(http.NotFoundHandler())
				dead.Close()
				calURL = dead.URL
			}
			client := NewHTTPContextConsultClient(calURL, "")
			t.Cleanup(func() {
				assert.NoError(t, client.Close(), "Close()")
			})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			res, err := client.ConsultCalendar(ctx, "q", tc.startISO, tc.endISO)
			assertCalendarResult(t, res, err, tc.wantText, tc.wantErr)
			args, _ := gotArgs.Load().(map[string]any)
			assertGetEventsArgs(t, args, tc.wantNoCall, tc.wantTimeMin, tc.wantTimeMax, tc.wantSpan)
		})
	}
}

func assertCalendarResult(t *testing.T, res string, err error, wantText, wantErr string) {
	t.Helper()
	if wantErr != "" {
		require.ErrorContains(t, err, wantErr, "ConsultCalendar()")
		return
	}
	require.NoError(t, err, "ConsultCalendar()")
	require.Equal(t, wantText, res, "ConsultCalendar()")
}

// assertGetEventsArgs checks the recorded get_events arguments: exact bounds
// when given, max_results 25, and an RFC3339 range spanning wantSpan.
func assertGetEventsArgs(t *testing.T, args map[string]any, wantNoCall bool, wantTimeMin, wantTimeMax string, wantSpan time.Duration) {
	t.Helper()
	if wantNoCall {
		require.Nil(t, args, "get_events called with")
		return
	}
	tMin, _ := args["time_min"].(string)
	tMax, _ := args["time_max"].(string)
	if wantTimeMin != "" {
		require.Equal(t, wantTimeMin, tMin, "get_events time_min (args %v)", args)
	}
	if wantTimeMax != "" {
		require.Equal(t, wantTimeMax, tMax, "get_events time_max (args %v)", args)
	}
	require.Equal(t, float64(25), args["max_results"], "get_events max_results (args %v)", args)
	start, errMin := time.Parse(time.RFC3339, tMin)
	require.NoError(t, errMin, "get_events time_min RFC3339")
	end, errMax := time.Parse(time.RFC3339, tMax)
	require.NoError(t, errMax, "get_events time_max RFC3339")
	require.Equal(t, wantSpan, end.Sub(start), "get_events range %q..%q span", tMin, tMax)
}

func TestHTTPContextConsultClient_Close(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		client *HTTPContextConsultClient
	}{
		{name: "nil client", client: nil},
		{name: "zero value without mcp client", client: &HTTPContextConsultClient{}},
		{name: "constructed without a session", client: NewHTTPContextConsultClient("http://127.0.0.1:1", "")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.NoError(t, tc.client.Close(), "Close()")
		})
	}
}

// newMemoryMCPServer serves coven's memory_search tool at /mcp from an
// in-process go-sdk streamable server. It records the last call arguments and
// the last HTTP request headers.
func newMemoryMCPServer(t *testing.T, parts []string, fail bool, gotArgs *atomic.Value, gotHeader *atomic.Value) string {
	t.Helper()
	srv := mcp.NewServer(&mcp.Implementation{Name: "fake-coven-mcp", Version: "1.0"}, nil)
	srv.AddTool(&mcp.Tool{Name: "memory_search", InputSchema: map[string]any{"type": "object"}}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		var args map[string]any
		if len(req.Params.Arguments) > 0 {
			assert.NoError(t, json.Unmarshal(req.Params.Arguments, &args), "json.Unmarshal arguments")
		}
		if gotArgs != nil {
			gotArgs.Store(args)
		}
		content := make([]mcp.Content, 0, len(parts))
		for _, p := range parts {
			content = append(content, &mcp.TextContent{Text: p})
		}
		return &mcp.CallToolResult{IsError: fail, Content: content}, nil
	})
	mcpHandler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return srv }, nil)
	mux := http.NewServeMux()
	mux.HandleFunc("/mcp", func(w http.ResponseWriter, r *http.Request) {
		if gotHeader != nil {
			gotHeader.Store(r.Header.Clone())
		}
		mcpHandler.ServeHTTP(w, r)
	})
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return ts.URL
}

type bearerRoundTripper struct {
	base  http.RoundTripper
	token string
}

func (b bearerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(clone)
}

func TestHTTPContextConsultClient_ConsultMemory(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		urlMode     string
		query       string
		parts       []string
		fail        bool
		bearerToken string
		wantText    string
		wantErr     string
		wantNoCall  bool
	}{
		{
			name:     "extracts and joins json facts",
			query:    "  coffee preference  ",
			parts:    []string{`{"facts":[{"fact_text":"User prefers coffee"},{"fact_text":"Office on 3rd floor"}],"count":2}`},
			wantText: "User prefers coffee\nOffice on 3rd floor",
		},
		{
			name:     "url already ending in /mcp works without duplicating path",
			urlMode:  "with_mcp_suffix",
			query:    "dentist",
			parts:    []string{`{"facts":[{"fact_text":"Dentist is Dr. Lee"}],"count":1}`},
			wantText: "Dentist is Dr. Lee",
		},
		{
			name:     "empty facts json falls back",
			query:    "unknown",
			parts:    []string{`{"facts":[],"count":0}`},
			wantText: "No relevant memory context found.",
		},
		{
			name:     "non-json text returned trimmed directly",
			query:    "raw",
			parts:    []string{"  Plain memory note  "},
			wantText: "Plain memory note",
		},
		{
			name:       "blank query skips request",
			query:      "   ",
			wantText:   "No relevant memory context found.",
			wantNoCall: true,
		},
		{
			name:    "isError tool result is propagated",
			query:   "dentist",
			parts:   []string{"forbidden"},
			fail:    true,
			wantErr: "tool returned error: forbidden",
		},
		{
			name:       "closed endpoint fails session init",
			urlMode:    "closed",
			query:      "dentist",
			wantErr:    "session init failed",
			wantNoCall: true,
		},
		{
			name:       "empty url returns unavailable",
			urlMode:    "none",
			query:      "dentist",
			wantText:   "Memory consultation unavailable (no Coven configured)",
			wantNoCall: true,
		},
		{
			name:        "WithCovenHTTPClient injects bearer header",
			query:       "auth check",
			parts:       []string{`{"facts":[{"fact_text":"Authorized fact"}],"count":1}`},
			bearerToken: "sa-test-token",
			wantText:    "Authorized fact",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var gotArgs, gotHeader atomic.Value
			memURL := newMemoryMCPServer(t, tc.parts, tc.fail, &gotArgs, &gotHeader)
			switch tc.urlMode {
			case "none":
				memURL = ""
			case "closed":
				dead := httptest.NewServer(http.NotFoundHandler())
				dead.Close()
				memURL = dead.URL
			case "with_mcp_suffix":
				memURL += "/mcp"
			}

			var opts []ConsultOption
			if tc.bearerToken != "" {
				opts = append(opts, WithCovenHTTPClient(&http.Client{
					Timeout:   5 * time.Second,
					Transport: bearerRoundTripper{base: http.DefaultTransport, token: tc.bearerToken},
				}))
			}

			client := NewHTTPContextConsultClient("", memURL, opts...)
			t.Cleanup(func() {
				assert.NoError(t, client.Close(), "Close()")
			})
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			res, err := client.ConsultMemory(ctx, tc.query)
			assertMemoryResult(t, res, err, tc.wantText, tc.wantErr)
			if tc.wantErr != "" {
				return
			}
			args, _ := gotArgs.Load().(map[string]any)
			hdr, _ := gotHeader.Load().(http.Header)
			assertMemoryCall(t, args, hdr, tc.wantNoCall, tc.query, tc.bearerToken)
		})
	}
}

func assertMemoryResult(t *testing.T, res string, err error, wantText, wantErr string) {
	t.Helper()
	if wantErr != "" {
		require.ErrorContains(t, err, wantErr, "ConsultMemory()")
		return
	}
	require.NoError(t, err, "ConsultMemory()")
	require.Equal(t, wantText, res, "ConsultMemory()")
}

func assertMemoryCall(t *testing.T, args map[string]any, hdr http.Header, wantNoCall bool, query, bearerToken string) {
	t.Helper()
	if wantNoCall {
		require.Nil(t, args, "memory_search called with")
		return
	}
	require.Equal(t, strings.TrimSpace(query), args["query"], "memory_search query (args %v)", args)
	require.Equal(t, float64(10), args["limit"], "memory_search limit (args %v)", args)
	if bearerToken != "" {
		require.Equal(t, "Bearer "+bearerToken, hdr.Get("Authorization"), "Authorization header")
	}
}

func withTestCovenURL(url string) ConsultOption {
	return func(c *HTTPContextConsultClient) { c.covenURL = url }
}

func TestNewHTTPContextConsultClient_TraceHeaders(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		withParent bool
	}{
		{name: "coven consult continues the caller trace", withParent: true},
		{name: "coven consult roots a trace without a caller"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var gotHeader atomic.Value
			srvURL := newMemoryMCPServer(t, []string{`{"facts":[{"fact_text":"remembered"}],"count":1}`}, false, nil, &gotHeader)
			ctx, parentTraceID := fakes.TraceCaller(tc.withParent)
			client := NewHTTPContextConsultClient("", "", withTestCovenURL(srvURL))
			t.Cleanup(func() { _ = client.Close() })
			_, err := client.ConsultMemory(ctx, "dentist")
			require.NoError(t, err, "ConsultMemory")
			got, _ := gotHeader.Load().(http.Header)
			id := fakes.HeaderTraceID(got)
			assert.NotEmpty(t, id, "traceparent")
			assert.Equal(t, tc.withParent, id == parentTraceID, "traceparent %q, caller trace %q, want continues", got.Get("Traceparent"), parentTraceID)
		})
	}
}
