//go:build restateintegration

package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	gomcp "github.com/modelcontextprotocol/go-sdk/mcp"
	restate "github.com/restatedev/sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/internal/restateclient"
	"github.com/azylman/aerial/services/eri/pkg/approvals"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/env"
	"github.com/azylman/aerial/services/eri/pkg/interactions"
	"github.com/azylman/aerial/services/eri/pkg/mcp"
	"github.com/azylman/aerial/services/eri/pkg/restatetest"
)

type stubCardPoster struct {
	mu    sync.Mutex
	posts []approvals.Approval
	edits []approvals.Approval
}

func (s *stubCardPoster) PostCard(_ context.Context, a approvals.Approval) (string, error) {
	s.mu.Lock()
	s.posts = append(s.posts, a)
	s.mu.Unlock()
	return "msg-1", nil
}

func (s *stubCardPoster) EditCard(_ context.Context, a approvals.Approval) error {
	s.mu.Lock()
	s.edits = append(s.edits, a)
	s.mu.Unlock()
	return nil
}

func (s *stubCardPoster) hasEdit(id, status string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range s.edits {
		if e.ID == id && e.Status == status {
			return true
		}
	}
	return false
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestApprovalsCrossBoundaryIntegration(t *testing.T) {
	// 1. Stub upstream MCP server that ApprovalExecutor will call.
	var toolCalls atomic.Int32
	upstreamMCP := gomcp.NewServer(&gomcp.Implementation{Name: "ha-stub", Version: "1.0"}, nil)
	upstreamMCP.AddTool(&gomcp.Tool{Name: "turn_on", Description: "turn on", InputSchema: map[string]any{"type": "object"}},
		func(_ context.Context, _ *gomcp.CallToolRequest) (*gomcp.CallToolResult, error) {
			toolCalls.Add(1)
			return &gomcp.CallToolResult{Content: []gomcp.Content{&gomcp.TextContent{Text: "turned-on"}}}, nil
		})
	mcpSrv := httptest.NewServer(gomcp.NewStreamableHTTPHandler(func(_ *http.Request) *gomcp.Server { return upstreamMCP }, nil))
	t.Cleanup(mcpSrv.Close)

	// 2. Stub Discord poster + Restate ApprovalObject & ApprovalExecutor on disposable restate-server.
	poster := &stubCardPoster{}
	obj := approvals.NewApprovalObject(nil, "aerial")
	exec := approvals.NewApprovalExecutor(approvals.ExecutorConfig{
		AgentName:  "aerial",
		CardPoster: poster,
		ServerResolver: func() map[string]env.ResolvedMCPServer {
			return map[string]env.ResolvedMCPServer{
				"homeassistant": {
					Name:      "homeassistant",
					ServerURL: mcpSrv.URL,
					Policy:    env.ServerPolicy{UpstreamURL: mcpSrv.URL, EnabledTools: map[string]bool{"turn_on": true}},
				},
			}
		},
	})

	rs := restatetest.Start(t,
		restate.Reflect(obj, restate.WithInactivityTimeout(time.Hour), restate.WithAbortTimeout(time.Hour)),
		restate.Reflect(exec, restate.WithInactivityTimeout(time.Hour), restate.WithAbortTimeout(time.Hour)),
	)

	ingressClient := restateclient.NewRestateIngressClient(rs.IngressURL, "aerial")

	// 3. Wire eri's ApprovalsMCPHandler and interactions.Router against the disposable Restate ingress.
	appCfg := config.NewFromData(&config.ConfigData{
		DataDir:    t.TempDir(),
		AdminUsers: []string{"admin-1"},
		McpServers: config.TargetMcpConfig{
			Discord: map[string]json.RawMessage{
				"homeassistant": json.RawMessage(`{"type":"http","url":"` + mcpSrv.URL + `","enabledTools":["turn_on"]}`),
			},
		},
	})

	mcpHandler := mcp.NewApprovalsMCPHandler(mcp.ApprovalsMCPConfig{
		AgentName:      "aerial",
		Client:         ingressClient,
		ConfigProvider: func() *config.Config { return appCfg },
		DataDir:        t.TempDir(),
	})

	// Stage approval via eri's HTTP MCP endpoint.
	stageBody, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/call",
		"params": map[string]any{
			"name": "stage_approval",
			"arguments": map[string]any{
				"title":           "Turn on porch lights",
				"channel_id":      "1234567890",
				"idempotency_key": "e2e-porch-1",
				"options": []map[string]any{
					{
						"id":    "approve",
						"label": "Approve",
						"style": "success",
						"actions": []map[string]any{
							{"server": "homeassistant", "tool": "turn_on"},
						},
					},
				},
			},
		},
	})
	require.NoError(t, err)
	rec := httptest.NewRecorder()
	mcpHandler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, env.ApprovalsMCPPath, bytes.NewReader(stageBody)))
	require.Equal(t, http.StatusOK, rec.Code)
	require.NotContains(t, rec.Body.String(), `"isError":true`)

	approvalID := approvals.ApprovalIDFromKey("aerial", "e2e-porch-1")
	require.Eventually(t, func() bool {
		poster.mu.Lock()
		defer poster.mu.Unlock()
		return len(poster.posts) == 1 && poster.posts[0].ID == approvalID
	}, 10*time.Second, 50*time.Millisecond)

	// 4. Simulate admin clicking the button via interactions.Router.
	discordSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id":"followup-1"}`))
	}))
	t.Cleanup(discordSrv.Close)

	dg, err := discordgo.New("Bot test-token")
	require.NoError(t, err)
	baseRT := discordSrv.Client().Transport
	dg.Client = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			cloned := req.Clone(req.Context())
			cloned.URL.Scheme = "http"
			cloned.URL.Host = discordSrv.Listener.Addr().String()
			return baseRT.RoundTrip(cloned)
		}),
	}
	t.Cleanup(dg.Client.CloseIdleConnections)

	router := interactions.NewRouter(interactions.InteractionDeps{
		Config:                  appCfg,
		ApprovalChooserProvider: func() interactions.ApprovalChooser { return ingressClient },
	})
	customID, err := approvals.FormatCustomID(approvalID, "approve")
	require.NoError(t, err)

	router.Handle(t.Context(), dg, &discordgo.InteractionCreate{
		Interaction: &discordgo.Interaction{
			ID:    "int-e2e-1",
			AppID: "app-1",
			Token: "tok-1",
			Type:  discordgo.InteractionMessageComponent,
			Member: &discordgo.Member{
				User: &discordgo.User{ID: "admin-1", Username: "alex"},
			},
			Data: discordgo.MessageComponentInteractionData{
				CustomID:      customID,
				ComponentType: discordgo.ButtonComponent,
			},
		},
	})

	// 5. Verify ApprovalExecutor executed the MCP tool and synced the completed card.
	require.Eventually(t, func() bool {
		return toolCalls.Load() == 1 && poster.hasEdit(approvalID, approvals.StatusCompleted)
	}, 15*time.Second, 50*time.Millisecond)
	assert.Equal(t, int32(1), toolCalls.Load())
}
