package app

import (
	"testing"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/assert"

	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/queue"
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
		name       string
		nilCfg     bool
		targetKey  string
		poolEffort string
		want       bool
	}{
		{
			name:       "mode channel default effort raw ID is exempt in high pool",
			targetKey:  channelRoomID,
			poolEffort: config.EffortHigh,
			want:       true,
		},
		{
			name:       "mode channel default effort discord prefixed key is exempt in high pool",
			targetKey:  "discord-" + channelRoomID,
			poolEffort: config.EffortHigh,
			want:       true,
		},
		{
			name:       "mode channel default effort is not exempt in medium pool",
			targetKey:  "discord-" + channelRoomID,
			poolEffort: config.EffortMedium,
			want:       false,
		},
		{
			name:       "mode channel default effort is not exempt in low pool",
			targetKey:  "discord-" + channelRoomID,
			poolEffort: config.EffortLow,
			want:       false,
		},
		{
			name:       "thread inside mode channel room is not exempt",
			targetKey:  "discord-" + threadInRoomID,
			poolEffort: config.EffortHigh,
			want:       false,
		},
		{
			name:       "mode threads channel is not exempt",
			targetKey:  "discord-" + threadsRoomID,
			poolEffort: config.EffortHigh,
			want:       false,
		},
		{
			name:       "uncached target is not exempt",
			targetKey:  "discord-" + uncachedID,
			poolEffort: config.EffortHigh,
			want:       false,
		},
		{
			name:       "empty target is not exempt",
			targetKey:  "   ",
			poolEffort: config.EffortHigh,
			want:       false,
		},
		{
			name:       "empty pool effort is not exempt",
			targetKey:  "discord-" + channelRoomID,
			poolEffort: " ",
			want:       false,
		},
		{
			name:       "nil appCfg is not exempt",
			nilCfg:     true,
			targetKey:  channelRoomID,
			poolEffort: config.EffortHigh,
			want:       false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := appCfg
			if tc.nilCfg {
				cfg = nil
			}
			assert.Equal(t, tc.want, isDiscordChannelModeTarget(cfg, tc.targetKey, tc.poolEffort))
		})
	}
}

func TestIsDiscordChannelModeTarget_EffortScoping(t *testing.T) {
	t.Parallel()

	const (
		mediumChannelRoomID = "111000111000111005"
		lowChannelRoomID    = "111000111000111006"
	)

	queue.CacheDiscordChannel(&discordgo.Channel{
		ID:   mediumChannelRoomID,
		Name: "aerial-medium",
		Type: discordgo.ChannelTypeGuildText,
	})
	queue.CacheDiscordChannel(&discordgo.Channel{
		ID:   lowChannelRoomID,
		Name: "aerial-low",
		Type: discordgo.ChannelTypeGuildText,
	})
	t.Cleanup(func() {
		queue.InvalidateChannelCache(mediumChannelRoomID)
		queue.InvalidateChannelCache(lowChannelRoomID)
	})

	appCfg := config.NewFromData(&config.ConfigData{
		Channels: map[string]config.ChannelPolicy{
			"aerial-medium": {Mode: "channel", Effort: config.EffortMedium},
			"aerial-low":    {Mode: "channel", Effort: config.EffortLow},
		},
	})

	tests := []struct {
		name       string
		targetKey  string
		poolEffort string
		want       bool
	}{
		{name: "medium room in high pool", targetKey: "discord-" + mediumChannelRoomID, poolEffort: config.EffortHigh, want: false},
		{name: "medium room in medium pool", targetKey: "discord-" + mediumChannelRoomID, poolEffort: config.EffortMedium, want: true},
		{name: "medium room in low pool", targetKey: "discord-" + mediumChannelRoomID, poolEffort: config.EffortLow, want: false},
		{name: "low room in high pool", targetKey: "discord-" + lowChannelRoomID, poolEffort: config.EffortHigh, want: false},
		{name: "low room in medium pool", targetKey: "discord-" + lowChannelRoomID, poolEffort: config.EffortMedium, want: false},
		{name: "low room in low pool", targetKey: "discord-" + lowChannelRoomID, poolEffort: config.EffortLow, want: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, isDiscordChannelModeTarget(appCfg, tc.targetKey, tc.poolEffort))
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

	targetKey := "discord-" + channelID
	appCfg := config.NewFromData(&config.ConfigData{
		Channels: map[string]config.ChannelPolicy{
			"reload-room": {Mode: "channel"},
		},
	})
	assert.True(t, isDiscordChannelModeTarget(appCfg, targetKey, config.EffortHigh))
	assert.False(t, isDiscordChannelModeTarget(appCfg, targetKey, config.EffortMedium))
	assert.False(t, isDiscordChannelModeTarget(appCfg, targetKey, config.EffortLow))

	appCfg.Update(&config.ConfigData{
		Channels: map[string]config.ChannelPolicy{
			"reload-room": {Mode: "channel", Effort: config.EffortMedium},
		},
	})
	assert.False(t, isDiscordChannelModeTarget(appCfg, targetKey, config.EffortHigh))
	assert.True(t, isDiscordChannelModeTarget(appCfg, targetKey, config.EffortMedium))
	assert.False(t, isDiscordChannelModeTarget(appCfg, targetKey, config.EffortLow))

	appCfg.Update(&config.ConfigData{
		Channels: map[string]config.ChannelPolicy{
			"reload-room": {Mode: "threads", Effort: config.EffortMedium},
		},
	})
	assert.False(t, isDiscordChannelModeTarget(appCfg, targetKey, config.EffortHigh))
	assert.False(t, isDiscordChannelModeTarget(appCfg, targetKey, config.EffortMedium))
	assert.False(t, isDiscordChannelModeTarget(appCfg, targetKey, config.EffortLow))

	appCfg.Update(&config.ConfigData{
		Channels: map[string]config.ChannelPolicy{
			"reload-room": {Mode: "channel", Effort: config.EffortLow},
		},
	})
	assert.False(t, isDiscordChannelModeTarget(appCfg, targetKey, config.EffortHigh))
	assert.False(t, isDiscordChannelModeTarget(appCfg, targetKey, config.EffortMedium))
	assert.True(t, isDiscordChannelModeTarget(appCfg, targetKey, config.EffortLow))
}
