package router

import (
	"context"
	"net/http"
	"strings"

	"github.com/bwmarrin/discordgo"

	"github.com/azylman/aerial/services/synapse/internal/ericlient"
)

type eriClient = ericlient.Client

// DefaultOutboundDispatcher routes outbound Discord work to the ericlient.Client
// that owns eri dispatch, its HTTP clients, and its retry bounds.
type DefaultOutboundDispatcher struct {
	*eriClient

	cfgSrc ConfigSource
}

// NewDefaultOutboundDispatcher builds a dispatcher whose eri client comes
// from ericlient.NewClient(brainURL, client); a nil client gets ericlient's
// per-endpoint default timeouts.
func NewDefaultOutboundDispatcher(brainURL string, client *http.Client) *DefaultOutboundDispatcher {
	return &DefaultOutboundDispatcher{
		eriClient: ericlient.NewClient(brainURL, client),
	}
}

func (d *DefaultOutboundDispatcher) SetConfigSource(cfgSrc ConfigSource) {
	d.cfgSrc = cfgSrc
}

func (d *DefaultOutboundDispatcher) resolveEriURL(agent string) string {
	if d == nil || d.cfgSrc == nil || agent == "" {
		return ""
	}
	cfg := d.cfgSrc.Current()
	if cfg == nil {
		return ""
	}
	if bot, ok := cfg.Bots[agent]; ok && strings.TrimSpace(bot.EriURL) != "" {
		return strings.TrimSpace(bot.EriURL)
	}
	for k, bot := range cfg.Bots {
		if strings.EqualFold(k, agent) && strings.TrimSpace(bot.EriURL) != "" {
			return strings.TrimSpace(bot.EriURL)
		}
	}
	return ""
}

func (d *DefaultOutboundDispatcher) DispatchDiscordMessage(ctx context.Context, req DiscordMessageIngressRequest) error {
	return d.DispatchDiscordMessageToURL(ctx, d.resolveEriURL(req.Agent), req)
}

func (d *DefaultOutboundDispatcher) DispatchDiscordInteractionForAgent(ctx context.Context, agent string, interaction *discordgo.Interaction) error {
	return d.DispatchDiscordInteractionToURL(ctx, d.resolveEriURL(agent), interaction)
}
