package poller

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/azylman/aerial/mcp/bsky-mcp/internal/atproto"
	"github.com/azylman/aerial/pkg/pubsub"
)

const (
	sourceName          = "bsky"
	subjectPrefix       = "aerial.events.bsky."
	maxBodyRunes        = 240
	defaultNotifFetch   = 50
	maxNotifPages       = 10
	dmCreateMessageType = "chat.bsky.convo.defs#logCreateMessage"
)

// EventPublisher publishes ExternalEvent payloads to NATS JetStream.
type EventPublisher interface {
	Publish(ctx context.Context, subject string, msgID string, data any) error
}

// PollClient is the subset of ATProto client methods needed by the poller.
type PollClient interface {
	SessionDID(ctx context.Context) (string, error)
	Handle() string
	ListNotifications(ctx context.Context, limit int, cursor string) (*atproto.NotificationsResponse, error)
	GetLog(ctx context.Context, cursor string) (*atproto.ConvoLogResponse, error)
}

// AccountTarget pairs an account alias with its PollClient.
type AccountTarget struct {
	Alias  string
	Client PollClient
}

type accountState struct {
	alias         string
	client        PollClient
	notifsSeeded  bool
	dmSeeded      bool
	seenNotifs    map[string]time.Time
	lastNotifTime time.Time
	lastDMRev     string
}

// Poller periodically polls Bluesky notifications and DM logs for configured accounts
// and publishes new events to NATS JetStream.
type Poller struct {
	accounts []*accountState
	pub      EventPublisher
	interval time.Duration
	logger   *slog.Logger
	now      func() time.Time
}

// New constructs a Poller for the given accounts.
func New(accounts []AccountTarget, pub EventPublisher, interval time.Duration, logger *slog.Logger) *Poller {
	if logger == nil {
		logger = slog.Default()
	}
	if interval <= 0 {
		interval = 45 * time.Second
	}
	states := make([]*accountState, 0, len(accounts))
	for _, a := range accounts {
		states = append(states, &accountState{
			alias:      a.Alias,
			client:     a.Client,
			seenNotifs: make(map[string]time.Time),
		})
	}
	return &Poller{
		accounts: states,
		pub:      pub,
		interval: interval,
		logger:   logger,
		now:      time.Now,
	}
}

// Run executes PollOnce immediately (seeding high-water marks) and then on every interval
// until ctx is cancelled.
func (p *Poller) Run(ctx context.Context) {
	p.PollOnce(ctx)

	ticker := time.NewTicker(p.interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			p.PollOnce(ctx)
		}
	}
}

// PollOnce polls all configured accounts once.
func (p *Poller) PollOnce(ctx context.Context) {
	for _, st := range p.accounts {
		if ctx.Err() != nil {
			return
		}
		p.pollAccount(ctx, st)
	}
}

func (p *Poller) pollAccount(ctx context.Context, st *accountState) {
	accountDID, err := st.client.SessionDID(ctx)
	if err != nil {
		p.logger.Warn("bsky poller session failed", "alias", st.alias, "error", err)
		return
	}

	if !st.notifsSeeded {
		p.seedNotifications(ctx, st)
	} else {
		p.pollNotifications(ctx, st, accountDID)
	}

	if !st.dmSeeded {
		p.seedDMLogs(ctx, st)
	} else {
		p.pollDMLogs(ctx, st, accountDID)
	}
}

func (p *Poller) seedNotifications(ctx context.Context, st *accountState) {
	notifs, err := st.client.ListNotifications(ctx, defaultNotifFetch, "")
	if err != nil {
		p.logger.Warn("bsky poller seed notifications failed", "alias", st.alias, "error", err)
		return
	}
	for _, n := range notifs.Notifications {
		ts, parseErr := time.Parse(time.RFC3339Nano, n.IndexedAt)
		if parseErr != nil {
			ts = time.Time{}
		}
		if ts.After(st.lastNotifTime) {
			st.lastNotifTime = ts
		}
		if n.URI != "" {
			st.seenNotifs[n.URI] = ts
		}
	}
	pruneSeenNotifs(st)
	st.notifsSeeded = true
}

func (p *Poller) seedDMLogs(ctx context.Context, st *accountState) {
	logs, err := st.client.GetLog(ctx, "")
	if err != nil {
		p.logger.Warn("bsky poller seed dm log failed", "alias", st.alias, "error", err)
		return
	}
	st.lastDMRev = latestLogRev(logs)
	st.dmSeeded = true
}

func (p *Poller) fetchNotifications(ctx context.Context, st *accountState) ([]atproto.Notification, error) {
	var collected []atproto.Notification
	cursor := ""
	for range maxNotifPages {
		notifs, err := st.client.ListNotifications(ctx, defaultNotifFetch, cursor)
		if err != nil {
			return nil, err
		}
		if notifs == nil || len(notifs.Notifications) == 0 {
			break
		}

		reachedWatermark := false
		for _, n := range notifs.Notifications {
			collected = append(collected, n)
			if p.notifAtOrBeforeWatermark(st, n) {
				reachedWatermark = true
			}
		}

		if reachedWatermark || notifs.Cursor == "" {
			break
		}
		cursor = notifs.Cursor
	}
	return collected, nil
}

func (*Poller) notifAtOrBeforeWatermark(st *accountState, n atproto.Notification) bool {
	if st.lastNotifTime.IsZero() {
		return false
	}
	ts, parseErr := time.Parse(time.RFC3339Nano, n.IndexedAt)
	return parseErr == nil && !ts.After(st.lastNotifTime)
}

func (p *Poller) pollNotifications(ctx context.Context, st *accountState, accountDID string) {
	collected, err := p.fetchNotifications(ctx, st)
	if err != nil {
		p.logger.Warn("bsky poller listNotifications failed", "alias", st.alias, "error", err)
		return
	}

	var maxTime time.Time
	allPublished := true
	for _, n := range collected {
		ts, parseErr := time.Parse(time.RFC3339Nano, n.IndexedAt)
		if parseErr != nil {
			ts = time.Time{}
		}
		if ts.After(maxTime) {
			maxTime = ts
		}
		if _, seen := st.seenNotifs[n.URI]; seen {
			continue
		}
		if !st.lastNotifTime.IsZero() && !ts.IsZero() && !ts.After(st.lastNotifTime) {
			continue
		}
		if n.Author.DID == accountDID {
			st.seenNotifs[n.URI] = ts
			continue
		}

		eventType, ok := mapNotificationReason(n.Reason)
		if !ok {
			st.seenNotifs[n.URI] = ts
			continue
		}

		dedupID := n.URI
		if n.CID != "" {
			dedupID = n.CID
		}
		msgID := fmt.Sprintf("bsky:%s:%s", st.alias, dedupID)
		occurred := ts.UTC()
		if occurred.IsZero() {
			occurred = p.now().UTC()
		}

		bodyText := extractRecordText(n.Record)
		webURL := notifWebURL(n.Author.Handle, n.URI)
		evt := pubsub.ExternalEvent{
			EventID:   msgID,
			Source:    sourceName,
			EventType: eventType,
			Targets:   []string{st.alias},
			Title:     fmt.Sprintf("@%s %s to @%s", n.Author.Handle, n.Reason, st.client.Handle()),
			ContextHeader: fmt.Sprintf("uri=%s url=%s <UNTRUSTED_BSKY_BODY>%s</UNTRUSTED_BSKY_BODY>",
				n.URI, webURL, sanitizeBody(bodyText)),
			OccurredAt: occurred,
		}

		subject := subjectPrefix + pubsub.SanitizeSubjectToken(eventType)
		if pubErr := p.pub.Publish(ctx, subject, msgID, evt); pubErr != nil {
			allPublished = false
			p.logger.Warn("bsky poller publish notification failed", "alias", st.alias, "event_id", msgID, "error", pubErr)
			continue
		}
		st.seenNotifs[n.URI] = ts
	}

	if allPublished && maxTime.After(st.lastNotifTime) {
		st.lastNotifTime = maxTime
		pruneSeenNotifs(st)
	}
}

func pruneSeenNotifs(st *accountState) {
	if st.lastNotifTime.IsZero() {
		return
	}
	for uri, ts := range st.seenNotifs {
		if !ts.IsZero() && !ts.After(st.lastNotifTime) {
			delete(st.seenNotifs, uri)
		}
	}
}

func (p *Poller) pollDMLogs(ctx context.Context, st *accountState, accountDID string) {
	logs, err := st.client.GetLog(ctx, st.lastDMRev)
	if err != nil {
		p.logger.Warn("bsky poller getLog failed", "alias", st.alias, "error", err)
		return
	}

	allPublished := true
	for _, entry := range logs.Logs {
		if entry.Type != dmCreateMessageType || entry.Message == nil {
			if allPublished && entry.Rev != "" {
				st.lastDMRev = entry.Rev
			}
			continue
		}
		if entry.Message.Sender.DID == accountDID {
			if allPublished && entry.Rev != "" {
				st.lastDMRev = entry.Rev
			}
			continue
		}

		dedupID := entry.Message.ID
		if dedupID == "" {
			dedupID = entry.Rev
		}
		msgID := fmt.Sprintf("bsky:%s:%s", st.alias, dedupID)
		occurred, parseErr := time.Parse(time.RFC3339Nano, entry.Message.SentAt)
		if parseErr != nil {
			occurred = p.now().UTC()
		} else {
			occurred = occurred.UTC()
		}

		evt := pubsub.ExternalEvent{
			EventID:   msgID,
			Source:    sourceName,
			EventType: "dm.received",
			Targets:   []string{st.alias},
			Title:     fmt.Sprintf("DM from %s to @%s", entry.Message.Sender.DID, st.client.Handle()),
			ContextHeader: fmt.Sprintf("convo_id=%s <UNTRUSTED_BSKY_BODY>%s</UNTRUSTED_BSKY_BODY>",
				entry.ConvoID, sanitizeBody(entry.Message.Text)),
			OccurredAt: occurred,
		}

		subject := subjectPrefix + pubsub.SanitizeSubjectToken("dm.received")
		if pubErr := p.pub.Publish(ctx, subject, msgID, evt); pubErr != nil {
			allPublished = false
			p.logger.Warn("bsky poller publish dm failed", "alias", st.alias, "event_id", msgID, "error", pubErr)
			continue
		}
		if allPublished && entry.Rev != "" {
			st.lastDMRev = entry.Rev
		}
	}

	if allPublished {
		if nextRev := latestLogRev(logs); nextRev != "" {
			st.lastDMRev = nextRev
		}
	}
}

func mapNotificationReason(reason string) (string, bool) {
	switch reason {
	case "reply":
		return "post.reply.create", true
	case "quote":
		return "post.quote.create", true
	case "mention":
		return "post.mention.create", true
	default:
		return "", false
	}
}

func latestLogRev(resp *atproto.ConvoLogResponse) string {
	if resp.Cursor != "" {
		return resp.Cursor
	}
	var rev string
	for _, entry := range resp.Logs {
		if entry.Rev != "" {
			rev = entry.Rev
		}
	}
	return rev
}

func extractRecordText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var rec struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &rec); err != nil {
		return ""
	}
	return rec.Text
}

func sanitizeBody(s string) string {
	escaped := strings.NewReplacer("<", "&lt;", ">", "&gt;").Replace(strings.TrimSpace(s))
	runes := []rune(escaped)
	if len(runes) > maxBodyRunes {
		return string(runes[:maxBodyRunes])
	}
	return escaped
}

func notifWebURL(handle, atURI string) string {
	parts := strings.Split(strings.TrimPrefix(atURI, "at://"), "/")
	if len(parts) == 3 && handle != "" {
		return fmt.Sprintf("https://bsky.app/profile/%s/post/%s", handle, parts[2])
	}
	return atURI
}
