package widget

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/services/vanadis-restate/internal/ericlient"
)

type mockWidgetSender struct {
	sendMsg    *discordgo.Message
	nilSendMsg bool
	sendErr    error
	editMsg    *discordgo.Message
	editErr    error
	deleteErr  error
	msgs       []*discordgo.Message
	msgsErr    error
	channel    *discordgo.Channel
	channelErr error

	lastSendChannelID string
	lastSendData      *discordgo.MessageSend
	lastSendContext   context.Context
	lastEditData      *discordgo.MessageEdit
	lastEditContext   context.Context
	lastDeleteID      string
	lastDeleteChannel string
}

func extractTestComponentsText(components []discordgo.MessageComponent) string {
	var lines []string
	for _, comp := range components {
		switch c := comp.(type) {
		case *discordgo.TextDisplay:
			lines = append(lines, strings.TrimSpace(c.Content))
		case *discordgo.Section:
			lines = append(lines, extractTestComponentsText(c.Components))
		case *discordgo.Container:
			lines = append(lines, extractTestComponentsText(c.Components))
		}
	}
	return strings.Join(lines, "\n")
}

func (m *mockWidgetSender) ChannelMessageSendComplex(channelID string, data *discordgo.MessageSend, opts ...discordgo.RequestOption) (*discordgo.Message, error) {
	m.lastSendChannelID = channelID
	m.lastSendData = data
	if len(opts) > 0 {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "/", http.NoBody)
		if err != nil {
			panic(err)
		}
		cfg := &discordgo.RequestConfig{Request: req}
		for _, opt := range opts {
			if opt != nil {
				opt(cfg)
			}
		}
		if cfg.Request != nil {
			m.lastSendContext = cfg.Request.Context()
		}
	}
	if m.sendErr != nil {
		return nil, m.sendErr
	}
	if m.nilSendMsg {
		return nil, nil
	}
	if m.sendMsg != nil {
		return m.sendMsg, nil
	}
	return &discordgo.Message{ID: "msg-default-new", ChannelID: channelID}, nil
}

func (m *mockWidgetSender) ChannelMessageEditComplex(edit *discordgo.MessageEdit, opts ...discordgo.RequestOption) (*discordgo.Message, error) {
	m.lastEditData = edit
	if len(opts) > 0 {
		req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, "/", http.NoBody)
		if err != nil {
			panic(err)
		}
		cfg := &discordgo.RequestConfig{Request: req}
		for _, opt := range opts {
			if opt != nil {
				opt(cfg)
			}
		}
		if cfg.Request != nil {
			m.lastEditContext = cfg.Request.Context()
		}
	}
	if m.editErr != nil {
		return nil, m.editErr
	}
	if m.editMsg != nil {
		return m.editMsg, nil
	}
	return &discordgo.Message{ID: edit.ID, ChannelID: edit.Channel}, nil
}

func (m *mockWidgetSender) ChannelMessages(_ string, _ int, _, _, _ string, _ ...discordgo.RequestOption) ([]*discordgo.Message, error) {
	if m.msgsErr != nil {
		return nil, m.msgsErr
	}
	return m.msgs, nil
}

func (m *mockWidgetSender) ChannelMessageDelete(channelID, messageID string, _ ...discordgo.RequestOption) error {
	m.lastDeleteChannel = channelID
	m.lastDeleteID = messageID
	return m.deleteErr
}

func (m *mockWidgetSender) Channel(_ string, _ ...discordgo.RequestOption) (*discordgo.Channel, error) {
	if m.channelErr != nil {
		return nil, m.channelErr
	}
	return m.channel, nil
}

// widgetSenderNow is the fixed clock shared by the sender tables below.
var widgetSenderNow = time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)

// widgetReq builds a status widget request with the given build status and one chunk per chunk status.
func widgetReq(status string, chunkStatuses ...string) ericlient.StatusWidgetRequest {
	req := ericlient.StatusWidgetRequest{Status: status}
	for _, s := range chunkStatuses {
		req.Chunks = append(req.Chunks, ericlient.StatusWidgetChunk{Status: s})
	}
	return req
}

// timedWidgetReq stamps req and its chunks as started at start; non-running chunks complete at end.
func timedWidgetReq(req ericlient.StatusWidgetRequest, start, end time.Time) ericlient.StatusWidgetRequest {
	req.StartedAt = start
	for i := range req.Chunks {
		req.Chunks[i].StartedAt = start
		if req.Chunks[i].Status != "running" {
			req.Chunks[i].CompletedAt = end
		}
	}
	return req
}

// msgs builds n channel messages m1..mn posted age before widgetSenderNow with the given flags.
func msgs(n int, age time.Duration, flags discordgo.MessageFlags) []*discordgo.Message {
	out := make([]*discordgo.Message, 0, n)
	for i := 1; i <= n; i++ {
		out = append(out, &discordgo.Message{ID: fmt.Sprintf("m%d", i), Timestamp: widgetSenderNow.Add(-age), Flags: flags})
	}
	return out
}

// newSenderDeliverer builds a deliverer whose default agent sends through sender (none when nil) and whose
// channel policy redirects every channel to redirectTo when it is set.
func newSenderDeliverer(sender *mockWidgetSender, redirectTo string) *DiscordWidgetDeliverer {
	senders := map[string]DiscordWidgetSender{}
	if sender != nil {
		senders[defaultAgent] = sender
	}
	return &DiscordWidgetDeliverer{
		agentSenders:          senders,
		nowFn:                 func() time.Time { return widgetSenderNow },
		channelPolicyResolver: func(string) (bool, string) { return redirectTo != "", redirectTo },
		resolvedChannels:      make(map[string]cachedResolvedChannel),
		channelMetaCache:      make(map[string]cachedChannelMeta),
	}
}

// senderMock returns the mock sender d routes agent to, or nil when there is none.
func senderMock(d *DiscordWidgetDeliverer, agent string) *mockWidgetSender {
	if d == nil {
		return nil
	}
	m, _ := d.agentSenders[normalizeRunnerAgent(agent)].(*mockWidgetSender)
	return m
}

func TestShouldSinkWidget(t *testing.T) {
	t.Parallel()
	cv2 := discordgo.MessageFlagsIsComponentsV2
	tests := []struct {
		name    string
		sender  *mockWidgetSender
		channel string
		msgID   string
		want    bool
	}{
		{name: "nil sender returns false", channel: "chan-1", msgID: "msg-1"},
		{name: "empty channel ID returns false", sender: &mockWidgetSender{}, msgID: "msg-1"},
		{name: "empty message ID returns false", sender: &mockWidgetSender{}, channel: "chan-1"},
		{name: "messages error returns false", sender: &mockWidgetSender{msgsErr: errors.New("fetch error")}, channel: "chan-1", msgID: "msg-1"},
		{name: "empty messages returns false", sender: &mockWidgetSender{msgs: msgs(0, 0, 0)}, channel: "chan-1", msgID: "msg-1"},
		{
			name: "fewer than threshold and recent returns false", sender: &mockWidgetSender{msgs: msgs(2, 5*time.Minute, 0)}, channel: "chan-1",
			msgID: "msg-1",
		},
		{
			name: "exactly 4 regular messages triggers sink", sender: &mockWidgetSender{msgs: msgs(4, 5*time.Minute, 0)}, channel: "chan-1",
			msgID: "msg-1", want: true,
		},
		{
			name:   "Components V2 messages are ignored from count",
			sender: &mockWidgetSender{msgs: append(msgs(2, 5*time.Minute, cv2), msgs(2, 5*time.Minute, 0)...)}, channel: "chan-1", msgID: "msg-1",
		},
		{name: "self message ID is ignored from count", sender: &mockWidgetSender{msgs: msgs(4, 5*time.Minute, 0)}, channel: "chan-1", msgID: "m1"},
		{
			name: "idle threshold exceeded triggers sink with fewer messages", sender: &mockWidgetSender{msgs: msgs(1, 20*time.Minute, 0)},
			channel: "chan-1", msgID: "msg-1", want: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var sender DiscordWidgetSender
			if tc.sender != nil {
				sender = tc.sender
			}
			assert.Equal(t, tc.want, shouldSinkWidget(sender, tc.channel, tc.msgID, widgetSenderNow))
		})
	}
}

func TestWidgetMessageHasHeader(t *testing.T) {
	t.Parallel()
	cv2 := discordgo.MessageFlagsIsComponentsV2
	containerWithHeader := func(header string) []discordgo.MessageComponent {
		return []discordgo.MessageComponent{
			&discordgo.Container{
				Components: []discordgo.MessageComponent{
					&discordgo.TextDisplay{
						Content: header,
					},
				},
			},
		}
	}
	sectionWithHeader := func(header string) []discordgo.MessageComponent {
		return []discordgo.MessageComponent{
			&discordgo.Section{
				Components: []discordgo.MessageComponent{
					&discordgo.TextDisplay{
						Content: header,
					},
				},
			},
		}
	}

	tests := []struct {
		name       string
		msg        *discordgo.Message
		wantHeader string
		want       bool
	}{
		{name: "nil message returns false", wantHeader: "### Header", want: false},
		{
			name:       "message without Components V2 flag returns false",
			msg:        &discordgo.Message{Components: containerWithHeader("### Header")},
			wantHeader: "### Header",
			want:       false,
		},
		{
			name:       "empty wantHeader returns false",
			msg:        &discordgo.Message{Flags: cv2, Components: containerWithHeader("### Header")},
			wantHeader: "",
			want:       false,
		},
		{
			name:       "message with matching header in container returns true",
			msg:        &discordgo.Message{Flags: cv2, Components: containerWithHeader("### 🛠️ Build 1")},
			wantHeader: "### 🛠️ Build 1",
			want:       true,
		},
		{
			name:       "header comparison trims whitespace",
			msg:        &discordgo.Message{Flags: cv2, Components: containerWithHeader("  ### 🛠️ Build 1 \n")},
			wantHeader: "### 🛠️ Build 1",
			want:       true,
		},
		{
			name:       "message with matching header in section returns true",
			msg:        &discordgo.Message{Flags: cv2, Components: sectionWithHeader("### 🛠️ Build 1")},
			wantHeader: "### 🛠️ Build 1",
			want:       true,
		},
		{
			name:       "message with different header returns false",
			msg:        &discordgo.Message{Flags: cv2, Components: containerWithHeader("### 🛠️ Other Build")},
			wantHeader: "### 🛠️ Build 1",
			want:       false,
		},
		{
			name:       "message with empty components returns false",
			msg:        &discordgo.Message{Flags: cv2, Components: nil},
			wantHeader: "### 🛠️ Build 1",
			want:       false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := widgetMessageHasHeader(tc.msg, tc.wantHeader)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestDeliverStatusWidget(t *testing.T) {
	t.Parallel()
	notFoundErr := &discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusNotFound}}
	forbidden := &http.Response{StatusCode: http.StatusForbidden}
	foreignAuthor := &discordgo.APIErrorMessage{Code: 50005, Message: "Cannot edit a message authored by another user"}
	foreignAuthorErr := &discordgo.RESTError{Response: forbidden, Message: foreignAuthor}
	missingPermsErr := &discordgo.RESTError{Response: forbidden, Message: &discordgo.APIErrorMessage{Code: 50013, Message: "Missing Permissions"}}
	missingAccessErr := &discordgo.RESTError{Response: forbidden, Message: &discordgo.APIErrorMessage{Code: 50001, Message: "Missing Access"}}
	buried := msgs(1, 20*time.Minute, 0)
	errBoom := errors.New("boom")
	orphanCard := func(id, title string) *discordgo.Message {
		return &discordgo.Message{
			ID:    id,
			Flags: discordgo.MessageFlagsIsComponentsV2,
			Components: []discordgo.MessageComponent{
				&discordgo.Container{
					Components: []discordgo.MessageComponent{
						&discordgo.TextDisplay{
							Content: buildWidgetHeaderText(ericlient.StatusWidgetRequest{ChannelID: "chan-1", Title: title}),
						},
					},
				},
			},
		}
	}
	orphanBuild1 := []*discordgo.Message{orphanCard("msg-orphan-1", "Build 1")}
	orphanOtherBuild := []*discordgo.Message{orphanCard("msg-orphan-other", "Different Build")}

	type dwCase struct {
		name         string
		sender       *mockWidgetSender
		channel      string
		msgID        string
		skipSink     bool
		wantID       string
		wantErr      string
		wantSent     bool
		wantDeleteID string
	}
	row := func(name string, sender *mockWidgetSender, ch, msgID, wantID, wantErr string, wantSent bool, wantDel string, skipSink bool) dwCase {
		return dwCase{name: name, sender: sender, channel: ch, msgID: msgID, wantID: wantID, wantErr: wantErr, wantSent: wantSent, wantDeleteID: wantDel, skipSink: skipSink}
	}

	tests := []dwCase{
		row("nil sender returns error", nil, "chan-1", "", "", "discord widget sender is nil", false, "", false),
		row("empty channel ID returns error", &mockWidgetSender{}, "", "", "", "channel_id is required", false, "", false),
		row("new message success", &mockWidgetSender{sendMsg: &discordgo.Message{ID: "msg-new-123"}}, "chan-1", "", "msg-new-123", "", true, "", false),
		row("new message send failure", &mockWidgetSender{sendErr: errors.New("network failure")}, "chan-1", "", "", "failed to send status widget message", true, "", false),
		row("new message send nil message returns error", &mockWidgetSender{nilSendMsg: true}, "chan-1", "", "", "received nil message", true, "", false),
		row("edit existing message success", &mockWidgetSender{editMsg: &discordgo.Message{ID: "msg-orig-1"}}, "chan-1", "msg-orig-1", "msg-orig-1", "", false, "", false),
		row("edit existing message 404 recovers by creating new", &mockWidgetSender{editErr: notFoundErr, sendMsg: &discordgo.Message{ID: "msg-recreated-2"}}, "chan-1", "msg-deleted-1", "msg-recreated-2", "", true, "", false),
		row("edit existing message 404 recreate error fails", &mockWidgetSender{editErr: notFoundErr, sendErr: errors.New("recreate error")}, "chan-1", "msg-deleted-1", "", "failed to send new status widget message after 404 edit", true, "", false),
		row("edit existing message 404 recreate nil message fails", &mockWidgetSender{editErr: notFoundErr, nilSendMsg: true}, "chan-1", "msg-deleted-1", "", "received nil message", true, "", false),
		row("edit existing non-404 error fails", &mockWidgetSender{editErr: errors.New("edit permission denied")}, "chan-1", "msg-err-1", "", "failed to edit status widget message", false, "", false),
		row("edit foreign-authored message re-posts and deletes old", &mockWidgetSender{editErr: foreignAuthorErr, sendMsg: &discordgo.Message{ID: "msg-reposted-1"}}, "chan-1", "msg-foreign-1", "msg-reposted-1", "", true, "msg-foreign-1", false),
		row("edit foreign-authored message delete missing permissions still returns new ID", &mockWidgetSender{editErr: foreignAuthorErr, sendMsg: &discordgo.Message{ID: "msg-reposted-2"}, deleteErr: missingPermsErr}, "chan-1", "msg-foreign-2", "msg-reposted-2", "", true, "msg-foreign-2", false),
		row("edit foreign-authored message delete 404 still returns new ID", &mockWidgetSender{editErr: foreignAuthorErr, sendMsg: &discordgo.Message{ID: "msg-reposted-3"}, deleteErr: notFoundErr}, "chan-1", "msg-foreign-3", "msg-reposted-3", "", true, "msg-foreign-3", false),
		row("edit foreign-authored message delete other error still returns new ID", &mockWidgetSender{editErr: foreignAuthorErr, sendMsg: &discordgo.Message{ID: "msg-reposted-4"}, deleteErr: errBoom}, "chan-1", "msg-foreign-4", "msg-reposted-4", "", true, "msg-foreign-4", false),
		row("edit foreign-authored message re-post error fails", &mockWidgetSender{editErr: foreignAuthorErr, sendErr: errors.New("repost error")}, "chan-1", "msg-foreign-5", "", "failed to send new status widget message after foreign-author edit", true, "", false),
		row("edit foreign-authored message re-post nil message fails", &mockWidgetSender{editErr: foreignAuthorErr, nilSendMsg: true}, "chan-1", "msg-foreign-6", "", "after foreign-author edit: received nil message", true, "", false),
		row("edit missing access 403 fails without re-posting", &mockWidgetSender{editErr: missingAccessErr}, "chan-1", "msg-noaccess-1", "", "failed to edit status widget message msg-noaccess-1", false, "", false),
		row("buried message sinks by creating new and deleting old", &mockWidgetSender{msgs: buried, sendMsg: &discordgo.Message{ID: "msg-sunk-new"}}, "chan-1", "msg-buried-1", "msg-sunk-new", "", true, "msg-buried-1", false),
		row("buried message sink delete failure still succeeds", &mockWidgetSender{msgs: buried, sendMsg: &discordgo.Message{ID: "msg-sunk-new-2"}, deleteErr: errors.New("delete failed")}, "chan-1", "msg-buried-del-fail", "msg-sunk-new-2", "", true, "msg-buried-del-fail", false),
		row("buried message sink send failure falls back to edit in place", &mockWidgetSender{msgs: buried, sendErr: errors.New("sink failed"), editMsg: &discordgo.Message{ID: "msg-sink-fail"}}, "chan-1", "msg-sink-fail", "msg-sink-fail", "", true, "", false),
		row("buried message sink context deadline exceeded fails without fallback to edit", &mockWidgetSender{msgs: buried, sendErr: context.DeadlineExceeded, editMsg: &discordgo.Message{ID: "msg-sink-fail"}}, "chan-1", "msg-sink-fail", "", "failed to sink status widget message msg-sink-fail: context deadline exceeded", true, "", false),
		row("buried message sink context canceled fails without fallback to edit", &mockWidgetSender{msgs: buried, sendErr: context.Canceled, editMsg: &discordgo.Message{ID: "msg-sink-fail"}}, "chan-1", "msg-sink-fail", "", "failed to sink status widget message msg-sink-fail: context canceled", true, "", false),
		row("orphan card adoption edits newer matching card in place and deletes old", &mockWidgetSender{msgs: orphanBuild1, editMsg: &discordgo.Message{ID: "msg-orphan-1"}}, "chan-1", "msg-old-1", "msg-orphan-1", "", false, "msg-old-1", false),
		row("orphan card non-context edit failure falls back to editing old in place", &mockWidgetSender{msgs: orphanBuild1, editErr: errors.New("edit failed")}, "chan-1", "msg-old-fallback", "", "failed to edit status widget message msg-old-fallback", false, "", false),
		row("orphan card with different header does not adopt and edits old in place", &mockWidgetSender{msgs: orphanOtherBuild, editMsg: &discordgo.Message{ID: "msg-old-2"}}, "chan-1", "msg-old-2", "msg-old-2", "", false, "", false),
		row("buried message with skip_sink edits in place", &mockWidgetSender{msgs: buried, editMsg: &discordgo.Message{ID: "msg-buried-2"}}, "chan-1", "msg-buried-2", "msg-buried-2", "", false, "", true),
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var sender DiscordWidgetSender
			if tc.sender != nil {
				sender = tc.sender
			}
			req := ericlient.StatusWidgetRequest{ChannelID: tc.channel, MessageID: tc.msgID, Title: "Build 1", SkipSink: tc.skipSink}
			id, err := DeliverStatusWidget(sender, "example-owner", req, widgetSenderNow)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tc.wantID, id)
			var mock mockWidgetSender
			if tc.sender != nil {
				mock = *tc.sender
			}
			assert.Equal(t, tc.wantSent, mock.lastSendData != nil)
			assert.Equal(t, tc.wantDeleteID, mock.lastDeleteID)
		})
	}
}

func TestDeliverStatusWidget_ForceSink(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		sender       *mockWidgetSender
		skipSink     bool
		wantID       string
		wantErr      string
		wantSent     bool
		wantDeleteID string
	}{
		{
			name:         "force sink with zero messages below card posts new and deletes old",
			sender:       &mockWidgetSender{msgs: []*discordgo.Message{{ID: "msg-1"}}, sendMsg: &discordgo.Message{ID: "msg-sunk-1"}},
			wantID:       "msg-sunk-1",
			wantSent:     true,
			wantDeleteID: "msg-1",
		},
		{
			name:         "force sink bypasses skip_sink on quiet builds",
			sender:       &mockWidgetSender{sendMsg: &discordgo.Message{ID: "msg-sunk-2"}},
			skipSink:     true,
			wantID:       "msg-sunk-2",
			wantSent:     true,
			wantDeleteID: "msg-1",
		},
		{
			name:     "force sink context deadline exceeded fails without edit fallback",
			sender:   &mockWidgetSender{sendErr: context.DeadlineExceeded, editMsg: &discordgo.Message{ID: "msg-1"}},
			wantErr:  "failed to sink status widget message msg-1: context deadline exceeded",
			wantSent: true,
		},
		{
			name:     "force sink non-context send error falls back to edit in place",
			sender:   &mockWidgetSender{sendErr: errors.New("send failed"), editMsg: &discordgo.Message{ID: "msg-1"}},
			wantID:   "msg-1",
			wantSent: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := ericlient.StatusWidgetRequest{
				ChannelID: "chan-1",
				MessageID: "msg-1",
				Title:     "Build 1",
				SkipSink:  tc.skipSink,
				ForceSink: true,
			}
			id, err := DeliverStatusWidget(tc.sender, "example-owner", req, widgetSenderNow)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tc.wantID, id)
			assert.Equal(t, tc.wantSent, tc.sender.lastSendData != nil)
			assert.Equal(t, tc.wantDeleteID, tc.sender.lastDeleteID)
		})
	}
}

func TestDelivererDeliverStatusWidget(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		d        *DiscordWidgetDeliverer
		req      ericlient.StatusWidgetRequest
		ctx      context.Context
		wantID   string
		wantErr  string
		wantText []string
	}{
		{name: "nil deliverer returns error", req: ericlient.StatusWidgetRequest{ChannelID: "c1"}, wantErr: "discord widget deliverer is nil"},
		{
			name: "missing sender returns error", d: newSenderDeliverer(nil, ""), req: ericlient.StatusWidgetRequest{ChannelID: "c1"},
			wantErr: `no discord sender configured for agent "aerial"`,
		},
		{name: "empty channel returns error", d: newSenderDeliverer(&mockWidgetSender{}, ""), wantErr: "channel_id is required"},
		{
			name: "send stamps the deliverer clock and suppresses mentions",
			d:    newSenderDeliverer(&mockWidgetSender{sendMsg: &discordgo.Message{ID: "m-clock"}}, ""),
			req:  ericlient.StatusWidgetRequest{ChannelID: "chan-1", Title: "Build Clock @everyone"}, wantID: "m-clock",
			wantText: []string{"<t:1795089600:R>", "@everyone"},
		},
		{
			name:   "post-lock widget timeout derives bounded context",
			d:      newSenderDeliverer(&mockWidgetSender{sendMsg: &discordgo.Message{ID: "m-timeout"}}, ""),
			req:    ericlient.StatusWidgetRequest{ChannelID: "chan-1", Title: "Build Timeout"},
			ctx:    ericlient.WithWidgetTimeout(context.Background(), 10*time.Second),
			wantID: "m-timeout",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := tc.ctx
			if ctx == nil {
				ctx = context.Background()
			}
			id, err := tc.d.DeliverStatusWidget(ctx, tc.req)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tc.wantID, id)
			mock := senderMock(tc.d, tc.req.Agent)
			if tc.ctx != nil && mock != nil && mock.lastSendContext != nil {
				deadline, ok := mock.lastSendContext.Deadline()
				assert.True(t, ok)
				assert.LessOrEqual(t, time.Until(deadline), 10*time.Second)
				assert.Positive(t, time.Until(deadline))
			}
			if mock == nil || mock.lastSendData == nil {
				assert.Empty(t, tc.wantText)
				return
			}
			require.NotNil(t, mock.lastSendData.AllowedMentions)
			assert.Empty(t, mock.lastSendData.AllowedMentions.Parse)
			text := extractTestComponentsText(mock.lastSendData.Components)
			for _, want := range tc.wantText {
				assert.Contains(t, text, want)
			}
		})
	}
}

func TestDelivererDeliverStatusWidget_ReplacedMessageIDTracking(t *testing.T) {
	t.Parallel()
	buried := msgs(1, 20*time.Minute, 0)
	tests := []struct {
		name         string
		firstReq     ericlient.StatusWidgetRequest
		secondReq    ericlient.StatusWidgetRequest
		firstSender  *mockWidgetSender
		secondSender *mockWidgetSender
		wantFirstID  string
		wantSecondID string
		wantEditID   string
	}{
		{
			name: "sunk message forwards stale id to new id on subsequent call",
			firstReq: ericlient.StatusWidgetRequest{
				ID: "b-sink", ChannelID: "chan-1", MessageID: "old-sunk", Title: "Build 1",
			},
			secondReq: ericlient.StatusWidgetRequest{
				ID: "b-sink", ChannelID: "chan-1", MessageID: "old-sunk", Title: "Build 1",
			},
			firstSender: &mockWidgetSender{
				msgs:    buried,
				sendMsg: &discordgo.Message{ID: "new-sunk-msg", ChannelID: "chan-1"},
			},
			secondSender: &mockWidgetSender{
				editMsg: &discordgo.Message{ID: "new-sunk-msg", ChannelID: "chan-1"},
			},
			wantFirstID:  "new-sunk-msg",
			wantSecondID: "new-sunk-msg",
			wantEditID:   "new-sunk-msg",
		},
		{
			name: "404 recovered message forwards stale id on subsequent call",
			firstReq: ericlient.StatusWidgetRequest{
				ID: "b-404", ChannelID: "chan-1", MessageID: "old-404", Title: "Build 1",
			},
			secondReq: ericlient.StatusWidgetRequest{
				ID: "b-404", ChannelID: "chan-1", MessageID: "old-404", Title: "Build 1",
			},
			firstSender: &mockWidgetSender{
				editErr: &discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusNotFound}},
				sendMsg: &discordgo.Message{ID: "new-404-msg", ChannelID: "chan-1"},
			},
			secondSender: &mockWidgetSender{
				editMsg: &discordgo.Message{ID: "new-404-msg", ChannelID: "chan-1"},
			},
			wantFirstID:  "new-404-msg",
			wantSecondID: "new-404-msg",
			wantEditID:   "new-404-msg",
		},
		{
			name: "build id forwards empty message id to newly created message",
			firstReq: ericlient.StatusWidgetRequest{
				ID: "b-new", ChannelID: "chan-1", MessageID: "", Title: "Build 1",
			},
			secondReq: ericlient.StatusWidgetRequest{
				ID: "b-new", ChannelID: "chan-1", MessageID: "", Title: "Build 1",
			},
			firstSender: &mockWidgetSender{
				sendMsg: &discordgo.Message{ID: "created-build-msg", ChannelID: "chan-1"},
			},
			secondSender: &mockWidgetSender{
				editMsg: &discordgo.Message{ID: "created-build-msg", ChannelID: "chan-1"},
			},
			wantFirstID:  "created-build-msg",
			wantSecondID: "created-build-msg",
			wantEditID:   "created-build-msg",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d := newSenderDeliverer(tc.firstSender, "")
			id1, err1 := d.DeliverStatusWidget(context.Background(), tc.firstReq)
			require.NoError(t, err1)
			assert.Equal(t, tc.wantFirstID, id1)

			d.agentSenders[defaultAgent] = tc.secondSender
			id2, err2 := d.DeliverStatusWidget(context.Background(), tc.secondReq)
			require.NoError(t, err2)
			assert.Equal(t, tc.wantSecondID, id2)
			require.NotNil(t, tc.secondSender.lastEditData)
			assert.Equal(t, tc.wantEditID, tc.secondSender.lastEditData.ID)
		})
	}
}

func TestDeliverDirectMessageWithAgent(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		d           *DiscordWidgetDeliverer
		agent       string
		channelID   string
		content     string
		wantErr     string
		wantChannel string
		wantContent string
	}{
		{name: "nil deliverer returns error", channelID: "123456", content: "alert", wantErr: "discord widget deliverer is nil"},
		{
			name: "missing sender returns error", d: newSenderDeliverer(nil, ""), channelID: "123456", content: "alert",
			wantErr: `no discord sender configured for agent "aerial"`,
		},
		{name: "empty channel is no-op", d: newSenderDeliverer(&mockWidgetSender{}, ""), channelID: "   ", content: "alert"},
		{name: "empty content is no-op", d: newSenderDeliverer(&mockWidgetSender{}, ""), agent: "aerial", channelID: "123456", content: "   "},
		{
			name: "channel policy redirect when no_progress_cards", d: newSenderDeliverer(&mockWidgetSender{}, "999888"), channelID: "123456",
			content: "alert msg", wantChannel: "999888", wantContent: "alert msg",
		},
		{
			name: "successful send suppresses allowed mentions", d: newSenderDeliverer(&mockWidgetSender{}, ""), channelID: " 123456 ",
			content: " hello world ", wantChannel: "123456", wantContent: "hello world",
		},
		{
			name: "send error propagates", d: newSenderDeliverer(&mockWidgetSender{sendErr: errors.New("discord rate limited")}, ""),
			channelID: "123456", content: "hello world", wantErr: "failed to send direct discord message: discord rate limited",
			wantChannel: "123456", wantContent: "hello world",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.d.DeliverDirectMessageWithAgent(context.Background(), tc.agent, tc.channelID, tc.content)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
			} else {
				require.NoError(t, err)
			}
			var mock mockWidgetSender
			if m := senderMock(tc.d, tc.agent); m != nil {
				mock = *m
			}
			assert.Equal(t, tc.wantChannel, mock.lastSendChannelID)
			if mock.lastSendData == nil {
				assert.Empty(t, tc.wantContent)
				return
			}
			assert.Equal(t, tc.wantContent, mock.lastSendData.Content)
			require.NotNil(t, mock.lastSendData.AllowedMentions)
			assert.Empty(t, mock.lastSendData.AllowedMentions.Parse)
		})
	}
}

func TestDeleteStatusWidget(t *testing.T) {
	t.Parallel()
	notFound := &discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusNotFound}}
	missingPerms := &discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusForbidden}, Message: &discordgo.APIErrorMessage{Code: 50013}}
	tests := []struct {
		name        string
		d           *DiscordWidgetDeliverer
		channelID   string
		messageID   string
		wantErr     string
		wantChannel string
		wantDeleted string
	}{
		{name: "nil deliverer returns error", channelID: "123456", messageID: "m1", wantErr: "discord widget deliverer is nil"},
		{name: "missing sender returns error", d: newSenderDeliverer(nil, ""), channelID: "123456", messageID: "m1", wantErr: `no discord sender configured for agent "aerial"`},
		{name: "empty message id is a no-op", d: newSenderDeliverer(&mockWidgetSender{}, ""), channelID: "123456", messageID: " "},
		{name: "empty channel is a no-op", d: newSenderDeliverer(&mockWidgetSender{}, ""), channelID: " ", messageID: "m1"},
		{name: "deletes in the channel", d: newSenderDeliverer(&mockWidgetSender{}, ""), channelID: " 123456 ", messageID: " m1 ", wantChannel: "123456", wantDeleted: "m1"},
		{name: "deletes in the redirected channel", d: newSenderDeliverer(&mockWidgetSender{}, "999888"), channelID: "123456", messageID: "m1", wantChannel: "999888", wantDeleted: "m1"},
		{name: "already deleted message is a success", d: newSenderDeliverer(&mockWidgetSender{deleteErr: notFound}, ""), channelID: "123456", messageID: "m1", wantChannel: "123456", wantDeleted: "m1"},
		{name: "missing permission is logged not returned", d: newSenderDeliverer(&mockWidgetSender{deleteErr: missingPerms}, ""), channelID: "123456", messageID: "m1", wantChannel: "123456", wantDeleted: "m1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.d.DeleteStatusWidget(context.Background(), "", tc.channelID, tc.messageID)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantErr)
			} else {
				require.NoError(t, err)
			}
			var mock mockWidgetSender
			if m := senderMock(tc.d, ""); m != nil {
				mock = *m
			}
			assert.Equal(t, tc.wantChannel, mock.lastDeleteChannel)
			assert.Equal(t, tc.wantDeleted, mock.lastDeleteID)
		})
	}
}

func TestAccentColorAndStatusBadgeTable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		status     string
		expectHex  int
		expectIcon string
	}{
		{"completed", 0xA6E3A1, "✅"},
		{"deployed", 0xA6E3A1, "✅"},
		{"failed", 0xF38BA8, "❌"},
		{"ci_failed", 0xF38BA8, "❌"},
		{"cancelled", 0xF9E2AF, "⏳"},
		{"running", 0xCBA6F7, "🔨"},
		{"pr_opened", 0xCBA6F7, "👀"},
		{"merged", 0xCBA6F7, "🔀"},
		{"synced", 0xCBA6F7, "🔄"},
		{"deploying", 0xCBA6F7, "🚀"},
		{"pending", 0xCBA6F7, "⏳"},
	}

	for _, tc := range tests {
		t.Run(tc.status, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.expectHex, AccentColor(tc.status))
			assert.Equal(t, tc.expectIcon, statusBadge(tc.status))
		})
	}
}

func TestFormatChunkRuntimeSuffix(t *testing.T) {
	t.Parallel()
	started := time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)
	completed := started.Add(45 * time.Minute)

	tests := []struct {
		name           string
		chunk          ericlient.StatusWidgetChunk
		wantStage      progresscard.Stage
		wantTag        string
		wantTextSubstr string
	}{
		{
			name:           "action chunk without repo omits tag",
			chunk:          ericlient.StatusWidgetChunk{Mode: "action", Title: "Verify live", Status: "pending"},
			wantStage:      progresscard.StagePending,
			wantTag:        "",
			wantTextSubstr: "○ Verify live · *Queued*",
		},
		{
			name:           "action chunk with attached repair PR keeps repo tag",
			chunk:          ericlient.StatusWidgetChunk{Mode: "action", Repo: "aerial-config", PRNumber: 7, Title: "Verify live", Status: "running", StartedAt: started},
			wantStage:      progresscard.StageInProgress,
			wantTag:        "aerial-config",
			wantTextSubstr: "▸ **Verify live** `aerial-config`\n-# started <t:1795082400:R>",
		},
		{
			name:           "pr chunk without repo defaults to aerial tag",
			chunk:          ericlient.StatusWidgetChunk{Mode: "pr", Title: "Ship PR", Status: "completed", StartedAt: started, CompletedAt: completed},
			wantStage:      progresscard.StageDone,
			wantTag:        "aerial",
			wantTextSubstr: "✓ Ship PR `aerial` · *45m*",
		},
		{
			name:           "failed chunk with updated_at maps to StageFailed with duration",
			chunk:          ericlient.StatusWidgetChunk{Mode: "pr", Repo: "aerial", Title: "Broken", Status: "failed", StartedAt: started, UpdatedAt: completed},
			wantStage:      progresscard.StageFailed,
			wantTag:        "aerial",
			wantTextSubstr: "✕ **Broken** `aerial` · *45m*",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			step := buildWidgetChunkStep("example-owner", tc.chunk)
			assert.Equal(t, tc.wantStage, step.Stage)
			assert.Equal(t, tc.wantTag, step.Tag)
			comps := progresscard.Render(progresscard.Card{
				AccentColor: progresscard.ColorActive,
				Header:      "### Test",
				Steps:       []progresscard.Step{step},
				Now:         completed,
			})
			assert.Contains(t, extractTestComponentsText(comps), tc.wantTextSubstr)
		})
	}
}

func TestBuildWidgetChunkStep_DeployRemediation(t *testing.T) {
	t.Parallel()
	started := time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)
	completed := started.Add(15 * time.Minute)

	tests := []struct {
		name          string
		chunk         ericlient.StatusWidgetChunk
		wantStage     progresscard.Stage
		wantStarted   time.Time
		wantCompleted time.Time
		wantSubLines  []string
		wantLinkLabel string
	}{
		{
			name:          "deploy_failed without remediation count uses plain PR link",
			chunk:         ericlient.StatusWidgetChunk{Mode: "pr", Repo: "aerial", Title: "Deploy fix", Status: "deploy_failed", PRNumber: 42, ActiveStep: "Deployment failed — remediation in progress", StartedAt: started},
			wantStage:     progresscard.StageFailed,
			wantStarted:   started,
			wantSubLines:  []string{"Deployment failed — remediation in progress"},
			wantLinkLabel: "PR #42 ↗",
		},
		{
			name:          "deploy_failed with remediation count includes fix attempt label",
			chunk:         ericlient.StatusWidgetChunk{Mode: "pr", Repo: "aerial", Title: "Deploy fix", Status: "deploy_failed", PRNumber: 42, DeployRemediationCount: 2, ActiveStep: "Patching probe", StartedAt: started},
			wantStage:     progresscard.StageFailed,
			wantStarted:   started,
			wantSubLines:  []string{"Patching probe"},
			wantLinkLabel: "PR #42 ↗ (fix #2)",
		},
		{
			name:          "running repair PR with remediation count keeps fix attempt label",
			chunk:         ericlient.StatusWidgetChunk{Mode: "pr", Repo: "aerial", Title: "Deploy fix", Status: "running", PRNumber: 99, DeployRemediationCount: 1, StartedAt: started},
			wantStage:     progresscard.StageInProgress,
			wantStarted:   started,
			wantLinkLabel: "PR #99 ↗ (fix #1)",
		},
		{
			name:          "completed PR with remediation count keeps fix attempt label and duration",
			chunk:         ericlient.StatusWidgetChunk{Mode: "pr", Repo: "aerial", Title: "Deploy fix", Status: "completed", PRNumber: 99, DeployRemediationCount: 3, StartedAt: started, CompletedAt: completed},
			wantStage:     progresscard.StageDone,
			wantStarted:   started,
			wantCompleted: completed,
			wantLinkLabel: "PR #99 ↗ (fix #3)",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			step := buildWidgetChunkStep("example-owner", tc.chunk)
			assert.Equal(t, tc.wantStage, step.Stage)
			assert.Equal(t, tc.wantStarted, step.StartedAt)
			assert.Equal(t, tc.wantCompleted, step.CompletedAt)
			assert.Equal(t, tc.wantSubLines, step.SubLines)
			assert.Equal(t, tc.wantLinkLabel, step.LinkLabel)
		})
	}
	assert.False(t, isChunkTerminal("deploy_failed"))
	assert.True(t, isChunkActiveForRuntime("deploy_failed"))
}

// collapseFixture builds total chunks whose first done entries carry doneStatus and the rest run.
func collapseFixture(total, done int, doneStatus string) []ericlient.StatusWidgetChunk {
	chunks := make([]ericlient.StatusWidgetChunk, 0, total)
	for i := range total {
		st := "running"
		if i < done {
			st = doneStatus
		}
		chunks = append(chunks, ericlient.StatusWidgetChunk{ID: fmt.Sprintf("c%02d", i), Title: fmt.Sprintf("Chunk %02d", i), Status: st})
	}
	return chunks
}

func TestCollapseCompletedWidgetChunks(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		chunks        []ericlient.StatusWidgetChunk
		wantIDs       []string
		wantSummary   string
		wantCollapsed int
	}{
		{
			name: "ten or fewer chunks does not collapse",
			chunks: []ericlient.StatusWidgetChunk{
				{ID: "c1", Status: "merged"},
				{ID: "c2", Status: "running"},
			},
			wantIDs: []string{"c1", "c2"},
		},
		{
			name:          "twelve chunks with seven merged keeps last two done",
			chunks:        collapseFixture(12, 7, "merged"),
			wantIDs:       []string{"c05", "c06", "c07", "c08", "c09", "c10", "c11"},
			wantSummary:   "✅ ***5/12** earlier chunks completed and merged*",
			wantCollapsed: 5,
		},
		{
			name:          "twenty two chunks with nineteen done collapses seventeen",
			chunks:        collapseFixture(22, 19, "completed"),
			wantIDs:       []string{"c17", "c18", "c19", "c20", "c21"},
			wantSummary:   "✅ ***17/22** earlier chunks completed and merged*",
			wantCollapsed: 17,
		},
		{
			name:          "cancelled chunks count as done",
			chunks:        collapseFixture(11, 4, "cancelled"),
			wantIDs:       []string{"c02", "c03", "c04", "c05", "c06", "c07", "c08", "c09", "c10"},
			wantSummary:   "✅ ***2/11** earlier chunks completed and merged*",
			wantCollapsed: 2,
		},
		{
			name:    "more than ten chunks with only two done does not collapse",
			chunks:  collapseFixture(11, 2, "synced"),
			wantIDs: []string{"c00", "c01", "c02", "c03", "c04", "c05", "c06", "c07", "c08", "c09", "c10"},
		},
		{
			name:    "more than ten chunks with failed chunks keeps them visible",
			chunks:  collapseFixture(11, 9, "failed"),
			wantIDs: []string{"c00", "c01", "c02", "c03", "c04", "c05", "c06", "c07", "c08", "c09", "c10"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			active, summary, collapsed := collapseCompletedWidgetChunks(tc.chunks)
			assert.Equal(t, tc.wantCollapsed, collapsed)
			ids := make([]string, 0, len(active))
			for _, c := range active {
				ids = append(ids, c.ID)
			}
			assert.Equal(t, tc.wantIDs, ids)
			assert.Equal(t, tc.wantSummary, summary)
		})
	}
}

func TestIsWidgetCompletedTable(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		req  ericlient.StatusWidgetRequest
		want bool
	}{
		{"completed build with completed and merged chunks", widgetReq("completed", "completed", "merged"), true},
		{"failed build with terminal chunks", widgetReq("failed", "failed", "cancelled"), true},
		{"error build with terminal chunks", widgetReq("error", "error"), true},
		{"running build with terminal chunks returns false", widgetReq("running", "completed"), false},
		{"coding build with terminal chunks returns false", widgetReq("coding", "completed"), false},
		{"open pr build returns false", widgetReq("open", "completed"), false},
		{"pending build returns false", widgetReq("pending", "completed"), false},
		{"paused build returns false", widgetReq("paused", "completed"), false},
		{"stalled build returns false", widgetReq("stalled", "completed"), false},
		{"failed build with running chunk returns false", widgetReq("failed", "failed", "running"), false},
		{"completed build with running chunk returns false", widgetReq("completed", "running"), false},
		{"empty status and chunks returns false", widgetReq(""), false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, isWidgetCompleted(tc.req))
		})
	}
}

func TestBuildStatusWidgetComponents_FooterTable(t *testing.T) {
	t.Parallel()
	start := time.Date(2026, 11, 19, 10, 0, 0, 0, time.UTC)
	end := start.Add(45 * time.Minute)
	now := start.Add(60 * time.Minute)
	updatedSuffix := "Started <t:1795082400:R> · Updated <t:1795086000:R>"
	durationSuffix := "Started <t:1795082400:R> · Duration 45m"

	tests := []struct {
		name   string
		req    ericlient.StatusWidgetRequest
		want   string
		reject string
	}{
		{"zero started at with no chunks returns updated only", widgetReq("running"), "-# Updated <t:1795086000:R>", "done ·"},
		{"running build shows 0 of 1 done with started and updated", timedWidgetReq(widgetReq("running", "running"), start, end), "-# 0 of 1 done · " + updatedSuffix, "Duration"},
		{"completed build shows 1 of 1 done with duration footer", timedWidgetReq(widgetReq("completed", "completed"), start, end), "-# 1 of 1 done · " + durationSuffix, "Updated"},
		{"failed build with terminal chunks shows 0 of 1 done with duration footer", timedWidgetReq(widgetReq("failed", "failed"), start, end), "-# 0 of 1 done · " + durationSuffix, "Updated"},
		{
			"failed build with running chunk shows 0 of 2 done with started and updated", timedWidgetReq(widgetReq("failed", "failed", "running"), start, end),
			"-# 0 of 2 done · " + updatedSuffix, "Duration",
		},
		{
			"partial progress build shows 1 of 2 done with started and updated", timedWidgetReq(widgetReq("running", "completed", "running"), start, end),
			"-# 1 of 2 done · " + updatedSuffix, "Duration",
		},
		{
			"prep steps included in both done and total counts",
			func() ericlient.StatusWidgetRequest {
				r := timedWidgetReq(widgetReq("running", "completed", "running"), start, end)
				r.PrepSteps = []progresscard.Step{
					{Stage: progresscard.StageDone, Label: "Inspect schema"},
					{Stage: progresscard.StageDone, Label: "Author plan"},
				}
				return r
			}(),
			"-# 3 of 4 done · " + updatedSuffix, "Duration",
		},
		{
			"collapsed build footer counts collapsed done chunks in totals",
			func() ericlient.StatusWidgetRequest {
				r := timedWidgetReq(widgetReq("running"), start, end)
				r.Chunks = collapseFixture(12, 7, "merged")
				return r
			}(),
			"-# 7 of 12 done · " + updatedSuffix, "Duration",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			comps, err := BuildStatusWidgetComponents("example-owner", tc.req, now)
			require.NoError(t, err)
			text := extractTestComponentsText(comps)
			assert.Contains(t, text, tc.want)
			assert.NotContains(t, text, tc.reject)
		})
	}
}

func TestNewDiscordWidgetDelivererTokens(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		agent          string
		token          string
		environ        []string
		configPath     string
		wantOwner      string
		wantConfigPath string
		hasSession     bool
	}{
		{"token with Bot prefix", "", "Bot test-token", nil, "", "aerial", "", true},
		{"token without Bot prefix", "aerial", "test-token-raw", nil, " /custom/path ", "aerial", "/custom/path", true},
		{"token from environ", "", "", []string{"DISCORD_TOKEN=env-token"}, "", "aerial", "", true},
		{"empty token", "", "", nil, "", "aerial", "", false},
		{"blank environ token ignored", "", "", []string{"DISCORD_TOKEN=  "}, "", "aerial", "", false},
		{"sibling runner keys environ token under own agent", " Agent-Alpha ", "", []string{"DISCORD_TOKEN=env-token"}, "/share/agent-alpha/config.yaml", "agent-alpha", "/share/agent-alpha/config.yaml", true},
		{"sibling runner keys explicit token under own agent", "agent-alpha", "alpha-token", nil, "", "agent-alpha", "", true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d, err := NewDiscordWidgetDeliverer(tc.agent, tc.token, "example-owner", tc.environ, tc.configPath)
			require.NoError(t, err)
			assert.NotNil(t, d)
			assert.Equal(t, tc.wantConfigPath, d.configPath)
			if !tc.hasSession {
				assert.Nil(t, d.session)
				assert.NotContains(t, d.agentSenders, tc.wantOwner)
				return
			}
			require.NotNil(t, d.session)
			assert.Same(t, d.session, d.agentSenders[tc.wantOwner])
			got, sErr := d.senderForAgent(tc.wantOwner)
			require.NoError(t, sErr)
			assert.Same(t, d.session, got)
		})
	}
}

func TestDeliverStatusWidgetChannelSerialization(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name        string
		channelA    string
		channelB    string
		expectOrder []string
	}{
		{
			name:        "same channel deliveries are serialized sequentially",
			channelA:    "chan-shared",
			channelB:    "chan-shared",
			expectOrder: []string{"first-start", "first-end", "second-start", "second-end"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var (
				mu     sync.Mutex
				events []string
			)

			mock := &mockWidgetSender{
				sendMsg: &discordgo.Message{ID: "msg-sync"},
			}
			deliverer := &DiscordWidgetDeliverer{
				agentSenders: map[string]DiscordWidgetSender{"aerial": mock},
				nowFn:        func() time.Time { return now },
			}

			chStarted := make(chan struct{})
			chRelease := make(chan struct{})

			// Custom sender wrapper to track concurrency order
			firstSender := &mockSerializedSender{
				mock: mock,
				onSend: func() {
					mu.Lock()
					events = append(events, "first-start")
					mu.Unlock()
					close(chStarted)
					<-chRelease
					mu.Lock()
					events = append(events, "first-end")
					mu.Unlock()
				},
			}
			deliverer.agentSenders = map[string]DiscordWidgetSender{"aerial": firstSender}

			doneFirst := make(chan struct{})
			go func() {
				defer close(doneFirst)
				msgID, err := deliverer.DeliverStatusWidget(context.Background(), ericlient.StatusWidgetRequest{
					ChannelID: tc.channelA,
					Title:     "Build First",
				})
				if err != nil {
					t.Errorf("DeliverStatusWidget first failed: %v", err)
				}
				if msgID == "" {
					t.Errorf("DeliverStatusWidget first returned empty msgID")
				}
			}()

			<-chStarted

			secondSender := &mockSerializedSender{
				mock: mock,
				onSend: func() {
					mu.Lock()
					events = append(events, "second-start", "second-end")
					mu.Unlock()
				},
			}
			deliverer.agentSenders = map[string]DiscordWidgetSender{"aerial": secondSender}

			doneSecond := make(chan struct{})
			go func() {
				defer close(doneSecond)
				msgID, err := deliverer.DeliverStatusWidget(context.Background(), ericlient.StatusWidgetRequest{
					ChannelID: tc.channelB,
					Title:     "Build Second",
				})
				if err != nil {
					t.Errorf("DeliverStatusWidget second failed: %v", err)
				}
				if msgID == "" {
					t.Errorf("DeliverStatusWidget second returned empty msgID")
				}
			}()

			close(chRelease)
			<-doneFirst
			<-doneSecond

			mu.Lock()
			gotEvents := append([]string(nil), events...)
			mu.Unlock()

			assert.Equal(t, tc.expectOrder, gotEvents)
		})
	}
}

type mockSerializedSender struct {
	mock   *mockWidgetSender
	onSend func()
}

func (m *mockSerializedSender) ChannelMessageSendComplex(channelID string, data *discordgo.MessageSend, options ...discordgo.RequestOption) (*discordgo.Message, error) {
	if m.onSend != nil {
		m.onSend()
	}
	return m.mock.ChannelMessageSendComplex(channelID, data, options...)
}

func (m *mockSerializedSender) ChannelMessageEditComplex(edit *discordgo.MessageEdit, options ...discordgo.RequestOption) (*discordgo.Message, error) {
	return m.mock.ChannelMessageEditComplex(edit, options...)
}

func (m *mockSerializedSender) ChannelMessages(channelID string, limit int, beforeID, afterID, aroundID string, options ...discordgo.RequestOption) ([]*discordgo.Message, error) {
	return m.mock.ChannelMessages(channelID, limit, beforeID, afterID, aroundID, options...)
}

func (m *mockSerializedSender) ChannelMessageDelete(channelID, messageID string, options ...discordgo.RequestOption) error {
	return m.mock.ChannelMessageDelete(channelID, messageID, options...)
}

func TestDiscordWidgetDeliverer_AgentRouting(t *testing.T) {
	t.Parallel()

	mockAerial := &mockWidgetSender{}
	mockAlpha := &mockWidgetSender{}

	d := &DiscordWidgetDeliverer{
		agentSenders: map[string]DiscordWidgetSender{
			"aerial":      mockAerial,
			"agent-alpha": mockAlpha,
		},
	}
	alphaOnly := &DiscordWidgetDeliverer{
		agentSenders: map[string]DiscordWidgetSender{"agent-alpha": mockAlpha},
	}
	nilEntry := &DiscordWidgetDeliverer{
		agentSenders: map[string]DiscordWidgetSender{"aerial": nil},
	}

	tests := []struct {
		name       string
		deliverer  *DiscordWidgetDeliverer
		agent      string
		wantSender DiscordWidgetSender
		wantErr    bool
	}{
		{name: "nil deliverer errors", deliverer: nil, agent: "aerial", wantErr: true},
		{name: "empty agent resolves aerial", deliverer: d, agent: "", wantSender: mockAerial},
		{name: "aerial agent resolves aerial", deliverer: d, agent: "aerial", wantSender: mockAerial},
		{name: "agent is normalized", deliverer: d, agent: " Agent-Alpha ", wantSender: mockAlpha},
		{name: "agent-alpha resolves alpha", deliverer: d, agent: "agent-alpha", wantSender: mockAlpha},
		{name: "unknown agent never falls back to aerial", deliverer: d, agent: "agent-unknown", wantErr: true},
		{name: "default agent never falls back to a sibling", deliverer: alphaOnly, agent: "", wantErr: true},
		{name: "nil sender entry errors", deliverer: nilEntry, agent: "aerial", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := tc.deliverer.senderForAgent(tc.agent)
			if tc.wantErr {
				require.ErrorIs(t, err, ErrNoSenderForAgent)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.Same(t, tc.wantSender, got)
		})
	}

	newD := &DiscordWidgetDeliverer{agentSenders: map[string]DiscordWidgetSender{"aerial": mockAerial, "agent-beta": mockAlpha}}
	got, err := newD.senderForAgent("aerial")
	require.NoError(t, err)
	assert.Same(t, mockAerial, got)

	got, err = newD.senderForAgent("agent-beta")
	require.NoError(t, err)
	assert.Same(t, mockAlpha, got)
}

func newAlphaOnlyDeliverer(alpha DiscordWidgetSender, now time.Time) *DiscordWidgetDeliverer {
	return &DiscordWidgetDeliverer{
		agentSenders:          map[string]DiscordWidgetSender{"agent-alpha": alpha},
		nowFn:                 func() time.Time { return now },
		channelPolicyResolver: func(string) (bool, string) { return false, "" },
		resolvedChannels:      make(map[string]cachedResolvedChannel),
		channelMetaCache:      make(map[string]cachedChannelMeta),
	}
}

func TestDeliverStatusWidget_NoCrossAgentSender(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		agent string
	}{
		{name: "unconfigured sibling agent", agent: "agent-beta"},
		{name: "empty agent on sibling runner", agent: ""},
		{name: "default agent on sibling runner", agent: "aerial"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			alpha := &mockWidgetSender{sendMsg: &discordgo.Message{ID: "msg-alpha"}}
			d := newAlphaOnlyDeliverer(alpha, now)
			_, err := d.DeliverStatusWidget(context.Background(), ericlient.StatusWidgetRequest{Agent: tc.agent, ChannelID: "123456", MessageID: "msg-old", Title: "Build"})
			require.ErrorIs(t, err, ErrNoSenderForAgent)
			assert.Nil(t, alpha.lastSendData)
			assert.Nil(t, alpha.lastEditData)
			assert.Empty(t, alpha.lastDeleteID)
		})
	}
}

func TestDeliverDirectMessageWithAgent_NoCrossAgentSender(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		agent string
	}{
		{name: "unconfigured sibling agent", agent: "agent-beta"},
		{name: "empty agent on sibling runner", agent: ""},
		{name: "default agent on sibling runner", agent: "aerial"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			alpha := &mockWidgetSender{sendMsg: &discordgo.Message{ID: "msg-alpha"}}
			d := newAlphaOnlyDeliverer(alpha, now)
			err := d.DeliverDirectMessageWithAgent(context.Background(), tc.agent, "123456", "hello")
			require.ErrorIs(t, err, ErrNoSenderForAgent)
			assert.Nil(t, alpha.lastSendData)
		})
	}
}

func TestDiscoverAgentTokens(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		runner  string
		environ []string
		want    map[string]string
	}{
		{"default runner keys plain token under aerial", "", []string{"DISCORD_TOKEN=token-plain", "DISCORD_TOKEN_AGENT_ALPHA=token-alpha"}, map[string]string{"aerial": "token-plain", "agent-alpha": "token-alpha"}},
		{"explicit aerial runner keys plain token under aerial", "aerial", []string{"DISCORD_TOKEN=token-plain"}, map[string]string{"aerial": "token-plain"}},
		{"sibling runner keys plain token under itself", "agent-beta", []string{"DISCORD_TOKEN=token-plain"}, map[string]string{"agent-beta": "token-plain"}},
		{"sibling runner keeps explicit per-agent token", "agent-beta", []string{"DISCORD_TOKEN=token-plain", "DISCORD_TOKEN_AGENT_BETA=token-beta"}, map[string]string{"agent-beta": "token-beta"}},
		{"sibling runner without plain token", "agent-alpha", []string{"DISCORD_TOKEN_AGENT_ALPHA=token-alpha"}, map[string]string{"agent-alpha": "token-alpha"}},
		{"bot token fallback when plain token absent", "", []string{"DISCORD_BOT_TOKEN= token-bot "}, map[string]string{"aerial": "token-bot"}},
		{"plain token wins over bot token", "", []string{"DISCORD_BOT_TOKEN=token-bot", "DISCORD_TOKEN=token-plain"}, map[string]string{"aerial": "token-plain"}},
		{"malformed blank and empty-suffix entries skipped", "", []string{"NOEQUALS", "DISCORD_TOKEN_AGENT_ALPHA=", "DISCORD_TOKEN_=token-empty", "HOME=/root"}, map[string]string{}},
		{"nil environ yields no tokens", "", nil, map[string]string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, discoverAgentTokens(tc.runner, tc.environ))
		})
	}
}

func TestDiscordWidgetDeliverer_PerAgentConfigRedirection(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	rootCfgPath := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(rootCfgPath, []byte("system_channel: aerial-dev\n"), 0o600))
	agentAlphaDir := filepath.Join(dir, "services", "agent-alpha")
	require.NoError(t, os.MkdirAll(agentAlphaDir, 0o755))
	alphaCfg := "system_channel: agent-alpha-dev\nchannels:\n  general:\n    no_progress_cards: true\n"
	require.NoError(t, os.WriteFile(filepath.Join(agentAlphaDir, "config.yaml"), []byte(alphaCfg), 0o600))
	channelIDs := map[string]string{"agent-alpha-dev": "111111111111111111", "aerial-dev": "222222222222222222"}

	tests := []struct {
		name          string
		agent         string
		channelID     string
		wantChannelID string
	}{
		{name: "default agent uses root config without redirect", agent: "aerial", channelID: "general", wantChannelID: "general"},
		{name: "unspecified agent uses root config without redirect", agent: "", channelID: "general", wantChannelID: "general"},
		{
			name: "agent-alpha redirects no_progress_cards to agent-alpha-dev", agent: "agent-alpha", channelID: "general",
			wantChannelID: "111111111111111111",
		},
		{name: "agent-alpha does not redirect regular channel", agent: "agent-alpha", channelID: "lounge", wantChannelID: "lounge"},
		{name: "unconfigured sibling agent falls back to root config", agent: "agent-beta", channelID: "general", wantChannelID: "general"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			d, err := NewDiscordWidgetDeliverer("", "", "example-owner", nil, rootCfgPath)
			require.NoError(t, err)
			d.channelResolver = func(nameOrID string) (string, error) {
				if id, ok := channelIDs[nameOrID]; ok {
					return id, nil
				}
				return "", errors.New("channel not found")
			}
			d.agentSenders = map[string]DiscordWidgetSender{
				"agent-alpha": &mockWidgetSender{sendMsg: &discordgo.Message{ID: "msg-alpha"}},
				"aerial":      &mockWidgetSender{sendMsg: &discordgo.Message{ID: "msg-aerial"}},
				"agent-beta":  &mockWidgetSender{sendMsg: &discordgo.Message{ID: "msg-beta"}},
			}

			assert.Equal(t, tc.wantChannelID, d.redirectChannelIfNoProgressCards(tc.agent, tc.channelID))
			req := ericlient.StatusWidgetRequest{Agent: tc.agent, ChannelID: tc.channelID, Title: "Build"}
			_, sErr := d.DeliverStatusWidget(context.Background(), req)
			require.NoError(t, sErr)
			require.NoError(t, d.DeliverDirectMessageWithAgent(context.Background(), tc.agent, tc.channelID, "alert"))
			active := senderMock(d, tc.agent)
			require.NotNil(t, active)
			assert.Equal(t, tc.wantChannelID, active.lastSendChannelID)
		})
	}
}

func TestDiscordWidgetDeliverer_SessionResolutionForAgent(t *testing.T) {
	t.Parallel()
	alphaSess, err := discordgo.New("Bot fake-alpha-token")
	require.NoError(t, err)
	alphaSess.State = discordgo.NewState()
	require.NoError(t, alphaSess.State.GuildAdd(&discordgo.Guild{
		ID: "g-alpha",
		Channels: []*discordgo.Channel{
			{ID: "111111111111111111", Name: "agent-alpha-dev"},
		},
	}))
	for _, ch := range alphaSess.State.Guilds[0].Channels {
		require.NoError(t, alphaSess.State.ChannelAdd(ch))
	}

	aerialSess, err := discordgo.New("Bot fake-aerial-token")
	require.NoError(t, err)
	aerialSess.State = discordgo.NewState()
	require.NoError(t, aerialSess.State.GuildAdd(&discordgo.Guild{
		ID: "g-aerial",
		Channels: []*discordgo.Channel{
			{ID: "222222222222222222", Name: "aerial-dev"},
		},
	}))
	for _, ch := range aerialSess.State.Guilds[0].Channels {
		require.NoError(t, aerialSess.State.ChannelAdd(ch))
	}

	d := &DiscordWidgetDeliverer{
		session: aerialSess,
		agentSenders: map[string]DiscordWidgetSender{
			"aerial":      aerialSess,
			"agent-alpha": alphaSess,
		},
	}

	noSession := &DiscordWidgetDeliverer{}

	tests := []struct {
		name          string
		d             *DiscordWidgetDeliverer
		agent         string
		target        string
		wantChannelID string
	}{
		{
			name: "agent-alpha resolves from its own session", d: d, agent: "agent-alpha", target: "agent-alpha-dev",
			wantChannelID: "111111111111111111",
		},
		{name: "aerial resolves from default session", d: d, agent: "aerial", target: "aerial-dev", wantChannelID: "222222222222222222"},
		{name: "unknown agent falls back to default session", d: d, agent: "agent-beta", target: "aerial-dev", wantChannelID: "222222222222222222"},
		{name: "empty target returns fallback", d: noSession, target: " # ", wantChannelID: "fb"},
		{name: "snowflake target returns itself", d: noSession, target: "123456789012345678", wantChannelID: "123456789012345678"},
		{name: "name without any session returns fallback", d: noSession, target: "nonexistent-chan", wantChannelID: "fb"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.wantChannelID, tc.d.resolveChannelID(tc.agent, tc.target, "fb"))
		})
	}
}
