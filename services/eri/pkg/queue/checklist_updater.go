package queue

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"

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
	MaxChecklistDescriptionRunes  = 4000
	MaxChecklistStatusLineRunes   = 300
	DefaultChecklistCoalesce      = 2 * time.Second
	ChecklistContainerComponentID = 900101

	checklistColorActive      = 0xA855F7
	checklistColorDone        = 0x10B981
	checklistColorFinished    = 0xF59E0B
	checklistColorInterrupted = 0xEF4444
)

// ChecklistItem represents a single ordered step in a turn's progress checklist.
type ChecklistItem struct {
	Subject string          `json:"subject"`
	Status  ChecklistStatus `json:"status"`
}

// ChecklistSnapshot captures the serializable state of an active checklist across attempt retries or resumes.
type ChecklistSnapshot struct {
	Title     string          `json:"title,omitempty"`
	Items     []ChecklistItem `json:"items,omitempty"`
	MessageID string          `json:"message_id,omitempty"`
	StartedAt time.Time       `json:"started_at,omitempty"`
}

// ChecklistInput describes a mutation to the turn's progress checklist.
type ChecklistInput = runner.ChecklistInput

// ChecklistUpdater manages a live per-turn Discord checklist embed with coalesced updates.
type ChecklistUpdater struct {
	mu            sync.Mutex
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
	if u.stopped {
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
	if !u.active || len(u.items) == 0 {
		return nil
	}
	return &ChecklistSnapshot{
		Title:     u.title,
		Items:     slices.Clone(u.items),
		MessageID: u.messageID,
		StartedAt: u.startedAt,
	}
}

// StopWithoutFinalize stops the background loop and flushes any pending active updates
// without transitioning the card to a terminal title (used before retry or auto-resume).
func (u *ChecklistUpdater) StopWithoutFinalize() *ChecklistSnapshot {
	if u == nil {
		return nil
	}
	u.mu.Lock()
	u.stopped = true
	u.statusLine = ""
	u.fallbackStatusLine = ""
	active := u.active
	u.mu.Unlock()

	u.stopOnce.Do(func() { close(u.done) })
	u.wg.Wait()

	if active {
		u.flushOnce(true)
	}
	return u.Snapshot()
}

// FlushAndStop finalizes the checklist title for the given outcome, stops the background loop,
// and flushes the final embed synchronously if the checklist was active.
func (u *ChecklistUpdater) FlushAndStop(outcome ChecklistOutcome) {
	if u == nil {
		return
	}
	u.mu.Lock()
	u.stopped = true
	u.finalized = true
	u.outcome = outcome
	u.statusLine = ""
	u.fallbackStatusLine = ""
	u.dirty = true
	active := u.active
	u.mu.Unlock()

	u.stopOnce.Do(func() { close(u.done) })
	u.wg.Wait()

	if active {
		u.flushOnce(true)
	}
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

func formatChecklistDuration(d time.Duration) string {
	secs := int(max(d, 0).Round(time.Second).Seconds())
	switch {
	case secs < 60:
		return fmt.Sprintf("%ds", secs)
	case secs < 3600:
		if secs%60 == 0 {
			return fmt.Sprintf("%dm", secs/60)
		}
		return fmt.Sprintf("%dm %ds", secs/60, secs%60)
	default:
		if (secs%3600)/60 == 0 {
			return fmt.Sprintf("%dh", secs/3600)
		}
		return fmt.Sprintf("%dh %dm", secs/3600, (secs%3600)/60)
	}
}

func (u *ChecklistUpdater) buildComponentsLocked() ([]discordgo.MessageComponent, string) {
	lines := make([]string, 0, len(u.items)+2)
	doneCount := 0
	for _, item := range u.items {
		if item.Status == ChecklistStatusCompleted {
			doneCount++
		}
		redactedSubject := delivery.RedactOutbound(item.Subject)
		lines = append(lines, fmt.Sprintf("%s %s", checklistMarker(item.Status), capChecklistRunes(redactedSubject, MaxChecklistStepRunes)))
	}

	allCompleted := len(u.items) > 0 && doneCount == len(u.items)
	activeStatus := u.statusLine
	if activeStatus == "" {
		activeStatus = u.fallbackStatusLine
	}
	if !u.finalized && !allCompleted && activeStatus != "" {
		redactedStatus := strings.Join(strings.Fields(delivery.RedactOutbound(activeStatus)), " ")
		if redactedStatus != "" {
			lines = append(lines, "", "> "+capChecklistRunes(redactedStatus, MaxChecklistStatusLineRunes))
		}
	}

	customTitle := capChecklistRunes(strings.Join(strings.Fields(delivery.RedactOutbound(u.title)), " "), MaxChecklistTitleRunes)
	emoji := "⚡"
	fallback := "Working..."
	color := checklistColorActive
	if u.finalized {
		switch {
		case allCompleted:
			emoji = "✅"
			fallback = "Done"
			color = checklistColorDone
		case u.outcome == ChecklistOutcomeError:
			emoji = "❌"
			fallback = "Interrupted"
			color = checklistColorInterrupted
		default:
			emoji = "🏁"
			fallback = "Finished"
			color = checklistColorFinished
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
		footerText = fmt.Sprintf("%s · Started <t:%d:R> · Duration %s", baseProgress, started.Unix(), formatChecklistDuration(now.Sub(started)))
	} else {
		footerText = fmt.Sprintf("%s · Started <t:%d:R> · Updated <t:%d:R>", baseProgress, started.Unix(), now.Unix())
	}
	components := []discordgo.MessageComponent{
		&discordgo.Container{
			ID:          ChecklistContainerComponentID,
			AccentColor: &color,
			Components: []discordgo.MessageComponent{
				&discordgo.TextDisplay{Content: "### " + title},
				&discordgo.TextDisplay{Content: desc},
				&discordgo.TextDisplay{Content: "-# " + footerText},
			},
		},
	}
	renderKey := fmt.Sprintf("%s\x00%d\x00%s\x00%s", title, color, desc, baseProgress)
	return components, renderKey
}

func (u *ChecklistUpdater) recordSendResult(newID, renderKey string, err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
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

func (u *ChecklistUpdater) recordEditResult(renderKey string, err error) {
	u.mu.Lock()
	defer u.mu.Unlock()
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
	u.mu.Lock()
	if u.disabled || !u.active || (!force && (u.stopped || !u.dirty)) {
		u.mu.Unlock()
		return
	}
	components, renderKey := u.buildComponentsLocked()
	msgID := u.messageID
	if msgID != "" && renderKey == u.lastRendered {
		u.dirty = false
		u.mu.Unlock()
		return
	}
	u.dirty = false
	channelID := u.channelID
	sendFn := u.sendFunc
	editFn := u.editFunc
	u.mu.Unlock()

	if msgID == "" {
		newID, err := sendFn(channelID, components)
		u.recordSendResult(newID, renderKey, err)
		return
	}

	err := editFn(channelID, msgID, components)
	if err != nil && delivery.IsMessageNotFoundError(err) {
		newID, sendErr := sendFn(channelID, components)
		u.recordSendResult(newID, renderKey, sendErr)
		return
	}
	u.recordEditResult(renderKey, err)
}
