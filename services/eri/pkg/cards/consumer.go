package cards

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/pkg/pubsub"
)

const (
	// ConsumerName is the durable pull consumer name on AERIAL_COALESCED.
	ConsumerName = "eri-discord-cards"
	// CardSyncWildcard matches all per-card coalesced sync pokes.
	CardSyncWildcard = pubsub.SubjectAerialCoalescedCardPrefix + ">"

	defaultChannelPace  = 1 * time.Second
	maxRetryDelay       = 60 * time.Second
	minRateLimitDelay   = 500 * time.Millisecond
	discordUnknownMsgID = 10008
)

// DiscordClient abstracts the discordgo.Session methods used by Consumer.
type DiscordClient interface {
	ChannelMessageSendComplex(channelID string, data *discordgo.MessageSend, options ...discordgo.RequestOption) (*discordgo.Message, error)
	ChannelMessageEditComplex(m *discordgo.MessageEdit, options ...discordgo.RequestOption) (*discordgo.Message, error)
	ChannelMessageDelete(channelID, messageID string, options ...discordgo.RequestOption) error
}

// ConsumerConfig configures the domain-agnostic Discord card consumer.
type ConsumerConfig struct {
	Store       Store
	Bus         pubsub.Bus
	Discord     DiscordClient
	ChannelPace time.Duration
	Now         func() time.Time
}

// Consumer subscribes to aerial.coalesced.card.> on AERIAL_COALESCED and renders
// normalized discord_cards + discord_card_steps rows directly to Discord.
type Consumer struct {
	store   Store
	bus     pubsub.Bus
	discord DiscordClient
	pace    time.Duration
	now     func() time.Time

	mu       sync.Mutex
	sub      pubsub.Subscription
	lastSent map[string]time.Time
}

// NewConsumer constructs a Consumer from cfg.
func NewConsumer(cfg ConsumerConfig) (*Consumer, error) {
	if cfg.Store == nil {
		return nil, errors.New("cards: store is required")
	}
	if cfg.Bus == nil {
		return nil, errors.New("cards: bus is required")
	}
	if cfg.Discord == nil {
		return nil, errors.New("cards: discord client is required")
	}
	pace := cfg.ChannelPace
	if pace == 0 {
		pace = defaultChannelPace
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Consumer{
		store:    cfg.Store,
		bus:      cfg.Bus,
		discord:  cfg.Discord,
		pace:     pace,
		now:      nowFn,
		lastSent: make(map[string]time.Time),
	}, nil
}

// Start registers the durable pull subscription on AERIAL_COALESCED.
func (c *Consumer) Start(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sub != nil {
		return nil
	}
	sub, err := c.bus.Subscribe(ctx, CardSyncWildcard, ConsumerName, c.handleMessage)
	if err != nil {
		return fmt.Errorf("cards: subscribe %s: %w", CardSyncWildcard, err)
	}
	c.sub = sub
	return nil
}

// Stop unsubscribes the card consumer.
func (c *Consumer) Stop() error {
	c.mu.Lock()
	sub := c.sub
	c.sub = nil
	c.mu.Unlock()
	if sub == nil {
		return nil
	}
	return sub.Unsubscribe()
}

func (c *Consumer) waitChannelPace(ctx context.Context, channelID string) error {
	if c.pace <= 0 {
		return nil
	}
	c.mu.Lock()
	last := c.lastSent[channelID]
	now := c.now()
	var wait time.Duration
	if !last.IsZero() {
		if elapsed := now.Sub(last); elapsed < c.pace {
			wait = c.pace - elapsed
		}
	}
	c.mu.Unlock()

	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}

	c.mu.Lock()
	c.lastSent[channelID] = c.now()
	c.mu.Unlock()
	return nil
}

func (c *Consumer) handleMessage(ctx context.Context, msg pubsub.Message) error {
	var poke pubsub.CardSyncPoke
	if err := json.Unmarshal(msg.Data(), &poke); err != nil {
		log.Printf("[cards] terminal: invalid CardSyncPoke JSON: %v", err)
		return msg.Ack()
	}
	cardKey := strings.TrimSpace(poke.CardKey)
	if cardKey == "" {
		log.Printf("[cards] terminal: empty card_key in CardSyncPoke")
		return msg.Ack()
	}

	bundle, err := c.store.GetCardWithSteps(ctx, cardKey)
	if errors.Is(err, ErrCardNotFound) {
		log.Printf("[cards] terminal: card %s not found; acking", cardKey)
		return msg.Ack()
	}
	if err != nil {
		log.Printf("[cards] retryable: load card %s: %v", cardKey, err)
		return msg.NakWithDelay(pubsub.NakBackoff(msg.NumDelivered(), maxRetryDelay))
	}
	if strings.TrimSpace(bundle.Card.ChannelID) == "" {
		log.Printf("[cards] terminal: card %s has empty channel_id; acking", cardKey)
		return msg.Ack()
	}

	if err := c.waitChannelPace(ctx, bundle.Card.ChannelID); err != nil {
		return msg.NakWithDelay(c.pace)
	}

	components := RenderBundle(bundle, c.now())
	if err := c.deliver(ctx, bundle.Card, components); err != nil {
		return handleDeliveryError(msg, cardKey, err)
	}
	return msg.Ack()
}

// RenderBundle converts a normalized CardWithSteps into Discord Components V2.
func RenderBundle(bundle *CardWithSteps, now time.Time) []discordgo.MessageComponent {
	card := bundle.Card
	accent := card.AccentColor
	if accent == 0 {
		accent = progresscard.ColorActive
	}
	pc := progresscard.Card{
		AccentColor: accent,
		Header:      card.Header,
		Banner:      card.Banner,
		Summary:     card.Summary,
		Now:         now,
		Steps:       make([]progresscard.Step, 0, len(bundle.Steps)),
	}
	if card.StartedAt != nil {
		pc.StartedAt = *card.StartedAt
	}
	if card.CompletedAt != nil && !card.CompletedAt.IsZero() {
		pc.CompletedAt = *card.CompletedAt
		pc.Finalized = true
	}

	for _, st := range bundle.Steps {
		linkURL := strings.TrimSpace(st.LinkURL)
		linkLabel := strings.TrimSpace(st.LinkLabel)
		if linkURL != "" && linkLabel == "" {
			linkLabel = "Open"
		}
		step := progresscard.Step{
			Stage:     parseProgressStage(st.Stage),
			Badge:     st.Badge,
			Tag:       st.Tag,
			Label:     st.Label,
			LinkLabel: linkLabel,
			LinkURL:   linkURL,
		}
		if st.StartedAt != nil {
			step.StartedAt = *st.StartedAt
		}
		if st.CompletedAt != nil {
			step.CompletedAt = *st.CompletedAt
		}
		if prose := strings.TrimSpace(st.ProseLine); prose != "" {
			step.SubLines = append(step.SubLines, prose)
		}
		if tool := strings.TrimSpace(st.ToolLine); tool != "" {
			step.SubLines = append(step.SubLines, tool)
		}
		pc.Steps = append(pc.Steps, step)
	}
	return progresscard.Render(pc)
}

func parseProgressStage(raw string) progresscard.Stage {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case eriwire.CardStageDone:
		return progresscard.StageDone
	case eriwire.CardStageInProgress:
		return progresscard.StageInProgress
	case eriwire.CardStageFailed:
		return progresscard.StageFailed
	default:
		return progresscard.StagePending
	}
}

func (c *Consumer) deliver(ctx context.Context, card CardRecord, components []discordgo.MessageComponent) error {
	reqOpts := []discordgo.RequestOption{
		discordgo.WithRetryOnRatelimit(false),
		discordgo.WithContext(ctx),
	}
	needRepost := card.MessageID != "" && card.SinkRequestedSeq > card.SinkAppliedSeq
	if needRepost {
		if err := c.discord.ChannelMessageDelete(card.ChannelID, card.MessageID, reqOpts...); err != nil && !isDiscordNotFound(err) {
			return err
		}
		return c.sendAndRecord(ctx, card, components)
	}
	if card.MessageID == "" {
		return c.sendAndRecord(ctx, card, components)
	}

	edit := &discordgo.MessageEdit{
		Channel:    card.ChannelID,
		ID:         card.MessageID,
		Flags:      discordgo.MessageFlagsIsComponentsV2,
		Components: &components,
	}
	if _, err := c.discord.ChannelMessageEditComplex(edit, reqOpts...); err != nil {
		if isDiscordUnknownMessage(err) {
			if clearErr := c.store.ClearMessageID(ctx, card.CardKey); clearErr != nil {
				return clearErr
			}
			return c.sendAndRecord(ctx, card, components)
		}
		return err
	}
	return nil
}

func (c *Consumer) sendAndRecord(ctx context.Context, card CardRecord, components []discordgo.MessageComponent) error {
	msg, err := c.discord.ChannelMessageSendComplex(card.ChannelID, &discordgo.MessageSend{
		Flags:      discordgo.MessageFlagsIsComponentsV2,
		Components: components,
	}, discordgo.WithRetryOnRatelimit(false), discordgo.WithContext(ctx))
	if err != nil {
		return err
	}
	if msg == nil || strings.TrimSpace(msg.ID) == "" {
		return errors.New("cards: discord send returned empty message id")
	}
	return c.store.RecordDelivery(ctx, card.CardKey, msg.ID, card.SinkRequestedSeq)
}

func handleDeliveryError(msg pubsub.Message, cardKey string, err error) error {
	if rlErr, ok := errors.AsType[*discordgo.RateLimitError](err); ok {
		delay := pubsub.NakBackoff(msg.NumDelivered(), maxRetryDelay)
		if rlErr.RateLimit != nil && rlErr.TooManyRequests != nil && rlErr.RetryAfter > 0 {
			delay = rlErr.RetryAfter
		}
		delay = min(max(delay, minRateLimitDelay), maxRetryDelay)
		log.Printf("[cards] rate-limited (429) for %s; naking for %s", cardKey, delay)
		return msg.NakWithDelay(delay)
	}
	var restErr *discordgo.RESTError
	if errors.As(err, &restErr) && restErr.Response != nil {
		code := restErr.Response.StatusCode
		switch {
		case code == http.StatusTooManyRequests:
			delay := parseRetryAfter(restErr, pubsub.NakBackoff(msg.NumDelivered(), maxRetryDelay))
			log.Printf("[cards] rate-limited (429) for %s; naking for %s", cardKey, delay)
			return msg.NakWithDelay(delay)
		case code >= http.StatusInternalServerError:
			delay := pubsub.NakBackoff(msg.NumDelivered(), maxRetryDelay)
			log.Printf("[cards] retryable Discord %d for %s; naking for %s: %v", code, cardKey, delay, err)
			return msg.NakWithDelay(delay)
		case code == http.StatusBadRequest || code == http.StatusForbidden || code == http.StatusNotFound:
			log.Printf("[cards] terminal Discord %d for %s; acking: %v", code, cardKey, err)
			return msg.Ack()
		}
	}
	delay := pubsub.NakBackoff(msg.NumDelivered(), maxRetryDelay)
	log.Printf("[cards] retryable delivery error for %s; naking for %s: %v", cardKey, delay, err)
	return msg.NakWithDelay(delay)
}

func isDiscordNotFound(err error) bool {
	var restErr *discordgo.RESTError
	return errors.As(err, &restErr) && restErr.Response != nil && restErr.Response.StatusCode == http.StatusNotFound
}

func isDiscordUnknownMessage(err error) bool {
	var restErr *discordgo.RESTError
	if !errors.As(err, &restErr) {
		return false
	}
	if restErr.Message != nil && restErr.Message.Code == discordUnknownMsgID {
		return true
	}
	return restErr.Response != nil && restErr.Response.StatusCode == http.StatusNotFound
}

func parseRetryAfter(restErr *discordgo.RESTError, fallback time.Duration) time.Duration {
	if restErr != nil && restErr.Response != nil && restErr.Response.Header != nil {
		if raw := strings.TrimSpace(restErr.Response.Header.Get("Retry-After")); raw != "" {
			if secs, err := strconv.ParseFloat(raw, 64); err == nil && secs > 0 {
				d := time.Duration(secs * float64(time.Second))
				return min(max(d, minRateLimitDelay), maxRetryDelay)
			}
		}
	}
	return min(max(fallback, minRateLimitDelay), maxRetryDelay)
}
