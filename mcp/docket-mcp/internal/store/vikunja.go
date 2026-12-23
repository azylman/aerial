package store

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/mcp/docket-mcp/internal/config"
)

const (
	defaultTasksCacheTTL       = 60 * time.Second
	defaultTasksStaleTTL       = 15 * time.Minute
	defaultTasksRefreshTimeout = 10 * time.Second
	defaultTasksWarmInterval   = 45 * time.Second
)

type projectTasksCacheEntry struct {
	tasks     []config.VikunjaTask
	fetchedAt time.Time
}

type tasksFlight struct {
	done           chan struct{}
	tasks          []config.VikunjaTask
	err            error
	leaderCanceled bool
	waiters        int
}

// VikunjaClient provides HTTP interaction with Vikunja REST API.
type VikunjaClient struct {
	cfg              *config.Config
	httpClient       *http.Client
	mu               sync.Mutex
	token            string
	defaultProjectID int64
	now              func() time.Time
	tasksCacheTTL    time.Duration
	tasksStaleTTL    time.Duration
	tasksCache       map[int64]projectTasksCacheEntry
	tasksCacheGen    uint64
	tasksInFlight    map[int64]*tasksFlight
	warmerGen        uint64
	swrStopped       bool
	bgCancels        map[*tasksFlight]context.CancelFunc
	bgWG             sync.WaitGroup
}

// NewVikunjaClient initializes a new Vikunja client.
func NewVikunjaClient(cfg *config.Config, hc *http.Client) *VikunjaClient {
	if hc == nil {
		hc = &http.Client{Timeout: 10 * time.Second}
	}
	return &VikunjaClient{
		cfg:              cfg,
		httpClient:       hc,
		defaultProjectID: cfg.DefaultProjectID,
		now:              time.Now,
		tasksCacheTTL:    defaultTasksCacheTTL,
		tasksStaleTTL:    defaultTasksStaleTTL,
		tasksCache:       make(map[int64]projectTasksCacheEntry),
		tasksInFlight:    make(map[int64]*tasksFlight),
		bgCancels:        make(map[*tasksFlight]context.CancelFunc),
	}
}

func (c *VikunjaClient) getToken() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.token
}

func (c *VikunjaClient) authenticateLocked(ctx context.Context) error {
	if c.cfg == nil || strings.TrimSpace(c.cfg.VikunjaURL) == "" {
		return oops.In(errDomain).New("vikunja URL is not configured")
	}
	loginReq := map[string]string{
		"username": c.cfg.VikunjaUsername,
		"password": c.cfg.VikunjaPassword,
	}
	var authResp struct {
		Token string `json:"token"`
	}
	err := c.execRequest(ctx, http.MethodPost, "/api/v1/login", loginReq, &authResp, false)
	if err == nil && authResp.Token != "" {
		c.token = authResp.Token
		return nil
	}

	regReq := map[string]string{
		"username": c.cfg.VikunjaUsername,
		"password": c.cfg.VikunjaPassword,
		"email":    c.cfg.VikunjaUsername + "@aerial.local",
	}
	var regResp struct {
		Token string `json:"token"`
	}
	regErr := c.execRequest(ctx, http.MethodPost, "/api/v1/register", regReq, &regResp, false)
	if regErr == nil && regResp.Token != "" {
		c.token = regResp.Token
		return nil
	}

	if err := c.execRequest(ctx, http.MethodPost, "/api/v1/login", loginReq, &authResp, false); err != nil {
		return oops.In(errDomain).Wrapf(err, "vikunja authentication failed")
	}
	c.token = authResp.Token
	return nil
}

func (c *VikunjaClient) execRequest(ctx context.Context, method, path string, reqBody, respOut any, withAuth bool) error {
	if c.cfg == nil || strings.TrimSpace(c.cfg.VikunjaURL) == "" {
		return oops.In(errDomain).New("vikunja URL is not configured")
	}
	baseURL := strings.TrimRight(c.cfg.VikunjaURL, "/")
	var bodyReader io.Reader
	if reqBody != nil {
		data, err := json.Marshal(reqBody)
		if err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to encode request body")
		}
		bodyReader = bytes.NewReader(data)
	}

	req, err := http.NewRequestWithContext(ctx, method, baseURL+path, bodyReader)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to create http request")
	}
	req.Header.Set("Content-Type", "application/json")
	if withAuth {
		token := c.getToken()
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "http request %s %s failed", method, path)
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "failed to read response body")
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &HTTPStatusError{StatusCode: resp.StatusCode, Body: string(bodyBytes)}
	}

	if respOut != nil && len(bodyBytes) > 0 {
		if err := json.Unmarshal(bodyBytes, respOut); err != nil {
			return oops.In(errDomain).Wrapf(err, "failed to parse response JSON")
		}
	}
	return nil
}

// HTTPStatusError represents a non-2xx HTTP response from Vikunja.
type HTTPStatusError struct {
	StatusCode int
	Body       string
}

func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("vikunja API returned status %d: %s", e.StatusCode, e.Body)
}

func (c *VikunjaClient) doJSON(ctx context.Context, method, path string, reqBody, respOut any) error {
	if c.getToken() == "" {
		c.mu.Lock()
		if c.token == "" {
			if err := c.authenticateLocked(ctx); err != nil {
				c.mu.Unlock()
				return err
			}
		}
		c.mu.Unlock()
	}

	err := c.execRequest(ctx, method, path, reqBody, respOut, true)
	if err != nil {
		var statusErr *HTTPStatusError
		if errors.As(err, &statusErr) && statusErr.StatusCode == http.StatusUnauthorized {
			c.mu.Lock()
			reauthErr := c.authenticateLocked(ctx)
			c.mu.Unlock()
			if reauthErr != nil {
				return oops.In(errDomain).Wrapf(reauthErr, "reauth on 401 failed")
			}
			return c.execRequest(ctx, method, path, reqBody, respOut, true)
		}
		return err
	}
	return nil
}

// GetDefaultProject returns the default project ID, auto-creating a project if none exist.
func (c *VikunjaClient) GetDefaultProject(ctx context.Context) (int64, error) {
	c.mu.Lock()
	if c.defaultProjectID > 0 {
		id := c.defaultProjectID
		c.mu.Unlock()
		return id, nil
	}
	c.mu.Unlock()

	projects, err := c.ListProjects(ctx)
	if err != nil {
		return 0, err
	}
	if len(projects) > 0 {
		c.mu.Lock()
		c.defaultProjectID = projects[0].ID
		id := c.defaultProjectID
		c.mu.Unlock()
		return id, nil
	}

	created, err := c.CreateProject(ctx, "Docket")
	if err != nil {
		return 0, err
	}
	c.mu.Lock()
	if c.defaultProjectID == 0 {
		c.defaultProjectID = created.ID
	}
	id := c.defaultProjectID
	c.mu.Unlock()
	return id, nil
}

// ListProjects retrieves all projects visible to the authenticated user.
func (c *VikunjaClient) ListProjects(ctx context.Context) ([]config.VikunjaProject, error) {
	var projects []config.VikunjaProject
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/projects", nil, &projects); err != nil {
		return nil, err
	}
	return projects, nil
}

// CreateProject creates a new project.
func (c *VikunjaClient) CreateProject(ctx context.Context, title string) (*config.VikunjaProject, error) {
	req := map[string]string{"title": title}
	var proj config.VikunjaProject
	if err := c.doJSON(ctx, http.MethodPut, "/api/v1/projects", req, &proj); err != nil {
		return nil, err
	}
	return &proj, nil
}

// vikunjaPageSize is the largest page Vikunja serves; it caps per_page at this value.
const vikunjaPageSize = 50

func cloneVikunjaTasks(tasks []config.VikunjaTask) []config.VikunjaTask {
	if tasks == nil {
		return nil
	}
	out := make([]config.VikunjaTask, len(tasks))
	for i, t := range tasks {
		out[i] = cloneVikunjaTask(t)
	}
	return out
}

func cloneVikunjaTask(t config.VikunjaTask) config.VikunjaTask {
	if t.DoneAt != nil {
		doneAt := *t.DoneAt
		t.DoneAt = &doneAt
	}
	if t.RelatedTasks != nil {
		related := make(map[string][]config.VikunjaTask, len(t.RelatedTasks))
		for kind, relTasks := range t.RelatedTasks {
			related[kind] = cloneVikunjaTasks(relTasks)
		}
		t.RelatedTasks = related
	}
	return t
}

func (c *VikunjaClient) invalidateTasksCache() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.tasksCacheGen++
	clear(c.tasksCache)
	clear(c.tasksInFlight)
}

// ListProjectTasks fetches every task within a project, page by page, caching
// results per project for tasksCacheTTL, serving stale entries up to
// tasksStaleTTL while triggering a single coalesced background refresh per
// project, coalescing concurrent misses per project, and invalidating
// synchronously on writes. Paging stops only on an empty page or a page that
// adds no unseen task (a server ignoring the page param), never on a short
// page, since Vikunja may cap pages below per_page.
func (c *VikunjaClient) ListProjectTasks(ctx context.Context, projectID int64) ([]config.VikunjaTask, error) {
	for {
		c.mu.Lock()
		if entry, ok := c.tasksCache[projectID]; ok {
			age := c.now().Sub(entry.fetchedAt)
			if age < c.tasksCacheTTL {
				cached := cloneVikunjaTasks(entry.tasks)
				c.mu.Unlock()
				return cached, nil
			}
			if age < c.tasksStaleTTL {
				cached := cloneVikunjaTasks(entry.tasks)
				c.maybeStartTasksRefreshLocked(ctx, projectID)
				c.mu.Unlock()
				return cached, nil
			}
		}
		if flight, ok := c.tasksInFlight[projectID]; ok {
			flight.waiters++
			c.mu.Unlock()
			select {
			case <-flight.done:
				if flight.err != nil {
					if flight.leaderCanceled && ctx.Err() == nil {
						continue
					}
					return nil, flight.err
				}
				return cloneVikunjaTasks(flight.tasks), nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		gen := c.tasksCacheGen
		flight := &tasksFlight{done: make(chan struct{})}
		c.tasksInFlight[projectID] = flight
		c.mu.Unlock()

		tasks, err := c.fetchAndStoreProjectTasks(ctx, projectID, gen, flight)
		if err != nil {
			return nil, err
		}
		return cloneVikunjaTasks(tasks), nil
	}
}

func (c *VikunjaClient) maybeStartTasksRefreshLocked(callerCtx context.Context, projectID int64) {
	if _, inFlight := c.tasksInFlight[projectID]; inFlight || c.swrStopped {
		return
	}
	gen := c.tasksCacheGen
	flight := &tasksFlight{done: make(chan struct{})}
	c.tasksInFlight[projectID] = flight
	refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(callerCtx), defaultTasksRefreshTimeout)
	c.bgCancels[flight] = cancel
	c.bgWG.Go(func() {
		defer func() {
			cancel()
			c.mu.Lock()
			delete(c.bgCancels, flight)
			c.mu.Unlock()
		}()
		if _, err := c.fetchAndStoreProjectTasks(refreshCtx, projectID, gen, flight); err != nil && !errors.Is(err, context.Canceled) {
			slog.Warn("docket-mcp: background tasks cache refresh failed", "project_id", projectID, "error", err)
		}
	})
}

func (c *VikunjaClient) fetchAndStoreProjectTasks(ctx context.Context, projectID int64, gen uint64, flight *tasksFlight) ([]config.VikunjaTask, error) {
	tasks, err := c.fetchProjectTasks(ctx, projectID)

	c.mu.Lock()
	if err == nil && c.tasksCacheGen == gen {
		c.tasksCache[projectID] = projectTasksCacheEntry{
			tasks:     cloneVikunjaTasks(tasks),
			fetchedAt: c.now(),
		}
	}
	if c.tasksInFlight[projectID] == flight {
		delete(c.tasksInFlight, projectID)
	}
	c.mu.Unlock()

	flight.tasks = tasks
	flight.err = err
	flight.leaderCanceled = err != nil && ctx.Err() != nil
	close(flight.done)

	return tasks, err
}

// StartTasksCacheWarmer resolves the default project ID via GetDefaultProject
// and warms ListProjectTasks immediately on startup and every interval. When
// ctx is canceled, it waits for any in-flight SWR refresh goroutine to finish
// before closing the returned channel.
func (c *VikunjaClient) StartTasksCacheWarmer(ctx context.Context, interval time.Duration) <-chan struct{} {
	if interval <= 0 {
		interval = defaultTasksWarmInterval
	}
	c.mu.Lock()
	c.warmerGen++
	warmerGen := c.warmerGen
	c.swrStopped = false
	c.mu.Unlock()

	done := make(chan struct{})
	go func() {
		defer func() {
			c.mu.Lock()
			if c.warmerGen == warmerGen {
				c.swrStopped = true
				for _, cancel := range c.bgCancels {
					cancel()
				}
			}
			c.mu.Unlock()
			c.bgWG.Wait()
			close(done)
		}()
		if ctx.Err() != nil {
			return
		}
		c.warmDefaultProjectTasks(ctx)

		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				c.warmDefaultProjectTasks(ctx)
			}
		}
	}()
	return done
}

func (c *VikunjaClient) warmDefaultProjectTasks(ctx context.Context) {
	warmCtx, cancel := context.WithTimeout(ctx, defaultTasksRefreshTimeout)
	defer cancel()
	projectID, err := c.GetDefaultProject(warmCtx)
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("docket-mcp: failed to resolve default project for cache warm", "error", err)
		}
		return
	}
	if _, err := c.ListProjectTasks(warmCtx, projectID); err != nil && ctx.Err() == nil {
		slog.Warn("docket-mcp: failed to warm project tasks cache", "project_id", projectID, "error", err)
	}
}

func (c *VikunjaClient) fetchProjectTasks(ctx context.Context, projectID int64) ([]config.VikunjaTask, error) {
	var allTasks []config.VikunjaTask
	seen := make(map[int64]bool)
	for page := 1; ; page++ {
		var pageTasks []config.VikunjaTask
		path := fmt.Sprintf("/api/v1/projects/%d/tasks?page=%d&per_page=%d", projectID, page, vikunjaPageSize)
		if err := c.doJSON(ctx, http.MethodGet, path, nil, &pageTasks); err != nil {
			return nil, err
		}
		added := 0
		for _, t := range pageTasks {
			if seen[t.ID] {
				continue
			}
			seen[t.ID] = true
			allTasks = append(allTasks, t)
			added++
		}
		if added == 0 {
			return allTasks, nil
		}
	}
}

// GetTask fetches full details of a specific task.
func (c *VikunjaClient) GetTask(ctx context.Context, taskID int64) (*config.VikunjaTask, error) {
	var task config.VikunjaTask
	path := fmt.Sprintf("/api/v1/tasks/%d", taskID)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &task); err != nil {
		return nil, err
	}
	return &task, nil
}

// CreateTask creates a task within the designated project.
func (c *VikunjaClient) CreateTask(ctx context.Context, projectID int64, title, description string) (*config.VikunjaTask, error) {
	req := map[string]string{
		"title":       title,
		"description": description,
	}
	var task config.VikunjaTask
	path := fmt.Sprintf("/api/v1/projects/%d/tasks", projectID)
	if err := c.doJSON(ctx, http.MethodPut, path, req, &task); err != nil {
		return nil, err
	}
	c.invalidateTasksCache()
	return &task, nil
}

// UpdateTask writes mutated task fields back to Vikunja via full-struct overwrite.
func (c *VikunjaClient) UpdateTask(ctx context.Context, task *config.VikunjaTask) (*config.VikunjaTask, error) {
	var updated config.VikunjaTask
	path := fmt.Sprintf("/api/v1/tasks/%d", task.ID)
	if err := c.doJSON(ctx, http.MethodPost, path, task, &updated); err != nil {
		return nil, err
	}
	c.invalidateTasksCache()
	return &updated, nil
}

// CreateRelation links two tasks via a directed relation kind.
func (c *VikunjaClient) CreateRelation(ctx context.Context, taskID, otherTaskID int64, kind string) error {
	req := config.VikunjaRelationReq{
		OtherTaskID:  otherTaskID,
		RelationKind: kind,
	}
	path := fmt.Sprintf("/api/v1/tasks/%d/relations", taskID)
	if err := c.doJSON(ctx, http.MethodPut, path, req, nil); err != nil {
		return err
	}
	c.invalidateTasksCache()
	return nil
}

// DeleteRelation removes a directed relation between two tasks.
func (c *VikunjaClient) DeleteRelation(ctx context.Context, taskID, otherTaskID int64, kind string) error {
	path := fmt.Sprintf("/api/v1/tasks/%d/relations/%s/%d", taskID, kind, otherTaskID)
	if err := c.doJSON(ctx, http.MethodDelete, path, nil, nil); err != nil {
		return err
	}
	c.invalidateTasksCache()
	return nil
}

// ListComments retrieves all comments on a task.
func (c *VikunjaClient) ListComments(ctx context.Context, taskID int64) ([]config.VikunjaComment, error) {
	var comments []config.VikunjaComment
	path := fmt.Sprintf("/api/v1/tasks/%d/comments", taskID)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &comments); err != nil {
		return nil, err
	}
	return comments, nil
}

// CreateComment posts a new comment to a task.
func (c *VikunjaClient) CreateComment(ctx context.Context, taskID int64, commentText string) error {
	req := map[string]string{"comment": commentText}
	path := fmt.Sprintf("/api/v1/tasks/%d/comments", taskID)
	if err := c.doJSON(ctx, http.MethodPut, path, req, nil); err != nil {
		return err
	}
	c.invalidateTasksCache()
	return nil
}
