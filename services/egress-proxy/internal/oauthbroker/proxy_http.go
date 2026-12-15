package oauthbroker

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/services/eri/pkg/githubproxy"
	"github.com/azylman/aerial/services/eri/pkg/guard"
)

const (
	// ProxyPrefix is the internal route prefix for proxied OAuth2 and static Bearer MCP calls.
	ProxyPrefix = "/internal/oauth-mcp/"

	maxProxyBodyBytes = 4 << 20 // 4 MiB
	maxScanJSONDepth  = 8
	jsonErrorKey      = "error"
)

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	httpkit.WriteJSON(w, status, map[string]string{jsonErrorKey: msg})
}

// ProxyHandler serves /internal/oauth-mcp/{provider}/..., and
// /internal/oauth-mcp/{provider}/@{account}/... for explicit multi-account routing.
// It injects Bearer credentials, optionally scans outbound bodies for secrets,
// retries at most once on 401 via RefreshIfTokenMatches, and streams the final
// response using githubproxy.StreamResponse.
func ProxyHandler(broker *Broker) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		provider, account, subpath, ok := parseProxyPath(r.URL.Path)
		if !ok {
			writeJSONError(w, http.StatusNotFound, "provider not specified")
			return
		}

		_, pc, acc, err := broker.lookupProviderAccount(provider, account)
		if err != nil {
			if errors.Is(err, ErrUnknownAccount) {
				writeJSONError(w, http.StatusNotFound, "unknown account")
				return
			}
			writeJSONError(w, http.StatusNotFound, "unknown provider")
			return
		}

		body, ok := readAndScanProxyBody(w, r, pc, subpath)
		if !ok {
			return
		}

		token, err := broker.GetAccessToken(r.Context(), provider, acc)
		if err != nil {
			slog.Warn("oauthbroker: failed to obtain provider token",
				"provider", provider,
				"account", acc,
				"phase", "initial",
				"error", sanitizeErrorText(err.Error()),
			)
			writeTokenError(w, err)
			return
		}

		targetURL, err := buildUpstreamURL(pc.UpstreamURL, subpath, r.URL.RawQuery)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid proxy subpath")
			return
		}
		resp, err := broker.doUpstreamRequest(r, targetURL, body, token)
		if err != nil {
			writeJSONError(w, http.StatusBadGateway, "upstream request failed")
			return
		}

		if resp.StatusCode == http.StatusUnauthorized && pc.AuthType == AuthTypeOAuth2 {
			_ = resp.Body.Close()
			refreshedToken, refreshErr := broker.RefreshIfTokenMatches(r.Context(), provider, acc, token)
			if refreshErr != nil {
				slog.Warn("oauthbroker: failed to obtain provider token",
					"provider", provider,
					"account", acc,
					"phase", "retry",
					"error", sanitizeErrorText(refreshErr.Error()),
				)
				writeTokenError(w, refreshErr)
				return
			}
			resp, err = broker.doUpstreamRequest(r, targetURL, body, refreshedToken)
			if err != nil {
				writeJSONError(w, http.StatusBadGateway, "upstream retry failed")
				return
			}
		}
		defer resp.Body.Close()

		githubproxy.StreamResponse(w, resp)
	})
}

func parseProxyPath(p string) (provider, account, subpath string, ok bool) {
	if !strings.HasPrefix(p, ProxyPrefix) {
		return "", "", "", false
	}
	rest := strings.TrimPrefix(p, ProxyPrefix)
	if rest == "" {
		return "", "", "", false
	}
	provider, afterProvider, hasSlash := strings.Cut(rest, "/")
	if provider == "" {
		return "", "", "", false
	}
	if !hasSlash {
		return provider, DefaultAccount, "", true
	}
	if strings.HasPrefix(afterProvider, "@") {
		accSeg, sub, hasSub := strings.Cut(afterProvider[1:], "/")
		if accSeg == "" {
			return "", "", "", false
		}
		if !hasSub {
			return provider, accSeg, "", true
		}
		return provider, accSeg, sub, true
	}
	return provider, DefaultAccount, afterProvider, true
}

func readAndScanProxyBody(w http.ResponseWriter, r *http.Request, pc ProviderConfig, subpath string) ([]byte, bool) {
	var body []byte
	if r.Body != nil {
		var err error
		body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, maxProxyBodyBytes))
		if err != nil {
			if _, isMax := errors.AsType[*http.MaxBytesError](err); isMax {
				writeJSONError(w, http.StatusRequestEntityTooLarge, "request body exceeds 4Mi limit")
				return nil, false
			}
			writeJSONError(w, http.StatusBadRequest, "failed to read request body")
			return nil, false
		}
	}
	if !pc.ShouldScanEgress() {
		return body, true
	}

	decodedBody, ok := decodeScanBody(w, r.Header.Values("Content-Encoding"), body)
	if !ok {
		return nil, false
	}

	parsedQuery, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid query string for egress scan")
		return nil, false
	}

	texts := collectEgressScanTexts(decodedBody, subpath, r.URL.RawQuery, parsedQuery)
	if cats := scanEgressTexts(texts); len(cats) > 0 {
		httpkit.WriteJSON(w, http.StatusForbidden, map[string]any{
			jsonErrorKey: "egress secret scan blocked request",
			"categories": cats,
		})
		return nil, false
	}
	return body, true
}

func decodeScanBody(w http.ResponseWriter, contentEncodings []string, body []byte) ([]byte, bool) {
	var enc string
	for _, raw := range contentEncodings {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if strings.Contains(trimmed, ",") || enc != "" {
			writeJSONError(w, http.StatusUnsupportedMediaType, "multiple content-encoding values not supported for egress scan")
			return nil, false
		}
		enc = strings.ToLower(trimmed)
	}
	if enc == "" || enc == "identity" || len(body) == 0 {
		return body, true
	}
	if enc != "gzip" {
		writeJSONError(w, http.StatusUnsupportedMediaType, "unsupported content-encoding for egress scan")
		return nil, false
	}
	zr, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "failed to decode gzip request body")
		return nil, false
	}
	decoded, err := io.ReadAll(io.LimitReader(zr, maxProxyBodyBytes+1))
	if closeErr := zr.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "failed to decode gzip request body")
		return nil, false
	}
	if len(decoded) > maxProxyBodyBytes {
		writeJSONError(w, http.StatusRequestEntityTooLarge, "decoded request body exceeds 4Mi limit")
		return nil, false
	}
	return decoded, true
}

func collectEgressScanTexts(decodedBody []byte, subpath, rawQuery string, parsedQuery url.Values) []string {
	var texts []string
	if subpath != "" {
		texts = append(texts, subpath)
		if unescaped, err := url.PathUnescape(subpath); err == nil && unescaped != subpath {
			texts = append(texts, unescaped)
		}
	}
	if rawQuery != "" {
		texts = append(texts, rawQuery)
		for k, vv := range parsedQuery {
			texts = append(texts, k)
			texts = append(texts, vv...)
		}
	}
	trimmed := bytes.TrimSpace(decodedBody)
	if len(trimmed) > 0 {
		texts = append(texts, string(trimmed))
		var decoded any
		if json.Unmarshal(trimmed, &decoded) == nil {
			texts = collectJSONScanStrings(decoded, texts, 0)
		}
	}
	return texts
}

func collectJSONScanStrings(v any, out []string, depth int) []string {
	switch val := v.(type) {
	case string:
		out = append(out, val)
		if depth >= maxScanJSONDepth {
			return out
		}
		inner := strings.TrimSpace(val)
		if inner == "" || (inner[0] != '{' && inner[0] != '[' && inner[0] != '"') {
			return out
		}
		var nested any
		if json.Unmarshal([]byte(inner), &nested) == nil {
			out = collectJSONScanStrings(nested, out, depth+1)
		}
	case map[string]any:
		for k, child := range val {
			out = append(out, k)
			out = collectJSONScanStrings(child, out, depth)
		}
	case []any:
		for _, child := range val {
			out = collectJSONScanStrings(child, out, depth)
		}
	}
	return out
}

func scanEgressTexts(texts []string) []string {
	var cats []string
	seen := make(map[string]struct{})
	for _, text := range texts {
		if text == "" {
			continue
		}
		// Replace NUL bytes so crafted "\u0000<secret>" payloads cannot evade
		// guard.ScanPayload's binary-payload check.
		sanitized := strings.ReplaceAll(text, "\x00", " ")
		for _, v := range guard.ScanPayload([]byte(sanitized), "", guard.PushScanPolicy{PublicRepo: true}) {
			if _, exists := seen[v.Category]; !exists {
				seen[v.Category] = struct{}{}
				cats = append(cats, v.Category)
			}
		}
	}
	return cats
}

func buildUpstreamURL(baseURL, subpath, rawQuery string) (string, error) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return "", err
	}
	if subpath != "" {
		trimmed := strings.TrimLeft(subpath, "/")
		for seg := range strings.SplitSeq(trimmed, "/") {
			if seg == "." || seg == ".." {
				return "", oops.In(errDomain).New("path traversal segment rejected")
			}
		}
		u.Path = strings.TrimRight(u.Path, "/") + "/" + trimmed
		u.RawPath = ""
	}
	switch {
	case u.RawQuery != "" && rawQuery != "":
		u.RawQuery = u.RawQuery + "&" + rawQuery
	case rawQuery != "":
		u.RawQuery = rawQuery
	}
	return u.String(), nil
}

func (b *Broker) doUpstreamRequest(orig *http.Request, targetURL string, body []byte, token string) (*http.Response, error) {
	var bodyReader io.Reader
	if len(body) > 0 {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(orig.Context(), orig.Method, targetURL, bodyReader)
	if err != nil {
		return nil, err
	}
	for k, vv := range orig.Header {
		if strings.EqualFold(k, "Authorization") || strings.EqualFold(k, "Connection") || strings.EqualFold(k, "Transfer-Encoding") {
			continue
		}
		for _, v := range vv {
			req.Header.Add(k, v)
		}
	}
	req.Header.Set("Authorization", "Bearer "+token)
	return b.proxyClient.Do(req)
}

func writeTokenError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrUnknownAccount):
		writeJSONError(w, http.StatusNotFound, "unknown account")
	case errors.Is(err, ErrNeedsReauth):
		writeJSONError(w, http.StatusServiceUnavailable, "oauth provider requires re-authorization")
	case errors.Is(err, ErrNotFound):
		writeJSONError(w, http.StatusServiceUnavailable, "oauth provider is not connected")
	case errors.Is(err, ErrMissingCredential), errors.Is(err, ErrStoreUnavailable):
		writeJSONError(w, http.StatusServiceUnavailable, "provider credentials not configured")
	default:
		writeJSONError(w, http.StatusBadGateway, "failed to obtain provider token")
	}
}
