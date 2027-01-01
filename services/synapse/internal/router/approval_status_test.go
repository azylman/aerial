package router

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
)

type postedCommitStatus struct {
	Path        string `json:"-"`
	State       string `json:"state"`
	Context     string `json:"context"`
	Description string `json:"description"`
}

type postedCheckRun struct {
	Path          string `json:"-"`
	HasConclusion bool   `json:"-"`
	Name          string `json:"name"`
	HeadSHA       string `json:"head_sha"`
	Status        string `json:"status"`
	Conclusion    string `json:"conclusion"`
	Output        struct {
		Title   string `json:"title"`
		Summary string `json:"summary"`
	} `json:"output"`
}

type legacyCommitStatus struct {
	Context string `json:"context"`
	State   string `json:"state"`
}

type approvalGitHubMock struct {
	mu               sync.Mutex
	reviewsPages     map[int][]GitHubPRReview
	reviewsErr       int
	combinedStatuses []legacyCommitStatus
	checkRunCode     int
	checkRunHeaders  map[string]string
	checkRunBody     string
	statusCode       int
	reviewCalls      int
	checkRuns        []postedCheckRun
	statuses         []postedCommitStatus
}

func (m *approvalGitHubMock) serve(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()

		switch {
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/reviews"):
			m.reviewCalls++
			if m.reviewsErr != 0 {
				w.WriteHeader(m.reviewsErr)
				return
			}
			page := 1
			if rawPage := r.URL.Query().Get("page"); rawPage != "" {
				if p, err := strconv.Atoi(rawPage); err == nil && p > 0 {
					page = p
				}
			}
			revs := m.reviewsPages[page]
			if revs == nil {
				revs = []GitHubPRReview{}
			}
			w.Header().Set("Content-Type", "application/json")
			assert.NoError(t, json.NewEncoder(w).Encode(revs), "encode reviews")

		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/status"):
			w.Header().Set("Content-Type", "application/json")
			assert.NoError(t, json.NewEncoder(w).Encode(struct {
				Statuses []legacyCommitStatus `json:"statuses"`
			}{Statuses: m.combinedStatuses}), "encode combined status")

		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/check-runs"):
			m.handleCheckRunPost(t, w, r)

		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/statuses/"):
			var body postedCommitStatus
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&body), "decode status body")
			body.Path = r.URL.Path
			m.statuses = append(m.statuses, body)
			code := m.statusCode
			if code == 0 {
				code = http.StatusCreated
			}
			w.WriteHeader(code)

		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func (m *approvalGitHubMock) handleCheckRunPost(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	raw, err := io.ReadAll(r.Body)
	assert.NoError(t, err, "read check-run body")
	var body postedCheckRun
	assert.NoError(t, json.Unmarshal(raw, &body), "decode check-run body")
	var rawMap map[string]any
	assert.NoError(t, json.Unmarshal(raw, &rawMap), "decode raw check-run map")
	_, body.HasConclusion = rawMap["conclusion"]
	body.Path = r.URL.Path
	m.checkRuns = append(m.checkRuns, body)
	for k, v := range m.checkRunHeaders {
		w.Header().Set(k, v)
	}
	code := m.checkRunCode
	if code == 0 {
		code = http.StatusCreated
	}
	w.WriteHeader(code)
	if m.checkRunBody != "" {
		_, _ = w.Write([]byte(m.checkRunBody))
	}
}

func (m *approvalGitHubMock) snapshot() (int, []postedCheckRun, []postedCommitStatus) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.reviewCalls, append([]postedCheckRun(nil), m.checkRuns...), append([]postedCommitStatus(nil), m.statuses...)
}

func approvalReview(login, state, commitID string) GitHubPRReview {
	var r GitHubPRReview
	r.State = state
	r.CommitID = commitID
	r.User.Login = login
	return r
}

func approvalPRPayloadWithBody(repo, headRepo, action, author, state string, merged bool, sha, body string) []byte {
	var headRepoJSON string
	if headRepo != "" {
		headRepoJSON = fmt.Sprintf(`"repo":{"full_name":%q},`, headRepo)
	}
	return []byte(fmt.Sprintf(`{
		"action": %q,
		"number": 42,
		"pull_request": {
			"number": 42,
			"state": %q,
			"merged": %t,
			"title": "Harden fork approval",
			"body": %q,
			"user": {"login": %q},
			"head": {%s"ref": "feat/test", "sha": %q}
		},
		"repository": {"full_name": %q},
		"sender": {"login": %q}
	}`, action, state, merged, body, author, headRepoJSON, sha, repo, author))
}

func approvalPRPayload(repo, headRepo, action, author, state string, merged bool, sha string) []byte {
	return approvalPRPayloadWithBody(repo, headRepo, action, author, state, merged, sha, "")
}

func approvalReviewPayload(repo, headRepo, action, prAuthor, prSHA, reviewer, reviewState, reviewSHA string) []byte {
	var headRepoJSON string
	if headRepo != "" {
		headRepoJSON = fmt.Sprintf(`"repo":{"full_name":%q},`, headRepo)
	}
	return []byte(fmt.Sprintf(`{
		"action": %q,
		"review": {
			"id": 9001,
			"state": %q,
			"commit_id": %q,
			"user": {"login": %q}
		},
		"pull_request": {
			"number": 42,
			"state": "open",
			"merged": false,
			"title": "External PR",
			"user": {"login": %q},
			"head": {%s"ref": "feat/external", "sha": %q}
		},
		"repository": {"full_name": %q}
	}`, action, reviewState, reviewSHA, reviewer, prAuthor, headRepoJSON, prSHA, repo))
}

func hundredCommentReviews() []GitHubPRReview {
	out := make([]GitHubPRReview, 100)
	for i := range out {
		out[i] = approvalReview("reviewer-x", "COMMENTED", "sha-other")
	}
	return out
}

func assertPostedApprovalChecks(t *testing.T, gh *approvalGitHubMock, wantReviewCalls int, wantStates []string, wantDesc, headSHA string) {
	t.Helper()
	gotReviewCalls, gotCheckRuns, gotStatuses := gh.snapshot()
	assert.Equal(t, wantReviewCalls, gotReviewCalls)
	assert.Empty(t, gotStatuses, "unexpected commit status fallback calls")
	require.Len(t, gotCheckRuns, len(wantStates))
	for i, wantState := range wantStates {
		cr := gotCheckRuns[i]
		assert.Equal(t, "/repos/acme/aerial/check-runs", cr.Path, "checkRun[%d].Path", i)
		assert.Equal(t, prwire.MaintainerApprovalCheckName, cr.Name, "checkRun[%d].Name", i)
		assert.Equal(t, headSHA, cr.HeadSHA, "checkRun[%d].HeadSHA", i)
		if wantState == commitStatusSuccess {
			assert.Equal(t, "completed", cr.Status, "checkRun[%d].Status", i)
			assert.True(t, cr.HasConclusion, "checkRun[%d] should include conclusion", i)
			assert.Equal(t, "success", cr.Conclusion, "checkRun[%d].Conclusion", i)
		} else {
			assert.Equal(t, "in_progress", cr.Status, "checkRun[%d].Status", i)
			assert.False(t, cr.HasConclusion, "checkRun[%d] should omit conclusion", i)
		}
		if wantDesc != "" {
			assert.Equal(t, wantDesc, cr.Output.Title, "checkRun[%d].Output.Title", i)
			assert.Equal(t, wantDesc, cr.Output.Summary, "checkRun[%d].Output.Summary", i)
		}
	}
}

func twentyFullReviewPages(owner, headSHA string) map[int][]GitHubPRReview {
	pages := make(map[int][]GitHubPRReview, approvalMaxReviewPages)
	for p := 1; p <= approvalMaxReviewPages; p++ {
		page := hundredCommentReviews()
		if p == 1 {
			page[0] = approvalReview(owner, "APPROVED", headSHA)
		}
		pages[p] = page
	}
	return pages
}

type approvalPRTestCase struct {
	name            string
	cfg             Config
	payload         []byte
	reviewsPages    map[int][]GitHubPRReview
	reviewsErr      int
	checkRunCode    int
	wantErr         bool
	wantReviewCalls int
	wantStates      []string
	wantDesc        string
}

func runApprovalPRCases(t *testing.T, headSHA string, tests []approvalPRTestCase) {
	t.Helper()
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gh := &approvalGitHubMock{
				reviewsPages: tc.reviewsPages,
				reviewsErr:   tc.reviewsErr,
				checkRunCode: tc.checkRunCode,
			}
			cfg := tc.cfg
			cfg.GitHubAPIURL = gh.serve(t)
			h := newOwnedHarness(t, cfg, &ownedIngress{
				sendCode: http.StatusAccepted,
				callCode: http.StatusOK,
				callBody: `{"target_id":"100000000000000001"}`,
			}, "")

			res, err := h.srv.ProcessGitHubEvent(ownedCtx(), ghEventPullRequest, "d-approval", tc.payload)
			if tc.wantErr {
				require.Error(t, err, "ProcessGitHubEvent() error = nil, want non-nil")
				assertPostedApprovalChecks(t, gh, tc.wantReviewCalls, tc.wantStates, tc.wantDesc, headSHA)
				return
			}
			require.NoError(t, err, "ProcessGitHubEvent() error")
			require.Equal(t, 42, res.PRNumber)
			assertPostedApprovalChecks(t, gh, tc.wantReviewCalls, tc.wantStates, tc.wantDesc, headSHA)
		})
	}
}

func TestSyncMaintainerApprovalStatus_TrustedAndSkips(t *testing.T) {
	t.Parallel()

	const (
		repo    = "acme/aerial"
		owner   = "owner-user"
		headSHA = "abc1234deadbeef"
	)

	runApprovalPRCases(t, headSHA, []approvalPRTestCase{
		{
			name:            "same repo owner bypasses reviews and posts success",
			cfg:             Config{Bots: defaultOwnerBots, GitHubOwner: owner, AutoUpdatePRAuthors: []string{"contrib-a"}},
			payload:         approvalPRPayload(repo, repo, "opened", owner, "open", false, headSHA),
			wantReviewCalls: 0,
			wantStates:      []string{"success"},
			wantDesc:        "Trusted contributor on same-repo branch",
		},
		{
			name:            "same repo auto_update_pr_authors bypasses reviews and posts success",
			cfg:             Config{Bots: defaultOwnerBots, GitHubOwner: owner, AutoUpdatePRAuthors: []string{"contrib-a"}},
			payload:         approvalPRPayload(repo, repo, "synchronize", "contrib-a", "open", false, headSHA),
			wantReviewCalls: 0,
			wantStates:      []string{"success"},
			wantDesc:        "Trusted contributor on same-repo branch",
		},
		{
			name:            "same repo dependabot bypasses reviews and posts success",
			cfg:             Config{Bots: defaultOwnerBots, GitHubOwner: owner},
			payload:         approvalPRPayload(repo, repo, "ready_for_review", "dependabot[bot]", "open", false, headSHA),
			wantReviewCalls: 0,
			wantStates:      []string{"success"},
			wantDesc:        "Trusted contributor on same-repo branch",
		},
		{
			name:            "non-default-owner synapse posts nothing",
			cfg:             Config{GitHubOwner: owner},
			payload:         approvalPRPayload(repo, repo, "opened", owner, "open", false, headSHA),
			wantReviewCalls: 0,
		},
		{
			name:            "closed PR posts nothing",
			cfg:             Config{Bots: defaultOwnerBots, GitHubOwner: owner},
			payload:         approvalPRPayload(repo, repo, "opened", owner, "closed", false, headSHA),
			wantReviewCalls: 0,
		},
		{
			name:            "merged PR posts nothing",
			cfg:             Config{Bots: defaultOwnerBots, GitHubOwner: owner},
			payload:         approvalPRPayload(repo, repo, "opened", owner, "open", true, headSHA),
			wantReviewCalls: 0,
		},
	})
}

func TestSyncMaintainerApprovalStatus_ExternalReviews(t *testing.T) {
	t.Parallel()

	const (
		repo    = "acme/aerial"
		owner   = "owner-user"
		headSHA = "abc1234deadbeef"
		oldSHA  = "0000000deadbeef"
	)

	runApprovalPRCases(t, headSHA, []approvalPRTestCase{
		{
			name:            "fork PR from trusted username does not bypass and posts pending when unapproved",
			cfg:             Config{Bots: defaultOwnerBots, GitHubOwner: owner, AutoUpdatePRAuthors: []string{"contrib-a"}},
			payload:         approvalPRPayload(repo, "contrib-a/aerial", "opened", "contrib-a", "open", false, headSHA),
			wantReviewCalls: 1,
			wantStates:      []string{"pending"},
			wantDesc:        "Waiting for maintainer approval on current commit",
		},
		{
			name:            "external PR with no reviews posts pending",
			cfg:             Config{Bots: defaultOwnerBots, GitHubOwner: owner},
			payload:         approvalPRPayload(repo, "stranger/aerial", "edited", "stranger", "open", false, headSHA),
			wantReviewCalls: 1,
			wantStates:      []string{"pending"},
			wantDesc:        "Waiting for maintainer approval on current commit",
		},
		{
			name:            "external PR approved by owner on current head posts success",
			cfg:             Config{Bots: defaultOwnerBots, GitHubOwner: owner},
			payload:         approvalPRPayload(repo, "stranger/aerial", "reopened", "stranger", "open", false, headSHA),
			reviewsPages:    map[int][]GitHubPRReview{1: {approvalReview(owner, "APPROVED", headSHA)}},
			wantReviewCalls: 1,
			wantStates:      []string{"success"},
			wantDesc:        "Approved by maintainer on current commit",
		},
		{
			name:            "external PR approved by owner on stale SHA posts pending",
			cfg:             Config{Bots: defaultOwnerBots, GitHubOwner: owner},
			payload:         approvalPRPayload(repo, "stranger/aerial", "synchronize", "stranger", "open", false, headSHA),
			reviewsPages:    map[int][]GitHubPRReview{1: {approvalReview(owner, "APPROVED", oldSHA)}},
			wantReviewCalls: 1,
			wantStates:      []string{"pending"},
			wantDesc:        "Waiting for maintainer approval on current commit",
		},
		{
			name:    "external PR approved by owner followed by COMMENTED review stays success",
			cfg:     Config{Bots: defaultOwnerBots, GitHubOwner: owner},
			payload: approvalPRPayload(repo, "stranger/aerial", "opened", "stranger", "open", false, headSHA),
			reviewsPages: map[int][]GitHubPRReview{1: {
				approvalReview(owner, "APPROVED", headSHA),
				approvalReview(owner, "COMMENTED", headSHA),
			}},
			wantReviewCalls: 1,
			wantStates:      []string{"success"},
			wantDesc:        "Approved by maintainer on current commit",
		},
		{
			name:    "external PR approved then changes requested posts pending",
			cfg:     Config{Bots: defaultOwnerBots, GitHubOwner: owner},
			payload: approvalPRPayload(repo, "stranger/aerial", "opened", "stranger", "open", false, headSHA),
			reviewsPages: map[int][]GitHubPRReview{1: {
				approvalReview(owner, "APPROVED", headSHA),
				approvalReview(owner, "CHANGES_REQUESTED", headSHA),
			}},
			wantReviewCalls: 1,
			wantStates:      []string{"pending"},
			wantDesc:        "Waiting for maintainer approval on current commit",
		},
		{
			name:    "external PR approved then dismissed posts pending",
			cfg:     Config{Bots: defaultOwnerBots, GitHubOwner: owner},
			payload: approvalPRPayload(repo, "stranger/aerial", "opened", "stranger", "open", false, headSHA),
			reviewsPages: map[int][]GitHubPRReview{1: {
				approvalReview(owner, "APPROVED", headSHA),
				approvalReview(owner, "DISMISSED", headSHA),
			}},
			wantReviewCalls: 1,
			wantStates:      []string{"pending"},
			wantDesc:        "Waiting for maintainer approval on current commit",
		},
		{
			name:            "external PR approved by non-owner posts pending",
			cfg:             Config{Bots: defaultOwnerBots, GitHubOwner: owner},
			payload:         approvalPRPayload(repo, "stranger/aerial", "opened", "stranger", "open", false, headSHA),
			reviewsPages:    map[int][]GitHubPRReview{1: {approvalReview("other-reviewer", "APPROVED", headSHA)}},
			wantReviewCalls: 1,
			wantStates:      []string{"pending"},
			wantDesc:        "Waiting for maintainer approval on current commit",
		},
		{
			name:    "multi-page reviews finds owner approval on page 2",
			cfg:     Config{Bots: defaultOwnerBots, GitHubOwner: owner},
			payload: approvalPRPayload(repo, "stranger/aerial", "opened", "stranger", "open", false, headSHA),
			reviewsPages: map[int][]GitHubPRReview{
				1: hundredCommentReviews(),
				2: {approvalReview(owner, "APPROVED", headSHA)},
			},
			wantReviewCalls: 2,
			wantStates:      []string{"success"},
			wantDesc:        "Approved by maintainer on current commit",
		},
		{
			name:            "foreign-bot metadata PR still receives status on default-owner synapse",
			cfg:             Config{Bots: defaultOwnerBots, GitHubOwner: owner},
			payload:         approvalPRPayloadWithBody(repo, "stranger/aerial", "opened", "stranger", "open", false, headSHA, `<!-- aerial-pr: {"agent":"other-bot"} -->`),
			wantReviewCalls: 1,
			wantStates:      []string{"pending"},
			wantDesc:        "Waiting for maintainer approval on current commit",
		},
		{
			name:            "truncated reviews at pagination cap posts pending instead of trusting partial list",
			cfg:             Config{Bots: defaultOwnerBots, GitHubOwner: owner},
			payload:         approvalPRPayload(repo, "stranger/aerial", "opened", "stranger", "open", false, headSHA),
			reviewsPages:    twentyFullReviewPages(owner, headSHA),
			wantReviewCalls: approvalMaxReviewPages,
			wantStates:      []string{"pending"},
			wantDesc:        "Too many reviews to verify maintainer approval",
		},
		{
			name:            "422 from check-runs API does not fail pull_request processing",
			cfg:             Config{Bots: defaultOwnerBots, GitHubOwner: owner},
			payload:         approvalPRPayload(repo, "stranger/aerial", "opened", "stranger", "open", false, headSHA),
			checkRunCode:    http.StatusUnprocessableEntity,
			wantReviewCalls: 1,
			wantStates:      []string{"pending"},
			wantDesc:        "Waiting for maintainer approval on current commit",
		},
		{
			name:            "reviews API error returns error for retry without posting status",
			cfg:             Config{Bots: defaultOwnerBots, GitHubOwner: owner},
			payload:         approvalPRPayload(repo, "stranger/aerial", "opened", "stranger", "open", false, headSHA),
			reviewsErr:      http.StatusInternalServerError,
			wantErr:         true,
			wantReviewCalls: 1,
		},
	})
}

func TestProcessGitHubEvent_PullRequestReview(t *testing.T) {
	t.Parallel()

	const (
		repo    = "acme/aerial"
		owner   = "owner-user"
		headSHA = "abc1234deadbeef"
	)

	tests := []struct {
		name            string
		payload         []byte
		reviewsPages    map[int][]GitHubPRReview
		checkRunCode    int
		wantErr         bool
		wantReviewCalls int
		wantStates      []string
	}{
		{
			name:            "submitted review by owner on head posts success",
			payload:         approvalReviewPayload(repo, "stranger/aerial", "submitted", "stranger", headSHA, owner, "APPROVED", headSHA),
			reviewsPages:    map[int][]GitHubPRReview{1: {approvalReview(owner, "APPROVED", headSHA)}},
			wantReviewCalls: 1,
			wantStates:      []string{"success"},
		},
		{
			name:            "dismissed review reverts to pending",
			payload:         approvalReviewPayload(repo, "stranger/aerial", "dismissed", "stranger", headSHA, owner, "DISMISSED", headSHA),
			reviewsPages:    map[int][]GitHubPRReview{1: {approvalReview(owner, "DISMISSED", headSHA)}},
			wantReviewCalls: 1,
			wantStates:      []string{"pending"},
		},
		{
			name:            "500 on check-run POST after dismissal returns error for retry",
			payload:         approvalReviewPayload(repo, "stranger/aerial", "dismissed", "stranger", headSHA, owner, "DISMISSED", headSHA),
			reviewsPages:    map[int][]GitHubPRReview{1: {approvalReview(owner, "DISMISSED", headSHA)}},
			checkRunCode:    http.StatusInternalServerError,
			wantErr:         true,
			wantReviewCalls: 1,
			wantStates:      []string{"pending"},
		},
		{
			name:            "edited review action is ignored",
			payload:         approvalReviewPayload(repo, "stranger/aerial", "edited", "stranger", headSHA, owner, "APPROVED", headSHA),
			wantReviewCalls: 0,
		},
		{
			name:    "invalid json returns error",
			payload: []byte(`{bad json`),
			wantErr: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gh := &approvalGitHubMock{reviewsPages: tc.reviewsPages, checkRunCode: tc.checkRunCode}
			h := newOwnedHarness(t, Config{
				Bots:         defaultOwnerBots,
				GitHubOwner:  owner,
				GitHubAPIURL: gh.serve(t),
			}, &ownedIngress{sendCode: http.StatusAccepted, callCode: http.StatusOK, callBody: "{}"}, "")

			res, err := h.srv.ProcessGitHubEvent(ownedCtx(), ghEventPullRequestReview, "d-review", tc.payload)
			if tc.wantErr {
				require.Error(t, err, "expected error, got nil")
				assertPostedApprovalChecks(t, gh, tc.wantReviewCalls, tc.wantStates, "", headSHA)
				return
			}
			require.NoError(t, err, "ProcessGitHubEvent() error")
			require.Equal(t, 42, res.PRNumber, "res = %+v, want PRNumber=42 HeadSHA=%s", res, headSHA)
			require.Equal(t, headSHA, res.HeadSHA, "res = %+v, want PRNumber=42 HeadSHA=%s", res, headSHA)
			assertPostedApprovalChecks(t, gh, tc.wantReviewCalls, tc.wantStates, "", headSHA)
		})
	}
}

func TestSyncMaintainerApprovalStatus_ApprovalPassedNotification(t *testing.T) {
	t.Parallel()

	const (
		repo    = "acme/aerial"
		owner   = "owner-user"
		headSHA = "abc1234deadbeef"
	)

	makePR := func(headRepo, author, state string, merged bool) GitHubPullRequest {
		var p GitHubPullRequestPayload
		require.NoError(t, json.Unmarshal(approvalPRPayload(repo, headRepo, "opened", author, state, merged, headSHA), &p))
		return p.PullRequest
	}

	tests := []struct {
		name               string
		pr                 GitHubPullRequest
		reviewsPages       map[int][]GitHubPRReview
		combinedStatuses   []legacyCommitStatus
		checkRunCode       int
		checkRunBody       string
		statusCode         int
		sendCode           int
		wantApprovalPassed bool
		wantFallbackStatus bool
	}{
		{
			name:               "trusted same-repo author sends HandleApprovalPassed",
			pr:                 makePR(repo, owner, "open", false),
			sendCode:           http.StatusAccepted,
			wantApprovalPassed: true,
		},
		{
			name:               "owner-approved external PR sends HandleApprovalPassed",
			pr:                 makePR("stranger/aerial", "stranger", "open", false),
			reviewsPages:       map[int][]GitHubPRReview{1: {approvalReview(owner, "APPROVED", headSHA)}},
			sendCode:           http.StatusAccepted,
			wantApprovalPassed: true,
		},
		{
			name:               "owner-approved external PR resolves pre-existing pending commit status and sends HandleApprovalPassed once",
			pr:                 makePR("stranger/aerial", "stranger", "open", false),
			reviewsPages:       map[int][]GitHubPRReview{1: {approvalReview(owner, "APPROVED", headSHA)}},
			combinedStatuses:   []legacyCommitStatus{{Context: prwire.MaintainerApprovalCheckName, State: commitStatusPending}},
			sendCode:           http.StatusAccepted,
			wantApprovalPassed: true,
			wantFallbackStatus: true,
		},
		{
			name:               "unapproved external PR posts pending and skips HandleApprovalPassed",
			pr:                 makePR("stranger/aerial", "stranger", "open", false),
			sendCode:           http.StatusAccepted,
			wantApprovalPassed: false,
		},
		{
			name:               "permission 403 from check-runs falls back to commit status and sends HandleApprovalPassed",
			pr:                 makePR(repo, owner, "open", false),
			checkRunCode:       http.StatusForbidden,
			checkRunBody:       `{"message":"Resource not accessible by integration"}`,
			statusCode:         http.StatusCreated,
			sendCode:           http.StatusAccepted,
			wantApprovalPassed: true,
			wantFallbackStatus: true,
		},
		{
			name:               "permission 403 from both check-runs and commit status skips HandleApprovalPassed",
			pr:                 makePR(repo, owner, "open", false),
			checkRunCode:       http.StatusForbidden,
			checkRunBody:       `{"message":"Resource not accessible by integration"}`,
			statusCode:         http.StatusForbidden,
			sendCode:           http.StatusAccepted,
			wantApprovalPassed: false,
			wantFallbackStatus: true,
		},
		{
			name:               "restate send failure logs warning without failing approval sync",
			pr:                 makePR(repo, owner, "open", false),
			sendCode:           http.StatusInternalServerError,
			wantApprovalPassed: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gh := &approvalGitHubMock{
				reviewsPages:     tc.reviewsPages,
				combinedStatuses: tc.combinedStatuses,
				checkRunCode:     tc.checkRunCode,
				checkRunBody:     tc.checkRunBody,
				statusCode:       tc.statusCode,
			}
			h := newOwnedHarness(t, Config{
				Bots:         defaultOwnerBots,
				GitHubOwner:  owner,
				GitHubAPIURL: gh.serve(t),
			}, &ownedIngress{sendCode: tc.sendCode, callCode: http.StatusOK, callBody: "{}"}, "")

			err := h.srv.syncMaintainerApprovalStatus(ownedCtx(), repo, ghActionOpened, tc.pr)
			require.NoError(t, err)

			_, gotCheckRuns, gotStatuses := gh.snapshot()
			require.Len(t, gotCheckRuns, 1)
			if tc.wantFallbackStatus {
				require.Len(t, gotStatuses, 1)
				assert.Equal(t, "/repos/acme/aerial/statuses/"+headSHA, gotStatuses[0].Path)
				assert.Equal(t, prwire.MaintainerApprovalCheckName, gotStatuses[0].Context)
				assert.Equal(t, commitStatusSuccess, gotStatuses[0].State)
			} else {
				assert.Empty(t, gotStatuses)
			}

			paths, bodies := h.ingress.sends()
			var approvalBodies []string
			wantPath := "/PRObject/acme%2Faerial%2342/" + prwire.PRHandlerApprovalPassed + "/send"
			for i, p := range paths {
				if p == wantPath {
					approvalBodies = append(approvalBodies, bodies[i])
				}
			}
			if !tc.wantApprovalPassed {
				assert.Empty(t, approvalBodies, "unexpected HandleApprovalPassed send")
				return
			}
			require.Len(t, approvalBodies, 1, "expected exactly 1 HandleApprovalPassed send, paths=%v", paths)
			var ev prwire.PREvent
			require.NoError(t, json.Unmarshal([]byte(approvalBodies[0]), &ev))
			assert.Equal(t, repo, ev.Repo)
			assert.Equal(t, 42, ev.PRNumber)
			assert.Equal(t, headSHA, ev.HeadSHA)
			assert.Equal(t, "feat/test", ev.Branch)
		})
	}
}

func TestPostGitHubApprovalCheck_RetryableErrorsDoNotFallback(t *testing.T) {
	t.Parallel()

	const (
		repo    = "acme/aerial"
		owner   = "owner-user"
		headSHA = "abc1234deadbeef"
	)

	tests := []struct {
		name            string
		checkRunCode    int
		checkRunHeaders map[string]string
		checkRunBody    string
	}{
		{
			name:            "rate-limited 403 with X-Ratelimit-Remaining 0 returns error without fallback",
			checkRunCode:    http.StatusForbidden,
			checkRunHeaders: map[string]string{"X-Ratelimit-Remaining": "0"},
			checkRunBody:    `{"message":"API rate limit exceeded"}`,
		},
		{
			name:            "rate-limited 403 with Retry-After returns error without fallback",
			checkRunCode:    http.StatusForbidden,
			checkRunHeaders: map[string]string{"Retry-After": "60"},
			checkRunBody:    `{"message":"You have exceeded a secondary rate limit"}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			gh := &approvalGitHubMock{
				checkRunCode:    tc.checkRunCode,
				checkRunHeaders: tc.checkRunHeaders,
				checkRunBody:    tc.checkRunBody,
			}
			h := newOwnedHarness(t, Config{
				Bots:         defaultOwnerBots,
				GitHubOwner:  owner,
				GitHubAPIURL: gh.serve(t),
			}, &ownedIngress{sendCode: http.StatusAccepted, callCode: http.StatusOK, callBody: "{}"}, "")

			posted, err := h.srv.postGitHubApprovalCheck(ownedCtx(), repo, headSHA, commitStatusSuccess, prwire.MaintainerApprovalCheckName, "Trusted contributor on same-repo branch")
			require.Error(t, err)
			assert.False(t, posted)

			_, gotCheckRuns, gotStatuses := gh.snapshot()
			require.Len(t, gotCheckRuns, 1)
			assert.Empty(t, gotStatuses, "retryable check-run error must not fall back to commit status")
		})
	}
}

func TestResolveLegacyPendingCommitStatus_Errors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		code    int
		wantErr bool
	}{
		{name: "retryable 500 returns error", code: http.StatusInternalServerError, wantErr: true},
		{name: "non-retryable 404 logs and returns nil", code: http.StatusNotFound, wantErr: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.code)
			}))
			t.Cleanup(srv.Close)

			s := NewRouterServer(fixedConfig(Config{GitHubOwner: "acme", GitHubAPIURL: srv.URL}), nil)
			err := s.resolveLegacyPendingCommitStatus(t.Context(), "acme/aerial", "abc123", prwire.MaintainerApprovalCheckName, "ok")
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func newClosedApprovalRouter(t *testing.T) *RouterServer {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close()
	return NewRouterServer(fixedConfig(Config{GitHubOwner: "acme", GitHubAPIURL: url}), nil)
}

func TestPostGitHubCommitStatus_Errors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		repo    string
		sha     string
		code    int
		wantErr bool
	}{
		{name: "missing sha returns error", repo: "acme/aerial", sha: "", wantErr: true},
		{name: "retryable 500 returns error", repo: "acme/aerial", sha: "abc123", code: http.StatusInternalServerError, wantErr: true},
		{name: "non-retryable 422 returns false without error", repo: "acme/aerial", sha: "abc123", code: http.StatusUnprocessableEntity, wantErr: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.code)
			}))
			t.Cleanup(srv.Close)

			s := NewRouterServer(fixedConfig(Config{GitHubOwner: "acme", GitHubAPIURL: srv.URL}), nil)
			ok, err := s.postGitHubCommitStatus(t.Context(), tc.repo, tc.sha, commitStatusSuccess, prwire.MaintainerApprovalCheckName, "ok")
			assert.False(t, ok)
			if tc.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}

	t.Run("transport failure returns error", func(t *testing.T) {
		t.Parallel()
		ok, err := newClosedApprovalRouter(t).postGitHubCommitStatus(t.Context(), "acme/aerial", "abc123", commitStatusSuccess, prwire.MaintainerApprovalCheckName, "ok")
		assert.False(t, ok)
		require.Error(t, err)
	})
}

func TestPostGitHubApprovalCheck_Errors(t *testing.T) {
	t.Parallel()

	const checkName = "test-approval-check"
	tests := []struct {
		name    string
		repo    string
		sha     string
		status  int
		wantErr bool
	}{
		{name: "missing sha returns error", repo: "acme/aerial", sha: "", wantErr: true},
		{name: "legacy cleanup 500 propagates error", repo: "acme/aerial", sha: "abc123", status: http.StatusCreated, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var gotName string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost {
					var body postedCheckRun
					assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
					gotName = body.Name
					w.WriteHeader(tc.status)
					return
				}
				w.WriteHeader(http.StatusInternalServerError)
			}))
			t.Cleanup(srv.Close)

			s := NewRouterServer(fixedConfig(Config{GitHubOwner: "acme", GitHubAPIURL: srv.URL}), nil)
			ok, err := s.postGitHubApprovalCheck(t.Context(), tc.repo, tc.sha, commitStatusSuccess, checkName, "ok")
			assert.False(t, ok)
			require.Equal(t, tc.wantErr, err != nil)
			if tc.sha != "" {
				assert.Equal(t, checkName, gotName)
			}
		})
	}

	t.Run("transport failure returns error", func(t *testing.T) {
		t.Parallel()
		ok, err := newClosedApprovalRouter(t).postGitHubApprovalCheck(t.Context(), "acme/aerial", "abc123", commitStatusSuccess, checkName, "ok")
		assert.False(t, ok)
		require.Error(t, err)
	})
}
