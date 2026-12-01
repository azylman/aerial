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
	"time"
)

func (sr *suiteRunner) runR7(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "R7"); err != nil {
		return "", 0, err
	}
	rep, err := sr.startReplica(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	statusPath := "/r7/status"
	outageSeq := make([]int, sr.scale.StatusOutageFailures)
	for i := range outageSeq {
		if i%2 == 0 {
			outageSeq[i] = http.StatusTooManyRequests
		} else {
			outageSeq[i] = http.StatusServiceUnavailable
		}
	}
	sr.cb.SetRule(statusPath, FaultRule{
		StatusSequence: outageSeq,
		RetryAfter:     sr.scale.RetryAfterSeconds,
	})
	defer sr.cb.ClearRule(statusPath)

	rel, err := sr.createRelease(ctx, rep.baseURL, createReleaseReq{
		Title:     "r7-status-storm",
		StatusURL: sr.cb.URL() + statusPath,
		Steps: []stepSpec{
			{ID: "A", Repo: "r7-a", Kind: stepKindCode, CallbackURL: sr.cb.URL() + "/r7/a"},
			{ID: "B", Repo: "r7-b", Kind: stepKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + "/r7/b"},
			{ID: "C", Repo: "r7-c", Kind: stepKindCode, DependsOn: []string{"B"}, CallbackURL: sr.cb.URL() + "/r7/c"},
		},
	})
	if err != nil {
		return "", 0, fmt.Errorf("create storm release: %w", err)
	}

	err = runSteps(
		func() error { return sr.waitAllDispatches(ctx, "/r7/a") },
		func() error {
			_, waitErr := sr.cb.WaitForStatusCard(ctx, statusPath, func(rec StatusCardRecord) bool {
				return rec.ResponseStatus == http.StatusTooManyRequests
			})
			if waitErr != nil {
				return fmt.Errorf("wait initial 429 status card: %w", waitErr)
			}
			return nil
		},
		func() error { return sr.verifyR7ControlPlaneIsolation(ctx, rep.baseURL, rel.ID) },
		func() error { return sr.advanceR7StepIsolated(ctx, rel.ID, "r7-a", "A", "/r7/b") },
		func() error { return sr.advanceR7StepIsolated(ctx, rel.ID, "r7-b", "B", "/r7/c") },
		func() error { return sr.publishMergedAndDeployed(ctx, rel.ID, "r7-c", "C") },
		func() error { return sr.waitReleaseStatus(ctx, rep.baseURL, rel.ID, statusCompleted) },
		func() error { return sr.verifyR7FinalStatusCard(ctx, statusPath) },
	)
	if err != nil {
		return "", 0, err
	}
	return "coalesced status-card storm, control-plane isolation, and final archived snapshot verified", 4, nil
}

func (sr *suiteRunner) advanceR7StepIsolated(ctx context.Context, releaseID, repo, stepID, nextCallbackPath string) error {
	start := time.Now()
	if err := sr.publishMergedAndDeployed(ctx, releaseID, repo, stepID); err != nil {
		return err
	}
	if err := sr.waitAllDispatches(ctx, nextCallbackPath); err != nil {
		return err
	}
	if elapsed := time.Since(start); elapsed > sr.scale.IsolationMaxLatency {
		return fmt.Errorf("storm release progression latency after step %s (%s) > %s", stepID, elapsed, sr.scale.IsolationMaxLatency)
	}
	return nil
}

func (sr *suiteRunner) verifyR7ControlPlaneIsolation(ctx context.Context, baseURL, stormReleaseID string) error {
	getStart := time.Now()
	if _, err := sr.getRelease(ctx, baseURL, stormReleaseID); err != nil {
		return fmt.Errorf("GET storm release during 429 burst: %w", err)
	}
	if elapsed := time.Since(getStart); elapsed > sr.scale.IsolationMaxLatency {
		return fmt.Errorf("GET storm release latency %s > %s", elapsed, sr.scale.IsolationMaxLatency)
	}

	sibStatusPath := "/r7/sib-status"
	sibStart := time.Now()
	sib, err := sr.createRelease(ctx, baseURL, createReleaseReq{
		Title:     "r7-sibling",
		StatusURL: sr.cb.URL() + sibStatusPath,
		Steps: []stepSpec{
			{ID: "S", Repo: "r7-sibling-repo", Kind: stepKindCode, CallbackURL: sr.cb.URL() + "/r7/sib"},
		},
	})
	if err != nil {
		return fmt.Errorf("create sibling release during 429 burst: %w", err)
	}
	if err := sr.waitAllDispatches(ctx, "/r7/sib"); err != nil {
		return fmt.Errorf("wait sibling dispatch: %w", err)
	}
	if _, err := sr.cb.WaitForStatusCard(ctx, sibStatusPath, func(rec StatusCardRecord) bool {
		return rec.ResponseStatus >= 200 && rec.ResponseStatus < 300
	}); err != nil {
		return fmt.Errorf("wait sibling status card: %w", err)
	}
	if elapsed := time.Since(sibStart); elapsed > sr.scale.IsolationMaxLatency {
		return fmt.Errorf("sibling release dispatch latency %s > %s", elapsed, sr.scale.IsolationMaxLatency)
	}

	cancelStart := time.Now()
	if err := sr.cancelRelease(ctx, baseURL, sib.ID); err != nil {
		return fmt.Errorf("cancel sibling release during 429 burst: %w", err)
	}
	if elapsed := time.Since(cancelStart); elapsed > sr.scale.IsolationMaxLatency {
		return fmt.Errorf("cancel sibling release latency %s > %s", elapsed, sr.scale.IsolationMaxLatency)
	}
	return nil
}

func (sr *suiteRunner) verifyR7FinalStatusCard(ctx context.Context, statusPath string) error {
	_, err := sr.cb.WaitForStatusCard(ctx, statusPath, func(rec StatusCardRecord) bool {
		return rec.ResponseStatus >= 200 && rec.ResponseStatus < 300 &&
			rec.Payload.Status == statusCompleted && rec.Payload.Archived
	})
	if err != nil {
		return fmt.Errorf("wait final archived status card: %w", err)
	}
	if err := sleepCtx(ctx, sr.scale.QuietWindow); err != nil {
		return err
	}
	cards := sr.cb.StatusCards(statusPath)
	var lastOK *StatusCardRecord
	for i := range cards {
		if cards[i].ResponseStatus >= 200 && cards[i].ResponseStatus < 300 {
			lastOK = &cards[i]
		}
	}
	if lastOK == nil || lastOK.Payload.Status != statusCompleted || !lastOK.Payload.Archived {
		return errors.New("final status card clobbered or missing archived completed snapshot")
	}
	if len(lastOK.Payload.Steps) < 3 {
		return fmt.Errorf("final status card expected 3 steps, got %d", len(lastOK.Payload.Steps))
	}
	for _, st := range lastOK.Payload.Steps {
		if st.Status != statusDeployed && st.Status != statusCompleted {
			return fmt.Errorf("final status card step %s not settled: %q", st.ID, st.Status)
		}
	}
	return nil
}

func (sr *suiteRunner) runR8(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "R8"); err != nil {
		return "", 0, err
	}

	dispatches, err := sr.runR8PoisonPillAndChaos(ctx)
	if err != nil {
		return "", dispatches, err
	}

	if sr.cfg.DatabaseURL != "" {
		dbDispatches, dbErr := sr.runR8TransientDBOutage(ctx)
		dispatches += dbDispatches
		if dbErr != nil {
			return "", dispatches, dbErr
		}
		return "JetStream chaos, poison-pill Term (NumAckPending==0), and transient DB-outage Nak verified", dispatches, nil
	}

	return "JetStream chaos and poison-pill Term (NumAckPending==0) verified (DB-outage Nak skipped: no DatabaseURL)", dispatches, nil
}

func (sr *suiteRunner) runR8PoisonPillAndChaos(ctx context.Context) (int, error) {
	rep1, err := sr.startReplica(ctx)
	if err != nil {
		return 0, err
	}
	restatePort := rep1.restatePort
	advertiseURL := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(restatePort))

	rel, err := sr.createRelease(ctx, rep1.baseURL, createReleaseReq{
		Title: "r8-jetstream-chaos",
		Steps: []stepSpec{
			{ID: "A", Repo: "r8-a", Kind: stepKindCode, CallbackURL: sr.cb.URL() + "/r8/a"},
			{ID: "B", Repo: "r8-b", Kind: stepKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + "/r8/b"},
			{ID: "C", Kind: stepKindGate, DependsOn: []string{"B"}, CallbackURL: sr.cb.URL() + "/r8/c"},
		},
	})
	if err != nil {
		sr.stopReplica(ctx, rep1)
		return 0, fmt.Errorf("create chaos release: %w", err)
	}
	if waitErr := sr.waitAllDispatches(ctx, "/r8/a"); waitErr != nil {
		sr.stopReplica(ctx, rep1)
		return 0, waitErr
	}
	sr.stopReplica(ctx, rep1)

	poisonSubject := fmt.Sprintf("%s.%s.%s", sr.cfg.ReleaseSubjectPrefix, rel.ID, eventStepMerged)
	for _, raw := range [][]byte{
		[]byte("{not-json-1"),
		[]byte("{{bad-2"),
		[]byte("not json at all"),
	} {
		if pubErr := sr.cfg.Publisher.Publish(ctx, poisonSubject, raw); pubErr != nil {
			return 1, fmt.Errorf("publish poison pill: %w", pubErr)
		}
	}
	// Out-of-order deployed before merged and duplicate merged on A.
	err = runSteps(
		func() error { return sr.publishStepEvent(ctx, rel.ID, "A", eventStepDeployed, "r8-a-deployed") },
		func() error { return sr.publishStepEvent(ctx, rel.ID, "A", eventStepMerged, "r8-a-merged") },
		func() error { return sr.publishStepEvent(ctx, rel.ID, "A", eventStepMerged, "r8-a-merged") },
	)
	if err != nil {
		return 1, fmt.Errorf("publish chaos events while stopped: %w", err)
	}

	rep2, err := sr.startReplicaWithRestatePort(ctx, restatePort, advertiseURL)
	if err != nil {
		return 1, fmt.Errorf("restart replica for R8: %w", err)
	}
	defer sr.stopReplica(ctx, rep2)

	err = runSteps(
		func() error { return sr.waitAllDispatches(ctx, "/r8/b") },
		// Kind-mismatch: send gate-only step.completed to non-terminal running code step B.
		func() error { return sr.publishStepEvent(ctx, rel.ID, "B", eventStepCompleted, "r8-b-kind-mismatch") },
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error {
			got, getErr := sr.getRelease(ctx, rep2.baseURL, rel.ID)
			if getErr != nil {
				return fmt.Errorf("get release after kind-mismatch event on B: %w", getErr)
			}
			for _, st := range got.Steps {
				if st.ID == "B" && st.Status != statusRunning {
					return fmt.Errorf("kind-mismatch step.completed changed code step B status to %q, want %q", st.Status, statusRunning)
				}
			}
			return sr.assertNoDispatches("gate C dispatched after kind-mismatch step.completed on code step B", "/r8/c")
		},
		func() error { return sr.publishMergedAndDeployed(ctx, rel.ID, "r8-b", "B") },
		func() error { return sr.waitAllDispatches(ctx, "/r8/c") },
		func() error { return sr.postVerdict(ctx, rep2.baseURL, rel.ID, "C", statusCompleted, "gate passed") },
		func() error { return sr.waitReleaseStatus(ctx, rep2.baseURL, rel.ID, statusCompleted) },
		func() error { return sr.publishStepEvent(ctx, rel.ID, "A", eventStepFailed, "r8-a-late-terminal") },
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error {
			got, getErr := sr.getRelease(ctx, rep2.baseURL, rel.ID)
			if getErr != nil {
				return getErr
			}
			if got.Status != statusCompleted {
				return fmt.Errorf("late terminal event changed completed release to %q", got.Status)
			}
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
		return 3, err
	}
	return 3, nil
}

func (sr *suiteRunner) runR8TransientDBOutage(ctx context.Context) (int, error) {
	_, upstreamAddr, err := RewriteDatabaseURL(sr.cfg.DatabaseURL, "127.0.0.1:1")
	if err != nil {
		return 0, fmt.Errorf("parse database URL for proxy: %w", err)
	}
	proxy, err := StartTCPFaultProxy(ctx, upstreamAddr)
	if err != nil {
		return 0, fmt.Errorf("start DB fault proxy: %w", err)
	}
	defer closeQuietly(proxy)

	proxiedDBURL, _, err := RewriteDatabaseURL(sr.cfg.DatabaseURL, proxy.Addr())
	if err != nil {
		return 0, err
	}
	rep, err := sr.startReplicaWithDatabaseURL(ctx, proxiedDBURL)
	if err != nil {
		return 0, fmt.Errorf("start replica with proxied DB: %w", err)
	}
	defer sr.stopReplica(ctx, rep)

	rel, err := sr.createRelease(ctx, rep.baseURL, createReleaseReq{
		Title: "r8-db-outage",
		Steps: []stepSpec{
			{ID: "A", Repo: "r8-db-a", Kind: stepKindCode, CallbackURL: sr.cb.URL() + "/r8/db-a"},
		},
	})
	if err != nil {
		return 0, fmt.Errorf("create DB-outage release: %w", err)
	}

	pauseDuration := min(500*time.Millisecond, sr.scale.QuietWindow)

	err = runSteps(
		func() error { return sr.waitAllDispatches(ctx, "/r8/db-a") },
		func() error { return sr.publishStepEvent(ctx, rel.ID, "A", eventStepMerged, "r8-db-a-merged") },
		func() error {
			proxy.DropAndPause()
			if pubErr := sr.publishStepEvent(ctx, rel.ID, "A", eventStepDeployed, "r8-db-a-deployed"); pubErr != nil {
				proxy.Resume()
				return pubErr
			}
			sleepErr := sleepCtx(ctx, pauseDuration)
			proxy.Resume()
			return sleepErr
		},
		func() error { return sr.waitReleaseStatus(ctx, rep.baseURL, rel.ID, statusCompleted) },
	)
	if err != nil {
		return 1, err
	}
	return 1, nil
}

func repeatedStatusSequence(code, count int) []int {
	seq := make([]int, count)
	for i := range seq {
		seq[i] = code
	}
	return seq
}

func (sr *suiteRunner) runR9(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "R9"); err != nil {
		return "", 0, err
	}

	sr.cb.SetRule("/r9/503", FaultRule{
		StatusSequence: repeatedStatusSequence(http.StatusServiceUnavailable, sr.scale.Dispatch503Failures),
	})
	sr.cb.SetRule("/r9/429", FaultRule{
		StatusSequence: []int{http.StatusTooManyRequests},
		RetryAfter:     sr.scale.FreshRetryAfterSeconds,
	})
	sr.cb.SetRule("/r9/400", FaultRule{TerminalStatus: http.StatusBadRequest})
	sr.cb.SetRule("/r9/hang", FaultRule{HangCount: 1})
	defer func() {
		sr.cb.ClearRule("/r9/503")
		sr.cb.ClearRule("/r9/429")
		sr.cb.ClearRule("/r9/400")
		sr.cb.ClearRule("/r9/hang")
	}()

	rep, err := sr.runR9MidBackoffKill(ctx)
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	var rel400 releaseResp
	for _, spec := range []struct {
		path string
		repo string
	}{
		{path: "/r9/429", repo: "r9-429"},
		{path: "/r9/hang", repo: "r9-hang"},
		{path: "/r9/400", repo: "r9-400"},
	} {
		created, createErr := sr.createRelease(ctx, rep.baseURL, createReleaseReq{
			Title: "r9" + spec.path,
			Steps: []stepSpec{{ID: "S", Repo: spec.repo, Kind: stepKindCode, CallbackURL: sr.cb.URL() + spec.path}},
		})
		if createErr != nil {
			return "", 0, createErr
		}
		if spec.path == "/r9/400" {
			rel400 = created
		}
	}

	var total int
	err = runSteps(
		func() error {
			d503, waitErr := sr.cb.WaitForDispatches(ctx, "/r9/503", sr.scale.Dispatch503Failures+1)
			if waitErr != nil {
				return fmt.Errorf("wait 503 retries across restart: %w", waitErr)
			}
			total += len(d503)
			return assertSameIdempotencyKey(d503)
		},
		func() error {
			d429, waitErr := sr.cb.WaitForDispatches(ctx, "/r9/429", 2)
			if waitErr != nil {
				return fmt.Errorf("wait 429 retry: %w", waitErr)
			}
			total += len(d429)
			if keyErr := assertSameIdempotencyKey(d429); keyErr != nil {
				return keyErr
			}
			if gap := d429[1].ReceivedAt.Sub(d429[0].ReceivedAt); gap < sr.scale.FreshRetryAfterMinWait {
				return fmt.Errorf("429 retry gap %s < %s", gap, sr.scale.FreshRetryAfterMinWait)
			}
			return nil
		},
		func() error {
			dHang, waitErr := sr.cb.WaitForDispatches(ctx, "/r9/hang", 1)
			if waitErr != nil {
				return fmt.Errorf("wait hang recovery: %w", waitErr)
			}
			total += len(dHang)
			attemptsHang := sr.cb.Attempts("/r9/hang")
			if len(attemptsHang) < 2 {
				return fmt.Errorf("expected hung attempt plus retry, got %d attempts", len(attemptsHang))
			}
			if keyErr := assertSameIdempotencyKey(attemptsHang); keyErr != nil {
				return keyErr
			}
			hangEnd := attemptsHang[0].CancelledAt
			if hangEnd.IsZero() {
				hangEnd = attemptsHang[1].ReceivedAt
			}
			if dur := hangEnd.Sub(attemptsHang[0].ReceivedAt); dur > sr.scale.HangTimeoutMaxWait {
				return fmt.Errorf("hang timeout %s > %s", dur, sr.scale.HangTimeoutMaxWait)
			}
			return nil
		},
		func() error {
			d400, waitErr := sr.cb.WaitForDispatchesQuiet(ctx, "/r9/400", 1, sr.scale.QuietWindow)
			if waitErr != nil {
				return fmt.Errorf("wait 400 terminal: %w", waitErr)
			}
			total += len(d400)
			if len(d400) != 1 {
				return fmt.Errorf("terminal 400 retried %d times", len(d400))
			}
			return sr.waitReleaseStatus(ctx, rep.baseURL, rel400.ID, statusFailed)
		},
	)
	if err != nil {
		return "", total, err
	}
	return "503/429/400/hang error classification matrix verified", total, nil
}

func (sr *suiteRunner) runR9MidBackoffKill(ctx context.Context) (*runningReplica, error) {
	rep1, err := sr.startReplica(ctx)
	if err != nil {
		return nil, err
	}
	restatePort := rep1.restatePort
	advertiseURL := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(restatePort))

	err = runSteps(
		func() error {
			_, createErr := sr.createRelease(ctx, rep1.baseURL, createReleaseReq{
				Title: "r9/503",
				Steps: []stepSpec{{ID: "S", Repo: "r9-503", Kind: stepKindCode, CallbackURL: sr.cb.URL() + "/r9/503"}},
			})
			return createErr
		},
		func() error {
			if _, waitErr := sr.cb.WaitForDispatches(ctx, "/r9/503", 2); waitErr != nil {
				return fmt.Errorf("wait 2nd 503 attempt before SIGKILL: %w", waitErr)
			}
			return nil
		},
	)
	if err != nil {
		sr.stopReplica(ctx, rep1)
		return nil, err
	}
	killQuietly(rep1.handle)

	rep, err := sr.startReplicaWithRestatePort(ctx, restatePort, advertiseURL)
	if err != nil {
		return nil, fmt.Errorf("restart after mid-backoff SIGKILL: %w", err)
	}
	return rep, nil
}

func (sr *suiteRunner) runR10(ctx context.Context) (string, int, error) {
	raceRan := false
	if sr.cfg.WorkspaceDir != "" {
		if out, err := sr.cfg.CmdRunner.Run(ctx, sr.cfg.WorkspaceDir, "go", "test", "-race", "./..."); err != nil {
			return "", 0, fmt.Errorf("go test -race failed: %w (%s)", err, strings.TrimSpace(out))
		}
		raceRan = true
	}

	if sr.cfg.RestateReplayAdminURL == "" || sr.cfg.RestateReplayIngressURL == "" {
		if !raceRan {
			return "", 0, errors.New("R10 skipped: neither WorkspaceDir nor Restate replay endpoint is configured")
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
		sr.stopReplica(ctx, rep)
		dispatches, crashErr := sr.runR10CrashIdempotency(ctx)
		if crashErr != nil {
			return "", dispatches, crashErr
		}
		if !raceRan {
			return "", dispatches, errors.New("crash-idempotency passed, but go test -race was skipped: WorkspaceDir not configured (no Restate deployment registered)")
		}
		return "go test -race and crash-idempotency passed (replay skipped: no Restate deployment registered)", dispatches, nil
	}

	if busErr := sr.ensureEventBus(ctx, "R10"); busErr != nil {
		return "", 0, busErr
	}
	rel, err := sr.createRelease(ctx, rep.baseURL, createReleaseReq{
		Title: "r10-replay",
		Steps: []stepSpec{
			{ID: "A", Repo: "r10-a", Kind: stepKindCode, CallbackURL: sr.cb.URL() + "/r10/a"},
			{ID: "B", Repo: "r10-b", Kind: stepKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + "/r10/b"},
		},
	})
	if err != nil {
		return "", 0, err
	}
	err = runSteps(
		func() error { return sr.waitAllDispatches(ctx, "/r10/a") },
		func() error { return sr.publishMergedAndDeployed(ctx, rel.ID, "r10", "A") },
		func() error { return sr.waitAllDispatches(ctx, "/r10/b") },
		func() error { return sr.publishMergedAndDeployed(ctx, rel.ID, "r10", "B") },
		func() error { return sr.waitReleaseStatus(ctx, rep.baseURL, rel.ID, statusCompleted) },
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

// runR10CrashIdempotency verifies crash-during-commit recovery and duplicate-event
// idempotency when no Restate deployment is registered for always-replay.
func (sr *suiteRunner) runR10CrashIdempotency(ctx context.Context) (int, error) {
	if busErr := sr.ensureEventBus(ctx, "R10"); busErr != nil {
		return 0, busErr
	}
	rep1, err := sr.startReplica(ctx)
	if err != nil {
		return 0, fmt.Errorf("start crash-idempotency replica: %w", err)
	}
	restatePort := rep1.restatePort
	advertiseURL := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(restatePort))

	responded := make(chan struct{}, 1)
	sr.cb.SetRule("/r10/crash-a", FaultRule{OnResponded: responded})
	defer sr.cb.ClearRule("/r10/crash-a")

	var rel releaseResp
	err = runSteps(
		func() error {
			var createErr error
			rel, createErr = sr.createRelease(ctx, rep1.baseURL, createReleaseReq{
				Title: "r10-crash-idempotency",
				Steps: []stepSpec{
					{ID: "A", Repo: "r10-crash-a", Kind: stepKindCode, CallbackURL: sr.cb.URL() + "/r10/crash-a"},
					{ID: "B", Repo: "r10-crash-b", Kind: stepKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + "/r10/crash-b"},
				},
			})
			return createErr
		},
		func() error { return waitBarrier(ctx, responded, "R10 crash-during-commit response") },
	)
	if err != nil {
		sr.stopReplica(ctx, rep1)
		return 0, err
	}
	killQuietly(rep1.handle)
	sr.cb.ClearRule("/r10/crash-a")

	rep2, err := sr.startReplicaWithRestatePort(ctx, restatePort, advertiseURL)
	if err != nil {
		return 0, fmt.Errorf("restart after R10 crash-during-commit SIGKILL: %w", err)
	}
	defer sr.stopReplica(ctx, rep2)

	err = runSteps(
		func() error { return sr.publishMergedAndDeployed(ctx, rel.ID, "r10-crash", "A") },
		func() error { return sr.publishMergedAndDeployed(ctx, rel.ID, "r10-crash", "A") },
		func() error { return sr.waitAllDispatches(ctx, "/r10/crash-b") },
		func() error { return sr.publishMergedAndDeployed(ctx, rel.ID, "r10-crash", "B") },
		func() error { return sr.waitReleaseStatus(ctx, rep2.baseURL, rel.ID, statusCompleted) },
		func() error { return assertSameIdempotencyKey(sr.cb.Dispatches("/r10/crash-a")) },
		func() error { return assertSameIdempotencyKey(sr.cb.Dispatches("/r10/crash-b")) },
	)
	if err != nil {
		return 0, err
	}
	return len(sr.cb.Dispatches("/r10/crash-a")) + len(sr.cb.Dispatches("/r10/crash-b")), nil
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
