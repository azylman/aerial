package restateclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/ingress"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/eri/pkg/approvals"
	"github.com/azylman/aerial/services/eri/pkg/llmcall"
	"github.com/azylman/aerial/services/eri/pkg/metrics"
	"github.com/azylman/aerial/services/eri/pkg/queue"
	"github.com/azylman/aerial/services/eri/pkg/runner"
)

// RemoteQuotaProvider fetches quota telemetry from eri-restate over HTTP.
type RemoteQuotaProvider struct {
	eriRestateURL string
	httpClient    *http.Client
}

// NewRemoteQuotaProvider creates a RemoteQuotaProvider querying eriRestateURL.
func NewRemoteQuotaProvider(eriRestateURL string, httpClient ...*http.Client) *RemoteQuotaProvider {
	eriRestateURL = strings.TrimRight(strings.TrimSpace(eriRestateURL), "/")
	if eriRestateURL == "" {
		eriRestateURL = "http://eri-restate-health:4028"
	}
	client := &http.Client{Timeout: 5 * time.Second}
	if len(httpClient) > 0 && httpClient[0] != nil {
		client = httpClient[0]
	}
	return &RemoteQuotaProvider{
		eriRestateURL: eriRestateURL,
		httpClient:    client,
	}
}

// LatestQuotaSnapshot calls GET /internal/quota on eri-restate, returning a zero snapshot on error.
func (p *RemoteQuotaProvider) LatestQuotaSnapshot() metrics.QuotaSnapshot {
	if p == nil || p.httpClient == nil {
		return metrics.QuotaSnapshot{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.eriRestateURL+"/internal/quota", http.NoBody)
	if err != nil {
		return metrics.QuotaSnapshot{}
	}
	resp, err := p.httpClient.Do(req)
	if err != nil {
		return metrics.QuotaSnapshot{}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return metrics.QuotaSnapshot{}
	}
	var snap metrics.QuotaSnapshot
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		return metrics.QuotaSnapshot{}
	}
	return snap
}

// ProviderFunc returns a function conforming to interactions.QuotaProvider.
func (p *RemoteQuotaProvider) ProviderFunc() func() metrics.QuotaSnapshot {
	return p.LatestQuotaSnapshot
}

// llmCallTimeout bounds one CompleteLLM wait. The Restate invocation itself
// keeps running past it; a retry with the same Idempotency-Key attaches.
const llmCallTimeout = 10 * time.Minute

// maxLLMResponseBytes caps the CompleteLLM response body.
const maxLLMResponseBytes = 1 << 20

// maxBytesRoundTripper wraps response bodies to enforce a strict byte limit.
type maxBytesRoundTripper struct {
	base     http.RoundTripper
	maxBytes int64
}

func (rt *maxBytesRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	base := rt.base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	resp.Body = &maxBytesReadCloser{
		rc:        resp.Body,
		remaining: rt.maxBytes,
	}
	return resp, nil
}

type maxBytesReadCloser struct {
	rc        io.ReadCloser
	remaining int64
}

func (r *maxBytesReadCloser) Read(p []byte) (int, error) {
	if r.remaining <= 0 {
		var probe [1]byte
		n, err := r.rc.Read(probe[:])
		if n > 0 {
			return 0, oops.In(errDomain).New("restate llm response body exceeds 1MiB limit")
		}
		return 0, err
	}
	if int64(len(p)) > r.remaining {
		p = p[:r.remaining]
	}
	n, err := r.rc.Read(p)
	r.remaining -= int64(n)
	return n, err
}

func (r *maxBytesReadCloser) Close() error {
	return r.rc.Close()
}

// RestateIngressClient delivers HTTP invocations to Eri actors via Restate Ingress.
type RestateIngressClient struct {
	agentName string
	ingress   *ingress.Client
	// llmIngress serves CompleteLLM, whose calls outlast ingress's timeout and cap response size.
	llmIngress *ingress.Client
}

var activeRestateIngressClient atomic.Pointer[RestateIngressClient]

// ActiveRestateIngressClient returns the global active RestateIngressClient instance, or nil.
func ActiveRestateIngressClient() *RestateIngressClient {
	return activeRestateIngressClient.Load()
}

// SwapActiveRestateIngressClient atomically swaps the active RestateIngressClient with c and returns the previous client.
func SwapActiveRestateIngressClient(c *RestateIngressClient) *RestateIngressClient {
	return activeRestateIngressClient.Swap(c)
}

// StoreActiveRestateIngressClient atomically stores c as the active RestateIngressClient.
func StoreActiveRestateIngressClient(c *RestateIngressClient) {
	activeRestateIngressClient.Store(c)
}

// ResolveRestateClient returns the first non-nil client in clients, or ActiveRestateIngressClient().
func ResolveRestateClient(clients ...*RestateIngressClient) *RestateIngressClient {
	if len(clients) > 0 && clients[0] != nil {
		return clients[0]
	}
	return ActiveRestateIngressClient()
}

// NewRestateIngressClient constructs a RestateIngressClient.
func NewRestateIngressClient(ingressURL, agentName string, httpClient ...*http.Client) *RestateIngressClient {
	ingressURL = strings.TrimRight(strings.TrimSpace(ingressURL), "/")
	if ingressURL == "" {
		ingressURL = "http://restate.aerial:8080"
	}
	baseClient := &http.Client{Timeout: 30 * time.Second}
	if len(httpClient) > 0 && httpClient[0] != nil {
		baseClient = httpClient[0]
	}
	client := tracing.Client(baseClient)
	llmHTTP := tracing.Client(&http.Client{
		Transport: &maxBytesRoundTripper{base: baseClient.Transport, maxBytes: maxLLMResponseBytes},
		Timeout:   llmCallTimeout,
	})
	return &RestateIngressClient{
		agentName:  strings.TrimSpace(agentName),
		ingress:    ingress.NewClient(ingressURL, ingress.WithHttpClient(client)),
		llmIngress: ingress.NewClient(ingressURL, ingress.WithHttpClient(llmHTTP)),
	}
}

// CompleteLLM runs req as one invocation of the Restate LLM service and returns
// the model's response. A non-blank llmcall.IdempotencyKey(req) is sent as the
// Idempotency-Key, so a retry of the same logical call attaches to the running
// or finished invocation. Cancelling ctx only abandons the wait. A non-2xx
// Restate status is returned wrapping ingress.Error.
func (c *RestateIngressClient) CompleteLLM(ctx context.Context, req llmcall.Request) (string, error) {
	if c == nil || c.llmIngress == nil {
		return "", oops.In(errDomain).New("restate ingress client is nil")
	}
	var opts []ingress.RequestOption
	if key := strings.TrimSpace(llmcall.IdempotencyKey(req)); key != "" {
		opts = append(opts, restate.WithIdempotencyKey(key))
	}
	out, err := ingress.Service[llmcall.Request, llmcall.Response](
		c.llmIngress, url.PathEscape(llmcall.ServiceName(c.agentName)), "Complete",
	).Request(ctx, req, opts...)
	if err != nil {
		if _, ok := errors.AsType[*json.SyntaxError](err); ok {
			return "", oops.In(errDomain).Wrapf(err, "unmarshal restate llm response")
		}
		if _, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
			return "", oops.In(errDomain).Wrapf(err, "unmarshal restate llm response")
		}
		return "", oops.In(errDomain).Wrapf(err, "restate llm call")
	}
	return out.Response, nil
}

// NewRestateLLMFunc returns a runner.LLMFunc that runs each call through the
// Restate LLM service, keyed by the caller key the call site put on ctx with
// runner.WithLLMCallerKey (unkeyed when none was set). The caller ctx bounds
// only the HTTP wait.
func NewRestateLLMFunc(client *RestateIngressClient) runner.LLMFunc {
	return func(ctx context.Context, model, prompt string) (string, error) {
		return client.CompleteLLM(ctx, llmcall.Request{Prompt: prompt, Model: model, CallerKey: runner.LLMCallerKey(ctx)})
	}
}

func requestOptions(idempotencyKey ...string) []ingress.RequestOption {
	if len(idempotencyKey) > 0 {
		if key := strings.TrimSpace(idempotencyKey[0]); key != "" {
			return []ingress.RequestOption{restate.WithIdempotencyKey(key)}
		}
	}
	return nil
}

// ErrApprovalConflict is returned when an ApprovalObject transition fails with HTTP 412.
var ErrApprovalConflict = errors.New("approval state conflict")

// ActorStatusError preserves the HTTP status code and message returned by a Restate actor.
type ActorStatusError struct {
	StatusCode int
	Message    string
	Err        error
}

// Error implements error.
func (e *ActorStatusError) Error() string {
	return fmt.Sprintf("restate returned status %d: %s", e.StatusCode, e.Message)
}

// Unwrap returns the underlying ingress error.
func (e *ActorStatusError) Unwrap() error {
	return e.Err
}

// HTTPStatusCode returns the HTTP status code returned by Restate.
func (e *ActorStatusError) HTTPStatusCode() int {
	return e.StatusCode
}

// Is matches ErrApprovalConflict when StatusCode is 412 Precondition Failed.
func (e *ActorStatusError) Is(target error) bool {
	return target == ErrApprovalConflict && e.StatusCode == http.StatusPreconditionFailed
}

func formatActorError(err error) error {
	if ie, ok := errors.AsType[ingress.Error](err); ok {
		msg := ie.Message()
		if msg == "" {
			msg = ie.Error()
		}
		return oops.In(errDomain).Wrap(&ActorStatusError{
			StatusCode: int(ie.Code()),
			Message:    msg,
			Err:        ie,
		})
	}
	if _, ok := errors.AsType[*json.SyntaxError](err); ok {
		return oops.In(errDomain).Wrapf(err, "unmarshal response")
	}
	if _, ok := errors.AsType[*json.UnmarshalTypeError](err); ok {
		return oops.In(errDomain).Wrapf(err, "unmarshal response")
	}
	return oops.In(errDomain).Wrapf(err, "post restate request")
}

func callObject[Req, Resp any](ctx context.Context, c *RestateIngressClient, service, key, handler string, req Req, idempotencyKey ...string) (Resp, error) {
	var zero Resp
	if c == nil || c.ingress == nil {
		return zero, oops.In(errDomain).New("restate ingress client is nil")
	}
	resp, err := ingress.Object[Req, Resp](
		c.ingress, url.PathEscape(service), url.PathEscape(key), handler,
	).Request(ctx, req, requestOptions(idempotencyKey...)...)
	if err != nil {
		return zero, formatActorError(err)
	}
	return resp, nil
}

// EnqueueThread enqueues a message into ThreadSession via Restate Ingress.
func (c *RestateIngressClient) EnqueueThread(ctx context.Context, threadID string, req queue.ThreadEnqueueRequest, idempotencyKey ...string) (queue.ThreadEnqueueResponse, error) {
	return callObject[queue.ThreadEnqueueRequest, queue.ThreadEnqueueResponse](
		ctx, c, eriwire.ThreadSessionServiceName(c.agentName), threadID, "Enqueue", req, idempotencyKey...,
	)
}

// CancelThreadTurn cancels pending messages and active turns for a thread.
func (c *RestateIngressClient) CancelThreadTurn(ctx context.Context, threadID string, req queue.CancelTurnRequest) (queue.CancelTurnResponse, error) {
	return callObject[queue.CancelTurnRequest, queue.CancelTurnResponse](
		ctx, c, eriwire.ThreadSessionServiceName(c.agentName), threadID, "CancelTurn", req,
	)
}

// AskVoice executes a synchronous voice turn via Restate Ingress.
func (c *RestateIngressClient) AskVoice(ctx context.Context, deviceKey string, req queue.VoiceSessionRequest) (queue.VoiceSessionResult, error) {
	return callObject[queue.VoiceSessionRequest, queue.VoiceSessionResult](
		ctx, c, eriwire.VoiceSessionServiceName(c.agentName), deviceKey, "Ask", req,
	)
}

// StageApproval stages a new approval in ApprovalObject/<approvalID> via Restate Ingress.
func (c *RestateIngressClient) StageApproval(ctx context.Context, approvalID string, req approvals.StageRequest, idempotencyKey ...string) (approvals.Approval, error) {
	return callObject[approvals.StageRequest, approvals.Approval](
		ctx, c, approvals.ApprovalObjectName(c.agentName), approvalID, "Stage", req, idempotencyKey...,
	)
}

// ChooseApproval records an admin's button choice on ApprovalObject/<approvalID> via Restate Ingress.
func (c *RestateIngressClient) ChooseApproval(ctx context.Context, approvalID string, req approvals.ChooseRequest, idempotencyKey ...string) (approvals.Approval, error) {
	return callObject[approvals.ChooseRequest, approvals.Approval](
		ctx, c, approvals.ApprovalObjectName(c.agentName), approvalID, "Choose", req, idempotencyKey...,
	)
}

// CancelApproval cancels a pending approval in ApprovalObject/<approvalID> via Restate Ingress.
func (c *RestateIngressClient) CancelApproval(ctx context.Context, approvalID string, req approvals.CancelRequest, idempotencyKey ...string) (approvals.Approval, error) {
	return callObject[approvals.CancelRequest, approvals.Approval](
		ctx, c, approvals.ApprovalObjectName(c.agentName), approvalID, "Cancel", req, idempotencyKey...,
	)
}

// RefreshApprovalCard dispatches a post-ack card sync on ApprovalObject/<approvalID> via Restate Ingress.
func (c *RestateIngressClient) RefreshApprovalCard(ctx context.Context, approvalID string) error {
	_, err := callObject[restate.Void, restate.Void](
		ctx, c, approvals.ApprovalObjectName(c.agentName), approvalID, "RefreshCard", restate.Void{},
	)
	return err
}
