package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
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
	defaultBazelBin     = "/usr/local/bin/bazel-real"
	defaultRoborevBin   = "/usr/local/bin/roborev.real"
	ubuntuUID           = 1000
	ubuntuGID           = 1000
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
	euid         int
	baseEnv      []string
	stdout       io.Writer
	stderr       io.Writer
}

type bazelSlot struct {
	dir      string
	lockFile *os.File
}

func loadConfig() config {
	slotCount := defaultSlotCount
	if raw := os.Getenv("BAZEL_SLOT_COUNT"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			slotCount = n
		}
	}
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
		slotsRoot:    envOrDefault("BAZEL_SLOTS_ROOT", defaultSlotsRoot),
		slotCount:    slotCount,
		ubuntuHome:   envOrDefault("UBUNTU_HOME", defaultUbuntuHome),
		runnerCmd:    envOrDefault("RUNNER_CMD", defaultRunnerCmd),
		workDir:      defaultWorkDir,
		bazelBin:     envOrDefault("BAZEL_BIN", defaultBazelBin),
		roborevBin:   defaultRoborevBin,
		euid:         os.Geteuid(),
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

func chownUbuntuBestEffort(path string) {
	ignoreErr(os.Lchown(path, ubuntuUID, ubuntuGID))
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

func setEnvVars(env []string, overrides map[string]string) []string {
	keys := make([]string, 0, len(overrides))
	for k := range overrides {
		keys = append(keys, k)
	}
	out := filterEnv(env, keys...)
	for k, v := range overrides {
		out = append(out, k+"="+v)
	}
	return out
}

func buildRunnerEnv(baseEnv []string, labels string, euid int) []string {
	strip := []string{"OPENAI_API_KEY"}
	if isCIOrDeploy(labels) {
		strip = append(strip, "GITHUB_PAT")
	}
	if euid == 0 {
		strip = append(strip, "RUNNER_ALLOW_RUNASROOT")
	}
	env := filterEnv(baseEnv, strip...)
	if euid == 0 {
		env = setEnvVars(env, map[string]string{
			"HOME":    defaultUbuntuHome,
			"USER":    "ubuntu",
			"LOGNAME": "ubuntu",
		})
	}
	return env
}

func buildCommand(ctx context.Context, euid int, env []string, name string, args ...string) *exec.Cmd {
	if euid == 0 {
		fullArgs := make([]string, 0, 4+len(args))
		fullArgs = append(fullArgs, "--reuid=ubuntu", "--regid=ubuntu", "--init-groups", name)
		fullArgs = append(fullArgs, args...)
		cmd := exec.CommandContext(ctx, "setpriv", fullArgs...)
		cmd.Env = env
		return cmd
	}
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

	scope := sanitizeSlotScope(cfg.targetRepo)
	root := filepath.Join(cfg.slotsRoot, scope)
	if err := os.MkdirAll(root, 0o755); err != nil {
		logf(cfg.stderr, "Failed to create Bazel slots dir %s: %v\n", root, err)
		return nil
	}
	if cfg.euid == 0 {
		chownUbuntuBestEffort(cfg.slotsRoot)
		chownUbuntuBestEffort(root)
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

		if cfg.euid == 0 {
			chownUbuntuBestEffort(slotDir)
			chownUbuntuBestEffort(bazelrcPath)
		}

		logf(cfg.stdout, "Acquired warm Bazel slot: %s\n", slotDir)
		return &bazelSlot{dir: slotDir, lockFile: f}
	}

	logf(cfg.stdout, "All %d Bazel slots busy for %s; falling back to ephemeral output_base\n", cfg.slotCount, scope)
	return nil
}

func isExecutable(path string) bool {
	fi, err := os.Stat(path)
	if err != nil || fi.IsDir() {
		return false
	}
	return fi.Mode()&0o111 != 0
}

func releaseBazelSlot(cfg config, slot *bazelSlot) {
	if slot == nil {
		return
	}
	pidFile := filepath.Join(slot.dir, "server", "server.pid.txt")
	if _, err := os.Stat(pidFile); err == nil && isExecutable(cfg.bazelBin) {
		ctx, cancel := context.WithTimeout(context.Background(), bazelShutdownTTL)
		env := buildRunnerEnv(cfg.baseEnv, cfg.runnerLabels, cfg.euid)
		cmd := buildCommand(ctx, cfg.euid, env, cfg.bazelBin, "--output_base="+slot.dir, "shutdown")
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
	env := buildRunnerEnv(cfg.baseEnv, cfg.runnerLabels, cfg.euid)
	env = filterEnv(env, "GITHUB_PAT", "GH_TOKEN", "GITHUB_TOKEN")
	cmd := buildCommand(context.Background(), cfg.euid, env, cfg.roborevBin, "daemon", "stop")
	ignoreErr(cmd.Run())
}

func launchRunner(cfg config) (*exec.Cmd, error) {
	env := buildRunnerEnv(cfg.baseEnv, cfg.runnerLabels, cfg.euid)
	cmd := buildCommand(context.Background(), cfg.euid, env, cfg.runnerCmd)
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
