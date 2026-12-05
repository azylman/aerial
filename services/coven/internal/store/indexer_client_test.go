package store

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIndexerClient_GetTrajectoryContext(t *testing.T) {
	tests := []struct {
		name         string
		threadID     string
		agent        string
		statusCode   int
		body         string
		wantErr      bool
		wantFacts    int
		wantTools    int
		wantStackHit bool
		wantAgent    string
	}{
		{
			name:         "returns facts and tool calls",
			threadID:     "th-1",
			statusCode:   http.StatusOK,
			body:         `{"retrieved_facts":["fact one"],"tool_calls":["tool one","tool two"]}`,
			wantFacts:    1,
			wantTools:    2,
			wantStackHit: true,
		},
		{
			name:         "empty trajectory is not an error",
			threadID:     "th-empty",
			statusCode:   http.StatusOK,
			body:         `{"retrieved_facts":[],"tool_calls":[]}`,
			wantFacts:    0,
			wantTools:    0,
			wantStackHit: true,
		},
		{
			name:       "server error returns error",
			threadID:   "th-1",
			statusCode: http.StatusInternalServerError,
			body:       `oops`,
			wantErr:    true,
		},
		{
			name:       "malformed json returns error",
			threadID:   "th-1",
			statusCode: http.StatusOK,
			body:       `{not json`,
			wantErr:    true,
		},
		{
			name:       "empty thread returns zero value without request",
			threadID:   "   ",
			statusCode: http.StatusOK,
			body:       `{"retrieved_facts":["x"],"tool_calls":["y"]}`,
		},
		{
			name:         "explicit agent overrides default stack in query",
			threadID:     "th-1",
			agent:        "agent-alpha",
			statusCode:   http.StatusOK,
			body:         `{"retrieved_facts":[],"tool_calls":[]}`,
			wantStackHit: true,
			wantAgent:    "agent-alpha",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var hits int
			var gotStack, gotAgent, gotThread string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits++
				gotStack = r.URL.Query().Get("stack")
				gotAgent = r.URL.Query().Get("agent")
				gotThread = r.URL.Path
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			client := NewIndexerClient(srv.URL, "canary", "", srv.Client())
			got, err := client.GetTrajectoryContext(context.Background(), tc.agent, tc.threadID)
			if tc.wantErr {
				require.Error(t, err, "GetTrajectoryContext()")
				return
			}
			require.NoError(t, err, "GetTrajectoryContext()")
			assert.Len(t, got.RetrievedFacts, tc.wantFacts, "RetrievedFacts count")
			assert.Len(t, got.ToolCalls, tc.wantTools, "ToolCalls count")
			expectedAgent := "canary"
			if tc.wantAgent != "" {
				expectedAgent = tc.wantAgent
			}
			assertTrajectoryHits(t, tc.wantStackHit, tc.threadID, hits, gotStack, gotAgent, gotThread, expectedAgent)
		})
	}
}

func assertTrajectoryHits(t *testing.T, wantStackHit bool, threadID string, hits int, gotStack, gotAgent, gotThread, wantAgent string) {
	t.Helper()
	if wantStackHit {
		require.Equal(t, 1, hits, "server hits")
		assert.Equal(t, wantAgent, gotStack, "stack query param (Roles N5 stack filter)")
		assert.Equal(t, wantAgent, gotAgent, "agent query param")
		assert.Contains(t, gotThread, "th-", "request path should contain thread id")
		return
	}
	if strings.TrimSpace(threadID) == "" {
		assert.Zero(t, hits, "empty thread issued requests")
	}
}

func TestIndexerClient_SetMaxSteps(t *testing.T) {
	tests := []struct {
		name string
		set  int
		want string
	}{
		{name: "positive updates limit", set: 7, want: "limit=7"},
		{name: "zero keeps default", set: 0, want: "limit=50"},
		{name: "negative keeps default", set: -3, want: "limit=50"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var gotQuery string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotQuery = r.URL.RawQuery
				_, _ = w.Write([]byte(`{"retrieved_facts":[],"tool_calls":[]}`))
			}))
			defer srv.Close()
			client := NewIndexerClient(srv.URL, "aerial", "", srv.Client())
			client.SetMaxSteps(tc.set)
			_, err := client.GetTrajectoryContext(context.Background(), "aerial", "th-1")
			require.NoError(t, err, "GetTrajectoryContext()")
			assert.Contains(t, gotQuery, tc.want, "query")
		})
	}
	var nilClient *IndexerClient
	nilClient.SetMaxSteps(7)
}

func TestNewIndexerClient_EmptyBaseURL(t *testing.T) {
	client := NewIndexerClient("  ", "aerial", "", nil)
	_, err := client.GetTrajectoryContext(context.Background(), "aerial", "th-1")
	assert.Error(t, err, "GetTrajectoryContext() with empty base URL")
}
