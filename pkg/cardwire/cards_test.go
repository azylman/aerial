package cardwire

import (
	"testing"

	"github.com/stretchr/testify/require"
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
				require.Error(t, err, "NormalizeCardStage(%q) = %q", tc.in, got)
				return
			}
			require.NoError(t, err, "NormalizeCardStage(%q)", tc.in)
			require.Equal(t, tc.want, got, "NormalizeCardStage(%q)", tc.in)
		})
	}
}

func TestCardRequestValidation(t *testing.T) {
	t.Parallel()

	t.Run("UpsertCardRequest", func(t *testing.T) {
		t.Parallel()
		require.Error(t, (UpsertCardRequest{}).Validate(), "expected error when channel_id is empty")
		require.Error(t, (UpsertCardRequest{
			ChannelID: "1234567890",
			Steps:     []UpsertCardStep{{Label: "missing key"}},
		}).Validate(), "expected error when step_key is empty")
		require.Error(t, (UpsertCardRequest{
			ChannelID: "1234567890",
			Steps:     []UpsertCardStep{{StepKey: "prep:0", Stage: "bogus"}},
		}).Validate(), "expected error when step stage is invalid")
		require.NoError(t, (UpsertCardRequest{
			ChannelID: "1234567890",
			Steps:     []UpsertCardStep{{StepKey: "prep:0", Stage: "done", Label: "Checked"}},
		}).Validate())
	})

	t.Run("UpsertCardStepRequest", func(t *testing.T) {
		t.Parallel()
		require.Error(t, (UpsertCardStepRequest{Stage: "bogus"}).Validate(), "expected error for invalid stage")
		require.NoError(t, (UpsertCardStepRequest{Stage: "in_progress", Label: "Build"}).Validate())
	})

	t.Run("PatchCardStepRequest", func(t *testing.T) {
		t.Parallel()
		require.Error(t, (PatchCardStepRequest{}).Validate(), "expected error for empty patch")
		bad := "bogus"
		require.Error(t, (PatchCardStepRequest{Stage: &bad}).Validate(), "expected error for invalid patch stage")
		prose := "Inspecting schema"
		require.NoError(t, (PatchCardStepRequest{ProseLine: &prose}).Validate())
	})
}
