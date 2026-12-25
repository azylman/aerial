package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	restate "github.com/restatedev/sdk-go"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/restatekit"
	"github.com/azylman/aerial/services/coven/internal/config"
)

const (
	backfillStateKey       = "backfill_state"
	backfillSeenThreadsKey = "backfill_seen_threads"

	backfillPhaseSent    = "sent"
	backfillPhasePrimary = "primary"

	defaultBackfillDays        = 90
	minBackfillDays            = 1
	maxBackfillDays            = 365
	defaultBackfillWindowDays  = 3
	minBackfillWindowDays      = 1
	maxBackfillWindowDays      = 14
	defaultBackfillBatchLimit  = 3
	minBackfillBatchLimit      = 1
	maxBackfillBatchLimit      = 10
	defaultBackfillPaceSeconds = 30
	minBackfillPaceSeconds     = 5
	maxBackfillPaceSeconds     = 3600

	maxBackfillFastForwardWindows = 5
	maxBackfillSeenThreads        = 5000
	secondsPerDay                 = 86400
)

// StartBackfillRequest configures a paced 2-phase historical email backfill run.
type StartBackfillRequest struct {
	Days           int   `json:"days,omitempty"`
	IncludePrimary *bool `json:"include_primary,omitempty"`
	WindowDays     int   `json:"window_days,omitempty"`
	BatchLimit     int   `json:"batch_limit,omitempty"`
	PaceSeconds    int   `json:"pace_seconds,omitempty"`
}

// StepBackfillRequest triggers the next paced batch of an active backfill run.
type StepBackfillRequest struct {
	RunID string `json:"run_id"`
}

// StatusBackfillRequest queries the current backfill status (empty struct; avoids restate.Void).
type StatusBackfillRequest struct{}

// CancelBackfillRequest cancels an active backfill run (empty struct; avoids restate.Void).
type CancelBackfillRequest struct{}

// EmailBackfillState is the durable Restate K/V state stored under backfill_state.
type EmailBackfillState struct {
	RunID            string `json:"run_id,omitempty"`
	Active           bool   `json:"active"`
	Phase            string `json:"phase,omitempty"`
	IncludePrimary   bool   `json:"include_primary"`
	StartUnix        int64  `json:"start_unix,omitempty"`
	EndUnix          int64  `json:"end_unix,omitempty"`
	CursorUnix       int64  `json:"cursor_unix,omitempty"`
	WindowDays       int    `json:"window_days,omitempty"`
	BatchLimit       int    `json:"batch_limit,omitempty"`
	PaceSeconds      int    `json:"pace_seconds,omitempty"`
	PageToken        string `json:"page_token,omitempty"`
	RLAttempt        int    `json:"rl_attempt,omitempty"`
	ThreadsProcessed int    `json:"threads_processed,omitempty"`
	WindowsCompleted int    `json:"windows_completed,omitempty"`
	LastError        string `json:"last_error,omitempty"`
}

// EmailBackfillStatus mirrors EmailBackfillState plus the count of seen threads without
// exposing the raw seen-threads map.
type EmailBackfillStatus struct {
	EmailBackfillState

	SeenThreadCount int `json:"seen_thread_count"`
}

type backfillWindowSearchResult struct {
	Config          config.EmailIngestionConfig `json:"config,omitempty"`
	Candidates      []EmailCandidate            `json:"candidates,omitempty"`
	PageToken       string                      `json:"page_token,omitempty"`
	NextPageToken   string                      `json:"next_page_token,omitempty"`
	CursorUnix      int64                       `json:"cursor_unix"`
	WindowsAdvanced int                         `json:"windows_advanced,omitempty"`
	FatalError      string                      `json:"fatal_error,omitempty"`
}

var (
	backfillURLRe        = regexp.MustCompile(`https?://\S+`)
	backfillEOFRe        = regexp.MustCompile(`\beof\b`)
	backfillHTTPStatusRe = regexp.MustCompile(
		`(?i)(?:^|\b(?:http(?:error)?|status(?:\s+code)?|code|error|upstream|returned|response|failed)\s*[:=]?\s*|tool returned error:\s*)(400|401|403|404|408|410|429|500|502|503|504)\b` +
			`|\b(400|401|403|404|408|410|429|500|502|503|504)\s+(?:bad request|unauthorized|forbidden|not found|request timeout|gone|too many requests|internal server error|bad gateway|service unavailable|gateway timeout)\b`,
	)
)

func isTransientBackfillSearchError(err error) bool {
	return isTransientEmailError(err, "")
}

func isTransientEmailError(err error, threadID string) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	msg := strings.ToLower(err.Error())
	msg = backfillURLRe.ReplaceAllString(msg, " ")
	if id := strings.ToLower(strings.TrimSpace(threadID)); len(id) >= 4 {
		msg = strings.ReplaceAll(msg, id, " ")
	}
	if m := backfillHTTPStatusRe.FindStringSubmatch(msg); len(m) > 0 {
		code := m[1]
		if code == "" {
			code = m[2]
		}
		switch code {
		case "408", "429", "500", "502", "503", "504":
			return true
		case "403":
			return hasTransientRateLimitMarker(msg)
		case "400", "401", "404", "410":
			return false
		}
	}
	if hasTransientRateLimitMarker(msg) {
		return true
	}
	for _, marker := range []string{
		"too many requests",
		"backenderror",
		"backend error",
		"service unavailable",
		"gateway timeout",
		"bad gateway",
		"internal server error",
		"internalerror",
		"internal error",
		"connection refused",
		"connection reset",
		"i/o timeout",
		"timeout",
		"temporary",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return backfillEOFRe.MatchString(msg)
}

func hasTransientRateLimitMarker(msg string) bool {
	for _, marker := range []string{
		"rate limit",
		"rate_limit",
		"rate-limit",
		"ratelimit",
		"quota exceeded",
		"quotaexceeded",
	} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

// CovenEmailBackfill is a Restate Virtual Object executing a paced, resumable 2-phase
// historical email backfill (sent first to seed entities, then filtered Primary inbox).
type CovenEmailBackfill struct {
	worker *Worker
}

// NewCovenEmailBackfill creates a CovenEmailBackfill Virtual Object handler.
func NewCovenEmailBackfill(worker *Worker) *CovenEmailBackfill {
	return &CovenEmailBackfill{worker: worker}
}

type normalizedBackfillParams struct {
	days           int
	includePrimary bool
	windowDays     int
	batchLimit     int
	paceSeconds    int
}

func normalizeStartBackfillRequest(req StartBackfillRequest) (normalizedBackfillParams, error) {
	days := req.Days
	if days == 0 {
		days = defaultBackfillDays
	}
	if days < minBackfillDays || days > maxBackfillDays {
		return normalizedBackfillParams{}, restate.ToTerminalError(
			oops.In(errDomain).With("days", days).Errorf("days must be between %d and %d", minBackfillDays, maxBackfillDays),
			restate.WithErrorCode(http.StatusBadRequest),
		)
	}

	includePrimary := true
	if req.IncludePrimary != nil {
		includePrimary = *req.IncludePrimary
	}

	windowDays := req.WindowDays
	if windowDays == 0 {
		windowDays = defaultBackfillWindowDays
	}
	if windowDays < minBackfillWindowDays || windowDays > maxBackfillWindowDays {
		return normalizedBackfillParams{}, restate.ToTerminalError(
			oops.In(errDomain).With("window_days", windowDays).Errorf("window_days must be between %d and %d", minBackfillWindowDays, maxBackfillWindowDays),
			restate.WithErrorCode(http.StatusBadRequest),
		)
	}

	batchLimit := req.BatchLimit
	if batchLimit == 0 {
		batchLimit = defaultBackfillBatchLimit
	}
	if batchLimit < minBackfillBatchLimit || batchLimit > maxBackfillBatchLimit {
		return normalizedBackfillParams{}, restate.ToTerminalError(
			oops.In(errDomain).With("batch_limit", batchLimit).Errorf("batch_limit must be between %d and %d", minBackfillBatchLimit, maxBackfillBatchLimit),
			restate.WithErrorCode(http.StatusBadRequest),
		)
	}

	paceSeconds := req.PaceSeconds
	if paceSeconds == 0 {
		paceSeconds = defaultBackfillPaceSeconds
	}
	if paceSeconds < minBackfillPaceSeconds || paceSeconds > maxBackfillPaceSeconds {
		return normalizedBackfillParams{}, restate.ToTerminalError(
			oops.In(errDomain).With("pace_seconds", paceSeconds).Errorf("pace_seconds must be between %d and %d", minBackfillPaceSeconds, maxBackfillPaceSeconds),
			restate.WithErrorCode(http.StatusBadRequest),
		)
	}

	return normalizedBackfillParams{
		days:           days,
		includePrimary: includePrimary,
		windowDays:     windowDays,
		batchLimit:     batchLimit,
		paceSeconds:    paceSeconds,
	}, nil
}

func backfillStatusFromState(state EmailBackfillState, seenCount int) EmailBackfillStatus {
	return EmailBackfillStatus{
		EmailBackfillState: state,
		SeenThreadCount:    seenCount,
	}
}

func buildBackfillGmailQuery(phase string, winStartUnix, winEndUnix int64, excludedSentDomains []string) string {
	if phase == backfillPhasePrimary {
		return fmt.Sprintf(
			"in:inbox category:primary after:%d before:%d -category:promotions -category:social -category:updates -category:forums -in:spam -in:trash -in:drafts",
			winStartUnix, winEndUnix,
		)
	}
	return AppendExcludedSentDomainsQuery(fmt.Sprintf("in:sent after:%d before:%d -in:drafts", winStartUnix, winEndUnix), excludedSentDomains)
}

// Start validates parameters, initializes durable backfill state, clears seen threads, and
// schedules the first Step invocation.
func (*CovenEmailBackfill) Start(ctx restate.ObjectContext, req StartBackfillRequest) (EmailBackfillStatus, error) {
	params, err := normalizeStartBackfillRequest(req)
	if err != nil {
		return EmailBackfillStatus{}, err
	}

	existing, err := restate.Get[EmailBackfillState](ctx, backfillStateKey)
	if err != nil {
		return EmailBackfillStatus{}, err
	}
	if existing.Active {
		return EmailBackfillStatus{}, restate.ToTerminalError(
			oops.In(errDomain).With("run_id", existing.RunID).New("email backfill is already active"),
			restate.WithErrorCode(http.StatusPreconditionFailed),
		)
	}

	nowUnix, err := restate.Run(ctx, func(_ restate.RunContext) (int64, error) {
		return time.Now().UTC().Unix(), nil
	}, restate.WithName("backfill-init"))
	if err != nil {
		return EmailBackfillStatus{}, err
	}

	runID := restate.UUID(ctx).String()
	state := EmailBackfillState{
		RunID:          runID,
		Active:         true,
		Phase:          backfillPhaseSent,
		IncludePrimary: params.includePrimary,
		StartUnix:      nowUnix - int64(params.days)*secondsPerDay,
		EndUnix:        nowUnix,
		CursorUnix:     nowUnix,
		WindowDays:     params.windowDays,
		BatchLimit:     params.batchLimit,
		PaceSeconds:    params.paceSeconds,
	}

	restate.Clear(ctx, backfillSeenThreadsKey)
	restate.Set(ctx, backfillStateKey, state)
	restate.ObjectSend(ctx, "CovenEmailBackfill", restate.Key(ctx), "Step").Send(StepBackfillRequest{RunID: state.RunID})

	return backfillStatusFromState(state, 0), nil
}

// Step processes up to BatchLimit unseen threads in the current window, fast-forwarding up to
// 5 consecutive empty/all-seen windows, and schedules the next paced Step until completion.
func (b *CovenEmailBackfill) Step(ctx restate.ObjectContext, req StepBackfillRequest) error {
	state, err := restate.Get[EmailBackfillState](ctx, backfillStateKey)
	if err != nil {
		return err
	}
	if !state.Active || state.RunID != req.RunID {
		return nil
	}

	seen, err := restate.Get[map[string]string](ctx, backfillSeenThreadsKey)
	if err != nil {
		return err
	}
	if seen == nil {
		seen = make(map[string]string)
	}

	searchRes, err := restatekit.RunInSpan(ctx, "coven.backfill.search_window", func(stepCtx context.Context, _ restate.RunContext) (backfillWindowSearchResult, error) {
		return b.searchBackfillWindow(stepCtx, state, seen)
	}, restate.WithName("backfill-search-window"))
	if err != nil {
		return err
	}

	if searchRes.FatalError != "" {
		state.Active = false
		state.LastError = searchRes.FatalError
		restate.Clear(ctx, backfillSeenThreadsKey)
		restate.Set(ctx, backfillStateKey, state)
		return nil
	}

	state.CursorUnix = searchRes.CursorUnix
	state.WindowsCompleted += searchRes.WindowsAdvanced
	state.PageToken = searchRes.PageToken

	batch := searchRes.Candidates
	hasMoreInPage := false
	if len(batch) > state.BatchLimit {
		batch = batch[:state.BatchLimit]
		hasMoreInPage = true
	}

	protected := make(map[string]struct{}, len(searchRes.Candidates))
	for _, cand := range searchRes.Candidates {
		protected[cand.ThreadID] = struct{}{}
	}

	stack := restate.Key(ctx)
	rateLimited, batchErr := b.processBackfillBatch(ctx, stack, &state, seen, protected, searchRes.Config, batch)
	if batchErr != nil {
		return batchErr
	}
	if rateLimited {
		return nil
	}

	if !hasMoreInPage {
		state.PageToken = searchRes.NextPageToken
	}

	windowDrained := !hasMoreInPage && state.PageToken == ""
	if windowDrained && len(searchRes.Candidates) > 0 {
		state.CursorUnix = max(state.StartUnix, state.CursorUnix-int64(state.WindowDays)*secondsPerDay)
		state.WindowsCompleted++
	}

	if windowDrained && state.CursorUnix <= state.StartUnix {
		if state.Phase != backfillPhaseSent || !state.IncludePrimary {
			state.Active = false
			restate.Clear(ctx, backfillSeenThreadsKey)
			restate.Set(ctx, backfillStateKey, state)
			return nil
		}
		state.Phase = backfillPhasePrimary
		state.CursorUnix = state.EndUnix
		state.PageToken = ""
	}

	restate.Set(ctx, backfillStateKey, state)
	restate.Set(ctx, backfillSeenThreadsKey, seen)
	restate.ObjectSend(ctx, "CovenEmailBackfill", stack, "Step").Send(
		StepBackfillRequest{RunID: state.RunID},
		restate.WithDelay(time.Duration(state.PaceSeconds)*time.Second),
	)
	return nil
}

func (b *CovenEmailBackfill) processBackfillBatch(
	ctx restate.ObjectContext,
	stack string,
	state *EmailBackfillState,
	seen map[string]string,
	protected map[string]struct{},
	cfg config.EmailIngestionConfig,
	batch []EmailCandidate,
) (bool, error) {
	dreamer := NewCovenDreamer(b.worker)
	for _, cand := range batch {
		extractRes, extractErr := restatekit.RunInSpan(ctx, "coven.backfill.fetch_and_extract_email", func(stepCtx context.Context, _ restate.RunContext) (emailExtractResult, error) {
			return fetchAndExtractEmailThread(stepCtx, b.worker.emailClient, b.worker.store, b.worker.llmClient, cfg, stack, state.RLAttempt, cand)
		}, restate.WithName("fetch-and-extract-email"))
		if extractErr != nil {
			return false, extractErr
		}
		if extractRes.RateLimited {
			state.RLAttempt++
			restate.Set(ctx, backfillStateKey, *state)
			restate.Set(ctx, backfillSeenThreadsKey, seen)
			restate.ObjectSend(ctx, "CovenEmailBackfill", stack, "Step").Send(
				StepBackfillRequest{RunID: state.RunID},
				restate.WithDelay(b.worker.rateLimitDelay),
			)
			return true, nil
		}
		if extractRes.Failed {
			recordBackfillSeenThread(seen, cand.ThreadID, cand.LatestMessageID, protected)
			continue
		}
		if !extractRes.Skipped {
			// EmailBackfillState carries no version field; manual backfills are drained before
			// deploying so legacy fact plan/write steps are never replayed here.
			sourceThreadID := "email:" + cand.ThreadID
			dreamer.upsertEmailEntities(ctx, stack, cand, sourceThreadID, extractRes.EntityUpdates, extractRes.Matched)
		}
		recordBackfillSeenThread(seen, cand.ThreadID, cand.LatestMessageID, protected)
		state.ThreadsProcessed++
	}
	return false, nil
}

func recordBackfillSeenThread(seen map[string]string, threadID, msgID string, protected map[string]struct{}) {
	if _, exists := seen[threadID]; !exists && len(seen) >= maxBackfillSeenThreads {
		var evictKey string
		for k := range seen {
			if _, isProtected := protected[k]; isProtected {
				continue
			}
			if evictKey == "" || k < evictKey {
				evictKey = k
			}
		}
		if evictKey != "" {
			delete(seen, evictKey)
		}
	}
	seen[threadID] = msgID
}

type emailBackfillWindowQuery struct {
	Phase      string
	StartUnix  int64
	CursorUnix int64
	WindowDays int
	BatchLimit int
	PageToken  string
}

func fetchEmailBackfillWindow(
	ctx context.Context,
	worker *Worker,
	q emailBackfillWindowQuery,
	seen map[string]string,
) (backfillWindowSearchResult, error) {
	if worker == nil || worker.emailClient == nil {
		return backfillWindowSearchResult{
			CursorUnix: q.CursorUnix,
			FatalError: "email client is not configured",
		}, nil
	}
	cfg := worker.reloadEmailConfig()
	if !cfg.Enabled || cfg.UserEmail == "" {
		return backfillWindowSearchResult{
			CursorUnix: q.CursorUnix,
			FatalError: "email ingestion is disabled or missing user_email",
		}, nil
	}

	cursorUnix := q.CursorUnix
	pageToken := q.PageToken
	windowsAdvanced := 0
	pageSize := max(q.BatchLimit*2, 25)

	for range maxBackfillFastForwardWindows {
		if cursorUnix <= q.StartUnix {
			break
		}
		winEnd := cursorUnix
		winStart := max(q.StartUnix, cursorUnix-int64(q.WindowDays)*secondsPerDay)
		query := buildBackfillGmailQuery(q.Phase, winStart, winEnd, cfg.ExcludedSentDomains)

		headers, nextToken, err := worker.emailClient.SearchMessages(ctx, cfg.UserEmail, query, pageSize, pageToken)
		if err != nil {
			if isTransientBackfillSearchError(err) {
				return backfillWindowSearchResult{}, err
			}
			return backfillWindowSearchResult{
				CursorUnix:      cursorUnix,
				WindowsAdvanced: windowsAdvanced,
				FatalError:      err.Error(),
			}, nil
		}

		var candidates []EmailCandidate
		if q.Phase == backfillPhasePrimary {
			candidates = DeduplicateAndRankEmailThreads(nil, headers, seen, len(headers)+1)
		} else {
			candidates = DeduplicateAndRankEmailThreads(headers, nil, seen, len(headers)+1)
		}

		if len(candidates) > 0 {
			return backfillWindowSearchResult{
				Config:          cfg,
				Candidates:      candidates,
				PageToken:       pageToken,
				NextPageToken:   nextToken,
				CursorUnix:      cursorUnix,
				WindowsAdvanced: windowsAdvanced,
			}, nil
		}

		if nextToken != "" {
			return backfillWindowSearchResult{
				Config:          cfg,
				PageToken:       pageToken,
				NextPageToken:   nextToken,
				CursorUnix:      cursorUnix,
				WindowsAdvanced: windowsAdvanced,
			}, nil
		}

		cursorUnix = winStart
		pageToken = ""
		windowsAdvanced++
	}

	return backfillWindowSearchResult{
		Config:          cfg,
		PageToken:       pageToken,
		CursorUnix:      cursorUnix,
		WindowsAdvanced: windowsAdvanced,
	}, nil
}

func (b *CovenEmailBackfill) searchBackfillWindow(ctx context.Context, state EmailBackfillState, seen map[string]string) (backfillWindowSearchResult, error) {
	if b == nil {
		return backfillWindowSearchResult{
			CursorUnix: state.CursorUnix,
			FatalError: "email client is not configured",
		}, nil
	}
	return fetchEmailBackfillWindow(ctx, b.worker, emailBackfillWindowQuery{
		Phase:      state.Phase,
		StartUnix:  state.StartUnix,
		CursorUnix: state.CursorUnix,
		WindowDays: state.WindowDays,
		BatchLimit: state.BatchLimit,
		PageToken:  state.PageToken,
	}, seen)
}

// Cancel stops an active backfill run and clears the seen-threads map.
func (*CovenEmailBackfill) Cancel(ctx restate.ObjectContext, _ CancelBackfillRequest) (EmailBackfillStatus, error) {
	state, err := restate.Get[EmailBackfillState](ctx, backfillStateKey)
	if err != nil {
		return EmailBackfillStatus{}, err
	}
	state.Active = false
	restate.Clear(ctx, backfillSeenThreadsKey)
	restate.Set(ctx, backfillStateKey, state)
	return backfillStatusFromState(state, 0), nil
}

// Status returns the current backfill state and seen-thread count without blocking exclusive handlers.
func (*CovenEmailBackfill) Status(ctx restate.ObjectSharedContext, _ StatusBackfillRequest) (EmailBackfillStatus, error) {
	state, err := restate.Get[EmailBackfillState](ctx, backfillStateKey)
	if err != nil {
		return EmailBackfillStatus{}, err
	}
	seen, err := restate.Get[map[string]string](ctx, backfillSeenThreadsKey)
	if err != nil {
		return EmailBackfillStatus{}, err
	}
	return backfillStatusFromState(state, len(seen)), nil
}
