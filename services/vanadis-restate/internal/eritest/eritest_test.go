package eritest

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/services/vanadis-restate/internal/ericlient"
)

var errBoom = errors.New("boom")

func TestClientDispatch(t *testing.T) {
	t.Parallel()
	first := eriwire.BrainDispatchRequest{ID: "d1"}
	skip := eriwire.BrainDispatchRequest{ID: "d2", SkipIfActive: true}
	tests := []struct {
		name     string
		client   Client
		reqs     []eriwire.BrainDispatchRequest
		wantErrs []error
		wantLast string
	}{
		{"records and accepts", Client{}, []eriwire.BrainDispatchRequest{first}, []error{nil}, "d1"},
		{"dispatch error still records", Client{DispatchErr: errBoom}, []eriwire.BrainDispatchRequest{first}, []error{errBoom}, "d1"},
		{"skip if active without simulation is accepted", Client{}, []eriwire.BrainDispatchRequest{first, skip}, []error{nil, nil}, "d2"},
		{"simulated active keeps active request", Client{SimulateActive: true}, []eriwire.BrainDispatchRequest{first, skip}, []error{nil, eriwire.ErrDispatchActive}, "d1"},
		{"simulated first skip is accepted", Client{SimulateActive: true}, []eriwire.BrainDispatchRequest{skip}, []error{nil}, "d2"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := tc.client
			var errs []error
			for _, req := range tc.reqs {
				errs = append(errs, c.Dispatch(context.Background(), req))
			}
			assert.Equal(t, tc.wantErrs, errs)
			assert.Equal(t, tc.wantLast, c.LastDispatch.ID)
		})
	}
}

func TestClientDispatchAccepted(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		client  Client
		wantErr error
	}{
		{"delegates to dispatch", Client{DispatchErr: errBoom}, errBoom},
		{"accepted error overrides dispatch", Client{DispatchErr: errBoom, DispatchAcceptedErr: eriwire.ErrDispatchActive}, eriwire.ErrDispatchActive},
		{"accepted", Client{}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := tc.client
			assert.Equal(t, tc.wantErr, c.DispatchAccepted(context.Background(), eriwire.BrainDispatchRequest{ID: "d1"}))
			assert.Equal(t, "d1", c.LastDispatch.ID)
		})
	}
}

func TestClientNotifications(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		client   Client
		want     Client
		wantErrs []error
	}{
		{"records calls", Client{}, Client{LastCancel: "c1", CancelAgent: "alpha", LastThreadID: "th2", LastPrompt: "wake-keyed", LastPromptKey: "k1", PromptKeys: []string{"k1"}, LastMsgChan: "ch1", LastMsgCont: "hi"}, []error{nil, nil, nil, nil}},
		{"returns configured errors", Client{CancelErr: errBoom, PromptErr: errBoom, MessageErr: errBoom}, Client{CancelErr: errBoom, PromptErr: errBoom, MessageErr: errBoom, LastCancel: "c1", CancelAgent: "alpha", LastThreadID: "th2", LastPrompt: "wake-keyed", LastPromptKey: "k1", PromptKeys: []string{"k1"}, LastMsgChan: "ch1", LastMsgCont: "hi"}, []error{errBoom, errBoom, errBoom, errBoom}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := tc.client
			ctx := context.Background()
			promptErr := c.Prompt(ctx, "th1", "wake")
			assert.Equal(t, "th1", c.LastThreadID)
			assert.Equal(t, "wake", c.LastPrompt)
			errs := []error{
				c.CancelDispatch(ericlient.WithAgent(ctx, "alpha"), "c1"),
				promptErr,
				c.PromptKeyed(ctx, "th2", "wake-keyed", "k1"),
				c.Message(ctx, "ch1", "hi"),
			}
			assert.Equal(t, tc.wantErrs, errs)
			assert.Equal(t, tc.want, c)
		})
	}
}
