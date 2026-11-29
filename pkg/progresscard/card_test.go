package progresscard

import (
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

func makeTestRows(stage Stage, count int, text string) []Row {
	rows := make([]Row, 0, count)
	for i := range count {
		rows = append(rows, Row{Stage: stage, Text: fmt.Sprintf("%s %d", text, i+1)})
	}
	return rows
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

func TestRender_AssemblyAndSections(t *testing.T) {
	t.Parallel()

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
			name: "minimal card with header and footer",
			card: Card{
				AccentColor: ColorActive,
				Header:      "### ⚡ Working",
				Footer:      "-# 0 of 1 done",
			},
			wantID:         0,
			wantColor:      ColorActive,
			wantTexts:      []string{"### ⚡ Working", "-# 0 of 1 done"},
			wantSectionIdx: -1,
		},
		{
			name: "full card with container ID banner prep rows summary status quote and link row",
			card: Card{
				ContainerID: 900101,
				AccentColor: ColorDone,
				Header:      "### 🛠️ Full Card",
				Banner:      "  Objective banner  ",
				PrepRows:    []string{"✅ Inspect context", "  ", "✅ Author plan"},
				Summary:     "✅ 2 earlier chunks completed",
				Rows: []Row{
					{Stage: StageDone, Text: "✅ First row"},
					{Stage: StageInProgress, Text: "👀 Second row", LinkLabel: "PR #42 ↗", LinkURL: "https://github.com/azylman/aerial/pull/42"},
				},
				StatusQuote: "> Running tests",
				Footer:      "-# 1 of 2 done",
			},
			wantID:    900101,
			wantColor: ColorDone,
			wantTexts: []string{
				"### 🛠️ Full Card",
				"Objective banner",
				"✅ Inspect context\n✅ Author plan",
				"✅ 2 earlier chunks completed",
				"✅ First row",
				"👀 Second row",
				"> Running tests",
				"-# 1 of 2 done",
			},
			wantSectionIdx: 5,
			wantLinkLabel:  "PR #42 ↗",
			wantLinkURL:    "https://github.com/azylman/aerial/pull/42",
		},
		{
			name: "all-blank prep rows are omitted",
			card: Card{
				AccentColor: ColorWarning,
				Header:      "### 🏁 Finished",
				PrepRows:    []string{"", "   "},
				Rows:        []Row{{Stage: StagePending, Text: "⏳ Pending row"}},
				Footer:      "-# 0 of 1 done",
			},
			wantID:         0,
			wantColor:      ColorWarning,
			wantTexts:      []string{"### 🏁 Finished", "⏳ Pending row", "-# 0 of 1 done"},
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

	mixedRows := make([]Row, 0, 53)
	mixedRows = append(mixedRows, makeTestRows(StageDone, 3, "Done")...)
	mixedRows = append(mixedRows, makeTestRows(StageInProgress, 45, "Run")...)
	mixedRows = append(mixedRows, makeTestRows(StagePending, 5, "Pend")...)

	runePriorityRows := []Row{
		{Stage: StageDone, Text: strings.Repeat("d", 3000)},
		{Stage: StageInProgress, Text: strings.Repeat("r", 3000)},
	}

	tests := []struct {
		name           string
		card           Card
		wantComponents int
		maxRunes       int
		wantFolds      []string
	}{
		{
			name: "60 pending rows fold to 40 components",
			card: Card{
				AccentColor: ColorActive,
				Header:      "### Pending",
				Rows:        makeTestRows(StagePending, 60, "Pend"),
				Footer:      "-# footer",
			},
			wantComponents: 40,
			maxRunes:       MaxTextRunes,
			wantFolds:      []string{"⏳ *+24 more pending chunks*"},
		},
		{
			name: "unknown stage rows normalize to pending on overflow",
			card: Card{
				AccentColor: ColorActive,
				Header:      "### Unknown",
				Rows:        makeTestRows(Stage(99), 45, "Unknown"),
				Footer:      "-# footer",
			},
			wantComponents: 40,
			maxRunes:       MaxTextRunes,
			wantFolds:      []string{"⏳ *+9 more pending chunks*"},
		},
		{
			name: "mixed stage overflow folds active done and pending",
			card: Card{
				AccentColor: ColorActive,
				Header:      "### Mixed",
				Rows:        mixedRows,
				Footer:      "-# footer",
			},
			wantComponents: 40,
			maxRunes:       MaxTextRunes,
			wantFolds:      []string{"🔨 *+11 more active chunks*", "✅ *+3 more completed chunks*", "⏳ *+5 more pending chunks*"},
		},
		{
			name: "rune overflow drops done before in-progress",
			card: Card{
				AccentColor: ColorActive,
				Header:      "### Runes",
				Rows:        runePriorityRows,
				Footer:      "-# footer",
			},
			wantComponents: 5,
			maxRunes:       MaxTextRunes,
			wantFolds:      []string{"✅ *+1 more completed chunks*"},
		},
		{
			name: "oversized header folds every row and stops safely",
			card: Card{
				AccentColor: ColorError,
				Header:      strings.Repeat("h", 4500),
				Rows:        makeTestRows(StagePending, 1, "Pend"),
				Footer:      "-# footer",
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
