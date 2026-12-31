package progresscard

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFormatDuration(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		d    time.Duration
		want string
	}{
		{name: "negative clamps to zero", d: -5 * time.Second, want: "0s"},
		{name: "zero", d: 0, want: "0s"},
		{name: "rounds sub-second", d: 1400 * time.Millisecond, want: "1s"},
		{name: "seconds only", d: 45 * time.Second, want: "45s"},
		{name: "exact minutes", d: 2 * time.Minute, want: "2m"},
		{name: "minutes and seconds", d: 2*time.Minute + 5*time.Second, want: "2m 5s"},
		{name: "exact hours", d: 1 * time.Hour, want: "1h"},
		{name: "hours and minutes", d: 1*time.Hour + 3*time.Minute + 40*time.Second, want: "1h 3m"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, FormatDuration(tc.d))
		})
	}
}

func TestNormalizeBadge(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		raw   string
		stage Stage
		want  string
	}{
		{name: "canonical done", raw: "done", stage: StagePending, want: BadgeDone},
		{name: "legacy checkmark", raw: "✅", stage: StagePending, want: BadgeDone},
		{name: "legacy bolt", raw: "⚡", stage: StagePending, want: BadgeActive},
		{name: "legacy hammer", raw: "🔨", stage: StagePending, want: BadgeActive},
		{name: "legacy eyes", raw: "👀", stage: StagePending, want: BadgePR},
		{name: "legacy merge", raw: "🔀", stage: StagePending, want: BadgeDeploy},
		{name: "legacy refresh", raw: "🔄", stage: StagePending, want: BadgeDeploy},
		{name: "legacy rocket", raw: "🚀", stage: StagePending, want: BadgeDeploy},
		{name: "legacy cross", raw: "❌", stage: StagePending, want: BadgeFailed},
		{name: "canonical cancelled", raw: "cancelled", stage: StagePending, want: BadgeCancelled},
		{name: "us spelling canceled", raw: "canceled", stage: StagePending, want: BadgeCancelled},
		{name: "unicode dash", raw: "−", stage: StagePending, want: BadgeCancelled},
		{name: "legacy hourglass", raw: "⏳", stage: StageDone, want: BadgeQueued},
		{name: "empty defaults to done", raw: "", stage: StageDone, want: BadgeDone},
		{name: "empty defaults to active", raw: "", stage: StageInProgress, want: BadgeActive},
		{name: "empty defaults to failed", raw: "", stage: StageFailed, want: BadgeFailed},
		{name: "empty defaults to queued", raw: "", stage: StagePending, want: BadgeQueued},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, NormalizeBadge(tc.raw, tc.stage))
		})
	}
}

func TestBadgeAndAccentColorForStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		status    string
		wantBadge string
		wantColor int
	}{
		{name: "deploying", status: "deploying", wantBadge: BadgeDeploy, wantColor: ColorDeploying},
		{name: "synced", status: "synced", wantBadge: BadgeDeploy, wantColor: ColorDeploying},
		{name: "deployed", status: "deployed", wantBadge: BadgeDone, wantColor: ColorDone},
		{name: "completed", status: "completed", wantBadge: BadgeDone, wantColor: ColorDone},
		{name: "success", status: "success", wantBadge: BadgeDone, wantColor: ColorDone},
		{name: "green", status: "green", wantBadge: BadgeDone, wantColor: ColorDone},
		{name: "pr_open", status: "pr_open", wantBadge: BadgePR, wantColor: ColorActive},
		{name: "failed", status: "failed", wantBadge: BadgeFailed, wantColor: ColorError},
		{name: "ci_failed", status: "ci_failed", wantBadge: BadgeFailed, wantColor: ColorError},
		{name: "deploy_failed", status: "deploy_failed", wantBadge: BadgeFailed, wantColor: ColorError},
		{name: "conflict", status: "conflict", wantBadge: BadgeFailed, wantColor: ColorError},
		{name: "closed", status: "closed", wantBadge: BadgeFailed, wantColor: ColorError},
		{name: "error", status: "error", wantBadge: BadgeFailed, wantColor: ColorError},
		{name: "cancelled_error", status: "cancelled_error", wantBadge: BadgeFailed, wantColor: ColorError},
		{name: "paused", status: "paused", wantBadge: BadgeQueued, wantColor: ColorWarning},
		{name: "stalled", status: "stalled", wantBadge: BadgeQueued, wantColor: ColorWarning},
		{name: "cancelled", status: "cancelled", wantBadge: BadgeCancelled, wantColor: ColorCancelled},
		{name: "canceled", status: "canceled", wantBadge: BadgeCancelled, wantColor: ColorCancelled},
		{name: "running", status: "running", wantBadge: BadgeActive, wantColor: ColorActive},
		{name: "unknown", status: "queued", wantBadge: BadgeQueued, wantColor: ColorActive},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.wantBadge, BadgeForStatus(tc.status))
			assert.Equal(t, tc.wantColor, AccentColorForStatus(tc.status))
		})
	}
}

func TestNormalizeHeader(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty", in: "   ", want: ""},
		{name: "heading with wrench", in: "### 🛠️ Build", want: "### Build"},
		{name: "heading with bolt", in: "### ⚡ Working", want: "### Working"},
		{name: "heading with check", in: "### ✅ Done", want: "### Done"},
		{name: "heading with cross", in: "### ❌ Failed", want: "### Failed"},
		{name: "heading with flag", in: "## 🏁 Finished", want: "## Finished"},
		{name: "heading with custom emoji", in: "### <:ae_active_v2:123456> Build Title", want: "### Build Title"},
		{name: "heading with animated custom emoji", in: "### <a:ae_spin:999> Build Title", want: "### Build Title"},
		{name: "heading with unicode fallback glyph", in: "### ▸ Build Title", want: "### Build Title"},
		{name: "heading with deploy down arrow", in: "### ↓ Deploying", want: "### Deploying"},
		{name: "heading with check glyph", in: "### ✓ Completed", want: "### Completed"},
		{name: "heading with cancelled dash", in: "### − Cancelled", want: "### Cancelled"},
		{name: "plain text with wrench", in: "🛠️ Build", want: "Build"},
		{name: "already clean", in: "### Option E Build", want: "### Option E Build"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, NormalizeHeader(tc.in))
		})
	}
}

func TestCleanSubLines_StripsLegacyEmojisAndBrailleIndent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{
			name: "strips legacy cartoon emojis and braille blanks",
			in: []string{
				"-# \u2800\u2800\u2800⚡ Executing `go test`...",
				"💭 Thinking...",
				"✍️ Generating response...",
				"✅ eri deployed\n🔄 vanadis rolling out\n⏳ haro queued",
				"❌ build failed",
				"🚀 deploying",
				"🔨 building",
				"🛠️ configuring",
				"👀 in review",
				"⚠️ retrying",
			},
			want: []string{
				"Executing `go test`...",
				"Thinking...",
				"Generating response...",
				"eri deployed",
				"vanadis rolling out",
				"haro queued",
				"build failed",
				"deploying",
				"building",
				"configuring",
				"in review",
				"retrying",
			},
		},
		{
			name: "drops empty lines after stripping",
			in:   []string{"-# \u2800\u2800\u2800⚡   ", "   "},
			want: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, cleanSubLines(tc.in))
		})
	}
}

func makeTestSteps(stage Stage, count int, text string) []Step {
	steps := make([]Step, 0, count)
	for i := range count {
		steps = append(steps, Step{Stage: stage, Label: fmt.Sprintf("%s %d", text, i+1)})
	}
	return steps
}

func extractTestTexts(comps []discordgo.MessageComponent) []string {
	var out []string
	for _, c := range comps {
		switch v := c.(type) {
		case *discordgo.TextDisplay:
			out = append(out, v.Content)
		case *discordgo.Section:
			out = append(out, extractTestTexts(v.Components)...)
		case *discordgo.Container:
			out = append(out, extractTestTexts(v.Components)...)
		}
	}
	return out
}

func countTestTree(comps []discordgo.MessageComponent) (int, int) {
	count, runes := 0, 0
	for _, c := range comps {
		count++
		switch v := c.(type) {
		case *discordgo.TextDisplay:
			runes += utf8.RuneCountInString(v.Content)
		case *discordgo.Section:
			n, r := countTestTree(v.Components)
			count += n
			runes += r
			if v.Accessory != nil {
				count++
			}
		case *discordgo.Container:
			n, r := countTestTree(v.Components)
			count += n
			runes += r
		}
	}
	return count, runes
}

func TestStageJSON(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		stage     Stage
		wantJSON  string
		rawInput  string
		wantErr   bool
		wantStage Stage
	}{
		{name: "done", stage: StageDone, wantJSON: `"done"`, rawInput: `"done"`, wantStage: StageDone},
		{name: "in_progress", stage: StageInProgress, wantJSON: `"in_progress"`, rawInput: `"in_progress"`, wantStage: StageInProgress},
		{name: "pending", stage: StagePending, wantJSON: `"pending"`, rawInput: `"pending"`, wantStage: StagePending},
		{name: "failed", stage: StageFailed, wantJSON: `"failed"`, rawInput: `"failed"`, wantStage: StageFailed},
		{name: "invalid", stage: StagePending, wantJSON: `"pending"`, rawInput: `"bogus"`, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			b, err := json.Marshal(tc.stage)
			require.NoError(t, err)
			assert.Equal(t, tc.wantJSON, string(b))

			var got Stage
			uErr := json.Unmarshal([]byte(tc.rawInput), &got)
			if tc.wantErr {
				assert.Error(t, uErr)
				return
			}
			require.NoError(t, uErr)
			assert.Equal(t, tc.wantStage, got)
		})
	}
}

func TestStepUnmarshalJSON(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		initial  Step
		raw      string
		wantStep Step
		wantErr  bool
	}{
		{
			name:    "legacy string rejected",
			raw:     `"Inspect schema"`,
			wantErr: true,
		},
		{
			name:     "structured object decodes all fields",
			raw:      `{"stage":"in_progress","tag":"aerial","label":"Run tests"}`,
			wantStep: Step{Stage: StageInProgress, Tag: "aerial", Label: "Run tests"},
		},
		{
			name:     "null leaves existing value unchanged",
			initial:  Step{Stage: StagePending, Label: "Existing"},
			raw:      `null`,
			wantStep: Step{Stage: StagePending, Label: "Existing"},
		},
		{
			name:    "invalid type fails",
			raw:     `123`,
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := tc.initial
			err := json.Unmarshal([]byte(tc.raw), &got)
			if tc.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantStep, got)
		})
	}
}

func TestRender_AssemblyAndSections(t *testing.T) {
	t.Parallel()

	started := time.Unix(1795082400, 0).UTC()
	now := started.Add(10 * time.Minute)
	stepDoneStart := started.Add(1 * time.Minute)
	stepDoneEnd := started.Add(3*time.Minute + 15*time.Second)

	customEmojis := NewEmojiSet(map[string]string{
		BadgeDone:   "<:ae_done:101>",
		BadgeActive: "<:ae_active:102>",
		BadgePR:     "<:ae_pr:103>",
		BadgeDeploy: "<:ae_deploy_v2:104>",
		BadgeFailed: "<:ae_failed:105>",
		BadgeQueued: "<:ae_queued:106>",
	})

	tests := []struct {
		name           string
		card           Card
		wantID         int
		wantColor      int
		wantTexts      []string
		wantSeparators int
		wantSectionIdx int
		wantLinkLabel  string
		wantLinkURL    string
	}{
		{
			name: "minimal card with header, single separator, and unified footer",
			card: Card{
				AccentColor: ColorActive,
				Header:      "## ⚡ Working",
				Now:         now,
			},
			wantID:         0,
			wantColor:      ColorActive,
			wantTexts:      []string{"## Working", fmt.Sprintf("-# Updated <t:%d:R>", now.Unix())},
			wantSeparators: 1,
			wantSectionIdx: -1,
		},
		{
			name: "full card with Option E layout, custom emojis, tags, sublines, collapsed count, and link row",
			card: Card{
				ContainerID:        900101,
				AccentColor:        ColorDone,
				Header:             "## 🛠️ Full Card",
				Banner:             "  Transient alert  ",
				Summary:            "2 earlier chunks completed",
				CollapsedDoneCount: 2,
				Emojis:             customEmojis,
				Steps: []Step{
					{Stage: StageDone, Label: "Inspect context", StartedAt: stepDoneStart, CompletedAt: stepDoneEnd},
					{
						Stage:     StageInProgress,
						Badge:     "👀",
						Tag:       "aerial",
						Label:     "Second step",
						StartedAt: started.Add(4 * time.Minute),
						SubLines:  []string{"-# ↳ Running tests\n↳ Checking lint"},
						LinkLabel: "PR #42 ↗",
						LinkURL:   "https://github.com/azylman/aerial/pull/42",
					},
					{Stage: StagePending, Label: "Third step"},
				},
				StartedAt: started,
				Now:       now,
			},
			wantID:         900101,
			wantColor:      ColorDone,
			wantSeparators: 2,
			wantTexts: []string{
				"## Full Card",
				"-# In progress · 3 of 5 done",
				"2 earlier chunks completed",
				"<:ae_done:101> Inspect context · *2m 15s*",
				fmt.Sprintf("<:ae_pr:103> **Second step** `aerial`\n-# Running tests\n-# Checking lint · started <t:%d:R>", started.Add(4*time.Minute).Unix()),
				"<:ae_queued:106> Third step",
				fmt.Sprintf("-# Started <t:%d:R> · Updated <t:%d:R>", started.Unix(), now.Unix()),
			},
			wantSectionIdx: 4,
			wantLinkLabel:  "PR #42 ↗",
			wantLinkURL:    "https://github.com/azylman/aerial/pull/42",
		},
		{
			name: "finalized card renders duration footer, failed summary, and unicode fallback",
			card: Card{
				AccentColor: ColorError,
				Header:      "## ❌ Interrupted",
				Steps: []Step{
					{Stage: StageFailed, Label: "Deploy failed", StartedAt: started, CompletedAt: started.Add(90 * time.Second)},
				},
				StartedAt:   started,
				CompletedAt: now,
				Now:         now.Add(5 * time.Minute),
				Finalized:   true,
			},
			wantID:         0,
			wantColor:      ColorError,
			wantSeparators: 2,
			wantTexts: []string{
				"## Interrupted",
				"-# Done · 0 of 1 completed · 1 failed",
				"✕ **Deploy failed** · *1m 30s*",
				fmt.Sprintf("-# Started <t:%d:R> · Duration 10m", started.Unix()),
			},
			wantSectionIdx: -1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			comps := Render(tc.card)
			require.Len(t, comps, 1)

			container, ok := comps[0].(*discordgo.Container)
			require.True(t, ok)
			assert.Equal(t, tc.wantID, container.ID)
			require.NotNil(t, container.AccentColor)
			assert.Equal(t, tc.wantColor, *container.AccentColor)
			assert.Equal(t, tc.wantTexts, extractTestTexts(comps))

			assertHeaderThumbnail(t, container, "https://azylman.github.io/aerial/icon-192.png?v=2")

			sepCount := 0
			for _, c := range container.Components {
				if _, isSep := c.(*discordgo.Separator); isSep {
					sepCount++
				}
			}
			assert.Equal(t, tc.wantSeparators, sepCount)

			if tc.wantSectionIdx >= 0 {
				assertStepLinkButton(t, container, tc.wantSectionIdx, tc.wantLinkLabel, tc.wantLinkURL)
			}
		})
	}
}

func TestFormatStatusSummary_Cancelled(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		card Card
		want string
	}{
		{
			name: "finalized cancelled without failed steps",
			card: Card{
				AccentColor: ColorCancelled,
				Finalized:   true,
				Steps: []Step{
					{Stage: StageDone, Label: "First chunk"},
					{Stage: StagePending, Label: "Second chunk"},
					{Stage: StagePending, Label: "Third chunk"},
				},
			},
			want: "-# Cancelled · 1 of 3 completed",
		},
		{
			name: "finalized cancelled with failed steps",
			card: Card{
				AccentColor: ColorCancelled,
				Finalized:   true,
				Steps: []Step{
					{Stage: StageDone, Label: "First chunk"},
					{Stage: StageFailed, Label: "Second chunk"},
					{Stage: StagePending, Label: "Third chunk"},
				},
			},
			want: "-# Cancelled · 1 of 3 completed · 1 failed",
		},
		{
			name: "unfinalized cancelled accent stays in progress",
			card: Card{
				AccentColor: ColorCancelled,
				Finalized:   false,
				Steps: []Step{
					{Stage: StageDone, Label: "First chunk"},
					{Stage: StagePending, Label: "Second chunk"},
					{Stage: StagePending, Label: "Third chunk"},
				},
			},
			want: "-# In progress · 1 of 3 done",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, formatStatusSummary(tc.card))
		})
	}
}

func assertStepLinkButton(t *testing.T, container *discordgo.Container, idx int, wantLabel, wantURL string) {
	t.Helper()
	sec, ok := container.Components[idx].(*discordgo.Section)
	require.True(t, ok)
	btn, ok := sec.Accessory.(*discordgo.Button)
	require.True(t, ok)
	assert.Equal(t, discordgo.LinkButton, btn.Style)
	assert.Equal(t, wantLabel, btn.Label)
	assert.Equal(t, wantURL, btn.URL)
}

func assertHeaderThumbnail(t *testing.T, container *discordgo.Container, wantURL string) {
	t.Helper()
	headerSec, ok := container.Components[0].(*discordgo.Section)
	require.True(t, ok, "header must render as a Section with Thumbnail accessory")
	thumb, ok := headerSec.Accessory.(*discordgo.Thumbnail)
	require.True(t, ok, "header Section accessory must be a Thumbnail")
	assert.Equal(t, wantURL, thumb.Media.URL)
	require.NotNil(t, thumb.Description)
	assert.Equal(t, "Aerial", *thumb.Description)
}

func TestRender_CustomThumbnailURL(t *testing.T) {
	t.Parallel()

	now := time.Unix(1795082400, 0).UTC()
	comps := Render(Card{
		AccentColor:  ColorActive,
		Header:       "### Custom Icon",
		ThumbnailURL: "https://example.com/custom.png",
		Now:          now,
	})
	require.Len(t, comps, 1)
	container, ok := comps[0].(*discordgo.Container)
	require.True(t, ok)
	assertHeaderThumbnail(t, container, "https://example.com/custom.png")
}

func TestRender_OverflowFolding(t *testing.T) {
	t.Parallel()

	now := time.Unix(1795082400, 0).UTC()
	mixedSteps := make([]Step, 0, 56)
	mixedSteps = append(mixedSteps, makeTestSteps(StageDone, 3, "Done")...)
	mixedSteps = append(mixedSteps, makeTestSteps(StageInProgress, 45, "Run")...)
	mixedSteps = append(mixedSteps, makeTestSteps(StageFailed, 3, "Fail")...)
	mixedSteps = append(mixedSteps, makeTestSteps(StagePending, 5, "Pend")...)

	runePrioritySteps := []Step{
		{Stage: StageDone, Label: strings.Repeat("d", 3000)},
		{Stage: StageFailed, Label: strings.Repeat("f", 3000)},
	}

	tests := []struct {
		name           string
		card           Card
		wantComponents int
		maxRunes       int
		wantFolds      []string
	}{
		{
			name: "60 pending steps fold to 40 components",
			card: Card{
				AccentColor: ColorActive,
				Header:      "### Pending",
				Steps:       makeTestSteps(StagePending, 60, "Pend"),
				Now:         now,
			},
			wantComponents: 40,
			maxRunes:       MaxTextRunes,
			wantFolds:      []string{"○ *+29 more pending chunks*"},
		},
		{
			name: "unknown stage steps normalize to pending on overflow",
			card: Card{
				AccentColor: ColorActive,
				Header:      "### Unknown",
				Steps:       makeTestSteps(Stage(99), 45, "Unknown"),
				Now:         now,
			},
			wantComponents: 40,
			maxRunes:       MaxTextRunes,
			wantFolds:      []string{"○ *+14 more pending chunks*"},
		},
		{
			name: "mixed stage overflow folds active failed done and pending",
			card: Card{
				AccentColor: ColorActive,
				Header:      "### Mixed",
				Steps:       mixedSteps,
				Now:         now,
			},
			wantComponents: 40,
			maxRunes:       MaxTextRunes,
			wantFolds:      []string{"▸ *+17 more active chunks*", "✕ *+3 more failed chunks*", "✓ *+3 more completed chunks*", "○ *+5 more pending chunks*"},
		},
		{
			name: "rune overflow drops done before failed",
			card: Card{
				AccentColor: ColorActive,
				Header:      "### Runes",
				Steps:       runePrioritySteps,
				Now:         now,
			},
			wantComponents: 10,
			maxRunes:       MaxTextRunes,
			wantFolds:      []string{"✓ *+1 more completed chunks*"},
		},
		{
			name: "20 steps render compactly without inter-row separators or folding",
			card: Card{
				AccentColor: ColorActive,
				Header:      "### Near Cap",
				Steps:       makeTestSteps(StagePending, 20, "Pend"),
				Now:         now,
			},
			wantComponents: 28,
			maxRunes:       MaxTextRunes,
		},
		{
			name: "oversized header folds every step and stops safely",
			card: Card{
				AccentColor: ColorError,
				Header:      strings.Repeat("h", 4500),
				Steps:       makeTestSteps(StagePending, 1, "Pend"),
				Now:         now,
			},
			wantComponents: 9,
			maxRunes:       4650,
			wantFolds:      []string{"○ *+1 more pending chunks*"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			comps := Render(tc.card)
			gotComponents, gotRunes := countTestTree(comps)
			assert.Equal(t, tc.wantComponents, gotComponents)
			assert.LessOrEqual(t, gotRunes, tc.maxRunes)

			joined := strings.Join(extractTestTexts(comps), "\n")
			for _, fold := range tc.wantFolds {
				assert.Contains(t, joined, fold)
			}
		})
	}
}

func TestRender_CompletedFoldOrderedToTop(t *testing.T) {
	t.Parallel()

	now := time.Unix(1795082400, 0).UTC()
	interleaved := make([]Step, 0, 56)
	interleaved = append(interleaved, makeTestSteps(StageDone, 3, "EarlyDone")...)
	interleaved = append(interleaved, makeTestSteps(StageInProgress, 10, "Active")...)
	interleaved = append(interleaved, makeTestSteps(StageDone, 25, "LateDone")...)
	interleaved = append(interleaved, makeTestSteps(StagePending, 18, "Pend")...)

	bothOverflow := make([]Step, 0, 56)
	bothOverflow = append(bothOverflow, makeTestSteps(StageDone, 10, "Done")...)
	bothOverflow = append(bothOverflow, makeTestSteps(StageInProgress, 10, "Active")...)
	bothOverflow = append(bothOverflow, makeTestSteps(StagePending, 30, "Pend")...)

	allDoneFolded := make([]Step, 0, 56)
	allDoneFolded = append(allDoneFolded, makeTestSteps(StageInProgress, 40, "Active")...)
	allDoneFolded = append(allDoneFolded, makeTestSteps(StageDone, 6, "Done")...)
	allDoneFolded = append(allDoneFolded, makeTestSteps(StagePending, 10, "Pend")...)

	tests := []struct {
		name          string
		steps         []Step
		wantFirstBody string
		wantLastBody  string
	}{
		{
			name:          "done steps collapse before pending so future chunks stay visible",
			steps:         interleaved,
			wantFirstBody: "✓ *+25 more completed chunks*",
			wantLastBody:  "○ Pend 18",
		},
		{
			name:          "when both pending and done overflow completed fold stays at top and pending fold at bottom",
			steps:         bothOverflow,
			wantFirstBody: "✓ *+10 more completed chunks*",
			wantLastBody:  "○ *+10 more pending chunks*",
		},
		{
			name:          "fully folded done steps still place completed fold at top",
			steps:         allDoneFolded,
			wantFirstBody: "✓ *+6 more completed chunks*",
			wantLastBody:  "○ *+10 more pending chunks*",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			comps := Render(Card{
				AccentColor: ColorActive,
				Header:      "### Ordered Fold",
				Steps:       tc.steps,
				Now:         now,
			})
			texts := extractTestTexts(comps)
			require.GreaterOrEqual(t, len(texts), 5)
			// texts[0] = header, texts[1] = status summary, texts[2] = first body row,
			// texts[len-2] = last body row, texts[len-1] = footer.
			assert.Equal(t, tc.wantFirstBody, texts[2])
			assert.Equal(t, tc.wantLastBody, texts[len(texts)-2])
		})
	}
}

func TestRender_CompletedFoldsOldestFirstToShowPending(t *testing.T) {
	t.Parallel()

	now := time.Unix(1795082400, 0).UTC()
	// 15 completed PR steps (3 components each = 45 > 32 available) + 1 active + 4 pending.
	steps := make([]Step, 0, 20)
	for i := range 15 {
		steps = append(steps, Step{
			Stage:     StageDone,
			Label:     fmt.Sprintf("Done %d", i+1),
			LinkLabel: fmt.Sprintf("PR #%d ↗", i+1),
			LinkURL:   fmt.Sprintf("https://github.com/azylman/aerial/pull/%d", i+1),
		})
	}
	steps = append(steps, Step{Stage: StageInProgress, Label: "Active 1"})
	steps = append(steps, makeTestSteps(StagePending, 4, "Future")...)

	comps := Render(Card{
		AccentColor: ColorActive,
		Header:      "### Build Overflow",
		Steps:       steps,
		Now:         now,
	})

	gotComponents, gotRunes := countTestTree(comps)
	assert.LessOrEqual(t, gotComponents, MaxComponents)
	assert.LessOrEqual(t, gotRunes, MaxTextRunes)

	joined := strings.Join(extractTestTexts(comps), "\n")
	// All 4 pending chunks and the active chunk must remain visible.
	assert.Contains(t, joined, "▸ **Active 1**")
	for i := 1; i <= 4; i++ {
		assert.Contains(t, joined, fmt.Sprintf("○ Future %d", i))
	}
	assert.NotContains(t, joined, "more pending chunks")
	// Oldest completed chunks collapse first; most recent completed chunks stay visible.
	assert.Contains(t, joined, "✓ *+7 more completed chunks*")
	assert.NotContains(t, joined, "Done 1\n")
	assert.Contains(t, joined, "✓ Done 15")
	assert.Contains(t, joined, "✓ Done 8")
}

func TestRender_RuneOverflowDropsOldestDoneBeforePending(t *testing.T) {
	t.Parallel()

	now := time.Unix(1795082400, 0).UTC()
	steps := []Step{
		{Stage: StageDone, Label: "OldDone " + strings.Repeat("a", 1800)},
		{Stage: StageDone, Label: "NewDone " + strings.Repeat("b", 1200)},
		{Stage: StagePending, Label: "Future " + strings.Repeat("c", 1800)},
	}

	comps := Render(Card{
		AccentColor: ColorActive,
		Header:      "### Rune Priority",
		Steps:       steps,
		Now:         now,
	})

	_, gotRunes := countTestTree(comps)
	assert.LessOrEqual(t, gotRunes, MaxTextRunes)

	joined := strings.Join(extractTestTexts(comps), "\n")
	assert.Contains(t, joined, "✓ *+1 more completed chunks*")
	assert.NotContains(t, joined, "OldDone")
	assert.Contains(t, joined, "NewDone")
	assert.Contains(t, joined, "Future")
}
