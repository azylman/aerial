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
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, parseRetryAfterHeader(tc.raw, now))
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
