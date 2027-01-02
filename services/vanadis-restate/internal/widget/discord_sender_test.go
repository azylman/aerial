package widget

import (
	"context"
	"errors"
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
	channel    *discordgo.Channel
	channelErr error

	lastSendChannelID string
	lastSendData      *discordgo.MessageSend
	lastSendContext   context.Context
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
			name: "channel policy redirect when no_progress_cards", d: newSenderDeliverer(&mockWidgetSender{}, "999888000000000000"), channelID: "123456000000000000",
			content: "alert msg", wantChannel: "999888000000000000", wantContent: "alert msg",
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
			wantTextSubstr: "○ Verify live",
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
		{"cancelled build with pending chunk returns true", widgetReq("cancelled", "completed", "pending"), true},
		{"cancelled build with running chunk returns true", widgetReq("cancelled", "completed", "running"), true},
		{"cancelled build with failed and pending chunks returns true", widgetReq("cancelled", "failed", "pending"), true},
		{"empty status and chunks returns false", widgetReq(""), false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, isWidgetCompleted(tc.req))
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
			d, err := NewDiscordWidgetDeliverer(tc.agent, tc.token, tc.environ, tc.configPath)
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

func TestDeliverDirectMessageChannelSerialization(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name        string
		channelA    string
		channelB    string
		expectOrder []string
	}{
		{
			name:        "same channel messages are serialized sequentially",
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
				assert.NoError(t, deliverer.DeliverDirectMessageWithAgent(context.Background(), "", tc.channelA, "first alert"))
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
				assert.NoError(t, deliverer.DeliverDirectMessageWithAgent(context.Background(), "", tc.channelB, "second alert"))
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
			d, err := NewDiscordWidgetDeliverer("", "", nil, rootCfgPath)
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
