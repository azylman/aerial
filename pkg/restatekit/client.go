package restatekit

import (
	"context"
	"net/url"
	"strings"

	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/ingress"
	"github.com/samber/oops"
)

// RequestOpts returns Restate ingress request options carrying idempotencyKey
// when non-blank, or nil otherwise.
func RequestOpts(idempotencyKey string) []ingress.RequestOption {
	if key := strings.TrimSpace(idempotencyKey); key != "" {
		return []ingress.RequestOption{restate.WithIdempotencyKey(key)}
	}
	return nil
}

// CallObject invokes a synchronous handler on a Restate Virtual Object via ic,
// path-escaping service and key and attaching idempotencyKey when non-blank.
func CallObject[Req, Resp any](ctx context.Context, ic *ingress.Client, service, key, handler, idempotencyKey string, req Req) (Resp, error) {
	var zero Resp
	if ic == nil {
		return zero, oops.In(errDomain).New("restate ingress client is nil")
	}
	return ingress.Object[Req, Resp](
		ic, url.PathEscape(service), url.PathEscape(key), handler,
	).Request(ctx, req, RequestOpts(idempotencyKey)...)
}

// SendObject sends a one-way invocation to a Restate Virtual Object handler
// via ic, path-escaping service and key and attaching idempotencyKey when non-blank.
func SendObject[Req any](ctx context.Context, ic *ingress.Client, service, key, handler, idempotencyKey string, req Req) (ingress.SimpleSendResponse, error) {
	if ic == nil {
		return nil, oops.In(errDomain).New("restate ingress client is nil")
	}
	var opts []ingress.SendOption
	if cleanKey := strings.TrimSpace(idempotencyKey); cleanKey != "" {
		opts = append(opts, restate.WithIdempotencyKey(cleanKey))
	}
	return ingress.ObjectSend[Req](
		ic, url.PathEscape(service), url.PathEscape(key), handler,
	).Send(ctx, req, opts...)
}
