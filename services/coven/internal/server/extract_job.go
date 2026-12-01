package server

import (
	"fmt"
	"strings"

	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/services/coven/internal/config"
)

// CovenExtractJobArgs contains arguments for coalesced Coven thread fact extraction.
type CovenExtractJobArgs struct {
	Agent     string `json:"agent,omitempty"`
	Stack     string `json:"stack,omitempty"`
	ThreadID  string `json:"thread_id"`
	SessionID string `json:"session_id,omitempty"`
}

// EffectiveAgent returns the active agent identifier, falling back to Stack or "aerial".
func (a CovenExtractJobArgs) EffectiveAgent() string {
	return strutil.FirstNonEmpty(a.Agent, a.Stack, config.DefaultStack)
}

// SubjectCovenExtractCoalescedForAgent returns the coalesced extraction subject scoped by agent.
func SubjectCovenExtractCoalescedForAgent(agent, threadID string) string {
	a := pubsub.SanitizeToken(agent)
	if a == "unknown" {
		a = config.DefaultStack
	}
	t := strings.TrimSpace(threadID)
	if t != ">" && t != "*" {
		t = pubsub.SanitizeToken(t)
	}
	return fmt.Sprintf("aerial.coalesced.coven_extract.%s.%s", a, t)
}
