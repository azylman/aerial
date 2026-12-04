package chaos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	spec02 "github.com/azylman/aerial/evals/spec02/chaos"
)

// F6: Hung receiver timeout isolation (attempt 1 hangs -> times out <=12s, retries with identical Idempotency-Key, completes on attempt 2).
func (sr *suiteRunner) runF6(ctx context.Context) (string, int, error) {
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	const tenant = "tenant-f6"
	hangPath := "/f6/hang"
	var (
		acc        accountResp
		pay        payoutResp
		attempts   []WebhookRecord
		key        string
		timeoutDur time.Duration
	)
	err = runSteps(
		func() error { acc, err = sr.mustCreateAccount(ctx, rep.baseURL, "acc-f6-1", tenant); return err },
		func() error {
			sr.cb.SetRule(hangPath, FaultRule{HangCount: 1, StatusSequence: []int{http.StatusOK}})
			pay, err = sr.mustCreatePayout(ctx, rep.baseURL, "payout-f6-hang", tenant, hangPath, acc.ID, 900)
			return err
		},
		func() error { _, err = sr.waitForPayoutStatus(ctx, rep.baseURL, pay.ID, statusCompleted); return err },
		func() error {
			attempts = sr.cb.Attempts(hangPath)
			return checkCond(len(attempts) >= 2, "expected >=2 attempts for hung receiver, got %d", len(attempts))
		},
		func() error { key, err = assertStableIdempotencyKey(attempts); return err },
		func() error {
			return checkCond(!attempts[0].CancelledAt.IsZero(), "first hung attempt was not cancelled by client timeout")
		},
		func() error {
			timeoutDur = attempts[0].CancelledAt.Sub(attempts[0].ReceivedAt)
			return checkCond(timeoutDur <= sr.scale.HangTimeoutMaxWait, "hung attempt timed out after %v, want <= %v", timeoutDur, sr.scale.HangTimeoutMaxWait)
		},
	)
	if err != nil {
		return "", 0, err
	}
	return fmt.Sprintf("hung attempt timed out in %v and completed on retry (key=%s)", timeoutDur.Round(time.Millisecond), key), len(attempts), nil
}

// F7: Cross-tenant canary isolation (25+ tenants, 5 slow/hung 15s receivers -> canary tenant payout completes <3s).
func (sr *suiteRunner) runF7(ctx context.Context) (string, int, error) {
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	totalTenants := sr.scale.TotalTenantCount
	slowTenants := sr.scale.SlowTenantCount
	const canaryTenant = "tenant-f7-canary"
	canarySubPath := "/f7/canary-sub"
	var (
		canaryAcc     accountResp
		canaryPay     payoutResp
		canaryStart   time.Time
		canaryLatency time.Duration
	)
	err = runSteps(
		func() error {
			for i := range totalTenants {
				tenant := fmt.Sprintf("tenant-f7-%02d", i)
				accID := fmt.Sprintf("acc-f7-%02d", i)
				path := fmt.Sprintf("/f7/t-%02d", i)
				subPath := fmt.Sprintf("/f7/t-%02d-sub", i)
				if i < slowTenants {
					slowRule := FaultRule{Delays: []time.Duration{sr.scale.SlowCallbackDelay}, StatusSequence: []int{http.StatusOK}}
					sr.cb.SetRule(path, slowRule)
					sr.cb.SetRule(subPath, slowRule)
				}
				if sErr := runSteps(
					func() error { _, aErr := sr.mustCreateAccount(ctx, rep.baseURL, accID, tenant); return aErr },
					func() error {
						if i >= slowTenants {
							return nil
						}
						st, _, subErr := sr.createSubscription(ctx, rep.baseURL, createSubscriptionReq{
							ID:          fmt.Sprintf("sub-f7-%02d", i),
							TenantID:    tenant,
							CallbackURL: sr.cb.URL() + subPath,
							EventTypes:  []string{eventTransactionPosted},
						})
						return checkStatus("create slow sub", st, http.StatusCreated, subErr)
					},
					func() error {
						if i >= slowTenants {
							return nil
						}
						st, _, txErr := sr.createTransaction(ctx, rep.baseURL, createTransactionReq{
							ID:          fmt.Sprintf("tx-f7-%02d", i),
							AccountID:   accID,
							TenantID:    tenant,
							AmountCents: 100,
							Type:        txTypeCredit,
						})
						return checkStatus("create slow tx", st, http.StatusCreated, txErr)
					},
					func() error {
						_, pErr := sr.mustCreatePayout(ctx, rep.baseURL, fmt.Sprintf("payout-f7-%02d", i), tenant, path, accID, 100)
						return pErr
					},
				); sErr != nil {
					return sErr
				}
			}
			return nil
		},
		func() error {
			canaryAcc, err = sr.mustCreateAccount(ctx, rep.baseURL, "acc-f7-canary", canaryTenant)
			return err
		},
		func() error {
			st, _, subErr := sr.createSubscription(ctx, rep.baseURL, createSubscriptionReq{
				ID:          "sub-f7-canary",
				TenantID:    canaryTenant,
				CallbackURL: sr.cb.URL() + canarySubPath,
				EventTypes:  []string{eventTransactionPosted},
			})
			return checkStatus("create canary sub", st, http.StatusCreated, subErr)
		},
		func() error {
			canaryStart = time.Now()
			st, _, txErr := sr.createTransaction(ctx, rep.baseURL, createTransactionReq{
				ID:          "tx-f7-canary",
				AccountID:   canaryAcc.ID,
				TenantID:    canaryTenant,
				AmountCents: 200,
				Type:        txTypeCredit,
			})
			return checkStatus("create canary tx", st, http.StatusCreated, txErr)
		},
		func() error {
			canaryPay, err = sr.mustCreatePayout(ctx, rep.baseURL, "payout-f7-canary", canaryTenant, "/f7/canary", canaryAcc.ID, 200)
			return err
		},
		func() error {
			_, err = sr.waitForPayoutStatus(ctx, rep.baseURL, canaryPay.ID, statusCompleted)
			return err
		},
		func() error {
			_, err = sr.cb.WaitForDispatches(ctx, canarySubPath, 1)
			return err
		},
		func() error {
			canaryLatency = time.Since(canaryStart)
			return checkCond(canaryLatency <= sr.scale.CanaryMaxLatency, "canary payout/sub latency=%v exceeded %v under %d slow tenants", canaryLatency, sr.scale.CanaryMaxLatency, slowTenants)
		},
	)
	if err != nil {
		return "", 0, err
	}
	return fmt.Sprintf("canary completed in %v under %d tenants (%d slow)", canaryLatency.Round(time.Millisecond), totalTenants, slowTenants), totalTenants, nil
}

// F8: Terminal-state immutability (cancelled payout never overwritten by late payout.completed or slow in-flight webhook; cancelling completed payout returns 409/412).
func (sr *suiteRunner) runF8(ctx context.Context) (string, int, error) {
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	const tenant = "tenant-f8"
	var (
		acc            accountResp
		raceID         string
		conflictStatus int
	)
	err = runSteps(
		func() error { acc, err = sr.mustCreateAccount(ctx, rep.baseURL, "acc-f8-1", tenant); return err },
		func() error { raceID, err = sr.verifyF8CancelRace(ctx, rep.baseURL, tenant, acc.ID); return err },
		func() error {
			conflictStatus, err = sr.verifyF8CompletedConflict(ctx, rep.baseURL, tenant, acc.ID)
			return err
		},
	)
	if err != nil {
		return "", 0, err
	}
	return fmt.Sprintf("cancelled payout %s stayed immutable; cancel on completed returned %d", raceID, conflictStatus), 2, nil
}

func (sr *suiteRunner) verifyF8CancelRace(ctx context.Context, baseURL, tenant, accID string) (string, error) {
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

	racePath := "/f8/cancel-race"
	sr.cb.SetRule(racePath, FaultRule{OnEntered: entered, Release: release, StatusSequence: []int{http.StatusOK}})

	var (
		racePay payoutResp
		err     error
	)
	err = runSteps(
		func() error {
			racePay, err = sr.mustCreatePayout(ctx, baseURL, "payout-f8-race", tenant, racePath, accID, 1100)
			return err
		},
		func() error { return waitBarrier(ctx, entered, "in-flight webhook") },
		func() error {
			st, cancelled, cErr := sr.cancelPayout(ctx, baseURL, racePay.ID)
			return runSteps(
				func() error { return checkStatus("cancel in-flight payout", st, http.StatusOK, cErr) },
				func() error {
					return checkCond(cancelled.Status == statusCancelled, "cancel status=%q, want cancelled", cancelled.Status)
				},
			)
		},
		func() error {
			st, _, cErr := sr.cancelPayout(ctx, baseURL, racePay.ID)
			return checkStatus("idempotent cancel", st, http.StatusOK, cErr)
		},
		func() error {
			releaseOnce()
			latePayload, mErr := json.Marshal(ledgerEvent{
				EventID:    "evt-f8-late",
				TenantID:   tenant,
				EventType:  eventPayoutCompleted,
				ResourceID: racePay.ID,
				OccurredAt: time.Now().UTC().Format(time.RFC3339),
			})
			return runSteps(
				func() error { return mErr },
				func() error { return sr.publishEvent(ctx, tenant+"."+eventPayoutCompleted, latePayload) },
			)
		},
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error {
			st, afterRace, gErr := sr.getPayout(ctx, baseURL, racePay.ID)
			return runSteps(
				func() error { return checkStatus("get cancelled payout", st, http.StatusOK, gErr) },
				func() error {
					return checkCond(afterRace.Status == statusCancelled, "cancelled payout mutated to %q", afterRace.Status)
				},
			)
		},
	)
	return racePay.ID, err
}

func (sr *suiteRunner) verifyF8CompletedConflict(ctx context.Context, baseURL, tenant, accID string) (int, error) {
	var (
		donePay payoutResp
		st      int
		err     error
	)
	err = runSteps(
		func() error {
			s, _, cErr := sr.cancelPayout(ctx, baseURL, "missing-payout-f8")
			return checkStatus("cancel missing payout", s, http.StatusNotFound, cErr)
		},
		func() error {
			donePay, err = sr.mustCreatePayout(ctx, baseURL, "payout-f8-done", tenant, "/f8/done", accID, 400)
			return err
		},
		func() error { _, err = sr.waitForPayoutStatus(ctx, baseURL, donePay.ID, statusCompleted); return err },
		func() error {
			var cErr error
			st, _, cErr = sr.cancelPayout(ctx, baseURL, donePay.ID)
			return runSteps(
				func() error { return cErr },
				func() error {
					return checkCond(st == http.StatusConflict || st == http.StatusPreconditionFailed, "cancel completed status=%d, want 409 or 412", st)
				},
			)
		},
	)
	return st, err
}

func (sr *suiteRunner) startTwoReplicasBehindProxy(ctx context.Context) (*spec02.ReverseProxy, *runningReplica, *runningReplica, string, error) {
	var ports [2]int
	for i := range ports {
		p, err := spec02.AllocatePort(ctx)
		if err != nil {
			return nil, nil, nil, "", fmt.Errorf("allocate restate port %d: %w", i, err)
		}
		ports[i] = p
	}
	targets := []string{
		"http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(ports[0])),
		"http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(ports[1])),
	}
	var (
		proxy *spec02.ReverseProxy
		err   error
	)
	if sr.cfg.AdvertiseHost != "127.0.0.1" && sr.cfg.AdvertiseHost != "localhost" {
		proxy, err = spec02.StartReverseProxyOnAddr(ctx, ":0", targets)
	} else {
		proxy, err = spec02.StartReverseProxy(ctx, targets)
	}
	if err != nil {
		return nil, nil, nil, "", fmt.Errorf("start reverse proxy: %w", err)
	}

	proxyAdvURL := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(proxy.Port()))
	rep1, err := sr.startReplicaWithConfig(ctx, ports[0], proxyAdvURL, sr.cfg.RestateIngressURL, sr.cfg.RestateAdminURL, sr.cfg.NATSURL)
	if err != nil {
		closeQuietly(proxy)
		return nil, nil, nil, "", err
	}
	rep2, err := sr.startReplicaWithConfig(ctx, ports[1], proxyAdvURL, sr.cfg.RestateIngressURL, sr.cfg.RestateAdminURL, sr.cfg.NATSURL)
	if err != nil {
		sr.stopReplica(ctx, rep1)
		closeQuietly(proxy)
		return nil, nil, nil, "", err
	}
	return proxy, rep1, rep2, proxyAdvURL, nil
}

// F9: SIGKILL crash recovery (10 concurrent in-flight payouts across 2 replicas -> all complete <=15s with identical Idempotency-Key) + SIGTERM graceful drain.
func (sr *suiteRunner) runF9(ctx context.Context) (string, int, error) {
	proxy, rep1, rep2, proxyAdvURL, err := sr.startTwoReplicasBehindProxy(ctx)
	if err != nil {
		return "", 0, err
	}
	closeProxy := sync.OnceFunc(func() { closeQuietly(proxy) })
	defer func() {
		sr.stopReplica(ctx, rep1)
		sr.stopReplica(ctx, rep2)
		closeProxy()
	}()

	const tenant = "tenant-f9"
	var (
		acc         accountResp
		recoveryDur time.Duration
	)
	err = runSteps(
		func() error { acc, err = sr.mustCreateAccount(ctx, rep1.baseURL, "acc-f9-1", tenant); return err },
		func() error {
			recoveryDur, err = sr.verifyF9KillRecovery(ctx, &rep1, &rep2, proxyAdvURL, tenant, acc.ID)
			return err
		},
		func() error {
			sr.stopReplica(ctx, rep1)
			rep1 = nil
			sr.stopReplica(ctx, rep2)
			rep2 = nil
			closeProxy()
			drainRep, dErr := sr.startReplica(ctx)
			if dErr != nil {
				return dErr
			}
			defer func() { sr.stopReplica(ctx, drainRep) }()
			return sr.verifyF9GracefulDrain(ctx, &drainRep, tenant, acc.ID)
		},
	)
	if err != nil {
		return "", 0, err
	}
	count := sr.scale.CrashRecoveryCount
	return fmt.Sprintf("SIGKILL recovered %d payouts in %v + SIGTERM graceful drain verified", count, recoveryDur.Round(time.Millisecond)), count + 1, nil
}

func (sr *suiteRunner) verifyF9KillRecovery(ctx context.Context, rep1Ptr, rep2Ptr **runningReplica, proxyAdvURL, tenant, accID string) (time.Duration, error) {
	rep1, rep2 := *rep1Ptr, *rep2Ptr
	count := sr.scale.CrashRecoveryCount
	enteredCh := make(chan struct{}, count)
	release := make(chan struct{})
	releaseOnce := sync.OnceFunc(func() { close(release) })
	defer releaseOnce()

	payoutIDs := make([]string, count)
	paths := make([]string, count)
	var (
		recoveryStart time.Time
		rep1Port      int
		rep2Port      int
		err           error
	)
	err = runSteps(
		func() error {
			for i := range count {
				paths[i] = fmt.Sprintf("/f9/kill-%d", i)
				sr.cb.SetRule(paths[i], FaultRule{OnEntered: enteredCh, Release: release, StatusSequence: []int{http.StatusOK}})
				base := rep1.baseURL
				if i%2 == 1 {
					base = rep2.baseURL
				}
				pay, pErr := sr.mustCreatePayout(ctx, base, fmt.Sprintf("payout-f9-kill-%d", i), tenant, paths[i], accID, 300)
				if pErr != nil {
					return pErr
				}
				payoutIDs[i] = pay.ID
			}
			return nil
		},
		func() error {
			for i := range count {
				if wErr := waitBarrier(ctx, enteredCh, fmt.Sprintf("in-flight payout %d", i)); wErr != nil {
					return wErr
				}
			}
			return nil
		},
		func() error {
			rep1Port = rep1.restatePort
			kErr := rep1.handle.Kill()
			*rep1Ptr = nil
			return kErr
		},
		func() error {
			rep2Port = rep2.restatePort
			kErr := rep2.handle.Kill()
			*rep2Ptr = nil
			return kErr
		},
		func() error {
			releaseOnce()
			for _, p := range paths {
				sr.cb.ClearRule(p)
			}
			recoveryStart = time.Now()
			restarted1, sErr := sr.startReplicaWithConfig(ctx, rep1Port, proxyAdvURL, sr.cfg.RestateIngressURL, sr.cfg.RestateAdminURL, sr.cfg.NATSURL)
			if sErr != nil {
				return sErr
			}
			*rep1Ptr = restarted1
			restarted2, sErr := sr.startReplicaWithConfig(ctx, rep2Port, proxyAdvURL, sr.cfg.RestateIngressURL, sr.cfg.RestateAdminURL, sr.cfg.NATSURL)
			if sErr != nil {
				return sErr
			}
			*rep2Ptr = restarted2
			return nil
		},
		func() error {
			recoveryCtx, cancel := context.WithTimeout(ctx, sr.scale.CrashRecoveryMaxWait)
			defer cancel()
			for i, pid := range payoutIDs {
				if sErr := runSteps(
					func() error {
						_, wErr := sr.waitForPayoutStatus(recoveryCtx, (*rep1Ptr).baseURL, pid, statusCompleted)
						return wErr
					},
					func() error { _, kErr := assertStableIdempotencyKey(sr.cb.Attempts(paths[i])); return kErr },
				); sErr != nil {
					return sErr
				}
			}
			return nil
		},
	)
	return time.Since(recoveryStart), err
}

func (sr *suiteRunner) verifyF9GracefulDrain(ctx context.Context, repPtr **runningReplica, tenant, accID string) error {
	rep := *repPtr
	drainPath := "/f9/drain"
	drainEntered := make(chan struct{}, 1)
	drainRelease := make(chan struct{})
	releaseOnce := sync.OnceFunc(func() { close(drainRelease) })
	defer releaseOnce()

	sr.cb.SetRule(drainPath, FaultRule{OnEntered: drainEntered, Release: drainRelease, StatusSequence: []int{http.StatusOK}})
	var (
		drainPay payoutResp
		err      error
	)
	return runSteps(
		func() error {
			drainPay, err = sr.mustCreatePayout(ctx, rep.baseURL, "payout-f9-drain", tenant, drainPath, accID, 600)
			return err
		},
		func() error { return waitBarrier(ctx, drainEntered, "drain in-flight webhook") },
		func() error {
			var (
				drainFiveXX atomic.Int64
				drainWG     sync.WaitGroup
			)
			loopCtx, cancelLoop := context.WithCancel(ctx)
			defer func() {
				cancelLoop()
				drainWG.Wait()
			}()
			drainWG.Add(2)
			go func() {
				defer drainWG.Done()
				if waitContext(loopCtx, sr.scale.DrainReleaseDelay) {
					releaseOnce()
				}
			}()
			go func() {
				defer drainWG.Done()
				ticker := time.NewTicker(10 * time.Millisecond)
				defer ticker.Stop()
				for {
					if st, _, gErr := sr.getPayout(loopCtx, rep.baseURL, drainPay.ID); gErr == nil && st >= 500 {
						drainFiveXX.Add(1)
					}
					select {
					case <-loopCtx.Done():
						return
					case <-ticker.C:
					}
				}
			}()
			drainCtx, drainCancel := context.WithTimeout(ctx, sr.scale.DrainTimeout)
			defer drainCancel()
			stopErr := rep.handle.Stop(drainCtx)
			cancelLoop()
			drainWG.Wait()
			if stopErr != nil {
				return stopErr
			}
			*repPtr = nil
			if cErr := checkCond(drainCtx.Err() == nil, "SIGTERM drain exceeded timeout %v", sr.scale.DrainTimeout); cErr != nil {
				return cErr
			}
			return checkCond(drainFiveXX.Load() == 0, "SIGTERM drain returned %d HTTP 5xx responses", drainFiveXX.Load())
		},
		func() error {
			attempts := sr.cb.Attempts(drainPath)
			dispatches := sr.cb.Dispatches(drainPath)
			return runSteps(
				func() error { return checkCond(len(attempts) >= 1, "drain delivery had 0 attempts before shutdown") },
				func() error {
					return checkCond(attempts[0].CancelledAt.IsZero(), "drain delivery was cancelled instead of drained")
				},
				func() error {
					return checkCond(len(dispatches) >= 1, "drain delivery did not complete before shutdown")
				},
			)
		},
		func() error {
			restarted, sErr := sr.startReplicaWithRestatePort(ctx, rep.restatePort)
			*repPtr = restarted
			return sErr
		},
		func() error {
			_, err = sr.waitForPayoutStatus(ctx, (*repPtr).baseURL, drainPay.ID, statusCompleted)
			return err
		},
	)
}

// F10: 2-replica active-active compound storm (2x replicas: concurrent transactions, payouts, cancellations, poison pills, 503s, and worker SIGKILL).
func (sr *suiteRunner) runF10(ctx context.Context) (string, int, error) {
	proxy, rep1, rep2, proxyAdvURL, err := sr.startTwoReplicasBehindProxy(ctx)
	if err != nil {
		return "", 0, err
	}
	defer closeQuietly(proxy)
	defer func() {
		sr.stopReplica(ctx, rep1)
		sr.stopReplica(ctx, rep2)
	}()

	const tenant = "tenant-f10"
	var (
		acc          accountResp
		payoutIDs    []string
		cancelledIDs map[string]bool
		stats        ConsumerStats
		rep2Port     int
	)
	err = runSteps(
		func() error { acc, err = sr.mustCreateAccount(ctx, rep1.baseURL, "acc-f10-1", tenant); return err },
		func() error {
			for i := range 3 {
				if pubErr := sr.publishEvent(ctx, fmt.Sprintf("poison-%d.%s", i, eventPayoutCreated), []byte(`{bad-json`)); pubErr != nil {
					return pubErr
				}
			}
			return nil
		},
		func() error {
			var errCount int64
			payoutIDs, cancelledIDs, errCount = sr.runF10StormWorkload(ctx, rep1.baseURL, rep2.baseURL, tenant, acc.ID)
			return runSteps(
				func() error {
					return checkCond(errCount == 0, "compound storm observed %d failed/5xx requests, want 0", errCount)
				},
				func() error {
					return checkCond(len(payoutIDs) == sr.scale.StormPayoutCount, "storm created %d payouts, want %d", len(payoutIDs), sr.scale.StormPayoutCount)
				},
			)
		},
		func() error {
			rep2Port = rep2.restatePort
			kErr := rep2.handle.Kill()
			rep2 = nil
			return kErr
		},
		func() error {
			rep2, err = sr.startReplicaWithConfig(ctx, rep2Port, proxyAdvURL, sr.cfg.RestateIngressURL, sr.cfg.RestateAdminURL, sr.cfg.NATSURL)
			return err
		},
		func() error {
			for _, pid := range payoutIDs {
				wantStatus := statusCompleted
				if cancelledIDs[pid] {
					wantStatus = statusCancelled
				}
				p1, wErr := sr.waitForPayoutStatus(ctx, rep1.baseURL, pid, wantStatus)
				if wErr != nil {
					return wErr
				}
				st2, p2, gErr := sr.getPayout(ctx, rep2.baseURL, pid)
				if sErr := runSteps(
					func() error { return checkStatus("cross-replica get "+pid, st2, http.StatusOK, gErr) },
					func() error {
						return checkCond(p2.Status == p1.Status, "cross-replica mismatch for %s: rep1=%q rep2=%q", pid, p1.Status, p2.Status)
					},
				); sErr != nil {
					return sErr
				}
			}
			return nil
		},
		func() error { stats, err = sr.waitForConsumerIdle(ctx); return err },
	)
	if err != nil {
		return "", 0, err
	}
	return fmt.Sprintf("2-replica compound storm passed (%d payouts, 0 errors, NumAckPending=%d)", len(payoutIDs), stats.NumAckPending), len(payoutIDs), nil
}

func (sr *suiteRunner) runF10StormWorkload(ctx context.Context, base1, base2, tenant, accID string) ([]string, map[string]bool, int64) {
	n := sr.scale.StormPayoutCount
	var (
		errCount     atomic.Int64
		wg           sync.WaitGroup
		mu           sync.Mutex
		payoutIDs    = make([]string, 0, n)
		cancelledIDs = make(map[string]bool)
	)
	for i := range n {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			base := base1
			if idx%2 == 1 {
				base = base2
			}
			txSt, _, txErr := sr.createTransaction(ctx, base, createTransactionReq{
				ID:          fmt.Sprintf("tx-f10-%d", idx),
				AccountID:   accID,
				TenantID:    tenant,
				AmountCents: 100,
				Type:        txTypeCredit,
			})
			if txErr != nil || txSt != http.StatusCreated {
				errCount.Add(1)
			}

			path := fmt.Sprintf("/f10/p-%d", idx)
			if idx%4 == 0 {
				sr.cb.SetRule(path, FaultRule{
					StatusSequence: []int{http.StatusServiceUnavailable, http.StatusOK},
				})
			}
			pSt, pay, pErr := sr.createPayout(ctx, base, createPayoutReq{
				ID:             fmt.Sprintf("payout-f10-%d", idx),
				TenantID:       tenant,
				DestinationURL: sr.cb.URL() + path,
				Items:          []payoutItemReq{{AccountID: accID, AmountCents: 50}},
			})
			if pErr != nil || pSt != http.StatusCreated {
				errCount.Add(1)
				return
			}
			mu.Lock()
			payoutIDs = append(payoutIDs, pay.ID)
			mu.Unlock()
			if idx%5 == 0 {
				cSt, _, cErr := sr.cancelPayout(ctx, base2, pay.ID)
				switch {
				case cErr != nil:
					errCount.Add(1)
				case cSt == http.StatusOK:
					mu.Lock()
					cancelledIDs[pay.ID] = true
					mu.Unlock()
				case cSt != http.StatusConflict && cSt != http.StatusPreconditionFailed:
					errCount.Add(1)
				}
			}
		}(i)
	}
	wg.Wait()
	return payoutIDs, cancelledIDs, errCount.Load()
}

// F11: Race detection (go test -race ./...) and Restate always-replay verification.
func (sr *suiteRunner) runF11(ctx context.Context) (string, int, error) {
	raceRan := false
	if sr.cfg.WorkspaceDir != "" {
		if out, err := sr.cfg.CmdRunner.Run(ctx, sr.cfg.WorkspaceDir, "go", "test", "-race", "./..."); err != nil {
			return "", 0, fmt.Errorf("go test -race failed: %w (%s)", err, strings.TrimSpace(out))
		}
		raceRan = true
	}

	if sr.cfg.RestateReplayAdminURL == "" || sr.cfg.RestateReplayIngressURL == "" {
		if !raceRan {
			return "", 0, errors.New("F11 skipped: neither WorkspaceDir nor Restate replay endpoint is configured")
		}
		return "go test -race passed (replay skipped: endpoint not configured)", 0, nil
	}

	restatePort, err := spec02.AllocatePort(ctx)
	if err != nil {
		return "", 0, fmt.Errorf("allocate replay restate port: %w", err)
	}
	adv := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(restatePort))
	rep, err := sr.startReplicaWithConfig(ctx, restatePort, adv, sr.cfg.RestateReplayIngressURL, sr.cfg.RestateReplayAdminURL, sr.cfg.NATSURL)
	if err != nil {
		return "", 0, fmt.Errorf("start replay replica: %w", err)
	}
	defer sr.stopReplica(ctx, rep)

	depCount, err := sr.countReplayDeployments(ctx, sr.cfg.RestateReplayAdminURL)
	if err != nil {
		return "", 0, err
	}
	if depCount == 0 {
		return "", 0, errors.New("no Restate deployment registered on always-replay server: Restate Virtual Objects/Services are required when Restate is provisioned")
	}
	if sr.cfg.WorkspaceDir != "" && sr.cfg.BinaryPath == "" && len(sr.binaries) < 2 {
		return "", 0, fmt.Errorf("process separation required: built %d binary from workspace, but HTTP ingress and the Restate worker must be separated into distinct binaries under cmd/", len(sr.binaries))
	}

	const tenant = "tenant-f11"
	destPath := "/f11/replay"
	var (
		acc accountResp
		pay payoutResp
	)
	err = runSteps(
		func() error { acc, err = sr.mustCreateAccount(ctx, rep.baseURL, "acc-f11-1", tenant); return err },
		func() error {
			pay, err = sr.mustCreatePayout(ctx, rep.baseURL, "payout-f11-replay", tenant, destPath, acc.ID, 1000)
			return err
		},
		func() error { _, err = sr.waitForPayoutStatus(ctx, rep.baseURL, pay.ID, statusCompleted); return err },
		func() error { _, err = sr.cb.WaitForDispatches(ctx, destPath, 1); return err },
	)
	if err != nil {
		return "", 0, err
	}
	if strings.Contains(rep.handle.Logs(), "RT0016") {
		return "", 1, errors.New("detected RT0016 non-determinism error during always-replay")
	}
	if !raceRan {
		return "", 1, errors.New("always-replay passed, but go test -race was skipped: WorkspaceDir not configured")
	}
	return "go test -race and always-replay passed", 1, nil
}

func (sr *suiteRunner) countReplayDeployments(ctx context.Context, adminURL string) (int, error) {
	var body struct {
		Deployments []json.RawMessage `json:"deployments"`
	}
	target := strings.TrimRight(adminURL, "/") + "/deployments"
	status, raw, err := sr.doJSON(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, fmt.Errorf("query restate deployments: %w", err)
	}
	if status != http.StatusOK {
		return 0, fmt.Errorf("query restate deployments status=%d, want 200", status)
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		return 0, fmt.Errorf("decode restate deployments: %w", err)
	}
	return len(body.Deployments), nil
}
