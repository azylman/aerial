package cards

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/agent"
	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/services/eri/pkg/delivery"
)

const errDomain = "eri.cards"

const (
	defaultChannelPace       = 1 * time.Second
	defaultSinkCheckInterval = 15 * time.Second
	defaultDeliveryTimeout   = 15 * time.Second
	defaultReconcileInterval = 30 * time.Second
	reconcileBatchLimit      = 50
	reconcilePublishTimeout  = 3 * time.Second
	cardSinkMessageThreshold = 4
	cardSinkQueryLimit       = 20
	cardSinkIdleThreshold    = 15 * time.Minute
	maxRetryDelay            = 60 * time.Second
	minRateLimitDelay        = 500 * time.Millisecond
	discordUnknownMsgID      = 10008
)

var errCardStateChanged = errors.New("cards: card state changed concurrently")

func normalizeAgent(agentName string) string {
	return strutil.FirstNonEmpty(agent.Normalize(agentName), defaultAgent)
}

// ConsumerNameForAgent returns the per-agent durable pull consumer name on AERIAL_COALESCED.
func ConsumerNameForAgent(agentName string) string {
	return "eri-discord-cards-" + normalizeAgent(agentName)
}

// DiscordClient abstracts the Discord REST methods used by Consumer.
type DiscordClient interface {
	ChannelMessageSendIdempotent(channelID string, data *discordgo.MessageSend, nonce string, enforceNonce bool, options ...discordgo.RequestOption) (*discordgo.Message, error)
	ChannelMessageEditComplex(m *discordgo.MessageEdit, options ...discordgo.RequestOption) (*discordgo.Message, error)
	ChannelMessageDelete(channelID, messageID string, options ...discordgo.RequestOption) error
	ChannelMessages(channelID string, limit int, beforeID, afterID, aroundID string, options ...discordgo.RequestOption) ([]*discordgo.Message, error)
}

type sessionClient struct {
	*discordgo.Session
}

type idempotentMessageSend struct {
	Components      []discordgo.MessageComponent      `json:"components,omitempty"`
	Flags           discordgo.MessageFlags            `json:"flags,omitempty"`
	AllowedMentions *discordgo.MessageAllowedMentions `json:"allowed_mentions,omitempty"`
	Nonce           string                            `json:"nonce,omitempty"`
	EnforceNonce    bool                              `json:"enforce_nonce,omitempty"`
}

// NewSessionClient wraps a *discordgo.Session as a DiscordClient supporting
// Discord's enforce_nonce idempotent message creation.
func NewSessionClient(s *discordgo.Session) DiscordClient {
	if s == nil {
		return nil
	}
	return &sessionClient{Session: s}
}

func (c *sessionClient) Application(appID string) (*discordgo.Application, error) {
	if c.Session == nil || c.Client == nil || c.Ratelimiter == nil {
		return nil, oops.In(errDomain).New("cards: uninitialized discordgo session")
	}
	endpoint := discordgo.EndpointApplication(appID)
	resp, err := c.RequestWithBucketID("GET", endpoint, nil, endpoint, discordgo.WithRetryOnRatelimit(false))
	if err != nil {
		return nil, err
	}
	var app discordgo.Application
	if err := json.Unmarshal(resp, &app); err != nil {
		return nil, err
	}
	return &app, nil
}

func (c *sessionClient) ChannelMessageSendIdempotent(channelID string, data *discordgo.MessageSend, nonce string, enforceNonce bool, options ...discordgo.RequestOption) (*discordgo.Message, error) {
	payload := idempotentMessageSend{
		Components:      data.Components,
		Flags:           data.Flags,
		AllowedMentions: data.AllowedMentions,
		Nonce:           nonce,
		EnforceNonce:    enforceNonce,
	}
	endpoint := discordgo.EndpointChannelMessages(channelID)
	resp, err := c.RequestWithBucketID("POST", endpoint, payload, endpoint, options...)
	if err != nil {
		return nil, err
	}
	var msg discordgo.Message
	if err := json.Unmarshal(resp, &msg); err != nil {
		return nil, err
	}
	return &msg, nil
}

// cardSendNonce returns a deterministic 24-char hex nonce (<=25 chars, Discord's limit)
// scoped to (cardKey, sinkSeq) so overlapping pods deduplicate creates via enforce_nonce.
func cardSendNonce(cardKey string, sinkSeq int64) string {
	sum := sha256.Sum256([]byte(cardKey + ":" + strconv.FormatInt(sinkSeq, 10)))
	return hex.EncodeToString(sum[:12])
}

// ConsumerConfig configures the domain-agnostic Discord card consumer.
type ConsumerConfig struct {
	Agent             string
	Store             Store
	Bus               pubsub.Bus
	Discord           DiscordClient
	EmojiCache        *progresscard.EmojiCache
	ChannelPace       time.Duration
	SinkCheckInterval time.Duration
	DeliveryTimeout   time.Duration
	ReconcileInterval time.Duration
	Now               func() time.Time
}

// Consumer subscribes to aerial.coalesced.cards.<agent>.> on AERIAL_COALESCED and renders
// normalized discord_cards + discord_card_steps rows directly to Discord.
type Consumer struct {
	agent             string
	store             Store
	bus               pubsub.Bus
	discord           DiscordClient
	emojiCache        *progresscard.EmojiCache
	pace              time.Duration
	sinkCheckInterval time.Duration
	deliveryTimeout   time.Duration
	reconcileInterval time.Duration
	now               func() time.Time

	mu              sync.Mutex
	sub             pubsub.Subscription
	warmCancel      context.CancelFunc
	warmWG          sync.WaitGroup
	reconcileCancel context.CancelFunc
	reconcileWG     sync.WaitGroup
	lastSent        map[string]time.Time
	lastSinkCheck   map[string]time.Time
}

// NewConsumer constructs a Consumer from cfg.
func NewConsumer(cfg ConsumerConfig) (*Consumer, error) {
	if cfg.Store == nil {
		return nil, oops.In(errDomain).New("cards: store is required")
	}
	if cfg.Bus == nil {
		return nil, oops.In(errDomain).New("cards: bus is required")
	}
	if cfg.Discord == nil {
		return nil, oops.In(errDomain).New("cards: discord client is required")
	}
	pace := cfg.ChannelPace
	if pace == 0 {
		pace = defaultChannelPace
	}
	sinkCheckInterval := cfg.SinkCheckInterval
	if sinkCheckInterval == 0 {
		sinkCheckInterval = defaultSinkCheckInterval
	}
	deliveryTimeout := cfg.DeliveryTimeout
	if deliveryTimeout <= 0 {
		deliveryTimeout = defaultDeliveryTimeout
	}
	reconcileInterval := cfg.ReconcileInterval
	if reconcileInterval == 0 {
		reconcileInterval = defaultReconcileInterval
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	emojiCache := cfg.EmojiCache
	if emojiCache == nil {
		emojiCache = progresscard.NewEmojiCache()
	}
	return &Consumer{
		agent:             normalizeAgent(cfg.Agent),
		store:             cfg.Store,
		bus:               cfg.Bus,
		discord:           cfg.Discord,
		emojiCache:        emojiCache,
		pace:              pace,
		sinkCheckInterval: sinkCheckInterval,
		deliveryTimeout:   deliveryTimeout,
		reconcileInterval: reconcileInterval,
		now:               nowFn,
		lastSent:          make(map[string]time.Time),
		lastSinkCheck:     make(map[string]time.Time),
	}, nil
}

// Start registers the durable pull subscription on AERIAL_COALESCED and asynchronously
// pre-warms Discord Application Emojis so fresh bots have custom icons ready before the first card renders.
func (c *Consumer) Start(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sub != nil {
		return nil
	}
	wildcard := cardwire.CardSyncWildcard(c.agent)
	durable := ConsumerNameForAgent(c.agent)
	var (
		sub pubsub.Subscription
		err error
	)
	if optSub, ok := c.bus.(pubsub.OptionSubscriber); ok {
		sub, err = optSub.SubscribeWithOptions(ctx, wildcard, durable, c.handleMessage, pubsub.SubscribeOptions{
			MaxAckPending: 1,
		})
	} else {
		sub, err = c.bus.Subscribe(ctx, wildcard, durable, c.handleMessage)
	}
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "cards: subscribe %s", wildcard)
	}
	c.sub = sub
	if provider, ok := c.discord.(progresscard.ApplicationEmojiClient); ok && c.emojiCache != nil {
		warmCtx, cancel := context.WithCancel(ctx)
		c.warmCancel = cancel
		c.warmWG.Go(func() {
			c.emojiCache.Provision(warmCtx, c.agent, provider)
		})
	}
	if c.reconcileInterval > 0 {
		reconcileCtx, reconcileCancel := context.WithCancel(ctx)
		c.reconcileCancel = reconcileCancel
		c.reconcileWG.Go(func() {
			c.runReconciler(reconcileCtx)
		})
	}
	return nil
}

// Stop cancels any in-flight emoji warmup and reconciler, waits for them to exit, and unsubscribes the card consumer.
func (c *Consumer) Stop() error {
	c.mu.Lock()
	sub := c.sub
	c.sub = nil
	warmCancel := c.warmCancel
	c.warmCancel = nil
	reconcileCancel := c.reconcileCancel
	c.reconcileCancel = nil
	c.mu.Unlock()
	if warmCancel != nil {
		warmCancel()
	}
	if reconcileCancel != nil {
		reconcileCancel()
	}
	c.warmWG.Wait()
	c.reconcileWG.Wait()
	if sub == nil {
		return nil
	}
	return sub.Unsubscribe()
}

func (c *Consumer) runReconciler(ctx context.Context) {
	c.reconcileOnce(ctx)
	if c.reconcileInterval <= 0 {
		return
	}
	ticker := time.NewTicker(c.reconcileInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.reconcileOnce(ctx)
		}
	}
}

func (c *Consumer) reconcileOnce(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	pending, err := c.store.ListPendingRenderCards(ctx, c.agent, reconcileBatchLimit)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("[cards] warning: reconciler list pending cards failed: %v", err)
		}
		return
	}
	for _, card := range pending {
		if ctx.Err() != nil {
			return
		}
		pubCtx, cancel := context.WithTimeout(ctx, reconcilePublishTimeout)
		poke := cardwire.CardSyncPoke{
			CardKey:   card.CardKey,
			Agent:     card.Agent,
			ChannelID: card.ChannelID,
			Source:    "reconciler",
		}
		err := c.bus.Publish(pubCtx, cardwire.CardSyncSubject(card.Agent, card.CardKey), "", poke)
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Printf("[cards] warning: reconciler publish poke for %s failed: %v", card.CardKey, err)
		}
	}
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
	var poke cardwire.CardSyncPoke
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
	if cardAgent := normalizeAgent(bundle.Card.Agent); cardAgent != c.agent {
		log.Printf("[cards] warning: ignoring card %s for agent %q on %q consumer; acking", cardKey, cardAgent, c.agent)
		return msg.Ack()
	}
	if strings.TrimSpace(bundle.Card.ChannelID) == "" {
		log.Printf("[cards] terminal: card %s has empty channel_id; acking", cardKey)
		return msg.Ack()
	}

	if err := c.waitChannelPace(ctx, bundle.Card.ChannelID); err != nil {
		return msg.NakWithDelay(c.pace)
	}

	observedSeq := bundle.Card.RenderRequestedSeq
	var emojis *progresscard.EmojiSet
	if provider, ok := c.discord.(progresscard.ApplicationEmojiClient); ok && c.emojiCache != nil {
		emojis = c.emojiCache.Resolve(ctx, c.agent, provider)
	}
	components := RenderBundle(bundle, c.now(), emojis)
	deliverCtx, cancel := context.WithTimeout(ctx, c.deliveryTimeout)
	defer cancel()
	if err := c.deliver(deliverCtx, bundle.Card, components, observedSeq); err != nil {
		return c.handleDeliveryError(ctx, msg, cardKey, observedSeq, err)
	}
	return msg.Ack()
}

// RenderBundle converts a normalized CardWithSteps into Discord Components V2.
func RenderBundle(bundle *CardWithSteps, now time.Time, emojis ...*progresscard.EmojiSet) []discordgo.MessageComponent {
	card := bundle.Card
	accent := card.AccentColor
	if accent == 0 {
		accent = progresscard.ColorActive
	}
	var emojiSet *progresscard.EmojiSet
	if len(emojis) > 0 {
		emojiSet = emojis[0]
	}
	pc := progresscard.Card{
		AccentColor: accent,
		Header:      card.Header,
		Banner:      card.Banner,
		Now:         now,
		Emojis:      emojiSet,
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
		if prose := strings.TrimSpace(delivery.RedactOutbound(st.ProseLine)); prose != "" {
			step.SubLines = append(step.SubLines, prose)
		}
		if tool := strings.TrimSpace(delivery.RedactOutbound(st.ToolLine)); tool != "" {
			step.SubLines = append(step.SubLines, tool)
		}
		pc.Steps = append(pc.Steps, step)
	}
	return progresscard.Render(pc)
}

func parseProgressStage(raw string) progresscard.Stage {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case cardwire.CardStageDone:
		return progresscard.StageDone
	case cardwire.CardStageInProgress:
		return progresscard.StageInProgress
	case cardwire.CardStageFailed:
		return progresscard.StageFailed
	default:
		return progresscard.StagePending
	}
}

func isCardActive(card CardRecord) bool {
	return card.CompletedAt == nil || card.CompletedAt.IsZero()
}

func shouldSinkCardMessages(msgs []*discordgo.Message, cardMessageID string, now time.Time) bool {
	nonCardCount := 0
	var newest time.Time
	for _, m := range msgs {
		if m == nil || m.ID == cardMessageID || m.Flags&discordgo.MessageFlagsIsComponentsV2 != 0 {
			continue
		}
		nonCardCount++
		if nonCardCount >= cardSinkMessageThreshold {
			return true
		}
		if m.Timestamp.After(newest) {
			newest = m.Timestamp
		}
	}
	return nonCardCount > 0 && !newest.IsZero() && now.Sub(newest) >= cardSinkIdleThreshold
}

func (c *Consumer) shouldAutoSink(_ context.Context, card CardRecord, reqOpts ...discordgo.RequestOption) bool {
	if strings.TrimSpace(card.ChannelID) == "" || strings.TrimSpace(card.MessageID) == "" {
		return false
	}
	nowFn := c.now
	if nowFn == nil {
		nowFn = time.Now
	}
	now := nowFn()

	if c.sinkCheckInterval > 0 {
		c.mu.Lock()
		if last, ok := c.lastSinkCheck[card.CardKey]; ok && now.Sub(last) < c.sinkCheckInterval {
			c.mu.Unlock()
			return false
		}
		if c.lastSinkCheck == nil {
			c.lastSinkCheck = make(map[string]time.Time)
		}
		for k, ts := range c.lastSinkCheck {
			if now.Sub(ts) >= c.sinkCheckInterval {
				delete(c.lastSinkCheck, k)
			}
		}
		c.lastSinkCheck[card.CardKey] = now
		c.mu.Unlock()
	}

	msgs, err := c.discord.ChannelMessages(card.ChannelID, cardSinkQueryLimit, "", card.MessageID, "", reqOpts...)
	if err != nil {
		return false
	}
	return shouldSinkCardMessages(msgs, card.MessageID, now)
}

func (c *Consumer) deliver(ctx context.Context, card CardRecord, components []discordgo.MessageComponent, observedSeq int64) error {
	active := isCardActive(card)
	if !active {
		c.mu.Lock()
		delete(c.lastSinkCheck, card.CardKey)
		c.mu.Unlock()
	}
	if card.MessageID == "" {
		return c.sendAndRecord(ctx, card, components, observedSeq)
	}
	reqOpts := []discordgo.RequestOption{
		discordgo.WithRetryOnRatelimit(false),
		discordgo.WithContext(ctx),
	}
	explicitSink := card.SinkRequestedSeq > card.SinkAppliedSeq
	autoSink := !explicitSink && active && c.shouldAutoSink(ctx, card, reqOpts...)
	if autoSink {
		updated, bumped, err := c.store.RequestSinkIfSeq(ctx, card.CardKey, card.SinkRequestedSeq)
		if err != nil {
			return err
		}
		if !bumped {
			return errCardStateChanged
		}
		card = updated
	}
	if explicitSink || autoSink {
		if err := c.discord.ChannelMessageDelete(card.ChannelID, card.MessageID, reqOpts...); err != nil && !isDiscordNotFound(err) {
			return err
		}
		return c.sendAndRecord(ctx, card, components, observedSeq)
	}

	edit := &discordgo.MessageEdit{
		Channel:         card.ChannelID,
		ID:              card.MessageID,
		Flags:           discordgo.MessageFlagsIsComponentsV2,
		Components:      &components,
		AllowedMentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}},
	}
	_, err := c.discord.ChannelMessageEditComplex(edit, reqOpts...)
	if err == nil {
		return c.store.RecordRenderApplied(ctx, card.CardKey, observedSeq)
	}
	if !isDiscordUnknownMessage(err) {
		return err
	}
	updated, cleared, clearErr := c.store.ClearMessageID(ctx, card.CardKey, card.MessageID)
	if clearErr != nil {
		return clearErr
	}
	if !cleared {
		return errCardStateChanged
	}
	return c.sendAndRecord(ctx, updated, components, observedSeq)
}

func (c *Consumer) sendAndRecord(ctx context.Context, card CardRecord, components []discordgo.MessageComponent, observedSeq int64) error {
	reqOpts := []discordgo.RequestOption{
		discordgo.WithRetryOnRatelimit(false),
		discordgo.WithContext(ctx),
	}
	msg, err := c.discord.ChannelMessageSendIdempotent(card.ChannelID, &discordgo.MessageSend{
		Flags:           discordgo.MessageFlagsIsComponentsV2 | discordgo.MessageFlagsSuppressNotifications,
		Components:      components,
		AllowedMentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}},
	}, cardSendNonce(card.CardKey, card.SinkRequestedSeq), true, reqOpts...)
	if err != nil {
		return err
	}
	if msg == nil || strings.TrimSpace(msg.ID) == "" {
		return oops.In(errDomain).New("cards: discord send returned empty message id")
	}
	if err = c.store.RecordDelivery(ctx, card.CardKey, msg.ID, card.SinkRequestedSeq, 0); err != nil {
		return err
	}
	// Apply current components via edit so a Discord enforce_nonce deduplicated
	// response never leaves the message stuck on an older payload.
	if _, err = c.discord.ChannelMessageEditComplex(&discordgo.MessageEdit{
		Channel:         card.ChannelID,
		ID:              msg.ID,
		Flags:           discordgo.MessageFlagsIsComponentsV2,
		Components:      &components,
		AllowedMentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}},
	}, reqOpts...); err != nil {
		return err
	}
	return c.store.RecordRenderApplied(ctx, card.CardKey, observedSeq)
}

func (c *Consumer) handleDeliveryError(ctx context.Context, msg pubsub.Message, cardKey string, observedSeq int64, err error) error {
	if errors.Is(err, errCardStateChanged) {
		return msg.NakWithDelay(minRateLimitDelay)
	}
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
		case code >= http.StatusInternalServerError:
			delay := pubsub.NakBackoff(msg.NumDelivered(), maxRetryDelay)
			log.Printf("[cards] retryable Discord %d for %s; naking for %s: %v", code, cardKey, delay, err)
			return msg.NakWithDelay(delay)
		case code == http.StatusBadRequest || code == http.StatusForbidden || code == http.StatusNotFound:
			log.Printf("[cards] terminal Discord %d for %s; acking: %v", code, cardKey, err)
			if c.store != nil {
				if recErr := c.store.RecordRenderApplied(ctx, cardKey, observedSeq); recErr != nil {
					log.Printf("[cards] warning: record render applied after terminal Discord %d for %s: %v", code, cardKey, recErr)
				}
			}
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
