package cards_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/nats-io/nats.go"

	"github.com/azylman/aerial/pkg/buildplan"
	"github.com/azylman/aerial/pkg/pgtest"
	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/services/eri/pkg/cards"
	"github.com/azylman/aerial/services/eri/pkg/db"
)

type fakeDiscordSender struct {
	mu           sync.Mutex
	sent         []sentCall
	edited       []editedCall
	deleted      []deletedCall
	nextMsgID    int
	sendErr      error
	editErr      error
	editErrOnce  error
	deleteErr    error
	notifyChange chan struct{}
}

type sentCall struct {
	channelID  string
	components []discordgo.MessageComponent
	msgID      string
}

type editedCall struct {
	channelID  string
	messageID  string
	components []discordgo.MessageComponent
}

type deletedCall struct {
	channelID string
	messageID string
}

func newFakeDiscordSender() *fakeDiscordSender {
	return &fakeDiscordSender{
		notifyChange: make(chan struct{}, 32),
	}
}

func (f *fakeDiscordSender) SendComponentsV2(channelID string, components []discordgo.MessageComponent) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sendErr != nil {
		return "", f.sendErr
	}
	f.nextMsgID++
	id := "msg-" + time.Duration(f.nextMsgID).String()
	f.sent = append(f.sent, sentCall{channelID: channelID, components: components, msgID: id})
	select {
	case f.notifyChange <- struct{}{}:
	default:
	}
	return id, nil
}

func (f *fakeDiscordSender) EditComponentsV2(channelID, messageID string, components []discordgo.MessageComponent) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.editErrOnce != nil {
		err := f.editErrOnce
		f.editErrOnce = nil
		return err
	}
	if f.editErr != nil {
		return f.editErr
	}
	f.edited = append(f.edited, editedCall{channelID: channelID, messageID: messageID, components: components})
	select {
	case f.notifyChange <- struct{}{}:
	default:
	}
	return nil
}

func (f *fakeDiscordSender) DeleteMessage(channelID, messageID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deleteErr != nil {
		return f.deleteErr
	}
	f.deleted = append(f.deleted, deletedCall{channelID: channelID, messageID: messageID})
	return nil
}

func (f *fakeDiscordSender) waitEvent(t *testing.T) {
	t.Helper()
	select {
	case <-f.notifyChange:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Discord delivery event")
	}
}

type fakeMessage struct {
	data         []byte
	subject      string
	numDelivered uint64
	acked        bool
	nacked       bool
	nakDelay     time.Duration
	inProgress   int
}

func (m *fakeMessage) Data() []byte             { return m.data }
func (m *fakeMessage) Subject() string          { return m.subject }
func (*fakeMessage) Header() nats.Header        { return nats.Header{} }
func (m *fakeMessage) NumDelivered() uint64     { return max(m.numDelivered, 1) }
func (m *fakeMessage) Ack() error               { m.acked = true; return nil }
func (*fakeMessage) Term() error                { return nil }
func (*fakeMessage) Snooze(time.Duration) error { return nil }
func (m *fakeMessage) InProgress() error        { m.inProgress++; return nil }
func (m *fakeMessage) NakWithDelay(d time.Duration) error {
	m.nacked = true
	m.nakDelay = d
	return nil
}

func TestMain(m *testing.M) {
	pgtest.Main(m)
}

func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return b
}

func openCardStore(t *testing.T) *cards.SQLStore {
	t.Helper()
	sqlDB, err := db.Open(pgtest.NewDSN(t))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := sqlDB.Close(); closeErr != nil {
			t.Errorf("sqlDB.Close: %v", closeErr)
		}
	})
	return cards.NewSQLStore(sqlDB)
}

func TestChecklistRenderAndEdit(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openCardStore(t)
	bus := pubsub.NewMemoryBus()
	defer bus.Close()
	sender := newFakeDiscordSender()

	consumer := cards.NewConsumer(store, bus, nil, sender, cards.WithPaceInterval(0))
	if err := consumer.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer consumer.Stop()

	state := cards.ChecklistState{
		Title: "Deploy Check",
		Steps: []progresscard.Step{
			{Stage: progresscard.StageInProgress, Label: "Run unit tests"},
			{Stage: progresscard.StagePending, Label: "Submit PR"},
		},
	}
	raw := mustMarshal(t, state)
	if err := store.UpsertChecklist(ctx, "turn:t1", "aerial", "chan-100", raw); err != nil {
		t.Fatalf("UpsertChecklist: %v", err)
	}

	poke := pubsub.CardSyncPoke{CardKey: "turn:t1", Agent: "aerial", ChannelID: "chan-100", Source: "eri.checklist"}
	if err := bus.Publish(ctx, pubsub.CardSyncSubject("turn:t1"), "", poke); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	sender.waitEvent(t)

	rec, err := store.GetCard(ctx, "turn:t1")
	if err != nil {
		t.Fatalf("GetCard: %v", err)
	}
	if rec.MessageID == "" {
		t.Fatal("expected persisted message_id after initial send")
	}

	// Second poke should edit in place.
	state.Steps[0].Stage = progresscard.StageDone
	state.Finalized = true
	raw2 := mustMarshal(t, state)
	if err := store.UpsertChecklist(ctx, "turn:t1", "aerial", "chan-100", raw2); err != nil {
		t.Fatalf("UpsertChecklist 2: %v", err)
	}
	if err := bus.Publish(ctx, pubsub.CardSyncSubject("turn:t1"), "", poke); err != nil {
		t.Fatalf("Publish 2: %v", err)
	}
	sender.waitEvent(t)

	sender.mu.Lock()
	sentCount := len(sender.sent)
	editCount := len(sender.edited)
	sender.mu.Unlock()
	if sentCount != 1 || editCount != 1 {
		t.Fatalf("got sent=%d edited=%d, want sent=1 edited=1", sentCount, editCount)
	}
}

func TestBuildFetchAndChecklistHandoffOnOneCardKey(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openCardStore(t)
	bus := pubsub.NewMemoryBus()
	defer bus.Close()
	sender := newFakeDiscordSender()

	vanadisSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/builds/build-42" {
			http.NotFound(w, r)
			return
		}
		if err := json.NewEncoder(w).Encode(cards.BuildSnapshot{
			Build: buildplan.VanadisBuild{
				ID:       "build-42",
				ThreadID: "chan-200",
				Title:    "Unified Card Rollout",
				Status:   "running",
			},
			Chunks: []buildplan.VanadisChunk{
				{ID: "c1", Title: "Schema", Status: "merged"},
				{ID: "c2", Title: "Consumer", Status: "running", ActiveStep: "Running go test"},
			},
		}); err != nil {
			t.Errorf("encode build-42: %v", err)
		}
	}))
	defer vanadisSrv.Close()

	fetcher := cards.NewHTTPBuildFetcher(vanadisSrv.URL, vanadisSrv.Client())
	consumer := cards.NewConsumer(store, bus, fetcher, sender, cards.WithPaceInterval(0))
	if err := consumer.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	defer consumer.Stop()

	// Step 1: Create checklist card on card_key "turn:handoff-1".
	raw := mustMarshal(t, cards.ChecklistState{Title: "Prep Build"})
	if err := store.UpsertChecklist(ctx, "turn:handoff-1", "aerial", "chan-200", raw); err != nil {
		t.Fatalf("UpsertChecklist: %v", err)
	}
	if err := bus.Publish(ctx, pubsub.CardSyncSubject("turn:handoff-1"), "", pubsub.CardSyncPoke{
		CardKey: "turn:handoff-1", ChannelID: "chan-200",
	}); err != nil {
		t.Fatalf("Publish checklist: %v", err)
	}
	sender.waitEvent(t)

	rec, err := store.GetCard(ctx, "turn:handoff-1")
	if err != nil {
		t.Fatalf("GetCard: %v", err)
	}
	origMsgID := rec.MessageID

	// Step 2: Handoff same card_key to build-42 -> must edit existing Discord message.
	if err := store.AttachBuild(ctx, "turn:handoff-1", "aerial", "chan-200", "build-42", ""); err != nil {
		t.Fatalf("AttachBuild: %v", err)
	}
	if err := bus.Publish(ctx, pubsub.CardSyncSubject("turn:handoff-1"), "", pubsub.CardSyncPoke{
		CardKey: "turn:handoff-1", ChannelID: "chan-200", BuildID: "build-42",
	}); err != nil {
		t.Fatalf("Publish handoff: %v", err)
	}
	sender.waitEvent(t)

	sender.mu.Lock()
	defer sender.mu.Unlock()
	if len(sender.sent) != 1 {
		t.Fatalf("sent=%d, want 1 (handoff must edit in-place)", len(sender.sent))
	}
	if len(sender.edited) != 1 || sender.edited[0].messageID != origMsgID {
		t.Fatalf("edited=%+v, want 1 edit targeting %q", sender.edited, origMsgID)
	}
}

func TestInFlightLegacyMessageIDSeedingAndSinkRepost(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openCardStore(t)
	sender := newFakeDiscordSender()

	var sinkSeq int64
	vanadisSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewEncoder(w).Encode(cards.BuildSnapshot{
			Build: buildplan.VanadisBuild{
				ID:               "build-legacy",
				ThreadID:         "chan-300",
				Title:            "In-Flight Build",
				Status:           "running",
				SinkRequestedSeq: sinkSeq,
			},
		}); err != nil {
			t.Errorf("encode build-legacy: %v", err)
		}
	}))
	defer vanadisSrv.Close()

	fetcher := cards.NewHTTPBuildFetcher(vanadisSrv.URL, vanadisSrv.Client())
	consumer := cards.NewConsumer(store, nil, fetcher, sender, cards.WithPaceInterval(0))

	// Poke arrives for a build not yet in discord_cards, carrying LegacyMessageID.
	pokeData := mustMarshal(t, pubsub.CardSyncPoke{
		CardKey:         "build:build-legacy",
		Agent:           "aerial",
		ChannelID:       "chan-300",
		BuildID:         "build-legacy",
		LegacyMessageID: "legacy-msg-999",
	})
	m1 := &fakeMessage{data: pokeData, subject: pubsub.CardSyncSubject("build:build-legacy")}
	if err := consumer.HandlePoke(ctx, m1); err != nil {
		t.Fatalf("HandlePoke 1: %v", err)
	}
	if !m1.acked {
		t.Fatal("expected ack on legacy seed edit")
	}

	sender.mu.Lock()
	if len(sender.sent) != 0 || len(sender.edited) != 1 || sender.edited[0].messageID != "legacy-msg-999" {
		sender.mu.Unlock()
		t.Fatalf("expected 1 edit on legacy-msg-999, got sent=%d edited=%+v", len(sender.sent), sender.edited)
	}
	sender.mu.Unlock()

	// Now bump sink_requested_seq -> consumer must re-post, delete old message, and persist new message_id + sink_applied_seq.
	sinkSeq = 2
	sender.sendErr = errors.New("sink send boom")
	m2Fail := &fakeMessage{data: pokeData, subject: pubsub.CardSyncSubject("build:build-legacy")}
	if err := consumer.HandlePoke(ctx, m2Fail); err != nil || !m2Fail.nacked {
		t.Fatalf("expected nak on sink send failure, got err=%v nacked=%v", err, m2Fail.nacked)
	}
	sender.sendErr = nil
	sender.deleteErr = errors.New("delete failed")
	m2 := &fakeMessage{data: pokeData, subject: pubsub.CardSyncSubject("build:build-legacy")}
	if err := consumer.HandlePoke(ctx, m2); err != nil {
		t.Fatalf("HandlePoke 2: %v", err)
	}
	if !m2.acked {
		t.Fatal("expected ack on sink repost")
	}

	rec, err := store.GetCard(ctx, "build:build-legacy")
	if err != nil {
		t.Fatalf("GetCard: %v", err)
	}
	if rec.MessageID == "legacy-msg-999" || rec.MessageID == "" {
		t.Fatalf("expected new message_id after sink, got %q", rec.MessageID)
	}
	if rec.SinkAppliedSeq != 2 {
		t.Fatalf("sink_applied_seq = %d, want 2", rec.SinkAppliedSeq)
	}
}

func TestDiscord429NakWithDelayAnd404Recreate(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openCardStore(t)
	sender := newFakeDiscordSender()

	raw := mustMarshal(t, cards.ChecklistState{Title: "Rate Limit Test"})
	if err := store.UpsertChecklist(ctx, "turn:rl", "aerial", "chan-400", raw); err != nil {
		t.Fatalf("UpsertChecklist: %v", err)
	}
	consumer := cards.NewConsumer(store, nil, nil, sender, cards.WithPaceInterval(0))
	pokeData := mustMarshal(t, pubsub.CardSyncPoke{CardKey: "turn:rl", ChannelID: "chan-400"})

	// 429 with Retry-After: 5 header -> NakWithDelay(5s)
	sender.sendErr = &discordgo.RESTError{
		Response: &http.Response{
			StatusCode: http.StatusTooManyRequests,
			Header:     http.Header{"Retry-After": []string{"5"}},
		},
	}
	m429 := &fakeMessage{data: pokeData, subject: pubsub.CardSyncSubject("turn:rl")}
	if err := consumer.HandlePoke(ctx, m429); err != nil {
		t.Fatalf("HandlePoke 429: %v", err)
	}
	if !m429.nacked || m429.nakDelay != 5*time.Second {
		t.Fatalf("got nacked=%v delay=%v, want nacked=true delay=5s", m429.nacked, m429.nakDelay)
	}

	// 403 Forbidden -> terminal Ack
	sender.sendErr = &discordgo.RESTError{
		Response: &http.Response{StatusCode: http.StatusForbidden},
	}
	m403 := &fakeMessage{data: pokeData, subject: pubsub.CardSyncSubject("turn:rl")}
	if err := consumer.HandlePoke(ctx, m403); err != nil {
		t.Fatalf("HandlePoke 403: %v", err)
	}
	if !m403.acked || m403.nacked {
		t.Fatalf("expected terminal Ack on 403, got acked=%v nacked=%v", m403.acked, m403.nacked)
	}

	// Seed an existing message_id, then return 404 on edit -> consumer clears message_id and re-creates once.
	sender.sendErr = nil
	if err := store.RecordDelivery(ctx, "turn:rl", "stale-msg", 0); err != nil {
		t.Fatalf("RecordDelivery: %v", err)
	}
	sender.editErrOnce = &discordgo.RESTError{
		Response: &http.Response{StatusCode: http.StatusNotFound},
		Message:  &discordgo.APIErrorMessage{Code: 10008, Message: "Unknown Message"},
	}
	m404 := &fakeMessage{data: pokeData, subject: pubsub.CardSyncSubject("turn:rl")}
	if err := consumer.HandlePoke(ctx, m404); err != nil {
		t.Fatalf("HandlePoke 404: %v", err)
	}
	if !m404.acked {
		t.Fatal("expected ack after 404 recreate")
	}
	rec, err := store.GetCard(ctx, "turn:rl")
	if err != nil {
		t.Fatalf("GetCard: %v", err)
	}
	if rec.MessageID == "" || rec.MessageID == "stale-msg" {
		t.Fatalf("expected recreated message_id, got %q", rec.MessageID)
	}
}

func TestHandlePokeMalformedAndMissingBuild(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openCardStore(t)
	vanadisSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	}))
	defer vanadisSrv.Close()

	consumer := cards.NewConsumer(store, nil, cards.NewHTTPBuildFetcher(vanadisSrv.URL, vanadisSrv.Client()), newFakeDiscordSender(), cards.WithPaceInterval(0))

	badJSON := &fakeMessage{data: []byte("{bad"), subject: "aerial.coalesced.card.bad"}
	if err := consumer.HandlePoke(ctx, badJSON); err != nil {
		t.Fatalf("HandlePoke badJSON: %v", err)
	}
	if !badJSON.acked {
		t.Fatal("expected Ack on malformed JSON")
	}

	emptyKey := &fakeMessage{data: []byte(`{"card_key":""}`), subject: "aerial.coalesced.card.empty"}
	if err := consumer.HandlePoke(ctx, emptyKey); err != nil {
		t.Fatalf("HandlePoke emptyKey: %v", err)
	}
	if !emptyKey.acked {
		t.Fatal("expected Ack on empty card_key")
	}

	missingBuildData := mustMarshal(t, pubsub.CardSyncPoke{CardKey: "build:missing", BuildID: "missing", ChannelID: "chan-1"})
	missingBuild := &fakeMessage{data: missingBuildData, subject: pubsub.CardSyncSubject("build:missing")}
	if err := consumer.HandlePoke(ctx, missingBuild); err != nil {
		t.Fatalf("HandlePoke missingBuild: %v", err)
	}
	if !missingBuild.acked {
		t.Fatal("expected Ack when Vanadis returns 404 for build")
	}
}

func TestStoreValidationAndRateLimitBackoff(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	if cards.NewSQLStore(nil) != nil {
		t.Fatal("expected nil SQLStore for nil DB")
	}
	if cards.NewSessionSender(nil) != nil {
		t.Fatal("expected nil DiscordSender for nil session")
	}

	store := openCardStore(t)
	if err := store.UpsertChecklist(ctx, "", "a", "c", nil); err == nil {
		t.Fatal("expected error for empty card_key")
	}
	if err := store.UpsertChecklist(ctx, "k", "a", "", nil); err == nil {
		t.Fatal("expected error for empty channel_id")
	}
	if err := store.AttachBuild(ctx, "", "a", "c", "b", ""); err == nil {
		t.Fatal("expected error for empty card_key in AttachBuild")
	}
	if err := store.AttachBuild(ctx, "k", "a", "c", "", ""); err == nil {
		t.Fatal("expected error for empty build_id in AttachBuild")
	}
	if err := store.RecordDelivery(ctx, "", "m", 0); err == nil {
		t.Fatal("expected error for empty card_key in RecordDelivery")
	}
	if !errors.Is(store.RecordDelivery(ctx, "nonexistent", "m", 0), cards.ErrCardNotFound) {
		t.Fatal("expected ErrCardNotFound for nonexistent card in RecordDelivery")
	}
}

func TestHTTPBuildFetcherAndRateLimitBackoff(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openCardStore(t)

	// HTTPBuildFetcher error paths
	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/builds/badjson" {
			if _, wErr := w.Write([]byte("{not-json")); wErr != nil {
				t.Errorf("write: %v", wErr)
			}
			return
		}
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer errSrv.Close()
	fetcher := cards.NewHTTPBuildFetcher(errSrv.URL, errSrv.Client())
	if _, err := fetcher.FetchBuild(ctx, "err-500"); err == nil {
		t.Fatal("expected error on 500 from vanadis")
	}
	if _, err := fetcher.FetchBuild(ctx, "badjson"); err == nil {
		t.Fatal("expected error on bad JSON from vanadis")
	}
	if _, err := fetcher.FetchBuild(ctx, ""); !errors.Is(err, cards.ErrBuildNotFound) {
		t.Fatalf("expected ErrBuildNotFound for empty buildID, got %v", err)
	}
	emptyFetcher := cards.NewHTTPBuildFetcher("", nil)
	if _, err := emptyFetcher.FetchBuild(ctx, "b1"); err == nil {
		t.Fatal("expected error when baseURL is empty")
	}

	// Consumer Start/Stop with nil bus + 5xx Nak + JSON Retry-After + pacing
	if err := cards.NewConsumer(store, nil, fetcher, nil).Start(ctx); err == nil {
		t.Fatal("expected error starting consumer with nil bus")
	}
	if err := cards.NewConsumer(store, nil, fetcher, nil).Stop(); err != nil {
		t.Fatalf("expected nil stopping unstarted consumer, got %v", err)
	}

	sender := newFakeDiscordSender()
	fixedNow := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	consumer := cards.NewConsumer(store, nil, fetcher, sender,
		cards.WithPaceInterval(5*time.Millisecond),
		cards.WithNowFunc(func() time.Time { return fixedNow }),
	)

	raw := mustMarshal(t, cards.ChecklistState{Title: "Edge"})
	if err := store.UpsertChecklist(ctx, "turn:edge", "", "chan-edge", raw); err != nil {
		t.Fatalf("UpsertChecklist: %v", err)
	}
	pokeData := mustMarshal(t, pubsub.CardSyncPoke{CardKey: "turn:edge", ChannelID: "chan-edge"})

	// 429 with JSON retry_after
	sender.sendErr = &discordgo.RESTError{
		Response:     &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{}},
		ResponseBody: []byte(`{"retry_after": 3.5}`),
	}
	mJSON := &fakeMessage{data: pokeData, subject: pubsub.CardSyncSubject("turn:edge")}
	if err := consumer.HandlePoke(ctx, mJSON); err != nil {
		t.Fatalf("HandlePoke 429 json: %v", err)
	}
	if !mJSON.nacked || mJSON.nakDelay != 3500*time.Millisecond {
		t.Fatalf("got nacked=%v delay=%v, want 3.5s", mJSON.nacked, mJSON.nakDelay)
	}

	// 500 Internal Server Error -> retryable NakWithDelay
	sender.sendErr = &discordgo.RESTError{
		Response: &http.Response{StatusCode: http.StatusInternalServerError},
	}
	m500 := &fakeMessage{data: pokeData, subject: pubsub.CardSyncSubject("turn:edge"), numDelivered: 2}
	if err := consumer.HandlePoke(ctx, m500); err != nil {
		t.Fatalf("HandlePoke 500: %v", err)
	}
	if !m500.nacked || m500.nakDelay != 2*time.Second {
		t.Fatalf("got nacked=%v delay=%v, want 2s", m500.nacked, m500.nakDelay)
	}
}

func TestBuildStatusesAndSessionSender(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// Exercise sessionDiscordSender validation paths without network I/O.
	sessSender := cards.NewSessionSender(&discordgo.Session{})
	if _, err := sessSender.SendComponentsV2("", nil); err == nil {
		t.Fatal("expected error for empty channelID in SendComponentsV2")
	}
	if err := sessSender.EditComponentsV2("", "", nil); err == nil {
		t.Fatal("expected error for empty channelID in EditComponentsV2")
	}
	if err := sessSender.DeleteMessage("", ""); err == nil {
		t.Fatal("expected error for empty channelID in DeleteMessage")
	}

	store := openCardStore(t)
	// Start with nil store should fail.
	bus := pubsub.NewMemoryBus()
	defer bus.Close()
	if err := cards.NewConsumer(nil, bus, nil, nil).Start(ctx); err == nil {
		t.Fatal("expected error starting consumer with nil store")
	}

	// Render builds across completed, failed, and cancelled statuses with pending/failed chunks.
	statuses := []string{"completed", "failed", "cancelled"}
	for _, st := range statuses {
		status := st
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if err := json.NewEncoder(w).Encode(cards.BuildSnapshot{
				Build: buildplan.VanadisBuild{ID: "b-" + status, ThreadID: "chan-st", Status: status},
				Chunks: []buildplan.VanadisChunk{
					{ID: "c-pending", Status: "pending"},
					{ID: "c-failed", Status: "deploy_failed", ActiveStep: "should not show"},
				},
			}); err != nil {
				t.Errorf("encode: %v", err)
			}
		}))
		sender := newFakeDiscordSender()
		c := cards.NewConsumer(store, nil, cards.NewHTTPBuildFetcher(srv.URL, srv.Client()), sender, cards.WithPaceInterval(0))
		p := mustMarshal(t, pubsub.CardSyncPoke{CardKey: "build:b-" + status, BuildID: "b-" + status, ChannelID: "chan-st"})
		m := &fakeMessage{data: p, subject: pubsub.CardSyncSubject("build:b-" + status)}
		if err := c.HandlePoke(ctx, m); err != nil {
			t.Fatalf("HandlePoke %s: %v", status, err)
		}
		if !m.acked {
			t.Fatalf("expected ack for %s", status)
		}
		srv.Close()
	}

	// Missing checklist card (no build_id) -> Ack; nil sender -> Nak.
	cNoSender := cards.NewConsumer(store, nil, nil, nil, cards.WithPaceInterval(0))
	mMissing := &fakeMessage{data: mustMarshal(t, pubsub.CardSyncPoke{CardKey: "turn:none", ChannelID: "chan-1"})}
	if err := cNoSender.HandlePoke(ctx, mMissing); err != nil || !mMissing.acked {
		t.Fatalf("expected ack for missing checklist card, got err=%v acked=%v", err, mMissing.acked)
	}
	if err := store.UpsertChecklist(ctx, "turn:nosender", "aerial", "chan-1", []byte(`{}`)); err != nil {
		t.Fatalf("UpsertChecklist: %v", err)
	}
	mNoSender := &fakeMessage{data: mustMarshal(t, pubsub.CardSyncPoke{CardKey: "turn:nosender", ChannelID: "chan-1"})}
	if err := cNoSender.HandlePoke(ctx, mNoSender); err != nil || !mNoSender.nacked {
		t.Fatalf("expected nak when sender is nil, got err=%v nacked=%v", err, mNoSender.nacked)
	}
}

func TestConsumerTransientErrorsAndPacing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openCardStore(t)

	if _, err := store.GetCard(ctx, ""); !errors.Is(err, cards.ErrCardNotFound) {
		t.Fatalf("expected ErrCardNotFound for empty key, got %v", err)
	}

	// Existing checklist card receives a poke with BuildID -> attaches build, then nil fetcher -> Nak.
	if err := store.UpsertChecklist(ctx, "turn:attach", "aerial", "chan-p", []byte(`{"title":"Prep"}`)); err != nil {
		t.Fatalf("UpsertChecklist: %v", err)
	}
	sender := newFakeDiscordSender()
	cNilFetcher := cards.NewConsumer(store, nil, nil, sender, cards.WithPaceInterval(0))
	mAttach := &fakeMessage{data: mustMarshal(t, pubsub.CardSyncPoke{CardKey: "turn:attach", ChannelID: "chan-p", BuildID: "b-new"})}
	if err := cNilFetcher.HandlePoke(ctx, mAttach); err != nil || !mAttach.nacked {
		t.Fatalf("expected nak with nil fetcher, got err=%v nacked=%v", err, mAttach.nacked)
	}

	// 429 without Retry-After header/body -> default 2s delay.
	if err := store.UpsertChecklist(ctx, "turn:rl2", "aerial", "chan-p", []byte(`{"title":"RL2"}`)); err != nil {
		t.Fatalf("UpsertChecklist: %v", err)
	}
	sender.sendErr = &discordgo.RESTError{
		Response: &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{}},
	}
	mRL := &fakeMessage{data: mustMarshal(t, pubsub.CardSyncPoke{CardKey: "turn:rl2", ChannelID: "chan-p"})}
	if err := cNilFetcher.HandlePoke(ctx, mRL); err != nil || !mRL.nacked || mRL.nakDelay != 2*time.Second {
		t.Fatalf("expected 2s default 429 delay, got err=%v nacked=%v delay=%v", err, mRL.nacked, mRL.nakDelay)
	}

	// Non-REST network error on send -> retryable Nak.
	sender.sendErr = errors.New("connection reset")
	mNet := &fakeMessage{data: mustMarshal(t, pubsub.CardSyncPoke{CardKey: "turn:rl2", ChannelID: "chan-p"})}
	if err := cNilFetcher.HandlePoke(ctx, mNet); err != nil || !mNet.nacked {
		t.Fatalf("expected nak on network error, got err=%v nacked=%v", err, mNet.nacked)
	}
}

func TestConsumerPacingAndClosedDB(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := openCardStore(t)
	sender := newFakeDiscordSender()

	if err := store.UpsertChecklist(ctx, "turn:rl2", "aerial", "chan-pace", []byte(`{"title":"RL2"}`)); err != nil {
		t.Fatalf("UpsertChecklist: %v", err)
	}

	// Pacing with canceled context -> Nak.
	cPaced := cards.NewConsumer(store, nil, nil, sender, cards.WithPaceInterval(time.Hour))
	mFirst := &fakeMessage{data: mustMarshal(t, pubsub.CardSyncPoke{CardKey: "turn:rl2", ChannelID: "chan-pace"})}
	if err := cPaced.HandlePoke(ctx, mFirst); err != nil || !mFirst.acked {
		t.Fatalf("expected ack on first paced poke, got err=%v acked=%v", err, mFirst.acked)
	}
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	mSecond := &fakeMessage{data: mustMarshal(t, pubsub.CardSyncPoke{CardKey: "turn:rl2", ChannelID: "chan-pace"})}
	if err := cPaced.HandlePoke(cancelCtx, mSecond); err != nil || !mSecond.nacked {
		t.Fatalf("expected nak on canceled pacing wait, got err=%v nacked=%v", err, mSecond.nacked)
	}

	// Empty channelID on build card -> Ack.
	srvNoChan := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewEncoder(w).Encode(cards.BuildSnapshot{
			Build: buildplan.VanadisBuild{ID: "b-nochan", Status: "running"},
		}); err != nil {
			t.Errorf("encode: %v", err)
		}
	}))
	defer srvNoChan.Close()
	cNoChan := cards.NewConsumer(store, nil, cards.NewHTTPBuildFetcher(srvNoChan.URL, srvNoChan.Client()), sender, cards.WithPaceInterval(0))
	mNoChan := &fakeMessage{data: mustMarshal(t, pubsub.CardSyncPoke{CardKey: "build:b-nochan", BuildID: "b-nochan"})}
	if err := cNoChan.HandlePoke(ctx, mNoChan); err != nil || !mNoChan.acked {
		t.Fatalf("expected ack for empty channel_id, got err=%v acked=%v", err, mNoChan.acked)
	}

	// Closed DB -> transient error -> Nak.
	closedDB, err := db.Open(pgtest.NewDSN(t))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	if err := closedDB.Close(); err != nil {
		t.Fatalf("closedDB.Close: %v", err)
	}
	cClosed := cards.NewConsumer(cards.NewSQLStore(closedDB), nil, nil, sender, cards.WithPaceInterval(0))
	mClosed := &fakeMessage{data: mustMarshal(t, pubsub.CardSyncPoke{CardKey: "turn:closed", ChannelID: "chan-1"})}
	if err := cClosed.HandlePoke(ctx, mClosed); err != nil || !mClosed.nacked {
		t.Fatalf("expected nak on closed DB, got err=%v nacked=%v", err, mClosed.nacked)
	}

	// Empty checklistJSON defaults to "{}" and empty title defaults to "Progress".
	if err := store.UpsertChecklist(ctx, "turn:empty-cl", "aerial", "chan-e", nil); err != nil {
		t.Fatalf("UpsertChecklist empty: %v", err)
	}
	cEmpty := cards.NewConsumer(store, nil, nil, sender, cards.WithPaceInterval(0))
	mEmpty := &fakeMessage{data: mustMarshal(t, pubsub.CardSyncPoke{CardKey: "turn:empty-cl", ChannelID: "chan-e"})}
	if err := cEmpty.HandlePoke(ctx, mEmpty); err != nil || !mEmpty.acked {
		t.Fatalf("expected ack on empty checklist, got err=%v acked=%v", err, mEmpty.acked)
	}

	// 404 recreate when follow-up SendComponentsV2 also fails -> Nak.
	sender.editErrOnce = &discordgo.RESTError{
		Response: &http.Response{StatusCode: http.StatusNotFound},
		Message:  &discordgo.APIErrorMessage{Code: 10008, Message: "Unknown Message"},
	}
	sender.sendErr = errors.New("recreate failed")
	m404Fail := &fakeMessage{data: mustMarshal(t, pubsub.CardSyncPoke{CardKey: "turn:empty-cl", ChannelID: "chan-e"})}
	if err := cEmpty.HandlePoke(ctx, m404Fail); err != nil || !m404Fail.nacked {
		t.Fatalf("expected nak when 404 recreate fails, got err=%v nacked=%v", err, m404Fail.nacked)
	}
}

type failOnceDeliveryStore struct {
	cards.Store

	failed bool
}

func (f *failOnceDeliveryStore) RecordDelivery(ctx context.Context, cardKey, messageID string, sinkAppliedSeq int64) error {
	if !f.failed {
		f.failed = true
		return errors.New("transient postgres write failure")
	}
	return f.Store.RecordDelivery(ctx, cardKey, messageID, sinkAppliedSeq)
}

func TestRecordDeliveryFailureCleansUpOrphan(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	baseStore := openCardStore(t)
	wrapped := &failOnceDeliveryStore{Store: baseStore}
	sender := newFakeDiscordSender()

	if err := baseStore.UpsertChecklist(ctx, "turn:orphan", "aerial", "chan-o", []byte(`{"title":"Orphan Check"}`)); err != nil {
		t.Fatalf("UpsertChecklist: %v", err)
	}
	consumer := cards.NewConsumer(wrapped, nil, nil, sender, cards.WithPaceInterval(0))
	pokeData := mustMarshal(t, pubsub.CardSyncPoke{CardKey: "turn:orphan", ChannelID: "chan-o"})

	// First attempt: SendComponentsV2 succeeds, RecordDelivery fails -> must delete the orphaned message and Nak.
	m1 := &fakeMessage{data: pokeData, subject: pubsub.CardSyncSubject("turn:orphan")}
	if err := consumer.HandlePoke(ctx, m1); err != nil || !m1.nacked {
		t.Fatalf("expected nak on RecordDelivery failure, got err=%v nacked=%v", err, m1.nacked)
	}

	// Second attempt with deleteErr: exercises best-effort orphan delete warning path.
	wrapped.failed = false
	sender.deleteErr = errors.New("orphan delete failed")
	m1b := &fakeMessage{data: pokeData, subject: pubsub.CardSyncSubject("turn:orphan")}
	if err := consumer.HandlePoke(ctx, m1b); err != nil || !m1b.nacked {
		t.Fatalf("expected nak on second RecordDelivery failure, got err=%v nacked=%v", err, m1b.nacked)
	}
	sender.deleteErr = nil

	// Redelivery: SendComponentsV2 + RecordDelivery succeed -> exactly one live message remains.
	m2 := &fakeMessage{data: pokeData, subject: pubsub.CardSyncSubject("turn:orphan")}
	if err := consumer.HandlePoke(ctx, m2); err != nil || !m2.acked {
		t.Fatalf("expected ack on redelivery, got err=%v acked=%v", err, m2.acked)
	}

	sender.mu.Lock()
	defer sender.mu.Unlock()
	if len(sender.sent) != 3 || len(sender.deleted) != 1 || sender.deleted[0].messageID != sender.sent[0].msgID {
		t.Fatalf("expected first sent message deleted and final kept; sent=%+v deleted=%+v", sender.sent, sender.deleted)
	}
}
