package chaos

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func newTestHTTPClient(t *testing.T) *http.Client {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	return srv.Client()
}

func closeBody(t *testing.T, resp *http.Response) {
	t.Helper()
	if err := resp.Body.Close(); err != nil {
		t.Errorf("close response body: %v", err)
	}
}

func TestCallbackServer_DispatchRecordingAndWaitHelpers(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	client := newTestHTTPClient(t)
	cs, err := NewCallbackServer(ctx)
	if err != nil {
		t.Fatalf("NewCallbackServer: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := cs.Close(); closeErr != nil {
			t.Errorf("CallbackServer.Close: %v", closeErr)
		}
	})

	for i, key := range []string{"idem-1", "idem-2"} {
		body, marshalErr := json.Marshal(DispatchPayload{
			DispatchID: "disp-" + key,
			ReleaseID:  "rel-1",
			StepID:     "step-a",
			Repo:       "repo-a",
			Kind:       "code",
		})
		if marshalErr != nil {
			t.Fatalf("Marshal %d: %v", i, marshalErr)
		}
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, cs.URL()+"/cb/step-a", bytes.NewReader(body))
		if reqErr != nil {
			t.Fatalf("NewRequest %d: %v", i, reqErr)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", key)
		resp, doErr := client.Do(req)
		if doErr != nil {
			t.Fatalf("POST %d: %v", i, doErr)
		}
		closeBody(t, resp)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("POST %d status = %d, want 200", i, resp.StatusCode)
		}
	}

	recs, err := cs.WaitForDispatches(ctx, "/cb/step-a", 2)
	if err != nil || len(recs) != 2 {
		t.Fatalf("WaitForDispatches = (%d, %v), want (2, nil)", len(recs), err)
	}
	if recs[0].Payload.Repo != "repo-a" || recs[0].Payload.ReleaseID != "rel-1" {
		t.Fatalf("unexpected payload: %+v", recs[0].Payload)
	}

	quietRecs, err := cs.WaitForDispatchesQuiet(ctx, "/cb/step-a", 2, 20*time.Millisecond)
	if err != nil || len(quietRecs) != 2 {
		t.Fatalf("WaitForDispatchesQuiet = (%d, %v), want (2, nil)", len(quietRecs), err)
	}

	uniqRecs, err := cs.WaitForUniqueDispatches(ctx, "/cb/step-a", 2, 20*time.Millisecond)
	if err != nil || len(uniqRecs) != 2 {
		t.Fatalf("WaitForUniqueDispatches = (%d, %v), want (2, nil)", len(uniqRecs), err)
	}

	if got := len(cs.Dispatches("")); got != 2 {
		t.Fatalf("Dispatches('') = %d, want 2", got)
	}
	if got := len(cs.Attempts("/cb/step-a")); got != 2 {
		t.Fatalf("Attempts('/cb/step-a') = %d, want 2", got)
	}
}

func TestCallbackServer_StatusCardsAndFaultRules(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	client := newTestHTTPClient(t)
	cs, err := NewCallbackServer(ctx)
	if err != nil {
		t.Fatalf("NewCallbackServer: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := cs.Close(); closeErr != nil {
			t.Errorf("CallbackServer.Close: %v", closeErr)
		}
	})

	cs.SetRule("/status/rel-1", FaultRule{
		StatusSequence: []int{http.StatusTooManyRequests, http.StatusOK},
		RetryAfter:     "1",
	})

	postCard := func(status string, seq int64, archived bool) (int, string) {
		t.Helper()
		body, marshalErr := json.Marshal(StatusCardPayload{
			ReleaseID: "rel-1",
			Status:    status,
			Steps: []StatusCardStep{
				{ID: "s1", Repo: "repo-a", Kind: "code", Status: status},
			},
			Sequence: seq,
			Archived: archived,
		})
		if marshalErr != nil {
			t.Fatalf("Marshal card: %v", marshalErr)
		}
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, cs.URL()+"/status/rel-1", bytes.NewReader(body))
		if reqErr != nil {
			t.Fatalf("NewRequest: %v", reqErr)
		}
		resp, doErr := client.Do(req)
		if doErr != nil {
			t.Fatalf("POST status card: %v", doErr)
		}
		code := resp.StatusCode
		retryAfter := resp.Header.Get("Retry-After")
		closeBody(t, resp)
		return code, retryAfter
	}

	code1, retry1 := postCard("running", 1, false)
	if code1 != http.StatusTooManyRequests || retry1 != "1" {
		t.Fatalf("attempt 1 = (%d, %q), want (429, 1)", code1, retry1)
	}
	code2, retry2 := postCard("completed", 2, true)
	if code2 != http.StatusOK || retry2 != "" {
		t.Fatalf("attempt 2 = (%d, %q), want (200, '')", code2, retry2)
	}

	card, err := cs.WaitForStatusCard(ctx, "/status/rel-1", func(rec StatusCardRecord) bool {
		return rec.Payload.Archived && rec.ResponseStatus == http.StatusOK
	})
	if err != nil {
		t.Fatalf("WaitForStatusCard: %v", err)
	}
	if card.Payload.Status != "completed" || card.Payload.Sequence != 2 {
		t.Fatalf("unexpected card: %+v", card.Payload)
	}
	if got := len(cs.StatusCards("/status/rel-1")); got != 2 {
		t.Fatalf("StatusCards = %d, want 2", got)
	}
	if got := len(cs.Dispatches("/status/rel-1")); got != 0 {
		t.Fatalf("Dispatches('/status/rel-1') = %d, want 0", got)
	}

	// ClearRule resets an active terminal fault rule.
	cs.SetRule("/status/rel-1", FaultRule{TerminalStatus: http.StatusServiceUnavailable})
	codeFail, retryFail := postCard("completed", 3, true)
	if codeFail != http.StatusServiceUnavailable || retryFail != "" {
		t.Fatalf("attempt 3 = (%d, %q), want (503, '')", codeFail, retryFail)
	}
	cs.ClearRule("/status/rel-1")
	code3, retry3 := postCard("completed", 4, true)
	if code3 != http.StatusOK || retry3 != "" {
		t.Fatalf("attempt 4 = (%d, %q), want (200, '')", code3, retry3)
	}
}

func TestCallbackServer_StatusCardsFilteredFromUniqueDispatches(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	client := newTestHTTPClient(t)
	cs, err := NewCallbackServer(ctx)
	if err != nil {
		t.Fatalf("NewCallbackServer: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := cs.Close(); closeErr != nil {
			t.Errorf("CallbackServer.Close: %v", closeErr)
		}
	})

	cardBody, err := json.Marshal(StatusCardPayload{ReleaseID: "rel-2", Status: "running"})
	if err != nil {
		t.Fatalf("Marshal card: %v", err)
	}
	cardReq, err := http.NewRequestWithContext(ctx, http.MethodPost, cs.URL()+"/status/rel-2", bytes.NewReader(cardBody))
	if err != nil {
		t.Fatalf("NewRequest card: %v", err)
	}
	cardReq.Header.Set("Idempotency-Key", "card-idem-1")
	cardResp, err := client.Do(cardReq)
	if err != nil {
		t.Fatalf("POST card: %v", err)
	}
	closeBody(t, cardResp)

	shortCtx, cancel := context.WithTimeout(ctx, 25*time.Millisecond)
	defer cancel()
	if got, waitErr := cs.WaitForUniqueDispatches(shortCtx, "", 1, 10*time.Millisecond); waitErr == nil || len(got) != 0 {
		t.Fatalf("WaitForUniqueDispatches with only status cards = (%d, %v), want (0, timeout)", len(got), waitErr)
	}
}

func TestCallbackServer_WaitTimeoutsAndInvalidJSON(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	client := newTestHTTPClient(t)
	cs, err := NewCallbackServer(ctx)
	if err != nil {
		t.Fatalf("NewCallbackServer: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := cs.Close(); closeErr != nil {
			t.Errorf("CallbackServer.Close: %v", closeErr)
		}
	})

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cs.URL()+"/cb/raw", bytes.NewReader([]byte("not-json")))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST raw: %v", err)
	}
	closeBody(t, resp)
	if len(cs.Dispatches("/cb/raw")) != 1 {
		t.Fatalf("Dispatches('/cb/raw') = %d, want 1", len(cs.Dispatches("/cb/raw")))
	}

	shortCtx, cancel := context.WithTimeout(ctx, 25*time.Millisecond)
	defer cancel()
	if _, waitErr := cs.WaitForDispatches(shortCtx, "/cb/missing", 1); waitErr == nil {
		t.Fatal("expected WaitForDispatches timeout error")
	}

	shortCtx2, cancel2 := context.WithTimeout(ctx, 25*time.Millisecond)
	defer cancel2()
	if _, waitErr := cs.WaitForDispatchesQuiet(shortCtx2, "/cb/missing", 1, 10*time.Millisecond); waitErr == nil {
		t.Fatal("expected WaitForDispatchesQuiet timeout error")
	}

	shortCtx3, cancel3 := context.WithTimeout(ctx, 25*time.Millisecond)
	defer cancel3()
	if _, waitErr := cs.WaitForStatusCard(shortCtx3, "/status/missing", nil); waitErr == nil {
		t.Fatal("expected WaitForStatusCard timeout error")
	}
}
