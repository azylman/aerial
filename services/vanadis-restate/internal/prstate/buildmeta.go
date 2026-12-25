package prstate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/prwire"
)

// BuildMetadataActionsAppID is GitHub's official Actions app, verified against
// each producer run's authoritative check-suite API. Transport checks created by
// any other app are never treated as producer output.
const BuildMetadataActionsAppID int64 = 15368

const (
	MaxMetadataListPages  = 20
	MetadataListPageSize  = 100
	MetadataExternalParts = 6
	DefaultMainBranch     = "main"

	buildMetadataCheckName       = "build-metadata"
	buildMetadataResultCheckName = "build-metadata-result"

	buildEventPush       = "push"
	buildEventDispatch   = "workflow_dispatch"
	ghEventPullRequest   = "pull_request"
	statusCompleted      = "completed"
	conclusionSuccess    = "success"
	buildResultFailure   = "failure"
	buildResultCancelled = "cancelled"
)

var (
	MetadataSHA    = regexp.MustCompile(`^[a-f0-9]{40}$`)
	MetadataRepo   = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)
	MetadataName   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	MetadataDigest = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

	ErrStaleWorkflowEvent   = errors.New("stale workflow run attempt")
	ErrNotImageWorkflow     = errors.New("workflow run is not the image producer")
	ErrWorkflowRunPending   = errors.New("workflow run not yet completed")
	ErrBuildMetadataMissing = errors.New("required build metadata missing")
)

// MetadataWorkflowRun is the authoritative workflow run API identity.
type MetadataWorkflowRun struct {
	ID           int64  `json:"id"`
	RunNumber    int64  `json:"run_number"`
	RunAttempt   int    `json:"run_attempt"`
	Path         string `json:"path"`
	Event        string `json:"event"`
	HeadSHA      string `json:"head_sha"`
	HeadBranch   string `json:"head_branch"`
	Status       string `json:"status"`
	Conclusion   string `json:"conclusion"`
	RepoFullName string `json:"repo_full_name"`
}

// UnmarshalJSON decodes both flat MetadataWorkflowRun and GitHub's nested repository.full_name wire format.
func (r *MetadataWorkflowRun) UnmarshalJSON(data []byte) error {
	type alias MetadataWorkflowRun
	var aux struct {
		alias

		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	*r = MetadataWorkflowRun(aux.alias)
	if r.RepoFullName == "" {
		r.RepoFullName = aux.Repository.FullName
	}
	return nil
}

// WorkflowRunEvent is the exact run identity a workflow_run webhook delivered.
type WorkflowRunEvent struct {
	ID           int64  `json:"id"`
	Attempt      int    `json:"attempt"`
	HeadSHA      string `json:"head_sha"`
	WorkflowPath string `json:"workflow_path,omitempty"`
	Event        string `json:"event,omitempty"`
}

// GitHubMetadataCheck is one check run returned by GitHub's commit check-runs API.
type GitHubMetadataCheck struct {
	ID         int64  `json:"id"`
	HeadSHA    string `json:"head_sha"`
	ExternalID string `json:"external_id"`
	AppID      int64  `json:"app_id"`
	OutputText string `json:"output_text"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
}

// UnmarshalJSON decodes both flat GitHubMetadataCheck and GitHub's nested app.id / output.text wire format.
func (c *GitHubMetadataCheck) UnmarshalJSON(data []byte) error {
	type alias GitHubMetadataCheck
	var aux struct {
		alias

		App struct {
			ID int64 `json:"id"`
		} `json:"app"`
		Output struct {
			Text string `json:"text"`
		} `json:"output"`
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	*c = GitHubMetadataCheck(aux.alias)
	if c.AppID == 0 {
		c.AppID = aux.App.ID
	}
	if c.OutputText == "" {
		c.OutputText = aux.Output.Text
	}
	return nil
}

// PRBuildLifecycle is the PRObject lifecycle fence image-build consumers read.
type PRBuildLifecycle struct {
	Status   string `json:"status"`
	HeadSHA  string `json:"head_sha"`
	MergeSHA string `json:"merge_sha"`
	Started  bool   `json:"started"`
}

// MetadataSource classifies how a run's service selection is known.
type MetadataSource int

const (
	MetadataPending    MetadataSource = iota // running producer that has not published yet
	MetadataStructured                       // validated structured metadata
)

// IsMainBuildEvent reports whether a producer event builds the default branch
// itself (as opposed to a PR's synthetic merge revision).
func IsMainBuildEvent(event string) bool {
	return event == buildEventPush || event == buildEventDispatch
}

func repoBase(repo string) string {
	return repo[strings.LastIndex(repo, "/")+1:]
}

// MetadataWorkflowPath returns the primary main-branch image producer workflow
// for a repository, or "" when the repository publishes no images.
func MetadataWorkflowPath(repo string) string {
	switch repoBase(repo) {
	case "aerial", "aerial-sidecars", "mirrormere":
		return ".github/workflows/docker-publish.yml"
	default:
		return ""
	}
}

// IsMetadataWorkflowPath reports whether path is an accepted metadata producer
// workflow for repo and event. Pull request events accept ci.yml for repos
// whose PR CI emits build-metadata, while main-branch events accept docker-publish.yml.
func IsMetadataWorkflowPath(repo, path, event string) bool {
	primary := MetadataWorkflowPath(repo)
	if primary == "" || path == "" {
		return false
	}
	if event == ghEventPullRequest {
		return path == ".github/workflows/ci.yml"
	}
	return path == primary
}

func validWorkflowPath(path string) bool {
	return strings.HasPrefix(path, ".github/workflows/") &&
		!strings.Contains(strings.TrimPrefix(path, ".github/workflows/"), "/") &&
		(strings.HasSuffix(path, ".yml") || strings.HasSuffix(path, ".yaml")) &&
		!strings.Contains(path, "..")
}

// ParseBuildMetadata validates structure only. It never authorizes promotion.
func ParseBuildMetadata(raw []byte) (prwire.BuildMetadata, error) {
	if len(raw) == 0 || len(raw) > 65536 {
		return prwire.BuildMetadata{}, oops.In(errDomain).Errorf("invalid metadata size")
	}
	if err := verifyUniqueLowerJSONKeys(json.NewDecoder(bytes.NewReader(raw))); err != nil {
		return prwire.BuildMetadata{}, err
	}
	var m prwire.BuildMetadata
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return prwire.BuildMetadata{}, err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return prwire.BuildMetadata{}, oops.In(errDomain).Errorf("trailing metadata")
	}
	if !validBuildMetadataIdentity(m) || m.Kind == prwire.BuildMetadataProgress {
		return prwire.BuildMetadata{}, oops.In(errDomain).Errorf("invalid metadata identity")
	}
	return m, validateMetadataResultsBlock(m)
}

func validBuildMetadataIdentity(m prwire.BuildMetadata) bool {
	return validBuildMetadataRun(m) && validBuildMetadataSource(m)
}

func validBuildMetadataRun(m prwire.BuildMetadata) bool {
	return m.Version == 1 &&
		(m.Kind == prwire.BuildMetadataManifest || m.Kind == prwire.BuildMetadataFinal || m.Kind == prwire.BuildMetadataResult || m.Kind == prwire.BuildMetadataProgress) &&
		MetadataRepo.MatchString(m.Repository) &&
		validWorkflowPath(m.WorkflowPath) &&
		m.RunID > 0 && m.RunNumber > 0 && m.RunAttempt > 0
}

func validBuildMetadataSource(m prwire.BuildMetadata) bool {
	return MetadataSHA.MatchString(m.SourceSHA) &&
		MetadataSHA.MatchString(m.ExecutionSHA) &&
		(m.Event == ghEventPullRequest || IsMainBuildEvent(m.Event)) &&
		(m.PRNumber == nil || *m.PRNumber > 0)
}

func buildSelectionIndex(selected []prwire.BuildSelection) (map[string]string, error) {
	idx := make(map[string]string, len(selected))
	for _, s := range selected {
		if !MetadataName.MatchString(s.Service) || !MetadataName.MatchString(s.ImageName) || idx[s.Service] != "" {
			return nil, oops.In(errDomain).Errorf("invalid selection")
		}
		idx[s.Service] = s.ImageName
	}
	return idx, nil
}

func validateMetadataResultsBlock(m prwire.BuildMetadata) error {
	if m.Selected == nil {
		return oops.In(errDomain).Errorf("missing selected services")
	}
	if !validBuildMetadataTransport(m) {
		return oops.In(errDomain).Errorf("invalid transport result")
	}
	if m.Kind == prwire.BuildMetadataManifest && len(m.Results) > 0 {
		return oops.In(errDomain).Errorf("manifest contains results")
	}
	selected, err := buildSelectionIndex(m.Selected)
	if err != nil {
		return err
	}
	seen := make(map[string]bool, len(m.Results))
	for _, r := range m.Results {
		if seen[r.Service] || selected[r.Service] != r.ImageName || r.ImageName == "" || r.SourceAttempt < 1 || r.SourceAttempt > m.RunAttempt || !validBuildResultState(r.State) || (r.Pushed && r.State != conclusionSuccess) {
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
	return s == buildResultRunning || s == conclusionSuccess || s == buildResultFailure || s == buildResultCancelled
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
		(!m.Pushed || m.State == conclusionSuccess)
}

func verifyJSONObjectKeys(dec *json.Decoder) error {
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
		if err := verifyUniqueLowerJSONKeys(dec); err != nil {
			return err
		}
	}
	return nil
}

func verifyUniqueLowerJSONKeys(dec *json.Decoder) error {
	token, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		if err = verifyJSONObjectKeys(dec); err != nil {
			return err
		}
	case '[':
		for dec.More() {
			if err = verifyUniqueLowerJSONKeys(dec); err != nil {
				return err
			}
		}
	default:
		return oops.In(errDomain).Errorf("unexpected JSON delimiter")
	}
	_, err = dec.Token()
	return err
}

// ValidateMetadataRunIdentity verifies the workflow run identity against repo and run ID.
func ValidateMetadataRunIdentity(r MetadataWorkflowRun, repo string, id int64) error {
	switch {
	case r.ID != id || r.RepoFullName != repo:
		return oops.In(errDomain).Errorf("workflow run identity mismatch")
	case !IsMetadataWorkflowPath(repo, r.Path, r.Event):
		return oops.In(errDomain).Errorf("unexpected producer workflow %q", r.Path)
	case r.RunAttempt < 1 || r.RunNumber < 1 || !MetadataSHA.MatchString(r.HeadSHA):
		return oops.In(errDomain).Errorf("invalid workflow run identity")
	case r.Event == ghEventPullRequest:
		return nil
	case IsMainBuildEvent(r.Event) && r.HeadBranch == DefaultMainBranch:
		return nil
	default:
		return oops.In(errDomain).Errorf("unexpected producer event %q on %q", r.Event, r.HeadBranch)
	}
}

// MetadataExternalID returns the canonical check-run external ID for a metadata record.
func MetadataExternalID(m prwire.BuildMetadata) string {
	suffix := m.Kind
	if m.Kind == prwire.BuildMetadataResult {
		suffix = m.Service
	}
	return fmt.Sprintf("build-metadata:v1:%s:%d:%d:%s", m.Repository, m.RunID, m.RunAttempt, suffix)
}

// ParseMetadataExternalRun extracts the repository and run an external ID claims.
func ParseMetadataExternalRun(externalID string) (string, int64, bool) {
	parts := strings.Split(externalID, ":")
	if len(parts) != MetadataExternalParts || parts[0] != buildMetadataCheckName || parts[1] != "v1" || !MetadataRepo.MatchString(parts[2]) {
		return "", 0, false
	}
	runID, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil || runID <= 0 {
		return "", 0, false
	}
	if attempt, attemptErr := strconv.Atoi(parts[4]); attemptErr != nil || attempt <= 0 || parts[5] == "" {
		return "", 0, false
	}
	return parts[2], runID, true
}

// MetadataRecords holds one run's provenance-validated, replica-deduplicated records.
type MetadataRecords struct {
	Identity  *prwire.BuildMetadata
	Snapshots map[int]prwire.BuildMetadata // manifest or final per attempt (final wins)
	Results   map[string]prwire.BuildMetadata
}

// NewestResult returns the newest per-service result at or before attempt.
func (rs *MetadataRecords) NewestResult(service string, attempt int) (prwire.BuildMetadata, bool) {
	var newest prwire.BuildMetadata
	found := false
	for _, r := range rs.Results {
		if r.Service == service && r.RunAttempt <= attempt && (!found || r.RunAttempt > newest.RunAttempt) {
			newest, found = r, true
		}
	}
	return newest, found
}

// Add inserts one provenance-validated record into rs.
func (rs *MetadataRecords) Add(m prwire.BuildMetadata) error {
	if rs.Identity == nil {
		identity := m
		rs.Identity = &identity
	} else if !SameMetadataIdentity(*rs.Identity, m) {
		return oops.In(errDomain).Errorf("conflicting immutable build metadata")
	}
	switch m.Kind {
	case prwire.BuildMetadataResult:
		rs.Results[MetadataExternalID(m)] = m
	case prwire.BuildMetadataFinal:
		rs.Snapshots[m.RunAttempt] = m
	default:
		if prior, ok := rs.Snapshots[m.RunAttempt]; !ok || prior.Kind != prwire.BuildMetadataFinal {
			rs.Snapshots[m.RunAttempt] = m
		}
	}
	return nil
}

// SameMetadataIdentity reports whether two metadata records share the same immutable run identity.
func SameMetadataIdentity(a, b prwire.BuildMetadata) bool {
	return a.Event == b.Event && a.SourceSHA == b.SourceSHA && a.ExecutionSHA == b.ExecutionSHA &&
		reflect.DeepEqual(a.PRNumber, b.PRNumber) && reflect.DeepEqual(a.Selected, b.Selected)
}

// CollectMetadataRecords validates every replica's provenance before exact-raw deduplication.
func CollectMetadataRecords(checks []GitHubMetadataCheck, repo string, r MetadataWorkflowRun) (MetadataRecords, error) {
	rs := MetadataRecords{Snapshots: map[int]prwire.BuildMetadata{}, Results: map[string]prwire.BuildMetadata{}}
	raws := map[string]string{}
	for _, c := range checks {
		if !isBuildMetadataCheckName(c.Name) || c.AppID != BuildMetadataActionsAppID {
			continue
		}
		claimedRepo, runID, ok := ParseMetadataExternalRun(c.ExternalID)
		if !ok || claimedRepo != repo {
			return rs, oops.In(errDomain).Errorf("unattributable build metadata check %d", c.ID)
		}
		if runID != r.ID {
			continue
		}
		m, err := ParseBuildMetadata([]byte(c.OutputText))
		if err != nil {
			return rs, oops.In(errDomain).Wrapf(err, "malformed build metadata check %d", c.ID)
		}
		if err = ValidateMetadataProvenance(c, m, repo, r); err != nil {
			return rs, oops.In(errDomain).Wrapf(err, "build metadata check %d", c.ID)
		}
		if raw, seen := raws[c.ExternalID]; seen {
			if raw != c.OutputText {
				return rs, oops.In(errDomain).Errorf("conflicting build metadata replicas for %s", c.ExternalID)
			}
			continue
		}
		raws[c.ExternalID] = c.OutputText
		if err = rs.Add(m); err != nil {
			return rs, err
		}
	}
	return rs, nil
}

// ValidateMetadataProvenance verifies transport, revisions, service-to-image mapping, and image refs.
func ValidateMetadataProvenance(c GitHubMetadataCheck, m prwire.BuildMetadata, repo string, r MetadataWorkflowRun) error {
	if err := ValidateMetadataTransport(c, m, r); err != nil {
		return err
	}
	if err := ValidateMetadataRevisions(m, repo, r); err != nil {
		return err
	}
	for _, sel := range m.Selected {
		_, image, workload := prwire.ResolveImageTag(repo, sel.Service)
		if workload != sel.Service || image != sel.ImageName {
			return oops.In(errDomain).Errorf("service %q does not map to image %q", sel.Service, sel.ImageName)
		}
	}
	return ValidateMetadataImages(m)
}

// ValidateMetadataTransport binds the check itself: fixed name, exact external
// ID, a completed-neutral record on the run's source commit.
func ValidateMetadataTransport(c GitHubMetadataCheck, m prwire.BuildMetadata, r MetadataWorkflowRun) error {
	name := buildMetadataCheckName
	if m.Kind == prwire.BuildMetadataResult {
		name = buildMetadataResultCheckName
	}
	switch {
	case c.ID <= 0 || c.Name != name || c.ExternalID != MetadataExternalID(m):
		return oops.In(errDomain).Errorf("transport identity mismatch")
	case c.Status != statusCompleted || c.Conclusion != "neutral":
		return oops.In(errDomain).Errorf("transport check is not a completed neutral record")
	case c.HeadSHA != r.HeadSHA:
		return oops.In(errDomain).Errorf("source revision mismatch")
	}
	return nil
}

// ValidateMetadataRevisions binds the JSON identity to the authoritative run.
func ValidateMetadataRevisions(m prwire.BuildMetadata, repo string, r MetadataWorkflowRun) error {
	switch {
	case m.SourceSHA != r.HeadSHA:
		return oops.In(errDomain).Errorf("source revision mismatch")
	case m.Repository != repo || m.RunID != r.ID || m.RunNumber != r.RunNumber || m.RunAttempt > r.RunAttempt || m.WorkflowPath != r.Path || m.Event != r.Event:
		return oops.In(errDomain).Errorf("workflow run identity mismatch")
	case r.Event == ghEventPullRequest && (m.PRNumber == nil || m.ExecutionSHA == m.SourceSHA):
		return oops.In(errDomain).Errorf("invalid pull request identity")
	case r.Event != ghEventPullRequest && (m.PRNumber != nil || m.ExecutionSHA != m.SourceSHA):
		return oops.In(errDomain).Errorf("invalid branch build identity")
	}
	return nil
}

func validateSingleBuildResultImages(owner string, result prwire.BuildResult) error {
	if result.Pushed && len(result.ImageRefs) == 0 {
		return oops.In(errDomain).Errorf("pushed result %q has no image reference", result.Service)
	}
	prefix := "ghcr.io/" + owner + "/" + result.ImageName + ":"
	for _, ref := range result.ImageRefs {
		tag, ok := strings.CutPrefix(ref, prefix)
		if !ok || !MetadataSHA.MatchString(strings.TrimPrefix(tag, "tree-")) {
			return oops.In(errDomain).Errorf("invalid image reference %q", ref)
		}
	}
	if result.Digest != "" && !MetadataDigest.MatchString(result.Digest) {
		return oops.In(errDomain).Errorf("invalid image digest for %q", result.Service)
	}
	return nil
}

// ValidateMetadataImages checks result subsets, owner-scoped image references and digests.
func ValidateMetadataImages(m prwire.BuildMetadata) error {
	results := m.Results
	if m.Kind == prwire.BuildMetadataResult {
		if !slicesContainsSelection(m.Selected, m.Service, m.ImageName) || m.SourceAttempt != m.RunAttempt {
			return oops.In(errDomain).Errorf("result outside selection or attempt")
		}
		results = []prwire.BuildResult{{Service: m.Service, ImageName: m.ImageName, State: m.State, Pushed: m.Pushed, ImageRefs: m.ImageRefs, Digest: m.Digest}}
	}
	owner := MetadataOwner(m.Repository)
	for _, result := range results {
		if err := validateSingleBuildResultImages(owner, result); err != nil {
			return err
		}
	}
	return nil
}

// MetadataOwner extracts the lowercased owner from an owner/repo slug.
func MetadataOwner(repo string) string {
	owner, _, _ := strings.Cut(repo, "/")
	return strings.ToLower(owner)
}

func slicesContainsSelection(selected []prwire.BuildSelection, service, image string) bool {
	for _, sel := range selected {
		if sel.Service == service && sel.ImageName == image {
			return true
		}
	}
	return false
}

func verifyFinalSnapshot(rs MetadataRecords, final prwire.BuildMetadata, attempt int) error {
	if len(rs.Results) == 0 {
		for _, result := range final.Results {
			if result.SourceAttempt <= 0 || result.SourceAttempt > attempt {
				return oops.In(errDomain).Errorf("final result for %q has invalid source_attempt %d", result.Service, result.SourceAttempt)
			}
		}
		return nil
	}
	for _, result := range final.Results {
		newest, found := rs.NewestResult(result.Service, attempt)
		if !found || newest.RunAttempt != result.SourceAttempt || newest.State != result.State || newest.Pushed != result.Pushed ||
			!reflect.DeepEqual(newest.ImageRefs, result.ImageRefs) || newest.Digest != result.Digest {
			return oops.In(errDomain).Errorf("final result for %q disagrees with its transport record", result.Service)
		}
	}
	return nil
}

// CurrentMetadataSnapshot projects records onto the run's current attempt.
func CurrentMetadataSnapshot(rs MetadataRecords, attempt int) (prwire.BuildMetadata, bool, error) {
	if rs.Identity == nil {
		return prwire.BuildMetadata{}, false, nil
	}
	if final, ok := rs.Snapshots[attempt]; ok && final.Kind == prwire.BuildMetadataFinal {
		if err := verifyFinalSnapshot(rs, final, attempt); err != nil {
			return final, false, err
		}
		return final, true, nil
	}
	snapshot := *rs.Identity
	snapshot.Kind = prwire.BuildMetadataManifest
	snapshot.RunAttempt = attempt
	snapshot.Results = nil
	snapshot.Service, snapshot.ImageName, snapshot.State, snapshot.Pushed = "", "", "", false
	snapshot.SourceAttempt, snapshot.ImageRefs, snapshot.Digest = 0, nil, ""
	for _, sel := range snapshot.Selected {
		key := MetadataExternalID(prwire.BuildMetadata{Kind: prwire.BuildMetadataResult, Repository: snapshot.Repository, RunID: snapshot.RunID, RunAttempt: attempt, Service: sel.Service})
		if r, ok := rs.Results[key]; ok {
			snapshot.Kind = prwire.BuildMetadataProgress
			snapshot.Results = append(snapshot.Results, prwire.BuildResult{Service: r.Service, ImageName: r.ImageName, State: r.State, Pushed: r.Pushed, SourceAttempt: attempt, ImageRefs: r.ImageRefs, Digest: r.Digest})
		}
	}
	return snapshot, true, nil
}

// MetadataPublishable reports whether a snapshot authorizes promotion: the
// current attempt's final aggregate, every selected image pushed, and the whole
// workflow successful.
func MetadataPublishable(m prwire.BuildMetadata, r MetadataWorkflowRun) bool {
	if m.Kind != prwire.BuildMetadataFinal || m.RunAttempt != r.RunAttempt || r.Status != statusCompleted || r.Conclusion != conclusionSuccess || len(m.Results) != len(m.Selected) {
		return false
	}
	for _, result := range m.Results {
		if result.State != conclusionSuccess || !result.Pushed {
			return false
		}
	}
	return true
}

// PRBuildRevision decides which producer revision a PR's cards follow: the
// current head while open, or the merge commit once merged.
func PRBuildRevision(lifecycle PRBuildLifecycle, sha string) (pullRequest, ok bool) {
	switch lifecycle.Status {
	case "open", "ci_failed", "conflict":
		return true, lifecycle.HeadSHA != "" && lifecycle.HeadSHA == sha
	case "merged", "synced":
		return false, lifecycle.MergeSHA != "" && lifecycle.MergeSHA == sha
	default:
		return false, false
	}
}

// ValidateMetadataExecution binds the execution revision: a branch build runs
// its source commit; a PR build runs GitHub's merge of the source head.
func ValidateMetadataExecution(ctx context.Context, gh GitHubEffector, repo string, r MetadataWorkflowRun, executionSHA string) error {
	if r.Event != ghEventPullRequest {
		if executionSHA != r.HeadSHA {
			return oops.In(errDomain).Errorf("branch execution revision mismatch")
		}
		return nil
	}
	if executionSHA == r.HeadSHA || !MetadataSHA.MatchString(executionSHA) {
		return oops.In(errDomain).Errorf("PR execution is not a merge revision")
	}
	if gh == nil {
		return oops.In(errDomain).Errorf("github client not initialized")
	}
	sha, parents, gerr := gh.GetCommitParents(ctx, repo, executionSHA)
	if gerr != nil {
		return gerr
	}
	if sha != executionSHA || len(parents) != 2 || parents[1] != r.HeadSHA {
		return oops.In(errDomain).Errorf("execution revision is not bound to the PR head")
	}
	return nil
}

// ResolveRunBuildMetadata returns the run's current-attempt snapshot. Only a
// completed successful run without structured records lacks required metadata.
func ResolveRunBuildMetadata(ctx context.Context, gh GitHubEffector, repo string, r MetadataWorkflowRun) (prwire.BuildMetadata, MetadataSource, *GitHubError, error) {
	if gh == nil {
		return prwire.BuildMetadata{}, MetadataPending, nil, oops.In(errDomain).Errorf("github client not initialized")
	}
	checks, gerr := gh.ListCommitCheckRuns(ctx, repo, r.HeadSHA)
	if gerr != nil {
		return prwire.BuildMetadata{}, MetadataPending, gerr, nil
	}
	records, err := CollectMetadataRecords(checks, repo, r)
	if err != nil {
		return prwire.BuildMetadata{}, MetadataPending, nil, err
	}
	m, found, err := CurrentMetadataSnapshot(records, r.RunAttempt)
	if err != nil {
		return m, MetadataPending, nil, err
	}
	if found {
		if execErr := ValidateMetadataExecution(ctx, gh, repo, r, m.ExecutionSHA); execErr != nil {
			if execGerr, ok := errors.AsType[*GitHubError](execErr); ok {
				return m, MetadataPending, execGerr, nil
			}
			return m, MetadataPending, nil, execErr
		}
		return m, MetadataStructured, nil, nil
	}
	if r.Status != statusCompleted || r.Conclusion != conclusionSuccess {
		return m, MetadataPending, nil, nil
	}
	return m, MetadataPending, nil, ErrBuildMetadataMissing
}

// ResolveWorkflowRunImages returns the images a successful main-branch producer
// run published, bound to the exact webhook attempt, along with the validated
// build-metadata snapshot.
func ResolveWorkflowRunImages(ctx context.Context, gh GitHubEffector, repo string, ev WorkflowRunEvent) ([]string, prwire.BuildMetadata, *GitHubError, error) {
	repo = strings.TrimSpace(repo)
	if MetadataWorkflowPath(repo) == "" {
		return nil, prwire.BuildMetadata{}, nil, nil
	}
	wfPath := strings.TrimSpace(ev.WorkflowPath)
	wfEvent := strings.TrimSpace(ev.Event)
	if wfEvent == ghEventPullRequest || (wfPath != "" && !IsMetadataWorkflowPath(repo, wfPath, wfEvent)) {
		return nil, prwire.BuildMetadata{}, nil, ErrNotImageWorkflow
	}
	if gh == nil {
		return nil, prwire.BuildMetadata{}, nil, oops.In(errDomain).Errorf("github client not initialized")
	}
	r, gerr := gh.FetchWorkflowRun(ctx, repo, ev.ID)
	if gerr != nil {
		return nil, prwire.BuildMetadata{}, gerr, nil
	}
	if !IsMetadataWorkflowPath(repo, r.Path, r.Event) {
		return nil, prwire.BuildMetadata{}, nil, ErrNotImageWorkflow
	}
	if err := ValidateMetadataRunIdentity(r, repo, ev.ID); err != nil {
		return nil, prwire.BuildMetadata{}, nil, err
	}
	switch {
	case r.Event == ghEventPullRequest:
		return nil, prwire.BuildMetadata{}, nil, ErrNotImageWorkflow
	case ev.Attempt < 1:
		return nil, prwire.BuildMetadata{}, nil, oops.In(errDomain).Errorf("workflow run webhook lacks its attempt")
	case r.RunAttempt > ev.Attempt:
		return nil, prwire.BuildMetadata{}, nil, ErrStaleWorkflowEvent
	case r.RunAttempt < ev.Attempt:
		return nil, prwire.BuildMetadata{}, nil, oops.In(errDomain).Wrapf(ErrWorkflowRunPending, "workflow run API lags behind webhook (attempt %d/%d)", r.RunAttempt, ev.Attempt)
	case r.HeadSHA != ev.HeadSHA:
		return nil, prwire.BuildMetadata{}, nil, oops.In(errDomain).Errorf("workflow run API disagrees with webhook (attempt %d/%d)", r.RunAttempt, ev.Attempt)
	case r.Status != statusCompleted:
		return nil, prwire.BuildMetadata{}, nil, oops.In(errDomain).Wrapf(ErrWorkflowRunPending, "workflow run has not succeeded (%s/%s)", r.Status, r.Conclusion)
	case r.Conclusion != conclusionSuccess:
		return nil, prwire.BuildMetadata{}, nil, oops.In(errDomain).Errorf("workflow run has not succeeded (%s/%s)", r.Status, r.Conclusion)
	}
	m, _, gerr, err := ResolveRunBuildMetadata(ctx, gh, repo, r)
	if gerr != nil || err != nil {
		return nil, prwire.BuildMetadata{}, gerr, err
	}
	if !MetadataPublishable(m, r) {
		return nil, prwire.BuildMetadata{}, nil, oops.In(errDomain).Errorf("build metadata for run %d attempt %d is not publishable", r.ID, r.RunAttempt)
	}
	owner := MetadataOwner(repo)
	images := make([]string, 0, len(m.Selected))
	for _, sel := range m.Selected {
		images = append(images, fmt.Sprintf("ghcr.io/%s/%s:latest", owner, sel.ImageName))
	}
	return images, m, nil, nil
}
