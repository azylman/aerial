package app

import (
	"testing"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/ambient"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/queue"
	"github.com/azylman/aerial/services/eri/pkg/session"
)

func TestIsDiscordChannelModeTarget(t *testing.T) {
	t.Parallel()

	const (
		channelRoomID  = "111000111000111001"
		threadInRoomID = "111000111000111002"
		threadsRoomID  = "111000111000111003"
		uncachedID     = "111000111000111004"
	)

	queue.CacheDiscordChannel(&discordgo.Channel{
		ID:   channelRoomID,
		Name: "aerial-dev",
		Type: discordgo.ChannelTypeGuildText,
	})
	queue.CacheDiscordChannel(&discordgo.Channel{
		ID:       threadInRoomID,
		Name:     "sub-thread",
		ParentID: channelRoomID,
		Type:     discordgo.ChannelTypeGuildPublicThread,
	})
	queue.CacheDiscordChannel(&discordgo.Channel{
		ID:   threadsRoomID,
		Name: "general-threads",
		Type: discordgo.ChannelTypeGuildText,
	})
	t.Cleanup(func() {
		queue.InvalidateChannelCache(channelRoomID)
		queue.InvalidateChannelCache(threadInRoomID)
		queue.InvalidateChannelCache(threadsRoomID)
	})

	appCfg := config.NewFromData(&config.ConfigData{
		Channels: map[string]config.ChannelPolicy{
			"aerial-dev":      {Mode: "channel"},
			"general-threads": {Mode: "threads"},
		},
	})

	tests := []struct {
		name      string
		nilCfg    bool
		targetKey string
		want      bool
	}{
		{
			name:      "mode channel non-thread raw ID is exempt",
			targetKey: channelRoomID,
			want:      true,
		},
		{
			name:      "mode channel non-thread discord prefixed key is exempt",
			targetKey: "discord-" + channelRoomID,
			want:      true,
		},
		{
			name:      "thread inside mode channel room is not exempt",
			targetKey: "discord-" + threadInRoomID,
			want:      false,
		},
		{
			name:      "mode threads channel is not exempt",
			targetKey: "discord-" + threadsRoomID,
			want:      false,
		},
		{
			name:      "uncached target is not exempt",
			targetKey: "discord-" + uncachedID,
			want:      false,
		},
		{
			name:      "empty target is not exempt",
			targetKey: "   ",
			want:      false,
		},
		{
			name:      "nil appCfg is not exempt",
			nilCfg:    true,
			targetKey: channelRoomID,
			want:      false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := appCfg
			if tc.nilCfg {
				cfg = nil
			}
			assert.Equal(t, tc.want, isDiscordChannelModeTarget(cfg, tc.targetKey))
		})
	}
}

func TestIsDiscordChannelModeTarget_ConfigReloadJIT(t *testing.T) {
	t.Parallel()

	const channelID = "222000222000222001"
	queue.CacheDiscordChannel(&discordgo.Channel{
		ID:   channelID,
		Name: "reload-room",
		Type: discordgo.ChannelTypeGuildText,
	})
	t.Cleanup(func() {
		queue.InvalidateChannelCache(channelID)
	})

	appCfg := config.NewFromData(&config.ConfigData{
		Channels: map[string]config.ChannelPolicy{
			"reload-room": {Mode: "channel"},
		},
	})
	assert.True(t, isDiscordChannelModeTarget(appCfg, "discord-"+channelID))

	appCfg.Update(&config.ConfigData{
		Channels: map[string]config.ChannelPolicy{
			"reload-room": {Mode: "threads"},
		},
	})
	assert.False(t, isDiscordChannelModeTarget(appCfg, "discord-"+channelID))

	appCfg.Update(&config.ConfigData{
		Channels: map[string]config.ChannelPolicy{
			"reload-room": {Mode: "channel"},
		},
	})
	assert.True(t, isDiscordChannelModeTarget(appCfg, "discord-"+channelID))
}

func TestInitializeAgentPools_DiscordIdleEvictionWiring(t *testing.T) {
	t.Parallel()

	subTmp := t.TempDir()
	cur := &config.ConfigData{
		Engine:         "agy",
		DataDir:        subTmp + "/data",
		Model:          "gemini-3.8-flash",
		LowEffortModel: "gemini-3.8-flash-low",
		Channels: map[string]config.ChannelPolicy{
			"wiring-room": {Mode: "channel"},
		},
	}
	appCfg := config.NewFromData(cur)
	sessionMgr := session.New(subTmp+"/home", subTmp+"/data")
	ambientResolver := ambient.NewResolver(appCfg)

	bundle := initializeAgentPools(appCfg, cur, Config{HealthPort: "4028", AgentName: "aerial"}, sessionMgr, &recordingSpawner{}, ambientResolver)
	t.Cleanup(func() {
		for _, p := range bundle.allPools {
			_ = p.Close()
		}
	})

	for _, effort := range []string{"high", "medium", "low"} {
		pool, ok := bundle.discordPools[queue.PoolKey{Ephemeral: false, Effort: effort}]
		require.True(t, ok, "expected discord pool for effort %s", effort)
		require.NotNil(t, pool)
	}
}
