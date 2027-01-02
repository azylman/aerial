package httpkit

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const maxDurationSeconds = float64(math.MaxInt64) / float64(time.Second)

// ParseRetryAfter parses an RFC 9110 Retry-After header value (fractional or
// integer delta-seconds, or HTTP-date relative to now). Empty or unparseable
// values return fallback. Parsed durations are clamped to [minDelay, maxDelay]
// (upper bound ignored when maxDelay <= 0).
func ParseRetryAfter(header string, now time.Time, minDelay, maxDelay, fallback time.Duration) time.Duration {
	trimmed := strings.TrimSpace(header)
	if trimmed == "" {
		return fallback
	}
	if secs, err := strconv.ParseFloat(trimmed, 64); err == nil && !math.IsNaN(secs) && !math.IsInf(secs, 0) {
		return clampRetryAfterFloat(secs, minDelay, maxDelay)
	}
	if t, err := http.ParseTime(trimmed); err == nil {
		return clampDuration(t.Sub(now), minDelay, maxDelay)
	}
	return fallback
}

func clampRetryAfterFloat(secs float64, minDelay, maxDelay time.Duration) time.Duration {
	if maxDelay > 0 && secs >= maxDelay.Seconds() {
		return maxDelay
	}
	if secs <= minDelay.Seconds() {
		return minDelay
	}
	if secs >= maxDurationSeconds {
		return time.Duration(math.MaxInt64)
	}
	return clampDuration(time.Duration(secs*float64(time.Second)), minDelay, maxDelay)
}

func clampDuration(d, minDelay, maxDelay time.Duration) time.Duration {
	if d < minDelay {
		return minDelay
	}
	if maxDelay > 0 && d > maxDelay {
		return maxDelay
	}
	return d
}
