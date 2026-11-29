package router

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/azylman/aerial/pkg/githubapi"
	"github.com/azylman/aerial/pkg/prwire"
)

const (
	maintainerApprovalContext = "Maintainer Approval"
	approvalReviewsPerPage    = 100
	approvalMaxReviewPages    = 20
)

func (s *RouterServer) syncMaintainerApprovalStatus(ctx context.Context, repo, action string, pr GitHubPullRequest) {
	cfg := s.currentConfig()
	qualifiedRepo := githubapi.QualifyRepo(cfg.GitHubOwner, repo)
	if !cfg.DefaultOwner || strings.TrimSpace(cfg.GitHubOwner) == "" || qualifiedRepo == "" ||
		pr.Number <= 0 || strings.TrimSpace(pr.Head.SHA) == "" || prwire.IsZeroSHA(pr.Head.SHA) ||
		pr.Merged || (pr.State != "" && !strings.EqualFold(pr.State, prOpen)) {
		return
	}

	if isSameRepoHead(qualifiedRepo, pr.Head) && s.isTrustedSelfRegistrationAuthor(pr.User.Login) {
		if err := s.postGitHubCommitStatus(ctx, qualifiedRepo, pr.Head.SHA, "success", maintainerApprovalContext, "Trusted contributor on same-repo branch"); err != nil {
			slog.WarnContext(ctx, "[synapse] [approval] failed to post commit status", "repo", qualifiedRepo, "pr", pr.Number, "action", action, "error", err)
		}
		return
	}

	reviews, err := s.fetchPRReviews(ctx, qualifiedRepo, pr.Number)
	if err != nil {
		slog.WarnContext(ctx, "[synapse] [approval] failed to fetch pull request reviews", "repo", qualifiedRepo, "pr", pr.Number, "action", action, "error", err)
		return
	}

	state := "pending"
	description := "Waiting for maintainer approval on current commit"
	if isApprovedByOwnerOnHead(reviews, cfg.GitHubOwner, pr.Head.SHA) {
		state = "success"
		description = "Approved by maintainer on current commit"
	}
	if err := s.postGitHubCommitStatus(ctx, qualifiedRepo, pr.Head.SHA, state, maintainerApprovalContext, description); err != nil {
		slog.WarnContext(ctx, "[synapse] [approval] failed to post commit status", "repo", qualifiedRepo, "pr", pr.Number, "action", action, "error", err)
	}
}

func (s *RouterServer) fetchPRReviews(ctx context.Context, qualifiedRepo string, prNumber int) ([]GitHubPRReview, error) {
	var all []GitHubPRReview
	for page := 1; page <= approvalMaxReviewPages; page++ {
		var batch []GitHubPRReview
		path := fmt.Sprintf("/repos/%s/pulls/%d/reviews?per_page=%d&page=%d", qualifiedRepo, prNumber, approvalReviewsPerPage, page)
		if err := s.getGitHubJSON(ctx, path, 2<<20, &batch); err != nil {
			return nil, err
		}
		all = append(all, batch...)
		if len(batch) < approvalReviewsPerPage {
			break
		}
	}
	return all, nil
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

func (s *RouterServer) postGitHubCommitStatus(ctx context.Context, repo, sha, state, contextName, description string) error {
	qualifiedRepo := githubapi.QualifyRepo(s.currentConfig().GitHubOwner, repo)
	sha = strings.TrimSpace(sha)
	if qualifiedRepo == "" || sha == "" {
		return fmt.Errorf("missing repo or sha for commit status")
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
		return fmt.Errorf("marshal commit status: %w", err)
	}
	path := fmt.Sprintf("/repos/%s/statuses/%s", qualifiedRepo, sha)
	req, err := s.newGitHubRequest(ctx, http.MethodPost, path, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("create github status request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	client := s.githubClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("post github status: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return nil
	}
	if resp.StatusCode == http.StatusForbidden {
		slog.WarnContext(ctx, "[synapse] [approval] github commit status forbidden (check statuses:write permission)", "repo", qualifiedRepo, "sha", sha, "status", resp.StatusCode)
	}
	return fmt.Errorf("github commit status returned status %d", resp.StatusCode)
}
