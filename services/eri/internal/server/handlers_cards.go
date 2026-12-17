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
	"time"

	"github.com/bwmarrin/discordgo"

	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/services/eri/pkg/approvals"
	"github.com/azylman/aerial/services/eri/pkg/cards"
	"github.com/azylman/aerial/services/eri/pkg/db"
)

const (
	defaultCardConsumerInitialBackoff = time.Second
	defaultCardConsumerMaxBackoff     = 30 * time.Second
	defaultCardPokePublishTimeout     = 3 * time.Second
)

func startCardConsumer(ctx context.Context, store db.Store, bus pubsub.Bus, dgSession *discordgo.Session, agentName string) func() {
	return startCardConsumerWithRetry(ctx, store, bus, dgSession, agentName, defaultCardConsumerInitialBackoff, defaultCardConsumerMaxBackoff)
}

func startCardConsumerWithRetry(
	ctx context.Context,
	store db.Store,
	bus pubsub.Bus,
	dgSession *discordgo.Session,
	agentName string,
	initialBackoff time.Duration,
	maxBackoff time.Duration,
) func() {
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
	if initialBackoff <= 0 {
		initialBackoff = defaultCardConsumerInitialBackoff
	}
	if maxBackoff < initialBackoff {
		maxBackoff = initialBackoff
	}

	runCtx, cancelRun := context.WithCancel(ctx)
	var retryWG sync.WaitGroup

	if err := cardConsumer.Start(runCtx); err != nil && runCtx.Err() == nil {
		log.Printf("[cards] Warning: failed to start card consumer (will retry): %v", err)
		retryWG.Go(func() {
			retryCardConsumerStart(runCtx, cardConsumer, bus, initialBackoff, maxBackoff)
		})
	}

	var stopOnce sync.Once
	stopDone := make(chan struct{})
	stop := func() {
		stopOnce.Do(func() {
			defer close(stopDone)
			cancelRun()
			retryWG.Wait()
			if err := cardConsumer.Stop(); err != nil {
				log.Printf("[cards] Warning: failed to stop card consumer: %v", err)
			}
		})
		<-stopDone
	}
	go func() {
		select {
		case <-ctx.Done():
			stop()
		case <-stopDone:
		}
	}()
	return stop
}

func retryCardConsumerStart(
	ctx context.Context,
	cardConsumer *cards.Consumer,
	bus pubsub.Bus,
	initialBackoff time.Duration,
	maxBackoff time.Duration,
) {
	backoff := initialBackoff
	for {
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}

		if err := pubsub.EnsureCoreStreams(ctx, bus); err != nil && ctx.Err() == nil {
			log.Printf("[cards] Warning: ensure core streams failed during card consumer retry: %v", err)
		}
		if ctx.Err() != nil {
			return
		}
		err := cardConsumer.Start(ctx)
		if err == nil {
			log.Printf("[cards] Card consumer started after retry")
			return
		}
		if ctx.Err() != nil {
			return
		}
		nextBackoff := min(backoff*2, maxBackoff)
		log.Printf("[cards] Warning: card consumer retry failed (next attempt in %s): %v", nextBackoff, err)
		backoff = nextBackoff
	}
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

func resolveApprovalStore(store db.Store) approvals.Store {
	if p, ok := store.(sqlDBProvider); ok {
		if sqlDB := p.SQLDB(); sqlDB != nil {
			return approvals.NewSQLStore(sqlDB)
		}
	}
	return nil
}

// cardPoker publishes card sync wakeups for cards owned by this eri's stack.
type cardPoker struct {
	busFn func() pubsub.Bus
	agent string // normalized subject token for this eri's own agent
}

// registerCardRoutes mounts the card write API. ownAgent is this eri's stack;
// it publishes wakeups only for that stack's cards because its NATS user may
// publish only on its own card subjects. Writers of other stacks' cards
// (vanadis-restate) publish those wakeups themselves.
func registerCardRoutes(mux *http.ServeMux, cardStore cards.Store, busFn func() pubsub.Bus, ownAgent string) {
	poker := cardPoker{busFn: busFn, agent: cardwire.NormalizeCardAgent(ownAgent)}
	mux.HandleFunc("PUT /internal/cards/{card_key}", handleUpsertCard(cardStore, poker))
	mux.HandleFunc("PATCH /internal/cards/{card_key}/steps/{step_key}", handlePatchCardStep(cardStore, poker))
	mux.HandleFunc("POST /internal/cards/{card_key}/sink", handleSinkCard(cardStore, poker))
}

// publishCardPoke wakes this stack's card consumer after a write. A card that
// belongs to another agent is skipped and succeeds: the DB row is saved and
// its writer publishes the wakeup on that agent's subject.
func publishCardPoke(_ http.ResponseWriter, r *http.Request, poker cardPoker, rec cards.CardRecord, source string) bool {
	if cardwire.NormalizeCardAgent(rec.Agent) != poker.agent {
		return true
	}
	var bus pubsub.Bus
	if poker.busFn != nil {
		bus = poker.busFn()
	}
	if bus == nil {
		log.Printf("[cards] warning: event bus unavailable for card %s; reconciler will converge", rec.CardKey)
		return true
	}
	poke := cardwire.CardSyncPoke{
		CardKey:   rec.CardKey,
		Agent:     rec.Agent,
		ChannelID: rec.ChannelID,
		Source:    strings.TrimSpace(source),
	}
	pubCtx, cancel := context.WithTimeout(r.Context(), defaultCardPokePublishTimeout)
	defer cancel()
	if err := bus.Publish(pubCtx, cardwire.CardSyncSubject(rec.Agent, rec.CardKey), "", poke); err != nil {
		log.Printf("[cards] warning: publish sync poke for %s failed (reconciler will converge): %v", rec.CardKey, err)
		return true
	}
	return true
}

func writeCardResponse(w http.ResponseWriter, rec cards.CardRecord) {
	httpkit.WriteJSON(w, http.StatusOK, map[string]any{
		jsonKeyStatus:          "ok",
		"card_key":             rec.CardKey,
		"agent":                cardwire.NormalizeCardAgent(rec.Agent),
		jsonKeyMessageID:       rec.MessageID,
		"sink_requested_seq":   rec.SinkRequestedSeq,
		"sink_applied_seq":     rec.SinkAppliedSeq,
		"render_requested_seq": rec.RenderRequestedSeq,
		"render_applied_seq":   rec.RenderAppliedSeq,
	})
}

func handleUpsertCard(cardStore cards.Store, poker cardPoker) http.HandlerFunc {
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
		if !publishCardPoke(w, r, poker, rec, req.Source) {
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

func handlePatchCardStep(cardStore cards.Store, poker cardPoker) http.HandlerFunc {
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
		if !publishCardPoke(w, r, poker, rec, req.Source) {
			return
		}
		writeCardResponse(w, rec)
	}
}

func handleSinkCard(cardStore cards.Store, poker cardPoker) http.HandlerFunc {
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
		if !publishCardPoke(w, r, poker, rec, req.Source) {
			return
		}
		writeCardResponse(w, rec)
	}
}
