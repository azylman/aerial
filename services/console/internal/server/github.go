package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/githubapi"
	"github.com/azylman/aerial/pkg/prwire"
)

type cachedBuildMetadata struct {
	images  []string
	isFinal bool
}

type GitHubPoller struct {
	repo         string
	repos        []string
	token        string
	client       *http.Client
	configPath   string
	runsETagMap  map[string]string
	jobsETagMap  map[int64]string
	apiBaseURL   string
	pollInterval time.Duration

	mu               sync.RWMutex
	cachedRunsByRepo map[string][]GitHubRun
	cachedRuns       []GitHubRun
	cachedJobs       map[int64][]GitHubJob
	// mergedBranchBySHA caches commit -> merged PR head branch lookups.
	// Commits are immutable, so negative ("") results are cached too.
	mergedBranchBySHA    map[string]string
	buildMetaByRunID     map[int64]cachedBuildMetadata
	checkRunsETagByRunID map[int64]string
	lastPollTime         time.Time
	lastError            error
	stopCh               chan struct{}
}

var globalGHPoller *GitHubPoller

func NewMultiGitHubPoller(repos []string, token string) *GitHubPoller {
	var cleaned []string
	seen := make(map[string]bool)
	for _, r := range repos {
		trimmed := strings.TrimSpace(r)
		if trimmed != "" && !seen[trimmed] {
			seen[trimmed] = true
			cleaned = append(cleaned, trimmed)
		}
	}
	primary := ""
	if len(cleaned) > 0 {
		primary = cleaned[0]
	}

	return &GitHubPoller{
		repo:                 primary,
		repos:                cleaned,
		token:                token,
		runsETagMap:          make(map[string]string),
		jobsETagMap:          make(map[int64]string),
		cachedRunsByRepo:     make(map[string][]GitHubRun),
		cachedJobs:           make(map[int64][]GitHubJob),
		mergedBranchBySHA:    make(map[string]string),
		buildMetaByRunID:     make(map[int64]cachedBuildMetadata),
		checkRunsETagByRunID: make(map[int64]string),
		client: &http.Client{
			Timeout: 4 * time.Second,
			Transport: &http.Transport{
				MaxIdleConns:        10,
				IdleConnTimeout:     60 * time.Second,
				TLSHandshakeTimeout: 3 * time.Second,
			},
		},
		stopCh: make(chan struct{}),
	}
}

func (p *GitHubPoller) getActiveRepos() []string {
	if p == nil {
		return nil
	}
	var baseRepos []string
	if p.configPath != "" {
		baseRepos = loadConsoleRepos(p.configPath)
	}
	p.mu.RLock()
	defer p.mu.RUnlock()
	if len(baseRepos) == 0 {
		if len(p.repos) > 0 {
			baseRepos = p.repos
		} else if p.repo != "" {
			baseRepos = []string{p.repo}
		}
	}

	seen := make(map[string]bool)
	var result []string
	for _, r := range baseRepos {
		trimmed := strings.TrimSpace(r)
		lower := strings.ToLower(trimmed)
		if trimmed != "" && !seen[lower] {
			seen[lower] = true
			result = append(result, trimmed)
		}
	}
	return result
}

func (p *GitHubPoller) Start(ctx context.Context) {
	if p == nil {
		return
	}
	repos := p.getActiveRepos()
	if len(repos) == 0 {
		return
	}
	go func() {
		// Initial immediate poll
		p.pollOnce(ctx)

		interval := p.pollInterval
		if interval <= 0 {
			interval = 30 * time.Second
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-p.stopCh:
				return
			case <-ticker.C:
				hasActive := p.pollOnce(ctx)
				if p.pollInterval <= 0 {
					if hasActive {
						ticker.Reset(15 * time.Second)
					} else {
						ticker.Reset(45 * time.Second)
					}
				}
			}
		}
	}()
}

func (p *GitHubPoller) commitPolledRunsAndPruneJobs(repos []string, allActiveRunIDs map[int64]bool) bool {
	p.mu.Lock()
	var allRuns []GitHubRun
	activeRepoMap := make(map[string]bool)
	for _, repo := range repos {
		activeRepoMap[repo] = true
		allRuns = append(allRuns, p.cachedRunsByRepo[repo]...)
	}
	// Prune any removed repositories from cache
	for r := range p.cachedRunsByRepo {
		if !activeRepoMap[r] {
			delete(p.cachedRunsByRepo, r)
			delete(p.runsETagMap, r)
		}
	}

	// Sort runs: active runs first (newest CreatedAt first), then completed runs (newest CreatedAt first)
	sort.SliceStable(allRuns, func(i, j int) bool {
		iActive := allRuns[i].Status == statusQueued || allRuns[i].Status == statusInProgress
		jActive := allRuns[j].Status == statusQueued || allRuns[j].Status == statusInProgress
		if iActive != jActive {
			return iActive
		}
		return allRuns[i].CreatedAt.After(allRuns[j].CreatedAt)
	})

	hasActive := false
	for _, r := range allRuns {
		if r.Status == statusInProgress || r.Status == statusQueued {
			hasActive = true
		}
	}

	p.cachedRuns = allRuns
	p.lastPollTime = time.Now().UTC()
	p.lastError = nil

	p.pruneInactiveCachesLocked(allActiveRunIDs, allRuns)
	p.mu.Unlock()

	return hasActive
}

func (p *GitHubPoller) pruneInactiveCachesLocked(allActiveRunIDs map[int64]bool, allRuns []GitHubRun) {
	for id := range p.cachedJobs {
		if !allActiveRunIDs[id] {
			delete(p.cachedJobs, id)
		}
	}
	for id := range p.jobsETagMap {
		if !allActiveRunIDs[id] {
			delete(p.jobsETagMap, id)
		}
	}
	for id := range p.buildMetaByRunID {
		if !allActiveRunIDs[id] {
			delete(p.buildMetaByRunID, id)
		}
	}
	for id := range p.checkRunsETagByRunID {
		if !allActiveRunIDs[id] {
			delete(p.checkRunsETagByRunID, id)
		}
	}
	liveSHAs := make(map[string]bool, len(allRuns))
	for _, r := range allRuns {
		liveSHAs[normalizeSHA(r.HeadSHA)] = true
	}
	for sha := range p.mergedBranchBySHA {
		if !liveSHAs[sha] {
			delete(p.mergedBranchBySHA, sha)
		}
	}
}

func (p *GitHubPoller) pollOnce(ctx context.Context) bool {
	if p == nil {
		return false
	}

	repos := p.getActiveRepos()
	if len(repos) == 0 {
		return false
	}

	allActiveRunIDs := make(map[int64]bool)
	hasActive := false

	for _, repo := range repos {
		if p.pollRepo(ctx, repo, allActiveRunIDs) {
			hasActive = true
		}
	}

	if p.commitPolledRunsAndPruneJobs(repos, allActiveRunIDs) {
		hasActive = true
	}

	return hasActive
}

func sanitizeWorkflowRunCommits(runs []GitHubRun, repo string) {
	// Sanitize commit messages and tag repository
	for i := range runs {
		runs[i].Repository = repo
		if runs[i].HeadCommit != nil {
			rawMsg := runs[i].HeadCommit.Message
			firstLine, _, _ := strings.Cut(rawMsg, "\n")
			// Truncate to 72 runes
			runes := []rune(firstLine)
			if len(runes) > 72 {
				firstLine = string(runes[:72]) + "…"
			}
			// Strip any token-like substrings
			for _, sens := range sensitiveKeys {
				firstLine = strings.ReplaceAll(firstLine, sens, "[REDACTED]")
			}
			runs[i].HeadCommit.Message = firstLine
		}
	}
}

func isRecentOrActiveRun(r GitHubRun) bool {
	return r.Status == statusInProgress || r.Status == statusQueued || time.Since(r.UpdatedAt) < 10*time.Minute
}

func isMainPushRun(r GitHubRun) bool {
	return r.Event == "push" && (r.HeadBranch == "main" || r.HeadBranch == "master")
}

// fetchMergedFromBranch looks up which pull request a main commit merged.
func (p *GitHubPoller) fetchMergedFromBranch(ctx context.Context, repo, sha string) (string, error) {
	req, err := githubapi.NewRequest(ctx, p.apiBaseURL, p.token, http.MethodGet, fmt.Sprintf("/repos/%s/commits/%s/pulls", repo, sha), http.NoBody)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "build commit pulls request")
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "query commit pulls")
	}
	defer resp.Body.Close()
	defer drainAndClose(resp.Body, "commit pulls response body")
	if resp.StatusCode != http.StatusOK {
		return "", oops.In(errDomain).Errorf("query commit pulls: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "read commit pulls")
	}
	return parseMergedPullHeadRef(body)
}

// resolveMergedFromBranches fills MergedFromBranch on push-to-main runs from the
// per-SHA cache, looking up uncached active/recent runs. Lookup errors are
// logged and leave the run SHA-keyed; they are retried on the next poll.
func (p *GitHubPoller) resolveMergedFromBranches(ctx context.Context, repo string, runs []GitHubRun) {
	for i := range runs {
		if !isMainPushRun(runs[i]) || runs[i].HeadSHA == "" {
			continue
		}
		sha := normalizeSHA(runs[i].HeadSHA)
		p.mu.RLock()
		branch, cached := p.mergedBranchBySHA[sha]
		p.mu.RUnlock()
		if !cached {
			if !isRecentOrActiveRun(runs[i]) {
				continue
			}
			var err error
			branch, err = p.fetchMergedFromBranch(ctx, repo, sha)
			if err != nil {
				log.Printf("[Console:GitHub] Warning: merged PR lookup for %s@%s failed: %v", repo, shortenSHA(sha), err)
				continue
			}
			p.mu.Lock()
			if p.mergedBranchBySHA == nil {
				p.mergedBranchBySHA = make(map[string]string)
			}
			p.mergedBranchBySHA[sha] = branch
			p.mu.Unlock()
		}
		runs[i].MergedFromBranch = branch
	}
}

// retryMergedFromBranchLookups re-resolves cached runs on a 304 poll so a
// lookup that failed earlier is retried without waiting for a new ETag.
func (p *GitHubPoller) retryMergedFromBranchLookups(ctx context.Context, repo string) {
	p.mu.RLock()
	cached := p.cachedRunsByRepo[repo]
	runs := make([]GitHubRun, len(cached))
	copy(runs, cached)
	p.mu.RUnlock()
	needsLookup := false
	for _, r := range runs {
		if isMainPushRun(r) && r.MergedFromBranch == "" {
			needsLookup = true
			break
		}
	}
	if !needsLookup {
		return
	}
	p.resolveMergedFromBranches(ctx, repo, runs)
	p.mu.Lock()
	p.cachedRunsByRepo[repo] = runs
	p.mu.Unlock()
}

const (
	githubActionsAppID     int64 = 15368
	buildMetadataCheckName       = "build-metadata"
)

type githubCheckRun struct {
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	ExternalID string `json:"external_id"`
	App        struct {
		ID int64 `json:"id"`
	} `json:"app"`
	Output struct {
		Text string `json:"text"`
	} `json:"output"`
}

type githubCheckRunsResponse struct {
	CheckRuns []githubCheckRun `json:"check_runs"`
}

func isMainBuildMetadataRun(repo string, r GitHubRun) bool {
	return strings.HasSuffix(repo, "/aerial") &&
		(r.Event == "push" || r.Event == "workflow_dispatch") &&
		(r.HeadBranch == "main" || r.HeadBranch == "master") &&
		r.HeadSHA != ""
}

func extractImagesFromBuildMetadata(m prwire.BuildMetadata) []string {
	var out []string
	if m.Kind == prwire.BuildMetadataFinal && len(m.Results) > 0 {
		for _, res := range m.Results {
			if !res.Pushed || res.State != "success" {
				continue
			}
			img := strings.TrimSpace(res.ImageName)
			if img != "" && !slices.Contains(out, img) {
				out = append(out, img)
			}
		}
	} else {
		for _, sel := range m.Selected {
			img := strings.TrimSpace(sel.ImageName)
			if img != "" && !slices.Contains(out, img) {
				out = append(out, img)
			}
		}
	}
	sort.Strings(out)
	return out
}

func parseBuildMetadataCheckRuns(repo string, run GitHubRun, checkRuns []githubCheckRun) (cachedBuildMetadata, bool) {
	prefix := fmt.Sprintf("build-metadata:v1:%s:%d:%d:", repo, run.ID, max(run.RunAttempt, 1))
	var (
		best    prwire.BuildMetadata
		hasBest bool
	)
	for _, c := range checkRuns {
		if c.Name != buildMetadataCheckName ||
			c.App.ID != githubActionsAppID ||
			c.Status != "completed" ||
			c.Conclusion != "neutral" ||
			!strings.HasPrefix(c.ExternalID, prefix) {
			continue
		}
		var m prwire.BuildMetadata
		if err := json.Unmarshal([]byte(c.Output.Text), &m); err != nil {
			continue
		}
		if m.Version != 1 || m.RunID != run.ID || m.Repository != repo {
			continue
		}
		if m.Kind != prwire.BuildMetadataFinal && m.Kind != prwire.BuildMetadataManifest {
			continue
		}
		if !hasBest || (best.Kind != prwire.BuildMetadataFinal && m.Kind == prwire.BuildMetadataFinal) {
			best = m
			hasBest = true
		}
	}
	if !hasBest {
		return cachedBuildMetadata{}, false
	}
	return cachedBuildMetadata{
		images:  extractImagesFromBuildMetadata(best),
		isFinal: best.Kind == prwire.BuildMetadataFinal,
	}, true
}

func (p *GitHubPoller) fetchBuildMetadataCheckRuns(ctx context.Context, repo string, run GitHubRun) (cachedBuildMetadata, bool, error) {
	sha := normalizeSHA(run.HeadSHA)
	path := fmt.Sprintf("/repos/%s/commits/%s/check-runs?check_name=%s&filter=all&per_page=100", repo, sha, buildMetadataCheckName)
	req, err := githubapi.NewRequest(ctx, p.apiBaseURL, p.token, http.MethodGet, path, http.NoBody)
	if err != nil {
		return cachedBuildMetadata{}, false, oops.In(errDomain).Wrapf(err, "build check-runs request")
	}

	p.mu.RLock()
	etag := p.checkRunsETagByRunID[run.ID]
	p.mu.RUnlock()
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}

	resp, err := p.client.Do(req)
	if err != nil {
		return cachedBuildMetadata{}, false, oops.In(errDomain).Wrapf(err, "query check-runs")
	}
	defer resp.Body.Close()
	defer drainAndClose(resp.Body, "check-runs response body")

	if resp.StatusCode == http.StatusNotModified {
		return cachedBuildMetadata{}, false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return cachedBuildMetadata{}, false, oops.In(errDomain).Errorf("query check-runs: HTTP %d", resp.StatusCode)
	}

	newETag := resp.Header.Get("ETag")
	var payload githubCheckRunsResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&payload); err != nil {
		return cachedBuildMetadata{}, false, oops.In(errDomain).Wrapf(err, "decode check-runs")
	}
	if newETag != "" {
		p.mu.Lock()
		if p.checkRunsETagByRunID == nil {
			p.checkRunsETagByRunID = make(map[int64]string)
		}
		p.checkRunsETagByRunID[run.ID] = newETag
		p.mu.Unlock()
	}

	meta, found := parseBuildMetadataCheckRuns(repo, run, payload.CheckRuns)
	return meta, found, nil
}

func (p *GitHubPoller) resolveBuildMetadata(ctx context.Context, repo string, runs []GitHubRun) {
	for i := range runs {
		if !isMainBuildMetadataRun(repo, runs[i]) {
			continue
		}
		p.mu.RLock()
		cached, ok := p.buildMetaByRunID[runs[i].ID]
		p.mu.RUnlock()
		if ok {
			runs[i].BuiltImages = slices.Clone(cached.images)
			runs[i].HasBuildMetadata = true
			if cached.isFinal {
				continue
			}
		}
		if !isRecentOrActiveRun(runs[i]) {
			continue
		}
		meta, found, err := p.fetchBuildMetadataCheckRuns(ctx, repo, runs[i])
		if err != nil {
			log.Printf("[Console:GitHub] Warning: build-metadata check-runs lookup for %s@%s failed: %v", repo, shortenSHA(normalizeSHA(runs[i].HeadSHA)), err)
			continue
		}
		if !found {
			continue
		}
		p.mu.Lock()
		if p.buildMetaByRunID == nil {
			p.buildMetaByRunID = make(map[int64]cachedBuildMetadata)
		}
		p.buildMetaByRunID[runs[i].ID] = meta
		p.mu.Unlock()
		runs[i].BuiltImages = slices.Clone(meta.images)
		runs[i].HasBuildMetadata = true
	}
}

func (p *GitHubPoller) retryBuildMetadataLookups(ctx context.Context, repo string) {
	p.mu.RLock()
	cached := p.cachedRunsByRepo[repo]
	runs := make([]GitHubRun, len(cached))
	copy(runs, cached)
	needsLookup := false
	for _, r := range runs {
		if !isMainBuildMetadataRun(repo, r) || !isRecentOrActiveRun(r) {
			continue
		}
		if meta, ok := p.buildMetaByRunID[r.ID]; !ok || !meta.isFinal {
			needsLookup = true
			break
		}
	}
	p.mu.RUnlock()
	if !needsLookup {
		return
	}
	p.resolveBuildMetadata(ctx, repo, runs)
	p.mu.Lock()
	p.cachedRunsByRepo[repo] = runs
	p.mu.Unlock()
}

func (p *GitHubPoller) processPolledWorkflowRuns(ctx context.Context, repo, newETag string, runs []GitHubRun, allActiveRunIDs map[int64]bool) bool {
	p.resolveMergedFromBranches(ctx, repo, runs)
	p.resolveBuildMetadata(ctx, repo, runs)
	p.mu.Lock()
	if newETag != "" {
		p.runsETagMap[repo] = newETag
	}
	p.cachedRunsByRepo[repo] = runs
	p.mu.Unlock()

	hasActive := false
	for _, r := range runs {
		allActiveRunIDs[r.ID] = true
		if isRecentOrActiveRun(r) {
			p.fetchJobsForRun(ctx, r.ID, repo)
		}
		if r.Status == statusInProgress || r.Status == statusQueued {
			hasActive = true
		}
	}
	return hasActive
}

func (p *GitHubPoller) pollRepo(ctx context.Context, repo string, allActiveRunIDs map[int64]bool) bool {
	req, err := githubapi.NewRequest(ctx, p.apiBaseURL, p.token, http.MethodGet, fmt.Sprintf("/repos/%s/actions/runs?per_page=10", repo), http.NoBody)
	if err != nil {
		return false
	}

	p.mu.RLock()
	etag := p.runsETagMap[repo]
	p.mu.RUnlock()

	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}

	resp, err := p.client.Do(req)
	if err != nil {
		p.mu.Lock()
		p.lastError = err
		p.mu.Unlock()
		return false
	}
	defer resp.Body.Close()
	defer drainAndClose(resp.Body, "runs response body")

	if resp.StatusCode == http.StatusNotModified {
		p.retryMergedFromBranchLookups(ctx, repo)
		p.retryBuildMetadataLookups(ctx, repo)
		hasActive := false
		p.mu.RLock()
		for _, r := range p.cachedRunsByRepo[repo] {
			allActiveRunIDs[r.ID] = true
			if r.Status == statusInProgress || r.Status == statusQueued {
				hasActive = true
			}
		}
		p.mu.RUnlock()
		return hasActive
	}

	if resp.StatusCode == http.StatusOK {
		newETag := resp.Header.Get("ETag")
		var runData GitHubRunsResponse
		decodeErr := json.NewDecoder(resp.Body).Decode(&runData)
		if decodeErr != nil {
			log.Printf("[Console:GitHub] Error decoding runs for %s: %v", repo, decodeErr)
			return false
		}
		sanitizeWorkflowRunCommits(runData.WorkflowRuns, repo)
		return p.processPolledWorkflowRuns(ctx, repo, newETag, runData.WorkflowRuns, allActiveRunIDs)
	}

	if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
		log.Printf("[Console:GitHub] Warning: rate limited on %s: HTTP %d", repo, resp.StatusCode)
	} else {
		log.Printf("[Console:GitHub] Warning: unexpected HTTP %d querying %s", resp.StatusCode, repo)
	}
	return false
}

func (p *GitHubPoller) fetchJobsForRun(ctx context.Context, runID int64, optionalRepo ...string) {
	repo := ""
	if len(optionalRepo) > 0 && optionalRepo[0] != "" {
		repo = optionalRepo[0]
	} else {
		repos := p.getActiveRepos()
		if len(repos) > 0 {
			repo = repos[0]
		}
	}
	if repo == "" {
		return
	}

	req, err := githubapi.NewRequest(ctx, p.apiBaseURL, p.token, http.MethodGet, fmt.Sprintf("/repos/%s/actions/runs/%d/jobs", repo, runID), http.NoBody)
	if err != nil {
		return
	}

	p.mu.RLock()
	etag := p.jobsETagMap[runID]
	p.mu.RUnlock()

	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}

	resp, err := p.client.Do(req)
	if err != nil {
		return
	}
	defer resp.Body.Close()
	defer drainAndClose(resp.Body, "jobs response body")

	if resp.StatusCode == http.StatusNotModified {
		return
	}

	if resp.StatusCode == http.StatusOK {
		jobETag := resp.Header.Get("ETag")
		var jobData GitHubJobsResponse
		if err := json.NewDecoder(resp.Body).Decode(&jobData); err == nil {
			p.mu.Lock()
			if jobETag != "" {
				p.jobsETagMap[runID] = jobETag
			}
			p.cachedJobs[runID] = jobData.Jobs
			p.mu.Unlock()
		}
	}
}

func (p *GitHubPoller) GetSnapshot() ([]GitHubRun, map[int64][]GitHubJob) {
	if p == nil {
		return nil, nil
	}
	p.mu.RLock()
	defer p.mu.RUnlock()

	runs := make([]GitHubRun, len(p.cachedRuns))
	copy(runs, p.cachedRuns)
	for i := range runs {
		if len(runs[i].BuiltImages) > 0 {
			runs[i].BuiltImages = slices.Clone(runs[i].BuiltImages)
		}
	}

	jobs := make(map[int64][]GitHubJob, len(p.cachedJobs))
	for k, v := range p.cachedJobs {
		jobsCopy := make([]GitHubJob, len(v))
		copy(jobsCopy, v)
		jobs[k] = jobsCopy
	}
	return runs, jobs
}
