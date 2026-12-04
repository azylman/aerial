package model

import (
	"regexp"
	"strings"
	"time"

	"github.com/samber/oops"
)

const errDomain = "rrsi-evaluator.model"

const (
	// MinTimeoutSeconds is the minimum allowed RRSI trial timeout.
	MinTimeoutSeconds = 60
	// MaxTimeoutSeconds is the maximum allowed RRSI trial timeout.
	MaxTimeoutSeconds = 7200
	// MaxLogTailLines is the maximum number of log lines returned by GET /runs/{id}.
	MaxLogTailLines = 500
	// MaxRunnerImageLen is the maximum allowed OCI image reference length.
	MaxRunnerImageLen = 512
)

var (
	runIDPattern       = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,40}$`)
	modelPattern       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
	domainPattern      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}/[a-z0-9][a-z0-9-]{0,63}$`)
	evalRefPattern     = regexp.MustCompile(`^(?:eval|rrsi)/[a-z0-9][a-z0-9._/-]{0,63}$`)
	shaRefPattern      = regexp.MustCompile(`^[0-9a-f]{40}$`)
	runnerImagePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(?::[0-9]{1,5})?(?:/[a-z0-9][a-z0-9._-]*)*(?::[A-Za-z0-9_][A-Za-z0-9._-]{0,127})?(?:@sha256:[0-9a-f]{64})?$`)

	validEngines = map[string]struct{}{
		"agy":    {},
		"claude": {},
		"codex":  {},
		"muse":   {},
	}

	validModes = map[string]struct{}{
		"control":   {},
		"treatment": {},
	}
)

// RunRequest defines the strictly validated parameters accepted by POST /runs.
type RunRequest struct {
	RunID          string `json:"run_id"`
	Engine         string `json:"engine"`
	Mode           string `json:"mode"`
	Model          string `json:"model,omitempty"`
	Domain         string `json:"domain"`
	DomainsRef     string `json:"domains_ref,omitempty"`
	DomainImage    string `json:"domain_image,omitempty"`
	RunnerImage    string `json:"runner_image,omitempty"`
	GitRef         string `json:"git_ref,omitempty"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}

// RunTimestamps holds optional start and completion timestamps for an RRSI trial Job.
type RunTimestamps struct {
	StartedAt   *time.Time `json:"started_at,omitempty"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
}

// RunStatus represents the current lifecycle state of an RRSI trial Job.
type RunStatus struct {
	RunTimestamps

	RunID        string `json:"run_id"`
	JobName      string `json:"job_name"`
	Phase        string `json:"phase"`
	Message      string `json:"message,omitempty"`
	PodName      string `json:"pod_name,omitempty"`
	ArtifactsDir string `json:"artifacts_dir"`
	LogTail      string `json:"log_tail,omitempty"`
}

// ValidateRunID checks that id is a DNS-label safe RRSI run identifier.
func ValidateRunID(id string) error {
	if !runIDPattern.MatchString(id) || strings.HasSuffix(id, "-") {
		return oops.In(errDomain).With("run_id", id).Errorf("invalid run_id %q: must match ^[a-z0-9][a-z0-9-]{0,40}$ and not end with '-'", id)
	}
	return nil
}

// ValidateDomain checks that domain matches <skill>/<domain> with no path traversal.
func ValidateDomain(domain string) error {
	if domain == "" {
		return oops.In(errDomain).New("domain is required")
	}
	if strings.Contains(domain, "..") || !domainPattern.MatchString(domain) {
		return oops.In(errDomain).With("domain", domain).Errorf("invalid domain %q: must match ^[a-z0-9][a-z0-9-]{0,63}/[a-z0-9][a-z0-9-]{0,63}$", domain)
	}
	return nil
}

// ValidateGitRef checks that ref is empty (defaults to main), main, an eval/* or rrsi/* branch, or a 40-char lowercase hex SHA.
func ValidateGitRef(ref string) error {
	if ref == "" || ref == "main" || shaRefPattern.MatchString(ref) {
		return nil
	}
	if evalRefPattern.MatchString(ref) &&
		!strings.Contains(ref, "..") &&
		!strings.Contains(ref, "//") &&
		!strings.HasSuffix(ref, "/") &&
		!strings.HasSuffix(ref, ".") {
		return nil
	}
	return oops.In(errDomain).Errorf("invalid git_ref %q: must be empty, main, an eval/* or rrsi/* branch, or a 40-char lowercase hex SHA", ref)
}

// ValidateRunnerImage checks that image is empty or a clean OCI image reference with no whitespace, shell metacharacters, or path traversal.
func ValidateRunnerImage(image string) error {
	return validateImageRef("runner_image", image)
}

// ValidateDomainImage checks that image is empty or a clean OCI image reference with no whitespace, shell metacharacters, or path traversal.
func ValidateDomainImage(image string) error {
	return validateImageRef("domain_image", image)
}

func validateImageRef(field, image string) error {
	if image == "" {
		return nil
	}
	if len(image) > MaxRunnerImageLen || strings.Contains(image, "..") || strings.Contains(image, "//") || !runnerImagePattern.MatchString(image) {
		return oops.In(errDomain).With(field, image).Errorf("invalid %s %q: must be a valid OCI image reference", field, image)
	}
	return nil
}

// Validate enforces strict enum, regex, and path-containment constraints on RunRequest.
func (r RunRequest) Validate() error {
	if err := ValidateRunID(r.RunID); err != nil {
		return err
	}
	if _, ok := validEngines[r.Engine]; !ok {
		return oops.In(errDomain).Errorf("invalid engine %q: must be one of agy, claude, codex, muse", r.Engine)
	}
	if _, ok := validModes[r.Mode]; !ok {
		return oops.In(errDomain).Errorf("invalid mode %q: must be control or treatment", r.Mode)
	}
	if r.Model != "" {
		if !modelPattern.MatchString(r.Model) || strings.Contains(r.Model, "..") {
			return oops.In(errDomain).Errorf("invalid model %q", r.Model)
		}
	}
	if err := ValidateDomain(r.Domain); err != nil {
		return err
	}
	if err := ValidateGitRef(r.DomainsRef); err != nil {
		return oops.In(errDomain).Wrapf(err, "invalid domains_ref")
	}
	if err := ValidateDomainImage(r.DomainImage); err != nil {
		return err
	}
	if err := ValidateRunnerImage(r.RunnerImage); err != nil {
		return err
	}
	if err := ValidateGitRef(r.GitRef); err != nil {
		return err
	}
	if r.TimeoutSeconds < MinTimeoutSeconds || r.TimeoutSeconds > MaxTimeoutSeconds {
		return oops.In(errDomain).Errorf("invalid timeout_seconds %d: must be between %d and %d", r.TimeoutSeconds, MinTimeoutSeconds, MaxTimeoutSeconds)
	}
	return nil
}
