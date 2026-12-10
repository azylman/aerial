// Package restateclient is the synapse-side Restate ingress invoker.
//
// It carries the frozen chunk-01 payloads (PREvent for PRObject keyed
// repo#prNumber, RepoEvent for RepoObject keyed repo) as JSON over the
// Restate HTTP ingress API. Lifecycle events are one-way sends
// (POST .../<handler>/send) carrying a deterministic Idempotency-Key, so
// synapse never waits behind a handler holding the exclusive object lock
// while it runs effects. Request-response invocations remain only for the
// sync APIs: Register, RetryReadiness and the read-only queries
// (GetDeployView, GetBuildLifecycle, ListRollouts, ResolvePRBySHA).
//
// Unmanaged-PR guard: this package has no BuildRouter send path and
// performs no build-ID resolution. Every event, owned or unmanaged,
// addresses PRObject or RepoObject only; a build ID rides opaquely in
// the payload for the Restate side to decide.
package restateclient

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/ingress"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/githubapi"
	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/pkg/tracing"
)

const errDomain = "synapse.restateclient"

// Frozen PRObject handler surface from chunk-01. SendPREvent rejects any
// handler outside this set without emitting a request.
var prHandlers = map[string]bool{
	prwire.PRHandlerCheckFailed:            true,
	prwire.PRHandlerCheckPassed:            true,
	prwire.PRHandlerCheckRerunRequested:    true,
	prwire.PRHandlerCIRecovered:            true,
	prwire.PRHandlerConflict:               true,
	prwire.PRHandlerDeploySuccess:          true,
	prwire.PRHandlerDeployAttemptFailed:    true,
	prwire.PRHandlerCollaboratorAlert:      true,
	prwire.PRHandlerMerged:                 true,
	prwire.PRHandlerClosed:                 true,
	prwire.PRHandlerReopened:               true,
	prwire.PRHandlerReadyForReview:         true,
	prwire.PRHandlerOpened:                 true,
	prwire.PRHandlerSelfRegistered:         true,
	prwire.PRHandlerRolloutProgress:        true,
	prwire.PRHandlerKustomizationRequested: true,
	prwire.PRHandlerDeployFailed:           true,
	prwire.PRHandlerBuildMetadata:          true,
	prwire.PRHandlerSynchronized:           true,
	prwire.PRHandlerCheckStatus:            true,
	prwire.PRHandlerDeployObserved:         true,
	prwire.PRHandlerReconcileLost:          true,
	prwire.PRHandlerApprovalPassed:         true,
	prwire.PRHandlerAutoMergeDisarmed:      true,
}

// Frozen RepoObject handler surface from chunk-01. SendRepoEvent rejects
// any handler outside this set without emitting a request.
var repoHandlers = map[string]bool{
	prwire.RepoHandlerMainPush:           true,
	prwire.RepoHandlerAutoUpdate:         true,
	prwire.RepoHandlerWorkflowRerun:      true,
	prwire.RepoHandlerGitPush:            true,
	prwire.RepoHandlerImagePromotion:     true,
	prwire.RepoHandlerUntrackedReconcile: true,
}

// SHA-only RepoObject handlers: each wraps the PRObject event it would
// deliver once RepoObject resolves the SHA from its durable index, holding
// the event until the SHA is indexed. The wrapped PRObject handler must be
// one RepoObject accepts for that SHA kind.
var repoSHAHandlers = map[string]map[string]bool{
	prwire.RepoHandlerCheckRunBySHA:    {prwire.PRHandlerCheckFailed: true, prwire.PRHandlerCheckPassed: true, prwire.PRHandlerCheckRerunRequested: true, prwire.PRHandlerCollaboratorAlert: true},
	prwire.RepoHandlerWorkflowRunBySHA: {prwire.PRHandlerCheckFailed: true, prwire.PRHandlerCheckPassed: true, prwire.PRHandlerCheckRerunRequested: true, prwire.PRHandlerCollaboratorAlert: true, prwire.PRHandlerDeployFailed: true},
	prwire.RepoHandlerPushBySHA:        {prwire.PRHandlerMerged: true, prwire.PRHandlerRolloutProgress: true},
}

// ErrInvalidEvent marks a payload rejected before any request: unknown
// handlers and missing keys. No retry can fix it, so IsTerminal reports it.
var ErrInvalidEvent = errors.New("invalid restate event")

// IsTerminal reports whether err can never succeed on retry: an invalid
// payload, a Restate terminal invocation error, or a 4xx ingress rejection
// other than 408 Request Timeout and 429 Too Many Requests. Transport
// failures, 5xx, non-JSON error responses, and an unconfigured client are
// retryable.
func IsTerminal(err error) bool {
	if errors.Is(err, ErrInvalidEvent) || restate.IsTerminalError(err) {
		return true
	}
	ie, ok := errors.AsType[ingress.Error](err)
	if !ok {
		return false
	}
	code := int(ie.Code())
	switch code {
	case http.StatusRequestTimeout, http.StatusTooManyRequests:
		return false
	default:
		return code >= 400 && code < 500
	}
}

type contextKey int

const (
	eventIdentityCtx contextKey = iota
)

// WithEventIdentity binds the identity of the inbound event (GitHub
// delivery ID, deploy idempotency key, kustomization observation) into ctx.
// One-way sends derive their Idempotency-Key from it.
func WithEventIdentity(ctx context.Context, identity string) context.Context {
	return context.WithValue(ctx, eventIdentityCtx, strings.TrimSpace(identity))
}

// EventIdentityFromContext returns the identity bound by WithEventIdentity.
func EventIdentityFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	if val, ok := ctx.Value(eventIdentityCtx).(string); ok {
		return strings.TrimSpace(val)
	}
	return ""
}

// SendIdempotencyKey derives the deterministic Idempotency-Key for one
// one-way send: handler, event identity, and a digest of the exact payload.
// A redelivery of the same event re-sends the same payload and dedups at
// the Restate ingress; two distinct payloads from one event never collide.
// Without an identity the key falls back to handler plus payload digest.
func SendIdempotencyKey(identity, handler string, payload []byte) string {
	sum := sha256.Sum256(payload)
	digest := hex.EncodeToString(sum[:8])
	identity = strings.TrimSpace(identity)
	if identity == "" {
		return handler + ":" + digest
	}
	return handler + ":" + identity + ":" + digest
}

// Client invokes Restate Virtual Object handlers over the ingress HTTP API.
type Client struct {
	baseURL     string
	owner       string
	prService   string
	repoService string
	ingress     *ingress.Client
}

// NewClient constructs a Client for the Restate ingress baseURL (for
// example http://restate.aerial:8080) with explicit Virtual Object service
// names. Empty service names fall back to the frozen PRObject/RepoObject
// defaults. owner qualifies bare repo names before they key an object; with
// an empty owner a bare repo is rejected with ErrInvalidEvent. An empty
// baseURL leaves the client disabled: every send fails closed without
// emitting a request. A nil httpClient gets a default.
func NewClient(baseURL, owner, prService, repoService string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	cleanBaseURL := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	var ic *ingress.Client
	if cleanBaseURL != "" {
		ic = ingress.NewClient(cleanBaseURL, ingress.WithHttpClient(tracing.Client(httpClient)))
	}
	return &Client{
		baseURL:     cleanBaseURL,
		owner:       strings.TrimSpace(owner),
		prService:   strutil.FirstNonEmpty(strings.TrimSpace(prService), prwire.PRObjectServiceName),
		repoService: strutil.FirstNonEmpty(strings.TrimSpace(repoService), prwire.RepoObjectServiceName),
		ingress:     ic,
	}
}

// qualifyRepo owner-qualifies repo with the configured GitHub owner. An
// empty repo, or one still bare because no owner is configured, cannot key
// a Restate object and is rejected before any request.
func (c *Client) qualifyRepo(repo string) (string, error) {
	qualified := githubapi.QualifyRepo(c.owner, repo)
	if qualified == "" {
		return "", oops.In(errDomain).Errorf("%w: repo is required", ErrInvalidEvent)
	}
	if !strings.Contains(qualified, "/") {
		return "", oops.In(errDomain).With("repo", qualified).Errorf("%w: repo %q has no owner and github_owner is unset", ErrInvalidEvent, qualified)
	}
	return qualified, nil
}

// SendPREvent enqueues ev at one frozen PRObject handler for repo#prNumber
// as a one-way send: Restate acknowledges once the invocation is durably
// accepted, never after the handler runs.
// Unmanaged collaborator events and owned events alike address PRObject
// only; the client never resolves a build ID and never signals BuildRouter.
// Every agent's events address the same single PRObject service: ev.Agent is
// an ownership hint carried in the payload, never a routing input.
func (c *Client) SendPREvent(ctx context.Context, handler string, ev prwire.PREvent) error {
	if !prHandlers[handler] {
		return oops.In(errDomain).Errorf("%w: unknown pr handler %q", ErrInvalidEvent, handler)
	}
	if strings.TrimSpace(c.baseURL) == "" {
		return oops.In(errDomain).New("restate is not configured")
	}
	repo, err := c.qualifyRepo(ev.Repo)
	if err != nil {
		return err
	}
	ev.Repo = repo
	if ev.PRNumber <= 0 {
		return oops.In(errDomain).Errorf("%w: pr_number is required", ErrInvalidEvent)
	}
	return c.send(ctx, c.prService, prwire.PRObjectKey(ev.Repo, ev.PRNumber), handler, ev)
}

// SendRepoEvent enqueues ev at one frozen RepoObject handler for repo as a
// one-way send.
func (c *Client) SendRepoEvent(ctx context.Context, handler string, ev prwire.RepoEvent) error {
	if !repoHandlers[handler] {
		return oops.In(errDomain).Errorf("%w: unknown repo handler %q", ErrInvalidEvent, handler)
	}
	if strings.TrimSpace(c.baseURL) == "" {
		return oops.In(errDomain).New("restate is not configured")
	}
	repo, err := c.qualifyRepo(ev.Repo)
	if err != nil {
		return err
	}
	ev.Repo = repo
	return c.send(ctx, c.repoService, prwire.RepoObjectKey(ev.Repo), handler, ev)
}

// SendSHAEvent enqueues one SHA-only event at a RepoObject SHA handler as a
// one-way send. RepoObject resolves the SHA from its own durable index and
// forwards ev.Event to ev.Handler on PRObject; synapse never resolves it.
func (c *Client) SendSHAEvent(ctx context.Context, handler string, ev prwire.SHAEvent) error {
	allowed, ok := repoSHAHandlers[handler]
	if !ok {
		return oops.In(errDomain).Errorf("%w: unknown repo sha handler %q", ErrInvalidEvent, handler)
	}
	if !allowed[ev.Handler] {
		return oops.In(errDomain).Errorf("%w: pr handler %q is not routable by %s", ErrInvalidEvent, ev.Handler, handler)
	}
	if strings.TrimSpace(c.baseURL) == "" {
		return oops.In(errDomain).New("restate is not configured")
	}
	repo, err := c.qualifyRepo(ev.Repo)
	if err != nil {
		return err
	}
	ev.Repo = repo
	ev.SHA = strings.TrimSpace(ev.SHA)
	if ev.SHA == "" || prwire.IsZeroSHA(ev.SHA) {
		return oops.In(errDomain).Errorf("%w: sha is required", ErrInvalidEvent)
	}
	ev.Event.Repo = ev.Repo
	return c.send(ctx, c.repoService, prwire.RepoObjectKey(ev.Repo), handler, ev)
}

// SendDeployAlertToRouter enqueues ev at PRDeployRouter.HandleDeployAlert as a
// one-way service send.
func (c *Client) SendDeployAlertToRouter(ctx context.Context, ev prwire.DeployAlertEvent) error {
	if strings.TrimSpace(c.baseURL) == "" {
		return oops.In(errDomain).New("restate is not configured")
	}
	ev.Event = strings.TrimSpace(ev.Event)
	if ev.Event == "" {
		return oops.In(errDomain).Errorf("%w: event is required", ErrInvalidEvent)
	}
	ev.Repo = strings.TrimSpace(ev.Repo)
	hasInvolved := ev.InvolvedObject != nil && strings.TrimSpace(ev.InvolvedObject.Name) != ""
	if ev.Repo != "" {
		repo, err := c.qualifyRepo(ev.Repo)
		if err != nil {
			return err
		}
		ev.Repo = repo
	} else if !hasInvolved {
		return oops.In(errDomain).Errorf("%w: repo or involved_object.name is required", ErrInvalidEvent)
	}
	return c.sendService(ctx, prwire.PRDeployRouterServiceName, prwire.DeployRouterHandlerAlert, ev)
}

// SendPRDeployAlert enqueues ev at PRObject.HandleDeployAlert as a one-way send.
func (c *Client) SendPRDeployAlert(ctx context.Context, ev prwire.DeployAlertEvent) error {
	if strings.TrimSpace(c.baseURL) == "" {
		return oops.In(errDomain).New("restate is not configured")
	}
	ev.Event = strings.TrimSpace(ev.Event)
	if ev.Event == "" {
		return oops.In(errDomain).Errorf("%w: event is required", ErrInvalidEvent)
	}
	repo, err := c.qualifyRepo(ev.Repo)
	if err != nil {
		return err
	}
	ev.Repo = repo
	if ev.PRNumber <= 0 {
		return oops.In(errDomain).Errorf("%w: pr_number is required", ErrInvalidEvent)
	}
	return c.send(ctx, c.prService, prwire.PRObjectKey(ev.Repo, ev.PRNumber), prwire.PRHandlerDeployAlert, ev)
}

// SendPRMainWorkflowRun enqueues ev at PRObject.HandleMainWorkflowRun as a one-way send.
func (c *Client) SendPRMainWorkflowRun(ctx context.Context, ev prwire.MainWorkflowRunEvent) error {
	if strings.TrimSpace(c.baseURL) == "" {
		return oops.In(errDomain).New("restate is not configured")
	}
	repo, err := c.qualifyRepo(ev.Repo)
	if err != nil {
		return err
	}
	ev.Repo = repo
	if ev.PRNumber <= 0 {
		return oops.In(errDomain).Errorf("%w: pr_number is required", ErrInvalidEvent)
	}
	ev.HeadSHA = strings.TrimSpace(ev.HeadSHA)
	if ev.HeadSHA == "" || prwire.IsZeroSHA(ev.HeadSHA) {
		return oops.In(errDomain).Errorf("%w: head_sha is required", ErrInvalidEvent)
	}
	return c.send(ctx, c.prService, prwire.PRObjectKey(ev.Repo, ev.PRNumber), prwire.PRHandlerMainWorkflowRun, ev)
}

// SendPRBuildMetadataRefresh enqueues ev at PRObject.HandleBuildMetadataRefresh as a one-way send.
func (c *Client) SendPRBuildMetadataRefresh(ctx context.Context, ev prwire.BuildMetadataRefreshEvent) error {
	if strings.TrimSpace(c.baseURL) == "" {
		return oops.In(errDomain).New("restate is not configured")
	}
	repo, err := c.qualifyRepo(ev.Repo)
	if err != nil {
		return err
	}
	ev.Repo = repo
	if ev.PRNumber <= 0 {
		return oops.In(errDomain).Errorf("%w: pr_number is required", ErrInvalidEvent)
	}
	ev.HeadSHA = strings.TrimSpace(ev.HeadSHA)
	if ev.HeadSHA == "" || prwire.IsZeroSHA(ev.HeadSHA) {
		return oops.In(errDomain).Errorf("%w: head_sha is required", ErrInvalidEvent)
	}
	if ev.RunID <= 0 {
		return oops.In(errDomain).Errorf("%w: run_id is required", ErrInvalidEvent)
	}
	return c.send(ctx, c.prService, prwire.PRObjectKey(ev.Repo, ev.PRNumber), prwire.PRHandlerBuildMetadataRefresh, ev)
}

// SendRepoDeployAlertBySHA enqueues ev at RepoObject.HandleDeployAlertBySHA as a one-way send.
func (c *Client) SendRepoDeployAlertBySHA(ctx context.Context, ev prwire.DeployAlertEvent) error {
	if strings.TrimSpace(c.baseURL) == "" {
		return oops.In(errDomain).New("restate is not configured")
	}
	ev.Event = strings.TrimSpace(ev.Event)
	if ev.Event == "" {
		return oops.In(errDomain).Errorf("%w: event is required", ErrInvalidEvent)
	}
	repo, err := c.qualifyRepo(ev.Repo)
	if err != nil {
		return err
	}
	ev.Repo = repo
	ev.CommitSHA = strings.TrimSpace(ev.CommitSHA)
	if ev.CommitSHA == "" || prwire.IsZeroSHA(ev.CommitSHA) {
		return oops.In(errDomain).Errorf("%w: commit_sha is required", ErrInvalidEvent)
	}
	return c.send(ctx, c.repoService, prwire.RepoObjectKey(ev.Repo), prwire.RepoHandlerDeployAlertBySHA, ev)
}

// SendRepoMainWorkflowRunBySHA enqueues ev at RepoObject.HandleMainWorkflowRunBySHA as a one-way send.
func (c *Client) SendRepoMainWorkflowRunBySHA(ctx context.Context, ev prwire.MainWorkflowRunEvent) error {
	if strings.TrimSpace(c.baseURL) == "" {
		return oops.In(errDomain).New("restate is not configured")
	}
	repo, err := c.qualifyRepo(ev.Repo)
	if err != nil {
		return err
	}
	ev.Repo = repo
	ev.HeadSHA = strings.TrimSpace(ev.HeadSHA)
	if ev.HeadSHA == "" || prwire.IsZeroSHA(ev.HeadSHA) {
		return oops.In(errDomain).Errorf("%w: head_sha is required", ErrInvalidEvent)
	}
	return c.send(ctx, c.repoService, prwire.RepoObjectKey(ev.Repo), prwire.RepoHandlerMainWorkflowRunBySHA, ev)
}

// callObject invokes one request-response Virtual Object handler without an
// Idempotency-Key.
func callObject[Req, Resp any](ctx context.Context, c *Client, service, key, handler string, req Req) (Resp, error) {
	var zero Resp
	if c.ingress == nil {
		return zero, oops.In(errDomain).New("restate is not configured")
	}
	out, err := ingress.Object[Req, Resp](
		c.ingress, url.PathEscape(service), url.PathEscape(key), handler,
	).Request(ctx, req)
	if err != nil {
		return zero, wrapIngressError(err)
	}
	return out, nil
}

// ResolvePRBySHA invokes the shared, read-only RepoObject.ResolvePRBySHA
// lookup. It records nothing.
func (c *Client) ResolvePRBySHA(ctx context.Context, repo, sha string) (prwire.ResolveSHAResponse, error) {
	if c.ingress == nil {
		return prwire.ResolveSHAResponse{}, oops.In(errDomain).New("restate is not configured")
	}
	repo, err := c.qualifyRepo(repo)
	if err != nil {
		return prwire.ResolveSHAResponse{}, err
	}
	sha = strings.TrimSpace(sha)
	if sha == "" {
		return prwire.ResolveSHAResponse{}, oops.In(errDomain).Errorf("%w: sha is required", ErrInvalidEvent)
	}
	type resolveSHARequest struct {
		Repo string `json:"repo"`
		SHA  string `json:"sha"`
	}
	return callObject[resolveSHARequest, prwire.ResolveSHAResponse](
		ctx, c, c.repoService, prwire.RepoObjectKey(repo), prwire.RepoHandlerResolvePRBySHA, resolveSHARequest{Repo: repo, SHA: sha},
	)
}

// GetDeployView invokes the shared, read-only PRObject.GetDeployView query.
func (c *Client) GetDeployView(ctx context.Context, repo string, prNumber int) (prwire.DeployView, error) {
	return queryPR[prwire.DeployView](ctx, c, repo, prNumber, prwire.PRHandlerGetDeployView)
}

// queryPR invokes one shared, read-only PRObject query that takes no input.
func queryPR[T any](ctx context.Context, c *Client, repo string, prNumber int, handler string) (T, error) {
	var zero T
	if c.ingress == nil {
		return zero, oops.In(errDomain).New("restate is not configured")
	}
	repo, err := c.qualifyRepo(repo)
	if err != nil {
		return zero, err
	}
	if prNumber <= 0 {
		return zero, oops.In(errDomain).Errorf("%w: pr_number is required", ErrInvalidEvent)
	}
	return callObject[struct{}, T](ctx, c, c.prService, prwire.PRObjectKey(repo, prNumber), handler, struct{}{})
}

// RolloutIndexKey is the RepoObject key holding the cross-repo rollout
// index; it mirrors prstate.RolloutIndexKey.
const RolloutIndexKey = "_rollouts"

// ListRollouts invokes the shared, read-only RepoObject.ListRollouts query
// on the rollout index: every PR deploying with recorded Kustomization
// requests, across repos.
func (c *Client) ListRollouts(ctx context.Context) ([]prwire.RolloutRef, error) {
	type listRolloutsResponse struct {
		Rollouts []prwire.RolloutRef `json:"rollouts"`
	}
	out, err := callObject[struct{}, listRolloutsResponse](ctx, c, c.repoService, RolloutIndexKey, prwire.RepoHandlerListRollouts, struct{}{})
	if err != nil {
		return nil, err
	}
	return out.Rollouts, nil
}

// Register invokes PRObject.Register (request-response, exclusive) and
// returns the resolved target ID. Owner mismatches (409) and invalid
// requests (400) come back as terminal ingress.Error values.
func (c *Client) Register(ctx context.Context, req prwire.RegisterRequest) (prwire.RegisterResponse, error) {
	if c.ingress == nil {
		return prwire.RegisterResponse{}, oops.In(errDomain).New("restate is not configured")
	}
	repo, err := c.qualifyRepo(req.Repo)
	if err != nil {
		return prwire.RegisterResponse{}, err
	}
	req.Repo = repo
	if req.PRNumber <= 0 {
		return prwire.RegisterResponse{}, oops.In(errDomain).Errorf("%w: pr_number is required", ErrInvalidEvent)
	}
	return callObject[prwire.RegisterRequest, prwire.RegisterResponse](
		ctx, c, c.prService, prwire.PRObjectKey(req.Repo, req.PRNumber), prwire.PRHandlerRegister, req,
	)
}

// GetBuildLifecycle invokes the shared, read-only PRObject.GetBuildLifecycle
// query. A PR Restate has never seen yields the zero lifecycle.
func (c *Client) GetBuildLifecycle(ctx context.Context, repo string, prNumber int) (prwire.BuildLifecycle, error) {
	return queryPR[prwire.BuildLifecycle](ctx, c, repo, prNumber, prwire.PRHandlerGetBuildLifecycle)
}

// RetryReadiness invokes PRObject.RetryReadiness (request-response,
// exclusive) and returns the 409/202 readiness decision. A missing merge
// SHA comes back as a terminal 400 ingress.Error, a fenced caller not
// authorized for the stored owner as a terminal 409.
func (c *Client) RetryReadiness(ctx context.Context, repo string, prNumber int, req prwire.RetryReadinessRequest) (prwire.RetryReadinessResponse, error) {
	if c.ingress == nil {
		return prwire.RetryReadinessResponse{}, oops.In(errDomain).New("restate is not configured")
	}
	repo, err := c.qualifyRepo(repo)
	if err != nil {
		return prwire.RetryReadinessResponse{}, err
	}
	if prNumber <= 0 {
		return prwire.RetryReadinessResponse{}, oops.In(errDomain).Errorf("%w: pr_number is required", ErrInvalidEvent)
	}
	return callObject[prwire.RetryReadinessRequest, prwire.RetryReadinessResponse](
		ctx, c, c.prService, prwire.PRObjectKey(repo, prNumber), prwire.PRHandlerRetryReadiness, req,
	)
}

func (c *Client) sendService(ctx context.Context, service, handler string, payload any) error {
	keyBytes, err := json.Marshal(idempotencyPayload(payload))
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "marshal restate idempotency payload")
	}
	idKey := SendIdempotencyKey(EventIdentityFromContext(ctx), handler, keyBytes)
	var opts []ingress.SendOption
	if strings.TrimSpace(idKey) != "" {
		opts = append(opts, restate.WithIdempotencyKey(idKey))
	}
	_, err = ingress.ServiceSend[any](c.ingress, url.PathEscape(service), handler).Send(ctx, payload, opts...)
	if err != nil {
		return wrapIngressError(err)
	}
	return nil
}

func (c *Client) send(ctx context.Context, service, key, handler string, payload any) error {
	keyBytes, err := json.Marshal(idempotencyPayload(payload))
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "marshal restate idempotency payload")
	}
	idKey := SendIdempotencyKey(EventIdentityFromContext(ctx), handler, keyBytes)
	var opts []ingress.SendOption
	if strings.TrimSpace(idKey) != "" {
		opts = append(opts, restate.WithIdempotencyKey(idKey))
	}
	_, err = ingress.ObjectSend[any](c.ingress, url.PathEscape(service), url.PathEscape(key), handler).Send(ctx, payload, opts...)
	if err != nil {
		return wrapIngressError(err)
	}
	return nil
}

func wrapIngressError(err error) error {
	if _, ok := errors.AsType[ingress.Error](err); ok {
		return err
	}
	return oops.In(errDomain).Wrapf(err, "restate ingress request failed")
}

// idempotencyPayload strips wall-clock noise from a payload before it is
// digested into the Idempotency-Key: kustomization requested_at stamps and
// fact occurred_at stamps are minted per attempt, so a retried event must
// still dedup at the ingress (the first accepted request wins). Every other
// payload digests as sent.
func idempotencyPayload(payload any) any {
	switch ev := payload.(type) {
	case prwire.BuildMetadataRefreshEvent:
		if ev.CheckUpdatedFact != nil {
			f := *ev.CheckUpdatedFact
			f.OccurredAt = time.Time{}
			ev.CheckUpdatedFact = &f
		}
		return ev
	case prwire.PREvent:
		if len(ev.KustomizationRequests) == 0 && len(ev.Facts) == 0 {
			return payload
		}
		if len(ev.KustomizationRequests) > 0 {
			stripped := make(map[string]prwire.KustomizationRequest, len(ev.KustomizationRequests))
			for name, req := range ev.KustomizationRequests {
				req.RequestedAt = ""
				stripped[name] = req
			}
			ev.KustomizationRequests = stripped
		}
		if len(ev.Facts) > 0 {
			facts := make([]prwire.PRLifecycleEvent, len(ev.Facts))
			for i, f := range ev.Facts {
				f.OccurredAt = time.Time{}
				facts[i] = f
			}
			ev.Facts = facts
		}
		return ev
	default:
		return payload
	}
}
