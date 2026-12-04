package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/mcp/kernel-mcp/internal/config"
	"github.com/azylman/aerial/pkg/httpkittest"
)

// newRoutesMux builds the kernel-mcp mux around a client that never dials CDP.
func newRoutesMux() http.Handler {
	cfg := &config.Config{}
	return NewHTTPMux(NewServer(cfg, NewCDPClient(cfg)))
}

// postKernelMCP posts one JSON-RPC request to mux and returns the response body.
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
	_, cfg := startFakeCDPServer(t, fakeCDPOptions{})
	client := NewCDPClient(cfg)
	defer client.Close()
	ts := httptest.NewServer(NewHTTPMux(NewServer(cfg, client)))
	t.Cleanup(ts.Close)

	tests := []struct {
		name           string
		path           string
		wantServerName string
		wantTool       string
	}{
		{name: "initialize advertises server identity and browser workflow instructions", path: "/mcp", wantServerName: "kernel-mcp", wantTool: "amazon_add_to_cart"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			mcpClient := mcp.NewClient(&mcp.Implementation{Name: "instructions-test", Version: "1.0.0"}, nil)
			session, err := mcpClient.Connect(context.Background(), &mcp.StreamableClientTransport{
				Endpoint:             ts.URL + tc.path,
				HTTPClient:           ts.Client(),
				DisableStandaloneSSE: true,
			}, nil)
			require.NoError(t, err, "Connect")
			defer func() { _ = session.Close() }()

			assert.Equal(t, tc.wantServerName, session.InitializeResult().ServerInfo.Name, "server name")
			got := session.InitializeResult().Instructions
			require.NotEmpty(t, got, "instructions")
			require.LessOrEqual(t, len(got), 1024, "instructions length")
			assert.Contains(t, got, tc.wantTool, "instructions")
		})
	}
}

func TestServer_ToolsList(t *testing.T) {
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
		"amazon_add_to_cart", "amazon_get_cart", "amazon_search",
		"browser_back", "browser_click", "browser_get_content",
		"browser_list_tabs", "browser_navigate", "browser_press_key",
		"browser_screenshot", "browser_scroll", "browser_snapshot",
		"browser_switch_tab", "browser_type",
	}
	require.Equal(t, want, got, "tools")
}

// callKernelTool calls tool on a fresh server backed by a fake CDP endpoint and
// returns its content rendered as text (images as "[<mime>]") and its isError flag.
func callKernelTool(t *testing.T, fake fakeCDPOptions, tool, args string) (string, bool) {
	t.Helper()
	_, cfg := startFakeCDPServer(t, fake)
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })
	mux := NewHTTPMux(NewServer(cfg, client))
	body := postKernelMCP(t, mux, "tools/call", map[string]any{"name": tool, "arguments": json.RawMessage(args)})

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
		tool      string
		args      string
		fake      fakeCDPOptions
		wantText  string
		wantError bool
	}{
		{"navigate blank url", "browser_navigate", `{"url":"  "}`, none, "Argument 'url' is required and must be a valid URL string", true},
		{"navigate failure", "browser_navigate", `{"url":"https://example.com"}`, navFails, "Navigation failed: " + navErr, true},
		{"navigate success", "browser_navigate", `{"url":"https://example.com"}`, none, "Navigated to https://example.com", false},
		{"kernel_ alias", "kernel_browser_navigate", `{"url":"https://example.com"}`, none, "Navigated to https://example.com", false},
		{"snapshot redacts card PII", "browser_snapshot", `{}`, none, `"text":"Pay [REDACTED_CARD]"`, false},
		{"snapshot eval failure", "browser_snapshot", `{"selector":"button","maxResults":10}`, evalFails, "Snapshot failed: " + evalErr, true},
		{"get_content redacts cards", "browser_get_content", `{"selector":"body","maxLength":99}`, none, "card [REDACTED_CARD] here", false},
		{"get_content legacy max_chars alias", "browser_get_content", `{"max_chars":5}`, none, `"text":"Produ\n...[truncated]"`, false},
		{"get_content eval error", "browser_get_content", `{}`, evalFails, "Content extraction failed: " + evalErr, true},
		{"click blank selector and no coords", "browser_click", `{"selector":""}`, none, "Argument 'selector' or both 'x' and 'y' coordinates are required", true},
		{"click only x without y", "browser_click", `{"x":100}`, none, "Argument 'selector' or both 'x' and 'y' coordinates are required", true},
		{"click element not found", "browser_click", `{"selector":"#missing"}`, none, "Element not found for selector: #missing", true},
		{"click eval failure", "browser_click", `{"selector":".btn"}`, evalFails, "Click script evaluation failed: " + evalErr, true},
		{"click success", "browser_click", `{"selector":".btn"}`, none, `{"clicked":true,"tag":"button","text":"Add to Cart","trusted":true}`, false},
		{
			"click forwards text filter", "browser_click", `{"selector":"button","text":"Checkout"}`,
			fakeCDPOptions{evals: []fakeCDPEval{{match: `const needle = "checkout"`, value: map[string]any{"found": true, "tag": "button", "text": "Checkout Now", "hasRect": true, "x": 120, "y": 340}}}},
			`{"clicked":true,"tag":"button","text":"Checkout Now","trusted":true}`, false,
		},
		{
			"click forwards index", "browser_click", `{"selector":"button","index":2}`,
			fakeCDPOptions{evals: []fakeCDPEval{{match: `const idx = 2;`, value: map[string]any{"found": true, "tag": "button", "text": "Third Button", "hasRect": true, "x": 120, "y": 340}}}},
			`{"clicked":true,"tag":"button","text":"Third Button","trusted":true}`, false,
		},
		{"click direct coordinates", "browser_click", `{"x":250,"y":180}`, none, `{"clicked":true,"trusted":true,"x":250,"y":180}`, false},
		{"click direct coordinates dispatch failure", "browser_click", `{"x":250,"y":180}`, clickFails, "Dispatch trusted click failed: " + clickErr, true},
		{
			"click direct coordinates auto-follows newly opened tab", "browser_click", `{"x":250,"y":180}`,
			fakeCDPOptions{openTabOnClick: &TargetInfo{ID: "popup-xy", Type: "page", Title: "Popup", URL: "https://example.com/popup-xy"}},
			`"switched_target_id":"popup-xy","switched_url":"https://example.com/popup-xy"`, false,
		},
		{
			"click auto-follows newly opened tab", "browser_click", `{"selector":".btn"}`,
			fakeCDPOptions{openTabOnClick: &TargetInfo{ID: "popup-1", Type: "page", Title: "Popup", URL: "https://example.com/popup"}},
			`"switched_target_id":"popup-1","switched_url":"https://example.com/popup"`, false,
		},
		{"click trusted dispatch failure", "browser_click", `{"selector":".btn"}`, clickFails, "Dispatch trusted click failed: " + clickErr, true},
		{"scroll failure", "browser_scroll", `{"deltaY":500}`, clickFails, "Scroll failed: mouseWheel: cdp error -32000: Input.dispatchMouseEvent failed", true},
		{"list_tabs returns open tabs", "browser_list_tabs", `{}`, none, `"id":"page-target-1","title":"Example Home","url":"https://example.com"`, false},
		{"list_tabs failure", "browser_list_tabs", `{}`, fakeCDPOptions{failList: true}, "Failed to list tabs: cdp target query returned status 500", true},
		{"switch_tab blank target_id", "browser_switch_tab", `{"target_id":" "}`, none, "Argument 'target_id' is required", true},
		{"switch_tab unknown target", "browser_switch_tab", `{"target_id":"nope"}`, none, `Failed to switch tab: page target "nope" not found`, true},
		{
			"switch_tab success", "browser_switch_tab", `{"target_id":"tab-2"}`,
			fakeCDPOptions{extraTargets: []TargetInfo{{ID: "tab-2", Type: "page", Title: "Tab Two", URL: "https://example.com/2"}}},
			`{"id":"tab-2","switched":true,"title":"Tab Two","url":"https://example.com/2"}`, false,
		},
		{"back success", "browser_back", `{}`, none, "Navigated back to https://example.com/prev", false},
		{
			"back at index 0 returns error", "browser_back", `{}`,
			fakeCDPOptions{navHistory: &fakeNavHistory{CurrentIndex: 0, Entries: []fakeNavEntry{{ID: 1, URL: "https://example.com"}}}},
			"Back navigation failed: no previous history entry", true,
		},
		{"type focused element without selector", "browser_type", `{"selector":"","text":"hello"}`, none, `{"trusted":true,"typed":true}`, false},
		{"type focused element skips top-frame eval", "browser_type", `{"text":"hello"}`, evalFails, `{"trusted":true,"typed":true}`, false},
		{"type partial coordinates only x", "browser_type", `{"x":100,"text":"hello"}`, none, "Both 'x' and 'y' coordinates are required when using coordinate typing", true},
		{"type partial coordinates only y", "browser_type", `{"y":200,"text":"hello"}`, none, "Both 'x' and 'y' coordinates are required when using coordinate typing", true},
		{"type coordinate typing success with clear", "browser_type", `{"x":250,"y":180,"text":"hello"}`, none, `{"trusted":true,"typed":true,"x":250,"y":180}`, false},
		{"type coordinate typing success without clear", "browser_type", `{"x":250,"y":180,"text":"hello","clear":false}`, fakeCDPFailOn("Input.dispatchKeyEvent"), `{"trusted":true,"typed":true,"x":250,"y":180}`, false},
		{"type coordinate click failure", "browser_type", `{"x":250,"y":180,"text":"hello"}`, clickFails, "Dispatch trusted click failed: " + clickErr, true},
		{"type clear focused input failure", "browser_type", `{"x":250,"y":180,"text":"hello"}`, fakeCDPFailOn("Input.dispatchKeyEvent"), "Clear focused input failed: selectAll keyDown: cdp error -32000: Input.dispatchKeyEvent failed", true},
		{"type coordinate insertText failure", "browser_type", `{"x":250,"y":180,"text":"hello"}`, fakeCDPFailOn("Input.insertText"), "Input.insertText failed: cdp error -32000: Input.insertText failed", true},
		{"type not found", "browser_type", `{"selector":"#missing","text":"hello"}`, none, "Element not found for selector: #missing", true},
		{"type eval failure", "browser_type", `{"selector":"input","text":"hello"}`, evalFails, "Focus evaluation failed: " + evalErr, true},
		{
			"type insertText failure", "browser_type", `{"selector":"input","text":"hello"}`, fakeCDPFailOn("Input.insertText"),
			"Input.insertText failed: cdp error -32000: Input.insertText failed", true,
		},
		{"type success", "browser_type", `{"selector":"input","text":"chair","clear":true}`, none, `{"trusted":true,"typed":true}`, false},
		{"type click best effort", "browser_type", `{"selector":"input","text":"hello"}`, clickFails, `{"trusted":true,"typed":true}`, false},
		{
			"type input events are best effort", "browser_type", `{"selector":"input","text":"hello"}`,
			fakeCDPOptions{evals: []fakeCDPEval{{match: "new Event(", err: "boom"}}},
			`{"trusted":true,"typed":true}`, false,
		},
		{"press_key blank key", "browser_press_key", `{"key":"  "}`, none, "Argument 'key' is required", true},
		{"press_key partial coordinates only x", "browser_press_key", `{"key":"ArrowDown","x":100}`, none, "Both 'x' and 'y' coordinates are required when using coordinate key press", true},
		{"press_key partial coordinates only y", "browser_press_key", `{"key":"ArrowDown","y":200}`, none, "Both 'x' and 'y' coordinates are required when using coordinate key press", true},
		{"press_key negative repeat", "browser_press_key", `{"key":"ArrowDown","repeat":-1}`, none, "Argument 'repeat' must be between 1 and 50", true},
		{"press_key repeat over limit", "browser_press_key", `{"key":"ArrowDown","repeat":51}`, none, "Argument 'repeat' must be between 1 and 50", true},
		{"press_key focused element", "browser_press_key", `{"key":"ArrowDown"}`, none, `{"key":"ArrowDown","pressed":true,"repeat":1}`, false},
		{"press_key coordinate click failure", "browser_press_key", `{"key":"Enter","x":250,"y":180}`, clickFails, "Dispatch trusted click failed: " + clickErr, true},
		{"press_key dispatch failure", "browser_press_key", `{"key":"ArrowDown"}`, fakeCDPFailOn("Input.dispatchKeyEvent"), "Key press failed: Input.dispatchKeyEvent keyDown: cdp error -32000: Input.dispatchKeyEvent failed", true},
		{
			"screenshot failure", "browser_screenshot", `{}`, fakeCDPFailOn("Page.captureScreenshot"),
			"Screenshot capture failed: cdp error -32000: Page.captureScreenshot failed", true,
		},
		{"screenshot default png image and caption", "browser_screenshot", `{}`, none, "[image/png]\nScreenshot captured (png)", false},
		{"screenshot jpeg mime type", "browser_screenshot", `{"format":" JPEG "}`, none, "[image/jpeg]\nScreenshot captured (jpeg)", false},
		{
			"screenshot undecodable data falls back to text", "browser_screenshot", `{}`,
			fakeCDPOptions{screenshotData: "not-base64!"},
			`{"data":"not-base64!","format":"png"}`, false,
		},
		{"search blank query", "amazon_search", `{"query":"   "}`, none, "Argument 'query' is required", true},
		{"search navigate failure", "amazon_search", `{"query":"echo dot"}`, navFails, "Amazon search navigation failed: " + navErr, true},
		{"search eval failure", "amazon_search", `{"query":"echo dot"}`, evalFails, "Amazon search extraction failed: " + evalErr, true},
		{"search sanitizes card PII", "amazon_search", `{"query":"echo dot","maxResults":3}`, none, "Echo Dot with card [REDACTED_CARD]", false},
		{"get_cart sanitizes card PII", "amazon_get_cart", `{}`, none, "Echo Dot [REDACTED_CARD]", false},
		{"get_cart navigation failure", "amazon_get_cart", `{}`, navFails, "Amazon cart navigation failed: " + navErr, true},
		{"get_cart extraction failure", "amazon_get_cart", `{}`, evalFails, "Amazon cart extraction failed: " + evalErr, true},
		{"add_to_cart blank asin", "amazon_add_to_cart", `{"asin":" "}`, none, "Argument 'asin' is required", true},
		{"add_to_cart bad asin", "amazon_add_to_cart", `{"asin":"bad-asin"}`, none, "Invalid ASIN format: bad-asin", true},
		{"add_to_cart navigate failure", "amazon_add_to_cart", `{"asin":"B08N5WRWNW"}`, navFails, "Product navigation failed: " + navErr, true},
		{"add_to_cart locate failure", "amazon_add_to_cart", `{"asin":"B08N5WRWNW"}`, evalFails, "Locate add-to-cart failed: " + evalErr, true},
		{
			"add_to_cart button not found", "amazon_add_to_cart", `{"asin":"B08N5WRWNW"}`,
			fakeCDPOptions{evals: []fakeCDPEval{{match: "#add-to-cart-button", value: map[string]any{}}}},
			"Add to cart button not found for ASIN: B08N5WRWNW", true,
		},
		{"add_to_cart click failure", "amazon_add_to_cart", `{"asin":"B08N5WRWNW"}`, clickFails, "Click add to cart failed: " + clickErr, true},
		{
			"add_to_cart success", "amazon_add_to_cart", `{"asin":"B08N5WRWNW"}`, none,
			`{"added":true,"cartCount":"1","productTitle":"Echo Dot Gen 4","trusted":true}`, false,
		},
		{
			"add_to_cart cart count is best effort", "amazon_add_to_cart", `{"asin":"B08N5WRWNW"}`,
			fakeCDPOptions{evals: []fakeCDPEval{{match: "#nav-cart-count", err: "boom"}}},
			`{"added":true,"cartCount":"","productTitle":"Echo Dot Gen 4","trusted":true}`, false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, gotError := callKernelTool(t, tc.fake, tc.tool, tc.args)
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
		{"defaults", `{}`, 640, 400, 0, 400},
		{"custom", `{"deltaX":50,"deltaY":-250,"x":320,"y":180}`, 320, 180, 50, -250},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fakeSrv, cfg := startFakeCDPServer(t, fakeCDPOptions{})
			client := NewCDPClient(cfg)
			t.Cleanup(func() { _ = client.Close() })
			mux := NewHTTPMux(NewServer(cfg, client))
			body := postKernelMCP(t, mux, "tools/call", map[string]any{
				"name":      "browser_scroll",
				"arguments": json.RawMessage(tc.args),
			})
			require.Contains(t, string(body), `\"scrolled\":true`, "unexpected scroll response")
			got := fakeSrv.getLastMouseEvent()
			require.Equal(t, "mouseWheel", got.Type, "mouseWheel params %+v", got)
			require.Equal(t, tc.wantX, got.X, "mouseWheel params %+v", got)
			require.Equal(t, tc.wantY, got.Y, "mouseWheel params %+v", got)
			require.Equal(t, tc.wantDX, got.DeltaX, "mouseWheel params %+v", got)
			require.Equal(t, tc.wantDeltaY, got.DeltaY, "mouseWheel params %+v", got)
		})
	}
}

func TestServer_PressKeyDispatchesEvents(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		args          string
		wantSubstr    string
		wantKeyEvents int
		wantMods      int
		wantMouseType string
		wantMouseX    int
		wantMouseY    int
	}{
		{
			name:          "coordinate click and repeat forwards modifiers and coordinates",
			args:          `{"key":"Enter","modifiers":["Shift"],"repeat":2,"x":250,"y":180}`,
			wantSubstr:    `\"key\":\"Enter\",\"pressed\":true,\"repeat\":2,\"x\":250,\"y\":180`,
			wantKeyEvents: 4,
			wantMods:      8,
			wantMouseType: "mouseReleased",
			wantMouseX:    250,
			wantMouseY:    180,
		},
		{
			name:          "invalid key rejects before dispatching coordinate click",
			args:          `{"key":"F5","x":250,"y":180}`,
			wantSubstr:    `Key press failed: unsupported key`,
			wantKeyEvents: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fakeSrv, cfg := startFakeCDPServer(t, fakeCDPOptions{})
			client := NewCDPClient(cfg)
			t.Cleanup(func() { _ = client.Close() })
			mux := NewHTTPMux(NewServer(cfg, client))
			body := postKernelMCP(t, mux, "tools/call", map[string]any{
				"name":      "browser_press_key",
				"arguments": json.RawMessage(tc.args),
			})
			require.Contains(t, string(body), tc.wantSubstr, "unexpected press_key response")
			events := fakeSrv.getKeyEvents()
			require.Len(t, events, tc.wantKeyEvents, "key events count")
			for _, ev := range events {
				require.Equal(t, tc.wantMods, ev.Modifiers, "key event modifiers")
			}
			mouse := fakeSrv.getLastMouseEvent()
			require.Equal(t, tc.wantMouseType, mouse.Type, "last mouse event type")
			require.Equal(t, tc.wantMouseX, mouse.X, "last mouse event X")
			require.Equal(t, tc.wantMouseY, mouse.Y, "last mouse event Y")
		})
	}
}

func TestServer_FollowNewTabNilSnapshot(t *testing.T) {
	t.Parallel()
	fakeSrv, cfg := startFakeCDPServer(t, fakeCDPOptions{})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })
	srv := NewServer(cfg, client)
	require.Nil(t, srv.followNewTabAfterClick(context.Background(), nil), "followNewTabAfterClick(nil)")
	require.Empty(t, fakeSrv.getAttachedTarget(), "expected no tab switch on nil snapshot")
	require.Empty(t, client.ActiveTargetID(), "expected no tab switch on nil snapshot")
}

func TestServer_SnapshotTargetIDsError(t *testing.T) {
	t.Parallel()
	_, cfg := startFakeCDPServer(t, fakeCDPOptions{failList: true})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })
	srv := NewServer(cfg, client)
	require.Nil(t, srv.snapshotTargetIDs(context.Background()), "snapshotTargetIDs on list error")
}

func TestRunServer_Execution(t *testing.T) {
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
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.canceled {
				cancel()
			}
			checkCDPErr(t, "RunServer", RunServer(ctx, &config.Config{Port: tc.port}), tc.wantErr)
		})
	}
}
