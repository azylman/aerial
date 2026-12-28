package server

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/trace"

	"github.com/azylman/aerial/pkg/httpkit"
	"github.com/azylman/aerial/pkg/httpkittest"
)

func TestStatusHandler_TasksAndAgents(t *testing.T) {
	mockServer := newStatusMockServer(t)
	defer mockServer.Close()

	tests := []statusTasksTestCase{
		{name: "ActiveTasks_Success", brainPath: "/brain/ok", wantCode: http.StatusOK, wantTasks: 2, wantConfiguredAgents: []string{"aerial", "agent-alpha"}},
		{
			name: "ActiveTasks_FilterAgent_Aerial", brainPath: "/brain/ok", target: "/api/status?agent=aerial",
			wantCode: http.StatusOK, wantTasks: 1, wantTaskID: "task-abc", wantConfiguredAgents: []string{"aerial", "agent-alpha"},
		},
		{
			name: "ActiveTasks_FilterAgent_Other", brainPath: "/brain/ok", target: "/api/status?agent=agent-alpha",
			wantCode: http.StatusOK, wantTasks: 1, wantTaskID: "task-def", wantConfiguredAgents: []string{"aerial", "agent-alpha"},
		},
		{
			name: "ActiveTasks_FilterAgent_All", brainPath: "/brain/ok", target: "/api/status?agent=all",
			wantCode: http.StatusOK, wantTasks: 2, wantConfiguredAgents: []string{"aerial", "agent-alpha"},
		},
		{
			name: "ActiveTasks_EmptyTasks_UpstreamSchedulesAndBuildsDiscovery", brainPath: "/brain/empty", haroPath: "/haro/ok", vanadisPath: "/vanadis/ok",
			useMux: true, wantCode: http.StatusOK, wantTasks: 0, wantConfiguredAgents: []string{"aerial", "agent-beta", "agent-gamma"},
		},
		{name: "ActiveTasks_Degraded", brainPath: "/brain/offline", wantCode: http.StatusOK, wantTasks: 0},
		{
			name: "EnrichedFields", yamlContent: "github_repos:\n  - \"example/aerial\"\n",
			wantCode: http.StatusOK,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runStatusTasksCase(t, tc, mockServer.URL)
		})
	}
}

func TestStatusHandler_ClusterAndDeploys(t *testing.T) {
	k8sAPI := newFakeK8sAPI(t)

	tests := []statusClusterTestCase{
		{name: "Basic_NoClusterStateFallback", wantCode: http.StatusOK, wantMinServices: 1, wantOngoingDeploy: "idle"},
		{name: "DegradedClusterStatus", k8sPath: "/degraded", wantCode: http.StatusOK, wantClusterStatus: "degraded"},
		{
			name: "PollerRunBuilding",
			pollerRuns: []GitHubRun{
				{
					ID:        999,
					HeadSHA:   "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
					Status:    "in_progress",
					CreatedAt: time.Now().UTC().Add(-2 * time.Minute),
					UpdatedAt: time.Now().UTC().Add(-1 * time.Minute),
				},
			},
			pollerJobs: map[int64][]GitHubJob{
				999: {{ID: 1, Name: "Build Dashboard", Status: "in_progress"}},
			},
			yamlContent:       "console: {}\n",
			wantCode:          http.StatusOK,
			wantDeploys:       1,
			wantOngoingDeploy: "building",
			wantIsDeploying:   true,
		},
		{name: "MethodNotAllowed", method: http.MethodPost, wantCode: http.StatusMethodNotAllowed},
		{name: "K8s_State_Success", k8sPath: "/ok", wantCode: http.StatusOK, wantServiceName: "k8s-brain"},
		{name: "K8s_Error_FallbackServices", k8sPath: "/dep500", wantCode: http.StatusOK, wantMinServices: 1},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runStatusClusterCase(t, tc, k8sAPI.URL)
		})
	}
}

func newStatusMockServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/brain/ok/tasks"):
			_, _ = w.Write([]byte(`{
				"status": "ok",
				"total": 2,
				"tasks": [
					{
						"id": "task-abc",
						"thread_id": "thread-123",
						"session_id": "session-456",
						"author_name": "UserA",
						"prompt": "Test execution prompt",
						"summary": "Test execution prompt summary",
						"status": "PROCESSING",
						"retry_count": 0,
						"trigger_type": "discord",
						"agent": "aerial",
						"created_at": "2026-08-30T12:00:00Z",
						"updated_at": "2026-08-30T12:00:10Z"
					},
					{
						"id": "task-def",
						"thread_id": "thread-124",
						"session_id": "session-457",
						"author_name": "UserB",
						"prompt": "Test execution prompt 2",
						"summary": "Test execution prompt summary 2",
						"status": "PROCESSING",
						"retry_count": 0,
						"trigger_type": "discord",
						"agent": "agent-alpha",
						"created_at": "2026-08-30T12:00:00Z",
						"updated_at": "2026-08-30T12:00:10Z"
					}
				]
			}`))
		case strings.HasPrefix(r.URL.Path, "/brain/empty/tasks"):
			_, _ = w.Write([]byte(`{
				"status": "ok",
				"total": 0,
				"tasks": []
			}`))
		case strings.HasPrefix(r.URL.Path, "/haro/ok/schedules"):
			_ = json.NewEncoder(w).Encode(SchedulesAPIResponse{
				Status: "ok",
				Crons: []CronSchedule{
					{ID: "cron-1", Agent: "agent-beta"},
				},
				OneShots: []OneShotSchedule{},
			})
		case strings.HasPrefix(r.URL.Path, "/vanadis/ok/builds"):
			_ = json.NewEncoder(w).Encode(BuildsAPIResponse{
				Status: "ok",
				Builds: []VanadisBuildDTO{
					{ID: "b-1", Agent: "agent-gamma"},
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
}

type statusTasksTestCase struct {
	name                 string
	brainPath            string
	haroPath             string
	vanadisPath          string
	target               string
	useMux               bool
	yamlContent          string
	wantCode             int
	wantTasks            int
	wantTaskID           string
	wantConfiguredAgents []string
}

type statusClusterTestCase struct {
	name              string
	method            string
	k8sPath           string
	pollerRuns        []GitHubRun
	pollerJobs        map[int64][]GitHubJob
	yamlContent       string
	wantCode          int
	wantClusterStatus string
	wantOngoingDeploy string
	wantIsDeploying   bool
	wantDeploys       int
	wantMinServices   int
	wantServiceName   string
}

func statusMockURL(mockServerURL, path string) string {
	if path == "" {
		return ""
	}
	return mockServerURL + path
}

func runStatusTasksCase(t *testing.T, tc statusTasksTestCase, mockServerURL string) {
	t.Helper()
	cfgFile := ""
	if tc.yamlContent != "" {
		cfgFile = filepath.Join(t.TempDir(), "config.yaml")
		require.NoError(t, os.WriteFile(cfgFile, []byte(tc.yamlContent), 0o644))
	}

	brainURL := statusMockURL(mockServerURL, tc.brainPath)
	haroURL := statusMockURL(mockServerURL, tc.haroPath)
	vanadisURL := statusMockURL(mockServerURL, tc.vanadisPath)

	discoveredAgentsCache.reset()

	var h http.Handler
	if tc.useMux {
		cfg := ConsoleConfig{
			Port:       "8080",
			BrainURL:   brainURL,
			ConfigPath: cfgFile,
			GitCommit:  "testcommit",
			HaroURL:    haroURL,
			VanadisURL: vanadisURL,
			TokenPath:  testSATokenPath,
		}
		h = SetupConsoleMux(cfg, nil)
	} else {
		h = statusHandler(testClients, brainURL, "testcommit", "", haroURL, vanadisURL)
	}

	target := tc.target
	if target == "" {
		target = "/api/status"
	}
	req := httptest.NewRequest(http.MethodGet, target, http.NoBody)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	require.Equal(t, tc.wantCode, rr.Code, "status")
	if tc.wantCode != http.StatusOK {
		return
	}

	var resp ClusterResponse
	require.NoError(t, json.NewDecoder(rr.Body).Decode(&resp), "failed to decode response")

	assertTasksResponse(t, tc, resp)
}

func assertTasksResponse(t *testing.T, tc statusTasksTestCase, resp ClusterResponse) {
	t.Helper()
	if len(tc.wantConfiguredAgents) > 0 {
		require.Len(t, resp.ConfiguredAgents, len(tc.wantConfiguredAgents))
		for i, a := range tc.wantConfiguredAgents {
			assert.Equal(t, a, resp.ConfiguredAgents[i], "configured agent %d", i)
		}
	}
	require.NotNil(t, resp.ActiveTasks, "expected non-nil ActiveTasks, got null")
	require.Equal(t, tc.wantTasks, resp.ActiveTasksCount, "active tasks count: %+v", resp.ActiveTasks)
	require.Len(t, resp.ActiveTasks, tc.wantTasks)
	if len(resp.ActiveTasks) == 0 {
		return
	}
	task := resp.ActiveTasks[0]
	expectedID := "task-abc"
	if tc.wantTaskID != "" {
		expectedID = tc.wantTaskID
	}
	assert.Equal(t, expectedID, task.ID, "task ID")
	assert.Equal(t, "discord", task.TriggerType, "task TriggerType")
	assert.Equal(t, "PROCESSING", task.Status, "task Status")
}

func runStatusClusterCase(t *testing.T, tc statusClusterTestCase, k8sURL string) {
	t.Helper()
	if tc.pollerRuns != nil {
		oldPoller := globalGHPoller
		defer func() { globalGHPoller = oldPoller }()
		globalGHPoller = &GitHubPoller{
			cachedRuns: tc.pollerRuns,
			cachedJobs: tc.pollerJobs,
		}
	}

	if tc.yamlContent != "" {
		require.NoError(t, os.WriteFile(filepath.Join(t.TempDir(), "config.yaml"), []byte(tc.yamlContent), 0o644))
	}

	kubeAPIServer := statusMockURL(k8sURL, tc.k8sPath)
	k8sStateCache.reset()
	discoveredAgentsCache.reset()

	h := statusHandler(testClients, "", "testcommit", kubeAPIServer, "", "")

	method := tc.method
	if method == "" {
		method = http.MethodGet
	}
	req := httptest.NewRequest(method, "/api/status", http.NoBody)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	require.Equal(t, tc.wantCode, rr.Code, "status")
	if tc.wantCode != http.StatusOK {
		return
	}

	var resp ClusterResponse
	require.NoError(t, json.NewDecoder(rr.Body).Decode(&resp), "failed to decode response")

	assertClusterResponse(t, tc, resp)
}

func TestStatusHandler_ResolvesClusterAndTasksConcurrently(t *testing.T) {
	k8sStateCache.reset()
	discoveredAgentsCache.reset()

	k8sEntered := make(chan struct{})
	brainEntered := make(chan struct{})

	k8sSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case k8sDeploymentsPath:
			close(k8sEntered)
			select {
			case <-brainEntered:
			case <-r.Context().Done():
				http.Error(w, "timed out waiting for brain", http.StatusGatewayTimeout)
				return
			}
			_, _ = w.Write([]byte(deps(dep("k8s-parallel", 1, 1, 1))))
		case k8sPodsPath:
			_, _ = w.Write([]byte(pods(pod("k8s-parallel-0", "app.kubernetes.io/name=k8s-parallel", "Running", "", time.Time{}))))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(k8sSrv.Close)

	brainSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tasks" {
			http.NotFound(w, r)
			return
		}
		close(brainEntered)
		select {
		case <-k8sEntered:
		case <-r.Context().Done():
			http.Error(w, "timed out waiting for k8s", http.StatusGatewayTimeout)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","total":1,"tasks":[{"id":"task-parallel","status":"PROCESSING","agent":"aerial","trigger_type":"discord","created_at":"2026-08-30T12:00:00Z","updated_at":"2026-08-30T12:00:10Z"}]}`))
	}))
	t.Cleanup(brainSrv.Close)

	h := statusHandler(testClients, brainSrv.URL, "testcommit", k8sSrv.URL, "", "")
	req := httptest.NewRequest(http.MethodGet, "/api/status", http.NoBody)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)

	require.Equal(t, http.StatusOK, rr.Code)
	var resp ClusterResponse
	require.NoError(t, json.NewDecoder(rr.Body).Decode(&resp))
	require.Len(t, resp.Services, 1)
	assert.Equal(t, "k8s-parallel", resp.Services[0].Name)
	require.Len(t, resp.ActiveTasks, 1)
	assert.Equal(t, "task-parallel", resp.ActiveTasks[0].ID)
}

func assertClusterResponse(t *testing.T, tc statusClusterTestCase, resp ClusterResponse) {
	t.Helper()
	if tc.wantClusterStatus != "" {
		assert.Equal(t, tc.wantClusterStatus, resp.ClusterStatus, "ClusterStatus")
	}
	if tc.wantOngoingDeploy != "" {
		assert.Equal(t, tc.wantOngoingDeploy, resp.OngoingDeploy, "OngoingDeploy")
	}
	assert.Equal(t, tc.wantIsDeploying, resp.IsDeploying, "IsDeploying")
	if tc.wantDeploys > 0 {
		require.Len(t, resp.Deployments, tc.wantDeploys)
		stages := map[string]string{}
		for _, d := range resp.Deployments {
			stages[d.Commit] = d.Stage
		}
		assert.Equal(t, "building", stages["bbbbbbb"], "commit bbbbbbb stage")
	}
	if tc.wantMinServices > 0 {
		assert.GreaterOrEqual(t, len(resp.Services), tc.wantMinServices, "services count")
	}
	for _, svc := range resp.Services {
		assert.GreaterOrEqual(t, svc.UptimeSeconds, int64(0), "service %s has negative uptime", svc.Name)
	}
	if tc.wantServiceName != "" {
		found := slices.ContainsFunc(resp.Services, func(s ServiceStatus) bool { return s.Name == tc.wantServiceName })
		assert.True(t, found, "expected service %q, got services: %+v", tc.wantServiceName, resp.Services)
	}
}

func TestResolveStaticDir(t *testing.T) {
	tempDirWithIndex := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(tempDirWithIndex, "index.html"), []byte("ok"), 0o644), "failed to create test index.html")

	tempDirWithoutIndex := t.TempDir()

	tests := []struct {
		name       string
		candidates []string
		wantDir    string
	}{
		{name: "default_candidates_fallback_to_static", wantDir: "static"},
		{name: "custom_dir_with_index", candidates: []string{tempDirWithIndex}, wantDir: tempDirWithIndex},
		{name: "first_missing_second_exists", candidates: []string{tempDirWithoutIndex, tempDirWithIndex}, wantDir: tempDirWithIndex},
		{name: "none_matching_fallback_to_static", candidates: []string{tempDirWithoutIndex, "/nonexistent/static/dir"}, wantDir: "static"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := resolveStaticDir(tc.candidates...)
			assert.Equal(t, tc.wantDir, got, "resolveStaticDir(%v)", tc.candidates)
		})
	}
}

func TestConsoleServerLifecycle(t *testing.T) {
	// 1. Bad port errors
	errBadPort := RunConsoleServer(context.Background(), ConsoleConfig{Port: "bad-port-string"})
	assert.Error(t, errBadPort, "expected error on bad port in RunConsoleServer")

	errFatal := RunConsoleServer(context.Background(), ConsoleConfig{Port: "-1"})
	assert.Error(t, errFatal, "expected fatal error on invalid port -1")

	// 2. Successful server startup with TCP probe and graceful shutdown via cancellation
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err, "listen failed")
	addr, ok := l.Addr().(*net.TCPAddr)
	require.True(t, ok, "listener address is %T, want *net.TCPAddr", l.Addr())
	port := strconv.Itoa(addr.Port)
	_ = l.Close()

	ghMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(GitHubRunsResponse{})
	}))
	defer ghMock.Close()

	cfg := ConsoleConfig{
		Port:      port,
		BrainURL:  downServerURL(t),
		GHRepos:   []string{"example/alpha"},
		GHToken:   "dummy",
		GitCommit: "testsha",
		TokenPath: testSATokenPath,
	}

	sighupReady := make(chan chan<- os.Signal, 1)
	origSighupNotify := sighupNotifyFn
	sighupNotifyFn = func(c chan<- os.Signal) {
		sighupReady <- c
	}
	defer func() { sighupNotifyFn = origSighupNotify }()

	t.Cleanup(func() {
		globalGHPoller = nil
	})

	done := make(chan error, 1)
	go func() {
		done <- runConsoleServer(ctx, cfg, ghMock.URL)
	}()

	probeAddr := "127.0.0.1:" + port
	deadline := time.Now().Add(2 * time.Second)
	started := false
	for time.Now().Before(deadline) {
		conn, dialErr := net.DialTimeout("tcp", probeAddr, 15*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			started = true
			break
		}
		runtime.Gosched()
	}
	require.True(t, started, "server failed to start on %s within deadline", probeAddr)

	// Send SIGHUP via injected signal channel to exercise static asset reload
	capturedSighup := <-sighupReady
	capturedSighup <- syscall.SIGHUP

	// Verify server remains responsive after SIGHUP
	resp, err := http.Get("http://" + probeAddr + "/health")
	if assert.NoError(t, err, "server health check failed after SIGHUP") {
		_ = resp.Body.Close()
		assert.Equal(t, http.StatusOK, resp.StatusCode, "status after SIGHUP")
	}

	cancel()

	select {
	case err := <-done:
		assert.NoError(t, err, "RunConsoleServer returned error")
	case <-time.After(2 * time.Second):
		require.FailNow(t, "RunConsoleServer did not shut down in time")
	}
}

func TestFetchActiveTasksFromBrain_Extended(t *testing.T) {
	tests := []struct {
		name        string
		brainURL    string
		statusCode  int
		body        string
		wantTasks   int
		wantSummary string
		wantPrompt  string
		wantErr     bool
	}{
		{name: "EmptyURL"},
		{name: "HTTP500_Error", brainURL: "http://brain", statusCode: http.StatusInternalServerError, body: "error", wantErr: true},
		{name: "BadJSON_Error", brainURL: "http://brain", statusCode: http.StatusOK, body: "bad json", wantErr: true},
		{
			name:        "SummaryFallbackToPrompt",
			brainURL:    "http://brain",
			statusCode:  http.StatusOK,
			body:        `{"status":"ok","total":1,"tasks":[{"id":"t1","status":"PENDING","prompt":"do something","summary":"","created_at":"2026-08-30T12:00:00Z"}]}`,
			wantTasks:   1,
			wantSummary: "do something",
			wantPrompt:  "do something",
		},
		{
			name:        "PromptTruncationExceeds500Runes",
			brainURL:    "http://brain",
			statusCode:  http.StatusOK,
			body:        fmt.Sprintf(`{"status":"ok","total":1,"tasks":[{"id":"t2","status":"PENDING","prompt":%q,"summary":"explicit summary","created_at":"2026-08-30T12:00:00Z"}]}`, strings.Repeat("A", 600)),
			wantTasks:   1,
			wantSummary: "explicit summary",
			wantPrompt:  strings.Repeat("A", 500) + "...",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			client := testClients.brain
			if tc.statusCode != 0 || tc.body != "" {
				client = &http.Client{
					Transport: &roundTripperFunc{
						fn: func(req *http.Request) (*http.Response, error) {
							return &http.Response{
								StatusCode: tc.statusCode,
								Body:       io.NopCloser(strings.NewReader(tc.body)),
								Header:     make(http.Header),
							}, nil
						},
					},
				}
			}
			tasks, err := fetchActiveTasksFromBrain(context.Background(), client, tc.brainURL)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err, "unexpected error")
			assert.Len(t, tasks, tc.wantTasks)
			if tc.wantSummary != "" && assert.NotEmpty(t, tasks) {
				assert.Equal(t, tc.wantSummary, tasks[0].Summary, "expected task summary to fallback to prompt")
			}
			if tc.wantPrompt != "" && assert.NotEmpty(t, tasks) {
				assert.Equal(t, tc.wantPrompt, tasks[0].Prompt, "task prompt")
			}
		})
	}
}

type roundTripperFunc struct {
	fn func(req *http.Request) (*http.Response, error)
}

func (r *roundTripperFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return r.fn(req)
}

// trackedBody is a response body that records how much was left unread and whether it was closed.
type trackedBody struct {
	r        *strings.Reader
	readErr  error
	closeErr error
	closed   bool
}

func newTrackedBody(content string, readErr, closeErr error) *trackedBody {
	return &trackedBody{r: strings.NewReader(content), readErr: readErr, closeErr: closeErr}
}

func (b *trackedBody) Read(p []byte) (int, error) {
	if b.readErr != nil {
		return 0, b.readErr
	}
	return b.r.Read(p)
}

func (b *trackedBody) Close() error {
	b.closed = true
	return b.closeErr
}

func TestDrainAndClose(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		body          *trackedBody
		wantRemaining int
	}{
		{name: "small body fully drained and closed", body: newTrackedBody("clean body content", nil, nil), wantRemaining: 0},
		{name: "drain stops at 32KiB limit", body: newTrackedBody(strings.Repeat("x", 40000), nil, nil), wantRemaining: 7232},
		{name: "read error still closes body", body: newTrackedBody("unread", errors.New("simulated copy read error"), nil), wantRemaining: 6},
		{name: "close error after full drain", body: newTrackedBody("hello", nil, errors.New("simulated close error")), wantRemaining: 0},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			drainAndClose(tc.body, tc.name)
			assert.Equal(t, tc.wantRemaining, tc.body.r.Len(), "unread bytes after drainAndClose")
			assert.True(t, tc.body.closed, "drainAndClose did not close the body")
		})
	}
}

func TestWriteJSON(t *testing.T) {
	tests := []struct {
		name           string
		acceptEncoding string
		status         int
		data           any
		wantCode       int
		wantType       string
		wantEncoding   string
		wantBody       string
	}{
		{name: "plain JSON keeps caller status", status: http.StatusCreated, data: map[string]string{"status": "ok"}, wantCode: http.StatusCreated, wantType: "application/json", wantBody: `{"status":"ok"}`},
		{name: "marshal error returns 500", status: http.StatusOK, data: make(chan int), wantCode: http.StatusInternalServerError, wantType: "text/plain; charset=utf-8", wantBody: `{"error":"Internal error"}` + "\n"},
		{name: "gzip when accepted", acceptEncoding: "gzip, deflate", status: http.StatusOK, data: map[string]string{"status": "ok"}, wantCode: http.StatusOK, wantType: "application/json", wantEncoding: "gzip", wantBody: `{"status":"ok"}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/builds", http.NoBody)
			req.Header.Set("Accept-Encoding", tc.acceptEncoding)
			rr := httptest.NewRecorder()
			writeJSON(rr, req, tc.status, tc.data)
			assert.Equal(t, tc.wantCode, rr.Code, "code")
			assert.Equal(t, tc.wantType, rr.Header().Get("Content-Type"), "Content-Type")
			require.Equal(t, tc.wantEncoding, rr.Header().Get("Content-Encoding"), "Content-Encoding")
			var body io.Reader = rr.Body
			if tc.wantEncoding == "gzip" {
				gz, err := gzip.NewReader(rr.Body)
				require.NoError(t, err, "gzip.NewReader")
				defer gz.Close()
				body = gz
			}
			got, err := io.ReadAll(body)
			assert.NoError(t, err, "read body")
			assert.Equal(t, tc.wantBody, string(got), "body")
		})
	}
}

// assertTraceparentTrace fails unless traceparent is a W3C header carrying traceID.
func assertTraceparentTrace(t *testing.T, traceparent, traceID string) {
	t.Helper()
	parts := strings.Split(traceparent, "-")
	if assert.Len(t, parts, 4, "upstream traceparent = %q", traceparent) {
		assert.Equal(t, traceID, parts[1], "upstream traceparent = %q trace", traceparent)
	}
}

func TestSetupConsoleMux_Tracing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		target   string
		traceID  string
		wantSpan string
	}{
		{name: "facts proxy via brain client", target: "/api/facts", traceID: "11111111111111111111111111111111", wantSpan: "GET /api/facts"},
		{name: "entity graph proxy via brain client", target: "/api/entities/graph", traceID: "44444444444444444444444444444444", wantSpan: "GET /api/entities/graph"},
		{name: "builds proxy via vanadis client", target: "/console/api/builds", traceID: "22222222222222222222222222222222", wantSpan: "GET /console/api/builds"},
		{name: "docket proxy via docket client", target: "/api/docket/tasks", traceID: "33333333333333333333333333333333", wantSpan: "GET /api/docket/tasks"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			upstreamTraceparent := make(chan string, 4)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				upstreamTraceparent <- r.Header.Get("Traceparent")
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{}`))
			}))
			t.Cleanup(upstream.Close)
			cfg := ConsoleConfig{BrainURL: upstream.URL, MemoryURL: upstream.URL, VanadisURL: upstream.URL, DocketURL: upstream.URL, TokenPath: testSATokenPath}
			req := httptest.NewRequest(http.MethodGet, tc.target, http.NoBody)
			req.Header.Set("Traceparent", "00-"+tc.traceID+"-00f067aa0ba902b7-01")
			SetupConsoleMux(cfg, nil).ServeHTTP(httptest.NewRecorder(), req)

			select {
			case got := <-upstreamTraceparent:
				assertTraceparentTrace(t, got, tc.traceID)
			default:
				require.FailNow(t, "handler made no upstream call")
			}
			var server trace.SpanKind
			for _, s := range spanRecorder.Ended() {
				if s.SpanContext().TraceID().String() == tc.traceID && s.Name() == tc.wantSpan {
					server = s.SpanKind()
				}
			}
			assert.Equal(t, trace.SpanKindServer, server, "no server span %q in trace %s", tc.wantSpan, tc.traceID)
		})
	}
}

// doStaticRoutingRequest sends method (GET when empty) to url and returns the status code,
// headers and fully read body.
func doStaticRoutingRequest(t *testing.T, client *http.Client, method, url string) (int, http.Header, []byte) {
	t.Helper()
	if method == "" {
		method = http.MethodGet
	}
	req, err := http.NewRequest(method, url, http.NoBody)
	require.NoError(t, err, "NewRequest failed")
	resp, err := client.Do(req)
	require.NoError(t, err, "%s %s failed", method, url)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err, "read body failed")
	return resp.StatusCode, resp.Header, body
}

func TestSetupConsoleMux_StaticRouting(t *testing.T) {
	reg, err := NewAssetRegistry(fstest.MapFS{
		"index.html":          {Data: []byte(`<div id="root"></div>`)},
		"assets/index-Zz9.js": {Data: []byte(`export{}`)},
	})
	require.NoError(t, err, "NewAssetRegistry failed")
	ts := httptest.NewServer(SetupConsoleMux(ConsoleConfig{TokenPath: testSATokenPath}, reg))
	defer ts.Close()
	client := ts.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	tests := []struct {
		name           string
		method         string
		path           string
		wantCode       int
		wantLocation   string
		wantCache      string
		wantBodySubstr string
		wantHeaders    map[string]string
	}{
		{name: "console_shell", path: "/console/", wantCode: http.StatusOK, wantCache: "no-cache, must-revalidate", wantBodySubstr: `<div id="root"></div>`},
		{name: "root_shell", path: "/", wantCode: http.StatusOK, wantCache: "no-cache, must-revalidate", wantBodySubstr: `<div id="root"></div>`},
		{name: "console_deep_link_shell", path: "/console/schedules", wantCode: http.StatusOK, wantCache: "no-cache, must-revalidate", wantBodySubstr: `<div id="root"></div>`},
		{name: "console_hashed_asset", path: "/console/assets/index-Zz9.js", wantCode: http.StatusOK, wantCache: "public, max-age=31536000, immutable", wantBodySubstr: `export{}`},
		{name: "root_hashed_asset", path: "/assets/index-Zz9.js", wantCode: http.StatusOK, wantCache: "public, max-age=31536000, immutable", wantBodySubstr: `export{}`},
		{name: "nextgen_route_not_legacy", path: "/console/nextgen", wantCode: http.StatusOK, wantCache: "no-cache, must-revalidate", wantBodySubstr: `<div id="root"></div>`},
		{name: "api_routes_still_win", path: "/console/health", wantCode: http.StatusOK, wantBodySubstr: "OK"},
		{name: "root_health", path: "/health", wantCode: http.StatusOK, wantBodySubstr: "OK"},
		{name: "health_rejects_post", method: http.MethodPost, path: "/console/health", wantCode: http.StatusMethodNotAllowed, wantBodySubstr: "Method Not Allowed"},
		{name: "security_headers", path: "/console/", wantCode: http.StatusOK, wantHeaders: map[string]string{"X-Content-Type-Options": "nosniff", "X-Frame-Options": "DENY", "X-XSS-Protection": "1; mode=block"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			status, header, body := doStaticRoutingRequest(t, client, tc.method, ts.URL+tc.path)
			require.Equal(t, tc.wantCode, status, "GET %s status", tc.path)
			assert.Equal(t, tc.wantLocation, header.Get("Location"), "Location")
			if tc.wantCache != "" {
				assert.Equal(t, tc.wantCache, header.Get("Cache-Control"), "Cache-Control")
			}
			assert.Contains(t, string(body), tc.wantBodySubstr, "body")
			for k, v := range tc.wantHeaders {
				assert.Equal(t, v, header.Get(k), "header %s", k)
			}
		})
	}
}

func TestCoverageFlushEndpoint(t *testing.T) {
	httpkittest.StubCoverageWriters(t, nil, nil)
	h := SetupConsoleMux(ConsoleConfig{TokenPath: testSATokenPath}, nil)

	tests := []struct {
		name string
		path string
	}{
		{"root flush route wired", "/debug/coverage/flush"},
		{"console flush route wired", "/console/debug/coverage/flush"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, tc.path, http.NoBody))
			assert.Equal(t, http.StatusOK, rr.Code, "GET %s status", tc.path)
			assert.Equal(t, "application/x-tar", rr.Header().Get("Content-Type"), "GET %s Content-Type", tc.path)
		})
	}
}

func TestCachedDiscoveredAgents_TableDriven(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name      string
		initial   []string
		queryTime time.Time
		wantHit   bool
		wantCount int
	}{
		{name: "empty cache misses", queryTime: now},
		{name: "fresh cache hits", initial: []string{"aerial", "agent-alpha"}, queryTime: now.Add(10 * time.Second), wantHit: true, wantCount: 2},
		{name: "expired cache misses", initial: []string{"aerial", "agent-alpha"}, queryTime: now.Add(31 * time.Second)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			c := &cachedDiscoveredAgents{ttl: 30 * time.Second}
			if len(tc.initial) > 0 {
				c.set(tc.initial, now)
			}
			got, ok := c.get(tc.queryTime)
			require.Equal(t, tc.wantHit, ok, "c.get() ok")
			require.Len(t, got, tc.wantCount, "c.get() len")
		})
	}
}

func (c *cachedDiscoveredAgents) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.agents = nil
	c.fetchedAt = time.Time{}
}

func TestFetchUpstreamDiscoveredAgents_TableDriven(t *testing.T) {
	t.Parallel()
	mockServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/schedules":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(SchedulesAPIResponse{
				Crons:    []CronSchedule{{ID: "c1", Agent: "agent-haro"}},
				OneShots: []OneShotSchedule{{ID: "o1", Agent: "agent-oneshot"}},
			})
		case "/builds":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(BuildsAPIResponse{
				Builds: []VanadisBuildDTO{{ID: "b1", Agent: "agent-vanadis"}},
			})
		case "/error/schedules", "/error/builds":
			w.WriteHeader(http.StatusInternalServerError)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(mockServer.Close)

	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name       string
		haroURL    string
		vanadisURL string
		wantCount  int
		wantAgents []string
	}{
		{name: "empty urls return empty"},
		{name: "haro only discovers schedule agents", haroURL: mockServer.URL, wantCount: 2, wantAgents: []string{"agent-haro", "agent-oneshot"}},
		{name: "vanadis only discovers build agents", vanadisURL: mockServer.URL, wantCount: 1, wantAgents: []string{"agent-vanadis"}},
		{
			name:       "both upstream urls query concurrently",
			haroURL:    mockServer.URL,
			vanadisURL: mockServer.URL,
			wantCount:  3,
			wantAgents: []string{"agent-haro", "agent-oneshot", "agent-vanadis"},
		},
		{name: "upstream errors return empty gracefully", haroURL: mockServer.URL + "/error", vanadisURL: mockServer.URL + "/error"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cache := &cachedDiscoveredAgents{ttl: 30 * time.Second}
			got := fetchUpstreamDiscoveredAgentsWithCache(context.Background(), testClients, cache, tc.haroURL, tc.vanadisURL, now)
			require.Len(t, got, tc.wantCount)
			for _, want := range tc.wantAgents {
				assert.Contains(t, got, want, "agent results")
			}

			if tc.wantCount > 0 {
				cachedGot := fetchUpstreamDiscoveredAgentsWithCache(context.Background(), testClients, cache, "http://invalid-server-that-should-not-be-called:9999", "http://invalid-server-that-should-not-be-called:9999", now.Add(5*time.Second))
				require.Len(t, cachedGot, tc.wantCount, "cached call count")
			}
		})
	}
}

func TestDiscoverConfiguredAgents_TableDriven(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	discoveredAgentsCache.reset()
	tests := []struct {
		name       string
		tasks      []ActiveTaskStatus
		haroURL    string
		vanadisURL string
		want       []string
	}{
		{
			name:  "tasks with agents discovered",
			tasks: []ActiveTaskStatus{{ID: "t1", Agent: "agent-alpha"}, {ID: "t2", Agent: "agent-beta"}},
			want:  []string{"aerial", "agent-alpha", "agent-beta"},
		},
		{
			name:  "empty tasks discovers aerial",
			tasks: nil,
			want:  []string{"aerial"},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := discoverConfiguredAgents(context.Background(), testClients, tc.tasks, tc.haroURL, tc.vanadisURL, now)
			require.Len(t, got, len(tc.want))
			for i := range got {
				assert.Equal(t, tc.want[i], got[i], "discoverConfiguredAgents()[%d]", i)
			}
		})
	}
}

func newEriTasksServer(t *testing.T, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tasks" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func downServerURL(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	u := srv.URL
	srv.Close()
	return u
}

func TestFetchActiveTasksFromAgents_TableDriven(t *testing.T) {
	t.Parallel()
	healthy := newEriTasksServer(t, `{"status":"ok","total":2,"tasks":[{"id":"m1","status":"PROCESSING"},{"id":"m2","status":"PENDING","agent":"agent-alpha"}]}`)
	other := newEriTasksServer(t, `{"status":"ok","total":1,"tasks":[{"id":"s1","status":"PROCESSING"}]}`)
	down := downServerURL(t)
	broken := newEriTasksServer(t, `not json`)

	tests := []struct {
		name      string
		targets   []AgentBrainTarget
		wantIDs   []string
		wantAgent []string
	}{
		{
			name:      "healthy rows stamped, down agent dropped",
			targets:   []AgentBrainTarget{{Agent: "agent-alpha", URL: healthy}, {Agent: "agent-beta", URL: down}},
			wantIDs:   []string{"m1", "m2"},
			wantAgent: []string{"agent-alpha", "agent-alpha"},
		},
		{
			name:      "merge preserves target order",
			targets:   []AgentBrainTarget{{Agent: "agent-beta", URL: other}, {Agent: "agent-alpha", URL: healthy}},
			wantIDs:   []string{"s1", "m1", "m2"},
			wantAgent: []string{"agent-beta", "agent-alpha", "agent-alpha"},
		},
		{
			name:      "undecodable body dropped",
			targets:   []AgentBrainTarget{{Agent: "agent-beta", URL: broken}, {Agent: "agent-alpha", URL: healthy}},
			wantIDs:   []string{"m1", "m2"},
			wantAgent: []string{"agent-alpha", "agent-alpha"},
		},
		{name: "all down yields empty list", targets: []AgentBrainTarget{{Agent: "agent-beta", URL: down}}, wantIDs: []string{}, wantAgent: []string{}},
		{name: "no targets", targets: nil, wantIDs: []string{}, wantAgent: []string{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := fetchActiveTasksFromAgents(context.Background(), testClients.brain, tc.targets)
			require.NotNil(t, got, "expected non-nil slice")
			ids := make([]string, 0, len(got))
			agents := make([]string, 0, len(got))
			for _, task := range got {
				ids = append(ids, task.ID)
				agents = append(agents, task.Agent)
			}
			assert.Equal(t, tc.wantIDs, ids, "ids")
			assert.Equal(t, tc.wantAgent, agents, "agents")
		})
	}
}

func TestSetupConsoleMux_CSPHeadersAndReportSink(t *testing.T) {
	t.Parallel()

	reg, err := NewAssetRegistry(fstest.MapFS{
		"index.html": {Data: []byte(`<div id="root"></div>`)},
	})
	require.NoError(t, err, "NewAssetRegistry failed")
	h := SetupConsoleMux(ConsoleConfig{TokenPath: testSATokenPath}, reg)

	headerCases := []struct {
		name string
		path string
	}{
		{name: "root_health", path: "/health"},
		{name: "console_shell", path: "/console/"},
	}
	for _, tc := range headerCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, tc.path, http.NoBody))
			require.Equal(t, http.StatusOK, rr.Code)
			assert.Equal(t, httpkit.DefaultReportOnlyCSP, rr.Header().Get("Content-Security-Policy-Report-Only"))
			assert.Equal(t, httpkit.DefaultReportingEndpoints, rr.Header().Get("Reporting-Endpoints"))
			assert.Empty(t, rr.Header().Get("Content-Security-Policy"))
		})
	}

	sinkCases := []struct {
		name        string
		method      string
		path        string
		contentType string
		body        string
		wantCode    int
	}{
		{
			name:        "root_post_valid_legacy_report",
			method:      http.MethodPost,
			path:        "/_csp-report",
			contentType: "application/csp-report",
			body:        `{"csp-report":{"document-uri":"https://aerial.lan/console/","blocked-uri":"https://evil.example/x.js","violated-directive":"script-src"}}`,
			wantCode:    http.StatusNoContent,
		},
		{
			name:        "console_prefixed_post_valid_reporting_api",
			method:      http.MethodPost,
			path:        "/console/_csp-report",
			contentType: "application/reports+json",
			body:        `[{"type":"csp-violation","url":"https://aerial.lan/console/","body":{"documentURL":"https://aerial.lan/console/","blockedURL":"https://evil.example/x.js","effectiveDirective":"script-src"}}]`,
			wantCode:    http.StatusNoContent,
		},
		{
			name:     "root_get_rejected",
			method:   http.MethodGet,
			path:     "/_csp-report",
			wantCode: http.StatusMethodNotAllowed,
		},
		{
			name:     "console_prefixed_get_rejected",
			method:   http.MethodGet,
			path:     "/console/_csp-report",
			wantCode: http.StatusMethodNotAllowed,
		},
	}
	for _, tc := range sinkCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
			if tc.contentType != "" {
				req.Header.Set("Content-Type", tc.contentType)
			}
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)
			assert.Equal(t, tc.wantCode, rr.Code)
		})
	}
}

func TestRunConsoleServer_StartsAndStopsK8sWarmer(t *testing.T) {
	useTestK8sClient(t)
	k8sStateCache = newK8sClusterStateCache(nil)

	k8sSrv, depCalls := newCountingFakeK8sServer(t, "k8s-warm")

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err, "listen failed")
	addr, ok := l.Addr().(*net.TCPAddr)
	require.True(t, ok, "listener address is %T, want *net.TCPAddr", l.Addr())
	port := strconv.Itoa(addr.Port)
	_ = l.Close()

	origSighupNotify := sighupNotifyFn
	sighupNotifyFn = func(chan<- os.Signal) {}
	t.Cleanup(func() { sighupNotifyFn = origSighupNotify })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg := ConsoleConfig{
		Port:          port,
		KubeAPIServer: k8sSrv.URL,
		GitCommit:     "warmsha",
		TokenPath:     testSATokenPath,
	}

	done := make(chan error, 1)
	go func() {
		done <- runConsoleServer(ctx, cfg, "")
	}()

	require.Eventually(t, func() bool {
		k8sStateCache.mu.Lock()
		_, warmed := k8sStateCache.entries[k8sSrv.URL]
		k8sStateCache.mu.Unlock()
		return warmed
	}, 2*time.Second, 5*time.Millisecond, "expected background K8s warmer to populate cache on startup")
	assert.Equal(t, int32(1), depCalls.Load())

	probeAddr := "127.0.0.1:" + port
	require.Eventually(t, func() bool {
		conn, dialErr := net.DialTimeout("tcp", probeAddr, 15*time.Millisecond)
		if dialErr == nil {
			_ = conn.Close()
			return true
		}
		return false
	}, 2*time.Second, 5*time.Millisecond, "server failed to listen on %s", probeAddr)

	client := k8sSrv.Client()
	t.Cleanup(client.CloseIdleConnections)

	reqCtx, reqCancel := context.WithTimeout(ctx, 2*time.Second)
	defer reqCancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, "http://"+probeAddr+"/api/status", http.NoBody)
	require.NoError(t, err)
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)

	var statusResp ClusterResponse
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&statusResp))
	found := slices.ContainsFunc(statusResp.Services, func(s ServiceStatus) bool { return s.Name == "k8s-warm" })
	assert.True(t, found, "expected warm k8s-warm service in /api/status response, got %+v", statusResp.Services)
	assert.Equal(t, int32(1), depCalls.Load(), "/api/status should hit the warm cache without refetching")

	cancel()
	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(2 * time.Second):
		require.FailNow(t, "runConsoleServer did not shut down cleanly")
	}
}

func TestSetupConsoleMux_StartpageRoutes(t *testing.T) {
	t.Parallel()

	widgetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/w":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"status":"healthy"}`))
		case "/h":
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(widgetSrv.Close)

	spFile := filepath.Join(t.TempDir(), "startpage.yaml")
	yamlCfg := "title: \"Test Startpage\"\ngroups:\n  - name: \"Services\"\n    items:\n      - name: \"Demo\"\n        href: \"/demo/\"\n        health_url: \"" + widgetSrv.URL + "/h\"\n        widget:\n          type: json_api\n          url: \"" + widgetSrv.URL + "/w\"\n          secret_ref: \"DEMO_SECRET\"\n          mappings:\n            - field: \"status\"\n              label: \"State\"\n"
	require.NoError(t, os.WriteFile(spFile, []byte(yamlCfg), 0o644))

	h := SetupConsoleMux(ConsoleConfig{TokenPath: testSATokenPath, StartpageConfigPath: spFile}, nil)

	for _, path := range []string{"/api/startpage", "/console/api/startpage"} {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, path, http.NoBody))
		require.Equal(t, http.StatusOK, rr.Code, path)
		assert.NotContains(t, rr.Body.String(), "DEMO_SECRET")
		assert.NotContains(t, rr.Body.String(), widgetSrv.URL)
		assert.Contains(t, rr.Body.String(), "Test Startpage")

		rrPost := httptest.NewRecorder()
		h.ServeHTTP(rrPost, httptest.NewRequest(http.MethodPost, path, http.NoBody))
		assert.Equal(t, http.StatusMethodNotAllowed, rrPost.Code, path)
	}

	for _, path := range []string{"/api/startpage/widgets", "/console/api/startpage/widgets"} {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, path, http.NoBody))
		require.Equal(t, http.StatusOK, rr.Code, path)
		assert.Contains(t, rr.Body.String(), `"fetched_at"`)
		assert.Contains(t, rr.Body.String(), `"healthy"`)
		assert.Contains(t, rr.Body.String(), `"status":"up"`)

		rrPost := httptest.NewRecorder()
		h.ServeHTTP(rrPost, httptest.NewRequest(http.MethodPost, path, http.NoBody))
		assert.Equal(t, http.StatusMethodNotAllowed, rrPost.Code, path)
	}

	badFile := filepath.Join(t.TempDir(), "bad.yaml")
	require.NoError(t, os.WriteFile(badFile, []byte("groups: [broken"), 0o644))
	fallbackMux := SetupConsoleMux(ConsoleConfig{TokenPath: testSATokenPath, StartpageConfigPath: badFile}, nil)
	rrFallback := httptest.NewRecorder()
	fallbackMux.ServeHTTP(rrFallback, httptest.NewRequest(http.MethodGet, "/api/startpage", http.NoBody))
	require.Equal(t, http.StatusOK, rrFallback.Code)
	assert.Contains(t, rrFallback.Body.String(), `"Aerial Core"`)
}
