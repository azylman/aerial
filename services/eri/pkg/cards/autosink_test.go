package cards

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/pubsubtest"
)

func TestShouldSinkCardMessages(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	recent := now.Add(-2 * time.Minute)
	old := now.Add(-15 * time.Minute)
	almostOld := now.Add(-15*time.Minute + time.Second)

	reg := func(id string, ts time.Time) *discordgo.Message {
		return &discordgo.Message{ID: id, Timestamp: ts}
	}
	cv2 := func(id string, ts time.Time) *discordgo.Message {
		return &discordgo.Message{ID: id, Timestamp: ts, Flags: discordgo.MessageFlagsIsComponentsV2}
	}

	tests := []struct {
		name string
		msgs []*discordgo.Message
		want bool
	}{
		{name: "empty", msgs: nil, want: false},
		{name: "three recent regular messages", msgs: []*discordgo.Message{reg("1", recent), reg("2", recent), reg("3", recent)}, want: false},
		{name: "four recent regular messages", msgs: []*discordgo.Message{reg("1", recent), reg("2", recent), reg("3", recent), reg("4", recent)}, want: true},
		{name: "one regular message at 15m idle threshold", msgs: []*discordgo.Message{reg("1", old)}, want: true},
		{name: "one regular message just under 15m", msgs: []*discordgo.Message{reg("1", almostOld)}, want: false},
		{name: "old message followed by recent message stays false", msgs: []*discordgo.Message{reg("1", old), reg("2", recent)}, want: false},
		{name: "ignores nil, self, and components v2 cards", msgs: []*discordgo.Message{nil, reg("card-1", old), cv2("c1", old), cv2("c2", old), cv2("c3", old), cv2("c4", old), reg("1", recent), reg("2", recent), reg("3", recent)}, want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := shouldSinkCardMessages(tc.msgs, "card-1", now)
			assert.Equal(t, tc.want, got, "shouldSinkCardMessages()")
		})
	}
}

func TestConsumer_AutoSinkDelivery(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	recent := now.Add(-2 * time.Minute)
	old := now.Add(-16 * time.Minute)

	reg := func(id string, ts time.Time) *discordgo.Message {
		return &discordgo.Message{ID: id, Timestamp: ts}
	}

	tests := []struct {
		name             string
		finalized        bool
		requestSink      bool
		messages         []*discordgo.Message
		messagesErr      error
		wantDeletes      int
		wantSends        int
		wantEdits        int
		wantMessageCalls int
	}{
		{
			name:             "4 regular messages auto-sinks",
			messages:         []*discordgo.Message{reg("m1", recent), reg("m2", recent), reg("m3", recent), reg("m4", recent)},
			wantDeletes:      1,
			wantSends:        1,
			wantEdits:        1,
			wantMessageCalls: 1,
		},
		{
			name:             "3 recent regular messages edits in place",
			messages:         []*discordgo.Message{reg("m1", recent), reg("m2", recent), reg("m3", recent)},
			wantEdits:        1,
			wantMessageCalls: 1,
		},
		{
			name:             "1 regular message >= 15m old auto-sinks",
			messages:         []*discordgo.Message{reg("m1", old)},
			wantDeletes:      1,
			wantSends:        1,
			wantEdits:        1,
			wantMessageCalls: 1,
		},
		{
			name:      "finalized card never auto-sinks",
			finalized: true,
			messages:  []*discordgo.Message{reg("m1", recent), reg("m2", recent), reg("m3", recent), reg("m4", recent), reg("m5", recent)},
			wantEdits: 1,
		},
		{
			name:             "ChannelMessages error fails open with edit",
			messagesErr:      errors.New("discord 500"),
			wantEdits:        1,
			wantMessageCalls: 1,
		},
		{
			name:        "explicit SinkRequestedSeq bypasses ChannelMessages",
			requestSink: true,
			messages:    []*discordgo.Message{reg("m1", recent)},
			wantDeletes: 1,
			wantSends:   1,
			wantEdits:   1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			store := newTestCardStore(t)
			bus := pubsubtest.NewMemoryBus()
			t.Cleanup(func() { _ = bus.Close() })
			disc := &fakeDiscord{messages: tc.messages, messagesErr: tc.messagesErr}

			consumer, err := NewConsumer(ConsumerConfig{
				Store:             store,
				Bus:               bus,
				Discord:           disc,
				ChannelPace:       -1,
				SinkCheckInterval: -1,
				Now:               func() time.Time { return now },
			})
			require.NoError(t, err, "NewConsumer")

			cardKey := "turn:autosink-" + strings.ReplaceAll(tc.name, " ", "-")
			req := cardwire.UpsertCardRequest{
				ChannelID:       "ch-1",
				Header:          "### AutoSink",
				LegacyMessageID: "existing-msg",
			}
			if tc.finalized {
				req.CompletedAt = &now
			}
			_, err = store.UpsertCard(ctx, cardKey, req)
			require.NoError(t, err, "UpsertCard")
			if tc.requestSink {
				_, err = store.RequestSink(ctx, cardKey)
				require.NoError(t, err, "RequestSink")
			}

			bundle, err := store.GetCardWithSteps(ctx, cardKey)
			require.NoError(t, err, "GetCardWithSteps")
			err = consumer.deliver(ctx, bundle.Card, RenderBundle(bundle, now), bundle.Card.RenderRequestedSeq)
			require.NoError(t, err, "deliver")
			assertAutoSinkOutcome(t, disc, tc.wantDeletes, tc.wantSends, tc.wantEdits, tc.wantMessageCalls)
		})
	}
}

func assertAutoSinkOutcome(t *testing.T, disc *fakeDiscord, wantDeletes, wantSends, wantEdits, wantCalls int) {
	t.Helper()
	require.Len(t, disc.deletes, wantDeletes, "deletes")
	require.Len(t, disc.sends, wantSends, "sends")
	require.Len(t, disc.edits, wantEdits, "edits")
	require.Equal(t, wantCalls, disc.messagesCalls, "calls")
	if wantCalls > 0 {
		q := disc.messagesQueries[0]
		wantQ := channelMessagesQuery{channelID: "ch-1", limit: cardSinkQueryLimit, afterID: "existing-msg"}
		require.Equal(t, wantQ, q, "ChannelMessages query")
	}
}

func TestConsumer_AutoSinkThrottle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestCardStore(t)
	bus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = bus.Close() })

	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	currentTime := now
	disc := &fakeDiscord{}

	// Default SinkCheckInterval (0) resolves to defaultSinkCheckInterval (15s).
	consumer, err := NewConsumer(ConsumerConfig{
		Store:       store,
		Bus:         bus,
		Discord:     disc,
		ChannelPace: -1,
		Now: func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return currentTime
		},
	})
	require.NoError(t, err, "NewConsumer")

	for _, key := range []string{"turn:throttle-a", "turn:throttle-b"} {
		_, err = store.UpsertCard(ctx, key, cardwire.UpsertCardRequest{
			ChannelID:       "ch-throttle",
			Header:          "### Throttle",
			LegacyMessageID: "msg-" + key,
		})
		require.NoError(t, err, "UpsertCard(%s)", key)
	}

	deliverKey := func(key string) {
		t.Helper()
		b, getErr := store.GetCardWithSteps(ctx, key)
		require.NoError(t, getErr, "GetCardWithSteps(%s)", key)
		delivErr := consumer.deliver(ctx, b.Card, RenderBundle(b, currentTime), b.Card.RenderRequestedSeq)
		require.NoError(t, delivErr, "deliver(%s)", key)
	}

	// 1. First check for card A queries ChannelMessages -> edits in place.
	deliverKey("turn:throttle-a")
	require.Equal(t, 1, disc.messagesCalls, "calls after first A")

	// 2. Advance 5s (< 15s) and bury channel; second check for card A is throttled.
	mu.Lock()
	currentTime = now.Add(5 * time.Second)
	mu.Unlock()
	disc.mu.Lock()
	disc.messages = []*discordgo.Message{
		{ID: "1", Timestamp: now},
		{ID: "2", Timestamp: now},
		{ID: "3", Timestamp: now},
		{ID: "4", Timestamp: now},
	}
	disc.mu.Unlock()

	deliverKey("turn:throttle-a")
	require.Equal(t, 1, disc.messagesCalls, "throttled A")
	require.Empty(t, disc.deletes, "throttled A")

	// 3. Card B at the same timestamp is NOT throttled by card A.
	deliverKey("turn:throttle-b")
	require.Equal(t, 2, disc.messagesCalls, "independent B")
	require.Len(t, disc.deletes, 1, "independent B")

	// 4. Advance to +15s; card A's throttle expires and it auto-sinks.
	mu.Lock()
	currentTime = now.Add(defaultSinkCheckInterval)
	mu.Unlock()
	deliverKey("turn:throttle-a")
	require.Equal(t, 3, disc.messagesCalls, "unthrottled A")
	require.Len(t, disc.deletes, 2, "unthrottled A")
	require.Len(t, disc.sends, 2, "unthrottled A")

	// 5. Finalizing card A removes its lastSinkCheck entry.
	mu.Lock()
	finTime := currentTime
	mu.Unlock()
	_, err = store.UpsertCard(ctx, "turn:throttle-a", cardwire.UpsertCardRequest{
		ChannelID:   "ch-throttle",
		Header:      "### Throttle Done",
		CompletedAt: &finTime,
	})
	require.NoError(t, err, "UpsertCard finalize A")
	deliverKey("turn:throttle-a")
	consumer.mu.Lock()
	_, hasA := consumer.lastSinkCheck["turn:throttle-a"]
	consumer.mu.Unlock()
	require.False(t, hasA, "expected finalized card A to be removed from lastSinkCheck")
}

func TestConsumer_AutoSinkCASConflictSkipsDeleteAndSend(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	recent := now.Add(-2 * time.Minute)
	reg := func(id string, ts time.Time) *discordgo.Message {
		return &discordgo.Message{ID: id, Timestamp: ts}
	}

	store := newTestCardStore(t)
	bus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = bus.Close() })
	disc := &fakeDiscord{
		messages: []*discordgo.Message{reg("m1", recent), reg("m2", recent), reg("m3", recent), reg("m4", recent)},
	}

	consumer, err := NewConsumer(ConsumerConfig{
		Store:             store,
		Bus:               bus,
		Discord:           disc,
		ChannelPace:       -1,
		SinkCheckInterval: -1,
		Now:               func() time.Time { return now },
	})
	require.NoError(t, err, "NewConsumer")

	cardKey := "turn:autosink-cas-conflict"
	_, err = store.UpsertCard(ctx, cardKey, cardwire.UpsertCardRequest{
		ChannelID:       "ch-1",
		Header:          "### AutoSink CAS",
		LegacyMessageID: "existing-msg",
	})
	require.NoError(t, err, "UpsertCard")
	bundle, err := store.GetCardWithSteps(ctx, cardKey)
	require.NoError(t, err, "GetCardWithSteps")
	// Another pod bumps sink_requested_seq before this pod's auto-sink CAS executes.
	_, err = store.RequestSink(ctx, cardKey)
	require.NoError(t, err, "RequestSink")

	err = consumer.deliver(ctx, bundle.Card, RenderBundle(bundle, now), bundle.Card.RenderRequestedSeq)
	require.ErrorIs(t, err, errCardStateChanged, "deliver err")
	require.Empty(t, disc.deletes, "deletes on auto-sink CAS loss")
	require.Empty(t, disc.sends, "sends on auto-sink CAS loss")
	require.Empty(t, disc.edits, "edits on auto-sink CAS loss")
}
