package queue

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/azylman/aerial/pkg/cardwire"
	"github.com/azylman/aerial/pkg/progresscard"
	"github.com/azylman/aerial/services/eri/pkg/delivery"
	"github.com/azylman/aerial/services/eri/pkg/runner"
)

// ChecklistStatus represents the execution state of a single checklist item.
type ChecklistStatus string

const (
	ChecklistStatusPending    ChecklistStatus = "pending"
	ChecklistStatusInProgress ChecklistStatus = "in_progress"
	ChecklistStatusCompleted  ChecklistStatus = "completed"
)

// ChecklistOutcome represents the terminal outcome of a turn for checklist finalization.
type ChecklistOutcome string

const (
	ChecklistOutcomeCompleted ChecklistOutcome = "completed"
	ChecklistOutcomeError     ChecklistOutcome = "error"
)

// Checklist rendering and validation limits.
const (
	MinChecklistSteps             = 2
	MaxChecklistItems             = 12
	MaxChecklistStepRunes         = 120
	MaxChecklistTitleRunes        = 80
	MaxChecklistDescriptionRunes  = progresscard.MaxTextRunes
	MaxChecklistStatusLineRunes   = 300
	ChecklistContainerComponentID = 900101
	checklistCardSyncTimeout      = 10 * time.Second
	checklistCardSource           = "checklist"
)

// ChecklistItem represents a single ordered step in a turn's progress checklist.
type ChecklistItem struct {
	Subject     string          `json:"subject"`
	Status      ChecklistStatus `json:"status"`
	StartedAt   time.Time       `json:"started_at,omitempty"`
	CompletedAt time.Time       `json:"completed_at,omitempty"`
}

// ChecklistSnapshot captures the serializable state of an active checklist across attempt retries or resumes.
type ChecklistSnapshot struct {
	CardKey   string          `json:"card_key,omitempty"`
	ChannelID string          `json:"channel_id,omitempty"`
	Title     string          `json:"title,omitempty"`
	Items     []ChecklistItem `json:"items,omitempty"`
	MessageID string          `json:"message_id,omitempty"`
	StartedAt time.Time       `json:"started_at,omitempty"`
}

// ChecklistInput describes a mutation to the turn's progress checklist.
type ChecklistInput = runner.ChecklistInput

// ChecklistSyncSnapshot captures the Discord checklist state emitted to WithChecklistOnSync
// after a card API sync or non-handed-off finalization.
type ChecklistSyncSnapshot struct {
	CardKey   string
	ChannelID string
	Title     string
	MessageID string
	Items     []string
	Steps     []progresscard.Step
	StartedAt time.Time
	Finished  bool
}

// ChecklistUpdater manages a live per-turn Discord checklist via eri's normalized card API.
type ChecklistUpdater struct {
	mu         sync.Mutex
	channelID  string
	cardKey    string
	agent      string
	client     CardClient
	onActivate func()

	title              string
	items              []ChecklistItem
	statusLine         string
	fallbackStatusLine string
	toolLatchDuration  time.Duration
	toolLatchUntil     time.Time
	active             bool
	stopped            bool
	finalized          bool
	handedOff          bool
	outcome            ChecklistOutcome
	messageID          string
	startedAt          time.Time
	completedAt        time.Time

	activateOnce sync.Once

	patchNotify    chan struct{}
	patchCancel    context.CancelFunc
	patchStartOnce sync.Once
	patchStopOnce  sync.Once
	patchWg        sync.WaitGroup

	onSync func(ChecklistSyncSnapshot)
}

// ChecklistUpdaterOption configures a ChecklistUpdater instance.
type ChecklistUpdaterOption func(*ChecklistUpdater)

// WithChecklistCardClient configures the normalized card API client.
func WithChecklistCardClient(client CardClient) ChecklistUpdaterOption {
	return func(u *ChecklistUpdater) {
		if client != nil {
			u.client = client
		}
	}
}

// WithChecklistCardKey configures the canonical card_key (e.g. "turn:<turnID>").
func WithChecklistCardKey(cardKey string) ChecklistUpdaterOption {
	return func(u *ChecklistUpdater) {
		if trimmed := strings.TrimSpace(cardKey); trimmed != "" {
			u.cardKey = trimmed
		}
	}
}

// WithChecklistAgent configures the agent name recorded on the normalized card.
func WithChecklistAgent(agent string) ChecklistUpdaterOption {
	return func(u *ChecklistUpdater) {
		if trimmed := strings.TrimSpace(agent); trimmed != "" {
			u.agent = trimmed
		}
	}
}

// WithChecklistOnSync registers a callback invoked after a card API upsert
// or on non-handed-off finalization.
func WithChecklistOnSync(fn func(ChecklistSyncSnapshot)) ChecklistUpdaterOption {
	return func(u *ChecklistUpdater) {
		if fn != nil {
			u.onSync = fn
		}
	}
}

// WithChecklistSnapshot restores an active checklist's items and card identity from a prior attempt.
func WithChecklistSnapshot(snap *ChecklistSnapshot) ChecklistUpdaterOption {
	return func(u *ChecklistUpdater) {
		if snap == nil || len(snap.Items) == 0 {
			return
		}
		if trimmed := strings.TrimSpace(snap.CardKey); trimmed != "" && u.cardKey == "" {
			u.cardKey = trimmed
		}
		u.title = snap.Title
		u.items = slices.Clone(snap.Items)
		u.messageID = snap.MessageID
		u.startedAt = snap.StartedAt
		u.active = true
	}
}

// WithChecklistToolLatchDuration configures how long a completed tool label stays visible
// before transitioning to the thinking indicator.
func WithChecklistToolLatchDuration(d time.Duration) ChecklistUpdaterOption {
	return func(u *ChecklistUpdater) {
		u.toolLatchDuration = d
	}
}

// NewChecklistUpdater constructs a per-turn checklist updater backed by eri's normalized card API.
func NewChecklistUpdater(channelID string, onActivate func(), opts ...ChecklistUpdaterOption) *ChecklistUpdater {
	u := &ChecklistUpdater{
		channelID:         strings.TrimSpace(channelID),
		onActivate:        onActivate,
		toolLatchDuration: DefaultStatusToolLatchDuration,
		patchNotify:       make(chan struct{}, 1),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(u)
		}
	}
	if u.cardKey == "" && u.channelID != "" {
		u.cardKey = "turn:" + u.channelID
	}
	if u.active {
		if u.startedAt.IsZero() {
			u.startedAt = time.Now()
		}
		u.activateOnce.Do(func() {
			if u.onActivate != nil {
				u.onActivate()
			}
		})
	}
	return u
}

func trimNonEmptyStrings(items []string) []string {
	out := make([]string, 0, len(items))
	for _, raw := range items {
		if trimmed := strings.TrimSpace(raw); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func capChecklistRunes(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}

func sanitizeChecklistLine(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	redacted := strings.Join(strings.Fields(delivery.RedactOutbound(raw)), " ")
	return truncateWordRunes(redacted, MaxChecklistStatusLineRunes)
}

func formatChecklistReply(ignoredAdd int, ignoredPositions []string) string {
	var notes []string
	if ignoredAdd > 0 {
		notes = append(notes, fmt.Sprintf("ignored %d excess add item(s) (max %d)", ignoredAdd, MaxChecklistItems))
	}
	if len(ignoredPositions) > 0 {
		notes = append(notes, "ignored positions: "+strings.Join(ignoredPositions, ", "))
	}
	if len(notes) == 0 {
		return "ok"
	}
	return "ok; " + strings.Join(notes, "; ")
}

func validateChecklistInput(input ChecklistInput) (cleanedSteps, cleanedAdd []string, rejectMsg string) {
	hasTitle := strings.TrimSpace(input.Title) != ""
	hasStepsField := len(input.Steps) > 0
	hasAddField := len(input.Add) > 0
	hasStart := input.Start != 0
	hasDone := len(input.Done) > 0

	if !hasTitle && !hasStepsField && !hasAddField && !hasStart && !hasDone {
		return nil, nil, "rejected: at least one of title, steps, add, start, or done is required"
	}

	cleanedSteps = trimNonEmptyStrings(input.Steps)
	if hasStepsField {
		if len(cleanedSteps) == 0 {
			return nil, nil, "rejected: steps cannot be all empty"
		}
		if len(cleanedSteps) < MinChecklistSteps || len(cleanedSteps) > MaxChecklistItems {
			return nil, nil, fmt.Sprintf("rejected: steps must contain between %d and %d items (got %d)", MinChecklistSteps, MaxChecklistItems, len(cleanedSteps))
		}
	}
	if len(cleanedSteps) > 0 && !hasTitle {
		return nil, nil, "rejected: title is required when starting a checklist"
	}

	cleanedAdd = trimNonEmptyStrings(input.Add)
	if hasAddField && len(cleanedAdd) == 0 {
		return nil, nil, "rejected: add items cannot be all empty"
	}
	return cleanedSteps, cleanedAdd, ""
}

func markChecklistItemStarted(item *ChecklistItem, now time.Time) {
	if item.Status == ChecklistStatusCompleted {
		item.CompletedAt = time.Time{}
		item.StartedAt = now
	} else if item.StartedAt.IsZero() {
		item.StartedAt = now
	}
	item.Status = ChecklistStatusInProgress
}

func markChecklistItemDone(item *ChecklistItem, now time.Time) {
	if item.Status != ChecklistStatusCompleted || item.CompletedAt.IsZero() {
		item.CompletedAt = now
	}
	item.Status = ChecklistStatusCompleted
}

func (u *ChecklistUpdater) applyMutationsLocked(input ChecklistInput, cleanedSteps, cleanedAdd []string) (int, []string) {
	if trimmedTitle := strings.Join(strings.Fields(input.Title), " "); trimmedTitle != "" {
		u.title = trimmedTitle
	}
	if len(cleanedSteps) > 0 {
		u.items = make([]ChecklistItem, 0, len(cleanedSteps))
		for _, s := range cleanedSteps {
			u.items = append(u.items, ChecklistItem{Subject: s, Status: ChecklistStatusPending})
		}
	}

	ignoredAdd := 0
	for _, s := range cleanedAdd {
		if len(u.items) < MaxChecklistItems {
			u.items = append(u.items, ChecklistItem{Subject: s, Status: ChecklistStatusPending})
		} else {
			ignoredAdd++
		}
	}

	now := time.Now()
	var ignoredPositions []string
	if input.Start != 0 {
		if input.Start >= 1 && input.Start <= len(u.items) {
			markChecklistItemStarted(&u.items[input.Start-1], now)
		} else {
			ignoredPositions = append(ignoredPositions, fmt.Sprintf("start %d", input.Start))
		}
	}
	for _, pos := range input.Done {
		if pos >= 1 && pos <= len(u.items) {
			markChecklistItemDone(&u.items[pos-1], now)
		} else {
			ignoredPositions = append(ignoredPositions, fmt.Sprintf("done %d", pos))
		}
	}

	if allChecklistItemsCompleted(u.items) {
		u.statusLine = ""
		u.fallbackStatusLine = ""
		u.toolLatchUntil = time.Time{}
	}
	if u.startedAt.IsZero() {
		u.startedAt = now
	}
	u.active = true
	return ignoredAdd, ignoredPositions
}

func allChecklistItemsCompleted(items []ChecklistItem) bool {
	if len(items) == 0 {
		return false
	}
	for _, item := range items {
		if item.Status != ChecklistStatusCompleted {
			return false
		}
	}
	return true
}

func checklistRowStage(status ChecklistStatus, finalized bool, outcome ChecklistOutcome) progresscard.Stage {
	switch status {
	case ChecklistStatusCompleted:
		return progresscard.StageDone
	case ChecklistStatusInProgress:
		if finalized {
			if outcome == ChecklistOutcomeError {
				return progresscard.StageFailed
			}
			return progresscard.StagePending
		}
		return progresscard.StageInProgress
	default:
		return progresscard.StagePending
	}
}

func checklistWireStage(status ChecklistStatus, finalized bool, outcome ChecklistOutcome) string {
	switch status {
	case ChecklistStatusCompleted:
		return cardwire.CardStageDone
	case ChecklistStatusInProgress:
		if finalized {
			if outcome == ChecklistOutcomeError {
				return cardwire.CardStageFailed
			}
			return cardwire.CardStagePending
		}
		return cardwire.CardStageInProgress
	default:
		return cardwire.CardStagePending
	}
}

func checklistItemsToProgressSteps(items []ChecklistItem, finalized bool, outcome ChecklistOutcome, finalizedAt time.Time) []progresscard.Step {
	if len(items) == 0 {
		return nil
	}
	steps := make([]progresscard.Step, 0, len(items))
	for _, item := range items {
		stage := checklistRowStage(item.Status, finalized, outcome)
		completedAt := item.CompletedAt
		if stage == progresscard.StageFailed && completedAt.IsZero() {
			completedAt = finalizedAt
		}
		steps = append(steps, progresscard.Step{
			Stage:       stage,
			Label:       capChecklistRunes(delivery.RedactOutbound(item.Subject), MaxChecklistStepRunes),
			StartedAt:   item.StartedAt,
			CompletedAt: completedAt,
		})
	}
	return steps
}

func activeChecklistStepIndex(items []ChecklistItem) int {
	targetIdx := -1
	for i, item := range items {
		if item.Status == ChecklistStatusInProgress {
			return i
		}
		if targetIdx == -1 && item.Status == ChecklistStatusPending {
			targetIdx = i
		}
	}
	return targetIdx
}

func checklistItemsToWireSteps(items []ChecklistItem, finalized bool, outcome ChecklistOutcome, finalizedAt time.Time, activeIdx int, proseLine, toolLine string) []cardwire.UpsertCardStep {
	steps := make([]cardwire.UpsertCardStep, 0, len(items))
	for i, item := range items {
		stage := checklistWireStage(item.Status, finalized, outcome)
		var startedAt, itemCompletedAt *time.Time
		if !item.StartedAt.IsZero() {
			t := item.StartedAt
			startedAt = &t
		}
		if !item.CompletedAt.IsZero() {
			t := item.CompletedAt
			itemCompletedAt = &t
		} else if stage == cardwire.CardStageFailed && !finalizedAt.IsZero() {
			t := finalizedAt
			itemCompletedAt = &t
		}
		step := cardwire.UpsertCardStep{
			StepKey:     fmt.Sprintf("prep:%d", i),
			Position:    i,
			Stage:       stage,
			Label:       capChecklistRunes(delivery.RedactOutbound(item.Subject), MaxChecklistStepRunes),
			StartedAt:   startedAt,
			CompletedAt: itemCompletedAt,
		}
		if i == activeIdx && (proseLine != "" || toolLine != "") {
			step.ProseLine = proseLine
			step.ToolLine = toolLine
		} else {
			step.ClearLines = true
		}
		steps = append(steps, step)
	}
	return steps
}

func (u *ChecklistUpdater) buildUpsertCardRequestLocked(replaceSteps bool) cardwire.UpsertCardRequest {
	doneCount := 0
	for _, item := range u.items {
		if item.Status == ChecklistStatusCompleted {
			doneCount++
		}
	}
	allCompleted := len(u.items) > 0 && doneCount == len(u.items)

	var proseLine, toolLine string
	if !u.finalized && !allCompleted {
		proseLine = sanitizeChecklistLine(u.statusLine)
		toolLine = sanitizeChecklistLine(u.fallbackStatusLine)
	}
	activeIdx := activeChecklistStepIndex(u.items)

	now := time.Now()
	var finalizedAt time.Time
	var completedAt *time.Time
	if u.finalized {
		finalizedAt = u.completedAt
		if finalizedAt.IsZero() {
			finalizedAt = now
		}
		completedAt = &finalizedAt
	}

	steps := checklistItemsToWireSteps(u.items, u.finalized, u.outcome, finalizedAt, activeIdx, proseLine, toolLine)

	customTitle := capChecklistRunes(strings.Join(strings.Fields(delivery.RedactOutbound(u.title)), " "), MaxChecklistTitleRunes)
	title := "Working..."
	color := progresscard.ColorActive
	if u.finalized {
		switch {
		case allCompleted:
			title = "Done"
			color = progresscard.ColorDone
		case u.outcome == ChecklistOutcomeError:
			title = "Interrupted"
			color = progresscard.ColorError
		default:
			title = "Finished"
			color = progresscard.ColorWarning
		}
	}
	if customTitle != "" {
		title = customTitle
	}

	started := u.startedAt
	if started.IsZero() {
		started = now
	}

	return cardwire.UpsertCardRequest{
		Agent:           u.agent,
		ChannelID:       u.channelID,
		Header:          "## " + title,
		AccentColor:     color,
		StartedAt:       &started,
		CompletedAt:     completedAt,
		LegacyMessageID: u.messageID,
		Steps:           steps,
		ReplaceSteps:    replaceSteps,
		Source:          checklistCardSource,
	}
}

func (u *ChecklistUpdater) syncCardUpsert(req cardwire.UpsertCardRequest, finished bool) error {
	u.mu.Lock()
	client := u.client
	cardKey := u.cardKey
	u.mu.Unlock()

	if client != nil && cardKey != "" && req.ChannelID != "" {
		ctx, cancel := context.WithTimeout(context.Background(), checklistCardSyncTimeout)
		defer cancel()
		resp, err := client.UpsertCard(ctx, cardKey, req)
		if err != nil {
			slog.Warn("[Checklist] Card API upsert failed", "card_key", cardKey, "channel_id", req.ChannelID, "error", err)
			return err
		}
		if strings.TrimSpace(resp.MessageID) != "" {
			u.mu.Lock()
			u.messageID = strings.TrimSpace(resp.MessageID)
			u.mu.Unlock()
		}
	}

	u.mu.Lock()
	u.fireSyncLocked(finished)
	u.mu.Unlock()
	return nil
}

func (u *ChecklistUpdater) triggerPatchLoopLocked() {
	if u.stopped || u.handedOff || !u.active || u.finalized || u.client == nil || u.cardKey == "" {
		return
	}
	u.patchStartOnce.Do(func() {
		ctx, cancel := context.WithCancel(context.Background())
		u.patchCancel = cancel
		u.patchWg.Go(func() { u.runPatchLoop(ctx) })
	})
	select {
	case u.patchNotify <- struct{}{}:
	default:
	}
}

func (u *ChecklistUpdater) stopPatchLoop() {
	u.patchStopOnce.Do(func() {
		u.mu.Lock()
		cancel := u.patchCancel
		u.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	})
	u.patchWg.Wait()
}

func (u *ChecklistUpdater) runPatchLoop(ctx context.Context) {
	var latchTimer *time.Timer
	var latchCh <-chan time.Time
	stopTimer := func() {
		if latchTimer != nil {
			latchTimer.Stop()
			latchTimer = nil
			latchCh = nil
		}
	}
	defer stopTimer()

	armLatch := func() {
		u.mu.Lock()
		until := u.toolLatchUntil
		u.mu.Unlock()
		if until.IsZero() {
			stopTimer()
			return
		}
		delay := time.Until(until)
		if delay <= 0 {
			stopTimer()
			if u.expireToolLatch() {
				u.syncActiveStepLines(ctx)
			}
			return
		}
		if latchTimer == nil {
			latchTimer = time.NewTimer(delay)
		} else {
			if !latchTimer.Stop() {
				select {
				case <-latchTimer.C:
				default:
				}
			}
			latchTimer.Reset(delay)
		}
		latchCh = latchTimer.C
	}

	for {
		select {
		case <-ctx.Done():
			return
		case <-u.patchNotify:
			u.syncActiveStepLines(ctx)
			armLatch()
		case <-latchCh:
			latchTimer = nil
			latchCh = nil
			if u.expireToolLatch() {
				u.syncActiveStepLines(ctx)
			}
		}
	}
}

func (u *ChecklistUpdater) expireToolLatch() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.stopped || u.finalized || u.handedOff || !u.active || u.toolLatchUntil.IsZero() {
		return false
	}
	if time.Now().Before(u.toolLatchUntil) {
		return false
	}
	u.toolLatchUntil = time.Time{}
	u.fallbackStatusLine = thinkingStatusLine
	return true
}

func (u *ChecklistUpdater) syncActiveStepLines(parentCtx context.Context) {
	u.mu.Lock()
	if u.stopped || u.handedOff || !u.active || u.finalized || u.client == nil || u.cardKey == "" {
		u.mu.Unlock()
		return
	}
	activeIdx := activeChecklistStepIndex(u.items)
	if activeIdx < 0 {
		u.mu.Unlock()
		return
	}
	prose := sanitizeChecklistLine(u.statusLine)
	tool := sanitizeChecklistLine(u.fallbackStatusLine)
	client := u.client
	cardKey := u.cardKey
	stepKey := fmt.Sprintf("prep:%d", activeIdx)
	u.mu.Unlock()

	ctx, cancel := context.WithTimeout(parentCtx, checklistCardSyncTimeout)
	defer cancel()
	resp, err := client.PatchCardStep(ctx, cardKey, stepKey, cardwire.PatchCardStepRequest{
		ProseLine: &prose,
		ToolLine:  &tool,
		Source:    checklistCardSource,
	})
	if err != nil {
		if parentCtx.Err() == nil {
			slog.Warn("[Checklist] Card API step patch failed", "card_key", cardKey, "step_key", stepKey, "error", err)
		}
		return
	}
	if msgID := strings.TrimSpace(resp.MessageID); msgID != "" {
		u.mu.Lock()
		if u.messageID == "" {
			u.messageID = msgID
			u.fireSyncLocked(false)
		}
		u.mu.Unlock()
	}
}

// Apply validates and applies a checklist update, synchronously persisting to eri's normalized card API.
func (u *ChecklistUpdater) Apply(input ChecklistInput) (string, error) {
	if u == nil {
		return "checklist updater unavailable", nil
	}

	cleanedSteps, cleanedAdd, rejectMsg := validateChecklistInput(input)
	if rejectMsg != "" {
		return rejectMsg, nil
	}

	u.mu.Lock()
	if u.stopped || u.handedOff {
		u.mu.Unlock()
		return "checklist already finalized", nil
	}
	if len(cleanedSteps) == 0 && len(cleanedAdd) == 0 && len(u.items) == 0 {
		u.mu.Unlock()
		return "rejected: no checklist items exist yet; provide steps or add first", nil
	}
	if len(u.items) == 0 && strings.TrimSpace(input.Title) == "" {
		u.mu.Unlock()
		return "rejected: title is required when starting a checklist", nil
	}
	ignoredAdd, ignoredPositions := u.applyMutationsLocked(input, cleanedSteps, cleanedAdd)
	req := u.buildUpsertCardRequestLocked(len(cleanedSteps) > 0)
	u.mu.Unlock()

	u.activateOnce.Do(func() {
		if u.onActivate != nil {
			u.onActivate()
		}
	})

	if err := u.syncCardUpsert(req, false); err != nil {
		return "", err
	}
	return formatChecklistReply(ignoredAdd, ignoredPositions), nil
}

// SetStatusLine updates the live mid-turn prose status line on the active checklist step.
// Prose arriving before Apply() is buffered without triggering card API patches so the
// initial UpsertCard request includes the opening step's status line.
func (u *ChecklistUpdater) SetStatusLine(text string) {
	if u == nil {
		return
	}
	trimmed := strings.TrimSpace(text)
	u.mu.Lock()
	if u.stopped || u.finalized || u.statusLine == trimmed {
		u.mu.Unlock()
		return
	}
	u.statusLine = trimmed
	if u.active {
		u.triggerPatchLoopLocked()
	}
	u.mu.Unlock()
}

// SetFallbackStatusLine updates the live tool-activity status line on the active checklist step.
func (u *ChecklistUpdater) SetFallbackStatusLine(line string) {
	if u == nil {
		return
	}
	trimmed := strings.TrimSpace(line)
	u.mu.Lock()
	if u.stopped || u.finalized || u.handedOff || !u.active {
		u.mu.Unlock()
		return
	}
	latchCleared := trimmed != "" && !u.toolLatchUntil.IsZero()
	if latchCleared {
		u.toolLatchUntil = time.Time{}
	}
	if u.fallbackStatusLine == trimmed && !latchCleared {
		u.mu.Unlock()
		return
	}
	u.fallbackStatusLine = trimmed
	u.triggerPatchLoopLocked()
	u.mu.Unlock()
}

// FinishToolActivity latches the current tool status line for toolLatchDuration before
// transitioning to the thinking indicator.
func (u *ChecklistUpdater) FinishToolActivity() {
	u.mu.Lock()
	if u.stopped || u.finalized || u.handedOff || !u.active {
		u.mu.Unlock()
		return
	}
	if u.toolLatchDuration <= 0 || u.fallbackStatusLine == "" {
		u.toolLatchUntil = time.Time{}
		u.fallbackStatusLine = thinkingStatusLine
		u.triggerPatchLoopLocked()
		u.mu.Unlock()
		return
	}
	u.toolLatchUntil = time.Now().Add(u.toolLatchDuration)
	u.triggerPatchLoopLocked()
	u.mu.Unlock()
}

// SetThinkingIfIdle sets the thinking indicator when no tool activity is active or latched.
func (u *ChecklistUpdater) SetThinkingIfIdle() {
	u.mu.Lock()
	if u.stopped || u.finalized || u.handedOff || !u.active || u.fallbackStatusLine != "" || !u.toolLatchUntil.IsZero() {
		u.mu.Unlock()
		return
	}
	u.fallbackStatusLine = thinkingStatusLine
	u.triggerPatchLoopLocked()
	u.mu.Unlock()
}

// IsActive reports whether a checklist has been activated for this turn.
func (u *ChecklistUpdater) IsActive() bool {
	if u == nil {
		return false
	}
	u.mu.Lock()
	active := u.active
	u.mu.Unlock()
	return active
}

// CardKey returns the canonical card_key for this checklist.
func (u *ChecklistUpdater) CardKey() string {
	if u == nil {
		return ""
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.cardKey
}

// Snapshot returns a copy of the active checklist state for carrying across attempt retries/resumes.
func (u *ChecklistUpdater) Snapshot() *ChecklistSnapshot {
	if u == nil {
		return nil
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if !u.active || u.handedOff || len(u.items) == 0 {
		return nil
	}
	return &ChecklistSnapshot{
		CardKey:   u.cardKey,
		ChannelID: u.channelID,
		Title:     u.title,
		Items:     slices.Clone(u.items),
		MessageID: u.messageID,
		StartedAt: u.startedAt,
	}
}

// Detach idempotently marks the checklist as handed off without finalizing the card.
// Returns true if this call performed the detach.
func (u *ChecklistUpdater) Detach() bool {
	if u == nil {
		return false
	}
	u.mu.Lock()
	if !u.active || u.stopped || u.handedOff {
		u.mu.Unlock()
		return false
	}
	u.handedOff = true
	u.stopped = true
	u.statusLine = ""
	u.fallbackStatusLine = ""
	u.toolLatchUntil = time.Time{}
	u.mu.Unlock()
	u.stopPatchLoop()
	return true
}

// StopWithoutFinalize stops the checklist updater without transitioning the card to a terminal title
// (used before retry or auto-resume).
func (u *ChecklistUpdater) StopWithoutFinalize() *ChecklistSnapshot {
	if u == nil {
		return nil
	}
	u.mu.Lock()
	if u.handedOff {
		u.stopped = true
		u.mu.Unlock()
		u.stopPatchLoop()
		return nil
	}
	hadLiveLines := u.active && (u.statusLine != "" || u.fallbackStatusLine != "")
	activeIdx := activeChecklistStepIndex(u.items)
	client := u.client
	cardKey := u.cardKey
	u.stopped = true
	u.statusLine = ""
	u.fallbackStatusLine = ""
	u.toolLatchUntil = time.Time{}
	u.mu.Unlock()
	u.stopPatchLoop()
	if hadLiveLines && activeIdx >= 0 && client != nil && cardKey != "" {
		empty := ""
		ctx, cancel := context.WithTimeout(context.Background(), checklistCardSyncTimeout)
		defer cancel()
		if _, err := client.PatchCardStep(ctx, cardKey, fmt.Sprintf("prep:%d", activeIdx), cardwire.PatchCardStepRequest{
			ProseLine: &empty,
			ToolLine:  &empty,
			Source:    checklistCardSource,
		}); err != nil {
			slog.Warn("[Checklist] Pause step clear failed", "card_key", cardKey, "error", err)
		}
	}
	return u.Snapshot()
}

// FlushAndStop finalizes the checklist title for the given outcome and synchronously persists
// the terminal card state if the checklist was active and not handed off.
func (u *ChecklistUpdater) FlushAndStop(outcome ChecklistOutcome) {
	if u == nil {
		return
	}
	u.mu.Lock()
	if u.handedOff {
		u.stopped = true
		u.mu.Unlock()
		u.stopPatchLoop()
		return
	}
	u.stopped = true
	u.finalized = true
	u.outcome = outcome
	if u.completedAt.IsZero() {
		u.completedAt = time.Now()
	}
	u.statusLine = ""
	u.fallbackStatusLine = ""
	u.toolLatchUntil = time.Time{}
	active := u.active
	var req cardwire.UpsertCardRequest
	if active {
		req = u.buildUpsertCardRequestLocked(false)
	}
	u.mu.Unlock()

	u.stopPatchLoop()
	if active {
		if err := u.syncCardUpsert(req, true); err != nil {
			slog.Warn("[Checklist] Final card sync failed", "card_key", u.cardKey, "error", err)
		}
	}
}

func (u *ChecklistUpdater) buildSyncSnapshotLocked(finished bool) ChecklistSyncSnapshot {
	items := make([]string, 0, len(u.items))
	for _, item := range u.items {
		items = append(items, item.Subject)
	}
	completedAt := u.completedAt
	if u.finalized && completedAt.IsZero() {
		completedAt = time.Now()
	}
	return ChecklistSyncSnapshot{
		CardKey:   u.cardKey,
		ChannelID: u.channelID,
		Title:     u.title,
		MessageID: u.messageID,
		Items:     items,
		Steps:     checklistItemsToProgressSteps(u.items, u.finalized, u.outcome, completedAt),
		StartedAt: u.startedAt,
		Finished:  finished,
	}
}

func (u *ChecklistUpdater) fireSyncLocked(finished bool) {
	if u.onSync == nil || u.handedOff || (u.cardKey == "" && u.messageID == "") {
		return
	}
	syncFn := u.onSync
	syncSnap := u.buildSyncSnapshotLocked(finished)
	u.mu.Unlock()
	syncFn(syncSnap)
	u.mu.Lock()
}
