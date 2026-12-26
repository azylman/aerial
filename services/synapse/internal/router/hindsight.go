package router

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/services/synapse/internal/alerts"
)

// handleHindsightWebhook receives Hindsight webhook deliveries and publishes them to
// AERIAL_EVENTS. It returns 503 on a nil bus or publish failure so Hindsight retries.
func (s *RouterServer) handleHindsightWebhook(w http.ResponseWriter, r *http.Request) {
	body, ok := readWebhookBody(w, r, 1<<20)
	if !ok {
		return
	}
	var req alerts.HindsightWebhookEvent
	if err := json.Unmarshal(body, &req); err != nil {
		httpkit.WriteJSON(w, http.StatusBadRequest, map[string]string{fieldError: errMsgInvalidJSONPayload})
		return
	}
	ev, err := alerts.TranslateHindsightWebhook(req, r.Header.Get("X-Hindsight-Event-Id"))
	if err != nil {
		httpkit.WriteJSON(w, http.StatusBadRequest, map[string]string{fieldError: "missing required fields"})
		return
	}
	if s == nil || s.bus == nil {
		httpkit.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{fieldError: "event bus unavailable"})
		return
	}
	if err := alerts.PublishHindsightEvent(r.Context(), s.bus, ev); err != nil {
		slog.ErrorContext(r.Context(), "[synapse] [hindsight] publish failed", "event_type", ev.EventType, "error", err)
		httpkit.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{fieldError: "failed to publish event"})
		return
	}
	httpkit.WriteJSON(w, http.StatusAccepted, map[string]any{
		fieldStatus:  statusAccepted,
		"event_id":   ev.EventID,
		"event_type": ev.EventType,
		"targets":    ev.Targets,
	})
}
