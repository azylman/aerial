package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	natsserver "github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeFinder struct {
	pids map[string][]int
	err  error
}

func (f *fakeFinder) FindPIDs(repo string) ([]int, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.pids[repo], nil
}

type signalRecord struct {
	pid int
	sig syscall.Signal
}

type fakeSignaler struct {
	mu      sync.Mutex
	records []signalRecord
	errByID map[int]error
}

func (s *fakeSignaler) Signal(pid int, sig syscall.Signal) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.errByID[pid]; err != nil {
		return err
	}
	s.records = append(s.records, signalRecord{pid: pid, sig: sig})
	return nil
}

func (s *fakeSignaler) snapshot() []signalRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]signalRecord(nil), s.records...)
}

type fakeSubscriber struct {
	mu         sync.Mutex
	subject    string
	handler    func(subject string, data []byte)
	subErr     error
	unsubErr   error
	unsubCalls int
}

func (s *fakeSubscriber) Subscribe(subject string, handler func(subject string, data []byte)) (func() error, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.subErr != nil {
		return nil, s.subErr
	}
	s.subject = subject
	s.handler = handler
	return func() error {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.unsubCalls++
		return s.unsubErr
	}, nil
}

func discardLogger() *slog.Logger {
	return slog.New(slog.DiscardHandler)
}

func TestMatchesGitSyncRepo(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		args []string
		repo string
		want bool
	}{
		{
			name: "matches --repo with .git suffix",
			args: []string{"/git-sync", "--repo=http://egress-proxy.aerial:8082/internal/github-git/azylman/aerial.git", "--root=/repos/aerial"},
			repo: "aerial",
			want: true,
		},
		{
			name: "does not confuse aerial with aerial-config",
			args: []string{"/git-sync", "--repo=http://egress-proxy.aerial:8082/internal/github-git/azylman/aerial-config.git", "--link=aerial-config"},
			repo: "aerial",
			want: false,
		},
		{
			name: "matches aerial-config via --link",
			args: []string{"/git-sync", "--link", "aerial-config"},
			repo: "aerial-config",
			want: true,
		},
		{
			name: "matches split --repo flag",
			args: []string{"git-sync", "--repo", "https://github.com/azylman/aerial/"},
			repo: "aerial",
			want: true,
		},
		{
			name: "ignores non git-sync process",
			args: []string{"/usr/bin/sleep", "aerial"},
			repo: "aerial",
			want: false,
		},
		{
			name: "ignores empty args or empty repo",
			args: []string{"/git-sync"},
			repo: "aerial",
			want: false,
		},
		{
			name: "ignores empty repo name",
			args: []string{"/git-sync", "--link=aerial"},
			repo: "",
			want: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, matchesGitSyncRepo(tc.args, tc.repo))
		})
	}
}

func TestRepoFromSubject(t *testing.T) {
	t.Parallel()

	tests := []struct {
		subject string
		want    string
	}{
		{subject: "aerial.gitsync.refresh.aerial", want: "aerial"},
		{subject: "aerial.gitsync.refresh.aerial-config", want: "aerial-config"},
		{subject: "aerial.gitsync.refresh.", want: ""},
		{subject: "aerial.gitsync.refresh.a.b", want: ""},
		{subject: "aerial.gitsync.refresh.a/b", want: ""},
		{subject: "other.subject.aerial", want: ""},
	}

	for _, tc := range tests {
		t.Run(tc.subject, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, repoFromSubject(tc.subject))
		})
	}
}

func TestProcFinder_FindPIDs(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	// Non-PID directory and regular file should be skipped.
	require.NoError(t, os.Mkdir(filepath.Join(root, "self"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "uptime"), []byte("123.45"), 0o644))
	// PID with missing cmdline should be skipped.
	require.NoError(t, os.Mkdir(filepath.Join(root, "10"), 0o755))
	// PID matching aerial.
	require.NoError(t, os.Mkdir(filepath.Join(root, "42"), 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(root, "42", "cmdline"),
		[]byte("/git-sync\x00--repo=http://egress-proxy/azylman/aerial.git\x00--link=aerial\x00"),
		0o644,
	))
	// PID matching aerial-config.
	require.NoError(t, os.Mkdir(filepath.Join(root, "99"), 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(root, "99", "cmdline"),
		[]byte("/git-sync\x00--repo=http://egress-proxy/azylman/aerial-config.git\x00--link=aerial-config\x00"),
		0o644,
	))

	finder := procFinder{procRoot: root}
	pids, err := finder.FindPIDs("aerial")
	require.NoError(t, err)
	assert.Equal(t, []int{42}, pids)

	cfgPIDs, err := finder.FindPIDs("aerial-config")
	require.NoError(t, err)
	assert.Equal(t, []int{99}, cfgPIDs)
}

func TestProcFinder_MissingRoot(t *testing.T) {
	t.Parallel()

	finder := procFinder{procRoot: filepath.Join(t.TempDir(), "does-not-exist")}
	_, err := finder.FindPIDs("aerial")
	require.Error(t, err)
}

func TestBuildNATSOptions(t *testing.T) {
	t.Parallel()

	opts := buildNATSOptions("nats://nats.aerial:4222", "u1", "p1")
	var cfg nats.Options
	for _, opt := range opts {
		require.NoError(t, opt(&cfg))
	}
	assert.Equal(t, "git-sync-trigger", cfg.Name)
	assert.Equal(t, "u1", cfg.User)
	assert.Equal(t, "p1", cfg.Password)
	assert.True(t, cfg.RetryOnFailedConnect)
	assert.True(t, cfg.IgnoreAuthErrorAbort)

	optsEmbedded := buildNATSOptions("nats://inline:secret@nats.aerial:4222", "u1", "p1")
	var cfgEmbedded nats.Options
	for _, opt := range optsEmbedded {
		require.NoError(t, opt(&cfgEmbedded))
	}
	assert.Empty(t, cfgEmbedded.User)
	assert.Empty(t, cfgEmbedded.Password)
}

func TestTrigger_HandleRefresh(t *testing.T) {
	t.Parallel()

	t.Run("signals matching pids and continues on signal error", func(t *testing.T) {
		t.Parallel()
		sig := &fakeSignaler{errByID: map[int]error{101: errors.New("no such process")}}
		tr := &trigger{
			finder:   &fakeFinder{pids: map[string][]int{"aerial": {101, 202}}},
			signaler: sig,
			logger:   discardLogger(),
		}
		tr.handleRefresh("aerial.gitsync.refresh.aerial", nil)
		assert.Equal(t, []signalRecord{{pid: 202, sig: syscall.SIGHUP}}, sig.snapshot())
	})

	t.Run("handles invalid subject, finder error, and no pids gracefully", func(t *testing.T) {
		t.Parallel()
		sig := &fakeSignaler{}
		tr := &trigger{
			finder:   &fakeFinder{pids: map[string][]int{}},
			signaler: sig,
			logger:   discardLogger(),
		}
		tr.handleRefresh("bad.subject", nil)
		tr.handleRefresh("aerial.gitsync.refresh.unknown", nil)

		trErr := &trigger{
			finder:   &fakeFinder{err: errors.New("proc unavailable")},
			signaler: sig,
			logger:   discardLogger(),
		}
		trErr.handleRefresh("aerial.gitsync.refresh.aerial", nil)
		assert.Empty(t, sig.snapshot())
	})
}

func TestRun_LifecycleAndErrors(t *testing.T) {
	t.Parallel()

	t.Run("subscribes, dispatches refresh, and cleans up on cancel", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(t.Context())
		sub := &fakeSubscriber{}
		sig := &fakeSignaler{}
		finder := &fakeFinder{pids: map[string][]int{"aerial": {77}}}

		var gotURL, gotUser, gotPass string
		closed := false
		connect := func(natsURL, user, pass string) (Subscriber, func(), error) {
			gotURL, gotUser, gotPass = natsURL, user, pass
			return sub, func() { closed = true }, nil
		}
		getenv := func(k string) string {
			switch k {
			case "NATS_USER":
				return "svc"
			case "NATS_PASSWORD":
				return "pw"
			default:
				return ""
			}
		}

		errCh := make(chan error, 1)
		go func() {
			errCh <- run(ctx, getenv, connect, finder, sig, nil)
		}()

		require.Eventually(t, func() bool {
			sub.mu.Lock()
			defer sub.mu.Unlock()
			return sub.handler != nil
		}, 2e9, 5e6)

		assert.Equal(t, defaultNATSURL, gotURL)
		assert.Equal(t, "svc", gotUser)
		assert.Equal(t, "pw", gotPass)
		assert.Equal(t, refreshSubjectWildcard, sub.subject)

		sub.handler("aerial.gitsync.refresh.aerial", []byte(`{"repo":"azylman/aerial"}`))
		assert.Equal(t, []signalRecord{{pid: 77, sig: syscall.SIGHUP}}, sig.snapshot())

		cancel()
		require.NoError(t, <-errCh)
		assert.True(t, closed)
		assert.Equal(t, 1, sub.unsubCalls)
	})

	t.Run("returns connect error", func(t *testing.T) {
		t.Parallel()
		connect := func(_, _, _ string) (Subscriber, func(), error) {
			return nil, nil, errors.New("dial failed")
		}
		err := run(t.Context(), func(string) string { return "nats://custom:4222" }, connect, &fakeFinder{}, &fakeSignaler{}, discardLogger())
		require.ErrorContains(t, err, "dial failed")
	})

	t.Run("returns subscribe error and closes conn", func(t *testing.T) {
		t.Parallel()
		closed := false
		connect := func(_, _, _ string) (Subscriber, func(), error) {
			return &fakeSubscriber{subErr: errors.New("sub failed")}, func() { closed = true }, nil
		}
		err := run(t.Context(), func(string) string { return "" }, connect, &fakeFinder{}, &fakeSignaler{}, discardLogger())
		require.ErrorContains(t, err, "sub failed")
		assert.True(t, closed)
	})

	t.Run("logs unsubscribe error without failing shutdown", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		connect := func(_, _, _ string) (Subscriber, func(), error) {
			return &fakeSubscriber{unsubErr: errors.New("unsub failed")}, func() {}, nil
		}
		err := run(ctx, func(string) string { return "" }, connect, &fakeFinder{}, &fakeSignaler{}, discardLogger())
		require.NoError(t, err)
	})
}

func TestOSSignaler_Signal(t *testing.T) {
	t.Parallel()

	var gotPID int
	var gotSig syscall.Signal
	okSig := osSignaler{kill: func(pid int, sig syscall.Signal) error {
		gotPID, gotSig = pid, sig
		return nil
	}}
	require.NoError(t, okSig.Signal(123, syscall.SIGHUP))
	assert.Equal(t, 123, gotPID)
	assert.Equal(t, syscall.SIGHUP, gotSig)

	errSig := osSignaler{kill: func(int, syscall.Signal) error {
		return syscall.ESRCH
	}}
	require.ErrorContains(t, errSig.Signal(999, syscall.SIGHUP), "signal process")
}

func TestConnectNATS_AndSubscribe(t *testing.T) {
	t.Parallel()

	ns, err := natsserver.NewServer(&natsserver.Options{Host: "127.0.0.1", Port: -1})
	require.NoError(t, err)
	go ns.Start()
	require.True(t, ns.ReadyForConnections(5*time.Second))
	t.Cleanup(ns.Shutdown)

	sub, closeConn, err := connectNATS(ns.ClientURL(), "", "")
	require.NoError(t, err)
	defer closeConn()

	received := make(chan string, 1)
	unsub, err := sub.Subscribe(refreshSubjectWildcard, func(subject string, _ []byte) {
		received <- subject
	})
	require.NoError(t, err)
	defer func() { _ = unsub() }()

	pub, err := nats.Connect(ns.ClientURL())
	require.NoError(t, err)
	defer pub.Close()
	require.NoError(t, pub.Publish("aerial.gitsync.refresh.aerial", []byte("ok")))
	require.NoError(t, pub.Flush())

	select {
	case got := <-received:
		assert.Equal(t, "aerial.gitsync.refresh.aerial", got)
	case <-time.After(3 * time.Second):
		require.Fail(t, "timed out waiting for NATS message")
	}

	// Closed connection returns subscribe error.
	closeConn()
	_, err = sub.Subscribe(refreshSubjectWildcard, func(string, []byte) {})
	require.Error(t, err)

	// Invalid URL returns connect error.
	_, _, err = connectNATS("://bad-url", "", "")
	require.Error(t, err)
}
