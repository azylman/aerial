package widget

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/services/vanadis-restate/internal/ericlient"
)

// widgetTestNow is the fixed render time for BuildStatusWidgetComponents cases.
var widgetTestNow = time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)

// widgetTestStarted is the build start ten minutes before widgetTestNow.
var widgetTestStarted = widgetTestNow.Add(-10 * time.Minute)

var buildStatusWidgetCases = []struct {
	name           string
	req            ericlient.StatusWidgetRequest
	expectSummary  string
	expectTextSub  string
	forbidTextSubs []string
	// wantComponents and wantRunes pin exact totals when non-zero; otherwise
	// the card must only stay within Discord's 40-component and 4000-rune limits.
	wantComponents int
	wantRunes      int
	wantFolds      []string
}{
	{
		name: "single pr widget suppresses card banner",
		req: ericlient.StatusWidgetRequest{
			ID:        "pr-aerial-100",
			Title:     "Add widget",
			Banner:    "Important note",
			Status:    "running",
			StartedAt: widgetTestStarted,
			Chunks: []ericlient.StatusWidgetChunk{
				{ID: "c1", Title: "Step 1", Status: "running", PRNumber: 100, Repo: "aerial"},
			},
		},
		expectTextSub: "Add widget",
	},
	{
		name: "terminal failed chunk renders error subline on its own row",
		req: ericlient.StatusWidgetRequest{
			ID:        "build-failed-row",
			Title:     "Failed Build",
			Banner:    "Card-level error suppressed",
			Status:    "failed",
			StartedAt: widgetTestStarted,
			Chunks: []ericlient.StatusWidgetChunk{
				{ID: "c1", Title: "Completed step", Status: "completed", ActiveStep: "should be suppressed"},
				{ID: "c2", Title: "Broken step", Status: "failed", Repo: "aerial", ActiveStep: "CI check failed: go test timeout"},
				{ID: "c3", Title: "Cancelled step", Status: "cancelled", ActiveStep: "cancelled subline suppressed"},
			},
		},
		expectTextSub:  "-# CI check failed: go test timeout",
		forbidTextSubs: []string{"should be suppressed", "cancelled subline suppressed"},
	},
	{
		name: "multi-chunk completed build without banner",
		req: ericlient.StatusWidgetRequest{
			ID:        "build-12345",
			Title:     "Multi-chunk build",
			Status:    "completed",
			StartedAt: widgetTestStarted,
			Chunks: []ericlient.StatusWidgetChunk{
				{ID: "c1", Title: "Chunk 1", Status: "completed"},
				{ID: "c2", Title: "Chunk 2", Status: "completed"},
			},
		},
		expectTextSub: "Multi-chunk build",
	},
	{
		name: "build without title and earlier chunk start and action mode",
		req: ericlient.StatusWidgetRequest{
			ID:     "build-empty-title",
			Status: "completed",
			Chunks: []ericlient.StatusWidgetChunk{
				{
					ID:          "c1",
					Title:       "Action chunk",
					Status:      "completed",
					Mode:        "action",
					StartedAt:   widgetTestStarted.Add(-5 * time.Minute),
					CompletedAt: widgetTestStarted.Add(10 * time.Minute),
					ActiveStep:  "Step 1\n\n  \nStep 2",
				},
				{
					ID:          "c2",
					Title:       "Standard chunk",
					Status:      "deployed",
					Repo:        "azylman/mirrormere/sub",
					StartedAt:   widgetTestStarted,
					CompletedAt: widgetTestStarted.Add(20 * time.Minute),
				},
			},
		},
		expectTextSub: "✓ Action chunk · *15m*",
	},
	{
		name: "collapsing build with more than ten chunks",
		req: ericlient.StatusWidgetRequest{
			ID:        "build-many-chunks",
			Title:     "Mega Build",
			Status:    "running",
			StartedAt: widgetTestStarted,
			Chunks:    collapseFixture(15, 9, "merged"),
		},
		expectSummary: "***7/15** earlier chunks completed and merged*",
	},
	{
		name:           "today's 18 chunk card renders unfolded",
		req:            ericlient.StatusWidgetRequest{ID: "build-18", Title: "Eighteen", Status: "running", Chunks: collapseFixture(18, 2, "merged")},
		wantComponents: 24,
	},
	{
		name:           "today's 22 chunk card renders unfolded",
		req:            ericlient.StatusWidgetRequest{ID: "build-22", Title: "Twenty Two", Status: "running", Chunks: collapseFixture(22, 19, "completed")},
		expectSummary:  "***17/22** earlier chunks completed and merged*",
		wantComponents: 16,
	},
	{
		name: "44 chunk build folds pending rows to fit 40 components",
		req: ericlient.StatusWidgetRequest{ID: "build-44", Title: "Sweep", Status: "running", Chunks: slices.Concat(
			stageFixture("done", 6, "completed", 100, "Done"),
			stageFixture("open", 3, "pr_opened", 200, "Open"),
			stageFixture("run", 1, "running", 0, "Run"),
			stageFixture("pend", 34, "pending", 0, "Pending"),
		)},
		expectSummary:  "***4/44** earlier chunks completed and merged*",
		wantComponents: 40,
		wantFolds:      []string{"○ *+18 more pending chunks*"},
	},
	{
		name:           "60 pending chunks with none done",
		req:            ericlient.StatusWidgetRequest{ID: "build-60", Title: "Pending", Status: "running", Chunks: stageFixture("pend", 60, "pending", 0, "Pending")},
		wantComponents: 40,
		wantFolds:      []string{"○ *+27 more pending chunks*"},
	},
	{
		name:           "45 running chunks fold active overflow",
		req:            ericlient.StatusWidgetRequest{ID: "build-45", Title: "Running", Status: "running", Chunks: stageFixture("run", 45, "running", 0, "Run")},
		wantComponents: 40,
		wantFolds:      []string{"▸ *+12 more active chunks*"},
	},
	{
		name: "active overflow folds done and pending stages too",
		req: ericlient.StatusWidgetRequest{ID: "build-53", Title: "Mixed", Status: "running", Chunks: slices.Concat(
			stageFixture("done", 3, "merged", 0, "Done"),
			stageFixture("run", 45, "running", 0, "Run"),
			stageFixture("pend", 5, "pending", 0, "Pending"),
		)},
		expectSummary:  "***1/53** earlier chunks completed and merged*",
		wantComponents: 40,
		wantFolds:      []string{"▸ *+15 more active chunks*", "✓ *+2 more completed chunks*", "○ *+5 more pending chunks*"},
	},
	{
		name:           "long pending titles fold to fit 4000 runes",
		req:            ericlient.StatusWidgetRequest{ID: "build-long", Title: "Long Titles", Status: "running", Chunks: stageFixture("pend", 30, "pending", 0, strings.Repeat("x", 200))},
		wantComponents: 25,
		wantFolds:      []string{"○ *+12 more pending chunks*"},
	},
	{
		name: "long done title folds before active rows",
		req: ericlient.StatusWidgetRequest{ID: "build-long-done", Title: "Long", Status: "running", Chunks: slices.Concat(
			stageFixture("done", 1, "completed", 0, strings.Repeat("d", 3000)),
			stageFixture("run", 1, "running", 0, strings.Repeat("r", 3000)),
		)},
		wantComponents: 9,
		wantFolds:      []string{"✓ *+1 more completed chunks*"},
	},
	{
		name:           "long active titles fold the last active row",
		req:            ericlient.StatusWidgetRequest{ID: "build-long-run", Title: "Long", Status: "running", Chunks: stageFixture("run", 2, "running", 0, strings.Repeat("r", 3000))},
		wantComponents: 9,
		wantFolds:      []string{"▸ *+1 more active chunks*"},
	},
	{
		name:           "oversized header folds every row and stops",
		req:            ericlient.StatusWidgetRequest{ID: "build-huge", Title: strings.Repeat("h", 5000), Status: "running", Chunks: stageFixture("pend", 1, "pending", 0, "Pending")},
		wantComponents: 7,
		wantRunes:      5084,
		wantFolds:      []string{"○ *+1 more pending chunks*"},
	},
}

func TestBuildStatusWidgetComponentsTable(t *testing.T) {
	t.Parallel()
	now := widgetTestNow

	for _, tc := range buildStatusWidgetCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			comps, err := BuildStatusWidgetComponents("azylman", tc.req, now)
			require.NoError(t, err)
			require.Len(t, comps, 1)

			container, ok := comps[0].(*discordgo.Container)
			require.True(t, ok)
			assert.NotNil(t, container.AccentColor)
			assert.NotEmpty(t, container.Components)

			fullText := extractTestComponentsText(comps)
			if tc.req.Banner != "" {
				assert.NotContains(t, fullText, tc.req.Banner)
			}
			if tc.expectSummary != "" {
				assert.Contains(t, fullText, tc.expectSummary)
			}
			if tc.expectTextSub != "" {
				assert.Contains(t, fullText, tc.expectTextSub)
			}
			for _, forbidden := range tc.forbidTextSubs {
				assert.NotContains(t, fullText, forbidden)
			}

			gotComponents, gotRunes := countTestComponents(comps)
			if tc.wantComponents != 0 {
				assert.Equal(t, tc.wantComponents, gotComponents)
			}
			assert.LessOrEqual(t, gotComponents, 40)
			if tc.wantRunes != 0 {
				assert.Equal(t, tc.wantRunes, gotRunes)
			} else {
				assert.LessOrEqual(t, gotRunes, 4000)
			}
			for _, fold := range tc.wantFolds {
				assert.Contains(t, fullText, fold)
			}
			if len(tc.wantFolds) == 0 {
				assert.NotContains(t, fullText, "*+")
			}
		})
	}
}

func TestBuildStatusWidgetComponents_DeployingSapphireAndCustomEmojis(t *testing.T) {
	t.Parallel()
	emojis := progresscard.NewEmojiSet(map[string]string{
		progresscard.BadgeDone:   "<:ae_done:101>",
		progresscard.BadgeDeploy: "<:ae_deploy_v2:102>",
		progresscard.BadgePR:     "<:ae_pr:103>",
	})
	req := ericlient.StatusWidgetRequest{
		ID:     "build-deploy-emojis",
		Title:  "Deploy Card",
		Status: "deploying",
		Chunks: []ericlient.StatusWidgetChunk{
			{ID: "c1", Title: "Merged chunk", Status: "completed", Repo: "aerial"},
			{ID: "c2", Title: "Deploying chunk", Status: "deploying", Repo: "aerial", ActiveStep: "`eri` · starting\n`haro` · healthy"},
			{ID: "c3", Title: "Open PR", Status: "pr_opened", Repo: "aerial", PRNumber: 77},
		},
	}

	comps, err := BuildStatusWidgetComponents("azylman", req, widgetTestNow, emojis)
	require.NoError(t, err)
	require.Len(t, comps, 1)

	container, ok := comps[0].(*discordgo.Container)
	require.True(t, ok)
	require.NotNil(t, container.AccentColor)
	assert.Equal(t, progresscard.ColorDeploying, *container.AccentColor)

	fullText := extractTestComponentsText(comps)
	assert.Contains(t, fullText, "## Deploy Card")
	assert.Contains(t, fullText, "<:ae_done:101>")
	assert.Contains(t, fullText, "<:ae_deploy_v2:102>")
	assert.Contains(t, fullText, "<:ae_pr:103>")
	assert.Contains(t, fullText, "-# `eri` · starting")
	assert.Contains(t, fullText, "-# `haro` · healthy")
}

func TestAccentColorAndStatusBadgeTable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		status     string
		expectHex  int
		expectIcon string
	}{
		{"completed", 0xA6E3A1, progresscard.BadgeDone},
		{"deployed", 0xA6E3A1, progresscard.BadgeDone},
		{"failed", 0xF38BA8, progresscard.BadgeFailed},
		{"ci_failed", 0xF38BA8, progresscard.BadgeFailed},
		{"cancelled", 0xF9E2AF, progresscard.BadgeQueued},
		{"running", 0xCBA6F7, progresscard.BadgeActive},
		{"coding", 0xCBA6F7, progresscard.BadgeActive},
		{"pr_opened", 0xCBA6F7, progresscard.BadgePR},
		{"open", 0xCBA6F7, progresscard.BadgePR},
		{"merged", 0xCBA6F7, progresscard.BadgeDeploy},
		{"synced", 0x89B4FA, progresscard.BadgeDeploy},
		{"deploying", 0x89B4FA, progresscard.BadgeDeploy},
		{"pending", 0xCBA6F7, progresscard.BadgeQueued},
	}

	for _, tc := range tests {
		t.Run(tc.status, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.expectHex, AccentColor(tc.status))
			assert.Equal(t, tc.expectIcon, statusBadge(tc.status))
		})
	}
}

func TestBuildWidgetHeaderTextTable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		req  ericlient.StatusWidgetRequest
		want string
	}{
		{
			name: "build with title omits legacy wrench",
			req:  ericlient.StatusWidgetRequest{ID: "build-123", Title: "Option E Cards"},
			want: "## Option E Cards",
		},
		{
			name: "build without title uses default",
			req:  ericlient.StatusWidgetRequest{ID: "build-123"},
			want: "## Vanadis Build",
		},
		{
			name: "single pr with number omits legacy wrench",
			req: ericlient.StatusWidgetRequest{
				ID:     "pr-1",
				Title:  "Fix bug",
				Chunks: []ericlient.StatusWidgetChunk{{Repo: "aerial", PRNumber: 42}},
			},
			want: "## Pull Request #42 · `aerial`\nFix bug",
		},
		{
			name: "single pr without number omits legacy wrench",
			req: ericlient.StatusWidgetRequest{
				ID:     "pr-2",
				Title:  "Draft PR",
				Chunks: []ericlient.StatusWidgetChunk{{Repo: "mirrormere"}},
			},
			want: "## Pull Request · `mirrormere`\nDraft PR",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, buildWidgetHeaderText(tc.req))
		})
	}
}

type emojiRewriteTransport struct {
	target *url.URL
	base   http.RoundTripper
}

func (rt *emojiRewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	cloned := req.Clone(req.Context())
	cloned.URL.Scheme = rt.target.Scheme
	cloned.URL.Host = rt.target.Host
	cloned.Host = rt.target.Host
	return rt.base.RoundTrip(cloned)
}

type testWidgetPayload struct {
	Components []struct {
		Components []struct {
			Content    string `json:"content"`
			Components []struct {
				Content string `json:"content"`
			} `json:"components"`
			Accessory *struct {
				CustomID string `json:"custom_id"`
				Disabled bool   `json:"disabled"`
				Emoji    *struct {
					Name string `json:"name"`
					ID   string `json:"id"`
				} `json:"emoji"`
			} `json:"accessory"`
		} `json:"components"`
	} `json:"components"`
}

func extractTestWidgetEmojiPayload(payload testWidgetPayload) (contents []string, customID string, disabled bool, brandName, brandID string) {
	for _, c := range payload.Components {
		for _, child := range c.Components {
			if child.Content != "" {
				contents = append(contents, child.Content)
			}
			for _, nested := range child.Components {
				if nested.Content != "" {
					contents = append(contents, nested.Content)
				}
			}
			if child.Accessory != nil && child.Accessory.CustomID == "aerial_brand" {
				customID = child.Accessory.CustomID
				disabled = child.Accessory.Disabled
				if child.Accessory.Emoji != nil {
					brandName = child.Accessory.Emoji.Name
					brandID = child.Accessory.Emoji.ID
				}
			}
		}
	}
	return contents, customID, disabled, brandName, brandID
}

func TestDelivererDeliverStatusWidget_CustomEmojis(t *testing.T) {
	t.Parallel()

	var sentContents []string
	var headerBrandID, headerBrandName, headerCustomID string
	var headerBrandDisabled bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/applications/@me"):
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]string{"id": "9876543210"}))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/applications/9876543210/emojis"):
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
				"items": []map[string]string{
					{"id": "11", "name": "ae_done_v2"},
					{"id": "22", "name": "ae_active_v2"},
					{"id": "33", "name": "ae_pr_v2"},
					{"id": "44", "name": "ae_deploy_v3"},
					{"id": "55", "name": "ae_failed_v2"},
					{"id": "66", "name": "ae_queued_v3"},
					{"id": "77", "name": "ae_brand_v1"},
				},
			}))
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/channels/chan-emoji/messages"):
			var payload testWidgetPayload
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&payload))
			sentContents, headerCustomID, headerBrandDisabled, headerBrandName, headerBrandID = extractTestWidgetEmojiPayload(payload)
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{
				"id":         "msg-emoji-1",
				"channel_id": "chan-emoji",
			}))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	target, err := url.Parse(srv.URL)
	require.NoError(t, err)
	sess, err := discordgo.New("Bot fake-emoji-token")
	require.NoError(t, err)
	sess.Client = &http.Client{
		Transport: &emojiRewriteTransport{target: target, base: srv.Client().Transport},
	}

	d, err := NewDiscordWidgetDeliverer("aerial", "fake-emoji-token", "azylman", nil, "")
	require.NoError(t, err)
	d.session = sess
	d.agentSenders["aerial"] = sess

	msgID, err := d.DeliverStatusWidget(context.Background(), ericlient.StatusWidgetRequest{
		ID:        "build-emoji",
		ChannelID: "chan-emoji",
		Title:     "Emoji Build",
		Status:    "deploying",
		Chunks: []ericlient.StatusWidgetChunk{
			{ID: "c1", Title: "Done step", Status: "completed", Repo: "aerial"},
			{ID: "c2", Title: "Deploy step", Status: "deploying", Repo: "aerial"},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, "msg-emoji-1", msgID)
	joined := strings.Join(sentContents, "\n")
	assert.Contains(t, joined, "## Emoji Build")
	assert.Contains(t, joined, "<:ae_done_v2:11>")
	assert.Contains(t, joined, "<:ae_deploy_v3:44>")
	assert.Equal(t, "aerial_brand", headerCustomID)
	assert.True(t, headerBrandDisabled)
	assert.Equal(t, "ae_brand_v1", headerBrandName)
	assert.Equal(t, "77", headerBrandID)
}

// countTestComponents returns the Discord component total (nested children and
// Section accessories included) and the total TextDisplay runes.
func countTestComponents(comps []discordgo.MessageComponent) (int, int) {
	count, runes := 0, 0
	for _, comp := range comps {
		count++
		switch c := comp.(type) {
		case *discordgo.TextDisplay:
			runes += utf8.RuneCountInString(c.Content)
		case *discordgo.Section:
			n, r := countTestComponents(c.Components)
			count += n
			runes += r
			if c.Accessory != nil {
				count++
			}
		case *discordgo.Container:
			n, r := countTestComponents(c.Components)
			count += n
			runes += r
		}
	}
	return count, runes
}

// stageFixture builds n chunks sharing status and title; PR numbers start at firstPR when non-zero.
func stageFixture(prefix string, n int, status string, firstPR int, title string) []ericlient.StatusWidgetChunk {
	chunks := make([]ericlient.StatusWidgetChunk, 0, n)
	for i := range n {
		pr := 0
		if firstPR > 0 {
			pr = firstPR + i
		}
		chunks = append(chunks, ericlient.StatusWidgetChunk{ID: fmt.Sprintf("%s-%02d", prefix, i), Title: title, Status: status, Repo: "aerial", PRNumber: pr})
	}
	return chunks
}
