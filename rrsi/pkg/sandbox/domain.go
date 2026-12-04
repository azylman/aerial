package sandbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/samber/oops"
)

const (
	errDomain            = "rrsi.sandbox"
	domainManifestFile   = "rrsi.json"
	currentSchemaVersion = 1
)

var verifierNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// DomainManifest defines the schema for domains/<skill>/<domain>/rrsi.json.
type DomainManifest struct {
	SchemaVersion  int      `json:"schema_version"`
	Skill          string   `json:"skill"`
	Spec           string   `json:"spec"`
	PromptFile     string   `json:"prompt_file,omitempty"`
	SeedDir        string   `json:"seed_dir,omitempty"`
	Verifier       string   `json:"verifier,omitempty"`
	CriticDenylist []string `json:"critic_denylist,omitempty"`
	Split          string   `json:"split,omitempty"`
	Retired        bool     `json:"retired,omitempty"`
}

// ResolvedDomain holds a validated DomainManifest and its symlink-safe resolved paths.
type ResolvedDomain struct {
	Manifest       DomainManifest
	DomainsRoot    string
	DomainDir      string
	SpecPath       string
	PromptFilePath string
	SeedDir        string
}

// LoadDomainManifest loads and validates rrsi.json from domainDir, enforcing
// symlink-safe containment within domainsRoot for the manifest and all referenced paths.
func LoadDomainManifest(domainDir, domainsRoot string, allowRetired bool) (ResolvedDomain, error) {
	if strings.TrimSpace(domainDir) == "" {
		return ResolvedDomain{}, oops.In(errDomain).New("domain directory is required")
	}
	if strings.TrimSpace(domainsRoot) == "" {
		return ResolvedDomain{}, oops.In(errDomain).New("domains root is required")
	}

	resolvedRoot, err := filepath.EvalSymlinks(domainsRoot)
	if err != nil {
		return ResolvedDomain{}, oops.In(errDomain).Wrapf(err, "resolve domains root %s", domainsRoot)
	}
	resolvedDomainDir, err := ensureContainedPath(resolvedRoot, domainDir)
	if err != nil {
		return ResolvedDomain{}, oops.In(errDomain).Wrapf(err, "resolve domain dir %s", domainDir)
	}

	manifestPath := filepath.Join(resolvedDomainDir, domainManifestFile)
	resolvedManifest, err := ensureContainedPath(resolvedRoot, manifestPath)
	if err != nil {
		return ResolvedDomain{}, oops.In(errDomain).Wrapf(err, "resolve manifest %s", manifestPath)
	}

	raw, err := os.ReadFile(resolvedManifest)
	if err != nil {
		return ResolvedDomain{}, oops.In(errDomain).Wrapf(err, "read manifest %s", resolvedManifest)
	}

	var manifest DomainManifest
	if uErr := json.Unmarshal(raw, &manifest); uErr != nil {
		return ResolvedDomain{}, oops.In(errDomain).Wrapf(uErr, "parse manifest %s", resolvedManifest)
	}

	if vErr := validateDomainManifest(manifest, allowRetired); vErr != nil {
		return ResolvedDomain{}, vErr
	}

	specPath, err := resolveContainedFile(resolvedRoot, resolvedDomainDir, manifest.Spec, "spec")
	if err != nil {
		return ResolvedDomain{}, err
	}

	var promptPath string
	if strings.TrimSpace(manifest.PromptFile) != "" {
		promptPath, err = resolveContainedFile(resolvedRoot, resolvedDomainDir, manifest.PromptFile, "prompt_file")
		if err != nil {
			return ResolvedDomain{}, err
		}
	}

	var seedDir string
	if strings.TrimSpace(manifest.SeedDir) != "" {
		seedDir, err = resolveContainedDir(resolvedRoot, resolvedDomainDir, manifest.SeedDir, "seed_dir")
		if err != nil {
			return ResolvedDomain{}, err
		}
	}

	return ResolvedDomain{
		Manifest:       manifest,
		DomainsRoot:    resolvedRoot,
		DomainDir:      resolvedDomainDir,
		SpecPath:       specPath,
		PromptFilePath: promptPath,
		SeedDir:        seedDir,
	}, nil
}

func validateDomainManifest(m DomainManifest, allowRetired bool) error {
	if m.SchemaVersion != currentSchemaVersion {
		return oops.In(errDomain).Errorf("unsupported schema_version %d (want %d)", m.SchemaVersion, currentSchemaVersion)
	}
	skill := strings.TrimSpace(m.Skill)
	if skill == "" {
		return oops.In(errDomain).New("manifest skill is required")
	}
	if strings.ContainsAny(skill, `/\`) || strings.Contains(skill, "..") || skill == "." {
		return oops.In(errDomain).Errorf("invalid manifest skill %q", m.Skill)
	}
	if strings.TrimSpace(m.Spec) == "" {
		return oops.In(errDomain).New("manifest spec is required")
	}
	if v := strings.TrimSpace(m.Verifier); v != "" && !verifierNamePattern.MatchString(v) {
		return oops.In(errDomain).Errorf("invalid manifest verifier %q", m.Verifier)
	}
	if m.Retired && !allowRetired {
		return oops.In(errDomain).New("domain is retired (pass --allow-retired to run)")
	}
	return nil
}

func resolveContainedFile(resolvedRoot, resolvedDomainDir, rel, field string) (string, error) {
	if filepath.IsAbs(rel) {
		return "", oops.In(errDomain).Errorf("manifest %s %q must be relative", field, rel)
	}
	candidate := filepath.Join(resolvedDomainDir, filepath.FromSlash(rel))
	resolved, err := ensureContainedPath(resolvedRoot, candidate)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "resolve %s %q", field, rel)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "stat %s %q", field, rel)
	}
	if info.IsDir() {
		return "", oops.In(errDomain).Errorf("manifest %s %q is a directory", field, rel)
	}
	return resolved, nil
}

func resolveContainedDir(resolvedRoot, resolvedDomainDir, rel, field string) (string, error) {
	if filepath.IsAbs(rel) {
		return "", oops.In(errDomain).Errorf("manifest %s %q must be relative", field, rel)
	}
	candidate := filepath.Join(resolvedDomainDir, filepath.FromSlash(rel))
	resolved, err := ensureContainedPath(resolvedRoot, candidate)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "resolve %s %q", field, rel)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", oops.In(errDomain).Wrapf(err, "stat %s %q", field, rel)
	}
	if !info.IsDir() {
		return "", oops.In(errDomain).Errorf("manifest %s %q is not a directory", field, rel)
	}
	return resolved, nil
}
