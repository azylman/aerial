package updatewire

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsValidSystemUpdateAction(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		action SystemUpdateAction
		want   bool
	}{
		{name: "core", action: SystemUpdateActionCore, want: true},
		{name: "vm", action: SystemUpdateActionVM, want: true},
		{name: "desktop", action: SystemUpdateActionDesktop, want: true},
		{name: "all", action: SystemUpdateActionAll, want: true},
		{name: "empty", action: "", want: false},
		{name: "disallowed", action: "shell_exec", want: false},
		{name: "uppercase rejected", action: "UPDATE_CORE", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, IsValidSystemUpdateAction(tc.action))
		})
	}
}
