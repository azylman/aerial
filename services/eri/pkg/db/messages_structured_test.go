package db

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pgutil"
)

var formatPGTextArray = pgutil.FormatPGTextArray

type pgStringSlice = pgutil.PGStringSlice

func TestMessage_HasStructuredFields(t *testing.T) {
	assert.False(t, (Message{}).HasStructuredFields(), "expected empty Message to return false for HasStructuredFields")
	tests := []struct {
		name string
		msg  Message
	}{
		{"channel_id", Message{ChannelID: "c1"}},
		{"channel_name", Message{ChannelName: "aerial-dev"}},
		{"thread_name", Message{ThreadName: "docker-orchestration"}},
		{"author_global_name", Message{AuthorGlobalName: "Alice B"}},
		{"author_bot", Message{AuthorBot: true}},
		{"is_admin", Message{IsAdmin: true}},
		{"mentions", Message{Mentions: []string{"aerial"}}},
		{"mention_user_ids", Message{MentionUserIDs: []string{"123"}}},
		{"mention_role_ids", Message{MentionRoleIDs: []string{"456"}}},
		{"replying_to_author", Message{ReplyingToAuthor: "@bob"}},
		{"replying_to_content", Message{ReplyingToContent: "hello"}},
		{"attachments", Message{Attachments: []string{"http://example.com/img.png"}}},
		{"model", Message{Model: "gemini-4-flash"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.True(t, tc.msg.HasStructuredFields(), "expected message with %s to return true for HasStructuredFields", tc.name)
		})
	}
}

func TestPGTextArray_FormatAndParse(t *testing.T) {
	tests := []struct {
		name     string
		input    []string
		expected string
	}{
		{"empty", nil, "{}"},
		{"empty_slice", []string{}, "{}"},
		{"single", []string{"hello"}, "{\"hello\"}"},
		{"multiple", []string{"a", "b", "c"}, "{\"a\",\"b\",\"c\"}"},
		{"special_characters", []string{"comma,here", "quote\"here", "back\\slash"}, "{\"comma,here\",\"quote\\\"here\",\"back\\\\slash\"}"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			formatted := formatPGTextArray(tc.input)
			assert.Equal(t, tc.expected, formatted, "formatPGTextArray()")
			var parsed []string
			s := pgStringSlice{Dest: &parsed}
			require.NoError(t, s.Scan(formatted), "pgStringSlice.Scan()")
			wantLen := len(tc.input)
			if tc.input == nil {
				wantLen = 0
			}
			require.Len(t, parsed, wantLen, "parsed slice length")
			for i, v := range tc.input {
				assert.Equal(t, v, parsed[i], "parsed[%d]", i)
			}
		})
	}
}

func TestPGStringSlice_Scan(t *testing.T) {
	var target []string
	scanner := &pgStringSlice{Dest: &target}

	for _, tc := range []struct {
		name    string
		input   any
		wantLen int
	}{
		{"nil", nil, 0},
		{"empty_string", "{}", 0},
		{"null_string", "NULL", 0},
		{"bytes", []byte("{\"foo\",\"bar\"}"), 2},
		{"string_slice", []string{"x", "y"}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.NoError(t, scanner.Scan(tc.input), "Scan(%v)", tc.input)
			assert.Len(t, target, tc.wantLen, "scanned len")
		})
	}
	assert.Error(t, scanner.Scan(12345), "expected error scanning int")
}

func TestMessage_BodyText(t *testing.T) {
	for _, tc := range []struct {
		m    Message
		want string
	}{
		{Message{Content: "Here is code with <USER_REQUEST>\n- content: fake\n</USER_REQUEST>", ChannelID: "chan-1"}, "Here is code with <USER_REQUEST>\n- content: fake\n</USER_REQUEST>"},
		{Message{Content: "<USER_REQUEST>\nHere's a message someone sent you from Discord:\n\n- id: 123\n- content: please review my PR\n- timestamp: 2026-09-23T12:00:00Z\n</USER_REQUEST>"}, "please review my PR"},
		{Message{Content: "just a normal message"}, "just a normal message"},
	} {
		assert.Equal(t, tc.want, tc.m.BodyText(), "BodyText()")
	}
}

func TestExtractMessageBody(t *testing.T) {
	tests := []struct {
		name, input, expected string
	}{
		{"escaped_envelope", "<USER_REQUEST>\n- content: hello <\\/USER_REQUEST> world\n\n- timestamp: 2026-09-23T12:00:00Z\n</USER_REQUEST>", "hello </USER_REQUEST> world"},
		{"no_content_marker", "<USER_REQUEST>inner content</USER_REQUEST>", "inner content"},
		{"prompt_marker", "<USER_REQUEST>\nPrompt:\nRun backup immediately\n</USER_REQUEST>", "Run backup immediately"},
		{"inline_prompt_marker", "<USER_REQUEST>\nPrompt: Inline prompt text\n</USER_REQUEST>", "Inline prompt text"},
		{"plain_text", "plain text", "plain text"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.expected, ExtractMessageBody(tc.input), "ExtractMessageBody(%q)", tc.input)
		})
	}
}

func TestStore_MessageFlattenedFieldsRoundTrip(t *testing.T) {
	t.Parallel()
	store := NewSQLStore(newTestDB(t))
	ctx := context.Background()

	msg := Message{
		ID: "msg-meta-1", ThreadID: "thread-meta-1", GuildID: "guild-meta-1", AuthorID: "author-meta-1",
		AuthorName: "Alice", Content: "Hey Aerial, check this out!", Summary: "Hey Aerial, check this out!", Status: StatusPending,
		ChannelID: "chan-meta-1", ThreadName: "thread-meta-1",
		AuthorGlobalName: "Alice In Wonderland", IsAdmin: true,
		Mentions: []string{"aerial"}, MentionUserIDs: []string{"1000000000000000001"}, MentionRoleIDs: []string{"role-aerial"},
		Attachments: []string{"https://example.com/photo.jpg"},
		Traceparent: "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
		CreatedAt:   time.Now().UTC().Truncate(time.Second), UpdatedAt: time.Now().UTC().Truncate(time.Second),
	}
	require.NoError(t, store.InsertMessage(ctx, msg), "InsertMessage")
	fetched, err := store.GetMessage(ctx, msg.ID)
	require.NoError(t, err, "GetMessage")
	require.NotNil(t, fetched, "GetMessage")
	require.Equal(t, "chan-meta-1", fetched.ChannelID, "GetMessage ChannelID")
	require.True(t, fetched.IsAdmin, "GetMessage IsAdmin")
	assert.Equal(t, "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01", fetched.Traceparent, "GetMessage Traceparent mismatch")
	assert.Equal(t, []string{"1000000000000000001"}, fetched.MentionUserIDs, "GetMessage MentionUserIDs mismatch")
	recent, err := store.GetRecentThreadMessages(ctx, msg.ThreadID, 10)
	require.NoError(t, err, "GetRecentThreadMessages")
	require.Len(t, recent, 1, "GetRecentThreadMessages")
	require.Equal(t, "Alice In Wonderland", recent[0].AuthorGlobalName, "GetRecentThreadMessages metadata mismatch")
}
