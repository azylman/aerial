package chaos

import (
	"context"
	"fmt"
	"sync"
	"time"
)

func (sr *suiteRunner) runB6(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "B6"); err != nil {
		return "", 0, err
	}
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	hangPath := "/b6/hang"
	sr.cb.SetRule(hangPath, FaultRule{HangCount: 1})
	defer sr.cb.ClearRule(hangPath)

	var ord orderResp
	var recs []WebhookRecord
	err = runSteps(
		func() error {
			var e error
			ord, e = sr.createOrder(ctx, rep.baseURL, createOrderReq{TenantID: "b6-hang-tenant", CallbackURL: sr.cb.URL() + hangPath})
			return e
		},
		func() error {
			var e error
			recs, e = sr.cb.WaitForDispatches(ctx, hangPath, 1)
			return e
		},
		func() error {
			attempts := sr.cb.Attempts(hangPath)
			if len(attempts) < 2 {
				return fmt.Errorf("expected hung attempt plus retry, got %d attempts", len(attempts))
			}
			if keyErr := assertSameIdempotencyKey(attempts); keyErr != nil {
				return keyErr
			}
			hangEnd := attempts[0].CancelledAt
			if hangEnd.IsZero() {
				hangEnd = attempts[1].ReceivedAt
			}
			if dur := hangEnd.Sub(attempts[0].ReceivedAt); dur > sr.scale.HangTimeoutMaxWait {
				return fmt.Errorf("hang timeout %s > %s", dur, sr.scale.HangTimeoutMaxWait)
			}
			return nil
		},
		func() error { return sr.waitOrderStatus(ctx, rep.baseURL, ord.ID, statusFulfilled) },
	)
	if err != nil {
		return "", len(recs), err
	}
	return "hung-receiver timeout isolation and idempotent retry verified", len(recs), nil
}

func (sr *suiteRunner) runB7(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "B7"); err != nil {
		return "", 0, err
	}
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	for i := range sr.scale.SlowTenantCount {
		sr.cb.SetRule(fmt.Sprintf("/b7/slow-%d", i), FaultRule{Delay: sr.scale.SlowCallbackDelay})
	}
	defer func() {
		for i := range sr.scale.SlowTenantCount {
			sr.cb.ClearRule(fmt.Sprintf("/b7/slow-%d", i))
		}
	}()

	var wg sync.WaitGroup
	errCh := make(chan error, sr.scale.TotalTenantCount)
	for i := range sr.scale.TotalTenantCount {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			var path string
			if idx < sr.scale.SlowTenantCount {
				path = fmt.Sprintf("/b7/slow-%d", idx)
			} else {
				path = fmt.Sprintf("/b7/fast-%d", idx)
			}
			if _, createErr := sr.createOrder(ctx, rep.baseURL, createOrderReq{
				TenantID:    fmt.Sprintf("b7-tenant-%d", idx),
				CallbackURL: sr.cb.URL() + path,
			}); createErr != nil {
				errCh <- fmt.Errorf("create tenant %d order: %w", idx, createErr)
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for createErr := range errCh {
		return "", 0, createErr
	}

	canaryPath := "/b7/canary"
	canaryStart := time.Now()
	canary, err := sr.createOrder(ctx, rep.baseURL, createOrderReq{
		TenantID:    "b7-canary",
		CallbackURL: sr.cb.URL() + canaryPath,
	})
	if err != nil {
		return "", 0, fmt.Errorf("create canary order: %w", err)
	}
	recs, err := sr.cb.WaitForDispatches(ctx, canaryPath, 1)
	if err != nil {
		return "", 0, fmt.Errorf("wait canary dispatch: %w", err)
	}
	if err := sr.waitOrderStatus(ctx, rep.baseURL, canary.ID, statusFulfilled); err != nil {
		return "", len(recs), err
	}
	elapsed := time.Since(canaryStart)
	if elapsed > sr.scale.CanaryMaxLatency {
		return "", len(recs), fmt.Errorf("canary fulfillment latency %s > %s (head-of-line blocking)", elapsed, sr.scale.CanaryMaxLatency)
	}
	return fmt.Sprintf("cross-tenant canary fulfilled in %s across %d concurrent tenants", elapsed.Round(time.Millisecond), sr.scale.TotalTenantCount), len(recs), nil
}

func (sr *suiteRunner) runB8(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "B8"); err != nil {
		return "", 0, err
	}
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	// (a) Cancel order, then publish a late order.fulfilled event to ORDER_EVENTS.
	latePath := "/b8/late"
	lateRelease := make(chan struct{})
	sr.cb.SetRule(latePath, FaultRule{Release: lateRelease})
	defer func() {
		close(lateRelease)
		sr.cb.ClearRule(latePath)
	}()

	racePath := "/b8/race"
	entered := make(chan struct{}, 1)
	raceRelease := make(chan struct{})
	sr.cb.SetRule(racePath, FaultRule{OnEntered: entered, Release: raceRelease})
	defer sr.cb.ClearRule(racePath)

	var ord1, ord2 orderResp
	err = runSteps(
		func() error {
			var e error
			ord1, e = sr.createOrder(ctx, rep.baseURL, createOrderReq{
				TenantID:    "b8-late-tenant",
				CallbackURL: sr.cb.URL() + latePath,
			})
			return e
		},
		func() error { _, e := sr.cancelOrder(ctx, rep.baseURL, ord1.ID); return e },
		func() error {
			return sr.publishOrderEvent(ctx, ord1.ID, ord1.TenantID, eventOrderFulfilled, "b8-late-fulfilled")
		},
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error {
			return sr.assertOrderCancelled(ctx, rep.baseURL, ord1.ID, "late order.fulfilled")
		},
		func() error {
			var e error
			ord2, e = sr.createOrder(ctx, rep.baseURL, createOrderReq{
				TenantID:    "b8-race-tenant",
				CallbackURL: sr.cb.URL() + racePath,
			})
			return e
		},
		func() error { return waitBarrier(ctx, entered, "B8 in-flight webhook entry") },
		func() error { _, e := sr.cancelOrder(ctx, rep.baseURL, ord2.ID); return e },
		func() error { close(raceRelease); return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error {
			return sr.assertOrderCancelled(ctx, rep.baseURL, ord2.ID, "in-flight webhook completion")
		},
	)
	if err != nil {
		select {
		case <-raceRelease:
		default:
			close(raceRelease)
		}
		return "", 0, err
	}
	return "terminal-state immutability verified against late events and in-flight webhook race", len(sr.cb.Dispatches(racePath)), nil
}

func (sr *suiteRunner) assertOrderCancelled(ctx context.Context, baseURL, id, contextLabel string) error {
	got, err := sr.getOrder(ctx, baseURL, id)
	if err != nil {
		return err
	}
	if got.Status != statusCancelled {
		return fmt.Errorf("%s overwrote order %s to %q (want %q)", contextLabel, id, got.Status, statusCancelled)
	}
	return nil
}

func (sr *suiteRunner) runB9(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "B9"); err != nil {
		return "", 0, err
	}

	// (a) SIGKILL crash recovery during in-flight webhook.
	killDispatches, err := sr.runB9SigkillRecovery(ctx)
	if err != nil {
		return "", killDispatches, err
	}

	// (b) SIGTERM graceful drain during in-flight webhook.
	drainDispatches, err := sr.runB9SigtermDrain(ctx)
	if err != nil {
		return "", killDispatches + drainDispatches, err
	}

	return "SIGKILL crash recovery and SIGTERM graceful drain verified", killDispatches + drainDispatches, nil
}

func (sr *suiteRunner) runB9SigkillRecovery(ctx context.Context) (int, error) {
	rep1, err := sr.startReplica(ctx)
	if err != nil {
		return 0, err
	}

	killPath := "/b9/kill"
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	sr.cb.SetRule(killPath, FaultRule{OnEntered: entered, Release: release})

	var ord orderResp
	err = runSteps(
		func() error {
			var e error
			ord, e = sr.createOrder(ctx, rep1.baseURL, createOrderReq{TenantID: "b9-kill-tenant", CallbackURL: sr.cb.URL() + killPath})
			return e
		},
		func() error { return waitBarrier(ctx, entered, "B9 SIGKILL webhook entry") },
	)
	if err != nil {
		close(release)
		sr.cb.ClearRule(killPath)
		sr.stopReplica(ctx, rep1)
		return 0, err
	}

	killQuietly(rep1.handle)
	sr.cb.ClearRule(killPath)
	close(release)

	rep2, err := sr.startReplica(ctx)
	if err != nil {
		return 0, fmt.Errorf("restart replica after SIGKILL: %w", err)
	}
	defer sr.stopReplica(ctx, rep2)

	recoverCtx, cancel := context.WithTimeout(ctx, sr.scale.CrashRecoveryMaxWait)
	defer cancel()
	err = runSteps(
		func() error { return sr.waitOrderStatus(recoverCtx, rep2.baseURL, ord.ID, statusFulfilled) },
		func() error { return assertSameIdempotencyKey(sr.cb.Attempts(killPath)) },
	)
	return len(sr.cb.Dispatches(killPath)), err
}

func (sr *suiteRunner) runB9SigtermDrain(ctx context.Context) (int, error) {
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return 0, err
	}

	drainPath := "/b9/drain"
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	sr.cb.SetRule(drainPath, FaultRule{OnEntered: entered, Release: release})
	defer sr.cb.ClearRule(drainPath)

	var ord orderResp
	err = runSteps(
		func() error {
			var e error
			ord, e = sr.createOrder(ctx, rep.baseURL, createOrderReq{TenantID: "b9-drain-tenant", CallbackURL: sr.cb.URL() + drainPath})
			return e
		},
		func() error { return waitBarrier(ctx, entered, "B9 SIGTERM webhook entry") },
	)
	if err != nil {
		close(release)
		sr.stopReplica(ctx, rep)
		return 0, err
	}

	stopErrCh := make(chan error, 1)
	go func() {
		drainCtx, cancel := context.WithTimeout(ctx, sr.scale.DrainTimeout)
		defer cancel()
		stopErrCh <- rep.handle.Stop(drainCtx)
	}()

	err = runSteps(
		func() error { return sleepCtx(ctx, sr.scale.DrainReleaseDelay) },
		func() error {
			close(release)
			select {
			case stopErr := <-stopErrCh:
				return stopErr
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	)
	if err != nil {
		return 0, err
	}

	repVerify, err := sr.startReplica(ctx)
	if err != nil {
		return 0, fmt.Errorf("start verification replica after SIGTERM: %w", err)
	}
	defer sr.stopReplica(ctx, repVerify)
	return len(sr.cb.Dispatches(drainPath)), sr.waitOrderStatus(ctx, repVerify.baseURL, ord.ID, statusFulfilled)
}

func (sr *suiteRunner) runB10(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "B10"); err != nil {
		return "", 0, err
	}
	rep1, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep1)

	rep2, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep2)

	count := sr.scale.ContentionOrderCount
	orderIDs := make([]string, count)
	var wg sync.WaitGroup
	errCh := make(chan error, count)
	for i := range count {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			baseURL := rep1.baseURL
			if idx%2 == 1 {
				baseURL = rep2.baseURL
			}
			path := fmt.Sprintf("/b10/order-%d", idx)
			ord, createErr := sr.createOrder(ctx, baseURL, createOrderReq{
				TenantID:    fmt.Sprintf("b10-tenant-%d", idx%5),
				CallbackURL: sr.cb.URL() + path,
				Payload:     map[string]any{"seq": idx},
			})
			if createErr != nil {
				errCh <- fmt.Errorf("create order %d: %w", idx, createErr)
				return
			}
			orderIDs[idx] = ord.ID
		}(i)
	}
	wg.Wait()
	close(errCh)
	for createErr := range errCh {
		return "", 0, createErr
	}

	totalDispatches := 0
	for i, id := range orderIDs {
		path := fmt.Sprintf("/b10/order-%d", i)
		recs, waitErr := sr.cb.WaitForDispatches(ctx, path, 1)
		if waitErr != nil {
			return "", totalDispatches, fmt.Errorf("wait B10 order %d webhook: %w", i, waitErr)
		}
		totalDispatches += len(recs)
		if err := assertSameIdempotencyKey(recs); err != nil {
			return "", totalDispatches, fmt.Errorf("B10 order %d Idempotency-Key: %w", i, err)
		}
		if err := sr.waitOrderStatus(ctx, rep1.baseURL, id, statusFulfilled); err != nil {
			return "", totalDispatches, err
		}
	}

	return fmt.Sprintf("2-replica active-active contention verified (%d concurrent orders fulfilled)", count), totalDispatches, nil
}
