package server

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/samber/oops"

	"github.com/azylman/aerial/pkg/k8sauth"
	"github.com/azylman/aerial/pkg/k8sclient"
	"github.com/azylman/aerial/pkg/tracing"
)

var (
	kubeTokenPath  = k8sauth.DefaultTokenPath
	kubeCAPath     = k8sauth.DefaultCAPath
	k8sTokenSource = k8sauth.NewTokenSource(kubeTokenPath, nil)
	k8sHTTPClient  = buildK8sHTTPClient()
)

func buildK8sHTTPClient() *http.Client {
	// The Kubernetes API server is not an Aerial service: client spans only, no trace headers.
	return tracing.ExternalClient(
		k8sclient.NewAPIServerClient("https://kubernetes.default.svc", &http.Client{Timeout: 3 * time.Second}, kubeCAPath),
	)
}

type k8sDeploymentList struct {
	Items []k8sDeployment `json:"items"`
}

type k8sDeployment struct {
	Metadata k8sObjectMeta       `json:"metadata"`
	Spec     k8sDeploymentSpec   `json:"spec"`
	Status   k8sDeploymentStatus `json:"status"`
}

type k8sObjectMeta struct {
	Name              string            `json:"name"`
	Namespace         string            `json:"namespace"`
	Labels            map[string]string `json:"labels"`
	CreationTimestamp time.Time         `json:"creationTimestamp"`
	Generation        int64             `json:"generation"`
}

type k8sDeploymentSpec struct {
	Replicas *int32             `json:"replicas"`
	Template k8sPodTemplateSpec `json:"template"`
}

type k8sPodTemplateSpec struct {
	Spec k8sPodSpec `json:"spec"`
}

type k8sPodSpec struct {
	Containers []k8sContainer `json:"containers"`
}

type k8sContainer struct {
	Name  string `json:"name"`
	Image string `json:"image"`
}

type k8sDeploymentStatus struct {
	Replicas           int32 `json:"replicas"`
	ReadyReplicas      int32 `json:"readyReplicas"`
	AvailableReplicas  int32 `json:"availableReplicas"`
	UpdatedReplicas    int32 `json:"updatedReplicas"`
	ObservedGeneration int64 `json:"observedGeneration"`
}

type k8sPodList struct {
	Items []k8sPod `json:"items"`
}

type k8sPod struct {
	Metadata k8sObjectMeta `json:"metadata"`
	Status   k8sPodStatus  `json:"status"`
}

type k8sPodStatus struct {
	Phase                 string               `json:"phase"`
	StartTime             *time.Time           `json:"startTime"`
	ContainerStatuses     []k8sContainerStatus `json:"containerStatuses"`
	InitContainerStatuses []k8sContainerStatus `json:"initContainerStatuses"`
}

type k8sContainerStatus struct {
	Name  string            `json:"name"`
	Ready bool              `json:"ready"`
	State k8sContainerState `json:"state"`
}

type k8sContainerState struct {
	Waiting    *k8sContainerStateWaiting    `json:"waiting"`
	Running    *k8sContainerStateRunning    `json:"running"`
	Terminated *k8sContainerStateTerminated `json:"terminated"`
}

type k8sContainerStateWaiting struct {
	Reason  string `json:"reason"`
	Message string `json:"message"`
}

type k8sContainerStateRunning struct {
	StartedAt time.Time `json:"startedAt"`
}

type k8sContainerStateTerminated struct {
	Reason   string `json:"reason"`
	ExitCode int    `json:"exitCode"`
}

func isCrashloopReason(reason string) bool {
	return reason == "CrashLoopBackOff" || reason == "ImagePullBackOff" || reason == "ErrImagePull"
}

func checkContainerCrashloop(statuses []k8sContainerStatus) bool {
	for _, cs := range statuses {
		if cs.State.Waiting != nil && isCrashloopReason(cs.State.Waiting.Reason) {
			return true
		}
	}
	return false
}

// podHealth classifies a single pod's contribution to its Deployment's health.
type podHealth struct {
	crashloop bool
	failed    bool
	pending   bool
	active    bool
	startTime time.Time
}

// inspectPodHealth ignores Succeeded pods, tracks Failed pods separately from active
// crashloops, and only lets non-terminated pods contribute a start time.
func inspectPodHealth(pod k8sPod) podHealth {
	switch pod.Status.Phase {
	case "Succeeded":
		return podHealth{}
	case "Failed":
		return podHealth{failed: true}
	}
	h := podHealth{pending: pod.Status.Phase == "Pending", active: true}
	h.crashloop = checkContainerCrashloop(pod.Status.ContainerStatuses) || checkContainerCrashloop(pod.Status.InitContainerStatuses)
	if pod.Status.StartTime != nil && !pod.Status.StartTime.IsZero() {
		h.startTime = *pod.Status.StartTime
	}
	return h
}

func matchPodToDeployment(pod k8sPod, depNames map[string]struct{}) string {
	for _, labelKey := range []string{"app.kubernetes.io/name", "app", "aerial.service"} {
		if name, ok := pod.Metadata.Labels[labelKey]; ok {
			if _, exists := depNames[name]; exists {
				return name
			}
		}
	}
	if _, exists := depNames[pod.Metadata.Name]; exists {
		return pod.Metadata.Name
	}
	var bestMatch string
	for depName := range depNames {
		if strings.HasPrefix(pod.Metadata.Name, depName+"-") {
			if len(depName) > len(bestMatch) {
				bestMatch = depName
			}
		}
	}
	return bestMatch
}

func indexPodsByDeployment(pods []k8sPod, depNames map[string]struct{}) map[string][]k8sPod {
	res := make(map[string][]k8sPod, len(depNames))
	for _, pod := range pods {
		if depName := matchPodToDeployment(pod, depNames); depName != "" {
			res[depName] = append(res[depName], pod)
		}
	}
	return res
}

// isDeploymentRolloutUnfinished reports whether the Deployment controller has not
// yet observed the latest spec or still runs pods from an older ReplicaSet.
func isDeploymentRolloutUnfinished(dep k8sDeployment, desired int32) bool {
	return dep.Status.UpdatedReplicas < desired ||
		dep.Status.Replicas > dep.Status.UpdatedReplicas ||
		dep.Status.ObservedGeneration < dep.Metadata.Generation
}

// deploymentImage picks the image representing a Deployment: the container named like
// the Deployment, else the first container whose tag is a commit SHA.
func deploymentImage(dep k8sDeployment) string {
	containers := dep.Spec.Template.Spec.Containers
	for _, c := range containers {
		if c.Name == dep.Metadata.Name && c.Image != "" {
			return c.Image
		}
	}
	for _, c := range containers {
		if imageCommitSHA(c.Image) != "" {
			return c.Image
		}
	}
	return ""
}

func evaluateDeploymentStatus(dep k8sDeployment, pods []k8sPod, now time.Time) (string, int64) {
	hasCrashloop := false
	hasPending := false
	hasFailed := false
	hasActive := false
	var earliestStartTime time.Time

	for _, pod := range pods {
		h := inspectPodHealth(pod)
		hasCrashloop = hasCrashloop || h.crashloop
		hasPending = hasPending || h.pending
		hasFailed = hasFailed || h.failed
		hasActive = hasActive || h.active
		st := h.startTime
		if !st.IsZero() && (earliestStartTime.IsZero() || st.Before(earliestStartTime)) {
			earliestStartTime = st
		}
	}

	replicas := int32(1)
	if dep.Spec.Replicas != nil {
		replicas = *dep.Spec.Replicas
	}
	readyReplicas := dep.Status.ReadyReplicas
	rolloutUnfinished := replicas > 0 && isDeploymentRolloutUnfinished(dep, replicas)

	var uptimeSec int64
	if !earliestStartTime.IsZero() {
		uptimeSec = max(int64(now.Sub(earliestStartTime).Seconds()), 0)
	} else if !dep.Metadata.CreationTimestamp.IsZero() {
		uptimeSec = max(int64(now.Sub(dep.Metadata.CreationTimestamp).Seconds()), 0)
	}

	return classifyDeployment(hasCrashloop, hasPending, hasFailed && !hasActive, readyReplicas, replicas, rolloutUnfinished), uptimeSec
}

func classifyDeployment(crashloop, pending, failed bool, ready, replicas int32, rolloutUnfinished bool) string {
	switch {
	case crashloop:
		return healthUnhealthy
	case ready >= replicas && replicas > 0 && !rolloutUnfinished:
		return healthHealthy
	case ready == 0 && !pending && failed:
		return healthUnhealthy
	case pending || ready < replicas || rolloutUnfinished:
		return healthStarting
	default:
		return healthUnhealthy
	}
}

// ParseK8sClusterState parses Kubernetes DeploymentList and PodList JSON into unified ServiceStatus items.
func ParseK8sClusterState(deploymentsData, podsData []byte, now time.Time) ([]ServiceStatus, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if len(deploymentsData) == 0 {
		return nil, oops.In(errDomain).Errorf("empty deployments data")
	}
	var depList k8sDeploymentList
	if err := json.Unmarshal(deploymentsData, &depList); err != nil {
		return nil, oops.In(errDomain).Wrapf(err, "failed to parse k8s deployments")
	}

	var podList k8sPodList
	if len(podsData) > 0 {
		if err := json.Unmarshal(podsData, &podList); err != nil {
			return nil, oops.In(errDomain).Wrapf(err, "failed to parse k8s pods")
		}
	}

	depNames := make(map[string]struct{}, len(depList.Items))
	for _, dep := range depList.Items {
		if dep.Metadata.Name != "" {
			depNames[dep.Metadata.Name] = struct{}{}
		}
	}

	podsByDep := indexPodsByDeployment(podList.Items, depNames)

	services := make([]ServiceStatus, 0, len(depList.Items))
	for _, dep := range depList.Items {
		name := dep.Metadata.Name
		if name == "" {
			continue
		}
		status, uptimeSec := evaluateDeploymentStatus(dep, podsByDep[name], now)
		image := deploymentImage(dep)
		commit := imageCommitSHA(image)
		if dep.Spec.Replicas != nil && *dep.Spec.Replicas == 0 {
			// Scaled-to-zero Deployments run nothing, so rollout tracking ignores them.
			commit = ""
		}
		services = append(services, ServiceStatus{
			Name:          name,
			Status:        status,
			UptimeSeconds: uptimeSec,
			LastCheckTime: now,
			Commit:        commit,
			Image:         image,
		})
	}

	sort.Slice(services, func(i, j int) bool {
		return services[i].Name < services[j].Name
	})

	return services, nil
}

func fetchK8sJSON(ctx context.Context, targetURL, bearerToken, desc string) ([]byte, error) {
	data, err := k8sclient.DoJSON(ctx, k8sHTTPClient, http.MethodGet, targetURL, "", bearerToken, nil, 16<<20)
	if err != nil {
		if st, ok := errors.AsType[*k8sclient.APIStatusError](err); ok {
			return nil, oops.In(errDomain).Errorf("%s returned HTTP %d", desc, st.StatusCode)
		}
		return nil, err
	}
	return data, nil
}

const (
	defaultK8sCacheTTL     = 10 * time.Second
	defaultK8sWarmInterval = 4 * time.Second
)

type k8sCacheEntry struct {
	services  []ServiceStatus
	fetchedAt time.Time
}

type k8sInFlightCall struct {
	done     chan struct{}
	services []ServiceStatus
	err      error
}

type k8sClusterStateCache struct {
	mu       sync.Mutex
	entries  map[string]k8sCacheEntry
	inFlight map[string]*k8sInFlightCall
	ttl      time.Duration
	now      func() time.Time
}

func newK8sClusterStateCache(nowFn func() time.Time) *k8sClusterStateCache {
	if nowFn == nil {
		nowFn = func() time.Time { return time.Now().UTC() }
	}
	return &k8sClusterStateCache{
		entries:  make(map[string]k8sCacheEntry),
		inFlight: make(map[string]*k8sInFlightCall),
		ttl:      defaultK8sCacheTTL,
		now:      nowFn,
	}
}

func (c *k8sClusterStateCache) reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.entries)
	clear(c.inFlight)
}

func (c *k8sClusterStateCache) getOrFetch(ctx context.Context, key string, fetch func(context.Context) ([]ServiceStatus, error)) ([]ServiceStatus, error) {
	return c.fetch(ctx, key, false, fetch)
}

func (c *k8sClusterStateCache) fetch(ctx context.Context, key string, force bool, fetch func(context.Context) ([]ServiceStatus, error)) ([]ServiceStatus, error) {
	c.mu.Lock()
	now := c.now()
	if !force {
		if entry, ok := c.entries[key]; ok && now.Sub(entry.fetchedAt) < c.ttl {
			out := slices.Clone(entry.services)
			c.mu.Unlock()
			return out, nil
		}
	}
	if call, ok := c.inFlight[key]; ok {
		c.mu.Unlock()
		select {
		case <-call.done:
			if call.err != nil {
				return nil, call.err
			}
			return slices.Clone(call.services), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &k8sInFlightCall{done: make(chan struct{})}
	c.inFlight[key] = call
	c.mu.Unlock()

	var (
		services  []ServiceStatus
		err       error
		completed bool
	)
	defer func() {
		if !completed {
			err = oops.In(errDomain).Errorf("k8s cluster state fetch aborted")
		}
		call.services = services
		call.err = err
		c.mu.Lock()
		if completed && err == nil {
			c.entries[key] = k8sCacheEntry{
				services:  slices.Clone(services),
				fetchedAt: c.now(),
			}
		}
		if c.inFlight[key] == call {
			delete(c.inFlight, key)
		}
		c.mu.Unlock()
		close(call.done)
	}()

	services, err = fetch(ctx)
	completed = true
	if err != nil {
		return nil, err
	}
	return slices.Clone(services), nil
}

// StartWarmer performs an immediate warm fetch and then refreshes key on interval
// until ctx is canceled, returning a channel closed when the warmer goroutine exits.
// Failed warm fetches are logged and leave any previously cached entry intact.
func (c *k8sClusterStateCache) StartWarmer(ctx context.Context, kubeAPIServer string, interval time.Duration, fetch func(context.Context) ([]ServiceStatus, error)) (done <-chan struct{}) {
	ch := make(chan struct{})
	cleanServer := strings.TrimRight(strings.TrimSpace(kubeAPIServer), "/")
	if cleanServer == "" || fetch == nil || ctx.Err() != nil {
		close(ch)
		return ch
	}
	if interval <= 0 {
		interval = defaultK8sWarmInterval
	}

	go func() {
		defer close(ch)

		warm := func() {
			if _, err := c.fetch(ctx, cleanServer, true, fetch); err != nil {
				if ctx.Err() == nil {
					slog.WarnContext(ctx, "[Console] background K8s cluster state warm failed", "kube_api_server", cleanServer, "error", err)
				}
			}
		}

		warm()
		if ctx.Err() != nil {
			return
		}

		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				warm()
			}
		}
	}()

	return ch
}

var k8sStateCache = newK8sClusterStateCache(nil)

func startK8sStateWarmer(ctx context.Context, kubeAPIServer string, interval time.Duration) <-chan struct{} {
	cleanServer := strings.TrimRight(strings.TrimSpace(kubeAPIServer), "/")
	return k8sStateCache.StartWarmer(ctx, cleanServer, interval, func(fetchCtx context.Context) ([]ServiceStatus, error) {
		return fetchK8sClusterStateUncached(fetchCtx, cleanServer)
	})
}

func fetchK8sClusterState(ctx context.Context, kubeAPIServer string) ([]ServiceStatus, error) {
	cleanServer := strings.TrimRight(strings.TrimSpace(kubeAPIServer), "/")
	if cleanServer == "" {
		return nil, oops.In(errDomain).Errorf("empty kubernetes API server address")
	}

	return k8sStateCache.getOrFetch(ctx, cleanServer, func(fetchCtx context.Context) ([]ServiceStatus, error) {
		return fetchK8sClusterStateUncached(fetchCtx, cleanServer)
	})
}

func fetchK8sClusterStateUncached(ctx context.Context, cleanServer string) ([]ServiceStatus, error) {
	reqCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	var bearerToken string
	if k8sTokenSource != nil {
		if tok, err := k8sTokenSource.Token(); err == nil {
			bearerToken = tok
		}
	}

	var (
		depsData, podsData []byte
		depsErr, podsErr   error
		wg                 sync.WaitGroup
	)
	wg.Go(func() {
		depsData, depsErr = fetchK8sJSON(reqCtx, cleanServer+"/apis/apps/v1/namespaces/default/deployments", bearerToken, "k8s deployments")
	})
	wg.Go(func() {
		podsData, podsErr = fetchK8sJSON(reqCtx, cleanServer+"/api/v1/namespaces/default/pods", bearerToken, "k8s pods")
	})
	wg.Wait()

	if depsErr != nil {
		return nil, depsErr
	}
	if podsErr != nil {
		return nil, podsErr
	}

	return ParseK8sClusterState(depsData, podsData, time.Now().UTC())
}
