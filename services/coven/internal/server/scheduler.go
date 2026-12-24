package server

import (
	"context"
	"errors"
	"log"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	restate "github.com/restatedev/sdk-go"
	ingress "github.com/restatedev/sdk-go/ingress"
	"github.com/samber/oops"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/restatekit"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
)

// dreamDBTimeout bounds each Postgres call inside a CovenDreamer restate.Run step.
const dreamDBTimeout = 5 * time.Second

// defaultExtractRateLimitDelay is the durable ObjectSend delay after a 429 quota error.
const defaultExtractRateLimitDelay = 15 * time.Minute

// WorkerConfig defines the parameters for the background memory maintenance worker.
type WorkerConfig struct {
	Store                  store.Store
	Ollama                 store.OllamaClient
	LLMClient              LLMClientFunc
	Publisher              SkillPublisher
	CustomSkillsDir        string
	Role                   string
	Stack                  string
	ExtractTimeout         time.Duration
	RestateIngressURL      string
	RestateAdminURL        string
	RestateAdvertiseURL    string
	HaroURL                string
	HaroHTTPClient         *http.Client
	HTTPClient             *http.Client
	ArmRetryInterval       time.Duration
	RateLimitDelay         time.Duration
	EmailClient            EmailClient
	EmailIngestion         config.EmailIngestionConfig
	CalendarClient         CalendarClient
	CalendarIngestion      config.CalendarIngestionConfig
	RelationshipExtraction config.RelationshipExtractionConfig
	HindsightClient        HindsightClient
	Hindsight              config.HindsightConfig
	ConfigPath             string
}

// Worker coordinates periodic embedding backfills, fact extraction, and importance decay/pruning.
type Worker struct {
	store               store.Store
	ollama              store.OllamaClient
	llmClient           LLMClientFunc
	publisher           SkillPublisher
	customSkillsDir     string
	role                string
	stack               string
	extractTimeout      time.Duration
	restateIngressURL   string
	restateAdminURL     string
	restateAdvertiseURL string
	haroURL             string
	haroHTTPClient      *http.Client
	httpClient          *http.Client
	armRetryInterval    time.Duration
	rateLimitDelay      time.Duration
	emailClient         EmailClient
	emailConfig         *reloadableEmailConfig
	calendarClient      CalendarClient
	calendarConfig      *reloadableCalendarConfig
	relationshipConfig  *reloadableRelationshipConfig
	hindsightClient     HindsightClient
	hindsightHTTPMu     sync.Mutex
	hindsightHTTP       *HTTPHindsightClient
	hindsightConfig     *reloadableHindsightConfig
}

// NewWorker initializes a new background Worker instance.
func NewWorker(cfg WorkerConfig) *Worker {
	customDir := cfg.CustomSkillsDir
	if customDir == "" {
		customDir = config.DefaultCustomSkillsDir
	}
	extractTimeout := cfg.ExtractTimeout
	if extractTimeout <= 0 {
		extractTimeout = config.DefaultExtractTimeout
	}
	httpClient := cfg.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	httpClient = tracing.Client(httpClient)
	rateLimitDelay := cfg.RateLimitDelay
	if rateLimitDelay <= 0 {
		rateLimitDelay = defaultExtractRateLimitDelay
	}
	return &Worker{
		store:               cfg.Store,
		ollama:              cfg.Ollama,
		llmClient:           cfg.LLMClient,
		publisher:           cfg.Publisher,
		customSkillsDir:     customDir,
		role:                strings.TrimSpace(cfg.Role),
		stack:               config.NormalizeStack(cfg.Stack),
		extractTimeout:      extractTimeout,
		restateIngressURL:   strings.TrimRight(strings.TrimSpace(cfg.RestateIngressURL), "/"),
		restateAdminURL:     strings.TrimRight(strings.TrimSpace(cfg.RestateAdminURL), "/"),
		restateAdvertiseURL: strings.TrimSpace(cfg.RestateAdvertiseURL),
		haroURL:             strings.TrimRight(strings.TrimSpace(cfg.HaroURL), "/"),
		haroHTTPClient:      cfg.HaroHTTPClient,
		httpClient:          httpClient,
		armRetryInterval:    cfg.ArmRetryInterval,
		rateLimitDelay:      rateLimitDelay,
		emailClient:         cfg.EmailClient,
		emailConfig:         newReloadableEmailConfig(cfg.ConfigPath, cfg.EmailIngestion, nil, nil),
		calendarClient:      cfg.CalendarClient,
		calendarConfig:      newReloadableCalendarConfig(cfg.ConfigPath, cfg.CalendarIngestion, nil, nil),
		relationshipConfig:  newReloadableRelationshipConfig(cfg.ConfigPath, cfg.RelationshipExtraction, nil, nil),
		hindsightClient:     cfg.HindsightClient,
		hindsightConfig:     newReloadableHindsightConfig(cfg.ConfigPath, cfg.Hindsight, nil, nil),
	}
}

// Close releases background resources owned by the worker (such as the email and calendar MCP clients).
func (w *Worker) Close() error {
	if w == nil {
		return nil
	}
	var errs []error
	if w.emailClient != nil {
		if err := w.emailClient.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	if w.calendarClient != nil {
		if err := w.calendarClient.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (w *Worker) reloadEmailConfig() config.EmailIngestionConfig {
	if w == nil || w.emailConfig == nil {
		return config.EmailIngestionConfig{}
	}
	return w.emailConfig.Reload()
}

func (w *Worker) reloadCalendarConfig() config.CalendarIngestionConfig {
	if w == nil || w.calendarConfig == nil {
		return config.CalendarIngestionConfig{}
	}
	return w.calendarConfig.Reload()
}

func (w *Worker) reloadRelationshipConfig() config.RelationshipExtractionConfig {
	if w == nil || w.relationshipConfig == nil {
		return normalizeRelationshipConfig(config.RelationshipExtractionConfig{})
	}
	return w.relationshipConfig.Reload()
}

func (w *Worker) reloadHindsightConfig() config.HindsightConfig {
	if w == nil || w.hindsightConfig == nil {
		return normalizeHindsightConfig(config.HindsightConfig{})
	}
	return w.hindsightConfig.Reload()
}

func (w *Worker) getHindsightClient(cfg config.HindsightConfig) HindsightClient {
	if w == nil {
		client := NewHindsightClient(cfg.URL, &http.Client{Transport: http.DefaultTransport})
		client.SetMaxConcurrency(cfg.MaxConcurrent())
		return client
	}
	if w.hindsightClient != nil {
		return w.hindsightClient
	}
	w.hindsightHTTPMu.Lock()
	defer w.hindsightHTTPMu.Unlock()
	if w.hindsightHTTP == nil {
		transport := http.DefaultTransport
		if w.httpClient != nil && w.httpClient.Transport != nil {
			transport = w.httpClient.Transport
		}
		// Timeout is enforced per call via context.WithTimeout(stepCtx, cfg.Timeout()) so
		// hot-reloaded timeout_seconds values take effect without rebuilding transports.
		w.hindsightHTTP = NewHindsightClient(cfg.URL, &http.Client{Transport: transport})
	}
	w.hindsightHTTP.setBaseURLAndLimit(cfg.URL, cfg.MaxConcurrent())
	return w.hindsightHTTP
}

// Stack returns the configured stack namespace, defaulting to config.DefaultStack ("aerial").
func (w *Worker) Stack() string {
	if w != nil && w.stack != "" {
		return w.stack
	}
	return config.DefaultStack
}

// Role returns the configured role for this worker.
func (w *Worker) Role() string {
	if w != nil {
		return w.role
	}
	return ""
}

// RestateIngressURL returns the configured Restate Ingress URL.
func (w *Worker) RestateIngressURL() string {
	if w != nil {
		return w.restateIngressURL
	}
	return ""
}

// HTTPClient returns the configured HTTP client or http.DefaultClient.
func (w *Worker) HTTPClient() *http.Client {
	if w != nil && w.httpClient != nil {
		return w.httpClient
	}
	return http.DefaultClient
}

func (w *Worker) armRetryBounds() (time.Duration, time.Duration) {
	backoff := w.armRetryInterval
	if backoff <= 0 {
		backoff = time.Second
	}
	maxBackoff := 30 * time.Second
	if w.armRetryInterval > 0 && 4*w.armRetryInterval < maxBackoff {
		maxBackoff = 4 * w.armRetryInterval
	}
	return backoff, maxBackoff
}

func (w *Worker) armVirtualObject(ctx context.Context, serviceName, idempotencyKey, logPrefix string) error {
	ic := ingress.NewClient(w.restateIngressURL, ingress.WithHttpClient(w.httpClient))
	backoff, maxBackoff := w.armRetryBounds()
	for {
		if err := restatekit.RegisterDeployment(ctx, w.httpClient, w.restateAdminURL, w.restateAdvertiseURL); err != nil {
			log.Printf("[%s] warning registering restate deployment: %v; will retry in %s", logPrefix, err, backoff)
			if err := sleepArmRetry(ctx, &backoff, maxBackoff); err != nil {
				return err
			}
			continue
		}
		if _, err := ingress.Object[struct{}, restate.Void](ic, serviceName, url.PathEscape(w.Stack()), "Arm").Request(ctx, struct{}{}, restate.WithIdempotencyKey(idempotencyKey)); err != nil {
			log.Printf("[%s] warning arming %s: %v; will retry in %s", logPrefix, serviceName, err, backoff)
			if err := sleepArmRetry(ctx, &backoff, maxBackoff); err != nil {
				return err
			}
			continue
		}
		return nil
	}
}

func (w *Worker) armDreamer(ctx context.Context) error {
	return w.armVirtualObject(ctx, "CovenDreamer", "coven:dreamer:arm:"+w.Stack(), "coven-dreamer")
}

func (w *Worker) armRelationships(ctx context.Context) error {
	return w.armVirtualObject(ctx, "CovenRelationships", relationshipsArmIdempotencyPrefix+w.Stack(), "coven-relationships")
}

func (w *Worker) armHindsightIngest(ctx context.Context) error {
	return w.armVirtualObject(ctx, hindsightIngestObjectName, hindsightIngestArmKeyPrefix+w.Stack(), "coven-hindsight")
}

func sleepArmRetry(ctx context.Context, backoff *time.Duration, maxBackoff time.Duration) error {
	timer := time.NewTimer(*backoff)
	select {
	case <-ctx.Done():
		timer.Stop()
		return ctx.Err()
	case <-timer.C:
		*backoff *= 2
		if *backoff > maxBackoff {
			*backoff = maxBackoff
		}
		return nil
	}
}

// Start arms the CovenDreamer, CovenRelationships, and HindsightIngest Virtual Objects for this
// stack and then waits for ctx to end. Extractor-role workers never dream or ingest.
// HindsightIngest is armed unconditionally so hot-reloading hindsight.enabled from false to true
// takes effect on the next interval without restarting; Run skips MCP/Hindsight calls while disabled.
func (w *Worker) Start(ctx context.Context) error {
	if w == nil || strings.EqualFold(w.role, "extractor") {
		<-ctx.Done()
		return ctx.Err()
	}
	if err := w.armDreamer(ctx); err != nil {
		return err
	}
	if err := w.armRelationships(ctx); err != nil {
		return err
	}
	if err := w.armHindsightIngest(ctx); err != nil {
		return err
	}
	<-ctx.Done()
	return ctx.Err()
}

// ExtractJobRequest defines the request payload for extracting facts for a thread.
type ExtractJobRequest struct {
	ThreadID         string `json:"thread_id"`
	Agent            string `json:"agent,omitempty"`
	IsRateLimitRetry bool   `json:"is_rate_limit_retry,omitempty"`
}

// CovenThread is a Restate Virtual Object executing fact extraction serially per thread.
// Restate's per-key lock is the only serialization extraction needs; each batch runs as
// journaled steps (load, LLM, one step per fact write, watermark) so a retry resumes at the
// failed step instead of re-running the batch.
type CovenThread struct {
	worker *Worker
}

// NewCovenThread creates a CovenThread Virtual Object handler.
func NewCovenThread(worker *Worker) *CovenThread {
	return &CovenThread{worker: worker}
}

const (
	// extractAttemptStateKey holds the rejected-answer attempt ordinal for the current batch.
	extractAttemptStateKey = "extract_attempt"
	// maxExtractAttempts is the house agent-retry cap for one batch's LLM answer.
	maxExtractAttempts = 3
	// maxRejectedPreviewRunes bounds the raw LLM response snippet logged on rejection.
	maxRejectedPreviewRunes = 160
	// extractStrictJSONRetryReminder is appended on retries after a rejected non-JSON answer.
	extractStrictJSONRetryReminder = "\n\nIMPORTANT: Your previous response could not be parsed as valid JSON. Respond with ONLY a single raw JSON object matching the schema above (for example, {\"facts\": []}). Do not include prose, apologies, explanations, or markdown fences."
)

func truncateLogPreview(raw string, maxRunes int) string {
	collapsed := strings.Join(strings.Fields(raw), " ")
	runes := []rune(collapsed)
	if maxRunes <= 0 {
		return ""
	}
	if len(runes) <= maxRunes {
		return collapsed
	}
	if maxRunes <= 3 {
		return string(runes[:maxRunes])
	}
	return string(runes[:maxRunes-3]) + "..."
}

// extractAttemptState counts rejected LLM answers and rate-limit deferrals for the batch
// that starts after Watermark.
type extractAttemptState struct {
	Watermark        int64 `json:"watermark"`
	Attempt          int   `json:"attempt"`
	RateLimitAttempt int   `json:"rate_limit_attempt,omitempty"`
	RateLimitPending bool  `json:"rate_limit_pending,omitempty"`
}

func isTerminalPgCode(code string) bool {
	if len(code) < 2 {
		return false
	}
	upper := strings.ToUpper(code)
	if upper == "42703" || upper == "42P01" {
		return false
	}
	switch upper[:2] {
	case "22", "23", "42", "0A", "2B", "2D", "25":
		return true
	default:
		return false
	}
}

// classifyExtractError marks deterministic failures terminal (runbook 3.4): Postgres SQLSTATE
// classes 22/23/42/0A/2B/2D/25 -> 400 (exempting 42703 undefined_column and 42P01 undefined_table
// so rolling migrations retry cleanly), missing fact -> 404, and 429 rate-limit -> 429 so
// CovenDreamer never burns 70 retries and pauses on quota exhaustion. Connection, timeout,
// serialization and deadlock errors stay retryable.
func classifyExtractError(err error) error {
	if err == nil || restate.IsTerminalError(err) {
		return err
	}
	if errors.Is(err, eriwire.ErrRateLimited) {
		return restate.ToTerminalError(err, restate.WithErrorCode(http.StatusTooManyRequests))
	}
	if errors.Is(err, store.ErrFactNotFound) {
		return restate.ToTerminalError(err, restate.WithErrorCode(http.StatusNotFound))
	}
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && isTerminalPgCode(pgErr.Code) {
		return restate.ToTerminalError(err, restate.WithErrorCode(http.StatusBadRequest))
	}
	return err
}

// Extract extracts the thread's unextracted turns batch by batch.
func (c *CovenThread) Extract(ctx restate.ObjectContext, req ExtractJobRequest) error {
	_ = restatekit.ContextWithTrace(context.Background(), ctx)
	key := restate.Key(ctx)
	agent, threadID := config.ParseScopedThreadKey(key)
	if req.ThreadID != "" {
		threadID = req.ThreadID
	}
	if req.Agent != "" {
		agent = req.Agent
	}
	threadID = strings.TrimSpace(threadID)
	agent = strings.TrimSpace(agent)
	if threadID == "" {
		return nil
	}
	state, err := restate.Get[extractAttemptState](ctx, extractAttemptStateKey)
	if err != nil {
		return err
	}
	if state.RateLimitPending {
		if !req.IsRateLimitRetry {
			return nil
		}
		state.RateLimitPending = false
		restate.Set(ctx, extractAttemptStateKey, state)
	}

	batchSize := config.DefaultExtractMaxSteps
	for {
		batch, err := restate.Run(ctx, func(rc restate.RunContext) (extractBatch, error) {
			if c.worker == nil || c.worker.store == nil {
				return extractBatch{}, restate.ToTerminalError(oops.In(errDomain).New("coven worker is nil"), restate.WithErrorCode(http.StatusBadRequest))
			}
			b, err := loadExtractBatch(rc, c.worker.store, threadID, agent, batchSize)
			return b, classifyExtractError(err)
		}, restate.WithName("load-extract-batch"))
		if err != nil {
			return err
		}
		switch {
		case batch.Halve > 0:
			batchSize = batch.Halve
			continue
		case batch.Skipped:
			batchSize = config.DefaultExtractMaxSteps
			continue
		case !batch.Ready:
			restate.Clear(ctx, extractAttemptStateKey)
			return nil
		}
		next, deferred, procErr := c.processBatch(ctx, req, threadID, agent, batch)
		if procErr != nil {
			return procErr
		}
		if deferred {
			return nil
		}
		batchSize = next
	}
}

// processBatch runs one loaded batch through the LLM and applies the answer, returning the
// next batch size and whether the batch was deferred for a rate limit. Rejected answers and
// 429 rate limits advance the LLM key ordinal so retries never replay a cached failure.
func (c *CovenThread) processBatch(ctx restate.ObjectContext, req ExtractJobRequest, threadID, agent string, batch extractBatch) (int, bool, error) {
	state, err := restate.Get[extractAttemptState](ctx, extractAttemptStateKey)
	if err != nil {
		return 0, false, err
	}
	attempt, rlAttempt := 0, 0
	if state.Watermark == batch.Watermark {
		attempt, rlAttempt = state.Attempt, state.RateLimitAttempt
	}

	llmKey := extractLLMKey(agent, threadID, batch.Watermark, attempt+rlAttempt)
	if attempt > 0 {
		batch.Prompt += extractStrictJSONRetryReminder
	}
	ans, err := restatekit.RunInSpan(ctx, "coven.extract.llm", func(stepCtx context.Context, rc restate.RunContext) (extractAnswer, error) {
		return c.worker.callExtractStep(stepCtx, llmKey, agent, batch)
	}, restate.WithName("extract-llm"))
	if err != nil {
		return 0, false, err
	}
	if ans.TimedOut {
		return max(1, batch.Turns/2), false, nil
	}
	if ans.RateLimited {
		rlAttempt++
		restate.Set(ctx, extractAttemptStateKey, extractAttemptState{Watermark: batch.Watermark, Attempt: attempt, RateLimitAttempt: rlAttempt, RateLimitPending: true})
		retryReq := req
		retryReq.IsRateLimitRetry = true
		restate.ObjectSend(ctx, "CovenThread", restate.Key(ctx), "Extract").Send(retryReq, restate.WithDelay(c.worker.rateLimitDelay))
		return 0, true, nil
	}

	if ans.Rejected != "" {
		attempt++
		if attempt < maxExtractAttempts {
			restate.Set(ctx, extractAttemptStateKey, extractAttemptState{Watermark: batch.Watermark, Attempt: attempt, RateLimitAttempt: rlAttempt})
			return config.DefaultExtractMaxSteps, false, nil
		}
		if _, err := restatekit.RunInSpan(ctx, "coven.extract.apply", func(stepCtx context.Context, rc restate.RunContext) (struct{}, error) {
			return struct{}{}, classifyExtractError(skipRejectedBatch(stepCtx, c.worker.store, threadID, agent, batch, ans.Rejected))
		}, restate.WithName("skip-rejected-batch")); err != nil {
			return 0, false, err
		}
		restate.Clear(ctx, extractAttemptStateKey)
		return config.DefaultExtractMaxSteps, false, nil
	}

	if err := c.applyBatch(ctx, threadID, agent, batch.MaxRowID, ans.Payload); err != nil {
		return 0, false, err
	}
	restate.Clear(ctx, extractAttemptStateKey)
	return config.DefaultExtractMaxSteps, false, nil
}

// callExtractStep is the body of the extract-llm step: one keyed LLM call bounded by the
// extraction timeout. A timeout on a multi-turn batch asks the handler to halve the batch.
func (w *Worker) callExtractStep(ctx context.Context, llmKey, agent string, batch extractBatch) (extractAnswer, error) {
	if w.llmClient == nil {
		return extractAnswer{}, restate.ToTerminalError(oops.In(errDomain).New("coven LLM client is nil"), restate.WithErrorCode(http.StatusBadRequest))
	}
	spanCtx, span := startExtractSpan(ctx, agent)
	defer span.End()
	span.SetAttributes(attribute.Int("aerial.coven.batch_size", batch.Turns))
	callCtx, cancel := context.WithTimeout(spanCtx, w.extractTimeout)
	defer cancel()

	ans, rawResp, err := callExtractLLM(withLLMKey(callCtx, llmKey), w.llmClient, batch.Prompt)
	if errors.Is(err, eriwire.ErrRateLimited) {
		slog.WarnContext(ctx, "[Memory] extraction LLM rate-limited (429), deferring batch", "llm_key", llmKey)
		return extractAnswer{RateLimited: true}, nil
	}
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil && batch.Turns > 1 {
		slog.WarnContext(ctx, "[Memory] extraction timed out, halving batch size", "llm_key", llmKey, "new_batch_size", max(1, batch.Turns/2))
		return extractAnswer{TimedOut: true}, nil
	}
	if err != nil {
		span.SetStatus(codes.Error, "extraction LLM call failed")
		return extractAnswer{}, err
	}
	if ans.Rejected != "" {
		slog.WarnContext(ctx, "[Memory] extraction LLM answer rejected", "llm_key", llmKey, "reason", ans.Rejected, "preview", truncateLogPreview(rawResp, maxRejectedPreviewRunes))
	}
	return ans, nil
}

// skipRejectedBatch advances the watermark past a batch whose every LLM answer was rejected,
// so the thread keeps extracting later turns, and records the skip in logs and metrics.
func skipRejectedBatch(ctx context.Context, s store.Store, threadID, agent string, batch extractBatch, reason string) error {
	if err := s.UpdateConversationFactWatermark(ctx, threadID, batch.MaxRowID, agent); err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to skip rejected extraction batch")
	}
	slog.ErrorContext(ctx, "[Memory] extraction batch failed: LLM answer rejected on every attempt; skipping batch",
		"agent", agent, "thread_id", threadID, "from_row_id", batch.Watermark, "to_row_id", batch.MaxRowID,
		"attempts", maxExtractAttempts, "reason", reason)
	ExtractBatchesRejectedTotal.Inc()
	RecordOperation("extract", "error", 0)
	return nil
}

// applyBatch writes one validated answer, one side effect per step: each reinforcement, each
// candidate's plan (embedding + tier-3 LLM) then its write, each procedural candidate, and
// finally the watermark.
func (c *CovenThread) applyBatch(ctx restate.ObjectContext, threadID, agent string, maxRowID int64, payload ExtractedFactsPayload) error {
	s := c.worker.store
	for _, id := range uniquePositiveIDs(payload.ReinforcedIDs) {
		if _, err := restatekit.RunInSpan(ctx, "coven.extract.apply", func(stepCtx context.Context, rc restate.RunContext) (struct{}, error) {
			return struct{}{}, classifyExtractError(reinforceExtractedFactIDs(stepCtx, s, []int64{id}))
		}, restate.WithName("reinforce-fact")); err != nil {
			return err
		}
	}
	for _, item := range firstFactCandidates(payload.Facts) {
		plan, err := restatekit.RunInSpan(ctx, "coven.extract.apply", func(stepCtx context.Context, rc restate.RunContext) (reconcilePlan, error) {
			p, err := planCandidateReconcile(stepCtx, s, c.worker.ollama, c.worker.llmClient, item, agent)
			return p, classifyExtractError(err)
		}, restate.WithName("plan-fact"))
		if err != nil {
			return err
		}
		if !plan.Admit {
			continue
		}
		if _, err := restatekit.RunInSpan(ctx, "coven.extract.apply", func(stepCtx context.Context, rc restate.RunContext) (struct{}, error) {
			return struct{}{}, classifyExtractError(writeCandidateReconcile(stepCtx, s, item, plan, agent, threadID))
		}, restate.WithName("write-fact")); err != nil {
			return err
		}
	}
	if len(payload.EntityUpdates) > 0 {
		if _, err := restatekit.RunInSpan(ctx, "coven.extract.apply", func(stepCtx context.Context, rc restate.RunContext) (struct{}, error) {
			return struct{}{}, classifyExtractError(applyExtractedEntityUpdates(stepCtx, s, c.worker.ollama, c.worker.llmClient, threadID, agent, payload.EntityUpdates))
		}, restate.WithName("upsert-entity-graph")); err != nil {
			return err
		}
	}
	if c.worker.haroURL != "" {
		for _, pref := range payload.ProactivePreferences {
			if _, err := restatekit.RunInSpan(ctx, "coven.extract.apply", func(stepCtx context.Context, rc restate.RunContext) (struct{}, error) {
				haroClient := c.worker.haroHTTPClient
				if haroClient == nil {
					haroClient = c.worker.httpClient
				}
				return struct{}{}, classifyExtractError(pushExtractedProactivePreferences(stepCtx, haroClient, c.worker.haroURL, agent, []ExtractedProactivePref{pref}))
			}, restate.WithName("push-proactive-pref")); err != nil {
				return err
			}
		}
	}
	procedural := payload.ProceduralCandidates
	if len(procedural) > 3 {
		procedural = procedural[:3]
	}
	for _, item := range procedural {
		if _, err := restatekit.RunInSpan(ctx, "coven.extract.apply", func(stepCtx context.Context, rc restate.RunContext) (struct{}, error) {
			err := stageProceduralCandidates(stepCtx, s, c.worker.ollama, threadID, []ExtractedProceduralItem{item}, agent)
			return struct{}{}, classifyExtractError(err)
		}, restate.WithName("stage-procedural")); err != nil {
			return err
		}
	}
	_, err := restatekit.RunInSpan(ctx, "coven.extract.apply", func(stepCtx context.Context, rc restate.RunContext) (struct{}, error) {
		if err := s.UpdateConversationFactWatermark(stepCtx, threadID, maxRowID, agent); err != nil {
			return struct{}{}, classifyExtractError(oops.In(errDomain).Wrapf(err, "failed to update conversation fact watermark"))
		}
		RecordOperation("extract", statusSuccess, 0)
		return struct{}{}, nil
	}, restate.WithName("advance-watermark"))
	return err
}

// uniquePositiveIDs returns ids without duplicates or non-positive values, in input order.
func uniquePositiveIDs(ids []int64) []int64 {
	seen := make(map[int64]bool, len(ids))
	var out []int64
	for _, id := range ids {
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// CovenDreamer is a Restate Virtual Object executing daily fact & skill consolidation, one
// object per stack. Exactly one Dream chain runs per stack: every scheduled Dream carries the
// due token stored in dreamDueStateKey, and a Dream whose token no longer matches (superseded
// by a later Arm or a duplicate send) returns without running or rescheduling.
type CovenDreamer struct {
	worker *Worker
}

// NewCovenDreamer creates a CovenDreamer Virtual Object handler.
func NewCovenDreamer(worker *Worker) *CovenDreamer {
	return &CovenDreamer{worker: worker}
}

const (
	// dreamDueStateKey holds the due token (unix millis) of the one live scheduled Dream.
	dreamDueStateKey = "next_dream_due"
	// dreamAttemptStateKey holds monotonic per-phase rate-limit retry ordinals so a Dream
	// running after a 429 never replays the recorded failure from Restate's 24h cache.
	dreamAttemptStateKey = "dream_attempt"
	// emailIngestedThreadsStateKey stores per-thread watermarks for email ingestion.
	emailIngestedThreadsStateKey = "email_ingested_threads"
	// calendarIngestedEventsStateKey stores per-event watermarks for calendar ingestion.
	calendarIngestedEventsStateKey = "calendar_ingested_events"
)

type dreamAttemptState struct {
	FactsRLAttempt       int `json:"facts_rl_attempt,omitempty"`
	SkillsRLAttempt      int `json:"skills_rl_attempt,omitempty"`
	EmailRLAttempt       int `json:"email_rl_attempt,omitempty"`
	CalendarRLAttempt    int `json:"calendar_rl_attempt,omitempty"`
	EntitiesRLAttempt    int `json:"entities_rl_attempt,omitempty"`
	AlignmentRLAttempt   int `json:"alignment_rl_attempt,omitempty"`
	IdeasRLAttempt       int `json:"ideas_rl_attempt,omitempty"`
	EntityFactsRLAttempt int `json:"entity_facts_rl_attempt,omitempty"`
}

const currentDreamVersion = 4

func isRateLimitTerminalError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, eriwire.ErrRateLimited) {
		return true
	}
	if term := restate.AsTerminalError(err); term != nil {
		return term.Code() == http.StatusTooManyRequests
	}
	return false
}

// DreamRequest is the Dream payload. Due is the token the scheduling handler stored; a legacy
// empty payload decodes to Due 0, which matches an object that never stored a token.
// Version gates replay-safe rollout of new journaled steps (Version >= 2 enables the 4 daily passes; Version >= 3 enables deterministic entity edge consolidation; Version >= 4 enables entity fact embedding backfill and semantic deduplication).
type DreamRequest struct {
	Due            int64 `json:"due,omitempty"`
	IngestEmails   bool  `json:"ingest_emails,omitempty"`
	IngestCalendar bool  `json:"ingest_calendar,omitempty"`
	Version        int   `json:"version,omitempty"`
}

// dreamSchedule is the next Dream's delay and due token, computed inside one journaled step.
type dreamSchedule struct {
	Delay time.Duration `json:"delay"`
	Due   int64         `json:"due"`
}

func newDreamSchedule(now time.Time, delay time.Duration) dreamSchedule {
	return dreamSchedule{Delay: delay, Due: now.Add(delay).UnixMilli()}
}

// dreamDelay returns how long to wait before dreaming, given the last completed dream.
func dreamDelay(lastRunAt *time.Time, now time.Time) time.Duration {
	if lastRunAt == nil || lastRunAt.IsZero() {
		return 0
	}
	elapsed := now.Sub(*lastRunAt)
	if elapsed >= DefaultDreamingMinInterval {
		return 0
	}
	return DefaultDreamingMinInterval - elapsed
}

// scheduleDream records sched's due token as the live one and sends the matching Dream.
func scheduleDream(ctx restate.ObjectContext, stack string, sched dreamSchedule) {
	restate.Set(ctx, dreamDueStateKey, sched.Due)
	send := restate.ObjectSend(ctx, "CovenDreamer", stack, "Dream")
	req := DreamRequest{Due: sched.Due, IngestEmails: true, IngestCalendar: true, Version: currentDreamVersion}
	if sched.Delay > 0 {
		send.Send(req, restate.WithDelay(sched.Delay))
		return
	}
	send.Send(req)
}

// Arm (re)schedules the stack's next Dream from the last dream's watermark. The worker calls
// it on every start under the idempotency key coven:dreamer:arm:<stack>; any Dream an earlier
// Arm scheduled is superseded by the new due token, so re-arming never forks a second chain.
func (d *CovenDreamer) Arm(ctx restate.ObjectContext, _ struct{}) error {
	stack := restate.Key(ctx)
	if stack == "" {
		stack = config.DefaultStack
	}
	sched, err := restate.Run(ctx, func(rc restate.RunContext) (dreamSchedule, error) {
		now := time.Now()
		if d.worker == nil || d.worker.store == nil {
			return newDreamSchedule(now, DefaultDreamingMinInterval), nil
		}
		dbCtx, cancel := context.WithTimeout(rc, dreamDBTimeout)
		defer cancel()
		_, lastRunAt, err := d.worker.store.GetConversationFactWatermark(dbCtx, DreamingWatermarkThreadID)
		if err != nil {
			return dreamSchedule{}, classifyExtractError(err)
		}
		return newDreamSchedule(now, dreamDelay(lastRunAt, now)), nil
	}, restate.WithName("compute-delay"))
	if err != nil {
		return err
	}
	scheduleDream(ctx, stack, sched)
	return nil
}

func (d *CovenDreamer) runConsolidateFacts(ctx context.Context) (int, error) {
	if d.worker == nil || d.worker.store == nil || d.worker.ollama == nil || d.worker.llmClient == nil {
		return 0, nil
	}
	var startOpts []trace.SpanStartOption
	if !trace.SpanContextFromContext(ctx).IsValid() {
		startOpts = append(startOpts, trace.WithNewRoot())
	}
	spanCtx, span := tracing.Tracer().Start(ctx, "coven.consolidate", startOpts...)
	defer span.End()
	consolidated, err := ConsolidateFactClusters(spanCtx, d.worker.store, d.worker.ollama, d.worker.llmClient)
	if err != nil {
		span.SetStatus(codes.Error, "scheduled run failed")
		log.Printf("[Memory Worker] Fact consolidation dreaming failed: %v", err)
		return 0, classifyExtractError(err)
	}
	log.Printf("[Memory Worker] Fact consolidation dreaming completed: %d clusters consolidated", consolidated)
	return consolidated, nil
}

func (d *CovenDreamer) runConsolidateSkills(ctx context.Context) (int, error) {
	if d.worker == nil || d.worker.store == nil || d.worker.publisher == nil || d.worker.llmClient == nil {
		return 0, nil
	}
	var startOpts []trace.SpanStartOption
	if !trace.SpanContextFromContext(ctx).IsValid() {
		startOpts = append(startOpts, trace.WithNewRoot())
	}
	spanCtx, span := tracing.Tracer().Start(ctx, "coven.consolidate_skills", startOpts...)
	defer span.End()
	prNum, err := ConsolidateProceduralSkills(spanCtx, d.worker.store, d.worker.ollama, d.worker.llmClient, d.worker.publisher, d.worker.customSkillsDir)
	if err != nil {
		span.SetStatus(codes.Error, "scheduled run failed")
		log.Printf("[Memory Worker] Procedural skill consolidation failed: %v", err)
		return 0, classifyExtractError(err)
	}
	if prNum > 0 {
		log.Printf("[Memory Worker] Procedural skill consolidation opened PR #%d", prNum)
	}
	return prNum, nil
}

func runDreamPass(ctx context.Context, spanName, passLabel string, fn func(context.Context) (int, error)) (int, error) {
	var startOpts []trace.SpanStartOption
	if !trace.SpanContextFromContext(ctx).IsValid() {
		startOpts = append(startOpts, trace.WithNewRoot())
	}
	spanCtx, span := tracing.Tracer().Start(ctx, spanName, startOpts...)
	defer span.End()
	count, err := fn(spanCtx)
	if err != nil {
		span.SetStatus(codes.Error, passLabel+" failed")
		log.Printf("[Memory Worker] %s failed: %v", passLabel, err)
		return 0, classifyExtractError(err)
	}
	log.Printf("[Memory Worker] %s completed: %d", passLabel, count)
	return count, nil
}

func (d *CovenDreamer) runDreamLLMStep(ctx restate.ObjectContext, restateSpan, stepName, innerSpan, label string, attempt int, fn func(context.Context) (int, error)) error {
	_, err := restatekit.RunInSpan(ctx, restateSpan, func(stepCtx context.Context, _ restate.RunContext) (int, error) {
		if d.worker == nil || d.worker.store == nil || d.worker.llmClient == nil {
			return 0, nil
		}
		return runDreamPass(withDreamKeyAttempt(stepCtx, attempt), innerSpan, label, fn)
	}, restate.WithName(stepName))
	return err
}

func (d *CovenDreamer) runV2DreamPasses(ctx restate.ObjectContext, stack string, attemptState dreamAttemptState) (entitiesErr, alignmentErr, auditErr, ideasErr error) {
	entitiesErr = d.runDreamLLMStep(ctx, "coven.dreamer.consolidate_entities", "consolidate-entities", "coven.consolidate_entities", "Entity consolidation", attemptState.EntitiesRLAttempt, func(sctx context.Context) (int, error) {
		return ConsolidateEntities(sctx, d.worker.store, d.worker.llmClient)
	})
	alignmentErr = d.runDreamLLMStep(ctx, "coven.dreamer.alignment_reflection", "alignment-reflection", "coven.alignment_reflection", "Alignment reflection", attemptState.AlignmentRLAttempt, func(sctx context.Context) (int, error) {
		return RunAlignmentReflection(sctx, d.worker.store, d.worker.llmClient, stack, time.Now().UTC())
	})
	_, auditErr = restatekit.RunInSpan(ctx, "coven.dreamer.audit_skills", func(stepCtx context.Context, _ restate.RunContext) (int, error) {
		if d.worker == nil || d.worker.store == nil {
			return 0, nil
		}
		return runDreamPass(stepCtx, "coven.audit_skills", "Skill calibration audit", func(sctx context.Context) (int, error) {
			return AuditSkillCalibrations(sctx, d.worker.store, d.worker.publisher, d.worker.customSkillsDir, stack, time.Now().UTC())
		})
	}, restate.WithName("audit-skills"))
	ideasErr = d.runDreamLLMStep(ctx, "coven.dreamer.curate_ideas", "curate-ideas", "coven.curate_ideas", "Daily ideas curation", attemptState.IdeasRLAttempt, func(sctx context.Context) (int, error) {
		return CurateDailyIdeas(sctx, d.worker.store, d.worker.llmClient, stack, time.Now().UTC())
	})
	return entitiesErr, alignmentErr, auditErr, ideasErr
}

func (d *CovenDreamer) runDreamIngestion(ctx restate.ObjectContext, stack string, req DreamRequest, attemptState dreamAttemptState, nextAttemptState *dreamAttemptState) {
	if req.IngestEmails {
		emailRateLimited, emailErr := d.runEmailIngestion(ctx, stack, attemptState.EmailRLAttempt)
		if emailErr != nil {
			log.Printf("[coven-dreamer] ERROR: email ingestion failed for stack %s: %v", stack, emailErr)
		}
		if emailRateLimited {
			nextAttemptState.EmailRLAttempt++
		}
	}
	if req.IngestCalendar {
		calRateLimited, calErr := d.runCalendarIngestion(ctx, stack, attemptState.CalendarRLAttempt)
		if calErr != nil {
			log.Printf("[coven-dreamer] ERROR: calendar ingestion failed for stack %s: %v", stack, calErr)
		}
		if calRateLimited {
			nextAttemptState.CalendarRLAttempt++
		}
	}
}

// Dream runs daily fact and skill consolidation, then schedules the next cycle. Retryable step
// failures are retried by Restate under the server default policy; a step only returns here
// with a terminal (deterministic) error, which is recorded and the next cycle keeps the normal
// interval. A Dream whose due token is stale returns without doing anything.
func (d *CovenDreamer) Dream(ctx restate.ObjectContext, req DreamRequest) error {
	if d == nil {
		return restate.ToTerminalError(oops.In(errDomain).New("coven dreamer is nil"), restate.WithErrorCode(http.StatusBadRequest))
	}
	stack := restate.Key(ctx)
	if stack == "" {
		stack = config.DefaultStack
	}

	due, err := restate.Get[int64](ctx, dreamDueStateKey)
	if err != nil {
		return err
	}
	if due != req.Due {
		log.Printf("[coven-dreamer] skipping superseded dream for stack %s (due %d, live %d)", stack, req.Due, due)
		return nil
	}

	attemptState, err := restate.Get[dreamAttemptState](ctx, dreamAttemptStateKey)
	if err != nil {
		return err
	}

	nextAttemptState := attemptState
	d.runDreamIngestion(ctx, stack, req, attemptState, &nextAttemptState)

	_, factsErr := restatekit.RunInSpan(ctx, "coven.dreamer.consolidate_facts", func(stepCtx context.Context, _ restate.RunContext) (int, error) {
		return d.runConsolidateFacts(withDreamKeyAttempt(stepCtx, attemptState.FactsRLAttempt))
	}, restate.WithName("consolidate-facts"))
	_, skillsErr := restatekit.RunInSpan(ctx, "coven.dreamer.consolidate_skills", func(stepCtx context.Context, _ restate.RunContext) (int, error) {
		return d.runConsolidateSkills(withDreamKeyAttempt(stepCtx, attemptState.SkillsRLAttempt))
	}, restate.WithName("consolidate-skills"))

	var entitiesErr, alignmentErr, auditErr, ideasErr, edgesErr, entityFactsErr error
	if req.Version >= 2 {
		entitiesErr, alignmentErr, auditErr, ideasErr = d.runV2DreamPasses(ctx, stack, attemptState)
	}
	if req.Version >= 3 {
		edgesErr = d.runV3EntityEdgePass(ctx, attemptState.EntitiesRLAttempt)
	}
	if req.Version >= 4 {
		entityFactsErr = d.runV4EntityFactPass(ctx, attemptState.EntityFactsRLAttempt)
	}
	d.bumpDreamAttemptState(attemptState, &nextAttemptState, factsErr, skillsErr, entitiesErr, alignmentErr, ideasErr, entityFactsErr)
	if nextAttemptState != attemptState {
		restate.Set(ctx, dreamAttemptStateKey, nextAttemptState)
	}
	runErr := errors.Join(factsErr, skillsErr, entitiesErr, alignmentErr, auditErr, ideasErr, edgesErr, entityFactsErr)
	if runErr != nil {
		RecordOperation("consolidate", "error", 0)
		log.Printf("[coven-dreamer] ERROR: consolidation failed terminally for stack %s: %v", stack, runErr)
	} else {
		RecordOperation("consolidate", statusSuccess, 0)
	}

	sched, err := restate.Run(ctx, func(restate.RunContext) (dreamSchedule, error) {
		return newDreamSchedule(time.Now(), DefaultDreamingMinInterval), nil
	}, restate.WithName("next-dream"))
	if err != nil {
		return err
	}
	scheduleDream(ctx, stack, sched)
	return nil
}

func (d *CovenDreamer) runV3EntityEdgePass(ctx restate.ObjectContext, attempt int) error {
	_, err := restatekit.RunInSpan(ctx, "coven.dreamer.consolidate_entity_edges", func(stepCtx context.Context, _ restate.RunContext) (int, error) {
		if d.worker == nil || d.worker.store == nil || d.worker.ollama == nil {
			return 0, nil
		}
		return runDreamPass(withDreamKeyAttempt(stepCtx, attempt), "coven.consolidate_entity_edges", "Entity edge consolidation", func(sctx context.Context) (int, error) {
			return ConsolidateEntityEdges(sctx, d.worker.store, d.worker.ollama, d.worker.llmClient)
		})
	}, restate.WithName("consolidate-entity-edges"))
	return err
}

func (d *CovenDreamer) runV4EntityFactPass(ctx restate.ObjectContext, attempt int) error {
	_, err := restatekit.RunInSpan(ctx, "coven.dreamer.consolidate_entity_facts", func(stepCtx context.Context, _ restate.RunContext) (int, error) {
		if d.worker == nil || d.worker.store == nil || d.worker.ollama == nil || d.worker.llmClient == nil {
			return 0, nil
		}
		return runDreamPass(withDreamKeyAttempt(stepCtx, attempt), "coven.consolidate_entity_facts", "Entity fact consolidation", func(sctx context.Context) (int, error) {
			return ConsolidateEntityFacts(sctx, d.worker.store, d.worker.ollama, d.worker.llmClient)
		})
	}, restate.WithName("consolidate-entity-facts"))
	return err
}

func (*CovenDreamer) bumpDreamAttemptState(
	_ dreamAttemptState,
	next *dreamAttemptState,
	factsErr, skillsErr, entitiesErr, alignmentErr, ideasErr, entityFactsErr error,
) {
	if isRateLimitTerminalError(factsErr) {
		next.FactsRLAttempt++
	}
	if isRateLimitTerminalError(skillsErr) {
		next.SkillsRLAttempt++
	}
	if isRateLimitTerminalError(entitiesErr) {
		next.EntitiesRLAttempt++
	}
	if isRateLimitTerminalError(alignmentErr) {
		next.AlignmentRLAttempt++
	}
	if isRateLimitTerminalError(ideasErr) {
		next.IdeasRLAttempt++
	}
	if isRateLimitTerminalError(entityFactsErr) {
		next.EntityFactsRLAttempt++
	}
}
