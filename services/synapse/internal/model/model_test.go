package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAerialPRMetadata_Methods(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		meta      AerialPRMetadata
		wantOK    bool
		wantOwner string
	}{
		{
			name:      "all empty",
			meta:      AerialPRMetadata{},
			wantOK:    false,
			wantOwner: "",
		},
		{
			name:      "target id only",
			meta:      AerialPRMetadata{TargetID: "123456789012345678"},
			wantOK:    true,
			wantOwner: "",
		},
		{
			name:      "bot id only",
			meta:      AerialPRMetadata{BotID: "aerial"},
			wantOK:    true,
			wantOwner: "aerial",
		},
		{
			name:      "agent takes precedence over bot id",
			meta:      AerialPRMetadata{Agent: "agent-alpha", BotID: "aerial"},
			wantOK:    true,
			wantOwner: "agent-alpha",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.wantOK, tc.meta.OK(), "AerialPRMetadata.OK()")
			assert.Equal(t, tc.wantOwner, tc.meta.OwningAgent(), "AerialPRMetadata.OwningAgent()")
		})
	}
}
