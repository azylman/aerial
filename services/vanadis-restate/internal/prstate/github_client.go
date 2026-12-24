package prstate

// GitHub REST client for restate-owned GitHub effects: update-branch, open
// PR listing, head check-run reads, single-PR mergeability reads, and
// workflow rerun-failed-jobs. Ported from services/synapse/internal/github
// (conflicts.go, rollout.go) without importing it: synapse is a separate
// module and its packages are internal. Requests are built by
// githubapi.NewRequest; do/getJSON stay local because GitHubError carries
// transport retryability and raw-body update-branch classification.
//
// Error classification is data, not error types, so a journaled result
// replays identically: GitHubResult carries the HTTP status and whether a
// retry can help. Rate limits (429, or a 403 githubauth.IsRateLimited
// classifies as primary or secondary limit) and 5xx/transport failures are
// retryable; every other 4xx, including a permission 403, is terminal.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/azylman/aerial/pkg/githubapi"
	"github.com/azylman/aerial/pkg/githubauth"
	"github.com/azylman/aerial/pkg/prwire"
)

// mergeabilityRefetches bounds the immediate refetches while GitHub is still
// computing mergeability, matching synapse FetchSinglePRWithMergeabilityRetry.
const mergeabilityRefetches = 3

// GitHubPRRepo is the repository metadata on a pull request head or base ref.
type GitHubPRRepo struct {
	FullName string `json:"full_name"`
}

// GitHubPRRef is a pull request head or base ref.
type GitHubPRRef struct {
	Ref  string        `json:"ref"`
	SHA  string        `json:"sha"`
	Repo *GitHubPRRepo `json:"repo,omitempty"`
}

// GitHubUser is a pull request author.
type GitHubUser struct {
	Login string `json:"login"`
}

// GitHubAutoMerge is the pull request auto-merge configuration when enabled.
type GitHubAutoMerge struct {
	MergeMethod string `json:"merge_method,omitempty"`
}

// GitHubPR is the pull request subset the GitHub effects read.
type GitHubPR struct {
	NodeID            string           `json:"node_id,omitempty"`
	Number            int              `json:"number"`
	State             string           `json:"state"`
	Title             string           `json:"title"`
	Body              string           `json:"body"`
	AuthorAssociation string           `json:"author_association,omitempty"`
	Head              GitHubPRRef      `json:"head"`
	Base              GitHubPRRef      `json:"base"`
	Draft             bool             `json:"draft"`
	Merged            bool             `json:"merged"`
	Mergeable         *bool            `json:"mergeable,omitempty"`
	MergeableState    string           `json:"mergeable_state,omitempty"`
	AutoMerge         *GitHubAutoMerge `json:"auto_merge,omitempty"`
	User              GitHubUser       `json:"user"`
}

// GitHubError is one failed GitHub call. Status is 0 for transport errors.
type GitHubError struct {
	Status      int           `json:"status"`
	Message     string        `json:"message"`
	RateLimited bool          `json:"rate_limited"`
	RetryAfter  time.Duration `json:"retry_after,omitempty"`
}

func (e *GitHubError) Error() string {
	return e.Message
}

// Retryable reports whether a later attempt can succeed: rate limits,
// transport failures, and 5xx. Every other 4xx is terminal.
func (e *GitHubError) Retryable() bool {
	return e != nil && (e.RateLimited || e.Status == 0 || e.Status >= http.StatusInternalServerError)
}

// NotFound reports a GitHub 404.
func (e *GitHubError) NotFound() bool {
	return e != nil && e.Status == http.StatusNotFound
}

// UpdateBranchOutcome is the classified update-branch result.
type UpdateBranchOutcome string

const (
	// UpdateBranchUpdated means GitHub accepted the update (200/202).
	UpdateBranchUpdated UpdateBranchOutcome = "updated"
	// UpdateBranchUpToDate means the base had no new commits.
	UpdateBranchUpToDate UpdateBranchOutcome = "up_to_date"
	// UpdateBranchConflict means the update could not merge cleanly.
	UpdateBranchConflict UpdateBranchOutcome = "conflict"
	// UpdateBranchHeadMissing means the PR head ref no longer exists.
	UpdateBranchHeadMissing UpdateBranchOutcome = "head_missing"
)

// MergePROutcome is the classified pull request merge result.
type MergePROutcome string

const (
	// MergePRMerged means GitHub merged the pull request (200).
	MergePRMerged MergePROutcome = "merged"
	// MergePRBlocked means GitHub rejected the merge due to a head race,
	// branch protection block, or unmergeable state (405/409/422).
	MergePRBlocked MergePROutcome = "blocked"
)

// GitHubClient is the production GitHub REST client.
type GitHubClient struct {
	http   *http.Client
	apiURL string
	token  string
}

// NewGitHubClient builds a client; an empty apiURL targets api.github.com
// and a nil httpClient uses http.DefaultClient.
func NewGitHubClient(httpClient *http.Client, apiURL, token string) *GitHubClient {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	apiURL = strings.TrimRight(strings.TrimSpace(apiURL), "/")
	if apiURL == "" {
		apiURL = githubapi.DefaultAPIURL
	}
	return &GitHubClient{http: httpClient, apiURL: apiURL, token: strings.TrimSpace(token)}
}

// do sends one request and returns the status and up to maxBytes of body.
// A transport failure is a retryable GitHubError with status 0.
func (c *GitHubClient) do(ctx context.Context, method, path string, body io.Reader, maxBytes int64) (int, []byte, *GitHubError) {
	req, err := githubapi.NewRequest(ctx, c.apiURL, c.token, method, path, body)
	if err != nil {
		return 0, nil, &GitHubError{Message: fmt.Sprintf("github request %s %s: %v", method, path, err)}
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, nil, &GitHubError{Message: fmt.Sprintf("github request %s %s failed: %v", method, path, err)}
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
	if err != nil {
		return resp.StatusCode, nil, &GitHubError{Message: fmt.Sprintf("read github response %s %s: %v", method, path, err)}
	}
	if githubauth.IsRateLimited(resp) {
		return resp.StatusCode, raw, &GitHubError{
			Status:      resp.StatusCode,
			RateLimited: true,
			RetryAfter:  githubauth.RateLimitDelay(resp, time.Now()),
			Message:     fmt.Sprintf("github api rate limited (status %d, remaining: %s): %s", resp.StatusCode, resp.Header.Get("X-Ratelimit-Remaining"), gitHubMessage(raw)),
		}
	}
	if resp.StatusCode == http.StatusForbidden {
		return resp.StatusCode, raw, &GitHubError{
			Status:  resp.StatusCode,
			Message: fmt.Sprintf("github api forbidden %s %s (status %d): %s", method, path, resp.StatusCode, gitHubMessage(raw)),
		}
	}
	return resp.StatusCode, raw, nil
}

// maxGitHubMessage caps the GitHub error message carried in a GitHubError.
const maxGitHubMessage = 200

// gitHubMessage extracts GitHub's JSON "message" field from an error body,
// capped at maxGitHubMessage runes. GitHubError.Message is journaled, so it
// carries only this field: never the raw body, a JWT, a key or a token.
func gitHubMessage(raw []byte) string {
	msg := githubapi.ExtractErrorMessage(bytes.NewReader(raw), maxGitHubMessage+1)
	if msg == "" {
		return "no message"
	}
	if r := []rune(msg); len(r) > maxGitHubMessage {
		msg = string(r[:maxGitHubMessage]) + "…"
	}
	return msg
}

// getJSON GETs path and decodes a 200 body into out.
func (c *GitHubClient) getJSON(ctx context.Context, path string, maxBytes int64, out any) *GitHubError {
	status, raw, gerr := c.do(ctx, http.MethodGet, path, nil, maxBytes)
	if gerr != nil {
		return gerr
	}
	if status != http.StatusOK {
		return &GitHubError{Status: status, Message: fmt.Sprintf("github api GET %s returned status %d", path, status)}
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return &GitHubError{Status: status, Message: fmt.Sprintf("unmarshal github response %s: %v", path, err)}
	}
	return nil
}

// UpdateBranch asks GitHub to merge the base into the PR branch, matching
// synapse UpdatePRBranch: 200/202 updated, 409 or a 422 mentioning a
// conflict is a conflict, a 422 with no new base commits is up to date, a
// missing head ref is reported so the caller can close the stale PR.
func (c *GitHubClient) UpdateBranch(ctx context.Context, repo string, prNumber int) (UpdateBranchOutcome, *GitHubError) {
	repo = strings.TrimSpace(repo)
	if repo == "" || prNumber <= 0 {
		return "", &GitHubError{Status: http.StatusBadRequest, Message: "invalid repo or pr number for update-branch"}
	}
	path := fmt.Sprintf("/repos/%s/pulls/%d/update-branch", repo, prNumber)
	status, raw, gerr := c.do(ctx, http.MethodPut, path, strings.NewReader(`{}`), 64<<10)
	if gerr != nil {
		return "", gerr
	}
	return classifyUpdateBranch(status, string(raw))
}

// classifyUpdateBranch maps one non-rate-limited update-branch response.
func classifyUpdateBranch(status int, body string) (UpdateBranchOutcome, *GitHubError) {
	lower := strings.ToLower(body)
	switch {
	case status == http.StatusOK || status == http.StatusAccepted:
		return UpdateBranchUpdated, nil
	case status == http.StatusConflict || (status == http.StatusUnprocessableEntity && strings.Contains(lower, "conflict")):
		return UpdateBranchConflict, nil
	case status == http.StatusUnprocessableEntity && strings.Contains(lower, "no new commits on the base branch"):
		return UpdateBranchUpToDate, nil
	case strings.Contains(lower, "head ref does not exist"):
		return UpdateBranchHeadMissing, nil
	default:
		return "", &GitHubError{Status: status, Message: fmt.Sprintf("update-branch returned status %d: %s", status, strings.TrimSpace(body))}
	}
}

// ListOpenPRs lists open PRs targeting main in ascending creation order.
func (c *GitHubClient) ListOpenPRs(ctx context.Context, repo string) ([]GitHubPR, *GitHubError) {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return nil, &GitHubError{Status: http.StatusBadRequest, Message: "invalid repo for open pr list"}
	}
	var prs []GitHubPR
	path := fmt.Sprintf("/repos/%s/pulls?state=open&base=main&sort=created&direction=asc&per_page=100", repo)
	if gerr := c.getJSON(ctx, path, 5<<20, &prs); gerr != nil {
		return nil, gerr
	}
	return prs, nil
}

// FetchPR reads one pull request.
func (c *GitHubClient) FetchPR(ctx context.Context, repo string, prNumber int) (GitHubPR, *GitHubError) {
	repo = strings.TrimSpace(repo)
	if repo == "" || prNumber <= 0 {
		return GitHubPR{}, &GitHubError{Status: http.StatusBadRequest, Message: "invalid repo or pr number for pr fetch"}
	}
	var pr GitHubPR
	if gerr := c.getJSON(ctx, fmt.Sprintf("/repos/%s/pulls/%d", repo, prNumber), 2<<20, &pr); gerr != nil {
		return GitHubPR{}, gerr
	}
	return pr, nil
}

// FetchPRMergeability reads one PR and refetches up to mergeabilityRefetches
// times while GitHub still reports mergeability unknown. There is no sleep
// between refetches, matching synapse.
func (c *GitHubClient) FetchPRMergeability(ctx context.Context, repo string, prNumber int) (GitHubPR, *GitHubError) {
	pr, gerr := c.FetchPR(ctx, repo, prNumber)
	for range mergeabilityRefetches {
		if gerr != nil || !IsMergeabilityUnknown(pr) {
			return pr, gerr
		}
		if ctx.Err() != nil {
			return pr, &GitHubError{Message: ctx.Err().Error()}
		}
		pr, gerr = c.FetchPR(ctx, repo, prNumber)
	}
	return pr, gerr
}

// gitHubCheckRun is the check-run subset the head check read classifies.
type gitHubCheckRun struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	App        struct {
		Slug string `json:"slug"`
	} `json:"app"`
}

// HeadCheckStatus classifies the check-run state for a PR head commit.
type HeadCheckStatus string

const (
	HeadCheckClear   HeadCheckStatus = "clear"
	HeadCheckBlocked HeadCheckStatus = "blocked"
	HeadCheckEmpty   HeadCheckStatus = "empty"
	HeadCheckError   HeadCheckStatus = "error"
)

// GitHubCommitStatus is one commit status returned by GitHub's combined commit
// status API (/repos/{owner}/{repo}/commits/{ref}/status).
type GitHubCommitStatus struct {
	Context string `json:"context"`
	State   string `json:"state"`
}

// HeadCheckStatus reports whether the commit's check runs are clear, blocked
// by pending/failed checks, empty (no non-ignored check runs registered yet),
// or failed with a retryable read error.
func (c *GitHubClient) HeadCheckStatus(ctx context.Context, repo, sha string) HeadCheckStatus {
	return c.headCheckStatus(ctx, repo, sha, false)
}

// UnstableHeadCheckStatus evaluates an unstable PR head strictly for merge
// remediation: any cancelled, pending, or failed non-ignored check run blocks
// merging, a missing check-runs response fails closed, and once check runs are
// clear all non-ignored entries in /commits/{sha}/status must report success
// (ignoring the combined state field, which is pending when statuses is empty).
func (c *GitHubClient) UnstableHeadCheckStatus(ctx context.Context, repo, sha string) HeadCheckStatus {
	status := c.headCheckStatus(ctx, repo, sha, true)
	if status != HeadCheckClear {
		return status
	}
	statuses, gerr := c.ListCommitStatuses(ctx, repo, sha)
	if gerr != nil {
		if gerr.Retryable() {
			return HeadCheckError
		}
		return HeadCheckBlocked
	}
	return commitStatusesStatus(statuses)
}

func (c *GitHubClient) headCheckStatus(ctx context.Context, repo, sha string, strict bool) HeadCheckStatus {
	repo = strings.TrimSpace(repo)
	sha = strings.TrimSpace(sha)
	if repo == "" || sha == "" || prwire.IsZeroSHA(sha) {
		return HeadCheckClear
	}
	var resp struct {
		CheckRuns []gitHubCheckRun `json:"check_runs"`
	}
	path := fmt.Sprintf("/repos/%s/commits/%s/check-runs?per_page=100", repo, url.PathEscape(sha))
	if gerr := c.getJSON(ctx, path, 2<<20, &resp); gerr != nil {
		if gerr.NotFound() {
			if strict {
				return HeadCheckBlocked
			}
			return HeadCheckClear
		}
		if gerr.Retryable() {
			return HeadCheckError
		}
		return HeadCheckBlocked
	}
	return classifyCheckRuns(resp.CheckRuns, strict)
}

func commitStatusesStatus(statuses []GitHubCommitStatus) HeadCheckStatus {
	for _, st := range statuses {
		name := strings.TrimSpace(st.Context)
		if name == "" || isBuildMetadataCheckName(name) || prwire.IsMaintainerApprovalCheck(name) {
			continue
		}
		if !strings.EqualFold(strings.TrimSpace(st.State), "success") {
			return HeadCheckBlocked
		}
	}
	return HeadCheckClear
}

// classifyCheckRuns dedupes runs to the newest per canonical name (skipping
// build-metadata and dependabot runs) and reports HeadCheckEmpty when no
// non-ignored check runs exist yet (for example right after a push before
// GitHub registers workflow runs, or on a conflicting PR where pull_request
// workflows do not run), HeadCheckBlocked when any non-gate non-cancelled
// failure (or cancelled run when strict is true), pending gate aggregator,
// pending RoboRev review, or remaining pending non-gate check blocks, and
// HeadCheckClear otherwise. When strict is true, any pending non-ignored check
// blocks even if a gate aggregator succeeded. When strict is false, a completed
// "success" gate aggregator overrides remaining pending non-RoboRev, non-gate
// checks (such as stuck third-party summary runs), and cancelled runs alone do
// not block branch updates so interrupted PRs can re-sync with main.
func classifyCheckRuns(runs []gitHubCheckRun, strict bool) HeadCheckStatus {
	deduped := dedupeLatestCheckRuns(runs)
	if len(deduped) == 0 {
		return HeadCheckEmpty
	}
	var gatePassed, gatePending, pendingRoboRev, pendingNonGate bool
	for _, cr := range deduped {
		status := strings.TrimSpace(cr.Status)
		conclusion := strings.TrimSpace(cr.Conclusion)
		if strings.EqualFold(status, "completed") && strings.EqualFold(conclusion, "cancelled") {
			if strict {
				return HeadCheckBlocked
			}
			continue
		}
		state := prwire.ClassifyCheckState(status, conclusion)
		if prwire.IsGateAggregatorCheck(cr.Name) {
			if strings.EqualFold(status, "completed") && strings.EqualFold(conclusion, "success") {
				gatePassed = true
			} else if state == prwire.CheckStatePending {
				gatePending = true
			}
			continue
		}
		if state == prwire.CheckStateFailed {
			return HeadCheckBlocked
		}
		if state == prwire.CheckStatePending {
			if prwire.IsRoboRevCheck(cr.Name) {
				pendingRoboRev = true
			} else {
				pendingNonGate = true
			}
		}
	}
	if pendingRoboRev || gatePending {
		return HeadCheckBlocked
	}
	if pendingNonGate && (strict || !gatePassed) {
		return HeadCheckBlocked
	}
	return HeadCheckClear
}

func dedupeLatestCheckRuns(runs []gitHubCheckRun) []gitHubCheckRun {
	latest := make(map[string]int, len(runs))
	var out []gitHubCheckRun
	for _, cr := range runs {
		if isBuildMetadataCheckName(cr.Name) || prwire.IsMaintainerApprovalCheck(cr.Name) || strings.EqualFold(strings.TrimSpace(cr.App.Slug), "dependabot") {
			continue
		}
		key := prwire.CanonicalFailedCheckKey(cr.Name)
		if key == "" {
			continue
		}
		if idx, ok := latest[key]; ok {
			if cr.ID >= out[idx].ID {
				out[idx] = cr
			}
			continue
		}
		latest[key] = len(out)
		out = append(out, cr)
	}
	return out
}

func isBuildMetadataCheckName(name string) bool {
	return name == "build-metadata" || name == "build-metadata-result"
}

// RerunFailedJobs reruns the failed jobs of one workflow run.
func (c *GitHubClient) RerunFailedJobs(ctx context.Context, repo string, runID int64) *GitHubError {
	repo = strings.TrimSpace(repo)
	if repo == "" || runID <= 0 {
		return &GitHubError{Status: http.StatusBadRequest, Message: "invalid repo or run id for rerun-failed-jobs"}
	}
	path := fmt.Sprintf("/repos/%s/actions/runs/%d/rerun-failed-jobs", repo, runID)
	status, raw, gerr := c.do(ctx, http.MethodPost, path, strings.NewReader(`{}`), 64<<10)
	if gerr != nil {
		if gerr.Status == http.StatusForbidden && strings.Contains(strings.ToLower(gerr.Message), "already running") {
			return nil
		}
		return gerr
	}
	if status >= http.StatusOK && status < http.StatusMultipleChoices {
		return nil
	}
	return &GitHubError{Status: status, Message: fmt.Sprintf("rerun-failed-jobs returned status %d: %s", status, strings.TrimSpace(string(raw)))}
}

// normalizeMergeMethod normalizes a GitHub auto-merge method to one of the
// REST merge endpoint's accepted values, defaulting empty or unknown values
// to "squash".
func normalizeMergeMethod(method string) string {
	switch strings.ToLower(strings.TrimSpace(method)) {
	case "merge":
		return "merge"
	case "rebase":
		return "rebase"
	default:
		return "squash"
	}
}

// MergePR merges one pull request via PUT /repos/{repo}/pulls/{prNumber}/merge
// fenced on headSHA so GitHub atomically rejects head races with 409.
func (c *GitHubClient) MergePR(ctx context.Context, repo string, prNumber int, headSHA, mergeMethod string) (MergePROutcome, *GitHubError) {
	repo = strings.TrimSpace(repo)
	headSHA = strings.TrimSpace(headSHA)
	if repo == "" || prNumber <= 0 || headSHA == "" {
		return "", &GitHubError{Status: http.StatusBadRequest, Message: "invalid repo, pr number, or head sha for merge"}
	}
	payload, err := json.Marshal(struct {
		SHA         string `json:"sha"`
		MergeMethod string `json:"merge_method"`
	}{
		SHA:         headSHA,
		MergeMethod: normalizeMergeMethod(mergeMethod),
	})
	if err != nil {
		return "", &GitHubError{Message: fmt.Sprintf("marshal merge pr request: %v", err)}
	}
	path := fmt.Sprintf("/repos/%s/pulls/%d/merge", repo, prNumber)
	status, raw, gerr := c.do(ctx, http.MethodPut, path, bytes.NewReader(payload), 64<<10)
	if gerr != nil {
		return "", gerr
	}
	switch status {
	case http.StatusOK:
		return MergePRMerged, nil
	case http.StatusMethodNotAllowed, http.StatusConflict, http.StatusUnprocessableEntity:
		return MergePRBlocked, nil
	default:
		return "", &GitHubError{Status: status, Message: fmt.Sprintf("merge pr returned status %d: %s", status, gitHubMessage(raw))}
	}
}

// IsMergeabilityUnknown reports whether GitHub has not computed
// mergeability yet.
func IsMergeabilityUnknown(pr GitHubPR) bool {
	if pr.Mergeable != nil {
		return false
	}
	state := strings.TrimSpace(pr.MergeableState)
	return state == "" || strings.EqualFold(state, "unknown")
}

// GetCommitTime returns the committer date of sha in repo, which for a merge
// commit is when it merged.
func (c *GitHubClient) GetCommitTime(ctx context.Context, repo, sha string) (time.Time, *GitHubError) {
	repo = strings.TrimSpace(repo)
	sha = strings.TrimSpace(sha)
	if repo == "" || sha == "" {
		return time.Time{}, &GitHubError{Status: http.StatusBadRequest, Message: "invalid repo or sha for commit time"}
	}
	var commit struct {
		Committer struct {
			Date time.Time `json:"date"`
		} `json:"committer"`
	}
	path := fmt.Sprintf("/repos/%s/git/commits/%s", repo, url.PathEscape(sha))
	if gerr := c.getJSON(ctx, path, 1<<20, &commit); gerr != nil {
		return time.Time{}, gerr
	}
	if commit.Committer.Date.IsZero() {
		return time.Time{}, &GitHubError{Status: http.StatusUnprocessableEntity, Message: fmt.Sprintf("commit %s has no committer date", sha)}
	}
	return commit.Committer.Date, nil
}

// RevisionIncludes reports whether revision is commit or a descendant of it in
// repo; an empty revision includes nothing.
func (c *GitHubClient) RevisionIncludes(ctx context.Context, repo, revision, commit string) (bool, *GitHubError) {
	revision = strings.TrimSpace(revision)
	commit = strings.TrimSpace(commit)
	if revision == "" {
		return false, nil
	}
	if revision == commit {
		return true, nil
	}
	repo = strings.TrimSpace(repo)
	if repo == "" || commit == "" {
		return false, &GitHubError{Status: http.StatusBadRequest, Message: "invalid repo or commit for revision compare"}
	}
	var comparison struct {
		Status string `json:"status"`
	}
	path := fmt.Sprintf("/repos/%s/compare/%s...%s?per_page=1", repo, url.PathEscape(commit), url.PathEscape(revision))
	if gerr := c.getJSON(ctx, path, 16<<20, &comparison); gerr != nil {
		return false, gerr
	}
	return comparison.Status == "identical" || comparison.Status == "ahead", nil
}

// FetchWorkflowRun reads one GitHub Actions workflow run by ID.
func (c *GitHubClient) FetchWorkflowRun(ctx context.Context, repo string, runID int64) (MetadataWorkflowRun, *GitHubError) {
	repo = strings.TrimSpace(repo)
	if repo == "" || runID <= 0 {
		return MetadataWorkflowRun{}, &GitHubError{Status: http.StatusBadRequest, Message: "invalid repo or run id for workflow run fetch"}
	}
	var run MetadataWorkflowRun
	path := fmt.Sprintf("/repos/%s/actions/runs/%d", repo, runID)
	if gerr := c.getJSON(ctx, path, 2<<20, &run); gerr != nil {
		return MetadataWorkflowRun{}, gerr
	}
	return run, nil
}

func listGitHubPagesBySHA[T any](ctx context.Context, c *GitHubClient, repo, sha, field string, maxBytes int64, pathTmpl string) ([]T, *GitHubError) {
	repo = strings.TrimSpace(repo)
	sha = strings.TrimSpace(sha)
	if repo == "" || sha == "" {
		return nil, &GitHubError{Status: http.StatusBadRequest, Message: "invalid repo or sha for " + field}
	}
	var all []T
	for page := 1; page <= MaxMetadataListPages; page++ {
		path := fmt.Sprintf(pathTmpl, repo, sha, MetadataListPageSize, page)
		var envelope map[string]json.RawMessage
		if gerr := c.getJSON(ctx, path, maxBytes, &envelope); gerr != nil {
			return nil, gerr
		}
		var items []T
		if raw := envelope[field]; len(raw) > 0 {
			if err := json.Unmarshal(raw, &items); err != nil {
				return nil, &GitHubError{Status: http.StatusOK, Message: fmt.Sprintf("unmarshal github %s %s: %v", field, path, err)}
			}
		}
		all = append(all, items...)
		if len(items) < MetadataListPageSize {
			return all, nil
		}
	}
	return nil, &GitHubError{Status: http.StatusUnprocessableEntity, Message: fmt.Sprintf("%s listing exceeds %d pages", field, MaxMetadataListPages)}
}

// ListCommitCheckRuns lists all check runs for a commit across pages (up to MaxMetadataListPages).
func (c *GitHubClient) ListCommitCheckRuns(ctx context.Context, repo, sha string) ([]GitHubMetadataCheck, *GitHubError) {
	return listGitHubPagesBySHA[GitHubMetadataCheck](ctx, c, repo, url.PathEscape(strings.TrimSpace(sha)), "check_runs", 8<<20, "/repos/%s/commits/%s/check-runs?filter=all&per_page=%d&page=%d")
}

// ListCommitStatuses lists all commit statuses for a commit across pages (up to MaxMetadataListPages).
func (c *GitHubClient) ListCommitStatuses(ctx context.Context, repo, sha string) ([]GitHubCommitStatus, *GitHubError) {
	return listGitHubPagesBySHA[GitHubCommitStatus](ctx, c, repo, url.PathEscape(strings.TrimSpace(sha)), "statuses", 4<<20, "/repos/%s/commits/%s/status?per_page=%d&page=%d")
}

// ListWorkflowRunsBySHA lists all workflow runs for a head SHA across pages (up to MaxMetadataListPages).
func (c *GitHubClient) ListWorkflowRunsBySHA(ctx context.Context, repo, sha string) ([]MetadataWorkflowRun, *GitHubError) {
	return listGitHubPagesBySHA[MetadataWorkflowRun](ctx, c, repo, url.QueryEscape(strings.TrimSpace(sha)), "workflow_runs", 4<<20, "/repos/%s/actions/runs?head_sha=%s&per_page=%d&page=%d")
}

// GetCommitParents reads a commit's canonical SHA and parent SHAs.
func (c *GitHubClient) GetCommitParents(ctx context.Context, repo, sha string) (string, []string, *GitHubError) {
	repo = strings.TrimSpace(repo)
	sha = strings.TrimSpace(sha)
	if repo == "" || sha == "" {
		return "", nil, &GitHubError{Status: http.StatusBadRequest, Message: "invalid repo or sha for commit parents"}
	}
	var commit struct {
		SHA     string `json:"sha"`
		Parents []struct {
			SHA string `json:"sha"`
		} `json:"parents"`
	}
	path := fmt.Sprintf("/repos/%s/commits/%s", repo, url.PathEscape(sha))
	if gerr := c.getJSON(ctx, path, 2<<20, &commit); gerr != nil {
		return "", nil, gerr
	}
	parents := make([]string, 0, len(commit.Parents))
	for _, p := range commit.Parents {
		parents = append(parents, p.SHA)
	}
	return commit.SHA, parents, nil
}

const (
	maxPRFilesPages = 5
	prFilesPageSize = 100
)

// ListPRChangedFiles lists the deduplicated file paths (including previous_filename
// for renames) changed by prNumber in repo across up to 5 pages (500 files).
// Returns an error when the listing is truncated at the page cap so callers can fail open.
func (c *GitHubClient) ListPRChangedFiles(ctx context.Context, repo string, prNumber int) ([]string, *GitHubError) {
	repo = strings.TrimSpace(repo)
	if repo == "" || prNumber <= 0 {
		return nil, &GitHubError{Status: http.StatusBadRequest, Message: "invalid repo or pr number for pull request files"}
	}
	seen := make(map[string]struct{})
	var files []string
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" {
			return
		}
		if _, ok := seen[name]; ok {
			return
		}
		seen[name] = struct{}{}
		files = append(files, name)
	}
	for page := 1; page <= maxPRFilesPages; page++ {
		path := fmt.Sprintf("/repos/%s/pulls/%d/files?per_page=%d&page=%d", repo, prNumber, prFilesPageSize, page)
		var items []struct {
			Filename         string `json:"filename"`
			PreviousFilename string `json:"previous_filename"`
		}
		if gerr := c.getJSON(ctx, path, 4<<20, &items); gerr != nil {
			return nil, gerr
		}
		for _, item := range items {
			add(item.Filename)
			add(item.PreviousFilename)
		}
		if len(items) < prFilesPageSize {
			return files, nil
		}
	}
	return nil, &GitHubError{Status: http.StatusUnprocessableEntity, Message: fmt.Sprintf("pull request files listing exceeds %d pages", maxPRFilesPages)}
}
