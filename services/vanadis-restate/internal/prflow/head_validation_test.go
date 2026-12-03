package prflow

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
	"github.com/azylman/aerial/services/vanadis-restate/internal/executor"
	"github.com/azylman/aerial/services/vanadis-restate/internal/model"
	"github.com/azylman/aerial/services/vanadis-restate/internal/store"
)

func TestFlow_RecordPRHeadRevision(t *testing.T) {
	t.Parallel()
	require.False(t, store.PrHeadVerifiedFromContext(nil), "expected false for nil context")
	tests := []struct {
		name, body string
		status     int
		wantHead   string
		wantError  bool
		at         int64
		cold       bool
		repo       string
	}{
		{"redelivered historical head", `{"state":"open","merged":false,"head":{"sha":"head-b"}}`, 200, "head-b", true, 30, false, "owner/repo"},
		{"current head with older delivery timestamp", `{"state":"open","merged":false,"head":{"sha":"head-a"}}`, 200, "head-a", false, 5, false, "owner/repo"},
		{"API unavailable", `{}`, 503, "head-b", true, 30, false, "owner/repo"},
		{"invalid response", `not json`, 200, "head-b", true, 30, false, "owner/repo"},
		{"missing head", `{"state":"open","merged":false}`, 200, "head-b", true, 30, false, "owner/repo"},
		{"unknown stale head", `{"state":"open","merged":false,"head":{"sha":"head-b"}}`, 200, "", true, 30, true, "owner/repo"},
		{"bare repository", `{"state":"open","merged":false,"head":{"sha":"head-a"}}`, 200, "head-a", false, 30, false, "aerial"},
		{"attached fork PR head update", `{"state":"open","merged":false,"head":{"sha":"head-a","repo":{"fork":true,"full_name":"forker/repo"}},"base":{"repo":{"full_name":"owner/repo"}}}`, 200, "head-a", false, 30, false, "owner/repo"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				wantPath := "/repos/owner/repo/pulls/12"
				if tc.repo == "aerial" {
					wantPath = "/repos/azylman/aerial/pulls/12"
				}
				assert.Equal(t, wantPath, r.URL.Path)
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer api.Close()
			exec := executor.NewExecutor("", nil, nil, "", "azylman", api.Client())
			exec.GitHubAPIURL = api.URL
			spy := &checkStatusSpyStore{}
			if tc.cold {
				spy.getBuildErr = errors.New("read unavailable")
			}
			if !tc.cold {
				spy.chunks = []model.VanadisChunk{{ID: "c1", BuildID: "b1", Status: "pr_opened", HeadSHA: "head-b"}}
			}
			f := NewFlow(spy, exec)
			err := f.RecordPRHeadRevision(context.Background(), "c1", prwire.PRLifecycleEvent{Repo: tc.repo, PRNumber: 12, HeadSHA: "head-a", OccurredAt: time.Unix(tc.at, 0)})
			if tc.wantError {
				require.Error(t, err)
				require.Empty(t, spy.resets, "rejected head mutated storage")
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tc.wantHead, spy.chunk("c1").HeadSHA)
		})
	}
}

func TestFlow_CanFallbackThreadRepoLookup(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		event prwire.PRLifecycleEvent
		want  bool
	}{
		{name: "empty target id", event: prwire.PRLifecycleEvent{Branch: "main"}, want: false},
		{name: "quiet event", event: prwire.PRLifecycleEvent{TargetID: "th-1", Quiet: true}, want: false},
		{name: "dependabot branch", event: prwire.PRLifecycleEvent{TargetID: "th-1", Branch: "refs/heads/dependabot/npm/foo-1"}, want: false},
		{name: "renovate branch", event: prwire.PRLifecycleEvent{TargetID: "th-1", Branch: "refs/heads/renovate/go-minor"}, want: false},
		{name: "threaded event", event: prwire.PRLifecycleEvent{TargetID: "th-1", Branch: "main"}, want: true},
		{name: "threaded event without branch", event: prwire.PRLifecycleEvent{TargetID: "th-1"}, want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, CanFallbackThreadRepoLookup(tc.event))
		})
	}
}
