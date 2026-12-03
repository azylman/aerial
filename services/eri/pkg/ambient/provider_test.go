package ambient

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/config"
)

// SetNowFunc overrides the clock function in tests.
func (p *Provider) SetNowFunc(fn func() time.Time) {
	if fn == nil {
		p.nowFunc = time.Now
	} else {
		p.nowFunc = fn
	}
}

// mockInvoker answers Execute from declarative per-tool fields; execFunc is only for the
// concurrency tests that need to block or count inside the call.
type mockInvoker struct {
	mu       sync.Mutex
	calls    int
	results  map[string]string // tool name -> response text
	errs     map[string]error  // tool name -> error
	waitCtx  bool              // block until ctx is done and return its error
	execFunc func(ctx context.Context, name string, args map[string]any) (string, error)
}

func (m *mockInvoker) Execute(ctx context.Context, name string, args map[string]any) (string, error) {
	m.mu.Lock()
	m.calls++
	fn := m.execFunc
	m.mu.Unlock()
	switch {
	case fn != nil:
		return fn(ctx, name, args)
	case m.waitCtx:
		<-ctx.Done()
		return "", ctx.Err()
	case m.errs[name] != nil:
		return "", m.errs[name]
	case m.results[name] != "":
		return m.results[name], nil
	}
	return "{}", nil
}

func (m *mockInvoker) CallCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.calls
}

// providerErrMatched fails on an unexpected or missing error and reports whether the row
// expected one (so the caller stops).
func providerErrMatched(t *testing.T, op string, err error, wantErr string) bool {
	t.Helper()
	if wantErr == "" {
		require.NoError(t, err, "%s", op)
		return false
	}
	require.ErrorContains(t, err, wantErr, "%s error = %v, want %q", op, err, wantErr)
	return true
}

func TestProvider_Retrieve(t *testing.T) {
	t.Parallel()
	tools := func(pairs ...string) []config.AmbientToolConfig {
		var out []config.AmbientToolConfig
		for i := 0; i+1 < len(pairs); i += 2 {
			out = append(out, config.AmbientToolConfig{Name: pairs[i], Tool: pairs[i+1]})
		}
		return out
	}
	wrap := func(body string) string { return "<ambient_context>\n" + body + "\n</ambient_context>" }
	tests := []struct {
		name       string
		template   string
		tools      []config.AmbientToolConfig
		inv        *mockInvoker // nil means a nil MCPInvoker
		cancelCtx  bool
		want       string
		wantNewErr string // NewProvider error substring
		wantErr    string // Retrieve error substring
	}{
		{name: "nil invoker renders tool error", template: "Error: {{.ha.error}}", tools: tools("ha", "get_state"), want: wrap("Error: nil mcp invoker")},
		{name: "empty tools renders now", template: "Time: {{.now}}", tools: []config.AmbientToolConfig{}, want: wrap("Time: 12:00:00")},
		{name: "empty template renders nothing", want: ""},
		{
			name:     "multi tool json and text helpers",
			template: "Music: {{upper .music.status}} - {{.music.artist}}\nWeather: {{trim .weather.text}}\nJSON: {{json .music}}\nTime: {{.now}}",
			tools:    tools("music", "music_status", "weather", "weather_report"),
			inv:      &mockInvoker{results: map[string]string{"music_status": `{"status": "playing", "artist": "lofi"}`, "weather_report": "72F Sunny with clouds"}},
			want:     wrap("Music: PLAYING - lofi\nWeather: 72F Sunny with clouds\nJSON: {\"artist\":\"lofi\",\"status\":\"playing\"}\nTime: 12:00:00"),
		},
		{
			name: "partial tool failure still renders", template: "Failed: {{.tool1.error}}\nTemp: {{.tool2.temperature}}", tools: tools("tool1", "failing_tool", "tool2", "healthy_tool"),
			inv:  &mockInvoker{results: map[string]string{"healthy_tool": `{"temperature": 68}`}, errs: map[string]error{"failing_tool": errors.New("connection timed out")}},
			want: wrap("Failed: connection timed out\nTemp: 68"),
		},
		{
			name:     "missing keys render as empty strings",
			template: "Missing: '{{.nonexistent}}'\nDefaulted: '{{default \"fallback_val\" .missing_key}}'\nLower: '{{lower .not_found}}'\nUpper: '{{upper .not_found}}'\nTrim: '{{trim .not_found}}'",
			want:     wrap("Missing: ''\nDefaulted: 'fallback_val'\nLower: ''\nUpper: ''\nTrim: ''"),
		},
		{name: "cancelled context surfaces as tool error", template: "Ambient: {{.tool.error}}", tools: tools("tool", "slow_tool"), inv: &mockInvoker{waitCtx: true}, cancelCtx: true, want: wrap("Ambient: context canceled")},
		{name: "template syntax error", template: "Unclosed {{.foo", wantNewErr: "failed to parse ambient template"},
		{name: "template execution error", template: "{{call .now}}", tools: tools("tool", "test_tool"), inv: &mockInvoker{}, wantErr: "ambient template execution error"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var inv MCPInvoker
			if tc.inv != nil {
				inv = tc.inv
			}
			p, err := NewProvider(config.AmbientContextConfig{Template: tc.template, Tools: tc.tools, TimeoutMs: 1000}, inv)
			if providerErrMatched(t, "NewProvider", err, tc.wantNewErr) {
				return
			}
			p.SetNowFunc(func() time.Time { return time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC) })
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.cancelCtx {
				cancel()
			}
			got, err := p.Retrieve(ctx)
			if providerErrMatched(t, "Retrieve", err, tc.wantErr) {
				return
			}
			assert.Equal(t, tc.want, got, "Retrieve = %q, want %q", got, tc.want)
		})
	}
}

// TestProvider_CacheLifecycle drives one provider (5s TTL, counting tool) through a
// sequence of Retrieve calls per row, advancing the fake clock before each step.
func TestProvider_CacheLifecycle(t *testing.T) {
	t.Parallel()
	type step struct {
		advanceBy time.Duration
		want      string
		wantCalls int
	}
	tests := []struct {
		name  string
		steps []step
	}{
		{"RAM cache hit within TTL", []step{{0, "Val: 1", 1}, {2 * time.Second, "Val: 1", 1}}},
		{"refresh after hard expiry", []step{{0, "Val: 1", 1}, {12 * time.Second, "Val: 2", 2}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var counter atomic.Int32
			inv := &mockInvoker{execFunc: func(context.Context, string, map[string]any) (string, error) {
				return fmt.Sprintf(`{"val": %d}`, counter.Add(1)), nil
			}}
			p, err := NewProvider(config.AmbientContextConfig{CacheTTL: "5s", Template: "Val: {{.tool.val}}", Tools: []config.AmbientToolConfig{{Name: "tool", Tool: "getter"}}}, inv)
			require.NoError(t, err, "NewProvider")
			now := time.Date(2026, 10, 1, 8, 0, 0, 0, time.UTC)
			p.SetNowFunc(func() time.Time { return now })
			for i, st := range tc.steps {
				now = now.Add(st.advanceBy)
				got, err := p.Retrieve(context.Background())
				require.NoError(t, err, "step %d: Retrieve", i)
				want := "<ambient_context>\n" + st.want + "\n</ambient_context>"
				assert.Equal(t, want, got, "step %d: Retrieve = %q, want %q", i, got, want)
				calls := inv.CallCount()
				assert.Equal(t, st.wantCalls, calls, "step %d: invoker calls = %d, want %d", i, calls, st.wantCalls)
			}
		})
	}
}

func TestProvider_SingleflightDeduplication(t *testing.T) {
	t.Parallel()

	var toolInvocations int32
	inv := &mockInvoker{
		execFunc: func(ctx context.Context, name string, args map[string]any) (string, error) {
			atomic.AddInt32(&toolInvocations, 1)
			// Hold briefly via timer channel so concurrent callers overlap in singleflight
			<-time.After(30 * time.Millisecond)
			return `{"status": "ok"}`, nil
		},
	}

	cfg := config.AmbientContextConfig{
		CacheTTL:  "10s",
		TimeoutMs: 1000,
		Template:  "Status: {{.check.status}}",
		Tools: []config.AmbientToolConfig{
			{Name: "check", Tool: "health"},
		},
	}

	p, err := NewProvider(cfg, inv)
	require.NoError(t, err, "NewProvider failed")

	const concurrentCallers = 10
	var wg sync.WaitGroup
	results := make([]string, concurrentCallers)
	errorsList := make([]error, concurrentCallers)

	for i := range concurrentCallers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errorsList[idx] = p.Retrieve(context.Background())
		}(i)
	}

	wg.Wait()

	for i, err := range errorsList {
		assert.NoError(t, err, "caller %d failed with error", i)
	}

	firstRes := results[0]
	for i, res := range results {
		assert.Equal(t, firstRes, res, "caller %d got different result: %q vs %q", i, res, firstRes)
	}

	// Singleflight should collapse all concurrent requests to 1 tool invocation
	assert.Equal(t, int32(1), toolInvocations, "expected singleflight to collapse calls into 1 tool invocation, got %d", toolInvocations)
}

func TestProvider_TemplatePathLoading(t *testing.T) {
	t.Parallel()

	tmpDir := t.TempDir()
	tmplFile := filepath.Join(tmpDir, "ambient.tmpl")
	content := "From file: {{.now}}"
	require.NoError(t, os.WriteFile(tmplFile, []byte(content), 0o644), "failed to write tmpl file")

	// Successful file loading
	cfg := config.AmbientContextConfig{
		TemplatePath: tmplFile,
	}
	p, err := NewProvider(cfg, nil)
	require.NoError(t, err, "NewProvider failed to load template from path")

	fixedTime := time.Date(2026, 10, 1, 9, 15, 0, 0, time.UTC)
	p.SetNowFunc(func() time.Time { return fixedTime })
	res, err := p.Retrieve(context.Background())
	require.NoError(t, err, "Retrieve failed")
	assert.Contains(t, res, "From file: 09:15:00", "expected 'From file: 09:15:00', got: %q", res)

	// Non-existent template path error
	cfgBadPath := config.AmbientContextConfig{
		TemplatePath: filepath.Join(tmpDir, "does_not_exist.tmpl"),
	}
	_, errBad := NewProvider(cfgBadPath, nil)
	require.NotNil(t, errBad, "expected error for non-existent TemplatePath, got nil")
}

func TestProvider_TemplateHelpers(t *testing.T) {
	t.Parallel()

	tmpl := `
DefaultStr: {{default "default_val" .missing_str}}
DefaultEmptyStr: {{default "def_empty" .empty_str}}
DefaultZeroInt: {{default 42 .tool.count}}
DefaultFalseBool: {{default true .tool.active}}
DefaultTrueBool: {{default false .tool.is_true}}
DefaultEmptyList: {{default "non_empty" .tool.empty_list}}
DefaultEmptyMap: {{default "non_empty_map" .tool.empty_map}}
DefaultValidStr: {{default "def" .tool.valid_str}}
DefaultNonZero: {{default 999 .tool.non_zero}}
TrimNil: {{trim .missing_nil}}
TrimNoVal: {{trim "<no value>"}}
TrimVal: {{trim "  hello world  "}}
LowerNil: {{lower .missing_nil}}
LowerNoVal: {{lower "<no value>"}}
LowerVal: {{lower "HELLO WORLD"}}
UpperNil: {{upper .missing_nil}}
UpperNoVal: {{upper "<no value>"}}
UpperVal: {{upper "hello world"}}
DefaultNoVal: {{default "def_noval" "<no value>"}}
JsonNil: {{json .missing_nil}}
JsonVal: {{json .tool.nested}}
RawText: {{.raw.text}}
`

	cfg := config.AmbientContextConfig{
		Template: tmpl,
		CacheTTL: "1m",
		Tools: []config.AmbientToolConfig{
			{Name: "tool", Tool: "json_tool"},
			{Name: "raw", Tool: "raw_tool"},
		},
	}

	inv := &mockInvoker{
		execFunc: func(ctx context.Context, name string, args map[string]any) (string, error) {
			if name == "json_tool" {
				return `{"nested": {"foo": "bar"}, "count": 0, "active": false, "is_true": true, "valid_str": "custom", "non_zero": 123, "empty_list": [], "empty_map": {}}`, nil
			}
			if name == "raw_tool" {
				return "plain text response", nil
			}
			return `{}`, nil
		},
	}

	p, err := NewProvider(cfg, inv)
	require.NoError(t, err, "NewProvider failed")

	p.SetNowFunc(nil) // test resetting to time.Now
	res, err := p.Retrieve(context.Background())
	require.NoError(t, err, "Retrieve failed")

	assert.Contains(t, res, "DefaultStr: default_val", "expected DefaultStr fallback, got %q", res)
	assert.Contains(t, res, "DefaultZeroInt: 42", "expected DefaultZeroInt fallback, got %q", res)
	assert.Contains(t, res, "DefaultFalseBool: true", "expected DefaultFalseBool fallback, got %q", res)
	assert.Contains(t, res, "DefaultTrueBool: true", "expected DefaultTrueBool to retain true, got %q", res)
	assert.Contains(t, res, "DefaultValidStr: custom", "expected DefaultValidStr to retain custom, got %q", res)
	assert.Contains(t, res, "DefaultNonZero: 123", "expected DefaultNonZero to retain 123, got %q", res)
	assert.Contains(t, res, "DefaultNoVal: def_noval", "expected DefaultNoVal fallback, got %q", res)
	assert.Contains(t, res, "DefaultEmptyList: non_empty", "expected DefaultEmptyList fallback, got %q", res)
	assert.Contains(t, res, "DefaultEmptyMap: non_empty_map", "expected DefaultEmptyMap fallback, got %q", res)
	assert.Contains(t, res, "TrimVal: hello world", "expected TrimVal, got %q", res)
	assert.Contains(t, res, "LowerVal: hello world", "expected LowerVal, got %q", res)
	assert.Contains(t, res, "UpperVal: HELLO WORLD", "expected UpperVal, got %q", res)
	assert.Contains(t, res, `JsonVal: {"foo":"bar"}`, "expected JsonVal, got %q", res)
	assert.Contains(t, res, "RawText: plain text response", "expected RawText, got %q", res)
}

func TestProvider_Prime(t *testing.T) {
	t.Parallel()

	inv := &mockInvoker{
		execFunc: func(ctx context.Context, name string, args map[string]any) (string, error) {
			return `{"state": "primed"}`, nil
		},
	}

	cfg := config.AmbientContextConfig{
		CacheTTL: "30s",
		Template: "State: {{.tool.state}}",
		Tools: []config.AmbientToolConfig{
			{Name: "tool", Tool: "state_tool"},
		},
	}

	p, err := NewProvider(cfg, inv)
	require.NoError(t, err, "NewProvider failed")

	// Prime upfront
	require.NoError(t, p.Prime(context.Background()), "Prime failed")
	// Second Prime while cache is still fresh hits fast-path inside fetchAndRender
	require.NoError(t, p.Prime(context.Background()), "second Prime failed")
	require.Equal(t, 1, inv.CallCount(), "expected 1 call after Prime, got %d", inv.CallCount())

	// Retrieve should hit cache immediately without extra tool invocation
	res, err := p.Retrieve(context.Background())
	require.NoError(t, err, "Retrieve failed")
	assert.Contains(t, res, "State: primed", "expected 'State: primed', got %q", res)
	assert.Equal(t, 1, inv.CallCount(), "expected invoker call count to remain 1, got %d", inv.CallCount())
}

func TestProvider_StaleWhileRevalidate(t *testing.T) {
	t.Parallel()

	var counter int
	var counterMu sync.Mutex
	refreshDone := make(chan struct{})

	inv := &mockInvoker{
		execFunc: func(ctx context.Context, name string, args map[string]any) (string, error) {
			counterMu.Lock()
			counter++
			c := counter
			counterMu.Unlock()
			if c == 2 {
				defer func() {
					select {
					case <-refreshDone:
					default:
						close(refreshDone)
					}
				}()
			}
			return fmt.Sprintf(`{"val": %d}`, c), nil
		},
	}

	cfg := config.AmbientContextConfig{
		CacheTTL:  "5s",
		TimeoutMs: 1000,
		Template:  "Val: {{.tool.val}}",
		Tools: []config.AmbientToolConfig{
			{Name: "tool", Tool: "val_tool"},
		},
	}

	p, err := NewProvider(cfg, inv)
	require.NoError(t, err, "NewProvider failed")

	simulatedTime := time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC)
	var timeMu sync.Mutex
	p.SetNowFunc(func() time.Time {
		timeMu.Lock()
		defer timeMu.Unlock()
		return simulatedTime
	})

	// 1. Initial Retrieve populates cache
	res1, err := p.Retrieve(context.Background())
	require.NoError(t, err, "first Retrieve failed")
	require.Contains(t, res1, "Val: 1", "expected 'Val: 1', got %q", res1)
	require.Equal(t, 1, inv.CallCount(), "expected 1 call, got %d", inv.CallCount())

	// 2. Advance time past expiresAt (5s) but within hardExpiresAt (10s) -> 6s
	timeMu.Lock()
	simulatedTime = simulatedTime.Add(6 * time.Second)
	timeMu.Unlock()

	// 3. Second Retrieve should return stale cache ("Val: 1") immediately
	start := time.Now()
	res2, err := p.Retrieve(context.Background())
	elapsed := time.Since(start)
	require.NoError(t, err, "second Retrieve failed")
	assert.LessOrEqual(t, elapsed, 100*time.Millisecond, "Retrieve blocked for %v, expected non-blocking SWR return", elapsed)
	assert.Contains(t, res2, "Val: 1", "expected stale 'Val: 1', got %q", res2)

	// 4. Wait for background refresh to finish
	select {
	case <-refreshDone:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "timed out waiting for background refresh")
	}

	deadline := time.Now().Add(2 * time.Second)
	for p.refreshing.Load() != 0 && time.Now().Before(deadline) {
		runtime.Gosched()
	}

	require.Equal(t, 2, inv.CallCount(), "expected 2 calls after background refresh, got %d", inv.CallCount())

	// 5. Advance simulated clock to match when the background refresh completed
	timeMu.Lock()
	simulatedTime = simulatedTime.Add(1 * time.Second)
	timeMu.Unlock()

	// 6. Subsequent Retrieve should return updated cache ("Val: 2")
	res3, err := p.Retrieve(context.Background())
	require.NoError(t, err, "third Retrieve failed")
	assert.Contains(t, res3, "Val: 2", "expected refreshed 'Val: 2', got %q", res3)
}

func TestProvider_AtomicCAS_PreventsConcurrentRefresh(t *testing.T) {
	t.Parallel()

	var toolCalls atomic.Int32
	toolStarted := make(chan struct{})
	blockTool := make(chan struct{})

	inv := &mockInvoker{
		execFunc: func(ctx context.Context, name string, args map[string]any) (string, error) {
			count := toolCalls.Add(1)
			if count == 2 {
				// Signal second invocation (background refresh) started
				close(toolStarted)
				<-blockTool
			}
			return fmt.Sprintf(`{"val": %d}`, count), nil
		},
	}

	cfg := config.AmbientContextConfig{
		CacheTTL:  "5s",
		TimeoutMs: 2000,
		Template:  "Val: {{.tool.val}}",
		Tools: []config.AmbientToolConfig{
			{Name: "tool", Tool: "val_tool"},
		},
	}

	p, err := NewProvider(cfg, inv)
	require.NoError(t, err, "NewProvider failed")

	simulatedTime := time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC)
	var timeMu sync.Mutex
	p.SetNowFunc(func() time.Time {
		timeMu.Lock()
		defer timeMu.Unlock()
		return simulatedTime
	})

	// Warm cache
	res1, err := p.Retrieve(context.Background())
	require.NoError(t, err, "first Retrieve failed")
	require.Contains(t, res1, "Val: 1", "expected 'Val: 1', got %q", res1)

	// Advance past TTL (5s) but within hard TTL (10s) -> 6s
	timeMu.Lock()
	simulatedTime = simulatedTime.Add(6 * time.Second)
	timeMu.Unlock()

	// Launch multiple concurrent Retrieve calls while in SWR window
	const concurrent = 10
	var wg sync.WaitGroup
	results := make([]string, concurrent)

	for i := range concurrent {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			r, rErr := p.Retrieve(context.Background())
			assert.NoError(t, rErr, "concurrent Retrieve %d failed", idx)
			results[idx] = r
		}(i)
	}

	// Wait for the background refresh to begin
	select {
	case <-toolStarted:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "timed out waiting for background refresh to start")
	}

	// All concurrent callers should immediately receive the stale cache
	wg.Wait()
	for i, r := range results {
		assert.Contains(t, r, "Val: 1", "caller %d expected stale 'Val: 1', got %q", i, r)
	}

	// Unblock the tool execution
	close(blockTool)

	// Wait for refreshing flag to clear and cache to update
	deadline := time.Now().Add(2 * time.Second)
	for p.refreshing.Load() != 0 && time.Now().Before(deadline) {
		runtime.Gosched()
	}

	// Only 2 total calls to the tool: 1 initial + 1 background refresh (no duplicates spawned)
	assert.Equal(t, int32(2), toolCalls.Load(), "expected exactly 2 tool calls (1 initial + 1 bg refresh)")
}

type preservesCacheTestCase struct {
	name          string
	prePrime      bool
	advanceBy     time.Duration
	cancelContext bool
	wantSubstring string
	wantRefreshes bool
}

func runPreservesCacheCase(t *testing.T, tc preservesCacheTestCase) {
	t.Helper()
	var toolCalls atomic.Int32
	refreshDone := make(chan struct{})

	inv := &mockInvoker{
		execFunc: func(ctx context.Context, name string, args map[string]any) (string, error) {
			c := toolCalls.Add(1)
			if c == 1 && tc.prePrime {
				return fmt.Sprintf(`{"val": %d}`, c), nil
			}
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			select {
			case <-refreshDone:
			default:
				close(refreshDone)
			}
			return fmt.Sprintf(`{"val": %d}`, c), nil
		},
	}

	cfg := config.AmbientContextConfig{
		CacheTTL:  "5s",
		TimeoutMs: 1000,
		Template:  "Val: {{default .tool.error .tool.val}}",
		Tools: []config.AmbientToolConfig{
			{Name: "tool", Tool: "val_tool"},
		},
	}

	p, err := NewProvider(cfg, inv)
	require.NoError(t, err, "NewProvider failed")

	simulatedTime := time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC)
	var timeMu sync.Mutex
	p.SetNowFunc(func() time.Time {
		timeMu.Lock()
		defer timeMu.Unlock()
		return simulatedTime
	})

	if tc.prePrime {
		resPrime, pErr := p.Retrieve(context.Background())
		require.NoError(t, pErr, "pre-prime Retrieve failed")
		require.Contains(t, resPrime, "Val: 1", "expected initial 'Val: 1', got %q", resPrime)
	}

	if tc.advanceBy > 0 {
		timeMu.Lock()
		simulatedTime = simulatedTime.Add(tc.advanceBy)
		timeMu.Unlock()
	}

	reqCtx := context.Background()
	if tc.cancelContext {
		cCtx, cancel := context.WithCancel(context.Background())
		cancel()
		reqCtx = cCtx
	}

	res, err := p.Retrieve(reqCtx)
	require.NoError(t, err, "Retrieve failed")
	assert.Contains(t, res, tc.wantSubstring, "Retrieve = %q, want substring %q", res, tc.wantSubstring)

	if tc.wantRefreshes {
		select {
		case <-refreshDone:
		case <-time.After(2 * time.Second):
			require.FailNow(t, "timed out waiting for background refresh to complete")
		}

		deadline := time.Now().Add(2 * time.Second)
		for p.refreshing.Load() != 0 && time.Now().Before(deadline) {
			runtime.Gosched()
		}
	}
}

func TestProvider_Retrieve_PreservesCacheOnDeadlineExceeded(t *testing.T) {
	t.Parallel()

	tests := []preservesCacheTestCase{
		{
			name:          "primed cache preserved on canceled context past hard TTL",
			prePrime:      true,
			advanceBy:     15 * time.Second,
			cancelContext: true,
			wantSubstring: "Val: 1",
			wantRefreshes: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runPreservesCacheCase(t, tc)
		})
	}
}

func TestProvider_SWRBackgroundRefresh_PartialToolTimeoutUpdatesHealthyTool(t *testing.T) {
	t.Parallel()

	var fastCount atomic.Int32
	var slowCount atomic.Int32
	refreshDone := make(chan struct{})

	inv := &mockInvoker{
		execFunc: func(ctx context.Context, name string, args map[string]any) (string, error) {
			switch name {
			case "fast_tool":
				c := fastCount.Add(1)
				return fmt.Sprintf(`{"val": %d}`, c), nil
			case "slow_tool":
				if slowCount.Add(1) == 1 {
					return `{"val": "initial"}`, nil
				}
				// On background refresh, exceed the per-tool TimeoutMs so toolCtx times out.
				<-ctx.Done()
				select {
				case <-refreshDone:
				default:
					close(refreshDone)
				}
				return "", ctx.Err()
			default:
				return "", fmt.Errorf("unexpected tool %s", name)
			}
		},
	}

	cfg := config.AmbientContextConfig{
		CacheTTL:  "5s",
		TimeoutMs: 50,
		Template:  "Fast: {{.fast.val}} Slow: {{default .slow.error .slow.val}}",
		Tools: []config.AmbientToolConfig{
			{Name: "fast", Tool: "fast_tool"},
			{Name: "slow", Tool: "slow_tool"},
		},
	}

	p, err := NewProvider(cfg, inv)
	require.NoError(t, err, "NewProvider failed")

	simulatedTime := time.Date(2026, 10, 1, 10, 0, 0, 0, time.UTC)
	var timeMu sync.Mutex
	p.SetNowFunc(func() time.Time {
		timeMu.Lock()
		defer timeMu.Unlock()
		return simulatedTime
	})

	// 1. Initial prime caches Fast: 1 Slow: initial
	res1, err := p.Retrieve(context.Background())
	require.NoError(t, err, "initial Retrieve failed")
	require.Contains(t, res1, "Fast: 1 Slow: initial", "expected 'Fast: 1 Slow: initial', got %q", res1)

	// 2. Advance into SWR window (between soft 5s and hard 10s TTL)
	timeMu.Lock()
	simulatedTime = simulatedTime.Add(6 * time.Second)
	timeMu.Unlock()

	resStale, err := p.Retrieve(context.Background())
	require.NoError(t, err, "SWR Retrieve failed")
	require.Contains(t, resStale, "Fast: 1 Slow: initial", "expected stale cache on SWR hit, got %q", resStale)

	select {
	case <-refreshDone:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "timed out waiting for slow tool timeout in background refresh")
	}

	deadline := time.Now().Add(2 * time.Second)
	for p.refreshing.Load() != 0 && time.Now().Before(deadline) {
		runtime.Gosched()
	}

	// 3. Subsequent Retrieve within the refreshed TTL must reflect the updated fast tool (Fast: 2)
	resUpdated, err := p.Retrieve(context.Background())
	require.NoError(t, err, "post-refresh Retrieve failed")
	assert.Contains(t, resUpdated, "Fast: 2", "expected background refresh to update healthy fast tool to 'Fast: 2' despite slow tool timeout, got %q", resUpdated)
}
