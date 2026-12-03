package model

import (
	"bytes"
	"encoding/json"
	"io"
	"regexp"
	"strings"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/prwire"
)

const errDomain = "synapse.model"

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

// IsMainBuildEvent reports whether a producer event builds the default branch
// itself (as opposed to a PR's synthetic merge revision).
func IsMainBuildEvent(event string) bool {
	return event == BuildEventPush || event == BuildEventDispatch
}

func IsBuildMetadataCheck(name string) bool {
	return name == BuildMetadataCheckName || name == BuildMetadataResultCheckName
}

func ValidWorkflowPath(path string) bool {
	return strings.HasPrefix(path, ".github/workflows/") &&
		!strings.Contains(strings.TrimPrefix(path, ".github/workflows/"), "/") &&
		(strings.HasSuffix(path, ".yml") || strings.HasSuffix(path, ".yaml")) &&
		!strings.Contains(path, "..")
}

// ParseBuildMetadata validates structure only. It never authorizes promotion.
func ParseBuildMetadata(raw []byte) (prwire.BuildMetadata, error) {
	var m prwire.BuildMetadata
	if len(raw) == 0 || len(raw) > 65536 {
		return m, oops.In(errDomain).Errorf("invalid metadata size")
	}
	if err := rejectDuplicateMetadataKeys(json.NewDecoder(bytes.NewReader(raw))); err != nil {
		return m, err
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return m, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return m, oops.In(errDomain).Errorf("trailing metadata")
	}
	if !validBuildMetadataIdentity(m) || m.Kind == prwire.BuildMetadataProgress {
		return m, oops.In(errDomain).Errorf("invalid metadata identity")
	}
	if err := validateBuildMetadataResults(m); err != nil {
		return m, err
	}
	return m, nil
}

func validBuildMetadataIdentity(m prwire.BuildMetadata) bool {
	return validBuildMetadataRun(m) && validBuildMetadataSource(m)
}

func validBuildMetadataRun(m prwire.BuildMetadata) bool {
	return m.Version == 1 &&
		(m.Kind == prwire.BuildMetadataManifest || m.Kind == prwire.BuildMetadataFinal || m.Kind == prwire.BuildMetadataResult || m.Kind == prwire.BuildMetadataProgress) &&
		MetadataRepo.MatchString(m.Repository) &&
		ValidWorkflowPath(m.WorkflowPath) &&
		m.RunID > 0 && m.RunNumber > 0 && m.RunAttempt > 0
}

func validBuildMetadataSource(m prwire.BuildMetadata) bool {
	return MetadataSHA.MatchString(m.SourceSHA) &&
		MetadataSHA.MatchString(m.ExecutionSHA) &&
		(m.Event == GHEventPullRequest || IsMainBuildEvent(m.Event)) &&
		(m.PRNumber == nil || *m.PRNumber > 0)
}

func validateBuildMetadataResults(m prwire.BuildMetadata) error {
	if m.Selected == nil {
		return oops.In(errDomain).Errorf("missing selected services")
	}
	if !validBuildMetadataTransport(m) {
		return oops.In(errDomain).Errorf("invalid transport result")
	}
	if m.Kind == prwire.BuildMetadataManifest && len(m.Results) > 0 {
		return oops.In(errDomain).Errorf("manifest contains results")
	}
	selected := map[string]string{}
	for _, s := range m.Selected {
		if !MetadataName.MatchString(s.Service) || !MetadataName.MatchString(s.ImageName) || selected[s.Service] != "" {
			return oops.In(errDomain).Errorf("invalid selection")
		}
		selected[s.Service] = s.ImageName
	}
	seen := map[string]bool{}
	for _, r := range m.Results {
		if seen[r.Service] || selected[r.Service] != r.ImageName || r.ImageName == "" || r.SourceAttempt < 1 || r.SourceAttempt > m.RunAttempt || !validBuildResultState(r.State) || (r.Pushed && r.State != ConclusionSuccess) {
			return oops.In(errDomain).Errorf("invalid result")
		}
		seen[r.Service] = true
	}
	if m.Kind == prwire.BuildMetadataFinal && len(m.Results) != len(m.Selected) {
		return oops.In(errDomain).Errorf("incomplete final results")
	}
	return nil
}

func validBuildResultState(s string) bool {
	return s == BuildResultRunning || s == ConclusionSuccess || s == BuildResultFailure || s == BuildResultCancelled
}

// rejectDuplicateMetadataKeys rejects ambiguous objects at every nesting level.
func rejectDuplicateMetadataKeys(dec *json.Decoder) error {
	token, tokenErr := dec.Token()
	if tokenErr != nil {
		return tokenErr
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return err
			}
			name, ok := key.(string)
			if !ok || name != strings.ToLower(name) || seen[name] {
				return oops.In(errDomain).Errorf("duplicate metadata key")
			}
			seen[name] = true
			if err := rejectDuplicateMetadataKeys(dec); err != nil {
				return err
			}
		}
	case '[':
		for dec.More() {
			if err := rejectDuplicateMetadataKeys(dec); err != nil {
				return err
			}
		}
	default:
		return oops.In(errDomain).Errorf("unexpected JSON delimiter")
	}
	_, closeErr := dec.Token()
	return closeErr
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

func validBuildMetadataTransport(m prwire.BuildMetadata) bool {
	if m.Kind != prwire.BuildMetadataResult {
		return true
	}
	return MetadataName.MatchString(m.Service) &&
		MetadataName.MatchString(m.ImageName) &&
		validBuildResultState(m.State) &&
		m.SourceAttempt > 0 &&
		m.SourceAttempt <= m.RunAttempt &&
		(!m.Pushed || m.State == ConclusionSuccess)
}
