package discord

import (
	"strings"

	"github.com/bwmarrin/discordgo"
)

const forwardedMessageHeader = "[Forwarded message]"

// ExtractMessageEmbedsText extracts readable markdown text from Discord message embeds.
func ExtractMessageEmbedsText(embeds []*discordgo.MessageEmbed) string {
	var blocks []string
	for _, emb := range embeds {
		if emb == nil {
			continue
		}
		var parts []string
		if title := strings.TrimSpace(emb.Title); title != "" {
			parts = append(parts, title)
		}
		if desc := strings.TrimSpace(emb.Description); desc != "" {
			parts = append(parts, desc)
		}
		for _, field := range emb.Fields {
			if field == nil {
				continue
			}
			name := strings.TrimSpace(field.Name)
			val := strings.TrimSpace(field.Value)
			switch {
			case name != "" && val != "":
				parts = append(parts, name+": "+val)
			case name != "":
				parts = append(parts, name)
			case val != "":
				parts = append(parts, val)
			}
		}
		if len(parts) == 0 {
			if u := strings.TrimSpace(emb.URL); u != "" {
				parts = append(parts, u)
			}
		}
		if emb.Footer != nil {
			if footer := strings.TrimSpace(emb.Footer.Text); footer != "" {
				parts = append(parts, footer)
			}
		}
		if len(parts) > 0 {
			blocks = append(blocks, strings.Join(parts, "\n"))
		}
	}
	return strings.Join(blocks, "\n\n")
}

// ExtractMessageBodyText extracts readable text for a single Discord message,
// falling back from Content to Components V2 text and then Embeds.
func ExtractMessageBodyText(m *discordgo.Message) string {
	if m == nil {
		return ""
	}
	if strings.TrimSpace(m.Content) != "" {
		return m.Content
	}
	if len(m.Components) > 0 {
		if extracted := ExtractMessageComponentsText(m.Components); extracted != "" {
			return extracted
		}
	}
	if len(m.Embeds) > 0 {
		if extracted := ExtractMessageEmbedsText(m.Embeds); extracted != "" {
			return extracted
		}
	}
	return m.Content
}

func hasAttachmentURL(attachments []*discordgo.MessageAttachment) bool {
	for _, a := range attachments {
		if a != nil && a.URL != "" {
			return true
		}
	}
	return false
}

// ExtractMessageSnapshotsText formats forwarded message snapshots into readable text blocks.
// If resolveFn is non-nil, it is used to resolve each snapshot message's body text; otherwise
// ExtractMessageBodyText is used.
func ExtractMessageSnapshotsText(m *discordgo.Message, resolveFn func(*discordgo.Message) string) string {
	if m == nil || len(m.MessageSnapshots) == 0 {
		return ""
	}
	if resolveFn == nil {
		resolveFn = ExtractMessageBodyText
	}
	var blocks []string
	for _, snap := range m.MessageSnapshots {
		if snap.Message == nil {
			continue
		}
		text := strings.TrimSpace(resolveFn(snap.Message))
		switch {
		case text != "":
			blocks = append(blocks, forwardedMessageHeader+"\n"+text)
		case hasAttachmentURL(snap.Message.Attachments):
			blocks = append(blocks, forwardedMessageHeader)
		}
	}
	return strings.Join(blocks, "\n\n")
}

// CombineContentWithSnapshots merges a message's primary content with extracted forwarded snapshot text.
func CombineContentWithSnapshots(content, snapshotsText string) string {
	if strings.TrimSpace(snapshotsText) == "" {
		return content
	}
	if strings.TrimSpace(content) == "" {
		return snapshotsText
	}
	return content + "\n\n" + snapshotsText
}

// ExtractMessageAttachments collects attachment URLs from a message and any forwarded snapshots.
func ExtractMessageAttachments(m *discordgo.Message) []string {
	if m == nil {
		return nil
	}
	var attachments []string
	for _, a := range m.Attachments {
		if a != nil && a.URL != "" {
			attachments = append(attachments, a.URL)
		}
	}
	for _, snap := range m.MessageSnapshots {
		if snap.Message == nil {
			continue
		}
		for _, a := range snap.Message.Attachments {
			if a != nil && a.URL != "" {
				attachments = append(attachments, a.URL)
			}
		}
	}
	return attachments
}
