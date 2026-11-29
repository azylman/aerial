package queue

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/azylman/aerial/pkg/sanitizer"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
)

func (p *WorkerPool) SetCreateThreadFunc(fn func(channelID, title string) (string, error)) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.createThreadFn = fn
}

func TestFormatThreadTitle_TableDriven(t *testing.T) {
	t.Parallel()
	testTime := time.Date(2026, time.August, 28, 20, 0, 0, 0, time.UTC)
	tests := []struct {
		name     string
		prefix   string
		prompt   string
		expected string
		maxRunes int
	}{
		{"empty prefix and prompt", "", "", "Scheduled Routine – Aug 28, 2026", 100},
		{"whitespace prefix", "   \t\n  ", "", "Scheduled Routine – Aug 28, 2026", 100},
		{"custom prefix", "Weekly Meal Plan", "", "Weekly Meal Plan – Aug 28, 2026", 100},
		{"empty prefix with prompt", "", "Check system health", "Check system health – Aug 28, 2026", 100},
		{"whitespace prefix with prompt", "   ", "Disk cleanup required", "Disk cleanup required – Aug 28, 2026", 100},
		{"long ASCII prefix exceeding 100 runes", strings.Repeat("A", 120), "", strings.Repeat("A", 97) + "...", 100},
		{"multi-byte unicode prefix exceeding 100 runes", strings.Repeat("🚀", 120), "", strings.Repeat("🚀", 97) + "...", 100},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := FormatThreadTitle(tc.prefix, tc.prompt, testTime)
			runes := []rune(got)
			if len(runes) > tc.maxRunes {
				t.Errorf("expected <= %d runes, got %d", tc.maxRunes, len(runes))
			}
			if tc.expected != "" && !strings.HasSuffix(tc.expected, "...") {
				if got != tc.expected {
					t.Errorf("expected %q, got %q", tc.expected, got)
				}
			} else {
				if !strings.HasSuffix(got, "...") || len(runes) != 100 {
					t.Errorf("expected 100 runes ending in '...', got %d: %q", len(runes), got)
				}
			}
		})
	}
}

func TestShouldCreateThread_TableDriven(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		isAlreadyThread bool
		channelMode     string
		expected        bool
	}{
		{"target is already a thread", true, "threads", false},
		{"channel policy is channel mode", false, "channel", false},
		{"channel policy is CHANNEL (case insensitive)", false, " CHANNEL ", false},
		{"valid thread mode", false, "threads", true},
		{"default/empty policy mode", false, "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := ShouldCreateThread(tc.isAlreadyThread, tc.channelMode); got != tc.expected {
				t.Errorf("expected %v, got %v", tc.expected, got)
			}
		})
	}
}

func TestIsValidThreadKey_TableDriven(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		key      string
		expected bool
	}{
		{"empty key", "", false},
		{"single char", "a", true},
		{"alphanumeric with hyphen and underscore", "valid-key_123", true},
		{"all digits", "1234567890", true},
		{"all uppercase", "SESSION-ABC", true},
		{"128 chars valid", strings.Repeat("a", 128), true},
		{"129 chars invalid", strings.Repeat("a", 129), false},
		{"contains colon", "prefix:key", false},
		{"contains space", "key with space", false},
		{"contains slash", "key/slash", false},
		{"contains dot", "key.dot", false},
		{"contains exclamation", "key!alert", false},
		{"contains emoji", "heartbeat🚀", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := IsValidThreadKey(tc.key); got != tc.expected {
				t.Errorf("IsValidThreadKey(%q) = %v, want %v", tc.key, got, tc.expected)
			}
		})
	}
}

type resolveTargetThreadGuardCase struct {
	name           string
	isNilPool      bool
	channelID      string
	prompt         string
	cachedChannel  *discordgo.Channel
	policyMode     string
	noBuildUpdates bool
	systemChannel  string
	expected       string
}

func runResolveTargetThreadGuardCase(t *testing.T, tc resolveTargetThreadGuardCase) {
	t.Helper()
	if tc.cachedChannel != nil {
		CacheDiscordChannel(tc.cachedChannel)
	}
	var pool *WorkerPool
	if !tc.isNilPool {
		pool = &WorkerPool{}
		pool.cfg.ResolveChannelPolicy = func(channelID, channelName string) config.ChannelPolicy {
			return config.ChannelPolicy{Mode: tc.policyMode, NoProgressCards: tc.noBuildUpdates}
		}
		if tc.systemChannel != "" {
			pool.appCfg = config.NewFromData(&config.ConfigData{SystemChannel: tc.systemChannel})
		}
	}
	got := pool.ResolveTargetThread(tc.channelID, "Test Title", tc.prompt, time.Now())
	if got != tc.expected {
		t.Errorf("ResolveTargetThread() = %q, want %q", got, tc.expected)
	}
}

func TestResolveTargetThread_GuardsAndPolicyBypass(t *testing.T) {
	tests := []resolveTargetThreadGuardCase{
		{
			name:      "nil pool returns channelID",
			isNilPool: true,
			channelID: "11223344",
			expected:  "11223344",
		},
		{
			name:      "empty channelID returns empty",
			channelID: "",
			expected:  "",
		},
		{
			name:      "channel is already a thread",
			channelID: "99887766",
			cachedChannel: &discordgo.Channel{
				ID:   "99887766",
				Type: discordgo.ChannelTypeGuildPublicThread,
				Name: "existing-thread",
			},
			policyMode: "threads",
			expected:   "99887766",
		},
		{
			name:      "policy mode is channel",
			channelID: "55667788",
			cachedChannel: &discordgo.Channel{
				ID:   "55667788",
				Type: discordgo.ChannelTypeGuildText,
				Name: "general",
			},
			policyMode: "channel",
			expected:   "55667788",
		},
		{
			name:           "continuous delivery prompt redirects to system channel when no_progress_cards enabled",
			channelID:      "44332211",
			prompt:         "Continuous Delivery deployment completed for job git-sync on azylman/aerial-config",
			policyMode:     "channel",
			noBuildUpdates: true,
			systemChannel:  "99881122",
			expected:       "99881122",
		},
		{
			name:           "vanadis build completion prompt redirects to system channel when no_progress_cards enabled",
			channelID:      "44332211",
			prompt:         "Vanadis build build-123 completed (Tier 2, 2 chunks merged).",
			policyMode:     "channel",
			noBuildUpdates: true,
			systemChannel:  "99881122",
			expected:       "99881122",
		},
		{
			name:           "build prompt without no_progress_cards stays on channel",
			channelID:      "44332211",
			prompt:         "Continuous Delivery deployment completed for job git-sync on azylman/aerial-config",
			policyMode:     "channel",
			noBuildUpdates: false,
			systemChannel:  "99881122",
			expected:       "44332211",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runResolveTargetThreadGuardCase(t, tc)
		})
	}
}

type resolveTargetThreadCreationCase struct {
	name            string
	channelID       string
	cachedChannel   *discordgo.Channel
	policyMode      string
	omitPolicyFn    bool
	hasHook         bool
	hookThreadID    string
	hookErr         error
	withDiscordSess bool
	discordThreadID string
	discordErr      error
	expected        string
}

func runResolveTargetThreadCreationCase(t *testing.T, tc resolveTargetThreadCreationCase) {
	t.Helper()
	if tc.cachedChannel != nil {
		CacheDiscordChannel(tc.cachedChannel)
	}
	pool := &WorkerPool{}
	if !tc.omitPolicyFn {
		pool.cfg.ResolveChannelPolicy = func(channelID, channelName string) config.ChannelPolicy {
			return config.ChannelPolicy{Mode: tc.policyMode}
		}
	}
	if tc.withDiscordSess {
		dg, err := discordgo.New("Bot test-token")
		if err != nil {
			panic(err)
		}
		tid, derr := tc.discordThreadID, tc.discordErr
		dg.Client.Transport = roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			if derr != nil {
				return nil, derr
			}
			b, err := json.Marshal(&discordgo.Channel{ID: tid, Type: discordgo.ChannelTypeGuildPublicThread, Name: "auto-thread"})
			if err != nil {
				return nil, err
			}
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(bytes.NewReader(b))}, nil
		})
		pool.cfg.DiscordSession = dg
	}
	if tc.hasHook {
		pool.SetCreateThreadFunc(func(cID, title string) (string, error) {
			return tc.hookThreadID, tc.hookErr
		})
	}
	got := pool.ResolveTargetThread(tc.channelID, "System Health", "Check disk and CPU", time.Now())
	if got != tc.expected {
		t.Errorf("ResolveTargetThread() = %q, want %q", got, tc.expected)
	}
}

func TestResolveTargetThread_ThreadCreation(t *testing.T) {
	tests := []resolveTargetThreadCreationCase{
		{
			name:      "createThreadFn hook creates thread successfully",
			channelID: "44332211",
			cachedChannel: &discordgo.Channel{
				ID:   "44332211",
				Type: discordgo.ChannelTypeGuildText,
				Name: "alerts",
			},
			policyMode:   "threads",
			hasHook:      true,
			hookThreadID: "77889900",
			expected:     "77889900",
		},
		{
			name:      "createThreadFn hook returns error fallback to channelID",
			channelID: "44332211",
			cachedChannel: &discordgo.Channel{
				ID:   "44332211",
				Type: discordgo.ChannelTypeGuildText,
				Name: "alerts",
			},
			policyMode: "threads",
			hasHook:    true,
			hookErr:    errors.New("discord rate limited"),
			expected:   "44332211",
		},
		{
			name:      "createThreadFn hook returns empty thread ID fallback",
			channelID: "44332211",
			cachedChannel: &discordgo.Channel{
				ID:   "44332211",
				Type: discordgo.ChannelTypeGuildText,
				Name: "alerts",
			},
			policyMode:   "threads",
			hasHook:      true,
			hookThreadID: "",
			expected:     "44332211",
		},
		{
			name:      "discord session thread start success",
			channelID: "44332211",
			cachedChannel: &discordgo.Channel{
				ID:   "44332211",
				Type: discordgo.ChannelTypeGuildText,
				Name: "alerts",
			},
			policyMode:      "threads",
			withDiscordSess: true,
			discordThreadID: "88990011",
			expected:        "88990011",
		},
		{
			name:      "default policy resolver and discord session thread start success",
			channelID: "44332211",
			cachedChannel: &discordgo.Channel{
				ID:   "44332211",
				Type: discordgo.ChannelTypeGuildText,
				Name: "alerts",
			},
			omitPolicyFn:    true,
			withDiscordSess: true,
			discordThreadID: "88990011",
			expected:        "88990011",
		},
		{
			name:      "discord session thread start error falls back to channelID",
			channelID: "44332211",
			cachedChannel: &discordgo.Channel{
				ID:   "44332211",
				Type: discordgo.ChannelTypeGuildText,
				Name: "alerts",
			},
			policyMode:      "threads",
			withDiscordSess: true,
			discordErr:      errors.New("thread start failed"),
			expected:        "44332211",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runResolveTargetThreadCreationCase(t, tc)
		})
	}
}

func TestIsDirectedAtOther(t *testing.T) {
	t.Parallel()
	botID := "bot-aerial-123"
	botRoles := []string{"role-aerial-mod"}

	tests := []struct {
		name string
		msg  db.Message
		want bool
	}{
		{
			name: "http-client author returns false",
			msg:  db.Message{AuthorID: "http-client", Content: "Hey <@user-bob>"},
			want: false,
		},
		{
			name: "Tier-1 direct user mention of Aerial returns false",
			msg:  db.Message{MentionUserIDs: []string{botID}},
			want: false,
		},
		{
			name: "Tier-1 direct role mention of Aerial returns false",
			msg:  db.Message{MentionRoleIDs: []string{"role-aerial-mod"}},
			want: false,
		},
		{
			name: "Tier-1 username mention of Aerial returns false",
			msg:  db.Message{Mentions: []string{"Aerial"}},
			want: false,
		},
		{
			name: "Tier-1 reply to Aerial returns false",
			msg:  db.Message{ReplyingToAuthor: "@Aerial"},
			want: false,
		},
		{
			name: "Structured MentionUserIDs directed at other returns true",
			msg:  db.Message{MentionUserIDs: []string{"user-bob"}},
			want: true,
		},
		{
			name: "Structured MentionRoleIDs directed at other returns true",
			msg:  db.Message{MentionRoleIDs: []string{"role-backend"}},
			want: true,
		},
		{
			name: "Structured Mentions directed at other returns true",
			msg:  db.Message{Mentions: []string{"bob"}},
			want: true,
		},
		{
			name: "Structured ReplyingToAuthor directed at other returns true",
			msg:  db.Message{ReplyingToAuthor: "@bob"},
			want: true,
		},
		{
			name: "Structured ReplyingToAuthor with Unknown returns false",
			msg:  db.Message{ReplyingToAuthor: "\"Unknown\""},
			want: false,
		},
		{
			name: "Structured message with raw mention in Content returns false",
			msg:  db.Message{ChannelID: "chan-1", Content: "Look at `<@999>` in code"},
			want: false,
		},
		{
			name: "Legacy USER_REQUEST headers mention_user_ids returns true",
			msg:  db.Message{Content: "<USER_REQUEST>\n- content: check this\n- mention_user_ids: [99999]\n</USER_REQUEST>"},
			want: true,
		},
		{
			name: "Legacy USER_REQUEST headers mention_role_ids returns true",
			msg:  db.Message{Content: "<USER_REQUEST>\n- content: check this\n- mention_role_ids: [role-dev]\n</USER_REQUEST>"},
			want: true,
		},
		{
			name: "Legacy USER_REQUEST headers mentions returns true",
			msg:  db.Message{Content: "<USER_REQUEST>\n- content: check this\n- mentions: [charlie]\n</USER_REQUEST>"},
			want: true,
		},
		{
			name: "Legacy USER_REQUEST headers replying_to returns true",
			msg:  db.Message{Content: "<USER_REQUEST>\n- replying_to:\n  author: @dave\n- content: hi\n</USER_REQUEST>"},
			want: true,
		},
		{
			name: "Legacy USER_REQUEST headers author Unknown returns false",
			msg:  db.Message{Content: "<USER_REQUEST>\n- replying_to:\n  author: \"Unknown\"\n- content: hi\n</USER_REQUEST>"},
			want: false,
		},
		{
			name: "Raw non-enveloped mention returns true",
			msg:  db.Message{Content: "Hey <@999> can you check this?"},
			want: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := isDirectedAtOther(tc.msg, botID, botRoles)
			if got != tc.want {
				t.Errorf("isDirectedAtOther() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestFetchAndCacheRESTChannel_Errors(t *testing.T) {
	t.Parallel()

	sess, err := discordgo.New("Bot faketoken")
	if err != nil {
		t.Fatalf("discordgo.New: %v", err)
	}

	snap, ok := fetchAndCacheRESTChannel(sess, "abc")
	if ok || snap.ID != "" {
		t.Errorf("expected false, got %v", ok)
	}

	snap, ok = fetchAndCacheRESTChannel(&discordgo.Session{}, "12345")
	if ok || snap.ID != "" {
		t.Errorf("expected false, got %v", ok)
	}

	snap, ok = fetchAndCacheRESTChannel(sess, "999888777")
	if ok || snap.ID != "" {
		t.Errorf("expected false, got %v", ok)
	}
}

func TestFormatThreadTitle_RedactsBeforeClamp(t *testing.T) {
	sanitizer.RegisterSensitiveTokens("plain-dummy-boundary-secret")
	t.Cleanup(sanitizer.ResetSensitiveTokensForTest)
	testTime := time.Date(2026, time.August, 28, 20, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		prefix string
		prompt string
		want   string
	}{
		{"secret in prefix straddling clamp", strings.Repeat("A", 90) + " plain-dummy-boundary-secret", "", strings.Repeat("A", 90) + " [REDAC..."},
		{"secret in prompt", "", "Rotate plain-dummy-boundary-secret now", "Rotate [REDACTED] now – Aug 28, 2026"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := FormatThreadTitle(tc.prefix, tc.prompt, testTime); got != tc.want {
				t.Errorf("FormatThreadTitle() = %q, want %q", got, tc.want)
			}
		})
	}
}
