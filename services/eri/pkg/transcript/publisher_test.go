package transcript

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/transcriptwire"
)

func testBatch(session string, first, last int, final bool) transcriptwire.TranscriptStepBatch {
	return transcriptwire.TranscriptStepBatch{
		Stack:     "aerial",
		SessionID: session,
		FirstStep: first,
		LastStep:  last,
		Final:     final,
		FileMtime: time.Unix(1000, 0).UTC(),
		Steps:     []transcriptwire.TranscriptStep{{StepIndex: first}},
	}
}

// recordingPublish is a declarative publish fake: it records batches in call
// order and fails the call at index failCall (-1 never fails).
type recordingPublish struct {
	failCall  int
	published []transcriptwire.TranscriptStepBatch
}

func (r *recordingPublish) publish(_ context.Context, b transcriptwire.TranscriptStepBatch) error {
	r.published = append(r.published, b)
	if len(r.published)-1 == r.failCall {
		return errors.New("publish boom")
	}
	return nil
}

func publishedFirstSteps(batches []transcriptwire.TranscriptStepBatch) []int {
	if len(batches) == 0 {
		return nil
	}
	got := make([]int, 0, len(batches))
	for _, b := range batches {
		got = append(got, b.FirstStep)
	}
	return got
}

func assertFirstStepsEqual(t *testing.T, got []transcriptwire.TranscriptStepBatch, want []int) {
	t.Helper()
	steps := publishedFirstSteps(got)
	require.Len(t, steps, len(want))
	for i := range steps {
		require.Equal(t, want[i], steps[i], "published %v, want order %v", steps, want)
	}
}

func countPending(p *Publisher) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	pending := 0
	for _, q := range p.queues {
		pending += len(q)
	}
	return pending
}

func TestPublisher_EnqueueCoalesces(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		enqueue  []transcriptwire.TranscriptStepBatch
		session  string
		want     int
		sessions int
	}{
		{name: "empty publisher", session: "s1", want: 0, sessions: 0},
		{name: "single batch", enqueue: []transcriptwire.TranscriptStepBatch{testBatch("s1", 0, 0, true)}, session: "s1", want: 1, sessions: 1},
		{name: "coalesce same session", enqueue: []transcriptwire.TranscriptStepBatch{testBatch("s1", 0, 0, false), testBatch("s1", 1, 1, true)}, session: "s1", want: 2, sessions: 1},
		{name: "other session isolated", enqueue: []transcriptwire.TranscriptStepBatch{testBatch("s1", 0, 0, true), testBatch("s2", 0, 0, true)}, session: "s2", want: 1, sessions: 2},
		{name: "blank session dropped", enqueue: []transcriptwire.TranscriptStepBatch{testBatch("   ", 0, 0, true)}, session: "s1", want: 0, sessions: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := NewPublisher("aerial", nil)
			p.Enqueue(tc.enqueue...)
			p.mu.Lock()
			gotCount := len(p.queues[tc.session])
			gotSessions := len(p.order)
			p.mu.Unlock()
			assert.Equal(t, tc.want, gotCount, "PendingCount(%q)", tc.session)
			assert.Equal(t, tc.sessions, gotSessions, "PendingSessions len")
		})
	}
}

func TestPublisher_DrainStrictOrderAndChainAbandon(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		batches     []transcriptwire.TranscriptStepBatch
		failCall    int
		nilPublish  bool
		wantOrder   []int
		wantPending int
		wantErr     bool
	}{
		{name: "empty drain no error", failCall: -1, wantOrder: nil, wantPending: 0},
		{name: "strict order", batches: []transcriptwire.TranscriptStepBatch{testBatch("s1", 0, 0, false), testBatch("s1", 1, 1, false), testBatch("s1", 2, 2, true)}, failCall: -1, wantOrder: []int{0, 1, 2}, wantPending: 0},
		{name: "abandon chain on first failure", batches: []transcriptwire.TranscriptStepBatch{testBatch("s1", 0, 0, false), testBatch("s1", 1, 1, false), testBatch("s1", 2, 2, true)}, failCall: 1, wantOrder: []int{0, 1}, wantPending: 0, wantErr: true},
		{name: "failure isolates to session", batches: []transcriptwire.TranscriptStepBatch{testBatch("s1", 0, 0, true), testBatch("s2", 0, 0, false), testBatch("s2", 1, 1, true)}, failCall: 0, wantOrder: []int{0, 0, 1}, wantPending: 0, wantErr: true},
		{name: "nil publish errors and retains", batches: []transcriptwire.TranscriptStepBatch{testBatch("s1", 0, 0, true)}, nilPublish: true, wantOrder: nil, wantPending: 1, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := &recordingPublish{failCall: tc.failCall}
			var p *Publisher
			if tc.nilPublish {
				p = NewPublisher("aerial", nil)
			} else {
				p = NewPublisher("aerial", rec.publish)
			}
			p.Enqueue(tc.batches...)
			err := p.Drain(context.Background())
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assertFirstStepsEqual(t, rec.published, tc.wantOrder)
			assert.Equal(t, tc.wantPending, countPending(p), "pending")
		})
	}
}

// TestPublisher_DrainEnqueueDuringDrainKeepsSingleOrderEntry reproduces the
// window where Drain had deleted a session's queue but not its order entry:
// an Enqueue landing in that window duplicated the order entry. s1 fails
// fast while s2 blocks in publish; the test enqueues s1 while Drain is
// parked in s2, so any order/queue membership split surfaces as a duplicate.
func TestPublisher_DrainEnqueueDuringDrainKeepsSingleOrderEntry(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	publish := func(_ context.Context, b transcriptwire.TranscriptStepBatch) error {
		if b.SessionID == "s2" {
			close(started)
			<-release
			return nil
		}
		return errors.New("publish boom")
	}
	p := NewPublisher("aerial", publish)
	p.Enqueue(testBatch("s1", 0, 0, true), testBatch("s2", 0, 0, true))
	done := make(chan error, 1)
	go func() { done <- p.Drain(context.Background()) }()
	<-started
	p.Enqueue(testBatch("s1", 1, 1, true))
	close(release)
	require.Error(t, <-done, "expected Drain error from s1 failure")
	p.mu.Lock()
	gotSessions := append([]string(nil), p.order...)
	gotCount := len(p.queues["s1"])
	p.mu.Unlock()
	assert.Equal(t, []string{"s1"}, gotSessions, "PendingSessions")
	assert.Equal(t, 1, gotCount, "PendingCount(s1)")
}

// TestPublisher_DrainFailureKeepsBatchesEnqueuedDuringFlight covers an Enqueue
// to the same session landing while its publish is blocked in flight: when
// that publish fails, Drain must abandon only the snapshotted chain and keep
// the never-attempted batch for the next Drain instead of dropping it.
func TestPublisher_DrainFailureKeepsBatchesEnqueuedDuringFlight(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	calls := 0
	var published []transcriptwire.TranscriptStepBatch
	publish := func(_ context.Context, b transcriptwire.TranscriptStepBatch) error {
		calls++
		if calls == 1 {
			close(started)
			<-release
			return errors.New("publish boom")
		}
		published = append(published, b)
		return nil
	}
	p := NewPublisher("aerial", publish)
	p.Enqueue(testBatch("s1", 0, 0, false))
	done := make(chan error, 1)
	go func() { done <- p.Drain(context.Background()) }()
	<-started
	p.Enqueue(testBatch("s1", 1, 1, true))
	close(release)
	require.Error(t, <-done, "expected Drain error from s1 failure")
	p.mu.Lock()
	gotSessions := append([]string(nil), p.order...)
	gotCount := len(p.queues["s1"])
	p.mu.Unlock()
	require.Equal(t, []string{"s1"}, gotSessions, "PendingSessions")
	require.Equal(t, 1, gotCount, "PendingCount(s1)")
	require.NoError(t, p.Drain(context.Background()), "second Drain failed")
	assertEnvelopesEqual(t, published, []publishedEnvelope{{first: 1, last: 1, final: true}})
}

type publishedEnvelope struct {
	first int
	last  int
	final bool
}

func publishedEnvelopes(batches []transcriptwire.TranscriptStepBatch) []publishedEnvelope {
	if len(batches) == 0 {
		return nil
	}
	got := make([]publishedEnvelope, 0, len(batches))
	for _, b := range batches {
		got = append(got, publishedEnvelope{first: b.FirstStep, last: b.LastStep, final: b.Final})
	}
	return got
}

func assertEnvelopesEqual(t *testing.T, got []transcriptwire.TranscriptStepBatch, want []publishedEnvelope) {
	t.Helper()
	envelopes := publishedEnvelopes(got)
	require.Len(t, envelopes, len(want))
	for i := range envelopes {
		require.Equal(t, want[i], envelopes[i], "published envelopes %v, want %v", envelopes, want)
	}
}

func TestPublisher_BuildSessionBatches(t *testing.T) {
	t.Parallel()
	brainDir := t.TempDir()
	sessDir := filepath.Join(brainDir, "sess-1")
	require.NoError(t, os.MkdirAll(sessDir, 0o755), "mkdir sessDir")
	transcriptContent := `{"step_index":0,"type":"USER_INPUT","content":"Hello world"}
{"step_index":1,"type":"PLANNER_RESPONSE","tool_name":"bash","content":"echo hi"}
{"step_index":2,"type":"TOOL","tool_name":"bash","content":"hi"}
{"step_index":3,"type":"PLANNER_RESPONSE","tool_name":"custom","tool_calls":[{"name":"custom","args":{"q":"test"}}]}
{"step_index":4,"type":"TOOL","tool_name":"trivial","content":"   "}
`
	require.NoError(t, os.WriteFile(filepath.Join(sessDir, "transcript.jsonl"), []byte(transcriptContent), 0o644), "write transcript")

	tests := []struct {
		name         string
		params       SessionBatchParams
		wantErrSub   string
		wantBatches  int
		wantReset    bool
		wantBaseStep int
		wantFirst    int
		wantLast     int
	}{
		{
			name: "watermark negative collects all steps",
			params: SessionBatchParams{
				SessionID: "sess-1",
				BrainDir:  brainDir,
				Watermark: -1,
				Engine:    "agy",
			},
			wantBatches:  1,
			wantReset:    false,
			wantBaseStep: 0,
			wantFirst:    0,
			wantLast:     3,
		},
		{
			name: "watermark advances slices tail",
			params: SessionBatchParams{
				SessionID: "sess-1",
				BrainDir:  brainDir,
				Watermark: 1,
			},
			wantBatches:  1,
			wantReset:    false,
			wantBaseStep: 2,
			wantFirst:    2,
			wantLast:     3,
		},
		{
			name: "watermark higher than maxStepIndex resets",
			params: SessionBatchParams{
				SessionID: "sess-1",
				BrainDir:  brainDir,
				Watermark: 10,
			},
			wantBatches:  1,
			wantReset:    true,
			wantBaseStep: -1,
			wantFirst:    0,
			wantLast:     3,
		},
		{
			name: "empty session ID errors",
			params: SessionBatchParams{
				SessionID: "",
				BrainDir:  brainDir,
			},
			wantErrSub: "session ID cannot be empty",
		},
		{
			name: "missing session errors",
			params: SessionBatchParams{
				SessionID: "missing-sess",
				BrainDir:  brainDir,
			},
			wantErrSub: "transcript file not found",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := NewPublisher("aerial", nil)
			batches, err := p.BuildSessionBatches(tc.params)
			if tc.wantErrSub != "" {
				require.ErrorContains(t, err, tc.wantErrSub, "BuildSessionBatches()")
				return
			}
			require.NoError(t, err, "BuildSessionBatches() unexpected err")
			require.Len(t, batches, tc.wantBatches, "batches len")
			assert.Equal(t, tc.wantReset, batches[0].Reset, "batch Reset")
			assert.Equal(t, tc.wantBaseStep, batches[0].BaseStep, "batch BaseStep")
			assert.Equal(t, tc.wantFirst, batches[0].FirstStep, "batch FirstStep")
			assert.Equal(t, tc.wantLast, batches[0].LastStep, "batch LastStep")
		})
	}
}

type voiceRuntimeBatchCase struct {
	name       string
	sessionID  string
	wantEngine string
	wantErrSub string
}

func setupVoiceRuntimeTestDirs(t *testing.T) string {
	t.Helper()
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	brainDir := filepath.Join(dataDir, "brain")
	voiceAgyDir := filepath.Join(dataDir, "runtimes", "voice", ".gemini", "antigravity-cli", "brain", "s-voice-agy")
	voiceClaudeDir := filepath.Join(dataDir, "runtimes", "voice", ".claude", "projects", "proj-voice")
	voiceCodexDir := filepath.Join(dataDir, "runtimes", "voice", ".codex", "sessions")
	voiceMuseDir := filepath.Join(dataDir, "runtimes", "voice", ".local", "share", "muse", "sessions")
	ephClaudeDir := filepath.Join(dataDir, "runtimes", "ephemeral", ".claude", "projects", "proj-eph")

	for _, d := range []string{brainDir, voiceAgyDir, voiceClaudeDir, voiceCodexDir, voiceMuseDir, ephClaudeDir} {
		require.NoError(t, os.MkdirAll(d, 0o755), "MkdirAll(%s)", d)
	}

	require.NoError(t, os.WriteFile(filepath.Join(voiceAgyDir, "transcript.jsonl"), []byte(`{"step_index":0,"type":"USER_INPUT","content":"Voice agy"}`+"\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(voiceClaudeDir, "s-voice-claude.jsonl"), []byte(`{"type":"user","timestamp":"2026-11-25T10:00:00Z","message":{"role":"user","content":"Voice claude"}}`+"\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(voiceCodexDir, "rollout-s-voice-codex.jsonl"), []byte(`{"type":"session_meta","payload":{"id":"s-voice-codex"}}`+"\n"+`{"type":"response_item","timestamp":"2026-11-25T10:00:01Z","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Voice codex"}]}}`+"\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(voiceMuseDir, "s-voice-muse.jsonl"), []byte(`{"recorded_at":1000,"payload_type":"message","payload":{"role":"user","content":"Voice muse"}}`+"\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(ephClaudeDir, "s-eph-claude.jsonl"), []byte(`{"type":"user","timestamp":"2026-11-25T10:00:00Z","message":{"role":"user","content":"Ephemeral claude"}}`+"\n"), 0o644))
	return brainDir
}

func runVoiceRuntimeBatchCase(t *testing.T, brainDir string, tc voiceRuntimeBatchCase) {
	t.Helper()
	p := NewPublisher("aerial", nil)
	batches, err := p.BuildSessionBatches(SessionBatchParams{
		SessionID: tc.sessionID,
		BrainDir:  brainDir,
		Watermark: -1,
	})
	if tc.wantErrSub != "" {
		require.ErrorContains(t, err, tc.wantErrSub, "BuildSessionBatches()")
		return
	}
	require.NoError(t, err, "BuildSessionBatches() err")
	require.NotEmpty(t, batches, "expected at least 1 batch")
	assert.Equal(t, tc.wantEngine, batches[0].Engine, "batch Engine")
}

func TestPublisher_BuildSessionBatches_VoiceRuntimeEngines(t *testing.T) {
	t.Parallel()
	brainDir := setupVoiceRuntimeTestDirs(t)

	tests := []voiceRuntimeBatchCase{
		{name: "agy voice runtime session", sessionID: "s-voice-agy", wantEngine: "agy"},
		{name: "claude voice runtime session", sessionID: "s-voice-claude", wantEngine: "claude"},
		{name: "codex voice runtime session", sessionID: "s-voice-codex", wantEngine: "codex"},
		{name: "muse voice runtime session", sessionID: "s-voice-muse", wantEngine: "muse"},
		{name: "ephemeral claude session excluded", sessionID: "s-eph-claude", wantErrSub: "transcript file not found"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runVoiceRuntimeBatchCase(t, brainDir, tc)
		})
	}
}

func TestNormalizeRawJSON(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		raw  json.RawMessage
		want string
	}{
		{name: "nil stays empty", raw: nil, want: ""},
		{name: "empty stays empty", raw: json.RawMessage{}, want: ""},
		{name: "whitespace becomes empty", raw: json.RawMessage("   \n\t "), want: ""},
		{name: "valid object unchanged", raw: json.RawMessage(`{"a":1}`), want: `{"a":1}`},
		{name: "valid string unchanged", raw: json.RawMessage(`"hello"`), want: `"hello"`},
		{name: "invalid raw command wrapped as JSON string", raw: json.RawMessage("cat /etc/hosts"), want: `"cat /etc/hosts"`},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := normalizeRawJSON(tc.raw)
			if tc.want == "" {
				assert.Empty(t, got)
				return
			}
			assert.True(t, json.Valid(got), "expected valid JSON, got %q", string(got))
			assert.JSONEq(t, tc.want, string(got))
		})
	}
}

func TestConvertRawStepsToWire_NormalizesInvalidToolCallArgs(t *testing.T) {
	t.Parallel()
	steps := []rawTranscriptStep{
		{
			StepIndex: 0,
			Source:    sourceModel,
			Type:      stepTypePlannerResponse,
			Status:    stepStatusDone,
			ToolName:  "shell",
			ToolCalls: []rawToolCall{
				{Name: "shell", Args: json.RawMessage("cat /tmp/out.txt"), ID: "call_1"},
			},
		},
	}

	wire := convertRawStepsToWire(steps, -1, 0, 0)
	require.Len(t, wire, 1)
	batch := transcriptwire.TranscriptStepBatch{
		Stack:     "aerial",
		SessionID: "sess-invalid-args",
		Engine:    EngineCodex,
		Steps:     wire,
	}
	encoded, err := json.Marshal(batch)
	require.NoError(t, err)

	var decoded transcriptwire.TranscriptStepBatch
	require.NoError(t, json.Unmarshal(encoded, &decoded))
	require.Len(t, decoded.Steps, 1)
	require.Len(t, decoded.Steps[0].ToolCalls, 1)
	assert.JSONEq(t, `"cat /tmp/out.txt"`, string(decoded.Steps[0].ToolCalls[0].Args))
}
