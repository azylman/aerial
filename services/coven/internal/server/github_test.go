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
	if got := r.Header.Get("X-Github-Api-Version"); got != "2022-11-28" {
		t.Errorf("X-Github-Api-Version = %q, want 2022-11-28", got)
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
				MergeMethod   string `json:"mergeMethod"`
			} `json:"input"`
		} `json:"variables"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		t.Fatalf("decode GraphQL payload: %v", err)
	}
	if payload.Variables.Input.PullRequestID != wantNodeID {
		t.Errorf("pullRequestId = %q, want %q", payload.Variables.Input.PullRequestID, wantNodeID)
	}
	if payload.Variables.Input.MergeMethod != "SQUASH" {
		t.Errorf("mergeMethod = %q, want SQUASH", payload.Variables.Input.MergeMethod)
	}
}

func TestGitHubSkillPublisher_enableAutoMerge(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		nodeID    string
		status    int
		body      string
		wantCalls int
		wantErr   bool
		errSubstr string
	}{
		{
			name:      "success",
			nodeID:    "PR_kwDO123",
			status:    http.StatusOK,
			body:      `{"data":{"enablePullRequestAutoMerge":{"pullRequest":{"autoMergeRequest":{"enabledAt":"2026-11-30T00:00:00Z","mergeMethod":"SQUASH"}}}}}`,
			wantCalls: 1,
		},
		{
			name:      "graphql errors on HTTP 200 surface as error",
			nodeID:    "PR_kwDO123",
			status:    http.StatusOK,
			body:      `{"data":null,"errors":[{"message":"Pull request auto merge is not allowed for this repository"}]}`,
			wantCalls: 1,
			wantErr:   true,
			errSubstr: "Pull request auto merge is not allowed for this repository",
		},
		{
			name:      "http error status returns error",
			nodeID:    "PR_kwDO123",
			status:    http.StatusInternalServerError,
			body:      `{"message":"internal error"}`,
			wantCalls: 1,
			wantErr:   true,
			errSubstr: "500",
		},
		{
			name:      "empty nodeID is a no-op",
			nodeID:    "   ",
			wantCalls: 0,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			calls := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				assertAutoMergeGraphQLRequest(t, r, strings.TrimSpace(tc.nodeID))
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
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
			if calls != tc.wantCalls {
				t.Errorf("server calls = %d, want %d", calls, tc.wantCalls)
			}
		})
	}
}
