package queue

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"go.opentelemetry.io/otel/trace"

	"github.com/azylman/aerial/pkg/sanitizer"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/runner"
)

type checklistTransportSpy struct {
	mu       sync.Mutex
	sent     [][]discordgo.MessageComponent
	edited   [][]discordgo.MessageComponent
	sendErrs []error
	editErrs []error
	notifyCh chan struct{}
}

func newChecklistTransportSpy() *checklistTransportSpy {
	return &checklistTransportSpy{
		notifyCh: make(chan struct{}, 32),
	}
}

func (s *checklistTransportSpy) options(coalesce time.Duration) []ChecklistUpdaterOption {
	return []ChecklistUpdaterOption{
		WithChecklistCoalesceDelay(coalesce),
		WithChecklistSendFunc(func(channelID string, components []discordgo.MessageComponent) (string, error) {
			s.mu.Lock()
			var err error
			if len(s.sendErrs) > 0 {
				err = s.sendErrs[0]
				s.sendErrs = s.sendErrs[1:]
			}
			if err == nil {
				s.sent = append(s.sent, components)
			}
			id := "msg-" + string(rune('0'+len(s.sent)))
			s.mu.Unlock()
			select {
			case s.notifyCh <- struct{}{}:
			default:
			}
			return id, err
		}),
		WithChecklistEditFunc(func(channelID, messageID string, components []discordgo.MessageComponent) error {
			s.mu.Lock()
			var err error
			if len(s.editErrs) > 0 {
				err = s.editErrs[0]
				s.editErrs = s.editErrs[1:]
			}
			if err == nil {
				s.edited = append(s.edited, components)
			}
			s.mu.Unlock()
			select {
			case s.notifyCh <- struct{}{}:
			default:
			}
			return err
		}),
	}
}

func (s *checklistTransportSpy) lastComponents() []discordgo.MessageComponent {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.edited) > 0 {
		return s.edited[len(s.edited)-1]
	}
	if len(s.sent) > 0 {
		return s.sent[len(s.sent)-1]
	}
	return nil
}

type checklistCardFields struct {
	title  string
	color  int
	desc   string
	footer string
}

func extractChecklistCard(t *testing.T, components []discordgo.MessageComponent) checklistCardFields {
	t.Helper()
	if len(components) != 1 {
		t.Fatalf("expected 1 top-level component, got %d", len(components))
	}
	container, ok := components[0].(*discordgo.Container)
	if !ok || container == nil {
		t.Fatalf("expected *discordgo.Container, got %T", components[0])
	}
	if container.AccentColor == nil {
		t.Fatal("expected non-nil Container.AccentColor")
	}
	if len(container.Components) < 2 {
		t.Fatalf("expected at least 2 TextDisplay items in Container, got %d", len(container.Components))
	}
	texts := make([]string, len(container.Components))
	for i, c := range container.Components {
		td, ok := c.(*discordgo.TextDisplay)
		if !ok || td == nil {
			t.Fatalf("container.Components[%d] = %T, want *discordgo.TextDisplay", i, c)
		}
		texts[i] = td.Content
	}
	header := texts[0]
	footer := texts[len(texts)-1]
	if !strings.HasPrefix(header, "### ") {
		t.Fatalf("title TextDisplay = %q, want ### prefix", header)
	}
	if !strings.HasPrefix(footer, "-# ") {
		t.Fatalf("footer TextDisplay = %q, want -# prefix", footer)
	}
	return checklistCardFields{
		title:  strings.TrimPrefix(header, "### "),
		color:  *container.AccentColor,
		desc:   strings.Join(texts[1:len(texts)-1], "\n"),
		footer: strings.TrimPrefix(footer, "-# "),
	}
}

func (s *checklistTransportSpy) counts() (sentCount, editedCount int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sent), len(s.edited)
}

func waitForSpyEvent(t *testing.T, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for checklist transport event")
	}
}

func TestChecklistUpdater_ValidationRejections(t *testing.T) {
	t.Parallel()

	var nilUpdater *ChecklistUpdater
	if got, err := nilUpdater.Apply(ChecklistInput{Steps: []string{"a", "b"}}); err != nil || !strings.Contains(got, "unavailable") {
		t.Fatalf("nil Apply = (%q, %v), want unavailable", got, err)
	}
	nilUpdater.SetStatusLine("ignored")
	if nilUpdater.IsActive() {
		t.Fatal("nil IsActive() = true, want false")
	}
	nilUpdater.FlushAndStop(ChecklistOutcomeCompleted)

	tests := []struct {
		name       string
		input      ChecklistInput
		wantSubstr string
	}{
		{
			name:       "missing all fields",
			input:      ChecklistInput{},
			wantSubstr: "rejected: at least one",
		},
		{
			name:       "steps too short",
			input:      ChecklistInput{Steps: []string{"only one"}},
			wantSubstr: "between 2 and 12",
		},
		{
			name:       "steps too long",
			input:      ChecklistInput{Steps: strings.Split(strings.Repeat("step,", 13), ",")[:13]},
			wantSubstr: "between 2 and 12",
		},
		{
			name:       "steps all empty",
			input:      ChecklistInput{Steps: []string{"  ", "\t"}},
			wantSubstr: "cannot be all empty",
		},
		{
			name:       "add all empty",
			input:      ChecklistInput{Add: []string{" ", ""}},
			wantSubstr: "add items cannot be all empty",
		},
		{
			name:       "start without items",
			input:      ChecklistInput{Start: 1},
			wantSubstr: "no checklist items exist",
		},
		{
			name:       "done without items",
			input:      ChecklistInput{Done: []int{1}},
			wantSubstr: "no checklist items exist",
		},
		{
			name:       "missing title with steps",
			input:      ChecklistInput{Steps: []string{"Step 1", "Step 2"}},
			wantSubstr: "title is required",
		},
		{
			name:       "whitespace title with steps",
			input:      ChecklistInput{Title: "   \t ", Steps: []string{"Step 1", "Step 2"}},
			wantSubstr: "title is required",
		},
		{
			name:       "missing title with add on empty checklist",
			input:      ChecklistInput{Add: []string{"Step 1"}},
			wantSubstr: "title is required",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			spy := newChecklistTransportSpy()
			var activated atomic.Bool
			u := NewChecklistUpdater(nil, "chan-1", func() { activated.Store(true) }, spy.options(0)...)
			defer u.FlushAndStop(ChecklistOutcomeCompleted)

			got, err := u.Apply(tc.input)
			if err != nil {
				t.Fatalf("Apply returned unexpected error: %v", err)
			}
			if !strings.Contains(got, tc.wantSubstr) {
				t.Errorf("Apply reply = %q, want substring %q", got, tc.wantSubstr)
			}
			if u.IsActive() {
				t.Error("expected updater to remain inactive after rejected Apply")
			}
			if activated.Load() {
				t.Error("expected onActivate not to fire after rejected Apply")
			}
			sent, edited := spy.counts()
			if sent != 0 || edited != 0 {
				t.Errorf("expected zero transport calls, got sent=%d edited=%d", sent, edited)
			}
		})
	}
}

type checklistMutationCase struct {
	name       string
	calls      []ChecklistInput
	statusLine string
	wantReply  string
	wantFooter string
	wantDesc   []string
	absentDesc []string
}

func runChecklistMutationCase(t *testing.T, tc checklistMutationCase) {
	t.Helper()
	spy := newChecklistTransportSpy()
	startedAt := time.Unix(1700000000, 0)
	updatedAt := time.Unix(1700000015, 0)
	var clockCalls atomic.Int32
	opts := append(spy.options(0), WithChecklistNowFunc(func() time.Time {
		if clockCalls.Add(1) == 1 {
			return startedAt
		}
		return updatedAt
	}))
	u := NewChecklistUpdater(nil, "chan-1", nil, opts...)
	defer u.FlushAndStop(ChecklistOutcomeCompleted)

	var lastReply string
	for _, call := range tc.calls {
		reply, err := u.Apply(call)
		if err != nil {
			t.Fatalf("Apply error: %v", err)
		}
		lastReply = reply
	}
	if tc.statusLine != "" {
		u.SetStatusLine(tc.statusLine)
	}

	// Verify pre-finalization component state directly under lock before FlushAndStop clears status line.
	u.mu.Lock()
	activeComponents, renderKey := u.buildComponentsLocked()
	u.mu.Unlock()
	if !strings.Contains(renderKey, tc.wantFooter) {
		t.Errorf("renderKey %q missing footer %q", renderKey, tc.wantFooter)
	}
	card := extractChecklistCard(t, activeComponents)

	if lastReply != tc.wantReply {
		t.Errorf("last reply = %q, want %q", lastReply, tc.wantReply)
	}
	if card.title != "⚡ Run checks" {
		t.Errorf("active title = %q, want ⚡ Run checks", card.title)
	}
	if card.color != 0xA855F7 {
		t.Errorf("active color = %#x, want %#x", card.color, 0xA855F7)
	}
	wantFullFooter := fmt.Sprintf("%s · Started <t:%d:R> · Updated <t:%d:R>", tc.wantFooter, startedAt.Unix(), updatedAt.Unix())
	if card.footer != wantFullFooter {
		t.Errorf("footer = %q, want %q", card.footer, wantFullFooter)
	}
	for _, sub := range tc.wantDesc {
		if !strings.Contains(card.desc, sub) {
			t.Errorf("description missing %q:\n%s", sub, card.desc)
		}
	}
	for _, abs := range tc.absentDesc {
		if strings.Contains(card.desc, abs) {
			t.Errorf("description should not contain %q:\n%s", abs, card.desc)
		}
	}
}

func TestChecklistUpdater_MutationsAndRendering(t *testing.T) {
	t.Parallel()

	longStep := strings.Repeat("S", 140)
	longStatus := strings.Repeat("Q", 320)

	tests := []checklistMutationCase{
		{
			name: "steps start done and overlap ends completed",
			calls: []ChecklistInput{
				{Title: "Run checks", Steps: []string{"First", "Second", "Third"}},
				{Start: 2, Done: []int{1, 2}},
			},
			statusLine: "Running tests",
			wantReply:  "ok",
			wantFooter: "2 of 3 done",
			wantDesc:   []string{"✅ First", "✅ Second", "⏳ Third", "> Running tests"},
		},
		{
			name: "add appends without resetting and enforces 12 item cap",
			calls: []ChecklistInput{
				{Title: "Run checks", Steps: []string{"1", "2", "3", "4", "5", "6", "7", "8", "9", "10"}, Done: []int{1}},
				{Add: []string{"11", "12", "13"}, Start: 2},
			},
			wantReply:  "ok; ignored 1 excess add item(s) (max 12)",
			wantFooter: "1 of 12 done",
			wantDesc:   []string{"✅ 1", "⚡ 2", "⏳ 11", "⏳ 12"},
			absentDesc: []string{"13"},
		},
		{
			name: "out of range start and done reported",
			calls: []ChecklistInput{
				{Title: "Run checks", Steps: []string{"Alpha", "Beta"}},
				{Start: 5, Done: []int{0, 7}},
			},
			wantReply:  "ok; ignored positions: start 5, done 0, done 7",
			wantFooter: "0 of 2 done",
			wantDesc:   []string{"⏳ Alpha", "⏳ Beta"},
		},
		{
			name: "caps step at 120 runes and status at 300 runes",
			calls: []ChecklistInput{
				{Title: "Run checks", Steps: []string{longStep, "Short"}, Start: 1},
			},
			statusLine: longStatus,
			wantReply:  "ok",
			wantFooter: "0 of 2 done",
			wantDesc:   []string{"⚡ " + strings.Repeat("S", 120), "> " + strings.Repeat("Q", 300)},
			absentDesc: []string{strings.Repeat("S", 121), strings.Repeat("Q", 301)},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runChecklistMutationCase(t, tc)
		})
	}
}

type checklistOutcomeCase struct {
	name        string
	steps       []string
	done        []int
	outcome     ChecklistOutcome
	wantTitle   string
	wantColor   int
	wantFooter  string
	wantContain string
}

func runChecklistOutcomeCase(t *testing.T, tc checklistOutcomeCase) {
	t.Helper()
	spy := newChecklistTransportSpy()
	startedAt := time.Unix(1700000000, 0)
	finishedAt := time.Unix(1700000095, 0)
	var clockCalls atomic.Int32
	opts := append(spy.options(time.Hour), WithChecklistNowFunc(func() time.Time {
		if clockCalls.Add(1) == 1 {
			return startedAt
		}
		return finishedAt
	}))
	var activateCount atomic.Int32
	var u *ChecklistUpdater
	u = NewChecklistUpdater(nil, "chan-1", func() {
		// Calling IsActive inside onActivate verifies onActivate runs outside mu.
		if !u.IsActive() {
			t.Error("expected IsActive() == true inside onActivate")
		}
		activateCount.Add(1)
	}, opts...)

	if _, err := u.Apply(ChecklistInput{Title: "Deploy fix", Steps: tc.steps, Done: tc.done}); err != nil {
		t.Fatalf("Apply error: %v", err)
	}
	u.SetStatusLine("mid-turn note")
	u.FlushAndStop(tc.outcome)

	if activateCount.Load() != 1 {
		t.Errorf("activateCount = %d, want 1", activateCount.Load())
	}
	finalComponents := spy.lastComponents()
	if finalComponents == nil {
		t.Fatal("expected final components to be delivered on FlushAndStop")
	}
	final := extractChecklistCard(t, finalComponents)
	if final.title != tc.wantTitle {
		t.Errorf("final title = %q, want %q", final.title, tc.wantTitle)
	}
	if final.color != tc.wantColor {
		t.Errorf("final color = %#x, want %#x", final.color, tc.wantColor)
	}
	wantFullFooter := fmt.Sprintf("%s · Started <t:%d:R> · Duration 1m 35s", tc.wantFooter, startedAt.Unix())
	if final.footer != wantFullFooter {
		t.Errorf("final footer = %q, want %q", final.footer, wantFullFooter)
	}
	if !strings.Contains(final.desc, tc.wantContain) {
		t.Errorf("final description missing %q: %s", tc.wantContain, final.desc)
	}
	if strings.Contains(final.desc, "mid-turn note") {
		t.Errorf("status line should be cleared on FlushAndStop: %s", final.desc)
	}
	if reply, err := u.Apply(ChecklistInput{Start: 1}); err != nil || !strings.Contains(reply, "finalized") {
		t.Errorf("post-stop Apply = (%q, %v), want finalized", reply, err)
	}
}

func TestChecklistUpdater_LifecycleAndOutcomes(t *testing.T) {
	t.Parallel()

	tests := []checklistOutcomeCase{
		{
			name:        "all steps completed becomes Done",
			steps:       []string{"One", "Two"},
			done:        []int{1, 2},
			outcome:     ChecklistOutcomeCompleted,
			wantTitle:   "✅ Deploy fix",
			wantColor:   0x10B981,
			wantFooter:  "2 of 2 done",
			wantContain: "✅ One",
		},
		{
			name:        "completed outcome with unchecked steps becomes Finished without auto-checking",
			steps:       []string{"One", "Two"},
			done:        []int{1},
			outcome:     ChecklistOutcomeCompleted,
			wantTitle:   "🏁 Deploy fix",
			wantColor:   0xF59E0B,
			wantFooter:  "1 of 2 done",
			wantContain: "⏳ Two",
		},
		{
			name:        "error outcome with unchecked steps becomes Interrupted",
			steps:       []string{"One", "Two"},
			done:        []int{1},
			outcome:     ChecklistOutcomeError,
			wantTitle:   "❌ Deploy fix",
			wantColor:   0xEF4444,
			wantFooter:  "1 of 2 done",
			wantContain: "⏳ Two",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runChecklistOutcomeCase(t, tc)
		})
	}
}

func TestChecklistUpdater_CoalesceAndTransportRecovery(t *testing.T) {
	t.Parallel()

	// 1. Unchanged renders are skipped and 404 on edit recreates via sendFunc.
	spy := newChecklistTransportSpy()
	spy.editErrs = []error{
		&discordgo.RESTError{
			Response: &http.Response{StatusCode: http.StatusNotFound},
			Message:  &discordgo.APIErrorMessage{Code: 10008, Message: "Unknown Message"},
		},
	}

	u := NewChecklistUpdater(nil, "chan-1", nil, spy.options(time.Hour)...)
	// Consume startOnce so this block exercises flushOnce deterministically with a single flusher.
	u.startOnce.Do(func() {})
	if _, err := u.Apply(ChecklistInput{Title: "Run checks", Steps: []string{"Step A", "Step B"}, Start: 1}); err != nil {
		t.Fatalf("Apply 1: %v", err)
	}
	u.flushOnce(false)

	// Repeating an identical Start marks dirty, but flushOnce(false) skips the edit because renderKey is unchanged.
	if _, err := u.Apply(ChecklistInput{Start: 1}); err != nil {
		t.Fatalf("Apply identical Start: %v", err)
	}
	u.flushOnce(false)
	if sentBefore, editedBefore := spy.counts(); sentBefore != 1 || editedBefore != 0 {
		t.Fatalf("expected unchanged render to skip edit, got sent=%d edited=%d", sentBefore, editedBefore)
	}

	// Status-line update triggers the queued 404 edit error and recreates via sendFunc.
	u.SetStatusLine("working")
	u.flushOnce(false)
	if sentAfter404, editedAfter404 := spy.counts(); sentAfter404 != 2 || editedAfter404 != 0 {
		t.Fatalf("expected 404 recreation send, got sent=%d edited=%d", sentAfter404, editedAfter404)
	}

	// Finalize: edits the newly recreated message to Finished.
	u.FlushAndStop(ChecklistOutcomeCompleted)

	sent, edited := spy.counts()
	if sent != 2 || edited != 1 {
		t.Errorf("transport counts sent=%d edited=%d, want sent=2 (initial + 404 recreate) edited=1", sent, edited)
	}

	// 2. Coalesce timer fires for rapid follow-up update, and transient edit error retries on FlushAndStop.
	spyTimer := newChecklistTransportSpy()
	spyTimer.editErrs = []error{errors.New("transient edit error")}
	uTimer := NewChecklistUpdater(nil, "chan-1", nil, spyTimer.options(5*time.Millisecond)...)
	if _, err := uTimer.Apply(ChecklistInput{Title: "Run checks", Steps: []string{"T1", "T2"}}); err != nil {
		t.Fatalf("Apply timer 1: %v", err)
	}
	waitForSpyEvent(t, spyTimer.notifyCh)
	uTimer.SetStatusLine("coalesced update")
	waitForSpyEvent(t, spyTimer.notifyCh)
	uTimer.FlushAndStop(ChecklistOutcomeCompleted)
	if sentTimer, editedTimer := spyTimer.counts(); sentTimer != 1 || editedTimer != 1 {
		t.Errorf("timer counts sent=%d edited=%d, want sent=1 edited=1", sentTimer, editedTimer)
	}

	// 3. Transient send error retries on FlushAndStop; permission error disables.
	spyErr := newChecklistTransportSpy()
	spyErr.sendErrs = []error{errors.New("temporary network error")}
	uErr := NewChecklistUpdater(nil, "chan-1", nil, spyErr.options(time.Hour)...)
	if _, err := uErr.Apply(ChecklistInput{Title: "Run checks", Steps: []string{"A", "B"}}); err != nil {
		t.Fatalf("Apply err case: %v", err)
	}
	waitForSpyEvent(t, spyErr.notifyCh)
	uErr.FlushAndStop(ChecklistOutcomeError)
	if sentErr, editedErr := spyErr.counts(); sentErr != 1 || editedErr != 0 {
		t.Errorf("expected retry send on FlushAndStop to succeed, got sent=%d edited=%d", sentErr, editedErr)
	}

	spyPerm := newChecklistTransportSpy()
	spyPerm.sendErrs = []error{
		&discordgo.RESTError{Response: &http.Response{StatusCode: http.StatusForbidden}},
	}
	uPerm := NewChecklistUpdater(nil, "chan-1", nil, spyPerm.options(time.Hour)...)
	if _, err := uPerm.Apply(ChecklistInput{Title: "Run checks", Steps: []string{"A", "B"}}); err != nil {
		t.Fatalf("Apply perm case: %v", err)
	}
	waitForSpyEvent(t, spyPerm.notifyCh)
	uPerm.FlushAndStop(ChecklistOutcomeError)
	if sentPerm, editedPerm := spyPerm.counts(); sentPerm != 0 || editedPerm != 0 {
		t.Errorf("expected permission error to disable further sends, got sent=%d edited=%d", sentPerm, editedPerm)
	}
}

func TestChecklistUpdater_RedactsSecretsBeforeTruncation(t *testing.T) {
	const testSecret = "secret-token-alpha-beta-gamma-delta-1234567890"
	sanitizer.RegisterSensitiveTokens(testSecret)
	t.Cleanup(sanitizer.ResetSensitiveTokensForTest)

	spy := newChecklistTransportSpy()
	u := NewChecklistUpdater(nil, "chan-1", nil, spy.options(0)...)
	defer u.FlushAndStop(ChecklistOutcomeCompleted)

	titleCrossing80 := strings.Repeat("C", 60) + testSecret
	stepCrossing120 := strings.Repeat("A", 100) + testSecret
	statusCrossing300 := strings.Repeat("B", 280) + testSecret
	if _, err := u.Apply(ChecklistInput{Title: titleCrossing80, Steps: []string{stepCrossing120, "Done"}, Start: 1}); err != nil {
		t.Fatalf("Apply error: %v", err)
	}
	u.SetStatusLine(statusCrossing300)

	u.mu.Lock()
	components, renderKey := u.buildComponentsLocked()
	u.mu.Unlock()
	card := extractChecklistCard(t, components)

	secretPrefix := testSecret[:12]
	if !strings.Contains(card.title, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] in title: %s", card.title)
	}
	if strings.Contains(card.title, secretPrefix) {
		t.Fatalf("secret prefix %q leaked into title: %s", secretPrefix, card.title)
	}
	if !strings.Contains(card.desc, "[REDACTED]") {
		t.Fatalf("expected [REDACTED] in description: %s", card.desc)
	}
	if strings.Contains(card.desc, secretPrefix) {
		t.Fatalf("secret prefix %q leaked into description: %s", secretPrefix, card.desc)
	}
	if !strings.Contains(renderKey, "[REDACTED]") || strings.Contains(renderKey, secretPrefix) {
		t.Fatalf("renderKey did not redact secret cleanly: %q", renderKey)
	}
}

func TestChecklistUpdater_SlowOnActivateFlushAndStopRace(t *testing.T) {
	t.Parallel()

	spy := newChecklistTransportSpy()
	activateEntered := make(chan struct{})
	activateRelease := make(chan struct{})
	var releaseOnce sync.Once
	releaseActivate := func() { releaseOnce.Do(func() { close(activateRelease) }) }
	t.Cleanup(releaseActivate)

	u := NewChecklistUpdater(nil, "chan-1", func() {
		close(activateEntered)
		<-activateRelease
	}, spy.options(0)...)

	applyDone := make(chan struct{})
	go func() {
		defer close(applyDone)
		if _, err := u.Apply(ChecklistInput{Title: "Run checks", Steps: []string{"Step 1", "Step 2"}, Start: 1}); err != nil {
			t.Errorf("Apply error: %v", err)
		}
	}()

	<-activateEntered
	// Prove runLoop is already active while onActivate is blocked (startOnce runs inside mu).
	u.SetStatusLine("while activating")
	waitForSpyEvent(t, spy.notifyCh)

	u.FlushAndStop(ChecklistOutcomeCompleted)
	releaseActivate()
	<-applyDone

	sent, edited := spy.counts()
	if sent != 1 || edited != 1 {
		t.Errorf("expected 1 send and 1 final edit, got sent=%d edited=%d", sent, edited)
	}
	final := spy.lastComponents()
	if final == nil || extractChecklistCard(t, final).title != "🏁 Run checks" {
		t.Errorf("expected final components with title 🏁 Run checks, got %+v", final)
	}
}

func TestChecklistUpdater_ConcurrentApplyFlushAndStopRace(t *testing.T) {
	t.Parallel()

	for range 50 {
		spy := newChecklistTransportSpy()
		u := NewChecklistUpdater(nil, "chan-1", nil, spy.options(0)...)

		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			if _, err := u.Apply(ChecklistInput{Title: "Run checks", Steps: []string{"Step 1", "Step 2"}, Start: 1}); err != nil {
				t.Errorf("Apply error: %v", err)
			}
		}()
		go func() {
			defer wg.Done()
			<-start
			u.FlushAndStop(ChecklistOutcomeCompleted)
		}()
		close(start)
		wg.Wait()

		sent, edited := spy.counts()
		if u.IsActive() {
			if sent != 1 || edited > 1 {
				t.Fatalf("unexpected transport counts when Apply won: sent=%d edited=%d", sent, edited)
			}
			final := spy.lastComponents()
			if final == nil || extractChecklistCard(t, final).title != "🏁 Run checks" {
				t.Fatalf("expected final components with title 🏁 Run checks, got %+v", final)
			}
		} else if sent != 0 || edited != 0 {
			t.Fatalf("expected 0 transport calls when FlushAndStop won before activation, got sent=%d edited=%d", sent, edited)
		}
	}
}

func TestChecklistUpdater_FallbackStatusLine(t *testing.T) {
	t.Parallel()

	var nilUpdater *ChecklistUpdater
	nilUpdater.SetFallbackStatusLine("ignored")

	spy := newChecklistTransportSpy()
	u := NewChecklistUpdater(nil, "chan-1", nil, spy.options(0)...)
	defer u.FlushAndStop(ChecklistOutcomeCompleted)

	// Ignored before activation.
	u.SetFallbackStatusLine("⚡ Reading `a.go`...")

	if _, err := u.Apply(ChecklistInput{Title: "Run checks", Steps: []string{"Step 1", "Step 2"}, Start: 1}); err != nil {
		t.Fatalf("Apply error: %v", err)
	}
	waitForSpyEvent(t, spy.notifyCh)
	if got := spy.lastComponents(); got == nil || strings.Contains(extractChecklistCard(t, got).desc, "Reading `a.go`") {
		t.Fatalf("expected pre-activation fallback line to be ignored, got %+v", got)
	}

	// Fallback renders when prose statusLine is empty.
	u.SetFallbackStatusLine("⚡ Editing `app.go`...")
	waitForSpyEvent(t, spy.notifyCh)
	if got := spy.lastComponents(); got == nil || !strings.Contains(extractChecklistCard(t, got).desc, "> ⚡ Editing `app.go`...") {
		t.Fatalf("expected fallback status line in card, got %+v", got)
	}

	// Mid-turn prose takes precedence over fallback and collapses newlines inside blockquote.
	u.SetStatusLine("Updating\n\nhandler   wiring")
	waitForSpyEvent(t, spy.notifyCh)
	if got := spy.lastComponents(); got == nil || !strings.Contains(extractChecklistCard(t, got).desc, "> Updating handler wiring") || strings.Contains(extractChecklistCard(t, got).desc, "Editing `app.go`") {
		t.Fatalf("expected collapsed prose status line to override fallback, got %+v", got)
	}

	// Clearing prose falls back to fallbackStatusLine.
	u.SetStatusLine("")
	waitForSpyEvent(t, spy.notifyCh)
	if got := spy.lastComponents(); got == nil || !strings.Contains(extractChecklistCard(t, got).desc, "> ⚡ Editing `app.go`...") {
		t.Fatalf("expected fallback status line after clearing prose, got %+v", got)
	}

	// Completing all steps clears both statusLine and fallbackStatusLine.
	u.SetStatusLine("Finishing up")
	waitForSpyEvent(t, spy.notifyCh)
	if _, err := u.Apply(ChecklistInput{Done: []int{1, 2}}); err != nil {
		t.Fatalf("Apply done error: %v", err)
	}
	waitForSpyEvent(t, spy.notifyCh)
	if got := spy.lastComponents(); got == nil || strings.Contains(extractChecklistCard(t, got).desc, "\n> ") {
		t.Fatalf("expected status lines cleared when all steps completed, got %+v", got)
	}
	u.mu.Lock()
	if u.statusLine != "" || u.fallbackStatusLine != "" {
		t.Fatalf("expected both statusLine and fallbackStatusLine cleared, got %q / %q", u.statusLine, u.fallbackStatusLine)
	}
	u.mu.Unlock()
}

type checklistWiringLease struct {
	registry   *runner.ActiveTurnRegistry
	daemonID   string
	sawHandler bool
	applyReply string
}

func (*checklistWiringLease) SessionID() string         { return "sess-1" }
func (*checklistWiringLease) PreviousSessionID() string { return "" }
func (*checklistWiringLease) IsCold() bool              { return false }
func (*checklistWiringLease) IsEphemeral() bool         { return false }
func (*checklistWiringLease) TurnCount() int            { return 1 }
func (*checklistWiringLease) MarkDirty()                {}
func (*checklistWiringLease) Release() error            { return nil }

func (l *checklistWiringLease) Execute(_ context.Context, turn *runner.TurnContext) (*runner.TurnResult, error) {
	h := l.registry.ChecklistHandler(l.daemonID)
	l.sawHandler = h != nil
	if h != nil {
		reply, err := h.HandleChecklist(runner.ChecklistInput{Title: "Run checks", Steps: []string{"Step 1", "Step 2"}, Start: 1})
		if err != nil {
			return nil, err
		}
		l.applyReply = reply
	}
	if turn != nil && turn.Sink != nil {
		turn.Sink.OnTextDelta("done")
		turn.Sink.OnResult(&runner.TurnResult{Response: "done", ConversationID: "sess-1"})
	}
	return &runner.TurnResult{Response: "done", ConversationID: "sess-1"}, nil
}

func TestExecuteLeaseAttemptCtx_ChecklistWiring(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name            string
		noProgressCards bool
		burst           []db.Message
		dispatch        *db.Dispatch
		wantHandler     bool
		wantReply       string
	}{
		{
			name:        "enabled discord turn wires checklist handler and stops status updater",
			burst:       []db.Message{{ID: "m1", AuthorID: "user-1", Content: "hi"}},
			wantHandler: true,
			wantReply:   "ok",
		},
		{
			name:            "suppressed channel skips checklist handler",
			noProgressCards: true,
			burst:           []db.Message{{ID: "m2", AuthorID: "user-1", Content: "hi"}},
			wantHandler:     false,
		},
		{
			name:        "http client burst skips checklist handler",
			burst:       []db.Message{{ID: "m3", AuthorID: httpClientAuthorID, Content: "hi"}},
			wantHandler: false,
		},
		{
			name:        "dispatch turn skips checklist handler",
			dispatch:    &db.Dispatch{ID: "disp-1"},
			wantHandler: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			registry := runner.NewActiveTurnRegistry()
			daemonID := "daemon-checklist-test"
			registry.Set(runner.ActiveTurn{DaemonID: daemonID, TurnID: "turn-1"}, trace.SpanContext{})

			pool := NewWorkerPool(WorkerPoolConfig{
				ActiveTurns: registry,
			})
			statusUpdater := NewStatusUpdater(nil, "thread-1", true, func(u *StatusUpdater) {
				u.sendFunc = func(_, _ string) (string, error) { return "status-msg-1", nil }
				u.editFunc = func(_, _, _ string) error { return nil }
				u.deleteFunc = func(_, _ string) error { return nil }
			})
			defer statusUpdater.Stop()

			lease := &checklistWiringLease{registry: registry, daemonID: daemonID}
			te := &turnExecution{
				pool:             pool,
				threadID:         "thread-1",
				burst:            tc.burst,
				dispatch:         tc.dispatch,
				policy:           config.ChannelPolicy{NoProgressCards: tc.noProgressCards},
				lease:            lease,
				activeTurnDaemon: daemonID,
				statusUpdater:    statusUpdater,
			}

			_, _, _, execErr := te.executeLeaseAttemptCtx(context.Background(), "test-model", "prompt")
			if execErr != nil {
				t.Fatalf("executeLeaseAttemptCtx error = %v", execErr)
			}
			defer te.stopIndicators()

			if lease.sawHandler != tc.wantHandler {
				t.Errorf("sawHandler = %v, want %v", lease.sawHandler, tc.wantHandler)
			}
			if lease.applyReply != tc.wantReply {
				t.Errorf("applyReply = %q, want %q", lease.applyReply, tc.wantReply)
			}
			if gotAfter := registry.ChecklistHandler(daemonID); gotAfter != nil {
				t.Errorf("expected ChecklistHandler cleared after attempt exit, got %v", gotAfter)
			}
			if tc.wantHandler {
				if te.checklistUpdater == nil || !te.checklistUpdater.IsActive() {
					t.Fatalf("expected active checklistUpdater on enabled turn")
				}
				statusUpdater.mu.Lock()
				disabled := statusUpdater.disabled
				statusUpdater.mu.Unlock()
				if !disabled {
					t.Errorf("expected StatusUpdater to be disabled/deleted on checklist activation")
				}
			} else if te.checklistUpdater != nil {
				t.Errorf("expected nil checklistUpdater when suppressed, got %v", te.checklistUpdater)
			}
		})
	}
}

func TestChecklistUpdater_PauseAndRestoreAcrossAttempts(t *testing.T) {
	t.Parallel()

	spy1 := newChecklistTransportSpy()
	startedAt := time.Unix(1700000000, 0)
	opts1 := append(spy1.options(0), WithChecklistNowFunc(func() time.Time { return startedAt }))
	u1 := NewChecklistUpdater(nil, "chan-1", nil, opts1...)
	if _, err := u1.Apply(ChecklistInput{Title: "Sync state", Steps: []string{"Step 1", "Step 2"}, Start: 1}); err != nil {
		t.Fatalf("Apply error: %v", err)
	}
	waitForSpyEvent(t, spy1.notifyCh)

	snap := u1.StopWithoutFinalize()
	if snap == nil || len(snap.Items) != 2 || snap.MessageID == "" || snap.Title != "Sync state" {
		t.Fatalf("expected non-empty snapshot with title and message ID, got %+v", snap)
	}
	if !snap.StartedAt.Equal(startedAt) {
		t.Fatalf("snapshot StartedAt = %v, want %v", snap.StartedAt, startedAt)
	}
	if got := spy1.lastComponents(); got == nil || extractChecklistCard(t, got).title != "⚡ Sync state" {
		t.Fatalf("expected paused card title ⚡ Sync state, got %+v", got)
	}

	// Next attempt restores snapshot and edits the same message on done without needing steps again.
	var editedIDs []string
	var sentCount int
	var mu sync.Mutex
	u2 := NewChecklistUpdater(nil, "chan-1", nil,
		WithChecklistCoalesceDelay(0),
		WithChecklistSnapshot(snap),
		WithChecklistNowFunc(func() time.Time { return startedAt.Add(65 * time.Second) }),
		WithChecklistSendFunc(func(_ string, _ []discordgo.MessageComponent) (string, error) {
			mu.Lock()
			sentCount++
			mu.Unlock()
			return "unexpected-new-msg", nil
		}),
		WithChecklistEditFunc(func(_, msgID string, _ []discordgo.MessageComponent) error {
			mu.Lock()
			editedIDs = append(editedIDs, msgID)
			mu.Unlock()
			return nil
		}),
	)
	if reply, err := u2.Apply(ChecklistInput{Done: []int{1, 2}}); err != nil || reply != "ok" {
		t.Fatalf("resumed Apply(Done) = (%q, %v), want (ok, nil)", reply, err)
	}
	if gotSnap := u2.Snapshot(); gotSnap == nil || !gotSnap.StartedAt.Equal(startedAt) {
		t.Fatalf("restored Snapshot().StartedAt = %v, want %v", gotSnap, startedAt)
	}
	u2.FlushAndStop(ChecklistOutcomeCompleted)

	mu.Lock()
	defer mu.Unlock()
	if sentCount != 0 {
		t.Errorf("expected 0 new sends on restored checklist, got %d", sentCount)
	}
	if len(editedIDs) == 0 || editedIDs[0] != snap.MessageID {
		t.Errorf("expected edits on %q, got %v", snap.MessageID, editedIDs)
	}
}

type recordedDiscordEdit struct {
	method string
	path   string
	flags  discordgo.MessageFlags
	titles []string
}

func newRecordingDiscordSession(t *testing.T) (*discordgo.Session, *[]recordedDiscordEdit, *sync.Mutex) {
	t.Helper()
	var mu sync.Mutex
	var reqs []recordedDiscordEdit
	sess, err := discordgo.New("Bot test-token")
	if err != nil {
		t.Fatalf("discordgo.New: %v", err)
	}
	sess.Client = &http.Client{
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			bodyBytes, readErr := io.ReadAll(r.Body)
			if readErr != nil {
				return nil, readErr
			}
			var payload struct {
				Flags      discordgo.MessageFlags `json:"flags"`
				Components []struct {
					Type       int `json:"type"`
					Components []struct {
						Type    int    `json:"type"`
						Content string `json:"content"`
					} `json:"components"`
				} `json:"components"`
			}
			if err := json.Unmarshal(bodyBytes, &payload); err != nil {
				return nil, err
			}
			var titles []string
			for _, c := range payload.Components {
				if len(c.Components) > 0 {
					titles = append(titles, strings.TrimPrefix(c.Components[0].Content, "### "))
				}
			}
			mu.Lock()
			reqs = append(reqs, recordedDiscordEdit{
				method: r.Method,
				path:   r.URL.Path,
				flags:  payload.Flags,
				titles: titles,
			})
			mu.Unlock()
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(`{"id":"msg-carried-1"}`)),
			}, nil
		}),
	}
	return sess, &reqs, &mu
}

func assertSingleInterruptedEdit(t *testing.T, mu *sync.Mutex, reqs *[]recordedDiscordEdit, threadID, msgID string) {
	t.Helper()
	mu.Lock()
	defer mu.Unlock()
	if len(*reqs) != 1 {
		t.Fatalf("expected 1 Discord HTTP request, got %d: %+v", len(*reqs), *reqs)
	}
	req := (*reqs)[0]
	wantPathSuffix := "/channels/" + threadID + "/messages/" + msgID
	if req.method != http.MethodPatch || !strings.HasSuffix(req.path, wantPathSuffix) {
		t.Fatalf("unexpected request %s %s, want PATCH *%s", req.method, req.path, wantPathSuffix)
	}
	if req.flags&discordgo.MessageFlagsIsComponentsV2 == 0 {
		t.Fatalf("expected MessageFlagsIsComponentsV2 on edit, got flags=%d", req.flags)
	}
	if len(req.titles) != 1 || req.titles[0] != "❌ Interrupted" {
		t.Fatalf("expected single card title ❌ Interrupted, got %+v", req.titles)
	}
}

func TestTurnExecution_CarriedChecklistAcrossLeaseFailureAndTerminalExit(t *testing.T) {
	t.Parallel()

	snap := &ChecklistSnapshot{
		MessageID: "msg-carried-1",
		Items: []ChecklistItem{
			{Subject: "Step 1", Status: ChecklistStatusInProgress},
			{Subject: "Step 2", Status: ChecklistStatusPending},
		},
	}

	// Transient lease failure before updater creation: pauseChecklist preserves snapshot and stopIndicators makes no requests.
	sessRetry, reqsRetry, muRetry := newRecordingDiscordSession(t)
	teRetry := &turnExecution{
		pool:              NewWorkerPool(WorkerPoolConfig{DiscordSession: sessRetry}),
		threadID:          "thread-1",
		checklistSnapshot: snap,
	}
	carried := teRetry.pauseChecklist()
	if carried == nil || carried.MessageID != "msg-carried-1" || len(carried.Items) != 2 {
		t.Fatalf("pauseChecklist() = %+v, want carried snapshot", carried)
	}
	teRetry.stopIndicators()
	muRetry.Lock()
	if len(*reqsRetry) != 0 {
		t.Fatalf("expected 0 Discord requests after pauseChecklist + stopIndicators, got %+v", *reqsRetry)
	}
	muRetry.Unlock()

	// Snapshot-only turnExecution: stopIndicators finalizes the carried card as Interrupted via DiscordSession.
	sessStop, reqsStop, muStop := newRecordingDiscordSession(t)
	teSnapOnly := &turnExecution{
		pool:              NewWorkerPool(WorkerPoolConfig{DiscordSession: sessStop}),
		threadID:          "thread-1",
		checklistSnapshot: carried,
	}
	teSnapOnly.stopIndicators()
	assertSingleInterruptedEdit(t, muStop, reqsStop, "thread-1", "msg-carried-1")

	// FinalizeChecklistError marks a carried snapshot as Interrupted via DiscordSession.
	sessFin, reqsFin, muFin := newRecordingDiscordSession(t)
	NewWorkerPool(WorkerPoolConfig{DiscordSession: sessFin}).FinalizeChecklistError("thread-1", carried)
	assertSingleInterruptedEdit(t, muFin, reqsFin, "thread-1", "msg-carried-1")
}

func TestChecklistUpdater_CustomTitle(t *testing.T) {
	t.Parallel()

	t.Run("preserves title across follow-up calls and allows re-titling mid-turn", func(t *testing.T) {
		t.Parallel()
		spy := newChecklistTransportSpy()
		u := NewChecklistUpdater(nil, "chan-1", nil, spy.options(time.Hour)...)
		defer u.FlushAndStop(ChecklistOutcomeCompleted)

		if _, err := u.Apply(ChecklistInput{Title: "Initial title", Steps: []string{"One", "Two"}}); err != nil {
			t.Fatalf("Apply error: %v", err)
		}
		if _, err := u.Apply(ChecklistInput{Start: 1}); err != nil {
			t.Fatalf("Apply(Start) error: %v", err)
		}
		u.mu.Lock()
		comps1, renderKey1 := u.buildComponentsLocked()
		u.mu.Unlock()
		if !strings.Contains(renderKey1, "Initial title") {
			t.Errorf("renderKey1 %q missing Initial title", renderKey1)
		}
		if got := extractChecklistCard(t, comps1).title; got != "⚡ Initial title" {
			t.Errorf("title after Start = %q, want ⚡ Initial title", got)
		}

		if _, err := u.Apply(ChecklistInput{Title: "Updated   title", Done: []int{1, 2}}); err != nil {
			t.Fatalf("Apply(re-title) error: %v", err)
		}
		u.FlushAndStop(ChecklistOutcomeCompleted)
		if got := extractChecklistCard(t, spy.lastComponents()).title; got != "✅ Updated title" {
			t.Errorf("final title after re-title = %q, want ✅ Updated title", got)
		}
	})

	t.Run("caps title at 80 runes", func(t *testing.T) {
		t.Parallel()
		spy := newChecklistTransportSpy()
		u := NewChecklistUpdater(nil, "chan-1", nil, spy.options(time.Hour)...)
		defer u.FlushAndStop(ChecklistOutcomeCompleted)

		longTitle := strings.Repeat("T", 95)
		if _, err := u.Apply(ChecklistInput{Title: longTitle, Steps: []string{"One", "Two"}}); err != nil {
			t.Fatalf("Apply error: %v", err)
		}
		u.mu.Lock()
		comps, renderKey := u.buildComponentsLocked()
		u.mu.Unlock()
		want := "⚡ " + strings.Repeat("T", MaxChecklistTitleRunes)
		if !strings.Contains(renderKey, want) {
			t.Errorf("renderKey %q missing capped title %q", renderKey, want)
		}
		if got := extractChecklistCard(t, comps).title; got != want {
			t.Errorf("capped title = %q (len=%d), want %q", got, len([]rune(got)), want)
		}
	})

	t.Run("legacy snapshot without title falls back to state label", func(t *testing.T) {
		t.Parallel()
		spy := newChecklistTransportSpy()
		u := NewChecklistUpdater(nil, "chan-1", nil, append(spy.options(time.Hour), WithChecklistSnapshot(&ChecklistSnapshot{
			MessageID: "msg-legacy",
			Items: []ChecklistItem{
				{Subject: "One", Status: ChecklistStatusInProgress},
				{Subject: "Two", Status: ChecklistStatusPending},
			},
		}))...)
		defer u.FlushAndStop(ChecklistOutcomeError)
		u.mu.Lock()
		comps, renderKey := u.buildComponentsLocked()
		u.mu.Unlock()
		if !strings.Contains(renderKey, "⚡ Working...") {
			t.Errorf("renderKey %q missing fallback title", renderKey)
		}
		if got := extractChecklistCard(t, comps).title; got != "⚡ Working..." {
			t.Errorf("legacy active title = %q, want ⚡ Working...", got)
		}
	})
}

func TestChecklistUpdater_RejectsTitlelessReplacement(t *testing.T) {
	t.Parallel()
	spy := newChecklistTransportSpy()
	u := NewChecklistUpdater(nil, "chan-1", nil, spy.options(time.Hour)...)
	defer u.FlushAndStop(ChecklistOutcomeCompleted)

	if _, err := u.Apply(ChecklistInput{Title: "Original title", Steps: []string{"One", "Two"}}); err != nil {
		t.Fatalf("Apply error: %v", err)
	}
	reply, err := u.Apply(ChecklistInput{Steps: []string{"Three", "Four"}})
	if err != nil {
		t.Fatalf("Apply(replacement) error: %v", err)
	}
	if !strings.Contains(reply, "title is required") {
		t.Errorf("Apply(replacement) reply = %q, want title is required", reply)
	}
	snap := u.Snapshot()
	if snap == nil || len(snap.Items) != 2 || snap.Items[0].Subject != "One" || snap.Items[1].Subject != "Two" {
		t.Errorf("existing items mutated after rejected replacement: %+v", snap)
	}
}

func TestChecklistUpdater_HandoffAndDetach_Inactive(t *testing.T) {
	t.Parallel()

	spy := newChecklistTransportSpy()
	inactive := NewChecklistUpdater(nil, "chan-1", nil, spy.options(0)...)
	defer inactive.FlushAndStop(ChecklistOutcomeCompleted)
	if inactive.HandoffSnapshot(context.Background()) != nil {
		t.Fatal("inactive HandoffSnapshot() != nil")
	}
	if inactive.Detach() {
		t.Fatal("inactive Detach() = true, want false")
	}
	if inactive.AbortHandoff() {
		t.Fatal("inactive AbortHandoff() = true, want false")
	}
}

func TestChecklistUpdater_HandoffAndDetach_SyncFlushAndNoOps(t *testing.T) {
	t.Parallel()

	startedAt := time.Unix(1700000100, 0).UTC()
	var sendCalls atomic.Int32
	var editCalls atomic.Int32
	// Seed via WithChecklistSnapshot with empty MessageID so runLoop starts without marking dirty
	// or triggering a send; only HandoffSnapshot can perform the initial send.
	u := NewChecklistUpdater(nil, "chan-handoff", nil,
		WithChecklistCoalesceDelay(time.Hour),
		WithChecklistNowFunc(func() time.Time { return startedAt }),
		WithChecklistSnapshot(&ChecklistSnapshot{
			Title: "Prep build",
			Items: []ChecklistItem{
				{Subject: "Inspect code", Status: ChecklistStatusInProgress},
				{Subject: "Write plan", Status: ChecklistStatusPending},
			},
			StartedAt: startedAt,
		}),
		WithChecklistSendFunc(func(_ string, _ []discordgo.MessageComponent) (string, error) {
			sendCalls.Add(1)
			return "msg-handoff-1", nil
		}),
		WithChecklistEditFunc(func(_, _ string, _ []discordgo.MessageComponent) error {
			editCalls.Add(1)
			return nil
		}),
	)

	snap := u.HandoffSnapshot(context.Background())
	if snap == nil {
		t.Fatal("expected non-nil HandoffSnapshot")
	}
	if got := sendCalls.Load(); got != 1 {
		t.Fatalf("sendCalls = %d, want exactly 1 from HandoffSnapshot", got)
	}
	if snap.ChannelID != "chan-handoff" || snap.MessageID != "msg-handoff-1" {
		t.Errorf("ChannelID/MessageID = (%q, %q), want (chan-handoff, msg-handoff-1)", snap.ChannelID, snap.MessageID)
	}
	if snap.Title != "Prep build" || len(snap.Items) != 2 || !snap.StartedAt.Equal(startedAt) {
		t.Errorf("unexpected snapshot: %+v", snap)
	}

	sendsBefore := sendCalls.Load()
	editsBefore := editCalls.Load()

	// Detach is idempotent and leaves the Discord message untouched.
	if !u.Detach() {
		t.Fatal("first Detach() = false, want true")
	}
	if u.Detach() {
		t.Fatal("second Detach() = true, want false")
	}
	if u.HandoffSnapshot(context.Background()) != nil {
		t.Fatal("HandoffSnapshot() after Detach() != nil")
	}
	if u.AbortHandoff() {
		t.Fatal("AbortHandoff() after Detach() = true, want false")
	}

	// Subsequent lifecycle and mutation calls must be strict no-ops.
	if reply, err := u.Apply(ChecklistInput{Done: []int{1}}); err != nil || reply != "checklist already finalized" {
		t.Errorf("Apply after Detach = (%q, %v), want (checklist already finalized, nil)", reply, err)
	}
	u.SetStatusLine("should be ignored")
	u.SetFallbackStatusLine("should also be ignored")
	if got := u.StopWithoutFinalize(); got != nil {
		t.Errorf("StopWithoutFinalize after Detach = %+v, want nil", got)
	}
	u.FlushAndStop(ChecklistOutcomeCompleted)

	if sendCalls.Load() != sendsBefore {
		t.Errorf("sendCalls changed after Detach: %d -> %d", sendsBefore, sendCalls.Load())
	}
	if editCalls.Load() != editsBefore {
		t.Errorf("editCalls changed after Detach: %d -> %d", editsBefore, editCalls.Load())
	}
}

func TestChecklistUpdater_HandoffSnapshot_SerializesWithInFlightSend(t *testing.T) {
	t.Parallel()

	sendEntered := make(chan struct{})
	releaseSend := make(chan struct{})
	secondSendStarted := make(chan struct{}, 1)
	var sendCalls atomic.Int32
	u := NewChecklistUpdater(nil, "chan-1", nil,
		WithChecklistCoalesceDelay(0),
		WithChecklistSendFunc(func(_ string, _ []discordgo.MessageComponent) (string, error) {
			if sendCalls.Add(1) == 1 {
				close(sendEntered)
				<-releaseSend
			} else {
				select {
				case secondSendStarted <- struct{}{}:
				default:
				}
			}
			return "msg-inflight-1", nil
		}),
		WithChecklistEditFunc(func(_, _ string, _ []discordgo.MessageComponent) error { return nil }),
	)
	defer u.Detach()

	if _, err := u.Apply(ChecklistInput{Title: "Slow send", Steps: []string{"Step 1", "Step 2"}, Start: 1}); err != nil {
		t.Fatalf("Apply error: %v", err)
	}
	<-sendEntered

	snapCh := make(chan *ChecklistSnapshot, 1)
	go func() {
		snapCh <- u.HandoffSnapshot(context.Background())
	}()
	select {
	case <-secondSendStarted:
		t.Fatal("HandoffSnapshot started a duplicate send while first send was in flight")
	case unexpected := <-snapCh:
		t.Fatalf("HandoffSnapshot returned before in-flight send completed: %+v", unexpected)
	case <-time.After(30 * time.Millisecond):
	}
	close(releaseSend)

	snap := <-snapCh
	if snap == nil || snap.MessageID != "msg-inflight-1" {
		t.Fatalf("HandoffSnapshot = %+v, want MessageID msg-inflight-1", snap)
	}
	if got := sendCalls.Load(); got != 1 {
		t.Errorf("sendCalls = %d, want 1 (serialized with in-flight send)", got)
	}
}

func TestChecklistUpdater_HandoffSnapshot_CancelledContextDoesNotPause(t *testing.T) {
	t.Parallel()

	sendEntered := make(chan struct{})
	releaseSend := make(chan struct{})
	var editCalls atomic.Int32
	var lastEditedTitle string
	var mu sync.Mutex
	u := NewChecklistUpdater(nil, "chan-1", nil,
		WithChecklistCoalesceDelay(0),
		WithChecklistSendFunc(func(_ string, _ []discordgo.MessageComponent) (string, error) {
			close(sendEntered)
			<-releaseSend
			return "msg-timeout-1", nil
		}),
		WithChecklistEditFunc(func(_, _ string, comps []discordgo.MessageComponent) error {
			editCalls.Add(1)
			mu.Lock()
			lastEditedTitle = extractChecklistCard(t, comps).title
			mu.Unlock()
			return nil
		}),
	)

	if _, err := u.Apply(ChecklistInput{Title: "Timed out handoff", Steps: []string{"Step 1", "Step 2"}, Start: 1}); err != nil {
		t.Fatalf("Apply error: %v", err)
	}
	<-sendEntered

	ctx, cancel := context.WithCancel(context.Background())
	snapCh := make(chan *ChecklistSnapshot, 1)
	go func() {
		snapCh <- u.HandoffSnapshot(ctx)
	}()
	cancel()

	if snap := <-snapCh; snap != nil {
		t.Fatalf("expected nil HandoffSnapshot after ctx cancel, got %+v", snap)
	}
	close(releaseSend)

	// Because the claim timed out/cancelled, the updater must NOT be paused and must still finalize.
	if _, err := u.Apply(ChecklistInput{Done: []int{1, 2}}); err != nil {
		t.Fatalf("Apply after cancelled handoff error: %v", err)
	}
	u.FlushAndStop(ChecklistOutcomeCompleted)
	if editCalls.Load() == 0 {
		t.Fatal("expected subsequent edits/finalization after cancelled HandoffSnapshot")
	}
	mu.Lock()
	defer mu.Unlock()
	if lastEditedTitle != "✅ Timed out handoff" {
		t.Errorf("finalized title = %q, want ✅ Timed out handoff", lastEditedTitle)
	}
}

func TestChecklistUpdater_HandoffPauseAbortAndUnknownFinalize(t *testing.T) {
	t.Parallel()

	t.Run("pauses writes until AbortHandoff resumes and flushes", func(t *testing.T) {
		t.Parallel()
		spy := newChecklistTransportSpy()
		u := NewChecklistUpdater(nil, "chan-1", nil, spy.options(0)...)
		if _, err := u.Apply(ChecklistInput{Title: "Pause test", Steps: []string{"Step 1", "Step 2"}, Start: 1}); err != nil {
			t.Fatalf("Apply error: %v", err)
		}
		waitForSpyEvent(t, spy.notifyCh)

		if snap := u.HandoffSnapshot(context.Background()); snap == nil || snap.MessageID == "" {
			t.Fatalf("expected active handoff snapshot, got %+v", snap)
		}
		sendsBefore, editsBefore := spy.counts()

		// While paused, updates accumulate in memory without hitting Discord even on forced flush.
		u.SetStatusLine("Running enqueue")
		if _, err := u.Apply(ChecklistInput{Done: []int{1}}); err != nil {
			t.Fatalf("Apply while paused error: %v", err)
		}
		u.flushOnce(true)
		sendsMid, editsMid := spy.counts()
		if sendsMid != sendsBefore || editsMid != editsBefore {
			t.Fatalf("writes occurred while handoffPaused: sends %d->%d, edits %d->%d", sendsBefore, sendsMid, editsBefore, editsMid)
		}

		// Aborting resumes writes and flushes accumulated state, allowing finalization.
		if !u.AbortHandoff() {
			t.Fatal("AbortHandoff() = false, want true")
		}
		waitForSpyEvent(t, spy.notifyCh)
		u.FlushAndStop(ChecklistOutcomeCompleted)
		if got := extractChecklistCard(t, spy.lastComponents()).title; got != "🏁 Pause test" {
			t.Errorf("finalized title after AbortHandoff = %q, want 🏁 Pause test", got)
		}
	})

	t.Run("FlushAndStop while handoffPaused leaves Discord card untouched", func(t *testing.T) {
		t.Parallel()
		spy := newChecklistTransportSpy()
		u := NewChecklistUpdater(nil, "chan-1", nil, spy.options(0)...)
		if _, err := u.Apply(ChecklistInput{Title: "Unknown acceptance", Steps: []string{"Step 1", "Step 2"}, Start: 1}); err != nil {
			t.Fatalf("Apply error: %v", err)
		}
		waitForSpyEvent(t, spy.notifyCh)

		if snap := u.HandoffSnapshot(context.Background()); snap == nil || snap.MessageID == "" {
			t.Fatalf("expected active handoff snapshot, got %+v", snap)
		}
		sendsBefore, editsBefore := spy.counts()

		u.FlushAndStop(ChecklistOutcomeCompleted)
		sendsAfter, editsAfter := spy.counts()
		if sendsAfter != sendsBefore || editsAfter != editsBefore {
			t.Errorf("FlushAndStop while handoffPaused mutated Discord: sends %d->%d, edits %d->%d", sendsBefore, sendsAfter, editsBefore, editsAfter)
		}
	})
}

func TestChecklistHandlerAdapter_Handoff(t *testing.T) {
	t.Parallel()

	spy := newChecklistTransportSpy()
	u := NewChecklistUpdater(nil, "chan-adapter", nil, spy.options(0)...)
	adapter := checklistHandlerAdapter{updater: u}

	if _, ok := adapter.HandoffChecklist(context.Background()); ok {
		t.Fatal("inactive adapter.HandoffChecklist() = true, want false")
	}
	if _, err := adapter.HandleChecklist(ChecklistInput{Title: "Adapter", Steps: []string{"One", "Two"}, Start: 1}); err != nil {
		t.Fatalf("HandleChecklist error: %v", err)
	}
	waitForSpyEvent(t, spy.notifyCh)

	snap, ok := adapter.HandoffChecklist(context.Background())
	if !ok || snap.ChannelID != "chan-adapter" || snap.MessageID == "" || len(snap.Items) != 2 {
		t.Fatalf("adapter.HandoffChecklist() = (%+v, %v), want active snapshot", snap, ok)
	}
	if !adapter.AbortChecklistHandoff() {
		t.Fatal("adapter.AbortChecklistHandoff() = false, want true")
	}
	if _, ok := adapter.HandoffChecklist(context.Background()); !ok {
		t.Fatal("re-claimed adapter.HandoffChecklist() = false, want true")
	}
	if !adapter.DetachChecklist() {
		t.Fatal("adapter.DetachChecklist() = false, want true")
	}
	if adapter.DetachChecklist() {
		t.Fatal("second adapter.DetachChecklist() = true, want false")
	}
}
