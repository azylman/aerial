package sandbox

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func findArgPair(args []string, a, b string) int {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == a && args[i+1] == b {
			return i
		}
	}
	return -1
}

func countFlag(args []string, flag string) int {
	n := 0
	for _, a := range args {
		if a == flag {
			n++
		}
	}
	return n
}

func TestBuildBwrapArgs(t *testing.T) {
	t.Setenv("GOMODCACHE", "")

	paths := SterilePaths{
		ShareDir:     "/tmp/trial/sterile-share",
		WorkspaceDir: "/tmp/trial/workspace",
	}

	cases := []struct {
		name        string
		paths       SterilePaths
		cfg         TrialConfig
		selfBin     string
		innerArgs   []string
		wantContain []string
		wantErr     bool
	}{
		{
			name:      "agy with auth file",
			paths:     paths,
			cfg:       TrialConfig{Engine: "agy", AuthFilePath: "/secrets/oauth-token"},
			selfBin:   "/usr/local/bin/eval-runner",
			innerArgs: []string{"--inner", "--engine", "agy"},
			wantContain: []string{
				"--unshare-pid",
				"--die-with-parent",
				"--new-session",
				"--ro-bind-try /usr /usr",
				"--ro-bind-try /etc /etc",
				"--ro-bind-try /opt/harness /opt/harness",
				"--ro-bind-try /opt/rust /opt/rust",
				"--dev /dev",
				"--proc /proc",
				"--tmpfs /run",
				"--ro-bind-try /run/systemd/resolve /run/systemd/resolve",
				"--tmpfs /app",
				"--tmpfs /share",
				"--tmpfs /secrets",
				"--tmpfs /local",
				"--tmpfs /tmp",
				"--tmpfs /data",
				"--tmpfs /var/run/secrets",
				"--bind /tmp/trial/sterile-share /share",
				"--bind /tmp/trial/workspace /workspace",
				"--chdir /workspace",
				"--ro-bind /secrets/oauth-token /secrets/oauth-token",
				"--ro-bind /usr/local/bin/eval-runner /run/eval-runner",
				"--clearenv",
				"-- /run/eval-runner --inner --engine agy",
			},
		},
		{
			name:      "claude without auth file",
			paths:     paths,
			cfg:       TrialConfig{Engine: "claude"},
			selfBin:   "/usr/local/bin/eval-runner",
			innerArgs: []string{"--inner"},
			wantContain: []string{
				"--ro-bind /usr/local/bin/eval-runner /run/eval-runner",
				"--clearenv",
				"--setenv HOME /tmp/eval-home",
				"-- /run/eval-runner --inner",
			},
		},
		{
			name:      "codex with auth rw dir",
			paths:     paths,
			cfg:       TrialConfig{Engine: "codex", AuthRWDir: "/var/lib/aerial/codex/"},
			selfBin:   "/usr/local/bin/eval-runner",
			innerArgs: []string{"--inner", "--engine", "codex", "--auth-rw-dir", "/data/codex"},
			wantContain: []string{
				"--tmpfs /data",
				"--bind /var/lib/aerial/codex /data/codex",
				"--ro-bind /usr/local/bin/eval-runner /run/eval-runner",
				"-- /run/eval-runner --inner --engine codex --auth-rw-dir /data/codex",
			},
		},
		{
			name:    "auth rw dir rejected for non-codex engine",
			paths:   paths,
			cfg:     TrialConfig{Engine: "agy", AuthRWDir: "/var/lib/aerial/codex"},
			selfBin: "/bin/eval-runner",
			wantErr: true,
		},
		{
			name:    "auth rw dir mutually exclusive with auth file",
			paths:   paths,
			cfg:     TrialConfig{Engine: "codex", AuthFilePath: "/secrets/auth.json", AuthRWDir: "/var/lib/aerial/codex"},
			selfBin: "/bin/eval-runner",
			wantErr: true,
		},
		{
			name:    "missing share dir",
			paths:   SterilePaths{WorkspaceDir: "/tmp/ws"},
			cfg:     TrialConfig{Engine: "agy"},
			selfBin: "/bin/eval-runner",
			wantErr: true,
		},
		{
			name:    "missing workspace dir",
			paths:   SterilePaths{ShareDir: "/tmp/share"},
			cfg:     TrialConfig{Engine: "agy"},
			selfBin: "/bin/eval-runner",
			wantErr: true,
		},
		{
			name:    "missing self bin",
			paths:   paths,
			cfg:     TrialConfig{Engine: "agy"},
			selfBin: "",
			wantErr: true,
		},
		{
			name:    "invalid engine",
			paths:   paths,
			cfg:     TrialConfig{Engine: "invalid"},
			selfBin: "/bin/eval-runner",
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			args, err := BuildBwrapArgs(tc.paths, tc.cfg, tc.selfBin, tc.innerArgs)
			if (err != nil) != tc.wantErr {
				require.FailNowf(t, "test failed", "BuildBwrapArgs() error = %v, wantErr = %v", err, tc.wantErr)
			}
			if tc.wantErr {
				return
			}
			assertBwrapArgs(t, args, tc.cfg, tc.wantContain)
		})
	}
}

func assertBwrapArgs(t *testing.T, args []string, cfg TrialConfig, wantContain []string) {
	t.Helper()
	joined := strings.Join(args, " ")
	for _, want := range wantContain {
		if !strings.Contains(joined, want) {
			require.FailNowf(t, "test failed", "bwrap args missing %q in:\n%s", want, joined)
		}
	}
	rootIdx := findArgPair(args, "--tmpfs", "/")
	usrIdx := findArgPair(args, "--ro-bind-try", "/usr")
	if rootIdx < 0 || usrIdx < 0 || rootIdx >= usrIdx {
		require.FailNowf(t, "test failed", "expected --tmpfs / before --ro-bind-try /usr in %v", args)
	}
	if strings.Contains(joined, "--unshare-net") {
		require.FailNowf(t, "test failed", "bwrap args must not unshare network:\n%s", joined)
	}
	if cfg.AuthFilePath == "" && countFlag(args, "--ro-bind") != 1 {
		require.FailNowf(t, "test failed", "expected only selfBin --ro-bind when AuthFilePath is empty, got %v", args)
	}
	if cfg.AuthRWDir != "" {
		dataIdx := findArgPair(args, "--tmpfs", "/data")
		codexIdx := findArgPair(args, "--bind", "/var/lib/aerial/codex")
		if dataIdx < 0 || codexIdx < 0 || dataIdx >= codexIdx {
			require.FailNowf(t, "test failed", "expected --tmpfs /data before --bind /var/lib/aerial/codex in %v", args)
		}
	}
}

func TestBuildBwrapArgsEnvAllowlist(t *testing.T) {
	modCache := t.TempDir()
	t.Setenv("PATH", "")
	t.Setenv("GOMODCACHE", modCache)
	t.Setenv("SSL_CERT_FILE", "/tmp/ssl/cert.pem")
	t.Setenv("SSL_CERT_DIR", "/etc/ssl/certs")
	t.Setenv("GEMINI_API_KEY", "fake-gemini-key")

	args, err := BuildBwrapArgs(
		SterilePaths{ShareDir: "/tmp/share", WorkspaceDir: "/tmp/ws"},
		TrialConfig{Engine: "agy"},
		"/tmp/eval-runner",
		[]string{"--inner"},
	)
	if err != nil {
		require.FailNowf(t, "test failed", "BuildBwrapArgs() error = %v", err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{
		"--ro-bind /tmp/eval-runner /run/eval-runner",
		"--ro-bind " + modCache + " /run/host-gomodcache",
		"--ro-bind /tmp/ssl/cert.pem /tmp/ssl/cert.pem",
		"--setenv PATH " + defaultBwrapPath,
		"--setenv GOMODCACHE " + bwrapGoModCache,
		"--setenv GOPROXY file:///run/host-gomodcache/cache/download,https://proxy.golang.org,direct",
		"--setenv SSL_CERT_FILE /tmp/ssl/cert.pem",
		"--setenv GEMINI_API_KEY fake-gemini-key",
		"-- /run/eval-runner --inner",
	} {
		if !strings.Contains(joined, want) {
			require.FailNowf(t, "test failed", "expected %q in %s", want, joined)
		}
	}
	// Nonexistent GOMODCACHE must be skipped so bwrap does not fail on missing source path.
	missingModCache := filepath.Join(t.TempDir(), "missing-gomodcache")
	t.Setenv("GOMODCACHE", missingModCache)
	missingModArgs, missingModErr := BuildBwrapArgs(
		SterilePaths{ShareDir: "/tmp/share", WorkspaceDir: "/tmp/ws"},
		TrialConfig{Engine: "agy"},
		"/tmp/eval-runner",
		[]string{"--inner"},
	)
	if missingModErr != nil {
		require.FailNowf(t, "test failed", "BuildBwrapArgs() missing GOMODCACHE error = %v", missingModErr)
	}
	missingJoined := strings.Join(missingModArgs, " ")
	if strings.Contains(missingJoined, missingModCache) || strings.Contains(missingJoined, "GOPROXY") {
		require.FailNowf(t, "test failed", "did not expect missing GOMODCACHE bind or GOPROXY in %s", missingJoined)
	}
	if strings.Contains(joined, "--ro-bind /etc/ssl/certs") {
		require.FailNowf(t, "test failed", "did not expect --ro-bind for unmasked SSL_CERT_DIR in %s", joined)
	}
	// SSL_CERT_FILE outside both bound system dirs and masked prefixes must still be rebound.
	t.Setenv("SSL_CERT_FILE", "/certs/ca.pem")
	customCertArgs, customCertErr := BuildBwrapArgs(
		SterilePaths{ShareDir: "/tmp/share", WorkspaceDir: "/tmp/ws"},
		TrialConfig{Engine: "agy"},
		"/tmp/eval-runner",
		[]string{"--inner"},
	)
	if customCertErr != nil {
		require.FailNowf(t, "test failed", "BuildBwrapArgs() custom SSL_CERT_FILE error = %v", customCertErr)
	}
	if !strings.Contains(strings.Join(customCertArgs, " "), "--ro-bind /certs/ca.pem /certs/ca.pem") {
		require.FailNowf(t, "test failed", "expected --ro-bind for custom SSL_CERT_FILE in %v", customCertArgs)
	}
	// Exact masked root GOMODCACHE=/data must not be rebound.
	t.Setenv("GOMODCACHE", "/data")
	rootArgs, rootErr := BuildBwrapArgs(
		SterilePaths{ShareDir: "/tmp/share", WorkspaceDir: "/tmp/ws"},
		TrialConfig{Engine: "agy"},
		"/tmp/eval-runner",
		[]string{"--inner"},
	)
	if rootErr != nil {
		require.FailNowf(t, "test failed", "BuildBwrapArgs() root GOMODCACHE error = %v", rootErr)
	}
	if strings.Contains(strings.Join(rootArgs, " "), "--ro-bind /data") {
		require.FailNowf(t, "test failed", "did not expect --ro-bind for exact masked root /data in %v", rootArgs)
	}

	// Non-empty PATH missing harness/rust/npm bin dirs must append them.
	t.Setenv("PATH", "/usr/bin:/bin")
	customPathArgs, customPathErr := BuildBwrapArgs(
		SterilePaths{ShareDir: "/tmp/share", WorkspaceDir: "/tmp/ws"},
		TrialConfig{Engine: "claude"},
		"/tmp/eval-runner",
		[]string{"--inner"},
	)
	if customPathErr != nil {
		require.FailNowf(t, "test failed", "BuildBwrapArgs() custom PATH error = %v", customPathErr)
	}
	wantCustomPath := "/usr/bin:/bin:" + harnessBinDir + ":" + rustCargoBinDir + ":" + npmGlobalBinDir
	if findArgPair(customPathArgs, "PATH", wantCustomPath) < 0 {
		require.FailNowf(t, "test failed", "expected appended %s in %v", wantCustomPath, customPathArgs)
	}

	// Non-empty PATH already containing harness/rust/npm bin dirs must not duplicate them.
	existingPath := "/usr/bin:" + harnessBinDir + ":" + rustCargoBinDir + ":" + npmGlobalBinDir + ":/bin"
	t.Setenv("PATH", existingPath)
	existingPathArgs, existingPathErr := BuildBwrapArgs(
		SterilePaths{ShareDir: "/tmp/share", WorkspaceDir: "/tmp/ws"},
		TrialConfig{Engine: "codex"},
		"/tmp/eval-runner",
		[]string{"--inner"},
	)
	if existingPathErr != nil {
		require.FailNowf(t, "test failed", "BuildBwrapArgs() existing PATH error = %v", existingPathErr)
	}
	if findArgPair(existingPathArgs, "PATH", existingPath) < 0 {
		require.FailNowf(t, "test failed", "expected unchanged PATH in %v", existingPathArgs)
	}
}

func TestBuildBwrapArgs_RustEnv(t *testing.T) {
	t.Setenv("GOMODCACHE", "")
	t.Setenv("RUSTUP_HOME", "/opt/rust/rustup")
	t.Setenv("CARGO_HOME", "/tmp/cargo")

	args, err := BuildBwrapArgs(
		SterilePaths{ShareDir: "/tmp/share", WorkspaceDir: "/tmp/ws"},
		TrialConfig{Engine: "claude"},
		"/tmp/eval-runner",
		[]string{"--inner"},
	)
	require.NoError(t, err)

	joined := strings.Join(args, " ")
	require.Contains(t, joined, "--setenv RUSTUP_HOME /opt/rust/rustup")
	require.Contains(t, joined, "--setenv CARGO_HOME /tmp/cargo")
	require.NotContains(t, joined, "--ro-bind /tmp/cargo")
	require.NotContains(t, joined, "--ro-bind /opt/rust/rustup")

	// Base image CARGO_HOME=/data/cache/cargo must also be forwarded without --ro-bind.
	t.Setenv("CARGO_HOME", "/data/cache/cargo")
	baseArgs, err := BuildBwrapArgs(
		SterilePaths{ShareDir: "/tmp/share", WorkspaceDir: "/tmp/ws"},
		TrialConfig{Engine: "claude"},
		"/tmp/eval-runner",
		[]string{"--inner"},
	)
	require.NoError(t, err)
	baseJoined := strings.Join(baseArgs, " ")
	require.Contains(t, baseJoined, "--setenv CARGO_HOME /data/cache/cargo")
	require.NotContains(t, baseJoined, "--ro-bind /data/cache/cargo")
}
