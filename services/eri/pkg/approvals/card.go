package approvals

import (
	"fmt"
	"strings"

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

	maxEmbedTitleLen       = 256
	maxEmbedDescriptionLen = 4096
	maxStepOutputLen       = 200
	buttonsPerRow          = 5
)

// RenderCard renders an Approval into a Discord MessageSend payload with redacted fields,
// status styling, optional expiry timestamp, and up to 2 ActionRows (5 buttons per row).
func RenderCard(a Approval) *discordgo.MessageSend {
	embed := buildEmbed(a)
	components := buildActionRows(a)
	return &discordgo.MessageSend{
		Embeds:          []*discordgo.MessageEmbed{embed},
		Components:      components,
		AllowedMentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}},
	}
}

// RenderCardEdit renders an Approval into a Discord MessageEdit payload for updating an existing card.
func RenderCardEdit(a Approval) *discordgo.MessageEdit {
	send := RenderCard(a)
	embeds := send.Embeds
	components := send.Components
	return &discordgo.MessageEdit{
		Channel:         a.ChannelID,
		ID:              a.MessageID,
		Embeds:          &embeds,
		Components:      &components,
		AllowedMentions: send.AllowedMentions,
	}
}

func buildEmbed(a Approval) *discordgo.MessageEmbed {
	title := truncate(strings.TrimSpace(delivery.RedactOutbound(a.Title)), maxEmbedTitleLen)
	if title == "" {
		title = "Action Approval"
	}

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

	desc := truncate(strings.Join(sections, "\n\n"), maxEmbedDescriptionLen)
	return &discordgo.MessageEmbed{
		Title:       title,
		Description: desc,
		Color:       statusColor(a.Status),
		Footer: &discordgo.MessageEmbedFooter{
			Text: statusLabel(a.Status) + " • " + a.ID,
		},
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
