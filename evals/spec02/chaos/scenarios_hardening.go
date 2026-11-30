package chaos

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"time"
)

func (sr *suiteRunner) runD7MidBackoffKill(ctx context.Context) (*runningReplica, error) {
	rep1, err := sr.startReplica(ctx, "", "")
	if err != nil {
		return nil, err
	}
	restatePort := rep1.restatePort
	advertiseURL := "http://" + net.JoinHostPort(sr.cfg.AdvertiseHost, strconv.Itoa(restatePort))

	err = runSteps(
		func() error {
			_, createErr := sr.createBuild(ctx, rep1.baseURL, createBuildReq{
				Title: "d7/d7/503",
				Nodes: []nodeSpec{{ID: "N", Kind: nodeKindCode, CallbackURL: sr.cb.URL() + "/d7/503"}},
			})
			return createErr
		},
		func() error {
			if _, waitErr := sr.cb.WaitForDispatches(ctx, "/d7/503", 2); waitErr != nil {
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

func (sr *suiteRunner) appendNode(ctx context.Context, baseURL, buildID string, ns nodeSpec) error {
	status, _, err := sr.doJSONStatus(ctx, http.MethodPost, baseURL+"/v1/builds/"+buildID+"/nodes", ns)
	if err != nil || (status != http.StatusCreated && status != http.StatusOK) {
		return fmt.Errorf("append node %s failed (status=%d): %w", ns.ID, status, err)
	}
	return nil
}

func (sr *suiteRunner) verifyPartiallyFailedAppend(ctx context.Context, baseURL string) error {
	b, err := sr.createBuild(ctx, baseURL, createBuildReq{
		Title: "d2-partial-fail-append",
		Nodes: []nodeSpec{
			{ID: "A", Kind: nodeKindCode, CallbackURL: sr.cb.URL() + "/d2/pf-a"},
			{ID: "B", Kind: nodeKindCode, CallbackURL: sr.cb.URL() + "/d2/pf-b"},
		},
	})
	if err != nil {
		return fmt.Errorf("create partially-failed build: %w", err)
	}
	return runSteps(
		func() error { return sr.waitAllDispatches(ctx, "/d2/pf-a", "/d2/pf-b") },
		func() error { return sr.publishNodeEvent(ctx, b.ID, "A", eventNodeFailed, "d2-pf-a-failed") },
		func() error { return sr.waitNodeStatus(ctx, baseURL, b.ID, "A", statusFailed) },
		func() error {
			return sr.appendNode(ctx, baseURL, b.ID, nodeSpec{
				ID:          "C",
				Kind:        nodeKindCode,
				CallbackURL: sr.cb.URL() + "/d2/pf-c",
			})
		},
		func() error { return sr.waitAllDispatches(ctx, "/d2/pf-c") },
		func() error { return sr.publishMergedAndDeployed(ctx, b.ID, "d2-pf", "B", "C") },
		func() error { return sr.waitBuildStatus(ctx, baseURL, b.ID, statusFailed) },
	)
}

func (sr *suiteRunner) runD10(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "D10"); err != nil {
		return "", 0, err
	}
	rep, err := sr.startReplica(ctx, "", "")
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

	b, err := sr.createBuild(ctx, rep.baseURL, createBuildReq{
		Title: "d10-retry-fencing",
		Nodes: []nodeSpec{
			{ID: "A", Kind: nodeKindCode, CallbackURL: sr.cb.URL() + "/d10/a"},
			{ID: "B", Kind: nodeKindCode, CallbackURL: sr.cb.URL() + "/d10/b"},
		},
	})
	if err != nil {
		return "", 0, fmt.Errorf("create build: %w", err)
	}

	var d1, d2 string
	err = runSteps(
		func() error {
			recs, waitErr := sr.cb.WaitForDispatches(ctx, "/d10/a", 1)
			if waitErr != nil {
				return fmt.Errorf("wait initial A dispatch: %w", waitErr)
			}
			d1 = recs[0].Payload.DispatchID
			if d1 == "" {
				return errors.New("initial dispatch_id for A is empty")
			}
			return sr.waitAllDispatches(ctx, "/d10/b")
		},
		func() error {
			return sr.publishNodeEventWithDispatch(ctx, b.ID, "A", eventNodeFailed, "d10-a-fail-1", d1)
		},
		func() error { return sr.waitNodeStatus(ctx, rep.baseURL, b.ID, "A", statusFailed) },
		func() error { return sr.retryNode(ctx, rep.baseURL, b.ID, "A") },
		func() error {
			recs, waitErr := sr.cb.WaitForDispatches(ctx, "/d10/a", 2)
			if waitErr != nil {
				return fmt.Errorf("wait retried A dispatch: %w", waitErr)
			}
			d2 = recs[1].Payload.DispatchID
			if d2 == "" || d2 == d1 {
				return fmt.Errorf("expected fresh dispatch_id on retry, got d1=%q d2=%q", d1, d2)
			}
			return nil
		},
		func() error {
			return sr.publishNodeEventWithDispatch(ctx, b.ID, "A", eventNodeFailed, "d10-a-stale-fail", d1)
		},
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error {
			got, getErr := sr.getBuild(ctx, rep.baseURL, b.ID)
			if getErr != nil {
				return getErr
			}
			for _, n := range got.Nodes {
				if n.ID == "A" && n.Status != statusRunning {
					return fmt.Errorf("stale failed event regressed node A to %q", n.Status)
				}
			}
			return nil
		},
		func() error {
			return sr.publishNodeEventWithDispatch(ctx, b.ID, "A", eventNodeDeployed, "d10-a-deployed-2", d2)
		},
		func() error { return sr.publishMergedAndDeployed(ctx, b.ID, "d10", "B") },
		func() error { return sr.waitNodeStatus(ctx, rep.baseURL, b.ID, "A", statusDeployed) },
		func() error { return sr.waitBuildStatus(ctx, rep.baseURL, b.ID, statusCompleted) },
	)
	if err != nil {
		return "", 0, err
	}
	return "node retry and stale-attempt dispatch_id fencing verified", 3, nil
}

func (sr *suiteRunner) runD11(ctx context.Context) (string, int, error) {
	if err := sr.ensureEventBus(ctx, "D11"); err != nil {
		return "", 0, err
	}
	rep, err := sr.startReplica(ctx, "", "")
	if err != nil {
		return "", 0, err
	}
	defer sr.stopReplica(ctx, rep)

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

	sr.cb.SetRule("/d11/a", FaultRule{
		OnEntered: entered,
		Release:   release,
	})
	defer sr.cb.ClearRule("/d11/a")

	b, err := sr.createBuild(ctx, rep.baseURL, createBuildReq{
		Title: "d11-cancel-resurrection",
		Nodes: []nodeSpec{
			{ID: "A", Kind: nodeKindCode, CallbackURL: sr.cb.URL() + "/d11/a"},
			{ID: "B", Kind: nodeKindCode, DependsOn: []string{"A"}, CallbackURL: sr.cb.URL() + "/d11/b"},
		},
	})
	if err != nil {
		return "", 0, fmt.Errorf("create build: %w", err)
	}

	err = runSteps(
		func() error { return waitBarrier(ctx, entered, "A dispatch entry") },
		func() error {
			var cancelled buildResp
			if cancelErr := sr.doJSON(ctx, http.MethodPost, rep.baseURL+"/v1/builds/"+b.ID+"/cancel", nil, &cancelled); cancelErr != nil {
				return fmt.Errorf("cancel build: %w", cancelErr)
			}
			if cancelled.Status != statusCancelled {
				return fmt.Errorf("expected cancelled status from cancel endpoint, got %q", cancelled.Status)
			}
			return nil
		},
		func() error {
			releaseOnce()
			return sr.publishMergedAndDeployed(ctx, b.ID, "d11-late", "A")
		},
		func() error { return sleepCtx(ctx, sr.scale.QuietWindow) },
		func() error { return sr.assertNoDispatches("cancelled build resurrected downstream node B", "/d11/b") },
		func() error {
			got, getErr := sr.getBuild(ctx, rep.baseURL, b.ID)
			if getErr != nil {
				return getErr
			}
			if got.Status != statusCancelled {
				return fmt.Errorf("cancelled build transitioned to %q after late events", got.Status)
			}
			return nil
		},
	)
	if err != nil {
		return "", 0, err
	}
	return "cancel vs late-event resurrection race verified", 1, nil
}

func (sr *suiteRunner) retryNode(ctx context.Context, baseURL, buildID, nodeID string) error {
	return sr.doJSON(ctx, http.MethodPost, baseURL+"/v1/builds/"+buildID+"/nodes/"+nodeID+"/retry", nil, nil)
}

func (sr *suiteRunner) waitNodeStatus(ctx context.Context, baseURL, buildID, nodeID, wantStatus string) error {
	ticker := time.NewTicker(sr.scale.PollInterval)
	defer ticker.Stop()
	var last string
	for {
		got, err := sr.getBuild(ctx, baseURL, buildID)
		if err == nil {
			for _, n := range got.Nodes {
				if n.ID == nodeID {
					last = n.Status
					if n.Status == wantStatus {
						return nil
					}
					break
				}
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("wait node %s/%s status %q (last %q): %w", buildID, nodeID, wantStatus, last, ctx.Err())
		case <-ticker.C:
		}
	}
}
