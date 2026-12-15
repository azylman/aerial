package main

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/pubsub"
)

const (
	errDomain              = "git-sync-trigger.main"
	defaultNATSURL         = "nats://nats.aerial:4222"
	defaultProcRoot        = "/proc"
	refreshSubjectWildcard = pubsub.SubjectGitSyncRefreshPrefix + "*"
)

// ProcessFinder discovers PIDs for git-sync processes matching a repository basename.
type ProcessFinder interface {
	FindPIDs(repo string) ([]int, error)
}

// ProcessSignaler delivers a POSIX signal to a target PID.
type ProcessSignaler interface {
	Signal(pid int, sig syscall.Signal) error
}

// Subscriber subscribes to a core NATS subject and invokes handler per message.
type Subscriber interface {
	Subscribe(subject string, handler func(subject string, data []byte)) (func() error, error)
}

type procFinder struct {
	procRoot string
}

func (f procFinder) FindPIDs(repo string) ([]int, error) {
	entries, err := os.ReadDir(f.procRoot)
	if err != nil {
		return nil, oops.In(errDomain).With("proc_root", f.procRoot).Wrapf(err, "read proc root")
	}
	var pids []int
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(f.procRoot, entry.Name(), "cmdline"))
		if err != nil || len(raw) == 0 {
			continue
		}
		if matchesGitSyncRepo(parseCmdline(raw), repo) {
			pids = append(pids, pid)
		}
	}
	return pids, nil
}

func parseCmdline(raw []byte) []string {
	parts := bytes.Split(raw, []byte{0})
	args := make([]string, 0, len(parts))
	for _, p := range parts {
		if len(p) > 0 {
			args = append(args, string(p))
		}
	}
	return args
}

func matchesGitSyncRepo(args []string, repo string) bool {
	if len(args) < 2 || repo == "" {
		return false
	}
	if filepath.Base(args[0]) != "git-sync" {
		return false
	}
	for _, arg := range args[1:] {
		val := arg
		if _, after, ok := strings.Cut(arg, "="); ok {
			val = after
		}
		val = strings.TrimSuffix(strings.TrimRight(val, "/"), ".git")
		if val == repo || strings.HasSuffix(val, "/"+repo) {
			return true
		}
	}
	return false
}

type osSignaler struct {
	kill func(pid int, sig syscall.Signal) error
}

func (s osSignaler) Signal(pid int, sig syscall.Signal) error {
	if err := s.kill(pid, sig); err != nil {
		return oops.In(errDomain).With("pid", pid).With("signal", sig.String()).Wrapf(err, "signal process")
	}
	return nil
}

type natsSubscriber struct {
	nc *nats.Conn
}

func (s *natsSubscriber) Subscribe(subject string, handler func(subject string, data []byte)) (func() error, error) {
	sub, err := s.nc.Subscribe(subject, func(msg *nats.Msg) {
		handler(msg.Subject, msg.Data)
	})
	if err != nil {
		return nil, oops.In(errDomain).With("subject", subject).Wrapf(err, "subscribe to %s", subject)
	}
	return sub.Unsubscribe, nil
}

func buildNATSOptions(natsURL, user, pass string) []nats.Option {
	opts := []nats.Option{
		nats.Name("git-sync-trigger"),
		nats.MaxReconnects(-1),
		nats.ReconnectWait(1 * time.Second),
		nats.RetryOnFailedConnect(true),
		nats.IgnoreAuthErrorAbort(),
	}
	if user != "" && pass != "" && !strings.Contains(natsURL, "@") {
		opts = append(opts, nats.UserInfo(user, pass))
	}
	return opts
}

func connectNATS(natsURL, user, pass string) (Subscriber, func(), error) {
	nc, err := nats.Connect(natsURL, buildNATSOptions(natsURL, user, pass)...)
	if err != nil {
		return nil, nil, oops.In(errDomain).With("nats_url", natsURL).Wrapf(err, "connect to nats")
	}
	return &natsSubscriber{nc: nc}, nc.Close, nil
}

type trigger struct {
	finder   ProcessFinder
	signaler ProcessSignaler
	logger   *slog.Logger
}

func repoFromSubject(subject string) string {
	repo, ok := strings.CutPrefix(subject, pubsub.SubjectGitSyncRefreshPrefix)
	if !ok {
		return ""
	}
	repo = strings.TrimSpace(repo)
	if repo == "" || strings.ContainsAny(repo, "./ \t\n\r") {
		return ""
	}
	return repo
}

func (t *trigger) handleRefresh(subject string, _ []byte) {
	repo := repoFromSubject(subject)
	if repo == "" {
		t.logger.Warn("[git-sync-trigger] ignoring invalid refresh subject", "subject", subject)
		return
	}
	pids, err := t.finder.FindPIDs(repo)
	if err != nil {
		t.logger.Warn("[git-sync-trigger] failed to find git-sync processes", "repo", repo, "error", err)
		return
	}
	if len(pids) == 0 {
		t.logger.Info("[git-sync-trigger] no matching git-sync process found", "repo", repo)
		return
	}
	for _, pid := range pids {
		if err := t.signaler.Signal(pid, syscall.SIGHUP); err != nil {
			t.logger.Warn("[git-sync-trigger] failed to signal git-sync", "repo", repo, "pid", pid, "error", err)
			continue
		}
		t.logger.Info("[git-sync-trigger] signaled git-sync refresh", "repo", repo, "pid", pid)
	}
}

type connectFunc func(natsURL, user, pass string) (Subscriber, func(), error)

func run(ctx context.Context, getenv func(string) string, connect connectFunc, finder ProcessFinder, signaler ProcessSignaler, logger *slog.Logger) error {
	if logger == nil {
		logger = slog.Default()
	}
	natsURL := strings.TrimSpace(getenv("NATS_URL"))
	if natsURL == "" {
		natsURL = defaultNATSURL
	}
	sub, closeConn, err := connect(natsURL, getenv("NATS_USER"), getenv("NATS_PASSWORD"))
	if err != nil {
		return err
	}
	defer closeConn()

	tr := &trigger{
		finder:   finder,
		signaler: signaler,
		logger:   logger,
	}
	unsub, err := sub.Subscribe(refreshSubjectWildcard, tr.handleRefresh)
	if err != nil {
		return err
	}
	defer func() {
		if err := unsub(); err != nil {
			logger.Warn("[git-sync-trigger] unsubscribe error", "error", err)
		}
	}()

	logger.Info("[git-sync-trigger] subscribed for git-sync refreshes", "nats_url", natsURL, "subject", refreshSubjectWildcard)
	<-ctx.Done()
	return nil
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	err := run(ctx, os.Getenv, connectNATS, procFinder{procRoot: defaultProcRoot}, osSignaler{kill: syscall.Kill}, slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	stop()
	if err != nil {
		slog.Error("[git-sync-trigger] fatal error", "error", err)
		os.Exit(1)
	}
}
