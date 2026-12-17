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
		Timezone:       "America/Los_Angeles",
		EnableGmail:    true,
		EnableCalendar: true,
	})
	assert.Contains(t, prompt, "user@example.com")
	assert.Contains(t, prompt, "assistant@example.com")
	assert.Contains(t, prompt, "<PROACTIVE_PREFERENCES>")
	assert.Contains(t, prompt, "<WATCH_STATE>")
	assert.Contains(t, prompt, "set_watch_state")
	assert.Contains(t, prompt, "get_gmail_thread_content")
	assert.Contains(t, prompt, "no-reply@")
	assert.Contains(t, prompt, "unreadable != free")
	assert.Contains(t, prompt, "NOT a reason to alert")
	assert.Contains(t, prompt, "America/Los_Angeles")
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
			_ = json.NewEncoder(w).Encode(map[string]any{"crons": existing})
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
			assert.Equal(t, true, req.Params.Arguments["silent"])
			if req.Params.Name == "schedule_recurring" {
				assert.Equal(t, "aerial", req.Params.Arguments["agent"])
				existing = append(existing, scheduleSummary{ID: "hb-1", TitlePrefix: inboxHeartbeatTitlePrefix, Silent: true})
			} else {
				assert.NotContains(t, req.Params.Arguments, "agent")
				assert.Equal(t, "hb-1", req.Params.Arguments["schedule_id"])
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
	assert.Equal(t, []string{"schedule_recurring", "update_cron_schedule"}, calledTools)
}

func TestProvisionClusterTelemetryHeartbeat_Create(t *testing.T) {
	t.Parallel()

	var calledTool string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/schedules" {
			_, _ = w.Write([]byte(`{"crons":[]}`))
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
		assert.Equal(t, "aerial", req.Params.Arguments["agent"])
		assert.Equal(t, clusterHeartbeatTitlePrefix, req.Params.Arguments["title_prefix"])
		assert.Equal(t, clusterHeartbeatCron, req.Params.Arguments["cron_expression"])
		assert.Equal(t, true, req.Params.Arguments["silent"])
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"ok"}]}}`))
	}))
	t.Cleanup(srv.Close)

	client := NewClient(srv.URL, writeSAToken(t, "sa-tok"), srv.Client())
	err := client.ProvisionClusterTelemetryHeartbeat(t.Context(), ClusterHeartbeatOptions{
		ChannelID: "123456789012345678",
		Timezone:  "UTC",
	})
	require.NoError(t, err)
	assert.Equal(t, "schedule_recurring", calledTool)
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
		case "list_schedules":
			assert.Equal(t, "event_watch", req.Params.Arguments["type"])
			resp := map[string]any{
				"jsonrpc": "2.0",
				"id":      1,
				"result": map[string]any{
					"structuredContent": map[string]any{
						"event_watches": registered,
					},
					"content": []map[string]any{{"type": "text", "text": "summary"}},
				},
			}
			_ = json.NewEncoder(w).Encode(resp)
		case "watch_event":
			ev, _ := req.Params.Arguments["event_type"].(string)
			src, _ := req.Params.Arguments["source"].(string)
			tgt, _ := req.Params.Arguments["target"].(string)
			addedEvents = append(addedEvents, ev)
			assert.Equal(t, "aerial", req.Params.Arguments["agent"])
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
	assert.ErrorContains(t, client.ProvisionMorningBrief(t.Context(), MorningBriefOptions{}), "channel_id is required")
	assert.ErrorContains(t, client.ProvisionMorningBrief(t.Context(), MorningBriefOptions{ChannelID: "   "}), "channel_id is required")
	assert.ErrorContains(t, client.ProvisionWeekAhead(t.Context(), WeekAheadOptions{}), "channel_id is required")
	assert.ErrorContains(t, client.ProvisionWeekAhead(t.Context(), WeekAheadOptions{ChannelID: "   "}), "channel_id is required")
	assert.ErrorContains(t, client.ProvisionSocialEventWatches(t.Context(), SocialWatchOptions{}), "channel_id is required")
	assert.ErrorContains(t, client.ProvisionSocialEventWatches(t.Context(), SocialWatchOptions{ChannelID: "123", Source: "mastodon", Alias: "a"}), "unsupported social watch source")
	assert.ErrorContains(t, client.ProvisionSocialEventWatches(t.Context(), SocialWatchOptions{ChannelID: "123", Source: "x"}), "alias is required")
	assert.ErrorContains(t, client.ProvisionClusterTelemetryHeartbeat(t.Context(), ClusterHeartbeatOptions{ChannelID: "123"}), "status 500")
	assert.ErrorContains(t, client.ProvisionMorningBrief(t.Context(), MorningBriefOptions{ChannelID: "123"}), "status 500")
	assert.ErrorContains(t, client.ProvisionWeekAhead(t.Context(), WeekAheadOptions{ChannelID: "123"}), "status 500")
	assert.ErrorContains(t, client.ProvisionSocialEventWatches(t.Context(), SocialWatchOptions{ChannelID: "123", Source: "x", Alias: "a"}), "status 500")
}

func TestNewClient_NilHTTPClient(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"crons":[]}`))
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, "", nil)
	got, err := c.fetchSchedules(t.Context())
	require.NoError(t, err)
	assert.Empty(t, got.Crons)
}

func TestWatchAlreadyExists_StructuredMatching(t *testing.T) {
	t.Parallel()

	raw := `{"event_watches":[{"source":"bsky","target":"main","event_type":"post.reply.create"}],"count":1}`
	assert.False(t, watchAlreadyExists("", "bsky", "main", socialEventReply))
	assert.True(t, watchAlreadyExists(raw, "bsky", "main", socialEventReply))
	// Substring "ai" inside "main" must NOT match.
	assert.False(t, watchAlreadyExists(raw, "bsky", "ai", socialEventReply))
	assert.False(t, watchAlreadyExists(raw, "bsky", "main", socialEventDM))
	assert.False(t, watchAlreadyExists("{bad", "bsky", "main", socialEventReply))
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
		{name: "invalid json", body: "{bad", wantErr: "decode haro schedules response"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)

			c := NewClient(srv.URL, filepath.Join(t.TempDir(), "missing"), srv.Client())
			got, err := c.fetchSchedules(t.Context())
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Len(t, got.Crons, tc.wantLen)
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

func TestBuildMorningBriefPrompt(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		opts        MorningBriefOptions
		wantContain []string
		wantAbsent  []string
	}{
		{
			name: "default options",
			opts: MorningBriefOptions{ChannelID: "123"},
			wantContain: []string{
				"Deliver a concise daily morning briefing.",
				"<PROACTIVE_PREFERENCES>",
				"<WATCH_STATE>",
				"get_gmail_thread_content",
				"approvals/list_approvals",
				"configured timezone",
			},
			wantAbsent: []string{"You are "},
		},
		{
			name: "custom assistant name and timezone",
			opts: MorningBriefOptions{
				ChannelID:     "123",
				AssistantName: "  Aerial  ",
				Timezone:      "  America/New_York  ",
			},
			wantContain: []string{
				"You are Aerial. Deliver a concise daily morning briefing.",
				"Localize all times and dates to America/New_York.",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := BuildMorningBriefPrompt(tc.opts)
			for _, sub := range tc.wantContain {
				assert.Contains(t, got, sub)
			}
			for _, sub := range tc.wantAbsent {
				assert.NotContains(t, got, sub)
			}
		})
	}
}

func TestBuildWeekAheadPrompt(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		opts        WeekAheadOptions
		wantContain []string
	}{
		{
			name: "default timezone",
			opts: WeekAheadOptions{ChannelID: "123"},
			wantContain: []string{
				"Stay completely silent if nothing needs prep.",
				"<PROACTIVE_PREFERENCES>",
				"<WATCH_STATE>",
				"set_watch_state",
				"Next 7 days of Google Calendar",
				"Next 14 days of trips",
				"approvals/list_approvals",
				"at most 3 top highlights",
				"configured timezone",
			},
		},
		{
			name: "custom timezone",
			opts: WeekAheadOptions{ChannelID: "123", Timezone: "  America/Los_Angeles  "},
			wantContain: []string{
				"Localize all times and dates to America/Los_Angeles.",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := BuildWeekAheadPrompt(tc.opts)
			for _, sub := range tc.wantContain {
				assert.Contains(t, got, sub)
			}
		})
	}
}

func TestProvisionWeekAhead_CreateAndUpdate(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var existing []scheduleSummary
	var calledTools []string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()

		if r.Method == http.MethodGet && r.URL.Path == "/schedules" {
			_ = json.NewEncoder(w).Encode(map[string]any{"crons": existing})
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
			assert.Equal(t, weekAheadTitlePrefix, req.Params.Arguments["title_prefix"])
			assert.Equal(t, "0 16 * * 0", req.Params.Arguments["cron_expression"])
			assert.Equal(t, "America/Los_Angeles", req.Params.Arguments["timezone"])
			assert.Equal(t, true, req.Params.Arguments["silent"])
			if req.Params.Name == "schedule_recurring" {
				existing = append(existing, scheduleSummary{ID: "wa-1", TitlePrefix: weekAheadTitlePrefix, Silent: true})
			} else {
				assert.Equal(t, "wa-1", req.Params.Arguments["schedule_id"])
			}
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"ok"}]}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)

	client := NewClient(srv.URL, writeSAToken(t, "sa-tok"), srv.Client())
	opts := WeekAheadOptions{
		ChannelID: "123456789012345678",
		Timezone:  "America/Los_Angeles",
	}
	require.NoError(t, client.ProvisionWeekAhead(t.Context(), opts))
	require.NoError(t, client.ProvisionWeekAhead(t.Context(), opts))

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, []string{"schedule_recurring", "update_cron_schedule"}, calledTools)
}

func TestProvisionMorningBrief_IdempotentAndDuplicateAvoidance(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		initialCron    []scheduleSummary
		calls          int
		wantTools      []string
		wantScheduleID string
	}{
		{
			name:           "creates then updates on second call",
			initialCron:    nil,
			calls:          2,
			wantTools:      []string{"schedule_recurring", "update_cron_schedule"},
			wantScheduleID: "cron-created",
		},
		{
			name: "updates existing matching schedule without duplicate",
			initialCron: []scheduleSummary{
				{ID: "cron-other", TitlePrefix: "Weekly Review"},
				{ID: "cron-brief", TitlePrefix: "Morning Brief"},
			},
			calls:          1,
			wantTools:      []string{"update_cron_schedule"},
			wantScheduleID: "cron-brief",
		},
		{
			name: "ignores unrelated schedules and creates morning brief",
			initialCron: []scheduleSummary{
				{ID: "cron-other", TitlePrefix: "Weekly Review"},
			},
			calls:     1,
			wantTools: []string{"schedule_recurring"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var mu sync.Mutex
			existing := append([]scheduleSummary(nil), tc.initialCron...)
			var calledTools []string

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()

				if r.Method == http.MethodGet && r.URL.Path == "/schedules" {
					_ = json.NewEncoder(w).Encode(map[string]any{"crons": existing})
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
					assert.Equal(t, morningBriefTitlePrefix, req.Params.Arguments["title_prefix"])
					assert.Equal(t, morningBriefCron, req.Params.Arguments["cron_expression"])
					assert.Equal(t, "low", req.Params.Arguments["effort"])
					assert.Equal(t, "123456789012345678", req.Params.Arguments["channel_id"])
					assert.Equal(t, "America/Los_Angeles", req.Params.Arguments["timezone"])
					if req.Params.Name == "schedule_recurring" {
						assert.Equal(t, "aerial", req.Params.Arguments["agent"])
						existing = append(existing, scheduleSummary{ID: "cron-created", TitlePrefix: morningBriefTitlePrefix})
					} else {
						assert.NotContains(t, req.Params.Arguments, "agent")
						assert.Equal(t, tc.wantScheduleID, req.Params.Arguments["schedule_id"])
					}
					_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"ok"}]}}`))
					return
				}
				w.WriteHeader(http.StatusNotFound)
			}))
			t.Cleanup(srv.Close)

			client := NewClient(srv.URL, writeSAToken(t, "sa-tok"), srv.Client())
			opts := MorningBriefOptions{
				ChannelID:     "123456789012345678",
				Timezone:      "America/Los_Angeles",
				AssistantName: "Aerial",
			}
			for range tc.calls {
				require.NoError(t, client.ProvisionMorningBrief(t.Context(), opts))
			}

			mu.Lock()
			defer mu.Unlock()
			assert.Equal(t, tc.wantTools, calledTools)
		})
	}
}

func TestDefaultChannelID(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		status    int
		body      string
		want      string
		wantError bool
	}{
		{
			name:   "prefers cluster heartbeat over other silent and non-silent crons",
			status: http.StatusOK,
			body: `{
				"crons":[
					{"id":"hb-1","title_prefix":"Inbox Heartbeat","channel_id":"111111111111111111","silent":true},
					{"id":"hb-2","title_prefix":"Cluster & Telemetry Alert","channel_id":"222222222222222222","silent":true},
					{"id":"cron-1","title_prefix":"Morning Brief","channel_id":"333333333333333333","silent":false}
				]
			}`,
			want: "222222222222222222",
		},
		{
			name:   "falls back to other silent cron when cluster heartbeat missing",
			status: http.StatusOK,
			body: `{
				"crons":[
					{"id":"cron-1","title_prefix":"Morning Brief","channel_id":"333333333333333333","silent":false},
					{"id":"hb-1","title_prefix":"Inbox Heartbeat","channel_id":"111111111111111111","silent":true}
				]
			}`,
			want: "111111111111111111",
		},
		{
			name:   "falls back to non-silent cron when silent crons have no valid snowflake",
			status: http.StatusOK,
			body: `{
				"crons":[
					{"id":"hb-1","title_prefix":"Cluster & Telemetry Alert","channel_id":"invalid","silent":true},
					{"id":"cron-1","title_prefix":"Morning Brief","channel_id":" 333333333333333333 ","silent":false}
				]
			}`,
			want: "333333333333333333",
		},
		{
			name:   "returns empty when no valid snowflake exists",
			status: http.StatusOK,
			body: `{
				"crons":[
					{"id":"hb-1","title_prefix":"Inbox Heartbeat","channel_id":"123","silent":true},
					{"id":"cron-1","title_prefix":"Morning Brief","channel_id":"123456789012345678901","silent":false}
				]
			}`,
			want: "",
		},
		{
			name:   "returns empty on empty schedules",
			status: http.StatusOK,
			body:   `{}`,
			want:   "",
		},
		{
			name:      "propagates fetch error",
			status:    http.StatusInternalServerError,
			body:      `error`,
			wantError: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, http.MethodGet, r.Method)
				assert.Equal(t, "/schedules", r.URL.Path)
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(srv.Close)

			c := NewClient(srv.URL, writeSAToken(t, "sa-tok"), srv.Client())
			got, err := c.DefaultChannelID(t.Context())
			if tc.wantError {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}
