package discord

import (
	"testing"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/assert"
)

func TestExtractMessageEmbedsText(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		embeds []*discordgo.MessageEmbed
		want   string
	}{
		{name: "NilSlice", embeds: nil, want: ""},
		{name: "NilElement", embeds: []*discordgo.MessageEmbed{nil}, want: ""},
		{
			name: "TitleDescriptionFieldsAndFooter",
			embeds: []*discordgo.MessageEmbed{
				{
					Title:       "Alert",
					Description: "Service degraded",
					Fields: []*discordgo.MessageEmbedField{
						nil,
						{Name: "Host", Value: "quiet-zero"},
						{Name: "StatusOnly"},
						{Value: "ValueOnly"},
					},
					Footer: &discordgo.MessageEmbedFooter{Text: "Monitor"},
				},
			},
			want: "Alert\nService degraded\nHost: quiet-zero\nStatusOnly\nValueOnly\nMonitor",
		},
		{
			name: "URLFallbackWhenNoTitleOrDescription",
			embeds: []*discordgo.MessageEmbed{
				{URL: "https://example.com/report"},
			},
			want: "https://example.com/report",
		},
		{
			name: "MultipleEmbedsJoined",
			embeds: []*discordgo.MessageEmbed{
				{Title: "First"},
				{Description: "Second"},
			},
			want: "First\n\nSecond",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, ExtractMessageEmbedsText(tc.embeds))
		})
	}
}

func TestExtractMessageBodyText(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		msg  *discordgo.Message
		want string
	}{
		{name: "NilMessage", msg: nil, want: ""},
		{name: "PlainContent", msg: &discordgo.Message{Content: "hello world"}, want: "hello world"},
		{
			name: "ComponentsFallback",
			msg: &discordgo.Message{
				Components: []discordgo.MessageComponent{
					&discordgo.TextDisplay{Content: "Card title"},
				},
			},
			want: "Card title",
		},
		{
			name: "EmbedsFallback",
			msg: &discordgo.Message{
				Embeds: []*discordgo.MessageEmbed{
					{Title: "Embed title", Description: "Embed body"},
				},
			},
			want: "Embed title\nEmbed body",
		},
		{
			name: "EmptyComponentsFallsBackToEmbeds",
			msg: &discordgo.Message{
				Components: []discordgo.MessageComponent{nil},
				Embeds:     []*discordgo.MessageEmbed{{Description: "Only embed"}},
			},
			want: "Only embed",
		},
		{name: "EmptyMessage", msg: &discordgo.Message{}, want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, ExtractMessageBodyText(tc.msg))
		})
	}
}

func TestExtractMessageSnapshotsText(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		msg  *discordgo.Message
		want string
	}{
		{name: "NilMessage", msg: nil, want: ""},
		{name: "NoSnapshots", msg: &discordgo.Message{Content: "hi"}, want: ""},
		{
			name: "NilSnapshotMessageSkipped",
			msg: &discordgo.Message{
				MessageSnapshots: []discordgo.MessageSnapshot{{Message: nil}},
			},
			want: "",
		},
		{
			name: "SingleTextSnapshot",
			msg: &discordgo.Message{
				MessageSnapshots: []discordgo.MessageSnapshot{
					{Message: &discordgo.Message{Content: "Forwarded instructions"}},
				},
			},
			want: "[Forwarded message]\nForwarded instructions",
		},
		{
			name: "AttachmentOnlySnapshot",
			msg: &discordgo.Message{
				MessageSnapshots: []discordgo.MessageSnapshot{
					{
						Message: &discordgo.Message{
							Attachments: []*discordgo.MessageAttachment{
								{URL: "https://cdn.discordapp.com/attachments/1/2/screen.png"},
							},
						},
					},
				},
			},
			want: "[Forwarded message]",
		},
		{
			name: "ComponentsAndEmbedSnapshots",
			msg: &discordgo.Message{
				MessageSnapshots: []discordgo.MessageSnapshot{
					{
						Message: &discordgo.Message{
							Components: []discordgo.MessageComponent{
								&discordgo.TextDisplay{Content: "Build card text"},
							},
						},
					},
					{
						Message: &discordgo.Message{
							Embeds: []*discordgo.MessageEmbed{{Title: "Embed note"}},
						},
					},
				},
			},
			want: "[Forwarded message]\nBuild card text\n\n[Forwarded message]\nEmbed note",
		},
		{
			name: "EmptySnapshotWithEmptyAttachmentURLIgnored",
			msg: &discordgo.Message{
				MessageSnapshots: []discordgo.MessageSnapshot{
					{
						Message: &discordgo.Message{
							Attachments: []*discordgo.MessageAttachment{nil, {URL: ""}},
						},
					},
				},
			},
			want: "",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, ExtractMessageSnapshotsText(tc.msg, nil))
		})
	}
}

func TestExtractMessageSnapshotsText_CustomResolver(t *testing.T) {
	t.Parallel()
	msg := &discordgo.Message{
		MessageSnapshots: []discordgo.MessageSnapshot{
			{Message: &discordgo.Message{Content: "<@123> ping"}},
		},
	}
	got := ExtractMessageSnapshotsText(msg, func(m *discordgo.Message) string {
		return "@Aerial ping"
	})
	assert.Equal(t, "[Forwarded message]\n@Aerial ping", got)
}

func TestCombineContentWithSnapshots(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		content   string
		snapshots string
		want      string
	}{
		{name: "NoSnapshots", content: "hello", snapshots: "", want: "hello"},
		{name: "EmptyContent", content: "", snapshots: "[Forwarded message]\nhi", want: "[Forwarded message]\nhi"},
		{name: "BothPresent", content: "see below", snapshots: "[Forwarded message]\nhi", want: "see below\n\n[Forwarded message]\nhi"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, CombineContentWithSnapshots(tc.content, tc.snapshots))
		})
	}
}

func TestExtractMessageAttachments(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		msg  *discordgo.Message
		want []string
	}{
		{name: "NilMessage", msg: nil, want: nil},
		{
			name: "DirectAndSnapshotAttachments",
			msg: &discordgo.Message{
				Attachments: []*discordgo.MessageAttachment{
					nil,
					{URL: ""},
					{URL: "https://cdn.example/direct.png"},
				},
				MessageSnapshots: []discordgo.MessageSnapshot{
					{Message: nil},
					{
						Message: &discordgo.Message{
							Attachments: []*discordgo.MessageAttachment{
								{URL: "https://cdn.example/forwarded.png"},
								{URL: ""},
							},
						},
					},
				},
			},
			want: []string{
				"https://cdn.example/direct.png",
				"https://cdn.example/forwarded.png",
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, ExtractMessageAttachments(tc.msg))
		})
	}
}
