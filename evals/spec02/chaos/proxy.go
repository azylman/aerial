package chaos

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sync/atomic"
	"time"
)

type proxyBackend struct {
	target *url.URL
	hits   atomic.Uint64
}

// ReverseProxy distributes incoming HTTP/1.1 and HTTP/2 cleartext (h2c) requests
// round-robin across a fixed set of Forge replica target URLs.
type ReverseProxy struct {
	httpSrv  *http.Server
	ln       net.Listener
	backends []proxyBackend
	nextIdx  atomic.Uint64
}

// StartReverseProxy creates and starts a round-robin reverse proxy on an ephemeral loopback port.
func StartReverseProxy(ctx context.Context, rawTargets []string) (*ReverseProxy, error) {
	return StartReverseProxyOnAddr(ctx, "127.0.0.1:0", rawTargets)
}

type protoRoundTripper struct {
	h1  *http.Transport
	h2c *http.Transport
}

func (rt *protoRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.ProtoMajor == 2 {
		return rt.h2c.RoundTrip(req)
	}
	return rt.h1.RoundTrip(req)
}

// StartReverseProxyOnAddr creates and starts a round-robin reverse proxy on listenAddr.
func StartReverseProxyOnAddr(ctx context.Context, listenAddr string, rawTargets []string) (*ReverseProxy, error) {
	if len(rawTargets) == 0 {
		return nil, errNoTargets
	}
	backends := make([]proxyBackend, 0, len(rawTargets))
	for _, raw := range rawTargets {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return nil, fmt.Errorf("invalid target URL %q: %w", raw, err)
		}
		backends = append(backends, proxyBackend{target: u})
	}

	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", listenAddr)
	if err != nil {
		return nil, err
	}

	serverProtos := new(http.Protocols)
	serverProtos.SetHTTP1(true)
	serverProtos.SetUnencryptedHTTP2(true)

	h1Protos := new(http.Protocols)
	h1Protos.SetHTTP1(true)

	h2cProtos := new(http.Protocols)
	h2cProtos.SetUnencryptedHTTP2(true)

	p := &ReverseProxy{
		ln:       ln,
		backends: backends,
	}

	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			idx := (p.nextIdx.Add(1) - 1) % uint64(len(p.backends))
			p.backends[idx].hits.Add(1)
			pr.SetURL(p.backends[idx].target)
			pr.SetXForwarded()
		},
		Transport: &protoRoundTripper{
			h1:  &http.Transport{Protocols: h1Protos, ForceAttemptHTTP2: false},
			h2c: &http.Transport{Protocols: h2cProtos, ForceAttemptHTTP2: false},
		},
	}

	p.httpSrv = &http.Server{
		Handler:           rp,
		Protocols:         serverProtos,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		if serveErr := p.httpSrv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			return
		}
	}()
	return p, nil
}

// URL returns the base HTTP URL of the proxy.
func (p *ReverseProxy) URL() string {
	return "http://" + p.ln.Addr().String()
}

// Port returns the TCP port the proxy is listening on.
func (p *ReverseProxy) Port() int {
	if tcpAddr, ok := p.ln.Addr().(*net.TCPAddr); ok {
		return tcpAddr.Port
	}
	return 0
}

// Counts returns the number of requests forwarded to each target in order.
func (p *ReverseProxy) Counts() []uint64 {
	out := make([]uint64, len(p.backends))
	for i := range p.backends {
		out[i] = p.backends[i].hits.Load()
	}
	return out
}

// Close shuts down the proxy server.
func (p *ReverseProxy) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return p.httpSrv.Shutdown(ctx)
}
