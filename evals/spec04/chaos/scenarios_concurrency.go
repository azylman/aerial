package chaos

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"
)

func (sr *suiteRunner) startTwoReplicasBehindProxy(ctx context.Context) (*ReverseProxy, *runningReplica, *runningReplica, error) {
	var ports [2]int
	for i := range ports {
		p, err := AllocatePort(ctx)
		if err != nil {
			return nil, nil, nil, err
		}
		ports[i] = p
	}
	targets := []string{
		"http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(ports[0])),
		"http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(ports[1])),
	}
	var (
		proxy *ReverseProxy
		err   error
	)
	if sr.cfg.AdvertiseHost != "127.0.0.1" && sr.cfg.AdvertiseHost != "localhost" {
		proxy, err = StartReverseProxyOnAddr(ctx, ":0", targets)
	} else {
		proxy, err = StartReverseProxy(ctx, targets)
	}
	if err != nil {
		return nil, nil, nil, err
	}

	proxyAdvURL := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(proxy.Port()))
	rep1, err := sr.startReplicaWithRestatePort(ctx, ports[0], proxyAdvURL)
	if err != nil {
		closeQuietly(proxy)
		return nil, nil, nil, err
	}
	rep2, err := sr.startReplicaWithRestatePort(ctx, ports[1], proxyAdvURL)
	if err != nil {
		sr.stopReplica(ctx, rep1)
		closeQuietly(proxy)
		return nil, nil, nil, err
	}
	return proxy, rep1, rep2, nil
}

func (sr *suiteRunner) runR4(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "R4"); err != nil {
		return "", 0, err
	}
	proxy, rep1, rep2, err := sr.startTwoReplicasBehindProxy(ctx)
	if err != nil {
		return "", 0, err
	}
	defer closeQuietly(proxy)
	defer sr.stopReplica(ctx, rep2)
	defer sr.stopReplica(ctx, rep1)

	rel, err := sr.createRelease(ctx, rep1.baseURL, createReleaseReq{
		Title: "r4-same-release-race",
		Steps: []stepSpec{
			{ID: "A", Repo: "r4-a", Kind: stepKindCode, CallbackURL: sr.cb.URL() + "/r4/a"},
			{ID: "B", Repo: "r4-b", Kind: stepKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + "/r4/b"},
		},
	})
	if err != nil {
		return "", 0, fmt.Errorf("create r4 release: %w", err)
	}
	if waitErr := sr.waitAllDispatches(ctx, "/r4/a"); waitErr != nil {
		return "", 0, waitErr
	}

	// Concurrently mutate and read the same release across both replicas.
	raceErrs := make(chan error, 4)
	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		if appErr := sr.appendStep(ctx, rep1.baseURL, rel.ID, stepSpec{
			ID:          "C",
			Repo:        "r4-c",
			Kind:        stepKindCode,
			DependsOn:   []string{"A"},
			CallbackURL: sr.cb.URL() + "/r4/c",
		}); appErr != nil {
			raceErrs <- fmt.Errorf("concurrent append C on replica 1: %w", appErr)
		}
	}()
	go func() {
		defer wg.Done()
		if retErr := sr.retryStep(ctx, rep2.baseURL, rel.ID, "A"); retErr != nil {
			raceErrs <- fmt.Errorf("concurrent retry A on replica 2: %w", retErr)
		}
	}()
	go func() {
		defer wg.Done()
		if _, getErr := sr.getRelease(ctx, rep1.baseURL, rel.ID); getErr != nil {
			raceErrs <- fmt.Errorf("concurrent GET on replica 1: %w", getErr)
		}
	}()
	go func() {
		defer wg.Done()
		if _, getErr := sr.getRelease(ctx, rep2.baseURL, rel.ID); getErr != nil {
			raceErrs <- fmt.Errorf("concurrent GET on replica 2: %w", getErr)
		}
	}()
	wg.Wait()
	close(raceErrs)
	for e := range raceErrs {
		if e != nil {
			return "", 1, e
		}
	}

	err = runSteps(
		func() error {
			if _, waitErr := sr.cb.WaitForUniqueDispatches(ctx, "/r4/a", 2, sr.scale.PollInterval); waitErr != nil {
				return fmt.Errorf("wait retried A dispatch: %w", waitErr)
			}
			return nil
		},
		func() error { return sr.publishMergedAndDeployed(ctx, rel.ID, "r4", "A") },
		func() error { return sr.waitAllDispatches(ctx, "/r4/b", "/r4/c") },
		func() error { return sr.publishMergedAndDeployed(ctx, rel.ID, "r4", "B", "C") },
		func() error { return sr.waitReleaseStatus(ctx, rep1.baseURL, rel.ID, statusCompleted) },
		func() error { return sr.waitReleaseStatus(ctx, rep2.baseURL, rel.ID, statusCompleted) },
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error { return assertSameIdempotencyKey(sr.cb.Attempts("/r4/b")) },
		func() error { return assertSameIdempotencyKey(sr.cb.Attempts("/r4/c")) },
	)
	if err != nil {
		return "", 2, err
	}
	return "same-release 2-replica mutation race converged with consistent idempotency keys", 4, nil
}

func (sr *suiteRunner) runR5(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "R5"); err != nil {
		return "", 0, err
	}
	proxy, rep1, rep2, err := sr.startTwoReplicasBehindProxy(ctx)
	if err != nil {
		return "", 0, err
	}
	defer closeQuietly(proxy)
	defer sr.stopReplica(ctx, rep2)

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	released := false
	releaseOnce := func() {
		if !released {
			released = true
			close(release)
		}
	}
	defer releaseOnce()

	sr.cb.SetRule("/r5/rel1-a", FaultRule{
		OnEntered: entered,
		Release:   release,
	})
	defer sr.cb.ClearRule("/r5/rel1-a")

	rel1, err := sr.createRelease(ctx, rep1.baseURL, createReleaseReq{
		Title: "r5-drain-rel1",
		Steps: []stepSpec{
			{ID: "A", Repo: "r5-1a", Kind: stepKindCode, CallbackURL: sr.cb.URL() + "/r5/rel1-a"},
			{ID: "B", Repo: "r5-1b", Kind: stepKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + "/r5/rel1-b"},
		},
	})
	if err != nil {
		sr.stopReplica(ctx, rep1)
		return "", 0, fmt.Errorf("create rel1: %w", err)
	}
	if waitErr := waitBarrier(ctx, entered, "rel1-a callback entry"); waitErr != nil {
		sr.stopReplica(ctx, rep1)
		return "", 0, waitErr
	}

	// Send SIGTERM to replica 1 while releasing the in-flight callback and launching rel2 on replica 2.
	stopCtx, stopCancel := context.WithTimeout(ctx, sr.scale.DrainTimeout)
	defer stopCancel()
	stopDone := make(chan error, 1)
	go func() {
		stopDone <- rep1.handle.Stop(stopCtx)
	}()

	sr.cb.ClearRule("/r5/rel1-a")
	releaseOnce()

	rel2, err := sr.createRelease(ctx, rep2.baseURL, createReleaseReq{
		Title: "r5-drain-rel2",
		Steps: []stepSpec{
			{ID: "X", Repo: "r5-2x", Kind: stepKindCode, CallbackURL: sr.cb.URL() + "/r5/rel2-x"},
			{ID: "Y", Repo: "r5-2y", Kind: stepKindCode, DependsOn: []string{"X"}, CallbackURL: sr.cb.URL() + "/r5/rel2-y"},
		},
	})
	if err != nil {
		if stopErr := <-stopDone; stopErr != nil {
			return "", 1, fmt.Errorf("create rel2 on replica 2 (%w); stop replica 1: %w", err, stopErr)
		}
		return "", 1, fmt.Errorf("create rel2 on replica 2: %w", err)
	}

	if stopErr := <-stopDone; stopErr != nil {
		return "", 1, fmt.Errorf("graceful SIGTERM drain of replica 1: %w", stopErr)
	}
	if stopCtx.Err() != nil {
		return "", 1, fmt.Errorf("graceful SIGTERM drain of replica 1 timed out: %w", stopCtx.Err())
	}

	err = runSteps(
		func() error { return sr.waitAllDispatches(ctx, "/r5/rel1-a", "/r5/rel2-x") },
		func() error { return sr.publishMergedAndDeployed(ctx, rel1.ID, "r5-1", "A") },
		func() error { return sr.publishMergedAndDeployed(ctx, rel2.ID, "r5-2", "X") },
		func() error { return sr.waitAllDispatches(ctx, "/r5/rel1-b", "/r5/rel2-y") },
		func() error { return sr.publishMergedAndDeployed(ctx, rel1.ID, "r5-1", "B") },
		func() error { return sr.publishMergedAndDeployed(ctx, rel2.ID, "r5-2", "Y") },
		func() error { return sr.waitReleaseStatus(ctx, rep2.baseURL, rel1.ID, statusCompleted) },
		func() error { return sr.waitReleaseStatus(ctx, rep2.baseURL, rel2.ID, statusCompleted) },
		func() error { return assertSameIdempotencyKey(sr.cb.Attempts("/r5/rel1-a")) },
		func() error { return assertSameIdempotencyKey(sr.cb.Attempts("/r5/rel1-b")) },
		func() error { return assertSameIdempotencyKey(sr.cb.Attempts("/r5/rel2-x")) },
		func() error { return assertSameIdempotencyKey(sr.cb.Attempts("/r5/rel2-y")) },
	)
	if err != nil {
		return "", 2, err
	}
	return "live 2-replica SIGTERM rolling drain converged cleanly", 4, nil
}

func (sr *suiteRunner) runR6(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "R6"); err != nil {
		return "", 0, err
	}

	midEntered := make(chan struct{}, 1)
	midRelease := make(chan struct{})
	defer close(midRelease)
	sr.cb.SetRule("/r6/mid-a", FaultRule{
		OnEntered: midEntered,
		Release:   midRelease,
	})

	rep1, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	restatePort := rep1.restatePort
	advertiseURL := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(restatePort))

	var rel1 releaseResp
	err = runSteps(
		func() error {
			var createErr error
			rel1, createErr = sr.createRelease(ctx, rep1.baseURL, createReleaseReq{
				Title: "r6-mid-kill",
				Steps: []stepSpec{
					{ID: "A", Repo: "r6-1a", Kind: stepKindCode, CallbackURL: sr.cb.URL() + "/r6/mid-a"},
					{ID: "B", Repo: "r6-1b", Kind: stepKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + "/r6/mid-b"},
				},
			})
			return createErr
		},
		func() error { return waitBarrier(ctx, midEntered, "mid-dispatch entry") },
	)
	if err != nil {
		sr.stopReplica(ctx, rep1)
		return "", 0, err
	}
	killQuietly(rep1.handle)
	sr.cb.ClearRule("/r6/mid-a")

	// Phase 1: Mid-dispatch SIGKILL recovery within CrashRecoveryMaxWait.
	phase1Start := time.Now()
	phase1Ctx, phase1Cancel := context.WithTimeout(ctx, sr.scale.CrashRecoveryMaxWait)
	defer phase1Cancel()

	rep2, err := sr.startReplicaWithRestatePort(ctx, restatePort, advertiseURL)
	if err != nil {
		return "", 0, fmt.Errorf("restart after mid-dispatch kill: %w", err)
	}
	if elapsed := time.Since(phase1Start); elapsed > sr.scale.CrashRecoveryMaxWait {
		sr.stopReplica(ctx, rep2)
		return "", 0, fmt.Errorf("mid-dispatch crash recovery took %s (> %s)", elapsed, sr.scale.CrashRecoveryMaxWait)
	}
	err = runSteps(
		func() error { return sr.waitAllDispatches(phase1Ctx, "/r6/mid-a") },
		func() error {
			attemptsMid := sr.cb.Attempts("/r6/mid-a")
			if len(attemptsMid) < 2 {
				return fmt.Errorf("expected pre-kill and post-kill attempts for A, got %d", len(attemptsMid))
			}
			return assertSameIdempotencyKey(attemptsMid)
		},
		func() error { return sr.publishStepEvent(ctx, rel1.ID, "A", eventStepMerged, "r6-a-merged") },
		func() error { return sleepCtx(ctx, sr.scale.PostKillWait) },
	)
	if err != nil {
		sr.stopReplica(ctx, rep2)
		return "", 1, err
	}
	killQuietly(rep2.handle)

	// Phase 2: Post-event SIGKILL recovery within CrashRecoveryMaxWait.
	phase2Start := time.Now()
	phase2Ctx, phase2Cancel := context.WithTimeout(ctx, sr.scale.CrashRecoveryMaxWait)
	defer phase2Cancel()

	rep3, err := sr.startReplicaWithRestatePort(ctx, restatePort, advertiseURL)
	if err != nil {
		return "", 1, fmt.Errorf("restart after post-event kill: %w", err)
	}
	err = runSteps(
		func() error { return sr.waitAllDispatches(phase2Ctx, "/r6/mid-b") },
		func() error { return sr.publishStepEvent(phase2Ctx, rel1.ID, "A", eventStepDeployed, "r6-a-deployed") },
		func() error { return sr.publishMergedAndDeployed(phase2Ctx, rel1.ID, "r6-r1", "B") },
		func() error { return sr.waitReleaseStatus(phase2Ctx, rep3.baseURL, rel1.ID, statusCompleted) },
		func() error {
			if elapsed := time.Since(phase2Start); elapsed > sr.scale.CrashRecoveryMaxWait {
				return fmt.Errorf("post-event crash recovery took %s (> %s)", elapsed, sr.scale.CrashRecoveryMaxWait)
			}
			return nil
		},
		func() error { return assertSameIdempotencyKey(sr.cb.Attempts("/r6/mid-a")) },
		func() error { return assertSameIdempotencyKey(sr.cb.Attempts("/r6/mid-b")) },
	)
	if err != nil {
		sr.stopReplica(ctx, rep3)
		return "", 1, fmt.Errorf("converge release 1 after post-event kill: %w", err)
	}

	// Phase 3: Post-200 SIGKILL recovery within CrashRecoveryMaxWait.
	if err := sr.runR6Post200Kill(ctx, rep3, restatePort, advertiseURL); err != nil {
		return "", 2, err
	}
	return fmt.Sprintf("SIGKILL mid-dispatch, post-event, and post-200 recovery verified within %s SLA", sr.scale.CrashRecoveryMaxWait), 4, nil
}

func (sr *suiteRunner) runR6Post200Kill(ctx context.Context, rep3 *runningReplica, restatePort int, advertiseURL string) error {
	postResponded := make(chan struct{}, 1)
	sr.cb.SetRule("/r6/post-a", FaultRule{OnResponded: postResponded})
	defer sr.cb.ClearRule("/r6/post-a")

	var rel2 releaseResp
	err := runSteps(
		func() error {
			var createErr error
			rel2, createErr = sr.createRelease(ctx, rep3.baseURL, createReleaseReq{
				Title: "r6-post-200-kill",
				Steps: []stepSpec{
					{ID: "A", Repo: "r6-2a", Kind: stepKindCode, CallbackURL: sr.cb.URL() + "/r6/post-a"},
					{ID: "B", Repo: "r6-2b", Kind: stepKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + "/r6/post-b"},
				},
			})
			return createErr
		},
		func() error { return waitBarrier(ctx, postResponded, "post-200 response") },
		func() error { return sleepCtx(ctx, sr.scale.PostKillWait) },
	)
	if err != nil {
		sr.stopReplica(ctx, rep3)
		return err
	}
	killQuietly(rep3.handle)
	sr.cb.ClearRule("/r6/post-a")

	phase3Start := time.Now()
	phase3Ctx, phase3Cancel := context.WithTimeout(ctx, sr.scale.CrashRecoveryMaxWait)
	defer phase3Cancel()

	rep4, err := sr.startReplicaWithRestatePort(ctx, restatePort, advertiseURL)
	if err != nil {
		return fmt.Errorf("restart after post-200 kill: %w", err)
	}
	defer sr.stopReplica(ctx, rep4)

	return runSteps(
		func() error { return sr.publishMergedAndDeployed(phase3Ctx, rel2.ID, "r6-r2", "A") },
		func() error { return sr.waitAllDispatches(phase3Ctx, "/r6/post-b") },
		func() error { return sr.publishMergedAndDeployed(phase3Ctx, rel2.ID, "r6-r2", "B") },
		func() error { return sr.waitReleaseStatus(phase3Ctx, rep4.baseURL, rel2.ID, statusCompleted) },
		func() error {
			if elapsed := time.Since(phase3Start); elapsed > sr.scale.CrashRecoveryMaxWait {
				return fmt.Errorf("post-200 crash recovery took %s (> %s)", elapsed, sr.scale.CrashRecoveryMaxWait)
			}
			return assertSameIdempotencyKey(sr.cb.Dispatches("/r6/post-a"))
		},
	)
}
