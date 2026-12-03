package router

import (
	"context"
	"errors"
	"testing"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProcessDiscordIngress(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	tests := []struct {
		name          string
		nilDispatcher bool
		dispatchErr   bool
		agent         string
		wantErr       bool
		wantSubstr    string
	}{
		{
			name: "ProcessDiscordIngress success",
		},
		{
			name:  "ProcessDiscordIngress with agent success",
			agent: "agent-alpha",
		},
		{
			name:          "ProcessDiscordIngress nil dispatcher",
			nilDispatcher: true,
			wantErr:       true,
			wantSubstr:    "dispatcher not configured",
		},
		{
			name:        "ProcessDiscordIngress dispatch error",
			dispatchErr: true,
			wantErr:     true,
			wantSubstr:  "downstream error",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			disp := &mockOutboundDispatcher{}
			if tc.dispatchErr {
				disp.discordMessageErr = errors.New("downstream error")
			}
			srv := newTestRouter(Config{}, nil, disp)
			if tc.nilDispatcher {
				srv.SetDispatcher(nil)
			}

			err := srv.ProcessDiscordIngress(ctx, DiscordIngressArgs{
				MessageID: "msg-1",
				BotUserID: "bot-1",
				Message:   &discordgo.Message{ID: "msg-1", Content: "hello"},
				Agent:     tc.agent,
			})
			require.Equal(t, tc.wantErr, err != nil, "err = %v, wantErr = %v", err, tc.wantErr)
			if tc.wantSubstr != "" {
				assert.ErrorContains(t, err, tc.wantSubstr)
			}
			if tc.wantErr {
				return
			}
			msgCalls := disp.DiscordMessageCalls()
			require.Len(t, msgCalls, 1)
			assert.Equal(t, tc.agent, msgCalls[0].Agent)
		})
	}
}

func TestProcessDiscordInteraction(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	tests := []struct {
		name          string
		nilDispatcher bool
		dispatchErr   bool
		agent         string
		wantErr       bool
		wantSubstr    string
	}{
		{
			name: "ProcessDiscordInteraction success",
		},
		{
			name:  "ProcessDiscordInteraction with agent success",
			agent: "agent-alpha",
		},
		{
			name:          "ProcessDiscordInteraction nil dispatcher",
			nilDispatcher: true,
			wantErr:       true,
			wantSubstr:    "dispatcher not configured",
		},
		{
			name:        "ProcessDiscordInteraction dispatch error",
			dispatchErr: true,
			wantErr:     true,
			wantSubstr:  "downstream error",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			disp := &mockOutboundDispatcher{}
			if tc.dispatchErr {
				disp.discordInteractionErr = errors.New("downstream error")
			}
			srv := newTestRouter(Config{}, nil, disp)
			if tc.nilDispatcher {
				srv.SetDispatcher(nil)
			}

			err := srv.ProcessDiscordInteraction(ctx, DiscordInteractionArgs{
				InteractionID: "inter-1",
				Interaction:   &discordgo.Interaction{ID: "inter-1", Type: discordgo.InteractionApplicationCommand},
				Agent:         tc.agent,
			})
			require.Equal(t, tc.wantErr, err != nil, "err = %v, wantErr = %v", err, tc.wantErr)
			if tc.wantSubstr != "" {
				assert.ErrorContains(t, err, tc.wantSubstr)
			}
			if tc.wantErr {
				return
			}
			assert.Len(t, disp.DiscordInteractionCalls(), 1)
			agentCalls := disp.DiscordInteractionAgentCalls()
			if tc.agent != "" {
				if assert.Len(t, agentCalls, 1) {
					assert.Equal(t, tc.agent, agentCalls[0])
				}
			} else {
				assert.Empty(t, agentCalls, "DiscordInteractionAgentCalls()")
			}
		})
	}
}

func TestStartDiscordGatewayWithoutTokenIsNoop(t *testing.T) {
	t.Parallel()
	stop, err := startDiscordGateway(context.Background(), newTestRouter(Config{}, nil, nil), "")
	require.NoError(t, err, "startDiscordGateway() err")
	stop()
}

func TestRouterServerConfig(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		srv     *RouterServer
		wantNil bool
	}{
		{"nil router", nil, true},
		{"nil config source", &RouterServer{}, true},
		{"configured router", newTestRouter(Config{SystemChannelID: "1"}, nil, nil), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := tc.srv.Config()
			assert.Equal(t, tc.wantNil, got == nil, "Config() = %v, want nil %v", got, tc.wantNil)
		})
	}
}

func TestPublishJob(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		bus      *mockEventBus
		wantErr  bool
		wantJobs int
	}{
		{name: "publishes the job on the bus", bus: &mockEventBus{}, wantJobs: 1},
		{name: "bus publish error is returned", bus: &mockEventBus{err: errors.New("nats down")}, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := newTestRouter(Config{}, nil, nil, tc.bus)
			err := srv.PublishJob(context.Background(), DiscordIngressArgs{MessageID: "m1", Message: &discordgo.Message{ID: "m1"}})
			require.Equal(t, tc.wantErr, err != nil, "PublishJob() err = %v, wantErr %v", err, tc.wantErr)
			assert.Len(t, tc.bus.insertedDiscordJobs, tc.wantJobs)
		})
	}
}
