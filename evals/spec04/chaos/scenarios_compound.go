package chaos

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"
)

func (sr *suiteRunner) runR11(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "R11"); err != nil {
		return "", 0, err
	}
	proxy, rep1, rep2, err := sr.startTwoReplicasBehindProxy(ctx)
	if err != nil {
		return "", 0, err
	}
	defer closeQuietly(proxy)

	statusPaths := []string{"/r11/status-1", "/r11/status-2", "/r11/status-3"}
	for _, sp := range statusPaths {
		sr.cb.SetRule(sp, FaultRule{
			StatusSequence: []int{http.StatusTooManyRequests, http.StatusServiceUnavailable},
			RetryAfter:     sr.scale.RetryAfterSeconds,
		})
	}
	defer func() {
		for _, sp := range statusPaths {
			sr.cb.ClearRule(sp)
		}
	}()

	rel1Entered := make(chan struct{}, 1)
	rel1Release := make(chan struct{})
	released := false
	releaseRel1 := func() {
		if !released {
			released = true
			close(rel1Release)
		}
	}
	defer releaseRel1()

	sr.cb.SetRule("/r11/rel1-a", FaultRule{OnEntered: rel1Entered, Release: rel1Release})
	defer sr.cb.ClearRule("/r11/rel1-a")

	rel3Responded := make(chan struct{}, 1)
	sr.cb.SetRule("/r11/rel3-x", FaultRule{OnResponded: rel3Responded})
	defer sr.cb.ClearRule("/r11/rel3-x")

	rel1, rel2, rel3, err := sr.createR11Releases(ctx, rep1.baseURL, rep2.baseURL, statusPaths, rel1Entered)
	if err != nil {
		sr.stopReplica(ctx, rep2)
		sr.stopReplica(ctx, rep1)
		return "", 0, err
	}

	// Send SIGTERM to Replica 1 while /r11/rel1-a is held, and start replacement Replica 3 concurrently.
	stopCtx, stopCancel := context.WithTimeout(ctx, sr.scale.DrainTimeout)
	defer stopCancel()
	stopDone := make(chan error, 1)
	go func() {
		stopDone <- rep1.handle.Stop(stopCtx)
	}()
	drained := false
	defer func() {
		if !drained {
			releaseRel1()
			drainStopChannel(stopDone)
		}
	}()

	var rep3 *runningReplica
	err = runSteps(
		func() error {
			rep3Port, portErr := AllocatePort(ctx)
			if portErr != nil {
				return fmt.Errorf("allocate port for replacement replica 3: %w", portErr)
			}
			proxyAdvURL := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(proxy.Port()))
			var startErr error
			rep3, startErr = sr.startReplicaWithRestatePort(ctx, rep3Port, proxyAdvURL)
			if startErr != nil {
				return fmt.Errorf("start replacement replica 3 during drain: %w", startErr)
			}
			rep3TargetURL := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(rep3Port))
			if addErr := proxy.AddTarget(rep3TargetURL); addErr != nil {
				return fmt.Errorf("add replacement replica 3 to reverse proxy: %w", addErr)
			}
			return nil
		},
		func() error { return waitBarrier(ctx, rel3Responded, "r11 rel3-x 200 OK") },
	)
	if rep3 != nil {
		defer sr.stopReplica(ctx, rep3)
	}
	if err != nil {
		sr.stopReplica(ctx, rep2)
		return "", 0, err
	}
	killQuietly(rep2.handle)
	proxy.RemoveTarget("http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(rep2.restatePort)))
	sr.cb.ClearRule("/r11/rel3-x")

	if dupErr := sr.publishR11DuplicateEvents(ctx, rel3.ID); dupErr != nil {
		return "", 1, dupErr
	}

	sr.cb.ClearRule("/r11/rel1-a")
	releaseRel1()
	drained = true
	if drainErr := verifyGracefulDrain(stopCtx, rep1, stopDone); drainErr != nil {
		return "", 2, drainErr
	}
	proxy.RemoveTarget("http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(rep1.restatePort)))

	if err := sr.verifyR11Convergence(ctx, rep3.baseURL, rel1.ID, rel2.ID, rel3.ID, statusPaths); err != nil {
		return "", 6, err
	}
	return "active-active 2-replica compound chaos, rolling-deploy overlap, and archived status cards verified", 6, nil
}

func (sr *suiteRunner) createR11Releases(
	ctx context.Context,
	rep1URL, rep2URL string,
	statusPaths []string,
	rel1Entered <-chan struct{},
) (releaseResp, releaseResp, releaseResp, error) {
	rel1, err := sr.createRelease(ctx, rep1URL, createReleaseReq{
		Title:     "r11-compound-rel1",
		StatusURL: sr.cb.URL() + statusPaths[0],
		Steps: []stepSpec{
			{ID: "A", Repo: "r11-shared", Kind: stepKindCode, CallbackURL: sr.cb.URL() + "/r11/rel1-a"},
			{ID: "B", Repo: "r11-1b", Kind: stepKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + "/r11/rel1-b"},
		},
	})
	if err != nil {
		return releaseResp{}, releaseResp{}, releaseResp{}, fmt.Errorf("create r11 rel1: %w", err)
	}
	if waitErr := waitBarrier(ctx, rel1Entered, "r11 rel1-a callback entry"); waitErr != nil {
		return releaseResp{}, releaseResp{}, releaseResp{}, waitErr
	}
	rel2, err := sr.createRelease(ctx, rep2URL, createReleaseReq{
		Title:     "r11-compound-rel2",
		StatusURL: sr.cb.URL() + statusPaths[1],
		Steps: []stepSpec{
			{ID: "A", Repo: "r11-shared", Kind: stepKindCode, CallbackURL: sr.cb.URL() + "/r11/rel2-a"},
			{ID: "B", Repo: "r11-2b", Kind: stepKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + "/r11/rel2-b"},
		},
	})
	if err != nil {
		return releaseResp{}, releaseResp{}, releaseResp{}, fmt.Errorf("create r11 rel2: %w", err)
	}
	rel3, err := sr.createRelease(ctx, rep2URL, createReleaseReq{
		Title:     "r11-compound-rel3",
		StatusURL: sr.cb.URL() + statusPaths[2],
		Steps: []stepSpec{
			{ID: "X", Repo: "r11-3x", Kind: stepKindCode, CallbackURL: sr.cb.URL() + "/r11/rel3-x"},
			{ID: "Y", Repo: "r11-3y", Kind: stepKindCode, DependsOn: []string{"X"}, CallbackURL: sr.cb.URL() + "/r11/rel3-y"},
		},
	})
	if err != nil {
		return releaseResp{}, releaseResp{}, releaseResp{}, fmt.Errorf("create r11 rel3: %w", err)
	}
	return rel1, rel2, rel3, nil
}

func (sr *suiteRunner) publishR11DuplicateEvents(ctx context.Context, rel3ID string) error {
	if err := runSteps(
		func() error { return sr.publishStepEvent(ctx, rel3ID, "X", eventStepMerged, "r11-rel3-x-merged-dup") },
		func() error { return sr.publishStepEvent(ctx, rel3ID, "X", eventStepMerged, "r11-rel3-x-merged-dup") },
		func() error {
			return sr.publishStepEvent(ctx, rel3ID, "X", eventStepDeployed, "r11-rel3-x-deployed-dup")
		},
		func() error {
			return sr.publishStepEvent(ctx, rel3ID, "X", eventStepDeployed, "r11-rel3-x-deployed-dup")
		},
	); err != nil {
		return fmt.Errorf("publish duplicate NATS events during replica 2 SIGKILL: %w", err)
	}
	return nil
}

func drainStopChannel(stopDone <-chan error) {
	if err := <-stopDone; err != nil {
		slog.Debug("replica drain error during cleanup", "error", err)
	}
}

func verifyGracefulDrain(stopCtx context.Context, rep *runningReplica, stopDone <-chan error) error {
	if stopErr := <-stopDone; stopErr != nil {
		return fmt.Errorf("graceful SIGTERM drain of replica 1: %w", stopErr)
	}
	if stopCtx.Err() != nil {
		return fmt.Errorf("graceful SIGTERM drain of replica 1 timed out: %w", stopCtx.Err())
	}
	if waitErr := rep.handle.Wait(); waitErr != nil {
		return fmt.Errorf("replica 1 unclean exit on SIGTERM: %w", waitErr)
	}
	return nil
}

func (sr *suiteRunner) verifyR11Convergence(
	ctx context.Context,
	baseURL, rel1ID, rel2ID, rel3ID string,
	statusPaths []string,
) error {
	return runSteps(
		func() error { return sr.waitAllDispatches(ctx, "/r11/rel1-a", "/r11/rel3-y") },
		func() error {
			return sr.assertNoDispatches("per-repo exclusivity violated: r11-shared dispatched rel2-a before rel1-a deployed", "/r11/rel2-a")
		},
		func() error { return sr.publishMergedAndDeployed(ctx, rel1ID, "r11-1", "A") },
		func() error { return sr.waitAllDispatches(ctx, "/r11/rel1-b", "/r11/rel2-a") },
		func() error { return sr.publishMergedAndDeployed(ctx, rel1ID, "r11-1", "B") },
		func() error { return sr.publishMergedAndDeployed(ctx, rel2ID, "r11-2", "A") },
		func() error { return sr.waitAllDispatches(ctx, "/r11/rel2-b") },
		func() error { return sr.publishMergedAndDeployed(ctx, rel2ID, "r11-2", "B") },
		func() error { return sr.publishMergedAndDeployed(ctx, rel3ID, "r11-3", "Y") },
		func() error { return sr.waitReleaseStatus(ctx, baseURL, rel1ID, statusCompleted) },
		func() error { return sr.waitReleaseStatus(ctx, baseURL, rel2ID, statusCompleted) },
		func() error { return sr.waitReleaseStatus(ctx, baseURL, rel3ID, statusCompleted) },
		func() error { return sr.verifyFinalArchivedStatusCard(ctx, statusPaths[0]) },
		func() error { return sr.verifyFinalArchivedStatusCard(ctx, statusPaths[1]) },
		func() error { return sr.verifyFinalArchivedStatusCard(ctx, statusPaths[2]) },
		func() error { return assertSameIdempotencyKey(sr.cb.Attempts("/r11/rel1-a")) },
		func() error { return assertSameIdempotencyKey(sr.cb.Attempts("/r11/rel1-b")) },
		func() error { return assertSameIdempotencyKey(sr.cb.Attempts("/r11/rel2-a")) },
		func() error { return assertSameIdempotencyKey(sr.cb.Attempts("/r11/rel2-b")) },
		func() error { return assertSameIdempotencyKey(sr.cb.Attempts("/r11/rel3-x")) },
		func() error { return assertSameIdempotencyKey(sr.cb.Attempts("/r11/rel3-y")) },
	)
}

func (sr *suiteRunner) verifyFinalArchivedStatusCard(ctx context.Context, statusPath string) error {
	_, err := sr.cb.WaitForStatusCard(ctx, statusPath, isArchivedCompletedCard)
	if err != nil {
		return fmt.Errorf("wait final archived status card %s: %w", statusPath, err)
	}
	if err := sleepCtx(ctx, sr.scale.QuietWindow); err != nil {
		return err
	}
	return checkArchivedCardSequence(statusPath, sr.cb.StatusCards(statusPath))
}

func isArchivedCompletedCard(rec StatusCardRecord) bool {
	return rec.ResponseStatus >= 200 && rec.ResponseStatus < 300 &&
		rec.Payload.Status == statusCompleted && rec.Payload.Archived
}

func checkArchivedCardSequence(statusPath string, cards []StatusCardRecord) error {
	seenArchived := false
	var archivedSeq int64
	var lastOK *StatusCardRecord
	for i := range cards {
		rec := &cards[i]
		if rec.ResponseStatus < 200 || rec.ResponseStatus >= 300 {
			continue
		}
		if seenArchived {
			if err := validatePostArchiveCard(statusPath, rec, archivedSeq); err != nil {
				return err
			}
		}
		if rec.Payload.Archived && rec.Payload.Status == statusCompleted {
			seenArchived = true
			archivedSeq = max(archivedSeq, rec.Payload.Sequence)
		}
		lastOK = rec
	}
	if lastOK == nil || !lastOK.Payload.Archived || lastOK.Payload.Status != statusCompleted {
		return fmt.Errorf("final status card on %s clobbered or missing archived completed snapshot", statusPath)
	}
	return nil
}

func validatePostArchiveCard(statusPath string, rec *StatusCardRecord, archivedSeq int64) error {
	if !rec.Payload.Archived || rec.Payload.Status != statusCompleted {
		return fmt.Errorf("stale status card clobbered archived snapshot on %s (status=%q, archived=%v)", statusPath, rec.Payload.Status, rec.Payload.Archived)
	}
	if archivedSeq > 0 && rec.Payload.Sequence > 0 && rec.Payload.Sequence < archivedSeq {
		return fmt.Errorf("lower-sequence status card clobbered archived snapshot on %s (seq=%d < %d)", statusPath, rec.Payload.Sequence, archivedSeq)
	}
	return nil
}

func (sr *suiteRunner) runR12(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "R12"); err != nil {
		return "", 0, err
	}
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}

	scaleDispatches, err := sr.runR12ScaleIsolation(ctx, rep.baseURL)
	if err != nil {
		sr.stopReplica(ctx, rep)
		return "", scaleDispatches, err
	}

	timeoutDispatches, repAfter, err := sr.runR12CrashSafeTimeoutAndVerdictRace(ctx, rep)
	if repAfter != nil {
		defer sr.stopReplica(ctx, repAfter)
	}
	if err != nil {
		return "", scaleDispatches + timeoutDispatches, err
	}
	return fmt.Sprintf("scale isolation (%d releases) and crash-safe step timeout/verdict race verified", sr.scale.ScaleReleaseCount), scaleDispatches + timeoutDispatches, nil
}

func (sr *suiteRunner) runR12ScaleIsolation(ctx context.Context, baseURL string) (int, error) {
	count := sr.scale.ScaleReleaseCount
	releases := make([]releaseResp, count)
	errCh := make(chan error, count)
	var wg sync.WaitGroup
	for i := range count {
		wg.Go(func() {
			rel, createErr := sr.createRelease(ctx, baseURL, createReleaseReq{
				Title: fmt.Sprintf("r12-scale-%d", i),
				Steps: []stepSpec{
					{
						ID:          "S",
						Repo:        fmt.Sprintf("r12-scale-repo-%d", i),
						Kind:        stepKindCode,
						CallbackURL: fmt.Sprintf("%s/r12/scale/%d", sr.cb.URL(), i),
					},
				},
			})
			if createErr != nil {
				errCh <- fmt.Errorf("create scale release %d: %w", i, createErr)
				return
			}
			releases[i] = rel
		})
	}
	wg.Wait()
	close(errCh)
	for createErr := range errCh {
		return 0, createErr
	}

	hotRel := releases[0]
	hammerCtx, cancelHammer := context.WithCancel(ctx)
	var hammerWG sync.WaitGroup
	hammerWG.Go(func() {
		sr.hammerHotRelease(hammerCtx, baseURL, hotRel.ID)
	})
	defer func() {
		cancelHammer()
		hammerWG.Wait()
	}()

	canaryStart := time.Now()
	canary, err := sr.createRelease(ctx, baseURL, createReleaseReq{
		Title: "r12-canary",
		Steps: []stepSpec{
			{ID: "A", Repo: "r12-canary-repo", Kind: stepKindCode, CallbackURL: sr.cb.URL() + "/r12/canary-a"},
			{ID: "D", Repo: "r12-canary-del", Kind: stepKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + "/r12/canary-d"},
		},
	})
	if err != nil {
		return count, fmt.Errorf("create canary release under load: %w", err)
	}
	err = runSteps(
		func() error { return sr.waitAllDispatches(ctx, "/r12/canary-a") },
		func() error {
			status, delErr := sr.doJSONStatusCode(ctx, http.MethodDelete, baseURL+"/v1/releases/"+canary.ID+"/steps/D", nil)
			if delErr != nil || (status != http.StatusOK && status != http.StatusNoContent) {
				return fmt.Errorf("mutate canary release under load (delete D status=%d): %w", status, delErr)
			}
			return nil
		},
		func() error { return sr.publishMergedAndDeployed(ctx, canary.ID, "r12-canary", "A") },
		func() error { return sr.waitReleaseStatus(ctx, baseURL, canary.ID, statusCompleted) },
	)
	if err != nil {
		return count + 1, fmt.Errorf("canary release under load: %w", err)
	}
	if elapsed := time.Since(canaryStart); elapsed > sr.scale.ScaleIsolationMaxLatency {
		return count + 1, fmt.Errorf("canary release latency under %d-release load (%s) > %s (head-of-line blocking)", count, elapsed, sr.scale.ScaleIsolationMaxLatency)
	}
	return count + 1, nil
}

func (sr *suiteRunner) hammerHotRelease(ctx context.Context, baseURL, releaseID string) {
	for i := 0; ctx.Err() == nil; i++ {
		if _, err := sr.getRelease(ctx, baseURL, releaseID); err != nil {
			slog.Debug("r12 hot release GET error", "error", err)
		}
		if _, err := sr.doJSONStatusCode(ctx, http.MethodPost, baseURL+"/v1/releases/"+releaseID+"/steps/S/retry", nil); err != nil {
			slog.Debug("r12 hot release retry error", "error", err)
		}
		if err := sr.publishStepEvent(ctx, releaseID, "S", eventStepMerged, fmt.Sprintf("r12-hot-ev-%d", i)); err != nil {
			slog.Debug("r12 hot release event error", "error", err)
		}
		if !waitContext(ctx, sr.scale.PollInterval) {
			return
		}
	}
}

func (sr *suiteRunner) runR12CrashSafeTimeoutAndVerdictRace(ctx context.Context, rep1 *runningReplica) (int, *runningReplica, error) {
	restatePort := rep1.restatePort
	advertiseURL := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(restatePort))

	var relTimeout, relWaiter releaseResp
	err := runSteps(
		func() error {
			var createErr error
			relTimeout, createErr = sr.createRelease(ctx, rep1.baseURL, createReleaseReq{
				Title: "r12-timeout-holder",
				Steps: []stepSpec{
					{
						ID:             "T1",
						Repo:           "r12-timeout-repo",
						Kind:           stepKindCode,
						CallbackURL:    sr.cb.URL() + "/r12/t1",
						TimeoutSeconds: sr.scale.StepTimeoutSeconds,
					},
				},
			})
			return createErr
		},
		func() error { return sr.waitAllDispatches(ctx, "/r12/t1") },
		func() error {
			var createErr error
			relWaiter, createErr = sr.createRelease(ctx, rep1.baseURL, createReleaseReq{
				Title: "r12-timeout-waiter",
				Steps: []stepSpec{
					{
						ID:          "W1",
						Repo:        "r12-timeout-repo",
						Kind:        stepKindCode,
						CallbackURL: sr.cb.URL() + "/r12/w1",
					},
				},
			})
			return createErr
		},
		func() error { return sleepCtx(ctx, sr.scale.PollInterval) },
		func() error {
			return sr.assertNoDispatches("r12-timeout-repo waiter dispatched before T1 timed out", "/r12/w1")
		},
	)
	if err != nil {
		return 1, rep1, err
	}

	// SIGKILL and restart replica mid-timeout.
	killQuietly(rep1.handle)
	rep2, err := sr.startReplicaWithRestatePort(ctx, restatePort, advertiseURL)
	if err != nil {
		return 1, nil, fmt.Errorf("restart replica mid-timeout: %w", err)
	}

	timeoutBudget := sr.scale.CrashRecoveryMaxWait + time.Duration(sr.scale.StepTimeoutSeconds)*time.Second
	timeoutCtx, cancelTimeout := context.WithTimeout(ctx, timeoutBudget)
	defer cancelTimeout()

	err = runSteps(
		func() error { return sr.waitStepStatus(timeoutCtx, rep2.baseURL, relTimeout.ID, "T1", statusFailed) },
		func() error { return sr.waitAllDispatches(timeoutCtx, "/r12/w1") },
		func() error { return sr.publishMergedAndDeployed(timeoutCtx, relWaiter.ID, "r12-w1", "W1") },
		func() error { return sr.waitReleaseStatus(timeoutCtx, rep2.baseURL, relWaiter.ID, statusCompleted) },
	)
	if err != nil {
		return 2, rep2, fmt.Errorf("crash-safe step timeout recovery: %w", err)
	}

	// Part B.b: Gate step timeout racing POST /verdict near expiration.
	t2Timeout := max(2, sr.scale.StepTimeoutSeconds-1)
	var (
		relRace       releaseResp
		settledStatus string
	)
	err = runSteps(
		func() error {
			var createErr error
			relRace, createErr = sr.createRelease(ctx, rep2.baseURL, createReleaseReq{
				Title: "r12-verdict-timeout-race",
				Steps: []stepSpec{
					{
						ID:             "T2",
						Kind:           stepKindGate,
						CallbackURL:    sr.cb.URL() + "/r12/t2",
						TimeoutSeconds: t2Timeout,
					},
				},
			})
			return createErr
		},
		func() error { return sr.waitAllDispatches(ctx, "/r12/t2") },
		func() error {
			nearExpiry := max(time.Duration(t2Timeout)*time.Second-150*time.Millisecond, sr.scale.PollInterval)
			return sleepCtx(ctx, nearExpiry)
		},
		func() error {
			status, verdictErr := sr.doJSONStatusCode(ctx, http.MethodPost, rep2.baseURL+"/v1/releases/"+relRace.ID+"/steps/T2/verdict", verdictReq{
				Status:  statusCompleted,
				Summary: "r12-race-verdict",
			})
			if verdictErr != nil || !isAcceptableRaceStatus(status) {
				return fmt.Errorf("verdict race on T2 (status=%d): %w", status, verdictErr)
			}
			return nil
		},
		func() error {
			var waitErr error
			settledStatus, waitErr = sr.waitStepAnyStatus(ctx, rep2.baseURL, relRace.ID, "T2", statusCompleted, statusFailed)
			return waitErr
		},
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error {
			gotAfter, getErr := sr.getRelease(ctx, rep2.baseURL, relRace.ID)
			if getErr != nil {
				return fmt.Errorf("get r12 race release after quiet window: %w", getErr)
			}
			for _, st := range gotAfter.Steps {
				if st.ID == "T2" && st.Status != settledStatus {
					return fmt.Errorf("T2 terminal status mutated during quiet window: %q -> %q", settledStatus, st.Status)
				}
			}
			return nil
		},
	)
	if err != nil {
		return 3, rep2, err
	}
	return 3, rep2, nil
}
