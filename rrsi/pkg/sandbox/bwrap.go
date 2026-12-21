package sandbox

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/samber/oops"

	"github.com/azylman/aerial/services/eri/pkg/runner"
)

const (
	harnessBinDir           = "/opt/harness/bin"
	rustCargoBinDir         = "/opt/rust/cargo/bin"
	npmGlobalBinDir         = "/opt/npm-global/bin"
	defaultBwrapPath        = harnessBinDir + ":" + rustCargoBinDir + ":/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin:" + npmGlobalBinDir
	bwrapHomeDir            = "/tmp/eval-home"
	bwrapGoPath             = "/tmp/go"
	bwrapGoModCache         = "/tmp/go/pkg/mod"
	bwrapGoCache            = "/tmp/gocache"
	bwrapHostModCache       = "/run/host-gomodcache"
	bwrapTmpfsFlag          = "--tmpfs"
	bwrapROBindTryFlag      = "--ro-bind-try"
	sterileShareMount       = "/share"
	bwrapSelfBinPath        = "/run/eval-runner"
	bwrapCodexAuthDir       = "/data/codex"
	claudeOAuthTokenEnv     = "CLAUDE_CODE_OAUTH_TOKEN"
	claudeRRSIOAuthTokenEnv = "CLAUDE_RRSI_OAUTH_TOKEN"
)

var maskedPrefixes = []string{
	"/app",
	"/share",
	"/secrets",
	"/local",
	"/tmp",
	"/data",
	"/var/run/secrets",
}

var systemROBindPrefixes = []string{
	"/usr",
	"/bin",
	"/sbin",
	"/lib",
	"/lib64",
	"/etc",
	"/opt",
	"/opt/harness",
	"/opt/rust",
	"/nix",
	"/var/lib",
}

func isMaskedRoot(p string) bool {
	return slices.Contains(maskedPrefixes, filepath.Clean(p))
}

func isCoveredBySystemBind(p string) bool {
	clean := filepath.Clean(p)
	for _, prefix := range systemROBindPrefixes {
		if clean == prefix || strings.HasPrefix(clean, prefix+"/") {
			return true
		}
	}
	return false
}

var engineAuthEnvAllowlist = map[string][]string{
	"agy":       {"GEMINI_API_KEY", "ANTIGRAVITY_API_KEY", "GOOGLE_GENAI_API_KEY"},
	"claude":    {claudeOAuthTokenEnv, claudeRRSIOAuthTokenEnv, "ANTHROPIC_API_KEY"},
	engineCodex: {"OPENAI_API_KEY", "CODEX_API_KEY"},
	"muse":      {"MUSE_API_KEY"},
}

var toolchainEnvAllowlist = []string{
	"GOTOOLCHAIN",
	"SSL_CERT_FILE",
	"SSL_CERT_DIR",
}

func validateBwrapInputs(paths SterilePaths, cfg TrialConfig, selfBin string) (string, error) {
	if strings.TrimSpace(paths.ShareDir) == "" {
		return "", oops.In(errDomain).New("sterile share directory is required")
	}
	if strings.TrimSpace(paths.WorkspaceDir) == "" {
		return "", oops.In(errDomain).New("sterile workspace directory is required")
	}
	if strings.TrimSpace(selfBin) == "" {
		return "", oops.In(errDomain).New("self binary path is required")
	}
	engine := strings.ToLower(strings.TrimSpace(cfg.Engine))
	if !validEngines[engine] {
		return "", oops.In(errDomain).New("valid engine is required")
	}
	if err := validateAuthConfig(engine, cfg.AuthFilePath, cfg.AuthRWDir); err != nil {
		return "", err
	}
	return engine, nil
}

// BuildBwrapArgs constructs bubblewrap arguments that mask host state, bind the sterile share
// and workspace directories, selectively mount at most the active engine auth file, and clear
// inherited environment variables.
func BuildBwrapArgs(paths SterilePaths, cfg TrialConfig, selfBin string, innerArgs []string) ([]string, error) {
	engine, err := validateBwrapInputs(paths, cfg, selfBin)
	if err != nil {
		return nil, err
	}

	args := []string{
		"--unshare-pid",
		"--die-with-parent",
		"--new-session",
		bwrapTmpfsFlag, "/",
	}
	for _, dir := range systemROBindPrefixes {
		args = append(args, bwrapROBindTryFlag, dir, dir)
	}
	args = append(args,
		"--dev", "/dev",
		"--proc", "/proc",
		bwrapTmpfsFlag, "/run",
		bwrapROBindTryFlag, "/run/systemd/resolve", "/run/systemd/resolve",
		bwrapTmpfsFlag, "/app",
		bwrapTmpfsFlag, sterileShareMount,
		bwrapTmpfsFlag, "/secrets",
		bwrapTmpfsFlag, "/local",
		bwrapTmpfsFlag, "/tmp",
		bwrapTmpfsFlag, "/data",
		bwrapTmpfsFlag, "/var/run/secrets",
		"--bind", paths.ShareDir, sterileShareMount,
		"--bind", paths.WorkspaceDir, "/workspace",
		"--chdir", "/workspace",
	)

	if authPath := strings.TrimSpace(cfg.AuthFilePath); authPath != "" {
		args = append(args, "--ro-bind", authPath, authPath)
	}
	if authRWDir := strings.TrimSpace(cfg.AuthRWDir); authRWDir != "" {
		args = append(args, "--bind", filepath.Clean(authRWDir), bwrapCodexAuthDir)
	}
	args = append(args, "--ro-bind", selfBin, bwrapSelfBinPath)

	pathVal := strings.TrimSpace(os.Getenv("PATH"))
	if pathVal == "" {
		pathVal = defaultBwrapPath
	} else {
		pathEntries := filepath.SplitList(pathVal)
		for _, requiredDir := range []string{harnessBinDir, rustCargoBinDir, npmGlobalBinDir} {
			if !slices.Contains(pathEntries, requiredDir) {
				pathEntries = append(pathEntries, requiredDir)
			}
		}
		pathVal = strings.Join(pathEntries, string(os.PathListSeparator))
	}

	args = append(args,
		"--clearenv",
		"--setenv", "PATH", pathVal,
		"--setenv", "HOME", bwrapHomeDir,
		"--setenv", "GOPATH", bwrapGoPath,
		"--setenv", "GOMODCACHE", bwrapGoModCache,
		"--setenv", "GOCACHE", bwrapGoCache,
		"--setenv", "TERM", "xterm-256color",
	)

	args = appendBwrapEnv(args, engine)

	args = append(args, "--", bwrapSelfBinPath)
	args = append(args, innerArgs...)
	return args, nil
}

func appendBwrapEnv(args []string, engine string) []string {
	if hostModCache := strings.TrimSpace(os.Getenv("GOMODCACHE")); hostModCache != "" && !isMaskedRoot(hostModCache) {
		cleanMod := filepath.Clean(hostModCache)
		if info, err := os.Stat(cleanMod); err == nil && info.IsDir() {
			args = append(args,
				"--ro-bind", cleanMod, bwrapHostModCache,
				"--setenv", "GOPROXY", "file://"+bwrapHostModCache+"/cache/download,https://proxy.golang.org,direct",
			)
		}
	}

	for _, key := range []string{"RUSTUP_HOME", "CARGO_HOME"} {
		if val := strings.TrimSpace(os.Getenv(key)); val != "" {
			args = append(args, "--setenv", key, val)
		}
	}
	for _, key := range toolchainEnvAllowlist {
		if val := strings.TrimSpace(os.Getenv(key)); val != "" {
			if key != "GOTOOLCHAIN" {
				cleanVal := filepath.Clean(val)
				if cleanVal != "/" && !isMaskedRoot(cleanVal) && !isCoveredBySystemBind(cleanVal) {
					args = append(args, "--ro-bind", cleanVal, cleanVal)
				}
			}
			args = append(args, "--setenv", key, val)
		}
	}
	for _, key := range engineAuthEnvAllowlist[engine] {
		if val := strings.TrimSpace(os.Getenv(key)); val != "" {
			// Never pass production's rotating OAuth refresh token into an ephemeral sandbox.
			if key == claudeOAuthTokenEnv && runner.IsClaudeCredentialsJSON(val) {
				continue
			}
			args = append(args, "--setenv", key, val)
		}
	}
	return args
}
