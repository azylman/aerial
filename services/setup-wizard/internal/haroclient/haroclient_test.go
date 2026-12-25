package haroclient

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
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
	assert.Contains(t, prompt, "America/Los_Angeles")
	assert.Contains(t, prompt, "Dedicated schedules own renewals/invoices")
	assert.Contains(t, prompt, "stay completely silent and do not post an error or alert")
	assert.Contains(t, prompt, "all configured Google accounts")
	assert.Contains(t, prompt, "plain FYIs rather than staging persistent approval cards")
	assert.NotContains(t, prompt, "trial expirations")
	assert.NotContains(t, prompt, "duplicate bookings")
}

func TestBuildSocialWatchPrompts(t *testing.T) {
	t.Parallel()

	prompts := BuildSocialWatchPrompts("bsky", "main", "@example.bsky.social")
	require.Len(t, prompts, 4)
	assert.Contains(t, prompts[socialEventReply], "stage_approval")
	assert.Contains(t, prompts[socialEventReply], "ttl_seconds: 21600")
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
	var fetchCount int
	type toolCall struct {
		name  string
		title string
		cron  string
	}
	var calls []toolCall

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer sa-tok-123", r.Header.Get("Authorization"))
		mu.Lock()
		defer mu.Unlock()

		if r.Method == http.MethodGet && r.URL.Path == "/schedules" {
			fetchCount++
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
			title, _ := req.Params.Arguments["title_prefix"].(string)
			cron, _ := req.Params.Arguments["cron_expression"].(string)
			calls = append(calls, toolCall{name: req.Params.Name, title: title, cron: cron})
			assert.Equal(t, "low", req.Params.Arguments["effort"])
			assert.Equal(t, true, req.Params.Arguments["silent"])
			if req.Params.Name == "schedule_recurring" {
				assert.Equal(t, "aerial", req.Params.Arguments["agent"])
				existing = append(existing, scheduleSummary{ID: "id-" + title, TitlePrefix: title, Silent: true})
			} else {
				assert.NotContains(t, req.Params.Arguments, "agent")
				assert.Equal(t, "id-"+title, req.Params.Arguments["schedule_id"])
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
	assert.Equal(t, 2, fetchCount)
	wantCreated := []toolCall{
		{name: "schedule_recurring", title: inboxHeartbeatTitlePrefix, cron: inboxHeartbeatCron},
		{name: "schedule_recurring", title: tripPrepTitlePrefix, cron: tripPrepCron},
		{name: "schedule_recurring", title: workFollowThroughTitlePrefix, cron: workFollowThroughCron},
		{name: "schedule_recurring", title: moneyRenewalsTitlePrefix, cron: moneyRenewalsCron},
		{name: "schedule_recurring", title: deliveryTrackingTitlePrefix, cron: deliveryTrackingCron},
		{name: "schedule_recurring", title: mixUpsTitlePrefix, cron: mixUpsCron},
		{name: "update_cron_schedule", title: inboxHeartbeatTitlePrefix, cron: inboxHeartbeatCron},
		{name: "update_cron_schedule", title: tripPrepTitlePrefix, cron: tripPrepCron},
		{name: "update_cron_schedule", title: workFollowThroughTitlePrefix, cron: workFollowThroughCron},
		{name: "update_cron_schedule", title: moneyRenewalsTitlePrefix, cron: moneyRenewalsCron},
		{name: "update_cron_schedule", title: deliveryTrackingTitlePrefix, cron: deliveryTrackingCron},
		{name: "update_cron_schedule", title: mixUpsTitlePrefix, cron: mixUpsCron},
	}
	assert.Equal(t, wantCreated, calls)
}

func TestProvisionInboxHeartbeat_GatingCombinations(t *testing.T) {
	t.Parallel()

	allGoogleTitles := []string{
		inboxHeartbeatTitlePrefix,
		tripPrepTitlePrefix,
		workFollowThroughTitlePrefix,
		moneyRenewalsTitlePrefix,
		deliveryTrackingTitlePrefix,
		mixUpsTitlePrefix,
	}
	tests := []struct {
		name           string
		enableGmail    bool
		enableCalendar bool
		wantTitles     []string
	}{
		{
			name:           "gmail only",
			enableGmail:    true,
			enableCalendar: false,
			wantTitles:     allGoogleTitles,
		},
		{
			name:           "calendar only",
			enableGmail:    false,
			enableCalendar: true,
			wantTitles:     allGoogleTitles,
		},
		{
			name:           "gmail and calendar",
			enableGmail:    true,
			enableCalendar: true,
			wantTitles:     allGoogleTitles,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var mu sync.Mutex
			var fetchCount int
			var titles []string

			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				if r.Method == http.MethodGet && r.URL.Path == "/schedules" {
					fetchCount++
					_, _ = w.Write([]byte(`{"crons":[]}`))
					return
				}
				var req struct {
					Params struct {
						Arguments map[string]any `json:"arguments"`
					} `json:"params"`
				}
				require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
				title, _ := req.Params.Arguments["title_prefix"].(string)
				titles = append(titles, title)
				_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"ok"}]}}`))
			}))
			t.Cleanup(srv.Close)

			client := NewClient(srv.URL, writeSAToken(t, "sa-tok"), srv.Client())
			err := client.ProvisionInboxHeartbeat(t.Context(), GoogleHeartbeatOptions{
				ChannelID:      "123456789012345678",
				Timezone:       "America/Los_Angeles",
				EnableGmail:    tc.enableGmail,
				EnableCalendar: tc.enableCalendar,
			})
			require.NoError(t, err)

			mu.Lock()
			defer mu.Unlock()
			assert.Equal(t, 1, fetchCount)
			assert.Equal(t, tc.wantTitles, titles)
		})
	}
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
	assert.ErrorContains(t, client.ProvisionLovedOnesOccasions(t.Context(), RoutineScheduleOptions{}), "channel_id is required")
	assert.ErrorContains(t, client.ProvisionLovedOnesOccasions(t.Context(), RoutineScheduleOptions{ChannelID: "   "}), "channel_id is required")
	assert.ErrorContains(t, client.ProvisionHouseholdProjects(t.Context(), RoutineScheduleOptions{}), "channel_id is required")
	assert.ErrorContains(t, client.ProvisionHouseholdProjects(t.Context(), RoutineScheduleOptions{ChannelID: "   "}), "channel_id is required")
	assert.ErrorContains(t, client.ProvisionProactiveRoutines(t.Context(), RoutineScheduleOptions{}), "channel_id is required")
	assert.ErrorContains(t, client.ProvisionProactiveRoutines(t.Context(), RoutineScheduleOptions{ChannelID: "   "}), "channel_id is required")
	_, err := client.SeedNewProactiveRoutines(t.Context(), RoutineScheduleOptions{}, nil)
	assert.ErrorContains(t, err, "channel_id is required")
	_, err = client.SeedNewProactiveRoutines(t.Context(), RoutineScheduleOptions{ChannelID: "   "}, nil)
	assert.ErrorContains(t, err, "channel_id is required")
	assert.ErrorContains(t, client.ProvisionSocialEventWatches(t.Context(), SocialWatchOptions{}), "channel_id is required")
	assert.ErrorContains(t, client.ProvisionSocialEventWatches(t.Context(), SocialWatchOptions{ChannelID: "123", Source: "mastodon", Alias: "a"}), "unsupported social watch source")
	assert.ErrorContains(t, client.ProvisionSocialEventWatches(t.Context(), SocialWatchOptions{ChannelID: "123", Source: "x"}), "alias is required")
	assert.ErrorContains(t, client.ProvisionInboxHeartbeat(t.Context(), GoogleHeartbeatOptions{ChannelID: "123", EnableGmail: true}), "status 500")
	assert.ErrorContains(t, client.ProvisionClusterTelemetryHeartbeat(t.Context(), ClusterHeartbeatOptions{ChannelID: "123"}), "status 500")
	assert.ErrorContains(t, client.ProvisionMorningBrief(t.Context(), MorningBriefOptions{ChannelID: "123"}), "status 500")
	assert.ErrorContains(t, client.ProvisionWeekAhead(t.Context(), WeekAheadOptions{ChannelID: "123"}), "status 500")
	assert.ErrorContains(t, client.ProvisionLovedOnesOccasions(t.Context(), RoutineScheduleOptions{ChannelID: "123"}), "status 500")
	assert.ErrorContains(t, client.ProvisionHouseholdProjects(t.Context(), RoutineScheduleOptions{ChannelID: "123"}), "status 500")
	assert.ErrorContains(t, client.ProvisionProactiveRoutines(t.Context(), RoutineScheduleOptions{ChannelID: "123"}), "status 500")
	_, err = client.SeedNewProactiveRoutines(t.Context(), RoutineScheduleOptions{ChannelID: "123"}, nil)
	assert.ErrorContains(t, err, "status 500")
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

	p := BuildInboxCalendarHeartbeatPrompt(GoogleHeartbeatOptions{})
	assert.Contains(t, p, "Check the primary inbox")
	assert.Contains(t, p, "## Gmail Check")
	assert.Contains(t, p, "## Calendar Check")
	assert.Contains(t, p, "all configured Google accounts")
	assert.Contains(t, p, "stay completely silent and do not post an error or alert")

	tp := BuildTripPrepPrompt(GoogleHeartbeatOptions{})
	assert.Contains(t, tp, "Google Calendar and Gmail confirmations")
	assert.Contains(t, tp, "all configured Google accounts")
	assert.Contains(t, tp, "stay completely silent and do not post an error or alert")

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
				"all configured Google accounts",
				"configured timezone",
				"overdue within the last 14 days",
				"skip stale tasks overdue more than 14 days",
			},
			wantAbsent: []string{"You are ", "list_approvals", "pending approvals"},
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
		wantAbsent  []string
	}{
		{
			name: "default timezone",
			opts: WeekAheadOptions{ChannelID: "123"},
			wantContain: []string{
				"configured timezone",
				"silently skip the unavailable Google source",
				"overdue within the last 14 days",
				"skip stale tasks overdue more than 14 days",
			},
			wantAbsent: []string{"list_approvals", "approvals"},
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
			for _, sub := range tc.wantAbsent {
				assert.NotContains(t, got, sub)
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

func TestBuildStandaloneProactivePrompts(t *testing.T) {
	t.Parallel()

	googleOpts := GoogleHeartbeatOptions{
		PrimaryEmail:   "owner@example.com",
		AssistantEmail: "bot@example.com",
		Timezone:       "America/Los_Angeles",
		EnableGmail:    true,
		EnableCalendar: true,
	}

	mixUps := BuildMixUpsPrompt(googleOpts)
	assert.Contains(t, mixUps, "owner@example.com")
	assert.Contains(t, mixUps, "bot@example.com")
	assert.Contains(t, mixUps, "all configured Google accounts")
	assert.Contains(t, mixUps, "stay completely silent and do not post an error or alert")
	assert.Contains(t, mixUps, ">=2 confirming sources")
	assert.Contains(t, mixUps, "approvals/stage_approval")
	assert.Contains(t, mixUps, "Localize all times and dates to America/Los_Angeles.")

	work := BuildWorkFollowThroughPrompt(GoogleHeartbeatOptions{PrimaryEmail: "owner@example.com"})
	assert.Contains(t, work, "`owner@example.com`")
	assert.Contains(t, work, "all configured Google accounts")
	assert.Contains(t, work, "stay completely silent and do not post an error or alert")
	assert.Contains(t, work, ">24h")
	assert.Contains(t, work, ">3d")
	assert.Contains(t, work, "google/send_gmail_message")
	assert.Contains(t, work, "ttl_seconds: 86400")
	assert.Contains(t, work, "no-reply@")

	money := BuildMoneyRenewalsPrompt(GoogleHeartbeatOptions{AssistantEmail: "bot@example.com"})
	assert.Contains(t, money, "`bot@example.com`")
	assert.Contains(t, money, "all configured Google accounts")
	assert.Contains(t, money, "stay completely silent and do not post an error or alert")
	assert.Contains(t, money, "trial expirations")
	assert.Contains(t, money, "unpaid invoices")

	delivery := BuildDeliveryTrackingPrompt(GoogleHeartbeatOptions{})
	assert.Contains(t, delivery, "all configured Google accounts")
	assert.Contains(t, delivery, "stay completely silent and do not post an error or alert")
	assert.Contains(t, delivery, "customs holds")
	assert.Contains(t, delivery, "Suppress normal order confirmations")

	tripBoth := BuildTripPrepPrompt(googleOpts)
	assert.Contains(t, tripBoth, "Google Calendar and Gmail confirmations")
	assert.Contains(t, tripBoth, "all configured Google accounts")
	assert.Contains(t, tripBoth, "stay completely silent and do not post an error or alert")
	assert.Contains(t, tripBoth, "missing halves")
	tripGmail := BuildTripPrepPrompt(GoogleHeartbeatOptions{EnableGmail: true})
	assert.Contains(t, tripGmail, "Query Gmail confirmations")
	tripCal := BuildTripPrepPrompt(GoogleHeartbeatOptions{EnableCalendar: true})
	assert.Contains(t, tripCal, "Query Google Calendar across all configured Google accounts")
	assert.NotContains(t, tripCal, "get_gmail_thread_content")

	lovedOnes := BuildLovedOnesOccasionsPrompt(RoutineScheduleOptions{Timezone: "America/New_York"})
	assert.Contains(t, lovedOnes, "birthdays, anniversaries")
	assert.Contains(t, lovedOnes, "silently skip the unavailable Google source")
	assert.Contains(t, lovedOnes, "Preserve surprises")
	assert.Contains(t, lovedOnes, "14d, 7d, and day-of")
	assert.Contains(t, lovedOnes, "America/New_York")

	household := BuildHouseholdProjectsPrompt(RoutineScheduleOptions{})
	assert.Contains(t, household, "permits, renovations")
	assert.Contains(t, household, "silently skip the unavailable Google source")
	assert.Contains(t, household, "docket")
	assert.Contains(t, household, "vanadis")
	assert.Contains(t, household, "at most 3")
	assert.Contains(t, household, "configured timezone")
}

func TestProvisionProactiveRoutines_CreateAndPreserveExistingGoogle(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	var existing []scheduleSummary
	var fetchCount int
	type toolCall struct {
		name  string
		title string
		cron  string
	}
	var calls []toolCall

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()

		if r.Method == http.MethodGet && r.URL.Path == "/schedules" {
			fetchCount++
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
			title, _ := req.Params.Arguments["title_prefix"].(string)
			cron, _ := req.Params.Arguments["cron_expression"].(string)
			calls = append(calls, toolCall{name: req.Params.Name, title: title, cron: cron})
			assert.Equal(t, true, req.Params.Arguments["silent"])
			if req.Params.Name == "schedule_recurring" {
				existing = append(existing, scheduleSummary{ID: "id-" + title, TitlePrefix: title, Silent: true})
			}
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"ok"}]}}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)

	client := NewClient(srv.URL, writeSAToken(t, "sa-tok"), srv.Client())
	opts := RoutineScheduleOptions{
		ChannelID: "123456789012345678",
		Timezone:  "America/Los_Angeles",
	}

	// First pass creates all 8 standalone silent routines in one fetchSchedules pass.
	require.NoError(t, client.ProvisionProactiveRoutines(t.Context(), opts))
	// Second pass preserves the 6 existing Google-backed routines (no overwrite)
	// and updates only Loved Ones & Occasions and Household Projects.
	require.NoError(t, client.ProvisionProactiveRoutines(t.Context(), opts))

	mu.Lock()
	defer mu.Unlock()
	assert.Equal(t, 2, fetchCount)
	wantCalls := []toolCall{
		{name: "schedule_recurring", title: inboxHeartbeatTitlePrefix, cron: inboxHeartbeatCron},
		{name: "schedule_recurring", title: tripPrepTitlePrefix, cron: tripPrepCron},
		{name: "schedule_recurring", title: workFollowThroughTitlePrefix, cron: workFollowThroughCron},
		{name: "schedule_recurring", title: moneyRenewalsTitlePrefix, cron: moneyRenewalsCron},
		{name: "schedule_recurring", title: deliveryTrackingTitlePrefix, cron: deliveryTrackingCron},
		{name: "schedule_recurring", title: mixUpsTitlePrefix, cron: mixUpsCron},
		{name: "schedule_recurring", title: lovedOnesOccasionsTitlePrefix, cron: lovedOnesOccasionsCron},
		{name: "schedule_recurring", title: householdProjectsTitlePrefix, cron: householdProjectsCron},
		{name: "update_cron_schedule", title: lovedOnesOccasionsTitlePrefix, cron: lovedOnesOccasionsCron},
		{name: "update_cron_schedule", title: householdProjectsTitlePrefix, cron: householdProjectsCron},
	}
	assert.Equal(t, wantCalls, calls)
}

func TestProvisionStandaloneRoutines_CreateAndUpdate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		wantTitle string
		wantCron  string
		household bool
	}{
		{
			name:      "loved ones occasions",
			wantTitle: lovedOnesOccasionsTitlePrefix,
			wantCron:  lovedOnesOccasionsCron,
			household: false,
		},
		{
			name:      "household projects",
			wantTitle: householdProjectsTitlePrefix,
			wantCron:  householdProjectsCron,
			household: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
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
				var req struct {
					Params struct {
						Name      string         `json:"name"`
						Arguments map[string]any `json:"arguments"`
					} `json:"params"`
				}
				require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
				calledTools = append(calledTools, req.Params.Name)
				assert.Equal(t, tc.wantTitle, req.Params.Arguments["title_prefix"])
				assert.Equal(t, tc.wantCron, req.Params.Arguments["cron_expression"])
				assert.Equal(t, "America/Los_Angeles", req.Params.Arguments["timezone"])
				assert.Equal(t, true, req.Params.Arguments["silent"])
				if req.Params.Name == "schedule_recurring" {
					existing = append(existing, scheduleSummary{ID: "sched-1", TitlePrefix: tc.wantTitle, Silent: true})
				} else {
					assert.Equal(t, "sched-1", req.Params.Arguments["schedule_id"])
				}
				_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"ok"}]}}`))
			}))
			t.Cleanup(srv.Close)

			client := NewClient(srv.URL, writeSAToken(t, "sa-tok"), srv.Client())
			opts := RoutineScheduleOptions{
				ChannelID: "123456789012345678",
				Timezone:  "America/Los_Angeles",
			}
			if tc.household {
				require.NoError(t, client.ProvisionHouseholdProjects(t.Context(), opts))
				require.NoError(t, client.ProvisionHouseholdProjects(t.Context(), opts))
			} else {
				require.NoError(t, client.ProvisionLovedOnesOccasions(t.Context(), opts))
				require.NoError(t, client.ProvisionLovedOnesOccasions(t.Context(), opts))
			}

			mu.Lock()
			defer mu.Unlock()
			assert.Equal(t, []string{"schedule_recurring", "update_cron_schedule"}, calledTools)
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

func TestBuiltinProactiveRoutineKeys(t *testing.T) {
	t.Parallel()

	want := []string{
		"delivery_tracking",
		"household_projects",
		"inbox_heartbeat",
		"loved_ones_occasions",
		"mix_ups",
		"money_renewals",
		"trip_prep",
		"work_follow_through",
	}
	got := BuiltinProactiveRoutineKeys()
	assert.Equal(t, want, got)

	// Mutating the returned slice must not affect subsequent calls.
	got[0] = "mutated"
	assert.Equal(t, want, BuiltinProactiveRoutineKeys())
}

func TestSeedNewProactiveRoutines(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		existingCrons []scheduleSummary
		alreadySeeded map[string]bool
		wantCreated   []string
		wantReturned  []string
	}{
		{
			name: "fresh cluster creates all 8 routines",
			wantCreated: []string{
				"Inbox Heartbeat",
				"Trip Prep",
				"Work Follow-Through",
				"Money & Renewals",
				"Delivery Tracking",
				"Mix-Ups & Contradictions",
				"Loved Ones & Occasions",
				"Household Projects",
			},
			wantReturned: []string{
				"inbox_heartbeat",
				"trip_prep",
				"work_follow_through",
				"money_renewals",
				"delivery_tracking",
				"mix_ups",
				"loved_ones_occasions",
				"household_projects",
			},
		},
		{
			name: "partial upgrade preserves existing, skips already-seeded deleted, creates only net-new",
			existingCrons: []scheduleSummary{
				{ID: "cron-1", TitlePrefix: "Inbox Heartbeat", Silent: true},
				{ID: "cron-2", TitlePrefix: "Money & Renewals", Silent: true},
			},
			alreadySeeded: map[string]bool{
				"trip_prep":            true,
				"work_follow_through":  true,
				"loved_ones_occasions": true,
			},
			wantCreated: []string{
				"Delivery Tracking",
				"Mix-Ups & Contradictions",
				"Household Projects",
			},
			wantReturned: []string{
				"inbox_heartbeat",
				"money_renewals",
				"delivery_tracking",
				"mix_ups",
				"household_projects",
			},
		},
		{
			name: "all already seeded is a no-op",
			alreadySeeded: map[string]bool{
				"inbox_heartbeat":      true,
				"trip_prep":            true,
				"work_follow_through":  true,
				"money_renewals":       true,
				"delivery_tracking":    true,
				"mix_ups":              true,
				"loved_ones_occasions": true,
				"household_projects":   true,
			},
			wantCreated:  nil,
			wantReturned: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var (
				mu           sync.Mutex
				created      []string
				updated      []string
				scheduleGets int
			)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				if r.Method == http.MethodGet && r.URL.Path == "/schedules" {
					scheduleGets++
					assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"crons": tc.existingCrons}))
					return
				}
				var req struct {
					Params struct {
						Name      string         `json:"name"`
						Arguments map[string]any `json:"arguments"`
					} `json:"params"`
				}
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
				title, _ := req.Params.Arguments["title_prefix"].(string)
				switch req.Params.Name {
				case "schedule_recurring":
					assert.Equal(t, "123456789012345678", req.Params.Arguments["channel_id"])
					assert.Equal(t, "America/Los_Angeles", req.Params.Arguments["timezone"])
					assert.Equal(t, true, req.Params.Arguments["silent"])
					created = append(created, title)
				case "update_cron_schedule":
					updated = append(updated, title)
				default:
					assert.Failf(t, "unexpected MCP tool call", "%s", req.Params.Name)
				}
				_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"ok"}]}}`))
			}))
			t.Cleanup(srv.Close)

			c := NewClient(srv.URL, writeSAToken(t, "sa-tok"), srv.Client())
			got, err := c.SeedNewProactiveRoutines(t.Context(), RoutineScheduleOptions{
				ChannelID: "123456789012345678",
				Timezone:  "America/Los_Angeles",
			}, tc.alreadySeeded)
			require.NoError(t, err)

			mu.Lock()
			defer mu.Unlock()
			assert.Equal(t, 1, scheduleGets)
			assert.Empty(t, updated)
			assert.Equal(t, tc.wantCreated, created)
			assert.Equal(t, tc.wantReturned, got)
		})
	}
}

func TestSeedNewProactiveRoutines_UpsertError(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/schedules" {
			_, _ = w.Write([]byte(`{"crons":[]}`))
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(srv.Close)

	c := NewClient(srv.URL, writeSAToken(t, "sa-tok"), srv.Client())
	_, err := c.SeedNewProactiveRoutines(t.Context(), RoutineScheduleOptions{
		ChannelID: "123456789012345678",
	}, nil)
	require.Error(t, err)
	assert.ErrorContains(t, err, "status 500")
}

func TestProvisionRoutines_ConcurrentSerialization(t *testing.T) {
	t.Parallel()

	var (
		inFlight    atomic.Int32
		maxInFlight atomic.Int32
		mu          sync.Mutex
		existing    []scheduleSummary
		created     = make(map[string]int)
		updated     = make(map[string]int)
	)

	trackEnter := func() func() {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		return func() {
			inFlight.Add(-1)
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		done := trackEnter()
		defer done()

		mu.Lock()
		defer mu.Unlock()

		if r.Method == http.MethodGet && r.URL.Path == "/schedules" {
			_ = json.NewEncoder(w).Encode(map[string]any{"crons": existing})
			return
		}
		var req struct {
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		title, _ := req.Params.Arguments["title_prefix"].(string)
		switch req.Params.Name {
		case "schedule_recurring":
			created[title]++
			existing = append(existing, scheduleSummary{
				ID:          "id-" + title,
				TitlePrefix: title,
				Silent:      true,
			})
		case "update_cron_schedule":
			updated[title]++
		}
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"ok"}]}}`))
	}))
	t.Cleanup(srv.Close)

	client := NewClient(srv.URL, writeSAToken(t, "sa-tok"), srv.Client())
	const channelID = "123456789012345678"
	const tz = "America/Los_Angeles"

	start := make(chan struct{})
	errCh := make(chan error, 6)
	var wg sync.WaitGroup

	launch := func(fn func() error) {
		wg.Go(func() {
			<-start
			errCh <- fn()
		})
	}

	for range 2 {
		launch(func() error {
			return client.ProvisionInboxHeartbeat(t.Context(), GoogleHeartbeatOptions{
				ChannelID:      channelID,
				Timezone:       tz,
				PrimaryEmail:   "user@example.com",
				EnableGmail:    true,
				EnableCalendar: true,
			})
		})
		launch(func() error {
			return client.ProvisionProactiveRoutines(t.Context(), RoutineScheduleOptions{
				ChannelID: channelID,
				Timezone:  tz,
			})
		})
		launch(func() error {
			_, err := client.SeedNewProactiveRoutines(t.Context(), RoutineScheduleOptions{
				ChannelID: channelID,
				Timezone:  tz,
			}, nil)
			return err
		})
	}

	close(start)
	wg.Wait()
	close(errCh)

	for err := range errCh {
		require.NoError(t, err)
	}

	assert.Equal(t, int32(1), maxInFlight.Load(), "check-then-act provisioning requests must not overlap")

	mu.Lock()
	defer mu.Unlock()
	expectedTitles := []string{
		inboxHeartbeatTitlePrefix,
		tripPrepTitlePrefix,
		workFollowThroughTitlePrefix,
		moneyRenewalsTitlePrefix,
		deliveryTrackingTitlePrefix,
		mixUpsTitlePrefix,
		lovedOnesOccasionsTitlePrefix,
		householdProjectsTitlePrefix,
	}
	assert.Len(t, existing, len(expectedTitles))
	for _, title := range expectedTitles {
		assert.Equal(t, 1, created[title], "expected exactly one schedule_recurring for %q", title)
	}
	assert.NotEmpty(t, updated)
}
