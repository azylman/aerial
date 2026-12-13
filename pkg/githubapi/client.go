package githubapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/githubauth"
)

const errDomain = "pkg.githubapi"

// defaultMaxBytes caps a decoded response body when GetJSON gets maxBytes <= 0.
const defaultMaxBytes = 10 << 20

// maxForbiddenMessageRunes caps GitHub's error message in errors and logs.
const maxForbiddenMessageRunes = 200

// StatusError captures a non-success HTTP status code from the GitHub API.
// RateLimited is set when githubauth.IsRateLimited classified the response
// as a rate limit (429, or 403 with remaining 0 or Retry-After).
type StatusError struct {
	StatusCode  int
	Message     string
	RateLimited bool
	RetryAfter  time.Duration
}

func (e *StatusError) Error() string {
	return e.Message
}

// RateLimitDelay extracts the rate-limit retry delay from err if it wraps or is
// a rate-limited StatusError.
func RateLimitDelay(err error) (time.Duration, bool) {
	var se *StatusError
	if errors.As(err, &se) && se.RateLimited {
		return se.RetryAfter, true
	}
	return 0, false
}

// GetJSON executes req with client (http.DefaultClient when nil) and decodes
// the JSON response body, read up to maxBytes (10 MiB when maxBytes <= 0),
// into out. Rate-limited responses and plain 403s return a *StatusError
// carrying the classification; any other non-200 returns a *StatusError
// "github api returned status N".
func GetJSON(ctx context.Context, client *http.Client, req *http.Request, maxBytes int64, out any) error {
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "github api request failed")
	}
	defer resp.Body.Close()

	if forbiddenErr := classifyForbidden(ctx, resp, req.URL.Path); forbiddenErr != nil {
		return forbiddenErr
	}
	if resp.StatusCode != http.StatusOK {
		return &StatusError{
			StatusCode: resp.StatusCode,
			Message:    fmt.Sprintf("github api returned status %d", resp.StatusCode),
		}
	}
	if maxBytes <= 0 {
		maxBytes = defaultMaxBytes
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "read github api response")
	}
	if err := json.Unmarshal(body, out); err != nil {
		return oops.In(errDomain).Wrapf(err, "unmarshal github api response")
	}
	return nil
}

// classifyForbidden returns a *StatusError for a rate-limited response (any
// 429, or a 403 githubauth.IsRateLimited flags) or a plain 403 permission
// error, and nil otherwise. A plain 403 logs GitHub's JSON message, capped;
// the request headers (and so the credential) are never logged.
func classifyForbidden(ctx context.Context, resp *http.Response, path string) error {
	if githubauth.IsRateLimited(resp) {
		return &StatusError{
			StatusCode:  resp.StatusCode,
			Message:     fmt.Sprintf("github api rate limit (status %d, remaining: %s)", resp.StatusCode, resp.Header.Get("X-Ratelimit-Remaining")),
			RateLimited: true,
			RetryAfter:  githubauth.RateLimitDelay(resp, time.Now()),
		}
	}
	if resp.StatusCode != http.StatusForbidden {
		return nil
	}
	msg := ExtractErrorMessage(resp.Body, maxForbiddenMessageRunes)
	slog.WarnContext(ctx, "[githubapi] forbidden", "path", path, "message", msg)
	return &StatusError{
		StatusCode: resp.StatusCode,
		Message:    "github api forbidden (status 403): " + msg,
	}
}

// ExtractErrorMessage reads up to 64 KiB from body, extracts GitHub's JSON
// "message" field, collapses whitespace, and caps the result at maxRunes
// (defaulting to 200 when maxRunes <= 0). Non-JSON bodies, read/unmarshal
// errors, and blank messages yield an empty string so raw response bytes never
// reach callers or logs.
func ExtractErrorMessage(body io.Reader, maxRunes int) string {
	if body == nil {
		return ""
	}
	if maxRunes <= 0 {
		maxRunes = maxForbiddenMessageRunes
	}
	raw, err := io.ReadAll(io.LimitReader(body, 64<<10))
	if err != nil {
		return ""
	}
	var parsed struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		return ""
	}
	msg := strings.Join(strings.Fields(parsed.Message), " ")
	if r := []rune(msg); len(r) > maxRunes {
		msg = string(r[:maxRunes])
	}
	return msg
}

// EnablePRAutoMerge enables squash auto-merge on the GitHub pull request
// identified by nodeID via the GraphQL API. It is a no-op returning nil when
// client is nil or trimmed nodeID is empty.
func EnablePRAutoMerge(ctx context.Context, client *http.Client, apiURL, token, nodeID string) error {
	nodeID = strings.TrimSpace(nodeID)
	if client == nil || nodeID == "" {
		return nil
	}
	payload, err := json.Marshal(map[string]any{
		"query": `mutation($input: EnablePullRequestAutoMergeInput!) {
			enablePullRequestAutoMerge(input: $input) {
				pullRequest {
					autoMergeRequest {
						enabledAt
						mergeMethod
					}
				}
			}
		}`,
		"variables": map[string]any{
			"input": map[string]string{
				"pullRequestId": nodeID,
				"mergeMethod":   "SQUASH",
			},
		},
	})
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "marshal enable auto-merge payload")
	}
	req, err := NewRequest(ctx, apiURL, token, http.MethodPost, "/graphql", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if forbiddenErr := classifyForbidden(ctx, resp, "/graphql"); forbiddenErr != nil {
		return forbiddenErr
	}
	if resp.StatusCode >= http.StatusBadRequest {
		return &StatusError{
			StatusCode: resp.StatusCode,
			Message:    fmt.Sprintf("enable auto-merge returned HTTP status %d", resp.StatusCode),
		}
	}
	var res struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&res); err == nil && len(res.Errors) > 0 {
		return &StatusError{
			StatusCode: http.StatusUnprocessableEntity,
			Message:    "enable auto-merge GraphQL error: " + res.Errors[0].Message,
		}
	}
	return nil
}

// IsTrustedPRAuthor reports whether a PR author is trusted to trigger
// privileged repository automation (auto-merge, Vanadis build attachment).
func IsTrustedPRAuthor(login, association, owner string, extraTrustedLogins ...string) bool {
	if cleanLogin := strings.TrimSpace(login); cleanLogin != "" {
		if strings.EqualFold(cleanLogin, owner) || strings.EqualFold(cleanLogin, "aerial-synapse[bot]") {
			return true
		}
		for _, extra := range extraTrustedLogins {
			if cleanExtra := strings.TrimSpace(extra); cleanExtra != "" && strings.EqualFold(cleanLogin, cleanExtra) {
				return true
			}
		}
	}
	switch strings.ToUpper(strings.TrimSpace(association)) {
	case "OWNER", "MEMBER", "COLLABORATOR":
		return true
	default:
		return false
	}
}

// IsSameRepoPR reports whether a PR's head and base repositories both match
// fullRepo (case-insensitively after trimming whitespace), returning false if
// fullRepo is empty.
func IsSameRepoPR(headFullName, baseFullName, fullRepo string) bool {
	cleanRepo := strings.TrimSpace(fullRepo)
	if cleanRepo == "" {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(headFullName), cleanRepo) &&
		strings.EqualFold(strings.TrimSpace(baseFullName), cleanRepo)
}
