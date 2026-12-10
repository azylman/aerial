package prstate

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/azylman/aerial/pkg/prwire"
)

const (
	rolloutChangeSkew      = 30 * time.Second
	reloaderRestartTimeout = 5 * time.Minute

	reloaderAutoAnnotation          = "reloader.stakater.com/auto"
	reloaderConfigMapAutoAnnotation = "configmap.reloader.stakater.com/auto"
	reloaderConfigMapAnnotation     = "configmap.reloader.stakater.com/reload"
)

// KustomizationActionKind represents the action to take for an observed Kustomization.
type KustomizationActionKind int

const (
	KustomizationWait KustomizationActionKind = iota
	KustomizationMarkDeployed
	KustomizationFail
	KustomizationRepatch
)

// KustomizationAction is what a PR rollout must do about one observed Kustomization.
type KustomizationAction struct {
	Kind   KustomizationActionKind
	Reason string
}

// KustomizationRequestHandled reports whether Flux has handled a reconcile request recorded as
// requestedAt: lastHandledReconcileAt at or after it means handled.
func KustomizationRequestHandled(requestedAt, lastHandledReconcileAt string) bool {
	requested, rErr := time.Parse(time.RFC3339Nano, requestedAt)
	handled, hErr := time.Parse(time.RFC3339Nano, lastHandledReconcileAt)
	if rErr != nil || hErr != nil {
		return requestedAt == lastHandledReconcileAt
	}
	return !handled.Before(requested)
}

// KustomizationReady classifies the Ready condition: ready on True; failed on False with a terminal reason.
func KustomizationReady(conditions []FluxCondition) (ready, failed bool, reason string) {
	i := slices.IndexFunc(conditions, func(c FluxCondition) bool { return c.Type == "Ready" })
	if i == -1 {
		return false, false, ""
	}
	c := conditions[i]
	reason = c.Reason
	if c.Message != "" {
		reason = cmp.Or(c.Reason, "Ready=False") + ": " + c.Message
	}
	if c.Status == "True" {
		return true, false, reason
	}
	if c.Status != "False" || c.Reason == "Progressing" || c.Reason == "DependencyNotReady" {
		return false, false, reason
	}
	return false, true, reason
}

// EvaluateKustomizationRequestAction decides how an observation affects a recorded reconcile request.
func EvaluateKustomizationRequestAction(recorded prwire.KustomizationRequest, obs KustomizationObservation) KustomizationAction {
	if !KustomizationRequestHandled(recorded.RequestedAt, obs.LastHandledReconcileAt) {
		if obs.Suspended {
			return KustomizationAction{Kind: KustomizationFail, Reason: "Kustomization suspended"}
		}
		if KustomizationRequestHandled(recorded.RequestedAt, obs.RequestedAt) {
			return KustomizationAction{Kind: KustomizationWait}
		}
		return KustomizationAction{Kind: KustomizationRepatch}
	}
	ready, failed, reason := KustomizationReady(obs.Conditions)
	if ready {
		return KustomizationAction{Kind: KustomizationMarkDeployed}
	}
	if failed {
		return KustomizationAction{Kind: KustomizationFail, Reason: reason}
	}
	return KustomizationAction{Kind: KustomizationWait}
}

// CleanRevisionSHA extracts the commit SHA from a Flux revision metadata string.
func CleanRevisionSHA(raw string) string {
	raw = strings.TrimSpace(raw)
	if idx := strings.Index(raw, "@sha1:"); idx != -1 {
		return strings.TrimSpace(raw[idx+len("@sha1:"):])
	}
	if idx := strings.Index(raw, "@"); idx != -1 {
		return strings.TrimSpace(raw[idx+1:])
	}
	if idx := strings.Index(raw, ":"); idx != -1 {
		return strings.TrimSpace(raw[idx+1:])
	}
	return raw
}

// NewKustomizationRequests builds the reconcile request recorded for each ref, all requested at now.
func NewKustomizationRequests(refs []FluxKustomizationRef, now time.Time) map[string]prwire.KustomizationRequest {
	requestedAt := now.Format(time.RFC3339Nano)
	requests := make(map[string]prwire.KustomizationRequest, len(refs))
	for _, ref := range refs {
		requests[ref.Name] = prwire.KustomizationRequest{Namespace: ref.Namespace, RequestedAt: requestedAt}
	}
	return requests
}

// ImageTag returns the tag of an image reference, ignoring any digest and registry port; "" when untagged.
func ImageTag(image string) string {
	ref, _, _ := strings.Cut(strings.TrimSpace(image), "@")
	name := ref[strings.LastIndex(ref, "/")+1:]
	_, tag, _ := strings.CutLast(name, ":")
	return tag
}

// WorkloadString formats a workload's kind and namespaced name.
func WorkloadString(w WorkloadRollout) string {
	return w.Kind + " " + w.Namespace + "/" + w.Name
}

// ReloadsOn reports whether Reloader restarts w when ConfigMap name changes.
func ReloadsOn(w WorkloadRollout, name string) bool {
	auto := w.Annotations[reloaderAutoAnnotation] == "true" || w.Annotations[reloaderConfigMapAutoAnnotation] == "true"
	if auto && slices.Contains(w.ConfigMapRefs, name) {
		return true
	}
	for listed := range strings.SplitSeq(w.Annotations[reloaderConfigMapAnnotation], ",") {
		if strings.TrimSpace(listed) == name {
			return true
		}
	}
	return false
}

// LinkManagedWorkloads correlates RestateCluster workloads with their managed StatefulSet children.
func LinkManagedWorkloads(workloads []WorkloadRollout) {
	for i := range workloads {
		if workloads[i].Kind != kindRestateCluster {
			continue
		}
		workloads[i].ManagedWorkloads = nil
		targetNS := cmp.Or(workloads[i].Namespace, workloads[i].Name)
		for _, other := range workloads {
			if other.Kind == kindStatefulSet && other.Namespace == targetNS && (other.Name == workloads[i].Name || other.Name == "restate") {
				workloads[i].ManagedWorkloads = append(workloads[i].ManagedWorkloads, other)
			}
		}
	}
}

var imageServicePrefixes = []string{"aerial-sidecar-", "aerial-", "mirrormere-"}

// ImageServiceCandidates extracts candidate service names from an image reference.
func ImageServiceCandidates(image string) []string {
	base := prwire.ExtractImageWorkloadName(image)
	if base == "" {
		return nil
	}
	candidates := []string{base}
	for _, prefix := range imageServicePrefixes {
		if stripped, ok := strings.CutPrefix(base, prefix); ok && stripped != "" {
			if !slices.Contains(candidates, stripped) {
				candidates = append(candidates, stripped)
			}
			break
		}
	}
	return candidates
}

func checkStringMapMatch(label string, want, got map[string]string, wStr string) (bool, string) {
	for k, v := range want {
		if got[k] != v {
			return false, fmt.Sprintf("managed %s %s %s=%q does not match cluster %q", wStr, label, k, got[k], v)
		}
	}
	return true, ""
}

// ManagedWorkloadMatchesClusterSpec checks whether a managed workload matches the cluster spec.
func ManagedWorkloadMatchesClusterSpec(w, m WorkloadRollout) (bool, string) {
	mStr := WorkloadString(m)
	if len(w.Images) > 0 && !slices.Contains(m.Images, w.Images[0]) {
		return false, fmt.Sprintf("managed %s images %v do not match cluster image %s", mStr, m.Images, w.Images[0])
	}
	if m.Replicas != w.Replicas {
		return false, fmt.Sprintf("managed %s replicas %d do not match cluster replicas %d", mStr, m.Replicas, w.Replicas)
	}
	if ok, reason := checkStringMapMatch("env", w.Env, m.Env, mStr); !ok {
		return false, reason
	}
	if ok, reason := checkStringMapMatch("resource limit", w.Resources.Limits, m.Resources.Limits, mStr); !ok {
		return false, reason
	}
	return checkStringMapMatch("resource request", w.Resources.Requests, m.Resources.Requests, mStr)
}

// RestateClusterRolloutComplete reports whether a RestateCluster and its managed workloads are rolled out.
func RestateClusterRolloutComplete(w WorkloadRollout) (done, failed bool, reason string) {
	if w.Replicas != 0 && !w.ReadyConditionTrue {
		return false, false, "ready=false"
	}
	if len(w.ManagedWorkloads) == 0 {
		return false, false, "waiting for managed statefulset"
	}
	for _, m := range w.ManagedWorkloads {
		if w.Replicas == 0 && m.Kind != kindStatefulSet {
			return false, false, "waiting for managed statefulset"
		}
		if ok, mismatch := ManagedWorkloadMatchesClusterSpec(w, m); !ok {
			return false, false, mismatch
		}
		if mDone, mFailed, mReason := WorkloadRolloutComplete(m); mFailed || !mDone {
			return false, mFailed, fmt.Sprintf("managed %s: %s", WorkloadString(m), mReason)
		}
	}
	return true, false, ""
}

func terminatingWorkloadReason(w WorkloadRollout) string {
	ts := strings.TrimSpace(w.DeletionTimestamp)
	if len(w.Finalizers) > 0 {
		return fmt.Sprintf("terminating since %s (blocked by finalizers %v; generation %d not observed)", ts, w.Finalizers, w.Generation)
	}
	return fmt.Sprintf("terminating since %s (generation %d not observed)", ts, w.Generation)
}

func deploymentRolloutComplete(w WorkloadRollout) (done, failed bool, reason string) {
	if w.ProgressDeadlineExceeded {
		return false, true, "progress deadline exceeded"
	}
	if w.UpdatedReplicas == w.Replicas && w.AvailableReplicas == w.Replicas && w.StatusReplicas == w.Replicas {
		return true, false, ""
	}
	return false, false, fmt.Sprintf("%d/%d updated, %d/%d available, %d total", w.UpdatedReplicas, w.Replicas, w.AvailableReplicas, w.Replicas, w.StatusReplicas)
}

func workloadKindStatus(w WorkloadRollout) (done, failed bool, reason string) {
	switch w.Kind {
	case "Deployment":
		return deploymentRolloutComplete(w)
	case kindStatefulSet:
		if w.UpdateRevision == w.CurrentRevision && w.AvailableReplicas == w.Replicas {
			return true, false, ""
		}
		return false, false, fmt.Sprintf("revision %s of %s, %d/%d available", w.CurrentRevision, w.UpdateRevision, w.AvailableReplicas, w.Replicas)
	case "DaemonSet":
		if w.UpdatedNumberScheduled == w.DesiredNumberScheduled && w.NumberAvailable == w.DesiredNumberScheduled {
			return true, false, ""
		}
		return false, false, fmt.Sprintf("%d/%d updated, %d/%d available", w.UpdatedNumberScheduled, w.DesiredNumberScheduled, w.NumberAvailable, w.DesiredNumberScheduled)
	case kindRestateDeployment:
		if w.ReadyConditionTrue && w.ReadyReplicas == w.Replicas && w.AvailableReplicas == w.Replicas && w.DeploymentID != "" {
			return true, false, ""
		}
		return false, false, fmt.Sprintf("%d/%d ready, %d/%d available, deploymentId=%s, ready=%t", w.ReadyReplicas, w.Replicas, w.AvailableReplicas, w.Replicas, w.DeploymentID, w.ReadyConditionTrue)
	case kindRestateCluster:
		return RestateClusterRolloutComplete(w)
	default:
		return false, false, "unsupported workload kind"
	}
}

// WorkloadRolloutComplete reports whether the workload controller has observed its latest spec and
// every desired pod runs the current template and is available.
func WorkloadRolloutComplete(w WorkloadRollout) (done, failed bool, reason string) {
	if w.Kind != kindRestateCluster && w.ObservedGeneration < w.Generation {
		if strings.TrimSpace(w.DeletionTimestamp) != "" {
			return false, true, terminatingWorkloadReason(w)
		}
		return false, false, fmt.Sprintf("generation %d not yet observed", w.Generation)
	}
	return workloadKindStatus(w)
}

// PRRolloutInput is everything one Kustomization contributes to a PR's deployed decision.
type PRRolloutInput struct {
	Workloads       []WorkloadRollout
	ConfigMaps      []ConfigMapChange
	CommitSHA       string
	IncludedCommits []string
	ExpectedJobs    []string
	Since, Now      time.Time
}

func matchesExpectedJob(name string, expectedJobs []string) bool {
	name = strings.TrimSpace(name)
	if name == "" {
		return false
	}
	for _, j := range expectedJobs {
		if tj := strings.TrimSpace(j); tj != "" && strings.EqualFold(name, tj) {
			return true
		}
	}
	return false
}

// WorkloadMatchesJobs reports whether w corresponds to any job in expectedJobs.
func WorkloadMatchesJobs(w WorkloadRollout, expectedJobs []string) bool {
	if len(expectedJobs) == 0 {
		return true
	}
	hasCandidates := false
	for _, img := range w.Images {
		for _, cand := range ImageServiceCandidates(img) {
			if strings.TrimSpace(cand) == "" {
				continue
			}
			hasCandidates = true
			if matchesExpectedJob(cand, expectedJobs) {
				return true
			}
		}
	}
	if !hasCandidates && matchesExpectedJob(w.Name, expectedJobs) {
		return true
	}
	return slices.ContainsFunc(w.ManagedWorkloads, func(m WorkloadRollout) bool {
		return WorkloadMatchesJobs(m, expectedJobs)
	})
}

func imageMatchesExpectedJobs(img, wName string, expectedJobs []string) bool {
	cands := ImageServiceCandidates(img)
	if len(cands) == 0 {
		return matchesExpectedJob(wName, expectedJobs)
	}
	return slices.ContainsFunc(cands, func(cand string) bool {
		return matchesExpectedJob(cand, expectedJobs)
	})
}

func appendCandidateTags(tags []string, seen map[string]bool, images, names []string, commitSHA string, expectedJobs []string) []string {
	for _, img := range images {
		matched := slices.ContainsFunc(names, func(name string) bool {
			return imageMatchesExpectedJobs(img, name, expectedJobs)
		})
		if !matched {
			continue
		}
		tag := ImageTag(img)
		if tag == "" || tag == commitSHA || strings.EqualFold(tag, "latest") || seen[tag] {
			continue
		}
		seen[tag] = true
		tags = append(tags, tag)
	}
	return tags
}

func collectWorkloadDescendantTags(w WorkloadRollout, tags []string, seen map[string]bool, commitSHA string, expectedJobs []string) []string {
	tags = appendCandidateTags(tags, seen, w.Images, []string{w.Name}, commitSHA, expectedJobs)
	for _, m := range w.ManagedWorkloads {
		if strings.TrimSpace(m.DeletionTimestamp) == "" {
			tags = appendCandidateTags(tags, seen, m.Images, []string{m.Name, w.Name}, commitSHA, expectedJobs)
		}
	}
	return tags
}

// CandidateDescendantTags returns candidate descendant image tags found on workloads matching expectedJobs.
func CandidateDescendantTags(workloads []WorkloadRollout, commitSHA string, expectedJobs []string) []string {
	if commitSHA == "" || len(expectedJobs) == 0 {
		return nil
	}
	LinkManagedWorkloads(workloads)
	seen := make(map[string]bool)
	var tags []string
	for _, w := range workloads {
		if strings.TrimSpace(w.DeletionTimestamp) == "" && WorkloadMatchesJobs(w, expectedJobs) {
			tags = collectWorkloadDescendantTags(w, tags, seen, commitSHA, expectedJobs)
		}
	}
	return tags
}

func checkReloaderRestart(w WorkloadRollout, configMaps []ConfigMapChange, changed func(time.Time) bool, now time.Time) (gated bool, awaiting []string, failReason string) {
	wStr := WorkloadString(w)
	for _, cm := range configMaps {
		if cm.Namespace != w.Namespace || !changed(cm.ChangedAt) || !ReloadsOn(w, cm.Name) {
			continue
		}
		gated = true
		if !w.ChangedAt.Before(cm.ChangedAt) {
			continue
		}
		if now.Sub(cm.ChangedAt) > reloaderRestartTimeout {
			return true, nil, fmt.Sprintf("%s: not restarted by Reloader within %s of ConfigMap %s/%s changing", wStr, reloaderRestartTimeout, cm.Namespace, cm.Name)
		}
		awaiting = append(awaiting, cm.Namespace+"/"+cm.Name)
	}
	return gated, awaiting, ""
}

func evaluateSingleWorkloadRollout(w WorkloadRollout, in PRRolloutInput, changed func(time.Time) bool) (pendingMsg, failMsg string) {
	wStr := WorkloadString(w)
	imageMatched := in.CommitSHA != "" && len(commitMatchingImages(w.Images, in.CommitSHA, in.IncludedCommits)) > 0
	cmGated, awaitingRestart, cmFail := checkReloaderRestart(w, in.ConfigMaps, changed, in.Now)
	if cmFail != "" {
		return "", cmFail
	}
	if !changed(w.ChangedAt) && !imageMatched && !cmGated {
		if len(in.ExpectedJobs) > 0 && strings.TrimSpace(w.DeletionTimestamp) == "" && in.CommitSHA != "" {
			return wStr + " (awaiting image tag " + in.CommitSHA + ")", ""
		}
		return "", ""
	}
	if len(awaitingRestart) > 0 {
		return wStr + " (awaiting Reloader restart for ConfigMap " + strings.Join(awaitingRestart, ", ") + ")", ""
	}
	wDone, wFailed, wReason := WorkloadRolloutComplete(w)
	if wFailed {
		return "", wStr + ": " + wReason
	}
	if !wDone {
		return wStr + " (" + wReason + ")", ""
	}
	return "", ""
}

// EvaluatePRRolloutStatus gates a PR deploy on every workload its change reached.
func EvaluatePRRolloutStatus(in PRRolloutInput) (done, failed bool, reason string) {
	LinkManagedWorkloads(in.Workloads)
	cutoff := in.Since.Add(-rolloutChangeSkew)
	changed := func(at time.Time) bool { return !at.IsZero() && !at.Before(cutoff) }
	var pending []string
	for _, w := range in.Workloads {
		if len(in.ExpectedJobs) > 0 && !WorkloadMatchesJobs(w, in.ExpectedJobs) {
			continue
		}
		pendingMsg, failMsg := evaluateSingleWorkloadRollout(w, in, changed)
		if failMsg != "" {
			return false, true, failMsg
		}
		if pendingMsg != "" {
			pending = append(pending, pendingMsg)
		}
	}
	if len(pending) > 0 {
		return false, false, strings.Join(pending, "; ")
	}
	return true, false, ""
}

func workloadAwaitingConfigMapRestart(w WorkloadRollout, configMaps []ConfigMapChange, changed func(time.Time) bool) bool {
	return slices.ContainsFunc(configMaps, func(cm ConfigMapChange) bool {
		return cm.Namespace == w.Namespace && changed(cm.ChangedAt) && ReloadsOn(w, cm.Name) && w.ChangedAt.Before(cm.ChangedAt)
	})
}

func commitMatchingImages(images []string, commitSHA string, includedCommits []string) []string {
	var matching []string
	for _, img := range images {
		tag := ImageTag(img)
		if tag != "" && (tag == commitSHA || slices.Contains(includedCommits, tag)) {
			matching = append(matching, img)
		}
	}
	return matching
}

// ReadyForCommitServices identifies candidate service names whose commit-matching workloads have finished rolling out.
func ReadyForCommitServices(in PRRolloutInput) []string {
	if in.CommitSHA == "" || len(in.Workloads) == 0 {
		return nil
	}
	LinkManagedWorkloads(in.Workloads)
	cutoff := in.Since.Add(-rolloutChangeSkew)
	changed := func(at time.Time) bool { return !at.IsZero() && !at.Before(cutoff) }
	var seen []string
	seenMap := make(map[string]bool)
	unready := make(map[string]bool)
	for _, w := range in.Workloads {
		if strings.TrimSpace(w.DeletionTimestamp) != "" || (len(in.ExpectedJobs) > 0 && !WorkloadMatchesJobs(w, in.ExpectedJobs)) {
			continue
		}
		commitImages := commitMatchingImages(w.Images, in.CommitSHA, in.IncludedCommits)
		if len(commitImages) == 0 {
			continue
		}
		wDone, wFailed, _ := WorkloadRolloutComplete(w)
		wReady := wDone && !wFailed && !workloadAwaitingConfigMapRestart(w, in.ConfigMaps, changed)
		for _, img := range commitImages {
			for _, cand := range ImageServiceCandidates(img) {
				if !seenMap[cand] {
					seenMap[cand] = true
					seen = append(seen, cand)
				}
				if !wReady {
					unready[cand] = true
				}
			}
		}
	}
	var ready []string
	for _, cand := range seen {
		if !unready[cand] {
			ready = append(ready, cand)
		}
	}
	return ready
}
