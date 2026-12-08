package runner

import (
	"context"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/samber/oops"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"golang.org/x/sync/singleflight"

	"github.com/azylman/aerial/services/eri/pkg/metrics"
	"github.com/azylman/aerial/services/eri/pkg/session"
)

// PoolConfig specifies parameters for initializing and configuring UnifiedProcessPool.
type PoolConfig struct {
	Engine, ClaudeBin, CodexBin, MuseBin                          string
	AgyBin, Model, DefaultModel, Cwd, GeminiHomeDir, Timezone     string
	Stack                                                         string
	Logger                                                        *slog.Logger
	Env, ExtraEnv, PrewarmedTargets                               []string
	MaxIdle, TargetLockTimeout, HandshakeTimeout                  time.Duration
	TranscriptRescuer                                             func(ctx context.Context, convID string, since time.Time) string
	TerminalTurnRescuer                                           func(ctx context.Context, convID string, since time.Time) string
	WatchdogInterval                                              time.Duration
	WatchdogIdleTimeout                                           time.Duration
	MemoryRetriever                                               MemoryRetriever
	AmbientContextRetriever                                       AmbientContextRetriever
	SessionManager                                                *session.Manager
	OnSessionRotated                                              func(ctx context.Context, targetKey, oldSessionID, newSessionID string) error
	GetSessionRecord                                              func(ctx context.Context, targetKey string) (SessionRecord, error)
	MaxSessionTurns, MinSessionTurns, EmergencyRotationMultiplier int
	// MCPProxyPort is eri's HTTP port when MCP tracing is enabled ("" when disabled); daemons
	// then get ERI_DAEMON_ID and ERI_HOOK_ENDPOINT so the loopback MCP proxy can find their turn.
	MCPProxyPort string
	// DisableIdleEviction keeps pre-warmed daemons alive indefinitely instead of
	// reaping them after MaxIdle. Use for fixed-size pools (e.g. ephemeral workers)
	// where the target set is bounded; leave false for per-thread pools.
	DisableIdleEviction bool
	// IsIdleEvictionExempt exempts individual targets from MaxIdle reaping without affecting BeginDrain, MarkDirty, or Close.
	IsIdleEvictionExempt func(targetKey string) bool
}

// poolSeq numbers pools so daemon IDs stay unique across pools sharing a runtime home and key.
var poolSeq atomic.Int64

// UnifiedProcessPool manages pinned daemons and singleflight pre-warming.
type UnifiedProcessPool struct {
	cfg            PoolConfig
	spawner        DaemonSpawner
	daemons        map[string]*StreamingDaemon
	prewarming     map[string]bool
	targetLocks    map[string]*targetLock
	draining       atomic.Bool
	mu             sync.RWMutex
	targetMu       sync.Mutex
	sf             singleflight.Group
	bgWg           sync.WaitGroup
	watchdogWg     sync.WaitGroup
	watchdogOnce   sync.Once
	closed         bool
	closeOnce      sync.Once
	closeErr       error
	ctx            context.Context
	cancel         context.CancelFunc
	daemonIDPrefix string
}

var (
	_ AgentPool    = (*UnifiedProcessPool)(nil)
	_ AgentSession = (*StreamingDaemon)(nil)
)

// DefaultMaxIdle is the default maximum idle duration for unleased pre-warmed daemons before eviction.
const DefaultMaxIdle = 15 * time.Minute

// ErrPoolDraining indicates the unified process pool is draining.
// AcquireLease remains open so Restate-pinned in-flight turns can finish and
// evict on Release. It is retryable by design: never wrap it with
// restate.ToTerminalError and never map it to 409/412 (see
// services/eri/pkg/queue/turn_contract.go), so the new primary can resume the
// same sessions.
var ErrPoolDraining = errors.New("unified process pool is draining")

// Draining reports whether BeginDrain has latched on this pool.
func (p *UnifiedProcessPool) Draining() bool {
	return p != nil && p.draining.Load()
}

// BeginDrain irreversibly (CompareAndSwap) moves the pool into drain mode:
// ephemeral execution stays allowed, pre-warming stops, and every daemon with zero
// in-flight turns that is not holding a target lock is evicted after unlocking,
// reusing the reapIdlePrewarmedDaemons eligibility via closeEvictedEntries.
// AcquireLease remains open for Restate-pinned in-flight turns, and leased
// daemons evict on Release without calling OnSessionRotated.
func (p *UnifiedProcessPool) BeginDrain() {
	if p == nil {
		return
	}
	if !p.draining.CompareAndSwap(false, true) {
		return
	}
	p.mu.Lock()
	var toEvict []evictedEntry
	for target, d := range p.daemons {
		if d != nil && d.InflightCount() == 0 && !p.isTargetLocked(target) {
			delete(p.daemons, target)
			toEvict = append(toEvict, evictedEntry{targetKey: target, daemon: d})
		}
	}
	p.bgWg.Add(len(toEvict))
	p.mu.Unlock()

	p.closeEvictedEntries(toEvict)
}

// NewUnifiedProcessPool creates a new process pool with the given configuration and spawner.
func NewUnifiedProcessPool(cfg PoolConfig, spawner DaemonSpawner) *UnifiedProcessPool {
	if spawner == nil {
		spawner = &DefaultDaemonSpawner{}
	}
	if cfg.MaxIdle <= 0 {
		cfg.MaxIdle = DefaultMaxIdle
	}
	if cfg.WatchdogInterval <= 0 {
		cfg.WatchdogInterval = DefaultWatchdogInterval
	}
	if cfg.WatchdogIdleTimeout <= 0 {
		cfg.WatchdogIdleTimeout = DefaultWatchdogIdleTimeout
	}
	ctx, cancel := context.WithCancel(context.Background())
	resolvedModel := cfg.Model
	if resolvedModel == "" {
		resolvedModel = cfg.DefaultModel
	}
	cfg.Model, cfg.DefaultModel = resolvedModel, resolvedModel
	pool := &UnifiedProcessPool{
		cfg:            cfg,
		spawner:        spawner,
		daemons:        make(map[string]*StreamingDaemon),
		prewarming:     make(map[string]bool),
		targetLocks:    make(map[string]*targetLock),
		ctx:            ctx,
		cancel:         cancel,
		daemonIDPrefix: fmt.Sprintf("p%d", poolSeq.Add(1)),
	}
	pool.startWatchdogLoop()
	return pool
}

func (p *UnifiedProcessPool) startWatchdogLoop() {
	if p.cfg.DisableIdleEviction {
		return
	}
	p.watchdogOnce.Do(func() {
		p.watchdogWg.Go(func() {
			ticker := time.NewTicker(p.cfg.WatchdogInterval)
			defer ticker.Stop()
			for {
				select {
				case <-p.ctx.Done():
					return
				case <-ticker.C:
					p.reapIdlePrewarmedDaemons()
				}
			}
		})
	})
}

// reapIdlePrewarmedDaemons evicts and terminates unleased daemons whose idle duration exceeds MaxIdle.
// Active leased daemons (holding a target lock or running turns) are kept untouched.
func (p *UnifiedProcessPool) reapIdlePrewarmedDaemons() {
	if p.cfg.DisableIdleEviction {
		return
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}
	maxIdle := p.cfg.MaxIdle
	prewarmed := make(map[string]struct{}, len(p.cfg.PrewarmedTargets))
	for _, t := range p.cfg.PrewarmedTargets {
		if trimmed := strings.TrimSpace(t); trimmed != "" {
			prewarmed[trimmed] = struct{}{}
		}
	}
	now := time.Now()
	var toEvict []evictedEntry
	for target, d := range p.daemons {
		if _, isPrewarmed := prewarmed[strings.TrimSpace(target)]; isPrewarmed {
			continue
		}
		if p.cfg.IsIdleEvictionExempt != nil && p.cfg.IsIdleEvictionExempt(target) {
			continue
		}
		// A daemon is eligible for idle eviction only if it has zero in-flight turns,
		// is not locked by an active session lease, and its last used time exceeds maxIdle.
		if d != nil && d.InflightCount() == 0 && !p.isTargetLocked(target) {
			lastUsed := d.LastUsed()
			if !lastUsed.IsZero() && now.Sub(lastUsed) > maxIdle {
				delete(p.daemons, target)
				toEvict = append(toEvict, evictedEntry{targetKey: target, daemon: d})
			}
		}
	}
	p.bgWg.Add(len(toEvict))
	p.mu.Unlock()

	p.closeEvictedEntries(toEvict)
}

// mcpTarget is the runtime home's directory name (runtimes/<target>), which names the
// target-partitioned MCP config the pool's daemons read.
func (p *UnifiedProcessPool) mcpTarget() string {
	if home := strings.TrimSpace(p.cfg.GeminiHomeDir); home != "" {
		return filepath.Base(home)
	}
	return ""
}

// daemonID is the stable ERI_DAEMON_ID of targetKey's daemon in this pool. Rotations reuse
// it: a target key runs one daemon (and one turn) at a time under its target lock.
func (p *UnifiedProcessPool) daemonID(targetKey string) string {
	return p.daemonIDPrefix + "/" + targetKey
}

func (p *UnifiedProcessPool) isClosed() bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.closed
}

func (p *UnifiedProcessPool) SetTranscriptRescuer(rescuer func(ctx context.Context, convID string, since time.Time) string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg.TranscriptRescuer = rescuer
	for _, d := range p.daemons {
		d.SetTranscriptRescuer(rescuer)
	}
}

// SetSessionManager updates the session manager for rotation guardrail checks.
func (p *UnifiedProcessPool) SetSessionManager(sm *session.Manager) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.cfg.SessionManager = sm
	p.mu.Unlock()
}

// SetSessionCallbacks updates the session record lookup and rotation callbacks.
func (p *UnifiedProcessPool) SetSessionCallbacks(getRec func(ctx context.Context, targetKey string) (SessionRecord, error), onRot func(ctx context.Context, targetKey, oldSessionID, newSessionID string) error) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.cfg.GetSessionRecord, p.cfg.OnSessionRotated = getRec, onRot
	p.mu.Unlock()
}

// UpdateModel updates the model used for newly spawned or rotated daemons in the pool.
func (p *UnifiedProcessPool) UpdateModel(model string) {
	if p == nil {
		return
	}
	trimmed := strings.TrimSpace(model)
	if trimmed == "" {
		return
	}
	p.mu.Lock()
	p.cfg.Model, p.cfg.DefaultModel = trimmed, trimmed
	p.mu.Unlock()
}

// UpdateEngine updates the engine and CLI binaries used for newly spawned or rotated daemons in the pool.
func (p *UnifiedProcessPool) UpdateEngine(engine, claudeBin string, extraBins ...string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.cfg.Engine = strings.TrimSpace(engine)
	p.cfg.ClaudeBin = strings.TrimSpace(claudeBin)
	if len(extraBins) > 0 {
		p.cfg.CodexBin = strings.TrimSpace(extraBins[0])
	}
	if len(extraBins) > 1 {
		p.cfg.MuseBin = strings.TrimSpace(extraBins[1])
	}
	p.mu.Unlock()
}

// Initialize pre-warms configured target daemons sequentially in the caller's context.
func (p *UnifiedProcessPool) Initialize(ctx context.Context) error {
	if p.isClosed() {
		return oops.In(errDomain).Errorf("process pool is closed")
	}
	for _, target := range p.cfg.PrewarmedTargets {
		if p.isClosed() {
			return oops.In(errDomain).Errorf("process pool is closed")
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		initCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
		if err := p.prewarmTarget(initCtx, target); err != nil {
			log.Printf("[UnifiedProcessPool] Warning: pre-warming target %q failed: %v", target, err)
		} else {
			log.Printf("[UnifiedProcessPool] Pre-warmed target %q successfully", target)
		}
		cancel()
	}
	return nil
}

// isStaleIsolatedSession reports whether homeDir has an isolated conversation or brain
// directory (a real non-symlinked directory, or a symlink pointing to a /voice-sessions/ directory)
// that lacks the given session ID on disk.
func isStaleIsolatedSession(homeDir, sessionID string) bool {
	cleanHome, cleanID := strings.TrimSpace(homeDir), strings.TrimSpace(sessionID)
	if cleanHome == "" || cleanID == "" {
		return false
	}
	cliDir := filepath.Join(cleanHome, ".gemini", "antigravity-cli")
	convDir, brainDir := filepath.Join(cliDir, "conversations"), filepath.Join(cliDir, "brain")

	isIsolatedDir := func(p string) bool {
		fi, err := os.Lstat(p)
		if err != nil {
			return false
		}
		if fi.Mode()&os.ModeSymlink == 0 {
			return fi.IsDir()
		}
		target, err := os.Readlink(p)
		if err != nil {
			return false
		}
		cleanTarget := "/" + filepath.ToSlash(filepath.Clean(target)) + "/"
		if !strings.Contains(cleanTarget, "/voice-sessions/") {
			return false
		}
		statFi, err := os.Stat(p)
		return err == nil && statFi.IsDir()
	}
	if !isIsolatedDir(convDir) && !isIsolatedDir(brainDir) {
		return false
	}
	for _, ext := range []string{".pb", ".db"} {
		if _, err := os.Stat(filepath.Join(convDir, cleanID+ext)); err == nil {
			return false
		}
	}
	if _, err := os.Stat(filepath.Join(brainDir, cleanID)); err == nil {
		return false
	}
	return true
}

// resolveTargetSessionRecord resolves the session record for targetKey, clearing stale isolated session state.
func (p *UnifiedProcessPool) resolveTargetSessionRecord(ctx context.Context, targetKey string) SessionRecord {
	trimmedKey := strings.TrimSpace(targetKey)
	if trimmedKey == "" {
		return SessionRecord{}
	}

	p.mu.RLock()
	getRec, homeDir, engine := p.cfg.GetSessionRecord, p.cfg.GeminiHomeDir, p.cfg.Engine
	p.mu.RUnlock()

	var rec SessionRecord
	if getRec != nil && !strings.Contains(trimmedKey, ":") {
		if r, err := getRec(ctx, trimmedKey); err == nil {
			rec = r
		}
	}

	if rec.ActiveSessionID != "" {
		d, ok := p.Get(trimmedKey)
		matchesLiveDaemon := ok && d != nil && !d.IsDirty() && d.SessionID() == rec.ActiveSessionID
		eng := strings.ToLower(strings.TrimSpace(engine))
		isAgyEngine := eng == "" || eng == engineAgy
		if !matchesLiveDaemon && isAgyEngine && isStaleIsolatedSession(homeDir, rec.ActiveSessionID) {
			rec.ActiveSessionID, rec.TurnCount = "", 0
		}
	}
	return rec
}

func (p *UnifiedProcessPool) prewarmTarget(ctx context.Context, targetKey string) error {
	if p.Draining() {
		return nil
	}
	trimmed := strings.TrimSpace(targetKey)
	if trimmed == "" {
		return nil
	}
	if d, ok := p.Get(trimmed); ok && !d.IsDirty() {
		return nil
	}
	tl, acquired := p.tryAcquireTargetLock(trimmed)
	if !acquired {
		return nil
	}
	defer p.releaseTargetLock(trimmed, tl)
	if d, ok := p.Get(trimmed); ok && !d.IsDirty() {
		return nil
	}
	rec := p.resolveTargetSessionRecord(ctx, trimmed)
	_, err := p.GetOrCreate(ctx, trimmed, rec.ActiveSessionID, rec.TurnCount)
	return err
}

func closeEvictedDaemon(oldD *StreamingDaemon, targetKey string) {
	if oldD == nil {
		return
	}
	wasDirty := oldD.IsDirty()
	oldD.MarkDirty()
	if !wasDirty && oldD.InflightCount() > 0 {
		oldD.SetOnTurnFinished(func(d *StreamingDaemon) {
			if closeErr := d.Close(); closeErr != nil {
				log.Printf("[UnifiedProcessPool] Warning: error closing drained daemon %q: %v", targetKey, closeErr)
			}
		})
		if oldD.InflightCount() > 0 {
			return
		}
	}
	if closeErr := oldD.Close(); closeErr != nil {
		log.Printf("[UnifiedProcessPool] Warning: error closing old daemon %q: %v", targetKey, closeErr)
	}
}

func (p *UnifiedProcessPool) canReuseDaemon(d *StreamingDaemon, trimmedSess string) bool {
	if !isDaemonMatch(d, trimmedSess) {
		return false
	}
	if trimmedSess != "" {
		return true
	}
	should, _ := p.ShouldRotate(d)
	return !should
}

func (p *UnifiedProcessPool) checkExistingDaemonForCreateLocked(targetKey, trimmedSess string) (*StreamingDaemon, *StreamingDaemon, string, bool) {
	d, exists := p.daemons[targetKey]
	if !exists || d == nil {
		return nil, nil, trimmedSess, false
	}
	should, rotReason := p.ShouldRotate(d)
	if isDaemonMatch(d, trimmedSess) && (trimmedSess != "" || !should) {
		return d, nil, trimmedSess, true
	}
	if !should && trimmedSess == "" && d.SessionID() != "" && !strings.Contains(targetKey, ":") {
		trimmedSess = d.SessionID()
	}
	delete(p.daemons, targetKey)
	if should && trimmedSess == "" {
		metrics.RecordSessionRotation("pre_flight", "pool", rotReason)
	}
	return nil, d, trimmedSess, false
}

// TurnEnvDir returns the per-home directory under os.TempDir() used for turn_env scripts and synced SA tokens.
func TurnEnvDir(home string) string {
	return filepath.Join(os.TempDir(), "aerial-turn-env", SanitizeDaemonTargetKey(home))
}

// buildDaemonConfig resolves the daemon's config. traceEnv is the daemon.spawn span's
// env-carrier propagation state (TraceCarrierEnv); inherited TRACEPARENT/TRACESTATE/BAGGAGE
// are always replaced by it so a daemon never starts under a stale context.
func (p *UnifiedProcessPool) buildDaemonConfig(targetKey, trimmedSess string, initialTurns []int, traceEnv map[string]string) (DaemonConfig, error) {
	p.mu.RLock()
	cfg := p.cfg
	p.mu.RUnlock()

	var resumeSession bool
	switch strings.ToLower(strings.TrimSpace(cfg.Engine)) {
	case engineClaude:
		if trimmedSess == "" {
			trimmedSess = uuid.New().String()
		}
		resumeSession = cfg.SessionManager != nil && cfg.SessionManager.ClaudeSessionExistsOnDisk(trimmedSess)
	case engineCodex:
		resumeSession = trimmedSess != "" && cfg.SessionManager != nil && cfg.SessionManager.CodexSessionExistsOnDisk(trimmedSess)
	case engineMuse:
		resumeSession = trimmedSess != "" && cfg.SessionManager != nil && cfg.SessionManager.MuseSessionExistsOnDisk(trimmedSess)
	}

	daemonEnv := filterVanadisChunkEnv(cfg.Env)
	if len(daemonEnv) > 0 {
		// An empty env falls back to spawnOnce's minimal BuildAgyEnv, so only a real base
		// env carries the spawn context here.
		daemonEnv = appendTraceEnv(filterTraceEnv(daemonEnv), traceEnv)
	}
	if len(cfg.ExtraEnv) > 0 {
		daemonEnv = append(daemonEnv, cfg.ExtraEnv...)
	}
	var turnEnvFile string
	if home := strings.TrimSpace(cfg.GeminiHomeDir); home != "" {
		turnEnvDir := TurnEnvDir(home)
		if err := os.MkdirAll(turnEnvDir, 0o755); err != nil {
			return DaemonConfig{}, oops.In(errDomain).Wrapf(err, "failed to create turn env directory %q", turnEnvDir)
		}
		turnEnvFile = filepath.Join(turnEnvDir, SanitizeDaemonTargetKey(targetKey)+".sh")
		saTokenDest := filepath.Join(turnEnvDir, "sa-token")
		syncedTokenPath, syncErr := session.SyncTurnSATokenFile(os.Getenv("AERIAL_K8S_SA_TOKEN_SRC"), saTokenDest)
		if syncErr != nil {
			log.Printf("[UnifiedProcessPool] Warning: failed syncing SA token file %q: %v", saTokenDest, syncErr)
		}
		daemonEnv = BuildAgyEnv(AgyEnvInput{
			BaseEnv:      cfg.Env,
			HomeDir:      home,
			Engine:       cfg.Engine,
			TargetID:     targetKey,
			TurnEnvFile:  turnEnvFile,
			SATokenPath:  syncedTokenPath,
			Timezone:     cfg.Timezone,
			DaemonID:     p.daemonID(targetKey),
			MCPProxyPort: cfg.MCPProxyPort,
			TraceEnv:     traceEnv,
			ExtraEnv:     cfg.ExtraEnv,
		})
	}

	initTurnCount := 0
	if len(initialTurns) > 0 && initialTurns[0] > 0 {
		initTurnCount = initialTurns[0]
	}

	watchdogInterval := cfg.WatchdogInterval
	if watchdogInterval <= 0 {
		watchdogInterval = DefaultWatchdogInterval
	}
	watchdogIdleTimeout := cfg.WatchdogIdleTimeout
	if watchdogIdleTimeout <= 0 {
		watchdogIdleTimeout = DefaultWatchdogIdleTimeout
	}

	return DaemonConfig{
		Engine: cfg.Engine, ClaudeBin: cfg.ClaudeBin, CodexBin: cfg.CodexBin, MuseBin: cfg.MuseBin, ResumeSession: resumeSession,
		ThreadID: targetKey, SessionID: trimmedSess, InitialTurnCount: initTurnCount,
		Model: cfg.Model, AgyBin: cfg.AgyBin, Cwd: cfg.Cwd, Env: daemonEnv,
		GeminiHomeDir: cfg.GeminiHomeDir, TurnEnvFile: turnEnvFile, Timeout: cfg.HandshakeTimeout,
		TranscriptRescuer: cfg.TranscriptRescuer, TerminalTurnRescuer: cfg.TerminalTurnRescuer,
		WatchdogInterval: watchdogInterval, WatchdogIdleTimeout: watchdogIdleTimeout,
		MemoryRetriever:         cfg.MemoryRetriever,
		AmbientContextRetriever: cfg.AmbientContextRetriever,
		Stack:                   cfg.Stack,
		Logger:                  cfg.Logger,
	}, nil
}

// spawnStreamingDaemonWithRetry builds the daemon config under the daemon.spawn span, so the
// daemon's env carries that span as TRACEPARENT (plus TRACESTATE and BAGGAGE) for every engine,
// then starts it, retrying once on a handshake timeout. ctx bounds
// startup handshakes and retries; the daemon itself runs on the pool's
// long-lived ctx so it outlives the turn that spawned it. For agy the span ends after the init
// handshake; for claude it covers the fork, and the init arrival is a daemon.init turn event.
func (p *UnifiedProcessPool) spawnStreamingDaemonWithRetry(ctx context.Context, targetKey, trimmedSess string, initialTurns []int) (*StreamingDaemon, error) {
	// Startup ends on either budget expiration or pool shutdown.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(p.ctx, cancel) //nolint:contextcheck // Pool shutdown must also interrupt a caller-bounded handshake.
	defer stop()
	spanCtx, span := startChildOf(ctx, spanDaemonSpawn)
	defer span.End()
	daemonCfg, err := p.buildDaemonConfig(targetKey, trimmedSess, initialTurns, TraceCarrierEnv(spanCtx, otel.GetTextMapPropagator()))
	if err != nil {
		span.SetStatus(codes.Error, "daemon config failed")
		return nil, err
	}
	span.SetAttributes(attrAgentEngine.String(daemonCfg.engineName()))
	attempts := 1
	daemon, spawnErr := StartStreamingDaemon(p.ctx, ctx, daemonCfg, p.spawner)
	if spawnErr != nil && strings.Contains(spawnErr.Error(), "daemon startup timed out waiting for init event") && p.ctx.Err() == nil && ctx.Err() == nil {
		log.Printf("[UnifiedProcessPool] Warning: cold-start handshake timed out for target %q; retrying once...", targetKey)
		attempts++
		daemon, spawnErr = StartStreamingDaemon(p.ctx, ctx, daemonCfg, p.spawner)
	}
	span.SetAttributes(attrDaemonAttempts.Int(attempts))
	if spawnErr != nil {
		span.SetStatus(codes.Error, "daemon spawn failed")
		if p.isClosed() {
			return nil, oops.In(errDomain).Errorf("process pool is closed")
		}
		return nil, oops.In(errDomain).With("target", targetKey).Wrapf(spawnErr, "failed to start daemon for target %q", targetKey)
	}
	return daemon, nil
}

func (p *UnifiedProcessPool) registerSpawnedDaemon(targetKey string, daemon *StreamingDaemon) error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		if closeErr := daemon.Close(); closeErr != nil {
			log.Printf("[UnifiedProcessPool] Warning: failed closing daemon after pool closed: %v", closeErr)
		}
		return oops.In(errDomain).Errorf("process pool is closed")
	}
	prev := p.daemons[targetKey]
	p.daemons[targetKey] = daemon
	p.mu.Unlock()
	if prev != nil && prev != daemon {
		closeEvictedDaemon(prev, targetKey)
	}
	return nil
}

// GetOrCreate retrieves an active StreamingDaemon for targetKey, or starts one via singleflight.
func (p *UnifiedProcessPool) GetOrCreate(ctx context.Context, targetKey string, sessionID string, initialTurns ...int) (*StreamingDaemon, error) {
	trimmedSess := strings.TrimSpace(sessionID)
	p.mu.RLock()
	if p.closed {
		p.mu.RUnlock()
		return nil, oops.In(errDomain).Errorf("process pool is closed")
	}
	if d := p.daemons[targetKey]; p.canReuseDaemon(d, trimmedSess) {
		p.mu.RUnlock()
		return d, nil
	}
	p.mu.RUnlock()

	res, err, _ := p.sf.Do(targetKey, func() (any, error) {
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			return nil, oops.In(errDomain).Errorf("process pool is closed")
		}
		reusable, evicted, updatedSess, reused := p.checkExistingDaemonForCreateLocked(targetKey, trimmedSess)
		trimmedSess = updatedSess
		p.mu.Unlock()
		if evicted != nil {
			closeEvictedDaemon(evicted, targetKey)
		}
		if reused {
			return reusable, nil
		}

		daemon, err := p.spawnStreamingDaemonWithRetry(ctx, targetKey, trimmedSess, initialTurns)
		if err != nil {
			return nil, err
		}

		if err := p.registerSpawnedDaemon(targetKey, daemon); err != nil {
			return nil, err
		}
		return daemon, nil
	})

	if err != nil {
		return nil, err
	}
	daemon, ok := res.(*StreamingDaemon)
	if !ok || daemon == nil {
		return nil, oops.In(errDomain).Errorf("unexpected nil daemon from singleflight")
	}
	return daemon, nil
}

// EvictSession closes and removes the active daemon for targetKey.
func (p *UnifiedProcessPool) EvictSession(targetKey string) error {
	if p == nil {
		return nil
	}
	p.mu.Lock()
	d, exists := p.daemons[targetKey]
	delete(p.daemons, targetKey)
	p.mu.Unlock()
	if exists && d != nil {
		return d.Close()
	}
	return nil
}

func isDaemonMatch(d *StreamingDaemon, trimmedSess string) bool {
	if d == nil || d.State() == StateClosed || d.IsDirty() {
		return false
	}
	if trimmedSess == "" {
		return true
	}
	return d.SessionID() == "" || d.SessionID() == trimmedSess
}

// Close gracefully terminates all daemons tracked by the pool.
func (p *UnifiedProcessPool) Close() error {
	if p == nil {
		return nil
	}
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed = true
		toClose := p.daemons
		p.daemons = make(map[string]*StreamingDaemon)
		p.mu.Unlock()
		if p.cancel != nil {
			p.cancel()
		}
		p.watchdogWg.Wait()
		p.bgWg.Wait()

		var wg sync.WaitGroup
		var errMu sync.Mutex
		var errs []error
		for target, d := range toClose {
			if d != nil {
				wg.Add(1)
				go func(tKey string, daemon *StreamingDaemon) {
					defer wg.Done()
					if err := daemon.Close(); err != nil {
						errMu.Lock()
						errs = append(errs, oops.In(errDomain).With("target", tKey).Wrapf(err, "error closing daemon %q", tKey))
						errMu.Unlock()
					}
				}(target, d)
			}
		}
		wg.Wait()
		if len(errs) > 0 {
			p.closeErr = oops.In(errDomain).Errorf("errors closing pool daemons: %v", errs)
		}
	})
	return p.closeErr
}

func (p *UnifiedProcessPool) Get(targetKey string) (*StreamingDaemon, bool) {
	if p == nil {
		return nil, false
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	d, ok := p.daemons[targetKey]
	return d, ok && d != nil && d.State() != StateClosed
}

// SessionIDFor returns the CLI session ID of the live daemon pinned to targetKey; false when none is live.
func (p *UnifiedProcessPool) SessionIDFor(targetKey string) (string, bool) {
	d, ok := p.Get(targetKey)
	if !ok {
		return "", false
	}
	return d.SessionID(), true
}

func (p *UnifiedProcessPool) UpdatePrewarmedTargets(targets []string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if targets == nil {
		p.cfg.PrewarmedTargets = nil
		return
	}
	seen := make(map[string]bool, len(targets))
	newTargets := make([]string, 0, len(targets))
	for _, t := range targets {
		if trimmed := strings.TrimSpace(t); trimmed != "" && !seen[trimmed] {
			seen[trimmed] = true
			newTargets = append(newTargets, trimmed)
		}
	}
	p.cfg.PrewarmedTargets = newTargets
	if len(newTargets) > 0 {
		p.startWatchdogLoop()
	}
}

type evictedEntry struct {
	targetKey string
	daemon    *StreamingDaemon
}

func (p *UnifiedProcessPool) shouldPrewarmTargetLocked(target string) bool {
	if p.draining.Load() {
		return false
	}
	if p.prewarming[target] || p.isTargetLocked(target) {
		return false
	}
	d, exists := p.daemons[target]
	return !exists || d == nil || d.State() == StateClosed
}

func (p *UnifiedProcessPool) collectDirtyEvictionsAndPrewarmsLocked() ([]evictedEntry, []string) {
	var toClose []evictedEntry
	var toPrewarm []string

	prewarmedSet := make(map[string]bool, len(p.cfg.PrewarmedTargets))
	for _, target := range p.cfg.PrewarmedTargets {
		prewarmedSet[target] = true
	}

	for target, d := range p.daemons {
		if d == nil {
			continue
		}
		if d.InflightCount() == 0 && !p.isTargetLocked(target) {
			delete(p.daemons, target)
			toClose = append(toClose, evictedEntry{targetKey: target, daemon: d})
			d.MarkDirty()
			if !p.draining.Load() && prewarmedSet[target] && !p.prewarming[target] {
				p.prewarming[target] = true
				toPrewarm = append(toPrewarm, target)
			}
		} else {
			d.MarkDirty()
		}
	}

	for _, rawTarget := range p.cfg.PrewarmedTargets {
		target := strings.TrimSpace(rawTarget)
		if target != "" && p.shouldPrewarmTargetLocked(target) {
			p.prewarming[target] = true
			toPrewarm = append(toPrewarm, target)
		}
	}

	p.bgWg.Add(len(toClose) + len(toPrewarm))
	return toClose, toPrewarm
}

// MarkDirty marks all active daemons as dirty and optimistically rotates idle daemons.
func (p *UnifiedProcessPool) MarkDirty() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return
	}

	toClose, toPrewarm := p.collectDirtyEvictionsAndPrewarmsLocked()
	p.mu.Unlock()

	p.closeEvictedEntries(toClose)

	for _, target := range toPrewarm {
		go p.rewarmTarget(p.ctx, target)
	}
}

func (p *UnifiedProcessPool) closeEvictedEntries(entries []evictedEntry) {
	for _, entry := range entries {
		go func(e evictedEntry) {
			defer p.bgWg.Done()
			if err := e.daemon.Close(); err != nil {
				log.Printf("[UnifiedProcessPool] Warning: error closing evicted daemon %q: %v", e.targetKey, err)
			}
		}(entry)
	}
}

// rewarmTarget re-spawns a prewarmed target evicted by MarkDirty. ctx is the pool's lifetime:
// the re-warm belongs to the pool, not to whoever marked it dirty.
func (p *UnifiedProcessPool) rewarmTarget(ctx context.Context, tKey string) {
	defer p.bgWg.Done()
	defer func() {
		p.mu.Lock()
		delete(p.prewarming, tKey)
		p.mu.Unlock()
	}()
	initCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	if err := p.prewarmTarget(initCtx, tKey); err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("[UnifiedProcessPool] Warning: re-warming prewarmed target %q failed: %v", tKey, err)
	}
}

// Session rotation thresholds for memory pressure mitigation and context compaction.
const (
	DefaultMinSessionTurns             = session.DefaultMinSessionTurns
	DefaultEmergencyRotationMultiplier = session.DefaultEmergencyRotationMultiplier
	DefaultMaxSessionTurns             = session.DefaultMaxSessionTurns
	DefaultMaxSessionSteps             = session.DefaultMaxSessionSteps
	DefaultMaxTranscriptByte           = session.DefaultMaxTranscriptBytes
	DefaultMaxTranscriptBytes          = session.DefaultMaxTranscriptBytes
	DefaultMaxSessionDBBytes           = session.DefaultMaxSessionDBBytes
)

// ShouldRotate evaluates whether a daemon has reached its session lifetime thresholds.
func (p *UnifiedProcessPool) ShouldRotate(d *StreamingDaemon) (bool, string) {
	if d == nil || d.InflightCount() > 0 {
		return false, ""
	}
	if d.IsDirty() {
		return true, "daemon marked dirty during in-flight turn"
	}

	minTurns, maxTurns, mult := DefaultMinSessionTurns, DefaultMaxSessionTurns, DefaultEmergencyRotationMultiplier
	if p != nil {
		if p.cfg.MinSessionTurns > 0 {
			minTurns = p.cfg.MinSessionTurns
		}
		if p.cfg.MaxSessionTurns > 0 {
			maxTurns = p.cfg.MaxSessionTurns
		}
		if p.cfg.EmergencyRotationMultiplier > 0 {
			mult = p.cfg.EmergencyRotationMultiplier
		}
	}

	currentTurns := d.TurnCount()
	var transcriptTurns, steps int
	var size, dbSize int64
	if p != nil && p.cfg.SessionManager != nil && d.SessionID() != "" {
		if transcriptTurns = p.cfg.SessionManager.CountTranscriptTurns(d.SessionID()); transcriptTurns > currentTurns {
			currentTurns = transcriptTurns
		}
		steps = p.cfg.SessionManager.CountTranscriptSteps(d.SessionID())
		size = p.cfg.SessionManager.GetTranscriptSize(d.SessionID())
		dbSize = p.cfg.SessionManager.GetSessionDBSize(d.SessionID())
	}

	if currentTurns >= maxTurns {
		if d.TurnCount() >= maxTurns {
			return true, fmt.Sprintf("turn count threshold exceeded (%d >= %d)", d.TurnCount(), maxTurns)
		}
		return true, fmt.Sprintf("transcript turn count threshold exceeded (%d >= %d)", transcriptTurns, maxTurns)
	}

	stepThresh, sizeThresh, dbThresh := DefaultMaxSessionSteps, int64(DefaultMaxTranscriptBytes), int64(DefaultMaxSessionDBBytes)
	prefix := ""
	if currentTurns < minTurns {
		stepThresh *= mult
		sizeThresh *= int64(mult)
		dbThresh *= int64(mult)
		prefix = " emergency"
	}
	if steps >= stepThresh {
		return true, fmt.Sprintf("transcript step count%s threshold exceeded (%d >= %d)", prefix, steps, stepThresh)
	}
	if size >= sizeThresh {
		return true, fmt.Sprintf("transcript file size%s threshold exceeded (%d >= %d bytes)", prefix, size, sizeThresh)
	}
	if dbSize >= dbThresh {
		return true, fmt.Sprintf("session DB size%s threshold exceeded (%d >= %d bytes)", prefix, dbSize, dbThresh)
	}
	return false, ""
}

// RotateDaemon evicts and closes the existing daemon for targetKey, then spawns a fresh daemon.
func (p *UnifiedProcessPool) RotateDaemon(ctx context.Context, targetKey string, summary string) (*StreamingDaemon, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, oops.In(errDomain).Errorf("process pool is closed")
	}
	oldDaemon := p.daemons[targetKey]
	delete(p.daemons, targetKey)
	p.mu.Unlock()

	if summary != "" {
		log.Printf("[UnifiedProcessPool] Rotating daemon %q with summary compaction (%d bytes)", targetKey, len(summary))
	}
	if oldDaemon != nil {
		if err := oldDaemon.Close(); err != nil {
			log.Printf("[UnifiedProcessPool] Warning: error closing old daemon %q during rotation: %v", targetKey, err)
		}
	}
	newDaemon, err := p.GetOrCreate(ctx, targetKey, "")
	if err != nil {
		return nil, oops.In(errDomain).With("target", targetKey).Wrapf(err, "failed creating rotated daemon for %q", targetKey)
	}
	return newDaemon, nil
}

// ExecuteEphemeral dispatches a prompt to targetKey's daemon and synchronously awaits the response.
func (p *UnifiedProcessPool) ExecuteEphemeral(ctx context.Context, targetKey, prompt string) (string, error) {
	if p == nil {
		return "", oops.In(errDomain).Errorf("process pool is nil")
	}
	if strings.TrimSpace(targetKey) == "" {
		return "", oops.In(errDomain).Errorf("target key cannot be empty")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	daemon, err := p.GetOrCreate(ctx, targetKey, "")
	if err != nil {
		return "", oops.In(errDomain).With("target", targetKey).Wrapf(err, "failed to acquire ephemeral daemon for %q", targetKey)
	}
	sink := NewThrowawayTurnSink()
	turnCtx := &TurnContext{Ctx: ctx, TurnID: uuid.New().String(), Prompt: prompt, Sink: sink, CreatedAt: time.Now()}
	if err = daemon.Send(prompt, turnCtx); err != nil {
		return "", oops.In(errDomain).With("target", targetKey).Wrapf(err, "failed sending turn to ephemeral daemon %q", targetKey)
	}
	res, err := sink.ResultContext(ctx)
	if err != nil {
		return "", err
	}
	if should, _ := p.ShouldRotate(daemon); should {
		go func() { //nolint:contextcheck // rotation is pool upkeep bounded by the pool's lifetime, not this request
			rotCtx, cancel := context.WithTimeout(p.ctx, 35*time.Second)
			defer cancel()
			if _, rotErr := p.RotateDaemon(rotCtx, targetKey, ""); rotErr != nil {
				log.Printf("[UnifiedProcessPool] Warning: ephemeral daemon rotation failed for %q: %v", targetKey, rotErr)
			}
		}()
	}
	return res, nil
}

// Model returns the model new daemons are spawned with, or "" when the pool is nil.
func (p *UnifiedProcessPool) Model() string {
	if p == nil {
		return ""
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.cfg.Model
}

// Engine returns the engine new daemons are spawned with, or "" when the pool is nil.
func (p *UnifiedProcessPool) Engine() string {
	if p == nil {
		return ""
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.cfg.Engine
}

// EphemeralLLMFunc returns a runner.LLMFunc that executes prompts against targetKey.
func (p *UnifiedProcessPool) EphemeralLLMFunc(targetKey string) LLMFunc {
	return func(ctx context.Context, model, prompt string) (string, error) {
		if p == nil {
			return "", oops.In(errDomain).Errorf("process pool is nil")
		}
		return p.ExecuteEphemeral(ctx, targetKey, prompt)
	}
}

type targetLock struct {
	sem  chan struct{}
	refs int32
}

func (p *UnifiedProcessPool) isTargetLocked(targetKey string) bool {
	p.targetMu.Lock()
	defer p.targetMu.Unlock()
	tl, ok := p.targetLocks[targetKey]
	return ok && tl != nil && len(tl.sem) > 0
}

func (p *UnifiedProcessPool) tryAcquireTargetLock(targetKey string) (*targetLock, bool) {
	p.targetMu.Lock()
	defer p.targetMu.Unlock()
	if p.targetLocks == nil {
		p.targetLocks = make(map[string]*targetLock)
	}
	tl, ok := p.targetLocks[targetKey]
	if !ok {
		tl = &targetLock{sem: make(chan struct{}, 1)}
		p.targetLocks[targetKey] = tl
	}
	select {
	case tl.sem <- struct{}{}:
		tl.refs++
		return tl, true
	default:
		if tl.refs <= 0 {
			delete(p.targetLocks, targetKey)
		}
		return nil, false
	}
}

func acquirePoolTargetLock(ctx context.Context, mu *sync.Mutex, locks *map[string]*targetLock, targetKey string, timeout time.Duration) (*targetLock, error) {
	if mu == nil || locks == nil {
		return nil, oops.In(errDomain).New("target lock state is uninitialized")
	}
	mu.Lock()
	if *locks == nil {
		*locks = make(map[string]*targetLock)
	}
	tl, ok := (*locks)[targetKey]
	if !ok {
		tl = &targetLock{sem: make(chan struct{}, 1)}
		(*locks)[targetKey] = tl
	}
	tl.refs++
	mu.Unlock()

	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	lockCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	select {
	case tl.sem <- struct{}{}:
		return tl, nil
	case <-lockCtx.Done():
		releasePoolTargetLock(mu, *locks, targetKey, tl, false)
		return nil, oops.In(errDomain).With("target", targetKey).Wrapf(lockCtx.Err(), "timeout waiting for target lock for %s", targetKey)
	}
}

func releasePoolTargetLock(mu *sync.Mutex, locks map[string]*targetLock, targetKey string, tl *targetLock, held bool) {
	if tl == nil {
		return
	}
	if held {
		select {
		case <-tl.sem:
		default:
		}
	}
	if mu == nil {
		return
	}
	mu.Lock()
	tl.refs--
	if tl.refs <= 0 && locks != nil {
		delete(locks, targetKey)
	}
	mu.Unlock()
}

func (p *UnifiedProcessPool) acquireTargetLock(ctx context.Context, targetKey string) (*targetLock, error) {
	_, span := startChildOf(ctx, spanSessionLockWait)
	defer span.End()
	tl, err := acquirePoolTargetLock(ctx, &p.targetMu, &p.targetLocks, targetKey, p.cfg.TargetLockTimeout)
	if err != nil {
		span.SetStatus(codes.Error, "session lock wait failed")
	}
	return tl, err
}

func (p *UnifiedProcessPool) releaseTargetLock(targetKey string, tl *targetLock) {
	releasePoolTargetLock(&p.targetMu, p.targetLocks, targetKey, tl, true)
}

// isLeaseCold reports whether a lease must be treated as cold: the recorded turn
// count is at most one, the record carries no active session, or the daemon's
// session differs from the record's active session (e.g. resume fell back to a
// fresh session), so the new primary resumes rather than continues.
func isLeaseCold(recTurnCount int, recActiveSessionID, daemonSessionID string) bool {
	if recTurnCount <= 1 || strings.TrimSpace(recActiveSessionID) == "" {
		return true
	}
	sess := strings.TrimSpace(daemonSessionID)
	if sess == "" {
		sess = strings.TrimSpace(recActiveSessionID)
	}
	return sess != "" && sess != strings.TrimSpace(recActiveSessionID)
}

// AcquireLease blocks until the target lock is acquired and returns an exclusive SessionLease.
func (p *UnifiedProcessPool) AcquireLease(ctx context.Context, targetKey string) (SessionLease, error) {
	if p == nil {
		return nil, oops.In(errDomain).New("unified process pool is uninitialized")
	}
	trimmedKey := strings.TrimSpace(targetKey)
	if trimmedKey == "" {
		return nil, oops.In(errDomain).New("targetKey cannot be empty")
	}

	tl, err := p.acquireTargetLock(ctx, trimmedKey)
	if err != nil {
		return nil, err
	}

	rec := p.resolveTargetSessionRecord(ctx, trimmedKey)
	d, dErr := p.GetOrCreate(ctx, trimmedKey, rec.ActiveSessionID, rec.TurnCount)
	if dErr != nil {
		p.releaseTargetLock(trimmedKey, tl)
		return nil, oops.In(errDomain).With("target", trimmedKey).Wrapf(dErr, "failed to get or create daemon for %s", trimmedKey)
	}

	sessID := d.SessionID()
	if sessID == "" {
		sessID = rec.ActiveSessionID
	}
	isCold, turnCount := isLeaseCold(rec.TurnCount, rec.ActiveSessionID, d.SessionID()), rec.TurnCount
	if isCold {
		turnCount = 0
	}

	return &unifiedSessionLease{
		pool:       p,
		daemon:     d,
		targetKey:  trimmedKey,
		sessionID:  sessID,
		prevSessID: rec.PreviousSessionID,
		isCold:     isCold,
		turnCount:  turnCount,
		lock:       tl,
	}, nil
}

type unifiedSessionLease struct {
	pool                             *UnifiedProcessPool
	daemon                           *StreamingDaemon
	lock                             *targetLock
	targetKey, sessionID, prevSessID string
	turnCount                        int
	isCold, cancelRotation           bool
	releaseOnce                      sync.Once
	mu                               sync.RWMutex
}

var (
	_ SessionLease    = (*unifiedSessionLease)(nil)
	_ ActiveTurnOwner = (*unifiedSessionLease)(nil)
)

// ActiveTurn identifies the daemon executing this lease's turns.
func (l *unifiedSessionLease) ActiveTurn() ActiveTurn {
	return ActiveTurn{DaemonID: l.pool.daemonID(l.targetKey), Target: l.pool.mcpTarget(), ConversationID: l.SessionID()}
}

func (l *unifiedSessionLease) SessionID() string {
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.daemon != nil && l.daemon.SessionID() != "" {
		return l.daemon.SessionID()
	}
	return l.sessionID
}

func (l *unifiedSessionLease) PreviousSessionID() string { return l.prevSessID }
func (l *unifiedSessionLease) IsCold() bool              { return l.isCold }
func (*unifiedSessionLease) IsEphemeral() bool           { return false }
func (l *unifiedSessionLease) TurnCount() int            { return l.turnCount }
func (l *unifiedSessionLease) MarkDirty() {
	if l != nil {
		l.mu.RLock()
		d := l.daemon
		l.mu.RUnlock()
		if d != nil {
			d.MarkDirty()
		}
	}
}

func (l *unifiedSessionLease) ensureActiveDaemon(ctx context.Context) error {
	l.mu.RLock()
	d := l.daemon
	pool := l.pool
	targetKey := l.targetKey
	sessID := l.sessionID
	turnCount := l.turnCount
	l.mu.RUnlock()
	if pool == nil || (d != nil && d.State() != StateClosed && !d.IsDirty()) {
		return nil
	}
	refreshed, err := pool.GetOrCreate(ctx, targetKey, sessID, turnCount)
	if err != nil {
		return err
	}
	l.mu.Lock()
	l.daemon = refreshed
	if refreshed.SessionID() != "" {
		l.sessionID = refreshed.SessionID()
	}
	l.mu.Unlock()
	return nil
}

func (l *unifiedSessionLease) evaluateEmptyResponseOutcome(ctx context.Context, turn *TurnContext, res *TurnResult) {
	if res == nil || IsSubstantiveResponse(res.Response) {
		return
	}
	l.mu.RLock()
	sessID := l.sessionID
	d := l.daemon
	l.mu.RUnlock()
	isQuota := IsQuotaPause(res.Stderr, "") || IsCapacityBlip(res.Stderr, "")
	if !isQuota && l.pool != nil && l.pool.cfg.SessionManager != nil && sessID != "" {
		if tErr, err := l.pool.cfg.SessionManager.ExtractLastTurnError(ctx, sessID, turn.CreatedAt); err == nil && (IsQuotaPause(tErr, "") || IsCapacityBlip(tErr, "")) {
			isQuota = true
		}
	}
	if isQuota {
		l.mu.Lock()
		l.cancelRotation = true
		l.mu.Unlock()
	} else if d != nil {
		d.MarkDirty()
	}
}

func (l *unifiedSessionLease) Execute(ctx context.Context, turn *TurnContext) (*TurnResult, error) {
	if turn == nil {
		return nil, oops.In(errDomain).New("turn context cannot be nil")
	}
	l.mu.Lock()
	l.cancelRotation = false
	l.mu.Unlock()
	turnCopy := *turn
	if turnCopy.Ctx == nil {
		turnCopy.Ctx = ctx
	}
	handleErr := func(err error) {
		l.mu.Lock()
		l.cancelRotation = true
		d := l.daemon
		l.mu.Unlock()
		if !IsQuotaPause(err.Error(), "") && !IsCapacityBlip(err.Error(), "") && d != nil {
			d.MarkDirty()
		}
	}
	if err := ctx.Err(); err != nil {
		handleErr(err)
		return nil, err
	}
	bufSink := NewBufferingTurnSink(BufferingTurnSinkConfig{})
	origSink := turn.Sink
	turnCopy.Sink = &leaseTurnSinkWrapper{inner: origSink, buf: bufSink}
	if err := l.ensureActiveDaemon(ctx); err != nil {
		handleErr(err)
		return nil, err
	}
	l.mu.RLock()
	d := l.daemon
	l.mu.RUnlock()
	if err := d.Send(compileLeasePrompt(&turnCopy, l.isCold, l.prevSessID), &turnCopy); err != nil {
		handleErr(err)
		return nil, err
	}
	res, waitErr := bufSink.Wait(ctx)
	l.mu.Lock()
	if l.daemon != nil && l.daemon.SessionID() != "" {
		l.sessionID = l.daemon.SessionID()
	}
	if res != nil && res.ConversationID != "" {
		l.sessionID = res.ConversationID
	}
	l.mu.Unlock()
	if waitErr != nil {
		handleErr(waitErr)
		l.terminateIfAborted(ctx, d, waitErr)
		return nil, waitErr
	}
	l.evaluateEmptyResponseOutcome(ctx, &turnCopy, res)
	l.mu.Lock()
	l.turnCount++
	l.isCold = false
	l.mu.Unlock()
	return res, nil
}

func (l *unifiedSessionLease) terminateIfAborted(ctx context.Context, d *StreamingDaemon, waitErr error) {
	if d == nil || (!errors.Is(waitErr, context.Canceled) && !errors.Is(waitErr, context.DeadlineExceeded) && ctx.Err() == nil && d.InflightCount() == 0) {
		return
	}
	d.MarkDirty()
	if l.pool != nil {
		l.pool.mu.Lock()
		if l.pool.daemons[l.targetKey] == d {
			delete(l.pool.daemons, l.targetKey)
		}
		l.pool.mu.Unlock()
	}
	if closeErr := d.Close(); closeErr != nil {
		log.Printf("[UnifiedProcessPool] Warning: error closing aborted daemon %q: %v", l.targetKey, closeErr)
	}
}

func (l *unifiedSessionLease) evaluateRotation() (bool, string) {
	if l == nil || l.pool == nil {
		return false, ""
	}
	l.mu.RLock()
	cancelRot := l.cancelRotation
	targetKey := l.targetKey
	d := l.daemon
	poolClosed := l.pool.isClosed()
	turnCount := l.turnCount
	l.mu.RUnlock()

	maxTurns := DefaultMaxSessionTurns
	if l.pool != nil && l.pool.cfg.MaxSessionTurns > 0 {
		maxTurns = l.pool.cfg.MaxSessionTurns
	}

	if cancelRot || strings.Contains(targetKey, "-ondemand-") || (d != nil && d.State() == StateClosed && !poolClosed) {
		if turnCount > maxTurns {
			metrics.RecordUnrotatedSessionTurn()
		}
		return false, ""
	}
	shouldRotate, reason := l.pool.ShouldRotate(d)
	if !shouldRotate && turnCount >= maxTurns {
		shouldRotate, reason = true, fmt.Sprintf("reached maximum turn threshold (%d)", maxTurns)
	}
	if !shouldRotate && turnCount > maxTurns {
		metrics.RecordUnrotatedSessionTurn()
	}
	return shouldRotate, reason
}

func (l *unifiedSessionLease) ShouldRotate() bool {
	shouldRotate, _ := l.evaluateRotation()
	return shouldRotate
}

func (l *unifiedSessionLease) Release() error {
	if l == nil || l.pool == nil {
		return nil
	}
	var releaseErr error
	l.releaseOnce.Do(func() {
		if l.pool.Draining() {
			if evictErr := l.pool.EvictSession(l.targetKey); evictErr != nil {
				log.Printf("[UnifiedProcessPool] Warning evicting session for %s during drain: %v", l.targetKey, evictErr)
				releaseErr = evictErr
			}
			l.pool.releaseTargetLock(l.targetKey, l.lock)
			return
		}
		shouldRotate, reason := l.evaluateRotation()
		if !shouldRotate {
			l.pool.releaseTargetLock(l.targetKey, l.lock)
			return
		}
		l.mu.RLock()
		targetKey := l.targetKey
		oldSessionID := l.sessionID
		l.mu.RUnlock()

		l.pool.mu.RLock()
		if l.pool.closed {
			l.pool.mu.RUnlock()
			l.pool.releaseTargetLock(targetKey, l.lock)
			releaseErr = oops.In(errDomain).Errorf("process pool is closed")
			return
		}
		l.pool.bgWg.Add(1)
		l.pool.mu.RUnlock()

		log.Printf("[UnifiedProcessPool] Session rotation triggered for %s (reason: %s)", targetKey, reason)
		metrics.RecordSessionRotation("turn_end", "pool", reason)

		go l.pool.rotateReleasedTarget(targetKey, oldSessionID, l.lock)
	})
	return releaseErr
}

func (p *UnifiedProcessPool) rotateReleasedTarget(targetKey, oldSessionID string, lock *targetLock) {
	defer p.bgWg.Done()
	defer p.releaseTargetLock(targetKey, lock)

	if p.Draining() {
		if evictErr := p.EvictSession(targetKey); evictErr != nil {
			log.Printf("[UnifiedProcessPool] Warning evicting session for %s during drain: %v", targetKey, evictErr)
		}
		return
	}

	rotCtx, cancel := context.WithTimeout(p.ctx, 35*time.Second)
	defer cancel()

	newDaemon, rotErr := p.RotateDaemon(rotCtx, targetKey, "")
	if rotErr != nil {
		log.Printf("[UnifiedProcessPool] Warning rotating daemon for %s: %v", targetKey, rotErr)
		if evictErr := p.EvictSession(targetKey); evictErr != nil {
			log.Printf("[UnifiedProcessPool] Warning evicting session for %s: %v", targetKey, evictErr)
		}
		return
	}

	if p.Draining() {
		if evictErr := p.EvictSession(targetKey); evictErr != nil {
			log.Printf("[UnifiedProcessPool] Warning evicting session for %s during drain: %v", targetKey, evictErr)
		}
		return
	}

	if newSessionID := newDaemon.SessionID(); p.cfg.OnSessionRotated != nil && newSessionID != "" {
		if rotErr := p.cfg.OnSessionRotated(rotCtx, targetKey, oldSessionID, newSessionID); rotErr != nil {
			log.Printf("[UnifiedProcessPool] Persistence callback failed during rotation for %s: %v. Evicting daemon to maintain DB truth.", targetKey, rotErr)
			if evictErr := p.EvictSession(targetKey); evictErr != nil {
				log.Printf("[UnifiedProcessPool] Warning evicting session for %s: %v", targetKey, evictErr)
			}
		}
	}
}
