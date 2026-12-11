package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPublicFunnelLookup_DirectSuccess(t *testing.T) {
	t.Parallel()

	var calledServers []string
	lookup := newPublicFunnelLookup(
		nil,
		[]string{"1.1.1.1:53", "8.8.8.8:53"},
		"http://unused.invalid/resolve",
		0,
		func(_ context.Context, serverAddr, host string) ([]string, error) {
			calledServers = append(calledServers, serverAddr)
			assert.Equal(t, "aerial.tail1234.ts.net", host)
			return []string{"198.51.100.42"}, nil
		},
	)

	addrs, err := lookup(t.Context(), "aerial.tail1234.ts.net")
	require.NoError(t, err)
	assert.Equal(t, []string{"198.51.100.42"}, addrs)
	assert.Equal(t, []string{"1.1.1.1:53"}, calledServers)
}

func TestPublicFunnelLookup_DirectNXDomain(t *testing.T) {
	t.Parallel()

	var calledServers []string
	lookup := newPublicFunnelLookup(
		nil,
		[]string{"1.1.1.1:53", "8.8.8.8:53"},
		"http://unused.invalid/resolve",
		0,
		func(_ context.Context, serverAddr, host string) ([]string, error) {
			calledServers = append(calledServers, serverAddr)
			return nil, &net.DNSError{Name: host, Err: "no such host", IsNotFound: true}
		},
	)

	addrs, err := lookup(t.Context(), "missing.tail1234.ts.net")
	require.Error(t, err)
	assert.Nil(t, addrs)
	var dnsErr *net.DNSError
	require.ErrorAs(t, err, &dnsErr)
	assert.True(t, dnsErr.IsNotFound)
	assert.Equal(t, []string{"1.1.1.1:53"}, calledServers)
}

func TestPublicFunnelLookup_FailoverToSecondDNSServer(t *testing.T) {
	t.Parallel()

	var calledServers []string
	lookup := newPublicFunnelLookup(
		nil,
		[]string{"1.1.1.1:53", "8.8.8.8:53"},
		"http://unused.invalid/resolve",
		0,
		func(_ context.Context, serverAddr, _ string) ([]string, error) {
			calledServers = append(calledServers, serverAddr)
			if serverAddr == "1.1.1.1:53" {
				return nil, &net.DNSError{Name: "aerial.tail1234.ts.net", Err: "i/o timeout", IsTimeout: true}
			}
			return []string{"203.0.113.10"}, nil
		},
	)

	addrs, err := lookup(t.Context(), "aerial.tail1234.ts.net")
	require.NoError(t, err)
	assert.Equal(t, []string{"203.0.113.10"}, addrs)
	assert.Equal(t, []string{"1.1.1.1:53", "8.8.8.8:53"}, calledServers)
}

func TestPublicFunnelLookup_FallbackToDoHARecord(t *testing.T) {
	t.Parallel()

	var seenAccept string
	var seenQueries []string
	dohSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAccept = r.Header.Get("Accept")
		seenQueries = append(seenQueries, r.URL.Query().Get("name")+":"+r.URL.Query().Get("type"))
		w.Header().Set("Content-Type", "application/dns-json")
		_, _ = w.Write([]byte(`{"Status":0,"Answer":[{"type":5,"data":"alias.ts.net."},{"type":1,"data":"198.51.100.77"}]}`))
	}))
	t.Cleanup(dohSrv.Close)

	lookup := newPublicFunnelLookup(
		dohSrv.Client(),
		[]string{"1.1.1.1:53", "8.8.8.8:53"},
		dohSrv.URL,
		0,
		func(_ context.Context, _, _ string) ([]string, error) {
			return nil, errors.New("udp port 53 blocked")
		},
	)

	addrs, err := lookup(t.Context(), "aerial.tail1234.ts.net")
	require.NoError(t, err)
	assert.Equal(t, []string{"198.51.100.77"}, addrs)
	assert.Equal(t, "application/dns-json", seenAccept)
	assert.Equal(t, []string{"aerial.tail1234.ts.net:A"}, seenQueries)
}

func TestPublicFunnelLookup_FallbackToDoHAAAARecord(t *testing.T) {
	t.Parallel()

	var seenTypes []string
	dohSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		qtype := r.URL.Query().Get("type")
		seenTypes = append(seenTypes, qtype)
		w.Header().Set("Content-Type", "application/dns-json")
		if qtype == "A" {
			_, _ = w.Write([]byte(`{"Status":0,"Answer":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"Status":0,"Answer":[{"type":28,"data":"2001:db8::5"}]}`))
	}))
	t.Cleanup(dohSrv.Close)

	lookup := newPublicFunnelLookup(
		dohSrv.Client(),
		[]string{"1.1.1.1:53"},
		dohSrv.URL,
		0,
		func(_ context.Context, _, _ string) ([]string, error) {
			return nil, errors.New("udp port 53 blocked")
		},
	)

	addrs, err := lookup(t.Context(), "ipv6.tail1234.ts.net")
	require.NoError(t, err)
	assert.Equal(t, []string{"2001:db8::5"}, addrs)
	assert.Equal(t, []string{"A", "AAAA"}, seenTypes)
}

func TestPublicFunnelLookup_DoHNXDomainAndNoData(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		bodyA    string
		bodyAAAA string
	}{
		{
			name:  "DoH status 3 NXDOMAIN",
			bodyA: `{"Status":3}`,
		},
		{
			name:     "DoH status 0 NODATA for A and AAAA",
			bodyA:    `{"Status":0,"Answer":[]}`,
			bodyAAAA: `{"Status":0,"Answer":[{"type":5,"data":"cname.only."}]}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dohSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/dns-json")
				if r.URL.Query().Get("type") == "AAAA" {
					_, _ = w.Write([]byte(tc.bodyAAAA))
					return
				}
				_, _ = w.Write([]byte(tc.bodyA))
			}))
			t.Cleanup(dohSrv.Close)

			lookup := newPublicFunnelLookup(
				dohSrv.Client(),
				[]string{"1.1.1.1:53"},
				dohSrv.URL,
				0,
				func(_ context.Context, _, _ string) ([]string, error) {
					return nil, errors.New("udp port 53 blocked")
				},
			)

			addrs, err := lookup(t.Context(), "missing.tail1234.ts.net")
			require.Error(t, err)
			assert.Nil(t, addrs)
			var dnsErr *net.DNSError
			require.ErrorAs(t, err, &dnsErr)
			assert.True(t, dnsErr.IsNotFound)
		})
	}
}

func TestPublicFunnelLookup_TotalTransportFailureFailsOpen(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		statusCode int
		body       string
	}{
		{
			name:       "DoH HTTP 503",
			statusCode: http.StatusServiceUnavailable,
			body:       "unavailable",
		},
		{
			name:       "DoH invalid JSON",
			statusCode: http.StatusOK,
			body:       "{not-json",
		},
		{
			name:       "DoH SERVFAIL status 2",
			statusCode: http.StatusOK,
			body:       `{"Status":2}`,
		},
		{
			name:       "DoH oversized response",
			statusCode: http.StatusOK,
			body:       strings.Repeat("a", maxDoHBodyBytes+10),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dohSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.body))
			}))
			t.Cleanup(dohSrv.Close)

			lookup := newPublicFunnelLookup(
				dohSrv.Client(),
				[]string{"1.1.1.1:53"},
				dohSrv.URL,
				0,
				func(_ context.Context, _, _ string) ([]string, error) {
					return nil, errors.New("udp port 53 blocked")
				},
			)

			addrs, err := lookup(t.Context(), "aerial.tail1234.ts.net")
			require.Error(t, err)
			assert.Nil(t, addrs)
			var dnsErr *net.DNSError
			assert.False(t, errors.As(err, &dnsErr) && dnsErr.IsNotFound)
		})
	}
}

func TestPublicFunnelLookup_EmptyHostAndDoHTransportError(t *testing.T) {
	t.Parallel()

	dohSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	client := dohSrv.Client()
	dohURL := dohSrv.URL
	dohSrv.Close()

	lookup := newPublicFunnelLookup(
		client,
		[]string{"1.1.1.1:53"},
		dohURL,
		0,
		func(_ context.Context, _, _ string) ([]string, error) {
			return nil, errors.New("udp port 53 blocked")
		},
	)

	_, err := lookup(t.Context(), "   ")
	require.Error(t, err)
	assert.ErrorContains(t, err, "funnel host is required")

	_, err = lookup(t.Context(), "aerial.tail1234.ts.net")
	require.Error(t, err)
	var dnsErr *net.DNSError
	assert.False(t, errors.As(err, &dnsErr) && dnsErr.IsNotFound)
}

func TestPublicFunnelLookup_BlockedPort53SubTimeoutFallsBackToDoH(t *testing.T) {
	t.Parallel()

	dohSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/dns-json")
		_, _ = w.Write([]byte(`{"Status":0,"Answer":[{"type":1,"data":"198.51.100.88"}]}`))
	}))
	t.Cleanup(dohSrv.Close)

	var calledServers []string
	lookup := newPublicFunnelLookup(
		dohSrv.Client(),
		[]string{"1.1.1.1:53", "8.8.8.8:53"},
		dohSrv.URL,
		20*time.Millisecond,
		func(srvCtx context.Context, serverAddr, _ string) ([]string, error) {
			calledServers = append(calledServers, serverAddr)
			<-srvCtx.Done()
			return nil, srvCtx.Err()
		},
	)

	parentCtx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()

	addrs, err := lookup(parentCtx, "aerial.tail1234.ts.net")
	require.NoError(t, err)
	assert.Equal(t, []string{"198.51.100.88"}, addrs)
	assert.Equal(t, []string{"1.1.1.1:53", "8.8.8.8:53"}, calledServers)
}

func TestPublicFunnelLookup_DefaultConstructorAndCancelledContext(t *testing.T) {
	t.Parallel()

	lookup := NewPublicFunnelLookup(nil)
	require.NotNil(t, lookup)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := lookup(ctx, "aerial.tail1234.ts.net")
	require.Error(t, err)
	var dnsErr *net.DNSError
	assert.False(t, errors.As(err, &dnsErr) && dnsErr.IsNotFound)

	// Exercise the default pure-Go resolver dial path against a closed loopback port.
	dohSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/dns-json")
		_, _ = w.Write([]byte(`{"Status":0,"Answer":[{"type":1,"data":"198.51.100.99"}]}`))
	}))
	t.Cleanup(dohSrv.Close)

	directFallback := newPublicFunnelLookup(dohSrv.Client(), []string{"127.0.0.1:1"}, dohSrv.URL, 50*time.Millisecond, nil)
	addrs, err := directFallback(t.Context(), "aerial.tail1234.ts.net")
	require.NoError(t, err)
	assert.Equal(t, []string{"198.51.100.99"}, addrs)
}
