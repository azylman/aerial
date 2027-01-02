package server

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/k8sauth"
)

// consoleRouteCase is one request through the production mux: cfg wires the upstreams, the
// row asserts status plus exact body (wantBody) or required/forbidden substrings.
type consoleRouteCase struct {
	name         string
	cfg          ConsoleConfig
	method       string
	target       string
	wantStatus   int
	wantBody     string
	wantContains []string
	wantMissing  []string
}

func runConsoleRouteCase(t *testing.T, tc consoleRouteCase) {
	t.Helper()
	rr := httptest.NewRecorder()
	cfg := tc.cfg
	cfg.TokenPath = testSATokenPath
	SetupConsoleMux(cfg, nil).ServeHTTP(rr, httptest.NewRequest(tc.method, tc.target, http.NoBody))
	body := strings.TrimSpace(rr.Body.String())
	require.Equal(t, tc.wantStatus, rr.Code, "status (body: %s)", body)
	if tc.wantBody != "" {
		assert.Equal(t, tc.wantBody, body, "body mismatch")
	}
	for _, sub := range tc.wantContains {
		assert.Contains(t, body, sub, "body missing substring")
	}
	for _, sub := range tc.wantMissing {
		assert.NotContains(t, body, sub, "body must not contain substring")
	}
}

// newFactsUpstream fakes the memory /facts endpoint. q picks the error and nil-facts branches;
// every other request echoes the forwarded query as the fact text so rows assert what reached
// upstream without shared capture state.
func newFactsUpstream(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		q := r.URL.Query()
		switch {
		case r.URL.Path != "/facts":
			http.NotFound(w, r)
		case q.Get("q") == "error500":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"db failure"}`))
		case q.Get("q") == "badjson":
			_, _ = w.Write([]byte(`not-valid-json`))
		case q.Get("q") == "nilfacts":
			_, _ = w.Write([]byte(`{"status":"ok","facts":null,"total":0,"limit":10,"offset":5}`))
		case q.Get("q") == "dark mode":
			_, _ = w.Write([]byte(`{"facts":[{"id":1,"fact_text":"User prefers dark mode","reinforce_count":2,"last_reinforced_at":"2026-01-02T03:04:05Z","created_at":"2026-01-01T03:04:05Z"}],"total":1,"limit":25}`))
		default:
			resp := fmt.Sprintf(`{"facts":[{"id":1,"fact_text":%q,"reinforce_count":1,"created_at":"2026-01-01T03:04:05Z","agent":"aerial"}],"total":120,"limit":50}`, "query:"+r.URL.RawQuery)
			_, _ = io.WriteString(w, resp)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestFactsHandler(t *testing.T) {
	t.Parallel()
	mock := ConsoleConfig{BrainURL: newFactsUpstream(t).URL}
	offline := ConsoleConfig{BrainURL: downServerURL(t)}
	invalid := ConsoleConfig{BrainURL: "http://brain:\x7f8080"}
	longQ := strings.Repeat("searchterm", 10)

	tests := []consoleRouteCase{
		{name: "QueryFilter", cfg: mock, method: http.MethodGet, target: "/api/facts?limit=25&q=dark%20mode", wantStatus: http.StatusOK, wantContains: []string{"User prefers dark mode", `"last_reinforced_at":`}},
		{name: "AgentFilter_Other", cfg: mock, method: http.MethodGet, target: "/api/facts?agent=agent-alpha", wantStatus: http.StatusOK, wantContains: []string{`"facts":[]`}},
		{name: "PreservesUpstreamTotalLargerThanPage", cfg: mock, method: http.MethodGet, target: "/api/facts?limit=50&agent=aerial", wantStatus: http.StatusOK, wantContains: []string{`"fact_text":"query:agent=aerial\u0026limit=50"`, `"total":120`}},
		{name: "UnlimitedDefault_ForwardsNoLimit", cfg: mock, method: http.MethodGet, target: "/api/facts", wantStatus: http.StatusOK, wantBody: `{"facts":[{"id":1,"fact_text":"query:","reinforce_count":1,"created_at":"2026-01-01T03:04:05Z","agent":"aerial"}],"total":120,"limit":50,"offset":0}`},
		{name: "ConsolePrefix_HighLimitForwarded", cfg: mock, method: http.MethodGet, target: "/console/api/facts?limit=500", wantStatus: http.StatusOK, wantContains: []string{`"fact_text":"query:limit=500"`}},
		{name: "QueryTruncatedTo64Runes", cfg: mock, method: http.MethodGet, target: "/api/facts?q=" + longQ, wantStatus: http.StatusOK, wantContains: []string{`"fact_text":"query:q=` + longQ[:64] + `"`}},
		{name: "AllParamsAndNilFacts", cfg: mock, method: http.MethodGet, target: "/api/facts?limit=10&offset=5&category=ignored&q=nilfacts", wantStatus: http.StatusOK, wantBody: `{"facts":[],"total":0,"limit":10,"offset":5,"status":"ok"}`},
		{name: "DegradedFallback", cfg: offline, method: http.MethodGet, target: "/api/facts", wantStatus: http.StatusServiceUnavailable, wantContains: []string{`"status":"degraded"`, `"facts":[]`}},
		{name: "Upstream500", cfg: mock, method: http.MethodGet, target: "/api/facts?q=error500", wantStatus: http.StatusInternalServerError},
		{name: "BadGateway_InvalidJSON", cfg: mock, method: http.MethodGet, target: "/api/facts?q=badjson", wantStatus: http.StatusBadGateway},
		{name: "MethodNotAllowed", cfg: mock, method: http.MethodPost, target: "/api/facts", wantStatus: http.StatusMethodNotAllowed},
		{name: "InvalidUpstreamURL", cfg: invalid, method: http.MethodGet, target: "/api/facts", wantStatus: http.StatusInternalServerError},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runConsoleRouteCase(t, tc)
		})
	}
}

func newEntityGraphUpstream(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/error500/entities/graph":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"db failure"}`))
		case "/badjson/entities/graph":
			_, _ = w.Write([]byte(`not-valid-json`))
		case "/nil/entities/graph":
			_, _ = w.Write([]byte(`{"entities":null,"edges":null,"status":""}`))
		case "/nilnested/entities/graph":
			_, _ = w.Write([]byte(`{"entities":[{"id":3,"canonical_name":"Alice Example","kind":"family","summary":"","source_agent":"aerial","aliases":null,"facts":null,"updated_at":"2026-12-18T02:49:18Z"}],"edges":null,"status":"ok"}`))
		case "/entities/graph":
			_, _ = w.Write([]byte(`{"entities":[{"id":3,"canonical_name":"Alice Example","kind":"family","summary":"Bob's daughter","source_agent":"aerial","aliases":["Alice E"],"facts":[{"id":12,"entity_id":3,"fact_id":161,"fact_text":"Attends daycare on weekdays.","source_thread_id":"","created_at":"2026-12-18T02:35:00Z","updated_at":"2026-12-18T02:35:00Z"}],"updated_at":"2026-12-18T02:49:18Z"}],"edges":[{"id":19,"source_entity_id":46,"target_entity_id":3,"source_name":"Bob Example","target_name":"Alice Example","relation":"parent_of","notes":"Alice is Bob's daughter","updated_at":"2026-12-18T02:49:15Z"}],"status":"ok"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestEntityGraphHandler(t *testing.T) {
	t.Parallel()
	baseURL := newEntityGraphUpstream(t).URL
	mock := ConsoleConfig{MemoryURL: baseURL}
	brainFallback := ConsoleConfig{BrainURL: baseURL}
	nilResp := ConsoleConfig{MemoryURL: baseURL + "/nil"}
	nilNested := ConsoleConfig{MemoryURL: baseURL + "/nilnested"}
	err500 := ConsoleConfig{MemoryURL: baseURL + "/error500"}
	badJSON := ConsoleConfig{MemoryURL: baseURL + "/badjson"}
	offline := ConsoleConfig{MemoryURL: downServerURL(t)}
	invalid := ConsoleConfig{MemoryURL: "http://coven:\x7f8080"}

	tests := []consoleRouteCase{
		{
			name:         "HappyPath",
			cfg:          mock,
			method:       http.MethodGet,
			target:       "/api/entities/graph",
			wantStatus:   http.StatusOK,
			wantContains: []string{`"canonical_name":"Alice Example"`, `"relation":"parent_of"`, `"status":"ok"`},
		},
		{
			name:         "ConsolePrefix",
			cfg:          mock,
			method:       http.MethodGet,
			target:       "/console/api/entities/graph",
			wantStatus:   http.StatusOK,
			wantContains: []string{`"canonical_name":"Alice Example"`, `"status":"ok"`},
		},
		{
			name:         "BrainURLFallback",
			cfg:          brainFallback,
			method:       http.MethodGet,
			target:       "/api/entities/graph",
			wantStatus:   http.StatusOK,
			wantContains: []string{`"canonical_name":"Alice Example"`, `"status":"ok"`},
		},
		{
			name:       "NilTopLevelSlicesNormalized",
			cfg:        nilResp,
			method:     http.MethodGet,
			target:     "/api/entities/graph",
			wantStatus: http.StatusOK,
			wantBody:   `{"entities":[],"edges":[],"status":"ok"}`,
		},
		{
			name:         "NilNestedSlicesNormalized",
			cfg:          nilNested,
			method:       http.MethodGet,
			target:       "/api/entities/graph",
			wantStatus:   http.StatusOK,
			wantContains: []string{`"aliases":[]`, `"facts":[]`, `"edges":[]`},
		},
		{
			name:       "DegradedFallback503",
			cfg:        offline,
			method:     http.MethodGet,
			target:     "/api/entities/graph",
			wantStatus: http.StatusServiceUnavailable,
			wantBody:   `{"entities":[],"edges":[],"status":"degraded"}`,
		},
		{
			name:       "Upstream500",
			cfg:        err500,
			method:     http.MethodGet,
			target:     "/api/entities/graph",
			wantStatus: http.StatusInternalServerError,
		},
		{
			name:       "BadGateway_InvalidJSON",
			cfg:        badJSON,
			method:     http.MethodGet,
			target:     "/api/entities/graph",
			wantStatus: http.StatusBadGateway,
		},
		{
			name:       "MethodNotAllowed",
			cfg:        mock,
			method:     http.MethodPost,
			target:     "/api/entities/graph",
			wantStatus: http.StatusMethodNotAllowed,
		},
		{
			name:       "InvalidUpstreamURL",
			cfg:        invalid,
			method:     http.MethodGet,
			target:     "/api/entities/graph",
			wantStatus: http.StatusInternalServerError,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runConsoleRouteCase(t, tc)
		})
	}
}

const (
	schedulesUpstreamBody = `{"status":"ok","summary":{"total_active":3,"cron_count":2,"one_shot_count":1,"total_runs_24h":15,"success_rate_24h":93.3},` +
		`"crons":[{"id":"cron-1","channel_id":"chan-1","title_prefix":"Morning Brief","cron_expr":"0 9 * * *","prompt":"Generate morning brief","enabled":true,"agent":"aerial"},` +
		`{"id":"cron-2","channel_id":"chan-2","title_prefix":"Alpha Brief","cron_expr":"0 10 * * *","prompt":"Generate alpha brief","enabled":true,"agent":"agent-alpha"}],` +
		`"one_shots":[{"id":"oneshot-1","thread_id":"thread-1","prompt":"Remind about tea","run_at":"2026-01-02T03:04:05Z","agent":"aerial"}]}`
	scheduleRunsUpstreamFormat = `{"status":"ok","total":42,"limit":10,"offset":5,"runs":[` +
		`{"id":"cron-brief-101","schedule_id":"cron-1","schedule_type":"cron","prompt":%[1]q,"status":"success","started_at":"2026-01-02T03:04:05Z","duration_ms":1250,"agent":"aerial"},` +
		`{"id":"cron-brief-102","schedule_id":"cron-2","schedule_type":"cron","prompt":%[1]q,"status":"success","started_at":"2026-01-02T03:04:05Z","duration_ms":1100,"agent":"agent-alpha"}]}`
)

// newSchedulesUpstream fakes haro's /schedules and /schedules/runs. A base-path segment picks
// the error and nil-slice branches; runs echo the forwarded query as their prompt.
func newSchedulesUpstream(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasPrefix(r.URL.Path, "/error500/"):
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"db failure"}`))
		case strings.HasPrefix(r.URL.Path, "/badjson/"):
			_, _ = w.Write([]byte(`not-valid-json`))
		case r.URL.Path == "/nil/schedules":
			_, _ = w.Write([]byte(`{"status":"ok","crons":null,"one_shots":null}`))
		case r.URL.Path == "/nil/schedules/runs":
			_, _ = w.Write([]byte(`{"status":"ok","total":0,"limit":10,"offset":5,"runs":null}`))
		case r.URL.Path == "/schedules/runs":
			resp := fmt.Sprintf(scheduleRunsUpstreamFormat, "query:"+r.URL.RawQuery)
			_, _ = io.WriteString(w, resp)
		case r.URL.Path == "/schedules":
			_, _ = w.Write([]byte(schedulesUpstreamBody))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestSchedulesAndRunsHandlers(t *testing.T) {
	t.Parallel()
	mockURL := newSchedulesUpstream(t).URL
	offlineURL := downServerURL(t)
	haro := ConsoleConfig{HaroURL: mockURL}
	haroNil := ConsoleConfig{HaroURL: mockURL + "/nil"}
	haro500 := ConsoleConfig{HaroURL: mockURL + "/error500"}
	haroBadJSON := ConsoleConfig{HaroURL: mockURL + "/badjson"}
	offline := ConsoleConfig{HaroURL: offlineURL}
	invalid := ConsoleConfig{HaroURL: "http://brain:\x7f8080"}
	haroOverBrain := ConsoleConfig{BrainURL: offlineURL, HaroURL: mockURL}
	brainFallback := ConsoleConfig{BrainURL: mockURL}
	const runsQuery = "limit=10&offset=5&schedule_id=cron-1&status=success"
	const runsEcho = `"prompt":"query:limit=10\u0026offset=5\u0026schedule_id=cron-1\u0026status=success"`

	tests := []consoleRouteCase{
		{name: "Schedules_Success", cfg: haro, method: http.MethodGet, target: "/api/schedules", wantStatus: http.StatusOK, wantContains: []string{"Morning Brief", "Remind about tea", `"total_active":3`}},
		{name: "Schedules_AgentFilter_Aerial", cfg: haro, method: http.MethodGet, target: "/api/schedules?agent=aerial", wantStatus: http.StatusOK, wantContains: []string{"Morning Brief", "Remind about tea", `"total_active":2`}},
		{name: "Schedules_AgentFilter_Other", cfg: haro, method: http.MethodGet, target: "/api/schedules?agent=agent-alpha", wantStatus: http.StatusOK, wantContains: []string{"Alpha Brief", `"total_active":1`}},
		{name: "Schedules_SuccessParams_NilSlices", cfg: haroNil, method: http.MethodGet, target: "/api/schedules?limit=5&offset=2&active=true&q=weather", wantStatus: http.StatusOK, wantContains: []string{`"crons":[]`, `"one_shots":[]`}},
		{name: "Schedules_ActiveFalse", cfg: haro, method: http.MethodGet, target: "/api/schedules?active=false", wantStatus: http.StatusOK},
		{name: "Schedules_DegradedFallback", cfg: offline, method: http.MethodGet, target: "/api/schedules", wantStatus: http.StatusServiceUnavailable, wantContains: []string{`"status":"degraded"`, "Brain service unreachable. Retrying...", `"crons":[]`, `"one_shots":[]`}},
		{name: "Schedules_Upstream500", cfg: haro500, method: http.MethodGet, target: "/api/schedules", wantStatus: http.StatusInternalServerError},
		{name: "Schedules_BadGateway", cfg: haroBadJSON, method: http.MethodGet, target: "/api/schedules", wantStatus: http.StatusBadGateway},
		{name: "Schedules_MethodNotAllowed", cfg: offline, method: http.MethodPost, target: "/api/schedules", wantStatus: http.StatusMethodNotAllowed},
		{name: "Schedules_InvalidUpstreamURL", cfg: invalid, method: http.MethodGet, target: "/api/schedules", wantStatus: http.StatusInternalServerError},
		{name: "Schedules_ConsolePrefix_HaroWinsOverBrain", cfg: haroOverBrain, method: http.MethodGet, target: "/console/api/schedules", wantStatus: http.StatusOK, wantContains: []string{"Morning Brief", `"total_active":3`}},
		{name: "Schedules_FallbackToBrainWhenHaroEmpty", cfg: brainFallback, method: http.MethodGet, target: "/api/schedules", wantStatus: http.StatusOK, wantContains: []string{"Morning Brief", `"total_active":3`}},
		{name: "ScheduleRuns_Success", cfg: haro, method: http.MethodGet, target: "/api/schedules/runs?" + runsQuery, wantStatus: http.StatusOK, wantContains: []string{"cron-brief-101", `"total":42`, `"duration_ms":1250`, runsEcho}},
		{name: "ScheduleRuns_AgentFilter_Aerial", cfg: haro, method: http.MethodGet, target: "/api/schedules/runs?" + runsQuery + "&agent=aerial", wantStatus: http.StatusOK, wantContains: []string{"cron-brief-101", `"total":42`}, wantMissing: []string{"cron-brief-102"}},
		{name: "ScheduleRuns_AgentFilter_Other", cfg: haro, method: http.MethodGet, target: "/api/schedules/runs?" + runsQuery + "&agent=agent-alpha", wantStatus: http.StatusOK, wantContains: []string{"cron-brief-102", `"total":42`}, wantMissing: []string{"cron-brief-101"}},
		{name: "ScheduleRuns_SuccessParams_NilSlices", cfg: haroNil, method: http.MethodGet, target: "/api/schedules/runs?limit=10&offset=5&status=SUCCESS&schedule_id=42", wantStatus: http.StatusOK, wantBody: `{"status":"ok","total":0,"limit":10,"offset":5,"runs":[]}`},
		{name: "ScheduleRuns_DegradedFallback", cfg: offline, method: http.MethodGet, target: "/api/schedules/runs?limit=20&offset=10", wantStatus: http.StatusServiceUnavailable, wantContains: []string{`"status":"degraded"`, "Brain service unreachable. Retrying...", `"runs":[]`}},
		{name: "ScheduleRuns_Upstream500", cfg: haro500, method: http.MethodGet, target: "/api/schedules/runs", wantStatus: http.StatusInternalServerError},
		{name: "ScheduleRuns_BadGateway", cfg: haroBadJSON, method: http.MethodGet, target: "/api/schedules/runs", wantStatus: http.StatusBadGateway},
		{name: "ScheduleRuns_MethodNotAllowed", cfg: offline, method: http.MethodDelete, target: "/api/schedules/runs", wantStatus: http.StatusMethodNotAllowed},
		{name: "ScheduleRuns_InvalidUpstreamURL", cfg: invalid, method: http.MethodGet, target: "/api/schedules/runs", wantStatus: http.StatusInternalServerError},
		{name: "ScheduleRuns_ConsolePrefix_HaroWinsOverBrain", cfg: haroOverBrain, method: http.MethodGet, target: "/console/api/schedules/runs?" + runsQuery, wantStatus: http.StatusOK, wantContains: []string{"cron-brief-101", `"total":42`, runsEcho}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runConsoleRouteCase(t, tc)
		})
	}
}

// handlersTestSAToken is the service-account token goleak_test.go's init writes to the temp
// token file the console's vanadis client reads.
const handlersTestSAToken = "test-sa-token"

// requireVanadisBearer mirrors vanadis authorizeBuildRead: every read needs the console
// ServiceAccount bearer token, so each success row also proves console sent it. The
// status=unauthorized query and build-401 detail force a 401 for the error-path rows.
func requireVanadisBearer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+handlersTestSAToken || r.URL.Query().Get("status") == "unauthorized" || r.URL.Path == "/builds/build-401" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"missing or invalid bearer token"}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}

const (
	vanadisBuildsUpstreamBody = `{"status":"ok","total":100,"running_count":10,"queued_count":20,"completed_count":70,"builds":[` +
		`{"id":"build-101","tier":2,"title":"Vanadis Feature","shared_context":"drawer-only-shared-context","status":"running","queue_state":"running","agent":"aerial","chunks":[` +
		`{"id":"chunk-0","build_id":"build-101","chunk_index":0,"title":"Chunk 0","depends_on":null,"status":"completed"},` +
		`{"id":"chunk-1","build_id":"build-101","chunk_index":1,"title":"Chunk 1","instructions":"drawer-only-instructions","target_files":["main.go"],` +
		`"target_symbols":["Run"],"acceptance_criteria":["pass"],"depends_on":["chunk-0"],"status":"completed"}]},` +
		`{"id":"build-102","tier":2,"title":"Alpha Feature","shared_context":"drawer-only-shared-context","status":"running","queue_state":"running","agent":"agent-alpha","chunks":[` +
		`{"id":"chunk-alpha-0","build_id":"build-102","chunk_index":0,"title":"Chunk Alpha 0","depends_on":null,"status":"completed"}]}]}`
	vanadisBuildDetailUpstreamBody = `{"build":{"id":"build-101","title":"Vanadis Feature","shared_context":"drawer-only-shared-context","status":"running",` +
		`"chunks":[{"id":"chunk-build-0","title":"Chunk Build 0","depends_on":null,"status":"completed"}]},` +
		`"chunks":[{"id":"chunk-0","build_id":"build-101","chunk_index":0,"title":"Chunk 0","depends_on":null,"status":"completed"},` +
		`{"id":"chunk-1","build_id":"build-101","chunk_index":1,"title":"Chunk 1","instructions":"drawer-only-instructions","depends_on":["chunk-0"],"status":"completed"}],` +
		`"entry":{"id":"build-101","queue_state":"running","chunks":[{"id":"chunk-entry-0","title":"Chunk Entry 0","depends_on":null,"status":"completed"}]}}`
)

// newVanadisBuildsUpstream fakes vanadis /builds and /builds/{id} behind the bearer check;
// the status query and the build ID pick each upstream branch.
func newVanadisBuildsUpstream(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(requireVanadisBearer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path + "?" + r.URL.Query().Get("status") {
		case "/builds?error500", "/builds/build-500?":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"internal upstream error"}`))
		case "/builds?badjson", "/builds/build-badjson?":
			_, _ = w.Write([]byte(`{not valid json`))
		case "/builds/build-101?":
			_, _ = w.Write([]byte(vanadisBuildDetailUpstreamBody))
		case "/builds/test-build-1?":
			_, _ = w.Write([]byte(`{"status":"ok","chunks":[]}`))
		default:
			if r.URL.Path == "/builds" {
				_, _ = w.Write([]byte(vanadisBuildsUpstreamBody))
				return
			}
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"build not found"}`))
		}
	})))
	t.Cleanup(srv.Close)
	return srv
}

func TestVanadisBuildsHandlers(t *testing.T) {
	t.Parallel()
	mock := ConsoleConfig{VanadisURL: newVanadisBuildsUpstream(t).URL}
	offline := ConsoleConfig{VanadisURL: downServerURL(t)}
	invalid := ConsoleConfig{VanadisURL: "http://vanadis:\x7f8080"}

	tests := []consoleRouteCase{
		{name: "Builds_Success_WithQuery", cfg: mock, method: http.MethodGet, target: "/api/builds?limit=25&status=running&queue_state=running", wantStatus: http.StatusOK, wantContains: []string{"build-101", "Vanadis Feature", "chunk-1", "chunk-0", `"depends_on":[]`, `"depends_on":["chunk-0"]`}, wantMissing: []string{"drawer-only-shared-context", "drawer-only-instructions", "target_files", "target_symbols", "acceptance_criteria", `"depends_on":null`}},
		{name: "Builds_AgentFilter_Aerial", cfg: mock, method: http.MethodGet, target: "/api/builds?agent=aerial", wantStatus: http.StatusOK, wantContains: []string{"build-101", `"total":100`, `"running_count":10`}, wantMissing: []string{"build-102"}},
		{name: "Builds_AgentFilter_Other", cfg: mock, method: http.MethodGet, target: "/api/builds?agent=agent-alpha", wantStatus: http.StatusOK, wantContains: []string{"build-102", `"total":100`, `"running_count":10`}, wantMissing: []string{"build-101"}},
		{name: "Builds_ConsolePrefix", cfg: mock, method: http.MethodGet, target: "/console/api/builds", wantStatus: http.StatusOK, wantContains: []string{"build-101", "build-102"}},
		{name: "Builds_DegradedFallback", cfg: offline, method: http.MethodGet, target: "/api/builds", wantStatus: http.StatusServiceUnavailable, wantContains: []string{`"status":"degraded"`, "Vanadis service unreachable. Retrying...", `"builds":[]`}},
		{name: "Builds_MethodNotAllowed", cfg: mock, method: http.MethodPost, target: "/api/builds", wantStatus: http.StatusMethodNotAllowed},
		{name: "Builds_Upstream500", cfg: mock, method: http.MethodGet, target: "/api/builds?status=error500", wantStatus: http.StatusInternalServerError},
		{name: "Builds_Upstream401_ErrorPayload", cfg: mock, method: http.MethodGet, target: "/api/builds?status=unauthorized", wantStatus: http.StatusUnauthorized, wantBody: `{"status":"error","total":0,"running_count":0,"queued_count":0,"completed_count":0,"builds":[],"error":"Upstream vanadis error occurred"}`},
		{name: "Builds_BadGateway_InvalidJSON", cfg: mock, method: http.MethodGet, target: "/api/builds?status=badjson", wantStatus: http.StatusBadGateway},
		{name: "Builds_InvalidUpstreamURL", cfg: invalid, method: http.MethodGet, target: "/api/builds", wantStatus: http.StatusInternalServerError},
		{name: "BuildDetail_Success_APIPrefix", cfg: mock, method: http.MethodGet, target: "/api/builds/build-101", wantStatus: http.StatusOK, wantContains: []string{`"status":"ok"`, "build-101", "chunk-1", "drawer-only-shared-context", "drawer-only-instructions", "chunk-0", "chunk-build-0", "chunk-entry-0", `"depends_on":[]`, `"depends_on":["chunk-0"]`}, wantMissing: []string{`"depends_on":null`}},
		{name: "BuildDetail_Success_ConsolePrefix", cfg: mock, method: http.MethodGet, target: "/console/api/builds/build-101", wantStatus: http.StatusOK, wantContains: []string{"build-101"}},
		{name: "BuildDetail_UpstreamStatusKept", cfg: mock, method: http.MethodGet, target: "/api/builds/test-build-1", wantStatus: http.StatusOK, wantBody: `{"status":"ok","chunks":[]}`},
		{name: "BuildDetail_NotFound_404", cfg: mock, method: http.MethodGet, target: "/api/builds/nonexistent-build", wantStatus: http.StatusNotFound, wantBody: `{"status":"error","chunks":[],"error":"build not found"}`},
		{name: "BuildDetail_MethodNotAllowed", cfg: mock, method: http.MethodDelete, target: "/api/builds/build-101", wantStatus: http.StatusMethodNotAllowed},
		{name: "BuildDetail_DegradedFallback", cfg: offline, method: http.MethodGet, target: "/api/builds/build-101", wantStatus: http.StatusServiceUnavailable, wantContains: []string{`"status":"degraded"`, "Vanadis service unreachable. Retrying...", `"chunks":[]`}},
		{name: "BuildDetail_BadGateway_InvalidJSON", cfg: mock, method: http.MethodGet, target: "/api/builds/build-badjson", wantStatus: http.StatusBadGateway},
		{name: "BuildDetail_Upstream500", cfg: mock, method: http.MethodGet, target: "/api/builds/build-500", wantStatus: http.StatusInternalServerError},
		{name: "BuildDetail_Upstream401_ErrorPayload", cfg: mock, method: http.MethodGet, target: "/api/builds/build-401", wantStatus: http.StatusUnauthorized, wantBody: `{"status":"error","chunks":[],"error":"missing or invalid bearer token"}`},
		{name: "BuildDetail_EmptyID_BadRequest", cfg: mock, method: http.MethodGet, target: "/api/builds/", wantStatus: http.StatusBadRequest, wantBody: `{"status":"error","chunks":[],"error":"missing or empty build ID"}`},
		{name: "BuildDetail_PathTraversal_BadRequest", cfg: mock, method: http.MethodGet, target: "/console/api/builds/a..b", wantStatus: http.StatusBadRequest, wantBody: `{"status":"error","chunks":[],"error":"invalid build ID \"a..b\": path traversal not allowed"}`},
		{name: "BuildDetail_InvalidUpstreamURL", cfg: invalid, method: http.MethodGet, target: "/api/builds/build-101", wantStatus: http.StatusInternalServerError},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runConsoleRouteCase(t, tc)
		})
	}
}

type docketHandlerTestCase struct {
	name         string
	docketURL    string
	method       string
	target       string
	wantStatus   int
	wantBody     string
	wantContains []string
}

func TestDocketHandlers(t *testing.T) {
	t.Parallel()
	mockDocket := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		q := r.URL.Query()
		switch {
		case r.URL.Path == "/api/tasks" && q.Get("status") == "bogus":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid status"}`))
		case r.URL.Path == "/api/tasks" && q.Get("status") == "badjson":
			_, _ = w.Write([]byte(`{"not":"an array"}`))
		case r.URL.Path == "/api/tasks" && q.Get("status") == "wont_do":
			_, _ = w.Write([]byte(`null`))
		case r.URL.Path == "/api/tasks":
			// Echo the forwarded query as the title so rows can assert what reached upstream.
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 1, "title": "query:" + r.URL.RawQuery, "status": "open", "parent_id": 9, "blocked_by": []int{2}}})
		case r.URL.Path == "/api/search" && q.Get("q") == "boom":
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":"search backend down"}`))
		case r.URL.Path == "/api/search" && q.Get("q") == "nothing":
			_, _ = w.Write([]byte(`null`))
		case r.URL.Path == "/api/search":
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": 3, "title": "query:" + r.URL.RawQuery, "status": "open", "score": 0.5}})
		case r.URL.Path == "/api/tasks/7":
			_, _ = w.Write([]byte(`{"id":7,"title":"Root task","status":"open","description":"Body text","created_at":"2026-01-02T03:04:05Z","updated_at":"2026-01-03T03:04:05Z","parent":{"id":1,"title":"Epic","status":"open"},"subtasks":[{"id":8,"title":"Child","status":"completed"}],"blocked_by":[{"id":5,"title":"Blocker","status":"open"}],"blocks":[{"id":6,"title":"Blocked","status":"open"}],"related":[{"id":4,"title":"Sibling","status":"wont_do"}],"comments":[{"id":11,"author":"bot","comment":"First note","created_at":"2026-01-02T05:00:00Z"}]}`))
		case r.URL.Path == "/api/tasks/404":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"task 404 not found"}`))
		case r.URL.Path == "/api/tasks/405":
			w.WriteHeader(http.StatusNotFound)
		case r.URL.Path == "/api/tasks/500":
			w.WriteHeader(http.StatusBadGateway)
		case r.URL.Path == "/api/tasks/13":
			_, _ = w.Write([]byte(`{broken`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(mockDocket.Close)

	deadDocket := httptest.NewServer(http.NotFoundHandler())
	deadURL := deadDocket.URL
	deadDocket.Close()

	tests := []docketHandlerTestCase{
		{name: "Tasks_DefaultQuery", docketURL: mockDocket.URL, method: http.MethodGet, target: "/api/docket/tasks", wantStatus: http.StatusOK, wantBody: `{"status":"ok","tasks":[{"id":1,"title":"query:","status":"open","parent_id":9,"blocked_by":[2]}]}`},
		{name: "Tasks_ConsolePrefix_ForwardsOnlyStatus", docketURL: mockDocket.URL, method: http.MethodGet, target: "/console/api/docket/tasks?status=all&q=x&limit=3", wantStatus: http.StatusOK, wantBody: `{"status":"ok","tasks":[{"id":1,"title":"query:status=all","status":"open","parent_id":9,"blocked_by":[2]}]}`},
		{name: "Tasks_NullNormalizedToEmpty", docketURL: mockDocket.URL, method: http.MethodGet, target: "/api/docket/tasks?status=wont_do", wantStatus: http.StatusOK, wantBody: `{"status":"ok","tasks":[]}`},
		{name: "Tasks_UpstreamBadRequestPassedThrough", docketURL: mockDocket.URL, method: http.MethodGet, target: "/api/docket/tasks?status=bogus", wantStatus: http.StatusBadRequest, wantBody: `{"status":"error","tasks":[],"error":"Upstream docket error occurred"}`},
		{name: "Tasks_UndecodableUpstream", docketURL: mockDocket.URL, method: http.MethodGet, target: "/api/docket/tasks?status=badjson", wantStatus: http.StatusBadGateway, wantBody: `{"status":"error","tasks":[],"error":"Failed to decode upstream docket response"}`},
		{name: "Tasks_Unreachable", docketURL: deadURL, method: http.MethodGet, target: "/api/docket/tasks", wantStatus: http.StatusServiceUnavailable, wantBody: `{"status":"degraded","tasks":[],"error":"Docket service unreachable. Retrying..."}`},
		{name: "Tasks_NotConfigured", docketURL: "", method: http.MethodGet, target: "/api/docket/tasks", wantStatus: http.StatusServiceUnavailable, wantBody: `{"status":"degraded","tasks":[],"error":"docket not configured"}`},
		{name: "Tasks_InvalidBaseURL", docketURL: "http://docket:\x7f80", method: http.MethodGet, target: "/api/docket/tasks", wantStatus: http.StatusInternalServerError, wantContains: []string{"Invalid upstream URL configuration"}},
		{name: "Tasks_MethodNotAllowed", docketURL: mockDocket.URL, method: http.MethodPost, target: "/api/docket/tasks", wantStatus: http.StatusMethodNotAllowed, wantContains: []string{"Method Not Allowed"}},
		{name: "Search_ForwardsQueryStatusLimit", docketURL: mockDocket.URL, method: http.MethodGet, target: "/api/docket/search?q=auth+flow&status=all&limit=5&offset=2", wantStatus: http.StatusOK, wantBody: `{"status":"ok","results":[{"id":3,"title":"query:limit=5\u0026q=auth+flow\u0026status=all","status":"open","score":0.5}]}`},
		{name: "Search_ConsolePrefix_NullNormalizedToEmpty", docketURL: mockDocket.URL, method: http.MethodGet, target: "/console/api/docket/search?q=nothing", wantStatus: http.StatusOK, wantBody: `{"status":"ok","results":[]}`},
		{name: "Search_EmptyQuery", docketURL: mockDocket.URL, method: http.MethodGet, target: "/api/docket/search?q=+", wantStatus: http.StatusBadRequest, wantBody: `{"status":"error","results":[],"error":"invalid docket request: search query q is required"}`},
		{name: "Search_QueryTooLong", docketURL: mockDocket.URL, method: http.MethodGet, target: "/api/docket/search?q=" + strings.Repeat("z", 201), wantStatus: http.StatusBadRequest, wantBody: `{"status":"error","results":[],"error":"invalid docket request: search query q exceeds 200 characters"}`},
		{name: "Search_UpstreamErrorPassedThrough", docketURL: mockDocket.URL, method: http.MethodGet, target: "/api/docket/search?q=boom", wantStatus: http.StatusBadGateway, wantBody: `{"status":"error","results":[],"error":"Upstream docket error occurred"}`},
		{name: "Search_Unreachable", docketURL: deadURL, method: http.MethodGet, target: "/api/docket/search?q=x", wantStatus: http.StatusServiceUnavailable, wantBody: `{"status":"degraded","results":[],"error":"Docket service unreachable. Retrying..."}`},
		{name: "Search_NotConfigured", docketURL: " ", method: http.MethodGet, target: "/api/docket/search?q=x", wantStatus: http.StatusServiceUnavailable, wantBody: `{"status":"degraded","results":[],"error":"docket not configured"}`},
		{name: "Search_InvalidBaseURL", docketURL: "http://docket:\x7f80", method: http.MethodGet, target: "/api/docket/search?q=x", wantStatus: http.StatusInternalServerError, wantContains: []string{"Invalid upstream URL configuration"}},
		{name: "Search_MethodNotAllowed", docketURL: mockDocket.URL, method: http.MethodPut, target: "/api/docket/search?q=x", wantStatus: http.StatusMethodNotAllowed, wantContains: []string{"Method Not Allowed"}},
		{name: "Detail_HydratedTask", docketURL: mockDocket.URL, method: http.MethodGet, target: "/api/docket/tasks/7", wantStatus: http.StatusOK, wantBody: `{"status":"ok","task":{"id":7,"title":"Root task","status":"open","description":"Body text","created_at":"2026-01-02T03:04:05Z","updated_at":"2026-01-03T03:04:05Z","parent":{"id":1,"title":"Epic","status":"open"},"subtasks":[{"id":8,"title":"Child","status":"completed"}],"blocks":[{"id":6,"title":"Blocked","status":"open"}],"blocked_by":[{"id":5,"title":"Blocker","status":"open"}],"related":[{"id":4,"title":"Sibling","status":"wont_do"}],"comments":[{"id":11,"author":"bot","comment":"First note","created_at":"2026-01-02T05:00:00Z"}]}}`},
		{name: "Detail_ConsolePrefix", docketURL: mockDocket.URL, method: http.MethodGet, target: "/console/api/docket/tasks/7", wantStatus: http.StatusOK, wantContains: []string{`"status":"ok"`, `"title":"Root task"`}},
		{name: "Detail_UpstreamNotFoundTextPassedThrough", docketURL: mockDocket.URL, method: http.MethodGet, target: "/api/docket/tasks/404", wantStatus: http.StatusNotFound, wantBody: `{"status":"error","error":"task 404 not found"}`},
		{name: "Detail_UpstreamNotFoundWithoutBody", docketURL: mockDocket.URL, method: http.MethodGet, target: "/api/docket/tasks/405", wantStatus: http.StatusNotFound, wantBody: `{"status":"error","error":"Task not found"}`},
		{name: "Detail_UpstreamErrorWithoutBody", docketURL: mockDocket.URL, method: http.MethodGet, target: "/api/docket/tasks/500", wantStatus: http.StatusBadGateway, wantBody: `{"status":"error","error":"Upstream docket error occurred"}`},
		{name: "Detail_UndecodableUpstream", docketURL: mockDocket.URL, method: http.MethodGet, target: "/api/docket/tasks/13", wantStatus: http.StatusBadGateway, wantBody: `{"status":"error","error":"Failed to decode upstream docket response"}`},
		{name: "Detail_NonNumericID", docketURL: mockDocket.URL, method: http.MethodGet, target: "/api/docket/tasks/abc", wantStatus: http.StatusBadRequest, wantBody: `{"status":"error","error":"invalid docket request: task ID \"abc\" must be a positive integer"}`},
		{name: "Detail_EmptyID", docketURL: mockDocket.URL, method: http.MethodGet, target: "/console/api/docket/tasks/", wantStatus: http.StatusBadRequest, wantBody: `{"status":"error","error":"invalid docket request: task ID \"\" must be a positive integer"}`},
		{name: "Detail_Unreachable", docketURL: deadURL, method: http.MethodGet, target: "/api/docket/tasks/7", wantStatus: http.StatusServiceUnavailable, wantBody: `{"status":"degraded","error":"Docket service unreachable. Retrying..."}`},
		{name: "Detail_NotConfigured", docketURL: "", method: http.MethodGet, target: "/api/docket/tasks/abc", wantStatus: http.StatusServiceUnavailable, wantBody: `{"status":"degraded","error":"docket not configured"}`},
		{name: "Detail_InvalidBaseURL", docketURL: "http://docket:\x7f80", method: http.MethodGet, target: "/api/docket/tasks/7", wantStatus: http.StatusInternalServerError, wantContains: []string{"Invalid upstream URL configuration"}},
		{name: "Detail_MethodNotAllowed", docketURL: mockDocket.URL, method: http.MethodDelete, target: "/api/docket/tasks/7", wantStatus: http.StatusMethodNotAllowed, wantContains: []string{"Method Not Allowed"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			runDocketHandlerCase(t, tc)
		})
	}
}

func runDocketHandlerCase(t *testing.T, tc docketHandlerTestCase) {
	t.Helper()
	h := SetupConsoleMux(ConsoleConfig{DocketURL: tc.docketURL, TokenPath: testSATokenPath}, nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(tc.method, tc.target, http.NoBody))
	require.Equal(t, tc.wantStatus, rr.Code, "status (body: %s)", rr.Body.String())
	body := strings.TrimSpace(rr.Body.String())
	if tc.wantBody != "" {
		assert.Equal(t, tc.wantBody, body, "body mismatch")
	}
	for _, sub := range tc.wantContains {
		assert.Contains(t, body, sub, "body missing substring")
	}
}

func TestVanadisHTTPClientAuthorization(t *testing.T) {
	t.Parallel()
	echo := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(r.Header.Get("Authorization")))
	}))
	t.Cleanup(echo.Close)

	tests := []struct {
		name      string
		writeFile bool
		token     string
		wantAuth  string
		wantErr   bool
	}{
		{name: "ProjectedTokenSentAsBearer", writeFile: true, token: "sa-token-abc\n", wantAuth: "Bearer sa-token-abc"},
		{name: "MissingTokenFileSendsUnauthenticated", writeFile: false, wantAuth: ""},
		{name: "EmptyTokenFileFailsRequest", writeFile: true, token: "  \n", wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tokenPath := filepath.Join(t.TempDir(), "token")
			if tc.writeFile {
				require.NoError(t, os.WriteFile(tokenPath, []byte(tc.token), 0o600))
			}
			client := newVanadisHTTPClient(vanadisBaseTransport, k8sauth.NewTokenSource(tokenPath, time.Now))
			defer client.CloseIdleConnections()

			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, echo.URL, http.NoBody)
			require.NoError(t, err)
			resp, err := client.Do(req)
			if tc.wantErr {
				if err == nil {
					resp.Body.Close()
				}
				require.Error(t, err, "expected request error, got none")
				return
			}
			require.NoError(t, err, "request failed")
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err, "failed to read response body")
			require.Equal(t, tc.wantAuth, string(body), "Authorization")
		})
	}
}

func readGzipBody(t *testing.T, rr *httptest.ResponseRecorder) string {
	t.Helper()
	gr, err := gzip.NewReader(rr.Body)
	require.NoError(t, err)
	defer gr.Close()
	data, err := io.ReadAll(gr)
	require.NoError(t, err)
	return strings.TrimSpace(string(data))
}

func TestNormalizeFactsAgentFilter(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "empty", raw: "", want: ""},
		{name: "whitespace", raw: "   ", want: ""},
		{name: "all lower", raw: "all", want: ""},
		{name: "all upper", raw: "ALL", want: ""},
		{name: "all trimmed", raw: "  all  ", want: ""},
		{name: "mixed case slug", raw: "Aerial", want: "aerial"},
		{name: "trimmed slug with case", raw: "  Agent-Alpha ", want: "agent-alpha"},
		{name: "invalid symbols fall back to default", raw: "  Agent-Alpha! ", want: "aerial"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, normalizeFactsAgentFilter(tc.raw))
		})
	}
}

func assertCachedJSONHeaders(t *testing.T, rr *httptest.ResponseRecorder, wantGzip bool) {
	t.Helper()
	assert.Equal(t, http.StatusOK, rr.Code)
	assert.Equal(t, "application/json; charset=utf-8", rr.Header().Get("Content-Type"))
	assert.Equal(t, "no-cache, no-store, must-revalidate", rr.Header().Get("Cache-Control"))
	assert.Equal(t, "Accept-Encoding", rr.Header().Get("Vary"))
	if wantGzip {
		assert.Equal(t, "gzip", rr.Header().Get("Content-Encoding"))
	} else {
		assert.Empty(t, rr.Header().Get("Content-Encoding"))
	}
}

func TestFactsHandler_CacheHitKeysGzipAndTTLExpiry(t *testing.T) {
	t.Parallel()
	var hits atomic.Int64
	var version atomic.Int64
	version.Store(1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		v := version.Load()
		resp := fmt.Sprintf(`{"facts":[{"id":%d,"fact_text":"v%d:%s","reinforce_count":1,"created_at":"2026-01-01T03:04:05Z","agent":"aerial"},{"id":%d,"fact_text":"alpha:%d","reinforce_count":1,"created_at":"2026-01-01T03:04:05Z","agent":"agent-alpha"}],"total":2,"limit":0,"offset":0}`,
			v, v, r.URL.RawQuery, v+100, v)
		_, _ = io.WriteString(w, resp)
	}))
	t.Cleanup(srv.Close)

	var clockMu sync.Mutex
	curNow := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)
	cache := newFactsResponseCache(func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curNow
	})
	handler := factsHandlerWithCache(testClients.brain, srv.URL, cache)

	doGet := func(target, acceptEncoding string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, http.NoBody)
		if acceptEncoding != "" {
			req.Header.Set("Accept-Encoding", acceptEncoding)
		}
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		return rr
	}

	// First request (uncompressed) misses cache and hits upstream.
	rr1 := doGet("/api/facts", "")
	assertCachedJSONHeaders(t, rr1, false)
	assert.Contains(t, rr1.Body.String(), `"fact_text":"v1:"`)
	require.Equal(t, int64(1), hits.Load())

	// Second request within TTL requesting gzip serves pre-gzipped body with zero upstream hits.
	clockMu.Lock()
	curNow = curNow.Add(defaultFactsCacheTTL - time.Millisecond)
	clockMu.Unlock()
	rr2 := doGet("/api/facts", "gzip, deflate")
	assertCachedJSONHeaders(t, rr2, true)
	assert.Equal(t, strings.TrimSpace(rr1.Body.String()), readGzipBody(t, rr2))
	require.Equal(t, int64(1), hits.Load())

	// Equivalent "all" agent filter reuses the unfiltered cache entry.
	rrAll := doGet("/api/facts?agent=ALL", "")
	assertCachedJSONHeaders(t, rrAll, false)
	assert.Equal(t, rr1.Body.String(), rrAll.Body.String())
	require.Equal(t, int64(1), hits.Load())

	// limit=1 uses a separate cache key from full facts and caches independently.
	rrLimit1 := doGet("/api/facts?limit=1", "")
	assertCachedJSONHeaders(t, rrLimit1, false)
	assert.Contains(t, rrLimit1.Body.String(), `"fact_text":"v1:limit=1"`)
	require.Equal(t, int64(2), hits.Load())
	rrLimit1Hit := doGet("/api/facts?limit=1", "gzip")
	assertCachedJSONHeaders(t, rrLimit1Hit, true)
	assert.Contains(t, readGzipBody(t, rrLimit1Hit), `"fact_text":"v1:limit=1"`)
	require.Equal(t, int64(2), hits.Load())

	// Per-agent filters use separate cache keys and preserve filtered facts.
	rrAerial := doGet("/api/facts?agent=aerial", "")
	assertCachedJSONHeaders(t, rrAerial, false)
	assert.Contains(t, rrAerial.Body.String(), `"fact_text":"v1:agent=aerial"`)
	assert.NotContains(t, rrAerial.Body.String(), `"alpha:1"`)
	require.Equal(t, int64(3), hits.Load())

	rrAlpha := doGet("/api/facts?agent=agent-alpha", "")
	assertCachedJSONHeaders(t, rrAlpha, false)
	assert.Contains(t, rrAlpha.Body.String(), `"alpha:1"`)
	assert.NotContains(t, rrAlpha.Body.String(), `"fact_text":"v1:agent=agent-alpha"`)
	require.Equal(t, int64(4), hits.Load())

	// Advancing into the stale window serves v1 immediately and refreshes asynchronously to v2.
	version.Store(2)
	clockMu.Lock()
	curNow = curNow.Add(time.Millisecond)
	clockMu.Unlock()
	rrStale := doGet("/api/facts", "")
	assertCachedJSONHeaders(t, rrStale, false)
	assert.Contains(t, rrStale.Body.String(), `"fact_text":"v1:"`)
	cache.wait()
	require.Equal(t, int64(5), hits.Load())

	rrAfterSWR := doGet("/api/facts", "gzip")
	assertCachedJSONHeaders(t, rrAfterSWR, true)
	assert.Contains(t, readGzipBody(t, rrAfterSWR), `"fact_text":"v2:"`)
	require.Equal(t, int64(5), hits.Load())

	// Advancing past staleTTL hard-expires the entry and fetches v3 synchronously.
	version.Store(3)
	clockMu.Lock()
	curNow = curNow.Add(defaultFactsCacheStaleTTL)
	clockMu.Unlock()
	rrHardExpired := doGet("/api/facts", "")
	assertCachedJSONHeaders(t, rrHardExpired, false)
	assert.Contains(t, rrHardExpired.Body.String(), `"fact_text":"v3:"`)
	require.Equal(t, int64(6), hits.Load())

	// reset() drops cached entries so the next request fetches upstream again.
	version.Store(4)
	cache.reset()
	rrAfterReset := doGet("/api/facts", "")
	assertCachedJSONHeaders(t, rrAfterReset, false)
	assert.Contains(t, rrAfterReset.Body.String(), `"fact_text":"v4:"`)
	require.Equal(t, int64(7), hits.Load())
}

func TestFactsHandler_SharedCacheAcrossMuxPrefixes(t *testing.T) {
	t.Parallel()
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"facts":[{"id":1,"fact_text":"shared","reinforce_count":1,"created_at":"2026-01-01T03:04:05Z","agent":"aerial"}],"total":1,"limit":0,"offset":0}`)
	}))
	t.Cleanup(srv.Close)

	mux := SetupConsoleMux(ConsoleConfig{BrainURL: srv.URL, TokenPath: testSATokenPath}, nil)

	rr1 := httptest.NewRecorder()
	mux.ServeHTTP(rr1, httptest.NewRequest(http.MethodGet, "/api/facts?q=shared-prefix-key", http.NoBody))
	require.Equal(t, http.StatusOK, rr1.Code)

	rr2 := httptest.NewRecorder()
	mux.ServeHTTP(rr2, httptest.NewRequest(http.MethodGet, "/console/api/facts?q=shared-prefix-key", http.NoBody))
	require.Equal(t, http.StatusOK, rr2.Code)

	assert.Equal(t, rr1.Body.String(), rr2.Body.String())
	assert.Equal(t, int64(1), hits.Load())
}

func TestFactsHandler_DoesNotCacheErrors(t *testing.T) {
	t.Parallel()
	var hits atomic.Int64
	var mode atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch mode.Load() {
		case 0:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"boom"}`))
		case 1:
			_, _ = w.Write([]byte(`{invalid-json`))
		default:
			_, _ = w.Write([]byte(`{"facts":[{"id":9,"fact_text":"recovered","reinforce_count":1,"created_at":"2026-01-01T03:04:05Z"}],"total":1,"limit":0,"offset":0}`))
		}
	}))
	t.Cleanup(srv.Close)

	cache := newFactsResponseCache(nil)
	handler := factsHandlerWithCache(testClients.brain, srv.URL, cache)

	doGet := func() *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/facts", http.NoBody))
		return rr
	}

	// Upstream 500 is never cached.
	assert.Equal(t, http.StatusInternalServerError, doGet().Code)
	assert.Equal(t, http.StatusInternalServerError, doGet().Code)
	require.Equal(t, int64(2), hits.Load())

	// Upstream 502 (invalid JSON) is never cached.
	mode.Store(1)
	assert.Equal(t, http.StatusBadGateway, doGet().Code)
	assert.Equal(t, http.StatusBadGateway, doGet().Code)
	require.Equal(t, int64(4), hits.Load())

	// Recovery to 200 OK succeeds and caches.
	mode.Store(2)
	rrOK := doGet()
	assert.Equal(t, http.StatusOK, rrOK.Code)
	assert.Contains(t, rrOK.Body.String(), `"recovered"`)
	assert.Equal(t, http.StatusOK, doGet().Code)
	assert.Equal(t, int64(5), hits.Load())

	// Degraded/unreachable response is never cached.
	deadHandler := factsHandlerWithCache(testClients.brain, downServerURL(t), newFactsResponseCache(nil))
	for range 2 {
		rr := httptest.NewRecorder()
		deadHandler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/facts", http.NoBody))
		assert.Equal(t, http.StatusServiceUnavailable, rr.Code)
		assert.Contains(t, rr.Body.String(), `"status":"degraded"`)
	}
}

func TestFactsResponseCache_BoundedEvictionAndConcurrency(t *testing.T) {
	t.Parallel()
	curNow := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)
	cache := newFactsResponseCache(func() time.Time { return curNow })
	cache.maxEntries = 3

	k1 := factsCacheKey{targetURL: "http://brain/facts?q=1"}
	k2 := factsCacheKey{targetURL: "http://brain/facts?q=2"}
	k3 := factsCacheKey{targetURL: "http://brain/facts?q=3"}
	k4 := factsCacheKey{targetURL: "http://brain/facts?q=4"}
	k5 := factsCacheKey{targetURL: "http://brain/facts?q=5"}

	cache.set(k1, factsCacheEntry{rawJSON: []byte(`{"v":1}`)})
	curNow = curNow.Add(time.Second)
	cache.set(k2, factsCacheEntry{rawJSON: []byte(`{"v":2}`)})
	curNow = curNow.Add(time.Second)
	cache.set(k3, factsCacheEntry{rawJSON: []byte(`{"v":3}`)})
	require.Len(t, cache.entries, 3)

	// Updating an existing key keeps capacity at 3 without evicting live keys.
	cache.set(k2, factsCacheEntry{rawJSON: []byte(`{"v":22}`)})
	require.Len(t, cache.entries, 3)
	entry2, ok, stale := cache.get(k2)
	require.True(t, ok)
	assert.False(t, stale)
	assert.Equal(t, `{"v":22}`, string(entry2.rawJSON))

	// Inserting a 4th live key evicts the oldest entry (k1).
	curNow = curNow.Add(time.Second)
	cache.set(k4, factsCacheEntry{rawJSON: []byte(`{"v":4}`)})
	require.Len(t, cache.entries, 3)
	_, ok, stale = cache.get(k1)
	assert.False(t, ok)
	assert.False(t, stale)
	_, ok, stale = cache.get(k4)
	assert.True(t, ok)
	assert.False(t, stale)

	// Advancing past TTL keeps entries serveable as stale within staleTTL.
	curNow = curNow.Add(defaultFactsCacheTTL)
	entry4, ok, stale := cache.get(k4)
	require.True(t, ok)
	assert.True(t, stale)
	assert.Equal(t, `{"v":4}`, string(entry4.rawJSON))

	// Advancing past staleTTL causes hard-expired entries to be purged on insert.
	curNow = curNow.Add(defaultFactsCacheStaleTTL)
	_, ok, stale = cache.get(k4)
	assert.False(t, ok)
	assert.False(t, stale)
	cache.set(k5, factsCacheEntry{rawJSON: []byte(`{"v":5}`)})
	require.Len(t, cache.entries, 1)
	_, ok, stale = cache.get(k5)
	assert.True(t, ok)
	assert.False(t, stale)

	// Concurrent reads and writes remain race-free and bounded.
	raceCache := newFactsResponseCache(nil)
	raceCache.maxEntries = 4
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			k := factsCacheKey{targetURL: fmt.Sprintf("http://brain/facts?q=%d", i)}
			for range 20 {
				raceCache.set(k, factsCacheEntry{rawJSON: []byte(`{}`), gzipJSON: []byte{}})
				raceCache.get(k)
			}
		})
	}
	wg.Wait()
	raceCache.mu.RLock()
	assert.LessOrEqual(t, len(raceCache.entries), raceCache.maxEntries)
	raceCache.mu.RUnlock()
}

func TestEntityGraphHandler_CacheHitGzipAndTTLExpiry(t *testing.T) {
	t.Parallel()
	var hits atomic.Int64
	var version atomic.Int64
	version.Store(1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		v := version.Load()
		resp := fmt.Sprintf(`{"entities":[{"id":%d,"canonical_name":"Entity v%d","kind":"family","aliases":null,"facts":null}],"edges":null,"status":""}`, v, v)
		_, _ = io.WriteString(w, resp)
	}))
	t.Cleanup(srv.Close)

	var clockMu sync.Mutex
	curNow := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)
	cache := newFactsResponseCache(func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curNow
	})
	handler := entityGraphHandlerWithCache(testClients.brain, srv.URL, cache)

	doGet := func(acceptEncoding string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/entities/graph", http.NoBody)
		if acceptEncoding != "" {
			req.Header.Set("Accept-Encoding", acceptEncoding)
		}
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		return rr
	}

	// First request (uncompressed) misses cache, normalizes nil slices/status, and hits upstream.
	rr1 := doGet("")
	assertCachedJSONHeaders(t, rr1, false)
	assert.Contains(t, rr1.Body.String(), `"canonical_name":"Entity v1"`)
	assert.Contains(t, rr1.Body.String(), `"aliases":[]`)
	assert.Contains(t, rr1.Body.String(), `"facts":[]`)
	assert.Contains(t, rr1.Body.String(), `"edges":[]`)
	assert.Contains(t, rr1.Body.String(), `"status":"ok"`)
	require.Equal(t, int64(1), hits.Load())

	// Second request within TTL with gzip serves pre-gzipped body without hitting upstream.
	clockMu.Lock()
	curNow = curNow.Add(defaultFactsCacheTTL - time.Millisecond)
	clockMu.Unlock()
	rr2 := doGet("gzip, deflate")
	assertCachedJSONHeaders(t, rr2, true)
	assert.Equal(t, strings.TrimSpace(rr1.Body.String()), readGzipBody(t, rr2))
	require.Equal(t, int64(1), hits.Load())

	// Advancing into the stale window serves v1 immediately and refreshes asynchronously to v2.
	version.Store(2)
	clockMu.Lock()
	curNow = curNow.Add(time.Millisecond)
	clockMu.Unlock()
	rrStale := doGet("")
	assertCachedJSONHeaders(t, rrStale, false)
	assert.Contains(t, rrStale.Body.String(), `"canonical_name":"Entity v1"`)
	cache.wait()
	require.Equal(t, int64(2), hits.Load())

	rrAfterSWR := doGet("gzip")
	assertCachedJSONHeaders(t, rrAfterSWR, true)
	assert.Contains(t, readGzipBody(t, rrAfterSWR), `"canonical_name":"Entity v2"`)
	require.Equal(t, int64(2), hits.Load())

	// Advancing past staleTTL hard-expires the entry and fetches v3 synchronously.
	version.Store(3)
	clockMu.Lock()
	curNow = curNow.Add(defaultFactsCacheStaleTTL)
	clockMu.Unlock()
	rrHardExpired := doGet("")
	assertCachedJSONHeaders(t, rrHardExpired, false)
	assert.Contains(t, rrHardExpired.Body.String(), `"canonical_name":"Entity v3"`)
	require.Equal(t, int64(3), hits.Load())

	// reset() drops cached entries so the next request fetches upstream again.
	version.Store(4)
	cache.reset()
	rrAfterReset := doGet("gzip")
	assertCachedJSONHeaders(t, rrAfterReset, true)
	assert.Contains(t, readGzipBody(t, rrAfterReset), `"canonical_name":"Entity v4"`)
	require.Equal(t, int64(4), hits.Load())
}

func TestEntityGraphHandler_SharedCacheAcrossMuxPrefixes(t *testing.T) {
	t.Parallel()
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"entities":[{"id":1,"canonical_name":"Shared Entity","kind":"person","aliases":[],"facts":[]}],"edges":[],"status":"ok"}`)
	}))
	t.Cleanup(srv.Close)

	mux := SetupConsoleMux(ConsoleConfig{MemoryURL: srv.URL, TokenPath: testSATokenPath}, nil)

	rr1 := httptest.NewRecorder()
	mux.ServeHTTP(rr1, httptest.NewRequest(http.MethodGet, "/api/entities/graph", http.NoBody))
	require.Equal(t, http.StatusOK, rr1.Code)

	rr2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/console/api/entities/graph", http.NoBody)
	req2.Header.Set("Accept-Encoding", "gzip")
	mux.ServeHTTP(rr2, req2)
	require.Equal(t, http.StatusOK, rr2.Code)
	assert.Equal(t, "gzip", rr2.Header().Get("Content-Encoding"))
	assert.Equal(t, strings.TrimSpace(rr1.Body.String()), readGzipBody(t, rr2))
	assert.Equal(t, int64(1), hits.Load())
}

func TestEntityGraphHandler_DoesNotCacheErrors(t *testing.T) {
	t.Parallel()
	var hits atomic.Int64
	var mode atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch mode.Load() {
		case 0:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"boom"}`))
		case 1:
			_, _ = w.Write([]byte(`{invalid-json`))
		default:
			_, _ = w.Write([]byte(`{"entities":[{"id":9,"canonical_name":"Recovered","kind":"topic","aliases":[],"facts":[]}],"edges":[],"status":"ok"}`))
		}
	}))
	t.Cleanup(srv.Close)

	cache := newFactsResponseCache(nil)
	handler := entityGraphHandlerWithCache(testClients.brain, srv.URL, cache)

	doGet := func() *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/entities/graph", http.NoBody))
		return rr
	}

	// Upstream 500 is never cached.
	assert.Equal(t, http.StatusInternalServerError, doGet().Code)
	assert.Equal(t, http.StatusInternalServerError, doGet().Code)
	require.Equal(t, int64(2), hits.Load())

	// Upstream 502 (invalid JSON) is never cached.
	mode.Store(1)
	assert.Equal(t, http.StatusBadGateway, doGet().Code)
	assert.Equal(t, http.StatusBadGateway, doGet().Code)
	require.Equal(t, int64(4), hits.Load())

	// Recovery to 200 OK succeeds and caches.
	mode.Store(2)
	rrOK := doGet()
	assert.Equal(t, http.StatusOK, rrOK.Code)
	assert.Contains(t, rrOK.Body.String(), `"Recovered"`)
	assert.Equal(t, http.StatusOK, doGet().Code)
	assert.Equal(t, int64(5), hits.Load())

	// Degraded/unreachable response is never cached.
	deadHandler := entityGraphHandlerWithCache(testClients.brain, downServerURL(t), newFactsResponseCache(nil))
	for range 2 {
		rr := httptest.NewRecorder()
		deadHandler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/entities/graph", http.NoBody))
		assert.Equal(t, http.StatusServiceUnavailable, rr.Code)
		assert.Equal(t, `{"entities":[],"edges":[],"status":"degraded"}`, strings.TrimSpace(rr.Body.String()))
	}
}

func TestEntityGraphHandler_ConcurrentAccess(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"entities":[{"id":1,"canonical_name":"Concurrent","kind":"topic","aliases":[],"facts":[]}],"edges":[],"status":"ok"}`)
	}))
	t.Cleanup(srv.Close)

	cache := newFactsResponseCache(nil)
	handler := entityGraphHandlerWithCache(testClients.brain, srv.URL, cache)

	var wg sync.WaitGroup
	for i := range 8 {
		useGzip := i%2 == 0
		wg.Go(func() {
			for range 10 {
				req := httptest.NewRequest(http.MethodGet, "/api/entities/graph", http.NoBody)
				if useGzip {
					req.Header.Set("Accept-Encoding", "gzip")
				}
				rr := httptest.NewRecorder()
				handler.ServeHTTP(rr, req)
				assert.Equal(t, http.StatusOK, rr.Code)
				if useGzip {
					assert.Equal(t, "gzip", rr.Header().Get("Content-Encoding"))
				} else {
					assert.Empty(t, rr.Header().Get("Content-Encoding"))
				}
			}
		})
	}
	wg.Wait()
}

func TestFactsHandler_SWRDeduplicatesConcurrentRefreshes(t *testing.T) {
	t.Parallel()
	var hits atomic.Int64
	var version atomic.Int64
	version.Store(1)

	refreshEntered := make(chan struct{}, 4)
	releaseRefresh := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		v := version.Load()
		if v == 2 {
			refreshEntered <- struct{}{}
			<-releaseRefresh
		}
		w.Header().Set("Content-Type", "application/json")
		resp := fmt.Sprintf(`{"facts":[{"id":%d,"fact_text":"v%d","reinforce_count":1,"created_at":"2026-01-01T03:04:05Z","agent":"aerial"}],"total":1,"limit":0,"offset":0}`, v, v)
		_, _ = io.WriteString(w, resp)
	}))
	t.Cleanup(srv.Close)

	var clockMu sync.Mutex
	curNow := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)
	cache := newFactsResponseCache(func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curNow
	})
	cache.ttl = 5 * time.Second
	cache.staleTTL = 1 * time.Minute
	t.Cleanup(cache.wait)

	handler := factsHandlerWithCache(testClients.brain, srv.URL, cache)

	// Prime cache with v1.
	rrPrime := httptest.NewRecorder()
	handler.ServeHTTP(rrPrime, httptest.NewRequest(http.MethodGet, "/api/facts", http.NoBody))
	require.Equal(t, http.StatusOK, rrPrime.Code)
	require.Contains(t, rrPrime.Body.String(), `"fact_text":"v1"`)
	require.Equal(t, int64(1), hits.Load())

	// Move into stale window and send concurrent requests (including a cancelled caller context).
	version.Store(2)
	clockMu.Lock()
	curNow = curNow.Add(cache.ttl)
	clockMu.Unlock()

	const callers = 5
	recorders := make([]*httptest.ResponseRecorder, callers)
	var wg sync.WaitGroup
	for i := range callers {
		useGzip := i%2 == 0
		cancelCtx := i == 0
		wg.Go(func() {
			ctx, cancel := context.WithCancel(t.Context())
			if cancelCtx {
				cancel()
			} else {
				defer cancel()
			}
			req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/facts", http.NoBody)
			if useGzip {
				req.Header.Set("Accept-Encoding", "gzip")
			}
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, req)
			recorders[i] = rr
		})
	}
	wg.Wait()
	for i, rr := range recorders {
		require.NotNil(t, rr)
		assert.Equal(t, http.StatusOK, rr.Code)
		if i%2 == 0 {
			assert.Equal(t, "gzip", rr.Header().Get("Content-Encoding"))
			assert.Contains(t, readGzipBody(t, rr), `"fact_text":"v1"`)
		} else {
			assert.Contains(t, rr.Body.String(), `"fact_text":"v1"`)
		}
	}

	// Exactly one background refresh must have reached upstream while all callers received v1.
	select {
	case <-refreshEntered:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "expected background refresh to reach upstream")
	}
	close(releaseRefresh)
	cache.wait()
	require.Equal(t, int64(2), hits.Load())

	// Next request serves the refreshed v2 entry without hitting upstream again.
	rrFresh := httptest.NewRecorder()
	reqFresh := httptest.NewRequest(http.MethodGet, "/api/facts", http.NoBody)
	reqFresh.Header.Set("Accept-Encoding", "gzip")
	handler.ServeHTTP(rrFresh, reqFresh)
	assertCachedJSONHeaders(t, rrFresh, true)
	assert.Contains(t, readGzipBody(t, rrFresh), `"fact_text":"v2"`)
	assert.Equal(t, int64(2), hits.Load())
}

func TestFactsHandler_SWRErrorRetainsStaleEntry(t *testing.T) {
	t.Parallel()
	var hits atomic.Int64
	var mode atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch mode.Load() {
		case 0:
			_, _ = io.WriteString(w, `{"facts":[{"id":1,"fact_text":"v1-stale","reinforce_count":1,"created_at":"2026-01-01T03:04:05Z","agent":"aerial"}],"total":1,"limit":0,"offset":0}`)
		case 1:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"error":"boom"}`)
		default:
			_, _ = io.WriteString(w, `{"facts":[{"id":2,"fact_text":"v2-recovered","reinforce_count":1,"created_at":"2026-01-01T03:04:05Z","agent":"aerial"}],"total":1,"limit":0,"offset":0}`)
		}
	}))
	t.Cleanup(srv.Close)

	var clockMu sync.Mutex
	curNow := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)
	cache := newFactsResponseCache(func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curNow
	})
	cache.ttl = 5 * time.Second
	cache.staleTTL = 1 * time.Minute
	t.Cleanup(cache.wait)

	handler := factsHandlerWithCache(testClients.brain, srv.URL, cache)

	doGet := func(acceptEncoding string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/facts", http.NoBody)
		if acceptEncoding != "" {
			req.Header.Set("Accept-Encoding", acceptEncoding)
		}
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, req)
		return rr
	}

	// Prime cache with v1-stale.
	rr1 := doGet("")
	assertCachedJSONHeaders(t, rr1, false)
	require.Contains(t, rr1.Body.String(), `"fact_text":"v1-stale"`)
	require.Equal(t, int64(1), hits.Load())

	// Advance into stale window; background refresh fails with 500 and retains stale v1.
	mode.Store(1)
	clockMu.Lock()
	curNow = curNow.Add(cache.ttl)
	clockMu.Unlock()
	rrErr := doGet("gzip")
	assertCachedJSONHeaders(t, rrErr, true)
	assert.Contains(t, readGzipBody(t, rrErr), `"fact_text":"v1-stale"`)
	cache.wait()
	require.Equal(t, int64(2), hits.Load())

	// Upstream recovers; next stale hit serves v1-stale and refreshes asynchronously to v2-recovered.
	mode.Store(2)
	rrRetained := doGet("gzip")
	assertCachedJSONHeaders(t, rrRetained, true)
	assert.Contains(t, readGzipBody(t, rrRetained), `"fact_text":"v1-stale"`)
	cache.wait()
	require.Equal(t, int64(3), hits.Load())

	rrRecovered := doGet("")
	assertCachedJSONHeaders(t, rrRecovered, false)
	assert.Contains(t, rrRecovered.Body.String(), `"fact_text":"v2-recovered"`)
	assert.Equal(t, int64(3), hits.Load())
}

func TestEntityGraphHandler_SWRDeduplicatesAndRetainsOnError(t *testing.T) {
	t.Parallel()
	var hits atomic.Int64
	var mode atomic.Int32
	refreshEntered := make(chan struct{}, 4)
	releaseRefresh := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		switch mode.Load() {
		case 0:
			_, _ = io.WriteString(w, `{"entities":[{"id":1,"canonical_name":"Graph v1","kind":"family","aliases":[],"facts":[]}],"edges":[],"status":"ok"}`)
		case 1:
			refreshEntered <- struct{}{}
			<-releaseRefresh
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, `{"error":"upstream down"}`)
		default:
			_, _ = io.WriteString(w, `{"entities":[{"id":2,"canonical_name":"Graph v2","kind":"family","aliases":[],"facts":[]}],"edges":[],"status":"ok"}`)
		}
	}))
	t.Cleanup(srv.Close)

	var clockMu sync.Mutex
	curNow := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)
	cache := newFactsResponseCache(func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return curNow
	})
	cache.ttl = 5 * time.Second
	cache.staleTTL = 1 * time.Minute
	t.Cleanup(cache.wait)

	handler := entityGraphHandlerWithCache(testClients.brain, srv.URL, cache)

	// Prime cache with Graph v1.
	rrPrime := httptest.NewRecorder()
	handler.ServeHTTP(rrPrime, httptest.NewRequest(http.MethodGet, "/api/entities/graph", http.NoBody))
	require.Equal(t, http.StatusOK, rrPrime.Code)
	require.Contains(t, rrPrime.Body.String(), `"canonical_name":"Graph v1"`)
	require.Equal(t, int64(1), hits.Load())

	// Concurrent stale hits trigger a single async refresh; upstream error leaves Graph v1 intact.
	mode.Store(1)
	clockMu.Lock()
	curNow = curNow.Add(cache.ttl)
	clockMu.Unlock()

	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			rr := httptest.NewRecorder()
			handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/entities/graph", http.NoBody))
			assert.Equal(t, http.StatusOK, rr.Code)
			assert.Contains(t, rr.Body.String(), `"canonical_name":"Graph v1"`)
		})
	}
	wg.Wait()

	select {
	case <-refreshEntered:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "expected background entity graph refresh to reach upstream")
	}
	close(releaseRefresh)
	cache.wait()
	require.Equal(t, int64(2), hits.Load())

	// Recovery replaces stale entry asynchronously.
	mode.Store(2)
	rrStillStale := httptest.NewRecorder()
	handler.ServeHTTP(rrStillStale, httptest.NewRequest(http.MethodGet, "/api/entities/graph", http.NoBody))
	require.Equal(t, http.StatusOK, rrStillStale.Code)
	assert.Contains(t, rrStillStale.Body.String(), `"canonical_name":"Graph v1"`)
	cache.wait()
	require.Equal(t, int64(3), hits.Load())

	rrFresh := httptest.NewRecorder()
	reqFresh := httptest.NewRequest(http.MethodGet, "/api/entities/graph", http.NoBody)
	reqFresh.Header.Set("Accept-Encoding", "gzip")
	handler.ServeHTTP(rrFresh, reqFresh)
	assertCachedJSONHeaders(t, rrFresh, true)
	assert.Contains(t, readGzipBody(t, rrFresh), `"canonical_name":"Graph v2"`)
	assert.Equal(t, int64(3), hits.Load())
}

func TestFactsResponseCache_ResetDiscardsInFlightRefresh(t *testing.T) {
	t.Parallel()
	curNow := time.Date(2026, 12, 22, 15, 0, 0, 0, time.UTC)
	cache := newFactsResponseCache(func() time.Time { return curNow })
	key := factsCacheKey{targetURL: "http://brain/facts"}

	entered := make(chan struct{})
	release := make(chan struct{})
	var gotDeadline bool
	var ctxErr error

	parentCtx, cancelParent := context.WithCancel(t.Context())
	cancelParent()

	cache.refreshAsync(parentCtx, key, func(bgCtx context.Context) (factsCacheEntry, bool) {
		ctxErr = bgCtx.Err()
		deadline, ok := bgCtx.Deadline()
		gotDeadline = ok && time.Until(deadline) <= defaultFactsCacheRefreshTimeout && time.Until(deadline) > 0
		close(entered)
		<-release
		return factsCacheEntry{rawJSON: []byte(`{"stale_write":true}`)}, true
	})

	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "background refresh did not start")
	}

	cache.mu.RLock()
	origGen := cache.gen
	cache.mu.RUnlock()

	// Call the real reset() while the refresh is blocked and confirm it advances gen and waits.
	resetDone := make(chan struct{})
	go func() {
		cache.reset()
		close(resetDone)
	}()

	require.Eventually(t, func() bool {
		cache.mu.RLock()
		defer cache.mu.RUnlock()
		return cache.gen != origGen
	}, 2*time.Second, time.Millisecond, "reset() did not advance cache generation")

	select {
	case <-resetDone:
		require.FailNow(t, "reset() returned while background refresh was still in flight")
	default:
	}

	close(release)

	select {
	case <-resetDone:
	case <-time.After(2 * time.Second):
		require.FailNow(t, "reset() did not return after background refresh unblocked")
	}
	cache.wait()

	assert.NoError(t, ctxErr, "background refresh context must ignore parent cancellation")
	assert.True(t, gotDeadline, "background refresh context must have a bounded timeout")
	cache.mu.RLock()
	assert.Empty(t, cache.entries, "pre-reset refresh must not repopulate cache after reset")
	assert.Empty(t, cache.refreshing, "refreshing map must be empty after reset")
	cache.mu.RUnlock()
}

func (c *factsResponseCache) wait() {
	c.wg.Wait()
}

func (c *factsResponseCache) reset() {
	c.mu.Lock()
	c.gen++
	clear(c.entries)
	clear(c.refreshing)
	c.mu.Unlock()
	c.wait()
}
