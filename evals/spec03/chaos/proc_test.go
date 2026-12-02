package chaos

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

type stubCmdRunner struct {
	runFn func(ctx context.Context, dir, name string, args ...string) (string, error)
}

func (s stubCmdRunner) Run(ctx context.Context, dir, name string, args ...string) (string, error) {
	return s.runFn(ctx, dir, name, args...)
}

func TestAllocatePortAndReverseProxy(t *testing.T) {
	t.Parallel()

	port, err := AllocatePort(t.Context())
	require.NoError(t, err)
	require.Positive(t, port)

	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer backend.Close()

	rp, err := StartReverseProxy(t.Context(), []string{backend.URL})
	require.NoError(t, err)
	defer closeQuietly(rp)

	resp, err := http.Get(rp.URL())
	require.NoError(t, err)
	defer closeQuietly(resp.Body)
	require.Equal(t, http.StatusOK, resp.StatusCode)
}

func TestResolveAndBuildBinariesPrebuilt(t *testing.T) {
	t.Parallel()

	bins, err := ResolveAndBuildBinaries(t.Context(), stubCmdRunner{}, "", "", "/usr/local/bin/relay")
	require.NoError(t, err)
	require.Equal(t, []string{"/usr/local/bin/relay"}, bins)
}
