package cards

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/nats-io/nats.go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/pgtest"
	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/pubsubtest"
	"github.com/azylman/aerial/services/eri/pkg/db"
)

func TestMain(m *testing.M) {
	os.Exit(pgtest.Main(m))
}

func newTestCardStore(t *testing.T) *SQLStore {
	t.Helper()
	database, err := db.Open(pgtest.NewDSN(t))
	require.NoError(t, err, "open test db")
	t.Cleanup(func() { _ = database.Close() })
	return NewSQLStore(database)
}

type channelMessagesQuery struct {
	channelID string
	limit     int
	beforeID  string
	afterID   string
	aroundID  string
}

type fakeDiscord struct {
	mu              sync.Mutex
	nextID          int
	sends           []*discordgo.MessageSend
	sendNonces      []string
	sendEnforce     []bool
	edits           []*discordgo.MessageEdit
	deletes         []string
	messages        []*discordgo.Message
	sendErr         error
	editErrs        []error
	deleteErr       error
	messagesErr     error
	messagesCalls   int
	messagesQueries []channelMessagesQuery
	renderedText    []string
	onSend          chan struct{}
}

func extractContainerText(comps []discordgo.MessageComponent) string {
	var parts []string
	for _, c := range comps {
		switch v := c.(type) {
		case *discordgo.Container:
			parts = append(parts, extractContainerText(v.Components))
		case *discordgo.TextDisplay:
			parts = append(parts, v.Content)
		case *discordgo.Section:
			parts = append(parts, extractContainerText(v.Components))
		}
	}
	return strings.Join(parts, "\n")
}

func (f *fakeDiscord) ChannelMessageSendIdempotent(_ string, data *discordgo.MessageSend, nonce string, enforceNonce bool, _ ...discordgo.RequestOption) (*discordgo.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sendErr != nil {
		return nil, f.sendErr
	}
	f.nextID++
	id := "msg-" + string(rune('0'+f.nextID))
	f.sends = append(f.sends, data)
	f.sendNonces = append(f.sendNonces, nonce)
	f.sendEnforce = append(f.sendEnforce, enforceNonce)
	f.renderedText = append(f.renderedText, extractContainerText(data.Components))
	if f.onSend != nil {
		select {
		case f.onSend <- struct{}{}:
		default:
		}
	}
	return &discordgo.Message{ID: id}, nil
}

func (f *fakeDiscord) ChannelMessageEditComplex(m *discordgo.MessageEdit, _ ...discordgo.RequestOption) (*discordgo.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.edits = append(f.edits, m)
	if len(f.editErrs) > 0 {
		err := f.editErrs[0]
		f.editErrs = f.editErrs[1:]
		if err != nil {
			return nil, err
		}
	}
	if m.Components != nil {
		f.renderedText = append(f.renderedText, extractContainerText(*m.Components))
	}
	return &discordgo.Message{ID: m.ID}, nil
}

func (f *fakeDiscord) ChannelMessageDelete(_, messageID string, _ ...discordgo.RequestOption) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletes = append(f.deletes, messageID)
	return f.deleteErr
}

func (f *fakeDiscord) ChannelMessages(channelID string, limit int, beforeID, afterID, aroundID string, _ ...discordgo.RequestOption) ([]*discordgo.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.messagesCalls++
	f.messagesQueries = append(f.messagesQueries, channelMessagesQuery{
		channelID: channelID,
		limit:     limit,
		beforeID:  beforeID,
		afterID:   afterID,
		aroundID:  aroundID,
	})
	if f.messagesErr != nil {
		return nil, f.messagesErr
	}
	return f.messages, nil
}

type fakeMsg struct {
	data         []byte
	subject      string
	numDelivered uint64

	acked    bool
	nacked   bool
	nakDelay time.Duration
}

func (m *fakeMsg) Data() []byte                       { return m.data }
func (m *fakeMsg) Subject() string                    { return m.subject }
func (*fakeMsg) Header() nats.Header                  { return nil }
func (m *fakeMsg) NumDelivered() uint64               { return max(m.numDelivered, 1) }
func (m *fakeMsg) Ack() error                         { m.acked = true; return nil }
func (m *fakeMsg) NakWithDelay(d time.Duration) error { m.nacked = true; m.nakDelay = d; return nil }
func (*fakeMsg) Term() error                          { return nil }
func (*fakeMsg) InProgress() error                    { return nil }

func TestSQLStore_UpsertConcurrentPatchAndLegacyMessageID(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestCardStore(t)

	rec, err := store.UpsertCard(ctx, "turn:t1", cardwire.UpsertCardRequest{
		ChannelID:       "111222333",
		Header:          "### Progress",
		LegacyMessageID: "legacy-42",
		Steps: []cardwire.UpsertCardStep{
			{StepKey: "prep:0", Position: 0, Stage: "in_progress", Label: "Inspect"},
			{StepKey: "prep:1", Position: 1, Stage: "pending", Label: "Implement"},
		},
	})
	require.NoError(t, err, "UpsertCard failed")
	require.Equal(t, "legacy-42", rec.MessageID, "MessageID")

	// Second upsert with a different LegacyMessageID must not overwrite an existing message_id.
	rec2, err := store.UpsertCard(ctx, "turn:t1", cardwire.UpsertCardRequest{
		ChannelID:       "111222333",
		Header:          "### Progress Updated",
		LegacyMessageID: "legacy-99",
	})
	require.NoError(t, err, "second UpsertCard failed")
	require.Equal(t, "legacy-42", rec2.MessageID, "MessageID")

	// Concurrent patches on distinct step_keys must not clobber each other.
	var wg sync.WaitGroup
	errCh := make(chan error, 2)
	wg.Add(2)
	go func() {
		defer wg.Done()
		prose := "Reading schema"
		tool := "read_file schema.sql"
		_, patchErr := store.PatchStep(ctx, "turn:t1", "prep:0", cardwire.PatchCardStepRequest{
			ProseLine: &prose,
			ToolLine:  &tool,
		})
		errCh <- patchErr
	}()
	go func() {
		defer wg.Done()
		stage := "in_progress"
		prose := "Writing consumer"
		_, patchErr := store.PatchStep(ctx, "turn:t1", "prep:1", cardwire.PatchCardStepRequest{
			Stage:     &stage,
			ProseLine: &prose,
		})
		errCh <- patchErr
	}()
	wg.Wait()
	close(errCh)
	for err := range errCh {
		require.NoError(t, err, "concurrent PatchStep failed")
	}

	bundle, err := store.GetCardWithSteps(ctx, "turn:t1")
	require.NoError(t, err, "GetCardWithSteps failed")
	require.Len(t, bundle.Steps, 2, "len(Steps)")
	require.Equal(t, "Reading schema", bundle.Steps[0].ProseLine, "step 0 lines")
	require.Equal(t, "read_file schema.sql", bundle.Steps[0].ToolLine, "step 0 lines")
	require.Equal(t, "in_progress", bundle.Steps[1].Stage, "step 1")
	require.Equal(t, "Writing consumer", bundle.Steps[1].ProseLine, "step 1")
}

func TestConsumer_DualLineRenderAndSinkRepost(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestCardStore(t)
	bus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = bus.Close() })
	disc := &fakeDiscord{}

	consumer, err := NewConsumer(ConsumerConfig{
		Store:       store,
		Bus:         bus,
		Discord:     disc,
		ChannelPace: time.Millisecond,
	})
	require.NoError(t, err, "NewConsumer failed")

	_, err = store.UpsertCard(ctx, "build:b1", cardwire.UpsertCardRequest{
		ChannelID: "999",
		Header:    "### Build b1",
		Steps: []cardwire.UpsertCardStep{
			{
				StepKey:   "chunk:c1",
				Position:  1000,
				Stage:     "in_progress",
				Label:     "Dark launch cards",
				ProseLine: "Updating schema and consumer",
				ToolLine:  "go test ./services/eri/pkg/cards/...",
			},
		},
	})
	require.NoError(t, err, "UpsertCard failed")

	raw, err := json.Marshal(cardwire.CardSyncPoke{CardKey: "build:b1"})
	require.NoError(t, err, "marshal poke")
	msg := &fakeMsg{data: raw, subject: cardwire.CardSyncSubject("aerial", "build:b1")}
	handleErr := consumer.handleMessage(ctx, msg)
	require.NoError(t, handleErr, "handleMessage create failed")
	require.True(t, msg.acked, "expected initial delivery to be acked")
	require.Len(t, disc.sends, 1, "sends")
	rendered := disc.renderedText[0]
	proseIdx := strings.Index(rendered, "-# Updating schema and consumer")
	toolIdx := strings.Index(rendered, "-# go test ./services/eri/pkg/cards/...")
	require.GreaterOrEqual(t, proseIdx, 0, "expected prose_line before tool_line in rendered card, got:\n%s", rendered)
	require.GreaterOrEqual(t, toolIdx, 0, "expected prose_line before tool_line in rendered card, got:\n%s", rendered)
	require.Less(t, proseIdx, toolIdx, "expected prose_line before tool_line in rendered card, got:\n%s", rendered)

	// Request sink -> consumer must delete old message and re-post.
	_, sinkErr := store.RequestSink(ctx, "build:b1")
	require.NoError(t, sinkErr, "RequestSink failed")
	msg2 := &fakeMsg{data: raw, subject: cardwire.CardSyncSubject("aerial", "build:b1")}
	handleErr = consumer.handleMessage(ctx, msg2)
	require.NoError(t, handleErr, "handleMessage sink repost failed")
	require.True(t, msg2.acked, "expected sink repost to be acked")
	require.Len(t, disc.deletes, 1, "deletes")
	require.Equal(t, "msg-1", disc.deletes[0], "deletes")
	require.Len(t, disc.sends, 2, "sends")

	bundle, err := store.GetCardWithSteps(ctx, "build:b1")
	require.NoError(t, err, "GetCardWithSteps failed")
	require.Equal(t, "msg-2", bundle.Card.MessageID, "card after sink")
	require.Equal(t, int64(1), bundle.Card.SinkAppliedSeq, "card after sink")
}

func TestConsumer_429RateLimitAnd404Recovery(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestCardStore(t)
	bus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = bus.Close() })
	disc := &fakeDiscord{}

	consumer, err := NewConsumer(ConsumerConfig{
		Store:       store,
		Bus:         bus,
		Discord:     disc,
		ChannelPace: time.Millisecond,
	})
	require.NoError(t, err, "NewConsumer failed")

	_, err = store.UpsertCard(ctx, "turn:errtest", cardwire.UpsertCardRequest{
		ChannelID:       "888",
		Header:          "### Error handling",
		LegacyMessageID: "stale-msg",
	})
	require.NoError(t, err, "UpsertCard failed")

	raw, err := json.Marshal(cardwire.CardSyncPoke{CardKey: "turn:errtest"})
	require.NoError(t, err, "marshal poke")

	// 1. Discord 404 Unknown Message -> clear message_id and re-create once.
	disc.editErrs = []error{
		&discordgo.RESTError{
			Response: &http.Response{StatusCode: http.StatusNotFound},
			Message:  &discordgo.APIErrorMessage{Code: discordUnknownMsgID, Message: "Unknown Message"},
		},
	}
	msg404 := &fakeMsg{data: raw, subject: cardwire.CardSyncSubject("aerial", "turn:errtest")}
	handleErr := consumer.handleMessage(ctx, msg404)
	require.NoError(t, handleErr, "handleMessage 404 recovery failed")
	require.True(t, msg404.acked, "expected 404 recovery to ack")
	require.Len(t, disc.sends, 1, "sends")
	require.Equal(t, cardSendNonce("turn:errtest", 1), disc.sendNonces[0], "404 recovery nonce")
	bundle, err := store.GetCardWithSteps(ctx, "turn:errtest")
	require.NoError(t, err, "GetCardWithSteps failed")
	require.Equal(t, "msg-1", bundle.Card.MessageID, "recovered card")
	require.Equal(t, int64(1), bundle.Card.SinkRequestedSeq, "recovered card")
	require.Equal(t, int64(1), bundle.Card.SinkAppliedSeq, "recovered card")

	// 3. Terminal 400 Bad Request -> Ack without retry.
	disc.editErrs = []error{
		&discordgo.RESTError{
			Response: &http.Response{StatusCode: http.StatusBadRequest},
		},
	}
	msg400 := &fakeMsg{data: raw, subject: cardwire.CardSyncSubject("aerial", "turn:errtest")}
	err = consumer.handleMessage(ctx, msg400)
	require.NoError(t, err, "handleMessage 400 failed")
	require.True(t, msg400.acked, "400 outcome")
	require.False(t, msg400.nacked, "400 outcome")

	// 4. Generic network error -> retryable NakWithDelay.
	disc.editErrs = []error{errors.New("connection reset by peer")}
	msgNet := &fakeMsg{data: raw, subject: cardwire.CardSyncSubject("aerial", "turn:errtest")}
	err = consumer.handleMessage(ctx, msgNet)
	require.NoError(t, err, "handleMessage network err failed")
	require.True(t, msgNet.nacked, "expected network error to nak")
}

func TestSQLStore_ReplaceStepsAddStepAndErrors(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	store := newTestCardStore(t)
	now := time.Now().UTC().Truncate(time.Second)
	_, err := store.UpsertCard(ctx, "turn:replace", cardwire.UpsertCardRequest{
		ChannelID:   "777",
		Header:      "### Replace",
		StartedAt:   &now,
		CompletedAt: &now,
		Steps: []cardwire.UpsertCardStep{
			{StepKey: "a", Position: 1, Stage: "done", Label: "Old A", StartedAt: &now, CompletedAt: &now},
			{StepKey: "b", Position: 2, Stage: "failed", Label: "Old B"},
		},
	})
	require.NoError(t, err, "UpsertCard failed")

	// ReplaceSteps removes old steps a and b, leaving only c, and omitting CompletedAt reopens the card.
	_, err = store.UpsertCard(ctx, "turn:replace", cardwire.UpsertCardRequest{
		ChannelID:    "777",
		Header:       "### Replace 2",
		ReplaceSteps: true,
		Steps: []cardwire.UpsertCardStep{
			{StepKey: "c", Position: 0, Label: "Only C"},
		},
	})
	require.NoError(t, err, "UpsertCard ReplaceSteps failed")
	bundle, err := store.GetCardWithSteps(ctx, "turn:replace")
	require.NoError(t, err, "GetCardWithSteps failed")
	require.Len(t, bundle.Steps, 1, "steps after replace")
	require.Equal(t, "c", bundle.Steps[0].StepKey, "steps after replace")
	require.Nil(t, bundle.Card.CompletedAt, "CompletedAt after reopening PUT")
	require.NotNil(t, bundle.Card.StartedAt, "StartedAt should be preserved across reopening PUT")
	rendered := extractContainerText(RenderBundle(bundle, now))
	require.NotContains(t, rendered, "Duration ", "reopened card should not render finalized Duration footer")

	// A merging UpsertCard adds d without touching c.
	_, upsertErr := store.UpsertCard(ctx, "turn:replace", cardwire.UpsertCardRequest{
		ChannelID: "777",
		Header:    "### Replace 2",
		Steps: []cardwire.UpsertCardStep{
			{
				StepKey:   "d",
				Position:  10,
				Stage:     "done",
				Badge:     "🚀",
				Tag:       "c1",
				Label:     "Step D",
				LinkLabel: "PR #1",
				LinkURL:   "https://github.com/azylman/aerial/pull/1",
			},
		},
	})
	require.NoError(t, upsertErr, "UpsertCard add step failed")
	bundle, err = store.GetCardWithSteps(ctx, "turn:replace")
	require.NoError(t, err, "GetCardWithSteps after add")
	require.Len(t, bundle.Steps, 2, "steps after merging add")
	assertStepFields(t, store, "turn:replace", "d", 10, "done", "🚀", "c1", "Step D", "PR #1", "https://github.com/azylman/aerial/pull/1", false)

	// PatchStep updates all optional fields on d.
	pos := 11
	stage := "failed"
	badge := "🔥"
	tag := "c2"
	label := "Step D2"
	linkLabel := "PR #2"
	linkURL := "https://github.com/azylman/aerial/pull/2"
	_, patchErr := store.PatchStep(ctx, "turn:replace", "d", cardwire.PatchCardStepRequest{
		Position:    &pos,
		Stage:       &stage,
		Badge:       &badge,
		Tag:         &tag,
		Label:       &label,
		LinkLabel:   &linkLabel,
		LinkURL:     &linkURL,
		StartedAt:   &now,
		CompletedAt: &now,
	})
	require.NoError(t, patchErr, "PatchStep failed")
	assertStepFields(t, store, "turn:replace", "d", 11, "failed", "🔥", "c2", "Step D2", "PR #2", "https://github.com/azylman/aerial/pull/2", true)

	// Missing card/step errors.
	_, err = store.PatchStep(ctx, "missing", "s", cardwire.PatchCardStepRequest{Label: &label})
	require.ErrorIs(t, err, ErrCardNotFound, "PatchStep missing card err")
	_, err = store.PatchStep(ctx, "turn:replace", "missing", cardwire.PatchCardStepRequest{Label: &label})
	require.ErrorIs(t, err, ErrStepNotFound, "PatchStep missing step err")
	_, err = store.RequestSink(ctx, "missing")
	require.ErrorIs(t, err, ErrCardNotFound, "RequestSink missing err")
	_, err = store.GetCardWithSteps(ctx, "missing")
	require.ErrorIs(t, err, ErrCardNotFound, "GetCardWithSteps missing err")
}

func assertStepFields(t *testing.T, store *SQLStore, cardKey, stepKey string, pos int, stage, badge, tag, label, linkLabel, linkURL string, wantTimestamps bool) {
	t.Helper()
	bundle, err := store.GetCardWithSteps(context.Background(), cardKey)
	require.NoError(t, err, "GetCardWithSteps(%s)", cardKey)
	for _, st := range bundle.Steps {
		if st.StepKey != stepKey {
			continue
		}
		require.Equal(t, pos, st.Position, "step %s persisted = %+v", stepKey, st)
		require.Equal(t, stage, st.Stage, "step %s persisted = %+v", stepKey, st)
		require.Equal(t, badge, st.Badge, "step %s persisted = %+v", stepKey, st)
		require.Equal(t, tag, st.Tag, "step %s persisted = %+v", stepKey, st)
		require.Equal(t, label, st.Label, "step %s persisted = %+v", stepKey, st)
		require.Equal(t, linkLabel, st.LinkLabel, "step %s persisted = %+v", stepKey, st)
		require.Equal(t, linkURL, st.LinkURL, "step %s persisted = %+v", stepKey, st)
		if wantTimestamps {
			require.NotNil(t, st.StartedAt, "step %s missing timestamps: %+v", stepKey, st)
			require.NotNil(t, st.CompletedAt, "step %s missing timestamps: %+v", stepKey, st)
		}
		return
	}
	require.FailNow(t, "step not found", "step %s not found in %+v", stepKey, bundle.Steps)
}

type recordingSub struct {
	inner       pubsub.Subscription
	unsubCounts *int
	mu          *sync.Mutex
}

func (s *recordingSub) Unsubscribe() error {
	s.mu.Lock()
	*s.unsubCounts++
	s.mu.Unlock()
	return s.inner.Unsubscribe()
}

type recordingBus struct {
	pubsub.Bus

	mu          sync.Mutex
	subCount    int
	unsubCount  int
	lastSubject string
	lastDurable string
}

func (b *recordingBus) Subscribe(ctx context.Context, subject, durable string, handler pubsub.Handler) (pubsub.Subscription, error) {
	sub, err := b.Bus.Subscribe(ctx, subject, durable, handler)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	b.subCount++
	b.lastSubject = subject
	b.lastDurable = durable
	b.mu.Unlock()
	return &recordingSub{inner: sub, unsubCounts: &b.unsubCount, mu: &b.mu}, nil
}

func TestConsumer_LifecycleAndTerminalCases(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestCardStore(t)
	memBus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = memBus.Close() })
	recBus := &recordingBus{Bus: memBus}
	disc := &fakeDiscord{onSend: make(chan struct{}, 1)}

	_, err := NewConsumer(ConsumerConfig{})
	require.Error(t, err, "expected error for missing store")
	_, err = NewConsumer(ConsumerConfig{Store: store})
	require.Error(t, err, "expected error for missing bus")
	_, err = NewConsumer(ConsumerConfig{Store: store, Bus: recBus})
	require.Error(t, err, "expected error for missing discord")

	consumer, err := NewConsumer(ConsumerConfig{
		Store:       store,
		Bus:         recBus,
		Discord:     disc,
		ChannelPace: time.Millisecond,
	})
	require.NoError(t, err, "NewConsumer failed")
	err = consumer.Start(ctx)
	require.NoError(t, err, "Start failed")
	// Idempotent second Start must not create a second subscription.
	err = consumer.Start(ctx)
	require.NoError(t, err, "second Start failed")
	recBus.mu.Lock()
	subCount, gotSubj, gotDur := recBus.subCount, recBus.lastSubject, recBus.lastDurable
	recBus.mu.Unlock()
	wantWildcard := cardwire.CardSyncWildcard("aerial")
	wantDurable := ConsumerNameForAgent("aerial")
	require.Equal(t, 1, subCount, "subscribe")
	require.Equal(t, wantWildcard, gotSubj, "subscribe")
	require.Equal(t, wantDurable, gotDur, "subscribe")

	// Publish a card poke through the bus and confirm end-to-end delivery.
	_, err = store.UpsertCard(ctx, "turn:live", cardwire.UpsertCardRequest{
		ChannelID: "321",
		Header:    "### Live Poke",
	})
	require.NoError(t, err, "UpsertCard failed")
	err = recBus.Publish(ctx, cardwire.CardSyncSubject("aerial", "turn:live"), "", cardwire.CardSyncPoke{CardKey: "turn:live"})
	require.NoError(t, err, "Publish failed")
	select {
	case <-disc.onSend:
	case <-time.After(3 * time.Second):
		require.FailNow(t, "timed out waiting for consumer delivery via MemoryBus")
	}

	err = consumer.Stop()
	require.NoError(t, err, "Stop failed")
	err = consumer.Stop()
	require.NoError(t, err, "second Stop failed")
	recBus.mu.Lock()
	unsubCount := recBus.unsubCount
	recBus.mu.Unlock()
	require.Equal(t, 1, unsubCount, "unsubCount")
}

func TestConsumer_TerminalPokeInputs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestCardStore(t)
	bus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = bus.Close() })
	consumer, err := NewConsumer(ConsumerConfig{Store: store, Bus: bus, Discord: &fakeDiscord{}, ChannelPace: -1})
	require.NoError(t, err, "NewConsumer failed")

	// Invalid JSON -> Ack.
	badJSON := &fakeMsg{data: []byte("{invalid")}
	err = consumer.handleMessage(ctx, badJSON)
	require.NoError(t, err, "invalid json = (err=%v, acked=%v), want (nil, true)", err, badJSON.acked)
	require.True(t, badJSON.acked, "invalid json")
	// Empty card_key -> Ack.
	emptyKey := &fakeMsg{data: []byte(`{"card_key":""}`)}
	err = consumer.handleMessage(ctx, emptyKey)
	require.NoError(t, err, "empty key = (err=%v, acked=%v), want (nil, true)", err, emptyKey.acked)
	require.True(t, emptyKey.acked, "empty key")
	// Missing card -> Ack.
	missing := &fakeMsg{data: []byte(`{"card_key":"turn:does-not-exist"}`)}
	err = consumer.handleMessage(ctx, missing)
	require.NoError(t, err, "missing card = (err=%v, acked=%v), want (nil, true)", err, missing.acked)
	require.True(t, missing.acked, "missing card")
}

func TestConsumer_EditHappyPath5xxAndClosedDB(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database, err := db.Open(pgtest.NewDSN(t))
	require.NoError(t, err, "open test db")
	store := NewSQLStore(database)
	bus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = bus.Close() })
	disc := &fakeDiscord{}

	consumer, err := NewConsumer(ConsumerConfig{
		Store:       store,
		Bus:         bus,
		Discord:     disc,
		ChannelPace: 5 * time.Millisecond,
	})
	require.NoError(t, err, "NewConsumer failed")

	_, err = store.UpsertCard(ctx, "turn:edit", cardwire.UpsertCardRequest{
		ChannelID:       "555",
		Header:          "### Edit",
		LegacyMessageID: "existing-1",
	})
	require.NoError(t, err, "UpsertCard failed")
	raw, err := json.Marshal(cardwire.CardSyncPoke{CardKey: "turn:edit"})
	require.NoError(t, err, "marshal")

	// Edit happy path (also exercises waitChannelPace on second call).
	m1 := &fakeMsg{data: raw}
	handleErr := consumer.handleMessage(ctx, m1)
	require.NoError(t, handleErr, "edit happy path = (err=%v, acked=%v)", handleErr, m1.acked)
	require.True(t, m1.acked, "edit happy path")
	require.Empty(t, disc.sends, "sends after edit happy path")
	require.Len(t, disc.edits, 1, "edits after edit happy path")
	gotEdit := disc.edits[0]
	require.Equal(t, "existing-1", gotEdit.ID, "edit")
	require.Equal(t, "555", gotEdit.Channel, "edit")
	require.Equal(t, discordgo.MessageFlagsIsComponentsV2, gotEdit.Flags, "edit")
	require.NotNil(t, gotEdit.Components, "edit components missing card header")
	require.Contains(t, extractContainerText(*gotEdit.Components), "### Edit", "edit components missing card header")

	// 500 Internal Server Error -> NakWithDelay.
	disc.editErrs = []error{
		&discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusInternalServerError}},
	}
	m500 := &fakeMsg{data: raw, numDelivered: 2}
	handleErr = consumer.handleMessage(ctx, m500)
	require.NoError(t, handleErr, "500 outcome = (err=%v, nacked=%v)", handleErr, m500.nacked)
	require.True(t, m500.nacked, "500 outcome")

	// Canceled context during waitChannelPace -> NakWithDelay.
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	mCancel := &fakeMsg{data: raw}
	handleErr = consumer.handleMessage(canceledCtx, mCancel)
	require.NoError(t, handleErr, "canceled pace = (err=%v, nacked=%v)", handleErr, mCancel.nacked)
	require.True(t, mCancel.nacked, "canceled pace")

	// Closed DB exercises transient DB error paths.
	_ = database.Close()
	mDBErr := &fakeMsg{data: raw}
	handleErr = consumer.handleMessage(ctx, mDBErr)
	require.NoError(t, handleErr, "closed db outcome = (err=%v, nacked=%v)", handleErr, mDBErr.nacked)
	require.True(t, mDBErr.nacked, "closed db outcome")
}

func TestSQLStore_ValidationAndClosedDBErrors(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database, err := db.Open(pgtest.NewDSN(t))
	require.NoError(t, err, "open test db")
	store := NewSQLStore(database)

	_, valErr := store.UpsertCard(ctx, "", cardwire.UpsertCardRequest{ChannelID: "1"})
	assert.Error(t, valErr, "expected error for empty card_key")
	_, valErr = store.PatchStep(ctx, "", "", cardwire.PatchCardStepRequest{})
	assert.Error(t, valErr, "expected error for empty card/step key")
	_, valErr = store.RequestSink(ctx, "")
	assert.Error(t, valErr, "expected error for empty card_key")
	_, valErr = store.GetCardWithSteps(ctx, "")
	assert.ErrorIs(t, valErr, ErrCardNotFound, "GetCardWithSteps empty")

	_ = database.Close()
	label := "x"
	_, dbErr := store.UpsertCard(ctx, "k", cardwire.UpsertCardRequest{ChannelID: "1"})
	assert.Error(t, dbErr, "expected UpsertCard error on closed db")
	_, dbErr = store.PatchStep(ctx, "k", "s", cardwire.PatchCardStepRequest{Label: &label})
	assert.Error(t, dbErr, "expected PatchStep error on closed db")
	_, dbErr = store.RequestSink(ctx, "k")
	assert.Error(t, dbErr, "expected RequestSink error on closed db")
	_, _, dbErr = store.RequestSinkIfSeq(ctx, "k", 0)
	assert.Error(t, dbErr, "expected RequestSinkIfSeq error on closed db")
	dbErr = store.RecordDelivery(ctx, "k", "m", 1, 1)
	assert.Error(t, dbErr, "expected RecordDelivery error on closed db")
	dbErr = store.RecordRenderApplied(ctx, "k", 1)
	assert.Error(t, dbErr, "expected RecordRenderApplied error on closed db")
	_, dbErr = store.ListPendingRenderCards(ctx, "aerial", 10)
	assert.Error(t, dbErr, "expected ListPendingRenderCards error on closed db")
	_, _, dbErr = store.ClearMessageID(ctx, "k", "m")
	assert.Error(t, dbErr, "expected ClearMessageID error on closed db")
}

func TestRenderBundle_StagesAndFallbackLinkLabel(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC().Truncate(time.Second)
	bundle := &CardWithSteps{
		Card: CardRecord{
			CardKey:     "k",
			ChannelID:   "1",
			Header:      "### Done",
			StartedAt:   &now,
			CompletedAt: &now,
		},
		Steps: []StepRecord{
			{StepKey: "1", Stage: "done", Label: "A", StartedAt: &now, CompletedAt: &now, LinkURL: "https://example.com/pr/1"},
			{StepKey: "2", Stage: "in_progress", Label: "B", StartedAt: &now},
			{StepKey: "3", Stage: "failed", Label: "C"},
			{StepKey: "4", Stage: "pending", Label: "D"},
		},
	}
	comps := RenderBundle(bundle, now)
	require.Len(t, comps, 1, "RenderBundle len")
	// Step 1 has LinkURL with blank LinkLabel -> fallback button label "Open".
	container, ok := comps[0].(*discordgo.Container)
	require.True(t, ok, "expected *discordgo.Container, got %T", comps[0])
	var foundFallback bool
	for _, c := range container.Components {
		if sec, ok := c.(*discordgo.Section); ok {
			if btn, ok := sec.Accessory.(*discordgo.Button); ok && btn.URL == "https://example.com/pr/1" && btn.Label == "Open" {
				foundFallback = true
			}
		}
	}
	require.True(t, foundFallback, "expected link step with blank LinkLabel to render button with fallback label \"Open\"")
	rendered := extractContainerText(comps)
	for _, want := range []string{"✓ A", "▸ **B**", "✕ **C**", "○ D"} {
		assert.Contains(t, rendered, want, "rendered bundle missing stage marker")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestConsumer_RealDiscordSession429ReturnsPromptlyWithNakDelay(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestCardStore(t)
	bus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = bus.Close() })

	dg, err := discordgo.New("Bot test-token")
	require.NoError(t, err, "discordgo.New")
	// Shared session leaves ShouldRetryOnRateLimit at its default (true);
	// Consumer must override it per-request with WithRetryOnRatelimit(false).
	dg.Client = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			hdr := make(http.Header)
			hdr.Set("Content-Type", "application/json")
			hdr.Set("Retry-After", "2.5")
			return &http.Response{
				StatusCode: http.StatusTooManyRequests,
				Header:     hdr,
				Body:       io.NopCloser(strings.NewReader(`{"message":"You are being rate limited.","retry_after":2.5,"global":false}`)),
				Request:    r,
			}, nil
		}),
	}

	consumer, err := NewConsumer(ConsumerConfig{
		Store:       store,
		Bus:         bus,
		Discord:     NewSessionClient(dg),
		ChannelPace: -1,
	})
	require.NoError(t, err, "NewConsumer failed")
	_, upsertErr := store.UpsertCard(ctx, "turn:rl", cardwire.UpsertCardRequest{
		ChannelID: "429000",
		Header:    "### Rate Limit",
	})
	require.NoError(t, upsertErr, "UpsertCard failed")
	raw, err := json.Marshal(cardwire.CardSyncPoke{CardKey: "turn:rl"})
	require.NoError(t, err, "marshal poke")
	msg := &fakeMsg{data: raw, subject: cardwire.CardSyncSubject("aerial", "turn:rl")}
	start := time.Now()
	handleErr := consumer.handleMessage(ctx, msg)
	require.NoError(t, handleErr, "handleMessage failed")
	elapsed := time.Since(start)
	require.Less(t, elapsed, 1*time.Second, "handleMessage blocked for")
	require.True(t, msg.nacked, "real session 429 outcome")
	require.Equal(t, 2500*time.Millisecond, msg.nakDelay, "real session 429 outcome")
}

func TestConsumer_RepostDelete404AndSendError(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	store := newTestCardStore(t)
	_, err := store.UpsertCard(ctx, "k", cardwire.UpsertCardRequest{})
	assert.Error(t, err, "expected validation error on empty UpsertCardRequest")
	_, err = store.PatchStep(ctx, "k", "s", cardwire.PatchCardStepRequest{})
	assert.Error(t, err, "expected validation error on empty PatchCardStepRequest")

	bus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = bus.Close() })
	disc := &fakeDiscord{}
	consumer, err := NewConsumer(ConsumerConfig{Store: store, Bus: bus, Discord: disc})
	require.NoError(t, err, "NewConsumer default pace failed")
	consumer.pace = -1

	_, err = store.UpsertCard(ctx, "turn:repost404", cardwire.UpsertCardRequest{
		ChannelID:       "444",
		Header:          "### Repost",
		LegacyMessageID: "gone-msg",
	})
	require.NoError(t, err, "UpsertCard failed")
	_, err = store.RequestSink(ctx, "turn:repost404")
	require.NoError(t, err, "RequestSink failed")

	raw, err := json.Marshal(cardwire.CardSyncPoke{CardKey: "turn:repost404"})
	require.NoError(t, err, "marshal")

	// Delete returns 404 -> ignored, repost proceeds.
	disc.deleteErr = &discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusNotFound}}
	m1 := &fakeMsg{data: raw}
	err = consumer.handleMessage(ctx, m1)
	require.NoError(t, err, "repost with 404 delete = (err=%v, acked=%v)", err, m1.acked)
	require.True(t, m1.acked, "repost with 404 delete")

	// Send error during repost -> nacked.
	_, err = store.RequestSink(ctx, "turn:repost404")
	require.NoError(t, err, "second RequestSink failed")
	disc.deleteErr = nil
	disc.sendErr = errors.New("send failed")
	m2 := &fakeMsg{data: raw}
	err = consumer.handleMessage(ctx, m2)
	require.NoError(t, err, "repost with sendErr = (err=%v, nacked=%v)", err, m2.nacked)
	require.True(t, m2.nacked, "repost with sendErr")
}

type failingSubBus struct {
	pubsub.Bus

	err error
}

func (b *failingSubBus) Subscribe(_ context.Context, _, _ string, _ pubsub.Handler) (pubsub.Subscription, error) {
	return nil, b.err
}

type emptyIDDiscord struct {
	*fakeDiscord
}

func (*emptyIDDiscord) ChannelMessageSendIdempotent(_ string, _ *discordgo.MessageSend, _ string, _ bool, _ ...discordgo.RequestOption) (*discordgo.Message, error) {
	return &discordgo.Message{}, nil
}

func TestConsumer_EmptyMessageIDAndDelete500(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database, err := db.Open(pgtest.NewDSN(t))
	require.NoError(t, err, "open test db")
	t.Cleanup(func() { _ = database.Close() })
	store := NewSQLStore(database)
	bus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = bus.Close() })

	// Subscribe error path.
	badConsumer, err := NewConsumer(ConsumerConfig{
		Store:   store,
		Bus:     &failingSubBus{Bus: bus, err: errors.New("sub failed")},
		Discord: &fakeDiscord{},
	})
	require.NoError(t, err, "NewConsumer failed")
	err = badConsumer.Start(ctx)
	require.Error(t, err, "expected Start error when Subscribe fails")

	// Empty channel_id in DB -> terminal Ack.
	_, err = database.ExecContext(ctx, `INSERT INTO discord_cards (card_key, channel_id) VALUES ('turn:nochan', '')`)
	require.NoError(t, err, "insert empty channel card")
	disc := &fakeDiscord{}
	consumer, err := NewConsumer(ConsumerConfig{Store: store, Bus: bus, Discord: disc, ChannelPace: -1})
	require.NoError(t, err, "NewConsumer failed")
	mNoChan := &fakeMsg{data: []byte(`{"card_key":"turn:nochan"}`)}
	err = consumer.handleMessage(ctx, mNoChan)
	require.NoError(t, err, "empty channel = (err=%v, acked=%v)", err, mNoChan.acked)
	require.True(t, mNoChan.acked, "empty channel")

	// Delete 500 during sink repost -> retryable Nak.
	_, err = store.UpsertCard(ctx, "turn:del500", cardwire.UpsertCardRequest{
		ChannelID:       "123",
		Header:          "### Del 500",
		LegacyMessageID: "old-1",
	})
	require.NoError(t, err, "UpsertCard failed")
	_, err = store.RequestSink(ctx, "turn:del500")
	require.NoError(t, err, "RequestSink failed")
	disc.deleteErr = &discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusInternalServerError}}
	mDel500 := &fakeMsg{data: []byte(`{"card_key":"turn:del500"}`)}
	err = consumer.handleMessage(ctx, mDel500)
	require.NoError(t, err, "delete 500 = (err=%v, nacked=%v)", err, mDel500.nacked)
	require.True(t, mDel500.nacked, "delete 500")

	// Empty message ID returned by Discord send -> retryable Nak.
	emptyConsumer, err := NewConsumer(ConsumerConfig{Store: store, Bus: bus, Discord: &emptyIDDiscord{fakeDiscord: disc}, ChannelPace: -1})
	require.NoError(t, err, "NewConsumer emptyID failed")
	_, err = store.UpsertCard(ctx, "turn:emptyid", cardwire.UpsertCardRequest{ChannelID: "123", Header: "### Empty"})
	require.NoError(t, err, "UpsertCard failed")
	mEmptyID := &fakeMsg{data: []byte(`{"card_key":"turn:emptyid"}`)}
	err = emptyConsumer.handleMessage(ctx, mEmptyID)
	require.NoError(t, err, "empty msg id = (err=%v, nacked=%v)", err, mEmptyID.nacked)
	require.True(t, mEmptyID.nacked, "empty msg id")
}

func TestSQLStore_TriggerFailures(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database, err := db.Open(pgtest.NewDSN(t))
	require.NoError(t, err, "open test db")
	t.Cleanup(func() { _ = database.Close() })
	store := NewSQLStore(database)

	_, err = store.UpsertCard(ctx, "turn:trig", cardwire.UpsertCardRequest{
		ChannelID: "123",
		Steps:     []cardwire.UpsertCardStep{{StepKey: "s1", Label: "A"}},
	})
	require.NoError(t, err, "seed card")

	_, err = database.ExecContext(ctx, `
		CREATE FUNCTION fail_steps() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'sabotaged'; END $$;
		CREATE TRIGGER fail_steps_trig BEFORE INSERT OR UPDATE OR DELETE ON discord_card_steps
		FOR EACH ROW EXECUTE FUNCTION fail_steps();`)
	require.NoError(t, err, "install trigger")

	_, err = store.UpsertCard(ctx, "turn:trig", cardwire.UpsertCardRequest{
		ChannelID:    "123",
		ReplaceSteps: true,
	})
	assert.Error(t, err, "expected UpsertCard ReplaceSteps trigger error")
	_, err = store.UpsertCard(ctx, "turn:trig", cardwire.UpsertCardRequest{
		ChannelID: "123",
		Steps:     []cardwire.UpsertCardStep{{StepKey: "s2", Label: "B"}},
	})
	assert.Error(t, err, "expected UpsertCard step insert trigger error")
	lbl := "C"
	_, err = store.PatchStep(ctx, "turn:trig", "s1", cardwire.PatchCardStepRequest{Label: &lbl})
	assert.Error(t, err, "expected PatchStep trigger error")
}

func TestConsumer_SendAndEditAllowedMentionsAndSuppressNotifications(t *testing.T) {
	t.Parallel()
	store := newTestCardStore(t)
	ctx := context.Background()

	_, err := store.UpsertCard(ctx, "turn:mentions-1", cardwire.UpsertCardRequest{
		Agent:     "aerial",
		ChannelID: "ch-mentions",
		Header:    "### Mentions <@123>",
		Steps: []cardwire.UpsertCardStep{
			{StepKey: "prep:0", Position: 0, Stage: cardwire.CardStageInProgress, Label: "Ping @everyone"},
		},
	})
	require.NoError(t, err, "UpsertCard")

	disc := &fakeDiscord{}
	c := &Consumer{store: store, discord: disc}
	cardWithSteps, err := store.GetCardWithSteps(ctx, "turn:mentions-1")
	require.NoError(t, err, "GetCardWithSteps")
	comps := []discordgo.MessageComponent{&discordgo.TextDisplay{Content: "Ping @everyone"}}
	err = c.deliver(ctx, cardWithSteps.Card, comps, cardWithSteps.Card.RenderRequestedSeq)
	require.NoError(t, err, "deliver send")
	require.Len(t, disc.sends, 1, "expected 1 send")
	send := disc.sends[0]
	require.NotNil(t, send.AllowedMentions, "send AllowedMentions")
	require.NotNil(t, send.AllowedMentions.Parse, "send AllowedMentions")
	require.Empty(t, send.AllowedMentions.Parse, "send AllowedMentions")
	require.NotZero(t, send.Flags&discordgo.MessageFlagsSuppressNotifications, "send Flags")
	require.Len(t, disc.sendNonces, 1, "send nonce=(")
	require.Equal(t, cardSendNonce("turn:mentions-1", 0), disc.sendNonces[0], "send nonce=(")
	require.True(t, disc.sendEnforce[0], "send nonce=(")

	// Second deliver edits the created message and preserves empty AllowedMentions.
	cardWithSteps, err = store.GetCardWithSteps(ctx, "turn:mentions-1")
	require.NoError(t, err, "GetCardWithSteps after send")
	err = c.deliver(ctx, cardWithSteps.Card, comps, cardWithSteps.Card.RenderRequestedSeq)
	require.NoError(t, err, "deliver edit")
	require.Len(t, disc.edits, 2, "expected 2 edits (post-send + update)")
	edit := disc.edits[1]
	require.NotNil(t, edit.AllowedMentions, "edit AllowedMentions")
	require.NotNil(t, edit.AllowedMentions.Parse, "edit AllowedMentions")
	require.Empty(t, edit.AllowedMentions.Parse, "edit AllowedMentions")
}

func TestConsumerNameForAgent(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		agentName string
		want      string
	}{
		{name: "empty defaults to aerial", agentName: "", want: "eri-discord-cards-aerial"},
		{name: "default aerial", agentName: "aerial", want: "eri-discord-cards-aerial"},
		{name: "trimmed uppercase", agentName: " Miorine ", want: "eri-discord-cards-miorine"},
		{name: "invalid chars fall back to aerial", agentName: "bad!agent", want: "eri-discord-cards-aerial"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := ConsumerNameForAgent(tc.agentName)
			assert.Equal(t, tc.want, got, "ConsumerNameForAgent(%q) = %q, want %q", tc.agentName, got, tc.want)
		})
	}
}

func TestConsumer_MultiAgentIsolation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestCardStore(t)
	memBus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = memBus.Close() })

	discAerial := &fakeDiscord{onSend: make(chan struct{}, 2)}
	discMiorine := &fakeDiscord{onSend: make(chan struct{}, 2)}

	consAerial, err := NewConsumer(ConsumerConfig{
		Agent:             "aerial",
		Store:             store,
		Bus:               memBus,
		Discord:           discAerial,
		ChannelPace:       -1,
		ReconcileInterval: -1,
	})
	require.NoError(t, err, "NewConsumer(aerial)")
	consMiorine, err := NewConsumer(ConsumerConfig{
		Agent:             " Miorine ",
		Store:             store,
		Bus:               memBus,
		Discord:           discMiorine,
		ChannelPace:       -1,
		ReconcileInterval: -1,
	})
	require.NoError(t, err, "NewConsumer(miorine)")
	err = consAerial.Start(ctx)
	require.NoError(t, err, "Start(aerial)")
	t.Cleanup(func() { _ = consAerial.Stop() })
	err = consMiorine.Start(ctx)
	require.NoError(t, err, "Start(miorine)")
	t.Cleanup(func() { _ = consMiorine.Stop() })

	recAerial, err := store.UpsertCard(ctx, "turn:iso-aerial", cardwire.UpsertCardRequest{
		Agent:     "bad!agent",
		ChannelID: "101",
		Header:    "### Aerial Card",
	})
	require.NoError(t, err, "UpsertCard(aerial)")
	require.Equal(t, "aerial", recAerial.Agent, "UpsertCard invalid agent stored")

	recMiorine, err := store.UpsertCard(ctx, "turn:iso-miorine", cardwire.UpsertCardRequest{
		Agent:     " Miorine ",
		ChannelID: "202",
		Header:    "### Miorine Card",
	})
	require.NoError(t, err, "UpsertCard(miorine)")
	require.Equal(t, "miorine", recMiorine.Agent, "UpsertCard normalized agent stored")

	err = memBus.Publish(ctx, cardwire.CardSyncSubject(recAerial.Agent, recAerial.CardKey), "", cardwire.CardSyncPoke{CardKey: recAerial.CardKey, Agent: recAerial.Agent})
	require.NoError(t, err, "Publish(aerial)")
	err = memBus.Publish(ctx, cardwire.CardSyncSubject(recMiorine.Agent, recMiorine.CardKey), "", cardwire.CardSyncPoke{CardKey: recMiorine.CardKey, Agent: recMiorine.Agent})
	require.NoError(t, err, "Publish(miorine)")

	select {
	case <-discAerial.onSend:
	case <-time.After(3 * time.Second):
		require.FailNow(t, "timed out waiting for aerial card delivery")
	}
	select {
	case <-discMiorine.onSend:
	case <-time.After(3 * time.Second):
		require.FailNow(t, "timed out waiting for miorine card delivery")
	}

	assertSingleSendContains(t, discAerial, "### Aerial Card")
	assertSingleSendContains(t, discMiorine, "### Miorine Card")
}

func assertSingleSendContains(t *testing.T, disc *fakeDiscord, wantSubstr string) {
	t.Helper()
	disc.mu.Lock()
	defer disc.mu.Unlock()
	require.Len(t, disc.sends, 1, "sends")
	require.NotEmpty(t, disc.renderedText, "sends")
	require.Contains(t, disc.renderedText[0], wantSubstr, "sends")
}

func TestConsumer_AgentMismatchAck(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestCardStore(t)
	memBus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = memBus.Close() })
	disc := &fakeDiscord{}

	consAerial, err := NewConsumer(ConsumerConfig{
		Agent:       "aerial",
		Store:       store,
		Bus:         memBus,
		Discord:     disc,
		ChannelPace: -1,
	})
	require.NoError(t, err, "NewConsumer(aerial)")
	_, err = store.UpsertCard(ctx, "turn:mismatch-miorine", cardwire.UpsertCardRequest{
		Agent:     "miorine",
		ChannelID: "202",
		Header:    "### Miorine Card",
	})
	require.NoError(t, err, "UpsertCard")

	raw, err := json.Marshal(cardwire.CardSyncPoke{CardKey: "turn:mismatch-miorine", Agent: "miorine"})
	require.NoError(t, err, "marshal mismatch")
	msg := &fakeMsg{data: raw, subject: cardwire.CardSyncSubject("aerial", "turn:mismatch-miorine")}
	err = consAerial.handleMessage(ctx, msg)
	require.NoError(t, err, "handleMessage mismatch")
	require.True(t, msg.acked, "expected mismatched agent card to be acked")
	require.Empty(t, disc.sends, "sends after mismatch")
}

func jsonTestResponse(r *http.Request, status int, retryAfter, body string) *http.Response {
	hdr := make(http.Header)
	hdr.Set("Content-Type", "application/json")
	if retryAfter != "" {
		hdr.Set("Retry-After", retryAfter)
	}
	return &http.Response{
		StatusCode: status,
		Header:     hdr,
		Body:       io.NopCloser(strings.NewReader(body)),
		Request:    r,
	}
}

func newEmojiTestTransport(t *testing.T, emojiRateLimit bool, mu *sync.Mutex, sentPayload *string) http.RoundTripper {
	t.Helper()
	return roundTripFunc(func(r *http.Request) (*http.Response, error) {
		path := r.URL.Path
		switch {
		case strings.HasSuffix(path, "/applications/@me"):
			if emojiRateLimit {
				return jsonTestResponse(r, http.StatusTooManyRequests, "2.5", `{"message":"You are being rate limited.","retry_after":2.5,"global":false}`), nil
			}
			return jsonTestResponse(r, http.StatusOK, "", `{"id":"app-123","name":"aerial"}`), nil
		case strings.HasSuffix(path, "/applications/app-123/emojis"):
			return jsonTestResponse(r, http.StatusOK, "", `{"items":[
				{"id":"e1","name":"ae_done_v4"},
				{"id":"e2","name":"ae_active_v4"},
				{"id":"e3","name":"ae_pr_v4"},
				{"id":"e4","name":"ae_deploy_v4"},
				{"id":"e5","name":"ae_failed_v4"},
				{"id":"e6","name":"ae_cancelled_v4"},
				{"id":"e7","name":"ae_queued_v4"}
			]}`), nil
		case (r.Method == http.MethodPost || r.Method == http.MethodPatch) && strings.Contains(path, "/messages"):
			bodyBytes, readErr := io.ReadAll(r.Body)
			assert.NoError(t, readErr, "io.ReadAll(%s)", r.Method)
			mu.Lock()
			*sentPayload = string(bodyBytes)
			mu.Unlock()
			return jsonTestResponse(r, http.StatusOK, "", `{"id":"msg-emoji-1"}`), nil
		default:
			return jsonTestResponse(r, http.StatusNotFound, "", `{"message":"not found"}`), nil
		}
	})
}

func TestConsumer_ApplicationEmojiInjectionAnd429Fallback(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		emojiRateLimit bool
		wantSubstrings []string
	}{
		{
			name:           "CustomEmojisResolved",
			emojiRateLimit: false,
			wantSubstrings: []string{"## Emoji Card", "<:ae_done_v4:e1> Step 1", "<:ae_active_v4:e2> **Step 2**"},
		},
		{
			name:           "Emoji429FastUnicodeFallback",
			emojiRateLimit: true,
			wantSubstrings: []string{"## Emoji Card", "✓ Step 1", "▸ **Step 2**"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			store := newTestCardStore(t)
			bus := pubsubtest.NewMemoryBus()
			t.Cleanup(func() { _ = bus.Close() })

			var mu sync.Mutex
			var sentPayload string

			dg, err := discordgo.New("Bot test-token")
			require.NoError(t, err, "discordgo.New")
			dg.Client = &http.Client{
				Transport: newEmojiTestTransport(t, tc.emojiRateLimit, &mu, &sentPayload),
			}

			consumer, err := NewConsumer(ConsumerConfig{
				Agent:       "aerial",
				Store:       store,
				Bus:         bus,
				Discord:     NewSessionClient(dg),
				EmojiCache:  progresscard.NewEmojiCache(),
				ChannelPace: -1,
			})
			require.NoError(t, err, "NewConsumer failed")

			cardKey := "turn:emoji-" + tc.name
			_, upsertErr := store.UpsertCard(ctx, cardKey, cardwire.UpsertCardRequest{
				Agent:     "aerial",
				ChannelID: "ch-emoji",
				Header:    "## Emoji Card",
				Steps: []cardwire.UpsertCardStep{
					{StepKey: "s1", Position: 1, Stage: cardwire.CardStageDone, Label: "Step 1"},
					{StepKey: "s2", Position: 2, Stage: cardwire.CardStageInProgress, Label: "Step 2"},
				},
			})
			require.NoError(t, upsertErr, "UpsertCard failed")

			raw, err := json.Marshal(cardwire.CardSyncPoke{CardKey: cardKey, Agent: "aerial"})
			require.NoError(t, err, "marshal poke")
			msg := &fakeMsg{data: raw, subject: cardwire.CardSyncSubject("aerial", cardKey)}
			start := time.Now()
			handleErr := consumer.handleMessage(ctx, msg)
			require.NoError(t, handleErr, "handleMessage failed")
			elapsed := time.Since(start)
			require.Less(t, elapsed, 1*time.Second, "handleMessage blocked for")
			require.True(t, msg.acked, "expected message to be acked")

			mu.Lock()
			got := strings.NewReplacer(`\u003c`, "<", `\u003e`, ">").Replace(sentPayload)
			mu.Unlock()
			for _, want := range tc.wantSubstrings {
				assert.Contains(t, got, want, "rendered payload missing")
			}
		})
	}
}

func TestSessionClient_ApplicationErrors(t *testing.T) {
	t.Parallel()

	_, err := (&sessionClient{}).Application("@me")
	assert.Error(t, err, "expected error for nil discordgo session")

	dg, err := discordgo.New("Bot test-token")
	require.NoError(t, err, "discordgo.New")
	dg.Client = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return jsonTestResponse(r, http.StatusOK, "", `{invalid`), nil
		}),
	}
	sc := &sessionClient{Session: dg}
	_, err = sc.Application("@me")
	assert.Error(t, err, "expected JSON unmarshal error from Application")
}

func TestConsumer_StartPrewarmsEmojisAndStopCancelsCleanly(t *testing.T) {
	t.Parallel()

	t.Run("PrewarmsOnStart", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		store := newTestCardStore(t)
		bus := pubsubtest.NewMemoryBus()
		t.Cleanup(func() { _ = bus.Close() })

		var mu sync.Mutex
		var sentPayload string
		dg, err := discordgo.New("Bot test-token")
		require.NoError(t, err)
		dg.Client = &http.Client{
			Transport: newEmojiTestTransport(t, false, &mu, &sentPayload),
		}

		cache := progresscard.NewEmojiCache()
		consumer, err := NewConsumer(ConsumerConfig{
			Agent:       "aerial",
			Store:       store,
			Bus:         bus,
			Discord:     NewSessionClient(dg),
			EmojiCache:  cache,
			ChannelPace: -1,
		})
		require.NoError(t, err)

		require.NoError(t, consumer.Start(ctx))
		t.Cleanup(func() { _ = consumer.Stop() })

		require.Eventually(t, func() bool {
			set := cache.Resolve(ctx, "aerial", dg)
			return set != nil && set.Glyph(progresscard.BadgeDone) == "<:ae_done_v4:e1>"
		}, 2*time.Second, 10*time.Millisecond)
	})

	t.Run("StopCancelsInFlightWarmup", func(t *testing.T) {
		t.Parallel()
		ctx := context.Background()
		store := newTestCardStore(t)
		bus := pubsubtest.NewMemoryBus()
		t.Cleanup(func() { _ = bus.Close() })

		warmupEntered := make(chan struct{})
		warmupCancelled := make(chan struct{})

		dg, err := discordgo.New("Bot test-token")
		require.NoError(t, err)
		dg.Client = &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if strings.HasSuffix(r.URL.Path, "/applications/@me") {
					return jsonTestResponse(r, http.StatusOK, "", `{"id":"app-cancel"}`), nil
				}
				close(warmupEntered)
				<-r.Context().Done()
				close(warmupCancelled)
				return nil, r.Context().Err()
			}),
		}

		consumer, err := NewConsumer(ConsumerConfig{
			Agent:       "aerial",
			Store:       store,
			Bus:         bus,
			Discord:     NewSessionClient(dg),
			EmojiCache:  progresscard.NewEmojiCache(),
			ChannelPace: -1,
		})
		require.NoError(t, err)

		require.NoError(t, consumer.Start(ctx))
		select {
		case <-warmupEntered:
		case <-time.After(2 * time.Second):
			require.Fail(t, "timed out waiting for async emoji warmup to start")
		}

		require.NoError(t, consumer.Stop())
		select {
		case <-warmupCancelled:
		case <-time.After(2 * time.Second):
			require.Fail(t, "expected Stop to cancel in-flight emoji warmup")
		}
	})
}
