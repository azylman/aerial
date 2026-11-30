package pgutil

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func writeTestCertPair(t *testing.T, dir, certName, keyName string, serial int64, isServer bool) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(serial),
		Subject:      pkix.Name{CommonName: fmt.Sprintf("pgutil-test-%d", serial)},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	if isServer {
		tmpl.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		tmpl.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}

	certPath := filepath.Join(dir, certName)
	keyPath := filepath.Join(dir, keyName)
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})

	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatalf("write cert: %v", err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}
	return certPath, keyPath
}

func handlePostgresSSLProbeConn(t *testing.T, c net.Conn, tlsCfg *tls.Config, record func(int64)) {
	t.Helper()
	defer func() {
		if closeErr := c.Close(); closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
			t.Errorf("close conn: %v", closeErr)
		}
	}()
	var hdr [8]byte
	if _, readErr := io.ReadFull(c, hdr[:]); readErr != nil {
		return
	}
	// Postgres SSLRequest: length=8, code=80877103.
	if binary.BigEndian.Uint32(hdr[:4]) != 8 || binary.BigEndian.Uint32(hdr[4:]) != 80877103 {
		return
	}
	if _, writeErr := c.Write([]byte{'S'}); writeErr != nil {
		return
	}
	tlsConn := tls.Server(c, tlsCfg)
	if hsErr := tlsConn.Handshake(); hsErr != nil {
		return
	}
	state := tlsConn.ConnectionState()
	if len(state.PeerCertificates) > 0 {
		record(state.PeerCertificates[0].SerialNumber.Int64())
	}
}

// startPostgresSSLProbeListener accepts Postgres SSLRequest handshakes, requires
// a client certificate, records the presented certificate serial number, and
// closes the connection.
func startPostgresSSLProbeListener(t *testing.T, serverCert tls.Certificate) (string, func() []int64) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	var (
		mu      sync.Mutex
		serials []int64
		wg      sync.WaitGroup
	)
	record := func(serial int64) {
		mu.Lock()
		serials = append(serials, serial)
		mu.Unlock()
	}

	tlsCfg := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{serverCert},
		ClientAuth:   tls.RequireAnyClientCert,
	}

	wg.Go(func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			wg.Go(func() {
				handlePostgresSSLProbeConn(t, conn, tlsCfg, record)
			})
		}
	})

	t.Cleanup(func() {
		if closeErr := ln.Close(); closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
			t.Errorf("close listener: %v", closeErr)
		}
		wg.Wait()
	})

	getSerials := func() []int64 {
		mu.Lock()
		defer mu.Unlock()
		out := make([]int64, len(serials))
		copy(out, serials)
		return out
	}
	return ln.Addr().String(), getSerials
}

func TestClientCertRotationAcrossKubeletSymlinkSwap(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	serverCertPath, serverKeyPath := writeTestCertPair(t, root, "server.crt", "server.key", 1, true)
	serverCert, loadErr := tls.LoadX509KeyPair(serverCertPath, serverKeyPath)
	if loadErr != nil {
		t.Fatalf("load server cert: %v", loadErr)
	}
	addr, getSerials := startPostgresSSLProbeListener(t, serverCert)

	v1Dir := filepath.Join(root, "..2026_01_01_00_00_00")
	v2Dir := filepath.Join(root, "..2026_01_02_00_00_00")
	if err := os.MkdirAll(v1Dir, 0o755); err != nil {
		t.Fatalf("mkdir v1: %v", err)
	}
	if err := os.MkdirAll(v2Dir, 0o755); err != nil {
		t.Fatalf("mkdir v2: %v", err)
	}
	writeTestCertPair(t, v1Dir, "tls.crt", "tls.key", 101, false)
	writeTestCertPair(t, v2Dir, "tls.crt", "tls.key", 202, false)

	dataLink := filepath.Join(root, "..data")
	if err := os.Symlink(v1Dir, dataLink); err != nil {
		t.Fatalf("symlink ..data: %v", err)
	}
	certLink := filepath.Join(root, "tls.crt")
	keyLink := filepath.Join(root, "tls.key")
	if err := os.Symlink(filepath.Join("..data", "tls.crt"), certLink); err != nil {
		t.Fatalf("symlink tls.crt: %v", err)
	}
	if err := os.Symlink(filepath.Join("..data", "tls.key"), keyLink); err != nil {
		t.Fatalf("symlink tls.key: %v", err)
	}

	dsn := fmt.Sprintf("postgres://vanadis@%s/aerial?sslmode=require&sslcert=%s&sslkey=%s",
		addr, url.QueryEscape(certLink), url.QueryEscape(keyLink))

	db, err := OpenTracedPgxDB(dsn)
	if err != nil {
		t.Fatalf("OpenTracedPgxDB failed: %v", err)
	}
	defer func() {
		if closeErr := db.Close(); closeErr != nil {
			t.Errorf("close db: %v", closeErr)
		}
	}()

	// First handshake uses v1 cert (serial 101); listener closes after TLS handshake.
	if pingErr := db.PingContext(context.Background()); pingErr == nil {
		t.Fatal("expected probe listener to close after first TLS handshake")
	}

	// Atomic kubelet-style symlink swap to v2 cert (serial 202).
	tmpLink := filepath.Join(root, "..data_tmp")
	if symErr := os.Symlink(v2Dir, tmpLink); symErr != nil {
		t.Fatalf("symlink ..data_tmp: %v", symErr)
	}
	if renErr := os.Rename(tmpLink, dataLink); renErr != nil {
		t.Fatalf("rename ..data_tmp: %v", renErr)
	}

	// Second handshake must present the rotated cert (serial 202).
	if pingErr := db.PingContext(context.Background()); pingErr == nil {
		t.Fatal("expected probe listener to close after second TLS handshake")
	}

	got := getSerials()
	if len(got) != 2 || got[0] != 101 || got[1] != 202 {
		t.Fatalf("observed client cert serials = %v, want [101 202]", got)
	}
}

func TestHasTLSConfig(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	certPath, keyPath := writeTestCertPair(t, dir, "tls.crt", "tls.key", 303, false)

	tests := []struct {
		name string
		dsn  string
		want bool
	}{
		{
			name: "sslmode=require with client cert",
			dsn: fmt.Sprintf("postgres://vanadis@127.0.0.1:5432/aerial?sslmode=require&sslcert=%s&sslkey=%s",
				url.QueryEscape(certPath), url.QueryEscape(keyPath)),
			want: true,
		},
		{
			name: "sslmode=allow with fallback TLSConfig",
			dsn: fmt.Sprintf("host=127.0.0.1 port=5432 dbname=aerial user=vanadis sslmode=allow sslcert='%s' sslkey='%s'",
				certPath, keyPath),
			want: true,
		},
		{
			name: "sslmode=disable has no TLSConfig",
			dsn: fmt.Sprintf("postgres://vanadis@127.0.0.1:5432/aerial?sslmode=disable&sslcert=%s&sslkey=%s",
				url.QueryEscape(certPath), url.QueryEscape(keyPath)),
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			connCfg, err := pgx.ParseConfig(tc.dsn)
			if err != nil {
				t.Fatalf("ParseConfig failed: %v", err)
			}
			if got := hasTLSConfig(connCfg); got != tc.want {
				t.Fatalf("hasTLSConfig() = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestNewPoolClientCertMaxConnLifetime(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	certPath, keyPath := writeTestCertPair(t, dir, "tls.crt", "tls.key", 404, false)

	t.Run("caps MaxConnLifetime to 30m when client cert configured", func(t *testing.T) {
		t.Parallel()
		dsn := fmt.Sprintf("postgres://vanadis@127.0.0.1:1/aerial?sslmode=require&sslcert=%s&sslkey=%s",
			url.QueryEscape(certPath), url.QueryEscape(keyPath))
		pool, err := NewPool(context.Background(), dsn, PoolOptions{MaxConns: 4})
		if err != nil {
			t.Fatalf("NewPool failed: %v", err)
		}
		defer pool.Close()

		if got := pool.Config().MaxConnLifetime; got != 30*time.Minute {
			t.Fatalf("MaxConnLifetime = %v, want 30m", got)
		}
	})

	t.Run("preserves explicit pool_max_conn_lifetime", func(t *testing.T) {
		t.Parallel()
		dsn := fmt.Sprintf("postgres://vanadis@127.0.0.1:1/aerial?sslmode=require&pool_max_conn_lifetime=15m&sslcert=%s&sslkey=%s",
			url.QueryEscape(certPath), url.QueryEscape(keyPath))
		pool, err := NewPool(context.Background(), dsn, PoolOptions{MaxConns: 4})
		if err != nil {
			t.Fatalf("NewPool failed: %v", err)
		}
		defer pool.Close()

		if got := pool.Config().MaxConnLifetime; got != 15*time.Minute {
			t.Fatalf("MaxConnLifetime = %v, want 15m", got)
		}
	})
}
