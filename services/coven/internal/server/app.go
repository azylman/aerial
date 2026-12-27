package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	restate "github.com/restatedev/sdk-go"
	ingress "github.com/restatedev/sdk-go/ingress"
	restateserver "github.com/restatedev/sdk-go/server"
	"github.com/samber/oops"
	"gopkg.in/yaml.v3"

	"github.com/azylman/aerial/pkg/configrepo"
	"github.com/azylman/aerial/pkg/githubauth"
	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/k8sauth"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/restatekit"
	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
)

const errDomain = "coven.server"

var newCovenBusFn = func(ctx context.Context, busURL string) (pubsub.Bus, error) {
	return pubsub.NewJetStreamBus(ctx, busURL)
}

func initCovenJetStream(ctx context.Context, worker *Worker, natsURL string) pubsub.Bus {
	return initCovenJetStreamWithFactory(ctx, worker, natsURL, newCovenBusFn)
}

// dispatchCovenExtract forwards thread fact extraction to the CovenThread Virtual Object.
// Invocations are dispatched asynchronously to Restate (/send) with a message-scoped idempotency key
// (coven:extract:<scopedKey>:<msgID>), so slow extractions never cause HTTP client timeouts or duplicate
// in-flight runs on redelivery. When no stable message ID is present, the Idempotency-Key header is omitted
// so distinct events are never collapsed.
func dispatchCovenExtract(ctx context.Context, worker *Worker, targetAgent, threadID string, msgKey ...string) error {
	if worker == nil {
		return nil
	}

	cleanIngress := strings.TrimRight(strings.TrimSpace(worker.RestateIngressURL()), "/")
	ic := ingress.NewClient(cleanIngress, ingress.WithHttpClient(tracing.Client(worker.HTTPClient())))
	scopedKey := config.ScopedThreadKey(targetAgent, threadID)
	req := ExtractJobRequest{
		ThreadID: threadID,
		Agent:    targetAgent,
	}
	var opts []ingress.SendOption
	if len(msgKey) > 0 && strings.TrimSpace(msgKey[0]) != "" {
		opts = append(opts, restate.WithIdempotencyKey(fmt.Sprintf("coven:extract:%s:%s", scopedKey, strings.TrimSpace(msgKey[0]))))
	}
	_, err := ingress.ObjectSend[ExtractJobRequest](ic, "CovenThread", url.PathEscape(scopedKey), "Extract").Send(ctx, req, opts...)
	return err
}

func nakExtractJob(ctx context.Context, msg pubsub.Message, label string, err error) error {
	if msg != nil {
		if nakErr := msg.NakWithDelay(pubsub.NakBackoff(msg.NumDelivered(), covenMaxNakDelay)); nakErr != nil {
			slog.WarnContext(ctx, "[Coven] error naking "+label, "error", nakErr)
		}
	}
	return err
}

func shouldFanOutHindsight(worker *Worker, targetAgent string) bool {
	return worker != nil &&
		config.NormalizeStack(targetAgent) == config.NormalizeStack(worker.Stack()) &&
		worker.reloadHindsightConfig().Enabled
}

func handleCovenExtractJob(ctx context.Context, msg pubsub.Message, worker *Worker) error {
	var args CovenExtractJobArgs
	if err := json.Unmarshal(msg.Data(), &args); err != nil {
		slog.ErrorContext(ctx, "[Coven] error unmarshaling coven extract job", "error", err)
		if termErr := msg.Term(); termErr != nil {
			slog.WarnContext(ctx, "[Coven] error terming coven extract job", "error", termErr)
		}
		return nil
	}
	threadID := strings.TrimSpace(args.ThreadID)
	targetAgent := args.EffectiveAgent()
	if subjectAgent, subjThread, ok := ParseCovenExtractSubject(msg.Subject()); ok {
		targetAgent = subjectAgent
		if threadID == "" {
			threadID = subjThread
		}
	}
	if threadID == "" {
		if termErr := msg.Term(); termErr != nil {
			slog.WarnContext(ctx, "[Coven] error terming empty thread coven extract job", "error", termErr)
		}
		return nil
	}
	if !k8sauth.IsValidAgentSlug(strings.TrimSpace(targetAgent)) {
		slog.WarnContext(ctx, "[Coven] invalid agent slug in coven extract job", "agent", targetAgent)
		if termErr := msg.Term(); termErr != nil {
			slog.WarnContext(ctx, "[Coven] error terming invalid agent slug coven extract job", "error", termErr)
		}
		return nil
	}
	if worker != nil {
		isAll := strings.EqualFold(strings.TrimSpace(worker.Role()), "all")
		if !isAll && config.NormalizeStack(targetAgent) != config.NormalizeStack(worker.Stack()) {
			return nil
		}
	}
	var msgKey string
	if msg != nil && msg.Header() != nil {
		msgKey = strings.TrimSpace(msg.Header().Get(pubsub.HeaderMsgID))
	}
	if err := dispatchCovenExtract(ctx, worker, targetAgent, threadID, msgKey); err != nil {
		return nakExtractJob(ctx, msg, "coven extract job", err)
	}
	if shouldFanOutHindsight(worker, targetAgent) {
		if err := dispatchHindsightExtract(ctx, worker, targetAgent, threadID, msgKey); err != nil {
			return nakExtractJob(ctx, msg, "hindsight extract job", err)
		}
	}
	return nil
}

func covenTranscriptsIndexedDurable(stack string) string {
	s := config.NormalizeStack(stack)
	if s == config.DefaultStack {
		return "coven-transcripts-indexed"
	}
	return "coven-transcripts-indexed-" + s
}

func covenExtractDurable(stack string) string {
	s := config.NormalizeStack(stack)
	if s == config.DefaultStack {
		return "coven-extract"
	}
	return "coven-extract-" + s
}

func covenExtractSubjectFilter(stack string, role ...string) string {
	if len(role) > 0 && strings.EqualFold(strings.TrimSpace(role[0]), "all") {
		return "aerial.coalesced.coven_extract.>"
	}
	s := config.NormalizeStack(stack)
	if s == config.DefaultStack {
		return "aerial.coalesced.coven_extract.>"
	}
	return SubjectCovenExtractCoalescedForAgent(s, ">")
}

func subscribeCovenTranscriptsIndexed(ctx context.Context, b pubsub.Bus, stack string, role ...string) error {
	if b == nil {
		return nil
	}
	subject := pubsub.SubjectAerialTurnPrefix + "transcripts_indexed"
	durable := covenTranscriptsIndexedDurable(stack)
	userRole := ""
	if len(role) > 0 {
		userRole = strings.TrimSpace(role[0])
	}
	_, err := b.Subscribe(ctx, subject, durable, newTranscriptsIndexedHandler(b, stack, userRole))
	if err != nil {
		log.Printf("[Coven] warning: failed to subscribe %s: %v", durable, err)
		return err
	}
	log.Printf("[Coven] Subscribed %s durable consumer to %s", durable, subject)
	return nil
}

func subscribeCovenExtract(ctx context.Context, b pubsub.Bus, worker *Worker) error {
	if b == nil || worker == nil {
		return nil
	}
	stack := worker.Stack()
	subject := covenExtractSubjectFilter(stack, worker.Role())
	durable := covenExtractDurable(stack)
	_, err := b.Subscribe(ctx, subject, durable, func(msgCtx context.Context, msg pubsub.Message) error {
		return handleCovenExtractJob(msgCtx, msg, worker)
	})
	if err != nil {
		log.Printf("[Coven] warning: failed to subscribe %s: %v", durable, err)
		return err
	}
	log.Printf("[Coven] Subscribed %s durable consumer to %s", durable, subject)
	return nil
}

type covenConsumers struct {
	subscribedTranscriptsIndexed bool
	subscribedExtract            bool
}

func (c *covenConsumers) subscribeAll(ctx context.Context, b pubsub.Bus, worker *Worker) error {
	if b == nil || worker == nil {
		return nil
	}
	if err := pubsub.EnsureCoreStreams(ctx, b); err != nil {
		log.Printf("[Coven] warning: failed to ensure core streams: %v", err)
	}
	if !c.subscribedTranscriptsIndexed {
		if err := subscribeCovenTranscriptsIndexed(ctx, b, worker.Stack(), worker.Role()); err != nil {
			return err
		}
		c.subscribedTranscriptsIndexed = true
	}
	if !c.subscribedExtract {
		if err := subscribeCovenExtract(ctx, b, worker); err != nil {
			return err
		}
		c.subscribedExtract = true
	}
	return nil
}

var subscribeRetryIntervalNs atomic.Int64

func init() {
	subscribeRetryIntervalNs.Store(int64(5 * time.Second))
}

func getSubscribeRetryInterval() time.Duration {
	return time.Duration(subscribeRetryIntervalNs.Load())
}

func retrySubscribeCovenConsumers(ctx context.Context, b pubsub.Bus, worker *Worker, consumers *covenConsumers) {
	ticker := time.NewTicker(getSubscribeRetryInterval())
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := consumers.subscribeAll(ctx, b, worker); err == nil {
				log.Println("[Coven] Subscribed coven consumers on retry")
				return
			}
		}
	}
}

func initCovenJetStreamWithFactory(ctx context.Context, worker *Worker, natsURL string, factory func(ctx context.Context, busURL string) (pubsub.Bus, error)) pubsub.Bus {
	natsURL = strings.TrimSpace(natsURL)
	if natsURL == "" {
		return nil
	}
	b, err := factory(ctx, natsURL)
	if err != nil {
		log.Printf("[Coven] warning: failed to connect to nats at %s: %v", natsURL, err)
		return nil
	}
	if worker != nil {
		consumers := &covenConsumers{}
		if subErr := consumers.subscribeAll(ctx, b, worker); subErr != nil {
			log.Printf("[Coven] warning: failed initial coven consumers subscription: %v; will retry in background", subErr)
			go retrySubscribeCovenConsumers(ctx, b, worker, consumers)
		}
	}
	return b
}

// NewRestateServer binds the Coven Virtual Objects and Services and returns a Restate server.
func NewRestateServer(thread *CovenThread, dreamer *CovenDreamer, backfill *CovenEmailBackfill, relationships *CovenRelationships, relBackfill *CovenRelationshipsBackfill, hindsightRetain *HindsightRetainService, hindsightThread *HindsightThread, hindsightIngest *HindsightIngest, hindsightBackfill *HindsightBackfill) *restateserver.Restate {
	tenMin := []restate.ServiceDefinitionOption{
		restate.WithInactivityTimeout(10 * time.Minute),
		restate.WithAbortTimeout(10 * time.Minute),
	}
	oneHour := []restate.ServiceDefinitionOption{
		restate.WithInactivityTimeout(1 * time.Hour),
		restate.WithAbortTimeout(1 * time.Hour),
	}
	srv := restateserver.NewRestate()
	if thread != nil {
		threadOpts := append(append([]restate.ServiceDefinitionOption(nil), tenMin...),
			restate.WithInvocationRetryPolicy(restate.KillOnMaxAttempts()),
		)
		srv = srv.Bind(restate.Reflect(thread, threadOpts...))
	}
	if dreamer != nil {
		srv = srv.Bind(restate.Reflect(dreamer, oneHour...))
	}
	if relationships != nil {
		srv = srv.Bind(restate.Reflect(relationships, oneHour...))
	}
	if relBackfill != nil {
		srv = srv.Bind(restate.Reflect(relBackfill, oneHour...))
	}
	if backfill != nil {
		srv = srv.Bind(restate.Reflect(backfill, tenMin...))
	}
	if hindsightRetain != nil {
		srv = srv.Bind(restate.Reflect(hindsightRetain, tenMin...))
	}
	if hindsightThread != nil {
		srv = srv.Bind(restate.Reflect(hindsightThread, tenMin...))
	}
	if hindsightIngest != nil {
		srv = srv.Bind(restate.Reflect(hindsightIngest, oneHour...))
	}
	if hindsightBackfill != nil {
		srv = srv.Bind(restate.Reflect(hindsightBackfill, oneHour...))
	}
	return srv
}

func startRestateServer(ctx context.Context, cfg *config.Config, thread *CovenThread, dreamer *CovenDreamer, backfill *CovenEmailBackfill, relationships *CovenRelationships, relBackfill *CovenRelationshipsBackfill, hindsightRetain *HindsightRetainService, hindsightThread *HindsightThread, hindsightIngest *HindsightIngest, hindsightBackfill *HindsightBackfill) (net.Listener, *http.Server, <-chan error, error) {
	restateSrv := NewRestateServer(thread, dreamer, backfill, relationships, relBackfill, hindsightRetain, hindsightThread, hindsightIngest, hindsightBackfill)
	restateHandler, err := restateSrv.Handler()
	if err != nil {
		return nil, nil, nil, oops.In(errDomain).Wrapf(err, "create restate handler")
	}

	restatePort := strings.TrimSpace(cfg.RestatePort)
	if restatePort == "" {
		restatePort = config.DefaultRestatePort
	}
	return restatekit.StartServer(ctx, ":"+restatePort, restateHandler)
}

// runWorkerAfterRegistration registers coven with Restate, then (when startWorker) starts the worker,
// which arms CovenDreamer and CovenRelationships. Arming before registration would hit "service not found" at ingress.
func runWorkerAfterRegistration(ctx context.Context, client *http.Client, adminURL, advertiseURL string, backoff time.Duration, worker *Worker, startWorker bool) error {
	if strings.TrimSpace(adminURL) == "" || strings.TrimSpace(advertiseURL) == "" {
		log.Printf("[Coven] Restate admin or advertise URL empty; skipping deployment registration")
	} else {
		err := restatekit.RegisterDeploymentWithRetry(ctx, client, adminURL, advertiseURL, restatekit.RegisterRetryOptions{
			InitialBackoff: backoff,
			OnError: func(err error, nextBackoff time.Duration) {
				log.Printf("[Coven] warning: Restate deployment registration failed: %v; retrying in %s", err, nextBackoff)
			},
		})
		if err != nil {
			return err
		}
		RestateRegistered.Set(1)
		log.Printf("[Coven] Registered Restate deployment %s with %s", strings.TrimSpace(advertiseURL), strings.TrimSpace(adminURL))
	}
	if !startWorker || worker == nil {
		return nil
	}
	return worker.Start(ctx)
}

// errRestateIngressRequired is returned at startup when no Restate ingress URL is configured:
// extraction and dreaming only run as Restate Virtual Objects.
var errRestateIngressRequired = errors.New("config: restate_ingress_url is required (coven runs extraction and dreaming only through Restate)")

// validateRestateIngress fails startup when the Restate ingress URL is empty.
func validateRestateIngress(ingressURL string) error {
	if strings.TrimSpace(ingressURL) == "" {
		return errRestateIngressRequired
	}
	return nil
}

// adminExtractIdempotencyKey names an admin-triggered extraction by the caller's request ID
// (admin:extract:<stack>:<request id>). Without a request ID the key is empty and the
// Idempotency-Key header is omitted, so distinct admin calls are never collapsed.
func adminExtractIdempotencyKey(stack, requestID string) string {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return ""
	}
	return fmt.Sprintf("admin:extract:%s:%s", config.NormalizeStack(stack), requestID)
}

// newExtractFn returns the admin extract hook: it sends the thread to its CovenThread object.
func newExtractFn(cfg *config.Config, worker *Worker) func(context.Context, string, string) error {
	return func(extractCtx context.Context, threadID, requestID string) error {
		var targetAgent, cleanThread string
		if strings.Contains(threadID, "/") {
			targetAgent, cleanThread = config.ParseScopedThreadKey(threadID)
		} else {
			targetAgent = cfg.EffectiveStack()
			cleanThread = strings.TrimSpace(threadID)
		}
		scopedKey := config.ScopedThreadKey(targetAgent, cleanThread)
		cleanIngress := strings.TrimRight(strings.TrimSpace(cfg.RestateIngressURL), "/")
		var client *http.Client
		if worker != nil {
			client = worker.HTTPClient()
		}
		ic := ingress.NewClient(cleanIngress, ingress.WithHttpClient(tracing.Client(client)))
		req := ExtractJobRequest{
			ThreadID: cleanThread,
			Agent:    targetAgent,
		}
		var opts []ingress.SendOption
		if key := adminExtractIdempotencyKey(targetAgent, requestID); key != "" {
			opts = append(opts, restate.WithIdempotencyKey(key))
		}
		_, postErr := ingress.ObjectSend[ExtractJobRequest](ic, "CovenThread", url.PathEscape(scopedKey), "Extract").Send(extractCtx, req, opts...)
		return postErr
	}
}

func adminBackfillIdempotencyKey(action, stack, requestID string) string {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return ""
	}
	return fmt.Sprintf("admin:email-backfill:%s:%s:%s", action, config.NormalizeStack(stack), requestID)
}

func adminRelBackfillIdempotencyKey(action, stack, requestID string) string {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return ""
	}
	return fmt.Sprintf("admin:relationships-backfill:%s:%s:%s", action, config.NormalizeStack(stack), requestID)
}

func restateIngressClient(cleanIngress string, worker *Worker) *ingress.Client {
	var client *http.Client
	if worker != nil {
		client = worker.HTTPClient()
	}
	return ingress.NewClient(cleanIngress, ingress.WithHttpClient(tracing.Client(client)))
}

type restateBackfillClient[StartReq, StatusReq, CancelReq, Resp any] struct {
	serviceName string
	keyPrefix   string
	stack       string
	ingressURL  string
	worker      *Worker
}

func (c restateBackfillClient[StartReq, StatusReq, CancelReq, Resp]) client() *ingress.Client {
	return restateIngressClient(c.ingressURL, c.worker)
}

func (c restateBackfillClient[StartReq, StatusReq, CancelReq, Resp]) requestOpts(action, requestID string) []ingress.RequestOption {
	requestID = strings.TrimSpace(requestID)
	if requestID == "" {
		return nil
	}
	return []ingress.RequestOption{restate.WithIdempotencyKey(fmt.Sprintf("%s:%s:%s:%s", c.keyPrefix, action, config.NormalizeStack(c.stack), requestID))}
}

func (c restateBackfillClient[StartReq, StatusReq, CancelReq, Resp]) start(ctx context.Context, req StartReq, requestID string) (Resp, error) {
	return ingress.Object[StartReq, Resp](c.client(), c.serviceName, url.PathEscape(c.stack), "Start").Request(ctx, req, c.requestOpts("start", requestID)...)
}

func (c restateBackfillClient[StartReq, StatusReq, CancelReq, Resp]) status(ctx context.Context) (Resp, error) {
	var zeroReq StatusReq
	return ingress.Object[StatusReq, Resp](c.client(), c.serviceName, url.PathEscape(c.stack), "Status").Request(ctx, zeroReq)
}

func (c restateBackfillClient[StartReq, StatusReq, CancelReq, Resp]) cancel(ctx context.Context, requestID string) (Resp, error) {
	var zeroReq CancelReq
	return ingress.Object[CancelReq, Resp](c.client(), c.serviceName, url.PathEscape(c.stack), "Cancel").Request(ctx, zeroReq, c.requestOpts("cancel", requestID)...)
}

func newBackfillHooks(cfg *config.Config, worker *Worker) BackfillHooks {
	c := restateBackfillClient[StartBackfillRequest, StatusBackfillRequest, CancelBackfillRequest, EmailBackfillStatus]{
		serviceName: "CovenEmailBackfill",
		keyPrefix:   "admin:email-backfill",
		stack:       cfg.EffectiveStack(),
		ingressURL:  strings.TrimRight(strings.TrimSpace(cfg.RestateIngressURL), "/"),
		worker:      worker,
	}
	return BackfillHooks{Start: c.start, Status: c.status, Cancel: c.cancel}
}

func newRelationshipBackfillHooks(cfg *config.Config, worker *Worker) RelationshipBackfillHooks {
	c := restateBackfillClient[StartRelationshipBackfillRequest, StatusRelationshipBackfillRequest, CancelRelationshipBackfillRequest, RelationshipBackfillState]{
		serviceName: "CovenRelationshipsBackfill",
		keyPrefix:   "admin:relationships-backfill",
		stack:       cfg.EffectiveStack(),
		ingressURL:  strings.TrimRight(strings.TrimSpace(cfg.RestateIngressURL), "/"),
		worker:      worker,
	}
	return RelationshipBackfillHooks{Start: c.start, Status: c.status, Cancel: c.cancel}
}

func newHindsightBackfillHooks(cfg *config.Config, worker *Worker) HindsightBackfillHooks {
	c := restateBackfillClient[StartHindsightBackfillRequest, StatusHindsightBackfillRequest, CancelHindsightBackfillRequest, HindsightBackfillStatus]{
		serviceName: hindsightBackfillObjectName,
		keyPrefix:   "admin:hindsight-backfill",
		stack:       cfg.EffectiveStack(),
		ingressURL:  strings.TrimRight(strings.TrimSpace(cfg.RestateIngressURL), "/"),
		worker:      worker,
	}
	return HindsightBackfillHooks{Start: c.start, Status: c.status, Cancel: c.cancel}
}

const githubCredentialReloadInterval = 30 * time.Second

type covenGitHubYAML struct {
	GitHubAppID             string  `yaml:"github_app_id"`
	GitHubAppInstallationID string  `yaml:"github_app_installation_id"`
	GitHubCredential        *string `yaml:"github_credential"`
}

func normalizeGitHubCredential(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case githubauth.SourcePAT:
		return githubauth.SourcePAT
	default:
		return githubauth.SourceApp
	}
}

// reloadableGitHubTokenSource wraps githubauth.TokenSource and periodically
// re-reads coven.yaml (at most every githubCredentialReloadInterval) so updates
// to github_app_id, github_app_installation_id, or github_credential take
// effect without a pod restart. On read/parse errors it keeps the last good
// configuration.
type reloadableGitHubTokenSource struct {
	configPath    string
	privateKeyPEM string
	pat           string
	apiURL        string
	mintClient    *http.Client
	readFile      func(string) ([]byte, error)
	getenv        func(string) string
	now           func() time.Time
	logger        *slog.Logger

	mu             sync.Mutex
	appID          string
	installationID string
	credential     string
	appSrc         githubauth.TokenSource
	patSrc         githubauth.TokenSource
	readAt         time.Time
	loaded         bool
}

type reloadableGitHubTokenSourceOptions struct {
	APIURL     string
	MintClient *http.Client
	ReadFile   func(string) ([]byte, error)
	Getenv     func(string) string
	Now        func() time.Time
	Logger     *slog.Logger
}

func newReloadableGitHubTokenSource(cfg *config.Config, opts reloadableGitHubTokenSourceOptions) *reloadableGitHubTokenSource {
	readFile := opts.ReadFile
	if readFile == nil {
		readFile = os.ReadFile
	}
	getenv := opts.Getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	appID := strutil.FirstNonEmpty(cfg.GitHubAppID, getenv("GITHUB_APP_ID"))
	instID := strutil.FirstNonEmpty(cfg.GitHubAppInstallationID, getenv("GITHUB_APP_INSTALLATION_ID"))
	cred := normalizeGitHubCredential(cfg.GitHubCredential)
	r := &reloadableGitHubTokenSource{
		configPath:     strings.TrimSpace(cfg.ConfigPath),
		privateKeyPEM:  strings.TrimSpace(cfg.GitHubAppPrivateKey),
		pat:            strings.TrimSpace(cfg.GitHubPAT),
		apiURL:         strings.TrimSpace(opts.APIURL),
		mintClient:     opts.MintClient,
		readFile:       readFile,
		getenv:         getenv,
		now:            now,
		logger:         logger,
		appID:          appID,
		installationID: instID,
		credential:     cred,
		patSrc:         githubauth.NewStaticTokenSource(cfg.GitHubPAT),
	}
	r.appSrc = r.buildAppSource(appID, instID)
	setGitHubCredentialConfigured(cred)
	return r
}

func (r *reloadableGitHubTokenSource) buildAppSource(appID, installationID string) githubauth.TokenSource {
	return githubauth.NewTokenSourceFromValues(appID, installationID, r.privateKeyPEM, r.pat, githubauth.FromValuesOptions{
		APIURL:  r.apiURL,
		Client:  r.mintClient,
		Now:     r.now,
		Logger:  r.logger,
		Metrics: promGitHubMetrics{},
	})
}

func (r *reloadableGitHubTokenSource) refresh() (githubauth.TokenSource, githubauth.TokenSource, string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.configPath == "" {
		return r.appSrc, r.patSrc, r.credential
	}
	now := r.now()
	if r.loaded && now.Sub(r.readAt) < githubCredentialReloadInterval {
		return r.appSrc, r.patSrc, r.credential
	}
	r.readAt = now
	r.loaded = true

	data, err := r.readFile(r.configPath)
	if err != nil {
		r.logger.Error("[coven] github config reload read failed; keeping last good config", "path", r.configPath, "error", err)
		return r.appSrc, r.patSrc, r.credential
	}
	var ycfg covenGitHubYAML
	if err = yaml.Unmarshal(data, &ycfg); err != nil {
		r.logger.Error("[coven] github config reload parse failed; keeping last good config", "path", r.configPath, "error", err)
		return r.appSrc, r.patSrc, r.credential
	}

	nextCred := githubauth.SourceApp
	if ycfg.GitHubCredential != nil {
		switch v := strings.ToLower(strings.TrimSpace(*ycfg.GitHubCredential)); v {
		case "":
			nextCred = githubauth.SourceApp
		case githubauth.SourceApp, githubauth.SourcePAT:
			nextCred = v
		default:
			r.logger.Error("[coven] invalid github_credential in config; keeping last good value", "path", r.configPath, "value", v, "credential", r.credential)
			nextCred = r.credential
		}
	}
	r.credential = nextCred
	setGitHubCredentialConfigured(nextCred)

	repo, err := configrepo.Load(configrepo.RootConfigPathFromServicePath(r.configPath), r.readFile, configrepo.LegacyValues{
		GitHubAppID:             ycfg.GitHubAppID,
		GitHubAppInstallationID: ycfg.GitHubAppInstallationID,
	}, r.getenv)
	if err != nil {
		r.logger.Error("[coven] github config reload of root config.yaml failed; keeping last good App IDs", "path", r.configPath, "error", err)
		return r.appSrc, r.patSrc, r.credential
	}
	nextAppID := repo.GitHubAppID
	nextInstID := repo.GitHubAppInstallationID
	if nextAppID != r.appID || nextInstID != r.installationID {
		r.appID = nextAppID
		r.installationID = nextInstID
		r.appSrc = r.buildAppSource(nextAppID, nextInstID)
		r.logger.Info("[coven] reloaded GitHub App config from YAML", "path", r.configPath, "has_app_id", nextAppID != "", "has_installation_id", nextInstID != "")
	}
	return r.appSrc, r.patSrc, r.credential
}

func (r *reloadableGitHubTokenSource) Token(ctx context.Context) (string, string, error) {
	appSrc, patSrc, cred := r.refresh()
	if cred == githubauth.SourcePAT {
		return patSrc.Token(ctx)
	}
	return appSrc.Token(ctx)
}

func (r *reloadableGitHubTokenSource) Invalidate(value string) {
	r.mu.Lock()
	appSrc, patSrc := r.appSrc, r.patSrc
	r.mu.Unlock()
	appSrc.Invalidate(value)
	patSrc.Invalidate(value)
}

func setupCovenDependencies(cfg *config.Config, database *sql.DB) (*Worker, *Server) {
	sqlStore := store.NewSQLStore(database)
	sqlStore.SetStack(cfg.EffectiveStack())
	if cfg.TranscriptsURL != "" {
		indexerClient := store.NewIndexerClient(cfg.TranscriptsURL, cfg.EffectiveStack(), cfg.Auth.TokenPath, nil)
		indexerClient.SetMaxSteps(cfg.ExtractBatchLimit())
		sqlStore.SetIndexerClient(indexerClient)
	}
	ollama := store.NewOllamaClient(&cfg.Ollama)
	tokenSource := newReloadableGitHubTokenSource(cfg, reloadableGitHubTokenSourceOptions{})
	publisher := NewGitHubSkillPublisher(GitHubSkillPublisherConfig{
		Token:           cfg.GitHubPAT,
		TokenSource:     tokenSource,
		Owner:           cfg.ConfigRepoOwner,
		Repo:            cfg.ConfigRepoName,
		PRRegisterURL:   cfg.PRRegisterURL,
		SystemChannelID: cfg.SystemChannelID,
		EriURL:          cfg.EriURL,
	})
	toolHandler := NewToolHandler(cfg, sqlStore, ollama, publisher)

	var haroHTTPClient *http.Client
	if cfg.Auth.Enabled {
		haroHTTPClient = tracing.Client(&http.Client{
			Transport: k8sauth.NewServiceAccountTransport(http.DefaultTransport, cfg.Auth.TokenPath),
			Timeout:   15 * time.Second,
		})
	}
	var emailClient EmailClient
	if strings.TrimSpace(cfg.EmailIngestion.MCPURL) != "" {
		emailClient = NewMCPEmailClient(cfg.EmailIngestion.MCPURL, tracing.Client(&http.Client{Timeout: defaultEmailMCPTimeout}))
	}
	var calendarClient CalendarClient
	calendarMCPURL := strings.TrimSpace(cfg.CalendarIngestion.MCPURL)
	if calendarMCPURL == "" {
		calendarMCPURL = strings.TrimSpace(cfg.EmailIngestion.MCPURL)
	}
	if calendarMCPURL != "" {
		calendarClient = NewMCPCalendarClient(calendarMCPURL, tracing.Client(&http.Client{Timeout: defaultCalendarMCPTimeout}))
	}
	worker := NewWorker(WorkerConfig{
		Store:                  sqlStore,
		Ollama:                 ollama,
		LLMClient:              HTTPBrainLLMClient(cfg.EriLLMURL, nil),
		Publisher:              publisher,
		CustomSkillsDir:        cfg.CustomSkillsDir,
		Role:                   cfg.Role,
		Stack:                  cfg.EffectiveStack(),
		ExtractTimeout:         cfg.ExtractTimeout(),
		RestateIngressURL:      cfg.RestateIngressURL,
		RestateAdminURL:        cfg.RestateAdminURL,
		RestateAdvertiseURL:    cfg.RestateAdvertiseURL,
		HaroURL:                cfg.HaroURL,
		HaroHTTPClient:         haroHTTPClient,
		EmailClient:            emailClient,
		EmailIngestion:         cfg.EmailIngestion,
		CalendarClient:         calendarClient,
		CalendarIngestion:      cfg.CalendarIngestion,
		RelationshipExtraction: cfg.RelationshipExtraction,
		Hindsight:              cfg.Hindsight,
		ConfigPath:             cfg.ConfigPath,
	})

	toolHandler.SetHindsightClient(worker.getHindsightClient(cfg.Hindsight))
	toolHandler.SetHindsightStoreHook(newHindsightMemoryStoreHook(worker))

	extractFn := newExtractFn(cfg, worker)
	mcpServer := NewServer(toolHandler, extractFn)
	mcpServer.SetBackfillHooks(newBackfillHooks(cfg, worker))
	mcpServer.SetRelationshipBackfillHooks(newRelationshipBackfillHooks(cfg, worker))
	mcpServer.SetHindsightBackfillHooks(newHindsightBackfillHooks(cfg, worker))
	mcpServer.SetLLMClient(worker.llmClient)
	return worker, mcpServer
}

func waitForCovenExit(ctx context.Context, errChan, restateErrChan <-chan error) error {
	select {
	case <-ctx.Done():
		return nil
	case err, ok := <-errChan:
		if ok {
			return err
		}
		return nil
	case err, ok := <-restateErrChan:
		if ok {
			return err
		}
		return nil
	}
}

func shutdownCovenServers(ctx context.Context, httpServer, restateHTTPServer *http.Server) {
	log.Println("Shutting down Coven MCP and Restate servers gracefully...")
	shutdownCtx, shutdownCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer shutdownCancel()

	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("HTTP server shutdown error: %v", err)
	}
	if err := restateHTTPServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("Restate server shutdown error: %v", err)
	}
	log.Println("Coven MCP server stopped cleanly")
}

// RunApp bootstraps the coven MCP HTTP server with graceful shutdown.
func RunApp(ctx context.Context, cfg *config.Config) error {
	if cfg == nil {
		return oops.In(errDomain).Errorf("app: config cannot be nil")
	}
	if err := validateRestateIngress(cfg.RestateIngressURL); err != nil {
		return err
	}
	port := strings.TrimSpace(cfg.Port)
	if port == "" {
		port = config.DefaultPort
	}

	database, err := store.OpenDB(ctx, cfg)
	if err != nil {
		return err
	}
	defer httpkit.CloseWarn(database, "database on shutdown")

	worker, mcpServer := setupCovenDependencies(cfg, database)
	defer httpkit.CloseWarn(worker, "worker on shutdown")
	workerCtx, workerCancel := context.WithCancel(ctx)
	defer workerCancel()

	thread := NewCovenThread(worker)
	dreamer := NewCovenDreamer(worker)
	backfill := NewCovenEmailBackfill(worker)
	relationships := NewCovenRelationships(worker)
	relBackfill := NewCovenRelationshipsBackfill(worker)
	hindsightRetain := NewHindsightRetainService(worker)
	hindsightThread := NewHindsightThread(worker)
	hindsightIngest := NewHindsightIngest(worker)
	hindsightBackfill := NewHindsightBackfill(worker)
	restateLn, restateHTTPServer, restateErrChan, err := startRestateServer(ctx, cfg, thread, dreamer, backfill, relationships, relBackfill, hindsightRetain, hindsightThread, hindsightIngest, hindsightBackfill)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := restateLn.Close(); closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
			log.Printf("[Coven] restate listener close error: %v", closeErr)
		}
	}()

	bus := initCovenJetStream(ctx, worker, cfg.NATSURL)
	defer func() {
		if bus != nil {
			if closeErr := bus.Close(); closeErr != nil {
				log.Printf("[Coven] bus close error: %v", closeErr)
			}
		}
	}()

	go func() {
		startWorker := !strings.EqualFold(cfg.Role, "extractor")
		if err := runWorkerAfterRegistration(workerCtx, nil, cfg.RestateAdminURL, cfg.RestateAdvertiseURL, 0, worker, startWorker); err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("[Coven Worker] Background worker exited: %v", err)
		}
	}()

	httpServer := &http.Server{
		Addr:              ":" + port,
		Handler:           mcpServer.Routes(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	errChan := make(chan error, 1)
	go func() {
		log.Printf("Coven MCP Server listening on port %s", port)
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			errChan <- err
		}
		close(errChan)
	}()

	runErr := waitForCovenExit(ctx, errChan, restateErrChan)
	shutdownCovenServers(ctx, httpServer, restateHTTPServer)
	return runErr
}
