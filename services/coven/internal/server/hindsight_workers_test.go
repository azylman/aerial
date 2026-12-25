package server

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/prometheus/client_golang/prometheus"
	restate "github.com/restatedev/sdk-go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/pkg/pubsubtest"
	"github.com/azylman/aerial/pkg/restatetest"
	"github.com/azylman/aerial/services/coven/internal/config"
	"github.com/azylman/aerial/services/coven/internal/store"
)

func TestResolveHindsightBank(t *testing.T) {
	t.Parallel()
	cfg := config.HindsightConfig{
		BankID:                "aerial-personal",
		EngineeringBankID:     "aerial-eng",
		EngineeringChannelIDs: []string{"111", "222"},
	}
	tests := []struct {
		name       string
		cfg        config.HindsightConfig
		channelID  string
		threadID   string
		wantBank   string
		wantDomain string
	}{
		{name: "matches parent channel id", cfg: cfg, channelID: "111", threadID: "999", wantBank: "aerial-eng", wantDomain: "engineering"},
		{name: "matches thread id", cfg: cfg, channelID: "888", threadID: "222", wantBank: "aerial-eng", wantDomain: "engineering"},
		{name: "no match defaults to personal", cfg: cfg, channelID: "888", threadID: "999", wantBank: "aerial-personal", wantDomain: "personal"},
		{
			name: "empty engineering bank falls back to bank id",
			cfg: config.HindsightConfig{
				BankID:                "aerial-personal",
				EngineeringChannelIDs: []string{"111"},
			},
			channelID:  "111",
			wantBank:   "aerial-personal",
			wantDomain: "engineering",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotBank, gotDomain := resolveHindsightBank(tc.cfg, tc.channelID, tc.threadID)
			assert.Equal(t, tc.wantBank, gotBank)
			assert.Equal(t, tc.wantDomain, gotDomain)
		})
	}
}

func TestNewRestateServer_HindsightBindings(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		retain       *HindsightRetainService
		thread       *HindsightThread
		ingest       *HindsightIngest
		backfill     *HindsightBackfill
		wantRetain   bool
		wantThread   bool
		wantIngest   bool
		wantBackfill bool
	}{
		{name: "none bound"},
		{name: "all bound", retain: NewHindsightRetainService(nil), thread: NewHindsightThread(nil), ingest: NewHindsightIngest(nil), backfill: NewHindsightBackfill(nil), wantRetain: true, wantThread: true, wantIngest: true, wantBackfill: true},
	}
	type serviceManifest struct {
		Name                     string `json:"name"`
		RetryPolicyOnMaxAttempts string `json:"retryPolicyOnMaxAttempts"`
		InactivityTimeout        int64  `json:"inactivityTimeout"`
		AbortTimeout             int64  `json:"abortTimeout"`
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := NewRestateServer(nil, nil, nil, nil, nil, tc.retain, tc.thread, tc.ingest, tc.backfill)
			h, err := srv.Handler()
			require.NoError(t, err)
			req := httptest.NewRequest(http.MethodGet, "/discover", http.NoBody)
			req.Header.Set("Accept", "application/vnd.restate.endpointmanifest.v4+json")
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)
			require.Equal(t, http.StatusOK, rr.Code)
			var manifest struct {
				Services []serviceManifest `json:"services"`
			}
			require.NoError(t, json.Unmarshal(rr.Body.Bytes(), &manifest))
			byName := make(map[string]serviceManifest, len(manifest.Services))
			for _, s := range manifest.Services {
				byName[s.Name] = s
			}
			assert.Equal(t, tc.wantRetain, byName["HindsightRetainService"].Name != "")
			assert.Equal(t, tc.wantThread, byName["HindsightThread"].Name != "")
			assert.Equal(t, tc.wantIngest, byName["HindsightIngest"].Name != "")
			assert.Equal(t, tc.wantBackfill, byName["HindsightBackfill"].Name != "")
			if tc.wantRetain {
				assert.Empty(t, byName["HindsightRetainService"].RetryPolicyOnMaxAttempts)
			}
			if tc.wantThread {
				assert.Equal(t, int64(600000), byName["HindsightThread"].InactivityTimeout)
			}
			if tc.wantIngest {
				assert.Equal(t, int64(3600000), byName["HindsightIngest"].InactivityTimeout)
			}
			if tc.wantBackfill {
				assert.Equal(t, int64(3600000), byName["HindsightBackfill"].InactivityTimeout)
				assert.Equal(t, int64(3600000), byName["HindsightBackfill"].AbortTimeout)
			}
		})
	}
}

func TestHindsightHelpers_Fallbacks(t *testing.T) {
	t.Parallel()
	assert.Equal(t, hindsightSourceDiscord, hindsightSourceOrDefault("  "))
	assert.Equal(t, "email", hindsightSourceOrDefault(" EMAIL "))

	assert.Equal(t, "doc-1", hindsightRetainKeyBase(HindsightRetainRequest{DocumentID: "doc-1"}))
	assert.Equal(t, "item-doc", hindsightRetainKeyBase(HindsightRetainRequest{Items: []HindsightRetainItem{{DocumentID: "item-doc"}}}))
	assert.Equal(t, "batch", hindsightRetainKeyBase(HindsightRetainRequest{}))

	assert.Equal(t, "", firstNonEmptyChannelID([]store.Message{{ChannelID: "  "}}))

	emptyBatch := buildHindsightDiscordBatch(hindsightResolvedConfig{HindsightConfig: config.HindsightConfig{}}, "aerial", "th-1", nil, 50)
	assert.True(t, emptyBatch.Enabled)
	assert.Empty(t, emptyBatch.RetainReq.Items)

	noChanBatch := buildHindsightDiscordBatch(hindsightResolvedConfig{BankID: "b1"}, "aerial", "th-9", []store.Message{{RowID: 1, Content: "hi", ResponseText: "ok"}}, 1)
	assert.True(t, noChanBatch.HasMore)
	assert.Equal(t, []string{"source:discord", "channel:th-9", "domain:personal"}, noChanBatch.RetainReq.Items[0].Tags)
}

func TestFetchHindsightEmailRetain_SkipCases(t *testing.T) {
	t.Parallel()
	client := &stubHindsightEmailClient{
		threads: map[string]*EmailThread{
			"empty": {ThreadID: "empty"},
			"sent":  {ThreadID: "sent", Messages: []EmailThreadMessage{{From: "me@example.com", To: "news@blocked.com", Body: "x"}}},
			"inb":   {ThreadID: "inb", Messages: []EmailThreadMessage{{From: "noreply@blocked.com", Body: "x"}}},
		},
	}
	emCfg := config.EmailIngestionConfig{
		UserEmail:           "me@example.com",
		ExcludedSentDomains: []string{"blocked.com"},
		BlockedDomains:      []string{"blocked.com"},
	}
	tests := []struct {
		name        string
		cand        EmailCandidate
		wantSkipped bool
	}{
		{name: "empty thread skipped", cand: EmailCandidate{ThreadID: "empty"}, wantSkipped: true},
		{name: "excluded sent domain skipped", cand: EmailCandidate{ThreadID: "sent", IsSent: true}, wantSkipped: true},
		{name: "blocked inbound sender skipped", cand: EmailCandidate{ThreadID: "inb", IsSent: false}, wantSkipped: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := fetchHindsightEmailRetain(t.Context(), client, emCfg, hindsightResolvedConfig{HindsightConfig: config.HindsightConfig{}}, tc.cand)
			assert.False(t, got.Failed)
			assert.Equal(t, tc.wantSkipped, got.Skipped)
		})
	}
}

func TestHindsightRetainService_EmptyItemsNoOp(t *testing.T) {
	t.Parallel()
	hSvc := restatetest.NewObjectHarness(t, "svc")
	require.NoError(t, NewHindsightRetainService(NewWorker(WorkerConfig{})).Retain(hSvc.ObjCtx, HindsightRetainRequest{}))
	assert.False(t, hSvc.Ran())
	assert.Empty(t, hSvc.Sends())
}

func TestHindsightThread_HasMoreAndDBError(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	now := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	for i := 1; i <= hindsightDefaultTurnBatchLimit; i++ {
		execSQL(t, db, `INSERT INTO messages (id, row_id, agent, thread_id, channel_id, content, response_text, status, is_admin, created_at, updated_at)
VALUES ($1, $2, 'aerial', 'th-many', 'ch-1', 'q', 'a', 'COMPLETED', true, $3, $3)`, "hm-"+string(rune('a'+(i%26)))+now.Format("150405")+strings.Repeat("x", i%3)+string(rune('0'+(i/10)))+string(rune('0'+(i%10))), i, now.Add(time.Duration(i)*time.Second))
	}
	wMany := NewWorker(WorkerConfig{
		Store:     store.NewSQLStore(db),
		Stack:     "aerial",
		Hindsight: config.HindsightConfig{Enabled: true, URL: "http://hindsight.test:8888", BankID: "b1"},
	})
	hMany := restatetest.NewObjectHarness(t, "aerial/th-many")
	require.NoError(t, NewHindsightThread(wMany).Extract(hMany.ObjCtx, ExtractJobRequest{ThreadID: "th-many"}))
	require.Len(t, hMany.Sends(), 2)
	assert.Equal(t, hindsightThreadObjectName, hMany.Sends()[1].Service)
	assert.Equal(t, "Extract", hMany.Sends()[1].Method)

	execSQL(t, db, sabotageTurnReads)
	hErr := restatetest.NewObjectHarness(t, "aerial/th-many")
	require.Error(t, NewHindsightThread(wMany).Extract(hErr.ObjCtx, ExtractJobRequest{ThreadID: "th-many"}))
}

func TestReloadableHindsightConfig(t *testing.T) {
	t.Parallel()
	cfgPath := filepath.Join(t.TempDir(), "coven.yaml")
	initial := config.HindsightConfig{
		Enabled:         true,
		URL:             "http://h1:8888",
		BankID:          "b1",
		IntervalMinutes: 60,
		TimeoutSeconds:  120,
		MaxConcurrency:  config.DefaultHindsightMaxConcurrency,
	}
	r := newReloadableHindsightConfig(cfgPath, initial, nil, nil)

	// Missing file retains LKGC.
	assert.Equal(t, initial, r.Reload())

	// Malformed YAML retains LKGC.
	require.NoError(t, os.WriteFile(cfgPath, []byte("hindsight: [invalid"), 0o644))
	assert.Equal(t, initial, r.Reload())

	// Enabled without bank_id retains LKGC.
	require.NoError(t, os.WriteFile(cfgPath, []byte("hindsight:\n  enabled: true\n  url: http://h2:8888\n"), 0o644))
	assert.Equal(t, initial, r.Reload())

	// Valid reload updates snapshot.
	require.NoError(t, os.WriteFile(cfgPath, []byte("hindsight:\n  enabled: true\n  url: 'http://h2:8888/'\n  bank_id: 'b2'\n  default_user_name: '  Casey  '\n  assistant_name: '  Aria  '\n  interval_minutes: 15\n  timeout_seconds: 30\n  max_concurrency: 16\n  min_score: 0.72\n"), 0o644))
	got := r.Reload()
	assert.Equal(t, "http://h2:8888", got.URL)
	assert.Equal(t, "b2", got.BankID)
	assert.Equal(t, "Casey", got.DefaultUserName)
	assert.Equal(t, "Aria", got.AssistantName)

	assert.Equal(t, 15, got.IntervalMinutes)
	assert.Equal(t, 30, got.TimeoutSeconds)
	assert.Equal(t, 16, got.MaxConcurrency)
	assert.Equal(t, 0.72, got.MinScore)

	// Negative min_score clamps to 0 on reload.
	require.NoError(t, os.WriteFile(cfgPath, []byte("hindsight:\n  enabled: true\n  url: 'http://h2:8888'\n  bank_id: 'b2'\n  min_score: -0.5\n"), 0o644))
	got = r.Reload()
	assert.Zero(t, got.MinScore)

	// Omitted section resets to disabled defaults.
	require.NoError(t, os.WriteFile(cfgPath, []byte("port: '4008'\n"), 0o644))
	got = r.Reload()
	assert.False(t, got.Enabled)
	assert.Equal(t, config.DefaultHindsightIntervalMinutes, got.IntervalMinutes)
	assert.Equal(t, config.DefaultHindsightTimeoutSeconds, got.TimeoutSeconds)
	assert.Equal(t, config.DefaultHindsightMaxConcurrency, got.MaxConcurrency)
	assert.Zero(t, got.MinScore)
}

type stubHindsightClient struct {
	mu           sync.Mutex
	calls        []HindsightRetainRequest
	results      []HindsightRetainResult
	errs         []error
	recallCalls  []HindsightRecallRequest
	recallResp   HindsightRecallResponse
	recallErr    error
	listCalls    []HindsightListMemoriesRequest
	listResp     HindsightListMemoriesResponse
	listErr      error
	statsResp    HindsightBankStats
	statsCalls   int
	lastBankID   string
	lastListBank string
}

func (s *stubHindsightClient) Retain(_ context.Context, bankID string, req HindsightRetainRequest) (HindsightRetainResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	req.BankID = bankID
	s.calls = append(s.calls, req)
	idx := len(s.calls) - 1
	var res HindsightRetainResult
	var err error
	if idx < len(s.results) {
		res = s.results[idx]
	}
	if idx < len(s.errs) {
		err = s.errs[idx]
	}
	return res, err
}

func (s *stubHindsightClient) Recall(_ context.Context, bankID string, req HindsightRecallRequest) (HindsightRecallResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastBankID = bankID
	s.recallCalls = append(s.recallCalls, req)
	return s.recallResp, s.recallErr
}

func (s *stubHindsightClient) ListMemories(_ context.Context, bankID string, req HindsightListMemoriesRequest) (HindsightListMemoriesResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastListBank = bankID
	s.listCalls = append(s.listCalls, req)
	return s.listResp, s.listErr
}

func (s *stubHindsightClient) Stats(_ context.Context, bankID string) (HindsightBankStats, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.statsCalls++
	s.lastBankID = bankID
	return s.statsResp, nil
}

func gatheredCounterValue(t *testing.T, name string, wantLabels map[string]string) float64 {
	t.Helper()
	families, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)
	for _, mf := range families {
		if mf.GetName() != name {
			continue
		}
		for _, m := range mf.GetMetric() {
			matched := true
			for k, v := range wantLabels {
				found := false
				for _, lp := range m.GetLabel() {
					if lp.GetName() == k && lp.GetValue() == v {
						found = true
						break
					}
				}
				if !found {
					matched = false
					break
				}
			}
			if matched {
				return m.GetCounter().GetValue()
			}
		}
	}
	return 0
}

func TestHindsightRateLimitBackoff(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		retryAfter time.Duration
		attempt    int
		want       time.Duration
	}{
		{name: "zero retry after attempt 0 uses default", retryAfter: 0, attempt: 0, want: 30 * time.Second},
		{name: "negative attempt treated as 0", retryAfter: 12 * time.Second, attempt: -2, want: 12 * time.Second},
		{name: "attempt 1 doubles base", retryAfter: 12 * time.Second, attempt: 1, want: 24 * time.Second},
		{name: "attempt 2 quadruples base", retryAfter: 30 * time.Second, attempt: 2, want: 120 * time.Second},
		{name: "attempt 3 multiplies by 8", retryAfter: 30 * time.Second, attempt: 3, want: 240 * time.Second},
		{name: "attempt 4 caps at 5 minutes", retryAfter: 30 * time.Second, attempt: 4, want: 5 * time.Minute},
		{name: "large attempt caps without overflow", retryAfter: 30 * time.Second, attempt: 100, want: 5 * time.Minute},
		{name: "retry after above cap clamps to 5 minutes", retryAfter: 10 * time.Minute, attempt: 0, want: 5 * time.Minute},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, hindsightRateLimitBackoff(tc.retryAfter, tc.attempt))
		})
	}
}

func TestHindsightRetainService_Retain(t *testing.T) {
	// Not t.Parallel(): subtests assert exact deltas on the process-global coven_hindsight_retain_total counter.
	baseReq := HindsightRetainRequest{
		BaseURL:        "http://hindsight.test:8888",
		BankID:         "aerial-personal",
		Source:         "discord",
		DocumentID:     "discord:aerial:th-1:1-2",
		SendKeyBase:    "discord:aerial:th-1:1-2",
		IdempotencyKey: "discord:aerial:th-1:1-2",
		Items:          []HindsightRetainItem{{Content: "hello", DocumentID: "discord:aerial:th-1:1-2"}},
	}

	tests := []struct {
		name                   string
		attemptIn              int
		upstreamAttemptIn      int
		result                 HindsightRetainResult
		callErr                error
		wantStatus             string
		wantTermCode           int
		wantRetryErr           bool
		wantBaseDelay          time.Duration
		wantJitterBound        time.Duration
		wantAttemptOut         int
		wantUpstreamAttemptOut int
		wantSendKey            string
	}{
		{name: "200 ok records success", result: HindsightRetainResult{Kind: HindsightRetainOK, StatusCode: 200, DurationMs: 25}, wantStatus: statusSuccess},
		{name: "429 attempt 0 schedules jittered delayed retry", attemptIn: 0, upstreamAttemptIn: 0, result: HindsightRetainResult{Kind: HindsightRetainRateLimited, StatusCode: 429, RetryAfter: 12 * time.Second}, wantStatus: hindsightStatusRateLimited, wantBaseDelay: 12 * time.Second, wantJitterBound: maxHindsightRetryJitter, wantAttemptOut: 1, wantUpstreamAttemptOut: 1, wantSendKey: "hindsight:retain:discord:aerial:th-1:1-2:a1"},
		{name: "429 after local saturations starts at base upstream backoff", attemptIn: 6, upstreamAttemptIn: 0, result: HindsightRetainResult{Kind: HindsightRetainRateLimited, StatusCode: 429, RetryAfter: 12 * time.Second}, wantStatus: hindsightStatusRateLimited, wantBaseDelay: 12 * time.Second, wantJitterBound: maxHindsightRetryJitter, wantAttemptOut: 7, wantUpstreamAttemptOut: 1, wantSendKey: "hindsight:retain:discord:aerial:th-1:1-2:a7"},
		{name: "503 upstream attempt 2 doubles backoff with jitter", attemptIn: 2, upstreamAttemptIn: 2, result: HindsightRetainResult{Kind: HindsightRetainRateLimited, StatusCode: 503, RetryAfter: 30 * time.Second}, wantStatus: hindsightStatusRateLimited, wantBaseDelay: 120 * time.Second, wantJitterBound: maxHindsightRetryJitter, wantAttemptOut: 3, wantUpstreamAttemptOut: 3, wantSendKey: "hindsight:retain:discord:aerial:th-1:1-2:a3"},
		{name: "503 upstream attempt 5 caps backoff at 5m plus jitter", attemptIn: 5, upstreamAttemptIn: 5, result: HindsightRetainResult{Kind: HindsightRetainRateLimited, StatusCode: 503, RetryAfter: 30 * time.Second}, wantStatus: hindsightStatusRateLimited, wantBaseDelay: 5 * time.Minute, wantJitterBound: maxHindsightRetryJitter, wantAttemptOut: 6, wantUpstreamAttemptOut: 6, wantSendKey: "hindsight:retain:discord:aerial:th-1:1-2:a6"},
		{name: "local saturation keeps short delay and wide jitter without escalating upstream attempt", attemptIn: 5, upstreamAttemptIn: 1, result: HindsightRetainResult{Kind: HindsightRetainRateLimited, LocalSaturated: true, RetryAfter: defaultHindsightLocalSaturatedDelay, Message: "local hindsight retain concurrency limit reached"}, wantStatus: hindsightStatusRateLimited, wantBaseDelay: defaultHindsightLocalSaturatedDelay, wantJitterBound: maxHindsightLocalSaturatedJitter, wantAttemptOut: 6, wantUpstreamAttemptOut: 1, wantSendKey: "hindsight:retain:discord:aerial:th-1:1-2:a6"},
		{name: "400 returns terminal 400", result: HindsightRetainResult{Kind: HindsightRetainTerminal, StatusCode: 400}, callErr: errors.New("bad"), wantStatus: hindsightStatusTerminalError, wantTermCode: http.StatusBadRequest},
		{name: "409 remapped to terminal 412", result: HindsightRetainResult{Kind: HindsightRetainTerminal, StatusCode: 409}, callErr: errors.New("conflict"), wantStatus: hindsightStatusTerminalError, wantTermCode: http.StatusPreconditionFailed},
		{name: "502 returns retryable error", result: HindsightRetainResult{Kind: HindsightRetainRetryable, StatusCode: 502}, callErr: errors.New("down"), wantStatus: hindsightStatusRetryableError, wantRetryErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			before := gatheredCounterValue(t, "coven_hindsight_retain_total", map[string]string{"source": "discord", "status": tc.wantStatus})
			stub := &stubHindsightClient{
				results: []HindsightRetainResult{tc.result},
				errs:    []error{tc.callErr},
			}
			worker := NewWorker(WorkerConfig{
				HindsightClient: stub,
				Hindsight:       config.HindsightConfig{Enabled: true, URL: "http://hindsight.test:8888", BankID: "aerial-personal"},
			})
			svc := NewHindsightRetainService(worker)
			h := restatetest.NewObjectHarness(t, "svc")
			var expectedJitter time.Duration
			if tc.wantJitterBound > 0 {
				expectedJitter = time.Duration(rand.New(rand.NewPCG(7, 42)).Int64N(int64(tc.wantJitterBound)))
			}
			h.Context.On("RandInstance").Return(rand.New(rand.NewPCG(7, 42))).Maybe()

			req := baseReq
			req.Attempt = tc.attemptIn
			req.UpstreamAttempt = tc.upstreamAttemptIn
			err := svc.Retain(h.ObjCtx, req)

			after := gatheredCounterValue(t, "coven_hindsight_retain_total", map[string]string{"source": "discord", "status": tc.wantStatus})
			assert.Equal(t, before+1, after)
			assert.False(t, h.HasRetryCap(), "HindsightRetainService must not set custom retry caps")

			switch {
			case tc.wantTermCode > 0:
				require.Error(t, err)
				assert.Equal(t, tc.wantTermCode, restatetest.TerminalCode(err))
				assert.Empty(t, h.Sends())
			case tc.wantRetryErr:
				require.Error(t, err)
				assert.Equal(t, 0, restatetest.TerminalCode(err))
				assert.Empty(t, h.Sends())
			default:
				require.NoError(t, err)
				if tc.wantBaseDelay > 0 {
					sends := h.Sends()
					require.Len(t, sends, 1)
					assert.Equal(t, hindsightRetainServiceName, sends[0].Service)
					assert.Equal(t, "Retain", sends[0].Method)
					assert.True(t, sends[0].Delayed)
					gotReq, ok := sends[0].Input.(HindsightRetainRequest)
					require.True(t, ok)
					assert.Equal(t, tc.wantAttemptOut, gotReq.Attempt)
					assert.Equal(t, tc.wantUpstreamAttemptOut, gotReq.UpstreamAttempt)
					assert.Equal(t, baseReq.IdempotencyKey, gotReq.IdempotencyKey)
					assert.Equal(t, restate.WithDelay(tc.wantBaseDelay+expectedJitter), sends[0].Options[0])
					assert.Equal(t, restate.WithIdempotencyKey(tc.wantSendKey), sends[0].Options[1])
				} else {
					assert.Empty(t, h.Sends())
				}
			}
		})
	}
}

func TestHindsightThread_Extract(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	at1 := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	at2 := at1.Add(10 * time.Second)
	execSQL(t, db, `INSERT INTO messages (id, row_id, agent, thread_id, channel_id, content, response_text, status, is_admin, created_at, updated_at)
VALUES ('m1', 10, 'aerial', 'th-eng', 'ch-eng', 'deploy?', 'done', 'COMPLETED', true, $1, $1),
       ('m2', 12, 'aerial', 'th-eng', 'ch-eng', 'verify?', 'green', 'COMPLETED', true, $2, $2)`, at1, at2)
	// Drop extraction_watermarks to prove HindsightThread never touches it.
	execSQL(t, db, sabotageWatermarks)

	worker := NewWorker(WorkerConfig{
		Store: store.NewSQLStore(db),
		Stack: "aerial",
		Hindsight: config.HindsightConfig{
			Enabled:               true,
			URL:                   "http://hindsight.test:8888",
			BankID:                "aerial-personal",
			EngineeringBankID:     "aerial-eng",
			EngineeringChannelIDs: []string{"ch-eng"},
			DefaultUserName:       "Casey",
			AssistantName:         "Aria",
		},
	})
	thread := NewHindsightThread(worker)
	h := restatetest.NewObjectHarness(t, "aerial/th-eng")

	require.NoError(t, thread.Extract(h.ObjCtx, ExtractJobRequest{ThreadID: "th-eng", Agent: "aerial"}))
	wm, ok := h.State(hindsightWatermarkStateKey)
	require.True(t, ok)
	assert.Equal(t, int64(12), wm)

	sends := h.Sends()
	require.Len(t, sends, 1)
	assert.Equal(t, hindsightRetainServiceName, sends[0].Service)
	assert.Equal(t, "Retain", sends[0].Method)
	gotReq, ok := sends[0].Input.(HindsightRetainRequest)
	require.True(t, ok)
	assert.Equal(t, "aerial-eng", gotReq.BankID)
	assert.Equal(t, "discord", gotReq.Source)
	assert.Equal(t, "discord:aerial:th-eng:10-12", gotReq.DocumentID)
	require.Len(t, gotReq.Items, 1)
	assert.Equal(t, []string{"source:discord", "channel:ch-eng", "domain:engineering"}, gotReq.Items[0].Tags)
	assert.Equal(t, at2.Format(time.RFC3339), gotReq.Items[0].Timestamp)
	assert.Contains(t, gotReq.Items[0].Content, "Casey: deploy?\nAria: done")
	assert.Contains(t, gotReq.Items[0].Content, "Casey: verify?\nAria: green")
	assert.Equal(t, restate.WithIdempotencyKey("hindsight:retain:discord:aerial:th-eng:10-12:a0"), sends[0].Options[0])
}

func TestHindsightThread_EmptyAndDisabled(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	at := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	execSQL(t, db, `INSERT INTO messages (id, row_id, agent, thread_id, channel_id, content, response_text, status, is_admin, created_at, updated_at)
VALUES ('d1', 10, 'aerial', 'th-1', 'ch-1', 'hello', 'world', 'COMPLETED', true, $1, $1)`, at)

	// Empty thread ID with enabled config must return before running the load step.
	enabledWorker := NewWorker(WorkerConfig{
		Store:     store.NewSQLStore(db),
		Stack:     "aerial",
		Hindsight: config.HindsightConfig{Enabled: true, URL: "http://hindsight.test:8888", BankID: "aerial-personal"},
	})
	hEmpty := restatetest.NewObjectHarness(t, "aerial/")
	require.NoError(t, NewHindsightThread(enabledWorker).Extract(hEmpty.ObjCtx, ExtractJobRequest{}))
	assert.False(t, hEmpty.Ran(), "empty thread ID must not run the load step")
	assert.Empty(t, hEmpty.Sends())

	// Valid URL, BankID, and seeded completed turn with Enabled: false proves the Enabled gate alone stops retention.
	disabledWorker := NewWorker(WorkerConfig{
		Store:     store.NewSQLStore(db),
		Stack:     "aerial",
		Hindsight: config.HindsightConfig{Enabled: false, URL: "http://hindsight.test:8888", BankID: "aerial-personal"},
	})
	hDisabled := restatetest.NewObjectHarness(t, "aerial/th-1")
	require.NoError(t, NewHindsightThread(disabledWorker).Extract(hDisabled.ObjCtx, ExtractJobRequest{ThreadID: "th-1"}))
	assert.Empty(t, hDisabled.Sends())
	_, wmSet := hDisabled.State(hindsightWatermarkStateKey)
	assert.False(t, wmSet, "disabled thread extract must leave watermark unset")
}

type stubHindsightEmailClient struct {
	headers []EmailMessageHeader
	threads map[string]*EmailThread
	errIDs  map[string]error
}

func (s *stubHindsightEmailClient) SearchMessages(_ context.Context, _, query string, _ int, _ string) ([]EmailMessageHeader, string, error) {
	if strings.Contains(query, "in:sent") {
		return s.headers, "", nil
	}
	return nil, "", nil
}

func (s *stubHindsightEmailClient) GetThreadContent(_ context.Context, _, threadID string) (*EmailThread, error) {
	if err := s.errIDs[threadID]; err != nil {
		return nil, err
	}
	return s.threads[threadID], nil
}

func (*stubHindsightEmailClient) Close() error { return nil }

type stubHindsightCalendarClient struct {
	events []CalendarEvent
}

func (s *stubHindsightCalendarClient) ListEvents(_ context.Context, _, _ string, singleEvents bool, _, _ string, _ int, _ string) ([]CalendarEvent, string, string, error) {
	if singleEvents {
		return s.events, "", "", nil
	}
	return nil, "", "", nil
}

func (*stubHindsightCalendarClient) Close() error { return nil }

func TestHindsightIngest_ArmAndRun(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	// Drop extraction_watermarks to prove HindsightIngest never touches it.
	execSQL(t, db, sabotageWatermarks)
	seedConvMsgs(t, db,
		testConvMsg{id: "hi-old", rowID: 5, threadID: "th-old", channelID: "ch-gen", authorID: "u-old", authorName: "old", content: "ancient", age: 48 * time.Hour},
		testConvMsg{id: "hi-10", rowID: 10, threadID: "th-conv", channelID: "ch-eng", channelName: "ops", threadName: "Rollout", authorID: "u-alex", authorName: "alex", authorGlobalName: "Alex", isAdmin: true, content: "shipping now", age: time.Hour},
		testConvMsg{id: "hi-11", rowID: 11, threadID: "th-conv", channelID: "ch-eng", channelName: "ops", threadName: "Rollout", authorID: "u-sam", authorName: "sam", authorGlobalName: "Sam", isAdmin: false, replyAuthor: "Alex", content: "watching logs", age: 30 * time.Minute},
	)

	eventDate := time.Date(2026, 3, 4, 15, 0, 0, 0, time.UTC)
	emailClient := &stubHindsightEmailClient{
		headers: []EmailMessageHeader{
			{MessageID: "msg-1", ThreadID: "em-1", Subject: "Piano", From: "user@example.com", Date: eventDate},
			{MessageID: "msg-2", ThreadID: "em-fail", Subject: "Broken", From: "user@example.com", Date: eventDate},
		},
		threads: map[string]*EmailThread{
			"em-1": {ThreadID: "em-1", Subject: "Piano", Messages: []EmailThreadMessage{{From: "user@example.com", Body: "Lessons on Tuesday"}}},
		},
		errIDs: map[string]error{"em-fail": errors.New("temporary gmail error")},
	}
	calClient := &stubHindsightCalendarClient{
		events: []CalendarEvent{
			{ID: "ev-1", CalendarID: "primary", Summary: "Dinner", Start: "2026-03-04T18:00:00Z", End: "2026-03-04T19:00:00Z"},
			{ID: "ev-cancel", CalendarID: "primary", Summary: "Cancelled", Status: "cancelled"},
		},
	}
	worker := NewWorker(WorkerConfig{
		Store:                  store.NewSQLStore(db),
		Stack:                  "aerial",
		EmailClient:            emailClient,
		CalendarClient:         calClient,
		EmailIngestion:         config.EmailIngestionConfig{Enabled: true, UserEmail: "user@example.com", LookbackDays: 2, MaxThreadsPerRun: 10},
		CalendarIngestion:      config.CalendarIngestionConfig{Enabled: true, UserEmail: "user@example.com", CalendarIDs: []string{"primary"}, LookbackDays: 2, LookaheadDays: 2, MaxEventsPerRun: 10},
		RelationshipExtraction: config.RelationshipExtractionConfig{Enabled: false, InitialLookbackHours: 24},
		Hindsight: config.HindsightConfig{
			Enabled:               true,
			URL:                   "http://hindsight.test:8888",
			BankID:                "aerial-personal",
			EngineeringBankID:     "aerial-eng",
			EngineeringChannelIDs: []string{"ch-eng"},
			EmailEnabled:          true,
			CalendarEnabled:       true,
			IntervalMinutes:       30,
		},
	})
	ingest := NewHindsightIngest(worker)

	// Arm stores due token and triggers immediate Run.
	hArm := restatetest.NewObjectHarness(t, "aerial")
	require.NoError(t, ingest.Arm(hArm.ObjCtx, struct{}{}))
	dueVal, ok := hArm.State(hindsightIngestDueStateKey)
	require.True(t, ok)
	due, ok := dueVal.(int64)
	require.True(t, ok)
	require.Len(t, hArm.Sends(), 1)
	assert.Equal(t, hindsightIngestObjectName, hArm.Sends()[0].Service)
	assert.Equal(t, "Run", hArm.Sends()[0].Method)

	// Stale due token no-ops.
	hStale := restatetest.NewObjectHarness(t, "aerial", restatetest.WithInitialState(hindsightIngestDueStateKey, due))
	require.NoError(t, ingest.Run(hStale.ObjCtx, HindsightIngestRunRequest{Due: due - 1}))
	assert.Empty(t, hStale.Sends())

	// Matching due token fans out email + calendar + all-participant conversation retains and reschedules.
	hRun := restatetest.NewObjectHarness(t, "aerial", restatetest.WithInitialState(hindsightIngestDueStateKey, due))
	require.NoError(t, ingest.Run(hRun.ObjCtx, HindsightIngestRunRequest{Due: due}))

	sends := hRun.Sends()
	require.Len(t, sends, 4)

	emailReq, ok := sends[0].Input.(HindsightRetainRequest)
	require.True(t, ok)
	assert.Equal(t, "email", emailReq.Source)
	assert.Equal(t, "email:em-1", emailReq.DocumentID)
	assert.Equal(t, restate.WithIdempotencyKey("hindsight:retain:email:em-1:msg-1:a0"), sends[0].Options[0])

	calReq, ok := sends[1].Input.(HindsightRetainRequest)
	require.True(t, ok)
	assert.Equal(t, "calendar", calReq.Source)
	assert.Equal(t, "calendar:primary:ev-1", calReq.DocumentID)
	assert.Equal(t, restate.WithIdempotencyKey("hindsight:retain:calendar:primary:ev-1:a0"), sends[1].Options[0])

	convReq, ok := sends[2].Input.(HindsightRetainRequest)
	require.True(t, ok)
	assert.Equal(t, hindsightRetainServiceName, sends[2].Service)
	assert.Equal(t, "Retain", sends[2].Method)
	assert.Equal(t, "discord", convReq.Source)
	assert.Equal(t, "aerial-eng", convReq.BankID)
	assert.Equal(t, "discord:conv:aerial:th-conv:10-11", convReq.DocumentID)
	require.Len(t, convReq.Items, 1)
	assert.Equal(t, "Discord thread th-conv (Rollout) in channel #ops (ch-eng)", convReq.Items[0].Context)
	assert.Equal(t, []string{"source:discord", "channel:ch-eng", "domain:engineering"}, convReq.Items[0].Tags)
	assert.Contains(t, convReq.Items[0].Content, "Alex: shipping now")
	assert.Contains(t, convReq.Items[0].Content, "Sam (replying to Alex): watching logs")
	assert.Equal(t, restate.WithIdempotencyKey("hindsight:retain:discord:conv:aerial:th-conv:10-11:a0"), sends[2].Options[0])

	assert.Equal(t, hindsightIngestObjectName, sends[3].Service)
	assert.Equal(t, "Run", sends[3].Method)
	assert.True(t, sends[3].Delayed)
	assert.Equal(t, restate.WithDelay(30*time.Minute), sends[3].Options[0])

	convWMVal, ok := hRun.State(hindsightConversationWatermarkStateKey)
	require.True(t, ok)
	assert.Equal(t, int64(11), convWMVal)

	emailSeenVal, ok := hRun.State(hindsightEmailSeenStateKey)
	require.True(t, ok)
	emailSeen, ok := emailSeenVal.(map[string]emailIngestedEntry)
	require.True(t, ok)
	assert.Contains(t, emailSeen, "em-1")
	assert.NotContains(t, emailSeen, "em-fail")

	calSeenVal, ok := hRun.State(hindsightCalendarSeenStateKey)
	require.True(t, ok)
	calSeen, ok := calSeenVal.(map[string]int64)
	require.True(t, ok)
	assert.Contains(t, calSeen, "ev-1")
	assert.Contains(t, calSeen, "ev-cancel")
}

func TestHindsightIngest_ConversationIngest(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name               string
		msgs               []testConvMsg
		initialWM          int64
		relCfg             config.RelationshipExtractionConfig
		wantDocs           []string
		wantBanks          []string
		wantTags           [][]string
		wantContentContain []string
		wantWM             int64
	}{
		{
			name: "cold start seeds watermark when no new messages",
			msgs: []testConvMsg{
				{id: "cs-1", rowID: 40, threadID: "th-old", channelID: "ch-gen", authorID: "u-1", authorName: "jordan", content: "old msg", age: 72 * time.Hour},
			},
			relCfg: config.RelationshipExtractionConfig{Enabled: false, InitialLookbackHours: 24},
			wantWM: 40,
		},
		{
			name: "multi speaker attribution and relationship exclusions",
			msgs: []testConvMsg{
				{id: "ex-old", rowID: 5, threadID: "th-old", channelID: "ch-gen", authorID: "u-0", authorName: "old", content: "old", age: 72 * time.Hour},
				{id: "ex-10", rowID: 10, threadID: "th-mix", channelID: "ch-gen", channelName: "general", authorID: "u-admin", authorName: "adminuser", authorGlobalName: "Admin User", isAdmin: true, content: "anyone free?", age: 2 * time.Hour},
				{id: "ex-11", rowID: 11, threadID: "th-mix", channelID: "ch-gen", channelName: "general", authorID: "u-peer", authorName: "peeruser", replyAuthor: "Admin User", content: "yep!", age: 90 * time.Minute},
				{id: "ex-12", rowID: 12, threadID: "th-mix", channelID: "ch-gen", authorID: "u-bot", authorName: "bot", authorBot: true, content: "bot noise", age: 80 * time.Minute},
				{id: "ex-13", rowID: 13, threadID: "th-muted", channelID: "ch-muted", authorID: "u-peer", authorName: "peeruser", content: "muted channel", age: 70 * time.Minute},
				{id: "ex-14", rowID: 14, threadID: "th-skip", channelID: "ch-gen", authorID: "u-skip", authorName: "skipme", content: "excluded author", age: 60 * time.Minute},
				{id: "ex-15", rowID: 15, threadID: "th-mix", channelID: "ch-gen", authorID: "u-peer", authorName: "peeruser", content: "   ", age: 50 * time.Minute},
				{id: "ex-16", rowID: 16, threadID: "th-eng", channelID: "ch-eng", channelName: "eng", threadName: "Alert", authorID: "u-peer", authorName: "peeruser", content: "cpu spike", age: 40 * time.Minute},
			},
			relCfg: config.RelationshipExtractionConfig{
				Enabled:              false,
				InitialLookbackHours: 24,
				IncludeBotMessages:   false,
				ExcludedChannelIDs:   []string{"ch-muted"},
				ExcludedAuthorIDs:    []string{"u-skip"},
			},
			wantDocs:  []string{"discord:conv:aerial:th-mix:10-11", "discord:conv:aerial:th-eng:16-16"},
			wantBanks: []string{"aerial-personal", "aerial-eng"},
			wantTags: [][]string{
				{"source:discord", "channel:ch-gen", "domain:personal"},
				{"source:discord", "channel:ch-eng", "domain:engineering"},
			},
			wantContentContain: []string{
				"Admin User: anyone free?\n",
				"peeruser (replying to Admin User): yep!",
			},
			wantWM: 16,
		},
		{
			name: "includes bot messages when enabled",
			msgs: []testConvMsg{
				{id: "bot-20", rowID: 20, threadID: "th-bot", channelID: "ch-gen", authorID: "u-bot", authorName: "helperbot", authorBot: true, content: "deploy green", age: time.Hour},
			},
			relCfg:    config.RelationshipExtractionConfig{Enabled: false, InitialLookbackHours: 24, IncludeBotMessages: true},
			wantDocs:  []string{"discord:conv:aerial:th-bot:20-20"},
			wantBanks: []string{"aerial-personal"},
			wantTags:  [][]string{{"source:discord", "channel:ch-gen", "domain:personal"}},
			wantWM:    20,
		},
		{
			name: "blank content and empty thread advance watermark without sending",
			msgs: []testConvMsg{
				{id: "bl-30", rowID: 30, threadID: "th-blank", channelID: "ch-gen", authorID: "u-1", authorName: "a", content: "   ", age: time.Hour},
				{id: "bl-31", rowID: 31, threadID: "   ", channelID: "ch-gen", authorID: "u-1", authorName: "a", content: "orphan", age: time.Hour},
			},
			initialWM: 25,
			relCfg:    config.RelationshipExtractionConfig{Enabled: false, InitialLookbackHours: 24},
			wantWM:    31,
		},
		{
			name: "existing watermark skips cold start seed",
			msgs: []testConvMsg{
				{id: "wm-55", rowID: 55, threadID: "th-old-new", channelID: "ch-gen", authorID: "u-1", authorName: "pat", content: "backlog row", age: 72 * time.Hour},
			},
			initialWM: 50,
			relCfg:    config.RelationshipExtractionConfig{Enabled: false, InitialLookbackHours: 24},
			wantDocs:  []string{"discord:conv:aerial:th-old-new:55-55"},
			wantBanks: []string{"aerial-personal"},
			wantTags:  [][]string{{"source:discord", "channel:ch-gen", "domain:personal"}},
			wantWM:    55,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			db := newTestDB(t)
			execSQL(t, db, sabotageWatermarks)
			seedConvMsgs(t, db, tc.msgs...)

			hCfg := config.HindsightConfig{
				Enabled:               true,
				URL:                   "http://hindsight.test:8888",
				BankID:                "aerial-personal",
				EngineeringBankID:     "aerial-eng",
				EngineeringChannelIDs: []string{"ch-eng"},
				IntervalMinutes:       30,
			}
			worker := NewWorker(WorkerConfig{
				Store:                  store.NewSQLStore(db),
				Stack:                  "aerial",
				Hindsight:              hCfg,
				RelationshipExtraction: tc.relCfg,
			})
			var opts []restatetest.Option
			if tc.initialWM > 0 {
				opts = append(opts, restatetest.WithInitialState(hindsightConversationWatermarkStateKey, tc.initialWM))
			}
			h := restatetest.NewObjectHarness(t, "aerial", opts...)
			snap := hindsightIngestConfigSnapshot{
				Hindsight:     hCfg,
				Relationships: normalizeRelationshipConfig(tc.relCfg),
			}
			require.NoError(t, NewHindsightIngest(worker).runConversationIngest(h.ObjCtx, "aerial", snap))

			wm, ok := h.State(hindsightConversationWatermarkStateKey)
			require.True(t, ok)
			assert.Equal(t, tc.wantWM, wm)

			sends := h.Sends()
			require.Len(t, sends, len(tc.wantDocs))
			for i, wantDoc := range tc.wantDocs {
				assert.Equal(t, hindsightRetainServiceName, sends[i].Service)
				assert.Equal(t, "Retain", sends[i].Method)
				req, ok := sends[i].Input.(HindsightRetainRequest)
				require.True(t, ok)
				assert.Equal(t, wantDoc, req.DocumentID)
				assert.Equal(t, tc.wantBanks[i], req.BankID)
				assert.Equal(t, "discord", req.Source)
				require.Len(t, req.Items, 1)
				assert.Equal(t, tc.wantTags[i], req.Items[0].Tags)
				assert.Equal(t, restate.WithIdempotencyKey("hindsight:retain:"+wantDoc+":a0"), sends[i].Options[0])
				if i == 0 {
					for _, sub := range tc.wantContentContain {
						assert.Contains(t, req.Items[0].Content, sub)
					}
				}
			}
		})
	}
}

func TestHindsightIngest_ConversationIngest_HoldsWatermarkForInFlight(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	execSQL(t, db, sabotageWatermarks)
	now := time.Now().UTC()
	execSQL(t, db, `INSERT INTO messages (id, row_id, agent, thread_id, channel_id, author_id, author_name, content, status, created_at, updated_at)
VALUES ('if-8', 8, 'aerial', 'th-8', 'ch-gen', 'u-1', 'alex', 'before gap', 'COMPLETED', $1, $1),
       ('if-10', 10, 'aerial', 'th-a', 'ch-gen', 'u-1', 'alex', 'long running turn', 'PENDING', $2, $2),
       ('if-11', 11, 'aerial', 'th-b', 'ch-gen', 'u-2', 'sam', 'finished earlier', 'COMPLETED', $3, $3)`,
		now.Add(-10*time.Minute), now.Add(-5*time.Minute), now.Add(-1*time.Minute),
	)

	hCfg := config.HindsightConfig{
		Enabled:         true,
		URL:             "http://hindsight.test:8888",
		BankID:          "aerial-personal",
		IntervalMinutes: 30,
	}
	worker := NewWorker(WorkerConfig{
		Store:     store.NewSQLStore(db),
		Stack:     "aerial",
		Hindsight: hCfg,
	})
	ingest := NewHindsightIngest(worker)
	snap := hindsightIngestConfigSnapshot{
		Hindsight:     hCfg,
		Relationships: normalizeRelationshipConfig(config.RelationshipExtractionConfig{}),
	}

	// Run 1: row 10 is PENDING, so only row 8 is retained and watermark holds at 8.
	h1 := restatetest.NewObjectHarness(t, "aerial", restatetest.WithInitialState(hindsightConversationWatermarkStateKey, int64(5)))
	require.NoError(t, ingest.runConversationIngest(h1.ObjCtx, "aerial", snap))
	wm1, ok := h1.State(hindsightConversationWatermarkStateKey)
	require.True(t, ok)
	assert.Equal(t, int64(8), wm1)
	require.Len(t, h1.Sends(), 1)
	req1, ok := h1.Sends()[0].Input.(HindsightRetainRequest)
	require.True(t, ok)
	assert.Equal(t, "discord:conv:aerial:th-8:8-8", req1.DocumentID)

	// Run 2: row 10 is still PENDING, so bounded query (8, 9] returns nothing and holds at 8.
	h2 := restatetest.NewObjectHarness(t, "aerial", restatetest.WithInitialState(hindsightConversationWatermarkStateKey, int64(8)))
	require.NoError(t, ingest.runConversationIngest(h2.ObjCtx, "aerial", snap))
	assert.Empty(t, h2.Sends())

	// Run 2b: cold start with no seedable history, PENDING row 1, and COMPLETED row 2.
	// Without the maxRowID <= cursor guard, maxRowID=0 would be treated as unbounded and retain row 2.
	dbZero := newTestDB(t)
	execSQL(t, dbZero, sabotageWatermarks)
	execSQL(t, dbZero, `INSERT INTO messages (id, row_id, agent, thread_id, channel_id, author_id, author_name, content, status, created_at, updated_at)
VALUES ('if-z1', 1, 'aerial', 'th-z1', 'ch-gen', 'u-1', 'alex', 'first row pending', 'PENDING', $1, $1),
       ('if-z2', 2, 'aerial', 'th-z2', 'ch-gen', 'u-2', 'sam', 'second row completed', 'COMPLETED', $2, $2)`,
		now.Add(-5*time.Minute), now.Add(-1*time.Minute),
	)
	zeroIngest := NewHindsightIngest(NewWorker(WorkerConfig{
		Store:     store.NewSQLStore(dbZero),
		Stack:     "aerial",
		Hindsight: hCfg,
	}))
	h2b := restatetest.NewObjectHarness(t, "aerial")
	require.NoError(t, zeroIngest.runConversationIngest(h2b.ObjCtx, "aerial", snap))
	assert.Empty(t, h2b.Sends())
	wmZero, ok := h2b.State(hindsightConversationWatermarkStateKey)
	require.True(t, ok)
	assert.Equal(t, int64(0), wmZero)

	// Complete row 10; Run 3 must retain both row 10 and row 11 and advance to 11.
	execSQL(t, db, `UPDATE messages SET status = 'COMPLETED' WHERE id = 'if-10'`)
	h3 := restatetest.NewObjectHarness(t, "aerial", restatetest.WithInitialState(hindsightConversationWatermarkStateKey, int64(8)))
	require.NoError(t, ingest.runConversationIngest(h3.ObjCtx, "aerial", snap))
	wm3, ok := h3.State(hindsightConversationWatermarkStateKey)
	require.True(t, ok)
	assert.Equal(t, int64(11), wm3)
	require.Len(t, h3.Sends(), 2)
	gotDocs := make([]string, 0, len(h3.Sends()))
	for _, s := range h3.Sends() {
		r, isReq := s.Input.(HindsightRetainRequest)
		require.True(t, isReq)
		gotDocs = append(gotDocs, r.DocumentID)
	}
	assert.Equal(t, []string{"discord:conv:aerial:th-a:10-10", "discord:conv:aerial:th-b:11-11"}, gotDocs)

	// Stale PENDING (>2h) and terminal FAILED rows must not stall ingestion of newer COMPLETED rows.
	execSQL(t, db, `INSERT INTO messages (id, row_id, agent, thread_id, channel_id, author_id, author_name, content, status, created_at, updated_at)
VALUES ('if-20', 20, 'aerial', 'th-stale', 'ch-gen', 'u-1', 'alex', 'stuck pending', 'PENDING', $1, $1),
       ('if-21', 21, 'aerial', 'th-fail', 'ch-gen', 'u-1', 'alex', 'failed turn', 'FAILED', $2, $2),
       ('if-22', 22, 'aerial', 'th-ok', 'ch-gen', 'u-2', 'sam', 'after stale and failed', 'COMPLETED', $3, $3)`,
		now.Add(-3*time.Hour), now.Add(-5*time.Minute), now.Add(-1*time.Minute),
	)
	h4 := restatetest.NewObjectHarness(t, "aerial", restatetest.WithInitialState(hindsightConversationWatermarkStateKey, int64(11)))
	require.NoError(t, ingest.runConversationIngest(h4.ObjCtx, "aerial", snap))
	wm4, ok := h4.State(hindsightConversationWatermarkStateKey)
	require.True(t, ok)
	assert.Equal(t, int64(22), wm4)
	require.Len(t, h4.Sends(), 1)
	req4, ok := h4.Sends()[0].Input.(HindsightRetainRequest)
	require.True(t, ok)
	assert.Equal(t, "discord:conv:aerial:th-ok:22-22", req4.DocumentID)
}

func TestHindsightIngest_ConversationIngest_ErrorsAndGuards(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	execSQL(t, db, sabotageMessages)
	hCfg := config.HindsightConfig{
		Enabled: true,
		URL:     "http://hindsight.test:8888",
		BankID:  "aerial-personal",
	}
	worker := NewWorker(WorkerConfig{
		Store:     store.NewSQLStore(db),
		Stack:     "aerial",
		Hindsight: hCfg,
	})
	ingest := NewHindsightIngest(worker)

	// Missing store no-ops cleanly.
	hNoStore := restatetest.NewObjectHarness(t, "aerial")
	require.NoError(t, NewHindsightIngest(NewWorker(WorkerConfig{Hindsight: hCfg})).runConversationIngest(hNoStore.ObjCtx, "aerial", hindsightIngestConfigSnapshot{Hindsight: hCfg}))
	assert.False(t, hNoStore.Ran())

	// Cold-start seed DB error surfaces specifically from seed step as retryable.
	hSeedErr := restatetest.NewObjectHarness(t, "aerial")
	err := ingest.runConversationIngest(hSeedErr.ObjCtx, "aerial", hindsightIngestConfigSnapshot{Hindsight: hCfg})
	require.ErrorContains(t, err, "failed to seed hindsight conversation watermark")
	assert.Equal(t, 0, restatetest.TerminalCode(err))

	// In-flight check DB error with existing watermark surfaces specifically as retryable.
	hInFlightErr := restatetest.NewObjectHarness(t, "aerial", restatetest.WithInitialState(hindsightConversationWatermarkStateKey, int64(10)))
	err = ingest.runConversationIngest(hInFlightErr.ObjCtx, "aerial", hindsightIngestConfigSnapshot{Hindsight: hCfg})
	require.ErrorContains(t, err, "failed to check in-flight hindsight conversation messages")
	assert.Equal(t, 0, restatetest.TerminalCode(err))

	// Drop only content column so in-flight check succeeds and fetch step fails specifically as retryable.
	dbFetch := newTestDB(t)
	execSQL(t, dbFetch, `ALTER TABLE messages DROP COLUMN content`)
	fetchIngest := NewHindsightIngest(NewWorker(WorkerConfig{
		Store:     store.NewSQLStore(dbFetch),
		Stack:     "aerial",
		Hindsight: hCfg,
	}))
	hFetchErr := restatetest.NewObjectHarness(t, "aerial", restatetest.WithInitialState(hindsightConversationWatermarkStateKey, int64(10)))
	err = fetchIngest.runConversationIngest(hFetchErr.ObjCtx, "aerial", hindsightIngestConfigSnapshot{Hindsight: hCfg})
	require.ErrorContains(t, err, "failed to fetch hindsight conversation messages")
	assert.Equal(t, 0, restatetest.TerminalCode(err))
}

func TestHandleCovenExtractJob_HindsightFanOutAndIsolation(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		workerStk string
		role      string
		enabled   bool
		msgData   string
		wantSends []string
	}{
		{
			name:      "enabled matching stack fans out to both",
			workerStk: "aerial",
			enabled:   true,
			msgData:   `{"thread_id":"th-1","agent":"aerial"}`,
			wantSends: []string{
				"/CovenThread/aerial/th-1/Extract/send key=coven:extract:aerial/th-1:msg-1",
				"/HindsightThread/aerial/th-1/Extract/send key=hindsight:extract:aerial/th-1:msg-1",
			},
		},
		{
			name:      "role all still isolates miorine from hindsight fanout",
			workerStk: "aerial",
			role:      "all",
			enabled:   true,
			msgData:   `{"thread_id":"th-2","agent":"miorine"}`,
			wantSends: []string{
				"/CovenThread/miorine/th-2/Extract/send key=coven:extract:miorine/th-2:msg-1",
			},
		},
		{
			name:      "disabled does not fan out",
			workerStk: "aerial",
			enabled:   false,
			msgData:   `{"thread_id":"th-3","agent":"aerial"}`,
			wantSends: []string{
				"/CovenThread/aerial/th-3/Extract/send key=coven:extract:aerial/th-3:msg-1",
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rec := &ingressRecorder{}
			srv := httptest.NewServer(rec)
			defer srv.Close()
			worker := NewWorker(WorkerConfig{
				Stack:             tc.workerStk,
				Role:              tc.role,
				RestateIngressURL: srv.URL,
				HTTPClient:        srv.Client(),
				Hindsight:         config.HindsightConfig{Enabled: tc.enabled, URL: "http://hindsight:8888", BankID: "aerial-personal"},
			})
			msg := &pubsubtest.Message{
				Payload:   []byte(tc.msgData),
				Delivered: 1,
				Hdr:       nats.Header{pubsub.HeaderMsgID: []string{"msg-1"}},
			}
			require.NoError(t, handleCovenExtractJob(t.Context(), msg, worker))
			assert.Equal(t, tc.wantSends, rec.snapshot())
		})
	}
}

func TestHindsightIngest_DisabledSkipsMCPAndReschedules(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	// Drop messages so any DB query while Hindsight is disabled fails the test.
	execSQL(t, db, sabotageMessages)
	emailClient := &stubHindsightEmailClient{
		headers: []EmailMessageHeader{{MessageID: "msg-1", ThreadID: "em-1", Subject: "Should skip"}},
	}
	calClient := &stubHindsightCalendarClient{
		events: []CalendarEvent{{ID: "ev-1", CalendarID: "primary", Summary: "Should skip"}},
	}
	worker := NewWorker(WorkerConfig{
		Store:             store.NewSQLStore(db),
		Stack:             "aerial",
		EmailClient:       emailClient,
		CalendarClient:    calClient,
		EmailIngestion:    config.EmailIngestionConfig{Enabled: true, UserEmail: "user@example.com"},
		CalendarIngestion: config.CalendarIngestionConfig{Enabled: true, UserEmail: "user@example.com", CalendarIDs: []string{"primary"}},
		Hindsight: config.HindsightConfig{
			Enabled:         false,
			URL:             "http://hindsight.test:8888",
			BankID:          "aerial-personal",
			EmailEnabled:    true,
			CalendarEnabled: true,
			IntervalMinutes: 30,
		},
	})
	h := restatetest.NewObjectHarness(t, "aerial", restatetest.WithInitialState(hindsightIngestDueStateKey, int64(42)))
	require.NoError(t, NewHindsightIngest(worker).Run(h.ObjCtx, HindsightIngestRunRequest{Due: 42}))
	sends := h.Sends()
	require.Len(t, sends, 1)
	assert.Equal(t, hindsightIngestObjectName, sends[0].Service)
	assert.Equal(t, "Run", sends[0].Method)
	assert.True(t, sends[0].Delayed)
	assert.Equal(t, restate.WithDelay(30*time.Minute), sends[0].Options[0])
	_, wmSet := h.State(hindsightConversationWatermarkStateKey)
	assert.False(t, wmSet, "disabled ingest must leave conversation watermark unset")
}

func TestResolveHindsightSpeaker(t *testing.T) {
	t.Parallel()
	cfg := hindsightResolvedConfig{
		HindsightConfig: config.HindsightConfig{}, SpeakerAliases: map[string]string{
			"u-123":             "Casey",
			"casey_handle":      "Casey",
			"casey display":     "Casey",
			"casey@example.com": "Casey",
		},
	}
	tests := []struct {
		name       string
		cfg        hindsightResolvedConfig
		fallback   string
		candidates []string
		want       string
	}{
		{name: "empty alias map returns fallback", cfg: hindsightResolvedConfig{HindsightConfig: config.HindsightConfig{}}, fallback: "Fallback", candidates: []string{"u-123"}, want: "Fallback"},
		{name: "matches discord id case-insensitively", cfg: cfg, fallback: "Other", candidates: []string{"  U-123  "}, want: "Casey"},
		{name: "matches username after blank candidate", cfg: cfg, fallback: "Other", candidates: []string{"   ", "CASEY_HANDLE"}, want: "Casey"},
		{name: "matches display name", cfg: cfg, fallback: "Other", candidates: []string{"unknown-id", "unknown-user", "Casey Display"}, want: "Casey"},
		{name: "matches email address", cfg: cfg, fallback: "Other", candidates: []string{"Casey@Example.com"}, want: "Casey"},
		{name: "no match returns fallback", cfg: cfg, fallback: "Original", candidates: []string{"nope-1", "nope-2"}, want: "Original"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, resolveHindsightSpeaker(tc.cfg, tc.fallback, tc.candidates...))
		})
	}
}

func TestCanonicalizeHindsightEmailFrom(t *testing.T) {
	t.Parallel()
	cfg := hindsightResolvedConfig{
		HindsightConfig: config.HindsightConfig{}, SpeakerAliases: map[string]string{
			"casey@example.com": "Casey",
			"jordan display":    "Jordan",
			"malformed sender":  "Sam",
		},
	}
	tests := []struct {
		name string
		from string
		want string
	}{
		{name: "blank returns blank", from: "   ", want: ""},
		{name: "matches bare email", from: "Casey@Example.com", want: "Casey"},
		{name: "matches email in display header", from: "Old Name <casey@example.com>", want: "Casey"},
		{name: "display name does not override unmatched email", from: "Jordan Display <attacker@example.net>", want: "Jordan Display <attacker@example.net>"},
		{name: "display name does not override malformed unmatched email", from: `"Malformed Sender" <broken@example.com`, want: `"Malformed Sender" <broken@example.com`},
		{name: "matches plain display name without email", from: "Jordan Display", want: "Jordan"},
		{name: "unmatched preserves original header", from: "Stranger <stranger@example.com>", want: "Stranger <stranger@example.com>"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, canonicalizeHindsightEmailFrom(cfg, tc.from))
		})
	}
}

func TestNormalizeHindsightTimestamp(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "blank returns empty", raw: "   ", want: ""},
		{name: "strips eri bracketed metadata suffix", raw: " 2026-12-23T15:00:00-08:00 [America/Los_Angeles; weekday: Wednesday] ", want: "2026-12-23T15:00:00-08:00"},
		{name: "strips bracket suffix without leading space", raw: "2026-12-23T15:00:00Z[UTC]", want: "2026-12-23T15:00:00Z"},
		{name: "converts date-only to midnight UTC", raw: "2026-12-23", want: "2026-12-23T00:00:00Z"},
		{name: "strips bracket suffix then converts date-only", raw: "2026-12-23 [weekday: Wednesday]", want: "2026-12-23T00:00:00Z"},
		{name: "preserves valid RFC3339", raw: "2026-12-23T15:00:00Z", want: "2026-12-23T15:00:00Z"},
		{name: "leaves invalid non-date unchanged", raw: "not-a-date", want: "not-a-date"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, normalizeHindsightTimestamp(tc.raw))
		})
	}
}

func TestFormatHindsightDiscordTurns_DefaultLabels(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC)
	turns := []store.Message{
		{Content: "hi", ResponseText: "hello", CreatedAt: at},
		{Content: "status?", ResponseText: "green"},
	}
	defaultOut := formatHindsightDiscordTurns(hindsightResolvedConfig{HindsightConfig: config.HindsightConfig{}}, "", turns)
	assert.Equal(t, "[2026-02-03T04:05:06Z] User: hi\nAssistant: hello\n\nUser: status?\nAssistant: green", defaultOut)
}

func TestFetchHindsightEmailRetain_CanonicalizesFromWithoutMutating(t *testing.T) {
	t.Parallel()
	origThread := &EmailThread{
		ThreadID: "th-canon",
		Subject:  "Weekend Plan",
		Messages: []EmailThreadMessage{
			{From: "Old Handle <casey@example.com>", Body: "Coffee Saturday?"},
			{From: "Jordan Display <jordan-alt@example.com>", Body: "Sounds good"},
		},
	}
	client := &stubHindsightEmailClient{
		threads: map[string]*EmailThread{"th-canon": origThread},
	}
	hCfg := hindsightResolvedConfig{
		Enabled: true,
		URL:     "http://hindsight.test:8888",
		BankID:  "aerial-personal", SpeakerAliases: map[string]string{
			"casey@example.com": "Casey",
			"jordan display":    "Jordan",
		},
	}
	res, err := fetchHindsightEmailRetainWithErr(
		t.Context(),
		client,
		config.EmailIngestionConfig{UserEmail: "owner@example.com"},
		hCfg,
		EmailCandidate{ThreadID: "th-canon", LatestMessageID: "m-2", IsSent: true},
	)
	require.NoError(t, err)
	require.Len(t, res.RetainReq.Items, 1)
	assert.Contains(t, res.RetainReq.Items[0].Content, "From: Casey\n")
	assert.Contains(t, res.RetainReq.Items[0].Content, "From: Jordan Display <jordan-alt@example.com>\n")
	assert.NotContains(t, res.RetainReq.Items[0].Content, "casey@example.com")
	assert.Equal(t, "Old Handle <casey@example.com>", origThread.Messages[0].From)
	assert.Equal(t, "Jordan Display <jordan-alt@example.com>", origThread.Messages[1].From)
}

func TestHindsightIngest_CalendarCanonicalizesAttendeesAndTimestamps(t *testing.T) {
	t.Parallel()
	calClient := &stubHindsightCalendarClient{
		events: []CalendarEvent{
			{
				ID:         "ev-meta",
				CalendarID: "primary",
				Summary:    "Lunch",
				Start:      "2026-12-23T12:30:00-08:00 [America/Los_Angeles; weekday: Wednesday]",
				End:        "2026-12-23T13:30:00-08:00 [America/Los_Angeles; weekday: Wednesday]",
				Organizer:  "owner@example.com",
				Attendees: []CalendarAttendee{
					{Email: "owner@example.com", Status: "accepted"},
					{Email: "jordan@example.com", Status: "accepted"},
					{Email: "stranger@example.com", Status: "accepted"},
				},
			},
			{
				ID:         "ev-allday",
				CalendarID: "primary",
				Summary:    "Holiday",
				Start:      "2026-12-25",
				End:        "2026-12-26",
				Organizer:  "owner@example.com",
			},
		},
	}
	st := store.NewSQLStore(newTestDB(t))
	require.NoError(t, st.UpsertEntityGraph(t.Context(), store.EntityGraphUpdate{
		Entities: []store.EntityUpsertInput{{CanonicalName: "Jordan", Kind: "person", Aliases: []string{"jordan@example.com"}}},
	}))
	worker := NewWorker(WorkerConfig{
		Store:          st,
		CalendarClient: calClient,
		Hindsight: config.HindsightConfig{
			Enabled:         true,
			URL:             "http://hindsight.test:8888",
			BankID:          "aerial-personal",
			CalendarEnabled: true,
		},
	})
	snap := hindsightIngestConfigSnapshot{
		Hindsight: worker.reloadHindsightConfig(),
		Calendar: config.CalendarIngestionConfig{
			Enabled:         true,
			UserEmail:       "owner@example.com",
			CalendarIDs:     []string{"primary"},
			MaxAttendees:    6,
			MaxEventsPerRun: 10,
		},
	}
	h := restatetest.NewObjectHarness(t, "aerial")
	require.NoError(t, NewHindsightIngest(worker).runCalendarIngest(h.ObjCtx, snap))

	sends := h.Sends()
	require.Len(t, sends, 2)

	byDoc := make(map[string]HindsightRetainRequest, len(sends))
	for _, s := range sends {
		req, ok := s.Input.(HindsightRetainRequest)
		require.True(t, ok)
		byDoc[req.DocumentID] = req
	}

	metaReq, ok := byDoc["calendar:primary:ev-meta"]
	require.True(t, ok)
	require.Len(t, metaReq.Items, 1)
	assert.Equal(t, "2026-12-23T12:30:00-08:00", metaReq.Items[0].Timestamp)
	assert.Contains(t, metaReq.Items[0].Content, "Attendees: Jordan, stranger@example.com")
	assert.NotContains(t, metaReq.Items[0].Content, "jordan@example.com")

	allDayReq, ok := byDoc["calendar:primary:ev-allday"]
	require.True(t, ok)
	require.Len(t, allDayReq.Items, 1)
	assert.Equal(t, "2026-12-25T00:00:00Z", allDayReq.Items[0].Timestamp)
}

func TestHindsightIngest_ConversationIngest_SkipsAnsweredAdminTurns(t *testing.T) {
	t.Parallel()
	db := newTestDB(t)
	execSQL(t, db, sabotageWatermarks)
	seedConvMsgs(t, db,
		testConvMsg{id: "sa-10", rowID: 10, threadID: "th-answered-only", channelID: "ch-gen", authorID: "u-admin", authorName: "casey", isAdmin: true, content: "already handled", responseText: "got it", age: time.Hour},
		testConvMsg{id: "sa-11", rowID: 11, threadID: "th-mixed", channelID: "ch-gen", authorID: "u-admin", authorName: "casey", isAdmin: true, content: "answered admin in mixed", responseText: "replied", age: 50 * time.Minute},
		testConvMsg{id: "sa-12", rowID: 12, threadID: "th-mixed", channelID: "ch-gen", authorID: "u-peer", authorName: "sam", isAdmin: false, content: "peer message", responseText: "non-admin echo", age: 40 * time.Minute},
		testConvMsg{id: "sa-13", rowID: 13, threadID: "th-unanswered", channelID: "ch-gen", authorID: "u-admin", authorName: "casey", isAdmin: true, content: "no reply yet", responseText: "", age: 30 * time.Minute},
		testConvMsg{id: "sa-14", rowID: 14, threadID: "th-silent", channelID: "ch-gen", authorID: "u-admin", authorName: "casey", isAdmin: true, content: "silent admin turn", responseText: "[SILENT_TURN]", age: 20 * time.Minute},
	)
	hCfg := hindsightResolvedConfig{
		Enabled: true,
		URL:     "http://hindsight.test:8888",
		BankID:  "aerial-personal", SpeakerAliases: map[string]string{
			"u-admin": "Casey",
			"u-peer":  "Sam",
		},
	}
	worker := NewWorker(WorkerConfig{
		Store:     store.NewSQLStore(db),
		Stack:     "aerial",
		Hindsight: hCfg.HindsightConfig,
	})
	snap := hindsightIngestConfigSnapshot{
		Hindsight:     hCfg.HindsightConfig,
		Relationships: normalizeRelationshipConfig(config.RelationshipExtractionConfig{MaxThreadsPerRun: 10}),
	}
	h := restatetest.NewObjectHarness(t, "aerial", restatetest.WithInitialState(hindsightConversationWatermarkStateKey, int64(5)))
	require.NoError(t, NewHindsightIngest(worker).runConversationIngest(h.ObjCtx, "aerial", snap))

	wm, ok := h.State(hindsightConversationWatermarkStateKey)
	require.True(t, ok)
	assert.Equal(t, int64(14), wm)

	sends := h.Sends()
	require.Len(t, sends, 3)

	gotDocs := make([]string, 0, len(sends))
	for _, s := range sends {
		req, isReq := s.Input.(HindsightRetainRequest)
		require.True(t, isReq)
		gotDocs = append(gotDocs, req.DocumentID)
		assert.NotContains(t, req.Items[0].Content, "already handled")
		assert.NotContains(t, req.Items[0].Content, "answered admin in mixed")
		if req.DocumentID == "discord:conv:aerial:th-mixed:12-12" {
			assert.Contains(t, req.Items[0].Content, "Assistant: non-admin echo")
		}
	}
	assert.Equal(t, []string{
		"discord:conv:aerial:th-mixed:12-12",
		"discord:conv:aerial:th-unanswered:13-13",
		"discord:conv:aerial:th-silent:14-14",
	}, gotDocs)

	// Batch containing only answered admin turns advances watermark with zero sends.
	dbOnly := newTestDB(t)
	execSQL(t, dbOnly, sabotageWatermarks)
	seedConvMsgs(t, dbOnly,
		testConvMsg{id: "only-20", rowID: 20, threadID: "th-only", channelID: "ch-gen", authorID: "u-admin", authorName: "casey", isAdmin: true, content: "handled", responseText: "done", age: time.Hour},
	)
	onlyWorker := NewWorker(WorkerConfig{Store: store.NewSQLStore(dbOnly), Stack: "aerial", Hindsight: hCfg.HindsightConfig})
	hOnly := restatetest.NewObjectHarness(t, "aerial", restatetest.WithInitialState(hindsightConversationWatermarkStateKey, int64(15)))
	require.NoError(t, NewHindsightIngest(onlyWorker).runConversationIngest(hOnly.ObjCtx, "aerial", snap))
	wmOnly, ok := hOnly.State(hindsightConversationWatermarkStateKey)
	require.True(t, ok)
	assert.Equal(t, int64(20), wmOnly)
	assert.Empty(t, hOnly.Sends())

	// Truncation guard: answered admin row after the MaxThreadsPerRun cutoff must not jump watermark over skipped threads.
	dbTrunc := newTestDB(t)
	execSQL(t, dbTrunc, sabotageWatermarks)
	seedConvMsgs(t, dbTrunc,
		testConvMsg{id: "tr-10", rowID: 10, threadID: "th-1", channelID: "ch-gen", authorID: "u-peer", authorName: "sam", content: "first", age: time.Hour},
		testConvMsg{id: "tr-11", rowID: 11, threadID: "th-2", channelID: "ch-gen", authorID: "u-peer", authorName: "sam", content: "second", age: 50 * time.Minute},
		testConvMsg{id: "tr-12", rowID: 12, threadID: "th-3", channelID: "ch-gen", authorID: "u-admin", authorName: "casey", isAdmin: true, content: "after cutoff", responseText: "answered", age: 40 * time.Minute},
	)
	truncWorker := NewWorker(WorkerConfig{Store: store.NewSQLStore(dbTrunc), Stack: "aerial", Hindsight: hCfg.HindsightConfig})
	truncSnap := hindsightIngestConfigSnapshot{
		Hindsight:     hCfg.HindsightConfig,
		Relationships: normalizeRelationshipConfig(config.RelationshipExtractionConfig{MaxThreadsPerRun: 1}),
	}
	hTrunc := restatetest.NewObjectHarness(t, "aerial", restatetest.WithInitialState(hindsightConversationWatermarkStateKey, int64(5)))
	require.NoError(t, NewHindsightIngest(truncWorker).runConversationIngest(hTrunc.ObjCtx, "aerial", truncSnap))
	wmTrunc, ok := hTrunc.State(hindsightConversationWatermarkStateKey)
	require.True(t, ok)
	assert.Equal(t, int64(10), wmTrunc)
}

func TestWithHindsightSpeakerContext(t *testing.T) {
	t.Parallel()
	tests := []struct{ name, user, assistant, base, want string }{
		{"both with base", "Jordan Taylor", "Atlas", "Discord thread th-1 in channel ch-1", "Discord thread th-1 in channel ch-1 — identities: Jordan Taylor (the user), Atlas (the assistant)"},
		{"user only with base", "  Jordan Taylor  ", "   ", "Gmail thread th-2: Schedule", "Gmail thread th-2: Schedule — identities: Jordan Taylor (the user)"},
		{"assistant only with base", "", "  Atlas ", "Google Calendar primary event ev-1", "Google Calendar primary event ev-1 — identities: Atlas (the assistant)"},
		{"both empty preserves base", "", "", "Discord thread th-3 in channel ch-3", "Discord thread th-3 in channel ch-3"},
		{"whitespace only preserves base", "   ", "\t", "Gmail thread th-4: Notes", "Gmail thread th-4: Notes"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, withHindsightSpeakerContext(hindsightResolvedConfig{DefaultUserName: tc.user, AssistantName: tc.assistant}, tc.base))
		})
	}
}

func TestHindsightRetain_SpeakerContextAnchorPropagation(t *testing.T) {
	t.Parallel()
	hCfg := config.HindsightConfig{Enabled: true, URL: "http://hindsight.test:8888", BankID: "aerial-personal", CalendarEnabled: true, DefaultUserName: "Jordan Taylor", AssistantName: "Atlas"}

	dReq := buildHindsightDiscordRetainReq(hindsightResolvedConfig{HindsightConfig: hCfg}, "aerial", "ch-general", "th-discord", "discord:aerial:th-discord:1-2", "Discord thread th-discord in channel ch-general", "Jordan Taylor: hello\nAtlas: hi", time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC))
	require.Len(t, dReq.Items, 1)
	assert.Equal(t, "discord:aerial:th-discord:1-2", dReq.IdempotencyKey)
	assert.Equal(t, "Discord thread th-discord in channel ch-general — identities: Jordan Taylor (the user), Atlas (the assistant)", dReq.Items[0].Context)

	emailClient := &stubHindsightEmailClient{threads: map[string]*EmailThread{"th-email": {ThreadID: "th-email", Subject: "Trip Logistics", Messages: []EmailThreadMessage{{From: "Jordan Taylor <jordan@example.com>", Body: "Confirming flight times"}}}}}
	emailRes, err := fetchHindsightEmailRetainWithErr(t.Context(), emailClient, config.EmailIngestionConfig{UserEmail: "jordan@example.com"}, hindsightResolvedConfig{HindsightConfig: hCfg}, EmailCandidate{ThreadID: "th-email", LatestMessageID: "m-9", IsSent: true})
	require.NoError(t, err)
	require.Len(t, emailRes.RetainReq.Items, 1)
	assert.Equal(t, "email:th-email:m-9", emailRes.RetainReq.IdempotencyKey)
	assert.Equal(t, "Gmail thread th-email: Trip Logistics — identities: Jordan Taylor (the user), Atlas (the assistant)", emailRes.RetainReq.Items[0].Context)

	calClient := &stubHindsightCalendarClient{events: []CalendarEvent{{ID: "ev-anchor", CalendarID: "primary", Summary: "Planning Sync", Start: "2026-12-24T10:00:00-08:00", End: "2026-12-24T10:30:00-08:00", Organizer: "jordan@example.com"}}}
	worker := NewWorker(WorkerConfig{CalendarClient: calClient, Hindsight: hCfg})
	snap := hindsightIngestConfigSnapshot{Hindsight: worker.reloadHindsightConfig(), Calendar: config.CalendarIngestionConfig{Enabled: true, UserEmail: "jordan@example.com", CalendarIDs: []string{"primary"}, MaxAttendees: 6, MaxEventsPerRun: 10}}
	h := restatetest.NewObjectHarness(t, "aerial")
	require.NoError(t, NewHindsightIngest(worker).runCalendarIngest(h.ObjCtx, snap))
	require.Len(t, h.Sends(), 1)
	calReq, ok := h.Sends()[0].Input.(HindsightRetainRequest)
	require.True(t, ok)
	require.Len(t, calReq.Items, 1)
	assert.Equal(t, "calendar:primary:ev-anchor", calReq.IdempotencyKey)
	assert.Equal(t, []string{"source:calendar", "channel:primary", "domain:personal"}, calReq.Items[0].Tags)
	assert.Equal(t, "Google Calendar primary event ev-anchor — identities: Jordan Taylor (the user), Atlas (the assistant)", calReq.Items[0].Context)
}
