package server

import (
	"context"
	"net/http"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/azylman/aerial/pkg/githubauth"
	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/services/coven/internal/store"
)

const (
	statusSuccess     = "success"
	metricLabelSource = "source"
	metricLabelStatus = "status"
)

var (
	FactsTotal = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Name: "coven_facts_total",
			Help: "Total number of facts in long-term semantic memory.",
		},
	)

	OperationsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "coven_operations_total",
			Help: "Total number of memory operations executed by operation name and status.",
		},
		[]string{"op", metricLabelStatus},
	)

	OperationDurationSeconds = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "coven_operation_duration_seconds",
			Help:    "Execution duration of memory operations in seconds.",
			Buckets: prometheus.DefBuckets,
		},
		[]string{"op"},
	)

	RestateRegistered = prometheus.NewGauge(
		prometheus.GaugeOpts{
			Name: "coven_restate_registered",
			Help: "1 once coven's Restate deployment registered with the admin API since process start, else 0.",
		},
	)

	ExtractBatchesRejectedTotal = prometheus.NewCounter(
		prometheus.CounterOpts{
			Name: "coven_extract_batches_rejected_total",
			Help: "Extraction batches skipped after the LLM returned an invalid answer on every allowed attempt.",
		},
	)

	HindsightRetainTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "coven_hindsight_retain_total",
			Help: "Total number of Hindsight retain requests by source and status.",
		},
		[]string{metricLabelSource, metricLabelStatus},
	)

	HindsightRetainDurationSeconds = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "coven_hindsight_retain_duration_seconds",
			Help:    "Latency of synchronous Hindsight retain requests in seconds by source.",
			Buckets: prometheus.DefBuckets,
		},
		[]string{metricLabelSource},
	)

	FactsStoredTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "coven_facts_stored_total",
			Help: "Total number of fact storage actions performed by action type.",
		},
		[]string{"action"},
	)

	githubRequestsBySource = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "github_requests_by_source_total",
			Help: "GitHub REST requests sent, by credential source (app or pat).",
		},
		[]string{metricLabelSource},
	)

	githubRateLimitRemaining = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "github_rate_limit_remaining",
			Help: "Last X-RateLimit-Remaining GitHub returned, by credential source.",
		},
		[]string{metricLabelSource},
	)

	githubTokenMints = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "github_token_mint_total",
			Help: "GitHub App installation token mints, by result.",
		},
		[]string{"result"},
	)

	githubCredentialConfigured = prometheus.NewGaugeVec(
		prometheus.GaugeOpts{
			Name: "github_credential_configured",
			Help: "1 for the github_credential choice currently configured (app or pat), 0 otherwise.",
		},
		[]string{"credential"},
	)
)

type promGitHubMetrics struct{}

func (promGitHubMetrics) IncRequest(source string) {
	githubRequestsBySource.WithLabelValues(source).Inc()
}

func (promGitHubMetrics) SetRateLimitRemaining(source string, remaining float64) {
	githubRateLimitRemaining.WithLabelValues(source).Set(remaining)
}

func (promGitHubMetrics) IncTokenMint(result string) {
	githubTokenMints.WithLabelValues(result).Inc()
}

func setGitHubCredentialConfigured(active string) {
	for _, cred := range []string{githubauth.SourceApp, githubauth.SourcePAT} {
		v := 0.0
		if cred == active {
			v = 1
		}
		githubCredentialConfigured.WithLabelValues(cred).Set(v)
	}
}

var (
	knownOps               = []string{"search", "store", "forget", "context", "extract", "consolidate"}
	knownStatuses          = []string{statusSuccess, "error"}
	knownFactActions       = []string{factActionInserted, factActionUpdated, "reinforced", "deleted"}
	knownHindsightSources  = []string{hindsightSourceDiscord, hindsightSourceEmail, hindsightSourceCalendar, hindsightSourceMemoryStore}
	knownHindsightStatuses = []string{statusSuccess, "rate_limited", "terminal_error", "retryable_error"}
)

func init() {
	httpkit.RegisterCollector(FactsTotal)
	httpkit.RegisterCollector(OperationsTotal)
	httpkit.RegisterCollector(OperationDurationSeconds)
	httpkit.RegisterCollector(FactsStoredTotal)
	httpkit.RegisterCollector(RestateRegistered)
	httpkit.RegisterCollector(ExtractBatchesRejectedTotal)
	httpkit.RegisterCollector(HindsightRetainTotal)
	httpkit.RegisterCollector(HindsightRetainDurationSeconds)
	httpkit.RegisterCollector(githubRequestsBySource)
	httpkit.RegisterCollector(githubRateLimitRemaining)
	httpkit.RegisterCollector(githubTokenMints)
	httpkit.RegisterCollector(githubCredentialConfigured)

	FactsTotal.Set(0)
	RestateRegistered.Set(0)
	for _, op := range knownOps {
		OperationDurationSeconds.WithLabelValues(op)
		for _, status := range knownStatuses {
			OperationsTotal.WithLabelValues(op, status).Add(0)
		}
	}
	for _, action := range knownFactActions {
		FactsStoredTotal.WithLabelValues(action).Add(0)
	}
	for _, source := range knownHindsightSources {
		HindsightRetainDurationSeconds.WithLabelValues(source)
		for _, status := range knownHindsightStatuses {
			HindsightRetainTotal.WithLabelValues(source, status).Add(0)
		}
	}
}

// RecordHindsightRetain increments coven_hindsight_retain_total and observes coven_hindsight_retain_duration_seconds.
func RecordHindsightRetain(source, status string, durationSeconds float64) {
	HindsightRetainTotal.WithLabelValues(source, status).Inc()
	HindsightRetainDurationSeconds.WithLabelValues(source).Observe(durationSeconds)
}

// RecordOperation increments coven_operations_total and observes coven_operation_duration_seconds.
func RecordOperation(op, status string, durationSeconds float64) {
	OperationsTotal.WithLabelValues(op, status).Inc()
	OperationDurationSeconds.WithLabelValues(op).Observe(durationSeconds)
}

// RecordFactStored increments coven_facts_stored_total for an action (inserted, updated, reinforced, deleted).
func RecordFactStored(action string) {
	FactsStoredTotal.WithLabelValues(action).Inc()
}

func (s *Server) refreshFactsTotal(ctx context.Context) {
	if s.handler == nil || s.handler.hindsightConfig == nil {
		return
	}
	hsCfg := s.handler.hindsightConfigSnapshot()
	if !hsCfg.Enabled {
		if s.handler.store == nil {
			return
		}
		if res, err := s.handler.GetFacts(ctx, store.FactsFilter{Limit: 1}); err == nil && res != nil {
			FactsTotal.Set(float64(res.Total))
		}
		return
	}
	if s.handler.hindsight == nil {
		return
	}
	now := time.Now()
	s.metricsMu.Lock()
	due := s.factsTotalUpdatedAt.IsZero() || now.Sub(s.factsTotalUpdatedAt) >= hindsightMetricsCacheTTL
	if due {
		s.factsTotalUpdatedAt = now
	}
	s.metricsMu.Unlock()
	if !due {
		return
	}
	if total, err := s.handler.fetchHindsightObservationTotal(ctx, hsCfg); err == nil {
		FactsTotal.Set(float64(total))
	}
}

func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	s.refreshFactsTotal(r.Context())
	promhttp.Handler().ServeHTTP(w, r)
}
