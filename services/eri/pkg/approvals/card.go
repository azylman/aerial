package approvals

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"

	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/services/eri/pkg/delivery"
)

const (
	colorPending   = progresscard.ColorActive
	colorExecuting = progresscard.ColorWarning
	colorCompleted = progresscard.ColorDone
	colorFailed    = progresscard.ColorError
	colorCancelled = progresscard.ColorCancelled
	colorExpired   = 0x646D80

	maxCardTitleLen  = 256
	maxCardTextRunes = 4000
	maxStepOutputLen = 200
	buttonsPerRow    = 5
)

// RenderCard renders an Approval into a Discord Components V2 MessageSend payload with
// redacted fields, status accent color, optional expiry timestamp, and up to 2 ActionRows.
func RenderCard(a Approval) *discordgo.MessageSend {
	return RenderCardWithEmojis(a, nil)
}

// RenderCardWithEmojis renders an Approval into a Discord Components V2 MessageSend payload
// using resolved checklist Application Emojis (falling back to Unicode glyphs when emojis is nil).
func RenderCardWithEmojis(a Approval, emojis *progresscard.EmojiSet) *discordgo.MessageSend {
	return &discordgo.MessageSend{
		Flags:           discordgo.MessageFlagsIsComponentsV2,
		Components:      []discordgo.MessageComponent{buildContainer(a, emojis)},
		AllowedMentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}},
	}
}

// RenderCardEdit renders an Approval into a Discord Components V2 MessageEdit payload for updating an existing card.
// Setting Embeds to a pointer to a nil slice marshals "embeds":null so Discord clears legacy embeds when
// converting pre-migration approval cards to Components V2.
func RenderCardEdit(a Approval) *discordgo.MessageEdit {
	return RenderCardEditWithEmojis(a, nil)
}

// RenderCardEditWithEmojis renders an Approval into a Discord Components V2 MessageEdit payload
// using resolved checklist Application Emojis (falling back to Unicode glyphs when emojis is nil).
func RenderCardEditWithEmojis(a Approval, emojis *progresscard.EmojiSet) *discordgo.MessageEdit {
	send := RenderCardWithEmojis(a, emojis)
	var clearEmbeds []*discordgo.MessageEmbed
	components := send.Components
	return &discordgo.MessageEdit{
		Channel:         a.ChannelID,
		ID:              a.MessageID,
		Flags:           send.Flags,
		Embeds:          &clearEmbeds,
		Components:      &components,
		AllowedMentions: send.AllowedMentions,
	}
}

// RenderCardInteractionUpdate renders an Approval into a Discord UPDATE_MESSAGE (type 7)
// interaction response using Unicode emoji fallbacks (avoiding extra emoji API calls on the
// 3-second interaction acknowledgment critical path).
func RenderCardInteractionUpdate(a Approval) *discordgo.InteractionResponse {
	send := RenderCardWithEmojis(a, nil)
	return &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseUpdateMessage,
		Data: &discordgo.InteractionResponseData{
			Flags:           send.Flags,
			Components:      send.Components,
			AllowedMentions: send.AllowedMentions,
		},
	}
}

func buildContainer(a Approval, emojis *progresscard.EmojiSet) *discordgo.Container {
	title := truncate(strings.TrimSpace(delivery.RedactOutbound(a.Title)), maxCardTitleLen)
	if title == "" {
		title = "Action Approval"
	}
	headerText := "## " + title
	footerText := "-# " + statusLabel(a.Status) + " • " + a.ID

	var sections []string
	if summary := strings.TrimSpace(delivery.RedactOutbound(a.Summary)); summary != "" {
		sections = append(sections, summary)
	}

	if a.Status == StatusPending && a.ExpiresAt != nil && !a.ExpiresAt.IsZero() {
		sections = append(sections, fmt.Sprintf("Expires <t:%d:R>", a.ExpiresAt.Unix()))
	}
	if a.Status == StatusScheduled && a.ScheduledFor != nil && !a.ScheduledFor.IsZero() {
		sections = append(sections, fmt.Sprintf("Scheduled for <t:%d:R>", a.ScheduledFor.Unix()))
	}

	if a.ChosenLabel != "" || a.ChosenOptionID != "" {
		choice := strings.TrimSpace(delivery.RedactOutbound(a.ChosenLabel))
		if choice == "" {
			choice = a.ChosenOptionID
		}
		line := "**Choice:** " + choice
		if a.DecidedBy != "" {
			line += " (by " + delivery.RedactOutbound(a.DecidedBy) + ")"
		}
		sections = append(sections, line)
	}

	if errMsg := strings.TrimSpace(delivery.RedactOutbound(a.ErrorMessage)); errMsg != "" {
		sections = append(sections, "**Error:** "+errMsg)
	}

	if len(a.Results) > 0 {
		lines := make([]string, 0, len(a.Results))
		for _, res := range a.Results {
			if res.OK {
				lines = append(lines, fmt.Sprintf("%s `%s/%s`", emojis.Glyph(progresscard.BadgeDone), res.Server, res.Tool))
				continue
			}
			line := fmt.Sprintf("%s `%s/%s`", emojis.Glyph(progresscard.BadgeFailed), res.Server, res.Tool)
			if errText := strings.TrimSpace(delivery.RedactOutbound(res.Error)); errText != "" {
				line += ": " + truncate(errText, maxStepOutputLen)
			}
			lines = append(lines, line)
		}
		sections = append(sections, strings.Join(lines, "\n"))
	}

	rows := buildActionRows(a, emojis)
	components := make([]discordgo.MessageComponent, 0, 2+len(rows)+1)
	components = append(components, &discordgo.TextDisplay{Content: headerText})

	if len(sections) > 0 {
		bodyBudget := max(0, maxCardTextRunes-utf8.RuneCountInString(headerText)-utf8.RuneCountInString(footerText))
		if bodyText := truncate(strings.Join(sections, "\n\n"), bodyBudget); bodyText != "" {
			components = append(components, &discordgo.TextDisplay{Content: bodyText})
		}
	}

	components = append(components, rows...)
	components = append(components, &discordgo.TextDisplay{Content: footerText})

	color := statusColor(a.Status)
	return &discordgo.Container{
		AccentColor: &color,
		Components:  components,
	}
}

func buildActionRows(a Approval, emojis *progresscard.EmojiSet) []discordgo.MessageComponent {
	if len(a.Options) == 0 {
		return nil
	}
	disabled := a.Status != StatusPending
	var rows []discordgo.MessageComponent
	for start := 0; start < len(a.Options); start += buttonsPerRow {
		end := min(start+buttonsPerRow, len(a.Options))
		row := discordgo.ActionsRow{
			Components: make([]discordgo.MessageComponent, 0, end-start),
		}
		for _, opt := range a.Options[start:end] {
			customID := customIDPrefix + a.ID + ":" + opt.ID
			label := truncate(strings.TrimSpace(delivery.RedactOutbound(opt.Label)), MaxLabelLen)
			if label == "" {
				label = opt.ID
			}
			emoji := buttonEmoji(opt, emojis)
			row.Components = append(row.Components, discordgo.Button{
				Label:    label,
				Style:    buttonStyle(opt.Style, emoji != nil),
				Emoji:    emoji,
				CustomID: customID,
				Disabled: disabled,
			})
		}
		rows = append(rows, row)
	}
	return rows
}

func buttonStyle(style string, hasEmoji bool) discordgo.ButtonStyle {
	switch style {
	case StylePrimary:
		return discordgo.PrimaryButton
	case StyleDanger:
		if !hasEmoji {
			return discordgo.DangerButton
		}
		return discordgo.SecondaryButton
	case StyleSuccess:
		if !hasEmoji {
			return discordgo.SuccessButton
		}
		return discordgo.SecondaryButton
	default:
		return discordgo.SecondaryButton
	}
}

func buttonEmoji(opt ApprovalOption, emojis *progresscard.EmojiSet) *discordgo.ComponentEmoji {
	if emojis == nil {
		return nil
	}
	switch opt.Style {
	case StylePrimary, StyleSuccess:
		return emojis.ComponentEmoji(progresscard.BadgeDone)
	case StyleDanger:
		return emojis.ComponentEmoji(progresscard.BadgeFailed)
	default:
		if isDismissOption(opt) {
			return emojis.ComponentEmoji(progresscard.BadgeCancelled)
		}
		return nil
	}
}

func isDismissOption(opt ApprovalOption) bool {
	return len(opt.Actions) == 0 && strings.TrimSpace(opt.WakePrompt) == ""
}

func statusColor(status string) int {
	switch status {
	case StatusPending:
		return colorPending
	case StatusScheduled, StatusExecuting:
		return colorExecuting
	case StatusCompleted:
		return colorCompleted
	case StatusFailed:
		return colorFailed
	case StatusCancelled:
		return colorCancelled
	case StatusExpired:
		return colorExpired
	default:
		return colorPending
	}
}

func statusLabel(status string) string {
	switch status {
	case StatusPending:
		return "Pending"
	case StatusScheduled:
		return "Scheduled"
	case StatusExecuting:
		return "Executing"
	case StatusCompleted:
		return "Completed"
	case StatusFailed:
		return "Failed"
	case StatusCancelled:
		return "Cancelled"
	case StatusExpired:
		return "Expired"
	default:
		return "Pending"
	}
}

func truncate(s string, maxLen int) string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	if maxLen <= 1 {
		return string(runes[:maxLen])
	}
	return string(runes[:maxLen-1]) + "…"
}
