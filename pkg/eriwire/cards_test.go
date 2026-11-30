package eriwire

import (
	"testing"
)

func TestNormalizeCardStage(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		in      string
		want    string
		wantErr bool
	}{
		{name: "empty defaults to pending", in: "", want: CardStagePending},
		{name: "pending", in: "pending", want: CardStagePending},
		{name: "in_progress uppercase", in: " IN_PROGRESS ", want: CardStageInProgress},
		{name: "done", in: "done", want: CardStageDone},
		{name: "failed", in: "failed", want: CardStageFailed},
		{name: "unknown errors", in: "running", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := NormalizeCardStage(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("NormalizeCardStage(%q) = %q, nil; want error", tc.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeCardStage(%q) unexpected error: %v", tc.in, err)
			}
			if got != tc.want {
				t.Fatalf("NormalizeCardStage(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestCardRequestValidation(t *testing.T) {
	t.Parallel()

	t.Run("UpsertCardRequest", func(t *testing.T) {
		t.Parallel()
		if err := (UpsertCardRequest{}).Validate(); err == nil {
			t.Fatal("expected error when channel_id is empty")
		}
		if err := (UpsertCardRequest{
			ChannelID: "1234567890",
			Steps:     []UpsertCardStep{{Label: "missing key"}},
		}).Validate(); err == nil {
			t.Fatal("expected error when step_key is empty")
		}
		if err := (UpsertCardRequest{
			ChannelID: "1234567890",
			Steps:     []UpsertCardStep{{StepKey: "prep:0", Stage: "bogus"}},
		}).Validate(); err == nil {
			t.Fatal("expected error when step stage is invalid")
		}
		if err := (UpsertCardRequest{
			ChannelID: "1234567890",
			Steps:     []UpsertCardStep{{StepKey: "prep:0", Stage: "done", Label: "Checked"}},
		}).Validate(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("UpsertCardStepRequest", func(t *testing.T) {
		t.Parallel()
		if err := (UpsertCardStepRequest{Stage: "bogus"}).Validate(); err == nil {
			t.Fatal("expected error for invalid stage")
		}
		if err := (UpsertCardStepRequest{Stage: "in_progress", Label: "Build"}).Validate(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("PatchCardStepRequest", func(t *testing.T) {
		t.Parallel()
		if err := (PatchCardStepRequest{}).Validate(); err == nil {
			t.Fatal("expected error for empty patch")
		}
		bad := "bogus"
		if err := (PatchCardStepRequest{Stage: &bad}).Validate(); err == nil {
			t.Fatal("expected error for invalid patch stage")
		}
		prose := "Inspecting schema"
		if err := (PatchCardStepRequest{ProseLine: &prose}).Validate(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("SinkCardRequest", func(t *testing.T) {
		t.Parallel()
		if err := (SinkCardRequest{Source: "vanadis"}).Validate(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
	})
}
