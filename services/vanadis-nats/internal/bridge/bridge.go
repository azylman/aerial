package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/ingress"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/buildplan"
	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/vanadis-nats/internal/config"
)

const errDomain = "vanadis-nats.bridge"

// NATSBridge bridges incoming NATS JetStream events to Restate ingress.
type NATSBridge struct {
	cfg           config.Config
	bus           pubsub.Bus
	ingressClient *ingress.Client
}

// NewNATSBridge constructs a new NATSBridge, wrapping the HTTP client with OpenTelemetry tracing.
func NewNATSBridge(cfg config.Config, bus pubsub.Bus, httpClient *http.Client) *NATSBridge {
	cfg.RestateIngressURL = strings.TrimRight(strings.TrimSpace(cfg.RestateIngressURL), "/")
	if cfg.RestateIngressURL == "" {
		cfg.RestateIngressURL = "http://restate.restate.svc.cluster.local:8080"
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &NATSBridge{
		cfg:           cfg,
		bus:           bus,
		ingressClient: ingress.NewClient(cfg.RestateIngressURL, ingress.WithHttpClient(tracing.Client(httpClient))),
	}
}

// StartConsumers verifies JetStream streams and binds durable queue consumers for dispatch and PR events.
func (b *NATSBridge) StartConsumers(ctx context.Context) error {
	if b.bus == nil {
		return oops.In(errDomain).New("pubsub bus is nil")
	}
	if err := pubsub.EnsureCoreStreams(ctx, b.bus); err != nil {
		return oops.In(errDomain).Wrapf(err, "ensure core streams")
	}

	if _, err := b.bus.ConsumeQueue(ctx, "aerial.dispatch.*", "vanadis-dispatch", b.HandleDispatchOutcomeEvent); err != nil {
		return oops.In(errDomain).Wrapf(err, "subscribe vanadis-dispatch queue")
	}
	log.Println("[vanadis-nats] Subscribed vanadis-dispatch queue consumer to aerial.dispatch.*")

	if _, err := b.bus.ConsumeQueue(ctx, "aerial.pr.>", "vanadis-pr-events", b.HandlePRLifecycleEvent); err != nil {
		return oops.In(errDomain).Wrapf(err, "subscribe vanadis-pr-events queue")
	}
	log.Println("[vanadis-nats] Subscribed vanadis-pr-events queue consumer to aerial.pr.>")

	return nil
}

func isRetryableIngressStatus(code int) bool {
	return code == http.StatusRequestTimeout || code == http.StatusTooManyRequests || code >= http.StatusInternalServerError
}

func settleFailedDelivery(ctx context.Context, msg pubsub.Message) {
	delay := pubsub.NakBackoff(msg.NumDelivered(), 16*time.Second)
	if err := msg.NakWithDelay(delay); err != nil {
		slog.ErrorContext(ctx, "[vanadis-nats] error naking message", "delay", delay, "error", err)
	}
}

func prIdempotencyKey(msg pubsub.Message, ev prwire.PRLifecycleEvent) string {
	if msg != nil && msg.Header() != nil {
		if k := strings.TrimSpace(msg.Header().Get(pubsub.HeaderMsgID)); k != "" {
			return k
		}
		if k := strings.TrimSpace(msg.Header().Get("Idempotency-Key")); k != "" {
			return k
		}
	}
	if ev.OccurredAt.IsZero() {
		return fmt.Sprintf("pr:%s:%d:%s:%s:%s", ev.Repo, ev.PRNumber, ev.Event, ev.HeadSHA, ev.CheckName)
	}
	return fmt.Sprintf("pr:%s:%d:%s:%s:%s:%d", ev.Repo, ev.PRNumber, ev.Event, ev.HeadSHA, ev.CheckName, ev.OccurredAt.UnixNano())
}

func dispatchIdempotencyKey(msg pubsub.Message, ev pubsub.DispatchOutcomeEvent) string {
	if msg != nil && msg.Header() != nil {
		if k := strings.TrimSpace(msg.Header().Get(pubsub.HeaderMsgID)); k != "" {
			return k
		}
		if k := strings.TrimSpace(msg.Header().Get("Idempotency-Key")); k != "" {
			return k
		}
	}
	return fmt.Sprintf("dispatch:%s:%s:%s", ev.DispatchID, ev.VanadisChunkID, ev.Status)
}

func sendRestateIngress[T any](ctx context.Context, b *NATSBridge, handler, idempotencyKey string, payload T, msg pubsub.Message) error {
	svc := buildplan.BuildRouterServiceName(b.cfg.AgentName)
	targetURL := b.cfg.RestateIngressURL + "/" + svc + "/" + handler + "/send"
	var opts []ingress.SendOption
	if key := strings.TrimSpace(idempotencyKey); key != "" {
		opts = append(opts, restate.WithIdempotencyKey(key))
	}
	_, err := ingress.ServiceSend[T](b.ingressClient, url.PathEscape(svc), handler).Send(ctx, payload, opts...)
	if err == nil {
		return nil
	}
	if urlErr, ok := errors.AsType[*url.Error](err); ok && urlErr.Op == "parse" {
		if termErr := msg.Term(); termErr != nil {
			slog.ErrorContext(ctx, "[vanadis-nats] error terming message on request creation failure", "error", termErr)
		}
		return oops.In(errDomain).Wrapf(err, "create request to %s", targetURL)
	}
	if ie, ok := errors.AsType[ingress.Error](err); ok {
		code := int(ie.Code())
		if code < 200 || isRetryableIngressStatus(code) {
			settleFailedDelivery(ctx, msg)
			return oops.In(errDomain).Errorf("restate ingress error (status %d)", code)
		}
		if restate.IsTerminalError(err) || (code >= 400 && code < 500) {
			if termErr := msg.Term(); termErr != nil {
				slog.ErrorContext(ctx, "[vanadis-nats] error terming message on non-retryable restate status", "status", code, "error", termErr)
			}
			return nil
		}
	}
	settleFailedDelivery(ctx, msg)
	return oops.In(errDomain).Wrapf(err, "post to restate ingress %s", targetURL)
}

// HandlePRLifecycleEvent processes an incoming PRLifecycleEvent on aerial.pr.>.
func (b *NATSBridge) HandlePRLifecycleEvent(ctx context.Context, msg pubsub.Message) error {
	var ev prwire.PRLifecycleEvent
	if err := json.Unmarshal(msg.Data(), &ev); err != nil {
		slog.WarnContext(ctx, "[vanadis-nats] failed to unmarshal pr lifecycle event", "error", err)
		return nil
	}
	ev.Event = strings.ToLower(strings.TrimSpace(ev.Event))
	ev.Repo = strings.TrimSpace(ev.Repo)
	if ev.Repo == "" || ev.PRNumber <= 0 {
		return nil
	}

	key := prIdempotencyKey(msg, ev)
	return sendRestateIngress(ctx, b, "RoutePREvent", key, ev, msg)
}

// HandleDispatchOutcomeEvent processes an incoming DispatchOutcomeEvent on aerial.dispatch.*.
func (b *NATSBridge) HandleDispatchOutcomeEvent(ctx context.Context, msg pubsub.Message) error {
	var ev pubsub.DispatchOutcomeEvent
	if err := json.Unmarshal(msg.Data(), &ev); err != nil {
		slog.WarnContext(ctx, "[vanadis-nats] failed to unmarshal dispatch outcome event", "error", err)
		return nil
	}

	ev.DispatchID = strings.TrimSpace(ev.DispatchID)
	ev.VanadisChunkID = strings.TrimSpace(ev.VanadisChunkID)
	status := strings.ToLower(strings.TrimSpace(ev.Status))
	if ev.DispatchID == "healthcheck-ping" || ev.VanadisChunkID == "" {
		return nil
	}
	if status != "completed" && status != "failed" && status != "timeout" && status != "crashed" {
		return nil
	}
	ev.Status = status

	key := dispatchIdempotencyKey(msg, ev)
	return sendRestateIngress(ctx, b, "RouteDispatchOutcome", key, ev, msg)
}
