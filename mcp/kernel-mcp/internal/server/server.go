package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"log"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/samber/oops"

	"github.com/azylman/aerial/mcp/kernel-mcp/internal/config"
	"github.com/azylman/aerial/pkg/httpkit"
	mcpserver "github.com/azylman/aerial/pkg/mcpkit/server"
	"github.com/azylman/aerial/pkg/tracing"
)

const (
	resultKeyTrusted = "trusted"
	imageFormatPNG   = "png"
	jsonKeyFormat    = "format"
	errTabIDRequired = "Argument 'tab_id' is required; call browser_open_tab first"
)

// serverInstructions is sent on initialize so clients that defer tool schemas
// still learn how the browser tools fit together.
const serverInstructions = `Isolated per-tab browser automation over 13 generic tools; every tab-scoped tool requires a tab_id handle.
- Lifecycle: call browser_open_tab(url?) -> {tab_id, url, title}, pass tab_id to all calls, and close with browser_close_tab(tab_id) (idle tabs auto-close). Use browser_list_tabs to inspect tabs.
- Parallel safety: open/navigate/read separate tabs concurrently. Interactive input (click, type, press_key, scroll) and screenshots acquire a foreground lock automatically.
- Flow: DOM-first (browser_get_content, browser_snapshot), then interact (browser_click, browser_type, browser_press_key, browser_scroll, browser_back). For visual/canvas UIs, pass screenshot: true with optional overlay: "boxes"|"grid" (or on PNG browser_screenshot) for CSS-pixel coordinates; omit screenshot on sensitive inputs.
- Popups: browser_click reports opened_tab_id and opened_url when a click opens a new tab.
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
	TabID      string `json:"tab_id"               jsonschema:"Tab handle returned by browser_open_tab."`
	Selector   string `json:"selector,omitempty"   jsonschema:"CSS selector of the element to click (optional when both x and y are provided)."`
	Text       string `json:"text,omitempty"       jsonschema:"Optional case-insensitive substring to match against element text, value, or aria-label."`
	Index      *int   `json:"index,omitempty"      jsonschema:"Zero-based index among all matching elements (including hidden ones); when omitted, prefers the first visible match and falls back to the first match."`
	X          *int   `json:"x,omitempty"          jsonschema:"Direct viewport X coordinate to click when selector is omitted."`
	Y          *int   `json:"y,omitempty"          jsonschema:"Direct viewport Y coordinate to click when selector is omitted."`
	Screenshot bool   `json:"screenshot,omitempty" jsonschema:"Capture and return a viewport PNG screenshot after the action completes (default false)."`
	Overlay    string `json:"overlay,omitempty"    jsonschema:"Optional server-side overlay for the screenshot: none (default), boxes, or grid. Requires screenshot: true."`
}

// ScrollArgs are the browser_scroll arguments.
type ScrollArgs struct {
	TabID      string `json:"tab_id"               jsonschema:"Tab handle returned by browser_open_tab."`
	DeltaX     int    `json:"deltaX,omitempty"     jsonschema:"Horizontal scroll delta in pixels (default 0)."`
	DeltaY     int    `json:"deltaY,omitempty"     jsonschema:"Vertical scroll delta in pixels (default 400 when both deltaX and deltaY are 0)."`
	X          *int   `json:"x,omitempty"          jsonschema:"Viewport X coordinate for the wheel event (default 640)."`
	Y          *int   `json:"y,omitempty"          jsonschema:"Viewport Y coordinate for the wheel event (default 400)."`
	Screenshot bool   `json:"screenshot,omitempty" jsonschema:"Capture and return a viewport PNG screenshot after the action completes (default false)."`
	Overlay    string `json:"overlay,omitempty"    jsonschema:"Optional server-side overlay for the screenshot: none (default), boxes, or grid. Requires screenshot: true."`
}

// TypeArgs are the browser_type arguments.
type TypeArgs struct {
	TabID      string `json:"tab_id"               jsonschema:"Tab handle returned by browser_open_tab."`
	Selector   string `json:"selector,omitempty"   jsonschema:"CSS selector of the input field (optional; omit to type at x/y coordinates or into the currently focused element, e.g. inside cross-origin iframes)."`
	Text       string `json:"text"                 jsonschema:"Text to input."`
	Clear      *bool  `json:"clear,omitempty"      jsonschema:"Clear existing text before typing (default true)."`
	X          *int   `json:"x,omitempty"          jsonschema:"Direct viewport X coordinate to click before typing when selector is omitted."`
	Y          *int   `json:"y,omitempty"          jsonschema:"Direct viewport Y coordinate to click before typing when selector is omitted."`
	Screenshot bool   `json:"screenshot,omitempty" jsonschema:"Capture and return a viewport PNG screenshot after the action completes (default false). Avoid on sensitive inputs like passwords, OTPs, or payment cards."`
	Overlay    string `json:"overlay,omitempty"    jsonschema:"Optional server-side overlay for the screenshot: none (default), boxes, or grid. Requires screenshot: true."`
}

// PressKeyArgs are the browser_press_key arguments.
type PressKeyArgs struct {
	TabID      string   `json:"tab_id"               jsonschema:"Tab handle returned by browser_open_tab."`
	Key        string   `json:"key"                  jsonschema:"Key to press (e.g. ArrowDown, Enter, Tab, Escape, Space, or a single printable ASCII character; pass shifted symbols like '!' directly)."`
	Modifiers  []string `json:"modifiers,omitempty"  jsonschema:"Optional modifier keys: Alt, Control/Ctrl, Meta/Command/Cmd, Shift."`
	Repeat     int      `json:"repeat,omitempty"     jsonschema:"Number of times to press the key (default 1, max 50)."`
	X          *int     `json:"x,omitempty"          jsonschema:"Direct viewport X coordinate to click before pressing the key."`
	Y          *int     `json:"y,omitempty"          jsonschema:"Direct viewport Y coordinate to click before pressing the key."`
	Screenshot bool     `json:"screenshot,omitempty" jsonschema:"Capture and return a viewport PNG screenshot after the action completes (default false)."`
	Overlay    string   `json:"overlay,omitempty"    jsonschema:"Optional server-side overlay for the screenshot: none (default), boxes, or grid. Requires screenshot: true."`
}

// ScreenshotArgs are the browser_screenshot arguments.
type ScreenshotArgs struct {
	TabID   string `json:"tab_id"            jsonschema:"Tab handle returned by browser_open_tab."`
	Format  string `json:"format,omitempty"  jsonschema:"Image format: png (default), jpeg or webp."`
	Overlay string `json:"overlay,omitempty" jsonschema:"Optional server-side overlay: none (default), boxes, or grid. Supported only with format 'png'."`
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
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "browser_click",
		Description: "Click an element in the specified tab by CSS selector (with optional text substring and index) or at direct viewport x/y coordinates using a trusted mouse event.",
		InputSchema: mcpserver.InputSchema[ClickArgs](),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args ClickArgs) (*mcp.CallToolResult, any, error) {
		return s.toolBrowserClick(ctx, args), nil, nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "browser_scroll",
		Description: "Scroll the specified browser tab viewport using a native mouseWheel event.",
		InputSchema: mcpserver.InputSchema[ScrollArgs](),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args ScrollArgs) (*mcp.CallToolResult, any, error) {
		return s.toolBrowserScroll(ctx, args), nil, nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "browser_type",
		Description: "Type text into the input matching a CSS selector (with input/change events) in the specified tab, or omit selector to click optional x/y viewport coordinates and type into the currently focused element (works inside cross-origin iframes).",
		InputSchema: mcpserver.InputSchema[TypeArgs](),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args TypeArgs) (*mcp.CallToolResult, any, error) {
		return s.toolBrowserType(ctx, args), nil, nil
	})
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "browser_press_key",
		Description: "Press a keyboard key (e.g. ArrowDown, Enter, Tab, Escape, or a printable character) with optional modifiers and repeat count in the specified tab.",
		InputSchema: mcpserver.InputSchema[PressKeyArgs](),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args PressKeyArgs) (*mcp.CallToolResult, any, error) {
		return s.toolBrowserPressKey(ctx, args), nil, nil
	})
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

type compactOverlayBox struct {
	Index int    `json:"index"`
	Tag   string `json:"tag"`
	Text  string `json:"text"`
	X     int    `json:"x"`
	Y     int    `json:"y"`
}

func parseOverlayArg(raw string) (OverlayMode, string) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "none" {
		return OverlayNone, ""
	}
	mode, err := ParseOverlayMode(trimmed)
	if err != nil {
		return OverlayNone, "Argument 'overlay' must be one of: none, boxes, grid"
	}
	return mode, ""
}

func parseActionOverlay(raw string, wantScreenshot bool) (OverlayMode, string) {
	mode, errMsg := parseOverlayArg(raw)
	if errMsg != "" {
		return OverlayNone, errMsg
	}
	if mode != OverlayNone && !wantScreenshot {
		return OverlayNone, "Argument 'overlay' requires 'screenshot: true'"
	}
	return mode, ""
}

func marshalActionResult(resp map[string]any) *mcp.CallToolResult {
	out, err := json.Marshal(resp)
	if err != nil {
		return textResult(fmt.Sprintf("Failed to encode action result: %v", err), true)
	}
	return textResult(config.SanitizePII(string(out)), false)
}

func (s *Server) applyVisualOverlay(ctx context.Context, tabID string, imgBytes []byte, overlay OverlayMode, resp map[string]any) []byte {
	vp, vpErr := s.client.GetViewportMetrics(ctx, tabID)
	if vpErr != nil {
		if cfg, cfgErr := png.DecodeConfig(bytes.NewReader(imgBytes)); cfgErr == nil && cfg.Width > 0 && cfg.Height > 0 {
			vp = ViewportMetrics{Width: cfg.Width, Height: cfg.Height}
		}
	}
	resp["viewport"] = map[string]int{"width": vp.Width, "height": vp.Height}

	switch overlay {
	case OverlayBoxes:
		raw, err := s.client.EvaluateJS(ctx, tabID, config.BuildViewportBoxesScript(100), false, true)
		if err != nil {
			resp["overlay_error"] = err.Error()
			return imgBytes
		}
		var boxRes struct {
			Elements []OverlayBox `json:"elements"`
		}
		if unmarshalErr := json.Unmarshal(raw, &boxRes); unmarshalErr != nil {
			resp["overlay_error"] = oops.In(errDomain).Wrapf(unmarshalErr, "unmarshal viewport boxes").Error()
			return imgBytes
		}
		annotated, compErr := CompositeBoxesOverlay(imgBytes, vp, boxRes.Elements)
		if compErr != nil {
			resp["overlay_error"] = compErr.Error()
			return imgBytes
		}
		boxes := make([]compactOverlayBox, 0, len(boxRes.Elements))
		for _, el := range boxRes.Elements {
			boxes = append(boxes, compactOverlayBox{
				Index: el.Index,
				Tag:   el.Tag,
				Text:  el.Text,
				X:     el.X,
				Y:     el.Y,
			})
		}
		resp["boxes"] = boxes
		return annotated
	case OverlayGrid:
		annotated, err := CompositeGridOverlay(imgBytes, vp, 100)
		if err != nil {
			resp["overlay_error"] = err.Error()
			return imgBytes
		}
		return annotated
	default:
		return imgBytes
	}
}

func (s *Server) finishVisualAction(ctx context.Context, tabID string, resp map[string]any, wantScreenshot bool, overlay OverlayMode, needsSettle bool) *mcp.CallToolResult {
	if !wantScreenshot {
		return marshalActionResult(resp)
	}
	if needsSettle {
		s.client.waitSettleBestEffort(ctx)
	}
	data, err := s.client.CaptureScreenshot(ctx, tabID, imageFormatPNG)
	if err != nil {
		resp["screenshot_error"] = err.Error()
		return marshalActionResult(resp)
	}
	imgBytes, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		resp["screenshot_error"] = err.Error()
		return marshalActionResult(resp)
	}
	if len(imgBytes) == 0 {
		resp["screenshot_error"] = oops.In(errDomain).New("screenshot returned empty image data").Error()
		return marshalActionResult(resp)
	}

	imgBytes = s.applyVisualOverlay(ctx, tabID, imgBytes, overlay, resp)

	out, err := json.Marshal(resp)
	if err != nil {
		return textResult(fmt.Sprintf("Failed to encode action result: %v", err), true)
	}
	return &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.ImageContent{MIMEType: "image/png", Data: imgBytes},
			&mcp.TextContent{Text: config.SanitizePII(string(out))},
		},
	}
}

func (s *Server) toolBrowserClick(ctx context.Context, args ClickArgs) *mcp.CallToolResult {
	tabID := strings.TrimSpace(args.TabID)
	if tabID == "" {
		return textResult(errTabIDRequired, true)
	}
	overlay, overlayErrMsg := parseActionOverlay(args.Overlay, args.Screenshot)
	if overlayErrMsg != "" {
		return textResult(overlayErrMsg, true)
	}
	selector := strings.TrimSpace(args.Selector)
	hasCoords := args.X != nil && args.Y != nil
	if selector == "" && !hasCoords {
		return textResult("Argument 'selector' or both 'x' and 'y' coordinates are required", true)
	}

	if selector == "" {
		beforeIDs := s.client.SnapshotPageTargetIDs(ctx)
		if err := s.client.DispatchTrustedClick(ctx, tabID, *args.X, *args.Y); err != nil {
			return textResult(fmt.Sprintf("Dispatch trusted click failed: %v", err), true)
		}
		return s.finishClick(ctx, tabID, beforeIDs, map[string]any{
			"clicked":        true,
			resultKeyTrusted: true,
			"x":              *args.X,
			"y":              *args.Y,
		}, args.Screenshot, overlay)
	}

	idx := -1
	if args.Index != nil {
		idx = *args.Index
	}
	script := config.BuildClickTargetScript(selector, args.Text, idx)
	raw, err := s.client.EvaluateJS(ctx, tabID, script, true, true)
	if err != nil {
		return textResult(fmt.Sprintf("Click script evaluation failed: %v", err), true)
	}

	var cr config.ClickResult
	if err = json.Unmarshal(raw, &cr); err != nil || !cr.Found {
		return textResult("Element not found for selector: "+selector, true)
	}

	beforeIDs := s.client.SnapshotPageTargetIDs(ctx)

	if cr.HasRect {
		jx, jy := config.JitterCoord(cr.X, cr.Y, cr.Width, cr.Height)
		if err = s.client.DispatchTrustedClick(ctx, tabID, jx, jy); err != nil {
			return textResult(fmt.Sprintf("Dispatch trusted click failed: %v", err), true)
		}
	}

	return s.finishClick(ctx, tabID, beforeIDs, map[string]any{
		"clicked":        true,
		resultKeyTrusted: cr.HasRect,
		"tag":            cr.Tag,
		cdpParamText:     cr.Text,
	}, args.Screenshot, overlay)
}

func (s *Server) finishClick(ctx context.Context, openerTabID string, beforeIDs map[string]struct{}, resp map[string]any, wantScreenshot bool, overlay OverlayMode) *mcp.CallToolResult {
	if popup, ok, err := s.client.FindAndAttachPopup(ctx, openerTabID, beforeIDs); err != nil {
		resp["popup_error"] = err.Error()
	} else if ok {
		resp["opened_tab_id"] = popup.TabID
		resp["opened_url"] = config.SanitizePII(popup.URL)
	}
	return s.finishVisualAction(ctx, openerTabID, resp, wantScreenshot, overlay, false)
}

func (s *Server) toolBrowserScroll(ctx context.Context, args ScrollArgs) *mcp.CallToolResult {
	tabID := strings.TrimSpace(args.TabID)
	if tabID == "" {
		return textResult(errTabIDRequired, true)
	}
	overlay, overlayErrMsg := parseActionOverlay(args.Overlay, args.Screenshot)
	if overlayErrMsg != "" {
		return textResult(overlayErrMsg, true)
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
		return textResult(fmt.Sprintf("Scroll failed: %v", err), true)
	}
	return s.finishVisualAction(ctx, tabID, map[string]any{
		"scrolled": true,
		"x":        x,
		"y":        y,
		"deltaX":   deltaX,
		"deltaY":   deltaY,
	}, args.Screenshot, overlay, false)
}

func (s *Server) toolBrowserType(ctx context.Context, args TypeArgs) *mcp.CallToolResult {
	tabID := strings.TrimSpace(args.TabID)
	if tabID == "" {
		return textResult(errTabIDRequired, true)
	}
	overlay, overlayErrMsg := parseActionOverlay(args.Overlay, args.Screenshot)
	if overlayErrMsg != "" {
		return textResult(overlayErrMsg, true)
	}
	if (args.X != nil) != (args.Y != nil) {
		return textResult("Both 'x' and 'y' coordinates are required when using coordinate typing", true)
	}
	shouldClear := true
	if args.Clear != nil {
		shouldClear = *args.Clear
	}

	if strings.TrimSpace(args.Selector) == "" {
		return s.typeFocusedOrCoords(ctx, tabID, args, shouldClear, overlay)
	}

	focusScript := config.BuildFocusScript(args.Selector)
	raw, err := s.client.EvaluateJS(ctx, tabID, focusScript, true, true)
	if err != nil {
		return textResult(fmt.Sprintf("Focus evaluation failed: %v", err), true)
	}

	var fr config.FocusResult
	if err = json.Unmarshal(raw, &fr); err != nil || !fr.Found {
		return textResult("Element not found for selector: "+args.Selector, true)
	}

	if fr.HasRect {
		if err = s.client.DispatchTrustedClick(ctx, tabID, fr.X, fr.Y); err != nil {
			// best effort trusted click
			_ = err
		}
	}

	if shouldClear {
		if err = s.client.ClearFocusedInput(ctx, tabID); err != nil {
			return textResult(fmt.Sprintf("Clear focused input failed: %v", err), true)
		}
	}

	if err = s.client.TypeText(ctx, tabID, args.Text); err != nil {
		return textResult(fmt.Sprintf("Type text failed: %v", err), true)
	}

	return s.finishVisualAction(ctx, tabID, map[string]any{
		"typed":          true,
		resultKeyTrusted: true,
	}, args.Screenshot, overlay, true)
}

func (s *Server) typeFocusedOrCoords(ctx context.Context, tabID string, args TypeArgs, shouldClear bool, overlay OverlayMode) *mcp.CallToolResult {
	resp := map[string]any{
		"typed":          true,
		resultKeyTrusted: true,
	}
	if args.X != nil && args.Y != nil {
		if err := s.client.DispatchTrustedClick(ctx, tabID, *args.X, *args.Y); err != nil {
			return textResult(fmt.Sprintf("Dispatch trusted click failed: %v", err), true)
		}
		resp["x"] = *args.X
		resp["y"] = *args.Y
	}
	if shouldClear {
		if err := s.client.ClearFocusedInput(ctx, tabID); err != nil {
			return textResult(fmt.Sprintf("Clear focused input failed: %v", err), true)
		}
	}
	if err := s.client.TypeText(ctx, tabID, args.Text); err != nil {
		return textResult(fmt.Sprintf("Type text failed: %v", err), true)
	}
	return s.finishVisualAction(ctx, tabID, resp, args.Screenshot, overlay, true)
}

func (s *Server) toolBrowserPressKey(ctx context.Context, args PressKeyArgs) *mcp.CallToolResult {
	tabID := strings.TrimSpace(args.TabID)
	if tabID == "" {
		return textResult(errTabIDRequired, true)
	}
	overlay, overlayErrMsg := parseActionOverlay(args.Overlay, args.Screenshot)
	if overlayErrMsg != "" {
		return textResult(overlayErrMsg, true)
	}
	if strings.TrimSpace(args.Key) == "" {
		return textResult("Argument 'key' is required", true)
	}
	if (args.X != nil) != (args.Y != nil) {
		return textResult("Both 'x' and 'y' coordinates are required when using coordinate key press", true)
	}
	repeat := args.Repeat
	if repeat < 0 || repeat > 50 {
		return textResult("Argument 'repeat' must be between 1 and 50", true)
	}
	if repeat == 0 {
		repeat = 1
	}
	if _, err := resolveKeySpec(args.Key, args.Modifiers); err != nil {
		return textResult(fmt.Sprintf("Key press failed: %v", err), true)
	}

	resp := map[string]any{
		"pressed": true,
		"key":     args.Key,
		"repeat":  repeat,
	}
	beforeIDs := s.client.SnapshotPageTargetIDs(ctx)
	if args.X != nil && args.Y != nil {
		if err := s.client.DispatchTrustedClick(ctx, tabID, *args.X, *args.Y); err != nil {
			return textResult(fmt.Sprintf("Dispatch trusted click failed: %v", err), true)
		}
		resp["x"] = *args.X
		resp["y"] = *args.Y
	}
	if err := s.client.PressKey(ctx, tabID, args.Key, args.Modifiers, repeat); err != nil {
		return textResult(fmt.Sprintf("Key press failed: %v", err), true)
	}
	return s.finishClick(ctx, tabID, beforeIDs, resp, args.Screenshot, overlay)
}

// toolBrowserScreenshot returns the capture as an image item plus a caption,
// falling back to the raw {data,format} JSON text when the data is not decodable
// without an overlay. When overlay is boxes or grid, it returns PII-sanitized
// JSON metadata alongside the annotated PNG image.
func (s *Server) toolBrowserScreenshot(ctx context.Context, args ScreenshotArgs) *mcp.CallToolResult {
	tabID := strings.TrimSpace(args.TabID)
	if tabID == "" {
		return textResult(errTabIDRequired, true)
	}
	format := strings.ToLower(strings.TrimSpace(args.Format))
	if format == "" {
		format = imageFormatPNG
	}
	overlay, overlayErrMsg := parseOverlayArg(args.Overlay)
	if overlayErrMsg != "" {
		return textResult(overlayErrMsg, true)
	}
	if overlay != OverlayNone && format != imageFormatPNG {
		return textResult("Argument 'overlay' is only supported with format 'png'", true)
	}
	data, err := s.client.CaptureScreenshot(ctx, tabID, format)
	if err != nil {
		return textResult(fmt.Sprintf("Screenshot capture failed: %v", err), true)
	}
	img, decodeErr := base64.StdEncoding.DecodeString(data)
	if overlay == OverlayNone {
		if decodeErr == nil && len(img) > 0 {
			return &mcp.CallToolResult{Content: []mcp.Content{
				&mcp.ImageContent{MIMEType: "image/" + format, Data: img},
				&mcp.TextContent{Text: fmt.Sprintf("Screenshot captured (%s)", format)},
			}}
		}
		out, marshalErr := json.Marshal(map[string]string{
			"data":        data,
			jsonKeyFormat: format,
		})
		if marshalErr != nil {
			return textResult(fmt.Sprintf("Failed to encode screenshot result: %v", marshalErr), true)
		}
		return textResult(string(out), false)
	}
	if decodeErr != nil || len(img) == 0 {
		msg := "screenshot returned empty image data"
		if decodeErr != nil {
			msg = decodeErr.Error()
		}
		return textResult("Screenshot overlay failed: "+msg, true)
	}
	resp := map[string]any{
		jsonKeyFormat: format,
		"overlay":     string(overlay),
	}
	img = s.applyVisualOverlay(ctx, tabID, img, overlay, resp)
	out, err := json.Marshal(resp)
	if err != nil {
		return textResult(fmt.Sprintf("Failed to encode screenshot result: %v", err), true)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{
		&mcp.ImageContent{MIMEType: "image/png", Data: img},
		&mcp.TextContent{Text: config.SanitizePII(string(out))},
	}}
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
