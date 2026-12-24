package prstate

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/githubapitest"
)

// apiResponse is one canned response of the shared fake GitHub API.
type apiResponse = githubapitest.Response

// newFakeGitHub starts the shared fake GitHub API with routes and returns a
// client on it.
func newFakeGitHub(t *testing.T, routes map[string][]apiResponse) (*GitHubClient, *githubapitest.Server) {
	t.Helper()
	api := githubapitest.New(t, routes)
	return NewGitHubClient(api.Client(), api.URL()+"/", "tok"), api
}

// newFakeGitHubClient starts the shared fake GitHub API with routes and returns only the client.
func newFakeGitHubClient(t *testing.T, routes map[string][]apiResponse) *GitHubClient {
	t.Helper()
	api := githubapitest.New(t, routes)
	return NewGitHubClient(api.Client(), api.URL()+"/", "tok")
}

const (
	updateBranchRoute = "PUT /repos/azylman/aerial/pulls/7/update-branch"
	openPRsRoute      = "GET /repos/azylman/aerial/pulls?state=open&base=main&sort=created&direction=asc&per_page=100"
	pr7Route          = "GET /repos/azylman/aerial/pulls/7"
	checksRoute       = "GET /repos/azylman/aerial/commits/h1/check-runs?per_page=100"
	statusRoute       = "GET /repos/azylman/aerial/commits/h1/status?per_page=100&page=1"
	rerunRoute        = "POST /repos/azylman/aerial/actions/runs/55/rerun-failed-jobs"
)

func TestNewGitHubClient(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		apiURL    string
		token     string
		wantURL   string
		wantToken string
	}{
		{name: "empty url targets api.github.com", apiURL: " ", token: " t1 ", wantURL: "https://api.github.com", wantToken: "t1"},
		{name: "trailing slash trimmed", apiURL: "http://gh.local/", wantURL: "http://gh.local"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := NewGitHubClient(nil, tc.apiURL, tc.token)
			require.Equal(t, tc.wantURL, c.apiURL)
			require.Equal(t, tc.wantToken, c.token)
			require.NotNil(t, c.http)
		})
	}
}

func TestGitHubClientDo(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		token           string
		method          string
		body            string
		wantAuth        string
		wantAccept      string
		wantContentType string
	}{
		{name: "get carries bearer token and github json accept", token: "tok", method: http.MethodGet, wantAuth: "Bearer tok", wantAccept: "application/vnd.github+json"},
		{name: "body sets json content type", token: "tok", method: http.MethodPut, body: `{"a":1}`, wantAuth: "Bearer tok", wantAccept: "application/vnd.github+json", wantContentType: "application/json"},
		{name: "empty token sends no authorization", method: http.MethodGet, wantAccept: "application/vnd.github+json"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			api := githubapitest.New(t, map[string][]apiResponse{tc.method + " /x": {{Body: "{}"}}})
			var body io.Reader
			if tc.body != "" {
				body = strings.NewReader(tc.body)
			}
			status, _, gerr := NewGitHubClient(api.Client(), api.URL(), tc.token).do(context.Background(), tc.method, "/x", body, 1<<10)
			require.Nil(t, gerr)
			require.Equal(t, http.StatusOK, status)
			require.Equal(t, []githubapitest.Request{{Method: tc.method, Path: "/x", Auth: tc.wantAuth, Accept: tc.wantAccept, ContentType: tc.wantContentType, Body: tc.body}}, api.Requests())
		})
	}
}

func TestGitHubErrorClassification(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		err           *GitHubError
		wantRetryable bool
		wantNotFound  bool
		wantMessage   string
	}{
		{name: "nil error", err: nil},
		{name: "transport failure retries", err: &GitHubError{Message: "dial"}, wantRetryable: true, wantMessage: "dial"},
		{name: "rate limit retries", err: &GitHubError{Status: 403, RateLimited: true, RetryAfter: 45 * time.Second, Message: "rl"}, wantRetryable: true, wantMessage: "rl"},
		{name: "server error retries", err: &GitHubError{Status: 502, Message: "bad gateway"}, wantRetryable: true, wantMessage: "bad gateway"},
		{name: "not found is terminal", err: &GitHubError{Status: 404, Message: "nf"}, wantNotFound: true, wantMessage: "nf"},
		{name: "validation is terminal", err: &GitHubError{Status: 422, Message: "invalid"}, wantMessage: "invalid"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.wantRetryable, tc.err.Retryable())
			require.Equal(t, tc.wantNotFound, tc.err.NotFound())
			if tc.err != nil {
				require.Equal(t, tc.wantMessage, tc.err.Error())
			}
		})
	}
}

func TestClassifyUpdateBranch(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		status      int
		body        string
		want        UpdateBranchOutcome
		wantErrCode int
	}{
		{name: "accepted updates", status: 202, want: UpdateBranchUpdated},
		{name: "ok updates", status: 200, want: UpdateBranchUpdated},
		{name: "409 conflicts", status: 409, want: UpdateBranchConflict},
		{name: "422 merge conflict", status: 422, body: `{"message":"merge Conflict"}`, want: UpdateBranchConflict},
		{name: "422 no new commits is up to date", status: 422, body: `{"message":"There are no new commits on the base branch."}`, want: UpdateBranchUpToDate},
		{name: "head ref missing", status: 422, body: `{"message":"Head ref does not exist"}`, want: UpdateBranchHeadMissing},
		{name: "other 422 is a terminal error", status: 422, body: `{"message":"expected_head_sha mismatch"}`, wantErrCode: 422},
		{name: "server error", status: 500, body: "boom", wantErrCode: 500},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, gerr := classifyUpdateBranch(tc.status, tc.body)
			require.Equal(t, tc.want, got)
			if tc.wantErrCode == 0 {
				require.Nil(t, gerr)
				return
			}
			require.Equal(t, tc.wantErrCode, gerr.Status)
		})
	}
}

func TestGitHubClientUpdateBranch(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		repo            string
		prNumber        int
		routes          map[string][]apiResponse
		want            UpdateBranchOutcome
		wantErrStatus   int
		wantRateLimited bool
		wantRetryAfter  time.Duration
		wantRequests    int
		wantMessage     string
	}{
		{name: "accepted", repo: "azylman/aerial", prNumber: 7, routes: map[string][]apiResponse{updateBranchRoute: {{Status: 202}}}, want: UpdateBranchUpdated, wantRequests: 1},
		{name: "conflict", repo: "azylman/aerial", prNumber: 7, routes: map[string][]apiResponse{updateBranchRoute: {{Status: 409}}}, want: UpdateBranchConflict, wantRequests: 1},
		{
			name: "rate limited", repo: "azylman/aerial", prNumber: 7, routes: map[string][]apiResponse{updateBranchRoute: {{Status: 403, Remaining: "0", Body: `{"message":"API rate limit exceeded for installation."}`}}},
			wantErrStatus: 403, wantRateLimited: true, wantRetryAfter: time.Minute, wantRequests: 1, wantMessage: "github api rate limited (status 403, remaining: 0): API rate limit exceeded for installation.",
		},
		{
			name: "secondary rate limit", repo: "azylman/aerial", prNumber: 7, routes: map[string][]apiResponse{updateBranchRoute: {{Status: 403, RetryAfter: "60", Body: `{"message":"You have exceeded a secondary rate limit."}`}}},
			wantErrStatus: 403, wantRateLimited: true, wantRetryAfter: 60 * time.Second, wantRequests: 1, wantMessage: "github api rate limited (status 403, remaining: ): You have exceeded a secondary rate limit.",
		},
		{
			name: "permission 403 is terminal with github message", repo: "azylman/aerial", prNumber: 7, routes: map[string][]apiResponse{updateBranchRoute: {{Status: 403, Remaining: "4999", Body: `{"message":"Resource not accessible by integration","documentation_url":"https://docs.github.com"}`}}},
			wantErrStatus: 403, wantRequests: 1, wantMessage: "github api forbidden PUT /repos/azylman/aerial/pulls/7/update-branch (status 403): Resource not accessible by integration",
		},
		{
			name: "403 without json body", repo: "azylman/aerial", prNumber: 7, routes: map[string][]apiResponse{updateBranchRoute: {{Status: 403, Body: "forbidden"}}},
			wantErrStatus: 403, wantRequests: 1, wantMessage: "github api forbidden PUT /repos/azylman/aerial/pulls/7/update-branch (status 403): no message",
		},
		{
			name: "too many requests", repo: "azylman/aerial", prNumber: 7, routes: map[string][]apiResponse{updateBranchRoute: {{Status: 429, Body: `{"message":""}`}}},
			wantErrStatus: 429, wantRateLimited: true, wantRetryAfter: time.Minute, wantRequests: 1, wantMessage: "github api rate limited (status 429, remaining: ): no message",
		},
		{name: "invalid input never calls github", repo: "", prNumber: 7, wantErrStatus: 400},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, api := newFakeGitHub(t, tc.routes)
			got, gerr := c.UpdateBranch(context.Background(), tc.repo, tc.prNumber)
			require.Equal(t, tc.want, got)
			require.Len(t, api.Requests(), tc.wantRequests)
			if tc.wantErrStatus == 0 {
				require.Nil(t, gerr)
				require.Equal(t, "Bearer tok", api.Requests()[0].Auth)
				return
			}
			require.Equal(t, tc.wantErrStatus, gerr.Status)
			require.Equal(t, tc.wantRateLimited, gerr.RateLimited)
			require.Equal(t, tc.wantRateLimited, gerr.Retryable())
			require.Equal(t, tc.wantRetryAfter, gerr.RetryAfter)
			if tc.wantMessage != "" {
				require.Equal(t, tc.wantMessage, gerr.Message)
			}
		})
	}
}

func TestGitHubClientListOpenPRs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		repo          string
		routes        map[string][]apiResponse
		want          []GitHubPR
		wantErrStatus int
	}{
		{
			name: "lists open prs", repo: "azylman/aerial",
			routes: map[string][]apiResponse{openPRsRoute: {{Status: 200, Body: `[{"number":7,"draft":true,"auto_merge":null,"user":{"login":"dependabot[bot]"},"head":{"ref":"b7","sha":"h7"}},{"number":8,"auto_merge":{"merge_method":"squash"},"user":{"login":"bot"},"head":{"ref":"b8","sha":"h8"}}]`}}},
			want: []GitHubPR{
				{Number: 7, Draft: true, AutoMerge: nil, User: GitHubUser{Login: "dependabot[bot]"}, Head: GitHubPRRef{Ref: "b7", SHA: "h7"}},
				{Number: 8, AutoMerge: &GitHubAutoMerge{MergeMethod: "squash"}, User: GitHubUser{Login: "bot"}, Head: GitHubPRRef{Ref: "b8", SHA: "h8"}},
			},
		},
		{name: "server error", repo: "azylman/aerial", routes: map[string][]apiResponse{openPRsRoute: {{Status: 503}}}, wantErrStatus: 503},
		{name: "malformed body", repo: "azylman/aerial", routes: map[string][]apiResponse{openPRsRoute: {{Status: 200, Body: `{`}}}, wantErrStatus: 200},
		{name: "invalid repo", repo: " ", wantErrStatus: 400},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := newFakeGitHubClient(t, tc.routes)
			got, gerr := c.ListOpenPRs(context.Background(), tc.repo)
			require.Equal(t, tc.want, got)
			if tc.wantErrStatus == 0 {
				require.Nil(t, gerr)
				return
			}
			require.Equal(t, tc.wantErrStatus, gerr.Status)
		})
	}
}

func TestGitHubClientFetchPRMergeability(t *testing.T) {
	t.Parallel()
	conflicted := false
	tests := []struct {
		name          string
		prNumber      int
		routes        map[string][]apiResponse
		want          GitHubPR
		wantErrStatus int
		wantRequests  int
	}{
		{
			name: "known mergeability fetches once", prNumber: 7,
			routes:       map[string][]apiResponse{pr7Route: {{Status: 200, Body: `{"number":7,"mergeable":false,"mergeable_state":"dirty"}`}}},
			want:         GitHubPR{Number: 7, Mergeable: &conflicted, MergeableState: "dirty"},
			wantRequests: 1,
		},
		{
			name: "unknown mergeability refetches until computed", prNumber: 7,
			routes: map[string][]apiResponse{pr7Route: {
				{Status: 200, Body: `{"number":7,"mergeable_state":"unknown"}`},
				{Status: 200, Body: `{"number":7}`},
				{Status: 200, Body: `{"number":7,"mergeable_state":"behind"}`},
			}},
			want:         GitHubPR{Number: 7, MergeableState: "behind"},
			wantRequests: 3,
		},
		{
			name: "never computed stops after the refetch budget", prNumber: 7,
			routes:       map[string][]apiResponse{pr7Route: {{Status: 200, Body: `{"number":7}`}}},
			want:         GitHubPR{Number: 7},
			wantRequests: 4,
		},
		{
			name: "refetch failure surfaces", prNumber: 7,
			routes:        map[string][]apiResponse{pr7Route: {{Status: 200, Body: `{"number":7}`}, {Status: 500}}},
			wantErrStatus: 500, wantRequests: 2,
		},
		{name: "not found", prNumber: 7, wantErrStatus: 404, wantRequests: 1},
		{name: "invalid pr number", prNumber: 0, wantErrStatus: 400},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, api := newFakeGitHub(t, tc.routes)
			got, gerr := c.FetchPRMergeability(context.Background(), "azylman/aerial", tc.prNumber)
			require.Equal(t, tc.want, got)
			require.Len(t, api.Requests(), tc.wantRequests)
			if tc.wantErrStatus == 0 {
				require.Nil(t, gerr)
				return
			}
			require.Equal(t, tc.wantErrStatus, gerr.Status)
		})
	}
}

func TestGitHubClientFetchPRMergeabilityCancelled(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name        string
		wantMessage string
	}{
		{name: "cancelled context stops refetching", wantMessage: "context canceled"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := NewGitHubClient(&http.Client{Transport: cancelAfterFirst{}}, "http://gh.local", "")
			ctx, cancel := context.WithCancel(context.Background())
			_, gerr := c.FetchPRMergeability(withCancel(ctx, cancel), "azylman/aerial", 7)
			require.Equal(t, tc.wantMessage, gerr.Message)
		})
	}
}

// cancelCtxKey carries the cancel func the transport fires on first use.
type cancelCtxKey struct{}

func withCancel(ctx context.Context, cancel context.CancelFunc) context.Context {
	return context.WithValue(ctx, cancelCtxKey{}, cancel)
}

// cancelAfterFirst answers an unknown-mergeability PR and cancels the
// request context, so the refetch loop sees a cancelled context.
type cancelAfterFirst struct{}

func (cancelAfterFirst) RoundTrip(r *http.Request) (*http.Response, error) {
	if cancel, ok := r.Context().Value(cancelCtxKey{}).(context.CancelFunc); ok {
		cancel()
	}
	rec := httptest.NewRecorder()
	rec.WriteHeader(http.StatusOK)
	_, _ = rec.WriteString(`{"number":7}`)
	return rec.Result(), nil
}

func TestGitHubClientHeadCheckStatus(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		sha    string
		routes map[string][]apiResponse
		want   HeadCheckStatus
	}{
		{name: "all passed", sha: "h1", routes: map[string][]apiResponse{checksRoute: {{Status: 200, Body: `{"check_runs":[{"id":1,"name":"lint","status":"completed","conclusion":"success"}]}`}}}, want: HeadCheckClear},
		{name: "pending run blocks", sha: "h1", routes: map[string][]apiResponse{checksRoute: {{Status: 200, Body: `{"check_runs":[{"id":1,"name":"lint","status":"in_progress"}]}`}}}, want: HeadCheckBlocked},
		{name: "failed run blocks", sha: "h1", routes: map[string][]apiResponse{checksRoute: {{Status: 200, Body: `{"check_runs":[{"id":1,"name":"test","status":"completed","conclusion":"failure"}]}`}}}, want: HeadCheckBlocked},
		{name: "cancelled run does not block", sha: "h1", routes: map[string][]apiResponse{checksRoute: {{Status: 200, Body: `{"check_runs":[{"id":1,"name":"test","status":"completed","conclusion":"cancelled"}]}`}}}, want: HeadCheckClear},
		{name: "failed gate aggregator alone does not block", sha: "h1", routes: map[string][]apiResponse{checksRoute: {{Status: 200, Body: `{"check_runs":[{"id":1,"name":"CI Gate","status":"completed","conclusion":"failure"}]}`}}}, want: HeadCheckClear},
		{
			name:   "newest rerun of a check wins",
			sha:    "h1",
			routes: map[string][]apiResponse{checksRoute: {{Status: 200, Body: `{"check_runs":[{"id":1,"name":"test","status":"completed","conclusion":"failure"},{"id":2,"name":"test","status":"completed","conclusion":"success"},{"id":0,"name":"Test","status":"completed","conclusion":"failure"}]}`}}},
			want:   HeadCheckClear,
		},
		{name: "empty check runs return empty", sha: "h1", routes: map[string][]apiResponse{checksRoute: {{Status: 200, Body: `{"check_runs":[]}`}}}, want: HeadCheckEmpty},
		{
			name:   "only ignored check runs return empty",
			sha:    "h1",
			routes: map[string][]apiResponse{checksRoute: {{Status: 200, Body: `{"check_runs":[{"id":1,"name":"build-metadata","status":"queued"},{"id":2,"name":"build-metadata-result","status":"queued"},{"id":3,"name":"x","status":"queued","app":{"slug":"dependabot"}},{"id":4,"name":" ","status":"queued"}]}`}}},
			want:   HeadCheckEmpty,
		},
		{
			name:   "only maintainer approval check run returns empty",
			sha:    "h1",
			routes: map[string][]apiResponse{checksRoute: {{Status: 200, Body: `{"check_runs":[{"id":1,"name":"Maintainer Approval","status":"completed","conclusion":"success"}]}`}}},
			want:   HeadCheckEmpty,
		},
		{
			name:   "maintainer approval check run in_progress alongside passing check returns clear",
			sha:    "h1",
			routes: map[string][]apiResponse{checksRoute: {{Status: 200, Body: `{"check_runs":[{"id":1,"name":"Maintainer Approval","status":"in_progress"},{"id":2,"name":"lint","status":"completed","conclusion":"success"}]}`}}},
			want:   HeadCheckClear,
		},
		{
			name:   "build metadata, dependabot, and nameless runs are ignored alongside passing check",
			sha:    "h1",
			routes: map[string][]apiResponse{checksRoute: {{Status: 200, Body: `{"check_runs":[{"id":1,"name":"build-metadata","status":"queued"},{"id":2,"name":"build-metadata-result","status":"queued"},{"id":3,"name":"x","status":"queued","app":{"slug":"dependabot"}},{"id":4,"name":" ","status":"queued"},{"id":5,"name":"lint","status":"completed","conclusion":"success"}]}`}}},
			want:   HeadCheckClear,
		},
		{name: "missing commit does not block", sha: "h1", want: HeadCheckClear},
		{name: "read failure returns retryable error", sha: "h1", routes: map[string][]apiResponse{checksRoute: {{Status: 500}}}, want: HeadCheckError},
		{name: "zero sha never blocks", sha: "0000", want: HeadCheckClear},
		{
			name:   "passed gate unblocks pending non-gate check",
			sha:    "h1",
			routes: map[string][]apiResponse{checksRoute: {{Status: 200, Body: `{"check_runs":[{"id":1,"name":"CI Gate","status":"completed","conclusion":"success"},{"id":2,"name":"CodeQL","status":"queued"}]}`}}},
			want:   HeadCheckClear,
		},
		{
			name:   "passed gate still blocks on non-gate failure",
			sha:    "h1",
			routes: map[string][]apiResponse{checksRoute: {{Status: 200, Body: `{"check_runs":[{"id":1,"name":"CI Gate","status":"completed","conclusion":"success"},{"id":2,"name":"test","status":"completed","conclusion":"failure"}]}`}}},
			want:   HeadCheckBlocked,
		},
		{
			name:   "passed gate still blocks on pending roborev",
			sha:    "h1",
			routes: map[string][]apiResponse{checksRoute: {{Status: 200, Body: `{"check_runs":[{"id":1,"name":"CI Gate","status":"completed","conclusion":"success"},{"id":2,"name":"roborev","status":"in_progress"}]}`}}},
			want:   HeadCheckBlocked,
		},
		{
			name:   "skipped gate does not unblock pending non-gate check",
			sha:    "h1",
			routes: map[string][]apiResponse{checksRoute: {{Status: 200, Body: `{"check_runs":[{"id":1,"name":"CI Gate","status":"completed","conclusion":"skipped"},{"id":2,"name":"CodeQL","status":"queued"}]}`}}},
			want:   HeadCheckBlocked,
		},
		{
			name:   "pending gate still blocks when another gate passed",
			sha:    "h1",
			routes: map[string][]apiResponse{checksRoute: {{Status: 200, Body: `{"check_runs":[{"id":1,"name":"CI Gate","status":"in_progress"},{"id":2,"name":"Lint Gate","status":"completed","conclusion":"success"}]}`}}},
			want:   HeadCheckBlocked,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := newFakeGitHubClient(t, tc.routes)
			require.Equal(t, tc.want, c.HeadCheckStatus(context.Background(), "azylman/aerial", tc.sha))
		})
	}
}

func TestGitHubClientUnstableHeadCheckStatus(t *testing.T) {
	t.Parallel()
	passingCheck := apiResponse{Status: 200, Body: `{"check_runs":[{"id":1,"name":"Maintainer Approval","status":"in_progress"},{"id":2,"name":"validate-config","status":"completed","conclusion":"success"}]}`}
	tests := []struct {
		name   string
		sha    string
		routes map[string][]apiResponse
		want   HeadCheckStatus
	}{
		{
			name:   "passing check with empty statuses array returns clear even when combined state is pending",
			sha:    "h1",
			routes: map[string][]apiResponse{checksRoute: {passingCheck}, statusRoute: {{Status: 200, Body: `{"state":"pending","statuses":[]}`}}},
			want:   HeadCheckClear,
		},
		{
			name:   "passing check with failing commit status blocks",
			sha:    "h1",
			routes: map[string][]apiResponse{checksRoute: {passingCheck}, statusRoute: {{Status: 200, Body: `{"state":"failure","statuses":[{"context":"ci/legacy","state":"failure"}]}`}}},
			want:   HeadCheckBlocked,
		},
		{
			name:   "passing check with error commit status blocks",
			sha:    "h1",
			routes: map[string][]apiResponse{checksRoute: {passingCheck}, statusRoute: {{Status: 200, Body: `{"state":"error","statuses":[{"context":"ci/legacy","state":"error"}]}`}}},
			want:   HeadCheckBlocked,
		},
		{
			name:   "passing check with pending commit status blocks",
			sha:    "h1",
			routes: map[string][]apiResponse{checksRoute: {passingCheck}, statusRoute: {{Status: 200, Body: `{"state":"pending","statuses":[{"context":"ci/legacy","state":"pending"}]}`}}},
			want:   HeadCheckBlocked,
		},
		{
			name:   "passing check with ignored pending status and passing status returns clear",
			sha:    "h1",
			routes: map[string][]apiResponse{checksRoute: {passingCheck}, statusRoute: {{Status: 200, Body: `{"state":"pending","statuses":[{"context":"Maintainer Approval","state":"pending"},{"context":"build-metadata","state":"pending"},{"context":" ","state":"pending"},{"context":"ci/legacy","state":"success"}]}`}}},
			want:   HeadCheckClear,
		},
		{
			name:   "status read 500 returns retryable error",
			sha:    "h1",
			routes: map[string][]apiResponse{checksRoute: {passingCheck}, statusRoute: {{Status: 500}}},
			want:   HeadCheckError,
		},
		{
			name:   "status read 403 fails closed",
			sha:    "h1",
			routes: map[string][]apiResponse{checksRoute: {passingCheck}, statusRoute: {{Status: 403}}},
			want:   HeadCheckBlocked,
		},
		{
			name:   "cancelled non-ignored check run blocks",
			sha:    "h1",
			routes: map[string][]apiResponse{checksRoute: {{Status: 200, Body: `{"check_runs":[{"id":1,"name":"test","status":"completed","conclusion":"cancelled"}]}`}}, statusRoute: {{Status: 200, Body: `{"state":"pending","statuses":[]}`}}},
			want:   HeadCheckBlocked,
		},
		{
			name:   "passing gate with pending non-gate check blocks",
			sha:    "h1",
			routes: map[string][]apiResponse{checksRoute: {{Status: 200, Body: `{"check_runs":[{"id":1,"name":"CI Gate","status":"completed","conclusion":"success"},{"id":2,"name":"external-scan","status":"in_progress"}]}`}}, statusRoute: {{Status: 200, Body: `{"state":"pending","statuses":[]}`}}},
			want:   HeadCheckBlocked,
		},
		{
			name:   "cancelled check superseded by newer passing run returns clear",
			sha:    "h1",
			routes: map[string][]apiResponse{checksRoute: {{Status: 200, Body: `{"check_runs":[{"id":1,"name":"test","status":"completed","conclusion":"cancelled"},{"id":2,"name":"test","status":"completed","conclusion":"success"}]}`}}, statusRoute: {{Status: 200, Body: `{"state":"pending","statuses":[]}`}}},
			want:   HeadCheckClear,
		},
		{
			name:   "cancelled maintainer approval check does not block",
			sha:    "h1",
			routes: map[string][]apiResponse{checksRoute: {{Status: 200, Body: `{"check_runs":[{"id":1,"name":"Maintainer Approval","status":"completed","conclusion":"cancelled"},{"id":2,"name":"validate-config","status":"completed","conclusion":"success"}]}`}}, statusRoute: {{Status: 200, Body: `{"state":"pending","statuses":[]}`}}},
			want:   HeadCheckClear,
		},
		{
			name:   "missing commit check-runs fails closed",
			sha:    "h1",
			routes: map[string][]apiResponse{statusRoute: {{Status: 200, Body: `{"state":"pending","statuses":[]}`}}},
			want:   HeadCheckBlocked,
		},
		{
			name:   "empty check runs returns empty without reading statuses",
			sha:    "h1",
			routes: map[string][]apiResponse{checksRoute: {{Status: 200, Body: `{"check_runs":[]}`}}},
			want:   HeadCheckEmpty,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := newFakeGitHubClient(t, tc.routes)
			require.Equal(t, tc.want, c.UnstableHeadCheckStatus(context.Background(), "azylman/aerial", tc.sha))
		})
	}
}

func TestGitHubClientRerunFailedJobs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		runID         int64
		routes        map[string][]apiResponse
		wantErrStatus int
		wantNil       bool
	}{
		{name: "created", runID: 55, routes: map[string][]apiResponse{rerunRoute: {{Status: 201}}}, wantNil: true},
		{name: "forbidden already running is a no-op", runID: 55, routes: map[string][]apiResponse{rerunRoute: {{Status: 403, Body: `{"message":"The workflow run is already running"}`}}}, wantNil: true},
		{name: "forbidden is a terminal error", runID: 55, routes: map[string][]apiResponse{rerunRoute: {{Status: 403}}}, wantErrStatus: 403},
		{name: "not found", runID: 55, wantErrStatus: 404},
		{name: "invalid run id", runID: 0, wantErrStatus: 400},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := newFakeGitHubClient(t, tc.routes)
			gerr := c.RerunFailedJobs(context.Background(), "azylman/aerial", tc.runID)
			if tc.wantNil {
				require.Nil(t, gerr)
				return
			}
			require.Equal(t, tc.wantErrStatus, gerr.Status)
		})
	}
}

func TestGitHubClientMergePR(t *testing.T) {
	t.Parallel()
	const mergeRoute = "PUT /repos/azylman/aerial/pulls/7/merge"
	tests := []struct {
		name            string
		repo            string
		prNumber        int
		headSHA         string
		mergeMethod     string
		routes          map[string][]apiResponse
		wantOutcome     MergePROutcome
		wantStatus      int
		wantRetryable   bool
		wantRateLimited bool
		wantBody        string
	}{
		{
			name:        "200 squash default",
			repo:        "azylman/aerial",
			prNumber:    7,
			headSHA:     "abc123",
			mergeMethod: "",
			routes:      map[string][]apiResponse{mergeRoute: {{Status: http.StatusOK, Body: `{"merged":true}`}}},
			wantOutcome: MergePRMerged,
			wantBody:    `{"sha":"abc123","merge_method":"squash"}`,
		},
		{
			name:        "200 rebase normalized",
			repo:        "azylman/aerial",
			prNumber:    7,
			headSHA:     "abc123",
			mergeMethod: " REBASE ",
			routes:      map[string][]apiResponse{mergeRoute: {{Status: http.StatusOK, Body: `{"merged":true}`}}},
			wantOutcome: MergePRMerged,
			wantBody:    `{"sha":"abc123","merge_method":"rebase"}`,
		},
		{
			name:        "200 merge normalized",
			repo:        "azylman/aerial",
			prNumber:    7,
			headSHA:     "abc123",
			mergeMethod: "MERGE",
			routes:      map[string][]apiResponse{mergeRoute: {{Status: http.StatusOK, Body: `{"merged":true}`}}},
			wantOutcome: MergePRMerged,
			wantBody:    `{"sha":"abc123","merge_method":"merge"}`,
		},
		{
			name:        "405 method not allowed is blocked",
			repo:        "azylman/aerial",
			prNumber:    7,
			headSHA:     "abc123",
			mergeMethod: "unknown",
			routes:      map[string][]apiResponse{mergeRoute: {{Status: http.StatusMethodNotAllowed, Body: `{"message":"Pull Request is not mergeable"}`}}},
			wantOutcome: MergePRBlocked,
			wantBody:    `{"sha":"abc123","merge_method":"squash"}`,
		},
		{
			name:        "409 conflict is blocked",
			repo:        "azylman/aerial",
			prNumber:    7,
			headSHA:     "abc123",
			routes:      map[string][]apiResponse{mergeRoute: {{Status: http.StatusConflict, Body: `{"message":"Head branch was modified"}`}}},
			wantOutcome: MergePRBlocked,
			wantBody:    `{"sha":"abc123","merge_method":"squash"}`,
		},
		{
			name:        "422 unprocessable is blocked",
			repo:        "azylman/aerial",
			prNumber:    7,
			headSHA:     "abc123",
			routes:      map[string][]apiResponse{mergeRoute: {{Status: http.StatusUnprocessableEntity, Body: `{"message":"validation failed"}`}}},
			wantOutcome: MergePRBlocked,
			wantBody:    `{"sha":"abc123","merge_method":"squash"}`,
		},
		{
			name:            "429 rate limited is retryable",
			repo:            "azylman/aerial",
			prNumber:        7,
			headSHA:         "abc123",
			routes:          map[string][]apiResponse{mergeRoute: {{Status: http.StatusTooManyRequests, RetryAfter: "120", Body: `{"message":"rate limit"}`}}},
			wantStatus:      http.StatusTooManyRequests,
			wantRetryable:   true,
			wantRateLimited: true,
		},
		{
			name:          "502 server error is retryable",
			repo:          "azylman/aerial",
			prNumber:      7,
			headSHA:       "abc123",
			routes:        map[string][]apiResponse{mergeRoute: {{Status: http.StatusBadGateway, Body: `{"message":"bad gateway"}`}}},
			wantStatus:    http.StatusBadGateway,
			wantRetryable: true,
		},
		{
			name:       "404 not found is terminal",
			repo:       "azylman/aerial",
			prNumber:   7,
			headSHA:    "abc123",
			routes:     map[string][]apiResponse{mergeRoute: {{Status: http.StatusNotFound, Body: `{"message":"Not Found"}`}}},
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "invalid args fail fast",
			repo:       "",
			prNumber:   7,
			headSHA:    "abc123",
			wantStatus: http.StatusBadRequest,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c, api := newFakeGitHub(t, tc.routes)
			outcome, gerr := c.MergePR(context.Background(), tc.repo, tc.prNumber, tc.headSHA, tc.mergeMethod)
			require.Equal(t, tc.wantOutcome, outcome)
			if tc.wantStatus == 0 {
				require.Nil(t, gerr)
				require.Len(t, api.Requests(), 1)
				require.Equal(t, tc.wantBody, api.Requests()[0].Body)
				return
			}
			require.NotNil(t, gerr)
			require.Equal(t, tc.wantStatus, gerr.Status)
			require.Equal(t, tc.wantRetryable, gerr.Retryable())
			require.Equal(t, tc.wantRateLimited, gerr.RateLimited)
		})
	}
}

func TestGitHubClientTransportFailure(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		apiURL string
	}{
		{name: "unreachable host is retryable", apiURL: "http://127.0.0.1:1"},
		{name: "malformed url is retryable", apiURL: "http://bad host"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := NewGitHubClient(nil, tc.apiURL, "")
			_, gerr := c.FetchPR(context.Background(), "azylman/aerial", 7)
			require.Equal(t, 0, gerr.Status)
			require.True(t, gerr.Retryable())
		})
	}
}

func TestIsMergeabilityUnknown(t *testing.T) {
	t.Parallel()
	known := true
	tests := []struct {
		name string
		pr   GitHubPR
		want bool
	}{
		{name: "nothing computed", pr: GitHubPR{}, want: true},
		{name: "explicit unknown", pr: GitHubPR{MergeableState: "UNKNOWN"}, want: true},
		{name: "mergeable known", pr: GitHubPR{Mergeable: &known}},
		{name: "state known", pr: GitHubPR{MergeableState: "clean"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, IsMergeabilityUnknown(tc.pr))
		})
	}
}

func TestGitHubMessage(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("é", 205)
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "message field only", raw: `{"message":"Bad credentials","documentation_url":"https://docs.github.com/rest"}`, want: "Bad credentials"},
		{name: "whitespace collapses", raw: `{"message":" Resource\n not  accessible "}`, want: "Resource not accessible"},
		{name: "long message is capped", raw: `{"message":"` + long + `"}`, want: strings.Repeat("é", 200) + "…"},
		{name: "non json body is never echoed", raw: "Bearer ghs_secret", want: "no message"},
		{name: "empty message", raw: `{}`, want: "no message"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, gitHubMessage([]byte(tc.raw)))
		})
	}
}

func TestGitHubClientReadMethods(t *testing.T) {
	t.Parallel()
	const sha = "0123456789abcdef0123456789abcdef01234567"
	routes := map[string][]apiResponse{
		"GET /repos/azylman/aerial/git/commits/" + sha:                                            {{Status: 200, Body: `{"committer":{"date":"2026-04-10T12:00:00Z"}}`}},
		"GET /repos/azylman/aerial/compare/base1...head1?per_page=1":                              {{Status: 200, Body: `{"status":"ahead"}`}},
		"GET /repos/azylman/aerial/actions/runs/42":                                               {{Status: 200, Body: `{"id":42,"run_number":7,"run_attempt":1,"path":".github/workflows/docker-publish.yml","event":"push","head_sha":"` + sha + `","head_branch":"main","status":"completed","conclusion":"success","repository":{"full_name":"azylman/aerial"}}`}},
		"GET /repos/azylman/aerial/commits/" + sha + "/check-runs?filter=all&per_page=100&page=1": {{Status: 200, Body: `{"check_runs":[{"id":10,"name":"build-metadata","status":"completed","conclusion":"neutral"}]}`}},
		"GET /repos/azylman/aerial/actions/runs?head_sha=" + sha + "&per_page=100&page=1":         {{Status: 200, Body: `{"workflow_runs":[{"id":42,"run_number":7,"run_attempt":1}]}`}},
		"GET /repos/azylman/aerial/commits/" + sha:                                                {{Status: 200, Body: `{"sha":"` + sha + `","parents":[{"sha":"p1"},{"sha":"p2"}]}`}},
	}
	c := newFakeGitHubClient(t, routes)

	ct, gerr := c.GetCommitTime(context.Background(), "azylman/aerial", sha)
	require.Nil(t, gerr)
	require.Equal(t, 2026, ct.Year())

	inc, gerr := c.RevisionIncludes(context.Background(), "azylman/aerial", "head1", "base1")
	require.Nil(t, gerr)
	require.True(t, inc)

	incSame, gerr := c.RevisionIncludes(context.Background(), "azylman/aerial", "base1", "base1")
	require.Nil(t, gerr)
	require.True(t, incSame)

	incEmpty, gerr := c.RevisionIncludes(context.Background(), "azylman/aerial", "", "base1")
	require.Nil(t, gerr)
	require.False(t, incEmpty)

	run, gerr := c.FetchWorkflowRun(context.Background(), "azylman/aerial", 42)
	require.Nil(t, gerr)
	require.Equal(t, int64(42), run.ID)

	checks, gerr := c.ListCommitCheckRuns(context.Background(), "azylman/aerial", sha)
	require.Nil(t, gerr)
	require.Len(t, checks, 1)

	runs, gerr := c.ListWorkflowRunsBySHA(context.Background(), "azylman/aerial", sha)
	require.Nil(t, gerr)
	require.Len(t, runs, 1)

	gotSHA, parents, gerr := c.GetCommitParents(context.Background(), "azylman/aerial", sha)
	require.Nil(t, gerr)
	require.Equal(t, sha, gotSHA)
	require.Equal(t, []string{"p1", "p2"}, parents)
}

func TestGitHubClientReadMethodErrors(t *testing.T) {
	t.Parallel()
	c := newFakeGitHubClient(t, map[string][]apiResponse{
		"GET /repos/azylman/aerial/git/commits/emptydate": {{Status: 200, Body: `{}`}},
		"GET /repos/azylman/aerial/actions/runs/500":      {{Status: 500, Body: `{"message":"boom"}`}},
	})
	_, gerr := c.GetCommitTime(context.Background(), "", "sha")
	require.NotNil(t, gerr)
	require.Equal(t, http.StatusBadRequest, gerr.Status)

	_, gerr = c.GetCommitTime(context.Background(), "azylman/aerial", "emptydate")
	require.NotNil(t, gerr)
	require.Equal(t, http.StatusUnprocessableEntity, gerr.Status)

	_, gerr = c.RevisionIncludes(context.Background(), "", "a", "b")
	require.NotNil(t, gerr)
	require.Equal(t, http.StatusBadRequest, gerr.Status)

	_, gerr = c.FetchWorkflowRun(context.Background(), "azylman/aerial", 0)
	require.NotNil(t, gerr)
	require.Equal(t, http.StatusBadRequest, gerr.Status)

	_, gerr = c.FetchWorkflowRun(context.Background(), "azylman/aerial", 500)
	require.NotNil(t, gerr)
	require.True(t, gerr.Retryable())

	_, gerr = c.ListCommitCheckRuns(context.Background(), "", "sha")
	require.NotNil(t, gerr)
	require.Equal(t, http.StatusBadRequest, gerr.Status)

	_, _, gerr = c.GetCommitParents(context.Background(), "", "sha")
	require.NotNil(t, gerr)
	require.Equal(t, http.StatusBadRequest, gerr.Status)
}

func TestGitHubClientListPRChangedFiles(t *testing.T) {
	t.Parallel()

	t.Run("single page with rename and dedupe", func(t *testing.T) {
		t.Parallel()
		c := newFakeGitHubClient(t, map[string][]apiResponse{
			"GET /repos/azylman/aerial/pulls/42/files?per_page=100&page=1": {{
				Status: 200,
				Body: `[
					{"filename":"k8s/new.yaml","previous_filename":"k8s/old.yaml"},
					{"filename":"k8s/new.yaml"},
					{"filename":"README.md"}
				]`,
			}},
		})
		files, gerr := c.ListPRChangedFiles(context.Background(), "azylman/aerial", 42)
		require.Nil(t, gerr)
		require.Equal(t, []string{"k8s/new.yaml", "k8s/old.yaml", "README.md"}, files)
	})

	t.Run("multi-page pagination", func(t *testing.T) {
		t.Parallel()
		var page1 strings.Builder
		page1.WriteByte('[')
		for i := range prFilesPageSize {
			if i > 0 {
				page1.WriteByte(',')
			}
			page1.WriteString(`{"filename":"f`)
			page1.WriteString(strings.Repeat("a", 1))
			page1.WriteString(`"}`)
		}
		page1.WriteByte(']')
		c := newFakeGitHubClient(t, map[string][]apiResponse{
			"GET /repos/azylman/aerial/pulls/7/files?per_page=100&page=1": {{Status: 200, Body: page1.String()}},
			"GET /repos/azylman/aerial/pulls/7/files?per_page=100&page=2": {{Status: 200, Body: `[{"filename":"k8s/final.yaml"}]`}},
		})
		files, gerr := c.ListPRChangedFiles(context.Background(), "azylman/aerial", 7)
		require.Nil(t, gerr)
		require.Equal(t, []string{"fa", "k8s/final.yaml"}, files)
	})

	t.Run("truncation at page cap returns error", func(t *testing.T) {
		t.Parallel()
		var fullPage strings.Builder
		fullPage.WriteByte('[')
		for i := range prFilesPageSize {
			if i > 0 {
				fullPage.WriteByte(',')
			}
			fullPage.WriteString(`{"filename":"a.go"}`)
		}
		fullPage.WriteByte(']')
		routes := make(map[string][]apiResponse, maxPRFilesPages)
		for p := 1; p <= maxPRFilesPages; p++ {
			routes["GET /repos/azylman/aerial/pulls/99/files?per_page=100&page="+string(rune('0'+p))] = []apiResponse{{Status: 200, Body: fullPage.String()}}
		}
		c := newFakeGitHubClient(t, routes)
		_, gerr := c.ListPRChangedFiles(context.Background(), "azylman/aerial", 99)
		require.NotNil(t, gerr)
		require.Equal(t, http.StatusUnprocessableEntity, gerr.Status)
	})

	t.Run("errors and invalid args", func(t *testing.T) {
		t.Parallel()
		c := newFakeGitHubClient(t, map[string][]apiResponse{
			"GET /repos/azylman/aerial/pulls/404/files?per_page=100&page=1": {{Status: 404, Body: `{"message":"Not Found"}`}},
			"GET /repos/azylman/aerial/pulls/500/files?per_page=100&page=1": {{Status: 500, Body: `{"message":"boom"}`}},
		})
		_, gerr := c.ListPRChangedFiles(context.Background(), "", 1)
		require.NotNil(t, gerr)
		require.Equal(t, http.StatusBadRequest, gerr.Status)

		_, gerr = c.ListPRChangedFiles(context.Background(), "azylman/aerial", 0)
		require.NotNil(t, gerr)
		require.Equal(t, http.StatusBadRequest, gerr.Status)

		_, gerr = c.ListPRChangedFiles(context.Background(), "azylman/aerial", 404)
		require.NotNil(t, gerr)
		require.True(t, gerr.NotFound())

		_, gerr = c.ListPRChangedFiles(context.Background(), "azylman/aerial", 500)
		require.NotNil(t, gerr)
		require.True(t, gerr.Retryable())
	})
}
