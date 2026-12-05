package approvals

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"

	"github.com/azylman/aerial/services/eri/pkg/delivery"
)

const (
	colorPending   = 0x89b4fa
	colorExecuting = 0xf9e2af
	colorCompleted = 0xa6e3a1
	colorFailed    = 0xf38ba8
	colorCancelled = 0x6c7086
	colorExpired   = 0x9399b2

	maxCardTitleLen  = 256
	maxCardTextRunes = 4000
	maxStepOutputLen = 200
	buttonsPerRow    = 5
)

// RenderCard renders an Approval into a Discord Components V2 MessageSend payload with
// redacted fields, status accent color, optional expiry timestamp, and up to 2 ActionRows.
func RenderCard(a Approval) *discordgo.MessageSend {
	return &discordgo.MessageSend{
		Flags:           discordgo.MessageFlagsIsComponentsV2,
		Components:      []discordgo.MessageComponent{buildContainer(a)},
		AllowedMentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}},
	}
}

// RenderCardEdit renders an Approval into a Discord Components V2 MessageEdit payload for updating an existing card.
// Setting Embeds to a pointer to a nil slice marshals "embeds":null so Discord clears legacy embeds when
// converting pre-migration approval cards to Components V2.
func RenderCardEdit(a Approval) *discordgo.MessageEdit {
	send := RenderCard(a)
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

func buildContainer(a Approval) *discordgo.Container {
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
			icon := "✅"
			detail := strings.TrimSpace(delivery.RedactOutbound(res.Output))
			if !res.OK {
				icon = "❌"
				if errText := strings.TrimSpace(delivery.RedactOutbound(res.Error)); errText != "" {
					detail = errText
				}
			}
			line := fmt.Sprintf("%s `%s/%s`", icon, res.Server, res.Tool)
			if detail != "" {
				line += ": " + truncate(detail, maxStepOutputLen)
			}
			lines = append(lines, line)
		}
		sections = append(sections, strings.Join(lines, "\n"))
	}

	rows := buildActionRows(a)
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

func buildActionRows(a Approval) []discordgo.MessageComponent {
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
			row.Components = append(row.Components, discordgo.Button{
				Label:    label,
				Style:    buttonStyle(opt.Style),
				CustomID: customID,
				Disabled: disabled,
			})
		}
		rows = append(rows, row)
	}
	return rows
}

func buttonStyle(style string) discordgo.ButtonStyle {
	switch style {
	case StylePrimary:
		return discordgo.PrimaryButton
	case StyleSuccess:
		return discordgo.SuccessButton
	case StyleDanger:
		return discordgo.DangerButton
	default:
		return discordgo.SecondaryButton
	}
}

func statusColor(status string) int {
	switch status {
	case StatusPending:
		return colorPending
	case StatusExecuting:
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
