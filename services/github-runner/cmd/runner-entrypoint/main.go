package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	defaultRunnerLabels = "self-hosted,roborev"
	defaultCacheRoot    = "/cache"
	defaultSlotsRoot    = "/cache/bazel-slots"
	defaultSlotCount    = 14
	defaultUbuntuHome   = "/home/ubuntu"
	defaultRunnerCmd    = "./run.sh"
	defaultWorkDir      = "/actions-runner"
	defaultBlazeBin     = "/usr/local/bin/blaze"
	defaultBazelBin     = "/usr/local/bin/bazel-real"
	defaultRoborevBin   = "/usr/local/bin/roborev.real"
	defaultAgyAuthSrc   = "/local/auth/antigravity-oauth-token"
	bazelShutdownTTL    = 10 * time.Second
)

type config struct {
	runnerLabels string
	targetRepo   string
	hostname     string
	cacheRoot    string
	slotsRoot    string
	slotCount    int
	ubuntuHome   string
	runnerCmd    string
	workDir      string
	bazelBin     string
	roborevBin   string
	agyAuthSrc   string
	baseEnv      []string
	stdout       io.Writer
	stderr       io.Writer
}

type bazelSlot struct {
	dir      string
	lockFile *os.File
}

func loadConfig() config {
	hostname := os.Getenv("HOSTNAME")
	if hostname == "" {
		if h, err := os.Hostname(); err == nil && h != "" {
			hostname = h
		} else {
			hostname = "unknown"
		}
	}
	return config{
		runnerLabels: envOrDefault("RUNNER_LABELS", defaultRunnerLabels),
		targetRepo:   envOrDefault("TARGET_REPO", "default"),
		hostname:     hostname,
		cacheRoot:    defaultCacheRoot,
		slotsRoot:    defaultSlotsRoot,
		slotCount:    defaultSlotCount,
		ubuntuHome:   defaultUbuntuHome,
		runnerCmd:    defaultRunnerCmd,
		workDir:      defaultWorkDir,
		bazelBin:     resolveBazelBin(defaultBlazeBin, defaultBazelBin),
		roborevBin:   defaultRoborevBin,
		agyAuthSrc:   defaultAgyAuthSrc,
		baseEnv:      os.Environ(),
		stdout:       os.Stdout,
		stderr:       os.Stderr,
	}
}

func envOrDefault(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func ignoreErr(err error) {
	_ = err
}

func logf(w io.Writer, format string, args ...any) {
	_, err := fmt.Fprintf(w, format, args...)
	ignoreErr(err)
}

func hasLabel(labels, target string) bool {
	for part := range strings.SplitSeq(labels, ",") {
		if strings.TrimSpace(part) == target {
			return true
		}
	}
	return false
}

func isCIOrDeploy(labels string) bool {
	return hasLabel(labels, "ci") || hasLabel(labels, "deploy")
}

func sanitizeSlotScope(raw string) string {
	if raw == "" {
		return "default"
	}
	var b strings.Builder
	b.Grow(len(raw))
	for i := range len(raw) {
		c := raw[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if isAlphaNum || c == '.' || c == '_' || c == '-' {
			b.WriteByte(c)
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

func bazelSlotScope(targetRepo, runnerLabels string) string {
	scope := sanitizeSlotScope(targetRepo)
	if hasLabel(runnerLabels, "deploy") {
		return scope + "-deploy"
	}
	return scope
}

func filterEnv(env []string, stripKeys ...string) []string {
	strip := make(map[string]struct{}, len(stripKeys))
	for _, k := range stripKeys {
		strip[k] = struct{}{}
	}
	out := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if _, drop := strip[key]; drop {
			continue
		}
		out = append(out, entry)
	}
	return out
}

func buildRunnerEnv(baseEnv []string, labels string) []string {
	strip := []string{"OPENAI_API_KEY"}
	if isCIOrDeploy(labels) {
		strip = append(strip, "GITHUB_PAT")
	}
	return filterEnv(baseEnv, strip...)
}

func buildCommand(ctx context.Context, env []string, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = env
	return cmd
}

func writeLockOwner(f *os.File, hostname string) {
	ignoreErr(f.Truncate(0))
	_, err := f.Seek(0, 0)
	ignoreErr(err)
	logf(f, "%s\n", hostname)
}

func acquireBazelSlot(cfg config) *bazelSlot {
	if !isCIOrDeploy(cfg.runnerLabels) {
		return nil
	}
	fi, err := os.Stat(cfg.cacheRoot)
	if err != nil || !fi.IsDir() {
		return nil
	}

	scope := bazelSlotScope(cfg.targetRepo, cfg.runnerLabels)
	root := filepath.Join(cfg.slotsRoot, scope)
	if err := os.MkdirAll(root, 0o755); err != nil {
		logf(cfg.stderr, "Failed to create Bazel slots dir %s: %v\n", root, err)
		return nil
	}

	for i := range cfg.slotCount {
		lockPath := filepath.Join(root, fmt.Sprintf("slot-%d.lock", i))
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
		if err != nil {
			continue
		}
		if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			ignoreErr(f.Close())
			continue
		}

		writeLockOwner(f, cfg.hostname)

		slotDir := filepath.Join(root, fmt.Sprintf("slot-%d", i))
		ignoreErr(os.MkdirAll(slotDir, 0o755))
		ignoreErr(os.MkdirAll(cfg.ubuntuHome, 0o755))

		bazelrcPath := filepath.Join(cfg.ubuntuHome, ".bazelrc")
		ignoreErr(os.WriteFile(bazelrcPath, []byte(fmt.Sprintf("startup --output_base=%s\n", slotDir)), 0o644))

		logf(cfg.stdout, "Acquired warm Bazel slot: %s\n", slotDir)
		return &bazelSlot{dir: slotDir, lockFile: f}
	}

	logf(cfg.stdout, "All %d Bazel slots busy for %s; falling back to ephemeral output_base\n", cfg.slotCount, scope)
	return nil
}

func resolveBazelBin(blazeBin, fallbackBin string) string {
	if isExecutable(blazeBin) {
		return blazeBin
	}
	return fallbackBin
}

func isExecutable(path string) bool {
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() {
		return false
	}
	return fi.Mode()&0o111 != 0
}

func hasEnvKey(env []string, key string) bool {
	prefix := key + "="
	for _, entry := range env {
		if strings.HasPrefix(entry, prefix) {
			return true
		}
	}
	return false
}

func releaseBazelSlot(cfg config, slot *bazelSlot) {
	if slot == nil {
		return
	}
	// Blaze (amd64) runs in daemon mode with server.pid.txt (matching legacy Java Bazel on
	// arm64); default BLAZE_SERVER_MODE=daemon when unset so shutdown targets the persistent
	// server and flushes caches before releasing the slot flock.
	pidFile := filepath.Join(slot.dir, "server", "server.pid.txt")
	if _, err := os.Stat(pidFile); err == nil && isExecutable(cfg.bazelBin) {
		ctx, cancel := context.WithTimeout(context.Background(), bazelShutdownTTL)
		env := buildRunnerEnv(cfg.baseEnv, cfg.runnerLabels)
		if !hasEnvKey(env, "BLAZE_SERVER_MODE") {
			env = append(env, "BLAZE_SERVER_MODE=daemon")
		}
		cmd := buildCommand(ctx, env, cfg.bazelBin, "--output_base="+slot.dir, "shutdown")
		ignoreErr(cmd.Run())
		cancel()
	}
	if slot.lockFile != nil {
		ignoreErr(slot.lockFile.Close())
		slot.lockFile = nil
	}
}

func stopRoborevDaemon(cfg config) {
	if !hasLabel(cfg.runnerLabels, "roborev") || !isExecutable(cfg.roborevBin) {
		return
	}
	env := buildRunnerEnv(cfg.baseEnv, cfg.runnerLabels)
	env = filterEnv(env, "GITHUB_PAT", "GH_TOKEN", "GITHUB_TOKEN")
	cmd := buildCommand(context.Background(), env, cfg.roborevBin, "daemon", "stop")
	ignoreErr(cmd.Run())
}

func newUUIDv4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func formatJetskiState(installID string) string {
	return fmt.Sprintf(`post_onboarding:  {
  completed_steps:  POST_ONBOARDING_STEP_TYPE_MANAGER_WELCOME
  completed_steps:  POST_ONBOARDING_STEP_TYPE_USAGE_MODE
  completed_steps:  POST_ONBOARDING_STEP_TYPE_AGENT_CONFIGURATION
  completed_steps:  POST_ONBOARDING_STEP_TYPE_ADD_WORKSPACE
}
installation_uuid:  %q
migrations:  {
  key:  3
  value:  MIGRATION_STATUS_COMPLETED
}
migrations:  {
  key:  4
  value:  MIGRATION_STATUS_COMPLETED
}
migrations:  {
  key:  5
  value:  MIGRATION_STATUS_COMPLETED
}
`, installID)
}

func fileMissingOrEmpty(path string) bool {
	data, err := os.ReadFile(path)
	return err != nil || len(bytes.TrimSpace(data)) == 0
}

func seedAntigravityAuth(cfg config) {
	if !hasLabel(cfg.runnerLabels, "roborev") || cfg.agyAuthSrc == "" {
		return
	}
	srcData, err := os.ReadFile(cfg.agyAuthSrc)
	if err != nil || len(bytes.TrimSpace(srcData)) == 0 {
		return
	}
	configDir := filepath.Join(cfg.ubuntuHome, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		logf(cfg.stderr, "Warning: failed to create antigravity config dir %s: %v\n", configDir, err)
		return
	}
	tokenPath := filepath.Join(configDir, "antigravity-oauth-token")
	if err := os.WriteFile(tokenPath, srcData, 0o600); err != nil {
		logf(cfg.stderr, "Warning: failed to seed %s: %v\n", tokenPath, err)
		return
	}
	installIDPath := filepath.Join(configDir, "installation_id")
	var installID string
	if existing, err := os.ReadFile(installIDPath); err == nil && len(bytes.TrimSpace(existing)) > 0 {
		installID = string(bytes.TrimSpace(existing))
	} else {
		installID = newUUIDv4()
		if err := os.WriteFile(installIDPath, []byte(installID+"\n"), 0o600); err != nil {
			logf(cfg.stderr, "Warning: failed to write %s: %v\n", installIDPath, err)
			return
		}
	}
	jetskiPath := filepath.Join(configDir, "jetski_state.pbtxt")
	if fileMissingOrEmpty(jetskiPath) {
		if err := os.WriteFile(jetskiPath, []byte(formatJetskiState(installID)), 0o600); err != nil {
			logf(cfg.stderr, "Warning: failed to write %s: %v\n", jetskiPath, err)
		}
	}
}

func launchRunner(cfg config) (*exec.Cmd, error) {
	env := buildRunnerEnv(cfg.baseEnv, cfg.runnerLabels)
	cmd := buildCommand(context.Background(), env, cfg.runnerCmd)
	cmd.Dir = cfg.workDir
	cmd.Stdin = os.Stdin
	cmd.Stdout = cfg.stdout
	cmd.Stderr = cfg.stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd, nil
}

func run(cfg config) int {
	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(sigCh)
	return runWithSignals(cfg, sigCh)
}

func runWithSignals(cfg config, sigCh <-chan os.Signal) int {
	slot := acquireBazelSlot(cfg)
	seedAntigravityAuth(cfg)

	var cleanupOnce sync.Once
	cleanup := func() {
		cleanupOnce.Do(func() {
			stopRoborevDaemon(cfg)
			releaseBazelSlot(cfg, slot)
		})
	}
	defer cleanup()

	logf(cfg.stdout, "Starting runner...\n")
	cmd, err := launchRunner(cfg)
	if err != nil {
		logf(cfg.stderr, "Failed to start runner: %v\n", err)
		return 1
	}

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
	}()

	select {
	case <-sigCh:
		logf(cfg.stdout, "Caught signal, stopping runner...\n")
		if cmd.Process != nil {
			ignoreErr(cmd.Process.Signal(syscall.SIGTERM))
		}
		ignoreErr(<-waitCh)
		cleanup()
		return 0
	case err := <-waitCh:
		cleanup()
		if err == nil {
			return 0
		}
		if exitErr, ok := errors.AsType[*exec.ExitError](err); ok {
			return exitErr.ExitCode()
		}
		return 1
	}
}

func main() {
	os.Exit(run(loadConfig()))
}
