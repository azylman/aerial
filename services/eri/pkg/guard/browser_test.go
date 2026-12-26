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
		{"home www", "kernel", "browser_navigate", `{"url":"https://www.amazon.com"}`, false},
		{"home slash", "kernel", "browser_navigate", `{"url":"https://www.amazon.com/"}`, false},
		{"home apex", "kernel", "browser_navigate", `{"url":"https://amazon.com"}`, false},
		{"orders", "kernel", "browser_navigate", `{"url":"https://www.amazon.com/your-orders/orders"}`, false},
		{"signin", "kernel", "browser_navigate", `{"url":"https://www.amazon.com/ap/signin"}`, false},
		{"aws host", "kernel", "browser_navigate", `{"url":"https://aws.amazon.com/dp/foo"}`, false},
		{"docs host", "kernel", "browser_navigate", `{"url":"https://docs.aws.amazon.com/s/guide"}`, false},
		{"seller host", "kernel", "browser_navigate", `{"url":"https://sellercentral.amazon.com/dp/x"}`, false},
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
	assert.True(t, isKernelServer(args))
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
