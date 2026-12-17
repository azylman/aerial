package cards

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/pubsubtest"
)

type optionRecordingBus struct {
	pubsub.Bus

	mu      sync.Mutex
	gotOpts pubsub.SubscribeOptions
	called  bool
}

func (b *optionRecordingBus) SubscribeWithOptions(ctx context.Context, subject, durable string, handler pubsub.Handler, opts pubsub.SubscribeOptions) (pubsub.Subscription, error) {
	b.mu.Lock()
	b.called = true
	b.gotOpts = opts
	b.mu.Unlock()
	return b.Subscribe(ctx, subject, durable, handler)
}

func TestConsumer_SubscribesWithMaxAckPendingOne(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestCardStore(t)
	memBus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = memBus.Close() })
	recBus := &optionRecordingBus{Bus: memBus}

	consumer, err := NewConsumer(ConsumerConfig{
		Agent:             "aerial",
		Store:             store,
		Bus:               recBus,
		Discord:           &fakeDiscord{},
		ChannelPace:       -1,
		ReconcileInterval: -1,
	})
	require.NoError(t, err, "NewConsumer")
	require.NoError(t, consumer.Start(ctx), "Start")
	t.Cleanup(func() { _ = consumer.Stop() })

	recBus.mu.Lock()
	called := recBus.called
	gotOpts := recBus.gotOpts
	recBus.mu.Unlock()
	require.True(t, called, "expected SubscribeWithOptions to be called")
	require.Equal(t, 1, gotOpts.MaxAckPending, "MaxAckPending")
}

func TestConsumer_DeliveryTimeoutNaksWithDelay(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestCardStore(t)
	bus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = bus.Close() })

	dg, err := discordgo.New("Bot test-token")
	require.NoError(t, err)
	dg.Client = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if strings.Contains(r.URL.Path, "/applications/") {
				return jsonTestResponse(r, http.StatusNotFound, "", `{}`), nil
			}
			<-r.Context().Done()
			return nil, r.Context().Err()
		}),
	}

	consumer, err := NewConsumer(ConsumerConfig{
		Agent:             "aerial",
		Store:             store,
		Bus:               bus,
		Discord:           NewSessionClient(dg),
		ChannelPace:       -1,
		DeliveryTimeout:   50 * time.Millisecond,
		ReconcileInterval: -1,
	})
	require.NoError(t, err, "NewConsumer")

	_, err = store.UpsertCard(ctx, "turn:timeout-1", cardwire.UpsertCardRequest{
		Agent:     "aerial",
		ChannelID: "ch-1",
		Header:    "### Timeout",
	})
	require.NoError(t, err, "UpsertCard")

	raw, err := json.Marshal(cardwire.CardSyncPoke{CardKey: "turn:timeout-1"})
	require.NoError(t, err)
	msg := &fakeMsg{data: raw, numDelivered: 1}
	require.NoError(t, consumer.handleMessage(ctx, msg))
	require.True(t, msg.nacked, "expected timeout to nak")
	require.False(t, msg.acked, "expected timeout not to ack")
}

func TestConsumer_Terminal4xxAdvancesRenderAppliedSeq(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestCardStore(t)
	bus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = bus.Close() })

	disc := &fakeDiscord{
		sendErr: &discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusForbidden}},
	}
	consumer, err := NewConsumer(ConsumerConfig{
		Agent:             "aerial",
		Store:             store,
		Bus:               bus,
		Discord:           disc,
		ChannelPace:       -1,
		ReconcileInterval: -1,
	})
	require.NoError(t, err, "NewConsumer")

	_, err = store.UpsertCard(ctx, "turn:term-403", cardwire.UpsertCardRequest{
		Agent:     "aerial",
		ChannelID: "ch-1",
		Header:    "### Forbidden",
	})
	require.NoError(t, err, "UpsertCard")

	raw, err := json.Marshal(cardwire.CardSyncPoke{CardKey: "turn:term-403"})
	require.NoError(t, err)
	msg := &fakeMsg{data: raw}
	require.NoError(t, consumer.handleMessage(ctx, msg))
	require.True(t, msg.acked, "expected 403 to ack")

	pending, err := store.ListPendingRenderCards(ctx, "aerial", 50)
	require.NoError(t, err, "ListPendingRenderCards")
	require.Empty(t, pending, "terminal 403 card must not remain pending")
}

func TestConsumer_ReconcilerStartupAndPeriodicConvergence(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestCardStore(t)
	bus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = bus.Close() })

	// Seed a drifted card before Start (simulates lost poke during NATS outage).
	_, err := store.UpsertCard(ctx, "turn:reconcile-startup", cardwire.UpsertCardRequest{
		Agent:     "aerial",
		ChannelID: "ch-1",
		Header:    "### Startup Drift",
	})
	require.NoError(t, err, "UpsertCard startup")

	disc := &fakeDiscord{}
	// Phase 1: Startup pass converges pre-seeded drift even when periodic ticks cannot fire (1h interval).
	startupConsumer, err := NewConsumer(ConsumerConfig{
		Agent:             "aerial",
		Store:             store,
		Bus:               bus,
		Discord:           disc,
		ChannelPace:       -1,
		ReconcileInterval: time.Hour,
	})
	require.NoError(t, err, "NewConsumer startup")
	require.NoError(t, startupConsumer.Start(ctx), "Start startup")

	require.Eventually(t, func() bool {
		got, getErr := store.GetCardWithSteps(ctx, "turn:reconcile-startup")
		return getErr == nil && got.Card.RenderAppliedSeq == got.Card.RenderRequestedSeq && got.Card.MessageID != ""
	}, 2*time.Second, 10*time.Millisecond, "expected startup reconciler to converge card")
	require.NoError(t, startupConsumer.Stop(), "Stop startup")

	// Phase 2: Periodic pass converges a card mutated after Start with no poke published.
	periodicConsumer, err := NewConsumer(ConsumerConfig{
		Agent:             "aerial",
		Store:             store,
		Bus:               bus,
		Discord:           disc,
		ChannelPace:       -1,
		ReconcileInterval: 30 * time.Millisecond,
	})
	require.NoError(t, err, "NewConsumer periodic")
	require.NoError(t, periodicConsumer.Start(ctx), "Start periodic")
	t.Cleanup(func() { _ = periodicConsumer.Stop() })

	_, err = store.UpsertCard(ctx, "turn:reconcile-periodic", cardwire.UpsertCardRequest{
		Agent:     "aerial",
		ChannelID: "ch-1",
		Header:    "### Periodic Drift",
	})
	require.NoError(t, err, "UpsertCard periodic")

	require.Eventually(t, func() bool {
		got, getErr := store.GetCardWithSteps(ctx, "turn:reconcile-periodic")
		return getErr == nil && got.Card.RenderAppliedSeq == got.Card.RenderRequestedSeq && got.Card.MessageID != ""
	}, 2*time.Second, 10*time.Millisecond, "expected periodic reconciler to converge card")
}

func TestConsumer_SendSuccessEditFailureKeepsCardPending(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestCardStore(t)
	bus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = bus.Close() })

	disc := &fakeDiscord{
		editErrs: []error{
			&discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusInternalServerError}},
		},
	}
	consumer, err := NewConsumer(ConsumerConfig{
		Agent:             "aerial",
		Store:             store,
		Bus:               bus,
		Discord:           disc,
		ChannelPace:       -1,
		ReconcileInterval: -1,
	})
	require.NoError(t, err, "NewConsumer")

	_, err = store.UpsertCard(ctx, "turn:send-ok-edit-500", cardwire.UpsertCardRequest{
		Agent:     "aerial",
		ChannelID: "ch-1",
		Header:    "### Edit Failure",
	})
	require.NoError(t, err, "UpsertCard")

	raw, err := json.Marshal(cardwire.CardSyncPoke{CardKey: "turn:send-ok-edit-500"})
	require.NoError(t, err)
	msg := &fakeMsg{data: raw, numDelivered: 1}
	require.NoError(t, consumer.handleMessage(ctx, msg))
	require.True(t, msg.nacked, "expected follow-up edit 500 to nak")

	got, err := store.GetCardWithSteps(ctx, "turn:send-ok-edit-500")
	require.NoError(t, err, "GetCardWithSteps")
	require.NotEmpty(t, got.Card.MessageID, "message_id must be persisted after send")
	require.EqualValues(t, 0, got.Card.RenderAppliedSeq, "render_applied_seq must not advance when follow-up edit fails")

	pending, err := store.ListPendingRenderCards(ctx, "aerial", 50)
	require.NoError(t, err, "ListPendingRenderCards")
	require.Len(t, pending, 1)
	require.Equal(t, "turn:send-ok-edit-500", pending[0].CardKey)
}
