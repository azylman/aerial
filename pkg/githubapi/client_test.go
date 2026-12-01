package githubapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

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
			if err != nil {
				t.Fatalf("new request: %v", err)
			}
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
			if got != want {
				t.Errorf("GetJSON result = %+v, want %+v (error containing %q)", got, want, tc.wantErrSub)
			}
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
			if got := ExtractErrorMessage(tc.body, tc.maxRunes); got != tc.want {
				t.Errorf("ExtractErrorMessage = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestEnablePRAutoMerge(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		nilClient  bool
		nodeID     string
		fixture    githubapitest.Response
		wantErrSub string
	}{
		{name: "nil client is a no-op", nilClient: true, nodeID: "PR_123"},
		{name: "empty nodeID is a no-op", nodeID: "   "},
		{
			name:    "200 success",
			nodeID:  "PR_123",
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
			if tc.nilClient || strings.TrimSpace(tc.nodeID) == "" {
				var client *http.Client
				if !tc.nilClient {
					client = githubapitest.New(t, nil).Client()
				}
				if err := EnablePRAutoMerge(context.Background(), client, "http://unused.local", "tok", tc.nodeID); err != nil {
					t.Fatalf("EnablePRAutoMerge error = %v, want nil", err)
				}
				return
			}
			api := githubapitest.New(t, map[string][]githubapitest.Response{"POST /graphql": {tc.fixture}})
			err := EnablePRAutoMerge(context.Background(), api.Client(), api.URL(), "tok", tc.nodeID)
			if tc.wantErrSub == "" {
				if err != nil {
					t.Fatalf("EnablePRAutoMerge error = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErrSub) {
				t.Fatalf("EnablePRAutoMerge error = %v, want substring %q", err, tc.wantErrSub)
			}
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
			if gotDelay != tc.wantDelay || gotOK != tc.wantOK {
				t.Fatalf("RateLimitDelay() = (%v, %v), want (%v, %v)", gotDelay, gotOK, tc.wantDelay, tc.wantOK)
			}
		})
	}
}
