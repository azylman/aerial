package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/services/setup-wizard/internal/clilogin"
	"github.com/azylman/aerial/services/setup-wizard/internal/githubapp"
	"github.com/azylman/aerial/services/setup-wizard/internal/k8sboot"
)

type fakeCLIProcess struct {
	stdoutR *io.PipeReader
	stdoutW *io.PipeWriter
	stderrR *io.PipeReader
	stderrW *io.PipeWriter
	waitCh  chan error
	onStdin func([]byte)
	mu      sync.Mutex
	killed  bool
}

func newFakeCLIProcess() *fakeCLIProcess {
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	return &fakeCLIProcess{
		stdoutR: outR,
		stdoutW: outW,
		stderrR: errR,
		stderrW: errW,
		waitCh:  make(chan error, 1),
	}
}

func (p *fakeCLIProcess) Stdout() io.Reader { return p.stdoutR }
func (p *fakeCLIProcess) Stderr() io.Reader { return p.stderrR }
func (*fakeCLIProcess) CloseStdin() error   { return nil }
func (p *fakeCLIProcess) Wait() error       { return <-p.waitCh }

func (p *fakeCLIProcess) WriteStdin(data []byte) error {
	if p.onStdin != nil {
		p.onStdin(data)
	}
	return nil
}

func (p *fakeCLIProcess) Kill() error {
	p.mu.Lock()
	already := p.killed
	p.killed = true
	p.mu.Unlock()
	if !already {
		if err := p.stdoutW.Close(); err != nil {
			return err
		}
		if err := p.stderrW.Close(); err != nil {
			return err
		}
		select {
		case p.waitCh <- errors.New("killed"):
		default:
		}
	}
	return nil
}

func (p *fakeCLIProcess) finish(err error) {
	if closeErr := p.stdoutW.Close(); closeErr != nil {
		panic(closeErr)
	}
	if closeErr := p.stderrW.Close(); closeErr != nil {
		panic(closeErr)
	}
	select {
	case p.waitCh <- err:
	default:
	}
}

type fakeCLIRunner struct {
	startFn func(ctx context.Context, spec clilogin.CommandSpec) (clilogin.Process, error)
}

func (r fakeCLIRunner) Start(ctx context.Context, spec clilogin.CommandSpec) (clilogin.Process, error) {
	return r.startFn(ctx, spec)
}

func TestServer_CLILogin_EndToEndFirstBootAndPR(t *testing.T) {
	t.Parallel()

	proc := newFakeCLIProcess()
	mgr := clilogin.NewManager(fakeCLIRunner{
		startFn: func(_ context.Context, spec clilogin.CommandSpec) (clilogin.Process, error) {
			proc.onStdin = func(data []byte) {
				if !bytes.HasSuffix(data, []byte("\r")) {
					return
				}
				assert.NoError(t, os.MkdirAll(filepath.Dir(spec.TokenFile), 0o700))
				assert.NoError(t, os.WriteFile(spec.TokenFile, []byte("secret-agy-oauth-value"), 0o600))
				proc.finish(nil)
			}
			go func() {
				_, writeErr := io.WriteString(proc.stdoutW, "Open https://accounts.google.com/o/oauth2/auth?client_id=test\n")
				assert.NoError(t, writeErr)
			}()
			return proc, nil
		},
	}, clilogin.WithTempDir(t.TempDir()))
	t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

	k8s := &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeFirstBoot}}
	gh := &fakeGitHubApp{
		existingFiles: map[string]string{configYAMLPath: "timezone: America/Los_Angeles\n"},
		pr:            githubapp.PRResult{Number: 88, HTMLURL: "https://github.com/o/r/pull/88"},
	}
	s := NewServer(Deps{
		K8s:       k8s,
		GitHubApp: gh,
		CLILogin:  mgr,
	})

	startRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(startRec, newLocalReq(http.MethodPost, "/api/engines/login/start", map[string]any{
		"engine":                 "agy",
		"model":                  "gemini-4-neon-medium",
		"set_default":            true,
		"github_app_id":          11,
		"github_installation_id": 22,
		"github_private_key_pem": "PEM",
		"config_repo_owner":      "o",
		"config_repo_name":       "r",
	}))
	require.Equal(t, http.StatusOK, startRec.Code)

	var started clilogin.SessionView
	require.NoError(t, json.Unmarshal(startRec.Body.Bytes(), &started))
	require.NotEmpty(t, started.ID)

	require.Eventually(t, func() bool {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/engines/login/"+started.ID, nil))
		if rec.Code != http.StatusOK {
			return false
		}
		var v clilogin.SessionView
		return json.Unmarshal(rec.Body.Bytes(), &v) == nil && v.Status == clilogin.StatusAwaitingCode && v.AuthURL != ""
	}, 2*time.Second, 10*time.Millisecond)

	codeRec := httptest.NewRecorder()
	s.Handler().ServeHTTP(codeRec, newLocalReq(http.MethodPost, "/api/engines/login/"+started.ID+"/code", map[string]any{
		"code": "oauth-code-123",
	}))
	require.Equal(t, http.StatusOK, codeRec.Code)

	var finalView clilogin.SessionView
	var finalBody string
	require.Eventually(t, func() bool {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/engines/login/"+started.ID, nil))
		if rec.Code != http.StatusOK {
			return false
		}
		finalBody = rec.Body.String()
		return json.Unmarshal(rec.Body.Bytes(), &finalView) == nil && finalView.Status == clilogin.StatusCompleted
	}, 2*time.Second, 10*time.Millisecond)

	assert.True(t, finalView.Saved)
	assert.Equal(t, "bootstrap_secret", finalView.Storage)
	assert.NotContains(t, finalBody, "secret-agy-oauth-value")
	assert.Equal(t, []byte("secret-agy-oauth-value"), k8s.secrets["ANTIGRAVITY_OAUTH_TOKEN"])
	assert.Contains(t, gh.lastPROpts.Files[configYAMLPath], "engine: agy")
}

func TestServer_CLILogin_CancelAndErrorMappings(t *testing.T) {
	t.Parallel()

	t.Run("unconfigured manager returns 503", func(t *testing.T) {
		t.Parallel()
		s := NewServer(Deps{})
		for _, tc := range []struct {
			method string
			path   string
			body   any
		}{
			{http.MethodPost, "/api/engines/login/start", map[string]any{"engine": "agy"}},
			{http.MethodGet, "/api/engines/login/cli-1", nil},
			{http.MethodPost, "/api/engines/login/cli-1/code", map[string]any{"code": "x"}},
			{http.MethodDelete, "/api/engines/login/cli-1", nil},
		} {
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(tc.method, tc.path, tc.body))
			assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
		}
	})

	t.Run("cancel, not found, bad json, and error status mapping", func(t *testing.T) {
		t.Parallel()
		mgr := clilogin.NewManager(fakeCLIRunner{
			startFn: func(_ context.Context, _ clilogin.CommandSpec) (clilogin.Process, error) {
				return newFakeCLIProcess(), nil
			},
		}, clilogin.WithTempDir(t.TempDir()))
		t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

		s := NewServer(Deps{CLILogin: mgr})

		// Start invalid engine -> 400.
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/login/start", map[string]any{"engine": "nope"}))
		assert.Equal(t, http.StatusBadRequest, rec.Code)

		// Start valid session then cancel via DELETE.
		startRec := httptest.NewRecorder()
		s.Handler().ServeHTTP(startRec, newLocalReq(http.MethodPost, "/api/engines/login/start", map[string]any{"engine": "codex"}))
		require.Equal(t, http.StatusOK, startRec.Code)
		var v clilogin.SessionView
		require.NoError(t, json.Unmarshal(startRec.Body.Bytes(), &v))

		delRec := httptest.NewRecorder()
		s.Handler().ServeHTTP(delRec, newLocalReq(http.MethodDelete, "/api/engines/login/"+v.ID, nil))
		require.Equal(t, http.StatusOK, delRec.Code)
		assert.Contains(t, delRec.Body.String(), `"status":"cancelled"`)

		// Missing session -> 404.
		notFoundRec := httptest.NewRecorder()
		s.Handler().ServeHTTP(notFoundRec, newLocalReq(http.MethodGet, "/api/engines/login/missing", nil))
		assert.Equal(t, http.StatusNotFound, notFoundRec.Code)

		// Delete missing -> 404.
		delMissingRec := httptest.NewRecorder()
		s.Handler().ServeHTTP(delMissingRec, newLocalReq(http.MethodDelete, "/api/engines/login/missing", nil))
		assert.Equal(t, http.StatusNotFound, delMissingRec.Code)

		// Empty code -> 400.
		emptyCodeRec := httptest.NewRecorder()
		s.Handler().ServeHTTP(emptyCodeRec, newLocalReq(http.MethodPost, "/api/engines/login/"+v.ID+"/code", map[string]any{"code": ""}))
		assert.Equal(t, http.StatusBadRequest, emptyCodeRec.Code)

		// Invalid JSON payloads -> 400.
		badStartReq := newLocalReq(http.MethodPost, "/api/engines/login/start", nil)
		badStartReq.Body = io.NopCloser(bytes.NewBufferString("{bad"))
		badStartRec := httptest.NewRecorder()
		s.Handler().ServeHTTP(badStartRec, badStartReq)
		assert.Equal(t, http.StatusBadRequest, badStartRec.Code)

		badCodeReq := newLocalReq(http.MethodPost, "/api/engines/login/"+v.ID+"/code", nil)
		badCodeReq.Body = io.NopCloser(bytes.NewBufferString("{bad"))
		badCodeRec := httptest.NewRecorder()
		s.Handler().ServeHTTP(badCodeRec, badCodeReq)
		assert.Equal(t, http.StatusBadRequest, badCodeRec.Code)

		// Drive 409 Conflict (submitting code to a cancelled agy session) via HTTP.
		agyStartRec := httptest.NewRecorder()
		s.Handler().ServeHTTP(agyStartRec, newLocalReq(http.MethodPost, "/api/engines/login/start", map[string]any{"engine": "agy"}))
		require.Equal(t, http.StatusOK, agyStartRec.Code)
		var agyView clilogin.SessionView
		require.NoError(t, json.Unmarshal(agyStartRec.Body.Bytes(), &agyView))
		agyDelRec := httptest.NewRecorder()
		s.Handler().ServeHTTP(agyDelRec, newLocalReq(http.MethodDelete, "/api/engines/login/"+agyView.ID, nil))
		require.Equal(t, http.StatusOK, agyDelRec.Code)
		conflictRec := httptest.NewRecorder()
		s.Handler().ServeHTTP(conflictRec, newLocalReq(http.MethodPost, "/api/engines/login/"+agyView.ID+"/code", map[string]any{"code": "late-code"}))
		assert.Equal(t, http.StatusConflict, conflictRec.Code)

		// Drive 429 Too Many Requests via HTTP with a single-slot manager.
		limitedMgr := clilogin.NewManager(fakeCLIRunner{
			startFn: func(_ context.Context, _ clilogin.CommandSpec) (clilogin.Process, error) {
				return newFakeCLIProcess(), nil
			},
		}, clilogin.WithMaxActive(1), clilogin.WithTempDir(t.TempDir()))
		t.Cleanup(func() { assert.NoError(t, limitedMgr.Close()) })
		limitedSrv := NewServer(Deps{CLILogin: limitedMgr})
		firstRec := httptest.NewRecorder()
		limitedSrv.Handler().ServeHTTP(firstRec, newLocalReq(http.MethodPost, "/api/engines/login/start", map[string]any{"engine": "codex"}))
		require.Equal(t, http.StatusOK, firstRec.Code)
		secondRec := httptest.NewRecorder()
		limitedSrv.Handler().ServeHTTP(secondRec, newLocalReq(http.MethodPost, "/api/engines/login/start", map[string]any{"engine": "muse"}))
		assert.Equal(t, http.StatusTooManyRequests, secondRec.Code)
	})

	t.Run("preflight rejects login start when infisical is unavailable in day2", func(t *testing.T) {
		t.Parallel()
		mgr := clilogin.NewManager(fakeCLIRunner{
			startFn: func(_ context.Context, _ clilogin.CommandSpec) (clilogin.Process, error) {
				assert.Fail(t, "CLI login process should not start when secret storage is unavailable")
				return newFakeCLIProcess(), nil
			},
		}, clilogin.WithTempDir(t.TempDir()))
		t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

		s := NewServer(Deps{
			K8s:      &fakeK8s{modeInfo: k8sboot.ModeInfo{Mode: k8sboot.ModeDay2}},
			CLILogin: mgr,
		})
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/login/start", map[string]any{"engine": "agy"}))
		assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
		assert.Contains(t, rec.Body.String(), "Secret storage (Infisical) is still starting up")
	})
}

func TestServer_CLILogin_RestartRecovery(t *testing.T) {
	t.Parallel()

	now := time.Now().Unix()
	tests := []struct {
		name           string
		sessionID      string
		persisted      map[string]persistedCLILoginSession
		k8sSecrets     map[string][]byte
		infSecrets     map[string]string
		wantHTTPStatus int
		wantStatus     string
		wantSaved      bool
		wantErrContain string
	}{
		{
			name:      "recovers completed when secret exists in infisical",
			sessionID: "sess-inf",
			persisted: map[string]persistedCLILoginSession{
				"sess-inf": {Engine: "agy", SecretKey: "GEMINI_OAUTH_TOKEN", UpdatedAt: now},
			},
			infSecrets: map[string]string{
				"GEMINI_OAUTH_TOKEN": "tok-inf",
			},
			wantHTTPStatus: http.StatusOK,
			wantStatus:     "completed",
			wantSaved:      true,
		},
		{
			name:      "recovers completed when secret exists in k8s bootstrap secrets",
			sessionID: "sess-k8s",
			persisted: map[string]persistedCLILoginSession{
				"sess-k8s": {Engine: "claude", SecretKey: "CLAUDE_OAUTH_TOKEN", UpdatedAt: now},
			},
			k8sSecrets: map[string][]byte{
				"CLAUDE_OAUTH_TOKEN": []byte("tok-k8s"),
			},
			wantHTTPStatus: http.StatusOK,
			wantStatus:     "completed",
			wantSaved:      true,
		},
		{
			name:      "returns graceful restart failure when secret does not exist",
			sessionID: "sess-lost",
			persisted: map[string]persistedCLILoginSession{
				"sess-lost": {Engine: "codex", SecretKey: "OPENAI_OAUTH_TOKEN", UpdatedAt: now},
			},
			wantHTTPStatus: http.StatusOK,
			wantStatus:     "failed",
			wantSaved:      false,
			wantErrContain: "Setup Wizard restarted during sign-in",
		},
		{
			name:      "expired persisted session returns 404",
			sessionID: "sess-expired",
			persisted: map[string]persistedCLILoginSession{
				"sess-expired": {Engine: "agy", SecretKey: "GEMINI_OAUTH_TOKEN", UpdatedAt: now - 3600},
			},
			wantHTTPStatus: http.StatusNotFound,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			rawSessions, err := json.Marshal(tc.persisted)
			require.NoError(t, err)
			secrets := make(map[string][]byte, len(tc.k8sSecrets))
			maps.Copy(secrets, tc.k8sSecrets)
			k8s := &fakeK8s{
				secrets: secrets,
				wizardState: map[string][]byte{
					cliLoginSessionsKey: rawSessions,
				},
			}
			var inf InfisicalClient
			if tc.infSecrets != nil {
				inf = newFakeSecretInfisical("proj-1", tc.infSecrets)
			}
			mgr := clilogin.NewManager(fakeCLIRunner{}, clilogin.WithTempDir(t.TempDir()))
			t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

			s := NewServer(Deps{
				K8s:                k8s,
				Infisical:          inf,
				InfisicalProjectID: "proj-1",
				CLILogin:           mgr,
			})
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, newLocalReq(http.MethodGet, "/api/engines/login/"+tc.sessionID, nil))
			require.Equal(t, tc.wantHTTPStatus, rec.Code)

			if tc.wantHTTPStatus == http.StatusOK {
				var resp map[string]any
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &resp))
				assert.Equal(t, tc.wantStatus, resp["status"])
				assert.Equal(t, tc.wantSaved, resp["saved"])
				if tc.wantErrContain != "" {
					assert.Contains(t, resp["error"], tc.wantErrContain)
				}
				// Entry should be pruned from K8s wizard state secret.
				var after map[string]persistedCLILoginSession
				require.NoError(t, json.Unmarshal(k8s.wizardState[cliLoginSessionsKey], &after))
				assert.NotContains(t, after, tc.sessionID)
			}
		})
	}
}

func TestServer_CLILogin_StartAndCancelPersistMetadata(t *testing.T) {
	t.Parallel()

	proc := newFakeCLIProcess()
	mgr := clilogin.NewManager(fakeCLIRunner{
		startFn: func(_ context.Context, _ clilogin.CommandSpec) (clilogin.Process, error) {
			return proc, nil
		},
	}, clilogin.WithTempDir(t.TempDir()))
	t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

	k8s := &fakeK8s{
		wizardState: map[string][]byte{
			cliLoginSessionsKey: []byte(`{"old-session":{"engine":"agy","secret_key":"K","updated_at":1}}`),
		},
	}
	s := NewServer(Deps{K8s: k8s, CLILogin: mgr})
	h := s.Handler()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newLocalReq(http.MethodPost, "/api/engines/login/start", map[string]any{"engine": "agy"}))
	require.Equal(t, http.StatusOK, rec.Code)

	var started map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &started))
	id, ok := started["id"].(string)
	require.True(t, ok)
	require.NotEmpty(t, id)

	assert.Empty(t, k8s.secrets)
	var persisted map[string]persistedCLILoginSession
	require.NoError(t, json.Unmarshal(k8s.wizardState[cliLoginSessionsKey], &persisted))
	assert.Contains(t, persisted, id)
	assert.NotContains(t, persisted, "old-session")

	crec := httptest.NewRecorder()
	h.ServeHTTP(crec, newLocalReq(http.MethodDelete, "/api/engines/login/"+id, nil))
	require.Equal(t, http.StatusOK, crec.Code)

	var afterCancel map[string]persistedCLILoginSession
	require.NoError(t, json.Unmarshal(k8s.wizardState[cliLoginSessionsKey], &afterCancel))
	assert.NotContains(t, afterCancel, id)
}
