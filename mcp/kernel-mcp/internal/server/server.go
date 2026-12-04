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
	"net/url"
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
)

// serverInstructions is sent on initialize so clients that defer tool schemas
// still learn how the browser tools fit together.
const serverInstructions = `All tools drive one shared browser session; amazon_* tools navigate it away.
- Flow: browser_navigate, then browser_get_content (cheap text) or browser_snapshot (read-only DOM elements with coordinates), then browser_click / browser_type / browser_press_key / browser_scroll. Use browser_screenshot (large image) only when layout matters.
- browser_click supports CSS selector (with optional text substring and index, preferring visible elements) or direct viewport x/y coordinates without stamping DOM attributes; elements without a visible box fall back to an untrusted click.
- Prefer in-page browser_click or browser_back over repeated cold browser_navigate calls; use browser_list_tabs and browser_switch_tab when links open new tabs.
- browser_navigate only waits a short fixed settle delay, not for page load; confirm with browser_get_content or browser_snapshot before acting.
- amazon_add_to_cart changes a real Amazon cart; no tool checks out.`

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

// NavigateArgs are the browser_navigate arguments.
type NavigateArgs struct {
	URL string `json:"url" jsonschema:"Absolute URL to navigate to (e.g. https://www.amazon.com)."`
}

// SnapshotArgs are the browser_snapshot arguments.
type SnapshotArgs struct {
	Selector   string `json:"selector,omitempty"   jsonschema:"Optional CSS selector to inspect (defaults to interactive and media elements)."`
	MaxResults int    `json:"maxResults,omitempty" jsonschema:"Maximum number of elements to return (default 50, max 200)."`
}

// GetContentArgs are the browser_get_content arguments.
type GetContentArgs struct {
	Selector  string `json:"selector,omitempty"  jsonschema:"CSS selector (default body; falls back to body when nothing matches)."`
	MaxLength int    `json:"maxLength,omitempty" jsonschema:"Maximum text characters to return (default 15000)."`
	MaxChars  int    `json:"max_chars,omitempty" jsonschema:"Alias for maxLength, used only when maxLength is unset."`
}

// ClickArgs are the browser_click arguments.
type ClickArgs struct {
	Selector string `json:"selector,omitempty" jsonschema:"CSS selector of the element to click (optional when both x and y are provided)."`
	Text     string `json:"text,omitempty"     jsonschema:"Optional case-insensitive substring to match against element text, value, or aria-label."`
	Index    *int   `json:"index,omitempty"    jsonschema:"Zero-based index among all matching elements (including hidden ones); when omitted, prefers the first visible match and falls back to the first match."`
	X        *int   `json:"x,omitempty"        jsonschema:"Direct viewport X coordinate to click when selector is omitted."`
	Y        *int   `json:"y,omitempty"        jsonschema:"Direct viewport Y coordinate to click when selector is omitted."`
}

// ScrollArgs are the browser_scroll arguments.
type ScrollArgs struct {
	DeltaX int  `json:"deltaX,omitempty" jsonschema:"Horizontal scroll delta in pixels (default 0)."`
	DeltaY int  `json:"deltaY,omitempty" jsonschema:"Vertical scroll delta in pixels (default 400 when both deltaX and deltaY are 0)."`
	X      *int `json:"x,omitempty"      jsonschema:"Viewport X coordinate for the wheel event (default 640)."`
	Y      *int `json:"y,omitempty"      jsonschema:"Viewport Y coordinate for the wheel event (default 400)."`
}

// TypeArgs are the browser_type arguments.
type TypeArgs struct {
	Selector string `json:"selector,omitempty" jsonschema:"CSS selector of the input field (optional; omit to type at x/y coordinates or into the currently focused element, e.g. inside cross-origin iframes)."`
	Text     string `json:"text"               jsonschema:"Text to input."`
	Clear    *bool  `json:"clear,omitempty"    jsonschema:"Clear existing text before typing (default true)."`
	X        *int   `json:"x,omitempty"        jsonschema:"Direct viewport X coordinate to click before typing when selector is omitted."`
	Y        *int   `json:"y,omitempty"        jsonschema:"Direct viewport Y coordinate to click before typing when selector is omitted."`
}

// PressKeyArgs are the browser_press_key arguments.
type PressKeyArgs struct {
	Key       string   `json:"key"                 jsonschema:"Key to press (e.g. ArrowDown, Enter, Tab, Escape, Space, or a single printable ASCII character; pass shifted symbols like '!' directly)."`
	Modifiers []string `json:"modifiers,omitempty" jsonschema:"Optional modifier keys: Alt, Control/Ctrl, Meta/Command/Cmd, Shift."`
	Repeat    int      `json:"repeat,omitempty"    jsonschema:"Number of times to press the key (default 1, max 50)."`
	X         *int     `json:"x,omitempty"         jsonschema:"Direct viewport X coordinate to click before pressing the key."`
	Y         *int     `json:"y,omitempty"         jsonschema:"Direct viewport Y coordinate to click before pressing the key."`
}

// ScreenshotArgs are the browser_screenshot arguments.
type ScreenshotArgs struct {
	Format string `json:"format,omitempty" jsonschema:"Image format: png (default), jpeg or webp."`
}

// ListTabsArgs are the (empty) browser_list_tabs arguments.
type ListTabsArgs struct{}

// SwitchTabArgs are the browser_switch_tab arguments.
type SwitchTabArgs struct {
	TargetID string `json:"target_id" jsonschema:"CDP page target ID returned by browser_list_tabs."`
}

// BackArgs are the (empty) browser_back arguments.
type BackArgs struct{}

// AmazonSearchArgs are the amazon_search arguments.
type AmazonSearchArgs struct {
	Query      string `json:"query"                jsonschema:"Search keywords or product description."`
	MaxResults int    `json:"maxResults,omitempty" jsonschema:"Maximum number of results to extract (default 5)."`
}

// AmazonGetCartArgs are the (empty) amazon_get_cart arguments.
type AmazonGetCartArgs struct{}

// AmazonAddToCartArgs are the amazon_add_to_cart arguments.
type AmazonAddToCartArgs struct {
	ASIN string `json:"asin" jsonschema:"Amazon ASIN: exactly 10 alphanumeric characters (e.g. B08N5WRWNW), not a URL."`
}

func (s *Server) registerTools(srv *mcp.Server) {
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "browser_navigate",
		Description: "Navigate the active browser page to a URL.",
		InputSchema: mcpserver.InputSchema[NavigateArgs](),
	}, s.toolBrowserNavigate)
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "browser_snapshot",
		Description: "Return a read-only JSON snapshot of the page title, URL, and interactive/media elements with attributes and viewport coordinates (card-like numbers redacted).",
		InputSchema: mcpserver.InputSchema[SnapshotArgs](),
	}, s.toolBrowserSnapshot)
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "browser_get_content",
		Description: `Return the active page's visible text (innerText without scripts/styles) as JSON {title,url,text}, with card-like numbers redacted. Text over the limit is cut and ends with "...[truncated]".`,
		InputSchema: mcpserver.InputSchema[GetContentArgs](),
	}, s.toolBrowserGetContent)
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "browser_click",
		Description: "Click an element by CSS selector (with optional text substring and index) or at direct viewport x/y coordinates using a trusted mouse event.",
		InputSchema: mcpserver.InputSchema[ClickArgs](),
	}, s.toolBrowserClick)
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "browser_scroll",
		Description: "Scroll the active browser viewport using a native mouseWheel event.",
		InputSchema: mcpserver.InputSchema[ScrollArgs](),
	}, s.toolBrowserScroll)
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "browser_type",
		Description: "Type text into the input matching a CSS selector (with input/change events), or omit selector to click optional x/y viewport coordinates and type into the currently focused element (works inside cross-origin iframes).",
		InputSchema: mcpserver.InputSchema[TypeArgs](),
	}, s.toolBrowserType)
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "browser_press_key",
		Description: "Press a keyboard key (e.g. ArrowDown, Enter, Tab, Escape, or a printable character) with optional modifiers and repeat count into the currently focused element or after clicking optional x/y viewport coordinates (works inside cross-origin iframes).",
		InputSchema: mcpserver.InputSchema[PressKeyArgs](),
	}, s.toolBrowserPressKey)
	mcp.AddTool(srv, &mcp.Tool{
		Name:        "browser_screenshot",
		Description: "Capture the current viewport (not the full page) as an image.",
		InputSchema: mcpserver.InputSchema[ScreenshotArgs](),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, args ScreenshotArgs) (*mcp.CallToolResult, any, error) {
		return s.toolBrowserScreenshot(ctx, args), nil, nil
	})
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "browser_list_tabs",
		Description: "List open browser page targets and the currently active target ID.",
		InputSchema: mcpserver.InputSchema[ListTabsArgs](),
	}, s.toolBrowserListTabs)
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "browser_switch_tab",
		Description: "Switch the active browser target to another open page tab by target_id.",
		InputSchema: mcpserver.InputSchema[SwitchTabArgs](),
	}, s.toolBrowserSwitchTab)
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "browser_back",
		Description: "Navigate the active browser page back one entry in session history.",
		InputSchema: mcpserver.InputSchema[BackArgs](),
	}, s.toolBrowserBack)
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "amazon_search",
		Description: "Search Amazon and return structured product results (title, ASIN, price, prime eligibility, rating, URL).",
		InputSchema: mcpserver.InputSchema[AmazonSearchArgs](),
	}, s.toolAmazonSearch)
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "amazon_get_cart",
		Description: "Read the Amazon cart without changing it: item count, subtotal, and items with title, price, quantity, and ASIN.",
		InputSchema: mcpserver.InputSchema[AmazonGetCartArgs](),
	}, s.toolAmazonGetCart)
	mcpserver.AddTextTool(srv, &mcp.Tool{
		Name:        "amazon_add_to_cart",
		Description: "Add a product to the Amazon cart by ASIN, returning the product title and resulting cart count.",
		InputSchema: mcpserver.InputSchema[AmazonAddToCartArgs](),
	}, s.toolAmazonAddToCart)
}

func textResult(text string, isErr bool) *mcp.CallToolResult {
	return &mcp.CallToolResult{IsError: isErr, Content: []mcp.Content{&mcp.TextContent{Text: text}}}
}

func (s *Server) toolBrowserNavigate(ctx context.Context, args NavigateArgs) (string, bool) {
	if strings.TrimSpace(args.URL) == "" {
		return "Argument 'url' is required and must be a valid URL string", true
	}
	if err := s.client.Navigate(ctx, args.URL); err != nil {
		return fmt.Sprintf("Navigation failed: %v", err), true
	}
	return "Navigated to " + args.URL, false
}

func (s *Server) toolBrowserSnapshot(ctx context.Context, args SnapshotArgs) (string, bool) {
	script := config.BuildSnapshotScript(args.Selector, args.MaxResults)
	raw, err := s.client.EvaluateJS(ctx, script, true, true)
	if err != nil {
		return fmt.Sprintf("Snapshot failed: %v", err), true
	}
	return config.SanitizePII(string(raw)), false
}

func (s *Server) toolBrowserGetContent(ctx context.Context, args GetContentArgs) (string, bool) {
	limit := args.MaxLength
	if limit <= 0 {
		limit = args.MaxChars
	}
	if limit <= 0 {
		limit = 15000
	}

	script := config.BuildGetContentScript(args.Selector)
	raw, err := s.client.EvaluateJS(ctx, script, true, true)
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

func (s *Server) toolBrowserListTabs(ctx context.Context, _ ListTabsArgs) (string, bool) {
	targets, err := s.client.ListPageTargets(ctx)
	if err != nil {
		return fmt.Sprintf("Failed to list tabs: %v", err), true
	}
	type tabSummary struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		URL   string `json:"url"`
	}
	tabs := make([]tabSummary, 0, len(targets))
	for _, t := range targets {
		tabs = append(tabs, tabSummary{
			ID:    t.ID,
			Title: t.Title,
			URL:   t.URL,
		})
	}
	out, err := json.Marshal(map[string]any{
		"active_target_id": s.client.ActiveTargetID(),
		"tabs":             tabs,
	})
	if err != nil {
		return fmt.Sprintf("Failed to encode tabs result: %v", err), true
	}
	return config.SanitizePII(string(out)), false
}

func (s *Server) toolBrowserSwitchTab(ctx context.Context, args SwitchTabArgs) (string, bool) {
	targetID := strings.TrimSpace(args.TargetID)
	if targetID == "" {
		return "Argument 'target_id' is required", true
	}
	target, err := s.client.SwitchTarget(ctx, targetID)
	if err != nil {
		return fmt.Sprintf("Failed to switch tab: %v", err), true
	}
	out, err := json.Marshal(map[string]any{
		"switched": true,
		"id":       target.ID,
		"title":    target.Title,
		"url":      target.URL,
	})
	if err != nil {
		return fmt.Sprintf("Failed to encode switch result: %v", err), true
	}
	return config.SanitizePII(string(out)), false
}

func (s *Server) toolBrowserBack(ctx context.Context, _ BackArgs) (string, bool) {
	prevURL, err := s.client.GoBack(ctx)
	if err != nil {
		return fmt.Sprintf("Back navigation failed: %v", err), true
	}
	return "Navigated back to " + config.SanitizePII(prevURL), false
}

func (s *Server) toolBrowserClick(ctx context.Context, args ClickArgs) (string, bool) {
	selector := strings.TrimSpace(args.Selector)
	hasCoords := args.X != nil && args.Y != nil
	if selector == "" && !hasCoords {
		return "Argument 'selector' or both 'x' and 'y' coordinates are required", true
	}

	if selector == "" {
		beforeIDs := s.snapshotTargetIDs(ctx)
		if err := s.client.DispatchTrustedClick(ctx, *args.X, *args.Y); err != nil {
			return fmt.Sprintf("Dispatch trusted click failed: %v", err), true
		}
		return s.finishClick(ctx, beforeIDs, map[string]any{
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
	raw, err := s.client.EvaluateJS(ctx, script, true, true)
	if err != nil {
		return fmt.Sprintf("Click script evaluation failed: %v", err), true
	}

	var cr config.ClickResult
	if err = json.Unmarshal(raw, &cr); err != nil || !cr.Found {
		return "Element not found for selector: " + selector, true
	}

	beforeIDs := s.snapshotTargetIDs(ctx)

	if cr.HasRect {
		jx, jy := config.JitterCoord(cr.X, cr.Y, cr.Width, cr.Height)
		if err = s.client.DispatchTrustedClick(ctx, jx, jy); err != nil {
			return fmt.Sprintf("Dispatch trusted click failed: %v", err), true
		}
	}

	return s.finishClick(ctx, beforeIDs, map[string]any{
		"clicked":        true,
		resultKeyTrusted: cr.HasRect,
		"tag":            cr.Tag,
		"text":           cr.Text,
	})
}

func (s *Server) finishClick(ctx context.Context, beforeIDs map[string]struct{}, resp map[string]any) (string, bool) {
	if switched := s.followNewTabAfterClick(ctx, beforeIDs); switched != nil {
		resp["switched_target_id"] = switched.ID
		resp["switched_url"] = config.SanitizePII(switched.URL)
	}
	out, err := json.Marshal(resp)
	if err != nil {
		return fmt.Sprintf("Failed to encode click result: %v", err), true
	}
	return config.SanitizePII(string(out)), false
}

func (s *Server) snapshotTargetIDs(ctx context.Context) map[string]struct{} {
	targets, err := s.client.ListPageTargets(ctx)
	if err != nil {
		return nil
	}
	ids := make(map[string]struct{}, len(targets))
	for _, t := range targets {
		ids[t.ID] = struct{}{}
	}
	return ids
}

func (s *Server) toolBrowserScroll(ctx context.Context, args ScrollArgs) (string, bool) {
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
	if err := s.client.Scroll(ctx, x, y, deltaX, deltaY); err != nil {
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

func (s *Server) followNewTabAfterClick(ctx context.Context, beforeIDs map[string]struct{}) *TargetInfo {
	if beforeIDs == nil {
		return nil
	}
	s.client.waitSettleBestEffort(ctx)
	afterTargets, err := s.client.ListPageTargets(ctx)
	if err != nil {
		return nil
	}
	for _, t := range afterTargets {
		if _, existed := beforeIDs[t.ID]; existed {
			continue
		}
		switched, swErr := s.client.SwitchTarget(ctx, t.ID)
		if swErr != nil {
			return nil
		}
		return switched
	}
	return nil
}

func (s *Server) toolBrowserType(ctx context.Context, args TypeArgs) (string, bool) {
	if (args.X != nil) != (args.Y != nil) {
		return "Both 'x' and 'y' coordinates are required when using coordinate typing", true
	}
	shouldClear := true
	if args.Clear != nil {
		shouldClear = *args.Clear
	}

	if strings.TrimSpace(args.Selector) == "" {
		return s.typeFocusedOrCoords(ctx, args, shouldClear)
	}

	focusScript := config.BuildFocusAndClearScript(args.Selector, shouldClear)
	raw, err := s.client.EvaluateJS(ctx, focusScript, true, true)
	if err != nil {
		return fmt.Sprintf("Focus evaluation failed: %v", err), true
	}

	var fr config.FocusResult
	if err = json.Unmarshal(raw, &fr); err != nil || !fr.Found {
		return "Element not found for selector: " + args.Selector, true
	}

	if fr.HasRect {
		if err = s.client.DispatchTrustedClick(ctx, fr.X, fr.Y); err != nil {
			// best effort trusted click
			_ = err
		}
	}

	if err = s.client.InsertText(ctx, args.Text); err != nil {
		return fmt.Sprintf("Input.insertText failed: %v", err), true
	}

	dispatchScript := config.BuildDispatchInputEventsScript(args.Selector)
	if _, err = s.client.EvaluateJS(ctx, dispatchScript, true, true); err != nil {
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

func (s *Server) typeFocusedOrCoords(ctx context.Context, args TypeArgs, shouldClear bool) (string, bool) {
	resp := map[string]any{
		"typed":          true,
		resultKeyTrusted: true,
	}
	if args.X != nil && args.Y != nil {
		if err := s.client.DispatchTrustedClick(ctx, *args.X, *args.Y); err != nil {
			return fmt.Sprintf("Dispatch trusted click failed: %v", err), true
		}
		resp["x"] = *args.X
		resp["y"] = *args.Y
	}
	if shouldClear {
		if err := s.client.ClearFocusedInput(ctx); err != nil {
			return fmt.Sprintf("Clear focused input failed: %v", err), true
		}
	}
	if err := s.client.InsertText(ctx, args.Text); err != nil {
		return fmt.Sprintf("Input.insertText failed: %v", err), true
	}
	out, err := json.Marshal(resp)
	if err != nil {
		return fmt.Sprintf("Failed to encode type result: %v", err), true
	}
	return string(out), false
}

func (s *Server) toolBrowserPressKey(ctx context.Context, args PressKeyArgs) (string, bool) {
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
		if err := s.client.DispatchTrustedClick(ctx, *args.X, *args.Y); err != nil {
			return fmt.Sprintf("Dispatch trusted click failed: %v", err), true
		}
		resp["x"] = *args.X
		resp["y"] = *args.Y
	}
	if err := s.client.PressKey(ctx, args.Key, args.Modifiers, repeat); err != nil {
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
	format := strings.ToLower(strings.TrimSpace(args.Format))
	if format == "" {
		format = "png"
	}
	data, err := s.client.CaptureScreenshot(ctx, format)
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

func (s *Server) toolAmazonSearch(ctx context.Context, args AmazonSearchArgs) (string, bool) {
	if strings.TrimSpace(args.Query) == "" {
		return "Argument 'query' is required", true
	}
	limit := args.MaxResults
	if limit <= 0 {
		limit = 5
	}

	searchURL := "https://www.amazon.com/s?k=" + url.QueryEscape(args.Query)
	if err := s.client.Navigate(ctx, searchURL); err != nil {
		return fmt.Sprintf("Amazon search navigation failed: %v", err), true
	}

	raw, err := s.client.EvaluateJS(ctx, config.BuildAmazonSearchScript(limit), true, true)
	if err != nil {
		return fmt.Sprintf("Amazon search extraction failed: %v", err), true
	}
	return config.SanitizePII(string(raw)), false
}

func (s *Server) toolAmazonGetCart(ctx context.Context, _ AmazonGetCartArgs) (string, bool) {
	cartURL := "https://www.amazon.com/gp/cart/view.html"
	if err := s.client.Navigate(ctx, cartURL); err != nil {
		return fmt.Sprintf("Amazon cart navigation failed: %v", err), true
	}

	raw, err := s.client.EvaluateJS(ctx, config.BuildAmazonCartScript(), true, true)
	if err != nil {
		return fmt.Sprintf("Amazon cart extraction failed: %v", err), true
	}
	return config.SanitizePII(string(raw)), false
}

func (s *Server) toolAmazonAddToCart(ctx context.Context, args AmazonAddToCartArgs) (string, bool) {
	if strings.TrimSpace(args.ASIN) == "" {
		return "Argument 'asin' is required", true
	}
	asin := strings.TrimSpace(args.ASIN)
	if !config.ValidateASIN(asin) {
		return "Invalid ASIN format: " + asin, true
	}

	productURL := "https://www.amazon.com/dp/" + asin
	if err := s.client.Navigate(ctx, productURL); err != nil {
		return fmt.Sprintf("Product navigation failed: %v", err), true
	}

	raw, err := s.client.EvaluateJS(ctx, config.BuildAmazonAddToCartScript(), true, true)
	if err != nil {
		return fmt.Sprintf("Locate add-to-cart failed: %v", err), true
	}

	var btnRes struct {
		Found        bool   `json:"found"`
		HasRect      bool   `json:"hasRect"`
		X            int    `json:"x"`
		Y            int    `json:"y"`
		Width        int    `json:"width"`
		Height       int    `json:"height"`
		ProductTitle string `json:"productTitle"`
	}
	if err = json.Unmarshal(raw, &btnRes); err != nil || !btnRes.Found {
		return "Add to cart button not found for ASIN: " + asin, true
	}

	if btnRes.HasRect {
		jx, jy := config.JitterCoord(btnRes.X, btnRes.Y, btnRes.Width, btnRes.Height)
		if err = s.client.DispatchTrustedClick(ctx, jx, jy); err != nil {
			return fmt.Sprintf("Click add to cart failed: %v", err), true
		}
	}

	s.client.waitSettleBestEffort(ctx)

	countRaw, err := s.client.EvaluateJS(ctx, config.BuildAmazonCartCountScript(), true, true)
	if err != nil {
		countRaw = nil
	}
	var cartCount string
	config.UnmarshalOptional(countRaw, &cartCount)

	out, err := json.Marshal(map[string]any{
		"added":          true,
		resultKeyTrusted: btnRes.HasRect,
		"productTitle":   btnRes.ProductTitle,
		"cartCount":      cartCount,
	})
	if err != nil {
		return fmt.Sprintf("Failed to encode add to cart result: %v", err), true
	}
	return string(out), false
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
		if err := client.Close(); err != nil {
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
