package chaos

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// NATSProxy is a lightweight loopback TCP proxy wrapping an upstream NATS server URL.
// It allows scenarios to sever and restore NATS connectivity on the same loopback port.
type NATSProxy struct {
	upstreamAddr string
	userInfo     *url.Userinfo
	listener     net.Listener
	addr         string

	disconnected atomic.Bool
	closed       atomic.Bool

	mu     sync.Mutex
	conns  map[net.Conn]struct{}
	wg     sync.WaitGroup
	dialer net.Dialer
}

// NewNATSProxy starts a loopback TCP proxy forwarding to upstreamURL.
func NewNATSProxy(upstreamURL string) (*NATSProxy, error) {
	return newNATSProxy(context.Background(), upstreamURL)
}

func newNATSProxy(ctx context.Context, upstreamURL string) (*NATSProxy, error) {
	upstreamAddr, userInfo, err := parseNATSUpstreamAddr(upstreamURL)
	if err != nil {
		return nil, err
	}
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen loopback NATS proxy: %w", err)
	}
	p := &NATSProxy{
		upstreamAddr: upstreamAddr,
		userInfo:     userInfo,
		listener:     ln,
		addr:         ln.Addr().String(),
		conns:        make(map[net.Conn]struct{}),
		dialer:       net.Dialer{Timeout: 2 * time.Second},
	}
	p.wg.Add(1)
	go p.acceptLoop()
	return p, nil
}

func parseNATSUpstreamAddr(raw string) (string, *url.Userinfo, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil, errors.New("empty upstream NATS URL")
	}
	if !strings.Contains(trimmed, "://") {
		trimmed = "nats://" + trimmed
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return "", nil, fmt.Errorf("invalid upstream NATS URL %q", raw)
	}
	host := u.Host
	if _, _, splitErr := net.SplitHostPort(host); splitErr != nil {
		host = net.JoinHostPort(host, "4222")
	}
	return host, u.User, nil
}

// URL returns the loopback NATS URL clients should connect to, preserving any upstream credentials.
func (p *NATSProxy) URL() string {
	u := url.URL{
		Scheme: "nats",
		User:   p.userInfo,
		Host:   p.addr,
	}
	return u.String()
}

// Disconnect drops all active proxied TCP connections and immediately rejects new ones.
func (p *NATSProxy) Disconnect() {
	p.disconnected.Store(true)
	p.closeActiveConns()
}

// Reconnect resumes proxying new TCP connections to the upstream NATS server.
func (p *NATSProxy) Reconnect() {
	p.disconnected.Store(false)
}

// Close shuts down the proxy listener and all active connections.
func (p *NATSProxy) Close() error {
	if !p.closed.CompareAndSwap(false, true) {
		return nil
	}
	p.disconnected.Store(true)
	err := p.listener.Close()
	p.closeActiveConns()
	p.wg.Wait()
	return err
}

func (p *NATSProxy) closeActiveConns() {
	p.mu.Lock()
	active := make([]net.Conn, 0, len(p.conns))
	for c := range p.conns {
		active = append(active, c)
	}
	p.mu.Unlock()
	for _, c := range active {
		closeQuietly(c)
	}
}

func (p *NATSProxy) trackConn(c net.Conn) {
	p.mu.Lock()
	p.conns[c] = struct{}{}
	p.mu.Unlock()
}

func (p *NATSProxy) untrackConn(c net.Conn) {
	p.mu.Lock()
	delete(p.conns, c)
	p.mu.Unlock()
}

func (p *NATSProxy) acceptLoop() {
	defer p.wg.Done()
	for {
		clientConn, err := p.listener.Accept()
		if err != nil {
			if p.closed.Load() || errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		if p.disconnected.Load() {
			closeQuietly(clientConn)
			continue
		}
		p.wg.Add(1)
		go p.handleConn(clientConn)
	}
}

func (p *NATSProxy) handleConn(clientConn net.Conn) {
	defer p.wg.Done()
	p.trackConn(clientConn)
	defer func() {
		p.untrackConn(clientConn)
		closeQuietly(clientConn)
	}()

	if p.disconnected.Load() {
		return
	}

	upstreamConn, err := p.dialer.Dial("tcp", p.upstreamAddr)
	if err != nil {
		return
	}
	p.trackConn(upstreamConn)
	defer func() {
		p.untrackConn(upstreamConn)
		closeQuietly(upstreamConn)
	}()

	if p.disconnected.Load() {
		return
	}

	var copyWG sync.WaitGroup
	copyWG.Add(2)
	go func() {
		defer copyWG.Done()
		copyAndClose(upstreamConn, clientConn)
	}()
	go func() {
		defer copyWG.Done()
		copyAndClose(clientConn, upstreamConn)
	}()
	copyWG.Wait()
}

func copyAndClose(dst, src net.Conn) {
	if _, err := io.Copy(dst, src); err != nil && !errors.Is(err, net.ErrClosed) {
		slog.Debug("nats proxy copy ended", "error", err)
	}
	closeQuietly(dst)
}
