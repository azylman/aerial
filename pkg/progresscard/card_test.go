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
			name:     "legacy string decodes as StageDone",
			raw:      `"Inspect schema"`,
			wantStep: Step{Stage: StageDone, Label: "Inspect schema"},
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

	tests := []struct {
		name           string
		card           Card
		wantID         int
		wantColor      int
		wantTexts      []string
		wantSectionIdx int
		wantLinkLabel  string
		wantLinkURL    string
	}{
		{
			name: "minimal card with header and unified footer",
			card: Card{
				AccentColor: ColorActive,
				Header:      "### ⚡ Working",
				Now:         now,
			},
			wantID:         0,
			wantColor:      ColorActive,
			wantTexts:      []string{"### ⚡ Working", fmt.Sprintf("-# Updated <t:%d:R>", now.Unix())},
			wantSectionIdx: -1,
		},
		{
			name: "full card with tags, sublines, runtime suffixes, collapsed count, and link row",
			card: Card{
				ContainerID:        900101,
				AccentColor:        ColorDone,
				Header:             "### 🛠️ Full Card",
				Banner:             "  Transient alert  ",
				Summary:            "✅ 2 earlier chunks completed",
				CollapsedDoneCount: 2,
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
				},
				StartedAt: started,
				Now:       now,
			},
			wantID:    900101,
			wantColor: ColorDone,
			wantTexts: []string{
				"### 🛠️ Full Card",
				"Transient alert",
				"✅ 2 earlier chunks completed",
				"✅ Inspect context *(2m 15s)*",
				fmt.Sprintf("👀 **`aerial`**: Second step *(started <t:%d:R>)*\n-# ↳ Running tests\n-# ↳ Checking lint", started.Add(4*time.Minute).Unix()),
				fmt.Sprintf("-# 3 of 4 done · Started <t:%d:R> · Updated <t:%d:R>", started.Unix(), now.Unix()),
			},
			wantSectionIdx: 4,
			wantLinkLabel:  "PR #42 ↗",
			wantLinkURL:    "https://github.com/azylman/aerial/pull/42",
		},
		{
			name: "finalized card renders duration footer and failed badge",
			card: Card{
				AccentColor: ColorError,
				Header:      "### ❌ Interrupted",
				Steps: []Step{
					{Stage: StageFailed, Label: "Deploy failed", StartedAt: started, CompletedAt: started.Add(90 * time.Second)},
				},
				StartedAt:   started,
				CompletedAt: now,
				Now:         now.Add(5 * time.Minute),
				Finalized:   true,
			},
			wantID:    0,
			wantColor: ColorError,
			wantTexts: []string{
				"### ❌ Interrupted",
				"❌ Deploy failed *(1m 30s)*",
				fmt.Sprintf("-# 0 of 1 done · Started <t:%d:R> · Duration 10m", started.Unix()),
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

			if tc.wantSectionIdx >= 0 {
				sec, ok := container.Components[tc.wantSectionIdx].(*discordgo.Section)
				require.True(t, ok)
				btn, ok := sec.Accessory.(*discordgo.Button)
				require.True(t, ok)
				assert.Equal(t, discordgo.LinkButton, btn.Style)
				assert.Equal(t, tc.wantLinkLabel, btn.Label)
				assert.Equal(t, tc.wantLinkURL, btn.URL)
			}
		})
	}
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
			wantFolds:      []string{"⏳ *+24 more pending chunks*"},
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
			wantFolds:      []string{"⏳ *+9 more pending chunks*"},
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
			wantFolds:      []string{"🔨 *+12 more active chunks*", "❌ *+3 more failed chunks*", "✅ *+3 more completed chunks*", "⏳ *+5 more pending chunks*"},
		},
		{
			name: "rune overflow drops done before failed",
			card: Card{
				AccentColor: ColorActive,
				Header:      "### Runes",
				Steps:       runePrioritySteps,
				Now:         now,
			},
			wantComponents: 5,
			maxRunes:       MaxTextRunes,
			wantFolds:      []string{"✅ *+1 more completed chunks*"},
		},
		{
			name: "oversized header folds every step and stops safely",
			card: Card{
				AccentColor: ColorError,
				Header:      strings.Repeat("h", 4500),
				Steps:       makeTestSteps(StagePending, 1, "Pend"),
				Now:         now,
			},
			wantComponents: 4,
			maxRunes:       4600,
			wantFolds:      []string{"⏳ *+1 more pending chunks*"},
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
