package build

import (
	"context"
	"log/slog"

	restate "github.com/restatedev/sdk-go"

	"github.com/azylman/aerial/pkg/restatekit"
)

const spanPrefix = "vanadis-restate."

// requestTraceparent extracts the traceparent from a Restate run or handler context.
func requestTraceparent(rc restate.RunContext) string {
	if rc == nil {
		return ""
	}
	return restatekit.TraceparentFromRequest(rc.Request())
}

// tracedRunContext overrides the context.Context of a restate.RunContext with one carrying the
// active span, so HTTP calls made from a journaled step inherit the trace. Request and Log still
// come from the original run context.
type tracedRunContext struct {
	context.Context //nolint:containedctx // restate.RunContext embeds context.Context; the override carries the step span.

	base restate.RunContext
}

func (t tracedRunContext) Request() *restate.Request { return t.base.Request() }

// Log returns the original run logger; restate.RunContext requires the method.
func (t tracedRunContext) Log() *slog.Logger { return t.base.Log() }

// runInSpan runs fn inside a span named name, parented on the invocation's traceparent, and
// hands fn a RunContext carrying that span. The span is closed before returning, and the
// return values pass through untouched, so what restate.Run journals does not change.
func runInSpan[T any](rc restate.RunContext, name string, fn func(restate.RunContext) (T, error)) (T, error) {
	tp := requestTraceparent(rc)
	return restatekit.ExecuteInSpan(rc, name, tp, func(ctx context.Context) (T, error) {
		return fn(tracedRunContext{Context: ctx, base: rc})
	})
}
