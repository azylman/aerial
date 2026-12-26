package router

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/pubsubtest"
)

type failingHindsightBus struct {
	pubsub.Bus
}

func (failingHindsightBus) Publish(context.Context, string, string, any) error {
	return errors.New("nats down")
}

func TestHandleHindsightWebhook(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		header    string
		nilBus    bool
		failBus   bool
		wantCode  int
		wantTopic string
		wantID    string
	}{
		{"retain", `{"event_id":"e1","event":"retain.completed","bank_id":"b"}`, "", false, false, http.StatusAccepted, "aerial.events.hindsight.retain_completed", "e1"},
		{"consolidation", `{"event_id":"e2","event":"consolidation.completed","bank_id":"b"}`, "", false, false, http.StatusAccepted, "aerial.events.hindsight.consolidation_completed", "e2"},
		{"mental model", `{"event_id":"e3","event":"mental_model.refreshed","bank_id":"b","data":{"mental_model_id":"m"}}`, "", false, false, http.StatusAccepted, "aerial.events.hindsight.mental_model_refreshed", "e3"},
		{"defense header id", `{"event":"memory_defense.triggered","bank_id":"b"}`, "hdr-1", false, false, http.StatusAccepted, "aerial.events.hindsight.memory_defense_triggered", "hdr-1"},
		{"bad json", `{`, "", false, false, http.StatusBadRequest, "", ""},
		{"missing bank", `{"event":"retain.completed"}`, "", false, false, http.StatusBadRequest, "", ""},
		{"nil bus", `{"event":"retain.completed","bank_id":"b"}`, "", true, false, http.StatusServiceUnavailable, "", ""},
		{"publish fails", `{"event":"retain.completed","bank_id":"b"}`, "", false, true, http.StatusServiceUnavailable, "", ""},
	}
	for _, tc := range tests {
		for _, path := range []string{"/webhooks/hindsight", "/api/webhooks/hindsight"} {
			t.Run(tc.name+path, func(t *testing.T) {
				srv := NewRouterServer(fixedConfig(Config{}), nil)
				var tracker *eventTracker
				switch {
				case tc.failBus:
					srv.SetEventBus(failingHindsightBus{})
				case !tc.nilBus:
					mem := pubsubtest.NewMemoryBus()
					defer mem.Close()
					tracker = newEventTracker(t, mem, "aerial.events.>", "hs-test")
					srv.SetEventBus(mem)
				}
				req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(tc.body))
				if tc.header != "" {
					req.Header.Set("X-Hindsight-Event-Id", tc.header)
				}
				rec := httptest.NewRecorder()
				srv.Routes().ServeHTTP(rec, req)
				require.Equal(t, tc.wantCode, rec.Code)
				if tracker != nil && tc.wantCode == http.StatusAccepted {
					events, topics := tracker.waitEvents(t, 1)
					assert.Equal(t, tc.wantTopic, topics[0])
					assert.Equal(t, tc.wantID, events[0].EventID)
					assert.Equal(t, "hindsight", events[0].Source)
				}
			})
		}
	}
}
