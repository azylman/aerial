package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	defaultBwrapPath   = "/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin"
	bwrapHomeDir       = "/tmp/eval-home"
	bwrapGoPath        = "/tmp/go"
	bwrapGoModCache    = "/tmp/go/pkg/mod"
	bwrapGoCache       = "/tmp/gocache"
	bwrapHostModCache  = "/run/host-gomodcache"
	bwrapTmpfsFlag     = "--tmpfs"
	bwrapROBindTryFlag = "--ro-bind-try"
	sterileShareMount  = "/share"
	bwrapSelfBinPath   = "/run/eval-runner"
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

func isMaskedRoot(p string) bool {
	return slices.Contains(maskedPrefixes, filepath.Clean(p))
}

func isUnderMaskedSubpath(p string) bool {
	clean := filepath.Clean(p)
	for _, prefix := range maskedPrefixes {
		if strings.HasPrefix(clean, prefix+"/") {
			return true
		}
	}
	return false
}

var engineAuthEnvAllowlist = map[string][]string{
	"agy":    {"GEMINI_API_KEY", "ANTIGRAVITY_API_KEY", "GOOGLE_GENAI_API_KEY"},
	"claude": {"CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY"},
	"codex":  {"OPENAI_API_KEY", "CODEX_API_KEY"},
	"muse":   {"MUSE_API_KEY"},
}

var toolchainEnvAllowlist = []string{
	"GOTOOLCHAIN",
	"SSL_CERT_FILE",
	"SSL_CERT_DIR",
}

// BuildBwrapArgs constructs bubblewrap arguments that mask host state, bind the sterile share
// and workspace directories, selectively mount at most the active engine auth file, and clear
// inherited environment variables.
func BuildBwrapArgs(paths SterilePaths, cfg TrialConfig, selfBin string, innerArgs []string) ([]string, error) {
	if strings.TrimSpace(paths.ShareDir) == "" {
		return nil, errors.New("sterile share directory is required")
	}
	if strings.TrimSpace(paths.WorkspaceDir) == "" {
		return nil, errors.New("sterile workspace directory is required")
	}
	if strings.TrimSpace(selfBin) == "" {
		return nil, errors.New("self binary path is required")
	}
	engine := strings.ToLower(strings.TrimSpace(cfg.Engine))
	if !validEngines[engine] {
		return nil, errors.New("valid engine is required")
	}

	args := []string{
		"--unshare-pid",
		"--die-with-parent",
		"--new-session",
		bwrapTmpfsFlag, "/",
		bwrapROBindTryFlag, "/usr", "/usr",
		bwrapROBindTryFlag, "/bin", "/bin",
		bwrapROBindTryFlag, "/sbin", "/sbin",
		bwrapROBindTryFlag, "/lib", "/lib",
		bwrapROBindTryFlag, "/lib64", "/lib64",
		bwrapROBindTryFlag, "/etc", "/etc",
		bwrapROBindTryFlag, "/opt", "/opt",
		bwrapROBindTryFlag, "/nix", "/nix",
		bwrapROBindTryFlag, "/var/lib", "/var/lib",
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
	}

	if authPath := strings.TrimSpace(cfg.AuthFilePath); authPath != "" {
		args = append(args, "--ro-bind", authPath, authPath)
	}
	args = append(args, "--ro-bind", selfBin, bwrapSelfBinPath)

	pathVal := strings.TrimSpace(os.Getenv("PATH"))
	if pathVal == "" {
		pathVal = defaultBwrapPath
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

	if hostModCache := strings.TrimSpace(os.Getenv("GOMODCACHE")); hostModCache != "" && !isMaskedRoot(hostModCache) {
		cleanMod := filepath.Clean(hostModCache)
		args = append(args,
			"--ro-bind", cleanMod, bwrapHostModCache,
			"--setenv", "GOPROXY", "file://"+bwrapHostModCache+"/cache/download,https://proxy.golang.org,direct",
		)
	}

	for _, key := range toolchainEnvAllowlist {
		if val := strings.TrimSpace(os.Getenv(key)); val != "" {
			if key != "GOTOOLCHAIN" && isUnderMaskedSubpath(val) {
				cleanVal := filepath.Clean(val)
				args = append(args, "--ro-bind", cleanVal, cleanVal)
			}
			args = append(args, "--setenv", key, val)
		}
	}
	for _, key := range engineAuthEnvAllowlist[engine] {
		if val := strings.TrimSpace(os.Getenv(key)); val != "" {
			args = append(args, "--setenv", key, val)
		}
	}

	args = append(args, "--", bwrapSelfBinPath)
	args = append(args, innerArgs...)
	return args, nil
}
