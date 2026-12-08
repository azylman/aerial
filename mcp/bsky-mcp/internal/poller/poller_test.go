package poller_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/mcp/bsky-mcp/internal/atproto"
	"github.com/azylman/aerial/mcp/bsky-mcp/internal/poller"
	"github.com/azylman/aerial/pkg/pubsub"
)

type publishedMsg struct {
	subject string
	msgID   string
	event   pubsub.ExternalEvent
}

type fakePublisher struct {
	mu          sync.Mutex
	msgs        []publishedMsg
	attempts    []string
	err         error
	failMsgOnce string
}

func (f *fakePublisher) Publish(_ context.Context, subject, msgID string, data any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.attempts = append(f.attempts, msgID)
	if f.err != nil {
		return f.err
	}
	if f.failMsgOnce != "" && msgID == f.failMsgOnce {
		f.failMsgOnce = ""
		return errors.New("transient publish failure")
	}
	evt, _ := data.(pubsub.ExternalEvent)
	f.msgs = append(f.msgs, publishedMsg{subject: subject, msgID: msgID, event: evt})
	return nil
}

func (f *fakePublisher) attemptCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.attempts)
}

func (f *fakePublisher) snapshot() []publishedMsg {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]publishedMsg, len(f.msgs))
	copy(out, f.msgs)
	return out
}

type fakePollClient struct {
	mu           sync.Mutex
	did          string
	handle       string
	sessionCalls int
	lastCursor   string
	sessionErr   error
	notifErr     error
	logErr       error
	notifs       *atproto.NotificationsResponse
	notifPages   map[string]*atproto.NotificationsResponse
	notifCursors []string
	logs         *atproto.ConvoLogResponse
}

func (f *fakePollClient) SessionDID(_ context.Context) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sessionCalls++
	return f.did, f.sessionErr
}

func (f *fakePollClient) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sessionCalls
}

func (f *fakePollClient) Handle() string { return f.handle }

func (f *fakePollClient) ListNotifications(_ context.Context, _ int, cursor string) (*atproto.NotificationsResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.notifCursors = append(f.notifCursors, cursor)
	if f.notifErr != nil {
		return nil, f.notifErr
	}
	if f.notifPages != nil {
		if page, ok := f.notifPages[cursor]; ok {
			return page, nil
		}
		return &atproto.NotificationsResponse{}, nil
	}
	return f.notifs, nil
}

func (f *fakePollClient) GetLog(_ context.Context, cursor string) (*atproto.ConvoLogResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastCursor = cursor
	if f.logErr != nil {
		return nil, f.logErr
	}
	if f.logs == nil {
		return &atproto.ConvoLogResponse{}, nil
	}
	if cursor == "" {
		return f.logs, nil
	}
	var filtered []atproto.ConvoLogEntry
	for _, entry := range f.logs.Logs {
		if entry.Rev != cursor {
			filtered = append(filtered, entry)
		}
	}
	return &atproto.ConvoLogResponse{Cursor: f.logs.Cursor, Logs: filtered}, nil
}

func TestPoller_ColdStartSeedsWithoutEmittingThenPublishesNew(t *testing.T) {
	t.Parallel()

	t0 := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Minute)

	fc := &fakePollClient{
		did:    "did:plc:self",
		handle: "bot.example.com",
		notifs: &atproto.NotificationsResponse{
			Notifications: []atproto.Notification{{
				URI:       "at://did:plc:old/app.bsky.feed.post/old1",
				CID:       "cid-old",
				Author:    atproto.ActorBasic{DID: "did:plc:old", Handle: "old.example.com"},
				Reason:    "mention",
				Record:    json.RawMessage(`{"text":"historical"}`),
				IndexedAt: t0.Format(time.RFC3339),
			}},
		},
		logs: &atproto.ConvoLogResponse{
			Logs: []atproto.ConvoLogEntry{{Rev: "rev-0"}},
		},
	}
	pub := &fakePublisher{}

	p := poller.New([]poller.AccountTarget{{Alias: "aerial", Client: fc}}, pub, time.Second, nil)

	// Tick 1: cold-start seed — zero events emitted.
	p.PollOnce(t.Context())
	assert.Empty(t, pub.snapshot())

	// Tick 2: add reply, quote, mention, like (ignored), self-reply (ignored), and DM (plus self-DM ignored).
	longBody := "<script>" + strings.Repeat("a", 300) + "</script>"
	fc.notifs = &atproto.NotificationsResponse{
		Notifications: []atproto.Notification{
			{
				URI:       "at://did:plc:old/app.bsky.feed.post/old1",
				CID:       "cid-old",
				Author:    atproto.ActorBasic{DID: "did:plc:old", Handle: "old.example.com"},
				Reason:    "mention",
				IndexedAt: t0.Format(time.RFC3339),
			},
			{
				URI:       "at://did:plc:other/app.bsky.feed.post/r1",
				CID:       "cid-r1",
				Author:    atproto.ActorBasic{DID: "did:plc:other", Handle: "alice.example.com"},
				Reason:    "reply",
				Record:    json.RawMessage(`{"text":"` + longBody + `"}`),
				IndexedAt: t1.Format(time.RFC3339),
			},
			{
				URI:       "at://did:plc:other/app.bsky.feed.post/q1",
				CID:       "cid-q1",
				Author:    atproto.ActorBasic{DID: "did:plc:other", Handle: "alice.example.com"},
				Reason:    "quote",
				Record:    json.RawMessage(`{"text":"nice"}`),
				IndexedAt: t1.Format(time.RFC3339),
			},
			{
				URI:       "at://did:plc:other/app.bsky.feed.post/m1",
				CID:       "cid-m1",
				Author:    atproto.ActorBasic{DID: "did:plc:other", Handle: "alice.example.com"},
				Reason:    "mention",
				Record:    json.RawMessage(`{"text":"hey"}`),
				IndexedAt: t1.Format(time.RFC3339),
			},
			{
				URI:       "at://did:plc:other/app.bsky.feed.post/l1",
				CID:       "cid-l1",
				Author:    atproto.ActorBasic{DID: "did:plc:other", Handle: "alice.example.com"},
				Reason:    "like",
				IndexedAt: t1.Format(time.RFC3339),
			},
			{
				URI:       "at://did:plc:self/app.bsky.feed.post/s1",
				CID:       "cid-s1",
				Author:    atproto.ActorBasic{DID: "did:plc:self", Handle: "bot.example.com"},
				Reason:    "reply",
				IndexedAt: t1.Format(time.RFC3339),
			},
		},
	}

	dmMsg := &atproto.ConvoLogMessage{
		ID:     "dm-1",
		Rev:    "rev-1",
		Text:   "hello <world>",
		SentAt: t1.Format(time.RFC3339),
	}
	dmMsg.Sender.DID = "did:plc:other"

	selfDM := &atproto.ConvoLogMessage{
		ID:     "dm-self",
		Rev:    "rev-2",
		Text:   "my own msg",
		SentAt: t1.Format(time.RFC3339),
	}
	selfDM.Sender.DID = "did:plc:self"

	fc.logs = &atproto.ConvoLogResponse{
		Cursor: "rev-2",
		Logs: []atproto.ConvoLogEntry{
			{Type: "chat.bsky.convo.defs#logCreateMessage", Rev: "rev-1", ConvoID: "convo-1", Message: dmMsg},
			{Type: "chat.bsky.convo.defs#logCreateMessage", Rev: "rev-2", ConvoID: "convo-1", Message: selfDM},
			{Type: "chat.bsky.convo.defs#logReadMessage", Rev: "rev-3", ConvoID: "convo-1"},
		},
	}

	p.PollOnce(t.Context())
	got := pub.snapshot()
	require.Len(t, got, 4)

	assert.Equal(t, "aerial.events.bsky.post_reply_create", got[0].subject)
	assert.Equal(t, "bsky:aerial:cid-r1", got[0].msgID)
	assert.Equal(t, "bsky", got[0].event.Source)
	assert.Equal(t, []string{"aerial"}, got[0].event.Targets)
	assert.Contains(t, got[0].event.ContextHeader, "&lt;script&gt;")
	assert.NotContains(t, got[0].event.ContextHeader, "<script>")
	const bodyOpen = "<UNTRUSTED_BSKY_BODY>"
	const bodyClose = "</UNTRUSTED_BSKY_BODY>"
	startIdx := strings.Index(got[0].event.ContextHeader, bodyOpen)
	endIdx := strings.Index(got[0].event.ContextHeader, bodyClose)
	require.NotEqual(t, -1, startIdx)
	require.NotEqual(t, -1, endIdx)
	extractedBody := got[0].event.ContextHeader[startIdx+len(bodyOpen) : endIdx]
	assert.Equal(t, 240, utf8.RuneCountInString(extractedBody))

	assert.Equal(t, "aerial.events.bsky.post_quote_create", got[1].subject)
	assert.Equal(t, "aerial.events.bsky.post_mention_create", got[2].subject)
	assert.Equal(t, "aerial.events.bsky.dm_received", got[3].subject)
	assert.Equal(t, "bsky:aerial:dm-1", got[3].msgID)
	assert.Contains(t, got[3].event.ContextHeader, "convo_id=convo-1")
	assert.Contains(t, got[3].event.ContextHeader, "&lt;world&gt;")
}

func TestPoller_RunAndRetryOnPublishFailure(t *testing.T) {
	t.Parallel()

	fc := &fakePollClient{
		did:        "did:plc:self",
		handle:     "bot.example.com",
		sessionErr: errors.New("auth down"),
	}
	pub := &fakePublisher{err: errors.New("nats down")}

	p := poller.New([]poller.AccountTarget{{Alias: "aerial", Client: fc}}, pub, 5*time.Millisecond, nil)

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		p.Run(ctx)
		close(done)
	}()

	// Wait for at least two poll ticks before cancelling Run.
	require.Eventually(t, func() bool {
		return fc.calls() >= 2
	}, time.Second, time.Millisecond)

	cancel()
	<-done

	// Seed succeeds for notifications even if DM log fails during seed; DM seeding retries silently.
	fc.sessionErr = nil
	fc.notifErr = nil
	fc.logErr = errors.New("dm down")
	fc.notifs = &atproto.NotificationsResponse{}
	p.PollOnce(t.Context())

	// Subsequent poll with transient notification error does not crash or emit.
	fc.notifErr = errors.New("notif down")
	p.PollOnce(t.Context())
	assert.Zero(t, pub.attemptCount())

	// When DM log recovers, its first successful response seeds the baseline silently without emitting historical DMs.
	fc.logErr = nil
	histDM := &atproto.ConvoLogMessage{ID: "dm-hist", Text: "old"}
	histDM.Sender.DID = "did:plc:other"
	fc.logs = &atproto.ConvoLogResponse{
		Cursor: "r0",
		Logs: []atproto.ConvoLogEntry{{
			Type:    "chat.bsky.convo.defs#logCreateMessage",
			Rev:     "r0",
			ConvoID: "c0",
			Message: histDM,
		}},
	}
	p.PollOnce(t.Context())
	assert.Zero(t, pub.attemptCount())

	// Publish failure attempts both notification and new DM without advancing watermarks.
	t0 := time.Date(2026, 12, 8, 11, 0, 0, 0, time.UTC)
	fc.notifErr = nil
	fc.notifs = &atproto.NotificationsResponse{
		Notifications: []atproto.Notification{{
			URI:       "at://did:plc:other/app.bsky.feed.post/p9",
			Author:    atproto.ActorBasic{DID: "did:plc:other", Handle: "a.example.com"},
			Reason:    "mention",
			Record:    json.RawMessage(`{bad`),
			IndexedAt: t0.Format(time.RFC3339),
		}},
	}
	dm := &atproto.ConvoLogMessage{Text: "hi"}
	dm.Sender.DID = "did:plc:other"
	fc.logs = &atproto.ConvoLogResponse{
		Logs: []atproto.ConvoLogEntry{{
			Type:    "chat.bsky.convo.defs#logCreateMessage",
			Rev:     "r9",
			ConvoID: "c9",
			Message: dm,
		}},
	}
	p.PollOnce(t.Context())
	assert.Equal(t, 2, pub.attemptCount())
	assert.Empty(t, pub.snapshot())

	// Once publisher recovers, both failed events are retried and published on the next tick.
	pub.err = nil
	p.PollOnce(t.Context())
	assert.Equal(t, "r0", fc.lastCursor)
	got := pub.snapshot()
	require.Len(t, got, 2)
	assert.Equal(t, "aerial.events.bsky.post_mention_create", got[0].subject)
	assert.Equal(t, "aerial.events.bsky.dm_received", got[1].subject)

	// Next poll passes the advanced DM cursor and emits no duplicates.
	p.PollOnce(t.Context())
	assert.Equal(t, "r9", fc.lastCursor)
	assert.Len(t, pub.snapshot(), 2)
}

func TestPoller_NotificationPaginationFollowsCursorUntilWatermark(t *testing.T) {
	t.Parallel()

	t0 := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Minute)
	t2 := t0.Add(2 * time.Minute)

	fc := &fakePollClient{
		did:    "did:plc:self",
		handle: "bot.example.com",
		notifs: &atproto.NotificationsResponse{
			Notifications: []atproto.Notification{{
				URI:       "at://did:plc:other/app.bsky.feed.post/old",
				CID:       "cid-old",
				Author:    atproto.ActorBasic{DID: "did:plc:other", Handle: "a.example.com"},
				Reason:    "mention",
				IndexedAt: t0.Format(time.RFC3339),
			}},
		},
		logs: &atproto.ConvoLogResponse{Cursor: "rev-0"},
	}
	pub := &fakePublisher{}
	p := poller.New([]poller.AccountTarget{{Alias: "aerial", Client: fc}}, pub, time.Second, nil)

	// Cold-start seed.
	p.PollOnce(t.Context())
	assert.Empty(t, pub.snapshot())

	// Paginated poll: page 1 succeeds, page 2 fails once; pagination must stop before p3 and retry page 2 on next poll.
	pub.failMsgOnce = "bsky:aerial:cid-n1"
	fc.notifCursors = nil
	fc.notifPages = map[string]*atproto.NotificationsResponse{
		"": {
			Cursor: "p2",
			Notifications: []atproto.Notification{{
				URI:       "at://did:plc:other/app.bsky.feed.post/n2",
				CID:       "cid-n2",
				Author:    atproto.ActorBasic{DID: "did:plc:other", Handle: "a.example.com"},
				Reason:    "mention",
				Record:    json.RawMessage(`{"text":"page1"}`),
				IndexedAt: t2.Format(time.RFC3339),
			}},
		},
		"p2": {
			Cursor: "p3",
			Notifications: []atproto.Notification{
				{
					URI:       "at://did:plc:other/app.bsky.feed.post/n1",
					CID:       "cid-n1",
					Author:    atproto.ActorBasic{DID: "did:plc:other", Handle: "a.example.com"},
					Reason:    "reply",
					Record:    json.RawMessage(`{"text":"page2"}`),
					IndexedAt: t1.Format(time.RFC3339),
				},
				{
					URI:       "at://did:plc:other/app.bsky.feed.post/old",
					CID:       "cid-old",
					Author:    atproto.ActorBasic{DID: "did:plc:other", Handle: "a.example.com"},
					Reason:    "mention",
					IndexedAt: t0.Format(time.RFC3339),
				},
			},
		},
		"p3": {
			Notifications: []atproto.Notification{{
				URI:       "at://did:plc:other/app.bsky.feed.post/ancient",
				CID:       "cid-ancient",
				Author:    atproto.ActorBasic{DID: "did:plc:other", Handle: "a.example.com"},
				Reason:    "mention",
				IndexedAt: t0.Add(-time.Hour).Format(time.RFC3339),
			}},
		},
	}

	p.PollOnce(t.Context())
	assert.Equal(t, []string{"", "p2"}, fc.notifCursors)
	got := pub.snapshot()
	require.Len(t, got, 1)
	assert.Equal(t, "bsky:aerial:cid-n2", got[0].msgID)

	// Next poll: page 1 item is already seen, but pagination still continues to page 2 and publishes cid-n1 without duplicating cid-n2.
	fc.notifCursors = nil
	p.PollOnce(t.Context())
	assert.Equal(t, []string{"", "p2"}, fc.notifCursors)
	got = pub.snapshot()
	require.Len(t, got, 2)
	assert.Equal(t, "bsky:aerial:cid-n2", got[0].msgID)
	assert.Equal(t, "bsky:aerial:cid-n1", got[1].msgID)
}

func TestPoller_CancelledContextAndSeedFailure(t *testing.T) {
	t.Parallel()

	t0 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	fc := &fakePollClient{
		did:      "did:plc:self",
		handle:   "bot.example.com",
		notifErr: errors.New("seed failed"),
	}
	pub := &fakePublisher{}
	p := poller.New([]poller.AccountTarget{{Alias: "aerial", Client: fc}}, pub, 0, nil)

	// Cancelled context returns immediately without calling client.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	p.PollOnce(ctx)
	assert.Zero(t, fc.calls())
	assert.Empty(t, pub.snapshot())

	// Seed failure leaves account unseeded.
	p.PollOnce(t.Context())
	assert.Equal(t, 1, fc.calls())
	assert.Empty(t, pub.snapshot())

	// First successful response contains a historical notification; it is seeded, not emitted.
	fc.notifErr = nil
	fc.notifs = &atproto.NotificationsResponse{
		Notifications: []atproto.Notification{{
			URI:       "at://did:plc:other/app.bsky.feed.post/hist",
			Author:    atproto.ActorBasic{DID: "did:plc:other", Handle: "a.example.com"},
			Reason:    "mention",
			IndexedAt: t0.Format(time.RFC3339),
		}},
	}
	p.PollOnce(t.Context())
	assert.Empty(t, pub.snapshot())

	// Next tick adds a newer notification; only the new one is published.
	fc.notifs = &atproto.NotificationsResponse{
		Notifications: []atproto.Notification{
			fc.notifs.Notifications[0],
			{
				URI:       "urn:custom",
				Author:    atproto.ActorBasic{DID: "did:plc:other", Handle: "a.example.com"},
				Reason:    "mention",
				IndexedAt: t0.Add(time.Minute).Format(time.RFC3339),
			},
		},
	}
	p.PollOnce(t.Context())
	require.Len(t, pub.snapshot(), 1)
	assert.Contains(t, pub.snapshot()[0].event.ContextHeader, "url=urn:custom")
}
