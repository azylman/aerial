package progresscard

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"
)

// Shared Discord Components V2 accent palette and per-message limits.
const (
	ColorActive  = 0xA855F7
	ColorDone    = 0x10B981
	ColorWarning = 0xF59E0B
	ColorError   = 0xEF4444

	MaxComponents = 40
	MaxTextRunes  = 4000
)

// Stage ranks a row for priority-based overflow folding when a card exceeds
// Discord's component or text rune limits.
type Stage int

const (
	StageDone Stage = iota
	StageInProgress
	StagePending
)

// stagePriority lists stages in keep-priority order: active rows first, then
// completed rows, then pending rows.
var stagePriority = [...]Stage{StageInProgress, StageDone, StagePending}

// Row represents a single body row in a progress card.
type Row struct {
	Stage     Stage
	Text      string
	LinkLabel string
	LinkURL   string
}

// Card defines the layout and content of a Components V2 progress card.
type Card struct {
	ContainerID int
	AccentColor int
	Header      string
	Banner      string
	Summary     string
	PrepRows    []string
	Rows        []Row
	StatusQuote string
	Footer      string
}

// FormatDuration formats a duration into a concise human-readable string
// (e.g. 0s, 45s, 2m, 2m 5s, 1h, 1h 3m).
func FormatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	totalSecs := int(d.Round(time.Second).Seconds())
	switch {
	case totalSecs < 60:
		return fmt.Sprintf("%ds", totalSecs)
	case totalSecs < 3600:
		mins := totalSecs / 60
		secs := totalSecs % 60
		if secs == 0 {
			return fmt.Sprintf("%dm", mins)
		}
		return fmt.Sprintf("%dm %ds", mins, secs)
	default:
		hours := totalSecs / 3600
		mins := (totalSecs % 3600) / 60
		if mins == 0 {
			return fmt.Sprintf("%dh", hours)
		}
		return fmt.Sprintf("%dh %dm", hours, mins)
	}
}

type renderedRow struct {
	stage     Stage
	component discordgo.MessageComponent
}

func normalizeStage(s Stage) Stage {
	switch s {
	case StageDone, StageInProgress, StagePending:
		return s
	default:
		return StagePending
	}
}

func renderRow(r Row) renderedRow {
	stage := normalizeStage(r.Stage)
	if r.LinkURL != "" {
		return renderedRow{
			stage: stage,
			component: &discordgo.Section{
				Components: []discordgo.MessageComponent{
					&discordgo.TextDisplay{Content: r.Text},
				},
				Accessory: &discordgo.Button{
					Style: discordgo.LinkButton,
					Label: r.LinkLabel,
					URL:   r.LinkURL,
				},
			},
		}
	}
	return renderedRow{
		stage:     stage,
		component: &discordgo.TextDisplay{Content: r.Text},
	}
}

func joinPrepRows(rows []string) string {
	if len(rows) == 0 {
		return ""
	}
	nonEmpty := make([]string, 0, len(rows))
	for _, r := range rows {
		if trimmed := strings.TrimSpace(r); trimmed != "" {
			nonEmpty = append(nonEmpty, trimmed)
		}
	}
	return strings.Join(nonEmpty, "\n")
}

func componentCount(c discordgo.MessageComponent) int {
	switch v := c.(type) {
	case *discordgo.Section:
		n := 1
		for _, child := range v.Components {
			n += componentCount(child)
		}
		if v.Accessory != nil {
			n++
		}
		return n
	default:
		return 1
	}
}

func textRunes(comps []discordgo.MessageComponent) int {
	n := 0
	for _, c := range comps {
		switch v := c.(type) {
		case *discordgo.TextDisplay:
			n += utf8.RuneCountInString(v.Content)
		case *discordgo.Section:
			n += textRunes(v.Components)
		}
	}
	return n
}

func foldText(stage Stage, n int) string {
	switch stage {
	case StageInProgress:
		return fmt.Sprintf("🔨 *+%d more active chunks*", n)
	case StageDone:
		return fmt.Sprintf("✅ *+%d more completed chunks*", n)
	default:
		return fmt.Sprintf("⏳ *+%d more pending chunks*", n)
	}
}

func assembleRows(rows []renderedRow, keep []bool) []discordgo.MessageComponent {
	var dropped [StagePending + 1]int
	last := make(map[Stage]int, len(stagePriority))
	for i, r := range rows {
		last[r.stage] = i
		if !keep[i] {
			dropped[r.stage]++
		}
	}
	out := make([]discordgo.MessageComponent, 0, len(rows))
	for i, r := range rows {
		if keep[i] {
			out = append(out, r.component)
		}
		if last[r.stage] == i && dropped[r.stage] > 0 {
			out = append(out, &discordgo.TextDisplay{Content: foldText(r.stage, dropped[r.stage])})
		}
	}
	return out
}

func dropLastRow(rows []renderedRow, keep []bool) bool {
	for p := len(stagePriority) - 1; p >= 0; p-- {
		for i := len(rows) - 1; i >= 0; i-- {
			if keep[i] && rows[i].stage == stagePriority[p] {
				keep[i] = false
				return true
			}
		}
	}
	return false
}

func fitRows(rows []renderedRow, fixedComponents, fixedRunes int) []discordgo.MessageComponent {
	if len(rows) == 0 {
		return nil
	}
	all := make([]discordgo.MessageComponent, 0, len(rows))
	total := fixedComponents
	for _, r := range rows {
		all = append(all, r.component)
		total += componentCount(r.component)
	}
	if total <= MaxComponents && fixedRunes+textRunes(all) <= MaxTextRunes {
		return all
	}

	byStage := make(map[Stage][]int, len(stagePriority))
	for i, r := range rows {
		byStage[r.stage] = append(byStage[r.stage], i)
	}
	keep := make([]bool, len(rows))
	remaining := MaxComponents - fixedComponents
	for p, stage := range stagePriority {
		reserve := 0
		for _, later := range stagePriority[p+1:] {
			if len(byStage[later]) > 0 {
				reserve++
			}
		}
		idxs := byStage[stage]
		kept := 0
		for k, i := range idxs {
			more := 0
			if k < len(idxs)-1 {
				more = 1
			}
			cost := componentCount(rows[i].component)
			if remaining-cost < more+reserve {
				break
			}
			keep[i] = true
			remaining -= cost
			kept++
		}
		if kept < len(idxs) {
			remaining--
		}
	}

	out := assembleRows(rows, keep)
	for fixedRunes+textRunes(out) > MaxTextRunes && dropLastRow(rows, keep) {
		out = assembleRows(rows, keep)
	}
	return out
}

// Render builds a single Discord Components V2 Container component from card.
func Render(card Card) []discordgo.MessageComponent {
	var prefix []discordgo.MessageComponent
	if h := strings.TrimSpace(card.Header); h != "" {
		prefix = append(prefix, &discordgo.TextDisplay{Content: h})
	}
	if b := strings.TrimSpace(card.Banner); b != "" {
		prefix = append(prefix, &discordgo.TextDisplay{Content: b})
	}
	if prep := joinPrepRows(card.PrepRows); prep != "" {
		prefix = append(prefix, &discordgo.TextDisplay{Content: prep})
	}
	if s := strings.TrimSpace(card.Summary); s != "" {
		prefix = append(prefix, &discordgo.TextDisplay{Content: s})
	}

	var suffix []discordgo.MessageComponent
	if sq := strings.TrimSpace(card.StatusQuote); sq != "" {
		suffix = append(suffix, &discordgo.TextDisplay{Content: sq})
	}
	if f := strings.TrimSpace(card.Footer); f != "" {
		suffix = append(suffix, &discordgo.TextDisplay{Content: f})
	}

	rows := make([]renderedRow, 0, len(card.Rows))
	for _, r := range card.Rows {
		rows = append(rows, renderRow(r))
	}

	fixedComponents := 1 + len(prefix) + len(suffix)
	fixedRunes := textRunes(prefix) + textRunes(suffix)
	fitted := fitRows(rows, fixedComponents, fixedRunes)

	containerComponents := make([]discordgo.MessageComponent, 0, len(prefix)+len(fitted)+len(suffix))
	containerComponents = append(containerComponents, prefix...)
	containerComponents = append(containerComponents, fitted...)
	containerComponents = append(containerComponents, suffix...)

	color := card.AccentColor
	container := &discordgo.Container{
		AccentColor: &color,
		Components:  containerComponents,
	}
	if card.ContainerID > 0 {
		container.ID = card.ContainerID
	}
	return []discordgo.MessageComponent{container}
}
