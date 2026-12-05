package ericlient

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// agentDeliverer records agent-routed direct messages.
type agentDeliverer struct {
	mockDeliverer

	mu        sync.Mutex
	lastAgent string
	sends     int
}

func (a *agentDeliverer) DeliverDirectMessageWithAgent(_ context.Context, agent, channelID, content string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.lastAgent, a.lastChannel, a.lastContent = agent, channelID, content
	a.sends++
	return a.err
}

// delivered is the last agent-routed message as "<agent> <channel> <content>".
func (a *agentDeliverer) delivered() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.lastAgent + " " + a.lastChannel + " " + a.lastContent
}

// TestRestateEriClient_MessageAgent pins the agent-routed direct message:
// it sends through the agent's Discord sender, requires direct Discord auth
// and an agent-routing deliverer, and never falls back to eri HTTP.
func TestRestateEriClient_MessageAgent(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		auth        bool
		plain       bool
		deliverErr  error
		agent       string
		channel     string
		wantErr     bool
		wantSends   int
		wantAgent   string
		wantChannel string
	}{
		{name: "sends through the agent sender", auth: true, agent: "Agent-Beta", channel: " C1 ", wantSends: 1, wantAgent: "agent-beta", wantChannel: "C1"},
		{name: "empty agent uses the client agent", auth: true, agent: "", channel: "C1", wantSends: 1, wantAgent: "aerial", wantChannel: "C1"},
		{name: "empty channel sends nothing", auth: true, agent: "agent-beta", channel: " "},
		{name: "missing discord auth fails", auth: false, agent: "agent-beta", channel: "C1", wantErr: true},
		{name: "deliverer without agent routing fails", auth: true, plain: true, agent: "agent-beta", channel: "C1", wantErr: true},
		{name: "delivery failure surfaces", auth: true, deliverErr: errors.New("discord down"), agent: "agent-beta", channel: "C1", wantErr: true, wantSends: 1, wantAgent: "agent-beta", wantChannel: "C1"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ingress, eri := restateClientFake(t, "/discord/message", http.StatusOK, "")
			deliverer := &agentDeliverer{}
			deliverer.err = tc.deliverErr
			var wd StatusWidgetDeliverer = deliverer
			if tc.plain {
				wd = &mockDeliverer{}
			}
			client := NewRestateEriClient(ingress.URL(), eri.URL(), "aerial", nil, nil, wd)
			client.SetDiscordAuth(tc.auth)
			err := client.MessageAgent(context.Background(), tc.agent, tc.channel, "hello")
			require.Equal(t, tc.wantErr, err != nil, "MessageAgent err = %v", err)
			assert.Equal(t, tc.wantSends, deliverer.sends, "deliverer sends")
			assert.Equal(t, tc.wantAgent, deliverer.lastAgent, "deliverer agent")
			assert.Equal(t, tc.wantChannel, deliverer.lastChannel, "deliverer channel")
			assert.Empty(t, restateClientCalls(ingress, eri), "ingress/eri HTTP calls")
		})
	}
}
