package chaos

import (
	"bytes"
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type loopbackRoundTripper struct {
	base http.RoundTripper
}

func (l loopbackRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return l.base.RoundTrip(req)
}

func TestCallbackServerDispatchesAndFaultRules(t *testing.T) {
	t.Parallel()

	cs, err := NewCallbackServer(t.Context())
	require.NoError(t, err)
	defer closeQuietly(cs)

	cs.SetRule("/q6/503", FaultRule{StatusSequence: []int{http.StatusServiceUnavailable}})
	defer cs.ClearRule("/q6/503")

	client := &http.Client{Transport: loopbackRoundTripper{base: &http.Transport{}}}
	body := []byte(`{"attempt_id":"att-1","item_id":"item-1","key":"k1","sequence":1}`)
	for _, wantStatus := range []int{http.StatusServiceUnavailable, http.StatusOK} {
		req, reqErr := http.NewRequestWithContext(t.Context(), http.MethodPost, cs.URL()+"/q6/503", bytes.NewReader(body))
		require.NoError(t, reqErr)
		req.Header.Set("Idempotency-Key", "idem-1")
		resp, doErr := client.Do(req)
		require.NoError(t, doErr)
		require.Equal(t, wantStatus, resp.StatusCode)
		require.NoError(t, resp.Body.Close())
	}

	recs, err := cs.WaitForDispatchesQuiet(t.Context(), "/q6/503", 2, 20*time.Millisecond)
	require.NoError(t, err)
	require.Len(t, recs, 2)
	require.Equal(t, "att-1", recs[0].Item.AttemptID)
	require.Equal(t, "item-1", recs[0].Item.ItemID)
	require.Equal(t, int64(1), recs[0].Item.Sequence)
	require.NoError(t, assertSameIdempotencyKey(recs))

	attempts := cs.Attempts("/q6/503")
	require.Len(t, attempts, 2)

	cancelCtx, cancel := context.WithTimeout(t.Context(), 25*time.Millisecond)
	defer cancel()
	_, err = cs.WaitForDispatches(cancelCtx, "/never-called", 1)
	require.Error(t, err)
}
