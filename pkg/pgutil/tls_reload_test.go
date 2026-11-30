package pgutil

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func writeTestCertPair(t *testing.T, dir, certName, keyName string, serial int64, modTime time.Time) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(serial),
		Subject:      pkix.Name{CommonName: fmt.Sprintf("vanadis-test-%d", serial)},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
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
	if err := os.Chtimes(certPath, modTime, modTime); err != nil {
		t.Fatalf("chtimes cert: %v", err)
	}
	if err := os.Chtimes(keyPath, modTime, modTime); err != nil {
		t.Fatalf("chtimes key: %v", err)
	}
	return certPath, keyPath
}

func certSerial(t *testing.T, cert *tls.Certificate) int64 {
	t.Helper()
	if cert == nil || len(cert.Certificate) == 0 {
		t.Fatal("empty tls.Certificate")
	}
	parsed, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		t.Fatalf("parse cert: %v", err)
	}
	return parsed.SerialNumber.Int64()
}

func TestCertReloaderLoadCacheAndReload(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	t1 := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	certPath, keyPath := writeTestCertPair(t, dir, "tls.crt", "tls.key", 101, t1)

	r, err := newCertReloader(certPath, keyPath)
	if err != nil {
		t.Fatalf("newCertReloader failed: %v", err)
	}

	c1, err := r.getClientCertificate(nil)
	if err != nil {
		t.Fatalf("first getClientCertificate failed: %v", err)
	}
	if got := certSerial(t, c1); got != 101 {
		t.Fatalf("serial = %d, want 101", got)
	}

	// Unchanged mtime must return the exact cached pointer.
	c2, err := r.getClientCertificate(nil)
	if err != nil {
		t.Fatalf("second getClientCertificate failed: %v", err)
	}
	if c2 != c1 {
		t.Fatalf("expected cached *tls.Certificate pointer when mtime unchanged")
	}

	// Overwrite with new cert/key and bumped mtime; must hot-reload.
	t2 := t1.Add(time.Minute)
	writeTestCertPair(t, dir, "tls.crt", "tls.key", 202, t2)

	c3, err := r.getClientCertificate(nil)
	if err != nil {
		t.Fatalf("reloaded getClientCertificate failed: %v", err)
	}
	if c3 == c1 {
		t.Fatalf("expected new *tls.Certificate pointer after reload")
	}
	if got := certSerial(t, c3); got != 202 {
		t.Fatalf("serial = %d, want 202", got)
	}
}

func TestCertReloaderKubeletSymlinkSwap(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	v1Dir := filepath.Join(root, "..2026_01_01_00_00_00")
	v2Dir := filepath.Join(root, "..2026_01_02_00_00_00")
	if err := os.MkdirAll(v1Dir, 0o755); err != nil {
		t.Fatalf("mkdir v1: %v", err)
	}
	if err := os.MkdirAll(v2Dir, 0o755); err != nil {
		t.Fatalf("mkdir v2: %v", err)
	}

	t1 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t2 := t1.Add(2 * time.Minute)
	writeTestCertPair(t, v1Dir, "tls.crt", "tls.key", 11, t1)
	writeTestCertPair(t, v2Dir, "tls.crt", "tls.key", 22, t2)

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

	r, err := newCertReloader(certLink, keyLink)
	if err != nil {
		t.Fatalf("newCertReloader failed: %v", err)
	}
	c1, err := r.getClientCertificate(nil)
	if err != nil {
		t.Fatalf("initial getClientCertificate failed: %v", err)
	}
	if got := certSerial(t, c1); got != 11 {
		t.Fatalf("initial serial = %d, want 11", got)
	}

	// Atomic kubelet-style symlink swap: create ..data_tmp -> v2Dir and rename over ..data.
	tmpLink := filepath.Join(root, "..data_tmp")
	if symErr := os.Symlink(v2Dir, tmpLink); symErr != nil {
		t.Fatalf("symlink ..data_tmp: %v", symErr)
	}
	if renErr := os.Rename(tmpLink, dataLink); renErr != nil {
		t.Fatalf("rename ..data_tmp: %v", renErr)
	}

	c2, err := r.getClientCertificate(nil)
	if err != nil {
		t.Fatalf("post-swap getClientCertificate failed: %v", err)
	}
	if got := certSerial(t, c2); got != 22 {
		t.Fatalf("post-swap serial = %d, want 22", got)
	}
}

func TestCertReloaderErrors(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	t1 := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	certPath, keyPath := writeTestCertPair(t, dir, "tls.crt", "tls.key", 303, t1)

	if _, err := newCertReloader(filepath.Join(dir, "missing.crt"), keyPath); err == nil {
		t.Fatal("expected error for missing cert")
	}
	if _, err := newCertReloader(certPath, filepath.Join(dir, "missing.key")); err == nil {
		t.Fatal("expected error for missing key")
	}

	corruptCert := filepath.Join(dir, "corrupt.crt")
	if err := os.WriteFile(corruptCert, []byte("not-a-pem"), 0o600); err != nil {
		t.Fatalf("write corrupt cert: %v", err)
	}
	if _, err := newCertReloader(corruptCert, keyPath); err == nil {
		t.Fatal("expected error for corrupt cert")
	}

	r, err := newCertReloader(certPath, keyPath)
	if err != nil {
		t.Fatalf("newCertReloader failed: %v", err)
	}

	// Corrupt the cert on disk with a bumped mtime -> reload must error.
	if err := os.WriteFile(certPath, []byte("corrupt"), 0o600); err != nil {
		t.Fatalf("overwrite corrupt cert: %v", err)
	}
	t2 := t1.Add(time.Minute)
	if err := os.Chtimes(certPath, t2, t2); err != nil {
		t.Fatalf("chtimes corrupt cert: %v", err)
	}
	if _, err := r.getClientCertificate(nil); err == nil {
		t.Fatal("expected error reloading corrupt cert")
	}

	// Remove cert -> stat must error.
	if err := os.Remove(certPath); err != nil {
		t.Fatalf("remove cert: %v", err)
	}
	if _, err := r.getClientCertificate(nil); err == nil {
		t.Fatal("expected error statting removed cert")
	}
}

func TestAttachClientCertReloaderRequireAndDisable(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	t1 := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	certPath, keyPath := writeTestCertPair(t, dir, "tls.crt", "tls.key", 404, t1)

	t.Run("sslmode=require URL DSN", func(t *testing.T) {
		t.Parallel()
		dsn := fmt.Sprintf("postgres://vanadis@127.0.0.1:5432/aerial?sslmode=require&sslcert=%s&sslkey=%s",
			url.QueryEscape(certPath), url.QueryEscape(keyPath))
		connCfg, err := pgx.ParseConfig(dsn)
		if err != nil {
			t.Fatalf("ParseConfig failed: %v", err)
		}
		attached, err := attachClientCertReloader(dsn, connCfg)
		if err != nil {
			t.Fatalf("attachClientCertReloader failed: %v", err)
		}
		if !attached {
			t.Fatal("expected attached=true")
		}
		if connCfg.TLSConfig == nil || connCfg.TLSConfig.GetClientCertificate == nil {
			t.Fatal("expected TLSConfig.GetClientCertificate to be set")
		}
		if len(connCfg.TLSConfig.Certificates) != 0 {
			t.Fatal("expected TLSConfig.Certificates to be cleared")
		}
	})

	t.Run("sslmode=disable skips attachment", func(t *testing.T) {
		t.Parallel()
		dsn := fmt.Sprintf("postgres://vanadis@127.0.0.1:5432/aerial?sslmode=disable&sslcert=%s&sslkey=%s",
			url.QueryEscape(certPath), url.QueryEscape(keyPath))
		connCfg, err := pgx.ParseConfig(dsn)
		if err != nil {
			t.Fatalf("ParseConfig failed: %v", err)
		}
		attached, err := attachClientCertReloader(dsn, connCfg)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if attached {
			t.Fatal("expected attached=false when sslmode=disable")
		}
	})

	t.Run("only sslcert set returns error", func(t *testing.T) {
		t.Parallel()
		dsn := "postgres://vanadis@127.0.0.1:5432/aerial?sslmode=require&sslcert=" + url.QueryEscape(certPath)
		connCfg := &pgx.ConnConfig{TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13}}
		_, err := attachClientCertReloader(dsn, connCfg)
		if err == nil || !strings.Contains(err.Error(), "both sslcert and sslkey") {
			t.Fatalf("err = %v, want containing 'both sslcert and sslkey'", err)
		}
	})
}

func TestAttachClientCertReloaderAllowFallback(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	t1 := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	certPath, keyPath := writeTestCertPair(t, dir, "tls.crt", "tls.key", 405, t1)

	dsn := fmt.Sprintf("host=127.0.0.1 port=5432 dbname=aerial user=vanadis sslmode=allow sslcert='%s' sslkey='%s'",
		certPath, keyPath)
	connCfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("ParseConfig failed: %v", err)
	}
	if connCfg.TLSConfig != nil {
		t.Fatalf("expected primary TLSConfig nil for sslmode=allow")
	}
	attached, err := attachClientCertReloader(dsn, connCfg)
	if err != nil {
		t.Fatalf("attachClientCertReloader failed: %v", err)
	}
	if !attached {
		t.Fatal("expected attached=true for sslmode=allow")
	}
	var wired int
	for _, fb := range connCfg.Fallbacks {
		if fb.TLSConfig != nil {
			if fb.TLSConfig.GetClientCertificate == nil {
				t.Fatal("expected fallback TLSConfig.GetClientCertificate to be set")
			}
			if len(fb.TLSConfig.Certificates) != 0 {
				t.Fatal("expected fallback TLSConfig.Certificates to be cleared")
			}
			wired++
		}
	}
	if wired == 0 {
		t.Fatal("expected at least one fallback TLSConfig wired")
	}
}

func TestAttachClientCertReloaderEnvFallback(t *testing.T) {
	dir := t.TempDir()
	t1 := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	certPath, keyPath := writeTestCertPair(t, dir, "tls.crt", "tls.key", 505, t1)

	t.Setenv("PGSSLCERT", certPath)
	t.Setenv("PGSSLKEY", keyPath)

	dsn := "postgres://vanadis@127.0.0.1:5432/aerial?sslmode=require"
	connCfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("ParseConfig failed: %v", err)
	}
	attached, err := attachClientCertReloader(dsn, connCfg)
	if err != nil {
		t.Fatalf("attachClientCertReloader failed: %v", err)
	}
	if !attached {
		t.Fatal("expected attached=true via PGSSLCERT/PGSSLKEY")
	}
	if connCfg.TLSConfig == nil || connCfg.TLSConfig.GetClientCertificate == nil {
		t.Fatal("expected GetClientCertificate set via env fallback")
	}
}

func TestNewPoolAndOpenTracedPgxDBClientCertWiring(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	t1 := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	certPath, keyPath := writeTestCertPair(t, dir, "tls.crt", "tls.key", 606, t1)

	t.Run("NewPool attaches reloader and caps MaxConnLifetime", func(t *testing.T) {
		t.Parallel()
		dsn := fmt.Sprintf("postgres://vanadis@127.0.0.1:1/aerial?sslmode=require&sslcert=%s&sslkey=%s",
			url.QueryEscape(certPath), url.QueryEscape(keyPath))
		pool, err := NewPool(context.Background(), dsn, PoolOptions{MaxConns: 4})
		if err != nil {
			t.Fatalf("NewPool failed: %v", err)
		}
		defer pool.Close()

		cfg := pool.Config()
		if cfg.ConnConfig.TLSConfig == nil || cfg.ConnConfig.TLSConfig.GetClientCertificate == nil {
			t.Fatal("expected NewPool TLSConfig.GetClientCertificate to be set")
		}
		if len(cfg.ConnConfig.TLSConfig.Certificates) != 0 {
			t.Fatal("expected NewPool TLSConfig.Certificates to be cleared")
		}
		if cfg.MaxConnLifetime != 30*time.Minute {
			t.Fatalf("MaxConnLifetime = %v, want 30m", cfg.MaxConnLifetime)
		}
	})

	t.Run("NewPool preserves explicit pool_max_conn_lifetime", func(t *testing.T) {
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

	t.Run("OpenTracedPgxDB attaches reloader on valid certs", func(t *testing.T) {
		t.Parallel()
		dsn := fmt.Sprintf("postgres://vanadis@127.0.0.1:1/aerial?sslmode=require&sslcert=%s&sslkey=%s",
			url.QueryEscape(certPath), url.QueryEscape(keyPath))
		db, err := OpenTracedPgxDB(dsn)
		if err != nil {
			t.Fatalf("OpenTracedPgxDB failed: %v", err)
		}
		defer func() { _ = db.Close() }()
	})

	t.Run("OpenTracedPgxDB falls back lazily on missing cert and fails at Ping", func(t *testing.T) {
		t.Parallel()
		dsn := fmt.Sprintf("postgres://vanadis@127.0.0.1:1/aerial?sslmode=require&sslcert=%s&sslkey=%s",
			url.QueryEscape(filepath.Join(dir, "missing.crt")), url.QueryEscape(keyPath))
		db, err := OpenTracedPgxDB(dsn)
		if err != nil {
			t.Fatalf("expected lazy fallback without open error, got: %v", err)
		}
		defer func() { _ = db.Close() }()
		if err := db.PingContext(context.Background()); err == nil {
			t.Fatal("expected PingContext to fail for missing cert")
		}
	})
}

func TestParseLibpqKeyValue(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		dsn      string
		wantCert string
		wantKey  string
	}{
		{
			name:     "unquoted",
			dsn:      "host=postgres-19-rw sslcert=/var/run/secrets/pg-tls/tls.crt sslkey=/var/run/secrets/pg-tls/tls.key",
			wantCert: "/var/run/secrets/pg-tls/tls.crt",
			wantKey:  "/var/run/secrets/pg-tls/tls.key",
		},
		{
			name:     "quoted with spaces and escaped quote",
			dsn:      `host=db sslcert='/tmp/my certs/a\'b.crt' sslkey='/tmp/my certs/tls.key'`,
			wantCert: `/tmp/my certs/a'b.crt`,
			wantKey:  `/tmp/my certs/tls.key`,
		},
		{
			name:     "url dsn",
			dsn:      "postgresql://vanadis@postgres-19-rw:5432/aerial?sslcert=/a/tls.crt&sslkey=/a/tls.key",
			wantCert: "/a/tls.crt",
			wantKey:  "/a/tls.key",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotCert, gotKey := parseDSNSSLPaths(tc.dsn)
			if gotCert != tc.wantCert || gotKey != tc.wantKey {
				t.Fatalf("parseDSNSSLPaths(%q) = (%q, %q), want (%q, %q)", tc.dsn, gotCert, gotKey, tc.wantCert, tc.wantKey)
			}
		})
	}
}
