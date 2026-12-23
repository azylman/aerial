package runner

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type interchangeableDrainCase struct {
	name          string
	nilUnderlying bool
	wantDraining  bool
}

func runInterchangeableDrainCase(t *testing.T, tc interchangeableDrainCase) {
	t.Helper()
	var underlying *UnifiedProcessPool
	if !tc.nilUnderlying {
		underlying = NewUnifiedProcessPool(PoolConfig{}, nil)
		defer underlying.Close()
	}
	pool := NewInterchangeablePool(underlying, InterchangeablePoolConfig{WorkerCount: 1})
	defer pool.Close()

	pool.BeginDrain()
	assert.Equal(t, tc.wantDraining, pool.Draining(), "Draining() after BeginDrain")
	pool.ClearDrain()
	assert.False(t, pool.Draining(), "Draining() after ClearDrain")
}

func TestInterchangeablePool_BeginDrain_Suite(t *testing.T) {
	tests := []interchangeableDrainCase{
		{name: "drain delegates to underlying", wantDraining: true},
		{name: "nil underlying is safe", nilUnderlying: true, wantDraining: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runInterchangeableDrainCase(t, tc)
		})
	}
}

type dynamicDrainCase struct {
	name              string
	changeKey         bool
	wantActiveDrained bool
	wantNewDrained    bool
}

func runDynamicDrainCase(t *testing.T, tc dynamicDrainCase) {
	t.Helper()
	fresh := func() *UnifiedProcessPool {
		return NewUnifiedProcessPool(PoolConfig{}, nil)
	}
	initial := fresh()
	factory := func() (AgentPool, string, error) {
		if tc.changeKey {
			return fresh(), "voice-next", nil
		}
		return fresh(), "voice-static", nil
	}
	pool := NewDynamicVoicePoolWithInitial(initial, "voice-static", factory)
	defer pool.Close()

	pool.BeginDrain()
	require.True(t, pool.Draining(), "expected wrapper to report draining after BeginDrain")
	assert.Equal(t, tc.wantActiveDrained, initial.Draining(), "active pool Draining()")

	pool.MarkDirty()
	if tc.wantNewDrained {
		active, err := pool.activePool()
		require.NoError(t, err, "activePool failed")
		d, ok := active.(interface{ Draining() bool })
		assert.True(t, ok && d.Draining(), "expected adopted candidate pool to be draining")
	}

	pool.ClearDrain()
	assert.False(t, pool.Draining(), "expected wrapper to exit drain mode after ClearDrain")
	active, err := pool.activePool()
	require.NoError(t, err, "activePool failed")
	d, ok := active.(interface{ Draining() bool })
	assert.True(t, ok && !d.Draining(), "expected active pool to exit drain mode after ClearDrain")
}

func TestDynamicVoicePool_ClearDrain_NilSafe(t *testing.T) {
	var nilPool *DynamicVoicePool
	nilPool.ClearDrain()
	assert.False(t, nilPool.Draining())
}

type drainRaceCandidatePool struct {
	draining   atomic.Bool
	onBeginFn  func()
	clearCalls atomic.Int32
}

func (*drainRaceCandidatePool) AcquireLease(context.Context, string) (SessionLease, error) {
	return nil, ErrPoolDraining
}
func (*drainRaceCandidatePool) Initialize(context.Context) error { return nil }
func (*drainRaceCandidatePool) Close() error                     { return nil }
func (c *drainRaceCandidatePool) Draining() bool                 { return c.draining.Load() }

func (c *drainRaceCandidatePool) BeginDrain() {
	c.draining.Store(true)
	if c.onBeginFn != nil {
		c.onBeginFn()
	}
}

func (c *drainRaceCandidatePool) ClearDrain() {
	c.clearCalls.Add(1)
	c.draining.Store(false)
}

func TestDynamicVoicePool_ClearDrainDuringMarkDirty(t *testing.T) {
	initial := NewUnifiedProcessPool(PoolConfig{}, nil)
	candidate := &drainRaceCandidatePool{}
	var pool *DynamicVoicePool
	candidate.onBeginFn = func() {
		// Simulate ClearDrain landing between propagateDrainToCandidate and swapCandidatePool.
		pool.ClearDrain()
	}
	pool = NewDynamicVoicePoolWithInitial(initial, "voice-v1", func() (AgentPool, string, error) {
		return candidate, "voice-v2", nil
	})
	defer pool.Close()

	pool.BeginDrain()
	require.True(t, pool.Draining())

	pool.MarkDirty()
	assert.False(t, pool.Draining(), "wrapper must remain cleared after racing ClearDrain")
	assert.False(t, candidate.Draining(), "adopted candidate must not stay draining after racing ClearDrain")
	assert.GreaterOrEqual(t, candidate.clearCalls.Load(), int32(1), "expected swapCandidatePool to reconcile ClearDrain on adopted candidate")
}

func TestDynamicVoicePool_BeginDrain_Suite(t *testing.T) {
	tests := []dynamicDrainCase{
		{name: "drain delegates to active pool", wantActiveDrained: true},
		{name: "drain propagates to reloaded candidate", changeKey: true, wantActiveDrained: true, wantNewDrained: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runDynamicDrainCase(t, tc)
		})
	}
}
