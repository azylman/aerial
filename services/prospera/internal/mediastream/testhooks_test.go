package mediastream

import (
	"time"

	"github.com/azylman/aerial/services/prospera/internal/gemini"
)

// Test-only seams; production code never calls these.

// WithPacerInterval overrides the outbound audio pacing interval.
func WithPacerInterval(d time.Duration) SessionManagerOption {
	return func(m *CallSessionManager) {
		m.pacerInterval = d
	}
}

// WithGeminiDialer overrides the Gemini Live dialer.
func WithGeminiDialer(dialer gemini.LiveDialer) SessionManagerOption {
	return func(m *CallSessionManager) {
		m.geminiDialer = dialer
	}
}
