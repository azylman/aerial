package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/mcp/kernel-mcp/internal/config"
	"github.com/azylman/aerial/pkg/httpkittest"
)

func newRoutesMux() http.Handler {
	cfg := &config.Config{}
	return NewHTTPMux(NewServer(cfg, NewCDPClient(cfg)))
}

func postKernelMCP(t *testing.T, mux http.Handler, method string, params any) []byte {
	t.Helper()
	reqBytes, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	require.NoError(t, err, "marshal %s request", method)
	req := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(reqBytes))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w.Body.Bytes()
}

func decodeToolCallResponse(t *testing.T, body []byte) (string, bool) {
	t.Helper()
	var resp struct {
		Result struct {
			Content []struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				MIMEType string `json:"mimeType"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(body, &resp), "decode %q", body)
	if resp.Error != nil {
		return "rpc error: " + resp.Error.Message, true
	}
	parts := make([]string, 0, len(resp.Result.Content))
	for _, c := range resp.Result.Content {
		if c.Type == "image" {
			parts = append(parts, "["+c.MIMEType+"]")
			continue
		}
		parts = append(parts, c.Text)
	}
	return strings.Join(parts, "\n"), resp.Result.IsError
}

func TestServer_HTTPRoutesTable(t *testing.T) {
	httpkittest.StubCoverageWriters(t, nil, nil)
	mux := newRoutesMux()

	tests := []struct {
		name       string
		method     string
		path       string
		wantStatus int
		wantSubstr string
	}{
		{"health GET returns 200", http.MethodGet, "/health", http.StatusOK, `"status":"ok"`},
		{"health HEAD returns 200", http.MethodHead, "/health", http.StatusOK, ""},
		{"health POST returns 405", http.MethodPost, "/health", http.StatusMethodNotAllowed, "Method not allowed"},
		{"coverage flush returns 200", http.MethodGet, "/debug/coverage/flush", http.StatusOK, ""},
		{"mcp GET returns ready banner", http.MethodGet, "/mcp", http.StatusOK, "kernel-mcp ready"},
		{"mcp empty body returns 400", http.MethodPost, "/mcp", http.StatusBadRequest, "Empty request body"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, http.NoBody))
			require.Equal(t, tc.wantStatus, w.Code, "status")
			require.Contains(t, w.Body.String(), tc.wantSubstr, "body")
		})
	}
}

func TestServerInstructions(t *testing.T) {
	t.Parallel()
	_, cfg := startFakeCDPServer(t, fakeCDPOptions{})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })
	ts := httptest.NewServer(NewHTTPMux(NewServer(cfg, client)))
	t.Cleanup(ts.Close)

	mcpClient := mcp.NewClient(&mcp.Implementation{Name: "instructions-test", Version: "1.0.0"}, nil)
	session, err := mcpClient.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint:             ts.URL + "/mcp",
		HTTPClient:           ts.Client(),
		DisableStandaloneSSE: true,
	}, nil)
	require.NoError(t, err, "Connect")
	defer func() { _ = session.Close() }()

	assert.Equal(t, "kernel-mcp", session.InitializeResult().ServerInfo.Name)
	got := session.InitializeResult().Instructions
	require.NotEmpty(t, got)
	require.LessOrEqual(t, len(got), 1024)
}

func TestServer_ToolsList(t *testing.T) {
	t.Parallel()
	var resp struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	body := postKernelMCP(t, newRoutesMux(), "tools/list", map[string]any{})
	require.NoError(t, json.Unmarshal(body, &resp), "decode %q", body)
	got := make([]string, 0, len(resp.Result.Tools))
	for _, tool := range resp.Result.Tools {
		got = append(got, tool.Name)
	}
	slices.Sort(got)
	want := []string{
		"browser_back", "browser_click", "browser_close_tab",
		"browser_focus_tab", "browser_get_content", "browser_list_tabs",
		"browser_navigate", "browser_open_tab", "browser_press_key",
		"browser_screenshot", "browser_scroll", "browser_snapshot",
		"browser_type",
	}
	require.Equal(t, want, got, "tools")
}

// callKernelToolWithTab opens a tab first (when openTab is true) and calls tool with
// "{{TAB}}" replaced by the opened tab_id.
func callKernelToolWithTab(t *testing.T, fake fakeCDPOptions, openTab bool, tool, args string) (string, bool) {
	t.Helper()
	_, cfg := startFakeCDPServer(t, fake)
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })
	mux := NewHTTPMux(NewServer(cfg, client))

	tabID := ""
	if openTab {
		tab, err := client.OpenTab(t.Context(), "https://example.com")
		require.NoError(t, err)
		tabID = tab.TabID
	}
	resolvedArgs := strings.ReplaceAll(args, "{{TAB}}", tabID)
	body := postKernelMCP(t, mux, "tools/call", map[string]any{"name": tool, "arguments": json.RawMessage(resolvedArgs)})
	return decodeToolCallResponse(t, body)
}

func TestServer_ToolsExecutionTable(t *testing.T) {
	t.Parallel()
	none := fakeCDPOptions{}
	evalFails := fakeCDPFailOn("Runtime.evaluate")
	navFails := fakeCDPFailOn("Page.navigate")
	clickFails := fakeCDPFailOn("Input.dispatchMouseEvent")
	const evalErr = "cdp error -32000: Runtime.evaluate failed"
	const navErr = "Page.navigate: cdp error -32000: Page.navigate failed"
	const clickErr = "mouseMoved: cdp error -32000: Input.dispatchMouseEvent failed"

	tests := []struct {
		name      string
		openTab   bool
		tool      string
		args      string
		fake      fakeCDPOptions
		wantText  string
		wantError bool
	}{
		{"open_tab default blank", false, "browser_open_tab", `{}`, none, `"tab_id":"tab-1"`, false},
		{"open_tab with url", false, "browser_open_tab", `{"url":"https://example.com"}`, none, `"url":"https://example.com"`, false},
		{"open_tab create failure", false, "browser_open_tab", `{}`, fakeCDPFailOn("Target.createTarget"), "Failed to open tab:", true},
		{"close_tab blank tab_id", false, "browser_close_tab", `{"tab_id":"  "}`, none, errTabIDRequired, true},
		{"close_tab unknown", false, "browser_close_tab", `{"tab_id":"nope"}`, none, "Failed to close tab:", true},
		{"close_tab success", true, "browser_close_tab", `{"tab_id":"{{TAB}}"}`, none, `{"closed":true,"tab_id":"tab-1"}`, false},
		{"focus_tab blank tab_id", false, "browser_focus_tab", `{"tab_id":"  "}`, none, errTabIDRequired, true},
		{"focus_tab unknown", false, "browser_focus_tab", `{"tab_id":"nope"}`, none, "Failed to focus tab:", true},
		{"focus_tab success", true, "browser_focus_tab", `{"tab_id":"{{TAB}}"}`, none, `"focused":true`, false},
		{"list_tabs returns managed tabs", true, "browser_list_tabs", `{}`, none, `"tab_id":"tab-1"`, false},
		{"list_tabs failure", false, "browser_list_tabs", `{}`, fakeCDPFailOn("Target.getTargets"), "Failed to list tabs:", true},
		{"navigate blank tab_id", false, "browser_navigate", `{"tab_id":"  ","url":"https://example.com"}`, none, errTabIDRequired, true},
		{"navigate blank url", true, "browser_navigate", `{"tab_id":"{{TAB}}","url":"  "}`, none, "Argument 'url' is required and must be a valid URL string", true},
		{"navigate failure", true, "browser_navigate", `{"tab_id":"{{TAB}}","url":"https://example.com"}`, navFails, "Navigation failed: " + navErr, true},
		{"navigate success", true, "browser_navigate", `{"tab_id":"{{TAB}}","url":"https://example.com"}`, none, "Navigated to https://example.com", false},
		{"kernel_ alias", true, "kernel_browser_navigate", `{"tab_id":"{{TAB}}","url":"https://example.com"}`, none, "Navigated to https://example.com", false},
		{"back blank tab_id", false, "browser_back", `{"tab_id":"  "}`, none, errTabIDRequired, true},
		{"back success", true, "browser_back", `{"tab_id":"{{TAB}}"}`, none, "Navigated back to https://example.com/prev", false},
		{
			"back at index 0 returns error", true, "browser_back", `{"tab_id":"{{TAB}}"}`,
			fakeCDPOptions{navHistory: &fakeNavHistory{CurrentIndex: 0, Entries: []fakeNavEntry{{ID: 1, URL: "https://example.com"}}}},
			"Back navigation failed: no previous history entry", true,
		},
		{"snapshot blank tab_id", false, "browser_snapshot", `{"tab_id":"  "}`, none, errTabIDRequired, true},
		{"snapshot redacts card PII", true, "browser_snapshot", `{"tab_id":"{{TAB}}"}`, none, `"text":"Pay [REDACTED_CARD]"`, false},
		{"snapshot eval failure", true, "browser_snapshot", `{"tab_id":"{{TAB}}","selector":"button","maxResults":10}`, evalFails, "Snapshot failed: " + evalErr, true},
		{"get_content blank tab_id", false, "browser_get_content", `{"tab_id":"  "}`, none, errTabIDRequired, true},
		{"get_content redacts cards", true, "browser_get_content", `{"tab_id":"{{TAB}}","selector":"body","maxLength":99}`, none, "card [REDACTED_CARD] here", false},
		{"get_content legacy max_chars alias", true, "browser_get_content", `{"tab_id":"{{TAB}}","max_chars":5}`, none, `"text":"Produ\n...[truncated]"`, false},
		{"get_content eval error", true, "browser_get_content", `{"tab_id":"{{TAB}}"}`, evalFails, "Content extraction failed: " + evalErr, true},
		{"click blank tab_id", false, "browser_click", `{"tab_id":"  ","selector":".btn"}`, none, errTabIDRequired, true},
		{"click blank selector and no coords", true, "browser_click", `{"tab_id":"{{TAB}}","selector":""}`, none, "Argument 'selector' or both 'x' and 'y' coordinates are required", true},
		{"click element not found", true, "browser_click", `{"tab_id":"{{TAB}}","selector":"#missing"}`, none, "Element not found for selector: #missing", true},
		{"click eval failure", true, "browser_click", `{"tab_id":"{{TAB}}","selector":".btn"}`, evalFails, "Click script evaluation failed: " + evalErr, true},
		{"click success", true, "browser_click", `{"tab_id":"{{TAB}}","selector":".btn","index":0}`, none, `{"clicked":true,"tag":"button","text":"Add to Cart","trusted":true}`, false},
		{"click trusted dispatch failure", true, "browser_click", `{"tab_id":"{{TAB}}","selector":".btn"}`, clickFails, "Dispatch trusted click failed: " + clickErr, true},
		{"click direct coordinates", true, "browser_click", `{"tab_id":"{{TAB}}","x":250,"y":180}`, none, `{"clicked":true,"trusted":true,"x":250,"y":180}`, false},
		{"click direct coordinates dispatch failure", true, "browser_click", `{"tab_id":"{{TAB}}","x":250,"y":180}`, clickFails, "Dispatch trusted click failed: " + clickErr, true},
		{
			"click reports opened popup tab", true, "browser_click", `{"tab_id":"{{TAB}}","selector":".btn"}`,
			fakeCDPOptions{openTabOnClick: &cdpTargetInfo{TargetID: "popup-1", Type: targetTypePage, Title: "Popup", URL: "https://example.com/popup"}},
			`"opened_tab_id":"popup-1","opened_url":"https://example.com/popup"`, false,
		},
		{"scroll blank tab_id", false, "browser_scroll", `{"tab_id":"  ","deltaY":500}`, none, errTabIDRequired, true},
		{"scroll failure", true, "browser_scroll", `{"tab_id":"{{TAB}}","deltaY":500}`, clickFails, "Scroll failed: mouseWheel: cdp error -32000: Input.dispatchMouseEvent failed", true},
		{"type blank tab_id", false, "browser_type", `{"tab_id":"  ","text":"hello"}`, none, errTabIDRequired, true},
		{"type focused element without selector", true, "browser_type", `{"tab_id":"{{TAB}}","text":"hello"}`, none, `{"trusted":true,"typed":true}`, false},
		{"type partial coordinates only x", true, "browser_type", `{"tab_id":"{{TAB}}","x":100,"text":"hello"}`, none, "Both 'x' and 'y' coordinates are required when using coordinate typing", true},
		{"type coordinate typing success", true, "browser_type", `{"tab_id":"{{TAB}}","x":250,"y":180,"text":"hello"}`, none, `{"trusted":true,"typed":true,"x":250,"y":180}`, false},
		{"type coordinate click failure", true, "browser_type", `{"tab_id":"{{TAB}}","x":250,"y":180,"text":"hello"}`, clickFails, "Dispatch trusted click failed: " + clickErr, true},
		{"type coordinate clear failure", true, "browser_type", `{"tab_id":"{{TAB}}","x":250,"y":180,"text":"hello"}`, fakeCDPFailOn("Input.dispatchKeyEvent"), "Clear focused input failed:", true},
		{"type coordinate insertText failure", true, "browser_type", `{"tab_id":"{{TAB}}","x":250,"y":180,"text":"é","clear":false}`, fakeCDPFailOn("Input.insertText"), "Type text failed:", true},
		{"type not found", true, "browser_type", `{"tab_id":"{{TAB}}","selector":"#missing","text":"hello"}`, none, "Element not found for selector: #missing", true},
		{"type eval failure", true, "browser_type", `{"tab_id":"{{TAB}}","selector":"input","text":"hello"}`, evalFails, "Focus evaluation failed:", true},
		{"type selector clear failure", true, "browser_type", `{"tab_id":"{{TAB}}","selector":"input","text":"hello"}`, fakeCDPFailOn("Input.dispatchKeyEvent"), "Clear focused input failed:", true},
		{"type selector ascii key failure", true, "browser_type", `{"tab_id":"{{TAB}}","selector":"input","text":"hello","clear":false}`, fakeCDPFailOn("Input.dispatchKeyEvent"), "Type text failed:", true},
		{"type insertText failure", true, "browser_type", `{"tab_id":"{{TAB}}","selector":"input","text":"é","clear":false}`, fakeCDPFailOn("Input.insertText"), "Type text failed:", true},
		{"type click best effort", true, "browser_type", `{"tab_id":"{{TAB}}","selector":"input","text":"hello"}`, clickFails, `{"trusted":true,"typed":true}`, false},
		{"type success", true, "browser_type", `{"tab_id":"{{TAB}}","selector":"input","text":"chair","clear":true}`, none, `{"trusted":true,"typed":true}`, false},
		{"press_key blank tab_id", false, "browser_press_key", `{"tab_id":"  ","key":"Enter"}`, none, errTabIDRequired, true},
		{"press_key blank key", true, "browser_press_key", `{"tab_id":"{{TAB}}","key":"  "}`, none, "Argument 'key' is required", true},
		{"press_key partial coords", true, "browser_press_key", `{"tab_id":"{{TAB}}","key":"Enter","x":10}`, none, "Both 'x' and 'y' coordinates are required when using coordinate key press", true},
		{"press_key unsupported key", true, "browser_press_key", `{"tab_id":"{{TAB}}","key":"F5"}`, none, "Key press failed: unsupported key", true},
		{"press_key focused element", true, "browser_press_key", `{"tab_id":"{{TAB}}","key":"ArrowDown"}`, none, `{"key":"ArrowDown","pressed":true,"repeat":1}`, false},
		{"press_key coordinate click", true, "browser_press_key", `{"tab_id":"{{TAB}}","key":"Enter","x":250,"y":180}`, none, `{"key":"Enter","pressed":true,"repeat":1,"x":250,"y":180}`, false},
		{"press_key coordinate click failure", true, "browser_press_key", `{"tab_id":"{{TAB}}","key":"Enter","x":250,"y":180}`, clickFails, "Dispatch trusted click failed:", true},
		{"press_key dispatch failure", true, "browser_press_key", `{"tab_id":"{{TAB}}","key":"Enter"}`, fakeCDPFailOn("Input.dispatchKeyEvent"), "Key press failed:", true},
		{"press_key repeat over limit", true, "browser_press_key", `{"tab_id":"{{TAB}}","key":"ArrowDown","repeat":51}`, none, "Argument 'repeat' must be between 1 and 50", true},
		{"screenshot blank tab_id", false, "browser_screenshot", `{"tab_id":"  "}`, none, errTabIDRequired, true},
		{"screenshot failure", true, "browser_screenshot", `{"tab_id":"{{TAB}}"}`, fakeCDPFailOn("Page.captureScreenshot"), "Screenshot capture failed: cdp error -32000: Page.captureScreenshot failed", true},
		{"screenshot default png image", true, "browser_screenshot", `{"tab_id":"{{TAB}}"}`, none, "[image/png]\nScreenshot captured (png)", false},
		{"screenshot jpeg mime type", true, "browser_screenshot", `{"tab_id":"{{TAB}}","format":" JPEG "}`, none, "[image/jpeg]\nScreenshot captured (jpeg)", false},
		{
			"screenshot undecodable data falls back to text", true, "browser_screenshot", `{"tab_id":"{{TAB}}"}`,
			fakeCDPOptions{screenshotData: "not-base64!"},
			`{"data":"not-base64!","format":"png"}`, false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, gotError := callKernelToolWithTab(t, tc.fake, tc.openTab, tc.tool, tc.args)
			require.Contains(t, got, tc.wantText, "text")
			require.Equal(t, tc.wantError, gotError, "isError (text %q)", got)
		})
	}
}

func TestServer_ScrollDispatchesMouseWheelParams(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name                             string
		args                             string
		wantX, wantY, wantDX, wantDeltaY int
	}{
		{"defaults", `{"tab_id":"{{TAB}}"}`, 640, 400, 0, 400},
		{"custom", `{"tab_id":"{{TAB}}","deltaX":50,"deltaY":-250,"x":320,"y":180}`, 320, 180, 50, -250},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fakeSrv, cfg := startFakeCDPServer(t, fakeCDPOptions{})
			client := NewCDPClient(cfg)
			t.Cleanup(func() { _ = client.Close() })
			tab, err := client.OpenTab(t.Context(), "https://example.com")
			require.NoError(t, err)
			mux := NewHTTPMux(NewServer(cfg, client))
			resolved := strings.ReplaceAll(tc.args, "{{TAB}}", tab.TabID)
			body := postKernelMCP(t, mux, "tools/call", map[string]any{
				"name":      "browser_scroll",
				"arguments": json.RawMessage(resolved),
			})
			require.Contains(t, string(body), `\"scrolled\":true`, "unexpected scroll response")
			got := fakeSrv.getLastMouseEvent()
			require.Equal(t, "mouseWheel", got.Type)
			require.Equal(t, tc.wantX, got.X)
			require.Equal(t, tc.wantY, got.Y)
			require.Equal(t, tc.wantDX, got.DeltaX)
			require.Equal(t, tc.wantDeltaY, got.DeltaY)
		})
	}
}

func TestServer_TypeSelectorTrustedClearNoSyntheticEvents(t *testing.T) {
	t.Parallel()
	fakeSrv, cfg := startFakeCDPServer(t, fakeCDPOptions{})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })
	tab, err := client.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)
	mux := NewHTTPMux(NewServer(cfg, client))

	body := postKernelMCP(t, mux, "tools/call", map[string]any{
		"name":      "browser_type",
		"arguments": json.RawMessage(`{"tab_id":"` + tab.TabID + `","selector":"input","text":"Hi!","clear":true}`),
	})
	got, isErr := decodeToolCallResponse(t, body)
	require.False(t, isErr)
	require.Contains(t, got, `"typed":true`)

	for _, expr := range fakeSrv.getEvalExprs() {
		assert.NotContains(t, expr, `el.value = ""`)
		assert.NotContains(t, expr, `Event("input"`)
		assert.NotContains(t, expr, `Event("change"`)
	}

	keys := fakeSrv.getKeyEvents()
	require.Len(t, keys, 10)
	assert.Equal(t, "a", keys[0].Key)
	assert.Equal(t, 2, keys[0].Modifiers)
	assert.Equal(t, keyBackspace, keys[2].Key)
	assert.Equal(t, "H", keys[4].Key)
	assert.Equal(t, 8, keys[4].Modifiers)
	assert.Equal(t, "i", keys[6].Key)
	assert.Equal(t, "!", keys[8].Key)
	assert.Equal(t, 8, keys[8].Modifiers)
}

func TestRunServer_Execution(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		port     string
		canceled bool
		wantErr  string
	}{
		{"clean shutdown on context cancel", "0", true, ""},
		{"invalid port returns listen error", "-1", false, "invalid port"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tc.canceled {
				cancel()
			}
			checkCDPErr(t, "RunServer", RunServer(ctx, &config.Config{Port: tc.port}), tc.wantErr)
		})
	}
}

func makeTestPNGBase64(t *testing.T, w, h int) (string, []byte) {
	t.Helper()
	raw := encodeTestPNG(t, makeSolidRGBA(w, h, color.RGBA{R: 255, G: 255, B: 255, A: 255}))
	return base64.StdEncoding.EncodeToString(raw), raw
}

func decodeToolCallFull(t *testing.T, body []byte) (string, []byte, string, bool) {
	t.Helper()
	var resp struct {
		Result struct {
			Content []struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				Data     string `json:"data"`
				MIMEType string `json:"mimeType"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	require.NoError(t, json.Unmarshal(body, &resp), "decode %q", body)
	require.Nil(t, resp.Error, "unexpected rpc error")
	var mimeType string
	var imgBytes []byte
	var texts []string
	for _, c := range resp.Result.Content {
		if c.Type == "image" {
			b, err := base64.StdEncoding.DecodeString(c.Data)
			require.NoError(t, err)
			imgBytes = b
			mimeType = c.MIMEType
			continue
		}
		texts = append(texts, c.Text)
	}
	return mimeType, imgBytes, strings.Join(texts, "\n"), resp.Result.IsError
}

func callKernelToolFull(t *testing.T, fake fakeCDPOptions, tool, args string) (*fakeCDPServer, string, []byte, string, bool) {
	t.Helper()
	fakeSrv, cfg := startFakeCDPServer(t, fake)
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })
	tab, err := client.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)
	mux := NewHTTPMux(NewServer(cfg, client))
	resolvedArgs := strings.ReplaceAll(args, "{{TAB}}", tab.TabID)
	body := postKernelMCP(t, mux, "tools/call", map[string]any{"name": tool, "arguments": json.RawMessage(resolvedArgs)})
	mimeType, imgBytes, text, isErr := decodeToolCallFull(t, body)
	return fakeSrv, mimeType, imgBytes, text, isErr
}

func TestServer_OverlayValidationTable(t *testing.T) {
	t.Parallel()
	const (
		errInvalidOverlay = "Argument 'overlay' must be one of: none, boxes, grid"
		errNeedsShot      = "Argument 'overlay' requires 'screenshot: true'"
		errPNGOnly        = "Argument 'overlay' is only supported with format 'png'"
	)
	none := fakeCDPOptions{}

	tests := []struct {
		name      string
		tool      string
		args      string
		wantText  string
		wantError bool
	}{
		{"click invalid overlay", "browser_click", `{"tab_id":"{{TAB}}","x":10,"y":10,"screenshot":true,"overlay":"heatmap"}`, errInvalidOverlay, true},
		{"click overlay without screenshot", "browser_click", `{"tab_id":"{{TAB}}","x":10,"y":10,"overlay":"boxes"}`, errNeedsShot, true},
		{"click overlay none without screenshot", "browser_click", `{"tab_id":"{{TAB}}","x":10,"y":10,"overlay":"none"}`, `"clicked":true`, false},
		{"scroll invalid overlay", "browser_scroll", `{"tab_id":"{{TAB}}","overlay":"dots"}`, errInvalidOverlay, true},
		{"scroll overlay without screenshot", "browser_scroll", `{"tab_id":"{{TAB}}","overlay":"grid"}`, errNeedsShot, true},
		{"type invalid overlay", "browser_type", `{"tab_id":"{{TAB}}","text":"hi","overlay":"dots"}`, errInvalidOverlay, true},
		{"type overlay without screenshot", "browser_type", `{"tab_id":"{{TAB}}","text":"hi","overlay":"boxes"}`, errNeedsShot, true},
		{"press_key invalid overlay", "browser_press_key", `{"tab_id":"{{TAB}}","key":"Enter","overlay":"dots"}`, errInvalidOverlay, true},
		{"press_key overlay without screenshot", "browser_press_key", `{"tab_id":"{{TAB}}","key":"Enter","overlay":"grid"}`, errNeedsShot, true},
		{"screenshot invalid overlay", "browser_screenshot", `{"tab_id":"{{TAB}}","overlay":"dots"}`, errInvalidOverlay, true},
		{"screenshot overlay with jpeg rejected", "browser_screenshot", `{"tab_id":"{{TAB}}","format":"jpeg","overlay":"boxes"}`, errPNGOnly, true},
		{"screenshot overlay with webp rejected", "browser_screenshot", `{"tab_id":"{{TAB}}","format":"webp","overlay":"grid"}`, errPNGOnly, true},
		{"screenshot overlay none with jpeg allowed", "browser_screenshot", `{"tab_id":"{{TAB}}","format":"jpeg","overlay":"none"}`, "Screenshot captured (jpeg)", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fakeSrv, mimeType, _, got, gotErr := callKernelToolFull(t, none, tc.tool, tc.args)
			require.Equal(t, tc.wantError, gotErr, "isError (text %q)", got)
			require.Contains(t, got, tc.wantText)
			if tc.name == "screenshot overlay none with jpeg allowed" {
				assert.Equal(t, "image/jpeg", mimeType)
			}
			if tc.wantError {
				assert.Empty(t, fakeSrv.getMouseEvents(), "invalid overlay must reject before mutating page")
				assert.Empty(t, fakeSrv.getKeyEvents(), "invalid overlay must reject before pressing keys")
			}
		})
	}
}

func TestServer_HybridVisualActionsAndOverlaysTable(t *testing.T) {
	t.Parallel()
	// 2x DPR: 150x120 CSS viewport mapped onto a 300x240 PNG so tests fail if
	// applyVisualOverlay ignores GetViewportMetrics and uses png.DecodeConfig.
	// Both CSS x=100 and y=100 fall inside 150x120 so grid lines are rendered.
	pngB64, rawPNG := makeTestPNGBase64(t, 300, 240)
	boxesEval := []fakeCDPEval{
		{
			match: "checkVisibility",
			value: map[string]any{
				"elements": []map[string]any{
					{"index": 0, "tag": "button", "text": "Pay 4111-2222-3333-4444", "x": 75, "y": 60, "width": 40, "height": 20},
				},
			},
		},
	}
	layout150 := map[string]any{
		"cssVisualViewport": map[string]any{"clientWidth": 150, "clientHeight": 120},
	}
	baseOpts := fakeCDPOptions{screenshotData: pngB64, layoutMetrics: layout150, evals: boxesEval}

	tests := []struct {
		name         string
		tool         string
		args         string
		wantSubstr   []string
		wantNoSubstr []string
		wantModified bool
	}{
		{
			name:         "click screenshot without overlay",
			tool:         "browser_click",
			args:         `{"tab_id":"{{TAB}}","x":50,"y":60,"screenshot":true}`,
			wantSubstr:   []string{`"clicked":true`, `"viewport":{"height":120,"width":150}`},
			wantNoSubstr: []string{`"boxes"`, `"overlay_error"`, `"screenshot_error"`},
			wantModified: false,
		},
		{
			name:         "click screenshot with boxes overlay and pii redaction",
			tool:         "browser_click",
			args:         `{"tab_id":"{{TAB}}","x":50,"y":60,"screenshot":true,"overlay":"boxes"}`,
			wantSubstr:   []string{`"clicked":true`, `"viewport":{"height":120,"width":150}`, `"boxes":[{"index":0,"tag":"button","text":"Pay [REDACTED_CARD]","x":75,"y":60}]`},
			wantNoSubstr: []string{`"width":40`, `"height":20`, `"overlay_error"`, `"screenshot_error"`},
			wantModified: true,
		},
		{
			name:         "scroll screenshot with grid overlay",
			tool:         "browser_scroll",
			args:         `{"tab_id":"{{TAB}}","deltaY":200,"screenshot":true,"overlay":"grid"}`,
			wantSubstr:   []string{`"scrolled":true`, `"viewport":{"height":120,"width":150}`},
			wantNoSubstr: []string{`"overlay_error"`, `"screenshot_error"`},
			wantModified: true,
		},
		{
			name:         "type screenshot with viewport",
			tool:         "browser_type",
			args:         `{"tab_id":"{{TAB}}","text":"ok","screenshot":true}`,
			wantSubstr:   []string{`"typed":true`, `"viewport":{"height":120,"width":150}`},
			wantNoSubstr: []string{`"overlay_error"`, `"screenshot_error"`},
			wantModified: false,
		},
		{
			name:         "press_key screenshot with boxes overlay",
			tool:         "browser_press_key",
			args:         `{"tab_id":"{{TAB}}","key":"Enter","screenshot":true,"overlay":"boxes"}`,
			wantSubstr:   []string{`"pressed":true`, `"key":"Enter"`, `"boxes":[{"index":0`},
			wantNoSubstr: []string{`"overlay_error"`, `"screenshot_error"`},
			wantModified: true,
		},
		{
			name:         "screenshot tool with boxes overlay",
			tool:         "browser_screenshot",
			args:         `{"tab_id":"{{TAB}}","overlay":"boxes"}`,
			wantSubstr:   []string{`"format":"png"`, `"overlay":"boxes"`, `"viewport":{"height":120,"width":150}`, `"boxes":[{"index":0,"tag":"button","text":"Pay [REDACTED_CARD]","x":75,"y":60}]`},
			wantNoSubstr: []string{"Screenshot captured", `"overlay_error"`},
			wantModified: true,
		},
		{
			name:         "screenshot tool with grid overlay",
			tool:         "browser_screenshot",
			args:         `{"tab_id":"{{TAB}}","overlay":"grid"}`,
			wantSubstr:   []string{`"format":"png"`, `"overlay":"grid"`, `"viewport":{"height":120,"width":150}`},
			wantNoSubstr: []string{"Screenshot captured", `"overlay_error"`},
			wantModified: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, mimeType, imgBytes, got, gotErr := callKernelToolFull(t, baseOpts, tc.tool, tc.args)
			require.False(t, gotErr, "unexpected error: %s", got)
			assert.Equal(t, "image/png", mimeType)
			require.NotEmpty(t, imgBytes, "expected image/png content")
			for _, sub := range tc.wantSubstr {
				assert.Contains(t, got, sub)
			}
			for _, sub := range tc.wantNoSubstr {
				assert.NotContains(t, got, sub)
			}
			if tc.wantModified {
				assert.NotEqual(t, rawPNG, imgBytes, "expected overlay to modify PNG pixels")
				_, err := png.Decode(bytes.NewReader(imgBytes))
				require.NoError(t, err)
			} else {
				assert.Equal(t, rawPNG, imgBytes)
			}
		})
	}
}

func TestServer_VisualActionGracefulDegradationTable(t *testing.T) {
	t.Parallel()
	pngB64, rawPNG := makeTestPNGBase64(t, 160, 100)
	nonPNGB64 := base64.StdEncoding.EncodeToString([]byte("not-a-valid-png"))
	layout160 := map[string]any{
		"cssVisualViewport": map[string]any{"clientWidth": 160, "clientHeight": 100},
	}

	tests := []struct {
		name       string
		tool       string
		args       string
		fake       fakeCDPOptions
		wantSubstr []string
		wantImg    []byte
		wantError  bool
	}{
		{
			name:       "click screenshot capture error keeps isError false",
			tool:       "browser_click",
			args:       `{"tab_id":"{{TAB}}","x":50,"y":60,"screenshot":true}`,
			fake:       fakeCDPFailOn("Page.captureScreenshot"),
			wantSubstr: []string{`"clicked":true`, `"screenshot_error"`},
			wantError:  false,
		},
		{
			name:       "scroll undecodable screenshot keeps isError false",
			tool:       "browser_scroll",
			args:       `{"tab_id":"{{TAB}}","screenshot":true}`,
			fake:       fakeCDPOptions{screenshotData: "not-base64!"},
			wantSubstr: []string{`"scrolled":true`, `"screenshot_error"`},
			wantError:  false,
		},
		{
			name: "boxes eval failure returns raw image and overlay_error",
			tool: "browser_click",
			args: `{"tab_id":"{{TAB}}","x":50,"y":60,"screenshot":true,"overlay":"boxes"}`,
			fake: fakeCDPOptions{
				screenshotData: pngB64,
				layoutMetrics:  layout160,
				evals:          []fakeCDPEval{{match: "checkVisibility", err: "eval boom"}},
			},
			wantSubstr: []string{`"clicked":true`, `"overlay_error"`, "eval boom", `"viewport":{"height":100,"width":160}`},
			wantImg:    rawPNG,
			wantError:  false,
		},
		{
			name: "boxes invalid json returns raw image and overlay_error",
			tool: "browser_screenshot",
			args: `{"tab_id":"{{TAB}}","overlay":"boxes"}`,
			fake: fakeCDPOptions{
				screenshotData: pngB64,
				layoutMetrics:  layout160,
				evals:          []fakeCDPEval{{match: "checkVisibility", value: "not-an-object"}},
			},
			wantSubstr: []string{`"overlay":"boxes"`, `"overlay_error"`, "unmarshal viewport boxes"},
			wantImg:    rawPNG,
			wantError:  false,
		},
		{
			name: "boxes composite failure returns raw image and overlay_error",
			tool: "browser_screenshot",
			args: `{"tab_id":"{{TAB}}","overlay":"boxes"}`,
			fake: fakeCDPOptions{
				screenshotData: nonPNGB64,
				layoutMetrics:  layout160,
				evals:          []fakeCDPEval{{match: "checkVisibility", value: map[string]any{"elements": []any{}}}},
			},
			wantSubstr: []string{`"overlay":"boxes"`, `"overlay_error"`, "decode png screenshot"},
			wantImg:    []byte("not-a-valid-png"),
			wantError:  false,
		},
		{
			name: "grid composite failure returns raw image and overlay_error",
			tool: "browser_screenshot",
			args: `{"tab_id":"{{TAB}}","overlay":"grid"}`,
			fake: fakeCDPOptions{
				screenshotData: nonPNGB64,
				layoutMetrics:  layout160,
			},
			wantSubstr: []string{`"overlay":"grid"`, `"overlay_error"`, "decode png screenshot"},
			wantImg:    []byte("not-a-valid-png"),
			wantError:  false,
		},
		{
			name: "viewport metrics failure falls back to png header dimensions",
			tool: "browser_click",
			args: `{"tab_id":"{{TAB}}","x":50,"y":60,"screenshot":true}`,
			fake: fakeCDPOptions{
				screenshotData: pngB64,
				faults:         map[string]fakeCDPFault{"Page.getLayoutMetrics": {-32000, "metrics failed"}},
			},
			wantSubstr: []string{`"clicked":true`, `"viewport":{"height":100,"width":160}`},
			wantImg:    rawPNG,
			wantError:  false,
		},
		{
			name:       "screenshot overlay with invalid base64 returns error",
			tool:       "browser_screenshot",
			args:       `{"tab_id":"{{TAB}}","overlay":"grid"}`,
			fake:       fakeCDPOptions{screenshotData: "not-base64!"},
			wantSubstr: []string{"Screenshot overlay failed:"},
			wantError:  true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, mimeType, imgBytes, got, gotErr := callKernelToolFull(t, tc.fake, tc.tool, tc.args)
			require.Equal(t, tc.wantError, gotErr, "isError (text %q)", got)
			for _, sub := range tc.wantSubstr {
				assert.Contains(t, got, sub)
			}
			if tc.wantImg != nil {
				assert.Equal(t, "image/png", mimeType)
				assert.Equal(t, tc.wantImg, imgBytes)
			}
		})
	}
}

func TestServer_TypeScreenshotWaitsSettleOnce(t *testing.T) {
	t.Parallel()
	const settleDelay = 200 * time.Millisecond
	pngB64, rawPNG := makeTestPNGBase64(t, 100, 80)
	_, cfg := startFakeCDPServer(t, fakeCDPOptions{screenshotData: pngB64, settleDelay: settleDelay})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })
	tab, err := client.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)
	mux := NewHTTPMux(NewServer(cfg, client))

	start := time.Now()
	body := postKernelMCP(t, mux, "tools/call", map[string]any{
		"name":      "browser_type",
		"arguments": json.RawMessage(`{"tab_id":"` + tab.TabID + `","text":"a","clear":false,"screenshot":true}`),
	})
	elapsed := time.Since(start)

	mimeType, imgBytes, got, gotErr := decodeToolCallFull(t, body)
	require.False(t, gotErr, got)
	require.Contains(t, got, `"typed":true`)
	assert.Equal(t, "image/png", mimeType)
	assert.Equal(t, rawPNG, imgBytes)
	assert.GreaterOrEqual(t, elapsed, settleDelay, "browser_type with screenshot must settle before capturing")
	assert.Less(t, elapsed, 2*settleDelay, "browser_type with screenshot must settle only once")
}
