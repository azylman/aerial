package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pgvector/pgvector-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/eriwire"
	"github.com/azylman/aerial/pkg/transcriptwire"
	"github.com/azylman/aerial/services/transcripts/internal/config"
	"github.com/azylman/aerial/services/transcripts/internal/store"
)

func decodeJSONBody(r *http.Request, v any) error {
	defer r.Body.Close()
	return json.NewDecoder(r.Body).Decode(v)
}

// fakeSummaryLLM is a declarative LLMClient fake driven by struct fields.
type fakeSummaryLLM struct {
	response   string
	err        error
	calls      int
	lastPrompt string
	lastKey    string
}

func (f *fakeSummaryLLM) Complete(ctx context.Context, prompt string) (string, error) {
	f.calls++
	f.lastPrompt = prompt
	f.lastKey = eriwire.LLMKeyFrom(ctx)
	if f.err != nil {
		return "", f.err
	}
	return f.response, nil
}

// fakeSummaryEmbedder is a declarative Embedder fake driven by struct fields.
type fakeSummaryEmbedder struct {
	vector []float32
	err    error
	calls  int
}

func testEmbedding(seed float32) []float32 {
	v := make([]float32, 384)
	v[0] = seed
	return v
}

func (f *fakeSummaryEmbedder) GenerateEmbedding(_ context.Context, _ string) ([]float32, error) {
	f.calls++
	if f.err != nil {
		return nil, f.err
	}
	return f.vector, nil
}

func seedSummarizerSession(t *testing.T, st *store.Store, session, thread string, first, last int, final bool) {
	t.Helper()
	epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)
	steps := make([]transcriptwire.TranscriptStep, 0, last-first+1)
	for i := first; i <= last; i++ {
		steps = append(steps, transcriptwire.TranscriptStep{StepIndex: i, Type: "model_response", Content: "content"})
	}
	batch := transcriptwire.TranscriptStepBatch{
		Stack: "aerial", SessionID: session, ThreadID: thread,
		FileMtime: epoch, BaseStep: first, FirstStep: first, LastStep: last,
		Final: final, Steps: steps,
	}
	_, err := st.ApplyBatch(context.Background(), batch)
	require.NoError(t, err, "seed ApplyBatch")
}

func presetSummaryWatermark(t *testing.T, db *sql.DB, session string, watermark int, summary string) {
	t.Helper()
	_, err := db.ExecContext(context.Background(),
		`UPDATE session_summaries SET summary_step_watermark = $1, summary = $2 WHERE agent = 'aerial' AND session_id = $3`,
		watermark, summary, session)
	require.NoError(t, err, "preset watermark")
}

func readSummaryRow(t *testing.T, db *sql.DB, session string) (summary string, watermark int, settled bool) {
	t.Helper()
	err := db.QueryRowContext(context.Background(),
		`SELECT summary, summary_step_watermark, is_settled FROM session_summaries WHERE agent = 'aerial' AND session_id = $1`,
		session).Scan(&summary, &watermark, &settled)
	require.NoError(t, err, "read summary row")
	return summary, watermark, settled
}

func TestBuildSummaryPrompt(t *testing.T) {
	t.Parallel()
	longContent := strings.Repeat("x", maxSummaryPromptChars+100)
	tests := []struct {
		name         string
		session      string
		priorSummary string
		stepIndex    int
		stepType     string
		toolName     string
		content      string
		stepCount    int
		wantFrag     string
		wantAbsent   string
	}{
		{"empty steps names session", "sess-1", "", 0, "", "", "", 0, "sess-1", "Step 0"},
		{"single step carries content and tool", "sess-1", "", 2, "tool_result", "bash", "hello out", 1, "Step 2 (tool_result/bash): hello out", ""},
		{"typeless step falls back to step label", "sess-9", "", 0, "", "", "plain", 1, "Step 0 (step): plain", ""},
		{"oversize content clips with marker", "sess-1", "", 1, "model_response", "", longContent, 1, "...[clipped]", longContent},
		{"prior summary folded into prompt", "sess-1", "prior context from earlier", 1, "model_response", "", "more steps", 1, "Prior summary: prior context from earlier", ""},
		{"oversize prior summary clips with marker", "sess-1", longContent, 1, "model_response", "", "more steps", 1, "...[clipped]", longContent},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var steps []store.StepResult
			for range tc.stepCount {
				steps = append(steps, store.StepResult{SessionID: tc.session, StepIndex: tc.stepIndex, StepType: tc.stepType, ToolName: tc.toolName, Content: tc.content})
			}
			got := buildSummaryPrompt(tc.session, tc.priorSummary, steps)
			assert.Contains(t, got, tc.wantFrag, "buildSummaryPrompt()")
			if tc.wantAbsent != "" {
				assert.NotContains(t, got, tc.wantAbsent, "buildSummaryPrompt() should clip content but kept full %d chars", len(tc.wantAbsent))
			}
		})
	}
}

type summarizerEligibilityCase struct {
	name            string
	first           int
	last            int
	presetWatermark int
	presetSummary   string
	extraSessions   int
	batchLimit      int
	deleteSteps     bool
	maxSteps        int
	emptyThread     bool
	recentMtime     bool
	wantSummarized  int
	wantWatermark   int
	wantPromptFrag  string
}

func seedSummarizerEligibilityCase(t *testing.T, tc summarizerEligibilityCase) (*store.Store, *sql.DB) {
	t.Helper()
	st, db := newTestStoreWithDB(t, "aerial")
	thread := "thread-1"
	if tc.emptyThread {
		thread = ""
	}
	seedSummarizerSession(t, st, "sess-1", thread, tc.first, tc.last, false)
	for i := range tc.extraSessions {
		seedSummarizerSession(t, st, fmt.Sprintf("sess-extra-%d", i), "thread-1", 0, 1, false)
	}
	if tc.presetSummary != "" {
		presetSummaryWatermark(t, db, "sess-1", tc.presetWatermark, tc.presetSummary)
	}
	if tc.recentMtime {
		testNow := time.Date(2026, 11, 18, 13, 0, 0, 0, time.UTC)
		_, err := db.ExecContext(context.Background(),
			`UPDATE session_summaries SET last_mtime = $1 WHERE agent = 'aerial' AND session_id = 'sess-1'`,
			testNow.Add(-5*time.Minute))
		require.NoError(t, err, "preset recent mtime")
	}
	if tc.deleteSteps {
		_, err := db.ExecContext(context.Background(),
			`DELETE FROM transcript_steps WHERE agent = 'aerial' AND session_id = 'sess-1'`)
		require.NoError(t, err, "delete steps")
	}
	return st, db
}

func runSummarizerEligibility(t *testing.T, st *store.Store, tc summarizerEligibilityCase) (int, *fakeSummaryLLM, *fakeSummaryEmbedder, error) {
	t.Helper()
	llm := &fakeSummaryLLM{response: "fresh summary"}
	embedder := &fakeSummaryEmbedder{vector: testEmbedding(0.1)}
	cfg := config.SummarizerConfig{Enabled: true, BatchLimit: tc.batchLimit, MaxSteps: tc.maxSteps}.WithDefaults()
	sum := NewSummarizer(st, llm, embedder, cfg)
	testNow := time.Date(2026, 11, 18, 13, 0, 0, 0, time.UTC)
	sum.now = func() time.Time { return testNow }
	got, err := sum.RunOnce(context.Background())
	return got, llm, embedder, err
}

func assertSummarizerEligibility(t *testing.T, db *sql.DB, tc summarizerEligibilityCase, got int, err error, llm *fakeSummaryLLM, embedder *fakeSummaryEmbedder) {
	t.Helper()
	require.NoError(t, err, "RunOnce()")
	assert.Equal(t, tc.wantSummarized, got, "RunOnce()")
	wantCalls := 0
	if tc.wantSummarized > 0 {
		wantCalls = 1
	}
	assert.Equal(t, wantCalls, llm.calls, "llm calls")
	assert.Equal(t, wantCalls, embedder.calls, "embedder calls")
	if tc.wantPromptFrag != "" {
		assert.Contains(t, llm.lastPrompt, tc.wantPromptFrag, "llm prompt")
	}
	if tc.wantWatermark == -2 {
		return
	}
	summary, watermark, settled := readSummaryRow(t, db, "sess-1")
	assert.Equal(t, tc.wantWatermark, watermark, "watermark")
	wantSummary := ""
	if tc.wantSummarized == 1 {
		wantSummary = "fresh summary"
	} else if tc.presetSummary != "" {
		wantSummary = tc.presetSummary
	}
	if wantSummary != "" {
		assert.Contains(t, summary, wantSummary, "summary")
	}
	if tc.wantSummarized == 1 {
		var gotVec pgvector.Vector
		require.NoError(t, db.QueryRowContext(context.Background(),
			`SELECT embedding FROM session_summaries WHERE agent = 'aerial' AND session_id = 'sess-1'`).Scan(&gotVec), "read embedding")
		assert.Equal(t, embedder.vector, gotVec.Slice(), "embedding")
	}
	assert.False(t, settled, "is_settled = true, summarizer must never settle on success or failure")
}

type summarizerFailureCase struct {
	name           string
	lockBusy       bool
	lockErr        bool
	llmErr         bool
	emptyLLM       bool
	embedErr       bool
	failStore      bool
	wantErr        bool
	wantLLMCalls   int
	wantEmbedCalls int
}

func TestSummarizerRunOnce_EligibilityAndWindowing(t *testing.T) {
	t.Parallel()
	tests := []summarizerEligibilityCase{
		{
			name:           "due session summarizes from stored steps",
			first:          0,
			last:           2,
			wantSummarized: 1,
			wantWatermark:  2,
			wantPromptFrag: "content",
		},
		{
			name:            "up-to-date session skips",
			first:           0,
			last:            2,
			presetWatermark: 2,
			presetSummary:   "old",
			wantSummarized:  0,
			wantWatermark:   2,
		},
		{
			name:           "pruned steps skip without calls",
			first:          0,
			last:           2,
			deleteSteps:    true,
			wantSummarized: 0,
			wantWatermark:  -1,
		},
		{
			name:           "max steps window summarizes tail",
			first:          0,
			last:           9,
			maxSteps:       3,
			wantSummarized: 1,
			wantWatermark:  9,
			wantPromptFrag: "Step 9",
		},
		{
			name:           "batch limit summarizes one of three",
			first:          0,
			last:           1,
			extraSessions:  2,
			batchLimit:     1,
			wantSummarized: 1,
			wantWatermark:  -2,
			wantPromptFrag: "content",
		},
		{
			name:            "legacy pre-populated summary skips",
			first:           0,
			last:            2,
			presetWatermark: 0,
			presetSummary:   "legacy summary",
			wantSummarized:  0,
			wantWatermark:   0,
		},
		{
			name:            "sub-delta steps skip re-summarization",
			first:           0,
			last:            25,
			presetWatermark: 10,
			presetSummary:   "prior summary",
			wantSummarized:  0,
			wantWatermark:   10,
		},
		{
			name:            "delta reaches threshold folds prior summary",
			first:           0,
			last:            35,
			presetWatermark: 10,
			presetSummary:   "prior summary",
			wantSummarized:  1,
			wantWatermark:   35,
			wantPromptFrag:  "Prior summary: prior summary",
		},
		{
			name:           "empty thread falls back to session lock",
			first:          0,
			last:           2,
			emptyThread:    true,
			wantSummarized: 1,
			wantWatermark:  2,
			wantPromptFrag: "content",
		},
		{
			name:           "active unsettled session skips until idle",
			first:          0,
			last:           2,
			recentMtime:    true,
			wantSummarized: 0,
			wantWatermark:  -1,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st, db := seedSummarizerEligibilityCase(t, tc)
			got, llm, embedder, err := runSummarizerEligibility(t, st, tc)
			assertSummarizerEligibility(t, db, tc, got, err, llm, embedder)
		})
	}
}

func runSummarizerFailure(t *testing.T, tc summarizerFailureCase) {
	t.Helper()
	st, db := newTestStoreWithDB(t, "aerial")
	seedSummarizerSession(t, st, "sess-1", "thread-1", 0, 2, false)
	if tc.failStore {
		_, err := db.ExecContext(context.Background(),
			`CREATE FUNCTION abort_write() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'no summary'; END $$;
			 CREATE TRIGGER abort_summary_update BEFORE UPDATE ON session_summaries FOR EACH ROW WHEN (NEW.session_id = 'sess-1') EXECUTE FUNCTION abort_write();`)
		require.NoError(t, err, "create trigger")
	}
	llm := &fakeSummaryLLM{response: "fresh summary"}
	if tc.llmErr {
		llm.err = errors.New("llm down")
	}
	if tc.emptyLLM {
		llm.response = "  "
	}
	embedder := &fakeSummaryEmbedder{vector: testEmbedding(0.1)}
	if tc.embedErr {
		embedder.err = errors.New("senses down")
	}
	cfg := config.SummarizerConfig{Enabled: true}.WithDefaults()
	sum := NewSummarizer(st, llm, embedder, cfg)
	testNow := time.Date(2026, 11, 18, 13, 0, 0, 0, time.UTC)
	sum.now = func() time.Time { return testNow }
	if tc.lockBusy {
		sum.acquire = func(context.Context, string) (func(), error) {
			return nil, ErrSummaryLockBusy
		}
	}
	if tc.lockErr {
		sum.acquire = func(context.Context, string) (func(), error) {
			return nil, errors.New("lock down")
		}
	}
	got, err := sum.RunOnce(context.Background())
	require.Equal(t, tc.wantErr, err != nil, "RunOnce()")
	assert.Equal(t, 0, got, "RunOnce()")
	assert.Equal(t, tc.wantLLMCalls, llm.calls, "llm calls")
	assert.Equal(t, tc.wantEmbedCalls, embedder.calls, "embedder calls")
	_, watermark, settled := readSummaryRow(t, db, "sess-1")
	assert.Equal(t, -1, watermark, "watermark")
	assert.False(t, settled, "is_settled = true, summarizer must never settle on success or failure")
}

func TestSummarizerRunOnce_LocksAndFailures(t *testing.T) {
	t.Parallel()
	tests := []summarizerFailureCase{
		{name: "busy lock skips without error or llm call", lockBusy: true, wantErr: false, wantLLMCalls: 0, wantEmbedCalls: 0},
		{name: "lock error fails the sweep", lockErr: true, wantErr: true, wantLLMCalls: 0, wantEmbedCalls: 0},
		{name: "llm failure keeps watermark and summary", llmErr: true, wantErr: true, wantLLMCalls: 1, wantEmbedCalls: 0},
		{name: "empty llm reply keeps watermark", emptyLLM: true, wantErr: true, wantLLMCalls: 1, wantEmbedCalls: 0},
		{name: "embed failure keeps watermark", embedErr: true, wantErr: true, wantLLMCalls: 1, wantEmbedCalls: 1},
		{name: "store failure keeps watermark", failStore: true, wantErr: true, wantLLMCalls: 1, wantEmbedCalls: 1},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runSummarizerFailure(t, tc)
		})
	}
}

func TestStartSummarizerLoopEnabled_SeededSweepDrains(t *testing.T) {
	t.Parallel()
	st, db := newTestStoreWithDB(t, "aerial")
	seedSummarizerSession(t, st, "sess-1", "thread-1", 0, 1, false)
	// Fail every LLM call with a 500 while signaling that the loop's initial
	// sweep actually reached the LLM. Removing the sweep from the loop means
	// no request ever arrives and the receive below times out.
	llmHit := make(chan struct{}, 1)
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case llmHit <- struct{}{}:
		default:
		}
		http.Error(w, "sweep must not succeed", http.StatusInternalServerError)
	}))
	defer llmSrv.Close()
	cfg := &config.Config{Port: "4017", Stack: "aerial", Summarizer: config.SummarizerConfig{Enabled: true, EriLLMURL: llmSrv.URL}}
	stop := startSummarizerLoop(context.Background(), st, cfg)
	require.NotNil(t, stop, "startSummarizerLoop()")
	select {
	case <-llmHit:
	case <-time.After(15 * time.Second):
		require.FailNow(t, "timed out waiting for the loop sweep to reach the llm")
	}
	// stop blocks on the loop's done channel, so returning proves the sweep
	// goroutine exited instead of leaking.
	stop()
	// The failed sweep must leave the row (including is_settled) untouched
	// rather than advancing or settling it.
	_, watermark, settled := readSummaryRow(t, db, "sess-1")
	assert.Equal(t, -1, watermark, "failed sweep must leave watermark")
	assert.False(t, settled, "summarizer must never settle on success or failure")
}

func TestSummarizerRunOnceDisabled(t *testing.T) {
	t.Parallel()
	st := newTestStore(t, "aerial")
	seedSummarizerSession(t, st, "sess-1", "thread-1", 0, 2, false)
	llm := &fakeSummaryLLM{response: "x"}
	sum := NewSummarizer(st, llm, &fakeSummaryEmbedder{}, config.SummarizerConfig{})
	got, err := sum.RunOnce(context.Background())
	require.NoError(t, err, "RunOnce()")
	assert.Equal(t, 0, got, "RunOnce()")
	assert.Equal(t, 0, llm.calls, "disabled RunOnce must not call the llm")
}

func TestSummarizerRunOnceNilDeps(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		nilStore   bool
		nilLLM     bool
		nilEmbed   bool
		closedDB   bool
		emptyStack bool
		wantSub    string
	}{
		{"nil store", true, false, false, false, false, "store is nil"},
		{"nil llm", false, true, false, false, false, "llm client is nil"},
		{"nil embedder", false, false, true, false, false, "embedder is nil"},
		{"closed db fails selection", false, false, false, true, false, "select summary candidates"},
		{"empty stack is read-only", false, false, false, false, true, "cannot be empty"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st, db := newTestStoreWithDB(t, "aerial")
			s := st
			if tc.nilStore {
				s = nil
			}
			if tc.closedDB {
				require.NoError(t, db.Close(), "close")
			}
			if tc.emptyStack {
				s = store.NewStore(db, "")
			}
			var llm LLMClient = &fakeSummaryLLM{response: "x"}
			if tc.nilLLM {
				llm = nil
			}
			var embedder Embedder = &fakeSummaryEmbedder{}
			if tc.nilEmbed {
				embedder = nil
			}
			sum := NewSummarizer(s, llm, embedder, config.SummarizerConfig{Enabled: true})
			_, err := sum.RunOnce(context.Background())
			assert.ErrorContains(t, err, tc.wantSub, "RunOnce()")
		})
	}
}

func TestLLMClientComplete(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		serve        bool
		closedServer bool
		nilClient    bool
		status       int
		body         string
		prompt       string
		wantErr      bool
		wantFrag     string
	}{
		{"success returns response at low effort", true, false, false, http.StatusOK, `{"response":"hello summary"}`, "summarize this", false, "hello summary"},
		{"server error fails", true, false, false, http.StatusInternalServerError, "bad", "summarize this", true, ""},
		{"malformed json fails", true, false, false, http.StatusOK, "{broken", "summarize this", true, ""},
		{"unconfigured url fails", false, false, false, 0, "", "summarize this", true, ""},
		{"empty prompt fails", true, false, false, http.StatusOK, `{"response":"x"}`, "   ", true, ""},
		{"nil client fails", true, false, true, http.StatusOK, `{"response":"x"}`, "summarize this", true, ""},
		{"closed server fails", false, true, false, 0, "", "summarize this", true, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			url := ""
			var gotEffort string
			if tc.closedServer {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
				url = srv.URL
				srv.Close()
			} else if tc.serve {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					var req eriwire.InternalLLMRequest
					if err := decodeJSONBody(r, &req); err == nil {
						gotEffort = req.Effort
					}
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
				}))
				defer srv.Close()
				url = srv.URL
			}
			var client LLMClient
			client = NewLLMClient(url, nil)
			if tc.nilClient {
				client = (*eriwire.InternalLLMClient)(nil)
			}
			got, err := client.Complete(context.Background(), tc.prompt)
			require.Equal(t, tc.wantErr, err != nil, "Complete()")
			if tc.wantErr {
				return
			}
			assert.Contains(t, got, tc.wantFrag, "Complete()")
			assert.Equal(t, eriwire.EffortLow, gotEffort, "effort")
		})
	}
}

func TestEmbedderGenerate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		serve       bool
		status      int
		body        string
		text        string
		emptyStruct bool
		wantErr     bool
		wantLen     int
	}{
		{"success returns vector", true, http.StatusOK, `{"embedding":[0.1,0.2,0.3]}`, "hello", false, false, 3},
		{"server error fails", true, http.StatusInternalServerError, "bad", "hello", false, true, 0},
		{"empty embedding fails", true, http.StatusOK, `{"embedding":[]}`, "hello", false, true, 0},
		{"unconfigured url fails", false, 0, "", "hello", false, true, 0},
		{"empty text fails", true, http.StatusOK, `{"embedding":[0.1]}`, "   ", false, true, 0},
		{"zero value client fails", false, 0, "", "hello", true, true, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			baseURL := ""
			if tc.serve {
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte(tc.body))
				}))
				defer srv.Close()
				baseURL = srv.URL
			}
			var embedder Embedder
			embedder = NewEmbedder(baseURL, "", nil)
			if tc.emptyStruct {
				embedder = &httpEmbedder{}
			}
			got, err := embedder.GenerateEmbedding(context.Background(), tc.text)
			require.Equal(t, tc.wantErr, err != nil, "GenerateEmbedding()")
			if tc.wantErr {
				return
			}
			assert.Len(t, got, tc.wantLen, "GenerateEmbedding() len")
		})
	}
}

func TestSummarizerMultiAgentSweep(t *testing.T) {
	t.Parallel()
	st, db := newTestStoreWithDB(t, "aerial")
	epoch := time.Date(2026, 11, 18, 12, 0, 0, 0, time.UTC)

	// Seed session 1 for aerial
	seedSummarizerSession(t, st, "sess-aerial", "th-1", 0, 2, false)

	// Seed session 2 for agent-alpha
	batchAlpha := testBatch("sess-alpha", epoch, 0, 2, false, false)
	batchAlpha.Agent = "agent-alpha"
	batchAlpha.Stack = "agent-alpha"
	_, err := st.ApplyBatch(context.Background(), batchAlpha)
	require.NoError(t, err, "seed agent-alpha batch")

	llm := &fakeSummaryLLM{response: "multi-agent summary"}
	embedder := &fakeSummaryEmbedder{vector: testEmbedding(0.5)}
	sum := NewSummarizer(st, llm, embedder, config.SummarizerConfig{Enabled: true, BatchLimit: 10})
	testNow := time.Date(2026, 11, 18, 13, 0, 0, 0, time.UTC)
	sum.now = func() time.Time { return testNow }

	done, err := sum.RunOnce(context.Background())
	require.NoError(t, err, "RunOnce()")
	assert.Equal(t, 2, done, "RunOnce() summarized %d", done)

	// Verify aerial summary
	sumAerial, markAerial, settled := readSummaryRow(t, db, "sess-aerial")
	assert.False(t, settled, "unexpected settled")
	assert.Equal(t, 2, markAerial, "aerial session watermark")
	assert.Equal(t, "multi-agent summary", sumAerial, "aerial session summary")

	// Verify agent-alpha summary
	var sumAlpha string
	var markAlpha int
	err = db.QueryRowContext(context.Background(),
		`SELECT summary, summary_step_watermark FROM session_summaries WHERE agent = 'agent-alpha' AND session_id = 'sess-alpha'`).Scan(&sumAlpha, &markAlpha)
	require.NoError(t, err, "read agent-alpha summary")
	assert.Equal(t, 2, markAlpha, "agent-alpha session watermark")
	assert.Equal(t, "multi-agent summary", sumAlpha, "agent-alpha session summary")
}

func TestHTTPLLMClientIdempotencyKeyHeader(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		key  string
		want string
	}{
		{"key sent", "transcripts:summary:claude:s1:5", "transcripts:summary:claude:s1:5"},
		{"blank key omits header", "  ", ""},
		{"no key omits header", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var got string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = r.Header.Get("Idempotency-Key")
				_, _ = w.Write([]byte(`{"response":"ok"}`))
			}))
			defer srv.Close()
			ctx := context.Background()
			if tc.key != "" {
				ctx = withLLMKey(ctx, tc.key)
			}
			_, err := NewLLMClient(srv.URL, nil).Complete(ctx, "p")
			require.NoError(t, err)
			assert.Equal(t, tc.want, got, "Idempotency-Key")
		})
	}
}

func TestSummarizerRejectedAnswerAttempts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		presetAttempts int
		response       string
		newSteps       bool
		wantKey        string
		wantLLMCalls   int
		wantAttempts   int
		wantWatermark  int
		wantExhausted  bool
		wantErr        bool
	}{
		{name: "first attempt uses bare key and accepts", response: "good", wantKey: "transcripts:summary:aerial:sess-1:0", wantLLMCalls: 1, wantAttempts: 0, wantWatermark: 2},
		{name: "first rejection records attempt one", response: " ", wantKey: "transcripts:summary:aerial:sess-1:0", wantLLMCalls: 1, wantAttempts: 1, wantWatermark: -1, wantErr: true},
		{name: "second attempt sends a2", presetAttempts: 1, response: " ", wantKey: "transcripts:summary:aerial:sess-1:0:a2", wantLLMCalls: 1, wantAttempts: 2, wantWatermark: -1, wantErr: true},
		{name: "third rejection fails terminally", presetAttempts: 2, response: " ", wantKey: "transcripts:summary:aerial:sess-1:0:a3", wantLLMCalls: 1, wantAttempts: 3, wantWatermark: -1, wantErr: true, wantExhausted: true},
		{name: "a3 accepted answer resets attempts", presetAttempts: 2, response: "good", wantKey: "transcripts:summary:aerial:sess-1:0:a3", wantLLMCalls: 1, wantAttempts: 0, wantWatermark: 2},
		{name: "exhausted session is skipped", presetAttempts: 3, response: "good", wantLLMCalls: 0, wantAttempts: 3, wantWatermark: -1},
		{name: "new steps reset exhausted session", presetAttempts: 3, response: "good", newSteps: true, wantKey: "transcripts:summary:aerial:sess-1:0", wantLLMCalls: 1, wantAttempts: 0, wantWatermark: 4},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st, db := newTestStoreWithDB(t, "aerial")
			seedSummarizerSession(t, st, "sess-1", "thread-1", 0, 2, false)
			_, err := db.ExecContext(context.Background(),
				`UPDATE session_summaries SET summary_attempts = $1 WHERE agent = 'aerial' AND session_id = 'sess-1'`, tc.presetAttempts)
			require.NoError(t, err, "preset attempts")
			if tc.newSteps {
				seedSummarizerSession(t, st, "sess-1", "thread-1", 3, 4, false)
			}
			llm := &fakeSummaryLLM{response: tc.response}
			cfg := config.SummarizerConfig{Enabled: true}.WithDefaults()
			sum := NewSummarizer(st, llm, &fakeSummaryEmbedder{vector: testEmbedding(0.1)}, cfg)
			sum.now = func() time.Time { return time.Date(2026, 11, 18, 13, 0, 0, 0, time.UTC) }

			_, err = sum.RunOnce(context.Background())
			require.Equal(t, tc.wantErr, err != nil, "RunOnce()")
			assert.Equal(t, tc.wantExhausted, errors.Is(err, ErrSummaryAttemptsExhausted), "RunOnce() exhausted")
			assert.Equal(t, tc.wantLLMCalls, llm.calls, "llm calls")
			assert.Equal(t, tc.wantKey, llm.lastKey, "llm key")
			var attempts, watermark int
			err = db.QueryRowContext(context.Background(),
				`SELECT summary_attempts, summary_step_watermark FROM session_summaries WHERE agent = 'aerial' AND session_id = 'sess-1'`).Scan(&attempts, &watermark)
			require.NoError(t, err, "read attempts")
			assert.Equal(t, tc.wantAttempts, attempts, "attempts")
			assert.Equal(t, tc.wantWatermark, watermark, "watermark")
		})
	}
}

func TestSummarizer_RateLimit429RetriesWithFreshKey(t *testing.T) {
	t.Parallel()
	st, db := newTestStoreWithDB(t, "aerial")
	seedSummarizerSession(t, st, "sess-rl", "thread-rl", 0, 2, false)
	llm := &fakeSummaryLLM{err: fmt.Errorf("quota: %w", eriwire.ErrRateLimited), response: "recovered summary"}
	cfg := config.SummarizerConfig{Enabled: true}.WithDefaults()
	sum := NewSummarizer(st, llm, &fakeSummaryEmbedder{vector: testEmbedding(0.1)}, cfg)
	sum.now = func() time.Time { return time.Date(2026, 11, 18, 13, 0, 0, 0, time.UTC) }

	// First pass hits 429 on bare key without incrementing DB summary_attempts.
	n, err := sum.RunOnce(context.Background())
	require.ErrorIs(t, err, eriwire.ErrRateLimited)
	assert.Equal(t, 0, n)
	assert.Equal(t, "transcripts:summary:aerial:sess-rl:0", llm.lastKey)

	// Second pass after quota recovers advances to :a2 and saves the summary.
	llm.err = nil
	n, err = sum.RunOnce(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Equal(t, "transcripts:summary:aerial:sess-rl:0:a2", llm.lastKey)
	gotSummary, gotWatermark, gotSettled := readSummaryRow(t, db, "sess-rl")
	assert.Equal(t, "recovered summary", gotSummary)
	assert.Equal(t, 2, gotWatermark)
	assert.False(t, gotSettled)
}

func TestSummarizer_RateLimitThenEmptyThenGoodSummary(t *testing.T) {
	t.Parallel()
	st, db := newTestStoreWithDB(t, "aerial")
	seedSummarizerSession(t, st, "sess-rl-empty", "thread-rl-empty", 0, 2, false)
	llm := &fakeSummaryLLM{err: fmt.Errorf("quota: %w", eriwire.ErrRateLimited)}
	cfg := config.SummarizerConfig{Enabled: true}.WithDefaults()
	sum := NewSummarizer(st, llm, &fakeSummaryEmbedder{vector: testEmbedding(0.1)}, cfg)
	sum.now = func() time.Time { return time.Date(2026, 11, 18, 13, 0, 0, 0, time.UTC) }

	// Pass 1: 429 on bare key.
	_, err := sum.RunOnce(context.Background())
	require.ErrorIs(t, err, eriwire.ErrRateLimited)
	assert.Equal(t, "transcripts:summary:aerial:sess-rl-empty:0", llm.lastKey)

	// Pass 2: empty summary on :a2 rejects without clearing rate-limit offset.
	llm.err = nil
	llm.response = "   "
	_, err = sum.RunOnce(context.Background())
	require.Error(t, err)
	assert.Equal(t, "transcripts:summary:aerial:sess-rl-empty:0:a2", llm.lastKey)

	// Pass 3: good summary must advance to :a3 (never moving backwards to :a2).
	llm.response = "final good summary"
	n, err := sum.RunOnce(context.Background())
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	assert.Equal(t, "transcripts:summary:aerial:sess-rl-empty:0:a3", llm.lastKey)
	gotSummary, gotWatermark, gotSettled := readSummaryRow(t, db, "sess-rl-empty")
	assert.Equal(t, "final good summary", gotSummary)
	assert.Equal(t, 2, gotWatermark)
	assert.False(t, gotSettled)
}
