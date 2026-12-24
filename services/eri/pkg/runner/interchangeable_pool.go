package runner

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/samber/oops"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/azylman/aerial/services/eri/pkg/metrics"
	"github.com/azylman/aerial/services/eri/pkg/session"
)

// InterchangeablePoolConfig specifies sizing and naming configuration for an InterchangeablePool.
type InterchangeablePoolConfig struct {
	WorkerCount int    // 0 means zero prewarmed workers; < 0 clamps to 0
	MaxOverflow int    // defaults to 4 if <= 0
	KeyPrefix   string // defaults to "ephemeral:worker" if empty
	// CaptureContent records each ephemeral run's prompt and response on its invoke_agent span
	// (tracing's capture_content).
	CaptureContent bool
	// SweepInterval controls how often expired ephemeral runtime artifacts are pruned.
	// 0 uses DefaultEphemeralSweepInterval; negative values disable periodic sweeping.
	SweepInterval time.Duration
	// SweepTTL controls how old an inactive ephemeral session artifact must be before pruning.
	// <= 0 uses DefaultEphemeralSweepTTL.
	SweepTTL time.Duration
}

// attrEphemeralTarget names the target key an ephemeral run (caption, summary) was issued for.
const attrEphemeralTarget = attribute.Key("aerial.ephemeral.target")

// InterchangeablePool manages a dynamically resizable set of interchangeable low-effort worker daemons.
type InterchangeablePool struct {
	underlying    *UnifiedProcessPool
	workers       []string
	activeSet     map[string]bool
	checkedOut    map[string]bool
	free          []string
	wakeCh        chan struct{}
	keyPrefix     string
	capture       bool // record prompt/response on invoke_agent spans
	sweepInterval time.Duration
	sweepTTL      time.Duration
	sweepOnce     sync.Once
	overflowSeq   atomic.Uint64
	overflowSem   chan struct{}
	mu            sync.Mutex
	closed        atomic.Bool
	closeOnce     sync.Once
	bgWg          sync.WaitGroup
	ctx           context.Context
	cancel        context.CancelFunc
}

var _ AgentPool = (*InterchangeablePool)(nil)

// NewInterchangeablePool constructs an InterchangeablePool wrapping an underlying UnifiedProcessPool.
func NewInterchangeablePool(underlying *UnifiedProcessPool, cfg InterchangeablePoolConfig) *InterchangeablePool {
	workerCount := max(cfg.WorkerCount, 0)
	maxOverflow := cfg.MaxOverflow
	if maxOverflow <= 0 {
		maxOverflow = 4
	}
	keyPrefix := strings.TrimSpace(cfg.KeyPrefix)
	if keyPrefix == "" {
		keyPrefix = "ephemeral:worker"
	}

	workers := make([]string, workerCount)
	activeSet := make(map[string]bool, workerCount)
	free := make([]string, workerCount)
	for i := range workerCount {
		key := fmt.Sprintf("%s-%d", keyPrefix, i)
		workers[i] = key
		activeSet[key] = true
		free[i] = key
	}
	if underlying != nil {
		underlying.UpdatePrewarmedTargets(workers)
	}

	wakeCh := make(chan struct{}, 1)
	if workerCount > 0 {
		wakeCh <- struct{}{}
	}

	sweepInterval := cfg.SweepInterval
	if sweepInterval == 0 {
		sweepInterval = DefaultEphemeralSweepInterval
	}
	sweepTTL := cfg.SweepTTL
	if sweepTTL <= 0 {
		sweepTTL = DefaultEphemeralSweepTTL
	}

	overflowSem := make(chan struct{}, maxOverflow)

	ctx, cancel := context.WithCancel(context.Background())
	return &InterchangeablePool{
		underlying: underlying, workers: workers, activeSet: activeSet, checkedOut: make(map[string]bool),
		free: free, wakeCh: wakeCh, keyPrefix: keyPrefix, capture: cfg.CaptureContent,
		sweepInterval: sweepInterval, sweepTTL: sweepTTL,
		overflowSem: overflowSem, ctx: ctx, cancel: cancel,
	}
}

func (p *InterchangeablePool) Initialize(ctx context.Context) error {
	if p == nil {
		return oops.In(errDomain).New("interchangeable pool is nil")
	}
	if p.closed.Load() {
		return oops.In(errDomain).New("interchangeable pool is closed")
	}
	if p.underlying == nil {
		return nil
	}
	p.startSweeper()
	return p.underlying.Initialize(ctx)
}

func (p *InterchangeablePool) signalWake() {
	if p.wakeCh == nil {
		return
	}
	select {
	case p.wakeCh <- struct{}{}:
	default:
	}
}

func (p *InterchangeablePool) signalIfFree() {
	p.mu.Lock()
	if len(p.free) > 0 && !p.closed.Load() {
		p.signalWake()
	}
	p.mu.Unlock()
}

func (p *InterchangeablePool) tryPopFree() (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.free) == 0 {
		return "", false
	}
	key := p.free[0]
	copy(p.free, p.free[1:])
	p.free[len(p.free)-1] = ""
	p.free = p.free[:len(p.free)-1]
	p.checkedOut[key] = true
	if len(p.free) > 0 {
		p.signalWake()
	}
	return key, true
}

func (p *InterchangeablePool) acquireWorkerSlot(ctx context.Context) (string, bool, error) {
	if p.closed.Load() || (p.ctx != nil && p.ctx.Err() != nil) {
		return "", false, oops.In(errDomain).New("interchangeable pool is closed")
	}
	if err := ctx.Err(); err != nil {
		return "", false, err
	}

	// 1. Try available prewarmed worker first.
	if key, ok := p.tryPopFree(); ok {
		return key, false, nil
	}

	// 2. Try non-blocking overflow allocation.
	select {
	case p.overflowSem <- struct{}{}:
		return fmt.Sprintf("%s-ondemand-%d", p.keyPrefix, p.overflowSeq.Add(1)), true, nil
	default:
	}

	// 3. Both prewarmed workers and overflow slots are exhausted.
	// Wait for an available worker, an overflow slot, context cancellation, or pool shutdown.
	var poolDone <-chan struct{}
	if p.ctx != nil {
		poolDone = p.ctx.Done()
	}
	for {
		if p.closed.Load() || (p.ctx != nil && p.ctx.Err() != nil) {
			return "", false, oops.In(errDomain).New("interchangeable pool is closed")
		}
		if err := ctx.Err(); err != nil {
			p.signalIfFree()
			return "", false, err
		}
		if key, ok := p.tryPopFree(); ok {
			return key, false, nil
		}
		select {
		case <-ctx.Done():
			p.signalIfFree()
			return "", false, ctx.Err()
		case <-poolDone:
			return "", false, oops.In(errDomain).New("interchangeable pool is closed")
		case <-p.wakeCh:
			// Re-check p.free (and re-signal remaining free workers inside tryPopFree).
		case p.overflowSem <- struct{}{}:
			p.signalIfFree()
			return fmt.Sprintf("%s-ondemand-%d", p.keyPrefix, p.overflowSeq.Add(1)), true, nil
		}
	}
}

func (p *InterchangeablePool) releaseWorkerKey(workerKey string, isOverflow bool) {
	if p == nil {
		return
	}
	if isOverflow {
		select {
		case <-p.overflowSem:
		default:
		}
		p.evictOverflow(workerKey)
		return
	}
	p.mu.Lock()
	if p.closed.Load() {
		delete(p.checkedOut, workerKey)
		p.mu.Unlock()
		return
	}
	if !p.activeSet[workerKey] {
		// Keep workerKey in p.checkedOut until evictSession completes so a
		// concurrent grow cannot re-issue it while EvictSession is running.
		p.bgWg.Add(1)
		p.mu.Unlock()
		go p.evictSession(workerKey)
		return
	}
	p.mu.Unlock()
	p.rotateAndRelease(p.ctx, workerKey)
}

// rotateAndRelease rotates the worker's daemon in the background, bounded by ctx (the pool's
// lifetime), then returns it to the free list.
func (p *InterchangeablePool) rotateAndRelease(ctx context.Context, workerKey string) {
	p.mu.Lock()
	if p.closed.Load() {
		delete(p.checkedOut, workerKey)
		p.mu.Unlock()
		return
	}
	p.bgWg.Add(1)
	p.mu.Unlock()

	go func() {
		defer p.bgWg.Done()
		rotCtx, cancel := context.WithTimeout(ctx, 35*time.Second)
		defer cancel()
		if p.underlying != nil {
			if _, err := p.underlying.RotateDaemon(rotCtx, workerKey, ""); err != nil && !errors.Is(err, context.Canceled) && !p.closed.Load() {
				log.Printf("[InterchangeablePool] Warning: worker rotation failed for %q: %v", workerKey, err)
			}
		}
		p.returnWorker(workerKey)
	}()
}

func (p *InterchangeablePool) evictSession(workerKey string) {
	defer func() {
		p.mu.Lock()
		delete(p.checkedOut, workerKey)
		if !p.closed.Load() && p.activeSet[workerKey] && !strings.Contains(workerKey, "-ondemand-") && !slices.Contains(p.free, workerKey) {
			p.free = append(p.free, workerKey)
			p.signalWake()
		}
		p.mu.Unlock()
		p.bgWg.Done()
	}()
	if p.underlying != nil {
		if err := p.underlying.EvictSession(workerKey); err != nil && !p.closed.Load() {
			log.Printf("[InterchangeablePool] Warning: worker eviction failed for %q: %v", workerKey, err)
		}
	}
}

func (p *InterchangeablePool) evictOverflow(workerKey string) {
	p.mu.Lock()
	if p.closed.Load() {
		p.mu.Unlock()
		return
	}
	p.bgWg.Add(1)
	p.mu.Unlock()

	go p.evictSession(workerKey)
}

// Draining reports whether BeginDrain has latched on the underlying pool.
func (p *InterchangeablePool) Draining() bool {
	if p == nil || p.underlying == nil {
		return false
	}
	return p.underlying.Draining()
}

// BeginDrain latches drain on the underlying unified pool so the new primary
// resumes the same sessions; in-flight worker turns finish via Release.
func (p *InterchangeablePool) BeginDrain() {
	if p == nil || p.underlying == nil {
		return
	}
	p.underlying.BeginDrain()
}

// ClearDrain clears drain on the underlying unified pool when this pod becomes primary again.
func (p *InterchangeablePool) ClearDrain() {
	if p == nil || p.underlying == nil {
		return
	}
	p.underlying.ClearDrain()
}

func (p *InterchangeablePool) Close() error {
	if p == nil {
		return nil
	}
	var err error
	p.closeOnce.Do(func() {
		p.mu.Lock()
		p.closed.Store(true)
		p.mu.Unlock()
		if p.cancel != nil {
			p.cancel()
		}
		if p.underlying != nil {
			err = p.underlying.Close()
		}
		p.bgWg.Wait()
	})
	return err
}

// ExecuteEphemeral runs prompt on a leased worker and returns the response. When ctx carries a
// span, the run is traced as an invoke_agent child span (wrapping lease acquisition, daemon
// startup and the chat/execute_tool spans) that records the configured model, provider and token
// usage (plus the prompt and response when the pool captures content); without one it records
// nothing, so untraced callers never open stray root traces.
func (p *InterchangeablePool) ExecuteEphemeral(ctx context.Context, targetKey, prompt string) (string, error) {
	if p == nil {
		return "", oops.In(errDomain).Errorf("interchangeable pool is nil")
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	spanCtx, span := startChildOf(ctx, OperationInvokeAgent, trace.WithAttributes(
		AttrGenAIOperationName.String(OperationInvokeAgent), attrEphemeralTarget.String(targetKey)))
	res, err := p.executeEphemeral(spanCtx, targetKey, prompt)
	var response string
	if err == nil && res != nil {
		response = res.Response
	}
	if p.capture {
		span.SetAttributes(ContentAttributes(prompt, response)...)
	}
	endEphemeralSpan(span, p.Model(), targetKey, res, err)
	return response, err
}

func (p *InterchangeablePool) executeEphemeral(ctx context.Context, targetKey, prompt string) (*TurnResult, error) {
	lease, err := p.AcquireLease(ctx, targetKey)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to acquire leased session")
	}
	res, err := lease.Execute(ctx, &TurnContext{
		TurnID: uuid.New().String(), SessionID: lease.SessionID(),
		Prompt: prompt, CreatedAt: time.Now(), Ctx: ctx, Sink: NewTracingTurnSink(ctx, nil),
	})
	return res, errors.Join(err, lease.Release())
}

// endEphemeralSpan records an ephemeral run's model, provider, usage and outcome, then ends span.
func endEphemeralSpan(span trace.Span, model, targetKey string, res *TurnResult, err error) {
	var usage AgyUsage
	if res != nil {
		usage = res.Usage
		metrics.RecordTokens(model, targetKey, usage.InputTokens, usage.OutputTokens, usage.ThinkingTokens, usage.CacheReadTokens, usage.TotalTokens)
	}
	attrs := UsageAttributes(usage)
	if model != "" {
		attrs = append(attrs, AttrGenAIRequestModel.String(model))
	}
	if provider := ProviderForModel(model); provider != "" {
		attrs = append(attrs, AttrGenAIProviderName.String(provider))
	}
	span.SetAttributes(attrs...)
	if err != nil {
		span.SetStatus(codes.Error, err.Error())
	}
	span.End()
}

func (p *InterchangeablePool) EphemeralLLMFunc(targetKey string) LLMFunc {
	return func(ctx context.Context, model, prompt string) (string, error) {
		if p == nil {
			return "", oops.In(errDomain).Errorf("interchangeable pool is nil")
		}
		return p.ExecuteEphemeral(ctx, targetKey, prompt)
	}
}

// Model returns the model the worker daemons run, or "" when the pool is uninitialized.
func (p *InterchangeablePool) Model() string {
	if p == nil || p.underlying == nil {
		return ""
	}
	return p.underlying.Model()
}

// Underlying returns the wrapped UnifiedProcessPool, or nil.
func (p *InterchangeablePool) Underlying() *UnifiedProcessPool {
	if p == nil {
		return nil
	}
	return p.underlying
}

func (p *InterchangeablePool) SetTranscriptRescuer(r func(context.Context, string, time.Time) string) {
	if p != nil && p.underlying != nil {
		p.underlying.SetTranscriptRescuer(r)
	}
}

func (p *InterchangeablePool) SetSessionManager(sm *session.Manager) {
	if p != nil && p.underlying != nil {
		p.underlying.SetSessionManager(sm)
	}
}

func (p *InterchangeablePool) SetSessionCallbacks(getRec func(ctx context.Context, targetKey string) (SessionRecord, error), onRot func(ctx context.Context, targetKey, oldSessionID, newSessionID string) error) {
	if p != nil && p.underlying != nil {
		p.underlying.SetSessionCallbacks(getRec, onRot)
	}
}

func (p *InterchangeablePool) UpdateModel(model string) {
	if p != nil && p.underlying != nil {
		p.underlying.UpdateModel(model)
	}
}

func (p *InterchangeablePool) UpdateEngine(engine, claudeBin string, extraBins ...string) {
	if p != nil && p.underlying != nil {
		p.underlying.UpdateEngine(engine, claudeBin, extraBins...)
	}
}

func (p *InterchangeablePool) growWorkersLocked(old, target int) {
	addedFree := false
	for i := old; i < target; i++ {
		key := fmt.Sprintf("%s-%d", p.keyPrefix, i)
		p.workers = append(p.workers, key)
		p.activeSet[key] = true
		if !p.checkedOut[key] {
			p.free = append(p.free, key)
			addedFree = true
		}
	}
	if addedFree {
		p.signalWake()
	}
}

func (p *InterchangeablePool) shrinkWorkersLocked(old, target int) []string {
	retired := make(map[string]bool, old-target)
	for i := target; i < old; i++ {
		key := p.workers[i]
		delete(p.activeSet, key)
		retired[key] = true
	}
	shrunk := make([]string, target)
	copy(shrunk, p.workers[:target])
	p.workers = shrunk

	var toEvict []string
	kept := p.free[:0]
	for _, key := range p.free {
		if retired[key] {
			p.checkedOut[key] = true
			toEvict = append(toEvict, key)
		} else {
			kept = append(kept, key)
		}
	}
	clear(p.free[len(kept):])
	p.free = kept
	return toEvict
}

// UpdateWorkerCount resizes the pool's prewarmed worker slots dynamically.
// On grow, new worker keys are added to workers, activeSet, and free (unless still checked out
// from before an earlier shrink), waiters are signaled, and the underlying pool's prewarmed
// targets are updated.
// On shrink, retired keys are removed from activeSet and workers; idle retired keys are removed
// from free and evicted in the background, while in-flight retired keys are evicted on release.
func (p *InterchangeablePool) UpdateWorkerCount(count int) {
	if p == nil || p.closed.Load() {
		return
	}
	target := max(count, 0)

	p.mu.Lock()
	if p.closed.Load() {
		p.mu.Unlock()
		return
	}
	old := len(p.workers)
	if target == old {
		p.mu.Unlock()
		return
	}

	var toEvict []string
	if target > old {
		p.growWorkersLocked(old, target)
	} else {
		toEvict = p.shrinkWorkersLocked(old, target)
	}

	nextWorkers := make([]string, len(p.workers))
	copy(nextWorkers, p.workers)
	if len(toEvict) > 0 {
		p.bgWg.Add(len(toEvict))
	}
	p.mu.Unlock()

	if p.underlying != nil {
		p.underlying.UpdatePrewarmedTargets(nextWorkers)
	}
	for _, key := range toEvict {
		go p.evictSession(key)
	}
}

func (p *InterchangeablePool) MarkDirty() {
	if p != nil && p.underlying != nil {
		p.underlying.MarkDirty()
	}
}

func (p *InterchangeablePool) returnWorker(workerKey string) {
	if p == nil || strings.Contains(workerKey, "-ondemand-") {
		return
	}
	p.mu.Lock()
	if p.closed.Load() {
		delete(p.checkedOut, workerKey)
		p.mu.Unlock()
		return
	}
	if !p.activeSet[workerKey] {
		// Keep workerKey in p.checkedOut until evictSession completes so a
		// concurrent grow cannot re-issue it while EvictSession is running.
		p.bgWg.Add(1)
		p.mu.Unlock()
		go p.evictSession(workerKey)
		return
	}
	delete(p.checkedOut, workerKey)
	if slices.Contains(p.free, workerKey) {
		p.mu.Unlock()
		return
	}
	p.free = append(p.free, workerKey)
	p.signalWake()
	p.mu.Unlock()
}

func (p *InterchangeablePool) AcquireLease(ctx context.Context, targetKey string) (SessionLease, error) {
	if p == nil {
		return nil, oops.In(errDomain).New("interchangeable pool is uninitialized")
	}
	workerKey, isOverflow, err := p.acquireWorkerSlot(ctx)
	if err != nil {
		return nil, err
	}
	if p.underlying == nil {
		if isOverflow {
			p.releaseWorkerKey(workerKey, true)
		} else {
			p.returnWorker(workerKey)
		}
		return nil, oops.In(errDomain).New("underlying pool is nil")
	}
	lease, err := p.underlying.AcquireLease(ctx, workerKey)
	if err != nil {
		if isOverflow {
			p.releaseWorkerKey(workerKey, true)
		} else {
			p.returnWorker(workerKey)
		}
		return nil, err
	}
	return &interchangeableSessionLease{
		inner: lease, pool: p, workerKey: workerKey, isOverflow: isOverflow,
	}, nil
}

type interchangeableSessionLease struct {
	inner      SessionLease
	pool       *InterchangeablePool
	workerKey  string
	isOverflow bool
	once       sync.Once
}

var (
	_ SessionLease    = (*interchangeableSessionLease)(nil)
	_ ActiveTurnOwner = (*interchangeableSessionLease)(nil)
)

// ActiveTurn forwards the worker daemon's identity; zero when the inner lease has none.
func (l *interchangeableSessionLease) ActiveTurn() ActiveTurn {
	if owner, ok := l.inner.(ActiveTurnOwner); ok {
		return owner.ActiveTurn()
	}
	return ActiveTurn{}
}

func (l *interchangeableSessionLease) SessionID() string {
	if l == nil || l.inner == nil {
		return ""
	}
	return l.inner.SessionID()
}

// IsOverflow reports whether the lease runs on an on-demand worker because every fixed worker was busy.
func (l *interchangeableSessionLease) IsOverflow() bool { return l != nil && l.isOverflow }

func (*interchangeableSessionLease) PreviousSessionID() string { return "" }
func (*interchangeableSessionLease) IsCold() bool              { return false }
func (*interchangeableSessionLease) IsEphemeral() bool         { return true }
func (l *interchangeableSessionLease) TurnCount() int {
	if l == nil || l.inner == nil {
		return 0
	}
	return l.inner.TurnCount()
}

func (l *interchangeableSessionLease) MarkDirty() {
	if l != nil && l.inner != nil {
		l.inner.MarkDirty()
	}
}

func (l *interchangeableSessionLease) Execute(ctx context.Context, turn *TurnContext) (*TurnResult, error) {
	if l == nil || l.inner == nil {
		return nil, oops.In(errDomain).New("interchangeable session lease is uninitialized")
	}
	if turn != nil && turn.ThreadSummary != "" {
		turnCopy := *turn
		turnCopy.ThreadSummary = ""
		return l.inner.Execute(ctx, &turnCopy)
	}
	return l.inner.Execute(ctx, turn)
}

func (l *interchangeableSessionLease) Release() error {
	if l == nil {
		return nil
	}
	var err error
	l.once.Do(func() {
		if l.inner != nil {
			if uLease, ok := l.inner.(*unifiedSessionLease); ok {
				uLease.mu.Lock()
				uLease.cancelRotation = true
				uLease.mu.Unlock()
			}
			err = l.inner.Release()
		}
		if l.pool != nil {
			l.pool.releaseWorkerKey(l.workerKey, l.isOverflow)
		}
	})
	return err
}
