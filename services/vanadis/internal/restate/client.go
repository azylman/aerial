// Package restate holds the Vanadis Restate ingress client used to proxy
// synchronous commands to Restate durable workflow ingress.
package restate

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/ingress"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/buildplan"
	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/vanadis/internal/config"
	"github.com/azylman/aerial/services/vanadis/internal/model"
)

const errDomain = "vanadis.restate"

// Client proxies synchronous commands to Restate ingress.
type Client struct {
	cfg        config.RestateConfig
	httpClient *http.Client
}

// NewClient constructs a Client with the given Restate configuration and HTTP client.
func NewClient(cfg config.RestateConfig, httpClient *http.Client) *Client {
	return &Client{cfg: cfg, httpClient: httpClient}
}

// BuildRouterServiceName returns the single shared Restate BuildRouter
// service name, owned by the configured (default) agent's vanadis-restate.
func (c *Client) BuildRouterServiceName() string {
	return buildplan.BuildRouterServiceName(c.cfg.AgentName)
}

// IngressURL returns the configured Restate ingress base URL, or "" when
// none is configured. It never consults the process environment: app wiring
// resolves env overrides once via config.LoadRestateConfig.
func (c *Client) IngressURL() string {
	return strings.TrimRight(strings.TrimSpace(c.cfg.RestateIngressURL), "/")
}

func (c *Client) sdkClient() (*ingress.Client, error) {
	ingressURL := c.IngressURL()
	if ingressURL == "" {
		return nil, oops.In(errDomain).New("restate ingress URL not configured")
	}
	return ingress.NewClient(ingressURL, ingress.WithHttpClient(tracing.Client(c.httpClient))), nil
}

// MapRestateError maps a Restate ingress error status onto a Vanadis sentinel error.
func MapRestateError(statusCode int, msg string) error {
	cleanMsg := strings.TrimSpace(msg)
	if cleanMsg == "" {
		cleanMsg = http.StatusText(statusCode)
	}
	switch statusCode {
	case http.StatusBadRequest:
		return oops.In(errDomain).Errorf("%w: %s", model.ErrInvalidBuildInput, cleanMsg)
	case http.StatusNotFound:
		if strings.Contains(strings.ToLower(cleanMsg), "chunk") {
			return oops.In(errDomain).Errorf("%w: %s", model.ErrChunkNotFound, cleanMsg)
		}
		return oops.In(errDomain).Errorf("%w: %s", model.ErrBuildNotFound, cleanMsg)
	case http.StatusConflict, http.StatusPreconditionFailed:
		return oops.In(errDomain).Errorf("%w: %s", model.ErrBuildConflict, cleanMsg)
	default:
		return oops.In(errDomain).Errorf("restate ingress error (%d): %s", statusCode, cleanMsg)
	}
}

// ErrRestateTimeout reports an upstream timeout whose acceptance is unknown.
var ErrRestateTimeout = errors.New("upstream response timed out; acceptance unknown; check build status before resubmitting")

func restateCallError(parent context.Context, err error) error {
	var timeout net.Error
	if parent.Err() == nil && (errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout())) {
		return ErrRestateTimeout
	}
	return err
}

func requestOpts(idempotencyKey string) []ingress.RequestOption {
	if strings.TrimSpace(idempotencyKey) == "" {
		return nil
	}
	return []ingress.RequestOption{restate.WithIdempotencyKey(idempotencyKey)}
}

func callIngress[Resp any](
	ctx context.Context,
	c *Client,
	label, idempotencyKey string,
	invoke func(context.Context, *ingress.Client, []ingress.RequestOption) (Resp, error),
) (Resp, error) {
	var zero Resp
	ic, err := c.sdkClient()
	if err != nil {
		return zero, err
	}
	// Leave five seconds within the server write budget to return an actionable response.
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	resp, err := invoke(ctx, ic, requestOpts(idempotencyKey))
	if ie, ok := errors.AsType[ingress.Error](err); ok {
		return zero, MapRestateError(int(ie.Code()), strutil.FirstNonEmpty(ie.Message(), ie.Error()))
	}
	if err != nil {
		return zero, oops.In(errDomain).Wrapf(restateCallError(parent, err), "call restate ingress %s", label)
	}
	return resp, nil
}

// CallObject invokes a synchronous handler on a Restate Build Virtual Object.
func CallObject[Req, Resp any](ctx context.Context, c *Client, buildService, buildID, handler string, req Req) (Resp, error) {
	return CallObjectKeyed[Req, Resp](ctx, c, buildService, buildID, handler, "", req)
}

// CallObjectKeyed invokes a synchronous handler on a Restate Build Virtual Object
// with an optional Idempotency-Key header.
func CallObjectKeyed[Req, Resp any](ctx context.Context, c *Client, buildService, buildID, handler, idempotencyKey string, req Req) (Resp, error) {
	escapedID := url.PathEscape(buildID)
	label := "/" + buildService + "/" + escapedID + "/" + handler
	return callIngress(ctx, c, label, idempotencyKey, func(ctx context.Context, ic *ingress.Client, opts []ingress.RequestOption) (Resp, error) {
		return ingress.Object[Req, Resp](ic, url.PathEscape(buildService), escapedID, handler).Request(ctx, req, opts...)
	})
}

// CallRouter invokes a synchronous handler on the Restate BuildRouter service.
func CallRouter[Req, Resp any](ctx context.Context, c *Client, handler string, req Req) (Resp, error) {
	return CallRouterKeyed[Req, Resp](ctx, c, handler, "", req)
}

// CallRouterKeyed invokes a synchronous handler on the Restate BuildRouter service
// with an optional Idempotency-Key header.
func CallRouterKeyed[Req, Resp any](ctx context.Context, c *Client, handler, idempotencyKey string, req Req) (Resp, error) {
	routerService := c.BuildRouterServiceName()
	label := "/" + routerService + "/" + handler
	return callIngress(ctx, c, label, idempotencyKey, func(ctx context.Context, ic *ingress.Client, opts []ingress.RequestOption) (Resp, error) {
		return ingress.Service[Req, Resp](ic, url.PathEscape(routerService), handler).Request(ctx, req, opts...)
	})
}

// CallRetryAction posts a durable action-retry request to the build's Build
// object named buildService and returns the decoded acknowledgement.
func (c *Client) CallRetryAction(ctx context.Context, buildService, buildID string, req buildplan.RetryActionChunkRequest, idempotencyKey string) (buildplan.RetryActionChunkResult, error) {
	var zero buildplan.RetryActionChunkResult
	ic, err := c.sdkClient()
	if err != nil {
		return zero, err
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	resp, err := ingress.Object[buildplan.RetryActionChunkRequest, buildplan.RetryActionChunkResult](
		ic, url.PathEscape(buildService), url.PathEscape(buildID), "RetryActionChunk",
	).Request(ctx, req, requestOpts(idempotencyKey)...)
	if ie, ok := errors.AsType[ingress.Error](err); ok {
		switch int(ie.Code()) {
		case http.StatusBadRequest:
			return zero, oops.In(errDomain).Errorf("%w: retry rejected", model.ErrInvalidBuildInput)
		case http.StatusNotFound:
			return zero, model.ErrBuildNotFound
		case http.StatusConflict:
			return zero, model.ErrBuildConflict
		}
		return zero, oops.In(errDomain).Errorf("durable retry returned HTTP %d", int(ie.Code()))
	}
	if err != nil {
		return zero, oops.In(errDomain).Wrapf(restateCallError(parent, err), "durable retry request")
	}
	return resp, nil
}
