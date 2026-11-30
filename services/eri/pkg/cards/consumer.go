package cards

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/azylman/aerial/pkg/buildplan"
	"github.com/azylman/aerial/pkg/k8sauth"
	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/eri/pkg/delivery"
)

const (
	// ConsumerDurableName is the named durable pull consumer on AERIAL_COALESCED.
	ConsumerDurableName = "eri-discord-cards"

	// DefaultChannelPaceInterval is the minimum interval between Discord REST writes per channel.
	DefaultChannelPaceInterval = 2 * time.Second

	defaultNakMaxDelay    = 30 * time.Second
	defaultRateLimitDelay = 2 * time.Second
	checklistContainerID  = 900101
	buildContainerID      = 900201
)

// ErrBuildNotFound is returned when Vanadis responds 404 for a build ID.
var ErrBuildNotFound = errors.New("cards: build not found")

// BuildSnapshot holds the build and chunk state returned by Vanadis GET /builds/{id}.
type BuildSnapshot struct {
	Build  buildplan.VanadisBuild   `json:"build"`
	Chunks []buildplan.VanadisChunk `json:"chunks"`
}

// BuildFetcher retrieves authoritative build and chunk state from Vanadis over HTTP.
type BuildFetcher interface {
	FetchBuild(ctx context.Context, buildID string) (*BuildSnapshot, error)
}

// HTTPBuildFetcher implements BuildFetcher via authenticated GET /builds/{id} against Vanadis.
type HTTPBuildFetcher struct {
	baseURL string
	client  *http.Client
}

// NewHTTPBuildFetcher constructs an HTTPBuildFetcher. When client is nil, a traced HTTP client
// with Kubernetes ServiceAccount bearer-token transport is used.
func NewHTTPBuildFetcher(baseURL string, client *http.Client) *HTTPBuildFetcher {
	if client == nil {
		client = tracing.Client(&http.Client{
			Timeout:   10 * time.Second,
			Transport: k8sauth.NewServiceAccountTransport(http.DefaultTransport, k8sauth.DefaultTokenPath),
		})
	}
	return &HTTPBuildFetcher{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		client:  client,
	}
}

// FetchBuild calls GET /builds/{id} on Vanadis and decodes the build snapshot.
func (f *HTTPBuildFetcher) FetchBuild(ctx context.Context, buildID string) (*BuildSnapshot, error) {
	if f == nil || f.baseURL == "" {
		return nil, fmt.Errorf("cards: vanadis base URL is not configured")
	}
	buildID = strings.TrimSpace(buildID)
	if buildID == "" {
		return nil, ErrBuildNotFound
	}
	endpoint := f.baseURL + "/builds/" + url.PathEscape(buildID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrBuildNotFound
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 512))
		if readErr != nil {
			body = nil
		}
		return nil, fmt.Errorf("cards: vanadis GET /builds/%s returned status %d: %s", buildID, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var snap BuildSnapshot
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		return nil, fmt.Errorf("cards: decode vanadis build %s: %w", buildID, err)
	}
	return &snap, nil
}

// DiscordSender abstracts Discord Components V2 message delivery for the card consumer.
type DiscordSender interface {
	SendComponentsV2(channelID string, components []discordgo.MessageComponent) (string, error)
	EditComponentsV2(channelID, messageID string, components []discordgo.MessageComponent) error
	DeleteMessage(channelID, messageID string) error
}

type sessionDiscordSender struct {
	session *discordgo.Session
}

// NewSessionSender adapts a *discordgo.Session to DiscordSender via eri/pkg/delivery.
func NewSessionSender(s *discordgo.Session) DiscordSender {
	if s == nil {
		return nil
	}
	return &sessionDiscordSender{session: s}
}

func (s *sessionDiscordSender) SendComponentsV2(channelID string, components []discordgo.MessageComponent) (string, error) {
	return delivery.SendComponentsV2(s.session, channelID, components)
}

func (s *sessionDiscordSender) EditComponentsV2(channelID, messageID string, components []discordgo.MessageComponent) error {
	return delivery.EditComponentsV2(s.session, channelID, messageID, components)
}

func (s *sessionDiscordSender) DeleteMessage(channelID, messageID string) error {
	return delivery.DeleteMessage(s.session, channelID, messageID)
}

// ChecklistState is the JSON payload stored in discord_cards.checklist_json.
type ChecklistState struct {
	Title       string              `json:"title,omitempty"`
	Header      string              `json:"header,omitempty"`
	Banner      string              `json:"banner,omitempty"`
	Summary     string              `json:"summary,omitempty"`
	AccentColor int                 `json:"accent_color,omitempty"`
	Steps       []progresscard.Step `json:"steps,omitempty"`
	StartedAt   time.Time           `json:"started_at,omitzero"`
	CompletedAt time.Time           `json:"completed_at,omitzero"`
	Finalized   bool                `json:"finalized,omitempty"`
}

// ConsumerOption configures a Consumer.
type ConsumerOption func(*Consumer)

// WithPaceInterval overrides the per-channel pacing interval (default 2s).
func WithPaceInterval(d time.Duration) ConsumerOption {
	return func(c *Consumer) {
		if d >= 0 {
			c.paceInterval = d
		}
	}
}

// WithNowFunc overrides the clock function for deterministic tests.
func WithNowFunc(fn func() time.Time) ConsumerOption {
	return func(c *Consumer) {
		if fn != nil {
			c.nowFn = fn
		}
	}
}

// Consumer subscribes to AERIAL_COALESCED card pokes and renders/delivers unified Discord cards.
type Consumer struct {
	store        Store
	bus          pubsub.Bus
	fetcher      BuildFetcher
	sender       DiscordSender
	paceInterval time.Duration
	nowFn        func() time.Time

	subMu sync.Mutex
	sub   pubsub.Subscription

	cardLocks [64]sync.Mutex

	paceMu      sync.Mutex
	channelPace map[string]*channelPacer
}

type channelPacer struct {
	mu   sync.Mutex
	last time.Time
}

// NewConsumer constructs a unified Discord card consumer.
func NewConsumer(store Store, bus pubsub.Bus, fetcher BuildFetcher, sender DiscordSender, opts ...ConsumerOption) *Consumer {
	c := &Consumer{
		store:        store,
		bus:          bus,
		fetcher:      fetcher,
		sender:       sender,
		paceInterval: DefaultChannelPaceInterval,
		nowFn:        time.Now,
		channelPace:  make(map[string]*channelPacer),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// Start subscribes the named durable pull consumer to aerial.coalesced.card.>.
func (c *Consumer) Start(ctx context.Context) error {
	if c.bus == nil {
		return fmt.Errorf("cards: consumer bus is nil")
	}
	if c.store == nil {
		return fmt.Errorf("cards: consumer store is nil")
	}
	sub, err := c.bus.Subscribe(ctx, pubsub.SubjectAerialCoalescedCardPrefix+">", ConsumerDurableName, c.HandlePoke)
	if err != nil {
		return err
	}
	c.subMu.Lock()
	c.sub = sub
	c.subMu.Unlock()
	return nil
}

// Stop unsubscribes the consumer cleanly.
func (c *Consumer) Stop() error {
	c.subMu.Lock()
	sub := c.sub
	c.sub = nil
	c.subMu.Unlock()
	if sub == nil {
		return nil
	}
	return sub.Unsubscribe()
}

func (c *Consumer) lockCard(cardKey string) func() {
	h := fnv.New32a()
	_, _ = h.Write([]byte(cardKey))
	mu := &c.cardLocks[h.Sum32()%uint32(len(c.cardLocks))]
	mu.Lock()
	return mu.Unlock
}

func (c *Consumer) paceChannel(ctx context.Context, channelID string, msg pubsub.Message) error {
	if c.paceInterval <= 0 || channelID == "" {
		return nil
	}
	c.paceMu.Lock()
	p, ok := c.channelPace[channelID]
	if !ok {
		p = &channelPacer{}
		c.channelPace[channelID] = p
	}
	c.paceMu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()

	now := c.nowFn()
	if !p.last.IsZero() {
		wait := c.paceInterval - now.Sub(p.last)
		if wait > 0 {
			if ipErr := msg.InProgress(); ipErr != nil {
				slog.Debug("[Cards] InProgress heartbeat failed during pacing", "channel_id", channelID, "error", ipErr)
			}
			timer := time.NewTimer(wait)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	p.last = c.nowFn()
	return nil
}

// HandlePoke processes a single CardSyncPoke message from AERIAL_COALESCED.
func (c *Consumer) HandlePoke(ctx context.Context, msg pubsub.Message) error {
	var poke pubsub.CardSyncPoke
	if err := json.Unmarshal(msg.Data(), &poke); err != nil {
		slog.Warn("[Cards] Dropping malformed CardSyncPoke", "subject", msg.Subject(), "error", err)
		return msg.Ack()
	}
	poke.CardKey = strings.TrimSpace(poke.CardKey)
	if poke.CardKey == "" {
		slog.Warn("[Cards] Dropping CardSyncPoke with empty card_key", "subject", msg.Subject())
		return msg.Ack()
	}

	unlock := c.lockCard(poke.CardKey)
	defer unlock()

	card, err := c.resolveCardRecord(ctx, poke)
	if errors.Is(err, ErrCardNotFound) {
		return msg.Ack()
	}
	if err != nil {
		slog.Warn("[Cards] Transient error loading card record", "card_key", poke.CardKey, "error", err)
		return msg.NakWithDelay(pubsub.NakBackoff(msg.NumDelivered(), defaultNakMaxDelay))
	}

	components, channelID, targetSinkSeq, err := c.renderCard(ctx, card, poke)
	if errors.Is(err, ErrBuildNotFound) {
		slog.Warn("[Cards] Build not found in Vanadis; acking poke", "card_key", poke.CardKey, "build_id", card.BuildID)
		return msg.Ack()
	}
	if err != nil {
		slog.Warn("[Cards] Transient error rendering card", "card_key", poke.CardKey, "error", err)
		return msg.NakWithDelay(pubsub.NakBackoff(msg.NumDelivered(), defaultNakMaxDelay))
	}
	if channelID == "" || len(components) == 0 {
		slog.Warn("[Cards] Skipping card with empty channel or components", "card_key", poke.CardKey)
		return msg.Ack()
	}
	if c.sender == nil {
		slog.Warn("[Cards] Discord sender not configured; naking poke", "card_key", poke.CardKey)
		return msg.NakWithDelay(pubsub.NakBackoff(msg.NumDelivered(), defaultNakMaxDelay))
	}

	if err := c.paceChannel(ctx, channelID, msg); err != nil {
		return msg.NakWithDelay(pubsub.NakBackoff(msg.NumDelivered(), defaultNakMaxDelay))
	}
	if ipErr := msg.InProgress(); ipErr != nil {
		slog.Debug("[Cards] InProgress heartbeat failed before delivery", "card_key", poke.CardKey, "error", ipErr)
	}

	if err := c.deliverCard(ctx, card, channelID, targetSinkSeq, components); err != nil {
		return handleDiscordDeliveryError(msg, poke.CardKey, channelID, err)
	}
	return msg.Ack()
}

func (c *Consumer) resolveCardRecord(ctx context.Context, poke pubsub.CardSyncPoke) (*CardRecord, error) {
	card, err := c.store.GetCard(ctx, poke.CardKey)
	if errors.Is(err, ErrCardNotFound) {
		if strings.TrimSpace(poke.BuildID) == "" {
			return nil, ErrCardNotFound
		}
		if attachErr := c.store.AttachBuild(ctx, poke.CardKey, poke.Agent, poke.ChannelID, poke.BuildID, poke.LegacyMessageID); attachErr != nil {
			return nil, attachErr
		}
		return c.store.GetCard(ctx, poke.CardKey)
	}
	if err != nil {
		return nil, err
	}
	if card.BuildID == "" && strings.TrimSpace(poke.BuildID) != "" {
		if attachErr := c.store.AttachBuild(ctx, poke.CardKey, poke.Agent, poke.ChannelID, poke.BuildID, poke.LegacyMessageID); attachErr != nil {
			return nil, attachErr
		}
		return c.store.GetCard(ctx, poke.CardKey)
	}
	return card, nil
}

func (c *Consumer) renderCard(ctx context.Context, card *CardRecord, poke pubsub.CardSyncPoke) ([]discordgo.MessageComponent, string, int64, error) {
	if card.BuildID != "" {
		if c.fetcher == nil {
			return nil, "", 0, fmt.Errorf("cards: build fetcher is nil")
		}
		snap, err := c.fetcher.FetchBuild(ctx, card.BuildID)
		if err != nil {
			return nil, "", 0, err
		}
		channelID := strutil.FirstNonEmpty(card.ChannelID, poke.ChannelID, snap.Build.ThreadID)
		targetSinkSeq := max(card.SinkRequestedSeq, snap.Build.SinkRequestedSeq)
		return renderBuildComponents(snap, c.nowFn()), channelID, targetSinkSeq, nil
	}

	var state ChecklistState
	if len(card.ChecklistJSON) > 0 && string(card.ChecklistJSON) != "null" {
		if err := json.Unmarshal(card.ChecklistJSON, &state); err != nil {
			slog.Warn("[Cards] Invalid checklist_json; rendering empty checklist", "card_key", card.CardKey, "error", err)
		}
	}
	channelID := strutil.FirstNonEmpty(card.ChannelID, poke.ChannelID)
	return renderChecklistComponents(state, c.nowFn()), channelID, card.SinkRequestedSeq, nil
}

func (c *Consumer) sendAndRecord(ctx context.Context, cardKey, channelID string, targetSinkSeq int64, components []discordgo.MessageComponent) error {
	newMsgID, err := c.sender.SendComponentsV2(channelID, components)
	if err != nil {
		return err
	}
	if err := c.store.RecordDelivery(ctx, cardKey, newMsgID, targetSinkSeq); err != nil {
		if delErr := c.sender.DeleteMessage(channelID, newMsgID); delErr != nil && !delivery.IsMessageNotFoundError(delErr) {
			slog.Warn("[Cards] Best-effort delete of orphaned card failed", "card_key", cardKey, "message_id", newMsgID, "error", delErr)
		}
		return err
	}
	return nil
}

func (c *Consumer) deliverCard(ctx context.Context, card *CardRecord, channelID string, targetSinkSeq int64, components []discordgo.MessageComponent) error {
	// Re-post (sink) when a newer sink sequence is requested on an existing message.
	// Persist the new message_id before deleting the old message so a DB failure never orphans both.
	if card.MessageID != "" && targetSinkSeq > card.SinkAppliedSeq {
		if err := c.sendAndRecord(ctx, card.CardKey, channelID, targetSinkSeq, components); err != nil {
			return err
		}
		if delErr := c.sender.DeleteMessage(channelID, card.MessageID); delErr != nil && !delivery.IsMessageNotFoundError(delErr) {
			slog.Warn("[Cards] Best-effort delete of superseded card failed", "card_key", card.CardKey, "old_message_id", card.MessageID, "error", delErr)
		}
		return nil
	}

	if card.MessageID == "" {
		return c.sendAndRecord(ctx, card.CardKey, channelID, targetSinkSeq, components)
	}

	err := c.sender.EditComponentsV2(channelID, card.MessageID, components)
	if err == nil {
		return c.store.RecordDelivery(ctx, card.CardKey, card.MessageID, targetSinkSeq)
	}
	if delivery.IsMessageNotFoundError(err) {
		// Clear stale message_id and re-create once.
		if clearErr := c.store.RecordDelivery(ctx, card.CardKey, "", card.SinkAppliedSeq); clearErr != nil {
			slog.Warn("[Cards] Failed to clear stale message_id before recreate", "card_key", card.CardKey, "error", clearErr)
		}
		return c.sendAndRecord(ctx, card.CardKey, channelID, targetSinkSeq, components)
	}
	return err
}

func handleDiscordDeliveryError(msg pubsub.Message, cardKey, channelID string, err error) error {
	if delay, ok := discordRateLimitDelay(err); ok {
		slog.Warn("[Cards] Discord 429 rate limited; naking with Retry-After", "card_key", cardKey, "channel_id", channelID, "delay", delay)
		return msg.NakWithDelay(delay)
	}
	if isTerminalDiscordError(err) {
		slog.Warn("[Cards] Terminal Discord error; acking poke", "card_key", cardKey, "channel_id", channelID, "error", err)
		return msg.Ack()
	}
	slog.Warn("[Cards] Retryable Discord delivery error; naking", "card_key", cardKey, "channel_id", channelID, "error", err)
	return msg.NakWithDelay(pubsub.NakBackoff(msg.NumDelivered(), defaultNakMaxDelay))
}

func discordRateLimitDelay(err error) (time.Duration, bool) {
	restErr, ok := errors.AsType[*discordgo.RESTError](err)
	if !ok || restErr.Response == nil || restErr.Response.StatusCode != http.StatusTooManyRequests {
		return 0, false
	}
	if ra := strings.TrimSpace(restErr.Response.Header.Get("Retry-After")); ra != "" {
		if secs, parseErr := strconv.ParseFloat(ra, 64); parseErr == nil && secs > 0 {
			return time.Duration(secs * float64(time.Second)), true
		}
	}
	if len(restErr.ResponseBody) > 0 {
		var body struct {
			RetryAfter float64 `json:"retry_after"`
		}
		if json.Unmarshal(restErr.ResponseBody, &body) == nil && body.RetryAfter > 0 {
			return time.Duration(body.RetryAfter * float64(time.Second)), true
		}
	}
	return defaultRateLimitDelay, true
}

func isTerminalDiscordError(err error) bool {
	restErr, ok := errors.AsType[*discordgo.RESTError](err)
	if !ok || restErr.Response == nil {
		return false
	}
	code := restErr.Response.StatusCode
	return code == http.StatusBadRequest || code == http.StatusForbidden || code == http.StatusNotFound
}

func renderChecklistComponents(state ChecklistState, now time.Time) []discordgo.MessageComponent {
	color := state.AccentColor
	if color == 0 {
		if state.Finalized {
			color = progresscard.ColorDone
		} else {
			color = progresscard.ColorActive
		}
	}
	header := strings.TrimSpace(state.Header)
	if header == "" {
		title := strings.TrimSpace(state.Title)
		if title == "" {
			title = "Progress"
		}
		header = "### " + title
	}
	return progresscard.Render(progresscard.Card{
		ContainerID: checklistContainerID,
		AccentColor: color,
		Header:      header,
		Banner:      state.Banner,
		Summary:     state.Summary,
		Steps:       state.Steps,
		StartedAt:   state.StartedAt,
		CompletedAt: state.CompletedAt,
		Now:         now,
		Finalized:   state.Finalized,
	})
}

func renderBuildComponents(snap *BuildSnapshot, now time.Time) []discordgo.MessageComponent {
	b := snap.Build
	status := strings.ToLower(strings.TrimSpace(b.Status))
	color := progresscard.ColorActive
	finalized := false
	switch status {
	case "completed", "deployed", "merged":
		color = progresscard.ColorDone
		finalized = true
	case "failed", "crashed", "timeout":
		color = progresscard.ColorError
		finalized = true
	case "cancelled":
		color = progresscard.ColorWarning
		finalized = true
	}

	steps := make([]progresscard.Step, 0, len(b.PrepSteps)+len(snap.Chunks))
	steps = append(steps, b.PrepSteps...)
	for _, ch := range snap.Chunks {
		step := progresscard.Step{
			Stage:       chunkStage(ch.Status),
			Tag:         ch.ID,
			Label:       strutil.FirstNonEmpty(strings.TrimSpace(ch.Title), ch.ID),
			StartedAt:   ch.StartedAt,
			CompletedAt: ch.CompletedAt,
		}
		if active := strings.TrimSpace(ch.ActiveStep); active != "" && step.Stage == progresscard.StageInProgress {
			step.SubLines = []string{active}
		}
		steps = append(steps, step)
	}

	title := strutil.FirstNonEmpty(strings.TrimSpace(b.Title), strings.TrimSpace(b.Objective), b.ID)
	return progresscard.Render(progresscard.Card{
		ContainerID: buildContainerID,
		AccentColor: color,
		Header:      "### " + title,
		Steps:       steps,
		StartedAt:   b.CreatedAt,
		CompletedAt: b.UpdatedAt,
		Now:         now,
		Finalized:   finalized,
	})
}

func chunkStage(status string) progresscard.Stage {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "merged", "synced", "deployed", "completed", "success", "cancelled", "closed":
		return progresscard.StageDone
	case "failed", "deploy_failed", "error", "crashed", "timeout":
		return progresscard.StageFailed
	case "", "pending":
		return progresscard.StagePending
	default:
		return progresscard.StageInProgress
	}
}
