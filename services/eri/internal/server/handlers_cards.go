package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"

	"github.com/bwmarrin/discordgo"

	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/services/eri/pkg/cards"
	"github.com/azylman/aerial/services/eri/pkg/db"
)

func startCardConsumer(ctx context.Context, store db.Store, bus pubsub.Bus, dgSession *discordgo.Session, agentName string) func() {
	cardStore := resolveCardStore(store)
	if cardStore == nil || bus == nil || dgSession == nil {
		return func() {}
	}
	cardConsumer, err := cards.NewConsumer(cards.ConsumerConfig{
		Agent:   agentName,
		Store:   cardStore,
		Bus:     bus,
		Discord: cards.NewSessionClient(dgSession),
	})
	if err != nil {
		log.Printf("[cards] Warning: failed to initialize card consumer: %v", err)
		return func() {}
	}
	if err := cardConsumer.Start(ctx); err != nil {
		log.Printf("[cards] Warning: failed to start card consumer: %v", err)
		return func() {}
	}
	var stopOnce sync.Once
	stopDone := make(chan struct{})
	stop := func() {
		stopOnce.Do(func() {
			defer close(stopDone)
			if err := cardConsumer.Stop(); err != nil {
				log.Printf("[cards] Warning: failed to stop card consumer: %v", err)
			}
		})
		<-stopDone
	}
	go func() {
		<-ctx.Done()
		stop()
	}()
	return stop
}

type sqlDBProvider interface {
	SQLDB() *sql.DB
}

func resolveCardStore(store db.Store) cards.Store {
	if p, ok := store.(sqlDBProvider); ok {
		if sqlDB := p.SQLDB(); sqlDB != nil {
			return cards.NewSQLStore(sqlDB)
		}
	}
	return nil
}

func registerCardRoutes(mux *http.ServeMux, cardStore cards.Store, busFn func() pubsub.Bus) {
	mux.HandleFunc("PUT /internal/cards/{card_key}", handleUpsertCard(cardStore, busFn))
	mux.HandleFunc("PUT /internal/cards/{card_key}/steps/{step_key}", handleUpsertCardStep(cardStore, busFn))
	mux.HandleFunc("PATCH /internal/cards/{card_key}/steps/{step_key}", handlePatchCardStep(cardStore, busFn))
	mux.HandleFunc("POST /internal/cards/{card_key}/sink", handleSinkCard(cardStore, busFn))
}

func publishCardPoke(w http.ResponseWriter, r *http.Request, busFn func() pubsub.Bus, rec cards.CardRecord, source string) bool {
	var bus pubsub.Bus
	if busFn != nil {
		bus = busFn()
	}
	if bus == nil {
		log.Printf("[cards] event bus unavailable for card %s", rec.CardKey)
		writeErr(w, http.StatusServiceUnavailable, "Event bus unavailable")
		return false
	}
	poke := pubsub.CardSyncPoke{
		CardKey:   rec.CardKey,
		Agent:     rec.Agent,
		ChannelID: rec.ChannelID,
		Source:    strings.TrimSpace(source),
	}
	if err := bus.Publish(r.Context(), pubsub.CardSyncSubject(rec.Agent, rec.CardKey), "", poke); err != nil {
		log.Printf("[cards] publish sync poke for %s failed: %v", rec.CardKey, err)
		writeErr(w, http.StatusServiceUnavailable, "Failed to publish card sync event")
		return false
	}
	return true
}

func writeCardResponse(w http.ResponseWriter, rec cards.CardRecord) {
	httpkit.WriteJSON(w, http.StatusOK, map[string]any{
		jsonKeyStatus:        "ok",
		"card_key":           rec.CardKey,
		jsonKeyMessageID:     rec.MessageID,
		"sink_requested_seq": rec.SinkRequestedSeq,
		"sink_applied_seq":   rec.SinkAppliedSeq,
	})
}

func handleUpsertCard(cardStore cards.Store, busFn func() pubsub.Bus) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if cardStore == nil {
			writeErr(w, http.StatusServiceUnavailable, "Card store unavailable")
			return
		}
		cardKey := strings.TrimSpace(r.PathValue("card_key"))
		if cardKey == "" {
			writeErr(w, http.StatusBadRequest, "card_key is required")
			return
		}
		var req cardwire.UpsertCardRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeErr(w, http.StatusBadRequest, "Invalid payload: "+err.Error())
			return
		}
		if err := req.Validate(); err != nil {
			writeErr(w, http.StatusBadRequest, "Invalid payload: "+err.Error())
			return
		}
		rec, err := cardStore.UpsertCard(r.Context(), cardKey, req)
		if err != nil {
			log.Printf("[cards] upsert card %s failed: %v", cardKey, err)
			writeErr(w, http.StatusInternalServerError, "Failed to persist card")
			return
		}
		if !publishCardPoke(w, r, busFn, rec, req.Source) {
			return
		}
		writeCardResponse(w, rec)
	}
}

func decodeCardStepReq[T interface{ Validate() error }](w http.ResponseWriter, r *http.Request, cardStore cards.Store) (string, string, T, bool) {
	var zero T
	if cardStore == nil {
		writeErr(w, http.StatusServiceUnavailable, "Card store unavailable")
		return "", "", zero, false
	}
	cardKey := strings.TrimSpace(r.PathValue("card_key"))
	stepKey := strings.TrimSpace(r.PathValue("step_key"))
	if cardKey == "" || stepKey == "" {
		writeErr(w, http.StatusBadRequest, "card_key and step_key are required")
		return "", "", zero, false
	}
	var req T
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid payload: "+err.Error())
		return "", "", zero, false
	}
	if err := req.Validate(); err != nil {
		writeErr(w, http.StatusBadRequest, "Invalid payload: "+err.Error())
		return "", "", zero, false
	}
	return cardKey, stepKey, req, true
}

func handleUpsertCardStep(cardStore cards.Store, busFn func() pubsub.Bus) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cardKey, stepKey, req, ok := decodeCardStepReq[cardwire.UpsertCardStepRequest](w, r, cardStore)
		if !ok {
			return
		}
		rec, err := cardStore.UpsertStep(r.Context(), cardKey, stepKey, req)
		if errors.Is(err, cards.ErrCardNotFound) {
			writeErr(w, http.StatusNotFound, "Card not found")
			return
		}
		if err != nil {
			log.Printf("[cards] upsert step %s/%s failed: %v", cardKey, stepKey, err)
			writeErr(w, http.StatusInternalServerError, "Failed to persist card step")
			return
		}
		if !publishCardPoke(w, r, busFn, rec, req.Source) {
			return
		}
		writeCardResponse(w, rec)
	}
}

func handlePatchCardStep(cardStore cards.Store, busFn func() pubsub.Bus) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		cardKey, stepKey, req, ok := decodeCardStepReq[cardwire.PatchCardStepRequest](w, r, cardStore)
		if !ok {
			return
		}
		rec, err := cardStore.PatchStep(r.Context(), cardKey, stepKey, req)
		switch {
		case errors.Is(err, cards.ErrCardNotFound):
			writeErr(w, http.StatusNotFound, "Card not found")
			return
		case errors.Is(err, cards.ErrStepNotFound):
			writeErr(w, http.StatusNotFound, "Card step not found")
			return
		case err != nil:
			log.Printf("[cards] patch step %s/%s failed: %v", cardKey, stepKey, err)
			writeErr(w, http.StatusInternalServerError, "Failed to patch card step")
			return
		}
		if !publishCardPoke(w, r, busFn, rec, req.Source) {
			return
		}
		writeCardResponse(w, rec)
	}
}

func handleSinkCard(cardStore cards.Store, busFn func() pubsub.Bus) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if cardStore == nil {
			writeErr(w, http.StatusServiceUnavailable, "Card store unavailable")
			return
		}
		cardKey := strings.TrimSpace(r.PathValue("card_key"))
		if cardKey == "" {
			writeErr(w, http.StatusBadRequest, "card_key is required")
			return
		}
		var req cardwire.SinkCardRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
			writeErr(w, http.StatusBadRequest, "Invalid payload: "+err.Error())
			return
		}
		rec, err := cardStore.RequestSink(r.Context(), cardKey)
		if errors.Is(err, cards.ErrCardNotFound) {
			writeErr(w, http.StatusNotFound, "Card not found")
			return
		}
		if err != nil {
			log.Printf("[cards] sink card %s failed: %v", cardKey, err)
			writeErr(w, http.StatusInternalServerError, "Failed to request card sink")
			return
		}
		if !publishCardPoke(w, r, busFn, rec, req.Source) {
			return
		}
		writeCardResponse(w, rec)
	}
}
