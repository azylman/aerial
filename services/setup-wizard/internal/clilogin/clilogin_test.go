package clilogin

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeProcess struct {
	stdoutR *io.PipeReader
	stdoutW *io.PipeWriter
	stderrR *io.PipeReader
	stderrW *io.PipeWriter

	mu       sync.Mutex
	stdinBuf bytes.Buffer
	writes   []string
	stdinErr error
	killErr  error
	killed   bool
	waitCh   chan error
	onStdin  func(data []byte)
}

func newFakeProcess() *fakeProcess {
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	return &fakeProcess{
		stdoutR: outR,
		stdoutW: outW,
		stderrR: errR,
		stderrW: errW,
		waitCh:  make(chan error, 1),
	}
}

func (p *fakeProcess) Stdout() io.Reader { return p.stdoutR }
func (p *fakeProcess) Stderr() io.Reader { return p.stderrR }

func (p *fakeProcess) WriteStdin(data []byte) error {
	p.mu.Lock()
	err := p.stdinErr
	cb := p.onStdin
	if err == nil {
		_, _ = p.stdinBuf.Write(data)
		p.writes = append(p.writes, string(data))
	}
	p.mu.Unlock()
	if err != nil {
		return err
	}
	if cb != nil {
		cb(data)
	}
	return nil
}

func (*fakeProcess) CloseStdin() error { return nil }

func (p *fakeProcess) Wait() error {
	return <-p.waitCh
}

func (p *fakeProcess) Kill() error {
	p.mu.Lock()
	already := p.killed
	killErr := p.killErr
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
	return killErr
}

func (p *fakeProcess) finish(err error) {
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

func (p *fakeProcess) stdinText() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stdinBuf.String()
}

func (p *fakeProcess) stdinWrites() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]string, len(p.writes))
	copy(out, p.writes)
	return out
}

type fakeRunner struct {
	mu      sync.Mutex
	startFn func(ctx context.Context, spec CommandSpec) (Process, error)
	specs   []CommandSpec
}

func (r *fakeRunner) Start(ctx context.Context, spec CommandSpec) (Process, error) {
	r.mu.Lock()
	r.specs = append(r.specs, spec)
	fn := r.startFn
	r.mu.Unlock()
	if fn != nil {
		return fn(ctx, spec)
	}
	return newFakeProcess(), nil
}

func TestEngineCommand(t *testing.T) {
	t.Parallel()

	tempHome := filepath.Join(t.TempDir(), "home")
	tests := []struct {
		name       string
		engine     string
		tempHome   string
		wantEngine string
		wantErr    string
	}{
		{
			name:       "agy sets isolated HOME",
			engine:     "agy",
			tempHome:   tempHome,
			wantEngine: "agy",
		},
		{
			name:       "claude normalizes uppercase engine name",
			engine:     " CLAUDE ",
			tempHome:   tempHome,
			wantEngine: "claude",
		},
		{
			name:       "codex sets isolated HOME",
			engine:     "codex",
			tempHome:   tempHome,
			wantEngine: "codex",
		},
		{
			name:       "muse sets isolated HOME",
			engine:     "muse",
			tempHome:   tempHome,
			wantEngine: "muse",
		},
		{
			name:     "unsupported engine",
			engine:   "unknown",
			tempHome: tempHome,
			wantErr:  "unsupported engine",
		},
		{
			name:     "empty tempHome",
			engine:   "agy",
			tempHome: "   ",
			wantErr:  "tempHome is required",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			spec, err := EngineCommand(tc.engine, tc.tempHome)
			if tc.wantErr != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.wantEngine, spec.Engine)
			assert.Contains(t, spec.Env, "HOME="+tc.tempHome)
			if tc.wantEngine == "claude" {
				assert.Equal(t, []string{"auth", "login"}, spec.Args)
				assert.Equal(t, filepath.Join(tc.tempHome, ".claude", ".credentials.json"), spec.TokenFile)
				assert.Equal(t, "CLAUDE_CODE_OAUTH_TOKEN", spec.SecretKey)
				assert.True(t, spec.NeedsCode)
				assert.True(t, spec.UsePTY)
			}
		})
	}
}

func TestParseHelpers(t *testing.T) {
	t.Parallel()

	assert.Equal(t, "hello world", stripANSI("\x1b[32mhello\x1b[0m world"))
	assert.Equal(t, "https://accounts.google.com/o/oauth2/auth?client_id=123", extractAuthURL("agy", "Open https://accounts.google.com/o/oauth2/auth?client_id=123."))
	assert.Equal(t, "https://claude.ai/oauth/authorize?code=1", extractAuthURL("claude", "Visit https://claude.ai/oauth/authorize?code=1"))
	assert.Equal(t, "https://auth.openai.com/codex/device", extractAuthURL("codex", "Go to https://auth.openai.com/codex/device"))
	assert.Equal(t, "https://example.com/device", extractAuthURL("codex", "Fallback https://example.com/device"))
	assert.Equal(t, "https://auth.meta.com/oauth/device/abc", extractAuthURL("muse", "Open https://auth.meta.com/oauth/device/abc)"))
	assert.Equal(t, "https://example.com/meta", extractAuthURL("muse", "Fallback https://example.com/meta"))
	assert.Empty(t, extractAuthURL("other", "https://example.com"))

	assert.Equal(t, "ABCD-1234", extractUserCode("Enter code: ABCD-1234"))
	assert.Equal(t, "WXYZ-56789", extractUserCode("  WXYZ-56789  "))
	assert.Empty(t, extractUserCode("https://auth.openai.com/ABCD-1234"))
	assert.Empty(t, extractUserCode("no code here"))

	assert.Equal(t, "sk-ant-oat01-abcDEF_123-xyz", extractClaudeToken("Token: sk-ant-oat01-abcDEF_123-xyz"))
}

func TestManager_AgyFlow_PersistsAndCleansTempHome(t *testing.T) {
	t.Parallel()

	var capturedHome string
	proc := newFakeProcess()
	runner := &fakeRunner{
		startFn: func(_ context.Context, spec CommandSpec) (Process, error) {
			capturedHome = filepath.Dir(filepath.Dir(filepath.Dir(spec.TokenFile)))
			info, err := os.Stat(capturedHome)
			assert.NoError(t, err)
			assert.Equal(t, os.FileMode(0o700), info.Mode().Perm())

			proc.onStdin = func(data []byte) {
				if !bytes.HasSuffix(data, []byte("\r")) {
					return
				}
				assert.NoError(t, os.MkdirAll(filepath.Dir(spec.TokenFile), 0o700))
				assert.NoError(t, os.WriteFile(spec.TokenFile, []byte("agy-secret-token-xyz\n"), 0o600))
				proc.finish(nil)
			}
			go func() {
				_, writeErr := io.WriteString(proc.stdoutW, "\x1b[36mVisit https://accounts.google.com/o/oauth2/auth?client_id=abc&scope=email\x1b[0m\n")
				assert.NoError(t, writeErr)
			}()
			return proc, nil
		},
	}

	mgr := NewManager(runner, WithTempDir(t.TempDir()), WithNow(func() time.Time {
		return time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	}))
	t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

	var savedEngine, savedKey, savedVal string
	view, err := mgr.Start(t.Context(), StartRequest{
		Engine: "agy",
		OnComplete: func(_ context.Context, engine, secretKey, secretValue string) (CompletionResult, error) {
			savedEngine = engine
			savedKey = secretKey
			savedVal = secretValue
			return CompletionResult{Storage: "infisical", PR: map[string]any{"number": 42}}, nil
		},
	})
	require.NoError(t, err)
	assert.Equal(t, StatusStarting, view.Status)
	assert.True(t, view.NeedsCode)

	require.Eventually(t, func() bool {
		v, getErr := mgr.Get(view.ID)
		return getErr == nil && v.Status == StatusAwaitingCode && v.AuthURL != ""
	}, 2*time.Second, 10*time.Millisecond)

	view, err = mgr.Get(view.ID)
	require.NoError(t, err)
	assert.Equal(t, "https://accounts.google.com/o/oauth2/auth?client_id=abc&scope=email", view.AuthURL)

	submitted, err := mgr.SubmitCode(view.ID, "auth-code-999")
	require.NoError(t, err)
	assert.Equal(t, StatusCompleting, submitted.Status)
	assert.Equal(t, "auth-code-999\r", proc.stdinText())
	assert.Equal(t, []string{"auth-code-999", "\r"}, proc.stdinWrites())

	require.Eventually(t, func() bool {
		v, getErr := mgr.Get(view.ID)
		return getErr == nil && v.Status == StatusCompleted
	}, 2*time.Second, 10*time.Millisecond)

	finalView, err := mgr.Get(view.ID)
	require.NoError(t, err)
	assert.True(t, finalView.Saved)
	assert.Equal(t, "infisical", finalView.Storage)
	assert.Equal(t, "ANTIGRAVITY_OAUTH_TOKEN", finalView.SecretKey)
	assert.Equal(t, "agy", savedEngine)
	assert.Equal(t, "ANTIGRAVITY_OAUTH_TOKEN", savedKey)
	assert.Equal(t, "agy-secret-token-xyz", savedVal)

	rawJSON, err := json.Marshal(finalView)
	require.NoError(t, err)
	assert.NotContains(t, string(rawJSON), "agy-secret-token-xyz")

	_, statErr := os.Stat(capturedHome)
	assert.True(t, os.IsNotExist(statErr))
}

func TestManager_ClaudeFlow_ExtractsCredentialsFile(t *testing.T) {
	t.Parallel()

	const credsJSON = `{"claudeAiOauth":{"accessToken":"sk-ant-oat01-superSecretToken_99","refreshToken":"sk-ant-ort01-superRefresh_88","expiresAt":4102444800000,"scopes":["user:inference","user:profile"]}}`
	proc := newFakeProcess()
	runner := &fakeRunner{
		startFn: func(_ context.Context, spec CommandSpec) (Process, error) {
			proc.onStdin = func(data []byte) {
				if !bytes.HasSuffix(data, []byte("\r")) {
					return
				}
				assert.NoError(t, os.MkdirAll(filepath.Dir(spec.TokenFile), 0o700))
				assert.NoError(t, os.WriteFile(spec.TokenFile, []byte(credsJSON+"\n"), 0o600))
				proc.finish(nil)
			}
			go func() {
				_, writeErr := io.WriteString(proc.stderrW, "Open https://claude.ai/oauth/authorize?client_id=claude\n")
				assert.NoError(t, writeErr)
			}()
			return proc, nil
		},
	}

	mgr := NewManager(runner, WithTempDir(t.TempDir()))
	t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

	var gotKey, gotVal string
	view, err := mgr.Start(t.Context(), StartRequest{
		Engine: "claude",
		OnComplete: func(_ context.Context, _, secretKey, secretValue string) (CompletionResult, error) {
			gotKey = secretKey
			gotVal = secretValue
			return CompletionResult{Storage: "bootstrap_secret"}, nil
		},
	})
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		v, getErr := mgr.Get(view.ID)
		return getErr == nil && v.Status == StatusAwaitingCode
	}, 2*time.Second, 10*time.Millisecond)

	_, err = mgr.SubmitCode(view.ID, "code-123")
	require.NoError(t, err)
	assert.Equal(t, "code-123\r", proc.stdinText())
	assert.Equal(t, []string{"code-123", "\r"}, proc.stdinWrites())

	require.Eventually(t, func() bool {
		v, getErr := mgr.Get(view.ID)
		return getErr == nil && v.Status == StatusCompleted
	}, 2*time.Second, 10*time.Millisecond)

	assert.Equal(t, "CLAUDE_CODE_OAUTH_TOKEN", gotKey)
	assert.JSONEq(t, credsJSON, gotVal)
}

func TestManager_CodexAndMuseDeviceFlows(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		engine    string
		line1     string
		line2     string
		wantURL   string
		wantCode  string
		wantKey   string
		authValue string
	}{
		{
			name:      "codex device auth",
			engine:    "codex",
			line1:     "Visit https://auth.openai.com/codex/device to sign in",
			line2:     "Enter code: ABCD-EFGH",
			wantURL:   "https://auth.openai.com/codex/device",
			wantCode:  "ABCD-EFGH",
			wantKey:   "CODEX_AUTH_JSON",
			authValue: `{"access_token":"codex-tok"}`,
		},
		{
			name:      "muse device auth",
			engine:    "muse",
			line1:     "Go to https://auth.meta.com/oauth/device/verify",
			line2:     "  META-9876  ",
			wantURL:   "https://auth.meta.com/oauth/device/verify",
			wantCode:  "META-9876",
			wantKey:   "MUSE_AUTH_JSON",
			authValue: `{"access_token":"muse-tok"}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			readyCh := make(chan struct{})
			proc := newFakeProcess()
			runner := &fakeRunner{
				startFn: func(_ context.Context, spec CommandSpec) (Process, error) {
					go func() {
						_, writeErr := io.WriteString(proc.stdoutW, tc.line1+"\n"+tc.line2+"\n")
						assert.NoError(t, writeErr)
						<-readyCh
						assert.NoError(t, os.MkdirAll(filepath.Dir(spec.TokenFile), 0o700))
						assert.NoError(t, os.WriteFile(spec.TokenFile, []byte(tc.authValue), 0o600))
						proc.finish(nil)
					}()
					return proc, nil
				},
			}

			mgr := NewManager(runner, WithTempDir(t.TempDir()))
			t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

			var gotKey, gotVal string
			view, err := mgr.Start(t.Context(), StartRequest{
				Engine: tc.engine,
				OnComplete: func(_ context.Context, _, secretKey, secretValue string) (CompletionResult, error) {
					gotKey = secretKey
					gotVal = secretValue
					return CompletionResult{Storage: "infisical"}, nil
				},
			})
			require.NoError(t, err)

			require.Eventually(t, func() bool {
				v, getErr := mgr.Get(view.ID)
				return getErr == nil && v.Status == StatusAwaitingBrowser && v.AuthURL == tc.wantURL && v.UserCode == tc.wantCode
			}, 2*time.Second, 10*time.Millisecond)

			_, err = mgr.SubmitCode(view.ID, "unused")
			require.ErrorIs(t, err, ErrCodeNotNeeded)

			close(readyCh)
			require.Eventually(t, func() bool {
				v, getErr := mgr.Get(view.ID)
				return getErr == nil && v.Status == StatusCompleted
			}, 2*time.Second, 10*time.Millisecond)

			assert.Equal(t, tc.wantKey, gotKey)
			assert.Equal(t, tc.authValue, gotVal)
		})
	}
}

func TestManager_LimitsCancelAndErrors(t *testing.T) {
	t.Parallel()

	t.Run("max active sessions and cancel", func(t *testing.T) {
		t.Parallel()
		mgr := NewManager(&fakeRunner{}, WithMaxActive(2), WithTempDir(t.TempDir()))
		t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

		v1, err := mgr.Start(t.Context(), StartRequest{Engine: "codex"})
		require.NoError(t, err)
		v2, err := mgr.Start(t.Context(), StartRequest{Engine: "muse"})
		require.NoError(t, err)
		_, err = mgr.Start(t.Context(), StartRequest{Engine: "agy"})
		require.ErrorIs(t, err, ErrTooManySessions)

		cancelled, err := mgr.Cancel(v1.ID)
		require.NoError(t, err)
		assert.Equal(t, StatusCancelled, cancelled.Status)

		// Cancelling again is idempotent.
		again, err := mgr.Cancel(v1.ID)
		require.NoError(t, err)
		assert.Equal(t, StatusCancelled, again.Status)

		// Now a slot is free.
		v3, err := mgr.Start(t.Context(), StartRequest{Engine: "claude"})
		require.NoError(t, err)
		assert.NotEmpty(t, v3.ID)
		assert.NotEmpty(t, v2.ID)
	})

	t.Run("not found and validation errors", func(t *testing.T) {
		t.Parallel()
		mgr := NewManager(&fakeRunner{}, WithTempDir(t.TempDir()))
		t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

		_, err := mgr.Get("missing")
		require.ErrorIs(t, err, ErrSessionNotFound)

		_, err = mgr.Cancel("missing")
		require.ErrorIs(t, err, ErrSessionNotFound)

		_, err = mgr.SubmitCode("missing", "")
		require.ErrorIs(t, err, ErrEmptyCode)

		_, err = mgr.SubmitCode("missing", "abc")
		require.ErrorIs(t, err, ErrSessionNotFound)

		_, err = mgr.Start(t.Context(), StartRequest{Engine: "invalid"})
		require.Error(t, err)

		cancelledCtx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err = mgr.Start(cancelledCtx, StartRequest{Engine: "agy"})
		require.Error(t, err)
	})

	t.Run("close prevents new sessions", func(t *testing.T) {
		t.Parallel()
		mgr := NewManager(&fakeRunner{}, WithTempDir(t.TempDir()))
		_, err := mgr.Start(t.Context(), StartRequest{Engine: "codex"})
		require.NoError(t, err)
		require.NoError(t, mgr.Close())
		require.NoError(t, mgr.Close())

		_, err = mgr.Start(t.Context(), StartRequest{Engine: "codex"})
		require.ErrorIs(t, err, ErrManagerClosed)

		// Closing while runner.Start is in flight rejects the new session cleanly.
		var raceMgr *Manager
		raceRunner := &fakeRunner{
			startFn: func(_ context.Context, _ CommandSpec) (Process, error) {
				assert.NoError(t, raceMgr.Close())
				return newFakeProcess(), nil
			},
		}
		raceMgr = NewManager(raceRunner, WithTempDir(t.TempDir()))
		_, err = raceMgr.Start(t.Context(), StartRequest{Engine: "codex"})
		require.ErrorIs(t, err, ErrManagerClosed)
	})

	t.Run("runner start failure cleans up", func(t *testing.T) {
		t.Parallel()
		runner := &fakeRunner{
			startFn: func(_ context.Context, _ CommandSpec) (Process, error) {
				return nil, errors.New("exec failed")
			},
		}
		mgr := NewManager(runner, WithTempDir(t.TempDir()))
		t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

		_, err := mgr.Start(t.Context(), StartRequest{Engine: "agy"})
		require.Error(t, err)
		assert.ErrorContains(t, err, "exec failed")
	})

	t.Run("submit code on terminal session and stdin error", func(t *testing.T) {
		t.Parallel()
		proc := newFakeProcess()
		proc.stdinErr = errors.New("broken pipe")
		runner := &fakeRunner{
			startFn: func(_ context.Context, _ CommandSpec) (Process, error) {
				return proc, nil
			},
		}
		mgr := NewManager(runner, WithTempDir(t.TempDir()))
		t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

		v, err := mgr.Start(t.Context(), StartRequest{Engine: "agy"})
		require.NoError(t, err)

		_, err = mgr.SubmitCode(v.ID, "code")
		require.Error(t, err)
		assert.ErrorContains(t, err, "broken pipe")

		_, err = mgr.Cancel(v.ID)
		require.NoError(t, err)
		_, err = mgr.SubmitCode(v.ID, "code")
		require.ErrorIs(t, err, ErrSessionNotActive)
	})
}

func TestManager_FailureModes(t *testing.T) {
	t.Parallel()

	t.Run("timeout marks session failed", func(t *testing.T) {
		t.Parallel()
		runner := &fakeRunner{
			startFn: func(ctx context.Context, _ CommandSpec) (Process, error) {
				p := newFakeProcess()
				go func() {
					<-ctx.Done()
					p.finish(ctx.Err())
				}()
				return p, nil
			},
		}
		mgr := NewManager(runner, WithTTL(20*time.Millisecond), WithTempDir(t.TempDir()))
		t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

		v, err := mgr.Start(t.Context(), StartRequest{Engine: "codex"})
		require.NoError(t, err)

		require.Eventually(t, func() bool {
			got, getErr := mgr.Get(v.ID)
			return getErr == nil && got.Status == StatusFailed && strings.Contains(got.Error, "timed out")
		}, 2*time.Second, 10*time.Millisecond)
	})

	t.Run("process exit error marks session failed", func(t *testing.T) {
		t.Parallel()
		runner := &fakeRunner{
			startFn: func(_ context.Context, _ CommandSpec) (Process, error) {
				p := newFakeProcess()
				p.finish(errors.New("exit status 1"))
				return p, nil
			},
		}
		mgr := NewManager(runner, WithTempDir(t.TempDir()))
		t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

		v, err := mgr.Start(t.Context(), StartRequest{Engine: "codex"})
		require.NoError(t, err)

		require.Eventually(t, func() bool {
			got, getErr := mgr.Get(v.ID)
			return getErr == nil && got.Status == StatusFailed && strings.Contains(got.Error, "exit status 1")
		}, 2*time.Second, 10*time.Millisecond)
	})

	t.Run("missing token file marks session failed", func(t *testing.T) {
		t.Parallel()
		runner := &fakeRunner{
			startFn: func(_ context.Context, _ CommandSpec) (Process, error) {
				p := newFakeProcess()
				p.finish(nil)
				return p, nil
			},
		}
		mgr := NewManager(runner, WithTempDir(t.TempDir()))
		t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

		v1, err := mgr.Start(t.Context(), StartRequest{Engine: "codex"})
		require.NoError(t, err)
		require.Eventually(t, func() bool {
			got, getErr := mgr.Get(v1.ID)
			return getErr == nil && got.Status == StatusFailed && strings.Contains(got.Error, "read extracted credential file")
		}, 2*time.Second, 10*time.Millisecond)

		v2, err := mgr.Start(t.Context(), StartRequest{Engine: "claude"})
		require.NoError(t, err)
		require.Eventually(t, func() bool {
			got, getErr := mgr.Get(v2.ID)
			return getErr == nil && got.Status == StatusFailed && strings.Contains(got.Error, "read extracted credential file")
		}, 2*time.Second, 10*time.Millisecond)
	})

	t.Run("invalid claude credentials file marks session failed", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name    string
			content string
			wantErr string
		}{
			{name: "not json", content: "not-json", wantErr: "not valid JSON"},
			{name: "missing accessToken", content: `{"claudeAiOauth":{}}`, wantErr: "missing claudeAiOauth.accessToken"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				runner := &fakeRunner{
					startFn: func(_ context.Context, spec CommandSpec) (Process, error) {
						p := newFakeProcess()
						go func() {
							assert.NoError(t, os.MkdirAll(filepath.Dir(spec.TokenFile), 0o700))
							assert.NoError(t, os.WriteFile(spec.TokenFile, []byte(tc.content), 0o600))
							p.finish(nil)
						}()
						return p, nil
					},
				}
				mgr := NewManager(runner, WithTempDir(t.TempDir()))
				t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

				v, err := mgr.Start(t.Context(), StartRequest{Engine: "claude"})
				require.NoError(t, err)
				require.Eventually(t, func() bool {
					got, getErr := mgr.Get(v.ID)
					return getErr == nil && got.Status == StatusFailed && strings.Contains(got.Error, tc.wantErr)
				}, 2*time.Second, 10*time.Millisecond)
			})
		}
	})

	t.Run("extractSecret stdout fallback when TokenFile is empty", func(t *testing.T) {
		t.Parallel()
		_, err := extractSecret(&session{spec: CommandSpec{Engine: engineClaude}})
		require.ErrorContains(t, err, "no oauth token found")
		tok, err := extractSecret(&session{spec: CommandSpec{Engine: engineClaude}, claudeToken: "sk-ant-oat01-legacy"})
		require.NoError(t, err)
		assert.Equal(t, "sk-ant-oat01-legacy", tok)
	})

	t.Run("onComplete error marks session failed", func(t *testing.T) {
		t.Parallel()
		const credsJSON = `{"claudeAiOauth":{"accessToken":"sk-ant-oat01-token123"}}`
		runner := &fakeRunner{
			startFn: func(_ context.Context, spec CommandSpec) (Process, error) {
				p := newFakeProcess()
				go func() {
					assert.NoError(t, os.MkdirAll(filepath.Dir(spec.TokenFile), 0o700))
					assert.NoError(t, os.WriteFile(spec.TokenFile, []byte(credsJSON), 0o600))
					p.finish(nil)
				}()
				return p, nil
			},
		}
		mgr := NewManager(runner, WithTempDir(t.TempDir()))
		t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

		v, err := mgr.Start(t.Context(), StartRequest{
			Engine: "claude",
			OnComplete: func(_ context.Context, _, _, _ string) (CompletionResult, error) {
				return CompletionResult{}, errors.New("infisical unavailable")
			},
		})
		require.NoError(t, err)

		require.Eventually(t, func() bool {
			got, getErr := mgr.Get(v.ID)
			return getErr == nil && got.Status == StatusFailed && strings.Contains(got.Error, "infisical unavailable")
		}, 2*time.Second, 10*time.Millisecond)
	})
}

func TestHelperProcess(t *testing.T) {
	if os.Getenv("GO_WANT_HELPER_PROCESS") != "1" {
		t.Parallel()
		return
	}
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		os.Exit(2)
	}
	if _, writeErr := os.Stdout.WriteString("got:" + strings.TrimSpace(line) + "\n"); writeErr != nil {
		os.Exit(3)
	}
	os.Exit(0)
}

func TestManager_CancelAfterSubmitCode(t *testing.T) {
	t.Parallel()
	runner := &fakeRunner{
		startFn: func(_ context.Context, spec CommandSpec) (Process, error) {
			p := newFakeProcess()
			if spec.Engine == engineAgy {
				go func() {
					_, writeErr := io.WriteString(p.stdoutW, "Open https://accounts.google.com/o/oauth2/auth?client_id=hang\n")
					assert.NoError(t, writeErr)
				}()
			}
			return p, nil
		},
	}
	mgr := NewManager(runner, WithMaxActive(1), WithTempDir(t.TempDir()))
	t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

	v, err := mgr.Start(t.Context(), StartRequest{Engine: "agy"})
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		got, getErr := mgr.Get(v.ID)
		return getErr == nil && got.Status == StatusAwaitingCode
	}, 2*time.Second, 10*time.Millisecond)

	submitted, err := mgr.SubmitCode(v.ID, "expired-code")
	require.NoError(t, err)
	assert.Equal(t, StatusCompleting, submitted.Status)

	cancelled, err := mgr.Cancel(v.ID)
	require.NoError(t, err)
	assert.Equal(t, StatusCancelled, cancelled.Status)

	// Active slot is freed after cancellation.
	v2, err := mgr.Start(t.Context(), StartRequest{Engine: "codex"})
	require.NoError(t, err)
	assert.NotEmpty(t, v2.ID)
}

func TestManager_ExecRunnerAndTerminalGuards(t *testing.T) {
	t.Parallel()

	t.Run("cancel during OnComplete is a no-op and preserves completion", func(t *testing.T) {
		t.Parallel()
		entered := make(chan struct{})
		release := make(chan struct{})
		runner := &fakeRunner{
			startFn: func(_ context.Context, spec CommandSpec) (Process, error) {
				p := newFakeProcess()
				go func() {
					assert.NoError(t, os.MkdirAll(filepath.Dir(spec.TokenFile), 0o700))
					assert.NoError(t, os.WriteFile(spec.TokenFile, []byte(`{"claudeAiOauth":{"accessToken":"sk-ant-oat01-raceToken"}}`), 0o600))
					p.finish(nil)
				}()
				return p, nil
			},
		}
		mgr := NewManager(runner, WithTempDir(t.TempDir()))
		t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

		v, err := mgr.Start(t.Context(), StartRequest{
			Engine: "claude",
			OnComplete: func(_ context.Context, _, _, _ string) (CompletionResult, error) {
				close(entered)
				<-release
				return CompletionResult{Storage: "infisical"}, nil
			},
		})
		require.NoError(t, err)

		<-entered
		cancelled, err := mgr.Cancel(v.ID)
		require.NoError(t, err)
		assert.Equal(t, StatusCompleting, cancelled.Status)

		close(release)
		require.Eventually(t, func() bool {
			got, getErr := mgr.Get(v.ID)
			return getErr == nil && got.Status == StatusCompleted
		}, 2*time.Second, 10*time.Millisecond)

		finalView, err := mgr.Get(v.ID)
		require.NoError(t, err)
		assert.True(t, finalView.Saved)
		assert.Equal(t, "infisical", finalView.Storage)
	})

	t.Run("execProcessRunner wires stdin stdout and wait hermetically", func(t *testing.T) {
		t.Parallel()
		exe, err := os.Executable()
		require.NoError(t, err)

		proc, err := (execProcessRunner{}).Start(t.Context(), CommandSpec{
			Path: exe,
			Args: []string{"-test.run=^TestHelperProcess$"},
			Env:  []string{"GO_WANT_HELPER_PROCESS=1", "GOCOVERDIR=" + t.TempDir()},
		})
		require.NoError(t, err)
		require.NoError(t, proc.WriteStdin([]byte("hello\n")))
		require.NoError(t, proc.CloseStdin())
		out, err := io.ReadAll(proc.Stdout())
		require.NoError(t, err)
		errOut, err := io.ReadAll(proc.Stderr())
		require.NoError(t, err)
		require.NoError(t, proc.Wait())
		assert.Equal(t, "got:hello\n", string(out))
		assert.Empty(t, string(errOut))
		assert.Error(t, proc.WriteStdin([]byte("after-close")))
		assert.NoError(t, (&execProcess{cmd: &exec.Cmd{}}).Kill())
		assert.Error(t, proc.Kill())

		_, err = (execProcessRunner{}).Start(t.Context(), CommandSpec{})
		require.Error(t, err)
	})

	t.Run("terminal guards and invalid temp dir", func(t *testing.T) {
		t.Parallel()
		mgr := NewManager(nil)
		t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

		badDirMgr := NewManager(&fakeRunner{}, WithTempDir(filepath.Join(t.TempDir(), "missing", "parent")))
		t.Cleanup(func() { assert.NoError(t, badDirMgr.Close()) })
		_, err := badDirMgr.Start(t.Context(), StartRequest{Engine: "agy"})
		require.Error(t, err)

		termSess := &session{
			spec: CommandSpec{Engine: "agy", NeedsCode: true},
			view: SessionView{Status: StatusCancelled},
		}
		mgr.consumeStream(termSess, nil)
		mgr.parseLine(termSess, "   ")
		mgr.parseLine(termSess, "https://accounts.google.com/o/oauth2/auth?client_id=1")
		mgr.markFailed(termSess, "ignored")
		assert.Equal(t, StatusCancelled, termSess.snapshot().Status)
		assert.Empty(t, termSess.snapshot().AuthURL)

		// Context cancellation inside runSession transitions active session to cancelled.
		cancelCtx, cancelFn := context.WithCancel(t.Context())
		cancelFn()
		cancelProc := newFakeProcess()
		cancelProc.finish(context.Canceled)
		cancelSess := &session{
			spec:     CommandSpec{Engine: engineCodex},
			tempHome: t.TempDir(),
			proc:     cancelProc,
			cancel:   cancelFn,
			view:     SessionView{ID: "cli-cancel", Engine: engineCodex, Status: StatusStarting},
		}
		mgr.wg.Add(1)
		mgr.runSession(cancelCtx, cancelSess)
		assert.Equal(t, StatusCancelled, cancelSess.snapshot().Status)
	})

	t.Run("empty token file marks session failed", func(t *testing.T) {
		t.Parallel()
		runner := &fakeRunner{
			startFn: func(_ context.Context, spec CommandSpec) (Process, error) {
				p := newFakeProcess()
				go func() {
					assert.NoError(t, os.MkdirAll(filepath.Dir(spec.TokenFile), 0o700))
					assert.NoError(t, os.WriteFile(spec.TokenFile, []byte("   \n"), 0o600))
					p.finish(nil)
				}()
				return p, nil
			},
		}
		mgr := NewManager(runner, WithTempDir(t.TempDir()))
		t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

		v, err := mgr.Start(t.Context(), StartRequest{Engine: "codex"})
		require.NoError(t, err)
		require.Eventually(t, func() bool {
			got, getErr := mgr.Get(v.ID)
			return getErr == nil && got.Status == StatusFailed && strings.Contains(got.Error, "empty")
		}, 2*time.Second, 10*time.Millisecond)
	})
}

func TestStripANSI_PTYSequences(t *testing.T) {
	t.Parallel()
	raw := "\x1b[?25l\x1b]8;;https://claude.ai/oauth/authorize?x=1\x07https://claude.ai/oauth/authorize?x=1\x1b]8;;\x07\r\n"
	assert.Equal(t, "https://claude.ai/oauth/authorize?x=1\n", stripANSI(raw))
}

func TestExecProcessRunner_PTY(t *testing.T) {
	t.Parallel()
	if _, err := os.Stat("/dev/ptmx"); err != nil {
		t.Skip("pty device unavailable in sandbox")
	}
	exe, err := os.Executable()
	require.NoError(t, err)

	proc, err := (execProcessRunner{}).Start(t.Context(), CommandSpec{
		Path:   exe,
		Args:   []string{"-test.run=^TestHelperProcess$"},
		Env:    []string{"GO_WANT_HELPER_PROCESS=1", "GOCOVERDIR=" + t.TempDir()},
		UsePTY: true,
	})
	require.NoError(t, err)
	assert.Nil(t, proc.Stderr())
	require.NoError(t, proc.WriteStdin([]byte("hello\n")))
	require.NoError(t, proc.CloseStdin())

	var buf bytes.Buffer
	scanner := bufio.NewScanner(proc.Stdout())
	for scanner.Scan() {
		buf.WriteString(stripANSI(scanner.Text()))
		buf.WriteByte('\n')
	}
	require.NoError(t, proc.Wait())
	assert.Contains(t, buf.String(), "got:hello")

	_, err = (execProcessRunner{}).Start(t.Context(), CommandSpec{UsePTY: true})
	require.Error(t, err)
}

func TestExecProcessRunner_PTYErrors(t *testing.T) {
	t.Parallel()

	failOpener := execProcessRunner{
		openPTYFn: func() (*os.File, *os.File, error) {
			return nil, nil, errors.New("pty unavailable")
		},
	}
	_, err := failOpener.Start(t.Context(), CommandSpec{Path: "/nonexistent", UsePTY: true})
	require.ErrorContains(t, err, "pty unavailable")

	badStartRunner := execProcessRunner{
		openPTYFn: func() (*os.File, *os.File, error) {
			pr, pw, pipeErr := os.Pipe()
			return pw, pr, pipeErr
		},
	}
	_, err = badStartRunner.Start(t.Context(), CommandSpec{Path: "/nonexistent-binary-for-test", UsePTY: true})
	require.ErrorContains(t, err, "start cli process in pty")
}

func TestEngineCommand_ForwardsSSLCertFile(t *testing.T) {
	t.Setenv("SSL_CERT_FILE", "/etc/ssl/certs/ca-certificates.crt")
	spec, err := EngineCommand("agy", "/tmp/test-home")
	require.NoError(t, err)
	assert.Contains(t, spec.Env, "SSL_CERT_FILE=/etc/ssl/certs/ca-certificates.crt")
}

func TestCloseFile_LogsWarningOnClosedFile(t *testing.T) {
	var logBuf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	closeFile(nil)
	assert.Empty(t, logBuf.String())

	p := filepath.Join(t.TempDir(), "sample")
	require.NoError(t, os.WriteFile(p, []byte("x"), 0o600))
	f, err := os.Open(p)
	require.NoError(t, err)
	closeFile(f)
	assert.Empty(t, logBuf.String())

	closeFile(f)
	assert.Contains(t, logBuf.String(), "level=WARN")
	assert.Contains(t, logBuf.String(), "file already closed")
}

func TestManager_CancelLogsKillError(t *testing.T) {
	var logBuf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	proc := newFakeProcess()
	proc.killErr = errors.New("kill failed")
	runner := &fakeRunner{
		startFn: func(_ context.Context, _ CommandSpec) (Process, error) {
			return proc, nil
		},
	}
	mgr := NewManager(runner, WithTempDir(t.TempDir()))
	t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

	v, err := mgr.Start(t.Context(), StartRequest{Engine: "codex"})
	require.NoError(t, err)
	_, err = mgr.Cancel(v.ID)
	require.NoError(t, err)
	assert.Contains(t, logBuf.String(), "level=WARN")
	assert.Contains(t, logBuf.String(), "kill failed")
}

func TestSanitizeDiagnosticLine(t *testing.T) {
	t.Parallel()

	longInput := strings.Repeat("x", maxDiagLineRunes+25)
	tests := []struct {
		name          string
		line          string
		submittedCode string
		want          string
	}{
		{
			name: "blank line dropped",
			line: "   \t  ",
			want: "",
		},
		{
			name: "prompt boilerplate dropped",
			line: "Waiting for authentication (timeout 60s)...",
			want: "",
		},
		{
			name:          "pure echoed auth code dropped",
			line:          "  4/0Asecret-auth-code  ",
			submittedCode: "4/0Asecret-auth-code",
			want:          "",
		},
		{
			name:          "inline auth code redacted",
			line:          "Error: rejected 4/0Asecret-auth-code by provider",
			submittedCode: "4/0Asecret-auth-code",
			want:          "Error: rejected [REDACTED] by provider",
		},
		{
			name: "oauth tokens and bearer redacted",
			line: `Error: Bearer tok123 ya29.abc-123 1//ref_tok {"access_token":"secret"} code=4/0Axyz`,
			want: `Error: [REDACTED] [REDACTED] [REDACTED] {[REDACTED]} [REDACTED]`,
		},
		{
			name: "claude camelCase tokens and refresh token redacted",
			line: `Error: sk-ant-ort01-ref123 {"accessToken":"secA","refreshToken":"secR"}`,
			want: `Error: [REDACTED] {[REDACTED],[REDACTED]}`,
		},
		{
			name: "overlong line truncated",
			line: longInput,
			want: strings.Repeat("x", maxDiagLineRunes) + "...",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, sanitizeDiagnosticLine(tc.line, tc.submittedCode))
		})
	}
}

func TestFormatFailureDetail(t *testing.T) {
	t.Parallel()

	longErr1 := "error: " + strings.Repeat("a", 200)
	longErr2 := "failed: " + strings.Repeat("b", 200)
	tests := []struct {
		name string
		tail []string
		want string
	}{
		{
			name: "empty tail",
			tail: nil,
			want: "",
		},
		{
			name: "prefers error lines and deduplicates case-insensitively",
			tail: []string{
				"Connecting...",
				"Error: authentication failed: invalid_grant",
				"error: authentication failed: invalid_grant",
				"error: authentication failed or timed out",
				"done",
			},
			want: "Error: authentication failed: invalid_grant | error: authentication failed or timed out",
		},
		{
			name: "keeps last two matching error lines",
			tail: []string{
				"error: first",
				"error: second",
				"error: third",
			},
			want: "error: second | error: third",
		},
		{
			name: "falls back to last two lines when no error keyword matches",
			tail: []string{"step 1", "step 2", "step 3"},
			want: "step 2 | step 3",
		},
		{
			name: "truncates overlong combined detail",
			tail: []string{longErr1, longErr2},
			want: (longErr1 + " | " + longErr2)[:maxDiagDetailSize] + "...",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, formatFailureDetail(tc.tail))
		})
	}
}

func TestManager_FailureSurfacesSanitizedCLIError(t *testing.T) {
	t.Parallel()

	proc := newFakeProcess()
	runner := &fakeRunner{
		startFn: func(_ context.Context, _ CommandSpec) (Process, error) {
			return proc, nil
		},
	}
	mgr := NewManager(runner, WithTempDir(t.TempDir()))
	t.Cleanup(func() { assert.NoError(t, mgr.Close()) })

	started, err := mgr.Start(t.Context(), StartRequest{Engine: "agy"})
	require.NoError(t, err)

	_, err = io.WriteString(proc.stdoutW, "Authentication required. Please visit the URL to log in:\nhttps://accounts.google.com/o/oauth2/auth?client_id=test\nWaiting for authentication (timeout 60s)...\nOr, paste the authorization code here and press Enter:\n")
	require.NoError(t, err)

	require.Eventually(t, func() bool {
		v, getErr := mgr.Get(started.ID)
		return getErr == nil && v.Status == StatusAwaitingCode
	}, 2*time.Second, 10*time.Millisecond)

	_, err = mgr.SubmitCode(started.ID, "4/0A-secret-code-12345")
	require.NoError(t, err)

	_, err = io.WriteString(proc.stdoutW, "4/0A-secret-code-12345\n")
	require.NoError(t, err)
	_, err = io.WriteString(proc.stderrW, "Error: authentication failed: token exchange failed: oauth2: \"invalid_grant\" for 4/0A-secret-code-12345\nerror: authentication failed or timed out\n")
	require.NoError(t, err)
	proc.finish(errors.New("exit status 1"))

	var finalView SessionView
	require.Eventually(t, func() bool {
		v, getErr := mgr.Get(started.ID)
		if getErr != nil || v.Status != StatusFailed {
			return false
		}
		finalView = v
		return true
	}, 2*time.Second, 10*time.Millisecond)

	assert.Contains(t, finalView.Error, "login command failed: exit status 1:")
	assert.Contains(t, finalView.Error, `oauth2: "invalid_grant"`)
	assert.Contains(t, finalView.Error, "[REDACTED]")
	assert.NotContains(t, finalView.Error, "4/0A-secret-code-12345")
}

func TestAppendBounded(t *testing.T) {
	t.Parallel()

	var lines []string
	for range maxOutputTail + 3 {
		lines = appendBounded(lines, "line", maxOutputTail)
	}
	assert.Len(t, lines, maxOutputTail)
}

func TestWriteSubmittedCode_NonPTYAndPTYBranches(t *testing.T) {
	t.Parallel()

	t.Run("non-pty writes single newline chunk", func(t *testing.T) {
		t.Parallel()
		proc := newFakeProcess()
		mgr := NewManager(&fakeRunner{}, WithPTYSubmitDelay(0))
		sess := &session{spec: CommandSpec{UsePTY: false}, proc: proc, done: t.Context().Done()}
		require.NoError(t, mgr.writeSubmittedCode(sess, "s1", "abc"))
		assert.Equal(t, []string{"abc\n"}, proc.stdinWrites())
	})

	t.Run("non-pty propagates write error", func(t *testing.T) {
		t.Parallel()
		proc := newFakeProcess()
		proc.stdinErr = errors.New("broken pipe")
		mgr := NewManager(&fakeRunner{})
		sess := &session{spec: CommandSpec{UsePTY: false}, proc: proc, done: t.Context().Done()}
		err := mgr.writeSubmittedCode(sess, "s2", "abc")
		assert.ErrorContains(t, err, "submit authorization code")
	})

	t.Run("pty cancels during enter delay", func(t *testing.T) {
		t.Parallel()
		proc := newFakeProcess()
		ctx, cancel := context.WithCancel(t.Context())
		proc.onStdin = func(_ []byte) { cancel() }
		mgr := NewManager(&fakeRunner{}, WithPTYSubmitDelay(time.Second))
		sess := &session{spec: CommandSpec{UsePTY: true}, proc: proc, done: ctx.Done()}
		err := mgr.writeSubmittedCode(sess, "s3", "abc")
		assert.ErrorIs(t, err, ErrSessionNotActive)
		assert.Equal(t, []string{"abc"}, proc.stdinWrites())
	})

	t.Run("pty propagates enter write error", func(t *testing.T) {
		t.Parallel()
		proc := newFakeProcess()
		proc.onStdin = func(_ []byte) {
			proc.mu.Lock()
			proc.stdinErr = errors.New("closed")
			proc.mu.Unlock()
		}
		mgr := NewManager(&fakeRunner{}, WithPTYSubmitDelay(0))
		sess := &session{spec: CommandSpec{UsePTY: true}, proc: proc, done: t.Context().Done()}
		err := mgr.writeSubmittedCode(sess, "s4", "abc")
		assert.ErrorContains(t, err, "submit authorization code enter")
	})
}
