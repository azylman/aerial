package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/azylman/aerial/mcp/kernel-mcp/internal/config"
	"github.com/azylman/aerial/pkg/httpkit"
	mcpserver "github.com/azylman/aerial/pkg/mcpkit/server"
	"github.com/azylman/aerial/pkg/tracing"
)

const (
	resultKeyTrusted = "trusted"
	errTabIDRequired = "Argument 'tab_id' is required; call browser_open_tab first"
)

// serverInstructions is sent on initialize so clients that defer tool schemas
// still learn how the browser tools fit together.
const serverInstructions = `Isolated per-tab browser automation over 13 generic tools; every tab-scoped tool requires a tab_id handle.
- Lifecycle: call browser_open_tab(url?) -> {tab_id, url, title}, pass tab_id to all operations, and call browser_close_tab(tab_id) when done (idle tabs auto-close). Use browser_list_tabs to inspect managed tabs.
- Parallel safety: multiple callers can open, navigate, and read separate tabs concurrently without collisions. Interactive input (click, type, press_key, scroll) and screenshots acquire a foreground lock automatically.
- Flow: browser_open_tab / browser_navigate, then browser_get_content or browser_snapshot, then browser_click / browser_type / browser_press_key / browser_scroll / browser_back. Use browser_screenshot only when layout matters.
- Popups: browser_click reports opened_tab_id and opened_url when a click spawns a new tab.
- Human handoff: call browser_focus_tab(tab_id) to bring a tab to the front in Neko.`

// Server holds server dependencies and the MCP tool handler.
type Server struct {
	cfg           *config.Config
	client        *CDPClient
	streamHandler http.Handler
}

// NewServer creates a new Server and its MCP tool handler.
func NewServer(cfg *config.Config, client *CDPClient) *Server {
	s := &Server{
		cfg:    cfg,
		client: client,
	}
	mcpServer := mcp.NewServer(&mcp.Implementation{Name: "kernel-mcp", Version: "1.0.0"}, &mcp.ServerOptions{Instructions: serverInstructions})
	s.registerTools(mcpServer)
	s.streamHandler = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return mcpServer
	}, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	return s
}

// HandleMCPStreamable serves MCP over streamable HTTP, accepting legacy kernel_-prefixed tool names.
func (s *Server) HandleMCPStreamable(w http.ResponseWriter, r *http.Request) {
	mcpserver.ServeMCPStream(w, r, s.streamHandler, "kernel-mcp ready\n", "kernel_", "")
}

// OpenTabArgs are the browser_open_tab arguments.
type OpenTabArgs struct {
	URL string `json:"url,omitempty" jsonschema:"Optional absolute URL to load in the new tab (defaults to about:blank)."`
}

// TabIDArgs are shared arguments for single-tab lifecycle tools (browser_close_tab, browser_focus_tab).
type TabIDArgs struct {
	TabID string `json:"tab_id" jsonschema:"Tab handle returned by browser_open_tab or browser_list_tabs."`
}

// ListTabsArgs are the (empty) browser_list_tabs arguments.
type ListTabsArgs struct{}

// NavigateArgs are the browser_navigate arguments.
type NavigateArgs struct {
	TabID string `json:"tab_id" jsonschema:"Tab handle returned by browser_open_tab."`
	URL   string `json:"url"    jsonschema:"Absolute URL to navigate to (e.g. https://example.com)."`
}

// BackArgs are the browser_back arguments.
type BackArgs struct {
	TabID string `json:"tab_id" jsonschema:"Tab handle returned by browser_open_tab."`
}

// SnapshotArgs are the browser_snapshot arguments.
type SnapshotArgs struct {
	TabID      string `json:"tab_id"               jsonschema:"Tab handle returned by browser_open_tab."`
	Selector   string `json:"selector,omitempty"   jsonschema:"Optional CSS selector to inspect (defaults to interactive and media elements)."`
	MaxResults int    `json:"maxResults,omitempty" jsonschema:"Maximum number of elements to return (default 50, max 200)."`
}

// GetContentArgs are the browser_get_content arguments.
type GetContentArgs struct {
	TabID     string `json:"tab_id"              jsonschema:"Tab handle returned by browser_open_tab."`
	Selector  string `json:"selector,omitempty"  jsonschema:"CSS selector (default body; falls back to body when nothing matches)."`
	MaxLength int    `json:"maxLength,omitempty" jsonschema:"Maximum text characters to return (default 15000)."`
	MaxChars  int    `json:"max_chars,omitempty" jsonschema:"Alias for maxLength, used only when maxLength is unset."`
}

// ClickArgs are the browser_click arguments.
type ClickArgs struct {
	TabID    string `json:"tab_id"             jsonschema:"Tab handle returned by browser_open_tab."`
	Selector string `json:"selector,omitempty" jsonschema:"CSS selector of the element to click (optional when both x and y are provided)."`
	Text     string `json:"text,omitempty"     jsonschema:"Optional case-insensitive substring to match against element text, value, or aria-label."`
	Index    *int   `json:"index,omitempty"    jsonschema:"Zero-based index among all matching elements (including hidden ones); when omitted, prefers the first visible match and falls back to the first match."`
	X        *int   `json:"x,omitempty"        jsonschema:"Direct viewport X coordinate to click when selector is omitted."`
	Y        *int   `json:"y,omitempty"        jsonschema:"Direct viewport Y coordinate to click when selector is omitted."`
}

// ScrollArgs are the browser_scroll arguments.
type ScrollArgs struct {
	TabID  string `json:"tab_id"           jsonschema:"Tab handle returned by browser_open_tab."`
	DeltaX int    `json:"deltaX,omitempty" jsonschema:"Horizontal scroll delta in pixels (default 0)."`
	DeltaY int    `json:"deltaY,omitempty" jsonschema:"Vertical scroll delta in pixels (default 400 when both deltaX and deltaY are 0)."`
	X      *int   `json:"x,omitempty"      jsonschema:"Viewport X coordinate for the wheel event (default 640)."`
	Y      *int   `json:"y,omitempty"      jsonschema:"Viewport Y coordinate for the wheel event (default 400)."`
}

// TypeArgs are the browser_type arguments.
type TypeArgs struct {
	TabID    string `json:"tab_id"             jsonschema:"Tab handle returned by browser_open_tab."`
	Selector string `json:"selector,omitempty" jsonschema:"CSS selector of the input field (optional; omit to type at x/y coordinates or into the currently focused element, e.g. inside cross-origin iframes)."`
	Text     string `json:"text"               jsonschema:"Text to input."`
	Clear    *bool  `json:"clear,omitempty"    jsonschema:"Clear existing text before typing (default true)."`
	X        *int   `json:"x,omitempty"        jsonschema:"Direct viewport X coordinate to click before typing when selector is omitted."`
	Y        *int   `json:"y,omitempty"        jsonschema:"Direct viewport Y coordinate to click before typing when selector is omitted."`
}

// PressKeyArgs are the browser_press_key arguments.
type PressKeyArgs struct {
	TabID     string   `json:"tab_id"              jsonschema:"Tab handle returned by browser_open_tab."`
	Key       string   `json:"key"                 jsonschema:"Key to press (e.g. ArrowDown, Enter, Tab, Escape, Space, or a single printable ASCII character; pass shifted symbols like '!' directly)."`
	Modifiers []string `json:"modifiers,omitempty" jsonschema:"Optional modifier keys: Alt, Control/Ctrl, Meta/Command/Cmd, Shift."`
	Repeat    int      `json:"repeat,omitempty"    jsonschema:"Number of times to press the key (default 1, max 50)."`
	X         *int     `json:"x,omitempty"         jsonschema:"Direct viewport X coordinate to click before pressing the key."`
	Y         *int     `json:"y,omitempty"         jsonschema:"Direct viewport Y coordinate to click before pressing the key."`
}

// ScreenshotArgs are the browser_screenshot arguments.
type ScreenshotArgs struct {
	TabID  string `json:"tab_id"           jsonschema:"Tab handle returned by browser_open_tab."`
	Format string `json:"format,omitempty" jsonschema:"Image format: png (default), jpeg or webp."`
}

func (s *Server) registerTools(srv *mcp.Server) {
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "browser_open_tab",
		Description: "Open a new isolated background browser tab (optionally loading a URL) and return its tab_id handle.",
		InputSchema: mcpserver.InputSchema[OpenTabArgs](),
	}, s.toolBrowserOpenTab)
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "browser_close_tab",
		Description: "Close a managed browser tab by tab_id and release its resources.",
		InputSchema: mcpserver.InputSchema[TabIDArgs](),
	}, s.toolBrowserCloseTab)
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "browser_list_tabs",
		Description: "List all open managed browser tabs with their tab_id, URL, and title.",
		InputSchema: mcpserver.InputSchema[ListTabsArgs](),
	}, s.toolBrowserListTabs)
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "browser_focus_tab",
		Description: "Bring a managed browser tab to the foreground in Chromium (useful for Neko human handoff).",
		InputSchema: mcpserver.InputSchema[TabIDArgs](),
	}, s.toolBrowserFocusTab)
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "browser_navigate",
		Description: "Navigate the specified browser tab to a URL.",
		InputSchema: mcpserver.InputSchema[NavigateArgs](),
	}, s.toolBrowserNavigate)
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "browser_back",
		Description: "Navigate the specified browser tab back one entry in session history.",
		InputSchema: mcpserver.InputSchema[BackArgs](),
	}, s.toolBrowserBack)
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "browser_snapshot",
		Description: "Return a read-only JSON snapshot of the tab's title, URL, and interactive/media elements with attributes and viewport coordinates (card-like numbers redacted).",
		InputSchema: mcpserver.InputSchema[SnapshotArgs](),
	}, s.toolBrowserSnapshot)
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "browser_get_content",
		Description: `Return the tab's visible text (innerText without scripts/styles) as JSON {title,url,text}, with card-like numbers redacted. Text over the limit is cut and ends with "...[truncated]".`,
		InputSchema: mcpserver.InputSchema[GetContentArgs](),
	}, s.toolBrowserGetContent)
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "browser_click",
		Description: "Click an element in the specified tab by CSS selector (with optional text substring and index) or at direct viewport x/y coordinates using a trusted mouse event.",
		InputSchema: mcpserver.InputSchema[ClickArgs](),
	}, s.toolBrowserClick)
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "browser_scroll",
		Description: "Scroll the specified browser tab viewport using a native mouseWheel event.",
		InputSchema: mcpserver.InputSchema[ScrollArgs](),
	}, s.toolBrowserScroll)
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "browser_type",
		Description: "Type text into the input matching a CSS selector (with input/change events) in the specified tab, or omit selector to click optional x/y viewport coordinates and type into the currently focused element (works inside cross-origin iframes).",
		InputSchema: mcpserver.InputSchema[TypeArgs](),
	}, s.toolBrowserType)
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "browser_press_key",
		Description: "Press a keyboard key (e.g. ArrowDown, Enter, Tab, Escape, or a printable character) with optional modifiers and repeat count in the specified tab.",
		InputSchema: mcpserver.InputSchema[PressKeyArgs](),
	}, s.toolBrowserPressKey)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "browser_screenshot",
		Description: "Capture the specified tab's current viewport (not the full page) as an image.",
		InputSchema: mcpserver.InputSchema[ScreenshotArgs](),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args ScreenshotArgs) (*mcp.CallToolResult, any, error) {
		return s.toolBrowserScreenshot(ctx, args), nil, nil
	})
}

func textResult(text string, isErr bool) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: isErr, Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

func (s *Server) toolBrowserOpenTab(ctx context.Context, args OpenTabArgs) (string, bool) {
	info, err := s.client.OpenTab(ctx, args.URL)
	if err != nil {
		return fmt.Sprintf("Failed to open tab: %v", err), true
	}
	out, err := json.Marshal(info)
	if err != nil {
		return fmt.Sprintf("Failed to encode open tab result: %v", err), true
	}
	return config.SanitizePII(string(out)), false
}

func (s *Server) toolBrowserCloseTab(ctx context.Context, args TabIDArgs) (string, bool) {
	tabID := strings.TrimSpace(args.TabID)
	if tabID == "" {
		return errTabIDRequired, true
	}
	if err := s.client.CloseTab(ctx, tabID); err != nil {
		return fmt.Sprintf("Failed to close tab: %v", err), true
	}
	out, err := json.Marshal(map[string]any{
		"closed": true,
		"tab_id": tabID,
	})
	if err != nil {
		return fmt.Sprintf("Failed to encode close tab result: %v", err), true
	}
	return string(out), false
}

func (s *Server) toolBrowserListTabs(ctx context.Context, _ ListTabsArgs) (string, bool) {
	tabs, err := s.client.ListTabs(ctx)
	if err != nil {
		return fmt.Sprintf("Failed to list tabs: %v", err), true
	}
	out, err := json.Marshal(map[string]any{
		"tabs": tabs,
	})
	if err != nil {
		return fmt.Sprintf("Failed to encode tabs result: %v", err), true
	}
	return config.SanitizePII(string(out)), false
}

func (s *Server) toolBrowserFocusTab(ctx context.Context, args TabIDArgs) (string, bool) {
	tabID := strings.TrimSpace(args.TabID)
	if tabID == "" {
		return errTabIDRequired, true
	}
	info, err := s.client.FocusTab(ctx, tabID)
	if err != nil {
		return fmt.Sprintf("Failed to focus tab: %v", err), true
	}
	out, err := json.Marshal(map[string]any{
		"focused":   true,
		"tab_id":    info.TabID,
		cdpParamURL: info.URL,
		"title":     info.Title,
	})
	if err != nil {
		return fmt.Sprintf("Failed to encode focus tab result: %v", err), true
	}
	return config.SanitizePII(string(out)), false
}

func (s *Server) toolBrowserNavigate(ctx context.Context, args NavigateArgs) (string, bool) {
	tabID := strings.TrimSpace(args.TabID)
	if tabID == "" {
		return errTabIDRequired, true
	}
	if strings.TrimSpace(args.URL) == "" {
		return "Argument 'url' is required and must be a valid URL string", true
	}
	if err := s.client.Navigate(ctx, tabID, args.URL); err != nil {
		return fmt.Sprintf("Navigation failed: %v", err), true
	}
	return "Navigated to " + args.URL, false
}

func (s *Server) toolBrowserBack(ctx context.Context, args BackArgs) (string, bool) {
	tabID := strings.TrimSpace(args.TabID)
	if tabID == "" {
		return errTabIDRequired, true
	}
	prevURL, err := s.client.GoBack(ctx, tabID)
	if err != nil {
		return fmt.Sprintf("Back navigation failed: %v", err), true
	}
	return "Navigated back to " + config.SanitizePII(prevURL), false
}

func (s *Server) toolBrowserSnapshot(ctx context.Context, args SnapshotArgs) (string, bool) {
	tabID := strings.TrimSpace(args.TabID)
	if tabID == "" {
		return errTabIDRequired, true
	}
	script := config.BuildSnapshotScript(args.Selector, args.MaxResults)
	raw, err := s.client.EvaluateJS(ctx, tabID, script, true, true)
	if err != nil {
		return fmt.Sprintf("Snapshot failed: %v", err), true
	}
	return config.SanitizePII(string(raw)), false
}

func (s *Server) toolBrowserGetContent(ctx context.Context, args GetContentArgs) (string, bool) {
	tabID := strings.TrimSpace(args.TabID)
	if tabID == "" {
		return errTabIDRequired, true
	}
	limit := args.MaxLength
	if limit <= 0 {
		limit = args.MaxChars
	}
	if limit <= 0 {
		limit = 15000
	}

	script := config.BuildGetContentScript(args.Selector)
	raw, err := s.client.EvaluateJS(ctx, tabID, script, true, true)
	if err != nil {
		return fmt.Sprintf("Content extraction failed: %v", err), true
	}

	var res struct {
		Title string `json:"title"`
		URL   string `json:"url"`
		Text  string `json:"text"`
	}
	config.UnmarshalOptional(raw, &res)
	truncatedText, _ := config.TruncateContent(res.Text, limit)
	res.Text = truncatedText

	outBytes, err := json.Marshal(res)
	if err != nil {
		return fmt.Sprintf("Failed to encode content result: %v", err), true
	}
	return config.SanitizePII(string(outBytes)), false
}

func (s *Server) toolBrowserClick(ctx context.Context, args ClickArgs) (string, bool) {
	tabID := strings.TrimSpace(args.TabID)
	if tabID == "" {
		return errTabIDRequired, true
	}
	selector := strings.TrimSpace(args.Selector)
	hasCoords := args.X != nil && args.Y != nil
	if selector == "" && !hasCoords {
		return "Argument 'selector' or both 'x' and 'y' coordinates are required", true
	}

	if selector == "" {
		beforeIDs := s.client.SnapshotPageTargetIDs(ctx)
		if err := s.client.DispatchTrustedClick(ctx, tabID, *args.X, *args.Y); err != nil {
			return fmt.Sprintf("Dispatch trusted click failed: %v", err), true
		}
		return s.finishClick(ctx, tabID, beforeIDs, map[string]any{
			"clicked":        true,
			resultKeyTrusted: true,
			"x":              *args.X,
			"y":              *args.Y,
		})
	}

	idx := -1
	if args.Index != nil {
		idx = *args.Index
	}
	script := config.BuildClickTargetScript(selector, args.Text, idx)
	raw, err := s.client.EvaluateJS(ctx, tabID, script, true, true)
	if err != nil {
		return fmt.Sprintf("Click script evaluation failed: %v", err), true
	}

	var cr config.ClickResult
	if err = json.Unmarshal(raw, &cr); err != nil || !cr.Found {
		return "Element not found for selector: " + selector, true
	}

	beforeIDs := s.client.SnapshotPageTargetIDs(ctx)

	if cr.HasRect {
		jx, jy := config.JitterCoord(cr.X, cr.Y, cr.Width, cr.Height)
		if err = s.client.DispatchTrustedClick(ctx, tabID, jx, jy); err != nil {
			return fmt.Sprintf("Dispatch trusted click failed: %v", err), true
		}
	}

	return s.finishClick(ctx, tabID, beforeIDs, map[string]any{
		"clicked":        true,
		resultKeyTrusted: cr.HasRect,
		"tag":            cr.Tag,
		"text":           cr.Text,
	})
}

func (s *Server) finishClick(ctx context.Context, openerTabID string, beforeIDs map[string]struct{}, resp map[string]any) (string, bool) {
	if popup, ok, err := s.client.FindAndAttachPopup(ctx, openerTabID, beforeIDs); err != nil {
		resp["popup_error"] = err.Error()
	} else if ok {
		resp["opened_tab_id"] = popup.TabID
		resp["opened_url"] = config.SanitizePII(popup.URL)
	}
	out, err := json.Marshal(resp)
	if err != nil {
		return fmt.Sprintf("Failed to encode click result: %v", err), true
	}
	return config.SanitizePII(string(out)), false
}

func (s *Server) toolBrowserScroll(ctx context.Context, args ScrollArgs) (string, bool) {
	tabID := strings.TrimSpace(args.TabID)
	if tabID == "" {
		return errTabIDRequired, true
	}
	deltaX, deltaY := args.DeltaX, args.DeltaY
	if deltaX == 0 && deltaY == 0 {
		deltaY = 400
	}
	x, y := 640, 400
	if args.X != nil {
		x = *args.X
	}
	if args.Y != nil {
		y = *args.Y
	}
	if err := s.client.Scroll(ctx, tabID, x, y, deltaX, deltaY); err != nil {
		return fmt.Sprintf("Scroll failed: %v", err), true
	}
	out, err := json.Marshal(map[string]any{
		"scrolled": true,
		"x":        x,
		"y":        y,
		"deltaX":   deltaX,
		"deltaY":   deltaY,
	})
	if err != nil {
		return fmt.Sprintf("Failed to encode scroll result: %v", err), true
	}
	return string(out), false
}

func (s *Server) toolBrowserType(ctx context.Context, args TypeArgs) (string, bool) {
	tabID := strings.TrimSpace(args.TabID)
	if tabID == "" {
		return errTabIDRequired, true
	}
	if (args.X != nil) != (args.Y != nil) {
		return "Both 'x' and 'y' coordinates are required when using coordinate typing", true
	}
	shouldClear := true
	if args.Clear != nil {
		shouldClear = *args.Clear
	}

	if strings.TrimSpace(args.Selector) == "" {
		return s.typeFocusedOrCoords(ctx, tabID, args, shouldClear)
	}

	focusScript := config.BuildFocusAndClearScript(args.Selector, shouldClear)
	raw, err := s.client.EvaluateJS(ctx, tabID, focusScript, true, true)
	if err != nil {
		return fmt.Sprintf("Focus evaluation failed: %v", err), true
	}

	var fr config.FocusResult
	if err = json.Unmarshal(raw, &fr); err != nil || !fr.Found {
		return "Element not found for selector: " + args.Selector, true
	}

	if fr.HasRect {
		if err = s.client.DispatchTrustedClick(ctx, tabID, fr.X, fr.Y); err != nil {
			// best effort trusted click
			_ = err
		}
	}

	if err = s.client.InsertText(ctx, tabID, args.Text); err != nil {
		return fmt.Sprintf("Input.insertText failed: %v", err), true
	}

	dispatchScript := config.BuildDispatchInputEventsScript(args.Selector)
	if _, err = s.client.EvaluateJS(ctx, tabID, dispatchScript, true, true); err != nil {
		// best effort event dispatch
		_ = err
	}

	out, err := json.Marshal(map[string]any{
		"typed":          true,
		resultKeyTrusted: true,
	})
	if err != nil {
		return fmt.Sprintf("Failed to encode type result: %v", err), true
	}
	return string(out), false
}

func (s *Server) typeFocusedOrCoords(ctx context.Context, tabID string, args TypeArgs, shouldClear bool) (string, bool) {
	resp := map[string]any{
		"typed":          true,
		resultKeyTrusted: true,
	}
	if args.X != nil && args.Y != nil {
		if err := s.client.DispatchTrustedClick(ctx, tabID, *args.X, *args.Y); err != nil {
			return fmt.Sprintf("Dispatch trusted click failed: %v", err), true
		}
		resp["x"] = *args.X
		resp["y"] = *args.Y
	}
	if shouldClear {
		if err := s.client.ClearFocusedInput(ctx, tabID); err != nil {
			return fmt.Sprintf("Clear focused input failed: %v", err), true
		}
	}
	if err := s.client.InsertText(ctx, tabID, args.Text); err != nil {
		return fmt.Sprintf("Input.insertText failed: %v", err), true
	}
	out, err := json.Marshal(resp)
	if err != nil {
		return fmt.Sprintf("Failed to encode type result: %v", err), true
	}
	return string(out), false
}

func (s *Server) toolBrowserPressKey(ctx context.Context, args PressKeyArgs) (string, bool) {
	tabID := strings.TrimSpace(args.TabID)
	if tabID == "" {
		return errTabIDRequired, true
	}
	if strings.TrimSpace(args.Key) == "" {
		return "Argument 'key' is required", true
	}
	if (args.X != nil) != (args.Y != nil) {
		return "Both 'x' and 'y' coordinates are required when using coordinate key press", true
	}
	repeat := args.Repeat
	if repeat < 0 || repeat > 50 {
		return "Argument 'repeat' must be between 1 and 50", true
	}
	if repeat == 0 {
		repeat = 1
	}
	if _, err := resolveKeySpec(args.Key, args.Modifiers); err != nil {
		return fmt.Sprintf("Key press failed: %v", err), true
	}

	resp := map[string]any{
		"pressed": true,
		"key":     args.Key,
		"repeat":  repeat,
	}
	if args.X != nil && args.Y != nil {
		if err := s.client.DispatchTrustedClick(ctx, tabID, *args.X, *args.Y); err != nil {
			return fmt.Sprintf("Dispatch trusted click failed: %v", err), true
		}
		resp["x"] = *args.X
		resp["y"] = *args.Y
	}
	if err := s.client.PressKey(ctx, tabID, args.Key, args.Modifiers, repeat); err != nil {
		return fmt.Sprintf("Key press failed: %v", err), true
	}
	out, err := json.Marshal(resp)
	if err != nil {
		return fmt.Sprintf("Failed to encode press key result: %v", err), true
	}
	return string(out), false
}

// toolBrowserScreenshot returns the capture as an image item plus a caption,
// falling back to the raw {data,format} JSON text when the data is not decodable.
func (s *Server) toolBrowserScreenshot(ctx context.Context, args ScreenshotArgs) *mcp.CallToolResult {
	tabID := strings.TrimSpace(args.TabID)
	if tabID == "" {
		return textResult(errTabIDRequired, true)
	}
	format := strings.ToLower(strings.TrimSpace(args.Format))
	if format == "" {
		format = "png"
	}
	data, err := s.client.CaptureScreenshot(ctx, tabID, format)
	if err != nil {
		return textResult(fmt.Sprintf("Screenshot capture failed: %v", err), true)
	}
	if img, decodeStringErr := base64.StdEncoding.DecodeString(data); decodeStringErr == nil && len(img) > 0 {
		return &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.ImageContent{MIMEType: "image/" + format, Data: img},
			&mcp.TextContent{Text: fmt.Sprintf("Screenshot captured (%s)", format)},
		}}
	}
	out, err := json.Marshal(map[string]string{
		"data":   data,
		"format": format,
	})
	if err != nil {
		return textResult(fmt.Sprintf("Failed to encode screenshot result: %v", err), true)
	}
	return textResult(string(out), false)
}

// NewHTTPMux builds and registers HTTP routes for kernel-mcp.
func NewHTTPMux(srv *Server) *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", mcpserver.HandleHealth)
	mux.HandleFunc("/debug/coverage/flush", httpkit.HandleCoverageFlush("kernel-mcp"))
	mux.Handle("/mcp", tracing.Middleware("kernel-mcp", http.HandlerFunc(srv.HandleMCPStreamable)))
	return mux
}

// RunServer runs the kernel-mcp HTTP server until ctx is canceled or a listen error occurs.
func RunServer(ctx context.Context, cfg *config.Config) error {
	client := NewCDPClient(cfg)
	defer func() {
		if err := client.CloseContext(context.WithoutCancel(ctx)); err != nil {
			return
		}
	}()

	srv := NewServer(cfg, client)
	mux := NewHTTPMux(srv)

	addr := net.JoinHostPort("0.0.0.0", cfg.Port)
	httpServer := &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	errChan := make(chan error, 1)
	go func() {
		log.Printf("[kernel-mcp] Listening on %s (CDP: %s:%s)", addr, cfg.CDPHost, cfg.CDPPort)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errChan <- err
		}
		close(errChan)
	}()

	select {
	case <-ctx.Done():
	case err := <-errChan:
		return err
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer shutdownCancel()

	return httpServer.Shutdown(shutdownCtx)
}
