package progresscard

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"
	"github.com/samber/oops"
)

const errDomain = "pkg.progresscard"

// Shared Discord Components V2 Style A jewel-tone accent palette and per-message limits.
// Active, Deploying, and Error use lifted foreground-tier hexes (>= 3:1 WCAG 1.4.11
// non-text contrast against Discord's #2B2D31 container surface).
const (
	ColorActive    = 0x3B82F6 // Lifted Sapphire (3.75:1 vs #2B2D31)
	ColorDeploying = 0x9061F9 // Lifted Royal Violet (3.46:1 vs #2B2D31)
	ColorDone      = 0x2D8A5A // Emerald (3.22:1 vs #2B2D31)
	ColorWarning   = 0xD9942A // Amber-Gold (5.40:1 vs #2B2D31)
	ColorError     = 0xE0485E // Lifted Ruby (3.45:1 vs #2B2D31)
	ColorCancelled = 0x4A4D5A // Charcoal-Slate (muted inactive)

	MaxComponents = 40
	MaxTextRunes  = 4000

	DefaultBrandThumbnailURL = "https://azylman.github.io/aerial/icon-192.png?v=2"
)

// Canonical semantic badge keys.
const (
	BadgeDone      = "done"
	BadgeActive    = "active"
	BadgePR        = "pr"
	BadgeDeploy    = "deploy"
	BadgeFailed    = "failed"
	BadgeCancelled = "cancelled"
	BadgeQueued    = "queued"

	statusCanceled = "canceled"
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
	case BadgeDone:
		*s = StageDone
	case "in_progress":
		*s = StageInProgress
	case "pending":
		*s = StagePending
	case BadgeFailed:
		*s = StageFailed
	default:
		return oops.In(errDomain).Errorf("unknown progresscard stage %q", raw)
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

// UnmarshalJSON decodes Step from a structured object only.
func (s *Step) UnmarshalJSON(data []byte) error {
	if strings.TrimSpace(string(data)) == "null" {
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
	ThumbnailURL       string
	Banner             string
	Summary            string
	Steps              []Step
	CollapsedDoneCount int
	StartedAt          time.Time
	CompletedAt        time.Time
	Now                time.Time
	Finalized          bool
	Emojis             *EmojiSet
}

// NormalizeBadge maps canonical badge keys and legacy cartoon emojis to one of the 7 canonical badge constants.
func NormalizeBadge(raw string, stage Stage) string {
	trimmed := strings.TrimSpace(raw)
	switch strings.ToLower(trimmed) {
	case BadgeDone, "✅":
		return BadgeDone
	case BadgeActive, "⚡", "🔨":
		return BadgeActive
	case BadgePR, "👀":
		return BadgePR
	case BadgeDeploy, "🔀", "🔄", "🚀":
		return BadgeDeploy
	case BadgeFailed, "❌":
		return BadgeFailed
	case BadgeCancelled, statusCanceled, "−", "🚫":
		return BadgeCancelled
	case BadgeQueued, "⏳":
		return BadgeQueued
	default:
		switch normalizeStage(stage) {
		case StageDone:
			return BadgeDone
		case StageInProgress:
			return BadgeActive
		case StageFailed:
			return BadgeFailed
		default:
			return BadgeQueued
		}
	}
}

// BadgeForStatus maps a Vanadis or checklist status string to a canonical 7-state badge key.
func BadgeForStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "done", "deployed", "completed", "success", "green":
		return BadgeDone
	case "deploying", "synced", "merging", "merged":
		return BadgeDeploy
	case "pr", "pr_open", "review", "in_review", "waiting_ci", "ci_pending":
		return BadgePR
	case "failed", "ci_failed", "deploy_failed", "conflict", "closed", "error", "cancelled_error":
		return BadgeFailed
	case "cancelled", statusCanceled:
		return BadgeCancelled
	case "active", "running", "in_progress", "remediating", "working":
		return BadgeActive
	default:
		return BadgeQueued
	}
}

// AccentColorForStatus maps a Vanadis or checklist status string to a Style A jewel-tone accent color.
func AccentColorForStatus(status string) int {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "deploying", "synced":
		return ColorDeploying
	case "deployed", "completed", "success", "green":
		return ColorDone
	case "failed", "ci_failed", "deploy_failed", "conflict", "closed", "error", "cancelled_error":
		return ColorError
	case "cancelled", statusCanceled:
		return ColorCancelled
	case "paused", "stalled":
		return ColorWarning
	default:
		return ColorActive
	}
}

var legacyHeaderPrefixes = []string{"🛠️", "🛠", "⚡", "✅", "❌", "🏁", "✓", "▸", "⑂", "↓", "↑", "✕", "−", "○"}

func stripCustomDiscordEmojiPrefix(s string) (string, bool) {
	var bodyStart int
	switch {
	case strings.HasPrefix(s, "<:"):
		bodyStart = 2
	case strings.HasPrefix(s, "<a:"):
		bodyStart = 3
	default:
		return s, false
	}
	closeIdx := strings.IndexByte(s[bodyStart:], '>')
	if closeIdx <= 0 {
		return s, false
	}
	inner := s[bodyStart : bodyStart+closeIdx]
	colonIdx := strings.IndexByte(inner, ':')
	if colonIdx <= 0 || colonIdx == len(inner)-1 {
		return s, false
	}
	id := inner[colonIdx+1:]
	for i := range len(id) {
		if id[i] < '0' || id[i] > '9' {
			return s, false
		}
	}
	return strings.TrimSpace(s[bodyStart+closeIdx+1:]), true
}

func splitHeadingPrefix(trimmed string) (string, string) {
	if strings.HasPrefix(trimmed, "#") {
		hashes := 0
		for hashes < len(trimmed) && trimmed[hashes] == '#' {
			hashes++
		}
		if hashes < len(trimmed) && trimmed[hashes] == ' ' {
			return trimmed[:hashes+1], strings.TrimSpace(trimmed[hashes+1:])
		}
	}
	return "", trimmed
}

// NormalizeHeader strips leading legacy cartoon emojis, custom Discord emojis, and fallback status glyphs
// after an optional markdown heading prefix (e.g. "### 🛠️ Build" -> "### Build") while preserving the heading prefix.
func NormalizeHeader(header string) string {
	trimmed := strings.TrimSpace(header)
	if trimmed == "" {
		return ""
	}
	headingPrefix, rest := splitHeadingPrefix(trimmed)
	for {
		if after, ok := stripCustomDiscordEmojiPrefix(rest); ok {
			rest = after
			continue
		}
		matched := false
		for _, emoji := range legacyHeaderPrefixes {
			if after, ok := strings.CutPrefix(rest, emoji); ok {
				rest = strings.TrimSpace(after)
				matched = true
				break
			}
		}
		if !matched {
			break
		}
	}
	if headingPrefix != "" {
		if rest == "" {
			return strings.TrimSpace(headingPrefix)
		}
		return headingPrefix + rest
	}
	return rest
}

func formatHeader(card Card) string {
	return NormalizeHeader(card.Header)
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

var legacySubLinePrefixes = []string{
	"-#", "↳", "\u2800",
	"⚡", "💭", "✍️", "✍", "✅", "🔄", "⏳", "❌", "🚀", "🔨", "🛠️", "🛠", "👀", "⚠️", "⚠",
}

func cleanSubLines(subLines []string) []string {
	if len(subLines) == 0 {
		return nil
	}
	var out []string
	for _, rawBlock := range subLines {
		trimmed := strings.TrimSpace(rawBlock)
		if trimmed == "" {
			continue
		}
		for rawLine := range strings.SplitSeq(trimmed, "\n") {
			line := strings.TrimSpace(rawLine)
			for {
				matched := false
				for _, prefix := range legacySubLinePrefixes {
					if after, ok := strings.CutPrefix(line, prefix); ok {
						line = strings.TrimSpace(after)
						matched = true
						break
					}
				}
				if !matched {
					break
				}
			}
			if line == "" {
				continue
			}
			out = append(out, line)
		}
	}
	return out
}

func formatStepText(step Step, emojis *EmojiSet) string {
	stage := normalizeStage(step.Stage)
	glyph := emojis.Glyph(NormalizeBadge(step.Badge, stage))
	label := strings.TrimSpace(step.Label)
	tag := strings.TrimSpace(step.Tag)
	subLines := cleanSubLines(step.SubLines)

	var line1 strings.Builder
	line1.WriteString(glyph)
	if label != "" {
		line1.WriteByte(' ')
		if stage == StageInProgress || stage == StageFailed {
			line1.WriteString("**")
			line1.WriteString(label)
			line1.WriteString("**")
		} else {
			line1.WriteString(label)
		}
	}
	if tag != "" {
		line1.WriteString(" `")
		line1.WriteString(tag)
		line1.WriteByte('`')
	}
	switch stage {
	case StageDone, StageFailed:
		if !step.StartedAt.IsZero() && !step.CompletedAt.IsZero() {
			fmt.Fprintf(&line1, " · *%s*", FormatDuration(step.CompletedAt.Sub(step.StartedAt)))
		}
	case StagePending, StageInProgress:
	}

	if stage == StageInProgress && !step.StartedAt.IsZero() {
		startedFragment := fmt.Sprintf("started <t:%d:R>", step.StartedAt.Unix())
		if len(subLines) > 0 {
			subLines[len(subLines)-1] = subLines[len(subLines)-1] + " · " + startedFragment
		} else {
			subLines = []string{startedFragment}
		}
	}

	if len(subLines) == 0 {
		return line1.String()
	}
	for _, sl := range subLines {
		line1.WriteString("\n-# ")
		line1.WriteString(sl)
	}
	return line1.String()
}

func renderStep(step Step, emojis *EmojiSet) renderedRow {
	stage := normalizeStage(step.Stage)
	text := formatStepText(step, emojis)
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

func foldText(emojis *EmojiSet, stage Stage, n int) string {
	glyph := emojis.Glyph(NormalizeBadge("", stage))
	switch stage {
	case StageInProgress:
		return fmt.Sprintf("%s *+%d more active chunks*", glyph, n)
	case StageFailed:
		return fmt.Sprintf("%s *+%d more failed chunks*", glyph, n)
	case StageDone:
		return fmt.Sprintf("%s *+%d more completed chunks*", glyph, n)
	default:
		return fmt.Sprintf("%s *+%d more pending chunks*", glyph, n)
	}
}

func assembleRows(rows []renderedRow, keep []bool, emojis *EmojiSet) []discordgo.MessageComponent {
	var dropped [StageFailed + 1]int
	last := make(map[Stage]int, len(stagePriority))
	for i, r := range rows {
		last[r.stage] = i
		if !keep[i] {
			dropped[r.stage]++
		}
	}
	out := make([]discordgo.MessageComponent, 0, len(rows)+1)
	if dropped[StageDone] > 0 {
		out = append(out, &discordgo.TextDisplay{Content: foldText(emojis, StageDone, dropped[StageDone])})
	}
	for i, r := range rows {
		if keep[i] {
			out = append(out, r.component)
		}
		if r.stage != StageDone && last[r.stage] == i && dropped[r.stage] > 0 {
			out = append(out, &discordgo.TextDisplay{Content: foldText(emojis, r.stage, dropped[r.stage])})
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

func fitRows(rows []renderedRow, fixedComponents, fixedRunes int, emojis *EmojiSet) []discordgo.MessageComponent {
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

	out := assembleRows(rows, keep, emojis)
	for fixedRunes+textRunes(out) > MaxTextRunes && dropLastRow(rows, keep) {
		out = assembleRows(rows, keep, emojis)
	}
	return out
}

func countStageSteps(steps []Step, want Stage) int {
	n := 0
	for _, s := range steps {
		if normalizeStage(s.Stage) == want {
			n++
		}
	}
	return n
}

func formatStatusSummary(card Card) string {
	doneCount := card.CollapsedDoneCount + countStageSteps(card.Steps, StageDone)
	totalCount := card.CollapsedDoneCount + len(card.Steps)
	if totalCount == 0 {
		return ""
	}
	failedCount := countStageSteps(card.Steps, StageFailed)
	var line string
	switch {
	case card.Finalized && card.AccentColor == ColorCancelled:
		line = fmt.Sprintf("-# Cancelled · %d of %d completed", doneCount, totalCount)
	case card.Finalized:
		line = fmt.Sprintf("-# Done · %d of %d completed", doneCount, totalCount)
	default:
		line = fmt.Sprintf("-# In progress · %d of %d done", doneCount, totalCount)
	}
	if failedCount > 0 {
		line += fmt.Sprintf(" · %d failed", failedCount)
	}
	return line
}

func formatFooter(card Card) string {
	now := card.Now
	if now.IsZero() {
		now = time.Now()
	}
	if !card.StartedAt.IsZero() {
		if card.Finalized {
			end := card.CompletedAt
			if end.IsZero() {
				end = now
			}
			return fmt.Sprintf("-# Started <t:%d:R> · Duration %s", card.StartedAt.Unix(), FormatDuration(end.Sub(card.StartedAt)))
		}
		return fmt.Sprintf("-# Started <t:%d:R> · Updated <t:%d:R>", card.StartedAt.Unix(), now.Unix())
	}
	return fmt.Sprintf("-# Updated <t:%d:R>", now.Unix())
}

func newSeparator() *discordgo.Separator {
	divider := true
	spacing := discordgo.SeparatorSpacingSizeSmall
	return &discordgo.Separator{
		Divider: &divider,
		Spacing: &spacing,
	}
}

func appendFittedRows(dst, fitted []discordgo.MessageComponent, fixedComponents int) []discordgo.MessageComponent {
	totalComponents := fixedComponents
	for _, comp := range fitted {
		totalComponents += componentCount(comp)
	}
	interRowSep := len(fitted) > 1 && totalComponents+(len(fitted)-1) <= MaxComponents
	for i, comp := range fitted {
		if i > 0 && interRowSep {
			dst = append(dst, newSeparator())
		}
		dst = append(dst, comp)
	}
	return dst
}

func buildPrefix(card Card) []discordgo.MessageComponent {
	var prefix []discordgo.MessageComponent
	var headerComps []discordgo.MessageComponent
	if h := formatHeader(card); h != "" {
		headerComps = append(headerComps, &discordgo.TextDisplay{Content: h})
	}
	if st := formatStatusSummary(card); st != "" {
		headerComps = append(headerComps, &discordgo.TextDisplay{Content: st})
	}
	if len(headerComps) > 0 {
		thumbURL := strings.TrimSpace(card.ThumbnailURL)
		if thumbURL == "" {
			thumbURL = DefaultBrandThumbnailURL
		}
		desc := "Aerial"
		prefix = append(prefix, &discordgo.Section{
			Components: headerComps,
			Accessory: &discordgo.Thumbnail{
				Media:       discordgo.UnfurledMediaItem{URL: thumbURL},
				Description: &desc,
			},
		})
	}
	if s := strings.TrimSpace(card.Summary); s != "" {
		prefix = append(prefix, &discordgo.TextDisplay{Content: s})
	}
	return prefix
}

func sumComponentCount(comps []discordgo.MessageComponent) int {
	total := 0
	for _, c := range comps {
		total += componentCount(c)
	}
	return total
}

// Render builds a single Discord Components V2 Container component from card.
func Render(card Card) []discordgo.MessageComponent {
	prefix := buildPrefix(card)

	var suffix []discordgo.MessageComponent
	if f := formatFooter(card); f != "" {
		suffix = append(suffix, &discordgo.TextDisplay{Content: f})
	}

	rows := make([]renderedRow, 0, len(card.Steps))
	for _, step := range card.Steps {
		rows = append(rows, renderStep(step, card.Emojis))
	}

	sepCount := 0
	if len(rows) > 0 {
		if len(prefix) > 0 {
			sepCount++
		}
		if len(suffix) > 0 {
			sepCount++
		}
	} else if len(prefix) > 0 && len(suffix) > 0 {
		sepCount = 1
	}

	fixedComponents := 1 + sepCount + sumComponentCount(prefix) + sumComponentCount(suffix)
	fixedRunes := textRunes(prefix) + textRunes(suffix)
	fitted := fitRows(rows, fixedComponents, fixedRunes, card.Emojis)

	containerComponents := make([]discordgo.MessageComponent, 0, len(prefix)+len(fitted)*2+len(suffix)+sepCount)
	containerComponents = append(containerComponents, prefix...)
	if len(fitted) > 0 {
		if len(prefix) > 0 {
			containerComponents = append(containerComponents, newSeparator())
		}
		containerComponents = appendFittedRows(containerComponents, fitted, fixedComponents)
		if len(suffix) > 0 {
			containerComponents = append(containerComponents, newSeparator())
		}
	} else if len(prefix) > 0 && len(suffix) > 0 {
		containerComponents = append(containerComponents, newSeparator())
	}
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
