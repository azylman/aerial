package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
)

func TestSanitizeSlotScope(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "empty defaults", in: "", want: "default"},
		{name: "owner slash repo", in: "azylman/aerial", want: "azylman-aerial"},
		{name: "preserves allowed chars", in: "foo.bar_baz-123", want: "foo.bar_baz-123"},
		{name: "replaces spaces and symbols", in: "a b/c@d:e", want: "a-b-c-d-e"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := sanitizeSlotScope(tc.in); got != tc.want {
				t.Fatalf("sanitizeSlotScope(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestBuildRunnerEnv(t *testing.T) {
	t.Parallel()

	base := []string{
		"PATH=/usr/bin",
		"OPENAI_API_KEY=sk-secret",
		"GITHUB_PAT=ghp-secret",
		"RUNNER_ALLOW_RUNASROOT=1",
		"HOME=/root",
	}

	envMap := func(env []string) map[string]string {
		m := make(map[string]string, len(env))
		for _, e := range env {
			if k, v, ok := strings.Cut(e, "="); ok {
				m[k] = v
			}
		}
		return m
	}

	t.Run("roborev keeps GITHUB_PAT and strips OPENAI_API_KEY", func(t *testing.T) {
		t.Parallel()
		got := envMap(buildRunnerEnv(base, "self-hosted,roborev", 1000))
		if _, ok := got["OPENAI_API_KEY"]; ok {
			t.Fatalf("expected OPENAI_API_KEY to be stripped")
		}
		if got["GITHUB_PAT"] != "ghp-secret" {
			t.Fatalf("expected GITHUB_PAT to be kept for roborev, got %q", got["GITHUB_PAT"])
		}
	})

	t.Run("ci strips both OPENAI_API_KEY and GITHUB_PAT", func(t *testing.T) {
		t.Parallel()
		got := envMap(buildRunnerEnv(base, "self-hosted,ci", 1000))
		if _, ok := got["OPENAI_API_KEY"]; ok {
			t.Fatalf("expected OPENAI_API_KEY to be stripped")
		}
		if _, ok := got["GITHUB_PAT"]; ok {
			t.Fatalf("expected GITHUB_PAT to be stripped for ci")
		}
	})

	t.Run("deploy strips both OPENAI_API_KEY and GITHUB_PAT", func(t *testing.T) {
		t.Parallel()
		got := envMap(buildRunnerEnv(base, "self-hosted,deploy", 1000))
		if _, ok := got["OPENAI_API_KEY"]; ok {
			t.Fatalf("expected OPENAI_API_KEY to be stripped")
		}
		if _, ok := got["GITHUB_PAT"]; ok {
			t.Fatalf("expected GITHUB_PAT to be stripped for deploy")
		}
	})

	t.Run("root mode strips RUNNER_ALLOW_RUNASROOT and sets ubuntu home", func(t *testing.T) {
		t.Parallel()
		got := envMap(buildRunnerEnv(base, "self-hosted,ci", 0))
		if _, ok := got["RUNNER_ALLOW_RUNASROOT"]; ok {
			t.Fatalf("expected RUNNER_ALLOW_RUNASROOT to be stripped when euid=0")
		}
		if got["HOME"] != "/home/ubuntu" || got["USER"] != "ubuntu" || got["LOGNAME"] != "ubuntu" {
			t.Fatalf("expected ubuntu env vars, got HOME=%q USER=%q LOGNAME=%q", got["HOME"], got["USER"], got["LOGNAME"])
		}
	})
}

func TestAcquireBazelSlot(t *testing.T) {
	t.Parallel()

	t.Run("skips roborev runner", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		var out bytes.Buffer
		cfg := config{
			runnerLabels: "self-hosted,roborev",
			targetRepo:   "azylman/aerial",
			cacheRoot:    tmp,
			slotsRoot:    filepath.Join(tmp, "bazel-slots"),
			slotCount:    2,
			ubuntuHome:   filepath.Join(tmp, "home"),
			euid:         1000,
			stdout:       &out,
			stderr:       &out,
		}
		if slot := acquireBazelSlot(cfg); slot != nil {
			t.Fatalf("expected nil slot for roborev, got %+v", slot)
		}
	})

	t.Run("euid 0 attempts chown without failing", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		var out bytes.Buffer
		cfg := config{
			runnerLabels: "self-hosted,deploy",
			targetRepo:   "azylman/aerial",
			hostname:     "runner-root",
			cacheRoot:    tmp,
			slotsRoot:    filepath.Join(tmp, "bazel-slots"),
			slotCount:    1,
			ubuntuHome:   filepath.Join(tmp, "home"),
			euid:         0,
			stdout:       &out,
			stderr:       &out,
		}
		slot := acquireBazelSlot(cfg)
		if slot == nil {
			t.Fatalf("expected slot acquisition for euid=0")
		}
		defer slot.lockFile.Close()
	})

	t.Run("contention and all-slots-busy fallback", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		slotsRoot := filepath.Join(tmp, "bazel-slots")
		home1 := filepath.Join(tmp, "home1")
		home2 := filepath.Join(tmp, "home2")

		var out1, out2, out3 bytes.Buffer
		baseCfg := config{
			runnerLabels: "self-hosted,ci",
			targetRepo:   "azylman/aerial",
			hostname:     "runner-1",
			cacheRoot:    tmp,
			slotsRoot:    slotsRoot,
			slotCount:    2,
			ubuntuHome:   home1,
			euid:         1000,
			stdout:       &out1,
			stderr:       &out1,
		}

		slot1 := acquireBazelSlot(baseCfg)
		if slot1 == nil {
			t.Fatalf("expected slot1 to be acquired, output: %s", out1.String())
		}
		defer slot1.lockFile.Close()

		wantDir1 := filepath.Join(slotsRoot, "azylman-aerial", "slot-0")
		if slot1.dir != wantDir1 {
			t.Fatalf("slot1.dir = %q, want %q", slot1.dir, wantDir1)
		}

		rcBytes, err := os.ReadFile(filepath.Join(home1, ".bazelrc"))
		if err != nil {
			t.Fatalf("read .bazelrc: %v", err)
		}
		wantRC := "startup --output_base=" + wantDir1 + "\n"
		if string(rcBytes) != wantRC {
			t.Fatalf(".bazelrc = %q, want %q", string(rcBytes), wantRC)
		}

		cfg2 := baseCfg
		cfg2.hostname = "runner-2"
		cfg2.ubuntuHome = home2
		cfg2.stdout = &out2
		cfg2.stderr = &out2
		slot2 := acquireBazelSlot(cfg2)
		if slot2 == nil {
			t.Fatalf("expected slot2 to be acquired, output: %s", out2.String())
		}
		defer slot2.lockFile.Close()

		wantDir2 := filepath.Join(slotsRoot, "azylman-aerial", "slot-1")
		if slot2.dir != wantDir2 {
			t.Fatalf("slot2.dir = %q, want %q", slot2.dir, wantDir2)
		}

		cfg3 := baseCfg
		cfg3.stdout = &out3
		cfg3.stderr = &out3
		slot3 := acquireBazelSlot(cfg3)
		if slot3 != nil {
			slot3.lockFile.Close()
			t.Fatalf("expected nil slot when all slots busy, got %+v", slot3)
		}
		if !strings.Contains(out3.String(), "All 2 Bazel slots busy") {
			t.Fatalf("expected busy fallback log, got %q", out3.String())
		}
	})
}

func TestSlotLockCloexecNoLeakToChild(t *testing.T) {
	// Not parallel: concurrent exec.Command forks in other tests can briefly
	// hold O_CLOEXEC FDs between fork() and execve(), racing with the flock probe.

	tmp := t.TempDir()
	slotsRoot := filepath.Join(tmp, "bazel-slots")
	var out bytes.Buffer
	cfg := config{
		runnerLabels: "self-hosted,ci",
		targetRepo:   "azylman/aerial",
		hostname:     "runner-cloexec",
		cacheRoot:    tmp,
		slotsRoot:    slotsRoot,
		slotCount:    1,
		ubuntuHome:   filepath.Join(tmp, "home"),
		euid:         1000,
		stdout:       &out,
		stderr:       &out,
	}

	slot := acquireBazelSlot(cfg)
	if slot == nil {
		t.Fatalf("expected slot acquisition")
	}

	// Spawn a child process that stays alive while we close the lock file.
	child := exec.Command("sleep", "30")
	if err := child.Start(); err != nil {
		slot.lockFile.Close()
		t.Fatalf("start child: %v", err)
	}
	t.Cleanup(func() {
		if err := child.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) {
			t.Errorf("kill child: %v", err)
		}
		if err := child.Wait(); err != nil {
			// Killed process exits with signal error; ignore expected exit error.
			t.Logf("child exited: %v", err)
		}
	})

	// Close the parent's lock file. Because Go sets O_CLOEXEC, the child must not hold the flock.
	if err := slot.lockFile.Close(); err != nil {
		t.Fatalf("close lockFile: %v", err)
	}

	lockPath := filepath.Join(slotsRoot, "azylman-aerial", "slot-0.lock")
	probe, err := os.OpenFile(lockPath, os.O_RDWR, 0o644)
	if err != nil {
		t.Fatalf("open lockPath: %v", err)
	}
	defer probe.Close()

	if err := syscall.Flock(int(probe.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatalf("expected lock to be free after parent close (child leaked FD): %v", err)
	}
}

func TestReleaseBazelSlot(t *testing.T) {
	t.Parallel()

	t.Run("invokes bazel shutdown only when server.pid.txt exists and releases flock", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		slotsRoot := filepath.Join(tmp, "bazel-slots")
		marker := filepath.Join(tmp, "shutdown-args.txt")

		fakeBazel := filepath.Join(tmp, "fake-bazel")
		script := "#!/bin/sh\necho \"$@\" > " + marker + "\n"
		if err := os.WriteFile(fakeBazel, []byte(script), 0o755); err != nil {
			t.Fatalf("write fake bazel: %v", err)
		}

		var out bytes.Buffer
		cfg := config{
			runnerLabels: "self-hosted,ci",
			targetRepo:   "azylman/aerial",
			hostname:     "runner-release",
			cacheRoot:    tmp,
			slotsRoot:    slotsRoot,
			slotCount:    1,
			ubuntuHome:   filepath.Join(tmp, "home"),
			bazelBin:     fakeBazel,
			euid:         1000,
			baseEnv:      os.Environ(),
			stdout:       &out,
			stderr:       &out,
		}

		slot := acquireBazelSlot(cfg)
		if slot == nil {
			t.Fatalf("expected slot acquisition")
		}

		// Create server/server.pid.txt to trigger shutdown.
		serverDir := filepath.Join(slot.dir, "server")
		if err := os.MkdirAll(serverDir, 0o755); err != nil {
			t.Fatalf("mkdir serverDir: %v", err)
		}
		if err := os.WriteFile(filepath.Join(serverDir, "server.pid.txt"), []byte("12345\n"), 0o644); err != nil {
			t.Fatalf("write server.pid.txt: %v", err)
		}

		releaseBazelSlot(cfg, slot)

		gotArgs, err := os.ReadFile(marker)
		if err != nil {
			t.Fatalf("expected fake bazel to be invoked: %v", err)
		}
		wantArgs := "--output_base=" + slot.dir + " shutdown\n"
		if string(gotArgs) != wantArgs {
			t.Fatalf("bazel args = %q, want %q", string(gotArgs), wantArgs)
		}

		// Verify flock was released.
		lockPath := filepath.Join(slotsRoot, "azylman-aerial", "slot-0.lock")
		probe, err := os.OpenFile(lockPath, os.O_RDWR, 0o644)
		if err != nil {
			t.Fatalf("open lockPath: %v", err)
		}
		defer probe.Close()
		if err := syscall.Flock(int(probe.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			t.Fatalf("expected flock to be released: %v", err)
		}
	})

	t.Run("skips bazel shutdown when server.pid.txt is absent", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		slotsRoot := filepath.Join(tmp, "bazel-slots")
		marker := filepath.Join(tmp, "shutdown-args.txt")

		fakeBazel := filepath.Join(tmp, "fake-bazel")
		script := "#!/bin/sh\necho \"$@\" > " + marker + "\n"
		if err := os.WriteFile(fakeBazel, []byte(script), 0o755); err != nil {
			t.Fatalf("write fake bazel: %v", err)
		}

		var out bytes.Buffer
		cfg := config{
			runnerLabels: "self-hosted,ci",
			targetRepo:   "azylman/aerial",
			hostname:     "runner-no-pid",
			cacheRoot:    tmp,
			slotsRoot:    slotsRoot,
			slotCount:    1,
			ubuntuHome:   filepath.Join(tmp, "home"),
			bazelBin:     fakeBazel,
			euid:         1000,
			baseEnv:      os.Environ(),
			stdout:       &out,
			stderr:       &out,
		}

		slot := acquireBazelSlot(cfg)
		if slot == nil {
			t.Fatalf("expected slot acquisition")
		}

		releaseBazelSlot(cfg, slot)

		if _, err := os.Stat(marker); err == nil {
			t.Fatalf("expected fake bazel NOT to be invoked when server.pid.txt is absent")
		}
	})
}

func TestBuildCommandAndExecutable(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	rootCmd := buildCommand(ctx, 0, []string{"A=1"}, "/bin/echo", "hi")
	if filepath.Base(rootCmd.Path) != "setpriv" && rootCmd.Args[0] != "setpriv" {
		t.Fatalf("expected setpriv for euid=0, got %v", rootCmd.Args)
	}
	nonRootCmd := buildCommand(ctx, 1000, []string{"A=1"}, "/bin/echo", "hi")
	if nonRootCmd.Args[0] != "/bin/echo" {
		t.Fatalf("expected direct exec for euid=1000, got %v", nonRootCmd.Args)
	}

	tmp := t.TempDir()
	if isExecutable(tmp) {
		t.Fatalf("directory should not be executable")
	}
	if isExecutable(filepath.Join(tmp, "missing")) {
		t.Fatalf("missing file should not be executable")
	}
	nonExec := filepath.Join(tmp, "plain.txt")
	if err := os.WriteFile(nonExec, []byte("x"), 0o644); err != nil {
		t.Fatalf("write plain file: %v", err)
	}
	if isExecutable(nonExec) {
		t.Fatalf("0644 file should not be executable")
	}
}

func TestLoadConfigAndEnvOrDefault(t *testing.T) {
	t.Setenv("BAZEL_SLOT_COUNT", "7")
	t.Setenv("HOSTNAME", "test-host")
	t.Setenv("RUNNER_LABELS", "self-hosted,ci")
	t.Setenv("TARGET_REPO", "azylman/aerial")

	cfg := loadConfig()
	if cfg.slotCount != 7 || cfg.hostname != "test-host" || cfg.runnerLabels != "self-hosted,ci" || cfg.targetRepo != "azylman/aerial" {
		t.Fatalf("unexpected loadConfig: %+v", cfg)
	}

	t.Setenv("HOSTNAME", "")
	cfgDefaultHost := loadConfig()
	if cfgDefaultHost.hostname == "" {
		t.Fatalf("expected non-empty fallback hostname")
	}
}

func TestStopRoborevDaemon(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	marker := filepath.Join(tmp, "roborev.txt")
	fakeRoborev := filepath.Join(tmp, "roborev.real")
	script := "#!/bin/sh\necho \"$@|PAT=${GITHUB_PAT:-}|GH=${GH_TOKEN:-}|GHT=${GITHUB_TOKEN:-}\" > " + marker + "\n"
	if err := os.WriteFile(fakeRoborev, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake roborev: %v", err)
	}

	var out bytes.Buffer
	cfg := config{
		runnerLabels: "self-hosted,roborev",
		roborevBin:   fakeRoborev,
		euid:         1000,
		baseEnv: []string{
			"PATH=" + os.Getenv("PATH"),
			"GITHUB_PAT=secret1",
			"GH_TOKEN=secret2",
			"GITHUB_TOKEN=secret3",
		},
		stdout: &out,
		stderr: &out,
	}
	stopRoborevDaemon(cfg)

	got, err := os.ReadFile(marker)
	if err != nil {
		t.Fatalf("expected roborev daemon stop to run: %v", err)
	}
	if string(got) != "daemon stop|PAT=|GH=|GHT=\n" {
		t.Fatalf("unexpected roborev invocation: %q", string(got))
	}
}

func TestRunLifecycle(t *testing.T) {
	t.Parallel()

	t.Run("normal exit returns zero", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		runner := filepath.Join(tmp, "run.sh")
		if err := os.WriteFile(runner, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatalf("write runner: %v", err)
		}
		var out bytes.Buffer
		cfg := config{
			runnerLabels: "self-hosted,roborev",
			cacheRoot:    filepath.Join(tmp, "no-cache"),
			runnerCmd:    runner,
			workDir:      tmp,
			roborevBin:   filepath.Join(tmp, "no-roborev"),
			euid:         1000,
			baseEnv:      os.Environ(),
			stdout:       &out,
			stderr:       &out,
		}
		if code := run(cfg); code != 0 {
			t.Fatalf("run() = %d, want 0 (out: %s)", code, out.String())
		}
	})

	t.Run("non-zero exit propagates exit code", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		runner := filepath.Join(tmp, "run.sh")
		if err := os.WriteFile(runner, []byte("#!/bin/sh\nexit 42\n"), 0o755); err != nil {
			t.Fatalf("write runner: %v", err)
		}
		var out bytes.Buffer
		cfg := config{
			runnerLabels: "self-hosted,roborev",
			cacheRoot:    filepath.Join(tmp, "no-cache"),
			runnerCmd:    runner,
			workDir:      tmp,
			roborevBin:   filepath.Join(tmp, "no-roborev"),
			euid:         1000,
			baseEnv:      os.Environ(),
			stdout:       &out,
			stderr:       &out,
		}
		if code := run(cfg); code != 42 {
			t.Fatalf("run() = %d, want 42", code)
		}
	})

	t.Run("missing runner binary returns 1", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		var out bytes.Buffer
		cfg := config{
			runnerLabels: "self-hosted,roborev",
			cacheRoot:    filepath.Join(tmp, "no-cache"),
			runnerCmd:    filepath.Join(tmp, "does-not-exist"),
			workDir:      tmp,
			roborevBin:   filepath.Join(tmp, "no-roborev"),
			euid:         1000,
			baseEnv:      os.Environ(),
			stdout:       &out,
			stderr:       &out,
		}
		if code := run(cfg); code != 1 {
			t.Fatalf("run() = %d, want 1", code)
		}
	})
}

type syncBuffer struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	readyCh chan struct{}
	once    sync.Once
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	n, err := s.buf.Write(p)
	hasReady := s.readyCh != nil && strings.Contains(s.buf.String(), "READY")
	s.mu.Unlock()
	if hasReady {
		s.once.Do(func() { close(s.readyCh) })
	}
	return n, err
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

func TestRunWithSignalsForwardsSIGTERM(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	runner := filepath.Join(tmp, "run.sh")
	script := "#!/bin/sh\necho READY\nexec sleep 30\n"
	if err := os.WriteFile(runner, []byte(script), 0o755); err != nil {
		t.Fatalf("write runner: %v", err)
	}

	sigCh := make(chan os.Signal, 1)
	readyCh := make(chan struct{})
	out := syncBuffer{readyCh: readyCh}
	cfg := config{
		runnerLabels: "self-hosted,roborev",
		cacheRoot:    filepath.Join(tmp, "no-cache"),
		runnerCmd:    runner,
		workDir:      tmp,
		roborevBin:   filepath.Join(tmp, "no-roborev"),
		euid:         1000,
		baseEnv:      os.Environ(),
		stdout:       &out,
		stderr:       &out,
	}

	done := make(chan int, 1)
	go func() {
		done <- runWithSignals(cfg, sigCh)
	}()

	<-readyCh
	sigCh <- syscall.SIGTERM

	if code := <-done; code != 0 {
		t.Fatalf("runWithSignals() = %d, want 0 (out: %s)", code, out.String())
	}
	if !strings.Contains(out.String(), "Caught signal, stopping runner...") {
		t.Fatalf("expected signal log, got %q", out.String())
	}
}
