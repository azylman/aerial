package queue

import (
	"bytes"
	"context"
	"errors"
	"log"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/runner"
	"github.com/azylman/aerial/services/eri/pkg/session"
)

func TestLogInterruptWarning(t *testing.T) {
	// Not parallel: redirects process-global std log output to capture it.
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prev) })

	logInterruptWarning("test-op-nil", nil)
	assert.Empty(t, buf.String())

	buf.Reset()
	logInterruptWarning("test-op-err", errors.New("simulated interrupt warning"))
	out := buf.String()
	assert.Contains(t, out, "test-op-err")
	assert.Contains(t, out, "simulated interrupt warning")
}

type mockModelUpdatingPool struct {
	runner.AgentPool

	updatedModel string
	prewarmed    []string
}

func (m *mockModelUpdatingPool) UpdateModel(model string) {
	m.updatedModel = model
}

func (m *mockModelUpdatingPool) UpdatePrewarmedTargets(targets []string) {
	m.prewarmed = append([]string(nil), targets...)
}

func TestWorkerPool_PoolModelForEffortAndReconcile(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name              string
		effort            string
		cfgModel          string
		lowModel          string
		medModel          string
		voiceModel        string
		hasExplicitAppCfg bool
		voiceTargets      []string
		wantEffortModel   string
	}{
		{
			name:              "low effort model",
			effort:            config.EffortLow,
			cfgModel:          "base-model",
			lowModel:          "low-model",
			medModel:          "med-model",
			voiceModel:        "voice-model",
			hasExplicitAppCfg: true,
			voiceTargets:      []string{"kiosk-1"},
			wantEffortModel:   "low-model",
		},
		{
			name:              "medium effort model",
			effort:            config.EffortMedium,
			cfgModel:          "base-model",
			lowModel:          "low-model",
			medModel:          "med-model",
			voiceModel:        "voice-model",
			hasExplicitAppCfg: true,
			voiceTargets:      []string{"kiosk-2"},
			wantEffortModel:   "med-model",
		},
		{
			name:              "default effort model",
			effort:            "high",
			cfgModel:          "base-model",
			lowModel:          "low-model",
			medModel:          "med-model",
			voiceModel:        "voice-model",
			hasExplicitAppCfg: false,
			voiceTargets:      nil,
			wantEffortModel:   "base-model",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pool := &WorkerPool{
				cfg: WorkerPoolConfig{
					Model:             tc.cfgModel,
					LowEffortModel:    tc.lowModel,
					MediumEffortModel: tc.medModel,
				},
			}
			gotEffort := pool.poolModelForEffort(tc.effort)
			require.Equal(t, tc.wantEffortModel, gotEffort, "poolModelForEffort(%q) = %q, want %q", tc.effort, gotEffort, tc.wantEffortModel)

			mockPoolMap := make(map[PoolKey]runner.AgentPool)
			for _, k := range AllValidPoolKeys() {
				mockPoolMap[k] = &mockModelUpdatingPool{}
			}
			mockVoice := &mockModelUpdatingPool{}

			pool.reconcilePoolModelsAndVoiceTargets(mockPoolMap, mockVoice, tc.hasExplicitAppCfg, tc.voiceTargets)
			if tc.hasExplicitAppCfg && len(tc.voiceTargets) > 0 {
				require.Len(t, mockVoice.prewarmed, len(tc.voiceTargets))
			}
		})
	}
}

func TestWorkerPool_ResolveChannelPolicy(t *testing.T) {
	t.Parallel()
	customPolicy := config.ChannelPolicy{WakeMode: config.WakeModeAll}
	poolWithHook := &WorkerPool{
		cfg: WorkerPoolConfig{
			ResolveChannelPolicy: func(channelID, channelName string) config.ChannelPolicy {
				return customPolicy
			},
		},
	}
	require.Equal(t, config.WakeModeAll, poolWithHook.resolveChannelPolicy("ch-1", "chan").GetWakeMode())

	poolDefault := &WorkerPool{}
	require.NotEmpty(t, poolDefault.resolveChannelPolicy("ch-default", "default").Mode, "expected non-empty channel policy mode")
}

func TestWorkerPool_CloseTurnExecution(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		nilTurn        bool
		dispatch       bool
		noThread       bool
		daemonKey      string
		wantDaemonLive bool
	}{
		{name: "nil turn is a no-op", nilTurn: true, daemonKey: "discord-1234567890", wantDaemonLive: true},
		{name: "burst turn closes its thread daemon", daemonKey: "discord-1234567890"},
		{name: "dispatch turn closes the daemon under its session key", dispatch: true, daemonKey: "1234567890"},
		{name: "daemon under another key survives", daemonKey: "discord-9876543210", wantDaemonLive: true},
		{name: "turn without a thread closes no daemon", noThread: true, daemonKey: "discord-1234567890", wantDaemonLive: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			procPool := runner.NewUnifiedProcessPool(runner.PoolConfig{DefaultModel: "gemini-2.5-flash"}, newMockDaemonSpawner())
			t.Cleanup(func() { _ = procPool.Close() })
			_, err := procPool.GetOrCreate(context.Background(), tc.daemonKey, "")
			require.NoError(t, err, "spawn daemon")
			pool := &WorkerPool{pools: map[PoolKey]runner.AgentPool{{Ephemeral: false, Effort: config.EffortHigh}: procPool}}
			turnCtx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			var te *turnExecution
			if !tc.nilTurn {
				te = &turnExecution{threadID: "1234567890", turnCtx: turnCtx, turnCancel: cancel}
				if tc.dispatch {
					te.dispatch = &db.Dispatch{ID: "d-close"}
				}
				if tc.noThread {
					te.threadID = ""
				}
			}
			pool.closeTurnExecution(te, "operator stop")
			_, live := procPool.Get(tc.daemonKey)
			assert.Equal(t, tc.wantDaemonLive, live, "daemon %q live", tc.daemonKey)
			assert.Equal(t, !tc.nilTurn, turnCtx.Err() != nil, "turn context cancelled")
		})
	}
}

func TestResolveDefaultAppConfig(t *testing.T) {
	t.Parallel()
	given := config.NewFromData(&config.ConfigData{Model: "given-model"})
	tests := []struct {
		name            string
		appCfg          *config.Config
		cfg             WorkerPoolConfig
		wantExplicit    bool
		wantModel       string
		wantLowModel    string
		wantMediumModel string
		wantNATSURL     string
	}{
		{name: "explicit config wins", appCfg: given, cfg: WorkerPoolConfig{Model: "ignored"}, wantExplicit: true, wantModel: "given-model"},
		{name: "pool overrides fill defaults", cfg: WorkerPoolConfig{Model: "m-high", LowEffortModel: "m-low", MediumEffortModel: "m-med", NATSURL: "nats://bus:4222"}, wantModel: "m-high", wantLowModel: "m-low", wantMediumModel: "m-med", wantNATSURL: "nats://bus:4222"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, explicit := resolveDefaultAppConfig(tc.appCfg, tc.cfg)
			assert.Equal(t, tc.wantExplicit, explicit)
			cur := got.Current()
			assert.Equal(t, tc.wantModel, cur.Model)
			if tc.wantExplicit {
				return
			}
			assert.Equal(t, tc.wantLowModel, cur.LowEffortModel, "overrides = %q/%q/%q, want %q/%q/%q", cur.LowEffortModel, cur.MediumEffortModel, cur.NATSURL, tc.wantLowModel, tc.wantMediumModel, tc.wantNATSURL)
			assert.Equal(t, tc.wantMediumModel, cur.MediumEffortModel, "overrides = %q/%q/%q, want %q/%q/%q", cur.LowEffortModel, cur.MediumEffortModel, cur.NATSURL, tc.wantLowModel, tc.wantMediumModel, tc.wantNATSURL)
			assert.Equal(t, tc.wantNATSURL, cur.NATSURL, "overrides = %q/%q/%q, want %q/%q/%q", cur.LowEffortModel, cur.MediumEffortModel, cur.NATSURL, tc.wantLowModel, tc.wantMediumModel, tc.wantNATSURL)
		})
	}
}

func TestApplyWorkerPoolTimingDefaults(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		in          WorkerPoolConfig
		wantMax     int
		wantBackoff time.Duration
		wantFlush   time.Duration
	}{
		{name: "zero values get defaults", wantMax: 3, wantBackoff: 3 * time.Second, wantFlush: time.Second},
		{name: "explicit values kept", in: WorkerPoolConfig{MaxAttempts: 5, BackoffBase: time.Second, ChunkStepFlushInterval: time.Minute}, wantMax: 5, wantBackoff: time.Second, wantFlush: time.Minute},
		{name: "negative flush interval disables flushing", in: WorkerPoolConfig{ChunkStepFlushInterval: -time.Second}, wantMax: 3, wantBackoff: 3 * time.Second},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg := tc.in
			applyWorkerPoolTimingDefaults(&cfg)
			assert.Equal(t, tc.wantMax, cfg.MaxAttempts, "got max=%d backoff=%v flush=%v, want %d/%v/%v", cfg.MaxAttempts, cfg.BackoffBase, cfg.ChunkStepFlushInterval, tc.wantMax, tc.wantBackoff, tc.wantFlush)
			assert.Equal(t, tc.wantBackoff, cfg.BackoffBase, "got max=%d backoff=%v flush=%v, want %d/%v/%v", cfg.MaxAttempts, cfg.BackoffBase, cfg.ChunkStepFlushInterval, tc.wantMax, tc.wantBackoff, tc.wantFlush)
			assert.Equal(t, tc.wantFlush, cfg.ChunkStepFlushInterval, "got max=%d backoff=%v flush=%v, want %d/%v/%v", cfg.MaxAttempts, cfg.BackoffBase, cfg.ChunkStepFlushInterval, tc.wantMax, tc.wantBackoff, tc.wantFlush)
		})
	}
}

func TestWorkerPool_NilReceiverAccessors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name              string
		pool              *WorkerPool
		wantEventBusNil   bool
		wantStatefulPools int
		wantRuntimeModel  string
	}{
		{name: "nil pool", wantEventBusNil: true},
		{name: "override model wins", pool: &WorkerPool{overrideModel: "override-m", cfg: WorkerPoolConfig{Model: "cfg-m"}}, wantEventBusNil: true, wantRuntimeModel: "override-m"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc.pool.SetEventBus(nil)
			tc.pool.MarkDirty()
			assert.Equal(t, tc.wantEventBusNil, tc.pool.EventBus() == nil)
			assert.Len(t, tc.pool.StatefulProcessPools(), tc.wantStatefulPools)
			if tc.pool != nil {
				assert.Equal(t, tc.wantRuntimeModel, tc.pool.GetRuntimeConfig())
			}
		})
	}
}

type mockFullVoicePool struct {
	runner.AgentPool

	updatedModel  string
	prewarmed     []string
	updatedEngine string
	rescuerSet    bool
	managerSet    bool
	callbacksSet  bool
	getFn         func(context.Context, string) (runner.SessionRecord, error)
	saveFn        func(context.Context, string, string, string) error
}

func (m *mockFullVoicePool) UpdateModel(model string) {
	m.updatedModel = model
}

func (m *mockFullVoicePool) UpdatePrewarmedTargets(targets []string) {
	m.prewarmed = append([]string(nil), targets...)
}

func (m *mockFullVoicePool) UpdateEngine(engine, claudeBin string, extraBins ...string) {
	m.updatedEngine = engine
}

func (m *mockFullVoicePool) SetTranscriptRescuer(fn func(context.Context, string, time.Time) string) {
	m.rescuerSet = fn != nil
}

func (m *mockFullVoicePool) SetSessionManager(mgr *session.Manager) {
	m.managerSet = mgr != nil
}

func (m *mockFullVoicePool) SetSessionCallbacks(getFn func(context.Context, string) (runner.SessionRecord, error), saveFn func(context.Context, string, string, string) error) {
	m.callbacksSet = getFn != nil && saveFn != nil
	m.getFn = getFn
	m.saveFn = saveFn
}

func TestVoiceSessionKey(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		targetKey string
		want      string
	}{
		{name: "empty key", targetKey: "", want: ""},
		{name: "whitespace key", targetKey: "   ", want: ""},
		{name: "bare target key", targetKey: "kiosk-1", want: "voice-kiosk-1"},
		{name: "already prefixed key", targetKey: "voice-kiosk-1", want: "voice-kiosk-1"},
		{name: "trimmed target key", targetKey: "  device-watch  ", want: "voice-device-watch"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := voiceSessionKey(tc.targetKey)
			require.Equal(t, tc.want, got, "voiceSessionKey(%q) = %q, want %q", tc.targetKey, got, tc.want)
		})
	}
}

func TestWireVoicePoolSessionDependencies(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name             string
		inDiscordPools   bool
		withSessionMgr   bool
		withStore        bool
		wantRescuerSet   bool
		wantManagerSet   bool
		wantCallbacksSet bool
	}{
		{
			name:             "standalone voice pool receives rescuer, manager, and callbacks",
			withSessionMgr:   true,
			withStore:        true,
			wantRescuerSet:   true,
			wantManagerSet:   true,
			wantCallbacksSet: true,
		},
		{
			name:             "voice pool in discord pools receives manager and rescuer but skips voice callbacks",
			inDiscordPools:   true,
			withSessionMgr:   true,
			withStore:        true,
			wantRescuerSet:   true,
			wantManagerSet:   true,
			wantCallbacksSet: false,
		},
		{
			name:             "voice pool without store skips callbacks",
			withSessionMgr:   true,
			withStore:        false,
			wantRescuerSet:   true,
			wantManagerSet:   true,
			wantCallbacksSet: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			voiceMock := &mockFullVoicePool{}
			discordPools := make(map[PoolKey]runner.AgentPool)
			if tc.inDiscordPools {
				discordPools[PoolKey{Ephemeral: false, Effort: config.EffortHigh}] = voiceMock
			}

			var mgr *session.Manager
			if tc.withSessionMgr {
				mgr = &session.Manager{}
			}

			var testStore db.Store
			if tc.withStore {
				sqlStore, testDB := newTestStore(t)
				require.NotNil(t, testDB, "expected testDB not nil")
				testStore = sqlStore
			}

			wireVoicePoolSessionDependencies(voiceMock, discordPools, mgr, testStore)

			assert.Equal(t, tc.wantRescuerSet, voiceMock.rescuerSet)
			assert.Equal(t, tc.wantManagerSet, voiceMock.managerSet)
			assert.Equal(t, tc.wantCallbacksSet, voiceMock.callbacksSet)
			if tc.wantCallbacksSet {
				assertWiredVoiceSessionCallbacks(t, voiceMock, testStore)
			}
		})
	}
}

func assertWiredVoiceSessionCallbacks(t *testing.T, voiceMock *mockFullVoicePool, testStore db.Store) {
	t.Helper()
	require.NotNil(t, voiceMock.getFn, "expected non-nil callbacks on mock")
	require.NotNil(t, voiceMock.saveFn, "expected non-nil callbacks on mock")
	ctx := context.Background()
	require.NoError(t, testStore.SaveSessionID(ctx, "voice-kiosk-1", "sess-init"), "seed session")
	require.NoError(t, testStore.RotateSessionID(ctx, "voice-kiosk-1", "sess-active"), "seed rotate")
	_, err := testStore.IncrementSessionTurnCount(ctx, "voice-kiosk-1")
	require.NoError(t, err, "seed increment")
	rec, err := voiceMock.getFn(ctx, "kiosk-1")
	require.NoError(t, err, "getFn")
	require.Equal(t, "sess-active", rec.ActiveSessionID, "getFn returned unexpected record: %+v", rec)
	require.Equal(t, "sess-init", rec.PreviousSessionID, "getFn returned unexpected record: %+v", rec)
	require.Equal(t, 1, rec.TurnCount, "getFn returned unexpected record: %+v", rec)
	require.NoError(t, voiceMock.saveFn(ctx, "kiosk-1", "sess-active", "sess-rotated"), "saveFn")
	recAfter, err := voiceMock.getFn(ctx, "kiosk-1")
	require.NoError(t, err, "getFn after rot")
	require.Equal(t, "sess-rotated", recAfter.ActiveSessionID, "getFn after rot returned unexpected record: %+v", recAfter)
	require.Equal(t, "sess-active", recAfter.PreviousSessionID, "getFn after rot returned unexpected record: %+v", recAfter)
	require.Equal(t, 0, recAfter.TurnCount, "getFn after rot returned unexpected record: %+v", recAfter)
}

func TestReconcilePoolModelsAndVoiceTargets_Engine(t *testing.T) {
	t.Parallel()

	appCfg := config.NewFromData(&config.ConfigData{
		Model: "base-model",
		Voice: config.VoiceConfig{
			Engine: "codex",
		},
	})

	pool := &WorkerPool{
		appCfg:            appCfg,
		hasExplicitAppCfg: true,
	}

	voiceMock := &mockFullVoicePool{}
	poolByKey := make(map[PoolKey]runner.AgentPool)
	for _, k := range AllValidPoolKeys() {
		poolByKey[k] = &mockFullVoicePool{}
	}

	pool.reconcilePoolModelsAndVoiceTargets(poolByKey, voiceMock, true, []string{"kiosk-1"})

	require.Equal(t, "codex", voiceMock.updatedEngine)

	appCfgClaude := config.NewFromData(&config.ConfigData{
		Engine: "claude",
		Model:  "base-model",
	})
	poolClaude := &WorkerPool{
		appCfg:            appCfgClaude,
		hasExplicitAppCfg: true,
	}
	voiceMockClaude := &mockFullVoicePool{}
	poolClaude.reconcilePoolModelsAndVoiceTargets(poolByKey, voiceMockClaude, true, []string{"kiosk-1"})
	require.Equal(t, "claude", voiceMockClaude.updatedEngine)
	for _, k := range AllValidPoolKeys() {
		mockPool, ok := poolByKey[k].(*mockFullVoicePool)
		require.True(t, ok, "expected mockFullVoicePool for key %v", k)
		require.Equal(t, "claude", mockPool.updatedEngine, "pool %v should hot-switch engine to claude", k)
	}

	appCfgDirect := config.NewFromData(&config.ConfigData{
		Engine:         "agy",
		Model:          "base-model",
		LowEffortModel: "cli-low-model",
		Voice: config.VoiceConfig{
			Engine: config.EngineDirect,
		},
	})
	poolDirect := &WorkerPool{
		appCfg:            appCfgDirect,
		hasExplicitAppCfg: true,
	}
	voiceMockDirect := &mockFullVoicePool{}
	poolDirect.reconcilePoolModelsAndVoiceTargets(poolByKey, voiceMockDirect, true, []string{"kiosk-1"})
	assert.Equal(t, "gemini-3.5-flash-lite", poolDirect.VoiceModel())
	assert.Empty(t, voiceMockDirect.updatedEngine)
	assert.Empty(t, voiceMockDirect.updatedModel)
}

func assertPersistedVoiceTurn(t *testing.T, pool *WorkerPool, store db.Store, deviceKey, convID, key string) {
	t.Helper()
	gotSess, getErr := store.GetSessionID(context.Background(), key)
	require.NoError(t, getErr, "unexpected GetSessionID")
	turns, turnErr := store.GetSessionTurnCount(context.Background(), key)
	require.NoError(t, turnErr, "unexpected GetSessionTurnCount")
	require.Equal(t, convID, gotSess)
	require.Equal(t, 1, turns)
	pool.persistVoiceTurnSession(context.Background(), deviceKey, convID)
	turns2, turnErr2 := store.GetSessionTurnCount(context.Background(), key)
	require.NoError(t, turnErr2, "unexpected GetSessionTurnCount")
	require.Equal(t, 2, turns2)
}

func assertUnpersistedVoiceTurn(t *testing.T, store db.Store, key string) {
	t.Helper()
	gotSess, getErr := store.GetSessionID(context.Background(), key)
	require.NoError(t, getErr, "unexpected GetSessionID")
	require.Empty(t, gotSess)
	turns, turnErr := store.GetSessionTurnCount(context.Background(), key)
	require.NoError(t, turnErr, "unexpected GetSessionTurnCount")
	require.Equal(t, 0, turns)
}

func seedVoiceSessionTurns(t *testing.T, store db.Store, key, sessID string, turns int) {
	t.Helper()
	ctx := context.Background()
	require.NoError(t, store.SaveSessionID(ctx, key, sessID), "seed session")
	for range turns {
		_, err := store.IncrementSessionTurnCount(ctx, key)
		require.NoError(t, err, "seed turns")
	}
}

func assertVoiceSessionRotated(t *testing.T, store db.Store, key, wantConvID, wantPrevSession string) {
	t.Helper()
	ctx := context.Background()
	gotSess, err := store.GetSessionID(ctx, key)
	require.NoError(t, err, "GetSessionID")
	require.Equal(t, wantConvID, gotSess)
	gotPrev, err := store.GetPreviousSessionID(ctx, key)
	require.NoError(t, err, "GetPreviousSessionID")
	require.Equal(t, wantPrevSession, gotPrev)
	gotTurns, err := store.GetSessionTurnCount(ctx, key)
	require.NoError(t, err, "GetSessionTurnCount")
	require.Equal(t, 1, gotTurns)
}

func assertVoiceSessionUnchanged(t *testing.T, store db.Store, key, wantSessID string, wantTurns int) {
	t.Helper()
	ctx := context.Background()
	gotSess, err := store.GetSessionID(ctx, key)
	require.NoError(t, err, "GetSessionID")
	require.Equal(t, wantSessID, gotSess)
	gotTurns, err := store.GetSessionTurnCount(ctx, key)
	require.NoError(t, err, "GetSessionTurnCount")
	require.Equal(t, wantTurns, gotTurns)
}

func TestWorkerPool_PersistVoiceTurnSession(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		deviceKey     string
		convID        string
		seedSession   string
		seedTurns     int
		wantPersisted bool
		wantRotated   bool
	}{
		{
			name:          "empty conv id is no-op",
			deviceKey:     "kiosk-living",
			convID:        "",
			wantPersisted: false,
		},
		{
			name:          "empty conv id with seeded session is complete no-op",
			deviceKey:     "kiosk-living-seeded",
			convID:        "",
			seedSession:   "sess-existing",
			seedTurns:     4,
			wantPersisted: false,
		},
		{
			name:          "saves session and increments turn count for bare device key",
			deviceKey:     "kiosk-kitchen",
			convID:        "conv-kitchen-1",
			wantPersisted: true,
		},
		{
			name:          "saves session and increments turn count for already-prefixed device key",
			deviceKey:     "voice-kiosk-bedroom",
			convID:        "conv-bedroom-1",
			wantPersisted: true,
		},
		{
			name:          "replacing conversation resets turn count and preserves previous session",
			deviceKey:     "kiosk-rotated",
			convID:        "conv-new",
			seedSession:   "conv-old",
			seedTurns:     8,
			wantPersisted: true,
			wantRotated:   true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			sqlStore, testDB := newTestStore(t)
			require.NotNil(t, testDB, "expected testDB not nil")
			pool := &WorkerPool{
				cfg: WorkerPoolConfig{
					Store: sqlStore,
				},
			}
			key := voiceSessionKey(tc.deviceKey)
			if tc.seedSession != "" {
				seedVoiceSessionTurns(t, sqlStore, key, tc.seedSession, tc.seedTurns)
			}

			pool.persistVoiceTurnSession(context.Background(), tc.deviceKey, tc.convID)

			switch {
			case tc.wantRotated:
				assertVoiceSessionRotated(t, sqlStore, key, tc.convID, tc.seedSession)
			case tc.wantPersisted:
				assertPersistedVoiceTurn(t, pool, sqlStore, tc.deviceKey, tc.convID, key)
			case tc.seedSession != "":
				assertVoiceSessionUnchanged(t, sqlStore, key, tc.seedSession, tc.seedTurns)
			default:
				assertUnpersistedVoiceTurn(t, sqlStore, key)
			}
		})
	}
}
