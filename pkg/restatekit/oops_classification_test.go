package restatekit

import (
	"errors"
	"testing"

	restate "github.com/restatedev/sdk-go"
	"github.com/samber/oops"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errClassificationSentinel = errors.New("sentinel")

// TestTerminalClassificationThroughOops pins that oops wrapping preserves Restate
// terminal/retryable classification and errors.Is reachability. Restate terminal errors
// copy only the message of the error they convert, so errors.Is reaches the terminal
// error itself rather than the sentinel underneath it.
func TestTerminalClassificationThroughOops(t *testing.T) {
	t.Parallel()
	terminal412 := restate.ToTerminalError(errClassificationSentinel, restate.WithErrorCode(412))
	terminal400 := restate.ToTerminalError(errClassificationSentinel, restate.WithErrorCode(400))
	retryable := restate.ToRetryableError(errClassificationSentinel)
	tests := []struct {
		name          string
		err           error
		wantIs        error
		wantTerminal  bool
		wantCode      restate.Code
		wantRetryable bool
	}{
		{name: "wrapf over terminal 412", err: oops.In(errDomain).Wrapf(terminal412, "step"), wantIs: terminal412, wantTerminal: true, wantCode: 412},
		{name: "wrapf over terminal 400", err: oops.In(errDomain).Wrapf(terminal400, "step"), wantIs: terminal400, wantTerminal: true, wantCode: 400},
		{name: "double wrapf over terminal 412", err: oops.In(errDomain).Wrapf(oops.In(errDomain).Wrapf(terminal412, "inner"), "outer"), wantIs: terminal412, wantTerminal: true, wantCode: 412},
		{name: "double wrapf over terminal 400", err: oops.In(errDomain).Wrapf(oops.In(errDomain).Wrapf(terminal400, "inner"), "outer"), wantIs: terminal400, wantTerminal: true, wantCode: 400},
		{name: "errorf %w over terminal 412", err: oops.In(errDomain).Errorf("step: %w", terminal412), wantIs: terminal412, wantTerminal: true, wantCode: 412},
		{name: "wrapf over retryable", err: oops.In(errDomain).Wrapf(retryable, "step"), wantIs: errClassificationSentinel, wantRetryable: true},
		{name: "double wrapf over retryable", err: oops.In(errDomain).Wrapf(oops.In(errDomain).Wrapf(retryable, "inner"), "outer"), wantIs: errClassificationSentinel, wantRetryable: true},
		{name: "wrapf over sentinel", err: oops.In(errDomain).Wrapf(errClassificationSentinel, "step"), wantIs: errClassificationSentinel},
		{name: "errorf %w over sentinel", err: oops.In(errDomain).Errorf("step: %w", errClassificationSentinel), wantIs: errClassificationSentinel},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.ErrorIs(t, tc.err, tc.wantIs)
			assert.Equal(t, tc.wantTerminal, restate.IsTerminalError(tc.err))
			var gotCode restate.Code
			if te := restate.AsTerminalError(tc.err); te != nil {
				gotCode = te.Code()
			}
			assert.Equal(t, tc.wantCode, gotCode)
			var asRetryable restate.RetryableError
			assert.Equal(t, tc.wantRetryable, errors.As(tc.err, &asRetryable))
			assert.Equal(t, tc.wantRetryable, restate.IsRetryableError(tc.err))
		})
	}
}
