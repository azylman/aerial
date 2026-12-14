package githubapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/githubapitest"
)

func TestGetJSON(t *testing.T) {
	t.Parallel()
	longMsg := strings.Repeat("é", 250)
	tests := []struct {
		name            string
		fixture         githubapitest.Response
		maxBytes        int64
		nilClient       bool
		closedServer    bool
		wantID          int
		wantStatus      int
		wantRateLimited bool
		wantRetryAfter  time.Duration
		wantMessage     string
		wantErrSub      string
	}{
		{name: "200 decodes body", fixture: githubapitest.Response{Status: 200, Body: `{"id":7}`}, maxBytes: 1 << 20, wantID: 7},
		{name: "zero maxBytes uses 10 MiB default", fixture: githubapitest.Response{Status: 200, Body: `{"id":8}`}, maxBytes: 0, wantID: 8},
		{name: "nil client uses default client", fixture: githubapitest.Response{Status: 200, Body: `{"id":9}`}, maxBytes: 1 << 20, nilClient: true, wantID: 9},
		{name: "maxBytes truncation fails decode", fixture: githubapitest.Response{Status: 200, Body: `{"id":10}`}, maxBytes: 3, wantErrSub: "unmarshal github api response"},
		{name: "malformed JSON fails decode", fixture: githubapitest.Response{Status: 200, Body: `{not json`}, maxBytes: 1 << 20, wantErrSub: "unmarshal github api response"},
		{name: "closed server is a request error", fixture: githubapitest.Response{Status: 200}, maxBytes: 1 << 20, closedServer: true, wantErrSub: "github api request failed"},
		{name: "404 is a status error", fixture: githubapitest.Response{Status: 404}, maxBytes: 1 << 20, wantStatus: 404, wantMessage: "github api returned status 404"},
		{name: "500 is a status error", fixture: githubapitest.Response{Status: 500}, maxBytes: 1 << 20, wantStatus: 500, wantMessage: "github api returned status 500"},
		{name: "403 with zero remaining is a rate limit", fixture: githubapitest.Response{Status: 403, Remaining: "0", Body: `{"message":"API rate limit exceeded"}`}, wantStatus: 403, wantRateLimited: true, wantRetryAfter: time.Minute, wantMessage: "github api rate limit (status 403, remaining: 0)"},
		{name: "403 with Retry-After is a secondary rate limit", fixture: githubapitest.Response{Status: 403, Remaining: "12", RetryAfter: "60"}, wantStatus: 403, wantRateLimited: true, wantRetryAfter: 60 * time.Second, wantMessage: "github api rate limit (status 403, remaining: 12)"},
		{name: "429 is a rate limit", fixture: githubapitest.Response{Status: 429}, wantStatus: 429, wantRateLimited: true, wantRetryAfter: time.Minute, wantMessage: "github api rate limit (status 429, remaining: )"},
		{name: "plain 403 carries GitHub's message", fixture: githubapitest.Response{Status: 403, Remaining: "4999", Body: `{"message":"Resource not accessible by integration"}`}, wantStatus: 403, wantMessage: "github api forbidden (status 403): Resource not accessible by integration"},
		{name: "plain 403 message capped at 200 runes", fixture: githubapitest.Response{Status: 403, Body: `{"message":"` + longMsg + `"}`}, wantStatus: 403, wantMessage: "github api forbidden (status 403): " + strings.Repeat("é", 200)},
		{name: "plain 403 with non-JSON body omits raw bytes", fixture: githubapitest.Response{Status: 403, Body: "<html>nope</html>"}, wantStatus: 403, wantMessage: "github api forbidden (status 403): "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			api := githubapitest.New(t, map[string][]githubapitest.Response{"GET /f": {tc.fixture}})
			client := api.Client()
			if tc.nilClient {
				client = nil
			}
			req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, api.URL()+"/f", http.NoBody)
			require.NoError(t, err, "new request")
			if tc.closedServer {
				api.Close()
			}
			var out struct {
				ID int `json:"id"`
			}
			got := describeGetJSON(GetJSON(context.Background(), client, req, tc.maxBytes, &out), out.ID)
			want := getJSONResult{id: tc.wantID, status: tc.wantStatus, rateLimited: tc.wantRateLimited, retryAfter: tc.wantRetryAfter, message: tc.wantMessage}
			if tc.wantErrSub != "" && strings.Contains(got.plainErr, tc.wantErrSub) {
				want.plainErr = got.plainErr
			}
			assert.Equal(t, want, got, "GetJSON result (error containing %q)", tc.wantErrSub)
		})
	}
}

// getJSONResult flattens one GetJSON outcome for a single comparison.
type getJSONResult struct {
	id          int
	status      int
	rateLimited bool
	retryAfter  time.Duration
	message     string
	plainErr    string
}

func describeGetJSON(err error, id int) getJSONResult {
	if statusErr, ok := errors.AsType[*StatusError](err); ok {
		return getJSONResult{status: statusErr.StatusCode, rateLimited: statusErr.RateLimited, retryAfter: statusErr.RetryAfter, message: statusErr.Error()}
	}
	if err != nil {
		return getJSONResult{plainErr: err.Error()}
	}
	return getJSONResult{id: id}
}

// failingReader errors on every read.
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("read failed") }

func TestExtractErrorMessage(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		body     io.Reader
		maxRunes int
		want     string
	}{
		{name: "json message whitespace collapsed", body: strings.NewReader(`{"message":"  denied\n\tby   policy  "}`), maxRunes: 200, want: "denied by policy"},
		{name: "blank message returns empty", body: strings.NewReader(`{"message":"   \n\t  "}`), maxRunes: 200, want: ""},
		{name: "missing message field", body: strings.NewReader(`{"documentation_url":"x"}`), maxRunes: 200, want: ""},
		{name: "non-json body", body: strings.NewReader("plain text"), maxRunes: 200, want: ""},
		{name: "nil body", body: nil, maxRunes: 200, want: ""},
		{name: "read error", body: failingReader{}, maxRunes: 200, want: ""},
		{name: "truncates to maxRunes", body: strings.NewReader(`{"message":"` + strings.Repeat("é", 15) + `"}`), maxRunes: 10, want: strings.Repeat("é", 10)},
		{name: "non-positive maxRunes defaults to 200", body: strings.NewReader(`{"message":"` + strings.Repeat("é", 250) + `"}`), maxRunes: 0, want: strings.Repeat("é", 200)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, ExtractErrorMessage(tc.body, tc.maxRunes), "ExtractErrorMessage")
		})
	}
}

func TestEnablePRAutoMergeNoOp(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		nilClient bool
		nodeID    string
	}{
		{name: "nil client is a no-op", nilClient: true, nodeID: "PR_123"},
		{name: "empty nodeID is a no-op", nodeID: "   "},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			api := githubapitest.New(t, nil)
			client := api.Client()
			if tc.nilClient {
				client = nil
			}
			require.NoError(t, EnablePRAutoMerge(context.Background(), client, api.URL(), "tok", tc.nodeID), "EnablePRAutoMerge")
			require.Empty(t, api.Requests(), "requests")
		})
	}
}

func TestEnablePRAutoMerge(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		nodeID     string
		fixture    githubapitest.Response
		wantErrSub string
	}{
		{
			name:    "200 success",
			nodeID:  "  PR_123  ",
			fixture: githubapitest.Response{Status: http.StatusOK, Body: `{"data":{"enablePullRequestAutoMerge":{"pullRequest":{"autoMergeRequest":{"enabledAt":"2026-11-22T00:00:00Z","mergeMethod":"SQUASH"}}}}}`},
		},
		{
			name:       "200 with GraphQL errors",
			nodeID:     "PR_123",
			fixture:    githubapitest.Response{Status: http.StatusOK, Body: `{"errors":[{"message":"Pull request is in clean status"}]}`},
			wantErrSub: "enable auto-merge GraphQL error: Pull request is in clean status",
		},
		{
			name:       "HTTP 400 error",
			nodeID:     "PR_123",
			fixture:    githubapitest.Response{Status: http.StatusBadRequest, Body: `{"message":"bad request"}`},
			wantErrSub: "enable auto-merge returned HTTP status 400",
		},
		{
			name:       "HTTP 500 error",
			nodeID:     "PR_123",
			fixture:    githubapitest.Response{Status: http.StatusInternalServerError},
			wantErrSub: "enable auto-merge returned HTTP status 500",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			api := githubapitest.New(t, map[string][]githubapitest.Response{"POST /graphql": {tc.fixture}})
			err := EnablePRAutoMerge(context.Background(), api.Client(), api.URL(), "tok", tc.nodeID)
			if tc.wantErrSub != "" {
				require.ErrorContains(t, err, tc.wantErrSub, "EnablePRAutoMerge")
				return
			}
			require.NoError(t, err, "EnablePRAutoMerge")
			reqs := api.Requests()
			require.Len(t, reqs, 1, "requests")
			assert.Equal(t, "Bearer tok", reqs[0].Auth, "Auth")
			var sent struct {
				Query     string `json:"query"`
				Variables struct {
					Input struct {
						PullRequestID string `json:"pullRequestId"`
						MergeMethod   string `json:"mergeMethod"`
					} `json:"input"`
				} `json:"variables"`
			}
			require.NoError(t, json.Unmarshal([]byte(reqs[0].Body), &sent), "unmarshal request body")
			assert.Contains(t, sent.Query, "enablePullRequestAutoMerge", "query")
			assert.Equal(t, "PR_123", sent.Variables.Input.PullRequestID, "pullRequestId")
			assert.Equal(t, "SQUASH", sent.Variables.Input.MergeMethod, "mergeMethod")
		})
	}
}

func TestRateLimitDelay(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		err       error
		wantDelay time.Duration
		wantOK    bool
	}{
		{name: "nil error", err: nil, wantDelay: 0, wantOK: false},
		{name: "generic error", err: errors.New("boom"), wantDelay: 0, wantOK: false},
		{name: "non-rate-limited status error", err: &StatusError{StatusCode: 404, Message: "not found"}, wantDelay: 0, wantOK: false},
		{name: "rate-limited status error", err: &StatusError{StatusCode: 429, RateLimited: true, RetryAfter: 45 * time.Second}, wantDelay: 45 * time.Second, wantOK: true},
		{name: "wrapped rate-limited error", err: fmt.Errorf("outer: %w", &StatusError{StatusCode: 403, RateLimited: true, RetryAfter: 90 * time.Second}), wantDelay: 90 * time.Second, wantOK: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gotDelay, gotOK := RateLimitDelay(tc.err)
			require.Equal(t, tc.wantDelay, gotDelay, "RateLimitDelay() delay")
			require.Equal(t, tc.wantOK, gotOK, "RateLimitDelay() ok")
		})
	}
}

func TestIsSameRepoPR(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		headFullName string
		baseFullName string
		fullRepo     string
		want         bool
	}{
		{name: "exact match", headFullName: "owner/repo", baseFullName: "owner/repo", fullRepo: "owner/repo", want: true},
		{name: "case-insensitive and trimmed match", headFullName: "  Owner/Repo ", baseFullName: " OWNER/repo\t", fullRepo: " owner/Repo ", want: true},
		{name: "empty fullRepo rejected", headFullName: "owner/repo", baseFullName: "owner/repo", fullRepo: "", want: false},
		{name: "whitespace fullRepo rejected even when head and base empty", headFullName: "", baseFullName: "", fullRepo: "   ", want: false},
		{name: "cross-repo fork head rejected", headFullName: "contributor/repo", baseFullName: "owner/repo", fullRepo: "owner/repo", want: false},
		{name: "base mismatch rejected", headFullName: "owner/repo", baseFullName: "other/repo", fullRepo: "owner/repo", want: false},
		{name: "empty head rejected", headFullName: "", baseFullName: "owner/repo", fullRepo: "owner/repo", want: false},
		{name: "empty base rejected", headFullName: "owner/repo", baseFullName: "", fullRepo: "owner/repo", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, IsSameRepoPR(tc.headFullName, tc.baseFullName, tc.fullRepo), "IsSameRepoPR")
		})
	}
}

func TestIsTrustedPRAuthor(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		login       string
		association string
		owner       string
		extra       []string
		want        bool
	}{
		{name: "owner login", login: "owner", association: "NONE", owner: "owner", want: true},
		{name: "unconfigured bot login rejected", login: "aerial-synapse[bot]", association: "NONE", owner: "owner", want: false},
		{name: "member association", login: "teammate", association: "MEMBER", owner: "owner", want: true},
		{name: "collaborator association", login: "teammate", association: "COLLABORATOR", owner: "owner", want: true},
		{name: "owner association", login: "teammate", association: "OWNER", owner: "owner", want: true},
		{name: "extra trusted login exact", login: "custom-app[bot]", association: "NONE", owner: "owner", extra: []string{"custom-app[bot]"}, want: true},
		{name: "extra trusted login case insensitive and trimmed", login: "  Custom-App[Bot] ", association: "NONE", owner: "owner", extra: []string{"", "   ", "  custom-app[bot]  "}, want: true},
		{name: "extra trusted login non-match", login: "other-app[bot]", association: "NONE", owner: "owner", extra: []string{"custom-app[bot]"}, want: false},
		{name: "empty login with empty extra rejected", login: "", association: "NONE", owner: "owner", extra: []string{""}, want: false},
		{name: "stranger rejected", login: "stranger", association: "NONE", owner: "owner", want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, IsTrustedPRAuthor(tc.login, tc.association, tc.owner, tc.extra...))
		})
	}
}
