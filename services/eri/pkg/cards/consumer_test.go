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

	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/pgtest"
	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/services/eri/pkg/db"
)

func TestMain(m *testing.M) {
	os.Exit(pgtest.Main(m))
}

func newTestCardStore(t *testing.T) *SQLStore {
	t.Helper()
	database, err := db.Open(pgtest.NewDSN(t))
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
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
func (*fakeMsg) Snooze(time.Duration) error           { return nil }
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
	if err != nil {
		t.Fatalf("UpsertCard failed: %v", err)
	}
	if rec.MessageID != "legacy-42" {
		t.Fatalf("MessageID = %q, want legacy-42", rec.MessageID)
	}

	// Second upsert with a different LegacyMessageID must not overwrite an existing message_id.
	rec2, err := store.UpsertCard(ctx, "turn:t1", cardwire.UpsertCardRequest{
		ChannelID:       "111222333",
		Header:          "### Progress Updated",
		LegacyMessageID: "legacy-99",
	})
	if err != nil {
		t.Fatalf("second UpsertCard failed: %v", err)
	}
	if rec2.MessageID != "legacy-42" {
		t.Fatalf("MessageID = %q, want preserved legacy-42", rec2.MessageID)
	}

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
		if err != nil {
			t.Fatalf("concurrent PatchStep failed: %v", err)
		}
	}

	bundle, err := store.GetCardWithSteps(ctx, "turn:t1")
	if err != nil {
		t.Fatalf("GetCardWithSteps failed: %v", err)
	}
	if len(bundle.Steps) != 2 {
		t.Fatalf("len(Steps) = %d, want 2", len(bundle.Steps))
	}
	if bundle.Steps[0].ProseLine != "Reading schema" || bundle.Steps[0].ToolLine != "read_file schema.sql" {
		t.Fatalf("step 0 lines = (%q, %q), want (Reading schema, read_file schema.sql)", bundle.Steps[0].ProseLine, bundle.Steps[0].ToolLine)
	}
	if bundle.Steps[1].Stage != "in_progress" || bundle.Steps[1].ProseLine != "Writing consumer" {
		t.Fatalf("step 1 = (%q, %q), want (in_progress, Writing consumer)", bundle.Steps[1].Stage, bundle.Steps[1].ProseLine)
	}
}

func TestConsumer_DualLineRenderAndSinkRepost(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestCardStore(t)
	bus := pubsub.NewMemoryBus()
	t.Cleanup(func() { _ = bus.Close() })
	disc := &fakeDiscord{}

	consumer, err := NewConsumer(ConsumerConfig{
		Store:       store,
		Bus:         bus,
		Discord:     disc,
		ChannelPace: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewConsumer failed: %v", err)
	}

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
	if err != nil {
		t.Fatalf("UpsertCard failed: %v", err)
	}

	raw, err := json.Marshal(cardwire.CardSyncPoke{CardKey: "build:b1"})
	if err != nil {
		t.Fatalf("marshal poke: %v", err)
	}
	msg := &fakeMsg{data: raw, subject: cardwire.CardSyncSubject("aerial", "build:b1")}
	if handleErr := consumer.handleMessage(ctx, msg); handleErr != nil {
		t.Fatalf("handleMessage create failed: %v", handleErr)
	}
	if !msg.acked {
		t.Fatal("expected initial delivery to be acked")
	}
	if len(disc.sends) != 1 {
		t.Fatalf("sends = %d, want 1", len(disc.sends))
	}
	rendered := disc.renderedText[0]
	proseIdx := strings.Index(rendered, "-# Updating schema and consumer")
	toolIdx := strings.Index(rendered, "-# go test ./services/eri/pkg/cards/...")
	if proseIdx < 0 || toolIdx < 0 || proseIdx >= toolIdx {
		t.Fatalf("expected prose_line before tool_line in rendered card, got:\n%s", rendered)
	}

	// Request sink -> consumer must delete old message and re-post.
	if _, sinkErr := store.RequestSink(ctx, "build:b1"); sinkErr != nil {
		t.Fatalf("RequestSink failed: %v", sinkErr)
	}
	msg2 := &fakeMsg{data: raw, subject: cardwire.CardSyncSubject("aerial", "build:b1")}
	if handleErr := consumer.handleMessage(ctx, msg2); handleErr != nil {
		t.Fatalf("handleMessage sink repost failed: %v", handleErr)
	}
	if !msg2.acked {
		t.Fatal("expected sink repost to be acked")
	}
	if len(disc.deletes) != 1 || disc.deletes[0] != "msg-1" {
		t.Fatalf("deletes = %v, want [msg-1]", disc.deletes)
	}
	if len(disc.sends) != 2 {
		t.Fatalf("sends = %d, want 2", len(disc.sends))
	}

	bundle, err := store.GetCardWithSteps(ctx, "build:b1")
	if err != nil {
		t.Fatalf("GetCardWithSteps failed: %v", err)
	}
	if bundle.Card.MessageID != "msg-2" || bundle.Card.SinkAppliedSeq != 1 {
		t.Fatalf("card after sink = (msg=%q, applied=%d), want (msg-2, 1)", bundle.Card.MessageID, bundle.Card.SinkAppliedSeq)
	}
}

func TestConsumer_429RateLimitAnd404Recovery(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestCardStore(t)
	bus := pubsub.NewMemoryBus()
	t.Cleanup(func() { _ = bus.Close() })
	disc := &fakeDiscord{}

	consumer, err := NewConsumer(ConsumerConfig{
		Store:       store,
		Bus:         bus,
		Discord:     disc,
		ChannelPace: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewConsumer failed: %v", err)
	}

	_, err = store.UpsertCard(ctx, "turn:errtest", cardwire.UpsertCardRequest{
		ChannelID:       "888",
		Header:          "### Error handling",
		LegacyMessageID: "stale-msg",
	})
	if err != nil {
		t.Fatalf("UpsertCard failed: %v", err)
	}

	raw, err := json.Marshal(cardwire.CardSyncPoke{CardKey: "turn:errtest"})
	if err != nil {
		t.Fatalf("marshal poke: %v", err)
	}

	// 1. Discord 404 Unknown Message -> clear message_id and re-create once.
	disc.editErrs = []error{
		&discordgo.RESTError{
			Response: &http.Response{StatusCode: http.StatusNotFound},
			Message:  &discordgo.APIErrorMessage{Code: discordUnknownMsgID, Message: "Unknown Message"},
		},
	}
	msg404 := &fakeMsg{data: raw, subject: cardwire.CardSyncSubject("aerial", "turn:errtest")}
	if handleErr := consumer.handleMessage(ctx, msg404); handleErr != nil {
		t.Fatalf("handleMessage 404 recovery failed: %v", handleErr)
	}
	if !msg404.acked {
		t.Fatal("expected 404 recovery to ack")
	}
	if len(disc.sends) != 1 {
		t.Fatalf("sends = %d, want 1 recreated message", len(disc.sends))
	}
	if disc.sendNonces[0] != cardSendNonce("turn:errtest", 1) {
		t.Fatalf("404 recovery nonce = %q, want %q (bumped generation)", disc.sendNonces[0], cardSendNonce("turn:errtest", 1))
	}
	bundle, err := store.GetCardWithSteps(ctx, "turn:errtest")
	if err != nil {
		t.Fatalf("GetCardWithSteps failed: %v", err)
	}
	if bundle.Card.MessageID != "msg-1" || bundle.Card.SinkRequestedSeq != 1 || bundle.Card.SinkAppliedSeq != 1 {
		t.Fatalf("recovered card = (msg=%q, req=%d, applied=%d), want (msg-1, 1, 1)",
			bundle.Card.MessageID, bundle.Card.SinkRequestedSeq, bundle.Card.SinkAppliedSeq)
	}

	// 3. Terminal 400 Bad Request -> Ack without retry.
	disc.editErrs = []error{
		&discordgo.RESTError{
			Response: &http.Response{StatusCode: http.StatusBadRequest},
		},
	}
	msg400 := &fakeMsg{data: raw, subject: cardwire.CardSyncSubject("aerial", "turn:errtest")}
	if err := consumer.handleMessage(ctx, msg400); err != nil {
		t.Fatalf("handleMessage 400 failed: %v", err)
	}
	if !msg400.acked || msg400.nacked {
		t.Fatalf("400 outcome = (acked=%v, nacked=%v), want (true, false)", msg400.acked, msg400.nacked)
	}

	// 4. Generic network error -> retryable NakWithDelay.
	disc.editErrs = []error{errors.New("connection reset by peer")}
	msgNet := &fakeMsg{data: raw, subject: cardwire.CardSyncSubject("aerial", "turn:errtest")}
	if err := consumer.handleMessage(ctx, msgNet); err != nil {
		t.Fatalf("handleMessage network err failed: %v", err)
	}
	if !msgNet.nacked {
		t.Fatal("expected network error to nak")
	}
}

func TestSQLStore_ReplaceStepsUpsertStepAndErrors(t *testing.T) {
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
	if err != nil {
		t.Fatalf("UpsertCard failed: %v", err)
	}

	// ReplaceSteps removes old steps a and b, leaving only c, and omitting CompletedAt reopens the card.
	_, err = store.UpsertCard(ctx, "turn:replace", cardwire.UpsertCardRequest{
		ChannelID:    "777",
		Header:       "### Replace 2",
		ReplaceSteps: true,
		Steps: []cardwire.UpsertCardStep{
			{StepKey: "c", Position: 0, Label: "Only C"},
		},
	})
	if err != nil {
		t.Fatalf("UpsertCard ReplaceSteps failed: %v", err)
	}
	bundle, err := store.GetCardWithSteps(ctx, "turn:replace")
	if err != nil {
		t.Fatalf("GetCardWithSteps failed: %v", err)
	}
	if len(bundle.Steps) != 1 || bundle.Steps[0].StepKey != "c" {
		t.Fatalf("steps after replace = %+v, want only c", bundle.Steps)
	}
	if bundle.Card.CompletedAt != nil {
		t.Fatalf("CompletedAt after reopening PUT = %v, want nil", bundle.Card.CompletedAt)
	}
	if bundle.Card.StartedAt == nil {
		t.Fatal("StartedAt should be preserved across reopening PUT")
	}
	if rendered := extractContainerText(RenderBundle(bundle, now)); strings.Contains(rendered, "Duration ") {
		t.Fatalf("reopened card should not render finalized Duration footer, got:\n%s", rendered)
	}

	// UpsertStep adds d without touching c.
	if _, upsertErr := store.UpsertStep(ctx, "turn:replace", "d", cardwire.UpsertCardStepRequest{
		Position:  10,
		Stage:     "done",
		Badge:     "🚀",
		Tag:       "c1",
		Label:     "Step D",
		LinkLabel: "PR #1",
		LinkURL:   "https://github.com/azylman/aerial/pull/1",
	}); upsertErr != nil {
		t.Fatalf("UpsertStep failed: %v", upsertErr)
	}
	assertStepFields(t, store, "turn:replace", "d", 10, "done", "🚀", "c1", "Step D", "PR #1", "https://github.com/azylman/aerial/pull/1", false)

	// PatchStep updates all optional fields on d.
	pos := 11
	stage := "failed"
	badge := "🔥"
	tag := "c2"
	label := "Step D2"
	linkLabel := "PR #2"
	linkURL := "https://github.com/azylman/aerial/pull/2"
	if _, patchErr := store.PatchStep(ctx, "turn:replace", "d", cardwire.PatchCardStepRequest{
		Position:    &pos,
		Stage:       &stage,
		Badge:       &badge,
		Tag:         &tag,
		Label:       &label,
		LinkLabel:   &linkLabel,
		LinkURL:     &linkURL,
		StartedAt:   &now,
		CompletedAt: &now,
	}); patchErr != nil {
		t.Fatalf("PatchStep failed: %v", patchErr)
	}
	assertStepFields(t, store, "turn:replace", "d", 11, "failed", "🔥", "c2", "Step D2", "PR #2", "https://github.com/azylman/aerial/pull/2", true)

	// Missing card/step errors.
	if _, err := store.UpsertStep(ctx, "missing", "s", cardwire.UpsertCardStepRequest{}); !errors.Is(err, ErrCardNotFound) {
		t.Fatalf("UpsertStep missing card err = %v, want ErrCardNotFound", err)
	}
	if _, err := store.PatchStep(ctx, "missing", "s", cardwire.PatchCardStepRequest{Label: &label}); !errors.Is(err, ErrCardNotFound) {
		t.Fatalf("PatchStep missing card err = %v, want ErrCardNotFound", err)
	}
	if _, err := store.PatchStep(ctx, "turn:replace", "missing", cardwire.PatchCardStepRequest{Label: &label}); !errors.Is(err, ErrStepNotFound) {
		t.Fatalf("PatchStep missing step err = %v, want ErrStepNotFound", err)
	}
	if _, err := store.RequestSink(ctx, "missing"); !errors.Is(err, ErrCardNotFound) {
		t.Fatalf("RequestSink missing err = %v, want ErrCardNotFound", err)
	}
	if _, err := store.GetCardWithSteps(ctx, "missing"); !errors.Is(err, ErrCardNotFound) {
		t.Fatalf("GetCardWithSteps missing err = %v, want ErrCardNotFound", err)
	}
}

func assertStepFields(t *testing.T, store *SQLStore, cardKey, stepKey string, pos int, stage, badge, tag, label, linkLabel, linkURL string, wantTimestamps bool) {
	t.Helper()
	bundle, err := store.GetCardWithSteps(context.Background(), cardKey)
	if err != nil {
		t.Fatalf("GetCardWithSteps(%s): %v", cardKey, err)
	}
	for _, st := range bundle.Steps {
		if st.StepKey != stepKey {
			continue
		}
		if st.Position != pos || st.Stage != stage || st.Badge != badge || st.Tag != tag || st.Label != label || st.LinkLabel != linkLabel || st.LinkURL != linkURL {
			t.Fatalf("step %s persisted = %+v", stepKey, st)
		}
		if wantTimestamps && (st.StartedAt == nil || st.CompletedAt == nil) {
			t.Fatalf("step %s missing timestamps: %+v", stepKey, st)
		}
		return
	}
	t.Fatalf("step %s not found in %+v", stepKey, bundle.Steps)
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
	memBus := pubsub.NewMemoryBus()
	t.Cleanup(func() { _ = memBus.Close() })
	recBus := &recordingBus{Bus: memBus}
	disc := &fakeDiscord{onSend: make(chan struct{}, 1)}

	if _, err := NewConsumer(ConsumerConfig{}); err == nil {
		t.Fatal("expected error for missing store")
	}
	if _, err := NewConsumer(ConsumerConfig{Store: store}); err == nil {
		t.Fatal("expected error for missing bus")
	}
	if _, err := NewConsumer(ConsumerConfig{Store: store, Bus: recBus}); err == nil {
		t.Fatal("expected error for missing discord")
	}

	consumer, err := NewConsumer(ConsumerConfig{
		Store:       store,
		Bus:         recBus,
		Discord:     disc,
		ChannelPace: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewConsumer failed: %v", err)
	}
	if err := consumer.Start(ctx); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	// Idempotent second Start must not create a second subscription.
	if err := consumer.Start(ctx); err != nil {
		t.Fatalf("second Start failed: %v", err)
	}
	recBus.mu.Lock()
	subCount, gotSubj, gotDur := recBus.subCount, recBus.lastSubject, recBus.lastDurable
	recBus.mu.Unlock()
	wantWildcard := cardwire.CardSyncWildcard("aerial")
	wantDurable := ConsumerNameForAgent("aerial")
	if subCount != 1 || gotSubj != wantWildcard || gotDur != wantDurable {
		t.Fatalf("subscribe = (count=%d, subj=%q, durable=%q), want (1, %q, %q)", subCount, gotSubj, gotDur, wantWildcard, wantDurable)
	}

	// Publish a card poke through the bus and confirm end-to-end delivery.
	if _, err := store.UpsertCard(ctx, "turn:live", cardwire.UpsertCardRequest{
		ChannelID: "321",
		Header:    "### Live Poke",
	}); err != nil {
		t.Fatalf("UpsertCard failed: %v", err)
	}
	if err := recBus.Publish(ctx, cardwire.CardSyncSubject("aerial", "turn:live"), "", cardwire.CardSyncPoke{CardKey: "turn:live"}); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	select {
	case <-disc.onSend:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for consumer delivery via MemoryBus")
	}

	if err := consumer.Stop(); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
	if err := consumer.Stop(); err != nil {
		t.Fatalf("second Stop failed: %v", err)
	}
	recBus.mu.Lock()
	unsubCount := recBus.unsubCount
	recBus.mu.Unlock()
	if unsubCount != 1 {
		t.Fatalf("unsubCount = %d, want 1", unsubCount)
	}
}

func TestConsumer_TerminalPokeInputs(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestCardStore(t)
	bus := pubsub.NewMemoryBus()
	t.Cleanup(func() { _ = bus.Close() })
	consumer, err := NewConsumer(ConsumerConfig{Store: store, Bus: bus, Discord: &fakeDiscord{}, ChannelPace: -1})
	if err != nil {
		t.Fatalf("NewConsumer failed: %v", err)
	}

	// Invalid JSON -> Ack.
	badJSON := &fakeMsg{data: []byte("{invalid")}
	if err := consumer.handleMessage(ctx, badJSON); err != nil || !badJSON.acked {
		t.Fatalf("invalid json = (err=%v, acked=%v), want (nil, true)", err, badJSON.acked)
	}
	// Empty card_key -> Ack.
	emptyKey := &fakeMsg{data: []byte(`{"card_key":""}`)}
	if err := consumer.handleMessage(ctx, emptyKey); err != nil || !emptyKey.acked {
		t.Fatalf("empty key = (err=%v, acked=%v), want (nil, true)", err, emptyKey.acked)
	}
	// Missing card -> Ack.
	missing := &fakeMsg{data: []byte(`{"card_key":"turn:does-not-exist"}`)}
	if err := consumer.handleMessage(ctx, missing); err != nil || !missing.acked {
		t.Fatalf("missing card = (err=%v, acked=%v), want (nil, true)", err, missing.acked)
	}
}

func TestConsumer_EditHappyPath5xxAndClosedDB(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database, err := db.Open(pgtest.NewDSN(t))
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	store := NewSQLStore(database)
	bus := pubsub.NewMemoryBus()
	t.Cleanup(func() { _ = bus.Close() })
	disc := &fakeDiscord{}

	consumer, err := NewConsumer(ConsumerConfig{
		Store:       store,
		Bus:         bus,
		Discord:     disc,
		ChannelPace: 5 * time.Millisecond,
	})
	if err != nil {
		t.Fatalf("NewConsumer failed: %v", err)
	}

	_, err = store.UpsertCard(ctx, "turn:edit", cardwire.UpsertCardRequest{
		ChannelID:       "555",
		Header:          "### Edit",
		LegacyMessageID: "existing-1",
	})
	if err != nil {
		t.Fatalf("UpsertCard failed: %v", err)
	}
	raw, err := json.Marshal(cardwire.CardSyncPoke{CardKey: "turn:edit"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	// Edit happy path (also exercises waitChannelPace on second call).
	m1 := &fakeMsg{data: raw}
	if handleErr := consumer.handleMessage(ctx, m1); handleErr != nil || !m1.acked {
		t.Fatalf("edit happy path = (err=%v, acked=%v)", handleErr, m1.acked)
	}
	if len(disc.sends) != 0 {
		t.Fatalf("sends after edit happy path = %d, want 0", len(disc.sends))
	}
	if len(disc.edits) != 1 {
		t.Fatalf("edits after edit happy path = %d, want 1", len(disc.edits))
	}
	gotEdit := disc.edits[0]
	if gotEdit.ID != "existing-1" || gotEdit.Channel != "555" || gotEdit.Flags != discordgo.MessageFlagsIsComponentsV2 {
		t.Fatalf("edit = (ID=%q, Channel=%q, Flags=%d), want (existing-1, 555, %d)", gotEdit.ID, gotEdit.Channel, gotEdit.Flags, discordgo.MessageFlagsIsComponentsV2)
	}
	if gotEdit.Components == nil || !strings.Contains(extractContainerText(*gotEdit.Components), "### Edit") {
		t.Fatalf("edit components missing card header: %+v", gotEdit.Components)
	}

	// 500 Internal Server Error -> NakWithDelay.
	disc.editErrs = []error{
		&discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusInternalServerError}},
	}
	m500 := &fakeMsg{data: raw, numDelivered: 2}
	if handleErr := consumer.handleMessage(ctx, m500); handleErr != nil || !m500.nacked {
		t.Fatalf("500 outcome = (err=%v, nacked=%v)", handleErr, m500.nacked)
	}

	// Canceled context during waitChannelPace -> NakWithDelay.
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	mCancel := &fakeMsg{data: raw}
	if handleErr := consumer.handleMessage(canceledCtx, mCancel); handleErr != nil || !mCancel.nacked {
		t.Fatalf("canceled pace = (err=%v, nacked=%v)", handleErr, mCancel.nacked)
	}

	// Closed DB exercises transient DB error paths.
	_ = database.Close()
	mDBErr := &fakeMsg{data: raw}
	if handleErr := consumer.handleMessage(ctx, mDBErr); handleErr != nil || !mDBErr.nacked {
		t.Fatalf("closed db outcome = (err=%v, nacked=%v)", handleErr, mDBErr.nacked)
	}
}

func TestSQLStore_ValidationAndClosedDBErrors(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database, err := db.Open(pgtest.NewDSN(t))
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	store := NewSQLStore(database)

	if _, valErr := store.UpsertCard(ctx, "", cardwire.UpsertCardRequest{ChannelID: "1"}); valErr == nil {
		t.Error("expected error for empty card_key")
	}
	if _, valErr := store.UpsertStep(ctx, "", "", cardwire.UpsertCardStepRequest{}); valErr == nil {
		t.Error("expected error for empty card/step key")
	}
	if _, valErr := store.PatchStep(ctx, "", "", cardwire.PatchCardStepRequest{}); valErr == nil {
		t.Error("expected error for empty card/step key")
	}
	if _, valErr := store.RequestSink(ctx, ""); valErr == nil {
		t.Error("expected error for empty card_key")
	}
	if _, valErr := store.GetCardWithSteps(ctx, ""); !errors.Is(valErr, ErrCardNotFound) {
		t.Errorf("GetCardWithSteps empty = %v, want ErrCardNotFound", valErr)
	}

	_ = database.Close()
	label := "x"
	if _, dbErr := store.UpsertCard(ctx, "k", cardwire.UpsertCardRequest{ChannelID: "1"}); dbErr == nil {
		t.Error("expected UpsertCard error on closed db")
	}
	if _, dbErr := store.UpsertStep(ctx, "k", "s", cardwire.UpsertCardStepRequest{}); dbErr == nil {
		t.Error("expected UpsertStep error on closed db")
	}
	if _, dbErr := store.PatchStep(ctx, "k", "s", cardwire.PatchCardStepRequest{Label: &label}); dbErr == nil {
		t.Error("expected PatchStep error on closed db")
	}
	if _, dbErr := store.RequestSink(ctx, "k"); dbErr == nil {
		t.Error("expected RequestSink error on closed db")
	}
	if _, _, dbErr := store.RequestSinkIfSeq(ctx, "k", 0); dbErr == nil {
		t.Error("expected RequestSinkIfSeq error on closed db")
	}
	if dbErr := store.RecordDelivery(ctx, "k", "m", 1); dbErr == nil {
		t.Error("expected RecordDelivery error on closed db")
	}
	if _, _, dbErr := store.ClearMessageID(ctx, "k", "m"); dbErr == nil {
		t.Error("expected ClearMessageID error on closed db")
	}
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
	if len(comps) != 1 {
		t.Fatalf("RenderBundle len = %d, want 1", len(comps))
	}
	// Step 1 has LinkURL with blank LinkLabel -> fallback button label "Open".
	container, ok := comps[0].(*discordgo.Container)
	if !ok {
		t.Fatalf("expected *discordgo.Container, got %T", comps[0])
	}
	var foundFallback bool
	for _, c := range container.Components {
		if sec, ok := c.(*discordgo.Section); ok {
			if btn, ok := sec.Accessory.(*discordgo.Button); ok && btn.URL == "https://example.com/pr/1" && btn.Label == "Open" {
				foundFallback = true
			}
		}
	}
	if !foundFallback {
		t.Fatal("expected link step with blank LinkLabel to render button with fallback label \"Open\"")
	}
	rendered := extractContainerText(comps)
	for _, want := range []string{"✓ A", "▸ **B**", "✕ **C**", "○ D"} {
		if !strings.Contains(rendered, want) {
			t.Errorf("rendered bundle missing stage marker %q; got:\n%s", want, rendered)
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestConsumer_RealDiscordSession429ReturnsPromptlyWithNakDelay(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestCardStore(t)
	bus := pubsub.NewMemoryBus()
	t.Cleanup(func() { _ = bus.Close() })

	dg, err := discordgo.New("Bot test-token")
	if err != nil {
		t.Fatalf("discordgo.New: %v", err)
	}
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
	if err != nil {
		t.Fatalf("NewConsumer failed: %v", err)
	}
	if _, upsertErr := store.UpsertCard(ctx, "turn:rl", cardwire.UpsertCardRequest{
		ChannelID: "429000",
		Header:    "### Rate Limit",
	}); upsertErr != nil {
		t.Fatalf("UpsertCard failed: %v", upsertErr)
	}
	raw, err := json.Marshal(cardwire.CardSyncPoke{CardKey: "turn:rl"})
	if err != nil {
		t.Fatalf("marshal poke: %v", err)
	}
	msg := &fakeMsg{data: raw, subject: cardwire.CardSyncSubject("aerial", "turn:rl")}
	start := time.Now()
	if handleErr := consumer.handleMessage(ctx, msg); handleErr != nil {
		t.Fatalf("handleMessage failed: %v", handleErr)
	}
	elapsed := time.Since(start)
	if elapsed >= 1*time.Second {
		t.Fatalf("handleMessage blocked for %v on 429; expected prompt return without internal retry sleep", elapsed)
	}
	if !msg.nacked || msg.nakDelay != 2500*time.Millisecond {
		t.Fatalf("real session 429 outcome = (nacked=%v, delay=%v), want (true, 2.5s)", msg.nacked, msg.nakDelay)
	}
}

func TestConsumer_RepostDelete404AndSendError(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	store := newTestCardStore(t)
	if _, err := store.UpsertCard(ctx, "k", cardwire.UpsertCardRequest{}); err == nil {
		t.Error("expected validation error on empty UpsertCardRequest")
	}
	if _, err := store.UpsertStep(ctx, "k", "s", cardwire.UpsertCardStepRequest{Stage: "bogus"}); err == nil {
		t.Error("expected validation error on invalid UpsertCardStepRequest")
	}
	if _, err := store.PatchStep(ctx, "k", "s", cardwire.PatchCardStepRequest{}); err == nil {
		t.Error("expected validation error on empty PatchCardStepRequest")
	}

	bus := pubsub.NewMemoryBus()
	t.Cleanup(func() { _ = bus.Close() })
	disc := &fakeDiscord{}
	consumer, err := NewConsumer(ConsumerConfig{Store: store, Bus: bus, Discord: disc})
	if err != nil {
		t.Fatalf("NewConsumer default pace failed: %v", err)
	}
	consumer.pace = -1

	_, err = store.UpsertCard(ctx, "turn:repost404", cardwire.UpsertCardRequest{
		ChannelID:       "444",
		Header:          "### Repost",
		LegacyMessageID: "gone-msg",
	})
	if err != nil {
		t.Fatalf("UpsertCard failed: %v", err)
	}
	if _, err = store.RequestSink(ctx, "turn:repost404"); err != nil {
		t.Fatalf("RequestSink failed: %v", err)
	}

	raw, err := json.Marshal(cardwire.CardSyncPoke{CardKey: "turn:repost404"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	// Delete returns 404 -> ignored, repost proceeds.
	disc.deleteErr = &discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusNotFound}}
	m1 := &fakeMsg{data: raw}
	if err = consumer.handleMessage(ctx, m1); err != nil || !m1.acked {
		t.Fatalf("repost with 404 delete = (err=%v, acked=%v)", err, m1.acked)
	}

	// Send error during repost -> nacked.
	if _, err = store.RequestSink(ctx, "turn:repost404"); err != nil {
		t.Fatalf("second RequestSink failed: %v", err)
	}
	disc.deleteErr = nil
	disc.sendErr = errors.New("send failed")
	m2 := &fakeMsg{data: raw}
	if err = consumer.handleMessage(ctx, m2); err != nil || !m2.nacked {
		t.Fatalf("repost with sendErr = (err=%v, nacked=%v)", err, m2.nacked)
	}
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
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	store := NewSQLStore(database)
	bus := pubsub.NewMemoryBus()
	t.Cleanup(func() { _ = bus.Close() })

	// Subscribe error path.
	badConsumer, err := NewConsumer(ConsumerConfig{
		Store:   store,
		Bus:     &failingSubBus{Bus: bus, err: errors.New("sub failed")},
		Discord: &fakeDiscord{},
	})
	if err != nil {
		t.Fatalf("NewConsumer failed: %v", err)
	}
	if err = badConsumer.Start(ctx); err == nil {
		t.Fatal("expected Start error when Subscribe fails")
	}

	// Empty channel_id in DB -> terminal Ack.
	if _, err = database.ExecContext(ctx, `INSERT INTO discord_cards (card_key, channel_id) VALUES ('turn:nochan', '')`); err != nil {
		t.Fatalf("insert empty channel card: %v", err)
	}
	disc := &fakeDiscord{}
	consumer, err := NewConsumer(ConsumerConfig{Store: store, Bus: bus, Discord: disc, ChannelPace: -1})
	if err != nil {
		t.Fatalf("NewConsumer failed: %v", err)
	}
	mNoChan := &fakeMsg{data: []byte(`{"card_key":"turn:nochan"}`)}
	if err = consumer.handleMessage(ctx, mNoChan); err != nil || !mNoChan.acked {
		t.Fatalf("empty channel = (err=%v, acked=%v)", err, mNoChan.acked)
	}

	// Delete 500 during sink repost -> retryable Nak.
	if _, err = store.UpsertCard(ctx, "turn:del500", cardwire.UpsertCardRequest{
		ChannelID:       "123",
		Header:          "### Del 500",
		LegacyMessageID: "old-1",
	}); err != nil {
		t.Fatalf("UpsertCard failed: %v", err)
	}
	if _, err = store.RequestSink(ctx, "turn:del500"); err != nil {
		t.Fatalf("RequestSink failed: %v", err)
	}
	disc.deleteErr = &discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusInternalServerError}}
	mDel500 := &fakeMsg{data: []byte(`{"card_key":"turn:del500"}`)}
	if err = consumer.handleMessage(ctx, mDel500); err != nil || !mDel500.nacked {
		t.Fatalf("delete 500 = (err=%v, nacked=%v)", err, mDel500.nacked)
	}

	// Empty message ID returned by Discord send -> retryable Nak.
	emptyConsumer, err := NewConsumer(ConsumerConfig{Store: store, Bus: bus, Discord: &emptyIDDiscord{fakeDiscord: disc}, ChannelPace: -1})
	if err != nil {
		t.Fatalf("NewConsumer emptyID failed: %v", err)
	}
	if _, err = store.UpsertCard(ctx, "turn:emptyid", cardwire.UpsertCardRequest{ChannelID: "123", Header: "### Empty"}); err != nil {
		t.Fatalf("UpsertCard failed: %v", err)
	}
	mEmptyID := &fakeMsg{data: []byte(`{"card_key":"turn:emptyid"}`)}
	if err = emptyConsumer.handleMessage(ctx, mEmptyID); err != nil || !mEmptyID.nacked {
		t.Fatalf("empty msg id = (err=%v, nacked=%v)", err, mEmptyID.nacked)
	}
}

func TestSQLStore_TriggerFailures(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	database, err := db.Open(pgtest.NewDSN(t))
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	store := NewSQLStore(database)

	if _, err = store.UpsertCard(ctx, "turn:trig", cardwire.UpsertCardRequest{
		ChannelID: "123",
		Steps:     []cardwire.UpsertCardStep{{StepKey: "s1", Label: "A"}},
	}); err != nil {
		t.Fatalf("seed card: %v", err)
	}

	_, err = database.ExecContext(ctx, `
		CREATE FUNCTION fail_steps() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'sabotaged'; END $$;
		CREATE TRIGGER fail_steps_trig BEFORE INSERT OR UPDATE OR DELETE ON discord_card_steps
		FOR EACH ROW EXECUTE FUNCTION fail_steps();`)
	if err != nil {
		t.Fatalf("install trigger: %v", err)
	}

	if _, err = store.UpsertCard(ctx, "turn:trig", cardwire.UpsertCardRequest{
		ChannelID:    "123",
		ReplaceSteps: true,
	}); err == nil {
		t.Error("expected UpsertCard ReplaceSteps trigger error")
	}
	if _, err = store.UpsertCard(ctx, "turn:trig", cardwire.UpsertCardRequest{
		ChannelID: "123",
		Steps:     []cardwire.UpsertCardStep{{StepKey: "s2", Label: "B"}},
	}); err == nil {
		t.Error("expected UpsertCard step insert trigger error")
	}
	if _, err = store.UpsertStep(ctx, "turn:trig", "s2", cardwire.UpsertCardStepRequest{Label: "B"}); err == nil {
		t.Error("expected UpsertStep trigger error")
	}
	lbl := "C"
	if _, err = store.PatchStep(ctx, "turn:trig", "s1", cardwire.PatchCardStepRequest{Label: &lbl}); err == nil {
		t.Error("expected PatchStep trigger error")
	}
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
	if err != nil {
		t.Fatalf("UpsertCard: %v", err)
	}

	disc := &fakeDiscord{}
	c := &Consumer{store: store, discord: disc}
	cardWithSteps, err := store.GetCardWithSteps(ctx, "turn:mentions-1")
	if err != nil {
		t.Fatalf("GetCardWithSteps: %v", err)
	}
	comps := []discordgo.MessageComponent{&discordgo.TextDisplay{Content: "Ping @everyone"}}
	if err = c.deliver(ctx, cardWithSteps.Card, comps); err != nil {
		t.Fatalf("deliver send: %v", err)
	}
	if len(disc.sends) != 1 {
		t.Fatalf("expected 1 send, got %d", len(disc.sends))
	}
	send := disc.sends[0]
	if send.AllowedMentions == nil || send.AllowedMentions.Parse == nil || len(send.AllowedMentions.Parse) != 0 {
		t.Fatalf("send AllowedMentions = %+v, want non-nil empty Parse", send.AllowedMentions)
	}
	if send.Flags&discordgo.MessageFlagsSuppressNotifications == 0 {
		t.Fatalf("send Flags = %d, want MessageFlagsSuppressNotifications set", send.Flags)
	}
	if len(disc.sendNonces) != 1 || disc.sendNonces[0] != cardSendNonce("turn:mentions-1", 0) || !disc.sendEnforce[0] {
		t.Fatalf("send nonce=(%v, enforce=%v), want (%q, true)", disc.sendNonces, disc.sendEnforce, cardSendNonce("turn:mentions-1", 0))
	}

	// Second deliver edits the created message and preserves empty AllowedMentions.
	cardWithSteps, err = store.GetCardWithSteps(ctx, "turn:mentions-1")
	if err != nil {
		t.Fatalf("GetCardWithSteps after send: %v", err)
	}
	if err = c.deliver(ctx, cardWithSteps.Card, comps); err != nil {
		t.Fatalf("deliver edit: %v", err)
	}
	if len(disc.edits) != 2 {
		t.Fatalf("expected 2 edits (post-send + update), got %d", len(disc.edits))
	}
	edit := disc.edits[1]
	if edit.AllowedMentions == nil || edit.AllowedMentions.Parse == nil || len(edit.AllowedMentions.Parse) != 0 {
		t.Fatalf("edit AllowedMentions = %+v, want non-nil empty Parse", edit.AllowedMentions)
	}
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
			if got := ConsumerNameForAgent(tc.agentName); got != tc.want {
				t.Errorf("ConsumerNameForAgent(%q) = %q, want %q", tc.agentName, got, tc.want)
			}
		})
	}
}

func TestConsumer_MultiAgentIsolation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestCardStore(t)
	memBus := pubsub.NewMemoryBus()
	t.Cleanup(func() { _ = memBus.Close() })

	discAerial := &fakeDiscord{onSend: make(chan struct{}, 2)}
	discMiorine := &fakeDiscord{onSend: make(chan struct{}, 2)}

	consAerial, err := NewConsumer(ConsumerConfig{
		Agent:       "aerial",
		Store:       store,
		Bus:         memBus,
		Discord:     discAerial,
		ChannelPace: -1,
	})
	if err != nil {
		t.Fatalf("NewConsumer(aerial): %v", err)
	}
	consMiorine, err := NewConsumer(ConsumerConfig{
		Agent:       " Miorine ",
		Store:       store,
		Bus:         memBus,
		Discord:     discMiorine,
		ChannelPace: -1,
	})
	if err != nil {
		t.Fatalf("NewConsumer(miorine): %v", err)
	}
	if err = consAerial.Start(ctx); err != nil {
		t.Fatalf("Start(aerial): %v", err)
	}
	t.Cleanup(func() { _ = consAerial.Stop() })
	if err = consMiorine.Start(ctx); err != nil {
		t.Fatalf("Start(miorine): %v", err)
	}
	t.Cleanup(func() { _ = consMiorine.Stop() })

	recAerial, err := store.UpsertCard(ctx, "turn:iso-aerial", cardwire.UpsertCardRequest{
		Agent:     "bad!agent",
		ChannelID: "101",
		Header:    "### Aerial Card",
	})
	if err != nil {
		t.Fatalf("UpsertCard(aerial): %v", err)
	}
	if recAerial.Agent != "aerial" {
		t.Fatalf("UpsertCard invalid agent stored %q, want aerial", recAerial.Agent)
	}

	recMiorine, err := store.UpsertCard(ctx, "turn:iso-miorine", cardwire.UpsertCardRequest{
		Agent:     " Miorine ",
		ChannelID: "202",
		Header:    "### Miorine Card",
	})
	if err != nil {
		t.Fatalf("UpsertCard(miorine): %v", err)
	}
	if recMiorine.Agent != "miorine" {
		t.Fatalf("UpsertCard normalized agent stored %q, want miorine", recMiorine.Agent)
	}

	if err = memBus.Publish(ctx, cardwire.CardSyncSubject(recAerial.Agent, recAerial.CardKey), "", cardwire.CardSyncPoke{CardKey: recAerial.CardKey, Agent: recAerial.Agent}); err != nil {
		t.Fatalf("Publish(aerial): %v", err)
	}
	if err = memBus.Publish(ctx, cardwire.CardSyncSubject(recMiorine.Agent, recMiorine.CardKey), "", cardwire.CardSyncPoke{CardKey: recMiorine.CardKey, Agent: recMiorine.Agent}); err != nil {
		t.Fatalf("Publish(miorine): %v", err)
	}

	select {
	case <-discAerial.onSend:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for aerial card delivery")
	}
	select {
	case <-discMiorine.onSend:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for miorine card delivery")
	}

	assertSingleSendContains(t, discAerial, "### Aerial Card")
	assertSingleSendContains(t, discMiorine, "### Miorine Card")
}

func assertSingleSendContains(t *testing.T, disc *fakeDiscord, wantSubstr string) {
	t.Helper()
	disc.mu.Lock()
	defer disc.mu.Unlock()
	if len(disc.sends) != 1 || len(disc.renderedText) == 0 || !strings.Contains(disc.renderedText[0], wantSubstr) {
		t.Fatalf("sends = %d (rendered=%v), want single send containing %q", len(disc.sends), disc.renderedText, wantSubstr)
	}
}

func TestConsumer_AgentMismatchAck(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := newTestCardStore(t)
	memBus := pubsub.NewMemoryBus()
	t.Cleanup(func() { _ = memBus.Close() })
	disc := &fakeDiscord{}

	consAerial, err := NewConsumer(ConsumerConfig{
		Agent:       "aerial",
		Store:       store,
		Bus:         memBus,
		Discord:     disc,
		ChannelPace: -1,
	})
	if err != nil {
		t.Fatalf("NewConsumer(aerial): %v", err)
	}
	if _, err = store.UpsertCard(ctx, "turn:mismatch-miorine", cardwire.UpsertCardRequest{
		Agent:     "miorine",
		ChannelID: "202",
		Header:    "### Miorine Card",
	}); err != nil {
		t.Fatalf("UpsertCard: %v", err)
	}

	raw, err := json.Marshal(cardwire.CardSyncPoke{CardKey: "turn:mismatch-miorine", Agent: "miorine"})
	if err != nil {
		t.Fatalf("marshal mismatch: %v", err)
	}
	msg := &fakeMsg{data: raw, subject: cardwire.CardSyncSubject("aerial", "turn:mismatch-miorine")}
	if err = consAerial.handleMessage(ctx, msg); err != nil {
		t.Fatalf("handleMessage mismatch: %v", err)
	}
	if !msg.acked {
		t.Fatal("expected mismatched agent card to be acked")
	}
	if len(disc.sends) != 0 {
		t.Fatalf("sends after mismatch = %d, want 0", len(disc.sends))
	}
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
				{"id":"e1","name":"ae_done_v2"},
				{"id":"e2","name":"ae_active_v2"},
				{"id":"e3","name":"ae_pr_v2"},
				{"id":"e4","name":"ae_deploy_v3"},
				{"id":"e5","name":"ae_failed_v2"},
				{"id":"e6","name":"ae_queued_v3"}
			]}`), nil
		case (r.Method == http.MethodPost || r.Method == http.MethodPatch) && strings.Contains(path, "/messages"):
			bodyBytes, readErr := io.ReadAll(r.Body)
			if readErr != nil {
				t.Errorf("io.ReadAll(%s): %v", r.Method, readErr)
			}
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
			wantSubstrings: []string{"<:ae_done_v2:e1> Step 1", "<:ae_active_v2:e2> **Step 2**"},
		},
		{
			name:           "Emoji429FastUnicodeFallback",
			emojiRateLimit: true,
			wantSubstrings: []string{"✓ Step 1", "▸ **Step 2**"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			store := newTestCardStore(t)
			bus := pubsub.NewMemoryBus()
			t.Cleanup(func() { _ = bus.Close() })

			var mu sync.Mutex
			var sentPayload string

			dg, err := discordgo.New("Bot test-token")
			if err != nil {
				t.Fatalf("discordgo.New: %v", err)
			}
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
			if err != nil {
				t.Fatalf("NewConsumer failed: %v", err)
			}

			cardKey := "turn:emoji-" + tc.name
			if _, upsertErr := store.UpsertCard(ctx, cardKey, cardwire.UpsertCardRequest{
				Agent:     "aerial",
				ChannelID: "ch-emoji",
				Header:    "### Emoji Card",
				Steps: []cardwire.UpsertCardStep{
					{StepKey: "s1", Position: 1, Stage: cardwire.CardStageDone, Label: "Step 1"},
					{StepKey: "s2", Position: 2, Stage: cardwire.CardStageInProgress, Label: "Step 2"},
				},
			}); upsertErr != nil {
				t.Fatalf("UpsertCard failed: %v", upsertErr)
			}

			raw, err := json.Marshal(cardwire.CardSyncPoke{CardKey: cardKey, Agent: "aerial"})
			if err != nil {
				t.Fatalf("marshal poke: %v", err)
			}
			msg := &fakeMsg{data: raw, subject: cardwire.CardSyncSubject("aerial", cardKey)}
			start := time.Now()
			if handleErr := consumer.handleMessage(ctx, msg); handleErr != nil {
				t.Fatalf("handleMessage failed: %v", handleErr)
			}
			elapsed := time.Since(start)
			if elapsed >= 1*time.Second {
				t.Fatalf("handleMessage blocked for %v; expected prompt return", elapsed)
			}
			if !msg.acked {
				t.Fatal("expected message to be acked")
			}

			mu.Lock()
			got := strings.NewReplacer(`\u003c`, "<", `\u003e`, ">").Replace(sentPayload)
			mu.Unlock()
			for _, want := range tc.wantSubstrings {
				if !strings.Contains(got, want) {
					t.Errorf("rendered payload missing %q; got:\n%s", want, got)
				}
			}
		})
	}
}

func TestSessionClient_ApplicationErrors(t *testing.T) {
	t.Parallel()

	if _, err := (&sessionClient{}).Application("@me"); err == nil {
		t.Error("expected error for nil discordgo session")
	}

	dg, err := discordgo.New("Bot test-token")
	if err != nil {
		t.Fatalf("discordgo.New: %v", err)
	}
	dg.Client = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return jsonTestResponse(r, http.StatusOK, "", `{invalid`), nil
		}),
	}
	sc := &sessionClient{Session: dg}
	if _, err := sc.Application("@me"); err == nil {
		t.Error("expected JSON unmarshal error from Application")
	}
}
