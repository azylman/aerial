package notifier

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestStaticFallback(t *testing.T) {
	t.Parallel()
	// 503 / high demand / rate limit should return factual bare ModelUnavailableMessage
	msg503 := StaticFallback("API returned Error 503: unavailable")
	assert.Equal(t, ModelUnavailableMessage(), msg503, "Expected bare ModelUnavailableMessage for 503")

	// Capacity
	msgCapacity := StaticFallback("resource_exhausted: You have exhausted your capacity on this model")
	assert.Contains(t, msgCapacity, "Model capacity temporarily reached", "Expected capacity fallback message, got: %q", msgCapacity)

	// Quota
	msgQuota := StaticFallback("resource_exhausted: quota reached")
	assert.Contains(t, msgQuota, "quota limit reached", "Expected quota fallback message, got: %q", msgQuota)

	// Session reset / corrupt
	msgReset := StaticFallback("Resetting session due to conversation corrupted")
	assert.True(t, strings.Contains(msgReset, "became corrupted and has been reset") || strings.Contains(msgReset, "session"), "Expected session reset fallback message, got: %q", msgReset)

	sessionTests := []struct {
		name  string
		input string
		want  string
	}{
		{"draining pool", "queue: failed to acquire session lease for thread 123: unified process pool is draining", "I was mid-restart onto a new version and couldn't take this message. Please send it again in a moment."},
		{"session corrupt", "Resetting session due to conversation corrupted", "The conversation context became corrupted and has been reset. Please try sending your message again."},
		{"session not found", "session not found", "The conversation context became corrupted and has been reset. Please try sending your message again."},
		{"wrapped auth failure in session lease", "queue: failed to acquire session lease for thread 123: failed to start daemon: authentication failed or timed out", "Authentication failed while processing the request. Please check your API credentials or re-authenticate."},
		{"wrapped timeout in session lease", "queue: failed to acquire session lease for thread 123: failed to start daemon: timed out", "Execution timed out while processing the request. Please try again or break the request into smaller steps."},
		{"wrapped unknown error in session lease", "queue: failed to acquire session lease for thread 123: failed to start daemon: exit status 1", "An unexpected error occurred while processing the request. Please try again."},
	}
	for _, tc := range sessionTests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, StaticFallback(tc.input), "StaticFallback(%q)", tc.input)
		})
	}

	// Poison pill
	msgPoison := StaticFallback("poison pill: dropped crashed message")
	assert.Contains(t, msgPoison, "repeated process crashes", "Expected poison pill fallback message, got: %q", msgPoison)

	// Watchdog timeout
	msgWatchdog := StaticFallback("execution terminated by watchdog: inactivity timeout exceeded")
	assert.Contains(t, msgWatchdog, "timed out while processing", "Expected watchdog timeout fallback message, got: %q", msgWatchdog)

	// Auth failures (including "authentication failed or timed out" from agy)
	msgAuthTimedOut := StaticFallback("authentication failed or timed out")
	assert.Contains(t, msgAuthTimedOut, "Authentication failed", "Expected auth failure message for 'authentication failed or timed out', got: %q", msgAuthTimedOut)
	assert.NotContains(t, msgAuthTimedOut, "timed out", "Did not expect timeout message for auth failure, got: %q", msgAuthTimedOut)

	msgAuthKey := StaticFallback("execution failed with non-transient error: invalid api key")
	assert.Contains(t, msgAuthKey, "Authentication failed", "Expected auth failure message for invalid api key, got: %q", msgAuthKey)

	// Exhausted retries
	msgExhausted := StaticFallback("Execution failed after exhausting all retry attempts")
	assert.Contains(t, msgExhausted, "exhausting retry attempts", "Expected exhausted fallback message, got: %q", msgExhausted)

	// General error
	msgGeneral := StaticFallback("Fatal unknown error")
	assert.Contains(t, msgGeneral, "unexpected error occurred", "Expected general fallback message, got: %q", msgGeneral)
}

func TestFormatDurationHuman(t *testing.T) {
	tests := []struct {
		d    time.Duration
		want string
	}{
		{d: 0, want: "a few moments"},
		{d: -5 * time.Second, want: "a few moments"},
		{d: 45 * time.Second, want: "45s"},
		{d: 15 * time.Minute, want: "15m"},
		{d: 16*time.Minute + 58*time.Second, want: "16m 58s"},
		{d: 1 * time.Hour, want: "1h"},
		{d: 1*time.Hour + 15*time.Minute, want: "1h 15m"},
	}

	for _, tt := range tests {
		t.Run(tt.want, func(t *testing.T) {
			got := FormatDurationHuman(tt.d)
			assert.Equal(t, tt.want, got, "FormatDurationHuman(%v)", tt.d)
		})
	}
}

func TestFormatQuotaPauseMessage(t *testing.T) {
	runAt := time.Unix(1725678900, 0)
	dur := 16*time.Minute + 58*time.Second

	// Scheduled pause message.
	msgScheduled := FormatQuotaPauseMessage(dur, runAt, true, false)
	assert.Contains(t, msgScheduled, "**16m 58s**", "Expected **16m 58s** in scheduled message, got: %s", msgScheduled)
	assert.Contains(t, msgScheduled, "<t:1725678900:R>", "Expected live Discord countdown <t:1725678900:R>, got: %s", msgScheduled)
	assert.Contains(t, msgScheduled, "automatically scheduled", "Expected scheduled confirmation, got: %s", msgScheduled)
	assert.Contains(t, msgScheduled, "GEMINI_API_KEY", "Expected GEMINI_API_KEY advice, got: %s", msgScheduled)

	// Scheduled = false (DB failure)
	msgNotScheduled := FormatQuotaPauseMessage(dur, runAt, false, false)
	assert.NotContains(t, msgNotScheduled, "automatically scheduled", "Did not expect scheduled confirmation when scheduled=false, got: %s", msgNotScheduled)
	assert.Contains(t, msgNotScheduled, "try again once quota refreshes", "Expected re-ask prompt, got: %s", msgNotScheduled)

	// Circuit breaker = true
	msgCircuit := FormatQuotaPauseMessage(dur, runAt, false, true)
	assert.Contains(t, msgCircuit, "following a scheduled retry", "Expected circuit breaker notice, got: %s", msgCircuit)
	assert.True(t, strings.Contains(msgCircuit, "Automated retries have been paused") || strings.Contains(msgCircuit, "paused automated retries"), "Expected paused automated retries notice, got: %s", msgCircuit)

	// Capacity Pause (resetDur <= 60s): Scheduled = true
	durCap := 30 * time.Second
	msgCapScheduled := FormatQuotaPauseMessage(durCap, runAt, true, false)
	assert.Contains(t, msgCapScheduled, "Model capacity temporarily reached", "Expected capacity message, got: %s", msgCapScheduled)
	assert.Contains(t, msgCapScheduled, "Capacity clears in **30s**", "Expected 'Capacity clears in **30s**', got: %s", msgCapScheduled)
	assert.Contains(t, msgCapScheduled, "<t:1725678900:R>", "Expected live Discord countdown tag, got: %s", msgCapScheduled)
	assert.NotContains(t, msgCapScheduled, "Personal subscription", "Did not expect personal subscription mention in capacity message, got: %s", msgCapScheduled)

	// Capacity Pause: Scheduled = false (unscheduled)
	msgCapUnscheduled := FormatQuotaPauseMessage(durCap, runAt, false, false)
	assert.Contains(t, msgCapUnscheduled, "Model capacity temporarily reached", "Expected capacity message, got: %s", msgCapUnscheduled)
	assert.Contains(t, msgCapUnscheduled, "Please try again in a moment", "Expected 'Please try again in a moment', got: %s", msgCapUnscheduled)

	// Capacity Pause: Circuit breaker = true
	msgCapCircuit := FormatQuotaPauseMessage(durCap, runAt, false, true)
	assert.Contains(t, msgCapCircuit, "Model capacity temporarily reached again following a scheduled retry", "Expected capacity circuit breaker notice, got: %s", msgCapCircuit)
	assert.NotContains(t, msgCapCircuit, "GEMINI_API_KEY", "Did not expect GEMINI_API_KEY advice in capacity circuit breaker, got: %s", msgCapCircuit)

	// Zero timestamp (runAt.IsZero())
	msgZeroTime := FormatQuotaPauseMessage(durCap, time.Time{}, true, false)
	assert.NotContains(t, msgZeroTime, "<t:", "Did not expect timestamp tag when runAt is zero, got: %s", msgZeroTime)
}
