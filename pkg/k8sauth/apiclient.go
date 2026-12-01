package k8sauth

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// DefaultCAPath is the standard mounted path for the Kubernetes ServiceAccount CA bundle.
const DefaultCAPath = "/var/run/secrets/kubernetes.io/serviceaccount/ca.crt"

const (
	defaultAPIServerTimeout       = 15 * time.Second
	defaultMaxResponseBytes int64 = 64 << 20
	maxErrorBodyBytes             = 512
)

// InClusterAPIServer constructs the HTTPS Kubernetes API server base URL from
// KUBERNETES_SERVICE_HOST and KUBERNETES_SERVICE_PORT. Returns "" when either
// value is empty after trimming whitespace.
func InClusterAPIServer(host, port string) string {
	host = strings.TrimSpace(host)
	port = strings.TrimSpace(port)
	if host == "" || port == "" {
		return ""
	}
	return "https://" + net.JoinHostPort(host, port)
}

// APIStatusError represents a non-2xx HTTP status returned by the Kubernetes API server.
type APIStatusError struct {
	StatusCode int
	Method     string
	Path       string
	Body       string
}

func (e *APIStatusError) Error() string {
	if e.Body != "" {
		return fmt.Sprintf("kube %s %s returned status %d: %s", e.Method, e.Path, e.StatusCode, e.Body)
	}
	return fmt.Sprintf("kube %s %s returned status %d", e.Method, e.Path, e.StatusCode)
}

// IsNotFound reports whether err is or wraps an *APIStatusError with HTTP 404 Not Found.
func IsNotFound(err error) bool {
	statusErr, ok := errors.AsType[*APIStatusError](err)
	return ok && statusErr.StatusCode == http.StatusNotFound
}

// DoJSON executes a stateless Kubernetes JSON HTTP request and returns the bounded response body.
// Non-2xx responses return *APIStatusError with Path taken from req.URL.Path and Body truncated to 512 bytes.
func DoJSON(ctx context.Context, client *http.Client, method, endpoint, contentType, bearerToken string, body []byte, maxBytes int64) ([]byte, error) {
	if client == nil {
		client = http.DefaultClient
	}
	if maxBytes <= 0 {
		maxBytes = defaultMaxResponseBytes
	}

	var reqBody io.Reader = http.NoBody
	if body != nil {
		reqBody = bytes.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, endpoint, reqBody)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+bearerToken)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("execute request: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		errBody := strings.TrimSpace(string(respBody))
		if len(errBody) > maxErrorBodyBytes {
			errBody = errBody[:maxErrorBodyBytes] + "..."
		}
		return nil, &APIStatusError{
			StatusCode: resp.StatusCode,
			Method:     method,
			Path:       req.URL.Path,
			Body:       errBody,
		}
	}
	return respBody, nil
}

// NewAPIServerClient returns the HTTP client for talking to apiServer. A
// non-https apiServer gets base unchanged (a 15s client when base is nil). An
// https apiServer gets a new client with base's timeout (15s when base is nil)
// and a dedicated transport trusting the CA bundle at caPath when it loads.
// Build it once per API server and reuse it; never per request.
func NewAPIServerClient(apiServer string, base *http.Client, caPath string) *http.Client {
	timeout := defaultAPIServerTimeout
	if base != nil {
		timeout = base.Timeout
	}
	if !strings.HasPrefix(apiServer, "https://") {
		if base != nil {
			return base
		}
		return &http.Client{Timeout: timeout}
	}
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   5 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		IdleConnTimeout: 90 * time.Second,
	}
	if rootCAs := LoadCAPool(caPath); rootCAs != nil {
		transport.TLSClientConfig = &tls.Config{RootCAs: rootCAs, MinVersion: tls.VersionTLS12}
	}
	return &http.Client{Timeout: timeout, Transport: transport}
}
