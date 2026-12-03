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
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func writeTestCertPair(t *testing.T, dir, certName, keyName string, serial int64, isServer bool) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	require.NoError(t, err, "generate key")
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
	require.NoError(t, err, "create cert")
	keyDER, err := x509.MarshalECPrivateKey(key)
	require.NoError(t, err, "marshal key")

	certPath := filepath.Join(dir, certName)
	keyPath := filepath.Join(dir, keyName)
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})

	require.NoError(t, os.WriteFile(certPath, certPEM, 0o600), "write cert")
	require.NoError(t, os.WriteFile(keyPath, keyPEM, 0o600), "write key")
	return certPath, keyPath
}

func handlePostgresSSLProbeConn(t *testing.T, c net.Conn, tlsCfg *tls.Config, record func(int64)) {
	t.Helper()
	defer func() {
		if closeErr := c.Close(); !errors.Is(closeErr, net.ErrClosed) {
			assert.NoError(t, closeErr, "close conn")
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
	require.NoError(t, err, "listen")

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
		if closeErr := ln.Close(); !errors.Is(closeErr, net.ErrClosed) {
			assert.NoError(t, closeErr, "close listener")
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
	require.NoError(t, loadErr, "load server cert")
	addr, getSerials := startPostgresSSLProbeListener(t, serverCert)

	v1Dir := filepath.Join(root, "..2026_01_01_00_00_00")
	v2Dir := filepath.Join(root, "..2026_01_02_00_00_00")
	require.NoError(t, os.MkdirAll(v1Dir, 0o755), "mkdir v1")
	require.NoError(t, os.MkdirAll(v2Dir, 0o755), "mkdir v2")
	writeTestCertPair(t, v1Dir, "tls.crt", "tls.key", 101, false)
	writeTestCertPair(t, v2Dir, "tls.crt", "tls.key", 202, false)

	dataLink := filepath.Join(root, "..data")
	require.NoError(t, os.Symlink(v1Dir, dataLink), "symlink ..data")
	certLink := filepath.Join(root, "tls.crt")
	keyLink := filepath.Join(root, "tls.key")
	require.NoError(t, os.Symlink(filepath.Join("..data", "tls.crt"), certLink), "symlink tls.crt")
	require.NoError(t, os.Symlink(filepath.Join("..data", "tls.key"), keyLink), "symlink tls.key")

	dsn := fmt.Sprintf("postgres://vanadis@%s/aerial?sslmode=require&sslcert=%s&sslkey=%s",
		addr, url.QueryEscape(certLink), url.QueryEscape(keyLink))

	db, err := OpenTracedPgxDB(dsn)
	require.NoError(t, err, "OpenTracedPgxDB failed")
	defer func() {
		assert.NoError(t, db.Close(), "close db")
	}()

	// First handshake uses v1 cert (serial 101); listener closes after TLS handshake.
	require.Error(t, db.PingContext(context.Background()), "expected probe listener to close after first TLS handshake")

	// Atomic kubelet-style symlink swap to v2 cert (serial 202).
	tmpLink := filepath.Join(root, "..data_tmp")
	require.NoError(t, os.Symlink(v2Dir, tmpLink), "symlink ..data_tmp")
	require.NoError(t, os.Rename(tmpLink, dataLink), "rename ..data_tmp")

	// Second handshake must present the rotated cert (serial 202).
	require.Error(t, db.PingContext(context.Background()), "expected probe listener to close after second TLS handshake")

	require.Equal(t, []int64{101, 202}, getSerials(), "observed client cert serials")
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
			require.NoError(t, err, "ParseConfig failed")
			require.Equal(t, tc.want, hasTLSConfig(connCfg), "hasTLSConfig()")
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
		require.NoError(t, err, "NewPool failed")
		defer pool.Close()

		require.Equal(t, 30*time.Minute, pool.Config().MaxConnLifetime, "MaxConnLifetime")
	})

	t.Run("preserves explicit pool_max_conn_lifetime", func(t *testing.T) {
		t.Parallel()
		dsn := fmt.Sprintf("postgres://vanadis@127.0.0.1:1/aerial?sslmode=require&pool_max_conn_lifetime=15m&sslcert=%s&sslkey=%s",
			url.QueryEscape(certPath), url.QueryEscape(keyPath))
		pool, err := NewPool(context.Background(), dsn, PoolOptions{MaxConns: 4})
		require.NoError(t, err, "NewPool failed")
		defer pool.Close()

		require.Equal(t, 15*time.Minute, pool.Config().MaxConnLifetime, "MaxConnLifetime")
	})
}
