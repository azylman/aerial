package server

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	restate "github.com/restatedev/sdk-go"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/restatekit"
	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
)

const (
	hindsightBackfillStateKey      = "hindsight_backfill_state"
	hindsightBackfillSeenEmailsKey = "hindsight_backfill_seen_emails"
	hindsightBackfillObjectName    = "HindsightBackfill"

	hindsightBackfillPhaseDiscord      = "discord"
	hindsightBackfillPhaseEmailSent    = "email_sent"
	hindsightBackfillPhaseEmailPrimary = "email_primary"

	defaultHindsightBackfillEmailDays          = 90
	minHindsightBackfillEmailDays              = 1
	maxHindsightBackfillEmailDays              = 365
	defaultHindsightBackfillEmailWindowDays    = 3
	minHindsightBackfillEmailWindowDays        = 1
	maxHindsightBackfillEmailWindowDays        = 14
	defaultHindsightBackfillMaxThreadsPerBatch = 3
	minHindsightBackfillMaxThreadsPerBatch     = 1
	maxHindsightBackfillMaxThreadsPerBatch     = 20
	defaultHindsightBackfillMaxTurnsPerBatch   = 100
	minHindsightBackfillMaxTurnsPerBatch       = 10
	maxHindsightBackfillMaxTurnsPerBatch       = 500
	defaultHindsightBackfillEmailBatchLimit    = 3
	minHindsightBackfillEmailBatchLimit        = 1
	maxHindsightBackfillEmailBatchLimit        = 10
	defaultHindsightBackfillPaceSeconds        = 30
	minHindsightBackfillPaceSeconds            = 5
	maxHindsightBackfillPaceSeconds            = 3600
)

// StartHindsightBackfillRequest configures a paced, resumable raw-history backfill into Hindsight.
type StartHindsightBackfillRequest struct {
	IncludeDiscord      *bool `json:"include_discord,omitempty"`
	IncludeEmail        *bool `json:"include_email,omitempty"`
	IncludePrimaryEmail *bool `json:"include_primary_email,omitempty"`
	AfterRowID          int64 `json:"after_row_id,omitempty"`
	EndRowID            int64 `json:"end_row_id,omitempty"`
	EmailDays           int   `json:"email_days,omitempty"`
	EmailWindowDays     int   `json:"email_window_days,omitempty"`
	MaxThreadsPerBatch  int   `json:"max_threads_per_batch,omitempty"`
	MaxTurnsPerBatch    int   `json:"max_turns_per_batch,omitempty"`
	EmailBatchLimit     int   `json:"email_batch_limit,omitempty"`
	PaceSeconds         int   `json:"pace_seconds,omitempty"`
}

// StepHindsightBackfillRequest triggers the next paced batch of an active Hindsight backfill run.
type StepHindsightBackfillRequest struct {
	RunID string `json:"run_id"`
}

// StatusHindsightBackfillRequest queries Hindsight backfill status (empty struct; avoids restate.Void).
type StatusHindsightBackfillRequest struct{}

// CancelHindsightBackfillRequest cancels an active Hindsight backfill run (empty struct; avoids restate.Void).
type CancelHindsightBackfillRequest struct{}

// HindsightBackfillState is the durable Restate K/V state stored under hindsight_backfill_state.
type HindsightBackfillState struct {
	RunID                  string `json:"run_id,omitempty"`
	Active                 bool   `json:"active"`
	Phase                  string `json:"phase,omitempty"`
	IncludeDiscord         bool   `json:"include_discord"`
	IncludeEmail           bool   `json:"include_email"`
	IncludePrimaryEmail    bool   `json:"include_primary_email"`
	AfterRowID             int64  `json:"after_row_id,omitempty"`
	EndRowID               int64  `json:"end_row_id,omitempty"`
	CursorRowID            int64  `json:"cursor_row_id,omitempty"`
	EmailStartUnix         int64  `json:"email_start_unix,omitempty"`
	EmailEndUnix           int64  `json:"email_end_unix,omitempty"`
	EmailCursorUnix        int64  `json:"email_cursor_unix,omitempty"`
	EmailWindowDays        int    `json:"email_window_days,omitempty"`
	EmailBatchLimit        int    `json:"email_batch_limit,omitempty"`
	EmailPageToken         string `json:"email_page_token,omitempty"`
	MaxThreadsPerBatch     int    `json:"max_threads_per_batch,omitempty"`
	MaxTurnsPerBatch       int    `json:"max_turns_per_batch,omitempty"`
	PaceSeconds            int    `json:"pace_seconds,omitempty"`
	ThreadsDispatched      int    `json:"threads_dispatched,omitempty"`
	TurnsDispatched        int    `json:"turns_dispatched,omitempty"`
	EmailThreadsDispatched int    `json:"email_threads_dispatched,omitempty"`
	EmailThreadsFailed     int    `json:"email_threads_failed,omitempty"`
	BatchesCompleted       int    `json:"batches_completed,omitempty"`
	LastError              string `json:"last_error,omitempty"`
}

// HindsightBackfillStatus mirrors HindsightBackfillState plus the count of seen email threads.
type HindsightBackfillStatus struct {
	HindsightBackfillState

	SeenEmailCount int `json:"seen_email_count"`
}

type normalizedHindsightBackfillParams struct {
	includeDiscord      bool
	includeEmail        bool
	includePrimaryEmail bool
	afterRowID          int64
	endRowID            int64
	emailDays           int
	emailWindowDays     int
	maxThreadsPerBatch  int
	maxTurnsPerBatch    int
	emailBatchLimit     int
	paceSeconds         int
}

func validateBoundedInt(field string, val, defVal, minVal, maxVal int) (int, error) {
	if val == 0 {
		val = defVal
	}
	if val < minVal || val > maxVal {
		return 0, restate.ToTerminalError(
			oops.In(errDomain).With(field, val).Errorf("%s must be between %d and %d", field, minVal, maxVal),
			restate.WithErrorCode(http.StatusBadRequest),
		)
	}
	return val, nil
}

func normalizeStartHindsightBackfillRequest(req StartHindsightBackfillRequest) (normalizedHindsightBackfillParams, error) {
	includeDiscord := true
	if req.IncludeDiscord != nil {
		includeDiscord = *req.IncludeDiscord
	}
	includeEmail := true
	if req.IncludeEmail != nil {
		includeEmail = *req.IncludeEmail
	}
	includePrimaryEmail := true
	if req.IncludePrimaryEmail != nil {
		includePrimaryEmail = *req.IncludePrimaryEmail
	}
	if !includeDiscord && !includeEmail {
		return normalizedHindsightBackfillParams{}, restate.ToTerminalError(
			oops.In(errDomain).New("at least one of include_discord or include_email must be true"),
			restate.WithErrorCode(http.StatusBadRequest),
		)
	}
	if req.AfterRowID < 0 {
		return normalizedHindsightBackfillParams{}, restate.ToTerminalError(
			oops.In(errDomain).With("after_row_id", req.AfterRowID).Errorf("after_row_id must be >= 0"),
			restate.WithErrorCode(http.StatusBadRequest),
		)
	}
	if req.EndRowID < 0 {
		return normalizedHindsightBackfillParams{}, restate.ToTerminalError(
			oops.In(errDomain).With("end_row_id", req.EndRowID).Errorf("end_row_id must be >= 0"),
			restate.WithErrorCode(http.StatusBadRequest),
		)
	}
	if req.EndRowID > 0 && req.EndRowID <= req.AfterRowID {
		return normalizedHindsightBackfillParams{}, restate.ToTerminalError(
			oops.In(errDomain).With("after_row_id", req.AfterRowID).With("end_row_id", req.EndRowID).Errorf("end_row_id (%d) must be greater than after_row_id (%d)", req.EndRowID, req.AfterRowID),
			restate.WithErrorCode(http.StatusBadRequest),
		)
	}

	emailDays, err := validateBoundedInt("email_days", req.EmailDays, defaultHindsightBackfillEmailDays, minHindsightBackfillEmailDays, maxHindsightBackfillEmailDays)
	if err != nil {
		return normalizedHindsightBackfillParams{}, err
	}
	emailWindowDays, err := validateBoundedInt("email_window_days", req.EmailWindowDays, defaultHindsightBackfillEmailWindowDays, minHindsightBackfillEmailWindowDays, maxHindsightBackfillEmailWindowDays)
	if err != nil {
		return normalizedHindsightBackfillParams{}, err
	}
	maxThreads, err := validateBoundedInt("max_threads_per_batch", req.MaxThreadsPerBatch, defaultHindsightBackfillMaxThreadsPerBatch, minHindsightBackfillMaxThreadsPerBatch, maxHindsightBackfillMaxThreadsPerBatch)
	if err != nil {
		return normalizedHindsightBackfillParams{}, err
	}
	maxTurns, err := validateBoundedInt("max_turns_per_batch", req.MaxTurnsPerBatch, defaultHindsightBackfillMaxTurnsPerBatch, minHindsightBackfillMaxTurnsPerBatch, maxHindsightBackfillMaxTurnsPerBatch)
	if err != nil {
		return normalizedHindsightBackfillParams{}, err
	}
	emailBatchLimit, err := validateBoundedInt("email_batch_limit", req.EmailBatchLimit, defaultHindsightBackfillEmailBatchLimit, minHindsightBackfillEmailBatchLimit, maxHindsightBackfillEmailBatchLimit)
	if err != nil {
		return normalizedHindsightBackfillParams{}, err
	}
	paceSeconds, err := validateBoundedInt("pace_seconds", req.PaceSeconds, defaultHindsightBackfillPaceSeconds, minHindsightBackfillPaceSeconds, maxHindsightBackfillPaceSeconds)
	if err != nil {
		return normalizedHindsightBackfillParams{}, err
	}

	return normalizedHindsightBackfillParams{
		includeDiscord:      includeDiscord,
		includeEmail:        includeEmail,
		includePrimaryEmail: includePrimaryEmail,
		afterRowID:          req.AfterRowID,
		endRowID:            req.EndRowID,
		emailDays:           emailDays,
		emailWindowDays:     emailWindowDays,
		maxThreadsPerBatch:  maxThreads,
		maxTurnsPerBatch:    maxTurns,
		emailBatchLimit:     emailBatchLimit,
		paceSeconds:         paceSeconds,
	}, nil
}

func hindsightBackfillStatusFromState(state HindsightBackfillState, seenCount int) HindsightBackfillStatus {
	return HindsightBackfillStatus{
		HindsightBackfillState: state,
		SeenEmailCount:         seenCount,
	}
}

func scheduleNextHindsightBackfillStep(ctx restate.ObjectContext, objKey, runID string, delay time.Duration) {
	send := restate.ObjectSend(ctx, hindsightBackfillObjectName, objKey, "Step")
	req := StepHindsightBackfillRequest{RunID: runID}
	if delay > 0 {
		send.Send(req, restate.WithDelay(delay))
		return
	}
	send.Send(req)
}

func stopHindsightBackfill(ctx restate.ObjectContext, state HindsightBackfillState, lastError string) error {
	state.Active = false
	state.Phase = ""
	state.LastError = lastError
	restate.Clear(ctx, hindsightBackfillSeenEmailsKey)
	restate.Set(ctx, hindsightBackfillStateKey, state)
	return nil
}

// HindsightBackfill is a Restate Virtual Object keyed by stack that replays historical Discord
// conversation messages (all human participants) and Gmail threads asynchronously to
// HindsightRetainService in paced batches without holding object locks across outbound Hindsight
// HTTP calls or touching extraction_watermarks.
type HindsightBackfill struct {
	worker *Worker
}

// NewHindsightBackfill creates a HindsightBackfill Virtual Object handler.
func NewHindsightBackfill(worker *Worker) *HindsightBackfill {
	return &HindsightBackfill{worker: worker}
}

type hindsightBackfillInitResult struct {
	NowUnix  int64 `json:"now_unix"`
	EndRowID int64 `json:"end_row_id"`
}

func (b *HindsightBackfill) resolveInit(ctx context.Context, stack string, params normalizedHindsightBackfillParams) (hindsightBackfillInitResult, error) {
	res := hindsightBackfillInitResult{
		NowUnix:  time.Now().UTC().Unix(),
		EndRowID: params.endRowID,
	}
	if !params.includeDiscord || params.endRowID > 0 {
		return res, nil
	}
	if b == nil || b.worker == nil || b.worker.store == nil {
		return hindsightBackfillInitResult{}, restate.ToTerminalError(
			oops.In(errDomain).New("store is not configured"),
			restate.WithErrorCode(http.StatusBadRequest),
		)
	}
	dbCtx, cancel := context.WithTimeout(ctx, hindsightDBTimeout)
	defer cancel()
	maxRowID, err := b.worker.store.GetConversationSeedRowID(dbCtx, stack, 0)
	if err != nil {
		return hindsightBackfillInitResult{}, classifyExtractError(oops.In(errDomain).Wrapf(err, "failed to resolve max conversation row_id"))
	}
	res.EndRowID = maxRowID
	return res, nil
}

// Start validates parameters, resolves the Discord upper bound when unset, persists initial
// backfill state, and schedules the first Step invocation.
func (b *HindsightBackfill) Start(ctx restate.ObjectContext, req StartHindsightBackfillRequest) (HindsightBackfillStatus, error) {
	params, err := normalizeStartHindsightBackfillRequest(req)
	if err != nil {
		return HindsightBackfillStatus{}, err
	}

	existing, err := restate.Get[HindsightBackfillState](ctx, hindsightBackfillStateKey)
	if err != nil {
		return HindsightBackfillStatus{}, err
	}
	if existing.Active {
		return HindsightBackfillStatus{}, restate.ToTerminalError(
			oops.In(errDomain).With("run_id", existing.RunID).New("hindsight backfill is already active"),
			restate.WithErrorCode(http.StatusPreconditionFailed),
		)
	}

	objKey := restate.Key(ctx)
	stack := config.NormalizeStack(objKey)

	initRes, err := restate.Run(ctx, func(rc restate.RunContext) (hindsightBackfillInitResult, error) {
		return b.resolveInit(rc, stack, params)
	}, restate.WithName("hindsight-backfill-init"))
	if err != nil {
		return HindsightBackfillStatus{}, err
	}

	phase := hindsightBackfillPhaseEmailSent
	cursorRowID := params.afterRowID
	if params.includeDiscord {
		if initRes.EndRowID <= params.afterRowID {
			if !params.includeEmail {
				return HindsightBackfillStatus{}, restate.ToTerminalError(
					oops.In(errDomain).With("after_row_id", params.afterRowID).With("end_row_id", initRes.EndRowID).Errorf("end_row_id (%d) must be greater than after_row_id (%d)", initRes.EndRowID, params.afterRowID),
					restate.WithErrorCode(http.StatusBadRequest),
				)
			}
			cursorRowID = initRes.EndRowID
		} else {
			phase = hindsightBackfillPhaseDiscord
		}
	}

	runID := restate.UUID(ctx).String()
	state := HindsightBackfillState{
		RunID:               runID,
		Active:              true,
		Phase:               phase,
		IncludeDiscord:      params.includeDiscord,
		IncludeEmail:        params.includeEmail,
		IncludePrimaryEmail: params.includePrimaryEmail,
		AfterRowID:          params.afterRowID,
		EndRowID:            initRes.EndRowID,
		CursorRowID:         cursorRowID,
		EmailWindowDays:     params.emailWindowDays,
		EmailBatchLimit:     params.emailBatchLimit,
		MaxThreadsPerBatch:  params.maxThreadsPerBatch,
		MaxTurnsPerBatch:    params.maxTurnsPerBatch,
		PaceSeconds:         params.paceSeconds,
	}
	if params.includeEmail {
		state.EmailStartUnix = initRes.NowUnix - int64(params.emailDays)*secondsPerDay
		state.EmailEndUnix = initRes.NowUnix
		state.EmailCursorUnix = initRes.NowUnix
	}

	restate.Clear(ctx, hindsightBackfillSeenEmailsKey)
	restate.Set(ctx, hindsightBackfillStateKey, state)
	scheduleNextHindsightBackfillStep(ctx, objKey, state.RunID, 0)
	return hindsightBackfillStatusFromState(state, 0), nil
}

type hindsightBackfillDiscordResult struct {
	Disabled        bool                     `json:"disabled,omitempty"`
	DisabledReason  string                   `json:"disabled_reason,omitempty"`
	Batches         []HindsightRetainRequest `json:"batches,omitempty"`
	NextCursorRowID int64                    `json:"next_cursor_row_id"`
	TurnsCount      int                      `json:"turns_count,omitempty"`
	RawTurnsLoaded  int                      `json:"raw_turns_loaded,omitempty"`
	Truncated       bool                     `json:"truncated,omitempty"`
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

// buildHindsightDiscordBatches selects a contiguous row_id prefix containing at most
// maxThreadsPerBatch distinct threads so skipped threads are never jumped over, then groups by
// thread_id in sorted key order for deterministic Restate ServiceSend emission.
func buildHindsightDiscordBatches(
	hCfg hindsightResolvedConfig,
	stack string,
	msgs []store.ConversationMessage,
	maxThreadsPerBatch int,
) (batches []HindsightRetainRequest, lastRowID int64, turnsCount int, truncated bool) {
	if len(msgs) == 0 {
		return nil, 0, 0, false
	}
	selected := make(map[string][]store.ConversationMessage, maxThreadsPerBatch)
	for _, m := range msgs {
		tid := strings.TrimSpace(m.ThreadID)
		if tid == "" || strings.TrimSpace(m.Content) == "" {
			lastRowID = m.RowID
			continue
		}
		if _, exists := selected[tid]; !exists {
			if len(selected) >= maxThreadsPerBatch {
				truncated = true
				break
			}
		}
		selected[tid] = append(selected[tid], m)
		lastRowID = m.RowID
		turnsCount++
	}
	if len(selected) == 0 {
		return nil, lastRowID, 0, truncated
	}
	threadIDs := make([]string, 0, len(selected))
	for tid := range selected {
		threadIDs = append(threadIDs, tid)
	}
	slices.Sort(threadIDs)

	batches = make([]HindsightRetainRequest, 0, len(threadIDs))
	for _, tid := range threadIDs {
		req := buildHindsightConversationBatch(hCfg, stack, tid, selected[tid])
		if len(req.Items) > 0 {
			batches = append(batches, req)
		}
	}
	return batches, lastRowID, turnsCount, truncated
}

func (b *HindsightBackfill) stepDiscord(ctx restate.ObjectContext, objKey, stack string, state HindsightBackfillState) error {
	if b == nil || b.worker == nil || b.worker.store == nil {
		return stopHindsightBackfill(ctx, state, "hindsight backfill store is not configured")
	}

	res, err := restatekit.RunInSpan(ctx, "coven.hindsight_backfill.load_discord_messages", func(stepCtx context.Context, _ restate.RunContext) (hindsightBackfillDiscordResult, error) {
		hCfg := b.worker.reloadHindsightConfig()
		if !hCfg.Enabled || hCfg.URL == "" || hCfg.BankID == "" {
			return hindsightBackfillDiscordResult{
				Disabled:       true,
				DisabledReason: "hindsight is disabled or missing url or bank_id",
			}, nil
		}
		relCfg := normalizeRelationshipConfig(b.worker.reloadRelationshipConfig())
		dbCtx, cancel := context.WithTimeout(stepCtx, hindsightDBTimeout)
		defer cancel()
		msgs, fetchErr := b.worker.store.GetConversationMessagesInRange(
			dbCtx,
			state.CursorRowID,
			state.EndRowID,
			state.MaxTurnsPerBatch,
			stack,
			relCfg.IncludeBotMessages,
			relCfg.ExcludedChannelIDs,
			relCfg.ExcludedAuthorIDs,
		)
		if fetchErr != nil {
			return hindsightBackfillDiscordResult{}, classifyExtractError(oops.In(errDomain).Wrapf(fetchErr, "failed to load hindsight backfill discord messages"))
		}
		overrides := hindsightAliasOverrides(hCfg)
		dynCfg := loadDynamicHindsightConfig(stepCtx, b.worker.store, hCfg)
		batches, lastRowID, turnsCount, truncated := buildHindsightDiscordBatches(dynCfg, stack, msgs, state.MaxThreadsPerBatch)
		for i := range batches {
			batches[i].Items = enrichHindsightRetainItems(stepCtx, b.worker.store, overrides, batches[i].Items)
		}
		return hindsightBackfillDiscordResult{
			Batches:         batches,
			NextCursorRowID: lastRowID,
			TurnsCount:      turnsCount,
			RawTurnsLoaded:  len(msgs),
			Truncated:       truncated,
		}, nil
	}, restate.WithName("hindsight-backfill-load-discord"))
	if err != nil {
		return err
	}
	if res.Disabled {
		return stopHindsightBackfill(ctx, state, res.DisabledReason)
	}

	for _, retainReq := range res.Batches {
		restate.ServiceSend(ctx, hindsightRetainServiceName, "Retain").Send(
			retainReq,
			restate.WithIdempotencyKey(hindsightRetainSendKey(retainReq.SendKeyBase, 0)),
		)
	}
	state.ThreadsDispatched += len(res.Batches)
	state.TurnsDispatched += res.TurnsCount
	state.BatchesCompleted++
	state.LastError = ""
	if res.NextCursorRowID > state.CursorRowID {
		state.CursorRowID = res.NextCursorRowID
	}

	exhausted := res.RawTurnsLoaded == 0 ||
		(!res.Truncated && res.RawTurnsLoaded < state.MaxTurnsPerBatch) ||
		state.CursorRowID >= state.EndRowID
	if exhausted {
		state.CursorRowID = state.EndRowID
		if !state.IncludeEmail {
			return stopHindsightBackfill(ctx, state, "")
		}
		state.Phase = hindsightBackfillPhaseEmailSent
		state.EmailCursorUnix = state.EmailEndUnix
		state.EmailPageToken = ""
	}

	restate.Set(ctx, hindsightBackfillStateKey, state)
	scheduleNextHindsightBackfillStep(ctx, objKey, state.RunID, time.Duration(state.PaceSeconds)*time.Second)
	return nil
}

type hindsightBackfillEmailSearchResult struct {
	HindsightConfig config.HindsightConfig     `json:"hindsight_config,omitempty"`
	Search          backfillWindowSearchResult `json:"search"`
}

func (b *HindsightBackfill) searchEmailWindow(ctx restate.ObjectContext, state HindsightBackfillState, seen map[string]string) (hindsightBackfillEmailSearchResult, error) {
	gmailPhase := backfillPhaseSent
	if state.Phase == hindsightBackfillPhaseEmailPrimary {
		gmailPhase = backfillPhasePrimary
	}
	return restatekit.RunInSpan(ctx, "coven.hindsight_backfill.search_email", func(stepCtx context.Context, _ restate.RunContext) (hindsightBackfillEmailSearchResult, error) {
		hCfg := b.worker.reloadHindsightConfig()
		if !hCfg.Enabled || hCfg.URL == "" || hCfg.BankID == "" {
			return hindsightBackfillEmailSearchResult{
				Search: backfillWindowSearchResult{
					CursorUnix: state.EmailCursorUnix,
					FatalError: "hindsight is disabled or missing url or bank_id",
				},
			}, nil
		}
		searchRes, searchErr := fetchEmailBackfillWindow(stepCtx, b.worker, emailBackfillWindowQuery{
			Phase:      gmailPhase,
			StartUnix:  state.EmailStartUnix,
			CursorUnix: state.EmailCursorUnix,
			WindowDays: state.EmailWindowDays,
			BatchLimit: state.EmailBatchLimit,
			PageToken:  state.EmailPageToken,
		}, seen)
		if searchErr != nil {
			return hindsightBackfillEmailSearchResult{}, searchErr
		}
		return hindsightBackfillEmailSearchResult{
			HindsightConfig: hCfg,
			Search:          searchRes,
		}, nil
	}, restate.WithName("hindsight-backfill-search-email"))
}

func (b *HindsightBackfill) dispatchEmailBatch(
	ctx restate.ObjectContext,
	state *HindsightBackfillState,
	seen map[string]string,
	protected map[string]struct{},
	emailCfg config.EmailIngestionConfig,
	hCfg config.HindsightConfig,
	batch []EmailCandidate,
) error {
	for _, cand := range batch {
		res, fetchErr := restatekit.RunInSpan(ctx, "coven.hindsight_backfill.fetch_email", func(stepCtx context.Context, _ restate.RunContext) (hindsightEmailFetchResult, error) {
			var st store.Store
			if b.worker != nil {
				st = b.worker.store
			}
			overrides := hindsightAliasOverrides(hCfg)
			dynCfg := loadDynamicHindsightConfig(stepCtx, st, hCfg)
			out, err := fetchHindsightEmailRetainWithErr(stepCtx, b.worker.emailClient, emailCfg, dynCfg, cand)
			if err != nil {
				if isTransientEmailError(err, cand.ThreadID) {
					return hindsightEmailFetchResult{}, err
				}
				slog.WarnContext(stepCtx, "[hindsight-backfill] permanent email thread fetch failure; skipping thread", "thread_id", cand.ThreadID, "error", err)
				return out, nil
			}
			if !out.Skipped && len(out.RetainReq.Items) > 0 {
				out.RetainReq.Items = enrichHindsightRetainItems(stepCtx, st, overrides, out.RetainReq.Items)
			}
			return out, nil
		}, restate.WithName("hindsight-backfill-fetch-email"))
		if fetchErr != nil {
			return fetchErr
		}
		if res.Failed {
			state.EmailThreadsFailed++
			state.LastError = fmt.Sprintf("email thread %s fetch failed: %s", cand.ThreadID, res.Error)
		} else if !res.Skipped && len(res.RetainReq.Items) > 0 {
			restate.ServiceSend(ctx, hindsightRetainServiceName, "Retain").Send(
				res.RetainReq,
				restate.WithIdempotencyKey(hindsightRetainSendKey(res.RetainReq.SendKeyBase, 0)),
			)
			state.EmailThreadsDispatched++
		}
		recordBackfillSeenThread(seen, cand.ThreadID, cand.LatestMessageID, protected)
	}
	return nil
}

func advanceHindsightEmailPhase(ctx restate.ObjectContext, objKey string, state HindsightBackfillState, seen map[string]string, searchRes backfillWindowSearchResult, hasMoreInPage bool) error {
	state.BatchesCompleted++
	if state.EmailThreadsFailed == 0 {
		state.LastError = ""
	}
	if !hasMoreInPage {
		state.EmailPageToken = searchRes.NextPageToken
	}

	windowDrained := !hasMoreInPage && state.EmailPageToken == ""
	if windowDrained && len(searchRes.Candidates) > 0 {
		state.EmailCursorUnix = max(state.EmailStartUnix, state.EmailCursorUnix-int64(state.EmailWindowDays)*secondsPerDay)
	}
	if windowDrained && state.EmailCursorUnix <= state.EmailStartUnix {
		if state.Phase != hindsightBackfillPhaseEmailSent || !state.IncludePrimaryEmail {
			return stopHindsightBackfill(ctx, state, state.LastError)
		}
		state.Phase = hindsightBackfillPhaseEmailPrimary
		state.EmailCursorUnix = state.EmailEndUnix
		state.EmailPageToken = ""
	}

	restate.Set(ctx, hindsightBackfillStateKey, state)
	restate.Set(ctx, hindsightBackfillSeenEmailsKey, seen)
	scheduleNextHindsightBackfillStep(ctx, objKey, state.RunID, time.Duration(state.PaceSeconds)*time.Second)
	return nil
}

func (b *HindsightBackfill) stepEmail(ctx restate.ObjectContext, objKey string, state HindsightBackfillState) error {
	if b == nil || b.worker == nil {
		return stopHindsightBackfill(ctx, state, "hindsight backfill worker is not configured")
	}

	seen, err := restate.Get[map[string]string](ctx, hindsightBackfillSeenEmailsKey)
	if err != nil {
		return err
	}
	if seen == nil {
		seen = make(map[string]string)
	}

	searchOut, searchErr := b.searchEmailWindow(ctx, state, seen)
	if searchErr != nil {
		return searchErr
	}
	if searchOut.Search.FatalError != "" {
		return stopHindsightBackfill(ctx, state, searchOut.Search.FatalError)
	}

	searchRes := searchOut.Search
	state.EmailCursorUnix = searchRes.CursorUnix
	state.EmailPageToken = searchRes.PageToken

	batch := searchRes.Candidates
	hasMoreInPage := len(batch) > state.EmailBatchLimit
	if hasMoreInPage {
		batch = batch[:state.EmailBatchLimit]
	}

	protected := make(map[string]struct{}, len(searchRes.Candidates))
	for _, cand := range searchRes.Candidates {
		protected[cand.ThreadID] = struct{}{}
	}

	if err := b.dispatchEmailBatch(ctx, &state, seen, protected, searchRes.Config, searchOut.HindsightConfig, batch); err != nil {
		return err
	}
	return advanceHindsightEmailPhase(ctx, objKey, state, seen, searchRes, hasMoreInPage)
}

// Step dispatches one paced batch of Discord conversation messages or Gmail threads asynchronously to
// HindsightRetainService and schedules the next Step until all enabled phases complete.
func (b *HindsightBackfill) Step(ctx restate.ObjectContext, req StepHindsightBackfillRequest) error {
	state, err := restate.Get[HindsightBackfillState](ctx, hindsightBackfillStateKey)
	if err != nil {
		return err
	}
	if !state.Active || state.RunID != req.RunID {
		return nil
	}

	objKey := restate.Key(ctx)
	stack := config.NormalizeStack(objKey)
	switch state.Phase {
	case hindsightBackfillPhaseDiscord:
		return b.stepDiscord(ctx, objKey, stack, state)
	case hindsightBackfillPhaseEmailSent, hindsightBackfillPhaseEmailPrimary:
		return b.stepEmail(ctx, objKey, state)
	default:
		return stopHindsightBackfill(ctx, state, "")
	}
}

// Cancel stops an active Hindsight backfill run and clears the seen-emails map.
func (*HindsightBackfill) Cancel(ctx restate.ObjectContext, _ CancelHindsightBackfillRequest) (HindsightBackfillStatus, error) {
	state, err := restate.Get[HindsightBackfillState](ctx, hindsightBackfillStateKey)
	if err != nil {
		return HindsightBackfillStatus{}, err
	}
	state.Active = false
	state.Phase = ""
	restate.Clear(ctx, hindsightBackfillSeenEmailsKey)
	restate.Set(ctx, hindsightBackfillStateKey, state)
	return hindsightBackfillStatusFromState(state, 0), nil
}

// Status returns the current Hindsight backfill state and seen-email count without blocking exclusive handlers.
func (*HindsightBackfill) Status(ctx restate.ObjectSharedContext, _ StatusHindsightBackfillRequest) (HindsightBackfillStatus, error) {
	state, err := restate.Get[HindsightBackfillState](ctx, hindsightBackfillStateKey)
	if err != nil {
		return HindsightBackfillStatus{}, err
	}
	seen, err := restate.Get[map[string]string](ctx, hindsightBackfillSeenEmailsKey)
	if err != nil {
		return HindsightBackfillStatus{}, err
	}
	return hindsightBackfillStatusFromState(state, len(seen)), nil
}
