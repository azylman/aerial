package restateclient

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/pkg/restateingresstest"
)

// testOwner is the GitHub owner the client qualifies bare repos with.
const testOwner = "acme"

func checkSendResult(t *testing.T, err error, recs []restateingresstest.Call, wantErr, wantPath string, wantBodySubs []string, wantRequests int, wantIdemPrefix string) {
	t.Helper()
	if wantErr == "" {
		require.NoError(t, err, "send()")
	} else {
		require.ErrorContains(t, err, wantErr, "send()")
	}
	require.Len(t, recs, wantRequests, "requests")
	if wantPath == "" {
		return
	}
	assert.Equal(t, http.MethodPost, recs[0].Method, "method")
	assert.Equal(t, wantPath, recs[0].Path, "path")
	// Every one-way send carries a key: prefix plus a 16-hex payload digest.
	// The digest value itself is pinned by TestSendIdempotencyKey.
	assert.True(t, strings.HasPrefix(recs[0].IdempotencyKey, wantIdemPrefix), "idempotencyKey = %q, want prefix %q plus 16 hex digest", recs[0].IdempotencyKey, wantIdemPrefix)
	assert.Len(t, recs[0].IdempotencyKey, len(wantIdemPrefix)+16, "idempotencyKey = %q, want prefix %q plus 16 hex digest", recs[0].IdempotencyKey, wantIdemPrefix)

	for _, sub := range wantBodySubs {
		assert.Contains(t, string(recs[0].Body), sub, "body %q missing %q", recs[0].Body, sub)
	}
}

// failingRoundTripper is a hermetic http.RoundTripper that always returns a
// transport error without opening a socket, avoiding ephemeral-port reuse
// races across parallel httptest servers.
type failingRoundTripper struct{}

func (failingRoundTripper) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("dial tcp 127.0.0.1:0: connect: connection refused")
}

// resolveTestClient maps a row's baseURL to the client endpoint and optional
// HTTP client: "" is the fake ingress, "unconfigured" is no endpoint, "refused"
// is a failing transport, anything else is used verbatim.
func resolveTestClient(t *testing.T, srv *restateingresstest.Server, override string) (string, *http.Client) {
	t.Helper()
	switch override {
	case "":
		return srv.URL(), nil
	case "unconfigured":
		return "", nil
	case "refused":
		return srv.URL(), &http.Client{Transport: failingRoundTripper{}}
	}
	return override, nil
}

func TestSendPREvent(t *testing.T) {
	t.Parallel()
	ev := prwire.PREvent{Event: "check_failed", Repo: "aerial", PRNumber: 101, HeadSHA: "abc123"}
	const failedPath = "/PRObject/acme/aerial#101/HandleCheckFailed/send"
	tests := []struct {
		name           string
		baseURL        string
		owner          string
		handler        string
		event          prwire.PREvent
		serverStatus   int
		identity       string
		wantErr        string
		wantPath       string
		wantBodySubs   []string
		wantRequests   int
		wantIdemPrefix string
	}{
		{name: "unmanaged check failed with build id routes to PRObject", owner: testOwner, handler: "HandleCheckFailed", event: prwire.PREvent{Event: "check_failed", Repo: "aerial", PRNumber: 101, HeadSHA: "abc123", CheckName: "lint", BuildID: "build-1", Unmanaged: true}, wantPath: failedPath, wantBodySubs: []string{`"head_sha":"abc123"`, `"build_id":"build-1"`, `"unmanaged":true`}, wantRequests: 1, wantIdemPrefix: "HandleCheckFailed:"},
		{name: "idempotency key propagated when set", owner: testOwner, handler: "HandleCheckFailed", event: ev, identity: "gh:delivery-1", wantPath: failedPath, wantBodySubs: []string{`"head_sha":"abc123"`}, wantRequests: 1, wantIdemPrefix: "HandleCheckFailed:gh:delivery-1:"},
		{name: "bare repo normalizes with owner prefix", owner: testOwner, handler: "HandleCheckPassed", event: prwire.PREvent{Event: "check_passed", Repo: "mirrormere", PRNumber: 7, HeadSHA: "def456"}, serverStatus: 202, wantPath: "/PRObject/acme/mirrormere#7/HandleCheckPassed/send", wantBodySubs: []string{`"repo":"acme/mirrormere"`}, wantRequests: 1, wantIdemPrefix: "HandleCheckPassed:"},
		{name: "owned merged carries merge sha", owner: testOwner, handler: "HandleMerged", event: prwire.PREvent{Event: "merged", Repo: "acme/aerial", PRNumber: 101, MergeSHA: "merge999", BuildID: "build-9"}, wantPath: "/PRObject/acme/aerial#101/HandleMerged/send", wantBodySubs: []string{`"merge_sha":"merge999"`}, wantRequests: 1, wantIdemPrefix: "HandleMerged:"},
		{name: "agent never changes the PRObject target", owner: testOwner, handler: "HandleCheckPassed", event: prwire.PREvent{Repo: "aerial", PRNumber: 1, Agent: "agent-alpha"}, wantPath: "/PRObject/acme/aerial#1/HandleCheckPassed/send", wantBodySubs: []string{`"agent":"agent-alpha"`}, wantRequests: 1, wantIdemPrefix: "HandleCheckPassed:"},
		{name: "qualified repo keeps its owner", owner: testOwner, handler: "HandleCheckPassed", event: prwire.PREvent{Event: "check_passed", Repo: "x/y", PRNumber: 3}, wantPath: "/PRObject/x/y#3/HandleCheckPassed/send", wantBodySubs: []string{`"repo":"x/y"`}, wantRequests: 1, wantIdemPrefix: "HandleCheckPassed:"},
		{name: "bare repo without owner sends nothing", handler: "HandleCheckPassed", event: prwire.PREvent{Event: "check_passed", Repo: "aerial", PRNumber: 3}, wantErr: "github_owner is unset"},
		{name: "qualified repo needs no owner", handler: "HandleCheckPassed", event: prwire.PREvent{Event: "check_passed", Repo: "acme/aerial", PRNumber: 3}, wantPath: "/PRObject/acme/aerial#3/HandleCheckPassed/send", wantRequests: 1, wantIdemPrefix: "HandleCheckPassed:"},
		{name: "unknown handler sends nothing", owner: testOwner, handler: "RoutePREvent", event: prwire.PREvent{Event: "merged", Repo: "aerial", PRNumber: 101, HeadSHA: "abc123"}, wantErr: "unknown pr handler"},
		{name: "empty repo sends nothing", owner: testOwner, handler: "HandleClosed", event: prwire.PREvent{Event: "closed", PRNumber: 101, HeadSHA: "abc123"}, wantErr: "repo is required"},
		{name: "bad pr number sends nothing", owner: testOwner, handler: "HandleClosed", event: prwire.PREvent{Event: "closed", Repo: "aerial", HeadSHA: "abc123"}, wantErr: "pr_number is required"},
		{name: "unconfigured endpoint sends nothing", owner: testOwner, baseURL: "unconfigured", handler: "HandleCheckFailed", event: ev, wantErr: "restate is not configured"},
		{name: "refused endpoint surfaces error", owner: testOwner, baseURL: "refused", handler: "HandleCheckFailed", event: ev, wantErr: "restate ingress request failed"},
		{name: "malformed endpoint surfaces error", owner: testOwner, baseURL: "http://restate bad", handler: "HandleCheckFailed", event: ev, wantErr: "restate ingress request failed"},
		{name: "server error surfaces status", owner: testOwner, handler: "HandleCheckFailed", event: ev, serverStatus: 500, wantErr: "500", wantPath: failedPath, wantRequests: 1, wantIdemPrefix: "HandleCheckFailed:"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := restateingresstest.New(t)
			srv.Routes = map[string]restateingresstest.Response{tc.wantPath: {Status: tc.serverStatus}}
			baseURL, httpClient := resolveTestClient(t, srv, tc.baseURL)
			c := NewClient(baseURL, tc.owner, "", "", httpClient)
			ctx := t.Context()
			if tc.identity != "" {
				ctx = WithEventIdentity(ctx, tc.identity)
			}
			err := c.SendPREvent(ctx, tc.handler, tc.event)
			checkSendResult(t, err, srv.Calls(), tc.wantErr, tc.wantPath, tc.wantBodySubs, tc.wantRequests, tc.wantIdemPrefix)
		})
	}
}

func TestSendRepoEvent(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name           string
		baseURL        string
		handler        string
		event          prwire.RepoEvent
		identity       string
		wantErr        string
		wantPath       string
		wantBodySubs   []string
		wantRequests   int
		wantIdemPrefix string
	}{
		{name: "main push routes to RepoObject", handler: "HandleMainPush", event: prwire.RepoEvent{Repo: "aerial", MainSHA: "abc123"}, wantPath: "/RepoObject/acme/aerial/HandleMainPush/send", wantBodySubs: []string{`"main_sha":"abc123"`}, wantRequests: 1, wantIdemPrefix: "HandleMainPush:"},
		{name: "idempotency key propagated when set", handler: "HandleMainPush", event: prwire.RepoEvent{Repo: "aerial", MainSHA: "abc123"}, identity: "gh:delivery-2", wantPath: "/RepoObject/acme/aerial/HandleMainPush/send", wantBodySubs: []string{`"main_sha":"abc123"`}, wantRequests: 1, wantIdemPrefix: "HandleMainPush:gh:delivery-2:"},
		{name: "unconfigured endpoint sends nothing", baseURL: "unconfigured", handler: "HandleMainPush", event: prwire.RepoEvent{Repo: "aerial", MainSHA: "abc123"}, wantErr: "restate is not configured"},
		{name: "unknown handler sends nothing", handler: "RoutePREvent", event: prwire.RepoEvent{Repo: "aerial", MainSHA: "abc123"}, wantErr: "unknown repo handler"},
		{name: "pr handler rejected for repo event", handler: "HandleCheckFailed", event: prwire.RepoEvent{Repo: "aerial", MainSHA: "abc123"}, wantErr: "unknown repo handler"},
		{name: "empty repo sends nothing", handler: "HandleMainPush", event: prwire.RepoEvent{MainSHA: "abc123"}, wantErr: "repo is required"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := restateingresstest.New(t)
			baseURL, httpClient := resolveTestClient(t, srv, tc.baseURL)
			c := NewClient(baseURL, testOwner, "", "", httpClient)
			ctx := t.Context()
			if tc.identity != "" {
				ctx = WithEventIdentity(ctx, tc.identity)
			}
			err := c.SendRepoEvent(ctx, tc.handler, tc.event)
			checkSendResult(t, err, srv.Calls(), tc.wantErr, tc.wantPath, tc.wantBodySubs, tc.wantRequests, tc.wantIdemPrefix)
		})
	}
}

func assertPolicySend(t *testing.T, wantPath string, validFn, invalidFn func(*Client) error) {
	t.Helper()
	srv := restateingresstest.New(t)
	c := NewClient(srv.URL(), testOwner, "", "", nil)
	require.NoError(t, validFn(c))
	calls := srv.Calls()
	require.Len(t, calls, 1)
	assert.Equal(t, wantPath, calls[0].Path)
	require.ErrorIs(t, invalidFn(c), ErrInvalidEvent)
}

func TestSendDeployPolicyHandlers(t *testing.T) {
	t.Parallel()
	ctx := WithEventIdentity(t.Context(), "flux:1")
	assertPolicySend(t, "/PRDeployRouter/HandleDeployAlert/send",
		func(c *Client) error {
			return c.SendDeployAlertToRouter(ctx, prwire.DeployAlertEvent{
				Event:          "sync_success",
				Repo:           "aerial",
				InvolvedObject: &prwire.FluxInvolvedObject{Kind: "Kustomization", Name: "core", Namespace: "flux-system"},
			})
		},
		func(c *Client) error { return c.SendDeployAlertToRouter(ctx, prwire.DeployAlertEvent{}) },
	)
	assertPolicySend(t, "/PRObject/acme/aerial#7/HandleDeployAlert/send",
		func(c *Client) error {
			return c.SendPRDeployAlert(ctx, prwire.DeployAlertEvent{Event: "deploy_failed", Repo: "aerial", PRNumber: 7})
		},
		func(c *Client) error {
			return c.SendPRDeployAlert(ctx, prwire.DeployAlertEvent{Event: "deploy_failed", Repo: "aerial"})
		},
	)
	assertPolicySend(t, "/PRObject/acme/aerial#7/HandleMainWorkflowRun/send",
		func(c *Client) error {
			return c.SendPRMainWorkflowRun(ctx, prwire.MainWorkflowRunEvent{Repo: "aerial", PRNumber: 7, HeadSHA: "abc123", Status: "in_progress"})
		},
		func(c *Client) error {
			return c.SendPRMainWorkflowRun(ctx, prwire.MainWorkflowRunEvent{Repo: "aerial", PRNumber: 7})
		},
	)
	assertPolicySend(t, "/PRObject/acme/aerial#7/HandleBuildMetadataRefresh/send",
		func(c *Client) error {
			return c.SendPRBuildMetadataRefresh(ctx, prwire.BuildMetadataRefreshEvent{
				Repo: "aerial", PRNumber: 7, HeadSHA: "abc123", RunID: 99,
				CheckUpdatedFact: &prwire.PRLifecycleEvent{Event: "check_updated"},
			})
		},
		func(c *Client) error {
			return c.SendPRBuildMetadataRefresh(ctx, prwire.BuildMetadataRefreshEvent{Repo: "aerial", PRNumber: 7, HeadSHA: "abc123"})
		},
	)
	assertPolicySend(t, "/RepoObject/acme/aerial/HandleDeployAlertBySHA/send",
		func(c *Client) error {
			return c.SendRepoDeployAlertBySHA(ctx, prwire.DeployAlertEvent{Event: "deploy_failed", Repo: "aerial", CommitSHA: "abc123"})
		},
		func(c *Client) error {
			return c.SendRepoDeployAlertBySHA(ctx, prwire.DeployAlertEvent{Event: "deploy_failed", Repo: "aerial"})
		},
	)
	assertPolicySend(t, "/RepoObject/acme/aerial/HandleMainWorkflowRunBySHA/send",
		func(c *Client) error {
			return c.SendRepoMainWorkflowRunBySHA(ctx, prwire.MainWorkflowRunEvent{Repo: "aerial", HeadSHA: "abc123", Status: "completed"})
		},
		func(c *Client) error {
			return c.SendRepoMainWorkflowRunBySHA(ctx, prwire.MainWorkflowRunEvent{Repo: "aerial"})
		},
	)

	// Unconfigured client and validation edge branches.
	unconfigured := NewClient("", testOwner, "", "", nil)
	require.ErrorContains(t, unconfigured.SendDeployAlertToRouter(ctx, prwire.DeployAlertEvent{Event: "sync_success", Repo: "aerial"}), "restate is not configured")
	require.ErrorContains(t, unconfigured.SendPRDeployAlert(ctx, prwire.DeployAlertEvent{Event: "deploy_failed", Repo: "aerial", PRNumber: 7}), "restate is not configured")
	require.ErrorContains(t, unconfigured.SendPRMainWorkflowRun(ctx, prwire.MainWorkflowRunEvent{Repo: "aerial", PRNumber: 7, HeadSHA: "abc123"}), "restate is not configured")
	require.ErrorContains(t, unconfigured.SendPRBuildMetadataRefresh(ctx, prwire.BuildMetadataRefreshEvent{Repo: "aerial", PRNumber: 7, HeadSHA: "abc123", RunID: 99}), "restate is not configured")
	require.ErrorContains(t, unconfigured.SendRepoDeployAlertBySHA(ctx, prwire.DeployAlertEvent{Event: "deploy_failed", Repo: "aerial", CommitSHA: "abc123"}), "restate is not configured")
	require.ErrorContains(t, unconfigured.SendRepoMainWorkflowRunBySHA(ctx, prwire.MainWorkflowRunEvent{Repo: "aerial", HeadSHA: "abc123"}), "restate is not configured")

	srv := restateingresstest.New(t)
	noOwner := NewClient(srv.URL(), "", "", "", nil)
	require.ErrorIs(t, noOwner.SendDeployAlertToRouter(ctx, prwire.DeployAlertEvent{Event: "sync_success", Repo: "aerial"}), ErrInvalidEvent)
	require.ErrorIs(t, noOwner.SendDeployAlertToRouter(ctx, prwire.DeployAlertEvent{Event: "sync_success"}), ErrInvalidEvent)
	require.ErrorIs(t, noOwner.SendPRDeployAlert(ctx, prwire.DeployAlertEvent{}), ErrInvalidEvent)
	require.ErrorIs(t, noOwner.SendPRDeployAlert(ctx, prwire.DeployAlertEvent{Event: "deploy_failed", Repo: "aerial"}), ErrInvalidEvent)
	require.ErrorIs(t, noOwner.SendPRMainWorkflowRun(ctx, prwire.MainWorkflowRunEvent{Repo: "aerial"}), ErrInvalidEvent)
	require.ErrorIs(t, noOwner.SendPRMainWorkflowRun(ctx, prwire.MainWorkflowRunEvent{Repo: "acme/aerial"}), ErrInvalidEvent)
	require.ErrorIs(t, noOwner.SendPRBuildMetadataRefresh(ctx, prwire.BuildMetadataRefreshEvent{Repo: "aerial"}), ErrInvalidEvent)
	require.ErrorIs(t, noOwner.SendPRBuildMetadataRefresh(ctx, prwire.BuildMetadataRefreshEvent{Repo: "acme/aerial"}), ErrInvalidEvent)
	require.ErrorIs(t, noOwner.SendPRBuildMetadataRefresh(ctx, prwire.BuildMetadataRefreshEvent{Repo: "acme/aerial", PRNumber: 7}), ErrInvalidEvent)
	require.ErrorIs(t, noOwner.SendRepoDeployAlertBySHA(ctx, prwire.DeployAlertEvent{}), ErrInvalidEvent)
	require.ErrorIs(t, noOwner.SendRepoDeployAlertBySHA(ctx, prwire.DeployAlertEvent{Event: "deploy_failed", Repo: "aerial"}), ErrInvalidEvent)
	require.ErrorIs(t, noOwner.SendRepoMainWorkflowRunBySHA(ctx, prwire.MainWorkflowRunEvent{Repo: "aerial"}), ErrInvalidEvent)
}

func TestSendIdempotencyKey(t *testing.T) {
	t.Parallel()
	// Digests are the first 8 bytes of sha256 over the payload, derived
	// independently with sha256sum.
	tests := []struct {
		name     string
		identity string
		handler  string
		payload  string
		want     string
	}{
		{name: "identity scopes handler and payload digest", identity: "gh:delivery-1", handler: "HandleMerged", payload: `{"repo":"acme/aerial"}`, want: "HandleMerged:gh:delivery-1:2f800cb1c1b440ac"},
		{name: "blank identity falls back to payload digest", identity: "  ", handler: "HandleMainPush", payload: `{"repo":"acme/aerial"}`, want: "HandleMainPush:2f800cb1c1b440ac"},
		{name: "empty payload still digests", identity: "deploy:k1", handler: "HandleRolloutProgress", payload: "", want: "HandleRolloutProgress:deploy:k1:e3b0c44298fc1c14"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, SendIdempotencyKey(tc.identity, tc.handler, []byte(tc.payload)), "SendIdempotencyKey()")
		})
	}
}

func TestIsTerminal(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name      string
		err       error
		status    int
		body      string
		errSource string
		wrap      bool
		want      bool
	}{
		{name: "nil is not terminal", err: nil, want: false},
		{name: "invalid event is terminal", err: fmt.Errorf("%w: repo is required", ErrInvalidEvent), want: true},
		{name: "restate invocation 500 is terminal", status: http.StatusInternalServerError, body: `{"message":"handler failed"}`, errSource: "invocation", want: true},
		{name: "bad request is terminal", status: http.StatusBadRequest, body: `{"message":"bad request"}`, want: true},
		{name: "wrapped not found is terminal", status: http.StatusNotFound, body: `{"message":"no service"}`, wrap: true, want: true},
		{name: "unregistered service not found retries", status: http.StatusNotFound, body: `{"message":"service 'PRDeployRouter' not found, make sure the service is registered"}`, want: false},
		{name: "wrapped unregistered service not found retries", status: http.StatusNotFound, body: `{"message":"service 'PRDeployRouter' not found, make sure the service is registered"}`, wrap: true, want: false},
		{name: "unknown handler on registered service is terminal", status: http.StatusNotFound, body: `{"message":"handler 'Unknown' not found in service 'PRDeployRouter'"}`, want: true},
		{name: "request timeout retries", status: http.StatusRequestTimeout, body: `{"message":"timeout"}`, want: false},
		{name: "too many requests retries", status: http.StatusTooManyRequests, body: `{"message":"slow down"}`, want: false},
		{name: "server error retries", status: http.StatusServiceUnavailable, body: `{"message":"unavailable"}`, want: false},
		{name: "non-json proxy error retries", status: http.StatusBadGateway, body: "<html>502 Bad Gateway</html>", want: false},
		{name: "transport error retries", err: errors.New("restate ingress request failed: dial tcp: refused"), want: false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.err
			if tc.status != 0 {
				var baseURL string
				if tc.errSource != "" {
					srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
						w.Header().Set("X-Restate-Error-Source", tc.errSource)
						w.WriteHeader(tc.status)
						_, _ = w.Write([]byte(tc.body))
					}))
					t.Cleanup(srv.Close)
					baseURL = srv.URL
				} else {
					srv := restateingresstest.New(t)
					srv.Routes = map[string]restateingresstest.Response{
						"/PRObject/acme/aerial#1/HandleCheckFailed/send": {Status: tc.status, Body: tc.body},
					}
					baseURL = srv.URL()
				}
				c := NewClient(baseURL, testOwner, "", "", nil)
				err = c.SendPREvent(t.Context(), "HandleCheckFailed", prwire.PREvent{Repo: "aerial", PRNumber: 1})
				if tc.wrap {
					err = fmt.Errorf("send: %w", err)
				}
			}
			assert.Equal(t, tc.want, IsTerminal(err), "IsTerminal")
		})
	}
}
