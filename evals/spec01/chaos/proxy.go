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

// H2CRoundRobinProxy distributes incoming HTTP/2 cleartext (h2c) and HTTP/1.1
// requests round-robin across a fixed set of backend target URLs.
type H2CRoundRobinProxy struct {
	server   *http.Server
	listener net.Listener
	targets  []*url.URL
	counts   []atomic.Uint64
	counter  atomic.Uint64
}

// NewH2CRoundRobinProxy creates and starts an h2c-capable round-robin reverse proxy on loopback.
func NewH2CRoundRobinProxy(ctx context.Context, rawTargets []string) (*H2CRoundRobinProxy, error) {
	return NewH2CRoundRobinProxyOnAddr(ctx, "127.0.0.1:0", rawTargets)
}

// NewH2CRoundRobinProxyOnAddr creates and starts an h2c-capable round-robin reverse proxy on listenAddr.
func NewH2CRoundRobinProxyOnAddr(ctx context.Context, listenAddr string, rawTargets []string) (*H2CRoundRobinProxy, error) {
	if len(rawTargets) == 0 {
		return nil, errNoTargets
	}
	targets := make([]*url.URL, 0, len(rawTargets))
	for _, raw := range rawTargets {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme == "" || u.Host == "" {
			return nil, fmt.Errorf("invalid target URL %q: %w", raw, err)
		}
		targets = append(targets, u)
	}

	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", listenAddr)
	if err != nil {
		return nil, err
	}

	serverProtos := new(http.Protocols)
	serverProtos.SetHTTP1(true)
	serverProtos.SetUnencryptedHTTP2(true)

	transportProtos := new(http.Protocols)
	transportProtos.SetUnencryptedHTTP2(true)

	p := &H2CRoundRobinProxy{
		listener: ln,
		targets:  targets,
		counts:   make([]atomic.Uint64, len(targets)),
	}

	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			idx := (p.counter.Add(1) - 1) % uint64(len(p.targets))
			p.counts[idx].Add(1)
			pr.SetURL(p.targets[idx])
			pr.SetXForwarded()
		},
		Transport: &http.Transport{
			Protocols:         transportProtos,
			ForceAttemptHTTP2: false,
		},
	}

	p.server = &http.Server{
		Handler:           rp,
		Protocols:         serverProtos,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		if serveErr := p.server.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			return
		}
	}()
	return p, nil
}

// URL returns the base HTTP URL of the proxy.
func (p *H2CRoundRobinProxy) URL() string {
	return "http://" + p.listener.Addr().String()
}

// Port returns the TCP port the proxy is listening on.
func (p *H2CRoundRobinProxy) Port() int {
	if tcpAddr, ok := p.listener.Addr().(*net.TCPAddr); ok {
		return tcpAddr.Port
	}
	return 0
}

// Counts returns the number of requests forwarded to each target in order.
func (p *H2CRoundRobinProxy) Counts() []uint64 {
	out := make([]uint64, len(p.counts))
	for i := range p.counts {
		out[i] = p.counts[i].Load()
	}
	return out
}

// Close shuts down the proxy server.
func (p *H2CRoundRobinProxy) Close() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return p.server.Shutdown(ctx)
}
