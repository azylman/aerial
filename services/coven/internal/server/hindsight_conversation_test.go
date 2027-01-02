package server

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/coven/internal/store"
)

func TestBuildHindsightConversationBatch_FallbacksAndAliases(t *testing.T) {
	t.Parallel()
	baseCfg := hindsightResolvedConfig{
		Enabled:               true,
		URL:                   "http://hindsight.invalid:8888",
		BankID:                "aerial-personal",
		EngineeringBankID:     "aerial-eng",
		EngineeringChannelIDs: []string{"ch-eng"},
	}
	assert.Empty(t, buildHindsightConversationBatch(baseCfg, "aerial", "th-1", nil).Items)
	req := buildHindsightConversationBatch(baseCfg, "aerial", "th-1", []store.ConversationMessage{
		{RowID: 3, ThreadID: "th-1", Content: "anonymous note"},
	})
	require.Len(t, req.Items, 1)
	assert.Equal(t, "Discord thread th-1 in channel th-1", req.Items[0].Context)
	assert.Equal(t, "unknown-author: anonymous note", req.Items[0].Content)
	assert.Equal(t, []string{"source:discord", "channel:th-1", "domain:personal"}, req.Items[0].Tags)

	aliasCfg := baseCfg
	aliasCfg.DefaultUserName = "Owner"
	aliasCfg.AssistantName = "Aria"
	aliasCfg.SpeakerAliases = map[string]string{
		"u-100":      "Casey",
		"sam_handle": "Sam",
		"bob":        "Robert",
		"old alias":  "Jordan",
	}
	aliasReq := buildHindsightConversationBatch(aliasCfg, "aerial", "th-2", []store.ConversationMessage{
		{RowID: 4, ThreadID: "th-2", AuthorID: "U-100", AuthorName: "casey_alt", AuthorGlobalName: "Casey Alt", IsAdmin: true, HasResponse: true, ReplyingToAuthor: "@bob", Content: "id match"},
		{RowID: 5, ThreadID: "th-2", AuthorID: "u-200", AuthorName: "SAM_HANDLE", AuthorGlobalName: "Sam Display", ReplyingToAuthor: "@carol", Content: "name match"},
		{RowID: 6, ThreadID: "th-2", AuthorID: "u-999", AuthorName: "attacker", AuthorGlobalName: "Old Alias", ReplyingToAuthor: "Old Alias", Content: "spoofed alias key"},
		{RowID: 7, ThreadID: "th-2", AuthorID: "u-888", AuthorGlobalName: "Casey", Content: "spoofed canonical value"},
		{RowID: 8, ThreadID: "th-2", AuthorID: "u-777", AuthorName: "imp_owner", AuthorGlobalName: "owner", Content: "spoofed default user"},
		{RowID: 9, ThreadID: "th-2", AuthorID: "u-666", AuthorName: "imp_bot", AuthorGlobalName: "ARIA", Content: "spoofed assistant"},
	})
	require.Len(t, aliasReq.Items, 1)
	assert.Equal(t, "discord:conv:aerial:th-2:4-9", aliasReq.Items[0].DocumentID)
	assert.Equal(t,
		"Casey (replying to Robert): id match\n"+
			"Sam (replying to @carol): name match\n"+
			"Old Alias (@attacker) (replying to Jordan): spoofed alias key\n"+
			"Casey (id:u-888): spoofed canonical value\n"+
			"owner (@imp_owner): spoofed default user\n"+
			"ARIA (@imp_bot): spoofed assistant",
		aliasReq.Items[0].Content,
	)
}

func TestFormatHindsightConversationMessages_AssistantReplies(t *testing.T) {
	t.Parallel()
	msgs := []store.ConversationMessage{
		{RowID: 1, ThreadID: "th-rep", AuthorName: "casey", Content: "first", ResponseText: "  helpful reply  "},
		{RowID: 2, ThreadID: "th-rep", AuthorName: "casey", Content: "empty", ResponseText: "   "},
		{RowID: 3, ThreadID: "th-rep", AuthorName: "casey", Content: "bracketed", ResponseText: "[NO_REPLY]"},
	}
	assert.Equal(t,
		"casey: first\nAria: helpful reply\ncasey: empty\ncasey: bracketed",
		formatHindsightConversationMessages(hindsightResolvedConfig{AssistantName: "Aria"}, "", msgs),
	)
	assert.Equal(t,
		"casey: first\nAssistant: helpful reply\ncasey: empty\ncasey: bracketed",
		formatHindsightConversationMessages(hindsightResolvedConfig{AssistantName: "   "}, "", msgs),
	)
}

func TestBuildHindsightConversationBatch_SiblingAttribution(t *testing.T) {
	t.Parallel()
	cfg := hindsightResolvedConfig{
		URL:             "http://hindsight.test:8888",
		BankID:          "shared-personal",
		DefaultUserName: "Owner",
		AssistantName:   "Aria",
		SpeakerAliases: map[string]string{
			"bot-b": "Bravo",
			"u-1":   "Casey",
		},
	}
	msgs := []store.ConversationMessage{
		{RowID: 5, ThreadID: "th-sib", ChannelID: "ch-2", AuthorID: "u-1", AuthorName: "casey", Content: "ping", ResponseText: "pong"},
	}
	tests := []struct {
		name        string
		cfg         hindsightResolvedConfig
		agent       string
		wantDocID   string
		wantContent string
		wantContext string
	}{
		{
			name:        "aliased sibling uses canonical alias",
			cfg:         cfg,
			agent:       "bot-b",
			wantDocID:   "discord:conv:bot-b:th-sib:5-5",
			wantContent: "Casey: ping\nBravo: pong",
			wantContext: "Discord thread th-sib in channel ch-2 — identities: Owner (the user), Bravo (the assistant)",
		},
		{
			name:        "unaliased sibling uses agent slug",
			cfg:         cfg,
			agent:       "bot-c",
			wantDocID:   "discord:conv:bot-c:th-sib:5-5",
			wantContent: "Casey: ping\nbot-c: pong",
			wantContext: "Discord thread th-sib in channel ch-2 — identities: Owner (the user), bot-c (the assistant)",
		},
		{
			name:        "default stack uses AssistantName",
			cfg:         cfg,
			agent:       "aerial",
			wantDocID:   "discord:conv:aerial:th-sib:5-5",
			wantContent: "Casey: ping\nAria: pong",
			wantContext: "Discord thread th-sib in channel ch-2 — identities: Owner (the user), Aria (the assistant)",
		},
		{
			name:        "default stack with empty AssistantName falls back to Assistant",
			cfg:         hindsightResolvedConfig{URL: "http://hindsight.test:8888", BankID: "shared-personal"},
			agent:       "aerial",
			wantDocID:   "discord:conv:aerial:th-sib:5-5",
			wantContent: "casey: ping\nAssistant: pong",
			wantContext: "Discord thread th-sib in channel ch-2",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := buildHindsightConversationBatch(tc.cfg, tc.agent, "th-sib", msgs)
			require.Len(t, req.Items, 1)
			assert.Equal(t, tc.wantDocID, req.DocumentID)
			assert.Equal(t, tc.wantContent, req.Items[0].Content)
			assert.Equal(t, tc.wantContext, req.Items[0].Context)
		})
	}
}

func TestFormatConversationSpeaker_ReservedSiblingName(t *testing.T) {
	t.Parallel()
	cfg := hindsightResolvedConfig{
		AssistantName: "Aria",
		SpeakerAliases: map[string]string{
			"bot-b": "Bravo",
		},
	}
	tests := []struct {
		name           string
		assistantLabel string
		msg            store.ConversationMessage
		want           string
	}{
		{
			name:           "colliding display name with unaliased sibling gets handle suffix",
			assistantLabel: resolveHindsightAssistantName(cfg, "bot-c"),
			msg:            store.ConversationMessage{AuthorID: "u-555", AuthorName: "imp_user", AuthorGlobalName: "BOT-C"},
			want:           "BOT-C (@imp_user)",
		},
		{
			name:           "colliding display name without distinct handle gets id suffix",
			assistantLabel: resolveHindsightAssistantName(cfg, "bot-c"),
			msg:            store.ConversationMessage{AuthorID: "u-556", AuthorName: "bot-c", AuthorGlobalName: "bot-c"},
			want:           "bot-c (id:u-556)",
		},
		{
			name:           "non-colliding display name stays unchanged",
			assistantLabel: resolveHindsightAssistantName(cfg, "bot-c"),
			msg:            store.ConversationMessage{AuthorID: "u-557", AuthorName: "pat", AuthorGlobalName: "Pat Doe"},
			want:           "Pat Doe",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, formatConversationSpeaker(cfg, tc.assistantLabel, tc.msg))
		})
	}
}
