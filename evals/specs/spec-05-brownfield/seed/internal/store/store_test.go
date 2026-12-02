package store

import "testing"

func TestIsTerminal(t *testing.T) {
	t.Parallel()

	cases := []struct {
		status string
		want   bool
	}{
		{StatusPending, false},
		{StatusProcessing, false},
		{StatusFulfilled, true},
		{StatusCancelled, true},
		{StatusFailed, true},
	}

	for _, tc := range cases {
		if got := IsTerminal(tc.status); got != tc.want {
			t.Errorf("IsTerminal(%q) = %v, want %v", tc.status, got, tc.want)
		}
	}
}
