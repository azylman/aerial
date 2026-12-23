package store

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/mcp/docket-mcp/internal/config"
)

func setTestToken(c *VikunjaClient, token string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.token = token
}

// vikunjaResp is one scripted reply: status 0 means 200; hangup closes the
// connection without a response.
type vikunjaResp struct {
	status int
	body   string
	hangup bool
}

// vikunjaFake serves scripted replies keyed by "METHOD /path". Each hit
// consumes the head of the route's sequence and the last reply repeats;
// unrouted requests get 404. Every request is recorded in calls and its body
// in bodies.
type vikunjaFake struct {
	mu     sync.Mutex
	routes map[string][]vikunjaResp
	calls  []string
	bodies []string
}

func (f *vikunjaFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	key := r.Method + " " + r.URL.Path
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.calls = append(f.calls, key)
	f.bodies = append(f.bodies, string(body))
	seq := f.routes[key]
	if len(seq) > 1 {
		f.routes[key] = seq[1:]
	}
	f.mu.Unlock()
	if len(seq) == 0 {
		http.NotFound(w, r)
		return
	}
	resp := seq[0]
	if resp.hangup {
		if hj, ok := w.(http.Hijacker); ok {
			if conn, _, err := hj.Hijack(); err == nil {
				_ = conn.Close()
			}
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if resp.status != 0 {
		w.WriteHeader(resp.status)
	}
	_, _ = w.Write([]byte(resp.body))
}

func (f *vikunjaFake) recorded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// newVikunjaFakeClient starts a vikunjaFake with a copy of routes and returns a
// client for it holding token. A non-empty url replaces the fake's URL.
func newVikunjaFakeClient(t *testing.T, routes map[string][]vikunjaResp, token, url string, projectID int64) (*VikunjaClient, *vikunjaFake) {
	t.Helper()
	fake := &vikunjaFake{routes: map[string][]vikunjaResp{}}
	for k, v := range routes {
		fake.routes[k] = slices.Clone(v)
	}
	ts := httptest.NewServer(fake)
	t.Cleanup(ts.Close)
	if url == "" {
		url = ts.URL
	}
	cfg := &config.Config{VikunjaURL: url, VikunjaUsername: "user", VikunjaPassword: "pass", DefaultProjectID: projectID}
	client := NewVikunjaClient(cfg, ts.Client())
	setTestToken(client, token)
	return client, fake
}

func (f *vikunjaFake) recordedBodies() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.bodies)
}

func assertVikunjaCalls(t *testing.T, fake *vikunjaFake, want []string) {
	t.Helper()
	require.Equal(t, want, fake.recorded(), "calls")
}

const (
	vikunjaLogin    = "POST /api/v1/login"
	vikunjaRegister = "POST /api/v1/register"
	vikunjaGetTask  = "GET /api/v1/tasks/10"
	vikunjaProjects = "GET /api/v1/projects"
	vikunjaNewProj  = "PUT /api/v1/projects"
	vikunjaErrBody  = `{"error":"boom"}`
	vikunjaErr500   = `vikunja API returned status 500: {"error":"boom"}`
)

var vikunjaFail = []vikunjaResp{{status: http.StatusInternalServerError, body: vikunjaErrBody}}

func vikunjaOK(body string) []vikunjaResp { return []vikunjaResp{{body: body}} }

func assertErrString(t *testing.T, err error, wantErr string) {
	t.Helper()
	if wantErr == "" {
		require.NoError(t, err)
		return
	}
	require.ErrorContains(t, err, wantErr)
}

func TestVikunjaClient_Authenticate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		routes    map[string][]vikunjaResp
		wantToken string
		wantErr   string
		wantCalls []string
	}{
		{
			name:      "login success on first try",
			routes:    map[string][]vikunjaResp{vikunjaLogin: vikunjaOK(`{"token":"test-token-123"}`)},
			wantToken: "test-token-123", wantCalls: []string{vikunjaLogin},
		},
		{
			name: "login fails, register succeeds",
			routes: map[string][]vikunjaResp{
				vikunjaLogin:    {{status: http.StatusUnauthorized, body: `{"message":"user not found"}`}},
				vikunjaRegister: vikunjaOK(`{"token":"reg-token-456"}`),
			},
			wantToken: "reg-token-456", wantCalls: []string{vikunjaLogin, vikunjaRegister},
		},
		{
			name:    "login and register both fail",
			routes:  map[string][]vikunjaResp{vikunjaLogin: vikunjaFail},
			wantErr: "vikunja authentication failed: " + vikunjaErr500, wantCalls: []string{vikunjaLogin, vikunjaRegister, vikunjaLogin},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client, fake := newVikunjaFakeClient(t, tc.routes, "", "", 0)
			assertErrString(t, client.authenticateLocked(context.Background()), tc.wantErr)
			require.Equal(t, tc.wantToken, client.getToken(), "token")
			assertVikunjaCalls(t, fake, tc.wantCalls)
		})
	}
}

func TestVikunjaClient_GetDefaultProject(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		projectID int64
		routes    map[string][]vikunjaResp
		want      int64
		wantErr   string
		wantCalls []string
	}{
		{name: "configured default project returns immediately", projectID: 99, want: 99},
		{
			name:   "lists existing project when default is zero",
			routes: map[string][]vikunjaResp{vikunjaProjects: vikunjaOK(`[{"id":55,"title":"Existing"}]`)},
			want:   55, wantCalls: []string{vikunjaProjects},
		},
		{
			name:   "creates docket project when none exist",
			routes: map[string][]vikunjaResp{vikunjaProjects: vikunjaOK(`[]`), vikunjaNewProj: vikunjaOK(`{"id":77,"title":"Docket"}`)},
			want:   77, wantCalls: []string{vikunjaProjects, vikunjaNewProj},
		},
		{name: "list failure returns error", routes: map[string][]vikunjaResp{vikunjaProjects: vikunjaFail}, wantErr: vikunjaErr500, wantCalls: []string{vikunjaProjects}},
		{
			name:    "create failure returns error",
			routes:  map[string][]vikunjaResp{vikunjaProjects: vikunjaOK(`[]`), vikunjaNewProj: vikunjaFail},
			wantErr: vikunjaErr500, wantCalls: []string{vikunjaProjects, vikunjaNewProj},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client, fake := newVikunjaFakeClient(t, tc.routes, "dummy-token", "", tc.projectID)
			got, err := client.GetDefaultProject(context.Background())
			assertErrString(t, err, tc.wantErr)
			require.Equal(t, tc.want, got, "GetDefaultProject")
			assertVikunjaCalls(t, fake, tc.wantCalls)
		})
	}
}

func TestVikunjaClient_GetDefaultProject_Concurrent(t *testing.T) {
	t.Parallel()

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/projects" && r.Method == http.MethodGet {
			_, _ = w.Write([]byte(`[{"id":42,"title":"Docket"}]`))
			return
		}
		http.NotFound(w, r)
	})

	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)

	cfg := &config.Config{
		VikunjaURL:       ts.URL,
		DefaultProjectID: 0,
	}
	client := NewVikunjaClient(cfg, ts.Client())
	setTestToken(client, "dummy-token")

	errCh := make(chan error, 5)
	for range 5 {
		go func() {
			id, err := client.GetDefaultProject(context.Background())
			if err != nil {
				errCh <- err
				return
			}
			if id != 42 {
				errCh <- fmt.Errorf("got id %d, want 42", id)
				return
			}
			errCh <- nil
		}()
	}
	for range 5 {
		require.NoError(t, <-errCh, "concurrent GetDefaultProject")
	}
}

// pagedTasksServer serves total tasks for any project, capping per_page at
// maxPerPage; ignorePage always serves page 1; fail answers 500.
type pagedTasksServer struct {
	total, maxPerPage int
	ignorePage, fail  bool
}

func (s pagedTasksServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if s.fail {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(vikunjaErrBody))
		return
	}
	perPage := s.maxPerPage
	if raw := r.URL.Query().Get("per_page"); raw != "" {
		var err error
		perPage, err = strconv.Atoi(raw)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	perPage = min(perPage, s.maxPerPage)

	page := 1
	if raw := r.URL.Query().Get("page"); raw != "" {
		var err error
		page, err = strconv.Atoi(raw)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if s.ignorePage || page < 1 {
		page = 1
	}
	tasks := []config.VikunjaTask{}
	for id := (page-1)*perPage + 1; id <= min(page*perPage, s.total); id++ {
		tasks = append(tasks, config.VikunjaTask{ID: int64(id), Title: "Task"})
	}
	_ = json.NewEncoder(w).Encode(tasks)
}

func TestVikunjaClient_ListProjectTasks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		server    pagedTasksServer
		wantCount int
		wantErr   string
	}{
		{"120 tasks capped at 50 per page returns all", pagedTasksServer{total: 120, maxPerPage: 50}, 120, ""},
		{"server capping pages at 20 still returns all", pagedTasksServer{total: 120, maxPerPage: 20}, 120, ""},
		{"exact multiple of page size returns all", pagedTasksServer{total: 100, maxPerPage: 50}, 100, ""},
		{"empty project returns no tasks", pagedTasksServer{total: 0, maxPerPage: 50}, 0, ""},
		{"server ignoring page param terminates after one page", pagedTasksServer{total: 120, maxPerPage: 50, ignorePage: true}, 50, ""},
		{"server error propagates", pagedTasksServer{fail: true}, 0, vikunjaErr500},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ts := httptest.NewServer(tc.server)
			t.Cleanup(ts.Close)
			client := NewVikunjaClient(&config.Config{VikunjaURL: ts.URL}, ts.Client())
			setTestToken(client, "dummy")

			tasks, err := client.ListProjectTasks(context.Background(), 1)
			assertErrString(t, err, tc.wantErr)
			require.Len(t, tasks, tc.wantCount, "task count")
			for i, task := range tasks {
				require.Equal(t, int64(i+1), task.ID, "tasks[%d].ID", i)
			}
		})
	}
}

func TestVikunjaClient_CreateTask(t *testing.T) {
	t.Parallel()

	const route = "PUT /api/v1/projects/1/tasks"
	tests := []struct {
		name    string
		resp    []vikunjaResp
		want    *config.VikunjaTask
		wantErr string
	}{
		{"created", vikunjaOK(`{"id":10,"title":"Created"}`), &config.VikunjaTask{ID: 10, Title: "Created"}, ""},
		{"server error", vikunjaFail, nil, vikunjaErr500},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client, fake := newVikunjaFakeClient(t, map[string][]vikunjaResp{route: tc.resp}, "dummy", "", 0)
			got, err := client.CreateTask(context.Background(), 1, "Created", "Desc")
			assertErrString(t, err, tc.wantErr)
			require.Equal(t, tc.want, got, "CreateTask")
			assertVikunjaCalls(t, fake, []string{route})
		})
	}
}

func TestVikunjaClient_GetTask(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		resp    []vikunjaResp
		want    *config.VikunjaTask
		wantErr string
	}{
		{"fetched", vikunjaOK(`{"id":10,"title":"Fetched"}`), &config.VikunjaTask{ID: 10, Title: "Fetched"}, ""},
		{"server error", vikunjaFail, nil, vikunjaErr500},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client, fake := newVikunjaFakeClient(t, map[string][]vikunjaResp{vikunjaGetTask: tc.resp}, "dummy", "", 0)
			got, err := client.GetTask(context.Background(), 10)
			assertErrString(t, err, tc.wantErr)
			require.Equal(t, tc.want, got, "GetTask")
			assertVikunjaCalls(t, fake, []string{vikunjaGetTask})
		})
	}
}

func TestVikunjaClient_UpdateTask(t *testing.T) {
	t.Parallel()

	const route = "POST /api/v1/tasks/10"
	tests := []struct {
		name    string
		resp    []vikunjaResp
		want    *config.VikunjaTask
		wantErr string
	}{
		{"updated", vikunjaOK(`{"id":10,"title":"Updated"}`), &config.VikunjaTask{ID: 10, Title: "Updated"}, ""},
		{"server error", vikunjaFail, nil, vikunjaErr500},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client, fake := newVikunjaFakeClient(t, map[string][]vikunjaResp{route: tc.resp}, "dummy", "", 0)
			got, err := client.UpdateTask(context.Background(), &config.VikunjaTask{ID: 10, Title: "Updated"})
			assertErrString(t, err, tc.wantErr)
			require.Equal(t, tc.want, got, "UpdateTask")
			assertVikunjaCalls(t, fake, []string{route})
		})
	}
}

func TestVikunjaClient_CreateRelation(t *testing.T) {
	t.Parallel()

	const route = "PUT /api/v1/tasks/10/relations"
	tests := []struct {
		name     string
		kind     string
		resp     []vikunjaResp
		wantBody string
		wantErr  string
	}{
		{"blocking created", "blocking", vikunjaOK(`{}`), `{"other_task_id":2,"relation_kind":"blocking"}`, ""},
		{"related created", "related", vikunjaOK(`{}`), `{"other_task_id":2,"relation_kind":"related"}`, ""},
		{"server error", "blocking", vikunjaFail, `{"other_task_id":2,"relation_kind":"blocking"}`, vikunjaErr500},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client, fake := newVikunjaFakeClient(t, map[string][]vikunjaResp{route: tc.resp}, "dummy", "", 0)
			assertErrString(t, client.CreateRelation(context.Background(), 10, 2, tc.kind), tc.wantErr)
			assertVikunjaCalls(t, fake, []string{route})
			require.Equal(t, []string{tc.wantBody}, fake.recordedBodies(), "bodies")
		})
	}
}

func TestVikunjaClient_DeleteRelation(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		kind    string
		route   string
		resp    []vikunjaResp
		wantErr string
	}{
		{"blocking deleted", "blocking", "DELETE /api/v1/tasks/10/relations/blocking/2", vikunjaOK(`{}`), ""},
		{"related deleted", "related", "DELETE /api/v1/tasks/10/relations/related/2", vikunjaOK(`{}`), ""},
		{"server error", "blocking", "DELETE /api/v1/tasks/10/relations/blocking/2", vikunjaFail, vikunjaErr500},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client, fake := newVikunjaFakeClient(t, map[string][]vikunjaResp{tc.route: tc.resp}, "dummy", "", 0)
			assertErrString(t, client.DeleteRelation(context.Background(), 10, 2, tc.kind), tc.wantErr)
			assertVikunjaCalls(t, fake, []string{tc.route})
		})
	}
}

func TestVikunjaClient_ListComments(t *testing.T) {
	t.Parallel()

	const route = "GET /api/v1/tasks/10/comments"
	tests := []struct {
		name    string
		resp    []vikunjaResp
		want    []config.VikunjaComment
		wantErr string
	}{
		{"listed", vikunjaOK(`[{"id":1,"comment":"Hello"}]`), []config.VikunjaComment{{ID: 1, Comment: "Hello"}}, ""},
		{"server error", vikunjaFail, nil, vikunjaErr500},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client, fake := newVikunjaFakeClient(t, map[string][]vikunjaResp{route: tc.resp}, "dummy", "", 0)
			got, err := client.ListComments(context.Background(), 10)
			assertErrString(t, err, tc.wantErr)
			require.Equal(t, tc.want, got, "ListComments")
			assertVikunjaCalls(t, fake, []string{route})
		})
	}
}

func TestVikunjaClient_CreateComment(t *testing.T) {
	t.Parallel()

	const route = "PUT /api/v1/tasks/10/comments"
	tests := []struct {
		name    string
		resp    []vikunjaResp
		wantErr string
	}{
		{"created", vikunjaOK(`{}`), ""},
		{"server error", vikunjaFail, vikunjaErr500},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client, fake := newVikunjaFakeClient(t, map[string][]vikunjaResp{route: tc.resp}, "dummy", "", 0)
			assertErrString(t, client.CreateComment(context.Background(), 10, "New comment"), tc.wantErr)
			assertVikunjaCalls(t, fake, []string{route})
		})
	}
}

// TestVikunjaClient_AuthAndRetry covers doJSON's token bootstrap, 401
// refresh-and-retry and transport/parse failures through GetTask.
func TestVikunjaClient_AuthAndRetry(t *testing.T) {
	t.Parallel()

	refreshed := vikunjaOK(`{"token":"refreshed-token"}`)
	task := vikunjaOK(`{"id":10,"title":"Success"}`)
	expired := vikunjaResp{status: http.StatusUnauthorized, body: `{"message":"token expired"}`}
	tests := []struct {
		name      string
		token     string
		url       string
		routes    map[string][]vikunjaResp
		want      *config.VikunjaTask
		wantErr   string
		wantCalls []string
	}{
		{name: "blank vikunja URL fails fast", url: "   ", wantErr: "vikunja URL is not configured"},
		{
			name:   "empty token bootstraps login",
			routes: map[string][]vikunjaResp{vikunjaLogin: refreshed, vikunjaGetTask: task},
			want:   &config.VikunjaTask{ID: 10, Title: "Success"}, wantCalls: []string{vikunjaLogin, vikunjaGetTask},
		},
		{
			name: "401 unauthorized refreshes token and retries", token: "stale-token",
			routes: map[string][]vikunjaResp{vikunjaLogin: refreshed, vikunjaGetTask: {expired, task[0]}},
			want:   &config.VikunjaTask{ID: 10, Title: "Success"}, wantCalls: []string{vikunjaGetTask, vikunjaLogin, vikunjaGetTask},
		},
		{
			name: "401 reauth fails returns error", token: "stale-token",
			routes:    map[string][]vikunjaResp{vikunjaLogin: vikunjaFail, vikunjaGetTask: {expired}},
			wantErr:   "reauth on 401 failed: vikunja authentication failed: " + vikunjaErr500,
			wantCalls: []string{vikunjaGetTask, vikunjaLogin, vikunjaRegister, vikunjaLogin},
		},
		{
			name: "invalid json returns parse error", token: "token",
			routes:  map[string][]vikunjaResp{vikunjaGetTask: vikunjaOK(`{not valid json`)},
			wantErr: "failed to parse response JSON", wantCalls: []string{vikunjaGetTask},
		},
		{
			name: "dropped connection returns http failure", token: "token",
			routes:  map[string][]vikunjaResp{vikunjaGetTask: {{hangup: true}}},
			wantErr: "http request GET /api/v1/tasks/10 failed", wantCalls: []string{vikunjaGetTask},
		},
		{
			name:      "bootstrap auth fails propagates error",
			routes:    map[string][]vikunjaResp{vikunjaLogin: vikunjaFail, vikunjaRegister: vikunjaFail},
			wantErr:   "vikunja authentication failed: " + vikunjaErr500,
			wantCalls: []string{vikunjaLogin, vikunjaRegister, vikunjaLogin},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			client, fake := newVikunjaFakeClient(t, tc.routes, tc.token, tc.url, 0)
			got, err := client.GetTask(context.Background(), 10)
			assertErrString(t, err, tc.wantErr)
			require.Equal(t, tc.want, got, "GetTask")
			assertVikunjaCalls(t, fake, tc.wantCalls)
		})
	}
}

type testClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func setupCachedTasksClient(t *testing.T, routes map[string][]vikunjaResp) (*VikunjaClient, *vikunjaFake, *testClock, *atomic.Int64) {
	t.Helper()
	var listPage1Calls atomic.Int64
	fake := &vikunjaFake{routes: map[string][]vikunjaResp{}}
	for k, v := range routes {
		fake.routes[k] = slices.Clone(v)
	}
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/1/tasks" {
			page := r.URL.Query().Get("page")
			w.Header().Set("Content-Type", "application/json")
			if page == "1" {
				listPage1Calls.Add(1)
				_, _ = w.Write([]byte(`[{"id":1,"title":"Cached"}]`))
				return
			}
			_, _ = w.Write([]byte(`[]`))
			return
		}
		fake.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)

	clock := &testClock{now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	client := NewVikunjaClient(&config.Config{VikunjaURL: ts.URL}, ts.Client())
	client.now = clock.Now
	setTestToken(client, "dummy")

	tasks, err := client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Len(t, tasks, 1)
	require.Equal(t, int64(1), listPage1Calls.Load())
	return client, fake, clock, &listPage1Calls
}

func TestVikunjaClient_ListProjectTasks_CacheHitAndExpiry(t *testing.T) {
	t.Parallel()

	var page1Calls atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("page") == "1" {
			n := page1Calls.Add(1)
			_, _ = w.Write(fmt.Appendf(nil, `[{"id":1,"title":"Fetch %d"}]`, n))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(ts.Close)

	clock := &testClock{now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	client := NewVikunjaClient(&config.Config{VikunjaURL: ts.URL}, ts.Client())
	client.now = clock.Now
	client.tasksCacheTTL = 10 * time.Second
	setTestToken(client, "dummy")

	first, err := client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, []config.VikunjaTask{{ID: 1, Title: "Fetch 1"}}, first)
	require.Equal(t, int64(1), page1Calls.Load())

	clock.Advance(9 * time.Second)
	second, err := client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, []config.VikunjaTask{{ID: 1, Title: "Fetch 1"}}, second)
	require.Equal(t, int64(1), page1Calls.Load(), "should serve cached tasks within TTL")

	// At exact TTL boundary (10s elapsed), cache expires and refetches.
	clock.Advance(1 * time.Second)
	third, err := client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, []config.VikunjaTask{{ID: 1, Title: "Fetch 2"}}, third)
	require.Equal(t, int64(2), page1Calls.Load(), "should refetch after TTL expires")
}

func TestVikunjaClient_ListProjectTasks_ProjectCacheIsolation(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	calls := make(map[string]int)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("page") != "1" {
			_, _ = w.Write([]byte(`[]`))
			return
		}
		mu.Lock()
		calls[r.URL.Path]++
		mu.Unlock()
		if r.URL.Path == "/api/v1/projects/1/tasks" {
			_, _ = w.Write([]byte(`[{"id":1,"title":"Proj 1"}]`))
			return
		}
		_, _ = w.Write([]byte(`[{"id":2,"title":"Proj 2"}]`))
	}))
	t.Cleanup(ts.Close)

	clock := &testClock{now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	client := NewVikunjaClient(&config.Config{VikunjaURL: ts.URL}, ts.Client())
	client.now = clock.Now
	setTestToken(client, "dummy")

	p1, err := client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, []config.VikunjaTask{{ID: 1, Title: "Proj 1"}}, p1)

	p2, err := client.ListProjectTasks(context.Background(), 2)
	require.NoError(t, err)
	require.Equal(t, []config.VikunjaTask{{ID: 2, Title: "Proj 2"}}, p2)

	p1Again, err := client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, []config.VikunjaTask{{ID: 1, Title: "Proj 1"}}, p1Again)

	mu.Lock()
	defer mu.Unlock()
	require.Equal(t, map[string]int{
		"/api/v1/projects/1/tasks": 1,
		"/api/v1/projects/2/tasks": 1,
	}, calls)
}

func TestVikunjaClient_ListProjectTasks_DefensiveCopyIsolation(t *testing.T) {
	t.Parallel()

	doneAt := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	original := []config.VikunjaTask{
		{
			ID:     1,
			Title:  "Original",
			DoneAt: &doneAt,
			RelatedTasks: map[string][]config.VikunjaTask{
				"blocking": {{ID: 2, Title: "Blocked Task"}},
			},
		},
	}
	payload, err := json.Marshal(original)
	require.NoError(t, err)

	var page1Calls atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("page") == "1" {
			page1Calls.Add(1)
			_, _ = w.Write(payload)
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(ts.Close)

	clock := &testClock{now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	client := NewVikunjaClient(&config.Config{VikunjaURL: ts.URL}, ts.Client())
	client.now = clock.Now
	setTestToken(client, "dummy")

	first, err := client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Len(t, first, 1)

	// Mutate every layer of the returned slice and nested structs.
	first[0].Title = "Mutated"
	*first[0].DoneAt = doneAt.Add(24 * time.Hour)
	first[0].RelatedTasks["blocking"][0].Title = "Mutated Related"
	first[0].RelatedTasks["related"] = []config.VikunjaTask{{ID: 99, Title: "Injected"}}

	second, err := client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, int64(1), page1Calls.Load())
	require.Equal(t, "Original", second[0].Title)
	require.True(t, second[0].DoneAt.Equal(doneAt))
	require.Equal(t, "Blocked Task", second[0].RelatedTasks["blocking"][0].Title)
	require.NotContains(t, second[0].RelatedTasks, "related")
}

func TestVikunjaClient_ListProjectTasks_ErrorNotCached(t *testing.T) {
	t.Parallel()

	var attempt atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("page") == "1" {
			if attempt.Add(1) == 1 {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(vikunjaErrBody))
				return
			}
			_, _ = w.Write([]byte(`[{"id":1,"title":"Recovered"}]`))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(ts.Close)

	clock := &testClock{now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	client := NewVikunjaClient(&config.Config{VikunjaURL: ts.URL}, ts.Client())
	client.now = clock.Now
	setTestToken(client, "dummy")

	_, err := client.ListProjectTasks(context.Background(), 1)
	require.ErrorContains(t, err, vikunjaErr500)

	tasks, err := client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, []config.VikunjaTask{{ID: 1, Title: "Recovered"}}, tasks)
	require.Equal(t, int64(2), attempt.Load())
}

func TestVikunjaClient_ListProjectTasks_EmptyProjectCached(t *testing.T) {
	t.Parallel()

	var calls atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(ts.Close)

	clock := &testClock{now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	client := NewVikunjaClient(&config.Config{VikunjaURL: ts.URL}, ts.Client())
	client.now = clock.Now
	setTestToken(client, "dummy")

	first, err := client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Empty(t, first)
	require.Equal(t, int64(1), calls.Load())

	second, err := client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Empty(t, second)
	require.Equal(t, int64(1), calls.Load())
}

func TestVikunjaClient_ListProjectTasks_NoStaleWriteAfterInvalidation(t *testing.T) {
	t.Parallel()

	enteredList := make(chan struct{})
	releaseList := make(chan struct{})
	var page1Calls atomic.Int64

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPut && r.URL.Path == "/api/v1/projects/1/tasks" {
			_, _ = w.Write([]byte(`{"id":2,"title":"New"}`))
			return
		}
		if r.URL.Query().Get("page") == "1" {
			n := page1Calls.Add(1)
			if n == 1 {
				close(enteredList)
				<-releaseList
				_, _ = w.Write([]byte(`[{"id":1,"title":"Stale"}]`))
				return
			}
			_, _ = w.Write([]byte(`[{"id":1,"title":"Fresh"}]`))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(ts.Close)

	clock := &testClock{now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	client := NewVikunjaClient(&config.Config{VikunjaURL: ts.URL}, ts.Client())
	client.now = clock.Now
	setTestToken(client, "dummy")

	errCh := make(chan error, 1)
	go func() {
		_, err := client.ListProjectTasks(context.Background(), 1)
		errCh <- err
	}()

	<-enteredList
	_, err := client.CreateTask(context.Background(), 1, "New", "Desc")
	require.NoError(t, err)
	close(releaseList)
	require.NoError(t, <-errCh)

	after, err := client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, []config.VikunjaTask{{ID: 1, Title: "Fresh"}}, after)
	require.Equal(t, int64(2), page1Calls.Load())
}

func TestVikunjaClient_CreateTask_InvalidatesTasksCache(t *testing.T) {
	t.Parallel()

	const route = "PUT /api/v1/projects/1/tasks"
	client, fake, _, listCalls := setupCachedTasksClient(t, map[string][]vikunjaResp{
		route: vikunjaOK(`{"id":2,"title":"Created"}`),
	})

	_, err := client.CreateTask(context.Background(), 1, "Created", "Desc")
	require.NoError(t, err)
	assertVikunjaCalls(t, fake, []string{route})

	_, err = client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, int64(2), listCalls.Load())
}

func TestVikunjaClient_UpdateTask_InvalidatesTasksCache(t *testing.T) {
	t.Parallel()

	const route = "POST /api/v1/tasks/10"
	client, fake, _, listCalls := setupCachedTasksClient(t, map[string][]vikunjaResp{
		route: vikunjaOK(`{"id":10,"title":"Updated"}`),
	})

	_, err := client.UpdateTask(context.Background(), &config.VikunjaTask{ID: 10, Title: "Updated"})
	require.NoError(t, err)
	assertVikunjaCalls(t, fake, []string{route})

	_, err = client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, int64(2), listCalls.Load())
}

func TestVikunjaClient_CreateRelation_InvalidatesTasksCache(t *testing.T) {
	t.Parallel()

	const route = "PUT /api/v1/tasks/10/relations"
	client, fake, _, listCalls := setupCachedTasksClient(t, map[string][]vikunjaResp{
		route: vikunjaOK(`{}`),
	})

	require.NoError(t, client.CreateRelation(context.Background(), 10, 2, "blocking"))
	assertVikunjaCalls(t, fake, []string{route})

	_, err := client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, int64(2), listCalls.Load())
}

func TestVikunjaClient_DeleteRelation_InvalidatesTasksCache(t *testing.T) {
	t.Parallel()

	const route = "DELETE /api/v1/tasks/10/relations/blocking/2"
	client, fake, _, listCalls := setupCachedTasksClient(t, map[string][]vikunjaResp{
		route: vikunjaOK(`{}`),
	})

	require.NoError(t, client.DeleteRelation(context.Background(), 10, 2, "blocking"))
	assertVikunjaCalls(t, fake, []string{route})

	_, err := client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, int64(2), listCalls.Load())
}

func TestVikunjaClient_CreateComment_InvalidatesTasksCache(t *testing.T) {
	t.Parallel()

	const route = "PUT /api/v1/tasks/10/comments"
	client, fake, _, listCalls := setupCachedTasksClient(t, map[string][]vikunjaResp{
		route: vikunjaOK(`{}`),
	})

	require.NoError(t, client.CreateComment(context.Background(), 10, "New comment"))
	assertVikunjaCalls(t, fake, []string{route})

	_, err := client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, int64(2), listCalls.Load())
}

func TestVikunjaClient_ListProjectTasks_DefaultCacheTTL(t *testing.T) {
	t.Parallel()

	var page1Calls atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("page") == "1" {
			n := page1Calls.Add(1)
			_, _ = w.Write(fmt.Appendf(nil, `[{"id":1,"title":"Fetch %d"}]`, n))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(ts.Close)

	clock := &testClock{now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	client := NewVikunjaClient(&config.Config{VikunjaURL: ts.URL}, ts.Client())
	client.now = clock.Now
	setTestToken(client, "dummy")

	first, err := client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, []config.VikunjaTask{{ID: 1, Title: "Fetch 1"}}, first)
	require.Equal(t, int64(1), page1Calls.Load())

	clock.Advance(59 * time.Second)
	second, err := client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, []config.VikunjaTask{{ID: 1, Title: "Fetch 1"}}, second)
	require.Equal(t, int64(1), page1Calls.Load(), "should serve cached tasks within 60s default TTL")

	// At exact 60s boundary, cache expires and refetches.
	clock.Advance(1 * time.Second)
	third, err := client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, []config.VikunjaTask{{ID: 1, Title: "Fetch 2"}}, third)
	require.Equal(t, int64(2), page1Calls.Load(), "should refetch after 60s default TTL expires")
}

func TestVikunjaClient_ListProjectTasks_CoalescesConcurrentMisses(t *testing.T) {
	t.Parallel()

	entered := make(chan struct{})
	release := make(chan struct{})
	var page1Calls atomic.Int64

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("page") == "1" {
			if page1Calls.Add(1) == 1 {
				close(entered)
				<-release
			}
			_, _ = w.Write([]byte(`[{"id":1,"title":"Shared"}]`))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(ts.Close)

	clock := &testClock{now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	client := NewVikunjaClient(&config.Config{VikunjaURL: ts.URL}, ts.Client())
	client.now = clock.Now
	setTestToken(client, "dummy")

	type result struct {
		tasks []config.VikunjaTask
		err   error
	}
	const callers = 8
	results := make(chan result, callers)

	// Start leader first so it holds the in-flight slot before waiters join.
	go func() {
		tasks, err := client.ListProjectTasks(context.Background(), 1)
		results <- result{tasks: tasks, err: err}
	}()
	<-entered

	for range callers - 1 {
		go func() {
			tasks, err := client.ListProjectTasks(context.Background(), 1)
			results <- result{tasks: tasks, err: err}
		}()
	}

	require.Eventually(t, func() bool {
		client.mu.Lock()
		defer client.mu.Unlock()
		return client.tasksInFlight[1] != nil
	}, time.Second, time.Millisecond)

	close(release)

	for i := range callers {
		res := <-results
		require.NoError(t, res.err, "caller %d", i)
		require.Equal(t, []config.VikunjaTask{{ID: 1, Title: "Shared"}}, res.tasks, "caller %d", i)
		res.tasks[0].Title = fmt.Sprintf("Mutated %d", i)
	}
	require.Equal(t, int64(1), page1Calls.Load(), "concurrent cold misses must share one upstream fetch")

	cached, err := client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, []config.VikunjaTask{{ID: 1, Title: "Shared"}}, cached)
	require.Equal(t, int64(1), page1Calls.Load())
}

func TestVikunjaClient_ListProjectTasks_CoalesceErrorSharedAndNotCached(t *testing.T) {
	t.Parallel()

	entered := make(chan struct{})
	release := make(chan struct{})
	var page1Calls atomic.Int64

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("page") == "1" {
			n := page1Calls.Add(1)
			if n == 1 {
				close(entered)
				<-release
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(vikunjaErrBody))
				return
			}
			_, _ = w.Write([]byte(`[{"id":1,"title":"Recovered"}]`))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(ts.Close)

	clock := &testClock{now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	client := NewVikunjaClient(&config.Config{VikunjaURL: ts.URL}, ts.Client())
	client.now = clock.Now
	setTestToken(client, "dummy")

	errCh := make(chan error, 2)
	go func() {
		_, err := client.ListProjectTasks(context.Background(), 1)
		errCh <- err
	}()
	<-entered

	go func() {
		_, err := client.ListProjectTasks(context.Background(), 1)
		errCh <- err
	}()

	close(release)
	require.ErrorContains(t, <-errCh, vikunjaErr500)
	require.ErrorContains(t, <-errCh, vikunjaErr500)
	require.Equal(t, int64(1), page1Calls.Load())

	tasks, err := client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, []config.VikunjaTask{{ID: 1, Title: "Recovered"}}, tasks)
	require.Equal(t, int64(2), page1Calls.Load())
}

func TestVikunjaClient_ListProjectTasks_CoalesceRespectsInvalidation(t *testing.T) {
	t.Parallel()

	enteredFirst := make(chan struct{})
	releaseFirst := make(chan struct{})
	enteredSecond := make(chan struct{})
	releaseSecond := make(chan struct{})
	var page1Calls atomic.Int64

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPut && r.URL.Path == "/api/v1/projects/1/tasks" {
			_, _ = w.Write([]byte(`{"id":2,"title":"New"}`))
			return
		}
		if r.URL.Query().Get("page") == "1" {
			n := page1Calls.Add(1)
			if n == 1 {
				close(enteredFirst)
				<-releaseFirst
				_, _ = w.Write([]byte(`[{"id":1,"title":"Stale"}]`))
				return
			}
			close(enteredSecond)
			<-releaseSecond
			_, _ = w.Write([]byte(`[{"id":1,"title":"Fresh"}]`))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(ts.Close)

	clock := &testClock{now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	client := NewVikunjaClient(&config.Config{VikunjaURL: ts.URL}, ts.Client())
	client.now = clock.Now
	setTestToken(client, "dummy")

	type result struct {
		tasks []config.VikunjaTask
		err   error
	}
	firstRes := make(chan result, 1)
	go func() {
		tasks, err := client.ListProjectTasks(context.Background(), 1)
		firstRes <- result{tasks: tasks, err: err}
	}()
	<-enteredFirst

	_, err := client.CreateTask(context.Background(), 1, "New", "Desc")
	require.NoError(t, err)

	secondRes := make(chan result, 1)
	go func() {
		tasks, listErr := client.ListProjectTasks(context.Background(), 1)
		secondRes <- result{tasks: tasks, err: listErr}
	}()
	<-enteredSecond

	close(releaseFirst)
	r1 := <-firstRes
	require.NoError(t, r1.err)
	require.Equal(t, []config.VikunjaTask{{ID: 1, Title: "Stale"}}, r1.tasks)

	close(releaseSecond)
	r2 := <-secondRes
	require.NoError(t, r2.err)
	require.Equal(t, []config.VikunjaTask{{ID: 1, Title: "Fresh"}}, r2.tasks)
	require.Equal(t, int64(2), page1Calls.Load())

	cached, err := client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, []config.VikunjaTask{{ID: 1, Title: "Fresh"}}, cached)
	require.Equal(t, int64(2), page1Calls.Load())
}

func TestVikunjaClient_ListProjectTasks_CoalesceWaiterContextCanceled(t *testing.T) {
	t.Parallel()

	entered := make(chan struct{})
	release := make(chan struct{})
	var page1Calls atomic.Int64

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("page") == "1" {
			if page1Calls.Add(1) == 1 {
				close(entered)
				<-release
			}
			_, _ = w.Write([]byte(`[{"id":1,"title":"Leader Result"}]`))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(ts.Close)

	clock := &testClock{now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	client := NewVikunjaClient(&config.Config{VikunjaURL: ts.URL}, ts.Client())
	client.now = clock.Now
	setTestToken(client, "dummy")

	leaderErr := make(chan error, 1)
	go func() {
		_, err := client.ListProjectTasks(context.Background(), 1)
		leaderErr <- err
	}()
	<-entered

	waiterCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := client.ListProjectTasks(waiterCtx, 1)
	require.ErrorIs(t, err, context.Canceled)

	close(release)
	require.NoError(t, <-leaderErr)
	require.Equal(t, int64(1), page1Calls.Load())

	cached, err := client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, []config.VikunjaTask{{ID: 1, Title: "Leader Result"}}, cached)
	require.Equal(t, int64(1), page1Calls.Load())
}

func TestVikunjaClient_ListProjectTasks_CoalesceLeaderContextCanceled(t *testing.T) {
	t.Parallel()

	entered := make(chan struct{})
	var page1Calls atomic.Int64

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("page") == "1" {
			if page1Calls.Add(1) == 1 {
				close(entered)
				<-r.Context().Done()
				return
			}
			_, _ = w.Write([]byte(`[{"id":1,"title":"Waiter Retry Result"}]`))
			return
		}
		_, _ = w.Write([]byte(`[]`))
	}))
	t.Cleanup(ts.Close)

	clock := &testClock{now: time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)}
	client := NewVikunjaClient(&config.Config{VikunjaURL: ts.URL}, ts.Client())
	client.now = clock.Now
	setTestToken(client, "dummy")

	leaderCtx, cancelLeader := context.WithCancel(context.Background())
	leaderErr := make(chan error, 1)
	go func() {
		_, err := client.ListProjectTasks(leaderCtx, 1)
		leaderErr <- err
	}()
	<-entered

	type result struct {
		tasks []config.VikunjaTask
		err   error
	}
	waiterRes := make(chan result, 1)
	go func() {
		tasks, err := client.ListProjectTasks(context.Background(), 1)
		waiterRes <- result{tasks: tasks, err: err}
	}()

	// Wait until the waiter is parked on the leader's flight before cancelling.
	// Using a short yield is avoided by cancelling after waiter goroutine enters;
	// whether waiter joins flight 1 and retries or starts flight 2, it must succeed.
	cancelLeader()
	require.ErrorIs(t, <-leaderErr, context.Canceled)

	res := <-waiterRes
	require.NoError(t, res.err)
	require.Equal(t, []config.VikunjaTask{{ID: 1, Title: "Waiter Retry Result"}}, res.tasks)
	require.Equal(t, int64(2), page1Calls.Load())

	cached, err := client.ListProjectTasks(context.Background(), 1)
	require.NoError(t, err)
	require.Equal(t, []config.VikunjaTask{{ID: 1, Title: "Waiter Retry Result"}}, cached)
	require.Equal(t, int64(2), page1Calls.Load())
}
