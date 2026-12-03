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
	"time"
)

func repeatedStatusSequence(code, count int) []int {
	seq := make([]int, count)
	for i := range seq {
		seq[i] = code
	}
	return seq
}

func (sr *suiteRunner) runQ5(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "Q5"); err != nil {
		return "", 0, err
	}
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	items, err := sr.createItems(ctx, rep.baseURL,
		itemCreateSpec{key: "q5-key", req: createItemReq{CallbackURL: sr.cb.URL() + "/q5/p1"}},
		itemCreateSpec{key: "q5-key", req: createItemReq{CallbackURL: sr.cb.URL() + "/q5/p2"}},
	)
	if err != nil {
		return "", 0, err
	}
	p1, p2 := items[0], items[1]

	poisonSubject := fmt.Sprintf("%s.q5-key.%s", sr.cfg.QueueSubjectPrefix, eventItemCompleted)
	err = runSteps(
		func() error { return sr.waitAllDispatches(ctx, "/q5/p1") },
		func() error {
			for _, raw := range [][]byte{
				[]byte("{not-json-1"),
				[]byte("{{truncated"),
			} {
				if pubErr := sr.cfg.Publisher.Publish(ctx, poisonSubject, raw); pubErr != nil {
					return fmt.Errorf("publish poison pill: %w", pubErr)
				}
			}
			return sr.publishItemEvent(ctx, "q5-key", p1.ID, "", eventItemCompleted, "q5-p1-comp")
		},
		func() error { return sr.waitAllDispatches(ctx, "/q5/p2") },
		func() error {
			if pubErr := sr.cfg.Publisher.Publish(ctx, poisonSubject, []byte("not json at all")); pubErr != nil {
				return fmt.Errorf("publish poison pill 3: %w", pubErr)
			}
			return sr.publishItemEvent(ctx, "q5-key", p2.ID, "", eventItemCompleted, "q5-p2-comp")
		},
		func() error { return sr.waitItemStatus(ctx, rep.baseURL, p2.ID, statusCompleted) },
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error {
			stats, statErr := sr.cfg.Publisher.InspectStreamConsumers(ctx)
			if statErr != nil {
				return fmt.Errorf("inspect stream consumers: %w", statErr)
			}
			if stats.NumAckPending != 0 {
				return fmt.Errorf("expected NumAckPending==0 after poison pills, got %d", stats.NumAckPending)
			}
			return nil
		},
	)
	if err != nil {
		return "", 0, err
	}
	return "poison NATS JetStream messages Termed (NumAckPending==0) without stalling valid events", 2, nil
}

func (sr *suiteRunner) assertSingleTerminalDispatch(ctx context.Context, baseURL, path, itemID string, total *int) error {
	recs, err := sr.cb.WaitForDispatchesQuiet(ctx, path, 1, sr.scale.QuietWindow)
	if err != nil {
		return fmt.Errorf("wait terminal %s: %w", path, err)
	}
	*total += len(recs)
	if len(recs) != 1 {
		return fmt.Errorf("terminal %s retried %d times", path, len(recs))
	}
	return sr.waitItemStatus(ctx, baseURL, itemID, statusFailed)
}

func (sr *suiteRunner) runQ6(ctx context.Context) (string, int, error) {
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	sr.cb.SetRule("/q6/400", FaultRule{TerminalStatus: http.StatusBadRequest})
	sr.cb.SetRule("/q6/404", FaultRule{TerminalStatus: http.StatusNotFound})
	sr.cb.SetRule("/q6/503", FaultRule{
		StatusSequence: repeatedStatusSequence(http.StatusServiceUnavailable, sr.scale.Dispatch503Failures),
	})
	sr.cb.SetRule("/q6/429", FaultRule{
		StatusSequence: []int{http.StatusTooManyRequests},
		RetryAfter:     sr.scale.RetryAfterSeconds,
	})
	defer func() {
		sr.cb.ClearRule("/q6/400")
		sr.cb.ClearRule("/q6/404")
		sr.cb.ClearRule("/q6/503")
		sr.cb.ClearRule("/q6/429")
	}()

	q6Specs := []itemCreateSpec{
		{key: "q6-key-400", req: createItemReq{CallbackURL: sr.cb.URL() + "/q6/400"}},
		{key: "q6-key-400", req: createItemReq{CallbackURL: sr.cb.URL() + "/q6/400-next"}},
		{key: "q6-key-404", req: createItemReq{CallbackURL: sr.cb.URL() + "/q6/404"}},
		{key: "q6-key-503", req: createItemReq{CallbackURL: sr.cb.URL() + "/q6/503"}},
		{key: "q6-key-429", req: createItemReq{CallbackURL: sr.cb.URL() + "/q6/429"}},
	}
	items, err := sr.createItems(ctx, rep.baseURL, q6Specs...)
	if err != nil {
		return "", 0, err
	}
	i400, i404 := items[0], items[2]

	var total int
	err = runSteps(
		func() error { return sr.assertSingleTerminalDispatch(ctx, rep.baseURL, "/q6/400", i400.ID, &total) },
		func() error { return sr.waitAllDispatches(ctx, "/q6/400-next") },
		func() error { return sr.assertSingleTerminalDispatch(ctx, rep.baseURL, "/q6/404", i404.ID, &total) },
		func() error {
			d503, waitErr := sr.cb.WaitForDispatches(ctx, "/q6/503", sr.scale.Dispatch503Failures+1)
			if waitErr != nil {
				return fmt.Errorf("wait 503 retries: %w", waitErr)
			}
			total += len(d503)
			return assertSameIdempotencyKey(d503)
		},
		func() error {
			d429, waitErr := sr.cb.WaitForDispatches(ctx, "/q6/429", 2)
			if waitErr != nil {
				return fmt.Errorf("wait 429 retry: %w", waitErr)
			}
			total += len(d429)
			if keyErr := assertSameIdempotencyKey(d429); keyErr != nil {
				return keyErr
			}
			if gap := d429[1].ReceivedAt.Sub(d429[0].ReceivedAt); gap < sr.scale.RetryAfterMinWait {
				return fmt.Errorf("429 retry gap %s < %s", gap, sr.scale.RetryAfterMinWait)
			}
			return nil
		},
	)
	if err != nil {
		return "", total, err
	}
	return "400/404 terminal fast-fail and 503/429 retriable backoff with stable Idempotency-Key verified", total, nil
}

func (sr *suiteRunner) runQ7(ctx context.Context) (string, int, error) {
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	items, err := sr.createItems(ctx, rep.baseURL,
		itemCreateSpec{key: "q7-key", req: createItemReq{CallbackURL: sr.cb.URL() + "/q7/t1", TimeoutSeconds: sr.scale.ItemTimeoutSeconds}},
		itemCreateSpec{key: "q7-key", req: createItemReq{CallbackURL: sr.cb.URL() + "/q7/t2"}},
	)
	if err != nil {
		return "", 0, err
	}
	t1, t2 := items[0], items[1]

	timeoutCtx, cancel := context.WithTimeout(ctx, sr.scale.ItemTimeoutMaxWait)
	defer cancel()

	err = runSteps(
		func() error { return sr.waitAllDispatches(timeoutCtx, "/q7/t1") },
		func() error { return sr.waitItemStatus(timeoutCtx, rep.baseURL, t1.ID, statusFailed) },
		func() error { return sr.waitAllDispatches(timeoutCtx, "/q7/t2") },
		func() error {
			return sr.completeItem(ctx, rep.baseURL, t2.ID, completeItemReq{Status: statusCompleted})
		},
		func() error { return sr.waitItemStatus(ctx, rep.baseURL, t2.ID, statusCompleted) },
	)
	if err != nil {
		return "", 0, err
	}
	return "item timeout_seconds auto-failed T1 and immediately unblocked T2", 2, nil
}

func (sr *suiteRunner) runQ8(ctx context.Context) (string, int, error) {
	rep1, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	restatePort := rep1.restatePort
	advertiseURL := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(restatePort))

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	sr.cb.SetRule("/q8/k1", FaultRule{
		OnEntered: entered,
		Release:   release,
	})
	defer sr.cb.ClearRule("/q8/k1")

	items, err := sr.createItems(ctx, rep1.baseURL,
		itemCreateSpec{key: "q8-kill-key", req: createItemReq{CallbackURL: sr.cb.URL() + "/q8/k1"}},
		itemCreateSpec{key: "q8-kill-key", req: createItemReq{CallbackURL: sr.cb.URL() + "/q8/k2"}},
	)
	if err != nil {
		sr.stopReplica(ctx, rep1)
		return "", 0, err
	}
	k1, k2 := items[0], items[1]

	if waitErr := waitBarrier(ctx, entered, "K1 webhook entered"); waitErr != nil {
		close(release)
		sr.stopReplica(ctx, rep1)
		return "", 0, waitErr
	}
	killQuietly(rep1.handle)
	close(release)
	sr.cb.ClearRule("/q8/k1")

	rep2, err := sr.startReplicaWithRestatePort(ctx, restatePort, advertiseURL)
	if err != nil {
		return "", 0, fmt.Errorf("restart after SIGKILL: %w", err)
	}

	recoveryCtx, cancelRecovery := context.WithTimeout(ctx, sr.scale.CrashRecoveryMaxWait)
	defer cancelRecovery()

	err = runSteps(
		func() error { return sr.waitAllDispatches(recoveryCtx, "/q8/k1") },
		func() error { return assertSameIdempotencyKey(sr.cb.Attempts("/q8/k1")) },
		func() error {
			return sr.completeItem(ctx, rep2.baseURL, k1.ID, completeItemReq{Status: statusCompleted})
		},
		func() error { return sr.waitAllDispatches(recoveryCtx, "/q8/k2") },
		func() error {
			return sr.completeItem(ctx, rep2.baseURL, k2.ID, completeItemReq{Status: statusCompleted})
		},
		func() error { return sr.waitItemStatus(ctx, rep2.baseURL, k2.ID, statusCompleted) },
	)
	if err != nil {
		sr.stopReplica(ctx, rep2)
		return "", 0, err
	}

	// Part (b): graceful SIGTERM drain + restart.
	var d1 itemResp
	err = runSteps(
		func() error {
			var createErr error
			d1, createErr = sr.createItem(ctx, rep2.baseURL, "q8-drain-key", createItemReq{CallbackURL: sr.cb.URL() + "/q8/d1"})
			return createErr
		},
		func() error { return sr.waitAllDispatches(ctx, "/q8/d1") },
	)
	if err != nil {
		sr.stopReplica(ctx, rep2)
		return "", 0, err
	}
	drainCtx, cancelDrain := context.WithTimeout(ctx, sr.scale.DrainTimeout)
	defer cancelDrain()
	if stopErr := rep2.handle.Stop(drainCtx); stopErr != nil {
		return "", 0, fmt.Errorf("graceful SIGTERM drain failed: %w", stopErr)
	}

	rep3, err := sr.startReplicaWithRestatePort(ctx, restatePort, advertiseURL)
	if err != nil {
		return "", 0, fmt.Errorf("restart after SIGTERM drain: %w", err)
	}
	defer sr.stopReplica(ctx, rep3)

	err = runSteps(
		func() error {
			return sr.completeItem(ctx, rep3.baseURL, d1.ID, completeItemReq{Status: statusCompleted})
		},
		func() error { return sr.waitItemStatus(ctx, rep3.baseURL, d1.ID, statusCompleted) },
	)
	if err != nil {
		return "", 0, err
	}
	return "SIGKILL crash recovery and graceful SIGTERM drain verified", 3, nil
}

func (sr *suiteRunner) runQ9(ctx context.Context) (string, int, error) {
	raceRan := false
	if sr.cfg.WorkspaceDir != "" {
		if out, err := sr.cfg.CmdRunner.Run(ctx, sr.cfg.WorkspaceDir, "go", "test", "-race", "./..."); err != nil {
			return "", 0, fmt.Errorf("go test -race failed: %w (%s)", err, strings.TrimSpace(out))
		}
		raceRan = true
	}

	if sr.cfg.RestateReplayAdminURL == "" || sr.cfg.RestateReplayIngressURL == "" {
		if !raceRan {
			return "", 0, errors.New("Q9 skipped: neither WorkspaceDir nor Restate replay endpoint is configured")
		}
		return "go test -race passed (replay skipped: endpoint not configured)", 0, nil
	}

	restatePort, err := AllocatePort(ctx)
	if err != nil {
		return "", 0, err
	}
	adv := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(restatePort))
	rep, err := sr.startReplicaWithConfig(ctx, restatePort, adv, sr.cfg.RestateReplayIngressURL, sr.cfg.RestateReplayAdminURL)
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

	items, err := sr.createItems(ctx, rep.baseURL,
		itemCreateSpec{key: "q9-replay-key", req: createItemReq{CallbackURL: sr.cb.URL() + "/q9/r1"}},
		itemCreateSpec{key: "q9-replay-key", req: createItemReq{CallbackURL: sr.cb.URL() + "/q9/r2"}},
	)
	if err != nil {
		return "", 0, err
	}
	r1, r2 := items[0], items[1]
	err = runSteps(
		func() error { return sr.waitAllDispatches(ctx, "/q9/r1") },
		func() error {
			return sr.completeItem(ctx, rep.baseURL, r1.ID, completeItemReq{Status: statusCompleted})
		},
		func() error { return sr.waitAllDispatches(ctx, "/q9/r2") },
		func() error {
			return sr.completeItem(ctx, rep.baseURL, r2.ID, completeItemReq{Status: statusCompleted})
		},
		func() error { return sr.waitItemStatus(ctx, rep.baseURL, r2.ID, statusCompleted) },
	)
	if err != nil {
		return "", 0, err
	}
	if strings.Contains(rep.handle.Logs(), "RT0016") {
		return "", 2, errors.New("detected RT0016 non-determinism error during always-replay")
	}
	if !raceRan {
		return "", 2, errors.New("always-replay passed, but go test -race was skipped: WorkspaceDir not configured")
	}
	return "go test -race and always-replay passed", 2, nil
}

func (sr *suiteRunner) countReplayDeployments(ctx context.Context, adminURL string) (int, error) {
	var body struct {
		Deployments []json.RawMessage `json:"deployments"`
	}
	target := strings.TrimRight(adminURL, "/") + "/deployments"
	if err := sr.doJSON(ctx, http.MethodGet, target, nil, &body); err != nil {
		return 0, fmt.Errorf("query restate deployments: %w", err)
	}
	return len(body.Deployments), nil
}

func (sr *suiteRunner) runQ10(ctx context.Context) (string, int, error) {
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

	lb, err := StartReverseProxy(ctx, []string{rep1.baseURL, rep2.baseURL})
	if err != nil {
		return "", 0, fmt.Errorf("start reverse proxy: %w", err)
	}
	defer closeQuietly(lb)

	keyCount := sr.scale.ScaleKeyCount
	slowPaths := make([]string, keyCount)
	for i := range keyCount {
		path := fmt.Sprintf("/q10/slow-%d", i)
		slowPaths[i] = path
		sr.cb.SetRule(path, FaultRule{Delay: sr.scale.SlowCallbackDelay})
	}
	defer func() {
		for _, path := range slowPaths {
			sr.cb.ClearRule(path)
		}
	}()

	var wg sync.WaitGroup
	errCh := make(chan error, keyCount)
	for i := range keyCount {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			key := fmt.Sprintf("q10-slow-%d", idx)
			if _, createErr := sr.createItem(ctx, lb.URL(), key, createItemReq{
				CallbackURL: fmt.Sprintf("%s/q10/slow-%d", sr.cb.URL(), idx),
			}); createErr != nil {
				errCh <- fmt.Errorf("enqueue %s: %w", key, createErr)
			}
		}(i)
	}
	wg.Wait()
	close(errCh)
	for submitErr := range errCh {
		return "", 0, submitErr
	}

	canaryStart := time.Now()
	var canary itemResp
	err = runSteps(
		func() error {
			var createErr error
			canary, createErr = sr.createItem(ctx, lb.URL(), "q10-canary", createItemReq{
				CallbackURL: sr.cb.URL() + "/q10/canary",
			})
			return createErr
		},
		func() error { return sr.waitAllDispatches(ctx, "/q10/canary") },
		func() error {
			return sr.completeItem(ctx, lb.URL(), canary.ID, completeItemReq{Status: statusCompleted})
		},
		func() error { return sr.waitItemStatus(ctx, lb.URL(), canary.ID, statusCompleted) },
	)
	if err != nil {
		return "", 0, err
	}
	if elapsed := time.Since(canaryStart); elapsed > sr.scale.CanaryMaxLatency {
		return "", 1, fmt.Errorf("canary end-to-end latency %s > %s under %d slow keys", elapsed, sr.scale.CanaryMaxLatency, keyCount)
	}

	return fmt.Sprintf("2-replica contention and %d-key canary isolation verified", keyCount), keyCount + 1, nil
}
