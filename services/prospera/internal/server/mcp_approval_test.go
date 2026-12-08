package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/prospera/internal/config"
	"github.com/azylman/aerial/services/prospera/internal/fakes"
	"github.com/azylman/aerial/services/prospera/internal/tools"
)

func TestServer_MCPApprovalHeader(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		headerValue  string
		setHeader    bool
		body         string
		wantContains string
		wantError    bool
	}{
		{
			name:         "non-allowlisted initiate_call rejected without header",
			body:         `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"initiate_call","arguments":{"to":"+14155550199","message":"hello"}}}`,
			wantContains: "approvals/stage_approval",
			wantError:    true,
		},
		{
			name:         "non-allowlisted initiate_call rejected with false header",
			headerValue:  "false",
			setHeader:    true,
			body:         `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"initiate_call","arguments":{"to":"+14155550199","message":"hello"}}}`,
			wantContains: "approvals/stage_approval",
			wantError:    true,
		},
		{
			name:         "non-allowlisted initiate_call allowed with true header",
			headerValue:  "true",
			setHeader:    true,
			body:         `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"initiate_call","arguments":{"to":"+14155550199","message":"hello"}}}`,
			wantContains: `"initiated"`,
			wantError:    false,
		},
		{
			name:         "non-allowlisted send_sms rejected without header",
			body:         `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"send_sms","arguments":{"to":"+14155550199","body":"hello"}}}`,
			wantContains: "approvals/stage_approval",
			wantError:    true,
		},
		{
			name:         "non-allowlisted send_sms allowed with trimmed uppercase true header",
			headerValue:  "  TRUE  ",
			setHeader:    true,
			body:         `{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"send_sms","arguments":{"to":"+14155550199","body":"hello"}}}`,
			wantContains: `"queued"`,
			wantError:    false,
		},
		{
			name:         "allowlisted send_sms allowed without header",
			body:         `{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"send_sms","arguments":{"to":"+15105550199","body":"hello"}}}`,
			wantContains: `"queued"`,
			wantError:    false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := &config.Config{
				Port:                 "4019",
				TwilioFromNumber:     "+15105550100",
				PublicWebhookBaseURL: "https://webhooks.example.com",
				SMSReplyAllowlist:    []string{"+15105550199"},
			}
			st := fakes.NewFakeStore()
			tw := &fakes.FakeTwilio{}
			srv := NewServer(newTestConfigSource(cfg), st, tw, nil, nil, nil)
			mux := srv.Routes()

			req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			if tc.setHeader {
				req.Header.Set(tools.HeaderAerialApproved, tc.headerValue)
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)

			require.Equal(t, http.StatusOK, rec.Code, "status code, body: %s", rec.Body.String())
			require.Contains(t, rec.Body.String(), tc.wantContains, "response body")
			if tc.wantError {
				require.Contains(t, rec.Body.String(), `"isError":true`, "expected MCP tool error")
				require.Empty(t, tw.SMSList, "twilio SMSList should be empty on blocked call")
				require.Empty(t, tw.LastCreateCallReq.To, "twilio CreateCall should not be invoked on blocked call")
			} else {
				require.NotContains(t, rec.Body.String(), `"isError":true`, "unexpected MCP tool error")
			}
		})
	}
}
