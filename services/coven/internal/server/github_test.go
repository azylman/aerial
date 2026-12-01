package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func assertAutoMergeGraphQLRequest(t *testing.T, r *http.Request, wantNodeID string) {
	t.Helper()
	if r.Method != http.MethodPost || r.URL.Path != "/graphql" {
		t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
	}
	if got := r.Header.Get("Authorization"); got != "Bearer test-pat" {
		t.Errorf("Authorization = %q, want Bearer test-pat", got)
	}
	if got := r.Header.Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	var payload struct {
		Variables struct {
			Input struct {
				PullRequestID string `json:"pullRequestId"`
			} `json:"input"`
		} `json:"variables"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		t.Errorf("decode GraphQL payload: %v", err)
		return
	}
	if payload.Variables.Input.PullRequestID != wantNodeID {
		t.Errorf("pullRequestId = %q, want %q", payload.Variables.Input.PullRequestID, wantNodeID)
	}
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
			if (err != nil) != tc.wantErr {
				t.Fatalf("enableAutoMerge() err = %v, wantErr = %v", err, tc.wantErr)
			}
			if tc.wantErr && tc.errSubstr != "" && !strings.Contains(err.Error(), tc.errSubstr) {
				t.Errorf("enableAutoMerge() err = %q, want substring %q", err.Error(), tc.errSubstr)
			}
			if calls != 1 {
				t.Errorf("server calls = %d, want 1", calls)
			}
		})
	}
}
