package cards

import (
	"context"
	"testing"
	"time"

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
	if err != nil {
		t.Fatalf("UpsertCard: %v", err)
	}

	// 1. Mid-chunk PUT with empty prose_line/tool_line preserves existing live lines.
	_, err = store.UpsertStep(ctx, "build:guard-1", "chunk:c1", cardwire.UpsertCardStepRequest{
		Position:  1000,
		Stage:     cardwire.CardStageInProgress,
		Label:     "Chunk 1 (updated)",
		ProseLine: "",
		ToolLine:  "",
	})
	if err != nil {
		t.Fatalf("UpsertStep in_progress: %v", err)
	}
	got, err := store.GetCardWithSteps(ctx, "build:guard-1")
	if err != nil {
		t.Fatalf("GetCardWithSteps: %v", err)
	}
	if len(got.Steps) != 1 {
		t.Fatalf("expected 1 step, got %d", len(got.Steps))
	}
	if got.Steps[0].ProseLine != "Running tests" || got.Steps[0].ToolLine != "⚡ Executing `go test`..." {
		t.Fatalf("expected preserved lines, got prose=%q tool=%q", got.Steps[0].ProseLine, got.Steps[0].ToolLine)
	}

	// 2. PUT transitioning to terminal done clears prose_line/tool_line.
	_, err = store.UpsertStep(ctx, "build:guard-1", "chunk:c1", cardwire.UpsertCardStepRequest{
		Position:  1000,
		Stage:     cardwire.CardStageDone,
		Label:     "Chunk 1",
		ProseLine: "should be cleared",
		ToolLine:  "should be cleared",
	})
	if err != nil {
		t.Fatalf("UpsertStep done: %v", err)
	}
	got, err = store.GetCardWithSteps(ctx, "build:guard-1")
	if err != nil {
		t.Fatalf("GetCardWithSteps after done: %v", err)
	}
	if got.Steps[0].ProseLine != "" || got.Steps[0].ToolLine != "" {
		t.Fatalf("expected cleared lines on done, got prose=%q tool=%q", got.Steps[0].ProseLine, got.Steps[0].ToolLine)
	}

	// 3. Late PATCH after terminal done ignores prose_line/tool_line updates.
	lateProse := "Late prose update"
	lateTool := "⚡ Late tool..."
	_, err = store.PatchStep(ctx, "build:guard-1", "chunk:c1", cardwire.PatchCardStepRequest{
		ProseLine: &lateProse,
		ToolLine:  &lateTool,
	})
	if err != nil {
		t.Fatalf("PatchStep after done: %v", err)
	}
	got, err = store.GetCardWithSteps(ctx, "build:guard-1")
	if err != nil {
		t.Fatalf("GetCardWithSteps after late patch: %v", err)
	}
	if got.Steps[0].ProseLine != "" || got.Steps[0].ToolLine != "" {
		t.Fatalf("expected late patch ignored on terminal step, got prose=%q tool=%q", got.Steps[0].ProseLine, got.Steps[0].ToolLine)
	}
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
	if err != nil {
		t.Fatalf("UpsertCard active: %v", err)
	}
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
	if err != nil {
		t.Fatalf("UpsertCard interrupted: %v", err)
	}
	gotInterrupted, err := store.GetCardWithSteps(ctx, "turn:interrupt-1")
	if err != nil {
		t.Fatalf("GetCardWithSteps interrupted: %v", err)
	}
	if len(gotInterrupted.Steps) != 1 {
		t.Fatalf("expected 1 step, got %d", len(gotInterrupted.Steps))
	}
	if gotInterrupted.Steps[0].ProseLine != "" || gotInterrupted.Steps[0].ToolLine != "" {
		t.Fatalf("expected cleared lines on interrupted in_progress step, got prose=%q tool=%q", gotInterrupted.Steps[0].ProseLine, gotInterrupted.Steps[0].ToolLine)
	}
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
	if err != nil {
		t.Fatalf("initial UpsertCard: %v", err)
	}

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
	if err != nil {
		t.Fatalf("UpsertCard with PruneMissingSteps: %v", err)
	}

	got, err := store.GetCardWithSteps(ctx, "build:prune-1")
	if err != nil {
		t.Fatalf("GetCardWithSteps after prune: %v", err)
	}
	if len(got.Steps) != 2 {
		t.Fatalf("len(Steps) = %d, want 2 (prep:0, chunk:c1)", len(got.Steps))
	}
	if got.Steps[0].StepKey != "prep:0" {
		t.Fatalf("Steps[0].StepKey = %q, want prep:0", got.Steps[0].StepKey)
	}
	c1 := got.Steps[1]
	if c1.StepKey != "chunk:c1" {
		t.Fatalf("Steps[1].StepKey = %q, want chunk:c1", c1.StepKey)
	}
	if c1.ProseLine != "Running tests" || c1.ToolLine != "⚡ Executing `bazel test`..." {
		t.Fatalf("surviving chunk:c1 lines = (%q, %q), want preserved live lines", c1.ProseLine, c1.ToolLine)
	}
	if c1.StartedAt == nil || !c1.StartedAt.Equal(startedAt) {
		t.Fatalf("surviving chunk:c1 StartedAt = %v, want %v", c1.StartedAt, startedAt)
	}

	// PruneMissingSteps with empty Steps clears all remaining steps.
	_, err = store.UpsertCard(ctx, "build:prune-1", cardwire.UpsertCardRequest{
		Agent:             "aerial",
		ChannelID:         "ch-1",
		Header:            "### Build",
		PruneMissingSteps: true,
	})
	if err != nil {
		t.Fatalf("UpsertCard prune empty: %v", err)
	}
	gotEmpty, err := store.GetCardWithSteps(ctx, "build:prune-1")
	if err != nil {
		t.Fatalf("GetCardWithSteps after empty prune: %v", err)
	}
	if len(gotEmpty.Steps) != 0 {
		t.Fatalf("len(Steps) = %d, want 0 after empty prune", len(gotEmpty.Steps))
	}
}
