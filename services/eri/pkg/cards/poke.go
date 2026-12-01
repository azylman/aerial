package cards

import (
	"strings"

	"github.com/azylman/aerial/pkg/pubsub"
)

// CardSyncPoke is a lightweight wakeup signal on aerial.coalesced.cards.<agent>.<card_key>
// instructing eri's unified card consumer to resolve and sync the card's current
// state from Postgres or Vanadis.
type CardSyncPoke struct {
	CardKey         string `json:"card_key"`
	Agent           string `json:"agent,omitempty"`
	ChannelID       string `json:"channel_id,omitempty"`
	BuildID         string `json:"build_id,omitempty"`
	LegacyMessageID string `json:"legacy_message_id,omitempty"`
	Source          string `json:"source,omitempty"`
}

func normalizeCardAgent(agentName string) string {
	cleanAgent := strings.ToLower(pubsub.SanitizeToken(agentName))
	if cleanAgent == "unknown" {
		return defaultAgent
	}
	return cleanAgent
}

// CardSyncSubject returns the agent-scoped coalesced NATS subject for a card key,
// sanitizing the agent and card key into safe NATS subject tokens.
func CardSyncSubject(agentName, cardKey string) string {
	return pubsub.SubjectAerialCoalescedCardsPrefix + normalizeCardAgent(agentName) + "." + pubsub.SanitizeSubjectToken(cardKey)
}

// CardSyncWildcard returns the per-agent wildcard subject for coalesced card sync pokes.
func CardSyncWildcard(agentName string) string {
	return pubsub.SubjectAerialCoalescedCardsPrefix + normalizeCardAgent(agentName) + ".>"
}
