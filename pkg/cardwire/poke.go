package cardwire

import (
	"strings"

	"github.com/azylman/aerial/pkg/agent"
	"github.com/azylman/aerial/pkg/pubsub"
)

// CardSyncPoke is a data-free wakeup on aerial.coalesced.cards.<agent>.<card_key>
// telling the owning stack's card consumer to re-read the card's newest state
// from Postgres and render it.
type CardSyncPoke struct {
	CardKey         string `json:"card_key"`
	Agent           string `json:"agent,omitempty"`
	ChannelID       string `json:"channel_id,omitempty"`
	BuildID         string `json:"build_id,omitempty"`
	LegacyMessageID string `json:"legacy_message_id,omitempty"`
	Source          string `json:"source,omitempty"`
}

// NormalizeCardAgent returns the subject token used for agentName in card
// sync subjects: sanitized and lowercased, with an unusable name falling back
// to agent.Default.
func NormalizeCardAgent(agentName string) string {
	cleanAgent := strings.ToLower(pubsub.SanitizeToken(agentName))
	if cleanAgent == "unknown" {
		return agent.Default
	}
	return cleanAgent
}

// CardSyncSubject returns the agent-scoped coalesced NATS subject for a card key,
// sanitizing the agent and card key into safe NATS subject tokens.
func CardSyncSubject(agentName, cardKey string) string {
	return pubsub.SubjectAerialCoalescedCardsPrefix + NormalizeCardAgent(agentName) + "." + pubsub.SanitizeSubjectToken(cardKey)
}

// CardSyncWildcard returns the per-agent wildcard subject for coalesced card sync pokes.
func CardSyncWildcard(agentName string) string {
	return pubsub.SubjectAerialCoalescedCardsPrefix + NormalizeCardAgent(agentName) + ".>"
}
