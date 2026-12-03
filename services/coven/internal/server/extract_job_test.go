package server

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSubjectCovenExtractCoalescedForAgent_TableDriven(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		agent    string
		threadID string
		want     string
	}{
		{"valid agent and threadID", "agent-beta", "th-456", "aerial.coalesced.coven_extract.agent-beta.th-456"},
		{"empty agent defaults to aerial", "", "th-123", "aerial.coalesced.coven_extract.aerial.th-123"},
		{"whitespace agent defaults to aerial", "   ", "th-789", "aerial.coalesced.coven_extract.aerial.th-789"},
		{"dots in tokens replaced with hyphens", "agent-alpha.san", "thread.id.dots", "aerial.coalesced.coven_extract.agent-alpha-san.thread-id-dots"},
		{"wildcards and whitespace in agent sanitized", "agent*with>wild card", "th-456", "aerial.coalesced.coven_extract.agent-with-wild-card.th-456"},
		{"wildcard threadID preserved for subscription", "agent-alpha", ">", "aerial.coalesced.coven_extract.agent-alpha.>"},
		{"empty threadID maps to unknown", "aerial", "", "aerial.coalesced.coven_extract.aerial.unknown"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := SubjectCovenExtractCoalescedForAgent(tc.agent, tc.threadID)
			assert.Equal(t, tc.want, got, "SubjectCovenExtractCoalescedForAgent(%q, %q)", tc.agent, tc.threadID)
		})
	}
}

func TestCovenExtractJobArgs_EffectiveAgent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		eventAgent string
		eventStack string
		want       string
	}{
		{"agent populated wins", "agent-alpha", "aerial", "agent-alpha"},
		{"agent empty falls back to stack", "", "agent-beta", "agent-beta"},
		{"agent and stack empty default to aerial", "", "", "aerial"},
		{"whitespace trimmed properly", "   ", "  agent-alpha  ", "agent-alpha"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			job := CovenExtractJobArgs{
				Agent: tc.eventAgent,
				Stack: tc.eventStack,
			}
			assert.Equal(t, tc.want, job.EffectiveAgent(), "CovenExtractJobArgs.EffectiveAgent()")
		})
	}
}

func TestCovenExtractJobArgs_JSONWireFormat(t *testing.T) {
	t.Parallel()

	payload := CovenExtractJobArgs{ThreadID: "t1", SessionID: "s1"}
	wantJSON := `{"thread_id":"t1","session_id":"s1"}`
	b, err := json.Marshal(payload)
	require.NoError(t, err, "Marshal(CovenExtractJobArgs)")
	assert.Equal(t, wantJSON, string(b), "CovenExtractJobArgs wire JSON")
}
