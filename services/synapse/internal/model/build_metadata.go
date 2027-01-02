package model

import "regexp"

const (
	BuildMetadataCheckName       = "build-metadata"
	BuildMetadataResultCheckName = "build-metadata-result"

	BuildEventPush     = "push"
	BuildEventDispatch = "workflow_dispatch"

	BuildResultRunning   = "running"
	BuildResultFailure   = "failure"
	BuildResultCancelled = "cancelled"

	ConclusionSuccess  = "success"
	GHEventPullRequest = "pull_request"
)

var (
	MetadataSHA  = regexp.MustCompile(`^[a-f0-9]{40}$`)
	MetadataRepo = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	MetadataName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
)

func IsBuildMetadataCheck(name string) bool {
	return name == BuildMetadataCheckName || name == BuildMetadataResultCheckName
}

type GitHubCheckRunsResponse struct {
	CheckRuns []GitHubMetadataCheck `json:"check_runs"`
}

type GitHubMetadataCheck struct {
	ID         int64  `json:"id"`
	HeadSHA    string `json:"head_sha"`
	ExternalID string `json:"external_id"`
	App        struct {
		ID   int64  `json:"id"`
		Slug string `json:"slug"`
	} `json:"app"`
	CheckSuite struct {
		ID int64 `json:"id"`
	} `json:"check_suite"`
	Output struct {
		Title   string `json:"title"`
		Summary string `json:"summary"`
		Text    string `json:"text"`
	} `json:"output"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
}
