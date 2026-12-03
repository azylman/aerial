package runner

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestTurnResolver_Resolve(t *testing.T) {
	resolver := NewTurnResolver()
	tests := []struct {
		name            string
		res             *TurnResult
		err             error
		sessionID       string
		wantSuccess     bool
		wantTransient   bool
		wantCorruption  bool
		wantDetail      string
		wantTotalTokens int
		wantSessionID   string
	}{
		{name: "NominalSuccess", res: &TurnResult{ConversationID: "conv-nominal", Response: "Nominal response from daemon.", Usage: TokenUsage{InputTokens: 10, OutputTokens: 20, TotalTokens: 30}, Duration: 150 * time.Millisecond}, sessionID: "conv-nominal", wantSuccess: true, wantTotalTokens: 30},
		{name: "FallbackToConversationID", res: &TurnResult{ConversationID: "conv-from-res", Response: "Nominal response from daemon.", Usage: TokenUsage{InputTokens: 10, OutputTokens: 20, TotalTokens: 30}}, sessionID: "", wantSuccess: true, wantTotalTokens: 30, wantSessionID: "conv-from-res"},
		{name: "ContextWindowColdStart", err: errors.New("maximum context length exceeded: prompt too large"), sessionID: "conv-ctx-limit", wantDetail: "prompt length exceeds maximum model context window (hard failure)"},
		{name: "SessionCorruption", err: errors.New("corrupted session state: failed to parse session json"), sessionID: "conv-corrupt", wantCorruption: true},
		{name: "QuotaPause", err: errors.New("API error: 429 RESOURCE_EXHAUSTED rate limit exceeded"), sessionID: "conv-quota", wantTransient: true},
		{name: "FatalStderr", err: errors.New("fatal: unrecoverable crash in runtime"), sessionID: "conv-fatal"},
		{name: "EmptyResult", res: &TurnResult{Response: ""}, sessionID: "conv-empty", wantTransient: true, wantDetail: "daemon turn completed with empty response"},
		{name: "WhitespaceOnly", res: &TurnResult{Response: "   \n\t  "}, sessionID: "conv-ws", wantTransient: true, wantDetail: "daemon turn completed with empty response"},
		{name: "DaemonError", err: errors.New("daemon connection dropped unexpectedly"), sessionID: "conv-crash", wantTransient: true, wantDetail: "daemon connection dropped unexpectedly"},
		{name: "FailedTurnKeepsConsumedUsage", err: &TurnError{Err: errors.New("daemon closed while turn was in-flight"), Usage: TokenUsage{InputTokens: 40, OutputTokens: 2, TotalTokens: 42}}, sessionID: "conv-killed", wantTransient: true, wantDetail: "daemon closed while turn was in-flight", wantTotalTokens: 42},
	}

	for _, tc := range tests {
		outcome := resolver.Resolve(context.Background(), tc.res, tc.err, tc.sessionID)
		expectedSessionID := tc.sessionID
		if tc.wantSessionID != "" {
			expectedSessionID = tc.wantSessionID
		}
		assert.Equal(t, tc.wantSuccess, outcome.IsSuccess, "%s: IsSuccess", tc.name)
		assert.Equal(t, tc.wantTransient, outcome.IsTransient, "%s: IsTransient", tc.name)
		assert.Equal(t, tc.wantCorruption, outcome.IsSessionCorruption, "%s: IsSessionCorruption", tc.name)
		if tc.wantDetail != "" {
			assert.Equal(t, tc.wantDetail, outcome.ErrorDetail, "%s: ErrorDetail", tc.name)
		}
		if tc.wantTotalTokens != 0 {
			assert.Equal(t, tc.wantTotalTokens, outcome.Usage.TotalTokens, "%s: TotalTokens", tc.name)
		}
		assert.Equal(t, expectedSessionID, outcome.SessionID, "%s: SessionID", tc.name)
		if tc.res != nil && outcome.IsSuccess {
			assert.Equal(t, tc.res.Response, outcome.Response, "%s: Response", tc.name)
		}
	}
}
