package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/services/eri/pkg/cards"
)

func TestInternalCardsEndpoints(t *testing.T) {
	t.Parallel()
	sqlDB := newTestDB(t)
	cardStore := cards.NewSQLStore(sqlDB)
	bus := pubsub.NewMemoryBus()
	defer bus.Close()

	pokeCh := make(chan pubsub.CardSyncPoke, 4)
	sub, err := bus.Subscribe(context.Background(), pubsub.SubjectAerialCoalescedCardPrefix+">", "test-cards", func(_ context.Context, msg pubsub.Message) error {
		var p pubsub.CardSyncPoke
		if uErr := json.Unmarshal(msg.Data(), &p); uErr == nil {
			pokeCh <- p
		}
		return msg.Ack()
	})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer sub.Unsubscribe()

	checklistHandler := handleInternalCardsChecklist(cardStore, func() pubsub.Bus { return bus })
	handoffHandler := handleInternalCardsHandoff(cardStore, func() pubsub.Bus { return bus })

	// PUT /internal/cards/checklist happy path
	reqBody := `{"card_key":"turn:http-1","agent":"aerial","channel_id":"chan-1","checklist":{"title":"Test"}}`
	req := httptest.NewRequest(http.MethodPut, "/internal/cards/checklist", bytes.NewBufferString(reqBody))
	rec := httptest.NewRecorder()
	checklistHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("checklist status = %d, want 200; body=%s", rec.Code, rec.Body.String())
	}
	p1 := <-pokeCh
	if p1.Source != "eri.checklist" || p1.CardKey != "turn:http-1" {
		t.Fatalf("unexpected checklist poke: %+v", p1)
	}

	// POST /internal/cards/handoff happy path
	handoffBody := `{"card_key":"turn:http-1","agent":"aerial","channel_id":"chan-1","build_id":"build-99"}`
	hReq := httptest.NewRequest(http.MethodPost, "/internal/cards/handoff", bytes.NewBufferString(handoffBody))
	hRec := httptest.NewRecorder()
	handoffHandler.ServeHTTP(hRec, hReq)
	if hRec.Code != http.StatusOK {
		t.Fatalf("handoff status = %d, want 200; body=%s", hRec.Code, hRec.Body.String())
	}
	p2 := <-pokeCh
	if p2.Source != "eri.handoff" || p2.BuildID != "build-99" {
		t.Fatalf("unexpected handoff poke: %+v", p2)
	}
}

func TestInternalCardsPublishFailureReturns503(t *testing.T) {
	t.Parallel()
	sqlDB := newTestDB(t)
	cardStore := cards.NewSQLStore(sqlDB)
	closedBus := pubsub.NewMemoryBus()
	_ = closedBus.Close()

	checklistHandler := handleInternalCardsChecklist(cardStore, func() pubsub.Bus { return closedBus })
	req := httptest.NewRequest(http.MethodPut, "/internal/cards/checklist", bytes.NewBufferString(`{"card_key":"turn:fail","channel_id":"chan-1","checklist":{"title":"Fail"}}`))
	rec := httptest.NewRecorder()
	checklistHandler.ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("checklist publish failure status = %d, want 503", rec.Code)
	}

	handoffHandler := handleInternalCardsHandoff(cardStore, func() pubsub.Bus { return nil })
	hReq := httptest.NewRequest(http.MethodPost, "/internal/cards/handoff", bytes.NewBufferString(`{"card_key":"turn:fail","build_id":"b1"}`))
	hRec := httptest.NewRecorder()
	handoffHandler.ServeHTTP(hRec, hReq)
	if hRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("handoff nil bus status = %d, want 503", hRec.Code)
	}
}
