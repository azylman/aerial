package chaos

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestR11_HappyPath(t *testing.T) {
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

	detail, dispatches, err := sr.runR11(t.Context())
	require.NoError(t, err)
	require.Equal(t, 6, dispatches)
	require.Contains(t, detail, "compound chaos")
}

func TestR11_DetectsStaleStatusCardClobber(t *testing.T) {
	t.Parallel()
	cluster := newFakeCrucibleCluster()
	cluster.clobberArchivedCard = true

	sr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: cluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    cluster,
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(sr.cb)

	_, _, err = sr.runR11(t.Context())
	require.Error(t, err)
	require.Contains(t, err.Error(), "clobbered archived snapshot")
}

func TestR12_HappyPath(t *testing.T) {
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

	detail, dispatches, err := sr.runR12(t.Context())
	require.NoError(t, err)
	require.Equal(t, 8, dispatches)
	require.Contains(t, detail, "scale isolation")
}

func TestR12_DetectsHeadOfLineLatencyViolation(t *testing.T) {
	t.Parallel()
	cluster := newFakeCrucibleCluster()
	cluster.createDelay = 60 * time.Millisecond

	scale := fastScale()
	scale.ScaleIsolationMaxLatency = 30 * time.Millisecond
	sr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: cluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    cluster,
		Scale:        scale,
	})
	require.NoError(t, err)
	defer closeQuietly(sr.cb)

	_, _, err = sr.runR12(t.Context())
	require.Error(t, err)
	require.Contains(t, err.Error(), "head-of-line blocking")
}

func TestR12_DetectsLostTimeoutAcrossSIGKILL(t *testing.T) {
	t.Parallel()
	cluster := newFakeCrucibleCluster()
	cluster.dropTimeoutOnKill = true

	scale := fastScale()
	scale.CrashRecoveryMaxWait = 120 * time.Millisecond
	scale.StepTimeoutSeconds = 1
	sr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: cluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    cluster,
		Scale:        scale,
	})
	require.NoError(t, err)
	defer closeQuietly(sr.cb)

	_, _, err = sr.runR12(t.Context())
	require.Error(t, err)
	require.Contains(t, err.Error(), "crash-safe step timeout recovery")
	require.ErrorIs(t, err, context.DeadlineExceeded)
}

func TestCheckArchivedCardSequence_Errors(t *testing.T) {
	t.Parallel()

	err := checkArchivedCardSequence("/status", nil)
	require.ErrorContains(t, err, "missing archived completed snapshot")

	err = checkArchivedCardSequence("/status", []StatusCardRecord{
		{ResponseStatus: 503, Payload: StatusCardPayload{Status: statusRunning}},
	})
	require.ErrorContains(t, err, "missing archived completed snapshot")

	err = checkArchivedCardSequence("/status", []StatusCardRecord{
		{ResponseStatus: 200, Payload: StatusCardPayload{Status: statusCompleted, Archived: true, Sequence: 5}},
		{ResponseStatus: 200, Payload: StatusCardPayload{Status: statusCompleted, Archived: true, Sequence: 3}},
	})
	require.ErrorContains(t, err, "lower-sequence status card clobbered")

	err = checkArchivedCardSequence("/status", []StatusCardRecord{
		{ResponseStatus: 200, Payload: StatusCardPayload{Status: statusCompleted, Archived: true, Sequence: 5}},
		{ResponseStatus: 200, Payload: StatusCardPayload{Status: statusRunning, Archived: false, Sequence: 6}},
	})
	require.ErrorContains(t, err, "stale status card clobbered")
}

func TestVerifyGracefulDrain_Errors(t *testing.T) {
	t.Parallel()

	stopDone := make(chan error, 1)
	stopDone <- context.DeadlineExceeded
	drainStopChannel(stopDone)

	stopErrCh := make(chan error, 1)
	stopErrCh <- context.DeadlineExceeded
	err := verifyGracefulDrain(t.Context(), &runningReplica{handle: &errProcessHandle{}}, stopErrCh)
	require.ErrorContains(t, err, "graceful SIGTERM drain")

	cancelledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	okCh := make(chan error, 1)
	okCh <- nil
	err = verifyGracefulDrain(cancelledCtx, &runningReplica{handle: &errProcessHandle{}}, okCh)
	require.ErrorContains(t, err, "timed out")

	waitErrCh := make(chan error, 1)
	waitErrCh <- nil
	err = verifyGracefulDrain(t.Context(), &runningReplica{handle: &waitErrHandle{ProcessHandle: &errProcessHandle{}}}, waitErrCh)
	require.ErrorContains(t, err, "unclean exit on SIGTERM")
}

func TestR11AndR12_PreconditionErrors(t *testing.T) {
	t.Parallel()

	srNoBus, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		CmdRunner:  &fakeCmdRunner{},
		Scale:      fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srNoBus.cb)

	_, _, err = srNoBus.runR11(t.Context())
	require.ErrorContains(t, err, "NATS event publisher is required for R11")
	_, _, err = srNoBus.runR12(t.Context())
	require.ErrorContains(t, err, "NATS event publisher is required for R12")

	cluster := newFakeCrucibleCluster()
	cluster.failPublish = true
	srFailPub, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: cluster.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    cluster,
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srFailPub.cb)

	_, _, err = srFailPub.runR11(t.Context())
	require.ErrorContains(t, err, "publish duplicate NATS events")
}

func TestR11AndR12_ReplicaStartAndLockErrors(t *testing.T) {
	t.Parallel()

	// R11 fails when replacement replica 3 fails to start during drain.
	cluster3 := newFakeCrucibleCluster()
	var calls3 atomic.Int32
	sr3, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		CmdRunner:  &fakeCmdRunner{},
		Publisher:  cluster3,
		Scale:      fastScale(),
		StartProcess: func(ctx context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			if calls3.Add(1) == 3 {
				return nil, errors.New("replica 3 start boom")
			}
			return cluster3.startReplica(ctx, cfg)
		},
	})
	require.NoError(t, err)
	defer closeQuietly(sr3.cb)
	_, _, err = sr3.runR11(t.Context())
	require.ErrorContains(t, err, "start replacement replica 3")

	// R12 fails when canary delete mutation fails under load.
	clusterDel := newFakeCrucibleCluster()
	clusterDel.failDelete = true
	srDel, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: clusterDel.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    clusterDel,
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srDel.cb)
	_, _, err = srDel.runR12(t.Context())
	require.ErrorContains(t, err, "mutate canary release under load")

	// R12 fails when repo lock is bypassed and waiter dispatches before T1 times out.
	clusterLock := newFakeCrucibleCluster()
	clusterLock.skipRepoLock = true
	srLock, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath:   "/fake/crucible",
		StartProcess: clusterLock.startReplica,
		CmdRunner:    &fakeCmdRunner{},
		Publisher:    clusterLock,
		Scale:        fastScale(),
	})
	require.NoError(t, err)
	defer closeQuietly(srLock.cb)
	_, _, err = srLock.runR12(t.Context())
	require.ErrorContains(t, err, "r12-timeout-repo waiter dispatched before T1 timed out")

	// verifyFinalArchivedStatusCard fails on timeout when no archived card arrives.
	cancelledCtx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorContains(t, srLock.verifyFinalArchivedStatusCard(cancelledCtx, "/missing"), "wait final archived status card")

	// R12 fails when restart replica mid-timeout fails to start.
	clusterRestart := newFakeCrucibleCluster()
	var restartCalls atomic.Int32
	srRestart, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		CmdRunner:  &fakeCmdRunner{},
		Publisher:  clusterRestart,
		Scale:      fastScale(),
		StartProcess: func(ctx context.Context, cfg ProcessConfig) (ProcessHandle, error) {
			if restartCalls.Add(1) == 2 {
				return nil, errors.New("restart boom")
			}
			return clusterRestart.startReplica(ctx, cfg)
		},
	})
	require.NoError(t, err)
	defer closeQuietly(srRestart.cb)
	_, _, err = srRestart.runR12(t.Context())
	require.ErrorContains(t, err, "restart replica mid-timeout")
}

func TestR11AndR12_StartupAndCreateErrors(t *testing.T) {
	t.Parallel()

	cluster := newFakeCrucibleCluster()
	srStartErr, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		CmdRunner:  &fakeCmdRunner{},
		Publisher:  cluster,
		Scale:      fastScale(),
		StartProcess: func(context.Context, ProcessConfig) (ProcessHandle, error) {
			return nil, errors.New("start boom")
		},
	})
	require.NoError(t, err)
	defer closeQuietly(srStartErr.cb)

	_, _, err = srStartErr.runR11(t.Context())
	require.ErrorContains(t, err, "start boom")
	_, _, err = srStartErr.runR12(t.Context())
	require.ErrorContains(t, err, "start boom")

	// Cover createR11Releases barrier timeout and runR12ScaleIsolation create error.
	srBadHTTP, err := newSuiteRunner(t.Context(), SuiteConfig{
		BinaryPath: "/fake/crucible",
		CmdRunner:  &fakeCmdRunner{},
		Publisher:  cluster,
		Scale:      fastScale(),
		StartProcess: func(context.Context, ProcessConfig) (ProcessHandle, error) {
			return &errProcessHandle{}, nil
		},
	})
	require.NoError(t, err)
	defer closeQuietly(srBadHTTP.cb)

	_, _, err = srBadHTTP.runR11(t.Context())
	require.ErrorContains(t, err, "create r11 rel1")
	_, _, err = srBadHTTP.runR12(t.Context())
	require.ErrorContains(t, err, "create scale release")
}
