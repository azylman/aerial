package oauthbroker

import (
	"bytes"
	"errors"
	"io"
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
	jsonErrorKey      = "error"
)

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	httpkit.WriteJSON(w, status, map[string]string{jsonErrorKey: msg})
}

// ProxyHandler serves /internal/oauth-mcp/{provider} and /internal/oauth-mcp/{provider}/...
// It injects Bearer credentials, optionally scans outbound bodies for secrets,
// retries at most once on 401 via RefreshIfTokenMatches, and streams the final
// response using githubproxy.StreamResponse.
func ProxyHandler(broker *Broker) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		provider, subpath, ok := parseProxyPath(r.URL.Path)
		if !ok {
			writeJSONError(w, http.StatusNotFound, "provider not specified")
			return
		}

		_, pc, err := broker.lookupProvider(provider)
		if err != nil {
			writeJSONError(w, http.StatusNotFound, "unknown provider")
			return
		}

		body, ok := readAndScanProxyBody(w, r, pc)
		if !ok {
			return
		}

		token, err := broker.GetAccessToken(r.Context(), provider)
		if err != nil {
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
			refreshedToken, refreshErr := broker.RefreshIfTokenMatches(r.Context(), provider, token)
			if refreshErr != nil {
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

func parseProxyPath(p string) (provider, subpath string, ok bool) {
	if !strings.HasPrefix(p, ProxyPrefix) {
		return "", "", false
	}
	rest := strings.TrimPrefix(p, ProxyPrefix)
	if rest == "" {
		return "", "", false
	}
	provider, subpath, hasSlash := strings.Cut(rest, "/")
	if provider == "" {
		return "", "", false
	}
	if !hasSlash {
		return provider, "", true
	}
	return provider, subpath, true
}

func readAndScanProxyBody(w http.ResponseWriter, r *http.Request, pc ProviderConfig) ([]byte, bool) {
	if r.Body == nil {
		return nil, true
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxProxyBodyBytes))
	if err != nil {
		if _, isMax := errors.AsType[*http.MaxBytesError](err); isMax {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "request body exceeds 4Mi limit")
			return nil, false
		}
		writeJSONError(w, http.StatusBadRequest, "failed to read request body")
		return nil, false
	}
	if pc.ShouldScanEgress() && len(body) > 0 {
		violations := guard.ScanPayload(body, "", guard.PushScanPolicy{PublicRepo: true})
		if len(violations) > 0 {
			cats := make([]string, 0, len(violations))
			seen := make(map[string]struct{}, len(violations))
			for _, v := range violations {
				if _, exists := seen[v.Category]; !exists {
					seen[v.Category] = struct{}{}
					cats = append(cats, v.Category)
				}
			}
			httpkit.WriteJSON(w, http.StatusForbidden, map[string]any{
				jsonErrorKey: "egress secret scan blocked request",
				"categories": cats,
			})
			return nil, false
		}
	}
	return body, true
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
