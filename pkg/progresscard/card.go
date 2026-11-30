package progresscard

import (
	"encoding/json"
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

// Stage ranks a step for priority-based overflow folding when a card exceeds
// Discord's component or text rune limits.
type Stage int

const (
	StageDone Stage = iota
	StageInProgress
	StagePending
	StageFailed
)

// MarshalJSON encodes Stage as a canonical lowercase string.
func (s Stage) MarshalJSON() ([]byte, error) {
	switch normalizeStage(s) {
	case StageDone:
		return json.Marshal("done")
	case StageInProgress:
		return json.Marshal("in_progress")
	case StageFailed:
		return json.Marshal("failed")
	default:
		return json.Marshal("pending")
	}
}

// UnmarshalJSON decodes Stage from a canonical string representation.
func (s *Stage) UnmarshalJSON(data []byte) error {
	if strings.TrimSpace(string(data)) == "null" {
		return nil
	}
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "done":
		*s = StageDone
	case "in_progress":
		*s = StageInProgress
	case "pending":
		*s = StagePending
	case "failed":
		*s = StageFailed
	default:
		return fmt.Errorf("unknown progresscard stage %q", raw)
	}
	return nil
}

// stagePriority lists stages in keep-priority order: active and failed steps
// first, then completed steps, then pending steps.
var stagePriority = [...]Stage{StageInProgress, StageFailed, StageDone, StagePending}

// Step represents a single body step in a progress card.
type Step struct {
	Stage       Stage     `json:"stage"`
	Badge       string    `json:"badge,omitempty"`
	Tag         string    `json:"tag,omitempty"`
	Label       string    `json:"label"`
	StartedAt   time.Time `json:"started_at,omitzero"`
	CompletedAt time.Time `json:"completed_at,omitzero"`
	SubLines    []string  `json:"sub_lines,omitempty"`
	LinkLabel   string    `json:"link_label,omitempty"`
	LinkURL     string    `json:"link_url,omitempty"`
}

// UnmarshalJSON decodes Step from either a structured object or a legacy string.
func (s *Step) UnmarshalJSON(data []byte) error {
	if strings.TrimSpace(string(data)) == "null" {
		return nil
	}
	var legacy string
	if err := json.Unmarshal(data, &legacy); err == nil {
		*s = Step{
			Stage: StageDone,
			Label: legacy,
		}
		return nil
	}
	type stepAlias Step
	var alias stepAlias
	if err := json.Unmarshal(data, &alias); err != nil {
		return err
	}
	*s = Step(alias)
	return nil
}

// Card defines the layout and content of a Components V2 progress card.
type Card struct {
	ContainerID        int
	AccentColor        int
	Header             string
	Banner             string
	Summary            string
	Steps              []Step
	CollapsedDoneCount int
	StartedAt          time.Time
	CompletedAt        time.Time
	Now                time.Time
	Finalized          bool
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
	case StageDone, StageInProgress, StagePending, StageFailed:
		return s
	default:
		return StagePending
	}
}

func defaultBadge(stage Stage) string {
	switch normalizeStage(stage) {
	case StageDone:
		return "✅"
	case StageInProgress:
		return "⚡"
	case StageFailed:
		return "❌"
	default:
		return "⏳"
	}
}

func formatStepRuntimeSuffix(stage Stage, startedAt, completedAt time.Time) string {
	switch normalizeStage(stage) {
	case StageInProgress:
		if !startedAt.IsZero() {
			return fmt.Sprintf(" *(started <t:%d:R>)*", startedAt.Unix())
		}
	case StageDone, StageFailed:
		if !startedAt.IsZero() && !completedAt.IsZero() {
			return fmt.Sprintf(" *(%s)*", FormatDuration(completedAt.Sub(startedAt)))
		}
	case StagePending:
		return ""
	}
	return ""
}

func formatStepSubLines(subLines []string) string {
	if len(subLines) == 0 {
		return ""
	}
	var b strings.Builder
	for _, rawBlock := range subLines {
		trimmed := strings.TrimSpace(rawBlock)
		if trimmed == "" {
			continue
		}
		for rawLine := range strings.SplitSeq(trimmed, "\n") {
			line := strings.TrimSpace(rawLine)
			for {
				if after, ok := strings.CutPrefix(line, "-#"); ok {
					line = strings.TrimSpace(after)
					continue
				}
				if after, ok := strings.CutPrefix(line, "↳"); ok {
					line = strings.TrimSpace(after)
					continue
				}
				break
			}
			if line == "" {
				continue
			}
			b.WriteString("\n-# ↳ ")
			b.WriteString(line)
		}
	}
	return b.String()
}

func formatStepText(step Step) string {
	stage := normalizeStage(step.Stage)
	badge := strings.TrimSpace(step.Badge)
	if badge == "" {
		badge = defaultBadge(stage)
	}
	label := strings.TrimSpace(step.Label)
	tag := strings.TrimSpace(step.Tag)
	var text string
	if tag != "" {
		text = fmt.Sprintf("%s **`%s`**: %s", badge, tag, label)
	} else {
		text = fmt.Sprintf("%s %s", badge, label)
	}
	text += formatStepRuntimeSuffix(stage, step.StartedAt, step.CompletedAt)
	text += formatStepSubLines(step.SubLines)
	return text
}

func renderStep(step Step) renderedRow {
	stage := normalizeStage(step.Stage)
	text := formatStepText(step)
	if step.LinkURL != "" {
		return renderedRow{
			stage: stage,
			component: &discordgo.Section{
				Components: []discordgo.MessageComponent{
					&discordgo.TextDisplay{Content: text},
				},
				Accessory: &discordgo.Button{
					Style: discordgo.LinkButton,
					Label: step.LinkLabel,
					URL:   step.LinkURL,
				},
			},
		}
	}
	return renderedRow{
		stage:     stage,
		component: &discordgo.TextDisplay{Content: text},
	}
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
	case StageFailed:
		return fmt.Sprintf("❌ *+%d more failed chunks*", n)
	case StageDone:
		return fmt.Sprintf("✅ *+%d more completed chunks*", n)
	default:
		return fmt.Sprintf("⏳ *+%d more pending chunks*", n)
	}
}

func assembleRows(rows []renderedRow, keep []bool) []discordgo.MessageComponent {
	var dropped [StageFailed + 1]int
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

func countDoneSteps(steps []Step) int {
	n := 0
	for _, s := range steps {
		if normalizeStage(s.Stage) == StageDone {
			n++
		}
	}
	return n
}

func formatFooter(card Card) string {
	now := card.Now
	if now.IsZero() {
		now = time.Now()
	}
	doneCount := card.CollapsedDoneCount + countDoneSteps(card.Steps)
	totalCount := card.CollapsedDoneCount + len(card.Steps)
	progressPrefix := ""
	if totalCount > 0 {
		progressPrefix = fmt.Sprintf("%d of %d done · ", doneCount, totalCount)
	}
	if !card.StartedAt.IsZero() {
		if card.Finalized {
			end := card.CompletedAt
			if end.IsZero() {
				end = now
			}
			return fmt.Sprintf("-# %sStarted <t:%d:R> · Duration %s", progressPrefix, card.StartedAt.Unix(), FormatDuration(end.Sub(card.StartedAt)))
		}
		return fmt.Sprintf("-# %sStarted <t:%d:R> · Updated <t:%d:R>", progressPrefix, card.StartedAt.Unix(), now.Unix())
	}
	return fmt.Sprintf("-# %sUpdated <t:%d:R>", progressPrefix, now.Unix())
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
	if s := strings.TrimSpace(card.Summary); s != "" {
		prefix = append(prefix, &discordgo.TextDisplay{Content: s})
	}

	var suffix []discordgo.MessageComponent
	if f := formatFooter(card); f != "" {
		suffix = append(suffix, &discordgo.TextDisplay{Content: f})
	}

	rows := make([]renderedRow, 0, len(card.Steps))
	for _, step := range card.Steps {
		rows = append(rows, renderStep(step))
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
