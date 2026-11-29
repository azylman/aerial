package router

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type postedCommitStatus struct {
	Path        string `json:"-"`
	State       string `json:"state"`
	Context     string `json:"context"`
	Description string `json:"description"`
}

type approvalGitHubMock struct {
	mu           sync.Mutex
	reviewsPages map[int][]GitHubPRReview
	reviewsErr   int
	statusCode   int
	reviewCalls  int
	statuses     []postedCommitStatus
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
			if err := json.NewEncoder(w).Encode(revs); err != nil {
				t.Errorf("encode reviews: %v", err)
			}

		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/statuses/"):
			var body postedCommitStatus
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode status body: %v", err)
			}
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

func (m *approvalGitHubMock) snapshot() (int, []postedCommitStatus) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.reviewCalls, append([]postedCommitStatus(nil), m.statuses...)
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

func assertPostedApprovalStatuses(t *testing.T, gh *approvalGitHubMock, wantReviewCalls int, wantStates []string, wantDesc, headSHA string) {
	t.Helper()
	gotReviewCalls, gotStatuses := gh.snapshot()
	if gotReviewCalls != wantReviewCalls {
		t.Errorf("reviewCalls = %d, want %d", gotReviewCalls, wantReviewCalls)
	}
	if len(gotStatuses) != len(wantStates) {
		t.Fatalf("posted statuses = %d, want %d (%+v)", len(gotStatuses), len(wantStates), gotStatuses)
	}
	for i, wantState := range wantStates {
		st := gotStatuses[i]
		if st.State != wantState {
			t.Errorf("status[%d].State = %q, want %q", i, st.State, wantState)
		}
		if st.Context != maintainerApprovalContext {
			t.Errorf("status[%d].Context = %q, want %q", i, st.Context, maintainerApprovalContext)
		}
		if wantDesc != "" && st.Description != wantDesc {
			t.Errorf("status[%d].Description = %q, want %q", i, st.Description, wantDesc)
		}
		if wantPath := "/repos/acme/aerial/statuses/" + headSHA; st.Path != wantPath {
			t.Errorf("status[%d].Path = %q, want %q", i, st.Path, wantPath)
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
	statusCode      int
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
				statusCode:   tc.statusCode,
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
				if err == nil {
					t.Fatal("ProcessGitHubEvent() error = nil, want non-nil")
				}
				assertPostedApprovalStatuses(t, gh, tc.wantReviewCalls, tc.wantStates, tc.wantDesc, headSHA)
				return
			}
			if err != nil {
				t.Fatalf("ProcessGitHubEvent() error = %v", err)
			}
			if res.PRNumber != 42 {
				t.Fatalf("res.PRNumber = %d, want 42", res.PRNumber)
			}
			assertPostedApprovalStatuses(t, gh, tc.wantReviewCalls, tc.wantStates, tc.wantDesc, headSHA)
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
			cfg:             Config{DefaultOwner: true, GitHubOwner: owner, AutoUpdatePRAuthors: []string{"contrib-a"}},
			payload:         approvalPRPayload(repo, repo, "opened", owner, "open", false, headSHA),
			wantReviewCalls: 0,
			wantStates:      []string{"success"},
			wantDesc:        "Trusted contributor on same-repo branch",
		},
		{
			name:            "same repo auto_update_pr_authors bypasses reviews and posts success",
			cfg:             Config{DefaultOwner: true, GitHubOwner: owner, AutoUpdatePRAuthors: []string{"contrib-a"}},
			payload:         approvalPRPayload(repo, repo, "synchronize", "contrib-a", "open", false, headSHA),
			wantReviewCalls: 0,
			wantStates:      []string{"success"},
			wantDesc:        "Trusted contributor on same-repo branch",
		},
		{
			name:            "same repo dependabot bypasses reviews and posts success",
			cfg:             Config{DefaultOwner: true, GitHubOwner: owner},
			payload:         approvalPRPayload(repo, repo, "ready_for_review", "dependabot[bot]", "open", false, headSHA),
			wantReviewCalls: 0,
			wantStates:      []string{"success"},
			wantDesc:        "Trusted contributor on same-repo branch",
		},
		{
			name:            "non-default-owner synapse posts nothing",
			cfg:             Config{DefaultOwner: false, GitHubOwner: owner},
			payload:         approvalPRPayload(repo, repo, "opened", owner, "open", false, headSHA),
			wantReviewCalls: 0,
		},
		{
			name:            "closed PR posts nothing",
			cfg:             Config{DefaultOwner: true, GitHubOwner: owner},
			payload:         approvalPRPayload(repo, repo, "opened", owner, "closed", false, headSHA),
			wantReviewCalls: 0,
		},
		{
			name:            "merged PR posts nothing",
			cfg:             Config{DefaultOwner: true, GitHubOwner: owner},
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
			cfg:             Config{DefaultOwner: true, GitHubOwner: owner, AutoUpdatePRAuthors: []string{"contrib-a"}},
			payload:         approvalPRPayload(repo, "contrib-a/aerial", "opened", "contrib-a", "open", false, headSHA),
			wantReviewCalls: 1,
			wantStates:      []string{"pending"},
			wantDesc:        "Waiting for maintainer approval on current commit",
		},
		{
			name:            "external PR with no reviews posts pending",
			cfg:             Config{DefaultOwner: true, GitHubOwner: owner},
			payload:         approvalPRPayload(repo, "stranger/aerial", "edited", "stranger", "open", false, headSHA),
			wantReviewCalls: 1,
			wantStates:      []string{"pending"},
			wantDesc:        "Waiting for maintainer approval on current commit",
		},
		{
			name:            "external PR approved by owner on current head posts success",
			cfg:             Config{DefaultOwner: true, GitHubOwner: owner},
			payload:         approvalPRPayload(repo, "stranger/aerial", "reopened", "stranger", "open", false, headSHA),
			reviewsPages:    map[int][]GitHubPRReview{1: {approvalReview(owner, "APPROVED", headSHA)}},
			wantReviewCalls: 1,
			wantStates:      []string{"success"},
			wantDesc:        "Approved by maintainer on current commit",
		},
		{
			name:            "external PR approved by owner on stale SHA posts pending",
			cfg:             Config{DefaultOwner: true, GitHubOwner: owner},
			payload:         approvalPRPayload(repo, "stranger/aerial", "synchronize", "stranger", "open", false, headSHA),
			reviewsPages:    map[int][]GitHubPRReview{1: {approvalReview(owner, "APPROVED", oldSHA)}},
			wantReviewCalls: 1,
			wantStates:      []string{"pending"},
			wantDesc:        "Waiting for maintainer approval on current commit",
		},
		{
			name:    "external PR approved by owner followed by COMMENTED review stays success",
			cfg:     Config{DefaultOwner: true, GitHubOwner: owner},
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
			cfg:     Config{DefaultOwner: true, GitHubOwner: owner},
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
			cfg:     Config{DefaultOwner: true, GitHubOwner: owner},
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
			cfg:             Config{DefaultOwner: true, GitHubOwner: owner},
			payload:         approvalPRPayload(repo, "stranger/aerial", "opened", "stranger", "open", false, headSHA),
			reviewsPages:    map[int][]GitHubPRReview{1: {approvalReview("other-reviewer", "APPROVED", headSHA)}},
			wantReviewCalls: 1,
			wantStates:      []string{"pending"},
			wantDesc:        "Waiting for maintainer approval on current commit",
		},
		{
			name:    "multi-page reviews finds owner approval on page 2",
			cfg:     Config{DefaultOwner: true, GitHubOwner: owner},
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
			cfg:             Config{DefaultOwner: true, GitHubOwner: owner, BotID: "aerial"},
			payload:         approvalPRPayloadWithBody(repo, "stranger/aerial", "opened", "stranger", "open", false, headSHA, `<!-- aerial-pr: {"agent":"other-bot"} -->`),
			wantReviewCalls: 1,
			wantStates:      []string{"pending"},
			wantDesc:        "Waiting for maintainer approval on current commit",
		},
		{
			name:            "truncated reviews at pagination cap posts pending instead of trusting partial list",
			cfg:             Config{DefaultOwner: true, GitHubOwner: owner},
			payload:         approvalPRPayload(repo, "stranger/aerial", "opened", "stranger", "open", false, headSHA),
			reviewsPages:    twentyFullReviewPages(owner, headSHA),
			wantReviewCalls: approvalMaxReviewPages,
			wantStates:      []string{"pending"},
			wantDesc:        "Too many reviews to verify maintainer approval",
		},
		{
			name:            "403 from statuses API does not fail pull_request processing",
			cfg:             Config{DefaultOwner: true, GitHubOwner: owner},
			payload:         approvalPRPayload(repo, "stranger/aerial", "opened", "stranger", "open", false, headSHA),
			statusCode:      http.StatusForbidden,
			wantReviewCalls: 1,
			wantStates:      []string{"pending"},
			wantDesc:        "Waiting for maintainer approval on current commit",
		},
		{
			name:            "reviews API error returns error for retry without posting status",
			cfg:             Config{DefaultOwner: true, GitHubOwner: owner},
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
		statusCode      int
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
			name:            "500 on status POST after dismissal returns error for retry",
			payload:         approvalReviewPayload(repo, "stranger/aerial", "dismissed", "stranger", headSHA, owner, "DISMISSED", headSHA),
			reviewsPages:    map[int][]GitHubPRReview{1: {approvalReview(owner, "DISMISSED", headSHA)}},
			statusCode:      http.StatusInternalServerError,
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
			gh := &approvalGitHubMock{reviewsPages: tc.reviewsPages, statusCode: tc.statusCode}
			h := newOwnedHarness(t, Config{
				DefaultOwner: true,
				GitHubOwner:  owner,
				GitHubAPIURL: gh.serve(t),
			}, &ownedIngress{sendCode: http.StatusAccepted, callCode: http.StatusOK, callBody: "{}"}, "")

			res, err := h.srv.ProcessGitHubEvent(ownedCtx(), ghEventPullRequestReview, "d-review", tc.payload)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				assertPostedApprovalStatuses(t, gh, tc.wantReviewCalls, tc.wantStates, "", headSHA)
				return
			}
			if err != nil {
				t.Fatalf("ProcessGitHubEvent() error = %v", err)
			}
			if res.PRNumber != 42 || res.HeadSHA != headSHA {
				t.Fatalf("res = %+v, want PRNumber=42 HeadSHA=%s", res, headSHA)
			}
			gotReviewCalls, gotStatuses := gh.snapshot()
			if gotReviewCalls != tc.wantReviewCalls {
				t.Errorf("reviewCalls = %d, want %d", gotReviewCalls, tc.wantReviewCalls)
			}
			if len(gotStatuses) != len(tc.wantStates) {
				t.Fatalf("posted statuses = %d, want %d", len(gotStatuses), len(tc.wantStates))
			}
			for i, wantState := range tc.wantStates {
				if gotStatuses[i].State != wantState {
					t.Errorf("status[%d].State = %q, want %q", i, gotStatuses[i].State, wantState)
				}
			}
		})
	}
}
