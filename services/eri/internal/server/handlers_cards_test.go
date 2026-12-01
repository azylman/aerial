package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/pgtest"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/services/eri/pkg/cards"
	"github.com/azylman/aerial/services/eri/pkg/db"
)

type failingPublishBus struct {
	pubsub.Bus

	err error
}

func (f *failingPublishBus) Publish(_ context.Context, _, _ string, _ any) error {
	return f.err
}

func mustMarshalJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	return b
}

func doCardRequest(t *testing.T, mux *http.ServeMux, method, path string, body []byte, wantStatus int) {
	t.Helper()
	var req *http.Request
	if body == nil {
		req = httptest.NewRequest(method, path, http.NoBody)
	} else {
		req = httptest.NewRequest(method, path, bytes.NewReader(body))
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != wantStatus {
		t.Fatalf("%s %s status = %d, want %d; body=%s", method, path, rec.Code, wantStatus, rec.Body.String())
	}
}

func TestCardHandlers_EndToEndAndPublishFailure503(t *testing.T) {
	t.Parallel()
	database, err := db.Open(pgtest.NewDSN(t))
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })

	cardStore := cards.NewSQLStore(database)
	memBus := pubsub.NewMemoryBus()
	t.Cleanup(func() { _ = memBus.Close() })

	var activeBus pubsub.Bus = memBus
	mux := http.NewServeMux()
	registerCardRoutes(mux, cardStore, func() pubsub.Bus { return activeBus })

	type receivedPoke struct {
		subject string
		poke    pubsub.CardSyncPoke
	}
	pokeCh := make(chan receivedPoke, 8)
	sub, err := memBus.Subscribe(context.Background(), pubsub.CardSyncWildcard("aerial"), "test-card-handlers", func(_ context.Context, msg pubsub.Message) error {
		var poke pubsub.CardSyncPoke
		if unmarshalErr := json.Unmarshal(msg.Data(), &poke); unmarshalErr != nil {
			return unmarshalErr
		}
		pokeCh <- receivedPoke{subject: msg.Subject(), poke: poke}
		return msg.Ack()
	})
	if err != nil {
		t.Fatalf("subscribe memBus: %v", err)
	}
	t.Cleanup(func() { _ = sub.Unsubscribe() })

	wantSubject := pubsub.CardSyncSubject("aerial", "turn:abc")
	expectPoke := func(label, wantSource string) {
		t.Helper()
		select {
		case got := <-pokeCh:
			if got.subject != wantSubject {
				t.Fatalf("%s poke subject = %q, want %q", label, got.subject, wantSubject)
			}
			if got.poke.CardKey != "turn:abc" || got.poke.ChannelID != "123456" || got.poke.Source != wantSource {
				t.Fatalf("%s poke = %+v, want (card_key=turn:abc, channel_id=123456, source=%q)", label, got.poke, wantSource)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("%s timed out waiting for CardSyncPoke", label)
		}
	}

	// 1. PUT /internal/cards/{card_key}
	doCardRequest(t, mux, http.MethodPut, "/internal/cards/turn:abc", mustMarshalJSON(t, cardwire.UpsertCardRequest{
		ChannelID: "123456",
		Header:    "### Turn Card",
		Steps: []cardwire.UpsertCardStep{
			{StepKey: "prep:0", Position: 0, Stage: "in_progress", Label: "Research"},
		},
		Source: "eri",
	}), http.StatusOK)
	expectPoke("PUT card", "eri")

	// 2. PUT /internal/cards/{card_key}/steps/{step_key}
	doCardRequest(t, mux, http.MethodPut, "/internal/cards/turn:abc/steps/chunk:c1", mustMarshalJSON(t, cardwire.UpsertCardStepRequest{
		Position: 1000,
		Stage:    "pending",
		Label:    "Chunk 1",
		Source:   "vanadis",
	}), http.StatusOK)
	expectPoke("PUT step", "vanadis")

	// 3. PATCH /internal/cards/{card_key}/steps/{step_key}
	prose := "Running tests"
	doCardRequest(t, mux, http.MethodPatch, "/internal/cards/turn:abc/steps/chunk:c1", mustMarshalJSON(t, cardwire.PatchCardStepRequest{
		ProseLine: &prose,
		Source:    "vanadis",
	}), http.StatusOK)
	expectPoke("PATCH step", "vanadis")

	// 4. POST /internal/cards/{card_key}/sink
	doCardRequest(t, mux, http.MethodPost, "/internal/cards/turn:abc/sink", nil, http.StatusOK)
	expectPoke("POST sink", "")

	bundle, err := cardStore.GetCardWithSteps(context.Background(), "turn:abc")
	if err != nil {
		t.Fatalf("GetCardWithSteps: %v", err)
	}
	if bundle.Card.Header != "### Turn Card" || bundle.Card.ChannelID != "123456" || bundle.Card.SinkRequestedSeq != 1 {
		t.Fatalf("stored card = %+v, want header=### Turn Card channel=123456 sink_seq=1", bundle.Card)
	}
	if len(bundle.Steps) != 2 || bundle.Steps[0].StepKey != "prep:0" || bundle.Steps[1].StepKey != "chunk:c1" || bundle.Steps[1].ProseLine != "Running tests" {
		t.Fatalf("stored steps = %+v, want prep:0 and chunk:c1 with prose_line=Running tests", bundle.Steps)
	}

	// 5. Publish failure must return 503 Service Unavailable (zero fire-and-forget).
	activeBus = &failingPublishBus{Bus: memBus, err: errors.New("nats down")}
	doCardRequest(t, mux, http.MethodPost, "/internal/cards/turn:abc/sink", nil, http.StatusServiceUnavailable)

	// 6. Unknown card returns 404.
	activeBus = memBus
	doCardRequest(t, mux, http.MethodPost, "/internal/cards/turn:missing/sink", nil, http.StatusNotFound)
}

func TestCardHandlers_ValidationAndUnavailableDeps(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// nil store returns 503 on all 4 endpoints.
	nilMux := http.NewServeMux()
	registerCardRoutes(nilMux, nil, nil)
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPut, "/internal/cards/turn:x"},
		{http.MethodPut, "/internal/cards/turn:x/steps/s1"},
		{http.MethodPatch, "/internal/cards/turn:x/steps/s1"},
		{http.MethodPost, "/internal/cards/turn:x/sink"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(`{}`))
		rec := httptest.NewRecorder()
		nilMux.ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Errorf("%s %s with nil store = %d, want 503", tc.method, tc.path, rec.Code)
		}
	}

	// Real store with nil bus + bad JSON + validation errors + 404s.
	database, err := db.Open(pgtest.NewDSN(t))
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	cardStore := cards.NewSQLStore(database)
	mux := http.NewServeMux()
	registerCardRoutes(mux, cardStore, func() pubsub.Bus { return nil })

	for _, tc := range []struct {
		method string
		path   string
		body   string
		want   int
	}{
		{http.MethodPut, "/internal/cards/turn:bad", "{bad", http.StatusBadRequest},
		{http.MethodPut, "/internal/cards/turn:bad", `{}`, http.StatusBadRequest},
		{http.MethodPut, "/internal/cards/turn:bad", `{"channel_id":"123"}`, http.StatusServiceUnavailable},
		{http.MethodPut, "/internal/cards/turn:bad/steps/s1", "{bad", http.StatusBadRequest},
		{http.MethodPut, "/internal/cards/turn:bad/steps/s1", `{"stage":"bogus"}`, http.StatusBadRequest},
		{http.MethodPut, "/internal/cards/turn:missing/steps/s1", `{"stage":"done"}`, http.StatusNotFound},
		{http.MethodPatch, "/internal/cards/turn:bad/steps/s1", "{bad", http.StatusBadRequest},
		{http.MethodPatch, "/internal/cards/turn:bad/steps/s1", `{}`, http.StatusBadRequest},
		{http.MethodPatch, "/internal/cards/turn:missing/steps/s1", `{"label":"x"}`, http.StatusNotFound},
		{http.MethodPatch, "/internal/cards/turn:bad/steps/missing", `{"label":"x"}`, http.StatusNotFound},
		{http.MethodPost, "/internal/cards/turn:bad/sink", "{bad", http.StatusBadRequest},
	} {
		req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s %s (%s) = %d, want %d; body=%s", tc.method, tc.path, tc.body, rec.Code, tc.want, rec.Body.String())
		}
	}

	// normalizeRoute covers /internal/cards/
	if got := normalizeRoute("/internal/cards/turn:123"); got != "/internal/cards" {
		t.Errorf("normalizeRoute = %q, want /internal/cards", got)
	}

	// startCardConsumer with a valid SQL-backed store and bus, but a nil *discordgo.Session,
	// must NOT subscribe (guards against typed-nil DiscordClient interface).
	memBus := pubsub.NewMemoryBus()
	t.Cleanup(func() { _ = memBus.Close() })
	recBus := &recordingSubscribeBus{Bus: memBus}
	dbStore := db.NewSQLStore(database)
	stopNilSession := startCardConsumer(ctx, dbStore, recBus, nil, "aerial")
	stopNilSession()
	recBus.mu.Lock()
	subsAfterNil := recBus.subCount
	recBus.mu.Unlock()
	if subsAfterNil != 0 {
		t.Fatalf("subCount with nil discord session = %d, want 0", subsAfterNil)
	}

	// With a non-nil session, startCardConsumer subscribes once with agent-scoped wildcard/durable and stop() unsubscribes once.
	stopLive := startCardConsumer(ctx, dbStore, recBus, &discordgo.Session{}, "miorine")
	recBus.mu.Lock()
	subsAfterLive := recBus.subCount
	lastSubj := recBus.lastSubject
	lastDur := recBus.lastDurable
	recBus.mu.Unlock()
	if subsAfterLive != 1 {
		t.Fatalf("subCount with live session = %d, want 1", subsAfterLive)
	}
	if lastSubj != pubsub.CardSyncWildcard("miorine") || lastDur != cards.ConsumerNameForAgent("miorine") {
		t.Fatalf("startCardConsumer subscribed (%q, %q), want (%q, %q)", lastSubj, lastDur, pubsub.CardSyncWildcard("miorine"), cards.ConsumerNameForAgent("miorine"))
	}
	stopLive()
	recBus.mu.Lock()
	unsubsAfterStop := recBus.unsubCount
	recBus.mu.Unlock()
	if unsubsAfterStop != 1 {
		t.Fatalf("unsubCount after stop() = %d, want 1", unsubsAfterStop)
	}
}

type recordingSubscribeSub struct {
	inner      pubsub.Subscription
	mu         *sync.Mutex
	unsubCount *int
}

func (s *recordingSubscribeSub) Unsubscribe() error {
	s.mu.Lock()
	*s.unsubCount++
	s.mu.Unlock()
	return s.inner.Unsubscribe()
}

type recordingSubscribeBus struct {
	pubsub.Bus

	mu          sync.Mutex
	subCount    int
	unsubCount  int
	lastSubject string
	lastDurable string
}

func (b *recordingSubscribeBus) Subscribe(ctx context.Context, subject, durable string, handler pubsub.Handler) (pubsub.Subscription, error) {
	sub, err := b.Bus.Subscribe(ctx, subject, durable, handler)
	if err != nil {
		return nil, err
	}
	b.mu.Lock()
	b.subCount++
	b.lastSubject = subject
	b.lastDurable = durable
	b.mu.Unlock()
	return &recordingSubscribeSub{inner: sub, mu: &b.mu, unsubCount: &b.unsubCount}, nil
}
