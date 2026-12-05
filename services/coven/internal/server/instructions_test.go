package server

import (
	"context"
	"net/http/httptest"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/coven/internal/config"
)

func TestServerInstructions(t *testing.T) {
	handler := NewToolHandler(&config.Config{}, newTestStore(t), &MockOllamaClient{embedding: testEmbedding(1.0)})
	ts := httptest.NewServer(NewServer(handler, nil).Routes())
	defer ts.Close()

	tests := []struct {
		name     string
		path     string
		wantTool string
	}{
		{"initialize advertises workflow instructions", "/mcp", "supersedes_id"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := mcp.NewClient(&mcp.Implementation{Name: "instructions-test", Version: "1.0.0"}, nil)
			session, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
				Endpoint:             ts.URL + tc.path,
				HTTPClient:           ts.Client(),
				DisableStandaloneSSE: true,
			}, nil)
			require.NoError(t, err, "Connect")
			defer session.Close()

			got := session.InitializeResult().Instructions
			require.NotEmpty(t, got, "instructions")
			require.LessOrEqual(t, len(got), 1024, "instructions length")
			assert.Contains(t, got, tc.wantTool, "instructions missing tool name")
		})
	}
}
