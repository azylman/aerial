package guard

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKernelAmazonNavigateGuard(t *testing.T) {
	tests := []struct {
		name     string
		server   string
		tool     string
		raw      string
		wantDeny bool
	}{
		{"bare dp", "kernel", "browser_navigate", `{"url":"https://www.amazon.com/dp/B0FPQVT986"}`, true},
		{"slug dp", "kernel", "browser_navigate", `{"url":"https://www.amazon.com/Product-Name/dp/B0FPQVT986/ref=sr_1_2"}`, true},
		{"gp product", "kernel", "browser_navigate", `{"url":"https://www.amazon.com/gp/product/B0FPQVT986"}`, true},
		{"gp aw d", "kernel", "browser_navigate", `{"url":"https://www.amazon.com/gp/aw/d/B0FPQVT986"}`, true},
		{"reviews", "kernel", "browser_navigate", `{"url":"https://www.amazon.com/product-reviews/B0FPQVT986"}`, true},
		{"search", "kernel", "browser_navigate", `{"url":"https://www.amazon.com/s?k=roborock"}`, true},
		{"search subpath", "kernel", "browser_navigate", `{"url":"https://www.amazon.com/s/ref=x"}`, true},
		{"gp cart", "kernel", "browser_navigate", `{"url":"https://www.amazon.com/gp/cart/view.html"}`, true},
		{"cart", "kernel", "browser_navigate", `{"url":"https://www.amazon.com/cart"}`, true},
		{"cart subpath", "kernel-mcp", "browser_navigate", `{"url":"https://www.amazon.com/cart/x"}`, true},
		{"aws cart", "kernel", "browser_navigate", `{"url":"https://www.amazon.com/gp/aws/cart/add.html"}`, true},
		{"uk host", "kernel", "browser_navigate", `{"url":"https://www.amazon.co.uk/dp/B0ABC"}`, true},
		{"mobile host", "kernel", "browser_navigate", `{"url":"https://m.amazon.com/dp/B0ABC"}`, true},
		{"trailing dot and case", "kernel", "browser_navigate", `{"url":"https://WWW.Amazon.com./DP/B0ABC"}`, true},
		{"scheme-less dp", "kernel", "browser_navigate", `{"url":"www.amazon.com/dp/B0ABC"}`, true},
		{"scheme-less search", "kernel", "browser_navigate", `{"url":"amazon.com/s?k=x"}`, true},
		{"protocol-relative dp", "kernel", "browser_navigate", `{"url":"//www.amazon.com/dp/B0ABC"}`, true},
		{"scheme-less home", "kernel", "browser_navigate", `{"url":"www.amazon.com"}`, false},
		{"scheme-less non amazon", "kernel", "browser_navigate", `{"url":"example.com/dp/x"}`, false},
		{"home www", "kernel", "browser_navigate", `{"url":"https://www.amazon.com"}`, false},
		{"home slash", "kernel", "browser_navigate", `{"url":"https://www.amazon.com/"}`, false},
		{"orders", "kernel", "browser_navigate", `{"url":"https://www.amazon.com/your-orders/orders"}`, false},
		{"signin", "kernel", "browser_navigate", `{"url":"https://www.amazon.com/ap/signin"}`, false},
		{"aws host", "kernel", "browser_navigate", `{"url":"https://aws.amazon.com/dp/foo"}`, false},
		{"unknown tld", "kernel", "browser_navigate", `{"url":"https://www.amazon.xyz/dp/x"}`, false},
		{"non amazon", "kernel", "browser_navigate", `{"url":"https://example.com/dp/x"}`, false},
		{"empty url", "kernel", "browser_navigate", `{}`, false},
		{"bad url", "kernel", "browser_navigate", `{"url":"http://[::1"}`, false},
		{"click tool", "kernel", "browser_click", `{"url":"https://www.amazon.com/dp/x"}`, false},
		{"other server", "playwright", "browser_navigate", `{"url":"https://www.amazon.com/dp/x"}`, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := inspectMCPToolCall(ToolArgs{ServerName: tc.server, ToolName: tc.tool, Arguments: json.RawMessage(tc.raw)}, time.Now())
			require.NotNil(t, d)
			if tc.wantDeny {
				assert.Equal(t, DecisionDeny, d.Decision)
				assert.Contains(t, d.Reason, "browser_click")
			} else {
				assert.Equal(t, DecisionAllow, d.Decision)
			}
		})
	}
}

func TestKernelAmazonNavigateGuardServerNameLower(t *testing.T) {
	args := ToolArgs{ServerNameLower: "Kernel", ToolName: "browser_navigate", Arguments: json.RawMessage(`{"url":"https://www.amazon.com/dp/x"}`)}
	d := inspectMCPToolCall(args, time.Now())
	require.NotNil(t, d)
	assert.Equal(t, DecisionDeny, d.Decision)
}

func TestKernelAmazonNavigateGuardEnginePayloads(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{"antigravity", `{"tool_name":"call_mcp_tool","tool_input":{"ServerName":"kernel","ToolName":"browser_navigate","Arguments":{"url":"https://www.amazon.com/dp/B0FPQVT986"}}}`},
		{"claude", `{"session_id":"s1","hook_event_name":"PreToolUse","tool_name":"mcp__kernel__browser_navigate","tool_input":{"url":"https://www.amazon.com/dp/B0FPQVT986"}}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := runGuard(t, testOptions(t), "all", tc.input)
			assert.Equal(t, DecisionDeny, d.Decision)
			assert.Contains(t, d.Reason, "browser_click")
		})
	}
}

func TestKernelBrowserClickGuard(t *testing.T) {
	tests := []struct {
		name     string
		server   string
		raw      string
		wantDeny bool
	}{
		{"e1", "kernel", `{"target":"e1"}`, false},
		{"e123", "kernel", `{"target":"e123"}`, false},
		{"f1e2", "kernel", `{"target":"f1e2"}`, false},
		{"f9e250", "kernel-mcp", `{"target":"f9e250"}`, false},
		{"f1f2e3", "kernel", `{"target":"f1f2e3"}`, false},
		{"trimmed", "kernel", `{"target":"  e7 "}`, false},
		{"id selector", "kernel", `{"target":"#nav-orders"}`, true},
		{"class selector", "kernel", `{"target":".btn"}`, true},
		{"attr selector", "kernel", `{"target":"button[type=\"submit\"]"}`, true},
		{"xpath", "kernel", `{"target":"//a[@id=\"x\"]"}`, true},
		{"text", "kernel", `{"target":"text=Orders"}`, true},
		{"role", "kernel", `{"target":"role=link[name=\"Orders\"]"}`, true},
		{"empty target", "kernel", `{"target":""}`, false},
		{"missing target", "kernel", `{}`, false},
		{"non-kernel", "playwright", `{"target":"#nav-orders"}`, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := inspectMCPToolCall(ToolArgs{ServerName: tc.server, ToolName: "browser_click", Arguments: json.RawMessage(tc.raw)}, time.Now())
			require.NotNil(t, d)
			if tc.wantDeny {
				assert.Equal(t, DecisionDeny, d.Decision)
				assert.Contains(t, d.Reason, "browser_snapshot")
			} else {
				assert.Equal(t, DecisionAllow, d.Decision)
			}
		})
	}
}

func TestKernelBrowserTargetRefGuard(t *testing.T) {
	selectors := []string{`#searchOrdersInput`, `.btn`, `input[type=\"text\"]`, `//input`, `text=Search`}
	for _, tool := range []string{"browser_click", "browser_type", "browser_hover", "browser_select_option"} {
		for _, sel := range selectors {
			d := inspectMCPToolCall(ToolArgs{ServerName: "kernel", ToolName: tool, Arguments: json.RawMessage(`{"target":"` + sel + `"}`)}, time.Now())
			require.NotNil(t, d)
			assert.Equal(t, DecisionDeny, d.Decision, tool+" "+sel)
			assert.Contains(t, d.Reason, tool)
			d = inspectMCPToolCall(ToolArgs{ServerName: "playwright", ToolName: tool, Arguments: json.RawMessage(`{"target":"` + sel + `"}`)}, time.Now())
			require.NotNil(t, d)
			assert.Equal(t, DecisionAllow, d.Decision)
		}
		for _, ok := range []string{`{"target":"e42"}`, `{"target":"f1e3"}`, `{}`, `{"target":""}`} {
			d := inspectMCPToolCall(ToolArgs{ServerName: "kernel", ToolName: tool, Arguments: json.RawMessage(ok)}, time.Now())
			require.NotNil(t, d)
			assert.Equal(t, DecisionAllow, d.Decision, tool+" "+ok)
		}
	}
}

func TestKernelFillFormRefGuard(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		wantDeny bool
	}{
		{"all refs", `{"fields":[{"target":"e1"},{"target":"e2"}]}`, false},
		{"mixed", `{"fields":[{"target":"e1"},{"target":"#searchOrdersInput"}]}`, true},
		{"first raw", `{"fields":[{"target":".btn"}]}`, true},
		{"empty targets", `{"fields":[{"target":""},{}]}`, false},
		{"no fields", `{}`, false},
		{"empty fields", `{"fields":[]}`, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := inspectMCPToolCall(ToolArgs{ServerName: "kernel", ToolName: "browser_fill_form", Arguments: json.RawMessage(tc.raw)}, time.Now())
			require.NotNil(t, d)
			if tc.wantDeny {
				assert.Equal(t, DecisionDeny, d.Decision)
				assert.Contains(t, d.Reason, "browser_fill_form")
			} else {
				assert.Equal(t, DecisionAllow, d.Decision)
			}
		})
	}
}

func TestKernelBrowserTypeGuardEnginePayloads(t *testing.T) {
	tests := []struct {
		name  string
		input string
	}{
		{"antigravity", `{"tool_name":"call_mcp_tool","tool_input":{"ServerName":"kernel","ToolName":"browser_type","Arguments":{"target":"#searchOrdersInput","text":"x"}}}`},
		{"claude", `{"session_id":"s1","hook_event_name":"PreToolUse","tool_name":"mcp__kernel__browser_type","tool_input":{"target":"#searchOrdersInput","text":"x"}}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := runGuard(t, testOptions(t), "all", tc.input)
			assert.Equal(t, DecisionDeny, d.Decision)
			assert.Contains(t, d.Reason, "browser_type")
		})
	}
}
