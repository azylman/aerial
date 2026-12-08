package haroclient

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildInboxCalendarHeartbeatPrompt(t *testing.T) {
	t.Parallel()

	prompt := BuildInboxCalendarHeartbeatPrompt(GoogleHeartbeatOptions{
		PrimaryEmail:   "user@example.com",
		AssistantEmail: "assistant@example.com",
		EnableGmail:    true,
		EnableCalendar: true,
	})
	assert.Contains(t, prompt, "<HEARTBEAT_WATERMARK>")
	assert.Contains(t, prompt, "is:unread after:<last_successful_check_unix>")
	assert.Contains(t, prompt, "get_gmail_messages_content_batch")
	assert.Contains(t, prompt, "user@example.com")
	assert.Contains(t, prompt, "assistant@example.com")
	assert.Contains(t, prompt, "48h lookahead")
	assert.Contains(t, prompt, "get_events")
	assert.Contains(t, prompt, "scheduler/schedule_once")
	assert.Contains(t, prompt, "approvals/stage_approval")
}

func TestBuildClusterTelemetryHeartbeatPrompt(t *testing.T) {
	t.Parallel()

	prompt := BuildClusterTelemetryHeartbeatPrompt()
	assert.Contains(t, prompt, "ALERTS{alertstate=\"firing\"}")
	assert.Contains(t, prompt, "_time:2h level:error | stats by (kubernetes.container_name) count() as err_count")
	assert.Contains(t, prompt, "<HEARTBEAT_WATERMARK>")
	assert.Contains(t, prompt, "<Current Check Started At RFC3339>")
}

func TestBuildSocialWatchPrompts(t *testing.T) {
	t.Parallel()

	prompts := BuildSocialWatchPrompts("bsky", "main", "@example.bsky.social")
	require.Len(t, prompts, 4)
	assert.Contains(t, prompts[socialEventReply], "stage_approval")
	assert.Contains(t, prompts[socialEventQuote], "verbatim")
	assert.Contains(t, prompts[socialEventMention], "Never auto-post")
	assert.Contains(t, prompts[socialEventDM], "Never auto-reply")
	assert.NotContains(t, prompts[socialEventDM], "stage_approval")
}

func writeSAToken(t *testing.T, token string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "token")
	require.NoError(t, os.WriteFile(p, []byte(token), 0o600))
	return p
}

func TestProvisionInboxHeartbeat_CreateAndUpdate(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var existing []scheduleSummary
	var calledTools []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer sa-tok-123", r.Header.Get("Authorization"))
		mu.Lock()
		defer mu.Unlock()

		if r.Method == http.MethodGet && r.URL.Path == "/schedules" {
			_ = json.NewEncoder(w).Encode(existing)
			return
		}
		if r.Method == http.MethodPost && r.URL.Path == "/mcp" {
			var req struct {
				Params struct {
					Name      string         `json:"name"`
					Arguments map[string]any `json:"arguments"`
				} `json:"params"`
			}
			require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
			calledTools = append(calledTools, req.Params.Name)
			assert.Equal(t, inboxHeartbeatTitlePrefix, req.Params.Arguments["title_prefix"])
			assert.Equal(t, inboxHeartbeatCron, req.Params.Arguments["cron_expression"])
			assert.Equal(t, "low", req.Params.Arguments["effort"])
			if req.Params.Name == "schedule_heartbeat" {
				existing = append(existing, scheduleSummary{ID: "hb-1", TitlePrefix: inboxHeartbeatTitlePrefix})
			}
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"ok"}]}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)

	client := NewClient(srv.URL, writeSAToken(t, "sa-tok-123"), srv.Client())
	opts := GoogleHeartbeatOptions{
		ChannelID:      "123456789012345678",
		Timezone:       "America/Los_Angeles",
		PrimaryEmail:   "user@example.com",
		EnableGmail:    true,
		EnableCalendar: true,
	}

	require.NoError(t, client.ProvisionInboxHeartbeat(t.Context(), opts))
	require.NoError(t, client.ProvisionInboxHeartbeat(t.Context(), opts))

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{"schedule_heartbeat", "update_heartbeat"}, calledTools)
}

func TestProvisionClusterTelemetryHeartbeat_Create(t *testing.T) {
	t.Parallel()

	var calledTool string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/schedules" {
			_, _ = w.Write([]byte(`{"schedules":[]}`))
			return
		}
		var req struct {
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		calledTool = req.Params.Name
		assert.Equal(t, clusterHeartbeatTitlePrefix, req.Params.Arguments["title_prefix"])
		assert.Equal(t, clusterHeartbeatCron, req.Params.Arguments["cron_expression"])
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"ok"}]}}`))
	}))
	t.Cleanup(srv.Close)

	client := NewClient(srv.URL, writeSAToken(t, "sa-tok"), srv.Client())
	err := client.ProvisionClusterTelemetryHeartbeat(t.Context(), ClusterHeartbeatOptions{
		ChannelID: "123456789012345678",
		Timezone:  "UTC",
	})
	require.NoError(t, err)
	assert.Equal(t, "schedule_heartbeat", calledTool)
}

func TestProvisionSocialEventWatches_Idempotent(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	registered := []eventWatchEntry{
		{Source: "bsky", Target: "main", EventType: socialEventReply},
	}
	var addedEvents []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var req struct {
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		switch req.Params.Name {
		case "list_event_watches":
			raw, marshalErr := json.Marshal(registered)
			assert.NoError(t, marshalErr)
			resp := map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"result": map[string]any{
					"content": []map[string]any{{"type": "text", "text": string(raw)}},
				},
			}
			_ = json.NewEncoder(w).Encode(resp)
		case "watch_event":
			ev, _ := req.Params.Arguments["event_type"].(string)
			src, _ := req.Params.Arguments["source"].(string)
			tgt, _ := req.Params.Arguments["target"].(string)
			addedEvents = append(addedEvents, ev)
			assert.Equal(t, true, req.Params.Arguments["persistent"])
			assert.Equal(t, "low", req.Params.Arguments["effort"])
			registered = append(registered, eventWatchEntry{
				Source:    src,
				Target:    tgt,
				EventType: ev,
			})
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"ok"}]}}`))
		}
	}))
	t.Cleanup(srv.Close)

	client := NewClient(srv.URL, writeSAToken(t, "sa-tok"), srv.Client())
	err := client.ProvisionSocialEventWatches(t.Context(), SocialWatchOptions{
		ChannelID: "123456789012345678",
		Source:    "bsky",
		Alias:     "main",
		Handle:    "@example.bsky.social",
	})
	require.NoError(t, err)

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{socialEventQuote, socialEventMention, socialEventDM}, addedEvents)
}

func TestProvision_ValidationAndErrors(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	client := NewClient(srv.URL, filepath.Join(t.TempDir(), "missing"), srv.Client())

	assert.ErrorContains(t, client.ProvisionInboxHeartbeat(t.Context(), GoogleHeartbeatOptions{}), "channel_id is required")
	assert.ErrorContains(t, client.ProvisionInboxHeartbeat(t.Context(), GoogleHeartbeatOptions{ChannelID: "123"}), "at least one")
	assert.ErrorContains(t, client.ProvisionClusterTelemetryHeartbeat(t.Context(), ClusterHeartbeatOptions{}), "channel_id is required")
	assert.ErrorContains(t, client.ProvisionSocialEventWatches(t.Context(), SocialWatchOptions{}), "channel_id is required")
	assert.ErrorContains(t, client.ProvisionSocialEventWatches(t.Context(), SocialWatchOptions{ChannelID: "123", Source: "mastodon", Alias: "a"}), "unsupported social watch source")
	assert.ErrorContains(t, client.ProvisionSocialEventWatches(t.Context(), SocialWatchOptions{ChannelID: "123", Source: "x"}), "alias is required")
	assert.ErrorContains(t, client.ProvisionClusterTelemetryHeartbeat(t.Context(), ClusterHeartbeatOptions{ChannelID: "123"}), "status 500")
}

func TestNewClient_Defaults(t *testing.T) {
	t.Parallel()

	c := NewClient("", "", nil)
	assert.Equal(t, defaultBaseURL, c.baseURL)
	assert.Equal(t, defaultSATokenPath, c.saTokenPath)
	assert.NotNil(t, c.httpClient)
}

func TestWatchAlreadyExists_Formats(t *testing.T) {
	t.Parallel()

	assert.False(t, watchAlreadyExists("", "bsky", "main", socialEventReply))
	assert.True(t, watchAlreadyExists(`{"watches":[{"source":"bsky","target":"main","event_type":"post.reply.create"}]}`, "bsky", "main", socialEventReply))
	assert.True(t, watchAlreadyExists(`source=bsky target=main event_type=post.reply.create`, "bsky", "main", socialEventReply))
	assert.False(t, watchAlreadyExists(`source=x target=other event_type=dm.received`, "bsky", "main", socialEventReply))
}

func TestCallMCPTool_ErrorResponses(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		status  int
		body    string
		wantErr string
	}{
		{
			name:    "http 502",
			status:  http.StatusBadGateway,
			body:    "bad gateway",
			wantErr: "status 502",
		},
		{
			name:    "invalid json",
			status:  http.StatusOK,
			body:    "{bad",
			wantErr: "decode haro mcp response",
		},
		{
			name:    "rpc error",
			status:  http.StatusOK,
			body:    `{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"denied"}}`,
			wantErr: "haro mcp rpc error: denied",
		},
		{
			name:    "tool isError",
			status:  http.StatusOK,
			body:    `{"jsonrpc":"2.0","id":1,"result":{"isError":true,"content":[{"type":"text","text":"bad args"}]}}`,
			wantErr: "bad args",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)

			c := NewClient(srv.URL, filepath.Join(t.TempDir(), "missing"), srv.Client())
			_, err := c.callMCPTool(t.Context(), "watch_event", map[string]any{})
			require.Error(t, err)
			assert.ErrorContains(t, err, tc.wantErr)
		})
	}
}

func TestListSchedules_Decoding(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		body    string
		wantLen int
		wantErr string
	}{
		{name: "empty body", body: "   ", wantLen: 0},
		{name: "invalid array json", body: "[bad", wantErr: "decode haro schedules"},
		{name: "invalid envelope json", body: "{bad", wantErr: "decode haro schedules envelope"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)

			c := NewClient(srv.URL, filepath.Join(t.TempDir(), "missing"), srv.Client())
			got, err := c.listSchedules(t.Context())
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Len(t, got, tc.wantLen)
		})
	}
}

func TestBuildPrompts_Fallbacks(t *testing.T) {
	t.Parallel()

	p := BuildInboxCalendarHeartbeatPrompt(GoogleHeartbeatOptions{EnableGmail: true})
	assert.Contains(t, p, "Check the primary inbox")

	sp := BuildSocialWatchPrompts("x", "brand", "")
	assert.Contains(t, sp[socialEventReply], "(brand)")
}
