package cards

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/cardwire"
)

func TestSQLStore_StepWriteConflictGuards(t *testing.T) {
	t.Parallel()
	store := newTestCardStore(t)
	ctx := context.Background()

	_, err := store.UpsertCard(ctx, "build:guard-1", cardwire.UpsertCardRequest{
		Agent:     "aerial",
		ChannelID: "ch-1",
		Header:    "### Build",
		Steps: []cardwire.UpsertCardStep{
			{
				StepKey:   "chunk:c1",
				Position:  1000,
				Stage:     cardwire.CardStageInProgress,
				Label:     "Chunk 1",
				ProseLine: "Running tests",
				ToolLine:  "⚡ Executing `go test`...",
			},
		},
	})
	require.NoError(t, err, "UpsertCard")

	// 1. Step upsert transitioning to terminal done clears prose_line/tool_line.
	_, err = store.UpsertCard(ctx, "build:guard-1", cardwire.UpsertCardRequest{
		Agent:     "aerial",
		ChannelID: "ch-1",
		Header:    "### Build",
		Steps: []cardwire.UpsertCardStep{
			{
				StepKey:   "chunk:c1",
				Position:  1000,
				Stage:     cardwire.CardStageDone,
				Label:     "Chunk 1",
				ProseLine: "should be cleared",
				ToolLine:  "should be cleared",
			},
		},
	})
	require.NoError(t, err, "UpsertCard step done")
	got, err := store.GetCardWithSteps(ctx, "build:guard-1")
	require.NoError(t, err, "GetCardWithSteps after done")
	require.Equal(t, "", got.Steps[0].ProseLine, "expected cleared lines on done, got prose")
	require.Equal(t, "", got.Steps[0].ToolLine, "expected cleared lines on done, got prose")

	// 2. Late PATCH after terminal done ignores prose_line/tool_line updates.
	lateProse := "Late prose update"
	lateTool := "⚡ Late tool..."
	_, err = store.PatchStep(ctx, "build:guard-1", "chunk:c1", cardwire.PatchCardStepRequest{
		ProseLine: &lateProse,
		ToolLine:  &lateTool,
	})
	require.NoError(t, err, "PatchStep after done")
	got, err = store.GetCardWithSteps(ctx, "build:guard-1")
	require.NoError(t, err, "GetCardWithSteps after late patch")
	require.Equal(t, "", got.Steps[0].ProseLine, "expected late patch ignored on terminal step, got prose")
	require.Equal(t, "", got.Steps[0].ToolLine, "expected late patch ignored on terminal step, got prose")
}

func TestSQLStore_UpsertCardClearLinesOnInterruptedStep(t *testing.T) {
	t.Parallel()
	store := newTestCardStore(t)
	ctx := context.Background()

	_, err := store.UpsertCard(ctx, "turn:interrupt-1", cardwire.UpsertCardRequest{
		Agent:     "aerial",
		ChannelID: "ch-1",
		Header:    "### ⚡ Working",
		Steps: []cardwire.UpsertCardStep{
			{
				StepKey:   "prep:0",
				Position:  0,
				Stage:     cardwire.CardStageInProgress,
				Label:     "Step 1",
				ProseLine: "Investigating",
				ToolLine:  "⚡ Reading logs...",
			},
		},
	})
	require.NoError(t, err, "UpsertCard active")
	_, err = store.UpsertCard(ctx, "turn:interrupt-1", cardwire.UpsertCardRequest{
		Agent:     "aerial",
		ChannelID: "ch-1",
		Header:    "### ❌ Interrupted",
		Steps: []cardwire.UpsertCardStep{
			{
				StepKey:    "prep:0",
				Position:   0,
				Stage:      cardwire.CardStageInProgress,
				Label:      "Step 1",
				ClearLines: true,
			},
		},
	})
	require.NoError(t, err, "UpsertCard interrupted")
	gotInterrupted, err := store.GetCardWithSteps(ctx, "turn:interrupt-1")
	require.NoError(t, err, "GetCardWithSteps interrupted")
	require.Len(t, gotInterrupted.Steps, 1, "expected 1 step")
	require.Equal(t, "", gotInterrupted.Steps[0].ProseLine, "expected cleared lines on interrupted in_progress step, got prose")
	require.Equal(t, "", gotInterrupted.Steps[0].ToolLine, "expected cleared lines on interrupted in_progress step, got prose")
}

func TestSQLStore_UpsertCardPruneMissingSteps(t *testing.T) {
	t.Parallel()
	store := newTestCardStore(t)
	ctx := context.Background()
	startedAt := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)

	_, err := store.UpsertCard(ctx, "build:prune-1", cardwire.UpsertCardRequest{
		Agent:     "aerial",
		ChannelID: "ch-1",
		Header:    "### Build",
		Steps: []cardwire.UpsertCardStep{
			{
				StepKey:  "prep:0",
				Position: 0,
				Stage:    cardwire.CardStageDone,
				Label:    "Author plan",
			},
			{
				StepKey:   "chunk:c1",
				Position:  1000,
				Stage:     cardwire.CardStageInProgress,
				Label:     "Chunk 1",
				ProseLine: "Running tests",
				ToolLine:  "⚡ Executing `bazel test`...",
				StartedAt: &startedAt,
			},
			{
				StepKey:  "chunk:c2",
				Position: 1001,
				Stage:    cardwire.CardStagePending,
				Label:    "Chunk 2 (removed)",
			},
		},
	})
	require.NoError(t, err, "initial UpsertCard")

	// PruneMissingSteps removes chunk:c2 while keeping prep:0 and chunk:c1's live fields.
	_, err = store.UpsertCard(ctx, "build:prune-1", cardwire.UpsertCardRequest{
		Agent:             "aerial",
		ChannelID:         "ch-1",
		Header:            "### Build",
		PruneMissingSteps: true,
		Steps: []cardwire.UpsertCardStep{
			{
				StepKey:  "prep:0",
				Position: 0,
				Stage:    cardwire.CardStageDone,
				Label:    "Author plan",
			},
			{
				StepKey:  "chunk:c1",
				Position: 1000,
				Stage:    cardwire.CardStageInProgress,
				Label:    "Chunk 1",
			},
		},
	})
	require.NoError(t, err, "UpsertCard with PruneMissingSteps")

	got, err := store.GetCardWithSteps(ctx, "build:prune-1")
	require.NoError(t, err, "GetCardWithSteps after prune")
	require.Len(t, got.Steps, 2, "len(Steps)")
	require.Equal(t, "prep:0", got.Steps[0].StepKey, "Steps[0].StepKey")
	c1 := got.Steps[1]
	require.Equal(t, "chunk:c1", c1.StepKey, "Steps[1].StepKey")
	require.Equal(t, "Running tests", c1.ProseLine, "surviving chunk:c1 lines")
	require.Equal(t, "⚡ Executing `bazel test`...", c1.ToolLine, "surviving chunk:c1 lines")
	require.NotNil(t, c1.StartedAt, "surviving chunk:c1 StartedAt")
	require.True(t, c1.StartedAt.Equal(startedAt), "surviving chunk:c1 StartedAt")

	// PruneMissingSteps with empty Steps clears all remaining steps.
	_, err = store.UpsertCard(ctx, "build:prune-1", cardwire.UpsertCardRequest{
		Agent:             "aerial",
		ChannelID:         "ch-1",
		Header:            "### Build",
		PruneMissingSteps: true,
	})
	require.NoError(t, err, "UpsertCard prune empty")
	gotEmpty, err := store.GetCardWithSteps(ctx, "build:prune-1")
	require.NoError(t, err, "GetCardWithSteps after empty prune")
	require.Empty(t, gotEmpty.Steps, "len(Steps)")
}

func TestSQLStore_FailedStepPreservesErrorAndRenders(t *testing.T) {
	t.Parallel()
	store := newTestCardStore(t)
	ctx := context.Background()

	_, err := store.UpsertCard(ctx, "build:fail-err-1", cardwire.UpsertCardRequest{
		Agent:     "aerial",
		ChannelID: "ch-1",
		Header:    "### Build",
		Steps: []cardwire.UpsertCardStep{
			{
				StepKey:   "chunk:c1",
				Position:  1000,
				Stage:     cardwire.CardStageInProgress,
				Label:     "Chunk 1",
				ProseLine: "Running tests",
				ToolLine:  "⚡ Executing `go test`...",
			},
		},
	})
	require.NoError(t, err, "UpsertCard in_progress")

	// Transitioning to failed preserves incoming error prose_line and clears tool_line.
	_, err = store.UpsertCard(ctx, "build:fail-err-1", cardwire.UpsertCardRequest{
		Agent:     "aerial",
		ChannelID: "ch-1",
		Header:    "### Build",
		Steps: []cardwire.UpsertCardStep{
			{
				StepKey:   "chunk:c1",
				Position:  1000,
				Stage:     cardwire.CardStageFailed,
				Label:     "Chunk 1",
				ProseLine: "Chunk 1 failed: ci_remediation_cap_reached",
				ToolLine:  "stale tool should be cleared",
			},
		},
	})
	require.NoError(t, err, "UpsertCard failed")

	// Late PATCH on terminal failed row must not overwrite error prose_line or tool_line.
	lateProse := "Late prose update"
	lateTool := "⚡ Late tool..."
	_, err = store.PatchStep(ctx, "build:fail-err-1", "chunk:c1", cardwire.PatchCardStepRequest{
		ProseLine: &lateProse,
		ToolLine:  &lateTool,
	})
	require.NoError(t, err, "PatchStep after failed")

	got, err := store.GetCardWithSteps(ctx, "build:fail-err-1")
	require.NoError(t, err, "GetCardWithSteps after failed")
	require.Len(t, got.Steps, 1, "expected 1 step")
	require.Equal(t, "Chunk 1 failed: ci_remediation_cap_reached", got.Steps[0].ProseLine, "failed step lines")
	require.Equal(t, "", got.Steps[0].ToolLine, "failed step lines")

	// RenderBundle must include the failed step's error as a -# subline.
	comps := RenderBundle(got, time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC))
	var texts []string
	var collect func([]discordgo.MessageComponent)
	collect = func(cs []discordgo.MessageComponent) {
		for _, c := range cs {
			switch v := c.(type) {
			case *discordgo.TextDisplay:
				texts = append(texts, v.Content)
			case *discordgo.Section:
				collect(v.Components)
			case *discordgo.Container:
				collect(v.Components)
			}
		}
	}
	collect(comps)
	joined := strings.Join(texts, "\n")
	require.Contains(t, joined, "-# Chunk 1 failed: ci_remediation_cap_reached", "rendered bundle missing failed chunk error subline:\n")

	// Token-shaped strings in failed step prose must be redacted before rendering.
	rawToken := "ghp_" + strings.Repeat("a", 36)
	got.Steps[0].ProseLine = "Chunk 1 failed: auth error with " + rawToken
	redactedComps := RenderBundle(got, time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC))
	texts = nil
	collect(redactedComps)
	redactedJoined := strings.Join(texts, "\n")
	require.NotContains(t, redactedJoined, rawToken, "rendered bundle leaked unredacted token:\n")
	require.Contains(t, redactedJoined, "Chunk 1 failed: auth error with", "rendered bundle lost readable error prefix after redaction:\n")

	// Transitioning a failed step with empty prose_line clears any prior error line.
	_, err = store.UpsertCard(ctx, "build:fail-err-1", cardwire.UpsertCardRequest{
		Agent:     "aerial",
		ChannelID: "ch-1",
		Header:    "### Build",
		Steps: []cardwire.UpsertCardStep{
			{
				StepKey:   "chunk:c1",
				Position:  1000,
				Stage:     cardwire.CardStageFailed,
				Label:     "Chunk 1",
				ProseLine: "",
			},
		},
	})
	require.NoError(t, err, "UpsertCard step failed empty")
	gotCleared, err := store.GetCardWithSteps(ctx, "build:fail-err-1")
	require.NoError(t, err, "GetCardWithSteps after empty failed")
	require.Equal(t, "", gotCleared.Steps[0].ProseLine, "empty failed step lines")
	require.Equal(t, "", gotCleared.Steps[0].ToolLine, "empty failed step lines")
}

func TestSQLStore_OwnershipGuardBlocksStaleChecklistWrites(t *testing.T) {
	t.Parallel()
	store := newTestCardStore(t)
	ctx := context.Background()
	startedAt := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	staleCompletedAt := time.Date(2026, 12, 3, 10, 5, 0, 0, time.UTC)

	// 1. Checklist creates and updates the card while checklist-owned.
	created, err := store.UpsertCard(ctx, "turn:handoff-1", cardwire.UpsertCardRequest{
		Agent:       "aerial",
		ChannelID:   "ch-1",
		Header:      "### ⚡ Preparing",
		AccentColor: 0x89b4fa,
		StartedAt:   &startedAt,
		Source:      cardwire.CardSourceChecklist,
		Steps: []cardwire.UpsertCardStep{
			{
				StepKey:  "prep:0",
				Position: 0,
				Stage:    cardwire.CardStageInProgress,
				Label:    "Inspect code",
			},
		},
	})
	require.NoError(t, err, "checklist create")
	require.Equal(t, "checklist", created.OwnerSource)

	updated, err := store.UpsertCard(ctx, "turn:handoff-1", cardwire.UpsertCardRequest{
		Agent:       "aerial",
		ChannelID:   "ch-1",
		Header:      "### ⚡ Authoring plan",
		AccentColor: 0x89b4fa,
		Source:      cardwire.CardSourceChecklist,
		Steps: []cardwire.UpsertCardStep{
			{
				StepKey:  "prep:0",
				Position: 0,
				Stage:    cardwire.CardStageDone,
				Label:    "Inspect code",
			},
		},
	})
	require.NoError(t, err, "checklist update")
	require.Equal(t, "checklist", updated.OwnerSource)
	require.Equal(t, "### ⚡ Authoring plan", updated.Header)

	// 2. vanadis-restate adopts the card in-place with completed_at = nil.
	adopted, err := store.UpsertCard(ctx, "turn:handoff-1", cardwire.UpsertCardRequest{
		Agent:       "aerial",
		ChannelID:   "ch-1",
		Header:      "### 🛠️ Build Running",
		AccentColor: 0xcba6f7,
		CompletedAt: nil,
		Source:      cardwire.CardSourceVanadisRestate,
		Steps: []cardwire.UpsertCardStep{
			{
				StepKey:   "chunk:c1",
				Position:  1000,
				Stage:     cardwire.CardStageInProgress,
				Label:     "Chunk 1",
				ProseLine: "Executing chunk",
			},
		},
	})
	require.NoError(t, err, "vanadis-restate adopt")
	require.Equal(t, "vanadis-restate", adopted.OwnerSource)
	require.Nil(t, adopted.CompletedAt)

	// 3. Stale checklist UpsertCard (terminal header/accent/completed_at + ReplaceSteps) is a no-op.
	staleRec, err := store.UpsertCard(ctx, "turn:handoff-1", cardwire.UpsertCardRequest{
		Agent:        "aerial",
		ChannelID:    "ch-1",
		Header:       "### ✅ Done (stale checklist)",
		AccentColor:  0xa6e3a1,
		CompletedAt:  &staleCompletedAt,
		ReplaceSteps: true,
		Source:       cardwire.CardSourceChecklist,
		Steps: []cardwire.UpsertCardStep{
			{
				StepKey:  "prep:0",
				Position: 0,
				Stage:    cardwire.CardStageDone,
				Label:    "Stale overwrite",
			},
		},
	})
	require.NoError(t, err, "stale checklist UpsertCard")
	require.Equal(t, "vanadis-restate", staleRec.OwnerSource)
	require.Equal(t, "### 🛠️ Build Running", staleRec.Header)
	require.Equal(t, 0xcba6f7, staleRec.AccentColor)
	require.Nil(t, staleRec.CompletedAt)

	got, err := store.GetCardWithSteps(ctx, "turn:handoff-1")
	require.NoError(t, err, "GetCardWithSteps after stale UpsertCard")
	require.Equal(t, "vanadis-restate", got.Card.OwnerSource)
	require.Equal(t, "### 🛠️ Build Running", got.Card.Header)
	require.Equal(t, 0xcba6f7, got.Card.AccentColor)
	require.Nil(t, got.Card.CompletedAt)
	require.Len(t, got.Steps, 2)
	require.Equal(t, "prep:0", got.Steps[0].StepKey)
	require.Equal(t, "Inspect code", got.Steps[0].Label)
	require.Equal(t, "chunk:c1", got.Steps[1].StepKey)
	require.Equal(t, "Executing chunk", got.Steps[1].ProseLine)

	// 4. Stale checklist PatchStep is a no-op.
	staleProse := "Stale patched prose"
	_, err = store.PatchStep(ctx, "turn:handoff-1", "chunk:c1", cardwire.PatchCardStepRequest{
		ProseLine: &staleProse,
		Source:    cardwire.CardSourceChecklist,
	})
	require.NoError(t, err, "stale checklist PatchStep")

	got, err = store.GetCardWithSteps(ctx, "turn:handoff-1")
	require.NoError(t, err, "GetCardWithSteps after stale step writes")
	require.Equal(t, cardwire.CardStageInProgress, got.Steps[1].Stage)
	require.Equal(t, "Chunk 1", got.Steps[1].Label)
	require.Equal(t, "Executing chunk", got.Steps[1].ProseLine)

	// 5. Subsequent vanadis-restate and empty-source updates still succeed and preserve OwnerSource.
	vanadisUpdate, err := store.UpsertCard(ctx, "turn:handoff-1", cardwire.UpsertCardRequest{
		Agent:       "aerial",
		ChannelID:   "ch-1",
		Header:      "### 🛠️ Build Step 2",
		AccentColor: 0xcba6f7,
		Source:      cardwire.CardSourceVanadisRestate,
	})
	require.NoError(t, err, "vanadis-restate update")
	require.Equal(t, "vanadis-restate", vanadisUpdate.OwnerSource)
	require.Equal(t, "### 🛠️ Build Step 2", vanadisUpdate.Header)

	emptySourceUpdate, err := store.UpsertCard(ctx, "turn:handoff-1", cardwire.UpsertCardRequest{
		Agent:       "aerial",
		ChannelID:   "ch-1",
		Header:      "### 🛠️ Build Step 3",
		AccentColor: 0xcba6f7,
		Source:      "",
	})
	require.NoError(t, err, "empty-source update")
	require.Equal(t, "vanadis-restate", emptySourceUpdate.OwnerSource)
	require.Equal(t, "### 🛠️ Build Step 3", emptySourceUpdate.Header)
}

func TestSQLStore_OwnershipGuardReverseOrdering(t *testing.T) {
	t.Parallel()
	store := newTestCardStore(t)
	ctx := context.Background()
	checklistDoneAt := time.Date(2026, 12, 3, 11, 0, 0, 0, time.UTC)

	// Checklist terminal flush arrives first with completed_at set.
	first, err := store.UpsertCard(ctx, "turn:reverse-1", cardwire.UpsertCardRequest{
		Agent:       "aerial",
		ChannelID:   "ch-1",
		Header:      "### ✅ Checklist Done",
		AccentColor: 0xa6e3a1,
		CompletedAt: &checklistDoneAt,
		Source:      cardwire.CardSourceChecklist,
	})
	require.NoError(t, err, "checklist terminal flush")
	require.Equal(t, "checklist", first.OwnerSource)
	require.NotNil(t, first.CompletedAt)

	// vanadis-restate then adopts the card with completed_at = nil.
	adopted, err := store.UpsertCard(ctx, "turn:reverse-1", cardwire.UpsertCardRequest{
		Agent:       "aerial",
		ChannelID:   "ch-1",
		Header:      "### 🛠️ Build Running",
		AccentColor: 0xcba6f7,
		CompletedAt: nil,
		Source:      cardwire.CardSourceVanadisRestate,
	})
	require.NoError(t, err, "vanadis-restate takeover")
	require.Equal(t, "vanadis-restate", adopted.OwnerSource)
	require.Nil(t, adopted.CompletedAt)
}

func TestSQLStore_RenderWatermarkAndPendingList(t *testing.T) {
	t.Parallel()
	store := newTestCardStore(t)
	ctx := context.Background()

	// 1. Insert starts render_requested_seq at 1, render_applied_seq at 0.
	rec, err := store.UpsertCard(ctx, "turn:wm-1", cardwire.UpsertCardRequest{
		Agent:     "aerial",
		ChannelID: "ch-1",
		Header:    "### Initial",
		Source:    cardwire.CardSourceVanadisRestate,
		Steps: []cardwire.UpsertCardStep{
			{StepKey: "s1", Position: 0, Stage: cardwire.CardStageInProgress, Label: "Step 1"},
		},
	})
	require.NoError(t, err, "UpsertCard insert")
	require.EqualValues(t, 1, rec.RenderRequestedSeq)
	require.EqualValues(t, 0, rec.RenderAppliedSeq)

	// 2. Ownership-guard blocked upsert does NOT increment render_requested_seq.
	blocked, err := store.UpsertCard(ctx, "turn:wm-1", cardwire.UpsertCardRequest{
		Agent:     "aerial",
		ChannelID: "ch-1",
		Header:    "### Stale Checklist",
		Source:    cardwire.CardSourceChecklist,
	})
	require.NoError(t, err, "blocked UpsertCard")
	require.EqualValues(t, 1, blocked.RenderRequestedSeq)

	// 3. Normal update increments render_requested_seq to 2.
	rec, err = store.UpsertCard(ctx, "turn:wm-1", cardwire.UpsertCardRequest{
		Agent:     "aerial",
		ChannelID: "ch-1",
		Header:    "### Updated",
		Source:    cardwire.CardSourceVanadisRestate,
	})
	require.NoError(t, err, "UpsertCard update")
	require.EqualValues(t, 2, rec.RenderRequestedSeq)

	// 4. PatchStep increments render_requested_seq to 3.
	prose := "Working"
	rec, err = store.PatchStep(ctx, "turn:wm-1", "s1", cardwire.PatchCardStepRequest{
		ProseLine: &prose,
	})
	require.NoError(t, err, "PatchStep")
	require.EqualValues(t, 3, rec.RenderRequestedSeq)

	// 5. RequestSink increments both sink_requested_seq and render_requested_seq (4).
	rec, err = store.RequestSink(ctx, "turn:wm-1")
	require.NoError(t, err, "RequestSink")
	require.EqualValues(t, 1, rec.SinkRequestedSeq)
	require.EqualValues(t, 4, rec.RenderRequestedSeq)

	// 6. RecordDelivery advances render_applied_seq monotonically via GREATEST.
	require.NoError(t, store.RecordDelivery(ctx, "turn:wm-1", "msg-1", 1, 3))
	// Out-of-order lower value does not regress render_applied_seq.
	require.NoError(t, store.RecordRenderApplied(ctx, "turn:wm-1", 2))
	got, err := store.GetCardWithSteps(ctx, "turn:wm-1")
	require.NoError(t, err, "GetCardWithSteps")
	require.EqualValues(t, 3, got.Card.RenderAppliedSeq)
	require.EqualValues(t, 4, got.Card.RenderRequestedSeq)

	// 7. ClearMessageID increments render_requested_seq to 5.
	clearedRec, cleared, err := store.ClearMessageID(ctx, "turn:wm-1", "msg-1")
	require.NoError(t, err, "ClearMessageID")
	require.True(t, cleared)
	require.EqualValues(t, 5, clearedRec.RenderRequestedSeq)

	// 8. ListPendingRenderCards returns only pending cards for the requested agent.
	_, err = store.UpsertCard(ctx, "turn:wm-other-agent", cardwire.UpsertCardRequest{
		Agent:     "miorine",
		ChannelID: "ch-2",
		Header:    "### Other Agent",
	})
	require.NoError(t, err, "UpsertCard other agent")

	pending, err := store.ListPendingRenderCards(ctx, "aerial", 50)
	require.NoError(t, err, "ListPendingRenderCards")
	require.Len(t, pending, 1)
	require.Equal(t, "turn:wm-1", pending[0].CardKey)

	// Advancing render_applied_seq to match render_requested_seq removes it from pending list.
	require.NoError(t, store.RecordRenderApplied(ctx, "turn:wm-1", 5))
	pending, err = store.ListPendingRenderCards(ctx, "aerial", 50)
	require.NoError(t, err, "ListPendingRenderCards after converge")
	require.Empty(t, pending)
}
