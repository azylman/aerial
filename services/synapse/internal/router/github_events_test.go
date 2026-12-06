package router

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/pkg/pubsub"
	"github.com/azylman/aerial/services/synapse/internal/metrics"
	"github.com/azylman/aerial/services/synapse/internal/model"
	"github.com/azylman/aerial/services/synapse/internal/restateclient"
)

const (
	ownedHead   = "1111111111111111111111111111111111111111"
	ownedBefore = "2222222222222222222222222222222222222222"
	ownedMerge  = "3333333333333333333333333333333333333333"
	ownedThread = "111111111111111111"
	ownedSystem = "999999999999999999"
	ownedPRKey  = "/PRObject/azylman%2Faerial%2342/"
	ownedRepoK  = "/RepoObject/azylman%2Faerial/"
	ownedOther  = "/PRObject/azylman%2Fother-repo%2342/"
	ownedOtherR = "/RepoObject/azylman%2Fother-repo/"
)

// ownedIngress is the hermetic Restate ingress: one-way sends answer 202,
// request-response handlers answer the configured status and body, or the
// per-handler body named by the path's last segment.
type ownedIngress struct {
	mu            sync.Mutex
	paths         []string
	bodies        []string
	sendCode      int
	sendCodes     map[string]int
	callCode      int
	callBody      string
	handlerBodies map[string]string
	callPaths     []string
	callBods      []string
}

func (in *ownedIngress) serve(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		path := r.URL.EscapedPath()
		in.mu.Lock()
		defer in.mu.Unlock()
		if !strings.HasSuffix(path, "/send") {
			in.callPaths = append(in.callPaths, path)
			in.callBods = append(in.callBods, string(raw))
			body := in.callBody
			if hb, ok := in.handlerBodies[path[strings.LastIndex(path, "/")+1:]]; ok {
				body = hb
			}
			w.WriteHeader(in.callCode)
			_, _ = w.Write([]byte(body))
			return
		}
		in.paths = append(in.paths, path)
		in.bodies = append(in.bodies, string(raw))
		code := in.sendCode
		if c, ok := in.sendCodes[path]; ok {
			code = c
		}
		w.WriteHeader(code)
		if code >= 200 && code < 300 {
			_, _ = w.Write([]byte(`{"invocationId":"test-inv","status":"Accepted"}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func (in *ownedIngress) sends() ([]string, []string) {
	in.mu.Lock()
	defer in.mu.Unlock()
	return append([]string(nil), in.paths...), append([]string(nil), in.bodies...)
}

func (in *ownedIngress) calls() []string {
	in.mu.Lock()
	defer in.mu.Unlock()
	return append([]string(nil), in.callPaths...)
}

func (in *ownedIngress) callBodies() []string {
	in.mu.Lock()
	defer in.mu.Unlock()
	return append([]string(nil), in.callBods...)
}

// ownedGitHub serves every GitHub REST read with one body.
func ownedGitHub(t *testing.T, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// ownedHarness wires a server whose every effect boundary records.
type ownedHarness struct {
	srv     *RouterServer
	ingress *ownedIngress
	bus     *mockEventBus
	disp    *mockOutboundDispatcher
}

func newOwnedHarness(t *testing.T, cfg Config, ingress *ownedIngress, ghBody string) *ownedHarness {
	t.Helper()
	cfg.RestateURL = ingress.serve(t)
	if cfg.Bots == nil {
		// Synapse always runs with a bots: block; rows without one get an
		// aerial bot that does not own default work.
		cfg.Bots = map[string]BotConfig{"aerial": {}}
	}
	if cfg.GitHubAPIURL == "" {
		cfg.GitHubAPIURL = ownedGitHub(t, ghBody)
	}
	h := &ownedHarness{srv: NewRouterServer(fixedConfig(cfg), nil), ingress: ingress, bus: &mockEventBus{}, disp: &mockOutboundDispatcher{}}
	h.srv.SetEventBus(h.bus)
	h.srv.SetDispatcher(h.disp)
	return h
}

// effectCount counts lifecycle publishes and outbound dispatches.
func (h *ownedHarness) effectCount() int {
	h.bus.mu.Lock()
	n := 0
	for _, subject := range h.bus.subjects {
		if strings.HasPrefix(subject, pubsub.SubjectAerialPRPrefix) {
			n++
		}
	}
	h.bus.mu.Unlock()
	h.disp.mu.Lock()
	defer h.disp.mu.Unlock()
	return n + len(h.disp.directMessageCalls)
}

// triggerEvents joins the event-trigger publishes as "source:event_type".
func (h *ownedHarness) triggerEvents() string {
	h.bus.mu.Lock()
	defer h.bus.mu.Unlock()
	got := make([]string, 0, len(h.bus.events))
	for _, ev := range h.bus.events {
		got = append(got, ev.Source+":"+ev.EventType)
	}
	return strings.Join(got, ",")
}

// assertEdgeOnly checks the exact Restate sends (each body containing its
// substring) and that synapse performed no effect.
func (h *ownedHarness) assertEdgeOnly(t *testing.T, wantPaths, wantBodies []string) {
	t.Helper()
	paths, bodies := h.ingress.sends()
	require.Equal(t, strings.Join(wantPaths, ","), strings.Join(paths, ","), "sends = %v, want %v", paths, wantPaths)
	for i, sub := range wantBodies {
		assert.Contains(t, bodies[i], sub, "send %d body = %s, want substring %s", i, bodies[i], sub)
	}
	assert.Equal(t, 0, h.effectCount())
}

func ownedCtx() context.Context {
	return restateclient.WithEventIdentity(context.Background(), "github:d1")
}

func prPayloadWithSender(repo, action string, merged bool, branch, body, mergeableState, senderLogin, senderType string) []byte {
	mergeable := "null"
	if mergeableState == "dirty" {
		mergeable = "false"
	}
	return fmt.Appendf(nil, `{"action":%q,"number":42,"before":%q,"pull_request":{"number":42,"title":"Fix it","state":"open","merged":%t,"merge_commit_sha":%q,"mergeable":%s,"mergeable_state":%q,"body":%q,"user":{"login":"dependabot[bot]"},"head":{"ref":%q,"sha":%q,"repo":{"full_name":%q,"fork":false}}},"repository":{"full_name":%q},"sender":{"login":%q,"type":%q}}`,
		action, ownedBefore, merged, ownedMerge, mergeable, mergeableState, body, branch, ownedHead, repo, repo, senderLogin, senderType)
}

func prPayload(repo, action string, merged bool, branch, body, mergeableState string) []byte {
	return prPayloadWithSender(repo, action, merged, branch, body, mergeableState, "dependabot[bot]", "Bot")
}

func checkRunPayload(name, status, conclusion string, withPR bool) []byte {
	return checkRunPayloadTitled(name, status, conclusion, "boom", withPR)
}

func checkRunPayloadTitled(name, status, conclusion, title string, withPR bool) []byte {
	prs := "[]"
	if withPR {
		prs = fmt.Sprintf(`[{"number":42,"head":{"ref":"feat","sha":%q}}]`, ownedHead)
	}
	return fmt.Appendf(nil, `{"action":"completed","check_run":{"name":%q,"head_sha":%q,"status":%q,"conclusion":%q,"html_url":"https://ci/run","output":{"title":%q},"pull_requests":%s},"repository":{"full_name":"azylman/other-repo"}}`,
		name, ownedHead, status, conclusion, title, prs)
}

func workflowRunPayloadAttempt(branch, conclusion string, attempt int, withPR bool) []byte {
	prs := "[]"
	if withPR {
		prs = fmt.Sprintf(`[{"number":42,"head":{"ref":%q,"sha":%q}}]`, branch, ownedHead)
	}
	return fmt.Appendf(nil, `{"action":"completed","workflow_run":{"id":7,"run_attempt":%d,"name":"CI","head_sha":%q,"head_branch":%q,"status":"completed","conclusion":%q,"html_url":"https://ci/wf","pull_requests":%s},"repository":{"full_name":"azylman/other-repo"}}`,
		attempt, ownedHead, branch, conclusion, prs)
}

func workflowRunPayload(branch, conclusion string, withPR bool) []byte {
	return workflowRunPayloadAttempt(branch, conclusion, 1, withPR)
}

func pushPayloadRepo(repo, ref, message string) []byte {
	return fmt.Appendf(nil, `{"ref":%q,"before":%q,"after":%q,"head_commit":{"id":%q,"message":%q},"repository":{"full_name":%q}}`,
		ref, ownedBefore, ownedMerge, ownedMerge, message, repo)
}

func pushPayload(ref, message string) []byte {
	return pushPayloadRepo("azylman/aerial", ref, message)
}

func aerialBody(agent, target string) string {
	return fmt.Sprintf("Body\n<!-- aerial-pr: {\"target_id\":%q,\"bot_id\":%q,\"agent\":%q} -->", target, agent, agent)
}

// TestProcessGitHubEventRestateOwned proves the restate-owned GitHub path is
// a Postgres-free edge: each webhook becomes its PRObject or RepoObject
// sends carrying the rendered facts, with zero registry calls, zero
// lifecycle publishes and zero outbound dispatches.
func TestProcessGitHubEventRestateOwned(t *testing.T) {
	t.Parallel()
	for _, tc := range restateOwnedGitHubCases() {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			code := tc.sendCode
			if code == 0 {
				code = http.StatusAccepted
			}
			ghBody := tc.ghBody
			if ghBody == "" {
				ghBody = "{}"
			}
			h := newOwnedHarness(t, tc.cfg, &ownedIngress{sendCode: code, callCode: http.StatusOK, callBody: "{}", handlerBodies: tc.bodies}, ghBody)
			h.disp.repoKustomizations = tc.repoRefs
			res, err := h.srv.ProcessGitHubEvent(ownedCtx(), tc.event, "d1", tc.body)
			require.Equal(t, tc.wantErr, err != nil, "ProcessGitHubEvent() err = %v, wantErr %v", err, tc.wantErr)
			if tc.sendCode >= 500 {
				failed, terminal := restateSendFailure(err)
				require.True(t, failed, "restateSendFailure() failed, want retryable")
				require.False(t, terminal, "restateSendFailure() terminal, want retryable")
			}
			h.assertEdgeOnly(t, tc.wantPaths, tc.wantBodies)
			if !tc.wantErr {
				assert.Equal(t, tc.wantPRNumber, res.PRNumber)
			}
			assert.Equal(t, tc.wantBusEvent, h.triggerEvents())
		})
	}
}

func assertRestateReadErr(t *testing.T, label string, err error, wantErr, wantTerminal bool) {
	t.Helper()
	require.Equal(t, wantErr, err != nil, "%s err = %v, want err %v", label, err, wantErr)
	failed, terminal := restateSendFailure(err)
	require.Equal(t, wantErr, failed, "restateSendFailure(%s) failed", label)
	require.Equal(t, wantTerminal, terminal, "restateSendFailure(%s) terminal", label)
}

// TestRestateBuildMetadataStore pins the buildmeta store restate-owned
// events use: reads come from PRObject.GetBuildLifecycle, records are
// HandleBuildMetadata sends carrying the optional fact.
func TestRestateBuildMetadataStore(t *testing.T) {
	t.Parallel()
	const lifecycleBody = `{"found":true,"status":"open","head_sha":"h1","merge_sha":"","started":true,"has_build_metadata":true,"build_metadata":{"version":1,"kind":"final","repository":"azylman/aerial","run_id":9,"source_sha":"h1","pr_number":42,"selected":null}}`
	fact := prwire.PRLifecycleEvent{Event: "check_updated", HeadSHA: "h1"}
	tests := []struct {
		name          string
		noURL         bool
		callCode      int
		callBody      string
		fact          *prwire.PRLifecycleEvent
		wantLifecycle model.PRBuildLifecycle
		wantMetaRun   int64
		wantMetaFound bool
		wantReadErr   bool
		wantTerminal  bool
		wantRecordErr bool
		wantSendSub   string
	}{
		{name: "found lifecycle and metadata map through", callCode: 200, callBody: lifecycleBody, fact: &fact, wantLifecycle: model.PRBuildLifecycle{Status: "open", HeadSHA: "h1", Started: true}, wantMetaRun: 9, wantMetaFound: true, wantSendSub: `"facts":[{"event":"check_updated"`},
		{name: "unknown pr reads zero", callCode: 200, callBody: `{"found":false}`, wantSendSub: `"build_metadata":{"version":0`},
		{name: "read failure surfaces as retryable", callCode: http.StatusInternalServerError, callBody: "boom", wantReadErr: true, wantSendSub: `"build_metadata":{"version":0`},
		{name: "client error surfaces as terminal", callCode: http.StatusNotFound, callBody: `{"message":"not found"}`, wantReadErr: true, wantTerminal: true, wantSendSub: `"build_metadata":{"version":0`},
		{name: "no restate url fails every call as retryable", noURL: true, wantReadErr: true, wantRecordErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ingress := &ownedIngress{sendCode: http.StatusAccepted, callCode: tc.callCode, callBody: tc.callBody}
			cfg := Config{}
			if !tc.noURL {
				cfg.RestateURL = ingress.serve(t)
			}
			srv := NewRouterServer(fixedConfig(cfg), nil)
			store := restateBuildMetadataStore{srv: srv, fact: tc.fact}
			ctx := ownedCtx()
			lc, lcErr := store.LoadPRBuildLifecycle(ctx, "azylman/aerial", 42)
			m, found, mErr := store.LoadPRBuildMetadata(ctx, "azylman/aerial", 42)
			assertRestateReadErr(t, "LoadPRBuildLifecycle", lcErr, tc.wantReadErr, tc.wantTerminal)
			assertRestateReadErr(t, "LoadPRBuildMetadata", mErr, tc.wantReadErr, tc.wantTerminal)
			require.Equal(t, tc.wantLifecycle, lc, "reads = %+v / %v run %d, want %+v / %v run %d", lc, found, m.RunID, tc.wantLifecycle, tc.wantMetaFound, tc.wantMetaRun)
			require.Equal(t, tc.wantMetaFound, found, "reads = %+v / %v run %d, want %+v / %v run %d", lc, found, m.RunID, tc.wantLifecycle, tc.wantMetaFound, tc.wantMetaRun)
			require.Equal(t, tc.wantMetaRun, m.RunID, "reads = %+v / %v run %d, want %+v / %v run %d", lc, found, m.RunID, tc.wantLifecycle, tc.wantMetaFound, tc.wantMetaRun)
			updated, err := store.RecordPRBuildMetadata(ctx, "azylman/aerial", 42, prwire.BuildMetadata{SourceSHA: "h1"})
			require.Equal(t, tc.wantRecordErr, err != nil, "RecordPRBuildMetadata() = %v, %v, want err %v", updated, err, tc.wantRecordErr)
			require.NotEqual(t, tc.wantRecordErr, updated, "RecordPRBuildMetadata() = %v, %v, want err %v", updated, err, tc.wantRecordErr)
			if tc.wantSendSub == "" {
				return
			}
			paths, bodies := ingress.sends()
			require.Len(t, paths, 1, "sends = %v %v, want HandleBuildMetadata with %s", paths, bodies, tc.wantSendSub)
			require.Equal(t, ownedPRKey+"HandleBuildMetadata/send", paths[0], "sends = %v %v, want HandleBuildMetadata with %s", paths, bodies, tc.wantSendSub)
			require.Contains(t, bodies[0], tc.wantSendSub, "sends = %v %v, want HandleBuildMetadata with %s", paths, bodies, tc.wantSendSub)
		})
	}
}

// TestRestateOwnedBuildMetadataPaths pins the restate-owned metadata entry
// points that resolve no PR or no producer workflow: they send nothing.
func TestRestateOwnedBuildMetadataPaths(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		event string
		body  []byte
	}{
		{name: "metadata check for a repo without a producer workflow", event: ghEventCheckRun, body: []byte(`{"action":"completed","check_run":{"name":"` + model.BuildMetadataCheckName + `","head_sha":"` + ownedHead + `","pull_requests":[{"number":42}]},"repository":{"full_name":"azylman/other-repo"}}`)},
		{name: "metadata check with no resolvable pr", event: ghEventCheckRun, body: []byte(`{"action":"completed","check_run":{"name":"` + model.BuildMetadataCheckName + `","head_sha":"` + ownedHead + `","pull_requests":[]},"repository":{"full_name":"azylman/aerial"}}`)},
		{name: "metadata check whose pr restate does not know", event: ghEventCheckRun, body: []byte(`{"action":"completed","check_run":{"name":"` + model.BuildMetadataCheckName + `","head_sha":"` + ownedHead + `","pull_requests":[{"number":42}]},"repository":{"full_name":"azylman/aerial"}}`)},
		{name: "producer workflow run of an unknown pr", event: ghEventWorkflowRun, body: []byte(`{"action":"in_progress","workflow_run":{"id":7,"run_attempt":2,"name":"Docker","path":".github/workflows/docker-publish.yml","head_sha":"` + ownedHead + `","head_branch":"feat","status":"in_progress","pull_requests":[{"number":42}]},"repository":{"full_name":"azylman/aerial"}}`)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newOwnedHarness(t, Config{}, &ownedIngress{sendCode: http.StatusAccepted, callCode: http.StatusOK, callBody: `{"found":false}`}, "[]")
			_, err := h.srv.ProcessGitHubEvent(ownedCtx(), tc.event, "d1", tc.body)
			require.NoError(t, err, "ProcessGitHubEvent()")
			paths, bodies := h.ingress.sends()
			require.Empty(t, paths, "sends")
			require.Empty(t, bodies, "send bodies")
		})
	}
}

func TestProcessOwnedBuildMetadataCheck_MissingAndTransientErrors(t *testing.T) {
	t.Parallel()
	const runJSON = `{"id":7,"run_number":1,"run_attempt":1,"path":".github/workflows/ci.yml","event":"pull_request","head_sha":"` + ownedHead + `","head_branch":"feat","status":"completed","conclusion":"success","repository":{"full_name":"azylman/aerial"}}`
	body := []byte(`{"action":"completed","check_run":{"name":"` + model.BuildMetadataCheckName + `","head_sha":"` + ownedHead + `","status":"completed","conclusion":"success","pull_requests":[{"number":42}]},"repository":{"full_name":"azylman/aerial"}}`)

	tests := []struct {
		name     string
		ghStatus int
		wantErr  bool
	}{
		{name: "missing build metadata warns and succeeds without retry", ghStatus: http.StatusOK, wantErr: false},
		{name: "transient github api error returns error for retry", ghStatus: http.StatusBadGateway, wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.ghStatus != http.StatusOK {
					w.WriteHeader(tc.ghStatus)
					return
				}
				var writeErr error
				switch r.URL.Path {
				case "/repos/azylman/aerial/actions/runs":
					_, writeErr = w.Write([]byte(`{"workflow_runs":[` + runJSON + `]}`))
				case "/repos/azylman/aerial/actions/runs/7":
					_, writeErr = w.Write([]byte(runJSON))
				case "/repos/azylman/aerial/commits/" + ownedHead + "/check-runs":
					_, writeErr = w.Write([]byte(`{"check_runs":[]}`))
				default:
					w.WriteHeader(http.StatusNotFound)
				}
				assert.NoError(t, writeErr)
			}))
			defer ghSrv.Close()

			h := newOwnedHarness(t, Config{GitHubAPIURL: ghSrv.URL}, &ownedIngress{
				sendCode: http.StatusAccepted,
				callCode: http.StatusOK,
				callBody: `{"found":true,"status":"open","head_sha":"` + ownedHead + `"}`,
			}, "")
			_, err := h.srv.ProcessGitHubEvent(ownedCtx(), ghEventCheckRun, "d1", body)
			require.Equal(t, tc.wantErr, err != nil, "ProcessGitHubEvent() err = %v, wantErr %v", err, tc.wantErr)
			paths, bodies := h.ingress.sends()
			require.Empty(t, paths, "sends")
			require.Empty(t, bodies, "send bodies")
		})
	}
}

func TestRefreshOwnedWorkflowRunBuildMetadata(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		repo      string
		path      string
		event     string
		wantCalls bool
	}{
		{name: "aerial pr split ci workflow refreshes", repo: "azylman/aerial", path: ".github/workflows/ci.yml", event: "pull_request", wantCalls: true},
		{name: "aerial pr docker-publish ignored", repo: "azylman/aerial", path: ".github/workflows/docker-publish.yml", event: "pull_request", wantCalls: false},
		{name: "aerial main push ci workflow ignored", repo: "azylman/aerial", path: ".github/workflows/ci.yml", event: "push", wantCalls: false},
		{name: "aerial main push docker-publish refreshes", repo: "azylman/aerial", path: ".github/workflows/docker-publish.yml", event: "push", wantCalls: true},
		{name: "aerial unrelated workflow ignored", repo: "azylman/aerial", path: ".github/workflows/zizmor.yml", event: "pull_request", wantCalls: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newOwnedHarness(t, Config{}, &ownedIngress{sendCode: http.StatusAccepted, callCode: http.StatusOK, callBody: `{"found":false}`}, "[]")
			var p GitHubWorkflowRunPayload
			p.WorkflowRun.ID = 7
			p.WorkflowRun.RunAttempt = 1
			p.WorkflowRun.Path = tc.path
			p.WorkflowRun.Event = tc.event
			p.WorkflowRun.HeadSHA = ownedHead
			res := &ResolvedGitHubEvent{Repo: tc.repo, PRNumber: 42, HeadSHA: ownedHead}
			require.NoError(t, h.srv.refreshOwnedWorkflowRunBuildMetadata(ownedCtx(), p, res))
			require.Equal(t, tc.wantCalls, len(h.ingress.calls()) > 0)
		})
	}
}

// restateOwnedGitHubCase is one restate-owned webhook and the exact Restate
// sends it must produce.
type restateOwnedGitHubCase struct {
	name       string
	cfg        Config
	event      string
	body       []byte
	ghBody     string
	bodies     map[string]string
	repoRefs   map[string][]fluxKustomizationRef
	sendCode   int
	wantErr    bool
	wantPaths  []string
	wantBodies []string
	// wantPRNumber is the resolved PR of a successful event.
	wantPRNumber int
	// wantBusEvent is the exact "source:event_type" trigger list fired on
	// the event bus ("" when no trigger fires).
	wantBusEvent string
}

func restateOwnedGitHubCases() []restateOwnedGitHubCase {
	cases := append(restateOwnedPullRequestCases(), restateOwnedAutoMergeCases()...)
	cases = append(cases, restateOwnedPullRequestSecurityCases()...)
	return append(cases, restateOwnedCheckAndPushCases()...)
}

// restateOwnedPullRequestCases covers pull_request rows.
func restateOwnedPullRequestCases() []restateOwnedGitHubCase {
	return []restateOwnedGitHubCase{
		{
			name: "opened claims the body owner and carries the opened fact", wantPRNumber: 42, event: ghEventPullRequest,
			body:      prPayload("azylman/aerial", ghActionOpened, false, "feat", aerialBody("aerial", ownedThread), ""),
			wantPaths: []string{ownedPRKey + "HandleSelfRegistered/send", ownedPRKey + "HandleOpened/send"},
			wantBodies: []string{
				`"title":"Fix it","gate_generation":0,"reopen_epoch":0,"unmanaged":false,"build_id":"","target_id":"` + ownedThread + `"}`,
				`"pr_number":42,"agent":"aerial","head_sha"`,
			},
		},
		{
			name: "opened fact renders the target and title", wantPRNumber: 42, event: ghEventPullRequest,
			body:      prPayload("azylman/aerial", ghActionOpened, false, "feat", aerialBody("aerial", ownedThread), ""),
			wantPaths: []string{ownedPRKey + "HandleSelfRegistered/send", ownedPRKey + "HandleOpened/send"}, wantBodies: []string{`"target_id":"` + ownedThread + `"`, `"event":"opened","repo":"azylman/aerial","pr_number":42,"branch":"feat","head_sha":"` + ownedHead + `","title":"Fix it","target_id":"` + ownedThread + `","status":"open"`},
		},
		{
			name: "body-free pr with branch target self-registers and carries opened fact", wantPRNumber: 42, event: ghEventPullRequest, cfg: Config{Bots: defaultOwnerBots},
			body:      prPayload("azylman/aerial", ghActionOpened, false, "feat/aerial-pr-t111111111111111111-a1b2c3", "Body without trailer", ""),
			wantPaths: []string{ownedPRKey + "HandleSelfRegistered/send", ownedPRKey + "HandleOpened/send"},
			wantBodies: []string{
				`"branch":"feat/aerial-pr-t111111111111111111-a1b2c3","title":"Fix it","gate_generation":0,"reopen_epoch":0,"unmanaged":false,"build_id":"","target_id":"111111111111111111"}`,
				`"facts":[{"event":"opened","repo":"azylman/aerial","pr_number":42,"branch":"feat/aerial-pr-t111111111111111111-a1b2c3","head_sha":"` + ownedHead + `","title":"Fix it","target_id":"111111111111111111"`,
			},
		},
		{
			name: "body-free chunk pr without branch target falls back to system channel", wantPRNumber: 42, event: ghEventPullRequest, cfg: Config{Bots: defaultOwnerBots, SystemChannelID: ownedSystem},
			body:      prPayload("azylman/aerial", ghActionOpened, false, "feat/aerial-pr-"+("van"+"adis")+"-c1-a1b2c3", "Body without trailer", ""),
			wantPaths: []string{ownedPRKey + "HandleSelfRegistered/send", ownedPRKey + "HandleOpened/send"},
			wantBodies: []string{
				`"branch":"feat/aerial-pr-` + ("van" + "adis") + `-c1-a1b2c3","title":"Fix it","gate_generation":0,"reopen_epoch":0,"unmanaged":false,"build_id":"","target_id":"` + ownedSystem + `"}`,
				`"facts":[{"event":"opened","repo":"azylman/aerial","pr_number":42,"branch":"feat/aerial-pr-` + ("van" + "adis") + `-c1-a1b2c3","head_sha":"` + ownedHead + `","title":"Fix it","target_id":"` + ownedSystem + `"`,
			},
		},
		{
			name: "default-owned dependabot pr gets the system channel target", wantPRNumber: 42, event: ghEventPullRequest, cfg: Config{Bots: defaultOwnerBots, SystemChannelID: ownedSystem},
			body:       prPayload("azylman/aerial", "reopened", false, "dependabot/go/x", "", ""),
			wantPaths:  []string{ownedPRKey + "HandleSelfRegistered/send", ownedPRKey + "HandleReopened/send"},
			wantBodies: []string{`"title":"Fix it","gate_generation":0,"reopen_epoch":0,"unmanaged":false,"build_id":"","target_id":"` + ownedSystem + `"}`, `"title":"Fix it","gate_generation":0,"reopen_epoch":0,"unmanaged":false,"build_id":""}`},
		},
		{
			name: "default-owned dependabot opened registers with the system channel and title", wantPRNumber: 42, event: ghEventPullRequest, cfg: Config{Bots: defaultOwnerBots, SystemChannelID: ownedSystem},
			body:      prPayload("azylman/aerial", ghActionOpened, false, "dependabot/go/x", "", ""),
			wantPaths: []string{ownedPRKey + "HandleSelfRegistered/send", ownedPRKey + "HandleOpened/send"},
			wantBodies: []string{
				`"branch":"dependabot/go/x","title":"Fix it","gate_generation":0,"reopen_epoch":0,"unmanaged":false,"build_id":"","target_id":"` + ownedSystem + `"}`,
				`"title":"","gate_generation":0,"reopen_epoch":0,"unmanaged":false,"build_id":"","facts":[{"event":"opened","repo":"azylman/aerial","pr_number":42,"branch":"dependabot/go/x","head_sha":"` + ownedHead + `","title":"Fix it","target_id":"` + ownedSystem + `"`,
			},
		},
		{
			name: "self-registration send failure retries before the opened event", event: ghEventPullRequest, cfg: Config{Bots: defaultOwnerBots, SystemChannelID: ownedSystem}, sendCode: http.StatusServiceUnavailable, wantErr: true,
			body:      prPayload("azylman/aerial", ghActionOpened, false, "dependabot/go/x", "", ""),
			wantPaths: []string{ownedPRKey + "HandleSelfRegistered/send"},
		},
		{
			name: "default-owned dependabot merge does not register", wantPRNumber: 42, wantBusEvent: "github:pr_merged", event: ghEventPullRequest, cfg: Config{Bots: defaultOwnerBots, SystemChannelID: ownedSystem},
			body:      prPayload("azylman/aerial", ghActionClosed, true, "dependabot/go/x", "", ""),
			wantPaths: []string{ownedPRKey + "HandleMerged/send"}, wantBodies: []string{`"title":"","gate_generation":0`},
		},
		{
			name: "metadata merge registers before the merge", wantPRNumber: 42, wantBusEvent: "github:pr_merged", event: ghEventPullRequest,
			body:      prPayload("azylman/aerial", ghActionClosed, true, "feat", aerialBody("aerial", ownedThread), ""),
			wantPaths: []string{ownedPRKey + "HandleSelfRegistered/send", ownedPRKey + "HandleMerged/send"}, wantBodies: []string{`"target_id":"` + ownedThread + `"`, `"title":"","gate_generation":0`},
		},
		{
			name: "metadata unmerged close neither registers nor fills the title", wantPRNumber: 42, event: ghEventPullRequest,
			body:      prPayload("azylman/aerial", ghActionClosed, false, "feat", aerialBody("aerial", ownedThread), ""),
			wantPaths: []string{ownedPRKey + "HandleClosed/send"}, wantBodies: []string{`"title":"","gate_generation":0`},
		},
		{
			name: "metadata labeled action still registers", wantPRNumber: 42, event: ghEventPullRequest,
			body:      prPayload("azylman/aerial", "labeled", false, "feat", aerialBody("aerial", ownedThread), ""),
			wantPaths: []string{ownedPRKey + "HandleSelfRegistered/send"}, wantBodies: []string{`"target_id":"` + ownedThread + `"`},
		},
		{
			name: "headless metadata without a system channel sends no target", wantPRNumber: 42, event: ghEventPullRequest,
			body:      prPayload("azylman/aerial", "reopened", false, "feat", aerialBody("aerial", "headless:abc"), ""),
			wantPaths: []string{ownedPRKey + "HandleReopened/send"}, wantBodies: []string{`"pr_number":42,"agent":"aerial","head_sha"`},
		},
		{
			name: "ready_for_review triggers repo auto-update cascade", wantPRNumber: 42, event: ghEventPullRequest,
			cfg:        Config{AutoUpdatePRAuthors: []string{"dependabot[bot]"}},
			body:       prPayload("azylman/aerial", "ready_for_review", false, "feat", "", ""),
			wantPaths:  []string{ownedPRKey + "HandleReadyForReview/send", ownedRepoK + "HandleAutoUpdate/send"},
			wantBodies: []string{`"pr_number":42,"head_sha":"` + ownedHead + `"`, `"pr_number":42,"head_sha":"` + ownedHead + `","check_name":"ready_for_review:d1","auto_update":{"authors":["dependabot[bot]"]}}`},
		},
		{
			name: "ready_for_review without a head skips auto-update", wantPRNumber: 42, event: ghEventPullRequest,
			body:      []byte(`{"action":"ready_for_review","number":42,"pull_request":{"number":42,"head":{"ref":"feat","sha":""}},"repository":{"full_name":"azylman/aerial"}}`),
			wantPaths: []string{ownedPRKey + "HandleReadyForReview/send"},
		},
		{
			name: "synchronize carries the compare-and-set head and fact", wantPRNumber: 42, event: ghEventPullRequest,
			body:      prPayload("azylman/aerial", ghActionSynchronize, false, "feat", "", ""),
			wantPaths: []string{ownedPRKey + "HandleSynchronized/send"}, wantBodies: []string{`"before_sha":"` + ownedBefore + `"`},
		},
		{
			name: "merged close carries the merge sha and merged fact", wantPRNumber: 42, wantBusEvent: "github:pr_merged", event: ghEventPullRequest,
			body:      prPayload("azylman/aerial", ghActionClosed, true, "feat", "", ""),
			wantPaths: []string{ownedPRKey + "HandleMerged/send"}, wantBodies: []string{`"event":"merged","repo":"azylman/aerial","pr_number":42,"branch":"feat","head_sha":"` + ownedHead + `","merge_sha":"` + ownedMerge + `"`},
		},
		{
			name: "unmerged close carries the closed fact", wantPRNumber: 42, event: ghEventPullRequest,
			body:      prPayload("azylman/aerial", ghActionClosed, false, "feat", "", ""),
			wantPaths: []string{ownedPRKey + "HandleClosed/send"}, wantBodies: []string{`"event":"closed_unmerged"`},
		},
		{
			name: "reopened without a head sends nothing", wantPRNumber: 42, event: ghEventPullRequest,
			body: []byte(`{"action":"reopened","number":42,"pull_request":{"number":42,"head":{"ref":"feat","sha":""}},"repository":{"full_name":"azylman/aerial"}}`),
		},
		{
			name: "foreign bot pr sends nothing", wantPRNumber: 42, event: ghEventPullRequest, cfg: Config{Bots: map[string]BotConfig{"aerial": {}}},
			body: prPayload("azylman/aerial", ghActionOpened, false, "feat", aerialBody("other-bot", ownedThread), ""),
		},
		{
			name: "edited action sends nothing", wantPRNumber: 42, event: ghEventPullRequest,
			body: prPayload("azylman/aerial", "edited", false, "feat", "", ""),
		},
		{
			name: "collaborator failure sends the failure and the rendered dm", wantPRNumber: 42, wantBusEvent: "github:ci_failed", event: ghEventCheckRun,
			cfg:       Config{CollaboratorCIAlerts: []CollaboratorCIAlertRule{{Repo: "azylman/other-repo", ChannelID: "555555555555555555", Authors: map[string]string{"alice": "<@1>"}}}},
			ghBody:    `{"number":42,"state":"open","title":"T","user":{"login":"alice"},"head":{"ref":"feat","sha":"` + ownedHead + `"}}`,
			body:      checkRunPayload("lint", "completed", "failure", true),
			wantPaths: []string{ownedOther + "HandleCheckFailed/send", ownedOtherR + "HandleAutoUpdate/send", ownedOther + "HandleCollaboratorAlert/send"}, wantBodies: []string{`"event":"ci_failed"`, `"auto_update":`, `"unmanaged":true`},
		},
	}
}

func restateOwnedAutoMergeCases() []restateOwnedGitHubCase {
	return []restateOwnedGitHubCase{
		{
			name: "auto merge conflict sends the conflict fact", wantPRNumber: 42, event: ghEventPullRequest,
			body:      prPayload("azylman/aerial", "auto_merge_disabled", false, "feat", "", "dirty"),
			wantPaths: []string{ownedPRKey + "HandleConflict/send"}, wantBodies: []string{`"event":"conflict"`},
		},
		{
			name: "collaborator auto merge conflict carries the rendered dm", wantPRNumber: 42, event: ghEventPullRequest,
			cfg:       Config{CollaboratorCIAlerts: []CollaboratorCIAlertRule{{Repo: "azylman/aerial", ChannelID: "555555555555555555", Authors: map[string]string{"dependabot[bot]": "<@1>"}}}},
			body:      prPayload("azylman/aerial", "auto_merge_disabled", false, "feat", "", "dirty"),
			wantPaths: []string{ownedPRKey + "HandleCollaboratorAlert/send"}, wantBodies: []string{`"kind":"eri_direct_message","channel_id":"555555555555555555"`},
		},
		{
			name: "human auto merge without a conflict sends nothing", wantPRNumber: 42, event: ghEventPullRequest,
			body: prPayloadWithSender("azylman/aerial", "auto_merge_disabled", false, "feat", "", "clean", "azylman", "User"),
		},
		{
			name: "human auto merge disabled by rule violation forwards disarm", wantPRNumber: 42, event: ghEventPullRequest,
			ghBody:     `{"data":{"repository":{"pullRequest":{"timelineItems":{"nodes":[{"reasonCode":"repository_rule_violation"}]}}}}}`,
			body:       prPayloadWithSender("azylman/aerial", "auto_merge_disabled", false, "feat", "", "clean", "azylman", "User"),
			wantPaths:  []string{ownedPRKey + "HandleAutoMergeDisarmed/send"},
			wantBodies: []string{`"repo":"azylman/aerial","pr_number":42,"head_sha":"` + ownedHead + `"`},
		},
		{
			name: "human auto merge disabled by user sends nothing", wantPRNumber: 42, event: ghEventPullRequest,
			ghBody: `{"data":{"repository":{"pullRequest":{"timelineItems":{"nodes":[{"reasonCode":"disabled_by_user"}]}}}}}`,
			body:   prPayloadWithSender("azylman/aerial", "auto_merge_disabled", false, "feat", "", "clean", "azylman", "User"),
		},
		{
			name: "human auto merge graphql api error fails closed", wantPRNumber: 42, event: ghEventPullRequest,
			ghBody: `{"errors":[{"message":"forbidden"}]}`,
			body:   prPayloadWithSender("azylman/aerial", "auto_merge_disabled", false, "feat", "", "clean", "azylman", "User"),
		},
		{
			name: "human auto merge graphql http error fails closed", wantPRNumber: 42, event: ghEventPullRequest,
			cfg:  Config{GitHubAPIURL: "http://127.0.0.1:1"},
			body: prPayloadWithSender("azylman/aerial", "auto_merge_disabled", false, "feat", "", "clean", "azylman", "User"),
		},
		{
			name: "bot auto merge without a conflict forwards disarm by type", wantPRNumber: 42, event: ghEventPullRequest,
			body:       prPayloadWithSender("azylman/aerial", "auto_merge_disabled", false, "feat", "", "clean", "github-actions", "Bot"),
			wantPaths:  []string{ownedPRKey + "HandleAutoMergeDisarmed/send"},
			wantBodies: []string{`"repo":"azylman/aerial","pr_number":42,"head_sha":"` + ownedHead + `"`},
		},
		{
			name: "bot auto merge without a conflict forwards disarm by login suffix", wantPRNumber: 42, event: ghEventPullRequest,
			body:       prPayloadWithSender("azylman/aerial", "auto_merge_disabled", false, "feat", "", "clean", "dependabot[bot]", ""),
			wantPaths:  []string{ownedPRKey + "HandleAutoMergeDisarmed/send"},
			wantBodies: []string{`"repo":"azylman/aerial","pr_number":42,"head_sha":"` + ownedHead + `"`},
		},
	}
}

func restateOwnedPullRequestSecurityCases() []restateOwnedGitHubCase {
	return []restateOwnedGitHubCase{
		{
			name: "fork pr with aerial metadata does not self-register", wantPRNumber: 42, event: ghEventPullRequest, cfg: Config{Bots: defaultOwnerBots, GitHubOwner: "azylman"},
			body:       []byte(`{"action":"opened","number":42,"pull_request":{"number":42,"title":"Fork PR","state":"open","body":` + fmt.Sprintf("%q", aerialBody("aerial", ownedThread)) + `,"user":{"login":"azylman"},"head":{"ref":"feat","sha":"` + ownedHead + `","repo":{"full_name":"evil/aerial","fork":true}}},"repository":{"full_name":"azylman/aerial"},"sender":{"login":"azylman"}}`),
			wantPaths:  []string{ownedPRKey + "HandleOpened/send"},
			wantBodies: []string{`"event":"opened"`},
		},
		{
			name: "deleted fork pr with null head repo does not self-register", wantPRNumber: 42, event: ghEventPullRequest, cfg: Config{Bots: defaultOwnerBots, GitHubOwner: "azylman"},
			body:       []byte(`{"action":"opened","number":42,"pull_request":{"number":42,"title":"Deleted fork","state":"open","body":` + fmt.Sprintf("%q", aerialBody("aerial", ownedThread)) + `,"user":{"login":"azylman"},"head":{"ref":"feat","sha":"` + ownedHead + `","repo":null}},"repository":{"full_name":"azylman/aerial"},"sender":{"login":"azylman"}}`),
			wantPaths:  []string{ownedPRKey + "HandleOpened/send"},
			wantBodies: []string{`"event":"opened"`},
		},
		{
			name: "untrusted author on same-repo pr with aerial metadata does not self-register", wantPRNumber: 42, event: ghEventPullRequest, cfg: Config{Bots: defaultOwnerBots, GitHubOwner: "azylman"},
			body:       []byte(`{"action":"opened","number":42,"pull_request":{"number":42,"title":"Untrusted PR","state":"open","body":` + fmt.Sprintf("%q", aerialBody("aerial", ownedThread)) + `,"user":{"login":"evil-user"},"head":{"ref":"feat","sha":"` + ownedHead + `","repo":{"full_name":"azylman/aerial","fork":false}}},"repository":{"full_name":"azylman/aerial"},"sender":{"login":"evil-user"}}`),
			wantPaths:  []string{ownedPRKey + "HandleOpened/send"},
			wantBodies: []string{`"event":"opened"`},
		},
		{
			name: "fork pr with dependabot branch does not self-register", wantPRNumber: 42, event: ghEventPullRequest, cfg: Config{Bots: defaultOwnerBots, SystemChannelID: ownedSystem},
			body:       []byte(`{"action":"opened","number":42,"pull_request":{"number":42,"title":"Bump","state":"open","user":{"login":"dependabot[bot]"},"head":{"ref":"dependabot/go/x","sha":"` + ownedHead + `","repo":{"full_name":"evil/aerial","fork":true}}},"repository":{"full_name":"azylman/aerial"},"sender":{"login":"dependabot[bot]"}}`),
			wantPaths:  []string{ownedPRKey + "HandleOpened/send"},
			wantBodies: []string{`"event":"opened"`},
		},
		{
			name: "same-repo pr in forked repository with matching full_name self-registers", wantPRNumber: 42, event: ghEventPullRequest, cfg: Config{Bots: defaultOwnerBots, GitHubOwner: "azylman"},
			body:       []byte(`{"action":"opened","number":42,"pull_request":{"number":42,"title":"Forked repo PR","state":"open","body":` + fmt.Sprintf("%q", aerialBody("aerial", ownedThread)) + `,"user":{"login":"azylman"},"head":{"ref":"feat","sha":"` + ownedHead + `","repo":{"full_name":"azylman/aerial","fork":true}}},"repository":{"full_name":"azylman/aerial"},"sender":{"login":"azylman"}}`),
			wantPaths:  []string{ownedPRKey + "HandleSelfRegistered/send", ownedPRKey + "HandleOpened/send", ownedPRKey + "HandleApprovalPassed/send"},
			wantBodies: []string{`"target_id":"` + ownedThread + `"`, `"event":"opened"`, `"head_sha":"` + ownedHead + `"`},
		},
	}
}

// restateOwnedCheckAndPushCases covers check_run, workflow_run, push and
// the generic webhook rows.
func restateOwnedCheckAndPushCases() []restateOwnedGitHubCase {
	return append(restateOwnedCheckCases(), restateOwnedPushCases()...)
}

func restateOwnedCheckCases() []restateOwnedGitHubCase {
	return []restateOwnedGitHubCase{
		{
			name: "check failure on a pr carries the ci_failed fact", wantPRNumber: 42, wantBusEvent: "github:ci_failed", event: ghEventCheckRun,
			body:      checkRunPayload("lint", "completed", "failure", true),
			wantPaths: []string{ownedOther + "HandleCheckFailed/send", ownedOtherR + "HandleAutoUpdate/send"}, wantBodies: []string{`"event":"ci_failed","repo":"azylman/other-repo","pr_number":42,"branch":"feat","head_sha":"` + ownedHead + `"`},
		},
		{
			name: "check success records status, recovery, pass and only-if-blocked auto-update", wantPRNumber: 42, wantBusEvent: "github:ci_passed", event: ghEventCheckRun,
			body:       checkRunPayload("lint", "completed", "success", true),
			wantPaths:  []string{ownedOther + "HandleCheckStatus/send", ownedOther + "HandleCIRecovered/send", ownedOther + "HandleCheckPassed/send", ownedOtherR + "HandleAutoUpdate/send"},
			wantBodies: []string{`"check_state":"passed"`, `"event":"synchronize"`, `"check_name":"lint"`, `"only_if_blocked":true`},
		},
		{
			name: "recovered check success carries the auto-update policy for PRObject and only-if-blocked auto-update", wantPRNumber: 42, wantBusEvent: "github:ci_passed", event: ghEventCheckRun, cfg: Config{AutoUpdatePRAuthors: []string{"dependabot[bot]"}},
			body:       checkRunPayload("lint", "completed", "success", true),
			wantPaths:  []string{ownedOther + "HandleCheckStatus/send", ownedOther + "HandleCIRecovered/send", ownedOther + "HandleCheckPassed/send", ownedOtherR + "HandleAutoUpdate/send"},
			wantBodies: []string{`"check_state":"passed"`, `"auto_update":{"authors":["dependabot[bot]"]}`, `"check_name":"lint"`, `"only_if_blocked":true`},
		},
		{
			name: "build-metadata check success does not emit only-if-blocked auto-update", event: ghEventCheckRun,
			body: checkRunPayload("build-metadata", "completed", "success", true),
		},
		{
			name: "gate success triggers the auto-update cascade directly", wantPRNumber: 42, wantBusEvent: "github:ci_passed", event: ghEventCheckRun,
			body:       checkRunPayload("CI Gate", "completed", "success", true),
			wantPaths:  []string{ownedOther + "HandleCIRecovered/send", ownedOther + "HandleCheckPassed/send", ownedOtherR + "HandleAutoUpdate/send"},
			wantBodies: []string{`"facts":[{"event":"synchronize"`, `"check_name":"CI Gate"`, `"pr_number":42,"head_sha":"` + ownedHead + `","check_name":"CI Gate"`},
		},
		{
			name: "pr workflow success carries the auto-update policy for PRObject without direct cascade", wantPRNumber: 42, wantBusEvent: "github:ci_passed", event: ghEventWorkflowRun, cfg: Config{AutoUpdatePRAuthors: []string{"dependabot[bot]"}},
			body:       workflowRunPayload("feat", "success", true),
			wantPaths:  []string{ownedOther + "HandleCIRecovered/send", ownedOther + "HandleCheckPassed/send"},
			wantBodies: []string{`"auto_update":{"authors":["dependabot[bot]"]}`, `"check_name":"CI"`},
		},
		{
			name: "pending check records only its status", wantPRNumber: 42, event: ghEventCheckRun,
			body:      checkRunPayload("lint", "in_progress", "", true),
			wantPaths: []string{ownedOther + "HandleCheckStatus/send"}, wantBodies: []string{`"event":"check_updated"`},
		},
		{
			name: "silent check failure renders the failure prompt", wantPRNumber: 42, wantBusEvent: "github:ci_failed", event: ghEventCheckRun,
			body:      checkRunPayloadTitled("lint", "completed", "failure", "", true),
			wantPaths: []string{ownedOther + "HandleCheckFailed/send", ownedOtherR + "HandleAutoUpdate/send"}, wantBodies: []string{`"check_url":"https://ci/run","details":"`},
		},
		{
			name: "silent roborev failure renders the review prompt", wantPRNumber: 42, wantBusEvent: "github:ci_failed", event: ghEventCheckRun, ghBody: "[]",
			body:      checkRunPayloadTitled("roborev", "completed", "failure", "", true),
			wantPaths: []string{ownedOther + "HandleCheckFailed/send", ownedOtherR + "HandleAutoUpdate/send"}, wantBodies: []string{`"check_name":"roborev","check_state":"failed"`},
		},
		{
			name: "zero head check sends nothing", wantBusEvent: "github:ci_failed", event: ghEventCheckRun,
			body: []byte(`{"action":"completed","check_run":{"name":"lint","head_sha":"0000000000000000000000000000000000000000","status":"completed","conclusion":"failure","pull_requests":[]},"repository":{"full_name":"azylman/other-repo"}}`),
		},
		{
			name: "sha-only check failure rides the repo sha route", wantBusEvent: "github:ci_failed", event: ghEventCheckRun,
			body:      checkRunPayload("lint", "completed", "failure", false),
			wantPaths: []string{ownedOtherR + "HandleCheckRunBySHA/send"}, wantBodies: []string{`"sha":"` + ownedHead + `","handler":"HandleCheckFailed"`},
		},
		{
			name: "sha-only check success rides the repo sha route and triggers only-if-blocked auto-update", wantBusEvent: "github:ci_passed", event: ghEventCheckRun,
			body:       checkRunPayload("Analyze (go)", "completed", "success", false),
			wantPaths:  []string{ownedOtherR + "HandleCheckRunBySHA/send", ownedOtherR + "HandleAutoUpdate/send"},
			wantBodies: []string{`"sha":"` + ownedHead + `","handler":"HandleCheckPassed"`, `"only_if_blocked":true`},
		},
		{
			name: "gate aggregator failure sends nothing", wantPRNumber: 42, wantBusEvent: "github:ci_failed", event: ghEventCheckRun,
			body: checkRunPayload("CI Gate", "completed", "failure", true),
		},
		{
			name: "pr workflow failure carries the workflow fact", wantPRNumber: 42, wantBusEvent: "github:ci_failed", event: ghEventWorkflowRun,
			body:      workflowRunPayload("feat", "failure", true),
			wantPaths: []string{ownedOther + "HandleCheckFailed/send", ownedOtherR + "HandleAutoUpdate/send"}, wantBodies: []string{`Workflow \"CI\" concluded with failure`},
		},
		{
			name: "attempt-1 workflow failure with roborev-override triggers workflow rerun", wantPRNumber: 42, wantBusEvent: "github:ci_failed", event: ghEventWorkflowRun,
			ghBody:    `[{"user":{"login":"github-actions[bot]"},"body":"## roborev-override for ` + ownedHead + `"}]`,
			body:      workflowRunPayloadAttempt("feat", "failure", 1, true),
			wantPaths: []string{ownedOtherR + "HandleWorkflowRerun/send"},
			wantBodies: []string{
				`"repo":"azylman/other-repo","main_sha":"","generation":0,"pr_number":42,"head_sha":"` + ownedHead + `","check_name":"CI","run_id":7`,
			},
		},
		{
			name: "attempt-1 workflow failure with spoofed roborev-override flows to check failed", wantPRNumber: 42, wantBusEvent: "github:ci_failed", event: ghEventWorkflowRun,
			ghBody:     `[{"user":{"login":"evil-user"},"body":"## roborev-override for ` + ownedHead + `"}]`,
			body:       workflowRunPayloadAttempt("feat", "failure", 1, true),
			wantPaths:  []string{ownedOther + "HandleCheckFailed/send", ownedOtherR + "HandleAutoUpdate/send"},
			wantBodies: []string{`Workflow \"CI\" concluded with failure`},
		},
		{
			name: "attempt-2 workflow failure with roborev-override flows to check failed", wantPRNumber: 42, wantBusEvent: "github:ci_failed", event: ghEventWorkflowRun,
			ghBody:     `[{"user":{"login":"github-actions[bot]"},"body":"## roborev-override for ` + ownedHead + `"}]`,
			body:       workflowRunPayloadAttempt("feat", "failure", 2, true),
			wantPaths:  []string{ownedOther + "HandleCheckFailed/send", ownedOtherR + "HandleAutoUpdate/send"},
			wantBodies: []string{`Workflow \"CI\" concluded with failure`},
		},
		{
			name: "dependabot failure self-registration send failure retries", event: ghEventWorkflowRun, cfg: Config{Bots: defaultOwnerBots, SystemChannelID: ownedSystem}, sendCode: http.StatusServiceUnavailable, wantErr: true,
			ghBody:    `{"number":42,"user":{"login":"dependabot[bot]"},"head":{"ref":"dependabot/go/x","repo":{"full_name":"azylman/other-repo","fork":false}}}`,
			body:      workflowRunPayload("dependabot/go/x", "failure", true),
			wantPaths: []string{ownedOther + "HandleSelfRegistered/send"},
		},
		{
			name: "default-owned dependabot failure self-registers first", wantPRNumber: 42, wantBusEvent: "github:ci_failed", event: ghEventWorkflowRun, cfg: Config{Bots: defaultOwnerBots, SystemChannelID: ownedSystem},
			ghBody:     `{"number":42,"user":{"login":"dependabot[bot]"},"head":{"ref":"dependabot/go/x","repo":{"full_name":"azylman/other-repo","fork":false}}}`,
			body:       workflowRunPayload("dependabot/go/x", "failure", true),
			wantPaths:  []string{ownedOther + "HandleSelfRegistered/send", ownedOther + "HandleCheckFailed/send", ownedOtherR + "HandleAutoUpdate/send"},
			wantBodies: []string{`"branch":"dependabot/go/x","title":"","gate_generation":0,"reopen_epoch":0,"unmanaged":false,"build_id":"","target_id":"` + ownedSystem + `"}`, `Workflow \"CI\" concluded with failure`},
		},
		{
			name: "fork check_run failure on dependabot branch does not self-register", wantPRNumber: 42, wantBusEvent: "github:ci_failed", event: ghEventCheckRun, cfg: Config{Bots: defaultOwnerBots, SystemChannelID: ownedSystem},
			ghBody:     `{"number":42,"user":{"login":"dependabot[bot]"},"head":{"ref":"dependabot/go/x","repo":{"full_name":"azylman/other-repo","fork":false}}}`,
			body:       []byte(`{"action":"completed","check_run":{"name":"lint","head_sha":"` + ownedHead + `","status":"completed","conclusion":"failure","html_url":"https://ci/run","output":{"title":"boom"},"pull_requests":[{"number":42,"head":{"ref":"dependabot/go/x","sha":"` + ownedHead + `","repo":{"id":999,"fork":true}},"base":{"ref":"main","sha":"` + ownedBefore + `","repo":{"id":100,"fork":false}}}]},"repository":{"full_name":"azylman/other-repo"}}`),
			wantPaths:  []string{ownedOther + "HandleCheckFailed/send", ownedOtherR + "HandleAutoUpdate/send"},
			wantBodies: []string{`"event":"ci_failed"`, `"auto_update":`},
		},
		{
			name: "dependabot workflow failure with untrusted api author does not self-register", wantPRNumber: 42, wantBusEvent: "github:ci_failed", event: ghEventWorkflowRun, cfg: Config{Bots: defaultOwnerBots, SystemChannelID: ownedSystem},
			ghBody:     `{"number":42,"user":{"login":"evil-user"},"head":{"ref":"dependabot/go/x","repo":{"full_name":"azylman/other-repo","fork":false}}}`,
			body:       workflowRunPayload("dependabot/go/x", "failure", true),
			wantPaths:  []string{ownedOther + "HandleCheckFailed/send", ownedOtherR + "HandleAutoUpdate/send"},
			wantBodies: []string{`Workflow \"CI\" concluded with failure`},
		},
		{
			name: "dependabot workflow failure with transient api error fails before sending check failed", event: ghEventWorkflowRun, cfg: Config{Bots: defaultOwnerBots, SystemChannelID: ownedSystem, GitHubAPIURL: "http://127.0.0.1:1"},
			wantErr: true,
			body:    workflowRunPayload("dependabot/go/x", "failure", true),
		},
		{
			name: "sha-only workflow success rides the repo sha route", wantBusEvent: "github:ci_passed", event: ghEventWorkflowRun,
			body:      workflowRunPayload("feat", "success", false),
			wantPaths: []string{ownedOtherR + "HandleWorkflowRunBySHA/send"}, wantBodies: []string{`"handler":"HandleCheckPassed"`},
		},
		{
			name: "main workflow run on a non-default owner sends nothing", wantBusEvent: "github:ci_passed", event: ghEventWorkflowRun,
			body: workflowRunPayload("main", "success", false),
		},
	}
}

func TestOwnedCIFailedFact_Quiet(t *testing.T) {
	t.Parallel()
	srv := &RouterServer{}
	tests := []struct {
		name      string
		branch    string
		wantQuiet bool
	}{
		{name: "renovate branch stays quiet", branch: "renovate/go-minor", wantQuiet: true},
		{name: "renovate refs/heads branch stays quiet", branch: "refs/heads/renovate/go-minor", wantQuiet: true},
		{name: "dependabot branch stays quiet", branch: "dependabot/go/x", wantQuiet: true},
		{name: "feature branch stays non-quiet", branch: "feat/x", wantQuiet: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			res := &ResolvedGitHubEvent{
				Repo:      "azylman/aerial",
				PRNumber:  42,
				Branch:    tc.branch,
				HeadSHA:   ownedHead,
				CheckName: "test",
			}
			fact := srv.ownedCIFailedFact(context.Background(), res, "check failed", "https://ci/run")
			assert.Equal(t, tc.wantQuiet, fact.Quiet)
		})
	}
}

func restateOwnedPushCases() []restateOwnedGitHubCase {
	return []restateOwnedGitHubCase{
		{
			name: "squash push records main and merges the parsed pr", wantPRNumber: 42, event: "push", ghBody: "[]",
			body:       pushPayload("refs/heads/main", "Fix it (#42)"),
			wantPaths:  []string{ownedRepoK + "HandleMainPush/send", ownedPRKey + "HandleMerged/send", ownedRepoK + "HandleAutoUpdate/send"},
			wantBodies: []string{`"main_sha":"` + ownedMerge + `"`, `"event":"merged","repo":"azylman/aerial","pr_number":42,"head_sha":"` + ownedMerge + `","merge_sha":"` + ownedMerge + `"`},
		},
		{
			name: "commits api resolves an unparsed push", wantPRNumber: 42, event: "push", ghBody: `[{"number":42,"state":"closed","head":{"ref":"feat","sha":"` + ownedHead + `"}}]`,
			body:       pushPayload("refs/heads/main", "Merge things"),
			wantPaths:  []string{ownedRepoK + "HandleMainPush/send", ownedPRKey + "HandleMerged/send", ownedRepoK + "HandleAutoUpdate/send"},
			wantBodies: []string{`"main_sha"`, `"branch":"feat"`},
		},
		{
			name: "unresolved push merge rides the repo sha route", event: "push", ghBody: "[]",
			body:       pushPayload("refs/heads/main", "Direct commit"),
			wantPaths:  []string{ownedRepoK + "HandleMainPush/send", ownedRepoK + "HandlePushBySHA/send", ownedRepoK + "HandleAutoUpdate/send"},
			wantBodies: []string{`"main_sha"`, `"handler":"HandleMerged"`},
		},
		{
			name: "default owner direct commit dispatches the git push with no pr", event: "push", ghBody: "[]", cfg: Config{Bots: defaultOwnerBots},
			body:       pushPayload("refs/heads/main", "Direct commit"),
			wantPaths:  []string{ownedRepoK + "HandleMainPush/send", ownedRepoK + "HandlePushBySHA/send", ownedRepoK + "HandleAutoUpdate/send", ownedRepoK + "HandleGitPush/send"},
			wantBodies: []string{`"main_sha"`, `"handler":"HandleMerged"`, `"auto_update":{"default_owner":true}`, `"main_sha":"` + ownedMerge + `","generation":0,"pr_number":0,"head_sha":"","ref":"refs/heads/main"`},
		},
		{
			name: "default owner squash push dispatches the git push for the pr", wantPRNumber: 42, event: "push", ghBody: "[]", cfg: Config{Bots: defaultOwnerBots},
			body:       pushPayload("refs/heads/main", "Fix it (#42)"),
			wantPaths:  []string{ownedRepoK + "HandleMainPush/send", ownedPRKey + "HandleMerged/send", ownedRepoK + "HandleAutoUpdate/send", ownedRepoK + "HandleGitPush/send"},
			wantBodies: []string{`"main_sha"`, `"pr_number":42`, `"auto_update":{"default_owner":true}`, `"pr_number":42,"head_sha":"","ref":"refs/heads/main"`},
		},
		{
			name: "default owner push on non-cluster repo completes with git-merge", wantPRNumber: 42, event: "push", ghBody: "[]", cfg: Config{Bots: defaultOwnerBots},
			body:       pushPayloadRepo("azylman/other-repo", "refs/heads/main", "Fix it (#42)"),
			bodies:     map[string]string{"GetDeployView": deployViewBody("other-repo", prMerged, "")},
			wantPaths:  []string{ownedOtherR + "HandleMainPush/send", ownedOther + "HandleMerged/send", ownedOtherR + "HandleAutoUpdate/send", ownedOtherR + "HandleGitPush/send", ownedOther + "HandleDeploySuccess/send"},
			wantBodies: []string{`"main_sha":"` + ownedMerge + `"`, `"pr_number":42`, `"auto_update":{"default_owner":true}`, `"pr_number":42,"head_sha":"","ref":"refs/heads/main"`, `"job_name":"git-merge"`},
		},
		{
			name: "default owner push on non-cluster repo with flux defers to watcher", wantPRNumber: 42, event: "push", ghBody: "[]", cfg: Config{Bots: defaultOwnerBots},
			body:       pushPayloadRepo("azylman/other-repo", "refs/heads/main", "Fix it (#42)"),
			bodies:     map[string]string{"GetDeployView": deployViewBody("other-repo", prMerged, "")},
			repoRefs:   map[string][]fluxKustomizationRef{"azylman/other-repo": {{Namespace: "flux-system", Name: "other-repo"}}},
			wantPaths:  []string{ownedOtherR + "HandleMainPush/send", ownedOther + "HandleMerged/send", ownedOtherR + "HandleAutoUpdate/send", ownedOtherR + "HandleGitPush/send", ownedOther + "HandleKustomizationRequested/send"},
			wantBodies: []string{`"main_sha":"` + ownedMerge + `"`, `"pr_number":42`, `"auto_update":{"default_owner":true}`, `"pr_number":42,"head_sha":"","ref":"refs/heads/main"`, `"jobs":["other-repo"]`},
		},
		{name: "branch push sends nothing", event: "push", body: pushPayload("refs/heads/feat", "wip")},
		{name: "maintenance branch push with pr commit sends nothing", event: "push", cfg: Config{Bots: defaultOwnerBots}, body: pushPayloadRepo("azylman/other-repo", "refs/heads/maintenance/v1", "Fix it (#42)")},
		{name: "main-v2 branch push with pr commit sends nothing", event: "push", cfg: Config{Bots: defaultOwnerBots}, body: pushPayloadRepo("azylman/other-repo", "refs/heads/main-v2", "Fix it (#42)")},
		{name: "tag push sends nothing", event: "push", body: pushPayload("refs/tags/v1", "tag")},
		{name: "deleted branch sends nothing", event: "push", body: []byte(`{"ref":"refs/heads/main","deleted":true,"after":"0000000000000000000000000000000000000000","repository":{"full_name":"azylman/aerial"}}`)},
		{name: "ping sends nothing", event: "ping", body: []byte(`{"zen":"hi","hook_id":1,"repository":{"full_name":"azylman/aerial"}}`)},
		{name: "unhandled event sends nothing", event: "issues", body: []byte(`{}`)},
		{
			name: "ingress failure surfaces as a retryable restate-owned error", event: ghEventPullRequest, sendCode: 503, wantErr: true,
			body:      prPayload("azylman/aerial", ghActionClosed, false, "feat", "", ""),
			wantPaths: []string{ownedPRKey + "HandleClosed/send"}, wantBodies: []string{`"pr_number":42`},
		},
		{
			name: "merge whose send fails fires no trigger", event: ghEventPullRequest, sendCode: 503, wantErr: true,
			body:      prPayload("azylman/aerial", ghActionClosed, true, "feat", "", ""),
			wantPaths: []string{ownedPRKey + "HandleMerged/send"},
		},
		{name: "build-metadata transport check skips pr routing", event: ghEventCheckRun, body: checkRunPayload("build-metadata", "completed", "failure", true)},
		{name: "build-metadata-result transport check skips pr routing", event: ghEventCheckRun, body: checkRunPayload("build-metadata-result", "completed", "cancelled", true)},
		{name: "malformed pull_request fails", event: ghEventPullRequest, body: []byte(`{`), wantErr: true},
		{name: "malformed check_run fails", event: ghEventCheckRun, body: []byte(`{`), wantErr: true},
		{name: "malformed workflow_run fails", event: ghEventWorkflowRun, body: []byte(`{`), wantErr: true},
		{name: "malformed push fails", event: "push", body: []byte(`{`), wantErr: true},
	}
}

func TestHandleGitHubWebhookIngressOutcomes(t *testing.T) {
	pingBody := `{"zen":"Keep it simple"}`
	badSig := "sha256=0000000000000000000000000000000000000000000000000000000000000000"

	tests := []struct {
		name        string
		eventHeader string
		body        string
		errBody     bool
		signature   string
		noSecret    bool
		busMode     string
		wantStatus  int
		wantEvent   string
		wantOutcome string
	}{
		{name: "missing event header", body: pingBody, signature: "none", busMode: "ok", wantStatus: http.StatusBadRequest, wantEvent: "unknown", wantOutcome: "missing_event_header"},
		{name: "body read failure", eventHeader: "ping", errBody: true, signature: "none", busMode: "ok", wantStatus: http.StatusBadRequest, wantEvent: "ping", wantOutcome: "body_read_failed"},
		{name: "signature rejected", eventHeader: "ping", body: pingBody, signature: "invalid", busMode: "ok", wantStatus: http.StatusUnauthorized, wantEvent: "ping", wantOutcome: "signature_rejected"},
		{name: "publish failed", eventHeader: "ping", body: pingBody, signature: "valid", busMode: "err", wantStatus: http.StatusInternalServerError, wantEvent: "ping", wantOutcome: "publish_failed"},
		{name: "accepted", eventHeader: "ping", body: pingBody, signature: "valid", busMode: "ok", wantStatus: http.StatusOK, wantEvent: "ping", wantOutcome: "accepted"},
		{name: "unhandled event buckets to unknown", eventHeader: "issues", body: pingBody, signature: "valid", busMode: "ok", wantStatus: http.StatusOK, wantEvent: "unknown", wantOutcome: "accepted"},
	}

	// Sequential on purpose: every arrival outcome shares the process-wide
	// ingress counter, so exact +1 deltas need no concurrent arrivals.
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var body io.Reader = strings.NewReader(tc.body)
			if tc.errBody {
				body = errReader{}
			}
			headers := map[string]string{}
			if tc.eventHeader != "" {
				headers["X-GitHub-Event"] = tc.eventHeader
			}
			switch tc.signature {
			case "valid":
				headers["X-Hub-Signature-256"] = signTestGitHubWebhook(testGitHubWebhookSecret, tc.body)
			case "invalid":
				headers["X-Hub-Signature-256"] = badSig
			}
			secret := testGitHubWebhookSecret
			if tc.noSecret {
				secret = ""
			}
			srv := NewRouterServer(fixedConfig(Config{GitHubWebhookSecret: secret}), nil)
			switch tc.busMode {
			case "ok":
				srv.SetEventBus(&mockEventBus{})
			case "err":
				srv.SetEventBus(&mockEventBus{err: errors.New("simulated publish failure")})
			}
			counter := metrics.GitHubIngressTotal.WithLabelValues(tc.wantEvent, tc.wantOutcome)
			before := testutil.ToFloat64(counter)
			require.Equal(t, tc.wantStatus, doHTTPRequest(srv.Routes(), http.MethodPost, "/api/webhooks/github", body, headers).Code)
			assert.Equal(t, before+1, testutil.ToFloat64(counter), "GitHubIngressTotal{%q %q}", tc.wantEvent, tc.wantOutcome)
		})
	}
}

func TestProcessOwnedWorkflowRun_RoboRevOverrideMetric(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		repo      string
		attempt   int
		ghBody    string
		sendCode  int
		wantErr   bool
		wantDelta float64
	}{
		{
			name:      "trusted attempt-1 override rerun increments counter by 1",
			repo:      "azylman/override-metric-trusted",
			attempt:   1,
			ghBody:    `[{"user":{"login":"github-actions[bot]"},"body":"## roborev-override for ` + ownedHead + `"}]`,
			sendCode:  http.StatusAccepted,
			wantDelta: 1,
		},
		{
			name:      "spoofed override leaves counter unchanged",
			repo:      "azylman/override-metric-spoofed",
			attempt:   1,
			ghBody:    `[{"user":{"login":"evil-user"},"body":"## roborev-override for ` + ownedHead + `"}]`,
			sendCode:  http.StatusAccepted,
			wantDelta: 0,
		},
		{
			name:      "attempt-2 failure leaves counter unchanged",
			repo:      "azylman/override-metric-attempt2",
			attempt:   2,
			ghBody:    `[{"user":{"login":"github-actions[bot]"},"body":"## roborev-override for ` + ownedHead + `"}]`,
			sendCode:  http.StatusAccepted,
			wantDelta: 0,
		},
		{
			name:      "sendOwnedRepo failure leaves counter unchanged",
			repo:      "azylman/override-metric-senderr",
			attempt:   1,
			ghBody:    `[{"user":{"login":"github-actions[bot]"},"body":"## roborev-override for ` + ownedHead + `"}]`,
			sendCode:  http.StatusServiceUnavailable,
			wantErr:   true,
			wantDelta: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newOwnedHarness(t, Config{}, &ownedIngress{sendCode: tc.sendCode, callCode: http.StatusOK, callBody: "{}"}, tc.ghBody)
			body := []byte(strings.ReplaceAll(string(workflowRunPayloadAttempt("feat", "failure", tc.attempt, true)), "azylman/other-repo", tc.repo))
			counter := metrics.RoboRevOverridesTotal.WithLabelValues(tc.repo)
			before := testutil.ToFloat64(counter)

			_, err := h.srv.ProcessGitHubEvent(ownedCtx(), ghEventWorkflowRun, "d1", body)
			require.Equal(t, tc.wantErr, err != nil, "ProcessGitHubEvent() err = %v, wantErr %v", err, tc.wantErr)
			assert.Equal(t, before+tc.wantDelta, testutil.ToFloat64(counter), "aerial_roborev_overrides_total{repo=%q}", tc.repo)
		})
	}
}

func TestReadyForReviewAutoUpdateDeliveryKey(t *testing.T) {
	t.Parallel()
	h := newOwnedHarness(t, Config{AutoUpdatePRAuthors: []string{"dependabot[bot]"}}, &ownedIngress{sendCode: http.StatusAccepted, callCode: http.StatusOK, callBody: "{}"}, "{}")
	payload := prPayload("azylman/aerial", "ready_for_review", false, "feat", "", "")

	for _, delivery := range []string{"d1", "d1", "d2", ""} {
		_, err := h.srv.ProcessGitHubEvent(ownedCtx(), ghEventPullRequest, delivery, payload)
		require.NoError(t, err)
	}

	h.assertEdgeOnly(t,
		[]string{
			ownedPRKey + "HandleReadyForReview/send",
			ownedRepoK + "HandleAutoUpdate/send",
			ownedPRKey + "HandleReadyForReview/send",
			ownedRepoK + "HandleAutoUpdate/send",
			ownedPRKey + "HandleReadyForReview/send",
			ownedRepoK + "HandleAutoUpdate/send",
			ownedPRKey + "HandleReadyForReview/send",
			ownedRepoK + "HandleAutoUpdate/send",
		},
		[]string{
			`"pr_number":42,"head_sha":"` + ownedHead + `"`,
			`"check_name":"ready_for_review:d1","auto_update":{"authors":["dependabot[bot]"]}}`,
			`"pr_number":42,"head_sha":"` + ownedHead + `"`,
			`"check_name":"ready_for_review:d1","auto_update":{"authors":["dependabot[bot]"]}}`,
			`"pr_number":42,"head_sha":"` + ownedHead + `"`,
			`"check_name":"ready_for_review:d2","auto_update":{"authors":["dependabot[bot]"]}}`,
			`"pr_number":42,"head_sha":"` + ownedHead + `"`,
			`"check_name":"ready_for_review","auto_update":{"authors":["dependabot[bot]"]}}`,
		},
	)
}

func TestReadyForReviewAutoUpdateSendFailureRetries(t *testing.T) {
	t.Parallel()
	h := newOwnedHarness(t, Config{AutoUpdatePRAuthors: []string{"dependabot[bot]"}}, &ownedIngress{
		sendCode: http.StatusAccepted,
		sendCodes: map[string]int{
			ownedRepoK + "HandleAutoUpdate/send": http.StatusServiceUnavailable,
		},
		callCode: http.StatusOK,
		callBody: "{}",
	}, "{}")
	payload := prPayload("azylman/aerial", "ready_for_review", false, "feat", "", "")

	_, err := h.srv.ProcessGitHubEvent(ownedCtx(), ghEventPullRequest, "d1", payload)
	require.Error(t, err)
	failed, terminal := restateSendFailure(err)
	require.True(t, failed, "restateSendFailure() failed, want retryable")
	require.False(t, terminal, "restateSendFailure() terminal, want retryable")
	h.assertEdgeOnly(t,
		[]string{ownedPRKey + "HandleReadyForReview/send", ownedRepoK + "HandleAutoUpdate/send"},
		[]string{
			`"pr_number":42,"head_sha":"` + ownedHead + `"`,
			`"check_name":"ready_for_review:d1","auto_update":{"authors":["dependabot[bot]"]}}`,
		},
	)
}
