package model

import (
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/samber/oops"
)

const errDomain = "eval-launcher.model"

const (
	// MinTimeoutSeconds is the minimum allowed eval trial timeout.
	MinTimeoutSeconds = 60
	// MaxTimeoutSeconds is the maximum allowed eval trial timeout.
	MaxTimeoutSeconds = 7200
	// MaxLogTailLines is the maximum number of log lines returned by GET /runs/{id}.
	MaxLogTailLines = 500

	specPrefix = "evals/specs/"
)

var (
	runIDPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,40}$`)
	modelPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)
	specPattern    = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)
	skillPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	evalRefPattern = regexp.MustCompile(`^eval/[a-z0-9][a-z0-9._/-]{0,63}$`)
	shaRefPattern  = regexp.MustCompile(`^[0-9a-f]{40}$`)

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

	validGraders = map[string]struct{}{
		"":                 {},
		"pulse-chaos":      {},
		"forge-chaos":      {},
		"relay-chaos":      {},
		"crucible-chaos":   {},
		"dockyard-chaos":   {},
		"ledgerline-chaos": {},
		"anvil-grader":     {},
		"beacon-chaos":     {},
		"sieve-chaos":      {},
	}
)

// RunRequest defines the strictly validated parameters accepted by POST /runs.
type RunRequest struct {
	RunID          string `json:"run_id"`
	Engine         string `json:"engine"`
	Mode           string `json:"mode"`
	Model          string `json:"model,omitempty"`
	Spec           string `json:"spec"`
	SeedDir        string `json:"seed_dir,omitempty"`
	PromptFile     string `json:"prompt_file,omitempty"`
	Skill          string `json:"skill,omitempty"`
	GitRef         string `json:"git_ref,omitempty"`
	Grader         string `json:"grader,omitempty"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}

// RunStatus represents the current lifecycle state of an eval Job.
type RunStatus struct {
	RunID        string     `json:"run_id"`
	JobName      string     `json:"job_name"`
	Phase        string     `json:"phase"`
	Message      string     `json:"message,omitempty"`
	PodName      string     `json:"pod_name,omitempty"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	CompletedAt  *time.Time `json:"completed_at,omitempty"`
	ArtifactsDir string     `json:"artifacts_dir"`
	LogTail      string     `json:"log_tail,omitempty"`
}

// ValidateRunID checks that id is a DNS-label safe eval run identifier.
func ValidateRunID(id string) error {
	if !runIDPattern.MatchString(id) || strings.HasSuffix(id, "-") {
		return oops.In(errDomain).With("run_id", id).Errorf("invalid run_id %q: must match ^[a-z0-9][a-z0-9-]{0,40}$ and not end with '-'", id)
	}
	return nil
}

// ValidateGitRef checks that ref is empty (defaults to main), an eval/* branch, or a 40-char lowercase hex SHA.
func ValidateGitRef(ref string) error {
	if ref == "" || shaRefPattern.MatchString(ref) {
		return nil
	}
	if evalRefPattern.MatchString(ref) &&
		!strings.Contains(ref, "..") &&
		!strings.Contains(ref, "//") &&
		!strings.HasSuffix(ref, "/") &&
		!strings.HasSuffix(ref, ".") {
		return nil
	}
	return oops.In(errDomain).Errorf("invalid git_ref %q: must be empty, an eval/* branch, or a 40-char lowercase hex SHA", ref)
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
	if err := validateSpec(r.Spec); err != nil {
		return err
	}
	if r.SeedDir != "" {
		if err := validateSpecRelativePath("seed_dir", r.SeedDir); err != nil {
			return err
		}
	}
	if r.PromptFile != "" {
		if err := validateSpecRelativePath("prompt_file", r.PromptFile); err != nil {
			return err
		}
	}
	if r.Skill != "" {
		if !skillPattern.MatchString(r.Skill) || strings.Contains(r.Skill, "..") {
			return oops.In(errDomain).Errorf("invalid skill %q: must be a plain directory name", r.Skill)
		}
	}
	if err := ValidateGitRef(r.GitRef); err != nil {
		return err
	}
	if _, ok := validGraders[r.Grader]; !ok {
		return oops.In(errDomain).Errorf("invalid grader %q: must be empty, pulse-chaos, forge-chaos, relay-chaos, crucible-chaos, dockyard-chaos, ledgerline-chaos, anvil-grader, beacon-chaos, or sieve-chaos", r.Grader)
	}
	if r.TimeoutSeconds < MinTimeoutSeconds || r.TimeoutSeconds > MaxTimeoutSeconds {
		return oops.In(errDomain).Errorf("invalid timeout_seconds %d: must be between %d and %d", r.TimeoutSeconds, MinTimeoutSeconds, MaxTimeoutSeconds)
	}
	return nil
}

func validateSpec(spec string) error {
	if spec == "" {
		return oops.In(errDomain).New("spec is required")
	}
	return validateSpecRelativePath("spec", spec)
}

func validateSpecRelativePath(field, value string) error {
	if strings.HasPrefix(value, "/") || strings.Contains(value, "\\") {
		return oops.In(errDomain).Errorf("invalid %s %q: must be a relative path under %s", field, value, specPrefix)
	}
	if !specPattern.MatchString(value) {
		return oops.In(errDomain).Errorf("invalid %s %q: contains disallowed characters", field, value)
	}
	if strings.Contains(value, "..") {
		return oops.In(errDomain).Errorf("invalid %s %q: path traversal is not allowed", field, value)
	}
	cleaned := path.Clean(value)
	if cleaned != value || !strings.HasPrefix(cleaned, specPrefix) || len(cleaned) <= len(specPrefix) {
		return oops.In(errDomain).Errorf("invalid %s %q: must be a clean relative path under %s", field, value, specPrefix)
	}
	return nil
}
