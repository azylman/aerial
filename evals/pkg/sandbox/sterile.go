package sandbox

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const (
	// ModeControl omits system-design-resilience from the sterile skills tree.
	ModeControl = "control"
	// ModeTreatment includes system-design-resilience in the sterile skills tree.
	ModeTreatment = "treatment"

	defaultSourceAerialDir = "/share/aerial"
	defaultHTTPPort        = "8080"
	defaultRestatePort     = "9080"
	treatmentSkillName     = "system-design-resilience"
	sterileOwnerMarker     = ".eval-runner-sterile"
)

var validEngines = map[string]bool{
	"agy":    true,
	"claude": true,
	"codex":  true,
	"muse":   true,
}

var excludedDiscordSkills = map[string]bool{
	"self-improvement":            true,
	"vanadis-build-orchestration": true,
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

// TrialConfig configures a single clean-room skill evaluation trial.
type TrialConfig struct {
	Engine          string
	Mode            string
	Model           string
	SpecPath        string
	OutputDir       string
	SourceAerialDir string
	AuthFilePath    string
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

// Validate checks that TrialConfig has a supported engine, mode, spec path, and output directory.
func (c TrialConfig) Validate() error {
	engine := strings.ToLower(strings.TrimSpace(c.Engine))
	if !validEngines[engine] {
		return fmt.Errorf("unsupported engine %q (want agy, claude, codex, or muse)", c.Engine)
	}
	mode := strings.ToLower(strings.TrimSpace(c.Mode))
	if mode != ModeControl && mode != ModeTreatment {
		return fmt.Errorf("unsupported mode %q (want control or treatment)", c.Mode)
	}
	if strings.TrimSpace(c.OutputDir) == "" {
		return errors.New("output directory is required")
	}
	if strings.TrimSpace(c.SpecPath) == "" {
		return errors.New("spec path is required")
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

	outDir := filepath.Clean(cfg.OutputDir)
	shareDir := filepath.Join(outDir, "sterile-share")
	workspaceDir := filepath.Join(outDir, "workspace")

	specData, readErr := os.ReadFile(cfg.SpecPath)
	if readErr != nil {
		return SterilePaths{}, fmt.Errorf("read spec %s: %w", cfg.SpecPath, readErr)
	}

	owned, ownerErr := isRunnerOwnedOutputDir(outDir)
	if ownerErr != nil {
		return SterilePaths{}, ownerErr
	}
	if owned {
		if rmErr := os.RemoveAll(shareDir); rmErr != nil {
			return SterilePaths{}, fmt.Errorf("clean sterile share directory %s: %w", shareDir, rmErr)
		}
		if rmErr := os.RemoveAll(workspaceDir); rmErr != nil {
			return SterilePaths{}, fmt.Errorf("clean sterile workspace directory %s: %w", workspaceDir, rmErr)
		}
	} else {
		for _, dir := range []string{shareDir, workspaceDir} {
			if dirErr := ensureEmptyOrAbsentDir(dir); dirErr != nil {
				return SterilePaths{}, dirErr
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
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return SterilePaths{}, fmt.Errorf("create sterile directory %s: %w", dir, err)
		}
	}

	if err := os.WriteFile(filepath.Join(outDir, sterileOwnerMarker), []byte("eval-runner\n"), 0o644); err != nil {
		return SterilePaths{}, fmt.Errorf("write sterile output marker: %w", err)
	}

	if err := copyAllowlistedRules(sourceAerial, shareDir, engine); err != nil {
		return SterilePaths{}, err
	}

	skills, skillSHA, err := copyArmSkills(sourceAerial, shareDir, mode)
	if err != nil {
		return SterilePaths{}, err
	}

	if err := os.WriteFile(filepath.Join(workspaceDir, "requirements.md"), specData, 0o644); err != nil {
		return SterilePaths{}, fmt.Errorf("write spec to workspace: %w", err)
	}

	envPath := filepath.Join(workspaceDir, ".env")
	if err := writeWorkspaceEnv(envPath, cfg.StackEndpoints); err != nil {
		return SterilePaths{}, err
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

func copyAllowlistedRules(sourceAerial, shareDir, engine string) error {
	srcRulesRoot := filepath.Join(sourceAerial, "rules")
	dstRulesRoot := filepath.Join(shareDir, "aerial", "rules")

	for _, rel := range allowlistedRuleFiles {
		src := filepath.Join(srcRulesRoot, filepath.FromSlash(rel))
		dst := filepath.Join(dstRulesRoot, filepath.FromSlash(rel))
		if err := copyFile(src, dst, 0o644); err != nil {
			return fmt.Errorf("copy allowlisted rule %s: %w", rel, err)
		}
	}

	engineDir := filepath.Join(srcRulesRoot, "discord", engine)
	entries, err := os.ReadDir(engineDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("read engine rules %s: %w", engineDir, err)
	}

	dstEngineDir := filepath.Join(dstRulesRoot, "discord", engine)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		src := filepath.Join(engineDir, entry.Name())
		dst := filepath.Join(dstEngineDir, entry.Name())
		if err := copyFile(src, dst, 0o644); err != nil {
			return fmt.Errorf("copy engine rule %s: %w", entry.Name(), err)
		}
	}
	return nil
}

func copyArmSkills(sourceAerial, shareDir, mode string) ([]string, string, error) {
	srcSkillsDir := filepath.Join(sourceAerial, ".agents", "skills", "discord")
	dstSkillsDir := filepath.Join(shareDir, "aerial", ".agents", "skills", "discord")

	entries, err := os.ReadDir(srcSkillsDir)
	if err != nil {
		return nil, "", fmt.Errorf("read discord skills %s: %w", srcSkillsDir, err)
	}

	var included []string
	var skillSHA string
	for _, entry := range entries {
		name := entry.Name()
		if excludedDiscordSkills[name] {
			continue
		}
		if mode == ModeControl && name == treatmentSkillName {
			continue
		}
		srcPath := filepath.Join(srcSkillsDir, name)
		fi, statErr := os.Stat(srcPath)
		if statErr != nil || !fi.IsDir() {
			continue
		}
		dstPath := filepath.Join(dstSkillsDir, name)
		if err := copyDirRecursive(srcPath, dstPath); err != nil {
			return nil, "", fmt.Errorf("copy skill %s: %w", name, err)
		}
		included = append(included, name)
		if name == treatmentSkillName {
			sha, shaErr := fileSHA256(filepath.Join(dstPath, "SKILL.md"))
			if shaErr != nil {
				return nil, "", fmt.Errorf("hash %s SKILL.md: %w", name, shaErr)
			}
			skillSHA = sha
		}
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
		return fmt.Errorf("write workspace .env: %w", err)
	}
	return nil
}

func copyDirRecursive(src, dst string) error {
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
		if d.Type()&os.ModeSymlink != 0 {
			resolvedPath, symErr := filepath.EvalSymlinks(path)
			if symErr != nil {
				return symErr
			}
			resolved, statErr := os.Stat(resolvedPath)
			if statErr != nil {
				return statErr
			}
			if resolved.IsDir() {
				return copyDirRecursive(resolvedPath, target)
			}
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		mode := info.Mode().Perm()
		if mode == 0 {
			mode = 0o644
		}
		return copyFile(path, target, mode)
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
			return fmt.Errorf("%w (close: %w)", err, closeErr)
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
		return false, fmt.Errorf("check sterile output marker %s: %w", markerPath, err)
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("sterile output marker %s is not a regular file", markerPath)
	}
	return true, nil
}

func ensureEmptyOrAbsentDir(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("refusing to overwrite %s without %s marker: %w", dir, sterileOwnerMarker, err)
	}
	if len(entries) > 0 {
		return fmt.Errorf("refusing to overwrite non-empty directory %s without %s marker", dir, sterileOwnerMarker)
	}
	return nil
}
