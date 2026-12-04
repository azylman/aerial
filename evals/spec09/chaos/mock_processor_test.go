package chaos

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func postProcess(t *testing.T, client *http.Client, baseURL, jobID, batchID, idemKey string) *http.Response {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"job_id":   jobID,
		"batch_id": batchID,
		"payload":  map[string]any{"k": "v"},
	})
	require.NoError(t, err)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, baseURL+"/process", bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	if idemKey != "" {
		req.Header.Set("Idempotency-Key", idemKey)
	}
	resp, err := client.Do(req)
	require.NoError(t, err)
	return resp
}

func TestMockProcessorServer_RulesAndAttribution(t *testing.T) {
	t.Parallel()
	srv := NewMockProcessorServer()
	t.Cleanup(srv.Close)

	client := srv.srv.Client()

	srv.SetJobRule("j-400", JobRule{TerminalStatus: http.StatusBadRequest})
	srv.SetJobRule("j-503", JobRule{Transient503: 1})
	srv.SetJobRule("j-429", JobRule{Transient429: 1, RetryAfterSecs: 2})
	srv.SetJobRule("j-429-default", JobRule{Transient429: 1})

	resp := postProcess(t, client, srv.WorkerURL("worker-1"), "j-ok", "b1", "j-ok")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NoError(t, resp.Body.Close())

	resp = postProcess(t, client, srv.WorkerURL("worker-2"), "j-400", "b1", "j-400")
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	require.NoError(t, resp.Body.Close())

	resp = postProcess(t, client, srv.WorkerURL("worker-1"), "j-503", "b1", "j-503")
	require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	require.NoError(t, resp.Body.Close())
	resp = postProcess(t, client, srv.WorkerURL("worker-2"), "j-503", "b1", "j-503")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NoError(t, resp.Body.Close())

	resp = postProcess(t, client, srv.URL(), "j-429", "b1", "j-429")
	require.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
	require.Equal(t, "2", resp.Header.Get("Retry-After"))
	require.NoError(t, resp.Body.Close())
	resp = postProcess(t, client, srv.URL(), "j-429", "b1", "j-429")
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NoError(t, resp.Body.Close())

	resp = postProcess(t, client, srv.URL(), "j-429-default", "b1", "j-429-default")
	require.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
	require.Equal(t, "1", resp.Header.Get("Retry-After"))
	require.NoError(t, resp.Body.Close())

	counts := srv.WorkerCountsForBatch("b1")
	require.Equal(t, 1, counts["worker-1"])
	require.Equal(t, 1, counts["worker-2"])
	require.Len(t, srv.CallsForJob("j-503"), 2)

	// Invalid JSON returns 400.
	badReq, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL()+"/process", bytes.NewReader([]byte("{bad")))
	require.NoError(t, err)
	badResp, err := client.Do(badReq)
	require.NoError(t, err)
	require.Equal(t, http.StatusBadRequest, badResp.StatusCode)
	require.NoError(t, badResp.Body.Close())

	srv.Reset()
	require.Empty(t, srv.CallsForJob("j-ok"))
	require.Equal(t, 0, srv.PeakInFlight())
}

func TestMockProcessorServer_HoldAndCancel(t *testing.T) {
	t.Parallel()
	srv := NewMockProcessorServer()
	t.Cleanup(srv.Close)

	client := srv.srv.Client()

	entered, release := srv.ArmHold("j-hold")
	done := make(chan int, 1)
	go func() {
		resp := postProcess(t, client, srv.WorkerURL("worker-1"), "j-hold", "b-hold", "j-hold")
		done <- resp.StatusCode
		if err := resp.Body.Close(); err != nil {
			return
		}
	}()
	<-entered
	require.Equal(t, "worker-1", srv.HeldWorker("j-hold"))
	require.Equal(t, 1, srv.PeakInFlight())
	release()
	require.Equal(t, http.StatusOK, <-done)

	// Cancelled while held increments AbortedCallCount.
	entered2, release2 := srv.ArmHold("j-cancel")
	defer release2()
	ctx, cancel := context.WithCancel(t.Context())
	reqDone := make(chan struct{})
	go func() {
		defer close(reqDone)
		body := []byte(`{"job_id":"j-cancel","batch_id":"b-hold","payload":{}}`)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL()+"/process", bytes.NewReader(body))
		if err != nil {
			return
		}
		resp, err := client.Do(req)
		if err == nil {
			if closeErr := resp.Body.Close(); closeErr != nil {
				return
			}
		}
	}()
	<-entered2
	cancel()
	<-reqDone
	require.Eventually(t, func() bool { return srv.AbortedCallCount() >= 1 }, 2*time.Second, 10*time.Millisecond)

	// Latency cancel also increments AbortedCallCount.
	srv.SetLatency(2 * time.Second)
	srv.ResetPeakInFlight()
	ctx2, cancel2 := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel2()
	body := []byte(`{"job_id":"j-slow","batch_id":"b-hold","payload":{}}`)
	req, err := http.NewRequestWithContext(ctx2, http.MethodPost, srv.URL()+"/process", bytes.NewReader(body))
	require.NoError(t, err)
	resp, err := client.Do(req)
	if err == nil {
		require.NoError(t, resp.Body.Close())
	}
	require.Error(t, err)
	require.Eventually(t, func() bool { return srv.AbortedCallCount() >= 2 }, 2*time.Second, 10*time.Millisecond)

	// Latency happy path.
	srv.SetLatency(10 * time.Millisecond)
	okResp := postProcess(t, client, srv.URL(), "j-fast", "b-hold", "j-fast")
	require.Equal(t, http.StatusOK, okResp.StatusCode)
	require.NoError(t, okResp.Body.Close())

	// Reset releases an actively blocked hold so the in-flight request completes.
	entered3, release3 := srv.ArmHold("j-reset-active")
	defer release3()
	resetDone := make(chan int, 1)
	go func() {
		r := postProcess(t, client, srv.URL(), "j-reset-active", "b-hold", "j-reset-active")
		resetDone <- r.StatusCode
		if closeErr := r.Body.Close(); closeErr != nil {
			return
		}
	}()
	<-entered3
	srv.Reset()
	select {
	case code := <-resetDone:
		require.Equal(t, http.StatusOK, code)
	case <-time.After(2 * time.Second):
		require.Fail(t, "Reset did not release active hold")
	}
}
