package pgutil

import (
	"crypto/tls"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

const defaultClientCertMaxConnLifetime = 30 * time.Minute

type certReloader struct {
	mu       sync.RWMutex
	certPath string
	keyPath  string
	cert     *tls.Certificate
	certMod  time.Time
	keyMod   time.Time
}

func newCertReloader(certPath, keyPath string) (*certReloader, error) {
	certInfo, err := os.Stat(certPath)
	if err != nil {
		return nil, fmt.Errorf("stat client cert %q: %w", certPath, err)
	}
	keyInfo, err := os.Stat(keyPath)
	if err != nil {
		return nil, fmt.Errorf("stat client key %q: %w", keyPath, err)
	}
	cert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return nil, fmt.Errorf("load client cert/key: %w", err)
	}
	return &certReloader{
		certPath: certPath,
		keyPath:  keyPath,
		cert:     &cert,
		certMod:  certInfo.ModTime(),
		keyMod:   keyInfo.ModTime(),
	}, nil
}

func (r *certReloader) getClientCertificate(*tls.CertificateRequestInfo) (*tls.Certificate, error) {
	certInfo, err := os.Stat(r.certPath)
	if err != nil {
		return nil, fmt.Errorf("stat client cert %q: %w", r.certPath, err)
	}
	keyInfo, err := os.Stat(r.keyPath)
	if err != nil {
		return nil, fmt.Errorf("stat client key %q: %w", r.keyPath, err)
	}

	r.mu.RLock()
	if certInfo.ModTime().Equal(r.certMod) && keyInfo.ModTime().Equal(r.keyMod) {
		cert := r.cert
		r.mu.RUnlock()
		return cert, nil
	}
	r.mu.RUnlock()

	r.mu.Lock()
	defer r.mu.Unlock()

	certInfo, err = os.Stat(r.certPath)
	if err != nil {
		return nil, fmt.Errorf("stat client cert %q: %w", r.certPath, err)
	}
	keyInfo, err = os.Stat(r.keyPath)
	if err != nil {
		return nil, fmt.Errorf("stat client key %q: %w", r.keyPath, err)
	}
	if certInfo.ModTime().Equal(r.certMod) && keyInfo.ModTime().Equal(r.keyMod) {
		return r.cert, nil
	}

	cert, err := tls.LoadX509KeyPair(r.certPath, r.keyPath)
	if err != nil {
		return nil, fmt.Errorf("reload client cert/key: %w", err)
	}
	r.cert = &cert
	r.certMod = certInfo.ModTime()
	r.keyMod = keyInfo.ModTime()
	return r.cert, nil
}

func attachClientCertReloader(dsn string, connCfg *pgx.ConnConfig) (bool, error) {
	certPath, keyPath := parseDSNSSLPaths(dsn)
	if certPath == "" {
		certPath = os.Getenv("PGSSLCERT")
	}
	if keyPath == "" {
		keyPath = os.Getenv("PGSSLKEY")
	}
	if certPath == "" && keyPath == "" {
		return false, nil
	}
	if certPath == "" || keyPath == "" {
		return false, fmt.Errorf("both sslcert and sslkey must be set (got sslcert=%q, sslkey=%q)", certPath, keyPath)
	}

	hasTLS := connCfg.TLSConfig != nil
	if !hasTLS {
		for _, fb := range connCfg.Fallbacks {
			if fb.TLSConfig != nil {
				hasTLS = true
				break
			}
		}
	}
	if !hasTLS {
		return false, nil
	}

	reloader, err := newCertReloader(certPath, keyPath)
	if err != nil {
		return false, err
	}

	if connCfg.TLSConfig != nil {
		connCfg.TLSConfig.Certificates = nil
		connCfg.TLSConfig.GetClientCertificate = reloader.getClientCertificate
	}
	for _, fb := range connCfg.Fallbacks {
		if fb.TLSConfig != nil {
			fb.TLSConfig.Certificates = nil
			fb.TLSConfig.GetClientCertificate = reloader.getClientCertificate
		}
	}
	return true, nil
}

func parseDSNSSLPaths(dsn string) (certPath, keyPath string) {
	trimmed := strings.TrimSpace(dsn)
	if strings.HasPrefix(trimmed, "postgres://") || strings.HasPrefix(trimmed, "postgresql://") {
		u, err := url.Parse(trimmed)
		if err != nil {
			return "", ""
		}
		q := u.Query()
		return q.Get("sslcert"), q.Get("sslkey")
	}
	params := parseLibpqKeyValue(trimmed)
	return params["sslcert"], params["sslkey"]
}

func parseLibpqKeyValue(dsn string) map[string]string {
	params := make(map[string]string)
	for i := skipLibpqSpace(dsn, 0); i < len(dsn); i = skipLibpqSpace(dsn, i) {
		keyStart := i
		for i < len(dsn) && dsn[i] != '=' && !isLibpqSpace(dsn[i]) {
			i++
		}
		key := dsn[keyStart:i]
		i = skipLibpqSpace(dsn, i)
		if i >= len(dsn) || dsn[i] != '=' {
			break
		}
		i = skipLibpqSpace(dsn, i+1)
		var val string
		val, i = readLibpqValue(dsn, i)
		params[key] = val
	}
	return params
}

func isLibpqSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}

func skipLibpqSpace(s string, i int) int {
	for i < len(s) && isLibpqSpace(s[i]) {
		i++
	}
	return i
}

func readLibpqValue(dsn string, i int) (string, int) {
	if i >= len(dsn) {
		return "", i
	}
	if dsn[i] == '\'' {
		i++
		var b strings.Builder
		for i < len(dsn) && dsn[i] != '\'' {
			if dsn[i] == '\\' && i+1 < len(dsn) {
				i++
			}
			b.WriteByte(dsn[i])
			i++
		}
		if i < len(dsn) && dsn[i] == '\'' {
			i++
		}
		return b.String(), i
	}
	start := i
	for i < len(dsn) && !isLibpqSpace(dsn[i]) {
		i++
	}
	return dsn[start:i], i
}
