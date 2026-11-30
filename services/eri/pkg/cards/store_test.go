package cards

import (
	"context"
	"testing"

	"github.com/azylman/aerial/pkg/eriwire"
)

func TestSQLStore_StepWriteConflictGuards(t *testing.T) {
	t.Parallel()
	store := newTestCardStore(t)
	ctx := context.Background()

	_, err := store.UpsertCard(ctx, "build:guard-1", eriwire.UpsertCardRequest{
		Agent:     "aerial",
		ChannelID: "ch-1",
		Header:    "### Build",
		Steps: []eriwire.UpsertCardStep{
			{
				StepKey:   "chunk:c1",
				Position:  1000,
				Stage:     eriwire.CardStageInProgress,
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
	_, err = store.UpsertStep(ctx, "build:guard-1", "chunk:c1", eriwire.UpsertCardStepRequest{
		Position:  1000,
		Stage:     eriwire.CardStageInProgress,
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
	_, err = store.UpsertStep(ctx, "build:guard-1", "chunk:c1", eriwire.UpsertCardStepRequest{
		Position:  1000,
		Stage:     eriwire.CardStageDone,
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
	_, err = store.PatchStep(ctx, "build:guard-1", "chunk:c1", eriwire.PatchCardStepRequest{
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

	_, err := store.UpsertCard(ctx, "turn:interrupt-1", eriwire.UpsertCardRequest{
		Agent:     "aerial",
		ChannelID: "ch-1",
		Header:    "### ⚡ Working",
		Steps: []eriwire.UpsertCardStep{
			{
				StepKey:   "prep:0",
				Position:  0,
				Stage:     eriwire.CardStageInProgress,
				Label:     "Step 1",
				ProseLine: "Investigating",
				ToolLine:  "⚡ Reading logs...",
			},
		},
	})
	if err != nil {
		t.Fatalf("UpsertCard active: %v", err)
	}
	_, err = store.UpsertCard(ctx, "turn:interrupt-1", eriwire.UpsertCardRequest{
		Agent:     "aerial",
		ChannelID: "ch-1",
		Header:    "### ❌ Interrupted",
		Steps: []eriwire.UpsertCardStep{
			{
				StepKey:    "prep:0",
				Position:   0,
				Stage:      eriwire.CardStageInProgress,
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
