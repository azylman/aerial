package router

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultOutboundDispatcher_ResolveEriURL(t *testing.T) {
	t.Parallel()

	cfg := Config{
		Bots: map[string]BotConfig{
			"aerial":      {EriURL: "http://eri-aerial.local:8080", DefaultOwner: true},
			"agent-alpha": {EriURL: "http://eri-agent-alpha.local:8080"},
		},
	}
	disp := NewDefaultOutboundDispatcher("http://fallback.local:8080", nil)
	disp.SetConfigSource(fixedConfig(cfg))

	tests := []struct {
		name  string
		disp  *DefaultOutboundDispatcher
		agent string
		want  string
	}{
		{name: "empty agent returns empty", disp: disp, agent: "", want: ""},
		{name: "exact aerial returns aerial server", disp: disp, agent: "aerial", want: "http://eri-aerial.local:8080"},
		{name: "case-insensitive aerial returns aerial server", disp: disp, agent: "AERIAL", want: "http://eri-aerial.local:8080"},
		{name: "exact agent-alpha returns agent-alpha server", disp: disp, agent: "agent-alpha", want: "http://eri-agent-alpha.local:8080"},
		{name: "unknown agent returns empty", disp: disp, agent: "unknown", want: ""},
		{name: "nil dispatcher returns empty", disp: nil, agent: "aerial", want: ""},
		{name: "dispatcher without config returns empty", disp: &DefaultOutboundDispatcher{}, agent: "aerial", want: ""},
		{name: "dispatcher with empty bots returns empty", disp: &DefaultOutboundDispatcher{cfgSrc: fixedConfig(Config{})}, agent: "aerial", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, tc.disp.resolveEriURL(tc.agent), "resolveEriURL(%q)", tc.agent)
		})
	}
}

func TestDefaultOutboundDispatcher_MultiBotRouting(t *testing.T) {
	t.Parallel()

	var aerialIngressHits, aerialInteractionHits atomic.Int32
	aerialServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/internal/discord/message":
			aerialIngressHits.Add(1)
		case "/internal/discord/interaction":
			aerialInteractionHits.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer aerialServer.Close()

	var alphaIngressHits atomic.Int32
	alphaServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/discord/message" {
			alphaIngressHits.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer alphaServer.Close()

	var fallbackIngressHits, fallbackInteractionHits atomic.Int32
	fallbackServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/internal/discord/message":
			fallbackIngressHits.Add(1)
		case "/internal/discord/interaction":
			fallbackInteractionHits.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}))
	defer fallbackServer.Close()

	cfg := Config{
		Bots: map[string]BotConfig{
			"aerial":      {EriURL: aerialServer.URL, DefaultOwner: true},
			"agent-alpha": {EriURL: alphaServer.URL},
		},
	}
	disp := NewDefaultOutboundDispatcher(fallbackServer.URL, fallbackServer.Client())
	disp.SetConfigSource(fixedConfig(cfg))

	ctx := context.Background()

	// Dispatch message for "aerial" should hit only aerialServer
	require.NoError(t, disp.DispatchDiscordMessage(ctx, DiscordMessageIngressRequest{
		Agent:     "aerial",
		BotUserID: "bot-1",
		RoleNames: map[string]string{"admin": "admin"},
		Message:   &discordgo.Message{ID: "m1", Content: "hi"},
	}), "DispatchDiscordMessage(aerial)")
	assert.Equal(t, int32(1), aerialIngressHits.Load(), "aerial dispatch hits")
	assert.Equal(t, int32(0), fallbackIngressHits.Load(), "aerial dispatch hits")
	assert.Equal(t, int32(0), alphaIngressHits.Load(), "aerial dispatch hits")

	// Dispatch message for "unknown" should fall back to fallbackServer
	require.NoError(t, disp.DispatchDiscordMessage(ctx, DiscordMessageIngressRequest{
		Agent:     "unknown",
		BotUserID: "bot-1",
		RoleNames: map[string]string{"admin": "admin"},
		Message:   &discordgo.Message{ID: "m2", Content: "hi"},
	}), "DispatchDiscordMessage(unknown)")
	assert.Equal(t, int32(1), aerialIngressHits.Load(), "unknown dispatch hits")
	assert.Equal(t, int32(1), fallbackIngressHits.Load(), "unknown dispatch hits")
	assert.Equal(t, int32(0), alphaIngressHits.Load(), "unknown dispatch hits")

	// Dispatch interaction for "aerial" should hit only aerialServer
	require.NoError(t, disp.DispatchDiscordInteractionForAgent(ctx, "aerial", &discordgo.Interaction{
		ID:   "i1",
		Type: discordgo.InteractionApplicationCommand,
	}), "DispatchDiscordInteractionForAgent(aerial)")
	assert.Equal(t, int32(1), aerialInteractionHits.Load(), "aerial interaction hits")
	assert.Equal(t, int32(0), fallbackInteractionHits.Load(), "aerial interaction hits")

	// Dispatch interaction for "unknown" should fall back to fallbackServer
	require.NoError(t, disp.DispatchDiscordInteractionForAgent(ctx, "unknown", &discordgo.Interaction{
		ID:   "i2",
		Type: discordgo.InteractionApplicationCommand,
	}), "DispatchDiscordInteractionForAgent(unknown)")
	assert.Equal(t, int32(1), aerialInteractionHits.Load(), "unknown interaction hits")
	assert.Equal(t, int32(1), fallbackInteractionHits.Load(), "unknown interaction hits")
}

type mockOutboundDispatcher struct {
	mu                           sync.Mutex
	directMessageCalls           []DirectMessageRequest
	discordMessageCalls          []DiscordMessageIngressRequest
	discordInteractionCalls      []*discordgo.Interaction
	discordInteractionAgentCalls []string
	directMessageErr             error
	discordMessageErr            error
	discordMessageFailCount      int
	discordMessageAttempts       int
	// discordMessageCancel, when set, is called after each recorded
	// DispatchDiscordMessage, cancelling the caller's context mid-retry.
	discordMessageCancel  context.CancelFunc
	discordInteractionErr error
}

func (m *mockOutboundDispatcher) DispatchDirectMessage(ctx context.Context, req DirectMessageRequest) error {
	m.mu.Lock()
	m.directMessageCalls = append(m.directMessageCalls, req)
	m.mu.Unlock()
	return m.directMessageErr
}

func (m *mockOutboundDispatcher) DirectMessageCalls() []DirectMessageRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]DirectMessageRequest(nil), m.directMessageCalls...)
}

func (m *mockOutboundDispatcher) DispatchDiscordMessage(ctx context.Context, req DiscordMessageIngressRequest) error {
	m.mu.Lock()
	m.discordMessageCalls = append(m.discordMessageCalls, req)
	m.discordMessageAttempts++
	if m.discordMessageFailCount > 0 {
		if m.discordMessageAttempts <= m.discordMessageFailCount {
			err := m.discordMessageErr
			if err == nil {
				err = errors.New("transient error")
			}
			m.mu.Unlock()
			return err
		}
		m.mu.Unlock()
		return nil
	}
	err := m.discordMessageErr
	cancel := m.discordMessageCancel
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	return err
}

func (m *mockOutboundDispatcher) DispatchDiscordInteractionForAgent(ctx context.Context, agent string, interaction *discordgo.Interaction) error {
	m.mu.Lock()
	m.discordInteractionAgentCalls = append(m.discordInteractionAgentCalls, agent)
	m.discordInteractionCalls = append(m.discordInteractionCalls, interaction)
	m.mu.Unlock()
	return m.discordInteractionErr
}

func (m *mockOutboundDispatcher) DiscordInteractionAgentCalls() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.discordInteractionAgentCalls...)
}

func (m *mockOutboundDispatcher) DiscordMessageCalls() []DiscordMessageIngressRequest {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]DiscordMessageIngressRequest(nil), m.discordMessageCalls...)
}

func (m *mockOutboundDispatcher) DiscordInteractionCalls() []*discordgo.Interaction {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]*discordgo.Interaction(nil), m.discordInteractionCalls...)
}
