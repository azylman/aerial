package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/runner"
	"github.com/azylman/aerial/services/eri/pkg/session"
)

func TestDispatchPromptAssembly(t *testing.T) {
	t.Parallel()

	input := DispatchPromptInput{
		Dispatch: db.Dispatch{
			Prompt: "<SYSTEM_DIRECTIVE>\nalready wrapped\n</SYSTEM_DIRECTIVE>",
		},
	}
	res := AssembleDispatchPrompt(input)
	want := "- progress_cards: disabled\n\n" + input.Dispatch.Prompt
	require.Equal(t, want, res, "AssembleDispatchPrompt()")
	require.Equal(t, 1, strings.Count(res, "<SYSTEM_DIRECTIVE>"), "expected exactly one SYSTEM_DIRECTIVE block in %q", res)
	require.Equal(t, 1, strings.Count(res, "</SYSTEM_DIRECTIVE>"), "expected exactly one SYSTEM_DIRECTIVE block in %q", res)
}

func TestFormatDispatchHistory(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		sessionID  string
		dispatches []db.Dispatch
	}{
		{name: "nil dispatches", sessionID: "s", dispatches: nil},
		{name: "empty dispatches", sessionID: "s", dispatches: []db.Dispatch{}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := FormatDispatchHistory(tc.sessionID, tc.dispatches)
			require.Equal(t, "", got, "expected empty string")
		})
	}
}

func TestBuildDispatchPrompt(t *testing.T) {
	t.Parallel()
	const directive = "- progress_cards: disabled\n\n<SYSTEM_DIRECTIVE>\nrun background task\n\nOnly formulate and output your final response once all immediate work is complete. This is a headless dispatch turn; your response will not be delivered to Discord.\n</SYSTEM_DIRECTIVE>"
	runAt := time.Date(2026, 11, 13, 9, 30, 0, 0, time.UTC)

	tests := []struct {
		name          string
		nilTE         bool
		isCold        bool
		sessionID     string
		prevSessionID string
		recent        []string // summaries of completed dispatches already in the session, one minute apart
		closeDB       bool
		wantPrompt    string
		wantSpans     []wantPromptSpan
		wantAbsent    []string
	}{
		{name: "nil turnExecution", nilTE: true, wantAbsent: []string{spanPromptRecentDispatches, spanPromptPrevSessionID}},
		{
			name:       "warm dispatch prompt populated",
			sessionID:  "sess-warm",
			recent:     []string{"ignored on warm turns"},
			wantPrompt: directive,
			wantSpans:  []wantPromptSpan{{name: spanPrompt, attrs: []attribute.KeyValue{attrPromptColdStart.Bool(false), attrPromptChars.Int(len(directive))}}},
			wantAbsent: []string{spanPromptRecentDispatches, spanPromptPrevSessionID},
		},
		{
			name:      "cold dispatch loads recent session history",
			isCold:    true,
			sessionID: "sess-cold",
			recent:    []string{"first run", "second run"},
			wantPrompt: "<DISPATCH_HISTORY>\nRecent runs for session sess-cold:\n" +
				"- [2026-11-13T09:30:00Z] status=COMPLETED: first run\n" +
				"- [2026-11-13T09:31:00Z] status=COMPLETED: second run\n" +
				"</DISPATCH_HISTORY>\n\n" + directive,
			wantSpans: []wantPromptSpan{
				{name: spanPrompt, attrs: []attribute.KeyValue{attrPromptColdStart.Bool(true)}},
				{name: spanPromptPrevSessionID, parent: spanPrompt},
				{name: spanPromptRecentDispatches, parent: spanPrompt, attrs: []attribute.KeyValue{attrPromptDispatchCount.Int(2)}},
			},
		},
		{
			name:          "cold dispatch survives recent history failure",
			isCold:        true,
			sessionID:     "sess-fail",
			prevSessionID: "prev-sess-1",
			recent:        []string{"never read"},
			closeDB:       true,
			wantPrompt: "<PREVIOUS_SESSION>\nNote: This thread was recently rotated to preserve token budget and optimize context window performance.\n" +
				"Previous conversation ID: prev-sess-1\n" +
				"Prior conversation context, active decisions, and recent channel history are summarized in thread summary and channel message history. " +
				"Semantic facts and user preferences are preserved in long-term memory. " +
				"If continuity details are missing, you may inspect the prior session (prev-sess-1) via transcript-search or thread history.\n" +
				"</PREVIOUS_SESSION>\n\n" + directive,
			wantSpans: []wantPromptSpan{
				{name: spanPromptRecentDispatches, parent: spanPrompt, errored: true},
			},
			wantAbsent: []string{spanPromptPrevSessionID},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var store db.Store
			if len(tc.recent) > 0 {
				sqlStore, sqlDB := newTestStore(t)
				recent := make([]db.Dispatch, 0, len(tc.recent))
				for i, summary := range tc.recent {
					recent = append(recent, db.Dispatch{ID: fmt.Sprintf("%s-%d", tc.sessionID, i), SessionID: tc.sessionID, Status: db.StatusCompleted, Summary: summary, CreatedAt: runAt.Add(time.Duration(i) * time.Minute)})
				}
				seedDispatchRows(t, sqlStore, recent)
				if tc.closeDB {
					_ = sqlDB.Close()
				}
				store = sqlStore
			}
			rec, tp, ctx, root := newPromptBuildRecorder()
			var te *turnExecution
			if !tc.nilTE {
				te = &turnExecution{
					pool:              &WorkerPool{ctx: context.Background(), cfg: WorkerPoolConfig{Store: store, TracerProvider: tp}},
					dispatch:          &db.Dispatch{ID: "d-current", SessionID: tc.sessionID, Prompt: "run background task"},
					isCold:            tc.isCold,
					previousSessionID: tc.prevSessionID,
				}
			}
			got := te.buildDispatchPrompt(ctx)
			root.End()
			assert.Equal(t, tc.wantPrompt, got, "buildDispatchPrompt() =\n")
			assertPromptSpans(t, rec.Ended(), tc.wantSpans, tc.wantAbsent)
		})
	}
}

func TestResolveExecutionPool_NilReceiverAndMissingPool(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		te      *turnExecution
		wantNil bool
	}{
		{name: "nil turnExecution", te: nil, wantNil: true},
		{name: "te without pool", te: &turnExecution{dispatch: &db.Dispatch{SessionID: "s1"}}, wantNil: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p, k, err := tc.te.resolveExecutionPool()
			require.NoError(t, err, "resolveExecutionPool key=%+v", k)
			require.Equal(t, tc.wantNil, p == nil, "unexpected pool: pool=%v, key=%+v", p, k)
		})
	}
}

func TestMakeSessionCallbacks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		closeStore bool
		wantErr    bool
	}{
		{name: "active store", closeStore: false, wantErr: false},
		{name: "closed store", closeStore: true, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store, sqlDB := newTestStore(t)
			ctx := context.Background()
			if tc.closeStore {
				_ = sqlDB.Close()
			}
			getRec, setRec := makeSessionCallbacks(store)
			_, err := getRec(ctx, "session-test-key")
			if tc.wantErr {
				require.Error(t, err, "getRec")
			} else {
				require.NoError(t, err, "getRec")
			}
			if !tc.closeStore {
				require.NoError(t, setRec(ctx, "session-test-key", "prev-conv", "new-conv"), "setRec unexpected")
				rec, err := getRec(ctx, "session-test-key")
				require.NoError(t, err, "getRec after rotation")
				require.Equal(t, "new-conv", rec.ActiveSessionID, "getRec after rotation = %+v", rec)
				require.Equal(t, 0, rec.TurnCount, "getRec after rotation = %+v", rec)
			}
		})
	}
}

type mockSessionIDPool struct {
	runner.AgentPool

	sessionIDs map[string]string
}

func (m *mockSessionIDPool) SessionIDFor(key string) (string, bool) {
	id, ok := m.sessionIDs[key]
	return id, ok
}

func TestStreamingDaemonHelpers(t *testing.T) {
	t.Parallel()

	poolDirect := &mockSessionIDPool{sessionIDs: map[string]string{"thread-1": "sess-1"}}
	poolNorm := &mockSessionIDPool{sessionIDs: map[string]string{"discord-12345": "sess-norm"}}
	poolTrimmed := &mockSessionIDPool{sessionIDs: map[string]string{"12345": "sess-trimmed"}}
	poolNoLookup := &mockModelUpdatingPool{}

	tests := []struct {
		name       string
		pool       runner.AgentPool
		threadID   string
		wantDaemon bool
		wantSessID string
	}{
		{name: "nil pool", pool: nil, threadID: "thread-1", wantDaemon: false, wantSessID: ""},
		{name: "pool missing key", pool: poolDirect, threadID: "non-existent", wantDaemon: false, wantSessID: ""},
		{name: "pool direct match", pool: poolDirect, threadID: "thread-1", wantDaemon: true, wantSessID: "sess-1"},
		{name: "pool normalized discord snowflake fallback", pool: poolNorm, threadID: "12345", wantDaemon: true, wantSessID: "sess-norm"},
		{name: "pool trimmed discord prefix fallback", pool: poolTrimmed, threadID: "discord-12345", wantDaemon: true, wantSessID: "sess-trimmed"},
		{name: "empty thread id", pool: poolDirect, threadID: "", wantDaemon: false, wantSessID: ""},
		{name: "pool without session lookup", pool: poolNoLookup, threadID: "thread-1", wantDaemon: false, wantSessID: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			id, ok := liveDaemonSessionID(tc.pool, tc.threadID)
			assert.Equal(t, tc.wantDaemon, ok, "liveDaemonSessionID() ok")
			assert.Equal(t, tc.wantSessID, id, "liveDaemonSessionID() id")
			assert.Equal(t, tc.wantSessID, daemonSessionID(tc.pool, tc.threadID), "daemonSessionID()")
		})
	}
}

func TestWorkerPool_ProcessPoolAccessors(t *testing.T) {
	t.Parallel()

	mockUp := &runner.UnifiedProcessPool{}
	tests := []struct {
		name       string
		pool       *WorkerPool
		wantLowNil bool
		wantMedNil bool
	}{
		{
			name:       "nil pools in WorkerPool",
			pool:       &WorkerPool{},
			wantLowNil: true,
			wantMedNil: true,
		},
		{
			name: "custom configured pools",
			pool: &WorkerPool{
				pools: map[PoolKey]runner.AgentPool{
					{Ephemeral: false, Effort: "low"}:    mockUp,
					{Ephemeral: false, Effort: "medium"}: mockUp,
				},
			},
			wantLowNil: false,
			wantMedNil: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			low := tc.pool.LowEffortProcessPool()
			assert.Equal(t, tc.wantLowNil, low == nil, "LowEffortProcessPool() nil")
			med := tc.pool.MediumEffortProcessPool()
			assert.Equal(t, tc.wantMedNil, med == nil, "MediumEffortProcessPool() nil")
		})
	}
}

func TestExtractVerifiedDiskSessionID(t *testing.T) {
	t.Parallel()

	tempDir := t.TempDir()
	sessMgr := session.New(tempDir, "")
	validSessID := "11111111-1111-1111-1111-111111111111"
	missingSessID := "22222222-2222-2222-2222-222222222222"
	sessDir, err := ensureTestSessionDir(sessMgr, validSessID)
	require.NoError(t, err, "ensureTestSessionDir")
	require.NoError(t, os.WriteFile(filepath.Join(sessDir, ".system_generated", "logs", "transcript.jsonl"), []byte("{\"step_index\":0}\n"), 0o644), "WriteFile")

	pool := &WorkerPool{sessionMgr: sessMgr}

	tests := []struct {
		name   string
		pool   *WorkerPool
		stdout string
		stderr string
		want   string
	}{
		{name: "empty strings", pool: pool, stdout: "", stderr: "", want: ""},
		{name: "session exists on disk", pool: pool, stdout: `{"conversation_id":"` + validSessID + `"}`, want: validSessID},
		{name: "session does not exist on disk", pool: pool, stdout: `{"conversation_id":"` + missingSessID + `"}`, want: ""},
		{name: "nil pool returns empty", pool: nil, stdout: `{"conversation_id":"` + validSessID + `"}`, want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			te := &turnExecution{pool: tc.pool}
			require.Equal(t, tc.want, te.extractVerifiedDiskSessionID(tc.stdout, tc.stderr), "extractVerifiedDiskSessionID()")
		})
	}
}

func TestFinalizeVoiceTurnOutcome(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		cancelCtx  bool
		outcome    runner.TurnOutcome
		wantResp   string
		wantErrIs  error
		checkVoice bool
	}{
		{
			name:       "success outcome",
			cancelCtx:  false,
			outcome:    runner.TurnOutcome{IsSuccess: true, Response: "Hello world. How are you?"},
			wantResp:   "Hello world. How are you?",
			wantErrIs:  nil,
			checkVoice: true,
		},
		{
			name:       "cancelled context",
			cancelCtx:  true,
			outcome:    runner.TurnOutcome{IsSuccess: false},
			wantResp:   "",
			wantErrIs:  context.Canceled,
			checkVoice: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.cancelCtx {
				cancel()
			}

			sink := runner.NewBufferingTurnSink(runner.BufferingTurnSinkConfig{})
			det := NewSentenceDetector()
			var heardSentences []string
			sentenceCb := func(s string) { heardSentences = append(heardSentences, s) }

			resp, _, err := finalizeVoiceTurnOutcome(ctx, tc.outcome, nil, "v-sess", "gemini", time.Now(), sink, det, sentenceCb)
			if tc.wantErrIs != nil {
				require.ErrorIs(t, err, tc.wantErrIs)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantResp, resp, "got response")
			if tc.checkVoice {
				require.NotEmpty(t, heardSentences, "expected sentences to be detected")
			}
		})
	}
}

func TestProbeCandidateSessionID(t *testing.T) {
	t.Parallel()

	poolNorm := &mockSessionIDPool{sessionIDs: map[string]string{"discord-12345": "sess-norm-daemon"}}

	tests := []struct {
		name             string
		threadID         string
		activePool       runner.AgentPool
		currentSessionID string
		candidate        string
		want             string
	}{
		{name: "direct candidate preferred", currentSessionID: "sess-probe-1", candidate: "direct-candidate", want: "direct-candidate"},
		{name: "fallback to current session", currentSessionID: "sess-probe-1", candidate: "", want: "sess-probe-1"},
		{name: "empty fallback", currentSessionID: "", candidate: "", want: ""},
		{name: "fallback to active pool via leaseKey", threadID: "12345", activePool: poolNorm, candidate: "", want: "sess-norm-daemon"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			te := &turnExecution{threadID: tc.threadID, activePool: tc.activePool, currentSessionID: tc.currentSessionID}
			require.Equal(t, tc.want, te.probeCandidateSessionID(tc.candidate, "", ""), "probeCandidateSessionID()")
		})
	}
}

func TestTurnExecution_ResolveAttemptConfig(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		burst          []db.Message
		dispatch       *db.Dispatch
		override       string
		isEphem        bool
		lowModel       string
		medModel       string
		wantModel      string
		turnTimeout    int
		wantRunTimeout time.Duration
	}{
		{
			name:           "dispatch with explicit model overrides effort tier",
			dispatch:       &db.Dispatch{Model: "custom-gemini-pro", Effort: "low"},
			lowModel:       "gemini-flash-low",
			medModel:       "gemini-flash-medium",
			wantModel:      "custom-gemini-pro",
			wantRunTimeout: 121 * time.Minute,
		},
		{
			name:           "dispatch with low effort selects low effort model",
			dispatch:       &db.Dispatch{Effort: "low"},
			lowModel:       "gemini-flash-low",
			medModel:       "gemini-flash-medium",
			wantModel:      "gemini-flash-low",
			wantRunTimeout: 121 * time.Minute,
		},
		{
			name:           "dispatch with medium effort selects medium effort model",
			dispatch:       &db.Dispatch{Effort: "medium"},
			lowModel:       "gemini-flash-low",
			medModel:       "gemini-flash-medium",
			wantModel:      "gemini-flash-medium",
			wantRunTimeout: 121 * time.Minute,
		},
		{
			name:           "dispatch ephemeral defaults to medium effort model",
			dispatch:       &db.Dispatch{},
			isEphem:        true,
			lowModel:       "gemini-flash-low",
			medModel:       "gemini-flash-medium",
			wantModel:      "gemini-flash-medium",
			wantRunTimeout: 121 * time.Minute,
		},
		{
			name:           "burst message with model override",
			burst:          []db.Message{{Content: "hello", Model: "burst-model"}},
			wantModel:      "burst-model",
			wantRunTimeout: 121 * time.Minute,
		},
		{
			name:           "configured turn timeout 90 gives a 91 minute run context",
			burst:          []db.Message{{Content: "hello", Model: "burst-model"}},
			turnTimeout:    90,
			wantModel:      "burst-model",
			wantRunTimeout: 91 * time.Minute,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			appCfg := config.NewFromData(&config.ConfigData{
				LowEffortModel:     tc.lowModel,
				MediumEffortModel:  tc.medModel,
				TurnTimeoutMinutes: tc.turnTimeout,
			})
			te := &turnExecution{
				burst:       tc.burst,
				dispatch:    tc.dispatch,
				isEphemeral: tc.isEphem,
				pool:        New(appCfg, WorkerPoolConfig{}),
			}
			defer te.pool.Stop()

			cfg := te.resolveAttemptConfig(t.Context(), 0)
			require.Equal(t, tc.wantModel, cfg.model, "cfg.model")
			require.Equal(t, tc.wantRunTimeout, attemptRunTimeout(cfg.timeoutMinutes), "attemptRunTimeout(cfg.timeoutMinutes)")
		})
	}
}

func TestTurnExecution_HandleQuotaPause_Dispatch(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		dispatch   *db.Dispatch
		burst      []db.Message
		errDetail  string
		wantStatus string
	}{
		{
			name: "dispatch quota pause does not panic on nil burst",
			dispatch: &db.Dispatch{
				ID:     "disp-quota",
				Prompt: "test prompt",
			},
			errDetail:  "RESOURCE_EXHAUSTED (code 429): quota reset in 30s",
			wantStatus: "failed",
		},
		{
			name: "dispatch retry prompt does not reschedule",
			dispatch: &db.Dispatch{
				ID:     "disp-quota-retry",
				Prompt: "[QUOTA_RETRY] test prompt",
			},
			errDetail:  "RESOURCE_EXHAUSTED (code 429): quota reset in 30s",
			wantStatus: "failed",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			store := db.NewSQLStore(newTestDB(t))
			seedDispatchRows(t, store, []db.Dispatch{*tc.dispatch})
			pool := New(nil, WorkerPoolConfig{Store: store})
			defer pool.Stop()

			te := &turnExecution{
				pool:       pool,
				dispatch:   tc.dispatch,
				burst:      tc.burst,
				threadID:   "session-1",
				turnPrompt: "test prompt",
				execStart:  time.Now().UTC(),
			}

			// Must not panic with index out of range
			handled := te.handleQuotaPause(tc.errDetail, "", "test-model", "low", 1, 1)
			require.False(t, handled, "expected handleQuotaPause to return false on capacity exhaustion")
		})
	}
}

func TestResolveDispatchEffort_Matrix(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		d       db.Dispatch
		isEphem bool
		wantEff string
	}{
		{"explicit valid low", db.Dispatch{Effort: "low"}, false, "low"},
		{"explicit valid medium", db.Dispatch{Effort: "medium"}, false, "medium"},
		{"explicit valid high", db.Dispatch{Effort: "high"}, false, "high"},
		{"explicit high clamped on ephemeral", db.Dispatch{Effort: "high"}, true, "medium"},
		{"infer from model flash", db.Dispatch{Model: "gemini-2.5-flash"}, false, "low"},
		{"infer from model medium", db.Dispatch{Model: "gemini-3.8-flash-medium"}, false, "medium"},
		{"infer from model pro", db.Dispatch{Model: "gemini-2.5-pro"}, false, "high"},
		{"infer from model pro ephemeral clamped", db.Dispatch{Model: "gemini-2.5-pro"}, true, "medium"},
		{"default ephemeral", db.Dispatch{}, true, "medium"},
		{"default persistent", db.Dispatch{}, false, "low"},
		{"invalid effort ephemeral", db.Dispatch{Effort: "extreme"}, true, "medium"},
		{"invalid effort persistent", db.Dispatch{Effort: "extreme"}, false, "low"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := resolveDispatchEffort(tc.d, tc.isEphem)
			require.Equal(t, tc.wantEff, got)
		})
	}
}

func TestExtractVanadisDispatchInfo(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		d           *db.Dispatch
		wantChunkID string
		wantBuildID string
	}{
		{
			name:        "nil dispatch returns empty",
			d:           nil,
			wantChunkID: "",
			wantBuildID: "",
		},
		{
			name: "explicit chunk id with no build id structure",
			d: &db.Dispatch{
				VanadisChunkID: "chunk-explicit-1",
				Prompt:         "Build ID: build-prompt-1\nSome instruction",
			},
			wantChunkID: "chunk-explicit-1",
			wantBuildID: "",
		},
		{
			name: "chunk prefix in target id and session id",
			d: &db.Dispatch{
				TargetID:  "build-t1-chunk-1",
				SessionID: "vanadis-build-s1-chunk-2",
			},
			wantChunkID: "build-t1-chunk-1",
			wantBuildID: "build-t1",
		},
		{
			name: "vanadis session prefix fallback",
			d: &db.Dispatch{
				SessionID: "vanadis-chunk-sess-only",
			},
			wantChunkID: "chunk-sess-only",
			wantBuildID: "",
		},
		{
			name: "custom chunk id with chunk in name does not extract bogus build id",
			d: &db.Dispatch{
				VanadisChunkID: "ste100-clean-chunk-5-navbar",
				SessionID:      "vanadis-ste100-clean-chunk-5-navbar",
				TargetID:       "1575025193959690322",
			},
			wantChunkID: "ste100-clean-chunk-5-navbar",
			wantBuildID: "",
		},
		{
			name: "standalone PR remediation pattern 1",
			d: &db.Dispatch{
				Prompt: "Remediate PR #42 on azylman/aerial please",
			},
			wantChunkID: "pr-azylman/aerial-42",
			wantBuildID: "pr-azylman/aerial-42",
		},
		{
			name: "standalone PR remediation pattern 2",
			d: &db.Dispatch{
				Prompt: "Fix for repo azylman/mirrormere (PR #99)",
			},
			wantChunkID: "pr-azylman/mirrormere-99",
			wantBuildID: "pr-azylman/mirrormere-99",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotChunk, gotBuild := extractVanadisDispatchInfo(tc.d)
			assert.Equal(t, tc.wantChunkID, gotChunk, "chunkID")
			assert.Equal(t, tc.wantBuildID, gotBuild, "buildID")
		})
	}
}

func TestExtractVanadisBuildID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		chunkID   string
		sessionID string
		targetID  string
		want      string
	}{
		{name: "chunk ID with chunk suffix", chunkID: "build-1-abc-chunk-2", want: "build-1-abc"},
		{name: "session ID with chunk suffix", chunkID: "c06a", sessionID: "vanadis-build-2-def-chunk-0", want: "build-2-def"},
		{name: "target ID with chunk suffix", targetID: "build-3-ghi-chunk-4", want: "build-3-ghi"},
		{name: "bare build target ID", targetID: "build-4-jkl", want: "build-4-jkl"},
		{name: "chunk ID prefix without suffix falls through", chunkID: "build-5-mno", sessionID: "vanadis-c06a", want: ""},
		{name: "custom chunk ID with chunk infix does not extract bogus build ID", chunkID: "ste100-clean-chunk-5-navbar", sessionID: "vanadis-ste100-clean-chunk-5-navbar", targetID: "1575025193959690322", want: ""},
		{name: "no build reference", chunkID: "c06a", sessionID: "heartbeat-1", targetID: "1234567890", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, extractVanadisBuildID(tc.chunkID, tc.sessionID, tc.targetID), "extractVanadisBuildID(%q, %q, %q)", tc.chunkID, tc.sessionID, tc.targetID)
		})
	}
}

func TestAssembleDispatchPrompt_RelationshipContext(t *testing.T) {
	t.Parallel()

	const baseDirective = "- progress_cards: disabled\n\n<SYSTEM_DIRECTIVE>\ncheck flight\n\nOnly formulate and output your final response once all immediate work is complete. This is a headless dispatch turn; your response will not be delivered to Discord.\n</SYSTEM_DIRECTIVE>"

	tests := []struct {
		name                string
		relationshipContext string
		proactiveContext    string
		want                string
	}{
		{
			name:                "wraps plain relationship context before directive",
			relationshipContext: "Sam (colleague): leads platform team",
			want:                "<RELATIONSHIP_CONTEXT>\nSam (colleague): leads platform team\n</RELATIONSHIP_CONTEXT>\n\n" + baseDirective,
		},
		{
			name:                "pre-tagged relationship context avoids double-wrapping",
			relationshipContext: "<RELATIONSHIP_CONTEXT>\nalready tagged\n</RELATIONSHIP_CONTEXT>",
			want:                "<RELATIONSHIP_CONTEXT>\nalready tagged\n</RELATIONSHIP_CONTEXT>\n\n" + baseDirective,
		},
		{
			name:                "whitespace-only relationship context adds zero wrapper",
			relationshipContext: "   \n\t  ",
			want:                baseDirective,
		},
		{
			name:                "prepends proactive context below relationship context and above directive",
			relationshipContext: "Sam (colleague): leads platform team",
			proactiveContext:    "  <PROACTIVE_PREFERENCES>\n- [global] Keep it short\n</PROACTIVE_PREFERENCES>\n\n<WATCH_STATE>\n{\"cursor\":3}\n</WATCH_STATE>  ",
			want:                "<RELATIONSHIP_CONTEXT>\nSam (colleague): leads platform team\n</RELATIONSHIP_CONTEXT>\n\n<PROACTIVE_PREFERENCES>\n- [global] Keep it short\n</PROACTIVE_PREFERENCES>\n\n<WATCH_STATE>\n{\"cursor\":3}\n</WATCH_STATE>\n\n" + baseDirective,
		},
		{
			name:             "whitespace-only proactive context adds zero extra text",
			proactiveContext: " \n\t ",
			want:             baseDirective,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := AssembleDispatchPrompt(DispatchPromptInput{
				Dispatch:            db.Dispatch{Prompt: "check flight", ProactiveContext: tc.proactiveContext},
				RelationshipContext: tc.relationshipContext,
			})
			assert.Equal(t, tc.want, got)
		})
	}
}

type dispatchRelationshipContextCase struct {
	name                string
	dispatchID          string
	source              string
	prompt              string
	excludeEntities     []string
	statusCode          int
	responseBody        string
	disableCovenURL     bool
	wantCalled          bool
	wantExcludeEntities []string
	wantContains        []string
	wantExcludes        []string
	wantSpan            bool
	wantSpanErrored     bool
	wantEntityCount     int
	wantContextChars    int
}

type dispatchCovenMatchCapture struct {
	called          atomic.Bool
	method          string
	path            string
	text            string
	includeMemory   bool
	excludeEntities []string
}

func newDispatchCovenMatchServer(t *testing.T, statusCode int, responseBody string) (*httptest.Server, *dispatchCovenMatchCapture) {
	t.Helper()
	capture := &dispatchCovenMatchCapture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capture.called.Store(true)
		capture.method = r.Method
		capture.path = r.URL.Path
		body, readErr := io.ReadAll(r.Body)
		assert.NoError(t, readErr)
		var req covenEntityMatchRequest
		assert.NoError(t, json.Unmarshal(body, &req))
		capture.text = req.Text
		capture.includeMemory = req.IncludeMemory
		capture.excludeEntities = req.ExcludeEntities
		w.WriteHeader(statusCode)
		_, writeErr := io.WriteString(w, responseBody)
		assert.NoError(t, writeErr)
	}))
	t.Cleanup(srv.Close)
	return srv, capture
}

func runDispatchRelationshipContextCase(t *testing.T, tc dispatchRelationshipContextCase) {
	t.Helper()

	srv, capture := newDispatchCovenMatchServer(t, tc.statusCode, tc.responseBody)
	covenURL := srv.URL
	if tc.disableCovenURL {
		covenURL = ""
	}

	sr := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sr))
	t.Cleanup(func() {
		assert.NoError(t, tp.Shutdown(context.Background()))
	})

	pool := &WorkerPool{
		ctx:    context.Background(),
		appCfg: newTestAppConfigWithCoven(covenURL, tc.excludeEntities),
		cfg: WorkerPoolConfig{
			EriHTTPClient:  srv.Client(),
			TracerProvider: tp,
		},
	}
	dispatchID := tc.dispatchID
	if dispatchID == "" {
		dispatchID = "d-rel-1"
	}
	te := &turnExecution{
		pool: pool,
		dispatch: &db.Dispatch{
			ID:     dispatchID,
			Source: tc.source,
			Prompt: tc.prompt,
		},
	}

	ctx, root := tp.Tracer("test").Start(context.Background(), spanPrompt)
	got := te.buildDispatchPrompt(ctx)
	root.End()

	assert.Equal(t, tc.wantCalled, capture.called.Load())
	if tc.wantCalled {
		assert.Equal(t, http.MethodPost, capture.method)
		assert.Equal(t, "/entities/match", capture.path)
		assert.Equal(t, tc.prompt, capture.text)
		assert.True(t, capture.includeMemory)
		assert.Equal(t, tc.wantExcludeEntities, capture.excludeEntities)
	}
	for _, sub := range tc.wantContains {
		assert.Contains(t, got, sub)
	}
	for _, sub := range tc.wantExcludes {
		assert.NotContains(t, got, sub)
	}
	switch {
	case !tc.wantSpan:
		assertPromptSpans(t, sr.Ended(), nil, []string{spanPromptRelationshipContext})
	case tc.wantSpanErrored:
		assertPromptSpans(t, sr.Ended(), []wantPromptSpan{
			{name: spanPromptRelationshipContext, parent: spanPrompt, errored: true},
		}, nil)
	default:
		assertRelationshipSpan(t, sr.Ended(), tc.wantEntityCount, tc.wantContextChars)
	}
}

func TestBuildDispatchPrompt_RelationshipContext(t *testing.T) {
	t.Parallel()

	tests := []dispatchRelationshipContextCase{
		{
			name:                "heartbeat dispatch matching entities injects RELATIONSHIP_CONTEXT before directive",
			source:              "heartbeat",
			prompt:              "check on Sam's flight",
			excludeEntities:     []string{"principal", "assistant"},
			statusCode:          http.StatusOK,
			responseBody:        `{"entities":[{"id":"ent-1"}],"context":"Sam (partner): flying SFO to JFK"}`,
			wantCalled:          true,
			wantExcludeEntities: []string{"principal", "assistant"},
			wantContains:        []string{"<RELATIONSHIP_CONTEXT>\nSam (partner): flying SFO to JFK\n</RELATIONSHIP_CONTEXT>\n\n- progress_cards: disabled\n\n<SYSTEM_DIRECTIVE>\ncheck on Sam's flight"},
			wantSpan:            true,
			wantEntityCount:     1,
			wantContextChars:    len("Sam (partner): flying SFO to JFK"),
		},
		{
			name:         "vanadis source skips coven match HTTP call entirely",
			source:       " Vanadis ",
			prompt:       "execute build chunk for Sam",
			statusCode:   http.StatusOK,
			responseBody: `{"entities":[{"id":"ent-1"}],"context":"Sam (partner)"}`,
			wantCalled:   false,
			wantContains: []string{"<SYSTEM_DIRECTIVE>\nexecute build chunk for Sam"},
			wantExcludes: []string{"<RELATIONSHIP_CONTEXT>"},
			wantSpan:     false,
		},
		{
			name:         "vanadis-restate source skips coven match HTTP call entirely",
			source:       "vanadis-restate",
			prompt:       "execute build chunk for Sam",
			statusCode:   http.StatusOK,
			responseBody: `{"entities":[{"id":"ent-1"}],"context":"Sam (partner)"}`,
			wantCalled:   false,
			wantContains: []string{"<SYSTEM_DIRECTIVE>\nexecute build chunk for Sam"},
			wantExcludes: []string{"<RELATIONSHIP_CONTEXT>"},
			wantSpan:     false,
		},
		{
			name:         "vanadis-prefixed dispatch ID skips coven match HTTP call even for http-client source",
			dispatchID:   "vanadis-build-123-chunk-1",
			source:       "http-client",
			prompt:       "execute build chunk for Sam",
			statusCode:   http.StatusOK,
			responseBody: `{"entities":[{"id":"ent-1"}],"context":"Sam (partner)"}`,
			wantCalled:   false,
			wantContains: []string{"<SYSTEM_DIRECTIVE>\nexecute build chunk for Sam"},
			wantExcludes: []string{"<RELATIONSHIP_CONTEXT>"},
			wantSpan:     false,
		},
		{
			name:            "coven 500 fails open and still returns dispatch prompt",
			source:          "event_watch",
			prompt:          "camera front door alert",
			statusCode:      http.StatusInternalServerError,
			responseBody:    `{"error":"database down"}`,
			wantCalled:      true,
			wantContains:    []string{"<SYSTEM_DIRECTIVE>\ncamera front door alert"},
			wantExcludes:    []string{"<RELATIONSHIP_CONTEXT>"},
			wantSpan:        true,
			wantSpanErrored: true,
		},
		{
			name:             "empty match adds zero extra wrapper",
			source:           "cron",
			prompt:           "daily check",
			statusCode:       http.StatusOK,
			responseBody:     `{"entities":[],"context":""}`,
			wantCalled:       true,
			wantContains:     []string{"<SYSTEM_DIRECTIVE>\ndaily check"},
			wantExcludes:     []string{"<RELATIONSHIP_CONTEXT>"},
			wantSpan:         true,
			wantEntityCount:  0,
			wantContextChars: 0,
		},
		{
			name:            "empty coven URL skips coven match",
			source:          "heartbeat",
			prompt:          "daily check",
			statusCode:      http.StatusOK,
			responseBody:    `{"entities":[{"id":"ent-1"}],"context":"unused"}`,
			disableCovenURL: true,
			wantCalled:      false,
			wantContains:    []string{"<SYSTEM_DIRECTIVE>\ndaily check"},
			wantExcludes:    []string{"<RELATIONSHIP_CONTEXT>"},
			wantSpan:        false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runDispatchRelationshipContextCase(t, tc)
		})
	}
}

func TestBuildDispatchPrompt_ProactiveContextExcludedFromCovenMatch(t *testing.T) {
	t.Parallel()

	const (
		rawPrompt = "check disk usage"
		proactive = "<PROACTIVE_PREFERENCES>\n- [global] Mention Sam only if urgent\n</PROACTIVE_PREFERENCES>\n\n<WATCH_STATE>\n{\"last_peer\":\"Jordan\"}\n</WATCH_STATE>"
	)
	srv, capture := newDispatchCovenMatchServer(t, http.StatusOK, `{"entities":[{"id":"ent-1"}],"context":"Disk host note"}`)
	sr := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sr))
	t.Cleanup(func() {
		assert.NoError(t, tp.Shutdown(context.Background()))
	})

	te := &turnExecution{
		pool: &WorkerPool{
			ctx:    context.Background(),
			appCfg: newTestAppConfigWithCoven(srv.URL, nil),
			cfg: WorkerPoolConfig{
				EriHTTPClient:  srv.Client(),
				TracerProvider: tp,
			},
		},
		dispatch: &db.Dispatch{
			ID:               "d-proactive-rel-1",
			Source:           "cron",
			Prompt:           rawPrompt,
			ProactiveContext: proactive,
		},
	}

	ctx, root := tp.Tracer("test").Start(context.Background(), spanPrompt)
	got := te.buildDispatchPrompt(ctx)
	root.End()

	require.True(t, capture.called.Load())
	assert.Equal(t, http.MethodPost, capture.method)
	assert.Equal(t, "/entities/match", capture.path)
	assert.Equal(t, rawPrompt, capture.text)
	assert.NotContains(t, capture.text, "Sam")
	assert.NotContains(t, capture.text, "Jordan")
	assert.True(t, capture.includeMemory)
	assert.Contains(t, got, "<RELATIONSHIP_CONTEXT>\nDisk host note\n</RELATIONSHIP_CONTEXT>\n\n"+proactive+"\n\n- progress_cards: disabled\n\n<SYSTEM_DIRECTIVE>\n"+rawPrompt)
	assertRelationshipSpan(t, sr.Ended(), 1, len("Disk host note"))
}
