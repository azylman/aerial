package app

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/agent"
	"github.com/azylman/aerial/services/eri/pkg/config"
)

// Drain poller: edge-triggered handoff for a superseded eri-restate primary.
// Runs outside Restate handlers (started from RunApp on ctx): every drainPollInterval
// it GETs {RestateAdminURL}/deployments with drainPollTimeout, keeps only deployments
// carrying the running agent's full core service set, and tracks the newest by max
// created_at. The pod's own deployment is identified by exact match between the
// first DNS label of the deployment uri and the pod's ReplicaSet name (hostname minus
// its final pod suffix), because the Restate operator registers each ReplicaSet as
// http://<replicaset>.<ns>.svc.cluster.local:9080/. Two consecutive conclusive
// newer-not-self polls call BeginDrain on every underlying unified pool. Any error,
// malformed payload, unregistered self, or partial set resets the counter and holds
// the current state (fail-open when healthy, sticky when draining). The poller stays
// alive so if a reused ReplicaSet is re-registered as newest after pod start, a
// conclusive self-is-newest poll calls ClearDrain and resumes normal operation.
const (
	drainPollInterval = 10 * time.Second
	drainPollTimeout  = 5 * time.Second
)

// drainTarget is anything that can enter and exit pool drain (unified pools directly,
// or the InterchangeablePool/DynamicVoicePool wrappers that delegate to their underlying).
type drainTarget interface {
	BeginDrain()
	ClearDrain()
}

// drainVerdict is the pure per-poll state transition returned by decideDrain.
type drainVerdict int

const (
	drainHold  drainVerdict = iota // inconclusive, error, or single sighting: keep current state
	drainBegin                     // confirmed newer primary for >= 2 consecutive polls
	drainClear                     // confirmed self is undisputed newest primary
)

// deploymentInfo is the poller-local view of one Restate admin deployment.
// HostLabel is the first DNS label of the deployment uri host ("" when unknown,
// which means the deployment can never be identified as self).
type deploymentInfo struct {
	ID        string
	HostLabel string
	CreatedAt time.Time
	Services  map[string]bool
}

// drainSelfName derives the pod's ReplicaSet name from its hostname (Kubernetes sets
// the container hostname to the pod name, which is "<replicaset>-<suffix>"). It
// returns "" when the hostname has no '-' or either side of the last '-' is empty.
func drainSelfName(hostname string) string {
	h := strings.TrimSpace(hostname)
	i := strings.LastIndex(h, "-")
	if i <= 0 || i == len(h)-1 {
		return ""
	}
	return h[:i]
}

// drainServiceNames returns the running agent's five core services via
// agent.ScopedServiceName; matching is always exact. Only these names count toward
// the full or partial set, so a deployment that also registers other services (for
// example a retired SessionManager) is a superset and still counts as full.
func drainServiceNames(agentName string) []string {
	bases := []string{"ThreadSession", "DispatchSession", "VoiceSession", "TurnRunner", "LLM"}
	names := make([]string, 0, len(bases))
	for _, b := range bases {
		names = append(names, agent.ScopedServiceName(b, agentName))
	}
	return names
}

// hasFullServiceSet reports whether services holds every wanted name (extra
// services are ignored); callers
// guarantee want is non-empty (decideDrain rejects an empty set up front).
func hasFullServiceSet(services map[string]bool, want []string) bool {
	for _, name := range want {
		if !services[name] {
			return false
		}
	}
	return true
}

// hasPartialServiceSet reports whether services holds some but not all wanted
// names; services outside want never count.
func hasPartialServiceSet(services map[string]bool, want []string) bool {
	hits := 0
	for _, name := range want {
		if services[name] {
			hits++
		}
	}
	return hits > 0 && hits < len(want)
}

// drainHostLabel returns the first DNS label of rawURI's host, or "" when the uri
// is empty, unparseable, or has no host.
func drainHostLabel(rawURI string) string {
	raw := strings.TrimSpace(rawURI)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	host := u.Hostname()
	if i := strings.Index(host, "."); i >= 0 {
		host = host[:i]
	}
	return host
}

// findSelfDeployment returns the sole deployment matching selfName exactly.
func findSelfDeployment(selfName string, deps []deploymentInfo) *deploymentInfo {
	var self *deploymentInfo
	for i := range deps {
		if deps[i].HostLabel != selfName {
			continue
		}
		if self != nil {
			return nil
		}
		self = &deps[i]
	}
	return self
}

// decideDrain is the pure drain decision: given the pod's self name, the agent's
// wanted service set, the listed deployments, and the prior consecutive-confirmation
// count, it returns the updated count and transition verdict. Self is the single
// deployment whose HostLabel equals selfName exactly: zero matches or more than one
// match (for example a stale plus a fresh registration of the same ReplicaSet) leaves
// self unidentified and returns drainHold. Any other inconclusive input (empty self
// name or wanted set, self without the full set, malformed timestamps, a partial set
// anywhere, a full-set deployment with no host label, or a tied timestamp) resets the
// counter and returns drainHold so the poller neither drains a healthy primary nor
// clears a draining one. A deployment only counts as newer when it carries a different
// host label and a created_at strictly after self's, so the pod's own (re)registration
// can never supersede it. When self is unambiguously strictly newer than every other
// full-set deployment (or is the only one), decideDrain returns drainClear so a
// reused ReplicaSet recovers after restate-operator updates its registration.
func decideDrain(selfName string, want []string, deps []deploymentInfo, prior int) (int, drainVerdict) {
	if strings.TrimSpace(selfName) == "" || len(want) == 0 {
		return 0, drainHold
	}
	self := findSelfDeployment(selfName, deps)
	if self == nil || self.CreatedAt.IsZero() || !hasFullServiceSet(self.Services, want) {
		return 0, drainHold
	}
	var newest *deploymentInfo
	for i := range deps {
		d := &deps[i]
		if d.CreatedAt.IsZero() {
			return 0, drainHold
		}
		if !hasFullServiceSet(d.Services, want) {
			if hasPartialServiceSet(d.Services, want) {
				return 0, drainHold
			}
			continue
		}
		if d.HostLabel == selfName {
			continue
		}
		if d.HostLabel == "" {
			return 0, drainHold
		}
		if newest == nil || d.CreatedAt.After(newest.CreatedAt) {
			newest = d
		}
	}
	if newest == nil || self.CreatedAt.After(newest.CreatedAt) {
		return 0, drainClear
	}
	if !newest.CreatedAt.After(self.CreatedAt) {
		return 0, drainHold
	}
	next := prior + 1
	if next >= 2 {
		return next, drainBegin
	}
	return next, drainHold
}

type restateDeploymentService struct {
	Name string `json:"name"`
}

type restateDeployment struct {
	ID        string                     `json:"id"`
	URI       string                     `json:"uri"`
	CreatedAt time.Time                  `json:"created_at"`
	Services  []restateDeploymentService `json:"services"`
}

// parseDrainDeployments decodes a Restate admin GET /deployments body, accepting both
// the wrapped {"deployments": [...]} shape and a bare [...] array.
func parseDrainDeployments(body []byte) ([]deploymentInfo, error) {
	var raw []restateDeployment
	var wrapped struct {
		Deployments []restateDeployment `json:"deployments"`
	}
	if err := json.Unmarshal(body, &wrapped); err != nil {
		if arrErr := json.Unmarshal(body, &raw); arrErr != nil {
			return nil, oops.In(errDomain).Wrapf(err, "decode deployments")
		}
	} else if wrapped.Deployments != nil {
		raw = wrapped.Deployments
	} else if arrErr := json.Unmarshal(body, &raw); arrErr != nil {
		return nil, oops.In(errDomain).Errorf("decode deployments: no deployments key")
	}
	deps := make([]deploymentInfo, 0, len(raw))
	for _, d := range raw {
		if strings.TrimSpace(d.ID) == "" {
			return nil, oops.In(errDomain).Errorf("decode deployments: deployment missing id")
		}
		set := make(map[string]bool, len(d.Services))
		for _, s := range d.Services {
			if strings.TrimSpace(s.Name) != "" {
				set[s.Name] = true
			}
		}
		deps = append(deps, deploymentInfo{ID: d.ID, HostLabel: drainHostLabel(d.URI), CreatedAt: d.CreatedAt, Services: set})
	}
	return deps, nil
}

// fetchDrainDeployments GETs {baseURL}/deployments with the given timeout.
func fetchDrainDeployments(ctx context.Context, baseURL string, timeout time.Duration) ([]deploymentInfo, error) {
	client := http.DefaultClient
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/deployments", http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, oops.In(errDomain).Errorf("list deployments: unexpected status %d", resp.StatusCode)
	}
	return parseDrainDeployments(body)
}

// drainPollState tracks the self identity, wanted services, and consecutive confirmations.
type drainPollState struct {
	selfName      string
	want          []string
	confirmations int
	latched       bool
}

func newDrainPollState(selfName string, want []string) *drainPollState {
	return &drainPollState{selfName: selfName, want: want}
}

// step performs one poll against adminURL, calling BeginDrain once decideDrain
// confirms a newer primary twice in a row and ClearDrain if self later becomes
// the undisputed newest primary (for example after ReplicaSet reuse).
func (s *drainPollState) step(ctx context.Context, adminURL string, timeout time.Duration, targets []drainTarget) {
	if s == nil {
		return
	}
	base := strings.TrimRight(strings.TrimSpace(adminURL), "/")
	if base == "" {
		return
	}
	deps, err := fetchDrainDeployments(ctx, base, timeout)
	if err != nil {
		log.Printf("[eri-restate] drain poller: listing failed (fail-open): %v", err)
		s.confirmations = 0
		return
	}
	var verdict drainVerdict
	s.confirmations, verdict = decideDrain(s.selfName, s.want, deps, s.confirmations)
	switch verdict {
	case drainHold:
		// Keep current latched state on inconclusive polls or single sightings.
	case drainBegin:
		if !s.latched {
			s.latched = true
			for _, t := range targets {
				if t != nil {
					t.BeginDrain()
				}
			}
			log.Printf("[eri-restate] drain poller: superseded by newer deployment, pools draining")
		}
	case drainClear:
		if s.latched {
			s.latched = false
			for _, t := range targets {
				if t != nil {
					t.ClearDrain()
				}
			}
			log.Printf("[eri-restate] drain poller: self is now newest deployment, pools resumed")
		}
	}
}

// startDrainPoller launches the edge-triggered drain loop outside Restate handlers.
// It resolves the pod's self deployment name from os.Hostname once (disabled when
// that fails) and reads RestateAdminURL JIT from cfg on every tick; an empty URL is
// a no-op.
func startDrainPoller(ctx context.Context, appCfg *config.Config, agentName string, targets []drainTarget) {
	hostname, err := os.Hostname()
	selfName := ""
	if err == nil {
		selfName = drainSelfName(hostname)
	}
	if selfName == "" {
		log.Printf("[eri-restate] drain poller: cannot resolve self deployment name (disabled)")
		return
	}
	startDrainPollerWithInterval(ctx, appCfg, selfName, drainServiceNames(agentName), targets, drainPollInterval, drainPollTimeout)
}

// startDrainPollerWithInterval is startDrainPoller with explicit identity and
// injectable timing for tests.
func startDrainPollerWithInterval(ctx context.Context, appCfg *config.Config, selfName string, want []string, targets []drainTarget, interval, timeout time.Duration) {
	if appCfg == nil {
		return
	}
	if interval <= 0 {
		interval = drainPollInterval
	}
	if timeout <= 0 {
		timeout = drainPollTimeout
	}
	state := newDrainPollState(selfName, want)
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		// Wait one interval before the first poll so restate-operator has time to
		// update a reused ReplicaSet registration before two consecutive polls confirm.
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				state.step(ctx, appCfg.Current().RestateAdminURL, timeout, targets)
			}
		}
	}()
}
