package githubproxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/guard"
)

var githubSlugPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

type forkRequest struct {
	Owner string `json:"owner"`
	Repo  string `json:"repo"`
}

type forkPRRequest struct {
	Owner      string `json:"owner"`
	Repo       string `json:"repo"`
	HeadBranch string `json:"head_branch"`
	Base       string `json:"base"`
	Title      string `json:"title"`
	Body       string `json:"body"`
}

type forkRepoMeta struct {
	HTMLURL  string `json:"html_url"`
	FullName string `json:"full_name"`
	Fork     bool   `json:"fork"`
	Parent   struct {
		FullName string `json:"full_name"`
	} `json:"parent"`
	Source struct {
		FullName string `json:"full_name"`
	} `json:"source"`
}

func isForkOfUpstream(meta forkRepoMeta, owner, repo string) bool {
	if !meta.Fork {
		return false
	}
	want := owner + "/" + repo
	return strings.EqualFold(meta.Parent.FullName, want) || strings.EqualFold(meta.Source.FullName, want)
}

type forkResponse struct {
	Status    string `json:"status"`
	ForkOwner string `json:"fork_owner"`
	Repo      string `json:"repo"`
	HTMLURL   string `json:"html_url"`
	FullName  string `json:"full_name"`
}

type forkContext struct {
	pat       string
	apiBase   string
	forkOwner string
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	httpkit.WriteJSON(w, status, map[string]string{"error": msg})
}

func writePATMissing(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusServiceUnavailable)
	httpkit.WriteResponse(w, r, "githubproxy", []byte(patMissingBody))
}

func validateGitHubSlug(field, raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" || v == "." || v == ".." || !githubSlugPattern.MatchString(v) {
		return "", oops.In(errDomain).With("field", field).Errorf("invalid %s", field)
	}
	return v, nil
}

func validateBranchName(field, raw string, rejectColon bool) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", oops.In(errDomain).With("field", field).Errorf("%s is required", field)
	}
	if strings.Contains(v, "..") {
		return "", oops.In(errDomain).With("field", field).Errorf("invalid %s", field)
	}
	if rejectColon && strings.ContainsRune(v, ':') {
		return "", oops.In(errDomain).With("field", field).Errorf("%s must not contain ':'", field)
	}
	for _, r := range v {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", oops.In(errDomain).With("field", field).Errorf("invalid %s", field)
		}
	}
	return v, nil
}

func decodeStrictJSON(data []byte, dst any) error {
	if _, err := parseStrictJSONObject(data); err != nil {
		return oops.In(errDomain).Wrapf(err, "invalid JSON payload")
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return oops.In(errDomain).Wrapf(err, "invalid JSON payload")
	}
	return nil
}

func upstreamJSONError(err error, action string) (int, string) {
	if statusErr, ok := errors.AsType[*httpStatusError](err); ok {
		return statusErr.code, "GitHub API returned " + strconv.Itoa(statusErr.code) + " while attempting to " + action
	}
	return http.StatusBadGateway, "upstream GitHub API error while attempting to " + action + ": " + oneLine(err.Error())
}

// resolvePublicForkContext enforces PAT-only auth, performs a live uncached
// private==false check against the upstream repo, and resolves the PAT owner
// login dynamically from GET /user.
func resolvePublicForkContext(ctx context.Context, cfg *config.Config, owner, repo string) (forkContext, int, string) {
	pat, ok := resolvePAT(cfg)
	if !ok {
		return forkContext{}, http.StatusServiceUnavailable, ""
	}
	apiBase := upstreamBase(apiBaseEnv, defaultAPIBase)

	var meta struct {
		Private *bool `json:"private"`
	}
	if err := getJSON(ctx, apiBase+"/repos/"+owner+"/"+repo, pat, &meta); err != nil {
		status, msg := upstreamJSONError(err, "fetch upstream repository")
		return forkContext{}, status, msg
	}
	if meta.Private == nil || *meta.Private {
		return forkContext{}, http.StatusForbidden, "fork-pr endpoints only permit public upstream repositories"
	}

	var user struct {
		Login string `json:"login"`
	}
	if err := getJSON(ctx, apiBase+"/user", pat, &user); err != nil {
		status, msg := upstreamJSONError(err, "resolve authenticated GitHub user")
		return forkContext{}, status, msg
	}
	login, err := validateGitHubSlug("user.login", user.Login)
	if err != nil {
		return forkContext{}, http.StatusBadGateway, "authenticated GitHub user login is empty or invalid"
	}
	return forkContext{pat: pat, apiBase: apiBase, forkOwner: login}, 0, ""
}

func scanForkPRFields(req forkPRRequest) (string, bool) {
	policy := guard.PushScanPolicy{PublicRepo: true}
	fields := []struct {
		label string
		val   string
	}{
		{label: "owner", val: req.Owner},
		{label: "repo", val: req.Repo},
		{label: "head_branch", val: req.HeadBranch},
		{label: "base", val: req.Base},
		{label: "title", val: req.Title},
		{label: "body", val: req.Body},
	}
	for _, f := range fields {
		if violations := guard.ScanPayload([]byte(f.val), f.label, policy); len(violations) > 0 {
			return apiRejectionSummary(violations), false
		}
	}
	return "", true
}

func postGitHubJSON(ctx context.Context, targetURL, pat string, payload any) (*http.Response, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "marshal GitHub request payload")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, bytes.NewReader(body))
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "create GitHub request")
	}
	req.Header.Set("Authorization", "token "+pat)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "send GitHub request")
	}
	return resp, nil
}

func handleExistingFork(w http.ResponseWriter, forkCtx forkContext, owner, repo string, existing forkRepoMeta) {
	if !isForkOfUpstream(existing, owner, repo) {
		writeJSONError(w, http.StatusConflict, "repository already exists at "+forkCtx.forkOwner+"/"+repo+" and is not a fork of "+owner+"/"+repo)
		return
	}
	httpkit.WriteJSON(w, http.StatusOK, forkResponse{
		Status:    "exists",
		ForkOwner: forkCtx.forkOwner,
		Repo:      repo,
		HTMLURL:   existing.HTMLURL,
		FullName:  existing.FullName,
	})
}

func createFork(w http.ResponseWriter, r *http.Request, forkCtx forkContext, owner, repo string) {
	resp, err := postGitHubJSON(r.Context(), forkCtx.apiBase+"/repos/"+owner+"/"+repo+"/forks", forkCtx.pat, struct {
		DefaultBranchOnly bool `json:"default_branch_only"`
	}{DefaultBranchOnly: false})
	if err != nil {
		writeJSONError(w, http.StatusBadGateway, "upstream GitHub API error: "+oneLine(err.Error()))
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusAccepted {
		StreamResponse(w, resp)
		return
	}
	var created forkRepoMeta
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxScanBodyBytes)).Decode(&created); err != nil {
		writeJSONError(w, http.StatusBadGateway, "failed to decode fork response: "+oneLine(err.Error()))
		return
	}
	httpkit.WriteJSON(w, resp.StatusCode, forkResponse{
		Status:    "created",
		ForkOwner: forkCtx.forkOwner,
		Repo:      repo,
		HTMLURL:   created.HTMLURL,
		FullName:  created.FullName,
	})
}

// ForkHandler ensures a fork of a public upstream repository exists under the
// authenticated PAT user's account. It always uses resolvePAT(cfg) and never
// falls back from or uses a GitHub App installation token.
func ForkHandler(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		_, decoded, err := readScanBody(r)
		if err != nil {
			status := http.StatusBadRequest
			if strings.Contains(err.Error(), "exceeds") {
				status = http.StatusRequestEntityTooLarge
			}
			writeJSONError(w, status, err.Error())
			return
		}
		var req forkRequest
		if decErr := decodeStrictJSON(decoded, &req); decErr != nil {
			writeJSONError(w, http.StatusBadRequest, decErr.Error())
			return
		}
		owner, err := validateGitHubSlug("owner", req.Owner)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		repo, err := validateGitHubSlug("repo", req.Repo)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}

		forkCtx, status, errMsg := resolvePublicForkContext(r.Context(), cfg, owner, repo)
		if status == http.StatusServiceUnavailable {
			writePATMissing(w, r)
			return
		}
		if status != 0 {
			writeJSONError(w, status, errMsg)
			return
		}

		var existing forkRepoMeta
		err = getJSON(r.Context(), forkCtx.apiBase+"/repos/"+forkCtx.forkOwner+"/"+repo, forkCtx.pat, &existing)
		if err == nil {
			handleExistingFork(w, forkCtx, owner, repo, existing)
			return
		}
		if statusErr, ok := errors.AsType[*httpStatusError](err); !ok || statusErr.code != http.StatusNotFound {
			checkStatus, checkMsg := upstreamJSONError(err, "check existing fork")
			writeJSONError(w, checkStatus, checkMsg)
			return
		}

		createFork(w, r, forkCtx, owner, repo)
	}
}

// ForkPRHandler opens a cross-repository pull request on a public upstream
// repository with head strictly locked to <resolved_PAT_login>:<head_branch>.
// It fail-closed secret-scans the payload before contacting GitHub.
func ForkPRHandler(cfg *config.Config) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		_, decoded, err := readScanBody(r)
		if err != nil {
			status := http.StatusBadRequest
			if strings.Contains(err.Error(), "exceeds") {
				status = http.StatusRequestEntityTooLarge
			}
			writeJSONError(w, status, err.Error())
			return
		}
		if violations := guard.ScanPayload(decoded, "", guard.PushScanPolicy{PublicRepo: true}); len(violations) > 0 {
			writeJSONError(w, http.StatusForbidden, apiRejectionSummary(violations))
			return
		}

		var req forkPRRequest
		if decErr := decodeStrictJSON(decoded, &req); decErr != nil {
			writeJSONError(w, http.StatusBadRequest, decErr.Error())
			return
		}
		if reason, ok := scanForkPRFields(req); !ok {
			writeJSONError(w, http.StatusForbidden, reason)
			return
		}

		owner, err := validateGitHubSlug("owner", req.Owner)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		repo, err := validateGitHubSlug("repo", req.Repo)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		headBranch, err := validateBranchName("head_branch", req.HeadBranch, true)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		base, err := validateBranchName("base", req.Base, false)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, err.Error())
			return
		}
		title := strings.TrimSpace(req.Title)
		if title == "" {
			writeJSONError(w, http.StatusBadRequest, "title is required")
			return
		}

		forkCtx, status, errMsg := resolvePublicForkContext(r.Context(), cfg, owner, repo)
		if status == http.StatusServiceUnavailable {
			writePATMissing(w, r)
			return
		}
		if status != 0 {
			writeJSONError(w, status, errMsg)
			return
		}

		resp, err := postGitHubJSON(r.Context(), forkCtx.apiBase+"/repos/"+owner+"/"+repo+"/pulls", forkCtx.pat, struct {
			Title string `json:"title"`
			Head  string `json:"head"`
			Base  string `json:"base"`
			Body  string `json:"body"`
		}{
			Title: title,
			Head:  forkCtx.forkOwner + ":" + headBranch,
			Base:  base,
			Body:  req.Body,
		})
		if err != nil {
			writeJSONError(w, http.StatusBadGateway, "upstream GitHub API error: "+oneLine(err.Error()))
			return
		}
		defer resp.Body.Close()

		StreamResponse(w, resp)
	}
}
