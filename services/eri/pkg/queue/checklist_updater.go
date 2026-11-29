package queue

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"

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
	DefaultChecklistCoalesce      = 2 * time.Second
	ChecklistContainerComponentID = 900101
)

// ChecklistItem represents a single ordered step in a turn's progress checklist.
type ChecklistItem struct {
	Subject string          `json:"subject"`
	Status  ChecklistStatus `json:"status"`
}

// ChecklistSnapshot captures the serializable state of an active checklist across attempt retries or resumes.
type ChecklistSnapshot struct {
	ChannelID string          `json:"channel_id,omitempty"`
	Title     string          `json:"title,omitempty"`
	Items     []ChecklistItem `json:"items,omitempty"`
	MessageID string          `json:"message_id,omitempty"`
	StartedAt time.Time       `json:"started_at,omitempty"`
}

// ChecklistInput describes a mutation to the turn's progress checklist.
type ChecklistInput = runner.ChecklistInput

// ChecklistSyncSnapshot captures the Discord checklist state emitted to WithChecklistOnSync
// after a Discord send/edit or non-handed-off finalization.
type ChecklistSyncSnapshot struct {
	ChannelID string
	MessageID string
	Items     []string
	StartedAt time.Time
	Finished  bool
}

// ChecklistUpdater manages a live per-turn Discord checklist embed with coalesced updates.
type ChecklistUpdater struct {
	mu            sync.Mutex
	flushSem      chan struct{}
	s             *discordgo.Session
	channelID     string
	onActivate    func()
	coalesceDelay time.Duration

	title              string
	items              []ChecklistItem
	statusLine         string
	fallbackStatusLine string
	active             bool
	dirty              bool
	stopped            bool
	finalized          bool
	handoffPaused      bool
	handedOff          bool
	disabled           bool
	outcome            ChecklistOutcome
	messageID          string
	lastRendered       string
	startedAt          time.Time

	done         chan struct{}
	flushNotify  chan struct{}
	startOnce    sync.Once
	activateOnce sync.Once
	stopOnce     sync.Once
	wg           sync.WaitGroup

	nowFn    func() time.Time
	sendFunc func(channelID string, components []discordgo.MessageComponent) (string, error)
	editFunc func(channelID, messageID string, components []discordgo.MessageComponent) error
	onSync   func(ChecklistSyncSnapshot)
}

// ChecklistUpdaterOption configures a ChecklistUpdater instance.
type ChecklistUpdaterOption func(*ChecklistUpdater)

// WithChecklistSendFunc overrides the Components V2 send transport for testing.
func WithChecklistSendFunc(fn func(channelID string, components []discordgo.MessageComponent) (string, error)) ChecklistUpdaterOption {
	return func(u *ChecklistUpdater) {
		if fn != nil {
			u.sendFunc = fn
		}
	}
}

// WithChecklistEditFunc overrides the Components V2 edit transport for testing.
func WithChecklistEditFunc(fn func(channelID, messageID string, components []discordgo.MessageComponent) error) ChecklistUpdaterOption {
	return func(u *ChecklistUpdater) {
		if fn != nil {
			u.editFunc = fn
		}
	}
}

// WithChecklistCoalesceDelay overrides the coalesce debounce window for testing.
func WithChecklistCoalesceDelay(d time.Duration) ChecklistUpdaterOption {
	return func(u *ChecklistUpdater) {
		u.coalesceDelay = d
	}
}

// WithChecklistNowFunc overrides the clock function for testing.
func WithChecklistNowFunc(fn func() time.Time) ChecklistUpdaterOption {
	return func(u *ChecklistUpdater) {
		if fn != nil {
			u.nowFn = fn
		}
	}
}

// WithChecklistOnSync registers a callback invoked after a Discord card send/edit
// (when MessageID is non-empty) or on non-handed-off finalization.
func WithChecklistOnSync(fn func(ChecklistSyncSnapshot)) ChecklistUpdaterOption {
	return func(u *ChecklistUpdater) {
		if fn != nil {
			u.onSync = fn
		}
	}
}

// WithChecklistSnapshot restores an active checklist's items and Discord message ID from a prior attempt.
func WithChecklistSnapshot(snap *ChecklistSnapshot) ChecklistUpdaterOption {
	return func(u *ChecklistUpdater) {
		if snap == nil || len(snap.Items) == 0 {
			return
		}
		u.title = snap.Title
		u.items = slices.Clone(snap.Items)
		u.messageID = snap.MessageID
		u.startedAt = snap.StartedAt
		u.active = true
	}
}

// NewChecklistUpdater constructs a lazy per-turn Discord checklist embed updater.
func NewChecklistUpdater(s *discordgo.Session, channelID string, onActivate func(), opts ...ChecklistUpdaterOption) *ChecklistUpdater {
	u := &ChecklistUpdater{
		s:             s,
		channelID:     strings.TrimSpace(channelID),
		onActivate:    onActivate,
		coalesceDelay: DefaultChecklistCoalesce,
		flushSem:      make(chan struct{}, 1),
		done:          make(chan struct{}),
		flushNotify:   make(chan struct{}, 1),
		nowFn:         time.Now,
		sendFunc: func(chID string, components []discordgo.MessageComponent) (string, error) {
			return delivery.SendComponentsV2(s, chID, components)
		},
		editFunc: func(chID, msgID string, components []discordgo.MessageComponent) error {
			return delivery.EditComponentsV2(s, chID, msgID, components)
		},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(u)
		}
	}
	if u.active {
		if u.startedAt.IsZero() {
			u.startedAt = u.now()
		}
		u.startOnce.Do(func() {
			u.wg.Add(1)
			go u.runLoop()
		})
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
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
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

	var ignoredPositions []string
	if input.Start != 0 {
		if input.Start >= 1 && input.Start <= len(u.items) {
			u.items[input.Start-1].Status = ChecklistStatusInProgress
		} else {
			ignoredPositions = append(ignoredPositions, fmt.Sprintf("start %d", input.Start))
		}
	}
	for _, pos := range input.Done {
		if pos >= 1 && pos <= len(u.items) {
			u.items[pos-1].Status = ChecklistStatusCompleted
		} else {
			ignoredPositions = append(ignoredPositions, fmt.Sprintf("done %d", pos))
		}
	}

	if allChecklistItemsCompleted(u.items) {
		u.statusLine = ""
		u.fallbackStatusLine = ""
	}
	if u.startedAt.IsZero() {
		u.startedAt = u.now()
	}
	u.active = true
	u.dirty = true
	return ignoredAdd, ignoredPositions
}

func (u *ChecklistUpdater) now() time.Time {
	if u != nil && u.nowFn != nil {
		return u.nowFn()
	}
	return time.Now()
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

// Apply validates and applies a checklist update, lazily activating the embed and background loop.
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
	// Start the background loop while holding mu so wg.Add(1) is atomic with the stopped check
	// and cannot race with FlushAndStop's wg.Wait().
	u.startOnce.Do(func() {
		u.wg.Add(1)
		go u.runLoop()
	})
	u.mu.Unlock()

	u.activateOnce.Do(func() {
		if u.onActivate != nil {
			u.onActivate()
		}
	})
	u.triggerFlush()

	return formatChecklistReply(ignoredAdd, ignoredPositions), nil
}

// SetStatusLine updates the live mid-turn status blockquote shown beneath the checklist.
func (u *ChecklistUpdater) SetStatusLine(text string) {
	if u == nil {
		return
	}
	trimmed := strings.TrimSpace(text)
	u.mu.Lock()
	if u.stopped || !u.active || u.statusLine == trimmed {
		u.mu.Unlock()
		return
	}
	u.statusLine = trimmed
	u.dirty = true
	u.mu.Unlock()
	u.triggerFlush()
}

// SetFallbackStatusLine updates the fallback tool-activity status line shown when no mid-turn prose is active.
func (u *ChecklistUpdater) SetFallbackStatusLine(line string) {
	if u == nil {
		return
	}
	trimmed := strings.TrimSpace(line)
	u.mu.Lock()
	if u.stopped || !u.active || u.fallbackStatusLine == trimmed {
		u.mu.Unlock()
		return
	}
	u.fallbackStatusLine = trimmed
	u.dirty = true
	u.mu.Unlock()
	u.triggerFlush()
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
		Title:     u.title,
		Items:     slices.Clone(u.items),
		MessageID: u.messageID,
		StartedAt: u.startedAt,
	}
}

func (u *ChecklistUpdater) acquireFlush(ctx context.Context) bool {
	select {
	case u.flushSem <- struct{}{}:
		return true
	case <-ctx.Done():
		return false
	}
}

func (u *ChecklistUpdater) releaseFlush() {
	<-u.flushSem
}

// HandoffSnapshot returns a copy of the active checklist state for handing off the live Discord card
// to a Vanadis build and pauses further Discord writes until Commit (Detach) or AbortHandoff.
// If the initial Discord message has not been posted yet, it flushes synchronously first.
// Respects ctx so a cancelled/timed-out request never leaves the updater paused.
func (u *ChecklistUpdater) HandoffSnapshot(ctx context.Context) *ChecklistSnapshot {
	if u == nil {
		return nil
	}
	if ctx.Err() != nil || !u.acquireFlush(ctx) {
		return nil
	}
	defer u.releaseFlush()

	u.mu.Lock()
	if !u.active || u.stopped || u.handedOff || len(u.items) == 0 {
		u.mu.Unlock()
		return nil
	}
	if u.messageID == "" {
		u.flushLocked(true)
	}
	if ctx.Err() != nil || !u.active || u.stopped || u.handedOff || len(u.items) == 0 || u.messageID == "" {
		u.mu.Unlock()
		return nil
	}
	u.handoffPaused = true
	snap := &ChecklistSnapshot{
		ChannelID: u.channelID,
		Title:     u.title,
		Items:     slices.Clone(u.items),
		MessageID: u.messageID,
		StartedAt: u.startedAt,
	}
	u.mu.Unlock()
	return snap
}

// AbortHandoff resumes Discord writes for a paused handoff when the build enqueue was rejected
// or mismatched, triggering a flush for any pending updates.
func (u *ChecklistUpdater) AbortHandoff() bool {
	if u == nil {
		return false
	}
	u.mu.Lock()
	if !u.active || u.stopped || u.handedOff || !u.handoffPaused {
		u.mu.Unlock()
		return false
	}
	u.handoffPaused = false
	u.dirty = true
	u.mu.Unlock()
	u.triggerFlush()
	return true
}

// Detach idempotently marks the checklist as handed off and stops the background loop without
// editing or deleting the Discord message. Returns true if this call performed the detach.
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
	u.handoffPaused = false
	u.stopped = true
	u.statusLine = ""
	u.fallbackStatusLine = ""
	u.mu.Unlock()

	u.stopOnce.Do(func() { close(u.done) })
	u.wg.Wait()
	return true
}

func (u *ChecklistUpdater) stopAndMaybeFlush(finalize bool, outcome ChecklistOutcome) bool {
	if u == nil {
		return false
	}
	u.mu.Lock()
	if u.handedOff || u.handoffPaused {
		u.stopped = true
		u.mu.Unlock()
		u.stopOnce.Do(func() { close(u.done) })
		u.wg.Wait()
		return false
	}
	u.stopped = true
	if finalize {
		u.finalized = true
		u.outcome = outcome
		u.dirty = true
	}
	u.statusLine = ""
	u.fallbackStatusLine = ""
	active := u.active
	u.mu.Unlock()

	u.stopOnce.Do(func() { close(u.done) })
	u.wg.Wait()

	if active {
		u.flushOnce(true)
	}
	return true
}

// StopWithoutFinalize stops the background loop and flushes any pending active updates
// without transitioning the card to a terminal title (used before retry or auto-resume).
func (u *ChecklistUpdater) StopWithoutFinalize() *ChecklistSnapshot {
	if !u.stopAndMaybeFlush(false, "") {
		return nil
	}
	return u.Snapshot()
}

// FlushAndStop finalizes the checklist title for the given outcome, stops the background loop,
// and flushes the final embed synchronously if the checklist was active.
func (u *ChecklistUpdater) FlushAndStop(outcome ChecklistOutcome) {
	u.stopAndMaybeFlush(true, outcome)
}

func (u *ChecklistUpdater) triggerFlush() {
	select {
	case u.flushNotify <- struct{}{}:
	default:
	}
}

func (u *ChecklistUpdater) runLoop() {
	defer u.wg.Done()
	var timer *time.Timer
	var timerCh <-chan time.Time
	var lastFlushAt time.Time

	for {
		select {
		case <-u.done:
			if timer != nil {
				timer.Stop()
			}
			return
		default:
		}
		select {
		case <-u.done:
			if timer != nil {
				timer.Stop()
			}
			return
		case <-u.flushNotify:
			elapsed := time.Since(lastFlushAt)
			if lastFlushAt.IsZero() || u.coalesceDelay <= 0 || elapsed >= u.coalesceDelay {
				if timer != nil {
					timer.Stop()
					timerCh = nil
				}
				u.flushOnce(false)
				lastFlushAt = time.Now()
			} else if timerCh == nil {
				remaining := u.coalesceDelay - elapsed
				if timer == nil {
					timer = time.NewTimer(remaining)
				} else {
					timer.Reset(remaining)
				}
				timerCh = timer.C
			}
		case <-timerCh:
			timerCh = nil
			u.flushOnce(false)
			lastFlushAt = time.Now()
		}
	}
}

func checklistMarker(status ChecklistStatus) string {
	switch status {
	case ChecklistStatusInProgress:
		return "⚡"
	case ChecklistStatusCompleted:
		return "✅"
	default:
		return "⏳"
	}
}

func checklistRowStage(status ChecklistStatus) progresscard.Stage {
	switch status {
	case ChecklistStatusCompleted:
		return progresscard.StageDone
	case ChecklistStatusInProgress:
		return progresscard.StageInProgress
	default:
		return progresscard.StagePending
	}
}

func (u *ChecklistUpdater) buildComponentsLocked() ([]discordgo.MessageComponent, string) {
	rows := make([]progresscard.Row, 0, len(u.items))
	lines := make([]string, 0, len(u.items)+2)
	doneCount := 0
	for _, item := range u.items {
		if item.Status == ChecklistStatusCompleted {
			doneCount++
		}
		redactedSubject := delivery.RedactOutbound(item.Subject)
		text := fmt.Sprintf("%s %s", checklistMarker(item.Status), capChecklistRunes(redactedSubject, MaxChecklistStepRunes))
		rows = append(rows, progresscard.Row{
			Stage: checklistRowStage(item.Status),
			Text:  text,
		})
		lines = append(lines, text)
	}

	allCompleted := len(u.items) > 0 && doneCount == len(u.items)
	activeStatus := u.statusLine
	if activeStatus == "" {
		activeStatus = u.fallbackStatusLine
	}
	var statusQuote string
	if !u.finalized && !allCompleted && activeStatus != "" {
		redactedStatus := strings.Join(strings.Fields(delivery.RedactOutbound(activeStatus)), " ")
		if redactedStatus != "" {
			statusQuote = "> " + capChecklistRunes(redactedStatus, MaxChecklistStatusLineRunes)
			lines = append(lines, "", statusQuote)
		}
	}

	customTitle := capChecklistRunes(strings.Join(strings.Fields(delivery.RedactOutbound(u.title)), " "), MaxChecklistTitleRunes)
	emoji := "⚡"
	fallback := "Working..."
	color := progresscard.ColorActive
	if u.finalized {
		switch {
		case allCompleted:
			emoji = "✅"
			fallback = "Done"
			color = progresscard.ColorDone
		case u.outcome == ChecklistOutcomeError:
			emoji = "❌"
			fallback = "Interrupted"
			color = progresscard.ColorError
		default:
			emoji = "🏁"
			fallback = "Finished"
			color = progresscard.ColorWarning
		}
	}
	title := emoji + " " + fallback
	if customTitle != "" {
		title = emoji + " " + customTitle
	}

	desc := capChecklistRunes(strings.Join(lines, "\n"), MaxChecklistDescriptionRunes)
	baseProgress := fmt.Sprintf("%d of %d done", doneCount, len(u.items))
	now := u.now()
	started := u.startedAt
	if started.IsZero() {
		started = now
	}
	var footerText string
	if u.finalized {
		footerText = fmt.Sprintf("%s · Started <t:%d:R> · Duration %s", baseProgress, started.Unix(), progresscard.FormatDuration(now.Sub(started)))
	} else {
		footerText = fmt.Sprintf("%s · Started <t:%d:R> · Updated <t:%d:R>", baseProgress, started.Unix(), now.Unix())
	}
	components := progresscard.Render(progresscard.Card{
		ContainerID: ChecklistContainerComponentID,
		AccentColor: color,
		Header:      "### " + title,
		Rows:        rows,
		StatusQuote: statusQuote,
		Footer:      "-# " + footerText,
	})
	renderKey := fmt.Sprintf("%s\x00%d\x00%s\x00%s", title, color, desc, baseProgress)
	return components, renderKey
}

func (u *ChecklistUpdater) recordSendResultLocked(newID, renderKey string, err error) {
	if err == nil {
		u.messageID = newID
		u.lastRendered = renderKey
		return
	}
	u.messageID = ""
	u.lastRendered = ""
	if delivery.IsThreadArchivedOrLockedError(err) || delivery.IsPermissionError(err) {
		u.disabled = true
	} else {
		u.dirty = true
	}
	slog.Warn("[Checklist] Discord send failed",
		"channel_id", u.channelID,
		"disabled", u.disabled,
		"error", err,
	)
}

func (u *ChecklistUpdater) recordEditResultLocked(renderKey string, err error) {
	if err == nil {
		u.lastRendered = renderKey
		return
	}
	if delivery.IsThreadArchivedOrLockedError(err) || delivery.IsPermissionError(err) {
		u.disabled = true
	} else {
		u.dirty = true
	}
	slog.Warn("[Checklist] Discord edit failed",
		"channel_id", u.channelID,
		"message_id", u.messageID,
		"disabled", u.disabled,
		"error", err,
	)
}

func (u *ChecklistUpdater) flushOnce(force bool) {
	u.acquireFlush(context.Background())
	defer u.releaseFlush()
	u.mu.Lock()
	defer u.mu.Unlock()
	u.flushLocked(force)
}

func (u *ChecklistUpdater) buildSyncSnapshotLocked(finished bool) ChecklistSyncSnapshot {
	items := make([]string, 0, len(u.items))
	for _, item := range u.items {
		items = append(items, item.Subject)
	}
	return ChecklistSyncSnapshot{
		ChannelID: u.channelID,
		MessageID: u.messageID,
		Items:     items,
		StartedAt: u.startedAt,
		Finished:  finished,
	}
}

func (u *ChecklistUpdater) fireSyncLocked(finished bool) {
	if u.onSync == nil || u.messageID == "" || u.handedOff {
		return
	}
	syncFn := u.onSync
	syncSnap := u.buildSyncSnapshotLocked(finished)
	u.mu.Unlock()
	syncFn(syncSnap)
	u.mu.Lock()
}

func (u *ChecklistUpdater) deliverComponentsLocked(msgID, channelID, renderKey string, components []discordgo.MessageComponent) error {
	sendFn := u.sendFunc
	editFn := u.editFunc
	u.mu.Unlock()

	if msgID == "" {
		newID, err := sendFn(channelID, components)
		u.mu.Lock()
		u.recordSendResultLocked(newID, renderKey, err)
		return err
	}

	err := editFn(channelID, msgID, components)
	if err != nil && delivery.IsMessageNotFoundError(err) {
		newID, sendErr := sendFn(channelID, components)
		u.mu.Lock()
		u.recordSendResultLocked(newID, renderKey, sendErr)
		return sendErr
	}
	u.mu.Lock()
	u.recordEditResultLocked(renderKey, err)
	return err
}

// flushLocked sends or edits the Discord card. Caller must hold the flush slot, taken with
// acquireFlush, as well as u.mu; u.mu is temporarily released during network I/O and re-acquired before returning.
func (u *ChecklistUpdater) flushLocked(force bool) {
	if u.disabled {
		if u.finalized {
			u.fireSyncLocked(true)
		}
		return
	}
	if u.handedOff || u.handoffPaused || !u.active || (!force && (u.stopped || !u.dirty)) {
		return
	}
	components, renderKey := u.buildComponentsLocked()
	msgID := u.messageID
	if msgID != "" && renderKey == u.lastRendered {
		u.dirty = false
		if u.finalized {
			u.fireSyncLocked(true)
		}
		return
	}
	u.dirty = false
	ioErr := u.deliverComponentsLocked(msgID, u.channelID, renderKey, components)
	if ioErr == nil || u.finalized {
		u.fireSyncLocked(u.finalized)
	}
}
