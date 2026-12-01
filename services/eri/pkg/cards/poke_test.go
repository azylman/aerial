package cards

import (
	"encoding/json"
	"testing"

	"github.com/azylman/aerial/pkg/pubsub"
)

func TestCardSyncPoke_JSONWireFormat(t *testing.T) {
	t.Parallel()

	poke := CardSyncPoke{
		CardKey: "build:b-1", Agent: "aerial", ChannelID: "ch-1", BuildID: "b-1", LegacyMessageID: "m-1", Source: "vanadis",
	}
	wantJSON := `{"card_key":"build:b-1","agent":"aerial","channel_id":"ch-1","build_id":"b-1","legacy_message_id":"m-1","source":"vanadis"}`
	b, err := json.Marshal(poke)
	if err != nil {
		t.Fatalf("Marshal(CardSyncPoke): %v", err)
	}
	if string(b) != wantJSON {
		t.Errorf("CardSyncPoke wire JSON mismatch:\ngot:  %s\nwant: %s", string(b), wantJSON)
	}
}

func TestCardSyncSubject(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		agentName    string
		cardKey      string
		wantSubj     string
		wantWildcard string
		wantSpan     string
	}{
		{
			name:         "default empty agent build key",
			agentName:    "",
			cardKey:      "build:build-123",
			wantSubj:     "aerial.coalesced.cards.aerial.build_build-123",
			wantWildcard: "aerial.coalesced.cards.aerial.>",
			wantSpan:     "aerial.coalesced.cards.*",
		},
		{
			name:         "named agent checklist key",
			agentName:    "miorine",
			cardKey:      "checklist:miorine:ch-42",
			wantSubj:     "aerial.coalesced.cards.miorine.checklist_miorine_ch-42",
			wantWildcard: "aerial.coalesced.cards.miorine.>",
			wantSpan:     "aerial.coalesced.cards.*",
		},
		{
			name:         "uppercase agent sanitized and lowercased",
			agentName:    " Suletta! ",
			cardKey:      "turn:t-1",
			wantSubj:     "aerial.coalesced.cards.suletta.turn_t-1",
			wantWildcard: "aerial.coalesced.cards.suletta.>",
			wantSpan:     "aerial.coalesced.cards.*",
		},
		{
			name:         "punctuation only agent falls back to default",
			agentName:    "...",
			cardKey:      "turn:t-2",
			wantSubj:     "aerial.coalesced.cards.aerial.turn_t-2",
			wantWildcard: "aerial.coalesced.cards.aerial.>",
			wantSpan:     "aerial.coalesced.cards.*",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := CardSyncSubject(tc.agentName, tc.cardKey)
			if got != tc.wantSubj {
				t.Errorf("CardSyncSubject(%q, %q) = %q, want %q", tc.agentName, tc.cardKey, got, tc.wantSubj)
			}
			if gotWildcard := CardSyncWildcard(tc.agentName); gotWildcard != tc.wantWildcard {
				t.Errorf("CardSyncWildcard(%q) = %q, want %q", tc.agentName, gotWildcard, tc.wantWildcard)
			}
			if gotSpan := pubsub.SpanSubject(got); gotSpan != tc.wantSpan {
				t.Errorf("SpanSubject(%q) = %q, want %q", got, gotSpan, tc.wantSpan)
			}
		})
	}
}
