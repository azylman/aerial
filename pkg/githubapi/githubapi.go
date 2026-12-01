// Package githubapi builds authenticated GitHub REST API requests (Bearer token,
// application/vnd.github+json) and
// classifies retryable responses for every Aerial service that talks to GitHub.
package githubapi

import (
	"context"
	"io"
	"net/http"
	"strings"

	"github.com/azylman/aerial/pkg/githubauth"
)

// DefaultAPIURL is the public GitHub REST API base URL.
const DefaultAPIURL = "https://api.github.com"

// APIVersion is the GitHub REST API version header sent on every request.
const APIVersion = "2022-11-28"

// NewRequest builds a GitHub REST API request for path relative to apiURL.
// An empty apiURL uses DefaultAPIURL and trailing slashes are dropped. The
// request accepts application/vnd.github+json, sets X-Github-Api-Version, and
// carries a Bearer token when token is non-empty.
func NewRequest(ctx context.Context, apiURL, token, method, path string, body io.Reader) (*http.Request, error) {
	base := strings.TrimSpace(apiURL)
	if base == "" {
		base = DefaultAPIURL
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-Github-Api-Version", APIVersion)
	if t := strings.TrimSpace(token); t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	}
	return req, nil
}

// IsRetryable reports whether a GitHub response warrants a retry: 5xx, 429,
// or a 403 that carries Retry-After or an exhausted rate limit.
func IsRetryable(resp *http.Response) bool {
	if resp == nil {
		return false
	}
	return githubauth.IsRateLimited(resp) || resp.StatusCode >= http.StatusInternalServerError
}
