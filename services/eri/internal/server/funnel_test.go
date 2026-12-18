package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/internal/restateclient"
	"github.com/azylman/aerial/services/eri/pkg/classifier"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/interactions"
	"github.com/azylman/aerial/services/eri/pkg/metrics"
	"github.com/azylman/aerial/services/eri/pkg/queue"
)

var defaultFunnelMemberFetcher = funnelMemberFetcher

func init() {
	discordSessionOpener = func(dg *discordgo.Session) error { return nil }
	funnelMemberFetcher = func(s *discordgo.Session, guildID, userID string) (*discordgo.Member, error) {
		return &discordgo.Member{
			GuildID: guildID,
			User:    &discordgo.User{ID: userID},
			Roles:   []string{"mock-role-bot-123"},
		}, nil
	}
}

func setDiscordSessionOpenerForTest(t *testing.T, fn func(*discordgo.Session) error) {
	t.Helper()
	old := discordSessionOpener
	discordSessionOpener = fn
	t.Cleanup(func() { discordSessionOpener = old })
}

// newTestWorkerPool instantiates a fully isolated WorkerPool with mocked runner, notifier, and delivery hooks.
func newTestWorkerPool(store db.Store) *queue.WorkerPool {
	return queue.New(nil, queue.WorkerPoolConfig{
		Store: store,
		RunnerFunc: func(ctx context.Context, agyBin, prompt, sessionID, apiKey, model string, timeoutMinutes int) (string, string, int, error) {
			return `{"event":"result","result":{"status":"SUCCESS","response":"mock test response"}}`, "", 0, nil
		},
		VoiceRunnerFunc: func(ctx context.Context, prompt, sessionID string, onStatus func(status string)) (string, string, error) {
			return "mock voice response", sessionID, nil
		},
		VoiceStreamRunnerFunc: func(ctx context.Context, prompt, sessionID string, onStatus func(status string), onSentence func(sentence string)) (string, string, error) {
			if onSentence != nil {
				onSentence("mock voice response")
			}
			return "mock voice response", sessionID, nil
		},
		NotifierFunc: func(agyBin, apiKey, contextDescription string) string { return "mock notification" },
		DeliveryFunc: func(s *discordgo.Session, channelID, text string) error { return nil },
		TypingFunc:   func(s *discordgo.Session, channelID string) func() { return func() {} },
	})
}

// threadTarget pairs getOrCreateThreadID's two results so one assertion
// compares both.
type threadTarget struct {
	ID       string
	IsThread bool
}

func toThreadTarget(id string, isThread bool) threadTarget {
	return threadTarget{ID: id, IsThread: isThread}
}

func setupTestConfig(t *testing.T, yamlContent string) {
	t.Helper()
	tmpDir := t.TempDir()
	yamlPath := filepath.Join(tmpDir, "config.yaml")
	require.NoError(t, os.WriteFile(yamlPath, []byte(yamlContent), 0o644), "Failed to write test config.yaml")
	cfg, err := config.LoadConfigFromLookup(func(string) string { return "" }, yamlPath)
	require.NoError(t, err, "Failed to load test config from %s", yamlPath)
	SetFunnelConfig(cfg)
	t.Cleanup(func() { SetFunnelConfig(nil) })
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func addMockStateChannel(t *testing.T, s *discordgo.Session, ch *discordgo.Channel) {
	t.Helper()
	if ch == nil {
		return
	}
	if ch.GuildID != "" {
		if g, err := s.State.Guild(ch.GuildID); err != nil || g == nil {
			require.NoError(t, s.State.GuildAdd(&discordgo.Guild{ID: ch.GuildID}))
		}
	}
	require.NoError(t, s.State.ChannelAdd(ch))
}

func newMockDiscordSession(t *testing.T, rt roundTripperFunc, stateChannels ...*discordgo.Channel) *discordgo.Session {
	t.Helper()
	s, err := discordgo.New("Bot test-token")
	require.NoError(t, err, "failed to create discordgo session")
	s.StateEnabled = true
	s.State = discordgo.NewState()
	s.State.User = &discordgo.User{ID: "bot-123", Username: "Aerial"}
	for _, ch := range stateChannels {
		addMockStateChannel(t, s, ch)
	}
	if rt != nil {
		s.Client = &http.Client{Transport: rt}
	} else {
		s.Client = &http.Client{Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			return jsonHTTPResponse(http.StatusNotFound, `{"message":"not found"}`), nil
		})}
	}
	return s
}

func jsonHTTPResponse(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func assertResolveGuildID(t *testing.T, s *discordgo.Session) {
	t.Helper()
	assert.Empty(t, resolveGuildID(nil, nil), "Expected empty string for nil")
	assert.Equal(t, "direct-guild", resolveGuildID(nil, &discordgo.Message{GuildID: "direct-guild"}), "Expected direct-guild")

	queue.InvalidateChannelCache("cached-chan-99")
	defer queue.InvalidateChannelCache("cached-chan-99")
	queue.CacheDiscordChannel(&discordgo.Channel{ID: "cached-chan-99", GuildID: "cached-guild-99"})
	assert.Equal(t, "cached-guild-99", resolveGuildID(nil, &discordgo.Message{ChannelID: "cached-chan-99"}), "Expected cached-guild-99")

	require.NoError(t, s.State.GuildAdd(&discordgo.Guild{ID: "session-guild-77"}))
	require.NoError(t, s.State.ChannelAdd(&discordgo.Channel{ID: "session-chan-77", GuildID: "session-guild-77"}))
	assert.Equal(t, "session-guild-77", resolveGuildID(s, &discordgo.Message{ChannelID: "session-chan-77"}), "Expected session-guild-77")
	assert.Empty(t, resolveGuildID(s, &discordgo.Message{ChannelID: "unknown-chan"}), "Expected empty string for unknown channel")
}

func TestFunnelHelpers(t *testing.T) {
	setupTestConfig(t, `
model: "gemini-2.5-flash"
admin_users:
  - "user-admin"
channels:
  default:
    mode: "threads"
`)

	s := newMockDiscordSession(t, nil)

	_, err := defaultFunnelMemberFetcher(nil, "g1", "u1")
	assert.Error(t, err, "expected error for nil session")

	dmMsg := &discordgo.Message{
		ID:        "msg-1",
		ChannelID: "chan-dm",
		Content:   "Hello Aerial",
		Timestamp: time.Now(),
		Author:    &discordgo.User{ID: "user-1", Username: "testuser", Bot: false},
	}

	targetThreadID, isThread := getOrCreateThreadID(t.Context(), s, dmMsg)
	assert.Equal(t, "chan-dm", targetThreadID, "Expected DM targetThreadID chan-dm")
	assert.False(t, isThread, "Expected DM isThread false")

	mCreate := &discordgo.MessageCreate{Message: dmMsg}
	assert.True(t, isFunnelBotTargeted(s, mCreate), "Expected DM message to be bot targeted")

	// Default funcs verification
	assert.NoError(t, discordSessionOpener(&discordgo.Session{}), "unexpected error opening unconfigured discord session")
	memberSess := newMockDiscordSession(t, func(req *http.Request) (*http.Response, error) {
		if strings.HasSuffix(req.URL.Path, "/guilds/g1/members/u1") {
			return jsonHTTPResponse(http.StatusOK, `{"user":{"id":"u1"},"roles":["r-1"]}`), nil
		}
		return jsonHTTPResponse(http.StatusNotFound, `{"message":"not found"}`), nil
	})
	member, err := defaultFunnelMemberFetcher(memberSess, "g1", "u1")
	if assert.NoError(t, err, "default member fetcher") && assert.NotNil(t, member, "default member fetcher") && assert.NotNil(t, member.User, "default member fetcher user") {
		assert.Equal(t, "u1", member.User.ID, "default member fetcher user")
		assert.Equal(t, []string{"r-1"}, member.Roles, "default member fetcher roles")
	}

	assertResolveGuildID(t, s)

	seedSessionStateForIngress(nil, "", nil)
	seedSessionStateForIngress(s, "", nil)
	assert.True(t, isSelfOrNilMessage(nil, nil, ""), "expected isSelfOrNilMessage to return true for nil message")
	seedSessionStateForIngress(s, "bot-exists", nil) // m == nil
	require.NoError(t, s.State.GuildAdd(&discordgo.Guild{ID: "guild-already-present"}), "failed to add guild")
	seedSessionStateForIngress(s, "bot-exists", &discordgo.Message{GuildID: "guild-already-present"})
	seedSessionStateForIngress(s, "bot-exists", &discordgo.Message{GuildID: "guild-new-to-add"})

	sEmptyUser := &discordgo.Session{StateEnabled: true, State: discordgo.NewState()}
	seedSessionStateForIngress(sEmptyUser, "bot-new-id", nil)
	if assert.NotNil(t, sEmptyUser.State.User, "expected sEmptyUser.State.User to be seeded") {
		assert.Equal(t, "bot-new-id", sEmptyUser.State.User.ID, "expected sEmptyUser.State.User to be seeded")
	}
}

func TestIsFunnelBotTargeted(t *testing.T) {
	setupTestConfig(t, `
model: "gemini-2.5-flash"
admin_users:
  - "admin-123"
channels:
  default:
    mode: "threads"
    ignore_bots: false
  general:
    mode: "channel"
    ignore_bots: true
  bot-lab:
    mode: "channel"
    ignore_bots: false
  spam:
    mode: "ignore"
  "111999":
    mode: "ignore"
  muted-room:
    mode: "ignore"
  disabled-room:
    mode: "disabled"
  aerial-dev:
    mode: "threads"
`)

	s := newMockDiscordSession(t, nil)
	s.State.User = &discordgo.User{ID: "bot-self-id", Username: "AerialBot"}
	require.NoError(t, s.State.GuildAdd(&discordgo.Guild{ID: "guild-1"}), "failed to add guild")

	channels := []*discordgo.Channel{
		{ID: "chan-general", GuildID: "guild-1", Name: "general", Type: discordgo.ChannelTypeGuildText},
		{ID: "chan-bot-lab", GuildID: "guild-1", Name: "bot-lab", Type: discordgo.ChannelTypeGuildText},
		{ID: "chan-threads", GuildID: "guild-1", Name: "threads-chan", Type: discordgo.ChannelTypeGuildText},
		{ID: "chan-spam", GuildID: "guild-1", Name: "spam", Type: discordgo.ChannelTypeGuildText},
		{ID: "chan-muted", GuildID: "guild-1", Name: "muted-room", Type: discordgo.ChannelTypeGuildText},
		{ID: "111999", GuildID: "guild-1", Name: "random-snowflake", Type: discordgo.ChannelTypeGuildText},
		{ID: "chan-allowed", GuildID: "guild-1", Name: "general", Type: discordgo.ChannelTypeGuildText},
		{ID: "chan-dev-101", GuildID: "guild-1", Name: "aerial-dev", Type: discordgo.ChannelTypeGuildText},
		{ID: "thread-dev-999", GuildID: "guild-1", ParentID: "chan-dev-101", Name: "Discussion on Features", Type: discordgo.ChannelTypeGuildPublicThread},
		{ID: "thread-spam-888", GuildID: "guild-1", ParentID: "chan-spam", Name: "Spam Discussion Thread", Type: discordgo.ChannelTypeGuildPublicThread},
		{ID: "thread-sub-1", GuildID: "guild-1", ParentID: "chan-threads", Name: "sub-discussion", Type: discordgo.ChannelTypeGuildPublicThread},
	}
	for _, ch := range channels {
		require.NoError(t, s.State.ChannelAdd(ch), "failed to add channel")
	}

	user := func(id, username string, bot bool) *discordgo.User {
		return &discordgo.User{ID: id, Username: username, Bot: bot}
	}
	withMentions := func(users ...*discordgo.User) func(*discordgo.Message) {
		return func(m *discordgo.Message) { m.Mentions = users }
	}
	withRef := func(id string) func(*discordgo.Message) {
		return func(m *discordgo.Message) { m.ReferencedMessage = &discordgo.Message{ID: id} }
	}
	withMsgRef := func(id string) func(*discordgo.Message) {
		return func(m *discordgo.Message) { m.MessageReference = &discordgo.MessageReference{MessageID: id} }
	}
	withRoles := func(roles ...string) func(*discordgo.Message) {
		return func(m *discordgo.Message) { m.MentionRoles = roles }
	}
	funnelMsg := func(id, chanID, guildID, content string, author *discordgo.User, opts ...func(*discordgo.Message)) *discordgo.MessageCreate {
		m := &discordgo.Message{ID: id, ChannelID: chanID, GuildID: guildID, Content: content, Author: author}
		for _, opt := range opts {
			opt(m)
		}
		return &discordgo.MessageCreate{Message: m}
	}

	tests := []struct {
		name     string
		msg      *discordgo.MessageCreate
		expected bool
	}{
		{"nil message create", nil, false},
		{"nil inner message", &discordgo.MessageCreate{}, false},
		{"nil author", funnelMsg("1", "ch", "g", "hi", nil), false},
		{"bot self message", funnelMsg("msg-self", "chan-general", "guild-1", "I am responding", user("bot-self-id", "AerialBot", true)), false},
		{"channel mode user ambient", funnelMsg("msg-amb", "chan-general", "guild-1", "Just chatting about weather", user("user-1", "alice", false)), true},
		{"channel mode ignore_bots true with bot", funnelMsg("msg-bot-ign", "chan-general", "guild-1", "Automated CI alert", user("other-bot-id", "CiBot", true)), false},
		{"channel mode ignore_bots false with bot", funnelMsg("msg-bot-allowed", "chan-bot-lab", "guild-1", "Bot to bot ping", user("other-bot-id", "CiBot", true)), true},
		{"threads mode ambient without triggers", funnelMsg("msg-thr-amb", "chan-threads", "guild-1", "Hey everyone what is up", user("user-1", "alice", false)), false},
		{"threads mode with aerial keyword", funnelMsg("msg-kw-1", "chan-threads", "guild-1", "Hey aerial can you help?", user("user-1", "alice", false)), true},
		{"threads mode with gundam keyword", funnelMsg("msg-kw-2", "chan-threads", "guild-1", "Launch the gundam units", user("user-1", "alice", false)), true},
		{"threads mode with brain keyword", funnelMsg("msg-kw-3", "chan-threads", "guild-1", "Query the brain state", user("user-1", "alice", false)), true},
		{"threads mode with bot keyword", funnelMsg("msg-kw-4", "chan-threads", "guild-1", "Good bot thanks", user("user-1", "alice", false)), true},
		{"threads mode with mention", funnelMsg("msg-mention", "chan-threads", "guild-1", "Check this out", user("user-1", "alice", false), withMentions(user("bot-self-id", "AerialBot", false))), true},
		{"threads mode inside active thread", funnelMsg("msg-in-thread", "thread-sub-1", "guild-1", "Continuing discussion in thread", user("user-1", "alice", false)), true},
		{"ignored channel with mention", funnelMsg("msg-spam-1", "chan-spam", "guild-1", "Hey aerial help me here", user("user-1", "alice", false), withMentions(user("bot-self-id", "AerialBot", false))), false},
		{"mode ignore channel", funnelMsg("msg-muted-1", "chan-muted", "guild-1", "Hey aerial help me here", user("user-1", "alice", false), withMentions(user("bot-self-id", "AerialBot", false))), false},
		{"snowflake ignored channel", funnelMsg("msg-snow-1", "111999", "guild-1", "Hey aerial help me here", user("user-1", "alice", false), withMentions(user("bot-self-id", "AerialBot", false))), false},
		{"allowed channel with mention", funnelMsg("msg-allowed-1", "chan-allowed", "guild-1", "Hey aerial help me here", user("user-1", "alice", false), withMentions(user("bot-self-id", "AerialBot", false))), true},
		{"thread inherits whitelisted parent", funnelMsg("msg-dev-thread-1", "thread-dev-999", "guild-1", "Continuing discussion in whitelisted thread", user("user-1", "alice", false)), true},
		{"thread inherits ignored parent", funnelMsg("msg-spam-thread-1", "thread-spam-888", "guild-1", "Hey aerial answer me in spam thread", user("user-1", "alice", false), withMentions(user("bot-self-id", "AerialBot", false))), false},
		{"message with ReferencedMessage", funnelMsg("msg-ref-1", "chan-threads", "guild-1", "simple discussion without keyword", user("user-ref-1", "user1", false), withRef("ref-0")), true},
		{"message with MessageReference", funnelMsg("msg-ref-2", "chan-threads", "guild-1", "simple discussion with message reference", user("user-ref-2", "user2", false), withMsgRef("ref-0")), true},
		{"message with MentionRoles", funnelMsg("msg-role-1", "chan-threads", "guild-1", "hey team ping", user("user-role-1", "user1", false), withRoles("mock-role-bot-123")), true},
		{"direct message channel without guild", funnelMsg("msg-dm-1", "chan-dm-1", "", "Hello in private", user("user-dm-1", "alice", false)), true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, isFunnelBotTargeted(s, tt.msg), "isFunnelBotTargeted()")
		})
	}
}

func TestGetDiscordChannel(t *testing.T) {
	assert.Nil(t, getDiscordChannel(nil, ""), "Expected nil for empty channel ID")
	s := newMockDiscordSession(t, nil)
	assert.Nil(t, getDiscordChannel(s, "12345"), "Expected nil for non-existent channel")

	chOriginal := &discordgo.Channel{
		ID:       "chan-test-1",
		Name:     "test-channel",
		GuildID:  "guild-1",
		ParentID: "parent-1",
		Type:     discordgo.ChannelTypeGuildText,
	}
	queue.CacheDiscordChannel(chOriginal)
	defer queue.InvalidateChannelCache("chan-test-1")

	chFromCache := getDiscordChannel(nil, "chan-test-1")
	if assert.NotNil(t, chFromCache, "Failed to retrieve text channel from queue cache") {
		assert.Equal(t, "test-channel", chFromCache.Name, "text channel name from queue cache")
		assert.Equal(t, discordgo.ChannelTypeGuildText, chFromCache.Type, "text channel type from queue cache")
	}

	thOriginal := &discordgo.Channel{
		ID:       "thread-test-1",
		Name:     "test-thread",
		GuildID:  "guild-1",
		ParentID: "parent-1",
		Type:     discordgo.ChannelTypeGuildPublicThread,
	}
	queue.CacheDiscordChannel(thOriginal)
	defer queue.InvalidateChannelCache("thread-test-1")

	thFromCache := getDiscordChannel(nil, "thread-test-1")
	if assert.NotNil(t, thFromCache, "Failed to retrieve thread channel from queue cache") {
		assert.Equal(t, "test-thread", thFromCache.Name, "thread channel name from queue cache")
		assert.Equal(t, discordgo.ChannelTypeGuildPublicThread, thFromCache.Type, "thread channel type from queue cache")
	}

	sWithChan := newMockDiscordSession(t, nil, chOriginal)
	chFromSession := getDiscordChannel(sWithChan, "chan-test-1")
	if assert.NotNil(t, chFromSession, "Failed to retrieve channel from session state") {
		assert.Equal(t, "test-channel", chFromSession.Name, "channel name from session state")
	}

	sWithREST := newMockDiscordSession(t, roundTripperFunc(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "/channels/123456789012345678") {
			body, err := json.Marshal(&discordgo.Channel{ID: "123456789012345678", Name: "rest-chan"})
			if err != nil {
				return nil, err
			}
			return jsonHTTPResponse(http.StatusOK, string(body)), nil
		}
		return jsonHTTPResponse(http.StatusNotFound, "{}"), nil
	}))
	sWithREST.Token = "test-token"
	chREST := getDiscordChannel(sWithREST, "123456789012345678")
	if assert.NotNil(t, chREST, "expected rest-chan") {
		assert.Equal(t, "rest-chan", chREST.Name, "expected rest-chan")
	}
}

func assertThreadIDResolutionCases(t *testing.T, s *discordgo.Session) {
	t.Helper()
	assert.Equal(t, threadTarget{ID: "", IsThread: false}, toThreadTarget(getOrCreateThreadID(t.Context(), s, nil)), "Expected empty string and false for nil message")

	dmMsg := &discordgo.Message{ID: "msg-dm", ChannelID: "chan-dm", Content: "Hello Aerial", Author: &discordgo.User{ID: "user-1"}}
	assert.Equal(t, threadTarget{ID: "chan-dm", IsThread: false}, toThreadTarget(getOrCreateThreadID(t.Context(), s, dmMsg)), "Expected DM to return chan-dm and false")

	msgGeneral := &discordgo.Message{ID: "msg-general-1", ChannelID: "111222333", GuildID: "guild-1", Content: "Hello in general", Author: &discordgo.User{ID: "user-1", Username: "alice"}}
	assert.Equal(t, threadTarget{ID: "111222333", IsThread: false}, toThreadTarget(getOrCreateThreadID(t.Context(), s, msgGeneral)), "Expected channel mode to return 111222333 and false")

	msgInThread := &discordgo.Message{ID: "msg-thread-1", ChannelID: "thread-444", GuildID: "guild-1", Content: "Follow up in thread", Author: &discordgo.User{ID: "user-1", Username: "alice"}}
	assert.Equal(t, threadTarget{ID: "thread-444", IsThread: true}, toThreadTarget(getOrCreateThreadID(t.Context(), s, msgInThread)), "Expected existing thread to return thread-444 and true")
}

func assertThreadSummarizeFailureAndSaturation(t *testing.T, sNoToken *discordgo.Session, msgDev *discordgo.Message) {
	t.Helper()
	clsErr := classifier.New(currentFunnelConfig())
	clsErr.LLMFunc = func(ctx context.Context, model, prompt string) (string, error) {
		return "", errors.New("summarizer forced failure")
	}
	pool := queue.New(currentFunnelConfig(), queue.WorkerPoolConfig{Classifier: clsErr, Store: newTestStore(t)})
	SetFunnelPool(pool)
	defer SetFunnelPool(nil)

	assert.Equal(t, threadTarget{ID: "chan-threads-555", IsThread: false}, toThreadTarget(getOrCreateThreadID(t.Context(), sNoToken, msgDev, true)), "expected chan-threads-555 and false on summarizer failure")

	titleSummarizeSem <- struct{}{}
	titleSummarizeSem <- struct{}{}
	defer func() {
		<-titleSummarizeSem
		<-titleSummarizeSem
	}()
	assert.Equal(t, threadTarget{ID: "chan-threads-555", IsThread: false}, toThreadTarget(getOrCreateThreadID(t.Context(), sNoToken, msgDev, true)), "expected chan-threads-555 and false when semaphore saturated")
}

func TestGetOrCreateThreadID_ModesAndCaching(t *testing.T) {
	setupTestConfig(t, `
model: "gemini-2.5-flash"
admin_users:
  - "admin-123"
channels:
  default:
    mode: "threads"
  general:
    mode: "channel"
  "111222333":
    mode: "channel"
`)

	s := newMockDiscordSession(t, nil)
	require.NoError(t, s.State.GuildAdd(&discordgo.Guild{ID: "guild-1"}))
	require.NoError(t, s.State.ChannelAdd(&discordgo.Channel{ID: "111222333", GuildID: "guild-1", Name: "general", Type: discordgo.ChannelTypeGuildText}))
	require.NoError(t, s.State.ChannelAdd(&discordgo.Channel{ID: "thread-444", GuildID: "guild-1", ParentID: "111222333", Name: "discussion-thread", Type: discordgo.ChannelTypeGuildPublicThread}))

	assertThreadIDResolutionCases(t, s)

	threadID1 := "th-cached-101"
	queue.InvalidateChannelCache(threadID1)
	defer queue.InvalidateChannelCache(threadID1)
	queue.CacheDiscordChannel(&discordgo.Channel{ID: threadID1, GuildID: "guild-1", ParentID: "chan-threads-555", Type: discordgo.ChannelTypeGuildPublicThread})
	assert.Equal(t, threadTarget{ID: threadID1, IsThread: true}, toThreadTarget(getOrCreateThreadID(t.Context(), s, &discordgo.Message{ID: threadID1, ChannelID: "chan-threads-555", GuildID: "guild-1"})), "Expected in-memory cache hit")

	threadID2 := "th-state-102"
	require.NoError(t, s.State.ChannelAdd(&discordgo.Channel{ID: threadID2, GuildID: "guild-1", ParentID: "chan-threads-555", Type: discordgo.ChannelTypeGuildPublicThread}))
	assert.Equal(t, threadTarget{ID: threadID2, IsThread: true}, toThreadTarget(getOrCreateThreadID(t.Context(), s, &discordgo.Message{ID: threadID2, ChannelID: "chan-threads-555", GuildID: "guild-1"})), "Expected session state hit")

	sNoToken := &discordgo.Session{State: discordgo.NewState()}
	require.NoError(t, sNoToken.State.GuildAdd(&discordgo.Guild{ID: "guild-1"}))
	require.NoError(t, sNoToken.State.ChannelAdd(&discordgo.Channel{ID: "chan-threads-555", GuildID: "guild-1", Name: "dev-chat", Type: discordgo.ChannelTypeGuildText}))
	msgDev := &discordgo.Message{ID: "msg-dev-1", ChannelID: "chan-threads-555", GuildID: "guild-1", Content: "Start a new thread please", Author: &discordgo.User{ID: "user-1", Username: "alice"}}
	assert.Equal(t, threadTarget{ID: "chan-threads-555", IsThread: false}, toThreadTarget(getOrCreateThreadID(t.Context(), sNoToken, msgDev)), "Expected threads mode without active REST to return chan-threads-555 and false")
	assert.Equal(t, threadTarget{ID: "chan-threads-555", IsThread: false}, toThreadTarget(getOrCreateThreadID(t.Context(), sNoToken, msgDev, false)), "expected chan-threads-555 and false with allowSummarize=false")

	assertThreadSummarizeFailureAndSaturation(t, sNoToken, msgDev)
}

type restRecoveryCase struct {
	name         string
	messageID    string
	content      string
	threadsCode  int
	threadsBody  string
	chCode       int
	chBody       string
	wantThreadID string
	wantIsThread bool
	checkCache   bool
	wantParentID string
}

func runRESTRecoveryCase(t *testing.T, guildID, parentChanID string, tt restRecoveryCase) {
	t.Helper()
	queue.InvalidateChannelCache(tt.messageID)
	defer queue.InvalidateChannelCache(tt.messageID)
	if tt.wantThreadID != parentChanID {
		queue.InvalidateChannelCache(tt.wantThreadID)
		defer queue.InvalidateChannelCache(tt.wantThreadID)
	}

	mockRT := func(threadsCode int, threadsBody string, chCode int, chBody string) roundTripperFunc {
		return func(req *http.Request) (*http.Response, error) {
			if strings.Contains(req.URL.Path, "/threads") {
				return jsonHTTPResponse(threadsCode, threadsBody), nil
			}
			if chCode != 0 && strings.Contains(req.URL.Path, "/channels/") {
				return jsonHTTPResponse(chCode, chBody), nil
			}
			return jsonHTTPResponse(http.StatusNotFound, "{}"), nil
		}
	}

	s := newMockDiscordSession(t, mockRT(tt.threadsCode, tt.threadsBody, tt.chCode, tt.chBody))
	require.NoError(t, s.State.GuildAdd(&discordgo.Guild{ID: guildID}))
	require.NoError(t, s.State.ChannelAdd(&discordgo.Channel{
		ID:      parentChanID,
		GuildID: guildID,
		Name:    "feature-requests",
		Type:    discordgo.ChannelTypeGuildText,
	}))

	m := &discordgo.Message{
		ID:        tt.messageID,
		ChannelID: parentChanID,
		GuildID:   guildID,
		Content:   tt.content,
		Author:    &discordgo.User{ID: "user-42", Username: "test-user"},
	}

	targetID, isThread := getOrCreateThreadID(t.Context(), s, m)
	require.Equal(t, tt.wantThreadID, targetID, "getOrCreateThreadID() thread ID")
	require.Equal(t, tt.wantIsThread, isThread, "getOrCreateThreadID() isThread")

	if tt.checkCache {
		snap, ok := queue.GetCachedChannel(tt.wantThreadID)
		require.True(t, ok, "Expected thread %q to be in queue cache", tt.wantThreadID)
		assert.True(t, snap.IsThread, "Unexpected cached thread metadata: %+v", snap)
		assert.Equal(t, tt.wantParentID, snap.ParentID, "Unexpected cached thread metadata")
	}
}

func TestGetOrCreateThreadID_RESTCreationAnd160004Recovery(t *testing.T) {
	setupTestConfig(t, `
model: "gemini-2.5-flash"
channels:
  default:
    mode: "threads"
`)

	guildID := "g-rest-1"
	parentChanID := "ch-rest-parent"

	tests := []restRecoveryCase{
		{"200 thread created successfully", "msg-200-ok", "deploy service", 200, `{"id":"th-created-200","guild_id":"g-rest-1","parent_id":"ch-rest-parent","name":"deploy-service","type":11}`, 0, "", "th-created-200", true, true, parentChanID},
		{"200 thread created with missing parent and guild", "msg-200-empty-parent", "start missing parent thread", 200, `{"id":"th-created-empty-parent","type":11}`, 0, "", "th-created-empty-parent", true, true, parentChanID},
		{"200 thread in guild missing from session state", "msg-200-other-guild", "start other guild thread", 200, `{"id":"th-created-other-guild","guild_id":"g-not-in-state","parent_id":"ch-rest-parent","type":11}`, 0, "", "th-created-other-guild", true, true, parentChanID},
		{"160004 thread already exists with channel re-fetch success", "200300400500600701", "test 160004 refetch", 400, `{"code":160004,"message":"Thread already exists"}`, 200, `{"id":"200300400500600701","guild_id":"g-rest-1","parent_id":"ch-rest-parent","type":11}`, "200300400500600701", true, true, parentChanID},
		{"160004 thread already exists with channel error fallback", "200300400500600702", "test 160004 fallback", 400, `{"code":160004,"message":"Thread already exists"}`, 0, "", "200300400500600702", true, true, parentChanID},
		{"160004 non-numeric message ID falls back without recovery", "not-a-numeric-snowflake", "test non-numeric", 400, `{"code":160004,"message":"Thread already exists"}`, 0, "", parentChanID, false, false, ""},
		{"REST forbidden 50001 error fallback", "msg-forbidden-1", "test forbidden", 403, `{"code":50001,"message":"Missing Access"}`, 0, "", parentChanID, false, false, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runRESTRecoveryCase(t, guildID, parentChanID, tt)
		})
	}
}

func TestConnectDiscordFunnel_OpenerRetry(t *testing.T) {
	oldBackoff := funnelRetryBackoff
	funnelRetryBackoff = 2 * time.Millisecond
	defer func() { funnelRetryBackoff = oldBackoff }()

	attempts := 0
	done := make(chan struct{})
	setDiscordSessionOpenerForTest(t, func(dg *discordgo.Session) error {
		attempts++
		if attempts == 1 {
			return errors.New("first open error")
		}
		if attempts == 2 {
			return errors.New("second open error")
		}
		select {
		case <-done:
		default:
			close(done)
		}
		return nil
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	s := connectDiscordFunnel(ctx, nil, nil, "mock-token-retry")
	require.NotNil(t, s, "Expected non-nil session")
	defer func() { _ = s.Close() }()

	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		require.FailNow(t, "Timed out waiting for retry loop")
	}
}

func TestConnectDiscordFunnel_OpenerContextCanceled(t *testing.T) {
	setDiscordSessionOpenerForTest(t, func(dg *discordgo.Session) error {
		return errors.New("mock open error")
	})

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	s := connectDiscordFunnel(ctx, nil, nil, "mock-token-ctx-cancel")
	require.NotNil(t, s, "Expected non-nil session")
	_ = s.Close()
}

func TestConnectDiscordFunnel_DisabledAndLifecycle(t *testing.T) {
	assert.Nil(t, connectDiscordFunnel(t.Context(), nil, nil, ""), "Expected nil session for empty token")

	cancelCtx, cancelFn := context.WithCancel(context.Background())
	cancelFn()
	assert.Nil(t, connectDiscordFunnel(cancelCtx, nil, nil, ""), "Expected nil session for empty token with canceled ctx")

	store := newTestStore(t)
	pool := newTestWorkerPool(store)
	pool.Start()
	defer pool.Stop()

	SetFunnelQuotaProvider(func() metrics.QuotaSnapshot { return metrics.QuotaSnapshot{} })
	t.Cleanup(func() { SetFunnelQuotaProvider(nil) })

	s := connectDiscordFunnel(cancelCtx, store, pool, "mock-valid-token")
	require.NotNil(t, s, "Expected non-nil discordgo.Session")
	defer func() { _ = s.Close() }()
	assert.Equal(t, 20*time.Second, s.Client.Timeout, "REST client timeout")
	assert.NotNil(t, s.Client.Transport, "want a traced REST transport")

	assert.NotNil(t, activeInteractionRouter.Load(), "Expected activeInteractionRouter to be initialized")
}

type hydrateDiscordSessionCase struct {
	name         string
	nilSession   bool
	nilState     bool
	token        string
	userStatus   int
	userBody     string
	guildsStatus int
	guildsBody   string
	wantErr      bool
	wantGuildID  string
	wantChanID   string
	wantThreadID string
	wantRoleID   string
}

func runHydrateSessionRoundTrip(req *http.Request, tc hydrateDiscordSessionCase) (*http.Response, error) {
	p := req.URL.Path
	switch {
	case strings.Contains(p, "/users/@me/guilds"):
		if tc.guildsStatus != 0 {
			return jsonHTTPResponse(tc.guildsStatus, tc.guildsBody), nil
		}
		return jsonHTTPResponse(http.StatusOK, `[]`), nil
	case strings.Contains(p, "/users/@me"):
		if tc.userStatus != 0 {
			return jsonHTTPResponse(tc.userStatus, tc.userBody), nil
		}
		return jsonHTTPResponse(http.StatusOK, `{"id":"bot-1"}`), nil
	case strings.Contains(p, "/roles"):
		return jsonHTTPResponse(http.StatusOK, `[{"id":"role-hydrated-1","name":"Admins"},null]`), nil
	case strings.Contains(p, "/threads/active"):
		return jsonHTTPResponse(http.StatusOK, `{"threads":[{"id":"th-hydrated-1","name":"Active Thread","type":11},null]}`), nil
	case strings.Contains(p, "/channels"):
		return jsonHTTPResponse(http.StatusOK, `[{"id":"ch-hydrated-1","name":"general","type":0},null]`), nil
	default:
		return jsonHTTPResponse(http.StatusOK, `{}`), nil
	}
}

func assertHydrateDiscordSessionCase(t *testing.T, tc hydrateDiscordSessionCase) {
	t.Helper()
	if tc.nilSession {
		require.NoError(t, hydrateDiscordSessionREST(nil), "unexpected error for nil session")
		return
	}

	s, err := discordgo.New("Bot " + tc.token)
	require.NoError(t, err, "failed to create session")
	s.StateEnabled = true
	s.State = discordgo.NewState()
	if tc.nilState {
		s.State = nil
	}

	s.Client = &http.Client{
		Transport: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			return runHydrateSessionRoundTrip(req, tc)
		}),
	}

	err = hydrateDiscordSessionREST(s)
	if tc.wantErr {
		require.Error(t, err, "hydrateDiscordSessionREST()")
	} else {
		require.NoError(t, err, "hydrateDiscordSessionREST()")
	}

	if tc.wantGuildID != "" {
		g, gErr := s.State.Guild(tc.wantGuildID)
		require.NoError(t, gErr, "expected guild %s in state", tc.wantGuildID)
		require.NotNil(t, g, "expected guild %s in state", tc.wantGuildID)
	}
	if tc.wantChanID != "" {
		_, ok := queue.GetCachedChannel(tc.wantChanID)
		assert.True(t, ok, "expected channel %s in channel cache", tc.wantChanID)
		_, cErr := s.State.Channel(tc.wantChanID)
		assert.NoError(t, cErr, "expected channel %s in session state", tc.wantChanID)
	}
	if tc.wantThreadID != "" {
		_, ok := queue.GetCachedChannel(tc.wantThreadID)
		assert.True(t, ok, "expected thread %s in channel cache", tc.wantThreadID)
		_, tErr := s.State.Channel(tc.wantThreadID)
		assert.NoError(t, tErr, "expected thread %s in session state", tc.wantThreadID)
	}
	if tc.wantRoleID != "" {
		_, rErr := s.State.Role(tc.wantGuildID, tc.wantRoleID)
		assert.NoError(t, rErr, "expected role %s in session state", tc.wantRoleID)
	}
}

func TestHydrateDiscordSessionREST(t *testing.T) {
	tests := []hydrateDiscordSessionCase{
		{
			name:       "NilSession",
			nilSession: true,
			wantErr:    false,
		},
		{
			name:    "EmptyToken",
			token:   "",
			wantErr: false,
		},
		{
			name:       "UserMeError",
			token:      "mock-token",
			userStatus: http.StatusInternalServerError,
			userBody:   `{"message":"internal error"}`,
			wantErr:    true,
		},
		{
			name:         "UserGuildsError",
			token:        "mock-token",
			userStatus:   http.StatusOK,
			userBody:     `{"id":"bot-hydrate-1","username":"Aerial"}`,
			guildsStatus: http.StatusBadGateway,
			guildsBody:   `{"message":"bad gateway"}`,
			wantErr:      true,
		},
		{
			name:         "EmptyGuildIDHandling",
			token:        "mock-token",
			userStatus:   http.StatusOK,
			userBody:     `{"id":"bot-hydrate-1","username":"Aerial"}`,
			guildsStatus: http.StatusOK,
			guildsBody:   `[{"id":""}]`,
			wantErr:      false,
		},
		{
			name:         "NilStateAutoInitialized",
			nilState:     true,
			token:        "mock-token",
			userStatus:   http.StatusOK,
			userBody:     `{"id":"bot-hydrate-1","username":"Aerial"}`,
			guildsStatus: http.StatusOK,
			guildsBody:   `[]`,
			wantErr:      false,
		},
		{
			name:         "SuccessfulHydration",
			token:        "mock-token",
			userStatus:   http.StatusOK,
			userBody:     `{"id":"bot-hydrate-1","username":"Aerial"}`,
			guildsStatus: http.StatusOK,
			guildsBody:   `[{"id":"g-hydrated-1","name":"Main Guild"}]`,
			wantErr:      false,
			wantGuildID:  "g-hydrated-1",
			wantChanID:   "ch-hydrated-1",
			wantThreadID: "th-hydrated-1",
			wantRoleID:   "role-hydrated-1",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assertHydrateDiscordSessionCase(t, tc)
		})
	}
}

type populateDiscordMessageCase struct {
	name                 string
	s                    *discordgo.Session
	m                    *discordgo.Message
	extraRoles           map[string]string
	wantEmpty            bool
	wantChannelID        string
	wantAuthorGlobalName string
	wantReplyingToAuthor string
	wantReplyingToCont   string
	wantMentionUserIDs   []string
	wantMentionRoleIDs   []string
	wantAttachments      []string
	wantMentionsContain  string
}

func assertPopulateDiscordMessageCase(t *testing.T, tc populateDiscordMessageCase) {
	t.Helper()
	var msg db.Message
	if tc.extraRoles != nil {
		populateDiscordMessageFields(tc.s, tc.m, &msg, tc.extraRoles)
	} else {
		populateDiscordMessageFields(tc.s, tc.m, &msg)
	}
	if tc.wantEmpty {
		assert.False(t, msg.HasStructuredFields(), "expected empty fields for nil message")
		return
	}
	assert.Equal(t, tc.wantChannelID, msg.ChannelID, "channel ID mismatch")
	if tc.wantAuthorGlobalName != "" {
		assert.Equal(t, tc.wantAuthorGlobalName, msg.AuthorGlobalName, "author global name mismatch")
	}
	assert.Equal(t, tc.wantReplyingToAuthor, msg.ReplyingToAuthor, "replyingToAuthor mismatch")
	assert.Equal(t, tc.wantReplyingToCont, msg.ReplyingToContent, "replyingToContent mismatch")
	if tc.wantMentionUserIDs != nil {
		assert.Equal(t, tc.wantMentionUserIDs, msg.MentionUserIDs, "mentionUserIDs mismatch")
	}
	if tc.wantMentionRoleIDs != nil {
		assert.Equal(t, tc.wantMentionRoleIDs, msg.MentionRoleIDs, "mentionRoleIDs mismatch")
	}
	if tc.wantAttachments != nil {
		assert.Equal(t, tc.wantAttachments, msg.Attachments, "attachments mismatch")
	}
	if tc.wantMentionsContain != "" {
		assert.Contains(t, msg.Mentions, tc.wantMentionsContain, "expected %q in mentions", tc.wantMentionsContain)
	}
}

func TestPopulateDiscordMessageFields(t *testing.T) {
	t.Parallel()
	s := newMockDiscordSession(t, nil)
	require.NoError(t, s.State.GuildAdd(&discordgo.Guild{
		ID:    "guild-1",
		Roles: []*discordgo.Role{{ID: "role-mod", Name: "Moderator"}},
	}), "failed to add guild")

	tests := []populateDiscordMessageCase{
		{
			name:      "NilMessage",
			m:         nil,
			wantEmpty: true,
		},
		{
			name: "StandardMessageWithPlainReference",
			s:    s,
			m: &discordgo.Message{
				ID: "msg-1", ChannelID: "chan-1", GuildID: "guild-1", Content: "test content",
				Author:            &discordgo.User{ID: "user-1", Username: "testuser\n", GlobalName: "Test User\r", Bot: false},
				ReferencedMessage: &discordgo.Message{Author: &discordgo.User{Username: "bob"}, Content: "hello ref", Attachments: []*discordgo.MessageAttachment{{URL: "https://example.com/ref.png"}}},
				Mentions:          []*discordgo.User{nil, {ID: "u-mention-1", Username: "alice\n"}},
				MentionRoles:      []string{"role-mod", "role-unknown"},
				Attachments:       []*discordgo.MessageAttachment{nil, {URL: "https://example.com/att.png"}, {URL: ""}},
			},
			extraRoles:           map[string]string{"role-unknown": "CustomRole"},
			wantChannelID:        "chan-1",
			wantAuthorGlobalName: "Test User\r",
			wantReplyingToAuthor: "@bob",
			wantReplyingToCont:   "hello ref [attachments: https://example.com/ref.png]",
			wantMentionUserIDs:   []string{"u-mention-1"},
			wantMentionRoleIDs:   []string{"role-mod", "role-unknown"},
			wantAttachments:      []string{"https://example.com/att.png"},
			wantMentionsContain:  "CustomRole",
		},
		{
			name: "ReferencedMessageWithComponentsV2BuildCard",
			s:    s,
			m: &discordgo.Message{
				ID: "msg-2", ChannelID: "chan-1", GuildID: "guild-1", Content: "replying to card",
				Author: &discordgo.User{ID: "user-2", Username: "cynthia"},
				ReferencedMessage: &discordgo.Message{
					Author:  &discordgo.User{Username: "aerial"},
					Content: "",
					Components: []discordgo.MessageComponent{
						&discordgo.Container{
							Components: []discordgo.MessageComponent{
								&discordgo.TextDisplay{Content: "### 🛠️ Vanadis Build: Feature Test"},
								&discordgo.Section{
									Components: []discordgo.MessageComponent{
										&discordgo.TextDisplay{Content: "✅ `aerial`: Finished chunk"},
									},
									Accessory: &discordgo.Button{
										Label: "PR #101 ↗",
										URL:   "https://github.com/azylman/aerial/pull/101",
									},
								},
							},
						},
					},
				},
			},
			wantChannelID:        "chan-1",
			wantReplyingToAuthor: "@aerial",
			wantReplyingToCont:   "### 🛠️ Vanadis Build: Feature Test\n✅ `aerial`: Finished chunk [PR #101 ↗](https://github.com/azylman/aerial/pull/101)",
		},
		{
			name: "ReferencedMessageNilAuthor",
			m: &discordgo.Message{
				ChannelID:         "chan-2",
				ReferencedMessage: &discordgo.Message{Content: "no author ref"},
			},
			wantChannelID:        "chan-2",
			wantReplyingToAuthor: "Unknown",
			wantReplyingToCont:   "no author ref",
		},
		{
			name: "ForwardedMessageSnapshotsAttachments",
			s:    s,
			m: &discordgo.Message{
				ID:        "msg-fwd-1",
				ChannelID: "chan-1",
				GuildID:   "guild-1",
				Content:   "",
				Author:    &discordgo.User{ID: "user-3", Username: "sender"},
				MessageReference: &discordgo.MessageReference{
					Type:      discordgo.MessageReferenceTypeForward,
					ChannelID: "chan-orig",
					MessageID: "msg-orig",
				},
				MessageSnapshots: []discordgo.MessageSnapshot{
					{
						Message: &discordgo.Message{
							Content: "static IP steps",
							Attachments: []*discordgo.MessageAttachment{
								{URL: "https://example.com/forwarded-screenshot.png"},
							},
						},
					},
				},
			},
			wantChannelID:   "chan-1",
			wantAttachments: []string{"https://example.com/forwarded-screenshot.png"},
		},
		{
			name: "ReferencedForwardedMessage",
			s:    s,
			m: &discordgo.Message{
				ID:        "msg-reply-fwd",
				ChannelID: "chan-1",
				GuildID:   "guild-1",
				Content:   "can you check this?",
				Author:    &discordgo.User{ID: "user-3", Username: "sender"},
				ReferencedMessage: &discordgo.Message{
					Author:  &discordgo.User{Username: "forwarder"},
					Content: "",
					MessageSnapshots: []discordgo.MessageSnapshot{
						{
							Message: &discordgo.Message{
								Content: "original steps",
								Attachments: []*discordgo.MessageAttachment{
									{URL: "https://example.com/fwd-ref.png"},
								},
							},
						},
					},
				},
			},
			wantChannelID:        "chan-1",
			wantReplyingToAuthor: "@forwarder",
			wantReplyingToCont:   "[Forwarded message]\noriginal steps [attachments: https://example.com/fwd-ref.png]",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertPopulateDiscordMessageCase(t, tc)
		})
	}
}

func TestResolveMessageContent(t *testing.T) {
	t.Parallel()
	s := newMockDiscordSession(t, nil)
	require.NoError(t, s.State.GuildAdd(&discordgo.Guild{
		ID:    "guild-1",
		Roles: []*discordgo.Role{{ID: "role-1", Name: "Admins", Mentionable: false}},
	}), "failed to add guild")
	require.NoError(t, s.State.ChannelAdd(&discordgo.Channel{ID: "chan-1", GuildID: "guild-1"}), "failed to add channel")

	sStateErr := &discordgo.Session{StateEnabled: true, State: discordgo.NewState()}

	tests := []struct {
		name       string
		s          *discordgo.Session
		m          *discordgo.Message
		extraRoles map[string]string
		want       string
	}{
		{
			name: "NilMessage",
			s:    nil,
			m:    nil,
			want: "",
		},
		{
			name: "UserMentionReplaced",
			s:    nil,
			m: &discordgo.Message{
				Content: "<@1542285964213358633> work on tasks 265, 263",
				Mentions: []*discordgo.User{
					{ID: "1542285964213358633", Username: "Zero"},
				},
			},
			want: "@Zero work on tasks 265, 263",
		},
		{
			name: "RoleAndUserMentionWithSession",
			s:    s,
			m: &discordgo.Message{
				ChannelID: "chan-1", GuildID: "guild-1", Content: "Pinging <@&role-1> and <@1542285964213358633>",
				Mentions:     []*discordgo.User{{ID: "1542285964213358633", Username: "Zero"}},
				MentionRoles: []string{"role-1"},
			},
			want: "Pinging @Admins and @Zero",
		},
		{
			name: "EmptyContentNoComponents",
			s:    nil,
			m:    &discordgo.Message{Content: ""},
			want: "",
		},
		{
			name: "FallbackStateError",
			s:    sStateErr,
			m: &discordgo.Message{
				ChannelID: "chan-not-found", Content: "Pinging <@1542285964213358633>",
				Mentions: []*discordgo.User{{ID: "1542285964213358633", Username: "Zero"}},
			},
			want: "Pinging @Zero",
		},
		{
			name: "RoleNotFoundLeavesOriginal",
			s:    s,
			m: &discordgo.Message{
				ChannelID: "chan-1", GuildID: "guild-1", Content: "Pinging <@&role-999>",
				MentionRoles: []string{"role-999"},
			},
			want: "Pinging <@&role-999>",
		},
		{
			name: "ExtraRoleProvided",
			s:    nil,
			m: &discordgo.Message{
				ChannelID: "chan-1", GuildID: "guild-1", Content: "Pinging <@&role-extra>",
				MentionRoles: []string{"role-extra"},
			},
			extraRoles: map[string]string{"role-extra": "ExtraRole"},
			want:       "Pinging @ExtraRole",
		},
		{
			name: "ComponentsV2_ExtractedAndMentionsReplaced",
			s:    s,
			m: &discordgo.Message{
				ChannelID: "chan-1", GuildID: "guild-1",
				Content: "",
				Mentions: []*discordgo.User{
					{ID: "1542285964213358633", Username: "Zero"},
				},
				MentionRoles: []string{"role-1"},
				Components: []discordgo.MessageComponent{
					&discordgo.Container{
						Components: []discordgo.MessageComponent{
							&discordgo.TextDisplay{
								Content: "Build review ping: <@1542285964213358633> and <@&role-1>",
							},
							&discordgo.Section{
								Components: []discordgo.MessageComponent{
									&discordgo.TextDisplay{Content: "Chunk 1: Done"},
								},
								Accessory: &discordgo.Button{
									Label: "PR #99 ↗",
									URL:   "https://github.com/azylman/aerial/pull/99",
								},
							},
						},
					},
				},
			},
			want: "Build review ping: @Zero and @Admins\nChunk 1: Done [PR #99 ↗](https://github.com/azylman/aerial/pull/99)",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var got string
			if tc.extraRoles != nil {
				got = resolveMessageContent(tc.s, tc.m, tc.extraRoles)
			} else {
				got = resolveMessageContent(tc.s, tc.m)
			}
			assert.Equal(t, tc.want, got, "resolveMessageContent()")
		})
	}
}

func TestResolveMessageContent_ForwardedSnapshots(t *testing.T) {
	t.Parallel()
	s := newMockDiscordSession(t, nil)
	require.NoError(t, s.State.GuildAdd(&discordgo.Guild{
		ID:    "guild-1",
		Roles: []*discordgo.Role{{ID: "role-1", Name: "Admins", Mentionable: false}},
	}), "failed to add guild")
	require.NoError(t, s.State.ChannelAdd(&discordgo.Channel{ID: "chan-1", GuildID: "guild-1"}), "failed to add channel")

	tests := []struct {
		name string
		s    *discordgo.Session
		m    *discordgo.Message
		want string
	}{
		{
			name: "ForwardedMessage_TextAndMentionsResolved",
			s:    s,
			m: &discordgo.Message{
				ChannelID: "chan-1",
				GuildID:   "guild-1",
				Content:   "",
				MessageReference: &discordgo.MessageReference{
					Type:      discordgo.MessageReferenceTypeForward,
					ChannelID: "chan-orig",
					MessageID: "msg-orig",
				},
				MessageSnapshots: []discordgo.MessageSnapshot{
					{
						Message: &discordgo.Message{
							Content:      "Check <@1542285964213358633> and <@&role-1>",
							Mentions:     []*discordgo.User{{ID: "1542285964213358633", Username: "Zero"}},
							MentionRoles: []string{"role-1"},
						},
					},
				},
			},
			want: "[Forwarded message]\nCheck @Zero and @Admins",
		},
		{
			name: "ForwardedMessage_AttachmentOnly",
			s:    s,
			m: &discordgo.Message{
				ChannelID: "chan-1",
				GuildID:   "guild-1",
				Content:   "",
				MessageSnapshots: []discordgo.MessageSnapshot{
					{
						Message: &discordgo.Message{
							Attachments: []*discordgo.MessageAttachment{
								{URL: "https://example.com/only-image.png"},
							},
						},
					},
				},
			},
			want: "[Forwarded message]",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, resolveMessageContent(tc.s, tc.m), "resolveMessageContent()")
		})
	}
}

func TestProcessFunnelMessageIngress_Scenarios(t *testing.T) {
	setupTestConfig(t, `
model: "gemini-2.5-flash"
channels:
  default:
    mode: "channel"
  chan-ignored:
    mode: "ignore"
`)

	type funnelScenarioCase struct {
		name, botUserID, sessionUser, authorID, channelID, guildID, msgID, wantResult, wantEnqueued string
	}
	fCase := func(name, botUserID, sessionUser, authorID, channelID, guildID, msgID, wantResult, wantEnqueued string) funnelScenarioCase {
		return funnelScenarioCase{name, botUserID, sessionUser, authorID, channelID, guildID, msgID, wantResult, wantEnqueued}
	}

	tests := []funnelScenarioCase{
		fCase("IgnoredSelfPayloadBotUser", "bot-123", "", "bot-123", "chan-main", "", "msg-self-arg", "ignored_self", ""),
		fCase("IgnoredSelfSessionUser", "", "session-bot-99", "session-bot-99", "chan-main", "", "msg-self-sess", "ignored_self", ""),
		fCase("IgnoredByPolicy", "", "", "user-normal", "chan-ignored", "", "msg-policy-ign", "ignored", ""),
		fCase("SuccessfulEnqueue", "", "", "user-normal", "chan-main", "", "msg-ok-enq", "enqueued", "msg-ok-enq"),
		fCase("SeedSessionStateWithGuild", "bot-seed", "", "user-normal", "chan-main", "g-seed-new", "msg-seed-ok", "enqueued", "msg-seed-ok"),
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var gotEnqueued string
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req queue.ThreadEnqueueRequest
				if err := json.NewDecoder(r.Body).Decode(&req); err == nil && req.Message != nil {
					gotEnqueued = req.Message.ID
				}
				_, _ = w.Write([]byte(`{"status":"accepted"}`))
			}))
			defer ts.Close()
			client := restateclient.NewRestateIngressClient(ts.URL, "aerial", ts.Client())

			s := newMockDiscordSession(t, nil)
			if tc.sessionUser != "" {
				s.State.User = &discordgo.User{ID: tc.sessionUser, Username: "AerialBot"}
			}

			m := &discordgo.Message{
				ID:        tc.msgID,
				ChannelID: tc.channelID,
				GuildID:   tc.guildID,
				Content:   "Hello Aerial",
				Author:    &discordgo.User{ID: tc.authorID, Username: "testuser"},
				Timestamp: time.Now().UTC(),
			}

			res, err := processFunnelMessageIngress(context.Background(), s, m, tc.botUserID, nil, client)
			require.NoError(t, err, "processFunnelMessageIngress error")
			require.Equal(t, tc.wantResult, res, "processFunnelMessageIngress result")
			require.Equal(t, tc.wantEnqueued, gotEnqueued, "enqueued message ID")
		})
	}
}

func TestProcessFunnelMessageIngress_Restate(t *testing.T) {
	tests := []struct {
		name       string
		serverResp string
		statusCode int
		emptyChan  bool
		wantResult string
		wantErr    bool
	}{
		{
			name:       "restate enqueue success",
			serverResp: `{"status":"ok","message_id":"msg-restate-1"}`,
			statusCode: http.StatusOK,
			wantResult: "enqueued",
		},
		{
			name:       "restate enqueue error",
			serverResp: `{"error":"restate down"}`,
			statusCode: http.StatusInternalServerError,
			wantErr:    true,
		},
		{
			name:      "empty target thread id returns error",
			emptyChan: true,
			wantErr:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.serverResp))
			}))
			defer ts.Close()

			client := restateclient.NewRestateIngressClient(ts.URL, "aerial", ts.Client())
			s := newMockDiscordSession(t, nil)
			s.State.User = &discordgo.User{ID: "bot-123", Username: "AerialBot"}

			chanID := "chan-dm"
			if tc.emptyChan {
				chanID = ""
			}
			m := &discordgo.Message{
				ID:        "msg-restate-1",
				ChannelID: chanID,
				GuildID:   "",
				Content:   "Hello Aerial via Restate",
				Author:    &discordgo.User{ID: "user-456", Username: "alice"},
				Timestamp: time.Now().UTC(),
			}

			res, err := processFunnelMessageIngress(context.Background(), s, m, "bot-123", nil, client)
			if tc.wantErr {
				require.Error(t, err, "expected error")
			} else {
				require.NoError(t, err, "unexpected error")
				require.Equal(t, tc.wantResult, res, "result")
			}
		})
	}
}

func TestActiveTurnCanceller(t *testing.T) {
	tests := []struct {
		name    string
		client  *restateclient.RestateIngressClient
		wantNil bool
	}{
		{name: "no restate client yields untyped nil", client: nil, wantNil: true},
		{name: "restate client is the canceller", client: restateclient.NewRestateIngressClient("http://restate.invalid", "aerial"), wantNil: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			orig := restateclient.SwapActiveRestateIngressClient(tc.client)
			defer restateclient.StoreActiveRestateIngressClient(orig)

			got := activeTurnCanceller()
			if tc.wantNil {
				require.Nil(t, got, "activeTurnCanceller()")
			} else {
				require.NotNil(t, got, "activeTurnCanceller()")
			}
			if !tc.wantNil {
				assert.Equal(t, interactions.TurnCanceller(tc.client), got, "activeTurnCanceller() should be the active client")
			}
		})
	}
}
