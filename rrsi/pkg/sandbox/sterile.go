package sandbox

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/samber/oops"
)

const (
	// ModeControl omits system-design-resilience from the sterile skills tree.
	ModeControl = "control"
	// ModeTreatment includes system-design-resilience in the sterile skills tree.
	ModeTreatment = "treatment"

	defaultSourceAerialDir    = "/share/aerial"
	defaultHTTPPort           = "8080"
	defaultRestatePort        = "9080"
	defaultTreatmentSkillName = "system-design-resilience"
	evalPromptFilename        = "eval-prompt.txt"
	sterileOwnerMarker        = ".eval-runner-sterile"
	engineCodex               = "codex"
)

var validEngines = map[string]bool{
	"agy":       true,
	"claude":    true,
	engineCodex: true,
	"muse":      true,
}

var excludedDiscordSkills = map[string]bool{
	"self-improvement": true,
	"ci-remediation":   true,
}

var crossEvalExcludedSkills = map[string]bool{
	"writing-go":                  true,
	"vanadis-build-orchestration": true,
	"codebase-sweep":              true,
	"incident-triage":             true,
}

var allowlistedRuleFiles = []string{
	"common/01-identity.md",
	"common/02-invariants.md",
	"discord/01-messaging.md",
}

// StackEndpoints holds disposable eval stack connection settings written to /workspace/.env.
type StackEndpoints struct {
	DatabaseURL         string
	NATSURL             string
	RestateIngressURL   string
	RestateAdminURL     string
	RestateAdvertiseURL string
	RestatePort         string
	HTTPPort            string
}

// HasAny reports whether any stack endpoint field is non-empty after trimming whitespace.
func (e StackEndpoints) HasAny() bool {
	return strings.TrimSpace(e.DatabaseURL) != "" ||
		strings.TrimSpace(e.NATSURL) != "" ||
		strings.TrimSpace(e.RestateIngressURL) != "" ||
		strings.TrimSpace(e.RestateAdminURL) != "" ||
		strings.TrimSpace(e.RestateAdvertiseURL) != "" ||
		strings.TrimSpace(e.RestatePort) != "" ||
		strings.TrimSpace(e.HTTPPort) != ""
}

// TrialConfig configures a single clean-room skill evaluation trial.
type TrialConfig struct {
	Engine          string
	Mode            string
	Model           string
	SkillName       string
	SpecPath        string
	PromptFilePath  string
	SeedDir         string
	SeedAllowedRoot string
	OutputDir       string
	SourceAerialDir string
	AuthFilePath    string
	AuthRWDir       string
	StackEndpoints  StackEndpoints
	Timeout         time.Duration
}

// SterilePaths describes the prepared sterile share and workspace directories for a trial.
type SterilePaths struct {
	RootDir         string
	ShareDir        string
	WorkspaceDir    string
	EnvFilePath     string
	SymlinkedSkills []string
	SkillSHA        string
}

func resolveSkillName(skillName string) string {
	if s := strings.TrimSpace(skillName); s != "" {
		return s
	}
	return defaultTreatmentSkillName
}

// Validate checks that TrialConfig has a supported engine, mode, skill name, spec or prompt path, and output directory.
func (c TrialConfig) Validate() error {
	engine := strings.ToLower(strings.TrimSpace(c.Engine))
	if !validEngines[engine] {
		return oops.In(errDomain).Errorf("unsupported engine %q (want agy, claude, codex, or muse)", c.Engine)
	}
	mode := strings.ToLower(strings.TrimSpace(c.Mode))
	if mode != ModeControl && mode != ModeTreatment {
		return oops.In(errDomain).Errorf("unsupported mode %q (want control or treatment)", c.Mode)
	}
	if s := strings.TrimSpace(c.SkillName); s != "" {
		if strings.ContainsAny(s, `/\`) || strings.Contains(s, "..") || s == "." {
			return oops.In(errDomain).Errorf("invalid skill name %q: must be a plain directory name", c.SkillName)
		}
	}
	if strings.TrimSpace(c.OutputDir) == "" {
		return oops.In(errDomain).New("output directory is required")
	}
	if strings.TrimSpace(c.SpecPath) == "" && strings.TrimSpace(c.PromptFilePath) == "" {
		return oops.In(errDomain).New("spec path or prompt file path is required")
	}
	return validateAuthConfig(engine, c.AuthFilePath, c.AuthRWDir)
}

func validateAuthConfig(engine, authFilePath, authRWDir string) error {
	if strings.TrimSpace(authRWDir) == "" {
		return nil
	}
	if engine != engineCodex {
		return oops.In(errDomain).Errorf("auth-rw-dir is only supported for codex engine (got %q)", engine)
	}
	if strings.TrimSpace(authFilePath) != "" {
		return oops.In(errDomain).New("auth-file and auth-rw-dir are mutually exclusive")
	}
	return nil
}

type sterileInputs struct {
	specPath       string
	specData       []byte
	promptFilePath string
	promptData     []byte
	seedDir        string
}

func preloadSterileInputs(cfg TrialConfig, outDir, sourceAerial, resolvedSourceAerial string) (sterileInputs, error) {
	in := sterileInputs{
		specPath:       strings.TrimSpace(cfg.SpecPath),
		promptFilePath: strings.TrimSpace(cfg.PromptFilePath),
		seedDir:        strings.TrimSpace(cfg.SeedDir),
	}
	if in.specPath != "" {
		specReadPath := in.specPath
		if isPathWithinRoot(in.specPath, sourceAerial, resolvedSourceAerial) {
			resolvedSpec, err := ensureContainedPath(resolvedSourceAerial, in.specPath)
			if err != nil {
				return sterileInputs{}, oops.In(errDomain).Errorf("resolve spec %s: %w", in.specPath, err)
			}
			specReadPath = resolvedSpec
		}
		data, err := os.ReadFile(specReadPath)
		if err != nil {
			return sterileInputs{}, oops.In(errDomain).Errorf("read spec %s: %w", in.specPath, err)
		}
		in.specData = data
	}
	if in.promptFilePath != "" {
		data, err := os.ReadFile(in.promptFilePath)
		if err != nil {
			return sterileInputs{}, oops.In(errDomain).Errorf("read prompt file %s: %w", in.promptFilePath, err)
		}
		if strings.TrimSpace(string(data)) == "" {
			return sterileInputs{}, oops.In(errDomain).Errorf("prompt file %s is empty", in.promptFilePath)
		}
		in.promptData = data
	}
	if in.seedDir != "" {
		fi, err := os.Stat(in.seedDir)
		if err != nil {
			return sterileInputs{}, oops.In(errDomain).Errorf("stat seed dir %s: %w", in.seedDir, err)
		}
		if !fi.IsDir() {
			return sterileInputs{}, oops.In(errDomain).Errorf("seed dir %s is not a directory", in.seedDir)
		}
		if pathsOverlap(in.seedDir, outDir) {
			return sterileInputs{}, oops.In(errDomain).Errorf("seed dir %s overlaps output dir %s", in.seedDir, outDir)
		}
	}
	return in, nil
}

func pathsOverlap(seedDir, outDir string) bool {
	resolvedSeed := resolvePathWithSymlinks(seedDir)
	resolvedOut := resolvePathWithSymlinks(outDir)
	return isSameOrSubpath(resolvedSeed, resolvedOut) || isSameOrSubpath(resolvedOut, resolvedSeed)
}

func resolvePathWithSymlinks(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	var tail []string
	cur := abs
	for {
		if resolved, evalErr := filepath.EvalSymlinks(cur); evalErr == nil {
			for _, seg := range slices.Backward(tail) {
				resolved = filepath.Join(resolved, seg)
			}
			return filepath.Clean(resolved)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(abs)
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

func cleanAbsPath(p string) string {
	if abs, err := filepath.Abs(p); err == nil {
		return abs
	}
	return filepath.Clean(p)
}

func isPathWithinRoot(targetPath, root, resolvedRoot string) bool {
	absTarget := cleanAbsPath(targetPath)
	absRoot := cleanAbsPath(root)
	if isSameOrSubpath(absRoot, absTarget) {
		return true
	}
	return resolvedRoot != "" && isSameOrSubpath(resolvedRoot, absTarget)
}

func isSameOrSubpath(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	return err == nil && (rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))))
}

func cleanSeededReservedFiles(workspaceDir string) error {
	for _, name := range []string{trialResultFilename, innerTranscriptFilename, ".env"} {
		if err := os.RemoveAll(filepath.Join(workspaceDir, name)); err != nil {
			return oops.In(errDomain).Errorf("remove reserved seeded file %s: %w", name, err)
		}
	}
	return nil
}

func prepareSterileOutputDirs(outDir, shareDir, workspaceDir string) error {
	owned, err := isRunnerOwnedOutputDir(outDir)
	if err != nil {
		return err
	}
	if owned {
		if rmErr := os.RemoveAll(shareDir); rmErr != nil {
			return oops.In(errDomain).Errorf("clean sterile share directory %s: %w", shareDir, rmErr)
		}
		if rmErr := os.RemoveAll(workspaceDir); rmErr != nil {
			return oops.In(errDomain).Errorf("clean sterile workspace directory %s: %w", workspaceDir, rmErr)
		}
	} else {
		for _, dir := range []string{shareDir, workspaceDir} {
			if dirErr := ensureEmptyOrAbsentDir(dir); dirErr != nil {
				return dirErr
			}
		}
	}
	for _, dir := range []string{
		shareDir,
		workspaceDir,
		filepath.Join(shareDir, "aerial", "rules"),
		filepath.Join(shareDir, "aerial", ".agents", "skills", "discord"),
		filepath.Join(shareDir, "aerial-config", "rules"),
		filepath.Join(shareDir, "aerial-config", "custom-skills"),
	} {
		if mkErr := os.MkdirAll(dir, 0o755); mkErr != nil {
			return oops.In(errDomain).Errorf("create sterile directory %s: %w", dir, mkErr)
		}
	}
	if wErr := os.WriteFile(filepath.Join(outDir, sterileOwnerMarker), []byte("eval-runner\n"), 0o644); wErr != nil {
		return oops.In(errDomain).Errorf("write sterile output marker: %w", wErr)
	}
	return nil
}

// PrepareSterileTree constructs an isolated <ShareDir> and <WorkspaceDir> under cfg.OutputDir
// containing only allowlisted rules, arm-appropriate skills, requirements.md, and .env.
func PrepareSterileTree(cfg TrialConfig) (SterilePaths, error) {
	if err := cfg.Validate(); err != nil {
		return SterilePaths{}, err
	}

	engine := strings.ToLower(strings.TrimSpace(cfg.Engine))
	mode := strings.ToLower(strings.TrimSpace(cfg.Mode))
	sourceAerial := strings.TrimSpace(cfg.SourceAerialDir)
	if sourceAerial == "" {
		sourceAerial = defaultSourceAerialDir
	}
	resolvedSourceAerial := resolvePathWithSymlinks(sourceAerial)

	outDir := filepath.Clean(cfg.OutputDir)
	shareDir := filepath.Join(outDir, "sterile-share")
	workspaceDir := filepath.Join(outDir, "workspace")

	inputs, err := preloadSterileInputs(cfg, outDir, sourceAerial, resolvedSourceAerial)
	if err != nil {
		return SterilePaths{}, err
	}
	if dirErr := prepareSterileOutputDirs(outDir, shareDir, workspaceDir); dirErr != nil {
		return SterilePaths{}, dirErr
	}
	if ruleErr := copyAllowlistedRules(sourceAerial, resolvedSourceAerial, shareDir, engine); ruleErr != nil {
		return SterilePaths{}, ruleErr
	}

	skills, skillSHA, err := copyArmSkills(sourceAerial, resolvedSourceAerial, shareDir, mode, resolveSkillName(cfg.SkillName))
	if err != nil {
		return SterilePaths{}, err
	}

	if inputs.promptFilePath != "" {
		if err := os.WriteFile(filepath.Join(shareDir, evalPromptFilename), inputs.promptData, 0o644); err != nil {
			return SterilePaths{}, oops.In(errDomain).Errorf("write eval prompt to share: %w", err)
		}
	}
	if inputs.seedDir != "" {
		var seedAllowedRoot string
		if trimmed := strings.TrimSpace(cfg.SeedAllowedRoot); trimmed != "" {
			seedAllowedRoot = resolvePathWithSymlinks(trimmed)
		}
		if err := copyDirRecursive(inputs.seedDir, workspaceDir, seedAllowedRoot); err != nil {
			return SterilePaths{}, oops.In(errDomain).Errorf("seed workspace from %s: %w", inputs.seedDir, err)
		}
		if err := cleanSeededReservedFiles(workspaceDir); err != nil {
			return SterilePaths{}, err
		}
	}
	if inputs.specPath != "" {
		if err := os.WriteFile(filepath.Join(workspaceDir, "requirements.md"), inputs.specData, 0o644); err != nil {
			return SterilePaths{}, oops.In(errDomain).Errorf("write spec to workspace: %w", err)
		}
	}

	var envPath string
	if cfg.StackEndpoints.HasAny() || inputs.promptFilePath == "" {
		envPath = filepath.Join(workspaceDir, ".env")
		if err := writeWorkspaceEnv(envPath, cfg.StackEndpoints); err != nil {
			return SterilePaths{}, err
		}
	}

	return SterilePaths{
		RootDir:         outDir,
		ShareDir:        shareDir,
		WorkspaceDir:    workspaceDir,
		EnvFilePath:     envPath,
		SymlinkedSkills: skills,
		SkillSHA:        skillSHA,
	}, nil
}

func ensureContainedPath(resolvedRoot, targetPath string) (string, error) {
	resolved, err := filepath.EvalSymlinks(targetPath)
	if err != nil {
		return "", err
	}
	if !isSameOrSubpath(resolvedRoot, resolved) {
		return "", oops.In(errDomain).Errorf("path %s resolves outside source root %s", targetPath, resolvedRoot)
	}
	return resolved, nil
}

func copyAllowlistedRules(sourceAerial, resolvedSourceAerial, shareDir, engine string) error {
	srcRulesRoot := filepath.Join(sourceAerial, "rules")
	dstRulesRoot := filepath.Join(shareDir, "aerial", "rules")

	for _, rel := range allowlistedRuleFiles {
		src := filepath.Join(srcRulesRoot, filepath.FromSlash(rel))
		resolvedSrc, err := ensureContainedPath(resolvedSourceAerial, src)
		if err != nil {
			return oops.In(errDomain).Errorf("copy allowlisted rule %s: %w", rel, err)
		}
		dst := filepath.Join(dstRulesRoot, filepath.FromSlash(rel))
		if err := copyFile(resolvedSrc, dst, 0o644); err != nil {
			return oops.In(errDomain).Errorf("copy allowlisted rule %s: %w", rel, err)
		}
	}

	engineDir := filepath.Join(srcRulesRoot, "discord", engine)
	entries, err := os.ReadDir(engineDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return oops.In(errDomain).Errorf("read engine rules %s: %w", engineDir, err)
	}

	dstEngineDir := filepath.Join(dstRulesRoot, "discord", engine)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		src := filepath.Join(engineDir, entry.Name())
		resolvedSrc, err := ensureContainedPath(resolvedSourceAerial, src)
		if err != nil {
			return oops.In(errDomain).Errorf("copy engine rule %s: %w", entry.Name(), err)
		}
		dst := filepath.Join(dstEngineDir, entry.Name())
		if err := copyFile(resolvedSrc, dst, 0o644); err != nil {
			return oops.In(errDomain).Errorf("copy engine rule %s: %w", entry.Name(), err)
		}
	}
	return nil
}

func copyArmSkills(sourceAerial, resolvedSourceAerial, shareDir, mode, skillName string) ([]string, string, error) {
	if excludedDiscordSkills[skillName] {
		return nil, "", oops.In(errDomain).Errorf("target skill %q is excluded from sterile evals", skillName)
	}

	srcSkillsDir := filepath.Join(sourceAerial, ".agents", "skills", "discord")
	dstSkillsDir := filepath.Join(shareDir, "aerial", ".agents", "skills", "discord")

	entries, err := os.ReadDir(srcSkillsDir)
	if err != nil {
		return nil, "", oops.In(errDomain).Errorf("read discord skills %s: %w", srcSkillsDir, err)
	}

	var included []string
	var skillSHA string
	foundTarget := false
	for _, entry := range entries {
		name := entry.Name()
		if excludedDiscordSkills[name] {
			continue
		}
		if crossEvalExcludedSkills[name] && name != skillName {
			continue
		}
		srcPath := filepath.Join(srcSkillsDir, name)
		fi, statErr := os.Stat(srcPath)
		if statErr != nil || !fi.IsDir() {
			continue
		}
		if name == skillName {
			foundTarget = true
			if mode == ModeControl {
				continue
			}
		}
		resolvedSrc, err := ensureContainedPath(resolvedSourceAerial, srcPath)
		if err != nil {
			return nil, "", oops.In(errDomain).Errorf("copy skill %s: %w", name, err)
		}
		dstPath := filepath.Join(dstSkillsDir, name)
		if err := copyDirRecursive(resolvedSrc, dstPath, resolvedSourceAerial); err != nil {
			return nil, "", oops.In(errDomain).Errorf("copy skill %s: %w", name, err)
		}
		included = append(included, name)
		if name == skillName {
			sha, shaErr := fileSHA256(filepath.Join(dstPath, "SKILL.md"))
			if shaErr != nil {
				return nil, "", oops.In(errDomain).Errorf("hash %s SKILL.md: %w", name, shaErr)
			}
			skillSHA = sha
		}
	}
	if !foundTarget {
		return nil, "", oops.In(errDomain).Errorf("target skill %q not found in %s", skillName, srcSkillsDir)
	}

	slices.Sort(included)
	return included, skillSHA, nil
}

func writeWorkspaceEnv(envPath string, ep StackEndpoints) error {
	restatePort := strings.TrimSpace(ep.RestatePort)
	if restatePort == "" {
		restatePort = defaultRestatePort
	}
	httpPort := strings.TrimSpace(ep.HTTPPort)
	if httpPort == "" {
		httpPort = defaultHTTPPort
	}

	lines := []string{
		"DATABASE_URL=" + strings.TrimSpace(ep.DatabaseURL),
		"NATS_URL=" + strings.TrimSpace(ep.NATSURL),
		"RESTATE_INGRESS_URL=" + strings.TrimSpace(ep.RestateIngressURL),
		"RESTATE_ADMIN_URL=" + strings.TrimSpace(ep.RestateAdminURL),
		"RESTATE_ADVERTISE_URL=" + strings.TrimSpace(ep.RestateAdvertiseURL),
		"RESTATE_PORT=" + restatePort,
		"HTTP_PORT=" + httpPort,
	}
	content := strings.Join(lines, "\n") + "\n"
	if err := os.WriteFile(envPath, []byte(content), 0o600); err != nil {
		return oops.In(errDomain).Errorf("write workspace .env: %w", err)
	}
	return nil
}

func resolveWalkSymlink(path, allowedRoot string) (string, bool, error) {
	var resolvedPath string
	var err error
	if allowedRoot != "" {
		resolvedPath, err = ensureContainedPath(allowedRoot, path)
	} else {
		resolvedPath, err = filepath.EvalSymlinks(path)
	}
	if err != nil {
		return "", false, err
	}
	resolved, err := os.Stat(resolvedPath)
	if err != nil {
		return "", false, err
	}
	return resolvedPath, resolved.IsDir(), nil
}

func copyDirRecursive(src, dst, allowedRoot string) error {
	return filepath.WalkDir(src, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		srcFile := path
		if d.Type()&os.ModeSymlink != 0 {
			resolvedPath, isDir, symErr := resolveWalkSymlink(path, allowedRoot)
			if symErr != nil {
				return symErr
			}
			if isDir {
				return copyDirRecursive(resolvedPath, target, allowedRoot)
			}
			srcFile = resolvedPath
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		mode := info.Mode().Perm()
		if mode == 0 {
			mode = 0o644
		}
		return copyFile(srcFile, target, mode)
	})
}

func copyFile(src, dst string, perm os.FileMode) (retErr error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := in.Close(); closeErr != nil && retErr == nil {
			retErr = closeErr
		}
	}()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		if closeErr := out.Close(); closeErr != nil {
			return oops.In(errDomain).Errorf("%w (close: %w)", err, closeErr)
		}
		return err
	}
	return out.Close()
}

func fileSHA256(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

func isRunnerOwnedOutputDir(outDir string) (bool, error) {
	markerPath := filepath.Join(outDir, sterileOwnerMarker)
	info, err := os.Stat(markerPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, oops.In(errDomain).Errorf("check sterile output marker %s: %w", markerPath, err)
	}
	if !info.Mode().IsRegular() {
		return false, oops.In(errDomain).Errorf("sterile output marker %s is not a regular file", markerPath)
	}
	return true, nil
}

func ensureEmptyOrAbsentDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return oops.In(errDomain).Errorf("refusing to overwrite %s without %s marker: %w", dir, sterileOwnerMarker, err)
	}
	if len(entries) > 0 {
		return oops.In(errDomain).Errorf("refusing to overwrite non-empty directory %s without %s marker", dir, sterileOwnerMarker)
	}
	return nil
}
