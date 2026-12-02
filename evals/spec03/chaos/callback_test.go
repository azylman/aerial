package chaos

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func newTestClient(t *testing.T) *http.Client {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	c := srv.Client()
	c.Timeout = 2 * time.Second
	return c
}

func TestCallbackServerDecodesDispatchPayload(t *testing.T) {
	t.Parallel()

	cs, err := NewCallbackServer(t.Context())
	require.NoError(t, err)
	defer closeQuietly(cs)

	client := newTestClient(t)
	body := []byte(`{"attempt_id":"att-1","item_id":"item-1","key":"k1","sequence":42}`)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, cs.URL()+"/decode", bytes.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Idempotency-Key", "idem-1")
	resp, err := client.Do(req)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	recs, err := cs.WaitForDispatchesQuiet(t.Context(), "/decode", 1, 10*time.Millisecond)
	require.NoError(t, err)
	require.Len(t, recs, 1)
	require.Equal(t, "att-1", recs[0].Item.AttemptID)
	require.Equal(t, "item-1", recs[0].Item.ItemID)
	require.Equal(t, "k1", recs[0].Item.Key)
	require.Equal(t, int64(42), recs[0].Item.Sequence)

	cancelCtx, cancel := context.WithTimeout(t.Context(), 15*time.Millisecond)
	defer cancel()
	_, err = cs.WaitForDispatches(cancelCtx, "/never-called", 1)
	require.ErrorIs(t, err, context.DeadlineExceeded)
}
