package restateclient

// Register and GetBuildLifecycle tests: request-response PRObject calls the
// register handler and the buildmeta consumer use. They carry no
// Idempotency-Key, surface ingress status codes, and decode the verdict.

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
)

type registryCall struct {
	path  string
	body  string
	idKey string
}

// registryFixture records the calls a registry test server received; url is
// empty when the client should stay unconfigured.
type registryFixture struct {
	url   string
	mu    sync.Mutex
	calls []registryCall
}

func startRegistry(t *testing.T, unconfigured bool, status int, body string) *registryFixture {
	t.Helper()
	f := &registryFixture{}
	if !unconfigured {
		f.url = newRegistryServer(t, status, body, &f.calls, &f.mu)
	}
	return f
}

func newRegistryServer(t *testing.T, status int, body string, calls *[]registryCall, mu *sync.Mutex) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		*calls = append(*calls, registryCall{path: r.URL.EscapedPath(), body: string(raw), idKey: r.Header.Get("Idempotency-Key")})
		mu.Unlock()
		w.WriteHeader(status)
		if body == "" && strings.HasSuffix(r.URL.EscapedPath(), "/send") && status >= 200 && status < 300 {
			body = `{"invocationId":"test-inv","status":"Accepted"}`
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func assertErrSub(t *testing.T, op string, err error, wantSub string) {
	t.Helper()
	if wantSub == "" {
		require.NoError(t, err, "%s()", op)
	} else {
		require.ErrorContains(t, err, wantSub, "%s()", op)
	}
}

// checkRegistryRead asserts a read call's error substring and decoded response.
func checkRegistryRead[T any](t *testing.T, op string, want, got T, err error, wantSub string) {
	t.Helper()
	assertErrSub(t, op, err, wantSub)
	require.Equal(t, want, got, "%s()", op)
}

// assertRegistryCall checks the call count and that the first call hit
// wantPath with no Idempotency-Key and a body containing wantBodySub.
func assertRegistryCall(t *testing.T, reg *registryFixture, wantCalls int, wantPath, wantBodySub string) {
	t.Helper()
	reg.mu.Lock()
	defer reg.mu.Unlock()
	calls := reg.calls
	require.Len(t, calls, wantCalls, "calls")
	if wantCalls > 0 {
		require.Equal(t, wantPath, calls[0].path, "call")
		require.Empty(t, calls[0].idKey, "call")
		require.Contains(t, calls[0].body, wantBodySub, "call")
	}
}

func TestClientRegister(t *testing.T) {
	t.Parallel()
	const okBody = `{"target_id":"123456789012345678","agent":"aerial","status":"open"}`
	tests := []struct {
		name         string
		unconfigured bool
		req          prwire.RegisterRequest
		status       int
		body         string
		wantErrSub   string
		wantTerminal bool
		wantCalls    int
		wantPath     string
		wantBodySub  string
		want         prwire.RegisterResponse
	}{
		{name: "register round-trips", req: prwire.RegisterRequest{Repo: "aerial", PRNumber: 7, Branch: "feat", HeadSHA: "h1", TargetID: "headless:x", FallbackTargetID: "123456789012345678", EnforceOwner: true, ExpectedOwner: "aerial"}, status: 200, body: okBody, wantCalls: 1, wantPath: "/PRObject/acme%2Faerial%237/Register", wantBodySub: `"expected_owner":"aerial"`, want: prwire.RegisterResponse{TargetID: "123456789012345678", Agent: "aerial", Status: "open"}},
		{name: "owner mismatch is terminal", req: prwire.RegisterRequest{Repo: "aerial", PRNumber: 7}, status: 409, body: `{"message":"owner"}`, wantErrSub: "409", wantTerminal: true, wantCalls: 1, wantPath: "/PRObject/acme%2Faerial%237/Register"},
		{name: "undecodable body surfaces", req: prwire.RegisterRequest{Repo: "aerial", PRNumber: 7}, status: 200, body: "nope{", wantErrSub: "unmarshal response data", wantCalls: 1, wantPath: "/PRObject/acme%2Faerial%237/Register"},
		{name: "missing pr rejected without request", req: prwire.RegisterRequest{Repo: "aerial"}, status: 200, body: okBody, wantErrSub: "required", wantTerminal: true},
		{name: "unconfigured fails closed", unconfigured: true, req: prwire.RegisterRequest{Repo: "aerial", PRNumber: 7}, wantErrSub: "not configured"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reg := startRegistry(t, tc.unconfigured, tc.status, tc.body)
			got, err := NewClient(reg.url, testOwner, "", "", nil).Register(t.Context(), tc.req)
			assertErrSub(t, "Register", err, tc.wantErrSub)
			if tc.wantErrSub != "" {
				require.Equal(t, tc.wantTerminal, IsTerminal(err), "IsTerminal")
			}
			require.Equal(t, tc.want, got, "Register()")
			assertRegistryCall(t, reg, tc.wantCalls, tc.wantPath, tc.wantBodySub)
		})
	}
}

func TestClientGetBuildLifecycle(t *testing.T) {
	t.Parallel()
	const lifecycleBody = `{"found":true,"status":"merged","head_sha":"h1","merge_sha":"m1","started":true,"has_build_metadata":true,"build_metadata":{"version":1,"kind":"final","repository":"acme/aerial","run_id":9,"source_sha":"m1","pr_number":null,"selected":null}}`
	tests := []struct {
		name         string
		unconfigured bool
		repo         string
		pr           int
		status       int
		body         string
		wantErrSub   string
		wantCalls    int
		want         prwire.BuildLifecycle
	}{
		{name: "lifecycle round-trips", repo: "aerial", pr: 7, status: 200, body: lifecycleBody, wantCalls: 1, want: prwire.BuildLifecycle{Found: true, Status: "merged", HeadSHA: "h1", MergeSHA: "m1", Started: true, HasBuildMetadata: true, BuildMetadata: &prwire.BuildMetadata{Version: 1, Kind: "final", Repository: "acme/aerial", RunID: 9, SourceSHA: "m1"}}},
		{name: "unknown pr is zero", repo: "aerial", pr: 7, status: 200, body: `{"found":false,"status":"","head_sha":"","merge_sha":"","started":false,"has_build_metadata":false}`, wantCalls: 1},
		{name: "ingress 500 surfaces", repo: "aerial", pr: 7, status: 500, body: `{"message":"boom"}`, wantErrSub: "500", wantCalls: 1},
		{name: "empty repo rejected without request", pr: 7, wantErrSub: "required"},
		{name: "unconfigured fails closed", unconfigured: true, repo: "aerial", pr: 7, wantErrSub: "not configured"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reg := startRegistry(t, tc.unconfigured, tc.status, tc.body)
			got, err := NewClient(reg.url, testOwner, "", "", nil).GetBuildLifecycle(t.Context(), tc.repo, tc.pr)
			assertErrSub(t, "GetBuildLifecycle", err, tc.wantErrSub)
			require.Equal(t, tc.want.Found, got.Found, "GetBuildLifecycle()")
			require.Equal(t, tc.want.Status, got.Status, "GetBuildLifecycle()")
			require.Equal(t, tc.want.HeadSHA, got.HeadSHA, "GetBuildLifecycle()")
			require.Equal(t, tc.want.MergeSHA, got.MergeSHA, "GetBuildLifecycle()")
			require.Equal(t, tc.want.Started, got.Started, "GetBuildLifecycle()")
			require.Equal(t, tc.want.HasBuildMetadata, got.HasBuildMetadata, "GetBuildLifecycle()")
			require.Equal(t, tc.want.BuildMetadata == nil, got.BuildMetadata == nil, "BuildMetadata")
			if got.BuildMetadata != nil {
				require.Equal(t, tc.want.BuildMetadata.RunID, got.BuildMetadata.RunID, "BuildMetadata.RunID")
				require.Equal(t, tc.want.BuildMetadata.SourceSHA, got.BuildMetadata.SourceSHA, "BuildMetadata.SourceSHA")
			}
			assertRegistryCall(t, reg, tc.wantCalls, "/PRObject/acme%2Faerial%237/GetBuildLifecycle", "{}")
		})
	}
}

func TestClientRetryReadiness(t *testing.T) {
	t.Parallel()
	const wantBody = `{"merge_sha":"m1","enforce_owner":true,"expected_owner":"aerial"}`
	req := prwire.RetryReadinessRequest{MergeSHA: "m1", EnforceOwner: true, ExpectedOwner: "aerial"}
	tests := []struct {
		name         string
		unconfigured bool
		repo         string
		pr           int
		status       int
		body         string
		wantErrSub   string
		wantCalls    int
		wantStatus   int
		wantRequests int
	}{
		{name: "accepted decision round-trips", repo: "aerial", pr: 7, status: 200, body: `{"status":202,"kustomization_requests":{"core":{"namespace":"flux-system","requested_at":"t1"}},"effect_key":"k"}`, wantCalls: 1, wantStatus: 202, wantRequests: 1},
		{name: "conflict decision round-trips", repo: "aerial", pr: 7, status: 200, body: `{"status":409}`, wantCalls: 1, wantStatus: 409},
		{name: "owner fence surfaces as a terminal error", repo: "aerial", pr: 7, status: 409, body: `{"message":"owner"}`, wantErrSub: "409", wantCalls: 1},
		{name: "zero pr rejected without request", repo: "aerial", wantErrSub: "required"},
		{name: "unconfigured fails closed", unconfigured: true, repo: "aerial", pr: 7, wantErrSub: "not configured"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reg := startRegistry(t, tc.unconfigured, tc.status, tc.body)
			got, err := NewClient(reg.url, testOwner, "", "", nil).RetryReadiness(t.Context(), tc.repo, tc.pr, req)
			assertErrSub(t, "RetryReadiness", err, tc.wantErrSub)
			require.Equal(t, tc.wantStatus, got.Status, "RetryReadiness()")
			require.Len(t, got.Requests, tc.wantRequests, "RetryReadiness()")
			assertRegistryCall(t, reg, tc.wantCalls, "/PRObject/acme%2Faerial%237/RetryReadiness", wantBody)
		})
	}
}

func TestIdempotencyPayload(t *testing.T) {
	t.Parallel()
	req := func(ns, at string) map[string]prwire.KustomizationRequest {
		return map[string]prwire.KustomizationRequest{"aerial-core": {Namespace: ns, RequestedAt: at}}
	}
	base := prwire.PREvent{Repo: "acme/aerial", PRNumber: 7, Jobs: []string{"eri"}, KustomizationRequests: req("flux-system", "2026-11-20T00:00:00Z")}
	retried := base
	retried.KustomizationRequests = req("flux-system", "2026-11-20T00:05:00Z")
	otherNS := base
	otherNS.KustomizationRequests = req("apps", "2026-11-20T00:00:00Z")
	fact := func(at time.Time, status string) prwire.PREvent {
		return prwire.PREvent{Repo: "acme/aerial", PRNumber: 7, Facts: []prwire.PRLifecycleEvent{{Event: "conflict", HeadSHA: "h1", Status: status, OccurredAt: at}}}
	}
	t0 := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name     string
		a, b     any
		wantSame bool
	}{
		{name: "retry with new requested_at dedups", a: base, b: retried, wantSame: true},
		{name: "different namespace does not dedup", a: base, b: otherNS, wantSame: false},
		{name: "repo events digest as sent", a: prwire.RepoEvent{Repo: "acme/aerial", MainSHA: "a"}, b: prwire.RepoEvent{Repo: "acme/aerial", MainSHA: "b"}, wantSame: false},
		{name: "events without requests digest as sent", a: prwire.PREvent{Repo: "acme/aerial", PRNumber: 7}, b: prwire.PREvent{Repo: "acme/aerial", PRNumber: 7}, wantSame: true},
		{name: "fact retry with new occurred_at dedups", a: fact(t0, "conflict"), b: fact(t0.Add(time.Minute), "conflict"), wantSame: true},
		{name: "different fact body does not dedup", a: fact(t0, "conflict"), b: fact(t0, "open"), wantSame: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			keyA, errA := json.Marshal(idempotencyPayload(tc.a))
			keyB, errB := json.Marshal(idempotencyPayload(tc.b))
			require.NoError(t, errA, "marshal a")
			require.NoError(t, errB, "marshal b")
			same := SendIdempotencyKey("id", "HandleKustomizationRequested", keyA) == SendIdempotencyKey("id", "HandleKustomizationRequested", keyB)
			require.Equal(t, tc.wantSame, same, "same key")
		})
	}
}

func TestClientSendSHAEvent(t *testing.T) {
	t.Parallel()
	const sha = "0123456789abcdef0123456789abcdef01234567"
	tests := []struct {
		name         string
		unconfigured bool
		handler      string
		ev           prwire.SHAEvent
		status       int
		wantErrSub   string
		wantTerminal bool
		wantCalls    int
		wantPath     string
		wantBodySub  string
	}{
		{name: "check run routes by sha", handler: "HandleCheckRunBySHA", ev: prwire.SHAEvent{Repo: "aerial", SHA: sha, Handler: "HandleCheckFailed", Event: prwire.PREvent{HeadSHA: sha, CheckName: "ci"}}, status: 202, wantCalls: 1, wantPath: "/RepoObject/acme%2Faerial/HandleCheckRunBySHA/send", wantBodySub: `"event":{"event":"","repo":"acme/aerial","pr_number":0`},
		{name: "push routes merged by sha", handler: "HandlePushBySHA", ev: prwire.SHAEvent{Repo: "aerial", SHA: sha, Handler: "HandleMerged", Event: prwire.PREvent{MergeSHA: sha}}, status: 202, wantCalls: 1, wantPath: "/RepoObject/acme%2Faerial/HandlePushBySHA/send", wantBodySub: `"merge_sha":"0123456789abcdef0123456789abcdef01234567"`},
		{name: "unknown sha handler rejected without request", handler: "HandleMainPush", ev: prwire.SHAEvent{Repo: "aerial", SHA: sha, Handler: "HandleMerged"}, wantErrSub: "unknown repo sha handler", wantTerminal: true},
		{name: "unroutable pr handler rejected without request", handler: "HandleCheckRunBySHA", ev: prwire.SHAEvent{Repo: "aerial", SHA: sha, Handler: "HandleCheckStatus"}, wantErrSub: "not routable", wantTerminal: true},
		{name: "zero sha rejected without request", handler: "HandlePushBySHA", ev: prwire.SHAEvent{Repo: "aerial", SHA: "0000000", Handler: "HandleMerged"}, wantErrSub: "sha is required", wantTerminal: true},
		{name: "empty repo rejected without request", handler: "HandlePushBySHA", ev: prwire.SHAEvent{SHA: sha, Handler: "HandleMerged"}, wantErrSub: "repo is required", wantTerminal: true},
		{name: "ingress 500 surfaces", handler: "HandleWorkflowRunBySHA", ev: prwire.SHAEvent{Repo: "aerial", SHA: sha, Handler: "HandleCheckPassed"}, status: 500, wantErrSub: "500", wantCalls: 1, wantPath: "/RepoObject/acme%2Faerial/HandleWorkflowRunBySHA/send"},
		{name: "unconfigured fails closed", unconfigured: true, handler: "HandlePushBySHA", ev: prwire.SHAEvent{Repo: "aerial", SHA: sha, Handler: "HandleMerged"}, wantErrSub: "not configured"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reg := startRegistry(t, tc.unconfigured, tc.status, "")
			err := NewClient(reg.url, testOwner, "", "", nil).SendSHAEvent(t.Context(), tc.handler, tc.ev)
			assertErrSub(t, "SendSHAEvent", err, tc.wantErrSub)
			if tc.wantErrSub != "" {
				require.Equal(t, tc.wantTerminal, IsTerminal(err), "IsTerminal")
			}
			reg.mu.Lock()
			defer reg.mu.Unlock()
			calls := reg.calls
			require.Len(t, calls, tc.wantCalls, "calls")
			if tc.wantCalls > 0 {
				require.Equal(t, tc.wantPath, calls[0].path, "call")
				require.NotEmpty(t, calls[0].idKey, "call")
				require.Contains(t, calls[0].body, tc.wantBodySub, "call")
			}
		})
	}
}

func TestClientResolvePRBySHA(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		unconfigured bool
		repo         string
		sha          string
		status       int
		body         string
		wantErrSub   string
		wantCalls    int
		want         prwire.ResolveSHAResponse
	}{
		{name: "indexed sha resolves", repo: "aerial", sha: "abc", status: 200, body: `{"pr_number":7,"branch":"feat","found":true}`, wantCalls: 1, want: prwire.ResolveSHAResponse{PRNumber: 7, Branch: "feat", Found: true}},
		{name: "unknown sha is zero", repo: "aerial", sha: "abc", status: 200, body: `{"pr_number":0,"branch":"","found":false}`, wantCalls: 1},
		{name: "ingress 500 surfaces", repo: "aerial", sha: "abc", status: 500, body: `{"message":"boom"}`, wantErrSub: "500", wantCalls: 1},
		{name: "empty sha rejected without request", repo: "aerial", wantErrSub: "required"},
		{name: "unconfigured fails closed", unconfigured: true, repo: "aerial", sha: "abc", wantErrSub: "not configured"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reg := startRegistry(t, tc.unconfigured, tc.status, tc.body)
			got, err := NewClient(reg.url, testOwner, "", "", nil).ResolvePRBySHA(t.Context(), tc.repo, tc.sha)
			checkRegistryRead(t, "ResolvePRBySHA", tc.want, got, err, tc.wantErrSub)
			assertRegistryCall(t, reg, tc.wantCalls, "/RepoObject/acme%2Faerial/ResolvePRBySHA", `"sha":"abc"`)
		})
	}
}

func TestClientGetDeployView(t *testing.T) {
	t.Parallel()
	const viewBody = `{"found":true,"repo":"acme/aerial","pr_number":7,"status":"deploying","branch":"feat/x","head_sha":"h1","merge_sha":"m1","target_id":"123456789012345678","kustomization_requests":{"core":{"namespace":"flux-system","requested_at":"t1"}},"deployed_kustomizations":["core"],"has_expected_deploy_jobs":true}`
	tests := []struct {
		name         string
		unconfigured bool
		repo         string
		pr           int
		status       int
		body         string
		wantErrSub   string
		wantCalls    int
		want         prwire.DeployView
	}{
		{
			name: "view round-trips", repo: "aerial", pr: 7, status: 200, body: viewBody, wantCalls: 1,
			want: prwire.DeployView{
				Found: true, Repo: "acme/aerial", PRNumber: 7, Status: "deploying", Branch: "feat/x", HeadSHA: "h1", MergeSHA: "m1", TargetID: "123456789012345678",
				KustomizationRequests: map[string]prwire.KustomizationRequest{"core": {Namespace: "flux-system", RequestedAt: "t1"}}, DeployedKustomizations: []string{"core"}, HasExpectedDeployJobs: true,
			},
		},
		{name: "ingress 500 surfaces", repo: "aerial", pr: 7, status: 500, body: `{"message":"boom"}`, wantErrSub: "500", wantCalls: 1},
		{name: "missing pr rejected without request", repo: "aerial", wantErrSub: "required"},
		{name: "unconfigured fails closed", unconfigured: true, repo: "aerial", pr: 7, wantErrSub: "not configured"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reg := startRegistry(t, tc.unconfigured, tc.status, tc.body)
			got, err := NewClient(reg.url, testOwner, "", "", nil).GetDeployView(t.Context(), tc.repo, tc.pr)
			checkRegistryRead(t, "GetDeployView", tc.want, got, err, tc.wantErrSub)
			assertRegistryCall(t, reg, tc.wantCalls, "/PRObject/acme%2Faerial%237/GetDeployView", "{}")
		})
	}
}

func TestClientListRollouts(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name         string
		unconfigured bool
		status       int
		body         string
		wantErrSub   string
		wantCalls    int
		want         []prwire.RolloutRef
	}{
		{name: "rollouts round-trip", status: 200, body: `{"rollouts":[{"repo":"acme/aerial","pr_number":7}]}`, wantCalls: 1, want: []prwire.RolloutRef{{Repo: "acme/aerial", PRNumber: 7}}},
		{name: "empty index", status: 200, body: `{"rollouts":null}`, wantCalls: 1},
		{name: "undecodable body surfaces", status: 200, body: `nope`, wantErrSub: "unmarshal response data", wantCalls: 1},
		{name: "unconfigured fails closed", unconfigured: true, wantErrSub: "not configured"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			reg := startRegistry(t, tc.unconfigured, tc.status, tc.body)
			got, err := NewClient(reg.url, testOwner, "", "", nil).ListRollouts(t.Context())
			checkRegistryRead(t, "ListRollouts", tc.want, got, err, tc.wantErrSub)
			assertRegistryCall(t, reg, tc.wantCalls, "/RepoObject/_rollouts/ListRollouts", "{}")
		})
	}
}
