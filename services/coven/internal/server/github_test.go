package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func assertAutoMergeGraphQLRequest(t *testing.T, r *http.Request, wantNodeID string) {
	t.Helper()
	assert.Equal(t, http.MethodPost, r.Method, "request method")
	assert.Equal(t, "/graphql", r.URL.Path, "request path")
	assert.Equal(t, "Bearer test-pat", r.Header.Get("Authorization"))
	assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
	var payload struct {
		Variables struct {
			Input struct {
				PullRequestID string `json:"pullRequestId"`
			} `json:"input"`
		} `json:"variables"`
	}
	if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&payload), "decode GraphQL payload") {
		return
	}
	assert.Equal(t, wantNodeID, payload.Variables.Input.PullRequestID, "pullRequestId")
}

func TestGitHubSkillPublisher_enableAutoMerge(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		nodeID    string
		body      string
		wantErr   bool
		errSubstr string
	}{
		{
			name:   "success",
			nodeID: "PR_kwDO123",
			body:   `{"data":{"enablePullRequestAutoMerge":{"pullRequest":{"autoMergeRequest":{"enabledAt":"2026-11-30T00:00:00Z","mergeMethod":"SQUASH"}}}}}`,
		},
		{
			name:      "graphql errors on HTTP 200 surface as error",
			nodeID:    "PR_kwDO123",
			body:      `{"data":null,"errors":[{"message":"Pull request auto merge is not allowed for this repository"}]}`,
			wantErr:   true,
			errSubstr: "Pull request auto merge is not allowed for this repository",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				assertAutoMergeGraphQLRequest(t, r, tc.nodeID)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()

			pub := NewGitHubSkillPublisher(GitHubSkillPublisherConfig{
				Token:      "test-pat",
				BaseURL:    srv.URL,
				HTTPClient: srv.Client(),
			})

			err := pub.enableAutoMerge(context.Background(), tc.nodeID)
			if tc.wantErr {
				require.Error(t, err, "enableAutoMerge()")
			} else {
				require.NoError(t, err, "enableAutoMerge()")
			}
			if tc.wantErr && tc.errSubstr != "" {
				assert.ErrorContains(t, err, tc.errSubstr, "enableAutoMerge()")
			}
			assert.Equal(t, 1, calls, "server calls")
		})
	}
}
