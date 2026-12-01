package chaos

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestReverseProxy_RoundRobinAndValidation(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	if _, err := StartReverseProxy(ctx, nil); err == nil {
		t.Fatal("expected error for empty targets")
	}

	b1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, err := io.WriteString(w, "b1"); err != nil {
			t.Errorf("write b1: %v", err)
		}
	}))
	defer b1.Close()
	b2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if _, err := io.WriteString(w, "b2"); err != nil {
			t.Errorf("write b2: %v", err)
		}
	}))
	defer b2.Close()

	rp, err := StartReverseProxyOnAddr(ctx, "127.0.0.1:0", []string{b1.URL, b2.URL})
	if err != nil {
		t.Fatalf("StartReverseProxyOnAddr: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := rp.Close(); closeErr != nil {
			t.Errorf("ReverseProxy.Close: %v", closeErr)
		}
	})

	client := b1.Client()
	for range 4 {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, rp.URL()+"/ping", http.NoBody)
		if reqErr != nil {
			t.Fatalf("NewRequest: %v", reqErr)
		}
		resp, doErr := client.Do(req)
		if doErr != nil {
			t.Fatalf("GET: %v", doErr)
		}
		if closeErr := resp.Body.Close(); closeErr != nil {
			t.Fatalf("close body: %v", closeErr)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d, want 200", resp.StatusCode)
		}
	}

	counts := rp.Counts()
	if len(counts) != 2 || counts[0] != 2 || counts[1] != 2 {
		t.Fatalf("Counts() = %v, want [2 2]", counts)
	}
}

func startTCPEchoServer(t *testing.T) string {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen upstream: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := ln.Close(); closeErr != nil {
			t.Errorf("upstreamLn.Close: %v", closeErr)
		}
	})
	go func() {
		for {
			c, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			go func(conn net.Conn) {
				defer closeConnBestEffort(conn)
				if _, copyErr := io.Copy(conn, conn); copyErr != nil {
					return
				}
			}(c)
		}
	}()
	return ln.Addr().String()
}

func assertTCPEcho(t *testing.T, conn net.Conn, msg string) {
	t.Helper()
	if _, writeErr := conn.Write([]byte(msg)); writeErr != nil {
		t.Fatalf("write %q: %v", msg, writeErr)
	}
	buf := make([]byte, len(msg))
	if _, readErr := io.ReadFull(conn, buf); readErr != nil {
		t.Fatalf("read %q: %v", msg, readErr)
	}
	if string(buf) != msg {
		t.Fatalf("echo = %q, want %q", string(buf), msg)
	}
}

func TestTCPFaultProxy_Errors(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	if _, err := StartTCPFaultProxy(ctx, ""); err == nil {
		t.Fatal("expected error for empty upstream")
	}
	if _, err := StartTCPFaultProxyOnAddr(ctx, "256.256.256.256:0", "127.0.0.1:1"); err == nil {
		t.Fatal("expected error for invalid listen address")
	}

	badProxy, err := StartTCPFaultProxy(ctx, "127.0.0.1:1")
	if err != nil {
		t.Fatalf("StartTCPFaultProxy unreachable: %v", err)
	}
	badDialer := &net.Dialer{Timeout: 2 * time.Second}
	badConn, err := badDialer.DialContext(ctx, "tcp", badProxy.Addr())
	if err == nil {
		if dlErr := badConn.SetReadDeadline(time.Now().Add(time.Second)); dlErr != nil {
			t.Fatalf("SetReadDeadline badConn: %v", dlErr)
		}
		tmp := make([]byte, 1)
		if _, readErr := badConn.Read(tmp); readErr == nil {
			t.Fatal("expected badConn read error")
		}
		if closeErr := badConn.Close(); closeErr != nil {
			t.Fatalf("badConn.Close: %v", closeErr)
		}
	}
	if closeErr := badProxy.Close(); closeErr != nil {
		t.Fatalf("badProxy.Close: %v", closeErr)
	}
}

func TestTCPFaultProxy_ForwardDropPauseAndResume(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	upstreamAddr := startTCPEchoServer(t)
	proxy, err := StartTCPFaultProxy(ctx, upstreamAddr)
	if err != nil {
		t.Fatalf("StartTCPFaultProxy: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := proxy.Close(); closeErr != nil {
			t.Errorf("proxy.Close: %v", closeErr)
		}
	})

	dialer := &net.Dialer{Timeout: 2 * time.Second}
	conn1, err := dialer.DialContext(ctx, "tcp", proxy.Addr())
	if err != nil {
		t.Fatalf("dial 1: %v", err)
	}
	assertTCPEcho(t, conn1, "hello")
	if proxy.ActiveConns() < 2 {
		t.Fatalf("ActiveConns = %d, want >= 2", proxy.ActiveConns())
	}

	proxy.DropAndPause()
	if !proxy.IsPaused() {
		t.Fatal("expected IsPaused() == true")
	}
	if dlErr := conn1.SetReadDeadline(time.Now().Add(time.Second)); dlErr != nil {
		t.Fatalf("SetReadDeadline: %v", dlErr)
	}
	buf := make([]byte, 5)
	if _, readErr := conn1.Read(buf); readErr == nil {
		t.Fatal("expected active connection to be closed on DropAndPause")
	}
	if closeErr := conn1.Close(); closeErr != nil {
		t.Fatalf("conn1.Close: %v", closeErr)
	}

	connPaused, dialErr := dialer.DialContext(ctx, "tcp", proxy.Addr())
	if dialErr == nil {
		if dlErr := connPaused.SetReadDeadline(time.Now().Add(time.Second)); dlErr != nil {
			t.Fatalf("SetReadDeadline paused: %v", dlErr)
		}
		if _, readErr := connPaused.Read(buf); readErr == nil {
			t.Fatal("expected connection while paused to be closed immediately")
		}
		if closeErr := connPaused.Close(); closeErr != nil {
			t.Fatalf("connPaused.Close: %v", closeErr)
		}
	}

	proxy.Resume()
	if proxy.IsPaused() {
		t.Fatal("expected IsPaused() == false after Resume")
	}
	conn2, err := dialer.DialContext(ctx, "tcp", proxy.Addr())
	if err != nil {
		t.Fatalf("dial after resume: %v", err)
	}
	t.Cleanup(func() {
		if closeErr := conn2.Close(); closeErr != nil {
			t.Errorf("conn2.Close: %v", closeErr)
		}
	})
	assertTCPEcho(t, conn2, "world")

	if closeErr := proxy.Close(); closeErr != nil {
		t.Fatalf("first Close: %v", closeErr)
	}
	if closeErr := proxy.Close(); closeErr != nil {
		t.Fatalf("second Close: %v", closeErr)
	}
}

func TestRewriteDatabaseURL(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name         string
		rawURL       string
		proxyAddr    string
		wantURL      string
		wantUpstream string
		wantErr      bool
	}{
		{
			name:         "explicit port",
			rawURL:       "postgres://user:pass@127.0.0.1:5433/crucible?sslmode=disable",
			proxyAddr:    "127.0.0.1:19999",
			wantURL:      "postgres://user:pass@127.0.0.1:19999/crucible?sslmode=disable",
			wantUpstream: "127.0.0.1:5433",
		},
		{
			name:         "default postgres port",
			rawURL:       "postgresql://user@db.local/crucible",
			proxyAddr:    "127.0.0.1:20000",
			wantURL:      "postgresql://user@127.0.0.1:20000/crucible",
			wantUpstream: "db.local:5432",
		},
		{name: "empty rawURL", rawURL: "", proxyAddr: "127.0.0.1:1", wantErr: true},
		{name: "empty proxyAddr", rawURL: "postgres://localhost/db", proxyAddr: "", wantErr: true},
		{name: "invalid URL", rawURL: "://bad", proxyAddr: "127.0.0.1:1", wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotURL, gotUpstream, err := RewriteDatabaseURL(tc.rawURL, tc.proxyAddr)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got (%q, %q)", gotURL, gotUpstream)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if gotURL != tc.wantURL || gotUpstream != tc.wantUpstream {
				t.Fatalf("got (%q, %q), want (%q, %q)", gotURL, gotUpstream, tc.wantURL, tc.wantUpstream)
			}
		})
	}
}
