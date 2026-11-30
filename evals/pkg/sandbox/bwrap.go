package sandbox

import (
	"errors"
	"os"
	"strings"
)

const (
	defaultBwrapPath  = "/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin"
	bwrapHomeDir      = "/tmp/eval-home"
	bwrapGoPath       = "/tmp/go"
	bwrapGoCache      = "/tmp/gocache"
	bwrapTmpfsFlag    = "--tmpfs"
	sterileShareMount = "/share"
	bwrapSelfBinPath  = "/run/eval-runner"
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

func isUnderMaskedPrefix(p string) bool {
	for _, prefix := range maskedPrefixes {
		if p == prefix || strings.HasPrefix(p, prefix+"/") {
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
	"GOMODCACHE",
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
		"--ro-bind", "/", "/",
		"--dev", "/dev",
		"--proc", "/proc",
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
		"--setenv", "GOCACHE", bwrapGoCache,
		"--setenv", "TERM", "xterm-256color",
	)

	for _, key := range toolchainEnvAllowlist {
		if val := strings.TrimSpace(os.Getenv(key)); val != "" {
			if key != "GOTOOLCHAIN" && isUnderMaskedPrefix(val) {
				args = append(args, "--ro-bind", val, val)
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
