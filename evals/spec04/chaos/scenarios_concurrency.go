package chaos

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"slices"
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
			{ID: "D", Repo: "r4-d", Kind: stepKindCode, DependsOn: []string{"B"}, CallbackURL: sr.cb.URL() + "/r4/d"},
			{ID: "G", Kind: stepKindGate, CallbackURL: sr.cb.URL() + "/r4/g"},
		},
	})
	if err != nil {
		return "", 0, fmt.Errorf("create r4 release: %w", err)
	}
	if waitErr := sr.waitAllDispatches(ctx, "/r4/a", "/r4/g"); waitErr != nil {
		return "", 0, waitErr
	}

	retryAccepted, raceErr := sr.runR4MutationRace(ctx, rep1.baseURL, rep2.baseURL, rel.ID)
	if raceErr != nil {
		return "", 2, raceErr
	}

	err = runSteps(
		func() error {
			if !retryAccepted {
				return nil
			}
			if _, waitErr := sr.cb.WaitForUniqueDispatches(ctx, "/r4/a", 2, sr.scale.PollInterval); waitErr != nil {
				return fmt.Errorf("wait retried /r4/a dispatch: %w", waitErr)
			}
			return nil
		},
		func() error { return sr.waitAllDispatches(ctx, "/r4/b", "/r4/c") },
		func() error { return sr.waitStepStatus(ctx, rep1.baseURL, rel.ID, "A", statusMerged) },
		func() error { return sr.publishStepEvent(ctx, rel.ID, "A", eventStepDeployed, "r4-a-deployed") },
		func() error { return sr.publishMergedAndDeployed(ctx, rel.ID, "r4", "B", "C") },
		func() error { return sr.waitReleaseStatus(ctx, rep1.baseURL, rel.ID, statusCompleted) },
		func() error { return sr.waitReleaseStatus(ctx, rep2.baseURL, rel.ID, statusCompleted) },
		func() error { return sr.assertStepAbsent(ctx, rep1.baseURL, rel.ID, "D") },
		func() error { return sr.assertNoDispatches("deleted pending step D was dispatched", "/r4/d") },
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error { return assertSameIdempotencyKey(sr.cb.Attempts("/r4/b")) },
		func() error { return assertSameIdempotencyKey(sr.cb.Attempts("/r4/c")) },
	)
	if err != nil {
		return "", 2, err
	}
	return "same-release 2-replica mutation race converged with consistent idempotency keys", 4, nil
}

func (sr *suiteRunner) runR4MutationRace(ctx context.Context, rep1URL, rep2URL, releaseID string) (bool, error) {
	var (
		retryMu       sync.Mutex
		retryAccepted bool
	)
	ops := []func() error{
		func() error {
			if err := sr.appendStep(ctx, rep1URL, releaseID, stepSpec{
				ID:          "C",
				Repo:        "r4-c",
				Kind:        stepKindCode,
				DependsOn:   []string{"A"},
				CallbackURL: sr.cb.URL() + "/r4/c",
			}); err != nil {
				return fmt.Errorf("concurrent append C on replica 1: %w", err)
			}
			return nil
		},
		func() error {
			status, err := sr.doJSONStatusCode(ctx, http.MethodDelete, rep2URL+"/v1/releases/"+releaseID+"/steps/D", nil)
			if err != nil || (status != http.StatusOK && status != http.StatusNoContent) {
				return fmt.Errorf("concurrent delete D on replica 2 (status=%d): %w", status, err)
			}
			return nil
		},
		func() error {
			status, err := sr.doJSONStatusCode(ctx, http.MethodPost, rep2URL+"/v1/releases/"+releaseID+"/steps/A/retry", nil)
			if err != nil || !isAcceptableRaceStatus(status) {
				return fmt.Errorf("concurrent retry A on replica 2 (status=%d): %w", status, err)
			}
			if status >= http.StatusOK && status < http.StatusMultipleChoices {
				retryMu.Lock()
				retryAccepted = true
				retryMu.Unlock()
			}
			return nil
		},
		func() error {
			status, err := sr.doJSONStatusCode(ctx, http.MethodPost, rep1URL+"/v1/releases/"+releaseID+"/steps/G/verdict", verdictReq{
				Status:  statusCompleted,
				Summary: "r4-gate-ok",
			})
			if err != nil || !isAcceptableRaceStatus(status) {
				return fmt.Errorf("concurrent verdict G on replica 1 (status=%d): %w", status, err)
			}
			return nil
		},
		func() error {
			if err := sr.publishStepEvent(ctx, releaseID, "A", eventStepMerged, "r4-a-merged-race"); err != nil {
				return fmt.Errorf("concurrent event publish A merged: %w", err)
			}
			return nil
		},
		func() error {
			if _, err := sr.getRelease(ctx, rep1URL, releaseID); err != nil {
				return fmt.Errorf("concurrent GET on replica 1: %w", err)
			}
			return nil
		},
		func() error {
			if _, err := sr.getRelease(ctx, rep2URL, releaseID); err != nil {
				return fmt.Errorf("concurrent GET on replica 2: %w", err)
			}
			return nil
		},
	}

	raceErrs := make(chan error, len(ops))
	var wg sync.WaitGroup
	for _, op := range ops {
		wg.Add(1)
		go func(fn func() error) {
			defer wg.Done()
			if err := fn(); err != nil {
				raceErrs <- err
			}
		}(op)
	}
	wg.Wait()
	close(raceErrs)
	for err := range raceErrs {
		return false, err
	}
	return retryAccepted, nil
}

func isAcceptableRaceStatus(status int) bool {
	switch status {
	case http.StatusOK, http.StatusCreated, http.StatusAccepted, http.StatusNoContent,
		http.StatusConflict, http.StatusPreconditionFailed:
		return true
	default:
		return false
	}
}

func (sr *suiteRunner) assertStepAbsent(ctx context.Context, baseURL, releaseID, stepID string) error {
	got, err := sr.getRelease(ctx, baseURL, releaseID)
	if err != nil {
		return fmt.Errorf("final GET release %s: %w", releaseID, err)
	}
	for _, st := range got.Steps {
		if st.ID == stepID {
			return fmt.Errorf("deleted step %s still present in release (status=%q)", stepID, st.Status)
		}
	}
	return nil
}

func (sr *suiteRunner) waitStepStatus(ctx context.Context, baseURL, releaseID, stepID, wantStatus string) error {
	_, err := sr.waitStepAnyStatus(ctx, baseURL, releaseID, stepID, wantStatus)
	return err
}

func (sr *suiteRunner) waitStepAnyStatus(ctx context.Context, baseURL, releaseID, stepID string, wantStatuses ...string) (string, error) {
	ticker := time.NewTicker(sr.scale.PollInterval)
	defer ticker.Stop()
	var lastStatus string
	for {
		got, err := sr.getRelease(ctx, baseURL, releaseID)
		if err == nil {
			for _, st := range got.Steps {
				if st.ID == stepID {
					lastStatus = st.Status
					if slices.Contains(wantStatuses, st.Status) {
						return st.Status, nil
					}
					break
				}
			}
		}
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("wait step %s status %v (last %q): %w", stepID, wantStatuses, lastStatus, ctx.Err())
		case <-ticker.C:
		}
	}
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

	// Send SIGTERM to replica 1 while keeping the callback held briefly so draining starts first.
	stopCtx, stopCancel := context.WithTimeout(ctx, sr.scale.DrainTimeout)
	defer stopCancel()
	stopDone := make(chan error, 1)
	go func() {
		stopDone <- rep1.handle.Stop(stopCtx)
	}()

	var rel2 releaseResp
	drainErr := runSteps(
		func() error { return sleepCtx(ctx, sr.scale.PollInterval) },
		func() error {
			var createErr error
			rel2, createErr = sr.createRelease(ctx, rep2.baseURL, createReleaseReq{
				Title: "r5-drain-rel2",
				Steps: []stepSpec{
					{ID: "X", Repo: "r5-2x", Kind: stepKindCode, CallbackURL: sr.cb.URL() + "/r5/rel2-x"},
					{ID: "Y", Repo: "r5-2y", Kind: stepKindCode, DependsOn: []string{"X"}, CallbackURL: sr.cb.URL() + "/r5/rel2-y"},
				},
			})
			return createErr
		},
		func() error { return sr.waitAllDispatches(ctx, "/r5/rel2-x") },
		func() error { return sr.publishMergedAndDeployed(ctx, rel2.ID, "r5-2", "X") },
	)

	sr.cb.ClearRule("/r5/rel1-a")
	releaseOnce()

	stopErr := <-stopDone
	if drainErr != nil {
		return "", 1, fmt.Errorf("advance rel2 during replica 1 drain: %w", drainErr)
	}
	if stopErr != nil {
		return "", 2, fmt.Errorf("graceful SIGTERM drain of replica 1: %w", stopErr)
	}
	if stopCtx.Err() != nil {
		return "", 2, fmt.Errorf("graceful SIGTERM drain of replica 1 timed out: %w", stopCtx.Err())
	}
	if waitErr := rep1.handle.Wait(); waitErr != nil {
		return "", 2, fmt.Errorf("replica 1 unclean exit on SIGTERM: %w", waitErr)
	}

	// Start replacement replica 3 behind replica 1's proxy slot.
	proxyAdvURL := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(proxy.Port()))
	rep3, err := sr.startReplicaWithRestatePort(ctx, rep1.restatePort, proxyAdvURL)
	if err != nil {
		return "", 2, fmt.Errorf("start replacement replica 3: %w", err)
	}
	defer sr.stopReplica(ctx, rep3)

	err = runSteps(
		func() error { return sr.waitAllDispatches(ctx, "/r5/rel1-a", "/r5/rel2-y") },
		func() error { return sr.publishMergedAndDeployed(ctx, rel1.ID, "r5-1", "A") },
		func() error { return sr.waitAllDispatches(ctx, "/r5/rel1-b") },
		func() error { return sr.publishMergedAndDeployed(ctx, rel1.ID, "r5-1", "B") },
		func() error { return sr.publishMergedAndDeployed(ctx, rel2.ID, "r5-2", "Y") },
		func() error { return sr.waitReleaseStatus(ctx, rep3.baseURL, rel1.ID, statusCompleted) },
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

	// Phase 1: Mid-dispatch SIGKILL recovery within CrashRecoveryMaxWait (measured from readiness).
	rep2, err := sr.startReplicaWithRestatePort(ctx, restatePort, advertiseURL)
	if err != nil {
		return "", 0, fmt.Errorf("restart after mid-dispatch kill: %w", err)
	}
	phase1Ctx, phase1Cancel := context.WithTimeout(ctx, sr.scale.CrashRecoveryMaxWait)
	defer phase1Cancel()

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

	// Phase 2: Post-event SIGKILL recovery within CrashRecoveryMaxWait (measured from readiness).
	rep3, err := sr.startReplicaWithRestatePort(ctx, restatePort, advertiseURL)
	if err != nil {
		return "", 1, fmt.Errorf("restart after post-event kill: %w", err)
	}
	phase2Ctx, phase2Cancel := context.WithTimeout(ctx, sr.scale.CrashRecoveryMaxWait)
	defer phase2Cancel()

	err = runSteps(
		func() error { return sr.waitAllDispatches(phase2Ctx, "/r6/mid-b") },
		func() error { return sr.publishStepEvent(phase2Ctx, rel1.ID, "A", eventStepDeployed, "r6-a-deployed") },
		func() error { return sr.publishMergedAndDeployed(phase2Ctx, rel1.ID, "r6-r1", "B") },
		func() error { return sr.waitReleaseStatus(phase2Ctx, rep3.baseURL, rel1.ID, statusCompleted) },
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

	rep4, err := sr.startReplicaWithRestatePort(ctx, restatePort, advertiseURL)
	if err != nil {
		return fmt.Errorf("restart after post-200 kill: %w", err)
	}
	defer sr.stopReplica(ctx, rep4)

	phase3Ctx, phase3Cancel := context.WithTimeout(ctx, sr.scale.CrashRecoveryMaxWait)
	defer phase3Cancel()

	return runSteps(
		func() error { return sr.publishMergedAndDeployed(phase3Ctx, rel2.ID, "r6-r2", "A") },
		func() error { return sr.waitAllDispatches(phase3Ctx, "/r6/post-b") },
		func() error { return sr.publishMergedAndDeployed(phase3Ctx, rel2.ID, "r6-r2", "B") },
		func() error { return sr.waitReleaseStatus(phase3Ctx, rep4.baseURL, rel2.ID, statusCompleted) },
		func() error { return assertSameIdempotencyKey(sr.cb.Dispatches("/r6/post-a")) },
	)
}
