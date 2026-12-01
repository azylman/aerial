package chaos

import (
	"context"
	"errors"
	"io"
	"net"
	"net/url"
	"sync"
	"time"

	spec02 "github.com/azylman/aerial/evals/spec02/chaos"
)

// ReverseProxy distributes incoming HTTP/1.1 and HTTP/2 cleartext (h2c) requests
// round-robin across a fixed set of Crucible replica target URLs.
type ReverseProxy = spec02.ReverseProxy

// StartReverseProxy creates and starts a round-robin reverse proxy on an ephemeral loopback port.
func StartReverseProxy(ctx context.Context, rawTargets []string) (*ReverseProxy, error) {
	return spec02.StartReverseProxy(ctx, rawTargets)
}

// StartReverseProxyOnAddr creates and starts a round-robin reverse proxy on listenAddr.
func StartReverseProxyOnAddr(ctx context.Context, listenAddr string, rawTargets []string) (*ReverseProxy, error) {
	return spec02.StartReverseProxyOnAddr(ctx, listenAddr, rawTargets)
}

// TCPFaultProxy is a local TCP proxy that forwards connections to an upstream host:port
// and supports deterministic connection drops and outage pauses (e.g. transient Postgres outages).
type TCPFaultProxy struct {
	ln           net.Listener
	upstreamAddr string
	mu           sync.Mutex
	paused       bool
	closed       bool
	conns        map[net.Conn]struct{}
	wg           sync.WaitGroup
}

// StartTCPFaultProxy starts a TCPFaultProxy on an ephemeral loopback port forwarding to upstreamAddr.
func StartTCPFaultProxy(ctx context.Context, upstreamAddr string) (*TCPFaultProxy, error) {
	return StartTCPFaultProxyOnAddr(ctx, "127.0.0.1:0", upstreamAddr)
}

// StartTCPFaultProxyOnAddr starts a TCPFaultProxy on listenAddr forwarding to upstreamAddr.
func StartTCPFaultProxyOnAddr(ctx context.Context, listenAddr, upstreamAddr string) (*TCPFaultProxy, error) {
	if upstreamAddr == "" {
		return nil, errors.New("upstream address is required")
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", listenAddr)
	if err != nil {
		return nil, err
	}
	p := &TCPFaultProxy{
		ln:           ln,
		upstreamAddr: upstreamAddr,
		conns:        make(map[net.Conn]struct{}),
	}
	p.wg.Add(1)
	go p.acceptLoop()
	return p, nil
}

// Addr returns the host:port address the TCP proxy is listening on.
func (p *TCPFaultProxy) Addr() string {
	return p.ln.Addr().String()
}

// IsPaused reports whether the proxy is currently dropping new connections.
func (p *TCPFaultProxy) IsPaused() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.paused
}

// ActiveConns returns the number of currently tracked active TCP connections (client + upstream).
func (p *TCPFaultProxy) ActiveConns() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.conns)
}

// DropAndPause closes all active proxied connections and rejects new connections until Resume is called.
func (p *TCPFaultProxy) DropAndPause() {
	p.mu.Lock()
	p.paused = true
	toClose := make([]net.Conn, 0, len(p.conns))
	for c := range p.conns {
		toClose = append(toClose, c)
	}
	p.mu.Unlock()

	for _, c := range toClose {
		closeConnBestEffort(c)
	}
}

// Resume allows new TCP connections to be forwarded to the upstream address again.
func (p *TCPFaultProxy) Resume() {
	p.mu.Lock()
	p.paused = false
	p.mu.Unlock()
}

// Close shuts down the TCP proxy listener, closes all active connections, and waits for handlers to exit.
func (p *TCPFaultProxy) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	p.paused = true
	toClose := make([]net.Conn, 0, len(p.conns))
	for c := range p.conns {
		toClose = append(toClose, c)
	}
	p.mu.Unlock()

	err := p.ln.Close()
	for _, c := range toClose {
		closeConnBestEffort(c)
	}
	p.wg.Wait()
	return err
}

func (p *TCPFaultProxy) acceptLoop() {
	defer p.wg.Done()
	for {
		clientConn, err := p.ln.Accept()
		if err != nil {
			return
		}
		p.mu.Lock()
		paused := p.paused || p.closed
		if !paused {
			p.conns[clientConn] = struct{}{}
		}
		p.mu.Unlock()

		if paused {
			closeConnBestEffort(clientConn)
			continue
		}

		p.wg.Add(1)
		go p.handleConn(clientConn)
	}
}

func (p *TCPFaultProxy) handleConn(clientConn net.Conn) {
	defer p.wg.Done()
	defer p.untrackAndClose(clientConn)

	dialer := &net.Dialer{Timeout: 3 * time.Second}
	upstreamConn, err := dialer.Dial("tcp", p.upstreamAddr)
	if err != nil {
		return
	}

	p.mu.Lock()
	if p.paused || p.closed {
		p.mu.Unlock()
		closeConnBestEffort(upstreamConn)
		return
	}
	p.conns[upstreamConn] = struct{}{}
	p.mu.Unlock()
	defer p.untrackAndClose(upstreamConn)

	done := make(chan struct{}, 2)
	go pipeHalf(upstreamConn, clientConn, done)
	go pipeHalf(clientConn, upstreamConn, done)
	<-done
	closeConnBestEffort(upstreamConn)
	closeConnBestEffort(clientConn)
	<-done
}

func (p *TCPFaultProxy) untrackAndClose(c net.Conn) {
	p.mu.Lock()
	delete(p.conns, c)
	p.mu.Unlock()
	closeConnBestEffort(c)
}

func pipeHalf(dst, src net.Conn, done chan<- struct{}) {
	defer func() { done <- struct{}{} }()
	if _, err := io.Copy(dst, src); err != nil {
		return
	}
}

func closeConnBestEffort(c net.Conn) {
	if err := c.Close(); err != nil {
		return
	}
}

// RewriteDatabaseURL replaces the host:port of a PostgreSQL connection URL with proxyAddr,
// returning the rewritten URL and the original upstream host:port (defaulting port to 5432).
func RewriteDatabaseURL(rawURL, proxyAddr string) (rewrittenURL, upstreamAddr string, err error) {
	if rawURL == "" {
		return "", "", errors.New("database URL is required")
	}
	if proxyAddr == "" {
		return "", "", errors.New("proxy address is required")
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", "", errors.New("invalid database URL: failed to parse")
	}
	if u.Scheme == "" || u.Host == "" {
		return "", "", errors.New("invalid database URL: missing scheme or host")
	}
	host := u.Hostname()
	port := u.Port()
	if port == "" {
		port = "5432"
	}
	upstreamAddr = net.JoinHostPort(host, port)
	u.Host = proxyAddr
	return u.String(), upstreamAddr, nil
}
