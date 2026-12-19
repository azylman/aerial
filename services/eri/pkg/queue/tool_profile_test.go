package queue

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/runner"
)

func TestBuildEnqueuedDispatch_PropagatesToolProfile(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	rec := buildEnqueuedDispatch(eriwire.BrainDispatchRequest{
		Source:      "haro",
		TargetID:    "discord-123456",
		ToolProfile: "  readonly_social  ",
		Prompt:      "triage mention",
	}, "d-1", "sess-1", now)

	assert.Equal(t, "readonly_social", rec.ToolProfile)
	assert.Equal(t, "123456", rec.TargetID)
}

func TestFormatToolProfileAllowed(t *testing.T) {
	t.Parallel()
	got := formatToolProfileAllowed(config.ToolProfileConfig{
		AllowedTools:       []string{"  get_users_mentions ", "escalate_to_discord", "GET_USERS_MENTIONS"},
		AllowedNativeTools: []string{"", "read_file", "escalate_to_discord"},
	})
	assert.Equal(t, "escalate_to_discord,get_users_mentions,read_file", got)
}

func TestPrepareDispatchTurn_PropagatesToolProfile(t *testing.T) {
	t.Parallel()
	store := openStepDB(t, stepFixture{
		disps: []db.Dispatch{{
			ID:          "d1",
			Source:      "haro",
			TargetID:    "123456",
			ToolProfile: "readonly_social",
			Prompt:      "triage mention",
			Status:      db.StatusProcessing,
		}},
	}).store
	pool := newAttemptPool(t, store, &scriptedAttemptRunner{}, &noticeRecorder{}, false)

	prep, err := pool.PrepareDispatchTurn(context.Background(), "dispatch-d1", "turn-1", "d1")
	require.NoError(t, err)
	assert.Equal(t, TurnDecisionRun, prep.Decision)
	assert.Equal(t, "readonly_social", prep.ToolProfile)

	in := (dispatchRunner{sessionKey: "dispatch-d1", dispatchID: "d1"}).attemptInput("turn-1", []string{"d1"}, prep, 1)
	assert.Equal(t, "readonly_social", in.ToolProfile)
}

func TestRunDispatchAttempt_ToolProfileFailClosed(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		toolProfile string
		profiles    map[string]config.ToolProfileConfig
		wantSubstr  string
	}{
		{
			name:        "unknown tool_profile fails closed without calling default pool",
			toolProfile: "nonexistent",
			profiles: map[string]config.ToolProfileConfig{
				"readonly_social": {AllowedTools: []string{"get_users_mentions"}},
			},
			wantSubstr: `unknown tool_profile "nonexistent"`,
		},
		{
			name:        "known tool_profile without isolated runtime pool fails closed",
			toolProfile: "readonly_social",
			profiles: map[string]config.ToolProfileConfig{
				"readonly_social": {AllowedTools: []string{"get_users_mentions"}},
			},
			wantSubstr: `no isolated runtime pool available for tool_profile "readonly_social"`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := openStepDB(t, stepFixture{
				disps: []db.Dispatch{{
					ID:          "d1",
					Source:      "haro",
					TargetID:    "123456",
					ToolProfile: tc.toolProfile,
					Prompt:      "triage mention",
					Status:      db.StatusProcessing,
				}},
			}).store
			sr := &scriptedAttemptRunner{scripts: []attemptScript{replyScript("should never run")}}
			pool := newAttemptPool(t, store, sr, &noticeRecorder{}, false)

			cfgData := config.DefaultConfigData()
			cfgData.DataDir = t.TempDir()
			cfgData.ToolProfiles = tc.profiles
			pool.appCfg = config.NewFromData(cfgData)

			got, err := pool.RunDispatchAttempt(context.Background(), AttemptInput{
				SessionKey:  "dispatch-d1",
				TurnID:      "turn-d",
				IDs:         []string{"d1"},
				ToolProfile: tc.toolProfile,
				Prep:        TurnPrep{Decision: TurnDecisionRun, Prompt: "triage mention", ToolProfile: tc.toolProfile},
				Ordinal:     1,
			})
			require.NoError(t, err)
			assert.Equal(t, AttemptKindTerminal, got.Kind)
			assert.Contains(t, got.Reason, tc.wantSubstr)
			assert.Equal(t, 0, sr.callCount(), "must never invoke default discord pool")

			d, gErr := store.GetDispatch(context.Background(), "d1")
			require.NoError(t, gErr)
			assert.Equal(t, db.StatusFailed, d.Status)
			assert.Contains(t, d.ErrorMessage, tc.wantSubstr)
		})
	}
}

func TestResolveProfilePool_DerivedAndReload(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	cfgData := config.DefaultConfigData()
	cfgData.DataDir = dataDir
	cfgData.ToolProfiles = map[string]config.ToolProfileConfig{
		"readonly_social": {AllowedTools: []string{"get_users_mentions"}},
	}
	basePool := runner.NewUnifiedProcessPool(runner.PoolConfig{
		GeminiHomeDir: dataDir + "/runtimes/discord",
		DefaultModel:  "test-model",
	}, nil)
	pool := New(config.NewFromData(cfgData), WorkerPoolConfig{
		Pools: map[PoolKey]runner.AgentPool{
			{Ephemeral: false, Effort: config.EffortHigh}: basePool,
		},
	})
	t.Cleanup(pool.Stop)

	p1, k1, err := pool.resolveProfilePool("readonly_social", config.ToolProfileConfig{
		AllowedTools: []string{"get_users_mentions"},
	}, config.EffortLow)
	require.NoError(t, err)
	assert.Equal(t, PoolKey{Ephemeral: true, Effort: config.EffortLow}, k1)
	up1 := unwrapUnifiedPool(p1)
	require.NotNil(t, up1)
	c1 := up1.CloneConfig()
	assert.Equal(t, dataDir+"/runtimes/profile-readonly_social", c1.GeminiHomeDir)
	assert.Equal(t, "readonly_social", c1.ToolProfile)
	assert.Equal(t, "get_users_mentions", c1.ToolProfileAllowed)

	// Same allowlist reuses cached pool.
	p2, _, err := pool.resolveProfilePool("readonly_social", config.ToolProfileConfig{
		AllowedTools: []string{"get_users_mentions"},
	}, config.EffortLow)
	require.NoError(t, err)
	assert.Same(t, p1, p2)

	// Updated allowlist replaces cached pool and drains (never hard-closes) the stale pool.
	p3, _, err := pool.resolveProfilePool("readonly_social", config.ToolProfileConfig{
		AllowedTools: []string{"get_users_mentions", "escalate_to_discord"},
	}, config.EffortLow)
	require.NoError(t, err)
	assert.NotSame(t, p1, p3)
	assert.True(t, up1.Draining(), "replaced profile pool must enter drain mode so in-flight turns finish")
	assert.Contains(t, pool.drainingProfilePools, p1, "replaced profile pool must be retained for Stop() cleanup")
	up3 := unwrapUnifiedPool(p3)
	require.NotNil(t, up3)
	assert.False(t, up3.Draining())
	assert.Equal(t, "escalate_to_discord,get_users_mentions", up3.CloneConfig().ToolProfileAllowed)
}

func TestResolveProfilePool_InjectedOverride(t *testing.T) {
	t.Parallel()
	injected := &testRunnerAgentPool{}
	pool := New(config.NewFromData(config.DefaultConfigData()), WorkerPoolConfig{
		ProfilePools: map[string]runner.AgentPool{
			"readonly_social": injected,
		},
	})
	got, key, err := pool.resolveProfilePool("readonly_social", config.ToolProfileConfig{}, config.EffortLow)
	require.NoError(t, err)
	assert.Same(t, injected, got)
	assert.Equal(t, PoolKey{Ephemeral: true, Effort: config.EffortLow}, key)
}

func TestTurnTrace_RegisterActiveTurnRecordsDispatchTargetID(t *testing.T) {
	t.Parallel()
	reg := runner.NewActiveTurnRegistry()
	pool := New(nil, WorkerPoolConfig{AgentName: "eri", ActiveTurns: reg})
	te := &turnExecution{
		pool:               pool,
		turnID:             "turn-99",
		lease:              &testSteerTurnLease{daemonID: "p1/profile-readonly_social-1", convID: "conv-1"},
		dispatch:           &db.Dispatch{ID: "d-1", TargetID: "discord-987654321", ToolProfile: "readonly_social"},
		toolProfileName:    "readonly_social",
		toolProfileAllowed: "escalate_to_discord,get_users_mentions",
	}

	te.registerActiveTurn()
	turn, _, ok := reg.Turn("p1/profile-readonly_social-1")
	require.True(t, ok)
	assert.Equal(t, "987654321", turn.TargetID)
	assert.Equal(t, "turn-99", turn.TurnID)
	assert.Equal(t, "eri", turn.Agent)

	turnCtx := te.buildLeaseTurnContext(context.Background(), "m", "prompt", nil)
	assert.Equal(t, "readonly_social", turnCtx.ToolProfile)
	assert.Equal(t, "escalate_to_discord,get_users_mentions", turnCtx.ToolProfileAllowed)
	assert.Equal(t, "987654321", turnCtx.TargetID)

	te.clearActiveTurn()
	_, _, ok = reg.Turn("p1/profile-readonly_social-1")
	assert.False(t, ok)
}
