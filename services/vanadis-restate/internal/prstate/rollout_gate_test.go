package prstate

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/azylman/aerial/pkg/prwire"
)

func TestCleanRevisionSHA(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "branch with sha1", raw: "main@sha1:abcdef1234", want: "abcdef1234"},
		{name: "sha1 prefix", raw: "sha1:abcdef1234", want: "abcdef1234"},
		{name: "branch at sha", raw: "main@abcdef1234", want: "abcdef1234"},
		{name: "tag prefix", raw: "tag:v1.0.0", want: "v1.0.0"},
		{name: "bare sha", raw: "  abcdef1234  ", want: "abcdef1234"},
		{name: "empty", raw: "", want: ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, tc.want, CleanRevisionSHA(tc.raw))
		})
	}
}

func TestNewKustomizationRequests(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 4, 10, 12, 0, 0, 123456789, time.UTC)
	refs := []FluxKustomizationRef{
		{Namespace: "flux-system", Name: "aerial"},
		{Namespace: "flux-system", Name: "aerial-config"},
	}
	got := NewKustomizationRequests(refs, now)
	require.Len(t, got, 2)
	assert.Equal(t, prwire.KustomizationRequest{Namespace: "flux-system", RequestedAt: now.Format(time.RFC3339Nano)}, got["aerial"])
	assert.Equal(t, prwire.KustomizationRequest{Namespace: "flux-system", RequestedAt: now.Format(time.RFC3339Nano)}, got["aerial-config"])
}

func TestEvaluateKustomizationRequestAction(t *testing.T) {
	t.Parallel()
	t0 := "2026-04-10T12:00:00Z"
	t1 := "2026-04-10T12:00:05Z"
	tBefore := "2026-04-10T11:59:55Z"

	tests := []struct {
		name     string
		recorded prwire.KustomizationRequest
		obs      KustomizationObservation
		wantKind KustomizationActionKind
		wantSub  string
	}{
		{
			name:     "handled and ready marks deployed",
			recorded: prwire.KustomizationRequest{RequestedAt: t0},
			obs: KustomizationObservation{
				LastHandledReconcileAt: t1,
				Conditions:             []FluxCondition{{Type: "Ready", Status: "True", Reason: "ReconciliationSucceeded"}},
			},
			wantKind: KustomizationMarkDeployed,
		},
		{
			name:     "handled and terminal false fails",
			recorded: prwire.KustomizationRequest{RequestedAt: t0},
			obs: KustomizationObservation{
				LastHandledReconcileAt: t0,
				Conditions:             []FluxCondition{{Type: "Ready", Status: "False", Reason: "ValidationFailed", Message: "bad yaml"}},
			},
			wantKind: KustomizationFail,
			wantSub:  "ValidationFailed: bad yaml",
		},
		{
			name:     "handled and progressing waits",
			recorded: prwire.KustomizationRequest{RequestedAt: t0},
			obs: KustomizationObservation{
				LastHandledReconcileAt: t0,
				Conditions:             []FluxCondition{{Type: "Ready", Status: "False", Reason: "Progressing"}},
			},
			wantKind: KustomizationWait,
		},
		{
			name:     "unhandled and suspended fails",
			recorded: prwire.KustomizationRequest{RequestedAt: t0},
			obs: KustomizationObservation{
				LastHandledReconcileAt: tBefore,
				Suspended:              true,
			},
			wantKind: KustomizationFail,
			wantSub:  "Kustomization suspended",
		},
		{
			name:     "unhandled with annotation intact waits",
			recorded: prwire.KustomizationRequest{RequestedAt: t0},
			obs: KustomizationObservation{
				LastHandledReconcileAt: tBefore,
				RequestedAt:            t0,
			},
			wantKind: KustomizationWait,
		},
		{
			name:     "unhandled with lost annotation repatches",
			recorded: prwire.KustomizationRequest{RequestedAt: t0},
			obs: KustomizationObservation{
				LastHandledReconcileAt: tBefore,
				RequestedAt:            tBefore,
			},
			wantKind: KustomizationRepatch,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := EvaluateKustomizationRequestAction(tc.recorded, tc.obs)
			assert.Equal(t, tc.wantKind, got.Kind)
			if tc.wantSub != "" {
				assert.Contains(t, got.Reason, tc.wantSub)
			}
		})
	}
}

func TestEvaluatePRRolloutStatus(t *testing.T) {
	t.Parallel()
	since := time.Date(2026, 4, 10, 12, 0, 0, 0, time.UTC)
	now := since.Add(time.Minute)

	tests := []struct {
		name       string
		in         PRRolloutInput
		wantDone   bool
		wantFailed bool
		wantSub    string
	}{
		{
			name: "deployment rolled out with matching image",
			in: PRRolloutInput{
				CommitSHA:    "sha1",
				ExpectedJobs: []string{"eri"},
				Since:        since,
				Now:          now,
				Workloads: []WorkloadRollout{{
					Kind:               "Deployment",
					Namespace:          "default",
					Name:               "eri",
					Images:             []string{"ghcr.io/azylman/aerial-eri:sha1"},
					Generation:         2,
					ObservedGeneration: 2,
					Replicas:           1,
					UpdatedReplicas:    1,
					AvailableReplicas:  1,
					StatusReplicas:     1,
				}},
			},
			wantDone: true,
		},
		{
			name: "deployment awaiting image tag",
			in: PRRolloutInput{
				CommitSHA:    "sha2",
				ExpectedJobs: []string{"eri"},
				Since:        since,
				Now:          now,
				Workloads: []WorkloadRollout{{
					Kind:               "Deployment",
					Namespace:          "default",
					Name:               "eri",
					Images:             []string{"ghcr.io/azylman/aerial-eri:sha1"},
					Generation:         2,
					ObservedGeneration: 2,
					Replicas:           1,
					UpdatedReplicas:    1,
					AvailableReplicas:  1,
					StatusReplicas:     1,
				}},
			},
			wantDone: false,
			wantSub:  "awaiting image tag sha2",
		},
		{
			name: "deployment progress deadline exceeded fails",
			in: PRRolloutInput{
				CommitSHA:    "sha1",
				ExpectedJobs: []string{"eri"},
				Since:        since,
				Now:          now,
				Workloads: []WorkloadRollout{{
					Kind:                     "Deployment",
					Namespace:                "default",
					Name:                     "eri",
					Images:                   []string{"ghcr.io/azylman/aerial-eri:sha1"},
					Generation:               2,
					ObservedGeneration:       2,
					Replicas:                 1,
					ProgressDeadlineExceeded: true,
				}},
			},
			wantFailed: true,
			wantSub:    "progress deadline exceeded",
		},
		{
			name: "reloader timeout fails",
			in: PRRolloutInput{
				Since: since,
				Now:   since.Add(10 * time.Minute),
				ConfigMaps: []ConfigMapChange{{
					Namespace: "default",
					Name:      "app-cfg",
					ChangedAt: since.Add(time.Second),
				}},
				Workloads: []WorkloadRollout{{
					Kind:               "Deployment",
					Namespace:          "default",
					Name:               "eri",
					Annotations:        map[string]string{reloaderConfigMapAnnotation: "app-cfg"},
					ChangedAt:          since.Add(-time.Minute),
					Generation:         1,
					ObservedGeneration: 1,
					Replicas:           1,
					UpdatedReplicas:    1,
					AvailableReplicas:  1,
					StatusReplicas:     1,
				}},
			},
			wantFailed: true,
			wantSub:    "not restarted by Reloader",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			done, failed, reason := EvaluatePRRolloutStatus(tc.in)
			assert.Equal(t, tc.wantDone, done)
			assert.Equal(t, tc.wantFailed, failed)
			if tc.wantSub != "" {
				assert.Contains(t, reason, tc.wantSub)
			}
		})
	}
}

func TestCandidateDescendantTagsAndReadyServices(t *testing.T) {
	t.Parallel()
	since := time.Date(2026, 4, 10, 12, 0, 0, 0, time.UTC)
	workloads := []WorkloadRollout{
		{
			Kind:               "Deployment",
			Namespace:          "default",
			Name:               "eri",
			Images:             []string{"ghcr.io/azylman/aerial-eri:sha-new"},
			Generation:         2,
			ObservedGeneration: 2,
			Replicas:           1,
			UpdatedReplicas:    1,
			AvailableReplicas:  1,
			StatusReplicas:     1,
		},
		{
			Kind:               "Deployment",
			Namespace:          "default",
			Name:               "haro",
			Images:             []string{"ghcr.io/azylman/aerial-haro:latest"},
			Generation:         1,
			ObservedGeneration: 1,
			Replicas:           1,
			UpdatedReplicas:    1,
			AvailableReplicas:  1,
			StatusReplicas:     1,
		},
	}
	tags := CandidateDescendantTags(workloads, "sha-old", []string{"eri", "haro"})
	assert.Equal(t, []string{"sha-new"}, tags)

	ready := ReadyForCommitServices(PRRolloutInput{
		Workloads:       workloads,
		CommitSHA:       "sha-old",
		IncludedCommits: []string{"sha-new"},
		ExpectedJobs:    []string{"eri"},
		Since:           since,
		Now:             since.Add(time.Minute),
	})
	assert.Equal(t, []string{"aerial-eri", "eri"}, ready)
}

func TestWorkloadRolloutCompleteKinds(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		w          WorkloadRollout
		wantDone   bool
		wantFailed bool
		wantSub    string
	}{
		{
			name:     "statefulset ready",
			w:        WorkloadRollout{Kind: kindStatefulSet, Replicas: 1, AvailableReplicas: 1, CurrentRevision: "r1", UpdateRevision: "r1"},
			wantDone: true,
		},
		{
			name:    "statefulset updating",
			w:       WorkloadRollout{Kind: kindStatefulSet, Replicas: 2, AvailableReplicas: 1, CurrentRevision: "r1", UpdateRevision: "r2"},
			wantSub: "revision r1 of r2",
		},
		{
			name:     "daemonset ready",
			w:        WorkloadRollout{Kind: "DaemonSet", DesiredNumberScheduled: 3, UpdatedNumberScheduled: 3, NumberAvailable: 3},
			wantDone: true,
		},
		{
			name:    "daemonset updating",
			w:       WorkloadRollout{Kind: "DaemonSet", DesiredNumberScheduled: 3, UpdatedNumberScheduled: 2, NumberAvailable: 2},
			wantSub: "2/3 updated",
		},
		{
			name:     "restate deployment ready",
			w:        WorkloadRollout{Kind: kindRestateDeployment, Replicas: 1, ReadyReplicas: 1, AvailableReplicas: 1, ReadyConditionTrue: true, DeploymentID: "dp_1"},
			wantDone: true,
		},
		{
			name:    "restate deployment pending",
			w:       WorkloadRollout{Kind: kindRestateDeployment, Replicas: 1, ReadyReplicas: 0, AvailableReplicas: 0, ReadyConditionTrue: false},
			wantSub: "0/1 ready",
		},
		{
			name:    "unobserved generation waits",
			w:       WorkloadRollout{Kind: "Deployment", Generation: 3, ObservedGeneration: 2},
			wantSub: "generation 3 not yet observed",
		},
		{
			name:       "terminating with finalizers fails",
			w:          WorkloadRollout{Kind: "Deployment", Generation: 3, ObservedGeneration: 2, DeletionTimestamp: "2026-04-10T12:00:00Z", Finalizers: []string{"fin"}},
			wantFailed: true,
			wantSub:    "blocked by finalizers",
		},
		{
			name:       "terminating without finalizers fails",
			w:          WorkloadRollout{Kind: "Deployment", Generation: 3, ObservedGeneration: 2, DeletionTimestamp: "2026-04-10T12:00:00Z"},
			wantFailed: true,
			wantSub:    "terminating since",
		},
		{
			name:    "unsupported kind",
			w:       WorkloadRollout{Kind: "CronJob"},
			wantSub: "unsupported workload kind",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			done, failed, reason := WorkloadRolloutComplete(tc.w)
			assert.Equal(t, tc.wantDone, done)
			assert.Equal(t, tc.wantFailed, failed)
			if tc.wantSub != "" {
				assert.Contains(t, reason, tc.wantSub)
			}
		})
	}
}

func TestRestateClusterRolloutAndManagedSpec(t *testing.T) {
	t.Parallel()
	managed := WorkloadRollout{
		Kind:              kindStatefulSet,
		Namespace:         "restate-green",
		Name:              "restate",
		Images:            []string{"restate:1.8"},
		Replicas:          1,
		AvailableReplicas: 1,
		CurrentRevision:   "r1",
		UpdateRevision:    "r1",
		Env:               map[string]string{"A": "1"},
		Resources:         KubeResourceRequirements{Limits: map[string]string{"cpu": "2"}, Requests: map[string]string{"cpu": "1"}},
	}
	cluster := WorkloadRollout{
		Kind:               kindRestateCluster,
		Namespace:          "restate-green",
		Name:               "restate-green",
		Images:             []string{"restate:1.8"},
		Replicas:           1,
		ReadyConditionTrue: true,
		Env:                map[string]string{"A": "1"},
		Resources:          KubeResourceRequirements{Limits: map[string]string{"cpu": "2"}, Requests: map[string]string{"cpu": "1"}},
	}
	workloads := []WorkloadRollout{cluster, managed}
	LinkManagedWorkloads(workloads)
	done, failed, reason := WorkloadRolloutComplete(workloads[0])
	assert.True(t, done)
	assert.False(t, failed)
	assert.Empty(t, reason)

	// Mismatch env
	badManaged := managed
	badManaged.Env = map[string]string{"A": "2"}
	ok, msg := ManagedWorkloadMatchesClusterSpec(cluster, badManaged)
	assert.False(t, ok)
	assert.Contains(t, msg, "env A")

	// ReloadsOn auto annotation
	assert.True(t, ReloadsOn(WorkloadRollout{
		Annotations:   map[string]string{reloaderAutoAnnotation: "true"},
		ConfigMapRefs: []string{"cfg"},
	}, "cfg"))
}

func TestRestateClusterPendingAndReloaderAwaiting(t *testing.T) {
	t.Parallel()
	// Cluster not ready
	done, failed, reason := RestateClusterRolloutComplete(WorkloadRollout{Kind: kindRestateCluster, Replicas: 1, ReadyConditionTrue: false})
	assert.False(t, done)
	assert.False(t, failed)
	assert.Equal(t, "ready=false", reason)

	// Cluster missing managed statefulset
	done, failed, reason = RestateClusterRolloutComplete(WorkloadRollout{Kind: kindRestateCluster, Replicas: 1, ReadyConditionTrue: true})
	assert.False(t, done)
	assert.False(t, failed)
	assert.Contains(t, reason, "waiting for managed statefulset")

	// Awaiting Reloader restart (within timeout)
	since := time.Date(2026, 4, 10, 12, 0, 0, 0, time.UTC)
	done, failed, reason = EvaluatePRRolloutStatus(PRRolloutInput{
		Since: since,
		Now:   since.Add(30 * time.Second),
		ConfigMaps: []ConfigMapChange{{
			Namespace: "default",
			Name:      "app-cfg",
			ChangedAt: since.Add(5 * time.Second),
		}},
		Workloads: []WorkloadRollout{{
			Kind:        "Deployment",
			Namespace:   "default",
			Name:        "eri",
			Annotations: map[string]string{reloaderConfigMapAnnotation: "app-cfg"},
			ChangedAt:   since.Add(-time.Minute),
			Replicas:    1,
		}},
	})
	assert.False(t, done)
	assert.False(t, failed)
	assert.Contains(t, reason, "awaiting Reloader restart")
}
