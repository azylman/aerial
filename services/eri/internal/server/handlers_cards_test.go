package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/pgtest"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/pubsubtest"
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
	require.NoError(t, err, "json.Marshal")
	return b
}

func doCardRequest(t *testing.T, mux *http.ServeMux, method, path string, body []byte, wantStatus int) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body == nil {
		req = httptest.NewRequest(method, path, http.NoBody)
	} else {
		req = httptest.NewRequest(method, path, bytes.NewReader(body))
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	require.Equal(t, wantStatus, rec.Code, "%s %s status (body: %s)", method, path, rec.Body.String())
	return rec
}

func TestCardHandlers_EndToEndAndPublishFailure503(t *testing.T) {
	t.Parallel()
	database, err := db.Open(pgtest.NewDSN(t))
	require.NoError(t, err, "open test db")
	t.Cleanup(func() { _ = database.Close() })

	cardStore := cards.NewSQLStore(database)
	memBus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = memBus.Close() })

	var activeBus pubsub.Bus = memBus
	mux := http.NewServeMux()
	registerCardRoutes(mux, cardStore, func() pubsub.Bus { return activeBus }, "aerial")

	type receivedPoke struct {
		subject string
		poke    cardwire.CardSyncPoke
	}
	pokeCh := make(chan receivedPoke, 8)
	sub, err := memBus.Subscribe(context.Background(), cardwire.CardSyncWildcard("aerial"), "test-card-handlers", func(_ context.Context, msg pubsub.Message) error {
		var poke cardwire.CardSyncPoke
		if unmarshalErr := json.Unmarshal(msg.Data(), &poke); unmarshalErr != nil {
			return unmarshalErr
		}
		pokeCh <- receivedPoke{subject: msg.Subject(), poke: poke}
		return msg.Ack()
	})
	require.NoError(t, err, "subscribe memBus")
	t.Cleanup(func() { _ = sub.Unsubscribe() })

	wantSubject := cardwire.CardSyncSubject("aerial", "turn:abc")
	expectPoke := func(label, wantSource string) {
		t.Helper()
		select {
		case got := <-pokeCh:
			require.Equal(t, wantSubject, got.subject, "%s poke subject", label)
			require.Equal(t, "turn:abc", got.poke.CardKey, "%s poke card_key", label)
			require.Equal(t, "123456", got.poke.ChannelID, "%s poke channel_id", label)
			require.Equal(t, wantSource, got.poke.Source, "%s poke source", label)
		case <-time.After(2 * time.Second):
			require.FailNow(t, label+" timed out waiting for CardSyncPoke")
		}
	}

	// 1. PUT /internal/cards/{card_key}
	doCardRequest(t, mux, http.MethodPut, "/internal/cards/turn:abc", mustMarshalJSON(t, cardwire.UpsertCardRequest{
		ChannelID: "123456",
		Header:    "### Turn Card",
		Steps: []cardwire.UpsertCardStep{
			{StepKey: "prep:0", Position: 0, Stage: "in_progress", Label: "Research"},
			{StepKey: "chunk:c1", Position: 1000, Stage: "pending", Label: "Chunk 1"},
		},
		Source: "eri",
	}), http.StatusOK)
	expectPoke("PUT card", "eri")

	// 2. PATCH /internal/cards/{card_key}/steps/{step_key}
	prose := "Running tests"
	doCardRequest(t, mux, http.MethodPatch, "/internal/cards/turn:abc/steps/chunk:c1", mustMarshalJSON(t, cardwire.PatchCardStepRequest{
		ProseLine: &prose,
		Source:    "vanadis",
	}), http.StatusOK)
	expectPoke("PATCH step", "vanadis")

	// 3. POST /internal/cards/{card_key}/sink
	doCardRequest(t, mux, http.MethodPost, "/internal/cards/turn:abc/sink", nil, http.StatusOK)
	expectPoke("POST sink", "")

	bundle, err := cardStore.GetCardWithSteps(context.Background(), "turn:abc")
	require.NoError(t, err, "GetCardWithSteps")
	require.Equal(t, "### Turn Card", bundle.Card.Header, "stored card header")
	require.Equal(t, "123456", bundle.Card.ChannelID, "stored card channel")
	require.EqualValues(t, 1, bundle.Card.SinkRequestedSeq, "stored card sink_seq")
	require.Len(t, bundle.Steps, 2, "stored steps")
	require.Equal(t, "prep:0", bundle.Steps[0].StepKey, "stored steps[0]")
	require.Equal(t, "chunk:c1", bundle.Steps[1].StepKey, "stored steps[1]")
	require.Equal(t, "Running tests", bundle.Steps[1].ProseLine, "stored steps[1] prose_line")

	// 4. Publish failure still returns 200 OK because Postgres already committed render_requested_seq.
	activeBus = &failingPublishBus{Bus: memBus, err: errors.New("nats down")}
	sinkResp := doCardRequest(t, mux, http.MethodPost, "/internal/cards/turn:abc/sink", nil, http.StatusOK)
	var sinkBody map[string]any
	require.NoError(t, json.Unmarshal(sinkResp.Body.Bytes(), &sinkBody), "decode sink response")
	assert.EqualValues(t, 4, sinkBody["render_requested_seq"], "render_requested_seq in response")
	assert.EqualValues(t, 0, sinkBody["render_applied_seq"], "render_applied_seq in response")

	// 5. Unknown card returns 404.
	activeBus = memBus
	doCardRequest(t, mux, http.MethodPost, "/internal/cards/turn:missing/sink", nil, http.StatusNotFound)
}

func TestCardHandlers_ValidationAndUnavailableDeps(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	// nil store returns 503 on all 3 endpoints.
	nilMux := http.NewServeMux()
	registerCardRoutes(nilMux, nil, nil, "aerial")
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodPut, "/internal/cards/turn:x"},
		{http.MethodPatch, "/internal/cards/turn:x/steps/s1"},
		{http.MethodPost, "/internal/cards/turn:x/sink"},
	} {
		req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(`{}`))
		rec := httptest.NewRecorder()
		nilMux.ServeHTTP(rec, req)
		assert.Equal(t, http.StatusServiceUnavailable, rec.Code, "%s %s with nil store", tc.method, tc.path)
	}

	// Real store with nil bus + bad JSON + validation errors + 404s.
	database, err := db.Open(pgtest.NewDSN(t))
	require.NoError(t, err, "open test db")
	t.Cleanup(func() { _ = database.Close() })
	cardStore := cards.NewSQLStore(database)
	mux := http.NewServeMux()
	registerCardRoutes(mux, cardStore, func() pubsub.Bus { return nil }, "aerial")

	for _, tc := range []struct {
		method string
		path   string
		body   string
		want   int
	}{
		{http.MethodPut, "/internal/cards/turn:bad", "{bad", http.StatusBadRequest},
		{http.MethodPut, "/internal/cards/turn:bad", `{}`, http.StatusBadRequest},
		{http.MethodPut, "/internal/cards/turn:bad", `{"channel_id":"123"}`, http.StatusOK},
		{http.MethodPatch, "/internal/cards/turn:bad/steps/s1", "{bad", http.StatusBadRequest},
		{http.MethodPatch, "/internal/cards/turn:bad/steps/s1", `{}`, http.StatusBadRequest},
		{http.MethodPatch, "/internal/cards/turn:missing/steps/s1", `{"label":"x"}`, http.StatusNotFound},
		{http.MethodPatch, "/internal/cards/turn:bad/steps/missing", `{"label":"x"}`, http.StatusNotFound},
		{http.MethodPost, "/internal/cards/turn:bad/sink", "{bad", http.StatusBadRequest},
	} {
		req := httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		assert.Equal(t, tc.want, rec.Code, "%s %s (%s) (body: %s)", tc.method, tc.path, tc.body, rec.Body.String())
	}

	// normalizeRoute covers /internal/cards/
	assert.Equal(t, "/internal/cards", normalizeRoute("/internal/cards/turn:123"), "normalizeRoute")

	// startCardConsumer with a valid SQL-backed store and bus, but a nil *discordgo.Session,
	// must NOT subscribe (guards against typed-nil DiscordClient interface).
	memBus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = memBus.Close() })
	recBus := &recordingSubscribeBus{Bus: memBus}
	dbStore := db.NewSQLStore(database)
	stopNilSession := startCardConsumer(ctx, dbStore, recBus, nil, "aerial")
	stopNilSession()
	recBus.mu.Lock()
	subsAfterNil := recBus.subCount
	recBus.mu.Unlock()
	require.Equal(t, 0, subsAfterNil, "subCount with nil discord session")

	// With a non-nil session, startCardConsumer subscribes once with agent-scoped wildcard/durable and stop() unsubscribes once.
	stopLive := startCardConsumer(ctx, dbStore, recBus, &discordgo.Session{}, "miorine")
	recBus.mu.Lock()
	subsAfterLive := recBus.subCount
	lastSubj := recBus.lastSubject
	lastDur := recBus.lastDurable
	recBus.mu.Unlock()
	require.Equal(t, 1, subsAfterLive, "subCount with live session")
	require.Equal(t, cardwire.CardSyncWildcard("miorine"), lastSubj, "startCardConsumer subject")
	require.Equal(t, cards.ConsumerNameForAgent("miorine"), lastDur, "startCardConsumer durable")
	stopLive()
	recBus.mu.Lock()
	unsubsAfterStop := recBus.unsubCount
	recBus.mu.Unlock()
	require.Equal(t, 1, unsubsAfterStop, "unsubCount after stop()")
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

// ownSubjectBus records published subjects and rejects any subject outside
// allowedPrefix, the way NATS rejects a publish outside eri's own card subjects.
type ownSubjectBus struct {
	pubsub.Bus

	allowedPrefix string
	mu            sync.Mutex
	subjects      []string
}

func (b *ownSubjectBus) Publish(_ context.Context, subject, _ string, _ any) error {
	if !strings.HasPrefix(subject, b.allowedPrefix) {
		return errors.New("permissions violation for publish to " + subject)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.subjects = append(b.subjects, subject)
	return nil
}

func (b *ownSubjectBus) published() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.subjects...)
}

func TestCardHandlers_PublishesOnlyOwnAgentCards(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		cardAgent     string
		wantAgent     string
		wantPublished []string
	}{
		{
			name:      "own agent card publishes on every write",
			cardAgent: "aerial",
			wantAgent: "aerial",
			wantPublished: []string{
				"aerial.coalesced.cards.aerial.build_x",
				"aerial.coalesced.cards.aerial.build_x",
				"aerial.coalesced.cards.aerial.build_x",
			},
		},
		{name: "foreign agent card saves without publishing", cardAgent: "other-agent", wantAgent: "other-agent", wantPublished: nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			database, err := db.Open(pgtest.NewDSN(t))
			require.NoError(t, err)
			t.Cleanup(func() { _ = database.Close() })
			cardStore := cards.NewSQLStore(database)
			bus := &ownSubjectBus{allowedPrefix: "aerial.coalesced.cards.aerial."}
			mux := http.NewServeMux()
			registerCardRoutes(mux, cardStore, func() pubsub.Bus { return bus }, "Aerial")

			prose := "Running tests"
			requests := []struct {
				method string
				path   string
				body   []byte
			}{
				{http.MethodPut, "/internal/cards/build:x", mustMarshalJSON(t, cardwire.UpsertCardRequest{Agent: tc.cardAgent, ChannelID: "123456", Header: "Build", Steps: []cardwire.UpsertCardStep{{StepKey: "chunk:c1", Position: 1, Stage: "pending", Label: "Chunk 1"}}})},
				{http.MethodPatch, "/internal/cards/build:x/steps/chunk:c1", mustMarshalJSON(t, cardwire.PatchCardStepRequest{ProseLine: &prose})},
				{http.MethodPost, "/internal/cards/build:x/sink", nil},
			}
			for _, req := range requests {
				var body io.Reader = http.NoBody
				if req.body != nil {
					body = bytes.NewReader(req.body)
				}
				rec := httptest.NewRecorder()
				mux.ServeHTTP(rec, httptest.NewRequest(req.method, req.path, body))
				require.Equal(t, http.StatusOK, rec.Code, "%s %s body=%s", req.method, req.path, rec.Body.String())
				var resp struct {
					Agent   string `json:"agent"`
					CardKey string `json:"card_key"`
				}
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
				assert.Equal(t, tc.wantAgent, resp.Agent, "%s %s response agent", req.method, req.path)
				assert.Equal(t, "build:x", resp.CardKey)
			}
			assert.Equal(t, tc.wantPublished, bus.published())

			bundle, err := cardStore.GetCardWithSteps(context.Background(), "build:x")
			require.NoError(t, err)
			assert.Equal(t, tc.wantAgent, bundle.Card.Agent)
			assert.Equal(t, int64(1), bundle.Card.SinkRequestedSeq)
		})
	}
}

type flakySubscribeBus struct {
	*recordingSubscribeBus

	failAttempts int
	failErr      error
	ensureErr    error

	mu          sync.Mutex
	attempts    int
	ensureCalls int
}

func (b *flakySubscribeBus) EnsureCoreStreams(ctx context.Context) error {
	b.mu.Lock()
	b.ensureCalls++
	err := b.ensureErr
	b.mu.Unlock()
	if err != nil {
		return err
	}
	return b.recordingSubscribeBus.EnsureCoreStreams(ctx)
}

func (b *flakySubscribeBus) Subscribe(ctx context.Context, subject, durable string, handler pubsub.Handler) (pubsub.Subscription, error) {
	b.mu.Lock()
	b.attempts++
	attempt := b.attempts
	failAttempts := b.failAttempts
	failErr := b.failErr
	b.mu.Unlock()
	if attempt <= failAttempts {
		return nil, failErr
	}
	return b.recordingSubscribeBus.Subscribe(ctx, subject, durable, handler)
}

func (b *flakySubscribeBus) attemptCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.attempts
}

func (b *flakySubscribeBus) ensureCallCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ensureCalls
}

func TestStartCardConsumerWithRetry_RecoversAfterTransientFailures(t *testing.T) {
	t.Parallel()
	database, err := db.Open(pgtest.NewDSN(t))
	require.NoError(t, err, "open test db")
	t.Cleanup(func() { _ = database.Close() })

	memBus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = memBus.Close() })
	recBus := &recordingSubscribeBus{Bus: memBus}
	flakyBus := &flakySubscribeBus{
		recordingSubscribeBus: recBus,
		failAttempts:          2,
		failErr:               context.DeadlineExceeded,
	}
	dbStore := db.NewSQLStore(database)

	stop := startCardConsumerWithRetry(t.Context(), dbStore, flakyBus, &discordgo.Session{}, "miorine", time.Millisecond, 4*time.Millisecond)
	t.Cleanup(stop)

	require.Eventually(t, func() bool {
		recBus.mu.Lock()
		defer recBus.mu.Unlock()
		return recBus.subCount == 1
	}, 2*time.Second, time.Millisecond, "card consumer should subscribe after transient failures")

	assert.Equal(t, 3, flakyBus.attemptCount(), "subscribe attempts before success")
	assert.Equal(t, 2, flakyBus.ensureCallCount(), "EnsureCoreStreams calls during retries")
	recBus.mu.Lock()
	lastSubj := recBus.lastSubject
	lastDur := recBus.lastDurable
	recBus.mu.Unlock()
	assert.Equal(t, cardwire.CardSyncWildcard("miorine"), lastSubj, "retry subscription subject")
	assert.Equal(t, cards.ConsumerNameForAgent("miorine"), lastDur, "retry subscription durable")

	stop()
	recBus.mu.Lock()
	unsubs := recBus.unsubCount
	recBus.mu.Unlock()
	assert.Equal(t, 1, unsubs, "stop should unsubscribe once")
}

func TestStartCardConsumerWithRetry_CleanCancelWhileRetrying(t *testing.T) {
	t.Parallel()
	database, err := db.Open(pgtest.NewDSN(t))
	require.NoError(t, err, "open test db")
	t.Cleanup(func() { _ = database.Close() })

	memBus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = memBus.Close() })
	recBus := &recordingSubscribeBus{Bus: memBus}
	flakyBus := &flakySubscribeBus{
		recordingSubscribeBus: recBus,
		failAttempts:          1 << 30,
		failErr:               context.DeadlineExceeded,
		ensureErr:             context.DeadlineExceeded,
	}
	dbStore := db.NewSQLStore(database)

	stop := startCardConsumerWithRetry(t.Context(), dbStore, flakyBus, &discordgo.Session{}, "aerial", time.Millisecond, 2*time.Millisecond)

	require.Eventually(t, func() bool {
		return flakyBus.attemptCount() >= 2
	}, 2*time.Second, time.Millisecond, "card consumer should enter retry loop")

	done := make(chan struct{})
	go func() {
		stop()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "stop() hung while card consumer was retrying")
	}
}

func TestStartCardConsumerWithRetry_ParentContextCancelUnsubscribes(t *testing.T) {
	t.Parallel()
	database, err := db.Open(pgtest.NewDSN(t))
	require.NoError(t, err, "open test db")
	t.Cleanup(func() { _ = database.Close() })

	memBus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = memBus.Close() })
	recBus := &recordingSubscribeBus{Bus: memBus}
	flakyBus := &flakySubscribeBus{
		recordingSubscribeBus: recBus,
		failAttempts:          1,
		failErr:               context.DeadlineExceeded,
	}
	dbStore := db.NewSQLStore(database)

	ctx, cancel := context.WithCancel(t.Context())
	stop := startCardConsumerWithRetry(ctx, dbStore, flakyBus, &discordgo.Session{}, "aerial", time.Millisecond, 2*time.Millisecond)
	t.Cleanup(stop)

	require.Eventually(t, func() bool {
		recBus.mu.Lock()
		defer recBus.mu.Unlock()
		return recBus.subCount == 1
	}, 2*time.Second, time.Millisecond, "card consumer should subscribe after transient failure")

	cancel()

	require.Eventually(t, func() bool {
		recBus.mu.Lock()
		defer recBus.mu.Unlock()
		return recBus.unsubCount == 1
	}, 2*time.Second, time.Millisecond, "cancelling parent context should unsubscribe without calling stop()")
}

func TestRetryCardConsumerStart_ContextCancelExitsLoop(t *testing.T) {
	t.Parallel()
	database, err := db.Open(pgtest.NewDSN(t))
	require.NoError(t, err, "open test db")
	t.Cleanup(func() { _ = database.Close() })

	memBus := pubsubtest.NewMemoryBus()
	t.Cleanup(func() { _ = memBus.Close() })
	recBus := &recordingSubscribeBus{Bus: memBus}
	flakyBus := &flakySubscribeBus{
		recordingSubscribeBus: recBus,
		failAttempts:          1 << 30,
		failErr:               context.DeadlineExceeded,
	}
	cardConsumer, err := cards.NewConsumer(cards.ConsumerConfig{
		Agent:   "aerial",
		Store:   cards.NewSQLStore(database),
		Bus:     flakyBus,
		Discord: cards.NewSessionClient(&discordgo.Session{}),
	})
	require.NoError(t, err, "new card consumer")

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		retryCardConsumerStart(ctx, cardConsumer, flakyBus, time.Millisecond, 2*time.Millisecond)
		close(done)
	}()

	require.Eventually(t, func() bool {
		return flakyBus.attemptCount() >= 2
	}, 2*time.Second, time.Millisecond, "retry loop should attempt Subscribe")

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "retryCardConsumerStart did not exit after context cancellation")
	}
}
