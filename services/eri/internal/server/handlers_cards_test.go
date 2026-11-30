package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/azylman/aerial/pkg/eriwire"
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

	// 1. PUT /internal/cards/{card_key}
	body := mustMarshalJSON(t, eriwire.UpsertCardRequest{
		ChannelID: "123456",
		Header:    "### Turn Card",
		Steps: []eriwire.UpsertCardStep{
			{StepKey: "prep:0", Position: 0, Stage: "in_progress", Label: "Research"},
		},
		Source: "eri",
	})
	req := httptest.NewRequest(http.MethodPut, "/internal/cards/turn:abc", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT card status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}

	// 2. PUT /internal/cards/{card_key}/steps/{step_key}
	stepBody := mustMarshalJSON(t, eriwire.UpsertCardStepRequest{
		Position: 1000,
		Stage:    "pending",
		Label:    "Chunk 1",
		Source:   "vanadis",
	})
	req = httptest.NewRequest(http.MethodPut, "/internal/cards/turn:abc/steps/chunk:c1", bytes.NewReader(stepBody))
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT step status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}

	// 3. PATCH /internal/cards/{card_key}/steps/{step_key}
	prose := "Running tests"
	patchBody := mustMarshalJSON(t, eriwire.PatchCardStepRequest{
		ProseLine: &prose,
		Source:    "vanadis",
	})
	req = httptest.NewRequest(http.MethodPatch, "/internal/cards/turn:abc/steps/chunk:c1", bytes.NewReader(patchBody))
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH step status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}

	// 4. POST /internal/cards/{card_key}/sink
	req = httptest.NewRequest(http.MethodPost, "/internal/cards/turn:abc/sink", http.NoBody)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST sink status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}

	// 5. Publish failure must return 503 Service Unavailable (zero fire-and-forget).
	activeBus = &failingPublishBus{Bus: memBus, err: errors.New("nats down")}
	req = httptest.NewRequest(http.MethodPost, "/internal/cards/turn:abc/sink", http.NoBody)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("POST sink with failing bus status = %d, want 503; body=%s", rec.Code, rec.Body.String())
	}

	// 6. Unknown card returns 404.
	activeBus = memBus
	req = httptest.NewRequest(http.MethodPost, "/internal/cards/turn:missing/sink", http.NoBody)
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("POST sink missing card status = %d, want 404; body=%s", rec.Code, rec.Body.String())
	}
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

	// startCardConsumer with nil dependencies is a safe no-op.
	stop := startCardConsumer(ctx, nil, nil, nil)
	stop()
}
