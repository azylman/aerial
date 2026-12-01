package chaos

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type stubPendingPublisher struct {
	*fakeCrucibleCluster

	pending int
	statErr error
}

func (p *stubPendingPublisher) InspectStreamConsumers(_ context.Context) (ConsumerStats, error) {
	if p.statErr != nil {
		return ConsumerStats{}, p.statErr
	}
	return ConsumerStats{ConsumerCount: 1, NumAckPending: p.pending}, nil
}

type failingCmdRunner struct {
	out string
	err error
}

func (f *failingCmdRunner) Run(_ context.Context, _, _ string, _ ...string) (string, error) {
	return f.out, f.err
}

type logsHandle struct {
	ProcessHandle

	logs string
}

func (h *logsHandle) Logs() string { return h.logs }

func TestR7_StatusCardStormAndFailureModes(t *testing.T) {
	t.Parallel()

	cluster := newFakeCrucibleCluster()
	sr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: cluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    cluster,
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(sr.cb)

	detail, dispatches, err := sr.runR7(t.Context())
	require.NoError(t, err)
	require.Equal(t, 4, dispatches)
	require.Contains(t, detail, "status-card storm")

	// Missing status card should fail R7.
	skipCluster := newFakeCrucibleCluster()
	skipCluster.skipStatusCard = true
	srSkip, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: skipCluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    skipCluster,
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srSkip.cb)

	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	_, _, err = srSkip.runR7(ctx)
	require.ErrorContains(t, err, "wait initial 429 status card")
	finalCtx, finalCancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer finalCancel()
	require.ErrorContains(t, srSkip.verifyR7FinalStatusCard(finalCtx, "/r7/status"), "wait final archived status card")

	// Stalled step progression during 429 burst fails R7 isolation check.
	stallCluster := newFakeCrucibleCluster()
	stallScale := fastScale()
	stallScale.IsolationMaxLatency = 150 * time.Millisecond
	srStall, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: stallCluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    &delayedEventPublisher{fakeCrucibleCluster: stallCluster, matchSubstr: eventStepMerged, delay: 200 * time.Millisecond},
		Scale:        stallScale,
	})
	require.NoError(t, err)
	defer closeQuietly(srStall.cb)
	_, _, err = srStall.runR7(t.Context())
	require.ErrorContains(t, err, "storm release progression latency")

	// Hard status-card retry cap fails prolonged R7 outage (final archived card dropped).
	capStatusCluster := newFakeCrucibleCluster()
	capStatusCluster.maxStatusAttempts = 1
	srCapStatus, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: capStatusCluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    capStatusCluster,
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srCapStatus.cb)
	capCtx, capCancel := context.WithTimeout(t.Context(), 400*time.Millisecond)
	defer capCancel()
	_, _, err = srCapStatus.runR7(capCtx)
	require.ErrorContains(t, err, "wait final archived status card")

	// Failing event publish during R7 step advancement propagates error.
	failPubCluster := newFakeCrucibleCluster()
	failPubCluster.failPublish = true
	srFailPub, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: failPubCluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    failPubCluster,
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srFailPub.cb)
	_, _, err = srFailPub.runR7(t.Context())
	require.ErrorContains(t, err, "publish")
}

type delayedEventPublisher struct {
	*fakeCrucibleCluster

	matchSubstr string
	delay       time.Duration
}

func (p *delayedEventPublisher) Publish(ctx context.Context, subject string, payload []byte) error {
	if strings.Contains(subject, p.matchSubstr) {
		waitContext(ctx, p.delay)
	}
	return p.fakeCrucibleCluster.Publish(ctx, subject, payload)
}

type dbProbingPublisher struct {
	*fakeCrucibleCluster

	proxiedHost *atomic.Value
	sawOutage   *atomic.Bool
}

func (p *dbProbingPublisher) Publish(ctx context.Context, subject string, payload []byte) error {
	if !strings.Contains(string(payload), "r8-db-a-deployed") {
		return p.fakeCrucibleCluster.Publish(ctx, subject, payload)
	}
	host, _ := p.proxiedHost.Load().(string)
	dialer := &net.Dialer{Timeout: 40 * time.Millisecond}
	probe := func() error {
		conn, err := dialer.DialContext(ctx, "tcp", host)
		if err != nil {
			return err
		}
		defer closeQuietly(conn)
		if err := conn.SetReadDeadline(time.Now().Add(40 * time.Millisecond)); err != nil {
			return err
		}
		buf := make([]byte, 1)
		n, readErr := conn.Read(buf)
		if n == 0 && readErr != nil {
			return readErr
		}
		return nil
	}
	if probe() != nil {
		p.sawOutage.Store(true)
	}
	go func() {
		for ctx.Err() == nil {
			if probe() == nil {
				if pubErr := p.fakeCrucibleCluster.Publish(ctx, subject, payload); pubErr != nil {
					return
				}
				return
			}
			waitContext(ctx, 10*time.Millisecond)
		}
	}()
	return nil
}

func TestR8_PoisonPillPendingAndTransientDBOutage(t *testing.T) {
	t.Parallel()

	// 1. Non-zero NumAckPending fails R8.
	cluster := newFakeCrucibleCluster()
	pub := &stubPendingPublisher{fakeCrucibleCluster: cluster, pending: 2}
	sr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: cluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    pub,
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(sr.cb)

	_, _, err = sr.runR8(t.Context())
	require.ErrorContains(t, err, "expected NumAckPending==0")

	// 2. Transient DB outage verifies proxy URL rewrite, outage during pause, and recovery after Resume.
	ln, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer closeQuietly(ln)
	var upstreamHits atomic.Int64
	go func() {
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			upstreamHits.Add(1)
			_, _ = conn.Write([]byte("1"))
			_ = conn.Close()
		}
	}()

	var proxiedHost atomic.Value
	var sawOutage atomic.Bool
	dbCluster := newFakeCrucibleCluster()
	probePub := &dbProbingPublisher{
		fakeCrucibleCluster: dbCluster,
		proxiedHost:         &proxiedHost,
		sawOutage:           &sawOutage,
	}
	srDB, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:  "/fake/crucible",
		DatabaseURL: "postgres://user:pass@" + ln.Addr().String() + "/crucible",
		StartProcess: func(ctx context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			if parsed, parseErr := url.Parse(cfg.DatabaseURL); parseErr == nil && parsed.Host != "" && parsed.Host != ln.Addr().String() {
				proxiedHost.Store(parsed.Host)
			}
			return dbCluster.startReplica(ctx, cfg)
		},
		CmdRunner: &fakeCmdRunner{},
		Publisher: probePub,
		Scale:     fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srDB.cb)

	detail, dispatches, err := srDB.runR8(t.Context())
	require.NoError(t, err)
	require.Equal(t, 4, dispatches)
	require.Contains(t, detail, "transient DB-outage Nak verified")
	gotHost, _ := proxiedHost.Load().(string)
	require.NotEmpty(t, gotHost)
	require.NotEqual(t, ln.Addr().String(), gotHost)
	require.True(t, sawOutage.Load(), "expected proxied DB probe to fail during DropAndPause")
	require.GreaterOrEqual(t, upstreamHits.Load(), int64(1), "expected proxied DB probe to reach upstream after Resume")
}

func TestR9_ErrorClassificationMatrix(t *testing.T) {
	t.Parallel()

	cluster := newFakeCrucibleCluster()
	sr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: cluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    cluster,
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(sr.cb)

	detail, dispatches, err := sr.runR9(t.Context())
	require.NoError(t, err)
	require.GreaterOrEqual(t, dispatches, 14)
	require.Contains(t, detail, "503/429/400/hang")
}

func TestR10_RaceAndAlwaysReplay(t *testing.T) {
	t.Parallel()

	// 1. go test -race failure propagates.
	srFailRace, err := newSuiteRunner(t.Context(), SuiteConfig{
		WorkspaceDir: t.TempDir(),
		BinaryPath:   "/fake/crucible",
		CmdRunner:    &failingCmdRunner{out: "DATA RACE", err: errors.New("exit 1")},
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srFailRace.cb)

	_, _, err = srFailRace.runR10(t.Context())
	require.ErrorContains(t, err, "go test -race failed")

	// 2. Always-replay passes when deployments > 0 and no RT0016 in logs.
	adminSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/deployments" {
			w.Header().Set(headerContentType, mimeJSON)
			_, _ = w.Write([]byte(`{"deployments":[{"id":"dp_1"}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer adminSrv.Close()

	cluster := newFakeCrucibleCluster()
	srReplay, err := newSuiteRunner(t.Context(), SuiteConfig{
		WorkspaceDir:            t.TempDir(),
		BinaryPath:              "/fake/crucible",
		RestateReplayIngressURL: adminSrv.URL,
		RestateReplayAdminURL:   adminSrv.URL,
		StartProcess:            cluster.startReplica,
		CmdRunner:               &fakeCmdRunner{},
		Publisher:               cluster,
		Scale:                   fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srReplay.cb)

	detail, dispatches, err := srReplay.runR10(t.Context())
	require.NoError(t, err)
	require.Equal(t, 2, dispatches)
	require.Contains(t, detail, "always-replay passed")

	// 3. RT0016 in replica logs fails R10.
	rtCluster := newFakeCrucibleCluster()
	srRT, err := newSuiteRunner(t.Context(), SuiteConfig{
		WorkspaceDir:            t.TempDir(),
		BinaryPath:              "/fake/crucible",
		RestateReplayIngressURL: adminSrv.URL,
		RestateReplayAdminURL:   adminSrv.URL,
		StartProcess: func(ctx context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			h, startErr := rtCluster.startReplica(ctx, cfg)
			if startErr != nil {
				return nil, startErr
			}
			return &logsHandle{ProcessHandle: h, logs: "ERROR RT0016 journal mismatch"}, nil
		},
		CmdRunner: &fakeCmdRunner{},
		Publisher: rtCluster,
		Scale:     fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srRT.cb)

	_, _, err = srRT.runR10(t.Context())
	require.ErrorContains(t, err, "RT0016")
}

func TestR7AndR8_FailureDetection(t *testing.T) {
	t.Parallel()

	// R7: tight IsolationMaxLatency triggers GET latency error.
	cluster := newFakeCrucibleCluster()
	tightScale := fastScale()
	tightScale.IsolationMaxLatency = time.Nanosecond
	srTight, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: cluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    cluster,
		Scale:        tightScale,
	})
	require.NoError(t, err)
	defer closeQuietly(srTight.cb)
	_, _, err = srTight.runR7(t.Context())
	require.ErrorContains(t, err, "latency")

	// R8: invalid DatabaseURL fails DB-outage proxy setup.
	srBadDB, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		DatabaseURL:  "not-a-valid-db-url",
		StartProcess: cluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    cluster,
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srBadDB.cb)
	_, _, err = srBadDB.runR8(t.Context())
	require.ErrorContains(t, err, "parse database URL")

	// R8: InspectStreamConsumers error propagates.
	errCluster := newFakeCrucibleCluster()
	errPub := &stubPendingPublisher{fakeCrucibleCluster: errCluster, statErr: errors.New("nats down")}
	srStatErr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: errCluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    errPub,
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srStatErr.cb)
	_, _, err = srStatErr.runR8(t.Context())
	require.ErrorContains(t, err, "inspect stream consumers")

	// R8: kind-mismatch step.completed mutating running code step B fails R8.
	kmCluster := newFakeCrucibleCluster()
	kmCluster.acceptKindMismatch = true
	srKM, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: kmCluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    kmCluster,
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srKM.cb)
	_, _, err = srKM.runR8(t.Context())
	require.ErrorContains(t, err, "kind-mismatch step.completed changed code step B status")
}

func TestR9_FailureDetection(t *testing.T) {
	t.Parallel()

	// R9: drifting idempotency key fails 503 check.
	driftCluster := newFakeCrucibleCluster()
	driftCluster.driftIdempotencyKey = true
	srDrift, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: driftCluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    driftCluster,
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srDrift.cb)
	_, _, err = srDrift.runR9(t.Context())
	require.ErrorContains(t, err, "Idempotency-Key mismatch")

	// R9: FreshRetryAfterMinWait too large (or ignoring Retry-After) fails 429 gap check.
	gapCluster := newFakeCrucibleCluster()
	gapCluster.ignoreRetryAfter = true
	gapScale := fastScale()
	gapScale.FreshRetryAfterSeconds = "4"
	gapScale.FreshRetryAfterMinWait = 500 * time.Millisecond
	srGap, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: gapCluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    gapCluster,
		Scale:        gapScale,
	})
	require.NoError(t, err)
	defer closeQuietly(srGap.cb)
	_, _, err = srGap.runR9(t.Context())
	require.ErrorContains(t, err, "429 retry gap")

	// R9: hard 8-attempt cap fails 10x 503 outage across restart.
	capCluster := newFakeCrucibleCluster()
	capCluster.maxDispatchAttempts = 8
	srCap, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: capCluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    capCluster,
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srCap.cb)
	capCtx, capCancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer capCancel()
	_, _, err = srCap.runR9(capCtx)
	require.ErrorContains(t, err, "wait 503 retries across restart")

	// R9: HangTimeoutMaxWait too small fails hang timeout check.
	hangCluster := newFakeCrucibleCluster()
	hangScale := fastScale()
	hangScale.HangTimeoutMaxWait = time.Nanosecond
	srHang, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: hangCluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    hangCluster,
		Scale:        hangScale,
	})
	require.NoError(t, err)
	defer closeQuietly(srHang.cb)
	_, _, err = srHang.runR9(t.Context())
	require.ErrorContains(t, err, "hang timeout")
}

func TestR10_FailureDetection(t *testing.T) {
	t.Parallel()
	cluster := newFakeCrucibleCluster()

	// R10: zero deployments with WorkspaceDir passes (skips replay), without WorkspaceDir fails.
	emptyAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(headerContentType, mimeJSON)
		_, _ = w.Write([]byte(`{"deployments":[]}`))
	}))
	defer emptyAdmin.Close()

	srEmptyWithWS, err := newSuiteRunner(t.Context(), SuiteConfig{
		WorkspaceDir:            t.TempDir(),
		BinaryPath:              "/fake/crucible",
		RestateReplayIngressURL: emptyAdmin.URL,
		RestateReplayAdminURL:   emptyAdmin.URL,
		StartProcess:            cluster.startReplica,
		CmdRunner:               &fakeCmdRunner{},
		Publisher:               cluster,
		Scale:                   fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srEmptyWithWS.cb)
	detail, dispatches, err := srEmptyWithWS.runR10(t.Context())
	require.NoError(t, err)
	require.GreaterOrEqual(t, dispatches, 2)
	require.Equal(t, "go test -race and crash-idempotency passed (replay skipped: no Restate deployment registered)", detail)

	srEmptyNoWS, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:              "/fake/crucible",
		RestateReplayIngressURL: emptyAdmin.URL,
		RestateReplayAdminURL:   emptyAdmin.URL,
		StartProcess:            cluster.startReplica,
		CmdRunner:               &fakeCmdRunner{},
		Publisher:               cluster,
		Scale:                   fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srEmptyNoWS.cb)
	_, _, err = srEmptyNoWS.runR10(t.Context())
	require.ErrorContains(t, err, "no Restate deployment registered")

	// R10: admin endpoint 500 fails runR10.
	errAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer errAdmin.Close()

	// R10: replay without WorkspaceDir returns race-skipped error.
	okAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(headerContentType, mimeJSON)
		_, _ = w.Write([]byte(`{"deployments":[{"id":"dp_1"}]}`))
	}))
	defer okAdmin.Close()
	noWSCluster := newFakeCrucibleCluster()
	srReplayNoWS, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:              "/fake/crucible",
		RestateReplayIngressURL: okAdmin.URL,
		RestateReplayAdminURL:   okAdmin.URL,
		StartProcess:            noWSCluster.startReplica,
		CmdRunner:               &fakeCmdRunner{},
		Publisher:               noWSCluster,
		Scale:                   fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srReplayNoWS.cb)
	_, _, err = srReplayNoWS.runR10(t.Context())
	require.ErrorContains(t, err, "go test -race was skipped")

	// R10: startReplica failure propagates.
	srReplayBadStart, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:              "/fake/crucible",
		RestateReplayIngressURL: okAdmin.URL,
		RestateReplayAdminURL:   okAdmin.URL,
		StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
			return nil, errors.New("replay start failed")
		},
		CmdRunner: &fakeCmdRunner{},
		Publisher: noWSCluster,
		Scale:     fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srReplayBadStart.cb)
	_, _, err = srReplayBadStart.runR10(t.Context())
	require.ErrorContains(t, err, "start replay replica")

	// R10: admin endpoint 500 fails runR10.
	srReplayBadAdmin, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:              "/fake/crucible",
		RestateReplayIngressURL: errAdmin.URL,
		RestateReplayAdminURL:   errAdmin.URL,
		StartProcess:            noWSCluster.startReplica,
		CmdRunner:               &fakeCmdRunner{},
		Publisher:               noWSCluster,
		Scale:                   fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srReplayBadAdmin.cb)
	_, _, err = srReplayBadAdmin.runR10(t.Context())
	require.ErrorContains(t, err, "query restate deployments")

	// R10: missing publisher with deployments > 0 fails ensureEventBus.
	srReplayNoBus, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:              "/fake/crucible",
		RestateReplayIngressURL: okAdmin.URL,
		RestateReplayAdminURL:   okAdmin.URL,
		StartProcess:            noWSCluster.startReplica,
		CmdRunner:               &fakeCmdRunner{},
		Scale:                   fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srReplayNoBus.cb)
	_, _, err = srReplayNoBus.runR10(t.Context())
	require.ErrorContains(t, err, "NATS event publisher is required")
}

func TestR10_CrashIdempotencyFailureModes(t *testing.T) {
	t.Parallel()
	emptyAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(headerContentType, mimeJSON)
		_, _ = w.Write([]byte(`{"deployments":[]}`))
	}))
	defer emptyAdmin.Close()

	// Zero deployments still runs crash-idempotency (failing event publish fails R10, no free pass).
	failPubCluster := newFakeCrucibleCluster()
	failPubCluster.failPublish = true
	srEmptyFailPub, err := newSuiteRunner(t.Context(), SuiteConfig{
		WorkspaceDir:            t.TempDir(),
		BinaryPath:              "/fake/crucible",
		RestateReplayIngressURL: emptyAdmin.URL,
		RestateReplayAdminURL:   emptyAdmin.URL,
		StartProcess:            failPubCluster.startReplica,
		CmdRunner:               &fakeCmdRunner{},
		Publisher:               failPubCluster,
		Scale:                   fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srEmptyFailPub.cb)
	_, _, err = srEmptyFailPub.runR10(t.Context())
	require.ErrorContains(t, err, "publish")

	// Zero deployments without publisher fails ensureEventBus in crash-idempotency.
	cluster := newFakeCrucibleCluster()
	srEmptyNoBus, err := newSuiteRunner(t.Context(), SuiteConfig{
		WorkspaceDir:            t.TempDir(),
		BinaryPath:              "/fake/crucible",
		RestateReplayIngressURL: emptyAdmin.URL,
		RestateReplayAdminURL:   emptyAdmin.URL,
		StartProcess:            cluster.startReplica,
		CmdRunner:               &fakeCmdRunner{},
		Scale:                   fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srEmptyNoBus.cb)
	_, _, err = srEmptyNoBus.runR10(t.Context())
	require.ErrorContains(t, err, "NATS event publisher is required")

	// Zero deployments with failing crash-idempotency replica start propagates error.
	var starts atomic.Int32
	srEmptyBadCrashStart, err := newSuiteRunner(t.Context(), SuiteConfig{
		WorkspaceDir:            t.TempDir(),
		BinaryPath:              "/fake/crucible",
		RestateReplayIngressURL: emptyAdmin.URL,
		RestateReplayAdminURL:   emptyAdmin.URL,
		StartProcess: func(ctx context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			if starts.Add(1) == 2 {
				return nil, errors.New("crash replica start failed")
			}
			return cluster.startReplica(ctx, cfg)
		},
		CmdRunner: &fakeCmdRunner{},
		Publisher: cluster,
		Scale:     fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srEmptyBadCrashStart.cb)
	_, _, err = srEmptyBadCrashStart.runR10(t.Context())
	require.ErrorContains(t, err, "start crash-idempotency replica")
}

func TestR8AndR9_RestartAndCancelErrors(t *testing.T) {
	t.Parallel()
	cluster := newFakeCrucibleCluster()
	tightScale := fastScale()
	tightScale.IsolationMaxLatency = time.Nanosecond
	srTight, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: cluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    cluster,
		Scale:        tightScale,
	})
	require.NoError(t, err)
	defer closeQuietly(srTight.cb)

	errAdmin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer errAdmin.Close()
	noWSCluster := newFakeCrucibleCluster()

	// R7: verifyR7ControlPlaneIsolation fails on 500 server.
	require.ErrorContains(t, srTight.verifyR7ControlPlaneIsolation(t.Context(), errAdmin.URL, "r-1"), "GET storm release")

	// R8: publish failure on poison pill propagates.
	failPubCluster := newFakeCrucibleCluster()
	failPubCluster.failPublish = true
	srFailPub, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: failPubCluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    failPubCluster,
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srFailPub.cb)
	_, err = srFailPub.runR8PoisonPillAndChaos(t.Context())
	require.ErrorContains(t, err, "publish poison pill")

	// R8: DB-outage startReplica failure propagates.
	srDBBadStart, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:  "/fake/crucible",
		DatabaseURL: "postgres://user:pass@127.0.0.1:5432/crucible",
		StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
			return nil, errors.New("db replica start failed")
		},
		CmdRunner: &fakeCmdRunner{},
		Publisher: noWSCluster,
		Scale:     fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srDBBadStart.cb)
	_, err = srDBBadStart.runR8TransientDBOutage(t.Context())
	require.ErrorContains(t, err, "start replica with proxied DB")

	// R8: DB-outage createRelease 500 propagates.
	srDBBadCreate, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:  "/fake/crucible",
		DatabaseURL: "postgres://user:pass@127.0.0.1:5432/crucible",
		StartProcess: func(_ context.Context, _ ProcessConfig) (ProcessHandle, error) {
			return &staticURLHandle{url: errAdmin.URL}, nil
		},
		CmdRunner: &fakeCmdRunner{},
		Publisher: noWSCluster,
		Scale:     fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srDBBadCreate.cb)
	_, err = srDBBadCreate.runR8TransientDBOutage(t.Context())
	require.ErrorContains(t, err, "create DB-outage release")

	// R8: restart failure after poison pills propagates.
	r8RestartCluster := newFakeCrucibleCluster()
	r8Starts := 0
	srR8RestartFail, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		StartProcess: func(ctx context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			r8Starts++
			if r8Starts == 2 {
				return nil, errors.New("r8 restart boom")
			}
			return r8RestartCluster.startReplica(ctx, cfg)
		},
		CmdRunner: &fakeCmdRunner{},
		Publisher: r8RestartCluster,
		Scale:     fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srR8RestartFail.cb)
	_, err = srR8RestartFail.runR8PoisonPillAndChaos(t.Context())
	require.ErrorContains(t, err, "restart replica for R8")

	// R9: restart failure after mid-backoff SIGKILL propagates.
	r9RestartCluster := newFakeCrucibleCluster()
	r9Starts := 0
	srR9RestartFail, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		StartProcess: func(ctx context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			r9Starts++
			if r9Starts == 2 {
				return nil, errors.New("r9 restart boom")
			}
			return r9RestartCluster.startReplica(ctx, cfg)
		},
		CmdRunner: &fakeCmdRunner{},
		Publisher: r9RestartCluster,
		Scale:     fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srR9RestartFail.cb)
	_, _, err = srR9RestartFail.runR9(t.Context())
	require.ErrorContains(t, err, "restart after mid-backoff SIGKILL")

	// Cancelled-context waitStepStatus returns context.Canceled.
	cancelCtx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, srTight.waitStepStatus(cancelCtx, errAdmin.URL, "r-1", "A", statusRunning), context.Canceled)
	require.ErrorIs(t, func() error {
		_, waitErr := srTight.cb.WaitForDispatchesQuiet(cancelCtx, "/never-seen", 0, time.Second)
		return waitErr
	}(), context.Canceled)
	require.ErrorIs(t, func() error {
		_, waitErr := srTight.cb.WaitForDispatchesQuiet(cancelCtx, "/never-seen", 1, time.Second)
		return waitErr
	}(), context.Canceled)
	require.ErrorIs(t, func() error {
		_, waitErr := srTight.cb.WaitForUniqueDispatches(cancelCtx, "/never-seen", 0, time.Second)
		return waitErr
	}(), context.Canceled)
	require.ErrorIs(t, func() error {
		_, waitErr := srTight.cb.WaitForUniqueDispatches(cancelCtx, "/never-seen", 1, time.Second)
		return waitErr
	}(), context.Canceled)
}

func TestStepDeleteConflicts_FailureModes(t *testing.T) {
	t.Parallel()
	srTight, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		CmdRunner:  &fakeCmdRunner{},
		Scale:      fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srTight.cb)

	delCSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/B" {
			w.WriteHeader(http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer delCSrv.Close()
	require.ErrorContains(t, srTight.verifyStepDeleteConflicts(t.Context(), delCSrv.URL), "delete pending step C failed")

	delASrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/B":
			w.WriteHeader(http.StatusConflict)
		case "/C":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer delASrv.Close()
	require.ErrorContains(t, srTight.verifyStepDeleteConflicts(t.Context(), delASrv.URL), "delete running step A")

	// Cover R9 createRelease error after mid-backoff restart.
	r9CreateCluster := newFakeCrucibleCluster()
	r9Count := 0
	srR9CreateFail, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		StartProcess: func(ctx context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			r9Count++
			if r9Count == 2 {
				return &staticURLHandle{url: delCSrv.URL}, nil
			}
			return r9CreateCluster.startReplica(ctx, cfg)
		},
		CmdRunner: &fakeCmdRunner{},
		Publisher: r9CreateCluster,
		Scale:     fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srR9CreateFail.cb)
	_, _, err = srR9CreateFail.runR9(t.Context())
	require.ErrorContains(t, err, "returned 500")
}

func TestR7FinalStatusCard_ClobberedAndUnsettled(t *testing.T) {
	t.Parallel()

	sr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		CmdRunner:  &fakeCmdRunner{},
		Scale:      fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(sr.cb)

	postCard := func(path, body string) {
		t.Helper()
		errDo := sr.doJSON(t.Context(), http.MethodPost, sr.cb.URL()+path, map[string]any{
			"release_id": "r1",
			"status":     body,
			"archived":   body == statusCompleted,
			"steps": []StatusCardStep{
				{ID: "A", Repo: "a", Kind: stepKindCode, Status: statusDeployed},
			},
		}, nil)
		require.NoError(t, errDo)
	}

	// 1. Fewer than 3 steps fails.
	postCard("/r7-short", statusCompleted)
	err = sr.verifyR7FinalStatusCard(t.Context(), "/r7-short")
	require.ErrorContains(t, err, "expected 3 steps")

	// 2. Clobbered by later non-archived card fails.
	postCard("/r7-clobber", statusCompleted)
	postCard("/r7-clobber", statusRunning)
	err = sr.verifyR7FinalStatusCard(t.Context(), "/r7-clobber")
	require.ErrorContains(t, err, "clobbered")

	// 3. Unsettled step in final card fails.
	err = sr.doJSON(t.Context(), http.MethodPost, sr.cb.URL()+"/r7-unsettled", StatusCardPayload{
		ReleaseID: "r1",
		Status:    statusCompleted,
		Archived:  true,
		Steps: []StatusCardStep{
			{ID: "A", Repo: "a", Kind: stepKindCode, Status: statusDeployed},
			{ID: "B", Repo: "b", Kind: stepKindCode, Status: statusDeployed},
			{ID: "C", Repo: "c", Kind: stepKindCode, Status: statusRunning},
		},
	}, nil)
	require.NoError(t, err)
	err = sr.verifyR7FinalStatusCard(t.Context(), "/r7-unsettled")
	require.ErrorContains(t, err, "not settled")

	// 4. Cancelled context during quiet window returns context.Canceled.
	cancelCtx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, sr.verifyR7FinalStatusCard(cancelCtx, "/r7-short"), context.Canceled)
}

func emitSiblingAsync(ctx context.Context, sr *suiteRunner, releaseID, dispatchID string) {
	go func() {
		if doErr := sr.doJSON(ctx, http.MethodPost, sr.cb.URL()+"/r7/sib", DispatchPayload{DispatchID: dispatchID, StepID: "S"}, nil); doErr != nil {
			return
		}
		if doErr := sr.doJSON(ctx, http.MethodPost, sr.cb.URL()+"/r7/sib-status", StatusCardPayload{ReleaseID: releaseID, Status: statusRunning}, nil); doErr != nil {
			return
		}
	}()
}

func TestR7ControlPlaneIsolation_SiblingAndCancelErrors(t *testing.T) {
	t.Parallel()

	// 1. Server succeeds on GET, fails on POST /v1/releases (sibling create).
	srvPostFail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			w.Header().Set(headerContentType, mimeJSON)
			_, _ = w.Write([]byte(`{"id":"r1","status":"running"}`))
			return
		}
		http.Error(w, "post boom", http.StatusInternalServerError)
	}))
	defer srvPostFail.Close()

	sr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		CmdRunner:  &fakeCmdRunner{},
		Scale:      fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(sr.cb)

	require.ErrorContains(t, sr.verifyR7ControlPlaneIsolation(t.Context(), srvPostFail.URL, "r1"), "create sibling release")

	testCtx := t.Context()
	// 2. Server succeeds on GET and POST, dispatches sibling, fails on cancel.
	srvCancelFail := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet:
			w.Header().Set(headerContentType, mimeJSON)
			_, _ = w.Write([]byte(`{"id":"r1","status":"running"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/releases":
			emitSiblingAsync(testCtx, sr, "sib-1", "d1")
			w.Header().Set(headerContentType, mimeJSON)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"sib-1","status":"running"}`))
		default:
			http.Error(w, "cancel boom", http.StatusInternalServerError)
		}
	}))
	defer srvCancelFail.Close()

	require.ErrorContains(t, sr.verifyR7ControlPlaneIsolation(t.Context(), srvCancelFail.URL, "r1"), "cancel sibling release")

	// 3. Server delays sibling dispatch and cancel beyond IsolationMaxLatency.
	slowScale := fastScale()
	slowScale.IsolationMaxLatency = 150 * time.Millisecond
	srSlow, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		CmdRunner:  &fakeCmdRunner{},
		Scale:      slowScale,
	})
	require.NoError(t, err)
	defer closeQuietly(srSlow.cb)

	srvSlowCancel := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet:
			w.Header().Set(headerContentType, mimeJSON)
			_, _ = w.Write([]byte(`{"id":"r1","status":"running"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/releases":
			emitSiblingAsync(testCtx, srSlow, "sib-1", "d1")
			w.Header().Set(headerContentType, mimeJSON)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"sib-1","status":"running"}`))
		default:
			waitContext(testCtx, 200*time.Millisecond)
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srvSlowCancel.Close()
	require.ErrorContains(t, srSlow.verifyR7ControlPlaneIsolation(t.Context(), srvSlowCancel.URL, "r1"), "cancel sibling release latency")

	srvSlowSib := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet:
			w.Header().Set(headerContentType, mimeJSON)
			_, _ = w.Write([]byte(`{"id":"r1","status":"running"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/releases":
			waitContext(testCtx, 200*time.Millisecond)
			emitSiblingAsync(testCtx, srSlow, "sib-2", "d2")
			w.Header().Set(headerContentType, mimeJSON)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"sib-2","status":"running"}`))
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srvSlowSib.Close()
	require.ErrorContains(t, srSlow.verifyR7ControlPlaneIsolation(t.Context(), srvSlowSib.URL, "r1"), "sibling release dispatch latency")

	// 4. Server dispatches sibling but never sends sibling status card.
	srNoCard, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		CmdRunner:  &fakeCmdRunner{},
		Scale:      fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srNoCard.cb)
	srvNoSibCard := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet:
			w.Header().Set(headerContentType, mimeJSON)
			_, _ = w.Write([]byte(`{"id":"r1","status":"running"}`))
		case r.Method == http.MethodPost && r.URL.Path == "/v1/releases":
			go func() {
				if doErr := srNoCard.doJSON(testCtx, http.MethodPost, srNoCard.cb.URL()+"/r7/sib", DispatchPayload{DispatchID: "d3", StepID: "S"}, nil); doErr != nil {
					return
				}
			}()
			w.Header().Set(headerContentType, mimeJSON)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"sib-3","status":"running"}`))
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srvNoSibCard.Close()
	noCardCtx, noCardCancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer noCardCancel()
	require.ErrorContains(t, srNoCard.verifyR7ControlPlaneIsolation(noCardCtx, srvNoSibCard.URL, "r1"), "wait sibling status card")

	// 5. advanceR7StepIsolated propagates waitAllDispatches error when context cancels.
	advCluster := newFakeCrucibleCluster()
	srAdv, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		CmdRunner:  &fakeCmdRunner{},
		Publisher:  advCluster,
		Scale:      fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srAdv.cb)
	advCtx, advCancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer advCancel()
	require.Error(t, srAdv.advanceR7StepIsolated(advCtx, "r-missing", "r7-a", "A", "/r7/never"))
}
