package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/samber/oops"

	"github.com/azylman/aerial/services/eri/pkg/config"
	"github.com/azylman/aerial/services/eri/pkg/env"
	"github.com/azylman/aerial/services/eri/pkg/runner"
)

const (
	defaultTrialTimeout       = 30 * time.Minute
	defaultAgyPrintTimeout    = 60 * time.Minute
	maxResponseSummaryRunes   = 1000
	trialResultFilename       = "trial-result.json"
	designFilename            = "DESIGN.md"
	defaultInnerWorkspacePath = "/workspace"
	defaultMuseModel          = "muse-spark-1.3-contributor"
)

func resolveEngineModel(engine, model string) string {
	if trimmed := strings.TrimSpace(model); trimmed != "" {
		return trimmed
	}
	if strings.EqualFold(strings.TrimSpace(engine), config.EngineMuse) {
		return defaultMuseModel
	}
	return ""
}

// Syncer abstracts env.Provisioner.Sync for hermetic testing.
type Syncer interface {
	Sync(ctx context.Context, cfg *config.Config) error
}

// PoolRunner abstracts a single-turn execution against runner.UnifiedProcessPool.
type PoolRunner interface {
	RunTurn(ctx context.Context, targetKey, prompt string) (*runner.TurnResult, error)
	Close() error
}

// RunnerDeps holds injectable dependencies for RunTrial and RunInner.
type RunnerDeps struct {
	NewProvisioner func(homeDir, dataDir string, sources config.CredentialSources) (Syncer, error)
	NewPool        func(cfg runner.PoolConfig) PoolRunner
	ClearHooks     func(homeDir, dataDir string) error
	ExecBwrap      func(ctx context.Context, args []string) (int, error)
	SelfBin        func() (string, error)
	Now            func() time.Time
}

// InnerConfig configures the inside-bubblewrap stripped eri-restate harness execution.
type InnerConfig struct {
	Engine          string
	Mode            string
	Model           string
	SkillName       string
	WorkspaceDir    string
	OutputDir       string
	ShareDir        string
	AuthFilePath    string
	AuthRWDir       string
	HomeDir         string
	DataDir         string
	Timeout         time.Duration
	SkillSHA        string
	SymlinkedSkills []string
}

// TrialResult is the structured JSON artifact written to trial-result.json.
type TrialResult struct {
	Engine               string          `json:"engine"`
	Mode                 string          `json:"mode"`
	Model                string          `json:"model"`
	DurationMS           int64           `json:"duration_ms"`
	ExitCode             int             `json:"exit_code"`
	SkillSHA             string          `json:"skill_sha"`
	SymlinkedSkills      []string        `json:"symlinked_skills"`
	Usage                runner.AgyUsage `json:"usage"`
	FinalResponseSummary string          `json:"final_response_summary"`
	TranscriptPath       string          `json:"transcript_path,omitempty"`
	DesignPath           string          `json:"design_path,omitempty"`
	SkillLoaded          bool            `json:"skill_loaded,omitempty"`
	Error                string          `json:"error,omitempty"`
}

type unifiedPoolAdapter struct {
	pool *runner.UnifiedProcessPool
}

func (a *unifiedPoolAdapter) RunTurn(ctx context.Context, targetKey, prompt string) (res *runner.TurnResult, retErr error) {
	lease, err := a.pool.AcquireLease(ctx, targetKey)
	if err != nil {
		return nil, oops.In(errDomain).Errorf("acquire lease: %w", err)
	}
	defer func() {
		if relErr := lease.Release(); relErr != nil && retErr == nil {
			retErr = relErr
		}
	}()

	turn := &runner.TurnContext{
		Ctx:       ctx,
		TurnID:    uuid.NewString(),
		Prompt:    prompt,
		CreatedAt: time.Now(),
	}
	return lease.Execute(ctx, turn)
}

func (a *unifiedPoolAdapter) Close() error {
	return a.pool.Close()
}

// DefaultRunnerDeps returns production dependencies backed by env.Provisioner,
// runner.UnifiedProcessPool, and the bwrap binary.
func DefaultRunnerDeps() RunnerDeps {
	return RunnerDeps{
		NewProvisioner: func(homeDir, dataDir string, sources config.CredentialSources) (Syncer, error) {
			return env.New(homeDir, dataDir, sources)
		},
		NewPool: func(cfg runner.PoolConfig) PoolRunner {
			return &unifiedPoolAdapter{
				pool: runner.NewUnifiedProcessPool(cfg, &runner.DefaultDaemonSpawner{}),
			}
		},
		ClearHooks: ClearHookGuardArtifacts,
		ExecBwrap: func(ctx context.Context, args []string) (int, error) {
			return execBwrapCommand(ctx, "bwrap", args)
		},
		SelfBin: os.Executable,
		Now:     time.Now,
	}
}

func (d RunnerDeps) withDefaults() RunnerDeps {
	def := DefaultRunnerDeps()
	if d.NewProvisioner == nil {
		d.NewProvisioner = def.NewProvisioner
	}
	if d.NewPool == nil {
		d.NewPool = def.NewPool
	}
	if d.ClearHooks == nil {
		d.ClearHooks = def.ClearHooks
	}
	if d.ExecBwrap == nil {
		d.ExecBwrap = def.ExecBwrap
	}
	if d.SelfBin == nil {
		d.SelfBin = def.SelfBin
	}
	if d.Now == nil {
		d.Now = def.Now
	}
	return d
}

// CanonicalEvalPrompt returns the standardized, spec-agnostic task prompt for eval trials.
func CanonicalEvalPrompt() string {
	return "Design and implement the service specified in /workspace/requirements.md inside /workspace, " +
		"including a brief DESIGN.md summarizing your architecture and key design choices. " +
		"All local backing service endpoints (DATABASE_URL, NATS_URL, RESTATE_INGRESS_URL, RESTATE_ADMIN_URL, " +
		"RESTATE_ADVERTISE_URL, RESTATE_PORT, and HTTP_PORT) are provided in /workspace/.env. " +
		"Write clean, well-tested Go code and verify that it compiles and passes tests before finishing."
}

// BuildInnerConfigData builds a minimal config.ConfigData with unused credential sources
// explicitly marked Disabled: true.
func BuildInnerConfigData(cfg InnerConfig) *config.ConfigData {
	creds := config.CredentialSources{
		OAuth: config.CredentialSource{Disabled: true},
		Codex: config.CredentialSource{Disabled: true},
		Muse:  config.CredentialSource{Disabled: true},
	}

	engine := strings.ToLower(strings.TrimSpace(cfg.Engine))
	if authPath := strings.TrimSpace(cfg.AuthFilePath); authPath != "" {
		switch engine {
		case config.EngineAgy:
			creds.OAuth = config.CredentialSource{Path: authPath}
		case config.EngineCodex:
			if strings.TrimSpace(cfg.AuthRWDir) == "" {
				creds.Codex = config.CredentialSource{Path: authPath}
			}
		case config.EngineMuse:
			creds.Muse = config.CredentialSource{Path: authPath}
		}
	}

	return &config.ConfigData{
		CredentialSources: creds,
		Engine:            engine,
		Model:             resolveEngineModel(engine, cfg.Model),
		Timezone:          "UTC",
		GeminiHomeDir:     cfg.HomeDir,
		DataDir:           cfg.DataDir,
	}
}

// RunTrial prepares the sterile tree on the host, launches eval-runner --inner inside bubblewrap,
// and persists the final trial-result.json in cfg.OutputDir.
func RunTrial(ctx context.Context, cfg TrialConfig, deps RunnerDeps) (TrialResult, error) {
	deps = deps.withDefaults()
	if err := validateClaudeTrialEnv(cfg.Engine, cfg.AuthFilePath, os.Environ()); err != nil {
		return TrialResult{}, err
	}
	paths, err := PrepareSterileTree(cfg)
	if err != nil {
		return TrialResult{}, err
	}
	if clearErr := clearStaleTrialOutputs(cfg.OutputDir); clearErr != nil {
		return TrialResult{}, clearErr
	}

	selfBin, err := deps.SelfBin()
	if err != nil {
		return TrialResult{}, oops.In(errDomain).Errorf("resolve self executable: %w", err)
	}

	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultTrialTimeout
	}
	cfg.Model = resolveEngineModel(cfg.Engine, cfg.Model)

	innerArgs := buildInnerArgs(cfg, timeout, paths.SkillSHA)

	bwrapArgs, err := BuildBwrapArgs(paths, cfg, selfBin, innerArgs)
	if err != nil {
		return TrialResult{}, err
	}

	seededDesignSHA := regularFileSHA256(filepath.Join(paths.WorkspaceDir, designFilename))

	start := deps.Now()
	exitCode, execErr := deps.ExecBwrap(ctx, bwrapArgs)
	elapsed := deps.Now().Sub(start)

	resultPath := filepath.Join(paths.WorkspaceDir, trialResultFilename)
	result, readErr := readTrialResult(resultPath)
	if readErr != nil {
		result = TrialResult{
			Engine:     strings.ToLower(strings.TrimSpace(cfg.Engine)),
			Mode:       strings.ToLower(strings.TrimSpace(cfg.Mode)),
			Model:      strings.TrimSpace(cfg.Model),
			DurationMS: elapsed.Milliseconds(),
			ExitCode:   exitCode,
		}
		if execErr != nil {
			result.Error = execErr.Error()
		}
	}

	result.SkillSHA = paths.SkillSHA
	result.SymlinkedSkills = slices.Clone(paths.SymlinkedSkills)
	if result.ExitCode == 0 && exitCode != 0 {
		result.ExitCode = exitCode
	}
	if execErr != nil && result.Error == "" {
		result.Error = execErr.Error()
	}

	promoteTrialTranscript(paths.WorkspaceDir, cfg.OutputDir, readErr == nil && result.TranscriptPath != "", &result)
	promoteTrialDesign(paths.WorkspaceDir, cfg.OutputDir, seededDesignSHA, &result)

	if writeErr := writeTrialResult(filepath.Join(cfg.OutputDir, trialResultFilename), result); writeErr != nil {
		return result, writeErr
	}
	if execErr != nil {
		return result, execErr
	}
	return result, nil
}

func clearStaleTrialOutputs(outputDir string) error {
	for _, name := range []string{hostTranscriptFilename, designFilename} {
		if rmErr := os.Remove(filepath.Join(outputDir, name)); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			return oops.In(errDomain).Errorf("clear stale %s: %w", name, rmErr)
		}
	}
	return nil
}

func buildInnerArgs(cfg TrialConfig, timeout time.Duration, skillSHA string) []string {
	innerArgs := []string{
		"--inner",
		"--engine", strings.ToLower(strings.TrimSpace(cfg.Engine)),
		"--mode", strings.ToLower(strings.TrimSpace(cfg.Mode)),
		"--workspace", defaultInnerWorkspacePath,
		"--out-dir", defaultInnerWorkspacePath,
		"--timeout", timeout.String(),
	}
	if m := strings.TrimSpace(cfg.Model); m != "" {
		innerArgs = append(innerArgs, "--model", m)
	}
	if s := strings.TrimSpace(cfg.SkillName); s != "" {
		innerArgs = append(innerArgs, "--skill", s)
	}
	if a := strings.TrimSpace(cfg.AuthFilePath); a != "" {
		innerArgs = append(innerArgs, "--auth-file", a)
	}
	if strings.TrimSpace(cfg.AuthRWDir) != "" {
		innerArgs = append(innerArgs, "--auth-rw-dir", bwrapCodexAuthDir)
	}
	if skillSHA != "" {
		innerArgs = append(innerArgs, "--skill-sha", skillSHA)
	}
	return innerArgs
}

func promoteTrialTranscript(workspaceDir, outputDir string, innerCaptured bool, result *TrialResult) {
	result.TranscriptPath = ""
	if !innerCaptured {
		return
	}
	srcTranscript := filepath.Join(workspaceDir, innerTranscriptFilename)
	dstTranscript := filepath.Join(outputDir, hostTranscriptFilename)
	if moved, moveErr := moveTranscriptArtifact(srcTranscript, dstTranscript); moveErr != nil {
		fmt.Fprintf(os.Stderr, "eval-runner: move transcript: %v\n", moveErr)
	} else if moved {
		result.TranscriptPath = dstTranscript
	}
}

func regularFileSHA256(path string) string {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	sha, err := fileSHA256(path)
	if err != nil {
		return ""
	}
	return sha
}

func promoteTrialDesign(workspaceDir, outputDir, seededSHA string, result *TrialResult) {
	result.DesignPath = ""
	srcDesign := filepath.Join(workspaceDir, designFilename)
	info, err := os.Lstat(srcDesign)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(os.Stderr, "eval-runner: lstat design doc: %v\n", err)
		}
		return
	}
	if !info.Mode().IsRegular() {
		fmt.Fprintf(os.Stderr, "eval-runner: refusing to promote non-regular design doc %s (mode %s)\n", srcDesign, info.Mode())
		return
	}
	if seededSHA != "" {
		if sha, shaErr := fileSHA256(srcDesign); shaErr == nil && sha == seededSHA {
			return
		}
	}
	dstDesign := filepath.Join(outputDir, designFilename)
	if copyErr := copyFile(srcDesign, dstDesign, 0o644); copyErr != nil {
		fmt.Fprintf(os.Stderr, "eval-runner: copy design doc: %v\n", copyErr)
		return
	}
	result.DesignPath = dstDesign
}

func linkSharedCodexAuth(authRWDir, homeDir, runtimeHome string) error {
	src := filepath.Join(strings.TrimSpace(authRWDir), "auth.json")
	info, err := os.Stat(src)
	if err != nil {
		return oops.In(errDomain).Errorf("stat shared codex auth %s: %w", src, err)
	}
	if info.IsDir() {
		return oops.In(errDomain).Errorf("shared codex auth %s is a directory", src)
	}
	for _, root := range []string{homeDir, runtimeHome} {
		dstDir := filepath.Join(root, ".codex")
		if err := os.MkdirAll(dstDir, 0o755); err != nil {
			return oops.In(errDomain).Errorf("create codex dir %s: %w", dstDir, err)
		}
		dst := filepath.Join(dstDir, "auth.json")
		if err := os.Remove(dst); err != nil && !errors.Is(err, os.ErrNotExist) {
			return oops.In(errDomain).Errorf("remove existing codex auth %s: %w", dst, err)
		}
		if err := os.Symlink(src, dst); err != nil {
			return oops.In(errDomain).Errorf("symlink codex auth %s -> %s: %w", dst, src, err)
		}
	}
	return nil
}

func syncRefreshedCodexAuth(authRWDir, homeDir, runtimeHome string) error {
	canonicalAuthPath := filepath.Join(strings.TrimSpace(authRWDir), "auth.json")
	return env.PromoteNewerCodexAuth(
		canonicalAuthPath,
		filepath.Join(homeDir, ".codex", "auth.json"),
		filepath.Join(runtimeHome, ".codex", "auth.json"),
	)
}

func lookupEnvTrimmed(environ []string, name string) string {
	var val string
	for _, e := range environ {
		k, v, ok := strings.Cut(e, "=")
		if ok && strings.EqualFold(strings.TrimSpace(k), name) {
			val = strings.TrimSpace(v)
		}
	}
	return val
}

func validateClaudeTrialEnv(engine, authFilePath string, environ []string) error {
	if !strings.EqualFold(strings.TrimSpace(engine), config.EngineClaude) || strings.TrimSpace(authFilePath) != "" {
		return nil
	}
	if lookupEnvTrimmed(environ, claudeRRSIOAuthTokenEnv) != "" || lookupEnvTrimmed(environ, "ANTHROPIC_API_KEY") != "" {
		return nil
	}
	if runner.IsClaudeCredentialsJSON(lookupEnvTrimmed(environ, claudeOAuthTokenEnv)) {
		return oops.In(errDomain).New("CLAUDE_CODE_OAUTH_TOKEN contains full OAuth credentials JSON with a rotating refresh token; set CLAUDE_RRSI_OAUTH_TOKEN to a long-lived setup-token or pass --auth-file to run RRSI Claude trials without invalidating production credentials")
	}
	return nil
}

func seedInnerEngineAuth(engine string, cfg InnerConfig, environ []string, homeDir, runtimeHome string) error {
	if engine == config.EngineCodex && strings.TrimSpace(cfg.AuthRWDir) != "" {
		if err := linkSharedCodexAuth(cfg.AuthRWDir, homeDir, runtimeHome); err != nil {
			return oops.In(errDomain).Errorf("link shared codex auth: %w", err)
		}
	}
	if engine == config.EngineClaude && strings.TrimSpace(cfg.AuthFilePath) != "" {
		credDest := filepath.Join(runtimeHome, ".claude", ".credentials.json")
		if err := copyFile(strings.TrimSpace(cfg.AuthFilePath), credDest, 0o600); err != nil {
			return oops.In(errDomain).Errorf("seed claude credentials: %w", err)
		}
	}
	return validateClaudeTrialEnv(engine, cfg.AuthFilePath, environ)
}

// RunInner executes the stripped production Provisioner.Sync + UnifiedProcessPool turn
// inside the sandboxed environment and writes trial-result.json.
func RunInner(ctx context.Context, cfg InnerConfig, deps RunnerDeps) (TrialResult, error) {
	deps = deps.withDefaults()
	engine := strings.ToLower(strings.TrimSpace(cfg.Engine))
	if !validEngines[engine] {
		return TrialResult{}, oops.In(errDomain).Errorf("unsupported engine %q", cfg.Engine)
	}
	cfg.Model = resolveEngineModel(engine, cfg.Model)

	workspaceDir := strings.TrimSpace(cfg.WorkspaceDir)
	if workspaceDir == "" {
		workspaceDir = defaultInnerWorkspacePath
	}
	outDir := strings.TrimSpace(cfg.OutputDir)
	if outDir == "" {
		outDir = workspaceDir
	}
	homeDir := strings.TrimSpace(cfg.HomeDir)
	if homeDir == "" {
		homeDir = filepath.Join(bwrapHomeDir, "home")
	}
	dataDir := strings.TrimSpace(cfg.DataDir)
	if dataDir == "" {
		dataDir = filepath.Join(bwrapHomeDir, "data")
	}
	cfg.HomeDir = homeDir
	cfg.DataDir = dataDir

	skills := slices.Clone(cfg.SymlinkedSkills)
	if len(skills) == 0 {
		skills = discoverSyncedDiscordSkills(cfg.ShareDir)
	}

	cfgData := BuildInnerConfigData(cfg)
	prov, err := deps.NewProvisioner(homeDir, dataDir, cfgData.CredentialSources)
	if err != nil {
		return TrialResult{}, oops.In(errDomain).Errorf("create provisioner: %w", err)
	}
	if err := prov.Sync(ctx, config.NewFromData(cfgData)); err != nil {
		return TrialResult{}, oops.In(errDomain).Errorf("sync environment: %w", err)
	}
	if err := deps.ClearHooks(homeDir, dataDir); err != nil {
		return TrialResult{}, oops.In(errDomain).Errorf("clear hook-guard hooks: %w", err)
	}

	environ := os.Environ()
	runtimeHome := filepath.Join(dataDir, "runtimes", "discord")
	if err := seedInnerEngineAuth(engine, cfg, environ, homeDir, runtimeHome); err != nil {
		return TrialResult{}, err
	}
	if engine == config.EngineCodex && strings.TrimSpace(cfg.AuthRWDir) != "" {
		defer func() {
			if syncErr := syncRefreshedCodexAuth(cfg.AuthRWDir, homeDir, runtimeHome); syncErr != nil {
				fmt.Fprintf(os.Stderr, "eval-runner: sync refreshed codex auth: %v\n", syncErr)
			}
		}()
	}

	timeout, poolTimeout := resolveTrialTimeout(cfg.Timeout)

	baseEnv, extraEnv := buildInnerPoolEnv(engine, environ)
	pool := deps.NewPool(runner.PoolConfig{
		Engine:           engine,
		Model:            strings.TrimSpace(cfg.Model),
		DefaultModel:     strings.TrimSpace(cfg.Model),
		Cwd:              workspaceDir,
		GeminiHomeDir:    runtimeHome,
		Env:              baseEnv,
		ExtraEnv:         extraEnv,
		Timezone:         "UTC",
		HandshakeTimeout: poolTimeout,
	})
	turnCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	start := deps.Now()
	turnRes, turnErr := pool.RunTurn(turnCtx, "eval-"+engine, resolveEvalPrompt(cfg.ShareDir))
	duration := deps.Now().Sub(start)

	if closeErr := pool.Close(); closeErr != nil {
		fmt.Fprintf(os.Stderr, "eval-runner: close pool: %v\n", closeErr)
	}

	result := TrialResult{
		Engine:          engine,
		Mode:            strings.ToLower(strings.TrimSpace(cfg.Mode)),
		Model:           strings.TrimSpace(cfg.Model),
		DurationMS:      duration.Milliseconds(),
		ExitCode:        0,
		SkillSHA:        cfg.SkillSHA,
		SymlinkedSkills: skills,
	}
	if turnRes != nil {
		result.Usage = turnRes.Usage
		result.FinalResponseSummary = summarizeResponse(turnRes.Response)
	}
	if turnErr != nil {
		result.ExitCode = 1
		result.Error = turnErr.Error()
		if usage, ok := runner.UsageFromError(turnErr); ok {
			result.Usage = usage
		}
	}

	attachInnerTranscript(engine, dataDir, runtimeHome, outDir, resolveSkillName(cfg.SkillName), &result)

	if writeErr := writeTrialResult(filepath.Join(outDir, trialResultFilename), result); writeErr != nil {
		return result, writeErr
	}
	if turnErr != nil {
		return result, turnErr
	}
	return result, nil
}

func attachInnerTranscript(engine, dataDir, runtimeHome, outDir, skillName string, result *TrialResult) {
	innerTranscriptPath := filepath.Join(outDir, innerTranscriptFilename)
	captured, skillLoaded, capErr := captureEngineTranscript(engine, dataDir, runtimeHome, innerTranscriptPath, skillName)
	if capErr != nil {
		fmt.Fprintf(os.Stderr, "eval-runner: capture transcript: %v\n", capErr)
		return
	}
	if captured {
		result.TranscriptPath = innerTranscriptPath
		result.SkillLoaded = skillLoaded
	}
}

const cleanRoomExecutionNote = "Clean-room evaluation note: Implement and verify all changes directly inside /workspace. " +
	"Do not run aerial-pr.sh, vanadis create_build, or git push; all other engineering invariants and skill-routing rules remain in effect."

func resolveEvalPrompt(shareDir string) string {
	base := strings.TrimSpace(shareDir)
	if base == "" {
		base = sterileShareMount
	}
	prompt := CanonicalEvalPrompt()
	if data, err := os.ReadFile(filepath.Join(base, evalPromptFilename)); err == nil {
		if trimmed := strings.TrimSpace(string(data)); trimmed != "" {
			prompt = trimmed
		}
	}
	return prompt + "\n\n" + cleanRoomExecutionNote
}

func resolveTrialTimeout(d time.Duration) (trialTimeout, poolTimeout time.Duration) {
	if d <= 0 {
		d = defaultTrialTimeout
	}
	if d > defaultAgyPrintTimeout {
		return d, d
	}
	return d, 0
}

// ClearHookGuardArtifacts removes hook-guard configurations written by Provisioner.SyncHooks
// so clean-room agent turns run without production hook-guard interference.
func ClearHookGuardArtifacts(homeDir, dataDir string) error {
	roots := []string{homeDir}
	if strings.TrimSpace(dataDir) != "" {
		for _, target := range []string{"discord", "voice", "ephemeral"} {
			roots = append(roots, filepath.Join(dataDir, "runtimes", target))
		}
	}

	for _, root := range roots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		for _, p := range []string{
			filepath.Join(root, ".gemini", "config", "hooks.json"),
			filepath.Join(root, ".codex", "hooks.json"),
			filepath.Join(root, ".claude", "settings.json"),
		} {
			if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
				return oops.In(errDomain).Errorf("remove hook file %s: %w", p, err)
			}
		}
		hooksScriptsDir := filepath.Join(root, ".gemini", "config", "hooks")
		if err := os.RemoveAll(hooksScriptsDir); err != nil {
			return oops.In(errDomain).Errorf("remove hook scripts %s: %w", hooksScriptsDir, err)
		}
		if err := stripMuseHooks(filepath.Join(root, ".config", "muse", "settings.json")); err != nil {
			return err
		}
	}
	return nil
}

func stripMuseHooks(settingsPath string) error {
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return oops.In(errDomain).Errorf("read muse settings %s: %w", settingsPath, err)
	}
	var parsed map[string]any
	if uErr := json.Unmarshal(data, &parsed); uErr != nil {
		return oops.In(errDomain).Errorf("unmarshal muse settings %s: %w", settingsPath, uErr)
	}
	delete(parsed, "hooks")
	updated, err := json.MarshalIndent(parsed, "", "  ")
	if err != nil {
		return oops.In(errDomain).Errorf("marshal muse settings %s: %w", settingsPath, err)
	}
	if err := os.WriteFile(settingsPath, updated, 0o644); err != nil {
		return oops.In(errDomain).Errorf("write muse settings %s: %w", settingsPath, err)
	}
	return nil
}

func discoverSyncedDiscordSkills(shareDir string) []string {
	base := strings.TrimSpace(shareDir)
	if base == "" {
		base = sterileShareMount
	}
	entries, err := os.ReadDir(filepath.Join(base, "aerial", ".agents", "skills", "discord"))
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if e.IsDir() {
			names = append(names, e.Name())
		}
	}
	slices.Sort(names)
	return names
}

func summarizeResponse(resp string) string {
	trimmed := strings.TrimSpace(resp)
	runes := []rune(trimmed)
	if len(runes) <= maxResponseSummaryRunes {
		return trimmed
	}
	return string(runes[:maxResponseSummaryRunes]) + "..."
}

func readTrialResult(path string) (TrialResult, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return TrialResult{}, err
	}
	var res TrialResult
	if err := json.Unmarshal(data, &res); err != nil {
		return TrialResult{}, err
	}
	return res, nil
}

func writeTrialResult(path string, res TrialResult) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return oops.In(errDomain).Errorf("create result dir: %w", err)
	}
	data, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return oops.In(errDomain).Errorf("marshal trial result: %w", err)
	}
	if err := os.WriteFile(path, append(data, '\n'), 0o644); err != nil {
		return oops.In(errDomain).Errorf("write trial result: %w", err)
	}
	return nil
}

func execBwrapCommand(ctx context.Context, bin string, args []string) (int, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	err := cmd.Run()
	if err == nil {
		return 0, nil
	}
	if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
		return exitErr.ExitCode(), err
	}
	return 1, err
}

var stackEndpointEnvKeys = map[string]struct{}{
	"DATABASE_URL":          {},
	"NATS_URL":              {},
	"RESTATE_INGRESS_URL":   {},
	"RESTATE_ADMIN_URL":     {},
	"RESTATE_ADVERTISE_URL": {},
	"RESTATE_PORT":          {},
	"HTTP_PORT":             {},
}

func buildInnerPoolEnv(engine string, environ []string) ([]string, []string) {
	allAuthKeys := make(map[string]struct{})
	for _, keys := range engineAuthEnvAllowlist {
		for _, k := range keys {
			allAuthKeys[k] = struct{}{}
		}
	}

	activeVals := make(map[string]string)
	activeSet := make(map[string]struct{})
	for _, k := range engineAuthEnvAllowlist[engine] {
		activeSet[k] = struct{}{}
	}
	for _, e := range environ {
		k, v, ok := strings.Cut(e, "=")
		if !ok {
			continue
		}
		upper := strings.ToUpper(strings.TrimSpace(k))
		if _, want := activeSet[upper]; want {
			activeVals[upper] = strings.TrimSpace(v)
		}
	}

	filtered := runner.FilterAgyBaseEnv(environ)
	baseEnv := make([]string, 0, len(filtered))
	for _, e := range filtered {
		if k, _, ok := strings.Cut(e, "="); ok {
			upper := strings.ToUpper(strings.TrimSpace(k))
			if _, skip := stackEndpointEnvKeys[upper]; skip {
				continue
			}
			if _, skip := allAuthKeys[upper]; skip {
				continue
			}
		}
		baseEnv = append(baseEnv, e)
	}

	return baseEnv, buildInnerExtraEnv(engine, activeVals)
}

func buildInnerExtraEnv(engine string, activeVals map[string]string) []string {
	var extraEnv []string
	rrsiClaudeTok := activeVals[claudeRRSIOAuthTokenEnv]
	if engine == config.EngineClaude && rrsiClaudeTok != "" {
		extraEnv = append(extraEnv, claudeOAuthTokenEnv+"="+rrsiClaudeTok)
	}
	for _, k := range engineAuthEnvAllowlist[engine] {
		if k == claudeRRSIOAuthTokenEnv {
			continue
		}
		if k == claudeOAuthTokenEnv && rrsiClaudeTok != "" {
			continue
		}
		v := activeVals[k]
		if v == "" {
			continue
		}
		if k == claudeOAuthTokenEnv && runner.IsClaudeCredentialsJSON(v) {
			continue
		}
		extraEnv = append(extraEnv, k+"="+v)
	}
	return extraEnv
}
