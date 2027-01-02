package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	restate "github.com/restatedev/sdk-go"
	ingress "github.com/restatedev/sdk-go/ingress"
	"github.com/samber/oops"
	"gopkg.in/yaml.v3"

	"github.com/azylman/aerial/pkg/restatekit"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
)

const (
	hindsightWatermarkStateKey             = "hindsight_watermark"
	hindsightConversationWatermarkStateKey = "hindsight_conversation_watermark"
	hindsightIngestDueStateKey             = "hindsight_ingest_due"
	hindsightEmailSeenStateKey             = "hindsight_email_seen"
	hindsightCalendarSeenStateKey          = "hindsight_calendar_seen"
	hindsightIngestArmKeyPrefix            = "coven:hindsight:ingest:arm:"
	hindsightRetainServiceName             = "HindsightRetainService"
	hindsightThreadObjectName              = "HindsightThread"
	hindsightIngestObjectName              = "HindsightIngest"
	hindsightDefaultTurnBatchLimit         = 50
	hindsightDBTimeout                     = 5 * time.Second
	hindsightMemoryStoreDispatchTimeout    = 3 * time.Second
	hindsightMemoryStoreDocPrefix          = "memory_store:fact:"
	hindsightInFlightHoldMaxAge            = 2 * time.Hour
	hindsightDomainEngineering             = "engineering"
	hindsightDomainPersonal                = "personal"
	maxHindsightRetryBackoff               = 5 * time.Minute
	maxHindsightRetryJitter                = 15 * time.Second
	maxHindsightLocalSaturatedJitter       = 60 * time.Second
	maxHindsightAliasContextPairs          = 20
)

type covenHindsightYAML struct {
	Hindsight *config.HindsightConfig `yaml:"hindsight"`
}

type reloadableHindsightConfig = reloadableYAMLConfig[config.HindsightConfig]

func newReloadableHindsightConfig(configPath string, initial config.HindsightConfig, readFile func(string) ([]byte, error), logger *slog.Logger) *reloadableHindsightConfig {
	if logger == nil {
		logger = slog.Default()
	}
	path := strings.TrimSpace(configPath)
	return newReloadableYAMLConfig("hindsight", path, normalizeHindsightConfig(initial), readFile, func(data []byte) (config.HindsightConfig, bool) {
		var ycfg covenHindsightYAML
		if err := yaml.Unmarshal(data, &ycfg); err != nil {
			logger.Error("[coven] hindsight config reload parse failed; keeping last good config", "path", path, "error", err)
			return config.HindsightConfig{}, false
		}
		if ycfg.Hindsight == nil {
			return normalizeHindsightConfig(config.HindsightConfig{}), true
		}
		next := normalizeHindsightConfig(*ycfg.Hindsight)
		if next.Enabled && (next.URL == "" || next.BankID == "") {
			logger.Error("[coven] invalid hindsight config (enabled without url or bank_id); keeping last good config", "path", path)
			return config.HindsightConfig{}, false
		}
		return next, true
	}, logger)
}

func normalizeHindsightConfig(cfg config.HindsightConfig) config.HindsightConfig {
	cfg.URL = strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	cfg.BankID = strings.TrimSpace(cfg.BankID)
	cfg.EngineeringBankID = strings.TrimSpace(cfg.EngineeringBankID)
	cfg.EngineeringChannelIDs = trimSlice(cfg.EngineeringChannelIDs)
	cfg.DefaultUserName = strings.TrimSpace(cfg.DefaultUserName)
	cfg.AssistantName = strings.TrimSpace(cfg.AssistantName)
	if cfg.IntervalMinutes <= 0 {
		cfg.IntervalMinutes = config.DefaultHindsightIntervalMinutes
	}
	if cfg.TimeoutSeconds <= 0 {
		cfg.TimeoutSeconds = config.DefaultHindsightTimeoutSeconds
	}
	if cfg.MaxConcurrency <= 0 {
		cfg.MaxConcurrency = config.DefaultHindsightMaxConcurrency
	}
	cfg.MinScore = config.NormalizeHindsightMinScore(cfg.MinScore)
	return cfg
}

// resolveHindsightSpeaker returns the first non-empty canonical alias matching any candidate
// (case-insensitive, trimmed), or fallback when none match. Callers pass normalized maps.
func resolveHindsightSpeaker(cfg hindsightResolvedConfig, fallback string, candidates ...string) string {
	if len(cfg.SpeakerAliases) == 0 {
		return fallback
	}
	for _, cand := range candidates {
		key := strings.ToLower(strings.TrimSpace(cand))
		if key == "" {
			continue
		}
		if canonical := strings.TrimSpace(cfg.SpeakerAliases[key]); canonical != "" {
			return canonical
		}
	}
	return fallback
}

// canonicalizeHindsightEmailFrom matches only the parsed email address against cfg.SpeakerAliases
// when an address is present, so a sender-controlled display name can never impersonate a
// configured person or hide an unmatched address. When no email address is present, it falls back
// to matching the trimmed header text.
func canonicalizeHindsightEmailFrom(cfg hindsightResolvedConfig, from string) string {
	trimmed := strings.TrimSpace(from)
	if trimmed == "" {
		return ""
	}
	if email := extractEmailAddress(trimmed); email != "" {
		return resolveHindsightSpeaker(cfg, from, email)
	}
	return resolveHindsightSpeaker(cfg, from, trimmed)
}

// normalizeHindsightTimestamp trims whitespace, strips any trailing bracketed metadata suffix
// injected by eri (e.g. "[America/Los_Angeles; weekday: Wednesday]"), and expands date-only
// YYYY-MM-DD values to RFC3339 midnight UTC so Hindsight receives valid ISO-8601.
func normalizeHindsightTimestamp(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if idx := strings.IndexByte(s, '['); idx >= 0 && strings.HasSuffix(s, "]") {
		s = strings.TrimSpace(s[:idx])
	}
	if len(s) == len("2006-01-02") {
		if _, err := time.Parse("2006-01-02", s); err == nil {
			return s + "T00:00:00Z"
		}
	}
	return s
}

// resolveHindsightBank matches engineering_channel_ids against BOTH parent channel ID and thread ID
// so threads route identically across eri and coven.
func resolveHindsightBank(cfg config.HindsightConfig, channelID, threadID string) (bankID, domain string) {
	ch := strings.TrimSpace(channelID)
	th := strings.TrimSpace(threadID)
	if (ch != "" && slices.Contains(cfg.EngineeringChannelIDs, ch)) ||
		(th != "" && slices.Contains(cfg.EngineeringChannelIDs, th)) {
		bankID = strings.TrimSpace(cfg.EngineeringBankID)
		if bankID == "" {
			bankID = strings.TrimSpace(cfg.BankID)
		}
		return bankID, hindsightDomainEngineering
	}
	return strings.TrimSpace(cfg.BankID), hindsightDomainPersonal
}

func hindsightSourceOrDefault(source string) string {
	s := strings.ToLower(strings.TrimSpace(source))
	if s == "" {
		return hindsightSourceDiscord
	}
	return s
}

func hindsightRetainKeyBase(req HindsightRetainRequest) string {
	if base := strings.TrimSpace(req.SendKeyBase); base != "" {
		return base
	}
	if docID := strings.TrimSpace(req.DocumentID); docID != "" {
		return docID
	}
	if len(req.Items) > 0 && strings.TrimSpace(req.Items[0].DocumentID) != "" {
		return strings.TrimSpace(req.Items[0].DocumentID)
	}
	return "batch"
}

func hindsightRetainSendKey(keyBase string, attempt int) string {
	return fmt.Sprintf("hindsight:retain:%s:a%d", keyBase, attempt)
}

func mapHindsightTerminalCode(statusCode int) restate.Code {
	// Never emit 409 because Restate reserves 409 for invocation cancellation.
	if statusCode == http.StatusConflict {
		return restate.Code(http.StatusPreconditionFailed)
	}
	if statusCode >= 400 && statusCode < 500 {
		return restate.Code(statusCode)
	}
	return restate.Code(http.StatusBadRequest)
}

// HindsightRetainService is a stateless Restate Service executing synchronous Hindsight retain
// calls outside any Virtual Object lock.
type HindsightRetainService struct {
	worker *Worker
}

// NewHindsightRetainService constructs a HindsightRetainService bound to worker.
func NewHindsightRetainService(worker *Worker) *HindsightRetainService {
	return &HindsightRetainService{worker: worker}
}

func hindsightRateLimitBackoff(retryAfter time.Duration, attempt int) time.Duration {
	delay := retryAfter
	if delay <= 0 {
		delay = defaultHindsightRateLimitDelay
	}
	if delay >= maxHindsightRetryBackoff {
		return maxHindsightRetryBackoff
	}
	for range max(0, attempt) {
		if delay >= maxHindsightRetryBackoff/2 {
			return maxHindsightRetryBackoff
		}
		delay *= 2
	}
	return delay
}

func hindsightRetryBaseDelay(res HindsightRetainResult, upstreamAttempt int) time.Duration {
	if res.LocalSaturated {
		return res.RetryAfter
	}
	return hindsightRateLimitBackoff(res.RetryAfter, upstreamAttempt)
}

func hindsightRetryDelay(res HindsightRetainResult, upstreamAttempt int, rng *rand.Rand) time.Duration {
	base := hindsightRetryBaseDelay(res, upstreamAttempt)
	if res.LocalSaturated {
		return base + time.Duration(rng.Int64N(int64(maxHindsightLocalSaturatedJitter)))
	}
	return base + time.Duration(rng.Int64N(int64(maxHindsightRetryJitter)))
}

// Retain performs one synchronous Hindsight retain batch, records Prometheus metrics and
// structured error logs, classifies 4xx/429/503/5xx explicitly, and schedules a jittered delayed retry
// on rate-limit, 503 capacity rejection, or local concurrency saturation.
func (s *HindsightRetainService) Retain(ctx restate.Context, req HindsightRetainRequest) error {
	_ = restatekit.ContextWithTrace(context.Background(), ctx)
	if len(req.Items) == 0 {
		return nil
	}
	source := hindsightSourceOrDefault(req.Source)
	keyBase := hindsightRetainKeyBase(req)

	res, err := restatekit.RunInSpan(ctx, "coven.hindsight.retain", func(stepCtx context.Context, _ restate.RunContext) (HindsightRetainResult, error) {
		cfg := s.worker.reloadHindsightConfig()
		baseURL := strings.TrimRight(strings.TrimSpace(req.BaseURL), "/")
		if baseURL == "" {
			baseURL = cfg.URL
		}
		bankID := strings.TrimSpace(req.BankID)
		if bankID == "" {
			bankID = cfg.BankID
		}
		client := s.worker.getHindsightClient(cfg)
		callReq := req
		callReq.BaseURL = baseURL
		callReq.BankID = bankID
		if strings.TrimSpace(callReq.IdempotencyKey) == "" {
			callReq.IdempotencyKey = keyBase
		}

		// Re-check current fact text before sending so delayed 429 retries, retryable errors,
		// or out-of-order deliveries cannot overwrite a newer version or resurrect a deleted fact.
		var st store.Store
		if s.worker != nil {
			st = s.worker.store
		}
		if drop, checkErr := shouldDropStaleMemoryStoreRetain(stepCtx, st, source, bankID, callReq); checkErr != nil {
			kind := HindsightRetainRetryable
			status := hindsightStatusRetryableError
			if restate.IsTerminalError(checkErr) {
				kind = HindsightRetainTerminal
				status = hindsightStatusTerminalError
			}
			RecordHindsightRetain(source, status, 0)
			return HindsightRetainResult{Kind: kind, Message: checkErr.Error()}, checkErr
		} else if drop {
			return HindsightRetainResult{Kind: HindsightRetainOK}, nil
		}

		callCtx, cancel := context.WithTimeout(stepCtx, cfg.Timeout())
		defer cancel()
		out, callErr := client.Retain(callCtx, bankID, callReq)
		durSec := float64(out.DurationMs) / 1000.0
		switch out.Kind {
		case HindsightRetainOK:
			RecordHindsightRetain(source, statusSuccess, durSec)
			return out, nil
		case HindsightRetainRateLimited:
			RecordHindsightRetain(source, hindsightStatusRateLimited, durSec)
			backoffDelay := hindsightRetryBaseDelay(out, req.UpstreamAttempt)
			slog.WarnContext(stepCtx, "[hindsight] retain rate-limited or at capacity; scheduling delayed retry",
				"source", source,
				"bank_id", bankID,
				"document_id", keyBase,
				"status_code", out.StatusCode,
				"local_saturated", out.LocalSaturated,
				"attempt", req.Attempt,
				"upstream_attempt", req.UpstreamAttempt,
				"retry_after", out.RetryAfter.String(),
				"backoff_delay", backoffDelay.String(),
			)
			return out, nil
		case HindsightRetainTerminal:
			RecordHindsightRetain(source, hindsightStatusTerminalError, durSec)
			slog.ErrorContext(stepCtx, "[hindsight] retain failed terminally",
				"source", source,
				"bank_id", bankID,
				"document_id", keyBase,
				"status_code", out.StatusCode,
				"error", callErr,
			)
			if callErr == nil {
				callErr = oops.In(errDomain).Errorf("hindsight retain terminal failure HTTP %d", out.StatusCode)
			}
			return out, restate.ToTerminalError(callErr, restate.WithErrorCode(mapHindsightTerminalCode(out.StatusCode)))
		default:
			RecordHindsightRetain(source, hindsightStatusRetryableError, durSec)
			slog.ErrorContext(stepCtx, "[hindsight] retain failed with retryable error",
				"source", source,
				"bank_id", bankID,
				"document_id", keyBase,
				"status_code", out.StatusCode,
				"error", callErr,
			)
			if callErr == nil {
				callErr = oops.In(errDomain).Errorf("hindsight retain retryable failure HTTP %d", out.StatusCode)
			}
			return out, callErr
		}
	}, restate.WithName("hindsight-retain"))
	if err != nil {
		return err
	}

	if res.Kind == HindsightRetainRateLimited {
		delay := hindsightRetryDelay(res, req.UpstreamAttempt, restate.Rand(ctx))
		retryReq := req
		retryReq.Attempt = req.Attempt + 1
		if !res.LocalSaturated {
			retryReq.UpstreamAttempt = req.UpstreamAttempt + 1
		}
		retryReq.SendKeyBase = keyBase
		if strings.TrimSpace(retryReq.IdempotencyKey) == "" {
			retryReq.IdempotencyKey = keyBase
		}
		restate.ServiceSend(ctx, hindsightRetainServiceName, "Retain").Send(
			retryReq,
			restate.WithDelay(delay),
			restate.WithIdempotencyKey(hindsightRetainSendKey(keyBase, retryReq.Attempt)),
		)
	}
	return nil
}

// HindsightThread is a Restate Virtual Object keyed by <stack>/<thread_id> that reads completed
// admin turns using its own Restate K/V watermark (never touching Postgres extraction_watermarks)
// and fans out retain batches asynchronously to HindsightRetainService.
type HindsightThread struct {
	worker *Worker
}

// NewHindsightThread constructs a HindsightThread Virtual Object bound to worker.
func NewHindsightThread(worker *Worker) *HindsightThread {
	return &HindsightThread{worker: worker}
}

type hindsightThreadBatchResult struct {
	Enabled   bool                   `json:"enabled"`
	HasMore   bool                   `json:"has_more"`
	MaxRowID  int64                  `json:"max_row_id"`
	RetainReq HindsightRetainRequest `json:"retain_req"`
}

func resolveConfiguredHindsightAssistantName(cfg hindsightResolvedConfig, agent string) string {
	a := strings.TrimSpace(agent)
	if a != "" {
		if canonical := resolveHindsightSpeaker(cfg, "", a); canonical != "" {
			return canonical
		}
		if !strings.EqualFold(a, config.DefaultStack) {
			return a
		}
	}
	return strings.TrimSpace(cfg.AssistantName)
}

func resolveHindsightAssistantName(cfg hindsightResolvedConfig, agent string) string {
	if name := resolveConfiguredHindsightAssistantName(cfg, agent); name != "" {
		return name
	}
	return "Assistant"
}

func formatHindsightDiscordTurns(cfg hindsightResolvedConfig, agent string, turns []store.Message) string {
	userLabel := strings.TrimSpace(cfg.DefaultUserName)
	if userLabel == "" {
		userLabel = "User"
	}
	assistantLabel := resolveHindsightAssistantName(cfg, agent)
	var b strings.Builder
	for i, m := range turns {
		if i > 0 {
			b.WriteString("\n\n")
		}
		if !m.CreatedAt.IsZero() {
			b.WriteByte('[')
			b.WriteString(m.CreatedAt.UTC().Format(time.RFC3339))
			b.WriteString("] ")
		}
		b.WriteString(userLabel)
		b.WriteString(": ")
		b.WriteString(strings.TrimSpace(m.Content))
		b.WriteByte('\n')
		b.WriteString(assistantLabel)
		b.WriteString(": ")
		b.WriteString(strings.TrimSpace(m.ResponseText))
	}
	return b.String()
}

func firstNonEmptyChannelID(turns []store.Message) string {
	for _, m := range turns {
		if ch := strings.TrimSpace(m.ChannelID); ch != "" {
			return ch
		}
	}
	return ""
}

func withHindsightSpeakerContextForAgent(cfg hindsightResolvedConfig, agent, base string) string {
	var parts []string
	if user := strings.TrimSpace(cfg.DefaultUserName); user != "" {
		parts = append(parts, user+" (the user)")
	}
	if assistant := resolveConfiguredHindsightAssistantName(cfg, agent); assistant != "" {
		parts = append(parts, assistant+" (the assistant)")
	}
	if len(parts) == 0 {
		return base
	}
	return base + " — identities: " + strings.Join(parts, ", ")
}

func withHindsightSpeakerContext(cfg hindsightResolvedConfig, base string) string {
	return withHindsightSpeakerContextForAgent(cfg, "", base)
}

func buildHindsightDiscordRetainReq(
	cfg hindsightResolvedConfig,
	agent, channelID, threadID, docID, itemContext, content string,
	lastCreatedAt time.Time,
) HindsightRetainRequest {
	bankID, domain := resolveHindsightBank(cfg.HindsightConfig, channelID, threadID)
	tagChannel := strings.TrimSpace(channelID)
	if tagChannel == "" {
		tagChannel = threadID
	}
	ts := ""
	if !lastCreatedAt.IsZero() {
		ts = lastCreatedAt.UTC().Format(time.RFC3339)
	}
	return HindsightRetainRequest{
		BaseURL:        cfg.URL,
		BankID:         bankID,
		Source:         hindsightSourceDiscord,
		DocumentID:     docID,
		SendKeyBase:    docID,
		IdempotencyKey: docID,
		Items: []HindsightRetainItem{
			{
				Content:    content,
				Context:    withHindsightSpeakerContextForAgent(cfg, agent, itemContext),
				Timestamp:  ts,
				DocumentID: docID,
				Tags: []string{
					"source:" + hindsightSourceDiscord,
					"channel:" + tagChannel,
					"domain:" + domain,
				},
			},
		},
	}
}

func buildHindsightDiscordBatch(cfg hindsightResolvedConfig, agent, threadID string, turns []store.Message, batchLimit int) hindsightThreadBatchResult {
	if len(turns) == 0 {
		return hindsightThreadBatchResult{Enabled: true}
	}
	firstRow := turns[0].RowID
	lastTurn := turns[len(turns)-1]
	lastRow := lastTurn.RowID
	channelID := firstNonEmptyChannelID(turns)
	tagChannel := channelID
	if tagChannel == "" {
		tagChannel = threadID
	}
	docID := fmt.Sprintf("discord:%s:%s:%d-%d", config.NormalizeStack(agent), threadID, firstRow, lastRow)
	itemContext := fmt.Sprintf("Discord thread %s in channel %s", threadID, tagChannel)
	return hindsightThreadBatchResult{
		Enabled:   true,
		HasMore:   len(turns) >= batchLimit,
		MaxRowID:  lastRow,
		RetainReq: buildHindsightDiscordRetainReq(cfg, agent, channelID, threadID, docID, itemContext, formatHindsightDiscordTurns(cfg, agent, turns), lastTurn.CreatedAt),
	}
}

// Extract loads turns strictly after this object's Restate K/V watermark, dispatches the retain
// batch to stateless HindsightRetainService via ServiceSend (never holding the object lock across
// outbound HTTP), and advances the watermark.
func (t *HindsightThread) Extract(ctx restate.ObjectContext, req ExtractJobRequest) error {
	_ = restatekit.ContextWithTrace(context.Background(), ctx)
	key := restate.Key(ctx)
	agent, threadID := config.ParseScopedThreadKey(key)
	if strings.TrimSpace(req.ThreadID) != "" {
		threadID = req.ThreadID
	}
	if strings.TrimSpace(req.Agent) != "" {
		agent = req.Agent
	}
	threadID = strings.TrimSpace(threadID)
	agent = config.NormalizeStack(agent)
	if threadID == "" {
		return nil
	}

	afterRowID, err := restate.Get[int64](ctx, hindsightWatermarkStateKey)
	if err != nil {
		return err
	}

	batch, err := restatekit.RunInSpan(ctx, "coven.hindsight.load_turns", func(stepCtx context.Context, _ restate.RunContext) (hindsightThreadBatchResult, error) {
		baseCfg := t.worker.reloadHindsightConfig()
		if !baseCfg.Enabled || baseCfg.URL == "" || baseCfg.BankID == "" {
			return hindsightThreadBatchResult{Enabled: false}, nil
		}
		overrides := hindsightAliasOverrides(baseCfg)
		cfg := loadDynamicHindsightConfig(stepCtx, t.worker.store, baseCfg)
		dbCtx, cancel := context.WithTimeout(stepCtx, hindsightDBTimeout)
		defer cancel()
		turns, fetchErr := t.worker.store.GetAdminTurnsAfterRowID(dbCtx, threadID, afterRowID, hindsightDefaultTurnBatchLimit, agent)
		if fetchErr != nil {
			return hindsightThreadBatchResult{}, classifyExtractError(fetchErr)
		}
		res := buildHindsightDiscordBatch(cfg, agent, threadID, turns, hindsightDefaultTurnBatchLimit)
		res.RetainReq.Items = enrichHindsightRetainItems(stepCtx, t.worker.store, overrides, res.RetainReq.Items)
		return res, nil
	}, restate.WithName("load-hindsight-turns"))
	if err != nil {
		return err
	}
	if !batch.Enabled || len(batch.RetainReq.Items) == 0 {
		return nil
	}

	restate.ServiceSend(ctx, hindsightRetainServiceName, "Retain").Send(
		batch.RetainReq,
		restate.WithIdempotencyKey(hindsightRetainSendKey(batch.RetainReq.SendKeyBase, 0)),
	)
	restate.Set(ctx, hindsightWatermarkStateKey, batch.MaxRowID)

	if batch.HasMore {
		restate.ObjectSend(ctx, hindsightThreadObjectName, restate.Key(ctx), "Extract").Send(ExtractJobRequest{
			ThreadID: threadID,
			Agent:    agent,
		})
	}
	return nil
}

// HindsightIngestRunRequest carries the due token for one scheduled HindsightIngest run.
type HindsightIngestRunRequest struct {
	Due int64 `json:"due,omitempty"`
}

// HindsightIngest is a Restate Virtual Object keyed by <stack> that maintains independent Gmail,
// Google Calendar, and all-participant Discord conversation cursors in Restate K/V and fans out
// read-only fetched content to HindsightRetainService on a delayed self-send schedule.
type HindsightIngest struct {
	worker *Worker
}

// NewHindsightIngest constructs a HindsightIngest Virtual Object bound to worker.
func NewHindsightIngest(worker *Worker) *HindsightIngest {
	return &HindsightIngest{worker: worker}
}

type hindsightIngestConfigSnapshot struct {
	Hindsight     config.HindsightConfig              `json:"hindsight"`
	Email         config.EmailIngestionConfig         `json:"email"`
	Calendar      config.CalendarIngestionConfig      `json:"calendar"`
	Relationships config.RelationshipExtractionConfig `json:"relationships"`
	NowUnix       int64                               `json:"now_unix"`
}

type hindsightSchedule struct {
	Delay time.Duration `json:"delay"`
	Due   int64         `json:"due"`
}

func scheduleHindsightIngest(ctx restate.ObjectContext, stack string, sched hindsightSchedule) {
	restate.Set(ctx, hindsightIngestDueStateKey, sched.Due)
	send := restate.ObjectSend(ctx, hindsightIngestObjectName, stack, "Run")
	req := HindsightIngestRunRequest{Due: sched.Due}
	if sched.Delay > 0 {
		send.Send(req, restate.WithDelay(sched.Delay))
		return
	}
	send.Send(req)
}

// Arm schedules an immediate HindsightIngest Run for this stack, superseding any prior chain.
func (*HindsightIngest) Arm(ctx restate.ObjectContext, _ struct{}) error {
	stack := config.NormalizeStack(restate.Key(ctx))
	sched, err := restate.Run(ctx, func(restate.RunContext) (hindsightSchedule, error) {
		now := time.Now().UTC()
		return hindsightSchedule{Delay: 0, Due: now.UnixMilli()}, nil
	}, restate.WithName("hindsight-ingest-arm"))
	if err != nil {
		return err
	}
	scheduleHindsightIngest(ctx, stack, sched)
	return nil
}

type hindsightEmailFetchResult struct {
	Skipped   bool                   `json:"skipped"`
	Failed    bool                   `json:"failed"`
	Error     string                 `json:"error,omitempty"`
	RetainReq HindsightRetainRequest `json:"retain_req"`
}

func fetchHindsightEmailRetainWithErr(
	ctx context.Context,
	client EmailClient,
	emailCfg config.EmailIngestionConfig,
	hCfg hindsightResolvedConfig,
	cand EmailCandidate,
) (hindsightEmailFetchResult, error) {
	thread, err := client.GetThreadContent(ctx, emailCfg.UserEmail, cand.ThreadID)
	if err != nil {
		return hindsightEmailFetchResult{Failed: true, Error: err.Error()}, err
	}
	if thread == nil || len(thread.Messages) == 0 {
		return hindsightEmailFetchResult{Skipped: true}, nil
	}
	filterCfg := EmailFilterConfig{
		BlockedSenderPrefixes:          emailCfg.BlockedSenderPrefixes,
		BlockedDomains:                 emailCfg.BlockedDomains,
		ExcludedSentDomains:            emailCfg.ExcludedSentDomains,
		MaxRecipientsForEntityCreation: emailCfg.MaxRecipientsForEntityCreation,
	}
	if cand.IsSent && len(emailCfg.ExcludedSentDomains) > 0 && ShouldDropSentThread(thread, emailCfg.UserEmail, emailCfg.ExcludedSentDomains) {
		return hindsightEmailFetchResult{Skipped: true}, nil
	}
	if !cand.IsSent && shouldDropInboundThread(thread, emailCfg.UserEmail, filterCfg) {
		return hindsightEmailFetchResult{Skipped: true}, nil
	}

	canonicalThread := *thread
	canonicalMsgs := make([]EmailThreadMessage, len(thread.Messages))
	copy(canonicalMsgs, thread.Messages)
	for i := range canonicalMsgs {
		canonicalMsgs[i].From = canonicalizeHindsightEmailFrom(hCfg, canonicalMsgs[i].From)
	}
	canonicalThread.Messages = canonicalMsgs
	fenced := SanitizeAndFenceThread(&canonicalThread, 0)
	docID := "email:" + cand.ThreadID
	keyBase := docID
	if msgID := strings.TrimSpace(cand.LatestMessageID); msgID != "" {
		keyBase = docID + ":" + msgID
	}
	ts := ""
	if !cand.LatestDate.IsZero() {
		ts = cand.LatestDate.UTC().Format(time.RFC3339)
	}
	return hindsightEmailFetchResult{
		RetainReq: HindsightRetainRequest{
			BaseURL:        hCfg.URL,
			BankID:         hCfg.BankID,
			Source:         hindsightSourceEmail,
			DocumentID:     docID,
			SendKeyBase:    keyBase,
			IdempotencyKey: keyBase,
			Items: []HindsightRetainItem{
				{
					Content:    fenced,
					Context:    withHindsightSpeakerContext(hCfg, fmt.Sprintf("Gmail thread %s: %s", cand.ThreadID, strings.TrimSpace(thread.Subject))),
					Timestamp:  ts,
					DocumentID: docID,
					Tags: []string{
						"source:" + hindsightSourceEmail,
						"channel:gmail",
						"domain:" + hindsightDomainPersonal,
					},
				},
			},
		},
	}, nil
}

func fetchHindsightEmailRetain(
	ctx context.Context,
	client EmailClient,
	emailCfg config.EmailIngestionConfig,
	hCfg hindsightResolvedConfig,
	cand EmailCandidate,
) hindsightEmailFetchResult {
	res, err := fetchHindsightEmailRetainWithErr(ctx, client, emailCfg, hCfg, cand)
	if err != nil {
		slog.WarnContext(ctx, "[hindsight] failed to fetch email thread; will retry next cycle", "thread_id", cand.ThreadID, "error", err)
		return hindsightEmailFetchResult{Failed: true, Error: err.Error()}
	}
	return res
}

func (h *HindsightIngest) runEmailIngest(ctx restate.ObjectContext, snap hindsightIngestConfigSnapshot) error {
	if !snap.Hindsight.EmailEnabled || h.worker == nil || h.worker.emailClient == nil {
		return nil
	}
	seen, err := restate.Get[map[string]emailIngestedEntry](ctx, hindsightEmailSeenStateKey)
	if err != nil {
		return err
	}
	if seen == nil {
		seen = make(map[string]emailIngestedEntry)
	}
	emailCfg := snap.Email
	emailCfg.Enabled = true

	searchRes, err := restatekit.RunInSpan(ctx, "coven.hindsight.search_email", func(stepCtx context.Context, _ restate.RunContext) (emailSearchResult, error) {
		return fetchEmailCandidates(stepCtx, h.worker.emailClient, emailCfg, seen)
	}, restate.WithName("hindsight-search-email"))
	if err != nil {
		return err
	}
	if pruned, ok := pruneEmailWatermarks(seen, searchRes.NowUnix); ok {
		seen = pruned
		restate.Set(ctx, hindsightEmailSeenStateKey, seen)
	}

	for _, cand := range searchRes.Candidates {
		res, fetchErr := restatekit.RunInSpan(ctx, "coven.hindsight.fetch_email", func(stepCtx context.Context, _ restate.RunContext) (hindsightEmailFetchResult, error) {
			var st store.Store
			if h.worker != nil {
				st = h.worker.store
			}
			overrides := hindsightAliasOverrides(snap.Hindsight)
			hCfg := loadDynamicHindsightConfig(stepCtx, st, snap.Hindsight)
			out := fetchHindsightEmailRetain(stepCtx, h.worker.emailClient, searchRes.Config, hCfg, cand)
			if !out.Failed && !out.Skipped && len(out.RetainReq.Items) > 0 {
				out.RetainReq.Items = enrichHindsightRetainItems(stepCtx, st, overrides, out.RetainReq.Items)
			}
			return out, nil
		}, restate.WithName("hindsight-fetch-email"))
		if fetchErr != nil {
			return fetchErr
		}
		if res.Failed {
			continue
		}
		if !res.Skipped && len(res.RetainReq.Items) > 0 {
			restate.ServiceSend(ctx, hindsightRetainServiceName, "Retain").Send(
				res.RetainReq,
				restate.WithIdempotencyKey(hindsightRetainSendKey(res.RetainReq.SendKeyBase, 0)),
			)
		}
		seen[cand.ThreadID] = emailIngestedEntry{
			LastMessageID:  cand.LatestMessageID,
			IngestedAtUnix: searchRes.NowUnix,
		}
		restate.Set(ctx, hindsightEmailSeenStateKey, seen)
	}
	return nil
}

func (h *HindsightIngest) runCalendarIngest(ctx restate.ObjectContext, snap hindsightIngestConfigSnapshot) error {
	if !snap.Hindsight.CalendarEnabled || h.worker == nil || h.worker.calendarClient == nil {
		return nil
	}
	seen, err := restate.Get[map[string]int64](ctx, hindsightCalendarSeenStateKey)
	if err != nil {
		return err
	}
	if seen == nil {
		seen = make(map[string]int64)
	}
	calCfg := snap.Calendar
	calCfg.Enabled = true

	seenEntries := make(map[string]calendarIngestedEntry, len(seen))
	for k, ts := range seen {
		seenEntries[k] = calendarIngestedEntry{IngestedAtUnix: ts}
	}

	searchRes, err := restatekit.RunInSpan(ctx, "coven.hindsight.search_calendar", func(stepCtx context.Context, _ restate.RunContext) (calendarSearchResult, error) {
		return fetchCalendarCandidates(stepCtx, h.worker.calendarClient, calCfg, seenEntries), nil
	}, restate.WithName("hindsight-search-calendar"))
	if err != nil {
		return err
	}
	if pruned, ok := pruneCalendarWatermarks(seen, searchRes.NowUnix); ok {
		seen = pruned
		restate.Set(ctx, hindsightCalendarSeenStateKey, seen)
	}

	var prepared []HindsightRetainRequest
	if len(searchRes.Candidates) > 0 {
		var prepErr error
		prepared, prepErr = restatekit.RunInSpan(ctx, "coven.hindsight.prepare_calendar", func(stepCtx context.Context, _ restate.RunContext) ([]HindsightRetainRequest, error) {
			overrides := hindsightAliasOverrides(snap.Hindsight)
			hCfg := loadDynamicHindsightConfig(stepCtx, h.worker.store, snap.Hindsight)
			filterCfg := EmailFilterConfig{}
			reqs := make([]HindsightRetainRequest, 0, len(searchRes.Candidates))
			for _, cand := range searchRes.Candidates {
				keep, cleanAttendees := FilterCalendarEvent(cand.Event, searchRes.Config.UserEmail, searchRes.Config.MaxAttendees, filterCfg)
				if !keep {
					continue
				}
				ev := cand.Event
				if len(cleanAttendees) > 0 {
					canonicalAttendees := make([]CalendarAttendee, len(cleanAttendees))
					for i, att := range cleanAttendees {
						att.Email = resolveHindsightSpeaker(hCfg, att.Email, att.Email)
						canonicalAttendees[i] = att
					}
					ev.Attendees = canonicalAttendees
				} else {
					ev.Attendees = cleanAttendees
				}
				fenced := SanitizeAndFenceCalendarEvents([]CalendarEvent{ev}, defaultCalendarMaxDescChars)
				docID := fmt.Sprintf("calendar:%s:%s", cand.CalendarID, cand.EventKey)
				items := enrichHindsightRetainItems(stepCtx, h.worker.store, overrides, []HindsightRetainItem{
					{
						Content:    fenced,
						Context:    withHindsightSpeakerContext(hCfg, fmt.Sprintf("Google Calendar %s event %s", cand.CalendarID, cand.EventKey)),
						Timestamp:  normalizeHindsightTimestamp(ev.Start),
						DocumentID: docID,
						Tags: []string{
							"source:" + hindsightSourceCalendar,
							"channel:" + cand.CalendarID,
							"domain:" + hindsightDomainPersonal,
						},
					},
				})
				reqs = append(reqs, HindsightRetainRequest{
					BaseURL:        hCfg.URL,
					BankID:         hCfg.BankID,
					Source:         hindsightSourceCalendar,
					DocumentID:     docID,
					SendKeyBase:    docID,
					IdempotencyKey: docID,
					Items:          items,
				})
			}
			return reqs, nil
		}, restate.WithName("hindsight-prepare-calendar"))
		if prepErr != nil {
			return prepErr
		}
	}
	for _, retainReq := range prepared {
		restate.ServiceSend(ctx, hindsightRetainServiceName, "Retain").Send(
			retainReq,
			restate.WithIdempotencyKey(hindsightRetainSendKey(retainReq.SendKeyBase, 0)),
		)
	}
	for _, cand := range searchRes.Candidates {
		seen[cand.EventKey] = searchRes.NowUnix
		restate.Set(ctx, hindsightCalendarSeenStateKey, seen)
	}
	return nil
}

type hindsightConversationFetchResult struct {
	Batches       []HindsightRetainRequest `json:"batches,omitempty"`
	NextWatermark int64                    `json:"next_watermark"`
	Seeded        bool                     `json:"seeded,omitempty"`
}

func conversationAuthorLabel(m store.ConversationMessage) string {
	if name := strings.TrimSpace(m.AuthorGlobalName); name != "" {
		return name
	}
	if name := strings.TrimSpace(m.AuthorName); name != "" {
		return name
	}
	return "unknown-author"
}

// isReservedSpeakerName reports whether name matches any configured alias key, canonical alias
// value, DefaultUserName, AssistantName, or resolved sibling assistant label (case-insensitive, trimmed).
func isReservedSpeakerName(cfg hindsightResolvedConfig, assistantLabel, name string) bool {
	norm := strings.ToLower(strings.TrimSpace(name))
	if norm == "" {
		return false
	}
	if resolveHindsightSpeaker(cfg, "", norm) != "" {
		return true
	}
	if user := strings.ToLower(strings.TrimSpace(cfg.DefaultUserName)); user != "" && norm == user {
		return true
	}
	if asst := strings.ToLower(strings.TrimSpace(cfg.AssistantName)); asst != "" && norm == asst {
		return true
	}
	if resolved := strings.ToLower(strings.TrimSpace(assistantLabel)); resolved != "" && norm == resolved {
		return true
	}
	for _, canonical := range cfg.SpeakerAliases {
		if strings.ToLower(strings.TrimSpace(canonical)) == norm {
			return true
		}
	}
	return false
}

// formatConversationSpeaker resolves only stable identifiers (Discord ID, username) through
// SpeakerAliases. If neither matches and the sender-controlled display name collides with a
// configured alias key or canonical/configured speaker name (including the batch's resolved
// assistant label), the author's real handle or ID is appended so messages stay distinguishable.
func formatConversationSpeaker(cfg hindsightResolvedConfig, assistantLabel string, m store.ConversationMessage) string {
	if canonical := resolveHindsightSpeaker(cfg, "", m.AuthorID, m.AuthorName); canonical != "" {
		return canonical
	}
	label := conversationAuthorLabel(m)
	if global := strings.TrimSpace(m.AuthorGlobalName); global != "" && isReservedSpeakerName(cfg, assistantLabel, global) {
		if user := strings.TrimSpace(m.AuthorName); user != "" && !strings.EqualFold(global, user) {
			return label + " (@" + user + ")"
		}
		if id := strings.TrimSpace(m.AuthorID); id != "" {
			return label + " (id:" + id + ")"
		}
	}
	return label
}

func formatHindsightConversationMessages(cfg hindsightResolvedConfig, agent string, msgs []store.ConversationMessage) string {
	assistantLabel := resolveHindsightAssistantName(cfg, agent)
	var b strings.Builder
	for i, m := range msgs {
		if i > 0 {
			b.WriteByte('\n')
		}
		if !m.CreatedAt.IsZero() {
			b.WriteByte('[')
			b.WriteString(m.CreatedAt.UTC().Format(time.RFC3339))
			b.WriteString("] ")
		}
		b.WriteString(formatConversationSpeaker(cfg, assistantLabel, m))
		if replyTo := strings.TrimSpace(m.ReplyingToAuthor); replyTo != "" {
			b.WriteString(" (replying to ")
			// eri stores ReplyingToAuthor as "@<username>"; strip leading "@" for alias lookup
			// while keeping the original string as the fallback when unmatched.
			b.WriteString(resolveHindsightSpeaker(cfg, replyTo, strings.TrimPrefix(replyTo, "@")))
			b.WriteByte(')')
		}
		b.WriteString(": ")
		b.WriteString(strings.TrimSpace(m.Content))
		if store.HasExtractableResponse(m.ResponseText) {
			b.WriteByte('\n')
			b.WriteString(assistantLabel)
			b.WriteString(": ")
			b.WriteString(strings.TrimSpace(m.ResponseText))
		}
	}
	return b.String()
}

func firstNonEmptyConversationMeta(msgs []store.ConversationMessage) (channelID, channelName, threadName string) {
	for _, m := range msgs {
		if channelID == "" {
			channelID = strings.TrimSpace(m.ChannelID)
		}
		if channelName == "" {
			channelName = strings.TrimSpace(m.ChannelName)
		}
		if threadName == "" {
			threadName = strings.TrimSpace(m.ThreadName)
		}
	}
	return channelID, channelName, threadName
}

func formatHindsightConversationContext(threadID, tagChannel, channelName, threadName string) string {
	var b strings.Builder
	b.WriteString("Discord thread ")
	b.WriteString(threadID)
	if threadName != "" {
		b.WriteString(" (")
		b.WriteString(threadName)
		b.WriteByte(')')
	}
	b.WriteString(" in channel ")
	if channelName != "" {
		b.WriteByte('#')
		b.WriteString(channelName)
		b.WriteString(" (")
		b.WriteString(tagChannel)
		b.WriteByte(')')
	} else {
		b.WriteString(tagChannel)
	}
	return b.String()
}

func filterNonEmptyConversationMessages(msgs []store.ConversationMessage) []store.ConversationMessage {
	for _, m := range msgs {
		if strings.TrimSpace(m.Content) == "" {
			out := make([]store.ConversationMessage, 0, len(msgs))
			for _, item := range msgs {
				if strings.TrimSpace(item.Content) != "" {
					out = append(out, item)
				}
			}
			return out
		}
	}
	return msgs
}

func buildHindsightConversationBatch(cfg hindsightResolvedConfig, agent, threadID string, msgs []store.ConversationMessage) HindsightRetainRequest {
	msgs = filterNonEmptyConversationMessages(msgs)
	if len(msgs) == 0 {
		return HindsightRetainRequest{}
	}
	firstRow := msgs[0].RowID
	lastMsg := msgs[len(msgs)-1]
	lastRow := lastMsg.RowID
	channelID, channelName, threadName := firstNonEmptyConversationMeta(msgs)
	tagChannel := channelID
	if tagChannel == "" {
		tagChannel = threadID
	}
	docID := fmt.Sprintf("discord:conv:%s:%s:%d-%d", config.NormalizeStack(agent), threadID, firstRow, lastRow)
	itemContext := formatHindsightConversationContext(threadID, tagChannel, channelName, threadName)
	return buildHindsightDiscordRetainReq(cfg, agent, channelID, threadID, docID, itemContext, formatHindsightConversationMessages(cfg, agent, msgs), lastMsg.CreatedAt)
}

func buildHindsightConversationBatches(cfg hindsightResolvedConfig, stack string, groups []relationshipThreadGroup) []HindsightRetainRequest {
	batches := make([]HindsightRetainRequest, 0, len(groups))
	for _, g := range groups {
		// Skip answered admin turns because HindsightThread already ingests them with replies;
		// callers keep g.Messages intact so nextWatermark advances contiguously past them.
		filtered := make([]store.ConversationMessage, 0, len(g.Messages))
		for _, m := range g.Messages {
			if m.IsAdmin && m.HasResponse {
				continue
			}
			filtered = append(filtered, m)
		}
		if len(filtered) == 0 {
			continue
		}
		if retainReq := buildHindsightConversationBatch(cfg, stack, g.ThreadID, filtered); len(retainReq.Items) > 0 {
			batches = append(batches, retainReq)
		}
	}
	return batches
}

func (h *HindsightIngest) runConversationIngest(ctx restate.ObjectContext, stack string, snap hindsightIngestConfigSnapshot) error {
	if !snap.Hindsight.Enabled || snap.Hindsight.URL == "" || snap.Hindsight.BankID == "" || h.worker == nil || h.worker.store == nil {
		return nil
	}
	afterRowID, err := restate.Get[int64](ctx, hindsightConversationWatermarkStateKey)
	if err != nil {
		return err
	}

	res, err := restatekit.RunInSpan(ctx, "coven.hindsight.fetch_conversations", func(stepCtx context.Context, _ restate.RunContext) (hindsightConversationFetchResult, error) {
		relCfg := normalizeRelationshipConfig(snap.Relationships)
		dbCtx, cancel := context.WithTimeout(stepCtx, hindsightDBTimeout)
		defer cancel()

		cursor := afterRowID
		seeded := false
		if cursor == 0 {
			seedRowID, seedErr := h.worker.store.GetConversationSeedRowID(dbCtx, stack, time.Duration(relCfg.InitialLookbackHours)*time.Hour)
			if seedErr != nil {
				return hindsightConversationFetchResult{}, classifyExtractError(oops.In(errDomain).Wrapf(seedErr, "failed to seed hindsight conversation watermark"))
			}
			cursor = seedRowID
			seeded = true
		}

		oldestInFlightRowID, inFlightErr := h.worker.store.GetOldestInFlightMessageRowID(dbCtx, cursor, stack, hindsightInFlightHoldMaxAge)
		if inFlightErr != nil {
			return hindsightConversationFetchResult{}, classifyExtractError(oops.In(errDomain).Wrapf(inFlightErr, "failed to check in-flight hindsight conversation messages"))
		}

		var (
			msgs     []store.ConversationMessage
			fetchErr error
		)
		if oldestInFlightRowID > 0 {
			maxRowID := oldestInFlightRowID - 1
			if maxRowID <= cursor {
				return hindsightConversationFetchResult{
					NextWatermark: cursor,
					Seeded:        seeded,
				}, nil
			}
			msgs, fetchErr = h.worker.store.GetConversationMessagesInRange(
				dbCtx,
				cursor,
				maxRowID,
				relCfg.MaxMessagesPerRun,
				stack,
				relCfg.IncludeBotMessages,
				relCfg.ExcludedChannelIDs,
				relCfg.ExcludedAuthorIDs,
			)
		} else {
			msgs, fetchErr = h.worker.store.GetUnextractedConversationMessages(
				dbCtx,
				cursor,
				relCfg.MaxMessagesPerRun,
				stack,
				relCfg.IncludeBotMessages,
				relCfg.ExcludedChannelIDs,
				relCfg.ExcludedAuthorIDs,
			)
		}
		if fetchErr != nil {
			return hindsightConversationFetchResult{}, classifyExtractError(oops.In(errDomain).Wrapf(fetchErr, "failed to fetch hindsight conversation messages"))
		}

		groups, emptyRowIDs, _ := groupRelationshipMessages(msgs, relCfg.MaxThreadsPerRun)
		nextWatermark := computeContiguousWatermark(cursor, groups, emptyRowIDs, 0)
		overrides := hindsightAliasOverrides(snap.Hindsight)
		hCfg := loadDynamicHindsightConfig(stepCtx, h.worker.store, snap.Hindsight)
		batches := buildHindsightConversationBatches(hCfg, stack, groups)
		for i := range batches {
			batches[i].Items = enrichHindsightRetainItems(stepCtx, h.worker.store, overrides, batches[i].Items)
		}
		return hindsightConversationFetchResult{
			Batches:       batches,
			NextWatermark: nextWatermark,
			Seeded:        seeded,
		}, nil
	}, restate.WithName("hindsight-fetch-conversations"))
	if err != nil {
		return err
	}

	for _, retainReq := range res.Batches {
		restate.ServiceSend(ctx, hindsightRetainServiceName, "Retain").Send(
			retainReq,
			restate.WithIdempotencyKey(hindsightRetainSendKey(retainReq.SendKeyBase, 0)),
		)
	}
	if res.Seeded || res.NextWatermark > afterRowID {
		restate.Set(ctx, hindsightConversationWatermarkStateKey, res.NextWatermark)
	}
	return nil
}

// Run executes one Gmail + Calendar + all-participant Discord conversation ingestion cycle into
// Hindsight and schedules the next run.
func (h *HindsightIngest) Run(ctx restate.ObjectContext, req HindsightIngestRunRequest) error {
	_ = restatekit.ContextWithTrace(context.Background(), ctx)
	stack := config.NormalizeStack(restate.Key(ctx))
	due, err := restate.Get[int64](ctx, hindsightIngestDueStateKey)
	if err != nil {
		return err
	}
	if due != req.Due {
		return nil
	}

	snap, err := restate.Run(ctx, func(restate.RunContext) (hindsightIngestConfigSnapshot, error) {
		now := time.Now().UTC()
		return hindsightIngestConfigSnapshot{
			Hindsight:     h.worker.reloadHindsightConfig(),
			Email:         h.worker.reloadEmailConfig(),
			Calendar:      h.worker.reloadCalendarConfig(),
			Relationships: normalizeRelationshipConfig(h.worker.reloadRelationshipConfig()),
			NowUnix:       now.Unix(),
		}, nil
	}, restate.WithName("load-hindsight-ingest-config"))
	if err != nil {
		return err
	}

	if snap.Hindsight.Enabled && snap.Hindsight.URL != "" && snap.Hindsight.BankID != "" {
		if err := h.runEmailIngest(ctx, snap); err != nil {
			return err
		}
		if err := h.runCalendarIngest(ctx, snap); err != nil {
			return err
		}
		if err := h.runConversationIngest(ctx, stack, snap); err != nil {
			return err
		}
	}

	interval := snap.Hindsight.Interval()
	sched, err := restate.Run(ctx, func(restate.RunContext) (hindsightSchedule, error) {
		next := time.Now().UTC().Add(interval)
		return hindsightSchedule{Delay: interval, Due: next.UnixMilli()}, nil
	}, restate.WithName("next-hindsight-ingest"))
	if err != nil {
		return err
	}
	scheduleHindsightIngest(ctx, stack, sched)
	return nil
}

// dispatchHindsightExtract forwards thread ingestion to the HindsightThread Virtual Object.
func dispatchHindsightExtract(ctx context.Context, worker *Worker, targetAgent, threadID string, msgKey ...string) error {
	cleanIngress := strings.TrimRight(strings.TrimSpace(worker.RestateIngressURL()), "/")
	ic := ingress.NewClient(cleanIngress, ingress.WithHttpClient(tracing.Client(worker.HTTPClient())))
	scopedKey := config.ScopedThreadKey(targetAgent, threadID)
	req := ExtractJobRequest{
		ThreadID: threadID,
		Agent:    targetAgent,
	}
	var opts []ingress.SendOption
	if len(msgKey) > 0 && strings.TrimSpace(msgKey[0]) != "" {
		opts = append(opts, restate.WithIdempotencyKey(fmt.Sprintf("hindsight:extract:%s:%s", scopedKey, strings.TrimSpace(msgKey[0]))))
	}
	_, err := ingress.ObjectSend[ExtractJobRequest](ic, hindsightThreadObjectName, url.PathEscape(scopedKey), "Extract").Send(ctx, req, opts...)
	return err
}

// newHindsightMemoryStoreHook returns a non-blocking, best-effort hook that mirrors explicit
// memory_store inserts and updates into HindsightRetainService via Restate ingress.
func newHindsightMemoryStoreHook(worker *Worker) func(ctx context.Context, factID int64, action, factText, sourceAgent, sourceThreadID string) {
	return func(ctx context.Context, factID int64, action, factText, sourceAgent, sourceThreadID string) {
		go dispatchHindsightMemoryStoreRetain(context.WithoutCancel(ctx), worker, factID, action, factText, sourceAgent, sourceThreadID)
	}
}

func parseHindsightMemoryStoreFactID(docID string) (int64, bool) {
	raw, ok := strings.CutPrefix(strings.TrimSpace(docID), hindsightMemoryStoreDocPrefix)
	if !ok || raw == "" {
		return 0, false
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		return 0, false
	}
	return id, true
}

func shouldDropStaleMemoryStoreRetain(ctx context.Context, st store.Store, source, bankID string, req HindsightRetainRequest) (bool, error) {
	if source != hindsightSourceMemoryStore || st == nil || len(req.Items) == 0 {
		return false, nil
	}
	docID := strings.TrimSpace(req.DocumentID)
	if docID == "" {
		docID = strings.TrimSpace(req.Items[0].DocumentID)
	}
	factID, ok := parseHindsightMemoryStoreFactID(docID)
	if !ok {
		return false, nil
	}
	dbCtx, cancel := context.WithTimeout(ctx, hindsightDBTimeout)
	defer cancel()
	prov, err := st.GetFactProvenance(dbCtx, factID)
	if errors.Is(err, store.ErrFactNotFound) {
		slog.InfoContext(ctx, "[hindsight] dropping stale memory_store retain; fact no longer exists",
			"source", source,
			"bank_id", bankID,
			"document_id", docID,
			"fact_id", factID,
		)
		return true, nil
	}
	if err != nil {
		return false, classifyExtractError(oops.In(errDomain).With("fact_id", factID, "document_id", docID).Wrapf(err, "failed to verify current memory_store fact before hindsight retain"))
	}
	if prov != nil && strings.TrimSpace(prov.Fact.FactText) != strings.TrimSpace(req.Items[0].Content) {
		slog.InfoContext(ctx, "[hindsight] dropping stale memory_store retain; fact was superseded",
			"source", source,
			"bank_id", bankID,
			"document_id", docID,
			"fact_id", factID,
		)
		return true, nil
	}
	return false, nil
}

// dispatchHindsightMemoryStoreRetain sends a single explicit memory_store fact write to
// HindsightRetainService under a short bounded timeout, logging warnings instead of failing.
// Because FactInput/facts only record source_thread_id (not parent channel ID), routing matches
// engineering_channel_ids against sourceThreadID; threads matched only by parent channel ID fall
// back to cfg.BankID and domain:personal.
func dispatchHindsightMemoryStoreRetain(ctx context.Context, worker *Worker, factID int64, action, factText, sourceAgent, sourceThreadID string) {
	dispatchHindsightMemoryStoreRetainWithTimeouts(ctx, worker, factID, action, factText, sourceAgent, sourceThreadID, hindsightMemoryStoreDispatchTimeout, hindsightMemoryStoreDispatchTimeout)
}

func dispatchHindsightMemoryStoreRetainWithTimeouts(ctx context.Context, worker *Worker, factID int64, action, factText, sourceAgent, sourceThreadID string, enrichTimeout, sendTimeout time.Duration) {
	if worker == nil || factID <= 0 {
		return
	}
	trimmedText := strings.TrimSpace(factText)
	if trimmedText == "" {
		return
	}
	if action != factActionInserted && action != factActionUpdated {
		return
	}
	baseCfg := worker.reloadHindsightConfig()
	if !baseCfg.Enabled || baseCfg.URL == "" || baseCfg.BankID == "" {
		return
	}
	cleanIngress := strings.TrimRight(strings.TrimSpace(worker.RestateIngressURL()), "/")
	if cleanIngress == "" {
		return
	}

	// Keep enrichment on its own bounded context so slow Postgres lookups never exhaust the send budget.
	enrichCtx, enrichCancel := context.WithTimeout(context.WithoutCancel(ctx), enrichTimeout)
	overrides := hindsightAliasOverrides(baseCfg)
	cfg := loadDynamicHindsightConfig(enrichCtx, worker.store, baseCfg)

	now := time.Now().UTC()
	docID := fmt.Sprintf("%s%d", hindsightMemoryStoreDocPrefix, factID)
	sendKeyBase := docID
	if action == factActionUpdated {
		sendKeyBase = fmt.Sprintf("%s:u:%d", docID, now.UnixNano())
	}
	bankID, domain := resolveHindsightBank(cfg.HindsightConfig, "", sourceThreadID)
	baseContext := "Explicit memory_store save"
	if th := strings.TrimSpace(sourceThreadID); th != "" {
		baseContext = "Explicit memory_store save in thread " + th
	}
	normAgent := config.NormalizeStack(sourceAgent)
	items := enrichHindsightRetainItems(enrichCtx, worker.store, overrides, []HindsightRetainItem{
		{
			Content:    trimmedText,
			Context:    withHindsightSpeakerContextForAgent(cfg, sourceAgent, baseContext),
			Timestamp:  now.Format(time.RFC3339),
			DocumentID: docID,
			Tags: []string{
				"source:" + hindsightSourceMemoryStore,
				"agent:" + normAgent,
				"domain:" + domain,
			},
		},
	})
	enrichCancel()

	req := HindsightRetainRequest{
		BaseURL:        cfg.URL,
		BankID:         bankID,
		Source:         hindsightSourceMemoryStore,
		DocumentID:     docID,
		SendKeyBase:    sendKeyBase,
		IdempotencyKey: sendKeyBase,
		Items:          items,
	}

	sendCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), sendTimeout)
	defer cancel()
	ic := ingress.NewClient(cleanIngress, ingress.WithHttpClient(tracing.Client(worker.HTTPClient())))
	if _, err := ingress.ServiceSend[HindsightRetainRequest](ic, hindsightRetainServiceName, "Retain").Send(
		sendCtx,
		req,
		restate.WithIdempotencyKey(hindsightRetainSendKey(sendKeyBase, 0)),
	); err != nil {
		slog.WarnContext(sendCtx, "[hindsight] failed to dispatch memory_store retain; primary coven write succeeded",
			"fact_id", factID,
			"action", action,
			"agent", normAgent,
			"error", err,
		)
	}
}

// SlimFactExtractionPrompt instructs CovenThread to extract only proactive_preferences and
// procedural_candidates (durable facts and entities are owned by Hindsight and CovenRelationships).
const SlimFactExtractionPrompt = `Analyze the following conversation transcript and extract any durable behavioral/proactive preferences and reusable procedural skills or friction guardrails.

Requirements:
1. Output ONLY a valid JSON object matching this exact schema:
{
  "procedural_candidates": [
    {
      "domain": "discord",
      "loaded_skill": "name-of-loaded-skill-or-empty",
      "trigger": "A clear description of when this procedural skill should activate",
      "steps": ["Step 1 description", "Step 2 description"],
      "avoid": ["Pitfall or failure mode to avoid"]
    }
  ],
  "proactive_preferences": [
    {
      "scope": "global",
      "rule_text": "Concise behavioral or proactive cadence preference",
      "action": "upsert|deactivate"
    }
  ]
}
2. 30-Day Durability & Settled-State Test: Extract ONLY items that will remain true and actionable 30+ days from now without requiring a follow-up event. Never extract transient in-flight states or plaintext credentials:
   - Never extract pending deliveries, shipping/order statuses, or items "awaiting delivery" / "on the way".
   - Never extract temporary troubleshooting, active debugging sessions, or tasks "currently in progress" / "about to run".
   - Never extract ephemeral PR numbers, commit SHAs, branch names, coverage/LoC metrics, CI/CD deploy statuses, or Vanadis chunk IDs.
   - Never extract literal plaintext passwords, passphrases, API keys, secret tokens, private keys, or PIN codes.
3. Procedural Skills & Friction Guardrails (30-Day Durability Test):
   Extract reusable procedural workflows ("steps") and tool/retry failure guardrails ("avoid") into "procedural_candidates" ONLY when they pass the 30-day durability test (Rule 2) AND a working resolution was verified:
   - Tool or CLI friction (including 1-liner flag/environment workarounds or multi-step domain workflows) occurs AND the turn resolved it with a generalizable procedure or workaround that will remain valid 30+ days from now.
   - User gives durable procedural corrections or instructions on how to execute a domain workflow or existing skill.
   - Never extract unresolved dead-ends, ephemeral PR/commit/chunk IDs, or negative tool claims ("tool X is broken") without a verified working alternative; format "avoid" items as an imperative rule plus one clause of why.
   If a skill was loaded for this turn, set "loaded_skill" to that skill name; otherwise set it to "".
   If no procedural friction or reusable workflows are present, set "procedural_candidates": [].
4. Proactive Preferences ("proactive_preferences"):
   Extract behavioral or proactive adjustments (repeated user corrections, noisy alerts, timing/cadence preferences) into "proactive_preferences" with scope (default "global"), rule_text, and action ("upsert" or "deactivate") ONLY when clearly supported by conversation friction or explicit feedback. If none apply, set "proactive_preferences": [].
5. If a transcript batch contains no proactive preferences or procedural candidates, the response MUST be {"proactive_preferences": [], "procedural_candidates": []} — never prose, apologies, or explanations.
6. Do NOT include prose, explanations, or markdown text formatting outside the JSON object.
`

func buildFactExtractionPrompt(ctx context.Context, s store.Store, threadID, transcript string, agent ...string) (string, error) {
	priorSummary, priorTurns, ctxErr := s.GetThreadContextBeforeWatermark(ctx, threadID, 2, agent...)
	if ctxErr != nil {
		return "", oops.In(errDomain).Wrapf(ctxErr, "failed to get thread context before watermark")
	}

	_, toolCalls, trajErr := s.GetThreadTrajectoryContext(ctx, threadID, agent...)
	if trajErr != nil {
		return "", oops.In(errDomain).Wrapf(trajErr, "failed to get thread trajectory context")
	}
	loadedSkills := store.ExtractLoadedSkillsFromCalls(toolCalls)

	var b strings.Builder
	b.WriteString(SlimFactExtractionPrompt)
	b.WriteString("\nInstructions for Coreference Resolution:\nResolve any pronouns (he, she, they, it) or relative references in new turns using prior context.\n")
	if trimmedSummary := strings.TrimSpace(priorSummary); trimmedSummary != "" {
		b.WriteString("\nPRIOR THREAD SUMMARY:\n")
		b.WriteString(trimmedSummary)
		b.WriteString("\n")
	}
	if len(priorTurns) > 0 {
		formattedPrior := formatExtractableTurns(priorTurns)
		if strings.TrimSpace(formattedPrior) != "" {
			b.WriteString("\nPRIOR TURNS (FOR COREFERENCE RESOLUTION ONLY - DO NOT EXTRACT FACTS FROM PRIOR TURNS):\n")
			b.WriteString(formattedPrior)
		}
	}
	if len(loadedSkills) > 0 {
		b.WriteString("\nLOADED SKILLS IN TURN:\n")
		for _, ls := range loadedSkills {
			b.WriteString("- ")
			b.WriteString(ls)
			b.WriteString("\n")
		}
	}
	if len(toolCalls) > 0 {
		b.WriteString("\nTOOL CALLS IN TURN:\n")
		for _, tc := range toolCalls {
			b.WriteString(tc)
			b.WriteString("\n")
		}
	}
	b.WriteString("\nNEW UNEXTRACTED TURNS:\n")
	b.WriteString(transcript)
	return b.String(), nil
}
