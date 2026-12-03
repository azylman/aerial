package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type serveBrainHTTPCase struct {
	name       string
	closeLn    bool
	asyncErr   error
	cancelCtx  bool
	wantErr    bool
	wantErrSub string
}

func assertServeBrainHTTPCase(t *testing.T, tc serveBrainHTTPCase) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err, "failed to bind listener")
	defer ln.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var asyncErrCh chan error
	if tc.asyncErr != nil {
		asyncErrCh = make(chan error, 1)
		asyncErrCh <- tc.asyncErr
	}

	if tc.closeLn {
		_ = ln.Close()
	}
	if tc.cancelCtx {
		cancel()
	}

	mux := http.NewServeMux()
	var errResult error
	if asyncErrCh != nil {
		errResult = serveBrainHTTP(ctx, ln, mux, "test-model", 120, asyncErrCh)
	} else {
		errResult = serveBrainHTTP(ctx, ln, mux, "test-model", 120)
	}

	if tc.wantErr {
		require.Error(t, errResult)
		if tc.wantErrSub != "" {
			assert.ErrorContains(t, errResult, tc.wantErrSub)
		}
		return
	}
	require.NoError(t, errResult)
}

func TestServeBrainHTTP(t *testing.T) {
	t.Parallel()

	tests := []serveBrainHTTPCase{
		{name: "GracefulShutdownOnContextDone", cancelCtx: true},
		{name: "AsyncLeaderError", asyncErr: errors.New("leader failed"), wantErr: true, wantErrSub: "leader failed"},
		{name: "ListenerClosedServeError", closeLn: true, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assertServeBrainHTTPCase(t, tc)
		})
	}
}
