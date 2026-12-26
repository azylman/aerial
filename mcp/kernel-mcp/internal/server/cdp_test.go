package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/mcp/kernel-mcp/internal/config"
)

var testUpgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
}

type fakeCDPFault struct {
	code int
	msg  string
}

type fakeCDPEval struct {
	match     string
	err       string
	exception string
	value     any
}

type fakeNavEntry struct {
	ID  int    `json:"id"`
	URL string `json:"url"`
}

type fakeNavHistory struct {
	CurrentIndex int            `json:"currentIndex"`
	Entries      []fakeNavEntry `json:"entries"`
}

type fakeCDPOptions struct {
	emptyHost      bool
	failVersion    bool
	corruptVersion bool
	missingWSURL   bool
	openTabOnClick *cdpTargetInfo
	navHistory     *fakeNavHistory
	withholdMethod string
	faults         map[string]fakeCDPFault
	evals          []fakeCDPEval
	screenshotData string
	layoutMetrics  any
	staleContextID int
	maxTabs        int
	tabIdleTimeout time.Duration
	minNavInterval time.Duration
	settleDelay    time.Duration
}

func fakeCDPFailOn(key string) fakeCDPOptions {
	return fakeCDPOptions{faults: map[string]fakeCDPFault{key: {-32000, key + " failed"}}}
}

var fakeCDPPageEvals = []fakeCDPEval{
	{match: "throw new Error", exception: "Uncaught Error: boom"},
	{match: "cloneNode(true)", value: map[string]any{
		"title": "Store", "url": "https://www.example.com", "text": "Product details with card 4111-2222-3333-4444 here",
	}},
	{match: `"#missing"`, value: map[string]any{"found": false}},
	{match: `a.name.startsWith("data-")`, value: map[string]any{
		"title": "Checkout", "url": "https://example.com/checkout",
		"elements": []map[string]any{
			{
				"index": 0, "tag": "button", "text": "Pay 4111-2222-3333-4444", "role": "button",
				"ariaLabel": "Pay now", "name": "", "href": "", "src": "",
				"attrs":   map[string]any{"id": "pay-btn", "data-testid": "pay"},
				"hasRect": true, "x": 300, "y": 400, "width": 120, "height": 40,
			},
		},
	}},
	{match: "getBoundingClientRect", value: map[string]any{
		"found": true, "tag": "button", "text": "Add to Cart", "hasRect": true, "x": 120, "y": 340,
	}},
}

type fakeCDPServer struct {
	*httptest.Server

	opts              fakeCDPOptions
	wsMu              sync.Mutex
	activeWS          *websocket.Conn
	nextTargetSeq     int
	nextSessionSeq    int
	nextContextID     int
	lastEvalContextID int
	lastMouseEvent    fakeCDPParams
	mouseEvents       []fakeCDPParams
	keyEvents         []fakeCDPParams
	insertTexts       []string
	evalExprs         []string
	mousePressedCh    chan struct{}
	keyDownCh         chan struct{}
	activatedTargets  []string
	closedTargets     []string
	closedTargetCh    chan string
	targets           map[string]cdpTargetInfo
	sessions          map[string]string // sessionId -> targetId
	createBackground  []bool
}

func (s *fakeCDPServer) getLastMouseEvent() fakeCDPParams {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	return s.lastMouseEvent
}

func (s *fakeCDPServer) getMouseEvents() []fakeCDPParams {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	return slices.Clone(s.mouseEvents)
}

func (s *fakeCDPServer) getKeyEvents() []fakeCDPParams {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	return slices.Clone(s.keyEvents)
}

func (s *fakeCDPServer) getInsertTexts() []string {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	return slices.Clone(s.insertTexts)
}

func (s *fakeCDPServer) getEvalExprs() []string {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	return slices.Clone(s.evalExprs)
}

func (s *fakeCDPServer) resetInputEvents() {
	s.wsMu.Lock()
	s.mouseEvents = nil
	s.keyEvents = nil
	s.insertTexts = nil
	s.evalExprs = nil
	s.wsMu.Unlock()
}

func (s *fakeCDPServer) getActivatedTargets() []string {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	return slices.Clone(s.activatedTargets)
}

func (s *fakeCDPServer) getClosedTargets() []string {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	return slices.Clone(s.closedTargets)
}

func (s *fakeCDPServer) getCreateBackground() []bool {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	return slices.Clone(s.createBackground)
}

func (s *fakeCDPServer) getLastEvalContextID() int {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	return s.lastEvalContextID
}

func (s *fakeCDPServer) pushEvent(method string, params map[string]any) {
	s.wsMu.Lock()
	ws := s.activeWS
	s.wsMu.Unlock()
	if ws != nil {
		s.write(ws, map[string]any{"method": method, "params": params})
	}
}

func (s *fakeCDPServer) removeTarget(targetID string) {
	s.wsMu.Lock()
	delete(s.targets, targetID)
	s.wsMu.Unlock()
}

func (s *fakeCDPServer) addTarget(t cdpTargetInfo) {
	s.wsMu.Lock()
	s.targets[t.TargetID] = t
	s.wsMu.Unlock()
}

func (s *fakeCDPServer) handleVersion(w http.ResponseWriter, r *http.Request) {
	switch {
	case s.opts.failVersion:
		http.Error(w, "server error", http.StatusInternalServerError)
		return
	case s.opts.corruptVersion:
		_, _ = w.Write([]byte("not valid json"))
		return
	case s.opts.missingWSURL:
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"Browser":"Chrome/130"}`))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{
		"Browser":              "Chrome/130",
		"webSocketDebuggerUrl": "ws://" + r.Host + "/devtools/browser/test-browser",
	})
}

type fakeCDPReq struct {
	ID        int64           `json:"id"`
	Method    string          `json:"method"`
	SessionID string          `json:"sessionId"`
	Params    json.RawMessage `json:"params"`
}

type fakeCDPKeyParams struct {
	Key                   string `json:"key"`
	Code                  string `json:"code"`
	Text                  string `json:"text"`
	WindowsVirtualKeyCode int    `json:"windowsVirtualKeyCode"`
	Modifiers             int    `json:"modifiers"`
}

type fakeCDPParams struct {
	fakeCDPKeyParams

	TargetID   string `json:"targetId"`
	URL        string `json:"url"`
	Background bool   `json:"background"`
	Type       string `json:"type"`
	Expression string `json:"expression"`
	Format     string `json:"format"`
	ContextID  int    `json:"contextId"`
	EntryID    int    `json:"entryId"`
	X          int    `json:"x"`
	Y          int    `json:"y"`
	DeltaX     int    `json:"deltaX"`
	DeltaY     int    `json:"deltaY"`
}

func (s *fakeCDPServer) write(ws *websocket.Conn, msg any) {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	if err := ws.WriteJSON(msg); err != nil {
		return
	}
}

func (s *fakeCDPServer) lookupFault(method, typ string) (fakeCDPFault, bool) {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	if fault, ok := s.opts.faults[method+"/"+typ]; ok {
		return fault, true
	}
	fault, ok := s.opts.faults[method]
	return fault, ok
}

func (s *fakeCDPServer) replyTarget(req fakeCDPReq, p fakeCDPParams) (any, bool) {
	switch req.Method {
	case "Target.createTarget":
		s.wsMu.Lock()
		s.nextTargetSeq++
		tid := "tab-" + strconv.Itoa(s.nextTargetSeq)
		s.createBackground = append(s.createBackground, p.Background)
		s.targets[tid] = cdpTargetInfo{
			TargetID: tid,
			Type:     targetTypePage,
			Title:    "Title " + tid,
			URL:      p.URL,
		}
		s.wsMu.Unlock()
		return map[string]any{"id": req.ID, "result": map[string]any{"targetId": tid}}, true

	case "Target.attachToTarget":
		s.wsMu.Lock()
		s.nextSessionSeq++
		sid := "sess-" + strconv.Itoa(s.nextSessionSeq)
		s.sessions[sid] = p.TargetID
		s.wsMu.Unlock()
		return map[string]any{"id": req.ID, "result": map[string]any{"sessionId": sid}}, true

	case "Target.closeTarget":
		s.wsMu.Lock()
		delete(s.targets, p.TargetID)
		s.closedTargets = append(s.closedTargets, p.TargetID)
		s.wsMu.Unlock()
		select {
		case s.closedTargetCh <- p.TargetID:
		default:
		}
		return map[string]any{"id": req.ID, "result": map[string]any{"success": true}}, true

	case "Target.activateTarget":
		s.wsMu.Lock()
		s.activatedTargets = append(s.activatedTargets, p.TargetID)
		s.wsMu.Unlock()
		return map[string]any{"id": req.ID, "result": map[string]any{}}, true

	case "Target.getTargets":
		s.wsMu.Lock()
		list := make([]cdpTargetInfo, 0, len(s.targets))
		for _, t := range s.targets {
			list = append(list, t)
		}
		s.wsMu.Unlock()
		return map[string]any{"id": req.ID, "result": map[string]any{"targetInfos": list}}, true
	}
	return nil, false
}

func (s *fakeCDPServer) replyPage(req fakeCDPReq, p fakeCDPParams) (any, bool) {
	switch req.Method {
	case "Page.captureScreenshot":
		return s.screenshotReply(req.ID, p.Format), true
	case "Page.getLayoutMetrics":
		return s.layoutMetricsReply(req.ID), true
	case "Page.getNavigationHistory":
		return s.navHistoryReply(req.ID), true
	}
	return nil, false
}

func (s *fakeCDPServer) reply(req fakeCDPReq) any {
	var p fakeCDPParams
	if len(req.Params) > 0 {
		if err := json.Unmarshal(req.Params, &p); err != nil {
			return nil
		}
	}
	if req.Method == s.opts.withholdMethod {
		return nil
	}
	if fault, ok := s.lookupFault(req.Method, p.Type); ok {
		return map[string]any{"id": req.ID, "error": map[string]any{"code": fault.code, "message": fault.msg}}
	}
	if resp, handled := s.replyTarget(req, p); handled {
		return resp
	}
	if resp, handled := s.replyPage(req, p); handled {
		return resp
	}

	switch req.Method {
	case "Page.getFrameTree":
		return map[string]any{"id": req.ID, "result": map[string]any{
			"frameTree": map[string]any{"frame": map[string]any{"id": "main-frame-1"}},
		}}

	case "Page.createIsolatedWorld":
		s.wsMu.Lock()
		if s.nextContextID == 0 {
			s.nextContextID = 42
		} else {
			s.nextContextID++
		}
		ctxID := s.nextContextID
		s.wsMu.Unlock()
		return map[string]any{"id": req.ID, "result": map[string]any{"executionContextId": ctxID}}

	case "Runtime.evaluate":
		s.wsMu.Lock()
		s.lastEvalContextID = p.ContextID
		s.evalExprs = append(s.evalExprs, p.Expression)
		s.wsMu.Unlock()
		if s.opts.staleContextID > 0 && p.ContextID == s.opts.staleContextID {
			return map[string]any{"id": req.ID, "error": map[string]any{"code": -32000, "message": "Cannot find context with specified id"}}
		}
		return s.evalReply(req.ID, p.Expression)

	case "Input.dispatchMouseEvent":
		s.handleFakeMouseEvent(req.SessionID, p)

	case "Input.dispatchKeyEvent":
		s.wsMu.Lock()
		s.keyEvents = append(s.keyEvents, p)
		s.wsMu.Unlock()
		if p.Type == "keyDown" {
			select {
			case s.keyDownCh <- struct{}{}:
			default:
			}
		}

	case "Input.insertText":
		s.wsMu.Lock()
		s.insertTexts = append(s.insertTexts, p.Text)
		s.wsMu.Unlock()
	}
	return map[string]any{"id": req.ID, "result": map[string]any{}}
}

func (s *fakeCDPServer) screenshotReply(id int64, format string) any {
	if format == "fail-unmarshal" {
		return json.RawMessage(`{"id":` + strconv.FormatInt(id, 10) + `,"result":"not-a-json-object"}`)
	}
	data := "dGVzdC1zY3JlZW5zaG90"
	if s.opts.screenshotData != "" {
		data = s.opts.screenshotData
	}
	return map[string]any{"id": id, "result": map[string]any{"data": data}}
}

func (s *fakeCDPServer) navHistoryReply(id int64) any {
	hist := s.opts.navHistory
	if hist == nil {
		hist = &fakeNavHistory{
			CurrentIndex: 1,
			Entries: []fakeNavEntry{
				{ID: 1, URL: "https://example.com/prev"},
				{ID: 2, URL: "https://example.com/current"},
			},
		}
	}
	return map[string]any{"id": id, "result": hist}
}

func (s *fakeCDPServer) handleFakeMouseEvent(sessionID string, p fakeCDPParams) {
	s.wsMu.Lock()
	s.lastMouseEvent = p
	s.mouseEvents = append(s.mouseEvents, p)
	if p.Type == "mouseReleased" && s.opts.openTabOnClick != nil {
		popup := *s.opts.openTabOnClick
		if popup.OpenerID == "" {
			popup.OpenerID = s.sessions[sessionID]
		}
		s.targets[popup.TargetID] = popup
	}
	s.wsMu.Unlock()
	if p.Type == "mousePressed" {
		select {
		case s.mousePressedCh <- struct{}{}:
		default:
		}
	}
}

func (s *fakeCDPServer) evalReply(id int64, expr string) any {
	for _, ev := range slices.Concat(s.opts.evals, fakeCDPPageEvals) {
		if !strings.Contains(expr, ev.match) {
			continue
		}
		switch {
		case ev.err != "":
			return map[string]any{"id": id, "error": map[string]any{"code": -32000, "message": ev.err}}
		case ev.exception != "":
			return map[string]any{"id": id, "result": map[string]any{
				"result":           map[string]any{"type": "undefined"},
				"exceptionDetails": map[string]any{"text": ev.exception, "exception": map[string]any{"description": ev.exception}},
			}}
		}
		return map[string]any{"id": id, "result": map[string]any{"result": map[string]any{"type": "object", "value": ev.value}}}
	}
	return map[string]any{"id": id, "result": map[string]any{"result": map[string]any{"type": "string", "value": "eval-success"}}}
}

func (s *fakeCDPServer) serveWS(ws *websocket.Conn) {
	s.wsMu.Lock()
	s.activeWS = ws
	s.wsMu.Unlock()
	defer func() {
		_ = ws.Close()
	}()
	for {
		_, data, err := ws.ReadMessage()
		if err != nil {
			return
		}
		var req fakeCDPReq
		if err := json.Unmarshal(data, &req); err != nil {
			continue
		}
		if msg := s.reply(req); msg != nil {
			s.write(ws, msg)
		}
	}
}

func startFakeCDPServer(t *testing.T, opts fakeCDPOptions) (*fakeCDPServer, *config.Config) {
	t.Helper()
	fake := &fakeCDPServer{
		opts:           opts,
		mousePressedCh: make(chan struct{}, 16),
		keyDownCh:      make(chan struct{}, 16),
		closedTargetCh: make(chan string, 16),
		targets:        make(map[string]cdpTargetInfo),
		sessions:       make(map[string]string),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/json/version", fake.handleVersion)
	mux.HandleFunc("/devtools/browser/", func(w http.ResponseWriter, r *http.Request) {
		ws, err := testUpgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		fake.serveWS(ws)
	})
	fake.Server = httptest.NewServer(mux)
	t.Cleanup(fake.Close)

	u, err := url.Parse(fake.URL)
	require.NoError(t, err)
	host := u.Hostname()
	if opts.emptyHost {
		host = ""
	}
	maxTabs := opts.maxTabs
	if maxTabs == 0 {
		maxTabs = 8
	}
	cfg := &config.Config{
		Port:           "0",
		CDPHost:        host,
		CDPPort:        u.Port(),
		SettleDelay:    opts.settleDelay,
		MinNavInterval: opts.minNavInterval,
		MaxTabs:        maxTabs,
		TabIdleTimeout: opts.tabIdleTimeout,
	}
	return fake, cfg
}

func checkCDPErr(t *testing.T, label string, err error, wantErr string) {
	t.Helper()
	if wantErr == "" {
		require.NoError(t, err, label)
		return
	}
	require.ErrorContains(t, err, wantErr, label)
}

func TestCDPClient_EnsureConnectionTable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		opts    fakeCDPOptions
		wantErr string
	}{
		{"success", fakeCDPOptions{}, ""},
		{"empty cdp host", fakeCDPOptions{emptyHost: true}, "cdp host is not configured"},
		{"version 500 error", fakeCDPOptions{failVersion: true}, "cdp version query returned status 500"},
		{"corrupt version json", fakeCDPOptions{corruptVersion: true}, "parse cdp version response"},
		{"missing ws url", fakeCDPOptions{missingWSURL: true}, "missing webSocketDebuggerUrl"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, cfg := startFakeCDPServer(t, tc.opts)
			client := NewCDPClient(cfg)
			t.Cleanup(func() { _ = client.Close() })
			checkCDPErr(t, "EnsureConnection", client.EnsureConnection(t.Context()), tc.wantErr)
		})
	}
}

func TestCDPClient_TabLifecycle(t *testing.T) {
	t.Parallel()
	fake, cfg := startFakeCDPServer(t, fakeCDPOptions{maxTabs: 2})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })

	t1, err := client.OpenTab(t.Context(), "https://example.com/1")
	require.NoError(t, err)
	require.Equal(t, "tab-1", t1.TabID)
	require.Equal(t, "https://example.com/1", t1.URL)
	require.Equal(t, []bool{true}, fake.getCreateBackground())
	require.Empty(t, fake.getActivatedTargets(), "OpenTab must not activate target")

	t2, err := client.OpenTab(t.Context(), "")
	require.NoError(t, err)
	require.Equal(t, "tab-2", t2.TabID)
	require.Equal(t, "about:blank", t2.URL)

	// Cap enforced at MaxTabs=2
	_, err = client.OpenTab(t.Context(), "https://example.com/3")
	require.ErrorContains(t, err, "maximum open tabs (2) reached")

	// ListTabs returns both managed tabs
	tabs, err := client.ListTabs(t.Context())
	require.NoError(t, err)
	require.Len(t, tabs, 2)

	// FocusTab activates target
	focused, err := client.FocusTab(t.Context(), t1.TabID)
	require.NoError(t, err)
	require.Equal(t, t1.TabID, focused.TabID)
	require.Equal(t, []string{t1.TabID}, fake.getActivatedTargets())

	// CloseTab removes tab and frees slot
	require.NoError(t, client.CloseTab(t.Context(), t1.TabID))
	require.Contains(t, fake.getClosedTargets(), t1.TabID)

	// Operations on closed tab return ErrTabNotFound
	require.ErrorIs(t, client.Navigate(t.Context(), t1.TabID, "https://example.com"), ErrTabNotFound)
	require.ErrorIs(t, client.CloseTab(t.Context(), t1.TabID), ErrTabNotFound)
	_, err = client.FocusTab(t.Context(), t1.TabID)
	require.ErrorIs(t, err, ErrTabNotFound)

	// Opening a 3rd tab now succeeds
	t3, err := client.OpenTab(t.Context(), "https://example.com/3")
	require.NoError(t, err)
	require.Equal(t, "tab-3", t3.TabID)
}

func TestCDPClient_BackgroundReadsVsForegroundInput(t *testing.T) {
	t.Parallel()
	fake, cfg := startFakeCDPServer(t, fakeCDPOptions{})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })

	tab, err := client.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)

	// Background-safe operations must NOT activate the target
	require.NoError(t, client.Navigate(t.Context(), tab.TabID, "https://example.com/2"))
	_, err = client.GoBack(t.Context(), tab.TabID)
	require.NoError(t, err)
	_, err = client.EvaluateJS(t.Context(), tab.TabID, "1+1", true, true)
	require.NoError(t, err)
	require.Empty(t, fake.getActivatedTargets(), "reads/navigations must not activate target")

	// Foreground-locked operations MUST activate the target
	require.NoError(t, client.DispatchTrustedClick(t.Context(), tab.TabID, 10, 20))
	require.NoError(t, client.Scroll(t.Context(), tab.TabID, 10, 20, 0, 100))
	require.NoError(t, client.InsertText(t.Context(), tab.TabID, "hi"))
	require.NoError(t, client.TypeText(t.Context(), tab.TabID, "ok"))
	require.NoError(t, client.PressKey(t.Context(), tab.TabID, "Enter", nil, 1))
	require.NoError(t, client.ClearFocusedInput(t.Context(), tab.TabID))
	_, err = client.CaptureScreenshot(t.Context(), tab.TabID, "png")
	require.NoError(t, err)

	require.Len(t, fake.getActivatedTargets(), 7)
}

func TestCDPClient_TabDetachedAndDestroyedKeepBrowserWS(t *testing.T) {
	t.Parallel()
	fake, cfg := startFakeCDPServer(t, fakeCDPOptions{})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })

	t1, err := client.OpenTab(t.Context(), "https://example.com/1")
	require.NoError(t, err)
	t2, err := client.OpenTab(t.Context(), "https://example.com/2")
	require.NoError(t, err)

	// Detach t1's session -> only t1 evicted, t2 stays usable over same WS
	client.stateMu.Lock()
	t1Sess := client.tabs[t1.TabID].sessionID
	client.stateMu.Unlock()
	fake.pushEvent("Target.detachedFromTarget", map[string]any{"sessionId": t1Sess})

	require.Eventually(t, func() bool {
		_, evalErr := client.EvaluateJS(t.Context(), t1.TabID, "1", true, true)
		return evalErr != nil
	}, 2*time.Second, 10*time.Millisecond)

	// t2 still works
	_, err = client.EvaluateJS(t.Context(), t2.TabID, "1", true, true)
	require.NoError(t, err)

	// Destroy t2 -> t2 evicted
	fake.pushEvent("Target.targetDestroyed", map[string]any{"targetId": t2.TabID})
	require.Eventually(t, func() bool {
		_, evalErr := client.EvaluateJS(t.Context(), t2.TabID, "1", true, true)
		return evalErr != nil
	}, 2*time.Second, 10*time.Millisecond)
}

func TestCDPClient_IdleTabReaper(t *testing.T) {
	t.Parallel()
	fake, cfg := startFakeCDPServer(t, fakeCDPOptions{tabIdleTimeout: 30 * time.Millisecond})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })

	tab, err := client.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)

	select {
	case closedID := <-fake.closedTargetCh:
		require.Equal(t, tab.TabID, closedID)
	case <-time.After(2 * time.Second):
		require.Fail(t, "timed out waiting for idle tab reaper")
	}

	_, err = client.EvaluateJS(t.Context(), tab.TabID, "1", true, true)
	require.ErrorIs(t, err, ErrTabNotFound)
}

func TestCDPClient_ConcurrentMultiTabUnderRace(t *testing.T) {
	t.Parallel()
	_, cfg := startFakeCDPServer(t, fakeCDPOptions{maxTabs: 8})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })

	var wg sync.WaitGroup
	errs := make(chan error, 4)
	for i := range 4 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			tab, err := client.OpenTab(t.Context(), "https://example.com/"+strconv.Itoa(idx))
			if err != nil {
				errs <- err
				return
			}
			if err := client.Navigate(t.Context(), tab.TabID, "https://example.com/page/"+strconv.Itoa(idx)); err != nil {
				errs <- err
				return
			}
			if _, err := client.EvaluateJS(t.Context(), tab.TabID, "1+1", true, true); err != nil {
				errs <- err
				return
			}
			if err := client.DispatchTrustedClick(t.Context(), tab.TabID, 50+idx, 60+idx); err != nil {
				errs <- err
				return
			}
			if err := client.CloseTab(t.Context(), tab.TabID); err != nil {
				errs <- err
				return
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		assert.NoError(t, err)
	}
}

func TestCDPClient_FindAndAttachPopupOpenerScoping(t *testing.T) {
	t.Parallel()
	fake, cfg := startFakeCDPServer(t, fakeCDPOptions{maxTabs: 4})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })

	t1, err := client.OpenTab(t.Context(), "https://example.com/1")
	require.NoError(t, err)
	t2, err := client.OpenTab(t.Context(), "https://example.com/2")
	require.NoError(t, err)

	before := client.SnapshotPageTargetIDs(t.Context())
	// Add a popup opened by t2 first and verify t1 does not match it.
	fake.addTarget(cdpTargetInfo{TargetID: "popup-from-t2", Type: targetTypePage, URL: "https://example.com/p2", OpenerID: t2.TabID})
	_, ok, err := client.FindAndAttachPopup(t.Context(), t1.TabID, before)
	require.NoError(t, err)
	require.False(t, ok, "popup opened by t2 must not match t1")

	// Add a popup opened by t1 and verify it is matched and attached.
	fake.addTarget(cdpTargetInfo{TargetID: "popup-from-t1", Type: targetTypePage, URL: "https://example.com/p1", Title: "P1", OpenerID: t1.TabID})
	popup, ok, err := client.FindAndAttachPopup(t.Context(), t1.TabID, before)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, "popup-from-t1", popup.TabID)
	require.Equal(t, "https://example.com/p1", popup.URL)
}

func TestCDPClient_EvaluateJSStaleContextRetry(t *testing.T) {
	t.Parallel()
	fake, cfg := startFakeCDPServer(t, fakeCDPOptions{staleContextID: 42})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })

	tab, err := client.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)

	raw, err := client.EvaluateJS(t.Context(), tab.TabID, "1+1", true, true)
	require.NoError(t, err)
	require.Equal(t, `"eval-success"`, string(raw))
	require.Equal(t, 43, fake.getLastEvalContextID())
}

func TestCDPClient_ResolveKeySpecTable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		key       string
		modifiers []string
		wantKey   string
		wantCode  string
		wantVK    int
		wantMods  int
		wantErr   string
	}{
		{"blank key", " ", nil, "", "", 0, 0, "key is required"},
		{"unknown modifier", "a", []string{"Super"}, "", "", 0, 0, "unknown modifier"},
		{"unsupported key", "F5", nil, "", "", 0, 0, "unsupported key"},
		{"named enter", "Enter", nil, "Enter", "Enter", 13, 0, ""},
		{"lowercase with shift", "a", []string{"Shift"}, "A", "KeyA", 65, 8, ""},
		{"uppercase", "Z", nil, "Z", "KeyZ", 90, 8, ""},
		{"uppercase with ctrl skips implicit shift", "Z", []string{"Ctrl"}, "Z", "KeyZ", 90, 2, ""},
		{"digit", "7", nil, "7", "Digit7", 55, 0, ""},
		{"shifted symbol bang", "!", nil, "!", "Digit1", 49, 8, ""},
		{"unshifted symbol minus", "-", nil, "-", "Minus", 189, 0, ""},
		{"ctrl+alt+meta", "k", []string{"Ctrl", "Alt", "Cmd"}, "k", "KeyK", 75, 7, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			spec, err := resolveKeySpec(tc.key, tc.modifiers)
			checkCDPErr(t, tc.name, err, tc.wantErr)
			if tc.wantErr == "" {
				require.Equal(t, tc.wantKey, spec.key)
				require.Equal(t, tc.wantCode, spec.code)
				require.Equal(t, tc.wantVK, spec.vk)
				require.Equal(t, tc.wantMods, spec.modifiers)
			}
		})
	}
}

func TestCDPClient_ResolveRuneKeySpec(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		r        rune
		wantOK   bool
		wantCode string
		wantVK   int
		wantMods int
		wantText string
	}{
		{"space", ' ', true, "Space", 32, 0, " "},
		{"lowercase", 'q', true, "KeyQ", 81, 0, "q"},
		{"uppercase", 'Q', true, "KeyQ", 81, 8, "Q"},
		{"shifted symbol", '@', true, "Digit2", 50, 8, "@"},
		{"newline falls back", '\n', false, "", 0, 0, ""},
		{"non-ascii falls back", 'é', false, "", 0, 0, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			spec, ok := resolveRuneKeySpec(tc.r)
			require.Equal(t, tc.wantOK, ok)
			if ok {
				require.Equal(t, tc.wantCode, spec.code)
				require.Equal(t, tc.wantVK, spec.vk)
				require.Equal(t, tc.wantMods, spec.modifiers)
				require.Equal(t, tc.wantText, spec.text)
			}
		})
	}
}

func TestCDPClient_ClickTrajectoryAndPointerPersistence(t *testing.T) {
	t.Parallel()
	fake, cfg := startFakeCDPServer(t, fakeCDPOptions{})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })

	tab, err := client.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)

	// First click initializes pointer position from viewport interior and moves in 5-10 steps.
	require.NoError(t, client.DispatchTrustedClick(t.Context(), tab.TabID, 320, 240))
	evs := fake.getMouseEvents()
	require.GreaterOrEqual(t, len(evs), mouseMoveStepsMin+2)
	require.LessOrEqual(t, len(evs), mouseMoveStepsMax+2)
	for i := range len(evs) - 2 {
		assert.Equal(t, "mouseMoved", evs[i].Type)
	}
	lastMove := evs[len(evs)-3]
	assert.Equal(t, 320, lastMove.X)
	assert.Equal(t, 240, lastMove.Y)
	assert.Equal(t, "mousePressed", evs[len(evs)-2].Type)
	assert.Equal(t, "mouseReleased", evs[len(evs)-1].Type)

	px, py, hasPos := client.getTabMousePos(tab.TabID)
	require.True(t, hasPos)
	require.Equal(t, 320, px)
	require.Equal(t, 240, py)

	// Second click starts from persisted (320, 240) and moves toward (720, 480).
	fake.resetInputEvents()
	require.NoError(t, client.DispatchTrustedClick(t.Context(), tab.TabID, 720, 480))
	evs2 := fake.getMouseEvents()
	require.GreaterOrEqual(t, len(evs2), mouseMoveStepsMin+2)
	require.LessOrEqual(t, len(evs2), mouseMoveStepsMax+2)
	firstMove := evs2[0]
	assert.Equal(t, "mouseMoved", firstMove.Type)
	assert.GreaterOrEqual(t, firstMove.X, 280)
	assert.LessOrEqual(t, firstMove.X, 720)
	assert.Equal(t, 720, evs2[len(evs2)-3].X)
	assert.Equal(t, 480, evs2[len(evs2)-3].Y)

	px, py, hasPos = client.getTabMousePos(tab.TabID)
	require.True(t, hasPos)
	require.Equal(t, 720, px)
	require.Equal(t, 480, py)

	// Degenerate zero-distance trajectory lands cleanly on target.
	pts := buildPointerTrajectory(100, 100, 100, 100, 5, 0)
	require.Len(t, pts, 5)
	assert.Equal(t, mousePoint{x: 100, y: 100}, pts[4])
}

func TestCDPClient_ClickHoldCancellation(t *testing.T) {
	t.Parallel()
	fake, cfg := startFakeCDPServer(t, fakeCDPOptions{settleDelay: 5 * time.Millisecond})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })

	tab, err := client.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	errCh := make(chan error, 1)
	go func() {
		errCh <- client.DispatchTrustedClick(ctx, tab.TabID, 200, 300)
	}()

	select {
	case <-fake.mousePressedCh:
		cancel()
	case <-time.After(2 * time.Second):
		require.Fail(t, "timed out waiting for mousePressed")
	}

	require.ErrorIs(t, <-errCh, context.Canceled)
	for _, ev := range fake.getMouseEvents() {
		assert.NotEqual(t, "mouseReleased", ev.Type, "mouseReleased must not be dispatched after cancel during hold")
	}
}

func TestCDPClient_TypeTextASCIIAndUnicode(t *testing.T) {
	t.Parallel()
	fake, cfg := startFakeCDPServer(t, fakeCDPOptions{})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })

	tab, err := client.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)

	require.NoError(t, client.TypeText(t.Context(), tab.TabID, "Hi !é\n"))
	require.Len(t, fake.getActivatedTargets(), 1, "TypeText must acquire foreground lock once for full string")

	keys := fake.getKeyEvents()
	require.Len(t, keys, 8)
	assert.Equal(t, "keyDown", keys[0].Type)
	assert.Equal(t, "H", keys[0].Key)
	assert.Equal(t, "KeyH", keys[0].Code)
	assert.Equal(t, 72, keys[0].WindowsVirtualKeyCode)
	assert.Equal(t, 8, keys[0].Modifiers)
	assert.Equal(t, "keyUp", keys[1].Type)
	assert.Equal(t, "i", keys[2].Key)
	assert.Equal(t, "Space", keys[4].Code)
	assert.Equal(t, " ", keys[4].Text)
	assert.Equal(t, "Digit1", keys[6].Code)
	assert.Equal(t, 8, keys[6].Modifiers)
	assert.Equal(t, "!", keys[6].Text)

	assert.Equal(t, []string{"é", "\n"}, fake.getInsertTexts())
}

func TestCDPClient_TypeTextPacingAndCancellation(t *testing.T) {
	t.Parallel()
	fake, cfg := startFakeCDPServer(t, fakeCDPOptions{settleDelay: 5 * time.Millisecond})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })

	tab, err := client.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)

	start := time.Now()
	require.NoError(t, client.TypeText(t.Context(), tab.TabID, "ab"))
	require.GreaterOrEqual(t, time.Since(start), minKeystrokeDelay)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	errCh := make(chan error, 1)
	go func() {
		errCh <- client.TypeText(ctx, tab.TabID, "abcdef")
	}()
	// Drain stale keyDown notifications from "ab".
	for range 2 {
		<-fake.keyDownCh
	}
	select {
	case <-fake.keyDownCh:
		cancel()
	case <-time.After(2 * time.Second):
		require.Fail(t, "timed out waiting for keyDown")
	}
	require.ErrorIs(t, <-errCh, context.Canceled)
}

func TestCDPClient_TypeTextErrors(t *testing.T) {
	t.Parallel()
	_, cfg1 := startFakeCDPServer(t, fakeCDPFailOn("Input.dispatchKeyEvent"))
	c1 := NewCDPClient(cfg1)
	t.Cleanup(func() { _ = c1.Close() })
	t1, err := c1.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)
	require.ErrorContains(t, c1.TypeText(t.Context(), t1.TabID, "a"), "Input.dispatchKeyEvent")

	_, cfg2 := startFakeCDPServer(t, fakeCDPFailOn("Input.insertText"))
	c2 := NewCDPClient(cfg2)
	t.Cleanup(func() { _ = c2.Close() })
	t2, err := c2.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)
	require.ErrorContains(t, c2.TypeText(t.Context(), t2.TabID, "é"), "Input.insertText")

	// Unpaced waitHumanDelay still honors already-canceled context.
	canceledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, c2.waitHumanDelay(canceledCtx, minMouseMoveStep, mouseMoveStepMax), context.Canceled)
}

func TestCDPClient_OpenTabAttachFailureClosesTarget(t *testing.T) {
	t.Parallel()
	fake, cfg := startFakeCDPServer(t, fakeCDPFailOn("Target.attachToTarget"))
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })
	_, err := client.OpenTab(t.Context(), "https://example.com")
	require.ErrorContains(t, err, "Target.attachToTarget")
	require.Contains(t, fake.getClosedTargets(), "tab-1")
}

func TestCDPClient_ListTabsEvictsClosedTarget(t *testing.T) {
	t.Parallel()
	fake, cfg := startFakeCDPServer(t, fakeCDPOptions{})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })
	tab, err := client.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)
	fake.removeTarget(tab.TabID)
	tabs, err := client.ListTabs(t.Context())
	require.NoError(t, err)
	require.Empty(t, tabs)
}

func TestCDPClient_EvaluateJSExceptionAndMainWorldFallback(t *testing.T) {
	t.Parallel()
	_, cfg := startFakeCDPServer(t, fakeCDPFailOn("Page.createIsolatedWorld"))
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })
	tab, err := client.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)
	_, err = client.EvaluateJS(t.Context(), tab.TabID, "throw new Error('boom')", true, true)
	require.ErrorContains(t, err, "javascript evaluation error")
}

func TestCDPClient_NavigatePacingAndSettleDelay(t *testing.T) {
	t.Parallel()
	const minInterval = 40 * time.Millisecond
	_, cfg := startFakeCDPServer(t, fakeCDPOptions{minNavInterval: minInterval, settleDelay: 2 * time.Millisecond})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })
	tab, err := client.OpenTab(t.Context(), "about:blank")
	require.NoError(t, err)
	start := time.Now()
	require.NoError(t, client.Navigate(t.Context(), tab.TabID, "https://a.example.com/1"))
	require.NoError(t, client.Navigate(t.Context(), tab.TabID, "https://b.example.com/2"))
	require.GreaterOrEqual(t, time.Since(start), minInterval, "second navigation must respect minNavInterval pacing")
	// Same-host navigation also succeeds with settle delay.
	require.NoError(t, client.Navigate(t.Context(), tab.TabID, "https://b.example.com/3"))
}

func TestCDPClient_ScreenshotUnmarshalAndPressKeyLimit(t *testing.T) {
	t.Parallel()
	_, cfg := startFakeCDPServer(t, fakeCDPOptions{})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })
	tab, err := client.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)
	_, err = client.CaptureScreenshot(t.Context(), tab.TabID, "fail-unmarshal")
	require.ErrorContains(t, err, "unmarshal screenshot result")
	require.ErrorContains(t, client.PressKey(t.Context(), tab.TabID, "Enter", nil, 51), "repeat must be <= 50")
}

func TestCDPClient_FindPopupNilAndMaxTabsCap(t *testing.T) {
	t.Parallel()
	fake, cfg := startFakeCDPServer(t, fakeCDPOptions{maxTabs: 1})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })
	tab, err := client.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)
	_, ok, err := client.FindAndAttachPopup(t.Context(), tab.TabID, nil)
	require.NoError(t, err)
	require.False(t, ok)

	before := client.SnapshotPageTargetIDs(t.Context())
	fake.addTarget(cdpTargetInfo{TargetID: "popup-cap", Type: targetTypePage, URL: "https://example.com/p", OpenerID: tab.TabID})
	_, _, err = client.FindAndAttachPopup(t.Context(), tab.TabID, before)
	require.ErrorContains(t, err, "maximum open tabs (1) reached")
}

func TestCDPClient_ClickMousePressedAndReleasedErrors(t *testing.T) {
	t.Parallel()
	for _, typ := range []string{"mousePressed", "mouseReleased"} {
		_, cfg := startFakeCDPServer(t, fakeCDPFailOn("Input.dispatchMouseEvent/"+typ))
		client := NewCDPClient(cfg)
		t.Cleanup(func() { _ = client.Close() })
		tab, err := client.OpenTab(t.Context(), "https://example.com")
		require.NoError(t, err)
		require.ErrorContains(t, client.DispatchTrustedClick(t.Context(), tab.TabID, 10, 20), typ)
	}
}

func TestCDPClient_GoBackCloseTabFocusTabErrors(t *testing.T) {
	t.Parallel()
	_, cfg1 := startFakeCDPServer(t, fakeCDPFailOn("Page.getNavigationHistory"))
	c1 := NewCDPClient(cfg1)
	t.Cleanup(func() { _ = c1.Close() })
	tab1, err := c1.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)
	_, err = c1.GoBack(t.Context(), tab1.TabID)
	require.ErrorContains(t, err, "Page.getNavigationHistory")
	_, err = c1.GoBack(t.Context(), "missing")
	require.ErrorIs(t, err, ErrTabNotFound)

	_, cfg2 := startFakeCDPServer(t, fakeCDPFailOn("Page.navigateToHistoryEntry"))
	c2 := NewCDPClient(cfg2)
	t.Cleanup(func() { _ = c2.Close() })
	tab2, err := c2.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)
	_, err = c2.GoBack(t.Context(), tab2.TabID)
	require.ErrorContains(t, err, "Page.navigateToHistoryEntry")

	_, cfg3 := startFakeCDPServer(t, fakeCDPFailOn("Target.closeTarget"))
	c3 := NewCDPClient(cfg3)
	t.Cleanup(func() { _ = c3.Close() })
	tab3, err := c3.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)
	require.ErrorContains(t, c3.CloseTab(t.Context(), tab3.TabID), "Target.closeTarget")

	_, cfg4 := startFakeCDPServer(t, fakeCDPFailOn("Target.activateTarget"))
	c4 := NewCDPClient(cfg4)
	t.Cleanup(func() { _ = c4.Close() })
	tab4, err := c4.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)
	_, err = c4.FocusTab(t.Context(), tab4.TabID)
	require.ErrorContains(t, err, "Target.activateTarget")
}

func TestCDPClient_EvaluateJSDestroyedContextAndFrameTreeFallback(t *testing.T) {
	t.Parallel()
	fake1, cfg1 := startFakeCDPServer(t, fakeCDPOptions{
		evals: []fakeCDPEval{{match: "boom", err: "Execution context was destroyed"}},
	})
	c1 := NewCDPClient(cfg1)
	t.Cleanup(func() { _ = c1.Close() })
	tab1, err := c1.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)
	_, err = c1.EvaluateJS(t.Context(), tab1.TabID, "boom", true, true)
	require.ErrorContains(t, err, "Execution context was destroyed")
	// Destroyed context must have been cleared so the next evaluation creates a fresh isolated world (43, not 42).
	_, err = c1.EvaluateJS(t.Context(), tab1.TabID, "1+1", true, true)
	require.NoError(t, err)
	require.Equal(t, 43, fake1.getLastEvalContextID())

	_, cfg2 := startFakeCDPServer(t, fakeCDPFailOn("Page.getFrameTree"))
	c2 := NewCDPClient(cfg2)
	t.Cleanup(func() { _ = c2.Close() })
	tab2, err := c2.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)
	raw, err := c2.EvaluateJS(t.Context(), tab2.TabID, "1+1", true, true)
	require.NoError(t, err)
	require.Equal(t, `"eval-success"`, string(raw))
}

func TestCDPClient_ContextCanceledDuringWaitSettleAndSendCDP(t *testing.T) {
	t.Parallel()
	_, cfg := startFakeCDPServer(t, fakeCDPOptions{settleDelay: 5 * time.Second, withholdMethod: "Target.getTargets"})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.EnsureConnection(t.Context()))

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, client.WaitSettle(ctx), context.Canceled)
	_, err := client.SendCDP(ctx, "Target.getTargets", nil)
	require.ErrorIs(t, err, context.Canceled)

	ctx2, cancel2 := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel2()
	_, err = client.SendCDP(ctx2, "Target.getTargets", nil)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestCDPClient_DisconnectFailsInFlightAndMarshalError(t *testing.T) {
	t.Parallel()
	fake, cfg := startFakeCDPServer(t, fakeCDPOptions{withholdMethod: "Target.getTargets"})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.EnsureConnection(t.Context()))

	_, err := client.SendCDP(t.Context(), "Target.getTargets", make(chan int))
	require.ErrorContains(t, err, "marshal cdp payload")

	errCh := make(chan error, 1)
	go func() {
		_, sendErr := client.SendCDP(t.Context(), "Target.getTargets", nil)
		errCh <- sendErr
	}()
	require.Eventually(t, func() bool {
		client.stateMu.Lock()
		n := len(client.pending)
		client.stateMu.Unlock()
		return n > 0
	}, 2*time.Second, 5*time.Millisecond)

	fake.wsMu.Lock()
	ws := fake.activeWS
	fake.wsMu.Unlock()
	if ws != nil {
		_ = ws.Close()
	}
	require.Error(t, <-errCh)
}

func TestCDPClient_SnapshotErrorAndDefaultMaxTabs(t *testing.T) {
	t.Parallel()
	_, failCfg := startFakeCDPServer(t, fakeCDPFailOn("Target.getTargets"))
	failClient := NewCDPClient(failCfg)
	t.Cleanup(func() { _ = failClient.Close() })
	require.Nil(t, failClient.SnapshotPageTargetIDs(t.Context()))

	_, cfg := startFakeCDPServer(t, fakeCDPOptions{})
	cfg.MaxTabs = 0
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })
	for range defaultMaxTabs {
		_, err := client.OpenTab(t.Context(), "https://example.com")
		require.NoError(t, err)
	}
	_, err := client.OpenTab(t.Context(), "https://example.com/overflow")
	require.ErrorContains(t, err, "maximum open tabs (8) reached")
}

func TestCDPClient_DisconnectClosesOrphanedTabsOnReconnect(t *testing.T) {
	t.Parallel()
	fake, cfg := startFakeCDPServer(t, fakeCDPOptions{})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })

	tab, err := client.OpenTab(t.Context(), "https://example.com/orphan")
	require.NoError(t, err)

	fake.wsMu.Lock()
	ws := fake.activeWS
	fake.wsMu.Unlock()
	require.NotNil(t, ws)
	require.NoError(t, ws.Close())

	require.Eventually(t, func() bool {
		client.stateMu.Lock()
		n := len(client.orphanedTabIDs)
		client.stateMu.Unlock()
		return n == 1
	}, 2*time.Second, 5*time.Millisecond)

	require.NoError(t, client.EnsureConnection(t.Context()))
	require.Contains(t, fake.getClosedTargets(), tab.TabID)
}

func TestCDPClient_CloseTabFailureRetainsTracking(t *testing.T) {
	t.Parallel()
	_, cfg := startFakeCDPServer(t, fakeCDPFailOn("Target.closeTarget"))
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })

	tab, err := client.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)

	require.ErrorContains(t, client.CloseTab(t.Context(), tab.TabID), "Target.closeTarget")
	tabs, err := client.ListTabs(t.Context())
	require.NoError(t, err)
	require.Len(t, tabs, 1)
	require.Equal(t, tab.TabID, tabs[0].TabID)
}

func TestCDPClient_ListTabsAdoptsLatePopup(t *testing.T) {
	t.Parallel()
	fake, cfg := startFakeCDPServer(t, fakeCDPOptions{})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })

	opener, err := client.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)

	fake.addTarget(cdpTargetInfo{TargetID: "late-popup-1", Type: targetTypePage, URL: "https://example.com/popup", Title: "Popup", OpenerID: opener.TabID})
	fake.addTarget(cdpTargetInfo{TargetID: "unrelated-popup", Type: targetTypePage, URL: "https://example.com/other", Title: "Other", OpenerID: "unmanaged-tab"})

	// A tab registered concurrently after the getTargets snapshot must not be evicted.
	client.stateMu.Lock()
	client.tabs["concurrent-tab"] = &managedTab{
		targetID:  "concurrent-tab",
		sessionID: "sess-concurrent",
		createdAt: time.Now().Add(time.Minute),
	}
	client.stateMu.Unlock()

	tabs, err := client.ListTabs(t.Context())
	require.NoError(t, err)
	require.Len(t, tabs, 3)
	ids := []string{tabs[0].TabID, tabs[1].TabID, tabs[2].TabID}
	require.ElementsMatch(t, []string{opener.TabID, "late-popup-1", "concurrent-tab"}, ids)

	// When maxTabs is reached, ListTabs leaves an over-cap late popup open,
	// whereas FindAndAttachPopup closes an over-cap click/key popup.
	cfg.MaxTabs = 3
	fake.addTarget(cdpTargetInfo{TargetID: "late-over-cap", Type: targetTypePage, URL: "https://example.com/late", OpenerID: opener.TabID})
	tabs, err = client.ListTabs(t.Context())
	require.NoError(t, err)
	require.Len(t, tabs, 3)
	require.NotContains(t, fake.getClosedTargets(), "late-over-cap")

	before := client.SnapshotPageTargetIDs(t.Context())
	fake.addTarget(cdpTargetInfo{TargetID: "overflow-popup", Type: targetTypePage, URL: "https://example.com/overflow", OpenerID: opener.TabID})
	_, ok, err := client.FindAndAttachPopup(t.Context(), opener.TabID, before)
	require.False(t, ok)
	require.ErrorContains(t, err, "maximum open tabs")
	require.Contains(t, fake.getClosedTargets(), "overflow-popup")
}

func TestCDPClient_IdleTimerCleanupOnEvictAndClose(t *testing.T) {
	t.Parallel()
	fake, cfg := startFakeCDPServer(t, fakeCDPOptions{tabIdleTimeout: time.Hour})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })

	t1, err := client.OpenTab(t.Context(), "https://example.com/1")
	require.NoError(t, err)
	t2, err := client.OpenTab(t.Context(), "https://example.com/2")
	require.NoError(t, err)
	t3, err := client.OpenTab(t.Context(), "https://example.com/3")
	require.NoError(t, err)

	// Re-arm idle timer on use
	_, err = client.EvaluateJS(t.Context(), t1.TabID, "1", true, true)
	require.NoError(t, err)

	// Evict empty IDs (no-op) and verify all 3 tabs remain tracked.
	client.evictTabBySession("")
	client.evictTabByID("")
	client.stateMu.Lock()
	require.Len(t, client.tabs, 3)
	t2Sess := client.tabs[t2.TabID].sessionID
	client.stateMu.Unlock()

	client.evictTabByID(t1.TabID)
	client.evictTabBySession(t2Sess)
	tabs, err := client.ListTabs(t.Context())
	require.NoError(t, err)
	require.Len(t, tabs, 1)
	require.Equal(t, t3.TabID, tabs[0].TabID)

	// CloseTab stops timer; reapIdleTab on missing is a no-op (no extra Target.closeTarget).
	require.NoError(t, client.CloseTab(t.Context(), t3.TabID))
	closedBefore := len(fake.getClosedTargets())
	client.reapIdleTab(t.Context(), "missing", "missing")
	require.Len(t, fake.getClosedTargets(), closedBefore)
	t4, err := client.OpenTab(t.Context(), "https://example.com/4")
	require.NoError(t, err)
	client.stateMu.Lock()
	t4Tab := client.tabs[t4.TabID]
	client.stateMu.Unlock()
	require.NotNil(t, t4Tab.idleTimer)
	require.NoError(t, client.Close())
	client.stateMu.Lock()
	assert.Empty(t, client.tabs)
	assert.Nil(t, t4Tab.idleTimer)
	client.stateMu.Unlock()
}

func TestCDPClient_PopupAndConnectionErrors(t *testing.T) {
	t.Parallel()
	_, emptyCfg := startFakeCDPServer(t, fakeCDPOptions{emptyHost: true})
	emptyClient := NewCDPClient(emptyCfg)
	t.Cleanup(func() { _ = emptyClient.Close() })
	_, err := emptyClient.OpenTab(t.Context(), "https://example.com")
	require.ErrorContains(t, err, "cdp host is not configured")
	_, err = emptyClient.SendCDP(t.Context(), "Target.getTargets", nil)
	require.ErrorContains(t, err, "cdp host is not configured")

	fake, cfg := startFakeCDPServer(t, fakeCDPFailOn("Page.bringToFront"))
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })
	tab, err := client.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)
	_, err = client.FocusTab(t.Context(), tab.TabID)
	require.NoError(t, err)

	// Screenshot default format and PressKey repeat=0 / invalid key
	_, err = client.CaptureScreenshot(t.Context(), tab.TabID, "")
	require.NoError(t, err)
	require.NoError(t, client.PressKey(t.Context(), tab.TabID, "Enter", nil, 0))
	require.ErrorContains(t, client.PressKey(t.Context(), tab.TabID, "F5", nil, 1), "unsupported key")

	// Popup already tracked returns existing TabInfo without re-attaching.
	client.stateMu.Lock()
	origSess := client.tabs[tab.TabID].sessionID
	client.stateMu.Unlock()

	before := client.SnapshotPageTargetIDs(t.Context())
	delete(before, tab.TabID)
	fake.wsMu.Lock()
	tInfo := fake.targets[tab.TabID]
	tInfo.OpenerID = "opener-x"
	fake.targets[tab.TabID] = tInfo
	fake.wsMu.Unlock()
	got, ok, err := client.FindAndAttachPopup(t.Context(), "opener-x", before)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, tab.TabID, got.TabID)
	client.stateMu.Lock()
	require.Equal(t, origSess, client.tabs[tab.TabID].sessionID, "already-tracked popup must reuse existing session")
	client.stateMu.Unlock()
}

func TestCDPClient_NavigateCanceledWaitAndCloseTargetErr(t *testing.T) {
	t.Parallel()
	_, cfg := startFakeCDPServer(t, fakeCDPOptions{minNavInterval: 5 * time.Second, settleDelay: 5 * time.Second})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })
	tab, err := client.OpenTab(t.Context(), "about:blank")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	start := time.Now()
	client.waitSettleBestEffort(ctx)
	require.Less(t, time.Since(start), 200*time.Millisecond, "canceled waitSettleBestEffort must return immediately")
	require.NoError(t, client.Navigate(t.Context(), tab.TabID, "https://a.example.com"))
	require.ErrorIs(t, client.Navigate(ctx, tab.TabID, "https://b.example.com"), context.Canceled)

	_, cfg2 := startFakeCDPServer(t, fakeCDPOptions{
		faults: map[string]fakeCDPFault{
			"Target.attachToTarget": {-32000, "attach failed"},
			"Target.closeTarget":    {-32000, "close failed"},
		},
	})
	c2 := NewCDPClient(cfg2)
	t.Cleanup(func() { _ = c2.Close() })
	_, err = c2.OpenTab(t.Context(), "https://example.com")
	require.ErrorContains(t, err, "Target.attachToTarget")
}

func TestCDPClient_WithForegroundRespectsContextCancellation(t *testing.T) {
	t.Parallel()
	_, cfg := startFakeCDPServer(t, fakeCDPOptions{maxTabs: 4})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })

	tab, err := client.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)

	// Simulate another foreground operation holding the lock.
	client.fgCh <- struct{}{}
	canceledCtx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()

	start := time.Now()
	err = client.DispatchTrustedClick(canceledCtx, tab.TabID, 10, 20)
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Less(t, time.Since(start), time.Second)

	// Once the holder releases the lock, subsequent foreground calls succeed.
	<-client.fgCh
	require.NoError(t, client.DispatchTrustedClick(t.Context(), tab.TabID, 10, 20))
}

func TestCDPClient_WithForegroundPassesBoundedContext(t *testing.T) {
	t.Parallel()
	_, cfg := startFakeCDPServer(t, fakeCDPOptions{maxTabs: 4})
	client := NewCDPClient(cfg)
	t.Cleanup(func() { _ = client.Close() })

	tab, err := client.OpenTab(t.Context(), "https://example.com")
	require.NoError(t, err)

	var gotDeadline bool
	var remaining time.Duration
	err = client.withForeground(t.Context(), tab.TabID, func(fgCtx context.Context) error {
		deadline, ok := fgCtx.Deadline()
		gotDeadline = ok
		remaining = time.Until(deadline)
		return nil
	})
	require.NoError(t, err)
	require.True(t, gotDeadline)
	require.Greater(t, remaining, time.Duration(0))
	require.LessOrEqual(t, remaining, defaultForegroundTimeout)
}
