package vm

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLimaDriver_BootstrapLegacySetupWizard_Success(t *testing.T) {
	t.Parallel()

	const validSHA = "0123456789abcdef0123456789abcdef01234567"

	lockfileSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"commit":"` + validSHA + `","tags":{"TAG_AERIAL_SETUP_WIZARD":"` + validSHA + `"}}`))
	}))
	t.Cleanup(lockfileSrv.Close)

	var (
		probeCalls atomic.Int32
		gotHeader  atomic.Value
		gotOrigin  atomic.Value
	)
	wizardSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/updates/core-pin", r.URL.Path)
		gotHeader.Store(r.Header.Get("X-Aerial-Setup"))
		gotOrigin.Store(r.Header.Get("Origin"))
		call := probeCalls.Add(1)
		switch call {
		case 1:
			w.WriteHeader(http.StatusNotFound)
		case 2:
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"available":true}`))
		}
	}))
	t.Cleanup(wizardSrv.Close)

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("false|")},
			{stdout: []byte("kustomization.kustomize.toolkit.fluxcd.io/aerial-config patched\n")},
			{stdout: []byte("false|")},
			{stdout: []byte("kustomization.kustomize.toolkit.fluxcd.io/aerial-core patched\n")},
			{stdout: []byte("")},
			{stdout: []byte("deployment \"setup-wizard\" successfully rolled out\n")},
			{stdout: []byte(wizardSrv.URL + "/?token=supersecret\n")},
		},
	}

	var (
		mu   sync.Mutex
		logs []string
	)
	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath:        "/bin/limactl",
		LimaHome:           filepath.Join(t.TempDir(), "lima"),
		CoreImagesURL:      lockfileSrv.URL + "/core-images.json",
		HealthPollInterval: 5 * time.Millisecond,
		HealthTimeout:      time.Second,
		Runner:             runner,
		HTTPClient:         lockfileSrv.Client(),
	})
	require.NoError(t, err)
	d.SetLogReporter(func(line string) {
		mu.Lock()
		logs = append(logs, line)
		mu.Unlock()
	})

	require.NoError(t, d.BootstrapLegacySetupWizard(t.Context()))

	require.Len(t, runner.calls, 7)
	assert.Equal(t, []string{
		"shell", "aerial", "--",
		"sudo", "k3s", "kubectl", "-n", "flux-system",
		"get", "kustomization", "aerial-config",
		"-o", `jsonpath={.spec.suspend}|{.metadata.annotations.aerial\.dev/legacy-bootstrap-suspend}`,
	}, runner.calls[0].args)
	assert.Equal(t, []string{
		"shell", "aerial", "--",
		"sudo", "k3s", "kubectl", "-n", "flux-system",
		"patch", "kustomization", "aerial-config",
		"--type=merge", "-p", legacyBootstrapSuspendPatch,
	}, runner.calls[1].args)
	assert.Equal(t, []string{
		"shell", "aerial", "--",
		"sudo", "k3s", "kubectl", "-n", "flux-system",
		"get", "kustomization", "aerial-core",
		"-o", `jsonpath={.spec.suspend}|{.metadata.annotations.aerial\.dev/legacy-bootstrap-suspend}`,
	}, runner.calls[2].args)
	assert.Equal(t, []string{
		"shell", "aerial", "--",
		"sudo", "k3s", "kubectl", "-n", "flux-system",
		"patch", "kustomization", "aerial-core",
		"--type=merge", "-p", legacyBootstrapSuspendPatch,
	}, runner.calls[3].args)
	assert.Equal(t, []string{
		"shell", "aerial", "--",
		"sudo", "k3s", "kubectl", "-n", "default",
		"set", "image", "deployment/setup-wizard",
		"setup-wizard=ghcr.io/azylman/aerial-setup-wizard:" + validSHA,
	}, runner.calls[4].args)
	assert.Equal(t, []string{
		"shell", "aerial", "--",
		"sudo", "k3s", "kubectl", "-n", "default",
		"rollout", "status", "deployment/setup-wizard", "--timeout=180s",
	}, runner.calls[5].args)
	assert.Equal(t, []string{"shell", "aerial", "--", "sudo", "cat", setupWizardURLPath}, runner.calls[6].args)
	assert.Equal(t, int32(3), probeCalls.Load())
	assert.Equal(t, "1", gotHeader.Load())
	assert.Equal(t, wizardSrv.URL, gotOrigin.Load())

	mu.Lock()
	joined := strings.Join(logs, "\n")
	mu.Unlock()
	assert.Contains(t, joined, "ghcr.io/azylman/aerial-setup-wizard:"+validSHA)
	assert.Contains(t, joined, "setup-wizard /api/updates/core-pin is ready")
	assert.NotContains(t, joined, "supersecret")
}

func TestLimaDriver_BootstrapLegacySetupWizard_LockfileErrors(t *testing.T) {
	t.Parallel()

	oversized := `{"tags":{"TAG_AERIAL_SETUP_WIZARD":"` + strings.Repeat("a", maxCoreImagesBodyBytes) + `"}}`
	tests := []struct {
		name        string
		plainHTTP   bool
		statusCode  int
		body        string
		wantErrText string
	}{
		{
			name:        "non-https URL rejected",
			plainHTTP:   true,
			statusCode:  http.StatusOK,
			body:        `{}`,
			wantErrText: "must be a valid https URL",
		},
		{
			name:        "non-200 status rejected",
			statusCode:  http.StatusInternalServerError,
			body:        "boom",
			wantErrText: "returned HTTP 500",
		},
		{
			name:        "invalid json rejected",
			statusCode:  http.StatusOK,
			body:        "{not-json",
			wantErrText: "decode core-images.json",
		},
		{
			name:        "missing TAG_AERIAL_SETUP_WIZARD rejected",
			statusCode:  http.StatusOK,
			body:        `{"tags":{"TAG_AERIAL_ERI":"0123456789abcdef0123456789abcdef01234567"}}`,
			wantErrText: "missing TAG_AERIAL_SETUP_WIZARD",
		},
		{
			name:        "short SHA rejected",
			statusCode:  http.StatusOK,
			body:        `{"tags":{"TAG_AERIAL_SETUP_WIZARD":"abcdef1234"}}`,
			wantErrText: "invalid TAG_AERIAL_SETUP_WIZARD SHA",
		},
		{
			name:        "uppercase SHA rejected",
			statusCode:  http.StatusOK,
			body:        `{"tags":{"TAG_AERIAL_SETUP_WIZARD":"0123456789ABCDEF0123456789ABCDEF01234567"}}`,
			wantErrText: "invalid TAG_AERIAL_SETUP_WIZARD SHA",
		},
		{
			name:        "shell metacharacters rejected",
			statusCode:  http.StatusOK,
			body:        `{"tags":{"TAG_AERIAL_SETUP_WIZARD":"abc; rm -rf /"}}`,
			wantErrText: "invalid TAG_AERIAL_SETUP_WIZARD SHA",
		},
		{
			name:        "oversized lockfile rejected",
			statusCode:  http.StatusOK,
			body:        oversized,
			wantErrText: "exceeds 1 MiB limit",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.statusCode)
				_, _ = w.Write([]byte(tc.body))
			})
			var srv *httptest.Server
			if tc.plainHTTP {
				srv = httptest.NewServer(handler)
			} else {
				srv = httptest.NewTLSServer(handler)
			}
			t.Cleanup(srv.Close)

			runner := &stubRunner{}
			d, err := NewLimaDriver(LimaDriverConfig{
				LimaCtlPath:   "/bin/limactl",
				LimaHome:      filepath.Join(t.TempDir(), "lima"),
				CoreImagesURL: srv.URL + "/core-images.json",
				Runner:        runner,
				HTTPClient:    srv.Client(),
			})
			require.NoError(t, err)

			err = d.BootstrapLegacySetupWizard(t.Context())
			require.ErrorContains(t, err, tc.wantErrText)
			assert.Empty(t, runner.calls)
		})
	}
}

func TestLimaDriver_BootstrapLegacySetupWizard_RolloutAndReadinessErrors(t *testing.T) {
	t.Parallel()

	const validSHA = "0123456789abcdef0123456789abcdef01234567"

	lockfileSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"tags":{"TAG_AERIAL_SETUP_WIZARD":"` + validSHA + `"}}`))
	}))
	t.Cleanup(lockfileSrv.Close)

	always404Srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(always404Srv.Close)

	closedSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	closedURL := closedSrv.URL
	closedSrv.Close()

	tests := []struct {
		name        string
		results     []stubRunnerResult
		wantErrText string
		wantIsErr   error
	}{
		{
			name: "set image fails",
			results: []stubRunnerResult{
				{stdout: []byte("false|")},
				{stdout: []byte("patched\n")},
				{stdout: []byte("false|")},
				{stdout: []byte("patched\n")},
				{err: errors.New("kubectl failed")},
				{stdout: []byte("true|true")},
				{stdout: []byte("resumed\n")},
				{stdout: []byte("true|true")},
				{stdout: []byte("resumed\n")},
			},
			wantErrText: "bootstrap legacy setup-wizard image",
		},
		{
			name: "rollout status fails",
			results: []stubRunnerResult{
				{stdout: []byte("false|")},
				{stdout: []byte("patched\n")},
				{stdout: []byte("false|")},
				{stdout: []byte("patched\n")},
				{stdout: []byte("")},
				{err: errors.New("rollout timeout")},
				{stdout: []byte("true|true")},
				{stdout: []byte("resumed\n")},
				{stdout: []byte("true|true")},
				{stdout: []byte("resumed\n")},
			},
			wantErrText: "wait for legacy setup-wizard rollout",
		},
		{
			name: "read wizard url fails",
			results: []stubRunnerResult{
				{stdout: []byte("false|")},
				{stdout: []byte("patched\n")},
				{stdout: []byte("false|")},
				{stdout: []byte("patched\n")},
				{stdout: []byte("")},
				{stdout: []byte("")},
				{err: errors.New("missing file")},
				{stdout: []byte("true|true")},
				{stdout: []byte("resumed\n")},
				{stdout: []byte("true|true")},
				{stdout: []byte("resumed\n")},
			},
			wantErrText: "read setup-wizard URL after legacy bootstrap",
		},
		{
			name: "core-pin stays 404 until timeout",
			results: []stubRunnerResult{
				{stdout: []byte("false|")},
				{stdout: []byte("patched\n")},
				{stdout: []byte("false|")},
				{stdout: []byte("patched\n")},
				{stdout: []byte("")},
				{stdout: []byte("")},
				{stdout: []byte(always404Srv.URL + "/?token=abc\n")},
				{stdout: []byte("true|true")},
				{stdout: []byte("resumed\n")},
				{stdout: []byte("true|true")},
				{stdout: []byte("resumed\n")},
			},
			wantErrText: "timed out waiting for setup-wizard /api/updates/core-pin",
			wantIsErr:   context.DeadlineExceeded,
		},
		{
			name: "core-pin unreachable until timeout",
			results: []stubRunnerResult{
				{stdout: []byte("false|")},
				{stdout: []byte("patched\n")},
				{stdout: []byte("false|")},
				{stdout: []byte("patched\n")},
				{stdout: []byte("")},
				{stdout: []byte("")},
				{stdout: []byte(closedURL + "/?token=abc\n")},
				{stdout: []byte("true|true")},
				{stdout: []byte("resumed\n")},
				{stdout: []byte("true|true")},
				{stdout: []byte("resumed\n")},
			},
			wantErrText: "timed out waiting for setup-wizard /api/updates/core-pin",
			wantIsErr:   context.DeadlineExceeded,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			runner := &stubRunner{results: tc.results}
			d, err := NewLimaDriver(LimaDriverConfig{
				LimaCtlPath:        "/bin/limactl",
				LimaHome:           filepath.Join(t.TempDir(), "lima"),
				CoreImagesURL:      lockfileSrv.URL + "/core-images.json",
				HealthPollInterval: 5 * time.Millisecond,
				HealthTimeout:      30 * time.Millisecond,
				Runner:             runner,
				HTTPClient:         lockfileSrv.Client(),
			})
			require.NoError(t, err)

			err = d.BootstrapLegacySetupWizard(t.Context())
			require.ErrorContains(t, err, tc.wantErrText)
			if tc.wantIsErr != nil {
				assert.ErrorIs(t, err, tc.wantIsErr)
			}
			secondToLastCall := runner.calls[len(runner.calls)-3]
			assert.Equal(t, []string{
				"shell", "aerial", "--",
				"sudo", "k3s", "kubectl", "-n", "flux-system",
				"patch", "kustomization", "aerial-core",
				"--type=merge", "-p", legacyBootstrapResumePatch,
			}, secondToLastCall.args)
			lastCall := runner.calls[len(runner.calls)-1]
			assert.Equal(t, []string{
				"shell", "aerial", "--",
				"sudo", "k3s", "kubectl", "-n", "flux-system",
				"patch", "kustomization", "aerial-config",
				"--type=merge", "-p", legacyBootstrapResumePatch,
			}, lastCall.args)
		})
	}
}

func TestLimaDriver_BootstrapLegacySetupWizard_PreservesOperatorSuspension(t *testing.T) {
	t.Parallel()

	const validSHA = "0123456789abcdef0123456789abcdef01234567"
	lockfileSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"tags":{"TAG_AERIAL_SETUP_WIZARD":"` + validSHA + `"}}`))
	}))
	t.Cleanup(lockfileSrv.Close)

	runner := &stubRunner{
		results: []stubRunnerResult{
			{stdout: []byte("true|")},
			{stdout: []byte("true|")},
			{err: errors.New("kubectl failed")},
		},
	}
	d, err := NewLimaDriver(LimaDriverConfig{
		LimaCtlPath:   "/bin/limactl",
		LimaHome:      filepath.Join(t.TempDir(), "lima"),
		CoreImagesURL: lockfileSrv.URL + "/core-images.json",
		Runner:        runner,
		HTTPClient:    lockfileSrv.Client(),
	})
	require.NoError(t, err)

	err = d.BootstrapLegacySetupWizard(t.Context())
	require.ErrorContains(t, err, "bootstrap legacy setup-wizard image")
	require.Len(t, runner.calls, 3)
	assert.Contains(t, runner.calls[0].args, "aerial-config")
	assert.Contains(t, runner.calls[1].args, "aerial-core")
	assert.Contains(t, runner.calls[2].args, "set")
}

func TestLimaDriver_ResumeCoreReconciliation(t *testing.T) {
	t.Parallel()

	t.Run("resumes marked aerial-core and aerial-config kustomizations and clears annotation", func(t *testing.T) {
		t.Parallel()
		runner := &stubRunner{results: []stubRunnerResult{
			{stdout: []byte("true|true")},
			{stdout: []byte("patched\n")},
			{stdout: []byte("true|true")},
			{stdout: []byte("patched\n")},
		}}
		d, err := NewLimaDriver(LimaDriverConfig{
			LimaCtlPath: "/bin/limactl",
			LimaHome:    filepath.Join(t.TempDir(), "lima"),
			Runner:      runner,
		})
		require.NoError(t, err)
		require.NoError(t, d.ResumeCoreReconciliation(t.Context()))
		require.Len(t, runner.calls, 4)
		assert.Contains(t, runner.calls[1].args, "aerial-core")
		assert.Equal(t, legacyBootstrapResumePatch, runner.calls[1].args[len(runner.calls[1].args)-1])
		assert.Contains(t, runner.calls[3].args, "aerial-config")
		assert.Equal(t, legacyBootstrapResumePatch, runner.calls[3].args[len(runner.calls[3].args)-1])
	})

	t.Run("does not resume operator suspension without marker annotation", func(t *testing.T) {
		t.Parallel()
		runner := &stubRunner{results: []stubRunnerResult{
			{stdout: []byte("true|")},
			{stdout: []byte("true|")},
		}}
		d, err := NewLimaDriver(LimaDriverConfig{
			LimaCtlPath: "/bin/limactl",
			LimaHome:    filepath.Join(t.TempDir(), "lima"),
			Runner:      runner,
		})
		require.NoError(t, err)
		require.NoError(t, d.ResumeCoreReconciliation(t.Context()))
		require.Len(t, runner.calls, 2)
	})

	t.Run("ignores missing kustomizations", func(t *testing.T) {
		t.Parallel()
		runner := &stubRunner{results: []stubRunnerResult{
			{stderr: []byte("Error from server (NotFound): kustomizations.kustomize.toolkit.fluxcd.io \"aerial-core\" not found"), err: errors.New("exit status 1")},
			{stderr: []byte("Error from server (NotFound): kustomizations.kustomize.toolkit.fluxcd.io \"aerial-config\" not found"), err: errors.New("exit status 1")},
		}}
		d, err := NewLimaDriver(LimaDriverConfig{
			LimaCtlPath: "/bin/limactl",
			LimaHome:    filepath.Join(t.TempDir(), "lima"),
			Runner:      runner,
		})
		require.NoError(t, err)
		require.NoError(t, d.ResumeCoreReconciliation(t.Context()))
	})

	t.Run("wraps pure state read error with ErrCoreSuspendStateRead and still checks aerial-config", func(t *testing.T) {
		t.Parallel()
		runner := &stubRunner{results: []stubRunnerResult{
			{stderr: []byte("connection refused"), err: errors.New("exit status 1")},
			{stdout: []byte("true|true")},
			{stdout: []byte("patched\n")},
		}}
		d, err := NewLimaDriver(LimaDriverConfig{
			LimaCtlPath: "/bin/limactl",
			LimaHome:    filepath.Join(t.TempDir(), "lima"),
			Runner:      runner,
		})
		require.NoError(t, err)
		err = d.ResumeCoreReconciliation(t.Context())
		require.ErrorIs(t, err, ErrCoreSuspendStateRead)
		assert.ErrorContains(t, err, "read Flux aerial-core suspension state")
		require.Len(t, runner.calls, 3)
		assert.Contains(t, runner.calls[2].args, "aerial-config")
	})

	t.Run("confirmed patch failure takes precedence over ErrCoreSuspendStateRead", func(t *testing.T) {
		t.Parallel()
		runner := &stubRunner{results: []stubRunnerResult{
			{stderr: []byte("api timeout"), err: errors.New("exit status 1")},
			{stdout: []byte("true|true")},
			{stderr: []byte("patch forbidden"), err: errors.New("exit status 1")},
		}}
		d, err := NewLimaDriver(LimaDriverConfig{
			LimaCtlPath: "/bin/limactl",
			LimaHome:    filepath.Join(t.TempDir(), "lima"),
			Runner:      runner,
		})
		require.NoError(t, err)
		err = d.ResumeCoreReconciliation(t.Context())
		require.Error(t, err)
		assert.NotErrorIs(t, err, ErrCoreSuspendStateRead)
		assert.ErrorContains(t, err, "resume Flux aerial-config reconciliation")
		assert.ErrorContains(t, err, "read Flux aerial-core suspension state")
		assert.Contains(t, ManualResumeCoreCmd, "aerial-core")
		assert.Contains(t, ManualResumeCoreCmd, "aerial-config")
		assert.Contains(t, ManualResumeCoreCmd, legacyBootstrapSuspendAnnotation)
	})

	t.Run("wraps non-not-found error and still resumes aerial-config", func(t *testing.T) {
		t.Parallel()
		runner := &stubRunner{results: []stubRunnerResult{
			{stdout: []byte("true|true")},
			{stderr: []byte("connection refused"), err: errors.New("exit status 1")},
			{stdout: []byte("true|true")},
			{stdout: []byte("patched\n")},
		}}
		d, err := NewLimaDriver(LimaDriverConfig{
			LimaCtlPath: "/bin/limactl",
			LimaHome:    filepath.Join(t.TempDir(), "lima"),
			Runner:      runner,
		})
		require.NoError(t, err)
		err = d.ResumeCoreReconciliation(t.Context())
		require.ErrorContains(t, err, "resume Flux aerial-core reconciliation")
		require.Len(t, runner.calls, 4)
		assert.Contains(t, runner.calls[3].args, "aerial-config")
	})
}
