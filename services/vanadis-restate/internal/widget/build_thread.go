package widget

import (
	"context"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"
)

func lookupChannelMode(channels map[string]channelConfigData, keys ...string) string {
	for _, key := range keys {
		clean := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(key), "#"))
		if clean == "" {
			continue
		}
		for k, v := range channels {
			if strings.ToLower(strings.TrimPrefix(strings.TrimSpace(k), "#")) == clean {
				if m := strings.TrimSpace(v.Mode); m != "" {
					return m
				}
			}
		}
	}
	for k, v := range channels {
		if strings.ToLower(strings.TrimPrefix(strings.TrimSpace(k), "#")) == "default" {
			return strings.TrimSpace(v.Mode)
		}
	}
	return ""
}

func formatBuildThreadTitle(title string) string {
	clean := strings.TrimSpace(title)
	if clean == "" {
		return "Vanadis Build"
	}
	if utf8.RuneCountInString(clean) <= 100 {
		return clean
	}
	runes := []rune(clean)
	return string(runes[:97]) + "..."
}

func logBuildThreadWarn(ctx context.Context, msg string, args ...any) {
	if ctx != nil {
		slog.WarnContext(ctx, msg, args...)
		return
	}
	slog.Warn(msg, args...)
}

// ResolveBuildThread resolves the target Discord thread/channel at build creation.
// When a build is initiated in a no_build_updates channel and redirected to a
// system_channel that is not already a thread and not configured with mode: "channel",
// it creates a public Discord thread so all build updates and the terminal wake land together.
func (d *DiscordWidgetDeliverer) ResolveBuildThread(ctx context.Context, agentName, channelID, title string) (string, error) {
	if d == nil {
		return channelID, nil
	}
	now := d.now()
	targetChannelID := d.redirectChannelIfNoBuildUpdates(agentName, channelID, now)
	if targetChannelID == channelID {
		return channelID, nil
	}

	ch := d.findChannel(agentName, targetChannelID, now)
	if ch != nil && ch.IsThread() {
		return targetChannelID, nil
	}

	cfgPath := d.configPathForAgent(agentName)
	cfg := d.loadConfigFile(cfgPath, now)
	var mode string
	if cfg != nil {
		chName := ""
		if ch != nil {
			chName = ch.Name
		}
		mode = lookupChannelMode(cfg.Channels, cfg.SystemChannel, targetChannelID, chName)
	}
	if strings.ToLower(strings.TrimSpace(mode)) == "channel" {
		return targetChannelID, nil
	}

	threadTitle := formatBuildThreadTitle(title)
	if d.createThreadFn != nil {
		newThreadID, err := d.createThreadFn(targetChannelID, threadTitle)
		if err != nil {
			logBuildThreadWarn(ctx, "[vanadis-restate] failed to create build thread, falling back to channel", "agent", agentName, "channel_id", targetChannelID, "error", err)
			return targetChannelID, nil
		}
		if cleanID := strings.TrimSpace(newThreadID); cleanID != "" {
			return cleanID, nil
		}
		return targetChannelID, nil
	}

	sender, err := d.senderForAgent(agentName)
	if err != nil {
		logBuildThreadWarn(ctx, "[vanadis-restate] no discord sender for build thread creation, falling back to channel", "agent", agentName, "channel_id", targetChannelID, "error", err)
		return targetChannelID, nil
	}
	sess, ok := sender.(*discordgo.Session)
	if !ok || sess == nil {
		logBuildThreadWarn(ctx, "[vanadis-restate] no discord session for build thread creation, falling back to channel", "agent", agentName, "channel_id", targetChannelID)
		return targetChannelID, nil
	}
	var opts []discordgo.RequestOption
	if ctx != nil {
		opts = append(opts, discordgo.WithContext(ctx))
	}
	createdCh, err := sess.ThreadStartComplex(targetChannelID, &discordgo.ThreadStart{
		Name:                threadTitle,
		Type:                discordgo.ChannelTypeGuildPublicThread,
		AutoArchiveDuration: 1440,
	}, opts...)
	if err != nil {
		logBuildThreadWarn(ctx, "[vanadis-restate] failed to create build thread, falling back to channel", "agent", agentName, "channel_id", targetChannelID, "error", err)
		return targetChannelID, nil
	}
	if createdCh == nil || strings.TrimSpace(createdCh.ID) == "" {
		logBuildThreadWarn(ctx, "[vanadis-restate] created build thread has empty id, falling back to channel", "agent", agentName, "channel_id", targetChannelID)
		return targetChannelID, nil
	}
	d.setCachedChannelMeta(createdCh.ID, createdCh, now)
	return createdCh.ID, nil
}
