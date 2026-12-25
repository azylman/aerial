package app

import (
	"cmp"
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"
	restate "github.com/restatedev/sdk-go"
	"github.com/restatedev/sdk-go/ingress"
	"github.com/restatedev/sdk-go/server"
	"github.com/samber/oops"
	"golang.org/x/sync/errgroup"

	"github.com/azylman/aerial/pkg/gitsyncwatch"
	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/k8sauth"
	"github.com/azylman/aerial/pkg/pgutil"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/strutil"
	"github.com/azylman/aerial/pkg/tracing"
	"github.com/azylman/aerial/services/eri/pkg/ambient"
	"github.com/azylman/aerial/services/eri/pkg/approvals"
	"github.com/azylman/aerial/services/eri/pkg/bootstrap"
	"github.com/azylman/aerial/services/eri/pkg/classifier"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/directvoice"
	"github.com/azylman/aerial/services/eri/pkg/discord"
	"github.com/azylman/aerial/services/eri/pkg/env"
	"github.com/azylman/aerial/services/eri/pkg/llmcall"
	"github.com/azylman/aerial/services/eri/pkg/mcp"
	"github.com/azylman/aerial/services/eri/pkg/metrics"
	"github.com/azylman/aerial/services/eri/pkg/queue"
	"github.com/azylman/aerial/services/eri/pkg/runner"
	"github.com/azylman/aerial/services/eri/pkg/session"
)

const errDomain = "eri-restate.app"

// Config holds runtime configuration for the eri-restate worker service.
type Config struct {
	RestatePort  string
	HealthPort   string
	PostgresURL  string
	AgentName    string
	TraceContent bool
}

// postgresEnv is os.Getenv minus DATABASE_URL: eri-restate connects via POSTGRES_URL or the
// POSTGRES_* parts only, so a stray DATABASE_URL never picks its database.
func postgresEnv(key string) string {
	if key == "DATABASE_URL" {
		return ""
	}
	return os.Getenv(key)
}

// LoadConfigFromEnv loads configuration from environment variables with defaults.
func LoadConfigFromEnv() (Config, error) {
	restatePort := strings.TrimSpace(os.Getenv("RESTATE_PORT"))
	if restatePort == "" {
		restatePort = "9080"
	}

	healthPort := strings.TrimSpace(os.Getenv("HEALTH_PORT"))
	if healthPort == "" {
		healthPort = "4028"
	}

	dsn, err := pgutil.BuildPostgresDSN(postgresEnv, "aerial")
	if err != nil {
		return Config{}, oops.In(errDomain).Wrapf(err, "config")
	}
	pgURL := strings.TrimSpace(strutil.FirstNonEmpty(os.Getenv("POSTGRES_URL"), dsn))
	agentName := strings.TrimSpace(strutil.FirstNonEmpty(os.Getenv("AGENT_NAME"), "aerial"))

	return Config{
		RestatePort: restatePort,
		HealthPort:  healthPort,
		PostgresURL: pgURL,
		AgentName:   agentName,
	}, nil
}

// eriRestateDefinitions returns the fixed service set every eri-restate revision binds: the
// thread and dispatch coordinators, the voice session, TurnRunner and the LLM service on llmFn
// (the ephemeral summarizer pool). Only TurnRunner holds an invocation open across a turn, so it alone takes
// queue.TurnHoldTimeout; every other service keeps 1h.
func eriRestateDefinitions(pool *queue.WorkerPool, agentName string, llmFn runner.LLMFunc) []restate.ServiceDefinition {
	hour := []restate.ServiceDefinitionOption{restate.WithInactivityTimeout(time.Hour), restate.WithAbortTimeout(time.Hour)}
	hourKill := []restate.ServiceDefinitionOption{
		restate.WithInactivityTimeout(time.Hour),
		restate.WithAbortTimeout(time.Hour),
		restate.WithInvocationRetryPolicy(restate.KillOnMaxAttempts()),
	}
	store := pool.Store()
	var approvalStore approvals.Store
	if sqlProvider, ok := store.(interface{ SQLDB() *sql.DB }); ok && sqlProvider.SQLDB() != nil {
		approvalStore = approvals.NewSQLStore(sqlProvider.SQLDB())
	}
	execCfg := approvals.ExecutorConfig{
		AgentName: agentName,
	}
	if pool != nil {
		execCfg.AppConfig = pool.AppConfig()
		execCfg.DiscordSession = pool.DiscordSession
	}
	return []restate.ServiceDefinition{
		restate.Reflect(queue.NewThreadCoordinator(store, pool, agentName), hour...),
		restate.Reflect(queue.NewDispatchCoordinator(store, agentName), hour...),
		restate.Reflect(queue.NewVoiceSessionObject(pool, agentName), hourKill...),
		queue.ReflectTurnRunner(queue.NewTurnRunnerService(pool, agentName)),
		restate.Reflect(llmcall.NewService(llmFn, agentName), hourKill...),
		restate.Reflect(approvals.NewApprovalObject(approvalStore, agentName), hour...),
		restate.Reflect(approvals.NewApprovalExecutor(execCfg), hour...),
	}
}

// NewEriRestateServer binds the Eri services plus the LLM service on llmFn and returns a Restate
// server handler.
func NewEriRestateServer(pool *queue.WorkerPool, agentName string, llmFn runner.LLMFunc) *server.Restate {
	srv := server.NewRestate()
	for _, def := range eriRestateDefinitions(pool, agentName, llmFn) {
		srv = srv.Bind(def)
	}
	return srv
}

// HealthMuxOptions configures the health and internal endpoint HTTP mux.
type HealthMuxOptions struct {
	AgentName       string
	MCPRoutes       *env.MCPProxyRoutes
	ActiveTurns     *runner.ActiveTurnRegistry
	ReloadTrigger   *bootstrap.ReloadTrigger
	Pool            *queue.WorkerPool
	ModelDiscoverer *ModelDiscoverer
	// Config supplies the live GitHub PAT for the loopback-only GitHub egress
	// proxy. A nil Config still mounts the routes; they answer 503.
	Config *config.Config
	// Escalator handles escalate_to_discord MCP tool calls. When nil and
	// RestateIngressURL is set, SetupHealthMux wires a Restate ingress dispatcher.
	Escalator mcp.EscalationDispatcher
	// RestateIngressURL is the Restate ingress base URL for the default
	// escalation dispatcher.
	RestateIngressURL string
}

const defaultRestateIngressURL = "http://restate.aerial:8080"

type restateEscalationDispatcher struct {
	ingressURL string
	agentName  string
	httpClient *http.Client
}

func newRestateEscalationDispatcher(ingressURL, agentName string, httpClient *http.Client) *restateEscalationDispatcher {
	trimmed := strings.TrimRight(strings.TrimSpace(ingressURL), "/")
	if trimmed == "" {
		trimmed = defaultRestateIngressURL
	}
	if httpClient == nil {
		httpClient = tracing.Client(&http.Client{
			Transport: &http.Transport{},
			Timeout:   15 * time.Second,
		})
	}
	return &restateEscalationDispatcher{
		ingressURL: trimmed,
		agentName:  strings.TrimSpace(agentName),
		httpClient: httpClient,
	}
}

const (
	escalationApprovalTTLSeconds = 86400
	untrustedEventCloseTag       = "</UNTRUSTED_EXTERNAL_EVENT>"
)

func truncateRunesEllipsis(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	if maxRunes <= 1 {
		return string(runes[:max(0, maxRunes)])
	}
	return string(runes[:maxRunes-1]) + "…"
}

func boundEscalationWakePrompt(prompt string, maxRunes int) string {
	if utf8.RuneCountInString(prompt) <= maxRunes {
		return prompt
	}
	suffix := "\n" + untrustedEventCloseTag
	if body, ok := strings.CutSuffix(prompt, suffix); ok {
		keep := maxRunes - utf8.RuneCountInString("…"+suffix)
		if keep > 0 {
			bodyRunes := []rune(body)
			if len(bodyRunes) > keep {
				body = string(bodyRunes[:keep])
			}
			return body + "…" + suffix
		}
	}
	return truncateRunesEllipsis(prompt, maxRunes)
}

func (d *restateEscalationDispatcher) EnqueueEscalation(ctx context.Context, req mcp.EscalationRequest) error {
	targetID := strings.TrimSpace(req.TargetID)
	if targetID == "" {
		return oops.In(errDomain).New("escalation target_id is required")
	}
	idemKey := strings.TrimSpace(req.IdempotencyKey)
	approvalID := approvals.ApprovalIDFromKey(d.agentName, idemKey)
	client := ingress.NewClient(d.ingressURL, ingress.WithHttpClient(d.httpClient))
	stageReq := approvals.StageRequest{
		ID:             approvalID,
		IdempotencyKey: idemKey,
		Agent:          approvals.NormalizeAgent(d.agentName),
		ChannelID:      targetID,
		Title:          truncateRunesEllipsis(strings.TrimSpace(req.Title), approvals.MaxTitleLen),
		Summary:        truncateRunesEllipsis(strings.TrimSpace(req.Summary), approvals.MaxSummaryLen),
		TTLSeconds:     escalationApprovalTTLSeconds,
		Options: []approvals.ApprovalOption{
			{
				ID:         "approve",
				Label:      "Approve & Draft",
				Style:      approvals.StylePrimary,
				WakePrompt: boundEscalationWakePrompt(req.Prompt, approvals.MaxWakePromptLen),
			},
			{
				ID:    "dismiss",
				Label: "Dismiss",
				Style: approvals.StyleSecondary,
			},
		},
	}
	var callOpts []ingress.RequestOption
	if idemKey != "" {
		callOpts = append(callOpts, restate.WithIdempotencyKey(idemKey))
	}
	_, err := ingress.Object[approvals.StageRequest, approvals.Approval](
		client,
		url.PathEscape(approvals.ApprovalObjectName(d.agentName)),
		url.PathEscape(approvalID),
		"Stage",
	).Request(ctx, stageReq, callOpts...)
	if err != nil {
		return oops.In(errDomain).With("target_id", targetID).With("approval_id", approvalID).Wrapf(err, "enqueue escalation")
	}
	return nil
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	httpkit.WriteJSON(w, status, map[string]string{"error": msg})
}

// SetupHealthMux creates the ServeMux for health, metrics, quota, and diagnostics.
func SetupHealthMux(opts HealthMuxOptions) *http.ServeMux {
	mux := http.NewServeMux()

	healthHandler := func(w http.ResponseWriter, _ *http.Request) {
		httpkit.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
	mux.HandleFunc("/health", healthHandler)
	mux.HandleFunc("/healthz", healthHandler)
	mux.Handle("/metrics", metrics.Handler())
	mux.HandleFunc("/debug/coverage/flush", httpkit.HandleCoverageFlush("eri-restate"))

	if opts.ReloadTrigger != nil {
		mux.Handle("POST /-/reload", httpkit.LoopbackOnly(bootstrap.GitSyncReloadHandler(opts.ReloadTrigger)))
	}

	// NOTE: Unlike POST /-/reload (which is invoked by the pod-local git-sync sidecar over 127.0.0.1),
	// /internal/quota is a cross-pod cluster endpoint invoked by stateless
	// Deployment/eri pods over the Kubernetes pod network via Service/eri-restate-health:4028
	// (isolated by Kubernetes NetworkPolicy). It must NOT be wrapped in httpkit.LoopbackOnly,
	// which would reject cross-pod requests from Deployment/eri with 403 Forbidden.
	mux.HandleFunc("/internal/quota", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		httpkit.WriteJSON(w, http.StatusOK, metrics.LatestQuotaSnapshot())
	})

	// /internal/models is a cross-pod cluster endpoint invoked by setup-wizard over
	// Service/eri-restate-health:4028 (isolated by Kubernetes NetworkPolicy). Like
	// /internal/quota, it must NOT be wrapped in httpkit.LoopbackOnly.
	mux.HandleFunc("/internal/models", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		httpkit.WriteJSON(w, http.StatusOK, opts.ModelDiscoverer.Discover(r.Context()))
	})

	if opts.MCPRoutes != nil {
		mcp.NewTraceProxy(mcp.TraceProxyConfig{
			Upstreams: opts.MCPRoutes,
			Turns:     opts.ActiveTurns,
		}).Register(mux)
	}

	mcp.NewOTelLogProxy(mcp.OTelLogProxyConfig{
		Turns: opts.ActiveTurns,
		Stack: opts.AgentName,
	}).Register(mux)

	mcp.NewChecklistMCPHandler(opts.ActiveTurns).Register(mux)

	escalator := opts.Escalator
	if escalator == nil && strings.TrimSpace(opts.RestateIngressURL) != "" {
		escalator = newRestateEscalationDispatcher(opts.RestateIngressURL, opts.AgentName, nil)
	}
	mcp.NewEscalateMCPHandler(opts.ActiveTurns, escalator).Register(mux)

	if opts.Pool != nil {
		queue.RegisterSteerHandler(mux, opts.Pool)
		queue.RegisterThoughtHandler(mux, opts.Pool)
	}

	return mux
}

// PrewarmProcessPoolsSequentially warms up process pool targets sequentially in the background.
func PrewarmProcessPoolsSequentially(ctx context.Context, pools ...runner.AgentPool) {
	go func() {
		prewarmCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()

		log.Printf("[INIT] Pre-warming process pools sequentially...")
		for _, p := range pools {
			if p == nil {
				continue
			}
			if err := p.Initialize(prewarmCtx); err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("[WARN] Failed pre-warming pool: %v", err)
			}
			select {
			case <-prewarmCtx.Done():
				return
			default:
			}
		}
		log.Printf("[INIT] Process pool pre-warming completed.")
	}()
}

// PrewarmAmbientResolver primes configured ambient contexts in the background at startup.
// Cancelling ctx or calling the returned stop func cancels the prewarm loop and waits for the
// prewarm goroutine to exit (any already-started singleflight provider prime completes under
// its own bounded primeTimeout).
func PrewarmAmbientResolver(ctx context.Context, resolver *ambient.Resolver) func() {
	if resolver == nil || ctx.Err() != nil {
		return func() {}
	}
	prewarmCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		resolver.PrimeConfigured(prewarmCtx)
	}()
	return func() {
		cancel()
		<-done
	}
}

// AppOption configures optional dependencies for RunApp.
type AppOption func(*appOptions)

type appOptions struct {
	store                  db.Store
	txStore                db.TranscriptStore
	processSpawner         runner.DaemonSpawner
	llmFn                  runner.LLMFunc
	appConfig              *config.Config
	discordSessionHydrator func(context.Context, *discordgo.Session, discord.HydrateOptions) func()
	bazelDownloaderCfgPath *string
}

type usagePollerController struct {
	mu              sync.Mutex
	ephemeralHome   string
	discordHome     string
	envVars         []string
	syncClaudeCreds func()
	activeEngine    string
	cancelActive    context.CancelFunc
}

func newUsagePollerController(ephemeralHome, discordHome string, envVars []string) *usagePollerController {
	return &usagePollerController{
		ephemeralHome: ephemeralHome,
		discordHome:   discordHome,
		envVars:       envVars,
	}
}

func (u *usagePollerController) Sync(ctx context.Context, cur *config.ConfigData) {
	if u == nil || cur == nil {
		return
	}
	engine := cur.GetEngine()
	u.mu.Lock()
	if u.activeEngine == engine && u.cancelActive != nil {
		u.mu.Unlock()
		return
	}
	prevCancel := u.cancelActive
	pollCtx, cancel := context.WithCancel(ctx)
	u.activeEngine = engine
	u.cancelActive = cancel
	syncFn := u.syncClaudeCreds
	u.mu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}
	startUsagePollerWithSync(pollCtx, cur, u.ephemeralHome, u.discordHome, u.envVars, syncFn)
}

func (u *usagePollerController) Stop() {
	if u == nil {
		return
	}
	u.mu.Lock()
	prevCancel := u.cancelActive
	u.cancelActive = nil
	u.activeEngine = ""
	u.mu.Unlock()
	if prevCancel != nil {
		prevCancel()
	}
}

type poolReloadAdapter struct {
	appCfg      *config.Config
	ephemeral   *runner.InterchangeablePool
	syncUsageFn func(*config.ConfigData)
}

func (a poolReloadAdapter) MarkDirty() {
	var cur *config.ConfigData
	if a.appCfg != nil {
		cur = a.appCfg.Current()
	}
	if cur != nil && a.ephemeral != nil {
		lowModel, _ := resolvePoolEffortModels(cur)
		a.ephemeral.UpdateModel(lowModel)
		a.ephemeral.UpdateEngine(cur.GetEngine(), cur.ClaudeBin, cur.CodexBin, cur.MuseBin)
		a.ephemeral.UpdateWorkerCount(cur.EphemeralWorkerCount())
	}
	if a.ephemeral != nil {
		a.ephemeral.MarkDirty()
	}
	if a.syncUsageFn != nil {
		a.syncUsageFn(cur)
	}
}

func startManagedUsagePoller(ctx context.Context, cur *config.ConfigData, pools agentPoolsBundle, syncClaudeCreds ...func()) (func(*config.ConfigData), func()) {
	ctrl := newUsagePollerController(pools.ephemeralHome, pools.discordHome, pools.poolEnv)
	if len(syncClaudeCreds) > 0 {
		ctrl.syncClaudeCreds = syncClaudeCreds[0]
	}
	ctrl.Sync(ctx, cur)
	return func(next *config.ConfigData) {
		ctrl.Sync(ctx, next)
	}, ctrl.Stop
}

func resolvePoolEffortModels(cur *config.ConfigData) (string, string) {
	if cur == nil {
		return "gemini-3.8-flash-low", "gemini-3.8-flash-medium"
	}
	lowEffortModel := strings.TrimSpace(cur.LowEffortModel)
	mediumEffortModel := strings.TrimSpace(cur.MediumEffortModel)
	if cur.GetEngine() == config.EngineAgy {
		if lowEffortModel == "" {
			lowEffortModel = "gemini-3.8-flash-low"
		}
		if mediumEffortModel == "" {
			mediumEffortModel = "gemini-3.8-flash-medium"
		}
		return lowEffortModel, mediumEffortModel
	}
	if lowEffortModel == "" {
		lowEffortModel = strings.TrimSpace(cur.Model)
	}
	if mediumEffortModel == "" {
		mediumEffortModel = strings.TrimSpace(cur.Model)
	}
	return lowEffortModel, mediumEffortModel
}

func resolveEngineBin(raw, fallback string) string {
	bin := strings.TrimSpace(raw)
	if bin == "" {
		bin = fallback
	}
	return resolveHarnessBinFn(bin)
}

func startUsagePoller(ctx context.Context, cur *config.ConfigData, ephemeralHome, discordHome string, envVars []string) {
	startUsagePollerWithSync(ctx, cur, ephemeralHome, discordHome, envVars, nil)
}

const defaultClaudeOAuthTokenPath = "/local/auth/CLAUDE_CODE_OAUTH_TOKEN"

var claudeOAuthTokenPath = defaultClaudeOAuthTokenPath

// readClaudeOAuthToken returns the trimmed credential from tokenPath when the
// file exists and is non-empty, falling back to getenv("CLAUDE_CODE_OAUTH_TOKEN").
func readClaudeOAuthToken(tokenPath string, getenv func(string) string) string {
	if data, err := os.ReadFile(tokenPath); err == nil {
		if tok := strings.TrimSpace(string(data)); tok != "" {
			return tok
		}
	}
	if getenv != nil {
		return strings.TrimSpace(getenv("CLAUDE_CODE_OAUTH_TOKEN"))
	}
	return ""
}

// resolveClaudeBaseEnv replaces any inherited CLAUDE_CODE_OAUTH_TOKEN in baseEnv
// with the live credential read from tokenPath (falling back to getenv). Full
// credentials JSON is never passed through the env var because claude CLI sends
// it literally as a Bearer header instead of reading .credentials.json.
func resolveClaudeBaseEnv(baseEnv []string, tokenPath string, getenv func(string) string) []string {
	tok := readClaudeOAuthToken(tokenPath, getenv)
	out := make([]string, 0, len(baseEnv)+1)
	for _, entry := range baseEnv {
		if k, _, ok := strings.Cut(entry, "="); ok && strings.EqualFold(strings.TrimSpace(k), "CLAUDE_CODE_OAUTH_TOKEN") {
			continue
		}
		out = append(out, entry)
	}
	if tok != "" && !runner.IsClaudeCredentialsJSON(tok) {
		out = append(out, "CLAUDE_CODE_OAUTH_TOKEN="+tok)
	}
	return out
}

// newClaudeAuthRefresh returns a reload pre-sync hook that re-reads the live
// Claude OAuth credential, pushes it into the active cached provisioner before
// Sync runs, and reports whether the credential value changed since initialization
// or the prior reload.
func newClaudeAuthRefresh(activeProv *atomic.Pointer[env.Provisioner], tokenPath string, getenv func(string) string, initialToken string) func() bool {
	var tracker credentialRevisionTracker
	var lastRev atomic.Uint64
	lastRev.Store(tracker.revision(initialToken))
	return func() bool {
		tok := readClaudeOAuthToken(tokenPath, getenv)
		if p := activeProv.Load(); p != nil {
			p.WithClaudeAuthJSON(tok)
		}
		rev := tracker.revision(tok)
		return lastRev.Swap(rev) != rev
	}
}

func isClaudeUsageForbiddenErr(err error) bool {
	return err != nil && strings.Contains(err.Error(), "returned HTTP 403")
}

// newClaudeUsagePollRunner wraps the Claude usage runner so each poll runs the
// pre-poll credential sync hook, re-reads CLAUDE_CODE_OAUTH_TOKEN from disk
// (with env fallback), and suppresses repeated warning logs on HTTP 403 (which
// is expected for user:inference-scoped `claude setup-token` credentials).
func newClaudeUsagePollRunner(
	claudeCredsPath string,
	tokenPath string,
	getenv func(string) string,
	syncClaudeCreds func(),
	runnerFactory func(credsFilePath, envToken string) metrics.UsageRunnerFunc,
) metrics.UsageRunnerFunc {
	var forbiddenLogged atomic.Bool
	return func(pollCtx context.Context) ([]byte, error) {
		if syncClaudeCreds != nil {
			syncClaudeCreds()
		}
		envToken := readClaudeOAuthToken(tokenPath, getenv)
		inner := runnerFactory(claudeCredsPath, envToken)
		if inner == nil {
			return nil, nil
		}
		out, err := inner(pollCtx)
		if err != nil {
			if isClaudeUsageForbiddenErr(err) {
				if !forbiddenLogged.Swap(true) {
					log.Printf("[UsagePoller] Claude usage endpoint returned HTTP 403 (expected for user:inference-scoped setup tokens); suppressing repeated warnings until next success")
				}
				return nil, nil
			}
			return nil, err
		}
		forbiddenLogged.Store(false)
		return out, nil
	}
}

func startUsagePollerWithSync(ctx context.Context, cur *config.ConfigData, ephemeralHome, discordHome string, envVars []string, syncClaudeCreds func()) {
	if cur == nil {
		return
	}
	switch cur.GetEngine() {
	case config.EngineAgy:
		startUsagePollerFn(ctx, 10*time.Minute, metrics.DefaultUsageRunner(resolveEngineBin(cur.AgyBin, "agy"), ephemeralHome, envVars, false), metrics.RecordUsageJSON)
	case config.EngineClaude:
		claudeCredsPath := filepath.Join(discordHome, ".claude", ".credentials.json")
		if strings.TrimSpace(cur.DataDir) != "" {
			claudeCredsPath = filepath.Join(cur.DataDir, "claude", ".credentials.json")
		}
		baseRunner := newClaudeUsagePollRunner(
			claudeCredsPath,
			claudeOAuthTokenPath,
			os.Getenv,
			syncClaudeCreds,
			func(credsFilePath, envToken string) metrics.UsageRunnerFunc {
				return metrics.DefaultClaudeUsageRunner(credsFilePath, envToken, false)
			},
		)
		recordFn := func(raw []byte) error {
			if len(raw) == 0 {
				return nil
			}
			return metrics.RecordClaudeUsageJSON(raw)
		}
		startUsagePollerFn(ctx, 10*time.Minute, baseRunner, recordFn)
	case config.EngineCodex:
		startUsagePollerFn(ctx, 10*time.Minute, metrics.DefaultCodexUsageRunner(filepath.Join(env.ResolveCodexAuthDir(cur.DataDir, discordHome), "auth.json"), false), metrics.RecordCodexUsageJSON)
	case config.EngineMuse:
		// The long-lived muse serve daemons keep Meta auth and session state
		// fresh under the discord runtime home; the ephemeral home is a cold
		// summarizer pool whose stale auth silently yields allowance-less
		// payloads. Only muse runs here; every other engine keeps its
		// existing home.
		startUsagePollerFn(ctx, 10*time.Minute, metrics.DefaultMuseUsageRunner(resolveEngineBin(cur.MuseBin, "muse"), discordHome, envVars, false), metrics.RecordMuseUsageJSON)
	}
}

const claudeCredentialsSyncInterval = 5 * time.Second

func newClaudeCredentialsSyncFunc(activeProv *atomic.Pointer[env.Provisioner]) func() {
	return func() {
		p := activeProv.Load()
		if p == nil {
			return
		}
		if err := p.SyncRefreshedClaudeCredentials(); err != nil {
			log.Printf("[eri-restate] Warning: claude credentials sync error: %v", err)
		}
	}
}

func newTrackedProvisionerFactory(activeProv *atomic.Pointer[env.Provisioner], mcpRoutes *env.MCPProxyRoutes, eriURL string) func(*config.Config) (*env.Provisioner, error) {
	return func(c *config.Config) (*env.Provisioner, error) {
		next, err := newConfiguredProvisioner(c, mcpRoutes, eriURL)
		if err == nil && next != nil {
			activeProv.Store(next)
		}
		return next, err
	}
}

func initProvisionerAndClaudeSync(ctx context.Context, appCfg *config.Config, mcpRoutes *env.MCPProxyRoutes, eriURL string) (*env.Provisioner, *atomic.Pointer[env.Provisioner], string, func(), func()) {
	var activeProv atomic.Pointer[env.Provisioner]
	initialClaudeToken := readClaudeOAuthToken(claudeOAuthTokenPath, os.Getenv)
	provisioner, pErr := newConfiguredProvisionerWithToken(appCfg, mcpRoutes, eriURL, initialClaudeToken)
	if pErr != nil {
		log.Printf("[eri-restate] Warning: initial env provisioner setup failed (will retry on reload): %v", pErr)
	} else if provisioner != nil {
		activeProv.Store(provisioner)
		if err := provisioner.Sync(ctx, appCfg); err != nil {
			log.Printf("[eri-restate] Warning: env sync error: %v", err)
		}
	}
	syncClaudeCreds := newClaudeCredentialsSyncFunc(&activeProv)
	stopClaudeCredsSync := startClaudeCredentialsSync(ctx, syncClaudeCreds, claudeCredentialsSyncInterval)
	return provisioner, &activeProv, initialClaudeToken, syncClaudeCreds, stopClaudeCredsSync
}

func startClaudeCredentialsSync(ctx context.Context, syncFn func(), interval time.Duration) func() {
	syncCtx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-syncCtx.Done():
				return
			case <-ticker.C:
				syncFn()
			}
		}
	}()
	return func() {
		stop()
		<-done
	}
}

var (
	onServerReady       func(restateAddr, healthAddr string)
	startUsagePollerFn  = metrics.StartUsagePoller
	resolveHarnessBinFn = runner.ResolveHarnessBin
)

type agentPoolsBundle struct {
	discordPools  map[queue.PoolKey]runner.AgentPool
	ephemeralPool *runner.InterchangeablePool
	voicePool     *runner.DynamicVoicePool
	allPools      []runner.AgentPool
	ephemeralHome string
	discordHome   string
	voiceHome     string
	poolEnv       []string
}

func makeVoiceAmbientContextRetriever(appCfg *config.Config, ambientResolver *ambient.Resolver) func(context.Context) (string, error) {
	if ambientResolver == nil || appCfg == nil {
		return nil
	}
	return func(ctx context.Context) (string, error) {
		currentCfg := appCfg.Current()
		if currentCfg == nil {
			return "", nil
		}
		return ambientResolver.ResolveVoice(ctx, currentCfg.VoiceAmbientContext())
	}
}

// isDiscordChannelModeTarget reports whether targetKey refers to a cached non-thread
// Discord channel whose current policy mode is "channel" and whose configured effort
// matches poolEffort. Policy is resolved JIT from appCfg so config reloads take effect
// immediately without restarting pools.
func isDiscordChannelModeTarget(appCfg *config.Config, targetKey, poolEffort string) bool {
	if appCfg == nil {
		return false
	}
	id := strings.TrimPrefix(db.DiscordSessionID(targetKey), "discord-")
	if id == "" {
		return false
	}
	snap, ok := queue.GetCachedChannel(id)
	if !ok || snap.IsThread {
		return false
	}
	policy := appCfg.ResolveChannelPolicy(snap.ID, snap.Name)
	return strings.EqualFold(strings.TrimSpace(policy.Mode), "channel") &&
		strings.EqualFold(strings.TrimSpace(poolEffort), policy.GetEffort())
}

const defaultDirectVoiceModel = "gemini-3.5-flash-lite"

var defaultDirectVoiceRuleDirs = []string{"/share/aerial", "/share/aerial-config"}

func extractVoiceMCPServers(cur *config.ConfigData) []mcp.ServerConfig {
	if cur == nil {
		return nil
	}
	type srvJSON struct {
		ServerURL string            `json:"serverUrl"`
		Headers   map[string]string `json:"headers,omitempty"`
	}
	serverMap := make(map[string]mcp.ServerConfig)
	parseMap := func(m map[string]json.RawMessage) {
		for name, raw := range m {
			var sj srvJSON
			if err := json.Unmarshal(raw, &sj); err == nil && strings.TrimSpace(sj.ServerURL) != "" {
				serverMap[name] = mcp.ServerConfig{
					Name:      name,
					ServerURL: strings.TrimSpace(sj.ServerURL),
					Headers:   sj.Headers,
				}
			}
		}
	}
	parseMap(cur.McpServers.Common)
	parseMap(cur.McpServers.Voice)

	result := make([]mcp.ServerConfig, 0, len(serverMap))
	for _, s := range serverMap {
		result = append(result, s)
	}
	slices.SortFunc(result, func(a, b mcp.ServerConfig) int {
		return cmp.Compare(a.Name, b.Name)
	})
	return result
}

type credentialRevisionTracker struct {
	mu          sync.Mutex
	initialized bool
	last        []byte
	rev         uint64
}

func (t *credentialRevisionTracker) revision(secret string) uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.initialized || subtle.ConstantTimeCompare(t.last, []byte(secret)) != 1 {
		t.initialized = true
		t.last = []byte(secret)
		t.rev++
	}
	return t.rev
}

func directVoiceFingerprint(model, thinkingLevel string, keyRev uint64, allowedTools []string, servers []mcp.ServerConfig) string {
	allowedDesc := "<all>"
	if allowedTools != nil {
		sorted := slices.Clone(allowedTools)
		slices.Sort(sorted)
		allowedDesc = strings.Join(sorted, ",")
	}
	srvBytes, err := json.Marshal(servers)
	if err != nil {
		srvBytes = nil
	}
	return fmt.Sprintf("direct|model=%s|thinking=%s|allowed=%s|servers=%s|key_rev=%d",
		model, thinkingLevel, allowedDesc, string(srvBytes), keyRev)
}

func cliVoiceFingerprint(engine, model, voiceHome string, prewarmed []string) string {
	return fmt.Sprintf("cli|engine=%s|model=%s|home=%s|prewarmed=%s",
		engine, model, voiceHome, strings.Join(prewarmed, ","))
}

func makeVoicePoolFactory(
	appCfg *config.Config,
	startupCur *config.ConfigData,
	voiceHome string,
	basePoolCfg func(*config.ConfigData, string, string, []string) runner.PoolConfig,
	spawner runner.DaemonSpawner,
	ambientRetriever func(context.Context) (string, error),
) runner.DynamicVoicePoolFactory {
	var credTracker credentialRevisionTracker
	return func() (runner.AgentPool, string, error) {
		active := startupCur
		if appCfg != nil {
			if live := appCfg.Current(); live != nil {
				active = live
			}
		}
		if active == nil {
			return nil, "", oops.In(errDomain).New("voice pool config is unavailable")
		}

		voiceEngine := active.VoiceEngine()
		if voiceEngine == config.EngineDirect {
			servers := extractVoiceMCPServers(active)
			allowedTools := active.VoiceAllowedTools()
			apiKey := strutil.FirstNonEmpty(strings.TrimSpace(active.HarnessAPIKey), strings.TrimSpace(active.APIKey))
			model := strutil.FirstNonEmpty(strings.TrimSpace(active.Voice.Model), defaultDirectVoiceModel)
			thinkingLevel := active.VoiceThinkingLevel()
			disp := mcp.NewDispatcher(servers, nil, allowedTools)
			pool, err := directvoice.NewPool(directvoice.PoolConfig{
				APIKey:                  apiKey,
				Model:                   model,
				ThinkingLevel:           thinkingLevel,
				RuleDirs:                defaultDirectVoiceRuleDirs,
				Dispatcher:              disp,
				AmbientContextRetriever: ambientRetriever,
			})
			if err != nil {
				if closeErr := disp.Close(); closeErr != nil {
					log.Printf("[eri-restate] Warning closing unused direct voice MCP dispatcher: %v", closeErr)
				}
				return nil, "", oops.In(errDomain).Wrapf(err, "initialize direct voice pool")
			}
			return pool, directVoiceFingerprint(model, thinkingLevel, credTracker.revision(apiKey), allowedTools, servers), nil
		}

		lowEffortModel, _ := resolvePoolEffortModels(active)
		voiceModel := strutil.FirstNonEmpty(strings.TrimSpace(active.Voice.Model), lowEffortModel)
		voicePoolCfg := basePoolCfg(active, voiceHome, voiceModel, active.Voice.PrewarmedTargets)
		voicePoolCfg.Engine = voiceEngine
		voicePoolCfg.AmbientContextRetriever = ambientRetriever
		return runner.NewUnifiedProcessPool(voicePoolCfg, spawner), cliVoiceFingerprint(voiceEngine, voiceModel, voiceHome, active.Voice.PrewarmedTargets), nil
	}
}

func initializeAgentPools(appCfg *config.Config, cur *config.ConfigData, cfg Config, sessionMgr *session.Manager, spawner runner.DaemonSpawner, ambientResolver *ambient.Resolver) agentPoolsBundle {
	runtimeBase := cur.DataDir
	discordHome := filepath.Join(runtimeBase, "runtimes", "discord")
	ephemeralHome := filepath.Join(runtimeBase, "runtimes", "ephemeral")
	voiceHome := filepath.Join(runtimeBase, "runtimes", "voice")

	poolEnv := os.Environ()
	if cur.BotID != "" {
		poolEnv = append(poolEnv, "AERIAL_BOT_ID="+cur.BotID)
	}
	if cur.SynapseURL != "" {
		poolEnv = append(poolEnv, "SYNAPSE_URL="+cur.SynapseURL)
	}
	if cur.VanadisURL != "" {
		poolEnv = append(poolEnv, "VANADIS_URL="+cur.VanadisURL)
	}

	basePoolCfgFor := func(src *config.ConfigData, home, model string, prewarmed []string) runner.PoolConfig {
		return runner.PoolConfig{
			Engine:              src.GetEngine(),
			ClaudeBin:           src.ClaudeBin,
			CodexBin:            src.CodexBin,
			MuseBin:             src.MuseBin,
			GeminiHomeDir:       home,
			Model:               model,
			AgyBin:              src.AgyBin,
			Cwd:                 src.DataDir,
			Env:                 poolEnv,
			ResolveBaseEnv:      func(baseEnv []string) []string { return resolveClaudeBaseEnv(baseEnv, claudeOAuthTokenPath, os.Getenv) },
			Timezone:            src.Timezone,
			TranscriptRescuer:   sessionMgr.ExtractResponseSinceContext,
			TerminalTurnRescuer: sessionMgr.ExtractDefaultTerminalTurnResponse,
			SessionManager:      sessionMgr,
			PrewarmedTargets:    prewarmed,
			MCPProxyPort:        cfg.HealthPort,
			Stack:               cfg.AgentName,
		}
	}
	basePoolCfg := func(home, model string, prewarmed []string) runner.PoolConfig {
		return basePoolCfgFor(cur, home, model, prewarmed)
	}

	lowEffortModel, mediumEffortModel := resolvePoolEffortModels(cur)

	discordPoolCfg := func(model, effort string) runner.PoolConfig {
		pc := basePoolCfg(discordHome, model, nil)
		pc.IsIdleEvictionExempt = func(targetKey string) bool {
			return isDiscordChannelModeTarget(appCfg, targetKey, effort)
		}
		return pc
	}

	discordPools := make(map[queue.PoolKey]runner.AgentPool)
	dHigh := runner.NewUnifiedProcessPool(discordPoolCfg(cur.Model, config.EffortHigh), spawner)
	dMedium := runner.NewUnifiedProcessPool(discordPoolCfg(mediumEffortModel, config.EffortMedium), spawner)
	dLow := runner.NewUnifiedProcessPool(discordPoolCfg(lowEffortModel, config.EffortLow), spawner)

	discordPools[queue.PoolKey{Ephemeral: false, Effort: "high"}] = dHigh
	discordPools[queue.PoolKey{Ephemeral: false, Effort: "medium"}] = dMedium
	discordPools[queue.PoolKey{Ephemeral: false, Effort: "low"}] = dLow

	ephemeralCount := cur.EphemeralWorkerCount()
	ephemPrewarmed := make([]string, ephemeralCount)
	for i := range ephemeralCount {
		ephemPrewarmed[i] = fmt.Sprintf("ephemeral:worker-%d", i)
	}
	ephemCfg := basePoolCfg(ephemeralHome, lowEffortModel, ephemPrewarmed)
	// Fixed prewarmed worker pool: disable idle eviction only when prewarmed workers are configured.
	ephemCfg.DisableIdleEviction = ephemeralCount > 0
	ephemUnderlying := runner.NewUnifiedProcessPool(ephemCfg, spawner)
	ephemeralPool := runner.NewInterchangeablePool(ephemUnderlying, runner.InterchangeablePoolConfig{
		WorkerCount:    ephemeralCount,
		KeyPrefix:      "ephemeral:worker",
		CaptureContent: cfg.TraceContent,
	})

	voiceAmbientRetriever := makeVoiceAmbientContextRetriever(appCfg, ambientResolver)
	voicePool := runner.NewDynamicVoicePool(makeVoicePoolFactory(appCfg, cur, voiceHome, basePoolCfgFor, spawner, voiceAmbientRetriever))

	allPools := []runner.AgentPool{dHigh, dMedium, dLow, ephemeralPool, voicePool}
	return agentPoolsBundle{
		discordPools:  discordPools,
		ephemeralPool: ephemeralPool,
		voicePool:     voicePool,
		allPools:      allPools,
		ephemeralHome: ephemeralHome,
		discordHome:   discordHome,
		voiceHome:     voiceHome,
		poolEnv:       poolEnv,
	}
}

// wireOutboundIntegrations attaches the Discord session (returned so config
// reloads can alert the system channel; nil without a token), starts async
// Discord REST hydration, and connects the NATS event bus. The returned close
// func stops background hydration and closes the event bus when either is active.
func wireOutboundIntegrations(
	ctx context.Context,
	cur *config.ConfigData,
	workerPool *queue.WorkerPool,
	hydrateFn func(context.Context, *discordgo.Session, discord.HydrateOptions) func(),
) (*discordgo.Session, func()) {
	if hydrateFn == nil {
		hydrateFn = discord.OpenSessionWithRetry
	}
	var dg *discordgo.Session
	var stopHydrate func()
	if token := strings.TrimSpace(cur.DiscordToken); token != "" {
		if s, err := discordgo.New("Bot " + token); err == nil {
			dg = s
			dg.Client = tracing.ExternalClient(dg.Client)
			workerPool.SetDiscordSession(dg)
			stopHydrate = hydrateFn(ctx, dg, discord.HydrateOptions{
				OnChannel: queue.CacheDiscordChannel,
				LogPrefix: "[eri-restate] ",
			})
		}
	}

	var bus *pubsub.JetStreamBus
	if natsURL := strings.TrimSpace(cur.NATSURL); natsURL != "" {
		b, err := pubsub.NewJetStreamBus(ctx, natsURL)
		if err != nil {
			log.Printf("[eri-restate] Warning connecting to NATS event bus: %v", err)
		} else {
			bus = b
			workerPool.SetEventBus(bus)
		}
	}

	if stopHydrate == nil && bus == nil {
		return dg, nil
	}
	return dg, func() {
		if stopHydrate != nil {
			stopHydrate()
		}
		if bus != nil {
			if cErr := bus.Close(); cErr != nil {
				log.Printf("[eri-restate] Warning closing event bus: %v", cErr)
			}
		}
	}
}

const defaultEgressProxyURL = "http://egress-proxy.default.svc.cluster.local:4029"

// ensureBazelDownloaderConfig writes <homeDir>/.bazel-downloader.cfg pointing GHCR token
// requests to <egressProxyURL>/internal/github-ghcr-token$1 and ensures <homeDir>/.bazelrc
// references it (replacing any existing common --downloader_config=... line), when
// <dockerConfigDir>/config.json is absent.
func ensureBazelDownloaderConfig(homeDir, dockerConfigDir, egressProxyURL string) error {
	homeDir = strings.TrimSpace(homeDir)
	egressProxyURL = strings.TrimRight(strings.TrimSpace(egressProxyURL), "/")
	if homeDir == "" || egressProxyURL == "" {
		return nil
	}
	dockerConfigDir = strings.TrimSpace(dockerConfigDir)
	if dockerConfigDir == "" {
		dockerConfigDir = filepath.Join(homeDir, ".docker")
	}
	if _, err := os.Stat(filepath.Join(dockerConfigDir, "config.json")); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return oops.In(errDomain).Wrapf(err, "stat docker config")
	}

	if err := os.MkdirAll(homeDir, 0o755); err != nil {
		return oops.In(errDomain).Wrapf(err, "create home dir %s", homeDir)
	}

	cfgPath := filepath.Join(homeDir, ".bazel-downloader.cfg")
	cfgContent := "rewrite https://ghcr.io/token(.*) " + egressProxyURL + "/internal/github-ghcr-token$1\n"
	if err := os.WriteFile(cfgPath, []byte(cfgContent), 0o644); err != nil {
		return oops.In(errDomain).Wrapf(err, "write %s", cfgPath)
	}

	bazelrcPath := filepath.Join(homeDir, ".bazelrc")
	line := "common --downloader_config=" + cfgPath

	existing, err := os.ReadFile(bazelrcPath)
	if err != nil && !os.IsNotExist(err) {
		return oops.In(errDomain).Wrapf(err, "read %s", bazelrcPath)
	}

	var outLines []string
	replaced := false
	if len(existing) > 0 {
		for l := range strings.SplitSeq(strings.TrimRight(string(existing), "\n"), "\n") {
			if strings.HasPrefix(strings.TrimSpace(l), "common --downloader_config=") {
				if !replaced {
					outLines = append(outLines, line)
					replaced = true
				}
				continue
			}
			outLines = append(outLines, l)
		}
	}
	if !replaced {
		outLines = append(outLines, line)
	}

	updated := strings.Join(outLines, "\n") + "\n"
	if string(existing) == updated {
		return nil
	}
	if err := os.WriteFile(bazelrcPath, []byte(updated), 0o644); err != nil {
		return oops.In(errDomain).Wrapf(err, "write %s", bazelrcPath)
	}
	return nil
}

func configureBazelDownloader(getenv func(string) string, overrideProxyURL *string, extraHomes ...string) {
	egressProxyURL := strings.TrimSpace(getenv("AERIAL_EGRESS_PROXY_URL"))
	if egressProxyURL == "" {
		egressProxyURL = defaultEgressProxyURL
	}
	if overrideProxyURL != nil {
		egressProxyURL = *overrideProxyURL
	}
	if strings.TrimSpace(egressProxyURL) == "" {
		return
	}
	dockerConfigDir := getenv("DOCKER_CONFIG")
	homeDir := strings.TrimSpace(getenv("HOME"))
	if homeDir == "" {
		if h, err := os.UserHomeDir(); err == nil {
			homeDir = h
		}
	}
	homes := make([]string, 0, 1+len(extraHomes))
	homes = append(homes, homeDir)
	homes = append(homes, extraHomes...)
	for _, h := range homes {
		if strings.TrimSpace(h) == "" {
			continue
		}
		if err := ensureBazelDownloaderConfig(h, dockerConfigDir, egressProxyURL); err != nil {
			log.Printf("[eri-restate] Warning configuring bazel downloader for %s: %v", h, err)
		}
	}
}

// RunApp runs both the Restate worker server and the health/metrics server.
func RunApp(ctx context.Context, cfg Config, opts ...AppOption) error {
	var appOpts appOptions
	for _, opt := range opts {
		if opt != nil {
			opt(&appOpts)
		}
	}

	appCfg := appOpts.appConfig
	if appCfg == nil {
		var err error
		appCfg, err = config.New()
		if err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to load configuration")
		}
	}

	cur := appCfg.Current()
	config.RegisterConfigTokens(appCfg)

	log.Printf("[eri-restate] turn_queue=coordinator source=builtin")

	store := appOpts.store
	txStore := appOpts.txStore
	if store == nil {
		s, tx, cleanupStores, err := bootstrap.InitDefaultStores(db.New, appCfg, cur, cfg.AgentName)
		if err != nil {
			return err
		}
		defer cleanupStores()
		store, txStore = s, tx
	}

	activeTurns := runner.NewActiveTurnRegistry()
	mcpRoutes := env.NewMCPProxyRoutes(cfg.HealthPort)

	eriURL := strings.TrimSpace(os.Getenv("ERI_URL"))
	if eriURL == "" {
		eriURL = "http://eri.aerial"
	}

	provisioner, activeProv, initialClaudeToken, syncClaudeCreds, stopClaudeCredsSync := initProvisionerAndClaudeSync(ctx, appCfg, mcpRoutes, eriURL)
	defer stopClaudeCredsSync()

	sessionMgr := session.New(appCfg.GeminiHomeDir(), appCfg.DataDir())
	ambientResolver := ambient.NewResolver(appCfg)
	defer func() {
		if cErr := ambientResolver.Close(); cErr != nil {
			log.Printf("[eri-restate] Warning closing ambient resolver: %v", cErr)
		}
	}()
	//nolint:contextcheck // DynamicVoicePoolFactory runs outside request context on reload.
	pools := initializeAgentPools(appCfg, cur, cfg, sessionMgr, appOpts.processSpawner, ambientResolver)
	configureBazelDownloader(os.Getenv, appOpts.bazelDownloaderCfgPath, pools.discordHome, pools.ephemeralHome, pools.voiceHome)
	defer func() {
		for _, p := range pools.allPools {
			if cErr := p.Close(); cErr != nil {
				log.Printf("[eri-restate] Warning closing agent pool: %v", cErr)
			}
		}
	}()

	cls := classifier.New(appCfg, classifier.WithProcessPool(pools.ephemeralPool))

	llmFn := appOpts.llmFn
	if llmFn == nil {
		llmFn = pools.ephemeralPool.EphemeralLLMFunc("ephemeral:summarizer")
	}

	restateIngressURL := strings.TrimSpace(os.Getenv("RESTATE_INGRESS_URL"))
	workerPool := queue.New(appCfg, queue.WorkerPoolConfig{
		ParentContext:          ctx,
		Store:                  store,
		TranscriptStore:        txStore,
		Classifier:             cls,
		SessionManager:         sessionMgr,
		Pools:                  pools.discordPools,
		VoiceProcessPool:       pools.voicePool,
		LLMFunc:                llmFn,
		NATSURL:                cur.NATSURL,
		AgentName:              cfg.AgentName,
		EriURL:                 strings.TrimSpace(os.Getenv("ERI_URL")),
		RestateIngressURL:      restateIngressURL,
		TraceContent:           cfg.TraceContent,
		ActiveTurns:            activeTurns,
		ChunkStepFlushInterval: queue.DefaultChunkStepFlushInterval,
		AmbientResolver:        ambientResolver.Resolve,
		TranscriptsIndexerURL:  cur.Transcripts.IndexerURL,
		SATokenPath:            k8sauth.DefaultTokenPath,
	})

	PrewarmProcessPoolsSequentially(ctx, pools.allPools...)
	stopAmbientPrewarm := PrewarmAmbientResolver(ctx, ambientResolver)
	defer stopAmbientPrewarm()
	syncUsage, stopUsagePoller := startManagedUsagePoller(ctx, cur, pools, syncClaudeCreds)
	defer stopUsagePoller()

	dgSession, closeIntegrations := wireOutboundIntegrations(ctx, cur, workerPool, appOpts.discordSessionHydrator)
	if closeIntegrations != nil {
		defer closeIntegrations()
	}

	workerPool.Start()
	defer workerPool.Stop()

	// Edge-triggered drain: when a newer deployment of this agent's eri-restate becomes
	// primary, the superseded pod refuses new leases and evicts idle daemons so the new
	// primary resumes the same sessions. Self is matched exactly by pod hostname; polls
	// run outside Restate handlers and never drain on inconclusive polls.
	var drainTargets []drainTarget
	for _, p := range pools.discordPools {
		if dt, ok := p.(drainTarget); ok {
			drainTargets = append(drainTargets, dt)
		}
	}
	drainTargets = append(drainTargets, pools.ephemeralPool, pools.voicePool)
	startDrainPoller(ctx, appCfg, cfg.AgentName, drainTargets)

	reloadTrigger := bootstrap.NewReloadTrigger(ctx, bootstrap.CreateReloadConfigFunc(appCfg,
		bootstrap.WithDiscordSession(dgSession),
		bootstrap.WithProvisionerFactory(ctx, provisioner, newTrackedProvisionerFactory(activeProv, mcpRoutes, eriURL)),
		bootstrap.WithBeforeSync(newClaudeAuthRefresh(activeProv, claudeOAuthTokenPath, os.Getenv, initialClaudeToken)),
		bootstrap.WithDirtyPools(poolReloadAdapter{appCfg: appCfg, ephemeral: pools.ephemeralPool, syncUsageFn: syncUsage}, workerPool)))
	stopGitSyncWatch := startGitSyncWatch(ctx, reloadTrigger, cur.CredentialSources)
	defer stopGitSyncWatch()
	if provisioner == nil {
		reloadTrigger.Trigger()
	}

	restateSrv := NewEriRestateServer(workerPool, cfg.AgentName, llmFn)
	restateHandler, err := restateSrv.Handler()
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "create restate handler")
	}

	modelDiscoverer := NewModelDiscoverer(appCfg, pools.ephemeralHome, pools.discordHome, pools.poolEnv)

	healthMux := SetupHealthMux(HealthMuxOptions{
		AgentName:         cfg.AgentName,
		MCPRoutes:         mcpRoutes,
		ActiveTurns:       activeTurns,
		ReloadTrigger:     reloadTrigger,
		Pool:              workerPool,
		ModelDiscoverer:   modelDiscoverer,
		Config:            appCfg,
		RestateIngressURL: strutil.FirstNonEmpty(restateIngressURL, defaultRestateIngressURL),
	})

	return runServers(ctx, cfg, restateHandler, healthMux)
}

func newConfiguredProvisioner(appCfg *config.Config, mcpRoutes *env.MCPProxyRoutes, eriURL string) (*env.Provisioner, error) {
	return newConfiguredProvisionerWithToken(appCfg, mcpRoutes, eriURL, readClaudeOAuthToken(claudeOAuthTokenPath, os.Getenv))
}

func newConfiguredProvisionerWithToken(appCfg *config.Config, mcpRoutes *env.MCPProxyRoutes, eriURL, claudeToken string) (*env.Provisioner, error) {
	p, err := env.NewFromConfig(appCfg)
	if err != nil || p == nil {
		return nil, err
	}
	p.WithMCPProxy(mcpRoutes).WithApprovalsURL(eriURL).WithClaudeAuthJSON(claudeToken)
	return p, nil
}

const defaultCredentialWatchPath = "/local/auth/..data"

func gitSyncWatchPaths(sources config.CredentialSources) []string {
	paths := []string{"/share/aerial", "/share/aerial-config"}
	seen := make(map[string]struct{}, 4)
	for _, p := range paths {
		seen[p] = struct{}{}
	}
	addedCred := false
	for _, src := range []config.CredentialSource{sources.OAuth, sources.Codex, sources.Muse} {
		if src.Disabled {
			continue
		}
		p := strings.TrimSpace(src.Path)
		if p == "" {
			continue
		}
		watchPath := filepath.Join(filepath.Dir(p), "..data")
		addedCred = true
		if _, ok := seen[watchPath]; ok {
			continue
		}
		seen[watchPath] = struct{}{}
		paths = append(paths, watchPath)
	}
	if !addedCred {
		paths = append(paths, defaultCredentialWatchPath)
	}
	return paths
}

func startGitSyncWatch(ctx context.Context, trigger *bootstrap.ReloadTrigger, sources config.CredentialSources) func() {
	watchCtx, stopWatch := context.WithCancel(ctx)
	watchDone := make(chan struct{})
	watchPaths := gitSyncWatchPaths(sources)
	go func() {
		defer close(watchDone)
		gitsyncwatch.Watch(watchCtx, watchPaths, gitsyncwatch.DefaultInterval, func(string) {
			trigger.Trigger()
		})
	}()
	return func() {
		stopWatch()
		<-watchDone
	}
}

func runServers(ctx context.Context, cfg Config, restateHandler http.Handler, healthMux http.Handler) error {
	var lc net.ListenConfig
	restateLn, err := lc.Listen(ctx, "tcp", ":"+cfg.RestatePort)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "listen on restate port %s", cfg.RestatePort)
	}
	defer func() {
		if cErr := restateLn.Close(); cErr != nil && !errors.Is(cErr, net.ErrClosed) {
			log.Printf("[eri-restate] Warning closing restate listener: %v", cErr)
		}
	}()

	healthLn, err := lc.Listen(ctx, "tcp", ":"+cfg.HealthPort)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "listen on health port %s", cfg.HealthPort)
	}
	defer func() {
		if cErr := healthLn.Close(); cErr != nil && !errors.Is(cErr, net.ErrClosed) {
			log.Printf("[eri-restate] Warning closing health listener: %v", cErr)
		}
	}()

	if onServerReady != nil {
		onServerReady(restateLn.Addr().String(), healthLn.Addr().String())
	}

	g, gCtx := errgroup.WithContext(ctx)

	var restateProtocols http.Protocols
	restateProtocols.SetHTTP1(true)
	restateProtocols.SetUnencryptedHTTP2(true)

	restateServer := &http.Server{
		Handler:           restateHandler,
		Protocols:         &restateProtocols,
		ReadHeaderTimeout: 10 * time.Second,
	}
	g.Go(func() error {
		log.Printf("[eri-restate] Restate worker listening on :%s", cfg.RestatePort)
		if sErr := restateServer.Serve(restateLn); sErr != nil && !errors.Is(sErr, http.ErrServerClosed) {
			return oops.In(errDomain).Wrapf(sErr, "restate server error")
		}
		return nil
	})

	healthServer := &http.Server{
		Handler:           tracing.Middleware("eri-restate", healthMux),
		ReadHeaderTimeout: 10 * time.Second,
	}
	g.Go(func() error {
		log.Printf("[eri-restate] Health server listening on :%s", cfg.HealthPort)
		if sErr := healthServer.Serve(healthLn); sErr != nil && !errors.Is(sErr, http.ErrServerClosed) {
			return oops.In(errDomain).Wrapf(sErr, "health server error")
		}
		return nil
	})

	g.Go(func() error {
		<-gCtx.Done()
		shutdownCtx, shutdownCancel := context.WithTimeout(context.WithoutCancel(gCtx), 5*time.Second)
		defer shutdownCancel()
		if sErr := restateServer.Shutdown(shutdownCtx); sErr != nil {
			log.Printf("[eri-restate] Warning shutting down restate server: %v", sErr)
		}
		if sErr := healthServer.Shutdown(shutdownCtx); sErr != nil {
			log.Printf("[eri-restate] Warning shutting down health server: %v", sErr)
		}
		return nil
	})

	return g.Wait()
}
