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
	commitStatusSuccess     = "success"
	commitStatusPending     = "pending"
	approvalReviewsPerPage  = 100
	approvalMaxReviewPages  = 20
	approvalReviewsMaxBytes = 10 << 20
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

	state, description, err := s.resolveApprovalStatus(ctx, qualifiedRepo, cfg.GitHubOwner, action, pr)
	if err != nil {
		return err
	}
	if state == "" {
		return nil
	}

	posted, err := s.postGitHubApprovalCheck(ctx, qualifiedRepo, pr.Head.SHA, state, prwire.MaintainerApprovalCheckName, description)
	if err != nil {
		return err
	}
	if posted && state == commitStatusSuccess {
		s.notifyApprovalPassed(ctx, qualifiedRepo, pr)
	}
	return nil
}

func (s *RouterServer) resolveApprovalStatus(ctx context.Context, qualifiedRepo, owner, action string, pr GitHubPullRequest) (string, string, error) {
	if isSameRepoHead(qualifiedRepo, pr.Head) && s.isTrustedSelfRegistrationAuthor(ctx, pr.User.Login) {
		return commitStatusSuccess, "Trusted contributor on same-repo branch", nil
	}
	reviews, err := s.fetchPRReviews(ctx, qualifiedRepo, pr.Number)
	if err != nil {
		if errors.Is(err, errTruncatedReviews) {
			slog.WarnContext(ctx, "[synapse] [approval] pull request reviews truncated at pagination cap; posting pending", "repo", qualifiedRepo, "pr", pr.Number, "action", action)
			return commitStatusPending, "Too many reviews to verify maintainer approval", nil
		}
		slog.WarnContext(ctx, "[synapse] [approval] failed to fetch pull request reviews", "repo", qualifiedRepo, "pr", pr.Number, "action", action, "error", err)
		if isRetryableFetchError(err) {
			return "", "", err
		}
		return "", "", nil
	}
	if isApprovedByOwnerOnHead(reviews, owner, pr.Head.SHA) {
		return commitStatusSuccess, "Approved by maintainer on current commit", nil
	}
	return commitStatusPending, "Waiting for maintainer approval on current commit", nil
}

func (s *RouterServer) notifyApprovalPassed(ctx context.Context, qualifiedRepo string, pr GitHubPullRequest) {
	if _, err := s.restateClient(); err != nil {
		return
	}
	if err := s.sendOwnedPR(ctx, prwire.PRHandlerApprovalPassed, prwire.PREvent{
		Repo:     qualifiedRepo,
		PRNumber: pr.Number,
		HeadSHA:  pr.Head.SHA,
		Branch:   pr.Head.Ref,
	}); err != nil {
		slog.WarnContext(ctx, "[synapse] [approval] failed to notify PRObject of approval", "repo", qualifiedRepo, "pr", pr.Number, "head_sha", pr.Head.SHA, "error", err)
	}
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

func (s *RouterServer) postGitHubApprovalCheck(ctx context.Context, repo, sha, state, name, description string) (bool, error) {
	qualifiedRepo := githubapi.QualifyRepo(s.currentConfig().GitHubOwner, repo)
	sha = strings.TrimSpace(sha)
	if qualifiedRepo == "" || sha == "" {
		return false, oops.In(errDomain).Errorf("missing repo or sha for approval check run")
	}
	type checkRunOutput struct {
		Title   string `json:"title"`
		Summary string `json:"summary"`
	}
	payload := struct {
		Name       string         `json:"name"`
		HeadSHA    string         `json:"head_sha"`
		Status     string         `json:"status"`
		Conclusion string         `json:"conclusion,omitempty"`
		Output     checkRunOutput `json:"output"`
	}{
		Name:    name,
		HeadSHA: sha,
		Status:  "in_progress",
		Output: checkRunOutput{
			Title:   description,
			Summary: description,
		},
	}
	if state == commitStatusSuccess {
		payload.Status = "completed"
		payload.Conclusion = "success"
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return false, oops.In(errDomain).Wrapf(err, "marshal approval check run")
	}
	path := fmt.Sprintf("/repos/%s/check-runs", qualifiedRepo)
	req, err := s.newGitHubRequest(ctx, http.MethodPost, path, bytes.NewReader(body))
	if err != nil {
		return false, oops.In(errDomain).Wrapf(err, "create github check run request")
	}
	req.Header.Set("Content-Type", "application/json")
	client := s.githubClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, oops.In(errDomain).Wrapf(err, "post github check run")
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		_ = resp.Body.Close()
		if state == commitStatusSuccess {
			if err := s.resolveLegacyPendingCommitStatus(ctx, qualifiedRepo, sha, name, description); err != nil {
				return false, err
			}
		}
		return true, nil
	}
	if resp.StatusCode == http.StatusForbidden && !githubapi.IsRetryable(resp) {
		detail := githubapi.ExtractErrorMessage(resp.Body, 200)
		_ = resp.Body.Close()
		slog.WarnContext(ctx, "[synapse] [approval] github check run forbidden; falling back to commit status", "repo", qualifiedRepo, "sha", sha, "detail", detail)
		return s.postGitHubCommitStatus(ctx, qualifiedRepo, sha, state, name, description)
	}
	_ = resp.Body.Close()
	slog.WarnContext(ctx, "[synapse] [approval] github check run failed", "repo", qualifiedRepo, "sha", sha, "status", resp.StatusCode)
	if githubapi.IsRetryable(resp) {
		return false, oops.In(errDomain).Errorf("github check run returned status %d", resp.StatusCode)
	}
	return false, nil
}

func (s *RouterServer) resolveLegacyPendingCommitStatus(ctx context.Context, qualifiedRepo, sha, contextName, description string) error {
	path := fmt.Sprintf("/repos/%s/commits/%s/status", qualifiedRepo, sha)
	var combined struct {
		Statuses []struct {
			Context string `json:"context"`
			State   string `json:"state"`
		} `json:"statuses"`
	}
	if err := s.getGitHubJSON(ctx, path, approvalReviewsMaxBytes, &combined); err != nil {
		if isRetryableFetchError(err) {
			return err
		}
		slog.WarnContext(ctx, "[synapse] [approval] failed to inspect commit statuses for legacy approval cleanup", "repo", qualifiedRepo, "sha", sha, "error", err)
		return nil
	}
	for _, st := range combined.Statuses {
		if strings.EqualFold(strings.TrimSpace(st.Context), contextName) && !strings.EqualFold(strings.TrimSpace(st.State), commitStatusSuccess) {
			_, err := s.postGitHubCommitStatus(ctx, qualifiedRepo, sha, commitStatusSuccess, contextName, description)
			return err
		}
	}
	return nil
}

func (s *RouterServer) postGitHubCommitStatus(ctx context.Context, repo, sha, state, contextName, description string) (bool, error) {
	qualifiedRepo := githubapi.QualifyRepo(s.currentConfig().GitHubOwner, repo)
	sha = strings.TrimSpace(sha)
	if qualifiedRepo == "" || sha == "" {
		return false, oops.In(errDomain).Errorf("missing repo or sha for commit status")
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
		return false, oops.In(errDomain).Wrapf(err, "marshal commit status")
	}
	path := fmt.Sprintf("/repos/%s/statuses/%s", qualifiedRepo, sha)
	req, err := s.newGitHubRequest(ctx, http.MethodPost, path, bytes.NewReader(body))
	if err != nil {
		return false, oops.In(errDomain).Wrapf(err, "create github status request")
	}
	req.Header.Set("Content-Type", "application/json")
	client := s.githubClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return false, oops.In(errDomain).Wrapf(err, "post github status")
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		return true, nil
	}
	slog.WarnContext(ctx, "[synapse] [approval] github commit status failed", "repo", qualifiedRepo, "sha", sha, "status", resp.StatusCode)
	if githubapi.IsRetryable(resp) {
		return false, oops.In(errDomain).Errorf("github commit status returned status %d", resp.StatusCode)
	}
	return false, nil
}
