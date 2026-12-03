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

func TestMockChatServer_ContractsAndFaults(t *testing.T) {
	t.Parallel()
	srv := NewMockChatServer()
	defer srv.Close()
	client := srv.srv.Client()

	// Invalid JSON returns 400.
	resp, err := client.Post(srv.URL()+"/messages", "application/json", bytes.NewBufferString("{bad"))
	require.NoError(t, err)
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	require.NoError(t, resp.Body.Close())

	// Rate limit 429 with Retry-After, then 503.
	srv.SetRateLimit(2, 1)
	srv.SetTransient503(1)
	payload := `{"card_id":"c1","tenant_id":"alpha","title":"T","body":"B","version":2}`
	resp, err = client.Post(srv.URL()+"/messages", "application/json", bytes.NewBufferString(payload))
	require.NoError(t, err)
	require.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
	require.Equal(t, "2", resp.Header.Get("Retry-After"))
	require.NoError(t, resp.Body.Close())

	resp, err = client.Post(srv.URL()+"/messages", "application/json", bytes.NewBufferString(payload))
	require.NoError(t, err)
	require.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)
	require.NoError(t, resp.Body.Close())

	// Normal POST succeeds and sets version 2; older POST increments regression.
	resp, err = client.Post(srv.URL()+"/messages", "application/json", bytes.NewBufferString(payload))
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	var postOut struct {
		MessageID string `json:"message_id"`
	}
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&postOut))
	require.NoError(t, resp.Body.Close())

	oldPost := `{"card_id":"c1","tenant_id":"alpha","title":"T","body":"old","version":1}`
	// PATCH with older version increments regression counter.
	regReq, err := http.NewRequestWithContext(t.Context(), http.MethodPatch, srv.URL()+"/messages/"+postOut.MessageID, bytes.NewBufferString(oldPost))
	require.NoError(t, err)
	resp, err = client.Do(regReq)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, 1, srv.Regressions("c1"))

	// POST with older version on another card increments regression counter.
	for _, body := range []string{
		`{"card_id":"c-reg","tenant_id":"alpha","title":"T","body":"v2","version":2}`,
		`{"card_id":"c-reg","tenant_id":"alpha","title":"T","body":"v1","version":1}`,
	} {
		r, pErr := client.Post(srv.URL()+"/messages", "application/json", bytes.NewBufferString(body))
		require.NoError(t, pErr)
		require.Equal(t, http.StatusCreated, r.StatusCode)
		require.NoError(t, r.Body.Close())
	}
	require.Equal(t, 1, srv.Regressions("c-reg"))

	// Aborted held PATCH increments AbortedPatchCount.
	entered, release := srv.ArmPatchHold("c1")
	defer release()
	cancelCtx, cancel := context.WithCancel(t.Context())
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		req, reqErr := http.NewRequestWithContext(cancelCtx, http.MethodPatch, srv.URL()+"/messages/"+postOut.MessageID, bytes.NewBufferString(`{"card_id":"c1","tenant_id":"alpha","title":"T","body":"held","version":3}`))
		if reqErr != nil {
			return
		}
		r, rErr := client.Do(req)
		if rErr == nil {
			if closeErr := r.Body.Close(); closeErr != nil {
				return
			}
		}
	}()
	<-entered
	cancel()
	<-doneCh
	require.Eventually(t, func() bool {
		return srv.AbortedPatchCount() == 1
	}, time.Second, 5*time.Millisecond)

	// DELETE removes active message; subsequent PATCH returns 404.
	delReq, err := http.NewRequestWithContext(t.Context(), http.MethodDelete, srv.URL()+"/messages/"+postOut.MessageID, http.NoBody)
	require.NoError(t, err)
	resp, err = client.Do(delReq)
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	require.NoError(t, resp.Body.Close())
	_, active := srv.ActiveMessage("c1")
	require.False(t, active)

	patchDeleted, err := http.NewRequestWithContext(t.Context(), http.MethodPatch, srv.URL()+"/messages/"+postOut.MessageID, bytes.NewBufferString(payload))
	require.NoError(t, err)
	resp, err = client.Do(patchDeleted)
	require.NoError(t, err)
	require.Equal(t, http.StatusNotFound, resp.StatusCode)
	require.NoError(t, resp.Body.Close())

	// Invalid JSON on PATCH returns 400; 429 on PATCH and DELETE return 429.
	badPatch, err := http.NewRequestWithContext(t.Context(), http.MethodPatch, srv.URL()+"/messages/"+postOut.MessageID, bytes.NewBufferString("{bad"))
	require.NoError(t, err)
	resp, err = client.Do(badPatch)
	require.NoError(t, err)
	require.Equal(t, http.StatusBadRequest, resp.StatusCode)
	require.NoError(t, resp.Body.Close())

	srv.SetRateLimit(0, 2)
	rlPatch, err := http.NewRequestWithContext(t.Context(), http.MethodPatch, srv.URL()+"/messages/"+postOut.MessageID, bytes.NewBufferString(payload))
	require.NoError(t, err)
	resp, err = client.Do(rlPatch)
	require.NoError(t, err)
	require.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
	require.Equal(t, "1", resp.Header.Get("Retry-After"))
	require.NoError(t, resp.Body.Close())

	rlDel, err := http.NewRequestWithContext(t.Context(), http.MethodDelete, srv.TenantURL("beta")+"/messages/"+postOut.MessageID, http.NoBody)
	require.NoError(t, err)
	resp, err = client.Do(rlDel)
	require.NoError(t, err)
	require.Equal(t, http.StatusTooManyRequests, resp.StatusCode)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, 1, srv.CrossTenantCalls("c1", "alpha"))
}

func TestMockChatServer_CrossTenantDeleteAndReset(t *testing.T) {
	t.Parallel()
	srv := NewMockChatServer()
	defer srv.Close()
	client := srv.srv.Client()

	// Cross-tenant DELETE through /t/alpha/ against a beta message counts as cross-tenant; beta's own DELETE does not.
	betaPost, err := client.Post(srv.TenantURL("beta")+"/messages", "application/json", bytes.NewBufferString(`{"card_id":"c-beta","tenant_id":"beta","title":"T","body":"v1","version":1}`))
	require.NoError(t, err)
	var betaOut struct {
		MessageID string `json:"message_id"`
	}
	require.NoError(t, json.NewDecoder(betaPost.Body).Decode(&betaOut))
	require.NoError(t, betaPost.Body.Close())

	ownDel, err := http.NewRequestWithContext(t.Context(), http.MethodDelete, srv.TenantURL("beta")+"/messages/"+betaOut.MessageID, http.NoBody)
	require.NoError(t, err)
	resp, err := client.Do(ownDel)
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, 0, srv.CrossTenantCalls("c-beta", "beta"))

	crossDel, err := http.NewRequestWithContext(t.Context(), http.MethodDelete, srv.TenantURL("alpha")+"/messages/"+betaOut.MessageID, http.NoBody)
	require.NoError(t, err)
	resp, err = client.Do(crossDel)
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent, resp.StatusCode)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, 1, srv.CrossTenantCalls("c-beta", "beta"))

	// Reset releases an in-flight armed PATCH hold cleanly without cancellation and clears calls.
	resetPost, err := client.Post(srv.URL()+"/messages", "application/json", bytes.NewBufferString(`{"card_id":"c-reset","tenant_id":"alpha","title":"T","body":"v1","version":1}`))
	require.NoError(t, err)
	var resetOut struct {
		MessageID string `json:"message_id"`
	}
	require.NoError(t, json.NewDecoder(resetPost.Body).Decode(&resetOut))
	require.NoError(t, resetPost.Body.Close())

	enteredReset, releaseReset := srv.ArmPatchHold("c-reset")
	defer releaseReset()
	patchStatusCh := make(chan int, 1)
	go func() {
		req, rErr := http.NewRequestWithContext(t.Context(), http.MethodPatch, srv.URL()+"/messages/"+resetOut.MessageID, bytes.NewBufferString(`{"card_id":"c-reset","tenant_id":"alpha","title":"T","body":"v2","version":2}`))
		if rErr != nil {
			patchStatusCh <- 0
			return
		}
		r, dErr := client.Do(req)
		if dErr != nil {
			patchStatusCh <- 0
			return
		}
		code := r.StatusCode
		if cErr := r.Body.Close(); cErr != nil {
			patchStatusCh <- 0
			return
		}
		patchStatusCh <- code
	}()
	<-enteredReset
	srv.Reset()
	require.Equal(t, http.StatusNotFound, <-patchStatusCh)
	require.Empty(t, srv.CallsForCard("c-beta"))
}
