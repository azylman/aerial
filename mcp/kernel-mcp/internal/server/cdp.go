package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
	"github.com/samber/oops"

	"github.com/azylman/aerial/mcp/kernel-mcp/internal/config"
)

const errDomain = "kernel-mcp.server"

const (
	cdpParamType   = "type"
	cdpParamButton = "button"
	targetTypePage = "page"
	keyBackspace   = "Backspace"
)

// TargetInfo represents a CDP target returned from /json/list.
type TargetInfo struct {
	ID                   string `json:"id"`
	Type                 string `json:"type"`
	Title                string `json:"title"`
	URL                  string `json:"url"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

// cdpResponse encapsulates the result or error of a CDP command.
type cdpResponse struct {
	Result json.RawMessage
	Error  *cdpError
	Err    error
}

type cdpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type pendingReq struct {
	conn *websocket.Conn
	ch   chan cdpResponse
}

// CDPClient manages a WebSocket connection to Chromium CDP.
type CDPClient struct {
	cfg        *config.Config
	httpClient *http.Client
	dialer     *websocket.Dialer

	initMu  sync.Mutex
	writeMu sync.Mutex
	stateMu sync.Mutex

	activeConn        *websocket.Conn
	activeTargetID    string
	activeSessionID   string
	lastNavHost       string
	nextNavAt         time.Time
	isolatedContextID int
	inFlight          int
	idleTimer         *time.Timer
	pending           map[int64]pendingReq
	msgID             atomic.Int64
}

// NewCDPClient creates a new CDP client.
func NewCDPClient(cfg *config.Config) *CDPClient {
	return &CDPClient{
		cfg: cfg,
		httpClient: &http.Client{
			Timeout: 5 * time.Second,
		},
		dialer: &websocket.Dialer{
			HandshakeTimeout: 5 * time.Second,
		},
		pending: make(map[int64]pendingReq),
	}
}

// ActiveTargetID returns the currently tracked CDP page target ID.
func (c *CDPClient) ActiveTargetID() string {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	return c.activeTargetID
}

// listTargets queries /json/list on the CDP host and returns all raw targets and the resolved host.
func (c *CDPClient) listTargets(ctx context.Context) ([]TargetInfo, string, error) {
	if c.cfg == nil || strings.TrimSpace(c.cfg.CDPHost) == "" {
		return nil, "", oops.In(errDomain).New("cdp host is not configured")
	}
	resolvedHost := config.ResolveCDPHost(ctx, c.cfg.CDPHost, net.DefaultResolver.LookupHost)
	listURL := fmt.Sprintf("http://%s/json/list", net.JoinHostPort(resolvedHost, c.cfg.CDPPort))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL, http.NoBody)
	if err != nil {
		return nil, "", oops.In(errDomain).Wrapf(err, "create cdp list request error")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, "", oops.In(errDomain).Wrapf(err, "cdp target query failed for %s", listURL)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, "", oops.In(errDomain).Errorf("cdp target query returned status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", oops.In(errDomain).Wrapf(err, "read cdp target body")
	}

	var targets []TargetInfo
	if err := json.Unmarshal(body, &targets); err != nil {
		return nil, "", oops.In(errDomain).Wrapf(err, "parse cdp target response")
	}
	return targets, resolvedHost, nil
}

// ListPageTargets queries /json/list and returns page targets, preferring non-chrome:// pages when present.
func (c *CDPClient) ListPageTargets(ctx context.Context) ([]TargetInfo, error) {
	targets, _, err := c.listTargets(ctx)
	if err != nil {
		return nil, err
	}
	var nonChrome, allPages []TargetInfo
	for _, t := range targets {
		if t.Type != targetTypePage {
			continue
		}
		allPages = append(allPages, t)
		if t.URL != "" && !strings.HasPrefix(t.URL, "chrome://") {
			nonChrome = append(nonChrome, t)
		}
	}
	if len(nonChrome) > 0 {
		return nonChrome, nil
	}
	return allPages, nil
}

// getActivePageTarget queries /json/list on the CDP host and returns target ID and WS URL.
func (c *CDPClient) getActivePageTarget(ctx context.Context) (string, string, error) {
	targets, resolvedHost, err := c.listTargets(ctx)
	if err != nil {
		return "", "", err
	}

	c.stateMu.Lock()
	preferredID := c.activeTargetID
	c.stateMu.Unlock()

	var selected *TargetInfo
	if preferredID != "" {
		for i := range targets {
			if targets[i].Type == targetTypePage && targets[i].ID == preferredID {
				selected = &targets[i]
				break
			}
		}
	}
	if selected == nil {
		for i := range targets {
			if targets[i].Type == targetTypePage && targets[i].URL != "" && !strings.HasPrefix(targets[i].URL, "chrome://") {
				selected = &targets[i]
				break
			}
		}
	}
	if selected == nil {
		for i := range targets {
			if targets[i].Type == targetTypePage {
				selected = &targets[i]
				break
			}
		}
	}
	if selected == nil {
		return "", "", oops.In(errDomain).New("no open page target found in browser")
	}

	c.stateMu.Lock()
	c.activeTargetID = selected.ID
	c.stateMu.Unlock()

	wsURL := config.RewriteWSUrl(selected.WebSocketDebuggerURL, resolvedHost, c.cfg.CDPPort)
	return selected.ID, wsURL, nil
}

// readLoop listens for incoming CDP messages and routes them to pending channels.
func (c *CDPClient) readLoop(conn *websocket.Conn) {
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			c.handleDisconnect(conn, err)
			return
		}

		var msg struct {
			ID     int64           `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *cdpError       `json:"error"`
			Method string          `json:"method"`
			Params struct {
				SessionID string `json:"sessionId"`
			} `json:"params"`
		}

		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}

		if msg.Method == "Target.detachedFromTarget" {
			c.handleDisconnect(conn, oops.In(errDomain).New("target detached"))
			return
		}

		if msg.ID != 0 {
			c.stateMu.Lock()
			req, ok := c.pending[msg.ID]
			if ok {
				delete(c.pending, msg.ID)
			}
			c.stateMu.Unlock()

			if ok {
				req.ch <- cdpResponse{
					Result: msg.Result,
					Error:  msg.Error,
				}
			}
		}
	}
}

// stopIdleTimerLocked stops and clears the idle timer. Caller must hold stateMu.
func (c *CDPClient) stopIdleTimerLocked() {
	if c.idleTimer != nil {
		c.idleTimer.Stop()
		c.idleTimer = nil
	}
}

// resetIdleTimerLocked arms or resets the idle timer for the active connection.
// Caller must hold stateMu.
func (c *CDPClient) resetIdleTimerLocked(ctx context.Context) {
	if c.cfg == nil || c.cfg.IdleTimeout <= 0 || c.activeConn == nil || c.inFlight > 0 {
		return
	}
	if c.idleTimer != nil {
		c.idleTimer.Stop()
	}
	conn := c.activeConn
	detachBase := context.WithoutCancel(ctx)
	c.idleTimer = time.AfterFunc(c.cfg.IdleTimeout, func() {
		c.detachIdle(detachBase, conn)
	})
}

// detachIdle cleanly detaches and closes an idle CDP connection.
func (c *CDPClient) detachIdle(ctx context.Context, conn *websocket.Conn) {
	c.stateMu.Lock()
	if c.activeConn != conn || c.inFlight > 0 {
		c.stateMu.Unlock()
		return
	}
	sessID := c.activeSessionID
	c.activeConn = nil
	c.activeSessionID = ""
	c.lastNavHost = ""
	c.isolatedContextID = 0
	c.stopIdleTimerLocked()
	c.stateMu.Unlock()

	if sessID != "" {
		detachCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		if _, err := c.sendCDPDirect(detachCtx, conn, "Target.detachFromTarget", map[string]any{
			"sessionId": sessID,
		}, ""); err != nil {
			// Best-effort detach before closing the idle WebSocket.
			_ = err
		}
		cancel()
	}
	if cErr := conn.Close(); cErr != nil {
		return
	}
}

// handleDisconnect resets active connection state and fails fast all in-flight requests.
func (c *CDPClient) handleDisconnect(conn *websocket.Conn, err error) {
	c.stateMu.Lock()
	if c.activeConn == conn {
		c.activeConn = nil
		c.activeSessionID = ""
		c.lastNavHost = ""
		c.isolatedContextID = 0
		c.stopIdleTimerLocked()
	}
	for id, req := range c.pending {
		if req.conn != conn {
			continue
		}
		delete(c.pending, id)
		req.ch <- cdpResponse{
			Err: oops.In(errDomain).Wrapf(err, "cdp connection closed"),
		}
	}
	c.stateMu.Unlock()
	if cErr := conn.Close(); cErr != nil {
		return
	}
}

// EnsureConnection verifies or establishes the active CDP connection.
func (c *CDPClient) EnsureConnection(ctx context.Context) error {
	c.initMu.Lock()
	defer c.initMu.Unlock()

	c.stateMu.Lock()
	conn := c.activeConn
	c.stateMu.Unlock()

	if conn != nil {
		return nil
	}

	targetID, wsURL, err := c.getActivePageTarget(ctx)
	if err != nil {
		return err
	}

	newConn, resp, err := c.dialer.DialContext(ctx, wsURL, nil)
	if resp != nil && resp.Body != nil {
		defer resp.Body.Close()
	}
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "dial cdp ws %s", wsURL)
	}

	c.stateMu.Lock()
	c.activeConn = newConn
	c.stateMu.Unlock()

	go c.readLoop(newConn)

	// Optionally try Target.attachToTarget; ignore if already attached or direct page ws
	attachCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	attachResp, attachErr := c.sendCDPDirect(attachCtx, newConn, "Target.attachToTarget", map[string]any{
		"targetId": targetID,
		"flatten":  true,
	}, "")
	cancel()

	if attachErr == nil {
		var attachResult struct {
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(attachResp, &attachResult) == nil && attachResult.SessionID != "" {
			c.stateMu.Lock()
			c.activeSessionID = attachResult.SessionID
			c.stateMu.Unlock()
		}
	}

	c.stateMu.Lock()
	c.resetIdleTimerLocked(ctx)
	c.stateMu.Unlock()

	return nil
}

// sendCDPDirect issues a raw CDP command over a specific connection.
func (c *CDPClient) sendCDPDirect(ctx context.Context, conn *websocket.Conn, method string, params any, sessionID string) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	id := c.msgID.Add(1)
	respCh := make(chan cdpResponse, 1)

	c.stateMu.Lock()
	c.pending[id] = pendingReq{conn: conn, ch: respCh}
	c.stateMu.Unlock()

	payload := map[string]any{
		"id":     id,
		"method": method,
	}
	if params != nil {
		payload["params"] = params
	}
	if sessionID != "" {
		payload["sessionId"] = sessionID
	}

	data, err := json.Marshal(payload)
	if err != nil {
		c.stateMu.Lock()
		delete(c.pending, id)
		c.stateMu.Unlock()
		return nil, oops.In(errDomain).Wrapf(err, "marshal cdp payload")
	}

	c.writeMu.Lock()
	err = conn.WriteMessage(websocket.TextMessage, data)
	c.writeMu.Unlock()

	if err != nil {
		c.stateMu.Lock()
		delete(c.pending, id)
		c.stateMu.Unlock()
		return nil, oops.In(errDomain).Wrapf(err, "write cdp payload")
	}

	select {
	case <-ctx.Done():
		c.stateMu.Lock()
		delete(c.pending, id)
		c.stateMu.Unlock()
		return nil, ctx.Err()
	case resp := <-respCh:
		if resp.Err != nil {
			return nil, resp.Err
		}
		if resp.Error != nil {
			return nil, oops.In(errDomain).Errorf("cdp error %d: %s", resp.Error.Code, resp.Error.Message)
		}
		return resp.Result, nil
	}
}

// acquireConn ensures a live CDP connection, marks an operation in flight,
// and stops the idle timer atomically under stateMu so the connection cannot
// be detached while the command is running.
func (c *CDPClient) acquireConn(ctx context.Context) (*websocket.Conn, string, error) {
	for {
		if err := c.EnsureConnection(ctx); err != nil {
			return nil, "", err
		}
		c.stateMu.Lock()
		conn, sessID := c.activeConn, c.activeSessionID
		if conn != nil {
			c.inFlight++
			c.stopIdleTimerLocked()
			c.stateMu.Unlock()
			return conn, sessID, nil
		}
		c.stateMu.Unlock()
	}
}

// SendCDP executes a CDP command on the active connection.
func (c *CDPClient) SendCDP(ctx context.Context, method string, params any) (json.RawMessage, error) {
	conn, sessID, err := c.acquireConn(ctx)
	if err != nil {
		return nil, err
	}
	defer func() {
		c.stateMu.Lock()
		c.inFlight--
		if c.activeConn == conn && c.inFlight == 0 {
			c.resetIdleTimerLocked(ctx)
		}
		c.stateMu.Unlock()
	}()

	return c.sendCDPDirect(ctx, conn, method, params, sessID)
}

// DispatchTrustedClick performs a realistic 3-step mouse click sequence via CDP.
func (c *CDPClient) DispatchTrustedClick(ctx context.Context, x, y int) error {
	if _, err := c.SendCDP(ctx, "Input.dispatchMouseEvent", map[string]any{
		cdpParamType:   "mouseMoved",
		"x":            x,
		"y":            y,
		cdpParamButton: "none",
	}); err != nil {
		return oops.In(errDomain).Wrapf(err, "mouseMoved")
	}

	if _, err := c.SendCDP(ctx, "Input.dispatchMouseEvent", map[string]any{
		cdpParamType:   "mousePressed",
		"x":            x,
		"y":            y,
		cdpParamButton: "left",
		"buttons":      1,
		"clickCount":   1,
	}); err != nil {
		return oops.In(errDomain).Wrapf(err, "mousePressed")
	}

	c.waitSettleBestEffort(ctx)

	if _, err := c.SendCDP(ctx, "Input.dispatchMouseEvent", map[string]any{
		cdpParamType:   "mouseReleased",
		"x":            x,
		"y":            y,
		cdpParamButton: "left",
		"buttons":      0,
		"clickCount":   1,
	}); err != nil {
		return oops.In(errDomain).Wrapf(err, "mouseReleased")
	}

	return nil
}

// Scroll dispatches a native CDP mouseWheel event at (x, y) and waits for settle delay.
func (c *CDPClient) Scroll(ctx context.Context, x, y, deltaX, deltaY int) error {
	if _, err := c.SendCDP(ctx, "Input.dispatchMouseEvent", map[string]any{
		cdpParamType: "mouseWheel",
		"x":          x,
		"y":          y,
		"deltaX":     deltaX,
		"deltaY":     deltaY,
	}); err != nil {
		return oops.In(errDomain).Wrapf(err, "mouseWheel")
	}
	return c.WaitSettle(ctx)
}

// getIsolatedContextID returns a cached isolated execution context ID or creates one
// on the main frame so page scripts cannot observe CDP evaluations in the main world.
func (c *CDPClient) getIsolatedContextID(ctx context.Context) (int, error) {
	c.stateMu.Lock()
	ctxID := c.isolatedContextID
	c.stateMu.Unlock()
	if ctxID > 0 {
		return ctxID, nil
	}

	treeBytes, err := c.SendCDP(ctx, "Page.getFrameTree", nil)
	if err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "Page.getFrameTree")
	}
	var tree struct {
		FrameTree struct {
			Frame struct {
				ID string `json:"id"`
			} `json:"frame"`
		} `json:"frameTree"`
	}
	if unmarshalErr := json.Unmarshal(treeBytes, &tree); unmarshalErr != nil || tree.FrameTree.Frame.ID == "" {
		return 0, oops.In(errDomain).Wrapf(unmarshalErr, "resolve main frame id")
	}

	worldBytes, err := c.SendCDP(ctx, "Page.createIsolatedWorld", map[string]any{
		"frameId":             tree.FrameTree.Frame.ID,
		"worldName":           "",
		"grantUniveralAccess": false,
	})
	if err != nil {
		return 0, oops.In(errDomain).Wrapf(err, "Page.createIsolatedWorld")
	}
	var world struct {
		ExecutionContextID int `json:"executionContextId"`
	}
	if unmarshalErr := json.Unmarshal(worldBytes, &world); unmarshalErr != nil || world.ExecutionContextID <= 0 {
		return 0, oops.In(errDomain).Wrapf(unmarshalErr, "resolve isolated world context id")
	}

	c.stateMu.Lock()
	c.isolatedContextID = world.ExecutionContextID
	c.stateMu.Unlock()
	return world.ExecutionContextID, nil
}

func isStaleContextErr(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "cannot find context") ||
		strings.Contains(msg, "unique context id not found")
}

func isDestroyedContextErr(err error) bool {
	return strings.Contains(strings.ToLower(err.Error()), "execution context was destroyed")
}

// EvaluateJS evaluates a JS expression in an isolated world on the active page,
// falling back to the main world if isolated world creation fails.
func (c *CDPClient) EvaluateJS(ctx context.Context, expr string, awaitPromise, returnByValue bool) (json.RawMessage, error) {
	buildParams := func(contextID int) map[string]any {
		params := map[string]any{
			"expression":    expr,
			"awaitPromise":  awaitPromise,
			"returnByValue": returnByValue,
		}
		if contextID > 0 {
			params["contextId"] = contextID
		}
		return params
	}

	contextID, isoErr := c.getIsolatedContextID(ctx)
	if isoErr != nil {
		contextID = 0
	}
	resBytes, err := c.SendCDP(ctx, "Runtime.evaluate", buildParams(contextID))
	if err != nil && contextID > 0 {
		switch {
		case isStaleContextErr(err):
			c.stateMu.Lock()
			c.isolatedContextID = 0
			c.stateMu.Unlock()
			contextID, isoErr = c.getIsolatedContextID(ctx)
			if isoErr != nil {
				contextID = 0
			}
			resBytes, err = c.SendCDP(ctx, "Runtime.evaluate", buildParams(contextID))
		case isDestroyedContextErr(err):
			c.stateMu.Lock()
			c.isolatedContextID = 0
			c.stateMu.Unlock()
		}
	}
	if err != nil {
		return nil, err
	}

	var evalRes struct {
		Result struct {
			Type  string          `json:"type"`
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text      string `json:"text"`
			Exception *struct {
				Description string `json:"description"`
			} `json:"exception"`
		} `json:"exceptionDetails"`
	}

	if err := json.Unmarshal(resBytes, &evalRes); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "unmarshal evaluate result")
	}

	if evalRes.ExceptionDetails != nil {
		desc := evalRes.ExceptionDetails.Text
		if evalRes.ExceptionDetails.Exception != nil && evalRes.ExceptionDetails.Exception.Description != "" {
			desc = evalRes.ExceptionDetails.Exception.Description
		}
		return nil, oops.In(errDomain).Errorf("javascript evaluation error: %s", desc)
	}

	return evalRes.Result.Value, nil
}

// SwitchTarget switches the active CDP connection to targetID if it exists as a page target.
func (c *CDPClient) SwitchTarget(ctx context.Context, targetID string) (*TargetInfo, error) {
	targets, _, err := c.listTargets(ctx)
	if err != nil {
		return nil, err
	}
	var found *TargetInfo
	for i := range targets {
		if targets[i].ID == targetID && targets[i].Type == targetTypePage {
			found = &targets[i]
			break
		}
	}
	if found == nil {
		return nil, oops.In(errDomain).With("target_id", targetID).Errorf("page target %q not found", targetID)
	}

	c.stateMu.Lock()
	sameActive := c.activeConn != nil && c.activeTargetID == targetID
	c.stateMu.Unlock()

	if !sameActive {
		if closeErr := c.Close(); closeErr != nil {
			// Best-effort close of the previous target WebSocket before reconnecting.
			_ = closeErr
		}
		c.stateMu.Lock()
		c.activeTargetID = targetID
		c.isolatedContextID = 0
		c.stateMu.Unlock()

		if err := c.EnsureConnection(ctx); err != nil {
			return nil, err
		}
	}

	if _, err := c.SendCDP(ctx, "Page.bringToFront", nil); err != nil {
		// Best-effort bringToFront.
		_ = err
	}
	return found, nil
}

// GoBack navigates the active page back one entry in session history and returns the target URL.
func (c *CDPClient) GoBack(ctx context.Context) (string, error) {
	raw, err := c.SendCDP(ctx, "Page.getNavigationHistory", nil)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "Page.getNavigationHistory")
	}
	var hist struct {
		CurrentIndex int `json:"currentIndex"`
		Entries      []struct {
			ID  int    `json:"id"`
			URL string `json:"url"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(raw, &hist); err != nil {
		return "", oops.In(errDomain).Wrapf(err, "unmarshal navigation history")
	}
	if hist.CurrentIndex <= 0 || hist.CurrentIndex >= len(hist.Entries) {
		return "", oops.In(errDomain).New("no previous history entry")
	}

	target := hist.Entries[hist.CurrentIndex-1]
	if _, err := c.SendCDP(ctx, "Page.navigateToHistoryEntry", map[string]any{
		"entryId": target.ID,
	}); err != nil {
		return "", oops.In(errDomain).Wrapf(err, "Page.navigateToHistoryEntry")
	}

	c.stateMu.Lock()
	c.isolatedContextID = 0
	c.stateMu.Unlock()

	if err := c.WaitSettle(ctx); err != nil {
		return "", err
	}
	return target.URL, nil
}

// Navigate tells CDP to navigate to url with pacing and waits for settle delay.
func (c *CDPClient) Navigate(ctx context.Context, destURL string) error {
	host, _ := config.ParseURLHostPort(destURL)
	var waitDur time.Duration
	c.stateMu.Lock()
	sameHost := host != "" && c.lastNavHost == host
	if c.cfg != nil && c.cfg.MinNavInterval > 0 {
		now := time.Now()
		if now.Before(c.nextNavAt) {
			waitDur = c.nextNavAt.Sub(now)
			c.nextNavAt = c.nextNavAt.Add(c.cfg.MinNavInterval)
		} else {
			c.nextNavAt = now.Add(c.cfg.MinNavInterval)
		}
	}
	c.stateMu.Unlock()

	if waitDur > 0 {
		select {
		case <-time.After(waitDur):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if sameHost {
		c.waitSettleBestEffort(ctx)
	}

	if _, err := c.SendCDP(ctx, "Page.navigate", map[string]any{
		"url": destURL,
	}); err != nil {
		return oops.In(errDomain).Wrapf(err, "Page.navigate")
	}

	c.stateMu.Lock()
	c.lastNavHost = host
	c.isolatedContextID = 0
	c.stateMu.Unlock()

	return c.WaitSettle(ctx)
}

// WaitSettle waits for SettleDelay without using arbitrary sleeps.
func (c *CDPClient) waitSettleBestEffort(ctx context.Context) {
	if err := c.WaitSettle(ctx); err != nil {
		return
	}
}

func (c *CDPClient) WaitSettle(ctx context.Context) error {
	delay := c.cfg.SettleDelay
	if delay <= 0 {
		return nil
	}
	select {
	case <-time.After(delay):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// InsertText sends Input.insertText via CDP.
func (c *CDPClient) InsertText(ctx context.Context, text string) error {
	_, err := c.SendCDP(ctx, "Input.insertText", map[string]any{
		"text": text,
	})
	return err
}

type keySpec struct {
	key       string
	code      string
	vk        int
	text      string
	modifiers int
}

var namedKeySpecs = map[string]keySpec{
	"arrowdown":  {key: "ArrowDown", code: "ArrowDown", vk: 40},
	"arrowup":    {key: "ArrowUp", code: "ArrowUp", vk: 38},
	"arrowleft":  {key: "ArrowLeft", code: "ArrowLeft", vk: 37},
	"arrowright": {key: "ArrowRight", code: "ArrowRight", vk: 39},
	"enter":      {key: "Enter", code: "Enter", vk: 13, text: "\r"},
	"tab":        {key: "Tab", code: "Tab", vk: 9},
	"escape":     {key: "Escape", code: "Escape", vk: 27},
	"backspace":  {key: keyBackspace, code: keyBackspace, vk: 8},
	"delete":     {key: "Delete", code: "Delete", vk: 46},
	"home":       {key: "Home", code: "Home", vk: 36},
	"end":        {key: "End", code: "End", vk: 35},
	"pageup":     {key: "PageUp", code: "PageUp", vk: 33},
	"pagedown":   {key: "PageDown", code: "PageDown", vk: 34},
	"space":      {key: " ", code: "Space", vk: 32, text: " "},
}

func resolveKeySpec(key string, modifiers []string) (keySpec, error) {
	trimmed := strings.TrimSpace(key)
	if trimmed == "" {
		return keySpec{}, oops.In(errDomain).New("key is required")
	}

	const (
		modAlt     = 1
		modControl = 2
		modMeta    = 4
		modShift   = 8
	)

	var modMask int
	for _, m := range modifiers {
		switch strings.ToLower(strings.TrimSpace(m)) {
		case "alt":
			modMask |= modAlt
		case "control", "ctrl":
			modMask |= modControl
		case "meta", "command", "cmd":
			modMask |= modMeta
		case "shift":
			modMask |= modShift
		default:
			return keySpec{}, oops.In(errDomain).Errorf("unknown modifier %q", m)
		}
	}

	var spec keySpec
	if named, ok := namedKeySpecs[strings.ToLower(trimmed)]; ok {
		spec = named
	} else if len(trimmed) == 1 && trimmed[0] >= 0x21 && trimmed[0] <= 0x7E {
		ch := trimmed[0]
		spec = keySpec{
			key:  trimmed,
			text: trimmed,
		}
		switch {
		case ch >= 'a' && ch <= 'z':
			upper := ch - 'a' + 'A'
			spec.code = "Key" + string(upper)
			spec.vk = int(upper)
			if modMask&modShift != 0 {
				spec.key = string(upper)
				spec.text = string(upper)
			}
		case ch >= 'A' && ch <= 'Z':
			spec.code = "Key" + string(ch)
			spec.vk = int(ch)
		case ch >= '0' && ch <= '9':
			spec.code = "Digit" + string(ch)
			spec.vk = int(ch)
		}
	} else {
		return keySpec{}, oops.In(errDomain).Errorf("unsupported key %q", key)
	}

	spec.modifiers = modMask
	if modMask&(modAlt|modControl|modMeta) != 0 {
		spec.text = ""
	}
	return spec, nil
}

func (c *CDPClient) dispatchKeyPress(ctx context.Context, spec keySpec, label string) error {
	for _, typ := range []string{"keyDown", "keyUp"} {
		params := map[string]any{
			cdpParamType: typ,
			"key":        spec.key,
		}
		if spec.code != "" {
			params["code"] = spec.code
		}
		if spec.vk != 0 {
			params["windowsVirtualKeyCode"] = spec.vk
		}
		if spec.modifiers != 0 {
			params["modifiers"] = spec.modifiers
		}
		if typ == "keyDown" && spec.text != "" {
			params["text"] = spec.text
		}
		if _, err := c.SendCDP(ctx, "Input.dispatchKeyEvent", params); err != nil {
			if label != "" {
				return oops.In(errDomain).Wrapf(err, "%s %s", label, typ)
			}
			return oops.In(errDomain).Wrapf(err, "Input.dispatchKeyEvent %s", typ)
		}
	}
	return nil
}

// PressKey dispatches native CDP keyDown/keyUp events to the currently focused element.
func (c *CDPClient) PressKey(ctx context.Context, key string, modifiers []string, repeat int) error {
	if repeat > 50 {
		return oops.In(errDomain).Errorf("repeat must be <= 50, got %d", repeat)
	}
	if repeat <= 0 {
		repeat = 1
	}
	spec, err := resolveKeySpec(key, modifiers)
	if err != nil {
		return err
	}
	for range repeat {
		if err := c.dispatchKeyPress(ctx, spec, ""); err != nil {
			return err
		}
	}
	c.waitSettleBestEffort(ctx)
	return nil
}

// ClearFocusedInput selects all text in the currently focused element and deletes it via CDP key events.
func (c *CDPClient) ClearFocusedInput(ctx context.Context) error {
	keys := []struct {
		label string
		spec  keySpec
	}{
		{label: "selectAll", spec: keySpec{key: "a", code: "KeyA", vk: 65, modifiers: 2}},
		{label: "backspace", spec: namedKeySpecs["backspace"]},
	}
	for _, k := range keys {
		if err := c.dispatchKeyPress(ctx, k.spec, k.label); err != nil {
			return err
		}
	}
	return nil
}

// CaptureScreenshot captures screenshot in format (png, jpeg, webp) returning base64 bytes.
func (c *CDPClient) CaptureScreenshot(ctx context.Context, format string) (string, error) {
	if format == "" {
		format = "png"
	}
	resBytes, err := c.SendCDP(ctx, "Page.captureScreenshot", map[string]any{
		"format": format,
	})
	if err != nil {
		return "", err
	}

	var res struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(resBytes, &res); err != nil {
		return "", oops.In(errDomain).Wrapf(err, "unmarshal screenshot result")
	}
	return res.Data, nil
}

// Close closes the active connection cleanly.
func (c *CDPClient) Close() error {
	c.stateMu.Lock()
	conn := c.activeConn
	c.activeConn = nil
	c.activeTargetID = ""
	c.activeSessionID = ""
	c.lastNavHost = ""
	c.isolatedContextID = 0
	c.stopIdleTimerLocked()
	c.stateMu.Unlock()

	if conn != nil {
		return conn.Close()
	}
	return nil
}
