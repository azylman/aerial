// Package clilogin manages ephemeral, hermetic CLI OAuth/device-code login
// sessions for supported LLM engines without exposing raw credentials over HTTP.
package clilogin

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/samber/oops"
)

const (
	errDomain             = "setup-wizard.clilogin"
	defaultTTL            = 5 * time.Minute
	defaultMaxActive      = 4
	defaultPTYSubmitDelay = 250 * time.Millisecond
	defaultEnvPATH        = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	maxOutputTail         = 8
	maxDiagLineRunes      = 240
	maxDiagDetailSize     = 320

	engineAgy    = "agy"
	engineClaude = "claude"
	engineCodex  = "codex"
	engineMuse   = "muse"
	argLogin     = "login"
)

// Sentinel errors returned by Manager methods.
var (
	ErrSessionNotFound  = errors.New("cli login session not found")
	ErrTooManySessions  = errors.New("maximum active cli login sessions reached")
	ErrManagerClosed    = errors.New("cli login manager is closed")
	ErrEmptyCode        = errors.New("authorization code is required")
	ErrCodeNotNeeded    = errors.New("session does not accept an authorization code")
	ErrSessionNotActive = errors.New("cli login session is no longer active")
)

// SessionStatus represents the lifecycle state of a CLI login session.
type SessionStatus string

const (
	StatusStarting        SessionStatus = "starting"
	StatusAwaitingBrowser SessionStatus = "awaiting_browser"
	StatusAwaitingCode    SessionStatus = "awaiting_code"
	StatusCompleting      SessionStatus = "completing"
	StatusCompleted       SessionStatus = "completed"
	StatusFailed          SessionStatus = "failed"
	StatusCancelled       SessionStatus = "cancelled"
)

// SessionView is the JSON-safe projection of a CLI login session.
// It intentionally never contains raw credential values.
type SessionView struct {
	ID           string        `json:"id"`
	Engine       string        `json:"engine"`
	Status       SessionStatus `json:"status"`
	AuthURL      string        `json:"auth_url,omitempty"`
	UserCode     string        `json:"user_code,omitempty"`
	NeedsCode    bool          `json:"needs_code"`
	Error        string        `json:"error,omitempty"`
	SecretKey    string        `json:"secret_key,omitempty"`
	Saved        bool          `json:"saved"`
	Storage      string        `json:"storage,omitempty"`
	PR           any           `json:"pr,omitempty"`
	DirectCommit any           `json:"direct_commit,omitempty"`
	UpdatedAt    time.Time     `json:"updated_at"`
}

// CommandSpec describes how to launch a CLI engine login command in an isolated HOME.
type CommandSpec struct {
	Engine    string
	Path      string
	Args      []string
	Env       []string
	NeedsCode bool
	UsePTY    bool
	SecretKey string
	TokenFile string
}

// Process abstracts a running CLI subprocess for hermetic testing.
type Process interface {
	Stdout() io.Reader
	Stderr() io.Reader
	WriteStdin(p []byte) error
	CloseStdin() error
	Wait() error
	Kill() error
}

// ProcessRunner starts a CLI subprocess for a CommandSpec.
type ProcessRunner interface {
	Start(ctx context.Context, spec CommandSpec) (Process, error)
}

type execProcessRunner struct {
	openPTYFn func() (*os.File, *os.File, error)
}

type execProcess struct {
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	stdout    io.ReadCloser
	stderr    io.ReadCloser
	ptyMaster *os.File
	closeOnce sync.Once
}

func (r execProcessRunner) Start(ctx context.Context, spec CommandSpec) (Process, error) {
	cmd := exec.CommandContext(ctx, spec.Path, spec.Args...)
	cmd.Env = spec.Env

	if spec.UsePTY {
		opener := r.openPTYFn
		if opener == nil {
			opener = openPTY
		}
		master, slave, err := opener()
		if err != nil {
			return nil, err
		}
		cmd.Stdin = slave
		cmd.Stdout = slave
		cmd.Stderr = slave
		setPTYSysProcAttr(cmd)
		if startErr := cmd.Start(); startErr != nil {
			closeFile(slave)
			closeFile(master)
			return nil, oops.In(errDomain).With("path", spec.Path).Wrapf(startErr, "start cli process in pty")
		}
		closeFile(slave)
		return &execProcess{
			cmd:       cmd,
			ptyMaster: master,
		}, nil
	}

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "open stdin pipe")
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return nil, oops.In(errDomain).Wrapf(err, "open stdout pipe")
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, oops.In(errDomain).Wrapf(err, "open stderr pipe")
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		_ = stderr.Close()
		return nil, oops.In(errDomain).With("path", spec.Path).Wrapf(err, "start cli process")
	}
	return &execProcess{
		cmd:    cmd,
		stdin:  stdin,
		stdout: stdout,
		stderr: stderr,
	}, nil
}

func (p *execProcess) Stdout() io.Reader {
	if p.ptyMaster != nil {
		return p.ptyMaster
	}
	return p.stdout
}

func (p *execProcess) Stderr() io.Reader { return p.stderr }

func (p *execProcess) WriteStdin(data []byte) error {
	var w io.Writer = p.stdin
	if p.ptyMaster != nil {
		w = p.ptyMaster
	}
	_, err := w.Write(data)
	if err != nil {
		return oops.In(errDomain).Wrapf(err, "write process stdin")
	}
	return nil
}

func (p *execProcess) CloseStdin() error {
	if p.ptyMaster != nil {
		return nil
	}
	return p.stdin.Close()
}

func (p *execProcess) closePTY() {
	if p.ptyMaster != nil {
		p.closeOnce.Do(func() {
			closeFile(p.ptyMaster)
		})
	}
}

func (p *execProcess) Wait() error {
	err := p.cmd.Wait()
	p.closePTY()
	return err
}

func (p *execProcess) Kill() error {
	p.closePTY()
	if p.cmd.Process == nil {
		return nil
	}
	return p.cmd.Process.Kill()
}

// EngineCommand returns the hermetic CommandSpec for signing into engine
// using tempHome as an isolated HOME directory.
func EngineCommand(engine, tempHome string) (CommandSpec, error) {
	norm := strings.ToLower(strings.TrimSpace(engine))
	home := strings.TrimSpace(tempHome)
	if home == "" {
		return CommandSpec{}, oops.In(errDomain).New("tempHome is required")
	}

	baseEnv := []string{
		"HOME=" + home,
		"PATH=" + defaultEnvPATH,
	}
	if certFile := strings.TrimSpace(os.Getenv("SSL_CERT_FILE")); certFile != "" {
		baseEnv = append(baseEnv, "SSL_CERT_FILE="+certFile)
	}

	switch norm {
	case engineAgy:
		return CommandSpec{
			Engine:    engineAgy,
			Path:      "/opt/harness-agy/bin/agy",
			Args:      []string{"-p", "ping"},
			Env:       append(baseEnv, "TERM=xterm-256color"),
			NeedsCode: true,
			UsePTY:    true,
			SecretKey: "ANTIGRAVITY_OAUTH_TOKEN",
			TokenFile: filepath.Join(home, ".gemini", "antigravity-cli", "antigravity-oauth-token"),
		}, nil
	case engineClaude:
		return CommandSpec{
			Engine:    engineClaude,
			Path:      "/opt/harness-claude/bin/claude",
			Args:      []string{"auth", argLogin},
			Env:       append(baseEnv, "BROWSER=false", "NO_COLOR=1", "TERM=xterm-256color"),
			NeedsCode: true,
			UsePTY:    true,
			SecretKey: "CLAUDE_CODE_OAUTH_TOKEN",
			TokenFile: filepath.Join(home, ".claude", ".credentials.json"),
		}, nil
	case engineCodex:
		return CommandSpec{
			Engine:    engineCodex,
			Path:      "/opt/harness-codex/bin/codex",
			Args:      []string{argLogin, "--device-auth"},
			Env:       append(baseEnv, "NO_COLOR=1"),
			NeedsCode: false,
			SecretKey: "CODEX_AUTH_JSON",
			TokenFile: filepath.Join(home, ".codex", "auth.json"),
		}, nil
	case engineMuse:
		return CommandSpec{
			Engine:    engineMuse,
			Path:      "/opt/harness-muse/bin/muse",
			Args:      []string{argLogin},
			Env:       append(baseEnv, "NO_COLOR=1"),
			NeedsCode: false,
			SecretKey: "MUSE_AUTH_JSON",
			TokenFile: filepath.Join(home, ".config", "muse", "auth.json"),
		}, nil
	default:
		return CommandSpec{}, oops.In(errDomain).With("engine", engine).Errorf("unsupported engine %q", engine)
	}
}

// CompletionResult carries non-secret persistence metadata returned by OnComplete.
type CompletionResult struct {
	Storage      string
	PR           any
	DirectCommit any
}

// StartRequest configures a new CLI login session.
type StartRequest struct {
	Engine     string
	OnComplete func(ctx context.Context, engine, secretKey, secretValue string) (CompletionResult, error)
}

// Option customizes a Manager.
type Option func(*Manager)

// WithTTL overrides the default 5-minute session timeout.
func WithTTL(ttl time.Duration) Option {
	return func(m *Manager) {
		if ttl > 0 {
			m.ttl = ttl
		}
	}
}

// WithMaxActive overrides the default maximum concurrent active sessions (4).
func WithMaxActive(n int) Option {
	return func(m *Manager) {
		if n > 0 {
			m.maxActive = n
		}
	}
}

// WithTempDir overrides the parent directory used for ephemeral 0700 HOME dirs.
func WithTempDir(dir string) Option {
	return func(m *Manager) {
		if strings.TrimSpace(dir) != "" {
			m.tempDir = dir
		}
	}
}

// WithNow overrides the clock used for timestamps.
func WithNow(fn func() time.Time) Option {
	return func(m *Manager) {
		if fn != nil {
			m.now = fn
		}
	}
}

// WithPTYSubmitDelay overrides the pause between pasting an authorization code
// and sending CR on PTY-backed sessions.
func WithPTYSubmitDelay(d time.Duration) Option {
	return func(m *Manager) {
		if d >= 0 {
			m.ptySubmitDelay = d
		}
	}
}

// Manager supervises active CLI login sessions and enforces TTL, concurrency,
// and temp-directory hygiene.
type Manager struct {
	runner         ProcessRunner
	ttl            time.Duration
	maxActive      int
	ptySubmitDelay time.Duration
	tempDir        string
	now            func() time.Time

	mu       sync.Mutex
	closed   bool
	sessions map[string]*session
	wg       sync.WaitGroup
}

type session struct {
	spec       CommandSpec
	tempHome   string
	proc       Process
	done       <-chan struct{}
	cancel     context.CancelFunc
	onComplete func(ctx context.Context, engine, secretKey, secretValue string) (CompletionResult, error)

	mu            sync.Mutex
	view          SessionView
	persisting    bool
	claudeToken   string
	submittedCode string
	outputTail    []string
}

// NewManager constructs a Manager with an optional ProcessRunner (defaults to os/exec).
func NewManager(runner ProcessRunner, opts ...Option) *Manager {
	if runner == nil {
		runner = execProcessRunner{}
	}
	m := &Manager{
		runner:         runner,
		ttl:            defaultTTL,
		maxActive:      defaultMaxActive,
		ptySubmitDelay: defaultPTYSubmitDelay,
		tempDir:        os.TempDir(),
		now:            time.Now,
		sessions:       make(map[string]*session),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(m)
		}
	}
	return m
}

// Start launches a new hermetic CLI login session for req.Engine.
func (m *Manager) Start(ctx context.Context, req StartRequest) (SessionView, error) {
	if _, err := EngineCommand(req.Engine, "/tmp"); err != nil {
		return SessionView{}, err
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return SessionView{}, ErrManagerClosed
	}
	if m.activeCountLocked() >= m.maxActive {
		m.mu.Unlock()
		return SessionView{}, ErrTooManySessions
	}
	m.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return SessionView{}, oops.In(errDomain).Wrapf(err, "start cli login session")
	}

	tempHome, err := os.MkdirTemp(m.tempDir, "aerial-clilogin-*")
	if err != nil {
		return SessionView{}, oops.In(errDomain).Wrapf(err, "create ephemeral home directory")
	}
	if chmodErr := os.Chmod(tempHome, 0o700); chmodErr != nil {
		cleanupDir(tempHome)
		return SessionView{}, oops.In(errDomain).Wrapf(chmodErr, "chmod ephemeral home directory")
	}

	spec, err := EngineCommand(req.Engine, tempHome)
	if err != nil {
		cleanupDir(tempHome)
		return SessionView{}, err
	}

	id, err := newSessionID()
	if err != nil {
		cleanupDir(tempHome)
		return SessionView{}, err
	}

	sessCtx, sessCancel := context.WithTimeout(context.WithoutCancel(ctx), m.ttl)
	proc, err := m.runner.Start(sessCtx, spec)
	if err != nil {
		sessCancel()
		cleanupDir(tempHome)
		return SessionView{}, oops.In(errDomain).With("engine", spec.Engine).Wrapf(err, "start engine login command")
	}

	sess := &session{
		spec:       spec,
		tempHome:   tempHome,
		proc:       proc,
		done:       sessCtx.Done(),
		cancel:     sessCancel,
		onComplete: req.OnComplete,
		view: SessionView{
			ID:        id,
			Engine:    spec.Engine,
			Status:    StatusStarting,
			NeedsCode: spec.NeedsCode,
			SecretKey: spec.SecretKey,
			UpdatedAt: m.now().UTC(),
		},
	}

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		sessCancel()
		killProc(proc)
		cleanupDir(tempHome)
		return SessionView{}, ErrManagerClosed
	}
	m.sessions[id] = sess
	m.wg.Add(1)
	m.mu.Unlock()

	go m.runSession(sessCtx, sess)

	return sess.snapshot(), nil
}

// Get returns the current JSON-safe SessionView for id.
func (m *Manager) Get(id string) (SessionView, error) {
	sess, ok := m.lookup(id)
	if !ok {
		return SessionView{}, ErrSessionNotFound
	}
	return sess.snapshot(), nil
}

// SubmitCode feeds an authorization code to a session that requires manual code entry.
func (m *Manager) SubmitCode(id, code string) (SessionView, error) {
	trimmed := strings.TrimSpace(code)
	if trimmed == "" {
		return SessionView{}, ErrEmptyCode
	}
	sess, ok := m.lookup(id)
	if !ok {
		return SessionView{}, ErrSessionNotFound
	}
	if !sess.spec.NeedsCode {
		return SessionView{}, ErrCodeNotNeeded
	}

	sess.mu.Lock()
	if isTerminalStatus(sess.view.Status) {
		sess.mu.Unlock()
		return SessionView{}, ErrSessionNotActive
	}
	sess.submittedCode = trimmed
	sess.mu.Unlock()

	if err := m.writeSubmittedCode(sess, id, trimmed); err != nil {
		return SessionView{}, err
	}

	sess.mu.Lock()
	if !isTerminalStatus(sess.view.Status) {
		sess.view.Status = StatusCompleting
		sess.view.UpdatedAt = m.now().UTC()
	}
	view := sess.view
	sess.mu.Unlock()
	return view, nil
}

func (m *Manager) writeSubmittedCode(sess *session, id, trimmed string) error {
	if !sess.spec.UsePTY {
		if err := sess.proc.WriteStdin([]byte(trimmed + "\n")); err != nil {
			return oops.In(errDomain).With("session_id", id).Wrapf(err, "submit authorization code")
		}
		return nil
	}
	// Raw-mode PTY TUIs (e.g. claude auth login) disable ICRNL and treat a single
	// long write containing a trailing CR as a paste burst (swallowing Enter).
	// Write the code first, wait briefly, then send CR as a separate keypress.
	if err := sess.proc.WriteStdin([]byte(trimmed)); err != nil {
		return oops.In(errDomain).With("session_id", id).Wrapf(err, "submit authorization code")
	}
	if m.ptySubmitDelay > 0 && sess.done != nil {
		timer := time.NewTimer(m.ptySubmitDelay)
		defer timer.Stop()
		select {
		case <-sess.done:
			return ErrSessionNotActive
		case <-timer.C:
		}
	}
	if err := sess.proc.WriteStdin([]byte("\r")); err != nil {
		return oops.In(errDomain).With("session_id", id).Wrapf(err, "submit authorization code enter")
	}
	return nil
}

// Cancel terminates an active session and removes its ephemeral HOME directory.
func (m *Manager) Cancel(id string) (SessionView, error) {
	sess, ok := m.lookup(id)
	if !ok {
		return SessionView{}, ErrSessionNotFound
	}

	sess.mu.Lock()
	if isTerminalStatus(sess.view.Status) || sess.persisting {
		view := sess.view
		sess.mu.Unlock()
		return view, nil
	}
	sess.view.Status = StatusCancelled
	sess.view.Error = ""
	sess.view.UpdatedAt = m.now().UTC()
	view := sess.view
	sess.mu.Unlock()

	sess.cancel()
	killProc(sess.proc)
	cleanupDir(sess.tempHome)
	return view, nil
}

// Close cancels all active sessions, waits for their goroutines to exit, and cleans up temp dirs.
func (m *Manager) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	sessions := make([]*session, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	m.mu.Unlock()

	for _, s := range sessions {
		s.mu.Lock()
		if !isTerminalStatus(s.view.Status) {
			s.view.Status = StatusCancelled
			s.view.UpdatedAt = m.now().UTC()
		}
		s.mu.Unlock()
		s.cancel()
		killProc(s.proc)
	}

	m.wg.Wait()
	for _, s := range sessions {
		cleanupDir(s.tempHome)
	}
	return nil
}

func (m *Manager) lookup(id string) (*session, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[strings.TrimSpace(id)]
	return s, ok
}

func (m *Manager) activeCountLocked() int {
	n := 0
	for _, s := range m.sessions {
		s.mu.Lock()
		if !isTerminalStatus(s.view.Status) {
			n++
		}
		s.mu.Unlock()
	}
	return n
}

func (s *session) snapshot() SessionView {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.view
}

func isTerminalStatus(st SessionStatus) bool {
	return st == StatusCompleted || st == StatusFailed || st == StatusCancelled
}

func (m *Manager) runSession(sessCtx context.Context, sess *session) {
	defer m.wg.Done()
	defer sess.cancel()
	defer cleanupDir(sess.tempHome)

	var readWG sync.WaitGroup
	readWG.Add(2)
	go func() {
		defer readWG.Done()
		m.consumeStream(sess, sess.proc.Stdout())
	}()
	go func() {
		defer readWG.Done()
		m.consumeStream(sess, sess.proc.Stderr())
	}()

	readWG.Wait()
	waitErr := sess.proc.Wait()

	sess.mu.Lock()
	if sess.view.Status == StatusCancelled {
		sess.mu.Unlock()
		return
	}
	sess.mu.Unlock()

	if errors.Is(sessCtx.Err(), context.DeadlineExceeded) {
		m.markFailed(sess, "login session timed out")
		return
	}
	if errors.Is(sessCtx.Err(), context.Canceled) {
		sess.mu.Lock()
		if !isTerminalStatus(sess.view.Status) {
			sess.view.Status = StatusCancelled
			sess.view.UpdatedAt = m.now().UTC()
		}
		sess.mu.Unlock()
		return
	}
	if waitErr != nil {
		sess.mu.Lock()
		tail := append([]string(nil), sess.outputTail...)
		sessID := sess.view.ID
		sess.mu.Unlock()

		detail := formatFailureDetail(tail)
		slog.Warn("cli login command failed", "engine", sess.spec.Engine, "session_id", sessID, "error", waitErr, "detail", detail)
		msg := "login command failed: " + waitErr.Error()
		if detail != "" {
			msg += ": " + detail
		}
		m.markFailed(sess, msg)
		return
	}

	sess.mu.Lock()
	if isTerminalStatus(sess.view.Status) {
		sess.mu.Unlock()
		return
	}
	sess.persisting = true
	sess.view.Status = StatusCompleting
	sess.view.UpdatedAt = m.now().UTC()
	sess.mu.Unlock()

	secretVal, err := extractSecret(sess)
	if err != nil {
		m.markFailed(sess, err.Error())
		return
	}

	var comp CompletionResult
	if sess.onComplete != nil {
		saveCtx, saveCancel := context.WithTimeout(context.WithoutCancel(sessCtx), 30*time.Second)
		comp, err = sess.onComplete(saveCtx, sess.spec.Engine, sess.spec.SecretKey, secretVal)
		saveCancel()
		if err != nil {
			m.markFailed(sess, err.Error())
			return
		}
	}

	sess.mu.Lock()
	if isTerminalStatus(sess.view.Status) {
		sess.mu.Unlock()
		return
	}
	sess.view.Status = StatusCompleted
	sess.view.Saved = true
	sess.view.Storage = comp.Storage
	sess.view.PR = comp.PR
	sess.view.DirectCommit = comp.DirectCommit
	sess.view.Error = ""
	sess.view.UpdatedAt = m.now().UTC()
	sess.mu.Unlock()
}

func (m *Manager) consumeStream(sess *session, r io.Reader) {
	if r == nil {
		return
	}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 16*1024), 256*1024)
	for scanner.Scan() {
		line := stripANSI(scanner.Text())
		m.parseLine(sess, line)
	}
}

func (m *Manager) parseLine(sess *session, line string) {
	if strings.TrimSpace(line) == "" {
		return
	}

	authURL := extractAuthURL(sess.spec.Engine, line)
	userCode := ""
	if !sess.spec.NeedsCode {
		userCode = extractUserCode(line)
	}
	claudeTok := ""
	if sess.spec.Engine == engineClaude && sess.spec.TokenFile == "" {
		claudeTok = extractClaudeToken(line)
	}

	sess.mu.Lock()
	defer sess.mu.Unlock()
	if isTerminalStatus(sess.view.Status) {
		return
	}
	if authURL == "" && claudeTok == "" {
		if diag := sanitizeDiagnosticLine(line, sess.submittedCode); diag != "" {
			sess.outputTail = appendBounded(sess.outputTail, diag, maxOutputTail)
		}
	}
	if authURL == "" && userCode == "" && claudeTok == "" {
		return
	}
	changed := false
	if authURL != "" && sess.view.AuthURL == "" {
		sess.view.AuthURL = authURL
		if sess.view.Status == StatusStarting {
			if sess.spec.NeedsCode {
				sess.view.Status = StatusAwaitingCode
			} else {
				sess.view.Status = StatusAwaitingBrowser
			}
		}
		changed = true
	}
	if userCode != "" && sess.view.UserCode == "" {
		sess.view.UserCode = userCode
		changed = true
	}
	if claudeTok != "" {
		sess.claudeToken = claudeTok
	}
	if changed {
		sess.view.UpdatedAt = m.now().UTC()
	}
}

func extractTokenFileSecret(sess *session) (string, error) {
	raw, err := os.ReadFile(sess.spec.TokenFile)
	if err != nil {
		return "", oops.In(errDomain).With("engine", sess.spec.Engine).Wrapf(err, "read extracted credential file")
	}
	val := strings.TrimSpace(string(raw))
	if val == "" {
		return "", oops.In(errDomain).With("engine", sess.spec.Engine).New("extracted credential file is empty")
	}
	if sess.spec.Engine == engineClaude {
		if err := validateClaudeCredentialsJSON(val); err != nil {
			return "", err
		}
	}
	return val, nil
}

func extractSecret(sess *session) (string, error) {
	if sess.spec.TokenFile != "" {
		return extractTokenFileSecret(sess)
	}

	sess.mu.Lock()
	tok := strings.TrimSpace(sess.claudeToken)
	sess.mu.Unlock()
	if tok == "" {
		return "", oops.In(errDomain).With("engine", sess.spec.Engine).New("no oauth token found in cli output")
	}
	return tok, nil
}

func (m *Manager) markFailed(sess *session, msg string) {
	sess.mu.Lock()
	defer sess.mu.Unlock()
	if isTerminalStatus(sess.view.Status) {
		return
	}
	sess.view.Status = StatusFailed
	sess.view.Error = msg
	sess.view.UpdatedAt = m.now().UTC()
}

var (
	ansiPattern        = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]`)
	oscPattern         = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	agyURLPattern      = regexp.MustCompile(`https://accounts\.google\.com/o/oauth2/auth[^\s"'<>]+`)
	claudeURLPattern   = regexp.MustCompile(`https://claude\.ai/oauth/authorize[^\s"'<>]+`)
	codexURLPattern    = regexp.MustCompile(`https://auth\.openai\.com/codex/device[^\s"'<>]*`)
	museURLPattern     = regexp.MustCompile(`https://auth\.meta\.com/oauth/device[^\s"'<>]*`)
	genericURLPattern  = regexp.MustCompile(`https://[^\s"'<>]+`)
	labeledCodePattern = regexp.MustCompile(`(?i)(?:code|enter)[:\s]+([A-Z0-9]{4,5}-[A-Z0-9]{4,5})\b`)
	bareCodePattern    = regexp.MustCompile(`\b([A-Z0-9]{4}-[A-Z0-9]{4,5})\b`)
	claudeTokenPattern = regexp.MustCompile(`sk-ant-oat01-[A-Za-z0-9_-]+`)
	sensitivePatterns  = []*regexp.Regexp{
		claudeTokenPattern,
		regexp.MustCompile(`sk-ant-ort01-[A-Za-z0-9_-]+`),
		regexp.MustCompile(`\bya29\.[A-Za-z0-9._-]+`),
		regexp.MustCompile(`\b1//[A-Za-z0-9._-]+`),
		regexp.MustCompile(`\beyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`),
		regexp.MustCompile(`(?i)\bBearer\s+\S+`),
		regexp.MustCompile(`(?i)\b(access_token|refresh_token|id_token|client_secret|code)=[^&\s"']+`),
		regexp.MustCompile(`(?i)"(access_token|refresh_token|id_token|client_secret|accessToken|refreshToken)"\s*:\s*"[^"]*"`),
	}
	diagnosticPromptPrefixes = []string{
		"authentication required",
		"waiting for authentication",
		"or, paste the authorization code",
		"please visit the url",
		"open this link",
	}
	diagnosticErrorKeywords = []string{
		"error",
		"fail",
		"invalid",
		"denied",
		"timeout",
		"timed out",
		"expired",
		"unable",
		"cannot",
		"refused",
		"panic",
		"fatal",
		"unauthorized",
		"forbidden",
		"oauth2",
	}
)

func sanitizeDiagnosticLine(line, submittedCode string) string {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return ""
	}
	if submittedCode != "" && strings.Contains(trimmed, submittedCode) {
		trimmed = strings.TrimSpace(strings.ReplaceAll(trimmed, submittedCode, "[REDACTED]"))
		if trimmed == "[REDACTED]" {
			return ""
		}
	}
	lower := strings.ToLower(trimmed)
	for _, prefix := range diagnosticPromptPrefixes {
		if strings.HasPrefix(lower, prefix) {
			return ""
		}
	}
	for _, re := range sensitivePatterns {
		trimmed = re.ReplaceAllString(trimmed, "[REDACTED]")
	}
	runes := []rune(trimmed)
	if len(runes) > maxDiagLineRunes {
		trimmed = string(runes[:maxDiagLineRunes]) + "..."
	}
	return trimmed
}

func appendBounded(lines []string, line string, limit int) []string {
	lines = append(lines, line)
	if len(lines) > limit {
		lines = lines[len(lines)-limit:]
	}
	return lines
}

func formatFailureDetail(tail []string) string {
	if len(tail) == 0 {
		return ""
	}
	var matched []string
	seen := make(map[string]struct{}, len(tail))
	for _, line := range tail {
		lower := strings.ToLower(line)
		if !containsAny(lower, diagnosticErrorKeywords) {
			continue
		}
		if _, dup := seen[lower]; dup {
			continue
		}
		seen[lower] = struct{}{}
		matched = append(matched, line)
	}
	chosen := matched
	if len(chosen) == 0 {
		chosen = tail
	}
	if len(chosen) > 2 {
		chosen = chosen[len(chosen)-2:]
	}
	joined := strings.Join(chosen, " | ")
	runes := []rune(joined)
	if len(runes) > maxDiagDetailSize {
		return string(runes[:maxDiagDetailSize]) + "..."
	}
	return joined
}

func containsAny(s string, subs []string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func stripANSI(s string) string {
	s = oscPattern.ReplaceAllString(s, "")
	s = ansiPattern.ReplaceAllString(s, "")
	return strings.ReplaceAll(s, "\r", "")
}

func extractAuthURL(engine, line string) string {
	switch engine {
	case engineAgy:
		return trimTrailingPunct(agyURLPattern.FindString(line))
	case engineClaude:
		return trimTrailingPunct(claudeURLPattern.FindString(line))
	case engineCodex:
		if m := codexURLPattern.FindString(line); m != "" {
			return trimTrailingPunct(m)
		}
		return trimTrailingPunct(genericURLPattern.FindString(line))
	case engineMuse:
		if m := museURLPattern.FindString(line); m != "" {
			return trimTrailingPunct(m)
		}
		return trimTrailingPunct(genericURLPattern.FindString(line))
	default:
		return ""
	}
}

func closeFile(f *os.File) {
	if f == nil {
		return
	}
	if err := f.Close(); err != nil {
		slog.Warn("failed to close pty descriptor", "error", err)
	}
}

func cleanupDir(dir string) {
	if err := os.RemoveAll(dir); err != nil {
		slog.Warn("failed to remove ephemeral cli login dir", "error", err)
	}
}

func killProc(p Process) {
	if err := p.Kill(); err != nil {
		slog.Warn("failed to kill cli login process", "error", err)
	}
}

func trimTrailingPunct(u string) string {
	return strings.TrimRight(u, ".,;)")
}

func extractUserCode(line string) string {
	if m := labeledCodePattern.FindStringSubmatch(line); len(m) == 2 {
		return m[1]
	}
	if strings.Contains(line, "https://") || strings.Contains(line, "http://") {
		return ""
	}
	if m := bareCodePattern.FindStringSubmatch(line); len(m) == 2 {
		return m[1]
	}
	return ""
}

func extractClaudeToken(line string) string {
	return claudeTokenPattern.FindString(line)
}

func validateClaudeCredentialsJSON(raw string) error {
	var creds struct {
		ClaudeAiOauth struct {
			AccessToken string `json:"accessToken"`
		} `json:"claudeAiOauth"`
	}
	if err := json.Unmarshal([]byte(raw), &creds); err != nil {
		return oops.In(errDomain).With("engine", engineClaude).New("extracted claude credentials file is not valid JSON")
	}
	if strings.TrimSpace(creds.ClaudeAiOauth.AccessToken) == "" {
		return oops.In(errDomain).With("engine", engineClaude).New("extracted claude credentials file is missing claudeAiOauth.accessToken")
	}
	return nil
}

func newSessionID() (string, error) {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return "", oops.In(errDomain).Wrapf(err, "generate session id")
	}
	return "cli-" + hex.EncodeToString(buf), nil
}
