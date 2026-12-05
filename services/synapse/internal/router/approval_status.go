package router

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/githubapi"
	"github.com/azylman/aerial/pkg/prwire"
)

const (
	maintainerApprovalContext = "Maintainer Approval"
	approvalReviewsPerPage    = 100
	approvalMaxReviewPages    = 20
	approvalReviewsMaxBytes   = 10 << 20
)

var errTruncatedReviews = errors.New("pull request reviews exceeded pagination cap")

func isApprovalSyncAction(action string) bool {
	switch action {
	case ghActionOpened, ghActionReopened, ghActionSynchronize, ghActionReadyForReview, "edited":
		return true
	default:
		return false
	}
}

func (s *RouterServer) syncPullRequestApproval(ctx context.Context, res *ResolvedGitHubEvent, pr GitHubPullRequest) error {
	if res == nil || res.PRNumber <= 0 || !isApprovalSyncAction(res.Action) {
		return nil
	}
	return s.syncMaintainerApprovalStatus(ctx, res.Repo, res.Action, pr)
}

func (s *RouterServer) syncMaintainerApprovalStatus(ctx context.Context, repo, action string, pr GitHubPullRequest) error {
	cfg := s.currentConfig()
	qualifiedRepo := githubapi.QualifyRepo(cfg.GitHubOwner, repo)
	if !cfg.OwnsDefault() || strings.TrimSpace(cfg.GitHubOwner) == "" || qualifiedRepo == "" ||
		pr.Number <= 0 || strings.TrimSpace(pr.Head.SHA) == "" || prwire.IsZeroSHA(pr.Head.SHA) ||
		pr.Merged || (pr.State != "" && !strings.EqualFold(pr.State, prOpen)) {
		return nil
	}

	if isSameRepoHead(qualifiedRepo, pr.Head) && s.isTrustedSelfRegistrationAuthor(pr.User.Login) {
		return s.postGitHubCommitStatus(ctx, qualifiedRepo, pr.Head.SHA, "success", maintainerApprovalContext, "Trusted contributor on same-repo branch")
	}

	reviews, err := s.fetchPRReviews(ctx, qualifiedRepo, pr.Number)
	if err != nil {
		if errors.Is(err, errTruncatedReviews) {
			slog.WarnContext(ctx, "[synapse] [approval] pull request reviews truncated at pagination cap; posting pending", "repo", qualifiedRepo, "pr", pr.Number, "action", action)
			return s.postGitHubCommitStatus(ctx, qualifiedRepo, pr.Head.SHA, "pending", maintainerApprovalContext, "Too many reviews to verify maintainer approval")
		}
		slog.WarnContext(ctx, "[synapse] [approval] failed to fetch pull request reviews", "repo", qualifiedRepo, "pr", pr.Number, "action", action, "error", err)
		if isRetryableFetchError(err) {
			return err
		}
		return nil
	}

	state := "pending"
	description := "Waiting for maintainer approval on current commit"
	if isApprovedByOwnerOnHead(reviews, cfg.GitHubOwner, pr.Head.SHA) {
		state = "success"
		description = "Approved by maintainer on current commit"
	}
	return s.postGitHubCommitStatus(ctx, qualifiedRepo, pr.Head.SHA, state, maintainerApprovalContext, description)
}

func (s *RouterServer) fetchPRReviews(ctx context.Context, qualifiedRepo string, prNumber int) ([]GitHubPRReview, error) {
	var all []GitHubPRReview
	for page := 1; page <= approvalMaxReviewPages; page++ {
		var batch []GitHubPRReview
		path := fmt.Sprintf("/repos/%s/pulls/%d/reviews?per_page=%d&page=%d", qualifiedRepo, prNumber, approvalReviewsPerPage, page)
		if err := s.getGitHubJSON(ctx, path, approvalReviewsMaxBytes, &batch); err != nil {
			return nil, err
		}
		all = append(all, batch...)
		if len(batch) < approvalReviewsPerPage {
			return all, nil
		}
	}
	return nil, errTruncatedReviews
}

func isApprovedByOwnerOnHead(reviews []GitHubPRReview, owner, headSHA string) bool {
	owner = strings.TrimSpace(owner)
	headSHA = strings.TrimSpace(headSHA)
	if owner == "" || headSHA == "" {
		return false
	}
	for _, rev := range slices.Backward(reviews) {
		if !strings.EqualFold(strings.TrimSpace(rev.User.Login), owner) {
			continue
		}
		switch strings.ToUpper(strings.TrimSpace(rev.State)) {
		case "APPROVED":
			return strings.EqualFold(strings.TrimSpace(rev.CommitID), headSHA)
		case "CHANGES_REQUESTED", "DISMISSED":
			return false
		}
	}
	return false
}

func isRetryableFetchError(err error) bool {
	if statusErr, ok := errors.AsType[*githubapi.StatusError](err); ok {
		return statusErr.RateLimited || statusErr.StatusCode >= 500
	}
	if _, ok := errors.AsType[*json.SyntaxError](err); ok {
		return false
	}
	_, isTypeErr := errors.AsType[*json.UnmarshalTypeError](err)
	return !isTypeErr
}

func (s *RouterServer) postGitHubCommitStatus(ctx context.Context, repo, sha, state, contextName, description string) error {
	qualifiedRepo := githubapi.QualifyRepo(s.currentConfig().GitHubOwner, repo)
	sha = strings.TrimSpace(sha)
	if qualifiedRepo == "" || sha == "" {
		return oops.In(errDomain).Errorf("missing repo or sha for commit status")
	}
	body, err := json.Marshal(struct {
		State       string `json:"state"`
		Context     string `json:"context"`
		Description string `json:"description"`
	}{
		State:       state,
		Context:     contextName,
		Description: description,
	})
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "marshal commit status")
	}
	path := fmt.Sprintf("/repos/%s/statuses/%s", qualifiedRepo, sha)
	req, err := s.newGitHubRequest(ctx, http.MethodPost, path, bytes.NewReader(body))
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "create github status request")
	}
	req.Header.Set("Content-Type", "application/json")
	client := s.githubClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "post github status")
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	slog.WarnContext(ctx, "[synapse] [approval] github commit status failed", "repo", qualifiedRepo, "sha", sha, "status", resp.StatusCode)
	if githubapi.IsRetryable(resp) {
		return oops.In(errDomain).Errorf("github commit status returned status %d", resp.StatusCode)
	}
	return nil
}
