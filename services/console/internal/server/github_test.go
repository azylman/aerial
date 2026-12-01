package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/azylman/aerial/pkg/prwire"
)

// pollerEndpoint is one canned fake GitHub endpoint: status 0 means 200, and a non-empty
// etag is returned as ETag and answered with 304 when the request sends it back.
type pollerEndpoint struct {
	status int
	body   string
	etag   string
}

// pollerFakeGitHub serves the runs, jobs and commit-pulls endpoints the poller calls and
// records every exchange as "<request URI> <status>".
type pollerFakeGitHub struct {
	runs, jobs, pulls, checkRuns pollerEndpoint

	mu    sync.Mutex
	calls []string
}

func (f *pollerFakeGitHub) start(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ep := pollerEndpoint{status: http.StatusNotFound, body: `{"message":"Not Found"}`}
		f.mu.Lock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/jobs"):
			ep = f.jobs
		case strings.HasSuffix(r.URL.Path, "/actions/runs"):
			ep = f.runs
		case strings.HasSuffix(r.URL.Path, "/pulls"):
			ep = f.pulls
		case strings.HasSuffix(r.URL.Path, "/check-runs"):
			ep = f.checkRuns
		}
		f.mu.Unlock()
		status := ep.status
		switch {
		case ep.etag != "" && r.Header.Get("If-None-Match") == ep.etag:
			status = http.StatusNotModified
		case status == 0:
			status = http.StatusOK
		}
		f.mu.Lock()
		f.calls = append(f.calls, fmt.Sprintf("%s %d", r.URL.RequestURI(), status))
		f.mu.Unlock()
		if ep.etag != "" {
			w.Header().Set("ETag", ep.etag)
		}
		w.WriteHeader(status)
		if status != http.StatusNotModified {
			_, _ = io.WriteString(w, ep.body)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func (f *pollerFakeGitHub) recorded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// newPollerForFake builds a poller for repos aimed at gh, or at a closed port when apiDown.
func newPollerForFake(t *testing.T, gh *pollerFakeGitHub, repos []string, apiDown bool) *GitHubPoller {
	t.Helper()
	p := NewMultiGitHubPoller(repos, "token123")
	p.apiBaseURL = gh.start(t)
	if apiDown {
		p.apiBaseURL = downServerURL(t)
	}
	return p
}

// pollerTestContext returns the test's context, already cancelled when cancelled is set.
func pollerTestContext(t *testing.T, cancelled bool) context.Context {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	if cancelled {
		cancel()
	}
	return ctx
}

// pollerRun is the part of a snapshot run the poller tests assert on.
type pollerRun struct {
	ID               int64
	Repository       string
	Event            string
	MergedFromBranch string
}

func pollerSnapshot(p *GitHubPoller) ([]pollerRun, map[int64]int) {
	runs, jobs := p.GetSnapshot()
	got := make([]pollerRun, 0, len(runs))
	for _, r := range runs {
		got = append(got, pollerRun{r.ID, r.Repository, r.Event, r.MergedFromBranch})
	}
	counts := make(map[int64]int, len(jobs))
	for id, js := range jobs {
		counts[id] = len(js)
	}
	return got, counts
}

// seedPollerStaleCaches caches a job (and its ETag) for jobID and runs (and a runs ETag) for
// repo, so a poll can prove it prunes both; zero values seed nothing.
func seedPollerStaleCaches(p *GitHubPoller, jobID int64, repo string) {
	if jobID != 0 {
		p.cachedJobs[jobID] = []GitHubJob{{ID: 1}}
		p.jobsETagMap[jobID] = "stale-etag"
	}
	if repo != "" {
		p.cachedRunsByRepo[repo] = []GitHubRun{{ID: 998}}
		p.runsETagMap[repo] = "etag-old"
	}
}

// pollerCacheState returns a copy of the job ETags and whether repo still has cached runs or a runs ETag.
func pollerCacheState(p *GitHubPoller, repo string) (map[int64]string, bool) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	_, runs := p.cachedRunsByRepo[repo]
	_, etag := p.runsETagMap[repo]
	return maps.Clone(p.jobsETagMap), runs || etag
}

func TestGitHubPoller_pollOnce(t *testing.T) {
	now := time.Now().UTC()
	activeRunsBody := fmt.Sprintf(`{"total_count":1,"workflow_runs":[{"id":987654,"name":"CI","head_branch":"main","head_sha":"abcdef012345","status":"in_progress",`+
		`"created_at":%q,"updated_at":%q,"head_commit":{"message":%q,"timestamp":%q}}]}`,
		now.Add(-10*time.Minute).Format(time.RFC3339), now.Format(time.RFC3339), strings.Repeat("Very long commit message that exceeds seventy-two runes ", 2), now.Format(time.RFC3339))
	prRunsBody := `{"total_count":1,"workflow_runs":[{"id":9001,"name":"Continuous Delivery","head_branch":"feat/pr","head_sha":"aabbccdd1122","event":"pull_request",` +
		`"status":"in_progress","conclusion":null,"repository":{"id":1,"name":"aerial-sidecars","full_name":"acme/aerial-sidecars"}}]}`
	mainPushBody := fmt.Sprintf(`{"total_count":1,"workflow_runs":[{"id":9100,"name":"Continuous Delivery","head_branch":"main","head_sha":"de22ef4a238e",`+
		`"event":"push","status":"completed","conclusion":"success","created_at":%q,"updated_at":%q}]}`,
		now.Add(-3*time.Minute).Format(time.RFC3339), now.Add(-time.Minute).Format(time.RFC3339))
	const (
		aerialRuns    = "/repos/acme/aerial/actions/runs?per_page=10"
		mainPulls     = "/repos/acme/aerial/commits/de22ef4a238e/pulls"
		mainCheckRuns = "/repos/acme/aerial/commits/de22ef4a238e/check-runs?check_name=build-metadata&filter=all&per_page=100"
		mainJobs      = "/repos/acme/aerial/actions/runs/9100/jobs"
	)

	tests := []struct {
		name       string
		repos      []string
		runs       pollerEndpoint
		jobs       pollerEndpoint
		pulls      pollerEndpoint
		checkRuns  pollerEndpoint
		apiDown    bool
		cancelCtx  bool
		staleJobID int64  // seeded into the job cache and job ETags; pruned when its run is gone
		staleRepo  string // seeded into the per-repo run cache and ETags; pruned when no longer configured
		runsETag   string // seeded into runsETagMap for the first configured repo
		wantActive bool
		wantRuns   []pollerRun
		wantJobs   map[int64]int
		wantETags  map[int64]string
		wantCalls  []string // both polls
	}{
		{
			name:       "active run fetches jobs, prunes stale job cache, second poll is 304",
			repos:      []string{"acme/aerial"},
			runs:       pollerEndpoint{body: activeRunsBody, etag: "runs-etag-1"},
			jobs:       pollerEndpoint{body: `{"jobs":[{"id":111,"run_id":987654,"status":"completed"}]}`, etag: "job-etag-1"},
			staleJobID: 999,
			wantActive: true,
			wantRuns:   []pollerRun{{987654, "acme/aerial", "", ""}},
			wantJobs:   map[int64]int{987654: 1},
			wantETags:  map[int64]string{987654: "job-etag-1"},
			wantCalls:  []string{aerialRuns + " 200", "/repos/acme/aerial/actions/runs/987654/jobs 200", aerialRuns + " 304"},
		},
		{
			name:       "pull request run with repository object, no event or branch filter",
			repos:      []string{"acme/aerial-sidecars"},
			runs:       pollerEndpoint{body: prRunsBody},
			jobs:       pollerEndpoint{body: `{"jobs":[{"id":10,"run_id":9001,"status":"in_progress"}]}`},
			wantActive: true,
			wantRuns:   []pollerRun{{9001, "acme/aerial-sidecars", "pull_request", ""}},
			wantJobs:   map[int64]int{9001: 1},
			wantCalls: []string{
				"/repos/acme/aerial-sidecars/actions/runs?per_page=10 200", "/repos/acme/aerial-sidecars/actions/runs/9001/jobs 200",
				"/repos/acme/aerial-sidecars/actions/runs?per_page=10 200", "/repos/acme/aerial-sidecars/actions/runs/9001/jobs 200",
			},
		},
		{
			name:      "main push resolves merged PR branch once",
			repos:     []string{"acme/aerial"},
			runs:      pollerEndpoint{body: mainPushBody},
			jobs:      pollerEndpoint{body: `{"jobs":[]}`},
			pulls:     pollerEndpoint{body: `[{"merged_at":"2026-11-20T10:00:00Z","head":{"ref":"feat/pr-cards"}}]`},
			checkRuns: pollerEndpoint{body: `{"check_runs":[]}`},
			wantRuns:  []pollerRun{{9100, "acme/aerial", "push", "feat/pr-cards"}},
			wantJobs:  map[int64]int{9100: 0},
			wantCalls: []string{aerialRuns + " 200", mainPulls + " 200", mainCheckRuns + " 200", mainJobs + " 200", aerialRuns + " 200", mainCheckRuns + " 200", mainJobs + " 200"},
		},
		{
			name:      "main push lookup error falls back to SHA and retries",
			repos:     []string{"acme/aerial"},
			runs:      pollerEndpoint{body: mainPushBody},
			jobs:      pollerEndpoint{body: `{"jobs":[]}`},
			pulls:     pollerEndpoint{status: http.StatusInternalServerError, body: `{"message":"boom"}`},
			checkRuns: pollerEndpoint{body: `{"check_runs":[]}`},
			wantRuns:  []pollerRun{{9100, "acme/aerial", "push", ""}},
			wantJobs:  map[int64]int{9100: 0},
			wantCalls: []string{aerialRuns + " 200", mainPulls + " 500", mainCheckRuns + " 200", mainJobs + " 200", aerialRuns + " 200", mainPulls + " 500", mainCheckRuns + " 200", mainJobs + " 200"},
		},
		{
			name:      "decode error",
			repos:     []string{"acme/aerial"},
			runs:      pollerEndpoint{body: `{not valid json`},
			wantCalls: []string{aerialRuns + " 200", aerialRuns + " 200"},
		},
		{
			name:      "rate limit 429",
			repos:     []string{"acme/aerial"},
			runs:      pollerEndpoint{status: http.StatusTooManyRequests, body: `{"message":"rate limit"}`},
			wantCalls: []string{aerialRuns + " 429", aerialRuns + " 429"},
		},
		{
			name:      "server error 500",
			repos:     []string{"acme/aerial"},
			runs:      pollerEndpoint{status: http.StatusInternalServerError, body: `{"message":"oops"}`},
			wantCalls: []string{aerialRuns + " 500", aerialRuns + " 500"},
		},
		{name: "cancelled context sends nothing", repos: []string{"acme/aerial"}, cancelCtx: true},
		{name: "unreachable API", repos: []string{"acme/aerial"}, apiDown: true},
		{
			name:      "removed repo pruned while runsETagMap gets 304",
			repos:     []string{"acme/aerial"},
			runs:      pollerEndpoint{body: `{}`, etag: "runs-etag"},
			staleRepo: "old/removed",
			runsETag:  "runs-etag",
			wantCalls: []string{aerialRuns + " 304", aerialRuns + " 304"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gh := &pollerFakeGitHub{runs: tc.runs, jobs: tc.jobs, pulls: tc.pulls, checkRuns: tc.checkRuns}
			p := newPollerForFake(t, gh, tc.repos, tc.apiDown)
			if tc.runsETag != "" && len(tc.repos) > 0 {
				p.runsETagMap[tc.repos[0]] = tc.runsETag
			}
			seedPollerStaleCaches(p, tc.staleJobID, tc.staleRepo)
			ctx := pollerTestContext(t, tc.cancelCtx)

			for poll := 1; poll <= 2; poll++ {
				if got := p.pollOnce(ctx); got != tc.wantActive {
					t.Errorf("poll %d: pollOnce() = %v, want %v", poll, got, tc.wantActive)
				}
				runs, jobs := pollerSnapshot(p)
				if !slices.Equal(runs, tc.wantRuns) {
					t.Errorf("poll %d: runs = %+v, want %+v", poll, runs, tc.wantRuns)
				}
				if !maps.Equal(jobs, tc.wantJobs) {
					t.Errorf("poll %d: job counts = %v, want %v", poll, jobs, tc.wantJobs)
				}
			}
			gotETags, staleCached := pollerCacheState(p, tc.staleRepo)
			if !maps.Equal(gotETags, tc.wantETags) {
				t.Errorf("job ETags = %v, want %v", gotETags, tc.wantETags)
			}
			if staleCached {
				t.Errorf("removed repo %q still has cached runs or a runs ETag", tc.staleRepo)
			}
			if got := gh.recorded(); !slices.Equal(got, tc.wantCalls) {
				t.Errorf("calls = %q, want %q", got, tc.wantCalls)
			}
		})
	}
}

func TestGitHubPoller_fetchJobsForRun(t *testing.T) {
	tests := []struct {
		name       string
		repos      []string
		repoArg    string
		presetETag string
		jobs       pollerEndpoint
		apiDown    bool
		cancelCtx  bool
		wantJobs   map[int64]int
		wantETag   string
		wantCalls  []string
	}{
		{name: "no repo configured sends nothing"},
		{
			name:      "explicit repo argument",
			repoArg:   "acme/other",
			jobs:      pollerEndpoint{body: `{"jobs":[{"id":1}]}`, etag: "e1"},
			wantJobs:  map[int64]int{100: 1},
			wantETag:  "e1",
			wantCalls: []string{"/repos/acme/other/actions/runs/100/jobs 200"},
		},
		{
			name:      "first active repo without argument",
			repos:     []string{"acme/aerial"},
			jobs:      pollerEndpoint{body: `{"jobs":[{"id":1},{"id":2}]}`},
			wantJobs:  map[int64]int{100: 2},
			wantCalls: []string{"/repos/acme/aerial/actions/runs/100/jobs 200"},
		},
		{
			name:       "304 leaves cache empty",
			repos:      []string{"acme/aerial"},
			presetETag: "test-etag",
			jobs:       pollerEndpoint{etag: "test-etag"},
			wantETag:   "test-etag",
			wantCalls:  []string{"/repos/acme/aerial/actions/runs/100/jobs 304"},
		},
		{
			name:      "decode error ignored",
			repos:     []string{"acme/aerial"},
			jobs:      pollerEndpoint{body: `{bad`, etag: "e2"},
			wantCalls: []string{"/repos/acme/aerial/actions/runs/100/jobs 200"},
		},
		{name: "cancelled context sends nothing", repos: []string{"acme/aerial"}, cancelCtx: true},
		{name: "unreachable API", repos: []string{"acme/aerial"}, apiDown: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gh := &pollerFakeGitHub{jobs: tc.jobs}
			p := newPollerForFake(t, gh, tc.repos, tc.apiDown)
			if tc.presetETag != "" {
				p.jobsETagMap[100] = tc.presetETag
			}

			p.fetchJobsForRun(pollerTestContext(t, tc.cancelCtx), 100, tc.repoArg)

			if _, jobs := pollerSnapshot(p); !maps.Equal(jobs, tc.wantJobs) {
				t.Errorf("job counts = %v, want %v", jobs, tc.wantJobs)
			}
			p.mu.RLock()
			gotETag := p.jobsETagMap[100]
			p.mu.RUnlock()
			if gotETag != tc.wantETag {
				t.Errorf("job ETag = %q, want %q", gotETag, tc.wantETag)
			}
			if got := gh.recorded(); !slices.Equal(got, tc.wantCalls) {
				t.Errorf("calls = %q, want %q", got, tc.wantCalls)
			}
		})
	}
}

func TestGitHubPoller_IdleWithoutRepos(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name            string
		poller          *GitHubPoller
		wantNilSnapshot bool
	}{
		{name: "nil poller", wantNilSnapshot: true},
		{name: "zero-value poller", poller: &GitHubPoller{}},
		{name: "only blank repos", poller: NewMultiGitHubPoller([]string{" ", ""}, "")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tc.poller.Start(t.Context()) // returns without starting a loop; goleak in TestMain enforces it
			if tc.poller.pollOnce(t.Context()) {
				t.Error("pollOnce() = true, want false")
			}
			runs, jobs := tc.poller.GetSnapshot()
			if len(runs) != 0 || len(jobs) != 0 || (runs == nil) != tc.wantNilSnapshot || (jobs == nil) != tc.wantNilSnapshot {
				t.Errorf("GetSnapshot() = %v, %v; want empty (nil: %v)", runs, jobs, tc.wantNilSnapshot)
			}
		})
	}
}

func TestGitHubPoller_StartStopTickerLoop(t *testing.T) {
	tests := []struct {
		name         string
		repos        []string
		pollInterval time.Duration
		wantPolls    int32
	}{
		{name: "ticker repolls until stopped", repos: []string{"example/repo"}, pollInterval: time.Millisecond, wantPolls: 2},
		{name: "stop with idle ticker returns via stopCh", repos: []string{"example/repo"}, pollInterval: time.Hour, wantPolls: 1},
		{name: "no repos returns without polling", repos: []string{}, pollInterval: time.Millisecond, wantPolls: 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var pollCount atomic.Int32
			polled := make(chan struct{}, 1)
			ghMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if pollCount.Add(1) >= tc.wantPolls {
					select {
					case polled <- struct{}{}:
					default:
					}
				}
				_, _ = w.Write([]byte(`{"workflow_runs":[{"id":100,"status":"in_progress"}]}`))
			}))
			defer ghMock.Close()

			p := NewMultiGitHubPoller(tc.repos, "token")
			p.apiBaseURL = ghMock.URL
			p.pollInterval = tc.pollInterval

			// The context is never canceled, so once stopCh closes it is the loop's only exit.
			p.Start(context.WithoutCancel(t.Context()))
			if tc.wantPolls > 0 {
				select {
				case <-polled:
				case <-time.After(2 * time.Second):
					t.Fatalf("timed out waiting for %d polls, got %d", tc.wantPolls, pollCount.Load())
				}
			}
			close(p.stopCh)
			if tc.wantPolls == 0 && pollCount.Load() != 0 {
				t.Errorf("polls = %d, want 0", pollCount.Load())
			}
		})
	}
}

func TestGitHubPoller_MultiRepoFanout(t *testing.T) {
	ctx := context.Background()
	runIDAerial := int64(1001)
	runIDSidecars := int64(2001)
	now := time.Now().UTC()

	mockGH := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/repos/acme/aerial/actions/runs":
			handleMockRunsEndpoint(w, r, "etag-aerial-1", GitHubRun{
				ID:         runIDAerial,
				Name:       "CI",
				HeadSHA:    "1111aaa",
				Status:     "completed",
				Conclusion: "success",
				CreatedAt:  now.Add(-10 * time.Minute),
				UpdatedAt:  now.Add(-8 * time.Minute),
				HTMLURL:    "https://github.com/acme/aerial/actions/runs/1001",
			})
		case r.URL.Path == "/repos/acme/aerial-sidecars/actions/runs":
			handleMockRunsEndpoint(w, r, "etag-sidecars-1", GitHubRun{
				ID:         runIDSidecars,
				Name:       "Build Sidecars",
				HeadSHA:    "2222bbb",
				Status:     "in_progress",
				Conclusion: "",
				CreatedAt:  now.Add(-2 * time.Minute),
				UpdatedAt:  now.Add(-10 * time.Second),
				HTMLURL:    "https://github.com/acme/aerial-sidecars/actions/runs/2001",
			})
		case r.URL.Path == fmt.Sprintf("/repos/acme/aerial/actions/runs/%d/jobs", runIDAerial):
			_ = json.NewEncoder(w).Encode(GitHubJobsResponse{
				TotalCount: 1,
				Jobs: []GitHubJob{
					{
						ID:         11,
						RunID:      runIDAerial,
						Name:       "test (brain)",
						Status:     "completed",
						Conclusion: "success",
					},
				},
			})
		case r.URL.Path == fmt.Sprintf("/repos/acme/aerial-sidecars/actions/runs/%d/jobs", runIDSidecars):
			_ = json.NewEncoder(w).Encode(GitHubJobsResponse{
				TotalCount: 1,
				Jobs: []GitHubJob{
					{
						ID:        22,
						RunID:     runIDSidecars,
						Name:      "Build & Push Images to GHCR (sidecar-alpha)",
						Status:    "in_progress",
						StartedAt: now.Add(-60 * time.Second),
					},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockGH.Close()

	repos := []string{"acme/aerial", "acme/aerial-sidecars"}
	poller := NewMultiGitHubPoller(repos, "test-token")
	poller.apiBaseURL = mockGH.URL

	hasActive := poller.pollOnce(ctx)
	if !hasActive {
		t.Errorf("expected hasActive=true because aerial-sidecars is in_progress")
	}

	runs, jobs := poller.GetSnapshot()
	if len(runs) != 2 {
		t.Fatalf("expected 2 runs across both repos, got %d: %+v", len(runs), runs)
	}

	if runs[0].ID != runIDSidecars || runs[0].Repository != "acme/aerial-sidecars" {
		t.Errorf("expected first run to be active sidecars run %d with repo acme/aerial-sidecars, got %+v", runIDSidecars, runs[0])
	}
	if runs[1].ID != runIDAerial || runs[1].Repository != "acme/aerial" {
		t.Errorf("expected second run to be aerial run %d with repo acme/aerial, got %+v", runIDAerial, runs[1])
	}

	if len(jobs[runIDAerial]) != 1 || len(jobs[runIDSidecars]) != 1 {
		t.Errorf("expected jobs for both repos to be preserved")
	}

	hasActive2 := poller.pollOnce(ctx)
	if !hasActive2 {
		t.Errorf("expected hasActive2=true on 304 because sidecars is still in_progress")
	}

	runs2, jobs2 := poller.GetSnapshot()
	if len(runs2) != 2 || len(jobs2[runIDAerial]) != 1 || len(jobs2[runIDSidecars]) != 1 {
		t.Errorf("expected runs and jobs to persist after 304 poll")
	}
}

func handleMockRunsEndpoint(w http.ResponseWriter, r *http.Request, etag string, run GitHubRun) {
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("ETag", etag)
	_ = json.NewEncoder(w).Encode(GitHubRunsResponse{
		TotalCount:   1,
		WorkflowRuns: []GitHubRun{run},
	})
}

func TestGitHubPoller_ReloadsReposFromConfig(t *testing.T) {
	ctx := context.Background()
	tempDir := t.TempDir()
	cfgFile := filepath.Join(tempDir, "config.yaml")

	initialYaml := `
console:
  github_repos:
    - "acme/aerial"
`
	if err := os.WriteFile(cfgFile, []byte(initialYaml), 0o644); err != nil {
		t.Fatal(err)
	}

	callCountAerial := 0
	callCountSidecars := 0
	mockGH := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") != "Bearer token" || r.Header.Get("Accept") != "application/vnd.github+json" || r.Header.Get("X-Github-Api-Version") != "2022-11-28" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/repos/acme/aerial/actions/runs":
			callCountAerial++
			_ = json.NewEncoder(w).Encode(GitHubRunsResponse{})
		case "/repos/acme/aerial-sidecars/actions/runs":
			callCountSidecars++
			_ = json.NewEncoder(w).Encode(GitHubRunsResponse{})
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockGH.Close()

	poller := NewMultiGitHubPoller([]string{"acme/aerial"}, "token")
	poller.apiBaseURL = mockGH.URL
	poller.configPath = cfgFile

	poller.pollOnce(ctx)
	if callCountAerial != 1 || callCountSidecars != 0 {
		t.Fatalf("expected 1 aerial call, 0 sidecars calls; got aerial=%d, sidecars=%d", callCountAerial, callCountSidecars)
	}

	updatedYaml := `
console:
  github_repos:
    - "acme/aerial"
    - "acme/aerial-sidecars"
`
	if err := os.WriteFile(cfgFile, []byte(updatedYaml), 0o644); err != nil {
		t.Fatal(err)
	}

	poller.pollOnce(ctx)
	if callCountAerial != 2 || callCountSidecars != 1 {
		t.Fatalf("expected 2 aerial calls, 1 sidecars call; got aerial=%d, sidecars=%d", callCountAerial, callCountSidecars)
	}
}

func TestGitHubPoller_getActiveRepos(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		poller *GitHubPoller
		want   []string
	}{
		{name: "nil poller"},
		{name: "empty poller", poller: &GitHubPoller{}},
		{name: "single primary repo", poller: &GitHubPoller{repo: "acme/aerial"}, want: []string{"acme/aerial"}},
		{
			name:   "repo list trimmed and case-insensitively deduped",
			poller: &GitHubPoller{repo: "acme/x", repos: []string{"acme/A", " acme/a ", "", "acme/b"}},
			want:   []string{"acme/A", "acme/b"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.poller.getActiveRepos(); !slices.Equal(got, tc.want) {
				t.Errorf("getActiveRepos() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseMergedPullHeadRef_TableDriven(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		body    string
		want    string
		wantErr bool
	}{
		{
			name: "MergedPRPresent",
			body: `[{"merged_at":null,"head":{"ref":"feat/open"}},{"merged_at":"2026-11-20T10:00:00Z","head":{"ref":"feat/merged"}}]`,
			want: "feat/merged",
		},
		{name: "UnmergedOnly", body: `[{"merged_at":null,"head":{"ref":"feat/open"}}]`, want: ""},
		{name: "EmptyList", body: `[]`, want: ""},
		{name: "MalformedJSON", body: `{not json`, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, err := parseMergedPullHeadRef([]byte(tc.body))
			if (err != nil) != tc.wantErr {
				t.Fatalf("parseMergedPullHeadRef() err = %v, wantErr %v", err, tc.wantErr)
			}
			if got != tc.want {
				t.Errorf("parseMergedPullHeadRef() = %q, want %q", got, tc.want)
			}
		})
	}
}

func makeBuildMetaCheckRun(t *testing.T, appID int64, extID string, meta prwire.BuildMetadata) githubCheckRun {
	t.Helper()
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatalf("marshal build metadata: %v", err)
	}
	var cr githubCheckRun
	cr.Name = buildMetadataCheckName
	cr.Status = "completed"
	cr.Conclusion = "neutral"
	cr.ExternalID = extID
	cr.App.ID = appID
	cr.Output.Text = string(raw)
	return cr
}

func TestParseBuildMetadataCheckRuns(t *testing.T) {
	t.Parallel()
	const repo = "acme/aerial"
	run := GitHubRun{ID: 500, RunAttempt: 2}
	validPrefix := "build-metadata:v1:acme/aerial:500:2:"

	manifestCR := makeBuildMetaCheckRun(t, githubActionsAppID, validPrefix+"manifest", prwire.BuildMetadata{
		Version:    1,
		Kind:       prwire.BuildMetadataManifest,
		Repository: repo,
		RunID:      500,
		Selected: []prwire.BuildSelection{
			{Service: "synapse", ImageName: "aerial-synapse"},
			{Service: "eri", ImageName: "aerial-eri"},
		},
	})
	finalCR := makeBuildMetaCheckRun(t, githubActionsAppID, validPrefix+"final", prwire.BuildMetadata{
		Version:    1,
		Kind:       prwire.BuildMetadataFinal,
		Repository: repo,
		RunID:      500,
		Selected: []prwire.BuildSelection{
			{Service: "synapse", ImageName: "aerial-synapse"},
			{Service: "eri", ImageName: "aerial-eri"},
		},
		Results: []prwire.BuildResult{
			{Service: "synapse", ImageName: "aerial-synapse", State: "success", Pushed: true},
			{Service: "eri", ImageName: "aerial-eri", State: "failure", Pushed: false},
		},
	})
	emptySelectedCR := makeBuildMetaCheckRun(t, githubActionsAppID, validPrefix+"final", prwire.BuildMetadata{
		Version:    1,
		Kind:       prwire.BuildMetadataFinal,
		Repository: repo,
		RunID:      500,
		Selected:   []prwire.BuildSelection{},
	})
	wrongAppCR := makeBuildMetaCheckRun(t, 99999, validPrefix+"final", prwire.BuildMetadata{
		Version:    1,
		Kind:       prwire.BuildMetadataFinal,
		Repository: repo,
		RunID:      500,
		Selected:   []prwire.BuildSelection{{Service: "eri", ImageName: "aerial-eri"}},
	})
	wrongPrefixCR := makeBuildMetaCheckRun(t, githubActionsAppID, "build-metadata:v1:acme/aerial:500:1:final", prwire.BuildMetadata{
		Version:    1,
		Kind:       prwire.BuildMetadataFinal,
		Repository: repo,
		RunID:      500,
		Selected:   []prwire.BuildSelection{{Service: "eri", ImageName: "aerial-eri"}},
	})

	tests := []struct {
		name       string
		checkRuns  []githubCheckRun
		wantFound  bool
		wantFinal  bool
		wantImages []string
	}{
		{
			name:       "final preferred over manifest and filters pushed success results",
			checkRuns:  []githubCheckRun{manifestCR, finalCR},
			wantFound:  true,
			wantFinal:  true,
			wantImages: []string{"aerial-synapse"},
		},
		{
			name:       "manifest uses sorted selected images",
			checkRuns:  []githubCheckRun{manifestCR},
			wantFound:  true,
			wantFinal:  false,
			wantImages: []string{"aerial-eri", "aerial-synapse"},
		},
		{
			name:       "empty selected yields zero-build metadata",
			checkRuns:  []githubCheckRun{emptySelectedCR},
			wantFound:  true,
			wantFinal:  true,
			wantImages: nil,
		},
		{
			name:      "non-actions app ID rejected",
			checkRuns: []githubCheckRun{wrongAppCR},
			wantFound: false,
		},
		{
			name:      "wrong run attempt prefix rejected",
			checkRuns: []githubCheckRun{wrongPrefixCR},
			wantFound: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, found := parseBuildMetadataCheckRuns(repo, run, tc.checkRuns)
			if found != tc.wantFound {
				t.Fatalf("found = %v, want %v", found, tc.wantFound)
			}
			if !found {
				return
			}
			if got.isFinal != tc.wantFinal {
				t.Errorf("isFinal = %v, want %v", got.isFinal, tc.wantFinal)
			}
			if !slices.Equal(got.images, tc.wantImages) {
				t.Errorf("images = %v, want %v", got.images, tc.wantImages)
			}
		})
	}
}

func TestGitHubPoller_BuildMetadataCachingAndPruning(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	const (
		sha          = "de22ef4a238e56b6f9fb67cb7eb676f39d6596c3"
		runsURI      = "/repos/acme/aerial/actions/runs?per_page=10"
		pullsURI     = "/repos/acme/aerial/commits/" + sha + "/pulls"
		checkRunsURI = "/repos/acme/aerial/commits/" + sha + "/check-runs?check_name=build-metadata&filter=all&per_page=100"
		jobsURI      = "/repos/acme/aerial/actions/runs/9200/jobs"
	)
	runBody := fmt.Sprintf(`{"total_count":1,"workflow_runs":[{"id":9200,"run_attempt":1,"name":"Continuous Delivery","head_branch":"main","head_sha":%q,`+
		`"event":"push","status":"completed","conclusion":"success","created_at":%q,"updated_at":%q}]}`,
		sha, now.Add(-3*time.Minute).Format(time.RFC3339), now.Add(-time.Minute).Format(time.RFC3339))

	marshalCheckRuns := func(cr githubCheckRun) string {
		raw, err := json.Marshal(githubCheckRunsResponse{CheckRuns: []githubCheckRun{cr}})
		if err != nil {
			t.Fatalf("marshal check runs: %v", err)
		}
		return string(raw)
	}

	finalBody := marshalCheckRuns(makeBuildMetaCheckRun(t, githubActionsAppID, "build-metadata:v1:acme/aerial:9200:1:final", prwire.BuildMetadata{
		Version:    1,
		Kind:       prwire.BuildMetadataFinal,
		Repository: "acme/aerial",
		RunID:      9200,
		Results:    []prwire.BuildResult{{Service: "eri", ImageName: "aerial-eri", State: "success", Pushed: true}},
	}))

	t.Run("final cached skips subsequent check-runs calls and deep-copies snapshot", func(t *testing.T) {
		t.Parallel()
		gh := &pollerFakeGitHub{
			runs:      pollerEndpoint{body: runBody, etag: "runs-e1"},
			jobs:      pollerEndpoint{body: `{"jobs":[]}`},
			pulls:     pollerEndpoint{body: `[]`},
			checkRuns: pollerEndpoint{body: finalBody, etag: "cr-e1"},
		}
		p := newPollerForFake(t, gh, []string{"acme/aerial"}, false)
		p.buildMetaByRunID[9999] = cachedBuildMetadata{images: []string{"stale"}, isFinal: true}
		p.checkRunsETagByRunID[9999] = "stale-etag"

		p.pollOnce(t.Context())
		p.pollOnce(t.Context())
		p.mu.Lock()
		delete(p.runsETagMap, "acme/aerial")
		p.mu.Unlock()
		p.pollOnce(t.Context())

		runs, jobs := p.GetSnapshot()
		if len(runs) != 1 || !runs[0].HasBuildMetadata || !slices.Equal(runs[0].BuiltImages, []string{"aerial-eri"}) || len(jobs) != 1 {
			t.Fatalf("snapshot runs=%+v jobs=%v, want HasBuildMetadata=true BuiltImages=[aerial-eri] and 1 job entry", runs, jobs)
		}
		// Mutating returned BuiltImages must not affect cached state.
		runs[0].BuiltImages[0] = "mutated"
		runsAgain, jobsAgain := p.GetSnapshot()
		if !slices.Equal(runsAgain[0].BuiltImages, []string{"aerial-eri"}) || len(jobsAgain) != 1 {
			t.Errorf("GetSnapshot aliased BuiltImages: got %v (jobs=%d)", runsAgain[0].BuiltImages, len(jobsAgain))
		}

		p.mu.RLock()
		_, staleMeta := p.buildMetaByRunID[9999]
		_, staleETag := p.checkRunsETagByRunID[9999]
		p.mu.RUnlock()
		if staleMeta || staleETag {
			t.Errorf("stale build-metadata caches were not pruned: staleMeta=%v staleETag=%v", staleMeta, staleETag)
		}

		wantCalls := []string{
			runsURI + " 200",
			pullsURI + " 200",
			checkRunsURI + " 200",
			jobsURI + " 200",
			runsURI + " 304",
			runsURI + " 200",
			jobsURI + " 200",
		}
		if got := gh.recorded(); !slices.Equal(got, wantCalls) {
			t.Errorf("calls = %q, want %q", got, wantCalls)
		}
	})
}

func TestGitHubPoller_BuildMetadataSameSHAAndRecovery(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	const sha = "de22ef4a238e56b6f9fb67cb7eb676f39d6596c3"
	runBody := fmt.Sprintf(`{"total_count":1,"workflow_runs":[{"id":9200,"run_attempt":1,"name":"Continuous Delivery","head_branch":"main","head_sha":%q,`+
		`"event":"push","status":"completed","conclusion":"success","created_at":%q,"updated_at":%q}]}`,
		sha, now.Add(-3*time.Minute).Format(time.RFC3339), now.Add(-time.Minute).Format(time.RFC3339))
	rawFinal, err := json.Marshal(githubCheckRunsResponse{CheckRuns: []githubCheckRun{
		makeBuildMetaCheckRun(t, githubActionsAppID, "build-metadata:v1:acme/aerial:9200:1:final", prwire.BuildMetadata{
			Version:    1,
			Kind:       prwire.BuildMetadataFinal,
			Repository: "acme/aerial",
			RunID:      9200,
			Results:    []prwire.BuildResult{{Service: "eri", ImageName: "aerial-eri", State: "success", Pushed: true}},
		}),
	}})
	if err != nil {
		t.Fatalf("marshal check runs: %v", err)
	}
	finalBody := string(rawFinal)

	t.Run("second run on same SHA still resolves metadata when first run has none", func(t *testing.T) {
		t.Parallel()
		twoRunsBody := fmt.Sprintf(`{"total_count":2,"workflow_runs":[`+
			`{"id":9199,"run_attempt":1,"name":"Zizmor","head_branch":"main","head_sha":%q,"event":"push","status":"completed","conclusion":"success","created_at":%q,"updated_at":%q},`+
			`{"id":9200,"run_attempt":1,"name":"Continuous Delivery","head_branch":"main","head_sha":%q,"event":"push","status":"completed","conclusion":"success","created_at":%q,"updated_at":%q}`+
			`]}`,
			sha, now.Add(-2*time.Minute).Format(time.RFC3339), now.Add(-time.Minute).Format(time.RFC3339),
			sha, now.Add(-3*time.Minute).Format(time.RFC3339), now.Add(-time.Minute).Format(time.RFC3339),
		)
		gh := &pollerFakeGitHub{
			runs:      pollerEndpoint{body: twoRunsBody},
			jobs:      pollerEndpoint{body: `{"jobs":[]}`},
			pulls:     pollerEndpoint{body: `[]`},
			checkRuns: pollerEndpoint{body: finalBody, etag: "cr-e1"},
		}
		p := newPollerForFake(t, gh, []string{"acme/aerial"}, false)

		p.pollOnce(t.Context())

		runs, jobs := p.GetSnapshot()
		if len(runs) != 2 || len(jobs) != 2 {
			t.Fatalf("expected 2 runs and 2 job entries, got runs=%d jobs=%d", len(runs), len(jobs))
		}
		var cdRun GitHubRun
		for _, r := range runs {
			if r.ID == 9200 {
				cdRun = r
			}
		}
		if !cdRun.HasBuildMetadata || !slices.Equal(cdRun.BuiltImages, []string{"aerial-eri"}) {
			t.Fatalf("Continuous Delivery run = %+v, want HasBuildMetadata=true BuiltImages=[aerial-eri]", cdRun)
		}
	})

	t.Run("transient runs failure prunes ETag with metadata so recovery re-fetches", func(t *testing.T) {
		t.Parallel()
		gh := &pollerFakeGitHub{
			runs:      pollerEndpoint{body: runBody},
			jobs:      pollerEndpoint{body: `{"jobs":[]}`},
			pulls:     pollerEndpoint{body: `[]`},
			checkRuns: pollerEndpoint{body: finalBody, etag: "cr-e1"},
		}
		p := newPollerForFake(t, gh, []string{"acme/aerial"}, false)

		p.pollOnce(t.Context())

		gh.mu.Lock()
		gh.runs = pollerEndpoint{status: http.StatusInternalServerError, body: `{"message":"boom"}`}
		gh.mu.Unlock()
		p.pollOnce(t.Context())

		gh.mu.Lock()
		gh.runs = pollerEndpoint{body: runBody}
		gh.mu.Unlock()
		p.pollOnce(t.Context())

		runs, jobs := p.GetSnapshot()
		if len(runs) != 1 || !runs[0].HasBuildMetadata || !slices.Equal(runs[0].BuiltImages, []string{"aerial-eri"}) || len(jobs) != 1 {
			t.Fatalf("recovered snapshot runs=%+v jobs=%v, want HasBuildMetadata=true BuiltImages=[aerial-eri] and 1 job entry", runs, jobs)
		}
	})
}

func TestGitHubPoller_BuildMetadataManifestRetry(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	const (
		sha          = "de22ef4a238e56b6f9fb67cb7eb676f39d6596c3"
		runsURI      = "/repos/acme/aerial/actions/runs?per_page=10"
		pullsURI     = "/repos/acme/aerial/commits/" + sha + "/pulls"
		checkRunsURI = "/repos/acme/aerial/commits/" + sha + "/check-runs?check_name=build-metadata&filter=all&per_page=100"
		jobsURI      = "/repos/acme/aerial/actions/runs/9200/jobs"
	)
	runBody := fmt.Sprintf(`{"total_count":1,"workflow_runs":[{"id":9200,"run_attempt":1,"name":"Continuous Delivery","head_branch":"main","head_sha":%q,`+
		`"event":"push","status":"completed","conclusion":"success","created_at":%q,"updated_at":%q}]}`,
		sha, now.Add(-3*time.Minute).Format(time.RFC3339), now.Add(-time.Minute).Format(time.RFC3339))
	rawManifest, err := json.Marshal(githubCheckRunsResponse{CheckRuns: []githubCheckRun{
		makeBuildMetaCheckRun(t, githubActionsAppID, "build-metadata:v1:acme/aerial:9200:1:manifest", prwire.BuildMetadata{
			Version:    1,
			Kind:       prwire.BuildMetadataManifest,
			Repository: "acme/aerial",
			RunID:      9200,
			Selected:   []prwire.BuildSelection{{Service: "synapse", ImageName: "aerial-synapse"}},
		}),
	}})
	if err != nil {
		t.Fatalf("marshal check runs: %v", err)
	}
	manifestBody := string(rawManifest)

	t.Run("manifest retries on runs 304 and reuses check-runs ETag", func(t *testing.T) {
		t.Parallel()
		gh := &pollerFakeGitHub{
			runs:      pollerEndpoint{body: runBody, etag: "runs-e1"},
			jobs:      pollerEndpoint{body: `{"jobs":[]}`},
			pulls:     pollerEndpoint{body: `[]`},
			checkRuns: pollerEndpoint{body: manifestBody, etag: "cr-manifest-e1"},
		}
		p := newPollerForFake(t, gh, []string{"acme/aerial"}, false)

		p.pollOnce(t.Context())
		p.pollOnce(t.Context())

		runs, jobs := p.GetSnapshot()
		if len(runs) != 1 || !runs[0].HasBuildMetadata || !slices.Equal(runs[0].BuiltImages, []string{"aerial-synapse"}) || len(jobs) != 1 {
			t.Fatalf("snapshot runs=%+v jobs=%v, want HasBuildMetadata=true BuiltImages=[aerial-synapse] and 1 job entry", runs, jobs)
		}
		wantCalls := []string{
			runsURI + " 200",
			pullsURI + " 200",
			checkRunsURI + " 200",
			jobsURI + " 200",
			runsURI + " 304",
			checkRunsURI + " 304",
		}
		if got := gh.recorded(); !slices.Equal(got, wantCalls) {
			t.Errorf("calls = %q, want %q", got, wantCalls)
		}
	})
}
