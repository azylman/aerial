package runner

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/session"
)

// Fingerprint returns the current configuration fingerprint under RLock.
func (p *DynamicVoicePool) Fingerprint() string {
	if p == nil {
		return ""
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.currentKey
}

// CurrentPool returns the active AgentPool under RLock for test assertions.
func (p *DynamicVoicePool) CurrentPool() AgentPool {
	if p == nil {
		return nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.currentPool
}

type mockVoiceSession struct {
	sessID, targetKey string
	sendFn            func(string, *TurnContext) error
}

func (s *mockVoiceSession) SessionID() string { return s.sessID }
func (s *mockVoiceSession) Send(p string, t *TurnContext) error {
	if s.sendFn != nil {
		return s.sendFn(p, t)
	}
	return nil
}

type mockVoicePool struct {
	mu                                       sync.Mutex
	model                                    string
	prewarmedTargets                         []string
	initCalled, closeCalled, markDirtyCalled int32
	initErr, closeErr, getErr                error
	onInit                                   func()
	closeGate                                chan struct{}
	sessions                                 map[string]*mockVoiceSession
	lease                                    SessionLease
}

func newMockVoicePool(m string) *mockVoicePool {
	return &mockVoicePool{model: m, sessions: make(map[string]*mockVoiceSession)}
}

func (m *mockVoicePool) GetOrCreateSession(ctx context.Context, targetKey, sessionID string) (AgentSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.getErr != nil {
		return nil, m.getErr
	}
	if sess, ok := m.sessions[targetKey]; ok {
		return sess, nil
	}
	if sessionID == "" {
		sessionID = targetKey
	}
	s := &mockVoiceSession{sessID: sessionID, targetKey: targetKey}
	m.sessions[targetKey] = s
	return s, nil
}

func (m *mockVoicePool) AcquireLease(ctx context.Context, targetKey string) (SessionLease, error) {
	m.mu.Lock()
	if m.lease != nil || m.getErr != nil {
		l, err := m.lease, m.getErr
		m.mu.Unlock()
		return l, err
	}
	m.mu.Unlock()
	sess, err := m.GetOrCreateSession(ctx, targetKey, "")
	if err != nil {
		return nil, err
	}
	return &fakeSessionLease{sessID: sess.SessionID()}, nil
}

func (m *mockVoicePool) Initialize(ctx context.Context) error {
	atomic.AddInt32(&m.initCalled, 1)
	if m.onInit != nil {
		m.onInit()
	}
	return m.initErr
}

func (m *mockVoicePool) Close() error {
	atomic.AddInt32(&m.closeCalled, 1)
	if m.closeGate != nil {
		<-m.closeGate
	}
	return m.closeErr
}

func (m *mockVoicePool) MarkDirty() { atomic.AddInt32(&m.markDirtyCalled, 1) }

func (m *mockVoicePool) Model() string {
	if m == nil {
		return ""
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.model
}

func (m *mockVoicePool) UpdatePrewarmedTargets(t []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.prewarmedTargets = append([]string(nil), t...)
}

type fakeSessionLease struct{ sessID string }

func (f *fakeSessionLease) SessionID() string       { return f.sessID }
func (*fakeSessionLease) PreviousSessionID() string { return "" }
func (*fakeSessionLease) IsCold() bool              { return false }
func (*fakeSessionLease) IsEphemeral() bool         { return false }
func (*fakeSessionLease) TurnCount() int            { return 1 }
func (*fakeSessionLease) MarkDirty()                {}
func (*fakeSessionLease) CancelRotation()           {}
func (*fakeSessionLease) Release() error            { return nil }
func (*fakeSessionLease) Execute(context.Context, *TurnContext) (*TurnResult, error) {
	return &TurnResult{Response: "fake lease ok"}, nil
}

type swappablePoolFactory struct {
	mu   sync.Mutex
	pool AgentPool
	fp   string
	err  error
}

func (f *swappablePoolFactory) set(p AgentPool, fp string, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pool, f.fp, f.err = p, fp, err
}

func (f *swappablePoolFactory) factory() (AgentPool, string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pool, f.fp, f.err
}

func assertDynamicVoicePoolModel(t *testing.T, p *DynamicVoicePool, want string) {
	t.Helper()
	assert.Equal(t, want, p.Model(), "Model()")
}

func TestDynamicVoicePool_DelegationAndSafety(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	var nilPool *DynamicVoicePool
	nilPool.UpdatePrewarmedTargets([]string{"t"})
	nilPool.MarkDirty()
	_, lErr := nilPool.AcquireLease(ctx, "k")
	assert.Error(t, nilPool.Initialize(ctx), "nilPool.Initialize")
	assert.Error(t, lErr, "nilPool.AcquireLease")
	assert.NoError(t, nilPool.Close(), "nilPool.Close")
	assert.Empty(t, nilPool.Fingerprint(), "nilPool.Fingerprint")
	assert.Nil(t, nilPool.CurrentPool(), "nilPool.CurrentPool")
	assertDynamicVoicePoolModel(t, nilPool, "")

	mock1 := newMockVoicePool("gemini-2.5-flash")
	dyn := NewDynamicVoicePool(func() (AgentPool, string, error) { return mock1, "fp-1", nil })
	dyn.UpdatePrewarmedTargets([]string{"kiosk-kitchen", "kiosk-living-room"})
	lease, err := dyn.AcquireLease(ctx, "kiosk-kitchen")

	mock1.mu.Lock()
	targets := append([]string(nil), mock1.prewarmedTargets...)
	mock1.mu.Unlock()

	require.Equal(t, "fp-1", dyn.Fingerprint())
	require.NoError(t, dyn.Initialize(ctx))
	require.Equal(t, int32(1), atomic.LoadInt32(&mock1.initCalled), "initCalled")
	require.Equal(t, []string{"kiosk-kitchen", "kiosk-living-room"}, targets, "prewarmed targets")
	require.NoError(t, err, "AcquireLease")
	require.Equal(t, "kiosk-kitchen", lease.SessionID())
	assertDynamicVoicePoolModel(t, dyn, "gemini-2.5-flash")

	dyn.Close()
	dyn.MarkDirty()
	_, clErr := dyn.AcquireLease(ctx, "k")
	assert.Equal(t, int32(1), atomic.LoadInt32(&mock1.closeCalled), "closeCalled")
	assert.NoError(t, dyn.Close(), "second Close")
	assert.Error(t, dyn.Initialize(ctx), "Initialize on closed pool")
	assert.Error(t, clErr, "AcquireLease on closed pool")
	assertDynamicVoicePoolModel(t, dyn, "")

	fakeL := &fakeSessionLease{sessID: "lease-123"}
	mockLeased := newMockVoicePool("m3")
	mockLeased.lease = fakeL
	dynLeased := NewDynamicVoicePoolWithInitial(mockLeased, "fp-3", nil)
	defer func() {
		_ = dynLeased.Close()
	}()

	lease2, leaseErr2 := dynLeased.AcquireLease(ctx, "k")
	assert.NoError(t, leaseErr2)
	assert.Same(t, fakeL, lease2)
}

func TestDynamicVoicePool_MarkDirtyAndReload(t *testing.T) {
	t.Parallel()
	mock1, mock2 := newMockVoicePool("model-v1"), newMockVoicePool("model-v2")
	sf := &swappablePoolFactory{pool: mock1, fp: "fp-v1"}
	dyn := NewDynamicVoicePool(sf.factory)
	defer dyn.Close()

	dyn.MarkDirty()
	sf.set(mock2, "fp-v2", nil)
	dyn.MarkDirty()
	dyn.retiringWg.Wait()

	mockGood, mockFailing := newMockVoicePool("model-good"), &mockVoicePool{initErr: errors.New("mock initialization failure")}
	sf.set(mockGood, "fp-good", nil)
	dyn.MarkDirty()
	sf.set(mockFailing, "fp-bad", nil)
	dyn.MarkDirty()
	sf.set(nil, "", errors.New("cannot create pool"))
	dyn.MarkDirty()

	require.Equal(t, int32(1), atomic.LoadInt32(&mock1.markDirtyCalled), "mock1 markDirtyCalled")
	require.Equal(t, int32(1), atomic.LoadInt32(&mock2.initCalled), "mock2 initCalled")
	require.Equal(t, int32(1), atomic.LoadInt32(&mock1.closeCalled), "mock1 closeCalled")
	require.Same(t, mockGood, dyn.CurrentPool(), "LKGP retained")
	require.Equal(t, "fp-good", dyn.Fingerprint())
	require.Equal(t, int32(1), atomic.LoadInt32(&mockFailing.closeCalled), "mockFailing closeCalled")

	dynErr := NewDynamicVoicePool(func() (AgentPool, string, error) { return nil, "", errors.New("factory init fail") })
	ctx := context.Background()
	_, geErr := dynErr.AcquireLease(ctx, "k")
	dynErr.UpdatePrewarmedTargets([]string{"k"})

	mockNoFac := newMockVoicePool("m")
	NewDynamicVoicePoolWithInitial(mockNoFac, "fp", nil).MarkDirty()
	dNil := NewDynamicVoicePoolWithInitial(mockNoFac, "fp-old", func() (AgentPool, string, error) { return nil, "fp-new", nil })
	dNil.MarkDirty()

	candErrClose := &mockVoicePool{initErr: errors.New("candidate init fail"), closeErr: errors.New("close error")}
	dErr := NewDynamicVoicePoolWithInitial(mockNoFac, "fp-old", func() (AgentPool, string, error) { return candErrClose, "fp-new", nil })
	dErr.MarkDirty()

	mockInitBlock := newMockVoicePool("m3")
	var dynCloseRace *DynamicVoicePool
	mockInitBlock.onInit = func() { _ = dynCloseRace.Close() }
	dynCloseRace = NewDynamicVoicePoolWithInitial(mockNoFac, "fp-old", func() (AgentPool, string, error) { return mockInitBlock, "fp-new", nil })
	dynCloseRace.MarkDirty()

	assert.Nil(t, dynErr.CurrentPool())
	assert.Error(t, geErr, "AcquireLease with failing factory")
	assert.Error(t, dynErr.Initialize(ctx), "Initialize with failing factory")
	assert.Equal(t, int32(1), atomic.LoadInt32(&mockNoFac.markDirtyCalled), "mockNoFac markDirtyCalled")
	assert.Equal(t, "fp-old", dNil.Fingerprint(), "nil candidate keeps old fingerprint")
	assert.Equal(t, "fp-old", dErr.Fingerprint(), "failing candidate keeps old fingerprint")
}

func TestDynamicVoicePool_ConcurrentAccessDuringReload(t *testing.T) {
	t.Parallel()
	mockA, mockB := newMockVoicePool("model-A"), newMockVoicePool("model-B")
	var toggle atomic.Int32
	dyn := NewDynamicVoicePool(func() (AgentPool, string, error) {
		if toggle.Load()%2 == 0 {
			return mockA, "fp-A", nil
		}
		return mockB, "fp-B", nil
	})
	defer dyn.Close()

	const numWorkers, numIterations = 25, 50
	var wg sync.WaitGroup
	ctx := context.Background()
	wg.Add(numWorkers + 1)
	for i := range numWorkers {
		go func(wID int) {
			defer wg.Done()
			for j := range numIterations {
				l, err := dyn.AcquireLease(ctx, fmt.Sprintf("t-%d", (wID+j)%5))
				if !assert.NoError(t, err, "worker %d AcquireLease", wID) || !assert.NotNil(t, l, "worker %d lease", wID) {
					return
				}
			}
		}(i)
	}
	go func() {
		defer wg.Done()
		for range 20 {
			toggle.Add(1)
			dyn.MarkDirty()
			runtime.Gosched()
		}
	}()
	wg.Wait()
}

func TestDynamicVoicePool_SerializedReloadsAndDrain(t *testing.T) {
	t.Parallel()
	var active, maxConc int32
	dyn := NewDynamicVoicePool(func() (AgentPool, string, error) {
		cur := atomic.AddInt32(&active, 1)
		defer atomic.AddInt32(&active, -1)
		for old := atomic.LoadInt32(&maxConc); cur > old && !atomic.CompareAndSwapInt32(&maxConc, old, cur); old = atomic.LoadInt32(&maxConc) {
			runtime.Gosched()
		}
		runtime.Gosched()
		return newMockVoicePool("pool"), fmt.Sprintf("fp-%d", time.Now().UnixNano()), nil
	})
	defer dyn.Close()

	var wg sync.WaitGroup
	wg.Add(10)
	for range 10 {
		go func() {
			defer wg.Done()
			dyn.MarkDirty()
		}()
	}
	wg.Wait()
	require.LessOrEqual(t, maxConc, int32(1), "expected serialized reloads")

	mock1, mock2 := newMockVoicePool("model-v1"), newMockVoicePool("model-v2")
	mock1.closeGate = make(chan struct{})
	sf := &swappablePoolFactory{pool: mock1, fp: "fp-v1"}
	dyn2 := NewDynamicVoicePool(sf.factory)
	sf.set(mock2, "fp-v2", nil)
	dyn2.MarkDirty()

	closeStarted, closeDone := make(chan struct{}), make(chan error, 1)
	go func() {
		close(closeStarted)
		closeDone <- dyn2.Close()
	}()
	<-closeStarted
	runtime.Gosched()
	close(mock1.closeGate)

	require.NoError(t, <-closeDone, "Close")
	require.Equal(t, int32(1), atomic.LoadInt32(&mock1.closeCalled), "mock1 closeCalled")
	require.Equal(t, int32(1), atomic.LoadInt32(&mock2.closeCalled), "mock2 closeCalled")
}

type mockConfigurableVoicePool struct {
	*mockVoicePool

	underlying       *UnifiedProcessPool
	rescuerSet       bool
	managerSet       bool
	callbacksSet     bool
	modelUpdated     string
	engineUpdated    string
	initHadRescuer   bool
	initHadManager   bool
	initHadCallbacks bool
}

func newMockConfigurableVoicePool(m string) *mockConfigurableVoicePool {
	return &mockConfigurableVoicePool{mockVoicePool: newMockVoicePool(m)}
}

func (m *mockConfigurableVoicePool) Underlying() *UnifiedProcessPool {
	if m == nil {
		return nil
	}
	return m.underlying
}

func (m *mockConfigurableVoicePool) SetTranscriptRescuer(r func(context.Context, string, time.Time) string) {
	if m != nil {
		m.rescuerSet = r != nil
	}
}

func (m *mockConfigurableVoicePool) SetSessionManager(sm *session.Manager) {
	if m != nil {
		m.managerSet = sm != nil
	}
}

func (m *mockConfigurableVoicePool) SetSessionCallbacks(getRec func(ctx context.Context, targetKey string) (SessionRecord, error), onRot func(ctx context.Context, targetKey, oldSessionID, newSessionID string) error) {
	if m != nil {
		m.callbacksSet = getRec != nil && onRot != nil
	}
}

func (m *mockConfigurableVoicePool) UpdateModel(model string) {
	if m != nil {
		m.modelUpdated = model
	}
}

func (m *mockConfigurableVoicePool) UpdateEngine(engine, claudeBin string, extraBins ...string) {
	if m != nil {
		m.engineUpdated = engine
	}
}

func (m *mockConfigurableVoicePool) Initialize(ctx context.Context) error {
	if m != nil {
		m.initHadRescuer = m.rescuerSet
		m.initHadManager = m.managerSet
		m.initHadCallbacks = m.callbacksSet
	}
	return m.mockVoicePool.Initialize(ctx)
}

func TestDynamicVoicePool_Underlying(t *testing.T) {
	t.Parallel()

	fakeUnified := &UnifiedProcessPool{}
	wrapper := newMockConfigurableVoicePool("wrapped")
	wrapper.underlying = fakeUnified

	testCases := []struct {
		name      string
		pool      *DynamicVoicePool
		wantFound bool
	}{
		{
			name:      "dynamic voice pool with nil current pool",
			pool:      NewDynamicVoicePoolWithInitial(nil, "k", nil),
			wantFound: false,
		},
		{
			name:      "dynamic voice pool wrapping unified process pool directly",
			pool:      NewDynamicVoicePoolWithInitial(fakeUnified, "k", nil),
			wantFound: true,
		},
		{
			name:      "dynamic voice pool wrapping pool with Underlying method",
			pool:      NewDynamicVoicePoolWithInitial(wrapper, "k", nil),
			wantFound: true,
		},
		{
			name:      "dynamic voice pool wrapping plain mock without Underlying",
			pool:      NewDynamicVoicePoolWithInitial(newMockVoicePool("plain"), "k", nil),
			wantFound: false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := tc.pool.Underlying()
			if tc.wantFound {
				require.NotNil(t, got, "Underlying")
			} else {
				require.Nil(t, got, "Underlying")
			}
		})
	}
}

func TestDynamicVoicePool_WiringAndPropagations(t *testing.T) {
	t.Parallel()

	initialPool := newMockConfigurableVoicePool("initial-model")
	candidatePool := newMockConfigurableVoicePool("candidate-model")

	sf := &swappablePoolFactory{pool: initialPool, fp: "fp-1"}
	dyn := NewDynamicVoicePool(sf.factory)
	defer dyn.Close()

	rescuer := func(context.Context, string, time.Time) string { return "rescued" }
	sessMgr := &session.Manager{}
	getRec := func(context.Context, string) (SessionRecord, error) { return SessionRecord{}, nil }
	onRot := func(context.Context, string, string, string) error { return nil }

	dyn.SetTranscriptRescuer(rescuer)
	dyn.SetSessionManager(sessMgr)
	dyn.SetSessionCallbacks(getRec, onRot)
	dyn.UpdateModel("gemini-3.8-flash-low")
	dyn.UpdateEngine("gemini_api", "/bin/claude")

	require.True(t, initialPool.rescuerSet, "initial pool rescuer set")
	require.True(t, initialPool.managerSet, "initial pool manager set")
	require.True(t, initialPool.callbacksSet, "initial pool callbacks set")
	require.Equal(t, "gemini-3.8-flash-low", initialPool.modelUpdated, "initial pool modelUpdated")
	require.Equal(t, "gemini_api", initialPool.engineUpdated, "initial pool engineUpdated")

	// Swap factory to return candidatePool with new fingerprint, then MarkDirty()
	sf.set(candidatePool, "fp-2", nil)
	dyn.MarkDirty()

	require.True(t, candidatePool.initHadRescuer, "candidate pool rescuer before Initialize")
	require.True(t, candidatePool.initHadManager, "candidate pool manager before Initialize")
	require.True(t, candidatePool.initHadCallbacks, "candidate pool callbacks before Initialize")
}
