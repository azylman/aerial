// Package guard enforces LAN/local Host validation, same-origin CSRF checks,
// and write-only secret response sanitization for the setup-wizard HTTP API.
package guard

import (
	"crypto/subtle"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

const (
	// SetupHeader is the custom header required on all mutating requests to
	// trigger CORS preflight and block drive-by cross-site form submissions.
	SetupHeader = "X-Aerial-Setup"
	// SetupHeaderValue is the required value for SetupHeader.
	SetupHeaderValue = "1"
	// SetupTokenHeader is the header carrying the one-time setup token when
	// SetupToken is configured.
	SetupTokenHeader = "X-Aerial-Setup-Token"
)

// Options configures host allowlisting and setup token authentication for the guard middleware.
type Options struct {
	// AllowedHosts lists additional exact hostnames (without port) permitted in
	// the HTTP Host header alongside built-in local, LAN, and Tailscale hosts.
	AllowedHosts []string
	// SetupToken, when non-empty, must be presented via X-Aerial-Setup-Token
	// or Authorization: Bearer <token> on all guarded requests (except GET
	// /api/github/callback, which is gated by its single-use manifest state,
	// and GET /api/github/setup-callback, which is gated by App JWT
	// installation ownership verification).
	SetupToken string
}

// Middleware wraps next with default LAN/local Host validation and strict
// same-origin + X-Aerial-Setup CSRF protection on all non-safe HTTP methods.
func Middleware(next http.Handler) http.Handler {
	return NewMiddleware(Options{})(next)
}

// NewMiddleware returns an HTTP middleware configured with opts.
func NewMiddleware(opts Options) func(http.Handler) http.Handler {
	extra := make(map[string]struct{}, len(opts.AllowedHosts))
	for _, h := range opts.AllowedHosts {
		if norm := normalizeHostname(h); norm != "" {
			extra[norm] = struct{}{}
		}
	}

	expectedToken := strings.TrimSpace(opts.SetupToken)

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			reqHost, reqPort, ok := splitHostPort(r.Host)
			if !ok || !isAllowedHost(reqHost, extra) {
				http.Error(w, "forbidden: disallowed host", http.StatusForbidden)
				return
			}

			if expectedToken != "" && !isTokenExemptRequest(r) {
				if !hasValidSetupToken(r, expectedToken) {
					http.Error(w, "unauthorized: missing or invalid setup token", http.StatusUnauthorized)
					return
				}
			}

			if !isSafeMethod(r.Method) {
				if msg := validateCSRFHeaders(r, reqHost, reqPort); msg != "" {
					http.Error(w, msg, http.StatusForbidden)
					return
				}
			}

			next.ServeHTTP(w, r)
		})
	}
}

func validateCSRFHeaders(r *http.Request, reqHost, reqPort string) string {
	if strings.TrimSpace(r.Header.Get(SetupHeader)) != SetupHeaderValue {
		return "forbidden: missing or invalid " + SetupHeader + " header"
	}
	if sfs := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); sfs != "" && !strings.EqualFold(sfs, "same-origin") {
		return "forbidden: cross-site request"
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" || !originMatchesHost(origin, reqHost, reqPort) {
		return "forbidden: origin mismatch"
	}
	return ""
}

func isTokenExemptRequest(r *http.Request) bool {
	return r.Method == http.MethodGet &&
		(r.URL.Path == "/api/github/callback" || r.URL.Path == "/api/github/setup-callback")
}

func hasValidSetupToken(r *http.Request, expected string) bool {
	presented := strings.TrimSpace(r.Header.Get(SetupTokenHeader))
	if presented == "" {
		if auth := strings.TrimSpace(r.Header.Get("Authorization")); len(auth) > 7 && strings.EqualFold(auth[:7], "Bearer ") {
			presented = strings.TrimSpace(auth[7:])
		}
	}
	return len(presented) == len(expected) && subtle.ConstantTimeCompare([]byte(presented), []byte(expected)) == 1
}

func isSafeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return true
	default:
		return false
	}
}

func normalizeHostname(h string) string {
	h = strings.TrimSpace(strings.ToLower(h))
	h = strings.TrimSuffix(h, ".")
	return h
}

func splitHostPort(hostport string) (host, port string, ok bool) {
	hostport = strings.TrimSpace(hostport)
	if hostport == "" {
		return "", "", false
	}
	if strings.HasPrefix(hostport, "[") {
		if strings.Contains(hostport, "]:") {
			h, p, err := net.SplitHostPort(hostport)
			if err != nil {
				return "", "", false
			}
			return normalizeHostname(h), p, h != ""
		}
		if strings.HasSuffix(hostport, "]") {
			h := hostport[1 : len(hostport)-1]
			return normalizeHostname(h), "", h != ""
		}
		return "", "", false
	}
	if strings.Count(hostport, ":") == 1 {
		h, p, err := net.SplitHostPort(hostport)
		if err != nil {
			return "", "", false
		}
		return normalizeHostname(h), p, h != ""
	}
	if strings.Contains(hostport, ":") {
		// Bare IPv6 literal without brackets is invalid in Host headers.
		return "", "", false
	}
	return normalizeHostname(hostport), "", true
}

func isAllowedHost(host string, extra map[string]struct{}) bool {
	if host == "" {
		return false
	}
	if _, ok := extra[host]; ok {
		return true
	}
	if host == "localhost" {
		return true
	}
	for _, suffix := range []string{".localhost", ".lan", ".local", ".ts.net", ".aerial"} {
		if strings.HasSuffix(host, suffix) && len(host) > len(suffix) {
			return true
		}
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return isAllowedIP(addr)
	}
	return false
}

var tailscaleCGNAT = netip.MustParsePrefix("100.64.0.0/10")

func isAllowedIP(addr netip.Addr) bool {
	addr = addr.Unmap()
	return addr.IsLoopback() || addr.IsPrivate() || tailscaleCGNAT.Contains(addr)
}

func originMatchesHost(origin, reqHost, reqPort string) bool {
	u, err := url.Parse(origin)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return false
	}
	origHost, origPort, ok := splitHostPort(u.Host)
	if !ok || origHost != reqHost {
		return false
	}
	return effectivePort(u.Scheme, origPort) == effectivePort(u.Scheme, reqPort)
}

func effectivePort(scheme, port string) string {
	if port != "" {
		return port
	}
	if scheme == "https" {
		return "443"
	}
	return "80"
}

var secretKeySubstrings = []string{
	"secret",
	"token",
	"password",
	"passwd",
	"private_key",
	"privatekey",
	"pem",
	"api_key",
	"apikey",
	"auth_key",
	"authkey",
	"credential",
}

// IsSecretKey reports whether key looks like a write-only secret field name.
func IsSecretKey(key string) bool {
	lower := strings.ToLower(strings.TrimSpace(key))
	for _, sub := range secretKeySubstrings {
		if strings.Contains(lower, sub) {
			return true
		}
	}
	return false
}

// SanitizeResponse returns a deep copy of data with all secret-bearing keys
// removed recursively so write-only secrets are never echoed in API responses.
func SanitizeResponse(data map[string]any) map[string]any {
	if data == nil {
		return nil
	}
	out := make(map[string]any, len(data))
	for k, v := range data {
		if IsSecretKey(k) {
			continue
		}
		out[k] = sanitizeValue(v)
	}
	return out
}

func sanitizeValue(v any) any {
	switch tv := v.(type) {
	case map[string]any:
		return SanitizeResponse(tv)
	case []any:
		out := make([]any, len(tv))
		for i, item := range tv {
			out[i] = sanitizeValue(item)
		}
		return out
	default:
		return v
	}
}
