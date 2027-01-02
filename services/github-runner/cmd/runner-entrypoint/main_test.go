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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
			require.Equal(t, tc.want, sanitizeSlotScope(tc.in), "sanitizeSlotScope(%q)", tc.in)
		})
	}
}

func TestBazelSlotScope(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		repo   string
		labels string
		want   string
	}{
		{name: "ci runner uses base scope", repo: "azylman/aerial", labels: "self-hosted,ci", want: "azylman-aerial"},
		{name: "deploy runner appends deploy suffix", repo: "azylman/aerial", labels: "self-hosted,deploy", want: "azylman-aerial-deploy"},
		{name: "deploy label with spaces", repo: "azylman/aerial", labels: "self-hosted, deploy", want: "azylman-aerial-deploy"},
		{name: "empty repo defaults with deploy suffix", repo: "", labels: "self-hosted,deploy", want: "default-deploy"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, bazelSlotScope(tc.repo, tc.labels), "bazelSlotScope(%q, %q)", tc.repo, tc.labels)
		})
	}
}

func TestBuildRunnerEnv(t *testing.T) {
	t.Parallel()

	base := []string{
		"PATH=/usr/bin",
		"OPENAI_API_KEY=sk-secret",
		"GITHUB_PAT=ghp-secret",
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
		got := envMap(buildRunnerEnv(base, "self-hosted,roborev"))
		require.NotContains(t, got, "OPENAI_API_KEY", "expected OPENAI_API_KEY to be stripped")
		require.Equal(t, "ghp-secret", got["GITHUB_PAT"], "expected GITHUB_PAT to be kept for roborev")
	})

	t.Run("ci strips both OPENAI_API_KEY and GITHUB_PAT", func(t *testing.T) {
		t.Parallel()
		got := envMap(buildRunnerEnv(base, "self-hosted,ci"))
		require.NotContains(t, got, "OPENAI_API_KEY", "expected OPENAI_API_KEY to be stripped")
		require.NotContains(t, got, "GITHUB_PAT", "expected GITHUB_PAT to be stripped for ci")
	})

	t.Run("deploy strips both OPENAI_API_KEY and GITHUB_PAT", func(t *testing.T) {
		t.Parallel()
		got := envMap(buildRunnerEnv(base, "self-hosted,deploy"))
		require.NotContains(t, got, "OPENAI_API_KEY", "expected OPENAI_API_KEY to be stripped")
		require.NotContains(t, got, "GITHUB_PAT", "expected GITHUB_PAT to be stripped for deploy")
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
			stdout:       &out,
			stderr:       &out,
		}
		require.Nil(t, acquireBazelSlot(cfg), "expected nil slot for roborev")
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
			stdout:       &out1,
			stderr:       &out1,
		}

		slot1 := acquireBazelSlot(baseCfg)
		require.NotNil(t, slot1, "expected slot1 to be acquired, output: %s", out1.String())
		defer slot1.lockFile.Close()

		wantDir1 := filepath.Join(slotsRoot, "azylman-aerial", "slot-0")
		require.Equal(t, wantDir1, slot1.dir, "slot1.dir")

		rcBytes, err := os.ReadFile(filepath.Join(home1, ".bazelrc"))
		require.NoError(t, err, "read .bazelrc")
		wantRC := "startup --output_base=" + wantDir1 + "\n"
		require.Equal(t, wantRC, string(rcBytes), ".bazelrc")

		cfg2 := baseCfg
		cfg2.hostname = "runner-2"
		cfg2.ubuntuHome = home2
		cfg2.stdout = &out2
		cfg2.stderr = &out2
		slot2 := acquireBazelSlot(cfg2)
		require.NotNil(t, slot2, "expected slot2 to be acquired, output: %s", out2.String())
		defer slot2.lockFile.Close()

		wantDir2 := filepath.Join(slotsRoot, "azylman-aerial", "slot-1")
		require.Equal(t, wantDir2, slot2.dir, "slot2.dir")

		cfg3 := baseCfg
		cfg3.stdout = &out3
		cfg3.stderr = &out3
		slot3 := acquireBazelSlot(cfg3)
		if slot3 != nil {
			slot3.lockFile.Close()
		}
		require.Nil(t, slot3, "expected nil slot when all slots busy")
		require.Contains(t, out3.String(), "All 2 Bazel slots busy", "expected busy fallback log")
	})

	t.Run("deploy and ci runners use isolated slot scopes", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		slotsRoot := filepath.Join(tmp, "bazel-slots")
		var deployOut, ciOut bytes.Buffer

		deploySlot := acquireBazelSlot(config{
			runnerLabels: "self-hosted,deploy",
			targetRepo:   "azylman/aerial",
			hostname:     "deploy-runner-1",
			cacheRoot:    tmp,
			slotsRoot:    slotsRoot,
			slotCount:    1,
			ubuntuHome:   filepath.Join(tmp, "deploy-home"),
			stdout:       &deployOut,
			stderr:       &deployOut,
		})
		require.NotNil(t, deploySlot, "expected deploy slot to be acquired, output: %s", deployOut.String())
		defer deploySlot.lockFile.Close()
		require.Equal(t, filepath.Join(slotsRoot, "azylman-aerial-deploy", "slot-0"), deploySlot.dir, "deploySlot.dir")

		ciSlot := acquireBazelSlot(config{
			runnerLabels: "self-hosted,ci",
			targetRepo:   "azylman/aerial",
			hostname:     "ci-runner-1",
			cacheRoot:    tmp,
			slotsRoot:    slotsRoot,
			slotCount:    1,
			ubuntuHome:   filepath.Join(tmp, "ci-home"),
			stdout:       &ciOut,
			stderr:       &ciOut,
		})
		require.NotNil(t, ciSlot, "expected ci slot to be acquired without colliding, output: %s", ciOut.String())
		defer ciSlot.lockFile.Close()
		require.Equal(t, filepath.Join(slotsRoot, "azylman-aerial", "slot-0"), ciSlot.dir, "ciSlot.dir")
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
		stdout:       &out,
		stderr:       &out,
	}

	slot := acquireBazelSlot(cfg)
	require.NotNil(t, slot, "expected slot acquisition")

	// Spawn a child process that stays alive while we close the lock file.
	child := exec.Command("sleep", "30")
	if err := child.Start(); err != nil {
		slot.lockFile.Close()
		require.NoError(t, err, "start child")
	}
	t.Cleanup(func() {
		if err := child.Process.Kill(); !errors.Is(err, os.ErrProcessDone) {
			assert.NoError(t, err, "kill child")
		}
		if err := child.Wait(); err != nil {
			// Killed process exits with signal error; ignore expected exit error.
			t.Logf("child exited: %v", err)
		}
	})

	// Close the parent's lock file. Because Go sets O_CLOEXEC, the child must not hold the flock.
	require.NoError(t, slot.lockFile.Close(), "close lockFile")

	lockPath := filepath.Join(slotsRoot, "azylman-aerial", "slot-0.lock")
	probe, err := os.OpenFile(lockPath, os.O_RDWR, 0o644)
	require.NoError(t, err, "open lockPath")
	defer probe.Close()

	require.NoError(t, syscall.Flock(int(probe.Fd()), syscall.LOCK_EX|syscall.LOCK_NB), "expected lock to be free after parent close (child leaked FD)")
}

func TestReleaseBazelSlot(t *testing.T) {
	// Not parallel: concurrent exec.Command forks in other tests can briefly
	// hold O_CLOEXEC FDs between fork() and execve(), racing with the flock probe.

	t.Run("invokes bazel shutdown only when server.pid.txt exists and releases flock", func(t *testing.T) {
		tmp := t.TempDir()
		slotsRoot := filepath.Join(tmp, "bazel-slots")
		marker := filepath.Join(tmp, "shutdown-args.txt")
		modeMarker := filepath.Join(tmp, "shutdown-mode.txt")

		fakeBazel := filepath.Join(tmp, "fake-bazel")
		script := "#!/bin/sh\necho \"$@\" > " + marker + "\nprintf '%s' \"${BLAZE_SERVER_MODE:-}\" > " + modeMarker + "\n"
		require.NoError(t, os.WriteFile(fakeBazel, []byte(script), 0o755), "write fake bazel")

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
			baseEnv:      filterEnv(os.Environ(), "BLAZE_SERVER_MODE"),
			stdout:       &out,
			stderr:       &out,
		}

		slot := acquireBazelSlot(cfg)
		require.NotNil(t, slot, "expected slot acquisition")

		// Create server/server.pid.txt to trigger shutdown.
		serverDir := filepath.Join(slot.dir, "server")
		require.NoError(t, os.MkdirAll(serverDir, 0o755), "mkdir serverDir")
		require.NoError(t, os.WriteFile(filepath.Join(serverDir, "server.pid.txt"), []byte("12345\n"), 0o644), "write server.pid.txt")

		releaseBazelSlot(cfg, slot)

		gotArgs, err := os.ReadFile(marker)
		require.NoError(t, err, "expected fake bazel to be invoked")
		wantArgs := "--output_base=" + slot.dir + " shutdown\n"
		require.Equal(t, wantArgs, string(gotArgs), "bazel args")

		gotMode, err := os.ReadFile(modeMarker)
		require.NoError(t, err, "read shutdown mode")
		require.Equal(t, "daemon", string(gotMode), "BLAZE_SERVER_MODE default on shutdown")

		// Verify flock was released.
		lockPath := filepath.Join(slotsRoot, "azylman-aerial", "slot-0.lock")
		probe, err := os.OpenFile(lockPath, os.O_RDWR, 0o644)
		require.NoError(t, err, "open lockPath")
		defer probe.Close()
		require.NoError(t, syscall.Flock(int(probe.Fd()), syscall.LOCK_EX|syscall.LOCK_NB), "expected flock to be released")
	})

	t.Run("skips bazel shutdown when server.pid.txt is absent", func(t *testing.T) {
		tmp := t.TempDir()
		slotsRoot := filepath.Join(tmp, "bazel-slots")
		marker := filepath.Join(tmp, "shutdown-args.txt")

		fakeBazel := filepath.Join(tmp, "fake-bazel")
		script := "#!/bin/sh\necho \"$@\" > " + marker + "\n"
		require.NoError(t, os.WriteFile(fakeBazel, []byte(script), 0o755), "write fake bazel")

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
			baseEnv:      os.Environ(),
			stdout:       &out,
			stderr:       &out,
		}

		slot := acquireBazelSlot(cfg)
		require.NotNil(t, slot, "expected slot acquisition")

		releaseBazelSlot(cfg, slot)

		_, err := os.Stat(marker)
		require.Error(t, err, "expected fake bazel NOT to be invoked when server.pid.txt is absent")
	})
}

func TestBuildCommandAndExecutable(t *testing.T) {
	t.Parallel()

	ctx := t.Context()
	cmd := buildCommand(ctx, []string{"A=1"}, "/bin/echo", "hi")
	require.Equal(t, "/bin/echo", cmd.Args[0], "expected direct exec, got %v", cmd.Args)
	require.Equal(t, []string{"A=1"}, cmd.Env, "expected env to be set")

	tmp := t.TempDir()
	require.False(t, isExecutable(tmp), "directory should not be executable")
	require.False(t, isExecutable(filepath.Join(tmp, "missing")), "missing file should not be executable")
	nonExec := filepath.Join(tmp, "plain.txt")
	require.NoError(t, os.WriteFile(nonExec, []byte("x"), 0o644), "write plain file")
	require.False(t, isExecutable(nonExec), "0644 file should not be executable")
}

func TestResolveBazelBin(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	blaze := filepath.Join(tmp, "blaze")
	fallback := filepath.Join(tmp, "bazel-real")
	require.NoError(t, os.WriteFile(blaze, []byte("#!/bin/sh\n"), 0o755))
	nonExecBlaze := filepath.Join(tmp, "blaze-nonexec")
	require.NoError(t, os.WriteFile(nonExecBlaze, []byte("#!/bin/sh\n"), 0o644))

	require.Equal(t, blaze, resolveBazelBin(blaze, fallback), "executable blaze preferred")
	require.Equal(t, fallback, resolveBazelBin(nonExecBlaze, fallback), "non-exec blaze falls back")
	require.Equal(t, fallback, resolveBazelBin(filepath.Join(tmp, "missing"), fallback), "missing blaze falls back")
}

func TestLoadConfigAndEnvOrDefault(t *testing.T) {
	t.Setenv("HOSTNAME", "test-host")
	t.Setenv("RUNNER_LABELS", "self-hosted,ci")
	t.Setenv("TARGET_REPO", "azylman/aerial")

	cfg := loadConfig()
	require.Equal(t, "test-host", cfg.hostname, "hostname")
	require.Equal(t, "self-hosted,ci", cfg.runnerLabels, "runnerLabels")
	require.Equal(t, "azylman/aerial", cfg.targetRepo, "targetRepo")

	t.Setenv("HOSTNAME", "")
	cfgDefaultHost := loadConfig()
	require.NotEmpty(t, cfgDefaultHost.hostname, "expected non-empty fallback hostname")
}

func TestStopRoborevDaemon(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	marker := filepath.Join(tmp, "roborev.txt")
	fakeRoborev := filepath.Join(tmp, "roborev.real")
	script := "#!/bin/sh\necho \"$@|PAT=${GITHUB_PAT:-}|GH=${GH_TOKEN:-}|GHT=${GITHUB_TOKEN:-}\" > " + marker + "\n"
	require.NoError(t, os.WriteFile(fakeRoborev, []byte(script), 0o755), "write fake roborev")

	var out bytes.Buffer
	cfg := config{
		runnerLabels: "self-hosted,roborev",
		roborevBin:   fakeRoborev,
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
	require.NoError(t, err, "expected roborev daemon stop to run")
	require.Equal(t, "daemon stop|PAT=|GH=|GHT=\n", string(got), "unexpected roborev invocation")
}

func TestRunLifecycle(t *testing.T) {
	t.Parallel()

	t.Run("normal exit returns zero", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		runner := filepath.Join(tmp, "run.sh")
		require.NoError(t, os.WriteFile(runner, []byte("#!/bin/sh\nexit 0\n"), 0o755), "write runner")
		var out bytes.Buffer
		cfg := config{
			runnerLabels: "self-hosted,roborev",
			cacheRoot:    filepath.Join(tmp, "no-cache"),
			runnerCmd:    runner,
			workDir:      tmp,
			roborevBin:   filepath.Join(tmp, "no-roborev"),
			baseEnv:      os.Environ(),
			stdout:       &out,
			stderr:       &out,
		}
		code := run(cfg)
		require.Equal(t, 0, code, "run() exit code (out: %s)", out.String())
	})

	t.Run("non-zero exit propagates exit code", func(t *testing.T) {
		t.Parallel()
		tmp := t.TempDir()
		runner := filepath.Join(tmp, "run.sh")
		require.NoError(t, os.WriteFile(runner, []byte("#!/bin/sh\nexit 42\n"), 0o755), "write runner")
		var out bytes.Buffer
		cfg := config{
			runnerLabels: "self-hosted,roborev",
			cacheRoot:    filepath.Join(tmp, "no-cache"),
			runnerCmd:    runner,
			workDir:      tmp,
			roborevBin:   filepath.Join(tmp, "no-roborev"),
			baseEnv:      os.Environ(),
			stdout:       &out,
			stderr:       &out,
		}
		require.Equal(t, 42, run(cfg), "run() exit code")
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
			baseEnv:      os.Environ(),
			stdout:       &out,
			stderr:       &out,
		}
		require.Equal(t, 1, run(cfg), "run() exit code")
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
	require.NoError(t, os.WriteFile(runner, []byte(script), 0o755), "write runner")

	sigCh := make(chan os.Signal, 1)
	readyCh := make(chan struct{})
	out := syncBuffer{readyCh: readyCh}
	cfg := config{
		runnerLabels: "self-hosted,roborev",
		cacheRoot:    filepath.Join(tmp, "no-cache"),
		runnerCmd:    runner,
		workDir:      tmp,
		roborevBin:   filepath.Join(tmp, "no-roborev"),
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

	code := <-done
	require.Equal(t, 0, code, "runWithSignals() exit code (out: %s)", out.String())
	require.Contains(t, out.String(), "Caught signal, stopping runner...", "expected signal log")
}

func TestSeedAntigravityAuth_Skips(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		labels    string
		srcBody   string
		createSrc bool
	}{
		{name: "non-roborev runner", labels: "self-hosted,ci", srcBody: "tok-123\n", createSrc: true},
		{name: "missing source file", labels: "self-hosted,roborev", createSrc: false},
		{name: "whitespace-only source", labels: "self-hosted,roborev", srcBody: "  \n\t ", createSrc: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tmp := t.TempDir()
			srcPath := filepath.Join(tmp, "antigravity-oauth-token")
			if tc.createSrc {
				require.NoError(t, os.WriteFile(srcPath, []byte(tc.srcBody), 0o600))
			}
			homeDir := filepath.Join(tmp, "home")
			var stderr bytes.Buffer
			seedAntigravityAuth(config{
				runnerLabels: tc.labels,
				ubuntuHome:   homeDir,
				agyAuthSrc:   srcPath,
				stderr:       &stderr,
			})
			_, err := os.Stat(filepath.Join(homeDir, ".gemini", "antigravity-cli", "antigravity-oauth-token"))
			assert.ErrorIs(t, err, os.ErrNotExist)
			assert.Empty(t, stderr.String())
		})
	}
}

func TestSeedAntigravityAuth_SeedsFreshConfigDir(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	srcPath := filepath.Join(tmp, "src-token")
	require.NoError(t, os.WriteFile(srcPath, []byte(`{"access_token":"secret"}`+"\n"), 0o600))

	homeDir := filepath.Join(tmp, "home")
	var stderr bytes.Buffer
	seedAntigravityAuth(config{
		runnerLabels: "self-hosted,roborev",
		ubuntuHome:   homeDir,
		agyAuthSrc:   srcPath,
		stderr:       &stderr,
	})
	require.Empty(t, stderr.String())

	cfgDir := filepath.Join(homeDir, ".gemini", "antigravity-cli")
	gotToken, err := os.ReadFile(filepath.Join(cfgDir, "antigravity-oauth-token"))
	require.NoError(t, err)
	assert.Equal(t, `{"access_token":"secret"}`+"\n", string(gotToken))

	gotIDRaw, err := os.ReadFile(filepath.Join(cfgDir, "installation_id"))
	require.NoError(t, err)
	gotID := strings.TrimSpace(string(gotIDRaw))
	assert.Len(t, gotID, 36)
	assert.Equal(t, byte('-'), gotID[8])
	assert.Equal(t, byte('4'), gotID[14])

	gotJetski, err := os.ReadFile(filepath.Join(cfgDir, "jetski_state.pbtxt"))
	require.NoError(t, err)
	assert.Contains(t, string(gotJetski), `installation_uuid:  "`+gotID+`"`)
	assert.Contains(t, string(gotJetski), "POST_ONBOARDING_STEP_TYPE_ADD_WORKSPACE")

	info, err := os.Stat(filepath.Join(cfgDir, "antigravity-oauth-token"))
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestSeedAntigravityAuth_PreservesExistingState(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	srcPath := filepath.Join(tmp, "src-token")
	require.NoError(t, os.WriteFile(srcPath, []byte("new-token\n"), 0o600))

	homeDir := filepath.Join(tmp, "home")
	cfgDir := filepath.Join(homeDir, ".gemini", "antigravity-cli")
	require.NoError(t, os.MkdirAll(cfgDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(cfgDir, "installation_id"), []byte("existing-id\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(cfgDir, "jetski_state.pbtxt"), []byte("custom-state\n"), 0o600))

	var stderr bytes.Buffer
	seedAntigravityAuth(config{
		runnerLabels: "self-hosted,roborev",
		ubuntuHome:   homeDir,
		agyAuthSrc:   srcPath,
		stderr:       &stderr,
	})
	require.Empty(t, stderr.String())

	gotToken, err := os.ReadFile(filepath.Join(cfgDir, "antigravity-oauth-token"))
	require.NoError(t, err)
	assert.Equal(t, "new-token\n", string(gotToken))

	gotID, err := os.ReadFile(filepath.Join(cfgDir, "installation_id"))
	require.NoError(t, err)
	assert.Equal(t, "existing-id\n", string(gotID))

	gotJetski, err := os.ReadFile(filepath.Join(cfgDir, "jetski_state.pbtxt"))
	require.NoError(t, err)
	assert.Equal(t, "custom-state\n", string(gotJetski))
}

func TestSeedAntigravityAuth_LogsWarningOnCreateDirError(t *testing.T) {
	t.Parallel()

	tmp := t.TempDir()
	srcPath := filepath.Join(tmp, "src-token")
	require.NoError(t, os.WriteFile(srcPath, []byte("tok\n"), 0o600))

	// Blocking file where ubuntuHome directory should be forces MkdirAll to fail.
	blockingHome := filepath.Join(tmp, "not-a-dir")
	require.NoError(t, os.WriteFile(blockingHome, []byte("x"), 0o600))

	var stderr bytes.Buffer
	seedAntigravityAuth(config{
		runnerLabels: "self-hosted,roborev",
		ubuntuHome:   blockingHome,
		agyAuthSrc:   srcPath,
		stderr:       &stderr,
	})
	assert.Contains(t, stderr.String(), "failed to create antigravity config dir")
}

func TestSeedAntigravityAuth_LogsWarningOnWriteErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		blockingDir string
		wantLog     string
	}{
		{name: "token write failure", blockingDir: "antigravity-oauth-token", wantLog: "failed to seed"},
		{name: "installation_id write failure", blockingDir: "installation_id", wantLog: "failed to write"},
		{name: "jetski_state write failure", blockingDir: "jetski_state.pbtxt", wantLog: "failed to write"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tmp := t.TempDir()
			srcPath := filepath.Join(tmp, "src-token")
			require.NoError(t, os.WriteFile(srcPath, []byte("tok\n"), 0o600))

			homeDir := filepath.Join(tmp, "home")
			cfgDir := filepath.Join(homeDir, ".gemini", "antigravity-cli")
			require.NoError(t, os.MkdirAll(filepath.Join(cfgDir, tc.blockingDir), 0o700))

			var stderr bytes.Buffer
			seedAntigravityAuth(config{
				runnerLabels: "self-hosted,roborev",
				ubuntuHome:   homeDir,
				agyAuthSrc:   srcPath,
				stderr:       &stderr,
			})
			assert.Contains(t, stderr.String(), tc.wantLog)
		})
	}
}
