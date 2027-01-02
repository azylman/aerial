package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/services/coven/internal/config"
)

func TestParseRetryAfterHeader(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		raw  string
		want time.Duration
	}{
		{name: "empty defaults", raw: "", want: defaultHindsightRateLimitDelay},
		{name: "unparseable defaults", raw: "soon", want: defaultHindsightRateLimitDelay},
		{name: "delta seconds", raw: "45", want: 45 * time.Second},
		{name: "zero delta clamps to 1s", raw: "0", want: time.Second},
		{name: "negative delta clamps to 1s", raw: "-5", want: time.Second},
		{name: "future http date", raw: now.Add(90 * time.Second).Format(http.TimeFormat), want: 90 * time.Second},
		{name: "past http date clamps to 1s", raw: now.Add(-10 * time.Second).Format(http.TimeFormat), want: time.Second},
		{name: "excessive delta clamps to max backoff", raw: "999999", want: maxHindsightRetryBackoff},
		{name: "far future http date clamps to max backoff", raw: now.Add(24 * time.Hour).Format(http.TimeFormat), want: maxHindsightRetryBackoff},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, httpkit.ParseRetryAfter(tc.raw, now, time.Second, maxHindsightRetryBackoff, defaultHindsightRateLimitDelay))
		})
	}
}

func TestHTTPHindsightClient_Retain(t *testing.T) {
	t.Parallel()

	sampleReq := HindsightRetainRequest{
		BankID:         "aerial-personal",
		Source:         "discord",
		IdempotencyKey: "discord:aerial:th-1:1-2",
		Items: []HindsightRetainItem{
			{
				Content:    "User: hi\nAssistant: hello",
				Context:    "Discord thread th-1",
				Timestamp:  "2026-01-02T03:04:05Z",
				DocumentID: "discord:aerial:th-1:1-2",
				Tags:       []string{"source:discord", "channel:ch-1", "domain:personal"},
			},
		},
	}

	tests := []struct {
		name       string
		statusCode int
		retryAfter string
		body       string
		wantKind   HindsightRetainKind
		wantErr    bool
		wantDelay  time.Duration
	}{
		{name: "200 ok", statusCode: http.StatusOK, body: `{"ok":true}`, wantKind: HindsightRetainOK},
		{name: "429 rate limited", statusCode: http.StatusTooManyRequests, retryAfter: "17", body: "slow down", wantKind: HindsightRetainRateLimited, wantDelay: 17 * time.Second},
		{name: "503 rate limited without retry-after", statusCode: http.StatusServiceUnavailable, body: "Server is at capacity for 'retain' (64 concurrent)", wantKind: HindsightRetainRateLimited, wantDelay: defaultHindsightRateLimitDelay},
		{name: "503 rate limited with retry-after", statusCode: http.StatusServiceUnavailable, retryAfter: "23", body: "at capacity", wantKind: HindsightRetainRateLimited, wantDelay: 23 * time.Second},
		{name: "400 terminal", statusCode: http.StatusBadRequest, body: "bad payload", wantKind: HindsightRetainTerminal, wantErr: true},
		{name: "502 retryable", statusCode: http.StatusBadGateway, body: "bad gateway", wantKind: HindsightRetainRetryable, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var gotPath, gotIdem string
			var gotPayload map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				gotIdem = r.Header.Get("Idempotency-Key")
				raw, err := io.ReadAll(r.Body)
				assert.NoError(t, err)
				assert.NoError(t, json.Unmarshal(raw, &gotPayload))
				if tc.retryAfter != "" {
					w.Header().Set("Retry-After", tc.retryAfter)
				}
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			client := NewHindsightClient(srv.URL, srv.Client())
			res, err := client.Retain(t.Context(), "aerial-personal", sampleReq)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tc.wantKind, res.Kind)
			assert.Equal(t, tc.statusCode, res.StatusCode)
			assert.Equal(t, tc.wantDelay, res.RetryAfter)
			assert.Equal(t, "/v1/default/banks/aerial-personal/memories", gotPath)
			assert.Equal(t, "discord:aerial:th-1:1-2", gotIdem)
			assert.Equal(t, false, gotPayload["async"])
		})
	}
}

func TestHTTPHindsightClient_ConcurrencyLimit(t *testing.T) {
	t.Parallel()
	var hits atomic.Int64
	entered := make(chan struct{}, 4)
	release := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		entered <- struct{}{}
		<-release
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	sampleReq := HindsightRetainRequest{
		BankID:         "aerial-personal",
		Source:         "discord",
		IdempotencyKey: "discord:aerial:th-1:1-2",
		Items:          []HindsightRetainItem{{Content: "hi", DocumentID: "discord:aerial:th-1:1-2"}},
	}

	worker := NewWorker(WorkerConfig{
		HTTPClient: srv.Client(),
		Hindsight: config.HindsightConfig{
			Enabled:        true,
			URL:            srv.URL,
			BankID:         "aerial-personal",
			MaxConcurrency: 2,
		},
	})
	client1 := worker.getHindsightClient(config.HindsightConfig{URL: srv.URL, MaxConcurrency: 2})
	client2 := worker.getHindsightClient(config.HindsightConfig{URL: srv.URL, MaxConcurrency: 2})
	assert.Same(t, client1, client2)

	type callResult struct {
		res HindsightRetainResult
		err error
	}
	results := make(chan callResult, 2)
	for range 2 {
		go func() {
			res, err := client1.Retain(t.Context(), "aerial-personal", sampleReq)
			results <- callResult{res: res, err: err}
		}()
	}

	<-entered
	<-entered

	// Third concurrent call must fail fast with HindsightRetainRateLimited without hitting upstream.
	saturatedRes, saturatedErr := client2.Retain(t.Context(), "aerial-personal", sampleReq)
	require.NoError(t, saturatedErr)
	assert.Equal(t, HindsightRetainRateLimited, saturatedRes.Kind)
	assert.True(t, saturatedRes.LocalSaturated)
	assert.Equal(t, 0, saturatedRes.StatusCode)
	assert.Equal(t, defaultHindsightLocalSaturatedDelay, saturatedRes.RetryAfter)
	assert.Equal(t, "local hindsight retain concurrency limit reached", saturatedRes.Message)
	assert.Equal(t, int64(2), hits.Load())

	// Raising max_concurrency dynamically admits a third concurrent call through the shared client.
	client3 := worker.getHindsightClient(config.HindsightConfig{URL: srv.URL, MaxConcurrency: 3})
	assert.Same(t, client1, client3)
	thirdDone := make(chan callResult, 1)
	go func() {
		res, err := client3.Retain(t.Context(), "aerial-personal", sampleReq)
		thirdDone <- callResult{res: res, err: err}
	}()
	<-entered
	assert.Equal(t, int64(3), hits.Load())

	close(release)
	for range 2 {
		got := <-results
		require.NoError(t, got.err)
		assert.Equal(t, HindsightRetainOK, got.res.Kind)
	}
	gotThird := <-thirdDone
	require.NoError(t, gotThird.err)
	assert.Equal(t, HindsightRetainOK, gotThird.res.Kind)

	// After release, slots are freed and a subsequent call succeeds.
	afterRes, afterErr := client1.Retain(t.Context(), "aerial-personal", sampleReq)
	require.NoError(t, afterErr)
	assert.Equal(t, HindsightRetainOK, afterRes.Kind)
	assert.Equal(t, int64(4), hits.Load())
}

type errRoundTripper struct {
	err error
}

func (rt errRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, rt.err
}

func TestHTTPHindsightClient_ValidationGuards(t *testing.T) {
	t.Parallel()
	client := NewHindsightClient("", &http.Client{Transport: errRoundTripper{err: errors.New("dial failed")}})
	res, err := client.Retain(t.Context(), "bank", HindsightRetainRequest{Items: []HindsightRetainItem{{Content: "x"}}})
	require.Error(t, err)
	assert.Equal(t, HindsightRetainTerminal, res.Kind)

	client = NewHindsightClient("http://hindsight.invalid:8888", client.httpClient)
	res, err = client.Retain(t.Context(), "   ", HindsightRetainRequest{Items: []HindsightRetainItem{{Content: "x"}}})
	require.Error(t, err)
	assert.Equal(t, HindsightRetainTerminal, res.Kind)

	res, err = client.Retain(t.Context(), "bank", HindsightRetainRequest{})
	require.NoError(t, err)
	assert.Equal(t, HindsightRetainOK, res.Kind)

	// Transport error is retryable.
	res, err = client.Retain(t.Context(), "bank", HindsightRetainRequest{Items: []HindsightRetainItem{{Content: "x", DocumentID: "d1"}}})
	require.Error(t, err)
	assert.Equal(t, HindsightRetainRetryable, res.Kind)
}

func TestHTTPHindsightClient_Recall(t *testing.T) {
	t.Parallel()
	var gotMethod, gotPath string
	var gotPayload HindsightRecallRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.NoError(t, json.Unmarshal(raw, &gotPayload))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"results":[{"id":"obs-1","text":"Alex prefers matcha","type":"observation","context":"Discord thread","document_id":"discord:aerial:th-1","occurred_start":"2026-06-01T12:00:00Z","tags":["source:discord"],"entities":["Alex"],"scores":{"final":0.91,"reranker":0.91}}]}`))
	}))
	defer srv.Close()

	client := NewHindsightClient(srv.URL, srv.Client())
	res, err := client.Recall(t.Context(), "aerial", HindsightRecallRequest{Query: "matcha", MaxTokens: 512})
	require.NoError(t, err)
	assert.Equal(t, http.MethodPost, gotMethod)
	assert.Equal(t, "/v1/default/banks/aerial/memories/recall", gotPath)
	assert.Equal(t, []string{"observation"}, gotPayload.Types)
	assert.Equal(t, "matcha", gotPayload.Query)
	assert.Equal(t, 512, gotPayload.MaxTokens)
	require.Len(t, res.Results, 1)
	assert.Equal(t, "obs-1", res.Results[0].ID)
	assert.Equal(t, "Alex prefers matcha", res.Results[0].Text)
	assert.Equal(t, []string{"Alex"}, res.Results[0].Entities)
	require.NotNil(t, res.Results[0].Scores)
	assert.InDelta(t, 0.91, res.Results[0].Scores.Final, 1e-6)
}

func TestHTTPHindsightClient_ListMemoriesAndStats(t *testing.T) {
	t.Parallel()
	var gotListQuery, gotListPath, gotStatsPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/default/banks/aerial/memories/list":
			gotListPath = r.URL.Path
			gotListQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"items":[{"id":"obs-2","text":"Prefers k3s","type":"observation","created_at":"2026-06-02T00:00:00Z","document_id":"discord:aerial:th-2","tags":["agent:aerial"]}],"total":42}`))
		case "/v1/default/banks/aerial/stats":
			gotStatsPath = r.URL.Path
			_, _ = w.Write([]byte(`{"bank_id":"aerial","total_nodes":150,"total_documents":12,"total_links":300,"nodes_by_fact_type":{"observation":42,"world":108}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	client := NewHindsightClient(srv.URL, srv.Client())
	listRes, err := client.ListMemories(t.Context(), "aerial", HindsightListMemoriesRequest{
		Type:   "observation",
		Query:  "k3s",
		Limit:  25,
		Offset: 10,
	})
	require.NoError(t, err)
	assert.Equal(t, "/v1/default/banks/aerial/memories/list", gotListPath)
	assert.Equal(t, "limit=25&offset=10&q=k3s&type=observation", gotListQuery)
	assert.Equal(t, 42, listRes.Total)
	require.Len(t, listRes.Items, 1)
	assert.Equal(t, "obs-2", listRes.Items[0].ID)
	assert.Equal(t, "Prefers k3s", listRes.Items[0].Text)

	statsRes, err := client.Stats(t.Context(), "aerial")
	require.NoError(t, err)
	assert.Equal(t, "/v1/default/banks/aerial/stats", gotStatsPath)
	assert.Equal(t, "aerial", statsRes.BankID)
	assert.Equal(t, 150, statsRes.TotalNodes)
	assert.Equal(t, 42, statsRes.NodesByFactType["observation"])
}

type countingErrRoundTripper struct {
	calls atomic.Int64
	err   error
}

func (rt *countingErrRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	rt.calls.Add(1)
	return nil, rt.err
}

func TestHTTPHindsightClient_ReadErrorsAndGuards(t *testing.T) {
	t.Parallel()
	countingRT := &countingErrRoundTripper{err: errors.New("dial failed")}
	client := NewHindsightClient("", &http.Client{Transport: countingRT})
	_, err := client.Recall(t.Context(), "aerial", HindsightRecallRequest{Query: "q"})
	require.ErrorContains(t, err, "base url is empty")
	_, err = client.ListMemories(t.Context(), "aerial", HindsightListMemoriesRequest{})
	require.ErrorContains(t, err, "base url is empty")
	_, err = client.Stats(t.Context(), "aerial")
	require.ErrorContains(t, err, "base url is empty")

	client = NewHindsightClient("http://hindsight.invalid:8888", client.httpClient)
	_, err = client.Recall(t.Context(), "   ", HindsightRecallRequest{Query: "q"})
	require.ErrorContains(t, err, "bank_id is empty")
	_, err = client.Recall(t.Context(), "aerial", HindsightRecallRequest{Query: "   "})
	require.ErrorContains(t, err, "query is empty")
	assert.Zero(t, countingRT.calls.Load(), "validation guards must reject before invoking transport")

	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/default/banks/aerial/memories/recall":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte("boom"))
		case "/v1/default/banks/aerial/memories/list":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("{not-json"))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte("missing bank"))
		}
	}))
	defer errSrv.Close()

	httpClient := NewHindsightClient(errSrv.URL, errSrv.Client())
	_, err = httpClient.Recall(t.Context(), "aerial", HindsightRecallRequest{Query: "q"})
	require.ErrorContains(t, err, "HTTP 500")
	_, err = httpClient.ListMemories(t.Context(), "aerial", HindsightListMemoriesRequest{Type: "observation"})
	require.Error(t, err)
	_, err = httpClient.Stats(t.Context(), "aerial")
	require.ErrorContains(t, err, "HTTP 404")
}

func TestHindsightRetainItem_EntitiesSerialization(t *testing.T) {
	t.Parallel()

	t.Run("omitted when empty", func(t *testing.T) {
		t.Parallel()
		raw, err := json.Marshal(HindsightRetainItem{
			Content:    "hello",
			DocumentID: "d-1",
		})
		require.NoError(t, err)
		assert.NotContains(t, string(raw), `"entities"`)
	})

	t.Run("serialized when non-empty", func(t *testing.T) {
		t.Parallel()
		raw, err := json.Marshal(HindsightRetainItem{
			Content:    "hello",
			DocumentID: "d-3",
			Entities: []HindsightEntityInput{
				{Text: "Acme", Type: "ORG"},
				{Text: "Mystery"},
			},
		})
		require.NoError(t, err)
		assert.JSONEq(t, `{"content":"hello","document_id":"d-3","entities":[{"text":"Acme","type":"ORG"},{"text":"Mystery"}]}`, string(raw))
	})
}
