package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net"
	"net/http"
	"sort"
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
	cdpParamType             = "type"
	cdpParamButton           = "button"
	cdpParamTargetID         = "targetId"
	cdpParamURL              = "url"
	cdpParamText             = "text"
	targetTypePage           = "page"
	keyBackspace             = "Backspace"
	defaultMaxTabs           = 8
	defaultForegroundTimeout = 30 * time.Second
)

// ErrTabNotFound is returned when an operation references an unknown or expired tab_id.
var ErrTabNotFound = errors.New("tab not found")

// TabInfo describes an open browser tab managed by CDPClient.
type TabInfo struct {
	TabID string `json:"tab_id"`
	URL   string `json:"url"`
	Title string `json:"title"`
}

// ViewportMetrics describes the browser CSS viewport dimensions in logical pixels.
type ViewportMetrics struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

type cdpTargetInfo struct {
	TargetID string `json:"targetId"`
	Type     string `json:"type"`
	Title    string `json:"title"`
	URL      string `json:"url"`
	OpenerID string `json:"openerId"`
}

type managedTab struct {
	targetID          string
	sessionID         string
	isolatedContextID int
	lastNavHost       string
	nextNavAt         time.Time
	createdAt         time.Time
	lastUsed          time.Time
	idleTimer         *time.Timer
	lastMouseX        int
	lastMouseY        int
	hasMousePos       bool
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

// CDPClient multiplexes isolated browser tabs over Chromium's browser-level CDP WebSocket.
type CDPClient struct {
	cfg        *config.Config
	httpClient *http.Client
	dialer     *websocket.Dialer

	initMu  sync.Mutex
	writeMu sync.Mutex
	fgCh    chan struct{}
	stateMu sync.Mutex

	activeConn     *websocket.Conn
	tabs           map[string]*managedTab
	orphanedTabIDs []string
	pending        map[int64]pendingReq
	closed         bool
	msgID          atomic.Int64
}

// NewCDPClient creates a new browser-level CDP client.
func NewCDPClient(cfg *config.Config) *CDPClient {
	return &CDPClient{
		cfg: cfg,
		httpClient: &http.Client{
			Timeout: 5 * time.Second,
		},
		dialer: &websocket.Dialer{
			HandshakeTimeout: 5 * time.Second,
		},
		tabs:    make(map[string]*managedTab),
		pending: make(map[int64]pendingReq),
		fgCh:    make(chan struct{}, 1),
	}
}

func (c *CDPClient) maxTabs() int {
	if c.cfg != nil && c.cfg.MaxTabs > 0 {
		return c.cfg.MaxTabs
	}
	return defaultMaxTabs
}

func tabNotFoundErr(tabID string) error {
	return oops.In(errDomain).With("tab_id", tabID).Wrapf(ErrTabNotFound, "tab %q not found; call browser_open_tab to open a new tab", tabID)
}

// getBrowserWSURL queries /json/version on the CDP host and returns the rewritten browser WebSocket URL.
func (c *CDPClient) getBrowserWSURL(ctx context.Context) (string, error) {
	if c.cfg == nil || strings.TrimSpace(c.cfg.CDPHost) == "" {
		return "", oops.In(errDomain).New("cdp host is not configured")
	}
	resolvedHost := config.ResolveCDPHost(ctx, c.cfg.CDPHost, net.DefaultResolver.LookupHost)
	versionURL := fmt.Sprintf("http://%s/json/version", net.JoinHostPort(resolvedHost, c.cfg.CDPPort))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, versionURL, http.NoBody)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "create cdp version request")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "cdp version query failed for %s", versionURL)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", oops.In(errDomain).Errorf("cdp version query returned status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "read cdp version body")
	}

	var ver struct {
		WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
	}
	if err := json.Unmarshal(body, &ver); err != nil {
		return "", oops.In(errDomain).Wrapf(err, "parse cdp version response")
	}
	if strings.TrimSpace(ver.WebSocketDebuggerURL) == "" {
		return "", oops.In(errDomain).New("cdp version response missing webSocketDebuggerUrl")
	}

	return config.RewriteWSUrl(ver.WebSocketDebuggerURL, resolvedHost, c.cfg.CDPPort), nil
}

// readLoop listens for incoming CDP messages and routes them to pending channels or tab eviction handlers.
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
				TargetID  string `json:"targetId"`
			} `json:"params"`
		}

		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}

		switch msg.Method {
		case "Target.detachedFromTarget":
			c.evictTabBySession(msg.Params.SessionID)
			continue
		case "Target.targetDestroyed":
			c.evictTabByID(msg.Params.TargetID)
			continue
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

func (c *CDPClient) evictTabBySession(sessionID string) {
	if sessionID == "" {
		return
	}
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	for id, tab := range c.tabs {
		if tab.sessionID == sessionID {
			if tab.idleTimer != nil {
				tab.idleTimer.Stop()
				tab.idleTimer = nil
			}
			delete(c.tabs, id)
			return
		}
	}
}

func (c *CDPClient) evictTabByID(targetID string) {
	if targetID == "" {
		return
	}
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if tab, ok := c.tabs[targetID]; ok {
		if tab.idleTimer != nil {
			tab.idleTimer.Stop()
			tab.idleTimer = nil
		}
		delete(c.tabs, targetID)
	}
}

// armTabIdleTimerLocked arms or resets the per-tab idle reaper. Caller must hold stateMu.
func (c *CDPClient) armTabIdleTimerLocked(ctx context.Context, tab *managedTab) {
	if tab.idleTimer != nil {
		tab.idleTimer.Stop()
		tab.idleTimer = nil
	}
	if c.closed || c.cfg == nil || c.cfg.TabIdleTimeout <= 0 {
		return
	}
	tabID := tab.targetID
	sessID := tab.sessionID
	baseCtx := context.WithoutCancel(ctx)
	tab.idleTimer = time.AfterFunc(c.cfg.TabIdleTimeout, func() {
		c.reapIdleTab(baseCtx, tabID, sessID)
	})
}

func (c *CDPClient) reapIdleTab(ctx context.Context, tabID, sessionID string) {
	c.stateMu.Lock()
	if c.closed {
		c.stateMu.Unlock()
		return
	}
	tab, ok := c.tabs[tabID]
	if !ok || tab.sessionID != sessionID {
		c.stateMu.Unlock()
		return
	}
	if tab.idleTimer != nil {
		tab.idleTimer.Stop()
		tab.idleTimer = nil
	}
	delete(c.tabs, tabID)
	conn := c.activeConn
	c.stateMu.Unlock()

	if conn != nil {
		reapCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if _, err := c.sendCDPDirect(reapCtx, conn, "Target.closeTarget", map[string]any{
			cdpParamTargetID: tabID,
		}, ""); err != nil {
			// Best-effort close of idle target.
			_ = err
		}
	}
}

// clearAllTabsLocked stops all per-tab idle timers and clears the tabs map. Caller must hold stateMu.
func (c *CDPClient) clearAllTabsLocked() {
	for id, tab := range c.tabs {
		if tab.idleTimer != nil {
			tab.idleTimer.Stop()
			tab.idleTimer = nil
		}
		delete(c.tabs, id)
	}
}

// handleDisconnect resets active connection state, evicts stale tab sessions, and fails fast all in-flight requests.
func (c *CDPClient) handleDisconnect(conn *websocket.Conn, err error) {
	c.stateMu.Lock()
	if c.activeConn == conn {
		c.activeConn = nil
		if !c.closed {
			for id := range c.tabs {
				c.orphanedTabIDs = append(c.orphanedTabIDs, id)
			}
		}
		c.clearAllTabsLocked()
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

// EnsureConnection verifies or establishes the browser-level CDP WebSocket connection.
func (c *CDPClient) EnsureConnection(ctx context.Context) error {
	c.initMu.Lock()
	defer c.initMu.Unlock()

	c.stateMu.Lock()
	conn := c.activeConn
	c.stateMu.Unlock()

	if conn != nil {
		return nil
	}

	wsURL, err := c.getBrowserWSURL(ctx)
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
	c.closed = false
	orphans := c.orphanedTabIDs
	c.orphanedTabIDs = nil
	c.stateMu.Unlock()

	go c.readLoop(newConn)

	if len(orphans) > 0 {
		cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		for _, id := range orphans {
			if _, closeErr := c.sendCDPDirect(cleanCtx, newConn, "Target.closeTarget", map[string]any{cdpParamTargetID: id}, ""); closeErr != nil {
				_ = closeErr
			}
		}
	}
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

func (c *CDPClient) acquireBrowserConn(ctx context.Context) (*websocket.Conn, error) {
	for {
		if err := c.EnsureConnection(ctx); err != nil {
			return nil, err
		}
		c.stateMu.Lock()
		conn := c.activeConn
		c.stateMu.Unlock()
		if conn != nil {
			return conn, nil
		}
	}
}

// SendCDP executes a browser-level CDP command (without a tab sessionId).
func (c *CDPClient) SendCDP(ctx context.Context, method string, params any) (json.RawMessage, error) {
	conn, err := c.acquireBrowserConn(ctx)
	if err != nil {
		return nil, err
	}
	return c.sendCDPDirect(ctx, conn, method, params, "")
}

func (c *CDPClient) acquireTabSession(ctx context.Context, tabID string) (*websocket.Conn, string, error) {
	conn, err := c.acquireBrowserConn(ctx)
	if err != nil {
		return nil, "", err
	}
	c.stateMu.Lock()
	tab, ok := c.tabs[tabID]
	if !ok {
		c.stateMu.Unlock()
		return nil, "", tabNotFoundErr(tabID)
	}
	tab.lastUsed = time.Now()
	c.armTabIdleTimerLocked(ctx, tab)
	sessID := tab.sessionID
	c.stateMu.Unlock()
	return conn, sessID, nil
}

func (c *CDPClient) sendTabCDP(ctx context.Context, tabID, method string, params any) (json.RawMessage, error) {
	conn, sessID, err := c.acquireTabSession(ctx, tabID)
	if err != nil {
		return nil, err
	}
	return c.sendCDPDirect(ctx, conn, method, params, sessID)
}

func (c *CDPClient) getTargets(ctx context.Context) ([]cdpTargetInfo, error) {
	raw, err := c.SendCDP(ctx, "Target.getTargets", nil)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "Target.getTargets")
	}
	var res struct {
		TargetInfos []cdpTargetInfo `json:"targetInfos"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "unmarshal Target.getTargets")
	}
	return res.TargetInfos, nil
}

func (c *CDPClient) lookupTargetInfo(ctx context.Context, targetID, fallbackURL string) TabInfo {
	info := TabInfo{TabID: targetID, URL: fallbackURL}
	targets, err := c.getTargets(ctx)
	if err != nil {
		return info
	}
	for _, t := range targets {
		if t.TargetID == targetID {
			if t.URL != "" {
				info.URL = t.URL
			}
			info.Title = t.Title
			return info
		}
	}
	return info
}

func (c *CDPClient) closeTargetBestEffort(ctx context.Context, targetID string) {
	cleanCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	if _, err := c.SendCDP(cleanCtx, "Target.closeTarget", map[string]any{cdpParamTargetID: targetID}); err != nil {
		// Best-effort cleanup of newly created or orphaned target.
		_ = err
	}
}

// OpenTab opens a new background browser tab, attaches a flattened CDP session,
// enforces MaxTabs, and arms its idle reaper.
func (c *CDPClient) OpenTab(ctx context.Context, destURL string) (*TabInfo, error) {
	if err := c.EnsureConnection(ctx); err != nil {
		return nil, err
	}

	c.stateMu.Lock()
	if len(c.tabs) >= c.maxTabs() {
		capLimit := c.maxTabs()
		c.stateMu.Unlock()
		return nil, oops.In(errDomain).Errorf("maximum open tabs (%d) reached; close an existing tab with browser_close_tab first", capLimit)
	}
	c.stateMu.Unlock()

	targetURL := strings.TrimSpace(destURL)
	if targetURL == "" {
		targetURL = "about:blank"
	}

	createRaw, err := c.SendCDP(ctx, "Target.createTarget", map[string]any{
		cdpParamURL:  targetURL,
		"background": true,
	})
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "Target.createTarget")
	}
	var created struct {
		TargetID string `json:"targetId"`
	}
	if unmarshalErr := json.Unmarshal(createRaw, &created); unmarshalErr != nil || created.TargetID == "" {
		return nil, oops.In(errDomain).Wrapf(unmarshalErr, "parse Target.createTarget response")
	}

	attachRaw, err := c.SendCDP(ctx, "Target.attachToTarget", map[string]any{
		cdpParamTargetID: created.TargetID,
		"flatten":        true,
	})
	if err != nil {
		c.closeTargetBestEffort(ctx, created.TargetID)
		return nil, oops.In(errDomain).Wrapf(err, "Target.attachToTarget")
	}
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if unmarshalErr := json.Unmarshal(attachRaw, &attached); unmarshalErr != nil || attached.SessionID == "" {
		c.closeTargetBestEffort(ctx, created.TargetID)
		return nil, oops.In(errDomain).Wrapf(unmarshalErr, "parse Target.attachToTarget response")
	}

	host, _ := config.ParseURLHostPort(targetURL)
	now := time.Now()
	tab := &managedTab{
		targetID:    created.TargetID,
		sessionID:   attached.SessionID,
		lastNavHost: host,
		createdAt:   now,
		lastUsed:    now,
	}

	c.stateMu.Lock()
	if len(c.tabs) >= c.maxTabs() {
		capLimit := c.maxTabs()
		c.stateMu.Unlock()
		c.closeTargetBestEffort(ctx, created.TargetID)
		return nil, oops.In(errDomain).Errorf("maximum open tabs (%d) reached; close an existing tab with browser_close_tab first", capLimit)
	}
	c.tabs[created.TargetID] = tab
	c.armTabIdleTimerLocked(ctx, tab)
	c.stateMu.Unlock()

	if targetURL != "about:blank" {
		c.waitSettleBestEffort(ctx)
	}

	info := c.lookupTargetInfo(ctx, created.TargetID, targetURL)
	return &info, nil
}

// CloseTab closes a managed tab, stops its idle timer, and removes it from tracking.
func (c *CDPClient) CloseTab(ctx context.Context, tabID string) error {
	c.stateMu.Lock()
	_, ok := c.tabs[tabID]
	c.stateMu.Unlock()
	if !ok {
		return tabNotFoundErr(tabID)
	}

	if _, err := c.SendCDP(ctx, "Target.closeTarget", map[string]any{
		cdpParamTargetID: tabID,
	}); err != nil {
		return oops.In(errDomain).With("tab_id", tabID).Wrapf(err, "Target.closeTarget")
	}

	c.stateMu.Lock()
	if tab, exists := c.tabs[tabID]; exists {
		if tab.idleTimer != nil {
			tab.idleTimer.Stop()
			tab.idleTimer = nil
		}
		delete(c.tabs, tabID)
	}
	c.stateMu.Unlock()
	return nil
}

// FocusTab brings a managed tab to the foreground in Chromium (e.g. for Neko handoff)
// and suspends its idle reaper until the next tool call on the tab.
func (c *CDPClient) FocusTab(ctx context.Context, tabID string) (*TabInfo, error) {
	if err := c.withForeground(ctx, tabID, func(fgCtx context.Context) error {
		if _, err := c.sendTabCDP(fgCtx, tabID, "Page.bringToFront", nil); err != nil {
			// Best-effort Page.bringToFront after Target.activateTarget.
			_ = err
		}
		return nil
	}); err != nil {
		return nil, err
	}
	c.stateMu.Lock()
	if tab, ok := c.tabs[tabID]; ok && tab.idleTimer != nil {
		tab.idleTimer.Stop()
		tab.idleTimer = nil
	}
	c.stateMu.Unlock()
	info := c.lookupTargetInfo(ctx, tabID, "")
	return &info, nil
}

// ListTabs returns all managed tabs reconciled against Chromium's live page targets.
func (c *CDPClient) ListTabs(ctx context.Context) ([]TabInfo, error) {
	snapshotTime := time.Now()
	targets, err := c.getTargets(ctx)
	if err != nil {
		return nil, err
	}
	live := make(map[string]cdpTargetInfo, len(targets))
	for _, t := range targets {
		if t.Type == targetTypePage {
			live[t.TargetID] = t
		}
	}

	c.stateMu.Lock()
	tabs := make([]TabInfo, 0, len(c.tabs))
	for id, tab := range c.tabs {
		t, ok := live[id]
		if !ok {
			if !tab.createdAt.Before(snapshotTime) {
				tabs = append(tabs, TabInfo{TabID: id})
				continue
			}
			if tab.idleTimer != nil {
				tab.idleTimer.Stop()
				tab.idleTimer = nil
			}
			delete(c.tabs, id)
			continue
		}
		tabs = append(tabs, TabInfo{
			TabID: id,
			URL:   t.URL,
			Title: t.Title,
		})
	}
	var latePopups []cdpTargetInfo
	for _, t := range live {
		if t.OpenerID == "" {
			continue
		}
		if _, openerManaged := c.tabs[t.OpenerID]; !openerManaged {
			continue
		}
		if _, alreadyTracked := c.tabs[t.TargetID]; !alreadyTracked {
			latePopups = append(latePopups, t)
		}
	}
	c.stateMu.Unlock()

	for i := range latePopups {
		if info, attachErr := c.attachPopupTarget(ctx, &latePopups[i], false); attachErr == nil {
			tabs = append(tabs, info)
		}
	}

	sort.Slice(tabs, func(i, j int) bool {
		return tabs[i].TabID < tabs[j].TabID
	})
	return tabs, nil
}

// SnapshotPageTargetIDs returns the set of currently open page target IDs.
func (c *CDPClient) SnapshotPageTargetIDs(ctx context.Context) map[string]struct{} {
	targets, err := c.getTargets(ctx)
	if err != nil {
		return nil
	}
	ids := make(map[string]struct{}, len(targets))
	for _, t := range targets {
		if t.Type == targetTypePage {
			ids[t.TargetID] = struct{}{}
		}
	}
	return ids
}

// FindAndAttachPopup checks for a newly opened page target whose openerId matches openerTabID,
// attaches a flattened session, registers it as a managed tab, and returns its TabInfo.
func (c *CDPClient) FindAndAttachPopup(ctx context.Context, openerTabID string, beforeIDs map[string]struct{}) (TabInfo, bool, error) {
	if beforeIDs == nil {
		return TabInfo{}, false, nil
	}
	c.waitSettleBestEffort(ctx)
	targets, err := c.getTargets(ctx)
	if err != nil {
		return TabInfo{}, false, err
	}

	var popup *cdpTargetInfo
	for i := range targets {
		t := &targets[i]
		if t.Type != targetTypePage || t.OpenerID != openerTabID {
			continue
		}
		if _, existed := beforeIDs[t.TargetID]; existed {
			continue
		}
		popup = t
		break
	}
	if popup == nil {
		return TabInfo{}, false, nil
	}

	info, err := c.attachPopupTarget(ctx, popup, true)
	if err != nil {
		return TabInfo{}, false, err
	}
	return info, true, nil
}

func (c *CDPClient) attachPopupTarget(ctx context.Context, popup *cdpTargetInfo, closeOnFailure bool) (TabInfo, error) {
	c.stateMu.Lock()
	if _, already := c.tabs[popup.TargetID]; already {
		c.stateMu.Unlock()
		return TabInfo{TabID: popup.TargetID, URL: popup.URL, Title: popup.Title}, nil
	}
	if len(c.tabs) >= c.maxTabs() {
		capLimit := c.maxTabs()
		c.stateMu.Unlock()
		if closeOnFailure {
			c.closeTargetBestEffort(ctx, popup.TargetID)
		}
		return TabInfo{}, oops.In(errDomain).Errorf("maximum open tabs (%d) reached; cannot attach popup %s", capLimit, popup.TargetID)
	}
	c.stateMu.Unlock()

	attachRaw, err := c.SendCDP(ctx, "Target.attachToTarget", map[string]any{
		cdpParamTargetID: popup.TargetID,
		"flatten":        true,
	})
	if err != nil {
		if closeOnFailure {
			c.closeTargetBestEffort(ctx, popup.TargetID)
		}
		return TabInfo{}, oops.In(errDomain).Wrapf(err, "Target.attachToTarget popup")
	}
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if unmarshalErr := json.Unmarshal(attachRaw, &attached); unmarshalErr != nil || attached.SessionID == "" {
		if closeOnFailure {
			c.closeTargetBestEffort(ctx, popup.TargetID)
		}
		return TabInfo{}, oops.In(errDomain).Wrapf(unmarshalErr, "parse Target.attachToTarget popup response")
	}

	host, _ := config.ParseURLHostPort(popup.URL)
	now := time.Now()
	tab := &managedTab{
		targetID:    popup.TargetID,
		sessionID:   attached.SessionID,
		lastNavHost: host,
		createdAt:   now,
		lastUsed:    now,
	}

	c.stateMu.Lock()
	c.tabs[popup.TargetID] = tab
	c.armTabIdleTimerLocked(ctx, tab)
	c.stateMu.Unlock()

	return TabInfo{TabID: popup.TargetID, URL: popup.URL, Title: popup.Title}, nil
}

// withForeground acquires the foreground lock while respecting ctx cancellation,
// bounds the operation by defaultForegroundTimeout so a hung tab cannot wedge
// subsequent callers, activates tabID so Chromium reports genuine visibility/focus,
// and executes fn with the bounded context while holding the lock.
func (c *CDPClient) withForeground(ctx context.Context, tabID string, fn func(context.Context) error) error {
	if _, _, err := c.acquireTabSession(ctx, tabID); err != nil {
		return err
	}
	fgCtx, cancel := context.WithTimeout(ctx, defaultForegroundTimeout)
	defer cancel()

	select {
	case c.fgCh <- struct{}{}:
		defer func() { <-c.fgCh }()
	case <-fgCtx.Done():
		return fgCtx.Err()
	}

	if _, err := c.SendCDP(fgCtx, "Target.activateTarget", map[string]any{
		cdpParamTargetID: tabID,
	}); err != nil {
		return oops.In(errDomain).With("tab_id", tabID).Wrapf(err, "Target.activateTarget")
	}
	return fn(fgCtx)
}

func (c *CDPClient) getTabMousePos(tabID string) (int, int, bool) {
	c.stateMu.Lock()
	defer c.stateMu.Unlock()
	if tab, ok := c.tabs[tabID]; ok && tab.hasMousePos {
		return tab.lastMouseX, tab.lastMouseY, true
	}
	return 0, 0, false
}

func (c *CDPClient) setTabMousePos(tabID string, x, y int) {
	c.stateMu.Lock()
	if tab, ok := c.tabs[tabID]; ok {
		tab.lastMouseX = x
		tab.lastMouseY = y
		tab.hasMousePos = true
	}
	c.stateMu.Unlock()
}

// DispatchTrustedClick performs a foreground-locked curved pointer trajectory, mousePressed,
// human-range hold, and mouseReleased sequence via CDP.
func (c *CDPClient) DispatchTrustedClick(ctx context.Context, tabID string, x, y int) error {
	return c.withForeground(ctx, tabID, func(fgCtx context.Context) error {
		startX, startY, hasPos := c.getTabMousePos(tabID)
		if !hasPos {
			startX, startY = randomStartPoint()
		}
		//nolint:gosec // G404: non-security step count and arc jitter for mouse trajectory.
		steps := mouseMoveStepsMin + rand.IntN(mouseMoveStepsMax-mouseMoveStepsMin+1)
		dist := math.Hypot(float64(x-startX), float64(y-startY))
		maxArc := math.Min(40.0, dist*0.18)
		//nolint:gosec // G404: non-security perpendicular arc offset for mouse trajectory.
		arcOffset := (rand.Float64()*2 - 1) * maxArc

		for i, pt := range buildPointerTrajectory(startX, startY, x, y, steps, arcOffset) {
			if i > 0 {
				if err := c.waitHumanDelay(fgCtx, minMouseMoveStep, mouseMoveStepMax); err != nil {
					return err
				}
			}
			if _, err := c.sendTabCDP(fgCtx, tabID, "Input.dispatchMouseEvent", map[string]any{
				cdpParamType:   "mouseMoved",
				"x":            pt.x,
				"y":            pt.y,
				cdpParamButton: "none",
			}); err != nil {
				return oops.In(errDomain).Wrapf(err, "mouseMoved")
			}
			c.setTabMousePos(tabID, pt.x, pt.y)
		}

		if _, err := c.sendTabCDP(fgCtx, tabID, "Input.dispatchMouseEvent", map[string]any{
			cdpParamType:   "mousePressed",
			"x":            x,
			"y":            y,
			cdpParamButton: "left",
			"buttons":      1,
			"clickCount":   1,
		}); err != nil {
			return oops.In(errDomain).Wrapf(err, "mousePressed")
		}

		if err := c.waitHumanDelay(fgCtx, minClickHold, clickHoldMax); err != nil {
			return err
		}

		if _, err := c.sendTabCDP(fgCtx, tabID, "Input.dispatchMouseEvent", map[string]any{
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
	})
}

// Scroll dispatches a foreground-locked native CDP mouseWheel event at (x, y) and waits for settle delay.
func (c *CDPClient) Scroll(ctx context.Context, tabID string, x, y, deltaX, deltaY int) error {
	return c.withForeground(ctx, tabID, func(fgCtx context.Context) error {
		if _, err := c.sendTabCDP(fgCtx, tabID, "Input.dispatchMouseEvent", map[string]any{
			cdpParamType: "mouseWheel",
			"x":          x,
			"y":          y,
			"deltaX":     deltaX,
			"deltaY":     deltaY,
		}); err != nil {
			return oops.In(errDomain).Wrapf(err, "mouseWheel")
		}
		return c.WaitSettle(fgCtx)
	})
}

// getIsolatedContextID returns a cached isolated execution context ID for tabID or creates one
// on the main frame so page scripts cannot observe CDP evaluations in the main world.
func (c *CDPClient) getIsolatedContextID(ctx context.Context, tabID string) (int, error) {
	c.stateMu.Lock()
	tab, ok := c.tabs[tabID]
	if !ok {
		c.stateMu.Unlock()
		return 0, tabNotFoundErr(tabID)
	}
	ctxID := tab.isolatedContextID
	c.stateMu.Unlock()
	if ctxID > 0 {
		return ctxID, nil
	}

	treeBytes, err := c.sendTabCDP(ctx, tabID, "Page.getFrameTree", nil)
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

	worldBytes, err := c.sendTabCDP(ctx, tabID, "Page.createIsolatedWorld", map[string]any{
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
	if t, exists := c.tabs[tabID]; exists {
		t.isolatedContextID = world.ExecutionContextID
	}
	c.stateMu.Unlock()
	return world.ExecutionContextID, nil
}

func (c *CDPClient) clearIsolatedContextID(tabID string) {
	c.stateMu.Lock()
	if t, exists := c.tabs[tabID]; exists {
		t.isolatedContextID = 0
	}
	c.stateMu.Unlock()
}

func isStaleContextErr(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "cannot find context") ||
		strings.Contains(msg, "unique context id not found")
}

func isDestroyedContextErr(err error) bool {
	return strings.Contains(strings.ToLower(err.Error()), "execution context was destroyed")
}

// EvaluateJS evaluates a JS expression in an isolated world on tabID (background-safe),
// falling back to the main world if isolated world creation fails.
func (c *CDPClient) EvaluateJS(ctx context.Context, tabID, expr string, awaitPromise, returnByValue bool) (json.RawMessage, error) {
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

	contextID, isoErr := c.getIsolatedContextID(ctx, tabID)
	if isoErr != nil {
		if errors.Is(isoErr, ErrTabNotFound) {
			return nil, isoErr
		}
		contextID = 0
	}
	resBytes, err := c.sendTabCDP(ctx, tabID, "Runtime.evaluate", buildParams(contextID))
	if err != nil && contextID > 0 {
		switch {
		case isStaleContextErr(err):
			c.clearIsolatedContextID(tabID)
			contextID, isoErr = c.getIsolatedContextID(ctx, tabID)
			if isoErr != nil {
				contextID = 0
			}
			resBytes, err = c.sendTabCDP(ctx, tabID, "Runtime.evaluate", buildParams(contextID))
		case isDestroyedContextErr(err):
			c.clearIsolatedContextID(tabID)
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

// GoBack navigates tabID back one entry in session history (background-safe) and returns the target URL.
func (c *CDPClient) GoBack(ctx context.Context, tabID string) (string, error) {
	raw, err := c.sendTabCDP(ctx, tabID, "Page.getNavigationHistory", nil)
	if err != nil {
		if errors.Is(err, ErrTabNotFound) {
			return "", err
		}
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
	if _, err := c.sendTabCDP(ctx, tabID, "Page.navigateToHistoryEntry", map[string]any{
		"entryId": target.ID,
	}); err != nil {
		return "", oops.In(errDomain).Wrapf(err, "Page.navigateToHistoryEntry")
	}

	c.clearIsolatedContextID(tabID)

	if err := c.WaitSettle(ctx); err != nil {
		return "", err
	}
	return target.URL, nil
}

// Navigate navigates tabID to destURL with per-tab pacing (background-safe) and waits for settle delay.
func (c *CDPClient) Navigate(ctx context.Context, tabID, destURL string) error {
	host, _ := config.ParseURLHostPort(destURL)
	var waitDur time.Duration

	c.stateMu.Lock()
	tab, ok := c.tabs[tabID]
	if !ok {
		c.stateMu.Unlock()
		return tabNotFoundErr(tabID)
	}
	sameHost := host != "" && tab.lastNavHost == host
	if c.cfg != nil && c.cfg.MinNavInterval > 0 {
		now := time.Now()
		if now.Before(tab.nextNavAt) {
			waitDur = tab.nextNavAt.Sub(now)
			tab.nextNavAt = tab.nextNavAt.Add(c.cfg.MinNavInterval)
		} else {
			tab.nextNavAt = now.Add(c.cfg.MinNavInterval)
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

	if _, err := c.sendTabCDP(ctx, tabID, "Page.navigate", map[string]any{
		cdpParamURL: destURL,
	}); err != nil {
		if errors.Is(err, ErrTabNotFound) {
			return err
		}
		return oops.In(errDomain).Wrapf(err, "Page.navigate")
	}

	c.stateMu.Lock()
	if t, exists := c.tabs[tabID]; exists {
		t.lastNavHost = host
		t.isolatedContextID = 0
	}
	c.stateMu.Unlock()

	return c.WaitSettle(ctx)
}

func (c *CDPClient) waitSettleBestEffort(ctx context.Context) {
	if err := c.WaitSettle(ctx); err != nil {
		return
	}
}

// WaitSettle waits for SettleDelay without using arbitrary sleeps.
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

// InsertText sends foreground-locked Input.insertText via CDP.
func (c *CDPClient) InsertText(ctx context.Context, tabID, text string) error {
	return c.withForeground(ctx, tabID, func(fgCtx context.Context) error {
		_, err := c.sendTabCDP(fgCtx, tabID, "Input.insertText", map[string]any{
			cdpParamText: text,
		})
		return err
	})
}

// TypeText acquires the foreground lock once and types text rune-by-rune using native
// Input.dispatchKeyEvent pairs for printable ASCII (0x20-0x7E) with randomized inter-keystroke
// pacing when SettleDelay > 0, falling back to Input.insertText for newlines and non-ASCII runes.
func (c *CDPClient) TypeText(ctx context.Context, tabID, text string) error {
	return c.withForeground(ctx, tabID, func(fgCtx context.Context) error {
		for i, r := range text {
			if i > 0 {
				if err := c.waitHumanDelay(fgCtx, minKeystrokeDelay, keystrokeDelayMax); err != nil {
					return err
				}
			}
			if err := c.dispatchRune(fgCtx, tabID, r); err != nil {
				return err
			}
		}
		return nil
	})
}

func (c *CDPClient) dispatchRune(ctx context.Context, tabID string, r rune) error {
	if spec, ok := resolveRuneKeySpec(r); ok {
		return c.dispatchKeyPress(ctx, tabID, spec, "")
	}
	if _, err := c.sendTabCDP(ctx, tabID, "Input.insertText", map[string]any{
		cdpParamText: string(r),
	}); err != nil {
		return oops.In(errDomain).Wrapf(err, "Input.insertText")
	}
	return nil
}

func (c *CDPClient) dispatchKeyPress(ctx context.Context, tabID string, spec keySpec, label string) error {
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
		if _, err := c.sendTabCDP(ctx, tabID, "Input.dispatchKeyEvent", params); err != nil {
			if label != "" {
				return oops.In(errDomain).Wrapf(err, "%s %s", label, typ)
			}
			return oops.In(errDomain).Wrapf(err, "Input.dispatchKeyEvent %s", typ)
		}
	}
	return nil
}

// PressKey dispatches foreground-locked native CDP keyDown/keyUp events to the currently focused element in tabID.
func (c *CDPClient) PressKey(ctx context.Context, tabID, key string, modifiers []string, repeat int) error {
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
	return c.withForeground(ctx, tabID, func(fgCtx context.Context) error {
		for range repeat {
			if err := c.dispatchKeyPress(fgCtx, tabID, spec, ""); err != nil {
				return err
			}
		}
		c.waitSettleBestEffort(fgCtx)
		return nil
	})
}

// ClearFocusedInput selects all text in the currently focused element and deletes it via foreground-locked CDP key events.
func (c *CDPClient) ClearFocusedInput(ctx context.Context, tabID string) error {
	keys := []struct {
		label string
		spec  keySpec
	}{
		{label: "selectAll", spec: keySpec{key: "a", code: "KeyA", vk: 65, modifiers: 2}},
		{label: "backspace", spec: namedKeySpecs["backspace"]},
	}
	return c.withForeground(ctx, tabID, func(fgCtx context.Context) error {
		for _, k := range keys {
			if err := c.dispatchKeyPress(fgCtx, tabID, k.spec, k.label); err != nil {
				return err
			}
		}
		return nil
	})
}

// CaptureScreenshot captures a foreground-locked screenshot in format (png, jpeg, webp) returning base64 bytes.
func (c *CDPClient) CaptureScreenshot(ctx context.Context, tabID, format string) (string, error) {
	if format == "" {
		format = "png"
	}
	var data string
	err := c.withForeground(ctx, tabID, func(fgCtx context.Context) error {
		resBytes, err := c.sendTabCDP(fgCtx, tabID, "Page.captureScreenshot", map[string]any{
			"format": format,
		})
		if err != nil {
			return err
		}

		var res struct {
			Data string `json:"data"`
		}
		if err := json.Unmarshal(resBytes, &res); err != nil {
			return oops.In(errDomain).Wrapf(err, "unmarshal screenshot result")
		}
		data = res.Data
		return nil
	})
	return data, err
}

// GetViewportMetrics retrieves CSS viewport dimensions matching Page.captureScreenshot
// coverage (including classic scrollbar gutters) without mutating the DOM. It calls
// Page.getLayoutMetrics for validation and zero-JS fallback, then prefers read-only
// window.innerWidth/window.innerHeight evaluated inside an isolated world.
func (c *CDPClient) GetViewportMetrics(ctx context.Context, tabID string) (ViewportMetrics, error) {
	raw, err := c.sendTabCDP(ctx, tabID, "Page.getLayoutMetrics", nil)
	if err != nil {
		if errors.Is(err, ErrTabNotFound) {
			return ViewportMetrics{}, err
		}
		return ViewportMetrics{}, oops.In(errDomain).With("tab_id", tabID).Wrapf(err, "Page.getLayoutMetrics")
	}

	type viewportSize struct {
		ClientWidth  float64 `json:"clientWidth"`
		ClientHeight float64 `json:"clientHeight"`
	}
	var metrics struct {
		CSSVisualViewport viewportSize `json:"cssVisualViewport"`
		VisualViewport    viewportSize `json:"visualViewport"`
		CSSLayoutViewport viewportSize `json:"cssLayoutViewport"`
		LayoutViewport    viewportSize `json:"layoutViewport"`
	}
	if err := json.Unmarshal(raw, &metrics); err != nil {
		return ViewportMetrics{}, oops.In(errDomain).With("tab_id", tabID).Wrapf(err, "unmarshal Page.getLayoutMetrics")
	}

	// Page.getLayoutMetrics excludes classic scrollbars, whereas Page.captureScreenshot
	// includes them. Prefer isolated-world innerWidth/innerHeight when available.
	if jsRaw, evalErr := c.EvaluateJS(ctx, tabID, `({width: window.innerWidth, height: window.innerHeight})`, false, true); evalErr == nil {
		var innerVP struct {
			Width  float64 `json:"width"`
			Height float64 `json:"height"`
		}
		if json.Unmarshal(jsRaw, &innerVP) == nil {
			w := int(math.Round(innerVP.Width))
			h := int(math.Round(innerVP.Height))
			if w > 0 && h > 0 {
				return ViewportMetrics{Width: w, Height: h}, nil
			}
		}
	}

	candidates := []viewportSize{
		metrics.CSSVisualViewport,
		metrics.VisualViewport,
		metrics.CSSLayoutViewport,
		metrics.LayoutViewport,
	}
	for _, vp := range candidates {
		w := int(math.Round(vp.ClientWidth))
		h := int(math.Round(vp.ClientHeight))
		if w > 0 && h > 0 {
			return ViewportMetrics{Width: w, Height: h}, nil
		}
	}
	return ViewportMetrics{}, oops.In(errDomain).With("tab_id", tabID).New("viewport metrics missing positive dimensions")
}

// Close stops all per-tab idle timers, best-effort closes managed targets, and closes the browser WebSocket cleanly.
func (c *CDPClient) Close() error {
	return c.CloseContext(context.Background())
}

// CloseContext stops all per-tab idle timers, best-effort closes managed targets using ctx, and closes the browser WebSocket cleanly.
func (c *CDPClient) CloseContext(ctx context.Context) error {
	c.stateMu.Lock()
	c.closed = true
	conn := c.activeConn
	c.activeConn = nil
	tabIDs := make([]string, 0, len(c.tabs))
	for id := range c.tabs {
		tabIDs = append(tabIDs, id)
	}
	c.clearAllTabsLocked()
	c.stateMu.Unlock()

	if conn != nil {
		if len(tabIDs) > 0 {
			closeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
			for _, id := range tabIDs {
				if _, err := c.sendCDPDirect(closeCtx, conn, "Target.closeTarget", map[string]any{
					cdpParamTargetID: id,
				}, ""); err != nil {
					_ = err
				}
			}
			cancel()
		}
		return conn.Close()
	}
	return nil
}
