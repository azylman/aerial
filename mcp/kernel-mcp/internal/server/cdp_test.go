package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/mcp/kernel-mcp/internal/config"
)

var testUpgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool { return true },
}

// fakeCDPFault is a CDP error reply.
type fakeCDPFault struct {
	code int
	msg  string
}

// fakeCDPEval scripts the Runtime.evaluate reply for expressions containing match
// ("" matches every expression): a CDP error, an exception or a value.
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

// fakeCDPOptions configures one fake CDP endpoint. Every failure is keyed on the
// request (CDP method, mouse event type, evaluated expression), never on call order.
type fakeCDPOptions struct {
	emptyHost      bool
	failList       bool
	corruptList    bool
	emptyTargets   bool
	includeChrome  bool
	onlyChrome     bool
	extraTargets   []TargetInfo
	openTabOnClick *TargetInfo
	navHistory     *fakeNavHistory
	detachOnMethod string
	withholdMethod string
	// faults maps "Method" or "Input.dispatchMouseEvent/<type>" to an error reply.
	faults map[string]fakeCDPFault
	// evals are checked before fakeCDPPageEvals.
	evals          []fakeCDPEval
	screenshotData string
	staleContextID int
	idleTimeout    time.Duration
	minNavInterval time.Duration
	gateMethod     string
}

// fakeCDPFailOn fails requests matching key with a -32000 "<key> failed" error.
func fakeCDPFailOn(key string) fakeCDPOptions {
	return fakeCDPOptions{faults: map[string]fakeCDPFault{key: {-32000, key + " failed"}}}
}

// fakeCDPPageEvals answer the page scripts the tools build, keyed on markers in
// each script (selectors "#missing" and "throw new Error" are input keys).
var fakeCDPPageEvals = []fakeCDPEval{
	{match: "throw new Error", exception: "Uncaught Error: boom"},
	{match: "#sc-subtotal-amount-activecart", value: map[string]any{
		"subtotal": "$49.99", "count": "1 item",
		"items": []map[string]any{{"asin": "B08N5WRWNW", "title": "Echo Dot 4111-2222-3333-4444", "price": "$49.99", "quantity": "1"}},
	}},
	{match: "#add-to-cart-button", value: map[string]any{"found": true, "hasRect": true, "x": 200, "y": 150, "productTitle": "Echo Dot Gen 4"}},
	{match: "s-search-result", value: []map[string]any{{"asin": "B08N5WRWNW", "title": "Echo Dot with card 4111-2222-3333-4444", "price": "$49.99"}}},
	{match: "cloneNode(true)", value: map[string]any{
		"title": "Store", "url": "https://www.example.com", "text": "Product details with card 4111-2222-3333-4444 here",
	}},
	{match: "#nav-cart-count", value: "1"},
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
	attachedTarget    string
	detachedCh        chan string
	closedCh          chan struct{}
	gatedCh           chan struct{}
	releaseCh         chan struct{}
	nextContextID     int
	lastEvalContextID int
	lastNavEntryID    int
	lastMouseEvent    fakeCDPParams
	keyEvents         []fakeCDPParams
	dynamicTargets    []TargetInfo
}

func (s *fakeCDPServer) getKeyEvents() []fakeCDPParams {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	return slices.Clone(s.keyEvents)
}

func (s *fakeCDPServer) getLastMouseEvent() fakeCDPParams {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	return s.lastMouseEvent
}

func (s *fakeCDPServer) getLastNavEntryID() int {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	return s.lastNavEntryID
}

func (s *fakeCDPServer) getAttachedTarget() string {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	return s.attachedTarget
}

func (s *fakeCDPServer) getLastEvalContextID() int {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	return s.lastEvalContextID
}

func (s *fakeCDPServer) handleList(w http.ResponseWriter, r *http.Request) {
	switch {
	case s.opts.failList:
		http.Error(w, "server error", http.StatusInternalServerError)
		return
	case s.opts.corruptList:
		_, _ = w.Write([]byte("not valid json"))
		return
	}
	targets := []TargetInfo{}
	if s.opts.includeChrome || s.opts.onlyChrome {
		targets = append(targets, TargetInfo{
			ID: "chrome-target", Type: "page", URL: "chrome://newtab", WebSocketDebuggerURL: "ws://" + r.Host + "/devtools/page/chrome-target",
		})
	}
	if !s.opts.onlyChrome && !s.opts.emptyTargets {
		targets = append(targets, TargetInfo{
			ID: "page-target-1", Type: "page", Title: "Example Home", URL: "https://example.com", WebSocketDebuggerURL: "ws://" + r.Host + "/devtools/page/page-target-1",
		})
	}
	for _, extra := range s.opts.extraTargets {
		tCopy := extra
		if tCopy.WebSocketDebuggerURL == "" {
			tCopy.WebSocketDebuggerURL = "ws://" + r.Host + "/devtools/page/" + tCopy.ID
		}
		targets = append(targets, tCopy)
	}
	s.wsMu.Lock()
	for _, dyn := range s.dynamicTargets {
		tCopy := dyn
		if tCopy.WebSocketDebuggerURL == "" {
			tCopy.WebSocketDebuggerURL = "ws://" + r.Host + "/devtools/page/" + tCopy.ID
		}
		targets = append(targets, tCopy)
	}
	s.wsMu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(targets)
}

type fakeCDPReq struct {
	ID     int64           `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

// fakeCDPParams is the union of the request params the fake keys on.
type fakeCDPParams struct {
	TargetID              string `json:"targetId"`
	SessionID             string `json:"sessionId"`
	Type                  string `json:"type"`
	Expression            string `json:"expression"`
	Format                string `json:"format"`
	ContextID             int    `json:"contextId"`
	EntryID               int    `json:"entryId"`
	X                     int    `json:"x"`
	Y                     int    `json:"y"`
	DeltaX                int    `json:"deltaX"`
	DeltaY                int    `json:"deltaY"`
	Key                   string `json:"key"`
	Code                  string `json:"code"`
	Text                  string `json:"text"`
	Modifiers             int    `json:"modifiers"`
	WindowsVirtualKeyCode int    `json:"windowsVirtualKeyCode"`
}

func (s *fakeCDPServer) write(ws *websocket.Conn, msg any) {
	s.wsMu.Lock()
	defer s.wsMu.Unlock()
	if err := ws.WriteJSON(msg); err != nil {
		// Write errors occur when a test closes or detaches the client connection early;
		// connection closure is expected during teardown and safely ignored.
		return
	}
}

func (s *fakeCDPServer) lookupFault(method, typ string) (fakeCDPFault, bool) {
	if fault, ok := s.opts.faults[method+"/"+typ]; ok {
		return fault, true
	}
	fault, ok := s.opts.faults[method]
	return fault, ok
}

// reply returns the reply for req, or nil when the request gets no reply.
func (s *fakeCDPServer) reply(req fakeCDPReq) any {
	var p fakeCDPParams
	if len(req.Params) > 0 {
		if err := json.Unmarshal(req.Params, &p); err != nil {
			// Malformed or non-object params are safely ignored by omitting the reply.
			return nil
		}
	}
	if req.Method == s.opts.withholdMethod {
		return nil
	}
	if req.Method == "Target.detachFromTarget" {
		select {
		case s.detachedCh <- p.SessionID:
		default:
		}
	}
	if fault, ok := s.lookupFault(req.Method, p.Type); ok {
		return map[string]any{"id": req.ID, "error": map[string]any{"code": fault.code, "message": fault.msg}}
	}
	switch req.Method {
	case "Target.attachToTarget":
		s.wsMu.Lock()
		s.attachedTarget = p.TargetID
		s.wsMu.Unlock()
		return map[string]any{"id": req.ID, "result": map[string]any{"sessionId": "test-session-1"}}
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
		s.wsMu.Unlock()
		if s.opts.staleContextID > 0 && p.ContextID == s.opts.staleContextID {
			return map[string]any{"id": req.ID, "error": map[string]any{"code": -32000, "message": "Cannot find context with specified id"}}
		}
		return s.evalReply(req.ID, p.Expression)
	case "Page.captureScreenshot":
		return s.screenshotReply(req.ID, p.Format)
	case "Page.getNavigationHistory":
		return s.navHistoryReply(req.ID)
	case "Page.navigateToHistoryEntry":
		s.wsMu.Lock()
		s.lastNavEntryID = p.EntryID
		s.wsMu.Unlock()
	case "Input.dispatchMouseEvent":
		s.handleFakeMouseEvent(p)
	case "Input.dispatchKeyEvent":
		s.wsMu.Lock()
		s.keyEvents = append(s.keyEvents, p)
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

func (s *fakeCDPServer) handleFakeMouseEvent(p fakeCDPParams) {
	s.wsMu.Lock()
	s.lastMouseEvent = p
	if p.Type == "mouseReleased" && s.opts.openTabOnClick != nil {
		s.dynamicTargets = append(s.dynamicTargets, *s.opts.openTabOnClick)
	}
	s.wsMu.Unlock()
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
	defer func() {
		_ = ws.Close()
		if s.closedCh != nil {
			select {
			case s.closedCh <- struct{}{}:
			default:
			}
		}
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
		if req.Method == s.opts.detachOnMethod {
			s.write(ws, map[string]any{"method": "Target.detachedFromTarget", "params": map[string]any{"sessionId": "test-session-1"}})
			return
		}
		if s.opts.gateMethod != "" && req.Method == s.opts.gateMethod {
			select {
			case s.gatedCh <- struct{}{}:
			default:
			}
			<-s.releaseCh
		}
		if msg := s.reply(req); msg != nil {
			s.write(ws, msg)
		}
	}
}

func startFakeCDPServer(t *testing.T, opts fakeCDPOptions) (*fakeCDPServer, *config.Config) {
	t.Helper()
	fakeSrv := &fakeCDPServer{
		opts:       opts,
		detachedCh: make(chan string, 1),
		closedCh:   make(chan struct{}, 2),
		gatedCh:    make(chan struct{}, 1),
		releaseCh:  make(chan struct{}),
	}
	fakeSrv.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/json/list":
			fakeSrv.handleList(w, r)
		case strings.HasPrefix(r.URL.Path, "/devtools/page/"):
			ws, err := testUpgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			fakeSrv.wsMu.Lock()
			fakeSrv.activeWS = ws
			fakeSrv.wsMu.Unlock()
			go fakeSrv.serveWS(ws)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(func() {
		fakeSrv.wsMu.Lock()
		if fakeSrv.activeWS != nil {
			_ = fakeSrv.activeWS.Close()
		}
		fakeSrv.wsMu.Unlock()
		fakeSrv.Close()
	})

	u, err := url.Parse(fakeSrv.URL)
	require.NoError(t, err, "parse fake cdp url")
	cfg := &config.Config{
		Port:           "4018",
		CDPHost:        u.Hostname(),
		CDPPort:        u.Port(),
		SettleDelay:    time.Millisecond,
		IdleTimeout:    opts.idleTimeout,
		MinNavInterval: opts.minNavInterval,
	}
	if opts.emptyHost {
		cfg.CDPHost = ""
	}
	return fakeSrv, cfg
}

func TestCDPClient_EnsureConnectionTable(t *testing.T) {
	tests := []struct {
		name               string
		opts               fakeCDPOptions
		wantErr            string
		wantAttachedTarget string
	}{
		{"unconfigured cdp host fails fast", fakeCDPOptions{emptyHost: true}, "cdp host is not configured", ""},
		{"successful connection and stealth init", fakeCDPOptions{}, "", "page-target-1"},
		{"target selection skips chrome:// url", fakeCDPOptions{includeChrome: true}, "", "page-target-1"},
		{"target selection falls back to chrome:// when only chrome target exists", fakeCDPOptions{onlyChrome: true}, "", "chrome-target"},
		{"fail list query returns error", fakeCDPOptions{failList: true}, "cdp target query returned status 500", ""},
		{"empty targets returns error", fakeCDPOptions{emptyTargets: true}, "no open page target found", ""},
		{"corrupt targets returns error", fakeCDPOptions{corruptList: true}, "parse cdp target response", ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server, client, ctx := startCDPClient(t, tc.opts)
			checkCDPErr(t, "EnsureConnection", client.EnsureConnection(ctx), tc.wantErr)
			if tc.wantErr != "" {
				return
			}
			require.Equal(t, tc.wantAttachedTarget, server.getAttachedTarget(), "attached target")
			checkCDPErr(t, "EnsureConnection fast path", client.EnsureConnection(ctx), "")
		})
	}
}

// startCDPClient starts a fake CDP server with opts and returns it with a
// client and a bounded context, all torn down via t.Cleanup.
func startCDPClient(t *testing.T, opts fakeCDPOptions) (*fakeCDPServer, *CDPClient, context.Context) {
	t.Helper()
	server, cfg := startFakeCDPServer(t, opts)
	client := NewCDPClient(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	t.Cleanup(func() {
		cancel()
		_ = client.Close()
	})
	return server, client, ctx
}

// checkCDPErr fails the test unless err matches wantErr ("" means no error).
func checkCDPErr(t *testing.T, call string, err error, wantErr string) {
	t.Helper()
	if wantErr == "" {
		require.NoError(t, err, "%s", call)
		return
	}
	require.ErrorContains(t, err, wantErr, "%s", call)
}

func TestCDPClient_DispatchTrustedClick(t *testing.T) {
	tests := []struct {
		name    string
		opts    fakeCDPOptions
		wantErr string
	}{
		{"three step click succeeds", fakeCDPOptions{}, ""},
		{"mouseMoved error", fakeCDPFailOn("Input.dispatchMouseEvent/mouseMoved"), "mouseMoved: cdp error -32000"},
		{"mousePressed error", fakeCDPFailOn("Input.dispatchMouseEvent/mousePressed"), "mousePressed: cdp error -32000"},
		{"mouseReleased error", fakeCDPFailOn("Input.dispatchMouseEvent/mouseReleased"), "mouseReleased: cdp error -32000"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, client, ctx := startCDPClient(t, tc.opts)
			checkCDPErr(t, "DispatchTrustedClick", client.DispatchTrustedClick(ctx, 100, 200), tc.wantErr)
		})
	}
}

func TestCDPClient_InsertText(t *testing.T) {
	tests := []struct {
		name    string
		opts    fakeCDPOptions
		wantErr string
	}{
		{"insert text succeeds", fakeCDPOptions{}, ""},
		{"target detach closes connection", fakeCDPOptions{detachOnMethod: "Input.insertText"}, "cdp connection closed"},
		{
			"cdp error response",
			fakeCDPOptions{faults: map[string]fakeCDPFault{"Input.insertText": {-32603, "Internal error executing command"}}},
			"cdp error -32603: Internal error executing command",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, client, ctx := startCDPClient(t, tc.opts)
			checkCDPErr(t, "InsertText", client.InsertText(ctx, "hello there"), tc.wantErr)
		})
	}
}

func TestCDPClient_ClearFocusedInput(t *testing.T) {
	tests := []struct {
		name    string
		opts    fakeCDPOptions
		wantErr string
	}{
		{"select all and backspace succeeds", fakeCDPOptions{}, ""},
		{"keyDown error", fakeCDPFailOn("Input.dispatchKeyEvent/keyDown"), "selectAll keyDown: cdp error -32000"},
		{"keyUp error", fakeCDPFailOn("Input.dispatchKeyEvent/keyUp"), "selectAll keyUp: cdp error -32000"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server, client, ctx := startCDPClient(t, tc.opts)
			checkCDPErr(t, "ClearFocusedInput", client.ClearFocusedInput(ctx), tc.wantErr)
			if tc.wantErr != "" {
				return
			}
			events := server.getKeyEvents()
			require.Len(t, events, 4, "key events count")
			require.Equal(t, "keyDown", events[0].Type)
			require.Equal(t, "a", events[0].Key)
			require.Equal(t, 2, events[0].Modifiers)
			require.Equal(t, "Backspace", events[2].Key)
			require.Equal(t, "keyUp", events[3].Type)
		})
	}
}

func TestResolveKeySpec(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		key       string
		modifiers []string
		want      keySpec
		wantErr   string
	}{
		{
			name: "named key case-insensitive arrowdown",
			key:  "arrowdown",
			want: keySpec{key: "ArrowDown", code: "ArrowDown", vk: 40},
		},
		{
			name: "named key enter sets carriage return text",
			key:  "Enter",
			want: keySpec{key: "Enter", code: "Enter", vk: 13, text: "\r"},
		},
		{
			name: "named key space sets space text",
			key:  "space",
			want: keySpec{key: " ", code: "Space", vk: 32, text: " "},
		},
		{
			name: "named key tab and escape",
			key:  "Tab",
			want: keySpec{key: "Tab", code: "Tab", vk: 9},
		},
		{
			name: "named key escape",
			key:  "Escape",
			want: keySpec{key: "Escape", code: "Escape", vk: 27},
		},
		{
			name: "lowercase ascii letter",
			key:  "a",
			want: keySpec{key: "a", code: "KeyA", vk: 65, text: "a"},
		},
		{
			name: "uppercase ascii letter",
			key:  "Z",
			want: keySpec{key: "Z", code: "KeyZ", vk: 90, text: "Z"},
		},
		{
			name: "ascii digit",
			key:  "7",
			want: keySpec{key: "7", code: "Digit7", vk: 55, text: "7"},
		},
		{
			name: "ascii punctuation",
			key:  "/",
			want: keySpec{key: "/", text: "/"},
		},
		{
			name:      "shift uppercases ascii letter in key and text",
			key:       "a",
			modifiers: []string{"Shift"},
			want:      keySpec{key: "A", code: "KeyA", vk: 65, text: "A", modifiers: 8},
		},
		{
			name:      "ctrl suppresses text",
			key:       "Enter",
			modifiers: []string{"Ctrl"},
			want:      keySpec{key: "Enter", code: "Enter", vk: 13, modifiers: 2},
		},
		{
			name:      "alt and cmd combine bitmask",
			key:       "c",
			modifiers: []string{"Alt", "Cmd"},
			want:      keySpec{key: "c", code: "KeyC", vk: 67, modifiers: 5},
		},
		{
			name:    "empty key rejected",
			key:     "   ",
			wantErr: "key is required",
		},
		{
			name:    "unsupported multi-char key rejected",
			key:     "F13",
			wantErr: "unsupported key",
		},
		{
			name:      "unknown modifier rejected",
			key:       "a",
			modifiers: []string{"Hyper"},
			wantErr:   "unknown modifier",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := resolveKeySpec(tc.key, tc.modifiers)
			checkCDPErr(t, "resolveKeySpec", err, tc.wantErr)
			if tc.wantErr != "" {
				return
			}
			require.Equal(t, tc.want, got)
		})
	}
}

func TestCDPClient_PressKey(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		key        string
		modifiers  []string
		repeat     int
		opts       fakeCDPOptions
		wantErr    string
		wantEvents int
		wantKey    string
		wantText   string
		wantMods   int
	}{
		{
			name:       "named key defaults repeat to 1",
			key:        "ArrowDown",
			repeat:     0,
			wantEvents: 2,
			wantKey:    "ArrowDown",
		},
		{
			name:       "printable char sets text only on keyDown",
			key:        "a",
			repeat:     1,
			wantEvents: 2,
			wantKey:    "a",
			wantText:   "a",
		},
		{
			name:       "repeat dispatches multiple pairs",
			key:        "ArrowDown",
			repeat:     3,
			wantEvents: 6,
			wantKey:    "ArrowDown",
		},
		{
			name:       "ctrl modifier suppresses text",
			key:        "a",
			modifiers:  []string{"Control"},
			repeat:     1,
			wantEvents: 2,
			wantKey:    "a",
			wantMods:   2,
		},
		{
			name:    "unsupported key fails before dialing",
			key:     "unknown",
			repeat:  1,
			wantErr: "unsupported key",
		},
		{
			name:    "repeat over max fails before dialing",
			key:     "Tab",
			repeat:  51,
			wantErr: "repeat must be <= 50",
		},
		{
			name:    "keyUp CDP error",
			key:     "Enter",
			repeat:  1,
			opts:    fakeCDPFailOn("Input.dispatchKeyEvent/keyUp"),
			wantErr: "Input.dispatchKeyEvent keyUp: cdp error -32000",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server, client, ctx := startCDPClient(t, tc.opts)
			checkCDPErr(t, "PressKey", client.PressKey(ctx, tc.key, tc.modifiers, tc.repeat), tc.wantErr)
			if tc.wantErr != "" {
				if len(tc.opts.faults) == 0 {
					require.Empty(t, server.getAttachedTarget(), "attached target")
					require.Empty(t, server.getKeyEvents(), "key events")
				}
				return
			}
			events := server.getKeyEvents()
			require.Len(t, events, tc.wantEvents, "key events count")
			require.Equal(t, "keyDown", events[0].Type)
			require.Equal(t, tc.wantKey, events[0].Key)
			require.Equal(t, tc.wantText, events[0].Text)
			require.Equal(t, tc.wantMods, events[0].Modifiers)
			require.Equal(t, "keyUp", events[1].Type)
			require.Empty(t, events[1].Text)
		})
	}
}

func TestCDPClient_Navigate(t *testing.T) {
	tests := []struct {
		name        string
		lastNavHost string
		url         string
	}{
		{"first navigation", "", "https://www.example.com"},
		{"navigate same host paced", "www.example.com", "https://www.example.com/next"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, client, ctx := startCDPClient(t, fakeCDPOptions{})
			client.lastNavHost = tc.lastNavHost
			checkCDPErr(t, "Navigate", client.Navigate(ctx, tc.url), "")
			client.stateMu.Lock()
			got := client.lastNavHost
			client.stateMu.Unlock()
			require.Equal(t, "www.example.com", got, "lastNavHost")
		})
	}
}

func TestCDPClient_CaptureScreenshot(t *testing.T) {
	tests := []struct {
		name    string
		format  string
		want    string
		wantErr string
	}{
		{"png", "png", "dGVzdC1zY3JlZW5zaG90", ""},
		{"empty format defaults png", "", "dGVzdC1zY3JlZW5zaG90", ""},
		{"unmarshal failure", "fail-unmarshal", "", "unmarshal screenshot result"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, client, ctx := startCDPClient(t, fakeCDPOptions{})
			got, err := client.CaptureScreenshot(ctx, tc.format)
			checkCDPErr(t, "CaptureScreenshot", err, tc.wantErr)
			require.Equal(t, tc.want, got, "CaptureScreenshot(%q)", tc.format)
		})
	}
}

func TestCDPClient_EvaluateJS(t *testing.T) {
	tests := []struct {
		name          string
		opts          fakeCDPOptions
		want          string
		wantErr       string
		wantContextID int
	}{
		{"returns value in isolated world", fakeCDPOptions{}, `"eval-success"`, "", 42},
		{
			"falls back to main world when getFrameTree fails",
			fakeCDPFailOn("Page.getFrameTree"),
			`"eval-success"`,
			"",
			0,
		},
		{
			"falls back to main world when createIsolatedWorld fails",
			fakeCDPFailOn("Page.createIsolatedWorld"),
			`"eval-success"`,
			"",
			0,
		},
		{
			"retries once with fresh isolated world on stale context",
			fakeCDPOptions{staleContextID: 42},
			`"eval-success"`,
			"",
			43,
		},
		{
			"does not retry when execution context was destroyed",
			fakeCDPOptions{evals: []fakeCDPEval{{err: "Execution context was destroyed"}}},
			"",
			"Execution context was destroyed",
			42,
		},
		{
			"exception details",
			fakeCDPOptions{evals: []fakeCDPEval{{exception: "SyntaxError: bad token"}}},
			"",
			"javascript evaluation error: SyntaxError: bad token",
			42,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server, client, ctx := startCDPClient(t, tc.opts)
			got, err := client.EvaluateJS(ctx, "window.location.href", true, true)
			checkCDPErr(t, "EvaluateJS", err, tc.wantErr)
			require.Equal(t, tc.want, string(got), "EvaluateJS")
			require.Equal(t, tc.wantContextID, server.getLastEvalContextID(), "Runtime.evaluate contextId")
		})
	}
}

func TestCDPClient_NavigateInvalidatesIsolatedContext(t *testing.T) {
	server, client, ctx := startCDPClient(t, fakeCDPOptions{})
	_, err := client.EvaluateJS(ctx, "1+1", true, true)
	require.NoError(t, err, "first EvaluateJS")
	require.Equal(t, 42, server.getLastEvalContextID(), "first contextId")
	_, err = client.EvaluateJS(ctx, "1+2", true, true)
	require.NoError(t, err, "cached EvaluateJS")
	require.Equal(t, 42, server.getLastEvalContextID(), "cached contextId")
	require.NoError(t, client.Navigate(ctx, "https://www.example.com/next"), "Navigate")
	_, err = client.EvaluateJS(ctx, "2+2", true, true)
	require.NoError(t, err, "second EvaluateJS")
	require.Equal(t, 43, server.getLastEvalContextID(), "post-navigate contextId")
}

func TestCDPClient_IdleTimeoutDetachesAndReconnects(t *testing.T) {
	tests := []struct {
		name string
		opts fakeCDPOptions
	}{
		{"clean detach and reconnect", fakeCDPOptions{idleTimeout: 30 * time.Millisecond}},
		{
			"detach error still closes and reconnects",
			fakeCDPOptions{
				idleTimeout: 30 * time.Millisecond,
				faults:      map[string]fakeCDPFault{"Target.detachFromTarget": {-32000, "detach failed"}},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server, client, ctx := startCDPClient(t, tc.opts)
			_, err := client.SendCDP(ctx, "Page.enable", nil)
			require.NoError(t, err, "initial SendCDP")

			select {
			case got := <-server.detachedCh:
				require.Equal(t, "test-session-1", got, "detached session")
			case <-ctx.Done():
				require.FailNow(t, "timed out waiting for idle Target.detachFromTarget")
			}

			select {
			case <-server.closedCh:
			case <-ctx.Done():
				require.FailNow(t, "timed out waiting for server-side WebSocket close after idle timeout")
			}

			// Next command transparently reconnects.
			_, err = client.SendCDP(ctx, "Page.enable", nil)
			require.NoError(t, err, "reconnect SendCDP")
		})
	}
}

func TestCDPClient_IdleTimeoutWaitsForInFlightCommand(t *testing.T) {
	server, client, ctx := startCDPClient(t, fakeCDPOptions{
		idleTimeout: 20 * time.Millisecond,
		gateMethod:  "Page.enable",
	})

	errCh := make(chan error, 1)
	go func() {
		_, err := client.SendCDP(ctx, "Page.enable", nil)
		errCh <- err
	}()

	select {
	case <-server.gatedCh:
	case <-ctx.Done():
		require.FailNow(t, "timed out waiting for gated Page.enable request")
	}

	// Calling detachIdle while a command is in flight must be a no-op.
	client.stateMu.Lock()
	inFlightConn := client.activeConn
	client.stateMu.Unlock()
	client.detachIdle(ctx, inFlightConn)

	close(server.releaseCh)
	require.NoError(t, <-errCh, "in-flight SendCDP")

	// Once the command finishes, idle detach fires and closes the socket.
	select {
	case got := <-server.detachedCh:
		require.Equal(t, "test-session-1", got, "detached session")
	case <-ctx.Done():
		require.FailNow(t, "timed out waiting for post-command idle Target.detachFromTarget")
	}

	select {
	case <-server.closedCh:
	case <-ctx.Done():
		require.FailNow(t, "timed out waiting for post-command server-side WebSocket close")
	}
}

func TestCDPClient_WaitSettle(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		delay    time.Duration
		canceled bool
		wantErr  string
	}{
		{"zero delay returns immediately", 0, false, ""},
		{"positive delay elapses", time.Millisecond, false, ""},
		{"canceled context aborts", 500 * time.Millisecond, true, "context canceled"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client := NewCDPClient(&config.Config{SettleDelay: tc.delay})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.canceled {
				cancel()
			}
			client.waitSettleBestEffort(ctx)
			checkCDPErr(t, "WaitSettle", client.WaitSettle(ctx), tc.wantErr)
		})
	}
}

func TestCDPClient_SendCDP(t *testing.T) {
	tests := []struct {
		name         string
		closedServer bool
		want         string
		wantErr      string
	}{
		{"returns result", false, "{}", ""},
		{"dead cdp host", true, "", "cdp target query failed"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			server, client, ctx := startCDPClient(t, fakeCDPOptions{})
			if tc.closedServer {
				server.Close()
			}
			got, err := client.SendCDP(ctx, "Page.enable", nil)
			checkCDPErr(t, "SendCDP", err, tc.wantErr)
			require.Equal(t, tc.want, string(got), "SendCDP")
		})
	}
}

// TestCDPClient_SendCDPDirectCancel covers both cancellation points of a
// withheld command: before the request is registered and while awaiting the
// reply.
func TestCDPClient_SendCDPDirectCancel(t *testing.T) {
	tests := []struct {
		name      string
		preCancel bool
	}{
		{"pre-canceled context", true},
		{"cancel while awaiting reply", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, client, ctx := startCDPClient(t, fakeCDPOptions{withholdMethod: "Test.withheld"})
			checkCDPErr(t, "EnsureConnection", client.EnsureConnection(ctx), "")
			client.stateMu.Lock()
			conn := client.activeConn
			client.stateMu.Unlock()
			sendCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			if tc.preCancel {
				cancel()
			}
			errCh := make(chan error, 1)
			go func() {
				_, err := client.sendCDPDirect(sendCtx, conn, "Test.withheld", nil, "")
				errCh <- err
			}()
			if !tc.preCancel {
				waitCDPPending(client)
				cancel()
			}
			checkCDPErr(t, "sendCDPDirect", <-errCh, "context canceled")
		})
	}
}

// waitCDPPending yields until client has a registered in-flight request.
func waitCDPPending(client *CDPClient) {
	for {
		client.stateMu.Lock()
		n := len(client.pending)
		client.stateMu.Unlock()
		if n > 0 {
			return
		}
		runtime.Gosched()
	}
}

func TestCDPClient_SendCDPDirectWriteError(t *testing.T) {
	_, client, ctx := startCDPClient(t, fakeCDPOptions{})
	checkCDPErr(t, "EnsureConnection", client.EnsureConnection(ctx), "")
	client.stateMu.Lock()
	conn := client.activeConn
	client.stateMu.Unlock()
	_ = conn.UnderlyingConn().Close()
	_, err := client.sendCDPDirect(ctx, conn, "Page.enable", nil, "")
	checkCDPErr(t, "sendCDPDirect", err, "write cdp payload")
}

func TestCDPClient_ListPageTargets(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		opts    fakeCDPOptions
		wantIDs []string
		wantErr string
	}{
		{
			name:    "prefers non-chrome pages",
			opts:    fakeCDPOptions{includeChrome: true, extraTargets: []TargetInfo{{ID: "bg-1", Type: "background_page", URL: "https://bg"}}},
			wantIDs: []string{"page-target-1"},
		},
		{
			name:    "falls back to chrome pages when only chrome exists",
			opts:    fakeCDPOptions{onlyChrome: true},
			wantIDs: []string{"chrome-target"},
		},
		{
			name:    "returns multiple page tabs",
			opts:    fakeCDPOptions{extraTargets: []TargetInfo{{ID: "page-target-2", Type: "page", Title: "Popup", URL: "https://example.com/popup"}}},
			wantIDs: []string{"page-target-1", "page-target-2"},
		},
		{
			name:    "returns error on list failure",
			opts:    fakeCDPOptions{failList: true},
			wantErr: "cdp target query returned status 500",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, client, ctx := startCDPClient(t, tc.opts)
			got, err := client.ListPageTargets(ctx)
			checkCDPErr(t, "ListPageTargets", err, tc.wantErr)
			if tc.wantErr != "" {
				return
			}
			gotIDs := make([]string, 0, len(got))
			for _, target := range got {
				gotIDs = append(gotIDs, target.ID)
			}
			require.Equal(t, tc.wantIDs, gotIDs, "ListPageTargets IDs")
		})
	}
}

func TestCDPClient_SwitchTarget(t *testing.T) {
	t.Parallel()
	opts := fakeCDPOptions{
		extraTargets: []TargetInfo{
			{ID: "page-target-2", Type: "page", Title: "Second Tab", URL: "https://example.com/two"},
			{ID: "worker-1", Type: "service_worker", URL: "https://example.com/sw.js"},
		},
	}
	tests := []struct {
		name     string
		opts     fakeCDPOptions
		targetID string
		wantURL  string
		wantErr  string
		sameConn bool
	}{
		{"switches to valid page target", opts, "page-target-2", "https://example.com/two", "", false},
		{"no-op switch when already on target", opts, "page-target-1", "https://example.com", "", true},
		{
			"best-effort bringToFront ignores error",
			fakeCDPOptions{
				extraTargets: opts.extraTargets,
				faults:       map[string]fakeCDPFault{"Page.bringToFront": {-32000, "bring failed"}},
			},
			"page-target-2", "https://example.com/two", "", false,
		},
		{"rejects unknown target", opts, "missing-tab", "", `page target "missing-tab" not found`, false},
		{"rejects non-page target", opts, "worker-1", "", `page target "worker-1" not found`, false},
		{"returns error on list failure", fakeCDPOptions{failList: true}, "page-target-2", "", "cdp target query returned status 500", false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv, client, ctx := startCDPClient(t, tc.opts)
			if !tc.opts.failList {
				checkCDPErr(t, "EnsureConnection", client.EnsureConnection(ctx), "")
			}
			client.stateMu.Lock()
			beforeConn := client.activeConn
			client.stateMu.Unlock()

			got, err := client.SwitchTarget(ctx, tc.targetID)
			checkCDPErr(t, "SwitchTarget", err, tc.wantErr)
			if tc.wantErr != "" {
				return
			}
			require.Equal(t, tc.wantURL, got.URL, "SwitchTarget URL")
			require.Equal(t, tc.targetID, client.ActiveTargetID(), "active target")
			require.Equal(t, tc.targetID, srv.getAttachedTarget(), "attached target")
			client.stateMu.Lock()
			afterConn := client.activeConn
			client.stateMu.Unlock()
			if tc.sameConn {
				require.Same(t, beforeConn, afterConn, "expected SwitchTarget no-op to reuse existing WebSocket connection")
			}
		})
	}
}

func TestCDPClient_ActiveTargetPersistsAcrossIdleDetach(t *testing.T) {
	t.Parallel()
	opts := fakeCDPOptions{
		idleTimeout:  20 * time.Millisecond,
		extraTargets: []TargetInfo{{ID: "page-target-2", Type: "page", Title: "Second Tab", URL: "https://example.com/two"}},
	}
	srv, client, ctx := startCDPClient(t, opts)
	_, err := client.SwitchTarget(ctx, "page-target-2")
	require.NoError(t, err, "SwitchTarget")
	<-srv.detachedCh
	require.Equal(t, "page-target-2", client.ActiveTargetID(), "ActiveTargetID after idle detach")
	_, err = client.SendCDP(ctx, "Page.enable", nil)
	require.NoError(t, err, "SendCDP after idle detach")
	require.Equal(t, "page-target-2", srv.getAttachedTarget(), "attached target after reconnect")
}

func TestCDPClient_GoBack(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		opts        fakeCDPOptions
		wantURL     string
		wantEntryID int
		wantErr     string
	}{
		{
			name:        "navigates to previous history entry",
			opts:        fakeCDPOptions{},
			wantURL:     "https://example.com/prev",
			wantEntryID: 1,
		},
		{
			name: "returns error at index 0",
			opts: fakeCDPOptions{navHistory: &fakeNavHistory{
				CurrentIndex: 0,
				Entries:      []fakeNavEntry{{ID: 1, URL: "https://example.com/start"}},
			}},
			wantErr: "no previous history entry",
		},
		{
			name:    "returns error when getNavigationHistory fails",
			opts:    fakeCDPFailOn("Page.getNavigationHistory"),
			wantErr: "Page.getNavigationHistory",
		},
		{
			name:    "returns error when navigateToHistoryEntry fails",
			opts:    fakeCDPFailOn("Page.navigateToHistoryEntry"),
			wantErr: "Page.navigateToHistoryEntry",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv, client, ctx := startCDPClient(t, tc.opts)
			got, err := client.GoBack(ctx)
			checkCDPErr(t, "GoBack", err, tc.wantErr)
			require.Equal(t, tc.wantURL, got, "GoBack")
			if tc.wantEntryID != 0 {
				require.Equal(t, tc.wantEntryID, srv.getLastNavEntryID(), "navigateToHistoryEntry entryId")
			}
		})
	}
}

func TestCDPClient_NavigatePacing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		interval  time.Duration
		cancelCtx bool
		wantErr   string
	}{
		{"enforces minimum navigation interval", 25 * time.Millisecond, false, ""},
		{"honors context cancellation during pacing wait", 500 * time.Millisecond, true, context.Canceled.Error()},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, client, ctx := startCDPClient(t, fakeCDPOptions{minNavInterval: tc.interval})
			firstStart := time.Now()
			checkCDPErr(t, "first Navigate", client.Navigate(ctx, "https://example.com/1"), "")

			navCtx, cancel := context.WithCancel(ctx)
			defer cancel()
			if tc.cancelCtx {
				cancel()
			}
			secondStart := time.Now()
			err := client.Navigate(navCtx, "https://other.example/2")
			if tc.cancelCtx {
				require.EqualError(t, err, context.Canceled.Error(), "second Navigate error must be exact and unwrapped")
				require.Less(t, time.Since(secondStart), tc.interval/2, "canceled Navigate should return immediately")
				return
			}
			checkCDPErr(t, "second Navigate", err, tc.wantErr)
			require.GreaterOrEqual(t, time.Since(firstStart), tc.interval, "total elapsed across two Navigations")
		})
	}
}
