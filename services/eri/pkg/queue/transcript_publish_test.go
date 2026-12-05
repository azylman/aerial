package queue

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/transcriptwire"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/db"
	"github.com/azylman/aerial/services/eri/pkg/session"
	"github.com/azylman/aerial/services/eri/pkg/transcript"
)

type transcriptFixture struct {
	pool      *WorkerPool
	brainDir  string
	store     *fakeTranscriptStore
	pubCh     chan transcriptwire.TranscriptStepBatch
	published []transcriptwire.TranscriptStepBatch
}

type fakeTranscriptStore struct {
	db.TranscriptStore

	known sync.Map
	ch    chan struct{}
}

func (s *fakeTranscriptStore) GetKnownTurnSessionIDs(context.Context) (map[string]bool, error) {
	select {
	case s.ch <- struct{}{}:
	default:
	}
	out := make(map[string]bool)
	s.known.Range(func(k, v any) bool {
		if vb, ok := v.(bool); ok {
			out[fmt.Sprint(k)] = vb
		}
		return true
	})
	return out, nil
}

func (s *fakeTranscriptStore) setKnown(id string, ok bool) { s.known.Store(id, ok) }

type fakeBus struct {
	pubsub.Bus

	fn func(ctx context.Context, s, id string, d any) error
}

func (b *fakeBus) Publish(ctx context.Context, s, id string, d any) error { return b.fn(ctx, s, id, d) }

func newTranscriptFixture(t *testing.T, delay time.Duration, watermark int) *transcriptFixture {
	t.Helper()
	f := &transcriptFixture{brainDir: t.TempDir(), store: &fakeTranscriptStore{ch: make(chan struct{}, 16)}, pubCh: make(chan transcriptwire.TranscriptStepBatch, 16)}
	f.pool = New(nil, WorkerPoolConfig{AgentName: "aerial", TranscriptStore: f.store, TranscriptsIndexerURL: "http://test-indexer", TranscriptRecheckDelay: delay})
	f.pool.SetEventBus(&fakeBus{fn: func(_ context.Context, _, _ string, data any) error {
		if b, ok := data.(transcriptwire.TranscriptStepBatch); ok {
			f.published = append(f.published, b)
			f.pubCh <- b
		}
		return nil
	}})
	if watermark >= 0 {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprintf(w, `{"last_indexed_step":%d}`, watermark) }))
		t.Cleanup(srv.Close)
		f.pool.TranscriptIndexerClient = transcript.NewIndexerClient(srv.URL, "", srv.Client())
	}
	return f
}

func writeTestTranscript(brainDir, sessionID string, steps ...int) {
	p := filepath.Join(brainDir, sessionID, "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		panic(err)
	}
	var b []byte
	for _, s := range steps {
		b = fmt.Appendf(b, `{"step_index":%d,"type":"PLANNER_RESPONSE","content":"x"}`+"\n", s)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		panic(err)
	}
}

func TestWorkerPool_TranscriptPublish(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name        string
		init        []int
		wm          int
		knownInit   bool
		first, last int
	}{
		{"publishes_steps_above_watermark", []int{0, 1, 2}, 1, true, 2, 2},
		{"parks_unknown_session_until_allowlisted", []int{0, 1}, -1, false, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, sID := newTranscriptFixture(t, 20*time.Millisecond, tc.wm), "sess-"+tc.name
			writeTestTranscript(f.brainDir, sID, tc.init...)
			f.store.setKnown(sID, tc.knownInit)
			f.pool.Start()
			defer f.pool.Stop()
			f.pool.EnqueueTranscriptPublish(TranscriptPublishJob{SessionID: sID, BrainDir: f.brainDir})
			if !tc.knownInit {
				<-f.store.ch
				f.pool.transcriptPublishSem <- struct{}{}
				f.pool.EnqueueTranscriptPublish(TranscriptPublishJob{SessionID: sID, BrainDir: f.brainDir})
				n := len(f.pool.transcriptPublishCh)
				<-f.pool.transcriptPublishSem
				require.Zero(t, n, "expected duplicate enqueue while parked to coalesce")
				f.store.setKnown(sID, true)
			}
			b := <-f.pubCh
			require.Equal(t, tc.first, b.FirstStep, "FirstStep")
			require.Equal(t, tc.last, b.LastStep, "LastStep")
			f.pool.Stop()
			require.Len(t, f.published, 1, "expected exactly 1 published batch")
		})
	}
}

func TestWorkerPool_TranscriptPublish_StopDrain(t *testing.T) {
	t.Parallel()
	f, sID := newTranscriptFixture(t, 20*time.Millisecond, -1), "sess-stop"
	for _, id := range []string{sID, sID + "-q"} {
		writeTestTranscript(f.brainDir, id, 0, 1)
		f.store.setKnown(id, true)
	}
	inFlight, canceled := make(chan struct{}, 1), false
	f.pool.SetEventBus(&fakeBus{fn: func(ctx context.Context, _, _ string, data any) error {
		if b, ok := data.(transcriptwire.TranscriptStepBatch); ok {
			if b.SessionID == sID && !canceled {
				inFlight <- struct{}{}
				<-ctx.Done()
				canceled = true
				return ctx.Err()
			}
			f.published = append(f.published, b)
		}
		return nil
	}})
	f.pool.Start()
	f.pool.EnqueueTranscriptPublish(TranscriptPublishJob{SessionID: sID, BrainDir: f.brainDir})
	<-inFlight
	f.pool.EnqueueTranscriptPublish(TranscriptPublishJob{SessionID: sID + "-q", BrainDir: f.brainDir})
	f.pool.Stop()
	require.True(t, canceled, "expected in-flight cancel")
	require.Len(t, f.published, 2, "expected 2 drained sessions, got %v", f.published)
	require.Equal(t, sID, f.published[0].SessionID)
	require.Equal(t, sID+"-q", f.published[1].SessionID)
}

func TestWorkerPool_TranscriptPublishAuxiliary(t *testing.T) {
	t.Parallel()
	f := newTranscriptFixture(t, 5*time.Millisecond, -1)
	defer f.pool.Stop()
	f.pool.appCfg = config.NewFromData(&config.ConfigData{Transcripts: config.TranscriptsConfig{Stack: "agent-alpha"}, McpServers: config.TargetMcpConfig{Common: map[string]json.RawMessage{"a": []byte(`{}`)}}})
	assert.Equal(t, "agent-alpha", f.pool.stackName(), "stackName")
	assert.Equal(t, []string{"a"}, f.pool.mcpServerNames(), "mcpServerNames")
	assert.False(t, f.pool.EnqueueTranscriptPublish(TranscriptPublishJob{}), "empty enqueue should be rejected")
	f.pool.transcriptPublishCh = make(chan TranscriptPublishJob, 1)
	f.pool.transcriptPublishCh <- TranscriptPublishJob{SessionID: "s-full"}
	assert.False(t, f.pool.EnqueueTranscriptPublish(TranscriptPublishJob{SessionID: "s-full-init"}), "expected enqueue to fail on full channel")
	assert.False(t, f.pool.EnqueueTranscriptPublish(TranscriptPublishJob{SessionID: "s-retry", IsRecheck: true}), "expected recheck enqueue to fail on full channel")
	<-f.pool.transcriptPublishCh
	assert.True(t, f.pool.EnqueueTranscriptPublish(TranscriptPublishJob{SessionID: "s-dedup"}), "first s-dedup enqueue")
	assert.True(t, f.pool.EnqueueTranscriptPublish(TranscriptPublishJob{SessionID: "s-dedup", ExtraDirs: []string{"x"}}), "second s-dedup enqueue")
	assert.Len(t, f.pool.transcriptPublishCh, 1, "expected deduplication to coalesce into 1 channel entry")
	<-f.pool.transcriptPublishCh
	j := <-f.pool.transcriptPublishCh
	require.Equal(t, "s-retry", j.SessionID, "expected only s-retry")
	require.Empty(t, f.pool.transcriptPublishCh, "expected only s-retry")
	f.store.setKnown("s-park", false)
	writeTestTranscript(f.brainDir, "s-park", 0)
	require.NoError(t, f.pool.processTranscriptPublishJobWithContext(context.Background(), TranscriptPublishJob{SessionID: "s-park", BrainDir: f.brainDir}), "processTranscriptPublishJobWithContext")
	require.True(t, f.pool.EnqueueTranscriptPublish(TranscriptPublishJob{SessionID: "s-park", BrainDir: f.brainDir}), "s-park enqueue")
	require.Empty(t, f.pool.transcriptPublishCh, "expected parked session to coalesce duplicate enqueue into 0 channel entries")
	f.pool.transcriptPublishSem <- struct{}{}
	toCtx, cancel := context.WithTimeout(context.Background(), 5*time.Millisecond)
	require.NotNil(t, f.pool.drainTranscriptPublisher(toCtx), "expected timeout error when sem is held")
	cancel()
	<-f.pool.transcriptPublishSem
	f.store.setKnown("s-rc", true)
	writeTestTranscript(f.brainDir, "s-rc", 0)
	fi, err := os.Stat(filepath.Join(f.brainDir, "s-rc", "transcript.jsonl"))
	require.NoError(t, err, "os.Stat")
	require.NoError(t, f.pool.processTranscriptPublishJobWithContext(context.Background(), TranscriptPublishJob{SessionID: "s-rc", BrainDir: f.brainDir, LastMtime: fi.ModTime().UTC(), LastSize: fi.Size(), IsRecheck: true}), "unchanged recheck failed")
	require.Empty(t, f.published, "unchanged recheck failed")
	for _, b := range []pubsub.Bus{nil, &fakeBus{fn: func(context.Context, string, string, any) error { return fmt.Errorf("fail") }}} {
		f.pool.SetEventBus(b)
		require.Error(t, f.pool.processTranscriptPublishJobWithContext(context.Background(), TranscriptPublishJob{SessionID: "s-rc", BrainDir: f.brainDir}), "expected error")
	}
}

func TestTurnExecution_TouchedSessionIDs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		touch    []string
		expected []string
	}{
		{
			name:     "empty_and_whitespace_ignored",
			touch:    []string{"", "   ", "\t\n"},
			expected: nil,
		},
		{
			name:     "deduplicates_and_preserves_order",
			touch:    []string{"sess-1", "sess-2", "sess-1", "  sess-2  ", "sess-3"},
			expected: []string{"sess-1", "sess-2", "sess-3"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pool := New(nil, WorkerPoolConfig{})
			pool.transcriptPublishCh = make(chan TranscriptPublishJob, 10)
			te := &turnExecution{pool: pool, threadID: "th-123"}

			for _, s := range tc.touch {
				te.activeSessionMu.Lock()
				te.touchSessionIDLocked(s)
				te.activeSessionMu.Unlock()
			}

			got := te.touchedSessionIDs()
			require.True(t, slices.Equal(got, tc.expected), "touchedSessionIDs mismatch: got %v, want %v", got, tc.expected)

			te.enqueueTranscriptPublish()
			require.Len(t, pool.transcriptPublishCh, len(tc.expected))
			for _, expectedSid := range tc.expected {
				job := <-pool.transcriptPublishCh
				require.Equal(t, expectedSid, job.SessionID, "job %+v", job)
				require.Equal(t, "th-123", job.ThreadID, "job %+v", job)
			}
		})
	}
}

func TestProcessTranscriptPublishJob_MultiRootResolution(t *testing.T) {
	t.Parallel()
	root1 := t.TempDir()
	root2 := t.TempDir()

	f := newTranscriptFixture(t, 20*time.Millisecond, -1)
	defer f.pool.Stop()

	f.pool.sessionMgr = session.New(root2, root1)
	roots := f.pool.sessionMgr.Roots()
	require.GreaterOrEqual(t, len(roots), 2, "expected at least 2 roots, got %v", roots)

	// First attempt: transcript does not exist under any root.
	// Verify that retryOrDrop parks the job without locking in an incorrect sticky BrainDir.
	sID := "sess-delayed-multi-root"
	f.store.setKnown(sID, true)
	job := TranscriptPublishJob{SessionID: sID, ThreadID: "th-roots"}
	require.NoError(t, f.pool.processTranscriptPublishJobWithContext(context.Background(), job), "expected first attempt to return retry")
	require.Empty(t, f.published, "expected 0 published batches on first attempt")
	require.Equal(t, "", job.BrainDir, "expected job.BrainDir to remain empty when no root contains the transcript")

	// Second attempt: transcript appears in the second root.
	writeTestTranscript(roots[1], sID, 0, 1)
	require.NoError(t, f.pool.processTranscriptPublishJobWithContext(context.Background(), job), "expected job to succeed with second root transcript")

	require.Len(t, f.published, 1, "expected 1 published batch for %s, got %v", sID, f.published)
	require.Equal(t, sID, f.published[0].SessionID)
}

func TestWorkerPool_ExecuteVoiceTurn_TranscriptPublish(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		deviceKey  string
		prompt     string
		customConv string
		isStandard bool
		wantJob    string
		wantThread string
	}{
		{
			name:       "custom_runner_success_publishes_conv",
			deviceKey:  "dev-kiosk",
			prompt:     "test prompt",
			customConv: "custom-conv-123",
			isStandard: false,
			wantJob:    "custom-conv-123",
			wantThread: "voice-dev-kiosk",
		},
		{
			name:       "standard_voice_process_pool_publishes_active_session",
			deviceKey:  "mock-dev-1",
			prompt:     "ping",
			isStandard: true,
			wantJob:    "sess-mock-dev-1",
			wantThread: "voice-mock-dev-1",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			pool := New(nil, WorkerPoolConfig{})
			pool.transcriptPublishCh = make(chan TranscriptPublishJob, 10)
			if tc.isStandard {
				testPool := newTestRunnerAgentPool(WorkerPoolConfig{
					RunnerFunc: func(ctx context.Context, agyBin, prompt, sessionID, apiKey, model string, timeoutMinutes int) (string, string, int, error) {
						return mockJSONResponse("sess-mock-dev-1", "pong"), "", 0, nil
					},
				}, nil)
				_, err := testPool.GetOrCreateSession(context.Background(), tc.deviceKey, tc.wantJob)
				require.NoError(t, err, "GetOrCreateSession")
				pool.voiceProcessPool = testPool
			} else {
				pool.cfg.VoiceRunnerFunc = func(ctx context.Context, prompt, deviceKey string, onStatus func(string)) (string, string, error) {
					return "ok", tc.customConv, nil
				}
			}

			reply, convID, err := pool.ExecuteVoiceTurn(context.Background(), tc.prompt, tc.deviceKey, nil)
			require.NoError(t, err, "ExecuteVoiceTurn()")
			require.NotEmpty(t, reply, "ExecuteVoiceTurn() reply")
			require.Equal(t, tc.wantJob, convID, "ExecuteVoiceTurn() convID")

			require.Len(t, pool.transcriptPublishCh, 1, "expected 1 job")
			j := <-pool.transcriptPublishCh
			require.Equal(t, tc.wantJob, j.SessionID, "job %+v", j)
			require.Equal(t, tc.wantThread, j.ThreadID, "job %+v", j)
		})
	}
}

func TestWorkerPool_StackName_Resolution_TableDriven(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		cfgStack      string
		cfgBotID      string
		poolAgentName string
		wantStack     string
	}{
		{
			name:          "transcripts stack takes highest priority",
			cfgStack:      "stack-override",
			cfgBotID:      "bot-id",
			poolAgentName: "agent-beta",
			wantStack:     "stack-override",
		},
		{
			name:          "botID used when transcripts stack empty",
			cfgStack:      "",
			cfgBotID:      "agent-alpha",
			poolAgentName: "agent-beta",
			wantStack:     "agent-alpha",
		},
		{
			name:          "pool agentName used when config empty",
			cfgStack:      "",
			cfgBotID:      "",
			poolAgentName: "agent-beta",
			wantStack:     "agent-beta",
		},
		{
			name:          "default aerial when all empty",
			cfgStack:      "",
			cfgBotID:      "",
			poolAgentName: "",
			wantStack:     "aerial",
		},
		{
			name:          "uppercase and underscore normalized to slug",
			cfgStack:      "",
			cfgBotID:      "Agent_Alpha",
			poolAgentName: "",
			wantStack:     "agent-alpha",
		},
		{
			name:          "dotted name normalized to slug",
			cfgStack:      "",
			cfgBotID:      "agent.beta",
			poolAgentName: "",
			wantStack:     "agent-beta",
		},
		{
			name:          "unnormalizable non-slug falls back to aerial",
			cfgStack:      "",
			cfgBotID:      "---",
			poolAgentName: "",
			wantStack:     "aerial",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			appCfg := config.NewFromData(&config.ConfigData{
				BotID: tc.cfgBotID,
				Transcripts: config.TranscriptsConfig{
					Stack: tc.cfgStack,
				},
			})
			p := New(appCfg, WorkerPoolConfig{
				AgentName: tc.poolAgentName,
			})
			assert.Equal(t, tc.wantStack, p.stackName(), "stackName()")
		})
	}
}

func TestWorkerPool_InitTranscriptPublisher_MultiAgent(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		agentName   string
		sessionID   string
		wantSubject string
	}{
		{
			name:        "publishes with agent name agent-alpha",
			agentName:   "agent-alpha",
			sessionID:   "sess-m1",
			wantSubject: "aerial.transcripts.steps.agent-alpha.sess-m1",
		},
		{
			name:        "publishes with agent name agent-beta",
			agentName:   "agent-beta",
			sessionID:   "sess-s1",
			wantSubject: "aerial.transcripts.steps.agent-beta.sess-s1",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var publishedSubject string
			var publishedBatch transcriptwire.TranscriptStepBatch
			bus := &fakeBus{fn: func(_ context.Context, subject, _ string, data any) error {
				publishedSubject = subject
				if b, ok := data.(transcriptwire.TranscriptStepBatch); ok {
					publishedBatch = b
				}
				return nil
			}}
			pool := New(nil, WorkerPoolConfig{AgentName: tc.agentName})
			pool.SetEventBus(bus)

			pub, indexer := pool.initTranscriptPublisher()
			require.Nil(t, indexer, "initTranscriptPublisher")
			require.NotNil(t, pub, "expected non-nil transcript publisher")
			batch := transcriptwire.TranscriptStepBatch{
				SessionID: tc.sessionID,
				FirstStep: 0,
				LastStep:  1,
				FileMtime: time.Now(),
			}
			pub.Enqueue(batch)
			require.NoError(t, pub.Drain(context.Background()), "pub.Drain")
			assert.Equal(t, tc.wantSubject, publishedSubject, "published subject")
			assert.Equal(t, publishedBatch.Agent, tc.agentName, "publishedBatch.Agent")
			assert.Equal(t, publishedBatch.Stack, tc.agentName, "publishedBatch.Stack")
		})
	}
}
