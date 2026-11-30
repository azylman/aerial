package build

import (
	"testing"

	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/x/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdateActiveStep(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		req          UpdateActiveStepRequest
		expectErrSub string
	}{
		{
			name:         "empty chunk_id and empty active_steps returns 400 terminal error",
			req:          UpdateActiveStepRequest{ChunkID: ""},
			expectErrSub: "chunk_id cannot be empty without active_steps",
		},
		{
			name: "valid chunk_id returns ok",
			req:  UpdateActiveStepRequest{ChunkID: "chunk-1", ActiveStep: "Running tests"},
		},
		{
			name: "clear_all returns ok",
			req:  UpdateActiveStepRequest{ClearAll: true},
		},
		{
			name: "active_steps map returns ok",
			req:  UpdateActiveStepRequest{ActiveSteps: map[string]string{"chunk-1": "Compiling"}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			bo := NewBuildObject("", nil)
			mc := mocks.NewMockContext(t)
			resp, err := bo.UpdateActiveStep(restate.WithMockContext(mc), tc.req)
			if tc.expectErrSub != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.expectErrSub)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, AckResponse{Status: "ok"}, resp)
		})
	}
}
